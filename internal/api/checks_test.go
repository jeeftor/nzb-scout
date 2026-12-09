package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/headerarchive"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/search"
	"github.com/jeeftor/nzb-scout/internal/store"
)

func TestCompletenessHTTPAndProviderDiagnostic(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go replyToCheckFixture(connection)
		}
	}()
	provider := config.Provider{
		Name: "fixture", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		Username: "fixture-user", Password: "fixture-pass", Connections: 2,
	}
	providers := map[string]*nntp.Provider{provider.Name: nntp.New(provider)}
	dir := t.TempDir()
	database, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	index := &fixtureIndex{results: []domain.Result{{Ref: "good", Subject: "fixture"}}}
	service := search.New(database, []search.Registration{{Engine: index, Timeout: time.Second}}, nil, search.Options{
		DataDir: dir, Limit: 2, Logger: logger, CheckProviders: providers,
		Check: config.Check{Providers: []string{provider.Name}, SampleMin: 1},
	})
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := service.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	}()
	archiveDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(archiveDir, ".nzb-scout-header-archive"), []byte("nzb-scout-header-archive-v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(database, Options{
		Logger: logger, Search: service, FirstHit: true, Providers: providers,
		Config: &config.Config{
			Providers: []config.Provider{provider},
			Engines:   []config.Engine{{Name: "directsearch", Groups: []string{"alt.binaries.fixture"}}},
		},
		HeaderArchive: headerarchive.NewPilot(t.Context(), archiveDir, dir, logger),
		HeaderIndex:   headerarchive.NewIndexPilot(t.Context(), archiveDir, dir, logger),
	})

	providerPath := "/api/v1/providers/fixture/test"
	probe := requestAPI(handler, http.MethodPost, providerPath, `{"group":"alt.binaries.fixture"}`)
	var probeResult search.EngineTest
	if err := json.Unmarshal(probe.Body.Bytes(), &probeResult); err != nil || probe.Code != http.StatusOK || !probeResult.OK || probeResult.Overview != "over" {
		t.Fatalf("provider test returned %d: %s (%v)", probe.Code, probe.Body, err)
	}
	checkContract(t, http.MethodPost, providerPath, probe)
	missingGroupProbe := requestAPI(handler, http.MethodPost, providerPath, `{"group":"alt.binaries.missing"}`)
	var missingProbeResult search.EngineTest
	if err := json.Unmarshal(missingGroupProbe.Body.Bytes(), &missingProbeResult); err != nil ||
		missingGroupProbe.Code != http.StatusOK || !missingProbeResult.OK || missingProbeResult.OverviewError == "" {
		t.Fatalf("missing-group provider test returned %d: %s (%v)", missingGroupProbe.Code, missingGroupProbe.Body, err)
	}

	coveragePath := "/api/v1/providers/fixture/groups/coverage"
	coverage := requestAPI(handler, http.MethodPost, coveragePath, `{"group":"alt.binaries.fixture"}`)
	var report groupCoverageResponse
	if err := json.Unmarshal(coverage.Body.Bytes(), &report); err != nil || coverage.Code != http.StatusOK ||
		report.EstimatedArticles != 1 || report.FirstArticle != 17 || report.LastArticle != 17 ||
		report.OldestObservedAt.Format(time.RFC3339) != "2026-12-07T18:00:00Z" || !report.NewestObservedAt.Equal(report.OldestObservedAt) {
		t.Fatalf("group coverage returned %d: %s (%v)", coverage.Code, coverage.Body, err)
	}
	checkContract(t, http.MethodPost, coveragePath, coverage)
	partial := requestAPI(handler, http.MethodPost, coveragePath, `{"group":"alt.binaries.partial"}`)
	var sample groupCoverageResponse
	if err := json.Unmarshal(partial.Body.Bytes(), &sample); err != nil || partial.Code != http.StatusOK ||
		sample.EstimatedArticles != 2 || sample.FirstArticle != 29 || sample.LastArticle != 31 || !sample.SampleIncomplete {
		t.Fatalf("partial coverage returned %d: %s (%v)", partial.Code, partial.Body, err)
	}
	checkContract(t, http.MethodPost, coveragePath, partial)
	logged := make(map[string]map[string]any)
	for _, line := range bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n")) {
		var entry map[string]any
		if err := json.Unmarshal(line, &entry); err != nil {
			t.Fatal(err)
		}
		logged[fmt.Sprint(entry["msg"])] = entry
	}
	for _, check := range []struct {
		message, level, field string
		value                 any
	}{
		{"NNTP provider test passed", "INFO", "overview", "over"},
		{"NNTP provider test failed", "WARN", "stage", "overview"},
		{"NNTP group coverage check passed", "INFO", "estimatedArticles", float64(1)},
		{"NNTP group coverage check failed", "WARN", "estimatedArticles", float64(2)},
	} {
		entry := logged[check.message]
		if entry["level"] != check.level || entry[check.field] != check.value ||
			entry["provider"] != "fixture" || entry["durationMs"] == nil {
			t.Fatalf("unexpected diagnostic log for %q: %v", check.message, entry)
		}
	}
	if bytes.Contains(logs.Bytes(), []byte(provider.Username)) || bytes.Contains(logs.Bytes(), []byte(provider.Password)) {
		t.Fatal("diagnostic logs contain provider credentials")
	}
	for _, test := range []struct {
		input string
		code  int
	}{
		{`{"group":"alt.binaries.missing"}`, http.StatusNotFound},
		{`{"group":"bad group"}`, http.StatusBadRequest},
	} {
		response := requestAPI(handler, http.MethodPost, coveragePath, test.input)
		if response.Code != test.code {
			t.Fatalf("group coverage returned %d instead of %d: %s", response.Code, test.code, response.Body)
		}
		checkContract(t, http.MethodPost, coveragePath, response)
	}

	samplePath := "/api/v1/providers/fixture/groups/sample"
	sampling := requestAPI(handler, http.MethodPost, samplePath, `{"group":"alt.binaries.fixture","positions":1000}`)
	var measured nntp.HeaderSample
	if err := json.Unmarshal(sampling.Body.Bytes(), &measured); err != nil || sampling.Code != http.StatusOK ||
		measured.EstimatedArticles != 1 || measured.SampledPositions != 1 || measured.HeaderCount != 1 ||
		measured.SerializedBytes == 0 || measured.Overview != "over" {
		t.Fatalf("header sample returned %d: %s (%v)", sampling.Code, sampling.Body, err)
	}
	checkContract(t, http.MethodPost, samplePath, sampling)

	archivePath := "/api/v1/providers/fixture/groups/archive?group=alt.binaries.fixture"
	for _, body := range []string{`{"all":true,"positions":10000}`, `{"all":true,"older":true}`, `{"all":false}`} {
		response := requestAPI(handler, http.MethodPost, archivePath, body)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("archive accepted an invalid run selection %s: %d %s", body, response.Code, response.Body)
		}
		checkContract(t, http.MethodPost, archivePath, response)
	}
	for iteration, body := range []string{`{"positions":10000}`, `{"positions":10000}`, `{"positions":10000,"older":true}`, `{"all":true}`} {
		response := requestAPI(handler, http.MethodPost, archivePath, body)
		if response.Code != http.StatusAccepted {
			t.Fatalf("archive start returned %d: %s", response.Code, response.Body)
		}
		checkContract(t, http.MethodPost, archivePath, response)
		deadline := time.Now().Add(3 * time.Second)
		for {
			response := requestAPI(handler, http.MethodGet, archivePath, "")
			var status headerarchive.Status
			if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil || response.Code != http.StatusOK {
				t.Fatalf("archive status returned %d: %s (%v)", response.Code, response.Body, err)
			}
			if status.State == "complete" {
				expected := []headerarchive.Progress{
					{TargetPositions: 1, FetchedHeaders: 1},
					{TargetPositions: 1, ReusedPositions: 1},
					{},
					{TargetPositions: 1, ReusedPositions: 1},
				}[iteration]
				if status.TargetPositions != expected.TargetPositions || status.FetchedHeaders != expected.FetchedHeaders || status.ReusedPositions != expected.ReusedPositions {
					t.Fatalf("archive run %d = %+v", iteration, status)
				}
				if iteration == 0 {
					// The first run fetched one batch, so its status keeps the
					// chunk lifecycle feed: started then completed.
					kinds := make([]string, 0, len(status.Events))
					for _, event := range status.Events {
						kinds = append(kinds, event.Kind)
					}
					if fmt.Sprint(kinds) != fmt.Sprint([]string{"started", "completed"}) {
						t.Fatalf("archive events = %v", status.Events)
					}
					if status.Events[1].Headers != 1 {
						t.Fatalf("completed event headers = %+v", status.Events[1])
					}
				}
				checkContract(t, http.MethodGet, archivePath, response)
				break
			}
			if status.State != "running" || time.Now().After(deadline) {
				t.Fatalf("archive did not complete: %+v", status)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	inventoryPath := "/api/v1/header-archive"
	inventoryResponse := requestAPI(handler, http.MethodGet, inventoryPath, "")
	var inventory headerarchive.Inventory
	if err := json.Unmarshal(inventoryResponse.Body.Bytes(), &inventory); err != nil ||
		inventoryResponse.Code != http.StatusOK || inventory.State != "ready" || len(inventory.Datasets) != 1 {
		t.Fatalf("archive inventory returned %d: %s (%v)", inventoryResponse.Code, inventoryResponse.Body, err)
	}
	dataset := inventory.Datasets[0]
	if dataset.Provider != "fixture" || dataset.Group != "alt.binaries.fixture" ||
		dataset.ChunkCount != 1 || dataset.CoveredPositions != 1 || dataset.StoredBytes == 0 {
		t.Fatalf("archive dataset = %+v", dataset)
	}
	checkContract(t, http.MethodGet, inventoryPath, inventoryResponse)
	timelinePath := "/api/v1/providers/fixture/groups/archive/dates?group=alt.binaries.fixture"
	timelineResponse := requestAPI(handler, http.MethodGet, timelinePath, "")
	var timeline headerarchive.Timeline
	if err := json.Unmarshal(timelineResponse.Body.Bytes(), &timeline); err != nil ||
		timelineResponse.Code != http.StatusOK || timeline.IndexedChunks != 1 || timeline.TotalChunks != 1 ||
		len(timeline.Months) != 1 || timeline.Months[0].Month != "2026-12" || timeline.Months[0].HeaderCount != 1 {
		t.Fatalf("archive timeline returned %d: %s (%v)", timelineResponse.Code, timelineResponse.Body, err)
	}
	checkContract(t, http.MethodGet, timelinePath, timelineResponse)
	activityPath := "/api/v1/header-archive/activity"
	activity := requestAPI(handler, http.MethodGet, activityPath, "")
	if activity.Code != http.StatusOK || !bytes.Contains(activity.Body.Bytes(), []byte(`"enabled":true,"running":false`)) {
		t.Fatalf("archive activity returned %d: %s", activity.Code, activity.Body)
	}
	checkContract(t, http.MethodGet, activityPath, activity)

	indexPath := "/api/v1/providers/fixture/groups/index?group=alt.binaries.fixture"
	indexRun := requestAPI(handler, http.MethodPost, indexPath, "")
	if indexRun.Code != http.StatusAccepted {
		t.Fatalf("index start returned %d: %s", indexRun.Code, indexRun.Body)
	}
	checkContract(t, http.MethodPost, indexPath, indexRun)
	indexDeadline := time.Now().Add(3 * time.Second)
	for {
		response := requestAPI(handler, http.MethodGet, indexPath, "")
		var status headerarchive.IndexStatus
		if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil || response.Code != http.StatusOK {
			t.Fatalf("index status returned %d: %s (%v)", response.Code, response.Body, err)
		}
		if status.State == "complete" {
			if status.IndexedHeaders != 1 || status.IndexedBatches != 1 || status.DatabaseBytes == 0 {
				t.Fatalf("index stats = %+v", status)
			}
			checkContract(t, http.MethodGet, indexPath, response)
			break
		}
		if status.State != "running" || time.Now().After(indexDeadline) {
			t.Fatalf("index import did not complete: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	indexSearchPath := "/api/v1/providers/fixture/groups/index/search?group=alt.binaries.fixture&q=FIXTURE"
	indexSearch := requestAPI(handler, http.MethodGet, indexSearchPath, "")
	var preview headerarchive.IndexMatches
	if err := json.Unmarshal(indexSearch.Body.Bytes(), &preview); err != nil || indexSearch.Code != http.StatusOK ||
		len(preview.Matches) != 1 || preview.Matches[0].Subject != "Fixture" || preview.Matches[0].Number != "17" || preview.HasMore {
		t.Fatalf("index search returned %d: %s (%v)", indexSearch.Code, indexSearch.Body, err)
	}
	checkContract(t, http.MethodGet, indexSearchPath, indexSearch)

	path := "/api/v1/search?header=fixture&check=1&wait=3"
	blockedRequest := httptest.NewRequest(http.MethodGet, path, nil)
	blockedRequest.Header.Set("Sec-Fetch-Site", "cross-site")
	blocked := httptest.NewRecorder()
	handler.ServeHTTP(blocked, blockedRequest)
	if blocked.Code != http.StatusForbidden || index.calls.Load() != 0 {
		t.Fatal("cross-site completeness request was not rejected before searching")
	}
	run := requestAPI(handler, http.MethodGet, path, "")
	var result oneShotResponse
	if err := json.Unmarshal(run.Body.Bytes(), &result); err != nil || run.Code != http.StatusOK || result.Check == nil || result.Hit == nil {
		t.Fatalf("one-shot returned %d: %s (%v)", run.Code, run.Body, err)
	}
	checkContract(t, http.MethodGet, path, run)
	if got := result.Check; got.Status != "done" || got.Full || len(got.Providers) != 1 || got.Providers[0].Present != 1 {
		t.Fatalf("unexpected sample report: %+v", got)
	}
	checkPath := "/api/v1/results/" + result.Hit.ResultID + "/check"
	full := requestAPI(handler, http.MethodPost, checkPath, `{"full":true}`)
	if full.Code != http.StatusAccepted || full.Header().Get("Location") != checkPath {
		t.Fatalf("full check returned %d: %s", full.Code, full.Body)
	}
	checkContract(t, http.MethodPost, checkPath, full)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		latest := requestAPI(handler, http.MethodGet, checkPath, "")
		var report domain.CheckReport
		if err := json.Unmarshal(latest.Body.Bytes(), &report); err != nil || latest.Code != http.StatusOK || !report.Full || report.ID == result.Check.ID {
			t.Fatalf("latest check returned %d: %s (%v)", latest.Code, latest.Body, err)
		}
		if report.Status != "running" {
			if report.Status != "done" || len(report.Providers) != 1 || report.Providers[0].Percent == nil || *report.Providers[0].Percent != 100 {
				t.Fatalf("unexpected full report: %+v", report)
			}
			checkContract(t, http.MethodGet, checkPath, latest)
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("full check did not finish")
}

func replyToCheckFixture(connection net.Conn) {
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(4 * time.Second))
	_, _ = io.WriteString(connection, "200 NNTP fixture\r\n")
	commands := bufio.NewScanner(connection)
	for commands.Scan() {
		var response string
		switch commands.Text() {
		case "AUTHINFO USER fixture-user":
			response = "381 password required"
		case "AUTHINFO PASS fixture-pass":
			response = "281 authenticated"
		case "STAT <fixture@example.test>":
			response = "223 1 <fixture@example.test>"
		case "GROUP alt.binaries.fixture":
			response = "211 1 17 17 alt.binaries.fixture"
		case "GROUP alt.binaries.missing":
			response = "411 group not found"
		case "GROUP alt.binaries.partial":
			response = "211 2 29 31 alt.binaries.partial"
		case "OVER 17-17":
			response = "224 overview follows\r\n17\tFixture\tPoster\tMon, 7 Dec 2026 18:00:00 +0000\t<fixture@example.test>\r\n."
		case "QUIT":
			_, _ = io.WriteString(connection, "205 closing\r\n")
			return
		default:
			response = "500 unknown fixture command"
		}
		if _, err := fmt.Fprintf(connection, "%s\r\n", response); err != nil {
			return
		}
	}
}
