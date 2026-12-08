// Package export 管理客户端配置导出：导出链接的随机 token 生成与加密存储、常量时间验证，以及按已应用快照渲染 mihomo 客户端配置。
package export

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jinglu99/junction/internal/inbound"
	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernel/mihomo"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
	"github.com/jinglu99/junction/internal/subscription"
)

// TokenKeySetting 是加密导出链接 token 的对称密钥在 settings 表里的键名。
// 随备份保留（不列入本机排除项），保证恢复备份或跨部署模式迁移后客户端已导入的链接继续可用。
const TokenKeySetting = "export_token_key"

const (
	tokenRawBytes = 24 // 192 位随机熵（≥ 128 位要求），base64url 编码后为 32 个字符
	maxNameRunes  = 40
)

var (
	ErrInvalidName = errors.New("链接名称不能为空，且不超过 40 个字符")
	ErrNoApplied   = errors.New("还没有已应用的配置版本，请先应用一次配置")
	ErrNoNodes     = errors.New("请先在订阅页更新一次")
	// ErrHome 表示链接选了经家里的入站上网，但入站或对外地址不可用。
	ErrHome = errors.New("经家里上网的设置不可用")
)

// Link 是返回给管理界面的导出链接。
type Link struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Token            string `json:"token"`
	IncludeTUN       bool   `json:"includeTun"`
	AllowPublic      bool   `json:"allowPublic"`
	CreatedAt        int64  `json:"createdAt"`
	LastFetchedAt    int64  `json:"lastFetchedAt"`
	FetchCount       int64  `json:"fetchCount"`
	PublicFetchCount int64  `json:"publicFetchCount"`
	LastIP           string `json:"lastIp,omitempty"`
	LastSource       string `json:"lastSource,omitempty"`
	ViaInbound       string `json:"viaInbound"`  // 经家里哪个入站上网；空表示照常导出订阅节点
	Rules            []Rule `json:"rules"`       // 额外规则，排在主规则前面
	MatchTarget      string `json:"matchTarget"` // 兜底 MATCH 的目标；空表示沿用主规则
	WithNodes        bool   `json:"withNodes"`   // 经家里上网时同时带上订阅节点
	OwnRules         bool   `json:"ownRules"`    // 独立规则：不带主规则（经家里时总是独立规则）
}

// Patch 是更新导出链接时的可选修改字段。
type Patch struct {
	Name        *string `json:"name,omitempty"`
	IncludeTUN  *bool   `json:"includeTun,omitempty"`
	AllowPublic *bool   `json:"allowPublic,omitempty"`
	ViaInbound  *string `json:"viaInbound,omitempty"` // 空字符串表示改回照常导出订阅节点
	Rules       *[]Rule `json:"rules,omitempty"`
	MatchTarget *string `json:"matchTarget,omitempty"` // 空字符串表示沿用主规则
	WithNodes   *bool   `json:"withNodes,omitempty"`
	OwnRules    *bool   `json:"ownRules,omitempty"`
}

// Options 是新建导出链接时的选项。
type Options struct {
	Name        string `json:"name"`
	IncludeTUN  bool   `json:"includeTun"`
	ViaInbound  string `json:"viaInbound"`
	Rules       []Rule `json:"rules"`
	MatchTarget string `json:"matchTarget"`
	WithNodes   bool   `json:"withNodes"`
	OwnRules    bool   `json:"ownRules"`
}

// Manager 负责导出链接的管理、预览与订阅拉取。
type Manager struct {
	Store *store.Store
	Now   func() time.Time
	Rand  io.Reader
	// SubscriptionCache 给出订阅在旁路由内核里的缓存文件，导出的节点从这里读。
	SubscriptionCache func(id string) string

	keyMu sync.Mutex
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) rand() io.Reader {
	if m.Rand != nil {
		return m.Rand
	}
	return rand.Reader
}

// renderClient 始终以 mihomo 客户端模式渲染一份快照（与当前运行的内核无关）；reveal 为 false 时节点只显示名称和类型（用于网页预览）。
func renderClient(snap model.Snapshot, p *kernel.ClientProfile, reveal bool) ([]byte, error) {
	res, err := mihomo.Render(snap, kernel.RenderOptions{Mask: !reveal, Client: p})
	if err != nil {
		return nil, err
	}
	return res.Config, nil
}

// render 按链接的选项渲染一份已应用的快照：选了入站时经家里上网（勾了同时带上订阅节点才读订阅缓存），否则写入订阅节点。
// 额外规则和兜底按已应用快照再检查一次，引用已被删除时报错，不导出缺规则的配置。
func (m *Manager) render(ctx context.Context, row store.ExportLinkRow, rev store.Revision, reveal bool) ([]byte, error) {
	rules, err := decodeRules(row.Rules)
	if err != nil {
		return nil, err
	}
	if err := CheckRules(rev.Snapshot, rules, row.MatchTarget, ScopeOf(row.ViaInbound, row.WithNodes, row.OwnRules)); err != nil {
		return nil, err
	}
	p := &kernel.ClientProfile{IncludeTUN: row.IncludeTUN, Revision: rev.ID, OwnRules: row.OwnRules}
	if row.ViaInbound == "" || row.WithNodes {
		if p.Nodes, err = m.nodes(rev.Snapshot); err != nil {
			return nil, err
		}
	}
	if row.ViaInbound != "" {
		if p.Home, err = m.home(ctx, rev.Snapshot, row.ViaInbound); err != nil {
			return nil, err
		}
	}
	p.ExtraRules = clientRules(rev.Snapshot, rules)
	p.MatchTarget = row.MatchTarget
	return renderClient(rev.Snapshot, p, reveal)
}

// checkWorking 保存时按工作副本检查规则和兜底。
func (m *Manager) checkWorking(ctx context.Context, row store.ExportLinkRow) error {
	rules, err := decodeRules(row.Rules)
	if err != nil {
		return err
	}
	wk, err := m.Store.Working(ctx)
	if err != nil {
		return err
	}
	return CheckRules(wk.Snapshot, rules, row.MatchTarget, ScopeOf(row.ViaInbound, row.WithNodes, row.OwnRules))
}

// CopyMainRules 按工作副本把主规则复制成这种上网方式下的独立规则和兜底（只复制一次，之后不同步）。
func (m *Manager) CopyMainRules(ctx context.Context, via string, withNodes bool) ([]Rule, string, error) {
	wk, err := m.Store.Working(ctx)
	if err != nil {
		return nil, "", err
	}
	rules, match := CopyMainRules(wk.Snapshot, ScopeOf(via, withNodes, true))
	return rules, match, nil
}

// ConvertLegacy 把经家里但还在沿用主规则的旧链接（D61 之前创建）转换为独立规则：原来的额外规则在前，
// 后接按已应用版本复制的主规则，兜底沿用原来改写的目标；目标按新的上网方式换算。返回转换的条数。
func (m *Manager) ConvertLegacy(ctx context.Context) (int, error) {
	rows, err := m.Store.ExportLinks(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, row := range rows {
		if row.ViaInbound == "" || row.OwnRules {
			continue
		}
		extra, err := decodeRules(row.Rules)
		if err != nil {
			return n, err
		}
		sc := ScopeOf(row.ViaInbound, row.WithNodes, true)
		rev, ok, err := m.appliedRevision(ctx)
		if err != nil {
			return n, err
		}
		var main []Rule
		match := HomeTarget
		if ok {
			main, match = CopyMainRules(rev.Snapshot, sc)
			for i := range extra {
				extra[i].Target = mapTarget(rev.Snapshot, extra[i].Target, sc)
			}
			if row.MatchTarget != "" {
				match = mapTarget(rev.Snapshot, row.MatchTarget, sc)
			}
		} else if row.MatchTarget != "" && (model.IsBuiltin(row.MatchTarget) || row.MatchTarget == HomeTarget) {
			match = row.MatchTarget
		}
		row.Rules = encodeRules(append(extra, main...))
		row.MatchTarget = match
		row.OwnRules = true
		if err := m.Store.UpdateExportLink(ctx, row); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// home 按已应用快照里的入站和入站页的对外地址生成客户端连回家里的节点。
func (m *Manager) home(ctx context.Context, snap model.Snapshot, id string) (map[string]any, error) {
	i := slices.IndexFunc(snap.Inbounds, func(x model.Inbound) bool { return x.ID == id })
	if i < 0 || !snap.Inbounds[i].Enabled {
		return nil, fmt.Errorf("%w：选的入站在当前已应用的配置里不存在或已停用，请到入站页启用并应用，或给这个链接改选入站", ErrHome)
	}
	host, err := m.Store.Setting(ctx, inbound.HostSetting)
	if errors.Is(err, store.ErrNotFound) {
		host = ""
	} else if err != nil {
		return nil, err
	}
	node, err := inbound.ClientProxy(snap.Inbounds[i], host)
	if err != nil {
		return nil, fmt.Errorf("%w：%v，请到入站页填写", ErrHome, err)
	}
	return node, nil
}

// nodes 读出快照里启用订阅的缓存节点；还没拉到或解析不了时报错，不导出缺节点的配置。
func (m *Manager) nodes(snap model.Snapshot) (map[string][]map[string]any, error) {
	out := map[string][]map[string]any{}
	for _, sub := range snap.Subscriptions {
		if !sub.Enabled {
			continue
		}
		b, err := os.ReadFile(m.SubscriptionCache(sub.ID))
		if err != nil {
			return nil, fmt.Errorf("订阅「%s」还没有拉到节点，%w", sub.Name, ErrNoNodes)
		}
		proxies, err := subscription.Proxies(b)
		if err != nil {
			return nil, fmt.Errorf("订阅「%s」的节点%s，%w", sub.Name, err, ErrNoNodes)
		}
		out[sub.ID] = proxies
	}
	return out, nil
}

// WriteSubscriptionResponse 以 Clash 订阅规范的响应头写出导出的 YAML 配置。
func WriteSubscriptionResponse(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="Junction.yaml"`)
	w.Header().Set("Profile-Update-Interval", "24")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	w.Write(body)
}

// List 返回全部导出链接（解密 token 供管理界面生成二维码和复制）。
func (m *Manager) List(ctx context.Context) ([]Link, error) {
	rows, err := m.Store.ExportLinks(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []Link{}, nil
	}
	aead, err := m.cipher(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Link, 0, len(rows))
	for _, r := range rows {
		l, err := decodeRow(aead, r)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}

// Get 按 ID 返回单条导出链接；不存在时返回 store.ErrNotFound。
func (m *Manager) Get(ctx context.Context, id string) (Link, error) {
	row, err := m.Store.ExportLink(ctx, id)
	if err != nil {
		return Link{}, err
	}
	aead, err := m.cipher(ctx)
	if err != nil {
		return Link{}, err
	}
	return decodeRow(aead, row)
}

// Create 新建一条导出链接，默认不开启公网访问；ViaInbound 非空时客户端经家里的这个入站上网。
func (m *Manager) Create(ctx context.Context, o Options) (Link, error) {
	name := strings.TrimSpace(o.Name)
	if name == "" || utf8.RuneCountInString(name) > maxNameRunes {
		return Link{}, ErrInvalidName
	}
	draft := store.ExportLinkRow{
		ViaInbound:  o.ViaInbound,
		Rules:       encodeRules(o.Rules),
		MatchTarget: o.MatchTarget,
		WithNodes:   o.WithNodes && o.ViaInbound != "",
		OwnRules:    o.OwnRules || o.ViaInbound != "",
	}
	if len(o.Rules) > 0 || o.MatchTarget != "" || draft.OwnRules {
		if err := m.checkWorking(ctx, draft); err != nil {
			return Link{}, err
		}
	}
	aead, err := m.cipher(ctx)
	if err != nil {
		return Link{}, err
	}
	id, err := m.newID()
	if err != nil {
		return Link{}, err
	}
	tok, hash, enc, err := m.newToken(aead)
	if err != nil {
		return Link{}, err
	}
	row := store.ExportLinkRow{
		ID:          id,
		Name:        name,
		TokenHash:   hash,
		TokenEnc:    enc,
		IncludeTUN:  o.IncludeTUN,
		CreatedAt:   m.now().UnixMilli(),
		ViaInbound:  draft.ViaInbound,
		Rules:       draft.Rules,
		MatchTarget: draft.MatchTarget,
		WithNodes:   draft.WithNodes,
		OwnRules:    draft.OwnRules,
	}
	if err := m.Store.CreateExportLink(ctx, row); err != nil {
		return Link{}, err
	}
	l := rowToLink(row, tok)
	if o.Rules != nil {
		l.Rules = o.Rules
	}
	return l, nil
}

// Update 修改导出链接的名称、是否含 TUN、是否允许公网访问或经家里哪个入站上网。
func (m *Manager) Update(ctx context.Context, id string, p Patch) (Link, error) {
	row, err := m.Store.ExportLink(ctx, id)
	if err != nil {
		return Link{}, err
	}
	if p.Name != nil {
		row.Name = strings.TrimSpace(*p.Name)
		if row.Name == "" || utf8.RuneCountInString(row.Name) > maxNameRunes {
			return Link{}, ErrInvalidName
		}
	}
	if p.IncludeTUN != nil {
		row.IncludeTUN = *p.IncludeTUN
	}
	if p.AllowPublic != nil {
		row.AllowPublic = *p.AllowPublic
	}
	if p.ViaInbound != nil {
		row.ViaInbound = *p.ViaInbound
	}
	if p.MatchTarget != nil {
		row.MatchTarget = *p.MatchTarget
	}
	if p.Rules != nil {
		row.Rules = encodeRules(*p.Rules)
	}
	if p.WithNodes != nil {
		row.WithNodes = *p.WithNodes
	}
	if p.OwnRules != nil {
		row.OwnRules = *p.OwnRules
	}
	row.WithNodes = row.WithNodes && row.ViaInbound != ""
	row.OwnRules = row.OwnRules || row.ViaInbound != ""
	// 只在分流相关字段有变化时检查，已失效的规则不妨碍改名等其他修改。
	if p.Rules != nil || p.MatchTarget != nil || p.ViaInbound != nil || p.WithNodes != nil || p.OwnRules != nil {
		if err := m.checkWorking(ctx, row); err != nil {
			return Link{}, err
		}
	}
	if err := m.Store.UpdateExportLink(ctx, row); err != nil {
		return Link{}, err
	}
	return m.Get(ctx, id)
}

// ResetToken 重新生成指定导出链接的 token，旧 token 立即失效。
func (m *Manager) ResetToken(ctx context.Context, id string) (Link, error) {
	aead, err := m.cipher(ctx)
	if err != nil {
		return Link{}, err
	}
	_, hash, enc, err := m.newToken(aead)
	if err != nil {
		return Link{}, err
	}
	if err := m.Store.ResetExportToken(ctx, id, hash, enc); err != nil {
		return Link{}, err
	}
	return m.Get(ctx, id)
}

// Delete 删除一条导出链接。
func (m *Manager) Delete(ctx context.Context, id string) error {
	return m.Store.DeleteExportLink(ctx, id)
}

// Preview 按当前已应用版本渲染指定链接的客户端配置（reveal 控制是否显示真实订阅地址）。
func (m *Manager) Preview(ctx context.Context, id string, reveal bool) ([]byte, int64, error) {
	row, err := m.Store.ExportLink(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	rev, ok, err := m.appliedRevision(ctx)
	if err != nil {
		return nil, 0, err
	}
	if !ok {
		return nil, 0, ErrNoApplied
	}
	body, err := m.render(ctx, row, rev, reveal)
	if err != nil {
		return nil, 0, err
	}
	return body, rev.ID, nil
}

// Fetch 处理一次 /sub/:token 订阅拉取：常量时间匹配 token，验证通过后渲染已应用配置并更新拉取记录。
// requirePublic 为 true 时（独立订阅端口）还要求该链接已开启 AllowPublic。
// 返回 ok=false 表示 token 不存在、未允许公网或尚未初始化配置，调用方应统一返回 404。
func (m *Manager) Fetch(ctx context.Context, rawToken, clientIP, source string, requirePublic bool) ([]byte, bool, error) {
	rows, err := m.Store.ExportLinks(ctx)
	if err != nil {
		return nil, false, err
	}
	validFmt := validTokenFormat(rawToken)
	sum := sha256.Sum256([]byte(rawToken))
	var matched store.ExportLinkRow
	found := 0
	// 遍历全部导出链接做常量时间比对，不提前跳出，避免暴露匹配位置或格式差异的时序信息。
	for _, r := range rows {
		rowHash, decErr := hex.DecodeString(r.TokenHash)
		if decErr != nil || len(rowHash) != sha256.Size {
			continue
		}
		eq := subtle.ConstantTimeCompare(rowHash, sum[:])
		if eq == 1 && validFmt {
			matched = r
			found = 1
		}
	}
	if found == 0 || (requirePublic && !matched.AllowPublic) {
		return nil, false, nil
	}
	rev, ok, err := m.appliedRevision(ctx)
	if err != nil {
		return nil, false, err
	}
	if !ok {
		return nil, false, nil
	}
	body, err := m.render(ctx, matched, rev, true)
	if err != nil {
		return nil, false, err
	}
	if err := m.Store.RecordExportFetch(ctx, matched.ID, m.now().UnixMilli(), clientIP, source); err != nil {
		return nil, false, err
	}
	return body, true, nil
}

func (m *Manager) appliedRevision(ctx context.Context) (store.Revision, bool, error) {
	st, err := m.Store.State(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return store.Revision{}, false, nil
	}
	if err != nil {
		return store.Revision{}, false, err
	}
	rev, err := m.Store.Revision(ctx, st.AppliedRevisionID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Revision{}, false, nil
	}
	if err != nil {
		return store.Revision{}, false, err
	}
	return rev, true, nil
}

func validTokenFormat(s string) bool {
	if len(s) < 16 || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func (m *Manager) newID() (string, error) {
	var b [8]byte
	if _, err := io.ReadFull(m.rand(), b[:]); err != nil {
		return "", fmt.Errorf("生成导出链接 ID：%w", err)
	}
	return "exp_" + hex.EncodeToString(b[:]), nil
}

func (m *Manager) newToken(aead cipher.AEAD) (token, tokenHash string, tokenEnc []byte, err error) {
	var raw [tokenRawBytes]byte
	if _, err := io.ReadFull(m.rand(), raw[:]); err != nil {
		return "", "", nil, fmt.Errorf("生成随机 token：%w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(raw[:])
	sum := sha256.Sum256([]byte(token))
	tokenHash = hex.EncodeToString(sum[:])

	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(m.rand(), nonce); err != nil {
		return "", "", nil, fmt.Errorf("生成加密随机数：%w", err)
	}
	tokenEnc = aead.Seal(nonce, nonce, []byte(token), nil)
	return token, tokenHash, tokenEnc, nil
}

func (m *Manager) cipher(ctx context.Context) (cipher.AEAD, error) {
	m.keyMu.Lock()
	defer m.keyMu.Unlock()

	rawHex, err := m.Store.Setting(ctx, TokenKeySetting)
	if errors.Is(err, store.ErrNotFound) {
		var key [32]byte
		if _, err := io.ReadFull(m.rand(), key[:]); err != nil {
			return nil, fmt.Errorf("生成导出加密密钥：%w", err)
		}
		rawHex = hex.EncodeToString(key[:])
		if err := m.Store.SetSetting(ctx, TokenKeySetting, rawHex); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(rawHex)
	if err != nil || len(key) != 32 {
		return nil, errors.New("导出加密密钥格式损坏")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func decodeRow(aead cipher.AEAD, r store.ExportLinkRow) (Link, error) {
	rules, err := decodeRules(r.Rules)
	if err != nil {
		return Link{}, err
	}
	ns := aead.NonceSize()
	if len(r.TokenEnc) <= ns {
		return Link{}, fmt.Errorf("导出链接 %s 密文损坏", r.ID)
	}
	plain, err := aead.Open(nil, r.TokenEnc[:ns], r.TokenEnc[ns:], nil)
	if err != nil {
		return Link{}, fmt.Errorf("解密导出链接 %s：%w", r.ID, err)
	}
	l := rowToLink(r, string(plain))
	l.Rules = rules
	return l, nil
}

func rowToLink(r store.ExportLinkRow, token string) Link {
	return Link{
		ID:               r.ID,
		Name:             r.Name,
		Token:            token,
		IncludeTUN:       r.IncludeTUN,
		AllowPublic:      r.AllowPublic,
		CreatedAt:        r.CreatedAt,
		LastFetchedAt:    r.LastFetchedAt,
		FetchCount:       r.FetchCount,
		PublicFetchCount: r.PublicFetchCount,
		LastIP:           r.LastIP,
		LastSource:       r.LastSource,
		ViaInbound:       r.ViaInbound,
		Rules:            []Rule{},
		MatchTarget:      r.MatchTarget,
		WithNodes:        r.WithNodes,
		OwnRules:         r.OwnRules,
	}
}
