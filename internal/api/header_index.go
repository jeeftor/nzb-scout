package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/headerarchive"
)

func (h searchHandlers) indexDataset(w http.ResponseWriter, r *http.Request) (*headerarchive.IndexPilot, string, string) {
	index := h.options.HeaderIndex
	if index == nil {
		writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "index_disabled", Message: "Set NZBSCOUT_HEADER_ARCHIVE_DIR to enable the header index."})
		return nil, "", ""
	}
	name, group := r.PathValue("name"), r.URL.Query().Get("group")
	if !h.savedArchiveGroup(group) {
		h.failure(w, invalidQuery("Choose a saved Direct search group."))
		return nil, "", ""
	}
	if _, exists := h.options.Providers[name]; !exists {
		writeProblem(w, http.StatusNotFound, &domain.Problem{Code: "not_found", Message: "The NNTP provider was not found."})
		return nil, "", ""
	}
	return index, name, group
}

func (h searchHandlers) groupIndex(w http.ResponseWriter, r *http.Request) {
	index, name, group := h.indexDataset(w, r)
	if index == nil {
		return
	}
	if r.Method == http.MethodPost {
		status, started := index.Start(name, group)
		if !started {
			writeProblem(w, http.StatusConflict, &domain.Problem{Code: "index_running", Message: "A header index job is already active."})
			return
		}
		writeJSON(w, http.StatusAccepted, status)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	status, err := index.Status(ctx, name, group)
	if err != nil {
		h.logger.DebugContext(ctx, "Could not read header index", "error", err)
		writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "index_unavailable", Message: "Could not read the local SQLite header index."})
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (h searchHandlers) rebuildGroupIndex(w http.ResponseWriter, r *http.Request) {
	index, name, group := h.indexDataset(w, r)
	if index == nil {
		return
	}
	status, started := index.StartRebuild(name, group)
	if !started {
		writeProblem(w, http.StatusConflict, &domain.Problem{Code: "index_running", Message: "A header index job is already active."})
		return
	}
	writeJSON(w, http.StatusAccepted, status)
}

func (h searchHandlers) searchGroupIndex(w http.ResponseWriter, r *http.Request) {
	index, name, group := h.indexDataset(w, r)
	if index == nil {
		return
	}
	needle := strings.TrimSpace(r.URL.Query().Get("q"))
	if needle == "" || !validInput(needle, 512) {
		h.failure(w, invalidQuery("Enter a header string up to 512 characters."))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	result, err := index.Search(ctx, name, group, needle)
	if err != nil {
		h.logger.DebugContext(ctx, "Could not look up archived headers", "error", err)
		writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "index_unavailable", Message: "Could not search the local SQLite header index."})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// searchableHeaderGroups reports usable groups for the active Direct search provider.
func (h searchHandlers) searchableHeaderGroups(parent context.Context) []string {
	if h.options.HeaderIndex == nil {
		return nil
	}
	for _, engine := range h.options.Config.Engines {
		if engine.Name != "directsearch" || !engine.Enabled || engine.DisabledReason != "" {
			continue
		}
		for name := range h.options.Providers {
			if !strings.EqualFold(name, engine.Provider) {
				continue
			}
			ctx, cancel := context.WithTimeout(parent, 2*time.Second)
			defer cancel()
			groups, err := h.options.HeaderIndex.SearchableGroups(ctx, name)
			if err != nil {
				h.logger.DebugContext(ctx, "Could not read searchable header groups", "error", err)
			}
			return groups
		}
	}
	return nil
}
