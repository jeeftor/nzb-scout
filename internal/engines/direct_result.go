package engines

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Tensai75/nzbparser"
	"github.com/Tensai75/subjectparser"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/nzb"
)

var errDirectMatchBudget = errors.New("too many matching articles to generate direct search NZBs")

type directPostKey struct {
	header, poster string
	files          int
}

type directFileKey struct {
	name             string
	number, segments int
}

type directPost struct {
	key    directPostKey
	first  int64
	latest time.Time
	files  map[directFileKey]map[int]nntp.Overview
}

type directMatches struct {
	mu            sync.Mutex
	posts         map[directPostKey]*directPost
	remaining     int
	separateAfter time.Duration
	earlier       []*directPost
}

func (m *directMatches) add(header string, article nntp.Overview) error {
	article.Subject = nntp.NormalizeOverviewText(article.Subject)
	if !strings.Contains(strings.ToLower(article.Subject), header) {
		return nil
	}
	parsed, err := subjectparser.Parse(article.Subject)
	if err != nil || parsed.File < 1 || parsed.File > parsed.TotalFiles ||
		parsed.Segment < 1 || parsed.Segment > parsed.TotalSegments || article.Bytes > int64(math.MaxInt) {
		return nil
	}
	article.From = nntp.NormalizeOverviewText(article.From)
	postKey := directPostKey{header: parsed.Header, poster: article.From, files: parsed.TotalFiles}
	fileKey := directFileKey{name: parsed.Filename, number: parsed.File, segments: parsed.TotalSegments}

	m.mu.Lock()
	defer m.mu.Unlock()
	post := m.posts[postKey]
	if post != nil && m.separateAfter > 0 && article.Date.Sub(post.latest) > m.separateAfter {
		m.earlier = append(m.earlier, post)
		post = nil
	}
	if post == nil {
		post = &directPost{key: postKey, first: article.Number, files: make(map[directFileKey]map[int]nntp.Overview)}
		m.posts[postKey] = post
	}
	if m.separateAfter > 0 {
		post.latest = article.Date
	}
	segments := post.files[fileKey]
	if segments == nil {
		segments = make(map[int]nntp.Overview)
		post.files[fileKey] = segments
	}
	previous, exists := segments[parsed.Segment]
	if exists && previous.Number <= article.Number {
		return nil
	}
	remaining := m.remaining - overviewStorage(article)
	if exists {
		remaining += overviewStorage(previous)
	}
	if remaining < 0 {
		return errDirectMatchBudget
	}
	m.remaining = remaining
	post.first = min(post.first, article.Number)
	segments[parsed.Segment] = article
	return nil
}

func overviewStorage(article nntp.Overview) int {
	return len(article.Subject) + len(article.From) + len(article.MessageID) + 256
}

func (m *directMatches) ordered() []*directPost {
	posts := make([]*directPost, 0, len(m.posts)+len(m.earlier))
	posts = append(posts, m.earlier...)
	for _, post := range m.posts {
		posts = append(posts, post)
	}
	slices.SortFunc(posts, func(a, b *directPost) int { return cmp.Compare(a.first, b.first) })
	return posts
}

func (d *Direct) buildResults(ctx context.Context, query domain.Query, group string, posts []*directPost) ([]domain.Result, error) {
	results := make([]domain.Result, 0, len(posts))
	for _, post := range posts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		files, posted, size, err := post.filesForNZB(group)
		if err != nil {
			return nil, err
		}
		raw, err := nzbparser.Write(&nzbparser.Nzb{Files: files})
		if err != nil {
			return nil, errors.New("could not encode direct search NZB")
		}
		normalized, err := nzb.Normalize(raw, query.Title, query.Password)
		if err != nil {
			return nil, fmt.Errorf("normalize direct search NZB: %w", err)
		}
		if err := d.cache.Put(normalized.SHA256, normalized.Bytes); err != nil {
			return nil, fmt.Errorf("cache direct search NZB: %w", err)
		}
		subject := post.key.header
		if subject == "" {
			subject = files[0].Subject
		}
		results = append(results, domain.Result{
			Engines: []string{d.Name()}, Subject: subject, Poster: post.key.poster, PostedAt: posted,
			Size: size, Files: len(files), Groups: []string{group}, NZBReady: true,
			Ref: normalized.SHA256, SHA256: normalized.SHA256, MsgsetHash: normalized.MsgsetHash,
		})
	}
	return results, nil
}

func (post *directPost) filesForNZB(group string) (nzbparser.NzbFiles, time.Time, int64, error) {
	keys := make([]directFileKey, 0, len(post.files))
	for key := range post.files {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b directFileKey) int {
		return cmp.Or(cmp.Compare(a.number, b.number), cmp.Compare(a.name, b.name), cmp.Compare(a.segments, b.segments))
	})
	files := make(nzbparser.NzbFiles, 0, len(keys))
	var posted time.Time
	var size int64
	for _, key := range keys {
		segments := post.files[key]
		parts := make([]int, 0, len(segments))
		for number := range segments {
			parts = append(parts, number)
		}
		slices.Sort(parts)
		file := nzbparser.NzbFile{
			Groups: []string{group}, Poster: post.key.poster, Subject: segments[parts[0]].Subject,
			Segments: make(nzbparser.NzbSegments, 0, len(parts)),
		}
		for _, number := range parts {
			article := segments[number]
			if article.Bytes < 0 || article.Bytes > math.MaxInt64-size {
				return nil, time.Time{}, 0, errors.New("direct search result size is out of range")
			}
			size += article.Bytes
			file.Date = max(file.Date, int(article.Date.Unix()))
			if article.Date.After(posted) {
				posted = article.Date
			}
			// The upstream writer accepts the message ID as inner XML.
			file.Segments = append(file.Segments, nzbparser.NzbSegment{
				Number: number, Bytes: int(article.Bytes), Id: html.EscapeString(article.MessageID),
			})
		}
		files = append(files, file)
	}
	return files, posted, size, nil
}
