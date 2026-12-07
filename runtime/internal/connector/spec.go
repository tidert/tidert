package connector

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
)

// Risk is inferred from the action verb so every connector gets a recognised
// risk level with no per-connector config — the security risk gate fails closed
// on an empty level. Graded like a native tool declares its own risk, not by a
// blanket "delete = high": read-like verbs are low; TRULY destructive verbs
// (purge/wipe/drop/destroy…) are high + irreversible; a REVERSIBLE delete — the
// norm for connectors, which move items to a trash / Deleted Items / recycle bin
// (gmail.trash, drive/onedrive/mail delete, calendar delete) — is medium and
// reversible, so it passes the default medium ceiling just like a native
// reversible write; everything else is medium.
var (
	// Irreversible / catastrophic: no recycle bin, no undo → high + irreversible.
	connIrreversibleRe = regexp.MustCompile(`(?:^|_)(?:purge|destroy|wipe|truncate|drop|kill|erase|shred)(?:_|$)`)
	// Reversible removal: goes to a trash / Deleted Items / recycle bin → medium.
	connReversibleDelRe = regexp.MustCompile(`(?:^|_)(?:delete|remove|trash|archive|discard)(?:_|$)`)
	connLowRiskRe       = regexp.MustCompile(`(?:^|_)(?:get|list|search|read|describe|count|fetch|check|browse|view|show|info|status|ping|health)(?:_|$)`)
)

func inferRisk(hubName string) (tool.RiskLevel, bool) {
	// Infer on the action part (after the connector prefix), so "search" in
	// gmail.search_messages is seen at a word boundary.
	n := strings.ToLower(hubName)
	if i := strings.IndexByte(n, '.'); i >= 0 {
		n = n[i+1:]
	}
	if connIrreversibleRe.MatchString(n) {
		return tool.RiskHigh, true
	}
	if connReversibleDelRe.MatchString(n) {
		return tool.RiskMedium, false
	}
	if connLowRiskRe.MatchString(n) {
		return tool.RiskLow, false
	}
	return tool.RiskMedium, false
}

// ModuleID is the single module every Hub connector tool lives under, so an FQN
// is ModuleID + "." + <hub tool name> (e.g. connector.gmail.search_messages).
// The Hub is the sole source of connector tools; there is no per-connector
// module id, which is what lets the catalog scale to every connector uniformly.
const ModuleID = "connector"

// FQN is the runtime fully-qualified name of a Hub tool.
func FQN(hubName string) string { return ModuleID + "." + hubName }

// HubName strips the module prefix back to the Hub's own tool name.
func HubName(fqn string) string { return strings.TrimPrefix(fqn, ModuleID+".") }

// SpecFor maps a Hub tool listing into a runtime tool.Spec, carrying the input
// schema through as params so the LLM is offered real, callable parameters (not
// just a name). One place owns the shape → every connector is described the same
// way. Tagged "connector" so downstream can recognise the family generically.
func SpecFor(item ToolListItem) tool.Spec {
	risk, irreversible := inferRisk(item.Name)
	params, bridged := bridgeFileParams(schemaToParams(item.InputSchema))
	desc := item.Description
	if bridged {
		// The agent-facing contract is file_path (a workspace file), not the Hub's
		// file_id/content_b64 transport. Override any "pass the bytes"/base64 wording
		// in the connector's own description so the model reaches for file_path.
		desc = strings.TrimSpace(desc) + " To send a file, set file_path to a workspace-relative path; never base64-encode or paste the bytes."
	}
	return tool.Spec{
		Name:         FQN(item.Name),
		Description:  desc,
		Params:       params,
		RiskLevel:    risk,
		Irreversible: irreversible,
		Tags:         []string{"connector"},
	}
}

// bridgeFileParams swaps a tool's file-transport inputs for a single workspace
// file_path. Bytes never pass through the LLM: the agent names a workspace file,
// and the daemon uploads it to the Hub and substitutes the file_id before the
// call (see Module.uploadPathArg).
//
// The signal that a tool ACCEPTS a file to send is a `content_b64` param (the
// "raw bytes in" alternative). Only such tools are bridged; both file_id and
// content_b64 are then replaced by file_path. A tool that has `file_id` WITHOUT
// content_b64 uses it as a REMOTE reference (e.g. a Drive file id to download,
// move, export) — it is left untouched, so the agent still passes the real id.
func bridgeFileParams(params []tool.ParamSpec) ([]tool.ParamSpec, bool) {
	acceptsFileBytes := false
	for _, p := range params {
		if p.Name == "content_b64" {
			acceptsFileBytes = true
			break
		}
	}
	if !acceptsFileBytes {
		return params, false
	}
	out := make([]tool.ParamSpec, 0, len(params))
	for _, p := range params {
		if p.Name == "file_id" || p.Name == "content_b64" {
			continue
		}
		out = append(out, p)
	}
	// file_path is THE way to send a file and required — the transport params it
	// replaced are gone, so without it the connector has no file. Prepended so it
	// reads as the primary input, not an afterthought after unrelated fields.
	fp := tool.ParamSpec{
		Name:        "file_path",
		Type:        "string",
		Description: "Workspace-relative path of the file to send (e.g. a file you created or downloaded). The connector receives the file itself — never paste or base64-encode its bytes.",
		Required:    true,
	}
	return append([]tool.ParamSpec{fp}, out...), true
}

// schemaToParams converts a JSON Schema object (the Hub's inputSchema) into the
// runtime's param specs. Mirrors the MCP module's converter so remote-tool
// schemas are handled identically across both dynamic sources.
func schemaToParams(input map[string]any) []tool.ParamSpec {
	if len(input) == 0 {
		return nil
	}
	b, err := json.Marshal(input)
	if err != nil {
		return nil
	}
	var s struct {
		Properties map[string]struct {
			Type        any    `json:"type"`
			Description string `json:"description"`
			Enum        []any  `json:"enum"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if json.Unmarshal(b, &s) != nil || len(s.Properties) == 0 {
		return nil
	}
	required := make(map[string]bool, len(s.Required))
	for _, r := range s.Required {
		required[r] = true
	}
	out := make([]tool.ParamSpec, 0, len(s.Properties))
	for name, p := range s.Properties {
		out = append(out, tool.ParamSpec{
			Name:        name,
			Type:        schemaType(p.Type),
			Description: p.Description,
			Required:    required[name],
			Enum:        p.Enum,
		})
	}
	return out
}

func schemaType(t any) string {
	switch v := t.(type) {
	case string:
		return v
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok && s != "null" {
				return s
			}
		}
	}
	return "string"
}
