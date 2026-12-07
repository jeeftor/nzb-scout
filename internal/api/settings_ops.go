package api

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/search"
)

func mountSettingsOperations(routes *http.ServeMux, handlers searchHandlers) {
	routes.HandleFunc("GET /api/v1/engines", handlers.listEngines)
	routes.HandleFunc("POST /api/v1/engines/{name}/test", handlers.mutation(handlers.testEngine))
	routes.HandleFunc("GET /api/v1/providers", handlers.listProviders)
	routes.HandleFunc("POST /api/v1/providers/{name}/test", handlers.mutation(handlers.testProvider))
}

type engineMetadata struct {
	Name           string `json:"name"`
	Enabled        bool   `json:"enabled"`
	DisabledReason string `json:"disabledReason,omitempty"`
	Order          int    `json:"order"`
	search.EngineHealth
}

func (h searchHandlers) listEngines(w http.ResponseWriter, _ *http.Request) {
	list := []engineMetadata{}
	if h.options.Config != nil {
		engines := slices.Clone(h.options.Config.Engines)
		slices.SortStableFunc(engines, func(left, right config.Engine) int {
			return cmp.Compare(engineStage(left.Name), engineStage(right.Name))
		})
		for i, engine := range engines {
			status := h.engineStatus(engine)
			status.Order = i + 1
			list = append(list, status)
		}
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

func engineStage(name string) int {
	switch name {
	case "easynews":
		return 1
	case "directsearch":
		return 2
	default:
		return 0
	}
}

func (h searchHandlers) testEngine(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if h.options.Config != nil {
		for _, engine := range h.options.Config.Engines {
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
	}
	writeProblem(w, http.StatusNotFound, &domain.Problem{Code: "not_found", Message: "The search engine was not found."})
}

type providerMetadata struct {
	Name           string `json:"name"`
	Host           string `json:"host"`
	Connections    int    `json:"connections"`
	DisabledReason string `json:"disabledReason,omitempty"`
}

func (h searchHandlers) listProviders(w http.ResponseWriter, _ *http.Request) {
	list := []providerMetadata{}
	if h.options.Config != nil {
		for _, provider := range h.options.Config.Providers {
			list = append(list, providerMetadata{
				Name: provider.Name, Host: provider.Host, Connections: provider.Connections, DisabledReason: provider.DisabledReason,
			})
		}
	}
	writeJSON(w, http.StatusOK, list)
}

func (h searchHandlers) testProvider(w http.ResponseWriter, r *http.Request) {
	provider, exists := h.options.Providers[r.PathValue("name")]
	if !exists {
		writeProblem(w, http.StatusNotFound, &domain.Problem{Code: "not_found", Message: "The NNTP provider was not found."})
		return
	}
	if provider == nil {
		writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "provider_unavailable", Message: "The NNTP provider is disabled. Check its connection settings."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	started := time.Now()
	err := provider.Test(ctx)
	result := search.EngineTest{OK: err == nil, LatencyMs: time.Since(started).Milliseconds()}
	if err != nil {
		result.Error = "Could not connect to or authenticate with the NNTP provider."
	}
	writeJSON(w, http.StatusOK, result)
}
