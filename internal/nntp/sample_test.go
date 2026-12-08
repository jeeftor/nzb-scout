package nntp

import (
	"encoding/json"
	"net"
	"testing"
	"time"
)

func TestSampleRecentHeadersMeasuresSparseTail(t *testing.T) {
	provider := New(fixture(t, func(conn net.Conn) {
		serve(t, conn, append(authenticated(),
			exchange{"GROUP alt.binaries.fixture", "211 4200 500 10500 alt.binaries.fixture\r\n"},
			exchange{"OVER 10493-10493", "224 overview follows\r\n.\r\n"},
			exchange{"OVER 10493-10500", "224 overview follows\r\n10497\tFixture\tPoster\tMon, 7 Dec 2026 18:00:00 +0000\t<new@example.test>\t\t200\r\n.\r\n"},
		))
	}))
	record, err := json.Marshal(Overview{
		Number: 10497, Subject: "Fixture", From: "Poster", MessageID: "new@example.test",
		Date: time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC), Bytes: 200,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := provider.SampleRecentHeaders(t.Context(), "alt.binaries.fixture", 8)
	want := HeaderSample{EstimatedArticles: 4200, SampledPositions: 8, HeaderCount: 1, SerializedBytes: int64(len(record) + 1), Overview: "over"}
	if err != nil || got != want {
		t.Fatalf("sample = %+v (%v), want %+v", got, err, want)
	}
}
