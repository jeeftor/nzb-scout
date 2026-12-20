package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

func resultFixture(id, engine string) domain.Result {
	return domain.Result{ID: id, Subject: id, Ref: id + "-reference", Engines: []string{engine}}
}

func seedResultJob(t *testing.T, database *Store, id string, results ...domain.Result) *domain.Job {
	t.Helper()
	job := &domain.Job{
		ID: id, Status: "running", Query: domain.Query{Header: "fixture", Password: "archive-fixture"},
		CreatedAt: time.Now().UTC(),
	}
	if err := database.CreateJob(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	job.Results = results
	if err := database.SaveJob(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	return job
}

func readResultJob(t *testing.T, database *Store, id string) *domain.Job {
	t.Helper()
	job, err := database.GetJob(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func cacheResult(t *testing.T, database *Store, id, sha, messages string) {
	t.Helper()
	if err := database.SaveResultCache(t.Context(), id, sha, messages); err != nil {
		t.Fatal(err)
	}
}

func TestResultDedupePreservesIDsAndCache(t *testing.T) {
	dataDir := t.TempDir()
	database, err := Open(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	job := seedResultJob(t, database, "job-one",
		resultFixture("matched-first", "nzbindex"), resultFixture("cached-first", "easynews"),
		resultFixture("different", "nzbindex"))
	seedResultJob(t, database, "job-two", resultFixture("different-job", "nzbindex"))

	cacheResult(t, database, "cached-first", "easynews-nzb-password-and-content", "same-articles")
	cacheResult(t, database, "matched-first", "index-nzb-password-and-content", "same-articles")
	cacheResult(t, database, "different", "different-archive", "other-articles")
	cacheResult(t, database, "different-job", "other-job-nzb", "same-articles")
	// A repeated runner snapshot cannot replace cache metadata with stale values.
	if err := database.SaveJob(t.Context(), job); err != nil {
		t.Fatal(err)
	}

	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	database, err = Open(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	persisted := readResultJob(t, database, "job-one")
	if len(persisted.Results) != 2 || persisted.Results[0].ID != "cached-first" ||
		!slices.Equal(persisted.Results[0].Engines, []string{"easynews", "nzbindex"}) ||
		persisted.Results[0].Ref != "cached-first-reference" || persisted.Results[0].SHA256 != "easynews-nzb-password-and-content" ||
		persisted.Results[1].ID != "different" {
		t.Fatalf("unexpected canonical projection: %+v", persisted.Results)
	}
	alias, err := database.GetResult(t.Context(), "matched-first")
	if err != nil {
		t.Fatal(err)
	}
	if alias.CanonicalID != "cached-first" || alias.Ref != "matched-first-reference" || alias.SHA256 != "index-nzb-password-and-content" ||
		alias.Subject != "matched-first" || !slices.Equal(alias.Engines, []string{"nzbindex"}) {
		t.Fatalf("duplicate lookup did not retain independent metadata and cache: %+v", alias)
	}
	other := readResultJob(t, database, "job-two").Results
	if len(other) != 1 || other[0].CanonicalID != "" || !slices.Equal(other[0].Engines, []string{"nzbindex"}) {
		t.Fatalf("dedupe reached a different job: %+v", other)
	}
}

func TestResultDedupeReassignsAliasesWhenRefetchedArticlesChange(t *testing.T) {
	database, err := Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	seedResultJob(t, database, "job", resultFixture("third-cache", "nzbindex"),
		resultFixture("second-cache", "easynews"), resultFixture("first-cache", "nzbindex"))

	cacheResult(t, database, "first-cache", "1", "same")
	cacheResult(t, database, "second-cache", "2", "same")
	cacheResult(t, database, "third-cache", "3", "same")
	cacheResult(t, database, "second-cache", "2-new-metadata", "same")
	cacheResult(t, database, "first-cache", "1-changed", "new-message-set")

	results := readResultJob(t, database, "job").Results
	if len(results) != 2 || results[0].ID != "second-cache" || results[0].SHA256 != "2-new-metadata" ||
		!slices.Equal(results[0].Engines, []string{"easynews", "nzbindex"}) || results[1].ID != "first-cache" ||
		!slices.Equal(results[1].Engines, []string{"nzbindex"}) {
		t.Fatalf("expected the next cached result to become canonical: %+v", results)
	}
	alias, err := database.GetResult(t.Context(), "third-cache")
	if err != nil || alias.CanonicalID != "second-cache" {
		t.Fatalf("duplicate did not retain its ID and new canonical link: %+v, %v", alias, err)
	}

	// A job with more than one duplicate can be pruned as a unit.
	cacheResult(t, database, "first-cache", "1-restored", "same")
	if _, err := database.db.ExecContext(t.Context(), "DELETE FROM jobs WHERE id = 'job'"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.GetResult(t.Context(), "third-cache"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("duplicate remained after deleting a job: %v", err)
	}
}

func TestConcurrentResultCacheSelectsOneCanonicalResult(t *testing.T) {
	database, err := Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	seedResultJob(t, database, "job", resultFixture("a", "nzbindex"), resultFixture("b", "easynews"))
	start := make(chan struct{})
	finished := make(chan error, 2)
	for _, id := range []string{"a", "b"} {
		go func() {
			<-start
			finished <- database.SaveResultCache(t.Context(), id, "sha-"+id, "same")
		}()
	}
	close(start)
	for range 2 {
		if err := <-finished; err != nil {
			t.Fatal(err)
		}
	}
	results := readResultJob(t, database, "job").Results
	if len(results) != 1 || len(results[0].Engines) != 2 {
		t.Fatalf("concurrent writes produced more than one canonical result: %+v", results)
	}
	for _, id := range []string{"a", "b"} {
		result, err := database.GetResult(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if result.SHA256 != "sha-"+id || (result.ID != results[0].ID && result.CanonicalID != results[0].ID) {
			t.Fatalf("concurrent cache update did not preserve result %s: %+v", id, result)
		}
	}
}

func TestDedupeMigrationPreservesPreviouslyCachedResults(t *testing.T) {
	dataDir := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(dataDir, "nzb-scout.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err := migrate(t.Context(), old, []string{initialMigration, jobOutcomesMigration}); err != nil {
		t.Fatal(err)
	}
	_, err = old.ExecContext(t.Context(), `INSERT INTO jobs (id, query_json, status, engines_json, created_at)
		VALUES ('job', '{}', 'done', '{}', '2024-01-01T00:00:00Z');
		INSERT INTO results (id, job_id, engines_json, subject, poster, posted_at, size, files,
			groups_json, ref_json, nzb_sha256, msgset_hash, position)
		VALUES ('older', 'job', '["easynews"]', 'older', '', '2024-01-01T00:00:00Z',
			0, 0, '[]', '"old-ref"', 'older-sha', 'same', 0),
			('later', 'job', '["nzbindex"]', 'later', '', '2024-01-01T00:00:00Z',
			 0, 0, '[]', '"later-ref"', 'later-sha', 'same', 1);`)
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	database, err := Open(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	results := readResultJob(t, database, "job").Results
	if len(results) != 1 || results[0].ID != "older" || !slices.Equal(results[0].Engines, []string{"easynews", "nzbindex"}) {
		t.Fatalf("migration did not merge earlier cached results: %+v", results)
	}
	alias, err := database.GetResult(t.Context(), "later")
	if err != nil || alias.CanonicalID != "older" || alias.Ref != "later-ref" || alias.SHA256 != "later-sha" {
		t.Fatalf("migration did not preserve duplicate metadata: %+v, %v", alias, err)
	}
}

func TestJobResultsPagesCanonicalResultsInStoredOrder(t *testing.T) {
	database, err := Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	seedResultJob(t, database, "job",
		resultFixture("alpha", "nzbindex"), resultFixture("beta", "easynews"),
		resultFixture("gamma", "nzbindex"), resultFixture("delta", "binsearch"))
	cacheResult(t, database, "beta", "beta-archive", "same-articles")
	cacheResult(t, database, "alpha", "alpha-archive", "same-articles")

	first, err := database.JobResults(t.Context(), "job", 2, "")
	if err != nil {
		t.Fatal(err)
	}
	if first.Total != 3 || len(first.Results) != 2 || first.Results[0].ID != "beta" || first.Results[1].ID != "gamma" ||
		first.NextCursor != "gamma" {
		t.Fatalf("unexpected first result page: %+v", first)
	}
	second, err := database.JobResults(t.Context(), "job", 2, first.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	if second.Total != 3 || len(second.Results) != 1 || second.Results[0].ID != "delta" || second.NextCursor != "" {
		t.Fatalf("unexpected second result page: %+v", second)
	}
	empty, err := database.JobResults(t.Context(), "job", 2, second.Results[0].ID)
	if err != nil || empty.Total != 3 || len(empty.Results) != 0 || empty.NextCursor != "" {
		t.Fatalf("unexpected empty result page: %+v, %v", empty, err)
	}

	if _, err := database.JobResults(t.Context(), "job", 2, "missing"); !errors.Is(err, ErrInvalidResultCursor) {
		t.Fatalf("unknown cursor error = %v", err)
	}
	seedResultJob(t, database, "other-job", resultFixture("other-result", "nzbindex"))
	if _, err := database.JobResults(t.Context(), "job", 2, "other-result"); !errors.Is(err, ErrInvalidResultCursor) {
		t.Fatalf("cross-job cursor error = %v", err)
	}
	if _, err := database.JobResults(t.Context(), "missing-job", 2, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing job error = %v", err)
	}
	if _, err := database.JobResults(t.Context(), "job", 0, ""); err == nil {
		t.Fatal("zero limit unexpectedly succeeded")
	}
}
