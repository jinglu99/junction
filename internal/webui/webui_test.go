package webui

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestHandler(t *testing.T) {
	fsys := fstest.MapFS{
		"dist/index.html":    {Data: []byte("<html>junction</html>")},
		"dist/assets/app.js": {Data: []byte("js")},
		"dist/favicon.svg":   {Data: []byte("svg")},
	}
	h := handler(fsys)
	tests := []struct {
		path, cache string
		code        int
	}{
		{"/", "no-cache", 200},
		{"/assets/app.js", "public, max-age=31536000, immutable", 200},
		{"/favicon.svg", "no-cache", 200},
		{"/missing", "", 404},
	}
	for _, tt := range tests {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", tt.path, nil))
		if rec.Code != tt.code || rec.Header().Get("Cache-Control") != tt.cache {
			t.Errorf("%s：%d %q", tt.path, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
}

func TestHandlerNotBuilt(t *testing.T) {
	h := handler(fstest.MapFS{"dist/.gitkeep": {}})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("code = %d", rec.Code)
	}
	Handler() // 内嵌目录存在即可创建
}
