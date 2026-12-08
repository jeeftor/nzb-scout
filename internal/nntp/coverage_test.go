package nntp

import (
	"errors"
	"net"
	"testing"
	"time"
)

func TestProbeGroupSamplesEdgesAndKeepsDatesUnknownWhenSparse(t *testing.T) {
	for _, test := range []struct {
		name   string
		old    string
		oldest string
	}{
		{"dated edges", "224 overview follows\r\n501\tFixture\tPoster\tSun, 30 Aug 2009 10:00:00 +0000\t<old@example.test>\r\n.\r\n", "2009-08-30T10:00:00Z"},
		{"empty lower edge", "423 no articles in range\r\n", "0001-01-01T00:00:00Z"},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := New(fixture(t, func(conn net.Conn) {
				serve(t, conn, append(authenticated(),
					exchange{"GROUP alt.binaries.fixture", "211 4200 500 10500 alt.binaries.fixture\r\n"},
					exchange{"OVER 500-500", "224 overview follows\r\n.\r\n"},
					exchange{"OVER 500-627", test.old},
					exchange{"OVER 10373-10500", "224 overview follows\r\n10497\tFixture\tPoster\tMon, 7 Dec 2026 19:00:00 +0100\t<new@example.test>\r\n.\r\n"},
				))
			}))
			got, err := provider.ProbeGroup(t.Context(), "alt.binaries.fixture")
			if err != nil || got.EstimatedArticles != 4200 || got.FirstArticle != 500 || got.LastArticle != 10500 ||
				got.OldestObservedAt.Format(time.RFC3339) != test.oldest || got.NewestObservedAt.Format(time.RFC3339) != "2026-12-07T18:00:00Z" {
				t.Fatalf("unexpected coverage: %+v (%v)", got, err)
			}
		})
	}
}

func TestProbeGroupHandlesSmallEmptyAndInvalidGroups(t *testing.T) {
	provider := New(fixture(t, func(conn net.Conn) {
		serve(t, conn, append(authenticated(),
			exchange{"GROUP alt.binaries.fixture", "211 1 1 1 alt.binaries.fixture\r\n"},
			exchange{"OVER 1-1", "224 overview follows\r\n.\r\n"},
			exchange{"OVER 1-1", "224 overview follows\r\n1\tFixture\tPoster\tMon, 7 Dec 2026 18:00:00 +0000\t<only@example.test>\r\n.\r\n"},
		))
	}))
	if _, err := provider.ProbeGroup(t.Context(), "group\r\nHELP"); !errors.Is(err, ErrInvalidGroup) {
		t.Fatalf("invalid group error = %v", err)
	}
	got, err := provider.ProbeGroup(t.Context(), "alt.binaries.fixture")
	if err != nil || got.EstimatedArticles != 1 || got.OldestObservedAt.IsZero() || !got.NewestObservedAt.Equal(got.OldestObservedAt) {
		t.Fatalf("coverage for one article = %+v (%v)", got, err)
	}
	empty := New(fixture(t, func(conn net.Conn) {
		serve(t, conn, append(authenticated(), exchange{"GROUP alt.binaries.empty", "211 0 1 0 alt.binaries.empty\r\n"}))
	}))
	if got, err := empty.ProbeGroup(t.Context(), "alt.binaries.empty"); err != nil || got != (GroupCoverage{}) {
		t.Fatalf("empty group coverage = %+v (%v)", got, err)
	}
}
