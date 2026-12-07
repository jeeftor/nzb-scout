// Package nzblnk converts between NZBLNK URIs and search queries.
package nzblnk

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

const scheme = "nzblnk"

// Parse accepts canonical and legacy NZBLNK schemes and retains group order.
// Errors omit the original link because it may contain an archive password.
func Parse(link string) (domain.Query, error) {
	protocol, rawQuery, ok := strings.Cut(link, ":")
	if !ok || len(protocol) != len(scheme) || !strings.EqualFold(protocol, scheme) {
		return domain.Query{}, errors.New("Enter an NZBLNK link.")
	}
	rawQuery, ok = strings.CutPrefix(strings.TrimPrefix(rawQuery, "//"), "?")
	if !ok || strings.ContainsRune(rawQuery, '#') {
		return domain.Query{}, errors.New("Enter a valid NZBLNK query.")
	}
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return domain.Query{}, errors.New("Enter a valid NZBLNK query.")
	}
	header := values.Get("h")
	if strings.TrimSpace(header) == "" {
		return domain.Query{}, errors.New("Include a header in the NZBLNK link.")
	}
	date := values.Get("d")
	if date != "" && !validDate(date) {
		return domain.Query{}, errors.New("Use DD.MM.YYYY or Unix seconds for the NZBLNK date.")
	}
	return domain.Query{
		Header:   header,
		Title:    titleOrHeader(values.Get("t"), header),
		Password: values.Get("p"),
		Groups:   values["g"],
		Date:     date,
	}, nil
}

// Format returns a canonical NZBLNK URI for the link fields of a query.
func Format(query domain.Query) string {
	values := url.Values{"h": {query.Header}, "t": {titleOrHeader(query.Title, query.Header)}}
	if query.Password != "" {
		values.Set("p", query.Password)
	}
	if query.Date != "" {
		values.Set("d", query.Date)
	}
	for _, group := range query.Groups {
		values.Add("g", group)
	}
	return scheme + ":?" + values.Encode()
}

func validDate(date string) bool {
	if _, err := time.Parse("02.01.2006", date); err == nil {
		return true
	}
	_, err := strconv.ParseUint(date, 10, 32)
	return err == nil
}

func titleOrHeader(title, header string) string {
	if strings.TrimSpace(title) == "" {
		return header
	}
	return title
}
