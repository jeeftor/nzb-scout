package sab

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestServersReturnsConnectionDetailsOnly(t *testing.T) {
	client := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.Method != http.MethodGet || query.Get("mode") != "get_config" || query.Get("section") != "servers" || query.Get("output") != "json" || query.Get("apikey") != fixtureKey {
			t.Error("unexpected server discovery request")
		}
		_, _ = io.WriteString(w, `{"config":{"servers":[
{"name":"news.example.test","host":"news.example.test","port":563,"ssl":1,"connections":8,"username":"fixture-user","password":"fixture-password","notes":"fixture-note"},
{"name":"backup","host":"backup.example.test","port":"119","ssl":false,"connections":"3"},
{"name":"ipv6","host":"[2001:db8::1]","port":563,"ssl":"true","connections":4},
{"name":"unused","host":"unused.example.test","port":119,"ssl":0,"connections":0},
{"name":"invalid-host","host":"nntp://fixture-user:fixture-password@news.example.test","port":563,"ssl":1,"connections":8}
]}}`)
	})
	got, err := client.Servers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []ServerInfo{
		{Name: "news.example.test", Host: "news.example.test", Port: 563, TLS: true, Connections: 8},
		{Name: "backup", Host: "backup.example.test", Port: 119, TLS: false, Connections: 3},
		{Name: "ipv6", Host: "[2001:db8::1]", Port: 563, TLS: true, Connections: 4},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("servers = %#v, want %#v", got, want)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "fixture-") || strings.Contains(string(data), "username") || strings.Contains(string(data), "password") {
		t.Fatal("server response exposed upstream credentials or unrelated fields")
	}
}

func TestServersEmptyConfig(t *testing.T) {
	for _, body := range []string{`{"config":{}}`, `{"config":{"servers":[]}}`} {
		client := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, body)
		})
		servers, err := client.Servers(t.Context())
		if err != nil || servers == nil || len(servers) != 0 {
			t.Fatalf("empty config returned %#v, %v", servers, err)
		}
	}
}

func TestServersSanitizesUpstreamFailures(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		code   string
	}{
		{"refused", http.StatusOK, `{"status":false,"error":"echoed fixture-password"}`, CodeRejected},
		{"denied", http.StatusForbidden, `{"error":"echoed fixture-password"}`, CodeRejected},
		{"bad response", http.StatusOK, `{"config":{"servers":"fixture-password"}}`, CodeUnreachable},
		{"missing config", http.StatusOK, `{"status":true}`, CodeUnreachable},
		{"oversized", http.StatusOK, strings.Repeat(" ", maxResponseBytes+1), CodeUnreachable},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(test.status)
				_, _ = io.WriteString(w, test.body)
			})
			servers, err := client.Servers(t.Context())
			requireCode(t, err, test.code)
			if servers != nil || strings.Contains(err.Error(), "fixture-password") || strings.Contains(err.Error(), fixtureKey) {
				t.Fatal("unexpected server data or credential exposure after discovery failure")
			}
		})
	}
	client, err := New("http://localhost:1", "", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Servers(t.Context())
	requireCode(t, err, CodeNotConfigured)
}
