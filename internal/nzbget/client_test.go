package nzbget

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeeftor/nzb-scout/internal/download"
)

const (
	fixtureUser     = "fixture user"
	fixtureSecret   = "fixture control secret /"
	fixturePassword = "fixture archive password"
	fixtureNZB      = `<nzb><file subject="Example title"/></nzb>`
)

type call struct {
	Method string `json:"method"`
	Params []any  `json:"params"`
}

// fixtureClient serves JSON-RPC and fails the test if a credential reaches the URL.
func fixtureClient(t *testing.T, handle func(http.ResponseWriter, call)) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != fixtureUser || password != fixtureSecret {
			t.Error("request did not use basic authentication")
		}
		if r.Method != http.MethodPost || r.URL.Path != "/proxy/jsonrpc" || r.URL.RawQuery != "" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		var request call
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
		}
		handle(w, request)
	}))
	t.Cleanup(server.Close)
	client, err := New(server.URL+"/proxy", fixtureUser, fixtureSecret, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestSendPassesPositionalParameters(t *testing.T) {
	tests := []struct {
		name     string
		priority int
		password string
		want     float64
		paused   bool
	}{
		{"default", -100, "", 0, false},
		{"paused with password", -2, fixturePassword, 0, true},
		{"low", -1, "", -50, false},
		{"high", 1, "", 50, false},
		{"force", 2, "", 900, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := fixtureClient(t, func(w http.ResponseWriter, request call) {
				parameters := []any{}
				if test.password != "" {
					parameters = append(parameters, map[string]any{"Name": "*Unpack:Password", "Value": test.password})
				}
				want := []any{
					"Example title.nzb", base64.StdEncoding.EncodeToString([]byte(fixtureNZB)), "books",
					test.want, false, test.paused, "", float64(0), "SCORE", false, parameters,
				}
				if request.Method != "append" || !reflect.DeepEqual(request.Params, want) {
					t.Errorf("append = %#v", request.Params)
				}
				io.WriteString(w, `{"version":"1.1","result":42}`)
			})
			id, err := client.Send(t.Context(), []byte(fixtureNZB), download.SendOptions{
				Name: "Example title", Category: "books", Priority: test.priority, Password: test.password,
			})
			if err != nil || id != "42" {
				t.Fatalf("send = %q, %v", id, err)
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
		{"not added", http.StatusOK, `{"result":0}`, download.CodeRejected},
		{"RPC error", http.StatusOK, `{"error":{"message":"bad ` + fixturePassword + `"}}`, download.CodeRejected},
		{"HTTP rejection", http.StatusUnauthorized, ``, download.CodeRejected},
		{"upstream error", http.StatusBadGateway, ``, download.CodeSendUnknown},
		{"malformed response", http.StatusOK, `{"result":`, download.CodeSendUnknown},
		{"unexpected result", http.StatusOK, `{"result":"yes"}`, download.CodeSendUnknown},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var uploads atomic.Int32
			client := fixtureClient(t, func(w http.ResponseWriter, _ call) {
				uploads.Add(1)
				w.WriteHeader(test.status)
				io.WriteString(w, test.body)
			})
			_, err := client.Send(t.Context(), []byte(fixtureNZB), download.SendOptions{Name: "Example", Password: fixturePassword})
			var failure *download.Error
			if !errors.As(err, &failure) || failure.Code != test.code || uploads.Load() != 1 {
				t.Fatalf("error = %v, uploads = %d", err, uploads.Load())
			}
			if strings.Contains(failure.Message, fixturePassword) || strings.Contains(failure.Message, fixtureSecret) {
				t.Error("error message leaked a secret")
			}
		})
	}
}

func TestCategoriesKeepsOnlyNamesInConfiguredOrder(t *testing.T) {
	var reads atomic.Int32
	client := fixtureClient(t, func(w http.ResponseWriter, request call) {
		reads.Add(1)
		if request.Method != "config" {
			t.Errorf("method = %q", request.Method)
		}
		io.WriteString(w, `{"result":[{"Name":"ControlPassword","Value":"x"},{"Name":"Category10.Name","Value":"tv"},
			{"Name":"Category2.Name","Value":"books"},{"Name":"Category2.DestDir","Value":"/x"},{"Name":"Category3.Name","Value":""}]}`)
	})
	for range 2 {
		categories, err := client.Categories(t.Context())
		if err != nil || !slices.Equal(categories, []string{"books", "tv"}) {
			t.Fatalf("categories = %q, %v", categories, err)
		}
	}
	if reads.Load() != 1 {
		t.Errorf("config reads = %d, want one cached read", reads.Load())
	}
}

func TestStatus(t *testing.T) {
	queue := `{"result":[{"NZBID":1,"Status":"DOWNLOADING","FileSizeMB":4096,"RemainingSizeMB":2048},
		{"NZBID":2,"Status":"PAUSED","FileSizeMB":10,"RemainingSizeMB":10},{"NZBID":3,"Status":"UNPACKING","FileSizeMB":10},
		{"NZBID":4,"Status":"QUEUED","FileSizeMB":10,"RemainingSizeMB":10}]}`
	history := `{"result":[{"NZBID":5,"Status":"SUCCESS/UNPACK"},{"NZBID":6,"Status":"FAILURE/PAR"},
		{"NZBID":7,"Status":"WARNING/PASSWORD"},{"NZBID":8,"Status":"WARNING/SCRIPT"},{"NZBID":9,"Status":"DELETED/DUPE"}]}`
	client := fixtureClient(t, func(w http.ResponseWriter, request call) {
		switch request.Method {
		case "listgroups":
			io.WriteString(w, queue)
		case "history":
			io.WriteString(w, history)
		case "status":
			io.WriteString(w, `{"result":{"DownloadRate":1048576}}`)
		}
	})
	want := map[string]download.Status{
		"1": {Status: "downloading", Percent: 50, ETA: "0:34:08", SizeLeft: "2.0 GB"},
		"2": {Status: "paused", SizeLeft: "10 MB"},
		"3": {Status: "downloading", Percent: 100},
		"4": {Status: "queued", SizeLeft: "10 MB"},
		"5": {Status: "completed", Percent: 100},
		"6": {Status: "failed"}, "7": {Status: "failed"},
		"8": {Status: "completed", Percent: 100},
		"9": {Status: "failed"}, "10": {Status: "unknown"},
		"SABnzbd_nzo_other": {Status: "unknown"},
	}
	for id, expected := range want {
		if status, err := client.Status(t.Context(), id); err != nil || status != expected {
			t.Errorf("status(%s) = %#v, %v", id, status, err)
		}
	}
}

func TestCheckVersionSendsNoCredentials(t *testing.T) {
	for name, test := range map[string]struct {
		realm string
		ok    bool
	}{"NZBGet": {`Basic realm="NZBGet"`, true}, "other service": {`Basic realm="router"`, false}} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "" {
					t.Error("probe sent credentials")
				}
				w.Header().Set("WWW-Authenticate", test.realm)
				w.WriteHeader(http.StatusUnauthorized)
			}))
			defer server.Close()
			client, err := New(server.URL, fixtureUser, fixtureSecret, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if err := client.CheckVersion(t.Context()); (err == nil) != test.ok {
				t.Errorf("check = %v", err)
			}
		})
	}
}

func TestMissingPasswordAndInvalidAddresses(t *testing.T) {
	client, err := New("http://nzbget:6789", "nzbget", "", time.Second)
	if err != nil || client.Configured() {
		t.Fatalf("client = %v, %v", client.Configured(), err)
	}
	_, err = client.Categories(t.Context())
	var failure *download.Error
	if !errors.As(err, &failure) || failure.Code != download.CodeNotConfigured {
		t.Fatalf("error = %v", err)
	}
	for _, address := range []string{"", "ftp://host", "http://user:pass@host", "http://host?x=1"} {
		if _, err := New(address, "u", "p", time.Second); err == nil {
			t.Errorf("accepted %q", address)
		}
	}
}
