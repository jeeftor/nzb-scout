package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/engines"
	"github.com/jeeftor/nzb-scout/internal/search"
)

const invalidProwlarrAddress = "Enter a valid HTTP or HTTPS Prowlarr address."

func (h searchHandlers) syncProwlarr(w http.ResponseWriter, r *http.Request) {
	if h.options.ProwlarrSync == nil {
		writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "prowlarr_not_configured", Message: "Connect Prowlarr and restart nzb-scout to sync its indexers."})
		return
	}
	count, err := h.options.ProwlarrSync(r.Context())
	if err != nil {
		writeProblem(w, http.StatusBadGateway, &domain.Problem{Code: "prowlarr_sync_failed", Message: "Could not read the indexers from Prowlarr. Check its address and API key."})
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Indexers int `json:"indexers"`
	}{count})
}

func (h searchHandlers) testProwlarr(w http.ResponseWriter, r *http.Request) {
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
			h.failure(w, invalidQuery(invalidProwlarrAddress))
			return
		}
		input.URL = &address
	}
	if input.APIKey != nil && (*input.APIKey == "" || !validInput(*input.APIKey, 512)) {
		h.failure(w, invalidQuery("Enter a valid Prowlarr API key."))
		return
	}
	connection, err := h.options.ConfigEditor.PreviewProwlarr(input.URL, input.APIKey)
	if err != nil {
		var invalid *config.ValidationError
		switch {
		case errors.Is(err, config.ErrLocked):
			h.configFailure(w, err)
		case input.URL != nil && errors.As(err, &invalid):
			h.failure(w, invalidQuery(invalidProwlarrAddress))
		default:
			writeJSON(w, http.StatusOK, prowlarrTest{Error: "Could not read the saved Prowlarr connection. Check Settings."})
		}
		return
	}
	if connection.APIKey == "" || connection.URL == "" {
		writeJSON(w, http.StatusOK, prowlarrTest{Error: "Enter the Prowlarr address and its API key."})
		return
	}
	started := time.Now()
	client, err := engines.NewProwlarr(connection.URL, connection.APIKey, "nzb-scout/"+h.options.Version.Version)
	var indexers []engines.ProwlarrIndexer
	if err == nil {
		indexers, err = client.Indexers(r.Context())
	}
	result := prowlarrTest{EngineTest: search.EngineTest{OK: err == nil, LatencyMs: time.Since(started).Milliseconds()}}
	if err != nil {
		result.Error = "Could not read the indexers. Check the address, URL base and API key."
	} else {
		result.Indexers = len(indexers)
	}
	writeJSON(w, http.StatusOK, result)
}

type prowlarrTest struct {
	search.EngineTest
	Error    string `json:"error,omitempty"`
	Indexers int    `json:"indexers"`
}
