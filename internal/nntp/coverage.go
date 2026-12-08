package nntp

import (
	"context"
	"fmt"
	"time"
)

// GroupCoverage describes reported article bounds and dates observed in edge samples.
type GroupCoverage struct {
	EstimatedArticles int64
	FirstArticle      int64
	LastArticle       int64
	OldestObservedAt  time.Time
	NewestObservedAt  time.Time
}

// ProbeGroup reads the server's group estimate and samples the edges of its article range.
// A positive estimate returned with an error means the group was read and sampling was interrupted.
func (p *Provider) ProbeGroup(ctx context.Context, name string) (GroupCoverage, error) {
	if len(name) > 255 || !groupName.MatchString(name) {
		return GroupCoverage{}, ErrInvalidGroup
	}
	session, err := p.Open(ctx)
	if err != nil {
		return GroupCoverage{}, fmt.Errorf("open NNTP session: %w", err)
	}
	defer session.Close()

	bounds, err := session.group(name)
	if err != nil {
		return GroupCoverage{}, fmt.Errorf("read newsgroup bounds: %w", err)
	}
	if bounds.estimated == 0 {
		return GroupCoverage{}, nil
	}
	coverage := GroupCoverage{
		EstimatedArticles: bounds.estimated,
		FirstArticle:      bounds.first,
		LastArticle:       bounds.last,
	}
	observeOldest := func(article Overview) {
		if coverage.OldestObservedAt.IsZero() || article.Date.Before(coverage.OldestObservedAt) {
			coverage.OldestObservedAt = article.Date
		}
	}
	observeNewest := func(article Overview) {
		if coverage.NewestObservedAt.IsZero() || article.Date.After(coverage.NewestObservedAt) {
			coverage.NewestObservedAt = article.Date
		}
	}
	const sampleWidth = 128
	// Read short ranges once. On a large group, use independent samples so gaps
	// at the old edge cannot make a recent date look like the retention limit.
	if bounds.last-bounds.first < 2*sampleWidth {
		err = session.Overview(bounds.first, bounds.last, func(article Overview) error {
			observeOldest(article)
			observeNewest(article)
			return nil
		})
	} else {
		err = session.Overview(bounds.first, bounds.first+sampleWidth-1, func(article Overview) error {
			observeOldest(article)
			return nil
		})
		if err == nil {
			err = session.Overview(bounds.last-sampleWidth+1, bounds.last, func(article Overview) error {
				observeNewest(article)
				return nil
			})
		}
	}
	if err != nil {
		return coverage, fmt.Errorf("sample newsgroup dates: %w", err)
	}
	return coverage, nil
}
