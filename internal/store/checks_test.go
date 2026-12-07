package store

import (
	"errors"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

func TestRecoverCheckRetainsCompletedProviderAndAllowsReplacement(t *testing.T) {
	ctx := t.Context()
	dataDir := t.TempDir()
	database, err := Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	job := domain.Job{ID: "job-fixture", Status: "running", CreatedAt: time.Now()}
	if err := database.CreateJob(ctx, &job); err != nil {
		t.Fatal(err)
	}
	job.Status = "done"
	result := domain.Result{ID: "result-fixture", JobID: job.ID}
	job.Results = []domain.Result{result}
	if err := database.SaveJob(ctx, &job); err != nil {
		t.Fatal(err)
	}
	if _, err := database.LatestCheck(ctx, result.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing check lookup = %v", err)
	}
	percent := 100.0
	report := domain.CheckReport{ID: "old", ResultID: result.ID, Status: "running", Providers: []domain.ProviderCheck{
		{Provider: "first", Checked: 2, Present: 2, Total: 2, Done: true, Percent: &percent},
		{Provider: "second", Checked: 1, Present: 0, Total: 2},
	}}
	if err := database.CreateCheck(ctx, &report); err != nil {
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
	if err := reopened.RecoverChecks(ctx); err != nil {
		t.Fatal(err)
	}
	saved, err := reopened.LatestCheck(ctx, result.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Status != "failed" || saved.Providers[0].Percent == nil || *saved.Providers[0].Percent != 100 ||
		!saved.Providers[1].Done || saved.Providers[1].Error == "" || saved.Providers[1].Checked != 1 {
		t.Fatalf("recovered report = %+v", saved)
	}
	newReport := &domain.CheckReport{ID: "new", ResultID: result.ID, Status: "running", Full: true}
	if err := reopened.CreateCheck(ctx, newReport); err != nil {
		t.Fatal(err)
	}
	if err := reopened.SaveCheck(ctx, &report); !errors.Is(err, ErrNotFound) {
		t.Fatalf("updated a superseded report: %v", err)
	}
	saved, err = reopened.LatestCheck(ctx, result.ID)
	if err != nil || saved.ID != newReport.ID || !saved.Full {
		t.Fatalf("new report = %+v, %v", saved, err)
	}
}
