package server

import (
	"bytes"
	"testing"
)

func TestInjectThemeShim_IncludesErrorShim(t *testing.T) {
	in := []byte("<html><head><title>x</title></head><body>hi</body></html>")
	out := injectThemeShim(in)

	for _, want := range [][]byte{
		[]byte("digi:theme-change"),
		[]byte("digi:preview-error"),
		[]byte("digi:nav"),
		[]byte("addEventListener"),
	} {
		if !bytes.Contains(out, want) {
			t.Fatalf("injected HTML missing %q", want)
		}
	}
	if bytes.Index(out, []byte("digi:preview-error")) > bytes.Index(out, []byte("</head>")) {
		t.Fatal("error shim injected after </head>")
	}
	if !bytes.Contains(out, []byte("<body>hi</body>")) {
		t.Fatal("body content altered")
	}
}

func TestRewritePreviewRootAssets(t *testing.T) {
	in := []byte(`<!doctype html><html><head>
<script type="module" crossorigin src="/assets/index-abc.js"></script>
<link rel="stylesheet" href="/assets/index-def.css">
<link rel="icon" href="/vite.svg">
</head><body></body></html>`)
	out := rewritePreviewRootAssets(in)
	if bytes.Contains(out, []byte(`src="/assets/`)) || bytes.Contains(out, []byte(`href="/assets/`)) {
		t.Fatalf("root-absolute /assets/ still present: %s", out)
	}
	if !bytes.Contains(out, []byte(`src="./assets/index-abc.js"`)) {
		t.Fatal("missing rewritten script src")
	}
	if !bytes.Contains(out, []byte(`href="./assets/index-def.css"`)) {
		t.Fatal("missing rewritten stylesheet href")
	}
	// Idempotent
	out2 := rewritePreviewRootAssets(out)
	if !bytes.Equal(out, out2) {
		t.Fatal("rewrite should be idempotent")
	}
}
