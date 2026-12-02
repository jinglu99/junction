// Package webui 托管内嵌的前端构建产物（make web 把 web/dist 拷到 dist/）。
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed all:dist
var dist embed.FS

// Handler 托管前端；没有构建产物时返回提示，方便开发时发现漏了构建步骤。
func Handler() http.Handler {
	return handler(dist)
}

func handler(fsys fs.FS) http.Handler {
	sub, err := fs.Sub(fsys, "dist")
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := fs.Stat(sub, "index.html"); err != nil {
			http.Error(w, "前端尚未构建：请先运行 make web 再编译 junction", http.StatusServiceUnavailable)
			return
		}
		// 资源文件名带哈希，可以长期缓存；入口页每次都要重新取。
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}
