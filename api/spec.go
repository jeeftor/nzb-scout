// Package apispec serves the checked-in API contract.
package apispec

import (
	_ "embed"
	"encoding/json"
	"fmt"

	"go.yaml.in/yaml/v3"
)

//go:embed openapi.yaml
var document []byte

// JSON returns the embedded OpenAPI document as JSON.
func JSON() ([]byte, error) {
	var spec map[string]any
	if err := yaml.Unmarshal(document, &spec); err != nil {
		return nil, fmt.Errorf("parse OpenAPI document: %w", err)
	}
	data, err := json.Marshal(spec)
	if err != nil {
		return nil, fmt.Errorf("encode OpenAPI document: %w", err)
	}
	return data, nil
}
