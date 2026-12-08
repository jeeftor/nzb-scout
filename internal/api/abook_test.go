package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeeftor/nzb-scout/internal/abook"
)

func TestAbookStatusAndLocalValidation(t *testing.T) {
	const key = "fixture-developer-key"
	for _, tc := range []struct {
		path   string
		key    string
		origin string
		want   int
		text   string
	}{
		{"/api/v1/abook/status", "", "", http.StatusOK, `"configured":false`},
		{"/api/v1/abook/status", key, "", http.StatusOK, `"configured":true`},
		{"/api/v1/abook/books?title=Fixture", "", "", http.StatusServiceUnavailable, "abook_unconfigured"},
		{"/api/v1/abook/capabilities", key, "https://elsewhere.test", http.StatusForbidden, "cross_origin"},
		{"/api/v1/abook/books?before=cursor", key, "", http.StatusBadRequest, "one catalogue search filter"},
		{"/api/v1/abook/books?title=one&title=two", key, "", http.StatusBadRequest, "only once"},
	} {
		handler := NewHandler(nil, Options{Abook: abook.New(tc.key)})
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != tc.want || !strings.Contains(res.Body.String(), tc.text) || strings.Contains(res.Body.String(), key) {
			t.Fatalf("%s = %d: %s", tc.path, res.Code, res.Body.String())
		}
		checkContract(t, http.MethodGet, req.URL.Path, res)
	}
}
