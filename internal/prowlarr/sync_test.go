package prowlarr

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/engines"
	"github.com/jeeftor/nzb-scout/internal/search"
)

type target struct{ names []string }

func (t *target) SetSyncedEngines(registrations []search.Registration) {
	t.names = nil
	for _, registration := range registrations {
		t.names = append(t.names, registration.Engine.Name())
	}
}

func TestSyncFollowsProwlarrAndKeepsEnginesOnFailure(t *testing.T) {
	var reply atomic.Value
	reply.Store(`[{"id":1,"name":"One","enable":true,"protocol":"usenet"}]`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		body := reply.Load().(string)
		if body == "" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		io.WriteString(w, body)
	}))
	defer server.Close()
	client, err := engines.NewProwlarr(server.URL, "key", "test")
	if err != nil {
		t.Fatal(err)
	}
	engineList := &target{}
	syncer := &Syncer{Client: client, Target: engineList, Timeout: time.Second, Interval: time.Hour, Logger: slog.New(slog.DiscardHandler)}
	for _, step := range []struct {
		reply string
		want  int
		fails bool
	}{
		{reply.Load().(string), 1, false},
		{"", 1, true},
		{`[]`, 0, false},
	} {
		reply.Store(step.reply)
		_, err := syncer.Sync(t.Context())
		if (err != nil) != step.fails || len(engineList.names) != step.want {
			t.Fatalf("reply %q: engines = %q, %v", step.reply, engineList.names, err)
		}
	}
}
