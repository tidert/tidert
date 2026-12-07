package lsp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedGoMod(t *testing.T, dir string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module probe\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestProjectWide_RippleFromOneEdit_SurfacesAllAffectedFiles(t *testing.T) {
	requireGopls(t)
	_, e, stop := productionRig(t)
	defer stop()
	dir := seedGoMod(t, t.TempDir())

	_, _ = firingWrite(t, e, filepath.Join(dir, "helper.go"),
		"package main\n\nfunc Add(a, b int) int { return a + b }\n")
	_, _ = firingWrite(t, e, filepath.Join(dir, "main.go"),
		"package main\nimport \"fmt\"\nfunc main() { fmt.Println(Add(1, 2)) }\n")

	ef, text := firingWrite(t, e, filepath.Join(dir, "helper.go"),
		"package main\n\n// Add removed\n")
	if !ef.Modified {
		t.Fatalf("ripple-causing edit did not modify the tool result:\n%s", text)
	}
	if !strings.Contains(text, "[lsp] project") {
		t.Fatalf("project section missing — agent does NOT see the ripple:\n%s", text)
	}
	if !strings.Contains(text, "main.go") {
		t.Fatalf("ripple section did not name the affected file main.go:\n%s", text)
	}
	t.Logf("OK — ripple surfaced to the agent:\n%s", text)
}

func TestProjectWide_RippleHealing_AllFilesClearTogether(t *testing.T) {
	requireGopls(t)
	_, e, stop := productionRig(t)
	defer stop()
	dir := seedGoMod(t, t.TempDir())

	_, _ = firingWrite(t, e, filepath.Join(dir, "helper.go"),
		"package main\n\nfunc Sum(xs []int) int { s := 0; for _, x := range xs { s += x }; return s }\n")
	_, _ = firingWrite(t, e, filepath.Join(dir, "main.go"),
		"package main\nimport \"fmt\"\nfunc main() { fmt.Println(Sum([]int{1,2,3})) }\n")

	_, brokenText := firingWrite(t, e, filepath.Join(dir, "helper.go"),
		"package main\n// Sum is gone\n")
	if !strings.Contains(brokenText, "[lsp] project") {
		t.Fatalf("PW2 setup failed: ripple did not surface:\n%s", brokenText)
	}

	ef, healedText := firingWrite(t, e, filepath.Join(dir, "helper.go"),
		"package main\n\nfunc Sum(xs []int) int { s := 0; for _, x := range xs { s += x }; return s }\n")
	if ef.Modified || strings.Contains(healedText, "[lsp]") {
		t.Fatalf("after the fix, project should be clean but the hook still surfaced:\n%s", healedText)
	}
	t.Logf("OK — break → ripple visible; fix → ripple cleared")
}

func TestProjectWide_MixedState_AgentSeesPreciseOtherFileBreakdown(t *testing.T) {
	requireGopls(t)
	_, e, stop := productionRig(t)
	defer stop()
	dir := seedGoMod(t, t.TempDir())

	_, _ = firingWrite(t, e, filepath.Join(dir, "broken_a.go"),
		"package main\nfunc bA() { var x int = \"oops\"; _ = x }\n")
	_, _ = firingWrite(t, e, filepath.Join(dir, "broken_b.go"),
		"package main\nfunc bB() { _ = undefinedSymbol }\n")
	_, _ = firingWrite(t, e, filepath.Join(dir, "clean_c.go"),
		"package main\nfunc cC() int { return 42 }\n")

	_, text := firingWrite(t, e, filepath.Join(dir, "clean_d.go"),
		"package main\nfunc cD() string { return \"d\" }\n")
	if strings.Contains(text, "[lsp] clean_d.go —") {
		t.Fatalf("clean file flagged its own errors:\n%s", text)
	}
	if !strings.Contains(text, "[lsp] project") {
		t.Fatalf("no project section on clean-file edit despite project having errors:\n%s", text)
	}
	if !strings.Contains(text, "broken_a.go") || !strings.Contains(text, "broken_b.go") {
		t.Fatalf("project section missing one of broken_a/broken_b:\n%s", text)
	}
	t.Logf("OK — clean edit, project section enumerated each broken file:\n%s", text)
}

func TestProjectWide_RefactorCascade_CountDropsAsCallersAreFixed(t *testing.T) {
	requireGopls(t)
	_, e, stop := productionRig(t)
	defer stop()
	dir := seedGoMod(t, t.TempDir())

	_, _ = firingWrite(t, e, filepath.Join(dir, "helper.go"),
		"package main\n\nfunc Greet(name string) string { return \"hi \" + name }\n")
	for _, name := range []string{"call_a.go", "call_b.go", "call_c.go"} {
		_, _ = firingWrite(t, e, filepath.Join(dir, name),
			fmt.Sprintf("package main\nfunc %s() string { return Greet(\"%s\") }\n", strings.TrimSuffix(name, ".go"), name))
	}

	_, brokenText := firingWrite(t, e, filepath.Join(dir, "helper.go"),
		"package main\n\nfunc Hello(name string) string { return \"hi \" + name }\n")
	if !strings.Contains(brokenText, "[lsp] project") {
		t.Fatalf("rename did not cascade — project section missing:\n%s", brokenText)
	}
	for _, c := range []string{"call_a.go", "call_b.go", "call_c.go"} {
		if !strings.Contains(brokenText, c) {
			t.Fatalf("project section missing caller %s:\n%s", c, brokenText)
		}
	}

	for i, name := range []string{"call_a.go", "call_b.go", "call_c.go"} {
		ef, text := firingWrite(t, e, filepath.Join(dir, name),
			fmt.Sprintf("package main\nfunc %s() string { return Hello(\"%s\") }\n", strings.TrimSuffix(name, ".go"), name))
		isLast := i == 2
		if isLast {
			if ef.Modified || strings.Contains(text, "[lsp]") {
				t.Fatalf("after final caller fixed, agent still sees diagnostics:\n%s", text)
			}
		} else {
			if !strings.Contains(text, "[lsp] project") {

				t.Fatalf("intermediate fix lost the project section:\n%s", text)
			}
		}
	}
	t.Logf("OK — cascade observed: 3 broken → 0 broken as the agent fixed each caller")
}

func TestProjectWide_Scale_ManyFilesStillProduceBoundedSummary(t *testing.T) {
	requireGopls(t)
	_, e, stop := productionRig(t)
	defer stop()
	dir := seedGoMod(t, t.TempDir())

	for i := range 25 {
		_, _ = firingWrite(t, e, filepath.Join(dir, fmt.Sprintf("ok_%02d.go", i)),
			fmt.Sprintf("package main\nfunc ok%02d() int { return %d }\n", i, i))
	}
	for i := range 5 {
		_, _ = firingWrite(t, e, filepath.Join(dir, fmt.Sprintf("bad_%02d.go", i)),
			fmt.Sprintf("package main\nfunc bad%02d() { var x int = \"x\"; _ = x }\n", i))
	}

	start := time.Now()
	_, text := firingWrite(t, e, filepath.Join(dir, "tail.go"),
		"package main\nfunc tail() string { return \"tail\" }\n")
	elapsed := time.Since(start)

	if !strings.Contains(text, "[lsp] project") {
		t.Fatalf("no project section on a project of 30+ files:\n%s", text)
	}
	for i := range 5 {
		if !strings.Contains(text, fmt.Sprintf("bad_%02d.go", i)) {
			t.Fatalf("project section missing bad_%02d.go:\n%s", i, text)
		}
	}
	if elapsed > 5*time.Second {
		t.Fatalf("scale test edit took %v — too slow", elapsed)
	}
	t.Logf("OK — 30 files, %d broken, last edit took %v", 5, elapsed)
}

func TestProjectWide_CleanProject_NoNoise(t *testing.T) {
	requireGopls(t)
	_, e, stop := productionRig(t)
	defer stop()
	dir := seedGoMod(t, t.TempDir())

	_, _ = firingWrite(t, e, filepath.Join(dir, "a.go"),
		"package main\nfunc A() int { return 1 }\n")
	_, _ = firingWrite(t, e, filepath.Join(dir, "b.go"),
		"package main\nfunc B() int { return A() + 1 }\n")

	ef, text := firingWrite(t, e, filepath.Join(dir, "c.go"),
		"package main\nfunc C() int { return A() + B() }\n")
	if ef.Modified || strings.Contains(text, "[lsp]") {
		t.Fatalf("clean project produced noise:\n%s", text)
	}
	t.Logf("OK — every file clean → silence")
}

func TestProjectWide_RankedByErrorCount(t *testing.T) {
	requireGopls(t)
	_, e, stop := productionRig(t)
	defer stop()
	dir := seedGoMod(t, t.TempDir())

	_, _ = firingWrite(t, e, filepath.Join(dir, "many.go"),
		"package main\nfunc many() {\n\tvar a int = \"x\"\n\tvar b int = \"y\"\n\tvar c int = \"z\"\n\t_ = a; _ = b; _ = c\n}\n")
	_, _ = firingWrite(t, e, filepath.Join(dir, "few.go"),
		"package main\nfunc few() { var x int = \"x\"; _ = x }\n")

	_, text := firingWrite(t, e, filepath.Join(dir, "neutral.go"),
		"package main\nfunc neutral() {}\n")
	if !strings.Contains(text, "[lsp] project") {
		t.Fatalf("project section missing:\n%s", text)
	}

	iMany := strings.Index(text, "many.go")
	iFew := strings.Index(text, "few.go")
	if iMany == -1 || iFew == -1 {
		t.Fatalf("project section did not list both files:\n%s", text)
	}
	if iMany > iFew {
		t.Fatalf("ranking wrong — many.go must precede few.go:\n%s", text)
	}
	t.Logf("OK — most-broken file ranked first")
}

func TestProjectWide_SelfAndRipple_BothSurfacesFire(t *testing.T) {
	requireGopls(t)
	_, e, stop := productionRig(t)
	defer stop()
	dir := seedGoMod(t, t.TempDir())

	_, _ = firingWrite(t, e, filepath.Join(dir, "preexisting_bad.go"),
		"package main\nfunc bad() { _ = neverDefined }\n")

	ef, text := firingWrite(t, e, filepath.Join(dir, "fresh.go"),
		"package main\nfunc fresh() { var x int = \"oops\"; _ = x }\n")
	if !ef.Modified {
		t.Fatalf("expected the hook to fold both surfaces, got no modification:\n%s", text)
	}
	if !strings.Contains(text, "[lsp] fresh.go —") {
		t.Fatalf("own-file section missing:\n%s", text)
	}
	if !strings.Contains(text, "[lsp] project") {
		t.Fatalf("project section missing:\n%s", text)
	}
	if !strings.Contains(text, "preexisting_bad.go") {
		t.Fatalf("project section did not name preexisting_bad.go:\n%s", text)
	}
	t.Logf("OK — agent reads ITS OWN error AND the other broken file in one go:\n%s", text)
}
