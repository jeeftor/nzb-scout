package search

import (
	"context"
	"sync"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

// Event carries the name and JSON payload of a job event.
type Event struct {
	Name string
	Data any
}

const subscriberBuffer = 64

type eventHub struct {
	mu     sync.Mutex
	jobs   map[string]map[chan Event]struct{}
	closed bool
}

// Subscribe registers a listener for subsequent events.
// The returned function unsubscribes the listener and may be called repeatedly.
func (s *Service) Subscribe(jobID string) (<-chan Event, func()) {
	return s.events.subscribe(jobID)
}

// SnapshotAndSubscribe captures the durable job state before subscribing to newer events.
func (s *Service) SnapshotAndSubscribe(ctx context.Context, jobID string) (*domain.Job, <-chan Event, func(), error) {
	s.changes.Lock()
	defer s.changes.Unlock()
	job, err := s.database.GetJob(ctx, jobID)
	if err != nil {
		return nil, nil, nil, err
	}
	events, unsubscribe := s.Subscribe(jobID)
	return job, events, unsubscribe, nil
}

func (h *eventHub) subscribe(jobID string) (<-chan Event, func()) {
	stream := make(chan Event, subscriberBuffer)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		close(stream)
		return stream, func() {}
	}
	if h.jobs[jobID] == nil {
		h.jobs[jobID] = make(map[chan Event]struct{})
	}
	h.jobs[jobID][stream] = struct{}{}
	return stream, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.jobs[jobID][stream]; ok {
			delete(h.jobs[jobID], stream)
			close(stream)
			if len(h.jobs[jobID]) == 0 {
				delete(h.jobs, jobID)
			}
		}
	}
}

func (h *eventHub) publish(jobID string, events ...Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	listeners := h.jobs[jobID]
	for _, event := range events {
		for stream := range listeners {
			select {
			case stream <- event:
			default:
				// A lagging reader can reconnect and get the current job snapshot.
				delete(listeners, stream)
				close(stream)
			}
		}
	}
	if len(listeners) == 0 {
		delete(h.jobs, jobID)
	}
}

func (h *eventHub) hasSubscribers(jobID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.jobs[jobID]) > 0
}

func (h *eventHub) disconnect(jobID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for stream := range h.jobs[jobID] {
		close(stream)
	}
	delete(h.jobs, jobID)
}

func (h *eventHub) disconnectAll(permanent bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = h.closed || permanent
	for _, listeners := range h.jobs {
		for stream := range listeners {
			close(stream)
		}
	}
	clear(h.jobs)
}

type engineEvent struct {
	Engine string `json:"engine"`
	domain.EngineState
}

type progressEvent struct {
	Engine  string `json:"engine"`
	Scanned int64  `json:"scanned"`
	Total   int64  `json:"total"`
}

type resultsEvent struct {
	Results []domain.Result `json:"results"`
}

type doneEvent struct {
	Status string `json:"status"`
}

func engineTransition(name string, state domain.EngineState) Event {
	return Event{Name: "engine", Data: engineEvent{Engine: name, EngineState: state}}
}
