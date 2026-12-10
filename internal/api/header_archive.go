package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/headerarchive"
)

type archiveActivityProgress struct {
	ProcessedPositions int64                       `json:"processedPositions"`
	TargetPositions    int64                       `json:"targetPositions"`
	ActiveRanges       []headerarchive.ActiveRange `json:"activeRanges,omitempty"`
	Workers            int                         `json:"workers,omitempty"`
}

func (h searchHandlers) headerActivity(w http.ResponseWriter, _ *http.Request) {
	pilot := h.options.HeaderArchive
	response := struct {
		Enabled  bool                     `json:"enabled"`
		Running  bool                     `json:"running"`
		Progress *archiveActivityProgress `json:"progress,omitempty"`
	}{Enabled: pilot != nil}
	if pilot != nil {
		progress, running := pilot.ActiveProgress()
		response.Running = running
		if running && progress.TargetPositions > 0 {
			response.Progress = &archiveActivityProgress{
				ProcessedPositions: progress.ProcessedPositions(),
				TargetPositions:    progress.TargetPositions,
				ActiveRanges:       progress.ActiveRanges,
				Workers:            progress.Workers,
			}
		}
	}
	writeJSON(w, http.StatusOK, response)
}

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

func (h searchHandlers) savedArchiveGroup(group string) bool {
	return group != "" && slices.ContainsFunc(h.options.Config.Engines, func(engine config.Engine) bool {
		return engine.Name == "directsearch" && slices.Contains(engine.Groups, group)
	})
}

func (h searchHandlers) groupArchiveTimeline(w http.ResponseWriter, r *http.Request) {
	pilot := h.options.HeaderArchive
	if pilot == nil {
		writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "archive_disabled", Message: "Set NZBSCOUT_HEADER_ARCHIVE_DIR to enable the header archive pilot."})
		return
	}
	name, group := r.PathValue("name"), r.URL.Query().Get("group")
	if !h.savedArchiveGroup(group) {
		h.failure(w, invalidQuery("Choose a saved Direct search group."))
		return
	}
	if _, exists := h.options.Providers[name]; !exists {
		writeProblem(w, http.StatusNotFound, &domain.Problem{Code: "not_found", Message: "The NNTP provider was not found."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	timeline, err := pilot.Timeline(ctx, name, group)
	if err != nil {
		h.logger.DebugContext(ctx, "Archive timeline unavailable", "provider", name, "group", group, "error", err)
		message := "Could not read the dates from the saved header batches. Check the archive and server logs."
		if errors.Is(err, headerarchive.ErrArchiveUnavailable) {
			message = "Check the archive mount and marker file."
		}
		writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "archive_dates_unavailable", Message: message})
		return
	}
	writeJSON(w, http.StatusOK, timeline)
}

func (h searchHandlers) groupArchive(w http.ResponseWriter, r *http.Request) {
	pilot := h.options.HeaderArchive
	if pilot == nil {
		writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "archive_disabled", Message: "Set NZBSCOUT_HEADER_ARCHIVE_DIR to enable the header archive pilot."})
		return
	}
	name, group := r.PathValue("name"), r.URL.Query().Get("group")
	if !h.savedArchiveGroup(group) {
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
			Positions   *int `json:"positions"`
			Older       bool `json:"older"`
			All         bool `json:"all"`
			RetryFailed bool `json:"retryFailed"`
			CatchUp     bool `json:"catchUp"`
			Workers     *int `json:"workers"`
			Auto        bool `json:"auto"`
		}
		if err := decodeJSON(w, r, &input, false); err != nil {
			h.failure(w, err)
			return
		}
		if input.All && input.Positions != nil {
			h.failure(w, invalidQuery("Choose either Archive all or a bounded archive run."))
			return
		}
		if input.RetryFailed && input.Positions != nil {
			h.failure(w, invalidQuery("Choose Retry failed ranges without another archive run mode."))
			return
		}
		if input.CatchUp && input.Positions != nil {
			h.failure(w, invalidQuery("Choose catch-up without another archive run mode."))
			return
		}
		if input.Auto && input.Workers != nil {
			h.failure(w, invalidQuery("Choose either a fixed fetch speed or Auto."))
			return
		}
		if input.Workers != nil && (*input.Workers < 1 || *input.Workers > headerarchive.MaxFetchWorkers) {
			h.failure(w, invalidQuery("Choose a fixed fetch speed from 1 to 8 workers."))
			return
		}
		options := headerarchive.RunOptions{Older: input.Older, All: input.All, RetryFailed: input.RetryFailed, CatchUp: input.CatchUp}
		if input.Positions != nil {
			options.Positions = *input.Positions
		}
		if input.Workers != nil {
			options.Workers = *input.Workers
		}
		if err := options.Validate(); err != nil {
			h.failure(w, invalidQuery(err.Error()))
			return
		}
		status, started := pilot.Start(name, group, options, provider)
		if !started {
			writeProblem(w, http.StatusConflict, &domain.Problem{Code: "archive_running", Message: "A header archive run is already active."})
			return
		}
		writeJSON(w, http.StatusAccepted, status)
	}
}

// groupArchiveSpeed applies a live fetch-speed change to the active archive
// run for the selected provider and group.
func (h searchHandlers) groupArchiveSpeed(w http.ResponseWriter, r *http.Request) {
	pilot := h.options.HeaderArchive
	if pilot == nil {
		writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "archive_disabled", Message: "Set NZBSCOUT_HEADER_ARCHIVE_DIR to enable the header archive pilot."})
		return
	}
	name, group := r.PathValue("name"), r.URL.Query().Get("group")
	if !h.savedArchiveGroup(group) {
		h.failure(w, invalidQuery("Choose a saved Direct search group."))
		return
	}
	if h.configuredProvider(w, name) == nil {
		return
	}
	var input struct {
		Workers *int `json:"workers"`
		Auto    bool `json:"auto"`
	}
	if err := decodeJSON(w, r, &input, false); err != nil {
		h.failure(w, err)
		return
	}
	if input.Auto && input.Workers != nil {
		h.failure(w, invalidQuery("Choose either a fixed fetch speed or Auto."))
		return
	}
	workers := 0
	if input.Workers != nil {
		if *input.Workers < 1 || *input.Workers > headerarchive.MaxFetchWorkers {
			h.failure(w, invalidQuery("Choose a fixed fetch speed from 1 to 8 workers."))
			return
		}
		workers = *input.Workers
	} else if !input.Auto {
		h.failure(w, invalidQuery("Choose a fixed fetch speed or Auto."))
		return
	}
	status, applied := pilot.SetSpeed(name, group, workers, input.Auto)
	if !applied {
		writeProblem(w, http.StatusConflict, &domain.Problem{Code: "archive_not_running", Message: "No header archive run is active for this provider and group."})
		return
	}
	writeJSON(w, http.StatusOK, status)
}

// clearArchiveFailed removes failed range marks so later runs retry them.
func (h searchHandlers) clearArchiveFailed(w http.ResponseWriter, r *http.Request) {
	pilot := h.options.HeaderArchive
	if pilot == nil {
		writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "archive_disabled", Message: "Set NZBSCOUT_HEADER_ARCHIVE_DIR to enable the header archive pilot."})
		return
	}
	name, group := r.PathValue("name"), r.URL.Query().Get("group")
	if !h.savedArchiveGroup(group) {
		h.failure(w, invalidQuery("Choose a saved Direct search group."))
		return
	}
	if h.configuredProvider(w, name) == nil {
		return
	}
	cleared, err := pilot.ClearFailed(name, group)
	if err != nil {
		h.logger.DebugContext(r.Context(), "Clear failed archive ranges failed", "provider", name, "group", group, "error", err)
		writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "archive_index_unavailable", Message: "Could not update the archive index. Check the server logs."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"cleared": cleared})
}
