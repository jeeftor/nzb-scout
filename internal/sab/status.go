package sab

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
)

// Status describes the state of a SABnzbd job.
type Status struct {
	Status   string  `json:"status"`
	Percent  float64 `json:"percent"`
	ETA      string  `json:"eta"`
	SizeLeft string  `json:"sizeLeft"`
}

type listing struct {
	Slots []slot `json:"slots"`
}

type slot struct {
	ID         string      `json:"nzo_id"`
	Status     string      `json:"status"`
	Percentage json.Number `json:"percentage"`
	TimeLeft   string      `json:"timeleft"`
	SizeLeft   string      `json:"sizeleft"`
}

// Status looks up a job in the queue, then in the history when it has left the queue.
func (c *Client) Status(ctx context.Context, nzoID string) (Status, error) {
	query := url.Values{"mode": {"queue"}, "nzo_ids": {nzoID}}
	answer, err := c.get(ctx, query)
	if err != nil {
		return Status{}, err
	}
	if answer.Queue == nil {
		return Status{}, invalidResponse()
	}
	for _, entry := range answer.Queue.Slots {
		if entry.ID == nzoID {
			return entry.queueStatus(), nil
		}
	}

	query.Set("mode", "history")
	answer, err = c.get(ctx, query)
	if err != nil {
		return Status{}, err
	}
	if answer.History == nil {
		return Status{}, invalidResponse()
	}
	for _, entry := range answer.History.Slots {
		if entry.ID == nzoID {
			switch entry.Status {
			case "Completed":
				return Status{Status: "completed", Percent: 100}, nil
			case "Failed":
				return Status{Status: "failed"}, nil
			}
		}
	}
	return Status{Status: "unknown"}, nil
}

func (s slot) queueStatus() Status {
	status := "unknown"
	switch s.Status {
	case "Queued":
		status = "queued"
	case "Downloading", "Fetching", "Grabbing":
		status = "downloading"
	case "Paused":
		status = "paused"
	}
	percent, err := strconv.ParseFloat(string(s.Percentage), 64)
	if err != nil {
		percent = 0
	}
	return Status{
		Status:   status,
		Percent:  min(max(percent, 0), 100),
		ETA:      s.TimeLeft,
		SizeLeft: s.SizeLeft,
	}
}
