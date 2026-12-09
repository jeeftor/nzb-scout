package nntp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/config"
)

func TestSparseOverviewAndArticleAvailability(t *testing.T) {
	steps := []exchange{
		{"GROUP alt.binaries.absent", "411 no such group\r\n"},
		{"GROUP alt.binaries.empty", "211 0 1 0 alt.binaries.empty\r\n"},
		{"GROUP alt.binaries.fixture", "211 2 17 20 alt.binaries.fixture\r\n"},
		{"OVER 17-17", "400 unrecognized command\r\n"},
		{"XHDR subject 17-17", "501 not implemented\r\n"},
		{"XOVER 17-17", "423 no articles in range\r\n"},
		{"XOVER 17-20", "224 overview follows\r\n" +
			"17\tFirst fixture\tPoster <poster@example.net>\tMon, 7 Dec 2026 19:00:00 +0100\t<first@example.net>\t\t401\t5\r\n" +
			"20\tSecond fixture\tPoster\tMon, 7 Dec 2026 19:01:00 +0100\t<second@example.net>\t\t423\t6\r\n.\r\n"},
		{"XOVER 18-19", "423 no articles in range\r\n"},
		{"STAT <first@example.net>", "223 0 <first@example.net> exists\r\n"},
		{"STAT <missing@example.net>", "430 missing\r\n"},
		{"STAT <second@example.net>", "480 permission denied with a private server detail\r\n"},
	}
	provider := New(fixture(t, func(conn net.Conn) {
		serve(t, conn, append(authenticated(), steps...))
	}))
	session, err := provider.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if _, _, err := session.Group("alt.binaries.absent"); !errors.Is(err, ErrNoGroup) {
		t.Fatalf("Group returned %v for a missing group", err)
	}
	if first, last, err := session.Group("alt.binaries.empty"); first != 0 || last != 0 || err != nil {
		t.Fatalf("empty Group = (%d, %d, %v)", first, last, err)
	}
	if first, last, err := session.Group("alt.binaries.fixture"); first != 17 || last != 20 || err != nil {
		t.Fatalf("Group = (%d, %d, %v)", first, last, err)
	}
	var rows []Overview
	if err := session.Overview(17, 20, func(row Overview) error {
		rows = append(rows, row)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Number != 17 || rows[1].Number != 20 || rows[0].MessageID != "first@example.net" ||
		rows[0].Bytes != 401 || rows[0].Subject != "First fixture" || rows[0].From != "Poster <poster@example.net>" ||
		rows[0].Date.Format(time.RFC3339) != "2026-12-07T18:00:00Z" {
		t.Fatalf("unexpected overview: %+v", rows)
	}
	if err := session.Overview(18, 19, func(Overview) error {
		return errors.New("empty range produced a record")
	}); err != nil {
		t.Fatal(err)
	}
	if present, err := session.Stat("first@example.net"); !present || err != nil {
		t.Fatalf("present article = (%t, %v)", present, err)
	}
	if present, err := session.Stat("missing@example.net"); present || err != nil {
		t.Fatalf("missing article = (%t, %v)", present, err)
	}
	if present, err := session.Stat("second@example.net"); present || err == nil || strings.Contains(err.Error(), "private server detail") {
		t.Fatalf("unexpected STAT error = (%t, %v)", present, err)
	}
}

func TestOverviewSkipsUnusableMetadataAndAcceptsOmittedTrailingFields(t *testing.T) {
	const date = "Mon, 7 Dec 2026 19:00:00 +0100"
	provider := New(fixture(t, func(conn net.Conn) {
		serve(t, conn, append(authenticated(),
			exchange{"OVER 17-17", "224 overview follows\r\n.\r\n"},
			exchange{"OVER 17-22", "224 overview follows\r\n" +
				"17\tMalformed date\tPoster\tgarbage\t<first@example.net>\t\t401\t5\r\n" +
				"18\tMalformed ID\tPoster\t" + date + "\t<unsafe ID>\t\t423\t6\r\n" +
				"19\r\n" +
				"20\tMissing trailing fields\tPoster\t" + date + "\t<fourth@example.net>\r\n" +
				"21\tBad byte count\tPoster\t" + date + "\t<fifth@example.net>\t\t-1\t7\r\n" +
				"22\tComplete\tPoster\t" + date + "\t<sixth@example.net>\t\t901\t8\r\n.\r\n"}))
	}))
	session, err := provider.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var rows []Overview
	if err := session.Overview(17, 22, func(row Overview) error {
		rows = append(rows, row)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].Number != 20 || rows[0].Bytes != 0 || rows[1].Number != 21 || rows[1].Bytes != 0 || rows[2].Number != 22 || rows[2].Bytes != 901 {
		t.Fatalf("unexpected overview rows: %+v", rows)
	}
}

func TestOverviewRejectsInvalidNumberingAndTruncatedFraming(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		response string
		want     string
	}{
		{"nonnumeric", "invalid\r\n.\r\n", "article number"},
		{"out of range", "16\r\n.\r\n", "article number"},
		{"repeated", "17\r\n17\r\n.\r\n", "article number"},
		{"unordered", "18\r\n17\r\n.\r\n", "article number"},
		{"unterminated", "17\r\n", "could not read"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			provider := New(fixture(t, func(conn net.Conn) {
				serve(t, conn, append(authenticated(),
					exchange{"OVER 17-17", "224 overview follows\r\n.\r\n"},
					exchange{"OVER 17-20", "224 overview follows\r\n" + testCase.response}))
			}))
			session, err := provider.Open(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			err = session.Overview(17, 20, func(Overview) error { return nil })
			if err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("expected %q in overview error, got %v", testCase.want, err)
			}
		})
	}
}

func TestOverviewXHDRFallbackMergesFields(t *testing.T) {
	const date = "Mon, 7 Dec 2026 19:00:00 +0100"
	provider := New(fixture(t, func(conn net.Conn) {
		serve(t, conn, append(authenticated(),
			exchange{"OVER 17-17", "400 unrecognized command\r\n"},
			exchange{"XHDR subject 17-17", "221 subject fields follow\r\n17 First fixture\r\n.\r\n"},
			exchange{"XHDR date 17-17", "430 no such article\r\n"},
			exchange{"XHDR message-id 17-17", "430 no such article\r\n"},
			exchange{"XHDR subject 17-20", "221 subject fields follow\r\n17  First fixture\r\n20 Second fixture\r\n.\r\n"},
			exchange{"XHDR from 17-20", "221 from fields follow\r\n(none)\r\n17 Poster <poster@example.net>\r\n.\r\n"},
			exchange{"XHDR date 17-20", "221 date fields follow\r\n17 " + date + "\r\n20 " + date + "\r\n.\r\n"},
			exchange{"XHDR message-id 17-20", "221 message-id fields follow\r\n17 <first@example.net>\r\n20 <second@example.net>\r\n.\r\n"},
			exchange{"XHDR bytes 17-20", "501 field not served\r\n"},
			exchange{"XHDR subject 18-19", "430 no such article\r\n"},
			exchange{"XHDR from 18-19", "430 no such article\r\n"},
			exchange{"XHDR date 18-19", "430 no such article\r\n"},
			exchange{"XHDR message-id 18-19", "430 no such article\r\n"},
			exchange{"XHDR bytes 18-19", "430 no such article\r\n"},
		))
	}))
	session, err := provider.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var rows []Overview
	if err := session.Overview(17, 20, func(row Overview) error {
		rows = append(rows, row)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Number != 17 || rows[0].Subject != "First fixture" ||
		rows[0].From != "Poster <poster@example.net>" || rows[0].MessageID != "first@example.net" || rows[0].Bytes != 0 ||
		rows[1].Number != 20 || rows[1].From != "" || rows[1].MessageID != "second@example.net" {
		t.Fatalf("unexpected XHDR overview rows: %+v", rows)
	}
	if provider.OverviewMode() != "xhdr" {
		t.Fatalf("overview mode = %q", provider.OverviewMode())
	}
	// The cached method skips detection probes on later ranges.
	if err := session.Overview(18, 19, func(Overview) error {
		return errors.New("empty range produced a record")
	}); err != nil {
		t.Fatal(err)
	}
}

func TestOverviewXHDRMissingRequiredFieldFallsBackToXOVER(t *testing.T) {
	const date = "Mon, 7 Dec 2026 19:00:00 +0100"
	provider := New(fixture(t, func(conn net.Conn) {
		serve(t, conn, append(authenticated(),
			exchange{"OVER 17-17", "400 unrecognized command\r\n"},
			exchange{"XHDR subject 17-17", "221 subject fields follow\r\n17 First fixture\r\n.\r\n"},
			exchange{"XHDR date 17-17", "501 field not served\r\n"},
			exchange{"XOVER 17-17", "224 overview follows\r\n.\r\n"},
			exchange{"XOVER 17-20", "224 overview follows\r\n" +
				"17\tFirst fixture\tPoster\t" + date + "\t<first@example.net>\t\t401\t5\r\n.\r\n"},
		))
	}))
	session, err := provider.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var rows []Overview
	if err := session.Overview(17, 20, func(row Overview) error {
		rows = append(rows, row)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].MessageID != "first@example.net" {
		t.Fatalf("unexpected fallback rows: %+v", rows)
	}
	if provider.OverviewMode() != "xover" {
		t.Fatalf("overview mode = %q", provider.OverviewMode())
	}
}

func TestOverviewBadRequestReportsWhenSocketClosed(t *testing.T) {
	provider := New(fixture(t, func(conn net.Conn) {
		// The fixture closes the connection after the 400, as RFC 3977 requires.
		serve(t, conn, append(authenticated(), exchange{"OVER 17-17", "400 unrecognized command\r\n"}))
	}))
	session, err := provider.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	err = session.Overview(17, 20, func(Overview) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "(400)") {
		t.Fatalf("expected the 400 rejection to surface, got %v", err)
	}
}

func TestOverviewXHDRSpansSubBatches(t *testing.T) {
	const date = "Mon, 7 Dec 2026 19:00:00 +0100"
	fields := func(command, body string) exchange {
		return exchange{command, "221 fields follow\r\n" + body + ".\r\n"}
	}
	provider := New(fixture(t, func(conn net.Conn) {
		serve(t, conn, append(authenticated(),
			exchange{"OVER 1-1", "400 unrecognized command\r\n"},
			exchange{"XHDR subject 1-1", "221 subject fields follow\r\n.\r\n"},
			exchange{"XHDR date 1-1", "430 no such article\r\n"},
			exchange{"XHDR message-id 1-1", "430 no such article\r\n"},
			fields("XHDR subject 1-1024", "500 Subject A\r\n"),
			fields("XHDR from 1-1024", ""),
			fields("XHDR date 1-1024", "500 "+date+"\r\n"),
			fields("XHDR message-id 1-1024", "500 <a@example.net>\r\n"),
			fields("XHDR bytes 1-1024", ""),
			fields("XHDR subject 1025-1100", "1100 Subject B\r\n"),
			fields("XHDR from 1025-1100", ""),
			fields("XHDR date 1025-1100", "1100 "+date+"\r\n"),
			fields("XHDR message-id 1025-1100", "1100 <b@example.net>\r\n"),
			fields("XHDR bytes 1025-1100", ""),
		))
	}))
	session, err := provider.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var rows []Overview
	if err := session.Overview(1, 1100, func(row Overview) error {
		rows = append(rows, row)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Number != 500 || rows[0].Subject != "Subject A" ||
		rows[1].Number != 1100 || rows[1].Subject != "Subject B" {
		t.Fatalf("unexpected sub-batch rows: %+v", rows)
	}
}

func TestOverviewFallsBackWhenProbedMethodRejectsRange(t *testing.T) {
	provider := New(fixture(t, func(conn net.Conn) {
		serve(t, conn, append(authenticated(),
			exchange{"OVER 17-17", "224 overview follows\r\n.\r\n"},
			exchange{"OVER 17-20", "501 range unsupported\r\n"},
			exchange{"XHDR subject 17-17", "500 unknown command\r\n"},
			exchange{"XOVER 17-17", "224 overview follows\r\n.\r\n"},
			exchange{"XOVER 17-20", "224 overview follows\r\n17\tFixture\tPoster\tMon, 7 Dec 2026 19:00:00 +0100\t<fixture@example.net>\r\n.\r\n"},
		))
	}))
	session, err := provider.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var rows []int64
	err = session.Overview(17, 20, func(row Overview) error {
		rows = append(rows, row.Number)
		return nil
	})
	if err != nil || !slices.Equal(rows, []int64{17}) || provider.OverviewMode() != "xover" {
		t.Fatalf("rows = %v, mode = %q, error = %v", rows, provider.OverviewMode(), err)
	}
}

func TestOverviewRangeFallbackDoesNotReplayXHDRRows(t *testing.T) {
	const date = "Mon, 7 Dec 2026 19:00:00 +0100"
	provider := New(fixture(t, func(conn net.Conn) {
		serve(t, conn, append(authenticated(),
			exchange{"OVER 1-1", "500 unknown command\r\n"},
			exchange{"XHDR subject 1-1", "221 fields follow\r\n.\r\n"},
			exchange{"XHDR date 1-1", "221 fields follow\r\n.\r\n"},
			exchange{"XHDR message-id 1-1", "221 fields follow\r\n.\r\n"},
			exchange{"XHDR subject 1-1024", "221 fields follow\r\n1024 First\r\n.\r\n"},
			exchange{"XHDR from 1-1024", "221 fields follow\r\n.\r\n"},
			exchange{"XHDR date 1-1024", "221 fields follow\r\n1024 " + date + "\r\n.\r\n"},
			exchange{"XHDR message-id 1-1024", "221 fields follow\r\n1024 <first@example.net>\r\n.\r\n"},
			exchange{"XHDR bytes 1-1024", "221 fields follow\r\n.\r\n"},
			exchange{"XHDR subject 1025-1100", "501 range unsupported\r\n"},
			exchange{"OVER 1025-1025", "500 unknown command\r\n"},
			exchange{"XOVER 1025-1025", "224 overview follows\r\n.\r\n"},
			exchange{"XOVER 1025-1100", "224 overview follows\r\n1100\tSecond\tPoster\t" + date + "\t<second@example.net>\r\n.\r\n"},
		))
	}))
	session, err := provider.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var rows []int64
	err = session.Overview(1, 1100, func(row Overview) error {
		rows = append(rows, row.Number)
		return nil
	})
	if err != nil || !slices.Equal(rows, []int64{1024, 1100}) {
		t.Fatalf("rows = %v, error = %v", rows, err)
	}
}

func TestOverviewUnsupportedProvider(t *testing.T) {
	provider := New(fixture(t, func(conn net.Conn) {
		serve(t, conn, append(authenticated(),
			exchange{"OVER 17-17", "400 unrecognized command\r\n"},
			exchange{"XHDR subject 17-17", "501 not implemented\r\n"},
			exchange{"XOVER 17-17", "502 command not implemented\r\n"},
		))
	}))
	session, err := provider.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for range 2 {
		err = session.Overview(17, 20, func(Overview) error { return nil })
		if err == nil || !strings.Contains(err.Error(), "does not support") {
			t.Fatalf("expected unsupported overview error, got %v", err)
		}
	}
	if mode := provider.OverviewMode(); mode != "" {
		t.Fatalf("unsupported provider reported mode %q", mode)
	}
}

func TestConnectionLimitAndReadCancellation(t *testing.T) {
	commandReceived := make(chan struct{}, 1)
	provider := New(fixture(t, func(conn net.Conn) {
		reader := serve(t, conn, authenticated())
		line, err := reader.ReadString('\n')
		if errors.Is(err, io.EOF) {
			// A successful provider test only runs the greeting and authentication.
			return
		}
		if err != nil || line != "STAT <fixture@example.net>\r\n" {
			t.Errorf("unexpected command (%q, %v)", line, err)
			return
		}
		commandReceived <- struct{}{}
		// Wait for the client's cancellation to close the underlying socket.
		_, _ = reader.ReadByte()
	}))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	session, err := provider.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if provider.ConnectionLimit() != 1 {
		t.Fatalf("unexpected provider limit: %d", provider.ConnectionLimit())
	}
	waitCtx, cancelWait := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancelWait()
	if err := provider.Test(waitCtx); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "waiting") {
		t.Fatalf("expected connection slot timeout, got %v", err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := session.Stat("fixture@example.net")
		result <- err
	}()
	select {
	case <-commandReceived:
	case <-time.After(time.Second):
		t.Fatal("fixture did not receive STAT")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("STAT returned %v after cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation did not interrupt STAT")
	}
	session.Close()
	if err := provider.Test(t.Context()); err != nil {
		t.Fatalf("provider test after cancellation: %v", err)
	}
}

func TestCommandValidationAndBoundedResponse(t *testing.T) {
	provider := New(fixture(t, func(conn net.Conn) {
		serve(t, conn, append(authenticated(), exchange{"STAT <fixture@example.net>", strings.Repeat("x", lineLimit) + "\r\n"}))
	}))
	session, err := provider.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if _, _, err := session.Group("alt.binaries.fixture\r\nLIST"); err == nil {
		t.Fatal("Group allowed command injection")
	}
	if _, err := session.Stat("fixture@example.net>\r\nLIST"); err == nil {
		t.Fatal("Stat allowed command injection")
	}
	if _, err := session.Stat("fixture@example.net"); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("expected bounded response error, got %v", err)
	}
}

func TestUntrustedTLSRejected(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	addr := server.Listener.Addr().(*net.TCPAddr)
	provider := New(config.Provider{
		Host: addr.IP.String(), Port: addr.Port, TLS: true, Username: "fixture-user", Password: "fixture-password", Connections: 1,
	})
	if err := provider.Test(t.Context()); err == nil || !strings.Contains(err.Error(), "verified NNTP TLS") {
		t.Fatalf("untrusted TLS handshake returned %v", err)
	}
}

type exchange struct {
	command  string
	response string
}

func authenticated() []exchange {
	return []exchange{
		{"", "201 reader ready\r\n"},
		{"AUTHINFO USER fixture-user", "381 send password\r\n"},
		{"AUTHINFO PASS fixture-password", "281 authenticated\r\n"},
	}
}

func fixture(t *testing.T, handler func(net.Conn)) config.Provider {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
				handler(conn)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-exited
		workers.Wait()
	})
	_, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	return config.Provider{Host: "127.0.0.1", Port: port, Username: "fixture-user", Password: "fixture-password", Connections: 1}
}

func serve(t *testing.T, conn net.Conn, exchanges []exchange) *bufio.Reader {
	t.Helper()
	reader := bufio.NewReader(conn)
	for _, item := range exchanges {
		if item.command != "" {
			if got, err := reader.ReadString('\n'); got != item.command+"\r\n" || err != nil {
				t.Errorf("NNTP command = (%q, %v), want %q", got, err, item.command)
				return reader
			}
		}
		if _, err := fmt.Fprint(conn, item.response); err != nil {
			t.Errorf("fixture response: %v", err)
			return reader
		}
	}
	return reader
}

func TestProviderDialTimeoutIsTransient(t *testing.T) {
	old := dialTimeout
	dialTimeout = time.Nanosecond
	defer func() { dialTimeout = old }()
	provider := New(config.Provider{
		Host: "127.0.0.1", Port: 1, Username: "fixture", Password: "fixture", Connections: 1,
	})
	_, err := provider.Open(t.Context())
	if !IsTransient(err) {
		t.Fatalf("a dial timeout should use the caller's retry budget, got %v", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected the dial deadline in the error, got %v", err)
	}
}

func TestDialConnectionErrorKeepsCallerCancellationPermanent(t *testing.T) {
	caller, cancel := context.WithCancel(t.Context())
	cancel()
	err := dialConnectionError(caller, caller, "could not establish an NNTP connection")
	if IsTransient(err) || !errors.Is(err, context.Canceled) {
		t.Fatalf("caller cancellation should stay permanent, got %v", err)
	}
}
