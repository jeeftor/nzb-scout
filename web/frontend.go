//go:build !ui

package web

import "net/http"

// Frontend returns no UI handler when the app is built without the ui tag.
func Frontend(_ string) (http.Handler, error) { return nil, nil }
