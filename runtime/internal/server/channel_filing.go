package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/compiler/schema"
	"github.com/fluxrt/fluxrt/runtime/internal/persistence/models"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/context/meta"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

func channelFolderPath(p string) string {
	p = strings.Trim(filepath.ToSlash(strings.TrimSpace(p)), "/")
	if p == "" || strings.HasPrefix(p, ".") || strings.Contains(p, "..") {
		return ""
	}
	return p
}

const defaultCodeFolder = "Code"

func channelCodeFolder(ch *schema.ChannelBlock) string {
	if ch != nil {
		if p := channelFolderPath(ch.CodeFolder); p != "" && !strings.Contains(p, "/") {
			return p
		}
	}
	return defaultCodeFolder
}

func channelFilingBrief(ch *schema.ChannelBlock) string {
	var b strings.Builder
	b.WriteString("Filing: the shared folder is the team's drive, and the human must always find things at a glance.\n")
	var plan []string
	for _, f := range ch.Folders {
		p := channelFolderPath(f.Path)
		if p == "" {
			continue
		}
		line := "- " + p + "/"
		if s := strings.TrimSpace(f.Purpose); s != "" {
			line += " — " + s
		}
		plan = append(plan, line)
	}
	if len(plan) > 0 {
		b.WriteString("This channel files its work in:\n" + strings.Join(plan, "\n") + "\n")
		b.WriteString("Put every file in the folder that fits. A folder written like Projects/<name>/ means one subfolder per project, named after it.\n")
	} else {
		b.WriteString("Group files in clear folders, one per project or topic, named after it.\n")
	}
	b.WriteString("- Never leave a file at the root of the shared folder.\n" +
		"- Look at what already exists before creating a folder; reuse the project's folder instead of making a near-duplicate.\n" +
		"- Name files so a person understands them without opening them (e.g. \"2026-09 Quote Acme.pdf\", not \"output_final2.md\").\n" +
		"- Update the existing file rather than saving a second copy; keep drafts apart from final versions.\n" +
		"- An idle project's installed dependencies (node_modules) are cleared to save disk: reinstall them (npm install) before building again.\n" +
		"- Code lives in a " + channelCodeFolder(ch) + "/ subfolder of its project's folder (e.g. Projects/Bakery/" + channelCodeFolder(ch) + "/, with its own layout inside), never in the project folder itself nor at the root. The project folder keeps everything else about the project: brief, texts, images, deliverables.\n" +
		"- When you save or change a file, say in your reply where it is.\n" +
		"- When you hand a finished file to the human, attach it with context_builder.attach_file: it shows as a download in the channel.\n" +
		"- When you point to a page, a task or a record, attach it with context_builder.attach_item: it shows as a card the human opens.\n" +
		"- When a site you built is ready, attach its preview with context_builder.attach_item (kind preview, ref = its folder) instead of starting a server. The human sees and opens it right in the chat: never ask them to install or run anything (no npm install, no npm run dev).\n")
	return b.String()
}

func ensureChannelFolders(ch *schema.ChannelBlock, wd string) {
	if ch == nil || wd == "" || len(ch.Folders) == 0 {
		return
	}
	marker := filepath.Join(wd, ".fluxrt", "folders.json")
	made := map[string]bool{}
	if raw, err := os.ReadFile(marker); err == nil {
		_ = json.Unmarshal(raw, &made)
	}
	changed := false
	for _, f := range ch.Folders {
		p := channelFolderPath(f.Path)
		if p == "" {
			continue
		}
		if i := strings.Index(p, "<"); i >= 0 {
			p = strings.TrimRight(p[:i], "/")
		}
		if p == "" || made[p] {
			continue
		}
		if err := os.MkdirAll(filepath.Join(wd, filepath.FromSlash(p)), 0o755); err != nil {
			continue
		}
		made[p] = true
		changed = true
	}
	if !changed {
		return
	}
	if raw, err := json.Marshal(made); err == nil && os.MkdirAll(filepath.Dir(marker), 0o755) == nil {
		_ = os.WriteFile(marker, raw, 0o644)
	}
}

func filingNudge(ch *schema.ChannelBlock, wd, target string) string {
	if ch == nil || wd == "" || target == "" {
		return ""
	}
	rel := filepath.ToSlash(target)
	if filepath.IsAbs(target) {
		r, err := filepath.Rel(wd, target)
		if err != nil || strings.HasPrefix(r, "..") {
			return ""
		}
		rel = filepath.ToSlash(r)
	}
	rel = strings.TrimPrefix(path.Clean(rel), "./")
	if rel == "" || rel == "." || strings.Contains(rel, "/") || strings.HasPrefix(rel, ".") {
		return ""
	}
	for _, m := range codeProjectMarkers {
		if _, err := os.Stat(filepath.Join(wd, m)); err == nil {
			return ""
		}
	}
	var folders []string
	for _, f := range ch.Folders {
		if p := channelFolderPath(f.Path); p != "" {
			folders = append(folders, p+"/")
		}
	}
	msg := "Filing: " + rel + " was saved at the root of the shared folder, where it gets lost. "
	if len(folders) > 0 {
		msg += "This channel files its work in " + strings.Join(folders, ", ") + ". "
	} else {
		msg += "Put it in a folder named after its project or topic. "
	}
	return msg + "Save it again in the right folder, delete the copy at the root, and say where it is now."
}

func (d *Daemon) channelFilingNudge(ctx context.Context, call runtime.ToolInvocation, moduleID, action string) string {
	if moduleID != "filesystem" || action != "write" {
		return ""
	}
	target, _ := call.Args["path"].(string)
	if strings.TrimSpace(target) == "" {
		return ""
	}
	ch, wd := d.memberChannelOf(ctx, call.SessionID)
	return filingNudge(ch, wd, target)
}

func (d *Daemon) memberChannelOf(ctx context.Context, sessionID string) (*schema.ChannelBlock, string) {
	if d.gdb == nil || d.appMgr == nil || d.sessionStore == nil {
		return nil, ""
	}
	root := sessionID
	if r, _, isSub := sessionstore.SubAgentSession(root); isSub {
		root = r
	}
	var row models.ChannelMemberSession
	if err := d.gdb.WithContext(ctx).Where("member_session = ?", root).Take(&row).Error; err != nil {
		return nil, ""
	}
	_, chanApp, err := d.sessionOwnerApp(row.ChannelSession)
	if err != nil {
		return nil, ""
	}
	def, err := d.appMgr.GetManifest(ctx, chanApp)
	if err != nil || def == nil || def.Channel == nil {
		return nil, ""
	}
	st, err := d.sessionStore.State(root)
	if err != nil || st == nil {
		return nil, ""
	}
	st.RLock()
	wd := st.Workdir
	st.RUnlock()
	return def.Channel, wd
}

func (d *Daemon) ensureChannelFoldersFor(ctx context.Context, sid, wd string) {
	if d.appMgr == nil || wd == "" {
		return
	}
	_, app, err := d.sessionOwnerApp(sid)
	if err != nil || app == "" {
		return
	}
	def, err := d.appMgr.GetManifest(ctx, app)
	if err != nil || def == nil || def.Channel == nil {
		return
	}
	ensureChannelFolders(def.Channel, wd)
}

func channelRulesReminder(ch *schema.ChannelBlock, handle string) string {
	if ch == nil {
		return ""
	}
	has := strings.TrimSpace(ch.Rules) != ""
	for i := range ch.Members {
		if ch.Members[i].Handle == handle && strings.TrimSpace(ch.Members[i].Rules) != "" {
			has = true
		}
	}
	if !has {
		return ""
	}
	return "\n\n(Reminder: follow \"The owner's rules\" from your instructions in this reply.)"
}

const taskFolderMaxRunes = 60

const (
	channelRuleMarker    = "[[rule]]"
	proposedRuleExtraKey = "proposed_rule"
	proposedRuleMaxRunes = 400
)

func channelProposedRule(text string) (string, string) {
	lines := strings.Split(text, "\n")
	rule := ""
	kept := lines[:0]
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if i := strings.Index(t, channelRuleMarker); i >= 0 && rule == "" {
			rule = strings.TrimSpace(t[i+len(channelRuleMarker):])
			rule = strings.Trim(rule, " :-—\"'«»")
			if before := strings.TrimSpace(t[:i]); before != "" {
				kept = append(kept, before)
			}
			continue
		}
		kept = append(kept, l)
	}
	if rs := []rune(rule); len(rs) > proposedRuleMaxRunes {
		rule = string(rs[:proposedRuleMaxRunes])
	}
	return strings.TrimRight(strings.Join(kept, "\n"), " \n"), rule
}

const attachedFilesExtraKey = "attached_files"

type attachedFile struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Size      int64  `json:"size,omitempty"`
	Mime      string `json:"mime,omitempty"`
	AppID     string `json:"app_id"`
	SessionID string `json:"session_id"`
}

func attachedFileOf(tc *sessionstore.ToolCallState, resultText string) (attachedFile, bool) {
	if tc == nil || tc.Status != "completed" || tc.Error != "" || !strings.HasSuffix(strings.ToLower(tc.Name), "attach_file") {
		return attachedFile{}, false
	}
	var out map[string]any
	switch v := tc.Output.(type) {
	case map[string]any:
		out = v
	case string:
		_ = json.Unmarshal([]byte(v), &out)
	case nil:
	default:
		if raw, err := json.Marshal(v); err == nil {
			_ = json.Unmarshal(raw, &out)
		}
	}
	if out == nil && resultText != "" {
		_ = json.Unmarshal([]byte(resultText), &out)
	}
	str := func(k string) string { s, _ := out[k].(string); return s }
	f := attachedFile{Name: str("name"), Path: str("path"), Mime: str("mime"), AppID: str("app_id"), SessionID: str("session_id")}
	if n, ok := out["size"].(float64); ok {
		f.Size = int64(n)
	}
	if f.Path == "" || f.AppID == "" || f.SessionID == "" {
		return attachedFile{}, false
	}
	if f.Name == "" {
		f.Name = path.Base(f.Path)
	}
	return f, true
}

func (d *Daemon) attachedFilesSince(sid string, since uint64) []attachedFile {
	st, err := d.sessionStore.State(sid)
	if err != nil || st == nil {
		return nil
	}
	st.RLock()
	defer st.RUnlock()
	return attachedFilesIn(st, since)
}

func attachedFilesIn(st *sessionstore.SessionState, since uint64) []attachedFile {
	files, _ := attachmentsIn(st, since)
	return files
}

func (d *Daemon) attachmentsSince(sid string, since uint64) ([]attachedFile, []meta.ItemRef) {
	st, err := d.sessionStore.State(sid)
	if err != nil || st == nil {
		return nil, nil
	}
	st.RLock()
	defer st.RUnlock()
	return attachmentsIn(st, since)
}

func attachmentsIn(st *sessionstore.SessionState, since uint64) ([]attachedFile, []meta.ItemRef) {
	var files []attachedFile
	var items []meta.ItemRef
	seen := map[string]bool{}
	for i := len(st.Messages) - 1; i >= 0; i-- {
		m := st.Messages[i]
		if m.Seq <= since {
			break
		}
		if m.Role != "tool" {
			continue
		}
		for _, p := range m.Parts {
			if p.ToolResult == nil {
				continue
			}
			text := m.Content
			for _, rp := range p.ToolResult.Parts {
				if rp.Type == sessionstore.PartTypeText && rp.Text != "" {
					text = rp.Text
					break
				}
			}
			tc := st.ToolCalls[p.ToolResult.ToolCallID]
			if f, ok := attachedFileOf(tc, text); ok && !seen[f.SessionID+"|"+f.Path] {
				seen[f.SessionID+"|"+f.Path] = true
				files = append(files, f)
			}
			if it, ok := attachedItemOf(tc, text); ok && !seen[it.Kind+"|"+it.ID] {
				seen[it.Kind+"|"+it.ID] = true
				items = append(items, it)
			}
		}
	}
	for l, r := 0, len(files)-1; l < r; l, r = l+1, r-1 {
		files[l], files[r] = files[r], files[l]
	}
	for l, r := 0, len(items)-1; l < r; l, r = l+1, r-1 {
		items[l], items[r] = items[r], items[l]
	}
	return files, items
}

const itemExcerptRunes = 180

func (d *Daemon) AttachItem(ctx context.Context, callerUser, callerApp, callerSession, kind, ref string) (meta.ItemRef, error) {
	resolve, ok := itemKinds[strings.ToLower(strings.TrimSpace(kind))]
	if !ok {
		return meta.ItemRef{}, fmt.Errorf("kind must be %s", itemKindList())
	}
	return resolve(d, ctx, callerUser, callerSession, strings.TrimSpace(ref))
}

const attachedItemsExtraKey = "attached_items"

func attachedItemOf(tc *sessionstore.ToolCallState, resultText string) (meta.ItemRef, bool) {
	if tc == nil || tc.Status != "completed" || tc.Error != "" || !strings.HasSuffix(strings.ToLower(tc.Name), "attach_item") {
		return meta.ItemRef{}, false
	}
	var item meta.ItemRef
	if s, ok := tc.Output.(string); ok && s != "" {
		resultText = s
	} else if tc.Output != nil {
		if raw, err := json.Marshal(tc.Output); err == nil {
			resultText = string(raw)
		}
	}
	if json.Unmarshal([]byte(resultText), &item) != nil || item.ID == "" || item.Kind == "" {
		return meta.ItemRef{}, false
	}
	return item, true
}

func pageExcerpt(md string) string {
	var parts []string
	for _, line := range strings.Split(md, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.Trim(line, "|-: ") == "" {
			continue
		}
		line = strings.NewReplacer("**", "", "__", "", "`", "").Replace(line)
		line = strings.TrimLeft(line, "#>*-+ ")
		line = strings.Trim(line, "| ")
		line = strings.Join(strings.Fields(strings.ReplaceAll(line, "|", " · ")), " ")
		if line != "" {
			parts = append(parts, line)
		}
	}
	return strings.Join(parts, " — ")
}
