package search

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/store"
)

func TestDiagnosticReportsSafeHTTPStatusAndEmptySuccess(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var outcome error = &domain.EngineFailure{Code: "redirect", HTTPStatus: 302, Cause: errors.New("fixture-secret-response")}
	engine := stagedEngine{name: "binsearch", search: func(context.Context) ([]domain.Result, error) { return nil, outcome }}
	s := New(nil, []Registration{{Engine: engine, Timeout: time.Second}}, nil, Options{Logger: logger})
	failed, err := s.TestEngine(t.Context(), "binsearch")
	if err != nil || failed.OK || failed.Code != "redirect" || failed.HTTPStatus != 302 || !strings.Contains(failed.Error, "HTTP 302") {
		t.Fatalf("unexpected diagnostic result: %+v (%v)", failed, err)
	}
	outcome = nil
	passed, err := s.TestEngine(t.Context(), "binsearch")
	if err != nil || !passed.OK || passed.Error != "" {
		t.Fatalf("valid empty response failed: %+v (%v)", passed, err)
	}
	output := logs.String()
	for _, want := range []string{`"operation":"diagnostic"`, `"engine":"binsearch"`, `"httpStatus":302`, `"code":"redirect"`, `"outcome":"ok"`, `"count":0`, `"durationMs":`} {
		if !strings.Contains(output, want) {
			t.Errorf("diagnostic logs omitted %s", want)
		}
	}
	if strings.Contains(output+failed.Error, "fixture-secret-response") || strings.Contains(output, "nzbscoutdiagnosticprobe") {
		t.Fatal("diagnostic exposed upstream data or a search term")
	}
}

func TestSearchAndNZBFailuresHaveSeparateOperations(t *testing.T) {
	options := fixtureOptions(t.TempDir())
	var logs bytes.Buffer
	options.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	database, err := store.Open(t.Context(), options.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	engine := stagedEngine{
		name: "binsearch",
		search: func(context.Context) ([]domain.Result, error) {
			return []domain.Result{{Ref: "blocked"}, {Ref: "invalid"}}, nil
		},
		fetch: func(_ context.Context, result domain.Result) ([]byte, error) {
			if result.Ref == "blocked" {
				return nil, &domain.EngineFailure{Code: "http_status", HTTPStatus: 403}
			}
			return []byte("<html>fixture-upstream-body</html>"), nil
		},
	}
	s := New(database, []Registration{{Engine: engine, Timeout: time.Second}}, nil, options)
	job := finishFixtureJob(t, s, database, domain.Query{Header: "fixture-private-header", Password: "fixture-private-password"}, nil)
	for i, want := range []string{"HTTP 403", "usable NZB"} {
		_, _, err := s.NZB(t.Context(), job.Results[i].ID, false)
		var problem *domain.Problem
		if !errors.As(err, &problem) || problem.Code != "nzb_unavailable" || !strings.Contains(problem.Message, want) {
			t.Fatalf("unexpected failure for result %d: %v", i, err)
		}
	}
	output := logs.String()
	for _, want := range []string{`"operation":"search"`, `"operation":"fetch_nzb"`, `"operation":"parse_nzb"`, `"code":"nzb_invalid"`, `"httpStatus":403`, job.ID, job.Results[0].ID, job.Results[1].ID} {
		if !strings.Contains(output, want) {
			t.Errorf("search or NZB logs omitted %s", want)
		}
	}
	for _, private := range []string{"fixture-private-header", "fixture-private-password", "fixture-upstream-body"} {
		if strings.Contains(output, private) {
			t.Fatal("search or NZB logging exposed private input")
		}
	}
}
