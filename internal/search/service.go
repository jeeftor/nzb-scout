// Package search runs header searches and SABnzbd handoffs.
package search

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/nzb"
	"github.com/jeeftor/nzb-scout/internal/sab"
	"github.com/jeeftor/nzb-scout/internal/store"
	"github.com/oklog/ulid/v2"
)

// Engine supplies candidates and their NZBs.
type Engine interface {
	Name() string
	// Validate returns a public reason when the engine cannot run the query.
	Validate(domain.Query) error
	Search(context.Context, domain.Query, func(int64, int64)) ([]domain.Result, error)
	FetchNZB(context.Context, domain.Result) ([]byte, error)
}

// Registration places an engine in the staged search plan with its request timeout.
type Registration struct {
	Engine  Engine
	Timeout time.Duration
	Stage   int
}

// Options configures the job limit and send defaults.
type Options struct {
	DataDir, Category string
	Priority, Limit   int
	Logger            *slog.Logger
	Check             config.Check
	CheckProviders    map[string]*nntp.Provider
	DefaultGroups     []string
}

// SendOptions carries overrides for a particular handoff.
type SendOptions struct {
	Name, Password, User string
	Category             *string
	Priority             *int
	Paused               bool
}

// Service owns running searches and their durable state.
type Service struct {
	database   *store.Store
	engines    []Registration // configured engines, fixed at startup
	syncedMu   sync.RWMutex
	synced     []Registration // engines discovered at runtime
	all        []Registration // both, in stage order
	sab        *sab.Client
	cache      nzb.Cache
	options    Options
	changes    sync.Mutex   // orders durable writes and their events
	history    sync.RWMutex // protects saved jobs needed by synchronous requests
	events     eventHub
	health     engineHealthBook
	mu         sync.Mutex
	active     map[string]*run
	checks     map[string]*checkRun
	providers  map[string]checkTarget
	closed     bool
	background sync.WaitGroup
}

type run struct {
	ctx          context.Context
	cancel       context.CancelFunc
	done         chan struct{}
	sending      bool
	engineStarts map[string]time.Time // owned by the search orchestrator
}

// New constructs a search service. Registrations in the same stage keep their supplied order.
func New(database *store.Store, registrations []Registration, downloader *sab.Client, options Options) *Service {
	engines := make([]Registration, 0, len(registrations))
	for _, registration := range registrations {
		if registration.Engine != nil {
			engines = append(engines, registration)
		}
	}
	slices.SortStableFunc(engines, func(a, b Registration) int { return cmp.Compare(a.Stage, b.Stage) })
	return &Service{
		database: database, engines: engines, all: engines, sab: downloader,
		cache: nzb.OpenCache(options.DataDir), options: options, active: make(map[string]*run),
		checks: make(map[string]*checkRun), providers: checkTargets(options.CheckProviders),
		events: eventHub{jobs: make(map[string]map[chan Event]struct{})},
		health: engineHealthBook{samples: make(map[string]*engineSamples)},
	}
}

// SABConfigured reports whether the active configuration specifies a SABnzbd connection with a key.
func (s *Service) SABConfigured() bool {
	return s.sab.Configured()
}

// TestSABnzbd verifies that the active connection can read SABnzbd categories.
func (s *Service) TestSABnzbd(ctx context.Context) error {
	return s.sab.TestConnection(ctx)
}

// SetSyncedEngines replaces the engines discovered at runtime. Running searches
// keep the engines they started with.
func (s *Service) SetSyncedEngines(registrations []Registration) {
	all := append(slices.Clone(s.engines), registrations...)
	slices.SortStableFunc(all, func(a, b Registration) int { return cmp.Compare(a.Stage, b.Stage) })
	s.syncedMu.Lock()
	defer s.syncedMu.Unlock()
	s.synced, s.all = slices.Clone(registrations), all
}

// SyncedEngines lists the engines discovered at runtime.
func (s *Service) SyncedEngines() []Registration {
	s.syncedMu.RLock()
	defer s.syncedMu.RUnlock()
	return slices.Clone(s.synced)
}

// registrations returns every engine in stage order. The slice is never modified in place.
func (s *Service) registrations() []Registration {
	s.syncedMu.RLock()
	defer s.syncedMu.RUnlock()
	return s.all
}

// Start persists the job and runs it independently of the HTTP request.
func (s *Service) Start(ctx context.Context, query domain.Query, send *SendOptions) (*domain.Job, <-chan struct{}, error) {
	return s.start(ctx, query, send, false)
}

// StartChecked starts a search and samples completeness for its selected result.
func (s *Service) StartChecked(ctx context.Context, query domain.Query, send *SendOptions) (*domain.Job, <-chan struct{}, error) {
	if err := s.ValidateCheckProviders(nil); err != nil {
		return nil, nil, err
	}
	return s.start(ctx, query, send, true)
}

func (s *Service) start(ctx context.Context, query domain.Query, send *SendOptions, check bool) (*domain.Job, <-chan struct{}, error) {
	if query.LimitGroups && len(query.Groups) == 0 {
		query.Groups = slices.Clone(s.options.DefaultGroups)
		if len(query.Groups) == 0 {
			return nil, nil, &domain.Problem{Code: "invalid_query", Message: "Select a newsgroup or add a default group in Settings."}
		}
	}
	plan, states := s.searchPlan(query)
	if len(states) == 0 {
		return nil, nil, &domain.Problem{Code: "engine_unavailable", Message: "Enable or select an available search engine."}
	}
	if len(plan) == 0 {
		if direct := states["directsearch"]; len(states) == 1 && direct.Error != "" {
			return nil, nil, &domain.Problem{Code: "invalid_query", Message: direct.Error}
		}
		if query.LimitGroups {
			return nil, nil, &domain.Problem{Code: "invalid_query", Message: "Select NZBIndex, BinSearch, or an available Direct search."}
		}
		return nil, nil, &domain.Problem{Code: "invalid_query", Message: "The selected engines cannot run this search."}
	}
	job := domain.Job{
		ID: ulid.Make().String(), Status: "running", Query: query, CreatedAt: time.Now().UTC(),
		Engines: states, Results: []domain.Result{},
	}
	if send != nil {
		job.Send = &domain.SendOutcome{Status: "pending"}
	}
	s.mu.Lock()
	if s.closed || len(s.active) >= s.options.Limit {
		s.mu.Unlock()
		return nil, nil, &domain.Problem{Code: "busy", Message: "The search service is busy. Try again shortly."}
	}
	work, cancel := context.WithCancel(context.Background())
	current := &run{ctx: work, cancel: cancel, done: make(chan struct{})}
	s.active[job.ID] = current
	s.background.Add(1)
	s.mu.Unlock()
	if err := s.database.CreateJob(ctx, &job); err != nil {
		s.remove(job.ID, current)
		return nil, nil, err
	}
	snapshot := job
	snapshot.Engines = maps.Clone(job.Engines)
	go func() {
		defer func() {
			s.remove(snapshot.ID, current)
			if snapshot.Error != nil && snapshot.Error.Code == "state_unavailable" {
				s.events.disconnect(snapshot.ID)
			}
		}()
		s.execute(current, &snapshot, plan, send)
		if check && snapshot.Status == "done" && snapshot.Hit != nil && current.ctx.Err() == nil {
			checkCtx, cancel := context.WithTimeout(current.ctx, 5*time.Second)
			_, done, err := s.startCheck(checkCtx, snapshot.Hit.ResultID, false, nil, true)
			cancel()
			if err != nil {
				s.options.Logger.Warn("Could not start requested completeness check", "jobId", snapshot.ID, "error", err)
				return
			}
			select {
			case <-done:
			case <-current.ctx.Done():
			}
		}
	}()
	return &job, current.done, nil
}

func (s *Service) searchPlan(query domain.Query) ([]Registration, map[string]domain.EngineState) {
	var plan []Registration
	states := make(map[string]domain.EngineState)
	for _, registration := range s.registrations() {
		name := registration.Engine.Name()
		if len(query.Engines) > 0 && !slices.Contains(query.Engines, name) {
			continue
		}
		if query.LimitGroups && name != "nzbindex" && name != "binsearch" && name != "directsearch" {
			states[name] = domain.EngineState{Status: "skipped", Error: "Group filtering is unavailable for this engine."}
			continue
		}
		if err := registration.Engine.Validate(query); err != nil {
			states[name] = domain.EngineState{Status: "skipped", Error: err.Error()}
			continue
		}
		plan = append(plan, registration)
		states[name] = domain.EngineState{Status: "queued"}
	}
	return plan, states
}

func (s *Service) execute(current *run, job *domain.Job, plan []Registration, send *SendOptions) {
	if job.Query.FirstHit || job.Query.MaxResults > 0 {
		current.engineStarts = make(map[string]time.Time, len(plan))
	}
	failures := 0
	limited := false
	for start := 0; start < len(plan) && current.ctx.Err() == nil; {
		end := start + 1
		for end < len(plan) && plan[end].Stage == plan[start].Stage {
			end++
		}
		outcome := s.executeStage(current, job, plan[start:end], send)
		if outcome.finished {
			return
		}
		failures += outcome.failures
		if outcome.limitReached {
			limited = outcome.discarded || outcome.workRemaining || end < len(plan)
			job.ResultsTruncated = limited
			break
		}
		start = end
	}
	if send != nil && !job.Query.FirstHit && s.trySend(current, job, job.Results, *send, nil) {
		return
	}
	if send != nil {
		job.Send = &domain.SendOutcome{Status: "skipped"}
	}
	var events []Event
	if limited {
		events = skipPending(job, "The result limit was reached.", current.engineStarts)
	}
	switch {
	case current.ctx.Err() != nil:
		job.Status = "cancelled"
		events = skipPending(job, "The search was cancelled.", nil)
	case send != nil && len(job.Results) > 0:
		job.Status = "failed"
		job.Error = &domain.Problem{Code: "nzb_unavailable", Message: "The matching results did not provide a usable NZB."}
	case failures == len(plan):
		job.Status = "failed"
		job.Error = &domain.Problem{Code: "engine_failed", Message: "The selected engines could not complete the search."}
	default:
		job.Status = "done"
	}
	s.finish(job, events...)
}

func skipPending(job *domain.Job, reason string, started map[string]time.Time) []Event {
	var events []Event
	stopped := time.Now()
	for _, name := range slices.Sorted(maps.Keys(job.Engines)) {
		if status := job.Engines[name].Status; status == "queued" || status == "searching" {
			state := domain.EngineState{Status: "skipped", Error: reason}
			if start, ok := started[name]; status == "searching" && ok {
				// Zero duration identifies engines that never entered the stage.
				state.DurationMs = max(1, stopped.Sub(start).Milliseconds())
			}
			job.Engines[name] = state
			events = append(events, engineTransition(name, state))
		}
	}
	return events
}

func (s *Service) trySend(current *run, job *domain.Job, candidates []domain.Result, options SendOptions, cancelStage context.CancelFunc) bool {
	// Candidate results are contiguous in their originating engine's search order.
	// Share one fetch budget for that engine so a large batch cannot stall fallback.
	for start := 0; start < len(candidates) && current.ctx.Err() == nil; {
		name := candidates[start].Engines[0]
		end := start + 1
		for end < len(candidates) && candidates[end].Engines[0] == name {
			end++
		}
		if registration, ok := s.registration(name); ok {
			fetchCtx, cancel := context.WithTimeout(current.ctx, registration.Timeout)
			attempted := s.tryEngineSend(current, fetchCtx, job, candidates[start:end], options, cancelStage)
			cancel()
			if attempted {
				return true
			}
		}
		start = end
	}
	return false
}

func (s *Service) tryEngineSend(current *run, fetchCtx context.Context, job *domain.Job, candidates []domain.Result, options SendOptions, cancelStage context.CancelFunc) bool {
	for i := range candidates {
		if fetchCtx.Err() != nil {
			return false
		}
		result := &candidates[i]
		normalized, err := s.loadNZB(fetchCtx, result, job.Query)
		if err != nil {
			continue
		}
		if !s.beginSend(current) {
			return false
		}
		if cancelStage != nil {
			cancelStage()
		}
		name := result.Engines[0]
		job.Hit = &domain.Hit{Engine: name, ResultID: result.ID}
		events := skipPending(job, name+" found a usable NZB.", current.engineStarts)
		job.Send = &domain.SendOutcome{Status: "sending"}
		if err := s.save(job, events...); err != nil {
			return true
		}
		record, err := s.upload(current.ctx, result.ID, job.Query, normalized, options)
		job.Status = "done"
		job.Send = &domain.SendOutcome{Status: "sent", Record: record}
		if err != nil {
			job.Send.Status = "failed"
			job.Send.Error = SendProblem(err)
			if job.Send.Error.Code == sab.CodeSendUnknown {
				job.Send.Status = "unknown"
			}
		}
		s.finish(job)
		return true
	}
	return false
}

func (s *Service) beginSend(current *run) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current.ctx.Err() != nil {
		return false
	}
	current.sending = true
	return true
}

func (s *Service) finish(job *domain.Job, events ...Event) {
	finished := time.Now().UTC()
	job.FinishedAt = &finished
	if job.Send != nil && job.Send.Status == "sent" && job.Send.Record != nil {
		events = append(events, Event{Name: "sent", Data: *job.Send.Record})
	}
	events = append(events, Event{Name: "done", Data: doneEvent{Status: job.Status}})
	_ = s.save(job, events...)
}

func (s *Service) save(job *domain.Job, events ...Event) error {
	s.changes.Lock()
	defer s.changes.Unlock()
	err := retryStateWrite(func(writeCtx context.Context) error {
		return s.database.SaveJob(writeCtx, job)
	})
	if err != nil {
		s.options.Logger.Error("Could not save search job", "jobId", job.ID, "error", err)
		s.recoverJob(job)
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for i, event := range events {
		if event.Name == "results" && event.Data == nil {
			results, ok := s.readResultListEvent(ctx, job.ID)
			if !ok {
				return nil
			}
			events[i] = results
		}
	}
	s.events.publish(job.ID, events...)
	return nil
}

func (s *Service) remove(id string, current *run) {
	s.mu.Lock()
	delete(s.active, id)
	close(current.done)
	s.mu.Unlock()
	current.cancel()
	s.background.Done()
}

// Cancel requests cancellation before the job has started uploading.
func (s *Service) Cancel(ctx context.Context, id string) error {
	if _, err := s.database.GetJob(ctx, id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if current := s.active[id]; current != nil {
		if current.sending {
			return &domain.Problem{Code: "send_in_progress", Message: "The SABnzbd upload has already started."}
		}
		current.cancel()
	}
	return nil
}

// Shutdown stops accepting jobs and allows active uploads to finish until ctx ends.
func (s *Service) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	for _, current := range s.active {
		if !current.sending {
			current.cancel()
		}
	}
	for _, check := range s.checks {
		check.cancel()
	}
	s.mu.Unlock()
	s.events.disconnectAll(true)
	done := make(chan struct{})
	go func() {
		s.background.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		s.mu.Lock()
		for _, current := range s.active {
			current.cancel()
		}
		s.mu.Unlock()
		return ctx.Err()
	}
}

// SendProblem converts a downloader error into a safe public error.
func SendProblem(err error) *domain.Problem {
	var problem *sab.Error
	if errors.As(err, &problem) {
		return &domain.Problem{Code: problem.Code, Message: problem.Message}
	}
	return &domain.Problem{Code: "internal_error", Message: "The send could not be completed."}
}
