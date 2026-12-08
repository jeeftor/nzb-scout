package nntp

import (
	"context"
	"encoding/json"
	"fmt"
)

// MaxSamplePositions bounds a diagnostic header sample.
const MaxSamplePositions = 10000

// HeaderSample measures the serialized overview records returned by a provider.
type HeaderSample struct {
	EstimatedArticles int64  `json:"estimatedArticles"`
	SampledPositions  int64  `json:"sampledPositions"`
	HeaderCount       int64  `json:"headerCount"`
	SerializedBytes   int64  `json:"serializedBytes"`
	Overview          string `json:"overview,omitempty"`
}

// SampleRecentHeaders measures up to positions article numbers at the recent end
// of a group. SerializedBytes includes one newline per JSON record.
func (p *Provider) SampleRecentHeaders(ctx context.Context, name string, positions int) (HeaderSample, error) {
	if len(name) > 255 || !groupName.MatchString(name) {
		return HeaderSample{}, ErrInvalidGroup
	}
	if positions < 1 || positions > MaxSamplePositions {
		return HeaderSample{}, fmt.Errorf("sample size must be between 1 and %d", MaxSamplePositions)
	}
	session, err := p.Open(ctx)
	if err != nil {
		return HeaderSample{}, fmt.Errorf("open NNTP session: %w", err)
	}
	defer session.Close()

	bounds, err := session.group(name)
	if err != nil {
		return HeaderSample{}, fmt.Errorf("read newsgroup bounds: %w", err)
	}
	if bounds.estimated == 0 {
		return HeaderSample{}, nil
	}
	first := max(bounds.first, bounds.last-int64(positions)+1)
	sample := HeaderSample{
		EstimatedArticles: bounds.estimated,
		SampledPositions:  bounds.last - first + 1,
	}
	err = session.Overview(first, bounds.last, func(article Overview) error {
		encoded, err := json.Marshal(article)
		if err != nil {
			return fmt.Errorf("encode overview record: %w", err)
		}
		sample.HeaderCount++
		sample.SerializedBytes += int64(len(encoded) + 1)
		return nil
	})
	if err != nil {
		return HeaderSample{}, fmt.Errorf("read recent overview records: %w", err)
	}
	sample.Overview = p.OverviewMode()
	return sample, nil
}
