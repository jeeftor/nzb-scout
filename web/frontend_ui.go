//go:build ui

package web

import (
	"bytes"
	"embed"
	"errors"
	"io/fs"
	"net/http"
	"strings"
	"time"
)

//go:embed dist
var frontendFiles embed.FS

const autoSendOff = `<meta name="nzb-scout-auto-send" content="0"`
const autoSendOn = `<meta name="nzb-scout-auto-send" content="1"`

// Frontend serves the bundled UI and its assets from the Go binary.
func Frontend() (http.Handler, error) {
	dist, err := fs.Sub(frontendFiles, "dist")
	if err != nil {
		return nil, err
	}
	index, err := fs.ReadFile(dist, "index.html")
	if err != nil {
		return nil, err
	}
	if bytes.Count(index, []byte(autoSendOff)) != 1 {
		return nil, errors.New("embedded frontend is missing its auto-send marker")
	}
	sameOriginIndex := bytes.Replace(index, []byte(autoSendOff), []byte(autoSendOn), 1)
	assets := http.FileServerFS(dist)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed.", http.StatusMethodNotAllowed)
			return
		}
		if isFrontendRoute(r.URL.Path) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Add("Vary", "Sec-Fetch-Site")
			page := index
			if r.Header.Get("Sec-Fetch-Site") == "same-origin" {
				page = sameOriginIndex
			}
			http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(page))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			asset, err := fs.Stat(dist, strings.TrimPrefix(r.URL.Path, "/"))
			if err == nil && asset.Mode().IsRegular() {
				assets.ServeHTTP(w, r)
				return
			}
		}
		http.NotFound(w, r)
	}), nil
}

func isFrontendRoute(path string) bool {
	switch path {
	case "/", "/search", "/nzblnk", "/history", "/settings", "/user-script":
		return true
	}
	id, cut := strings.CutPrefix(path, "/jobs/")
	return cut && id != "" && !strings.Contains(id, "/")
}
