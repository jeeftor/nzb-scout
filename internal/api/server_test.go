package api

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/headerarchive"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/search"
	"github.com/jeeftor/nzb-scout/internal/store"
)

func TestServerRestartEndpoint(t *testing.T) {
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
	provider := nntp.New(config.Provider{
		Name: "fixture", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		Username: "fixture-user", Password: "fixture-pass", Connections: 1,
	})
	dir := t.TempDir()
	database, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	logger := slog.New(slog.DiscardHandler)
	service := search.New(database, nil, nil, search.Options{DataDir: dir, Logger: logger})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := service.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	archiveDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(archiveDir, ".nzb-scout-header-archive"), []byte("nzb-scout-header-archive-v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pilot := headerarchive.NewPilot(t.Context(), archiveDir, dir, logger)
	restarted := make(chan struct{}, 2)
	handler := NewHandler(database, Options{
		Logger: logger, Search: service, HeaderArchive: pilot,
		Restart: func() { restarted <- struct{}{} },
	})
	path := "/api/v1/server/restart"

	waitRestart := func() {
		t.Helper()
		select {
		case <-restarted:
		case <-time.After(3 * time.Second):
			t.Fatal("restart trigger did not fire after the response")
		}
	}

	// Cross-origin mutations are refused before the handler runs.
	crossOrigin := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"confirm":true}`))
	request.Header.Set("Origin", "https://elsewhere.example")
	handler.ServeHTTP(crossOrigin, request)
	if crossOrigin.Code != http.StatusForbidden {
		t.Fatalf("cross-origin restart returned %d: %s", crossOrigin.Code, crossOrigin.Body)
	}
	checkContract(t, http.MethodPost, path, crossOrigin)

	// An invalid body is rejected.
	invalid := requestAPI(handler, http.MethodPost, path, `{"confirm":"yes"}`)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid restart body returned %d: %s", invalid.Code, invalid.Body)
	}
	checkContract(t, http.MethodPost, path, invalid)

	// With no archive run the restart is accepted and the trigger fires.
	accepted := requestAPI(handler, http.MethodPost, path, "")
	if accepted.Code != http.StatusAccepted || !strings.Contains(accepted.Body.String(), `"restarting"`) {
		t.Fatalf("idle restart returned %d: %s", accepted.Code, accepted.Body)
	}
	checkContract(t, http.MethodPost, path, accepted)
	waitRestart()

	// Without a restart hook the endpoint reports it cannot restart.
	plain := NewHandler(database, Options{Logger: logger, Search: service})
	unavailable := requestAPI(plain, http.MethodPost, path, "")
	if unavailable.Code != http.StatusServiceUnavailable || !strings.Contains(unavailable.Body.String(), "restart_unavailable") {
		t.Fatalf("restart without a hook returned %d: %s", unavailable.Code, unavailable.Body)
	}
	checkContract(t, http.MethodPost, path, unavailable)

	// An active archive run blocks the restart with its state until confirmed.
	_, started := pilot.Start("fixture", "alt.binaries.fixture", headerarchive.RunOptions{Positions: 200000, Workers: 1}, provider)
	if !started {
		t.Fatal("archive run did not start")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, _, status, running := pilot.ActiveRun()
		if running && status.State == "running" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("archive run did not reach running state: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}

	conflict := requestAPI(handler, http.MethodPost, path, "")
	if conflict.Code != http.StatusConflict {
		t.Fatalf("restart during a run returned %d: %s", conflict.Code, conflict.Body)
	}
	checkContract(t, http.MethodPost, path, conflict)
	for _, want := range []string{`"archive_running"`, `"provider":"fixture"`, `"group":"alt.binaries.fixture"`, `"state":"running"`} {
		if !strings.Contains(conflict.Body.String(), want) {
			t.Fatalf("conflict body missing %s: %s", want, conflict.Body)
		}
	}
	select {
	case <-restarted:
		t.Fatal("restart fired without confirmation while a run was active")
	default:
	}

	confirmed := requestAPI(handler, http.MethodPost, path, `{"confirm":true}`)
	if confirmed.Code != http.StatusAccepted {
		t.Fatalf("confirmed restart returned %d: %s", confirmed.Code, confirmed.Body)
	}
	checkContract(t, http.MethodPost, path, confirmed)
	waitRestart()

	// The confirmed run is cancelled rather than left running into shutdown.
	deadline = time.Now().Add(5 * time.Second)
	for {
		status := pilot.Status("fixture", "alt.binaries.fixture")
		if status.State != "running" {
			if status.State != "cancelled" {
				t.Fatalf("archive run state after confirm = %q, want cancelled", status.State)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("archive run did not stop after the confirmed restart")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
