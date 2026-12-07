package search

import (
	"context"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/store"
)

func TestEngineHealthKeepsLastFiftyCalls(t *testing.T) {
	service := New(nil, []Registration{{Engine: stagedEngine{name: "nzbindex"}}}, nil, Options{})
	if health, available := service.EngineHealth("nzbindex"); !available || health.Healthy != nil || health.P50Ms != nil {
		t.Fatalf("engine without observations should be available with unknown health: %+v", health)
	}
	if _, available := service.EngineHealth("unknown"); available {
		t.Fatal("unregistered engine was marked available")
	}
	for latency := int64(0); latency < 54; latency++ {
		service.recordEngineCall("nzbindex", latency, "")
	}
	service.recordEngineCall("nzbindex", 54, "diagnostic failed")
	health, _ := service.EngineHealth("nzbindex")
	if health.Healthy == nil || *health.Healthy || health.LastOK == nil || health.LastError != "diagnostic failed" || health.P50Ms == nil || *health.P50Ms != 29 {
		t.Fatalf("unexpected metrics after the last failure: %+v", health)
	}
	service.recordEngineCall("nzbindex", 55, "")
	health, _ = service.EngineHealth("nzbindex")
	if health.Healthy == nil || !*health.Healthy || health.LastError != "diagnostic failed" || health.P50Ms == nil || *health.P50Ms != 30 {
		t.Fatalf("unexpected metrics after recovery: %+v", health)
	}
}

func TestCompletedSearchUpdatesEngineHealth(t *testing.T) {
	options := fixtureOptions(t.TempDir())
	database, err := store.Open(t.Context(), options.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	engine := stagedEngine{name: "nzbindex", search: func(context.Context) ([]domain.Result, error) { return nil, nil }}
	service := New(database, []Registration{{Engine: engine, Timeout: time.Second}}, nil, options)
	finishFixtureJob(t, service, database, domain.Query{Header: "fixture"}, nil)
	health, _ := service.EngineHealth("nzbindex")
	if health.Healthy == nil || !*health.Healthy || health.LastOK == nil {
		t.Fatalf("completed empty search did not update health: %+v", health)
	}
}
