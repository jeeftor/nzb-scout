package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/search"
)

type diagnosticIndex struct {
	fixtureIndex
	header string
	budget time.Duration
	err    error
}

func (f *diagnosticIndex) Search(ctx context.Context, query domain.Query, _ func(int64, int64)) ([]domain.Result, error) {
	f.calls.Add(1)
	f.header = query.Header
	if deadline, ok := ctx.Deadline(); ok {
		f.budget = time.Until(deadline)
	}
	return nil, f.err
}

func TestSettingsEngineAndProviderOperations(t *testing.T) {
	const timeout = 2 * time.Second
	index := &diagnosticIndex{}
	service := search.New(nil, []search.Registration{{Engine: index, Timeout: timeout}}, nil, search.Options{})
	cfg := &config.Config{
		Engines: []config.Engine{
			{Name: "directsearch", Enabled: true},
			{Name: "easynews", Enabled: true, DisabledReason: "missing Easynews credentials"},
			{Name: "nzbking", Enabled: false},
			{Name: "nzbindex", Enabled: true},
		},
		Providers: []config.Provider{{Name: "primary", Host: "news.example.test", Connections: 4, Username: "fixture-user", Password: "fixture-provider-secret"}},
		Easynews:  config.Easynews{Username: "fixture-easynews-user"},
	}
	handler := NewHandler(nil, Options{Config: cfg, Search: service})
	request := func(method, path, origin string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, req)
		if result.Code != want {
			t.Fatalf("%s %s returned %d: %s", method, path, result.Code, result.Body)
		}
		return result
	}
	engines := func() []engineMetadata {
		t.Helper()
		var list []engineMetadata
		response := request(http.MethodGet, "/api/v1/engines", "", http.StatusOK)
		if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil || len(list) != 4 || strings.Contains(response.Body.String(), "fixture-easynews-user") {
			t.Fatalf("unexpected engine list: %s, %v", response.Body, err)
		}
		return list
	}
	list := engines()
	var names []string
	for i, engine := range list {
		names = append(names, engine.Name)
		if engine.Order != i+1 || (engine.Name == "nzbindex") != engine.Enabled {
			t.Fatalf("unexpected engine status: %+v", engine)
		}
	}
	if !slices.Equal(names, []string{"nzbking", "nzbindex", "easynews", "directsearch"}) || list[1].Healthy != nil || list[2].DisabledReason != "missing Easynews credentials" || list[3].DisabledReason == "" {
		t.Fatalf("unexpected engine order, availability, or initial health: %+v", list)
	}

	const testPath = "/api/v1/engines/nzbindex/test"
	request(http.MethodPost, testPath, "https://another.example.test", http.StatusForbidden)
	request(http.MethodPost, "/api/v1/engines/easynews/test", "", http.StatusServiceUnavailable)
	request(http.MethodPost, "/api/v1/engines/missing/test", "", http.StatusNotFound)
	if index.calls.Load() != 0 {
		t.Fatal("forbidden or unavailable checks reached the engine")
	}
	response := request(http.MethodPost, testPath, "", http.StatusOK)
	var result search.EngineTest
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || !result.OK || index.header != "nzbscoutdiagnosticprobe" || index.budget <= 0 || index.budget > timeout {
		t.Fatalf("unexpected probe result or input: %+v, %v, header=%q, budget=%s", result, err, index.header, index.budget)
	}
	if health := engines()[1].EngineHealth; health.Healthy == nil || !*health.Healthy || health.LastOK == nil || health.P50Ms == nil {
		t.Fatalf("successful probe did not update health: %+v", health)
	}

	index.err = errors.New("remote error with fixture-secret")
	response = request(http.MethodPost, testPath, "", http.StatusOK)
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.OK || result.Error == "" || strings.Contains(response.Body.String(), "fixture-secret") {
		t.Fatalf("unexpected or unsafe failed probe response: %s, %v", response.Body, err)
	}
	if health := engines()[1].EngineHealth; health.Healthy == nil || *health.Healthy || health.LastOK == nil || health.LastError != result.Error {
		t.Fatalf("failed probe did not update health safely: %+v", health)
	}

	providers := request(http.MethodGet, "/api/v1/providers", "", http.StatusOK)
	var metadata []providerMetadata
	if err := json.Unmarshal(providers.Body.Bytes(), &metadata); err != nil || len(metadata) != 1 || metadata[0] != (providerMetadata{Name: "primary", Host: "news.example.test", Connections: 4}) {
		t.Fatalf("unexpected provider metadata: %+v, %v", metadata, err)
	}
	if strings.Contains(providers.Body.String(), "fixture-provider-secret") || strings.Contains(providers.Body.String(), "fixture-user") {
		t.Fatal("provider metadata exposed credentials")
	}
}
