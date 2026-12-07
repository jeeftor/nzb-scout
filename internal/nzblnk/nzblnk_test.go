package nzblnk

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name string
		link string
		want domain.Query
	}{
		{
			name: "canonical escaped fields and repeated groups",
			link: "nzblnk:?t=An+example+%E2%98%83&h=one%2Btwo&g=alt.binaries.example&x=ignored" +
				"&g=alt.binaries.test&g=alt.binaries.example&p=%20test%2B%26%3D%23+&d=29.02.2024",
			want: domain.Query{
				Header: "one+two", Title: "An example ☃", Password: " test+&=# ",
				Groups: []string{"alt.binaries.example", "alt.binaries.test", "alt.binaries.example"}, Date: "29.02.2024",
			},
		},
		{
			name: "legacy with Unix seconds",
			link: "nzblnk://?h=sample&d=1735689600",
			want: domain.Query{Header: "sample", Title: "sample", Date: "1735689600"},
		},
		{
			name: "case insensitive scheme and defaults",
			link: "NZBLNK:?h=sample&t=&p=",
			want: domain.Query{Header: "sample", Title: "sample"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := Parse(test.link)
			if err != nil || !reflect.DeepEqual(got, test.want) {
				t.Fatalf("Parse returned unexpected fields or an error: %v", err)
			}
		})
	}
}

func TestParseRejectsInvalidLinksWithoutLeakingPassword(t *testing.T) {
	const password = "fixture-archive-password"
	for _, link := range []string{
		"https://example.invalid/?h=sample&p=" + password,
		"nzblnk://example.invalid?h=sample&p=" + password,
		"nzblnk:?p=" + password,
		"nzblnk:?h=+&p=" + password,
		"nzblnk:?h=sample&p=" + password + "%ZZ",
		"nzblnk:?h=sample&p=" + password + "#fragment",
		"nzblnk:?h=sample&p=" + password + "&d=29.02.2023",
		"nzblnk:?h=sample&p=" + password + "&d=4294967296",
	} {
		got, err := Parse(link)
		if err == nil {
			t.Fatal("invalid link was accepted")
		}
		if strings.Contains(err.Error(), password) || !reflect.DeepEqual(got, domain.Query{}) {
			t.Fatal("invalid link exposed input data")
		}
	}
}

func TestFormat(t *testing.T) {
	query := domain.Query{
		Header: "one+two", Password: " test=&# ", Date: "01.01.2025",
		Groups: []string{"alt.binaries.example", "alt.binaries.test"},
	}
	link := Format(query)
	if !strings.HasPrefix(link, "nzblnk:?") || strings.Contains(link, query.Password) {
		t.Fatal("Format must use the canonical scheme and escape query fields")
	}
	query.Title = query.Header
	got, err := Parse(link)
	if err != nil || !reflect.DeepEqual(got, query) {
		t.Fatalf("formatted link did not round-trip: %v", err)
	}
}

func FuzzParse(f *testing.F) {
	for _, link := range []string{
		"nzblnk:?h=sample",
		"nzblnk://?h=A%2BB&p=+test%26%3D%23+&g=alt.binaries.one&g=alt.binaries.two&d=01.01.2025",
		"NZBLNK:?h=sample&d=1735689600&x=unused",
		"nzblnk:?h=sample&p=%invalid",
		"nzblnk://host/path?h=sample",
		"not a link",
	} {
		f.Add(link)
	}
	f.Fuzz(func(t *testing.T, link string) {
		query, err := Parse(link)
		if err != nil {
			if !reflect.DeepEqual(query, domain.Query{}) {
				t.Fatal("invalid link exposed partial input")
			}
			return
		}
		got, err := Parse(Format(query))
		if err != nil || !reflect.DeepEqual(got, query) {
			t.Fatal("parsed link did not round-trip")
		}
	})
}
