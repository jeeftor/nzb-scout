package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/sab"
	"github.com/jeeftor/nzb-scout/internal/search"
)

const (
	setupKeyHeader       = "X-NZB-Scout-Setup-Key"
	setupSABProbeTimeout = 3 * time.Second
)

func mountSetup(routes *http.ServeMux, h searchHandlers) {
	routes.HandleFunc("GET /api/v1/setup", h.authorizeSetup(func(w http.ResponseWriter, _ *http.Request) {
		h.configResponse(w, h.options.ConfigEditor.SetupView)
	}))
	routes.HandleFunc("PATCH /api/v1/setup", h.authorizeSetup(func(w http.ResponseWriter, r *http.Request) {
		h.applyConfigPatch(w, r, h.options.ConfigEditor.PatchSetup)
	}))
	routes.HandleFunc("POST /api/v1/setup/sab/probe", h.authorizeSetup(h.probeSAB))
	routes.HandleFunc("POST /api/v1/setup/sab/test", h.authorizeSetup(h.testSAB))
	routes.HandleFunc("GET /api/v1/setup/sab/servers", h.authorizeSetup(h.discoverSABServers))
	routes.HandleFunc("POST /api/v1/setup/nzbget/probe", h.authorizeSetup(h.probeNZBGet))
	routes.HandleFunc("POST /api/v1/setup/nzbget/test", h.authorizeSetup(h.testNZBGet))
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

func (h searchHandlers) probeSAB(w http.ResponseWriter, r *http.Request) {
	var input struct {
		URL string `json:"url"`
	}
	if err := decodeJSON(w, r, &input, false); err != nil {
		h.failure(w, err)
		return
	}
	address := strings.TrimSpace(input.URL)
	if address == "" || !validInput(address, 2048) {
		h.failure(w, invalidQuery("Enter a valid HTTP or HTTPS SABnzbd address."))
		return
	}
	connection, ok := h.previewSAB(w, &address, nil)
	if !ok {
		return
	}
	client, err := sab.New(connection.URL, "", setupSABProbeTimeout)
	if err != nil {
		h.failure(w, invalidQuery("Enter a valid HTTP or HTTPS SABnzbd address."))
		return
	}
	started := time.Now()
	err = client.CheckVersion(r.Context())
	result := search.EngineTest{OK: err == nil, LatencyMs: time.Since(started).Milliseconds()}
	if err != nil {
		problem := search.SendProblem(err)
		result.Code, result.Error = problem.Code, problem.Message
	}
	writeJSON(w, http.StatusOK, result)
}

func (h searchHandlers) testSAB(w http.ResponseWriter, r *http.Request) {
	input := &struct {
		URL    *string `json:"url"`
		APIKey *string `json:"apiKey"`
	}{}
	if err := decodeJSON(w, r, &input, true); err != nil {
		h.failure(w, err)
		return
	}
	if input == nil {
		h.failure(w, invalidQuery("Send a connection settings object or leave the request body empty."))
		return
	}
	if input.URL != nil {
		address := strings.TrimSpace(*input.URL)
		if address == "" || !validInput(address, 2048) {
			h.failure(w, invalidQuery("Enter a valid HTTP or HTTPS SABnzbd address."))
			return
		}
		input.URL = &address
	}
	if input.APIKey != nil && (*input.APIKey == "" || !validInput(*input.APIKey, 512)) {
		h.failure(w, invalidQuery("Enter a valid SABnzbd API key."))
		return
	}
	connection, ok := h.previewSAB(w, input.URL, input.APIKey)
	if !ok {
		return
	}
	started := time.Now()
	client, err := sab.New(connection.URL, connection.APIKey, connection.Timeout)
	if err == nil {
		_, err = client.Categories(r.Context())
	}
	result := search.EngineTest{OK: err == nil, LatencyMs: time.Since(started).Milliseconds()}
	if err != nil {
		result.Code = search.SendProblem(err).Code
		switch result.Code {
		case sab.CodeNotConfigured:
			result.Error = "Enter the full API key for this SABnzbd address."
		case sab.CodeRejected:
			result.Error = "SABnzbd refused access to categories. Check the full API key and SABnzbd's API settings."
		default:
			result.Error = "Could not verify the SABnzbd connection. Check the address and any reverse proxy."
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func (h searchHandlers) previewSAB(w http.ResponseWriter, address, apiKey *string) (config.SABnzbd, bool) {
	connection, err := h.options.ConfigEditor.PreviewSABnzbd(address, apiKey)
	if err == nil {
		return connection, true
	}
	var invalid *config.ValidationError
	switch {
	case errors.Is(err, config.ErrLocked):
		h.configFailure(w, err)
	case address != nil && errors.As(err, &invalid):
		h.failure(w, invalidQuery("Enter a valid HTTP or HTTPS SABnzbd address and check the saved configuration."))
	default:
		writeJSON(w, http.StatusOK, search.EngineTest{Error: "Could not read the saved SABnzbd connection. Check Settings."})
	}
	return config.SABnzbd{}, false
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
