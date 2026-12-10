package search

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/nzb"
	"github.com/oklog/ulid/v2"
)

const (
	checkTimeout     = 30 * time.Minute
	progressInterval = 250 * time.Millisecond
)

type checkRun struct {
	id      string
	full    bool
	targets []checkTarget
	cancel  context.CancelFunc
	done    chan struct{}
}

type checkTarget struct {
	name     string
	provider *nntp.Provider
}

type checkUpdate struct {
	position int
	row      domain.ProviderCheck
}

type checkEvent struct {
	CheckID  string `json:"checkId"`
	ResultID string `json:"resultId"`
	domain.ProviderCheck
}

func checkTargets(providers map[string]*nntp.Provider) map[string]checkTarget {
	targets := make(map[string]checkTarget, len(providers))
	for name, provider := range providers {
		targets[strings.ToLower(name)] = checkTarget{name: name, provider: provider}
	}
	return targets
}

// ValidateCheckProviders reports whether the requested providers can run a check.
func (s *Service) ValidateCheckProviders(names []string) error {
	_, err := s.resolveProviders(names)
	return err
}

func (s *Service) resolveProviders(names []string) ([]checkTarget, error) {
	if len(names) == 0 {
		names = s.options.Check.Providers
	}
	targets := make([]checkTarget, 0, len(names))
	seen := make(map[string]bool)
	enabled := false
	for _, name := range names {
		key := strings.ToLower(name)
		target, ok := s.providers[key]
		if !ok || seen[key] {
			return nil, &domain.Problem{Code: "invalid_providers", Message: "Choose configured NNTP providers without duplicates."}
		}
		seen[key] = true
		enabled = enabled || target.provider != nil
		targets = append(targets, target)
	}
	if !enabled {
		return nil, &domain.Problem{Code: "check_unavailable", Message: "Enable an NNTP provider to check completeness."}
	}
	return targets, nil
}

// StartCheck starts or reuses an asynchronous completeness check for a result.
func (s *Service) StartCheck(ctx context.Context, id string, full bool, providers []string) (string, <-chan struct{}, error) {
	return s.startCheck(ctx, id, full, providers, false)
}

func (s *Service) startCheck(ctx context.Context, id string, full bool, providers []string, fromSearch bool) (string, <-chan struct{}, error) {
	targets, err := s.resolveProviders(providers)
	if err != nil {
		return "", nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	result, query, err := s.resultAndQuery(ctx, id)
	if err != nil {
		return "", nil, err
	}

	if current := s.checks[id]; current != nil {
		if current.full == full && sameProviders(current.targets, targets) {
			return current.id, current.done, nil
		}
		return "", nil, &domain.Problem{Code: "check_in_progress", Message: "A check with different options is already running for this result."}
	}
	// A one-shot check already holds an active search slot until it finishes.
	if s.closed || (!fromSearch && len(s.checks) >= s.options.Limit) {
		return "", nil, &domain.Problem{Code: "busy", Message: "The completeness checker is busy. Try again shortly."}
	}
	report := domain.CheckReport{
		ID: ulid.Make().String(), ResultID: id, Full: full, Status: "running",
		Providers: make([]domain.ProviderCheck, len(targets)),
	}
	for i, target := range targets {
		report.Providers[i].Provider = target.name
	}
	if err := s.database.CreateCheck(ctx, &report); err != nil {
		return "", nil, err
	}
	work, cancel := context.WithTimeout(context.Background(), checkTimeout)
	current := &checkRun{id: report.ID, full: full, targets: targets, cancel: cancel, done: make(chan struct{})}
	s.checks[id] = current
	s.background.Add(1)
	go func() {
		defer func() {
			s.removeCheck(id, current)
			if report.Status == "storage_failed" {
				s.events.disconnect(result.JobID)
			}
		}()
		s.executeCheck(work, result, query, &report, targets)
	}()
	return current.id, current.done, nil
}

func sameProviders(a, b []checkTarget) bool {
	if len(a) != len(b) {
		return false
	}
	for _, target := range a {
		if !slices.Contains(b, target) {
			return false
		}
	}
	return true
}

// LatestCheck returns the current or last completed check for a result.
func (s *Service) LatestCheck(ctx context.Context, id string) (*domain.CheckReport, error) {
	report, err := s.database.LatestCheck(ctx, id)
	if err != nil || report.Status != "running" {
		return report, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if current := s.checks[id]; current != nil && current.id == report.ID {
		return report, nil
	}
	report, err = s.database.LatestCheck(ctx, id)
	active := s.checks[id]
	if err == nil && report.Status == "running" && (active == nil || active.id != report.ID) {
		failSavedCheck(report)
	}
	return report, err
}

func failSavedCheck(report *domain.CheckReport) {
	report.Status = "failed"
	for i := range report.Providers {
		if !report.Providers[i].Done {
			report.Providers[i].Done = true
			report.Providers[i].Error = stateFailureMessage
		}
	}
}

func (s *Service) removeCheck(id string, current *checkRun) {
	current.cancel()
	s.mu.Lock()
	delete(s.checks, id)
	close(current.done)
	s.mu.Unlock()
	s.background.Done()
}

func (s *Service) executeCheck(ctx context.Context, result *domain.Result, query domain.Query, report *domain.CheckReport, targets []checkTarget) {
	normalized, err := s.loadNZB(ctx, result, query)
	if err != nil {
		s.failCheck(result.JobID, report, err.Error())
		return
	}
	ids, err := nzb.CheckArticles(normalized.Bytes, report.Full, s.options.Check.SamplePct, s.options.Check.SampleMin)
	if err != nil {
		s.failCheck(result.JobID, report, "No articles were available for this check.")
		return
	}

	updates := make(chan checkUpdate, len(targets))
	for i, target := range targets {
		go func() {
			reportProgress := func(row domain.ProviderCheck) {
				updates <- checkUpdate{position: i, row: row}
			}
			reportProgress(checkProvider(ctx, target, ids, reportProgress))
		}()
	}

	remaining, successful := len(targets), 0
	for remaining > 0 {
		update := <-updates
		report.Providers[update.position] = update.row
		if update.row.Done {
			remaining--
			if update.row.Percent != nil {
				successful++
			}
		}
		if remaining == 0 {
			report.Status = "failed"
			if successful > 0 {
				report.Status = "done"
			}
		}
		s.saveCheck(result.JobID, report, update.row)
	}
}

func (s *Service) failCheck(jobID string, report *domain.CheckReport, message string) {
	report.Status = "failed"
	for i := range report.Providers {
		report.Providers[i].Done = true
		report.Providers[i].Error = message
	}
	s.saveCheck(jobID, report, report.Providers...)
}

func (s *Service) saveCheck(jobID string, report *domain.CheckReport, updates ...domain.ProviderCheck) {
	if err := retryStateWrite(func(ctx context.Context) error { return s.database.SaveCheck(ctx, report) }); err != nil {
		s.options.Logger.Error("Could not save completeness check", "checkId", report.ID, "error", err)
		if report.Status == "running" {
			return
		}
		err := retryStateWrite(func(ctx context.Context) error {
			saved, err := s.database.LatestCheck(ctx, report.ResultID)
			if err != nil || saved.ID != report.ID || saved.Status != "running" {
				return err
			}
			failSavedCheck(saved)
			return s.database.SaveCheck(ctx, saved)
		})
		if err != nil {
			s.options.Logger.Error("Could not close completeness check after a storage failure", "checkId", report.ID, "error", err)
		}
		// Reconnect after removing the active marker in removeCheck.
		report.Status = "storage_failed"
		return
	}
	for _, row := range updates {
		s.events.publish(jobID, Event{Name: "check", Data: checkEvent{CheckID: report.ID, ResultID: report.ResultID, ProviderCheck: row}})
	}
}

func checkProvider(ctx context.Context, target checkTarget, ids []string, progress func(domain.ProviderCheck)) domain.ProviderCheck {
	row := domain.ProviderCheck{Provider: target.name, Total: len(ids)}
	progress(row)
	if target.provider == nil {
		row.Done = true
		row.Error = "This NNTP provider is disabled."
		return row
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type response struct {
		present bool
		err     error
	}
	outcomes := make(chan response)
	var workers sync.WaitGroup
	var next atomic.Int64
	for range min(len(ids), target.provider.ConnectionLimit()) {
		workers.Go(func() {
			index := next.Add(1) - 1
			if index >= int64(len(ids)) {
				return
			}
			session, err := target.provider.Open(ctx)
			if err != nil {
				outcomes <- response{err: err}
				return
			}
			defer session.Close()
			for index < int64(len(ids)) && ctx.Err() == nil {
				present, err := session.Stat(ids[index])
				outcomes <- response{present: present, err: err}
				if err != nil {
					return
				}
				index = next.Add(1) - 1
			}
		})
	}
	go func() {
		workers.Wait()
		close(outcomes)
	}()

	lastUpdate := time.Now()
	for outcome := range outcomes {
		if outcome.err != nil {
			cancel()
			continue
		}
		row.Checked++
		if outcome.present {
			row.Present++
		}
		if time.Since(lastUpdate) >= progressInterval && row.Checked < row.Total {
			progress(row)
			lastUpdate = time.Now()
		}
	}
	row.Done = true
	if row.Checked != row.Total {
		row.Error = "The NNTP provider could not complete the check."
		return row
	}
	percent := 100 * float64(row.Present) / float64(row.Total)
	row.Percent = &percent
	return row
}
