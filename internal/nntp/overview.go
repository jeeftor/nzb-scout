package nntp

import (
	"errors"
	"fmt"
	"net/mail"
	"strconv"
	"strings"
	"time"
)

// Overview holds article metadata returned by an NNTP overview command.
type Overview struct {
	Number    int64
	Subject   string
	From      string
	MessageID string
	Date      time.Time
	Bytes     int64
}

// Overview streams records with usable dates and message IDs in the inclusive range.
// The visitor may stop a scan by returning an error. The session then closes.
func (s *Session) Overview(first, last int64, visit func(Overview) error) error {
	if first <= 0 || last < first {
		return errors.New("invalid NNTP overview range")
	}
	if visit == nil {
		return errors.New("NNTP overview requires a visitor")
	}
	code, err := s.requestOverview(fmt.Sprintf("%d-%d", first, last))
	if err != nil {
		return err
	}
	switch code {
	case 420, 423:
		return nil
	case 224:
	default:
		return unexpected("overview", code)
	}
	previous := first - 1
	for {
		line, err := s.readLine()
		if err != nil {
			s.Close()
			return err
		}
		if line == "." {
			return nil
		}
		fields := strings.SplitN(line, "\t", 8)
		number, err := strconv.ParseUint(fields[0], 10, 63)
		if err != nil || int64(number) <= previous || int64(number) > last {
			s.Close()
			return errors.New("invalid NNTP overview article number")
		}
		previous = int64(number)
		// RFC 3977 allows empty fields and omitted trailing tabs. A bad header
		// does not invalidate the other articles in the overview response.
		item, ok := parseOverview(previous, fields)
		if !ok {
			continue
		}
		if err := visit(item); err != nil {
			s.Close()
			return err
		}
	}
}

func (s *Session) requestOverview(articleRange string) (int, error) {
	if !s.xover {
		code, _, err := s.command("OVER " + articleRange)
		if err != nil || (code != 500 && code != 501) {
			return code, err
		}
		s.xover = true
	}
	code, _, err := s.command("XOVER " + articleRange)
	return code, err
}

func parseOverview(number int64, fields []string) (Overview, bool) {
	if len(fields) < 5 {
		return Overview{}, false
	}
	date, err := mail.ParseDate(fields[3])
	if err != nil {
		return Overview{}, false
	}
	id := fields[4]
	if strings.HasPrefix(id, "<") && strings.HasSuffix(id, ">") {
		id = id[1 : len(id)-1]
	}
	if !validMessageID(id) {
		return Overview{}, false
	}
	var size int64
	if len(fields) > 6 {
		if bytes, err := strconv.ParseUint(fields[6], 10, 63); err == nil {
			size = int64(bytes)
		}
	}
	return Overview{
		Number: number, Subject: fields[1], From: fields[2], Date: date.UTC(), MessageID: id, Bytes: size,
	}, true
}
