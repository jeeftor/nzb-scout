package engines

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/headerarchive"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/nzb"
)

const (
	maxArchivedMatches = 50_000
	archivedPostGap    = 24 * time.Hour
)

func (d *Direct) searchArchive(ctx context.Context, query domain.Query, progress func(int64, int64)) ([]domain.Result, error) {
	indexed, err := d.index.IndexedHeaderCounts(ctx, d.settings.Provider)
	if err != nil {
		return nil, &domain.EngineFailure{Code: "direct_index_read", Cause: err}
	}
	groups := slices.DeleteFunc(slices.Clone(d.groups(query.Groups)), func(group string) bool {
		return indexed[group] == 0
	})
	if len(groups) == 0 {
		return nil, &domain.EngineFailure{Code: "direct_index_empty"}
	}
	if d.settings.FirstGroupOnly {
		groups = groups[:1]
	}

	if progress != nil {
		var total int64
		for _, group := range groups {
			total += indexed[group]
		}
		progress(0, total)
	}

	posts := make([][]*directPost, 0, len(groups))
	rowBudget := maxArchivedMatches
	byteBudget := nzb.MaxSize / 4
	for _, group := range groups {
		matches := directMatches{posts: make(map[directPostKey]*directPost), remaining: byteBudget, separateAfter: archivedPostGap}
		count, err := d.index.VisitMatchingOverview(ctx, d.settings.Provider, group, query.Header, rowBudget, func(item nntp.Overview) error {
			// VisitMatchingOverview only supplies literal matches and uses the
			// same normalization as live search.
			return matches.add("", item)
		})
		if errors.Is(err, headerarchive.ErrTooManyIndexMatches) || errors.Is(err, errDirectMatchBudget) {
			return nil, &domain.EngineFailure{Code: "direct_index_limit", Cause: err}
		}
		if err != nil {
			return nil, &domain.EngineFailure{Code: "direct_index_read", Cause: err}
		}
		rowBudget -= count
		byteBudget = matches.remaining
		posts = append(posts, matches.ordered())
	}

	var results []domain.Result
	for i, group := range groups {
		candidates, err := d.buildResults(ctx, query, group, posts[i])
		if err != nil {
			return nil, err
		}
		slices.SortStableFunc(candidates, func(left, right domain.Result) int {
			return right.PostedAt.Compare(left.PostedAt)
		})
		results = append(results, candidates...)
	}
	return results, nil
}
