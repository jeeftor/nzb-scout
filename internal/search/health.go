package search

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

// EngineHealth describes observed search performance. Unknown metrics are omitted.
type EngineHealth struct {
	Healthy   *bool      `json:"healthy,omitempty"`
	LastOK    *time.Time `json:"lastOk,omitempty"`
	LastError string     `json:"lastError,omitempty"`
	P50Ms     *int64     `json:"p50Ms,omitempty"`
}

// EngineTest reports the outcome of one diagnostic search.
type EngineTest struct {
	OK            bool   `json:"ok"`
	LatencyMs     int64  `json:"latencyMs"`
	Error         string `json:"error,omitempty"`
	Code          string `json:"code,omitempty"`
	HTTPStatus    int    `json:"httpStatus,omitempty"`
	Overview      string `json:"overview,omitempty"`
	OverviewError string `json:"overviewError,omitempty"`
}

const engineHealthWindow = 50

type engineHealthBook struct {
	mu      sync.Mutex
	samples map[string]*engineSamples
}

type engineSamples struct {
	lastOK    time.Time
	lastError string
	healthy   bool
	durations [engineHealthWindow]int64
	count     int
	next      int
}

// EngineHealth returns the metrics for a registered engine and whether it is available.
func (s *Service) EngineHealth(name string) (EngineHealth, bool) {
	if _, available := s.registration(name); !available {
		return EngineHealth{}, false
	}
	s.health.mu.Lock()
	defer s.health.mu.Unlock()
	state := s.health.samples[name]
	if state == nil {
		return EngineHealth{}, true
	}
	ordered := slices.Clone(state.durations[:state.count])
	slices.Sort(ordered)
	lower := ordered[(len(ordered)-1)/2]
	upper := ordered[len(ordered)/2]
	median := lower + (upper-lower)/2
	healthy := state.healthy
	health := EngineHealth{Healthy: &healthy, LastError: state.lastError, P50Ms: &median}
	if !state.lastOK.IsZero() {
		lastOK := state.lastOK
		health.LastOK = &lastOK
	}
	return health, true
}

// TestEngine runs a synthetic query against a registered engine within its configured deadline.
func (s *Service) TestEngine(ctx context.Context, name string) (EngineTest, error) {
	registration, available := s.registration(name)
	if !available {
		return EngineTest{}, &domain.Problem{Code: "engine_unavailable", Message: "The search engine is unavailable."}
	}
	// A diagnostic should exercise upstream search without sending a user's query.
	query := domain.Query{Header: "nzbscoutdiagnosticprobe", FirstHit: true}
	probeCtx, cancel := context.WithTimeout(ctx, registration.Timeout)
	defer cancel()
	started := time.Now()
	var err error
	var count int
	if diagnostic, ok := registration.Engine.(interface{ Test(context.Context) error }); ok {
		err = diagnostic.Test(probeCtx)
	} else {
		err = registration.Engine.Validate(query)
		if err == nil {
			var results []domain.Result
			results, err = registration.Engine.Search(probeCtx, query, func(int64, int64) {})
			count = len(results)
		}
	}
	result := EngineTest{OK: err == nil && probeCtx.Err() == nil, LatencyMs: time.Since(started).Milliseconds()}
	var failure *domain.EngineFailure
	if !result.OK {
		failure = describeEngineFailure(probeCtx.Err(), err, "search_failed")
		result.Error, result.Code, result.HTTPStatus = failure.Error(), failure.Code, failure.HTTPStatus
	}
	if ctx.Err() == nil {
		s.recordEngineCall(name, result.LatencyMs, result.Error)
		s.logEngineOutcome(name, "diagnostic", "", "", result.LatencyMs, count, failure)
	}
	return result, nil
}

func (s *Service) recordEngineCall(name string, latency int64, failure string) {
	s.health.mu.Lock()
	defer s.health.mu.Unlock()
	state := s.health.samples[name]
	if state == nil {
		state = &engineSamples{}
		s.health.samples[name] = state
	}
	state.durations[state.next] = latency
	state.next = (state.next + 1) % engineHealthWindow
	state.count = min(state.count+1, engineHealthWindow)
	state.healthy = failure == ""
	if state.healthy {
		state.lastOK = time.Now().UTC()
	} else {
		state.lastError = failure
	}
}
