package engines

import (
	"bufio"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nntp"
	"github.com/jeeftor/nzb-scout/internal/nzb"
)

func TestDirectSearchGeneratesNZBFromSparseOverview(t *testing.T) {
	const group = "alt.binaries.fixture"
	postDate := time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)
	provider, fixture := newDirectFixture(t, map[string][]nntp.Overview{
		group: {
			{Number: 1, Date: postDate.AddDate(0, 0, -5), MessageID: "old@fixture", Subject: `Target "old.rar" yEnc (1/1)`},
			{Number: 31, Date: postDate.AddDate(0, 0, -1), MessageID: "yesterday@fixture", Subject: `Target "yesterday.rar" yEnc (1/1)`},
			{Number: 50, Date: postDate, MessageID: "part&one@fixture", Subject: `Target [1/2] "book.rar" yEnc (1/2)`, Bytes: 123},
			{Number: 52, Date: postDate.AddDate(0, 0, 1), MessageID: "future-early@fixture", Subject: `Target "tomorrow.rar" yEnc (1/1)`},
			{Number: 53, Date: postDate, MessageID: "parttwo@fixture", Subject: `Target [1/2] "book.rar" yEnc (2/2)`, Bytes: 456},
			{Number: 55, Date: postDate, MessageID: "other@fixture", Subject: `Other "other.rar" yEnc (1/1)`},
			{Number: 57, Date: postDate, MessageID: "par@fixture", Subject: `Target [2/2] "book.par2" yEnc (1/1)`, Bytes: 51},
			{Number: 62, Date: postDate.AddDate(0, 0, 2), MessageID: "future@fixture", Subject: `Target "future.rar" yEnc (1/1)`},
			{Number: 96, Date: postDate.AddDate(0, 0, 3), MessageID: "newest@fixture", Subject: `Target "newest.rar" yEnc (1/1)`},
		},
	})
	cache := nzb.OpenCache(t.TempDir())
	settings := config.Engine{Step: 5, Connections: 4}
	adapter := NewDirect(provider, settings, cache, nil)
	query := domain.Query{
		Header: "target", Title: "Fixture book", Password: "fixture-password",
		Groups: []string{"alt.binaries.unknown", group}, Date: "2026-12-07",
	}
	var progress [][2]int64
	results, err := adapter.Search(t.Context(), query, func(scanned, total int64) {
		progress = append(progress, [2]int64{scanned, total})
	})
	if err != nil || len(results) != 1 {
		t.Fatalf("search = %+v, %v", results, err)
	}
	result := results[0]
	if result.Subject != "Target" || result.Files != 2 || result.Size != 630 || !result.PostedAt.Equal(postDate) ||
		!result.NZBReady || result.SHA256 != result.Ref || result.MsgsetHash == "" || !slices.Equal(result.Groups, []string{group}) {
		t.Fatalf("unexpected candidate: %+v", result)
	}
	if len(progress) < 2 || progress[0][0] != 0 || progress[0][1] == 0 || progress[0][1] >= 96 ||
		progress[len(progress)-1] != [2]int64{progress[0][1], progress[0][1]} {
		t.Fatalf("unexpected progress: %v", progress)
	}
	for index := 1; index < len(progress); index++ {
		if progress[index][0] <= progress[index-1][0] || progress[index][1] != progress[0][1] {
			t.Fatalf("search progress did not monotonically increase: %v", progress)
		}
	}

	// A fresh adapter can fetch the same NZB without making a provider request.
	commands := fixture.commands()
	data, err := NewDirect(provider, settings, cache, nil).FetchNZB(t.Context(), result)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(commands, fixture.commands()) {
		t.Fatal("cached fetch contacted the provider")
	}
	var decoded struct {
		Files []struct {
			Segments []string `xml:"segments>segment"`
		} `xml:"file"`
	}
	if err := xml.Unmarshal(data, &decoded); err != nil || len(decoded.Files) != 2 {
		t.Fatalf("decode generated NZB: %+v, %v\n%s", decoded, err, data)
	}
	if !slices.Equal(decoded.Files[0].Segments, []string{"par@fixture"}) ||
		!slices.Equal(decoded.Files[1].Segments, []string{"part&one@fixture", "parttwo@fixture"}) {
		t.Fatalf("unexpected files in NZB: %+v", decoded.Files)
	}
	if password, err := nzb.Password(data); err != nil || password != query.Password || !strings.Contains(string(data), query.Title) {
		t.Fatalf("NZB is missing requested metadata: %v", err)
	}
	if !slices.Contains(commands, "GROUP "+query.Groups[0]) || !slices.Contains(commands, "GROUP "+group) {
		t.Fatalf("missing ordered group requests: %v", commands)
	}
	for _, command := range commands {
		if strings.HasPrefix(command, "OVER ") {
			var first, last int64
			if _, err := fmt.Sscanf(command, "OVER %d-%d", &first, &last); err != nil || last-first+1 > int64(settings.Step) {
				t.Fatalf("unbounded overview request %q", command)
			}
		}
	}
}

func TestDirectFirstGroupOnlyStopsAfterSupportedGroup(t *testing.T) {
	const empty, later = "alt.binaries.empty", "alt.binaries.later"
	provider, fixture := newDirectFixture(t, map[string][]nntp.Overview{empty: {}, later: {}})
	adapter := NewDirect(provider, config.Engine{Step: 5, Connections: 1, FirstGroupOnly: true}, nzb.OpenCache(t.TempDir()), nil)
	query := domain.Query{Header: "target", Date: "07.12.2026", Groups: []string{"alt.binaries.missing", empty, later}}
	results, err := adapter.Search(t.Context(), query, nil)
	if err != nil || len(results) != 0 {
		t.Fatalf("empty group search = %+v, %v", results, err)
	}
	commands := fixture.commands()
	if !slices.Contains(commands, "GROUP "+empty) || slices.Contains(commands, "GROUP "+later) {
		t.Fatalf("first supported group rule not respected: %v", commands)
	}
}

func TestDirectSearchResolvesDefaultAndExplicitGroups(t *testing.T) {
	const first, second, explicit = "alt.binaries.first", "alt.binaries.second", "alt.binaries.explicit"
	for _, test := range []struct {
		name     string
		explicit []string
		want     []string
	}{
		{name: "configured group order", want: []string{"GROUP " + first, "GROUP " + second}},
		{name: "explicit groups replace defaults", explicit: []string{explicit}, want: []string{"GROUP " + explicit}},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider, fixture := newDirectFixture(t, map[string][]nntp.Overview{first: {}, second: {}, explicit: {}})
			settings := config.Engine{Groups: []string{first, second}, Step: 5, Connections: 1}
			adapter := NewDirect(provider, settings, nzb.OpenCache(t.TempDir()), nil)
			query := domain.Query{Header: "target", Date: "2026-12-07", Groups: test.explicit}
			if results, err := adapter.Search(t.Context(), query, nil); err != nil || len(results) != 0 {
				t.Fatalf("search = %+v, %v", results, err)
			}
			var requests []string
			for _, command := range fixture.commands() {
				if strings.HasPrefix(command, "GROUP ") {
					requests = append(requests, command)
				}
			}
			if !slices.Equal(requests, test.want) {
				t.Fatalf("group requests = %v, want %v", requests, test.want)
			}
		})
	}
}

func TestDirectSearchWithoutIndexRequiresDateAndAtLeastOneGroup(t *testing.T) {
	settings := config.Engine{Groups: []string{"alt.binaries.fixture"}}
	adapter := NewDirect(nil, settings, nzb.Cache{}, nil)
	for _, date := range []string{"", "not-a-date"} {
		if err := adapter.Validate(domain.Query{Header: "target", Date: date}); err == nil || !strings.Contains(err.Error(), "post date") {
			t.Fatalf("validation with date %q = %v, want post date error", date, err)
		}
	}
	adapter = NewDirect(nil, config.Engine{}, nzb.Cache{}, nil)
	if err := adapter.Validate(domain.Query{Header: "target", Date: "2026-12-07"}); err == nil || !strings.Contains(err.Error(), "newsgroup") {
		t.Fatalf("validation without explicit or default groups = %v, want newsgroup error", err)
	}
}

func TestDirectSparseProbesAreBounded(t *testing.T) {
	const group = "alt.binaries.sparse"
	date := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	provider, fixture := newDirectFixture(t, map[string][]nntp.Overview{
		group: {
			{Number: 1, Date: date.AddDate(0, 0, -1), MessageID: "old@fixture"},
			{Number: 1_000_000, Date: date.AddDate(0, 0, 1), MessageID: "newest@fixture"},
		},
	})
	adapter := NewDirect(provider, config.Engine{Step: 64, Connections: 2}, nzb.OpenCache(t.TempDir()), nil)
	query := domain.Query{Header: "target", Date: "07.12.2026", Groups: []string{group}}
	if candidates, err := adapter.Search(t.Context(), query, nil); err == nil || !strings.Contains(err.Error(), "overview probe limit") || len(candidates) != 0 {
		t.Fatalf("sparse search = %+v, %v", candidates, err)
	}
	var probes int
	for _, command := range fixture.commands() {
		if !strings.HasPrefix(command, "OVER ") {
			continue
		}
		// The one-time capability probe always asks for a single article.
		var first, last int64
		if _, err := fmt.Sscanf(strings.TrimPrefix(command, "OVER "), "%d-%d", &first, &last); err == nil && first == last {
			continue
		}
		probes++
	}
	if probes != maxDirectDateProbes {
		t.Fatalf("made %d overview probes, expected %d", probes, maxDirectDateProbes)
	}
}

func TestDirectWindowDistinguishesDatesAndTimestamps(t *testing.T) {
	adapter := NewDirect(nil, config.Engine{HoursBack: 2, HoursForward: 3}, nzb.Cache{}, nil)
	day := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	for value, hours := range map[string]int{"2026-12-07": 24, "07.12.2026": 24, "2026-12-07T00:00:00Z": 0, fmt.Sprint(day.Unix()): 0} {
		start, end, err := adapter.window(value)
		if err != nil || !start.Equal(day.Add(-2*time.Hour)) || !end.Equal(day.Add(time.Duration(hours+3)*time.Hour)) {
			t.Errorf("window for %s = %s to %s, %v", value, start, end, err)
		}
	}
	if err := adapter.Validate(domain.Query{Header: "target", Groups: []string{"alt.binaries.fixture"}}); err == nil {
		t.Fatal("direct search allowed an unbounded query without a date")
	}
}

type directFixture struct {
	mu     sync.Mutex
	seen   []string
	groups map[string][]nntp.Overview
}

func newDirectFixture(t *testing.T, groups map[string][]nntp.Overview) (*nntp.Provider, *directFixture) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	fixture := &directFixture{groups: groups}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go fixture.serve(conn)
		}
	}()
	return nntp.New(config.Provider{
		Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Connections: 2,
		Username: "fixture", Password: "fixture",
	}), fixture
}

func (fixture *directFixture) commands() []string {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	return slices.Clone(fixture.seen)
}

func (fixture *directFixture) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	_, _ = io.WriteString(conn, "200 Fixture ready\r\n")
	scanner := bufio.NewScanner(conn)
	var articles []nntp.Overview
	for scanner.Scan() {
		command := scanner.Text()
		fixture.mu.Lock()
		fixture.seen = append(fixture.seen, command)
		fixture.mu.Unlock()
		verb, argument, _ := strings.Cut(command, " ")
		switch verb {
		case "AUTHINFO":
			response := "481 Fixture auth rejected\r\n"
			if argument == "USER fixture" {
				response = "381 Password required\r\n"
			} else if argument == "PASS fixture" {
				response = "281 Authenticated\r\n"
			}
			_, _ = io.WriteString(conn, response)
		case "GROUP":
			var exists bool
			articles, exists = fixture.groups[argument]
			switch {
			case !exists:
				_, _ = io.WriteString(conn, "411 Group unavailable\r\n")
			case len(articles) == 0:
				_, _ = fmt.Fprintf(conn, "211 0 0 0 %s\r\n", argument)
			default:
				_, _ = fmt.Fprintf(conn, "211 %d %d %d %s\r\n", len(articles), articles[0].Number, articles[len(articles)-1].Number, argument)
			}
		case "OVER":
			var first, last int64
			if _, err := fmt.Sscanf(argument, "%d-%d", &first, &last); err != nil {
				_, _ = io.WriteString(conn, "501 Invalid range\r\n")
				continue
			}
			_, _ = io.WriteString(conn, "224 Overview follows\r\n")
			for _, article := range articles {
				if article.Number >= first && article.Number <= last {
					_, _ = fmt.Fprintf(conn, "%d\t%s\tFixture Poster\t%s\t<%s>\t\t%d\t1\r\n",
						article.Number, article.Subject, article.Date.Format(time.RFC1123Z), article.MessageID, article.Bytes)
				}
			}
			_, _ = io.WriteString(conn, ".\r\n")
		default:
			_, _ = io.WriteString(conn, "500 Fixture does not serve article bodies\r\n")
		}
	}
}
