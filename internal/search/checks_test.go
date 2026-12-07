package search

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/store"
)

func TestCompletenessReportsProviderProgressAndProtocolErrors(t *testing.T) {
	statStarted := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	releaseArticles := func() { once.Do(func() { close(release) }) }
	var started sync.Once
	primary := checkProviderFixture(t, func(id string) string {
		started.Do(func() { close(statStarted) })
		<-release
		if id == "<missing@fixture>" {
			return "430 article missing"
		}
		return "223 article found"
	})
	backup := checkProviderFixture(t, func(string) string { return "480 echoed-fixture-password" })
	defer releaseArticles()
	options := fixtureOptions(t.TempDir())
	options.Check = config.Check{Providers: []string{"primary", "backup"}}
	options.CheckProviders = map[string]*nntp.Provider{"Primary": primary, "backup": backup, "disabled": nil}
	database, err := store.Open(t.Context(), options.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	raw := `<nzb><file subject="fixture"><segments><segment number="1">found@fixture</segment><segment number="2">missing@fixture</segment></segments></file></nzb>`
	engine := stagedEngine{
		name:   "fixture",
		search: func(context.Context) ([]domain.Result, error) { return []domain.Result{{Ref: "fixture"}}, nil },
		fetch:  func(context.Context, domain.Result) ([]byte, error) { return []byte(raw), nil },
	}
	service := New(database, []Registration{{Engine: engine, Timeout: time.Second}}, nil, options)
	job := finishFixtureJob(t, service, database, domain.Query{Header: "fixture"}, nil)
	resultID := job.Results[0].ID
	events, stop := service.Subscribe(job.ID)
	defer stop()
	if err := service.ValidateCheckProviders([]string{"disabled"}); checkErrorCode(err) != "check_unavailable" {
		t.Fatalf("disabled provider = %v", err)
	}
	if err := service.ValidateCheckProviders([]string{"primary", "Primary"}); checkErrorCode(err) != "invalid_providers" {
		t.Fatalf("duplicate provider = %v", err)
	}

	request, cancel := context.WithCancel(t.Context())
	checkID, done, err := service.StartCheck(request, resultID, true, nil)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-statStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("fixture received no STAT request")
	}
	duplicate, duplicateDone, err := service.StartCheck(t.Context(), resultID, true, []string{"backup", "PRIMARY"})
	if err != nil || duplicate != checkID || duplicateDone != done {
		t.Fatalf("retry started another check: %s, %v", duplicate, err)
	}
	if _, _, err := service.StartCheck(t.Context(), resultID, false, nil); checkErrorCode(err) != "check_in_progress" {
		t.Fatalf("conflicting work = %v", err)
	}
	running, err := service.LatestCheck(t.Context(), resultID)
	if err != nil || running.Status != "running" || running.ID != checkID {
		t.Fatalf("running report = %+v, %v", running, err)
	}
	releaseArticles()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("completeness check did not finish")
	}
	report, err := service.LatestCheck(t.Context(), resultID)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "done" || report.ID != checkID || report.ResultID != resultID || !report.Full || len(report.Providers) != 2 {
		t.Fatalf("completed report = %+v", report)
	}
	success, failed := report.Providers[0], report.Providers[1]
	if success.Provider != "Primary" || !success.Done || success.Total != 2 || success.Checked != 2 || success.Present != 1 ||
		success.Percent == nil || *success.Percent != 50 {
		t.Fatalf("provider coverage = %+v", success)
	}
	if !failed.Done || failed.Percent != nil || failed.Error == "" || strings.Contains(failed.Error, "echoed-fixture-password") {
		t.Fatalf("failed provider = %+v", failed)
	}
	final := map[string]bool{}
	for len(events) > 0 {
		event := <-events
		if event.Name == "check" {
			payload := event.Data.(checkEvent)
			if payload.CheckID != checkID || payload.ResultID != resultID {
				t.Fatalf("incorrect check event: %+v", payload)
			}
			if payload.Done {
				final[payload.Provider] = true
			}
		}
	}
	if !final["Primary"] || !final["backup"] {
		t.Fatalf("missing terminal check events: %v", final)
	}
}

func checkErrorCode(err error) string {
	var problem *domain.Problem
	if errors.As(err, &problem) {
		return problem.Code
	}
	return ""
}

func checkProviderFixture(t *testing.T, stat func(string) string) *nntp.Provider {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var serving sync.WaitGroup
	serving.Go(func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			serving.Go(func() {
				defer connection.Close()
				_ = connection.SetDeadline(time.Now().Add(5 * time.Second))
				_, _ = io.WriteString(connection, "200 fixture ready\r\n")
				lines := bufio.NewScanner(connection)
				for lines.Scan() {
					command := lines.Text()
					switch {
					case command == "AUTHINFO USER fixture-account":
						_, _ = io.WriteString(connection, "381 password required\r\n")
					case command == "AUTHINFO PASS fixture-password":
						_, _ = io.WriteString(connection, "281 accepted\r\n")
					case strings.HasPrefix(command, "STAT "):
						_, _ = fmt.Fprint(connection, stat(strings.TrimPrefix(command, "STAT "))+"\r\n")
					default:
						t.Errorf("unexpected fixture NNTP command: %q", command)
						return
					}
				}
			})
		}
	})
	t.Cleanup(func() {
		_ = listener.Close()
		serving.Wait()
	})
	port := listener.Addr().(*net.TCPAddr).Port
	return nntp.New(config.Provider{Host: "127.0.0.1", Port: port, Username: "fixture-account", Password: "fixture-password", Connections: 2})
}
