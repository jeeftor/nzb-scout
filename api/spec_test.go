package apispec

import (
	"net/http"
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

	events := spec.Paths.Value("/api/v1/jobs/{id}/events")
	if events == nil || events.Get == nil {
		t.Fatal("the job events endpoint is missing")
	}
	stream := events.Get.Responses.Status(http.StatusOK)
	if stream == nil || stream.Value.Content.Get("text/event-stream") == nil {
		t.Fatal("the job events endpoint does not describe the event stream")
	}

	history := spec.Paths.Value("/api/v1/history")
	if history == nil || history.Get == nil {
		t.Fatal("the history endpoint is missing")
	}
	page := history.Get.Responses.Status(http.StatusOK)
	if page == nil || page.Value.Content.Get("application/json") == nil {
		t.Fatal("the history endpoint does not describe a JSON page")
	}
	schema := page.Value.Content.Get("application/json").Schema.Value
	for name, body := range map[string]map[string]any{
		"final page": {"items": []any{}},
		"next page":  {"items": []any{}, "nextCursor": "01ARZ3NDEKTSV4RRFFQ69G5FAV"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := schema.VisitJSON(body); err != nil {
				t.Fatal(err)
			}
		})
	}
}
