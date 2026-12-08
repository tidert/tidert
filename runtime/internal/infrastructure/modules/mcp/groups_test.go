package mcp

import (
	"reflect"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestServerGroups_BecomeTheToolsTags(t *testing.T) {
	spec := virtualToolSpec("library", &mcpsdk.Tool{Name: "lend", Meta: mcpsdk.Meta{GroupsKey: []any{"loans", " desk ", "", 4}}})
	if want := []string{"mcp", "library", "loans", "desk"}; !reflect.DeepEqual(spec.Tags, want) {
		t.Fatalf("got %v, want %v", spec.Tags, want)
	}
	if spec := virtualToolSpec("library", &mcpsdk.Tool{Name: "lend", Meta: mcpsdk.Meta{GroupsKey: "loans"}}); !reflect.DeepEqual(spec.Tags, []string{"mcp", "library"}) {
		t.Fatalf("a malformed group list is ignored: %v", spec.Tags)
	}
}

func TestServerGroups_AreReadUnderTheNeutralKeyOnly(t *testing.T) {
	neutral := virtualToolSpec("library", &mcpsdk.Tool{Name: "lend", Meta: mcpsdk.Meta{"runtime/groups": []any{"loans"}}})
	if want := []string{"mcp", "library", "loans"}; !reflect.DeepEqual(neutral.Tags, want) {
		t.Fatalf("runtime/groups: got %v, want %v", neutral.Tags, want)
	}
	other := virtualToolSpec("library", &mcpsdk.Tool{Name: "lend", Meta: mcpsdk.Meta{"vendor/groups": []any{"desk"}}})
	if want := []string{"mcp", "library"}; !reflect.DeepEqual(other.Tags, want) {
		t.Fatalf("another key is not a group list: got %v", other.Tags)
	}
}
