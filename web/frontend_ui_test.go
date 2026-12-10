//go:build ui

package web

import (
	"encoding/base64"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeeftor/nzb-scout/assets"
)

func TestFrontendServesAppRoutesAndOnlyExistingAssets(t *testing.T) {
	frontend, err := Frontend("")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/search", "/getting-started", "/nzblnk", "/history", "/headers", "/abook", "/settings", "/user-script", "/jobs/example"} {
		response := httptest.NewRecorder()
		frontend.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), autoSendOff) {
			t.Errorf("%s did not serve the bundled UI: status %d", path, response.Code)
		}
	}
	for _, path := range []string{"/assets/", "/assets/missing.js", "/assets/../index.html", "/api/v1/missing", "/jobs/example/later", "/another"} {
		response := httptest.NewRecorder()
		frontend.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusNotFound || strings.Contains(response.Body.String(), autoSendOff) {
			t.Errorf("%s fell back to the SPA: status %d", path, response.Code)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		icon := httptest.NewRecorder()
		frontend.ServeHTTP(icon, httptest.NewRequest(method, "/favicon.svg", nil))
		if icon.Code != http.StatusOK || icon.Header().Get("Content-Type") != "image/svg+xml" ||
			(method == http.MethodGet && !strings.Contains(icon.Body.String(), "<svg")) ||
			(method == http.MethodHead && icon.Body.Len() != 0) {
			t.Errorf("%s /favicon.svg did not serve the bundled radar icon: status %d", method, icon.Code)
		}
	}
	files, err := fs.Glob(frontendFiles, "dist/assets/*.js")
	if err != nil || len(files) == 0 {
		t.Fatalf("no built JavaScript asset: %v", err)
	}
	response := httptest.NewRecorder()
	frontend.ServeHTTP(response, httptest.NewRequest(http.MethodGet, strings.TrimPrefix(files[0], "dist"), nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Header().Get("Content-Type"), "javascript") || response.Body.Len() == 0 {
		t.Fatal("the frontend did not serve the bundled JavaScript asset")
	}
}

func TestFrontendAutoSendChecksOriginalNavigation(t *testing.T) {
	frontend, err := Frontend("")
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"", "none", "same-site", "cross-site", "same-origin"} {
		request := httptest.NewRequest(http.MethodGet, "/search?header=example&send=1", nil)
		request.Header.Set("Sec-Fetch-Site", source)
		response := httptest.NewRecorder()
		frontend.ServeHTTP(response, request)
		if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" ||
			strings.Contains(response.Body.String(), autoSendOn) != (source == "same-origin") {
			t.Errorf("unexpected auto-send response for Sec-Fetch-Site %q", source)
		}
	}
}

func TestFrontendUserScriptUsesPublicOrRequestOrigin(t *testing.T) {
	for _, tt := range []struct {
		name, baseURL, requestURL, origin string
	}{
		{"direct HTTP", "", "http://scout.example.net:8080", "http://scout.example.net:8080"},
		{"direct HTTPS", "", "https://scout.example.net", "https://scout.example.net"},
		{"reverse proxy", "https://scout.example.net/", "http://localhost:8080", "https://scout.example.net"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			frontend, err := Frontend(tt.baseURL)
			if err != nil {
				t.Fatal(err)
			}
			page := httptest.NewRecorder()
			frontend.ServeHTTP(page, httptest.NewRequest(http.MethodGet, tt.requestURL+"/user-script", nil))
			if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `name="nzb-scout-user-script-origin" content="`+tt.origin+`"`) {
				t.Fatalf("setup page did not display the installer destination: status %d", page.Code)
			}
			script := httptest.NewRecorder()
			frontend.ServeHTTP(script, httptest.NewRequest(http.MethodGet, tt.requestURL+abookScriptPath, nil))
			body := script.Body.String()
			updateURL := tt.origin + abookScriptPath
			logoURL := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(assets.LogoSVG))
			if script.Code != http.StatusOK || !strings.Contains(script.Header().Get("Content-Type"), "javascript") ||
				script.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(body, "// ==UserScript==") ||
				!strings.Contains(body, `const scoutOrigin = "`+tt.origin+`";`) ||
				!strings.Contains(body, `const logoURL = "`+logoURL+`";`) ||
				!strings.Contains(body, "// @updateURL    "+updateURL+"\n") ||
				!strings.Contains(body, "// @downloadURL  "+updateURL+"\n") ||
				strings.Contains(body, "__NZB_SCOUT_") {
				t.Fatalf("installer did not serve configured JavaScript: status %d", script.Code)
			}
		})
	}
}
