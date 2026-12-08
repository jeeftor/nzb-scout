package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nntp"
)

func (h searchHandlers) sampleGroupHeaders(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	provider := h.configuredProvider(w, name)
	if provider == nil {
		return
	}
	var input struct {
		Group     string `json:"group"`
		Positions int    `json:"positions"`
	}
	if err := decodeJSON(w, r, &input, false); err != nil {
		h.failure(w, err)
		return
	}
	if input.Positions < 1 || input.Positions > nntp.MaxSamplePositions {
		h.failure(w, invalidQuery(fmt.Sprintf("Choose between 1 and %d article positions.", nntp.MaxSamplePositions)))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	started := time.Now()
	sample, err := provider.SampleRecentHeaders(ctx, input.Group, input.Positions)
	elapsed := time.Since(started).Milliseconds()
	switch {
	case errors.Is(err, nntp.ErrInvalidGroup):
		h.failure(w, invalidQuery("Enter a valid newsgroup name."))
	case errors.Is(err, nntp.ErrNoGroup):
		writeProblem(w, http.StatusNotFound, &domain.Problem{Code: "group_not_found", Message: "This provider does not carry the newsgroup."})
	case err != nil:
		h.logger.WarnContext(ctx, "NNTP header sample failed", "provider", name, "group", input.Group, "duration_ms", elapsed, "error", err)
		writeProblem(w, http.StatusBadGateway, &domain.Problem{Code: "provider_probe_failed", Message: "Could not read the header sample. Try fewer article positions or check the provider connection."})
	default:
		h.logger.InfoContext(ctx, "NNTP header sample completed", "provider", name, "group", input.Group, "duration_ms", elapsed,
			"positions", sample.SampledPositions, "headers", sample.HeaderCount, "serialized_bytes", sample.SerializedBytes, "overview", sample.Overview)
		writeJSON(w, http.StatusOK, struct {
			nntp.HeaderSample
			DurationMs int64 `json:"durationMs"`
		}{sample, elapsed})
	}
}
