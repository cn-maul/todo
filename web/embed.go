// Package webui embeds the built React application.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var distFS embed.FS

const buildHint = `<!doctype html>
<html lang="zh-CN">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Todo</title>
<style>
  body { font-family: ui-sans-serif, system-ui, sans-serif; margin: 0; background: #0b0b0d; color: #e7e7ea; }
  main { max-width: 40rem; margin: 12vh auto; padding: 0 1.5rem; }
  code { background: #1c1c22; padding: .15rem .4rem; border-radius: .35rem; }
  h1 { font-size: 1.4rem; font-weight: 600; }
  p { line-height: 1.7; color: #a9a9b3; }
</style>
<main>
  <h1>Todo 服务已启动</h1>
  <p>前端尚未构建。开发时运行 <code>cd web &amp;&amp; npm run dev</code>，
  或执行 <code>make web</code> 后重启服务。</p>
  <p>API 健康检查：<code>/api/v1/health</code></p>
</main>
</html>
`

// Handler serves the embedded SPA, falling back to index.html for client-side
// routes. Before the first web build it shows a short build hint instead.
func Handler() http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic("webui: " + err.Error())
	}
	files := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if _, err := fs.Stat(sub, name); err != nil {
			// A missing file with an extension is a real 404, not a route.
			if path.Ext(name) != "" {
				http.NotFound(w, r)
				return
			}
			if _, idxErr := fs.Stat(sub, "index.html"); idxErr == nil {
				r.URL.Path = "/"
				files.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(buildHint))
			return
		}
		files.ServeHTTP(w, r)
	})
}
