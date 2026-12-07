package domain

// CheckReport records the latest completeness check for a result.
type CheckReport struct {
	ID        string          `json:"id"`
	ResultID  string          `json:"resultId"`
	Full      bool            `json:"full"`
	Status    string          `json:"status"`
	Providers []ProviderCheck `json:"providers"`
}

// ProviderCheck records completeness and progress for one NNTP provider.
type ProviderCheck struct {
	Provider string   `json:"provider"`
	Checked  int      `json:"checked"`
	Present  int      `json:"present"`
	Total    int      `json:"total"`
	Done     bool     `json:"done"`
	Percent  *float64 `json:"percent,omitempty"`
	Error    string   `json:"error,omitempty"`
}
