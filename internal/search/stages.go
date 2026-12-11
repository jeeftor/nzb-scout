package search

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/oklog/ulid/v2"
)

type stageUpdate struct {
	engine   string
	state    domain.EngineState
	results  []domain.Result
	progress progressEvent
	failure  *domain.EngineFailure
}

func (s *Service) executeStage(current *run, job *domain.Job, plan []Registration, send *SendOptions) (failures int, stop bool) {
	ctx, cancel := context.WithCancel(current.ctx)
	var workers sync.WaitGroup
	defer func() {
		cancel()
		workers.Wait()
	}()
	updates := make(chan stageUpdate, 32)
	query := job.Query

	for next, active := 0, 0; next < len(plan) || active > 0; {
		if ctx.Err() != nil {
			return failures, false
		}
		end := min(len(plan), next+s.options.Limit-active)
		if next < end {
			var events []Event
			for _, registration := range plan[next:end] {
				name := registration.Engine.Name()
				state := domain.EngineState{Status: "searching"}
				job.Engines[name] = state
				events = append(events, engineTransition(name, state))
			}
			if err := s.save(job, events...); err != nil {
				return failures, true
			}
			for _, registration := range plan[next:end] {
				if current.engineStarts != nil {
					current.engineStarts[registration.Engine.Name()] = time.Now()
				}
				workers.Go(func() { searchStageEngine(ctx, registration, query, updates) })
			}
			active += end - next
			next = end
		}

		var update stageUpdate
		select {
		case <-ctx.Done():
			return failures, false
		case update = <-updates:
		}
		if ctx.Err() != nil {
			return failures, false
		}
		if update.state.Status == "" {
			s.events.publish(job.ID, Event{Name: "progress", Data: update.progress})
			continue
		}
		active--
		if update.state.Status == "error" {
			failures++
		}
		if s.recordStageResult(current, job, send, update, cancel) {
			return failures, true
		}
	}
	return failures, false
}

func (s *Service) recordStageResult(current *run, job *domain.Job, send *SendOptions, update stageUpdate, cancelStage context.CancelFunc) bool {
	name, state, results := update.engine, update.state, update.results
	job.Engines[name] = state
	s.recordEngineCall(name, state.DurationMs, state.Error)
	s.logEngineOutcome(name, "search", job.ID, "", state.DurationMs, len(results), update.failure)
	for i := range results {
		results[i].ID = ulid.Make().String()
		results[i].JobID = job.ID
		results[i].Engines = []string{name}
	}
	firstNew := len(job.Results)
	job.Results = append(job.Results, results...)
	events := []Event{engineTransition(name, state)}
	if slices.ContainsFunc(results, func(result domain.Result) bool { return result.SHA256 != "" && result.MsgsetHash != "" }) {
		// Saving a result with hashes can immediately merge it into a prior result.
		events = append(events, Event{Name: "results"})
	} else {
		for _, result := range results {
			events = append(events, Event{Name: "result", Data: result})
		}
	}
	if send == nil && len(results) > 0 && job.Hit == nil {
		job.Hit = &domain.Hit{Engine: name, ResultID: results[0].ID}
		if job.Query.FirstHit {
			cancelStage()
			job.Status = "done"
			events = append(events, skipPending(job, name+" found a result.", current.engineStarts)...)
			s.finish(job, events...)
			return true
		}
	}
	if err := s.save(job, events...); err != nil {
		return true
	}
	return send != nil && job.Query.FirstHit && s.trySend(current, job, job.Results[firstNew:], *send, cancelStage)
}

func searchStageEngine(parent context.Context, registration Registration, query domain.Query, updates chan<- stageUpdate) {
	if parent.Err() != nil {
		return
	}
	name := registration.Engine.Name()
	ctx := parent
	if name != "directsearch" || query.Date != "" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(parent, registration.Timeout)
		defer cancel()
	}
	started := time.Now()
	publishProgress := func(progress progressEvent) {
		if ctx.Err() != nil {
			return
		}
		update := stageUpdate{progress: progress}
		// The final marker identifies a result and should reach the UI even
		// when other progress updates temporarily fill the channel.
		if progress.Archive != nil && progress.Archive.Match != nil {
			select {
			case updates <- update:
			case <-ctx.Done():
			}
			return
		}
		// Progress is cumulative. Keep searches running while a candidate NZB is fetched.
		select {
		case updates <- update:
		default:
		}
	}
	var results []domain.Result
	var err error
	archive, supportsArchive := registration.Engine.(interface {
		SearchArchive(context.Context, domain.Query, func(domain.ArchiveScanProgress)) ([]domain.Result, error)
	})
	if supportsArchive && query.Date == "" {
		results, err = archive.SearchArchive(ctx, query, func(state domain.ArchiveScanProgress) {
			publishProgress(progressEvent{Engine: name, Scanned: state.Scanned, Total: state.Total, Archive: &state})
		})
	} else {
		results, err = registration.Engine.Search(ctx, query, func(scanned, total int64) {
			publishProgress(progressEvent{Engine: name, Scanned: scanned, Total: total})
		})
	}
	if err == nil && query.LimitGroups {
		results = slices.DeleteFunc(results, func(result domain.Result) bool {
			return !slices.ContainsFunc(result.Groups, func(group string) bool { return slices.Contains(query.Groups, group) })
		})
	}
	state := domain.EngineState{DurationMs: time.Since(started).Milliseconds()}
	var failure *domain.EngineFailure
	switch {
	case parent.Err() != nil:
		return
	case err != nil || ctx.Err() != nil:
		state.Status = "error"
		failure = describeEngineFailure(ctx.Err(), err, "search_failed")
		state.Error = failure.Error()
		results = nil
	case len(results) == 0:
		state.Status = "none"
	default:
		state.Status = "found"
		state.Count = len(results)
	}
	select {
	case updates <- stageUpdate{engine: name, state: state, results: results, failure: failure}:
	case <-parent.Done():
	}
}
