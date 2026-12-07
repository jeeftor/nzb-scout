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

	t.Run("settings patch example", func(t *testing.T) {
		path := spec.Paths.Value("/api/v1/config")
		if path == nil || path.Patch == nil || path.Patch.RequestBody == nil {
			t.Fatal("the settings endpoint does not describe a patch body")
		}
		patch := path.Patch.RequestBody.Value.Content.Get("application/json").Schema.Value
		if err := patch.VisitJSON(patch.Example); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("effective settings with secrets and pending edits", func(t *testing.T) {
		path := spec.Paths.Value("/api/v1/config")
		if path == nil || path.Get == nil {
			t.Fatal("the settings endpoint is missing")
		}
		view := path.Get.Responses.Status(http.StatusOK).Value.Content.Get("application/json").Schema.Value
		body := map[string]any{
			"restartRequired": true,
			"fields": map[string]any{
				"easynews.password": map[string]any{"source": "env-file", "editable": false, "set": false},
				"search.first_hit":  map[string]any{"source": "file", "editable": true, "value": true, "pending": false},
			},
		}
		if err := view.VisitJSON(body); err != nil {
			t.Fatal(err)
		}
	})
}
