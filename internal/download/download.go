// Package download defines what nzb-scout needs from a download client.
package download

import "context"

// Kind names a supported download client. The values are used in configuration and the API.
type Kind string

const (
	// SABnzbd is the default download client.
	SABnzbd Kind = "sabnzbd"
	// NZBGet is selected with download_client: nzbget.
	NZBGet Kind = "nzbget"
)

// Label returns the client's product name for messages.
func (kind Kind) Label() string {
	if kind == NZBGet {
		return "NZBGet"
	}
	return "SABnzbd"
}

// Error codes are part of the public API. They keep their original sab_ prefix
// for every client so that 1.x API clients continue to recognize them.
const (
	// CodeRejected identifies a definite rejection by the download client.
	CodeRejected = "sab_rejected"
	// CodeUnreachable identifies a failed status request or an upload that could not connect.
	CodeUnreachable = "sab_unreachable"
	// CodeSendUnknown identifies an upload that may have been accepted.
	CodeSendUnknown = "sab_send_unknown"
	// CodeNotConfigured identifies unavailable connection settings or credentials.
	CodeNotConfigured = "sab_not_configured"
)

// Error describes a download client failure in a form safe for clients and logs.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// SendOptions sets the job title, optional password and category, and priority.
// Priority uses nzb-scout's scale: -100 client default, -2 paused, -1 low,
// 0 normal, 1 high and 2 force.
type SendOptions struct {
	Name     string
	Password string
	Category string
	Priority int
}

// Status describes the state of a download.
type Status struct {
	Status   string  `json:"status"`
	Percent  float64 `json:"percent"`
	ETA      string  `json:"eta"`
	SizeLeft string  `json:"sizeLeft"`
}

// Client is one configured download client.
type Client interface {
	Kind() Kind
	// Configured reports whether authenticated operations can be attempted.
	Configured() bool
	// Send uploads one NZB and returns the client's confirmed job ID.
	Send(ctx context.Context, contents []byte, options SendOptions) (string, error)
	// Categories lists the available categories.
	Categories(ctx context.Context) ([]string, error)
	// TestConnection verifies authenticated access without using cached results.
	TestConnection(ctx context.Context) error
	// Status reports the state of a previously sent job.
	Status(ctx context.Context, id string) (Status, error)
}
