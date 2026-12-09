package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/abook"
	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/headerarchive"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeAbookCatalogue stands in for the abook.link client, which has a fixed
// upstream origin and cannot be redirected in tests.
type fakeAbookCatalogue struct {
	page     abook.Page
	err      error
	calls    int
	lastPass url.Values
}

func (f *fakeAbookCatalogue) Books(_ context.Context, query url.Values) (abook.Page, error) {
	f.calls++
	f.lastPass = query
	return f.page, f.err
}

func connectMCP(t *testing.T, deps mcpDeps) *mcp.ClientSession {
	t.Helper()
	server := newMCPServer(deps)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "0"}, nil)
	session, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func callMCPTool(t *testing.T, session *mcp.ClientSession, name string, arguments map[string]any) *mcp.CallToolResult {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		t.Fatalf("tools/call %s failed at the protocol level: %v", name, err)
	}
	return result
}

func toolOutput(t *testing.T, result *mcp.CallToolResult, target any) {
	t.Helper()
	if result.IsError {
		t.Fatalf("tool call returned an error result: %s", toolResultText(result))
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	if err := json.Unmarshal(data, target); err != nil {
		t.Fatalf("decode structured content %s: %v", data, err)
	}
}

func toolResultText(result *mcp.CallToolResult) string {
	var parts []string
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			parts = append(parts, text.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func expectToolError(t *testing.T, result *mcp.CallToolResult, want string) {
	t.Helper()
	if !result.IsError {
		t.Fatalf("expected a tool error containing %q, got success: %+v", want, result.StructuredContent)
	}
	if text := toolResultText(result); !strings.Contains(text, want) {
		t.Fatalf("tool error %q does not contain %q", text, want)
	}
}

// setupMCPFixture builds a handler with a real archive, index, job store, and
// the same NNTP fixture used by the completeness tests.
func setupMCPFixture(t *testing.T) (mcpDeps, http.Handler) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go replyToCheckFixture(connection)
		}
	}()
	providerConfig := config.Provider{
		Name: "fixture", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		Username: "fixture-user", Password: "fixture-pass", Connections: 2,
	}
	providers := map[string]*nntp.Provider{providerConfig.Name: nntp.New(providerConfig)}
	dir := t.TempDir()
	database, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	logger := slog.New(slog.DiscardHandler)
	archiveDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(archiveDir, ".nzb-scout-header-archive"), []byte("nzb-scout-header-archive-v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := headerarchive.NewPilot(t.Context(), archiveDir, dir, logger)
	index := headerarchive.NewIndexPilot(t.Context(), archiveDir, dir, logger)
	options := Options{
		Logger: logger,
		Config: &config.Config{
			Providers: []config.Provider{providerConfig},
			Engines:   []config.Engine{{Name: "directsearch", Enabled: true, Groups: []string{"alt.binaries.fixture"}}},
		},
		Providers:     providers,
		HeaderArchive: archive,
		HeaderIndex:   index,
	}
	deps := mcpDeps{database: database, options: options, logger: logger}

	// Archive one fixture article, then import it into the header index.
	_, started := archive.Start(providerConfig.Name, "alt.binaries.fixture", headerarchive.RunOptions{Positions: 10000}, providers[providerConfig.Name])
	if !started {
		t.Fatal("archive run did not start")
	}
	waitForPilotStatus(t, func() headerarchive.Status { return archive.Status(providerConfig.Name, "alt.binaries.fixture") })
	_, started = index.Start(providerConfig.Name, "alt.binaries.fixture")
	if !started {
		t.Fatal("index import did not start")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, err := index.Status(t.Context(), providerConfig.Name, "alt.binaries.fixture")
		if err != nil {
			t.Fatal(err)
		}
		if status.State == "complete" {
			break
		}
		if status.State != "running" || time.Now().After(deadline) {
			t.Fatalf("index import did not complete: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return deps, NewHandler(database, options)
}

func waitForPilotStatus(t *testing.T, status func() headerarchive.Status) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		current := status()
		if current.State == "complete" {
			return
		}
		if current.State != "running" || time.Now().After(deadline) {
			t.Fatalf("archive run did not complete: %+v", current)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestMCPListsReadOnlyTools(t *testing.T) {
	deps, _ := setupMCPFixture(t)
	session := connectMCP(t, deps)
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, tool := range listed.Tools {
		got[tool.Name] = true
	}
	want := []string{"header_search", "abook_search", "archive_status", "job_status"}
	for _, name := range want {
		if !got[name] {
			t.Fatalf("tools/list = %v, missing %q", listed.Tools, name)
		}
	}
	if len(listed.Tools) != len(want) {
		t.Fatalf("tools/list returned %d tools, want %d", len(listed.Tools), len(want))
	}
	for _, tool := range listed.Tools {
		for _, forbidden := range []string{"send", "start", "archive_run", "create", "cancel", "delete"} {
			if strings.Contains(tool.Name, forbidden) {
				t.Fatalf("tool %q looks like a mutation", tool.Name)
			}
		}
	}
}

func TestMCPHeaderSearch(t *testing.T) {
	deps, _ := setupMCPFixture(t)
	catalogue := &fakeAbookCatalogue{}
	deps.abook = catalogue
	session := connectMCP(t, deps)

	result := callMCPTool(t, session, "header_search", map[string]any{
		"provider": "fixture", "group": "alt.binaries.fixture", "needle": "fixture",
	})
	var matches headerarchive.IndexMatches
	toolOutput(t, result, &matches)
	if len(matches.Matches) != 1 || matches.Matches[0].Subject != "Fixture" || matches.Matches[0].Number != "17" {
		t.Fatalf("header_search matches = %+v", matches.Matches)
	}

	for _, tc := range []struct {
		name    string
		args    map[string]any
		wantErr string
	}{
		{"missing index", map[string]any{"provider": "fixture", "group": "alt.binaries.fixture", "needle": "x"}, "disabled"},
		{"unknown provider", map[string]any{"provider": "missing", "group": "alt.binaries.fixture", "needle": "fixture"}, "was not found"},
		{"unsaved group", map[string]any{"provider": "fixture", "group": "alt.binaries.other", "needle": "fixture"}, "direct search engine"},
		{"empty needle", map[string]any{"provider": "fixture", "group": "alt.binaries.fixture", "needle": "  "}, "1 to 512"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			broken := deps
			if tc.name == "missing index" {
				broken.options.HeaderIndex = nil
			}
			brokenSession := connectMCP(t, broken)
			expectToolError(t, callMCPTool(t, brokenSession, "header_search", tc.args), tc.wantErr)
		})
	}
}

func TestMCPAbookSearch(t *testing.T) {
	deps, _ := setupMCPFixture(t)
	catalogue := &fakeAbookCatalogue{page: abook.Page{
		Items: []abook.Release{{
			ID: "123", URL: "https://abook.link/d/123-glass-moon", Subject: "Glass & Moon",
			Book: &abook.Book{Title: "Glass & Moon", Narrator: "Fixture Narrator"},
		}},
	}}
	deps.abook = catalogue
	session := connectMCP(t, deps)

	result := callMCPTool(t, session, "abook_search", map[string]any{"title": "Glass & Moon", "narrator": "Fixture"})
	var page abookSearchResult
	toolOutput(t, result, &page)
	if catalogue.calls != 1 || catalogue.lastPass.Get("title") != "Glass & Moon" ||
		catalogue.lastPass.Get("narrator") != "Fixture" || len(page.Items) != 1 ||
		page.Items[0].URL != "https://abook.link/d/123-glass-moon" || page.Items[0].Title != "Glass & Moon" {
		t.Fatalf("abook_search page = %+v, upstream query = %v", page, catalogue.lastPass)
	}

	// No filters is a tool error before any upstream call.
	empty := callMCPTool(t, session, "abook_search", map[string]any{})
	expectToolError(t, empty, "catalogue search filter")
	if catalogue.calls != 1 {
		t.Fatal("invalid abook_search arguments reached the catalogue")
	}

	// Unconfigured catalogue reports a clear tool error.
	unconfigured := deps
	unconfigured.abook = nil
	unconfigured.options.Abook = nil
	unconfiguredSession := connectMCP(t, unconfigured)
	expectToolError(t, callMCPTool(t, unconfiguredSession, "abook_search", map[string]any{"title": "x"}), "not configured")

	// Upstream failures map to actionable tool errors.
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"unauthorized", &abook.Error{Status: http.StatusUnauthorized}, "invalid, expired, or revoked"},
		{"forbidden", &abook.Error{Status: http.StatusForbidden}, "catalogue access"},
		{"rate limited", &abook.Error{Status: http.StatusTooManyRequests, RetryAfter: 7}, "7 seconds"},
		{"unreachable", &abook.Error{Status: http.StatusBadGateway}, "could not read the abook.link catalogue"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			broken := deps
			broken.abook = &fakeAbookCatalogue{err: tc.err}
			brokenSession := connectMCP(t, broken)
			expectToolError(t, callMCPTool(t, brokenSession, "abook_search", map[string]any{"title": "x"}), tc.want)
		})
	}
}

func TestMCPArchiveStatus(t *testing.T) {
	deps, _ := setupMCPFixture(t)
	session := connectMCP(t, deps)

	result := callMCPTool(t, session, "archive_status", map[string]any{
		"provider": "fixture", "group": "alt.binaries.fixture",
	})
	var status archiveStatusResult
	toolOutput(t, result, &status)
	if status.Run.State != "complete" || status.Coverage == nil ||
		status.Coverage.ChunkCount != 1 || status.Coverage.CoveredPositions != 1 ||
		status.Index == nil || status.Index.IndexedHeaders != 1 {
		t.Fatalf("archive_status = %+v", status)
	}

	for _, tc := range []struct {
		name    string
		args    map[string]any
		wantErr string
	}{
		{"disabled archive", map[string]any{"provider": "fixture", "group": "alt.binaries.fixture"}, "disabled"},
		{"unknown provider", map[string]any{"provider": "missing", "group": "alt.binaries.fixture"}, "was not found"},
		{"unsaved group", map[string]any{"provider": "fixture", "group": "alt.binaries.other"}, "direct search engine"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			broken := deps
			if tc.name == "disabled archive" {
				broken.options.HeaderArchive = nil
			}
			brokenSession := connectMCP(t, broken)
			expectToolError(t, callMCPTool(t, brokenSession, "archive_status", tc.args), tc.wantErr)
		})
	}
}

func TestMCPJobStatus(t *testing.T) {
	deps, _ := setupMCPFixture(t)
	job := &domain.Job{
		ID:     "fixture-job",
		Status: "running",
		Query:  domain.Query{Header: "fixture", FirstHit: true},
		Engines: map[string]domain.EngineState{
			"nzbindex": {Status: "running"},
		},
	}
	if err := deps.database.CreateJob(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	// SaveJob only accepts transitions out of the running state.
	job.Status = "done"
	finished := time.Now().UTC()
	job.FinishedAt = &finished
	job.Engines["nzbindex"] = domain.EngineState{Status: "done", Count: 1, DurationMs: 12}
	job.Results = []domain.Result{{ID: "result-1", Subject: "Fixture"}}
	if err := deps.database.SaveJob(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	session := connectMCP(t, deps)

	result := callMCPTool(t, session, "job_status", map[string]any{"jobId": "fixture-job"})
	var status jobStatusResult
	toolOutput(t, result, &status)
	if status.ID != "fixture-job" || status.Status != "done" || status.ResultCount != 1 ||
		status.Engines["nzbindex"].Count != 1 || status.FinishedAt == nil {
		t.Fatalf("job_status = %+v", status)
	}

	expectToolError(t, callMCPTool(t, session, "job_status", map[string]any{"jobId": "missing"}), "no job")
	expectToolError(t, callMCPTool(t, session, "job_status", map[string]any{"jobId": "  "}), "valid job ID")
}

func TestMCPOverHTTP(t *testing.T) {
	deps, handler := setupMCPFixture(t)
	deps.abook = &fakeAbookCatalogue{}

	post := func(body string, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json, text/event-stream")
		for name, value := range headers {
			request.Header.Set(name, value)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	// Cross-origin browser POSTs are rejected before reaching the MCP handler.
	crossOrigin := post(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, map[string]string{
		"Origin":         "https://elsewhere.test",
		"Sec-Fetch-Site": "cross-site",
	})
	if crossOrigin.Code != http.StatusForbidden {
		t.Fatalf("cross-origin MCP POST returned %d: %s", crossOrigin.Code, crossOrigin.Body)
	}

	listed := post(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, nil)
	if listed.Code != http.StatusOK {
		t.Fatalf("tools/list returned %d: %s", listed.Code, listed.Body)
	}
	body := listed.Body.String()
	// The streamable transport answers with an SSE stream or plain JSON.
	for _, line := range strings.Split(body, "\n") {
		if data, ok := strings.CutPrefix(strings.TrimSpace(line), "data:"); ok {
			body = data
			break
		}
	}
	var reply struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(body)), &reply); err != nil || len(reply.Result.Tools) != 4 {
		t.Fatalf("tools/list response = %s (%v)", listed.Body, err)
	}

	// A tool call over HTTP returns structured content.
	call := post(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"job_status","arguments":{"jobId":"missing"}}}`, nil)
	if call.Code != http.StatusOK || !strings.Contains(call.Body.String(), "no job") {
		t.Fatalf("tools/call job_status returned %d: %s", call.Code, call.Body)
	}
	if strings.Contains(call.Body.String(), "fixture-pass") {
		t.Fatal("MCP response leaked provider credentials")
	}
}
