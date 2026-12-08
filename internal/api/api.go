// Package api serves the initial HTTP endpoints and embedded landing page.
package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/search"
	"github.com/jeeftor/nzb-scout/internal/store"
	"github.com/jeeftor/nzb-scout/web"
)

// Options contains the HTTP server's dependency settings.
type Options struct {
	SABURL             string
	SABTimeout         time.Duration
	Logger             *slog.Logger
	Version            VersionInfo
	Search             *search.Service
	Config             *config.Config
	ConfigEditor       *config.Editor
	Providers          map[string]*nntp.Provider
	BaseURL            string
	TrustedUserHeaders []string
	FirstHit           bool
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
	timeout := opts.SABTimeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	client := &http.Client{
		Timeout: timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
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
		statusCode := http.StatusOK
		response := readinessResponse{Status: "ready"}
		if err := database.Ping(r.Context()); err != nil {
			response.Reasons = append(response.Reasons, "The state database is unavailable.")
		}
		if reason := sabReadinessReason(r, client, opts.SABURL); reason != "" {
			response.Reasons = append(response.Reasons, reason)
		}
		if len(response.Reasons) > 0 {
			response.Status = "not_ready"
			statusCode = http.StatusServiceUnavailable
			logger.DebugContext(r.Context(), "service not ready", "reasons", response.Reasons)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(statusCode)
		_ = json.NewEncoder(w).Encode(response)
	})
	if opts.Search != nil {
		mountSearch(mux, database, opts, logger)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		mux.ServeHTTP(w, r)
		// Log the matched pattern so query strings and user-provided paths stay out of logs.
		logger.DebugContext(r.Context(), "request", "method", r.Method, "route", r.Pattern, "duration", time.Since(started))
	})
}

type readinessResponse struct {
	Status  string   `json:"status"`
	Reasons []string `json:"reasons,omitempty"`
}

func sabReadinessReason(r *http.Request, client *http.Client, baseURL string) string {
	if baseURL == "" {
		return "Configure the SABnzbd URL to enable readiness."
	}
	endpoint, err := url.Parse(baseURL)
	if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.Host == "" || endpoint.User != nil {
		return "Configure a valid HTTP or HTTPS SABnzbd URL."
	}
	endpoint = endpoint.JoinPath("api")
	// SABnzbd's public version endpoint only tests reachability. Keep API keys out of its URL.
	endpoint.RawQuery = url.Values{"mode": {"version"}, "output": {"json"}}.Encode()
	endpoint.Fragment = ""
	request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return "Configure a valid HTTP or HTTPS SABnzbd URL."
	}
	response, err := client.Do(request)
	if err != nil {
		return "SABnzbd is unreachable. Check that the configured instance is running."
	}
	defer response.Body.Close()

	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest, http.StatusForbidden:
		return "SABnzbd refused the version request. Check the configured hostname and SABnzbd's host whitelist."
	default:
		return "SABnzbd returned an unsuccessful response to the version request."
	}

	const maxVersionResponse = 4 << 10
	body, err := io.ReadAll(io.LimitReader(response.Body, maxVersionResponse+1))
	var version struct {
		Version string `json:"version"`
	}
	if err != nil || len(body) > maxVersionResponse || json.Unmarshal(body, &version) != nil || strings.TrimSpace(version.Version) == "" {
		return "SABnzbd returned an invalid version response. Check that the configured URL points to SABnzbd."
	}
	return ""
}
