package httpapi

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jinglu99/junction/internal/inbound"
	"github.com/jinglu99/junction/internal/mask"
	"github.com/jinglu99/junction/internal/model"
	"github.com/jinglu99/junction/internal/store"
)

func findInbound(s model.Snapshot, id string) int {
	return slices.IndexFunc(s.Inbounds, func(x model.Inbound) bool { return x.ID == id })
}

var errInboundGone = &apiError{Code: "not_found", Message: "入站不存在（可能已在其他页面删除），请刷新"}

// reservedPorts 是入站不能用的、快照以外的端口：管理端口、内核 API 端口、开着的订阅端口。
func (s *Server) reservedPorts(ctx context.Context) (map[string]string, error) {
	m := maps.Clone(s.PublicReserved)
	if m == nil {
		m = map[string]string{}
	}
	p, err := s.loadPublicAccess(ctx)
	if err != nil {
		return nil, err
	}
	if _, port, err := net.SplitHostPort(p.Listen); err == nil && p.Enabled {
		m[port] = "订阅端口"
	}
	return m, nil
}

func (s *Server) checkReserved(ctx context.Context, x model.Inbound) (*apiError, error) {
	if !x.Enabled {
		return nil, nil
	}
	reserved, err := s.reservedPorts(ctx)
	if err != nil {
		return nil, err
	}
	if who, ok := reserved[strconv.Itoa(x.Port)]; ok {
		msg := fmt.Sprintf("入站「%s」：端口 %d 已被%s占用", x.Name, x.Port, who)
		return &apiError{Code: "invalid", Message: msg, Errors: []model.ValidationError{{Entity: model.ValidateInbound, ID: x.ID, Message: msg}}}, nil
	}
	return nil, nil
}

func (s *Server) createInbound(w http.ResponseWriter, r *http.Request) {
	var x model.Inbound
	if !decode(w, r, &x) {
		return
	}
	x.ID = newID("in")
	if x.Cipher == "" {
		x.Cipher = inbound.DefaultCipher
	}
	if x.Type == model.InboundShadowsocks {
		key, err := inbound.NewSSKey(x.Cipher)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid", fmt.Sprintf("入站「%s」：%v", x.Name, err), nil)
			return
		}
		x.Password = key
	}
	e, err := s.checkReserved(r.Context(), x)
	if err != nil {
		s.internal(w, err)
		return
	}
	s.editReturning(w, r, map[string]any{"id": x.ID}, func(snap *model.Snapshot) *apiError {
		if e != nil {
			return e
		}
		snap.Inbounds = append(snap.Inbounds, x)
		return nil
	})
}

// updateInbound 修改入站；加密方式为空时保留原来的；密钥是打码值或为空时保留原密钥，换了长度不同的加密方式时重新生成。
func (s *Server) updateInbound(w http.ResponseWriter, r *http.Request) {
	var x model.Inbound
	if !decode(w, r, &x) {
		return
	}
	x.ID = r.PathValue("id")
	e, err := s.checkReserved(r.Context(), x)
	if err != nil {
		s.internal(w, err)
		return
	}
	s.edit(w, r, func(snap *model.Snapshot) *apiError {
		i := findInbound(*snap, x.ID)
		if i < 0 {
			return errInboundGone
		}
		if e != nil {
			return e
		}
		old := snap.Inbounds[i]
		if x.Cipher == "" {
			x.Cipher = old.Cipher
		}
		if x.Password == "" || x.Password == mask.Hidden {
			x.Password = old.Password
			if model.SSCiphers[x.Cipher] != model.SSCiphers[old.Cipher] {
				key, err := inbound.NewSSKey(x.Cipher)
				if err == nil {
					x.Password = key
				}
			}
		}
		snap.Inbounds[i] = x
		return nil
	})
}

func (s *Server) resetInboundKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.edit(w, r, func(snap *model.Snapshot) *apiError {
		i := findInbound(*snap, id)
		if i < 0 {
			return errInboundGone
		}
		key, err := inbound.NewSSKey(snap.Inbounds[i].Cipher)
		if err != nil {
			return &apiError{Code: "invalid", Message: fmt.Sprintf("入站「%s」：%v", snap.Inbounds[i].Name, err)}
		}
		snap.Inbounds[i].Password = key
		return nil
	})
}

func (s *Server) deleteInbound(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	links, err := s.Store.ExportLinks(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	var users []string
	for _, l := range links {
		if l.ViaInbound == id {
			users = append(users, "「"+l.Name+"」")
		}
	}
	if len(users) > 0 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "导出链接"+strings.Join(users, "、")+"经这个入站上网，请先在导出页给它们改选，再删除", nil)
		return
	}
	s.edit(w, r, func(snap *model.Snapshot) *apiError {
		i := findInbound(*snap, id)
		if i < 0 {
			return errInboundGone
		}
		snap.Inbounds = slices.Delete(snap.Inbounds, i, i+1)
		return nil
	})
}

func (s *Server) inboundHost(ctx context.Context) (string, error) {
	v, err := s.Store.Setting(ctx, inbound.HostSetting)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	return v, err
}

type inboundShareResp struct {
	Link     string `json:"link"`
	Password string `json:"password"`
	// Applied 表示入站已按当前设置应用，连得上；否则要先应用
	Applied bool `json:"applied"`
}

// shareInbound 返回带完整密钥的分享链接；页面上二次确认后才调用（订阅地址同等对待，红线 10）。
func (s *Server) shareInbound(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wk, err := s.Store.Working(ctx)
	if err != nil {
		s.storeError(w, err)
		return
	}
	i := findInbound(wk.Snapshot, r.PathValue("id"))
	if i < 0 {
		writeError(w, http.StatusNotFound, errInboundGone.Code, errInboundGone.Message, nil)
		return
	}
	x := wk.Snapshot.Inbounds[i]
	host, err := s.inboundHost(ctx)
	if err != nil {
		s.internal(w, err)
		return
	}
	link, err := inbound.ShareLink(x, host)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error(), nil)
		return
	}
	applied, _, ok, err := s.appliedSnapshot(ctx)
	if err != nil {
		s.internal(w, err)
		return
	}
	resp := inboundShareResp{Link: link, Password: x.Password}
	if ok {
		if j := findInbound(applied, x.ID); j >= 0 && applied.Inbounds[j] == x && x.Enabled {
			resp.Applied = true
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

type inboundSettings struct {
	Host string `json:"host"`
}

func (s *Server) getInboundSettings(w http.ResponseWriter, r *http.Request) {
	host, err := s.inboundHost(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, inboundSettings{Host: host})
}

func (s *Server) putInboundSettings(w http.ResponseWriter, r *http.Request) {
	var body inboundSettings
	if !decode(w, r, &body) {
		return
	}
	body.Host = strings.Trim(strings.TrimSpace(body.Host), "[]")
	if body.Host != "" {
		probe := model.Inbound{Type: model.InboundShadowsocks, Port: 1}
		if _, err := inbound.ShareLink(probe, body.Host); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error(), nil)
			return
		}
	}
	if err := s.Store.SetSetting(r.Context(), inbound.HostSetting, body.Host); err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}
