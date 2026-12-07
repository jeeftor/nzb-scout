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

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nzb"
	"github.com/jeeftor/nzb-scout/internal/sab"
	"github.com/jeeftor/nzb-scout/internal/store"
	"github.com/oklog/ulid/v2"
)

// Engine supplies candidates and their NZBs.
type Engine interface {
	Name() string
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
	engines    []Registration
	sab        *sab.Client
	cache      nzb.Cache
	options    Options
	changes    sync.Mutex // orders durable writes and their events
	events     eventHub
	health     engineHealthBook
	mu         sync.Mutex
	active     map[string]*run
	closed     bool
	background sync.WaitGroup
}

type run struct {
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	sending bool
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
		database: database, engines: engines, sab: downloader,
		cache: nzb.OpenCache(options.DataDir), options: options, active: make(map[string]*run),
		events: eventHub{jobs: make(map[string]map[chan Event]struct{})},
		health: engineHealthBook{samples: make(map[string]*engineSamples)},
	}
}

// Start persists the job and runs it independently of the HTTP request.
func (s *Service) Start(ctx context.Context, query domain.Query, send *SendOptions) (*domain.Job, <-chan struct{}, error) {
	plan, states := s.searchPlan(query)
	if len(states) == 0 {
		return nil, nil, &domain.Problem{Code: "engine_unavailable", Message: "Enable or select an available search engine."}
	}
	if len(plan) == 0 {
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
		defer s.remove(snapshot.ID, current)
		s.execute(current, &snapshot, plan, send)
	}()
	return &job, current.done, nil
}

func (s *Service) searchPlan(query domain.Query) ([]Registration, map[string]domain.EngineState) {
	var plan []Registration
	states := make(map[string]domain.EngineState)
	for _, registration := range s.engines {
		name := registration.Engine.Name()
		if len(query.Engines) > 0 && !slices.Contains(query.Engines, name) {
			continue
		}
		if err := registration.Engine.Validate(query); err != nil {
			states[name] = domain.EngineState{Status: "skipped", Error: "This engine cannot run the supplied search."}
			continue
		}
		plan = append(plan, registration)
		states[name] = domain.EngineState{Status: "queued"}
	}
	return plan, states
}

func (s *Service) execute(current *run, job *domain.Job, plan []Registration, send *SendOptions) {
	failures := 0
	for _, registration := range plan {
		if current.ctx.Err() != nil {
			break
		}
		name := registration.Engine.Name()
		searching := domain.EngineState{Status: "searching"}
		job.Engines[name] = searching
		if err := s.save(job, engineTransition(name, searching)); err != nil {
			return
		}
		results, state := findCandidates(current.ctx, registration, job, func(scanned, total int64) {
			s.events.publish(job.ID, Event{Name: "progress", Data: progressEvent{Engine: name, Scanned: scanned, Total: total}})
		})
		job.Engines[name] = state
		if state.Status != "skipped" {
			s.recordEngineCall(name, state.DurationMs, state.Error)
		}
		if state.Status == "error" {
			failures++
		}
		firstNew := len(job.Results)
		job.Results = append(job.Results, results...)
		events := []Event{engineTransition(name, state)}
		for _, result := range results {
			events = append(events, Event{Name: "result", Data: result})
		}
		if send == nil && len(results) > 0 && job.Hit == nil {
			job.Hit = &domain.Hit{Engine: name, ResultID: results[0].ID}
			if job.Query.FirstHit {
				job.Status = "done"
				events = append(events, skipQueued(job, name+" found a result.")...)
				s.finish(job, events...)
				return
			}
		}
		if err := s.save(job, events...); err != nil {
			return
		}
		if send != nil && job.Query.FirstHit && s.trySend(current, job, job.Results[firstNew:], *send) {
			return
		}
	}
	if send != nil && !job.Query.FirstHit && s.trySend(current, job, job.Results, *send) {
		return
	}
	if send != nil {
		job.Send = &domain.SendOutcome{Status: "skipped"}
	}
	var events []Event
	switch {
	case current.ctx.Err() != nil:
		job.Status = "cancelled"
		events = skipQueued(job, "The search was cancelled.")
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

func findCandidates(parent context.Context, registration Registration, job *domain.Job, progress func(int64, int64)) ([]domain.Result, domain.EngineState) {
	ctx, cancel := context.WithTimeout(parent, registration.Timeout)
	defer cancel()
	started := time.Now()
	results, err := registration.Engine.Search(ctx, job.Query, func(scanned, total int64) {
		if ctx.Err() == nil {
			progress(scanned, total)
		}
	})
	state := domain.EngineState{DurationMs: time.Since(started).Milliseconds()}
	name := registration.Engine.Name()
	switch {
	case parent.Err() != nil:
		state.Status = "skipped"
		state.Error = "The search was cancelled."
	case err != nil || ctx.Err() != nil:
		state.Status = "error"
		state.Error = name + " could not complete the search."
	case len(results) == 0:
		state.Status = "none"
	default:
		state.Status = "found"
		state.Count = len(results)
		for i := range results {
			results[i].ID = ulid.Make().String()
			results[i].JobID = job.ID
			results[i].Engines = []string{name}
		}
		return results, state
	}
	return nil, state
}

func skipQueued(job *domain.Job, reason string) []Event {
	var events []Event
	for _, name := range slices.Sorted(maps.Keys(job.Engines)) {
		if job.Engines[name].Status == "queued" {
			state := domain.EngineState{Status: "skipped", Error: reason}
			job.Engines[name] = state
			events = append(events, engineTransition(name, state))
		}
	}
	return events
}

func (s *Service) trySend(current *run, job *domain.Job, candidates []domain.Result, options SendOptions) bool {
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
			attempted := s.tryEngineSend(current, fetchCtx, job, candidates[start:end], options)
			cancel()
			if attempted {
				return true
			}
		}
		start = end
	}
	return false
}

func (s *Service) tryEngineSend(current *run, fetchCtx context.Context, job *domain.Job, candidates []domain.Result, options SendOptions) bool {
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
		name := result.Engines[0]
		job.Hit = &domain.Hit{Engine: name, ResultID: result.ID}
		events := skipQueued(job, name+" found a usable NZB.")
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := s.database.SaveJob(ctx, job)
	if err != nil {
		s.options.Logger.Error("Could not save search job", "jobId", job.ID, "error", err)
		return err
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
	s.mu.Unlock()
	s.events.close()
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
