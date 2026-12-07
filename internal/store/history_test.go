package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nzb"
	"github.com/oklog/ulid/v2"
)

func TestHistoryPagesLiteralSearchAndSendsFromAliasedResults(t *testing.T) {
	ctx := t.Context()
	dataDir := t.TempDir()
	database, err := Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	createdAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	old := createHistoryJob(t, database, createdAt, domain.Query{Header: "other", Title: "Other"})
	middle := createHistoryJob(t, database, createdAt.Add(time.Second), domain.Query{Header: "Beta", Title: "Literal %_ title"})
	newest := createHistoryJob(t, database, createdAt.Add(2*time.Second), domain.Query{
		Header: "newest", Title: "A beta fixture", Password: "fixture-history-password",
	})
	newest.Results = []domain.Result{
		{ID: "canonical", PostedAt: createdAt},
		{ID: "alias", PostedAt: createdAt},
	}
	if err := database.SaveJob(ctx, newest); err != nil {
		t.Fatal(err)
	}
	sentAt := newest.CreatedAt.Add(time.Second)
	for _, send := range []*domain.SendRecord{
		{ID: "a", ResultID: "alias", NzoID: "nzo-a", Status: "queued", SentAt: sentAt},
		{ID: "b", ResultID: "canonical", NzoID: "nzo-b", Status: "paused", Paused: true, SentAt: sentAt.Add(time.Nanosecond)},
	} {
		if err := database.RecordSend(ctx, send); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := database.db.ExecContext(ctx, `UPDATE results SET canonical_id = 'canonical' WHERE id = 'alias'`); err != nil {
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

	first, err := reopened.History(ctx, 1, "", "bEtA")
	if err != nil || first.NextCursor != newest.ID || len(first.Items) != 1 || first.Items[0].Job.ID != newest.ID {
		t.Fatalf("unexpected first history page or error: %v", err)
	}
	item := first.Items[0]
	if len(item.Job.Results) != 1 || item.Job.Results[0].ID != "canonical" {
		t.Fatal("history job did not collapse the aliased result")
	}
	if len(item.Sends) != 2 || item.Sends[0].NzoID != "nzo-b" || !item.Sends[0].Paused || item.Sends[1].ResultID != "alias" {
		t.Fatalf("unexpected confirmed sends: %+v", item.Sends)
	}
	encoded, err := json.Marshal(first)
	if err != nil || bytes.Contains(encoded, []byte(newest.Query.Password)) {
		t.Fatal("history JSON exposed the stored password")
	}

	second, err := reopened.History(ctx, 1, strings.ToLower(first.NextCursor), "bEtA")
	if err != nil || second.NextCursor != "" || len(second.Items) != 1 || second.Items[0].Job.ID != middle.ID ||
		second.Items[0].Sends == nil || len(second.Items[0].Sends) != 0 {
		t.Fatalf("unexpected final history page or error: %v", err)
	}
	literal, err := reopened.History(ctx, 10, "", "%_")
	if err != nil || len(literal.Items) != 1 || literal.Items[0].Job.ID != middle.ID {
		t.Fatalf("history treated literal filter as a wildcard or failed: %v", err)
	}
	all, err := reopened.History(ctx, 10, middle.ID, "")
	if err != nil || len(all.Items) != 1 || all.Items[0].Job.ID != old.ID {
		t.Fatalf("unexpected unfiltered history page or error: %v", err)
	}
	if _, err := reopened.History(ctx, 10, "bad-cursor", ""); !errors.Is(err, ErrInvalidHistoryCursor) {
		t.Fatalf("invalid cursor returned %v", err)
	}
}

func TestPruneHistoryKeepsSharedCacheAndJobsAtCutoff(t *testing.T) {
	ctx := t.Context()
	dataDir := t.TempDir()
	database, err := Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	cache := nzb.OpenCache(dataDir)
	unique := fixtureCacheHash(t, cache, []byte("<nzb>expired</nzb>"))
	shared := fixtureCacheHash(t, cache, []byte("<nzb>retained</nzb>"))
	createdAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	finishedAt := createdAt.Add(20 * time.Second)
	cutoff := finishedAt.Add(time.Nanosecond)
	expired := createHistoryJob(t, database, createdAt, domain.Query{Header: "expired"})
	expired.Status, expired.FinishedAt = "done", &finishedAt
	expired.Results = []domain.Result{
		{ID: "shared-expired", PostedAt: createdAt, SHA256: shared},
		{ID: "unique-expired", PostedAt: createdAt, SHA256: unique},
	}
	if err := database.SaveJob(ctx, expired); err != nil {
		t.Fatal(err)
	}
	if err := database.RecordSend(ctx, &domain.SendRecord{
		ID: "expired-send", ResultID: "unique-expired", NzoID: "nzo-expired", SentAt: finishedAt,
	}); err != nil {
		t.Fatal(err)
	}
	boundary := createHistoryJob(t, database, createdAt.Add(time.Second), domain.Query{Header: "boundary"})
	boundary.Status, boundary.FinishedAt = "done", &cutoff
	boundary.Results = []domain.Result{{ID: "shared-boundary", PostedAt: createdAt, SHA256: shared}}
	if err := database.SaveJob(ctx, boundary); err != nil {
		t.Fatal(err)
	}
	running := createHistoryJob(t, database, createdAt.Add(2*time.Second), domain.Query{Header: "running"})

	hashes, err := database.PruneHistory(ctx, cutoff)
	if err != nil || len(hashes) != 1 || hashes[0] != unique {
		t.Fatalf("prune returned %d hashes or an error: %v", len(hashes), err)
	}
	if _, err := database.GetJob(ctx, expired.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired job was not removed: %v", err)
	}
	if _, err := database.GetResult(ctx, "unique-expired"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired result was not removed: %v", err)
	}
	var sendCount int
	if err := database.db.QueryRowContext(ctx, `SELECT count(*) FROM sends WHERE id = 'expired-send'`).Scan(&sendCount); err != nil || sendCount != 0 {
		t.Fatalf("expected expired send to cascade, count = %d, error = %v", sendCount, err)
	}
	for _, job := range []*domain.Job{boundary, running} {
		if _, err := database.GetJob(ctx, job.ID); err != nil {
			t.Fatalf("retained job was removed: %v", err)
		}
	}
	for range 2 {
		if err := cache.Remove(hashes[0]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cache.Read(unique); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired cache file was not removed: %v", err)
	}
	if _, err := cache.Read(shared); err != nil {
		t.Fatalf("shared cache file was removed: %v", err)
	}
	if err := cache.Remove("../unrelated"); err == nil {
		t.Fatal("cache removal accepted an invalid hash")
	}
	if hashes, err := database.PruneHistory(ctx, cutoff); err != nil || len(hashes) != 0 {
		t.Fatalf("repeating pruning changed its outcome: %v", err)
	}
}

func createHistoryJob(t *testing.T, database *Store, createdAt time.Time, query domain.Query) *domain.Job {
	t.Helper()
	job := &domain.Job{
		ID: ulid.MustNew(ulid.Timestamp(createdAt), nil).String(), CreatedAt: createdAt,
		Query: query, Status: "running",
	}
	if err := database.CreateJob(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	return job
}

func fixtureCacheHash(t *testing.T, cache nzb.Cache, data []byte) string {
	t.Helper()
	hash := sha256.Sum256(data)
	sha := hex.EncodeToString(hash[:])
	if err := cache.Put(sha, data); err != nil {
		t.Fatal(err)
	}
	return sha
}
