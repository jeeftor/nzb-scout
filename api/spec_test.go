package apispec

import (
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

func TestEmbeddedJSONIsValidOpenAPI(t *testing.T) {
	data, err := JSON()
	if err != nil {
		t.Fatal(err)
	}
	loader := openapi3.NewLoader()
	spec, err := loader.LoadFromData(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := spec.Validate(t.Context()); err != nil {
		t.Fatal(err)
	}
}
