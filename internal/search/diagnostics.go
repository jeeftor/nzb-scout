package search

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

func describeEngineFailure(ctxErr, err error, fallback string) *domain.EngineFailure {
	switch {
	case errors.Is(ctxErr, context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		return &domain.EngineFailure{Code: "timeout"}
	case errors.Is(ctxErr, context.Canceled) || errors.Is(err, context.Canceled):
		return &domain.EngineFailure{Code: "cancelled"}
	}
	var classified *domain.EngineFailure
	if errors.As(err, &classified) && classified != nil {
		return classified
	}
	return &domain.EngineFailure{Code: fallback}
}

func (s *Service) logNZBOutcome(result *domain.Result, operation string, started time.Time, failure *domain.EngineFailure) *domain.EngineFailure {
	engine := ""
	if len(result.Engines) > 0 {
		engine = result.Engines[0]
	}
	s.logEngineOutcome(engine, operation, result.JobID, result.ID, time.Since(started).Milliseconds(), 1, failure)
	return failure
}

func (s *Service) logEngineOutcome(engine, operation, jobID, resultID string, duration int64, count int, failure *domain.EngineFailure) {
	if s.options.Logger == nil || (failure != nil && failure.Code == "cancelled") {
		return
	}
	attrs := []slog.Attr{slog.String("engine", engine), slog.String("operation", operation), slog.Int64("durationMs", duration)}
	if jobID != "" {
		attrs = append(attrs, slog.String("jobId", jobID))
	}
	if resultID != "" {
		attrs = append(attrs, slog.String("resultId", resultID))
	}
	if failure == nil {
		attrs = append(attrs, slog.String("outcome", "ok"), slog.Int("count", count))
		if operation == "diagnostic" {
			s.options.Logger.LogAttrs(context.Background(), slog.LevelInfo, "Search engine test passed", attrs...)
			return
		}
		s.options.Logger.LogAttrs(context.Background(), slog.LevelDebug, "Search engine completed", attrs...)
		return
	}
	attrs = append(attrs, slog.String("code", failure.Code), slog.String("reason", failure.Error()))
	if failure.HTTPStatus > 0 {
		attrs = append(attrs, slog.Int("httpStatus", failure.HTTPStatus))
	}
	s.options.Logger.LogAttrs(context.Background(), slog.LevelWarn, "Search engine failure", attrs...)
}
