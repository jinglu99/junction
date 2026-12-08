package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/jinglu99/junction/internal/store"
)

const (
	PasswordKey    = store.PasswordKey
	sessionCookie  = "junction_session"
	sessionTTL     = 30 * 24 * time.Hour
	minPasswordLen = 6
)

// SetPassword 以 bcrypt 保存管理密码。
func SetPassword(ctx context.Context, st *store.Store, password string) error {
	if len(password) < minPasswordLen {
		return fmt.Errorf("密码至少 %d 位", minPasswordLen)
	}
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return st.SetSetting(ctx, PasswordKey, string(h))
}

// sessions 只存在内存里，管理服务重启后需要重新登录。
type sessions struct {
	mu  sync.Mutex
	m   map[string]time.Time
	now func() time.Time
}

func (s *sessions) create() (string, time.Time, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", time.Time{}, err
	}
	tok := hex.EncodeToString(b)
	exp := s.now().Add(sessionTTL)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]time.Time{}
	}
	for k, e := range s.m {
		if !e.After(s.now()) {
			delete(s.m, k)
		}
	}
	s.m[tok] = exp
	return tok, exp, nil
}

func (s *sessions) valid(tok string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.m[tok]
	return ok && exp.After(s.now())
}

func (s *sessions) remove(tok string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, tok)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &body) {
		return
	}
	hash, err := s.Store.Setting(r.Context(), PasswordKey)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "尚未设置管理密码：请在服务器上运行 junction password 设置", nil)
		return
	}
	if err != nil {
		s.internal(w, err)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(body.Password)) != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "密码错误", nil)
		return
	}
	tok, exp, err := s.sessions.create()
	if err != nil {
		s.internal(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: tok, Path: "/", Expires: exp,
		HttpOnly: true, SameSite: http.SameSiteLaxMode})
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *Server) desktopToken(tok string) bool {
	return s.DesktopToken != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(s.DesktopToken)) == 1
}

// desktopSession 让桌面版的窗口用 App 给的 token 换一个会话，然后进入管理页面（桌面版没有密码）。
func (s *Server) desktopSession(w http.ResponseWriter, r *http.Request) {
	if !s.desktopToken(r.URL.Query().Get("token")) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "token 无效：请从菜单栏的 Junction 图标重新打开窗口", nil)
		return
	}
	tok, exp, err := s.sessions.create()
	if err != nil {
		s.internal(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: tok, Path: "/", Expires: exp,
		HttpOnly: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/?desktop=1", http.StatusFound)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.sessions.remove(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	writeJSON(w, http.StatusOK, struct{}{})
}

// RequireLogin 要求已登录；未登录返回 401（/kernel/* 反代也用它）。桌面版的壳带 token 请求头调用，不需要会话。
func (s *Server) RequireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.desktopToken(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) {
			next.ServeHTTP(w, r)
			return
		}
		c, err := r.Cookie(sessionCookie)
		if err != nil || !s.sessions.valid(c.Value) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "请先登录", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}
