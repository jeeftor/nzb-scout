package nzb

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

const unsafeFilename = `<>:"/\|?*{}`

// SafeTitle removes filesystem separators and SABnzbd password delimiters from a title.
func SafeTitle(value string) string {
	name := strings.Map(func(character rune) rune {
		if unicode.IsControl(character) || strings.ContainsRune(unsafeFilename, character) {
			return '_'
		}
		return character
	}, strings.TrimSpace(value))
	for len(name) > 180 {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	name = strings.Trim(name, ". ")
	if name == "" {
		return "download"
	}
	return name
}

// Filename produces a plain NZB title or the explicit SABnzbd password filename.
func Filename(title, password string, includePassword bool) (string, error) {
	name := SafeTitle(title)
	if !includePassword {
		return name + ".nzb", nil
	}
	if password == "" {
		return "", errors.New("No archive password is available for this result.")
	}
	if !utf8.ValidString(password) || strings.TrimSpace(password) != password ||
		strings.ContainsAny(password, unsafeFilename) || strings.ContainsFunc(password, unicode.IsControl) ||
		len(name)+len(password)+9 > 255 {
		return "", errors.New("The archive password cannot be included unchanged in an NZB filename.")
	}
	return name + " {{" + password + "}}.nzb", nil
}
