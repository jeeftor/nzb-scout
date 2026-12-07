package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/sab"
	"github.com/jeeftor/nzb-scout/internal/search"
)

const setupKeyHeader = "X-NZB-Scout-Setup-Key"

func mountSetup(routes *http.ServeMux, h searchHandlers) {
	routes.HandleFunc("GET /api/v1/setup", h.authorizeSetup(func(w http.ResponseWriter, _ *http.Request) {
		h.configResponse(w, h.options.ConfigEditor.SetupView)
	}))
	routes.HandleFunc("PATCH /api/v1/setup", h.authorizeSetup(func(w http.ResponseWriter, r *http.Request) {
		h.applyConfigPatch(w, r, h.options.ConfigEditor.PatchSetup)
	}))
	routes.HandleFunc("POST /api/v1/setup/sab/test", h.authorizeSetup(h.testSavedSAB))
	routes.HandleFunc("GET /api/v1/setup/sab/servers", h.authorizeSetup(h.discoverSABServers))
}

func (h searchHandlers) authorizeSetup(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.allowMutation(w, r) {
			return
		}
		if h.options.Config == nil || h.options.Config.Server.SetupKey == "" {
			writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "setup_disabled", Message: "Set NZBSCOUT_SERVER_SETUP_KEY in the deployment to enable connection setup."})
			return
		}
		values := r.Header.Values(setupKeyHeader)
		if len(values) != 1 {
			writeProblem(w, http.StatusUnauthorized, &domain.Problem{Code: "setup_unauthorized", Message: "Enter the nzb-scout setup key."})
			return
		}
		provided, configured := sha256.Sum256([]byte(values[0])), sha256.Sum256([]byte(h.options.Config.Server.SetupKey))
		if subtle.ConstantTimeCompare(provided[:], configured[:]) != 1 {
			writeProblem(w, http.StatusUnauthorized, &domain.Problem{Code: "setup_unauthorized", Message: "The nzb-scout setup key is incorrect."})
			return
		}
		next(w, r)
	}
}

func (h searchHandlers) savedSAB() (*sab.Client, error) {
	cfg, err := h.options.ConfigEditor.SavedSABnzbd()
	if err != nil {
		return nil, err
	}
	return sab.New(cfg.URL, cfg.APIKey, cfg.Timeout)
}

func (h searchHandlers) testSavedSAB(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	client, err := h.savedSAB()
	if err == nil {
		_, err = client.Categories(r.Context())
	}
	result := search.EngineTest{OK: err == nil, LatencyMs: time.Since(started).Milliseconds()}
	if err != nil {
		result.Error = "Could not read categories from SABnzbd. Check the saved address and full API key."
	}
	writeJSON(w, http.StatusOK, result)
}

func (h searchHandlers) discoverSABServers(w http.ResponseWriter, r *http.Request) {
	client, err := h.savedSAB()
	if err != nil {
		writeProblem(w, http.StatusBadRequest, &domain.Problem{Code: "sab_not_configured", Message: "Save a valid SABnzbd connection before discovering servers."})
		return
	}
	servers, err := client.Servers(r.Context())
	if err != nil {
		writeProblem(w, http.StatusBadGateway, &domain.Problem{Code: "sab_discovery_failed", Message: "Could not read server settings. Check the SABnzbd connection and allow configuration reads in SABnzbd's API settings."})
		return
	}
	writeJSON(w, http.StatusOK, servers)
}
