package api

import (
	"errors"
	"net/http"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
)

func (h searchHandlers) configView(w http.ResponseWriter, _ *http.Request) {
	h.configResponse(w, h.options.ConfigEditor.View)
}

func (h searchHandlers) configResponse(w http.ResponseWriter, view func() (config.SettingsView, error)) {
	settings, err := view()
	if err != nil {
		h.configFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (h searchHandlers) configPatch(w http.ResponseWriter, r *http.Request) {
	h.applyConfigPatch(w, r, h.options.ConfigEditor.Patch)
}

func (h searchHandlers) applyConfigPatch(w http.ResponseWriter, r *http.Request, save func(map[string]any) (config.SettingsView, error)) {
	var patch map[string]any
	if err := decodeJSON(w, r, &patch, false); err != nil {
		h.failure(w, err)
		return
	}
	if patch == nil {
		h.failure(w, invalidQuery("Send a settings object."))
		return
	}
	h.configResponse(w, func() (config.SettingsView, error) { return save(patch) })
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
