// Package web provides the embedded browser assets for nzb-scout.
package web

import (
	_ "embed"
	"html/template"
	"strings"
)

//go:embed placeholder.html
var placeholderHTML string

// Placeholder renders the service's initial landing page with its build version.
func Placeholder(version string) (string, error) {
	page, err := template.New("placeholder").Parse(placeholderHTML)
	if err != nil {
		return "", err
	}
	var rendered strings.Builder
	if err := page.Execute(&rendered, version); err != nil {
		return "", err
	}
	return rendered.String(), nil
}
