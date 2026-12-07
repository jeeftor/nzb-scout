//go:build ui

package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFrontendServesAppRoutesAndOnlyExistingAssets(t *testing.T) {
	frontend, err := Frontend()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/search", "/nzblnk", "/history", "/settings", "/user-script", "/jobs/example"} {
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
	frontend, err := Frontend()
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
