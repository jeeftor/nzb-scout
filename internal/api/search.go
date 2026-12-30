package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	apispec "github.com/jeeftor/nzb-scout/api"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/download"
	"github.com/jeeftor/nzb-scout/internal/search"
	"github.com/jeeftor/nzb-scout/internal/store"
	"github.com/oklog/ulid/v2"
)

type searchHandlers struct {
	database *store.Store
	service  *search.Service
	options  Options
	logger   *slog.Logger
}

func mountSearch(mux *http.ServeMux, database *store.Store, options Options, logger *slog.Logger) {
	handlers := searchHandlers{database, options.Search, options, logger}
	routes := http.NewServeMux()
	routes.HandleFunc("GET /api/v1/search", handlers.oneShot)
	routes.HandleFunc("HEAD /api/v1/search", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", "GET")
		writeProblem(w, http.StatusMethodNotAllowed, &domain.Problem{Code: "method_not_allowed", Message: "Use GET to start a search."})
	})
	routes.HandleFunc("POST /api/v1/jobs", handlers.mutation(handlers.createJob))
	routes.HandleFunc("GET /api/v1/jobs/{id}", handlers.getJob)
	routes.HandleFunc("GET /api/v1/jobs/{id}/results", handlers.jobResults)
	routes.HandleFunc("GET /api/v1/jobs/{id}/sends", handlers.listJobSends)
	routes.HandleFunc("POST /api/v1/jobs/{id}/repeat", handlers.mutation(handlers.repeatJob))
	routes.HandleFunc("GET /api/v1/jobs/{id}/events", handlers.events)
	routes.HandleFunc("DELETE /api/v1/jobs/{id}", handlers.mutation(handlers.cancelJob))
	routes.HandleFunc("GET /api/v1/results/{id}", handlers.getResult)
	routes.HandleFunc("GET /api/v1/history", handlers.history)
	routes.HandleFunc("DELETE /api/v1/history", handlers.mutation(handlers.clearHistory))
	routes.HandleFunc("GET /api/v1/results/{id}/nzb", handlers.download)
	routes.HandleFunc("GET /api/v1/results/{id}/check", handlers.latestCheck)
	routes.HandleFunc("POST /api/v1/results/{id}/check", handlers.mutation(handlers.startCheck))
	routes.HandleFunc("POST /api/v1/results/{id}/send", handlers.mutation(handlers.send))
	routes.HandleFunc("GET /api/v1/capabilities", handlers.capabilities)
	routes.HandleFunc("GET /api/v1/sab/categories", handlers.categories)
	routes.HandleFunc("GET /api/v1/sab/health", handlers.sabHealth)
	routes.HandleFunc("GET /api/v1/sab/status/{nzoId}", handlers.sabStatus)
	routes.HandleFunc("GET /api/v1/openapi.json", handlers.openAPI)
	if options.ConfigEditor != nil {
		routes.HandleFunc("GET /api/v1/config", handlers.configView)
		routes.HandleFunc("PATCH /api/v1/config", handlers.mutation(handlers.configPatch))
		routes.HandleFunc("POST /api/v1/results/{id}/board-category", handlers.mutation(handlers.rememberBoardCategory))
		mountSetup(routes, handlers)
	}
	if options.Config != nil {
		mountSettingsOperations(routes, handlers)
	}
	mountServer(routes, handlers)
	mux.Handle("/api/v1/", authenticate(routes))
}

func authenticate(next http.Handler) http.Handler { return next }

type oneShotResponse struct {
	Job     *domain.Job         `json:"job"`
	Results []domain.Result     `json:"results"`
	Hit     *domain.Hit         `json:"hit,omitempty"`
	Sent    *domain.SendRecord  `json:"sent,omitempty"`
	Check   *domain.CheckReport `json:"check,omitempty"`
	Error   *domain.Problem     `json:"error,omitempty"`
}

func (h searchHandlers) oneShot(w http.ResponseWriter, r *http.Request) {
	query, send, check, wait, err := parseOneShot(r.URL.RawQuery, h.options.FirstHit)
	if err != nil {
		h.failure(w, err)
		return
	}
	if send != nil || check {
		if !h.allowMutation(w, r) {
			return
		}
	}
	if send != nil {
		send.User = h.user(r)
	}
	release := h.service.HoldHistory()
	defer release()
	start := h.service.Start
	if check {
		start = h.service.StartChecked
	}
	job, done, err := start(r.Context(), query, send)
	if err != nil {
		h.failure(w, err)
		return
	}
	w.Header().Set("Location", "/api/v1/jobs/"+job.ID)
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	case <-r.Context().Done():
		return
	}
	job, err = h.service.Job(r.Context(), job.ID)
	if err != nil {
		h.failure(w, err)
		return
	}
	if job.Status == "running" {
		select {
		case <-done:
			job, err = h.service.Job(r.Context(), job.ID)
			if err != nil {
				h.failure(w, err)
				return
			}
		default:
		}
	}
	response := oneShotResponse{Job: job, Results: job.Results, Hit: job.Hit, Error: job.Error}
	if check && job.Hit != nil {
		response.Check, err = h.service.LatestCheck(r.Context(), job.Hit.ResultID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			h.logger.Warn("Could not read requested completeness check", "jobId", job.ID, "error", err)
		}
	}
	if job.Send != nil {
		response.Sent = job.Send.Record
		if job.Send.Error != nil {
			response.Error = job.Send.Error
		}
	}
	status := http.StatusOK
	switch {
	case job.Status == "running":
		status = http.StatusAccepted
	case job.Status == "cancelled":
		status = http.StatusConflict
		response.Error = &domain.Problem{Code: "cancelled", Message: "The search was cancelled."}
	case job.Error != nil && job.Error.Code == "state_unavailable":
		writeProblem(w, http.StatusServiceUnavailable, response.Error)
		return
	case response.Error != nil:
		status = http.StatusBadGateway
	case len(job.Results) == 0:
		status = http.StatusNotFound
	}
	writeJSON(w, status, response)
}

func (h searchHandlers) createJob(w http.ResponseWriter, r *http.Request) {
	var input json.RawMessage
	if err := decodeJSON(w, r, &input, false); err != nil {
		h.failure(w, err)
		return
	}
	query, err := parseJobInput(input, h.options.FirstHit)
	if err != nil {
		h.failure(w, err)
		return
	}
	h.startJob(w, r, query)
}

func (h searchHandlers) repeatJob(w http.ResponseWriter, r *http.Request) {
	release := h.service.HoldHistory()
	defer release()
	job, err := h.service.Job(r.Context(), r.PathValue("id"))
	if err != nil {
		h.failure(w, err)
		return
	}
	h.startJob(w, r, job.Query)
}

func (h searchHandlers) startJob(w http.ResponseWriter, r *http.Request, query domain.Query) {
	job, _, err := h.service.Start(r.Context(), query, nil)
	if err != nil {
		h.failure(w, err)
		return
	}
	w.Header().Set("Location", "/api/v1/jobs/"+job.ID)
	writeJSON(w, http.StatusCreated, job)
}

func (h searchHandlers) getJob(w http.ResponseWriter, r *http.Request) {
	job, err := h.service.Job(r.Context(), r.PathValue("id"))
	if err != nil {
		h.failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (h searchHandlers) jobResults(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		h.failure(w, invalidQuery("The result page query string is invalid."))
		return
	}
	limit := 100
	if values.Has("limit") {
		limit, err = strconv.Atoi(values.Get("limit"))
		if err != nil || limit < 1 || limit > 500 {
			h.failure(w, invalidQuery("Set limit to a whole number from 1 to 500."))
			return
		}
	}
	cursor := values.Get("cursor")
	if cursor != "" {
		if _, err := ulid.ParseStrict(cursor); err != nil {
			h.failure(w, invalidQuery("Use a result cursor returned by the API."))
			return
		}
	}
	page, err := h.database.JobResults(r.Context(), r.PathValue("id"), limit, cursor)
	if errors.Is(err, store.ErrInvalidResultCursor) {
		h.failure(w, invalidQuery("Use a result cursor returned by this job."))
		return
	}
	if err != nil {
		h.failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (h searchHandlers) listJobSends(w http.ResponseWriter, r *http.Request) {
	sends, err := h.database.JobSends(r.Context(), r.PathValue("id"))
	if err != nil {
		h.failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sends)
}

func (h searchHandlers) cancelJob(w http.ResponseWriter, r *http.Request) {
	if err := h.service.Cancel(r.Context(), r.PathValue("id")); err != nil {
		h.failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h searchHandlers) getResult(w http.ResponseWriter, r *http.Request) {
	result, err := h.database.GetResult(r.Context(), r.PathValue("id"))
	if err != nil {
		h.failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h searchHandlers) download(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		h.failure(w, invalidQuery("The export query string is invalid."))
		return
	}
	include, err := flag(values, "include_password")
	if err != nil {
		h.failure(w, err)
		return
	}
	data, filename, err := h.service.NZB(r.Context(), r.PathValue("id"), include)
	if err != nil {
		h.failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/x-nzb")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (h searchHandlers) send(w http.ResponseWriter, r *http.Request) {
	var input sendInput
	if err := decodeJSON(w, r, &input, true); err != nil {
		h.failure(w, err)
		return
	}
	options, err := input.options()
	if err != nil {
		h.failure(w, err)
		return
	}
	options.User = h.user(r)
	record, err := h.service.Send(r.Context(), r.PathValue("id"), options)
	if err != nil {
		h.failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, record)
}

func (h searchHandlers) rememberBoardCategory(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Category string `json:"category"`
	}
	if err := decodeJSON(w, r, &input, true); err != nil {
		h.failure(w, err)
		return
	}
	if !validInput(input.Category, 128) || strings.TrimSpace(input.Category) == "" || input.Category == "*" {
		h.failure(w, invalidQuery("Choose a category to remember."))
		return
	}
	result, err := h.database.GetResult(r.Context(), r.PathValue("id"))
	if err != nil {
		h.failure(w, err)
		return
	}
	job, err := h.service.Job(r.Context(), result.JobID)
	if err != nil {
		h.failure(w, err)
		return
	}
	board := job.Query.SourceBoard
	if !sourcePermalink.MatchString(job.Query.SourceURL) || !domain.ValidSourceBoard(board) {
		h.failure(w, invalidQuery("This search has no abook.link board."))
		return
	}
	if h.options.Config != nil {
		visible := h.options.Config.Downloads().VisibleCategories
		if len(visible) > 0 && !slices.Contains(visible, input.Category) {
			h.failure(w, invalidQuery("Choose a visible category."))
			return
		}
	}
	categories, err := h.service.Categories(r.Context())
	if err != nil {
		h.failure(w, search.SendProblem(err))
		return
	}
	if !slices.Contains(categories, input.Category) {
		h.failure(w, invalidQuery("This category is no longer available in "+h.service.Downloader().Label()+"."))
		return
	}
	if err := h.options.ConfigEditor.RememberAbookCategory(board, input.Category); err != nil {
		h.configFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h searchHandlers) categories(w http.ResponseWriter, r *http.Request) {
	categories, err := h.service.Categories(r.Context())
	if err != nil {
		h.failure(w, search.SendProblem(err))
		return
	}
	if categories == nil {
		categories = []string{}
	}
	writeJSON(w, http.StatusOK, categories)
}

func (h searchHandlers) capabilities(w http.ResponseWriter, r *http.Request) {
	result := struct {
		DownloadClient           string   `json:"downloadClient"`
		SABConfigured            bool     `json:"sabConfigured"`
		ChecksAvailable          bool     `json:"checksAvailable"`
		SABDefaultCategory       string   `json:"sabDefaultCategory,omitempty"`
		SABVisibleCategories     []string `json:"sabVisibleCategories,omitempty"`
		SABAbookCategoryMappings []string `json:"sabAbookCategoryMappings,omitempty"`
		SABCanRememberBoard      bool     `json:"sabCanRememberBoard,omitempty"`
		DirectArchiveGroups      []string `json:"directArchiveGroups,omitempty"`
	}{
		DownloadClient:  string(h.service.Downloader()),
		SABConfigured:   h.service.DownloaderConfigured(),
		ChecksAvailable: h.service.ValidateCheckProviders(nil) == nil,
	}
	if h.options.Config != nil {
		downloads := h.options.Config.Downloads()
		result.SABDefaultCategory = downloads.Category
		result.SABVisibleCategories = downloads.VisibleCategories
		result.SABAbookCategoryMappings = downloads.AbookCategoryMappings
		result.DirectArchiveGroups = h.searchableHeaderGroups(r.Context())
	}
	if editor := h.options.ConfigEditor; editor != nil {
		if mappings, editable, err := editor.AbookCategoryMappings(); err == nil {
			result.SABAbookCategoryMappings = mappings
			result.SABCanRememberBoard = editable && result.SABConfigured
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func (h searchHandlers) sabHealth(w http.ResponseWriter, r *http.Request) {
	result := struct {
		Status  string `json:"status"`
		Message string `json:"message,omitempty"`
	}{Status: "available"}
	if err := h.service.TestDownloader(r.Context()); err != nil {
		result.Status = "unavailable"
		client := h.service.Downloader()
		switch search.SendProblem(err).Code {
		case download.CodeNotConfigured:
			result.Status = "not_configured"
			result.Message = "Connect " + client.Label() + " to send NZBs."
		case download.CodeRejected:
			result.Message = "SABnzbd refused the request. Check the full API key and API permissions."
			if client == download.NZBGet {
				result.Message = "NZBGet refused the request. Check the username, password and their permissions."
			}
		default:
			result.Message = "Could not verify the " + client.Label() + " connection. Check the address and that the instance is running."
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func (h searchHandlers) sabStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("nzoId")
	if !validInput(id, 256) {
		h.failure(w, invalidQuery("The download job ID is invalid."))
		return
	}
	status, err := h.service.Status(r.Context(), id)
	if err != nil {
		h.failure(w, search.SendProblem(err))
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (h searchHandlers) openAPI(w http.ResponseWriter, _ *http.Request) {
	data, err := apispec.JSON()
	if err != nil {
		h.failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

func (h searchHandlers) mutation(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.allowMutation(w, r) {
			next(w, r)
		}
	}
}

func (h searchHandlers) allowMutation(w http.ResponseWriter, r *http.Request) bool {
	return allowSameOrigin(w, r, h.options.BaseURL)
}

func allowSameOrigin(w http.ResponseWriter, r *http.Request, baseURL string) bool {
	origin := "http://" + r.Host
	if r.TLS != nil {
		origin = "https://" + r.Host
	}
	if public, err := url.Parse(baseURL); err == nil && public.Host != "" {
		origin = public.Scheme + "://" + public.Host
	}
	for header, allowed := range map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"} {
		for _, value := range r.Header.Values(header) {
			if value != allowed {
				writeProblem(w, http.StatusForbidden, &domain.Problem{Code: "cross_origin", Message: "Open nzb-scout at its configured URL. If you use a reverse proxy, set NZBSCOUT_SERVER_BASE_URL to the URL in your browser."})
				return false
			}
		}
	}
	return true
}

func (h searchHandlers) user(r *http.Request) string {
	for _, name := range h.options.TrustedUserHeaders {
		if user := r.Header.Get(name); user != "" && validInput(user, 256) {
			return user
		}
	}
	return ""
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any, optional bool) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		if optional && errors.Is(err, io.EOF) {
			return nil
		}
		return decodingProblem(err)
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return decodingProblem(err)
	}
	return nil
}

func decodingProblem(err error) *domain.Problem {
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		return &domain.Problem{Code: "body_too_large", Message: "The request body must be at most 1 MiB."}
	}
	return invalidQuery("Send a single JSON object with valid fields.")
}

func (h searchHandlers) failure(w http.ResponseWriter, err error) {
	var problem *domain.Problem
	if errors.As(err, &problem) {
		status := http.StatusBadRequest
		switch problem.Code {
		case "busy", "engine_unavailable", "check_unavailable", download.CodeNotConfigured:
			status = http.StatusServiceUnavailable
		case "body_too_large":
			status = http.StatusRequestEntityTooLarge
		case "archive_password_unavailable", "send_in_progress", "check_in_progress", "history_busy":
			status = http.StatusConflict
		case "nzb_unavailable", download.CodeRejected, download.CodeUnreachable, download.CodeSendUnknown:
			status = http.StatusBadGateway
		case "internal_error":
			status = http.StatusInternalServerError
		}
		writeProblem(w, status, problem)
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, http.StatusNotFound, &domain.Problem{Code: "not_found", Message: "The requested job or result was not found."})
		return
	}
	h.logger.Error("Could not complete API request", "error", err)
	writeProblem(w, http.StatusInternalServerError, &domain.Problem{Code: "internal_error", Message: "The request could not be completed. Check the server logs."})
}

func writeProblem(w http.ResponseWriter, status int, problem *domain.Problem) {
	writeJSON(w, status, struct {
		Error *domain.Problem `json:"error"`
	}{problem})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
