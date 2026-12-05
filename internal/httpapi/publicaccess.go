package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jinglu99/junction/internal/publicsrv"
	"github.com/jinglu99/junction/internal/store"
)

type publicAccessResp struct {
	publicsrv.Settings
	ListenFixed bool   `json:"listenFixed"` // 监听地址由环境变量 PUBLIC_LISTEN_ADDR 固定，页面上只读
	Listening   string `json:"listening"`   // 订阅端口当前实际监听的地址，没有监听时为空
}

func (s *Server) loadPublicAccess(ctx context.Context) (publicsrv.Settings, error) {
	v, err := s.Store.Setting(ctx, publicsrv.SettingKey)
	if errors.Is(err, store.ErrNotFound) {
		v, err = "", nil
	}
	if err != nil {
		return publicsrv.Settings{}, err
	}
	p := publicsrv.DefaultSettings()
	if v != "" {
		if err := json.Unmarshal([]byte(v), &p); err != nil {
			return publicsrv.Settings{}, fmt.Errorf("公网访问设置损坏：%w", err)
		}
	}
	if s.Public != nil && s.Public.FixedListen != "" {
		p.Listen = s.Public.FixedListen
	}
	return p, nil
}

// ApplyPublicAccess 读取保存的公网访问设置并生效（启动时、恢复备份后调用）。
func (s *Server) ApplyPublicAccess(ctx context.Context) error {
	if s.Public == nil {
		return nil
	}
	p, err := s.loadPublicAccess(ctx)
	if err != nil {
		return err
	}
	return s.Public.Apply(p)
}

func (s *Server) publicAccessResp(p publicsrv.Settings) publicAccessResp {
	r := publicAccessResp{Settings: p}
	if s.Public != nil {
		r.ListenFixed, r.Listening = s.Public.FixedListen != "", s.Public.Addr()
	}
	return r
}

func (s *Server) getPublicAccess(w http.ResponseWriter, r *http.Request) {
	p, err := s.loadPublicAccess(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.publicAccessResp(p))
}

func (s *Server) putPublicAccess(w http.ResponseWriter, r *http.Request) {
	if s.Public == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "这个环境没有订阅端口", nil)
		return
	}
	var body publicsrv.Settings
	if !decode(w, r, &body) {
		return
	}
	if s.Public.FixedListen != "" {
		body.Listen = s.Public.FixedListen
	}
	reserved := maps.Clone(s.PublicReserved)
	if reserved == nil {
		reserved = map[string]string{}
	}
	if wk, err := s.Store.Working(r.Context()); err == nil {
		for _, x := range wk.Snapshot.Inbounds {
			if x.Enabled {
				reserved[strconv.Itoa(x.Port)] = fmt.Sprintf("入站「%s」的端口", x.Name)
			}
		}
	}
	p, errs := body.Normalize(reserved)
	if len(errs) > 0 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", strings.Join(errs, "；"), nil)
		return
	}
	old, err := s.loadPublicAccess(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	if err := s.Public.Apply(p); err != nil {
		if errors.Is(err, publicsrv.ErrListen) {
			writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error()+"。端口可能被别的程序占用，换一个端口再试", nil)
			return
		}
		s.internal(w, err)
		return
	}
	b, _ := json.Marshal(p)
	if err := s.Store.SetSetting(r.Context(), publicsrv.SettingKey, string(b)); err != nil {
		s.Public.Apply(old)
		s.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.publicAccessResp(p))
}

func (s *Server) testPublicAccess(w http.ResponseWriter, r *http.Request) {
	p, err := s.loadPublicAccess(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	if s.Public == nil || !p.Enabled || p.BaseURL == "" {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "请先开启公网访问、填写公网地址并保存", nil)
		return
	}
	// 经直连拨号访问公网地址（绕开 TUN），模拟外面的客户端
	client := &http.Client{
		Timeout:   publicsrv.CheckTimeout,
		Transport: &http.Transport{DialContext: s.Dialer.DialContext, TLSHandshakeTimeout: 10 * time.Second},
	}
	listen := s.Public.Addr()
	if listen == "" {
		listen = p.Listen
	}
	writeJSON(w, http.StatusOK, s.Public.Server.Check(r.Context(), client, p.BaseURL, listen))
}
