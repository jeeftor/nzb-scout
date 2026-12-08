package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/engines"
	"github.com/jeeftor/nzb-scout/internal/headerarchive"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/nzb"
	"github.com/jeeftor/nzb-scout/internal/search"
	"github.com/jeeftor/nzb-scout/internal/store"
)

func TestUndatedDirectSearchBuildsDownloadableNZBsFromImportedHeaders(t *testing.T) {
	const provider, group, unindexed = "Fixture", "alt.binaries.fixture", "alt.binaries.unindexed"
	const segmentCount = 65
	root, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".nzb-scout-header-archive"), []byte("nzb-scout-header-archive-v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dataset := filepath.Join(root, group, provider)
	if err := os.MkdirAll(dataset, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dataset, fmt.Sprintf("1-%d.jsonl.gz", segmentCount+1))
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	compressed := gzip.NewWriter(file)
	archive := json.NewEncoder(compressed)
	if err := archive.Encode(map[string]any{
		"version": 1, "provider": provider, "group": group, "first": 1, "last": segmentCount + 1,
	}); err != nil {
		t.Fatal(err)
	}
	posted := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	// Reposts can share the parsed subject, poster and file count. Preserve
	// the older incomplete set separately when the posting dates are far apart.
	old := nntp.Overview{Number: 1, Subject: `Target [1/1] "book.rar" yEnc (1/65)`, From: "Poster", Date: posted.Add(-15 * 24 * time.Hour), MessageID: "old@fixture", Bytes: 7}
	if err := archive.Encode(old); err != nil {
		t.Fatal(err)
	}
	wantIDs := make([]string, 0, segmentCount)
	for segment := 1; segment <= segmentCount; segment++ {
		messageID := fmt.Sprintf("part&%d@fixture", segment)
		wantIDs = append(wantIDs, messageID)
		item := nntp.Overview{
			Number:  int64(segment + 1),
			Subject: fmt.Sprintf(`Target [1/1] "book.rar" yEnc (%d/%d)`, segment, segmentCount),
			From:    old.From, Date: posted.Add(time.Duration(segment-33) * time.Minute), MessageID: messageID, Bytes: 9,
		}
		if err := archive.Encode(item); err != nil {
			t.Fatal(err)
		}
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.DiscardHandler)
	index := headerarchive.NewIndexPilot(t.Context(), root, dir, logger)
	database, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	settings := config.Engine{Name: "directsearch", Enabled: true, Provider: provider, Groups: []string{unindexed, group}, FirstGroupOnly: true}
	engine := engines.NewDirect(nil, settings, nzb.OpenCache(dir), index)
	service := search.New(database, []search.Registration{{Engine: engine, Timeout: 2 * time.Second, Stage: 2}}, nil, search.Options{
		DataDir: dir, Limit: 2, DefaultGroups: settings.Groups,
	})
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := service.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	}()
	// Name matching in the configuration is case-insensitive, but archived
	// provider names identify their dataset exactly.
	configured := settings
	configured.Provider = "fixture"
	handler := NewHandler(database, Options{
		Logger: logger, Search: service, FirstHit: true, HeaderIndex: index,
		Providers: map[string]*nntp.Provider{provider: nil}, Config: &config.Config{Engines: []config.Engine{configured}},
	})

	assertGroups := func(want []string) {
		t.Helper()
		const url = "/api/v1/capabilities"
		response := requestAPI(handler, http.MethodGet, url, "")
		var capabilities struct{ DirectArchiveGroups []string }
		if err := json.Unmarshal(response.Body.Bytes(), &capabilities); err != nil || response.Code != http.StatusOK ||
			!slices.Equal(capabilities.DirectArchiveGroups, want) {
			t.Fatalf("capabilities = %d: %s (%v)", response.Code, response.Body, err)
		}
		checkContract(t, http.MethodGet, url, response)
	}
	assertGroups(nil)
	indexPath := "/api/v1/providers/" + provider + "/groups/index?group=" + group
	response := requestAPI(handler, http.MethodPost, indexPath, "")
	if response.Code != http.StatusAccepted {
		t.Fatalf("import request = %d: %s", response.Code, response.Body)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		status, err := index.Status(t.Context(), provider, group)
		if err != nil || time.Now().After(deadline) || status.State == "failed" {
			t.Fatalf("import status = %+v, %v", status, err)
		}
		if status.State == "complete" {
			if status.IndexedHeaders != segmentCount+1 {
				t.Fatalf("imported %d headers", status.IndexedHeaders)
			}
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	assertGroups([]string{group})
	reportedScope := false
	_, err = engine.Search(t.Context(), domain.Query{Header: "missing"}, func(scanned, total int64) {
		reportedScope = true
		if scanned != 0 || total != segmentCount+1 {
			t.Errorf("indexed search scope = %d/%d, want 0/%d", scanned, total, segmentCount+1)
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	if !reportedScope {
		t.Fatal("archive search did not report its indexed header count")
	}

	postJob := func(payload string) string {
		t.Helper()
		response := requestAPI(handler, http.MethodPost, "/api/v1/jobs", payload)
		if response.Code != http.StatusCreated {
			t.Fatalf("job request = %d: %s", response.Code, response.Body)
		}
		return response.Header().Get("Location")
	}
	missing := postJob(`{"header":"Target","groups":["alt.binaries.unindexed"]}`)
	missingJob := pollJob(t, handler, missing)
	if missingJob.Status != "failed" || missingJob.Engines["directsearch"].Error != "Import saved headers for a selected group from Headers to use Direct search." {
		t.Fatalf("unindexed group = %+v", missingJob)
	}
	normal := postJob(`{"header":"TARGET","title":"Fixture Audio","engines":["directsearch"],"limitGroups":true}`)
	job := pollJob(t, handler, normal)
	if job.Status != "done" || len(job.Results) != 2 || job.Hit == nil ||
		job.Hit.ResultID != job.Results[0].ID || job.Results[0].Size != 9*segmentCount || job.Results[1].Size != 7 {
		t.Fatalf("archive search = %+v", job)
	}
	for i, expected := range [][]string{wantIDs, {old.MessageID}} {
		nzbPath := "/api/v1/results/" + job.Results[i].ID + "/nzb"
		download := requestAPI(handler, http.MethodGet, nzbPath, "")
		var descriptor struct {
			Files []struct {
				Groups   []string `xml:"groups>group"`
				Segments []string `xml:"segments>segment"`
			} `xml:"file"`
		}
		if err := xml.Unmarshal(download.Body.Bytes(), &descriptor); err != nil || download.Code != http.StatusOK ||
			len(descriptor.Files) != 1 || !slices.Equal(descriptor.Files[0].Groups, []string{group}) ||
			!slices.Equal(descriptor.Files[0].Segments, expected) {
			t.Fatalf("downloaded descriptor %d = %d: %s (%v)", i, download.Code, download.Body, err)
		}
	}
}
