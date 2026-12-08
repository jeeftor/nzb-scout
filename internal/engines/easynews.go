package engines

// Request shapes and set grouping follow nzb-monkey-go's MIT-licensed Easynews
// adapter. Its copyright and license are preserved in NOTICE.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/nzb"
)

const easynewsOrigin = "https://members.easynews.com"

// Easynews searches the authenticated Easynews index and fetches NZBs by set.
type Easynews struct {
	baseURL   string
	userAgent string
	username  string
	password  string
	client    *http.Client
}

// NewEasynews creates an Easynews adapter that sends credentials only to the fixed origin.
func NewEasynews(userAgent, username, password string) *Easynews {
	return &Easynews{
		baseURL:   easynewsOrigin,
		userAgent: userAgent,
		username:  username,
		password:  password,
		client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
}

// Name returns the engine name exposed through the API.
func (*Easynews) Name() string {
	return "easynews"
}

// Validate reports whether a search is possible with the supplied credentials and header.
func (easy *Easynews) Validate(query domain.Query) error {
	if !easy.hasCredentials() {
		return errors.New("Easynews requires account credentials")
	}
	if strings.TrimSpace(query.Header) == "" {
		return errors.New("Easynews requires a header")
	}
	return nil
}

func (easy *Easynews) hasCredentials() bool {
	return easy.username != "" && easy.password != ""
}

type easynewsFile struct {
	ID        string `json:"0"`
	Name      string `json:"10"`
	Extension string `json:"11"`
	Signature string `json:"sig"`
}

type easynewsRow struct {
	easynewsFile
	Poster    string          `json:"7"`
	Set       string          `json:"19"`
	Timestamp json.RawMessage `json:"ts"`
}

// Search returns one result for the first nonempty set in the Easynews result order.
func (easy *Easynews) Search(ctx context.Context, query domain.Query, _ func(int64, int64)) ([]domain.Result, error) {
	if err := easy.Validate(query); err != nil {
		return nil, err
	}
	params := url.Values{
		"fly": {"2"}, "pby": {"1000"}, "pno": {"1"},
		"sS": {"0"}, "st": {"adv"}, "safeO": {"0"}, "sb": {"1"},
		"s1": {"dtime"}, "s1d": {"-"}, "s2": {"nsubject"}, "s2d": {"+"},
		"s3": {"nrfile"}, "s3d": {"+"}, "gps": {query.Header},
	}
	body, err := easy.request(ctx, http.MethodGet, "/2.0/search/solr-search/?"+params.Encode(), "", "application/json", nil, maxSearchSize)
	if err != nil {
		return nil, err
	}
	var response struct {
		Data json.RawMessage `json:"data"`
	}
	var rows []easynewsRow
	if err := json.Unmarshal(body, &response); err != nil || json.Unmarshal(response.Data, &rows) != nil {
		return nil, &domain.EngineFailure{Code: "invalid_response"}
	}

	var first easynewsRow
	var files []easynewsFile
	for _, row := range rows {
		if row.Set == "" {
			continue
		}
		if first.Set == "" {
			first = row
		}
		if row.Set != first.Set {
			continue
		}
		if !row.easynewsFile.valid() {
			return nil, &domain.EngineFailure{Code: "invalid_response"}
		}
		files = append(files, row.easynewsFile)
	}
	if len(files) == 0 {
		return []domain.Result{}, nil
	}
	reference, err := json.Marshal(files)
	if err != nil {
		return nil, errors.New("could not encode the Easynews download reference")
	}
	subject := first.Name
	if subject == "" {
		subject = query.Header
	} else if first.Extension != "" {
		subject += "." + strings.TrimPrefix(first.Extension, ".")
	}
	return []domain.Result{{
		Engines:  []string{easy.Name()},
		Subject:  subject,
		Poster:   first.Poster,
		PostedAt: easynewsPostTime(first.Timestamp),
		Files:    len(files),
		Ref:      string(reference),
	}}, nil
}

func easynewsPostTime(value json.RawMessage) time.Time {
	var seconds int64
	// Keep the date within the RFC 3339 range accepted by Go's JSON encoder.
	if err := json.Unmarshal(value, &seconds); err != nil || seconds <= 0 || seconds > 253402300799 {
		return time.Time{}
	}
	return time.Unix(seconds, 0).UTC()
}

func (file easynewsFile) valid() bool {
	return file.ID != "" && file.Signature != "" &&
		!strings.ContainsRune(file.ID, '|') &&
		strings.IndexFunc(file.ID, unicode.IsControl) < 0 &&
		strings.IndexFunc(file.Signature, unicode.IsControl) < 0
}

// FetchNZB downloads the NZB for the files stored in a result's reference.
func (easy *Easynews) FetchNZB(ctx context.Context, result domain.Result) ([]byte, error) {
	if !easy.hasCredentials() {
		return nil, errors.New("Easynews requires account credentials")
	}
	var files []easynewsFile
	if len(result.Ref) > maxSearchSize || json.Unmarshal([]byte(result.Ref), &files) != nil || len(files) == 0 {
		return nil, errors.New("invalid Easynews download reference")
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("autoNZB", "1"); err != nil {
		return nil, errors.New("could not build Easynews download request")
	}
	for i, file := range files {
		if !file.valid() {
			return nil, errors.New("invalid Easynews download reference")
		}
		key := fmt.Sprintf("%d&sig=%s", i, file.Signature)
		name := base64.RawStdEncoding.EncodeToString([]byte(file.Name))
		extension := base64.RawStdEncoding.EncodeToString([]byte(file.Extension))
		if err := writer.WriteField(key, file.ID+"|"+name+":"+extension); err != nil {
			return nil, errors.New("could not build Easynews download request")
		}
	}
	if err := writer.Close(); err != nil {
		return nil, errors.New("could not build Easynews download request")
	}
	return easy.request(ctx, http.MethodPost, "/2.0/api/dl-nzb", writer.FormDataContentType(), "application/x-nzb", &body, nzb.MaxSize)
}

func (easy *Easynews) request(ctx context.Context, method, path, contentType, accept string, body io.Reader, maxSize int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, method, easy.baseURL+path, body)
	if err != nil {
		return nil, engineHTTPFailure(ctx, err)
	}
	request.SetBasicAuth(easy.username, easy.password)
	request.Header.Set("Accept", accept)
	request.Header.Set("User-Agent", easy.userAgent)
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	return readEngineHTTP(easy.client, request, maxSize)
}
