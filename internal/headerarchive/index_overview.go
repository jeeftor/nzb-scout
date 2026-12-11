package headerarchive

import (
	"context"
	"fmt"
)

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
