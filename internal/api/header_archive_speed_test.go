package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/headerarchive"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/search"
	"github.com/jeeftor/nzb-scout/internal/store"
)

// replyToSpeedFixture serves a large group with slow OVER responses so an
// archive run stays active long enough for live speed changes.
func replyToSpeedFixture(connection net.Conn) {
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
	_, _ = io.WriteString(connection, "200 NNTP fixture\r\n")
	commands := bufio.NewScanner(connection)
	for commands.Scan() {
		var response string
		switch commands.Text() {
		case "AUTHINFO USER fixture-user":
			response = "381 password required"
		case "AUTHINFO PASS fixture-pass":
			response = "281 authenticated"
		case "GROUP alt.binaries.fixture":
			response = "211 200000 1 200000 alt.binaries.fixture"
		case "QUIT":
			_, _ = io.WriteString(connection, "205 closing\r\n")
			return
		default:
			if strings.HasPrefix(commands.Text(), "OVER ") {
				time.Sleep(200 * time.Millisecond)
				response = "423 empty"
			} else {
				response = "500 unknown fixture command"
			}
		}
		if _, err := fmt.Fprintf(connection, "%s\r\n", response); err != nil {
			return
		}
	}
}

func TestGroupArchiveSpeedEndpoint(t *testing.T) {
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
			go replyToSpeedFixture(connection)
		}
	}()
	provider := config.Provider{
		Name: "fixture", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		Username: "fixture-user", Password: "fixture-pass", Connections: 4,
	}
	providers := map[string]*nntp.Provider{provider.Name: nntp.New(provider)}
	dir := t.TempDir()
	database, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	logger := slog.New(slog.DiscardHandler)
	index := &fixtureIndex{results: []domain.Result{{Ref: "good", Subject: "fixture"}}}
	service := search.New(database, []search.Registration{{Engine: index, Timeout: time.Second}}, nil, search.Options{
		DataDir: dir, Limit: 2, Logger: logger,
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
		Logger: logger, Search: service, Providers: providers,
		Config: &config.Config{
			Providers: []config.Provider{provider},
			Engines:   []config.Engine{{Name: "directsearch", Groups: []string{"alt.binaries.fixture"}}},
		},
		HeaderArchive: headerarchive.NewPilot(t.Context(), archiveDir, dir, logger),
	})

	archivePath := "/api/v1/providers/fixture/groups/archive?group=alt.binaries.fixture"
	speedPath := "/api/v1/providers/fixture/groups/archive/speed?group=alt.binaries.fixture"

	// Invalid bodies are rejected whether or not a run is active.
	for _, body := range []string{`{}`, `{"auto":false}`, `{"workers":0}`, `{"workers":9}`, `{"auto":true,"workers":2}`, `{"speed":3}`} {
		response := requestAPI(handler, http.MethodPost, speedPath, body)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("speed change %s returned %d: %s", body, response.Code, response.Body)
		}
		checkContract(t, http.MethodPost, speedPath, response)
	}
	// Unknown groups and providers are rejected like the other archive mutations.
	if response := requestAPI(handler, http.MethodPost, "/api/v1/providers/fixture/groups/archive/speed?group=alt.binaries.missing", `{"workers":2}`); response.Code != http.StatusBadRequest {
		t.Fatalf("unsaved group speed change returned %d: %s", response.Code, response.Body)
	}
	if response := requestAPI(handler, http.MethodPost, "/api/v1/providers/other/groups/archive/speed?group=alt.binaries.fixture", `{"workers":2}`); response.Code != http.StatusNotFound {
		t.Fatalf("unknown provider speed change returned %d: %s", response.Code, response.Body)
	}
	// No run is active yet.
	idle := requestAPI(handler, http.MethodPost, speedPath, `{"workers":2}`)
	if idle.Code != http.StatusConflict {
		t.Fatalf("speed change without a run returned %d: %s", idle.Code, idle.Body)
	}
	checkContract(t, http.MethodPost, speedPath, idle)

	started := requestAPI(handler, http.MethodPost, archivePath, `{"positions":200000,"workers":1}`)
	if started.Code != http.StatusAccepted {
		t.Fatalf("archive start returned %d: %s", started.Code, started.Body)
	}
	checkContract(t, http.MethodPost, archivePath, started)

	// Wait until the run reports fetches in flight.
	deadline := time.Now().Add(5 * time.Second)
	for {
		statusResponse := requestAPI(handler, http.MethodGet, archivePath, "")
		var status headerarchive.Status
		if err := json.Unmarshal(statusResponse.Body.Bytes(), &status); err != nil || statusResponse.Code != http.StatusOK {
			t.Fatalf("archive status returned %d: %s (%v)", statusResponse.Code, statusResponse.Body, err)
		}
		if status.State == "running" && status.Workers > 0 {
			if status.Speed != "1" {
				t.Fatalf("running status speed = %q, want %q", status.Speed, "1")
			}
			// The fetch pool reports one workerStates entry per worker, and
			// every in-flight range names its worker.
			if len(status.WorkerStates) == 0 {
				t.Fatalf("running status missing workerStates: %+v", status)
			}
			ids := map[string]bool{}
			for _, worker := range status.WorkerStates {
				if worker.ID == "" || worker.Stage == "" {
					t.Fatalf("worker state missing id or stage: %+v", worker)
				}
				ids[worker.ID] = true
			}
			for _, active := range status.ActiveRanges {
				if !ids[active.Worker] {
					t.Fatalf("active range %s-%s names unknown worker %q", active.First, active.Last, active.Worker)
				}
			}
			break
		}
		if status.State != "running" || time.Now().After(deadline) {
			t.Fatalf("archive run did not reach the fetch phase: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Grow the pool mid-run; the response carries the confirmed mode.
	grown := requestAPI(handler, http.MethodPost, speedPath, `{"workers":3}`)
	if grown.Code != http.StatusOK {
		t.Fatalf("speed increase returned %d: %s", grown.Code, grown.Body)
	}
	checkContract(t, http.MethodPost, speedPath, grown)
	var grownStatus headerarchive.Status
	if err := json.Unmarshal(grown.Body.Bytes(), &grownStatus); err != nil || grownStatus.Speed != "3" {
		t.Fatalf("speed increase status = %+v (%v)", grownStatus, err)
	}

	// Switch to Auto mid-run.
	auto := requestAPI(handler, http.MethodPost, speedPath, `{"auto":true}`)
	if auto.Code != http.StatusOK {
		t.Fatalf("speed auto switch returned %d: %s", auto.Code, auto.Body)
	}
	checkContract(t, http.MethodPost, speedPath, auto)
	var autoStatus headerarchive.Status
	if err := json.Unmarshal(auto.Body.Bytes(), &autoStatus); err != nil || autoStatus.Speed != "auto" {
		t.Fatalf("speed auto status = %+v (%v)", autoStatus, err)
	}

	// The polled status keeps reporting the confirmed mode.
	deadline = time.Now().Add(2 * time.Second)
	for {
		statusResponse := requestAPI(handler, http.MethodGet, archivePath, "")
		var status headerarchive.Status
		if err := json.Unmarshal(statusResponse.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		if status.State == "running" && status.Speed == "auto" {
			break
		}
		if status.State != "running" || time.Now().After(deadline) {
			t.Fatalf("status did not keep the Auto speed: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Cancellation still works, and a finished run rejects further changes.
	cancelled := requestAPI(handler, http.MethodDelete, archivePath, "")
	if cancelled.Code != http.StatusOK {
		t.Fatalf("archive cancel returned %d: %s", cancelled.Code, cancelled.Body)
	}
	deadline = time.Now().Add(3 * time.Second)
	for {
		statusResponse := requestAPI(handler, http.MethodGet, archivePath, "")
		var status headerarchive.Status
		if err := json.Unmarshal(statusResponse.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		if status.State != "running" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("archive did not stop after cancel: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	late := requestAPI(handler, http.MethodPost, speedPath, `{"workers":2}`)
	if late.Code != http.StatusConflict {
		t.Fatalf("speed change after the run returned %d: %s", late.Code, late.Body)
	}
	checkContract(t, http.MethodPost, speedPath, late)
}
