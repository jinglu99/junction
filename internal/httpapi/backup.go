package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/jinglu99/junction/internal/apply"
	"github.com/jinglu99/junction/internal/atomicfile"
	"github.com/jinglu99/junction/internal/check"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
	"github.com/jinglu99/junction/internal/subscription"
)

// maxBackupSize 是导入的备份文件的大小上限。
const maxBackupSize = 256 << 20

// localSettings 是属于本机的设置：导入备份时保留，不换成备份里的。
var localSettings = []string{store.PasswordKey, store.KernelSecretKey, SystemProxyKey}

// exportBackup 下载备份：数据库此刻的一致快照，不含登录密码和内核 secret。
func (s *Server) exportBackup(w http.ResponseWriter, r *http.Request) {
	path, err := s.Store.Export(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	defer os.Remove(path)
	f, err := os.Open(path)
	if err != nil {
		s.internal(w, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		s.internal(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="junction-backup-`+s.now().Format("20060102-150405")+`.db"`)
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.Header().Set("Cache-Control", "no-store")
	io.Copy(w, f)
}

// restoreBackup 导入备份。动任何东西之前先做完检查：是不是 Junction 的备份、备份里已应用的配置在当前内核上能不能通过校验、
// 内核缓存里没有的订阅能不能拉到。检查不通过直接返回 422，什么都不改；通过后以事件流推送步骤（同应用，没有“记录版本”），
// 最后一条是结果。替换之后出任何问题，数据库和内核都恢复原样。
func (s *Server) restoreBackup(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBackupSize+(1<<20))
	file, _, err := r.FormFile("file")
	if err != nil {
		status, code, msg := http.StatusBadRequest, "bad_request", "没有收到备份文件"
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			status, code, msg = http.StatusRequestEntityTooLarge, "too_large", "备份文件超过 256 MB"
		}
		writeError(w, status, code, msg, nil)
		return
	}
	defer file.Close()
	tmp, err := os.CreateTemp(filepath.Dir(s.Store.Path()), ".restore-*.db")
	if err != nil {
		s.internal(w, err)
		return
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()
	if n, err := io.Copy(tmp, io.LimitReader(file, maxBackupSize+1)); err != nil {
		s.internal(w, err)
		return
	} else if n > maxBackupSize {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "备份文件超过 256 MB", nil)
		return
	}
	if err := tmp.Close(); err != nil {
		s.internal(w, err)
		return
	}

	ctx := r.Context()
	b, err := store.ReadBackup(ctx, tmp.Name())
	if errors.Is(err, store.ErrNewerBackup) || errors.Is(err, store.ErrNotBackup) {
		writeError(w, http.StatusUnprocessableEntity, "not_backup", err.Error(), nil)
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	var target store.Revision
	for _, r := range b.Revisions {
		if r.ID == b.State.AppliedRevisionID {
			target = r
		}
	}
	if !b.HasState || target.ID == 0 {
		writeError(w, http.StatusUnprocessableEntity, "not_backup", "备份里的配置从来没有应用过，没有可以让内核使用的版本", nil)
		return
	}
	prev, prevID, hasPrev, err := s.appliedSnapshot(ctx)
	if err != nil {
		s.internal(w, err)
		return
	}

	// 备份里已应用的配置要先在当前内核上通过校验，内核缓存里没有的订阅要先拉到；这时数据库和内核都还没动
	if errs, err := s.Applier.ValidateSnapshot(ctx, target.Snapshot); err != nil {
		s.internal(w, err)
		return
	} else if len(errs) > 0 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "备份里的配置在当前内核上校验不通过，没有导入", errs)
		return
	}
	staged, written, apiErr := s.fetchForLoad(ctx, target.Snapshot, prev, hasPrev)
	if apiErr != nil {
		writeError(w, http.StatusUnprocessableEntity, apiErr.Code, "订阅拉取失败，没有导入："+apiErr.Message, apiErr.Errors)
		return
	}

	stream := newEventStream(w)
	err = s.importBackup(context.WithoutCancel(ctx), b, target.Snapshot, prev, hasPrev, staged, func(e apply.Event) { stream.send("step", e) })
	if err != nil {
		// 内核还在跑原来的配置：为导入准备的订阅缓存也清掉
		for _, p := range written {
			os.Remove(p)
		}
		if errors.Is(err, apply.ErrBusy) && !stream.started {
			writeError(w, http.StatusLocked, "locked", apply.ErrBusy.Error(), nil)
			return
		}
	}
	out := applyResult{OK: err == nil, Errors: []model.ValidationError{}, Notices: []apply.Notice{}}
	if err != nil {
		var invalid *apply.InvalidError
		if errors.As(err, &invalid) {
			out.Errors = invalid.Errors
		} else {
			if s.Log != nil {
				s.Log.Error("导入备份失败", "err", err)
			}
			out.Errors = []model.ValidationError{{Entity: model.ValidateBase, Message: err.Error()}}
		}
	} else {
		out.Revision = &revisionResp{ID: target.ID, CreatedAt: target.CreatedAt, Message: target.Message, SnapshotHash: target.SnapshotHash}
		if s.Log != nil {
			s.Log.Info("已导入备份", "revision", target.ID, "revisions", len(b.Revisions), "previousRevision", prevID)
		}
		// 备份可能来自 D61 之前：经家里的导出链接转换为独立规则
		if n, cerr := s.exports().ConvertLegacy(ctx); cerr != nil && s.Log != nil {
			s.Log.Warn("导入备份后转换导出链接失败", "err", cerr)
		} else if n > 0 && s.Log != nil {
			s.Log.Info("已把经家里的导出链接转换为独立规则", "count", n)
		}
		// 备份里带着公网访问设置，订阅端口按导入后的设置重新生效
		if perr := s.ApplyPublicAccess(ctx); perr != nil && s.Log != nil {
			s.Log.Warn("导入备份后公网访问设置未能生效", "err", perr)
		}
	}
	stream.send("result", out)
}

// importBackup 用备份替换数据库，再让内核切到备份里已应用的版本 target。两步都在应用的锁里完成，中间不会有别的应用穿插；
// 加载失败时内核还在跑原来的配置（配置文件和订阅缓存已由加载方恢复），这里把数据库也换回去。
func (s *Server) importBackup(ctx context.Context, b store.Backup, target, prev model.Snapshot, hasPrev bool, staged map[string]store.Staged, emit func(apply.Event)) error {
	before, err := s.Store.Dump(ctx)
	if err != nil {
		return err
	}
	replaced := false
	err = s.Applier.Load(ctx, target, prev, hasPrev, staged, emit, func() error {
		// 工作副本的版本号取本机和备份里较大的那个再加 1：其他页面还拿着导入前的版本号，
		// 下一次保存会得到 409，不会把备份里的内容盖掉
		b.Working.Version = max(before.Working.Version, b.Working.Version) + 1
		if err := s.Store.Replace(ctx, b, localSettings...); err != nil {
			return err
		}
		replaced = true
		return nil
	})
	if err != nil && replaced {
		if rerr := s.Store.Replace(ctx, before, localSettings...); rerr != nil {
			return fmt.Errorf("%w；恢复原来的数据也失败：%v", err, rerr)
		}
	}
	return err
}

// fetchForLoad 拉取内核缓存里还没有的启用订阅，返回按订阅 ID 索引的内容，以及为此新建的缓存文件。
// 没有它，内核会在热加载时同步联网拉取，网络不通就整次失败。先拉直连的并写进缓存，再拉经分组的：经分组拉取要用到分组里其他订阅的节点。
func (s *Server) fetchForLoad(ctx context.Context, snap, prev model.Snapshot, hasPrev bool) (map[string]store.Staged, []string, *apiError) {
	prevURL := map[string]string{}
	if hasPrev {
		for _, x := range prev.Subscriptions {
			prevURL[x.ID] = x.URL
		}
	}
	var direct, via []model.Subscription
	for _, sub := range snap.Subscriptions {
		// 手动订阅的内容在快照里，应用时直接写缓存，不用拉取
		if !sub.Enabled || sub.Manual() {
			continue
		}
		if _, err := os.Stat(s.Applier.Kernel.SubscriptionCache(sub.ID)); err == nil && prevURL[sub.ID] == sub.URL {
			continue
		}
		if sub.ViaGroup != "" {
			via = append(via, sub)
		} else {
			direct = append(direct, sub)
		}
	}

	out, written := map[string]store.Staged{}, []string{}
	fail := func(sub model.Subscription, err error) (map[string]store.Staged, []string, *apiError) {
		for _, p := range written {
			os.Remove(p)
		}
		return nil, nil, &apiError{Code: "invalid", Message: fmt.Sprintf("订阅「%s」：%v", sub.Name, err),
			Errors: []model.ValidationError{{Entity: model.ValidateSubscription, ID: sub.ID, Message: err.Error()}}}
	}
	for _, round := range [][]model.Subscription{direct, via} {
		for _, sub := range round {
			var dial subscription.Dial
			if sub.ViaGroup != "" {
				var err error
				if dial, _, err = s.Applier.Kernel.GroupDialer(ctx, snap, sub.ViaGroup); err != nil {
					return fail(sub, fmt.Errorf("经分组拉取不可用：%w", err))
				}
			}
			res := (&subscription.Fetcher{Dialer: s.Dialer}).Probe(ctx, sub.URL, sub.Filter, s.uaFor(ctx, snap), dial)
			if !res.OK {
				return fail(sub, errors.New(res.Reason))
			}
			out[sub.ID] = store.Staged{SubscriptionID: sub.ID, URL: sub.URL, Content: res.Content, FilteredCount: res.FilteredCount, FetchedAt: s.now().UnixMilli()}
			// 经分组拉取要用分组里其他订阅的节点，节点得先落到缓存里才找得到
			if sub.ViaGroup == "" && len(via) > 0 {
				path := s.Applier.Kernel.SubscriptionCache(sub.ID)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					return fail(sub, err)
				}
				if err := atomicfile.WriteFile(path, res.Content, 0o600); err != nil {
					return fail(sub, err)
				}
				written = append(written, path)
			}
		}
	}
	return out, written, nil
}

// uaFor 是拉取订阅时用的 UA：这份配置的原始覆盖设置了 global-ua 时用它，否则与运行中的内核一致。
func (s *Server) uaFor(ctx context.Context, snap model.Snapshot) string {
	if root, err := check.ParseMihomoOverride(snap.RawOverrides.Mihomo); err == nil && root != nil {
		for i := 0; i+1 < len(root.Content); i += 2 {
			if root.Content[i].Value == "global-ua" && root.Content[i+1].Value != "" {
				return root.Content[i+1].Value
			}
		}
	}
	if s.KernelVersion != nil {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if v, err := s.KernelVersion(ctx); err == nil {
			return "clash.meta/" + v
		}
	}
	return "clash.meta"
}
