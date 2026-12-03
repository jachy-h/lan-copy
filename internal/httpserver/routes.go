package httpserver

import (
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
)

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/app", s.appInfo)
	mux.HandleFunc("GET /api/plugins", s.listPlugins)
	mux.HandleFunc("GET /api/tables", s.listTables)
	mux.HandleFunc("POST /api/tables/mark", s.setTableMark)
	mux.HandleFunc("POST /api/tables/query", s.queryTable)
	mux.HandleFunc("POST /api/tables/layout", s.saveTableLayout)
	mux.HandleFunc("POST /api/tables/create", s.createTable)
	mux.HandleFunc("POST /api/tables/lock-and-update", s.lockAndUpdateTable)
	mux.HandleFunc("GET /api/plugin-api/tables", s.pluginAPITableList)
	mux.HandleFunc("POST /api/plugin-api/tables/query", s.pluginAPITableQuery)
	mux.HandleFunc("POST /api/plugin-api/tables/lock-and-update", s.pluginAPITableUpdate)
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete} {
		mux.Handle(method+" /api/plugins/", s.pluginDispatch())
	}
	mux.HandleFunc("GET /api/printing", s.printingInfo)
	mux.HandleFunc("GET /api/printing/jobs", s.printJobs)
	mux.HandleFunc("POST /api/printing/test", s.printTestPage)
	mux.HandleFunc("GET /api/printing/layout", s.printLayout)
	mux.HandleFunc("POST /api/printing/documents", s.printDocument)
	mux.HandleFunc("GET /api/settings/autostart", s.autostartSettings)
	mux.HandleFunc("PUT /api/settings/autostart", s.autostartSettings)
	mux.HandleFunc("GET /api/settings/plugins", s.pluginSettingsHandler)
	mux.HandleFunc("PUT /api/settings/plugins", s.pluginSettingsHandler)
	mux.HandleFunc("GET /api/settings/upload-resources", s.uploadResourceSettings)
	mux.HandleFunc("PUT /api/settings/upload-resources", s.uploadResourceSettings)
	mux.HandleFunc("GET /api/resource-usage", s.resourceUsage)
	mux.HandleFunc("GET /api/system-usage", s.systemUsage)
	mux.HandleFunc("GET /api/settings/fragments", s.fragmentSettings)
	mux.HandleFunc("PUT /api/settings/fragments", s.fragmentSettings)
	mux.HandleFunc("GET /api/settings/deploy-token", s.deployTokenSettings)
	mux.HandleFunc("PUT /api/settings/deploy-token", s.deployTokenSettings)
	mux.HandleFunc("DELETE /api/settings/deploy-token", s.deployTokenSettings)
	mux.HandleFunc("POST /api/deploy", s.deployUpdate)
	mux.HandleFunc("POST /api/update", s.installUpdate)
	mux.HandleFunc("GET /api/update/check", s.checkRelease)
	mux.HandleFunc("POST /api/update/download", s.downloadUpdate)
	mux.HandleFunc("GET /api/access", s.accessInfo)
	mux.HandleFunc("GET /api/events", s.changeEvents)
	mux.HandleFunc("GET /api/files", s.listFiles)
	mux.HandleFunc("GET /api/filesystem", s.listDirectory)
	mux.HandleFunc("GET /api/storage", s.storageUsage)
	mux.HandleFunc("POST /api/filesystem/{action}", s.mutateDirectory)
	mux.Handle("POST /api/upload-tree", s.trackTransfer(transferUpload, http.HandlerFunc(s.uploadTree)))
	mux.HandleFunc("POST /api/upload-tree/preflight", s.preflightUploadTree)
	mux.HandleFunc("DELETE /api/upload-tree/session/{id}", s.releaseUploadPreflight)
	mux.HandleFunc("POST /api/files/{name}/{action}", s.handleLocalFileAction)
	mux.HandleFunc("DELETE /api/files/{name}", s.deleteFile)
	mux.Handle("GET /files/{name}", s.trackTransfer(transferDownload, http.HandlerFunc(s.downloadFile)))
	mux.Handle("GET /preview-files/{name}", s.trackTransfer(transferDownload, http.HandlerFunc(s.previewFile)))
	mux.HandleFunc("GET /thumbnails/{name}", s.thumbnailFile)
	mux.HandleFunc("GET /api/texts", s.listTexts)
	mux.HandleFunc("POST /api/texts", s.createText)
	mux.HandleFunc("POST /api/texts/fragments", s.createFragment)
	mux.HandleFunc("GET /api/texts/{id}/images/{index}", func(w http.ResponseWriter, r *http.Request) {
		index, err := strconv.Atoi(r.PathValue("index"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "图片编号无效")
			return
		}
		s.serveFragmentImageAt(w, r, index)
	})
	mux.HandleFunc("POST /api/texts/{id}/save", s.saveFragment)
	mux.HandleFunc("DELETE /api/texts/{id}", s.deleteText)
	mux.HandleFunc("GET /api/shutdown/status", s.shutdownStatus)
	mux.HandleFunc("GET /api/shutdown", s.handleShutdown)
	mux.HandleFunc("POST /api/shutdown", s.handleShutdown)
	mux.HandleFunc("POST /api/restart", s.handleRestart)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("X-Lan-Copy-Service", "lan-copy")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("GET /transfer-text", func(w http.ResponseWriter, r *http.Request) {
		page := r.Clone(r.Context())
		page.URL.Path = "/transfer.html"
		page.URL.RawPath = ""
		s.web.ServeHTTP(w, page)
	})
	mux.HandleFunc("GET /print-queue", func(w http.ResponseWriter, r *http.Request) {
		page := r.Clone(r.Context())
		page.URL.Path = "/print.html"
		page.URL.RawPath = ""
		s.web.ServeHTTP(w, page)
	})
	mux.HandleFunc("GET /tables", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/", http.StatusFound)
	})
	mux.HandleFunc("GET /tables.html", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/", http.StatusFound)
	})
	servePlugins := func(w http.ResponseWriter, r *http.Request) {
		page := r.Clone(r.Context())
		page.URL.Path = "/plugins.html"
		page.URL.RawPath = ""
		s.web.ServeHTTP(w, page)
	}
	mux.HandleFunc("GET /plugins", servePlugins)
	mux.HandleFunc("GET /plugins/{tab}", servePlugins)
	// Method-specific patterns avoid a ServeMux precedence conflict with the
	// "GET /" static catch-all while still covering the methods a browser UI
	// uses. The proxy handler parses /plugin-app/<id>/<rest>.
	for _, method := range []string{
		http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions,
	} {
		mux.Handle(method+" /plugin-app/", http.HandlerFunc(s.pluginUIProxy))
	}
	mux.HandleFunc("GET /preview.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'wasm-unsafe-eval'; worker-src 'self'; font-src 'self' blob: data:; img-src 'self' data: blob:; frame-ancestors 'none'")
		s.web.ServeHTTP(w, r)
	})
	if s.airDev {
		mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = io.WriteString(w, `<!doctype html>
<html lang="zh-CN"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Lan Copy · 前端调试</title></head>
<body><main><h1>Lan Copy 后端已启动</h1><p>请通过 <code>make frontend-dev</code> 启动前端调试项目</p><p>启动后，请访问终端中 Vite 输出的地址。</p></main></body></html>`)
		})
	}
	s.registerBackup(mux)
	mux.Handle("GET /", s.web)
	return SecurityHeaders(mux)
}

var hashedFrontendAsset = regexp.MustCompile(`^/_frontend/assets/[^/]+-[A-Za-z0-9_-]{8}\.[^/]+$`)

func StaticFiles(root fs.FS) http.Handler {
	files := http.FileServer(http.FS(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Fixed URLs must revalidate after a binary upgrade. Only existing content-
		// addressed assets may be cached permanently; never cache missing old chunks.
		cache := "no-cache"
		if hashedFrontendAsset.MatchString(r.URL.Path) {
			if info, err := fs.Stat(root, strings.TrimPrefix(path.Clean(r.URL.Path), "/")); err == nil && !info.IsDir() {
				cache = "public, max-age=31536000, immutable"
			}
		}
		w.Header().Set("Cache-Control", cache)
		switch strings.ToLower(path.Ext(r.URL.Path)) {
		case ".js", ".mjs":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		case ".css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		case ".wasm":
			w.Header().Set("Content-Type", "application/wasm")
		case ".webmanifest":
			w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
		}
		// Go 1.27 strips Cache-Control in ServeContent's error path. Keep the
		// requested policy on 404 responses for missing hashed chunks.
		files.ServeHTTP(&cacheHeaderWriter{ResponseWriter: w, cache: cache}, r)
	})
}

type cacheHeaderWriter struct {
	http.ResponseWriter
	cache string
}

func (w *cacheHeaderWriter) WriteHeader(status int) {
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", w.cache)
	}
	w.ResponseWriter.WriteHeader(status)
}

func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'wasm-unsafe-eval'; img-src 'self' data: blob:; font-src 'self' blob: data:; worker-src 'self'; frame-src 'self'")
		next.ServeHTTP(w, r)
	})
}
