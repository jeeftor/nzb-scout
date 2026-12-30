package api

import (
	"bytes"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeeftor/nzb-scout/internal/domain"
	"github.com/jeeftor/nzb-scout/internal/engines"
	"github.com/jeeftor/nzb-scout/internal/nzblnk"
	"github.com/jeeftor/nzb-scout/internal/search"
)

var sourcePermalink = regexp.MustCompile(`^https://abook[.]link/d/[1-9][0-9]{0,19}(/[1-9][0-9]{0,19})?$`)

type queryInput struct {
	Header        string   `json:"header"`
	Title         string   `json:"title"`
	Password      string   `json:"password"`
	Groups        []string `json:"groups"`
	Date          string   `json:"date"`
	Engines       []string `json:"engines"`
	FirstHit      *bool    `json:"firstHit"`
	SourceURL     string   `json:"sourceUrl"`
	SourceBoard   string   `json:"sourceBoard"`
	LimitGroups   bool     `json:"limitGroups"`
	DirectWorkers *int     `json:"directWorkers"`
	MaxResults    *int     `json:"maxResults"`
}

type sendInput struct {
	Name     string  `json:"name"`
	Password string  `json:"password"`
	Category *string `json:"category"`
	Priority *int    `json:"priority"`
	Paused   bool    `json:"paused"`
}

func parseJobInput(raw json.RawMessage, defaultFirstHit bool) (domain.Query, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return domain.Query{}, invalidQuery("Send a query or a single NZBLNK link.")
	}
	if value, hasLink := fields["nzblnk"]; hasLink {
		var link string
		if len(fields) != 1 || json.Unmarshal(value, &link) != nil {
			return domain.Query{}, invalidQuery("Send the NZBLNK link by itself.")
		}
		parsed, err := nzblnk.Parse(link)
		if err != nil {
			return domain.Query{}, invalidQuery("Enter a valid NZBLNK with a header.")
		}
		return queryInput{
			Header: parsed.Header, Title: parsed.Title, Password: parsed.Password,
			Groups: parsed.Groups, Date: parsed.Date,
		}.query(defaultFirstHit)
	}
	var input queryInput
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return domain.Query{}, decodingProblem(err)
	}
	return input.query(defaultFirstHit)
}

func parseOneShot(raw string, defaultFirstHit bool) (domain.Query, *search.SendOptions, bool, time.Duration, error) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return domain.Query{}, nil, false, 0, invalidQuery("The search query string is invalid.")
	}
	input := queryInput{
		Header: valueOrAlias(values, "header", "h"), Title: valueOrAlias(values, "title", "t"),
		Password: valueOrAlias(values, "password", "p"), Date: valueOrAlias(values, "date", "d"),
		Groups: values["group"], SourceURL: values.Get("source_url"), SourceBoard: values.Get("source_board"),
	}
	if len(values["source_url"]) > 1 {
		return domain.Query{}, nil, false, 0, invalidQuery("Specify at most one original post URL.")
	}
	if len(values["source_board"]) > 1 {
		return domain.Query{}, nil, false, 0, invalidQuery("Specify at most one original forum board.")
	}
	if !values.Has("group") {
		input.Groups = values["g"]
	}
	if engines := values.Get("engines"); engines != "" {
		input.Engines = strings.Split(engines, ",")
	}
	if values.Has("first_hit") {
		var value bool
		switch values.Get("first_hit") {
		case "true":
			value = true
		case "false":
		default:
			return domain.Query{}, nil, false, 0, invalidQuery("Set first_hit to true or false.")
		}
		input.FirstHit = &value
	}
	if raw, specified := values["direct_workers"]; specified {
		if len(raw) != 1 {
			return domain.Query{}, nil, false, 0, invalidQuery("Specify at most one Direct search worker count.")
		}
		workers, err := strconv.Atoi(raw[0])
		if err != nil {
			return domain.Query{}, nil, false, 0, invalidQuery("Choose one to eight Direct search workers.")
		}
		input.DirectWorkers = &workers
	}
	if raw, specified := values["max_results"]; specified {
		if len(raw) != 1 {
			return domain.Query{}, nil, false, 0, invalidQuery("Specify at most one maximum result count.")
		}
		maxResults, err := strconv.Atoi(raw[0])
		if err != nil {
			return domain.Query{}, nil, false, 0, invalidQuery("Set max_results to a whole number from 1 to 10000.")
		}
		input.MaxResults = &maxResults
	}
	input.LimitGroups, err = flag(values, "limit_groups")
	if err != nil {
		return domain.Query{}, nil, false, 0, err
	}
	query, err := input.query(defaultFirstHit)
	if err != nil {
		return domain.Query{}, nil, false, 0, err
	}
	wait := 60
	if values.Has("wait") {
		wait, err = strconv.Atoi(values.Get("wait"))
		if err != nil || wait < 0 || wait > 300 {
			return domain.Query{}, nil, false, 0, invalidQuery("Set wait to a whole number from 0 to 300 seconds.")
		}
	}
	check, err := flag(values, "check")
	if err != nil {
		return domain.Query{}, nil, false, 0, err
	}
	shouldSend, err := flag(values, "send")
	if err != nil {
		return domain.Query{}, nil, false, 0, err
	}
	paused, err := flag(values, "paused")
	if err != nil {
		return domain.Query{}, nil, false, 0, err
	}
	transfer := sendInput{Paused: paused}
	if values.Has("cat") {
		category := values.Get("cat")
		transfer.Category = &category
	}
	if values.Has("priority") {
		priority, err := strconv.Atoi(values.Get("priority"))
		if err != nil {
			return domain.Query{}, nil, false, 0, invalidQuery("Choose a valid SABnzbd priority.")
		}
		transfer.Priority = &priority
	}
	options, err := transfer.options()
	if err != nil {
		return domain.Query{}, nil, false, 0, err
	}
	if !shouldSend {
		return query, nil, check, time.Duration(wait) * time.Second, nil
	}
	return query, &options, check, time.Duration(wait) * time.Second, nil
}

func valueOrAlias(values url.Values, name, alias string) string {
	if values.Has(name) {
		return values.Get(name)
	}
	return values.Get(alias)
}

func flag(values url.Values, name string) (bool, error) {
	items := values[name]
	if len(items) == 0 || (len(items) == 1 && items[0] == "0") {
		return false, nil
	}
	if len(items) == 1 && items[0] == "1" {
		return true, nil
	}
	return false, invalidQuery("Set " + name + " to 0 or 1.")
}

func (input queryInput) query(defaultFirstHit bool) (domain.Query, error) {
	input.Header, input.Title = strings.TrimSpace(input.Header), strings.TrimSpace(input.Title)
	if input.Header == "" || !validInput(input.Header, 512) {
		return domain.Query{}, invalidQuery("Enter a valid header up to 512 bytes long.")
	}
	if !validInput(input.Title, 512) || !validInput(input.Password, 512) {
		return domain.Query{}, invalidQuery("Enter a valid title and archive password up to 512 bytes long.")
	}
	if !validDate(input.Date) {
		return domain.Query{}, invalidQuery("Enter a valid post date or omit it.")
	}
	if input.SourceURL != "" && !sourcePermalink.MatchString(input.SourceURL) {
		return domain.Query{}, invalidQuery("Use a canonical HTTPS abook.link discussion or post URL.")
	}
	if input.SourceBoard != "" && (input.SourceURL == "" || !domain.ValidSourceBoard(input.SourceBoard)) {
		return domain.Query{}, invalidQuery("Use an abook.link board slug with its original post URL.")
	}
	if len(input.Groups) > 32 {
		return domain.Query{}, invalidQuery("Specify at most 32 newsgroups.")
	}
	groups := make([]string, 0, len(input.Groups))
	seen := make(map[string]bool)
	for _, group := range input.Groups {
		group = strings.TrimSpace(group)
		if group == "" || !validInput(group, 255) || strings.ContainsFunc(group, unicode.IsSpace) {
			return domain.Query{}, invalidQuery("Enter valid newsgroup names.")
		}
		if !seen[group] {
			groups = append(groups, group)
			seen[group] = true
		}
	}
	for i, name := range input.Engines {
		name = strings.TrimSpace(name)
		switch {
		case name == "nzbindex", name == "binsearch", name == "nzbking", name == "easynews", name == "directsearch",
			syncedEngineName(name):
			input.Engines[i] = name
		default:
			return domain.Query{}, invalidQuery("Select a known search engine.")
		}
	}
	if input.Title == "" {
		input.Title = input.Header
	}
	if input.FirstHit != nil {
		defaultFirstHit = *input.FirstHit
	}
	workers := 0
	if input.DirectWorkers != nil {
		workers = *input.DirectWorkers
		if workers < 1 || workers > domain.MaxDirectWorkers {
			return domain.Query{}, invalidQuery("Choose one to eight Direct search workers.")
		}
	}
	maxResults := 0
	if input.MaxResults != nil {
		maxResults = *input.MaxResults
		if maxResults < 1 || maxResults > domain.MaxSearchResults {
			return domain.Query{}, invalidQuery("Set max_results to a whole number from 1 to 10000.")
		}
	}
	return domain.Query{
		DirectWorkers: workers,
		MaxResults:    maxResults,
		Header:        input.Header, Title: input.Title, Password: input.Password, Groups: groups,
		Date: input.Date, Engines: input.Engines, FirstHit: defaultFirstHit, LimitGroups: input.LimitGroups,
		SourceURL: input.SourceURL, SourceBoard: input.SourceBoard,
	}, nil
}

func (input sendInput) options() (search.SendOptions, error) {
	if !validInput(input.Name, 512) || !validInput(input.Password, 512) || (input.Category != nil && !validInput(*input.Category, 128)) {
		return search.SendOptions{}, invalidQuery("Enter a valid name, password, and category.")
	}
	if input.Priority != nil {
		switch *input.Priority {
		case -100, -2, -1, 0, 1, 2:
		default:
			return search.SendOptions{}, invalidQuery("Choose a valid SABnzbd priority.")
		}
	}
	return search.SendOptions{
		Name: strings.TrimSpace(input.Name), Password: input.Password, Category: input.Category, Priority: input.Priority, Paused: input.Paused,
	}, nil
}

func validInput(value string, max int) bool {
	return len(value) <= max && utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl)
}

func validDate(value string) bool {
	if value == "" {
		return true
	}
	if len(value) > 32 {
		return false
	}
	for _, layout := range []string{time.DateOnly, time.RFC3339, "02.01.2006"} {
		if _, err := time.Parse(layout, value); err == nil {
			return true
		}
	}
	_, err := strconv.ParseUint(value, 10, 32)
	return err == nil
}

func invalidQuery(message string) *domain.Problem {
	return &domain.Problem{Code: "invalid_query", Message: message}
}

// syncedEngineName accepts the names of engines synced from Prowlarr. An indexer
// that no longer exists is simply not searched.
func syncedEngineName(name string) bool {
	indexer, ok := strings.CutPrefix(name, engines.ProwlarrPrefix)
	return ok && indexer != "" && validInput(name, 128) && !strings.ContainsAny(indexer, ", ")
}
