// Package api serves the initial HTTP endpoints and embedded landing page.
package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jeeftor/nzb-scout/internal/abook"
	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/headerarchive"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/search"
	"github.com/jeeftor/nzb-scout/internal/store"
	"github.com/jeeftor/nzb-scout/web"
)

// Options contains the HTTP server's dependency settings.
type Options struct {
	Logger       *slog.Logger
	Version      VersionInfo
	Search       *search.Service
	Config       *config.Config
	ConfigEditor *config.Editor
	Abook        *abook.Client
	// ProwlarrSync re-reads the Prowlarr indexer list and returns how many engines it added.
	ProwlarrSync       func(context.Context) (int, error)
	HeaderArchive      *headerarchive.Pilot
	HeaderIndex        *headerarchive.IndexPilot
	Providers          map[string]*nntp.Provider
	BaseURL            string
	TrustedUserHeaders []string
	FirstHit           bool
	// Restart asks the process to shut down cleanly after the restart
	// endpoint responds. Nil disables POST /api/v1/server/restart.
	Restart func()
}

// VersionInfo describes the currently running build.
type VersionInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"buildDate"`
}

// NewHandler constructs the local service routes. Readiness probes run on request.
func NewHandler(database *store.Store, opts Options) http.Handler {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	mux := http.NewServeMux()
	if frontend, err := web.Frontend(opts.BaseURL); err != nil {
		logger.Error("load embedded web UI", "error", err)
	} else if frontend != nil {
		mux.Handle("/", frontend)
	} else {
		page, pageErr := web.Placeholder(opts.Version.Version)
		if pageErr != nil {
			logger.Error("render landing page", "error", pageErr)
		}
		mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
			if pageErr != nil {
				http.Error(w, "The landing page is unavailable.", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, page)
		})
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(opts.Version)
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := database.Ping(r.Context()); err != nil {
			response := readinessResponse{Status: "not_ready", Reasons: []string{"The state database is unavailable."}}
			logger.DebugContext(r.Context(), "service not ready", "reasons", response.Reasons)
			writeJSON(w, http.StatusServiceUnavailable, response)
			return
		}
		writeJSON(w, http.StatusOK, readinessResponse{Status: "ready"})
	})
	mountAbook(mux, opts.Abook, opts.BaseURL)
	mountMCP(mux, database, opts, logger)
	if opts.Search != nil {
		mountSearch(mux, database, opts, logger)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		// Limit embedding to the app itself and the abook.link forum integration.
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'self' https://abook.link")
		mux.ServeHTTP(w, r)
		// Log the matched pattern so query strings and user-provided paths stay out of logs.
		logger.DebugContext(r.Context(), "request", "method", r.Method, "route", r.Pattern, "duration", time.Since(started))
	})
}

type readinessResponse struct {
	Status  string   `json:"status"`
	Reasons []string `json:"reasons,omitempty"`
}
