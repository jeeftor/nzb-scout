// Package nzb validates, normalizes, and caches Usenet download descriptors.
package nzb

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// MaxSize is the maximum number of bytes accepted for an NZB.
const MaxSize = 64 << 20

const (
	namespace      = "http://www.newzbin.com/DTD/2003/nzb"
	namespaceHTTPS = "https://www.newzbin.com/DTD/2003/nzb"
)

// ErrGroupMismatch means an NZB file declares none of the required groups.
var ErrGroupMismatch = errors.New("NZB file is outside the selected newsgroups")

var par2Volume = regexp.MustCompile(`\.vol[0-9]+[+-][0-9]+\.par2$`)

type document struct {
	XMLName xml.Name
	Head    *head  `xml:"head,omitempty"`
	Files   []file `xml:"file"`
}

type head struct {
	Meta []metadata `xml:"meta"`
}

type metadata struct {
	Type  string `xml:"type,attr"`
	Value string `xml:",chardata"`
}

type file struct {
	Poster   string    `xml:"poster,attr,omitempty"`
	Date     string    `xml:"date,attr,omitempty"`
	Subject  string    `xml:"subject,attr"`
	Groups   []string  `xml:"groups>group"`
	Segments []segment `xml:"segments>segment"`

	sortName  string
	par2Index bool
}

type segment struct {
	Number int    `xml:"number,attr"`
	Bytes  *int64 `xml:"bytes,attr,omitempty"`
	ID     string `xml:",chardata"`
}

// Normalized contains the serialized NZB, its byte and article hashes, and any archive password.
type Normalized struct {
	Bytes      []byte
	SHA256     string
	MsgsetHash string
	Password   string
}

// Normalize produces a usable NZB with the job's title and optional password.
// If groups are supplied, each file must list at least one of those groups.
func Normalize(raw []byte, title, password string, groups ...string) (Normalized, error) {
	doc, err := parse(raw, groups...)
	if err != nil {
		return Normalized{}, err
	}
	if !validXMLText(title) || !validXMLText(password) {
		return Normalized{}, errors.New("NZB title or password contains invalid XML characters")
	}
	doc.setMeta("title", title)
	doc.setMeta("password", password)

	messageIDs := make(map[string]struct{})
	for i := range doc.Files {
		entry := &doc.Files[i]
		entry.sortName = strings.ToLower(filename(entry.Subject))
		entry.par2Index = isPar2Index(entry.sortName)
		seen := make(map[string]struct{}, len(entry.Segments))
		segments := entry.Segments[:0]
		for _, part := range entry.Segments {
			part.ID = strings.TrimSpace(part.ID)
			if strings.HasPrefix(part.ID, "<") && strings.HasSuffix(part.ID, ">") {
				part.ID = strings.TrimSpace(part.ID[1 : len(part.ID)-1])
			}
			if part.Number < 1 || part.ID == "" || strings.ContainsAny(part.ID, "<> \t\r\n") || (part.Bytes != nil && *part.Bytes < 0) {
				return Normalized{}, errors.New("NZB contains an invalid article segment")
			}
			if _, exists := seen[part.ID]; exists {
				continue
			}
			seen[part.ID] = struct{}{}
			messageIDs[part.ID] = struct{}{}
			segments = append(segments, part)
		}
		entry.Segments = segments
		sort.SliceStable(entry.Segments, func(left, right int) bool {
			return entry.Segments[left].Number < entry.Segments[right].Number
		})
	}
	sort.SliceStable(doc.Files, func(left, right int) bool {
		a, b := doc.Files[left], doc.Files[right]
		if a.par2Index != b.par2Index {
			return a.par2Index
		}
		return a.sortName < b.sortName
	})

	doc.XMLName.Space = namespace
	var output bytes.Buffer
	output.WriteString(xml.Header)
	if err := xml.NewEncoder(&output).Encode(doc); err != nil {
		return Normalized{}, errors.New("could not write normalized NZB")
	}
	if output.Len() > MaxSize {
		return Normalized{}, errors.New("normalized NZB exceeds the size limit")
	}

	ids := make([]string, 0, len(messageIDs))
	for id := range messageIDs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	hash := sha256.New()
	for _, id := range ids {
		_, _ = io.WriteString(hash, id)
		// A newline cannot be part of an article ID.
		_, _ = io.WriteString(hash, "\n")
	}
	return Normalized{
		Bytes:      output.Bytes(),
		SHA256:     digest(output.Bytes()),
		MsgsetHash: hex.EncodeToString(hash.Sum(nil)),
		Password:   doc.password(),
	}, nil
}

// Password returns the first archive password and checks any required groups.
func Password(data []byte, groups ...string) (string, error) {
	doc, err := parse(data, groups...)
	if err != nil {
		return "", err
	}
	return doc.password(), nil
}

func parse(data []byte, groups ...string) (*document, error) {
	if len(data) > MaxSize {
		return nil, errors.New("NZB exceeds the size limit")
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.CharsetReader = func(label string, input io.Reader) (io.Reader, error) {
		if strings.EqualFold(label, "iso-8859-1") {
			return charmap.ISO8859_1.NewDecoder().Reader(input), nil
		}
		return nil, errors.New("unsupported NZB character encoding")
	}
	var doc document
	if err := decoder.Decode(&doc); err != nil {
		return nil, errors.New("invalid NZB XML")
	}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errors.New("invalid NZB XML")
		}
		switch token := token.(type) {
		case xml.Comment, xml.ProcInst:
			continue
		case xml.CharData:
			if len(bytes.TrimSpace(token)) == 0 {
				continue
			}
		}
		return nil, errors.New("invalid data after the NZB document")
	}
	if doc.XMLName.Local != "nzb" || len(doc.Files) == 0 {
		return nil, errors.New("NZB has no usable files")
	}
	switch doc.XMLName.Space {
	case "", namespace, namespaceHTTPS:
	default:
		return nil, errors.New("unsupported NZB namespace")
	}
	for _, entry := range doc.Files {
		if len(entry.Segments) == 0 {
			return nil, errors.New("NZB file has no article segments")
		}
		if len(groups) > 0 && !slices.ContainsFunc(entry.Groups, func(group string) bool { return slices.Contains(groups, strings.TrimSpace(group)) }) {
			return nil, ErrGroupMismatch
		}
	}
	return &doc, nil
}

func (doc *document) setMeta(kind, value string) {
	if value == "" {
		return
	}
	if doc.Head == nil {
		doc.Head = &head{}
	}
	kept := doc.Head.Meta[:0]
	for _, item := range doc.Head.Meta {
		if !strings.EqualFold(item.Type, kind) {
			kept = append(kept, item)
		}
	}
	doc.Head.Meta = append(kept, metadata{Type: kind, Value: value})
}

func (doc *document) password() string {
	if doc.Head == nil {
		return ""
	}
	for _, item := range doc.Head.Meta {
		if strings.EqualFold(item.Type, "password") && item.Value != "" {
			return item.Value
		}
	}
	return ""
}

func filename(subject string) string {
	if _, suffix, ok := strings.Cut(subject, `"`); ok {
		if name, _, ok := strings.Cut(suffix, `"`); ok && name != "" {
			return name
		}
	}
	if i := strings.LastIndex(strings.ToLower(subject), " yenc"); i >= 0 {
		subject = subject[:i]
	}
	return strings.TrimSpace(subject)
}

func validXMLText(value string) bool {
	if !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if (r < 0x20 && r != '\t' && r != '\n' && r != '\r') || r == 0xFFFE || r == 0xFFFF {
			return false
		}
	}
	return true
}

func digest(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}
