package headerarchive

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"golang.org/x/sync/errgroup"
)

const overviewHeadersPerStep = 500_000

// ErrTooManyIndexMatches means the search exceeded its article row limit.
var ErrTooManyIndexMatches = errors.New("too many matching indexed headers")

type overviewBatch struct {
	bounds
	headers int64
}

type overviewGroup struct {
	name    string
	args    []any
	batches []overviewBatch
	headers int64
}

// VisitMatchingOverview searches one committed snapshot without contacting the
// provider. Visits and progress callbacks are serialized. Matches can arrive
// out of order and must be assembled only after the scan succeeds.
func (p *IndexPilot) VisitMatchingOverview(ctx context.Context, provider string, groups []string, needle string, limit, workers int, visit func(string, nntp.Overview) error, progress func(domain.ArchiveScanProgress)) (int, error) {
	if workers < 1 || workers > domain.MaxDirectWorkers {
		return 0, errors.New("invalid direct search worker count")
	}
	needle = strings.ToLower(strings.TrimSpace(needle))
	if needle == "" {
		return 0, errors.New("a search header is required")
	}
	for _, group := range groups {
		if err := validateIndexDataset(provider, group); err != nil {
			return 0, err
		}
	}
	db, err := p.index.open(ctx, false)
	if err != nil || db == nil {
		return 0, err
	}
	defer db.Close()
	db.SetMaxOpenConns(workers)
	readers, err := p.index.openOverviewSnapshots(ctx, db, workers)
	for _, reader := range readers {
		defer reader.Rollback()
	}
	if err != nil {
		return 0, err
	}

	var plan []overviewGroup
	var total int64
	for _, group := range groups {
		entry, err := planOverviewGroup(ctx, readers[0], db.format, provider, group)
		if err != nil {
			return 0, err
		}
		if entry.headers > 0 {
			plan = append(plan, entry)
			total += entry.headers
		}
	}

	state := domain.ArchiveScanProgress{Total: total}
	visited := 0
	var mu sync.Mutex
	query := overviewMatchQuery(db.format)
	for _, entry := range plan {
		spans := divideOverviewBatches(entry.batches, entry.headers, workers)
		state.Group = entry.name
		state.Workers = make([]domain.ArchiveScanWorker, len(spans))
		for i, span := range spans {
			state.Workers[i].First = span[0].First
			state.Workers[i].Last = span[len(span)-1].Last
			for _, batch := range span {
				state.Workers[i].Total += batch.headers
			}
		}
		notify := func() {
			if progress != nil {
				snapshot := state
				snapshot.Workers = slices.Clone(state.Workers)
				progress(snapshot)
			}
		}
		notify()
		work, workCtx := errgroup.WithContext(ctx)
		for i, span := range spans {
			work.Go(func() error {
				return scanOverviewSpan(workCtx, readers[i], query, entry.args, span, needle, limit, func(item nntp.Overview) error {
					mu.Lock()
					defer mu.Unlock()
					if err := workCtx.Err(); err != nil {
						return err
					}
					if visited >= limit {
						return ErrTooManyIndexMatches
					}
					if err := visit(entry.name, item); err != nil {
						return err
					}
					visited++
					return nil
				}, func(headers int64) {
					mu.Lock()
					defer mu.Unlock()
					state.Scanned += headers
					state.Workers[i].Scanned += headers
					notify()
				})
			})
		}
		if err := work.Wait(); err != nil {
			return visited, err
		}
	}
	return visited, ctx.Err()
}

func (i *ArchiveIndex) openOverviewSnapshots(ctx context.Context, db *indexDatabase, workers int) ([]*sql.Tx, error) {
	// Pin all worker read transactions before imports can commit another batch.
	// WAL permits writes again as soon as the snapshots have been opened.
	i.searchSnapshots.RLock()
	defer i.searchSnapshots.RUnlock()
	readers := make([]*sql.Tx, 0, workers)
	for range workers {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return readers, fmt.Errorf("begin header search snapshot: %w", err)
		}
		readers = append(readers, tx)
		var present int
		if err := tx.QueryRowContext(ctx, "SELECT 1 FROM indexed_chunks LIMIT 1").Scan(&present); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return readers, fmt.Errorf("pin header search snapshot: %w", err)
		}
	}
	return readers, nil
}

func planOverviewGroup(ctx context.Context, tx *sql.Tx, format int, provider, group string) (overviewGroup, error) {
	entry := overviewGroup{name: group, args: []any{provider, group}}
	ledger := "SELECT filename, header_count FROM indexed_chunks WHERE provider = ? AND newsgroup = ? AND header_count > 0"
	if format == compactIndexFormat {
		var id int64
		err := tx.QueryRowContext(ctx, "SELECT id FROM index_datasets WHERE provider = ? AND newsgroup = ?", provider, group).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return entry, nil
		}
		if err != nil {
			return entry, fmt.Errorf("read header search group: %w", err)
		}
		entry.args = []any{id}
		ledger = "SELECT filename, header_count FROM indexed_chunks WHERE dataset_id = ? AND header_count > 0"
	}
	rows, err := tx.QueryContext(ctx, ledger, entry.args...)
	if err != nil {
		return entry, fmt.Errorf("plan header scan: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var filename string
		var headers int64
		if err := rows.Scan(&filename, &headers); err != nil {
			return entry, fmt.Errorf("read indexed search batch: %w", err)
		}
		batch, ok := parseChunkName(filename)
		if !ok {
			return entry, fmt.Errorf("read indexed search batch: invalid filename %q", filename)
		}
		entry.batches = append(entry.batches, overviewBatch{bounds: batch, headers: headers})
		entry.headers += headers
	}
	if err := rows.Err(); err != nil {
		return entry, fmt.Errorf("read indexed search batches: %w", err)
	}
	slices.SortFunc(entry.batches, func(a, b overviewBatch) int { return cmp.Compare(a.First, b.First) })
	// Some older archives can contain overlapping batch spans with distinct
	// stored rows. Keep overlaps together so a row is never searched twice.
	write := 0
	for _, batch := range entry.batches {
		if write > 0 && batch.First <= entry.batches[write-1].Last {
			prev := &entry.batches[write-1]
			prev.Last = max(prev.Last, batch.Last)
			prev.headers += batch.headers
			continue
		}
		entry.batches[write] = batch
		write++
	}
	entry.batches = entry.batches[:write]
	return entry, nil
}

func divideOverviewBatches(batches []overviewBatch, headers int64, workers int) [][]overviewBatch {
	workers = min(workers, len(batches))
	spans := make([][]overviewBatch, 0, workers)
	for remaining := workers; remaining > 0; remaining-- {
		target := headers / int64(remaining)
		if headers%int64(remaining) != 0 {
			target++
		}
		count, size := 1, batches[0].headers
		for count < len(batches)-(remaining-1) && (size < target || remaining == 1) {
			size += batches[count].headers
			count++
		}
		spans = append(spans, batches[:count])
		batches = batches[count:]
		headers -= size
	}
	return spans
}

func overviewMatchQuery(format int) string {
	if format == compactIndexFormat {
		return `
SELECT h.number, h.subject, p.name, h.message_id, h.posted_at, h.bytes
FROM indexed_headers h CROSS JOIN index_posters p ON p.id = h.poster_id
WHERE h.dataset_id = ? AND h.number BETWEEN ? AND ?
AND instr(COALESCE(h.subject_normalized, h.subject), ?) > 0
LIMIT ?`
	}
	return `
SELECT number, subject, poster, message_id, posted_at, bytes
FROM indexed_headers
WHERE provider = ? AND newsgroup = ? AND number BETWEEN ? AND ?
AND instr(subject_normalized, ?) > 0
LIMIT ?`
}

func scanOverviewSpan(ctx context.Context, tx *sql.Tx, query string, dataset []any, span []overviewBatch, needle string, limit int, visit func(nntp.Overview) error, advance func(int64)) error {
	args := make([]any, len(dataset)+4)
	copy(args, dataset)
	for len(span) != 0 {
		count, headers := 1, span[0].headers
		for count < len(span) && headers < overviewHeadersPerStep {
			headers += span[count].headers
			count++
		}
		copy(args[len(dataset):], []any{span[0].First, span[count-1].Last, needle, limit + 1})
		if err := visitOverviewStep(ctx, tx, query, args, visit); err != nil {
			return err
		}
		advance(headers)
		span = span[count:]
	}
	return nil
}

func visitOverviewStep(ctx context.Context, tx *sql.Tx, query string, args []any, visit func(nntp.Overview) error) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("search indexed header span: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item nntp.Overview
		var seconds int64
		if err := rows.Scan(&item.Number, &item.Subject, &item.From, &item.MessageID, &seconds, &item.Bytes); err != nil {
			return fmt.Errorf("read indexed header: %w", err)
		}
		item.Date = time.Unix(seconds, 0).UTC()
		if err := visit(item); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return ctx.Err()
}
