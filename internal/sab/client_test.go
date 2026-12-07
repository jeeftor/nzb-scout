package sab

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	fixtureKey      = "fixture key /"
	fixturePassword = "fixture archive password"
	fixtureNZB      = `<nzb><file subject="Example title"/></nzb>`
)

func TestSendUploadsOneMultipartNZB(t *testing.T) {
	for _, password := range []string{"", fixturePassword} {
		name := "without_password"
		if password != "" {
			name = "with_password"
		}
		t.Run(name, func(t *testing.T) {
			var uploads atomic.Int32
			client := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
				uploads.Add(1)
				query := r.URL.Query()
				if r.Method != http.MethodPost || query.Get("output") != "json" || query.Get("apikey") != fixtureKey || query.Has("password") {
					t.Error("unexpected request method or query parameters")
				}
				if err := r.ParseMultipartForm(1024); err != nil {
					t.Errorf("parse multipart form: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				defer r.MultipartForm.RemoveAll()
				expected := map[string][]string{
					"mode": {"addfile"}, "nzbname": {"Example title"}, "priority": {"-2"}, "cat": {"test"},
				}
				if password != "" {
					expected["password"] = []string{password}
				}
				if !reflect.DeepEqual(r.MultipartForm.Value, expected) {
					t.Error("form did not include the expected fields")
				}
				file, header, err := r.FormFile("name")
				if err != nil {
					t.Errorf("read NZB upload: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				defer file.Close()
				content, err := io.ReadAll(file)
				if err != nil || string(content) != fixtureNZB || header.Filename != "Example title.nzb" {
					t.Errorf("unexpected NZB upload: filename=%q, error=%v", header.Filename, err)
				}
				if len(r.MultipartForm.File["name"]) != 1 || len(r.MultipartForm.File) != 1 {
					t.Error("expected a single NZB file")
				}
				io.WriteString(w, `{"status":true,"nzo_ids":["nzo-a","nzo-b"]}`)
			})
			id, err := client.Send(t.Context(), []byte(fixtureNZB), SendOptions{
				Name: "Example title", Password: password, Category: "test", Priority: -2,
			})
			if err != nil || id != "nzo-a" || uploads.Load() != 1 {
				t.Fatalf("send = %q, %v, uploads = %d", id, err, uploads.Load())
			}
		})
	}
}

func TestSendResponseClassification(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		code   string
	}{
		{"SAB rejection", http.StatusOK, `{"status":false,"error":"Rejected by fixture"}`, CodeRejected},
		{"HTTP rejection", http.StatusUnauthorized, `{}`, CodeRejected},
		{"upstream error", http.StatusBadGateway, `{"status":false}`, CodeSendUnknown},
		{"malformed response", http.StatusOK, `{"status":`, CodeSendUnknown},
		{"missing ID", http.StatusOK, `{"status":true,"nzo_ids":[]}`, CodeSendUnknown},
		{"blank ID", http.StatusOK, `{"status":true,"nzo_ids":[" "]}`, CodeSendUnknown},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var attempts atomic.Int32
			client := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				io.Copy(io.Discard, r.Body)
				w.WriteHeader(test.status)
				io.WriteString(w, test.body)
			})
			id, err := client.Send(t.Context(), []byte(fixtureNZB), SendOptions{Name: "Example title"})
			requireCode(t, err, test.code)
			if id != "" || attempts.Load() != 1 {
				t.Fatalf("send = %q, attempts = %d", id, attempts.Load())
			}
		})
	}
}

func TestSendRedactsRejectionDetails(t *testing.T) {
	client := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		fmt.Fprintf(w, `{"status":false,"error":%q}`, "Invalid category for "+fixturePassword+" with key "+url.QueryEscape(fixtureKey))
	})
	_, err := client.Send(t.Context(), []byte(fixtureNZB), SendOptions{Name: "Example title", Password: fixturePassword})
	requireCode(t, err, CodeRejected)
	if detail := err.Error(); !strings.Contains(detail, "Invalid category") || strings.Contains(detail, fixturePassword) ||
		strings.Contains(detail, fixtureKey) || strings.Contains(detail, url.QueryEscape(fixtureKey)) {
		t.Error("rejection must keep useful upstream detail and remove credential values")
	}
}

func TestSendDoesNotFollowRedirects(t *testing.T) {
	var redirected atomic.Bool
	redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(redirectTarget.Close)
	client := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		http.Redirect(w, r, redirectTarget.URL, http.StatusSeeOther)
	})
	_, err := client.Send(t.Context(), []byte(fixtureNZB), SendOptions{Name: "Example title"})
	requireCode(t, err, CodeSendUnknown)
	if redirected.Load() {
		t.Error("the SABnzbd redirect must not receive the request")
	}
}

func TestSendCanceledAfterUploadIsUnknown(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		cancel()
		<-r.Context().Done()
	})
	_, err := client.Send(ctx, []byte(fixtureNZB), SendOptions{Name: "Example title"})
	requireCode(t, err, CodeSendUnknown)
}

func TestMissingKeyAndDisconnectedSend(t *testing.T) {
	client, err := New("http://localhost:1/sabnzbd", "", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Send(t.Context(), nil, SendOptions{})
	requireCode(t, err, CodeNotConfigured)
	_, err = client.Categories(t.Context())
	requireCode(t, err, CodeNotConfigured)
	_, err = client.Status(t.Context(), "nzo-a")
	requireCode(t, err, CodeNotConfigured)

	client, err = New("http://localhost:1/sabnzbd", fixtureKey, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = client.Send(ctx, nil, SendOptions{})
	requireCode(t, err, CodeUnreachable)
	if strings.Contains(err.Error(), fixtureKey) {
		t.Error("connection errors must not contain API keys")
	}
}

func TestCategoriesCacheCopiesResults(t *testing.T) {
	var requests atomic.Int32
	client := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if q := r.URL.Query(); r.Method != http.MethodGet || q.Get("mode") != "get_cats" || q.Get("apikey") != fixtureKey {
			t.Error("unexpected categories request")
		}
		io.WriteString(w, `{"categories":["*","test"]}`)
	})
	first, err := client.Categories(t.Context())
	if err != nil || !slices.Equal(first, []string{"*", "test"}) {
		t.Fatalf("first categories = %v, %v", first, err)
	}
	first[0] = "mutated"
	second, err := client.Categories(t.Context())
	if err != nil || !slices.Equal(second, []string{"*", "test"}) || requests.Load() != 1 {
		t.Fatalf("cached categories = %v, %v, requests = %d", second, err, requests.Load())
	}
}

func TestStatusChecksQueueThenHistory(t *testing.T) {
	var historyRequests atomic.Int32
	client := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		switch query.Get("mode") {
		case "queue":
			io.WriteString(w, `{"queue":{"slots":[{"nzo_id":"nzo-active","status":"Fetching","percentage":"17.5","timeleft":"0:02:34","sizeleft":"1 GB"},{"nzo_id":"nzo-paused","status":"Paused","percentage":30}]}}`)
		case "history":
			historyRequests.Add(1)
			io.WriteString(w, `{"history":{"slots":[{"nzo_id":"nzo-done","status":"Completed"},{"nzo_id":"nzo-failed","status":"Failed"}]}}`)
		default:
			t.Error("unexpected status request mode")
		}
		if query.Get("nzo_ids") == "" || query.Get("apikey") != fixtureKey {
			t.Error("status requests must target the ID and authenticate")
		}
	})
	wants := []struct {
		id      string
		status  Status
		history int32
	}{
		{"nzo-active", Status{Status: "downloading", Percent: 17.5, ETA: "0:02:34", SizeLeft: "1 GB"}, 0},
		{"nzo-paused", Status{Status: "paused", Percent: 30}, 0},
		{"nzo-done", Status{Status: "completed", Percent: 100}, 1},
		{"nzo-failed", Status{Status: "failed"}, 2},
		{"nzo-unknown", Status{Status: "unknown"}, 3},
	}
	for _, want := range wants {
		status, err := client.Status(t.Context(), want.id)
		if err != nil || status != want.status || historyRequests.Load() != want.history {
			t.Fatalf("status %s = %+v, %v, history requests = %d", want.id, status, err, historyRequests.Load())
		}
	}
}

func fixtureClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/fixture/sabnzbd/api" {
			t.Errorf("expected proxy API path, got %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	client, err := New(server.URL+"/fixture/sabnzbd/", fixtureKey, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	var sabError *Error
	if !errors.As(err, &sabError) || sabError.Code != code {
		t.Fatalf("expected SABnzbd code %s, got %v", code, err)
	}
}
