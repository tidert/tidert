package traceid

import (
	"regexp"
	"testing"
)

func TestTraceParent_IsAValidW3CHeaderTheSameForEveryCallOfOneTurn(t *testing.T) {
	a := TraceParent("s1", "t1", "")
	if !regexp.MustCompile(`^00-[0-9a-f]{32}-[0-9a-f]{16}-01$`).MatchString(a) {
		t.Fatalf("not a W3C traceparent: %q", a)
	}
	if b := TraceParent("s1", "t1", ""); b != a {
		t.Fatalf("two calls of one turn got %q and %q", a, b)
	}
	if c := TraceParent("s1", "t2", ""); c[3:35] == a[3:35] {
		t.Fatal("two turns share a trace id")
	}
}

func TestTraceParent_IsEmptyWithoutASessionOrATurn(t *testing.T) {
	if TraceParent("", "t1", "") != "" || TraceParent("s1", "", "") != "" {
		t.Fatal("a call outside a turn got a trace id")
	}
}

func TestTraceParent_ASubAgentTurnJoinsTheTraceOfTheTurnThatStartedIt(t *testing.T) {
	parent := TraceParent("s1", "t1", "")
	child := TraceParent("sub_x", "t9", parent)
	if child[3:35] != parent[3:35] {
		t.Fatalf("the sub-agent left its parent's trace: %s vs %s", child, parent)
	}
	if child[36:52] == parent[36:52] {
		t.Fatal("the sub-agent turn reused its parent's span id")
	}
	c, _ := Of("sub_x", "t9", parent)
	if !c.HasParent || string(hexOf(c.Parent[:])) != parent[36:52] {
		t.Fatalf("the sub-agent turn's parent is not the turn that started it: %+v", c)
	}
	grandchild := TraceParent("sub_y", "t3", child)
	if grandchild[3:35] != parent[3:35] {
		t.Fatal("a sub-agent of a sub-agent left the trace")
	}
}

func TestParse_RefusesWhatIsNotATraceParent(t *testing.T) {
	for _, v := range []string{"", "x", "00-00000000000000000000000000000000-00f067aa0ba902b7-01", "00-4bf92f3577b34da6a3ce929d0e0e4736-zzzzzzzzzzzzzzzz-01"} {
		if _, _, ok := Parse(v); ok {
			t.Errorf("%q parsed", v)
		}
	}
}

func hexOf(b []byte) []byte {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, x := range b {
		out = append(out, digits[x>>4], digits[x&15])
	}
	return out
}

func BenchmarkTraceParent(b *testing.B) {
	for i := 0; i < b.N; i++ {
		TraceParent("845a9f62-780a-42b6-a2fc-b970c5b430d6", "94b00762-edcc-489f-ac74-0ec262af88e1", "")
	}
}
