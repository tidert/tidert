#[path = "tui_render.rs"]
mod tui_render;

use std::collections::{BTreeMap, BTreeSet};
use std::io;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::{Duration, Instant};

use crossterm::event::{
    Event, EventStream, KeyCode, KeyEvent, KeyModifiers, MouseButton, MouseEventKind,
};
use futures_util::StreamExt;
use ratatui::backend::CrosstermBackend;
use ratatui::style::Color;
use ratatui::Terminal;
use serde_json::{json, Value};
use tokio::sync::mpsc;
use tokio::task::JoinHandle;

use crate::client::{
    ApprovalDecisionPayload, CreateConversationParams, PostMessageParams, TideHttpClient,
};
use crate::config::{
    abbreviate_workdir, active_gateway_url, active_gateway_url_for_runtime,
    active_provider_name_for_runtime, clear_stored_auth, clear_stored_provider,
    detect_local_git_branch, discover_digitorn_gateway_key, discover_vercel_gateway_key,
    is_tide_dev_runtime_url, load_persisted_unread, load_stored_auth, local_developer_identity,
    normalize_base_url, save_persisted_unread, save_stored_auth, save_stored_provider,
    try_mint_local_dev_token, ResolvedConfig, StoredProviderConfig, DEFAULT_DIGITORN_GATEWAY_URL,
    DEFAULT_DIGITORN_MODEL_ID, DEFAULT_MODEL_ID, DEFAULT_NZELA_ISSUER_URL,
    DEFAULT_VERCEL_AI_GATEWAY_URL, DEFAULT_VERCEL_MODEL_ID,
};
use crate::daemon::{
    compute_app_tree_mtime, launch_set_cookie_seeded_oauth, open_url_in_browser,
    parse_app_id_from_yaml, read_local_gh_cli_login, read_local_gh_cli_token,
    refresh_managed_project_key, resolve_app_yaml_target, restart_managed_local_daemon,
    run_nzela_pkce_browser_login,
};
use crate::input::{ComposerEditor, EscapeBurstFilter};
use crate::mcp_catalog::{
    build_preset_install_payload, filtered_mcp_presets, parse_mcp_json_servers,
    sanitize_mcp_server_id, McpCatalogCategory, McpCatalogPreset, McpSecretMode,
    STARTER_SKILL_TEMPLATES,
};
use crate::os_tools::{
    append_project_memory_rule, append_prompt_history, capture_clipboard_image_png,
    collect_local_toolchain_checks, compute_git_diff_shortstat, copy_text_to_clipboard,
    expand_smart_mentions, extract_copy_candidates, load_permission_rules, load_prompt_history,
    matches_any_permission_rule, read_project_memory_rules, resolve_project_memory_path,
    save_permission_rules_for_scope, CopyCandidate, DoctorCheckRow, LiveVoiceRecorder,
    PermissionRule, SMART_MENTIONS,
};
use crate::protocol::{
    TideAgentDocEntry, TideAgentInfo, TideAttachment, TideBackgroundTaskRecord, TideConnector,
    TideContextInspectResponse, TideConversationListItem, TideConversationMemory,
    TideConversationSummary, TideFileHistoryEntry, TideKnowledgeBase, TideKnowledgeDocument,
    TideKnowledgeHit, TideManagedMcpServer, TideMcpProbeResult, TideMeProfile, TideMessagePin,
    TidePreviewRecord, TidePromptSnippet, TideReplayResponse, TideRichMessage, TideRunView,
    TideSseEnvelope, TideUserSkill, TideUserUsageResponse, TideWorkspaceDiffFile,
    TideWorkspaceDirectoryEntry, TideWorkspaceFileEntry,
};
use crate::state::{
    build_typed_form_answer, AccountInlineForm, ActiveDrawer, AgentStepItem, AppState,
    AutoClientToolCall, FilesDrawerPurpose, InteractionKind, McpCustomFormState, McpSecretModal,
    McpSecretTarget, PlanRevisionStatus, RuntimeStatus, SkillFormDraft, SnippetFormDraft,
    StepStatus, TurnLifecycle,
};
use crate::terminal_guard::{
    drain_pending_stdin, install_panic_hook, restore_tty_sync, TerminalGuard,
};
use crate::tui::tui_render::{
    compute_byte_from_grid_pos, hit_test_click, render_inline_ui, ClickAction,
};

pub(crate) const TIDE_ORB_FRAMES: &[&str] = &["◐", "◓", "◑", "◒"];
pub(crate) const TIDE_CANVAS_BG: Color = Color::Rgb(7, 9, 13);
pub(crate) const TIDE_CYAN: Color = Color::Rgb(14, 165, 233);
pub(crate) const TIDE_BLUE: Color = Color::Rgb(59, 130, 246);
pub(crate) const TIDE_AMBER: Color = Color::Rgb(245, 158, 11);
pub(crate) const TIDE_GREEN: Color = Color::Rgb(16, 185, 129);
pub(crate) const TIDE_PURPLE: Color = Color::Rgb(168, 85, 247);
pub(crate) const TIDE_ROSE: Color = Color::Rgb(244, 63, 94);
pub(crate) const TIDE_MUTED: Color = Color::Rgb(118, 131, 152);
pub(crate) const TIDE_SURFACE: Color = Color::Rgb(14, 18, 26);

pub(crate) const SLASH_CATEGORIES: &[&str] = &[
    "All",
    "Session",
    "Code & Git",
    "Model",
    "MCP",
    "Memory",
    "Account",
];

#[derive(Debug, Clone)]
pub(crate) struct SlashCommandSpec {
    pub command: String,
    pub category: &'static str,
    pub description: String,
    pub badge: Option<String>,
    pub shortcut: &'static str,
    pub takes_arg: bool,
    pub requires_arg: bool,
}

enum BgEvent {
    Bootstrapped {
        refreshed_token: Option<(String, String, String)>,
        me: Option<TideMeProfile>,
        usage: Option<TideUserUsageResponse>,
        agent_info: Option<TideAgentInfo>,
        all_agents: Vec<TideAgentInfo>,
        connectors: Vec<TideConnector>,
        mcp_servers: Vec<TideManagedMcpServer>,
        skills: Vec<TideUserSkill>,
        snippets: Vec<TidePromptSnippet>,
        docs: Vec<TideAgentDocEntry>,
        conversations: Vec<TideConversationListItem>,
        next_cursor: Option<String>,
        files: Vec<TideWorkspaceFileEntry>,
        git_branch: Option<String>,
        git_is_repo: bool,
    },
    AppHotReloaded {
        info: TideAgentInfo,
        connectors: Vec<TideConnector>,
        skills: Vec<TideUserSkill>,
        docs: Vec<TideAgentDocEntry>,
    },
    ConversationsLoaded {
        items: Vec<TideConversationListItem>,
        next_cursor: Option<String>,
        append: bool,
    },
    ContextLoaded {
        conversation_id: String,
        inspect: TideContextInspectResponse,
    },
    WorkspaceFilesLoaded {
        files: Vec<TideWorkspaceFileEntry>,
        git_branch: Option<String>,
        git_is_repo: Option<bool>,
    },
    WorkdirInspected {
        workdir: String,
        parent: Option<String>,
        git_branch: Option<String>,
        git_is_repo: bool,
        directories: Vec<TideWorkspaceDirectoryEntry>,
        open_drawer: bool,
    },
    GitInitialized {
        branch: Option<String>,
    },
    FileContentLoaded {
        path: String,
        content: String,
    },
    AttachmentUploaded(TideAttachment),
    AudioTranscribed(String),
    TasksAndRunsLoaded {
        tasks: Vec<TideBackgroundTaskRecord>,
        runs: Vec<TideRunView>,
    },
    SubagentTranscriptLoaded {
        run_label: String,
        child_conversation: String,
        messages: Vec<TideRichMessage>,
    },
    ConnectorsAndMcpLoaded {
        connectors: Vec<TideConnector>,
        mcp_servers: Vec<TideManagedMcpServer>,
    },
    ConnectorFlowCompleted {
        connector_id: String,
        resume_approval: Option<(Option<String>, String)>,
    },
    KnowledgeLoaded {
        kbs: Vec<TideKnowledgeBase>,
        docs: Vec<TideKnowledgeDocument>,
    },
    KnowledgeSearchResults(Vec<TideKnowledgeHit>),
    DocsLoaded(Vec<TideAgentDocEntry>),
    DocPageLoaded {
        slug: String,
        content: String,
    },
    ReplayLoaded(TideReplayResponse),
    UsageLoaded {
        me: Option<TideMeProfile>,
        usage: Option<TideUserUsageResponse>,
    },
    MemoryAndPinsLoaded {
        memory: Option<TideConversationMemory>,
        pins: Vec<TideMessagePin>,
    },
    SkillsLoaded(Vec<TideUserSkill>),
    SnippetsLoaded(Vec<TidePromptSnippet>),
    DiffLoaded {
        files: Vec<TideWorkspaceDiffFile>,
        raw_diff: Option<String>,
        history: Vec<TideFileHistoryEntry>,
    },
    SessionHydrated {
        summary: TideConversationSummary,
        messages: Vec<TideRichMessage>,
        inspect: Option<TideContextInspectResponse>,
    },
    RewindForked {
        summary: TideConversationSummary,
        messages: Vec<TideRichMessage>,
        restored_prompt: String,
    },
    Compacted {
        conversation_id: String,
    },
    Forked {
        summary: TideConversationSummary,
        messages: Vec<TideRichMessage>,
    },
    Exported {
        path: String,
    },
    BrowserLoginFinished {
        token: Option<String>,
        user_label: String,
    },
    LocalShellFinished {
        command: String,
        output: String,
        exit_code: i32,
    },
    GatewayModelsLoaded(Vec<String>),
    McpProbesLoaded(BTreeMap<String, TideMcpProbeResult>),
    McpSingleProbeLoaded {
        server_id: String,
        result: TideMcpProbeResult,
    },
    McpDraftProbed {
        ok: bool,
        summary: String,
    },
    GhCliStatusLoaded(Option<String>),
    AppSecretsLoaded(BTreeMap<String, String>),
    GitDiffStatLoaded((usize, usize, usize)),
    DoctorPingLoaded(Option<u64>),
    StreamFinished {
        error: Option<String>,
    },
    Notice(String),
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub(crate) enum PromptInterceptMode {
    Normal,
    PlanRevisionFeedback {
        target_conv: Option<String>,
        approval_id: String,
    },
    ToolDenyFeedback {
        target_conv: Option<String>,
        approval_id: String,
    },
    CustomQuestionAnswer {
        target_conv: Option<String>,
        approval_id: String,
    },
    ConnectorTokenInput {
        connector_id: String,
        resume_approval: Option<(Option<String>, String)>,
    },
    SteerSubagentMessage {
        child_conversation: String,
        run_label: String,
    },
    RenameSession {
        conversation_id: String,
    },
}

pub async fn run_interactive_tui(
    cfg: ResolvedConfig,
    initial_prompt: Option<String>,
    initial_attachments: Vec<PathBuf>,
    resume_session: Option<String>,
    continue_latest: bool,
) -> Result<(), String> {
    install_panic_hook();

    let mut client = TideHttpClient::new_with_secret(
        cfg.base_url.clone(),
        cfg.token.clone(),
        cfg.project_secret_key.clone(),
    )?;
    let local_git = detect_local_git_branch(Path::new(&cfg.workdir));
    let unread = load_persisted_unread(&cfg.agent);

    let initial_model = cfg
        .model
        .clone()
        .map(|m| {
            if m == "glm-5.3-flash" {
                "z-ai/glm-5.3-flash".to_string()
            } else {
                m
            }
        })
        .unwrap_or_default();
    let initial_mode = cfg.mode.clone().unwrap_or_else(|| "build".to_string());

    let mut state = AppState::new(
        cfg.base_url.clone(),
        cfg.agent.clone(),
        cfg.workdir.clone(),
        local_git,
        initial_model,
        initial_mode,
        unread,
    );
    state.user_label = cfg.user_label.clone();
    state.dev_watch_active = cfg.watched_app_source.is_some();

    let mut guard = Some(
        TerminalGuard::enter().map_err(|e| format!("Failed entering raw terminal mode: {e}"))?,
    );

    let mut terminal = Terminal::new(CrosstermBackend::new(io::stdout()))
        .map_err(|e| format!("Failed initializing Ratatui fullscreen stage: {e}"))?;
    let _ = terminal.clear();

    drain_pending_stdin(Duration::from_millis(20));

    let mut banner_printed = true;

    let mut editor = ComposerEditor::new();
    editor.load_history(load_prompt_history());
    state.permission_rules = load_permission_rules(&state.workdir);
    let mut escape_filter = EscapeBurstFilter::new();
    let mut intercept_mode = PromptInterceptMode::Normal;
    let mut last_ctrl_c: Option<Instant> = None;
    let mut last_empty_esc: Option<Instant> = None;
    let mut active_voice_recorder: Option<LiveVoiceRecorder> = None;

    let (turn_tx, mut turn_rx) = mpsc::unbounded_channel::<TideSseEnvelope>();
    let (global_tx, mut global_rx) = mpsc::unbounded_channel::<TideSseEnvelope>();
    let (bg_tx, mut bg_rx) = mpsc::unbounded_channel::<BgEvent>();

    let mut active_stream_task: Option<JoinHandle<()>> = None;
    let mut global_watch_task: JoinHandle<()> =
        spawn_global_events_watcher(client.clone(), state.agent.clone(), global_tx.clone());
    let dev_watch_task: Option<JoinHandle<()>> = cfg.watched_app_source.clone().map(|src| {
        spawn_dev_hot_reload_watcher(client.clone(), state.agent.clone(), src, bg_tx.clone())
    });

    spawn_bootstrap(
        client.clone(),
        state.base_url.clone(),
        state.agent.clone(),
        state.workdir.clone(),
        bg_tx.clone(),
    );
    spawn_refresh_git_diff_stat(state.workdir.clone(), bg_tx.clone());

    for path in initial_attachments {
        spawn_upload_attachment(client.clone(), state.workdir.clone(), path, bg_tx.clone());
    }

    if let Some(target_id) = resume_session {
        spawn_hydrate_session(client.clone(), target_id, bg_tx.clone());
    } else if continue_latest {
        let c = client.clone();
        let agent = state.agent.clone();
        let wd = state.workdir.clone();
        let tx = bg_tx.clone();
        tokio::spawn(async move {
            if let Some(found_id) = c.resolve_continue_session(&agent, &wd).await {
                spawn_hydrate_session(c, found_id, tx);
            }
        });
    }

    let mut pending_initial_prompt = initial_prompt.filter(|s| !s.trim().is_empty());

    let mut event_stream = EventStream::new();
    let mut frame_ticker = tokio::time::interval(Duration::from_millis(33));
    frame_ticker.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Skip);

    let mut dirty = true;
    let mut tick_counter: usize = 0;
    let mut should_quit = false;

    while !should_quit {
        if let Some(first_prompt) = pending_initial_prompt.take() {
            dispatch_user_prompt(
                &mut state,
                &client,
                first_prompt,
                &mut active_stream_task,
                &turn_tx,
                &bg_tx,
            );
            dirty = true;
        }

        // Execute any client tools requested by the agent (`open_file`, `open_diff`, `open_preview`, custom `ui.client_tools`)
        if !state.pending_auto_client_tools.is_empty() {
            let calls: Vec<AutoClientToolCall> =
                std::mem::take(&mut state.pending_auto_client_tools);
            for call in calls {
                handle_auto_client_tool(&mut state, &client, call);
                dirty = true;
            }
        }

        if let Some(pending) = state.pending_interaction.clone() {
            if let InteractionKind::ToolApproval {
                ref tool_name,
                ref guard_rule,
                ref shell_command,
                ref file_path,
                ..
            } = pending.kind
            {
                let matched_rule = if state.auto_approve_session {
                    Some("session".to_string())
                } else {
                    matches_any_permission_rule(
                        &state.permission_rules,
                        tool_name,
                        shell_command.as_deref(),
                        file_path.as_deref(),
                        guard_rule.is_some(),
                    )
                };
                if let Some(rule_lbl) = matched_rule {
                    submit_approval_decision(
                        &mut state,
                        &client,
                        pending.target_conversation_id,
                        &pending.id,
                        ApprovalDecisionPayload::Approve {
                            reason: None,
                            answer: None,
                            mode: None,
                        },
                        &mut active_stream_task,
                        &turn_tx,
                        &bg_tx,
                    );
                    if !state.auto_approve_session {
                        state.set_notice(format!("Auto-approved via rule `{rule_lbl}`"));
                    }
                    dirty = true;
                }
            }
        }

        if dirty {
            terminal
                .draw(|frame| render_inline_ui(frame, &state, &editor, &intercept_mode))
                .map_err(|e| format!("Terminal draw error: {e}"))?;
            dirty = false;
        }

        tokio::select! {
                biased;

                maybe_ev = event_stream.next() => {
                    let Some(Ok(ev)) = maybe_ev else { continue; };
                    match ev {
                        Event::Key(key) => {
                            if !escape_filter.allow_key(key) {
                                continue;
                            }
                            let outcome = handle_key_event(
                                key,
                                &mut state,
                                &mut editor,
                                &mut intercept_mode,
                                &mut last_ctrl_c,
                                &mut last_empty_esc,
                                &mut active_voice_recorder,
                                &mut client,
                                &mut active_stream_task,
                                &turn_tx,
                                &bg_tx,
                                &mut terminal,
                                &mut guard,
                            );
                            if outcome == KeyOutcome::Quit {
                                should_quit = true;
                            } else if outcome == KeyOutcome::SuspendEditorFinished {
                                drain_pending_stdin(Duration::from_millis(20));
                                event_stream = EventStream::new();
                            }
                            dirty = true;
                        }
                        Event::Paste(pasted) => {
                            // Route bracketed pastes into masked Secret or focused Form text input when active!
                            if let Some(ref mut pending) = state.pending_interaction {
                                match &mut pending.kind {
                                    InteractionKind::Secret { masked_input, .. } => {
                                        masked_input.push_str(pasted.trim());
                                        dirty = true;
                                        continue;
                                    }
                                    InteractionKind::Form { fields, focused_idx, .. } => {
                                        if let Some(f) = fields.get_mut(*focused_idx) {
                                            f.text_value.push_str(pasted.trim());
                                        }
                                        dirty = true;
                                        continue;
                                    }
                                    _ => {}
                                }
                            }
                            if try_paste_into_active_drawer(&mut state, &pasted) {
                                dirty = true;
                                continue;
                            }
                            editor.insert_paste(&pasted);
                            state.popup_selection = 0;
                            dirty = true;
                        }
                        Event::Mouse(mouse) => {
                            match mouse.kind {
                                MouseEventKind::Down(MouseButton::Left) => {
                                    if let Some(action) = hit_test_click(mouse.column, mouse.row) {
                                        let outcome = handle_mouse_click(
                                            action,
                                            mouse.column,
                                            mouse.row,
                                            &mut state,
                                            &mut editor,
                                            &mut intercept_mode,
                                            &mut last_ctrl_c,
                                            &mut last_empty_esc,
                                            &mut active_voice_recorder,
                                            &mut client,
                                            &mut active_stream_task,
                                            &turn_tx,
                                            &bg_tx,
                                            &mut terminal,
                                            &mut guard,
                                        );
                                        if outcome == KeyOutcome::Quit {
                                            should_quit = true;
                                        } else if outcome == KeyOutcome::SuspendEditorFinished {
                                            drain_pending_stdin(Duration::from_millis(20));
                                            event_stream = EventStream::new();
                                        }
                                        dirty = true;
                                    }
                                }
                                MouseEventKind::ScrollUp => {
                                    scroll_stage_or_drawer(&mut state, 3, true);
                                    dirty = true;
                                }
                                MouseEventKind::ScrollDown => {
                                    scroll_stage_or_drawer(&mut state, 3, false);
                                    dirty = true;
                                }
                                _ => {}
                            }
                        }
                        Event::Resize(_, _) => {
                            let _ = terminal.autoresize();
                            dirty = true;
                        }
                        _ => {}
                    }
                }

                Some(first_env) = turn_rx.recv() => {
                    state.reduce_sse_envelope(first_env);
                    while let Ok(env) = turn_rx.try_recv() {
                        state.reduce_sse_envelope(env);
                    }
                    if state.pending_auth_abort {
                        state.pending_auth_abort = false;
                        if let Some(rec) = active_voice_recorder.take() {
            rec.cancel();
        }
        if let Some(task) = active_stream_task.take() {
                            task.abort();
                        }
                        if let Some(cid) = state.conversation_id.clone() {
                            let c = client.clone();
                            tokio::spawn(async move {
                                let _ = c.cancel_conversation(&cid).await;
                            });
                        }
                    }
                    dirty = true;
                }

                Some(glob_env) = global_rx.recv() => {
                    let mut persist = state.reduce_global_envelope(glob_env);
                    while let Ok(env) = global_rx.try_recv() {
                        if state.reduce_global_envelope(env) {
                            persist = true;
                        }
                    }
                    if persist {
                        save_persisted_unread(&state.agent, &state.unread_conversations);
                    }
                    dirty = true;
                }

                Some(bg) = bg_rx.recv() => {
                    handle_bg_event(
                        bg,
                        &mut banner_printed,
                        &mut state,
                        &mut editor,
                        &mut client,
                        &mut active_stream_task,
                        &turn_tx,
                        &bg_tx,
                        &mut terminal,
                        &mut global_watch_task,
                        &global_tx,
                    );
                    dirty = true;
                }

                _ = frame_ticker.tick() => {
                    tick_counter = tick_counter.wrapping_add(1);
                    let (bg_cnt, sub_cnt) = state.active_background_counts();
                    let has_running_bg = bg_cnt > 0
                        || sub_cnt > 0
                        || state.compacting_context
                        || state.conversations.iter().any(|c| {
                            matches!(c.status.as_deref(), Some("running" | "waiting_approval"))
                        });
                    if let Some(ref rec) = active_voice_recorder {
                        state.voice_status_banner = Some((
                            rec.backend_name.to_string(),
                            rec.waveform_bar(tick_counter),
                            rec.elapsed_secs(),
                        ));
                        dirty = true;
                    }
                    if state.status == RuntimeStatus::Running || has_running_bg {
                        state.shimmer_tick = state.shimmer_tick.wrapping_add(1);
                        if tick_counter % 3 == 0 {
                            state.orb_tick = state.orb_tick.wrapping_add(1);
                        }
                        dirty = true;
                    }
                }

                _ = tokio::signal::ctrl_c() => {
                    if let Some(rec) = active_voice_recorder.take() {
                        rec.cancel();
                        state.voice_status_banner = None;
                        dirty = true;
                    } else if state.status == RuntimeStatus::Running {
                        cancel_active_turn(&mut state, &client, &mut active_stream_task, &bg_tx);
                        dirty = true;
                    } else {
                        should_quit = true;
                    }
                }
            }
    }

    if let Some(rec) = active_voice_recorder.take() {
        rec.cancel();
    }
    if let Some(task) = active_stream_task.take() {
        task.abort();
    }
    global_watch_task.abort();
    if let Some(dw) = dev_watch_task {
        dw.abort();
    }

    let _ = terminal.clear();
    drop(guard);
    restore_tty_sync();
    Ok(())
}

fn handle_auto_client_tool(
    state: &mut AppState,
    client: &TideHttpClient,
    call: AutoClientToolCall,
) {
    let short = crate::state::strip_module_prefix(&call.tool_name);
    match short {
        "open_file" => {
            if let Some(path) = call.params.get("path").and_then(Value::as_str) {
                let line_sfx = call
                    .params
                    .get("line")
                    .and_then(Value::as_u64)
                    .map(|l| format!(":{l}"))
                    .unwrap_or_default();
                state.set_notice(format!("Focused {path}{line_sfx} (Ctrl+P to view)"));
            }
        }
        "open_diff" => {
            state.set_notice("Workspace diff updated (/diff to review)");
        }
        "open_preview" => {
            if let Some(url) = call.params.get("url").and_then(Value::as_str) {
                let pid = call
                    .params
                    .get("id")
                    .and_then(Value::as_str)
                    .unwrap_or("main")
                    .to_string();
                state.previews.insert(
                    pid.clone(),
                    TidePreviewRecord {
                        id: pid,
                        url: Some(url.to_string()),
                        status: Some("ready".into()),
                        payload: Some(call.params.clone()),
                    },
                );
                state.set_notice(format!("Preview ready: {url} (/previews)"));
            }
        }
        _ => {}
    }

    let target_conv = call
        .target_conversation_id
        .or_else(|| state.conversation_id.clone());
    if let Some(cid) = target_conv {
        let c = client.clone();
        tokio::spawn(async move {
            let _ = c
                .decide_approval_non_streaming(
                    &cid,
                    &call.approval_id,
                    ApprovalDecisionPayload::ClientToolOutput {
                        output: json!({
                            "ok": true,
                            "surface": "terminal",
                            "tool": call.tool_name,
                            "params": call.params,
                        }),
                        error: None,
                    },
                )
                .await;
        });
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum KeyOutcome {
    Continue,
    Quit,
    SuspendEditorFinished,
}

#[allow(clippy::too_many_arguments)]
fn handle_mouse_click(
    action: ClickAction,
    mouse_col: u16,
    mouse_row: u16,
    state: &mut AppState,
    editor: &mut ComposerEditor,
    intercept_mode: &mut PromptInterceptMode,
    last_ctrl_c: &mut Option<Instant>,
    last_empty_esc: &mut Option<Instant>,
    active_voice_recorder: &mut Option<LiveVoiceRecorder>,
    client: &mut TideHttpClient,
    active_stream_task: &mut Option<JoinHandle<()>>,
    turn_tx: &mpsc::UnboundedSender<TideSseEnvelope>,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
    terminal: &mut Terminal<CrosstermBackend<io::Stdout>>,
    guard: &mut Option<TerminalGuard>,
) -> KeyOutcome {
    match action {
        ClickAction::ToggleTurnRollup(turn_idx) => {
            if let Some(turn) = state.turns.get_mut(turn_idx) {
                let cur = turn.is_expanded(state.expand_steps);
                turn.expanded_override = Some(!cur);
            }
        }
        ClickAction::ToggleToolStepDetail { turn_idx, step_idx } => {
            let mut fallback_file: Option<String> = None;
            if let Some(AgentStepItem::Tool(t)) = state
                .turns
                .get_mut(turn_idx)
                .and_then(|tr| tr.steps.get_mut(step_idx))
            {
                let has_inline_payload = t.error.is_some()
                    || t.diff.as_ref().is_some_and(|d| !d.trim().is_empty())
                    || t.output_preview
                        .as_ref()
                        .is_some_and(|o| !o.trim().is_empty())
                    || t.args_preview
                        .as_ref()
                        .is_some_and(|a| !a.trim().is_empty())
                    || !t.progress_lines.is_empty();
                if has_inline_payload {
                    t.expanded = !t.expanded;
                } else if let Some(ref fp) = t.file_path {
                    fallback_file = Some(fp.clone());
                }
            }
            if let Some(fp) = fallback_file {
                let p = Path::new(&fp);
                let full = if p.is_absolute() {
                    p.to_path_buf()
                } else {
                    Path::new(&state.workdir).join(p)
                };
                if let Ok(content) = std::fs::read_to_string(&full) {
                    open_files_drawer(state, FilesDrawerPurpose::Browse);
                    if let Some(ActiveDrawer::Files { viewing_file, .. }) = &mut state.active_drawer
                    {
                        *viewing_file = Some((fp, content, 0));
                    }
                }
            }
        }
        ClickAction::OpenUrl(url) => match open_url_in_browser(&url) {
            Ok(()) => state.set_notice(format!("Opened {url}")),
            Err(e) => state.set_notice(format!("Failed to open browser: {e}")),
        },
        ClickAction::CopyCodeSnippet { lang, code } => match copy_text_to_clipboard(&code) {
            Ok(backend) => {
                let n = code.lines().count();
                state.set_notice(format!(
                    "Copied {lang} block ({n} {}) to {backend}",
                    if n == 1 { "line" } else { "lines" }
                ));
            }
            Err(e) => state.set_notice(format!("Copy failed: {e}")),
        },
        ClickAction::RetryLastTurn => {
            if state.status != RuntimeStatus::Running {
                let retry_prompt = state
                    .turns
                    .iter()
                    .rev()
                    .find_map(|t| t.user_prompt.clone().filter(|p| !p.trim().is_empty()));
                if let Some(prompt) = retry_prompt {
                    if state.turns.last().is_some_and(|t| {
                        matches!(
                            t.status,
                            TurnLifecycle::Errored | TurnLifecycle::Interrupted
                        ) && t.lead_in_text.trim().is_empty()
                            && t.trailing_text.trim().is_empty()
                    }) {
                        state.turns.pop();
                    }
                    dispatch_user_prompt(state, client, prompt, active_stream_task, turn_tx, bg_tx);
                }
            }
        }
        ClickAction::SelectModel(slug) => {
            apply_selected_model(state, client, slug);
        }
        ClickAction::RunQuickPrompt(idx) => {
            if let Some(qp) = state.quick_prompts().get(idx) {
                let msg = qp.effective_message().to_string();
                dispatch_user_prompt(state, client, msg, active_stream_task, turn_tx, bg_tx);
            }
        }
        ClickAction::ScrollToBottom => {
            state.chat_scroll_from_bottom = 0;
        }
        ClickAction::OpenConnectorsDrawer => {
            if matches!(state.active_drawer, Some(ActiveDrawer::Connectors { .. })) {
                state.active_drawer = None;
            } else {
                open_connectors_drawer(state, client, bg_tx, None);
            }
        }
        ClickAction::OpenModelsDrawer => {
            if matches!(state.active_drawer, Some(ActiveDrawer::Models { .. })) {
                state.active_drawer = None;
            } else {
                open_models_drawer(state, client, bg_tx);
            }
        }
        ClickAction::OpenWorkdirDrawer => {
            if matches!(state.active_drawer, Some(ActiveDrawer::Workdir { .. })) {
                state.active_drawer = None;
            } else {
                return execute_submission(
                    "/workdir".into(),
                    state,
                    editor,
                    intercept_mode,
                    active_voice_recorder,
                    client,
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                    terminal,
                );
            }
        }
        ClickAction::OpenDiffDrawer => {
            if matches!(state.active_drawer, Some(ActiveDrawer::Diff { .. })) {
                state.active_drawer = None;
            } else {
                return execute_submission(
                    "/diff".into(),
                    state,
                    editor,
                    intercept_mode,
                    active_voice_recorder,
                    client,
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                    terminal,
                );
            }
        }
        ClickAction::OpenContextDrawer => {
            if matches!(state.active_drawer, Some(ActiveDrawer::Context { .. })) {
                state.active_drawer = None;
            } else {
                return execute_submission(
                    "/context".into(),
                    state,
                    editor,
                    intercept_mode,
                    active_voice_recorder,
                    client,
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                    terminal,
                );
            }
        }
        ClickAction::OpenBackgroundDrawer => {
            if matches!(state.active_drawer, Some(ActiveDrawer::Background { .. })) {
                state.active_drawer = None;
            } else {
                return execute_submission(
                    "/tasks".into(),
                    state,
                    editor,
                    intercept_mode,
                    active_voice_recorder,
                    client,
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                    terminal,
                );
            }
        }
        ClickAction::OpenSessionsDrawer => {
            if matches!(state.active_drawer, Some(ActiveDrawer::Sessions { .. })) {
                state.active_drawer = None;
            } else {
                return execute_submission(
                    "/sessions".into(),
                    state,
                    editor,
                    intercept_mode,
                    active_voice_recorder,
                    client,
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                    terminal,
                );
            }
        }
        ClickAction::OpenTodosDrawer => {
            if matches!(state.active_drawer, Some(ActiveDrawer::Todos { .. })) {
                state.active_drawer = None;
            } else {
                state.active_drawer = Some(ActiveDrawer::Todos {
                    selected: 0,
                    goal_input: None,
                });
            }
        }
        ClickAction::OpenQueueDrawer => {
            if matches!(state.active_drawer, Some(ActiveDrawer::Queue { .. })) {
                state.active_drawer = None;
            } else {
                state.active_drawer = Some(ActiveDrawer::Queue {
                    selected: 0,
                    action_idx: 0,
                });
            }
        }
        ClickAction::OpenControlCenter => {
            if matches!(
                state.active_drawer,
                Some(ActiveDrawer::ControlCenter { .. })
            ) {
                state.active_drawer = None;
            } else {
                state.active_drawer = Some(ActiveDrawer::ControlCenter {
                    tab: 0,
                    selected: 0,
                });
            }
        }
        ClickAction::CycleMode => match state.cycle_mode() {
            Some(next_lbl) => state.set_notice(format!("Mode: {}", capitalize(&next_lbl))),
            None => state.set_notice("This app defines a single conversation mode"),
        },
        ClickAction::CycleEffort => {
            cycle_reasoning_effort(state, client);
        }
        ClickAction::RemoveLastAttachment => {
            if let Some(removed) = state.pending_attachments.pop() {
                state.set_notice(format!("Removed attachment {}", removed.name));
            }
        }
        ClickAction::StartVoiceDictation => {
            return handle_key_event(
                KeyEvent::new(KeyCode::Char('d'), KeyModifiers::ALT),
                state,
                editor,
                intercept_mode,
                last_ctrl_c,
                last_empty_esc,
                active_voice_recorder,
                client,
                active_stream_task,
                turn_tx,
                bg_tx,
                terminal,
                guard,
            );
        }
        ClickAction::FinishVoiceDictation => {
            return handle_key_event(
                KeyEvent::new(KeyCode::Enter, KeyModifiers::NONE),
                state,
                editor,
                intercept_mode,
                last_ctrl_c,
                last_empty_esc,
                active_voice_recorder,
                client,
                active_stream_task,
                turn_tx,
                bg_tx,
                terminal,
                guard,
            );
        }
        ClickAction::CancelVoiceDictation => {
            return handle_key_event(
                KeyEvent::new(KeyCode::Esc, KeyModifiers::NONE),
                state,
                editor,
                intercept_mode,
                last_ctrl_c,
                last_empty_esc,
                active_voice_recorder,
                client,
                active_stream_task,
                turn_tx,
                bg_tx,
                terminal,
                guard,
            );
        }
        ClickAction::PasteClipboardImage => {
            return handle_key_event(
                KeyEvent::new(KeyCode::Char('v'), KeyModifiers::ALT),
                state,
                editor,
                intercept_mode,
                last_ctrl_c,
                last_empty_esc,
                active_voice_recorder,
                client,
                active_stream_task,
                turn_tx,
                bg_tx,
                terminal,
                guard,
            );
        }
        ClickAction::OpenExternalEditor => {
            return handle_key_event(
                KeyEvent::new(KeyCode::Char('e'), KeyModifiers::ALT),
                state,
                editor,
                intercept_mode,
                last_ctrl_c,
                last_empty_esc,
                active_voice_recorder,
                client,
                active_stream_task,
                turn_tx,
                bg_tx,
                terminal,
                guard,
            );
        }
        ClickAction::FocusComposerArea {
            inner_x,
            inner_y,
            text_width,
            scroll_y,
        } => {
            if state.active_drawer.is_some() {
                state.active_drawer = None;
            }
            let target_col = mouse_col.saturating_sub(inner_x.saturating_add(2)) as usize;
            let target_row = scroll_y.saturating_add(mouse_row.saturating_sub(inner_y) as usize);
            let byte_idx =
                compute_byte_from_grid_pos(editor.text(), target_row, target_col, text_width);
            editor.set_cursor_byte(byte_idx);
        }
        ClickAction::SlashSelectCategory(cat_idx) => {
            state.slash_category_idx = cat_idx.min(SLASH_CATEGORIES.len().saturating_sub(1));
            state.popup_selection = 0;
        }
        ClickAction::SlashExecuteRow(match_idx) | ClickAction::MentionSelectRow(match_idx) => {
            state.popup_selection = match_idx;
            return handle_key_event(
                KeyEvent::new(KeyCode::Enter, KeyModifiers::NONE),
                state,
                editor,
                intercept_mode,
                last_ctrl_c,
                last_empty_esc,
                active_voice_recorder,
                client,
                active_stream_task,
                turn_tx,
                bg_tx,
                terminal,
                guard,
            );
        }
        ClickAction::CloseDrawer => {
            state.active_drawer = None;
        }
        ClickAction::DrawerSelectTab(tab_idx) => match &mut state.active_drawer {
            Some(ActiveDrawer::ControlCenter { tab, selected }) => {
                *tab = tab_idx.min(3);
                *selected = 0;
            }
            Some(ActiveDrawer::Models {
                provider_tab,
                selected,
                ..
            }) => {
                *provider_tab = tab_idx.min(MODEL_PROVIDER_TABS.len().saturating_sub(1));
                *selected = 0;
            }
            Some(ActiveDrawer::Connectors {
                tab,
                selected,
                action_idx,
                secret_modal,
                ..
            }) => {
                *tab = tab_idx.min(3);
                *selected = 0;
                *action_idx = 0;
                *secret_modal = None;
            }
            Some(ActiveDrawer::Skills {
                tab,
                selected,
                action_idx,
                form,
            }) => {
                *tab = tab_idx.min(1);
                *selected = 0;
                *action_idx = 0;
                *form = None;
            }
            Some(ActiveDrawer::Knowledge { selected_kb, .. }) => {
                let delta = (tab_idx as isize) - (*selected_kb as isize);
                let kc = if delta > 0 {
                    KeyCode::Char(']')
                } else {
                    KeyCode::Char('[')
                };
                for _ in 0..delta.unsigned_abs() {
                    let _ = handle_drawer_key(
                        KeyEvent::new(kc, KeyModifiers::NONE),
                        state,
                        editor,
                        intercept_mode,
                        client,
                        active_stream_task,
                        turn_tx,
                        bg_tx,
                        terminal,
                        guard,
                    );
                }
            }
            Some(ActiveDrawer::Diff {
                selected_file,
                scroll,
                ..
            }) => {
                *selected_file = tab_idx.min(state.diff_files.len().saturating_sub(1));
                *scroll = 0;
            }
            _ => {}
        },
        ClickAction::McpSelectCatalogCategory(cat_idx) => {
            if let Some(ActiveDrawer::Connectors {
                catalog_cat,
                selected,
                action_idx,
                ..
            }) = &mut state.active_drawer
            {
                *catalog_cat = cat_idx.min(McpCatalogCategory::ALL_FILTERS.len().saturating_sub(1));
                *selected = 0;
                *action_idx = 0;
            }
        }
        ClickAction::DrawerActivateAction(act_idx) => {
            let mut ready = false;
            match &mut state.active_drawer {
                Some(ActiveDrawer::Apps { action_idx, .. })
                | Some(ActiveDrawer::Rewind { action_idx, .. })
                | Some(ActiveDrawer::Queue { action_idx, .. })
                | Some(ActiveDrawer::Knowledge { action_idx, .. })
                | Some(ActiveDrawer::Skills { action_idx, .. })
                | Some(ActiveDrawer::Snippets { action_idx, .. })
                | Some(ActiveDrawer::Plan { action_idx, .. })
                | Some(ActiveDrawer::Diff { action_idx, .. })
                | Some(ActiveDrawer::Replay { action_idx, .. })
                | Some(ActiveDrawer::Context { action_idx }) => {
                    *action_idx = act_idx;
                    ready = true;
                }
                Some(ActiveDrawer::Sessions {
                    action_menu_open,
                    action_idx,
                    ..
                }) => {
                    *action_menu_open = true;
                    *action_idx = act_idx;
                    ready = true;
                }
                Some(ActiveDrawer::Connectors {
                    tab,
                    action_idx,
                    custom_form,
                    ..
                }) => {
                    if *tab == 3 {
                        match custom_form.transport_idx {
                            3 => custom_form.focused_field = 2,
                            2 => custom_form.focused_field = 6 + act_idx,
                            _ => {
                                let btn_base = if custom_form.auth_idx == 2 { 5 } else { 4 };
                                custom_form.focused_field = btn_base + act_idx;
                            }
                        }
                    } else {
                        *action_idx = act_idx;
                    }
                    ready = true;
                }
                _ => {}
            }
            if ready {
                return handle_drawer_key(
                    KeyEvent::new(KeyCode::Enter, KeyModifiers::NONE),
                    state,
                    editor,
                    intercept_mode,
                    client,
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                    terminal,
                    guard,
                );
            }
        }
        ClickAction::DrawerSelectRelativeRow(delta) => {
            let one_click_activate = matches!(
                state.active_drawer,
                Some(
                    ActiveDrawer::Models { .. }
                        | ActiveDrawer::ControlCenter { .. }
                        | ActiveDrawer::Account {
                            inline_form: None,
                            ..
                        }
                        | ActiveDrawer::Copy { .. }
                        | ActiveDrawer::HistorySearch { .. }
                        | ActiveDrawer::Workdir { .. }
                        | ActiveDrawer::Files { .. }
                        | ActiveDrawer::Docs { .. }
                        | ActiveDrawer::Doctor { .. }
                        | ActiveDrawer::Previews { .. }
                )
            );
            let step_key = if delta > 0 {
                KeyCode::Down
            } else {
                KeyCode::Up
            };
            for _ in 0..delta.unsigned_abs() {
                let _ = handle_drawer_key(
                    KeyEvent::new(step_key, KeyModifiers::NONE),
                    state,
                    editor,
                    intercept_mode,
                    client,
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                    terminal,
                    guard,
                );
            }
            if delta == 0 || one_click_activate {
                return handle_drawer_key(
                    KeyEvent::new(KeyCode::Enter, KeyModifiers::NONE),
                    state,
                    editor,
                    intercept_mode,
                    client,
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                    terminal,
                    guard,
                );
            }
        }
        ClickAction::InteractionToolApproval(idx) => {
            let kc = match idx {
                0 => KeyCode::Char('y'),
                1 => KeyCode::Char('p'),
                2 => KeyCode::Char('a'),
                3 => KeyCode::Char('n'),
                _ => KeyCode::Char('f'),
            };
            return handle_pending_interaction_key(
                KeyEvent::new(kc, KeyModifiers::NONE),
                state,
                editor,
                intercept_mode,
                client,
                active_stream_task,
                turn_tx,
                bg_tx,
                terminal,
                guard,
            );
        }
        ClickAction::InteractionQuestionChoice(q_idx) => {
            let mut key_to_send = KeyCode::Enter;
            if let Some(ref mut p) = state.pending_interaction {
                if let InteractionKind::Question {
                    choices,
                    allow_multiple,
                    selected_idx,
                    ..
                } = &mut p.kind
                {
                    *selected_idx = q_idx;
                    if *allow_multiple && q_idx < choices.len() {
                        key_to_send = KeyCode::Char(' ');
                    }
                }
            }
            return handle_pending_interaction_key(
                KeyEvent::new(key_to_send, KeyModifiers::NONE),
                state,
                editor,
                intercept_mode,
                client,
                active_stream_task,
                turn_tx,
                bg_tx,
                terminal,
                guard,
            );
        }
        ClickAction::InteractionCancel => {
            return handle_pending_interaction_key(
                KeyEvent::new(KeyCode::Esc, KeyModifiers::NONE),
                state,
                editor,
                intercept_mode,
                client,
                active_stream_task,
                turn_tx,
                bg_tx,
                terminal,
                guard,
            );
        }
        ClickAction::InteractionFormField(f_idx) => {
            let mut toggle_key: Option<KeyCode> = None;
            if let Some(ref mut p) = state.pending_interaction {
                if let InteractionKind::Form {
                    fields,
                    focused_idx,
                    validation_error,
                    ..
                } = &mut p.kind
                {
                    if f_idx < fields.len() {
                        let already = *focused_idx == f_idx;
                        *focused_idx = f_idx;
                        *validation_error = None;
                        if already {
                            let kind = fields[f_idx].spec.normalized_kind().to_lowercase();
                            if matches!(
                                kind.as_str(),
                                "boolean" | "checkbox" | "switch" | "multiselect"
                            ) {
                                toggle_key = Some(KeyCode::Char(' '));
                            } else if kind == "select" {
                                toggle_key = Some(KeyCode::Right);
                            }
                        }
                    }
                }
            }
            if let Some(kc) = toggle_key {
                return handle_pending_interaction_key(
                    KeyEvent::new(kc, KeyModifiers::NONE),
                    state,
                    editor,
                    intercept_mode,
                    client,
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                    terminal,
                    guard,
                );
            }
        }
        ClickAction::InteractionConnectorAction(idx) => {
            let kc = match idx {
                0 => KeyCode::Char('o'),
                1 => KeyCode::Char('t'),
                3 => KeyCode::Char('g'),
                _ => KeyCode::Esc,
            };
            return handle_pending_interaction_key(
                KeyEvent::new(kc, KeyModifiers::NONE),
                state,
                editor,
                intercept_mode,
                client,
                active_stream_task,
                turn_tx,
                bg_tx,
                terminal,
                guard,
            );
        }
        ClickAction::InteractionPlanAction(idx) => {
            let kc = match idx {
                0 => KeyCode::Char('1'),
                1 => KeyCode::Char('e'),
                _ => KeyCode::Char('r'),
            };
            return handle_pending_interaction_key(
                KeyEvent::new(kc, KeyModifiers::NONE),
                state,
                editor,
                intercept_mode,
                client,
                active_stream_task,
                turn_tx,
                bg_tx,
                terminal,
                guard,
            );
        }
    }
    KeyOutcome::Continue
}

#[allow(clippy::too_many_arguments)]
fn handle_key_event(
    key: KeyEvent,
    state: &mut AppState,
    editor: &mut ComposerEditor,
    intercept_mode: &mut PromptInterceptMode,
    last_ctrl_c: &mut Option<Instant>,
    last_empty_esc: &mut Option<Instant>,
    active_voice_recorder: &mut Option<LiveVoiceRecorder>,
    client: &mut TideHttpClient,
    active_stream_task: &mut Option<JoinHandle<()>>,
    turn_tx: &mpsc::UnboundedSender<TideSseEnvelope>,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
    terminal: &mut Terminal<CrosstermBackend<io::Stdout>>,
    guard: &mut Option<TerminalGuard>,
) -> KeyOutcome {
    let ctrl = key.modifiers.contains(KeyModifiers::CONTROL);
    let alt = key.modifiers.contains(KeyModifiers::ALT);
    let shift = key.modifiers.contains(KeyModifiers::SHIFT);

    // 0. Live microphone voice dictation capture (`Enter` or `Alt+D` stops & transcribes, `Esc` cancels)
    if active_voice_recorder.is_some() {
        match key.code {
            KeyCode::Enter | KeyCode::Char(' ') | KeyCode::Char('d' | 'D')
                if key.code != KeyCode::Char('d') && key.code != KeyCode::Char('D') || alt =>
            {
                if let Some(rec) = active_voice_recorder.take() {
                    state.voice_status_banner = None;
                    finish_voice_recording_and_transcribe(rec, state, client, bg_tx);
                }
                return KeyOutcome::Continue;
            }
            KeyCode::Esc => {
                if let Some(rec) = active_voice_recorder.take() {
                    rec.cancel();
                }
                state.voice_status_banner = None;
                state.set_notice("Voice recording cancelled");
                return KeyOutcome::Continue;
            }
            _ if ctrl && matches!(key.code, KeyCode::Char('c' | 'C')) => {
                if let Some(rec) = active_voice_recorder.take() {
                    rec.cancel();
                }
                state.voice_status_banner = None;
                state.set_notice("Voice recording cancelled");
                return KeyOutcome::Continue;
            }
            _ => return KeyOutcome::Continue,
        }
    }

    // 1. Ctrl+C clean hierarchy
    if ctrl && matches!(key.code, KeyCode::Char('c' | 'C')) {
        if !editor.is_empty() {
            editor.clear();
            *intercept_mode = PromptInterceptMode::Normal;
            return KeyOutcome::Continue;
        }
        if *intercept_mode != PromptInterceptMode::Normal {
            *intercept_mode = PromptInterceptMode::Normal;
            return KeyOutcome::Continue;
        }
        if state.active_drawer.is_some() {
            state.active_drawer = None;
            return KeyOutcome::Continue;
        }
        if state.status == RuntimeStatus::Running {
            cancel_active_turn(state, client, active_stream_task, bg_tx);
            return KeyOutcome::Continue;
        }
        if last_ctrl_c.is_some_and(|t| t.elapsed() < Duration::from_secs(2)) {
            return KeyOutcome::Quit;
        }
        *last_ctrl_c = Some(Instant::now());
        state.set_notice("Press Ctrl+C again (or Ctrl+D) to exit");
        return KeyOutcome::Continue;
    }

    if ctrl && matches!(key.code, KeyCode::Char('d' | 'D')) && editor.is_empty() {
        return KeyOutcome::Quit;
    }

    // 2. Intercept modes
    if *intercept_mode != PromptInterceptMode::Normal {
        return handle_intercept_key(
            key,
            state,
            editor,
            intercept_mode,
            client,
            active_stream_task,
            turn_tx,
            bg_tx,
        );
    }

    // 3. Pending Interactive Approval / Question / Form / Secret / Connector / Plan / ModeSwitch
    if state.pending_interaction.is_some() {
        return handle_pending_interaction_key(
            key,
            state,
            editor,
            intercept_mode,
            client,
            active_stream_task,
            turn_tx,
            bg_tx,
            terminal,
            guard,
        );
    }

    // Global shortcuts (when no modal approval card is capturing typing):
    // - Shift+Tab: cycle mode (if app defines modes)
    if key.code == KeyCode::BackTab {
        match state.cycle_mode() {
            Some(next_lbl) => state.set_notice(format!("Mode: {}", capitalize(&next_lbl))),
            None => state.set_notice("This app defines a single conversation mode"),
        }
        return KeyOutcome::Continue;
    }

    // - Alt+1..9: Launch manifest `quick_prompts` immediately!
    if alt {
        if let KeyCode::Char(ch @ '1'..='9') = key.code {
            let idx = (ch as usize) - ('1' as usize);
            if let Some(qp) = state.quick_prompts().get(idx) {
                let msg = qp.effective_message().to_string();
                dispatch_user_prompt(state, client, msg, active_stream_task, turn_tx, bg_tx);
                return KeyOutcome::Continue;
            }
        }
    }

    // - Ctrl+P: Fuzzy File Finder & Code Viewer (only for workspace/coding apps!)
    if ctrl && matches!(key.code, KeyCode::Char('p' | 'P')) && state.is_coding_app() {
        if matches!(state.active_drawer, Some(ActiveDrawer::Files { .. })) {
            state.active_drawer = None;
        } else {
            open_files_drawer(state, FilesDrawerPurpose::Browse);
        }
        return KeyOutcome::Continue;
    }

    // - Ctrl+K (when composer is empty): toggle 4-Tab MCP & Connectors Studio (`/mcp`)
    if ctrl && matches!(key.code, KeyCode::Char('k' | 'K')) && editor.is_empty() {
        if matches!(state.active_drawer, Some(ActiveDrawer::Connectors { .. })) {
            state.active_drawer = None;
        } else {
            open_connectors_drawer(state, client, bg_tx, None);
        }
        return KeyOutcome::Continue;
    }

    // - Ctrl+B: Background Tasks & Sub-Agents Inspector
    if ctrl && matches!(key.code, KeyCode::Char('b' | 'B')) {
        if matches!(state.active_drawer, Some(ActiveDrawer::Background { .. })) {
            state.active_drawer = None;
        } else {
            if let Some(ref cid) = state.conversation_id {
                spawn_load_tasks_and_runs(client.clone(), cid.clone(), bg_tx.clone());
            }
            state.active_drawer = Some(ActiveDrawer::Background {
                selected: 0,
                viewing_subagent: None,
            });
        }
        return KeyOutcome::Continue;
    }

    // - Alt+R: Rewind & Edit-Fork earlier turn
    if alt && matches!(key.code, KeyCode::Char('r' | 'R')) {
        if matches!(state.active_drawer, Some(ActiveDrawer::Rewind { .. })) {
            state.active_drawer = None;
        } else {
            let last = state.turns.len().saturating_sub(1);
            state.active_drawer = Some(ActiveDrawer::Rewind {
                selected: last,
                action_idx: 0,
            });
        }
        return KeyOutcome::Continue;
    }

    // - Ctrl+O: toggle inline turn tool-call expansion right in the conversation stage
    if ctrl && matches!(key.code, KeyCode::Char('o' | 'O')) {
        if matches!(state.active_drawer, Some(ActiveDrawer::Trace { .. })) {
            state.active_drawer = None;
        }
        state.expand_steps = !state.expand_steps;
        for t in &mut state.turns {
            t.expanded_override = None;
        }
        state.set_notice(if state.expand_steps {
            "Tool calls unfolded inline (click any tool row for diff/output)"
        } else {
            "Tool calls collapsed"
        });
        return KeyOutcome::Continue;
    }

    // - Ctrl+S: toggle 3-section Sessions drawer (`Running` / `Unread` / `Idle`)
    if ctrl && matches!(key.code, KeyCode::Char('s' | 'S')) {
        if matches!(state.active_drawer, Some(ActiveDrawer::Sessions { .. })) {
            state.active_drawer = None;
        } else {
            state.sessions_filter_query.clear();
            spawn_refresh_conversations(
                client.clone(),
                state.agent.clone(),
                None,
                None,
                false,
                bg_tx.clone(),
            );
            state.active_drawer = Some(ActiveDrawer::Sessions {
                selected: 0,
                searching: false,
                action_menu_open: false,
                action_idx: 0,
                confirm_delete: false,
                inline_rename: None,
            });
        }
        return KeyOutcome::Continue;
    }

    // - Ctrl+G or F1/F2: toggle unified Claude-Code-style Control Center (`/config` / `/menu`)
    if (ctrl && matches!(key.code, KeyCode::Char('g' | 'G')))
        || matches!(key.code, KeyCode::F(1 | 2))
    {
        if matches!(
            state.active_drawer,
            Some(ActiveDrawer::ControlCenter { .. })
        ) {
            state.active_drawer = None;
        } else {
            state.active_drawer = Some(ActiveDrawer::ControlCenter {
                tab: 0,
                selected: 0,
            });
        }
        return KeyOutcome::Continue;
    }

    // - Alt+M: toggle interactive Model Selector drawer
    if alt && matches!(key.code, KeyCode::Char('m' | 'M')) {
        if matches!(state.active_drawer, Some(ActiveDrawer::Models { .. })) {
            state.active_drawer = None;
        } else {
            open_models_drawer(state, client, bg_tx);
        }
        return KeyOutcome::Continue;
    }

    // - Ctrl+T: toggle Todos drawer
    if ctrl && matches!(key.code, KeyCode::Char('t' | 'T')) {
        if matches!(state.active_drawer, Some(ActiveDrawer::Todos { .. })) {
            state.active_drawer = None;
        } else {
            state.active_drawer = Some(ActiveDrawer::Todos {
                selected: 0,
                goal_input: None,
            });
        }
        return KeyOutcome::Continue;
    }

    // - Ctrl+R: Fuzzy Reverse Prompt History Search (`/prompts`)
    if ctrl && matches!(key.code, KeyCode::Char('r' | 'R')) {
        if matches!(
            state.active_drawer,
            Some(ActiveDrawer::HistorySearch { .. })
        ) {
            state.active_drawer = None;
        } else {
            state.active_drawer = Some(ActiveDrawer::HistorySearch {
                query: String::new(),
                selected: 0,
            });
        }
        return KeyOutcome::Continue;
    }

    // - Alt+C: 1-key Copy Studio (`/copy` -> copies clean code blocks without borders)
    if alt && matches!(key.code, KeyCode::Char('c' | 'C')) {
        if let Some(ActiveDrawer::Copy { selected }) = state.active_drawer {
            let cands = latest_turn_copy_candidates(state);
            if let Some(chosen) = cands.get(selected) {
                match copy_text_to_clipboard(&chosen.content) {
                    Ok(backend) => {
                        state.set_notice(format!("Copied {} to {backend}", chosen.label));
                    }
                    Err(e) => state.set_notice(format!("Copy failed: {e}")),
                }
            }
            state.active_drawer = None;
        } else {
            open_copy_drawer(state);
        }
        return KeyOutcome::Continue;
    }

    // - Alt+V: Paste screenshot image directly from OS clipboard (`wl-paste` / `xclip` / `pngpaste`)
    if alt && matches!(key.code, KeyCode::Char('v' | 'V')) {
        match capture_clipboard_image_png() {
            Ok(img_path) => {
                state.set_notice("Uploading clipboard screenshot...");
                spawn_upload_attachment(
                    client.clone(),
                    state.workdir.clone(),
                    img_path,
                    bg_tx.clone(),
                );
            }
            Err(e) => state.set_notice(e),
        }
        return KeyOutcome::Continue;
    }

    // - Alt+D: Live Microphone Voice Dictation (`/voice`)
    if alt && matches!(key.code, KeyCode::Char('d' | 'D')) {
        start_live_voice_recording(active_voice_recorder, state);
        return KeyOutcome::Continue;
    }

    // - Alt+E: Edit current prompt draft in external `$EDITOR` (`nvim` / `code --wait` / `nano`)
    if alt && matches!(key.code, KeyCode::Char('e' | 'E')) {
        let draft = editor.text().to_string();
        if let Some(edited) = edit_content_in_external_editor("prompt.md", &draft, terminal, guard)
        {
            editor.set_text(edited.trim_end_matches('\n'));
            state.set_notice("Loaded prompt from $EDITOR");
        }
        return KeyOutcome::SuspendEditorFinished;
    }

    // 4. Active Drawer
    if state.active_drawer.is_some() {
        return handle_drawer_key(
            key,
            state,
            editor,
            intercept_mode,
            client,
            active_stream_task,
            turn_tx,
            bg_tx,
            terminal,
            guard,
        );
    }

    // 5. Popups above Composer (`/` Slash Palette or `@file` Mention Autocomplete)
    let slash_matches = matching_slash_commands(state, editor);
    if !slash_matches.is_empty()
        || editor
            .active_slash_query()
            .is_some_and(|q| q.trim().is_empty())
    {
        match key.code {
            KeyCode::Left
                if editor
                    .active_slash_query()
                    .is_some_and(|q| q.trim().is_empty()) =>
            {
                state.slash_category_idx = if state.slash_category_idx == 0 {
                    SLASH_CATEGORIES.len() - 1
                } else {
                    state.slash_category_idx - 1
                };
                state.popup_selection = 0;
                return KeyOutcome::Continue;
            }
            KeyCode::Right
                if editor
                    .active_slash_query()
                    .is_some_and(|q| q.trim().is_empty()) =>
            {
                state.slash_category_idx = (state.slash_category_idx + 1) % SLASH_CATEGORIES.len();
                state.popup_selection = 0;
                return KeyOutcome::Continue;
            }
            KeyCode::Up if !slash_matches.is_empty() => {
                if state.popup_selection == 0 {
                    state.popup_selection = slash_matches.len() - 1;
                } else {
                    state.popup_selection -= 1;
                }
                return KeyOutcome::Continue;
            }
            KeyCode::Down if !slash_matches.is_empty() => {
                state.popup_selection = (state.popup_selection + 1) % slash_matches.len();
                return KeyOutcome::Continue;
            }
            KeyCode::PageUp if !slash_matches.is_empty() => {
                state.popup_selection = state.popup_selection.saturating_sub(8);
                return KeyOutcome::Continue;
            }
            KeyCode::PageDown if !slash_matches.is_empty() => {
                state.popup_selection =
                    (state.popup_selection + 8).min(slash_matches.len().saturating_sub(1));
                return KeyOutcome::Continue;
            }
            KeyCode::Tab | KeyCode::Right
                if !slash_matches.is_empty()
                    && (key.code == KeyCode::Tab || editor.cursor() == editor.text().len()) =>
            {
                let idx = state.popup_selection.min(slash_matches.len() - 1);
                let chosen = &slash_matches[idx];
                editor.complete_slash_command(&chosen.command, chosen.takes_arg);
                state.popup_selection = 0;
                state.slash_category_idx = 0;
                return KeyOutcome::Continue;
            }
            KeyCode::Enter if !shift && !alt && !slash_matches.is_empty() => {
                let idx = state.popup_selection.min(slash_matches.len() - 1);
                let chosen = slash_matches[idx].clone();
                state.popup_selection = 0;
                state.slash_category_idx = 0;
                if chosen.requires_arg {
                    editor.complete_slash_command(&chosen.command, true);
                    return KeyOutcome::Continue;
                }
                editor.set_text(chosen.command);
                if let Some(sub) = editor.take_submission() {
                    return execute_submission(
                        sub,
                        state,
                        editor,
                        intercept_mode,
                        active_voice_recorder,
                        client,
                        active_stream_task,
                        turn_tx,
                        bg_tx,
                        terminal,
                    );
                }
            }
            KeyCode::Esc => {
                editor.clear();
                state.popup_selection = 0;
                state.slash_category_idx = 0;
                return KeyOutcome::Continue;
            }
            _ => {}
        }
    }

    let mention_matches = matching_file_mentions(state, editor);
    if let Some((start_b, end_b, ref items)) = mention_matches {
        if !items.is_empty() {
            match key.code {
                KeyCode::Up => {
                    state.popup_selection = state.popup_selection.saturating_sub(1);
                    return KeyOutcome::Continue;
                }
                KeyCode::Down => {
                    if state.popup_selection + 1 < items.len() {
                        state.popup_selection += 1;
                    }
                    return KeyOutcome::Continue;
                }
                KeyCode::Tab | KeyCode::Enter if !shift && !alt => {
                    let idx = state.popup_selection.min(items.len() - 1);
                    editor.complete_mention(start_b, end_b, &items[idx].0);
                    state.popup_selection = 0;
                    return KeyOutcome::Continue;
                }
                _ => {}
            }
        }
    }

    // 6. Backspace / Alt+Backspace when editor is empty removes last staged attachment chip
    if key.code == KeyCode::Backspace
        && editor.text().is_empty()
        && !state.pending_attachments.is_empty()
    {
        if let Some(removed) = state.pending_attachments.pop() {
            state.set_notice(format!("Removed attachment {}", removed.name));
            return KeyOutcome::Continue;
        }
    }

    // 7. Alt+Up pops last queued message back into the editor
    if alt && key.code == KeyCode::Up && !state.queue.is_empty() {
        if let Some(last_q) = state.queue.pop() {
            if let Some(ref cid) = state.conversation_id {
                let c = client.clone();
                let conv = cid.clone();
                let qid = last_q.id.clone();
                tokio::spawn(async move {
                    let _ = c.delete_queue_entry(&conv, &qid).await;
                });
            }
            editor.set_text(last_q.message);
            state.set_notice("Popped queued message into editor");
            return KeyOutcome::Continue;
        }
    }

    // 8. Stage Scrolling (`PageUp`, `PageDown`, `Ctrl+Up`, `Ctrl+Down`, `Ctrl+End`)
    if matches!(key.code, KeyCode::PageUp)
        || (ctrl && matches!(key.code, KeyCode::Up))
        || (shift && matches!(key.code, KeyCode::Up))
    {
        let step = if matches!(key.code, KeyCode::PageUp) {
            10
        } else {
            3
        };
        state.chat_scroll_from_bottom = state.chat_scroll_from_bottom.saturating_add(step);
        return KeyOutcome::Continue;
    }
    if matches!(key.code, KeyCode::PageDown)
        || (ctrl && matches!(key.code, KeyCode::Down))
        || (shift && matches!(key.code, KeyCode::Down))
    {
        let step = if matches!(key.code, KeyCode::PageDown) {
            10
        } else {
            3
        };
        state.chat_scroll_from_bottom = state.chat_scroll_from_bottom.saturating_sub(step);
        return KeyOutcome::Continue;
    }
    if (ctrl && matches!(key.code, KeyCode::End))
        || (matches!(key.code, KeyCode::End)
            && state.chat_scroll_from_bottom > 0
            && editor.cursor() == editor.text().len())
    {
        state.chat_scroll_from_bottom = 0;
        return KeyOutcome::Continue;
    }

    // 8b. Esc clears editor, cancels active turn, or double-Esc (`Esc Esc`) opens Rewind!
    if key.code == KeyCode::Esc {
        if !editor.is_empty() {
            editor.clear();
            *last_empty_esc = None;
        } else if state.status == RuntimeStatus::Running {
            cancel_active_turn(state, client, active_stream_task, bg_tx);
            *last_empty_esc = None;
        } else if !state.turns.is_empty() {
            if last_empty_esc.is_some_and(|t| t.elapsed() < Duration::from_millis(550)) {
                *last_empty_esc = None;
                state.active_drawer = Some(ActiveDrawer::Rewind {
                    selected: state.turns.len().saturating_sub(1),
                    action_idx: 0,
                });
            } else {
                *last_empty_esc = Some(Instant::now());
                state.set_notice("Press Esc again to rewind an earlier turn");
            }
        }
        return KeyOutcome::Continue;
    }

    // 9. Submit on Enter
    if key.code == KeyCode::Enter && !shift && !alt {
        if editor.try_backslash_newline() {
            return KeyOutcome::Continue;
        }
        if let Some(submitted) = editor.take_submission() {
            state.popup_selection = 0;
            state.slash_category_idx = 0;
            return execute_submission(
                submitted,
                state,
                editor,
                intercept_mode,
                active_voice_recorder,
                client,
                active_stream_task,
                turn_tx,
                bg_tx,
                terminal,
            );
        } else if !state.pending_attachments.is_empty() {
            let fallback = state
                .pending_attachments
                .iter()
                .map(|a| a.name.as_str())
                .collect::<Vec<_>>()
                .join(", ");
            return execute_submission(
                format!("Inspect attached: {fallback}"),
                state,
                editor,
                intercept_mode,
                active_voice_recorder,
                client,
                active_stream_task,
                turn_tx,
                bg_tx,
                terminal,
            );
        }
        return KeyOutcome::Continue;
    }

    apply_editor_key(key, editor);
    state.popup_selection = 0;
    KeyOutcome::Continue
}

#[allow(clippy::too_many_arguments)]
fn handle_intercept_key(
    key: KeyEvent,
    state: &mut AppState,
    editor: &mut ComposerEditor,
    intercept_mode: &mut PromptInterceptMode,
    client: &TideHttpClient,
    active_stream_task: &mut Option<JoinHandle<()>>,
    turn_tx: &mpsc::UnboundedSender<TideSseEnvelope>,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) -> KeyOutcome {
    let alt = key.modifiers.contains(KeyModifiers::ALT);
    let shift = key.modifiers.contains(KeyModifiers::SHIFT);

    if key.code == KeyCode::Esc {
        *intercept_mode = PromptInterceptMode::Normal;
        editor.clear();
        return KeyOutcome::Continue;
    }
    if key.code == KeyCode::Enter && !shift && !alt {
        if editor.try_backslash_newline() {
            return KeyOutcome::Continue;
        }
        let text = editor.take_submission().unwrap_or_default();
        let mode_taken = std::mem::replace(intercept_mode, PromptInterceptMode::Normal);
        match mode_taken {
            PromptInterceptMode::PlanRevisionFeedback {
                target_conv,
                approval_id,
            } => {
                let feedback = if text.trim().is_empty() {
                    "Please revise the plan.".to_string()
                } else {
                    text
                };
                submit_approval_decision(
                    state,
                    client,
                    target_conv,
                    &approval_id,
                    ApprovalDecisionPayload::Deny {
                        reason: Some(feedback),
                    },
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                );
            }
            PromptInterceptMode::ToolDenyFeedback {
                target_conv,
                approval_id,
            } => {
                submit_approval_decision(
                    state,
                    client,
                    target_conv,
                    &approval_id,
                    ApprovalDecisionPayload::Deny {
                        reason: if text.trim().is_empty() {
                            None
                        } else {
                            Some(text)
                        },
                    },
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                );
            }
            PromptInterceptMode::CustomQuestionAnswer {
                target_conv,
                approval_id,
            } => {
                if !text.trim().is_empty() {
                    submit_approval_decision(
                        state,
                        client,
                        target_conv,
                        &approval_id,
                        ApprovalDecisionPayload::Answer {
                            answer: Value::String(text),
                            mode: None,
                        },
                        active_stream_task,
                        turn_tx,
                        bg_tx,
                    );
                }
            }
            PromptInterceptMode::ConnectorTokenInput {
                connector_id,
                resume_approval,
            } => {
                let tok = text.trim().to_string();
                if !tok.is_empty() {
                    let c = client.clone();
                    let agent = state.agent.clone();
                    let tx = bg_tx.clone();
                    tokio::spawn(async move {
                        match c.deposit_connector_token(&agent, &connector_id, &tok).await {
                            Ok(_) => {
                                let _ = tx.send(BgEvent::ConnectorFlowCompleted {
                                    connector_id,
                                    resume_approval,
                                });
                            }
                            Err(e) => {
                                let _ =
                                    tx.send(BgEvent::Notice(format!("Token connect failed: {e}")));
                            }
                        }
                    });
                }
            }
            PromptInterceptMode::SteerSubagentMessage {
                child_conversation,
                run_label,
            } => {
                let msg = text.trim().to_string();
                if !msg.is_empty() {
                    let c = client.clone();
                    let tx = bg_tx.clone();
                    tokio::spawn(async move {
                        match c
                            .steer_subagent_conversation(&child_conversation, &msg)
                            .await
                        {
                            Ok(()) => {
                                let _ = tx.send(BgEvent::Notice(format!(
                                    "Sent steering message to {run_label}"
                                )));
                            }
                            Err(e) => {
                                let _ = tx.send(BgEvent::Notice(format!("Steer failed: {e}")));
                            }
                        }
                    });
                }
            }
            PromptInterceptMode::RenameSession { conversation_id } => {
                let new_title = text.trim().to_string();
                if !new_title.is_empty() {
                    if state.conversation_id.as_deref() == Some(conversation_id.as_str()) {
                        state.title = new_title.clone();
                    }
                    if let Some(item) = state
                        .conversations
                        .iter_mut()
                        .find(|c| c.id == conversation_id)
                    {
                        item.title = new_title.clone();
                    }
                    let c = client.clone();
                    let tx = bg_tx.clone();
                    tokio::spawn(async move {
                        match c
                            .patch_conversation(&conversation_id, Some(&new_title), None, None)
                            .await
                        {
                            Ok(_) => {
                                let _ = tx.send(BgEvent::Notice("Session renamed".into()));
                            }
                            Err(e) => {
                                let _ = tx.send(BgEvent::Notice(format!("Rename failed: {e}")));
                            }
                        }
                    });
                }
            }
            PromptInterceptMode::Normal => {}
        }
        return KeyOutcome::Continue;
    }
    apply_editor_key(key, editor);
    KeyOutcome::Continue
}

fn apply_editor_key(key: KeyEvent, editor: &mut ComposerEditor) {
    let ctrl = key.modifiers.contains(KeyModifiers::CONTROL);
    let alt = key.modifiers.contains(KeyModifiers::ALT);
    let shift = key.modifiers.contains(KeyModifiers::SHIFT);

    match key.code {
        KeyCode::Enter if shift || alt => editor.insert_newline(),
        KeyCode::Char('j' | 'J') if ctrl => editor.insert_newline(),
        KeyCode::Backspace if alt => editor.delete_word_back(),
        KeyCode::Backspace => editor.backspace(),
        KeyCode::Delete => editor.delete_forward(),
        KeyCode::Char('w' | 'W') if ctrl => editor.delete_word_back(),
        KeyCode::Char('u' | 'U') if ctrl => editor.kill_to_line_start(),
        KeyCode::Char('k' | 'K') if ctrl => editor.kill_to_line_end(),
        KeyCode::Char('a' | 'A') if ctrl => editor.move_line_start(),
        KeyCode::Char('e' | 'E') if ctrl => editor.move_line_end(),
        KeyCode::Home => editor.move_line_start(),
        KeyCode::End => editor.move_line_end(),
        KeyCode::Left if ctrl || alt => editor.move_word_left(),
        KeyCode::Right if ctrl || alt => editor.move_word_right(),
        KeyCode::Char('b' | 'B') if alt => editor.move_word_left(),
        KeyCode::Char('f' | 'F') if alt => editor.move_word_right(),
        KeyCode::Left => editor.move_left(),
        KeyCode::Right => editor.move_right(),
        KeyCode::Up => editor.move_up_or_history(),
        KeyCode::Down => editor.move_down_or_history(),
        KeyCode::Tab => editor.insert_char('\t'),
        KeyCode::Char(c) if !ctrl && !alt => editor.insert_char(c),
        _ => {}
    }
}

#[allow(clippy::too_many_arguments)]
fn handle_pending_interaction_key(
    key: KeyEvent,
    state: &mut AppState,
    editor: &mut ComposerEditor,
    intercept_mode: &mut PromptInterceptMode,
    client: &TideHttpClient,
    active_stream_task: &mut Option<JoinHandle<()>>,
    turn_tx: &mpsc::UnboundedSender<TideSseEnvelope>,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
    terminal: &mut Terminal<CrosstermBackend<io::Stdout>>,
    guard: &mut Option<TerminalGuard>,
) -> KeyOutcome {
    let Some(pending) = state.pending_interaction.clone() else {
        return KeyOutcome::Continue;
    };
    let ctrl = key.modifiers.contains(KeyModifiers::CONTROL);
    let target_conv = pending.target_conversation_id.clone();

    match pending.kind {
        InteractionKind::ToolApproval {
            selected_idx,
            suggested_rule,
            ..
        } => match key.code {
            KeyCode::Up => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::ToolApproval { scroll_offset, .. } = &mut p.kind {
                        *scroll_offset = scroll_offset.saturating_sub(2);
                    }
                }
            }
            KeyCode::Down => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::ToolApproval { scroll_offset, .. } = &mut p.kind {
                        *scroll_offset += 2;
                    }
                }
            }
            KeyCode::PageUp => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::ToolApproval { scroll_offset, .. } = &mut p.kind {
                        *scroll_offset = scroll_offset.saturating_sub(8);
                    }
                }
            }
            KeyCode::PageDown => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::ToolApproval { scroll_offset, .. } = &mut p.kind {
                        *scroll_offset += 8;
                    }
                }
            }
            KeyCode::Left | KeyCode::BackTab => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::ToolApproval { selected_idx, .. } = &mut p.kind {
                        *selected_idx = if *selected_idx == 0 {
                            3
                        } else {
                            *selected_idx - 1
                        };
                    }
                }
            }
            KeyCode::Right | KeyCode::Tab => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::ToolApproval { selected_idx, .. } = &mut p.kind {
                        *selected_idx = (*selected_idx + 1) % 4;
                    }
                }
            }
            KeyCode::Char('y' | 'Y' | '1') => {
                submit_approval_decision(
                    state,
                    client,
                    target_conv,
                    &pending.id,
                    ApprovalDecisionPayload::Approve {
                        reason: None,
                        answer: None,
                        mode: None,
                    },
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                );
            }
            KeyCode::Char('p' | 'P' | '2') => {
                persist_project_permission_rule(state, &suggested_rule);
                submit_approval_decision(
                    state,
                    client,
                    target_conv,
                    &pending.id,
                    ApprovalDecisionPayload::Approve {
                        reason: None,
                        answer: None,
                        mode: None,
                    },
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                );
            }
            KeyCode::Char('a' | 'A' | '3') => {
                state.auto_approve_session = true;
                submit_approval_decision(
                    state,
                    client,
                    target_conv,
                    &pending.id,
                    ApprovalDecisionPayload::ApproveAlways { reason: None },
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                );
            }
            KeyCode::Char('n' | 'N' | '4') | KeyCode::Esc => {
                submit_approval_decision(
                    state,
                    client,
                    target_conv,
                    &pending.id,
                    ApprovalDecisionPayload::Deny { reason: None },
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                );
            }
            KeyCode::Char('f' | 'F') => {
                editor.clear();
                *intercept_mode = PromptInterceptMode::ToolDenyFeedback {
                    target_conv,
                    approval_id: pending.id,
                };
            }
            KeyCode::Enter => {
                let payload = match selected_idx {
                    0 => ApprovalDecisionPayload::Approve {
                        reason: None,
                        answer: None,
                        mode: None,
                    },
                    1 => {
                        persist_project_permission_rule(state, &suggested_rule);
                        ApprovalDecisionPayload::Approve {
                            reason: None,
                            answer: None,
                            mode: None,
                        }
                    }
                    2 => {
                        state.auto_approve_session = true;
                        ApprovalDecisionPayload::ApproveAlways { reason: None }
                    }
                    _ => ApprovalDecisionPayload::Deny { reason: None },
                };
                submit_approval_decision(
                    state,
                    client,
                    target_conv,
                    &pending.id,
                    payload,
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                );
            }
            _ => {}
        },

        InteractionKind::Question {
            choices,
            default_text,
            allow_multiple,
            min_select,
            max_select,
            allow_custom,
            selected_idx,
            checked,
            typing_custom,
            ..
        } => {
            if typing_custom || choices.is_empty() {
                if let Some(def) = default_text {
                    editor.set_text(def);
                } else {
                    editor.clear();
                }
                *intercept_mode = PromptInterceptMode::CustomQuestionAnswer {
                    target_conv,
                    approval_id: pending.id,
                };
                return KeyOutcome::Continue;
            }
            let total_rows = choices.len() + usize::from(allow_custom);
            match key.code {
                KeyCode::Up => {
                    if let Some(ref mut p) = state.pending_interaction {
                        if let InteractionKind::Question { selected_idx, .. } = &mut p.kind {
                            *selected_idx = selected_idx.saturating_sub(1);
                        }
                    }
                }
                KeyCode::Down => {
                    if let Some(ref mut p) = state.pending_interaction {
                        if let InteractionKind::Question { selected_idx, .. } = &mut p.kind {
                            if *selected_idx + 1 < total_rows {
                                *selected_idx += 1;
                            }
                        }
                    }
                }
                KeyCode::Char(' ') if allow_multiple && selected_idx < choices.len() => {
                    if let Some(ref mut p) = state.pending_interaction {
                        if let InteractionKind::Question {
                            checked,
                            max_select,
                            ..
                        } = &mut p.kind
                        {
                            if checked.contains(&selected_idx) {
                                checked.remove(&selected_idx);
                            } else if max_select.is_none_or(|max_n| checked.len() < max_n) {
                                checked.insert(selected_idx);
                            }
                        }
                    }
                }
                KeyCode::Char('c' | 'C') if allow_custom => {
                    if let Some(def) = default_text {
                        editor.set_text(def);
                    } else {
                        editor.clear();
                    }
                    *intercept_mode = PromptInterceptMode::CustomQuestionAnswer {
                        target_conv,
                        approval_id: pending.id,
                    };
                }
                KeyCode::Enter => {
                    if allow_custom && selected_idx == choices.len() {
                        if let Some(def) = default_text {
                            editor.set_text(def);
                        } else {
                            editor.clear();
                        }
                        *intercept_mode = PromptInterceptMode::CustomQuestionAnswer {
                            target_conv,
                            approval_id: pending.id,
                        };
                        return KeyOutcome::Continue;
                    }
                    let answer_val = if allow_multiple {
                        let picked: Vec<Value> = if checked.is_empty() {
                            choices
                                .get(selected_idx)
                                .cloned()
                                .into_iter()
                                .map(Value::String)
                                .collect()
                        } else {
                            checked
                                .iter()
                                .filter_map(|i| choices.get(*i).cloned())
                                .map(Value::String)
                                .collect()
                        };
                        if let Some(min_n) = min_select {
                            if picked.len() < min_n {
                                state.set_notice(format!("Select at least {min_n} option(s)"));
                                return KeyOutcome::Continue;
                            }
                        }
                        if let Some(max_n) = max_select {
                            if picked.len() > max_n {
                                state.set_notice(format!("Select at most {max_n} option(s)"));
                                return KeyOutcome::Continue;
                            }
                        }
                        Value::Array(picked)
                    } else {
                        Value::String(choices.get(selected_idx).cloned().unwrap_or_default())
                    };
                    submit_approval_decision(
                        state,
                        client,
                        target_conv,
                        &pending.id,
                        ApprovalDecisionPayload::Answer {
                            answer: answer_val,
                            mode: None,
                        },
                        active_stream_task,
                        turn_tx,
                        bg_tx,
                    );
                }
                KeyCode::Esc => {
                    submit_approval_decision(
                        state,
                        client,
                        target_conv,
                        &pending.id,
                        ApprovalDecisionPayload::Deny { reason: None },
                        active_stream_task,
                        turn_tx,
                        bg_tx,
                    );
                }
                _ => {}
            }
        }

        InteractionKind::Form {
            fields,
            focused_idx,
            ..
        } => match key.code {
            KeyCode::Esc => {
                submit_approval_decision(
                    state,
                    client,
                    target_conv,
                    &pending.id,
                    ApprovalDecisionPayload::Deny { reason: None },
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                );
            }
            KeyCode::Up | KeyCode::BackTab => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::Form {
                        focused_idx,
                        validation_error,
                        ..
                    } = &mut p.kind
                    {
                        *focused_idx = focused_idx.saturating_sub(1);
                        *validation_error = None;
                    }
                }
            }
            KeyCode::Down | KeyCode::Tab => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::Form {
                        fields,
                        focused_idx,
                        validation_error,
                        ..
                    } = &mut p.kind
                    {
                        if *focused_idx + 1 < fields.len() {
                            *focused_idx += 1;
                        }
                        *validation_error = None;
                    }
                }
            }
            KeyCode::Char('s' | 'S') if ctrl => match build_typed_form_answer(&fields) {
                Ok(obj) => submit_approval_decision(
                    state,
                    client,
                    target_conv,
                    &pending.id,
                    ApprovalDecisionPayload::Answer {
                        answer: obj,
                        mode: None,
                    },
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                ),
                Err(err) => {
                    if let Some(ref mut p) = state.pending_interaction {
                        if let InteractionKind::Form {
                            validation_error, ..
                        } = &mut p.kind
                        {
                            *validation_error = Some(err);
                        }
                    }
                }
            },
            KeyCode::Enter => {
                if focused_idx + 1 < fields.len() {
                    if let Some(ref mut p) = state.pending_interaction {
                        if let InteractionKind::Form { focused_idx, .. } = &mut p.kind {
                            *focused_idx += 1;
                        }
                    }
                } else {
                    match build_typed_form_answer(&fields) {
                        Ok(obj) => submit_approval_decision(
                            state,
                            client,
                            target_conv,
                            &pending.id,
                            ApprovalDecisionPayload::Answer {
                                answer: obj,
                                mode: None,
                            },
                            active_stream_task,
                            turn_tx,
                            bg_tx,
                        ),
                        Err(err) => {
                            if let Some(ref mut p) = state.pending_interaction {
                                if let InteractionKind::Form {
                                    validation_error, ..
                                } = &mut p.kind
                                {
                                    *validation_error = Some(err);
                                }
                            }
                        }
                    }
                }
            }
            KeyCode::Left | KeyCode::Right => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::Form {
                        fields,
                        focused_idx,
                        ..
                    } = &mut p.kind
                    {
                        if let Some(f) = fields.get_mut(*focused_idx) {
                            let kind = f.spec.normalized_kind().to_lowercase();
                            if matches!(kind.as_str(), "boolean" | "checkbox" | "switch") {
                                f.bool_value = !f.bool_value;
                            } else if !f.spec.options.is_empty() {
                                if key.code == KeyCode::Left {
                                    f.selected_opt = f.selected_opt.saturating_sub(1);
                                } else if f.selected_opt + 1 < f.spec.options.len() {
                                    f.selected_opt += 1;
                                }
                            }
                        }
                    }
                }
            }
            KeyCode::Backspace => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::Form {
                        fields,
                        focused_idx,
                        validation_error,
                        ..
                    } = &mut p.kind
                    {
                        if let Some(f) = fields.get_mut(*focused_idx) {
                            f.text_value.pop();
                        }
                        *validation_error = None;
                    }
                }
            }
            KeyCode::Char(c) if !ctrl => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::Form {
                        fields,
                        focused_idx,
                        validation_error,
                        ..
                    } = &mut p.kind
                    {
                        if let Some(f) = fields.get_mut(*focused_idx) {
                            let kind = f.spec.normalized_kind().to_lowercase();
                            if matches!(kind.as_str(), "boolean" | "checkbox" | "switch")
                                && c == ' '
                            {
                                f.bool_value = !f.bool_value;
                            } else if kind == "multiselect" && c == ' ' {
                                let idx = f.selected_opt;
                                if !f.multi_checked.remove(&idx) {
                                    f.multi_checked.insert(idx);
                                }
                            } else if !c.is_control() {
                                f.text_value.push(c);
                            }
                        }
                        *validation_error = None;
                    }
                }
            }
            _ => {}
        },

        InteractionKind::Secret {
            help_url,
            masked_input,
            ..
        } => match key.code {
            KeyCode::Esc => {
                submit_approval_decision(
                    state,
                    client,
                    target_conv,
                    &pending.id,
                    ApprovalDecisionPayload::Deny { reason: None },
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                );
            }
            KeyCode::Char('o' | 'O') if ctrl => {
                if let Some(ref url) = help_url {
                    let _ = open_url_in_browser(url);
                }
            }
            KeyCode::Char('u' | 'U') if ctrl => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::Secret { masked_input, .. } = &mut p.kind {
                        masked_input.clear();
                    }
                }
            }
            KeyCode::Backspace => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::Secret { masked_input, .. } = &mut p.kind {
                        masked_input.pop();
                    }
                }
            }
            KeyCode::Enter => {
                let secret = masked_input.trim().to_string();
                if secret.is_empty() {
                    state.set_notice("Secret cannot be empty (Esc to cancel)");
                } else {
                    submit_approval_decision(
                        state,
                        client,
                        target_conv,
                        &pending.id,
                        ApprovalDecisionPayload::Secret { secret },
                        active_stream_task,
                        turn_tx,
                        bg_tx,
                    );
                }
            }
            KeyCode::Char(c) if !ctrl && !c.is_control() => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::Secret { masked_input, .. } = &mut p.kind {
                        masked_input.push(c);
                    }
                }
            }
            _ => {}
        },

        InteractionKind::Connector {
            connector_id,
            selected_action,
            ..
        } => match key.code {
            KeyCode::Left | KeyCode::Up => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::Connector {
                        selected_action, ..
                    } = &mut p.kind
                    {
                        *selected_action = selected_action.saturating_sub(1);
                    }
                }
            }
            KeyCode::Right | KeyCode::Down | KeyCode::Tab => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::Connector {
                        selected_action, ..
                    } = &mut p.kind
                    {
                        *selected_action = (*selected_action + 1) % 3;
                    }
                }
            }
            KeyCode::Char('o' | 'O' | '1') => {
                spawn_connector_browser_oauth(
                    client.clone(),
                    state.agent.clone(),
                    connector_id,
                    Some((target_conv, pending.id)),
                    bg_tx.clone(),
                );
                state.set_notice("Opened browser for OAuth authorization...");
            }
            KeyCode::Char('g' | 'G') => {
                if let Some(gh_tok) = read_local_gh_cli_token() {
                    let c = client.clone();
                    let agent = state.agent.clone();
                    let tx = bg_tx.clone();
                    let resume = Some((target_conv, pending.id));
                    tokio::spawn(async move {
                        match c
                            .deposit_connector_token(&agent, &connector_id, &gh_tok)
                            .await
                        {
                            Ok(_) => {
                                let _ = tx.send(BgEvent::ConnectorFlowCompleted {
                                    connector_id,
                                    resume_approval: resume,
                                });
                            }
                            Err(e) => {
                                let _ = tx.send(BgEvent::Notice(format!("gh token failed: {e}")));
                            }
                        }
                    });
                } else {
                    state.set_notice("Local `gh` CLI is not signed in");
                }
            }
            KeyCode::Char('t' | 'T' | '2') => {
                editor.clear();
                *intercept_mode = PromptInterceptMode::ConnectorTokenInput {
                    connector_id,
                    resume_approval: Some((target_conv, pending.id)),
                };
            }
            KeyCode::Esc | KeyCode::Char('n' | 'N' | '3') => {
                submit_approval_decision(
                    state,
                    client,
                    target_conv,
                    &pending.id,
                    ApprovalDecisionPayload::Deny { reason: None },
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                );
            }
            KeyCode::Enter => match selected_action {
                0 => {
                    spawn_connector_browser_oauth(
                        client.clone(),
                        state.agent.clone(),
                        connector_id,
                        Some((target_conv, pending.id)),
                        bg_tx.clone(),
                    );
                    state.set_notice("Opened browser for OAuth authorization...");
                }
                1 => {
                    editor.clear();
                    *intercept_mode = PromptInterceptMode::ConnectorTokenInput {
                        connector_id,
                        resume_approval: Some((target_conv, pending.id)),
                    };
                }
                _ => {
                    submit_approval_decision(
                        state,
                        client,
                        target_conv,
                        &pending.id,
                        ApprovalDecisionPayload::Deny { reason: None },
                        active_stream_task,
                        turn_tx,
                        bg_tx,
                    );
                }
            },
            _ => {}
        },

        InteractionKind::PlanReview {
            markdown,
            selected_action,
            ..
        } => match key.code {
            KeyCode::Up => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::PlanReview { scroll_offset, .. } = &mut p.kind {
                        *scroll_offset = scroll_offset.saturating_sub(2);
                    }
                }
            }
            KeyCode::Down => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::PlanReview { scroll_offset, .. } = &mut p.kind {
                        *scroll_offset += 2;
                    }
                }
            }
            KeyCode::PageUp => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::PlanReview { scroll_offset, .. } = &mut p.kind {
                        *scroll_offset = scroll_offset.saturating_sub(8);
                    }
                }
            }
            KeyCode::PageDown => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::PlanReview { scroll_offset, .. } = &mut p.kind {
                        *scroll_offset += 8;
                    }
                }
            }
            KeyCode::Left => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::PlanReview {
                        selected_action, ..
                    } = &mut p.kind
                    {
                        *selected_action = selected_action.saturating_sub(1);
                    }
                }
            }
            KeyCode::Right | KeyCode::Tab => {
                if let Some(ref mut p) = state.pending_interaction {
                    if let InteractionKind::PlanReview {
                        selected_action, ..
                    } = &mut p.kind
                    {
                        *selected_action = (*selected_action + 1) % 3;
                    }
                }
            }
            KeyCode::Char('1' | 'y' | 'Y') => {
                approve_plan_and_switch_build(
                    state,
                    client,
                    target_conv,
                    &pending.id,
                    None,
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                );
            }
            KeyCode::Char('e' | 'E' | '2') => {
                if let Some(edited) =
                    edit_content_in_external_editor("plan.md", &markdown, terminal, guard)
                {
                    approve_plan_and_switch_build(
                        state,
                        client,
                        target_conv,
                        &pending.id,
                        Some(edited),
                        active_stream_task,
                        turn_tx,
                        bg_tx,
                    );
                }
                return KeyOutcome::SuspendEditorFinished;
            }
            KeyCode::Char('r' | 'R' | '3') => {
                editor.clear();
                *intercept_mode = PromptInterceptMode::PlanRevisionFeedback {
                    target_conv,
                    approval_id: pending.id,
                };
            }
            KeyCode::Enter => match selected_action {
                0 => {
                    approve_plan_and_switch_build(
                        state,
                        client,
                        target_conv,
                        &pending.id,
                        None,
                        active_stream_task,
                        turn_tx,
                        bg_tx,
                    );
                }
                1 => {
                    if let Some(edited) =
                        edit_content_in_external_editor("plan.md", &markdown, terminal, guard)
                    {
                        approve_plan_and_switch_build(
                            state,
                            client,
                            target_conv,
                            &pending.id,
                            Some(edited),
                            active_stream_task,
                            turn_tx,
                            bg_tx,
                        );
                    }
                    return KeyOutcome::SuspendEditorFinished;
                }
                _ => {
                    editor.clear();
                    *intercept_mode = PromptInterceptMode::PlanRevisionFeedback {
                        target_conv,
                        approval_id: pending.id,
                    };
                }
            },
            _ => {}
        },

        InteractionKind::ModeSwitch { .. } => {
            if key.code == KeyCode::Esc {
                let id = pending.id;
                state.pending_interaction = None;
                let cid = target_conv.or_else(|| state.conversation_id.clone());
                if let Some(conv_id) = cid {
                    let c = client.clone();
                    tokio::spawn(async move {
                        let _ = c
                            .decide_approval_non_streaming(
                                &conv_id,
                                &id,
                                ApprovalDecisionPayload::Deny {
                                    reason: Some("Mode switch cancelled by user".into()),
                                },
                            )
                            .await;
                    });
                }
                state.set_notice("Automatic mode switch cancelled");
            }
        }
    }

    KeyOutcome::Continue
}

#[allow(clippy::too_many_arguments)]
fn handle_drawer_key(
    key: KeyEvent,
    state: &mut AppState,
    editor: &mut ComposerEditor,
    intercept_mode: &mut PromptInterceptMode,
    client: &mut TideHttpClient,
    active_stream_task: &mut Option<JoinHandle<()>>,
    turn_tx: &mpsc::UnboundedSender<TideSseEnvelope>,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
    terminal: &mut Terminal<CrosstermBackend<io::Stdout>>,
    guard: &mut Option<TerminalGuard>,
) -> KeyOutcome {
    let Some(drawer) = state.active_drawer.clone() else {
        return KeyOutcome::Continue;
    };
    let ctrl = key.modifiers.contains(KeyModifiers::CONTROL);

    match drawer {
        ActiveDrawer::ControlCenter { tab, selected } => {
            if matches!(key.code, KeyCode::Esc | KeyCode::Char('q')) {
                state.active_drawer = None;
                return KeyOutcome::Continue;
            }
            match key.code {
                KeyCode::Tab | KeyCode::Right if !matches!(key.code, KeyCode::Right if tab == 1) => {
                    state.active_drawer = Some(ActiveDrawer::ControlCenter {
                        tab: (tab + 1) % 4,
                        selected: 0,
                    });
                    return KeyOutcome::Continue;
                }
                KeyCode::BackTab => {
                    state.active_drawer = Some(ActiveDrawer::ControlCenter {
                        tab: (tab + 3) % 4,
                        selected: 0,
                    });
                    return KeyOutcome::Continue;
                }
                KeyCode::Left if tab != 1 => {
                    state.active_drawer = Some(ActiveDrawer::ControlCenter {
                        tab: (tab + 3) % 4,
                        selected: 0,
                    });
                    return KeyOutcome::Continue;
                }
                KeyCode::Char('1') => {
                    state.active_drawer = Some(ActiveDrawer::ControlCenter {
                        tab: 0,
                        selected: 0,
                    });
                    return KeyOutcome::Continue;
                }
                KeyCode::Char('2') => {
                    state.active_drawer = Some(ActiveDrawer::ControlCenter {
                        tab: 1,
                        selected: 0,
                    });
                    return KeyOutcome::Continue;
                }
                KeyCode::Char('3') => {
                    state.active_drawer = Some(ActiveDrawer::ControlCenter {
                        tab: 2,
                        selected: 0,
                    });
                    return KeyOutcome::Continue;
                }
                KeyCode::Char('4') => {
                    state.active_drawer = Some(ActiveDrawer::ControlCenter {
                        tab: 3,
                        selected: 0,
                    });
                    return KeyOutcome::Continue;
                }
                _ => {}
            }

            let max_items = match tab {
                0 => 7usize,
                1 => 6usize,
                2 => state.available_modes().len() + 1 + state.permission_rules.len(),
                _ => 1usize,
            };

            match key.code {
                KeyCode::Up => {
                    let next = if selected == 0 {
                        max_items.saturating_sub(1)
                    } else {
                        selected - 1
                    };
                    state.active_drawer = Some(ActiveDrawer::ControlCenter {
                        tab,
                        selected: next,
                    });
                }
                KeyCode::Down => {
                    let next = if max_items == 0 {
                        0
                    } else {
                        (selected + 1) % max_items
                    };
                    state.active_drawer = Some(ActiveDrawer::ControlCenter {
                        tab,
                        selected: next,
                    });
                }
                KeyCode::Enter | KeyCode::Char(' ') | KeyCode::Left | KeyCode::Right => match tab {
                    0 => {
                        if matches!(key.code, KeyCode::Enter | KeyCode::Char(' ')) {
                            match selected {
                                0 => {
                                    open_account_drawer(state, client, bg_tx);
                                }
                                1 => {
                                    open_models_drawer(state, client, bg_tx);
                                }
                                2 => {
                                    state.active_drawer = Some(ActiveDrawer::ControlCenter {
                                        tab: 2,
                                        selected: 0,
                                    });
                                }
                                3 => {
                                    open_connectors_drawer(state, client, bg_tx, None);
                                }
                                4 => {
                                    let idx = state
                                        .available_agents
                                        .iter()
                                        .position(|a| a.id == state.agent)
                                        .unwrap_or(0);
                                    state.active_drawer = Some(ActiveDrawer::Apps {
                                        selected: idx,
                                        action_idx: 0,
                                        install_path_input: None,
                                    });
                                }
                                5 => {
                                    open_secrets_drawer(state, client, bg_tx);
                                }
                                _ => {
                                    state.active_drawer = Some(ActiveDrawer::ControlCenter {
                                        tab: 1,
                                        selected: 0,
                                    });
                                }
                            }
                        }
                    }
                    1 => match selected {
                        0 => cycle_reasoning_effort(state, client),
                        1 => {
                            let cur = state.show_work_enabled();
                            state.show_work_override = Some(!cur);
                            state.set_notice(format!(
                                "Show agent work: {}",
                                if !cur { "ON" } else { "OFF" }
                            ));
                        }
                        2 => {
                            state.expand_steps = !state.expand_steps;
                            state.set_notice(format!(
                                "Expand step details: {}",
                                if state.expand_steps { "ON" } else { "OFF" }
                            ));
                        }
                        3 => {
                            state.auto_approve_session = !state.auto_approve_session;
                            state.set_notice(format!(
                                "Session auto-approve tools: {}",
                                if state.auto_approve_session {
                                    "ON"
                                } else {
                                    "OFF"
                                }
                            ));
                        }
                        4 => {
                            if let Some(lbl) = state.cycle_mode() {
                                patch_active_mode(state, client);
                                state.set_notice(format!("Mode switched to {lbl}"));
                            }
                        }
                        _ => {
                            if matches!(key.code, KeyCode::Enter | KeyCode::Char(' ')) {
                                open_models_drawer(state, client, bg_tx);
                            }
                        }
                    },
                    2 => {
                        if matches!(key.code, KeyCode::Enter | KeyCode::Char(' ')) {
                            let modes = state.available_modes();
                            if selected < modes.len() {
                                let chosen = &modes[selected];
                                state.mode = chosen.id.clone();
                                patch_active_mode(state, client);
                                let lbl = chosen.label.clone().unwrap_or_else(|| chosen.id.clone());
                                state.set_notice(format!("Mode switched to {lbl}"));
                            } else if selected == modes.len() {
                                state.auto_approve_session = !state.auto_approve_session;
                                state.set_notice(format!(
                                    "Session auto-approve tools: {}",
                                    if state.auto_approve_session {
                                        "ON"
                                    } else {
                                        "OFF"
                                    }
                                ));
                            } else {
                                let rule_idx = selected - (modes.len() + 1);
                                remove_saved_permission_rule(state, rule_idx);
                            }
                        }
                    }
                    _ => {}
                },
                _ => {}
            }
        }

        ActiveDrawer::Account {
            selected_action,
            inline_form,
        } => {
            if let Some(form) = inline_form {
                match form {
                    AccountInlineForm::NzelaApiKey { mut masked_key } => match key.code {
                        KeyCode::Esc => {
                            state.active_drawer = Some(ActiveDrawer::Account {
                                selected_action,
                                inline_form: None,
                            });
                        }
                        KeyCode::Char('u' | 'U') if ctrl => {
                            masked_key.clear();
                            state.active_drawer = Some(ActiveDrawer::Account {
                                selected_action,
                                inline_form: Some(AccountInlineForm::NzelaApiKey { masked_key }),
                            });
                        }
                        KeyCode::Backspace => {
                            masked_key.pop();
                            state.active_drawer = Some(ActiveDrawer::Account {
                                selected_action,
                                inline_form: Some(AccountInlineForm::NzelaApiKey { masked_key }),
                            });
                        }
                        KeyCode::Enter => {
                            let clean_key = masked_key.trim().to_string();
                            if clean_key.is_empty() {
                                state.set_notice("API key cannot be empty (Esc to cancel)");
                            } else {
                                let c = client.clone();
                                let (local_uid, _, _) = local_developer_identity();
                                let uid = state
                                    .me
                                    .as_ref()
                                    .and_then(|m| m.user.as_ref())
                                    .map(|u| u.id.clone())
                                    .unwrap_or(local_uid);
                                let tx = bg_tx.clone();
                                state.active_drawer = Some(ActiveDrawer::Account {
                                    selected_action,
                                    inline_form: None,
                                });
                                tokio::spawn(async move {
                                    match c
                                        .put_account_session(
                                            &uid,
                                            None,
                                            Some(&clean_key),
                                            None,
                                            None,
                                        )
                                        .await
                                    {
                                        Ok(_) => {
                                            let _ = tx.send(BgEvent::Notice(format!(
                                                "Linked Nzela API key on account `{uid}`"
                                            )));
                                            spawn_load_usage(c, tx);
                                        }
                                        Err(e) => {
                                            let _ = tx.send(BgEvent::Notice(format!(
                                                "API key error: {e}"
                                            )));
                                        }
                                    }
                                });
                            }
                        }
                        KeyCode::Char(c) if !ctrl && !c.is_control() => {
                            masked_key.push(c);
                            state.active_drawer = Some(ActiveDrawer::Account {
                                selected_action,
                                inline_form: Some(AccountInlineForm::NzelaApiKey { masked_key }),
                            });
                        }
                        _ => {}
                    },
                    AccountInlineForm::CustomEndpoint {
                        mut focused_field,
                        mut base_url,
                        mut masked_token,
                    } => match key.code {
                        KeyCode::Esc => {
                            state.active_drawer = Some(ActiveDrawer::Account {
                                selected_action,
                                inline_form: None,
                            });
                        }
                        KeyCode::Tab | KeyCode::Down | KeyCode::Up => {
                            focused_field = (focused_field + 1) % 2;
                            state.active_drawer = Some(ActiveDrawer::Account {
                                selected_action,
                                inline_form: Some(AccountInlineForm::CustomEndpoint {
                                    focused_field,
                                    base_url,
                                    masked_token,
                                }),
                            });
                        }
                        KeyCode::Char('u' | 'U') if ctrl => {
                            if focused_field == 0 {
                                base_url.clear();
                            } else {
                                masked_token.clear();
                            }
                            state.active_drawer = Some(ActiveDrawer::Account {
                                selected_action,
                                inline_form: Some(AccountInlineForm::CustomEndpoint {
                                    focused_field,
                                    base_url,
                                    masked_token,
                                }),
                            });
                        }
                        KeyCode::Backspace => {
                            if focused_field == 0 {
                                base_url.pop();
                            } else {
                                masked_token.pop();
                            }
                            state.active_drawer = Some(ActiveDrawer::Account {
                                selected_action,
                                inline_form: Some(AccountInlineForm::CustomEndpoint {
                                    focused_field,
                                    base_url,
                                    masked_token,
                                }),
                            });
                        }
                        KeyCode::Enter => {
                            if focused_field == 0 && masked_token.is_empty() {
                                focused_field = 1;
                                state.active_drawer = Some(ActiveDrawer::Account {
                                    selected_action,
                                    inline_form: Some(AccountInlineForm::CustomEndpoint {
                                        focused_field,
                                        base_url,
                                        masked_token,
                                    }),
                                });
                            } else {
                                let url = if base_url.trim().is_empty() {
                                    state.base_url.clone()
                                } else {
                                    normalize_base_url(base_url.trim())
                                };
                                let mut stored = load_stored_auth();
                                stored.base_url = Some(url.clone());
                                if !masked_token.trim().is_empty() {
                                    stored.token = Some(masked_token.trim().to_string());
                                }
                                let _ = save_stored_auth(&stored);
                                state.base_url = url.clone();
                                client.set_auth(url, stored.token.clone());
                                state.active_drawer = Some(ActiveDrawer::Account {
                                    selected_action,
                                    inline_form: None,
                                });
                                spawn_bootstrap(
                                    client.clone(),
                                    state.base_url.clone(),
                                    state.agent.clone(),
                                    state.workdir.clone(),
                                    bg_tx.clone(),
                                );
                                state.set_notice("Saved endpoint & reconnecting...");
                            }
                        }
                        KeyCode::Char(c) if !ctrl && !c.is_control() => {
                            if focused_field == 0 {
                                base_url.push(c);
                            } else {
                                masked_token.push(c);
                            }
                            state.active_drawer = Some(ActiveDrawer::Account {
                                selected_action,
                                inline_form: Some(AccountInlineForm::CustomEndpoint {
                                    focused_field,
                                    base_url,
                                    masked_token,
                                }),
                            });
                        }
                        _ => {}
                    },
                }
                return KeyOutcome::Continue;
            }

            let action_count = 6usize;
            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
                KeyCode::Up => {
                    let next = if selected_action == 0 {
                        action_count - 1
                    } else {
                        selected_action - 1
                    };
                    state.active_drawer = Some(ActiveDrawer::Account {
                        selected_action: next,
                        inline_form: None,
                    });
                }
                KeyCode::Down | KeyCode::Tab => {
                    state.active_drawer = Some(ActiveDrawer::Account {
                        selected_action: (selected_action + 1) % action_count,
                        inline_form: None,
                    });
                }
                KeyCode::Char('r' | 'R') => {
                    spawn_load_usage(client.clone(), bg_tx.clone());
                    state.set_notice("Refreshing account & quota usage...");
                }
                KeyCode::Enter | KeyCode::Char(' ') => match selected_action {
                    0 => {
                        trigger_browser_nzela_login(state, client, bg_tx);
                    }
                    1 => {
                        state.active_drawer = Some(ActiveDrawer::Account {
                            selected_action,
                            inline_form: Some(AccountInlineForm::NzelaApiKey {
                                masked_key: String::new(),
                            }),
                        });
                    }
                    2 => {
                        let _ = open_url_in_browser("https://console.nzela.dev");
                        state.set_notice("Opened https://console.nzela.dev in browser");
                    }
                    3 => {
                        state.active_drawer = Some(ActiveDrawer::Account {
                            selected_action,
                            inline_form: Some(AccountInlineForm::CustomEndpoint {
                                focused_field: 0,
                                base_url: state.base_url.clone(),
                                masked_token: String::new(),
                            }),
                        });
                    }
                    4 => {
                        spawn_load_usage(client.clone(), bg_tx.clone());
                        state.set_notice("Refreshing account & quota usage...");
                    }
                    _ => {
                        let (local_uid, _, _) = local_developer_identity();
                        let uid = state
                            .me
                            .as_ref()
                            .and_then(|m| m.user.as_ref())
                            .map(|u| u.id.clone())
                            .unwrap_or(local_uid);
                        let c = client.clone();
                        let tx = bg_tx.clone();
                        let _ = clear_stored_auth();
                        state.user_label = None;
                        tokio::spawn(async move {
                            let _ = c.delete_account_session(&uid).await;
                            let _ = tx.send(BgEvent::Notice("Signed out of Nzela session".into()));
                        });
                    }
                },
                _ => {}
            }
        }

        ActiveDrawer::Apps {
            selected,
            action_idx,
            install_path_input,
        } => {
            if let Some(mut path_buf) = install_path_input {
                match key.code {
                    KeyCode::Esc => {
                        state.active_drawer = Some(ActiveDrawer::Apps {
                            selected,
                            action_idx,
                            install_path_input: None,
                        });
                    }
                    KeyCode::Backspace => {
                        path_buf.pop();
                        state.active_drawer = Some(ActiveDrawer::Apps {
                            selected,
                            action_idx,
                            install_path_input: Some(path_buf),
                        });
                    }
                    KeyCode::Char('u' | 'U') if ctrl => {
                        path_buf.clear();
                        state.active_drawer = Some(ActiveDrawer::Apps {
                            selected,
                            action_idx,
                            install_path_input: Some(path_buf),
                        });
                    }
                    KeyCode::Enter => {
                        let raw = path_buf.trim().to_string();
                        if !raw.is_empty() {
                            let candidate = if Path::new(&raw).is_absolute() {
                                PathBuf::from(&raw)
                            } else {
                                Path::new(&state.workdir).join(&raw)
                            };
                            if let Some((app_dir, yaml_file)) = resolve_app_yaml_target(&candidate)
                            {
                                let c = client.clone();
                                let wd = state.workdir.clone();
                                let bu = state.base_url.clone();
                                let tx = bg_tx.clone();
                                state.active_drawer = Some(ActiveDrawer::Apps {
                                    selected,
                                    action_idx: 0,
                                    install_path_input: None,
                                });
                                tokio::spawn(async move {
                                    let src = app_dir.to_string_lossy().to_string();
                                    match c.install_daemon_app(&src).await {
                                        Ok(rec) => {
                                            if !rec.app_id.is_empty() {
                                                let _ = refresh_managed_project_key(
                                                    Path::new(&wd),
                                                    &[&rec.app_id],
                                                    false,
                                                );
                                            }
                                            let _ = tx.send(BgEvent::Notice(format!(
                                                "Installed app `{}`",
                                                rec.app_id
                                            )));
                                            spawn_bootstrap(c, bu, rec.app_id, wd, tx);
                                        }
                                        Err(e) => {
                                            let parsed = parse_app_id_from_yaml(&yaml_file)
                                                .map(|(id, _)| id);
                                            if let Some(pid) = parsed {
                                                if c.reload_daemon_app(&pid).await.is_ok() {
                                                    let _ = tx.send(BgEvent::Notice(format!(
                                                        "Reloaded existing app `{pid}`"
                                                    )));
                                                    spawn_bootstrap(c, bu, pid, wd, tx);
                                                    return;
                                                }
                                            }
                                            let _ = tx.send(BgEvent::Notice(format!(
                                                "Install failed: {e}"
                                            )));
                                        }
                                    }
                                });
                            } else {
                                state.set_notice(format!(
                                    "No app.yaml found at {}",
                                    candidate.display()
                                ));
                            }
                        }
                    }
                    KeyCode::Char(c) if !ctrl && !c.is_control() => {
                        path_buf.push(c);
                        state.active_drawer = Some(ActiveDrawer::Apps {
                            selected,
                            action_idx,
                            install_path_input: Some(path_buf),
                        });
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }

            let num_actions = 4usize; // 0=Switch, 1=Reload, 2=Secrets, 3=+Install
            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Apps {
                        selected: selected.saturating_sub(1),
                        action_idx,
                        install_path_input: None,
                    });
                }
                KeyCode::Down => {
                    if selected + 1 < state.available_agents.len() {
                        state.active_drawer = Some(ActiveDrawer::Apps {
                            selected: selected + 1,
                            action_idx,
                            install_path_input: None,
                        });
                    }
                }
                KeyCode::Left => {
                    state.active_drawer = Some(ActiveDrawer::Apps {
                        selected,
                        action_idx: if action_idx == 0 {
                            num_actions - 1
                        } else {
                            action_idx - 1
                        },
                        install_path_input: None,
                    });
                }
                KeyCode::Right | KeyCode::Tab => {
                    state.active_drawer = Some(ActiveDrawer::Apps {
                        selected,
                        action_idx: (action_idx + 1) % num_actions,
                        install_path_input: None,
                    });
                }
                KeyCode::Char('r' | 'R') => {
                    trigger_hot_reload_current_app(state, client, bg_tx);
                }
                KeyCode::Char('s' | 'S') => {
                    open_secrets_drawer(state, client, bg_tx);
                }
                KeyCode::Char('i' | 'I' | 'n' | 'N') => {
                    state.active_drawer = Some(ActiveDrawer::Apps {
                        selected,
                        action_idx: 3,
                        install_path_input: Some(String::new()),
                    });
                }
                KeyCode::Enter => match action_idx {
                    0 => {
                        if let Some(chosen) = state.available_agents.get(selected).cloned() {
                            if let Some(t) = active_stream_task.take() {
                                t.abort();
                            }
                            state.agent = chosen.id.clone();
                            state.agent_info = Some(chosen);
                            state.sync_mode_and_model_from_manifest();
                            state.unread_conversations = load_persisted_unread(&state.agent);
                            state.reset_conversation();
                            state.active_drawer = None;
                            spawn_bootstrap(
                                client.clone(),
                                state.base_url.clone(),
                                state.agent.clone(),
                                state.workdir.clone(),
                                bg_tx.clone(),
                            );
                            state.set_notice(format!(
                                "Switched application to {}",
                                state.app_display_name()
                            ));
                        }
                    }
                    1 => trigger_hot_reload_current_app(state, client, bg_tx),
                    2 => open_secrets_drawer(state, client, bg_tx),
                    _ => {
                        state.active_drawer = Some(ActiveDrawer::Apps {
                            selected,
                            action_idx: 3,
                            install_path_input: Some(String::new()),
                        });
                    }
                },
                _ => {}
            }
        }

        ActiveDrawer::Secrets { selected, editing } => {
            if let Some((mut field, mut k_name, mut v_val)) = editing {
                match key.code {
                    KeyCode::Esc => {
                        state.active_drawer = Some(ActiveDrawer::Secrets {
                            selected,
                            editing: None,
                        });
                    }
                    KeyCode::Tab | KeyCode::Up | KeyCode::Down => {
                        field = (field + 1) % 2;
                        state.active_drawer = Some(ActiveDrawer::Secrets {
                            selected,
                            editing: Some((field, k_name, v_val)),
                        });
                    }
                    KeyCode::Char('u' | 'U') if ctrl => {
                        if field == 0 {
                            k_name.clear();
                        } else {
                            v_val.clear();
                        }
                        state.active_drawer = Some(ActiveDrawer::Secrets {
                            selected,
                            editing: Some((field, k_name, v_val)),
                        });
                    }
                    KeyCode::Backspace => {
                        if field == 0 {
                            k_name.pop();
                        } else {
                            v_val.pop();
                        }
                        state.active_drawer = Some(ActiveDrawer::Secrets {
                            selected,
                            editing: Some((field, k_name, v_val)),
                        });
                    }
                    KeyCode::Enter => {
                        if field == 0 && v_val.is_empty() {
                            state.active_drawer = Some(ActiveDrawer::Secrets {
                                selected,
                                editing: Some((1, k_name, v_val)),
                            });
                        } else if !k_name.trim().is_empty() && !v_val.trim().is_empty() {
                            let clean_k = k_name.trim().to_string();
                            let clean_v = v_val.trim().to_string();
                            let c = client.clone();
                            let ag = state.agent.clone();
                            let tx = bg_tx.clone();
                            state.active_drawer = Some(ActiveDrawer::Secrets {
                                selected,
                                editing: None,
                            });
                            tokio::spawn(async move {
                                match c.set_app_secret(&ag, &clean_k, &clean_v).await {
                                    Ok(()) => {
                                        let _ = c.reload_daemon_app(&ag).await;
                                        if let Ok(map) = c.list_app_secrets(&ag).await {
                                            let _ = tx.send(BgEvent::AppSecretsLoaded(map));
                                        }
                                        let _ = tx.send(BgEvent::Notice(format!(
                                            "Saved sealed secret `{clean_k}`"
                                        )));
                                    }
                                    Err(e) => {
                                        let _ = tx.send(BgEvent::Notice(format!(
                                            "Secret save failed: {e}"
                                        )));
                                    }
                                }
                            });
                        } else {
                            state.set_notice("Both secret name and value are required");
                        }
                    }
                    KeyCode::Char(c) if !ctrl && !c.is_control() => {
                        if field == 0 {
                            k_name.push(c);
                        } else {
                            v_val.push(c);
                        }
                        state.active_drawer = Some(ActiveDrawer::Secrets {
                            selected,
                            editing: Some((field, k_name, v_val)),
                        });
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }

            let keys: Vec<String> = state.app_secrets.keys().cloned().collect();
            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Secrets {
                        selected: selected.saturating_sub(1),
                        editing: None,
                    });
                }
                KeyCode::Down => {
                    if selected + 1 < keys.len() {
                        state.active_drawer = Some(ActiveDrawer::Secrets {
                            selected: selected + 1,
                            editing: None,
                        });
                    }
                }
                KeyCode::Char('n' | 'N') => {
                    state.active_drawer = Some(ActiveDrawer::Secrets {
                        selected,
                        editing: Some((0, String::new(), String::new())),
                    });
                }
                KeyCode::Enter | KeyCode::Char('e' | 'E') => {
                    if let Some(k) = keys.get(selected) {
                        state.active_drawer = Some(ActiveDrawer::Secrets {
                            selected,
                            editing: Some((1, k.clone(), String::new())),
                        });
                    } else {
                        state.active_drawer = Some(ActiveDrawer::Secrets {
                            selected,
                            editing: Some((0, String::new(), String::new())),
                        });
                    }
                }
                KeyCode::Char('d' | 'D') => {
                    if let Some(k) = keys.get(selected).cloned() {
                        state.app_secrets.remove(&k);
                        let c = client.clone();
                        let ag = state.agent.clone();
                        let tx = bg_tx.clone();
                        tokio::spawn(async move {
                            let _ = c.delete_app_secret(&ag, &k).await;
                            let _ = tx.send(BgEvent::Notice(format!("Deleted secret `{k}`")));
                        });
                        state.active_drawer = Some(ActiveDrawer::Secrets {
                            selected: selected.min(state.app_secrets.len().saturating_sub(1)),
                            editing: None,
                        });
                    }
                }
                _ => {}
            }
        }

        ActiveDrawer::Models {
            selected,
            provider_tab,
            mut query,
        } => {
            let filtered = filtered_model_list_by_tab(state, provider_tab, &query);
            match key.code {
                KeyCode::Esc => {
                    if !query.is_empty() {
                        query.clear();
                        state.active_drawer = Some(ActiveDrawer::Models {
                            selected: 0,
                            provider_tab,
                            query,
                        });
                    } else {
                        state.active_drawer = None;
                    }
                }
                KeyCode::Tab => {
                    state.active_drawer = Some(ActiveDrawer::Models {
                        selected: 0,
                        provider_tab: (provider_tab + 1) % MODEL_PROVIDER_TABS.len(),
                        query,
                    });
                }
                KeyCode::BackTab => {
                    state.active_drawer = Some(ActiveDrawer::Models {
                        selected: 0,
                        provider_tab: (provider_tab + MODEL_PROVIDER_TABS.len() - 1)
                            % MODEL_PROVIDER_TABS.len(),
                        query,
                    });
                }
                KeyCode::Left | KeyCode::Right => {
                    cycle_reasoning_effort(state, client);
                }
                KeyCode::Up => {
                    let next = if selected == 0 {
                        filtered.len().saturating_sub(1)
                    } else {
                        selected - 1
                    };
                    state.active_drawer = Some(ActiveDrawer::Models {
                        selected: next,
                        provider_tab,
                        query,
                    });
                }
                KeyCode::Down => {
                    let next = if filtered.is_empty() {
                        0
                    } else {
                        (selected + 1) % filtered.len()
                    };
                    state.active_drawer = Some(ActiveDrawer::Models {
                        selected: next,
                        provider_tab,
                        query,
                    });
                }
                KeyCode::PageUp => {
                    state.active_drawer = Some(ActiveDrawer::Models {
                        selected: selected.saturating_sub(8),
                        provider_tab,
                        query,
                    });
                }
                KeyCode::PageDown => {
                    state.active_drawer = Some(ActiveDrawer::Models {
                        selected: (selected + 8).min(filtered.len().saturating_sub(1)),
                        provider_tab,
                        query,
                    });
                }
                KeyCode::Char('u' | 'U') if ctrl => {
                    query.clear();
                    state.active_drawer = Some(ActiveDrawer::Models {
                        selected: 0,
                        provider_tab,
                        query,
                    });
                }
                KeyCode::Backspace => {
                    query.pop();
                    state.active_drawer = Some(ActiveDrawer::Models {
                        selected: 0,
                        provider_tab,
                        query,
                    });
                }
                KeyCode::Enter => {
                    if let Some((chosen, _)) = filtered.get(selected) {
                        apply_selected_model(state, client, chosen.clone());
                        state.active_drawer = None;
                    }
                }
                KeyCode::Char(c) if !ctrl && !c.is_control() => {
                    query.push(c);
                    state.active_drawer = Some(ActiveDrawer::Models {
                        selected: 0,
                        provider_tab,
                        query,
                    });
                }
                _ => {}
            }
        }

        ActiveDrawer::Sessions {
            selected,
            searching,
            action_menu_open,
            action_idx,
            confirm_delete,
            inline_rename,
        } => {
            let ordered = flat_grouped_conversations(state);

            if let Some(mut new_title) = inline_rename {
                match key.code {
                    KeyCode::Esc => {
                        state.active_drawer = Some(ActiveDrawer::Sessions {
                            selected,
                            searching: false,
                            action_menu_open,
                            action_idx,
                            confirm_delete: false,
                            inline_rename: None,
                        });
                    }
                    KeyCode::Backspace => {
                        new_title.pop();
                        state.active_drawer = Some(ActiveDrawer::Sessions {
                            selected,
                            searching: false,
                            action_menu_open,
                            action_idx,
                            confirm_delete: false,
                            inline_rename: Some(new_title),
                        });
                    }
                    KeyCode::Char('u' | 'U') if ctrl => {
                        new_title.clear();
                        state.active_drawer = Some(ActiveDrawer::Sessions {
                            selected,
                            searching: false,
                            action_menu_open,
                            action_idx,
                            confirm_delete: false,
                            inline_rename: Some(new_title),
                        });
                    }
                    KeyCode::Enter => {
                        let trimmed = new_title.trim().to_string();
                        if let Some(item) = ordered.get(selected) {
                            if !trimmed.is_empty() {
                                let cid = item.id.clone();
                                if state.conversation_id.as_deref() == Some(cid.as_str()) {
                                    state.title = trimmed.clone();
                                }
                                if let Some(existing) =
                                    state.conversations.iter_mut().find(|c| c.id == cid)
                                {
                                    existing.title = trimmed.clone();
                                }
                                let c = client.clone();
                                let tx = bg_tx.clone();
                                tokio::spawn(async move {
                                    let _ = c
                                        .patch_conversation(&cid, Some(&trimmed), None, None)
                                        .await;
                                    let _ = tx.send(BgEvent::Notice("Session renamed".into()));
                                });
                            }
                        }
                        state.active_drawer = Some(ActiveDrawer::Sessions {
                            selected,
                            searching: false,
                            action_menu_open: false,
                            action_idx: 0,
                            confirm_delete: false,
                            inline_rename: None,
                        });
                    }
                    KeyCode::Char(c) if !ctrl && !c.is_control() => {
                        new_title.push(c);
                        state.active_drawer = Some(ActiveDrawer::Sessions {
                            selected,
                            searching: false,
                            action_menu_open,
                            action_idx,
                            confirm_delete: false,
                            inline_rename: Some(new_title),
                        });
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }

            if searching {
                match key.code {
                    KeyCode::Esc => {
                        if !state.sessions_filter_query.is_empty() {
                            state.sessions_filter_query.clear();
                            spawn_refresh_git_diff_stat(state.workdir.clone(), bg_tx.clone());
                            spawn_refresh_conversations(
                                client.clone(),
                                state.agent.clone(),
                                None,
                                None,
                                false,
                                bg_tx.clone(),
                            );
                        }
                        state.active_drawer = Some(ActiveDrawer::Sessions {
                            selected: 0,
                            searching: false,
                            action_menu_open: false,
                            action_idx: 0,
                            confirm_delete: false,
                            inline_rename: None,
                        });
                    }
                    KeyCode::Enter => {
                        state.active_drawer = Some(ActiveDrawer::Sessions {
                            selected: 0,
                            searching: false,
                            action_menu_open: false,
                            action_idx: 0,
                            confirm_delete: false,
                            inline_rename: None,
                        });
                    }
                    KeyCode::Backspace => {
                        state.sessions_filter_query.pop();
                        let q = if state.sessions_filter_query.is_empty() {
                            None
                        } else {
                            Some(state.sessions_filter_query.clone())
                        };
                        spawn_refresh_git_diff_stat(state.workdir.clone(), bg_tx.clone());
                        spawn_refresh_conversations(
                            client.clone(),
                            state.agent.clone(),
                            q,
                            None,
                            false,
                            bg_tx.clone(),
                        );
                    }
                    KeyCode::Char(c) if !c.is_control() => {
                        state.sessions_filter_query.push(c);
                        spawn_refresh_git_diff_stat(state.workdir.clone(), bg_tx.clone());
                        spawn_refresh_conversations(
                            client.clone(),
                            state.agent.clone(),
                            Some(state.sessions_filter_query.clone()),
                            None,
                            false,
                            bg_tx.clone(),
                        );
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }

            let session_actions_len = 7usize; // 0=Resume, 1=Rename, 2=Fork, 3=Export, 4=Unread, 5=Delete, 6=+New
            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => {
                    if confirm_delete || action_menu_open {
                        state.active_drawer = Some(ActiveDrawer::Sessions {
                            selected,
                            searching: false,
                            action_menu_open: false,
                            action_idx: 0,
                            confirm_delete: false,
                            inline_rename: None,
                        });
                    } else {
                        state.active_drawer = None;
                    }
                }
                KeyCode::Char('/') => {
                    state.active_drawer = Some(ActiveDrawer::Sessions {
                        selected: 0,
                        searching: true,
                        action_menu_open: false,
                        action_idx: 0,
                        confirm_delete: false,
                        inline_rename: None,
                    });
                }
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Sessions {
                        selected: selected.saturating_sub(1),
                        searching: false,
                        action_menu_open,
                        action_idx,
                        confirm_delete: false,
                        inline_rename: None,
                    });
                }
                KeyCode::Down => {
                    if selected + 1 < ordered.len() {
                        state.active_drawer = Some(ActiveDrawer::Sessions {
                            selected: selected + 1,
                            searching: false,
                            action_menu_open,
                            action_idx,
                            confirm_delete: false,
                            inline_rename: None,
                        });
                    } else if let Some(cursor) = state.conversations_next_cursor.clone() {
                        let q = if state.sessions_filter_query.is_empty() {
                            None
                        } else {
                            Some(state.sessions_filter_query.clone())
                        };
                        spawn_refresh_git_diff_stat(state.workdir.clone(), bg_tx.clone());
                        spawn_refresh_conversations(
                            client.clone(),
                            state.agent.clone(),
                            q,
                            Some(cursor),
                            true,
                            bg_tx.clone(),
                        );
                    }
                }
                KeyCode::Left => {
                    state.active_drawer = Some(ActiveDrawer::Sessions {
                        selected,
                        searching: false,
                        action_menu_open: true,
                        action_idx: if action_idx == 0 {
                            session_actions_len - 1
                        } else {
                            action_idx - 1
                        },
                        confirm_delete: false,
                        inline_rename: None,
                    });
                }
                KeyCode::Right | KeyCode::Tab | KeyCode::Char(' ') => {
                    state.active_drawer = Some(ActiveDrawer::Sessions {
                        selected,
                        searching: false,
                        action_menu_open: true,
                        action_idx: if action_menu_open {
                            (action_idx + 1) % session_actions_len
                        } else {
                            0
                        },
                        confirm_delete: false,
                        inline_rename: None,
                    });
                }
                KeyCode::Char('m' | 'M') => {
                    if let Some(cursor) = state.conversations_next_cursor.clone() {
                        let q = if state.sessions_filter_query.is_empty() {
                            None
                        } else {
                            Some(state.sessions_filter_query.clone())
                        };
                        spawn_refresh_git_diff_stat(state.workdir.clone(), bg_tx.clone());
                        spawn_refresh_conversations(
                            client.clone(),
                            state.agent.clone(),
                            q,
                            Some(cursor),
                            true,
                            bg_tx.clone(),
                        );
                    }
                }
                KeyCode::Char('n' | 'N') => {
                    state.reset_conversation();
                    state.active_drawer = None;
                    state.set_notice("Started new conversation");
                }
                KeyCode::Char('r' | 'R') => {
                    if let Some(item) = ordered.get(selected) {
                        state.active_drawer = Some(ActiveDrawer::Sessions {
                            selected,
                            searching: false,
                            action_menu_open: true,
                            action_idx: 1,
                            confirm_delete: false,
                            inline_rename: Some(item.title.clone()),
                        });
                    }
                }
                KeyCode::Char('f' | 'F') => {
                    execute_session_action(2, selected, &ordered, state, client, bg_tx);
                }
                KeyCode::Char('e' | 'E') => {
                    execute_session_action(3, selected, &ordered, state, client, bg_tx);
                }
                KeyCode::Char('u' | 'U') => {
                    execute_session_action(4, selected, &ordered, state, client, bg_tx);
                }
                KeyCode::Char('d' | 'D') => {
                    if confirm_delete {
                        execute_session_action(5, selected, &ordered, state, client, bg_tx);
                    } else {
                        state.active_drawer = Some(ActiveDrawer::Sessions {
                            selected,
                            searching: false,
                            action_menu_open: true,
                            action_idx: 5,
                            confirm_delete: true,
                            inline_rename: None,
                        });
                    }
                }
                KeyCode::Enter => {
                    let act = if action_menu_open { action_idx } else { 0 };
                    if act == 1 {
                        if let Some(item) = ordered.get(selected) {
                            state.active_drawer = Some(ActiveDrawer::Sessions {
                                selected,
                                searching: false,
                                action_menu_open: true,
                                action_idx: 1,
                                confirm_delete: false,
                                inline_rename: Some(item.title.clone()),
                            });
                        }
                    } else if act == 5 && !confirm_delete {
                        state.active_drawer = Some(ActiveDrawer::Sessions {
                            selected,
                            searching: false,
                            action_menu_open: true,
                            action_idx: 5,
                            confirm_delete: true,
                            inline_rename: None,
                        });
                    } else {
                        execute_session_action(act, selected, &ordered, state, client, bg_tx);
                    }
                }
                _ => {}
            }
        }

        ActiveDrawer::Files {
            selected,
            searching,
            purpose,
            mut multi_selected,
            viewing_file,
            custom_path_input,
        } => {
            if let Some(mut path_str) = custom_path_input {
                match key.code {
                    KeyCode::Esc => {
                        state.active_drawer = Some(ActiveDrawer::Files {
                            selected,
                            searching,
                            purpose,
                            multi_selected,
                            viewing_file: None,
                            custom_path_input: None,
                        });
                    }
                    KeyCode::Backspace => {
                        path_str.pop();
                        state.active_drawer = Some(ActiveDrawer::Files {
                            selected,
                            searching,
                            purpose,
                            multi_selected,
                            viewing_file: None,
                            custom_path_input: Some(path_str),
                        });
                    }
                    KeyCode::Char('u' | 'U') if ctrl => {
                        path_str.clear();
                        state.active_drawer = Some(ActiveDrawer::Files {
                            selected,
                            searching,
                            purpose,
                            multi_selected,
                            viewing_file: None,
                            custom_path_input: Some(path_str),
                        });
                    }
                    KeyCode::Enter => {
                        let clean = path_str.trim().trim_start_matches('@').to_string();
                        if !clean.is_empty() {
                            finish_file_purpose_selection(&[clean], &purpose, state, client, bg_tx);
                        }
                    }
                    KeyCode::Char(c) if !ctrl && !c.is_control() => {
                        path_str.push(c);
                        state.active_drawer = Some(ActiveDrawer::Files {
                            selected,
                            searching,
                            purpose,
                            multi_selected,
                            viewing_file: None,
                            custom_path_input: Some(path_str),
                        });
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }

            if let Some((path, content, scroll)) = viewing_file {
                match key.code {
                    KeyCode::Esc | KeyCode::Backspace | KeyCode::Char('q') => {
                        state.active_drawer = Some(ActiveDrawer::Files {
                            selected,
                            searching: false,
                            purpose,
                            multi_selected,
                            viewing_file: None,
                            custom_path_input: None,
                        });
                    }
                    KeyCode::Up => {
                        state.active_drawer = Some(ActiveDrawer::Files {
                            selected,
                            searching: false,
                            purpose,
                            multi_selected,
                            viewing_file: Some((path, content, scroll.saturating_sub(2))),
                            custom_path_input: None,
                        });
                    }
                    KeyCode::Down => {
                        state.active_drawer = Some(ActiveDrawer::Files {
                            selected,
                            searching: false,
                            purpose,
                            multi_selected,
                            viewing_file: Some((path, content, scroll + 2)),
                            custom_path_input: None,
                        });
                    }
                    KeyCode::PageUp => {
                        state.active_drawer = Some(ActiveDrawer::Files {
                            selected,
                            searching: false,
                            purpose,
                            multi_selected,
                            viewing_file: Some((path, content, scroll.saturating_sub(10))),
                            custom_path_input: None,
                        });
                    }
                    KeyCode::PageDown => {
                        state.active_drawer = Some(ActiveDrawer::Files {
                            selected,
                            searching: false,
                            purpose,
                            multi_selected,
                            viewing_file: Some((path, content, scroll + 10)),
                            custom_path_input: None,
                        });
                    }
                    KeyCode::Char('i' | 'I') => {
                        editor.insert_str(&format!("@{path} "));
                        state.active_drawer = None;
                    }
                    KeyCode::Char('a' | 'A') => {
                        spawn_upload_attachment(
                            client.clone(),
                            state.workdir.clone(),
                            PathBuf::from(&path),
                            bg_tx.clone(),
                        );
                        state.active_drawer = None;
                    }
                    KeyCode::Char('e' | 'E') => {
                        if let Some(edited) =
                            edit_content_in_external_editor(&path, &content, terminal, guard)
                        {
                            let local_target = Path::new(&state.workdir).join(&path);
                            let _ = std::fs::write(&local_target, &edited);
                            if let Some(ref cid) = state.conversation_id {
                                let c = client.clone();
                                let conv = cid.clone();
                                let p_clone = path.clone();
                                let body_clone = edited.clone();
                                tokio::spawn(async move {
                                    let _ =
                                        c.write_session_file(&conv, &p_clone, &body_clone).await;
                                });
                            }
                            state.active_drawer = Some(ActiveDrawer::Files {
                                selected,
                                searching: false,
                                purpose,
                                multi_selected,
                                viewing_file: Some((path, edited, scroll)),
                                custom_path_input: None,
                            });
                            state.set_notice("Saved file changes");
                        }
                        return KeyOutcome::SuspendEditorFinished;
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }

            let filtered = filtered_files_for_purpose(state, &purpose);
            match key.code {
                KeyCode::Esc => {
                    if !state.files_filter_query.is_empty() {
                        state.files_filter_query.clear();
                        state.active_drawer = Some(ActiveDrawer::Files {
                            selected: 0,
                            searching: true,
                            purpose,
                            multi_selected,
                            viewing_file: None,
                            custom_path_input: None,
                        });
                    } else {
                        state.active_drawer = None;
                    }
                }
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Files {
                        selected: selected.saturating_sub(1),
                        searching,
                        purpose,
                        multi_selected,
                        viewing_file: None,
                        custom_path_input: None,
                    });
                }
                KeyCode::Down => {
                    if selected + 1 < filtered.len() {
                        state.active_drawer = Some(ActiveDrawer::Files {
                            selected: selected + 1,
                            searching,
                            purpose,
                            multi_selected,
                            viewing_file: None,
                            custom_path_input: None,
                        });
                    }
                }
                KeyCode::Tab => {
                    if matches!(purpose, FilesDrawerPurpose::Browse) {
                        state.active_drawer = Some(ActiveDrawer::Files {
                            selected,
                            searching: !searching,
                            purpose,
                            multi_selected,
                            viewing_file: None,
                            custom_path_input: None,
                        });
                    } else {
                        state.active_drawer = Some(ActiveDrawer::Files {
                            selected,
                            searching,
                            purpose,
                            multi_selected,
                            viewing_file: None,
                            custom_path_input: Some(String::new()),
                        });
                    }
                }
                KeyCode::Char(' ') if matches!(purpose, FilesDrawerPurpose::Attach) => {
                    if let Some(p) = filtered.get(selected) {
                        if !multi_selected.remove(p) {
                            multi_selected.insert(p.clone());
                        }
                    }
                    state.active_drawer = Some(ActiveDrawer::Files {
                        selected,
                        searching,
                        purpose,
                        multi_selected,
                        viewing_file: None,
                        custom_path_input: None,
                    });
                }
                KeyCode::Enter => {
                    if matches!(purpose, FilesDrawerPurpose::Browse) {
                        if let Some(target_path) = filtered.get(selected) {
                            spawn_read_workspace_file(
                                client.clone(),
                                state.conversation_id.clone(),
                                state.workdir.clone(),
                                target_path.clone(),
                                bg_tx.clone(),
                            );
                        }
                    } else if !multi_selected.is_empty() {
                        let chosen: Vec<String> = multi_selected.into_iter().collect();
                        finish_file_purpose_selection(&chosen, &purpose, state, client, bg_tx);
                    } else if let Some(target_path) = filtered.get(selected).cloned() {
                        finish_file_purpose_selection(
                            &[target_path],
                            &purpose,
                            state,
                            client,
                            bg_tx,
                        );
                    } else {
                        state.active_drawer = Some(ActiveDrawer::Files {
                            selected,
                            searching,
                            purpose,
                            multi_selected,
                            viewing_file: None,
                            custom_path_input: Some(String::new()),
                        });
                    }
                }
                KeyCode::Backspace => {
                    state.files_filter_query.pop();
                    state.active_drawer = Some(ActiveDrawer::Files {
                        selected: 0,
                        searching: true,
                        purpose,
                        multi_selected,
                        viewing_file: None,
                        custom_path_input: None,
                    });
                }
                KeyCode::Char(c) if !searching && matches!(purpose, FilesDrawerPurpose::Browse) => {
                    match c {
                        'q' => state.active_drawer = None,
                        '/' => {
                            state.active_drawer = Some(ActiveDrawer::Files {
                                selected: 0,
                                searching: true,
                                purpose,
                                multi_selected,
                                viewing_file: None,
                                custom_path_input: None,
                            });
                        }
                        'i' | 'I' => {
                            if let Some(target_path) = filtered.get(selected) {
                                editor.insert_str(&format!("@{target_path} "));
                                state.active_drawer = None;
                            }
                        }
                        'a' | 'A' => {
                            if let Some(target_path) = filtered.get(selected) {
                                spawn_upload_attachment(
                                    client.clone(),
                                    state.workdir.clone(),
                                    PathBuf::from(target_path),
                                    bg_tx.clone(),
                                );
                                state.active_drawer = None;
                            }
                        }
                        _ => {}
                    }
                }
                KeyCode::Char(c) if !ctrl && !c.is_control() => {
                    state.files_filter_query.push(c);
                    state.active_drawer = Some(ActiveDrawer::Files {
                        selected: 0,
                        searching: true,
                        purpose,
                        multi_selected,
                        viewing_file: None,
                        custom_path_input: None,
                    });
                }
                _ => {}
            }
        }

        ActiveDrawer::Workdir {
            current_dir,
            entries,
            selected,
            ..
        } => match key.code {
            KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
            KeyCode::Up => {
                if let Some(ActiveDrawer::Workdir { selected: s, .. }) = &mut state.active_drawer {
                    *s = s.saturating_sub(1);
                }
            }
            KeyCode::Down => {
                if let Some(ActiveDrawer::Workdir { selected: s, .. }) = &mut state.active_drawer {
                    if *s + 1 < entries.len() {
                        *s += 1;
                    }
                }
            }
            KeyCode::Backspace => {
                if let Some(parent_row) = entries.iter().find(|r| r.is_parent) {
                    spawn_inspect_workdir(
                        client.clone(),
                        parent_row.path.clone(),
                        true,
                        bg_tx.clone(),
                    );
                }
            }
            KeyCode::Enter => {
                if let Some(row) = entries.get(selected) {
                    spawn_inspect_workdir(client.clone(), row.path.clone(), true, bg_tx.clone());
                }
            }
            KeyCode::Char('s' | 'S') => {
                let target_dir = entries
                    .get(selected)
                    .filter(|r| !r.is_parent)
                    .map(|r| r.path.clone())
                    .unwrap_or(current_dir);
                switch_active_workdir(state, client, target_dir, bg_tx, terminal);
            }
            KeyCode::Char('.') => {
                switch_active_workdir(state, client, current_dir, bg_tx, terminal);
            }
            _ => {}
        },

        ActiveDrawer::Rewind {
            selected,
            action_idx,
        } => match key.code {
            KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
            KeyCode::Up => {
                state.active_drawer = Some(ActiveDrawer::Rewind {
                    selected: selected.saturating_sub(1),
                    action_idx,
                });
            }
            KeyCode::Down => {
                if selected + 1 < state.turns.len() {
                    state.active_drawer = Some(ActiveDrawer::Rewind {
                        selected: selected + 1,
                        action_idx,
                    });
                }
            }
            KeyCode::Left | KeyCode::Right | KeyCode::Tab => {
                state.active_drawer = Some(ActiveDrawer::Rewind {
                    selected,
                    action_idx: (action_idx + 1) % 2,
                });
            }
            KeyCode::Enter => {
                if let (Some(conv_id), Some(turn)) =
                    (state.conversation_id.clone(), state.turns.get(selected))
                {
                    let prompt_to_restore = if action_idx == 0 {
                        turn.user_prompt.clone().unwrap_or_default()
                    } else {
                        String::new()
                    };
                    let before_seq = turn.user_seq;
                    let edit_mode = action_idx == 0;
                    state.active_drawer = None;
                    let c = client.clone();
                    let tx = bg_tx.clone();
                    tokio::spawn(async move {
                        match c.fork_conversation(&conv_id, before_seq, None).await {
                            Ok(summary) => {
                                let msgs = c
                                    .list_rich_messages(&summary.id)
                                    .await
                                    .map(|r| r.data)
                                    .unwrap_or_default();
                                if edit_mode {
                                    let _ = tx.send(BgEvent::RewindForked {
                                        summary,
                                        messages: msgs,
                                        restored_prompt: prompt_to_restore,
                                    });
                                } else {
                                    let _ = tx.send(BgEvent::Forked {
                                        summary,
                                        messages: msgs,
                                    });
                                }
                            }
                            Err(e) => {
                                let _ = tx.send(BgEvent::Notice(format!("Rewind failed: {e}")));
                            }
                        }
                    });
                }
            }
            _ => {}
        },

        ActiveDrawer::Queue {
            selected,
            action_idx,
        } => match key.code {
            KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
            KeyCode::Up => {
                state.active_drawer = Some(ActiveDrawer::Queue {
                    selected: selected.saturating_sub(1),
                    action_idx,
                });
            }
            KeyCode::Down => {
                if selected + 1 < state.queue.len() {
                    state.active_drawer = Some(ActiveDrawer::Queue {
                        selected: selected + 1,
                        action_idx,
                    });
                }
            }
            KeyCode::Left => {
                state.active_drawer = Some(ActiveDrawer::Queue {
                    selected,
                    action_idx: if action_idx == 0 { 2 } else { action_idx - 1 },
                });
            }
            KeyCode::Right | KeyCode::Tab => {
                state.active_drawer = Some(ActiveDrawer::Queue {
                    selected,
                    action_idx: (action_idx + 1) % 3,
                });
            }
            KeyCode::Char('d' | 'D') => {
                execute_queue_action(2, selected, state, editor, client, bg_tx);
            }
            KeyCode::Char('e' | 'E') => {
                execute_queue_action(1, selected, state, editor, client, bg_tx);
            }
            KeyCode::Char('i' | 'I') => {
                execute_queue_action(0, selected, state, editor, client, bg_tx);
            }
            KeyCode::Enter => {
                execute_queue_action(action_idx, selected, state, editor, client, bg_tx);
            }
            _ => {}
        },

        ActiveDrawer::Background {
            selected,
            viewing_subagent,
        } => {
            if let Some((run_lbl, child_conv, msgs, scroll)) = viewing_subagent {
                match key.code {
                    KeyCode::Esc | KeyCode::Backspace | KeyCode::Char('q') => {
                        state.active_drawer = Some(ActiveDrawer::Background {
                            selected,
                            viewing_subagent: None,
                        });
                    }
                    KeyCode::Up => {
                        state.active_drawer = Some(ActiveDrawer::Background {
                            selected,
                            viewing_subagent: Some((
                                run_lbl,
                                child_conv,
                                msgs,
                                scroll.saturating_sub(2),
                            )),
                        });
                    }
                    KeyCode::Down => {
                        state.active_drawer = Some(ActiveDrawer::Background {
                            selected,
                            viewing_subagent: Some((run_lbl, child_conv, msgs, scroll + 2)),
                        });
                    }
                    KeyCode::Char('m' | 'M') => {
                        editor.clear();
                        *intercept_mode = PromptInterceptMode::SteerSubagentMessage {
                            child_conversation: child_conv,
                            run_label: run_lbl,
                        };
                    }
                    KeyCode::Char('r' | 'R') => {
                        let c = client.clone();
                        let tx = bg_tx.clone();
                        tokio::spawn(async move {
                            if let Ok(resp) = c.list_rich_messages(&child_conv).await {
                                let _ = tx.send(BgEvent::SubagentTranscriptLoaded {
                                    run_label: run_lbl,
                                    child_conversation: child_conv,
                                    messages: resp.data,
                                });
                            }
                        });
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }

            let task_ids: Vec<String> = state.background_tasks.keys().cloned().collect();
            let total_items = task_ids.len() + state.subagent_runs.len();
            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Background {
                        selected: selected.saturating_sub(1),
                        viewing_subagent: None,
                    });
                }
                KeyCode::Down => {
                    if selected + 1 < total_items {
                        state.active_drawer = Some(ActiveDrawer::Background {
                            selected: selected + 1,
                            viewing_subagent: None,
                        });
                    }
                }
                KeyCode::Char('r' | 'R') => {
                    if let Some(ref cid) = state.conversation_id {
                        spawn_load_tasks_and_runs(client.clone(), cid.clone(), bg_tx.clone());
                    }
                }
                KeyCode::Enter => {
                    if selected >= task_ids.len() {
                        let run_idx = selected - task_ids.len();
                        if let Some(rv) = state.subagent_runs.get(run_idx).cloned() {
                            if !rv.conversation.is_empty() {
                                let c = client.clone();
                                let tx = bg_tx.clone();
                                let lbl = format!("{}#{}", rv.agent, rv.run);
                                tokio::spawn(async move {
                                    match c.list_rich_messages(&rv.conversation).await {
                                        Ok(resp) => {
                                            let _ = tx.send(BgEvent::SubagentTranscriptLoaded {
                                                run_label: lbl,
                                                child_conversation: rv.conversation,
                                                messages: resp.data,
                                            });
                                        }
                                        Err(e) => {
                                            let _ = tx.send(BgEvent::Notice(format!(
                                                "Cannot load sub-agent transcript: {e}"
                                            )));
                                        }
                                    }
                                });
                            }
                        }
                    }
                }
                KeyCode::Char('m' | 'M') => {
                    if selected >= task_ids.len() {
                        let run_idx = selected - task_ids.len();
                        if let Some(rv) = state.subagent_runs.get(run_idx) {
                            if !rv.conversation.is_empty() {
                                editor.clear();
                                *intercept_mode = PromptInterceptMode::SteerSubagentMessage {
                                    child_conversation: rv.conversation.clone(),
                                    run_label: format!("{}#{}", rv.agent, rv.run),
                                };
                            }
                        }
                    }
                }
                KeyCode::Char('x' | 'X') => {
                    if let (Some(conv_id), Some(tid)) = (
                        state.conversation_id.clone(),
                        task_ids.get(selected).cloned(),
                    ) {
                        if let Some(t) = state.background_tasks.get_mut(&tid) {
                            t.status = "cancelled".into();
                        }
                        let c = client.clone();
                        let tx = bg_tx.clone();
                        tokio::spawn(async move {
                            match c.cancel_task(&conv_id, &tid).await {
                                Ok(()) => {
                                    let _ = tx.send(BgEvent::Notice(format!(
                                        "Cancelled background task {tid}"
                                    )));
                                }
                                Err(e) => {
                                    let _ = tx.send(BgEvent::Notice(format!("Cancel error: {e}")));
                                }
                            }
                        });
                    }
                }
                _ => {}
            }
        }

        ActiveDrawer::Connectors {
            tab,
            selected,
            action_idx,
            catalog_cat,
            mut catalog_query,
            catalog_searching,
            mut custom_form,
            secret_modal,
        } => {
            // 1. Inline Secret / Connection URL Modal inside `/mcp`
            if let Some(mut modal) = secret_modal {
                match key.code {
                    KeyCode::Esc => {
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab,
                            selected,
                            action_idx,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    KeyCode::Char('u' | 'U') if ctrl => {
                        modal.value.clear();
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab,
                            selected,
                            action_idx,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: Some(modal),
                        });
                    }
                    KeyCode::Backspace => {
                        modal.value.pop();
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab,
                            selected,
                            action_idx,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: Some(modal),
                        });
                    }
                    KeyCode::Enter => {
                        let secret = modal.value.trim().to_string();
                        if secret.is_empty() {
                            state.set_notice("Value cannot be empty (Esc to cancel)");
                        } else {
                            match modal.target {
                                McpSecretTarget::NativeConnector { ref connector_id } => {
                                    let cid = connector_id.clone();
                                    let c = client.clone();
                                    let agent = state.agent.clone();
                                    let tx = bg_tx.clone();
                                    tokio::spawn(async move {
                                        match c.deposit_connector_token(&agent, &cid, &secret).await
                                        {
                                            Ok(_) => {
                                                let _ = tx.send(BgEvent::ConnectorFlowCompleted {
                                                    connector_id: cid,
                                                    resume_approval: None,
                                                });
                                            }
                                            Err(e) => {
                                                let _ = tx.send(BgEvent::Notice(format!(
                                                    "Token connect error: {e}"
                                                )));
                                            }
                                        }
                                    });
                                }
                                McpSecretTarget::CatalogPreset { preset_idx } => {
                                    if let Some(preset) =
                                        crate::mcp_catalog::MCP_CATALOG_PRESETS.get(preset_idx)
                                    {
                                        let payload = build_preset_install_payload(
                                            preset,
                                            Some(&secret),
                                            false,
                                        );
                                        let sid = preset.id.to_string();
                                        let sname = preset.name.to_string();
                                        let c = client.clone();
                                        let ag = state.agent.clone();
                                        let tx = bg_tx.clone();
                                        tokio::spawn(async move {
                                            match c.upsert_mcp_server(payload).await {
                                                Ok(_) => {
                                                    let _ = tx.send(BgEvent::Notice(format!(
                                                        "Installed {sname} - probing tools..."
                                                    )));
                                                    if let Ok(pr) =
                                                        c.test_mcp_server_typed(&sid).await
                                                    {
                                                        let _ = tx.send(
                                                            BgEvent::McpSingleProbeLoaded {
                                                                server_id: sid.clone(),
                                                                result: pr,
                                                            },
                                                        );
                                                    }
                                                    spawn_load_connectors_and_mcp(c, ag, tx);
                                                }
                                                Err(e) => {
                                                    let _ = tx.send(BgEvent::Notice(format!(
                                                        "Install failed: {e}"
                                                    )));
                                                }
                                            }
                                        });
                                    }
                                }
                            }
                            state.active_drawer = Some(ActiveDrawer::Connectors {
                                tab: if matches!(
                                    modal.target,
                                    McpSecretTarget::CatalogPreset { .. }
                                ) {
                                    1
                                } else {
                                    tab
                                },
                                selected: 0,
                                action_idx: 0,
                                catalog_cat,
                                catalog_query,
                                catalog_searching: false,
                                custom_form,
                                secret_modal: None,
                            });
                        }
                    }
                    KeyCode::Char(c) if !ctrl && !c.is_control() => {
                        modal.value.push(c);
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab,
                            selected,
                            action_idx,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: Some(modal),
                        });
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }

            // 2. Catalog live search input mode
            if tab == 2 && catalog_searching {
                match key.code {
                    KeyCode::Esc | KeyCode::Enter => {
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab,
                            selected: 0,
                            action_idx: 0,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    KeyCode::Backspace => {
                        catalog_query.pop();
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab,
                            selected: 0,
                            action_idx: 0,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: true,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    KeyCode::Char(c) if !ctrl && !c.is_control() => {
                        catalog_query.push(c);
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab,
                            selected: 0,
                            action_idx: 0,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: true,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }

            // 3. Tab 3: Custom Server / Paste JSON Multi-Field Form Wizard
            if tab == 3 {
                if key.code == KeyCode::Esc {
                    state.active_drawer = None;
                    return KeyOutcome::Continue;
                }
                if key.code == KeyCode::Tab {
                    state.active_drawer = Some(ActiveDrawer::Connectors {
                        tab: 0,
                        selected: 0,
                        action_idx: 0,
                        catalog_cat,
                        catalog_query,
                        catalog_searching: false,
                        custom_form,
                        secret_modal: None,
                    });
                    return KeyOutcome::Continue;
                }
                if key.code == KeyCode::BackTab {
                    state.active_drawer = Some(ActiveDrawer::Connectors {
                        tab: 2,
                        selected: 0,
                        action_idx: 0,
                        catalog_cat,
                        catalog_query,
                        catalog_searching: false,
                        custom_form,
                        secret_modal: None,
                    });
                    return KeyOutcome::Continue;
                }
                if ctrl && matches!(key.code, KeyCode::Char('e' | 'E')) {
                    let seed = if custom_form.json_blob.trim().is_empty() {
                        "{\n  \"mcpServers\": {\n    \"my-server\": {\n      \"url\": \"https://example.com/mcp\"\n    }\n  }\n}\n"
                    } else {
                        custom_form.json_blob.as_str()
                    };
                    if let Some(edited) =
                        edit_content_in_external_editor("mcp-servers.json", seed, terminal, guard)
                    {
                        custom_form.transport_idx = 3;
                        custom_form.json_blob = edited;
                        custom_form.focused_field = 2;
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab: 3,
                            selected,
                            action_idx,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    return KeyOutcome::SuspendEditorFinished;
                }

                let field_count = mcp_custom_form_field_count(&custom_form);
                match key.code {
                    KeyCode::Up => {
                        custom_form.focused_field = if custom_form.focused_field == 0 {
                            field_count - 1
                        } else {
                            custom_form.focused_field - 1
                        };
                    }
                    KeyCode::Down => {
                        custom_form.focused_field = (custom_form.focused_field + 1) % field_count;
                    }
                    KeyCode::Left if custom_form.focused_field == 0 => {
                        custom_form.transport_idx = (custom_form.transport_idx + 3) % 4;
                        custom_form.probe_summary = None;
                    }
                    KeyCode::Right if custom_form.focused_field == 0 => {
                        custom_form.transport_idx = (custom_form.transport_idx + 1) % 4;
                        custom_form.probe_summary = None;
                    }
                    KeyCode::Left
                        if custom_form.transport_idx < 3
                            && custom_form.focused_field == 3
                            && custom_form.transport_idx != 2 =>
                    {
                        custom_form.auth_idx = (custom_form.auth_idx + 2) % 3;
                    }
                    KeyCode::Right
                        if custom_form.transport_idx < 3
                            && custom_form.focused_field == 3
                            && custom_form.transport_idx != 2 =>
                    {
                        custom_form.auth_idx = (custom_form.auth_idx + 1) % 3;
                    }
                    KeyCode::Backspace => {
                        edit_mcp_custom_form_text(&mut custom_form, None, true, false);
                    }
                    KeyCode::Char('u' | 'U') if ctrl => {
                        edit_mcp_custom_form_text(&mut custom_form, None, false, true);
                    }
                    KeyCode::Enter => {
                        if let Some(next_tab) = submit_or_advance_mcp_custom_form(
                            &mut custom_form,
                            state.agent.clone(),
                            client.clone(),
                            bg_tx.clone(),
                            &mut state.status_notice,
                        ) {
                            state.active_drawer = Some(ActiveDrawer::Connectors {
                                tab: next_tab,
                                selected: 0,
                                action_idx: 0,
                                catalog_cat,
                                catalog_query,
                                catalog_searching: false,
                                custom_form: McpCustomFormState::default(),
                                secret_modal: None,
                            });
                            return KeyOutcome::Continue;
                        }
                    }
                    KeyCode::Char(c) if !ctrl && !c.is_control() => {
                        if matches!(c, '1'..='4') && custom_form.focused_field == 0 {
                            let target_tab = (c as usize) - ('1' as usize);
                            state.active_drawer = Some(ActiveDrawer::Connectors {
                                tab: target_tab,
                                selected: 0,
                                action_idx: 0,
                                catalog_cat,
                                catalog_query,
                                catalog_searching: false,
                                custom_form,
                                secret_modal: None,
                            });
                            return KeyOutcome::Continue;
                        }
                        edit_mcp_custom_form_text(&mut custom_form, Some(c), false, false);
                    }
                    _ => {}
                }
                state.active_drawer = Some(ActiveDrawer::Connectors {
                    tab: 3,
                    selected,
                    action_idx,
                    catalog_cat,
                    catalog_query,
                    catalog_searching: false,
                    custom_form,
                    secret_modal: None,
                });
                return KeyOutcome::Continue;
            }

            // 4. Tabs 0, 1, 2 common tab switching & list + action pill navigation
            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => {
                    state.active_drawer = None;
                    return KeyOutcome::Continue;
                }
                KeyCode::Tab => {
                    state.active_drawer = Some(ActiveDrawer::Connectors {
                        tab: (tab + 1) % 4,
                        selected: 0,
                        action_idx: 0,
                        catalog_cat,
                        catalog_query,
                        catalog_searching: false,
                        custom_form,
                        secret_modal: None,
                    });
                    return KeyOutcome::Continue;
                }
                KeyCode::BackTab => {
                    state.active_drawer = Some(ActiveDrawer::Connectors {
                        tab: (tab + 3) % 4,
                        selected: 0,
                        action_idx: 0,
                        catalog_cat,
                        catalog_query,
                        catalog_searching: false,
                        custom_form,
                        secret_modal: None,
                    });
                    return KeyOutcome::Continue;
                }
                KeyCode::Char(ch @ '1'..='4') => {
                    state.active_drawer = Some(ActiveDrawer::Connectors {
                        tab: (ch as usize) - ('1' as usize),
                        selected: 0,
                        action_idx: 0,
                        catalog_cat,
                        catalog_query,
                        catalog_searching: false,
                        custom_form,
                        secret_modal: None,
                    });
                    return KeyOutcome::Continue;
                }
                KeyCode::Char('r' | 'R') => {
                    spawn_load_connectors_and_mcp(
                        client.clone(),
                        state.agent.clone(),
                        bg_tx.clone(),
                    );
                    state.set_notice("Refreshing connectors & MCP tool catalog...");
                    return KeyOutcome::Continue;
                }
                _ => {}
            }

            if tab == 0 {
                if state.connectors.is_empty() {
                    if matches!(key.code, KeyCode::Enter | KeyCode::Char('c' | 'C')) {
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab: 2,
                            selected: 0,
                            action_idx: 0,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    return KeyOutcome::Continue;
                }
                let sel = selected.min(state.connectors.len() - 1);
                let actions =
                    native_connector_actions(&state.connectors[sel], state.gh_cli_login.as_deref());
                let act_len = actions.len().max(1);
                let cur_act = action_idx.min(act_len - 1);

                match key.code {
                    KeyCode::Up => {
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab,
                            selected: sel.saturating_sub(1),
                            action_idx: 0,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    KeyCode::Down => {
                        if sel + 1 < state.connectors.len() {
                            state.active_drawer = Some(ActiveDrawer::Connectors {
                                tab,
                                selected: sel + 1,
                                action_idx: 0,
                                catalog_cat,
                                catalog_query,
                                catalog_searching: false,
                                custom_form,
                                secret_modal: None,
                            });
                        }
                    }
                    KeyCode::Left => {
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab,
                            selected: sel,
                            action_idx: if cur_act == 0 {
                                act_len - 1
                            } else {
                                cur_act - 1
                            },
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    KeyCode::Right => {
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab,
                            selected: sel,
                            action_idx: (cur_act + 1) % act_len,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    KeyCode::Char('o' | 'O') => execute_native_connector_action(
                        "oauth",
                        sel,
                        state,
                        client,
                        bg_tx,
                        catalog_cat,
                        catalog_query,
                        custom_form,
                    ),
                    KeyCode::Char('g' | 'G') => execute_native_connector_action(
                        "gh",
                        sel,
                        state,
                        client,
                        bg_tx,
                        catalog_cat,
                        catalog_query,
                        custom_form,
                    ),
                    KeyCode::Char('t' | 'T') => execute_native_connector_action(
                        "token",
                        sel,
                        state,
                        client,
                        bg_tx,
                        catalog_cat,
                        catalog_query,
                        custom_form,
                    ),
                    KeyCode::Char('p' | 'P') => execute_native_connector_action(
                        "probe",
                        sel,
                        state,
                        client,
                        bg_tx,
                        catalog_cat,
                        catalog_query,
                        custom_form,
                    ),
                    KeyCode::Char('d' | 'D') => execute_native_connector_action(
                        "disconnect",
                        sel,
                        state,
                        client,
                        bg_tx,
                        catalog_cat,
                        catalog_query,
                        custom_form,
                    ),
                    KeyCode::Enter | KeyCode::Char(' ') => {
                        let code = actions[cur_act].0;
                        execute_native_connector_action(
                            code,
                            sel,
                            state,
                            client,
                            bg_tx,
                            catalog_cat,
                            catalog_query,
                            custom_form,
                        );
                    }
                    _ => {}
                }
            } else if tab == 1 {
                if state.mcp_servers.is_empty() {
                    match key.code {
                        KeyCode::Enter | KeyCode::Char('c' | 'C') => {
                            state.active_drawer = Some(ActiveDrawer::Connectors {
                                tab: 2,
                                selected: 0,
                                action_idx: 0,
                                catalog_cat,
                                catalog_query,
                                catalog_searching: false,
                                custom_form,
                                secret_modal: None,
                            });
                        }
                        KeyCode::Char('n' | 'N') => {
                            state.active_drawer = Some(ActiveDrawer::Connectors {
                                tab: 3,
                                selected: 0,
                                action_idx: 0,
                                catalog_cat,
                                catalog_query,
                                catalog_searching: false,
                                custom_form,
                                secret_modal: None,
                            });
                        }
                        _ => {}
                    }
                    return KeyOutcome::Continue;
                }
                let sel = selected.min(state.mcp_servers.len() - 1);
                let actions = managed_mcp_actions(&state.mcp_servers[sel]);
                let act_len = actions.len().max(1);
                let cur_act = action_idx.min(act_len - 1);

                match key.code {
                    KeyCode::Up => {
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab,
                            selected: sel.saturating_sub(1),
                            action_idx: 0,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    KeyCode::Down => {
                        if sel + 1 < state.mcp_servers.len() {
                            state.active_drawer = Some(ActiveDrawer::Connectors {
                                tab,
                                selected: sel + 1,
                                action_idx: 0,
                                catalog_cat,
                                catalog_query,
                                catalog_searching: false,
                                custom_form,
                                secret_modal: None,
                            });
                        }
                    }
                    KeyCode::Left => {
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab,
                            selected: sel,
                            action_idx: if cur_act == 0 {
                                act_len - 1
                            } else {
                                cur_act - 1
                            },
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    KeyCode::Right => {
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab,
                            selected: sel,
                            action_idx: (cur_act + 1) % act_len,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    KeyCode::Char('n' | 'N') => {
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab: 3,
                            selected: 0,
                            action_idx: 0,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form: McpCustomFormState::default(),
                            secret_modal: None,
                        });
                    }
                    KeyCode::Char('c' | 'C') => {
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab: 2,
                            selected: 0,
                            action_idx: 0,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    KeyCode::Char('t' | 'T') => execute_managed_mcp_action(
                        "test",
                        sel,
                        state,
                        client,
                        bg_tx,
                        catalog_cat,
                        catalog_query,
                        custom_form,
                    ),
                    KeyCode::Char('o' | 'O') => execute_managed_mcp_action(
                        "oauth",
                        sel,
                        state,
                        client,
                        bg_tx,
                        catalog_cat,
                        catalog_query,
                        custom_form,
                    ),
                    KeyCode::Char('e' | 'E') => execute_managed_mcp_action(
                        "edit",
                        sel,
                        state,
                        client,
                        bg_tx,
                        catalog_cat,
                        catalog_query,
                        custom_form,
                    ),
                    KeyCode::Char('d' | 'D') => execute_managed_mcp_action(
                        "delete",
                        sel,
                        state,
                        client,
                        bg_tx,
                        catalog_cat,
                        catalog_query,
                        custom_form,
                    ),
                    KeyCode::Enter | KeyCode::Char(' ') => {
                        let code = actions[cur_act].0;
                        execute_managed_mcp_action(
                            code,
                            sel,
                            state,
                            client,
                            bg_tx,
                            catalog_cat,
                            catalog_query,
                            custom_form,
                        );
                    }
                    _ => {}
                }
            } else if tab == 2 {
                let cat_enum = *McpCatalogCategory::ALL_FILTERS
                    .get(catalog_cat)
                    .unwrap_or(&McpCatalogCategory::All);
                let presets = filtered_mcp_presets(cat_enum, &catalog_query);
                let sel = selected.min(presets.len().saturating_sub(1));

                match key.code {
                    KeyCode::Char('/') => {
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab: 2,
                            selected: 0,
                            action_idx: 0,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: true,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    KeyCode::Char('[') => {
                        let next_cat = (catalog_cat + McpCatalogCategory::ALL_FILTERS.len() - 1)
                            % McpCatalogCategory::ALL_FILTERS.len();
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab: 2,
                            selected: 0,
                            action_idx: 0,
                            catalog_cat: next_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    KeyCode::Char(']') => {
                        let next_cat = (catalog_cat + 1) % McpCatalogCategory::ALL_FILTERS.len();
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab: 2,
                            selected: 0,
                            action_idx: 0,
                            catalog_cat: next_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    KeyCode::Up => {
                        state.active_drawer = Some(ActiveDrawer::Connectors {
                            tab: 2,
                            selected: sel.saturating_sub(1),
                            action_idx: 0,
                            catalog_cat,
                            catalog_query,
                            catalog_searching: false,
                            custom_form,
                            secret_modal: None,
                        });
                    }
                    KeyCode::Down => {
                        if sel + 1 < presets.len() {
                            state.active_drawer = Some(ActiveDrawer::Connectors {
                                tab: 2,
                                selected: sel + 1,
                                action_idx: 0,
                                catalog_cat,
                                catalog_query,
                                catalog_searching: false,
                                custom_form,
                                secret_modal: None,
                            });
                        }
                    }
                    KeyCode::Left => {
                        if let Some(p) = presets.get(sel) {
                            let acts = catalog_preset_actions(p, state);
                            let n = acts.len().max(1);
                            state.active_drawer = Some(ActiveDrawer::Connectors {
                                tab: 2,
                                selected: sel,
                                action_idx: if action_idx == 0 {
                                    n - 1
                                } else {
                                    action_idx - 1
                                },
                                catalog_cat,
                                catalog_query,
                                catalog_searching: false,
                                custom_form,
                                secret_modal: None,
                            });
                        }
                    }
                    KeyCode::Right => {
                        if let Some(p) = presets.get(sel) {
                            let acts = catalog_preset_actions(p, state);
                            let n = acts.len().max(1);
                            state.active_drawer = Some(ActiveDrawer::Connectors {
                                tab: 2,
                                selected: sel,
                                action_idx: (action_idx + 1) % n,
                                catalog_cat,
                                catalog_query,
                                catalog_searching: false,
                                custom_form,
                                secret_modal: None,
                            });
                        }
                    }
                    KeyCode::Enter | KeyCode::Char(' ') => {
                        if let Some(preset) = presets.get(sel).copied() {
                            let acts = catalog_preset_actions(preset, state);
                            let code = acts
                                .get(action_idx.min(acts.len().saturating_sub(1)))
                                .map(|a| a.0)
                                .unwrap_or("install_now");
                            execute_catalog_preset_action(
                                code,
                                preset,
                                sel,
                                state,
                                client,
                                bg_tx,
                                catalog_cat,
                                catalog_query,
                                custom_form,
                            );
                        }
                    }
                    _ => {}
                }
            }
        }

        ActiveDrawer::Knowledge {
            selected_kb,
            selected_doc,
            action_idx,
            input_box,
            hits,
        } => {
            let active_kb_id = state.knowledge_bases.get(selected_kb).map(|k| k.id.clone());

            if let Some((is_url_ingest, mut text_buf)) = input_box {
                match key.code {
                    KeyCode::Esc => {
                        state.active_drawer = Some(ActiveDrawer::Knowledge {
                            selected_kb,
                            selected_doc,
                            action_idx,
                            input_box: None,
                            hits,
                        });
                    }
                    KeyCode::Backspace => {
                        text_buf.pop();
                        state.active_drawer = Some(ActiveDrawer::Knowledge {
                            selected_kb,
                            selected_doc,
                            action_idx,
                            input_box: Some((is_url_ingest, text_buf)),
                            hits,
                        });
                    }
                    KeyCode::Char('u' | 'U') if ctrl => {
                        text_buf.clear();
                        state.active_drawer = Some(ActiveDrawer::Knowledge {
                            selected_kb,
                            selected_doc,
                            action_idx,
                            input_box: Some((is_url_ingest, text_buf)),
                            hits,
                        });
                    }
                    KeyCode::Enter => {
                        let clean = text_buf.trim().to_string();
                        if let Some(kb_id) = active_kb_id {
                            if !clean.is_empty() {
                                let c = client.clone();
                                let tx = bg_tx.clone();
                                if is_url_ingest {
                                    tokio::spawn(async move {
                                        let is_url = clean.starts_with("http://")
                                            || clean.starts_with("https://");
                                        match c
                                            .ingest_kb_document(&kb_id, &clean, &clean, is_url)
                                            .await
                                        {
                                            Ok(doc) => {
                                                let _ = tx.send(BgEvent::Notice(format!(
                                                    "Ingested `{}` into {kb_id}",
                                                    doc.name
                                                )));
                                                spawn_load_knowledge(c, Some(kb_id), tx);
                                            }
                                            Err(e) => {
                                                let _ = tx.send(BgEvent::Notice(format!(
                                                    "Ingest failed: {e}"
                                                )));
                                            }
                                        }
                                    });
                                } else {
                                    tokio::spawn(async move {
                                        match c.search_kb(&kb_id, &clean, 6).await {
                                            Ok(found) => {
                                                let _ =
                                                    tx.send(BgEvent::KnowledgeSearchResults(found));
                                            }
                                            Err(e) => {
                                                let _ = tx.send(BgEvent::Notice(format!(
                                                    "KB search error: {e}"
                                                )));
                                            }
                                        }
                                    });
                                }
                            }
                        }
                        state.active_drawer = Some(ActiveDrawer::Knowledge {
                            selected_kb,
                            selected_doc,
                            action_idx,
                            input_box: None,
                            hits,
                        });
                    }
                    KeyCode::Char(c) if !ctrl && !c.is_control() => {
                        text_buf.push(c);
                        state.active_drawer = Some(ActiveDrawer::Knowledge {
                            selected_kb,
                            selected_doc,
                            action_idx,
                            input_box: Some((is_url_ingest, text_buf)),
                            hits,
                        });
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }

            let num_actions = 4usize; // 0=Search, 1=+Ingest File, 2=+Ingest URL, 3=Delete Doc
            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
                KeyCode::Char('[') => {
                    let next_kb = selected_kb.saturating_sub(1);
                    let kb_id = state.knowledge_bases.get(next_kb).map(|k| k.id.clone());
                    spawn_load_knowledge(client.clone(), kb_id, bg_tx.clone());
                    state.active_drawer = Some(ActiveDrawer::Knowledge {
                        selected_kb: next_kb,
                        selected_doc: 0,
                        action_idx,
                        input_box: None,
                        hits: Vec::new(),
                    });
                }
                KeyCode::Char(']') => {
                    if selected_kb + 1 < state.knowledge_bases.len() {
                        let next_kb = selected_kb + 1;
                        let kb_id = state.knowledge_bases.get(next_kb).map(|k| k.id.clone());
                        spawn_load_knowledge(client.clone(), kb_id, bg_tx.clone());
                        state.active_drawer = Some(ActiveDrawer::Knowledge {
                            selected_kb: next_kb,
                            selected_doc: 0,
                            action_idx,
                            input_box: None,
                            hits: Vec::new(),
                        });
                    }
                }
                KeyCode::Left => {
                    state.active_drawer = Some(ActiveDrawer::Knowledge {
                        selected_kb,
                        selected_doc,
                        action_idx: if action_idx == 0 {
                            num_actions - 1
                        } else {
                            action_idx - 1
                        },
                        input_box: None,
                        hits,
                    });
                }
                KeyCode::Right | KeyCode::Tab => {
                    state.active_drawer = Some(ActiveDrawer::Knowledge {
                        selected_kb,
                        selected_doc,
                        action_idx: (action_idx + 1) % num_actions,
                        input_box: None,
                        hits,
                    });
                }
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Knowledge {
                        selected_kb,
                        selected_doc: selected_doc.saturating_sub(1),
                        action_idx,
                        input_box: None,
                        hits,
                    });
                }
                KeyCode::Down => {
                    if selected_doc + 1 < state.kb_documents.len() {
                        state.active_drawer = Some(ActiveDrawer::Knowledge {
                            selected_kb,
                            selected_doc: selected_doc + 1,
                            action_idx,
                            input_box: None,
                            hits,
                        });
                    }
                }
                KeyCode::Char('/') => {
                    state.active_drawer = Some(ActiveDrawer::Knowledge {
                        selected_kb,
                        selected_doc,
                        action_idx: 0,
                        input_box: Some((false, String::new())),
                        hits,
                    });
                }
                KeyCode::Char('f' | 'F') => {
                    if let Some(kb_id) = active_kb_id {
                        open_files_drawer(state, FilesDrawerPurpose::IngestKb { kb_id });
                    }
                }
                KeyCode::Char('u' | 'U' | 'i' | 'I') => {
                    state.active_drawer = Some(ActiveDrawer::Knowledge {
                        selected_kb,
                        selected_doc,
                        action_idx: 2,
                        input_box: Some((true, String::new())),
                        hits,
                    });
                }
                KeyCode::Char('d' | 'D') => {
                    if let (Some(kb_id), Some(doc)) =
                        (active_kb_id, state.kb_documents.get(selected_doc).cloned())
                    {
                        let c = client.clone();
                        let tx = bg_tx.clone();
                        tokio::spawn(async move {
                            let _ = c.delete_kb_document(&kb_id, &doc.id).await;
                            let _ = tx.send(BgEvent::Notice(format!("Deleted {}", doc.name)));
                            spawn_load_knowledge(c, Some(kb_id), tx);
                        });
                    }
                }
                KeyCode::Enter => match action_idx {
                    0 => {
                        state.active_drawer = Some(ActiveDrawer::Knowledge {
                            selected_kb,
                            selected_doc,
                            action_idx: 0,
                            input_box: Some((false, String::new())),
                            hits,
                        });
                    }
                    1 => {
                        if let Some(kb_id) = active_kb_id {
                            open_files_drawer(state, FilesDrawerPurpose::IngestKb { kb_id });
                        }
                    }
                    2 => {
                        state.active_drawer = Some(ActiveDrawer::Knowledge {
                            selected_kb,
                            selected_doc,
                            action_idx: 2,
                            input_box: Some((true, String::new())),
                            hits,
                        });
                    }
                    _ => {
                        if let (Some(kb_id), Some(doc)) =
                            (active_kb_id, state.kb_documents.get(selected_doc).cloned())
                        {
                            let c = client.clone();
                            let tx = bg_tx.clone();
                            tokio::spawn(async move {
                                let _ = c.delete_kb_document(&kb_id, &doc.id).await;
                                let _ = tx.send(BgEvent::Notice(format!("Deleted {}", doc.name)));
                                spawn_load_knowledge(c, Some(kb_id), tx);
                            });
                        }
                    }
                },
                _ => {}
            }
        }

        ActiveDrawer::Skills {
            tab,
            selected,
            action_idx,
            form,
        } => {
            if let Some(mut draft) = form {
                if ctrl && matches!(key.code, KeyCode::Char('e' | 'E')) {
                    let seed = format!(
                        "# Skill: {}\nDescription: {}\n\n{}\n",
                        if draft.name.is_empty() {
                            "my-skill"
                        } else {
                            &draft.name
                        },
                        if draft.description.is_empty() {
                            "Describe when to use this skill"
                        } else {
                            &draft.description
                        },
                        draft.instructions
                    );
                    if let Some(edited) =
                        edit_content_in_external_editor("skill.md", &seed, terminal, guard)
                    {
                        let (n, d, b) = parse_skill_markdown(&edited, "custom-skill");
                        draft.name = n;
                        draft.description = d;
                        draft.instructions = b;
                        state.active_drawer = Some(ActiveDrawer::Skills {
                            tab,
                            selected,
                            action_idx,
                            form: Some(draft),
                        });
                    }
                    return KeyOutcome::SuspendEditorFinished;
                }

                match key.code {
                    KeyCode::Esc => {
                        state.active_drawer = Some(ActiveDrawer::Skills {
                            tab,
                            selected,
                            action_idx,
                            form: None,
                        });
                    }
                    KeyCode::Tab | KeyCode::Down => {
                        draft.focused_field = (draft.focused_field + 1) % 3;
                        state.active_drawer = Some(ActiveDrawer::Skills {
                            tab,
                            selected,
                            action_idx,
                            form: Some(draft),
                        });
                    }
                    KeyCode::BackTab | KeyCode::Up => {
                        draft.focused_field = (draft.focused_field + 2) % 3;
                        state.active_drawer = Some(ActiveDrawer::Skills {
                            tab,
                            selected,
                            action_idx,
                            form: Some(draft),
                        });
                    }
                    KeyCode::Backspace => {
                        match draft.focused_field {
                            0 => {
                                draft.name.pop();
                            }
                            1 => {
                                draft.description.pop();
                            }
                            _ => {
                                draft.instructions.pop();
                            }
                        }
                        state.active_drawer = Some(ActiveDrawer::Skills {
                            tab,
                            selected,
                            action_idx,
                            form: Some(draft),
                        });
                    }
                    KeyCode::Enter => {
                        if draft.focused_field < 2 {
                            draft.focused_field += 1;
                            state.active_drawer = Some(ActiveDrawer::Skills {
                                tab,
                                selected,
                                action_idx,
                                form: Some(draft),
                            });
                        } else {
                            let slug = sanitize_mcp_server_id(&draft.name);
                            if slug.is_empty() || draft.instructions.trim().is_empty() {
                                state.set_notice("Skill name and instructions are required");
                            } else {
                                let desc = if draft.description.trim().is_empty() {
                                    "Custom user skill".to_string()
                                } else {
                                    draft.description.trim().to_string()
                                };
                                let body = draft.instructions.trim().to_string();
                                let c = client.clone();
                                let ag = state.agent.clone();
                                let tx = bg_tx.clone();
                                state.active_drawer = Some(ActiveDrawer::Skills {
                                    tab: 0,
                                    selected: 0,
                                    action_idx: 0,
                                    form: None,
                                });
                                tokio::spawn(async move {
                                    match c.put_skill(&ag, &slug, &desc, &body).await {
                                        Ok(_) => {
                                            if let Ok(list) = c.list_skills(&ag).await {
                                                let _ = tx.send(BgEvent::SkillsLoaded(list));
                                            }
                                            let _ = tx.send(BgEvent::Notice(format!(
                                                "Saved skill `/{slug}`"
                                            )));
                                        }
                                        Err(e) => {
                                            let _ = tx.send(BgEvent::Notice(format!(
                                                "Skill save failed: {e}"
                                            )));
                                        }
                                    }
                                });
                            }
                        }
                    }
                    KeyCode::Char(c) if !ctrl && !c.is_control() => {
                        match draft.focused_field {
                            0 => draft.name.push(c),
                            1 => draft.description.push(c),
                            _ => draft.instructions.push(c),
                        }
                        state.active_drawer = Some(ActiveDrawer::Skills {
                            tab,
                            selected,
                            action_idx,
                            form: Some(draft),
                        });
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }

            let list_len = if tab == 0 {
                state.user_skills.len()
            } else {
                STARTER_SKILL_TEMPLATES.len()
            };
            let num_actions = if tab == 0 { 4usize } else { 2usize }; // tab0: Insert, +New, Edit, Delete | tab1: 1-Click Install, Customize

            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
                KeyCode::Tab | KeyCode::Char('1' | '2') => {
                    let next_tab = match key.code {
                        KeyCode::Char('1') => 0,
                        KeyCode::Char('2') => 1,
                        _ => (tab + 1) % 2,
                    };
                    state.active_drawer = Some(ActiveDrawer::Skills {
                        tab: next_tab,
                        selected: 0,
                        action_idx: 0,
                        form: None,
                    });
                }
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Skills {
                        tab,
                        selected: selected.saturating_sub(1),
                        action_idx,
                        form: None,
                    });
                }
                KeyCode::Down => {
                    if selected + 1 < list_len {
                        state.active_drawer = Some(ActiveDrawer::Skills {
                            tab,
                            selected: selected + 1,
                            action_idx,
                            form: None,
                        });
                    }
                }
                KeyCode::Left => {
                    state.active_drawer = Some(ActiveDrawer::Skills {
                        tab,
                        selected,
                        action_idx: if action_idx == 0 {
                            num_actions - 1
                        } else {
                            action_idx - 1
                        },
                        form: None,
                    });
                }
                KeyCode::Right => {
                    state.active_drawer = Some(ActiveDrawer::Skills {
                        tab,
                        selected,
                        action_idx: (action_idx + 1) % num_actions,
                        form: None,
                    });
                }
                KeyCode::Char('n' | 'N') => {
                    state.active_drawer = Some(ActiveDrawer::Skills {
                        tab: 0,
                        selected,
                        action_idx: 0,
                        form: Some(SkillFormDraft {
                            focused_field: 0,
                            name: String::new(),
                            description: String::new(),
                            instructions: String::new(),
                        }),
                    });
                }
                KeyCode::Char('e' | 'E') if tab == 0 => {
                    if let Some(sk) = state.user_skills.get(selected) {
                        state.active_drawer = Some(ActiveDrawer::Skills {
                            tab: 0,
                            selected,
                            action_idx: 2,
                            form: Some(SkillFormDraft {
                                focused_field: 1,
                                name: sk.name.trim_start_matches('/').to_string(),
                                description: sk.description.clone(),
                                instructions: sk.instructions.clone().unwrap_or_default(),
                            }),
                        });
                    }
                }
                KeyCode::Char('d' | 'D') if tab == 0 => {
                    if let Some(sk) = state.user_skills.get(selected).cloned() {
                        state.user_skills.remove(selected);
                        let c = client.clone();
                        let agent = state.agent.clone();
                        let tx = bg_tx.clone();
                        tokio::spawn(async move {
                            if let Err(e) = c.delete_skill(&agent, &sk.name).await {
                                let _ = tx.send(BgEvent::Notice(format!("Delete error: {e}")));
                            }
                        });
                        state.active_drawer = Some(ActiveDrawer::Skills {
                            tab: 0,
                            selected: selected.min(state.user_skills.len().saturating_sub(1)),
                            action_idx: 0,
                            form: None,
                        });
                    }
                }
                KeyCode::Enter => {
                    if tab == 0 {
                        if state.user_skills.is_empty() || action_idx == 1 {
                            state.active_drawer = Some(ActiveDrawer::Skills {
                                tab: 0,
                                selected,
                                action_idx: 0,
                                form: Some(SkillFormDraft {
                                    focused_field: 0,
                                    name: String::new(),
                                    description: String::new(),
                                    instructions: String::new(),
                                }),
                            });
                        } else if action_idx == 0 {
                            if let Some(sk) = state.user_skills.get(selected) {
                                editor
                                    .insert_str(&format!("/{} ", sk.name.trim_start_matches('/')));
                                state.active_drawer = None;
                            }
                        } else if action_idx == 2 {
                            if let Some(sk) = state.user_skills.get(selected) {
                                state.active_drawer = Some(ActiveDrawer::Skills {
                                    tab: 0,
                                    selected,
                                    action_idx: 2,
                                    form: Some(SkillFormDraft {
                                        focused_field: 1,
                                        name: sk.name.trim_start_matches('/').to_string(),
                                        description: sk.description.clone(),
                                        instructions: sk.instructions.clone().unwrap_or_default(),
                                    }),
                                });
                            }
                        } else if let Some(sk) = state.user_skills.get(selected).cloned() {
                            state.user_skills.remove(selected);
                            let c = client.clone();
                            let agent = state.agent.clone();
                            tokio::spawn(async move {
                                let _ = c.delete_skill(&agent, &sk.name).await;
                            });
                            state.active_drawer = Some(ActiveDrawer::Skills {
                                tab: 0,
                                selected: selected.min(state.user_skills.len().saturating_sub(1)),
                                action_idx: 0,
                                form: None,
                            });
                        }
                    } else if let Some(tpl) = STARTER_SKILL_TEMPLATES.get(selected) {
                        if action_idx == 1 {
                            state.active_drawer = Some(ActiveDrawer::Skills {
                                tab: 0,
                                selected: 0,
                                action_idx: 0,
                                form: Some(SkillFormDraft {
                                    focused_field: 2,
                                    name: tpl.slug.to_string(),
                                    description: tpl.description.to_string(),
                                    instructions: tpl.instructions.to_string(),
                                }),
                            });
                        } else {
                            let c = client.clone();
                            let ag = state.agent.clone();
                            let tx = bg_tx.clone();
                            let slug = tpl.slug.to_string();
                            let desc = tpl.description.to_string();
                            let instr = tpl.instructions.to_string();
                            state.active_drawer = Some(ActiveDrawer::Skills {
                                tab: 0,
                                selected: 0,
                                action_idx: 0,
                                form: None,
                            });
                            tokio::spawn(async move {
                                match c.put_skill(&ag, &slug, &desc, &instr).await {
                                    Ok(_) => {
                                        if let Ok(list) = c.list_skills(&ag).await {
                                            let _ = tx.send(BgEvent::SkillsLoaded(list));
                                        }
                                        let _ = tx.send(BgEvent::Notice(format!(
                                            "Installed starter skill `/{slug}`"
                                        )));
                                    }
                                    Err(e) => {
                                        let _ = tx
                                            .send(BgEvent::Notice(format!("Install failed: {e}")));
                                    }
                                }
                            });
                        }
                    }
                }
                _ => {}
            }
        }

        ActiveDrawer::Snippets {
            selected,
            action_idx,
            form,
        } => {
            if let Some(mut draft) = form {
                if ctrl && matches!(key.code, KeyCode::Char('e' | 'E')) {
                    if let Some(edited) =
                        edit_content_in_external_editor("snippet.md", &draft.body, terminal, guard)
                    {
                        draft.body = edited.trim().to_string();
                        state.active_drawer = Some(ActiveDrawer::Snippets {
                            selected,
                            action_idx,
                            form: Some(draft),
                        });
                    }
                    return KeyOutcome::SuspendEditorFinished;
                }
                match key.code {
                    KeyCode::Esc => {
                        state.active_drawer = Some(ActiveDrawer::Snippets {
                            selected,
                            action_idx,
                            form: None,
                        });
                    }
                    KeyCode::Tab | KeyCode::Up | KeyCode::Down => {
                        draft.focused_field = (draft.focused_field + 1) % 2;
                        state.active_drawer = Some(ActiveDrawer::Snippets {
                            selected,
                            action_idx,
                            form: Some(draft),
                        });
                    }
                    KeyCode::Backspace => {
                        if draft.focused_field == 0 {
                            draft.title.pop();
                        } else {
                            draft.body.pop();
                        }
                        state.active_drawer = Some(ActiveDrawer::Snippets {
                            selected,
                            action_idx,
                            form: Some(draft),
                        });
                    }
                    KeyCode::Enter => {
                        if draft.focused_field == 0 && draft.body.is_empty() {
                            draft.focused_field = 1;
                            state.active_drawer = Some(ActiveDrawer::Snippets {
                                selected,
                                action_idx,
                                form: Some(draft),
                            });
                        } else if !draft.title.trim().is_empty() && !draft.body.trim().is_empty() {
                            let title = draft.title.trim().to_string();
                            let body = draft.body.trim().to_string();
                            let id = draft.id.unwrap_or_else(|| {
                                format!("snip-{}", sanitize_mcp_server_id(&title))
                            });
                            let c = client.clone();
                            let ag = state.agent.clone();
                            let tx = bg_tx.clone();
                            state.active_drawer = Some(ActiveDrawer::Snippets {
                                selected: 0,
                                action_idx: 0,
                                form: None,
                            });
                            tokio::spawn(async move {
                                match c.put_snippet(&ag, &id, &title, &body).await {
                                    Ok(_) => {
                                        if let Ok(list) = c.list_snippets(&ag).await {
                                            let _ = tx.send(BgEvent::SnippetsLoaded(list));
                                        }
                                        let _ = tx.send(BgEvent::Notice(format!(
                                            "Saved snippet \"{title}\""
                                        )));
                                    }
                                    Err(e) => {
                                        let _ = tx.send(BgEvent::Notice(format!(
                                            "Snippet save failed: {e}"
                                        )));
                                    }
                                }
                            });
                        } else {
                            state.set_notice("Title and prompt body are required");
                        }
                    }
                    KeyCode::Char(c) if !ctrl && !c.is_control() => {
                        if draft.focused_field == 0 {
                            draft.title.push(c);
                        } else {
                            draft.body.push(c);
                        }
                        state.active_drawer = Some(ActiveDrawer::Snippets {
                            selected,
                            action_idx,
                            form: Some(draft),
                        });
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }

            let num_actions = 5usize; // 0=Insert, 1=Send Now, 2=+New, 3=Edit, 4=Delete
            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Snippets {
                        selected: selected.saturating_sub(1),
                        action_idx,
                        form: None,
                    });
                }
                KeyCode::Down => {
                    if selected + 1 < state.snippets.len() {
                        state.active_drawer = Some(ActiveDrawer::Snippets {
                            selected: selected + 1,
                            action_idx,
                            form: None,
                        });
                    }
                }
                KeyCode::Left => {
                    state.active_drawer = Some(ActiveDrawer::Snippets {
                        selected,
                        action_idx: if action_idx == 0 {
                            num_actions - 1
                        } else {
                            action_idx - 1
                        },
                        form: None,
                    });
                }
                KeyCode::Right | KeyCode::Tab => {
                    state.active_drawer = Some(ActiveDrawer::Snippets {
                        selected,
                        action_idx: (action_idx + 1) % num_actions,
                        form: None,
                    });
                }
                KeyCode::Char('n' | 'N' | 's' | 'S') => {
                    state.active_drawer = Some(ActiveDrawer::Snippets {
                        selected,
                        action_idx: 2,
                        form: Some(SnippetFormDraft {
                            focused_field: 0,
                            id: None,
                            title: String::new(),
                            body: editor.text().trim().to_string(),
                        }),
                    });
                }
                KeyCode::Char('e' | 'E') => {
                    if let Some(sn) = state.snippets.get(selected) {
                        state.active_drawer = Some(ActiveDrawer::Snippets {
                            selected,
                            action_idx: 3,
                            form: Some(SnippetFormDraft {
                                focused_field: 1,
                                id: Some(sn.id.clone()),
                                title: sn.title.clone(),
                                body: sn.body.clone(),
                            }),
                        });
                    }
                }
                KeyCode::Char('d' | 'D') => {
                    if let Some(sn) = state.snippets.get(selected).cloned() {
                        state.snippets.remove(selected);
                        let c = client.clone();
                        let agent = state.agent.clone();
                        tokio::spawn(async move {
                            let _ = c.delete_snippet(&agent, &sn.id).await;
                        });
                        state.active_drawer = Some(ActiveDrawer::Snippets {
                            selected: selected.min(state.snippets.len().saturating_sub(1)),
                            action_idx: 0,
                            form: None,
                        });
                    }
                }
                KeyCode::Enter => {
                    if state.snippets.is_empty() || action_idx == 2 {
                        state.active_drawer = Some(ActiveDrawer::Snippets {
                            selected,
                            action_idx: 2,
                            form: Some(SnippetFormDraft {
                                focused_field: 0,
                                id: None,
                                title: String::new(),
                                body: editor.text().trim().to_string(),
                            }),
                        });
                    } else if action_idx == 0 {
                        if let Some(sn) = state.snippets.get(selected) {
                            editor.insert_str(&sn.body);
                            state.active_drawer = None;
                        }
                    } else if action_idx == 1 {
                        if let Some(sn) = state.snippets.get(selected).cloned() {
                            state.active_drawer = None;
                            dispatch_user_prompt(
                                state,
                                client,
                                sn.body,
                                active_stream_task,
                                turn_tx,
                                bg_tx,
                            );
                        }
                    } else if action_idx == 3 {
                        if let Some(sn) = state.snippets.get(selected) {
                            state.active_drawer = Some(ActiveDrawer::Snippets {
                                selected,
                                action_idx: 3,
                                form: Some(SnippetFormDraft {
                                    focused_field: 1,
                                    id: Some(sn.id.clone()),
                                    title: sn.title.clone(),
                                    body: sn.body.clone(),
                                }),
                            });
                        }
                    } else if let Some(sn) = state.snippets.get(selected).cloned() {
                        state.snippets.remove(selected);
                        let c = client.clone();
                        let agent = state.agent.clone();
                        tokio::spawn(async move {
                            let _ = c.delete_snippet(&agent, &sn.id).await;
                        });
                        state.active_drawer = Some(ActiveDrawer::Snippets {
                            selected: selected.min(state.snippets.len().saturating_sub(1)),
                            action_idx: 0,
                            form: None,
                        });
                    }
                }
                _ => {}
            }
        }

        ActiveDrawer::Screens {
            selected,
            action_input,
        } => {
            if let Some(mut act_buf) = action_input {
                match key.code {
                    KeyCode::Esc => {
                        state.active_drawer = Some(ActiveDrawer::Screens {
                            selected,
                            action_input: None,
                        });
                    }
                    KeyCode::Backspace => {
                        act_buf.pop();
                        state.active_drawer = Some(ActiveDrawer::Screens {
                            selected,
                            action_input: Some(act_buf),
                        });
                    }
                    KeyCode::Enter => {
                        let raw = act_buf.trim().to_string();
                        if let (Some(conv_id), Some(scr)) = (
                            state.conversation_id.clone(),
                            state.tool_screens.get(selected).cloned(),
                        ) {
                            if !raw.is_empty() {
                                let payload: Value = serde_json::from_str(&raw)
                                    .unwrap_or_else(|_| json!({ "action": raw }));
                                let c = client.clone();
                                let tx = bg_tx.clone();
                                tokio::spawn(async move {
                                    match c
                                        .post_tool_screen_action(&conv_id, &scr.call_id, payload)
                                        .await
                                    {
                                        Ok(_) => {
                                            let _ = tx.send(BgEvent::Notice(format!(
                                                "Sent screen action to {}",
                                                scr.call_id
                                            )));
                                        }
                                        Err(e) => {
                                            let _ = tx.send(BgEvent::Notice(format!(
                                                "Screen action failed: {e}"
                                            )));
                                        }
                                    }
                                });
                            }
                        }
                        state.active_drawer = Some(ActiveDrawer::Screens {
                            selected,
                            action_input: None,
                        });
                    }
                    KeyCode::Char(c) if !ctrl && !c.is_control() => {
                        act_buf.push(c);
                        state.active_drawer = Some(ActiveDrawer::Screens {
                            selected,
                            action_input: Some(act_buf),
                        });
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }

            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Screens {
                        selected: selected.saturating_sub(1),
                        action_input: None,
                    });
                }
                KeyCode::Down => {
                    if selected + 1 < state.tool_screens.len() {
                        state.active_drawer = Some(ActiveDrawer::Screens {
                            selected: selected + 1,
                            action_input: None,
                        });
                    }
                }
                KeyCode::Enter => {
                    if state.tool_screens.get(selected).is_some() {
                        state.active_drawer = Some(ActiveDrawer::Screens {
                            selected,
                            action_input: Some(String::new()),
                        });
                    }
                }
                KeyCode::Char('o' | 'O') => {
                    if let Some(scr) = state.tool_screens.get(selected) {
                        if scr.uri.starts_with("http://") || scr.uri.starts_with("https://") {
                            let _ = open_url_in_browser(&scr.uri);
                        }
                    }
                }
                _ => {}
            }
        }

        ActiveDrawer::Plan {
            revision_idx,
            scroll,
            action_idx,
        } => {
            let num_actions = 3usize; // 0=Edit in $EDITOR, 1=Save PLAN.md, 2=Execute in Chat
            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Plan {
                        revision_idx,
                        scroll: scroll.saturating_sub(2),
                        action_idx,
                    });
                }
                KeyCode::Down => {
                    state.active_drawer = Some(ActiveDrawer::Plan {
                        revision_idx,
                        scroll: scroll + 2,
                        action_idx,
                    });
                }
                KeyCode::Char('[') | KeyCode::Left => {
                    state.active_drawer = Some(ActiveDrawer::Plan {
                        revision_idx: revision_idx.saturating_sub(1),
                        scroll: 0,
                        action_idx,
                    });
                }
                KeyCode::Char(']') | KeyCode::Right => {
                    if revision_idx + 1 < state.plans.len() {
                        state.active_drawer = Some(ActiveDrawer::Plan {
                            revision_idx: revision_idx + 1,
                            scroll: 0,
                            action_idx,
                        });
                    }
                }
                KeyCode::Tab => {
                    state.active_drawer = Some(ActiveDrawer::Plan {
                        revision_idx,
                        scroll,
                        action_idx: (action_idx + 1) % num_actions,
                    });
                }
                KeyCode::Char('e' | 'E') => {
                    let idx = revision_idx.min(state.plans.len().saturating_sub(1));
                    if let Some(plan) = state.plans.get(idx).cloned() {
                        if let Some(edited) = edit_content_in_external_editor(
                            "plan.md",
                            &plan.markdown,
                            terminal,
                            guard,
                        ) {
                            if let Some(p_mut) = state.plans.get_mut(idx) {
                                p_mut.markdown = edited;
                            }
                            state.set_notice("Updated plan markdown");
                        }
                        return KeyOutcome::SuspendEditorFinished;
                    }
                }
                KeyCode::Char('s' | 'S') => {
                    let idx = revision_idx.min(state.plans.len().saturating_sub(1));
                    if let Some(plan) = state.plans.get(idx) {
                        let out = Path::new(&state.workdir).join("PLAN.md");
                        match std::fs::write(&out, &plan.markdown) {
                            Ok(()) => state.set_notice(format!("Saved plan to {}", out.display())),
                            Err(e) => state.set_notice(format!("Save error: {e}")),
                        }
                    }
                }
                KeyCode::Enter => {
                    let idx = revision_idx.min(state.plans.len().saturating_sub(1));
                    if let Some(plan) = state.plans.get(idx).cloned() {
                        match action_idx {
                            0 => {
                                if let Some(edited) = edit_content_in_external_editor(
                                    "plan.md",
                                    &plan.markdown,
                                    terminal,
                                    guard,
                                ) {
                                    if let Some(p_mut) = state.plans.get_mut(idx) {
                                        p_mut.markdown = edited;
                                    }
                                    state.set_notice("Updated plan markdown");
                                }
                                return KeyOutcome::SuspendEditorFinished;
                            }
                            1 => {
                                let out = Path::new(&state.workdir).join("PLAN.md");
                                match std::fs::write(&out, &plan.markdown) {
                                    Ok(()) => {
                                        state.set_notice(format!("Saved plan to {}", out.display()))
                                    }
                                    Err(e) => state.set_notice(format!("Save error: {e}")),
                                }
                            }
                            _ => {
                                state.active_drawer = None;
                                dispatch_user_prompt(
                                    state,
                                    client,
                                    format!(
                                        "Proceed with executing Plan v{} ({}):\n\n{}",
                                        plan.revision, plan.title, plan.markdown
                                    ),
                                    active_stream_task,
                                    turn_tx,
                                    bg_tx,
                                );
                            }
                        }
                    }
                }
                _ => {}
            }
        }

        ActiveDrawer::Diff {
            selected_file,
            scroll,
            viewing_history,
            action_idx,
            confirm_revert,
            commit_input,
        } => {
            if let Some(mut msg_buf) = commit_input {
                match key.code {
                    KeyCode::Esc => {
                        state.active_drawer = Some(ActiveDrawer::Diff {
                            selected_file,
                            scroll,
                            viewing_history,
                            action_idx,
                            confirm_revert: false,
                            commit_input: None,
                        });
                    }
                    KeyCode::Backspace => {
                        msg_buf.pop();
                        state.active_drawer = Some(ActiveDrawer::Diff {
                            selected_file,
                            scroll,
                            viewing_history,
                            action_idx,
                            confirm_revert: false,
                            commit_input: Some(msg_buf),
                        });
                    }
                    KeyCode::Char('u' | 'U') if ctrl => {
                        msg_buf.clear();
                        state.active_drawer = Some(ActiveDrawer::Diff {
                            selected_file,
                            scroll,
                            viewing_history,
                            action_idx,
                            confirm_revert: false,
                            commit_input: Some(msg_buf),
                        });
                    }
                    KeyCode::Enter => {
                        let commit_msg = msg_buf.trim().to_string();
                        if !commit_msg.is_empty() {
                            if let Some(conv_id) = state.conversation_id.clone() {
                                let c = client.clone();
                                let tx = bg_tx.clone();
                                tokio::spawn(async move {
                                    match c
                                        .review_workspace_files(
                                            &conv_id,
                                            "commit",
                                            None,
                                            Some(&commit_msg),
                                        )
                                        .await
                                    {
                                        Ok(()) => {
                                            let _ = tx
                                                .send(BgEvent::Notice("Changes committed".into()));
                                            spawn_load_diff(c, conv_id, tx);
                                        }
                                        Err(e) => {
                                            let _ = tx.send(BgEvent::Notice(format!(
                                                "Commit failed: {e}"
                                            )));
                                        }
                                    }
                                });
                            }
                            state.active_drawer = Some(ActiveDrawer::Diff {
                                selected_file: 0,
                                scroll: 0,
                                viewing_history: false,
                                action_idx: 0,
                                confirm_revert: false,
                                commit_input: None,
                            });
                        } else {
                            state.set_notice("Commit message cannot be empty");
                        }
                    }
                    KeyCode::Char(c) if !ctrl && !c.is_control() => {
                        msg_buf.push(c);
                        state.active_drawer = Some(ActiveDrawer::Diff {
                            selected_file,
                            scroll,
                            viewing_history,
                            action_idx,
                            confirm_revert: false,
                            commit_input: Some(msg_buf),
                        });
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }

            let cur_path_str = state.diff_files.get(selected_file).map(|f| f.path.clone());
            let cur_path = cur_path_str.as_ref().map(|p| vec![p.clone()]);
            let num_actions = 6usize; // 0=Commit, 1=Approve File, 2=Approve All, 3=Revert File, 4=Open $EDITOR, 5=History

            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => {
                    if confirm_revert {
                        state.active_drawer = Some(ActiveDrawer::Diff {
                            selected_file,
                            scroll,
                            viewing_history,
                            action_idx,
                            confirm_revert: false,
                            commit_input: None,
                        });
                    } else {
                        state.active_drawer = None;
                    }
                }
                KeyCode::Char('h' | 'H') => {
                    state.active_drawer = Some(ActiveDrawer::Diff {
                        selected_file,
                        scroll: 0,
                        viewing_history: !viewing_history,
                        action_idx: 5,
                        confirm_revert: false,
                        commit_input: None,
                    });
                }
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Diff {
                        selected_file,
                        scroll: scroll.saturating_sub(2),
                        viewing_history,
                        action_idx,
                        confirm_revert: false,
                        commit_input: None,
                    });
                }
                KeyCode::Down => {
                    state.active_drawer = Some(ActiveDrawer::Diff {
                        selected_file,
                        scroll: scroll + 2,
                        viewing_history,
                        action_idx,
                        confirm_revert: false,
                        commit_input: None,
                    });
                }
                KeyCode::PageUp => {
                    state.active_drawer = Some(ActiveDrawer::Diff {
                        selected_file,
                        scroll: scroll.saturating_sub(10),
                        viewing_history,
                        action_idx,
                        confirm_revert: false,
                        commit_input: None,
                    });
                }
                KeyCode::PageDown => {
                    state.active_drawer = Some(ActiveDrawer::Diff {
                        selected_file,
                        scroll: scroll + 10,
                        viewing_history,
                        action_idx,
                        confirm_revert: false,
                        commit_input: None,
                    });
                }
                KeyCode::Left | KeyCode::Char('[') => {
                    state.active_drawer = Some(ActiveDrawer::Diff {
                        selected_file: selected_file.saturating_sub(1),
                        scroll: 0,
                        viewing_history,
                        action_idx,
                        confirm_revert: false,
                        commit_input: None,
                    });
                }
                KeyCode::Right | KeyCode::Char(']') => {
                    if selected_file + 1 < state.diff_files.len() {
                        state.active_drawer = Some(ActiveDrawer::Diff {
                            selected_file: selected_file + 1,
                            scroll: 0,
                            viewing_history,
                            action_idx,
                            confirm_revert: false,
                            commit_input: None,
                        });
                    }
                }
                KeyCode::Tab => {
                    state.active_drawer = Some(ActiveDrawer::Diff {
                        selected_file,
                        scroll,
                        viewing_history,
                        action_idx: (action_idx + 1) % num_actions,
                        confirm_revert: false,
                        commit_input: None,
                    });
                }
                KeyCode::BackTab => {
                    state.active_drawer = Some(ActiveDrawer::Diff {
                        selected_file,
                        scroll,
                        viewing_history,
                        action_idx: (action_idx + num_actions - 1) % num_actions,
                        confirm_revert: false,
                        commit_input: None,
                    });
                }
                KeyCode::Char('r' | 'R') => {
                    if let Some(ref cid) = state.conversation_id {
                        spawn_load_diff(client.clone(), cid.clone(), bg_tx.clone());
                    }
                }
                KeyCode::Char('c' | 'C') => {
                    state.active_drawer = Some(ActiveDrawer::Diff {
                        selected_file,
                        scroll,
                        viewing_history,
                        action_idx: 0,
                        confirm_revert: false,
                        commit_input: Some(String::new()),
                    });
                }
                KeyCode::Char('a') => {
                    if let Some(ref cid) = state.conversation_id {
                        spawn_review_diff(
                            client.clone(),
                            cid.clone(),
                            "approve",
                            cur_path,
                            bg_tx.clone(),
                        );
                    }
                }
                KeyCode::Char('A') => {
                    if let Some(ref cid) = state.conversation_id {
                        spawn_review_diff(
                            client.clone(),
                            cid.clone(),
                            "approve",
                            None,
                            bg_tx.clone(),
                        );
                    }
                }
                KeyCode::Char('x') => {
                    if confirm_revert {
                        if let Some(ref cid) = state.conversation_id {
                            spawn_review_diff(
                                client.clone(),
                                cid.clone(),
                                "revert",
                                cur_path,
                                bg_tx.clone(),
                            );
                        }
                        state.active_drawer = Some(ActiveDrawer::Diff {
                            selected_file,
                            scroll,
                            viewing_history,
                            action_idx: 3,
                            confirm_revert: false,
                            commit_input: None,
                        });
                    } else {
                        state.active_drawer = Some(ActiveDrawer::Diff {
                            selected_file,
                            scroll,
                            viewing_history,
                            action_idx: 3,
                            confirm_revert: true,
                            commit_input: None,
                        });
                    }
                }
                KeyCode::Char('e' | 'E') => {
                    if let Some(ref rel_p) = cur_path_str {
                        let local_f = Path::new(&state.workdir).join(rel_p);
                        if let Ok(existing) = std::fs::read_to_string(&local_f) {
                            if let Some(edited) =
                                edit_content_in_external_editor(rel_p, &existing, terminal, guard)
                            {
                                let _ = std::fs::write(&local_f, &edited);
                                if let Some(ref cid) = state.conversation_id {
                                    spawn_load_diff(client.clone(), cid.clone(), bg_tx.clone());
                                }
                            }
                            return KeyOutcome::SuspendEditorFinished;
                        }
                    }
                }
                KeyCode::Enter => match action_idx {
                    0 => {
                        state.active_drawer = Some(ActiveDrawer::Diff {
                            selected_file,
                            scroll,
                            viewing_history,
                            action_idx: 0,
                            confirm_revert: false,
                            commit_input: Some(String::new()),
                        });
                    }
                    1 => {
                        if let Some(ref cid) = state.conversation_id {
                            spawn_review_diff(
                                client.clone(),
                                cid.clone(),
                                "approve",
                                cur_path,
                                bg_tx.clone(),
                            );
                        }
                    }
                    2 => {
                        if let Some(ref cid) = state.conversation_id {
                            spawn_review_diff(
                                client.clone(),
                                cid.clone(),
                                "approve",
                                None,
                                bg_tx.clone(),
                            );
                        }
                    }
                    3 => {
                        if confirm_revert {
                            if let Some(ref cid) = state.conversation_id {
                                spawn_review_diff(
                                    client.clone(),
                                    cid.clone(),
                                    "revert",
                                    cur_path,
                                    bg_tx.clone(),
                                );
                            }
                            state.active_drawer = Some(ActiveDrawer::Diff {
                                selected_file,
                                scroll,
                                viewing_history,
                                action_idx: 3,
                                confirm_revert: false,
                                commit_input: None,
                            });
                        } else {
                            state.active_drawer = Some(ActiveDrawer::Diff {
                                selected_file,
                                scroll,
                                viewing_history,
                                action_idx: 3,
                                confirm_revert: true,
                                commit_input: None,
                            });
                        }
                    }
                    4 => {
                        if let Some(ref rel_p) = cur_path_str {
                            let local_f = Path::new(&state.workdir).join(rel_p);
                            if let Ok(existing) = std::fs::read_to_string(&local_f) {
                                if let Some(edited) = edit_content_in_external_editor(
                                    rel_p, &existing, terminal, guard,
                                ) {
                                    let _ = std::fs::write(&local_f, &edited);
                                    if let Some(ref cid) = state.conversation_id {
                                        spawn_load_diff(client.clone(), cid.clone(), bg_tx.clone());
                                    }
                                }
                                return KeyOutcome::SuspendEditorFinished;
                            }
                        }
                    }
                    _ => {
                        state.active_drawer = Some(ActiveDrawer::Diff {
                            selected_file,
                            scroll: 0,
                            viewing_history: !viewing_history,
                            action_idx: 5,
                            confirm_revert: false,
                            commit_input: None,
                        });
                    }
                },
                _ => {}
            }
        }

        ActiveDrawer::Replay { scroll, action_idx } => match key.code {
            KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
            KeyCode::Up => {
                state.active_drawer = Some(ActiveDrawer::Replay {
                    scroll: scroll.saturating_sub(2),
                    action_idx,
                });
            }
            KeyCode::Down => {
                state.active_drawer = Some(ActiveDrawer::Replay {
                    scroll: scroll + 2,
                    action_idx,
                });
            }
            KeyCode::Left => {
                state.active_drawer = Some(ActiveDrawer::Replay {
                    scroll,
                    action_idx: if action_idx == 0 { 2 } else { action_idx - 1 },
                });
            }
            KeyCode::Right | KeyCode::Tab => {
                state.active_drawer = Some(ActiveDrawer::Replay {
                    scroll,
                    action_idx: (action_idx + 1) % 3,
                });
            }
            KeyCode::Char('r' | 'R') => {
                if let Some(ref cid) = state.conversation_id {
                    spawn_run_replay(client.clone(), cid.clone(), false, bg_tx.clone());
                    state.set_notice("Running deterministic replay...");
                }
            }
            KeyCode::Char('l' | 'L') => {
                if let Some(ref cid) = state.conversation_id {
                    spawn_run_replay(client.clone(), cid.clone(), true, bg_tx.clone());
                    state.set_notice("Running live LLM replay...");
                }
            }
            KeyCode::Char('x' | 'X') => {
                if let Some(ref cid) = state.conversation_id {
                    let c = client.clone();
                    let conv = cid.clone();
                    state.replay_report = None;
                    tokio::spawn(async move {
                        let _ = c.delete_replay(&conv).await;
                    });
                }
            }
            KeyCode::Enter => match action_idx {
                0 => {
                    if let Some(ref cid) = state.conversation_id {
                        spawn_run_replay(client.clone(), cid.clone(), false, bg_tx.clone());
                        state.set_notice("Running deterministic replay...");
                    } else {
                        state.set_notice("Start a conversation first to run replay");
                    }
                }
                1 => {
                    if let Some(ref cid) = state.conversation_id {
                        spawn_run_replay(client.clone(), cid.clone(), true, bg_tx.clone());
                        state.set_notice("Running live LLM replay...");
                    } else {
                        state.set_notice("Start a conversation first to run live replay");
                    }
                }
                _ => {
                    if let Some(ref cid) = state.conversation_id {
                        let c = client.clone();
                        let conv = cid.clone();
                        state.replay_report = None;
                        tokio::spawn(async move {
                            let _ = c.delete_replay(&conv).await;
                        });
                    }
                }
            },
            _ => {}
        },

        ActiveDrawer::Docs {
            selected,
            viewing_page,
        } => {
            if let Some((slug, content, scroll)) = viewing_page {
                match key.code {
                    KeyCode::Esc | KeyCode::Backspace | KeyCode::Char('q') => {
                        state.active_drawer = Some(ActiveDrawer::Docs {
                            selected,
                            viewing_page: None,
                        });
                    }
                    KeyCode::Up => {
                        state.active_drawer = Some(ActiveDrawer::Docs {
                            selected,
                            viewing_page: Some((slug, content, scroll.saturating_sub(2))),
                        });
                    }
                    KeyCode::Down => {
                        state.active_drawer = Some(ActiveDrawer::Docs {
                            selected,
                            viewing_page: Some((slug, content, scroll + 2)),
                        });
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }
            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Docs {
                        selected: selected.saturating_sub(1),
                        viewing_page: None,
                    });
                }
                KeyCode::Down => {
                    if selected + 1 < state.agent_docs.len() {
                        state.active_drawer = Some(ActiveDrawer::Docs {
                            selected: selected + 1,
                            viewing_page: None,
                        });
                    }
                }
                KeyCode::Enter => {
                    if let Some(doc) = state.agent_docs.get(selected) {
                        let slug = doc.effective_slug().to_string();
                        if !slug.is_empty() {
                            let c = client.clone();
                            let agent = state.agent.clone();
                            let tx = bg_tx.clone();
                            tokio::spawn(async move {
                                if let Ok(md) = c.get_agent_doc_page(&agent, &slug).await {
                                    let _ = tx.send(BgEvent::DocPageLoaded { slug, content: md });
                                }
                            });
                        }
                    }
                }
                _ => {}
            }
        }

        ActiveDrawer::Context { action_idx } => match key.code {
            KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
            KeyCode::Left => {
                state.active_drawer = Some(ActiveDrawer::Context {
                    action_idx: if action_idx == 0 { 2 } else { action_idx - 1 },
                });
            }
            KeyCode::Right | KeyCode::Tab => {
                state.active_drawer = Some(ActiveDrawer::Context {
                    action_idx: (action_idx + 1) % 3,
                });
            }
            KeyCode::Char('c' | 'C') => {
                if let Some(ref cid) = state.conversation_id {
                    spawn_compact(client.clone(), cid.clone(), bg_tx.clone());
                    state.set_notice("Compacting context window...");
                }
            }
            KeyCode::Enter => match action_idx {
                0 => {
                    if let Some(ref cid) = state.conversation_id {
                        spawn_compact(client.clone(), cid.clone(), bg_tx.clone());
                        state.set_notice("Compacting context window...");
                    } else {
                        state.set_notice("Start a conversation first to compact");
                    }
                }
                1 => open_models_drawer(state, client, bg_tx),
                _ => {
                    if let Some(ref cid) = state.conversation_id {
                        let c = client.clone();
                        let conv = cid.clone();
                        let tx = bg_tx.clone();
                        state.active_drawer = None;
                        tokio::spawn(async move {
                            if let Ok(summary) = c.fork_conversation(&conv, None, None).await {
                                let msgs = c
                                    .list_rich_messages(&summary.id)
                                    .await
                                    .map(|r| r.data)
                                    .unwrap_or_default();
                                let _ = tx.send(BgEvent::Forked {
                                    summary,
                                    messages: msgs,
                                });
                            }
                        });
                    }
                }
            },
            _ => {}
        },

        ActiveDrawer::Memory { selected } => {
            let mem_items = memory_and_pin_items(state);
            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Memory {
                        selected: selected.saturating_sub(1),
                    });
                }
                KeyCode::Down => {
                    if selected + 1 < mem_items.len() {
                        state.active_drawer = Some(ActiveDrawer::Memory {
                            selected: selected + 1,
                        });
                    }
                }
                KeyCode::Char('e' | 'E') => {
                    let mem_file = resolve_project_memory_path(&state.workdir);
                    let existing = std::fs::read_to_string(&mem_file)
                        .unwrap_or_else(|_| "# Project Memory & Instructions\n\n- \n".to_string());
                    let fname = mem_file
                        .file_name()
                        .and_then(|s| s.to_str())
                        .unwrap_or("AGENTS.md");
                    if let Some(edited) =
                        edit_content_in_external_editor(fname, &existing, terminal, guard)
                    {
                        let _ = std::fs::write(&mem_file, edited);
                        state.set_notice(format!("Saved {}", mem_file.display()));
                    }
                    return KeyOutcome::SuspendEditorFinished;
                }
                KeyCode::Char('p' | 'P') => {
                    if let (Some(conv_id), Some((msg_id, preview))) = (
                        state.conversation_id.clone(),
                        state.last_assistant_message_ref(),
                    ) {
                        let c = client.clone();
                        let tx = bg_tx.clone();
                        tokio::spawn(async move {
                            let _ = c.post_pin(&conv_id, &msg_id, Some(&preview)).await;
                            let (mem, pins) =
                                tokio::join!(c.get_memory(&conv_id), c.list_pins(&conv_id));
                            let _ = tx.send(BgEvent::MemoryAndPinsLoaded {
                                memory: mem.ok(),
                                pins: pins.unwrap_or_default(),
                            });
                            let _ = tx.send(BgEvent::Notice("Pinned latest message".into()));
                        });
                    }
                }
                KeyCode::Char('d' | 'D') => {
                    if let Some((Some(pin_msg_id), _)) = mem_items.get(selected) {
                        if let Some(conv_id) = state.conversation_id.clone() {
                            let mid = pin_msg_id.clone();
                            state.pins.retain(|p| p.message_id != mid);
                            let c = client.clone();
                            let tx = bg_tx.clone();
                            tokio::spawn(async move {
                                let _ = c.delete_pin(&conv_id, &mid).await;
                                let _ = tx.send(BgEvent::Notice("Unpinned message".into()));
                            });
                        }
                    }
                }
                KeyCode::Enter => {
                    if let Some((_, text)) = mem_items.get(selected) {
                        editor.insert_str(text);
                        state.active_drawer = None;
                    }
                }
                _ => {}
            }
        }

        ActiveDrawer::Previews { selected } => {
            let urls: Vec<String> = state
                .previews
                .values()
                .filter_map(|p| p.url.clone())
                .collect();
            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Previews {
                        selected: selected.saturating_sub(1),
                    });
                }
                KeyCode::Down => {
                    if selected + 1 < urls.len() {
                        state.active_drawer = Some(ActiveDrawer::Previews {
                            selected: selected + 1,
                        });
                    }
                }
                KeyCode::Enter | KeyCode::Char('o' | 'O') => {
                    if let Some(u) = urls.get(selected) {
                        let _ = open_url_in_browser(u);
                        state.set_notice(format!("Opened {u} in browser"));
                    }
                }
                KeyCode::Char('i' | 'I') => {
                    if let Some(u) = urls.get(selected) {
                        editor.insert_str(&format!("{u} "));
                        state.active_drawer = None;
                    }
                }
                _ => {}
            }
        }

        ActiveDrawer::Todos {
            selected,
            goal_input,
        } => {
            if let Some(mut g_buf) = goal_input {
                match key.code {
                    KeyCode::Esc => {
                        state.active_drawer = Some(ActiveDrawer::Todos {
                            selected,
                            goal_input: None,
                        });
                    }
                    KeyCode::Backspace => {
                        g_buf.pop();
                        state.active_drawer = Some(ActiveDrawer::Todos {
                            selected,
                            goal_input: Some(g_buf),
                        });
                    }
                    KeyCode::Enter => {
                        let g = g_buf.trim().to_string();
                        state.goal = if g.is_empty() { None } else { Some(g) };
                        state.active_drawer = Some(ActiveDrawer::Todos {
                            selected,
                            goal_input: None,
                        });
                    }
                    KeyCode::Char(c) if !ctrl && !c.is_control() => {
                        g_buf.push(c);
                        state.active_drawer = Some(ActiveDrawer::Todos {
                            selected,
                            goal_input: Some(g_buf),
                        });
                    }
                    _ => {}
                }
                return KeyOutcome::Continue;
            }

            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Todos {
                        selected: selected.saturating_sub(1),
                        goal_input: None,
                    });
                }
                KeyCode::Down => {
                    if selected + 1 < state.todos.len() {
                        state.active_drawer = Some(ActiveDrawer::Todos {
                            selected: selected + 1,
                            goal_input: None,
                        });
                    }
                }
                KeyCode::Char('g' | 'G') => {
                    state.active_drawer = Some(ActiveDrawer::Todos {
                        selected,
                        goal_input: Some(state.goal.clone().unwrap_or_default()),
                    });
                }
                KeyCode::Enter => {
                    if let Some(todo) = state.todos.get(selected).cloned() {
                        state.active_drawer = None;
                        dispatch_user_prompt(
                            state,
                            client,
                            format!("Focus on completing task: {}", todo.title),
                            active_stream_task,
                            turn_tx,
                            bg_tx,
                        );
                    }
                }
                _ => {}
            }
        }

        ActiveDrawer::Trace { scroll } => match key.code {
            KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
            KeyCode::Up => {
                state.active_drawer = Some(ActiveDrawer::Trace {
                    scroll: scroll.saturating_sub(2),
                });
            }
            KeyCode::Down => {
                state.active_drawer = Some(ActiveDrawer::Trace { scroll: scroll + 2 });
            }
            _ => {}
        },

        ActiveDrawer::HistorySearch {
            mut query,
            selected,
        } => {
            let matches = filtered_prompt_history(editor, &query);
            match key.code {
                KeyCode::Esc => {
                    if !query.is_empty() {
                        query.clear();
                        state.active_drawer =
                            Some(ActiveDrawer::HistorySearch { query, selected: 0 });
                    } else {
                        state.active_drawer = None;
                    }
                }
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::HistorySearch {
                        query,
                        selected: selected.saturating_sub(1),
                    });
                }
                KeyCode::Down => {
                    if selected + 1 < matches.len() {
                        state.active_drawer = Some(ActiveDrawer::HistorySearch {
                            query,
                            selected: selected + 1,
                        });
                    }
                }
                KeyCode::Backspace => {
                    query.pop();
                    state.active_drawer = Some(ActiveDrawer::HistorySearch { query, selected: 0 });
                }
                KeyCode::Char('u' | 'U') if ctrl => {
                    query.clear();
                    state.active_drawer = Some(ActiveDrawer::HistorySearch { query, selected: 0 });
                }
                KeyCode::Tab => {
                    if let Some(chosen) = matches.get(selected) {
                        editor.insert_str(chosen);
                        state.active_drawer = None;
                    }
                }
                KeyCode::Enter => {
                    if let Some(chosen) = matches.get(selected) {
                        editor.set_text(chosen.clone());
                        state.active_drawer = None;
                    }
                }
                KeyCode::Char(c) if !ctrl && !c.is_control() => {
                    query.push(c);
                    state.active_drawer = Some(ActiveDrawer::HistorySearch { query, selected: 0 });
                }
                _ => {}
            }
        }

        ActiveDrawer::Copy { selected } => {
            let cands = latest_turn_copy_candidates(state);
            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Copy {
                        selected: selected.saturating_sub(1),
                    });
                }
                KeyCode::Down => {
                    if selected + 1 < cands.len() {
                        state.active_drawer = Some(ActiveDrawer::Copy {
                            selected: selected + 1,
                        });
                    }
                }
                KeyCode::Char(ch @ '1'..='9') => {
                    let idx = (ch as usize) - ('1' as usize);
                    if let Some(chosen) = cands.get(idx) {
                        match copy_text_to_clipboard(&chosen.content) {
                            Ok(b) => state.set_notice(format!("Copied {} to {b}", chosen.label)),
                            Err(e) => state.set_notice(format!("Copy error: {e}")),
                        }
                        state.active_drawer = None;
                    }
                }
                KeyCode::Enter | KeyCode::Char('c' | 'C') => {
                    if let Some(chosen) = cands.get(selected) {
                        match copy_text_to_clipboard(&chosen.content) {
                            Ok(b) => state.set_notice(format!("Copied {} to {b}", chosen.label)),
                            Err(e) => state.set_notice(format!("Copy error: {e}")),
                        }
                        state.active_drawer = None;
                    }
                }
                _ => {}
            }
        }

        ActiveDrawer::Doctor {
            selected,
            daemon_latency_ms,
        } => {
            let rows = build_doctor_rows(state, daemon_latency_ms);
            match key.code {
                KeyCode::Esc | KeyCode::Char('q') => state.active_drawer = None,
                KeyCode::Up => {
                    state.active_drawer = Some(ActiveDrawer::Doctor {
                        selected: selected.saturating_sub(1),
                        daemon_latency_ms,
                    });
                }
                KeyCode::Down => {
                    if selected + 1 < rows.len() {
                        state.active_drawer = Some(ActiveDrawer::Doctor {
                            selected: selected + 1,
                            daemon_latency_ms,
                        });
                    }
                }
                KeyCode::Char('r' | 'R') => {
                    open_doctor_drawer(state, client, bg_tx);
                    state.set_notice("Re-running /doctor health checks...");
                }
                KeyCode::Char('c' | 'C') | KeyCode::Enter => {
                    let report = rows
                        .iter()
                        .map(|r| {
                            let st = if r.ok {
                                "OK"
                            } else if r.warn {
                                "WARN"
                            } else {
                                "FAIL"
                            };
                            format!("[{st:<4}] {}: {}", r.label, r.detail)
                        })
                        .collect::<Vec<_>>()
                        .join("\n");
                    if let Ok(b) = copy_text_to_clipboard(&report) {
                        state.set_notice(format!("Copied /doctor report to {b}"));
                    }
                }
                _ => {}
            }
        }

        ActiveDrawer::Help => {
            if key.code == KeyCode::Esc || key.code == KeyCode::Char('q') {
                state.active_drawer = None;
            }
        }
    }

    KeyOutcome::Continue
}

#[allow(clippy::too_many_arguments)]
fn execute_submission(
    submitted: String,
    state: &mut AppState,
    editor: &mut ComposerEditor,
    intercept_mode: &mut PromptInterceptMode,
    active_voice_recorder: &mut Option<LiveVoiceRecorder>,
    client: &mut TideHttpClient,
    active_stream_task: &mut Option<JoinHandle<()>>,
    turn_tx: &mpsc::UnboundedSender<TideSseEnvelope>,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
    terminal: &mut Terminal<CrosstermBackend<io::Stdout>>,
) -> KeyOutcome {
    let trimmed = submitted.trim();

    // Instant `# <rule>` project memory append (Claude Code style, zero LLM wait!)
    if let Some(mem_rule) = trimmed.strip_prefix('#') {
        let rule_txt = mem_rule.trim();
        if rule_txt.is_empty() {
            state.set_notice("Usage: # <project rule> (e.g. # Always use pnpm instead of npm)");
            return KeyOutcome::Continue;
        }
        match append_project_memory_rule(&state.workdir, rule_txt) {
            Ok(path) => {
                let fname = path
                    .file_name()
                    .and_then(|s| s.to_str())
                    .unwrap_or("AGENTS.md");
                state.set_notice(format!("Saved rule to {fname}: {rule_txt}"));
            }
            Err(e) => state.set_notice(e),
        }
        return KeyOutcome::Continue;
    }

    // Instant local `!command` shell escape (zero LLM token cost!)
    if let Some(shell_cmd) = trimmed.strip_prefix('!') {
        let cmd_str = shell_cmd.trim().to_string();
        if cmd_str.is_empty() {
            state.set_notice("Usage: !<shell command> (e.g. !git status -sb)");
            return KeyOutcome::Continue;
        }
        state.set_notice(format!("Running `{cmd_str}`..."));
        let wd = state.workdir.clone();
        let tx = bg_tx.clone();
        tokio::spawn(async move {
            let fut = tokio::process::Command::new("bash")
                .arg("-lc")
                .arg(&cmd_str)
                .current_dir(&wd)
                .output();
            match tokio::time::timeout(Duration::from_secs(30), fut).await {
                Ok(Ok(out)) => {
                    let mut combined = String::from_utf8_lossy(&out.stdout).to_string();
                    let stderr_s = String::from_utf8_lossy(&out.stderr);
                    if !stderr_s.trim().is_empty() {
                        if !combined.is_empty() && !combined.ends_with('\n') {
                            combined.push('\n');
                        }
                        combined.push_str(&stderr_s);
                    }
                    let code = out.status.code().unwrap_or(-1);
                    let _ = tx.send(BgEvent::LocalShellFinished {
                        command: cmd_str,
                        output: combined,
                        exit_code: code,
                    });
                }
                Ok(Err(e)) => {
                    let _ = tx.send(BgEvent::LocalShellFinished {
                        command: cmd_str,
                        output: format!("exec error: {e}"),
                        exit_code: 127,
                    });
                }
                Err(_) => {
                    let _ = tx.send(BgEvent::LocalShellFinished {
                        command: cmd_str,
                        output: "Timed out after 30s".into(),
                        exit_code: 124,
                    });
                }
            }
        });
        return KeyOutcome::Continue;
    }

    if let Some(rest) = trimmed.strip_prefix('/') {
        let mut parts = rest.splitn(2, char::is_whitespace);
        let cmd = parts.next().unwrap_or("").to_lowercase();
        let arg = parts.next().map(str::trim).unwrap_or("");

        // Quick prompt shortcut `/1`..`/9`
        if cmd.len() == 1 && arg.is_empty() {
            if let Some(digit) = cmd.chars().next().and_then(|c| c.to_digit(10)) {
                if (1..=9).contains(&digit) {
                    if let Some(qp) = state.quick_prompts().get((digit - 1) as usize) {
                        let msg = qp.effective_message().to_string();
                        dispatch_user_prompt(
                            state,
                            client,
                            msg,
                            active_stream_task,
                            turn_tx,
                            bg_tx,
                        );
                        return KeyOutcome::Continue;
                    }
                }
            }
        }

        match cmd.as_str() {
            "quit" | "exit" | "q" => return KeyOutcome::Quit,
            "new" => {
                if let Some(t) = active_stream_task.take() {
                    t.abort();
                }
                state.reset_conversation();
                state.set_notice("Started a new conversation");
                return KeyOutcome::Continue;
            }
            "clear" => {
                state.turns.clear();
                state.local_shell_blocks.clear();
                state.chat_scroll_from_bottom = 0;
                state.anchor_latest_turn = false;
                let _ = terminal.clear();
                state.set_notice("Cleared chat stage");
                return KeyOutcome::Continue;
            }
            "config" | "menu" | "settings" => {
                state.active_drawer = Some(ActiveDrawer::ControlCenter {
                    tab: if cmd == "menu" { 0 } else { 1 },
                    selected: 0,
                });
                return KeyOutcome::Continue;
            }
            "permissions" => {
                state.active_drawer = Some(ActiveDrawer::ControlCenter {
                    tab: 2,
                    selected: 0,
                });
                return KeyOutcome::Continue;
            }
            "help" | "?" => {
                state.active_drawer = Some(ActiveDrawer::Help);
                return KeyOutcome::Continue;
            }
            "apps" | "switch" | "agent" => {
                let c = client.clone();
                let tx = bg_tx.clone();
                if state.available_agents.is_empty() {
                    let ag = state.agent.clone();
                    let wd = state.workdir.clone();
                    let bu = state.base_url.clone();
                    spawn_bootstrap(c, bu, ag, wd, tx);
                }
                let idx = state
                    .available_agents
                    .iter()
                    .position(|a| a.id == state.agent)
                    .unwrap_or(0);
                state.active_drawer = Some(ActiveDrawer::Apps {
                    selected: idx,
                    action_idx: 0,
                    install_path_input: None,
                });
                return KeyOutcome::Continue;
            }
            "secrets" | "secret" => {
                open_secrets_drawer(state, client, bg_tx);
                return KeyOutcome::Continue;
            }
            "reload" => {
                trigger_hot_reload_current_app(state, client, bg_tx);
                return KeyOutcome::Continue;
            }
            "sessions" | "history" => {
                state.sessions_filter_query = arg.to_string();
                let q = if arg.is_empty() {
                    None
                } else {
                    Some(arg.to_string())
                };
                spawn_refresh_git_diff_stat(state.workdir.clone(), bg_tx.clone());
                spawn_refresh_conversations(
                    client.clone(),
                    state.agent.clone(),
                    q,
                    None,
                    false,
                    bg_tx.clone(),
                );
                state.active_drawer = Some(ActiveDrawer::Sessions {
                    selected: 0,
                    searching: false,
                    action_menu_open: false,
                    action_idx: 0,
                    confirm_delete: false,
                    inline_rename: None,
                });
                return KeyOutcome::Continue;
            }
            "files" | "open" => {
                if !arg.is_empty()
                    && state
                        .workspace_files
                        .iter()
                        .any(|f| !f.is_directory() && f.path == arg)
                {
                    open_files_drawer(state, FilesDrawerPurpose::Browse);
                    spawn_read_workspace_file(
                        client.clone(),
                        state.conversation_id.clone(),
                        state.workdir.clone(),
                        arg.to_string(),
                        bg_tx.clone(),
                    );
                } else {
                    state.files_filter_query = arg.to_string();
                    state.active_drawer = Some(ActiveDrawer::Files {
                        selected: 0,
                        searching: true,
                        purpose: FilesDrawerPurpose::Browse,
                        multi_selected: BTreeSet::new(),
                        viewing_file: None,
                        custom_path_input: None,
                    });
                }
                return KeyOutcome::Continue;
            }
            "cd" | "workdir" => {
                if !arg.is_empty() {
                    let candidate = if Path::new(arg).is_absolute() {
                        PathBuf::from(arg)
                    } else {
                        Path::new(&state.workdir).join(arg)
                    };
                    match std::fs::canonicalize(&candidate) {
                        Ok(canon) if canon.is_dir() => {
                            switch_active_workdir(
                                state,
                                client,
                                canon.to_string_lossy().to_string(),
                                bg_tx,
                                terminal,
                            );
                        }
                        _ => state.set_notice(format!("Directory not found: {arg}")),
                    }
                } else {
                    spawn_inspect_workdir(
                        client.clone(),
                        state.workdir.clone(),
                        true,
                        bg_tx.clone(),
                    );
                }
                return KeyOutcome::Continue;
            }
            "git-init" => {
                let c = client.clone();
                let wd = state.workdir.clone();
                let tx = bg_tx.clone();
                tokio::spawn(async move {
                    match c.init_workspace_git(&wd).await {
                        Ok(res) => {
                            let branch = res
                                .git
                                .and_then(|g| g.branch)
                                .or_else(|| Some("main".into()));
                            let _ = tx.send(BgEvent::GitInitialized { branch });
                        }
                        Err(e) => {
                            let _ = tx.send(BgEvent::Notice(format!("git init failed: {e}")));
                        }
                    }
                });
                return KeyOutcome::Continue;
            }
            "attach" => {
                if !state.has_attachments_feature() {
                    state.set_notice("Attachments are disabled by this app's manifest");
                    return KeyOutcome::Continue;
                }
                if arg.is_empty() {
                    open_files_drawer(state, FilesDrawerPurpose::Attach);
                } else {
                    let clean_arg = arg.trim_start_matches('@');
                    spawn_upload_attachment(
                        client.clone(),
                        state.workdir.clone(),
                        PathBuf::from(clean_arg),
                        bg_tx.clone(),
                    );
                }
                return KeyOutcome::Continue;
            }
            "unattach" => {
                state.pending_attachments.clear();
                state.set_notice("Cleared staged attachments");
                return KeyOutcome::Continue;
            }
            "transcribe" => {
                if arg.is_empty() {
                    open_files_drawer(state, FilesDrawerPurpose::Transcribe);
                } else {
                    let clean = arg.trim_start_matches('@');
                    spawn_transcribe_file(
                        client.clone(),
                        state.workdir.clone(),
                        clean,
                        bg_tx.clone(),
                    );
                    state.set_notice("Transcribing audio via /v1/audio/transcriptions...");
                }
                return KeyOutcome::Continue;
            }
            "rewind" | "undo" => {
                let last = state.turns.len().saturating_sub(1);
                state.active_drawer = Some(ActiveDrawer::Rewind {
                    selected: last,
                    action_idx: 0,
                });
                return KeyOutcome::Continue;
            }
            "queue" => {
                state.active_drawer = Some(ActiveDrawer::Queue {
                    selected: 0,
                    action_idx: 0,
                });
                return KeyOutcome::Continue;
            }
            "bg" | "subagents" => {
                if let Some(ref cid) = state.conversation_id {
                    spawn_load_tasks_and_runs(client.clone(), cid.clone(), bg_tx.clone());
                }
                state.active_drawer = Some(ActiveDrawer::Background {
                    selected: 0,
                    viewing_subagent: None,
                });
                return KeyOutcome::Continue;
            }
            "connect" | "connectors" | "mcp" => {
                let preferred = if cmd == "mcp" && state.connectors.is_empty() {
                    Some(2)
                } else {
                    None
                };
                open_connectors_drawer(state, client, bg_tx, preferred);
                return KeyOutcome::Continue;
            }
            "kb" | "knowledge" => {
                spawn_load_knowledge(client.clone(), None, bg_tx.clone());
                state.active_drawer = Some(ActiveDrawer::Knowledge {
                    selected_kb: 0,
                    selected_doc: 0,
                    action_idx: 0,
                    input_box: None,
                    hits: Vec::new(),
                });
                return KeyOutcome::Continue;
            }
            "docs" => {
                let c = client.clone();
                let ag = state.agent.clone();
                let tx = bg_tx.clone();
                tokio::spawn(async move {
                    if let Ok(list) = c.list_agent_docs(&ag).await {
                        let _ = tx.send(BgEvent::DocsLoaded(list));
                    }
                });
                state.active_drawer = Some(ActiveDrawer::Docs {
                    selected: 0,
                    viewing_page: None,
                });
                return KeyOutcome::Continue;
            }
            "screens" => {
                state.active_drawer = Some(ActiveDrawer::Screens {
                    selected: 0,
                    action_input: None,
                });
                return KeyOutcome::Continue;
            }
            "replay" => {
                if let Some(ref cid) = state.conversation_id {
                    let c = client.clone();
                    let conv = cid.clone();
                    let tx = bg_tx.clone();
                    tokio::spawn(async move {
                        if let Ok(rep) = c.get_replay(&conv).await {
                            let _ = tx.send(BgEvent::ReplayLoaded(rep));
                        }
                    });
                }
                state.active_drawer = Some(ActiveDrawer::Replay {
                    scroll: 0,
                    action_idx: 0,
                });
                return KeyOutcome::Continue;
            }
            "usage" | "whoami" | "quota" | "account" => {
                open_account_drawer(state, client, bg_tx);
                return KeyOutcome::Continue;
            }
            "skills" => {
                let c = client.clone();
                let agent = state.agent.clone();
                let tx = bg_tx.clone();
                tokio::spawn(async move {
                    if let Ok(list) = c.list_skills(&agent).await {
                        let _ = tx.send(BgEvent::SkillsLoaded(list));
                    }
                });
                let start_tab = if state.user_skills.is_empty() { 1 } else { 0 };
                state.active_drawer = Some(ActiveDrawer::Skills {
                    tab: start_tab,
                    selected: 0,
                    action_idx: 0,
                    form: None,
                });
                return KeyOutcome::Continue;
            }
            "snippets" => {
                if let Some(save_body) = arg.strip_prefix("save ") {
                    let body = save_body.trim().to_string();
                    if !body.is_empty() {
                        state.active_drawer = Some(ActiveDrawer::Snippets {
                            selected: 0,
                            action_idx: 2,
                            form: Some(SnippetFormDraft {
                                focused_field: 0,
                                id: None,
                                title: String::new(),
                                body,
                            }),
                        });
                        return KeyOutcome::Continue;
                    }
                }
                let c = client.clone();
                let agent = state.agent.clone();
                let tx = bg_tx.clone();
                tokio::spawn(async move {
                    if let Ok(list) = c.list_snippets(&agent).await {
                        let _ = tx.send(BgEvent::SnippetsLoaded(list));
                    }
                });
                state.active_drawer = Some(ActiveDrawer::Snippets {
                    selected: 0,
                    action_idx: 0,
                    form: None,
                });
                return KeyOutcome::Continue;
            }
            "memory" | "pins" => {
                if let Some(ref cid) = state.conversation_id {
                    let c = client.clone();
                    let conv = cid.clone();
                    let tx = bg_tx.clone();
                    tokio::spawn(async move {
                        let (mem, pins) = tokio::join!(c.get_memory(&conv), c.list_pins(&conv));
                        let _ = tx.send(BgEvent::MemoryAndPinsLoaded {
                            memory: mem.ok(),
                            pins: pins.unwrap_or_default(),
                        });
                    });
                }
                state.active_drawer = Some(ActiveDrawer::Memory { selected: 0 });
                return KeyOutcome::Continue;
            }
            "pin" => {
                if let (Some(conv_id), Some((msg_id, preview))) = (
                    state.conversation_id.clone(),
                    state.last_assistant_message_ref(),
                ) {
                    let c = client.clone();
                    let tx = bg_tx.clone();
                    tokio::spawn(async move {
                        match c.post_pin(&conv_id, &msg_id, Some(&preview)).await {
                            Ok(()) => {
                                let _ = tx
                                    .send(BgEvent::Notice("Pinned last assistant message".into()));
                            }
                            Err(e) => {
                                let _ = tx.send(BgEvent::Notice(format!("Pin failed: {e}")));
                            }
                        }
                    });
                } else {
                    state.set_notice("No assistant message to pin yet");
                }
                return KeyOutcome::Continue;
            }
            "good" | "bad" => {
                let rating = if cmd == "good" { "up" } else { "down" };
                if let (Some(conv_id), Some((msg_id, _))) = (
                    state.conversation_id.clone(),
                    state.last_assistant_message_ref(),
                ) {
                    let c = client.clone();
                    let tx = bg_tx.clone();
                    tokio::spawn(async move {
                        match c.post_feedback(&conv_id, &msg_id, rating).await {
                            Ok(()) => {
                                let _ = tx
                                    .send(BgEvent::Notice(format!("Recorded feedback ({rating})")));
                            }
                            Err(e) => {
                                let _ = tx.send(BgEvent::Notice(format!("Feedback error: {e}")));
                            }
                        }
                    });
                } else {
                    state.set_notice("No assistant message to rate yet");
                }
                return KeyOutcome::Continue;
            }
            "previews" => {
                state.active_drawer = Some(ActiveDrawer::Previews { selected: 0 });
                return KeyOutcome::Continue;
            }
            "rename" => {
                if let Some(ref cid) = state.conversation_id.clone() {
                    if arg.is_empty() {
                        editor.set_text(state.title.clone());
                        *intercept_mode = PromptInterceptMode::RenameSession {
                            conversation_id: cid.clone(),
                        };
                    } else {
                        let new_title = arg.to_string();
                        state.title = new_title.clone();
                        let c = client.clone();
                        let conv = cid.clone();
                        let tx = bg_tx.clone();
                        tokio::spawn(async move {
                            let _ = c
                                .patch_conversation(&conv, Some(&new_title), None, None)
                                .await;
                            let _ = tx.send(BgEvent::Notice("Session renamed".into()));
                        });
                    }
                } else {
                    state.set_notice("No active session to rename");
                }
                return KeyOutcome::Continue;
            }
            "mode" | "modes" => {
                if arg.is_empty() {
                    let modes = state.available_modes();
                    if modes.is_empty() {
                        state.set_notice("This application uses a single conversational mode");
                    } else {
                        let idx = modes
                            .iter()
                            .position(|m| m.id.eq_ignore_ascii_case(&state.mode))
                            .unwrap_or(0);
                        state.active_drawer = Some(ActiveDrawer::ControlCenter {
                            tab: 2,
                            selected: idx,
                        });
                    }
                } else {
                    state.mode = arg.to_lowercase();
                    patch_active_mode(state, client);
                    state.set_notice(format!("Mode switched to `{}`", capitalize(&state.mode)));
                }
                return KeyOutcome::Continue;
            }
            "model" | "models" => {
                if arg.is_empty() {
                    open_models_drawer(state, client, bg_tx);
                } else {
                    apply_selected_model(state, client, arg.to_string());
                }
                return KeyOutcome::Continue;
            }
            "effort" => {
                let next = if arg.is_empty() {
                    match state.reasoning_effort.as_str() {
                        "" | "none" => "low",
                        "low" => "medium",
                        "medium" => "high",
                        _ => "none",
                    }
                } else {
                    arg
                };
                state.reasoning_effort = if next == "none" {
                    String::new()
                } else {
                    next.to_string()
                };
                if let Some(ref cid) = state.conversation_id {
                    let c = client.clone();
                    let conv = cid.clone();
                    let eff = state.reasoning_effort.clone();
                    tokio::spawn(async move {
                        let _ = c.patch_conversation(&conv, None, None, Some(&eff)).await;
                    });
                }
                let label = if state.reasoning_effort.is_empty() {
                    "default"
                } else {
                    &state.reasoning_effort
                };
                state.set_notice(format!("Reasoning effort: {label}"));
                return KeyOutcome::Continue;
            }
            "plan" | "plans" => {
                let last_idx = state.plans.len().saturating_sub(1);
                state.active_drawer = Some(ActiveDrawer::Plan {
                    revision_idx: last_idx,
                    scroll: 0,
                    action_idx: 0,
                });
                return KeyOutcome::Continue;
            }
            "diff" | "changes" => {
                if let Some(ref cid) = state.conversation_id {
                    spawn_load_diff(client.clone(), cid.clone(), bg_tx.clone());
                }
                state.active_drawer = Some(ActiveDrawer::Diff {
                    selected_file: 0,
                    scroll: 0,
                    viewing_history: false,
                    action_idx: 0,
                    confirm_revert: false,
                    commit_input: None,
                });
                return KeyOutcome::Continue;
            }
            "context" | "tokens" => {
                if let Some(ref cid) = state.conversation_id {
                    spawn_load_context(client.clone(), cid.clone(), bg_tx.clone());
                }
                state.active_drawer = Some(ActiveDrawer::Context { action_idx: 0 });
                return KeyOutcome::Continue;
            }
            "todos" | "tasks" => {
                state.active_drawer = Some(ActiveDrawer::Todos {
                    selected: 0,
                    goal_input: None,
                });
                return KeyOutcome::Continue;
            }
            "trace" | "steps" => {
                state.active_drawer = Some(ActiveDrawer::Trace { scroll: 0 });
                return KeyOutcome::Continue;
            }
            "compact" => {
                if let Some(ref cid) = state.conversation_id {
                    spawn_compact(client.clone(), cid.clone(), bg_tx.clone());
                    state.set_notice("Compacting conversation context...");
                } else {
                    state.set_notice("No active conversation to compact");
                }
                return KeyOutcome::Continue;
            }
            "fork" => {
                if let Some(ref cid) = state.conversation_id {
                    let c = client.clone();
                    let conv = cid.clone();
                    let tx = bg_tx.clone();
                    let title = if arg.is_empty() {
                        None
                    } else {
                        Some(arg.to_string())
                    };
                    tokio::spawn(async move {
                        match c.fork_conversation(&conv, None, title.as_deref()).await {
                            Ok(summary) => {
                                let msgs = c
                                    .list_rich_messages(&summary.id)
                                    .await
                                    .map(|r| r.data)
                                    .unwrap_or_default();
                                let _ = tx.send(BgEvent::Forked {
                                    summary,
                                    messages: msgs,
                                });
                            }
                            Err(e) => {
                                let _ = tx.send(BgEvent::Notice(format!("Fork failed: {e}")));
                            }
                        }
                    });
                } else {
                    state.set_notice("No active conversation to fork");
                }
                return KeyOutcome::Continue;
            }
            "export" => {
                if let Some(ref cid) = state.conversation_id {
                    let c = client.clone();
                    let conv = cid.clone();
                    let out_path = if arg.is_empty() {
                        format!("{}-{}.md", state.agent, &conv[..conv.len().min(8)])
                    } else {
                        arg.to_string()
                    };
                    let tx = bg_tx.clone();
                    tokio::spawn(async move {
                        match c.export_conversation(&conv, "markdown").await {
                            Ok(md) => match tokio::fs::write(&out_path, md).await {
                                Ok(()) => {
                                    let _ = tx.send(BgEvent::Exported { path: out_path });
                                }
                                Err(e) => {
                                    let _ = tx.send(BgEvent::Notice(format!("Write failed: {e}")));
                                }
                            },
                            Err(e) => {
                                let _ = tx.send(BgEvent::Notice(format!("Export failed: {e}")));
                            }
                        }
                    });
                } else {
                    state.set_notice("No active conversation to export");
                }
                return KeyOutcome::Continue;
            }
            "cancel" | "stop" => {
                cancel_active_turn(state, client, active_stream_task, bg_tx);
                return KeyOutcome::Continue;
            }
            "status" | "doctor" => {
                open_doctor_drawer(state, client, bg_tx);
                return KeyOutcome::Continue;
            }
            "provider" => {
                handle_provider_command(arg, state, client, bg_tx);
                return KeyOutcome::Continue;
            }
            "copy" => {
                open_copy_drawer(state);
                return KeyOutcome::Continue;
            }
            "voice" | "dictate" | "mic" => {
                start_live_voice_recording(active_voice_recorder, state);
                return KeyOutcome::Continue;
            }
            "prompts" | "history-search" => {
                state.active_drawer = Some(ActiveDrawer::HistorySearch {
                    query: arg.to_string(),
                    selected: 0,
                });
                return KeyOutcome::Continue;
            }
            "init" => {
                let target_file = resolve_project_memory_path(&state.workdir);
                let fname = target_file
                    .file_name()
                    .and_then(|s| s.to_str())
                    .unwrap_or("AGENTS.md");
                let init_prompt = format!(
                    "Analyze this repository's structure, build/test/lint commands, key modules, and architectural conventions, then create or update `{fname}` in the workspace root with a concise, high-signal project guide for coding agents."
                );
                dispatch_user_prompt(
                    state,
                    client,
                    init_prompt,
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                );
                return KeyOutcome::Continue;
            }
            "login" => {
                let tokens: Vec<&str> = arg.split_whitespace().collect();
                if tokens.is_empty() {
                    open_account_drawer(state, client, bg_tx);
                } else if tokens[0].eq_ignore_ascii_case("browser")
                    || tokens[0].eq_ignore_ascii_case("nzela")
                {
                    trigger_browser_nzela_login(state, client, bg_tx);
                } else if tokens.len() == 1 && tokens[0].starts_with("nz_") {
                    let api_key = tokens[0].to_string();
                    let c = client.clone();
                    let (local_uid, _, _) = local_developer_identity();
                    let uid = state
                        .me
                        .as_ref()
                        .and_then(|m| m.user.as_ref())
                        .map(|u| u.id.clone())
                        .unwrap_or(local_uid);
                    let tx = bg_tx.clone();
                    tokio::spawn(async move {
                        match c
                            .put_account_session(&uid, None, Some(&api_key), None, None)
                            .await
                        {
                            Ok(_) => {
                                let _ = tx.send(BgEvent::Notice(format!(
                                    "Linked Nzela API key on account `{uid}`"
                                )));
                            }
                            Err(e) => {
                                let _ =
                                    tx.send(BgEvent::Notice(format!("Account session error: {e}")));
                            }
                        }
                    });
                } else {
                    let mut stored = load_stored_auth();
                    if tokens.len() == 1 {
                        if tokens[0].starts_with("http://") || tokens[0].starts_with("https://") {
                            let url = normalize_base_url(tokens[0]);
                            stored.base_url = Some(url.clone());
                            state.base_url = url.clone();
                            client.set_auth(url, stored.token.clone());
                        } else {
                            stored.token = Some(tokens[0].to_string());
                            client.set_auth(state.base_url.clone(), stored.token.clone());
                        }
                    } else {
                        let url = normalize_base_url(tokens[0]);
                        let tok = tokens[1].to_string();
                        stored.base_url = Some(url.clone());
                        stored.token = Some(tok.clone());
                        state.base_url = url.clone();
                        client.set_auth(url, Some(tok));
                    }
                    let _ = save_stored_auth(&stored);
                    spawn_bootstrap(
                        client.clone(),
                        state.base_url.clone(),
                        state.agent.clone(),
                        state.workdir.clone(),
                        bg_tx.clone(),
                    );
                    state.set_notice("Saved credentials & reconnecting...");
                }
                return KeyOutcome::Continue;
            }
            _ => {
                if let Some(tpl) = find_agent_slash_template(state, &cmd) {
                    let expanded = if arg.is_empty() {
                        tpl
                    } else {
                        format!("{tpl}\n\n{arg}")
                    };
                    dispatch_user_prompt(
                        state,
                        client,
                        expanded,
                        active_stream_task,
                        turn_tx,
                        bg_tx,
                    );
                    return KeyOutcome::Continue;
                }
            }
        }
    }

    dispatch_user_prompt(state, client, submitted, active_stream_task, turn_tx, bg_tx);
    KeyOutcome::Continue
}

fn switch_active_workdir(
    state: &mut AppState,
    client: &TideHttpClient,
    new_workdir: String,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
    _terminal: &mut Terminal<CrosstermBackend<io::Stdout>>,
) {
    state.workdir = new_workdir.clone();
    state.git_branch = detect_local_git_branch(Path::new(&new_workdir));
    state.git_is_repo = state.git_branch.is_some();
    state.permission_rules = load_permission_rules(&new_workdir);
    spawn_refresh_git_diff_stat(new_workdir.clone(), bg_tx.clone());
    state.reset_conversation();

    let c = client.clone();
    let tx = bg_tx.clone();
    let wd_clone = new_workdir.clone();
    tokio::spawn(async move {
        if let Ok((files, git)) = c.list_local_workspace_files(&wd_clone, None).await {
            let is_repo = git.as_ref().map(|g| g.is_repo);
            let _ = tx.send(BgEvent::WorkspaceFilesLoaded {
                files,
                git_branch: git.and_then(|g| g.branch),
                git_is_repo: is_repo,
            });
        }
    });

    state.set_notice(format!(
        "Switched workspace to {}",
        abbreviate_workdir(&new_workdir)
    ));
}

fn dispatch_user_prompt(
    state: &mut AppState,
    client: &TideHttpClient,
    prompt: String,
    active_stream_task: &mut Option<JoinHandle<()>>,
    turn_tx: &mpsc::UnboundedSender<TideSseEnvelope>,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) {
    append_prompt_history(&prompt);
    let ws_paths: Vec<String> = state
        .workspace_files
        .iter()
        .filter(|f| !f.is_directory())
        .map(|f| f.path.clone())
        .collect();
    let wire_content = expand_smart_mentions(&prompt, &state.workdir, &ws_paths);

    let cid = make_client_message_id();
    let attachments = std::mem::take(&mut state.pending_attachments);
    let client_tools = state.advertised_client_tools();
    let mode = if state.mode.trim().is_empty()
        || !state
            .available_modes()
            .iter()
            .any(|m| m.id.eq_ignore_ascii_case(&state.mode))
    {
        None
    } else {
        Some(state.mode.clone())
    };

    if state.status == RuntimeStatus::Running {
        if let Some(conv_id) = state.conversation_id.clone() {
            let pos = state.queue.len() + 1;
            state.queue.push(crate::protocol::TideQueueItem {
                id: cid.clone(),
                message: prompt.clone(),
                position: pos,
                status: Some("queued".into()),
                client_message_id: Some(cid.clone()),
                inject: false,
                attachment_count: Some(attachments.len()),
            });
            let c = client.clone();
            let tx = bg_tx.clone();
            tokio::spawn(async move {
                if let Err(e) = c
                    .post_message_queued(
                        &conv_id,
                        PostMessageParams {
                            content: wire_content,
                            mode,
                            mid_turn_mode: Some("queue".into()),
                            supersede_approvals: false,
                            client_message_id: Some(cid),
                            attachments,
                            client_tools,
                        },
                    )
                    .await
                {
                    let _ = tx.send(BgEvent::Notice(format!("Queue failed: {e}")));
                }
            });
            return;
        }
    }

    if let Some(prev) = active_stream_task.take() {
        prev.abort();
    }

    let supersede = state.pending_interaction.is_some();
    state.start_optimistic_turn_with_attachments(prompt, attachments.clone());

    let c = client.clone();
    let sse_tx = turn_tx.clone();
    let done_tx = bg_tx.clone();

    if let Some(conv_id) = state.conversation_id.clone() {
        *active_stream_task = Some(tokio::spawn(async move {
            let res = c
                .stream_message(
                    &conv_id,
                    PostMessageParams {
                        content: wire_content,
                        mode,
                        mid_turn_mode: None,
                        supersede_approvals: supersede,
                        client_message_id: Some(cid),
                        attachments,
                        client_tools,
                    },
                    sse_tx,
                )
                .await;
            let _ = done_tx.send(BgEvent::StreamFinished { error: res.err() });
        }));
    } else {
        let agent = state.agent.clone();
        let model = Some(state.model.clone()).filter(|m| !m.trim().is_empty());
        let workdir = if state.is_coding_app() {
            Some(state.workdir.clone())
        } else {
            None
        };
        *active_stream_task = Some(tokio::spawn(async move {
            let res = c
                .stream_create_conversation(
                    CreateConversationParams {
                        agent,
                        model,
                        title: None,
                        workdir,
                        mode,
                        message: Some(wire_content),
                        client_message_id: Some(cid),
                        attachments,
                        client_tools,
                        context: None,
                    },
                    sse_tx,
                )
                .await;
            let _ = done_tx.send(BgEvent::StreamFinished { error: res.err() });
        }));
    }
}

#[allow(clippy::too_many_arguments)]
fn approve_plan_and_switch_build(
    state: &mut AppState,
    client: &TideHttpClient,
    target_conv: Option<String>,
    approval_id: &str,
    edited_content: Option<String>,
    active_stream_task: &mut Option<JoinHandle<()>>,
    turn_tx: &mpsc::UnboundedSender<TideSseEnvelope>,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) {
    let next_mode = if state
        .available_modes()
        .iter()
        .any(|m| m.id.eq_ignore_ascii_case("build"))
    {
        state.mode = "build".to_string();
        Some("build".to_string())
    } else {
        None
    };
    for plan in &mut state.plans {
        if plan.approval_id == approval_id {
            if let Some(ref md) = edited_content {
                plan.markdown = md.clone();
                plan.status = PlanRevisionStatus::EditedAndApproved;
            } else {
                plan.status = PlanRevisionStatus::Approved;
            }
        }
    }
    submit_approval_decision(
        state,
        client,
        target_conv,
        approval_id,
        ApprovalDecisionPayload::Approve {
            reason: None,
            answer: edited_content.map(Value::String),
            mode: next_mode,
        },
        active_stream_task,
        turn_tx,
        bg_tx,
    );
}

#[allow(clippy::too_many_arguments)]
fn submit_approval_decision(
    state: &mut AppState,
    client: &TideHttpClient,
    target_conv: Option<String>,
    approval_id: &str,
    payload: ApprovalDecisionPayload,
    active_stream_task: &mut Option<JoinHandle<()>>,
    turn_tx: &mpsc::UnboundedSender<TideSseEnvelope>,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) {
    let Some(main_conv_id) = state.conversation_id.clone() else {
        return;
    };
    state.handled_approval_ids.insert(approval_id.to_string());
    state.pending_interaction = None;
    state.status = RuntimeStatus::Running;

    let effective_conv = target_conv.unwrap_or_else(|| main_conv_id.clone());
    let is_child_subagent = effective_conv != main_conv_id;

    if is_child_subagent {
        // Resolve the child sub-agent approval directly on its `{conv}~{run}` conversation,
        // and ensure we are following the main conversation's SSE stream until settled!
        let c = client.clone();
        let aid = approval_id.to_string();
        let done_tx = bg_tx.clone();
        let stream_running = active_stream_task
            .as_ref()
            .is_some_and(|h| !h.is_finished());
        if !stream_running {
            let c_follow = client.clone();
            let main_cid = main_conv_id.clone();
            let since = state.last_seq;
            let sse_tx = turn_tx.clone();
            let finish_tx = bg_tx.clone();
            *active_stream_task = Some(tokio::spawn(async move {
                let res = c_follow
                    .follow_conversation_events(&main_cid, since, "settled", sse_tx)
                    .await;
                let _ = finish_tx.send(BgEvent::StreamFinished { error: res.err() });
            }));
        }
        tokio::spawn(async move {
            if let Err(e) = c
                .decide_approval_non_streaming(&effective_conv, &aid, payload)
                .await
            {
                let _ = done_tx.send(BgEvent::Notice(format!("Sub-agent approval error: {e}")));
            }
        });
        return;
    }

    if let Some(prev) = active_stream_task.take() {
        prev.abort();
    }

    let c = client.clone();
    let aid = approval_id.to_string();
    let sse_tx = turn_tx.clone();
    let done_tx = bg_tx.clone();
    *active_stream_task = Some(tokio::spawn(async move {
        let res = c
            .stream_approval(&effective_conv, &aid, payload, sse_tx)
            .await;
        let _ = done_tx.send(BgEvent::StreamFinished { error: res.err() });
    }));
}

fn cancel_active_turn(
    state: &mut AppState,
    client: &TideHttpClient,
    active_stream_task: &mut Option<JoinHandle<()>>,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) {
    if let Some(task) = active_stream_task.take() {
        task.abort();
    }
    state.status = RuntimeStatus::Idle;
    state.active_turn_has_todos = false;
    state.pending_interaction = None;
    if let Some(turn) = state.turns.last_mut() {
        if turn.status == TurnLifecycle::Running {
            turn.status = TurnLifecycle::Interrupted;
            turn.duration_ms = Some(turn.started_at.elapsed().as_millis() as u64);
            for step in &mut turn.steps {
                if let AgentStepItem::Tool(t) = step {
                    if t.status == StepStatus::Running {
                        t.status = StepStatus::Cancelled;
                        t.duration_ms = Some(t.started_at.elapsed().as_millis() as u64);
                    }
                }
            }
        }
    }
    if let Some(conv_id) = state.conversation_id.clone() {
        let c = client.clone();
        let tx = bg_tx.clone();
        tokio::spawn(async move {
            let _ = c.cancel_conversation(&conv_id).await;
            let _ = tx.send(BgEvent::Notice("Turn cancelled".into()));
        });
    }
}

fn edit_content_in_external_editor(
    filename_hint: &str,
    content: &str,
    terminal: &mut Terminal<CrosstermBackend<io::Stdout>>,
    guard: &mut Option<TerminalGuard>,
) -> Option<String> {
    let ext = Path::new(filename_hint)
        .extension()
        .and_then(|e| e.to_str())
        .unwrap_or("md");
    let tmp_path = std::env::temp_dir().join(format!("tidecode-edit-{}.{ext}", std::process::id()));
    std::fs::write(&tmp_path, content).ok()?;

    let _ = terminal.clear();
    drop(guard.take());
    restore_tty_sync();

    let editor_cmd = std::env::var("VISUAL")
        .or_else(|_| std::env::var("EDITOR"))
        .unwrap_or_else(|_| "nano".to_string());

    let status = Command::new(&editor_cmd)
        .arg(&tmp_path)
        .status()
        .or_else(|_| Command::new("vi").arg(&tmp_path).status());

    *guard = TerminalGuard::enter().ok();
    let _ = terminal.clear();

    let edited = if status.is_ok_and(|s| s.success()) {
        std::fs::read_to_string(&tmp_path).ok()
    } else {
        None
    };
    let _ = std::fs::remove_file(&tmp_path);
    edited.filter(|s| !s.trim().is_empty())
}

#[allow(clippy::too_many_arguments)]
fn handle_bg_event(
    ev: BgEvent,
    banner_printed: &mut bool,
    state: &mut AppState,
    editor: &mut ComposerEditor,
    client: &mut TideHttpClient,
    active_stream_task: &mut Option<JoinHandle<()>>,
    turn_tx: &mpsc::UnboundedSender<TideSseEnvelope>,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
    _terminal: &mut Terminal<CrosstermBackend<io::Stdout>>,
    global_watch_task: &mut JoinHandle<()>,
    global_tx: &mpsc::UnboundedSender<TideSseEnvelope>,
) {
    match ev {
        BgEvent::Bootstrapped {
            refreshed_token,
            me,
            usage,
            agent_info,
            all_agents,
            connectors,
            mcp_servers,
            skills,
            snippets,
            docs,
            conversations,
            next_cursor,
            files,
            git_branch,
            git_is_repo,
        } => {
            if let Some((tok, label, uid)) = refreshed_token {
                client.set_auth(state.base_url.clone(), Some(tok.clone()));
                state.user_label = Some(label.clone());
                let mut stored = load_stored_auth();
                stored.base_url = Some(state.base_url.clone());
                stored.token = Some(tok);
                stored.user_name = Some(label);
                stored.user_id = Some(uid);
                let _ = save_stored_auth(&stored);
            }
            if let Some(profile) = me {
                if state.user_label.is_none() {
                    if let Some(ref u) = profile.user {
                        state.user_label = u.name.clone().or_else(|| Some(format!("@{}", u.id)));
                    }
                }
                state.me = Some(profile);
            }
            if let Some(u) = usage {
                state.user_usage = Some(u);
            }
            if !all_agents.is_empty() {
                state.available_agents = all_agents;
            }
            if let Some(info) = agent_info {
                if !info.id.is_empty() && info.id != state.agent {
                    state.agent = info.id.clone();
                }
                state.agent_info = Some(info);
                state.sync_mode_and_model_from_manifest();
            }
            state.connectors = connectors;
            state.mcp_servers = mcp_servers;
            state.user_skills = skills;
            state.snippets = snippets;
            state.agent_docs = docs;
            state.conversations = conversations;
            state.conversations_next_cursor = next_cursor;
            if !files.is_empty() {
                state.workspace_files = files;
            }
            state.git_is_repo = git_is_repo || state.git_branch.is_some();
            if let Some(b) = git_branch.filter(|s| !s.is_empty()) {
                state.git_branch = Some(b);
                state.git_is_repo = true;
            }

            *banner_printed = true;

            global_watch_task.abort();
            *global_watch_task =
                spawn_global_events_watcher(client.clone(), state.agent.clone(), global_tx.clone());
        }
        BgEvent::AppHotReloaded {
            info,
            connectors,
            skills,
            docs,
        } => {
            let name = info.name.clone();
            state.agent_info = Some(info);
            state.sync_mode_and_model_from_manifest();
            state.connectors = connectors;
            state.user_skills = skills;
            state.agent_docs = docs;
            state.set_notice(format!("Hot-reloaded {name} manifest"));
        }
        BgEvent::ConversationsLoaded {
            items,
            next_cursor,
            append,
        } => {
            if append {
                for item in items {
                    if !state.conversations.iter().any(|c| c.id == item.id) {
                        state.conversations.push(item);
                    }
                }
            } else {
                state.conversations = items;
            }
            state.conversations_next_cursor = next_cursor;
        }
        BgEvent::ContextLoaded {
            conversation_id,
            inspect,
        } => {
            if state.conversation_id.as_deref() == Some(conversation_id.as_str()) {
                state.apply_context_inspect(inspect);
            }
        }
        BgEvent::WorkspaceFilesLoaded {
            files,
            git_branch,
            git_is_repo,
        } => {
            state.workspace_files = files;
            if let Some(is_r) = git_is_repo {
                state.git_is_repo = is_r;
            }
            if let Some(b) = git_branch.filter(|s| !s.is_empty()) {
                state.git_branch = Some(b);
                state.git_is_repo = true;
            }
        }
        BgEvent::WorkdirInspected {
            workdir,
            parent,
            git_branch,
            git_is_repo,
            directories,
            open_drawer,
        } => {
            if workdir == state.workdir {
                state.git_is_repo = git_is_repo;
                if let Some(b) = git_branch.filter(|s| !s.is_empty()) {
                    state.git_branch = Some(b);
                }
            }
            if open_drawer {
                let rows = AppState::build_workdir_rows(parent.as_deref(), &directories);
                state.active_drawer = Some(ActiveDrawer::Workdir {
                    current_dir: workdir,
                    parent_dir: parent,
                    entries: rows,
                    selected: 0,
                });
            }
        }
        BgEvent::GitInitialized { branch } => {
            state.git_is_repo = true;
            state.git_branch = branch;
            state.set_notice("Initialized Git repository");
        }
        BgEvent::FileContentLoaded { path, content } => {
            let (sel, purp, multi) = match &state.active_drawer {
                Some(ActiveDrawer::Files {
                    selected,
                    purpose,
                    multi_selected,
                    ..
                }) => (*selected, purpose.clone(), multi_selected.clone()),
                _ => (0, FilesDrawerPurpose::Browse, BTreeSet::new()),
            };
            state.active_drawer = Some(ActiveDrawer::Files {
                selected: sel,
                searching: false,
                purpose: purp,
                multi_selected: multi,
                viewing_file: Some((path, content, 0)),
                custom_path_input: None,
            });
        }
        BgEvent::AttachmentUploaded(att) => {
            let name = att.name.clone();
            state.pending_attachments.push(att);
            state.set_notice(format!("Attached {name}"));
        }
        BgEvent::AudioTranscribed(txt) => {
            if txt.is_empty() {
                state.set_notice("No speech detected in audio");
            } else {
                editor.insert_str(&txt);
                state.set_notice("Transcribed audio into composer");
            }
        }
        BgEvent::TasksAndRunsLoaded { tasks, runs } => {
            for t in tasks {
                let tid = t.effective_id().to_string();
                if !tid.is_empty() {
                    state.background_tasks.insert(tid, t);
                }
            }
            if !runs.is_empty() {
                state.subagent_runs = runs;
            }
        }
        BgEvent::SubagentTranscriptLoaded {
            run_label,
            child_conversation,
            messages,
        } => {
            let sel = match state.active_drawer {
                Some(ActiveDrawer::Background { selected, .. }) => selected,
                _ => 0,
            };
            state.active_drawer = Some(ActiveDrawer::Background {
                selected: sel,
                viewing_subagent: Some((run_label, child_conversation, messages, 0)),
            });
        }
        BgEvent::ConnectorsAndMcpLoaded {
            connectors,
            mcp_servers,
        } => {
            state.connectors = connectors;
            state.mcp_servers = mcp_servers;
        }
        BgEvent::ConnectorFlowCompleted {
            connector_id,
            resume_approval,
        } => {
            state.set_notice(format!("Connected `{connector_id}`"));
            spawn_load_connectors_and_mcp(client.clone(), state.agent.clone(), bg_tx.clone());
            if let Some((target_conv, approval_id)) = resume_approval {
                submit_approval_decision(
                    state,
                    client,
                    target_conv,
                    &approval_id,
                    ApprovalDecisionPayload::Approve {
                        reason: None,
                        answer: None,
                        mode: None,
                    },
                    active_stream_task,
                    turn_tx,
                    bg_tx,
                );
            }
        }
        BgEvent::KnowledgeLoaded { kbs, docs } => {
            if !kbs.is_empty() {
                state.knowledge_bases = kbs;
            }
            state.kb_documents = docs;
        }
        BgEvent::KnowledgeSearchResults(found) => {
            if let Some(ActiveDrawer::Knowledge { hits, .. }) = &mut state.active_drawer {
                *hits = found;
            }
        }
        BgEvent::DocsLoaded(docs) => {
            state.agent_docs = docs;
        }
        BgEvent::DocPageLoaded { slug, content } => {
            let sel = match state.active_drawer {
                Some(ActiveDrawer::Docs { selected, .. }) => selected,
                _ => 0,
            };
            state.active_drawer = Some(ActiveDrawer::Docs {
                selected: sel,
                viewing_page: Some((slug, content, 0)),
            });
        }
        BgEvent::ReplayLoaded(rep) => {
            state.replay_report = Some(rep);
        }
        BgEvent::UsageLoaded { me, usage } => {
            if let Some(m) = me {
                state.me = Some(m);
            }
            if let Some(u) = usage {
                state.user_usage = Some(u);
            }
        }
        BgEvent::MemoryAndPinsLoaded { memory, pins } => {
            state.memory = memory;
            state.pins = pins;
        }
        BgEvent::SkillsLoaded(list) => {
            state.user_skills = list;
        }
        BgEvent::SnippetsLoaded(list) => {
            state.snippets = list;
        }
        BgEvent::DiffLoaded {
            files,
            raw_diff,
            history,
        } => {
            state.diff_files = files;
            state.raw_diff = raw_diff;
            state.file_history = history;
        }
        BgEvent::SessionHydrated {
            summary,
            messages,
            inspect,
        } => {
            state.reset_conversation();
            state.apply_conversation_summary(&summary);
            state.hydrate_from_rich_messages(&messages);
            if let Some(ctx) = inspect {
                state.apply_context_inspect(ctx);
            }
            let title = if state.title.trim().is_empty() {
                summary.id.as_str()
            } else {
                state.title.as_str()
            };
            state.set_notice(format!("Resumed session: {title}"));
            state.chat_scroll_from_bottom = 0;
            state.anchor_latest_turn = false;

            if summary.status == "running" {
                if let Some(prev) = active_stream_task.take() {
                    prev.abort();
                }
                let c = client.clone();
                let cid = summary.id.clone();
                let since = state.last_seq;
                let sse_tx = turn_tx.clone();
                let done_tx = bg_tx.clone();
                *active_stream_task = Some(tokio::spawn(async move {
                    let res = c
                        .follow_conversation_events(&cid, since, "settled", sse_tx)
                        .await;
                    let _ = done_tx.send(BgEvent::StreamFinished { error: res.err() });
                }));
            }
        }
        BgEvent::RewindForked {
            summary,
            messages,
            restored_prompt,
        } => {
            state.reset_conversation();
            state.apply_conversation_summary(&summary);
            state.hydrate_from_rich_messages(&messages);
            state.chat_scroll_from_bottom = 0;
            state.anchor_latest_turn = false;
            editor.set_text(restored_prompt);
            state.set_notice("Rewound timeline into forked branch - edit prompt & press Enter");
            spawn_refresh_conversations(
                client.clone(),
                state.agent.clone(),
                None,
                None,
                false,
                bg_tx.clone(),
            );
        }
        BgEvent::Compacted { conversation_id } => {
            state.set_notice("Context compacted");
            spawn_load_context(client.clone(), conversation_id, bg_tx.clone());
        }
        BgEvent::Forked { summary, messages } => {
            state.reset_conversation();
            state.apply_conversation_summary(&summary);
            state.hydrate_from_rich_messages(&messages);
            state.chat_scroll_from_bottom = 0;
            state.anchor_latest_turn = false;
            state.set_notice(format!(
                "Forked to {}",
                &summary.id[..summary.id.len().min(8)]
            ));
            spawn_refresh_conversations(
                client.clone(),
                state.agent.clone(),
                None,
                None,
                false,
                bg_tx.clone(),
            );
            spawn_load_context(client.clone(), summary.id, bg_tx.clone());
        }
        BgEvent::Exported { path } => {
            state.set_notice(format!("Exported Markdown to {path}"));
        }
        BgEvent::BrowserLoginFinished { token, user_label } => {
            if let Some(tok) = token {
                let mut stored = load_stored_auth();
                stored.base_url = Some(state.base_url.clone());
                stored.token = Some(tok.clone());
                stored.user_name = Some(user_label.clone());
                let _ = save_stored_auth(&stored);
                client.set_auth(state.base_url.clone(), Some(tok));
            }
            state.user_label = Some(user_label.clone());
            state.set_notice(format!("Signed in with Nzela ID ({user_label})"));
            spawn_bootstrap(
                client.clone(),
                state.base_url.clone(),
                state.agent.clone(),
                state.workdir.clone(),
                bg_tx.clone(),
            );
        }
        BgEvent::LocalShellFinished {
            command,
            output,
            exit_code,
        } => {
            state
                .local_shell_blocks
                .push((state.turns.len(), command, output, exit_code));
            state.chat_scroll_from_bottom = 0;
            spawn_refresh_git_diff_stat(state.workdir.clone(), bg_tx.clone());
            state.set_notice(format!("Shell command finished (exit {exit_code})"));
        }
        BgEvent::StreamFinished { error } => {
            if let Some(err_msg) = error {
                let (title, clean_msg, _) = crate::state::sanitize_provider_error("", &err_msg);
                state.status = RuntimeStatus::Error;
                state.active_turn_has_todos = false;
                if let Some(turn) = state.turns.last_mut() {
                    if turn.status == TurnLifecycle::Running {
                        turn.rescue_swallowed_final_text();
                        turn.status = TurnLifecycle::Errored;
                        turn.error_title = Some(title.clone());
                        turn.error_message = Some(clean_msg);
                        turn.duration_ms = Some(turn.started_at.elapsed().as_millis() as u64);
                    }
                }
                state.set_notice(title);
            } else {
                if state.status == RuntimeStatus::Running && state.pending_interaction.is_none() {
                    state.status = RuntimeStatus::Idle;
                    state.active_turn_has_todos = false;
                    if let Some(turn) = state.turns.last_mut() {
                        if turn.status == TurnLifecycle::Running {
                            turn.rescue_swallowed_final_text();
                            let stream_cut_mid_turn = turn.ended_iso.is_none()
                                && turn.lead_in_text.trim().is_empty()
                                && turn.trailing_text.trim().is_empty();
                            turn.status = if stream_cut_mid_turn {
                                TurnLifecycle::Interrupted
                            } else {
                                TurnLifecycle::Completed
                            };
                            turn.duration_ms = Some(turn.effective_duration_ms());
                        }
                    }
                }
                if let Some(ref cid) = state.conversation_id {
                    spawn_load_context(client.clone(), cid.clone(), bg_tx.clone());
                    if state.is_coding_app() {
                        let c = client.clone();
                        let conv = cid.clone();
                        let tx = bg_tx.clone();
                        tokio::spawn(async move {
                            if let Ok(files) = c.list_session_files(&conv).await {
                                if !files.is_empty() {
                                    let _ = tx.send(BgEvent::WorkspaceFilesLoaded {
                                        files,
                                        git_branch: None,
                                        git_is_repo: None,
                                    });
                                }
                            }
                        });
                    }
                }
                spawn_refresh_git_diff_stat(state.workdir.clone(), bg_tx.clone());
                spawn_refresh_conversations(
                    client.clone(),
                    state.agent.clone(),
                    None,
                    None,
                    false,
                    bg_tx.clone(),
                );
            }
        }
        BgEvent::GatewayModelsLoaded(models) => {
            if !models.is_empty() {
                let on_tide_dev = is_tide_dev_runtime_url(client.base_url());
                if on_tide_dev && !models.iter().any(|m| m == &state.model) {
                    let chosen = models[0].clone();
                    state.model = chosen.clone();
                    if let Some(ref conv_id) = state.conversation_id {
                        let c = client.clone();
                        let cid = conv_id.clone();
                        tokio::spawn(async move {
                            let _ = c.patch_conversation(&cid, None, Some(&chosen), None).await;
                        });
                    }
                }
                state.gateway_models = models;
            }
        }
        BgEvent::McpProbesLoaded(probes) => {
            for (k, v) in probes {
                state.mcp_probes.insert(k, v);
            }
        }
        BgEvent::McpSingleProbeLoaded { server_id, result } => {
            let summary = if result.ok {
                format!("MCP `{server_id}` ready ({} tools)", result.tool_count)
            } else {
                format!(
                    "MCP `{server_id}` error: {}",
                    result.error.as_deref().unwrap_or("connection failed")
                )
            };
            state.mcp_probes.insert(server_id, result);
            state.set_notice(summary);
        }
        BgEvent::McpDraftProbed { ok, summary } => {
            if let Some(ActiveDrawer::Connectors { custom_form, .. }) = &mut state.active_drawer {
                custom_form.probe_summary = Some((ok, summary.clone()));
            }
            state.set_notice(summary);
        }
        BgEvent::GhCliStatusLoaded(login) => {
            state.gh_cli_login = login;
        }
        BgEvent::AppSecretsLoaded(secrets) => {
            state.app_secrets = secrets;
        }
        BgEvent::GitDiffStatLoaded(stat) => {
            state.git_diff_stat = stat;
        }
        BgEvent::DoctorPingLoaded(lat) => {
            if let Some(ActiveDrawer::Doctor {
                daemon_latency_ms, ..
            }) = &mut state.active_drawer
            {
                *daemon_latency_ms = lat;
            }
        }
        BgEvent::Notice(msg) => {
            state.set_notice(msg);
        }
    }
}

// ============================================================================
// Background Async Spawners
// ============================================================================

fn spawn_bootstrap(
    mut client: TideHttpClient,
    base_url: String,
    agent: String,
    workdir: String,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        let mut refreshed_token: Option<(String, String, String)> = None;
        let mut me_res = client.get_me().await;

        if me_res.as_ref().is_err_and(|e| e.contains("401")) {
            if let Some((new_tok, label, uid)) =
                try_mint_local_dev_token(&base_url, Path::new(&workdir))
            {
                client.set_auth(base_url.clone(), Some(new_tok.clone()));
                refreshed_token = Some((new_tok, label, uid));
                me_res = client.get_me().await;
            }
        }

        let (all_agents_res, agent_res, ws_inspect, ws_files) = tokio::join!(
            client.list_agents(),
            client.get_agent(&agent),
            client.inspect_local_workspace(&workdir),
            client.list_local_workspace_files(&workdir, None),
        );
        let all_agents = all_agents_res.unwrap_or_default();
        let agent_info = match agent_res {
            Ok(info) => Some(info),
            Err(_) => all_agents.first().cloned(),
        };
        let effective_agent = agent_info
            .as_ref()
            .map(|a| a.id.clone())
            .unwrap_or_else(|| agent.clone());

        let (connectors, mcp_servers, skills, snippets, docs, convs) = tokio::join!(
            client.list_connectors(&effective_agent),
            client.list_mcp_servers(),
            client.list_skills(&effective_agent),
            client.list_snippets(&effective_agent),
            client.list_agent_docs(&effective_agent),
            client.list_conversations(Some(&effective_agent), None, 50, None),
        );

        let me_opt = me_res.ok();
        let usage = if let Some(uid) = me_opt
            .as_ref()
            .and_then(|m| m.user.as_ref())
            .map(|u| u.id.as_str())
        {
            client.get_user_usage(uid).await.ok()
        } else {
            None
        };

        let gw_url = active_gateway_url_for_runtime(client.base_url());
        let gw_models = client.fetch_gateway_models(&gw_url).await;
        if !gw_models.is_empty() {
            let _ = tx.send(BgEvent::GatewayModelsLoaded(gw_models));
        }

        let (mut files, git) = ws_files.unwrap_or_default();
        if files.is_empty() {
            files = scan_local_files_fallback(Path::new(&workdir));
        }
        let inspect_git = ws_inspect.ok().and_then(|w| w.git);
        let git_is_repo = git
            .as_ref()
            .map(|g| g.is_repo)
            .or_else(|| inspect_git.as_ref().map(|g| g.is_repo))
            .unwrap_or(false);
        let git_branch = git
            .and_then(|g| g.branch)
            .or_else(|| inspect_git.and_then(|g| g.branch));
        let (conv_items, next_cursor) = convs.map(|p| (p.data, p.next_cursor)).unwrap_or_default();

        let _ = tx.send(BgEvent::Bootstrapped {
            refreshed_token,
            me: me_opt,
            usage,
            agent_info,
            all_agents,
            connectors: connectors.unwrap_or_default(),
            mcp_servers: mcp_servers.unwrap_or_default(),
            skills: skills.unwrap_or_default(),
            snippets: snippets.unwrap_or_default(),
            docs: docs.unwrap_or_default(),
            conversations: conv_items,
            next_cursor,
            files,
            git_branch,
            git_is_repo,
        });
    });
}

fn spawn_dev_hot_reload_watcher(
    client: TideHttpClient,
    agent_id: String,
    source_path: PathBuf,
    tx: mpsc::UnboundedSender<BgEvent>,
) -> JoinHandle<()> {
    tokio::spawn(async move {
        let mut last_mtime = compute_app_tree_mtime(&source_path);
        let mut interval = tokio::time::interval(Duration::from_millis(1200));
        loop {
            interval.tick().await;
            let cur = compute_app_tree_mtime(&source_path);
            if cur.is_some() && cur != last_mtime {
                last_mtime = cur;
                match client.reload_daemon_app(&agent_id).await {
                    Ok(_) => {
                        if let Ok(info) = client.get_agent(&agent_id).await {
                            let (conns, sk, docs) = tokio::join!(
                                client.list_connectors(&agent_id),
                                client.list_skills(&agent_id),
                                client.list_agent_docs(&agent_id),
                            );
                            let _ = tx.send(BgEvent::AppHotReloaded {
                                info,
                                connectors: conns.unwrap_or_default(),
                                skills: sk.unwrap_or_default(),
                                docs: docs.unwrap_or_default(),
                            });
                        }
                    }
                    Err(e) => {
                        let _ = tx.send(BgEvent::Notice(format!("app.yaml reload error: {e}")));
                    }
                }
            }
        }
    })
}

fn spawn_connector_browser_oauth(
    client: TideHttpClient,
    agent_id: String,
    connector_id: String,
    resume_approval: Option<(Option<String>, String)>,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        let (init, set_cookie) = match client
            .connect_connector_oauth_with_cookie(&agent_id, &connector_id, None)
            .await
        {
            Ok(pair) => pair,
            Err(e) => {
                let _ = tx.send(BgEvent::Notice(format!("Connect error: {e}")));
                return;
            }
        };
        let Some(auth_url) = init.authorize_url() else {
            let _ = tx.send(BgEvent::ConnectorFlowCompleted {
                connector_id,
                resume_approval,
            });
            return;
        };
        if let Err(e) =
            launch_set_cookie_seeded_oauth(auth_url, set_cookie.as_deref(), init.state.as_deref())
        {
            let _ = tx.send(BgEvent::Notice(e));
            return;
        }

        // Background poll for up to 80 seconds so returning from browser auto-completes!
        for _ in 0..40 {
            tokio::time::sleep(Duration::from_secs(2)).await;
            if let Ok(list) = client.list_connectors(&agent_id).await {
                if list
                    .iter()
                    .any(|c| c.id == connector_id && c.is_connected())
                {
                    let _ = tx.send(BgEvent::ConnectorFlowCompleted {
                        connector_id,
                        resume_approval,
                    });
                    return;
                }
            }
        }
    });
}

fn spawn_managed_mcp_browser_oauth(
    client: TideHttpClient,
    agent_id: String,
    server_id: String,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        match client.start_mcp_server_oauth(&server_id).await {
            Ok((auth_url, st, cookie)) => {
                if let Err(e) = launch_set_cookie_seeded_oauth(
                    &auth_url,
                    cookie.as_deref(),
                    if st.is_empty() { None } else { Some(&st) },
                ) {
                    let _ = tx.send(BgEvent::Notice(e));
                    return;
                }
                let _ = tx.send(BgEvent::Notice(format!(
                    "Complete authorization for `{server_id}` in your browser..."
                )));
                for _ in 0..40 {
                    tokio::time::sleep(Duration::from_secs(2)).await;
                    if let Ok(pr) = client.test_mcp_server_typed(&server_id).await {
                        if pr.ok {
                            let _ = tx.send(BgEvent::McpSingleProbeLoaded {
                                server_id: server_id.clone(),
                                result: pr,
                            });
                            spawn_load_connectors_and_mcp(client, agent_id, tx);
                            return;
                        }
                    }
                }
            }
            Err(e) => {
                let _ = tx.send(BgEvent::Notice(format!("MCP OAuth error: {e}")));
            }
        }
    });
}

fn spawn_load_connectors_and_mcp(
    client: TideHttpClient,
    agent: String,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        let (conns, mcp, catalog_tools) = tokio::join!(
            client.list_connectors(&agent),
            client.list_mcp_servers(),
            client.fetch_agent_mcp_tools(&agent),
        );
        if let Ok(probes) = catalog_tools {
            if !probes.is_empty() {
                let _ = tx.send(BgEvent::McpProbesLoaded(probes));
            }
        }
        let _ = tx.send(BgEvent::ConnectorsAndMcpLoaded {
            connectors: conns.unwrap_or_default(),
            mcp_servers: mcp.unwrap_or_default(),
        });
        let tx_gh = tx.clone();
        tokio::task::spawn_blocking(move || {
            let login = read_local_gh_cli_login();
            let _ = tx_gh.send(BgEvent::GhCliStatusLoaded(login));
        });
    });
}

fn spawn_load_knowledge(
    client: TideHttpClient,
    target_kb: Option<String>,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        let kbs = client.list_knowledge_bases().await.unwrap_or_default();
        let kb_id = target_kb.or_else(|| kbs.first().map(|k| k.id.clone()));
        let docs = if let Some(ref id) = kb_id {
            client.list_kb_documents(id).await.unwrap_or_default()
        } else {
            Vec::new()
        };
        let _ = tx.send(BgEvent::KnowledgeLoaded { kbs, docs });
    });
}

fn spawn_run_replay(
    client: TideHttpClient,
    conversation_id: String,
    live: bool,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        match client.run_replay(&conversation_id, live).await {
            Ok(rep) => {
                let _ = tx.send(BgEvent::ReplayLoaded(rep));
            }
            Err(e) => {
                let _ = tx.send(BgEvent::Notice(format!("Replay failed: {e}")));
            }
        }
    });
}

fn spawn_load_usage(client: TideHttpClient, tx: mpsc::UnboundedSender<BgEvent>) {
    tokio::spawn(async move {
        let me = client.get_me().await.ok();
        let usage = if let Some(uid) = me
            .as_ref()
            .and_then(|m| m.user.as_ref())
            .map(|u| u.id.as_str())
        {
            client.get_user_usage(uid).await.ok()
        } else {
            None
        };
        let _ = tx.send(BgEvent::UsageLoaded { me, usage });
    });
}

fn spawn_refresh_conversations(
    client: TideHttpClient,
    agent: String,
    query: Option<String>,
    cursor: Option<String>,
    append: bool,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        if let Ok(page) = client
            .list_conversations(Some(&agent), query.as_deref(), 50, cursor.as_deref())
            .await
        {
            let _ = tx.send(BgEvent::ConversationsLoaded {
                items: page.data,
                next_cursor: page.next_cursor,
                append,
            });
        }
    });
}

fn spawn_inspect_workdir(
    client: TideHttpClient,
    workdir: String,
    open_drawer: bool,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        match client.inspect_local_workspace(&workdir).await {
            Ok(resp) => {
                let is_repo = resp.git.as_ref().is_some_and(|g| g.is_repo);
                let _ = tx.send(BgEvent::WorkdirInspected {
                    workdir: resp.workdir,
                    parent: resp.parent,
                    git_branch: resp.git.and_then(|g| g.branch),
                    git_is_repo: is_repo,
                    directories: resp.directories,
                    open_drawer,
                });
            }
            Err(_) => {
                let p = Path::new(&workdir);
                let parent = p.parent().map(|par| par.to_string_lossy().to_string());
                let mut dirs = Vec::new();
                if let Ok(rd) = std::fs::read_dir(p) {
                    for entry in rd.flatten() {
                        if let Ok(ft) = entry.file_type() {
                            let name = entry.file_name().to_string_lossy().to_string();
                            if ft.is_dir() && !name.starts_with('.') {
                                let full = entry.path();
                                let is_git = full.join(".git").exists();
                                dirs.push(TideWorkspaceDirectoryEntry {
                                    name,
                                    path: full.to_string_lossy().to_string(),
                                    is_git_repo: is_git,
                                    is_project: is_git,
                                });
                            }
                        }
                    }
                }
                dirs.sort_by(|a, b| a.name.cmp(&b.name));
                let branch = detect_local_git_branch(Path::new(&workdir));
                let _ = tx.send(BgEvent::WorkdirInspected {
                    workdir: workdir.clone(),
                    parent,
                    git_is_repo: branch.is_some(),
                    git_branch: branch,
                    directories: dirs,
                    open_drawer,
                });
            }
        }
    });
}

fn spawn_read_workspace_file(
    client: TideHttpClient,
    conversation_id: Option<String>,
    workdir: String,
    path: String,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        if let Some(ref cid) = conversation_id {
            if let Ok(resp) = client.read_session_file(cid, &path).await {
                let _ = tx.send(BgEvent::FileContentLoaded {
                    path: resp.path,
                    content: resp.content,
                });
                return;
            }
        }
        if let Ok(resp) = client.read_local_workspace_file(&workdir, &path).await {
            let _ = tx.send(BgEvent::FileContentLoaded {
                path: resp.path,
                content: resp.content,
            });
            return;
        }
        let local_path = Path::new(&workdir).join(&path);
        match tokio::fs::read_to_string(&local_path).await {
            Ok(content) => {
                let _ = tx.send(BgEvent::FileContentLoaded { path, content });
            }
            Err(e) => {
                let _ = tx.send(BgEvent::Notice(format!("Cannot read {path}: {e}")));
            }
        }
    });
}

fn spawn_upload_attachment(
    client: TideHttpClient,
    workdir: String,
    raw_path: PathBuf,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        let resolved = if raw_path.is_absolute() {
            raw_path
        } else {
            Path::new(&workdir).join(&raw_path)
        };
        match client.upload_file(&resolved).await {
            Ok(att) => {
                let _ = tx.send(BgEvent::AttachmentUploaded(att));
            }
            Err(e) => {
                let _ = tx.send(BgEvent::Notice(format!("Attach failed: {e}")));
            }
        }
    });
}

fn spawn_load_tasks_and_runs(
    client: TideHttpClient,
    conversation_id: String,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        let (tasks, runs) = tokio::join!(
            client.list_tasks(&conversation_id),
            client.list_conversation_agents(&conversation_id),
        );
        let _ = tx.send(BgEvent::TasksAndRunsLoaded {
            tasks: tasks.unwrap_or_default(),
            runs: runs.unwrap_or_default(),
        });
    });
}

fn spawn_review_diff(
    client: TideHttpClient,
    conversation_id: String,
    action: &'static str,
    paths: Option<Vec<String>>,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        match client
            .review_workspace_files(&conversation_id, action, paths.as_deref(), None)
            .await
        {
            Ok(()) => {
                let verb = if action == "approve" {
                    "Accepted"
                } else {
                    "Reverted"
                };
                let _ = tx.send(BgEvent::Notice(format!("{verb} workspace changes")));
                spawn_load_diff(client, conversation_id, tx);
            }
            Err(e) => {
                let _ = tx.send(BgEvent::Notice(format!("Review failed: {e}")));
            }
        }
    });
}

fn spawn_load_context(
    client: TideHttpClient,
    conversation_id: String,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        if let Ok(inspect) = client.get_context(&conversation_id).await {
            let _ = tx.send(BgEvent::ContextLoaded {
                conversation_id,
                inspect,
            });
        }
    });
}

fn spawn_load_diff(
    client: TideHttpClient,
    conversation_id: String,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        let (diff_res, hist_res) = tokio::join!(
            client.get_workspace_diff(&conversation_id),
            client.get_session_file_history(&conversation_id, None),
        );
        match diff_res {
            Ok((files, raw_diff)) => {
                let _ = tx.send(BgEvent::DiffLoaded {
                    files,
                    raw_diff,
                    history: hist_res.unwrap_or_default(),
                });
            }
            Err(e) => {
                let _ = tx.send(BgEvent::Notice(format!("Diff error: {e}")));
            }
        }
    });
}

fn spawn_compact(
    client: TideHttpClient,
    conversation_id: String,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        match client.compact_conversation(&conversation_id).await {
            Ok(_) => {
                let _ = tx.send(BgEvent::Compacted { conversation_id });
            }
            Err(e) => {
                let _ = tx.send(BgEvent::Notice(format!("Compact failed: {e}")));
            }
        }
    });
}

fn spawn_hydrate_session(
    client: TideHttpClient,
    conversation_id: String,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    tokio::spawn(async move {
        let (conv_res, msgs_res, ctx_res) = tokio::join!(
            client.get_conversation(&conversation_id),
            client.list_rich_messages(&conversation_id),
            client.get_context(&conversation_id),
        );
        match conv_res {
            Ok(summary) => {
                let messages = msgs_res.map(|r| r.data).unwrap_or_default();
                let _ = tx.send(BgEvent::SessionHydrated {
                    summary,
                    messages,
                    inspect: ctx_res.ok(),
                });
            }
            Err(e) => {
                let _ = tx.send(BgEvent::Notice(format!("Failed loading session: {e}")));
            }
        }
    });
}

fn spawn_global_events_watcher(
    client: TideHttpClient,
    agent: String,
    tx: mpsc::UnboundedSender<TideSseEnvelope>,
) -> JoinHandle<()> {
    tokio::spawn(async move {
        let mut backoff = Duration::from_millis(1200);
        loop {
            if client
                .follow_global_events(Some(&agent), tx.clone())
                .await
                .is_ok()
            {
                backoff = Duration::from_millis(1200);
            }
            tokio::time::sleep(backoff).await;
            backoff = (backoff * 2).min(Duration::from_secs(10));
        }
    })
}

// ============================================================================
// Adaptive Slash Palette, Fuzzy `@file` Picker & Helpers
// ============================================================================

pub(crate) fn all_slash_commands(state: &AppState) -> Vec<SlashCommandSpec> {
    let is_coding = state.is_coding_app();
    let mut cmds = Vec::new();

    let mut push = |cmd: &str,
                    cat: &'static str,
                    desc: &str,
                    badge: Option<String>,
                    shortcut: &'static str,
                    takes_arg: bool,
                    requires_arg: bool| {
        cmds.push(SlashCommandSpec {
            command: cmd.into(),
            category: cat,
            description: desc.into(),
            badge,
            shortcut,
            takes_arg,
            requires_arg,
        });
    };

    let linked_conns = state.connectors.iter().filter(|c| c.is_connected()).count();
    let total_conns = state.connectors.len();
    let conn_badge = if total_conns > 0 {
        Some(format!("{linked_conns}/{total_conns} linked"))
    } else if !state.mcp_servers.is_empty() {
        Some(format!("{} mcp", state.mcp_servers.len()))
    } else {
        None
    };

    let mode_badge = if !state.mode.is_empty() && !state.available_modes().is_empty() {
        Some(
            state
                .active_mode_spec()
                .and_then(|m| m.label)
                .unwrap_or_else(|| capitalize(&state.mode)),
        )
    } else {
        None
    };

    let eff_label = if state.reasoning_effort.is_empty() {
        "default".to_string()
    } else {
        state.reasoning_effort.clone()
    };

    let ctx_badge = state.context_window.as_ref().map(|cw| {
        let max_tok = cw.limit.or(cw.max_tokens).unwrap_or(128_000);
        let pct = if max_tok > 0 {
            (cw.used_tokens * 100) / max_tok
        } else {
            0
        };
        format!("{pct}%")
    });

    push(
        "/mcp",
        "MCP",
        "MCP & Connectors Studio: OAuth, 19-server catalog & custom JSON",
        conn_badge.clone(),
        "Ctrl+K",
        false,
        false,
    );
    push(
        "/connect",
        "MCP",
        "Link app.yaml OAuth connectors (Linear, GitHub, Cloudflare...)",
        conn_badge,
        "",
        false,
        false,
    );
    push(
        "/model",
        "Model",
        "Select LLM model by provider family & thinking effort",
        Some(state.model.clone()),
        "Alt+M",
        false,
        false,
    );
    if !state.available_modes().is_empty() {
        push(
            "/mode",
            "Model",
            "Select agent mode & granular tool approval policy",
            mode_badge,
            "Shift+Tab",
            false,
            false,
        );
    }
    push(
        "/permissions",
        "Model",
        "Manage mode & granular project tool permission rules (.nzela/permissions.json)",
        if state.permission_rules.is_empty() {
            None
        } else {
            Some(format!("{} rules", state.permission_rules.len()))
        },
        "",
        false,
        false,
    );
    push(
        "/login",
        "Account",
        "Account hub: Nzela ID OAuth, API key, credits & custom endpoint",
        state.user_label.clone(),
        "",
        true,
        false,
    );
    push(
        "/provider",
        "Account",
        "Switch LLM gateway provider (nzela, digitorn, vercel)",
        Some(active_provider_name_for_runtime(&state.base_url)),
        "",
        true,
        false,
    );
    push(
        "/doctor",
        "Account",
        "System health diagnostics: daemon latency, Nzela quota, MCP & local tools",
        None,
        "",
        false,
        false,
    );
    push(
        "/config",
        "Account",
        "Open interactive Control Center & preferences",
        Some("4 tabs".into()),
        "Ctrl+G",
        false,
        false,
    );
    push(
        "/sessions",
        "Session",
        "Resume, search, rename, fork or export conversations",
        if state.conversations.is_empty() {
            None
        } else {
            Some(format!("{}", state.conversations.len()))
        },
        "Ctrl+S",
        false,
        false,
    );
    push(
        "/new",
        "Session",
        "Start a fresh conversation",
        None,
        "",
        false,
        false,
    );
    push(
        "/copy",
        "Session",
        "Copy clean code blocks (without borders/line numbers) or full response",
        None,
        "Alt+C",
        false,
        false,
    );
    push(
        "/voice",
        "Session",
        "Live microphone voice dictation with animated waveform into composer",
        None,
        "Alt+D",
        false,
        false,
    );
    push(
        "/prompts",
        "Session",
        "Fuzzy search persistent cross-session prompt history",
        None,
        "Ctrl+R",
        false,
        false,
    );
    push(
        "/apps",
        "Account",
        "Switch installed app.yaml applications, install or hot-reload",
        Some(state.app_display_name()),
        "",
        false,
        false,
    );
    push(
        "/secrets",
        "Account",
        "Configure sealed app.yaml {{secret.NAME}} variables",
        if state.app_secrets.is_empty() {
            None
        } else {
            Some(format!("{} keys", state.app_secrets.len()))
        },
        "",
        false,
        false,
    );

    if is_coding {
        push(
            "/diff",
            "Code & Git",
            "Review, accept, revert, commit diffs & file history",
            if state.changed_files.is_empty() {
                None
            } else {
                Some(format!("{} files", state.changed_files.len()))
            },
            "",
            false,
            false,
        );
        push(
            "/files",
            "Code & Git",
            "Fuzzy workspace file finder, viewer & $EDITOR",
            None,
            "Ctrl+P",
            false,
            false,
        );
        push(
            "/init",
            "Memory",
            "Analyze repo & generate/update AGENTS.md project memory guide",
            None,
            "",
            false,
            false,
        );
        push(
            "/cd",
            "Code & Git",
            "Browse & switch active workspace directory",
            None,
            "",
            false,
            false,
        );
        if !state.git_is_repo {
            push(
                "/git-init",
                "Code & Git",
                "Initialize Git repository in current workspace",
                None,
                "",
                false,
                false,
            );
        }
    }

    push(
        "/plan",
        "Code & Git",
        "Browse, edit in $EDITOR, or approve plan revisions",
        if state.plans.is_empty() {
            None
        } else {
            Some(format!("v{}", state.plans.len()))
        },
        "",
        false,
        false,
    );
    push(
        "/rewind",
        "Session",
        "Rewind & edit-fork any earlier user turn (or press Esc twice)",
        None,
        "Alt+R",
        false,
        false,
    );
    if state.has_thinking_feature() {
        push(
            "/effort",
            "Model",
            "Cycle reasoning effort (default, low, medium, high)",
            Some(eff_label),
            "",
            false,
            false,
        );
    }
    push(
        "/context",
        "Session",
        "Visual anytok context token breakdown",
        ctx_badge,
        "",
        false,
        false,
    );
    push(
        "/compact",
        "Session",
        "Compact conversation context window now",
        None,
        "",
        false,
        false,
    );
    push(
        "/bg",
        "Session",
        "Inspect background tasks & steer running sub-agents",
        None,
        "Ctrl+B",
        false,
        false,
    );
    push(
        "/todos",
        "Session",
        "View session goal & live task checklist",
        if state.todos.is_empty() {
            None
        } else {
            Some(format!("{}", state.todos.len()))
        },
        "Ctrl+T",
        false,
        false,
    );
    push(
        "/trace",
        "Session",
        "Toggle expanded step outputs & unified diffs",
        Some(if state.expand_steps {
            "expanded".into()
        } else {
            "compact".into()
        }),
        "Ctrl+O",
        false,
        false,
    );
    if state.has_attachments_feature() {
        push(
            "/attach",
            "Code & Git",
            "Interactive multi-file & image attachment picker (or Alt+V paste PNG)",
            if state.pending_attachments.is_empty() {
                None
            } else {
                Some(format!("{} staged", state.pending_attachments.len()))
            },
            "Alt+V",
            true,
            false,
        );
    }
    push(
        "/kb",
        "Memory",
        "Search, ingest, and manage /v1 Knowledge Bases",
        None,
        "",
        false,
        false,
    );
    if state.has_user_skills_feature() {
        push(
            "/skills",
            "Memory",
            "Browse, create, or install 5 pro starter skills",
            None,
            "",
            false,
            false,
        );
    }
    push(
        "/snippets",
        "Memory",
        "Browse or save reusable prompt snippets",
        None,
        "",
        false,
        false,
    );
    push(
        "/memory",
        "Memory",
        "Inspect AGENTS.md rules (`# <rule>`), working memory & pins",
        None,
        "",
        false,
        false,
    );
    push(
        "/pin",
        "Memory",
        "Pin the latest assistant message",
        None,
        "",
        false,
        false,
    );
    push(
        "/good",
        "Session",
        "Rate the latest response positively",
        None,
        "",
        false,
        false,
    );
    push(
        "/bad",
        "Session",
        "Rate the latest response negatively",
        None,
        "",
        false,
        false,
    );
    push(
        "/screens",
        "MCP",
        "Interact with live MCP tool screens",
        None,
        "",
        false,
        false,
    );
    push(
        "/previews",
        "Code & Git",
        "View live preview URLs & widgets",
        None,
        "",
        false,
        false,
    );
    push(
        "/replay",
        "Session",
        "Run deterministic or live conversation replay",
        None,
        "",
        false,
        false,
    );
    if !state.agent_docs.is_empty() {
        push(
            "/docs",
            "Memory",
            "Read application documentation pages",
            None,
            "",
            false,
            false,
        );
    }
    push(
        "/transcribe",
        "Session",
        "Interactive audio file picker & speech-to-text into composer",
        None,
        "",
        true,
        false,
    );
    push(
        "/fork",
        "Session",
        "Branch current conversation timeline",
        None,
        "",
        false,
        false,
    );
    push(
        "/rename",
        "Session",
        "Rename current conversation",
        None,
        "",
        true,
        false,
    );
    push(
        "/export",
        "Session",
        "Export conversation transcript to Markdown",
        None,
        "",
        false,
        false,
    );
    push(
        "/usage",
        "Account",
        "View account profile, plan & /v1 quota usage",
        None,
        "",
        false,
        false,
    );
    push(
        "/reload",
        "Account",
        "Hot-reload current app.yaml on local daemon",
        None,
        "",
        false,
        false,
    );
    push(
        "/clear",
        "Session",
        "Clear terminal screen",
        None,
        "",
        false,
        false,
    );
    push(
        "/help",
        "Account",
        "Show keyboard shortcuts & slash commands",
        None,
        "",
        false,
        false,
    );
    push("/quit", "Session", "Exit CLI", None, "Ctrl+D", false, false);

    if let Some(iface) = state.agent_info.as_ref().and_then(|a| a.interface.as_ref()) {
        for sc in &iface.slash_commands {
            let cmd = if sc.command.starts_with('/') {
                sc.command.clone()
            } else {
                format!("/{}", sc.command)
            };
            if !cmds.iter().any(|c| c.command == cmd) {
                cmds.push(SlashCommandSpec {
                    command: cmd,
                    category: "Memory",
                    description: sc
                        .description
                        .clone()
                        .unwrap_or_else(|| "App command".into()),
                    badge: Some("app".into()),
                    shortcut: "",
                    takes_arg: true,
                    requires_arg: false,
                });
            }
        }
    }
    if state.has_user_skills_feature() {
        for sk in &state.user_skills {
            let cmd = format!("/{}", sk.name.trim_start_matches('/'));
            if !cmds.iter().any(|c| c.command == cmd) {
                cmds.push(SlashCommandSpec {
                    command: cmd,
                    category: "Memory",
                    description: sk.description.clone(),
                    badge: Some("skill".into()),
                    shortcut: "",
                    takes_arg: true,
                    requires_arg: false,
                });
            }
        }
    }
    cmds
}

pub(crate) fn matching_slash_commands(
    state: &AppState,
    editor: &ComposerEditor,
) -> Vec<SlashCommandSpec> {
    let Some(query) = editor.active_slash_query() else {
        return Vec::new();
    };
    let q = query.trim().to_lowercase();
    let all = all_slash_commands(state);
    if q.is_empty() {
        if state.slash_category_idx == 0 || state.slash_category_idx >= SLASH_CATEGORIES.len() {
            return all;
        }
        let target_cat = SLASH_CATEGORIES[state.slash_category_idx];
        return all
            .into_iter()
            .filter(|c| c.category == target_cat)
            .collect();
    }

    let mut scored: Vec<(i32, usize, SlashCommandSpec)> = Vec::new();
    for (idx, item) in all.into_iter().enumerate() {
        let name = item.command[1..].to_lowercase();
        let desc = item.description.to_lowercase();
        let cat = item.category.to_lowercase();
        let score = if name == q {
            1000
        } else if name.starts_with(&q) {
            800 - (name.len() as i32)
        } else if name.contains(&q) {
            500 - (name.len() as i32)
        } else if cat.starts_with(&q) {
            400
        } else if desc.contains(&q) {
            300
        } else if fuzzy_subsequence(&q, &name) {
            200
        } else {
            continue;
        };
        scored.push((score, idx, item));
    }
    scored.sort_by(|a, b| b.0.cmp(&a.0).then_with(|| a.1.cmp(&b.1)));
    scored.into_iter().map(|(_, _, item)| item).collect()
}

pub(crate) fn active_slash_ghost_completion(
    state: &AppState,
    editor: &ComposerEditor,
) -> Option<(String, String)> {
    let q = editor.active_slash_query()?.trim();
    if q.is_empty() || editor.cursor() != editor.text().len() {
        return None;
    }
    let matches = matching_slash_commands(state, editor);
    let idx = state.popup_selection.min(matches.len().saturating_sub(1));
    let top = matches.get(idx)?;
    let cmd_name = &top.command[1..];
    if cmd_name.len() >= q.len() && cmd_name[..q.len()].eq_ignore_ascii_case(q) {
        let suffix = cmd_name[q.len()..].to_string();
        Some((suffix, top.description.clone()))
    } else {
        None
    }
}

fn find_agent_slash_template(state: &AppState, cmd_no_slash: &str) -> Option<String> {
    let iface = state.agent_info.as_ref()?.interface.as_ref()?;
    for sc in &iface.slash_commands {
        if sc
            .command
            .trim_start_matches('/')
            .eq_ignore_ascii_case(cmd_no_slash)
        {
            return sc.template.clone();
        }
    }
    None
}

pub(crate) fn filtered_workspace_files(state: &AppState) -> Vec<String> {
    score_workspace_files(&state.workspace_files, &state.files_filter_query, 100)
}

pub(crate) fn matching_file_mentions(
    state: &AppState,
    editor: &ComposerEditor,
) -> Option<(usize, usize, Vec<(String, String)>)> {
    if !state.is_coding_app() {
        return None;
    }
    let (start_b, end_b, query) = editor.active_mention_query()?;
    let q = query.trim().to_lowercase();
    let mut out: Vec<(String, String)> = Vec::new();

    for (token, desc) in SMART_MENTIONS {
        if q.is_empty() || token.starts_with(&q) || token.contains(&q) {
            out.push(((*token).to_string(), (*desc).to_string()));
        }
    }

    let file_limit = 8usize.saturating_sub(out.len()).max(3);
    for f in score_workspace_files(&state.workspace_files, query, file_limit) {
        out.push((f, String::new()));
    }

    if out.is_empty() {
        None
    } else {
        Some((start_b, end_b, out))
    }
}

fn score_workspace_files(
    files: &[TideWorkspaceFileEntry],
    query: &str,
    limit: usize,
) -> Vec<String> {
    let q = query.trim().to_lowercase();
    let mut scored: Vec<(i32, &str)> = files
        .iter()
        .filter(|f| !f.is_directory())
        .filter_map(|f| {
            let p = f.path.as_str();
            if q.is_empty() {
                return Some((10, p));
            }
            let pl = p.to_lowercase();
            let base = p.rsplit('/').next().unwrap_or(p).to_lowercase();
            if base.starts_with(&q) {
                Some((100 - (p.len() as i32).min(40), p))
            } else if pl.starts_with(&q) {
                Some((80 - (p.len() as i32).min(40), p))
            } else if pl.contains(&q) {
                Some((50 - (p.len() as i32).min(40), p))
            } else if fuzzy_subsequence(&q, &pl) {
                Some((20, p))
            } else {
                None
            }
        })
        .collect();

    scored.sort_by(|a, b| b.0.cmp(&a.0).then_with(|| a.1.cmp(b.1)));
    scored
        .into_iter()
        .take(limit)
        .map(|(_, p)| p.to_string())
        .collect()
}

fn scan_local_files_fallback(root: &Path) -> Vec<TideWorkspaceFileEntry> {
    let mut out = Vec::new();
    let mut stack = vec![root.to_path_buf()];
    while let Some(dir) = stack.pop() {
        let Ok(rd) = std::fs::read_dir(&dir) else {
            continue;
        };
        for entry in rd.flatten() {
            let name = entry.file_name().to_string_lossy().to_string();
            if matches!(
                name.as_str(),
                ".git" | "node_modules" | "target" | "dist" | ".next" | ".tide-data"
            ) {
                continue;
            }
            let full = entry.path();
            let Ok(rel) = full.strip_prefix(root) else {
                continue;
            };
            let rel_s = rel.to_string_lossy().to_string();
            if let Ok(ft) = entry.file_type() {
                if ft.is_dir() {
                    if out.len() < 800 {
                        stack.push(full);
                    }
                } else if ft.is_file() {
                    out.push(TideWorkspaceFileEntry {
                        path: rel_s,
                        name: Some(name),
                        size: entry.metadata().ok().map(|m| m.len()),
                        modified_at: None,
                        is_dir: false,
                        entry_type: None,
                    });
                    if out.len() >= 800 {
                        break;
                    }
                }
            }
        }
    }
    out.sort_by(|a, b| a.path.cmp(&b.path));
    out
}

fn parse_skill_markdown(md: &str, default_name: &str) -> (String, String, String) {
    let mut name = default_name.to_string();
    let mut desc = "Custom user skill".to_string();
    let mut body_lines = Vec::new();

    for line in md.lines() {
        let t = line.trim();
        if let Some(rest) = t.strip_prefix("# Skill:") {
            let clean: String = rest
                .trim()
                .trim_start_matches('/')
                .chars()
                .filter(|c| c.is_ascii_alphanumeric() || *c == '-' || *c == '_')
                .collect();
            if !clean.is_empty() {
                name = clean;
            }
            continue;
        }
        if let Some(rest) = t.strip_prefix("Description:") {
            let d = rest.trim();
            if !d.is_empty() {
                desc = d.to_string();
            }
            continue;
        }
        body_lines.push(line);
    }
    (name, desc, body_lines.join("\n").trim().to_string())
}

fn fuzzy_subsequence(needle: &str, haystack: &str) -> bool {
    let mut n_chars = needle.chars();
    let Some(mut target) = n_chars.next() else {
        return true;
    };
    for ch in haystack.chars() {
        if ch == target {
            match n_chars.next() {
                Some(next) => target = next,
                None => return true,
            }
        }
    }
    false
}

pub(crate) fn flat_grouped_conversations(state: &AppState) -> Vec<TideConversationListItem> {
    let (running, unread, idle) = state.grouped_conversations();
    running
        .into_iter()
        .chain(unread)
        .chain(idle)
        .cloned()
        .collect()
}

fn trigger_browser_nzela_login(
    state: &mut AppState,
    client: &TideHttpClient,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) {
    let c = client.clone();
    let bu = state.base_url.clone();
    let wd = state.workdir.clone();
    let tx = bg_tx.clone();
    let known_uid = state
        .me
        .as_ref()
        .and_then(|m| m.user.as_ref())
        .map(|u| u.id.clone());
    state.set_notice("Opening browser for Nzela ID sign-in...");
    tokio::spawn(async move {
        let issuer = std::env::var("NZELA_ISSUER_URL")
            .unwrap_or_else(|_| DEFAULT_NZELA_ISSUER_URL.to_string());
        match run_nzela_pkce_browser_login(&issuer, "tidecode").await {
            Ok(toks) => {
                let (local_uid, local_name, _) = local_developer_identity();
                let mut minted_tok = None;
                if c.token().is_none() {
                    if let Some((m, _, _)) = try_mint_local_dev_token(&bu, Path::new(&wd)) {
                        minted_tok = Some(m);
                    }
                }
                let uid = known_uid.unwrap_or(local_uid);
                match c
                    .put_account_session(
                        &uid,
                        toks.refresh_token.as_deref(),
                        None,
                        Some(&toks.access_token),
                        toks.expires_in,
                    )
                    .await
                {
                    Ok(_) => {
                        let _ = tx.send(BgEvent::BrowserLoginFinished {
                            token: minted_tok.or(Some(toks.access_token)),
                            user_label: local_name,
                        });
                    }
                    Err(e) => {
                        let _ = tx.send(BgEvent::Notice(format!("Account session error: {e}")));
                    }
                }
            }
            Err(e) => {
                let _ = tx.send(BgEvent::Notice(format!("Login failed: {e}")));
            }
        }
    });
}

fn cycle_reasoning_effort(state: &mut AppState, client: &TideHttpClient) {
    let next = match state.reasoning_effort.as_str() {
        "" | "none" | "default" => "low",
        "low" => "medium",
        "medium" => "high",
        _ => "",
    };
    state.reasoning_effort = next.to_string();
    if let Some(ref cid) = state.conversation_id {
        let c = client.clone();
        let conv = cid.clone();
        let eff = if next.is_empty() {
            "none".to_string()
        } else {
            next.to_string()
        };
        tokio::spawn(async move {
            let _ = c.patch_conversation(&conv, None, None, Some(&eff)).await;
        });
    }
    let label = if state.reasoning_effort.is_empty() {
        "default"
    } else {
        &state.reasoning_effort
    };
    state.set_notice(format!("Thinking effort: {label}"));
}

fn patch_active_mode(state: &AppState, client: &TideHttpClient) {
    if let Some(ref cid) = state.conversation_id {
        let c = client.clone();
        let conv = cid.clone();
        let m = state.mode.clone();
        tokio::spawn(async move {
            let _ = c.patch_conversation(&conv, Some(&m), None, None).await;
        });
    }
}

fn open_models_drawer(
    state: &mut AppState,
    client: &TideHttpClient,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) {
    if state.gateway_models.is_empty() {
        let c = client.clone();
        let tx = bg_tx.clone();
        tokio::spawn(async move {
            let gw_url = active_gateway_url_for_runtime(c.base_url());
            let list = c.fetch_gateway_models(&gw_url).await;
            if !list.is_empty() {
                let _ = tx.send(BgEvent::GatewayModelsLoaded(list));
            }
        });
    }
    let all = filtered_model_list_by_tab(state, 0, "");
    let idx = all
        .iter()
        .position(|(id, _)| id == &state.model)
        .unwrap_or(0);
    state.active_drawer = Some(ActiveDrawer::Models {
        selected: idx,
        provider_tab: 0,
        query: String::new(),
    });
}

fn open_account_drawer(
    state: &mut AppState,
    client: &TideHttpClient,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) {
    spawn_load_usage(client.clone(), bg_tx.clone());
    state.active_drawer = Some(ActiveDrawer::Account {
        selected_action: 0,
        inline_form: None,
    });
}

fn open_secrets_drawer(
    state: &mut AppState,
    client: &TideHttpClient,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) {
    let c = client.clone();
    let ag = state.agent.clone();
    let tx = bg_tx.clone();
    tokio::spawn(async move {
        if let Ok(map) = c.list_app_secrets(&ag).await {
            let _ = tx.send(BgEvent::AppSecretsLoaded(map));
        }
    });
    state.active_drawer = Some(ActiveDrawer::Secrets {
        selected: 0,
        editing: None,
    });
}

fn open_connectors_drawer(
    state: &mut AppState,
    client: &TideHttpClient,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
    preferred_tab: Option<usize>,
) {
    spawn_load_connectors_and_mcp(client.clone(), state.agent.clone(), bg_tx.clone());
    let tab = preferred_tab.unwrap_or_else(|| {
        if !state.connectors.is_empty() {
            0
        } else if !state.mcp_servers.is_empty() {
            1
        } else {
            2
        }
    });
    state.active_drawer = Some(ActiveDrawer::Connectors {
        tab,
        selected: 0,
        action_idx: 0,
        catalog_cat: 0,
        catalog_query: String::new(),
        catalog_searching: false,
        custom_form: McpCustomFormState::default(),
        secret_modal: None,
    });
}

fn open_files_drawer(state: &mut AppState, purpose: FilesDrawerPurpose) {
    if state.workspace_files.is_empty() {
        state.workspace_files = scan_local_files_fallback(Path::new(&state.workdir));
    }
    state.files_filter_query.clear();
    state.active_drawer = Some(ActiveDrawer::Files {
        selected: 0,
        searching: true,
        purpose,
        multi_selected: BTreeSet::new(),
        viewing_file: None,
        custom_path_input: None,
    });
}

fn trigger_hot_reload_current_app(
    state: &mut AppState,
    client: &TideHttpClient,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) {
    let c = client.clone();
    let ag = state.agent.clone();
    let tx = bg_tx.clone();
    state.set_notice(format!("Hot-reloading `{ag}` manifest..."));
    tokio::spawn(async move {
        let _ = c.reload_daemon_app(&ag).await;
        if let Ok(info) = c.get_agent(&ag).await {
            let (conns, sk, docs) = tokio::join!(
                c.list_connectors(&ag),
                c.list_skills(&ag),
                c.list_agent_docs(&ag),
            );
            let _ = tx.send(BgEvent::AppHotReloaded {
                info,
                connectors: conns.unwrap_or_default(),
                skills: sk.unwrap_or_default(),
                docs: docs.unwrap_or_default(),
            });
        }
    });
}

fn spawn_transcribe_file(
    client: TideHttpClient,
    workdir: String,
    raw_path: &str,
    tx: mpsc::UnboundedSender<BgEvent>,
) {
    let p = if Path::new(raw_path).is_absolute() {
        PathBuf::from(raw_path)
    } else {
        Path::new(&workdir).join(raw_path)
    };
    tokio::spawn(async move {
        match client.transcribe_audio(&p).await {
            Ok(txt) => {
                let _ = tx.send(BgEvent::AudioTranscribed(txt));
            }
            Err(e) => {
                let _ = tx.send(BgEvent::Notice(format!("Transcription error: {e}")));
            }
        }
    });
}

fn finish_file_purpose_selection(
    paths: &[String],
    purpose: &FilesDrawerPurpose,
    state: &mut AppState,
    client: &TideHttpClient,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) {
    match purpose {
        FilesDrawerPurpose::Attach => {
            for p in paths {
                spawn_upload_attachment(
                    client.clone(),
                    state.workdir.clone(),
                    PathBuf::from(p),
                    bg_tx.clone(),
                );
            }
            state.active_drawer = None;
        }
        FilesDrawerPurpose::Transcribe => {
            if let Some(first) = paths.first() {
                spawn_transcribe_file(client.clone(), state.workdir.clone(), first, bg_tx.clone());
                state.set_notice(format!("Transcribing {first}..."));
            }
            state.active_drawer = None;
        }
        FilesDrawerPurpose::IngestKb { kb_id } => {
            if let Some(first) = paths.first().cloned() {
                let c = client.clone();
                let wd = state.workdir.clone();
                let kb = kb_id.clone();
                let tx = bg_tx.clone();
                tokio::spawn(async move {
                    let full = if Path::new(&first).is_absolute() {
                        PathBuf::from(&first)
                    } else {
                        Path::new(&wd).join(&first)
                    };
                    match tokio::fs::read_to_string(&full).await {
                        Ok(raw) => {
                            let fname = full.file_name().and_then(|n| n.to_str()).unwrap_or(&first);
                            match c.ingest_kb_document(&kb, fname, &raw, false).await {
                                Ok(doc) => {
                                    let _ = tx.send(BgEvent::Notice(format!(
                                        "Ingested `{}` into {kb}",
                                        doc.name
                                    )));
                                    spawn_load_knowledge(c, Some(kb), tx);
                                }
                                Err(e) => {
                                    let _ = tx.send(BgEvent::Notice(format!("Ingest failed: {e}")));
                                }
                            }
                        }
                        Err(e) => {
                            let _ = tx.send(BgEvent::Notice(format!(
                                "Cannot read {}: {e}",
                                full.display()
                            )));
                        }
                    }
                });
            }
            state.active_drawer = Some(ActiveDrawer::Knowledge {
                selected_kb: 0,
                selected_doc: 0,
                action_idx: 0,
                input_box: None,
                hits: Vec::new(),
            });
        }
        FilesDrawerPurpose::Browse => {}
    }
}

fn execute_session_action(
    act: usize,
    selected: usize,
    ordered: &[TideConversationListItem],
    state: &mut AppState,
    client: &TideHttpClient,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) {
    match act {
        0 => {
            if let Some(item) = ordered.get(selected) {
                let id = item.id.clone();
                if state.unread_conversations.remove(&id) {
                    save_persisted_unread(&state.agent, &state.unread_conversations);
                }
                state.active_drawer = None;
                spawn_hydrate_session(client.clone(), id, bg_tx.clone());
            }
        }
        2 => {
            if let Some(item) = ordered.get(selected) {
                let c = client.clone();
                let id = item.id.clone();
                let tx = bg_tx.clone();
                state.active_drawer = None;
                tokio::spawn(async move {
                    match c.fork_conversation(&id, None, None).await {
                        Ok(summary) => {
                            let msgs = c
                                .list_rich_messages(&summary.id)
                                .await
                                .map(|r| r.data)
                                .unwrap_or_default();
                            let _ = tx.send(BgEvent::Forked {
                                summary,
                                messages: msgs,
                            });
                        }
                        Err(e) => {
                            let _ = tx.send(BgEvent::Notice(format!("Fork failed: {e}")));
                        }
                    }
                });
            }
        }
        3 => {
            if let Some(item) = ordered.get(selected) {
                let c = client.clone();
                let id = item.id.clone();
                let out_path = format!("{}-{}.md", state.agent, &id[..id.len().min(8)]);
                let tx = bg_tx.clone();
                tokio::spawn(async move {
                    if let Ok(md) = c.export_conversation(&id, "markdown").await {
                        if tokio::fs::write(&out_path, md).await.is_ok() {
                            let _ = tx.send(BgEvent::Exported { path: out_path });
                        }
                    }
                });
            }
        }
        4 => {
            if let Some(item) = ordered.get(selected) {
                if !state.unread_conversations.remove(&item.id) {
                    state.unread_conversations.insert(item.id.clone());
                }
                save_persisted_unread(&state.agent, &state.unread_conversations);
            }
        }
        5 => {
            if let Some(item) = ordered.get(selected) {
                let target_id = item.id.clone();
                state.conversations.retain(|c| c.id != target_id);
                if state.unread_conversations.remove(&target_id) {
                    save_persisted_unread(&state.agent, &state.unread_conversations);
                }
                if state.conversation_id.as_deref() == Some(target_id.as_str()) {
                    state.reset_conversation();
                }
                let c = client.clone();
                let tx = bg_tx.clone();
                tokio::spawn(async move {
                    if let Err(e) = c.delete_conversation(&target_id).await {
                        let _ = tx.send(BgEvent::Notice(format!("Delete failed: {e}")));
                    }
                });
                let new_max = ordered.len().saturating_sub(2);
                state.active_drawer = Some(ActiveDrawer::Sessions {
                    selected: selected.min(new_max),
                    searching: false,
                    action_menu_open: false,
                    action_idx: 0,
                    confirm_delete: false,
                    inline_rename: None,
                });
            }
        }
        6 => {
            state.reset_conversation();
            state.active_drawer = None;
            state.set_notice("Started new conversation");
        }
        _ => {}
    }
}

fn execute_queue_action(
    act: usize,
    selected: usize,
    state: &mut AppState,
    editor: &mut ComposerEditor,
    client: &TideHttpClient,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) {
    if selected >= state.queue.len() {
        return;
    }
    let item = state.queue.remove(selected);
    match act {
        0 => {
            if let Some(conv_id) = state.conversation_id.clone() {
                let c = client.clone();
                let mode = if state.mode.is_empty() {
                    None
                } else {
                    Some(state.mode.clone())
                };
                let ctools = state.advertised_client_tools();
                let tx = bg_tx.clone();
                tokio::spawn(async move {
                    let _ = c.delete_queue_entry(&conv_id, &item.id).await;
                    match c
                        .post_message_queued(
                            &conv_id,
                            PostMessageParams {
                                content: item.message,
                                mode,
                                mid_turn_mode: Some("inject".into()),
                                supersede_approvals: false,
                                client_message_id: None,
                                attachments: Vec::new(),
                                client_tools: ctools,
                            },
                        )
                        .await
                    {
                        Ok(()) => {
                            let _ = tx
                                .send(BgEvent::Notice("Injected message into running turn".into()));
                        }
                        Err(e) => {
                            let _ = tx.send(BgEvent::Notice(format!("Inject failed: {e}")));
                        }
                    }
                });
            }
            state.active_drawer = None;
        }
        1 => {
            if let Some(ref cid) = state.conversation_id {
                let c = client.clone();
                let conv = cid.clone();
                let qid = item.id;
                tokio::spawn(async move {
                    let _ = c.delete_queue_entry(&conv, &qid).await;
                });
            }
            editor.set_text(item.message);
            state.active_drawer = None;
        }
        _ => {
            if let Some(ref cid) = state.conversation_id {
                let c = client.clone();
                let conv = cid.clone();
                let qid = item.id;
                tokio::spawn(async move {
                    let _ = c.delete_queue_entry(&conv, &qid).await;
                });
            }
            state.active_drawer = Some(ActiveDrawer::Queue {
                selected: selected.min(state.queue.len().saturating_sub(1)),
                action_idx: 0,
            });
        }
    }
}

pub(crate) fn native_connector_actions(
    conn: &TideConnector,
    gh_login: Option<&str>,
) -> Vec<(&'static str, String)> {
    let mut acts = vec![("oauth", "Connect Browser (OAuth)".to_string())];
    if conn.id.to_lowercase().contains("github") || conn.provider.to_lowercase().contains("github")
    {
        let lbl = match gh_login {
            Some(u) => format!("Use gh CLI (@{u})"),
            None => "Use local gh CLI".to_string(),
        };
        acts.push(("gh", lbl));
    }
    acts.push(("token", "Paste API Key".to_string()));
    acts.push(("probe", "Test & Tools".to_string()));
    if conn.is_connected() {
        acts.push(("disconnect", "Disconnect".to_string()));
    }
    acts
}

pub(crate) fn managed_mcp_actions(srv: &TideManagedMcpServer) -> Vec<(&'static str, &'static str)> {
    let mut acts = vec![("test", "Test & Tools")];
    if !srv.url.as_deref().unwrap_or("").is_empty()
        || srv.auth_type.as_deref() == Some("oauth2")
        || srv.oauth_required
    {
        acts.push(("oauth", "Browser OAuth"));
    }
    acts.push(("edit", "Edit Config"));
    acts.push(("catalog", "+ Catalog"));
    acts.push(("delete", "Remove"));
    acts
}

pub(crate) fn catalog_preset_actions(
    preset: &McpCatalogPreset,
    state: &AppState,
) -> Vec<(&'static str, String)> {
    let is_native_present =
        preset.native_connector && state.connectors.iter().any(|c| c.id == preset.id);
    if is_native_present {
        let mut acts = vec![("native_oauth", "1-Click Browser OAuth".to_string())];
        if preset.supports_local_gh_cli {
            let lbl = match state.gh_cli_login.as_deref() {
                Some(u) => format!("1-Click gh CLI (@{u})"),
                None => "1-Click gh CLI".to_string(),
            };
            acts.push(("native_gh", lbl));
        }
        if preset.secret_mode != McpSecretMode::None {
            acts.push(("native_token", "Connect with API Key...".to_string()));
        }
        return acts;
    }

    let mut acts = Vec::new();
    if preset.supports_oauth {
        acts.push(("install_oauth", "1-Click Install & OAuth".to_string()));
    }
    if preset.supports_local_gh_cli {
        acts.push(("install_gh", "1-Click Install via gh CLI".to_string()));
    }
    if preset.secret_mode != McpSecretMode::None {
        acts.push((
            "install_secret",
            if preset.supports_oauth {
                "Install with API Key...".to_string()
            } else {
                "Configure & Install...".to_string()
            },
        ));
    }
    if acts.is_empty() {
        acts.push(("install_now", "1-Click Install & Test".to_string()));
    }
    acts
}

#[allow(clippy::too_many_arguments)]
fn execute_native_connector_action(
    code: &str,
    sel: usize,
    state: &mut AppState,
    client: &TideHttpClient,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
    catalog_cat: usize,
    catalog_query: String,
    custom_form: McpCustomFormState,
) {
    let Some(conn) = state.connectors.get(sel).cloned() else {
        return;
    };
    match code {
        "oauth" => {
            spawn_connector_browser_oauth(
                client.clone(),
                state.agent.clone(),
                conn.id.clone(),
                None,
                bg_tx.clone(),
            );
            state.set_notice(format!(
                "Opened browser for `{}` OAuth - authorize to auto-connect...",
                conn.id
            ));
        }
        "gh" => {
            if let Some(gh_tok) = read_local_gh_cli_token() {
                let c = client.clone();
                let agent = state.agent.clone();
                let tx = bg_tx.clone();
                tokio::spawn(async move {
                    match c.deposit_connector_token(&agent, &conn.id, &gh_tok).await {
                        Ok(_) => {
                            let _ = tx.send(BgEvent::ConnectorFlowCompleted {
                                connector_id: conn.id,
                                resume_approval: None,
                            });
                        }
                        Err(e) => {
                            let _ = tx.send(BgEvent::Notice(format!("gh token error: {e}")));
                        }
                    }
                });
            } else {
                state.set_notice("Local `gh` CLI is not signed in (`gh auth login`)");
            }
        }
        "token" => {
            let modal = McpSecretModal {
                target: McpSecretTarget::NativeConnector {
                    connector_id: conn.id.clone(),
                },
                title: format!("Connect `{}` with API Key / Token", conn.id),
                label: format!("{} Access Token", capitalize(&conn.id)),
                placeholder: "Paste token (masked, sealed in TideRT)...".into(),
                value: String::new(),
                mask_value: true,
            };
            state.active_drawer = Some(ActiveDrawer::Connectors {
                tab: 0,
                selected: sel,
                action_idx: 2,
                catalog_cat,
                catalog_query,
                catalog_searching: false,
                custom_form,
                secret_modal: Some(modal),
            });
        }
        "probe" => {
            spawn_load_connectors_and_mcp(client.clone(), state.agent.clone(), bg_tx.clone());
            state.set_notice(format!("Probing `{}` tools...", conn.id));
        }
        "disconnect" => {
            let c = client.clone();
            let agent = state.agent.clone();
            let tx = bg_tx.clone();
            state.mcp_probes.remove(&conn.id);
            tokio::spawn(async move {
                let _ = c.disconnect_connector(&agent, &conn.id).await;
                let _ = tx.send(BgEvent::Notice(format!("Disconnected `{}`", conn.id)));
                spawn_load_connectors_and_mcp(c, agent, tx);
            });
        }
        _ => {}
    }
}

#[allow(clippy::too_many_arguments)]
fn execute_managed_mcp_action(
    code: &str,
    sel: usize,
    state: &mut AppState,
    client: &TideHttpClient,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
    catalog_cat: usize,
    catalog_query: String,
    mut custom_form: McpCustomFormState,
) {
    let Some(srv) = state.mcp_servers.get(sel).cloned() else {
        return;
    };
    let sid = srv.effective_id().to_string();
    match code {
        "test" => {
            let c = client.clone();
            let agent = state.agent.clone();
            let tx = bg_tx.clone();
            state.set_notice(format!("Testing MCP server `{sid}`..."));
            tokio::spawn(async move {
                match c.test_mcp_server_typed(&sid).await {
                    Ok(pr) => {
                        let _ = tx.send(BgEvent::McpSingleProbeLoaded {
                            server_id: sid,
                            result: pr,
                        });
                        spawn_load_connectors_and_mcp(c, agent, tx);
                    }
                    Err(e) => {
                        let _ = tx.send(BgEvent::Notice(format!("MCP test failed: {e}")));
                    }
                }
            });
        }
        "oauth" => {
            spawn_managed_mcp_browser_oauth(
                client.clone(),
                state.agent.clone(),
                sid.clone(),
                bg_tx.clone(),
            );
            state.set_notice(format!("Opening browser OAuth for `{sid}`..."));
        }
        "edit" => {
            custom_form = McpCustomFormState {
                transport_idx: match srv.transport.as_str() {
                    "sse" => 1,
                    "stdio" => 2,
                    _ => 0,
                },
                focused_field: 1,
                display_name: srv.effective_name().to_string(),
                server_id: sid,
                url: srv.url.unwrap_or_default(),
                command: srv.command.unwrap_or_default(),
                args: srv.args.join(" "),
                auth_idx: if srv.auth_type.as_deref() == Some("oauth2") {
                    1
                } else {
                    0
                },
                secret_env_name: String::new(),
                secret_value: String::new(),
                json_blob: String::new(),
                probe_summary: None,
            };
            state.active_drawer = Some(ActiveDrawer::Connectors {
                tab: 3,
                selected: 0,
                action_idx: 0,
                catalog_cat,
                catalog_query,
                catalog_searching: false,
                custom_form,
                secret_modal: None,
            });
        }
        "catalog" => {
            state.active_drawer = Some(ActiveDrawer::Connectors {
                tab: 2,
                selected: 0,
                action_idx: 0,
                catalog_cat,
                catalog_query,
                catalog_searching: false,
                custom_form,
                secret_modal: None,
            });
        }
        "delete" => {
            let c = client.clone();
            let agent = state.agent.clone();
            let tx = bg_tx.clone();
            state.mcp_probes.remove(&sid);
            tokio::spawn(async move {
                let _ = c.delete_mcp_server(&sid).await;
                let _ = tx.send(BgEvent::Notice(format!("Removed MCP server `{sid}`")));
                spawn_load_connectors_and_mcp(c, agent, tx);
            });
            state.active_drawer = Some(ActiveDrawer::Connectors {
                tab: 1,
                selected: sel.saturating_sub(1),
                action_idx: 0,
                catalog_cat,
                catalog_query,
                catalog_searching: false,
                custom_form,
                secret_modal: None,
            });
        }
        _ => {}
    }
}

#[allow(clippy::too_many_arguments)]
fn execute_catalog_preset_action(
    code: &str,
    preset: &'static McpCatalogPreset,
    sel: usize,
    state: &mut AppState,
    client: &TideHttpClient,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
    catalog_cat: usize,
    catalog_query: String,
    custom_form: McpCustomFormState,
) {
    let preset_global_idx = crate::mcp_catalog::MCP_CATALOG_PRESETS
        .iter()
        .position(|p| p.id == preset.id)
        .unwrap_or(0);

    match code {
        "native_oauth" => {
            if let Some(pos) = state.connectors.iter().position(|c| c.id == preset.id) {
                execute_native_connector_action(
                    "oauth",
                    pos,
                    state,
                    client,
                    bg_tx,
                    catalog_cat,
                    catalog_query,
                    custom_form,
                );
            }
        }
        "native_gh" => {
            if let Some(pos) = state.connectors.iter().position(|c| c.id == preset.id) {
                execute_native_connector_action(
                    "gh",
                    pos,
                    state,
                    client,
                    bg_tx,
                    catalog_cat,
                    catalog_query,
                    custom_form,
                );
            }
        }
        "native_token" => {
            let modal = McpSecretModal {
                target: McpSecretTarget::NativeConnector {
                    connector_id: preset.id.to_string(),
                },
                title: format!("Connect {} with API Key", preset.name),
                label: preset.secret_label.to_string(),
                placeholder: preset.secret_placeholder.to_string(),
                value: String::new(),
                mask_value: true,
            };
            state.active_drawer = Some(ActiveDrawer::Connectors {
                tab: 2,
                selected: sel,
                action_idx: 0,
                catalog_cat,
                catalog_query,
                catalog_searching: false,
                custom_form,
                secret_modal: Some(modal),
            });
        }
        "install_oauth" => {
            let payload = build_preset_install_payload(preset, None, true);
            let sid = preset.id.to_string();
            let sname = preset.name.to_string();
            let c = client.clone();
            let ag = state.agent.clone();
            let tx = bg_tx.clone();
            state.set_notice(format!("Installing {sname} & launching OAuth..."));
            tokio::spawn(async move {
                match c.upsert_mcp_server(payload).await {
                    Ok(_) => {
                        spawn_load_connectors_and_mcp(c.clone(), ag.clone(), tx.clone());
                        spawn_managed_mcp_browser_oauth(c, ag, sid, tx);
                    }
                    Err(e) => {
                        let _ = tx.send(BgEvent::Notice(format!("Install failed: {e}")));
                    }
                }
            });
            state.active_drawer = Some(ActiveDrawer::Connectors {
                tab: 1,
                selected: 0,
                action_idx: 0,
                catalog_cat,
                catalog_query,
                catalog_searching: false,
                custom_form,
                secret_modal: None,
            });
        }
        "install_gh" => {
            if let Some(gh_tok) = read_local_gh_cli_token() {
                let payload = build_preset_install_payload(preset, Some(&gh_tok), false);
                let sid = preset.id.to_string();
                let c = client.clone();
                let ag = state.agent.clone();
                let tx = bg_tx.clone();
                tokio::spawn(async move {
                    if c.upsert_mcp_server(payload).await.is_ok() {
                        if let Ok(pr) = c.test_mcp_server_typed(&sid).await {
                            let _ = tx.send(BgEvent::McpSingleProbeLoaded {
                                server_id: sid,
                                result: pr,
                            });
                        }
                        spawn_load_connectors_and_mcp(c, ag, tx);
                    }
                });
                state.active_drawer = Some(ActiveDrawer::Connectors {
                    tab: 1,
                    selected: 0,
                    action_idx: 0,
                    catalog_cat,
                    catalog_query,
                    catalog_searching: false,
                    custom_form,
                    secret_modal: None,
                });
            } else {
                state.set_notice("Local `gh` CLI is not signed in (`gh auth login`)");
            }
        }
        "install_secret" => {
            let is_url_field = matches!(preset.secret_mode, McpSecretMode::ArgAppend);
            let modal = McpSecretModal {
                target: McpSecretTarget::CatalogPreset {
                    preset_idx: preset_global_idx,
                },
                title: format!("Configure & Install {}", preset.name),
                label: preset.secret_label.to_string(),
                placeholder: preset.secret_placeholder.to_string(),
                value: String::new(),
                mask_value: !is_url_field,
            };
            state.active_drawer = Some(ActiveDrawer::Connectors {
                tab: 2,
                selected: sel,
                action_idx: 0,
                catalog_cat,
                catalog_query,
                catalog_searching: false,
                custom_form,
                secret_modal: Some(modal),
            });
        }
        _ => {
            let payload = build_preset_install_payload(preset, None, false);
            let sid = preset.id.to_string();
            let sname = preset.name.to_string();
            let c = client.clone();
            let ag = state.agent.clone();
            let tx = bg_tx.clone();
            state.set_notice(format!("Installing {sname} & discovering tools..."));
            tokio::spawn(async move {
                match c.upsert_mcp_server(payload).await {
                    Ok(_) => {
                        if let Ok(pr) = c.test_mcp_server_typed(&sid).await {
                            let _ = tx.send(BgEvent::McpSingleProbeLoaded {
                                server_id: sid,
                                result: pr,
                            });
                        }
                        spawn_load_connectors_and_mcp(c, ag, tx);
                    }
                    Err(e) => {
                        let _ = tx.send(BgEvent::Notice(format!("Install failed: {e}")));
                    }
                }
            });
            state.active_drawer = Some(ActiveDrawer::Connectors {
                tab: 1,
                selected: 0,
                action_idx: 0,
                catalog_cat,
                catalog_query,
                catalog_searching: false,
                custom_form,
                secret_modal: None,
            });
        }
    }
}

pub(crate) fn mcp_custom_form_field_count(form: &McpCustomFormState) -> usize {
    match form.transport_idx {
        3 => 3, // 0=Mode, 1=JSON Blob, 2=[Import & Test All]
        2 => 8, // 0=Transport, 1=Name, 2=Command, 3=Args, 4=Env Key, 5=Env Secret, 6=[Probe Draft], 7=[Save & Install]
        _ => {
            if form.auth_idx == 2 {
                7 // 0=Transport, 1=Name, 2=URL, 3=Auth Mode, 4=Bearer Token, 5=[Probe Draft], 6=[Save & Connect]
            } else {
                6 // 0=Transport, 1=Name, 2=URL, 3=Auth Mode, 4=[Probe Draft], 5=[Save & Connect]
            }
        }
    }
}

fn edit_mcp_custom_form_text(
    form: &mut McpCustomFormState,
    push_ch: Option<char>,
    backspace: bool,
    clear: bool,
) {
    let target: Option<&mut String> = match form.transport_idx {
        3 => match form.focused_field {
            1 => Some(&mut form.json_blob),
            _ => None,
        },
        2 => match form.focused_field {
            1 => Some(&mut form.display_name),
            2 => Some(&mut form.command),
            3 => Some(&mut form.args),
            4 => Some(&mut form.secret_env_name),
            5 => Some(&mut form.secret_value),
            _ => None,
        },
        _ => match form.focused_field {
            1 => Some(&mut form.display_name),
            2 => Some(&mut form.url),
            4 if form.auth_idx == 2 => Some(&mut form.secret_value),
            _ => None,
        },
    };
    if let Some(buf) = target {
        if clear {
            buf.clear();
        } else if backspace {
            buf.pop();
        } else if let Some(c) = push_ch {
            buf.push(c);
        }
    }
}

fn submit_or_advance_mcp_custom_form(
    form: &mut McpCustomFormState,
    agent_id: String,
    client: TideHttpClient,
    tx: mpsc::UnboundedSender<BgEvent>,
    notice_slot: &mut Option<(String, Instant)>,
) -> Option<usize> {
    let total = mcp_custom_form_field_count(form);
    if form.transport_idx == 3 {
        if form.focused_field < 2 {
            form.focused_field += 1;
            return None;
        }
        match parse_mcp_json_servers(&form.json_blob) {
            Ok(servers) => {
                let count = servers.len();
                *notice_slot = Some((
                    format!("Importing {count} MCP server(s)..."),
                    Instant::now(),
                ));
                tokio::spawn(async move {
                    for (sid, payload) in servers {
                        if client.upsert_mcp_server(payload).await.is_ok() {
                            if let Ok(pr) = client.test_mcp_server_typed(&sid).await {
                                let _ = tx.send(BgEvent::McpSingleProbeLoaded {
                                    server_id: sid,
                                    result: pr,
                                });
                            }
                        }
                    }
                    spawn_load_connectors_and_mcp(client, agent_id, tx);
                });
                return Some(1);
            }
            Err(e) => {
                form.probe_summary = Some((false, e.clone()));
                *notice_slot = Some((e, Instant::now()));
                return None;
            }
        }
    }

    let probe_btn_idx = total - 2;
    let save_btn_idx = total - 1;
    if form.focused_field < probe_btn_idx {
        form.focused_field += 1;
        return None;
    }

    let transport = match form.transport_idx {
        1 => "sse",
        2 => "stdio",
        _ => "streamable_http",
    };
    let name_raw = if !form.display_name.trim().is_empty() {
        form.display_name.trim().to_string()
    } else if !form.url.trim().is_empty() {
        form.url.trim().to_string()
    } else {
        form.command.trim().to_string()
    };
    let sid = if !form.server_id.trim().is_empty() {
        sanitize_mcp_server_id(&form.server_id)
    } else {
        sanitize_mcp_server_id(&name_raw)
    };
    if sid.is_empty() {
        *notice_slot = Some(("Enter a Server Name first".into(), Instant::now()));
        form.focused_field = 1;
        return None;
    }
    if form.transport_idx == 2 && form.command.trim().is_empty() {
        *notice_slot = Some(("Command (e.g. npx) is required".into(), Instant::now()));
        form.focused_field = 2;
        return None;
    }
    if form.transport_idx < 2 && form.url.trim().is_empty() {
        *notice_slot = Some(("Server URL is required".into(), Instant::now()));
        form.focused_field = 2;
        return None;
    }

    let args_vec: Vec<String> = form.args.split_whitespace().map(str::to_string).collect();
    let mut secrets = serde_json::Map::new();
    let mut headers = serde_json::Map::new();
    let mut env = serde_json::Map::new();
    if form.transport_idx < 2 && form.auth_idx == 2 && !form.secret_value.trim().is_empty() {
        let tok = form.secret_value.trim();
        let val = if tok.to_lowercase().starts_with("bearer ") {
            tok.to_string()
        } else {
            format!("Bearer {tok}")
        };
        secrets.insert("Authorization".into(), Value::String(val.clone()));
        headers.insert("Authorization".into(), Value::String(val));
    } else if form.transport_idx == 2
        && !form.secret_env_name.trim().is_empty()
        && !form.secret_value.trim().is_empty()
    {
        secrets.insert(
            form.secret_env_name.trim().to_string(),
            Value::String(form.secret_value.trim().to_string()),
        );
        env.insert(
            form.secret_env_name.trim().to_string(),
            Value::String(form.secret_value.trim().to_string()),
        );
    }

    if form.focused_field == probe_btn_idx {
        form.probe_summary = Some((true, "Probing connection...".into()));
        let draft = json!({
            "transport": transport,
            "url": form.url.trim(),
            "command": form.command.trim(),
            "args": args_vec,
            "env": env,
            "headers": headers,
        });
        tokio::spawn(async move {
            match client.probe_mcp_draft(draft).await {
                Ok(pr) => {
                    if pr.ok {
                        let preview = pr
                            .tool_names
                            .iter()
                            .take(4)
                            .cloned()
                            .collect::<Vec<_>>()
                            .join(", ");
                        let msg = if preview.is_empty() {
                            format!("OK - {} tools discovered", pr.tool_count)
                        } else {
                            format!("OK - {} tools ({preview})", pr.tool_count)
                        };
                        let _ = tx.send(BgEvent::McpDraftProbed {
                            ok: true,
                            summary: msg,
                        });
                    } else {
                        let _ = tx.send(BgEvent::McpDraftProbed {
                            ok: false,
                            summary: pr.error.unwrap_or_else(|| "Probe failed to connect".into()),
                        });
                    }
                }
                Err(e) => {
                    let _ = tx.send(BgEvent::McpDraftProbed {
                        ok: false,
                        summary: e,
                    });
                }
            }
        });
        return None;
    }

    if form.focused_field == save_btn_idx {
        let use_oauth = form.transport_idx < 2 && form.auth_idx == 1;
        let payload = json!({
            "server_id": sid,
            "display_name": form.display_name.trim(),
            "transport": transport,
            "url": form.url.trim(),
            "command": form.command.trim(),
            "args": args_vec,
            "env": {},
            "secrets": secrets,
            "auth_type": if use_oauth { "oauth2" } else { "" },
        });
        *notice_slot = Some((format!("Saving MCP server `{sid}`..."), Instant::now()));
        tokio::spawn(async move {
            match client.upsert_mcp_server(payload).await {
                Ok(_) => {
                    spawn_load_connectors_and_mcp(client.clone(), agent_id.clone(), tx.clone());
                    if use_oauth {
                        spawn_managed_mcp_browser_oauth(client, agent_id, sid, tx);
                    } else if let Ok(pr) = client.test_mcp_server_typed(&sid).await {
                        let _ = tx.send(BgEvent::McpSingleProbeLoaded {
                            server_id: sid,
                            result: pr,
                        });
                    }
                }
                Err(e) => {
                    let _ = tx.send(BgEvent::Notice(format!("MCP save failed: {e}")));
                }
            }
        });
        return Some(1);
    }

    None
}

fn try_paste_into_active_drawer(state: &mut AppState, pasted: &str) -> bool {
    let clean_one_line = pasted.trim();
    let Some(ref mut drawer) = state.active_drawer else {
        return false;
    };
    match drawer {
        ActiveDrawer::Account {
            inline_form: Some(form),
            ..
        } => match form {
            AccountInlineForm::NzelaApiKey { masked_key } => {
                masked_key.push_str(clean_one_line);
                true
            }
            AccountInlineForm::CustomEndpoint {
                focused_field,
                base_url,
                masked_token,
            } => {
                if *focused_field == 0 {
                    base_url.push_str(clean_one_line);
                } else {
                    masked_token.push_str(clean_one_line);
                }
                true
            }
        },
        ActiveDrawer::Secrets {
            editing: Some((field, k_name, v_val)),
            ..
        } => {
            if *field == 0 {
                k_name.push_str(clean_one_line);
            } else {
                v_val.push_str(clean_one_line);
            }
            true
        }
        ActiveDrawer::Connectors {
            tab,
            catalog_query,
            catalog_searching,
            custom_form,
            secret_modal,
            ..
        } => {
            if let Some(modal) = secret_modal {
                modal.value.push_str(clean_one_line);
                return true;
            }
            if *tab == 2 && *catalog_searching {
                catalog_query.push_str(clean_one_line);
                return true;
            }
            if *tab == 3 {
                if custom_form.transport_idx == 3 && custom_form.focused_field == 1 {
                    custom_form.json_blob.push_str(pasted.trim());
                    return true;
                }
                for ch in clean_one_line.chars() {
                    edit_mcp_custom_form_text(custom_form, Some(ch), false, false);
                }
                return true;
            }
            false
        }
        ActiveDrawer::Apps {
            install_path_input: Some(buf),
            ..
        }
        | ActiveDrawer::Sessions {
            inline_rename: Some(buf),
            ..
        }
        | ActiveDrawer::Files {
            custom_path_input: Some(buf),
            ..
        }
        | ActiveDrawer::Diff {
            commit_input: Some(buf),
            ..
        }
        | ActiveDrawer::Todos {
            goal_input: Some(buf),
            ..
        }
        | ActiveDrawer::Screens {
            action_input: Some(buf),
            ..
        } => {
            buf.push_str(clean_one_line);
            true
        }
        ActiveDrawer::Knowledge {
            input_box: Some((_, buf)),
            ..
        } => {
            buf.push_str(clean_one_line);
            true
        }
        ActiveDrawer::Skills {
            form: Some(draft), ..
        } => {
            match draft.focused_field {
                0 => draft.name.push_str(clean_one_line),
                1 => draft.description.push_str(clean_one_line),
                _ => draft.instructions.push_str(pasted.trim()),
            }
            true
        }
        ActiveDrawer::Snippets {
            form: Some(draft), ..
        } => {
            if draft.focused_field == 0 {
                draft.title.push_str(clean_one_line);
            } else {
                draft.body.push_str(pasted.trim());
            }
            true
        }
        ActiveDrawer::Models { query, .. } => {
            query.push_str(clean_one_line);
            true
        }
        ActiveDrawer::HistorySearch { query, .. } => {
            query.push_str(clean_one_line);
            true
        }
        _ => false,
    }
}

pub(crate) fn memory_and_pin_items(state: &AppState) -> Vec<(Option<String>, String)> {
    let mut items = Vec::new();
    let (_, proj_rules) = read_project_memory_rules(&state.workdir);
    for r in proj_rules {
        items.push((None, r));
    }
    if let Some(ref mem) = state.memory {
        if !mem.goal.trim().is_empty() {
            items.push((None, format!("Goal: {}", mem.goal.trim())));
        }
        for (k, v) in &mem.entries {
            items.push((None, format!("{k}: {v}")));
        }
        for f in &mem.facts {
            items.push((None, f.clone()));
        }
    }
    for p in &state.pins {
        items.push((
            Some(p.message_id.clone()),
            p.text.clone().unwrap_or_else(|| p.message_id.clone()),
        ));
    }
    items
}

pub(crate) fn filtered_files_for_purpose(
    state: &AppState,
    purpose: &FilesDrawerPurpose,
) -> Vec<String> {
    let mut base = filtered_workspace_files(state);
    if matches!(purpose, FilesDrawerPurpose::Transcribe) {
        base.sort_by_key(|p| {
            let low = p.to_lowercase();
            let is_audio = low.ends_with(".wav")
                || low.ends_with(".mp3")
                || low.ends_with(".m4a")
                || low.ends_with(".ogg")
                || low.ends_with(".flac")
                || low.ends_with(".webm");
            if is_audio {
                0usize
            } else {
                1usize
            }
        });
    }
    base
}

pub(crate) const MODEL_PROVIDER_TABS: &[&str] = &[
    "All",
    "Recommended",
    "Anthropic",
    "OpenAI",
    "Google",
    "DeepSeek",
    "Qwen/GLM/Kimi",
];

pub(crate) fn filtered_model_list_by_tab(
    state: &AppState,
    provider_tab: usize,
    query: &str,
) -> Vec<(String, &'static str)> {
    filtered_model_list(state, query)
        .into_iter()
        .filter(|(id, tag)| {
            let low = id.to_lowercase();
            match provider_tab {
                1 => *tag == "app default" || *tag == "app" || *tag == "builtin",
                2 => low.contains("claude") || low.contains("anthropic"),
                3 => {
                    low.contains("gpt")
                        || low.contains("openai")
                        || low.starts_with("o1")
                        || low.starts_with("o3")
                        || low.starts_with("o4")
                }
                4 => low.contains("gemini") || low.contains("google"),
                5 => low.contains("deepseek"),
                6 => {
                    low.contains("qwen")
                        || low.contains("glm")
                        || low.contains("z-ai")
                        || low.contains("kimi")
                        || low.contains("moonshot")
                }
                _ => true,
            }
        })
        .collect()
}

fn apply_selected_model(state: &mut AppState, client: &TideHttpClient, chosen: String) {
    state.model = chosen.clone();
    let mut stored = load_stored_auth();
    stored.model = Some(chosen.clone());
    let _ = save_stored_auth(&stored);
    if let Some(ref cid) = state.conversation_id {
        let c = client.clone();
        let conv = cid.clone();
        let m = chosen.clone();
        tokio::spawn(async move {
            let _ = c.patch_conversation(&conv, None, Some(&m), None).await;
        });
    }
    state.set_notice(format!("Model switched to `{chosen}`"));
}

fn handle_provider_command(
    arg: &str,
    state: &mut AppState,
    client: &TideHttpClient,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) {
    let parts: Vec<&str> = arg.split_whitespace().collect();
    let Some(target_raw) = parts.first().copied() else {
        let current = active_provider_name_for_runtime(client.base_url());
        let url = active_gateway_url_for_runtime(client.base_url());
        let dig_ready = if discover_digitorn_gateway_key().is_some() {
            "pret"
        } else {
            "cle absente"
        };
        let vck_ready = if discover_vercel_gateway_key().is_some() {
            "pret"
        } else {
            "cle absente"
        };
        state.set_notice(format!(
            "Provider: {current} ({url}) · /provider digitorn ({dig_ready}) | /provider vercel ({vck_ready}) | /provider nzela"
        ));
        return;
    };

    let target = target_raw.to_lowercase();
    let explicit_key = parts
        .get(1)
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty());

    let new_model = match target.as_str() {
        "digitorn" => {
            let Some(key) = explicit_key.or_else(discover_digitorn_gateway_key) else {
                state.set_notice("Cle Digitorn introuvable (~/.config/digitorn/gateway-key). Passe `/provider digitorn <cle>`.");
                return;
            };
            let cfg = StoredProviderConfig {
                provider: "digitorn".to_string(),
                gateway_url: DEFAULT_DIGITORN_GATEWAY_URL.to_string(),
                api_key: Some(key),
                default_model: Some(DEFAULT_DIGITORN_MODEL_ID.to_string()),
                byok_mode: true,
            };
            if let Err(e) = save_stored_provider(&cfg) {
                state.set_notice(format!("Impossible d'enregistrer provider.json : {e}"));
                return;
            }
            DEFAULT_DIGITORN_MODEL_ID.to_string()
        }
        "vercel" => {
            let Some(key) = explicit_key.or_else(discover_vercel_gateway_key) else {
                state.set_notice(
                    "Cle Vercel AI Gateway introuvable. Passe `/provider vercel <vck_...>`.",
                );
                return;
            };
            let cfg = StoredProviderConfig {
                provider: "vercel".to_string(),
                gateway_url: DEFAULT_VERCEL_AI_GATEWAY_URL.to_string(),
                api_key: Some(key),
                default_model: Some(DEFAULT_VERCEL_MODEL_ID.to_string()),
                byok_mode: true,
            };
            if let Err(e) = save_stored_provider(&cfg) {
                state.set_notice(format!("Impossible d'enregistrer provider.json : {e}"));
                return;
            }
            DEFAULT_VERCEL_MODEL_ID.to_string()
        }
        "nzela" | "default" | "reset" => {
            if let Err(e) = clear_stored_provider() {
                state.set_notice(format!("Impossible de reinitialiser provider.json : {e}"));
                return;
            }
            DEFAULT_MODEL_ID.to_string()
        }
        other => {
            state.set_notice(format!(
                "Provider inconnu `{other}`. Utilise `/provider digitorn`, `/provider vercel` ou `/provider nzela`."
            ));
            return;
        }
    };

    state.gateway_models.clear();
    state.model = new_model.clone();
    let mut stored_auth = load_stored_auth();
    stored_auth.model = Some(new_model.clone());
    let _ = save_stored_auth(&stored_auth);

    let base_url = client.base_url().to_string();
    let workdir = PathBuf::from(&state.workdir);
    let c = client.clone();
    let tx = bg_tx.clone();
    let conv_opt = state.conversation_id.clone();
    let label = target.clone();
    let chosen_model = new_model.clone();

    state.set_notice(format!(
        "Bascule du daemon local vers `{label}` ({chosen_model})..."
    ));
    tokio::spawn(async move {
        let restart_res =
            tokio::task::spawn_blocking(move || restart_managed_local_daemon(&base_url, &workdir))
                .await;

        match restart_res {
            Ok(Ok(_)) => {
                let gw_url = active_gateway_url();
                let list = c.fetch_gateway_models(&gw_url).await;
                if !list.is_empty() {
                    let _ = tx.send(BgEvent::GatewayModelsLoaded(list));
                }
                if let Some(conv) = conv_opt {
                    let _ = c
                        .patch_conversation(&conv, None, Some(&chosen_model), None)
                        .await;
                }
                let _ = tx.send(BgEvent::Notice(format!(
                    "Provider actif : `{label}` ({gw_url}) · modele `{chosen_model}`"
                )));
            }
            Ok(Err(e)) => {
                let _ = tx.send(BgEvent::Notice(format!("Erreur redemarrage daemon : {e}")));
            }
            Err(e) => {
                let _ = tx.send(BgEvent::Notice(format!("Erreur redemarrage daemon : {e}")));
            }
        }
    });
}

pub(crate) fn filtered_model_list(state: &AppState, query: &str) -> Vec<(String, &'static str)> {
    let mut items: Vec<(String, &'static str)> = Vec::new();
    if let Some(models) = state
        .agent_info
        .as_ref()
        .and_then(|a| a.interface.as_ref())
        .map(|i| &i.models)
    {
        for m in models {
            let allowed_on_gateway = state.gateway_models.is_empty()
                || state.gateway_models.iter().any(|gm| gm == &m.id);
            if !allowed_on_gateway {
                continue;
            }
            let tag = if m.default { "app default" } else { "app" };
            if !items.iter().any(|(x, _)| x == &m.id) {
                items.push((m.id.clone(), tag));
            }
        }
    }
    for gm in &state.gateway_models {
        if !items.iter().any(|(x, _)| x == gm) {
            items.push((gm.clone(), "gateway"));
        }
    }
    if items.is_empty() {
        for fallback in [
            "deepseek/deepseek-v4.1-flash",
            "z-ai/glm-5.3-flash",
            "z-ai/glm-5.3",
            "qwen/qwen3.8-27b",
            "moonshotai/kimi-k2.7-code",
        ] {
            items.push((fallback.to_string(), "builtin"));
        }
    }
    if !items.iter().any(|(x, _)| x == &state.model) && !state.model.trim().is_empty() {
        items.insert(0, (state.model.clone(), "custom"));
    }

    let q = query.trim().to_lowercase();
    if q.is_empty() {
        return items;
    }
    items
        .into_iter()
        .filter(|(id, _)| {
            let low = id.to_lowercase();
            low.contains(&q) || fuzzy_subsequence(&q, &low)
        })
        .collect()
}

pub(crate) fn mode_accent(state: &AppState) -> Color {
    if let Some(spec) = state.active_mode_spec() {
        if let Some(ref acc) = spec.accent {
            return match acc.to_lowercase().as_str() {
                "cyan" | "sky" | "teal" => TIDE_CYAN,
                "amber" | "orange" | "yellow" => TIDE_AMBER,
                "green" | "emerald" => TIDE_GREEN,
                "purple" | "violet" | "indigo" => TIDE_PURPLE,
                "red" | "rose" => TIDE_ROSE,
                _ => TIDE_BLUE,
            };
        }
    }
    match state.mode.to_lowercase().as_str() {
        "plan" => TIDE_CYAN,
        "review" => TIDE_AMBER,
        "" => TIDE_CYAN,
        _ => TIDE_BLUE,
    }
}

pub(crate) fn context_pressure_color(pct: u64) -> Color {
    if pct >= 85 {
        TIDE_ROSE
    } else if pct >= 65 {
        TIDE_AMBER
    } else {
        TIDE_GREEN
    }
}

pub(crate) fn capitalize(s: &str) -> String {
    let mut chars = s.chars();
    match chars.next() {
        None => String::new(),
        Some(f) => f.to_uppercase().collect::<String>() + chars.as_str(),
    }
}

fn make_client_message_id() -> String {
    let nanos = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_nanos())
        .unwrap_or(0);
    format!("cmsg_cli_{nanos:x}")
}

fn scroll_stage_or_drawer(state: &mut AppState, lines: usize, up: bool) {
    if let Some(ref mut pending) = state.pending_interaction {
        match &mut pending.kind {
            InteractionKind::ToolApproval { scroll_offset, .. }
            | InteractionKind::PlanReview { scroll_offset, .. } => {
                if up {
                    *scroll_offset = scroll_offset.saturating_sub(lines);
                } else {
                    *scroll_offset = scroll_offset.saturating_add(lines);
                }
                return;
            }
            _ => {}
        }
    }
    if let Some(ref mut drawer) = state.active_drawer {
        match drawer {
            ActiveDrawer::Trace { scroll }
            | ActiveDrawer::Replay { scroll, .. }
            | ActiveDrawer::Diff { scroll, .. } => {
                if up {
                    *scroll = scroll.saturating_sub(lines);
                } else {
                    *scroll = scroll.saturating_add(lines);
                }
                return;
            }
            _ => {}
        }
    }
    if up {
        state.chat_scroll_from_bottom = state.chat_scroll_from_bottom.saturating_add(lines);
    } else {
        state.chat_scroll_from_bottom = state.chat_scroll_from_bottom.saturating_sub(lines);
    }
}

fn start_live_voice_recording(
    active_voice_recorder: &mut Option<LiveVoiceRecorder>,
    state: &mut AppState,
) {
    if active_voice_recorder.is_some() {
        return;
    }
    match LiveVoiceRecorder::start() {
        Ok(rec) => {
            let backend = rec.backend_name.to_string();
            let wave = rec.waveform_bar(0);
            state.voice_status_banner = Some((backend.clone(), wave, 0));
            *active_voice_recorder = Some(rec);
            state.active_drawer = None;
            state.set_notice(format!(
                "Recording microphone ({backend}) - press Enter to transcribe or Esc to cancel"
            ));
        }
        Err(e) => state.set_notice(e),
    }
}

fn finish_voice_recording_and_transcribe(
    rec: LiveVoiceRecorder,
    state: &mut AppState,
    client: &TideHttpClient,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) {
    match rec.stop_to_wav_file() {
        Ok((wav_path, byte_len)) => {
            state.set_notice(format!(
                "Transcribing {} kB voice clip...",
                (byte_len / 1024).max(1)
            ));
            let c = client.clone();
            let tx = bg_tx.clone();
            tokio::spawn(async move {
                let res = c.transcribe_audio(&wav_path).await;
                let _ = std::fs::remove_file(&wav_path);
                match res {
                    Ok(text) => {
                        let _ = tx.send(BgEvent::AudioTranscribed(text));
                    }
                    Err(e) => {
                        let _ =
                            tx.send(BgEvent::Notice(format!("Voice transcription failed: {e}")));
                    }
                }
            });
        }
        Err(e) => state.set_notice(e),
    }
}

fn persist_project_permission_rule(state: &mut AppState, pattern: &str) {
    let clean = pattern.trim().to_string();
    if clean.is_empty() {
        return;
    }
    if !state
        .permission_rules
        .iter()
        .any(|r| r.pattern == clean && r.scope == "project")
    {
        state.permission_rules.push(PermissionRule {
            pattern: clean.clone(),
            scope: "project".to_string(),
        });
        let _ = save_permission_rules_for_scope(&state.workdir, "project", &state.permission_rules);
    }
    state.set_notice(format!("Always allowing `{clean}` in this project"));
}

fn remove_saved_permission_rule(state: &mut AppState, idx: usize) {
    if idx < state.permission_rules.len() {
        let removed = state.permission_rules.remove(idx);
        let _ = save_permission_rules_for_scope(
            &state.workdir,
            &removed.scope,
            &state.permission_rules,
        );
        state.set_notice(format!("Removed permission rule `{}`", removed.pattern));
    }
}

fn spawn_refresh_git_diff_stat(workdir: String, tx: mpsc::UnboundedSender<BgEvent>) {
    tokio::task::spawn_blocking(move || {
        let stat = compute_git_diff_shortstat(&workdir);
        let _ = tx.send(BgEvent::GitDiffStatLoaded(stat));
    });
}

pub(crate) fn latest_turn_copy_candidates(state: &AppState) -> Vec<CopyCandidate> {
    for turn in state.turns.iter().rev() {
        let mut combined = String::new();
        if !turn.lead_in_text.trim().is_empty() {
            combined.push_str(turn.lead_in_text.trim());
        }
        if !turn.trailing_text.trim().is_empty() {
            if !combined.is_empty() {
                combined.push_str("\n\n");
            }
            combined.push_str(turn.trailing_text.trim());
        }
        if !combined.is_empty() {
            return extract_copy_candidates(&combined);
        }
    }
    Vec::new()
}

pub(crate) fn filtered_prompt_history(editor: &ComposerEditor, query: &str) -> Vec<String> {
    let q = query.trim().to_lowercase();
    editor
        .history()
        .iter()
        .rev()
        .filter(|h| {
            if q.is_empty() {
                true
            } else {
                let low = h.to_lowercase();
                low.contains(&q) || fuzzy_subsequence(&q, &low)
            }
        })
        .take(80)
        .cloned()
        .collect()
}

fn open_copy_drawer(state: &mut AppState) {
    let cands = latest_turn_copy_candidates(state);
    if cands.is_empty() {
        state.set_notice("No assistant response or code block available to copy yet");
    } else if cands.len() == 1 {
        match copy_text_to_clipboard(&cands[0].content) {
            Ok(b) => state.set_notice(format!("Copied {} to {b}", cands[0].label)),
            Err(e) => state.set_notice(format!("Copy failed: {e}")),
        }
    } else {
        state.active_drawer = Some(ActiveDrawer::Copy { selected: 0 });
    }
}

fn open_doctor_drawer(
    state: &mut AppState,
    client: &TideHttpClient,
    bg_tx: &mpsc::UnboundedSender<BgEvent>,
) {
    state.active_drawer = Some(ActiveDrawer::Doctor {
        selected: 0,
        daemon_latency_ms: None,
    });
    let c = client.clone();
    let tx = bg_tx.clone();
    tokio::spawn(async move {
        let t0 = Instant::now();
        let ok = c.get_me().await.is_ok() || c.list_agents().await.is_ok();
        let lat = ok.then(|| t0.elapsed().as_millis() as u64);
        let _ = tx.send(BgEvent::DoctorPingLoaded(lat));
    });
}

pub(crate) fn build_doctor_rows(
    state: &AppState,
    daemon_latency_ms: Option<u64>,
) -> Vec<DoctorCheckRow> {
    let mut rows = Vec::new();
    rows.push(DoctorCheckRow {
        ok: daemon_latency_ms.is_some(),
        warn: daemon_latency_ms.is_none(),
        label: "TideRT Runtime (/v1)".into(),
        detail: match daemon_latency_ms {
            Some(ms) => format!("{} · healthy ({ms}ms)", state.base_url),
            None => format!("{} · probing latency...", state.base_url),
        },
    });

    let signed_in =
        state.user_label.is_some() || state.me.as_ref().and_then(|m| m.user.as_ref()).is_some();
    let who = state
        .user_label
        .as_deref()
        .or_else(|| {
            state
                .me
                .as_ref()
                .and_then(|m| m.user.as_ref())
                .and_then(|u| u.email.as_deref().or(u.name.as_deref()))
        })
        .unwrap_or("not signed in (run `/login`)");
    rows.push(DoctorCheckRow {
        ok: signed_in,
        warn: !signed_in,
        label: "Nzela ID & Account".into(),
        detail: format!("{who} · model `{}`", state.model),
    });

    rows.push(DoctorCheckRow {
        ok: true,
        warn: false,
        label: "Active Application".into(),
        detail: format!(
            "{} (`{}`) · mode `{}` · {} sealed secret(s)",
            state.app_display_name(),
            state.agent,
            if state.mode.is_empty() {
                "default"
            } else {
                &state.mode
            },
            state.app_secrets.len()
        ),
    });

    let linked_c = state.connectors.iter().filter(|c| c.is_connected()).count();
    let failing_mcp = state.mcp_probes.values().filter(|p| !p.ok).count();
    rows.push(DoctorCheckRow {
        ok: failing_mcp == 0,
        warn: failing_mcp > 0,
        label: "MCP & Connectors".into(),
        detail: format!(
            "{linked_c}/{} app connectors · {} installed MCP servers ({} failing probe)",
            state.connectors.len(),
            state.mcp_servers.len(),
            failing_mcp
        ),
    });

    rows.extend(collect_local_toolchain_checks(
        &state.workdir,
        state.gh_cli_login.as_deref(),
    ));
    rows
}
