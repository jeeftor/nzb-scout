package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

func TestJobRoundTripPreservesCacheAndConfirmedSend(t *testing.T) {
	ctx := t.Context()
	dataDir := t.TempDir()
	database, err := Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	createdAt := time.Date(2026, 1, 1, 0, 0, 0, 5, time.UTC)
	job := domain.Job{
		ID: "job", Status: "running", CreatedAt: createdAt,
		Query:   domain.Query{Header: "ABC", Title: "Title", Password: "fixture-archive-password", FirstHit: true},
		Engines: map[string]domain.EngineState{"nzbindex": {Status: "searching"}},
		Send:    &domain.SendOutcome{Status: "pending"},
	}
	if err := database.CreateJob(ctx, &job); err != nil {
		t.Fatal(err)
	}

	completeness := 99.5
	job.Results = []domain.Result{
		{ID: "z-first", JobID: job.ID, Engines: []string{"nzbindex"}, Ref: "42", Subject: "[ABC] file",
			Poster: "fixture", PostedAt: createdAt, Size: 123, Files: 2, Groups: []string{"alt.binaries.fixture"}, Complete: &completeness},
		{ID: "a-second", JobID: job.ID, Engines: []string{"nzbindex"}, Ref: "43", PostedAt: createdAt},
	}
	if err := database.SaveJob(ctx, &job); err != nil {
		t.Fatal(err)
	}
	if err := database.SaveResultCache(ctx, job.Results[0].ID, "cache-sha", "message-set-hash"); err != nil {
		t.Fatal(err)
	}

	finishedAt := createdAt.Add(time.Second)
	record := &domain.SendRecord{ID: "send", ResultID: job.Results[0].ID, NzoID: "nzo", Name: "Title", SentAt: finishedAt, Status: "paused", Paused: true}
	job.Status, job.FinishedAt = "done", &finishedAt
	job.Engines["nzbindex"] = domain.EngineState{Status: "found", Count: 2, DurationMs: 15}
	job.Hit = &domain.Hit{Engine: "nzbindex", ResultID: record.ResultID}
	job.Send = &domain.SendOutcome{Status: "sent", Record: record}
	if err := database.SaveJob(ctx, &job); err != nil {
		t.Fatal(err)
	}
	if err := database.SaveJob(ctx, &job); !errors.Is(err, ErrJobState) {
		t.Fatalf("updating terminal job returned %v", err)
	}
	var nzoID string
	if err := database.db.QueryRowContext(ctx, "SELECT nzo_id FROM sends WHERE id = 'send'").Scan(&nzoID); err != nil || nzoID != "nzo" {
		t.Fatalf("terminal update did not record its send: %q, error = %v", nzoID, err)
	}
	if err := database.RecordSend(ctx, record); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.RecoverJobs(ctx); err != nil {
		t.Fatal(err)
	}
	loaded, err := reopened.GetJob(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Status != "done" || loaded.FinishedAt == nil || !loaded.FinishedAt.Equal(finishedAt) ||
		!reflect.DeepEqual(loaded.Query, job.Query) || loaded.Hit == nil || *loaded.Hit != *job.Hit ||
		loaded.Send == nil || loaded.Send.Status != "sent" || loaded.Send.Record == nil || loaded.Send.Record.NzoID != "nzo" {
		t.Fatalf("unexpected job after reopen: %+v", loaded)
	}
	if len(loaded.Results) != 2 || loaded.Results[0].ID != "z-first" || loaded.Results[1].ID != "a-second" {
		t.Fatalf("results did not retain their search order: %+v", loaded.Results)
	}
	result, err := reopened.GetResult(ctx, record.ResultID)
	if err != nil {
		t.Fatal(err)
	}
	if result.Ref != "42" || result.Files != 2 || result.Size != 123 || !result.NZBReady ||
		result.SHA256 != "cache-sha" || result.MsgsetHash != "message-set-hash" || result.Complete == nil || *result.Complete != completeness {
		t.Fatalf("unexpected result after reopen: %+v", result)
	}
	var sendCount int
	if err := reopened.db.QueryRowContext(ctx, "SELECT count(*) FROM sends WHERE id = 'send'").Scan(&sendCount); err != nil || sendCount != 1 {
		t.Fatalf("confirmed sends = %d, error = %v", sendCount, err)
	}
	public, err := json.Marshal(loaded)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(public, []byte(job.Query.Password)) || bytes.Contains(public, []byte("message-set-hash")) {
		t.Fatal("public job exposed private stored fields")
	}
	if _, err := reopened.GetJob(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing job returned %v", err)
	}
	if _, err := reopened.GetResult(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing result returned %v", err)
	}
	if err := reopened.SaveResultCache(ctx, "missing", "cache-sha", "message-set-hash"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("updating missing result returned %v", err)
	}
}

func TestSaveJobRollsBackIfConfirmedSendCannotBeRecorded(t *testing.T) {
	ctx := t.Context()
	database, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	job := domain.Job{ID: "job", Status: "running", CreatedAt: time.Now(), Send: &domain.SendOutcome{Status: "sending"}}
	if err := database.CreateJob(ctx, &job); err != nil {
		t.Fatal(err)
	}

	job.Status = "done"
	job.Results = []domain.Result{{ID: "result", JobID: job.ID}}
	job.Send = &domain.SendOutcome{Status: "sent", Record: &domain.SendRecord{ID: "send", ResultID: "missing"}}
	if err := database.SaveJob(ctx, &job); err == nil {
		t.Fatal("expected the send's missing result to prevent saving the job")
	}
	loaded, err := database.GetJob(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Status != "running" || loaded.Send == nil || loaded.Send.Status != "sending" || len(loaded.Results) != 0 {
		t.Fatalf("job or results were partially saved: %+v", loaded)
	}
}

func TestRecoverJobsDistinguishesPendingAndUncertainUpload(t *testing.T) {
	ctx := t.Context()
	database, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	for _, fixture := range []struct {
		id, jobStatus, sendStatus, expectedJob, expectedSend string
	}{
		{"pending", "running", "pending", "failed", "skipped"},
		{"sending", "running", "sending", "failed", "unknown"},
		{"terminal", "done", "sent", "done", "sent"},
	} {
		job := domain.Job{ID: fixture.id, Status: fixture.jobStatus, CreatedAt: time.Now(), Send: &domain.SendOutcome{Status: fixture.sendStatus}}
		if err := database.CreateJob(ctx, &job); err != nil {
			t.Fatal(err)
		}
		if err := database.RecoverJobs(ctx); err != nil {
			t.Fatal(err)
		}
		updated, err := database.GetJob(ctx, fixture.id)
		if err != nil {
			t.Fatal(err)
		}
		if updated.Status != fixture.expectedJob || updated.Send == nil || updated.Send.Status != fixture.expectedSend {
			t.Fatalf("%s job after recovery = %+v", fixture.id, updated)
		}
		if fixture.jobStatus == "running" && (updated.Error == nil || updated.Error.Message != "interrupted by restart" || updated.FinishedAt == nil) {
			t.Fatalf("%s job omitted its recovery problem or completion time", fixture.id)
		}
		if fixture.sendStatus == "sending" && updated.Send.Error == nil {
			t.Fatal("unknown send omitted its error")
		}
	}
	var sendCount int
	if err := database.db.QueryRowContext(ctx, "SELECT count(*) FROM sends").Scan(&sendCount); err != nil || sendCount != 0 {
		t.Fatalf("recovery created %d confirmed send records, error = %v", sendCount, err)
	}
}

func TestStoreUpgradesVersionOneDatabase(t *testing.T) {
	ctx := t.Context()
	dataDir := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(dataDir, "nzb-scout.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err := migrate(ctx, old, []string{initialMigration}); err != nil {
		t.Fatal(err)
	}
	_, err = old.ExecContext(ctx, `INSERT INTO jobs (id, query_json, status, engines_json, created_at)
		VALUES ('legacy', '{"header":"legacy"}', 'done', '{}', '2026-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	database, err := Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	job, err := database.GetJob(ctx, "legacy")
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != "done" || job.Query.Header != "legacy" || job.Send != nil || job.Error != nil {
		t.Fatalf("unexpected legacy job: %+v", job)
	}
}
