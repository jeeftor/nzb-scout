package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/download"
	"github.com/jeeftor/nzb-scout/internal/nzbget"
	"github.com/jeeftor/nzb-scout/internal/search"
)

const invalidNZBGetAddress = "Enter a valid HTTP or HTTPS NZBGet address."

func (h searchHandlers) probeNZBGet(w http.ResponseWriter, r *http.Request) {
	var input struct {
		URL string `json:"url"`
	}
	if err := decodeJSON(w, r, &input, false); err != nil {
		h.failure(w, err)
		return
	}
	address := strings.TrimSpace(input.URL)
	if address == "" || !validInput(address, 2048) {
		h.failure(w, invalidQuery(invalidNZBGetAddress))
		return
	}
	connection, ok := h.previewNZBGet(w, &address, nil, nil)
	if !ok {
		return
	}
	client, err := nzbget.New(connection.URL, "", "", setupSABProbeTimeout)
	if err != nil {
		h.failure(w, invalidQuery(invalidNZBGetAddress))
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

func (h searchHandlers) testNZBGet(w http.ResponseWriter, r *http.Request) {
	input := &struct {
		URL      *string `json:"url"`
		Username *string `json:"username"`
		Password *string `json:"password"`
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
			h.failure(w, invalidQuery(invalidNZBGetAddress))
			return
		}
		input.URL = &address
	}
	for _, value := range []*string{input.Username, input.Password} {
		if value != nil && (*value == "" || !validInput(*value, 512)) {
			h.failure(w, invalidQuery("Enter a valid NZBGet username and password."))
			return
		}
	}
	connection, ok := h.previewNZBGet(w, input.URL, input.Username, input.Password)
	if !ok {
		return
	}
	started := time.Now()
	client, err := nzbget.New(connection.URL, connection.Username, connection.Password, connection.Timeout)
	if err == nil {
		err = client.TestConnection(r.Context())
	}
	result := search.EngineTest{OK: err == nil, LatencyMs: time.Since(started).Milliseconds()}
	if err != nil {
		result.Code = search.SendProblem(err).Code
		switch result.Code {
		case download.CodeNotConfigured:
			result.Error = "Enter the username and password for this NZBGet address."
		case download.CodeRejected:
			result.Error = "NZBGet refused access. Use the control or restricted user; the add-only user cannot report status."
		default:
			result.Error = "Could not verify the NZBGet connection. Check the address and any reverse proxy."
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func (h searchHandlers) previewNZBGet(w http.ResponseWriter, address, username, password *string) (config.NZBGet, bool) {
	connection, err := h.options.ConfigEditor.PreviewNZBGet(address, username, password)
	if err == nil {
		return connection, true
	}
	var invalid *config.ValidationError
	switch {
	case errors.Is(err, config.ErrLocked):
		h.configFailure(w, err)
	case address != nil && errors.As(err, &invalid):
		h.failure(w, invalidQuery("Enter a valid HTTP or HTTPS NZBGet address and check the saved configuration."))
	default:
		writeJSON(w, http.StatusOK, search.EngineTest{Error: "Could not read the saved NZBGet connection. Check Settings."})
	}
	return config.NZBGet{}, false
}
