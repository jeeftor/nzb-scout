//go:build ui

package web

import (
	"bytes"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jeeftor/nzb-scout/assets"
)

//go:embed dist
var frontendFiles embed.FS

//go:embed abook.user.js
var abookScript []byte

const autoSendOff = `<meta name="nzb-scout-auto-send" content="0"`
const autoSendOn = `<meta name="nzb-scout-auto-send" content="1"`
const abookScriptPath = "/user-script/nzb-scout.user.js"

// Frontend serves the bundled UI and its assets from the Go binary.
func Frontend(baseURL string) (http.Handler, error) {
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
	staticFiles := http.FileServerFS(dist)
	publicURL, _ := url.Parse(baseURL)
	logoURL, _ := json.Marshal("data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(assets.LogoSVG)))
	scriptWithLogo := bytes.Replace(abookScript, []byte(`"__NZB_SCOUT_LOGO__"`), logoURL, 1)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed.", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path == abookScriptPath {
			origin := frontendOrigin(publicURL, r)
			originJSON, _ := json.Marshal(origin)
			script := bytes.Replace(scriptWithLogo, []byte(`"__NZB_SCOUT_ORIGIN__"`), originJSON, 1)
			script = bytes.ReplaceAll(script, []byte("__NZB_SCOUT_SCRIPT_URL__"), []byte(origin+abookScriptPath))
			script = bytes.Replace(script, []byte("__NZB_SCOUT_MATCH__"), []byte(origin+"/*"), 1)
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			http.ServeContent(w, r, "nzb-scout.user.js", time.Time{}, bytes.NewReader(script))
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
			if r.URL.Path == "/user-script" {
				origin := html.EscapeString(frontendOrigin(publicURL, r))
				meta := []byte(`<meta name="nzb-scout-user-script-origin" content="` + origin + `"></head>`)
				page = bytes.Replace(page, []byte("</head>"), meta, 1)
			}
			http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(page))
			return
		}
		if r.URL.Path == "/favicon.svg" || strings.HasPrefix(r.URL.Path, "/assets/") {
			asset, err := fs.Stat(dist, strings.TrimPrefix(r.URL.Path, "/"))
			if err == nil && asset.Mode().IsRegular() {
				staticFiles.ServeHTTP(w, r)
				return
			}
		}
		http.NotFound(w, r)
	}), nil
}

func frontendOrigin(publicURL *url.URL, r *http.Request) string {
	if publicURL != nil && publicURL.Host != "" && (publicURL.Scheme == "http" || publicURL.Scheme == "https") {
		return (&url.URL{Scheme: publicURL.Scheme, Host: publicURL.Host}).String()
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return (&url.URL{Scheme: scheme, Host: r.Host}).String()
}

func isFrontendRoute(path string) bool {
	switch path {
	case "/", "/search", "/getting-started", "/nzblnk", "/history", "/headers", "/abook", "/settings", "/user-script":
		return true
	}
	id, cut := strings.CutPrefix(path, "/jobs/")
	return cut && id != "" && !strings.Contains(id, "/")
}
