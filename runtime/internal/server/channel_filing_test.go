package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

func TestChannelBrief_CarriesOwnerRulesAndTheFilingPlan(t *testing.T) {
	def := &schema.AppDefinition{
		App: schema.AppMeta{AppID: "channel-x", Name: "Ops"},
		Channel: &schema.ChannelBlock{
			Rules:   "Always answer in French.",
			Folders: []schema.ChannelFolder{{Path: "Rapports", Purpose: "final reports"}, {Path: "Projets/<nom>/"}},
			Members: []schema.ChannelMember{{Handle: "nina", AppID: "chat", Rules: "Never email a client."}, {Handle: "jade", AppID: "chat"}},
		},
	}
	nina := channelBriefing(def, &def.Channel.Members[0])
	for _, want := range []string{"Always answer in French.", "Never email a client.", "Rapports/ — final reports", "Projets/<nom>/", "Never leave a file at the root"} {
		if !strings.Contains(nina, want) {
			t.Fatalf("nina's brief misses %q:\n%s", want, nina)
		}
	}
	if jade := channelBriefing(def, &def.Channel.Members[1]); strings.Contains(jade, "Never email a client.") {
		t.Fatal("a member's own rules never reach the others")
	}
}

func TestChannelFolders_MadeOnceAndNeverRecreatedAfterTheOwnerDeletesThem(t *testing.T) {
	wd := t.TempDir()
	ch := &schema.ChannelBlock{Folders: []schema.ChannelFolder{{Path: "Rapports"}, {Path: "Projets/<nom>/"}, {Path: "../escape"}, {Path: ".hidden"}}}
	ensureChannelFolders(ch, wd)
	for _, p := range []string{"Rapports", "Projets"} {
		if fi, err := os.Stat(filepath.Join(wd, p)); err != nil || !fi.IsDir() {
			t.Fatalf("%s is created from the plan", p)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(wd), "escape")); err == nil {
		t.Fatal("a plan never creates folders outside the workdir")
	}
	if err := os.Remove(filepath.Join(wd, "Rapports")); err != nil {
		t.Fatal(err)
	}
	ensureChannelFolders(ch, wd)
	if _, err := os.Stat(filepath.Join(wd, "Rapports")); err == nil {
		t.Fatal("a folder the owner removed is not brought back")
	}
}

func TestFilingNudge_OnlyForFilesDroppedAtTheRoot(t *testing.T) {
	wd := t.TempDir()
	ch := &schema.ChannelBlock{Folders: []schema.ChannelFolder{{Path: "Rapports"}}}
	if n := filingNudge(ch, wd, "notes.md"); !strings.Contains(n, "notes.md") || !strings.Contains(n, "Rapports/") {
		t.Fatalf("a root file gets a reminder naming the plan: %q", n)
	}
	if n := filingNudge(ch, wd, filepath.Join(wd, "notes.md")); n == "" {
		t.Fatal("an absolute path at the root is caught too")
	}
	for _, ok := range []string{"Rapports/notes.md", ".env", "./Rapports/a.md"} {
		if n := filingNudge(ch, wd, ok); n != "" {
			t.Fatalf("%s is filed, no reminder, got %q", ok, n)
		}
	}
	if err := os.WriteFile(filepath.Join(wd, "package.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if n := filingNudge(ch, wd, "index.js"); n != "" {
		t.Fatal("a code project at the root keeps its own layout")
	}
}

func TestChannelProposedRule_LeavesTheReplyCleanAndKeepsTheRule(t *testing.T) {
	text, rule := channelProposedRule("C'est noté, je réponds en anglais désormais.\n[[rule]] Réponds toujours en anglais.")
	if text != "C'est noté, je réponds en anglais désormais." || rule != "Réponds toujours en anglais." {
		t.Fatalf("got %q / %q", text, rule)
	}
	if text, rule := channelProposedRule("Voici le devis."); text != "Voici le devis." || rule != "" {
		t.Fatalf("a reply without a rule is untouched: %q / %q", text, rule)
	}
}

func TestAttachedFileOf_ReadsTheAttachResultWhateverItsShape(t *testing.T) {
	out := map[string]any{"attached": true, "name": "Rapport.pdf", "path": "Rapports/Rapport.pdf", "size": 2048.0, "app_id": "chat", "session_id": "s1"}
	f, ok := attachedFileOf(&sessionstore.ToolCallState{Name: "context_builder.attach_file", Status: "completed", Output: out}, "")
	if !ok || f.Name != "Rapport.pdf" || f.Size != 2048 || f.SessionID != "s1" {
		t.Fatalf("map output: %+v %v", f, ok)
	}
	f, ok = attachedFileOf(&sessionstore.ToolCallState{Name: "context_builder__attach_file", Status: "completed"}, `{"path":"a.md","app_id":"chat","session_id":"s2"}`)
	if !ok || f.Name != "a.md" {
		t.Fatalf("result text in the tool message, name defaults to the file name: %+v %v", f, ok)
	}
	if _, ok := attachedFileOf(&sessionstore.ToolCallState{Name: "context_builder.attach_file", Status: "failed", Output: out}, ""); ok {
		t.Fatal("a failed attach shares nothing")
	}
	if _, ok := attachedFileOf(&sessionstore.ToolCallState{Name: "filesystem.write", Status: "completed", Output: out}, ""); ok {
		t.Fatal("only attach_file shares a file")
	}
}

func TestAttachedItemOf_ReadsPagesAndRows(t *testing.T) {
	text := `{"attached":true,"kind":"row","id":"t1","ref":"TEAM-12","title":"Créer le site","status":"in_progress","board_id":"b1","board_name":"Tâches","assignee":"sam"}`
	it, ok := attachedItemOf(&sessionstore.ToolCallState{Name: "context_builder.attach_item", Status: "completed"}, text)
	if !ok || it.Ref != "TEAM-12" || it.Assignee != "sam" || it.Kind != "row" {
		t.Fatalf("row: %+v %v", it, ok)
	}
	if _, ok := attachedItemOf(&sessionstore.ToolCallState{Name: "context_builder.attach_file", Status: "completed"}, text); ok {
		t.Fatal("a file attach is not an item")
	}
	if _, ok := attachedItemOf(&sessionstore.ToolCallState{Name: "context_builder.attach_item", Status: "completed"}, `{"attached":true}`); ok {
		t.Fatal("an item without id is ignored")
	}
}

func TestFilingBrief_CodeGoesInItsOwnSubfolderOfTheProject(t *testing.T) {
	brief := channelFilingBrief(&schema.ChannelBlock{})
	if !strings.Contains(brief, "Code/ subfolder of its project's folder") || !strings.Contains(brief, "Projects/Bakery/Code/") {
		t.Fatalf("code has its own subfolder in the project by default:\n%s", brief)
	}
	custom := channelFilingBrief(&schema.ChannelBlock{CodeFolder: "Site"})
	if !strings.Contains(custom, "Site/ subfolder") {
		t.Fatalf("the channel can name that subfolder:\n%s", custom)
	}
	if got := channelCodeFolder(&schema.ChannelBlock{CodeFolder: "../x"}); got != "Code" {
		t.Fatalf("a bad name falls back to Code: %q", got)
	}
}

func TestPageExcerpt_ReadsLikeTextNotMarkdown(t *testing.T) {
	got := pageExcerpt("# **Horaires du Fournil**\n\n| Jour | Horaires |\n| --- | --- |\n| Lundi | Fermé |\n")
	if got != "Horaires du Fournil — Jour · Horaires — Lundi · Fermé" {
		t.Fatalf("excerpt = %q", got)
	}
}
