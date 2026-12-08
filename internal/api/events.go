package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/oklog/ulid/v2"
)

func (h searchHandlers) events(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeProblem(w, http.StatusMethodNotAllowed, &domain.Problem{Code: "method_not_allowed", Message: "Use GET to subscribe to events."})
		return
	}
	id := r.PathValue("id")
	job, stream, unsubscribe, err := h.service.SnapshotAndSubscribe(r.Context(), id)
	if err != nil {
		h.failure(w, err)
		return
	}
	defer unsubscribe()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	if err := writeEvent(w, controller, "snapshot", job); err != nil {
		return
	}
	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case event, ok := <-stream:
			if !ok || writeEvent(w, controller, event.Name, event.Data) != nil {
				return
			}
		case <-keepalive.C:
			if err := writeFrame(w, controller, ": keepalive\n\n"); err != nil {
				return
			}
		}
	}
}

func writeEvent(w http.ResponseWriter, controller *http.ResponseController, name string, data any) error {
	body, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return writeFrame(w, controller, fmt.Sprintf("event: %s\ndata: %s\n\n", name, body))
}

func writeFrame(w http.ResponseWriter, controller *http.ResponseController, frame string) error {
	_ = controller.SetWriteDeadline(time.Now().Add(5 * time.Second))
	defer func() { _ = controller.SetWriteDeadline(time.Time{}) }()
	if _, err := io.WriteString(w, frame); err != nil {
		return err
	}
	return controller.Flush()
}

func (h searchHandlers) history(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		h.failure(w, invalidQuery("The history query string is invalid."))
		return
	}
	limit := 50
	if values.Has("limit") {
		limit, err = strconv.Atoi(values.Get("limit"))
		if err != nil || limit < 1 || limit > 200 {
			h.failure(w, invalidQuery("Set limit to a whole number from 1 to 200."))
			return
		}
	}
	cursor := values.Get("cursor")
	if cursor != "" {
		if _, err := ulid.ParseStrict(cursor); err != nil {
			h.failure(w, invalidQuery("Use a history cursor returned by the API."))
			return
		}
	}
	query := strings.TrimSpace(values.Get("q"))
	if !validInput(query, 512) {
		h.failure(w, invalidQuery("The history filter is invalid."))
		return
	}
	page, err := h.database.History(r.Context(), limit, cursor, query)
	if err != nil {
		h.failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (h searchHandlers) clearHistory(w http.ResponseWriter, r *http.Request) {
	if err := h.service.ClearHistory(r.Context()); err != nil {
		h.failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
