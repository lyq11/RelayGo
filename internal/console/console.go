package console

import (
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"modles/web"
)

// Register 注册控制台静态资源（SPA）：优先使用 disks 上的 staticDir，否则用内嵌的构建产物。
func Register(mux *http.ServeMux, staticDir string) {
	if staticDir != "" {
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			serveDir(w, r, staticDir, os.DirFS(staticDir))
		})
		return
	}
	sub, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "console not available", http.StatusNotFound)
		})
		return
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		serveDir(w, r, "", sub)
	})
}

func serveDir(w http.ResponseWriter, r *http.Request, diskDir string, fsys fs.FS) {
	p := path.Clean("/" + r.URL.Path)
	if strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/v1/") {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(p, "/")
	if name == "" {
		name = "index.html"
	}
	// 尝试打开请求的文件
	f, err := fsys.Open(name)
	if err == nil {
		stat, serr := f.Stat()
		f.Close()
		if serr == nil && !stat.IsDir() {
			if diskDir != "" {
				http.FileServer(http.Dir(diskDir)).ServeHTTP(w, r)
			} else {
				http.FileServer(http.FS(fsys)).ServeHTTP(w, r)
			}
			return
		}
	}
	// 找不到文件：回退到 index.html（SPA 路由）
	index := "index.html"
	if diskDir != "" {
		http.ServeFile(w, r, filepath.Join(diskDir, index))
		return
	}
	b, rerr := fs.ReadFile(fsys, index)
	if rerr != nil {
		http.Error(w, "console not built", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}
