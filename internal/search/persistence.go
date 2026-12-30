package search

import (
	"context"
	"errors"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/download"
	"github.com/jeeftor/nzb-scout/internal/store"
)

const stateFailureMessage = "The last state update could not be saved."

// Retry only local, idempotent writes. In particular, this never calls the download client.
func retryStateWrite(write func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		err = write(ctx)
		if err == nil || errors.Is(err, store.ErrJobState) || errors.Is(err, store.ErrNotFound) {
			return err
		}
		if attempt == 2 {
			break
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 50 * time.Millisecond)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return err
		}
	}
	return err
}

// Job reads a job and resolves a worker that stopped during a storage outage.
func (s *Service) Job(ctx context.Context, id string) (*domain.Job, error) {
	job, err := s.database.GetJob(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.resolveJob(ctx, job)
}

func (s *Service) resolveJob(ctx context.Context, job *domain.Job) (*domain.Job, error) {
	if job.Status != "running" {
		return job, nil
	}
	s.mu.Lock()
	active := s.active[job.ID] != nil
	s.mu.Unlock()
	if active {
		return job, nil
	}
	// The worker might have finished after the original snapshot was read.
	job, err := s.database.GetJob(ctx, job.ID)
	if err != nil {
		return nil, err
	}
	if job.Status == "running" {
		s.failJob(job, job.Send != nil && job.Send.Status == "sending")
	}
	return job, nil
}

func (s *Service) failJob(job *domain.Job, uploadAttempted bool) {
	finished := time.Now().UTC()
	job.Status = "failed"
	job.FinishedAt = &finished
	job.Error = &domain.Problem{Code: "state_unavailable", Message: stateFailureMessage}
	skipPending(job, stateFailureMessage, nil)
	if job.Send != nil {
		job.Send = &domain.SendOutcome{Status: "skipped"}
	}
	if uploadAttempted {
		job.Send = &domain.SendOutcome{Status: "unknown", Error: &domain.Problem{
			Code: download.CodeSendUnknown, Message: s.unsavedSendMessage(),
		}}
	}
}

func (s *Service) recoverJob(job *domain.Job) {
	// A failed pre-upload save prevents the upload. A failed post-upload save
	// may leave the download client with a job that we cannot confirm from the local store.
	uploadAttempted := job.Status == "done" && job.Send != nil
	s.failJob(job, uploadAttempted)
	err := retryStateWrite(func(ctx context.Context) error {
		saved, err := s.database.GetJob(ctx, job.ID)
		if err != nil || saved.Status != "running" {
			return err
		}
		s.failJob(saved, uploadAttempted)
		return s.database.FailJob(ctx, saved)
	})
	if err != nil {
		s.options.Logger.Error("Could not close search after a storage failure", "jobId", job.ID, "error", err)
	}
}

func (s *Service) unsavedSendMessage() string {
	return "The upload record could not be saved. Check the " + s.downloader.Kind().Label() + " queue before sending again."
}
