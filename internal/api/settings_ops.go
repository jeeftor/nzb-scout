package api

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/search"
)

func mountSettingsOperations(routes *http.ServeMux, handlers searchHandlers) {
	routes.HandleFunc("GET /api/v1/header-archive", handlers.headerInventory)
	routes.HandleFunc("GET /api/v1/providers/{name}/groups/index", handlers.groupIndex)
	routes.HandleFunc("POST /api/v1/providers/{name}/groups/index", handlers.mutation(handlers.groupIndex))
	routes.HandleFunc("POST /api/v1/providers/{name}/groups/index/rebuild", handlers.mutation(handlers.rebuildGroupIndex))
	routes.HandleFunc("GET /api/v1/providers/{name}/groups/index/search", handlers.searchGroupIndex)
	routes.HandleFunc("GET /api/v1/header-archive/activity", handlers.headerActivity)
	routes.HandleFunc("GET /api/v1/providers/{name}/groups/archive/dates", handlers.groupArchiveTimeline)
	routes.HandleFunc("GET /api/v1/engines", handlers.listEngines)
	routes.HandleFunc("POST /api/v1/prowlarr/sync", handlers.mutation(handlers.syncProwlarr))
	routes.HandleFunc("POST /api/v1/engines/{name}/test", handlers.mutation(handlers.testEngine))
	routes.HandleFunc("GET /api/v1/providers", handlers.listProviders)
	routes.HandleFunc("POST /api/v1/providers/{name}/test", handlers.mutation(handlers.testProvider))
	routes.HandleFunc("POST /api/v1/providers/{name}/groups/coverage", handlers.mutation(handlers.checkGroupCoverage))
	routes.HandleFunc("POST /api/v1/providers/{name}/groups/sample", handlers.mutation(handlers.sampleGroupHeaders))
	routes.HandleFunc("GET /api/v1/providers/{name}/groups/archive", handlers.groupArchive)
	routes.HandleFunc("POST /api/v1/providers/{name}/groups/archive", handlers.mutation(handlers.groupArchive))
	routes.HandleFunc("DELETE /api/v1/providers/{name}/groups/archive", handlers.mutation(handlers.groupArchive))
	routes.HandleFunc("POST /api/v1/providers/{name}/groups/archive/speed", handlers.mutation(handlers.groupArchiveSpeed))
	routes.HandleFunc("DELETE /api/v1/providers/{name}/groups/archive/failed", handlers.mutation(handlers.clearArchiveFailed))
}

type engineMetadata struct {
	Name           string `json:"name"`
	Enabled        bool   `json:"enabled"`
	DisabledReason string `json:"disabledReason,omitempty"`
	Order          int    `json:"order"`
	search.EngineHealth
}

// configuredEngines lists the configured engines followed by the synced ones, in stage order.
func (h searchHandlers) configuredEngines() []config.Engine {
	if h.options.Config == nil {
		return nil
	}
	list := slices.Clone(h.options.Config.Engines)
	if h.service != nil {
		stages := []string{"first", "next", "last"}
		for _, registration := range h.service.SyncedEngines() {
			list = append(list, config.Engine{
				Name: registration.Engine.Name(), Enabled: true, Stage: stages[min(max(registration.Stage, 0), 2)],
			})
		}
	}
	slices.SortStableFunc(list, func(left, right config.Engine) int {
		return cmp.Compare(left.StageOrder(), right.StageOrder())
	})
	return list
}

func (h searchHandlers) listEngines(w http.ResponseWriter, _ *http.Request) {
	list := []engineMetadata{}
	for i, engine := range h.configuredEngines() {
		status := h.engineStatus(engine)
		status.Order = i + 1
		list = append(list, status)
	}
	writeJSON(w, http.StatusOK, list)
}

func (h searchHandlers) engineStatus(engine config.Engine) engineMetadata {
	health, registered := h.service.EngineHealth(engine.Name)
	status := engineMetadata{Name: engine.Name}
	switch {
	case !engine.Enabled:
		status.DisabledReason = "Disabled in configuration."
	case engine.DisabledReason != "":
		status.DisabledReason = engine.DisabledReason
	case !registered:
		status.DisabledReason = "This search engine is not available in this milestone."
	default:
		status.Enabled = true
		status.EngineHealth = health
	}
	return status
}

func (h searchHandlers) testEngine(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	for _, engine := range h.configuredEngines() {
		if engine.Name != name {
			continue
		}
		status := h.engineStatus(engine)
		if !status.Enabled {
			writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "engine_unavailable", Message: status.DisabledReason})
			return
		}
		result, err := h.service.TestEngine(r.Context(), name)
		if err != nil {
			h.failure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
		return
	}
	writeProblem(w, http.StatusNotFound, &domain.Problem{Code: "not_found", Message: "The search engine was not found."})
}

type providerMetadata struct {
	Name           string `json:"name"`
	Host           string `json:"host"`
	Connections    int    `json:"connections"`
	DisabledReason string `json:"disabledReason,omitempty"`
	Overview       string `json:"overview,omitempty"`
}

func (h searchHandlers) listProviders(w http.ResponseWriter, _ *http.Request) {
	list := []providerMetadata{}
	if h.options.Config != nil {
		for _, provider := range h.options.Config.Providers {
			metadata := providerMetadata{
				Name: provider.Name, Host: provider.Host, Connections: provider.Connections, DisabledReason: provider.DisabledReason,
			}
			if live := h.options.Providers[provider.Name]; live != nil {
				metadata.Overview = live.OverviewMode()
			}
			list = append(list, metadata)
		}
	}
	writeJSON(w, http.StatusOK, list)
}

func (h searchHandlers) configuredProvider(w http.ResponseWriter, name string) *nntp.Provider {
	provider, exists := h.options.Providers[name]
	if !exists {
		writeProblem(w, http.StatusNotFound, &domain.Problem{Code: "not_found", Message: "The NNTP provider was not found."})
		return nil
	}
	if provider == nil {
		writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "provider_unavailable", Message: "The NNTP provider is disabled. Check its connection settings."})
	}
	return provider
}

func (h searchHandlers) testProvider(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	provider := h.configuredProvider(w, name)
	if provider == nil {
		return
	}
	var input struct {
		Group string `json:"group"`
	}
	if err := decodeJSON(w, r, &input, true); err != nil {
		h.failure(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	started := time.Now()
	stage := "connection"
	err := provider.Test(ctx)
	result := search.EngineTest{OK: err == nil, LatencyMs: time.Since(started).Milliseconds()}
	if err != nil {
		result.Error = "Could not connect to or authenticate with the NNTP provider."
	} else if input.Group != "" {
		stage = "overview"
		result.Overview, err = provider.ProbeOverview(ctx, input.Group)
		if err != nil {
			result.OverviewError = "Could not verify overview support for this group."
		}
	}
	attrs := []slog.Attr{
		slog.String("provider", name), slog.String("stage", stage),
		slog.Int64("connectMs", result.LatencyMs), slog.Int64("durationMs", time.Since(started).Milliseconds()),
	}
	if err != nil {
		h.logger.LogAttrs(ctx, slog.LevelWarn, "NNTP provider test failed", append(attrs, slog.Any("error", err))...)
	} else {
		if result.Overview != "" {
			attrs = append(attrs, slog.String("overview", result.Overview))
		}
		h.logger.LogAttrs(ctx, slog.LevelInfo, "NNTP provider test passed", attrs...)
	}
	writeJSON(w, http.StatusOK, result)
}

type groupCoverageResponse struct {
	EstimatedArticles int64     `json:"estimatedArticles"`
	FirstArticle      int64     `json:"firstArticle,omitempty,string"`
	LastArticle       int64     `json:"lastArticle,omitempty,string"`
	OldestObservedAt  time.Time `json:"oldestObservedAt,omitzero"`
	NewestObservedAt  time.Time `json:"newestObservedAt,omitzero"`
	SampleIncomplete  bool      `json:"sampleIncomplete,omitempty"`
}

func (h searchHandlers) checkGroupCoverage(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	provider := h.configuredProvider(w, name)
	if provider == nil {
		return
	}
	var input struct {
		Group string `json:"group"`
	}
	if err := decodeJSON(w, r, &input, false); err != nil {
		h.failure(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	started := time.Now()
	coverage, err := provider.ProbeGroup(ctx, input.Group)
	if errors.Is(err, nntp.ErrInvalidGroup) {
		h.failure(w, invalidQuery("Enter a valid newsgroup name."))
		return
	}
	attrs := []slog.Attr{
		slog.String("provider", name), slog.String("group", input.Group),
		slog.Int64("durationMs", time.Since(started).Milliseconds()),
		slog.Int64("estimatedArticles", coverage.EstimatedArticles),
	}
	if method := provider.OverviewMode(); method != "" {
		attrs = append(attrs, slog.String("overview", method))
	}
	if err != nil {
		h.logger.LogAttrs(ctx, slog.LevelWarn, "NNTP group coverage check failed", append(attrs, slog.Any("error", err))...)
		if errors.Is(err, nntp.ErrNoGroup) {
			writeProblem(w, http.StatusNotFound, &domain.Problem{Code: "group_not_found", Message: "This provider does not carry the newsgroup."})
			return
		}
		if coverage.EstimatedArticles == 0 {
			writeProblem(w, http.StatusBadGateway, &domain.Problem{Code: "provider_probe_failed", Message: "Could not read the newsgroup from the NNTP provider. Test its connection in Settings or check the server logs."})
			return
		}
	} else {
		h.logger.LogAttrs(ctx, slog.LevelInfo, "NNTP group coverage check passed", attrs...)
	}
	writeJSON(w, http.StatusOK, groupCoverageResponse{
		EstimatedArticles: coverage.EstimatedArticles,
		FirstArticle:      coverage.FirstArticle,
		LastArticle:       coverage.LastArticle,
		OldestObservedAt:  coverage.OldestObservedAt,
		NewestObservedAt:  coverage.NewestObservedAt,
		SampleIncomplete:  err != nil,
	})
}
