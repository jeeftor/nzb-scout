package headerarchive

import (
	"cmp"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/jeeftor/nzb-scout/internal/nntp"
)

type indexChunk struct {
	name   string
	bounds bounds
	info   fs.FileInfo
}

type chunkStamp struct {
	size       int64
	modifiedNS int64
}

func indexChunkStamp(info fs.FileInfo) chunkStamp {
	return chunkStamp{size: info.Size(), modifiedNS: info.ModTime().UnixNano()}
}

// Import commits completed archive chunks independently and skips saved ranges.
func (i *ArchiveIndex) Import(ctx context.Context, provider, group string, onProgress func(IndexStats)) error {
	return i.importBatches(ctx, provider, group, nil, onProgress)
}

// A nil selection reconciles the entire ledger. Live selections are disjoint
// ranges already checked by the archive writer, and inspect only those files.
func (i *ArchiveIndex) importBatches(ctx context.Context, provider, group string, selection []bounds, onProgress func(IndexStats)) error {
	if err := validateIndexDataset(provider, group); err != nil {
		return err
	}
	if !i.importMu.TryLock() {
		return ErrIndexBusy
	}
	defer i.importMu.Unlock()

	archive, err := os.OpenRoot(i.archiveRoot)
	if err != nil {
		return fmt.Errorf("%w: open archive root: %w", ErrArchiveUnavailable, err)
	}
	defer archive.Close()
	if err := validateMarker(archive); err != nil {
		return err
	}

	dataset, err := archive.OpenRoot(archiveDatasetPath(provider, group))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("open archive group: %w", err)
	}
	var chunks []indexChunk
	if dataset != nil {
		defer dataset.Close()
		if selection == nil {
			chunks, err = listIndexChunks(ctx, dataset)
		} else {
			chunks, err = readPublishedChunks(ctx, dataset, selection)
		}
		if err != nil {
			return err
		}
	} else if selection != nil {
		return fmt.Errorf("%w: published archive group disappeared", ErrIndexDiverged)
	}
	db, err := i.open(ctx, len(chunks) > 0)
	if err != nil {
		return err
	}
	if db == nil {
		if onProgress != nil {
			onProgress(IndexStats{})
		}
		return nil
	}
	defer db.Close()
	db.searchSnapshots = &i.searchSnapshots
	indexed, err := indexedChunkStamps(ctx, db, provider, group, chunks, selection == nil)
	if err != nil {
		return err
	}
	missing, err := pendingIndexChunks(chunks, indexed, selection == nil)
	if err != nil {
		return err
	}
	stats, err := db.stats(ctx, provider, group)
	if err != nil {
		return err
	}
	if onProgress != nil {
		onProgress(stats)
	}
	for _, chunk := range missing {
		header := chunkHeader{Version: 1, Provider: provider, Group: group, bounds: chunk.bounds}
		size, err := insertIndexChunk(ctx, db, dataset, chunk, header)
		if err != nil {
			return fmt.Errorf("import archive chunk %s: %w", chunk.name, err)
		}
		stats.IndexedHeaders += size
		stats.IndexedBatches++
		if onProgress != nil {
			stats, err = db.sizes(stats)
			if err != nil {
				return err
			}
			onProgress(stats)
		}
	}
	return nil
}

func readPublishedChunks(ctx context.Context, dataset *os.Root, selection []bounds) ([]indexChunk, error) {
	chunks := make([]indexChunk, 0, len(selection))
	for _, batch := range selection {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := chunkName(batch)
		info, err := dataset.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: published chunk %s disappeared", ErrIndexDiverged, name)
		}
		if err != nil {
			return nil, fmt.Errorf("inspect archive chunk %s: %w", name, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("archive chunk %s is not a regular file", name)
		}
		chunks = append(chunks, indexChunk{name: name, bounds: batch, info: info})
	}
	return chunks, nil
}

func listIndexChunks(ctx context.Context, dataset *os.Root) ([]indexChunk, error) {
	entries, err := fs.ReadDir(dataset.FS(), ".")
	if err != nil {
		return nil, fmt.Errorf("list archive chunks: %w", err)
	}
	var chunks []indexChunk
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		positions, ok := parseChunkName(entry.Name())
		if !ok {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, fmt.Errorf("inspect archive chunk %s: %w", entry.Name(), err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("archive chunk %s is not a regular file", entry.Name())
		}
		chunks = append(chunks, indexChunk{name: entry.Name(), bounds: positions, info: info})
	}
	slices.SortFunc(chunks, func(left, right indexChunk) int {
		return cmp.Compare(left.bounds.First, right.bounds.First)
	})
	for idx := 1; idx < len(chunks); idx++ {
		prev, next := chunks[idx-1], chunks[idx]
		if next.bounds.First <= prev.bounds.Last {
			return nil, fmt.Errorf("%w: chunks %s and %s overlap", ErrIndexDiverged, prev.name, next.name)
		}
	}
	return chunks, nil
}

func indexedChunkStamps(ctx context.Context, db *indexDatabase, provider, group string, chunks []indexChunk, reconcile bool) (map[string]chunkStamp, error) {
	query := `SELECT filename, size, modified_ns FROM indexed_chunks WHERE provider = ? AND newsgroup = ?`
	if db.format == compactIndexFormat {
		query = `SELECT filename, size, modified_ns FROM indexed_chunks
WHERE dataset_id = (SELECT id FROM index_datasets WHERE provider = ? AND newsgroup = ?)`
	}
	indexed := make(map[string]chunkStamp, len(chunks))
	if reconcile {
		err := readChunkStamps(ctx, db, indexed, query, provider, group)
		return indexed, err
	}
	// Keep lookup work proportional to the live batch selection and bound
	// the number of parameters after a long-running rebuild or import.
	for batch := range slices.Chunk(chunks, 500) {
		args := make([]any, 0, len(batch)+2)
		args = append(args, provider, group)
		for _, chunk := range batch {
			args = append(args, chunk.name)
		}
		where := " AND filename IN (?" + strings.Repeat(", ?", len(batch)-1) + ")"
		if err := readChunkStamps(ctx, db, indexed, query+where, args...); err != nil {
			return nil, err
		}
	}
	return indexed, nil
}

func readChunkStamps(ctx context.Context, db *indexDatabase, indexed map[string]chunkStamp, query string, args ...any) error {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("load indexed chunks: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var stamp chunkStamp
		if err := rows.Scan(&name, &stamp.size, &stamp.modifiedNS); err != nil {
			return fmt.Errorf("read indexed chunk: %w", err)
		}
		indexed[name] = stamp
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read indexed chunks: %w", err)
	}
	return nil
}

func pendingIndexChunks(chunks []indexChunk, indexed map[string]chunkStamp, reconcile bool) ([]indexChunk, error) {
	var pending []indexChunk
	for _, chunk := range chunks {
		stamp, exists := indexed[chunk.name]
		if !exists {
			pending = append(pending, chunk)
			continue
		}
		if stamp != indexChunkStamp(chunk.info) {
			return nil, fmt.Errorf("%w: indexed chunk %s changed", ErrIndexDiverged, chunk.name)
		}
		delete(indexed, chunk.name)
	}
	if reconcile && len(indexed) > 0 {
		return nil, fmt.Errorf("%w: %d indexed chunks are missing", ErrIndexDiverged, len(indexed))
	}
	return pending, nil
}

func insertIndexChunk(ctx context.Context, db *indexDatabase, dataset *os.Root, chunk indexChunk, header chunkHeader) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin header import: %w", err)
	}
	defer tx.Rollback()

	headerQuery := `INSERT INTO indexed_headers
(provider, newsgroup, number, subject, subject_normalized, poster, posted_at, message_id, bytes)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`
	ledgerQuery := `INSERT INTO indexed_chunks (provider, newsgroup, filename, size, modified_ns, header_count)
VALUES (?, ?, ?, ?, ?, ?)`
	datasetArgs := []any{header.Provider, header.Group}
	if db.format == compactIndexFormat {
		id, err := compactDatasetID(ctx, tx, header.Provider, header.Group)
		if err != nil {
			return 0, err
		}
		datasetArgs = []any{id}
		headerQuery = `INSERT INTO indexed_headers
(dataset_id, number, subject, subject_normalized, poster_id, posted_at, message_id, bytes)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`
		ledgerQuery = `INSERT INTO indexed_chunks (dataset_id, filename, size, modified_ns, header_count)
VALUES (?, ?, ?, ?, ?)`
	}
	insert, err := tx.PrepareContext(ctx, headerQuery)
	if err != nil {
		return 0, fmt.Errorf("prepare header insert: %w", err)
	}
	defer insert.Close()
	posters := make(map[string]int64)
	count, err := visitIndexChunk(ctx, dataset, chunk, header, func(article nntp.Overview) error {
		normalized := strings.ToLower(nntp.NormalizeOverviewText(article.Subject))
		var subject, poster any = normalized, article.From
		if db.format == compactIndexFormat {
			if normalized == article.Subject {
				subject = nil
			}
			id, ok := posters[article.From]
			if !ok {
				var err error
				id, err = compactPosterID(ctx, tx, article.From)
				if err != nil {
					return err
				}
				posters[article.From] = id
			}
			poster = id
		}
		_, err := insert.ExecContext(ctx, append(datasetArgs, article.Number, article.Subject, subject,
			poster, article.Date.Unix(), article.MessageID, article.Bytes)...)
		if err != nil {
			return fmt.Errorf("insert indexed article: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	stamp := indexChunkStamp(chunk.info)
	if _, err := tx.ExecContext(ctx, ledgerQuery, append(datasetArgs, chunk.name, stamp.size, stamp.modifiedNS, count)...); err != nil {
		return 0, fmt.Errorf("record indexed chunk: %w", err)
	}
	if db.searchSnapshots != nil {
		db.searchSnapshots.Lock()
		defer db.searchSnapshots.Unlock()
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit indexed chunk: %w", err)
	}
	return count, nil
}

func compactDatasetID(ctx context.Context, tx *sql.Tx, provider, group string) (int64, error) {
	if _, err := tx.ExecContext(ctx, `
INSERT INTO index_datasets (provider, newsgroup) VALUES (?, ?) ON CONFLICT(provider, newsgroup) DO NOTHING`, provider, group); err != nil {
		return 0, fmt.Errorf("record index dataset: %w", err)
	}
	var id int64
	if err := tx.QueryRowContext(ctx, "SELECT id FROM index_datasets WHERE provider = ? AND newsgroup = ?", provider, group).Scan(&id); err != nil {
		return 0, fmt.Errorf("read index dataset ID: %w", err)
	}
	return id, nil
}

func compactPosterID(ctx context.Context, tx *sql.Tx, poster string) (int64, error) {
	if _, err := tx.ExecContext(ctx, "INSERT INTO index_posters (name) VALUES (?) ON CONFLICT(name) DO NOTHING", poster); err != nil {
		return 0, fmt.Errorf("record index poster: %w", err)
	}
	var id int64
	if err := tx.QueryRowContext(ctx, "SELECT id FROM index_posters WHERE name = ?", poster).Scan(&id); err != nil {
		return 0, fmt.Errorf("read index poster ID: %w", err)
	}
	return id, nil
}

func visitIndexChunk(ctx context.Context, dataset *os.Root, chunk indexChunk, expected chunkHeader, visit func(nntp.Overview) error) (int64, error) {
	file, err := dataset.Open(chunk.name)
	if err != nil {
		return 0, fmt.Errorf("open chunk: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, fmt.Errorf("inspect opened chunk: %w", err)
	}
	if !sameTimelineFile(info, chunk.info) {
		return 0, fmt.Errorf("%w: chunk changed before import", ErrIndexDiverged)
	}

	compressed, err := gzip.NewReader(file)
	if err != nil {
		return 0, fmt.Errorf("open gzip stream: %w", err)
	}
	defer compressed.Close()
	decoder := json.NewDecoder(compressed)
	var header chunkHeader
	if err := decoder.Decode(&header); err != nil {
		return 0, fmt.Errorf("decode chunk identity: %w", err)
	}
	if header != expected {
		return 0, errors.New("chunk metadata does not match its archive path")
	}
	previous := header.First - 1
	var count int64
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		var article nntp.Overview
		err := decoder.Decode(&article)
		if errors.Is(err, io.EOF) {
			// Reading to EOF verifies the gzip checksum before committing rows.
			break
		}
		if err != nil {
			return 0, fmt.Errorf("decode archived article: %w", err)
		}
		if article.Number <= previous || article.Number > header.Last || article.Date.IsZero() || article.Bytes < 0 {
			return 0, errors.New("invalid overview record in archive chunk")
		}
		if err := visit(article); err != nil {
			return 0, err
		}
		previous = article.Number
		count++
	}
	current, err := dataset.Lstat(chunk.name)
	if err != nil {
		return 0, fmt.Errorf("%w: inspect chunk after import: %w", ErrIndexDiverged, err)
	}
	if !sameTimelineFile(current, chunk.info) {
		return 0, fmt.Errorf("%w: chunk changed during import", ErrIndexDiverged)
	}
	return count, nil
}
