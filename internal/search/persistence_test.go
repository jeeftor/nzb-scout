package search

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nzb"
	"github.com/jeeftor/nzb-scout/internal/sab"
	"github.com/jeeftor/nzb-scout/internal/store"
)

func persistenceFixture(t *testing.T, downloader *sab.Client) (*Service, *store.Store, *sql.DB) {
	t.Helper()
	options := fixtureOptions(t.TempDir())
	database, err := store.Open(t.Context(), options.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	faults, err := sql.Open("sqlite", filepath.Join(options.DataDir, "nzb-scout.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { faults.Close() })
	engine := stagedEngine{
		name: "nzbindex",
		search: func(context.Context) ([]domain.Result, error) {
			return []domain.Result{{Ref: "fixture"}}, nil
		},
		fetch: func(context.Context, domain.Result) ([]byte, error) {
			return []byte(stagedNZB), nil
		},
	}
	return New(database, []Registration{{Engine: engine, Timeout: time.Second}}, downloader, options), database, faults
}

func fixtureSAB(t *testing.T, uploads *atomic.Int32) *sab.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		uploads.Add(1)
		_, _ = io.WriteString(w, `{"status":true,"nzo_ids":["fixture-nzo"]}`)
	}))
	t.Cleanup(server.Close)
	client, err := sab.New(server.URL, "fixture-key", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestOneShotStorageFailurePreservesResultsAndReportsUnknownUpload(t *testing.T) {
	var uploads atomic.Int32
	service, database, faults := persistenceFixture(t, fixtureSAB(t, &uploads))
	if _, err := faults.Exec(`CREATE TRIGGER block_job_completion BEFORE UPDATE ON jobs
		WHEN NEW.status = 'done' BEGIN SELECT RAISE(ABORT, 'fixture storage failure'); END`); err != nil {
		t.Fatal(err)
	}
	started, done, err := service.Start(t.Context(), domain.Query{Header: "fixture", FirstHit: true}, &SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("search did not stop")
	}
	job, err := database.GetJob(t.Context(), started.ID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != "failed" || job.Error == nil || job.Error.Code != "state_unavailable" {
		t.Fatalf("job did not expose a terminal state failure: %+v", job)
	}
	if job.Hit == nil || len(job.Results) != 1 || job.Send == nil || job.Send.Status != "unknown" || uploads.Load() != 1 {
		t.Fatalf("job lost its results or did not report one uncertain upload: %+v, uploads %d", job, uploads.Load())
	}
}

func TestSearchStateReadClosesAnAbandonedRun(t *testing.T) {
	service, _, faults := persistenceFixture(t, nil)
	if _, err := faults.Exec(`CREATE TRIGGER block_job_updates BEFORE UPDATE ON jobs
		BEGIN SELECT RAISE(ABORT, 'fixture storage failure'); END`); err != nil {
		t.Fatal(err)
	}
	job, done, err := service.Start(t.Context(), domain.Query{Header: "fixture"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("search did not stop")
	}
	got, events, unsubscribe, err := service.SnapshotAndSubscribe(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	if got.Status != "failed" || got.Error == nil || got.Error.Code != "state_unavailable" {
		t.Fatalf("snapshot left abandoned job running: %+v", got)
	}
	select {
	case event := <-events:
		if event.Name == "progress" {
			t.Fatalf("snapshot retained stale progress: %+v", event)
		}
	default:
	}
	page, err := service.History(t.Context(), 1, "", "")
	if err != nil || len(page.Items) != 1 || page.Items[0].Job.Status != "failed" {
		t.Fatalf("history did not resolve the abandoned job: %+v, %v", page, err)
	}
}

func TestManualSendRetriesOnlyTheReceiptWrite(t *testing.T) {
	var uploads atomic.Int32
	service, database, faults := persistenceFixture(t, fixtureSAB(t, &uploads))
	job := finishFixtureJob(t, service, database, domain.Query{Header: "fixture", FirstHit: true}, nil)
	// RAISE(FAIL) retains the marker deletion within this SQLite statement.
	if _, err := faults.Exec(`CREATE TABLE first_receipt_failure(marker INTEGER);
		INSERT INTO first_receipt_failure VALUES (1);
		CREATE TRIGGER fail_once BEFORE INSERT ON sends WHEN EXISTS (SELECT 1 FROM first_receipt_failure)
		BEGIN DELETE FROM first_receipt_failure; SELECT RAISE(FAIL, 'fixture storage failure'); END;`); err != nil {
		t.Fatal(err)
	}
	record, err := service.Send(t.Context(), job.Hit.ResultID, SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	page, err := database.History(t.Context(), 1, "", "")
	if err != nil || len(page.Items) != 1 || len(page.Items[0].Sends) != 1 || page.Items[0].Sends[0].ID != record.ID || uploads.Load() != 1 {
		t.Fatalf("expected one persisted record for one upload: %+v, %v, uploads %d", page, err, uploads.Load())
	}
}

func TestCheckStorageFailurePreservesCompletedProviders(t *testing.T) {
	service, database, faults := persistenceFixture(t, nil)
	job := finishFixtureJob(t, service, database, domain.Query{Header: "fixture", FirstHit: true}, nil)
	report := domain.CheckReport{
		ID: "fixture-check", ResultID: job.Hit.ResultID, Status: "running",
		Providers: []domain.ProviderCheck{{Provider: "complete", Done: true}, {Provider: "pending"}},
	}
	if err := database.CreateCheck(t.Context(), &report); err != nil {
		t.Fatal(err)
	}
	if _, err := faults.Exec(`CREATE TRIGGER block_check_completion BEFORE UPDATE ON check_reports
		WHEN json_extract(NEW.report_json, '$.status') = 'done'
		BEGIN SELECT RAISE(ABORT, 'fixture storage failure'); END`); err != nil {
		t.Fatal(err)
	}
	report.Status = "done"
	service.saveCheck(job.ID, &report)
	got, err := database.LatestCheck(t.Context(), report.ResultID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "failed" || !got.Providers[0].Done || got.Providers[0].Error != "" ||
		!got.Providers[1].Done || got.Providers[1].Error != stateFailureMessage {
		t.Fatalf("check did not preserve its completed provider: %+v", got)
	}
}

func TestHistoryMaintenancePrunesExpiredHistoryAndAgedOrphans(t *testing.T) {
	service, database, _ := persistenceFixture(t, nil)
	insert := func(id string, finished time.Time, result *domain.Result) {
		t.Helper()
		job := domain.Job{ID: id, Status: "running", CreatedAt: finished, Query: domain.Query{Header: "fixture"}}
		if err := database.CreateJob(t.Context(), &job); err != nil {
			t.Fatal(err)
		}
		job.Status = "done"
		job.FinishedAt = &finished
		if result != nil {
			job.Results = []domain.Result{*result}
		}
		if err := database.SaveJob(t.Context(), &job); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	put := func(subject string, modified time.Time) string {
		t.Helper()
		payload := []byte(strings.Replace(stagedNZB, `"fixture"`, `"`+subject+`"`, 1))
		normalized, err := nzb.Normalize(payload, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if err := service.cache.Put(normalized.SHA256, normalized.Bytes); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(service.options.DataDir, "nzb", normalized.SHA256+".nzb"), modified, modified); err != nil {
			t.Fatal(err)
		}
		return normalized.SHA256
	}
	agedOrphan := put("aged", old)
	freshOrphan := put("fresh", now)
	shared := put("direct reference", old)
	insert("expired-job", old, &domain.Result{ID: "expired-result", SHA256: shared})
	insert("retained-job", now, &domain.Result{ID: "retained-result", Ref: shared, Engines: []string{"directsearch"}})

	release := service.HoldHistory()
	ran, err := service.MaintainHistory(t.Context(), time.Hour)
	release()
	if ran || err != nil {
		t.Fatalf("maintenance ran during result work: %t, %v", ran, err)
	}

	ran, err = service.MaintainHistory(t.Context(), time.Hour)
	if !ran || err != nil {
		t.Fatalf("maintenance did not run: %t, %v", ran, err)
	}
	if _, err := database.GetJob(t.Context(), "expired-job"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired history still present: %v", err)
	}
	if _, err := service.cache.Read(agedOrphan); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("aged orphan still present: %v", err)
	}
	for _, hash := range []string{freshOrphan, shared} {
		if _, err := service.cache.Read(hash); err != nil {
			t.Fatalf("recent or referenced NZB removed: %v", err)
		}
	}
}
