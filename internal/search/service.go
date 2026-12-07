// Package search runs header searches and SABnzbd handoffs.
package search

import (
	"context"
	"errors"
	"log/slog"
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

// Options configures the search engine, job limit, and send defaults.
type Options struct {
	DataDir, Category string
	Priority, Limit   int
	Timeout           time.Duration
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
	engine     Engine
	sab        *sab.Client
	cache      nzb.Cache
	options    Options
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

// New constructs a search service. A nil engine disables search.
func New(database *store.Store, engine Engine, downloader *sab.Client, options Options) *Service {
	return &Service{
		database: database, engine: engine, sab: downloader,
		cache: nzb.OpenCache(options.DataDir), options: options, active: make(map[string]*run),
	}
}

// Start persists the job and runs it independently of the HTTP request.
func (s *Service) Start(ctx context.Context, query domain.Query, send *SendOptions) (*domain.Job, <-chan struct{}, error) {
	if s.engine == nil || (len(query.Engines) > 0 && !contains(query.Engines, s.engine.Name())) {
		return nil, nil, &domain.Problem{Code: "engine_unavailable", Message: "Enable NZBIndex or select an available engine."}
	}
	if err := s.engine.Validate(query); err != nil {
		return nil, nil, &domain.Problem{Code: "invalid_query", Message: "NZBIndex cannot search for this header."}
	}
	job := domain.Job{
		ID: ulid.Make().String(), Status: "running", Query: query, CreatedAt: time.Now().UTC(),
		Engines: map[string]domain.EngineState{s.engine.Name(): {Status: "queued"}}, Results: []domain.Result{},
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
	go func(snapshot domain.Job) {
		defer s.remove(snapshot.ID, current)
		s.execute(current, &snapshot, send)
	}(job)
	return &job, current.done, nil
}

func contains(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func (s *Service) execute(current *run, job *domain.Job, send *SendOptions) {
	name := s.engine.Name()
	job.Engines = map[string]domain.EngineState{name: {Status: "searching"}}
	if err := s.save(job); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(current.ctx, s.options.Timeout)
	defer cancel()
	started := time.Now()
	results, err := s.engine.Search(ctx, job.Query, nil)
	state := domain.EngineState{DurationMs: time.Since(started).Milliseconds()}
	switch {
	case current.ctx.Err() != nil:
		state.Status = "skipped"
		job.Status = "cancelled"
	case err != nil:
		state.Status = "error"
		state.Error = "NZBIndex could not complete the search."
		job.Status = "failed"
		job.Error = &domain.Problem{Code: "engine_failed", Message: state.Error}
	case len(results) == 0:
		state.Status = "none"
		job.Status = "done"
	default:
		state.Status = "found"
		state.Count = len(results)
		for index := range results {
			results[index].ID = ulid.Make().String()
			results[index].JobID = job.ID
			results[index].Engines = []string{name}
		}
		job.Results = results
		if send == nil {
			job.Hit = &domain.Hit{Engine: name, ResultID: results[0].ID}
			job.Status = "done"
		}
	}
	job.Engines[name] = state
	if job.Status != "running" {
		if job.Send != nil {
			job.Send = &domain.SendOutcome{Status: "skipped"}
		}
		s.finish(job)
		return
	}
	if err := s.save(job); err != nil {
		return
	}
	s.executeSend(current, ctx, job, *send)
}

func (s *Service) executeSend(current *run, ctx context.Context, job *domain.Job, options SendOptions) {
	for i := range job.Results {
		result := &job.Results[i]
		normalized, err := s.loadNZB(ctx, result, job.Query)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			continue
		}
		if !s.beginSend(current) {
			break
		}
		job.Hit = &domain.Hit{Engine: s.engine.Name(), ResultID: result.ID}
		job.Send = &domain.SendOutcome{Status: "sending"}
		if err := s.save(job); err != nil {
			return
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
		return
	}
	job.Send = &domain.SendOutcome{Status: "skipped"}
	if current.ctx.Err() != nil {
		job.Status = "cancelled"
	} else {
		job.Status = "failed"
		job.Error = &domain.Problem{Code: "nzb_unavailable", Message: "The matching results did not provide a usable NZB."}
	}
	s.finish(job)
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

func (s *Service) finish(job *domain.Job) {
	finished := time.Now().UTC()
	job.FinishedAt = &finished
	_ = s.save(job)
}

func (s *Service) save(job *domain.Job) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := s.database.SaveJob(ctx, job)
	if err != nil {
		s.options.Logger.Error("Could not save search job", "jobId", job.ID, "error", err)
	}
	return err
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
