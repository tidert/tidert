package filesystem

import (
	"strings"
	"testing"
)

func TestExcalidrawStructureOverview(t *testing.T) {
	doc := `{
  "type": "excalidraw",
  "version": 2,
  "appState": {"viewBackgroundColor": "#ffffff", "gridSize": 20, "gridModeEnabled": true},
  "elements": [
    {"id": "t1", "type": "text", "x": 10, "y": 20, "width": 100, "height": 30, "text": "Title"},
    {"id": "r1", "type": "rectangle", "x": 40, "y": 80, "width": 160, "height": 80,
     "boundElements": [{"type":"arrow","id":"a1"}]},
    {"id": "a1", "type": "arrow", "x": 200, "y": 100, "width": 80, "height": 0,
     "startBinding": {"elementId": "r1"}, "endBinding": {"elementId": "r2"}},
    {"id": "gone", "type": "ellipse", "x": 0, "y": 0, "width": 10, "height": 10, "isDeleted": true}
  ],
  "files": {"img1": {"mimeType": "image/png", "dataURL": "data:,"}}
}`
	st, err := jsonStructureFor("scene.excalidraw", doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Excalidraw scene overview",
		"3 live",
		"1 deleted",
		"files: 1 file",
		`id:"t1"`,
		"xy:40,80",
		"from:",
		"to:",
		"bound:1",
	} {
		if !strings.Contains(st, want) {
			t.Fatalf("overview missing %q:\n%s", want, st)
		}
	}
	// Must not fall back to generic 40-item salient-key dump for geometry.
	if strings.Contains(st, "object ·") && strings.Contains(st, "array ·") {
		t.Fatalf("looks like generic struct dump:\n%s", st)
	}
}

func TestJSONStructureNonExcalidrawUnchanged(t *testing.T) {
	doc := `{"agents":[{"id":"a","model":"x"}],"count":1}`
	st, err := jsonStructureFor("app.yaml.json", doc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st, "object ·") {
		t.Fatalf("expected generic structure, got:\n%s", st)
	}
}
