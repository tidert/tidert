use std::collections::HashMap;

use serde::{Deserialize, Serialize};
use serde_json::Value;

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideMeProject {
    pub id: String,
    pub name: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideMeAccount {
    pub id: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideMeProfile {
    pub kind: Option<String>,
    #[serde(default)]
    pub client_token: bool,
    pub allow_workdir: Option<bool>,
    #[serde(default)]
    pub agents: Vec<String>,
    pub user: Option<TideMeUser>,
    pub project: Option<TideMeProject>,
    pub account: Option<TideMeAccount>,
    pub plan: Option<TideUserPlan>,
    pub locale: Option<String>,
    pub timezone: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideMeUser {
    pub id: String,
    pub email: Option<String>,
    pub name: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideUsageLine {
    #[serde(default)]
    pub counter: String,
    #[serde(default)]
    pub period: String,
    #[serde(default)]
    pub used: u64,
    pub limit: Option<u64>,
    pub resets_at: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideUserPlan {
    pub key: Option<String>,
    pub name: Option<String>,
    pub until: Option<String>,
    #[serde(default)]
    pub features: Value,
    #[serde(default)]
    pub usage: Vec<TideUsageLine>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideUserUsageResponse {
    pub user: Option<String>,
    pub plan: Option<String>,
    pub plan_name: Option<String>,
    pub plan_until: Option<String>,
    #[serde(default)]
    pub features: Value,
    #[serde(default)]
    pub usage: Vec<TideUsageLine>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TidePlanLimit {
    #[serde(default)]
    pub counter: String,
    #[serde(default)]
    pub period: String,
    #[serde(default)]
    pub amount: u64,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TidePlanCatalogItem {
    pub key: String,
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub is_default: bool,
    pub position: Option<i64>,
    #[serde(default)]
    pub features: Value,
    #[serde(default)]
    pub limits: Vec<TidePlanLimit>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideAgentMode {
    pub id: String,
    pub label: Option<String>,
    pub description: Option<String>,
    pub accent: Option<String>,
    #[serde(default)]
    pub default: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideSlashCommand {
    pub command: String,
    pub description: Option<String>,
    pub template: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideQuickPrompt {
    #[serde(default)]
    pub label: String,
    #[serde(default)]
    pub prompt: Option<String>,
    #[serde(default)]
    pub message: Option<String>,
}

impl TideQuickPrompt {
    pub fn effective_message(&self) -> &str {
        self.message
            .as_deref()
            .filter(|s| !s.trim().is_empty())
            .or_else(|| self.prompt.as_deref().filter(|s| !s.trim().is_empty()))
            .unwrap_or(self.label.as_str())
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideAgentModel {
    pub id: String,
    #[serde(default)]
    pub default: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideAttachmentPolicy {
    pub enabled: Option<bool>,
    pub max_files: Option<usize>,
    pub max_file_bytes: Option<u64>,
    #[serde(default)]
    pub categories: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideClientToolSpec {
    pub name: String,
    pub description: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideAgentFeatures {
    pub show_work: Option<bool>,
    pub thinking: Option<bool>,
    pub subagents: Option<bool>,
    pub workspace: Option<bool>,
    pub user_skills: Option<bool>,
    pub agent_can_switch_mode: Option<bool>,
    #[serde(default)]
    pub connectors_required: Value,
    pub one_shot: Option<bool>,
    pub voice: Option<bool>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideAgentInterface {
    pub greeting: Option<String>,
    #[serde(default)]
    pub quick_prompts: Vec<TideQuickPrompt>,
    #[serde(default)]
    pub slash_commands: Vec<TideSlashCommand>,
    pub workdir_mode: Option<String>,
    #[serde(default)]
    pub modes: Vec<TideAgentMode>,
    pub default_mode: Option<String>,
    #[serde(default)]
    pub models: Vec<TideAgentModel>,
    pub attachments: Option<TideAttachmentPolicy>,
    #[serde(default)]
    pub client_tools: Vec<TideClientToolSpec>,
    pub features: Option<TideAgentFeatures>,
    pub theme: Option<Value>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideAgentInfo {
    pub id: String,
    pub name: String,
    pub description: Option<String>,
    pub category: Option<String>,
    #[serde(default)]
    pub kind: String,
    pub icon_url: Option<String>,
    #[serde(default)]
    pub owned: bool,
    pub interface: Option<TideAgentInterface>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideAgentDocEntry {
    #[serde(default)]
    pub page: String,
    pub slug: Option<String>,
    pub title: Option<String>,
    pub summary: Option<String>,
    pub content: Option<String>,
}

impl TideAgentDocEntry {
    pub fn effective_slug(&self) -> &str {
        if !self.page.is_empty() {
            &self.page
        } else {
            self.slug.as_deref().unwrap_or("")
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideConnector {
    pub id: String,
    #[serde(default)]
    pub provider: String,
    #[serde(default)]
    pub kind: String,
    #[serde(default)]
    pub mode: String,
    #[serde(default)]
    pub required: bool,
    #[serde(default)]
    pub status: String,
}

impl TideConnector {
    pub fn is_connected(&self) -> bool {
        matches!(
            self.status.as_str(),
            "connected" | "ready" | "active" | "authorized"
        )
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideConnectorConnectResponse {
    pub url: Option<String>,
    pub auth_url: Option<String>,
    pub authorize_url: Option<String>,
    pub state: Option<String>,
    pub status: Option<String>,
}

impl TideConnectorConnectResponse {
    pub fn authorize_url(&self) -> Option<&str> {
        self.authorize_url
            .as_deref()
            .filter(|s| !s.is_empty())
            .or_else(|| self.auth_url.as_deref().filter(|s| !s.is_empty()))
            .or_else(|| self.url.as_deref().filter(|s| !s.is_empty()))
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideManagedMcpServer {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub server_id: String,
    #[serde(default)]
    pub display_name: String,
    #[serde(default)]
    pub transport: String,
    pub command: Option<String>,
    #[serde(default)]
    pub args: Vec<String>,
    pub url: Option<String>,
    pub auth_type: Option<String>,
    #[serde(default)]
    pub secret_keys: Vec<String>,
    pub package: Option<String>,
    pub status: Option<String>,
    pub tool_count: Option<usize>,
    #[serde(default)]
    pub oauth_required: bool,
    #[serde(default)]
    pub oauth_connected: bool,
    pub error: Option<String>,
}

impl TideManagedMcpServer {
    pub fn effective_id(&self) -> &str {
        if !self.server_id.is_empty() {
            &self.server_id
        } else {
            &self.id
        }
    }

    pub fn effective_name(&self) -> &str {
        if !self.display_name.is_empty() {
            &self.display_name
        } else {
            self.effective_id()
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideMcpProbeResult {
    #[serde(default)]
    pub ok: bool,
    #[serde(default)]
    pub tool_count: usize,
    #[serde(default)]
    pub tool_names: Vec<String>,
    pub error: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideKnowledgeBase {
    pub id: String,
    #[serde(default)]
    pub name: String,
    pub created_at: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideKnowledgeDocument {
    pub id: String,
    #[serde(default)]
    pub name: String,
    pub status: Option<String>,
    pub source_type: Option<String>,
    pub url: Option<String>,
    pub folder: Option<String>,
    pub chunks: Option<u64>,
    pub bytes: Option<u64>,
    pub pages: Option<u64>,
    pub error: Option<String>,
    pub created_at: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideKnowledgeHit {
    #[serde(default)]
    pub text: String,
    pub source: Option<String>,
    pub score: Option<f64>,
    pub chunk: Option<u64>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideRunUsage {
    #[serde(default)]
    pub input_tokens: u64,
    #[serde(default)]
    pub output_tokens: u64,
    #[serde(default)]
    pub cache_read_tokens: u64,
    #[serde(default)]
    pub reasoning_tokens: u64,
    #[serde(default)]
    pub llm_calls: u64,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideRunView {
    #[serde(default)]
    pub run: String,
    #[serde(default)]
    pub agent: String,
    #[serde(default)]
    pub conversation: String,
    #[serde(default)]
    pub status: String,
    #[serde(default)]
    pub task: String,
    #[serde(default)]
    pub tool_calls: u64,
    pub current_tool: Option<String>,
    #[serde(default)]
    pub duration_ms: u64,
    pub parent_run: Option<String>,
    pub result: Option<String>,
    pub error: Option<String>,
    pub started_at: Option<String>,
    pub ended_at: Option<String>,
    pub usage: Option<TideRunUsage>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideToolScreen {
    #[serde(default)]
    pub call_id: String,
    #[serde(default)]
    pub tool: String,
    #[serde(default)]
    pub uri: String,
    pub result: Option<Value>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideReplayOutcome {
    pub status: Option<String>,
    pub text: Option<String>,
    pub error: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideReplayComparison {
    #[serde(default)]
    pub tool: String,
    #[serde(default)]
    pub verdict: String,
    #[serde(default)]
    pub same_args: bool,
    pub args: Option<Value>,
    pub original: Option<Value>,
    pub replay: Option<Value>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideReplayResponse {
    pub status: Option<String>,
    pub verdict: Option<String>,
    pub original: Option<TideReplayOutcome>,
    pub replay: Option<TideReplayOutcome>,
    #[serde(default)]
    pub comparisons: Vec<TideReplayComparison>,
    #[serde(default)]
    pub data: Vec<Value>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideFileHistoryEntry {
    #[serde(default)]
    pub path: String,
    pub seq: Option<u64>,
    pub action: Option<String>,
    pub tool: Option<String>,
    pub at: Option<String>,
    pub additions: Option<u64>,
    pub deletions: Option<u64>,
    pub diff: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideDaemonAppRecord {
    #[serde(default)]
    pub app_id: String,
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub version: String,
    #[serde(default)]
    pub description: String,
    #[serde(default)]
    pub category: String,
    #[serde(default)]
    pub author: String,
    #[serde(default)]
    pub enabled: bool,
    #[serde(default)]
    pub byok: bool,
    pub installed_at: Option<String>,
    pub updated_at: Option<String>,
    #[serde(default)]
    pub warnings: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideAttachment {
    pub hash: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub mime: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub size: Option<u64>,
    pub name: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideBackgroundTaskRecord {
    #[serde(default)]
    pub task_id: String,
    #[serde(default)]
    pub id: Option<String>,
    #[serde(default)]
    pub status: String,
    pub tool: Option<String>,
    pub label: Option<String>,
    pub elapsed_ms: Option<u64>,
    pub duration_ms: Option<u64>,
    pub error: Option<String>,
}

impl TideBackgroundTaskRecord {
    pub fn effective_id(&self) -> &str {
        if !self.task_id.is_empty() {
            &self.task_id
        } else {
            self.id.as_deref().unwrap_or("")
        }
    }

    pub fn effective_elapsed_ms(&self) -> Option<u64> {
        self.elapsed_ms.or(self.duration_ms)
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideConversationMemory {
    #[serde(default)]
    pub entries: HashMap<String, String>,
    #[serde(default)]
    pub facts: Vec<String>,
    #[serde(default)]
    pub goal: String,
    #[serde(default)]
    pub todos: Vec<TideTodoItem>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideMessagePin {
    pub message_id: String,
    pub text: Option<String>,
    pub author: Option<String>,
    pub message_ts: Option<String>,
    pub pinned_at: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TidePromptSnippet {
    pub id: String,
    pub title: String,
    pub body: String,
    #[serde(default)]
    pub tags: Vec<String>,
    pub created_at: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TidePreviewRecord {
    pub id: String,
    pub url: Option<String>,
    pub status: Option<String>,
    pub payload: Option<Value>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideWidgetRecord {
    pub id: String,
    pub kind: String,
    #[serde(default)]
    pub state: Value,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideFileContentResponse {
    pub path: String,
    #[serde(default)]
    pub content: String,
    pub size: Option<u64>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideUserSkill {
    pub name: String,
    #[serde(default)]
    pub description: String,
    pub instructions: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideGitInfo {
    #[serde(default)]
    pub is_repo: bool,
    pub branch: Option<String>,
    pub head: Option<String>,
    #[serde(default)]
    pub detached: bool,
    pub root: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideWorkspaceGitInitResponse {
    #[serde(default)]
    pub initialized: bool,
    pub workdir: Option<String>,
    pub git: Option<TideGitInfo>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideWorkspaceDirectoryEntry {
    pub name: String,
    pub path: String,
    #[serde(default)]
    pub is_git_repo: bool,
    #[serde(default)]
    pub is_project: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideWorkspaceInspectResponse {
    pub workdir: String,
    pub name: String,
    pub parent: Option<String>,
    pub home: Option<String>,
    #[serde(default)]
    pub is_project: bool,
    pub git: Option<TideGitInfo>,
    #[serde(default)]
    pub directories: Vec<TideWorkspaceDirectoryEntry>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideWorkspaceFileEntry {
    pub path: String,
    pub name: Option<String>,
    pub size: Option<u64>,
    pub modified_at: Option<String>,
    #[serde(default)]
    pub is_dir: bool,
    #[serde(rename = "type")]
    pub entry_type: Option<String>,
}

impl TideWorkspaceFileEntry {
    pub fn is_directory(&self) -> bool {
        self.is_dir
            || self.entry_type.as_deref() == Some("dir")
            || self.entry_type.as_deref() == Some("directory")
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideWorkspaceDiffFile {
    pub path: String,
    pub status: Option<String>,
    pub validation: Option<String>,
    pub diff: Option<String>,
    pub unified: Option<String>,
    pub unified_diff_pending: Option<String>,
    pub additions: Option<u64>,
    pub deletions: Option<u64>,
    pub insertions: Option<u64>,
    pub insertions_pending: Option<u64>,
    pub deletions_pending: Option<u64>,
}

impl TideWorkspaceDiffFile {
    pub fn effective_diff(&self) -> Option<&str> {
        self.unified_diff_pending
            .as_deref()
            .filter(|s| !s.is_empty())
            .or_else(|| self.unified.as_deref().filter(|s| !s.is_empty()))
            .or_else(|| self.diff.as_deref().filter(|s| !s.is_empty()))
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideContextToolTokens {
    pub name: String,
    pub tokens: u64,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideContextBreakdown {
    #[serde(default)]
    pub total: u64,
    #[serde(default)]
    pub instructions: u64,
    #[serde(default)]
    pub tools: u64,
    #[serde(default)]
    pub summary: u64,
    #[serde(default)]
    pub recalls: u64,
    #[serde(default)]
    pub user: u64,
    #[serde(default)]
    pub last_user: u64,
    #[serde(default)]
    pub assistant: u64,
    #[serde(default)]
    pub tool_calls: u64,
    #[serde(default)]
    pub tool_results: u64,
    #[serde(default)]
    pub media: u64,
    #[serde(default)]
    pub framing: u64,
    #[serde(default)]
    pub exact: bool,
    #[serde(default)]
    pub tool_list: Vec<TideContextToolTokens>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideContextWindow {
    #[serde(default)]
    pub used_tokens: u64,
    pub max_tokens: Option<u64>,
    pub limit: Option<u64>,
    pub available: Option<u64>,
    pub ratio: Option<f64>,
    pub compact_at: Option<u64>,
    pub window_known: Option<bool>,
    #[serde(default)]
    pub compactions: u64,
    #[serde(default)]
    pub compacting: bool,
    pub breakdown: Option<TideContextBreakdown>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideContextInspectResponse {
    pub id: Option<String>,
    #[serde(default)]
    pub tokens: u64,
    pub window: Option<u64>,
    pub limit: Option<u64>,
    pub available: Option<u64>,
    pub pressure: Option<f64>,
    pub compact_at: Option<u64>,
    pub window_known: Option<bool>,
    #[serde(default)]
    pub compactions: u64,
    pub breakdown: Option<TideContextBreakdown>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideTodoItem {
    pub id: String,
    pub title: String,
    pub status: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideQueueItem {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub message: String,
    #[serde(default)]
    pub position: usize,
    pub status: Option<String>,
    pub client_message_id: Option<String>,
    #[serde(default)]
    pub inject: bool,
    pub attachment_count: Option<usize>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TidePlanStepWire {
    pub title: String,
    pub detail: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideApprovalGuard {
    pub rule: Option<String>,
    pub message: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideFormFieldWire {
    #[serde(default)]
    pub name: String,
    pub label: Option<String>,
    #[serde(rename = "type", default)]
    pub field_type: String,
    pub description: Option<String>,
    pub placeholder: Option<String>,
    pub default: Option<Value>,
    #[serde(default)]
    pub required: bool,
    #[serde(default)]
    pub options: Vec<String>,
    pub allow_custom: Option<bool>,
    pub min: Option<f64>,
    pub max: Option<f64>,
    pub step: Option<f64>,
    pub min_length: Option<usize>,
    pub max_length: Option<usize>,
    pub pattern: Option<String>,
}

impl TideFormFieldWire {
    pub fn display_label(&self) -> &str {
        self.label
            .as_deref()
            .filter(|s| !s.is_empty())
            .unwrap_or(self.name.as_str())
    }

    pub fn normalized_kind(&self) -> &str {
        let t = self.field_type.trim();
        if t.is_empty() {
            if !self.options.is_empty() {
                "select"
            } else {
                "text"
            }
        } else {
            t
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TidePendingApprovalWire {
    pub id: String,
    pub kind: Option<String>,
    pub response_type: Option<String>,
    #[serde(default)]
    pub action: String,
    pub tool: Option<String>,
    pub server: Option<String>,
    pub call_id: Option<String>,
    #[serde(default)]
    pub params: HashMap<String, Value>,
    pub risk: Option<String>,
    pub guard: Option<TideApprovalGuard>,
    pub card: Option<String>,
    pub reason: Option<String>,
    pub question: Option<String>,
    pub content: Option<String>,
    pub placeholder: Option<String>,
    pub default: Option<Value>,
    #[serde(default)]
    pub multiline: bool,
    #[serde(default)]
    pub accept_files: bool,
    pub secret_key: Option<String>,
    pub connector: Option<String>,
    pub help_url: Option<String>,
    #[serde(default)]
    pub steps: Vec<TidePlanStepWire>,
    #[serde(default)]
    pub form: Vec<TideFormFieldWire>,
    pub approve_label: Option<String>,
    pub deny_label: Option<String>,
    pub recommended: Option<String>,
    #[serde(default)]
    pub allow_multiple: bool,
    pub min_select: Option<usize>,
    pub max_select: Option<usize>,
    #[serde(default)]
    pub choices: Vec<String>,
    pub allow_custom: Option<bool>,
    pub from: Option<String>,
    pub to: Option<String>,
    pub from_label: Option<String>,
    pub to_label: Option<String>,
    pub timeout_ms: Option<u64>,
    #[serde(default)]
    pub turn_ended: bool,
    pub created_at: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideChildApprovalWire {
    #[serde(default)]
    pub agent: String,
    #[serde(default)]
    pub run: String,
    #[serde(default)]
    pub conversation: String,
    pub approval: TidePendingApprovalWire,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideLastError {
    #[serde(default)]
    pub code: String,
    #[serde(default)]
    pub message: String,
    #[serde(default)]
    pub retryable: bool,
    pub at: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideQuotaBlock {
    pub counter: Option<String>,
    pub period: Option<String>,
    pub plan: Option<String>,
    pub scope: Option<String>,
    pub used: Option<u64>,
    pub limit: Option<u64>,
    pub resets_at: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideConversationSummary {
    pub id: String,
    #[serde(default)]
    pub agent: String,
    #[serde(default)]
    pub status: String,
    pub turn_status: Option<String>,
    #[serde(default)]
    pub pending_approvals: Value,
    #[serde(default)]
    pub child_approvals: Vec<TideChildApprovalWire>,
    #[serde(default)]
    pub title: String,
    pub model: Option<String>,
    pub mode: Option<String>,
    pub reasoning_effort: Option<String>,
    pub workdir: Option<String>,
    pub git: Option<TideGitInfo>,
    pub last_seq: Option<u64>,
    pub context_window: Option<TideContextWindow>,
    pub usage: Option<TideRunUsage>,
    pub goal: Option<String>,
    #[serde(default)]
    pub todos: Vec<TideTodoItem>,
    #[serde(default)]
    pub queue: Vec<TideQueueItem>,
    #[serde(default)]
    pub previews: Vec<TidePreviewRecord>,
    #[serde(default)]
    pub widgets: Vec<TideWidgetRecord>,
    pub created_at: Option<String>,
    pub updated_at: Option<String>,
    pub last_error: Option<TideLastError>,
    pub quota_block: Option<TideQuotaBlock>,
}

impl TideConversationSummary {
    pub fn parsed_pending_approvals(&self) -> Vec<TidePendingApprovalWire> {
        if self.pending_approvals.is_array() {
            serde_json::from_value(self.pending_approvals.clone()).unwrap_or_default()
        } else {
            Vec::new()
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideConversationListItem {
    pub id: String,
    #[serde(default)]
    pub agent: String,
    #[serde(default)]
    pub title: String,
    pub status: Option<String>,
    pub updated_at: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideConversationsPage {
    #[serde(default)]
    pub data: Vec<TideConversationListItem>,
    pub next_cursor: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideRichMessage {
    pub id: String,
    pub seq: Option<u64>,
    pub role: String,
    #[serde(default)]
    pub content: String,
    pub created_at: Option<String>,
    pub client_message_id: Option<String>,
    #[serde(default)]
    pub attachments: Vec<TideAttachment>,
    #[serde(default)]
    pub parts: Vec<Value>,
}

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
pub struct TideRichMessagesResponse {
    #[serde(default)]
    pub data: Vec<TideRichMessage>,
    pub status: Option<String>,
    pub last_seq: Option<u64>,
    pub next_cursor: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct TideClientInfo {
    pub surface: String,
    #[serde(skip_serializing_if = "Vec::is_empty", default)]
    pub tools: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Default)]
pub struct TideFocus {
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub skills: Vec<String>,
}

#[derive(Debug, Clone)]
pub struct TideSseEnvelope {
    pub sse_id: Option<String>,
    pub event_type: String,
    pub data: Value,
}

/// Incremental UTF-8 Server-Sent Events (SSE) frame decoder.
/// Handles multi-chunk UTF-8 byte splits, `\r\n` and `\n`, `: ping` comments, `id:`, `event:`, and multi-line `data:`.
#[derive(Default)]
pub struct SseDecoder {
    raw_bytes: Vec<u8>,
    line_buf: String,
    current_id: Option<String>,
    current_event: String,
    data_lines: Vec<String>,
}

impl SseDecoder {
    pub fn new() -> Self {
        Self {
            raw_bytes: Vec::new(),
            line_buf: String::new(),
            current_id: None,
            current_event: "message".to_string(),
            data_lines: Vec::new(),
        }
    }

    pub fn push_bytes(&mut self, chunk: &[u8]) -> Vec<TideSseEnvelope> {
        self.raw_bytes.extend_from_slice(chunk);

        match std::str::from_utf8(&self.raw_bytes) {
            Ok(valid) => {
                self.line_buf.push_str(valid);
                self.raw_bytes.clear();
            }
            Err(err) => {
                let valid_up_to = err.valid_up_to();
                if valid_up_to > 0 {
                    if let Ok(valid) = std::str::from_utf8(&self.raw_bytes[..valid_up_to]) {
                        self.line_buf.push_str(valid);
                    }
                    self.raw_bytes.drain(..valid_up_to);
                }
                if let Some(error_len) = err.error_len() {
                    self.line_buf.push('\u{FFFD}');
                    self.raw_bytes.drain(..error_len);
                }
            }
        }

        let mut out = Vec::new();
        while let Some(nl_idx) = self.line_buf.find('\n') {
            let mut line = self.line_buf[..nl_idx].to_string();
            self.line_buf.drain(..=nl_idx);
            if line.ends_with('\r') {
                line.pop();
            }
            if let Some(env) = self.process_line(&line) {
                out.push(env);
            }
        }
        out
    }

    pub fn finish(&mut self) -> Vec<TideSseEnvelope> {
        let mut out = Vec::new();
        if !self.line_buf.is_empty() {
            let mut trailing = std::mem::take(&mut self.line_buf);
            if trailing.ends_with('\r') {
                trailing.pop();
            }
            if let Some(env) = self.process_line(&trailing) {
                out.push(env);
            }
        }
        if let Some(env) = self.flush_frame() {
            out.push(env);
        }
        out
    }

    fn process_line(&mut self, line: &str) -> Option<TideSseEnvelope> {
        if line.is_empty() {
            return self.flush_frame();
        }
        if line.starts_with(':') {
            return None;
        }
        let (field, raw_val) = match line.find(':') {
            Some(idx) => (&line[..idx], &line[idx + 1..]),
            None => (line, ""),
        };
        let value = raw_val.strip_prefix(' ').unwrap_or(raw_val);
        match field {
            "id" => self.current_id = Some(value.to_string()),
            "event" => self.current_event = value.to_string(),
            "data" => self.data_lines.push(value.to_string()),
            _ => {}
        }
        None
    }

    fn flush_frame(&mut self) -> Option<TideSseEnvelope> {
        if self.data_lines.is_empty() {
            self.current_id = None;
            self.current_event = "message".to_string();
            return None;
        }
        let payload = self.data_lines.join("\n");
        let sse_id = self.current_id.take();
        let event_type = std::mem::replace(&mut self.current_event, "message".to_string());
        self.data_lines.clear();

        let parsed: Value = serde_json::from_str(&payload).ok()?;
        Some(TideSseEnvelope {
            sse_id,
            event_type,
            data: parsed,
        })
    }
}

/// Extracts leading `/skill` command tags at the start of a user prompt
/// without matching mid-sentence URL routes or filesystem paths (such as `POST /mcp` or `/tmp`).
pub fn extract_skills_from_message(text: &str) -> Vec<String> {
    let mut skills = Vec::new();
    for token in text.split_whitespace() {
        let Some(rest) = token.strip_prefix('/') else {
            break;
        };
        if rest.is_empty()
            || !rest
                .chars()
                .all(|c| c.is_ascii_alphanumeric() || c == '-' || c == '_')
        {
            break;
        }
        if !skills.iter().any(|s| s == rest) {
            skills.push(rest.to_string());
        }
    }
    skills
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn decodes_split_utf8_and_multiline_sse_frames() {
        let mut dec = SseDecoder::new();
        let frame =
            ": ping\r\nid: 42\r\nevent: text.delta\r\ndata: {\"seq\":42,\"text\":\"Cafe - ok\"}\r\n\r\n";
        let bytes = frame.as_bytes();
        let first = dec.push_bytes(&bytes[..20]);
        assert!(first.is_empty());

        let second = dec.push_bytes(&bytes[20..]);
        assert_eq!(second.len(), 1);
        assert_eq!(second[0].sse_id.as_deref(), Some("42"));
        assert_eq!(second[0].event_type, "text.delta");
        assert_eq!(second[0].data["text"], "Cafe - ok");
    }

    #[test]
    fn extracts_inline_skill_tags() {
        assert_eq!(
            extract_skills_from_message(
                "/connect-saas add POST /mcp and /api/orders to shop_server.py"
            ),
            vec!["connect-saas".to_string()]
        );
        assert_eq!(
            extract_skills_from_message("  /review /test check src/main.rs and /tmp"),
            vec!["review".to_string(), "test".to_string()]
        );
        assert!(
            extract_skills_from_message("Fix 500 error on POST /mcp and GET /health").is_empty()
        );
        assert!(extract_skills_from_message("/etc/hosts explain this file").is_empty());
    }
}
