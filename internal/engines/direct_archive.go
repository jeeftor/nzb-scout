package engines

import (
	"cmp"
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

// SearchArchive looks up local headers and reports committed scan progress.
func (d *Direct) SearchArchive(ctx context.Context, query domain.Query, progress func(domain.ArchiveScanProgress)) ([]domain.Result, error) {
	if err := d.Validate(query); err != nil {
		return nil, err
	}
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

	articles := make(map[string][]nntp.Overview, len(groups))
	byteBudget := nzb.MaxSize / 4
	_, err = d.index.VisitMatchingOverview(ctx, d.settings.Provider, groups, query.Header, maxArchivedMatches, func(group string, item nntp.Overview) error {
		byteBudget -= overviewStorage(item)
		if byteBudget < 0 {
			return errDirectMatchBudget
		}
		articles[group] = append(articles[group], item)
		return nil
	}, progress)
	if errors.Is(err, headerarchive.ErrTooManyIndexMatches) || errors.Is(err, errDirectMatchBudget) {
		return nil, &domain.EngineFailure{Code: "direct_index_limit", Cause: err}
	}
	if err != nil {
		return nil, &domain.EngineFailure{Code: "direct_index_read", Cause: err}
	}

	var results []domain.Result
	for _, group := range groups {
		items := articles[group]
		slices.SortFunc(items, func(a, b nntp.Overview) int {
			return cmp.Or(a.Date.Compare(b.Date), cmp.Compare(a.Number, b.Number))
		})
		matches := directMatches{posts: make(map[directPostKey]*directPost), remaining: nzb.MaxSize / 4, separateAfter: archivedPostGap}
		for _, item := range items {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := matches.add("", item); err != nil {
				return nil, &domain.EngineFailure{Code: "direct_index_limit", Cause: err}
			}
		}
		delete(articles, group)
		candidates, err := d.buildResults(ctx, query, group, matches.ordered())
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
