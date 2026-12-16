package search

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nzb"
	"github.com/jeeftor/nzb-scout/internal/sab"
	"github.com/oklog/ulid/v2"
)

// NZB returns a normalized result and its suggested download filename.
func (s *Service) NZB(ctx context.Context, id string, includePassword bool) ([]byte, string, error) {
	release := s.HoldHistory()
	defer release()
	result, query, err := s.resultAndQuery(ctx, id)
	if err != nil {
		return nil, "", err
	}
	normalized, err := s.loadNZB(ctx, result, query)
	if err != nil {
		return nil, "", &domain.Problem{Code: "nzb_unavailable", Message: err.Error()}
	}
	filename, err := nzb.Filename(query.Title, normalized.Password, includePassword)
	if err != nil {
		return nil, "", &domain.Problem{Code: "archive_password_unavailable", Message: err.Error()}
	}
	return normalized.Bytes, filename, nil
}

// Send submits a result explicitly and saves its confirmed SABnzbd record.
func (s *Service) Send(ctx context.Context, id string, options SendOptions) (*domain.SendRecord, error) {
	release := s.HoldHistory()
	defer release()
	result, query, err := s.resultAndQuery(ctx, id)
	if err != nil {
		return nil, err
	}
	normalized, err := s.loadNZB(ctx, result, query)
	if err != nil {
		return nil, &domain.Problem{Code: "nzb_unavailable", Message: err.Error()}
	}
	record, err := s.upload(ctx, result.ID, query, normalized, options)
	if err != nil {
		return nil, SendProblem(err)
	}
	saveCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.changes.Lock()
	err = s.database.RecordSend(saveCtx, record)
	if err == nil {
		s.events.publish(result.JobID, Event{Name: "sent", Data: *record})
	}
	s.changes.Unlock()
	if err != nil {
		s.options.Logger.Error("Could not save SABnzbd send", "resultId", result.ID, "error", err)
		return nil, &domain.Problem{Code: sab.CodeSendUnknown, Message: "The upload record could not be saved. Check the SABnzbd queue before sending again."}
	}
	return record, nil
}

func (s *Service) resultAndQuery(ctx context.Context, id string) (*domain.Result, domain.Query, error) {
	result, err := s.database.GetResult(ctx, id)
	if err != nil {
		return nil, domain.Query{}, err
	}
	job, err := s.database.GetJob(ctx, result.JobID)
	if err != nil {
		return nil, domain.Query{}, err
	}
	return result, job.Query, nil
}

func (s *Service) loadNZB(ctx context.Context, result *domain.Result, query domain.Query) (nzb.Normalized, error) {
	started := time.Now()
	var groups []string
	if query.LimitGroups {
		groups = query.Groups
		if len(groups) == 0 {
			return nzb.Normalized{}, &domain.EngineFailure{Code: "nzb_wrong_group"}
		}
	}
	if result.SHA256 != "" {
		data, err := s.cache.Read(result.SHA256)
		if err == nil {
			password, err := nzb.Password(data, groups...)
			if err != nil {
				return nzb.Normalized{}, s.logNZBOutcome(result, "read_nzb_cache", started, invalidNZB(err))
			}
			s.logNZBOutcome(result, "read_nzb_cache", started, nil)
			return nzb.Normalized{Bytes: data, SHA256: result.SHA256, MsgsetHash: result.MsgsetHash, Password: password}, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nzb.Normalized{}, s.logNZBOutcome(result, "read_nzb_cache", started, &domain.EngineFailure{Code: "nzb_storage"})
		}
	}
	data, err := s.fetchResult(ctx, *result)
	if err != nil {
		return nzb.Normalized{}, s.logNZBOutcome(result, "fetch_nzb", started, describeEngineFailure(ctx.Err(), err, "nzb_fetch_failed"))
	}
	s.logNZBOutcome(result, "fetch_nzb", started, nil)
	started = time.Now()
	normalized, err := nzb.Normalize(data, query.Title, query.Password, groups...)
	if err != nil {
		return nzb.Normalized{}, s.logNZBOutcome(result, "parse_nzb", started, invalidNZB(err))
	}
	s.logNZBOutcome(result, "parse_nzb", started, nil)
	started = time.Now()
	if err := s.cache.Put(normalized.SHA256, normalized.Bytes); err != nil {
		return nzb.Normalized{}, s.logNZBOutcome(result, "write_nzb_cache", started, &domain.EngineFailure{Code: "nzb_storage"})
	}
	if err := s.indexCachedResult(ctx, *result, normalized); err != nil {
		return nzb.Normalized{}, s.logNZBOutcome(result, "write_nzb_cache", started, describeEngineFailure(ctx.Err(), err, "nzb_storage"))
	}
	s.logNZBOutcome(result, "write_nzb_cache", started, nil)
	result.SHA256, result.MsgsetHash, result.NZBReady = normalized.SHA256, normalized.MsgsetHash, true
	return normalized, nil
}

func invalidNZB(err error) *domain.EngineFailure {
	if errors.Is(err, nzb.ErrGroupMismatch) {
		return &domain.EngineFailure{Code: "nzb_wrong_group"}
	}
	return &domain.EngineFailure{Code: "nzb_invalid"}
}

func (s *Service) indexCachedResult(ctx context.Context, result domain.Result, normalized nzb.Normalized) error {
	s.changes.Lock()
	defer s.changes.Unlock()
	if err := s.database.SaveResultCache(ctx, result.ID, normalized.SHA256, normalized.MsgsetHash); err != nil {
		return err
	}
	if !s.events.hasSubscribers(result.JobID) {
		return nil
	}
	refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if event, ok := s.readResultListEvent(refreshCtx, result.JobID); ok {
		s.events.publish(result.JobID, event)
	}
	return nil
}

func (s *Service) readResultListEvent(ctx context.Context, jobID string) (Event, bool) {
	job, err := s.database.GetJob(ctx, jobID)
	if err != nil {
		// Reconnection will recover the current result list after a failed read.
		s.options.Logger.Warn("Could not load updated search results", "jobId", jobID, "error", err)
		s.events.disconnect(jobID)
		return Event{}, false
	}
	return Event{Name: "results", Data: resultsEvent{Results: job.Results}}, true
}

func (s *Service) fetchResult(ctx context.Context, result domain.Result) ([]byte, error) {
	if len(result.Engines) > 0 {
		if registration, ok := s.registration(result.Engines[0]); ok {
			fetchCtx, cancel := context.WithTimeout(ctx, registration.Timeout)
			defer cancel()
			data, err := registration.Engine.FetchNZB(fetchCtx, result)
			if err != nil || fetchCtx.Err() != nil {
				return nil, describeEngineFailure(fetchCtx.Err(), err, "nzb_fetch_failed")
			}
			return data, nil
		}
	}
	return nil, &domain.EngineFailure{Code: "engine_unavailable"}
}

func (s *Service) registration(name string) (Registration, bool) {
	for _, registration := range s.engines {
		if registration.Engine.Name() == name {
			return registration, true
		}
	}
	return Registration{}, false
}

func (s *Service) upload(ctx context.Context, id string, query domain.Query, normalized nzb.Normalized, options SendOptions) (*domain.SendRecord, error) {
	name := nzb.SafeTitle(firstValue(options.Name, query.Title, query.Header))
	password := firstValue(options.Password, query.Password, normalized.Password)
	category, priority := s.options.Category, s.options.Priority
	if options.Category != nil {
		category = *options.Category
	}
	if options.Priority != nil {
		priority = *options.Priority
	}
	if options.Paused {
		priority = -2
	}
	nzoID, err := s.sab.Send(ctx, normalized.Bytes, sab.SendOptions{
		Name: name, Password: password, Category: category, Priority: priority,
	})
	if err != nil {
		return nil, err
	}
	status := "queued"
	if priority == -2 {
		status = "paused"
	}
	record := &domain.SendRecord{
		ID: ulid.Make().String(), ResultID: id, NzoID: nzoID, Category: category, Name: name, User: options.User,
		Password: password, Priority: priority, Paused: priority == -2, SentAt: time.Now().UTC(), Status: status,
	}
	s.options.Logger.Info("NZB sent to SABnzbd", "resultId", id, "user", record.User, "name", name, "category", category)
	return record, nil
}

func firstValue(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// Categories returns the categories available for SABnzbd sends.
func (s *Service) Categories(ctx context.Context) ([]string, error) {
	return s.sab.Categories(ctx)
}

// Status returns the download state of a SABnzbd queue or history record.
func (s *Service) Status(ctx context.Context, id string) (sab.Status, error) {
	return s.sab.Status(ctx, id)
}
