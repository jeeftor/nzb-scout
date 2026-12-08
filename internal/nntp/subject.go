package nntp

import (
	"html"
	"mime"
	"strings"
)

// NormalizeOverviewText decodes and cleans a subject or poster from NNTP.
func NormalizeOverviewText(value string) string {
	if decoded, err := (&mime.WordDecoder{}).DecodeHeader(value); err == nil {
		value = decoded
	}
	return strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\t' && r != '\n' && r != '\r') || r == 0xfffe || r == 0xffff {
			return -1
		}
		return r
	}, html.UnescapeString(value))
}
