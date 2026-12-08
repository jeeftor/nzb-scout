package api

import (
	"net/http"
	"slices"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/headerarchive"
)

func (h searchHandlers) headerInventory(w http.ResponseWriter, r *http.Request) {
	result := headerarchive.Inventory{State: "disabled", Datasets: []headerarchive.DatasetInventory{}}
	if pilot := h.options.HeaderArchive; pilot != nil {
		inventory, err := pilot.Inventory(r.Context())
		if err != nil {
			h.logger.DebugContext(r.Context(), "Archive inventory unavailable", "error", err)
			result.State = "unavailable"
		} else {
			result = inventory
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func (h searchHandlers) groupArchive(w http.ResponseWriter, r *http.Request) {
	pilot := h.options.HeaderArchive
	if pilot == nil {
		writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "archive_disabled", Message: "Set NZBSCOUT_HEADER_ARCHIVE_DIR to enable the header archive pilot."})
		return
	}
	name, group := r.PathValue("name"), r.URL.Query().Get("group")
	configured := slices.ContainsFunc(h.options.Config.Engines, func(engine config.Engine) bool {
		return engine.Name == "directsearch" && slices.Contains(engine.Groups, group)
	})
	if !configured || group == "" {
		h.failure(w, invalidQuery("Choose a saved Direct search group."))
		return
	}
	provider := h.configuredProvider(w, name)
	if provider == nil {
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, pilot.Status(name, group))
	case http.MethodDelete:
		writeJSON(w, http.StatusOK, pilot.Cancel(name, group))
	case http.MethodPost:
		var input struct {
			Positions int `json:"positions"`
		}
		if err := decodeJSON(w, r, &input, false); err != nil {
			h.failure(w, err)
			return
		}
		if input.Positions < 1 || input.Positions > headerarchive.MaxPositions {
			h.failure(w, invalidQuery("Choose between 1 and 1,000,000 article positions."))
			return
		}
		status, started := pilot.Start(name, group, input.Positions, provider)
		if !started {
			writeProblem(w, http.StatusConflict, &domain.Problem{Code: "archive_running", Message: "A header archive run is already active."})
			return
		}
		writeJSON(w, http.StatusAccepted, status)
	}
}
