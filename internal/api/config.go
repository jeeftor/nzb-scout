package api

import (
	"errors"
	"net/http"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
)

func (h searchHandlers) configView(w http.ResponseWriter, _ *http.Request) {
	settings, err := h.options.ConfigEditor.View()
	if err != nil {
		h.configFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (h searchHandlers) configPatch(w http.ResponseWriter, r *http.Request) {
	var patch map[string]any
	if err := decodeJSON(w, r, &patch, false); err != nil {
		h.failure(w, err)
		return
	}
	if patch == nil {
		h.failure(w, invalidQuery("Send a settings object."))
		return
	}
	settings, err := h.options.ConfigEditor.Patch(patch)
	if err != nil {
		h.configFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (h searchHandlers) configFailure(w http.ResponseWriter, err error) {
	if errors.Is(err, config.ErrLocked) {
		writeProblem(w, http.StatusConflict, &domain.Problem{Code: "config_locked", Message: "One or more settings are locked. Refresh Settings and check their source."})
		return
	}
	var invalid *config.ValidationError
	if errors.As(err, &invalid) {
		writeProblem(w, http.StatusBadRequest, &domain.Problem{Code: "invalid_config", Message: invalid.Error()})
		return
	}
	h.failure(w, err)
}
