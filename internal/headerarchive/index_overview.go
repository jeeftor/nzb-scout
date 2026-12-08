package headerarchive

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeeftor/nzb-scout/internal/nntp"
)

// ErrTooManyIndexMatches means the search exceeded its article row limit.
var ErrTooManyIndexMatches = errors.New("too many matching indexed headers")

// SearchableGroups returns groups with committed headers for the saved provider.
func (p *IndexPilot) SearchableGroups(ctx context.Context, provider string) ([]string, error) {
	db, err := p.index.open(ctx, false)
	if err != nil || db == nil {
		return nil, err
	}
	defer db.Close()

	query := `SELECT DISTINCT newsgroup FROM indexed_chunks
WHERE provider = ? AND header_count > 0 ORDER BY newsgroup`
	if db.format == compactIndexFormat {
		query = `SELECT newsgroup FROM index_datasets d WHERE d.provider = ?
AND EXISTS (SELECT 1 FROM indexed_headers h WHERE h.dataset_id = d.id) ORDER BY newsgroup`
	}
	rows, err := db.QueryContext(ctx, query, provider)
	if err != nil {
		return nil, fmt.Errorf("read searchable header groups: %w", err)
	}
	defer rows.Close()

	var groups []string
	for rows.Next() {
		var group string
		if err := rows.Scan(&group); err != nil {
			return nil, fmt.Errorf("read searchable header group: %w", err)
		}
		groups = append(groups, group)
	}
	return groups, rows.Err()
}

// IndexedHeaderCounts reads searchable group sizes from the committed import ledger.
func (p *IndexPilot) IndexedHeaderCounts(ctx context.Context, provider string) (map[string]int64, error) {
	db, err := p.index.open(ctx, false)
	if err != nil || db == nil {
		return nil, err
	}
	defer db.Close()

	query := `SELECT newsgroup, SUM(header_count) FROM indexed_chunks
WHERE provider = ? AND header_count > 0 GROUP BY newsgroup`
	if db.format == compactIndexFormat {
		query = `SELECT d.newsgroup, SUM(c.header_count)
FROM index_datasets d JOIN indexed_chunks c ON c.dataset_id = d.id
WHERE d.provider = ? AND c.header_count > 0 GROUP BY d.id`
	}
	rows, err := db.QueryContext(ctx, query, provider)
	if err != nil {
		return nil, fmt.Errorf("read indexed header counts: %w", err)
	}
	defer rows.Close()

	counts := make(map[string]int64)
	for rows.Next() {
		var group string
		var count int64
		if err := rows.Scan(&group, &count); err != nil {
			return nil, fmt.Errorf("read indexed header count: %w", err)
		}
		counts[group] = count
	}
	return counts, rows.Err()
}

// VisitMatchingOverview visits literal subject matches in posting order without
// contacting the provider. It calls visit at most limit times and reports an
// error if more rows matched so the caller can discard any partial result.
func (p *IndexPilot) VisitMatchingOverview(ctx context.Context, provider, group, needle string, limit int, visit func(nntp.Overview) error) (int, error) {
	if err := validateIndexDataset(provider, group); err != nil {
		return 0, err
	}
	needle = strings.ToLower(strings.TrimSpace(needle))
	if needle == "" {
		return 0, errors.New("a search header is required")
	}
	db, err := p.index.open(ctx, false)
	if err != nil || db == nil {
		return 0, err
	}
	defer db.Close()

	// Limit the input before sorting for post assembly so broad searches do
	// not have to sort all matching articles in a large archive.
	query := `
WITH matches AS MATERIALIZED (
	SELECT number, subject, poster, message_id, posted_at, bytes
	FROM indexed_headers
	WHERE provider = ? AND newsgroup = ? AND instr(subject_normalized, ?) > 0
	LIMIT ?
)
SELECT number, subject, poster, message_id, posted_at, bytes FROM matches
ORDER BY posted_at, number`
	if db.format == compactIndexFormat {
		query = `
WITH matches AS MATERIALIZED (
	SELECT h.number, h.subject, h.poster_id, h.message_id, h.posted_at, h.bytes
	FROM indexed_headers h
	WHERE h.dataset_id = (SELECT id FROM index_datasets WHERE provider = ? AND newsgroup = ?)
	AND instr(COALESCE(h.subject_normalized, h.subject), ?) > 0
	LIMIT ?
)
SELECT h.number, h.subject, p.name, h.message_id, h.posted_at, h.bytes
FROM matches h JOIN index_posters p ON p.id = h.poster_id
ORDER BY h.posted_at, h.number`
	}
	rows, err := db.QueryContext(ctx, query, provider, group, needle, limit+1)
	if err != nil {
		return 0, fmt.Errorf("search full indexed headers: %w", err)
	}
	defer rows.Close()

	var visited int
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return visited, err
		}
		if visited == limit {
			return visited, ErrTooManyIndexMatches
		}
		var item nntp.Overview
		var seconds int64
		if err := rows.Scan(&item.Number, &item.Subject, &item.From, &item.MessageID, &seconds, &item.Bytes); err != nil {
			return visited, fmt.Errorf("read full indexed header: %w", err)
		}
		item.Date = time.Unix(seconds, 0).UTC()
		if err := visit(item); err != nil {
			return visited, err
		}
		visited++
	}
	return visited, rows.Err()
}
