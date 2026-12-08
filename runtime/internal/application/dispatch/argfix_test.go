package dispatch

import (
	"encoding/json"
	"testing"
)

func TestFixArgType(t *testing.T) {
	type openParams struct {
		URL     string `json:"url"`
		Preview bool   `json:"preview"`
		Limit   int    `json:"limit"`
		Opts    struct {
			Full bool `json:"full"`
		} `json:"opts"`
		Name string `json:"name"`
	}
	args := map[string]any{"url": "x", "preview": "true", "limit": "5", "opts": map[string]any{"full": "false"}, "name": 12.0}
	for i := 0; i < 5; i++ {
		raw, _ := json.Marshal(args)
		var p openParams
		err := json.Unmarshal(raw, &p)
		if err == nil {
			if !p.Preview || p.Limit != 5 || p.Opts.Full || p.Name != "12" {
				t.Fatalf("wrong values: %+v", p)
			}
			return
		}
		if !fixArgType(args, err.Error()) {
			t.Fatalf("could not fix: %v", err)
		}
	}
	t.Fatal("still failing after fixes")
}

// Models often send an object or a list as JSON text: "args": "{}".
func TestFixArgTypeDecodesObjectsAndListsSentAsText(t *testing.T) {
	type testParams struct {
		Name  string         `json:"name"`
		Args  map[string]any `json:"args"`
		Items []string       `json:"items"`
	}
	args := map[string]any{"name": "list_products", "args": `{"search": "x"}`, "items": `["a","b"]`}
	for i := 0; i < 3; i++ {
		raw, _ := json.Marshal(args)
		var p testParams
		err := json.Unmarshal(raw, &p)
		if err == nil {
			if p.Args["search"] != "x" || len(p.Items) != 2 {
				t.Fatalf("wrong values: %+v", p)
			}
			return
		}
		if !fixArgType(args, err.Error()) {
			t.Fatalf("could not fix: %v", err)
		}
	}
	t.Fatal("still failing after fixes")
}

func TestFixArgTypeKeepsTextThatIsNotTheRightShape(t *testing.T) {
	msg := "json: cannot unmarshal string into Go struct field p.args of type map[string]interface {}"
	for _, v := range []string{`["a"]`, `not json`, `"just text"`, `42`} {
		args := map[string]any{"args": v}
		if fixArgType(args, msg) || args["args"] != v {
			t.Errorf("%q was turned into an object", v)
		}
	}
	list := "json: cannot unmarshal string into Go struct field p.items of type []string"
	args := map[string]any{"items": `{"a":1}`}
	if fixArgType(args, list) {
		t.Error("an object was given to a list")
	}
}

func TestFixArgTypeLeavesNonsenseAlone(t *testing.T) {
	args := map[string]any{"preview": "maybe"}
	msg := "json: cannot unmarshal string into Go struct field openParams.preview of type bool"
	if fixArgType(args, msg) || args["preview"] != "maybe" {
		t.Fatal("an unparsable value must not be guessed")
	}
	if fixArgType(args, "some other error") {
		t.Fatal("only decoder type errors are repaired")
	}
}
