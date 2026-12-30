package nzbget

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jeeftor/nzb-scout/internal/download"
)

type item struct {
	NZBID           int    `json:"NZBID"`
	Status          string `json:"Status"`
	FileSizeMB      int64  `json:"FileSizeMB"`
	RemainingSizeMB int64  `json:"RemainingSizeMB"`
}

// Status looks up a job in the queue, then in the history when it has left the queue.
func (c *Client) Status(ctx context.Context, id string) (download.Status, error) {
	nzbID, err := strconv.Atoi(id)
	if err != nil || nzbID <= 0 {
		// The job was sent to another download client.
		return download.Status{Status: "unknown"}, nil
	}
	var queue []item
	if err := c.call(ctx, "listgroups", []any{0}, &queue); err != nil {
		return download.Status{}, err
	}
	for _, entry := range queue {
		if entry.NZBID == nzbID {
			return c.queueStatus(ctx, entry), nil
		}
	}
	var history []item
	if err := c.call(ctx, "history", []any{false}, &history); err != nil {
		return download.Status{}, err
	}
	for _, entry := range history {
		if entry.NZBID == nzbID {
			return historyStatus(entry.Status), nil
		}
	}
	return download.Status{Status: "unknown"}, nil
}

func (c *Client) queueStatus(ctx context.Context, entry item) download.Status {
	status := "downloading"
	switch entry.Status {
	case "QUEUED":
		status = "queued"
	case "PAUSED":
		status = "paused"
	}
	result := download.Status{Status: status}
	if entry.FileSizeMB > 0 {
		done := 100 * float64(entry.FileSizeMB-entry.RemainingSizeMB) / float64(entry.FileSizeMB)
		result.Percent = min(max(done, 0), 100)
	}
	if entry.RemainingSizeMB <= 0 {
		return result
	}
	result.SizeLeft = formatMiB(entry.RemainingSizeMB)
	if entry.Status != "DOWNLOADING" {
		return result
	}
	// The ETA is optional, so a failed speed read only leaves it blank.
	var server struct {
		DownloadRate int64 `json:"DownloadRate"`
	}
	if c.call(ctx, "status", nil, &server) == nil && server.DownloadRate > 0 {
		seconds := entry.RemainingSizeMB << 20 / server.DownloadRate
		result.ETA = fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	}
	return result
}

// historyStatus maps NZBGet's TOTAL/DETAIL history status. A warning means the
// files arrived but need attention, such as a failed script or a missing password.
func historyStatus(status string) download.Status {
	total, detail, _ := strings.Cut(status, "/")
	switch {
	case total == "SUCCESS", total == "WARNING" && detail == "SCRIPT":
		return download.Status{Status: "completed", Percent: 100}
	case total == "FAILURE", total == "DELETED", total == "WARNING":
		return download.Status{Status: "failed"}
	}
	return download.Status{Status: "unknown"}
}

func formatMiB(size int64) string {
	if size >= 1024 {
		return fmt.Sprintf("%.1f GB", float64(size)/1024)
	}
	return fmt.Sprintf("%d MB", size)
}
