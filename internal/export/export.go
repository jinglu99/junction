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
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jinglu99/junction/internal/kernel"
	"github.com/jinglu99/junction/internal/kernel/mihomo"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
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
}

// Patch 是更新导出链接时的可选修改字段。
type Patch struct {
	Name        *string `json:"name,omitempty"`
	IncludeTUN  *bool   `json:"includeTun,omitempty"`
	AllowPublic *bool   `json:"allowPublic,omitempty"`
}

// Manager 负责导出链接的管理、预览与订阅拉取。
type Manager struct {
	Store *store.Store
	Now   func() time.Time
	Rand  io.Reader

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

// RenderClient 始终以 mihomo 客户端模式渲染一份快照（与当前运行的内核无关）。
// reveal 为 false 时对订阅地址打码（用于网页预览），为 true 时输出真实地址（用于拉取、下载和确认后的预览）。
func RenderClient(snap model.Snapshot, revID int64, includeTUN, reveal bool) ([]byte, error) {
	res, err := mihomo.Render(snap, kernel.RenderOptions{
		Mask:   !reveal,
		Client: &kernel.ClientProfile{IncludeTUN: includeTUN, Revision: revID},
	})
	if err != nil {
		return nil, err
	}
	return res.Config, nil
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

// Create 新建一条导出链接，默认不开启公网访问。
func (m *Manager) Create(ctx context.Context, name string, includeTUN bool) (Link, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxNameRunes {
		return Link{}, ErrInvalidName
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
		ID:         id,
		Name:       name,
		TokenHash:  hash,
		TokenEnc:   enc,
		IncludeTUN: includeTUN,
		CreatedAt:  m.now().UnixMilli(),
	}
	if err := m.Store.CreateExportLink(ctx, row); err != nil {
		return Link{}, err
	}
	return rowToLink(row, tok), nil
}

// Update 修改导出链接的名称、是否含 TUN 或是否允许公网访问。
func (m *Manager) Update(ctx context.Context, id string, p Patch) (Link, error) {
	row, err := m.Store.ExportLink(ctx, id)
	if err != nil {
		return Link{}, err
	}
	name, includeTUN, allowPublic := row.Name, row.IncludeTUN, row.AllowPublic
	if p.Name != nil {
		name = strings.TrimSpace(*p.Name)
		if name == "" || utf8.RuneCountInString(name) > maxNameRunes {
			return Link{}, ErrInvalidName
		}
	}
	if p.IncludeTUN != nil {
		includeTUN = *p.IncludeTUN
	}
	if p.AllowPublic != nil {
		allowPublic = *p.AllowPublic
	}
	if err := m.Store.UpdateExportLink(ctx, id, name, includeTUN, allowPublic); err != nil {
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
	body, err := RenderClient(rev.Snapshot, rev.ID, row.IncludeTUN, reveal)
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
	body, err := RenderClient(rev.Snapshot, rev.ID, matched.IncludeTUN, true)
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
	ns := aead.NonceSize()
	if len(r.TokenEnc) <= ns {
		return Link{}, fmt.Errorf("导出链接 %s 密文损坏", r.ID)
	}
	plain, err := aead.Open(nil, r.TokenEnc[:ns], r.TokenEnc[ns:], nil)
	if err != nil {
		return Link{}, fmt.Errorf("解密导出链接 %s：%w", r.ID, err)
	}
	return rowToLink(r, string(plain)), nil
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
	}
}
