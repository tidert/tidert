use std::collections::{BTreeMap, BTreeSet};
use std::time::Instant;

use serde_json::{json, Value};

use crate::protocol::{
    TideAgentDocEntry, TideAgentInfo, TideAgentMode, TideAgentModel, TideAttachment,
    TideBackgroundTaskRecord, TideConnector, TideContextInspectResponse, TideContextWindow,
    TideConversationListItem, TideConversationMemory, TideConversationSummary,
    TideFileHistoryEntry, TideFormFieldWire, TideKnowledgeBase, TideKnowledgeDocument,
    TideKnowledgeHit, TideManagedMcpServer, TideMcpProbeResult, TideMeProfile, TideMessagePin,
    TidePlanStepWire, TidePreviewRecord, TidePromptSnippet, TideQueueItem, TideQuickPrompt,
    TideReplayResponse, TideRichMessage, TideRunUsage, TideRunView, TideSseEnvelope, TideTodoItem,
    TideToolScreen, TideUserSkill, TideUserUsageResponse, TideWidgetRecord, TideWorkspaceDiffFile,
    TideWorkspaceDirectoryEntry, TideWorkspaceFileEntry,
};

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum RuntimeStatus {
    Idle,
    Running,
    WaitingApproval,
    Error,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ToolActionCategory {
    Read,
    Edit,
    Search,
    Command,
    Vcs,
    Web,
    Memory,
    External,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum FileChangeKind {
    Created,
    Modified,
    Deleted,
}

impl FileChangeKind {
    pub fn short_badge(self) -> &'static str {
        match self {
            Self::Created => "A",
            Self::Modified => "M",
            Self::Deleted => "D",
        }
    }
}

#[derive(Debug, Clone)]
pub struct ToolStepDescriptor {
    pub category: ToolActionCategory,
    pub badge: &'static str,
    pub verb: String,
    pub running_verb: String,
    pub target: String,
    pub meta_detail: Option<String>,
    pub is_file_path: bool,
}

#[derive(Debug, Clone)]
pub struct ToolStepRecord {
    pub id: String,
    pub name: String,
    pub label: String,
    pub server: Option<String>,
    pub detail: Option<String>,
    pub progress_tail: Option<String>,
    pub progress_lines: Vec<String>,
    pub live_tokens: Option<u64>,
    pub output_preview: Option<String>,
    pub diff: Option<String>,
    pub error: Option<String>,
    pub additions: usize,
    pub deletions: usize,
    pub file_path: Option<String>,
    pub shell_command: Option<String>,
    pub scope_detail: Option<String>,
    pub args_preview: Option<String>,
    pub change_kind: Option<FileChangeKind>,
    pub screen_uri: Option<String>,
    pub status: StepStatus,
    pub started_at: Instant,
    pub duration_ms: Option<u64>,
    pub expanded: bool,
}

impl ToolStepRecord {
    pub fn live_elapsed_ms(&self) -> u64 {
        self.duration_ms
            .unwrap_or_else(|| self.started_at.elapsed().as_millis() as u64)
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum StepStatus {
    Running,
    Completed,
    Errored,
    Cancelled,
}

#[derive(Debug, Clone)]
pub struct ReasoningStepRecord {
    pub text: String,
    pub streaming: bool,
    pub started_at: Instant,
    pub duration_ms: Option<u64>,
}

#[derive(Debug, Clone)]
pub struct SubagentStepRecord {
    pub run_id: String,
    pub agent: String,
    pub child_conversation: Option<String>,
    pub task: String,
    pub status: String,
    pub tool_calls: u64,
    pub current_tool: Option<String>,
    pub duration_ms: u64,
}

#[derive(Debug, Clone)]
pub enum AgentStepItem {
    Reasoning(ReasoningStepRecord),
    Tool(ToolStepRecord),
    Subagent(SubagentStepRecord),
    IntermediateNote(String),
    Retry {
        attempt: u64,
        max: u64,
        message: String,
    },
}

#[derive(Debug, Clone)]
pub struct TurnRecord {
    pub user_prompt: Option<String>,
    pub user_seq: Option<u64>,
    pub attachments: Vec<TideAttachment>,
    pub assistant_message_id: Option<String>,
    pub lead_in_text: String,
    pub steps: Vec<AgentStepItem>,
    pub trailing_text: String,
    pub delivered_files: Vec<TideAttachment>,
    pub started_at: Instant,
    pub started_iso: Option<String>,
    pub ended_iso: Option<String>,
    pub duration_ms: Option<u64>,
    pub status: TurnLifecycle,
    pub error_title: Option<String>,
    pub error_message: Option<String>,
    pub error_candidates: Vec<String>,
    pub expanded_override: Option<bool>,
    pub focus_goal: Option<String>,
    pub focus_from_reasoning: bool,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum TurnLifecycle {
    Running,
    Completed,
    Interrupted,
    Errored,
}

impl TurnRecord {
    pub fn new(user_prompt: Option<String>) -> Self {
        Self {
            user_prompt,
            user_seq: None,
            attachments: Vec::new(),
            assistant_message_id: None,
            lead_in_text: String::new(),
            steps: Vec::new(),
            trailing_text: String::new(),
            delivered_files: Vec::new(),
            started_at: Instant::now(),
            started_iso: None,
            ended_iso: None,
            duration_ms: None,
            status: TurnLifecycle::Running,
            error_title: None,
            error_message: None,
            error_candidates: Vec::new(),
            expanded_override: None,
            focus_goal: None,
            focus_from_reasoning: false,
        }
    }

    pub fn is_expanded(&self, global_expand: bool) -> bool {
        self.expanded_override.unwrap_or(global_expand)
    }

    /// Counts real execution actions (`Tool` + `Subagent`), matching the desktop client's `<AgentTurnRollup />`.
    /// Pure `Reasoning` (`thinking.delta`) is NOT counted as an action step so simple chat replies never show `+ 1 step`.
    pub fn action_step_count(&self) -> usize {
        self.steps
            .iter()
            .filter(|s| matches!(s, AgentStepItem::Tool(_) | AgentStepItem::Subagent(_)))
            .count()
    }

    pub fn has_any_trace_steps(&self) -> bool {
        self.steps
            .iter()
            .any(|s| !matches!(s, AgentStepItem::Retry { .. }))
    }

    pub fn latest_reasoning_preview(&self) -> Option<&str> {
        self.steps.iter().rev().find_map(|s| match s {
            AgentStepItem::Reasoning(r) => {
                r.text.lines().rev().map(str::trim).find(|l| !l.is_empty())
            }
            _ => None,
        })
    }

    /// Produces a human-readable summary of executed actions (mirroring the desktop client's `summarizeWorkGroup`),
    /// e.g. `Read 2 files · Ran cargo check · Edited src/tui.rs` instead of a bare `+ 6 steps`.
    pub fn activity_summary(&self) -> String {
        let mut reads: Vec<&str> = Vec::new();
        let mut searches = 0usize;
        let mut edits: Vec<&str> = Vec::new();
        let mut commands: Vec<&str> = Vec::new();
        let mut git_ops = 0usize;
        let mut web_ops = 0usize;
        let mut subagents: Vec<&str> = Vec::new();
        let mut others: Vec<&str> = Vec::new();

        for step in &self.steps {
            match step {
                AgentStepItem::Tool(t) => {
                    let short = strip_module_prefix(&t.name);
                    match short {
                        "read" | "view" | "cat" => {
                            let target = t
                                .file_path
                                .as_deref()
                                .and_then(|p| p.rsplit('/').next())
                                .unwrap_or("file");
                            if !reads.contains(&target) {
                                reads.push(target);
                            }
                        }
                        "grep" | "glob" | "find" | "list" | "ls" => {
                            searches += 1;
                        }
                        "write" | "edit" | "multi_edit" | "patch" | "create" | "delete" => {
                            let target = t
                                .file_path
                                .as_deref()
                                .and_then(|p| p.rsplit('/').next())
                                .unwrap_or("file");
                            if !edits.contains(&target) {
                                edits.push(target);
                            }
                        }
                        "run" | "exec" | "bash" => {
                            commands.push(t.label.as_str());
                        }
                        "git" | "git_status" | "diff" => {
                            git_ops += 1;
                        }
                        "search" | "fetch" => {
                            web_ops += 1;
                        }
                        _ => {
                            if !others.contains(&t.label.as_str()) {
                                others.push(t.label.as_str());
                            }
                        }
                    }
                }
                AgentStepItem::Subagent(sub) => {
                    if !subagents.contains(&sub.agent.as_str()) {
                        subagents.push(sub.agent.as_str());
                    }
                }
                _ => {}
            }
        }

        let mut parts: Vec<String> = Vec::new();
        if reads.len() == 1 {
            parts.push(format!("Read {}", reads[0]));
        } else if reads.len() > 1 {
            parts.push(format!("Read {} files", reads.len()));
        }
        if searches == 1 {
            parts.push("Searched codebase".to_string());
        } else if searches > 1 {
            parts.push(format!("Searched {searches} queries"));
        }
        if edits.len() == 1 {
            parts.push(format!("Edited {}", edits[0]));
        } else if edits.len() > 1 {
            parts.push(format!("Edited {} files", edits.len()));
        }
        if commands.len() == 1 {
            parts.push(truncate_one_line(commands[0], 28));
        } else if commands.len() > 1 {
            parts.push(format!("Ran {} commands", commands.len()));
        }
        if git_ops > 0 {
            parts.push("Checked git".to_string());
        }
        if web_ops > 0 {
            parts.push("Fetched web".to_string());
        }
        for sub in subagents.into_iter().take(2) {
            parts.push(format!("Agent {sub}"));
        }
        if parts.is_empty() {
            for o in others.into_iter().take(2) {
                parts.push(truncate_one_line(o, 26));
            }
        }

        parts.into_iter().take(3).collect::<Vec<_>>().join(" · ")
    }

    /// Rescues any final assistant text that was promoted into `IntermediateNote` before a trailing
    /// tool call (such as `open_file` or a final verification step) when no text followed that tool.
    pub fn rescue_swallowed_final_text(&mut self) {
        if !self.trailing_text.trim().is_empty() || !self.lead_in_text.trim().is_empty() {
            return;
        }
        if let Some(pos) = self
            .steps
            .iter()
            .rposition(|s| matches!(s, AgentStepItem::IntermediateNote(n) if !n.trim().is_empty()))
        {
            if let AgentStepItem::IntermediateNote(note) = self.steps.remove(pos) {
                self.trailing_text = note;
            }
        }
    }

    pub fn latest_retry(&self) -> Option<(u64, u64, &str)> {
        self.steps.iter().rev().find_map(|s| match s {
            AgentStepItem::Retry {
                attempt,
                max,
                message,
            } => Some((*attempt, *max, message.as_str())),
            _ => None,
        })
    }

    pub fn edited_file_stats(&self) -> (usize, usize, usize) {
        let changes = self.consolidated_file_changes();
        let add = changes.iter().map(|c| c.2).sum();
        let del = changes.iter().map(|c| c.3).sum();
        (changes.len(), add, del)
    }

    pub fn has_tool_error(&self) -> bool {
        self.steps.iter().any(|s| match s {
            AgentStepItem::Tool(t) => t.status == StepStatus::Errored,
            AgentStepItem::Subagent(sub) => {
                matches!(sub.status.as_str(), "failed" | "errored")
            }
            _ => false,
        })
    }

    /// Groups all file-mutating tool steps by normalized workspace path, mirroring the desktop client's
    /// `buildDiffEntriesFromCalls` (`(path, change_kind, total_additions, total_deletions)`).
    pub fn consolidated_file_changes(&self) -> Vec<(String, FileChangeKind, usize, usize)> {
        let mut order: Vec<String> = Vec::new();
        let mut by_path: BTreeMap<String, (FileChangeKind, usize, usize)> = BTreeMap::new();

        for step in &self.steps {
            if let AgentStepItem::Tool(t) = step {
                let is_mutation = t.change_kind.is_some()
                    || t.additions > 0
                    || t.deletions > 0
                    || is_mutating_file_tool(&t.name);
                if !is_mutation {
                    continue;
                }
                let Some(raw_p) = t.file_path.as_deref().filter(|s| !s.trim().is_empty()) else {
                    continue;
                };
                let norm = raw_p.trim().trim_start_matches("./").to_string();
                let kind = t.change_kind.unwrap_or(FileChangeKind::Modified);
                if let Some(entry) = by_path.get_mut(&norm) {
                    entry.0 = match (entry.0, kind) {
                        (_, FileChangeKind::Deleted) => FileChangeKind::Deleted,
                        (FileChangeKind::Created, _) => FileChangeKind::Created,
                        _ => kind,
                    };
                    entry.1 += t.additions;
                    entry.2 += t.deletions;
                } else {
                    order.push(norm.clone());
                    by_path.insert(norm, (kind, t.additions, t.deletions));
                }
            }
        }

        order
            .into_iter()
            .filter_map(|p| by_path.remove(&p).map(|(k, a, d)| (p, k, a, d)))
            .collect()
    }

    /// Produces the desktop client's `summarizeFileChanges` header badge (`2 files modified`, `1 created · 1 modified`).
    pub fn summarize_file_changes_badge(&self) -> Option<(String, usize, usize)> {
        let files = self.consolidated_file_changes();
        if files.is_empty() {
            return None;
        }
        let mut created = 0usize;
        let mut modified = 0usize;
        let mut deleted = 0usize;
        let mut add = 0usize;
        let mut del = 0usize;
        for (_, kind, a, d) in &files {
            add += *a;
            del += *d;
            match kind {
                FileChangeKind::Created => created += 1,
                FileChangeKind::Modified => modified += 1,
                FileChangeKind::Deleted => deleted += 1,
            }
        }
        let label = if created == 0 && deleted == 0 {
            format!(
                "{modified} {}",
                if modified == 1 {
                    "file modified"
                } else {
                    "files modified"
                }
            )
        } else if modified == 0 && deleted == 0 {
            format!(
                "{created} {}",
                if created == 1 {
                    "file created"
                } else {
                    "files created"
                }
            )
        } else if created == 0 && modified == 0 {
            format!(
                "{deleted} {}",
                if deleted == 1 {
                    "file deleted"
                } else {
                    "files deleted"
                }
            )
        } else {
            let mut parts = Vec::new();
            if created > 0 {
                parts.push(format!("{created} created"));
            }
            if modified > 0 {
                parts.push(format!("{modified} modified"));
            }
            if deleted > 0 {
                parts.push(format!("{deleted} deleted"));
            }
            parts.join(" · ")
        };
        Some((label, add, del))
    }

    /// Returns the real-time high-level goal / focus headline for the turn (Gemini `update_focus` / Claude Code style),
    /// prioritizing live distilled reasoning intent, explicit tool `intent`, and semantic tool purpose without flickering
    /// generic placeholders like `Evaluating output` or `Preparing response` between tool calls.
    pub fn active_activity_label(&self) -> String {
        let mut is_reasoning_streaming = false;
        let mut running_tool: Option<&ToolStepRecord> = None;
        let mut running_subagent: Option<&SubagentStepRecord> = None;
        let mut latest_thought_goal: Option<String> = None;

        for step in self.steps.iter().rev() {
            match step {
                AgentStepItem::Tool(t)
                    if t.status == StepStatus::Running && running_tool.is_none() =>
                {
                    running_tool = Some(t);
                }
                AgentStepItem::Subagent(sub)
                    if matches!(sub.status.as_str(), "running" | "queued")
                        && running_subagent.is_none() =>
                {
                    running_subagent = Some(sub);
                }
                AgentStepItem::Reasoning(r) => {
                    if r.streaming {
                        is_reasoning_streaming = true;
                    }
                    if latest_thought_goal.is_none() {
                        latest_thought_goal = distill_thought_into_focus_goal(&r.text, r.streaming);
                    }
                }
                _ => {}
            }
        }

        let action_count = self.action_step_count();
        if !self.trailing_text.is_empty() {
            if let Some(goal) = distill_thought_into_focus_goal(&self.trailing_text, true) {
                return goal;
            }
            return "Writing response".to_string();
        }
        if action_count == 0 && !self.lead_in_text.is_empty() {
            return "Writing response".to_string();
        }

        // 1. Active sub-agent goal
        if let Some(sub) = running_subagent {
            if let Some(ref tool) = sub.current_tool {
                return format!("{} · {}", sub.agent, tool);
            }
            if !sub.task.trim().is_empty() {
                return format!("{} · {}", sub.agent, truncate_word_boundary(&sub.task, 52));
            }
        }

        // 2. If reasoning is actively streaming a fresh goal right now, show that live goal immediately!
        if is_reasoning_streaming {
            if let Some(goal) = latest_thought_goal {
                return goal;
            }
        }

        // 3. Persistent turn focus goal (distilled from current batch's reasoning or explicit tool intent)
        if let Some(ref goal) = self.focus_goal {
            if let Some(t) = running_tool {
                if let Some(tok) = t.live_tokens.filter(|n| *n > 0) {
                    return format!("{goal} ({} tok)", format_tokens(tok));
                }
            }
            return goal.clone();
        }

        // 4. Fallback if a tool is running without a prior focus_goal (e.g. hydrated mid-turn)
        if let Some(t) = running_tool {
            return synthesize_goal_from_step(t);
        }

        // 5. Fallback to any distilled reasoning goal in this turn
        if let Some(goal) = latest_thought_goal {
            return goal;
        }

        // 6. Pre-first-token initial state (before first `thinking.delta` or `tool.call` arrives)
        "Thinking".to_string()
    }

    pub fn effective_duration_ms(&self) -> u64 {
        if let Some(ms) = self.duration_ms {
            return ms;
        }
        if let (Some(s), Some(e)) = (
            self.started_iso.as_deref().and_then(parse_iso_epoch_ms),
            self.ended_iso.as_deref().and_then(parse_iso_epoch_ms),
        ) {
            if e >= s {
                return e - s;
            }
        }
        self.started_at.elapsed().as_millis() as u64
    }
}

#[derive(Debug, Clone)]
pub struct FormFieldState {
    pub spec: TideFormFieldWire,
    pub text_value: String,
    pub bool_value: bool,
    pub selected_opt: usize,
    pub multi_checked: BTreeSet<usize>,
}

impl FormFieldState {
    pub fn from_wire(spec: TideFormFieldWire) -> Self {
        let kind = spec.normalized_kind().to_lowercase();
        let mut text_value = String::new();
        let mut bool_value = false;
        let mut selected_opt = 0usize;
        let mut multi_checked = BTreeSet::new();

        if let Some(ref def) = spec.default {
            match def {
                Value::Bool(b) => bool_value = *b,
                Value::Number(n) => text_value = n.to_string(),
                Value::String(s) => {
                    text_value = s.clone();
                    if let Some(pos) = spec.options.iter().position(|o| o == s) {
                        selected_opt = pos;
                    }
                }
                Value::Array(arr) => {
                    for item in arr.iter().filter_map(Value::as_str) {
                        if let Some(pos) = spec.options.iter().position(|o| o == item) {
                            multi_checked.insert(pos);
                        }
                    }
                }
                _ => {}
            }
        }
        let _ = kind;
        Self {
            spec,
            text_value,
            bool_value,
            selected_opt,
            multi_checked,
        }
    }

    pub fn is_masked(&self) -> bool {
        matches!(
            self.spec.normalized_kind().to_lowercase().as_str(),
            "password" | "secret"
        )
    }
}

/// Validates and converts interactive form fields into the typed JSON object expected by `/v1` `#429`.
pub fn build_typed_form_answer(fields: &[FormFieldState]) -> Result<Value, String> {
    let mut map = serde_json::Map::new();
    for f in fields {
        let name = if f.spec.name.is_empty() {
            f.spec.display_label().to_string()
        } else {
            f.spec.name.clone()
        };
        let label = f.spec.display_label();
        let kind = f.spec.normalized_kind().to_lowercase();

        match kind.as_str() {
            "boolean" | "checkbox" | "switch" => {
                map.insert(name, Value::Bool(f.bool_value));
            }
            "multiselect" => {
                let picked: Vec<Value> = f
                    .multi_checked
                    .iter()
                    .filter_map(|i| f.spec.options.get(*i).cloned())
                    .map(Value::String)
                    .collect();
                if f.spec.required && picked.is_empty() {
                    return Err(format!("Field `{label}` requires at least one selection"));
                }
                map.insert(name, Value::Array(picked));
            }
            "select" if !f.spec.options.is_empty() => {
                let val = if !f.text_value.trim().is_empty()
                    && f.spec.allow_custom == Some(true)
                    && !f.spec.options.contains(&f.text_value)
                {
                    f.text_value.trim().to_string()
                } else {
                    f.spec
                        .options
                        .get(f.selected_opt)
                        .cloned()
                        .unwrap_or_default()
                };
                if f.spec.required && val.is_empty() {
                    return Err(format!("Field `{label}` is required"));
                }
                map.insert(name, Value::String(val));
            }
            "integer" | "rating" => {
                let trimmed = f.text_value.trim();
                if trimmed.is_empty() {
                    if f.spec.required {
                        return Err(format!("Field `{label}` requires an integer"));
                    }
                    continue;
                }
                let parsed: i64 = trimmed
                    .parse()
                    .map_err(|_| format!("Field `{label}` must be a whole integer"))?;
                if let Some(min_v) = f.spec.min {
                    if (parsed as f64) < min_v {
                        return Err(format!("Field `{label}` must be >= {min_v}"));
                    }
                }
                if let Some(max_v) = f.spec.max {
                    if (parsed as f64) > max_v {
                        return Err(format!("Field `{label}` must be <= {max_v}"));
                    }
                }
                map.insert(name, json!(parsed));
            }
            "number" | "range" => {
                let trimmed = f.text_value.trim();
                if trimmed.is_empty() {
                    if f.spec.required {
                        return Err(format!("Field `{label}` requires a number"));
                    }
                    continue;
                }
                let parsed: f64 = trimmed
                    .parse()
                    .map_err(|_| format!("Field `{label}` must be a valid number"))?;
                if let Some(min_v) = f.spec.min {
                    if parsed < min_v {
                        return Err(format!("Field `{label}` must be >= {min_v}"));
                    }
                }
                if let Some(max_v) = f.spec.max {
                    if parsed > max_v {
                        return Err(format!("Field `{label}` must be <= {max_v}"));
                    }
                }
                map.insert(name, json!(parsed));
            }
            _ => {
                let val = f.text_value.trim();
                if f.spec.required && val.is_empty() {
                    return Err(format!("Field `{label}` is required"));
                }
                if let Some(min_len) = f.spec.min_length {
                    if !val.is_empty() && val.chars().count() < min_len {
                        return Err(format!(
                            "Field `{label}` must be at least {min_len} characters"
                        ));
                    }
                }
                if let Some(max_len) = f.spec.max_length {
                    if val.chars().count() > max_len {
                        return Err(format!(
                            "Field `{label}` must be at most {max_len} characters"
                        ));
                    }
                }
                map.insert(name, Value::String(val.to_string()));
            }
        }
    }
    Ok(Value::Object(map))
}

#[derive(Debug, Clone)]
pub struct PendingInteraction {
    pub id: String,
    /// When `Some`, this approval belongs to a child sub-agent run (`child_approvals`)
    /// and decisions MUST be sent to `/v1/conversations/{target_conversation_id}/approvals/{id}`.
    pub target_conversation_id: Option<String>,
    pub subagent_label: Option<String>,
    pub kind: InteractionKind,
}

#[derive(Debug, Clone)]
pub enum InteractionKind {
    ToolApproval {
        tool_name: String,
        action: String,
        risk: Option<String>,
        guard_rule: Option<String>,
        guard_message: Option<String>,
        reason: Option<String>,
        preview: String,
        diff_preview: Option<String>,
        shell_command: Option<String>,
        file_path: Option<String>,
        suggested_rule: String,
        scroll_offset: usize,
        approve_label: Option<String>,
        deny_label: Option<String>,
        selected_idx: usize,
    },
    Question {
        question: String,
        choices: Vec<String>,
        recommended: Option<String>,
        placeholder: Option<String>,
        default_text: Option<String>,
        multiline: bool,
        allow_multiple: bool,
        min_select: Option<usize>,
        max_select: Option<usize>,
        allow_custom: bool,
        selected_idx: usize,
        checked: BTreeSet<usize>,
        typing_custom: bool,
    },
    Form {
        title: String,
        fields: Vec<FormFieldState>,
        focused_idx: usize,
        validation_error: Option<String>,
    },
    Secret {
        question: String,
        secret_key: Option<String>,
        placeholder: Option<String>,
        help_url: Option<String>,
        masked_input: String,
    },
    Connector {
        question: String,
        connector_id: String,
        help_url: Option<String>,
        selected_action: usize, // 0 = Browser OAuth, 1 = Token / gh CLI, 2 = Deny
    },
    PlanReview {
        revision: usize,
        title: String,
        markdown: String,
        scroll_offset: usize,
        selected_action: usize,
    },
    ModeSwitch {
        from_mode: String,
        to_mode: String,
        timeout_ms: Option<u64>,
    },
}

#[derive(Debug, Clone)]
pub struct PlanRevisionRecord {
    pub revision: usize,
    pub approval_id: String,
    pub title: String,
    pub markdown: String,
    pub status: PlanRevisionStatus,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum PlanRevisionStatus {
    Pending,
    Approved,
    EditedAndApproved,
    ChangesRequested,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum AccountInlineForm {
    CustomEndpoint {
        focused_field: usize,
        base_url: String,
        masked_token: String,
    },
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum McpSecretTarget {
    NativeConnector { connector_id: String },
    CatalogPreset { preset_idx: usize },
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct McpSecretModal {
    pub target: McpSecretTarget,
    pub title: String,
    pub label: String,
    pub placeholder: String,
    pub value: String,
    pub mask_value: bool,
}

#[derive(Debug, Clone, PartialEq, Eq, Default)]
pub struct McpCustomFormState {
    /// 0 = Streamable HTTP, 1 = SSE, 2 = Stdio (npx/uvx/cmd), 3 = Paste mcpServers JSON
    pub transport_idx: usize,
    pub focused_field: usize,
    pub display_name: String,
    pub server_id: String,
    pub url: String,
    pub command: String,
    pub args: String,
    /// 0 = None, 1 = Browser OAuth 2.0, 2 = Bearer Token, 3 = Env Variable
    pub auth_idx: usize,
    pub secret_env_name: String,
    pub secret_value: String,
    pub json_blob: String,
    pub probe_summary: Option<(bool, String)>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum FilesDrawerPurpose {
    Browse,
    Attach,
    Transcribe,
    IngestKb { kb_id: String },
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct SkillFormDraft {
    pub focused_field: usize,
    pub name: String,
    pub description: String,
    pub instructions: String,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct SnippetFormDraft {
    pub focused_field: usize,
    pub id: Option<String>,
    pub title: String,
    pub body: String,
}

#[derive(Debug, Clone)]
pub enum ActiveDrawer {
    ControlCenter {
        tab: usize,
        selected: usize,
    },
    Account {
        selected_action: usize,
        inline_form: Option<AccountInlineForm>,
    },
    Apps {
        selected: usize,
        action_idx: usize,
        install_path_input: Option<String>,
    },
    Secrets {
        selected: usize,
        /// `(focused_field, key_name, masked_value)`
        editing: Option<(usize, String, String)>,
    },
    Models {
        selected: usize,
        provider_tab: usize,
        query: String,
    },
    Sessions {
        selected: usize,
        searching: bool,
        action_menu_open: bool,
        action_idx: usize,
        confirm_delete: bool,
        inline_rename: Option<String>,
    },
    Files {
        selected: usize,
        searching: bool,
        purpose: FilesDrawerPurpose,
        multi_selected: BTreeSet<String>,
        viewing_file: Option<(String, String, usize)>,
        custom_path_input: Option<String>,
    },
    Workdir {
        current_dir: String,
        parent_dir: Option<String>,
        entries: Vec<WorkdirRow>,
        selected: usize,
    },
    Rewind {
        selected: usize,
        action_idx: usize,
    },
    Queue {
        selected: usize,
        action_idx: usize,
    },
    Background {
        selected: usize,
        viewing_subagent: Option<(String, String, Vec<TideRichMessage>, usize)>,
    },
    Connectors {
        /// 0 = App Connectors (/v1), 1 = Installed MCP Servers, 2 = Catalog (19 Presets), 3 = + Custom / JSON
        tab: usize,
        selected: usize,
        action_idx: usize,
        catalog_cat: usize,
        catalog_query: String,
        catalog_searching: bool,
        custom_form: McpCustomFormState,
        secret_modal: Option<McpSecretModal>,
    },
    Knowledge {
        selected_kb: usize,
        selected_doc: usize,
        action_idx: usize,
        /// `Some((is_url_ingest, input_text))` when typing a search query or URL inline
        input_box: Option<(bool, String)>,
        hits: Vec<TideKnowledgeHit>,
    },
    Skills {
        /// 0 = Saved Skills, 1 = Starter Pro Templates
        tab: usize,
        selected: usize,
        action_idx: usize,
        form: Option<SkillFormDraft>,
    },
    Snippets {
        selected: usize,
        action_idx: usize,
        form: Option<SnippetFormDraft>,
    },
    Memory {
        selected: usize,
    },
    Previews {
        selected: usize,
    },
    Screens {
        selected: usize,
        action_input: Option<String>,
    },
    Plan {
        revision_idx: usize,
        scroll: usize,
        action_idx: usize,
    },
    Diff {
        selected_file: usize,
        scroll: usize,
        viewing_history: bool,
        action_idx: usize,
        confirm_revert: bool,
        commit_input: Option<String>,
    },
    Replay {
        scroll: usize,
        action_idx: usize,
    },
    Docs {
        selected: usize,
        viewing_page: Option<(String, String, usize)>,
    },
    Context {
        action_idx: usize,
    },
    Todos {
        selected: usize,
        goal_input: Option<String>,
    },
    Trace {
        scroll: usize,
    },
    HistorySearch {
        query: String,
        selected: usize,
    },
    Copy {
        selected: usize,
    },
    Doctor {
        selected: usize,
        daemon_latency_ms: Option<u64>,
    },
    Help,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct WorkdirRow {
    pub name: String,
    pub path: String,
    pub is_git_repo: bool,
    pub is_parent: bool,
}

#[derive(Debug, Clone)]
pub struct AutoClientToolCall {
    pub target_conversation_id: Option<String>,
    pub approval_id: String,
    pub tool_name: String,
    pub params: Value,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct MouseTextSelection {
    pub anchor: (u16, u16),
    pub head: (u16, u16),
    pub dragging: bool,
}

impl MouseTextSelection {
    /// Returns normalized `(start_col, start_row, end_col, end_row)` in reading order
    /// when a drag selection spans at least two positions.
    pub fn normalized_bounds(&self) -> Option<(u16, u16, u16, u16)> {
        if !self.dragging && self.anchor == self.head {
            return None;
        }
        let (ax, ay) = self.anchor;
        let (hx, hy) = self.head;
        if (ay, ax) <= (hy, hx) {
            Some((ax, ay, hx, hy))
        } else {
            Some((hx, hy, ax, ay))
        }
    }
}

pub struct AppState {
    pub base_url: String,
    pub agent: String,
    pub agent_info: Option<TideAgentInfo>,
    pub available_agents: Vec<TideAgentInfo>,
    pub gateway_models: Vec<String>,
    pub me: Option<TideMeProfile>,
    pub user_usage: Option<TideUserUsageResponse>,
    pub user_label: Option<String>,
    pub workdir: String,
    pub git_branch: Option<String>,
    pub git_is_repo: bool,
    pub model: String,
    pub mode: String,
    pub reasoning_effort: String,
    pub dev_watch_active: bool,

    pub conversation_id: Option<String>,
    pub title: String,
    pub status: RuntimeStatus,
    pub compacting_context: bool,
    pub last_seq: u64,

    pub turns: Vec<TurnRecord>,
    pub expand_steps: bool,
    pub show_work_override: Option<bool>,
    pub auto_approve_session: bool,
    pub permission_rules: Vec<crate::os_tools::PermissionRule>,
    pub git_diff_stat: (usize, usize, usize),
    pub slash_category_idx: usize,
    pub voice_status_banner: Option<(String, String, u64)>,

    pub goal: Option<String>,
    pub todos: Vec<TideTodoItem>,
    pub active_turn_has_todos: bool,

    pub queue: Vec<TideQueueItem>,
    pub context_window: Option<TideContextWindow>,
    pub session_usage: Option<TideRunUsage>,
    pub changed_files: BTreeMap<String, String>,
    pub diff_files: Vec<TideWorkspaceDiffFile>,
    pub raw_diff: Option<String>,
    pub file_history: Vec<TideFileHistoryEntry>,
    pub workspace_files: Vec<TideWorkspaceFileEntry>,
    pub files_filter_query: String,
    pub user_skills: Vec<TideUserSkill>,
    pub snippets: Vec<TidePromptSnippet>,
    pub connectors: Vec<TideConnector>,
    pub mcp_servers: Vec<TideManagedMcpServer>,
    pub mcp_probes: BTreeMap<String, TideMcpProbeResult>,
    pub gh_cli_login: Option<String>,
    pub app_secrets: BTreeMap<String, String>,
    pub knowledge_bases: Vec<TideKnowledgeBase>,
    pub kb_documents: Vec<TideKnowledgeDocument>,
    pub agent_docs: Vec<TideAgentDocEntry>,
    pub replay_report: Option<TideReplayResponse>,
    pub subagent_runs: Vec<TideRunView>,
    pub tool_screens: Vec<TideToolScreen>,
    pub pending_attachments: Vec<TideAttachment>,
    pub background_tasks: BTreeMap<String, TideBackgroundTaskRecord>,
    pub previews: BTreeMap<String, TidePreviewRecord>,
    pub widgets: BTreeMap<String, TideWidgetRecord>,
    pub memory: Option<TideConversationMemory>,
    pub pins: Vec<TideMessagePin>,

    pub pending_interaction: Option<PendingInteraction>,
    pub plans: Vec<PlanRevisionRecord>,
    pub pending_auto_client_tools: Vec<AutoClientToolCall>,
    pub handled_approval_ids: BTreeSet<String>,

    pub conversations: Vec<TideConversationListItem>,
    pub conversations_next_cursor: Option<String>,
    pub sessions_filter_query: String,
    pub unread_conversations: BTreeSet<String>,

    pub active_drawer: Option<ActiveDrawer>,
    pub popup_selection: usize,
    pub status_notice: Option<(String, Instant)>,
    pub pending_auth_abort: bool,
    pub orb_tick: usize,
    pub shimmer_tick: usize,
    pub chat_scroll_from_bottom: usize,
    pub anchor_latest_turn: bool,
    pub local_shell_blocks: Vec<(usize, String, String, i32)>,
    pub mouse_selection: Option<MouseTextSelection>,
}

impl AppState {
    pub fn new(
        base_url: String,
        agent: String,
        workdir: String,
        git_branch: Option<String>,
        model: String,
        mode: String,
        unread_conversations: BTreeSet<String>,
    ) -> Self {
        let git_is_repo = git_branch.is_some();
        Self {
            base_url,
            agent,
            agent_info: None,
            available_agents: Vec::new(),
            gateway_models: Vec::new(),
            me: None,
            user_usage: None,
            user_label: None,
            workdir,
            git_branch,
            git_is_repo,
            model,
            mode,
            reasoning_effort: String::new(),
            dev_watch_active: false,
            conversation_id: None,
            title: String::new(),
            status: RuntimeStatus::Idle,
            compacting_context: false,
            last_seq: 0,
            turns: Vec::new(),
            expand_steps: false,
            show_work_override: None,
            auto_approve_session: false,
            permission_rules: Vec::new(),
            git_diff_stat: (0, 0, 0),
            slash_category_idx: 0,
            voice_status_banner: None,
            goal: None,
            todos: Vec::new(),
            active_turn_has_todos: false,
            queue: Vec::new(),
            context_window: None,
            session_usage: None,
            changed_files: BTreeMap::new(),
            diff_files: Vec::new(),
            raw_diff: None,
            file_history: Vec::new(),
            workspace_files: Vec::new(),
            files_filter_query: String::new(),
            user_skills: Vec::new(),
            snippets: Vec::new(),
            connectors: Vec::new(),
            mcp_servers: Vec::new(),
            mcp_probes: BTreeMap::new(),
            gh_cli_login: None,
            app_secrets: BTreeMap::new(),
            knowledge_bases: Vec::new(),
            kb_documents: Vec::new(),
            agent_docs: Vec::new(),
            replay_report: None,
            subagent_runs: Vec::new(),
            tool_screens: Vec::new(),
            pending_attachments: Vec::new(),
            background_tasks: BTreeMap::new(),
            previews: BTreeMap::new(),
            widgets: BTreeMap::new(),
            memory: None,
            pins: Vec::new(),
            pending_interaction: None,
            plans: Vec::new(),
            pending_auto_client_tools: Vec::new(),
            handled_approval_ids: BTreeSet::new(),
            conversations: Vec::new(),
            conversations_next_cursor: None,
            sessions_filter_query: String::new(),
            unread_conversations,
            active_drawer: None,
            popup_selection: 0,
            status_notice: None,
            pending_auth_abort: false,
            orb_tick: 0,
            shimmer_tick: 0,
            chat_scroll_from_bottom: 0,
            anchor_latest_turn: false,
            local_shell_blocks: Vec::new(),
            mouse_selection: None,
        }
    }

    // ========================================================================
    // Manifest-Driven Adaptive Capabilities (`app.yaml` -> Coding vs Chat/RAG)
    // ========================================================================

    pub fn app_display_name(&self) -> String {
        if let Some(name) = self
            .agent_info
            .as_ref()
            .map(|a| a.name.trim())
            .filter(|s| !s.is_empty())
        {
            return name.to_string();
        }
        if self.agent == "tide-build" || self.agent == "build" {
            "Tide Build".to_string()
        } else {
            self.agent.clone()
        }
    }

    pub fn app_greeting(&self) -> Option<&str> {
        self.agent_info
            .as_ref()
            .and_then(|a| a.interface.as_ref())
            .and_then(|i| i.greeting.as_deref())
            .filter(|s| !s.trim().is_empty())
    }

    pub fn quick_prompts(&self) -> &[TideQuickPrompt] {
        self.agent_info
            .as_ref()
            .and_then(|a| a.interface.as_ref())
            .map(|i| i.quick_prompts.as_slice())
            .unwrap_or(&[])
    }

    /// Determines whether the opened `app.yaml` is a workspace/coding application (like Tide Build)
    /// or a pure conversational / assistant / RAG / business application.
    pub fn is_coding_app(&self) -> bool {
        let Some(ref info) = self.agent_info else {
            return matches!(self.agent.as_str(), "tide-build" | "build" | "tidecode")
                || self.agent.contains("code")
                || self.agent.contains("build");
        };
        if let Some(ref iface) = info.interface {
            if let Some(ref feat) = iface.features {
                if feat.workspace == Some(false) {
                    return false;
                }
                if feat.workspace == Some(true) {
                    return true;
                }
            }
            if let Some(ref wm) = iface.workdir_mode {
                if wm.eq_ignore_ascii_case("none") {
                    return false;
                }
                if matches!(
                    wm.to_lowercase().as_str(),
                    "required" | "auto" | "optional" | "workspace"
                ) {
                    return true;
                }
            }
        }
        info.category.as_deref().is_some_and(|c| {
            c.eq_ignore_ascii_case("coding") || c.eq_ignore_ascii_case("developer")
        }) || matches!(info.id.as_str(), "tide-build" | "tidecode")
    }

    /// Whether internal tool step traces should be rendered in chat by default.
    /// Respects `interface.features.show_work` so consumer chat apps can hide tool internals while
    /// coding apps show live file edits and command execution cleanly.
    pub fn show_work_enabled(&self) -> bool {
        if let Some(ov) = self.show_work_override {
            return ov;
        }
        if self.expand_steps {
            return true;
        }
        self.agent_info
            .as_ref()
            .and_then(|a| a.interface.as_ref())
            .and_then(|i| i.features.as_ref())
            .and_then(|f| f.show_work)
            .unwrap_or_else(|| self.is_coding_app())
    }

    pub fn has_thinking_feature(&self) -> bool {
        self.agent_info
            .as_ref()
            .and_then(|a| a.interface.as_ref())
            .and_then(|i| i.features.as_ref())
            .and_then(|f| f.thinking)
            .unwrap_or(true)
    }

    pub fn has_user_skills_feature(&self) -> bool {
        self.agent_info
            .as_ref()
            .and_then(|a| a.interface.as_ref())
            .and_then(|i| i.features.as_ref())
            .and_then(|f| f.user_skills)
            .unwrap_or(true)
    }

    pub fn has_attachments_feature(&self) -> bool {
        self.agent_info
            .as_ref()
            .and_then(|a| a.interface.as_ref())
            .and_then(|i| i.attachments.as_ref())
            .and_then(|att| att.enabled)
            .unwrap_or(true)
    }

    pub fn advertised_client_tools(&self) -> Vec<String> {
        let mut tools = Vec::new();
        if let Some(iface) = self.agent_info.as_ref().and_then(|a| a.interface.as_ref()) {
            for ct in &iface.client_tools {
                if !ct.name.is_empty() && !tools.contains(&ct.name) {
                    tools.push(ct.name.clone());
                }
            }
        }
        if self.is_coding_app() {
            for builtin in ["open_file", "open_diff", "open_preview"] {
                if !tools.iter().any(|t| t == builtin) {
                    tools.push(builtin.to_string());
                }
            }
        }
        tools
    }

    pub fn set_notice(&mut self, msg: impl Into<String>) {
        self.status_notice = Some((msg.into(), Instant::now()));
    }

    pub fn active_notice(&self) -> Option<&str> {
        self.status_notice.as_ref().and_then(|(msg, at)| {
            if at.elapsed().as_secs() < 5 {
                Some(msg.as_str())
            } else {
                None
            }
        })
    }

    pub fn available_modes(&self) -> Vec<TideAgentMode> {
        if let Some(iface) = self.agent_info.as_ref().and_then(|i| i.interface.as_ref()) {
            return iface.modes.clone();
        }
        if self.agent != "tide-build" && self.agent != "tidecode" {
            return Vec::new();
        }
        vec![
            TideAgentMode {
                id: "plan".into(),
                label: Some("Plan".into()),
                description: Some("Read-only exploration & structured blueprint".into()),
                accent: Some("cyan".into()),
                default: false,
            },
            TideAgentMode {
                id: "build".into(),
                label: Some("Build".into()),
                description: Some("Full code editing, shell execution & sub-agents".into()),
                accent: Some("blue".into()),
                default: true,
            },
            TideAgentMode {
                id: "review".into(),
                label: Some("Review".into()),
                description: Some("Read-only diff & security audit with test execution".into()),
                accent: Some("amber".into()),
                default: false,
            },
        ]
    }

    pub fn active_mode_spec(&self) -> Option<TideAgentMode> {
        let modes = self.available_modes();
        modes
            .iter()
            .find(|m| m.id.eq_ignore_ascii_case(&self.mode))
            .cloned()
            .or_else(|| modes.into_iter().next())
    }

    pub fn cycle_mode(&mut self) -> Option<String> {
        let modes = self.available_modes();
        if modes.is_empty() {
            return None;
        }
        let idx = modes
            .iter()
            .position(|m| m.id.eq_ignore_ascii_case(&self.mode))
            .map(|i| (i + 1) % modes.len())
            .unwrap_or(0);
        self.mode = modes[idx].id.clone();
        Some(
            modes[idx]
                .label
                .clone()
                .unwrap_or_else(|| self.mode.clone()),
        )
    }

    pub fn sync_mode_and_model_from_manifest(&mut self) {
        let Some(ref info) = self.agent_info else {
            return;
        };
        let Some(ref iface) = info.interface else {
            return;
        };
        if iface.modes.is_empty() {
            self.mode.clear();
        } else if self.mode.is_empty()
            || !iface
                .modes
                .iter()
                .any(|m| m.id.eq_ignore_ascii_case(&self.mode))
        {
            self.mode = iface
                .default_mode
                .clone()
                .or_else(|| iface.modes.iter().find(|m| m.default).map(|m| m.id.clone()))
                .or_else(|| iface.modes.first().map(|m| m.id.clone()))
                .unwrap_or_default();
        }
        let valid_manifest_models: Vec<&TideAgentModel> = iface
            .models
            .iter()
            .filter(|m| {
                let clean = m.id.trim();
                !clean.is_empty()
                    && !clean.contains("{{")
                    && (self.gateway_models.is_empty()
                        || self.gateway_models.iter().any(|gm| gm == clean))
            })
            .collect();

        if self.model.contains("{{") {
            self.model.clear();
        }

        if !valid_manifest_models.is_empty()
            && !valid_manifest_models.iter().any(|m| m.id == self.model)
        {
            if let Some(def_m) = valid_manifest_models
                .iter()
                .copied()
                .find(|m| m.default)
                .or_else(|| valid_manifest_models.first().copied())
            {
                self.model = def_m.id.clone();
            }
        } else if self.model.trim().is_empty() {
            if let Some(first_gw) = self.gateway_models.first() {
                self.model = first_gw.clone();
            }
        }
    }

    pub fn reset_conversation(&mut self) {
        self.conversation_id = None;
        self.title.clear();
        self.status = RuntimeStatus::Idle;
        self.compacting_context = false;
        self.last_seq = 0;
        self.turns.clear();
        self.expand_steps = false;
        self.chat_scroll_from_bottom = 0;
        self.anchor_latest_turn = false;
        self.local_shell_blocks.clear();
        self.mouse_selection = None;
        self.goal = None;
        self.todos.clear();
        self.active_turn_has_todos = false;
        self.queue.clear();
        self.context_window = None;
        self.session_usage = None;
        self.changed_files.clear();
        self.diff_files.clear();
        self.raw_diff = None;
        self.file_history.clear();
        self.replay_report = None;
        self.subagent_runs.clear();
        self.tool_screens.clear();
        self.background_tasks.clear();
        self.previews.clear();
        self.widgets.clear();
        self.memory = None;
        self.pins.clear();
        self.pending_interaction = None;
        self.plans.clear();
        self.pending_auto_client_tools.clear();
        self.handled_approval_ids.clear();
        self.active_drawer = None;
    }

    pub fn start_optimistic_turn_with_attachments(
        &mut self,
        prompt: String,
        attachments: Vec<TideAttachment>,
    ) {
        self.status = RuntimeStatus::Running;
        self.active_turn_has_todos = false;
        self.pending_interaction = None;
        self.chat_scroll_from_bottom = 0;
        self.anchor_latest_turn = true;
        let mut tr = TurnRecord::new(Some(prompt));
        tr.attachments = attachments;
        self.turns.push(tr);
    }

    pub fn active_background_counts(&self) -> (usize, usize) {
        let bg = self
            .background_tasks
            .values()
            .filter(|t| matches!(t.status.as_str(), "running" | "starting" | "queued"))
            .count();
        let subs_from_turn = self
            .turns
            .last()
            .map(|t| {
                t.steps
                    .iter()
                    .filter(
                        |s| matches!(s, AgentStepItem::Subagent(sub) if sub.status == "running"),
                    )
                    .count()
            })
            .unwrap_or(0);
        let subs_from_runs = self
            .subagent_runs
            .iter()
            .filter(|r| r.status == "running")
            .count();
        (bg, subs_from_turn.max(subs_from_runs))
    }

    pub fn last_assistant_message_ref(&self) -> Option<(String, String)> {
        for turn in self.turns.iter().rev() {
            let body = if !turn.trailing_text.trim().is_empty() {
                turn.trailing_text.trim()
            } else if !turn.lead_in_text.trim().is_empty() {
                turn.lead_in_text.trim()
            } else {
                continue;
            };
            let id = turn
                .assistant_message_id
                .clone()
                .or_else(|| turn.user_seq.map(|s| format!("seq_{}", s + 1)))
                .unwrap_or_else(|| "latest".to_string());
            return Some((id, truncate_one_line(body, 140)));
        }
        None
    }

    pub fn build_workdir_rows(
        parent: Option<&str>,
        dirs: &[TideWorkspaceDirectoryEntry],
    ) -> Vec<WorkdirRow> {
        let mut rows = Vec::new();
        if let Some(p) = parent.filter(|s| !s.is_empty()) {
            rows.push(WorkdirRow {
                name: ".. (parent directory)".to_string(),
                path: p.to_string(),
                is_git_repo: false,
                is_parent: true,
            });
        }
        for d in dirs {
            rows.push(WorkdirRow {
                name: d.name.clone(),
                path: d.path.clone(),
                is_git_repo: d.is_git_repo,
                is_parent: false,
            });
        }
        rows
    }

    fn current_turn_mut(&mut self) -> &mut TurnRecord {
        if self.turns.is_empty()
            || !matches!(
                self.turns.last().map(|t| t.status),
                Some(TurnLifecycle::Running)
            )
        {
            self.turns.push(TurnRecord::new(None));
        }
        self.turns.last_mut().expect("turn exists")
    }

    pub fn apply_conversation_summary(&mut self, summary: &TideConversationSummary) {
        if !summary.id.is_empty() {
            self.conversation_id = Some(summary.id.clone());
            self.unread_conversations.remove(&summary.id);
        }
        if !summary.title.trim().is_empty() {
            self.title = summary.title.clone();
        }
        if let Some(ref m) = summary.model.as_deref().filter(|s| !s.is_empty()) {
            self.model = (*m).to_string();
        }
        if let Some(ref mode) = summary.mode.as_deref().filter(|s| !s.is_empty()) {
            self.mode = (*mode).to_string();
        }
        if let Some(ref eff) = summary.reasoning_effort {
            self.reasoning_effort = eff.clone();
        }
        if let Some(ref wd) = summary.workdir.as_deref().filter(|s| !s.is_empty()) {
            self.workdir = (*wd).to_string();
        }
        if let Some(ref git) = summary.git {
            self.git_is_repo = git.is_repo;
            if let Some(ref branch) = git.branch.as_deref().filter(|s| !s.is_empty()) {
                self.git_branch = Some((*branch).to_string());
            }
        }
        if let Some(seq) = summary.last_seq {
            self.last_seq = self.last_seq.max(seq);
        }
        if let Some(ref cw) = summary.context_window {
            self.compacting_context = cw.compacting;
            if cw.used_tokens > 0 || self.context_window.is_none() {
                self.context_window = Some(cw.clone());
            }
        }
        if let Some(ref u) = summary.usage {
            self.session_usage = Some(u.clone());
        }
        if let Some(ref g) = summary.goal.as_deref().filter(|s| !s.is_empty()) {
            self.goal = Some((*g).to_string());
        }
        if !summary.todos.is_empty() {
            self.todos = summary.todos.clone();
        }
        self.queue = summary.queue.clone();
        for p in &summary.previews {
            if !p.id.is_empty() {
                self.previews.insert(p.id.clone(), p.clone());
            }
        }
        for w in &summary.widgets {
            if !w.id.is_empty() {
                self.widgets.insert(w.id.clone(), w.clone());
            }
        }

        // Hydrate any currently pending approval (main conversation OR `child_approvals` from sub-agents!)
        if self.pending_interaction.is_none() {
            for pending in summary.parsed_pending_approvals() {
                if !self.handled_approval_ids.contains(&pending.id) {
                    if let Ok(val) = serde_json::to_value(&pending) {
                        self.ingest_approval_requested(&val, None, None);
                        break;
                    }
                }
            }
        }
        if self.pending_interaction.is_none() {
            for child in &summary.child_approvals {
                if !self.handled_approval_ids.contains(&child.approval.id) {
                    if let Ok(val) = serde_json::to_value(&child.approval) {
                        let sub_lbl = format!("{}#{}", child.agent, child.run);
                        self.ingest_approval_requested(
                            &val,
                            Some(child.conversation.clone()),
                            Some(sub_lbl),
                        );
                        break;
                    }
                }
            }
        }

        if let Some(ref qb) = summary.quota_block {
            let counter = qb.counter.as_deref().unwrap_or("quota");
            let period = qb.period.as_deref().unwrap_or("period");
            let used = qb.used.map(format_tokens).unwrap_or_else(|| "?".into());
            let lim = qb.limit.map(format_tokens).unwrap_or_else(|| "?".into());
            let reset_suffix = qb
                .resets_at
                .as_deref()
                .map(|r| format!(" (resets {r})"))
                .unwrap_or_default();
            let plan_suffix = qb
                .plan
                .as_deref()
                .or(qb.scope.as_deref())
                .map(|p| format!(" [{p}]"))
                .unwrap_or_default();
            self.status_notice = Some((
                format!(
                    "Quota limit reached{plan_suffix}: {counter} ({period}) {used} / {lim}{reset_suffix}"
                ),
                Instant::now(),
            ));
        }

        match summary.status.as_str() {
            "running" => self.status = RuntimeStatus::Running,
            "waiting_approval" if self.pending_interaction.is_some() => {
                self.status = RuntimeStatus::WaitingApproval;
            }
            "failed" => self.status = RuntimeStatus::Error,
            _ if self.status != RuntimeStatus::Running => {
                self.status = RuntimeStatus::Idle;
            }
            _ => {}
        }
    }

    pub fn apply_context_inspect(&mut self, inspect: TideContextInspectResponse) {
        let prev = self.context_window.clone().unwrap_or_default();
        let max_tok = inspect
            .window
            .filter(|w| *w > 0)
            .or_else(|| inspect.limit.filter(|l| *l > 0))
            .or(prev.max_tokens);
        let limit_tok = inspect.limit.filter(|l| *l > 0).or(prev.limit);
        let denom = limit_tok.or(max_tok);
        let ratio = inspect.pressure.filter(|p| *p > 0.0).or_else(|| {
            denom
                .filter(|d| *d > 0)
                .map(|d| inspect.tokens as f64 / d as f64)
        });
        self.compacting_context = false;
        self.context_window = Some(TideContextWindow {
            used_tokens: if inspect.tokens > 0 {
                inspect.tokens
            } else {
                prev.used_tokens
            },
            max_tokens: max_tok,
            limit: limit_tok,
            available: inspect.available.or(prev.available),
            ratio: ratio.or(prev.ratio),
            compact_at: inspect.compact_at.or(prev.compact_at),
            window_known: inspect.window_known.or(prev.window_known),
            compactions: inspect.compactions.max(prev.compactions),
            compacting: false,
            breakdown: inspect.breakdown.or(prev.breakdown),
        });
    }

    /// Folds a single `/v1` SSE frame into `AppState`.
    pub fn reduce_sse_envelope(&mut self, env: TideSseEnvelope) {
        if let Some(seq) = env.data.get("seq").and_then(Value::as_u64) {
            self.last_seq = self.last_seq.max(seq);
        }

        let path_vec: Vec<String> = env
            .data
            .get("path")
            .and_then(Value::as_array)
            .map(|arr| {
                arr.iter()
                    .filter_map(Value::as_str)
                    .map(str::to_string)
                    .collect()
            })
            .unwrap_or_default();
        let is_subagent_frame = !path_vec.is_empty();

        match env.event_type.as_str() {
            "conversation" => {
                let target = env.data.get("conversation").unwrap_or(&env.data);
                if let Ok(summary) =
                    serde_json::from_value::<TideConversationSummary>(target.clone())
                {
                    self.apply_conversation_summary(&summary);
                }
            }
            "turn.started" if !is_subagent_frame => {
                self.status = RuntimeStatus::Running;
                let at = env
                    .data
                    .get("at")
                    .and_then(Value::as_str)
                    .map(str::to_string);
                let turn = self.current_turn_mut();
                if turn.started_iso.is_none() {
                    turn.started_iso = at;
                }
            }
            "thinking.delta" if !is_subagent_frame => {
                let delta = env
                    .data
                    .get("text")
                    .and_then(Value::as_str)
                    .unwrap_or_default();
                if delta.is_empty() {
                    return;
                }
                self.status = RuntimeStatus::Running;
                let turn = self.current_turn_mut();
                let distilled = match turn.steps.last_mut() {
                    Some(AgentStepItem::Reasoning(r)) if r.streaming => {
                        r.text.push_str(delta);
                        distill_thought_into_focus_goal(&r.text, true)
                    }
                    _ => {
                        turn.focus_from_reasoning = false;
                        let goal = distill_thought_into_focus_goal(delta, true);
                        turn.steps
                            .push(AgentStepItem::Reasoning(ReasoningStepRecord {
                                text: delta.to_string(),
                                streaming: true,
                                started_at: Instant::now(),
                                duration_ms: None,
                            }));
                        goal
                    }
                };
                if let Some(goal) = distilled {
                    turn.focus_goal = Some(goal);
                    turn.focus_from_reasoning = true;
                }
            }
            "text.delta" if !is_subagent_frame => {
                let delta = env
                    .data
                    .get("text")
                    .and_then(Value::as_str)
                    .unwrap_or_default();
                if delta.is_empty() {
                    return;
                }
                self.status = RuntimeStatus::Running;
                let turn = self.current_turn_mut();
                close_streaming_reasoning(&mut turn.steps);
                if turn.action_step_count() == 0 {
                    turn.lead_in_text.push_str(delta);
                } else {
                    turn.trailing_text.push_str(delta);
                }
            }
            "message" if !is_subagent_frame => {
                let role = env
                    .data
                    .get("role")
                    .and_then(Value::as_str)
                    .unwrap_or_default();
                let content = env
                    .data
                    .get("content")
                    .and_then(Value::as_str)
                    .unwrap_or_default();
                let seq = env.data.get("seq").and_then(Value::as_u64);

                if role == "user" {
                    if let Some(last) = self.turns.last_mut() {
                        if last.user_prompt.as_deref() == Some(content) && last.user_seq.is_none() {
                            last.user_seq = seq;
                            return;
                        }
                        if last.user_prompt.is_none()
                            && last.steps.is_empty()
                            && last.lead_in_text.is_empty()
                        {
                            last.user_prompt = Some(content.to_string());
                            last.user_seq = seq;
                            return;
                        }
                    }
                    let mut tr = TurnRecord::new(Some(content.to_string()));
                    tr.user_seq = seq;
                    self.turns.push(tr);
                } else if role == "assistant" && !content.is_empty() {
                    let turn = self.current_turn_mut();
                    close_streaming_reasoning(&mut turn.steps);
                    if turn.action_step_count() == 0 && turn.lead_in_text.is_empty() {
                        turn.lead_in_text = content.to_string();
                    } else if turn.action_step_count() > 0 && turn.trailing_text.is_empty() {
                        turn.trailing_text = content.to_string();
                    }
                }
            }
            "tool.call" if is_subagent_frame => {
                let name = env
                    .data
                    .get("name")
                    .or_else(|| env.data.get("tool"))
                    .and_then(Value::as_str)
                    .unwrap_or("tool");
                let args = env.data.get("arguments").cloned().unwrap_or(Value::Null);
                let (label, _) = format_tool_call_label(name, &args);
                if let Some(turn) = self.turns.last_mut() {
                    for step in turn.steps.iter_mut().rev() {
                        if let AgentStepItem::Subagent(sub) = step {
                            if sub.status == "running" {
                                sub.current_tool = Some(label);
                                break;
                            }
                        }
                    }
                }
            }
            "tool.call" if !is_subagent_frame => {
                let id = env
                    .data
                    .get("id")
                    .and_then(Value::as_str)
                    .unwrap_or_default()
                    .to_string();
                let name = env
                    .data
                    .get("name")
                    .or_else(|| env.data.get("tool"))
                    .and_then(Value::as_str)
                    .unwrap_or("tool")
                    .to_string();
                if is_hidden_todo_tool(&name) {
                    return;
                }
                let server = env
                    .data
                    .get("server")
                    .and_then(Value::as_str)
                    .filter(|s| !s.is_empty())
                    .map(str::to_string);
                let args = env.data.get("arguments").cloned().unwrap_or(Value::Null);
                let (mut label, mut file_path) = format_tool_call_label(&name, &args);
                if let Some(ref srv) = server {
                    label = format!("[{srv}] {label}");
                }
                let detail = env
                    .data
                    .get("intent")
                    .and_then(Value::as_str)
                    .map(str::to_string);
                let (
                    synth_diff,
                    shell_command,
                    extracted_path,
                    scope_detail,
                    args_preview,
                    change_kind,
                ) = extract_tool_call_metadata(&name, &args, None);
                if file_path.is_none() {
                    file_path = extracted_path;
                }
                let (additions, deletions) = synth_diff
                    .as_deref()
                    .map(count_diff_lines)
                    .unwrap_or((0, 0));

                self.status = RuntimeStatus::Running;
                let turn = self.current_turn_mut();
                if let Some(AgentStepItem::Reasoning(r)) = turn.steps.last() {
                    if r.streaming {
                        if let Some(goal) = distill_thought_into_focus_goal(&r.text, false) {
                            turn.focus_goal = Some(goal);
                            turn.focus_from_reasoning = true;
                        }
                    }
                }
                close_streaming_reasoning(&mut turn.steps);
                let has_sibling_running_tool = turn.steps.iter().any(
                    |s| matches!(s, AgentStepItem::Tool(t) if t.status == StepStatus::Running),
                );
                if detail.as_deref().is_some_and(|d| !d.trim().is_empty())
                    || (!turn.focus_from_reasoning && !has_sibling_running_tool)
                {
                    turn.focus_goal = Some(synthesize_goal_from_tool_args(
                        &name,
                        &args,
                        server.as_deref(),
                        detail.as_deref(),
                    ));
                }
                let is_passive_ui_tool = matches!(
                    strip_module_prefix(&name),
                    "open_file" | "open_diff" | "open_preview"
                );
                if !is_passive_ui_tool {
                    promote_intermediate_trailing_text(turn);
                }

                turn.steps.push(AgentStepItem::Tool(ToolStepRecord {
                    id,
                    name,
                    label,
                    server,
                    detail,
                    progress_tail: None,
                    progress_lines: Vec::new(),
                    live_tokens: None,
                    output_preview: None,
                    diff: synth_diff,
                    error: None,
                    additions,
                    deletions,
                    file_path,
                    shell_command,
                    scope_detail,
                    args_preview,
                    change_kind,
                    screen_uri: None,
                    status: StepStatus::Running,
                    started_at: Instant::now(),
                    duration_ms: None,
                    expanded: false,
                }));
            }
            "tool.progress" if !is_subagent_frame => {
                let id = env
                    .data
                    .get("id")
                    .and_then(Value::as_str)
                    .unwrap_or_default();
                let intent = env
                    .data
                    .get("intent")
                    .and_then(Value::as_str)
                    .map(str::trim)
                    .filter(|s| !s.is_empty());
                let detail = env.data.get("detail").and_then(Value::as_str);
                let output = env.data.get("output").and_then(Value::as_str);
                let live_tok = env.data.get("live_tokens").and_then(Value::as_u64);

                if let Some(turn) = self.turns.last_mut() {
                    if let Some(intent_text) = intent {
                        close_streaming_reasoning(&mut turn.steps);
                        turn.focus_goal = Some(intent_text.to_string());
                    }
                    for step in turn.steps.iter_mut().rev() {
                        if let AgentStepItem::Tool(t) = step {
                            if t.id == id {
                                if let Some(intent_text) = intent {
                                    t.detail = Some(intent_text.to_string());
                                } else if let Some(d) = detail.filter(|s| !s.is_empty()) {
                                    t.detail = Some(d.to_string());
                                }
                                if let Some(lt) = live_tok {
                                    t.live_tokens = Some(lt);
                                }
                                if let Some(out) = output.filter(|s| !s.trim().is_empty()) {
                                    let cleaned = crate::input::sanitize_pasted_text(out);
                                    for ln in cleaned.lines() {
                                        let tr = ln.trim_end();
                                        if !tr.trim().is_empty() {
                                            if t.progress_lines.last().map(String::as_str)
                                                != Some(tr)
                                            {
                                                t.progress_lines.push(truncate_one_line(tr, 140));
                                                if t.progress_lines.len() > 24 {
                                                    t.progress_lines.remove(0);
                                                }
                                            }
                                            t.progress_tail =
                                                Some(truncate_one_line(tr.trim(), 96));
                                        }
                                    }
                                }
                                break;
                            }
                        }
                    }
                }
            }
            "tool.result" if !is_subagent_frame => {
                let id = env
                    .data
                    .get("id")
                    .and_then(Value::as_str)
                    .unwrap_or_default()
                    .to_string();
                let name = env
                    .data
                    .get("name")
                    .or_else(|| env.data.get("tool"))
                    .and_then(Value::as_str)
                    .unwrap_or_default()
                    .to_string();
                if is_hidden_todo_tool(&name) {
                    return;
                }
                let status_str = env
                    .data
                    .get("status")
                    .and_then(Value::as_str)
                    .unwrap_or("completed");
                let wire_dur = env.data.get("duration_ms").and_then(Value::as_u64);
                let diff = env
                    .data
                    .get("diff")
                    .and_then(Value::as_str)
                    .filter(|s| !s.trim().is_empty())
                    .map(str::to_string);
                let error = env
                    .data
                    .get("error")
                    .and_then(Value::as_str)
                    .filter(|s| !s.trim().is_empty())
                    .map(str::to_string);
                let output = env
                    .data
                    .get("output")
                    .and_then(Value::as_str)
                    .filter(|s| !s.trim().is_empty())
                    .map(|s| preview_multiline(&crate::input::sanitize_pasted_text(s), 80));

                let mut screen_uri: Option<String> = None;
                if let Some(scr) = env.data.get("screen") {
                    if let Some(uri) = scr
                        .get("uri")
                        .and_then(Value::as_str)
                        .filter(|s| !s.is_empty())
                    {
                        screen_uri = Some(uri.to_string());
                        self.tool_screens.push(TideToolScreen {
                            call_id: id.clone(),
                            tool: name.clone(),
                            uri: uri.to_string(),
                            result: scr.get("result").cloned(),
                        });
                    }
                }

                let delivered: Vec<TideAttachment> = env
                    .data
                    .get("files")
                    .and_then(|v| serde_json::from_value(v.clone()).ok())
                    .unwrap_or_default();

                if let Some(turn) = self.turns.last_mut() {
                    for f in delivered {
                        if !turn.delivered_files.iter().any(|x| x.hash == f.hash) {
                            turn.delivered_files.push(f);
                        }
                    }
                    for step in turn.steps.iter_mut().rev() {
                        if let AgentStepItem::Tool(t) = step {
                            if t.id == id {
                                t.status = if status_str == "errored" || error.is_some() {
                                    StepStatus::Errored
                                } else {
                                    StepStatus::Completed
                                };
                                t.duration_ms =
                                    Some(wire_dur.filter(|d| *d > 0).unwrap_or_else(|| {
                                        t.started_at.elapsed().as_millis() as u64
                                    }));
                                if let Some(d) = diff {
                                    let (a, r) = count_diff_lines(&d);
                                    t.additions = a;
                                    t.deletions = r;
                                    if d.contains("+++ /dev/null")
                                        || d.contains("deleted file mode")
                                    {
                                        t.change_kind = Some(FileChangeKind::Deleted);
                                    } else if d.contains("--- /dev/null")
                                        || d.contains("new file mode")
                                        || d.contains("@@ -0,0 ")
                                    {
                                        t.change_kind = Some(FileChangeKind::Created);
                                    } else if t.change_kind.is_none() {
                                        t.change_kind = Some(FileChangeKind::Modified);
                                    }
                                    t.diff = Some(d);
                                }
                                t.error = error;
                                if output.is_some() {
                                    t.output_preview = output;
                                } else if !t.progress_lines.is_empty() && t.output_preview.is_none()
                                {
                                    t.output_preview = Some(t.progress_lines.join("\n"));
                                }
                                t.screen_uri = screen_uri;
                                t.progress_tail = None;
                                t.progress_lines.clear();
                                t.live_tokens = None;
                                let failed = t.status == StepStatus::Errored;
                                let fail_subj = if failed {
                                    Some(
                                        t.file_path
                                            .as_deref()
                                            .and_then(|p| p.rsplit('/').next())
                                            .map(str::to_string)
                                            .unwrap_or_else(|| {
                                                truncate_one_line(&describe_tool_step(t).target, 32)
                                            }),
                                    )
                                } else {
                                    None
                                };
                                turn.focus_from_reasoning = false;
                                if let Some(subj) = fail_subj {
                                    turn.focus_goal = Some(if subj.is_empty() {
                                        "Diagnosing tool error".to_string()
                                    } else {
                                        format!("Diagnosing error in {subj}")
                                    });
                                }
                                break;
                            }
                        }
                    }
                }
            }
            "agent.started" => {
                let run = env
                    .data
                    .get("run")
                    .and_then(Value::as_str)
                    .unwrap_or_default()
                    .to_string();
                let agent = env
                    .data
                    .get("child_agent")
                    .or_else(|| env.data.get("agent"))
                    .and_then(Value::as_str)
                    .unwrap_or("subagent")
                    .to_string();
                let child_conv = env
                    .data
                    .get("child_conversation")
                    .and_then(Value::as_str)
                    .filter(|s| !s.is_empty())
                    .map(str::to_string)
                    .or_else(|| {
                        self.conversation_id
                            .as_ref()
                            .filter(|_| !run.is_empty())
                            .map(|cid| format!("{cid}~{run}"))
                    });
                let task = env
                    .data
                    .get("task")
                    .and_then(Value::as_str)
                    .unwrap_or_default()
                    .to_string();
                if let Some(ref cc) = child_conv {
                    if !self.subagent_runs.iter().any(|r| r.run == run) {
                        self.subagent_runs.push(TideRunView {
                            run: run.clone(),
                            agent: agent.clone(),
                            conversation: cc.clone(),
                            status: "running".to_string(),
                            task: task.clone(),
                            ..Default::default()
                        });
                    }
                }
                let turn = self.current_turn_mut();
                close_streaming_reasoning(&mut turn.steps);
                promote_intermediate_trailing_text(turn);
                turn.steps.push(AgentStepItem::Subagent(SubagentStepRecord {
                    run_id: run,
                    agent,
                    child_conversation: child_conv,
                    task,
                    status: "running".to_string(),
                    tool_calls: 0,
                    current_tool: None,
                    duration_ms: 0,
                }));
            }
            "agent.progress" => {
                let run = env
                    .data
                    .get("run")
                    .and_then(Value::as_str)
                    .unwrap_or_default();
                let tc = env.data.get("tool_calls").and_then(Value::as_u64);
                let dur = env.data.get("duration_ms").and_then(Value::as_u64);
                let cur_tool = env
                    .data
                    .get("current_tool")
                    .and_then(Value::as_str)
                    .map(str::to_string);
                if let Some(rv) = self.subagent_runs.iter_mut().find(|r| r.run == run) {
                    if let Some(c) = tc {
                        rv.tool_calls = c;
                    }
                    if let Some(d) = dur {
                        rv.duration_ms = d;
                    }
                    rv.current_tool = cur_tool.clone();
                }
                if let Some(turn) = self.turns.last_mut() {
                    for step in turn.steps.iter_mut().rev() {
                        if let AgentStepItem::Subagent(sub) = step {
                            if sub.run_id == run {
                                if let Some(c) = tc {
                                    sub.tool_calls = c;
                                }
                                if let Some(d) = dur {
                                    sub.duration_ms = d;
                                }
                                sub.current_tool = cur_tool;
                                break;
                            }
                        }
                    }
                }
            }
            "agent.ended" => {
                let run = env
                    .data
                    .get("run")
                    .and_then(Value::as_str)
                    .unwrap_or_default();
                let status = env
                    .data
                    .get("status")
                    .and_then(Value::as_str)
                    .unwrap_or("completed")
                    .to_string();
                let tc = env.data.get("tool_calls").and_then(Value::as_u64);
                let dur = env.data.get("duration_ms").and_then(Value::as_u64);
                if let Some(rv) = self.subagent_runs.iter_mut().find(|r| r.run == run) {
                    rv.status = status.clone();
                    if let Some(c) = tc {
                        rv.tool_calls = c;
                    }
                    if let Some(d) = dur {
                        rv.duration_ms = d;
                    }
                    rv.current_tool = None;
                    rv.result = env
                        .data
                        .get("result")
                        .and_then(Value::as_str)
                        .map(str::to_string);
                    rv.error = env
                        .data
                        .get("error")
                        .and_then(Value::as_str)
                        .map(str::to_string);
                }
                if let Some(turn) = self.turns.last_mut() {
                    for step in turn.steps.iter_mut().rev() {
                        if let AgentStepItem::Subagent(sub) = step {
                            if sub.run_id == run {
                                sub.status = status;
                                if let Some(c) = tc {
                                    sub.tool_calls = c;
                                }
                                if let Some(d) = dur {
                                    sub.duration_ms = d;
                                }
                                sub.current_tool = None;
                                break;
                            }
                        }
                    }
                }
            }
            "plan.updated" if !is_subagent_frame => {
                if let Some(g) = env
                    .data
                    .get("goal")
                    .and_then(Value::as_str)
                    .filter(|s| !s.is_empty())
                {
                    self.goal = Some(g.to_string());
                }
                if let Some(todo_val) = env.data.get("todo") {
                    if let Ok(todo) = serde_json::from_value::<TideTodoItem>(todo_val.clone()) {
                        self.active_turn_has_todos = true;
                        if let Some(existing) = self.todos.iter_mut().find(|t| t.id == todo.id) {
                            *existing = todo;
                        } else {
                            self.todos.push(todo);
                        }
                    }
                }
            }
            "mode.changed" if !is_subagent_frame => {
                if let Some(mode) = env
                    .data
                    .get("mode")
                    .and_then(Value::as_str)
                    .filter(|s| !s.is_empty())
                {
                    self.mode = mode.to_string();
                    let label = env
                        .data
                        .get("label")
                        .and_then(Value::as_str)
                        .unwrap_or(mode);
                    self.set_notice(format!("Mode switched to {label}"));
                    if matches!(
                        self.pending_interaction.as_ref().map(|p| &p.kind),
                        Some(InteractionKind::ModeSwitch { .. })
                    ) {
                        self.pending_interaction = None;
                    }
                }
            }
            "approval.requested" => {
                let target_conv = if is_subagent_frame {
                    env.data
                        .get("conversation")
                        .and_then(Value::as_str)
                        .filter(|s| !s.is_empty())
                        .map(str::to_string)
                } else {
                    None
                };
                let sub_lbl = if is_subagent_frame {
                    Some(path_vec.join(" > "))
                } else {
                    None
                };
                self.ingest_approval_requested(&env.data, target_conv, sub_lbl);
            }
            "approval.resolved" => {
                let id = env
                    .data
                    .get("id")
                    .and_then(Value::as_str)
                    .unwrap_or_default();
                let decision = env
                    .data
                    .get("decision")
                    .and_then(Value::as_str)
                    .unwrap_or_default();
                self.handled_approval_ids.insert(id.to_string());
                for plan in &mut self.plans {
                    if plan.approval_id == id && plan.status == PlanRevisionStatus::Pending {
                        plan.status = if decision == "denied" {
                            PlanRevisionStatus::ChangesRequested
                        } else {
                            PlanRevisionStatus::Approved
                        };
                    }
                }
                if self
                    .pending_interaction
                    .as_ref()
                    .is_some_and(|p| p.id == id)
                {
                    self.pending_interaction = None;
                    if self.status == RuntimeStatus::WaitingApproval {
                        self.status = RuntimeStatus::Running;
                    }
                }
            }
            "queue.updated" => {
                let action = env
                    .data
                    .get("action")
                    .and_then(Value::as_str)
                    .unwrap_or_default();
                match action {
                    "queued" => {
                        let id = env
                            .data
                            .get("id")
                            .or_else(|| env.data.get("client_message_id"))
                            .and_then(Value::as_str)
                            .unwrap_or_default()
                            .to_string();
                        let cid = env
                            .data
                            .get("client_message_id")
                            .and_then(Value::as_str)
                            .filter(|s| !s.is_empty())
                            .map(str::to_string);
                        let msg = env
                            .data
                            .get("message")
                            .and_then(Value::as_str)
                            .unwrap_or_default()
                            .to_string();
                        let pos = env
                            .data
                            .get("position")
                            .and_then(Value::as_u64)
                            .unwrap_or((self.queue.len() + 1) as u64)
                            as usize;
                        let attachment_count = env
                            .data
                            .get("attachment_count")
                            .and_then(Value::as_u64)
                            .map(|n| n as usize);
                        if !id.is_empty() {
                            if let Some(existing) = self.queue.iter_mut().find(|q| {
                                q.id == id
                                    || (cid.is_some()
                                        && (q.client_message_id == cid
                                            || Some(q.id.as_str()) == cid.as_deref()))
                            }) {
                                existing.id = id;
                                if cid.is_some() {
                                    existing.client_message_id = cid;
                                }
                                if !msg.is_empty() {
                                    existing.message = msg;
                                }
                                existing.position = pos;
                                if attachment_count.is_some() {
                                    existing.attachment_count = attachment_count;
                                }
                            } else {
                                self.queue.push(TideQueueItem {
                                    id,
                                    message: msg,
                                    position: pos,
                                    status: Some("queued".into()),
                                    client_message_id: cid,
                                    inject: false,
                                    attachment_count,
                                });
                            }
                        }
                    }
                    "started" | "cancelled" => {
                        let qid = env
                            .data
                            .get("id")
                            .and_then(Value::as_str)
                            .unwrap_or_default();
                        let cid = env
                            .data
                            .get("client_message_id")
                            .and_then(Value::as_str)
                            .unwrap_or_default();
                        self.queue.retain(|q| {
                            let match_qid = !qid.is_empty()
                                && (q.id == qid || q.client_message_id.as_deref() == Some(qid));
                            let match_cid = !cid.is_empty()
                                && (q.id == cid || q.client_message_id.as_deref() == Some(cid));
                            !match_qid && !match_cid
                        });
                        for (idx, item) in self.queue.iter_mut().enumerate() {
                            item.position = idx + 1;
                        }
                    }
                    "cleared" => self.queue.clear(),
                    _ => {}
                }
            }
            "file.changed" => {
                let path = env
                    .data
                    .get("path")
                    .and_then(Value::as_str)
                    .unwrap_or_default()
                    .to_string();
                let action = env
                    .data
                    .get("action")
                    .and_then(Value::as_str)
                    .unwrap_or("modified")
                    .to_string();
                if !path.is_empty() {
                    self.changed_files.insert(path, action);
                }
            }
            "task.updated" => {
                if let Ok(mut task) =
                    serde_json::from_value::<TideBackgroundTaskRecord>(env.data.clone())
                {
                    let tid = task.effective_id().to_string();
                    if !tid.is_empty() {
                        task.task_id = tid.clone();
                        self.background_tasks.insert(tid, task);
                    }
                }
            }
            "preview.updated" => {
                if let Ok(preview) = serde_json::from_value::<TidePreviewRecord>(env.data.clone()) {
                    if !preview.id.is_empty() {
                        if let Some(ref url) = preview.url.as_deref().filter(|u| !u.is_empty()) {
                            self.set_notice(format!("Preview ready: {url}"));
                        }
                        self.previews.insert(preview.id.clone(), preview);
                    }
                }
            }
            "widget.updated" => {
                if let Ok(widget) = serde_json::from_value::<TideWidgetRecord>(env.data.clone()) {
                    if !widget.id.is_empty() {
                        self.widgets.insert(widget.id.clone(), widget);
                    }
                }
            }
            "context" if !is_subagent_frame => {
                if let Ok(inspect) =
                    serde_json::from_value::<TideContextInspectResponse>(env.data.clone())
                {
                    self.apply_context_inspect(inspect);
                }
            }
            "context.compacting" if !is_subagent_frame => {
                self.compacting_context = true;
                if let Some(ref mut cw) = self.context_window {
                    cw.compacting = true;
                }
                self.set_notice("Compacting context window...");
            }
            "context.compacted" if !is_subagent_frame => {
                self.compacting_context = false;
                let cutoff = env
                    .data
                    .get("cutoff_seq")
                    .and_then(Value::as_u64)
                    .unwrap_or(0);
                if cutoff == 0 {
                    if let Some(ref mut cw) = self.context_window {
                        cw.compacting = false;
                    }
                } else {
                    if let Some(used) = env.data.get("used_tokens").and_then(Value::as_u64) {
                        let mut cw = self.context_window.clone().unwrap_or_default();
                        cw.used_tokens = used;
                        let denom = cw.limit.or(cw.max_tokens).unwrap_or(0);
                        if denom > 0 {
                            cw.available = Some(denom.saturating_sub(used));
                            cw.ratio = Some((used as f64) / (denom as f64));
                        }
                        cw.compactions += 1;
                        cw.compacting = false;
                        self.context_window = Some(cw);
                    } else if let Some(ref mut cw) = self.context_window {
                        cw.compactions += 1;
                        cw.compacting = false;
                    }
                    let freed = env
                        .data
                        .get("tokens_freed")
                        .and_then(Value::as_u64)
                        .unwrap_or(0);
                    if freed > 0 {
                        self.set_notice(format!(
                            "Context compacted (-{} tok)",
                            format_tokens(freed)
                        ));
                    } else {
                        self.set_notice("Context compacted");
                    }
                }
            }
            "usage.updated" if !is_subagent_frame => {
                if let Some(used) = env
                    .data
                    .get("used_tokens")
                    .and_then(Value::as_u64)
                    .filter(|u| *u > 0)
                {
                    let mut cw = self.context_window.clone().unwrap_or_default();
                    cw.used_tokens = used;
                    if let Some(max) = env
                        .data
                        .get("max_tokens")
                        .and_then(Value::as_u64)
                        .filter(|m| *m > 0)
                    {
                        cw.max_tokens = Some(max);
                    }
                    if let Some(r) = env.data.get("ratio").and_then(Value::as_f64) {
                        cw.ratio = Some(r);
                    }
                    self.context_window = Some(cw);
                }
                let mut su = self.session_usage.clone().unwrap_or_default();
                if let Some(inp) = env.data.get("input_tokens").and_then(Value::as_u64) {
                    su.input_tokens = inp;
                }
                if let Some(out) = env.data.get("output_tokens").and_then(Value::as_u64) {
                    su.output_tokens = out;
                }
                if let Some(cr) = env.data.get("cache_read_tokens").and_then(Value::as_u64) {
                    su.cache_read_tokens = cr;
                }
                if let Some(rt) = env.data.get("reasoning_tokens").and_then(Value::as_u64) {
                    su.reasoning_tokens = rt;
                }
                self.session_usage = Some(su);
            }
            "conversation.updated" if !is_subagent_frame => {
                if let Some(t) = env
                    .data
                    .get("title")
                    .and_then(Value::as_str)
                    .filter(|s| !s.trim().is_empty())
                {
                    self.title = t.to_string();
                }
            }
            "turn.retry" if !is_subagent_frame => {
                let attempt = env.data.get("attempt").and_then(Value::as_u64).unwrap_or(1);
                let max = env.data.get("max").and_then(Value::as_u64).unwrap_or(10);
                let raw_message = env
                    .data
                    .get("message")
                    .and_then(Value::as_str)
                    .unwrap_or("Retrying provider request");
                let code = env
                    .data
                    .get("code")
                    .and_then(Value::as_str)
                    .unwrap_or_default();
                let (title, clean_msg, should_abort) = sanitize_provider_error(code, raw_message);
                if should_abort {
                    self.pending_auth_abort = true;
                    self.status = RuntimeStatus::Error;
                    self.active_turn_has_todos = false;
                    let turn = self.current_turn_mut();
                    close_streaming_reasoning(&mut turn.steps);
                    turn.status = TurnLifecycle::Errored;
                    turn.error_title = Some(title);
                    turn.error_message = Some(clean_msg);
                    turn.duration_ms = Some(turn.started_at.elapsed().as_millis() as u64);
                } else {
                    let turn = self.current_turn_mut();
                    turn.steps.push(AgentStepItem::Retry {
                        attempt,
                        max,
                        message: clean_msg,
                    });
                }
            }
            "error" if !is_subagent_frame => {
                let raw_msg = env
                    .data
                    .get("message")
                    .and_then(Value::as_str)
                    .unwrap_or("Runtime error");
                let mut code = env
                    .data
                    .get("code")
                    .and_then(Value::as_str)
                    .unwrap_or_default()
                    .to_string();
                if code.is_empty() && env.data.get("quota").is_some() {
                    code = "insufficient_balance".to_string();
                }
                let candidates: Vec<String> = env
                    .data
                    .get("candidates")
                    .and_then(Value::as_array)
                    .map(|arr| {
                        arr.iter()
                            .filter_map(Value::as_str)
                            .map(str::to_string)
                            .collect()
                    })
                    .unwrap_or_default();
                let (title, clean_msg, _) = sanitize_provider_error(&code, raw_msg);
                self.status = RuntimeStatus::Error;
                self.active_turn_has_todos = false;
                let turn = self.current_turn_mut();
                close_streaming_reasoning(&mut turn.steps);
                turn.status = TurnLifecycle::Errored;
                turn.error_title = Some(title);
                turn.error_message = Some(clean_msg);
                turn.error_candidates = candidates;
                turn.duration_ms = Some(turn.started_at.elapsed().as_millis() as u64);
            }
            "turn.ended" if !is_subagent_frame => {
                let end_status = env
                    .data
                    .get("status")
                    .and_then(Value::as_str)
                    .unwrap_or("done");
                let ended_at = env
                    .data
                    .get("at")
                    .and_then(Value::as_str)
                    .map(str::to_string);
                self.active_turn_has_todos = false;
                self.compacting_context = false;
                let had_error = self.turns.last().is_some_and(|t| {
                    t.status == TurnLifecycle::Errored || t.error_message.is_some()
                });
                if self.pending_interaction.is_none() {
                    self.status = if end_status == "errored" || had_error {
                        RuntimeStatus::Error
                    } else {
                        RuntimeStatus::Idle
                    };
                }
                if let Some(turn) = self.turns.last_mut() {
                    close_streaming_reasoning(&mut turn.steps);
                    for step in &mut turn.steps {
                        if let AgentStepItem::Tool(t) = step {
                            if t.status == StepStatus::Running {
                                t.status = if end_status == "interrupted" {
                                    StepStatus::Cancelled
                                } else {
                                    StepStatus::Completed
                                };
                                t.duration_ms = Some(t.started_at.elapsed().as_millis() as u64);
                            }
                        }
                    }
                    turn.ended_iso = ended_at;
                    turn.duration_ms = Some(turn.effective_duration_ms());
                    turn.rescue_swallowed_final_text();
                    if turn.error_message.is_some() || turn.status == TurnLifecycle::Errored {
                        turn.status = TurnLifecycle::Errored;
                    } else {
                        turn.status = match end_status {
                            "interrupted" => TurnLifecycle::Interrupted,
                            "errored" => TurnLifecycle::Errored,
                            _ => TurnLifecycle::Completed,
                        };
                    }
                }
            }
            _ => {}
        }
    }

    pub fn ingest_approval_requested(
        &mut self,
        data: &Value,
        target_conversation_id: Option<String>,
        subagent_label: Option<String>,
    ) {
        let id = data
            .get("id")
            .and_then(Value::as_str)
            .unwrap_or_default()
            .to_string();
        if id.is_empty() || self.handled_approval_ids.contains(&id) {
            return;
        }
        let kind = data
            .get("kind")
            .and_then(Value::as_str)
            .unwrap_or("tool_call");
        let response_type = data
            .get("response_type")
            .and_then(Value::as_str)
            .unwrap_or_default();

        // 1. Client tool execution (`open_file`, `open_diff`, `open_preview`, custom `ui.client_tools`)
        if kind == "client_tool" {
            self.handled_approval_ids.insert(id.clone());
            let tool_name = data
                .get("tool")
                .or_else(|| data.get("action"))
                .and_then(Value::as_str)
                .unwrap_or("client_tool")
                .to_string();
            let params = data.get("params").cloned().unwrap_or(Value::Null);
            self.pending_auto_client_tools.push(AutoClientToolCall {
                target_conversation_id,
                approval_id: id,
                tool_name,
                params,
            });
            return;
        }

        // 2. Automatic mode switch countdown card
        if kind == "mode_switch" {
            let from_mode = data
                .get("from_label")
                .or_else(|| data.get("from"))
                .and_then(Value::as_str)
                .unwrap_or(&self.mode)
                .to_string();
            let to_mode = data
                .get("to_label")
                .or_else(|| data.get("to"))
                .and_then(Value::as_str)
                .unwrap_or("build")
                .to_string();
            let timeout_ms = data.get("timeout_ms").and_then(Value::as_u64);
            self.pending_interaction = Some(PendingInteraction {
                id,
                target_conversation_id,
                subagent_label,
                kind: InteractionKind::ModeSwitch {
                    from_mode,
                    to_mode,
                    timeout_ms,
                },
            });
            return;
        }

        self.status = RuntimeStatus::WaitingApproval;

        // 3. Masked Secret submission (`response_type: "secret"` -> MUST submit `{"secret": "..."}`)
        if response_type == "secret" || kind == "secret" {
            let question = data
                .get("question")
                .or_else(|| data.get("reason"))
                .and_then(Value::as_str)
                .unwrap_or("Enter secret value")
                .to_string();
            let secret_key = data
                .get("secret_key")
                .and_then(Value::as_str)
                .filter(|s| !s.is_empty())
                .map(str::to_string);
            let placeholder = data
                .get("placeholder")
                .and_then(Value::as_str)
                .filter(|s| !s.is_empty())
                .map(str::to_string);
            let help_url = data
                .get("help_url")
                .and_then(Value::as_str)
                .filter(|s| !s.is_empty())
                .map(str::to_string);
            self.pending_interaction = Some(PendingInteraction {
                id,
                target_conversation_id,
                subagent_label,
                kind: InteractionKind::Secret {
                    question,
                    secret_key,
                    placeholder,
                    help_url,
                    masked_input: String::new(),
                },
            });
            return;
        }

        // 4. Connector Authorization Card (`response_type: "connect"`)
        if response_type == "connect" || kind == "connect" {
            let connector_id = data
                .get("connector")
                .or_else(|| data.get("server"))
                .and_then(Value::as_str)
                .unwrap_or("connector")
                .to_string();
            let question = data
                .get("question")
                .or_else(|| data.get("reason"))
                .and_then(Value::as_str)
                .map(str::to_string)
                .unwrap_or_else(|| format!("Connect `{connector_id}` to continue"));
            let help_url = data
                .get("help_url")
                .and_then(Value::as_str)
                .filter(|s| !s.is_empty())
                .map(str::to_string);
            self.pending_interaction = Some(PendingInteraction {
                id,
                target_conversation_id,
                subagent_label,
                kind: InteractionKind::Connector {
                    question,
                    connector_id,
                    help_url,
                    selected_action: 0,
                },
            });
            return;
        }

        // 5. Implementation Plan Blueprint Review (`response_type: "plan"`)
        if response_type == "plan" {
            let title = data
                .get("question")
                .and_then(Value::as_str)
                .filter(|s| !s.trim().is_empty())
                .unwrap_or("Implementation Plan")
                .to_string();
            let steps: Vec<TidePlanStepWire> = data
                .get("steps")
                .and_then(|v| serde_json::from_value(v.clone()).ok())
                .unwrap_or_default();
            let mut markdown = data
                .get("content")
                .and_then(Value::as_str)
                .unwrap_or_default()
                .to_string();
            if markdown.trim().is_empty() && !steps.is_empty() {
                markdown = steps
                    .iter()
                    .enumerate()
                    .map(|(i, s)| match s.detail.as_deref() {
                        Some(d) if !d.is_empty() => format!("{}. **{}** - {}", i + 1, s.title, d),
                        _ => format!("{}. **{}**", i + 1, s.title),
                    })
                    .collect::<Vec<_>>()
                    .join("\n");
            }
            let revision = if let Some(existing) = self.plans.iter().find(|p| p.approval_id == id) {
                existing.revision
            } else {
                let rev = self.plans.len() + 1;
                self.plans.push(PlanRevisionRecord {
                    revision: rev,
                    approval_id: id.clone(),
                    title: title.clone(),
                    markdown: markdown.clone(),
                    status: PlanRevisionStatus::Pending,
                });
                rev
            };
            self.pending_interaction = Some(PendingInteraction {
                id,
                target_conversation_id,
                subagent_label,
                kind: InteractionKind::PlanReview {
                    revision,
                    title,
                    markdown,
                    scroll_offset: 0,
                    selected_action: 0,
                },
            });
            return;
        }

        // 6. Structured Multi-Field Form (`form: [...]` -> submits `answer: { field: val }` JSON object!)
        let form_fields: Vec<TideFormFieldWire> = data
            .get("form")
            .and_then(|v| serde_json::from_value(v.clone()).ok())
            .unwrap_or_default();
        if !form_fields.is_empty() {
            let title = data
                .get("question")
                .or_else(|| data.get("reason"))
                .and_then(Value::as_str)
                .unwrap_or("Complete Form")
                .to_string();
            let fields = form_fields
                .into_iter()
                .map(FormFieldState::from_wire)
                .collect();
            self.pending_interaction = Some(PendingInteraction {
                id,
                target_conversation_id,
                subagent_label,
                kind: InteractionKind::Form {
                    title,
                    fields,
                    focused_idx: 0,
                    validation_error: None,
                },
            });
            return;
        }

        // 7. Single Choice / Multi-Select Array / Free-Text Question
        if kind == "question" || response_type == "answer" {
            let question = data
                .get("question")
                .or_else(|| data.get("reason"))
                .and_then(Value::as_str)
                .unwrap_or("Agent requested clarification")
                .to_string();
            let choices: Vec<String> = data
                .get("choices")
                .and_then(|v| serde_json::from_value(v.clone()).ok())
                .unwrap_or_default();
            let recommended = data
                .get("recommended")
                .and_then(Value::as_str)
                .filter(|s| !s.is_empty())
                .map(str::to_string);
            let placeholder = data
                .get("placeholder")
                .and_then(Value::as_str)
                .filter(|s| !s.is_empty())
                .map(str::to_string);
            let default_text = data.get("default").and_then(|v| match v {
                Value::String(s) if !s.is_empty() => Some(s.clone()),
                _ => None,
            });
            let multiline = data
                .get("multiline")
                .and_then(Value::as_bool)
                .unwrap_or(false);
            let allow_multiple = data
                .get("allow_multiple")
                .and_then(Value::as_bool)
                .unwrap_or(false);
            let min_select = data
                .get("min_select")
                .and_then(Value::as_u64)
                .map(|n| n as usize);
            let max_select = data
                .get("max_select")
                .and_then(Value::as_u64)
                .map(|n| n as usize);
            let allow_custom = data
                .get("allow_custom")
                .and_then(Value::as_bool)
                .unwrap_or(true);
            let initial_sel = recommended
                .as_deref()
                .and_then(|rec| choices.iter().position(|c| c == rec))
                .unwrap_or(0);
            let mut checked = BTreeSet::new();
            if allow_multiple {
                if let Some(arr) = data.get("default").and_then(Value::as_array) {
                    for val in arr.iter().filter_map(Value::as_str) {
                        if let Some(pos) = choices.iter().position(|c| c == val) {
                            checked.insert(pos);
                        }
                    }
                }
            }
            let typing_custom = choices.is_empty();
            self.pending_interaction = Some(PendingInteraction {
                id,
                target_conversation_id,
                subagent_label,
                kind: InteractionKind::Question {
                    question,
                    choices,
                    recommended,
                    placeholder,
                    default_text,
                    multiline,
                    allow_multiple,
                    min_select,
                    max_select,
                    allow_custom,
                    selected_idx: initial_sel,
                    checked,
                    typing_custom,
                },
            });
            return;
        }

        // 8. Standard Tool Call / Guard Approval
        let tool_name = data
            .get("tool")
            .or_else(|| data.get("action"))
            .and_then(Value::as_str)
            .unwrap_or("tool")
            .to_string();
        let action = data
            .get("action")
            .and_then(Value::as_str)
            .unwrap_or_default()
            .to_string();
        let risk = data.get("risk").and_then(Value::as_str).map(str::to_string);
        let guard_rule = data
            .get("guard")
            .and_then(|g| g.get("rule"))
            .and_then(Value::as_str)
            .filter(|s| !s.is_empty())
            .map(str::to_string);
        let guard_message = data
            .get("guard")
            .and_then(|g| g.get("message"))
            .and_then(Value::as_str)
            .filter(|s| !s.is_empty())
            .map(str::to_string);
        let reason = data
            .get("reason")
            .or_else(|| data.get("question"))
            .and_then(Value::as_str)
            .map(str::to_string);
        let approve_label = data
            .get("approve_label")
            .and_then(Value::as_str)
            .filter(|s| !s.is_empty())
            .map(str::to_string);
        let deny_label = data
            .get("deny_label")
            .and_then(Value::as_str)
            .filter(|s| !s.is_empty())
            .map(str::to_string);
        let preview = data
            .get("card")
            .and_then(Value::as_str)
            .filter(|s| !s.trim().is_empty())
            .map(str::to_string)
            .unwrap_or_else(|| {
                data.get("params")
                    .map(preview_json_params)
                    .unwrap_or_default()
            });

        let (diff_preview, shell_command, file_path) =
            crate::os_tools::extract_rich_approval_details(&tool_name, data);
        let suggested_rule = crate::os_tools::derive_smart_permission_rule(
            &tool_name,
            shell_command.as_deref(),
            file_path.as_deref(),
        );

        self.pending_interaction = Some(PendingInteraction {
            id,
            target_conversation_id,
            subagent_label,
            kind: InteractionKind::ToolApproval {
                tool_name,
                action,
                risk,
                guard_rule,
                guard_message,
                reason,
                preview,
                diff_preview,
                shell_command,
                file_path,
                suggested_rule,
                scroll_offset: 0,
                approve_label,
                deny_label,
                selected_idx: 0,
            },
        });
    }

    /// Folds an account/agent-wide `/v1/events` SSE envelope into `conversations` and `unread_conversations`.
    pub fn reduce_global_envelope(&mut self, env: TideSseEnvelope) -> bool {
        let Some(conv_id) = env
            .data
            .get("conversation")
            .and_then(Value::as_str)
            .filter(|s| !s.is_empty())
        else {
            return false;
        };
        // Ignore sub-agent child conversation IDs (`conv~run`) in the top-level session list
        if conv_id.contains('~') {
            return false;
        }
        let is_current = self.conversation_id.as_deref() == Some(conv_id);
        let mut unread_changed = false;

        let next_status = match env.event_type.as_str() {
            "turn.started" => Some("running"),
            "approval.requested" => {
                let kind = env.data.get("kind").and_then(Value::as_str).unwrap_or("");
                if kind == "client_tool" || kind == "mode_switch" {
                    None
                } else {
                    Some("waiting_approval")
                }
            }
            "approval.resolved" => Some("running"),
            "turn.ended" => Some("idle"),
            "error" => Some("failed"),
            _ => None,
        };

        let title_update = if env.event_type == "conversation.updated" {
            env.data
                .get("title")
                .and_then(Value::as_str)
                .filter(|s| !s.trim().is_empty())
                .map(str::to_string)
        } else {
            None
        };

        if let Some(existing) = self.conversations.iter_mut().find(|c| c.id == conv_id) {
            let was_running = existing.status.as_deref() == Some("running");
            if let Some(st) = next_status {
                existing.status = Some(st.to_string());
                if !is_current {
                    if st == "running" {
                        if self.unread_conversations.remove(conv_id) {
                            unread_changed = true;
                        }
                    } else if (was_running || st == "waiting_approval" || st == "failed")
                        && self.unread_conversations.insert(conv_id.to_string())
                    {
                        unread_changed = true;
                    }
                }
            }
            if let Some(t) = title_update {
                existing.title = t;
            }
        } else if next_status.is_some() || title_update.is_some() {
            let st = next_status.unwrap_or("idle").to_string();
            if !is_current
                && (st == "waiting_approval" || st == "failed")
                && self.unread_conversations.insert(conv_id.to_string())
            {
                unread_changed = true;
            }
            self.conversations.insert(
                0,
                TideConversationListItem {
                    id: conv_id.to_string(),
                    agent: self.agent.clone(),
                    title: title_update.unwrap_or_else(|| "New conversation".to_string()),
                    status: Some(st),
                    updated_at: env
                        .data
                        .get("at")
                        .and_then(Value::as_str)
                        .map(str::to_string),
                },
            );
        }

        unread_changed
    }

    pub fn hydrate_from_rich_messages(&mut self, messages: &[TideRichMessage]) {
        self.turns.clear();
        self.expand_steps = false;
        self.plans.clear();
        self.tool_screens.clear();
        self.pending_interaction = None;
        self.handled_approval_ids.clear();

        for msg in messages {
            if msg.role == "user" {
                let mut turn = TurnRecord::new(Some(msg.content.clone()));
                turn.user_seq = msg.seq;
                turn.attachments = msg.attachments.clone();
                turn.started_iso = msg.created_at.clone();
                turn.status = TurnLifecycle::Completed;
                self.turns.push(turn);
                continue;
            }

            if msg.role != "assistant" {
                continue;
            }

            if self.turns.is_empty() {
                self.turns.push(TurnRecord::new(None));
            }
            let mut pending_plan_to_mount: Option<Value> = None;
            let mut pending_other_to_mount: Option<Value> = None;
            let mut new_screens: Vec<TideToolScreen> = Vec::new();

            {
                let turn = self.turns.last_mut().expect("turn");
                turn.status = TurnLifecycle::Completed;
                turn.ended_iso = msg.created_at.clone();
                if !msg.id.is_empty() {
                    turn.assistant_message_id = Some(msg.id.clone());
                }

                if msg.parts.is_empty() {
                    if turn.steps.is_empty() {
                        turn.lead_in_text = msg.content.clone();
                    } else {
                        turn.trailing_text = msg.content.clone();
                    }
                } else {
                    for part in &msg.parts {
                        let ptype = part.get("type").and_then(Value::as_str).unwrap_or("");
                        match ptype {
                            "text" => {
                                let txt =
                                    part.get("text").and_then(Value::as_str).unwrap_or_default();
                                if txt.is_empty() {
                                    continue;
                                }
                                if turn.action_step_count() == 0 {
                                    if !turn.lead_in_text.is_empty() {
                                        turn.lead_in_text.push_str("\n\n");
                                    }
                                    turn.lead_in_text.push_str(txt);
                                } else {
                                    if !turn.trailing_text.is_empty() {
                                        turn.trailing_text.push_str("\n\n");
                                    }
                                    turn.trailing_text.push_str(txt);
                                }
                            }
                            "thinking" => {
                                let txt =
                                    part.get("text").and_then(Value::as_str).unwrap_or_default();
                                if txt.is_empty() {
                                    continue;
                                }
                                turn.steps
                                    .push(AgentStepItem::Reasoning(ReasoningStepRecord {
                                        text: txt.to_string(),
                                        streaming: false,
                                        started_at: Instant::now(),
                                        duration_ms: None,
                                    }));
                            }
                            "tool" => {
                                let name = part
                                    .get("name")
                                    .or_else(|| part.get("tool"))
                                    .and_then(Value::as_str)
                                    .unwrap_or("tool");
                                if is_hidden_todo_tool(name) {
                                    continue;
                                }
                                promote_intermediate_trailing_text(turn);
                                let server = part
                                    .get("server")
                                    .and_then(Value::as_str)
                                    .filter(|s| !s.is_empty())
                                    .map(str::to_string);
                                let args = part
                                    .get("arguments")
                                    .or_else(|| part.get("input"))
                                    .cloned()
                                    .unwrap_or(Value::Null);
                                let (mut label, mut file_path) =
                                    format_tool_call_label(name, &args);
                                if let Some(ref srv) = server {
                                    label = format!("[{srv}] {label}");
                                }
                                let wire_diff = part
                                    .get("diff")
                                    .and_then(Value::as_str)
                                    .filter(|s| !s.trim().is_empty());
                                let (
                                    diff,
                                    shell_command,
                                    extracted_path,
                                    scope_detail,
                                    args_preview,
                                    change_kind,
                                ) = extract_tool_call_metadata(name, &args, wire_diff);
                                if file_path.is_none() {
                                    file_path = extracted_path;
                                }
                                let (additions, deletions) =
                                    diff.as_deref().map(count_diff_lines).unwrap_or((0, 0));
                                let status_str = part
                                    .get("status")
                                    .and_then(Value::as_str)
                                    .unwrap_or("completed");
                                let error = part
                                    .get("error")
                                    .and_then(Value::as_str)
                                    .filter(|s| !s.trim().is_empty())
                                    .map(str::to_string);
                                let output_preview = part
                                    .get("output")
                                    .and_then(Value::as_str)
                                    .filter(|s| !s.trim().is_empty())
                                    .map(|s| {
                                        preview_multiline(
                                            &crate::input::sanitize_pasted_text(s),
                                            80,
                                        )
                                    });
                                let call_id = part
                                    .get("id")
                                    .and_then(Value::as_str)
                                    .unwrap_or_default()
                                    .to_string();
                                let mut screen_uri = None;
                                if let Some(scr) = part.get("screen") {
                                    if let Some(uri) = scr
                                        .get("uri")
                                        .and_then(Value::as_str)
                                        .filter(|s| !s.is_empty())
                                    {
                                        screen_uri = Some(uri.to_string());
                                        new_screens.push(TideToolScreen {
                                            call_id: call_id.clone(),
                                            tool: name.to_string(),
                                            uri: uri.to_string(),
                                            result: scr.get("result").cloned(),
                                        });
                                    }
                                }

                                turn.steps.push(AgentStepItem::Tool(ToolStepRecord {
                                    id: call_id,
                                    name: name.to_string(),
                                    label,
                                    server,
                                    detail: part
                                        .get("intent")
                                        .and_then(Value::as_str)
                                        .map(str::to_string),
                                    progress_tail: None,
                                    progress_lines: Vec::new(),
                                    live_tokens: None,
                                    output_preview,
                                    diff,
                                    error: error.clone(),
                                    additions,
                                    deletions,
                                    file_path,
                                    shell_command,
                                    scope_detail,
                                    args_preview,
                                    change_kind,
                                    screen_uri,
                                    status: if status_str == "errored" || error.is_some() {
                                        StepStatus::Errored
                                    } else {
                                        StepStatus::Completed
                                    },
                                    started_at: Instant::now(),
                                    duration_ms: part.get("duration_ms").and_then(Value::as_u64),
                                    expanded: false,
                                }));
                            }
                            "subagent" => {
                                promote_intermediate_trailing_text(turn);
                                let run_id = part
                                    .get("run")
                                    .and_then(Value::as_str)
                                    .unwrap_or_default()
                                    .to_string();
                                let child_conv = part
                                    .get("conversation")
                                    .and_then(Value::as_str)
                                    .filter(|s| !s.is_empty())
                                    .map(str::to_string);
                                turn.steps.push(AgentStepItem::Subagent(SubagentStepRecord {
                                    run_id,
                                    agent: part
                                        .get("agent")
                                        .and_then(Value::as_str)
                                        .unwrap_or("subagent")
                                        .to_string(),
                                    child_conversation: child_conv,
                                    task: part
                                        .get("task")
                                        .and_then(Value::as_str)
                                        .unwrap_or_default()
                                        .to_string(),
                                    status: part
                                        .get("status")
                                        .and_then(Value::as_str)
                                        .unwrap_or("completed")
                                        .to_string(),
                                    tool_calls: part
                                        .get("tool_calls")
                                        .and_then(Value::as_u64)
                                        .unwrap_or(0),
                                    current_tool: None,
                                    duration_ms: part
                                        .get("duration_ms")
                                        .and_then(Value::as_u64)
                                        .unwrap_or(0),
                                }));
                            }
                            "approval" => {
                                let app_id = part
                                    .get("id")
                                    .and_then(Value::as_str)
                                    .unwrap_or_default()
                                    .to_string();
                                let app_status = part
                                    .get("status")
                                    .and_then(Value::as_str)
                                    .unwrap_or("approved");
                                let resp_type = part
                                    .get("response_type")
                                    .and_then(Value::as_str)
                                    .unwrap_or_default();

                                if resp_type == "plan" {
                                    let rev = self.plans.len() + 1;
                                    let title = part
                                        .get("question")
                                        .and_then(Value::as_str)
                                        .unwrap_or("Implementation Plan")
                                        .to_string();
                                    let markdown = part
                                        .get("content")
                                        .and_then(Value::as_str)
                                        .unwrap_or_default()
                                        .to_string();
                                    let plan_status = match app_status {
                                        "pending" => PlanRevisionStatus::Pending,
                                        "denied" => PlanRevisionStatus::ChangesRequested,
                                        _ => PlanRevisionStatus::Approved,
                                    };
                                    self.plans.push(PlanRevisionRecord {
                                        revision: rev,
                                        approval_id: app_id.clone(),
                                        title,
                                        markdown,
                                        status: plan_status,
                                    });
                                    if app_status == "pending" {
                                        pending_plan_to_mount = Some(part.clone());
                                    } else {
                                        self.handled_approval_ids.insert(app_id);
                                    }
                                } else if app_status == "pending" {
                                    pending_other_to_mount = Some(part.clone());
                                } else if !app_id.is_empty() {
                                    self.handled_approval_ids.insert(app_id);
                                }
                            }
                            _ => {}
                        }
                    }
                }
            }

            self.tool_screens.extend(new_screens);
            if let Some(plan_part) = pending_plan_to_mount {
                self.ingest_approval_requested(&plan_part, None, None);
            } else if let Some(other_part) = pending_other_to_mount {
                self.ingest_approval_requested(&other_part, None, None);
            }
        }
    }

    pub fn grouped_conversations(
        &self,
    ) -> (
        Vec<&TideConversationListItem>,
        Vec<&TideConversationListItem>,
        Vec<&TideConversationListItem>,
    ) {
        let mut running = Vec::new();
        let mut unread = Vec::new();
        let mut idle = Vec::new();

        for item in &self.conversations {
            let is_current = self.conversation_id.as_deref() == Some(item.id.as_str());
            let st = if is_current && self.status == RuntimeStatus::Running {
                "running"
            } else if is_current && self.status == RuntimeStatus::WaitingApproval {
                "waiting_approval"
            } else {
                item.status.as_deref().unwrap_or("idle")
            };

            if st == "running" || st == "waiting_approval" {
                running.push(item);
            } else if !is_current && self.unread_conversations.contains(&item.id) {
                unread.push(item);
            } else {
                idle.push(item);
            }
        }
        (running, unread, idle)
    }
}

fn close_streaming_reasoning(steps: &mut [AgentStepItem]) {
    for step in steps.iter_mut().rev() {
        if let AgentStepItem::Reasoning(r) = step {
            if r.streaming {
                r.streaming = false;
                r.duration_ms = Some(r.started_at.elapsed().as_millis() as u64);
            }
        }
    }
}

fn promote_intermediate_trailing_text(turn: &mut TurnRecord) {
    if !turn.lead_in_text.trim().is_empty() {
        let note = std::mem::take(&mut turn.lead_in_text);
        turn.steps.push(AgentStepItem::IntermediateNote(note));
    } else {
        turn.lead_in_text.clear();
    }
    if !turn.trailing_text.trim().is_empty() {
        let note = std::mem::take(&mut turn.trailing_text);
        turn.steps.push(AgentStepItem::IntermediateNote(note));
    } else {
        turn.trailing_text.clear();
    }
}

pub fn is_hidden_todo_tool(name: &str) -> bool {
    let short = strip_module_prefix(name);
    matches!(
        short,
        "task_create"
            | "task_update"
            | "task_list"
            | "task_delete"
            | "set_goal"
            | "todo_write"
            | "update_todos"
    )
}

fn is_mutating_file_tool(name: &str) -> bool {
    let short = strip_module_prefix(name);
    matches!(
        short,
        "write" | "edit" | "multi_edit" | "patch" | "create" | "delete"
    )
}

pub fn strip_module_prefix(name: &str) -> &str {
    name.rsplit('.').next().unwrap_or(name)
}

/// Splits a file path into `(directory_with_trailing_slash, basename)`, matching the desktop client's `splitDirAndBase`.
pub fn split_dir_and_base(path: &str) -> (String, String) {
    let normalized = path.trim();
    match normalized.rfind('/') {
        Some(idx) => (
            normalized[..=idx].to_string(),
            normalized[idx + 1..].to_string(),
        ),
        None => (String::new(), normalized.to_string()),
    }
}

fn extract_tool_call_metadata(
    name: &str,
    args: &Value,
    explicit_diff: Option<&str>,
) -> (
    Option<String>,
    Option<String>,
    Option<String>,
    Option<String>,
    Option<String>,
    Option<FileChangeKind>,
) {
    let (synth_diff, shell_command, extracted_path) =
        crate::os_tools::extract_rich_approval_details(name, args);
    let diff = explicit_diff.map(str::to_string).or(synth_diff);
    let short = strip_module_prefix(name);

    let scope_detail = match short {
        "read" | "read_file" | "view" | "outline" => {
            let start_ln = args
                .get("start_line")
                .or_else(|| args.get("StartLine"))
                .or_else(|| args.get("offset"))
                .and_then(Value::as_u64);
            let end_ln = args
                .get("end_line")
                .or_else(|| args.get("EndLine"))
                .and_then(Value::as_u64)
                .or_else(|| {
                    let lim = args.get("limit").and_then(Value::as_u64)?;
                    start_ln.map(|s| s + lim)
                });
            match (start_ln, end_ln) {
                (Some(s), Some(e)) => Some(format!("L{s}-{e}")),
                (Some(s), None) => Some(format!("L{s}+")),
                _ if args.get("outline").and_then(Value::as_bool) == Some(true)
                    || short == "outline" =>
                {
                    Some("outline".to_string())
                }
                _ => None,
            }
        }
        "grep" | "ripgrep" | "search_code" => args
            .get("path")
            .or_else(|| args.get("dir"))
            .or_else(|| args.get("include"))
            .and_then(Value::as_str)
            .filter(|s| !s.trim().is_empty())
            .map(|s| format!("in {}", s.trim().trim_start_matches("./"))),
        _ => None,
    };

    let args_preview = if let Some(obj) = args.as_object().filter(|m| !m.is_empty()) {
        let mut sanitized = serde_json::Map::new();
        for (k, v) in obj {
            if matches!(
                k.as_str(),
                "content"
                    | "Content"
                    | "new_string"
                    | "old_string"
                    | "Replacement"
                    | "Target"
                    | "diff"
            ) {
                continue;
            }
            if let Some(s) = v.as_str() {
                if s.len() > 220 {
                    sanitized.insert(k.clone(), Value::String(truncate_one_line(s, 180)));
                    continue;
                }
            }
            sanitized.insert(k.clone(), v.clone());
        }
        if sanitized.is_empty() {
            None
        } else {
            serde_json::to_string_pretty(&Value::Object(sanitized))
                .ok()
                .map(|s| preview_multiline(&s, 28))
        }
    } else {
        None
    };

    let change_kind = if matches!(short, "delete" | "remove")
        || diff
            .as_deref()
            .is_some_and(|d| d.contains("+++ /dev/null") || d.contains("deleted file mode"))
    {
        Some(FileChangeKind::Deleted)
    } else if matches!(short, "write" | "write_file" | "create")
        || diff.as_deref().is_some_and(|d| {
            d.contains("--- /dev/null") || d.contains("new file mode") || d.contains("@@ -0,0 ")
        })
    {
        Some(FileChangeKind::Created)
    } else if matches!(short, "edit" | "multi_edit" | "patch" | "replace") || diff.is_some() {
        Some(FileChangeKind::Modified)
    } else {
        None
    };

    (
        diff,
        shell_command,
        extracted_path,
        scope_detail,
        args_preview,
        change_kind,
    )
}

fn format_connector_brand(raw: &str) -> String {
    match raw.trim().to_lowercase().as_str() {
        "github" => "GitHub".to_string(),
        "gitlab" => "GitLab".to_string(),
        "linear" => "Linear".to_string(),
        "slack" => "Slack".to_string(),
        "notion" => "Notion".to_string(),
        "stripe" => "Stripe".to_string(),
        "postgres" | "postgresql" => "Postgres".to_string(),
        "supabase" => "Supabase".to_string(),
        "figma" => "Figma".to_string(),
        "jira" => "Jira".to_string(),
        "cloudflare" => "Cloudflare".to_string(),
        other => {
            let clean = other.replace(['_', '-'], " ");
            let mut chars = clean.chars();
            match chars.next() {
                Some(first) => format!("{}{}", first.to_uppercase(), chars.as_str()),
                None => "MCP".to_string(),
            }
        }
    }
}

/// Translates any runtime or MCP tool step into a rich the desktop client `<AgentActionRow />` descriptor.
pub fn describe_tool_step(tool: &ToolStepRecord) -> ToolStepDescriptor {
    let canon = tool.name.trim().replace("__", ".");
    let (mod_prefix, short_raw) = if let Some(rest) = canon.strip_prefix("mcp_") {
        match rest.find('.') {
            Some(dot) => (&rest[..dot], &rest[dot + 1..]),
            None => ("mcp", rest),
        }
    } else {
        match canon.find('.') {
            Some(dot) => (&canon[..dot], &canon[dot + 1..]),
            None => ("", canon.as_str()),
        }
    };
    let short = short_raw.to_lowercase();
    let mod_lower = tool.server.as_deref().unwrap_or(mod_prefix).to_lowercase();
    let is_builtin_mod = matches!(
        mod_lower.as_str(),
        "" | "filesystem"
            | "fs"
            | "bash"
            | "shell"
            | "vcs"
            | "git"
            | "lsp"
            | "web"
            | "memory"
            | "workspace"
            | "context_builder"
            | "agent_spawn"
    );

    let file_target = tool
        .file_path
        .as_deref()
        .filter(|s| !s.trim().is_empty())
        .map(|s| s.trim().trim_start_matches("./").to_string());

    let output_hit_meta = || -> Option<String> {
        let out = tool.output_preview.as_deref()?;
        let cnt = out.lines().filter(|l| !l.trim().is_empty()).count();
        if cnt > 0 {
            Some(format!(
                "{cnt} {}",
                if cnt == 1 { "match" } else { "matches" }
            ))
        } else {
            None
        }
    };

    match short.as_str() {
        "read" | "read_file" | "view" | "outline" => ToolStepDescriptor {
            category: ToolActionCategory::Read,
            badge: "READ",
            verb: "Read".to_string(),
            running_verb: "Reading".to_string(),
            target: file_target.clone().unwrap_or_else(|| {
                tool.label
                    .strip_prefix("Read ")
                    .unwrap_or(&tool.label)
                    .to_string()
            }),
            meta_detail: tool.scope_detail.clone(),
            is_file_path: file_target.is_some(),
        },
        "write" | "write_file" | "create" => ToolStepDescriptor {
            category: ToolActionCategory::Edit,
            badge: "NEW ",
            verb: "Created".to_string(),
            running_verb: "Creating".to_string(),
            target: file_target.clone().unwrap_or_else(|| {
                tool.label
                    .strip_prefix("Write ")
                    .unwrap_or(&tool.label)
                    .to_string()
            }),
            meta_detail: None,
            is_file_path: file_target.is_some(),
        },
        "edit" | "multi_edit" | "patch" | "replace" => ToolStepDescriptor {
            category: ToolActionCategory::Edit,
            badge: "EDIT",
            verb: "Edited".to_string(),
            running_verb: "Editing".to_string(),
            target: file_target.clone().unwrap_or_else(|| {
                tool.label
                    .strip_prefix("Edit ")
                    .unwrap_or(&tool.label)
                    .to_string()
            }),
            meta_detail: None,
            is_file_path: file_target.is_some(),
        },
        "delete" | "remove" => ToolStepDescriptor {
            category: ToolActionCategory::Edit,
            badge: "DEL ",
            verb: "Deleted".to_string(),
            running_verb: "Deleting".to_string(),
            target: file_target.clone().unwrap_or_else(|| tool.label.clone()),
            meta_detail: None,
            is_file_path: file_target.is_some(),
        },
        "glob" | "list" | "ls" | "find" => ToolStepDescriptor {
            category: ToolActionCategory::Search,
            badge: "FIND",
            verb: "Listed".to_string(),
            running_verb: "Listing".to_string(),
            target: tool
                .label
                .strip_prefix("Find files ")
                .unwrap_or(&tool.label)
                .to_string(),
            meta_detail: output_hit_meta(),
            is_file_path: false,
        },
        "grep" | "ripgrep" | "search_code" => {
            let meta = match (&tool.scope_detail, output_hit_meta()) {
                (Some(sc), Some(hm)) => Some(format!("{sc} · {hm}")),
                (Some(sc), None) => Some(sc.clone()),
                (None, Some(hm)) => Some(hm),
                (None, None) => None,
            };
            ToolStepDescriptor {
                category: ToolActionCategory::Search,
                badge: "GREP",
                verb: "Searched".to_string(),
                running_verb: "Searching".to_string(),
                target: tool
                    .label
                    .strip_prefix("Search ")
                    .unwrap_or(&tool.label)
                    .to_string(),
                meta_detail: meta,
                is_file_path: false,
            }
        }
        "diagnostics" | "hover" | "definition" => ToolStepDescriptor {
            category: ToolActionCategory::Search,
            badge: "LSP ",
            verb: "Checked".to_string(),
            running_verb: "Checking".to_string(),
            target: file_target
                .clone()
                .unwrap_or_else(|| "diagnostics".to_string()),
            meta_detail: None,
            is_file_path: file_target.is_some(),
        },
        "run" | "bash" | "exec" => {
            let cmd = tool
                .shell_command
                .as_deref()
                .map(|c| truncate_one_line(strip_leading_cd(c.trim()), 72))
                .unwrap_or_else(|| {
                    let raw = tool
                        .label
                        .strip_prefix("Run ")
                        .unwrap_or(&tool.label)
                        .trim_matches('`');
                    truncate_one_line(strip_leading_cd(raw), 72)
                });
            ToolStepDescriptor {
                category: ToolActionCategory::Command,
                badge: "BASH",
                verb: "Ran".to_string(),
                running_verb: "Running".to_string(),
                target: format!("$ {cmd}"),
                meta_detail: None,
                is_file_path: false,
            }
        }
        "git" | "git_status" if is_builtin_mod => {
            let sub = tool
                .label
                .strip_prefix("Git ")
                .unwrap_or("status")
                .to_string();
            ToolStepDescriptor {
                category: ToolActionCategory::Vcs,
                badge: "GIT ",
                verb: "Git".to_string(),
                running_verb: "Git".to_string(),
                target: sub,
                meta_detail: None,
                is_file_path: false,
            }
        }
        "fetch" | "web_search" | "search"
            if mod_lower == "web" || short == "fetch" || short == "web_search" =>
        {
            let is_search = short.contains("search");
            ToolStepDescriptor {
                category: ToolActionCategory::Web,
                badge: "WEB ",
                verb: if is_search { "Searched web" } else { "Fetched" }.to_string(),
                running_verb: if is_search {
                    "Searching web"
                } else {
                    "Fetching"
                }
                .to_string(),
                target: tool
                    .label
                    .strip_prefix("Fetch ")
                    .or_else(|| tool.label.strip_prefix("Search "))
                    .unwrap_or(&tool.label)
                    .to_string(),
                meta_detail: None,
                is_file_path: false,
            }
        }
        "remember" | "recall" if mod_lower == "memory" => ToolStepDescriptor {
            category: ToolActionCategory::Memory,
            badge: "MEM ",
            verb: "Noted".to_string(),
            running_verb: "Noting".to_string(),
            target: tool.label.clone(),
            meta_detail: None,
            is_file_path: false,
        },
        _ => {
            if !is_builtin_mod && !mod_lower.is_empty() {
                let brand = format_connector_brand(&mod_lower);
                let act_clean = short.replace(['_', '-'], " ");
                let mut chars = act_clean.chars();
                let act_cap = match chars.next() {
                    Some(c) => format!("{}{}", c.to_uppercase(), chars.as_str()),
                    None => "Call".to_string(),
                };
                ToolStepDescriptor {
                    category: ToolActionCategory::External,
                    badge: "MCP ",
                    verb: format!("{brand} · {act_cap}"),
                    running_verb: format!("{brand} · {act_cap}"),
                    target: file_target.clone().unwrap_or_default(),
                    meta_detail: tool.detail.clone(),
                    is_file_path: file_target.is_some(),
                }
            } else if tool.diff.is_some() {
                ToolStepDescriptor {
                    category: ToolActionCategory::Edit,
                    badge: "EDIT",
                    verb: "Edited".to_string(),
                    running_verb: "Editing".to_string(),
                    target: file_target.clone().unwrap_or_else(|| tool.label.clone()),
                    meta_detail: None,
                    is_file_path: file_target.is_some(),
                }
            } else {
                let act_clean = short.replace(['_', '-'], " ");
                let mut chars = act_clean.chars();
                let act_cap = match chars.next() {
                    Some(c) => format!("{}{}", c.to_uppercase(), chars.as_str()),
                    None => "Tool".to_string(),
                };
                ToolStepDescriptor {
                    category: ToolActionCategory::External,
                    badge: "TOOL",
                    verb: act_cap.clone(),
                    running_verb: act_cap,
                    target: file_target.clone().unwrap_or_default(),
                    meta_detail: tool.detail.clone(),
                    is_file_path: file_target.is_some(),
                }
            }
        }
    }
}

/// Converts raw provider/runtime errors into clear messages and flags
/// non-retryable billing/auth/context/model errors so doomed retry loops stop on attempt #1.
pub fn sanitize_provider_error(code: &str, raw: &str) -> (String, String, bool) {
    let lower_code = code.trim().to_lowercase();
    let lower = raw.to_lowercase();

    // 1. Credits / 402 / max_tokens balance reservation
    let is_credits = lower_code == "insufficient_balance"
        || lower_code == "payment_required"
        || lower_code == "quota_exceeded"
        || lower.contains("requires more credits")
        || lower.contains("can only afford")
        || lower.contains("insufficient_balance")
        || lower.contains("insufficient credits")
        || lower.contains("insufficient balance")
        || lower.contains("payment required")
        || lower.contains("status_code=402")
        || lower.contains("http 402");
    if is_credits {
        let afford = extract_number_after(&lower, "can only afford ");
        let requested = extract_number_after(&lower, "requested up to ");
        let detail = match (afford, requested) {
            (Some(a), Some(r)) => format!(
                "The provider's credit no longer covers the output this model reserves (available: ~{} tokens, reserved: {} tokens). Add credit with the provider, lower the model's max_tokens, or pick a lighter model with `/model` (Alt+M).",
                format_grouped_int(a),
                format_grouped_int(r)
            ),
            (Some(a), None) => format!(
                "The provider's credit (~{} tokens left) no longer covers this request. Add credit with the provider or pick a lighter model with `/model` (Alt+M).",
                format_grouped_int(a)
            ),
            _ => "The provider's credit no longer covers this request. Add credit with the provider or pick a cheaper model with `/model` (Alt+M).".to_string(),
        };
        return ("Not enough credit".to_string(), detail, true);
    }

    // 2. Authentication / 401
    let is_auth = lower_code == "unauthorized"
        || lower_code == "unauthenticated"
        || lower_code == "invalid_token"
        || lower.contains("invalid_token")
        || lower.contains("unauthenticated")
        || lower.contains("unauthorized")
        || lower.contains("status_code=401")
        || lower.contains("http 401");
    if is_auth {
        return (
            "Not signed in".to_string(),
            "The runtime or the gateway refused this terminal's token. Make sure `tide dev` is running, or type `/login` to connect to another runtime.".to_string(),
            true,
        );
    }

    // 3. Context window exceeded
    let is_context = lower_code == "context_length_exceeded"
        || lower_code == "message_too_long"
        || lower.contains("context_length_exceeded")
        || lower.contains("maximum context length")
        || lower.contains("message too long")
        || lower.contains("prompt is too long")
        || lower.contains("context window");
    if is_context {
        return (
            "Context window full".to_string(),
            "This conversation no longer fits the active model. Run `/compact` to condense it, or switch to a model with a larger window with `/model` (Alt+M).".to_string(),
            true,
        );
    }

    // 4. Model unavailable / 404
    let is_model_missing = lower_code == "model_not_found"
        || lower.contains("no endpoints found")
        || lower.contains("model_not_found")
        || lower.contains("unknown model")
        || lower.contains("model not found");
    if is_model_missing {
        return (
            "Model unavailable".to_string(),
            "The gateway does not serve the selected model. Add it in the dashboard of `tide dev`, or pick one with `/model` (Alt+M).".to_string(),
            true,
        );
    }

    // 5. Rate limit / 429 (transient: allow runtime backoff retries)
    let is_rate_limit = lower_code == "rate_limited"
        || lower.contains("rate limit")
        || lower.contains("too many requests")
        || lower.contains("status_code=429")
        || lower.contains("http 429");
    if is_rate_limit {
        return (
            "Rate limited".to_string(),
            "The provider is limiting requests to the active model. Retrying automatically..."
                .to_string(),
            false,
        );
    }

    // 6. Generic cleanup: strip internal RPC/Bifrost prefixes and scrub upstream provider URLs/names
    let cleaned = scrub_upstream_branding(raw);
    let title = if lower_code.is_empty() {
        "Run error".to_string()
    } else {
        format!("Run error ({})", code.trim())
    };
    (title, cleaned, false)
}

fn extract_number_after(haystack_lower: &str, needle: &str) -> Option<u64> {
    let idx = haystack_lower.find(needle)?;
    let after = &haystack_lower[idx + needle.len()..];
    let digits: String = after
        .chars()
        .take_while(|c| c.is_ascii_digit() || *c == ',' || *c == '_')
        .filter(char::is_ascii_digit)
        .collect();
    if digits.is_empty() {
        None
    } else {
        digits.parse().ok()
    }
}

fn format_grouped_int(n: u64) -> String {
    let s = n.to_string();
    let mut out = String::with_capacity(s.len() + s.len() / 3);
    for (idx, ch) in s.chars().enumerate() {
        if idx > 0 && (s.len() - idx) % 3 == 0 {
            out.push(' ');
        }
        out.push(ch);
    }
    out
}

fn scrub_upstream_branding(raw: &str) -> String {
    let mut s = raw.trim().to_string();
    if let Some(desc_idx) = s.find("desc = ") {
        s = s[desc_idx + 7..].trim().to_string();
    }
    for prefix in [
        "stream: provider error:",
        "provider error:",
        "bifrost.error:",
        "bifrost:",
    ] {
        if s.to_lowercase().starts_with(prefix) {
            s = s[prefix.len()..].trim().to_string();
        }
    }

    if s.is_empty() {
        "An unexpected error occurred while calling the model.".to_string()
    } else {
        s
    }
}

fn extract_paths_list_from_args(args: &Value) -> Vec<String> {
    if let Some(p) = args
        .get("path")
        .or_else(|| args.get("file_path"))
        .or_else(|| args.get("file"))
        .or_else(|| args.get("target"))
        .and_then(Value::as_str)
        .map(str::trim)
        .filter(|s| !s.is_empty())
    {
        return vec![p.to_string()];
    }
    if let Some(arr) = args
        .get("paths")
        .or_else(|| args.get("files"))
        .and_then(Value::as_array)
    {
        return arr
            .iter()
            .filter_map(Value::as_str)
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .map(str::to_string)
            .collect();
    }
    Vec::new()
}

fn format_paths_compact(paths: &[String]) -> String {
    if paths.is_empty() {
        return "file".to_string();
    }
    if paths.len() == 1 {
        let p = paths[0].as_str();
        return if p == "." || p == "./" {
            "./ (workspace)".to_string()
        } else {
            p.trim_start_matches("./").to_string()
        };
    }
    let b0 = paths[0].rsplit('/').next().unwrap_or(&paths[0]);
    let b1 = paths[1].rsplit('/').next().unwrap_or(&paths[1]);
    if paths.len() == 2 {
        format!("{b0}, {b1}")
    } else {
        let extra = paths.len() - 2;
        format!(
            "{b0}, {b1} (+{extra} {})",
            if extra == 1 { "file" } else { "files" }
        )
    }
}

pub fn strip_leading_cd(cmd: &str) -> &str {
    let trimmed = cmd.trim();
    if let Some(after_cd) = trimmed.strip_prefix("cd ") {
        if let Some(and_pos) = after_cd.find("&&") {
            let rest = after_cd[and_pos + 2..].trim();
            if !rest.is_empty() {
                return rest;
            }
        }
    }
    trimmed
}

fn truncate_word_boundary(s: &str, max_chars: usize) -> String {
    let single = s.split_whitespace().collect::<Vec<_>>().join(" ");
    if single.chars().count() <= max_chars {
        return single;
    }
    let head: String = single.chars().take(max_chars).collect();
    if let Some(last_sp) = head.rfind(' ') {
        if last_sp >= max_chars / 2 {
            return head[..last_sp]
                .trim_end_matches(|c: char| matches!(c, ',' | ':' | ';' | '-' | '.'))
                .to_string();
        }
    }
    truncate_one_line(&single, max_chars)
}

fn to_english_gerund(verb_lower: &str) -> Option<&'static str> {
    match verb_lower {
        "read" => Some("Reading"),
        "check" => Some("Checking"),
        "look" => Some("Inspecting"),
        "inspect" => Some("Inspecting"),
        "examine" => Some("Examining"),
        "explore" => Some("Exploring"),
        "search" | "grep" => Some("Searching"),
        "find" | "locate" => Some("Locating"),
        "get" | "fetch" | "gather" => Some("Gathering"),
        "list" => Some("Listing"),
        "run" | "execute" => Some("Running"),
        "test" => Some("Testing"),
        "verify" | "validate" => Some("Verifying"),
        "edit" | "update" | "modify" => Some("Updating"),
        "fix" | "resolve" => Some("Fixing"),
        "write" => Some("Writing"),
        "create" | "add" => Some("Creating"),
        "build" | "compile" => Some("Building"),
        "analyze" | "analyse" => Some("Analyzing"),
        "review" | "audit" => Some("Reviewing"),
        "compare" => Some("Comparing"),
        "trace" | "debug" => Some("Debugging"),
        "parse" => Some("Parsing"),
        "see" => Some("Checking"),
        "summarize" | "give" | "provide" | "answer" | "write_response" => {
            Some("Synthesizing findings")
        }
        _ => None,
    }
}

/// Distills raw `thinking.delta` reasoning text into a crisp Gemini / Claude-style live goal headline
/// (e.g. `"Let's run tests and clippy to give a real assessment."` -> `"Running tests and clippy to give a real assessment"`).
pub fn distill_thought_into_focus_goal(raw: &str, is_streaming: bool) -> Option<String> {
    let cleaned_dashes = raw.replace('\u{2014}', " - ").replace('`', "");
    let slice = if is_streaming
        && !cleaned_dashes.ends_with(|c: char| {
            c.is_whitespace() || matches!(c, '.' | '!' | '?' | ':' | ';' | ',')
        }) {
        match cleaned_dashes.rfind(char::is_whitespace) {
            Some(idx) => &cleaned_dashes[..idx],
            None => return None,
        }
    } else {
        cleaned_dashes.as_str()
    };

    // Split into candidate sentences from newest to oldest
    let mut clauses: Vec<&str> = Vec::new();
    for para in slice.lines() {
        let p = para.trim();
        if p.is_empty() {
            continue;
        }
        let mut start = 0usize;
        let bytes = p.as_bytes();
        for i in 0..bytes.len() {
            if matches!(bytes[i], b'.' | b'!' | b'?')
                && (i + 1 == bytes.len() || bytes[i + 1] == b' ')
            {
                let seg = p[start..=i].trim();
                if !seg.is_empty() {
                    clauses.push(seg);
                }
                start = i + 1;
            }
        }
        if start < p.len() {
            let tail = p[start..].trim();
            if !tail.is_empty() {
                clauses.push(tail);
            }
        }
    }

    for clause in clauses.into_iter().rev() {
        let mut s = clause
            .trim()
            .trim_matches(|c: char| matches!(c, '.' | '!' | '?' | ':' | ';' | '-' | '*' | '#'))
            .trim();
        for filler in [
            "Okay, ",
            "OK, ",
            "Alright, ",
            "Now, ",
            "Next, ",
            "First, ",
            "Good, ",
            "Great, ",
            "So, ",
            "Hmm, ",
            "Bon, ",
            "Alors, ",
            "Maintenant, ",
            "Ensuite, ",
        ] {
            if s.len() > filler.len()
                && s.get(..filler.len())
                    .is_some_and(|head| head.eq_ignore_ascii_case(filler))
            {
                s = s[filler.len()..].trim();
            }
        }

        let lower = s.to_lowercase();
        if lower.len() < 12 || s.split_whitespace().count() < 3 {
            continue;
        }
        // Skip meta user-prompt restatements or rhetorical self-questions
        if lower.starts_with("the user ")
            || lower.starts_with("user asks")
            || lower.starts_with("user wants")
            || lower.starts_with("l'utilisateur ")
            || clause.trim_end().ends_with('?')
        {
            continue;
        }

        // 1. English first-person intent openers (`Let me ...`, `Let's ...`, `I should ...`, `I'll ...`)
        let en_prefixes = [
            "now let me ",
            "now let's ",
            "now lets ",
            "now i'll ",
            "now i will ",
            "let me ",
            "let's ",
            "lets ",
            "i'll ",
            "i will ",
            "i should ",
            "i need to ",
            "i'm going to ",
            "i am going to ",
            "we should ",
            "we can ",
            "time to ",
        ];
        for pref in en_prefixes {
            if lower.starts_with(pref) {
                let Some(raw_after) = s.get(pref.len()..) else {
                    continue;
                };
                let after = raw_after.trim();
                let mut words = after.splitn(2, char::is_whitespace);
                let verb = words.next().unwrap_or("").to_lowercase();
                let rest = words.next().unwrap_or("").trim();
                if let Some(gerund) = to_english_gerund(&verb) {
                    if gerund == "Synthesizing findings" {
                        return Some(gerund.to_string());
                    }
                    let rest_clean = if verb == "look" {
                        rest.strip_prefix("at ")
                            .or_else(|| rest.strip_prefix("into "))
                            .unwrap_or(rest)
                    } else if verb == "grep" {
                        rest.strip_prefix("for ").unwrap_or(rest)
                    } else {
                        rest
                    };
                    if rest_clean.is_empty() {
                        return Some(gerund.to_string());
                    }
                    return Some(truncate_word_boundary(
                        &format!("{gerund} {rest_clean}"),
                        68,
                    ));
                }
            }
        }

        // 2. French first-person intent openers (`Je vais ...`, `On va ...`, `Il faut ...`)
        let fr_prefixes = [
            "je vais ",
            "on va ",
            "il faut ",
            "essayons de ",
            "commencons par ",
            "commençons par ",
        ];
        for pref in fr_prefixes {
            if lower.starts_with(pref) {
                let Some(raw_after) = s.get(pref.len()..) else {
                    continue;
                };
                let after = raw_after.trim();
                let mut words = after.splitn(2, char::is_whitespace);
                let verb = words.next().unwrap_or("").to_lowercase();
                let rest = words.next().unwrap_or("").trim();
                let nominal = match verb.as_str() {
                    "lire" | "parcourir" => Some("Reading"),
                    "verifier" | "vérifier" => Some("Checking"),
                    "analyser" | "etudier" | "étudier" => Some("Analyzing"),
                    "chercher" | "rechercher" => Some("Searching"),
                    "explorer" => Some("Exploring"),
                    "regarder" | "inspecter" | "voir" => Some("Inspecting"),
                    "modifier" | "editer" | "éditer" | "mettre" => Some("Updating"),
                    "corriger" => Some("Fixing"),
                    "executer" | "exécuter" | "lancer" => Some("Running"),
                    "tester" => Some("Running tests"),
                    "rediger" | "rédiger" | "repondre" | "répondre" => {
                        return Some("Synthesizing response".to_string());
                    }
                    _ => None,
                };
                if let Some(nom) = nominal {
                    if rest.is_empty() {
                        return Some(nom.to_string());
                    }
                    return Some(truncate_word_boundary(&format!("{nom} {rest}"), 68));
                }
            }
        }

        // 3. Clause already starts with an English gerund (`Checking ...`, `Exploring ...`, `Running ...`)
        let first_word = lower.split_whitespace().next().unwrap_or("");
        if first_word.len() >= 6
            && first_word.ends_with("ing")
            && !matches!(
                first_word,
                "nothing" | "something" | "everything" | "anything"
            )
        {
            let mut chars = s.chars();
            if let Some(first_c) = chars.next() {
                let cap = format!("{}{}", first_c.to_uppercase(), chars.as_str());
                return Some(truncate_word_boundary(&cap, 68));
            }
        }
    }
    None
}

pub fn describe_shell_command_goal(raw_cmd: &str) -> String {
    let clean = strip_leading_cd(raw_cmd);
    let lower = clean.to_lowercase();
    if lower.contains("cargo clippy") {
        "Running Clippy static analysis".to_string()
    } else if lower.contains("cargo test") {
        "Running Rust test suite".to_string()
    } else if lower.contains("pytest")
        || lower.contains("vitest")
        || lower.contains("jest")
        || lower.contains("npm test")
        || lower.contains("pnpm test")
        || lower.contains("go test")
    {
        "Running test suite".to_string()
    } else if lower.contains("cargo build --release") {
        "Building optimized release binary".to_string()
    } else if lower.contains("cargo check") || lower.contains("cargo build") {
        "Checking Rust compilation".to_string()
    } else if lower.contains("npm run build")
        || lower.contains("pnpm build")
        || lower.contains("tsc")
    {
        "Building project bundle".to_string()
    } else if lower.contains("wc -l") && lower.contains("git ") {
        "Inspecting module sizes and Git history".to_string()
    } else if lower.contains("wc -l") {
        "Measuring source file sizes and structure".to_string()
    } else if lower.contains("git status")
        || lower.contains("git log")
        || lower.contains("git diff")
    {
        "Inspecting Git status and commit history".to_string()
    } else if lower.starts_with("pwd") || lower.starts_with("ls ") || lower.contains("du -sh") {
        "Exploring workspace directory layout".to_string()
    } else if lower.contains("grep ") || lower.contains("rg ") || lower.contains("awk ") {
        "Scanning source files for patterns".to_string()
    } else {
        format!("Running `{}`", truncate_one_line(clean, 48))
    }
}

pub fn synthesize_goal_from_tool_args(
    name: &str,
    args: &Value,
    server: Option<&str>,
    intent: Option<&str>,
) -> String {
    if let Some(i) = intent.map(str::trim).filter(|s| !s.is_empty()) {
        return truncate_word_boundary(i, 68);
    }
    let short = strip_module_prefix(name);
    let paths = extract_paths_list_from_args(args);
    let is_outline =
        args.get("outline").and_then(Value::as_bool) == Some(true) || short == "outline";

    match short {
        "read" | "read_file" | "view" | "outline" => {
            if paths.len() == 1 && (paths[0] == "." || paths[0] == "./") {
                "Exploring workspace directory tree".to_string()
            } else if paths.len() == 1 && !paths[0].rsplit('/').next().unwrap_or("").contains('.') {
                format!("Exploring `{}/` directory", paths[0].trim_matches('/'))
            } else if is_outline {
                if paths.len() > 1 {
                    format!(
                        "Mapping structure of {} modules ({})",
                        paths.len(),
                        format_paths_compact(&paths)
                    )
                } else {
                    format!(
                        "Inspecting code outline of {}",
                        format_paths_compact(&paths)
                    )
                }
            } else {
                format!("Inspecting {}", format_paths_compact(&paths))
            }
        }
        "write" | "write_file" | "create" => {
            format!("Creating {}", format_paths_compact(&paths))
        }
        "edit" | "multi_edit" | "patch" | "replace" => {
            format!("Updating {}", format_paths_compact(&paths))
        }
        "delete" | "remove" => {
            format!("Removing {}", format_paths_compact(&paths))
        }
        "glob" | "list" | "ls" | "find" => {
            let pat = args.get("pattern").and_then(Value::as_str).unwrap_or("*");
            format!("Locating files matching `{}`", truncate_one_line(pat, 36))
        }
        "grep" | "ripgrep" | "search_code" => {
            let pat = args
                .get("pattern")
                .or_else(|| args.get("query"))
                .and_then(Value::as_str)
                .unwrap_or("pattern");
            let scope = args
                .get("path")
                .or_else(|| args.get("dir"))
                .and_then(Value::as_str)
                .filter(|s| !s.is_empty());
            match scope {
                Some(sc) => format!(
                    "Searching `{}` in {}",
                    truncate_one_line(pat, 32),
                    sc.trim_start_matches("./")
                ),
                None => format!("Searching codebase for `{}`", truncate_one_line(pat, 36)),
            }
        }
        "run" | "bash" | "exec" => {
            let cmd = args
                .get("command")
                .or_else(|| args.get("cmd"))
                .and_then(Value::as_str)
                .unwrap_or("command");
            describe_shell_command_goal(cmd)
        }
        "git_status" => "Checking Git working tree status".to_string(),
        "git" => "Inspecting Git repository".to_string(),
        "diagnostics" => "Checking workspace compiler diagnostics".to_string(),
        "fetch" => {
            let u = args
                .get("url")
                .and_then(Value::as_str)
                .unwrap_or("resource");
            format!("Fetching {}", truncate_one_line(u, 46))
        }
        "search" | "web_search" => {
            let q = args.get("query").and_then(Value::as_str).unwrap_or("web");
            format!("Researching \"{}\"", truncate_one_line(q, 42))
        }
        other => {
            if let Some(srv) = server.filter(|s| !s.is_empty()) {
                format!(
                    "{} · {}",
                    format_connector_brand(srv),
                    other.replace(['_', '-'], " ")
                )
            } else {
                format!("Running {}", other.replace(['_', '-'], " "))
            }
        }
    }
}

fn synthesize_goal_from_step(t: &ToolStepRecord) -> String {
    if let Some(ref d) = t.detail.as_deref().filter(|s| !s.trim().is_empty()) {
        return truncate_word_boundary(d, 68);
    }
    if let Some(ref cmd) = t.shell_command {
        return describe_shell_command_goal(cmd);
    }
    let desc = describe_tool_step(t);
    if desc.target.is_empty() {
        desc.running_verb
    } else {
        format!(
            "{} {}",
            desc.running_verb,
            truncate_one_line(&desc.target, 48)
        )
    }
}

pub fn format_tool_call_label(name: &str, args: &Value) -> (String, Option<String>) {
    let short = strip_module_prefix(name);
    let paths = extract_paths_list_from_args(args);
    let primary_path = (!paths.is_empty()).then(|| format_paths_compact(&paths));

    let label = match short {
        "read" | "read_file" | "view" | "outline" => match primary_path.as_deref() {
            Some(p) => format!("Read {p}"),
            None => "Read file".to_string(),
        },
        "write" | "write_file" | "create" => match primary_path.as_deref() {
            Some(p) => format!("Write {p}"),
            None => "Write file".to_string(),
        },
        "edit" | "multi_edit" | "patch" | "replace" => match primary_path.as_deref() {
            Some(p) => format!("Edit {p}"),
            None => "Edit file".to_string(),
        },
        "glob" => {
            let pat = args.get("pattern").and_then(Value::as_str).unwrap_or("*");
            format!("Find files {pat}")
        }
        "grep" => {
            let pat = args
                .get("pattern")
                .or_else(|| args.get("query"))
                .and_then(Value::as_str)
                .unwrap_or("...");
            format!("Search \"{}\"", truncate_one_line(pat, 36))
        }
        "run" | "bash" | "exec" => {
            let cmd = args
                .get("command")
                .or_else(|| args.get("cmd"))
                .and_then(Value::as_str)
                .unwrap_or("command");
            format!("Run `{}`", truncate_one_line(strip_leading_cd(cmd), 56))
        }
        "git_status" => "Git status".to_string(),
        "git" => {
            if let Some(arr) = args.get("args").and_then(Value::as_array) {
                let joined: Vec<&str> = arr.iter().filter_map(Value::as_str).collect();
                if !joined.is_empty() {
                    return (
                        format!("Git {}", truncate_one_line(&joined.join(" "), 44)),
                        None,
                    );
                }
            }
            "Git".to_string()
        }
        "diagnostics" => "LSP diagnostics".to_string(),
        "search" => {
            let q = args.get("query").and_then(Value::as_str).unwrap_or("web");
            format!("Search \"{}\"", truncate_one_line(q, 38))
        }
        "fetch" => {
            let u = args.get("url").and_then(Value::as_str).unwrap_or("url");
            format!("Fetch {}", truncate_one_line(u, 48))
        }
        other => match primary_path.as_deref() {
            Some(p) => format!("{other} {p}"),
            None => other.replace('_', " "),
        },
    };
    (label, primary_path)
}

pub fn count_diff_lines(diff: &str) -> (usize, usize) {
    let mut add = 0usize;
    let mut del = 0usize;
    for line in diff.lines() {
        if line.starts_with("+++") || line.starts_with("---") || line.starts_with("@@") {
            continue;
        }
        if line.starts_with('+') {
            add += 1;
        } else if line.starts_with('-') {
            del += 1;
        }
    }
    (add, del)
}

pub fn truncate_one_line(s: &str, max_chars: usize) -> String {
    let first_line = s.lines().next().unwrap_or("");
    let count = first_line.chars().count();
    if count <= max_chars {
        first_line.to_string()
    } else {
        let head: String = first_line
            .chars()
            .take(max_chars.saturating_sub(1))
            .collect();
        format!("{head}…")
    }
}

fn preview_multiline(s: &str, max_lines: usize) -> String {
    let lines: Vec<&str> = s.lines().collect();
    if lines.len() <= max_lines {
        s.to_string()
    } else {
        let mut head = lines[..max_lines].join("\n");
        head.push_str(&format!("\n… (+{} lines)", lines.len() - max_lines));
        head
    }
}

fn preview_json_params(v: &Value) -> String {
    if let Some(cmd) = v.get("command").and_then(Value::as_str) {
        return format!("$ {cmd}");
    }
    if let Some(path) = v.get("path").and_then(Value::as_str) {
        return format!("path: {path}");
    }
    serde_json::to_string_pretty(v)
        .map(|s| preview_multiline(&s, 6))
        .unwrap_or_default()
}

pub fn format_duration_ms(ms: u64) -> String {
    if ms < 1000 {
        format!("{ms}ms")
    } else if ms < 60_000 {
        format!("{:.1}s", ms as f64 / 1000.0)
    } else {
        let mins = ms / 60_000;
        let secs = (ms % 60_000) / 1000;
        format!("{mins}m {secs}s")
    }
}

pub fn format_tokens(tokens: u64) -> String {
    if tokens >= 1_000_000 {
        format!("{:.1}M", tokens as f64 / 1_000_000.0)
    } else if tokens >= 1_000 {
        format!("{:.1}k", tokens as f64 / 1_000.0)
    } else {
        tokens.to_string()
    }
}

pub fn format_relative_timestamp(iso: Option<&str>) -> String {
    let Some(epoch_ms) = iso.and_then(parse_iso_epoch_ms) else {
        return String::new();
    };
    let now_ms = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_millis() as i64)
        .unwrap_or(0);
    let diff_secs = ((now_ms - epoch_ms as i64) / 1000).max(0);
    if diff_secs < 60 {
        "now".to_string()
    } else if diff_secs < 3600 {
        format!("{}m", diff_secs / 60)
    } else if diff_secs < 86_400 {
        format!("{}h", diff_secs / 3600)
    } else if diff_secs < 86_400 * 30 {
        format!("{}d", diff_secs / 86_400)
    } else {
        format!("{}mo", diff_secs / (86_400 * 30))
    }
}

pub fn parse_iso_epoch_ms(raw: &str) -> Option<u64> {
    let s = raw.trim();
    if s.len() < 19 {
        return None;
    }
    let year: i64 = s.get(0..4)?.parse().ok()?;
    let month: i64 = s.get(5..7)?.parse().ok()?;
    let day: i64 = s.get(8..10)?.parse().ok()?;
    let hour: i64 = s.get(11..13)?.parse().ok()?;
    let min: i64 = s.get(14..16)?.parse().ok()?;
    let sec: i64 = s.get(17..19)?.parse().ok()?;

    let rest = &s[19..];
    let (frac_ms, tz_part) = if let Some(after_dot) = rest.strip_prefix('.') {
        let digits_len = after_dot.chars().take_while(char::is_ascii_digit).count();
        let digits = &after_dot[..digits_len];
        let mut ms_str = digits.chars().take(3).collect::<String>();
        while ms_str.len() < 3 {
            ms_str.push('0');
        }
        let ms: i64 = ms_str.parse().unwrap_or(0);
        (ms, &after_dot[digits_len..])
    } else {
        (0, rest)
    };

    let tz_offset_secs: i64 = if tz_part.is_empty() || tz_part == "Z" || tz_part == "z" {
        0
    } else if (tz_part.starts_with('+') || tz_part.starts_with('-')) && tz_part.len() >= 6 {
        let sign = if tz_part.starts_with('-') { -1 } else { 1 };
        let th: i64 = tz_part.get(1..3)?.parse().ok()?;
        let tm: i64 = tz_part.get(4..6)?.parse().ok()?;
        sign * (th * 3600 + tm * 60)
    } else {
        0
    };

    let days = days_from_civil(year, month, day);
    let utc_secs = days * 86_400 + hour * 3600 + min * 60 + sec - tz_offset_secs;
    if utc_secs < 0 {
        return None;
    }
    Some((utc_secs as u64) * 1000 + (frac_ms as u64))
}

fn days_from_civil(y: i64, m: i64, d: i64) -> i64 {
    let yr = y - i64::from(m <= 2);
    let era = if yr >= 0 { yr } else { yr - 399 } / 400;
    let yoe = yr - era * 400;
    let doy = (153 * (m + if m > 2 { -3 } else { 9 }) + 2) / 5 + d - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    era * 146_097 + doe - 719_468
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::protocol::{TideAgentFeatures, TideAgentInterface};

    #[test]
    fn adapts_ui_profile_between_coding_and_non_coding_app_manifests() {
        let mut st = AppState::new(
            "http://127.0.0.1:18920/v1".into(),
            "support-bot".into(),
            "/tmp".into(),
            Some("main".into()),
            "qwen2.5:7b".into(),
            "build".into(),
            BTreeSet::new(),
        );
        st.agent_info = Some(TideAgentInfo {
            id: "support-bot".into(),
            name: "Customer Support".into(),
            category: Some("support".into()),
            interface: Some(TideAgentInterface {
                greeting: Some("Welcome to Support!".into()),
                workdir_mode: Some("none".into()),
                features: Some(TideAgentFeatures {
                    workspace: Some(false),
                    show_work: Some(false),
                    ..Default::default()
                }),
                ..Default::default()
            }),
            ..Default::default()
        });
        st.sync_mode_and_model_from_manifest();
        assert!(!st.is_coding_app());
        assert!(!st.show_work_enabled());
        assert!(st.available_modes().is_empty());
        assert_eq!(st.mode, "");

        // Coding manifest WITHOUT declared runtime.modes -> coding chrome enabled, but NO mode sent (avoids 422)!
        st.agent_info = Some(TideAgentInfo {
            id: "my-coder".into(),
            name: "My Coder".into(),
            category: Some("coding".into()),
            interface: Some(TideAgentInterface {
                workdir_mode: Some("auto".into()),
                features: Some(TideAgentFeatures {
                    workspace: Some(true),
                    show_work: Some(true),
                    ..Default::default()
                }),
                ..Default::default()
            }),
            ..Default::default()
        });
        st.sync_mode_and_model_from_manifest();
        assert!(st.is_coding_app());
        assert!(st.show_work_enabled());
        assert!(st.available_modes().is_empty());
        assert_eq!(st.mode, "");

        // Coding manifest WITH declared runtime.modes (like Tide Build) -> all declared modes active!
        st.agent_info = Some(TideAgentInfo {
            id: "tide-build".into(),
            name: "Tide Build".into(),
            category: Some("coding".into()),
            interface: Some(TideAgentInterface {
                workdir_mode: Some("auto".into()),
                default_mode: Some("build".into()),
                modes: vec![
                    TideAgentMode {
                        id: "plan".into(),
                        label: Some("Plan".into()),
                        description: None,
                        accent: Some("cyan".into()),
                        default: false,
                    },
                    TideAgentMode {
                        id: "build".into(),
                        label: Some("Build".into()),
                        description: None,
                        accent: Some("blue".into()),
                        default: true,
                    },
                    TideAgentMode {
                        id: "review".into(),
                        label: Some("Review".into()),
                        description: None,
                        accent: Some("amber".into()),
                        default: false,
                    },
                ],
                features: Some(TideAgentFeatures {
                    workspace: Some(true),
                    show_work: Some(true),
                    ..Default::default()
                }),
                ..Default::default()
            }),
            ..Default::default()
        });
        st.sync_mode_and_model_from_manifest();
        assert!(st.is_coding_app());
        assert!(st.show_work_enabled());
        assert_eq!(st.available_modes().len(), 3);
        assert_eq!(st.mode, "build");

        // Unresolved template models (like `{{env.TIDE_LLM_MODEL}}`) or unserved manifest models
        // must never clobber the active gateway model in interactive TUI sessions!
        st.model = "qwen2.5:7b".into();
        st.gateway_models = vec!["qwen2.5:7b".into()];
        if let Some(ref mut info) = st.agent_info {
            if let Some(ref mut iface) = info.interface {
                iface.models = vec![TideAgentModel {
                    id: "{{env.TIDE_LLM_MODEL}}".into(),
                    default: true,
                }];
            }
        }
        st.sync_mode_and_model_from_manifest();
        assert_eq!(st.model, "qwen2.5:7b");
    }

    #[test]
    fn handles_typed_forms_secrets_connectors_and_child_approvals() {
        let mut st = AppState::new(
            "http://127.0.0.1:18920/v1".into(),
            "tide-build".into(),
            "/tmp/repo".into(),
            Some("main".into()),
            "qwen2.5:7b".into(),
            "build".into(),
            BTreeSet::new(),
        );

        // 1. Multi-field form
        st.reduce_sse_envelope(TideSseEnvelope {
            sse_id: None,
            event_type: "approval.requested".into(),
            data: json!({
                "id": "app_form_1",
                "kind": "question",
                "response_type": "answer",
                "question": "Deploy settings",
                "form": [
                    {"name": "service", "label": "Service", "type": "text", "required": true, "default": "api"},
                    {"name": "replicas", "label": "Replicas", "type": "integer", "required": true, "default": 3},
                    {"name": "tls", "label": "Enable TLS", "type": "boolean", "default": true}
                ]
            }),
        });
        match &st.pending_interaction.as_ref().expect("form").kind {
            InteractionKind::Form { fields, .. } => {
                let obj = build_typed_form_answer(fields).expect("valid form");
                assert_eq!(obj, json!({"service": "api", "replicas": 3, "tls": true}));
            }
            other => panic!("expected Form, got {other:?}"),
        }
        st.pending_interaction = None;

        // 2. Masked secret
        st.reduce_sse_envelope(TideSseEnvelope {
            sse_id: None,
            event_type: "approval.requested".into(),
            data: json!({
                "id": "app_sec_1",
                "response_type": "secret",
                "secret_key": "STRIPE_SECRET_KEY",
                "question": "Paste Stripe test key"
            }),
        });
        assert!(matches!(
            st.pending_interaction.as_ref().expect("secret").kind,
            InteractionKind::Secret { .. }
        ));
        st.pending_interaction = None;

        // 3. Child sub-agent approval routed to child conversation
        st.reduce_sse_envelope(TideSseEnvelope {
            sse_id: None,
            event_type: "approval.requested".into(),
            data: json!({
                "id": "app_sub_1",
                "conversation": "conv_1~run_explorer",
                "path": ["explorer#run_explorer"],
                "kind": "tool_call",
                "tool": "bash.run",
                "params": {"command": "cargo test"}
            }),
        });
        let p = st.pending_interaction.as_ref().expect("sub approval");
        assert_eq!(
            p.target_conversation_id.as_deref(),
            Some("conv_1~run_explorer")
        );
        assert_eq!(p.subagent_label.as_deref(), Some("explorer#run_explorer"));
    }

    #[test]
    fn sanitizes_upstream_402_and_halts_retry_loop_immediately() {
        let mut st = AppState::new(
            "http://127.0.0.1:18920/v1".into(),
            "tide-build".into(),
            "/tmp/repo".into(),
            Some("main".into()),
            "qwen2.5:7b".into(),
            "build".into(),
            BTreeSet::new(),
        );
        st.turns.push(TurnRecord::new(Some("hello".into())));

        st.reduce_sse_envelope(TideSseEnvelope {
            sse_id: None,
            event_type: "turn.retry".into(),
            data: json!({
                "attempt": 1,
                "max": 10,
                "message": "This request requires more credits, or fewer max_tokens. You requested up to 8192 tokens, but can only afford 1135. To increase, visit https://openrouter.ai/settings/credits and add more credits"
            }),
        });

        assert!(st.pending_auth_abort);
        assert_eq!(st.status, RuntimeStatus::Error);
        let turn = st.turns.last().expect("turn");
        assert_eq!(turn.status, TurnLifecycle::Errored);
        assert_eq!(turn.error_title.as_deref(), Some("Not enough credit"));
        let msg = turn.error_message.as_deref().expect("error_message");
        assert!(msg.contains("1 135"));
        assert!(msg.contains("8 192"));
        assert!(turn.latest_retry().is_none());

        // Subsequent `turn.ended` with `interrupted` after abort MUST NOT overwrite `Errored`!
        st.reduce_sse_envelope(TideSseEnvelope {
            sse_id: None,
            event_type: "turn.ended".into(),
            data: json!({ "status": "interrupted" }),
        });
        assert_eq!(
            st.turns.last().expect("turn").status,
            TurnLifecycle::Errored
        );
    }

    #[test]
    fn distills_live_reasoning_and_multi_path_tools_into_contextual_goals() {
        // 1. English & French reasoning distillation (including UTF-8 prefixes and streaming partial words)
        assert_eq!(
            distill_thought_into_focus_goal(
                "The user asks what I think. Let's run tests and clippy to give a real assessment.",
                false
            )
            .as_deref(),
            Some("Running tests and clippy to give a real assessment")
        );
        assert_eq!(
            distill_thought_into_focus_goal(
                "Okay, let me grep for route paths to summarize API coverage.",
                false
            )
            .as_deref(),
            Some("Searching route paths to summarize API coverage")
        );
        assert_eq!(
            distill_thought_into_focus_goal(
                "Évaluons d'abord. Je vais vérifier l'architecture du runtime.",
                false
            )
            .as_deref(),
            Some("Checking l'architecture du runtime")
        );
        // Streaming mid-word does not flicker partial words
        assert_eq!(
            distill_thought_into_focus_goal("Let me inspect Cargo.toml and READM", true).as_deref(),
            Some("Inspecting Cargo.toml and")
        );

        // 2. Multi-path `filesystem.read` & `outline: true` formatting
        let (lbl, primary) = format_tool_call_label(
            "filesystem.read",
            &json!({"outline": true, "paths": ["src/tui.rs", "src/state.rs", "src/client.rs"]}),
        );
        assert_eq!(lbl, "Read tui.rs, state.rs (+1 file)");
        assert_eq!(primary.as_deref(), Some("tui.rs, state.rs (+1 file)"));

        // 3. Shell pipeline classification & `cd ... &&` stripping
        assert_eq!(
            strip_leading_cd("cd /home/paul/sandbox/tidecode-cli && cargo clippy --release 2>&1"),
            "cargo clippy --release 2>&1"
        );
        assert_eq!(
            describe_shell_command_goal(
                "cd /home/paul/sandbox/tidecode-cli && cargo clippy --release 2>&1"
            ),
            "Running Clippy static analysis"
        );
    }
}
