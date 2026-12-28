use std::cell::RefCell;

use ratatui::layout::{Alignment, Constraint, Direction, Layout, Rect};
use ratatui::style::{Color, Modifier, Style};
use ratatui::text::{Line, Span};
use ratatui::widgets::{Block, BorderType, Borders, Clear, Paragraph};
use unicode_width::UnicodeWidthStr;

use crate::config::abbreviate_workdir;
use crate::input::ComposerEditor;
use crate::markdown::{
    parse_inline_spans, render_diff_lines, render_ide_code_rows, render_ide_diff_rows,
    render_ide_search_rows, render_ide_terminal_rows, render_markdown_lines,
    render_markdown_lines_tagged, wrap_plain_str,
};
use crate::mcp_catalog::{
    filtered_mcp_presets, sanitize_mcp_server_id, McpCatalogCategory, STARTER_SKILL_TEMPLATES,
};
use crate::protocol::{TideAttachment, TideConversationListItem};
use crate::state::{
    describe_tool_step, format_duration_ms, format_relative_timestamp, format_tokens,
    split_dir_and_base, truncate_one_line, AccountInlineForm, ActiveDrawer, AgentStepItem,
    AppState, FileChangeKind, FilesDrawerPurpose, InteractionKind, MouseTextSelection,
    PendingInteraction, PlanRevisionStatus, RuntimeStatus, StepStatus, ToolActionCategory,
    TurnLifecycle, TurnRecord,
};
use crate::tui::{
    active_slash_ghost_completion, build_doctor_rows, capitalize, catalog_preset_actions,
    context_pressure_color, filtered_files_for_purpose, filtered_model_list_by_tab,
    filtered_prompt_history, latest_turn_copy_candidates, managed_mcp_actions,
    matching_file_mentions, matching_slash_commands, memory_and_pin_items, mode_accent,
    native_connector_actions, PromptInterceptMode, SlashCommandSpec, MODEL_PROVIDER_TABS,
    SLASH_CATEGORIES, TIDE_AMBER, TIDE_BLUE, TIDE_CANVAS_BG, TIDE_CYAN, TIDE_GREEN, TIDE_MUTED,
    TIDE_ORB_FRAMES, TIDE_PURPLE, TIDE_ROSE, TIDE_SURFACE,
};

const CARD_BORDER: Color = Color::Rgb(34, 42, 56);
const LIVE_CARD_BORDER: Color = Color::Rgb(28, 78, 114);
const ERR_CARD_BORDER: Color = Color::Rgb(136, 34, 56);
const WELL_BORDER: Color = Color::Rgb(28, 36, 50);
const CONSOLE_WELL_BG: Color = Color::Rgb(11, 14, 20);
const COMPOSER_BG: Color = Color::Rgb(14, 18, 26);
const COMPOSER_IDLE_BORDER: Color = Color::Rgb(42, 52, 68);
const STATUS_BAR_BG: Color = Color::Rgb(10, 13, 18);
const KBD_BG: Color = Color::Rgb(23, 30, 42);
const KBD_FG: Color = Color::Rgb(186, 214, 242);
const MENTION_CHIP_BG: Color = Color::Rgb(26, 44, 68);
const FG_BRIGHT: Color = Color::Rgb(238, 242, 248);
const FG_SECONDARY: Color = Color::Rgb(164, 177, 198);
const FG_DIM: Color = Color::Rgb(96, 110, 132);
const FG_ON_ACCENT: Color = Color::Rgb(7, 9, 13);
const SELECTION_BG: Color = Color::Rgb(28, 78, 138);
const SELECTION_FG: Color = Color::Rgb(245, 249, 255);

#[derive(Debug, Clone)]
pub(crate) enum ClickAction {
    ToggleTurnRollup(usize),
    ToggleToolStepDetail {
        turn_idx: usize,
        step_idx: usize,
    },
    CopyCodeSnippet {
        lang: String,
        code: String,
    },
    RetryLastTurn,
    SelectModel(String),
    RunQuickPrompt(usize),
    ScrollToBottom,
    OpenConnectorsDrawer,
    OpenModelsDrawer,
    OpenWorkdirDrawer,
    OpenDiffDrawer,
    OpenContextDrawer,
    OpenBackgroundDrawer,
    OpenSessionsDrawer,
    OpenTodosDrawer,
    OpenQueueDrawer,
    OpenControlCenter,
    CycleMode,
    CycleEffort,
    RemoveLastAttachment,
    StartVoiceDictation,
    FinishVoiceDictation,
    CancelVoiceDictation,
    PasteClipboardImage,
    OpenExternalEditor,
    FocusComposerArea {
        inner_x: u16,
        inner_y: u16,
        text_width: usize,
        scroll_y: usize,
    },
    SlashSelectCategory(usize),
    SlashExecuteRow(usize),
    MentionSelectRow(usize),
    CloseDrawer,
    DrawerSelectTab(usize),
    DrawerActivateAction(usize),
    DrawerSelectRelativeRow(isize),
    McpSelectCatalogCategory(usize),
    InteractionToolApproval(usize),
    InteractionQuestionChoice(usize),
    InteractionCancel,
    InteractionFormField(usize),
    InteractionConnectorAction(usize),
    InteractionPlanAction(usize),
}

thread_local! {
    static FRAME_CLICK_REGIONS: RefCell<Vec<(Rect, ClickAction)>> = const { RefCell::new(Vec::new()) };
    static PENDING_DRAWER_SPANS: RefCell<Vec<(String, Vec<(u16, u16, ClickAction)>)>> = const { RefCell::new(Vec::new()) };
}

pub(crate) fn clear_click_regions() {
    FRAME_CLICK_REGIONS.with(|r| r.borrow_mut().clear());
    PENDING_DRAWER_SPANS.with(|r| r.borrow_mut().clear());
}

fn plain_line_key(line: &Line<'_>) -> String {
    line.spans.iter().map(|s| s.content.as_ref()).collect()
}

pub(crate) fn register_click_region(rect: Rect, action: ClickAction) {
    if rect.width == 0 || rect.height == 0 {
        return;
    }
    FRAME_CLICK_REGIONS.with(|r| r.borrow_mut().push((rect, action)));
}

pub(crate) fn hit_test_click(col: u16, row: u16) -> Option<ClickAction> {
    FRAME_CLICK_REGIONS.with(|r| {
        r.borrow()
            .iter()
            .rev()
            .find(|(rect, _)| {
                col >= rect.x
                    && col < rect.x.saturating_add(rect.width)
                    && row >= rect.y
                    && row < rect.y.saturating_add(rect.height)
            })
            .map(|(_, act)| act.clone())
    })
}
const USER_BUBBLE_BG: Color = Color::Rgb(19, 25, 36);
const USER_BUBBLE_ACCENT: Color = Color::Rgb(56, 189, 248);
const ROLLUP_BG: Color = Color::Rgb(14, 18, 26);
const PILL_INACTIVE_BG: Color = Color::Rgb(21, 27, 38);
const ROW_SELECTED_BG: Color = Color::Rgb(27, 36, 52);
const INPUT_BOX_BG: Color = Color::Rgb(10, 13, 19);
const ERR_BORDER: Color = Color::Rgb(225, 29, 72);
const ERR_BG: Color = Color::Rgb(34, 13, 21);
const ERR_FG: Color = Color::Rgb(253, 164, 175);
const ERR_TITLE_FG: Color = Color::Rgb(251, 113, 133);

fn spans_visual_width(spans: &[Span<'_>]) -> usize {
    spans
        .iter()
        .map(|sp| UnicodeWidthStr::width(sp.content.as_ref()))
        .sum()
}

fn frame_card_row(
    content_spans: Vec<Span<'static>>,
    inner_w: usize,
    border_color: Color,
    bg_color: Color,
) -> Line<'static> {
    let mut clipped: Vec<Span<'static>> = Vec::new();
    let max_content_w = inner_w.saturating_sub(3);
    let mut used = 0usize;
    for sp in content_spans {
        let sw = UnicodeWidthStr::width(sp.content.as_ref());
        if used + sw <= max_content_w {
            clipped.push(sp);
            used += sw;
        } else {
            let avail = max_content_w.saturating_sub(used);
            if avail > 1 {
                let trunc = truncate_one_line(sp.content.as_ref(), avail);
                let tw = UnicodeWidthStr::width(trunc.as_str());
                clipped.push(Span::styled(trunc, sp.style));
                used += tw;
            }
            break;
        }
    }
    let right_pad = " ".repeat(inner_w.saturating_sub(2 + used));
    let mut line_spans = vec![
        Span::raw("  "),
        Span::styled("│", Style::default().fg(border_color)),
        Span::styled("  ", Style::default().bg(bg_color)),
    ];
    line_spans.extend(clipped);
    line_spans.push(Span::styled(right_pad, Style::default().bg(bg_color)));
    line_spans.push(Span::styled("│", Style::default().fg(border_color)));
    Line::from(line_spans)
}

fn tokenize_user_prompt_spans(line: &str) -> Vec<Span<'static>> {
    let base_st = Style::default()
        .fg(Color::Rgb(248, 250, 252))
        .bg(USER_BUBBLE_BG)
        .add_modifier(Modifier::BOLD);
    let chip_st = Style::default()
        .fg(Color::Rgb(186, 230, 253))
        .bg(MENTION_CHIP_BG)
        .add_modifier(Modifier::BOLD);

    let mut out: Vec<Span<'static>> = Vec::new();
    let mut plain_buf = String::new();
    for tok in line.split_inclusive(' ') {
        let trimmed = tok.trim_end_matches(' ');
        let trail = &tok[trimmed.len()..];
        let is_chip = (trimmed.starts_with('@') && trimmed.len() > 1)
            || (trimmed.starts_with('/') && trimmed.len() > 1 && !trimmed.contains("//"))
            || (trimmed.starts_with("[Pasted #") && trimmed.ends_with(']'));
        if is_chip {
            if !plain_buf.is_empty() {
                out.push(Span::styled(std::mem::take(&mut plain_buf), base_st));
            }
            out.push(Span::styled(trimmed.to_string(), chip_st));
            if !trail.is_empty() {
                plain_buf.push_str(trail);
            }
        } else {
            plain_buf.push_str(tok);
        }
    }
    if !plain_buf.is_empty() {
        out.push(Span::styled(plain_buf, base_st));
    }
    out
}

/// Renders a user prompt as a distinct dark-slate `<ConversationBubble />` with a left sky `▌` accent bar
/// and luminous inline `@file` / `@git:diff` / `/command` chips.
fn render_user_prompt_card(
    prompt: &str,
    attachments: &[TideAttachment],
    width: usize,
) -> Vec<Line<'static>> {
    let card_w = width.saturating_sub(2).max(20);
    let text_w = card_w.saturating_sub(4).max(12);
    let mut out = Vec::new();

    let raw_lines: Vec<&str> = if prompt.is_empty() {
        vec![""]
    } else {
        prompt.lines().collect()
    };

    for raw_line in raw_lines {
        for wrapped in wrap_plain_str(raw_line, text_w) {
            let used = UnicodeWidthStr::width(wrapped.as_str());
            let pad = " ".repeat(card_w.saturating_sub(2 + used));
            let mut row_spans = vec![
                Span::raw("  "),
                Span::styled(
                    "▌ ",
                    Style::default().fg(USER_BUBBLE_ACCENT).bg(USER_BUBBLE_BG),
                ),
            ];
            row_spans.extend(tokenize_user_prompt_spans(&wrapped));
            row_spans.push(Span::styled(pad, Style::default().bg(USER_BUBBLE_BG)));
            out.push(Line::from(row_spans));
        }
    }

    if !attachments.is_empty() {
        let chips = attachments
            .iter()
            .map(|a| match a.size {
                Some(sz) if sz >= 1024 => format!(" + {} · {}kB ", a.name, sz / 1024),
                _ => format!(" + {} ", a.name),
            })
            .collect::<Vec<_>>()
            .join(" ");
        let chips_trunc = truncate_one_line(&chips, text_w);
        let used = UnicodeWidthStr::width(chips_trunc.as_str());
        let pad = " ".repeat(card_w.saturating_sub(2 + used));
        out.push(Line::from(vec![
            Span::raw("  "),
            Span::styled(
                "▌ ",
                Style::default().fg(USER_BUBBLE_ACCENT).bg(USER_BUBBLE_BG),
            ),
            Span::styled(
                chips_trunc,
                Style::default()
                    .fg(KBD_FG)
                    .bg(MENTION_CHIP_BG)
                    .add_modifier(Modifier::BOLD),
            ),
            Span::styled(pad, Style::default().bg(USER_BUBBLE_BG)),
        ]));
    }

    out
}

/// Renders a clean, wrapped rounded Alert Card matching the desktop client's error banner.
fn render_error_card(
    title: &str,
    message: &str,
    candidates: &[String],
    width: usize,
) -> Vec<Line<'static>> {
    let inner_w = width.saturating_sub(4).max(24);
    let badge = format!("! {}", truncate_one_line(title, inner_w.saturating_sub(6)));
    let badge_w = UnicodeWidthStr::width(badge.as_str());
    let top_dashes = "─".repeat(inner_w.saturating_sub(badge_w + 3));

    let mut out = vec![Line::from(vec![
        Span::raw("  "),
        Span::styled("╭─ ", Style::default().fg(ERR_BORDER)),
        Span::styled(
            badge,
            Style::default()
                .fg(ERR_TITLE_FG)
                .add_modifier(Modifier::BOLD),
        ),
        Span::styled(format!(" {top_dashes}╮"), Style::default().fg(ERR_BORDER)),
    ])];

    let body_avail = inner_w.saturating_sub(4).max(14);
    let base_st = Style::default().fg(ERR_FG).bg(ERR_BG);
    for para in message.lines() {
        let trimmed = para.trim();
        if trimmed.is_empty() {
            continue;
        }
        for wrapped in wrap_plain_str(trimmed, body_avail) {
            let inline = parse_inline_spans(&wrapped, base_st);
            out.push(frame_card_row(inline, inner_w, ERR_BORDER, ERR_BG));
        }
    }

    if !candidates.is_empty() {
        let hint = format!("Suggested models (`/model`): {}", candidates.join(", "));
        for wrapped in wrap_plain_str(&hint, body_avail) {
            let inline = parse_inline_spans(
                &wrapped,
                Style::default().fg(Color::Rgb(125, 211, 252)).bg(ERR_BG),
            );
            out.push(frame_card_row(inline, inner_w, ERR_BORDER, ERR_BG));
        }
    }

    out.push(frame_card_row(
        vec![
            Span::styled(
                " Retry ",
                Style::default()
                    .fg(FG_BRIGHT)
                    .bg(Color::Rgb(88, 28, 44))
                    .add_modifier(Modifier::BOLD),
            ),
            Span::styled("  ", Style::default().bg(ERR_BG)),
            Span::styled(
                " Change model (/model) ",
                Style::default()
                    .fg(KBD_FG)
                    .bg(Color::Rgb(54, 24, 38))
                    .add_modifier(Modifier::BOLD),
            ),
        ],
        inner_w,
        ERR_BORDER,
        ERR_BG,
    ));

    out.push(Line::from(vec![
        Span::raw("  "),
        Span::styled(
            format!("╰{}╯", "─".repeat(inner_w)),
            Style::default().fg(ERR_BORDER),
        ),
    ]));
    out
}

/// Renders an understated muted pill for user-initiated `Esc` interruption (matching Desktop `<Ban /> Tour interrompu`).
fn render_interrupted_pill(width: usize) -> Line<'static> {
    let pill_w = width.saturating_sub(2).max(24);
    let label = "  o  Tour interrompu · Echap";
    let retry_pill = " [Click relancer] ";
    let used = UnicodeWidthStr::width(label);
    let r_w = UnicodeWidthStr::width(retry_pill);
    if used + r_w + 2 <= pill_w {
        let gap = " ".repeat(pill_w - used - r_w);
        Line::from(vec![
            Span::raw("  "),
            Span::styled(
                format!("{label}{gap}"),
                Style::default().fg(TIDE_MUTED).bg(ROLLUP_BG),
            ),
            Span::styled(
                retry_pill,
                Style::default()
                    .fg(TIDE_CYAN)
                    .bg(ROLLUP_BG)
                    .add_modifier(Modifier::BOLD),
            ),
        ])
    } else {
        let pad = " ".repeat(pill_w.saturating_sub(used));
        Line::from(vec![
            Span::raw("  "),
            Span::styled(
                format!("{label}{pad}"),
                Style::default().fg(TIDE_MUTED).bg(ROLLUP_BG),
            ),
        ])
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum RollupDisplayMode {
    Folded,
    LiveWorking,
    FullExpanded,
}

/// Terminal equivalent of the desktop client's `<TextShimmer />`: glides a smooth 24-bit silver-sky
/// luminescence wave across the active running tool headline while batching unlit glyphs into minimal spans.
fn build_shimmer_spans(text: &str, shimmer_tick: usize, bg: Color) -> Vec<Span<'static>> {
    let chars: Vec<char> = text.chars().collect();
    if chars.is_empty() {
        return Vec::new();
    }
    let cycle = chars.len() + 10;
    let peak = (shimmer_tick * 2) % cycle;
    let base_col = Color::Rgb(176, 190, 210);
    let mut spans: Vec<Span<'static>> = Vec::with_capacity(10);
    let mut base_buf = String::new();

    for (i, ch) in chars.into_iter().enumerate() {
        let dist = i.abs_diff(peak);
        let hi_col = match dist {
            0 => Some(Color::Rgb(248, 250, 252)),
            1 => Some(Color::Rgb(186, 230, 253)),
            2 => Some(Color::Rgb(125, 211, 252)),
            3 => Some(Color::Rgb(226, 232, 240)),
            _ => None,
        };
        if let Some(col) = hi_col {
            if !base_buf.is_empty() {
                spans.push(Span::styled(
                    std::mem::take(&mut base_buf),
                    Style::default()
                        .fg(base_col)
                        .bg(bg)
                        .add_modifier(Modifier::BOLD),
                ));
            }
            spans.push(Span::styled(
                ch.to_string(),
                Style::default().fg(col).bg(bg).add_modifier(Modifier::BOLD),
            ));
        } else {
            base_buf.push(ch);
        }
    }
    if !base_buf.is_empty() {
        spans.push(Span::styled(
            base_buf,
            Style::default()
                .fg(base_col)
                .bg(bg)
                .add_modifier(Modifier::BOLD),
        ));
    }
    spans
}

fn tool_badge_palette(category: ToolActionCategory, badge: &str) -> (Color, Color) {
    match category {
        ToolActionCategory::Read => (Color::Rgb(125, 211, 252), Color::Rgb(18, 34, 52)),
        ToolActionCategory::Edit => match badge {
            "NEW " => (TIDE_GREEN, Color::Rgb(14, 38, 28)),
            "DEL " => (ERR_TITLE_FG, Color::Rgb(44, 18, 26)),
            _ => (TIDE_AMBER, Color::Rgb(42, 30, 14)),
        },
        ToolActionCategory::Command => (Color::Rgb(192, 132, 252), Color::Rgb(32, 22, 48)),
        ToolActionCategory::Search => (TIDE_CYAN, Color::Rgb(16, 36, 48)),
        ToolActionCategory::Vcs => (Color::Rgb(56, 189, 248), Color::Rgb(18, 34, 48)),
        ToolActionCategory::Web => (Color::Rgb(45, 212, 191), Color::Rgb(14, 36, 38)),
        ToolActionCategory::Memory => (TIDE_AMBER, Color::Rgb(38, 28, 16)),
        ToolActionCategory::External => (TIDE_GREEN, Color::Rgb(16, 38, 32)),
    }
}

pub(crate) struct TaggedStageLine {
    pub(crate) line: Line<'static>,
    pub(crate) row_action: Option<ClickAction>,
    pub(crate) span_actions: Vec<(u16, u16, ClickAction)>,
}

impl TaggedStageLine {
    fn plain(line: Line<'static>) -> Self {
        Self {
            line,
            row_action: None,
            span_actions: Vec::new(),
        }
    }

    fn row(line: Line<'static>, row_action: Option<ClickAction>) -> Self {
        Self {
            line,
            row_action,
            span_actions: Vec::new(),
        }
    }
}

#[cfg(test)]
pub(crate) fn render_completed_turn_lines(
    turn: &TurnRecord,
    width: usize,
    show_work: bool,
    expand_steps: bool,
) -> Vec<Line<'static>> {
    render_turn_lines(turn, 0, width, show_work, expand_steps, "*", 0, true)
        .into_iter()
        .map(|t| t.line)
        .collect()
}

#[allow(clippy::too_many_arguments)]
pub(crate) fn render_turn_lines(
    turn: &TurnRecord,
    turn_idx: usize,
    width: usize,
    show_work: bool,
    global_expand_steps: bool,
    orb: &str,
    shimmer_tick: usize,
    has_thinking_feature: bool,
) -> Vec<TaggedStageLine> {
    let mut out: Vec<TaggedStageLine> = Vec::new();
    let is_running = turn.status == TurnLifecycle::Running;
    let action_count = turn.action_step_count();
    let expand_steps = turn.is_expanded(global_expand_steps);

    if let Some(ref prompt) = turn.user_prompt {
        for l in render_user_prompt_card(prompt, &turn.attachments, width) {
            out.push(TaggedStageLine::plain(l));
        }
        out.push(TaggedStageLine::plain(Line::default()));
    }

    if !turn.lead_in_text.trim().is_empty() {
        let md = render_markdown_lines_tagged(&turn.lead_in_text, width);
        for item in md {
            let act = item
                .copy_code
                .map(|(lang, code)| ClickAction::CopyCodeSnippet { lang, code });
            out.push(TaggedStageLine::row(item.line, act));
        }
        out.push(TaggedStageLine::plain(Line::default()));
    }

    let has_text_anywhere =
        !turn.lead_in_text.trim().is_empty() || !turn.trailing_text.trim().is_empty();
    let show_rollup =
        show_work && (action_count > 0 || (expand_steps && turn.has_any_trace_steps()));

    if show_rollup {
        let is_live_working = is_running;
        let display_mode = match turn.expanded_override {
            Some(true) => RollupDisplayMode::FullExpanded,
            Some(false) => RollupDisplayMode::Folded,
            None => {
                if global_expand_steps {
                    RollupDisplayMode::FullExpanded
                } else if is_live_working {
                    RollupDisplayMode::LiveWorking
                } else {
                    RollupDisplayMode::Folded
                }
            }
        };
        let rollup_live_orb = is_live_working.then_some(orb);
        for (l, act) in render_turn_rollup_lines(
            turn,
            turn_idx,
            width,
            display_mode,
            rollup_live_orb,
            shimmer_tick,
        ) {
            out.push(TaggedStageLine::row(l, act));
        }
        out.push(TaggedStageLine::plain(Line::default()));
    } else if is_running && !has_text_anywhere {
        // Sleek rounded pre-tool thinking card that morphs seamlessly in-place into the live tool card
        let inner_w = width.saturating_sub(4).max(24);
        let max_content_w = inner_w.saturating_sub(3);
        let activity = if show_work {
            turn.active_activity_label()
        } else {
            "Thinking".to_string()
        };
        let elapsed = format_duration_ms(turn.started_at.elapsed().as_millis() as u64);
        let retry_badge = turn
            .latest_retry()
            .map(|(attempt, max, _)| format!(" · retry {attempt}/{max}"))
            .unwrap_or_default();

        let mut hdr_spans = vec![Span::styled(
            format!("{orb}  "),
            Style::default()
                .fg(TIDE_CYAN)
                .bg(ROLLUP_BG)
                .add_modifier(Modifier::BOLD),
        )];
        hdr_spans.extend(build_shimmer_spans(
            &truncate_one_line(&activity, max_content_w.saturating_sub(18)),
            shimmer_tick,
            ROLLUP_BG,
        ));
        hdr_spans.push(Span::styled(
            format!("  ·  {elapsed}"),
            Style::default().fg(TIDE_MUTED).bg(ROLLUP_BG),
        ));
        if !retry_badge.is_empty() {
            hdr_spans.push(Span::styled(
                retry_badge,
                Style::default().fg(TIDE_AMBER).bg(ROLLUP_BG),
            ));
        }

        let click_opt = turn
            .has_any_trace_steps()
            .then_some(ClickAction::ToggleTurnRollup(turn_idx));
        out.push(TaggedStageLine::row(
            Line::from(vec![
                Span::raw("  "),
                Span::styled(
                    format!("╭{}╮", "─".repeat(inner_w)),
                    Style::default().fg(LIVE_CARD_BORDER),
                ),
            ]),
            click_opt.clone(),
        ));
        out.push(TaggedStageLine::row(
            frame_card_row(hdr_spans, inner_w, LIVE_CARD_BORDER, ROLLUP_BG),
            click_opt.clone(),
        ));
        if show_work && has_thinking_feature {
            if let Some(thought_line) = turn.latest_reasoning_preview() {
                let thought_spans = vec![
                    Span::styled("   ▍ ", Style::default().fg(LIVE_CARD_BORDER).bg(ROLLUP_BG)),
                    Span::styled(
                        truncate_one_line(thought_line, max_content_w.saturating_sub(6)),
                        Style::default()
                            .fg(TIDE_MUTED)
                            .bg(ROLLUP_BG)
                            .add_modifier(Modifier::ITALIC),
                    ),
                ];
                out.push(TaggedStageLine::row(
                    frame_card_row(thought_spans, inner_w, LIVE_CARD_BORDER, ROLLUP_BG),
                    click_opt.clone(),
                ));
            }
        }
        out.push(TaggedStageLine::row(
            Line::from(vec![
                Span::raw("  "),
                Span::styled(
                    format!("╰{}╯", "─".repeat(inner_w)),
                    Style::default().fg(LIVE_CARD_BORDER),
                ),
            ]),
            click_opt,
        ));
        out.push(TaggedStageLine::plain(Line::default()));
    }

    if !turn.trailing_text.trim().is_empty() && !(show_rollup && is_running) {
        let md = render_markdown_lines_tagged(&turn.trailing_text, width);
        for item in md {
            let act = item
                .copy_code
                .map(|(lang, code)| ClickAction::CopyCodeSnippet { lang, code });
            out.push(TaggedStageLine::row(item.line, act));
        }
        out.push(TaggedStageLine::plain(Line::default()));
    }

    if !turn.delivered_files.is_empty() {
        let names = turn
            .delivered_files
            .iter()
            .map(|f| format!(" {} ", f.name))
            .collect::<Vec<_>>()
            .join(" ");
        out.push(TaggedStageLine::plain(Line::from(vec![
            Span::styled(
                "  + Delivered  ",
                Style::default().fg(TIDE_GREEN).add_modifier(Modifier::BOLD),
            ),
            Span::styled(
                names,
                Style::default()
                    .fg(Color::Rgb(241, 245, 249))
                    .bg(PILL_INACTIVE_BG)
                    .add_modifier(Modifier::BOLD),
            ),
        ])));
        out.push(TaggedStageLine::plain(Line::default()));
    }

    if let Some(ref err) = turn.error_message {
        let title = turn.error_title.as_deref().unwrap_or("Run error");
        let card_lines = render_error_card(title, err, &turn.error_candidates, width);
        let first_cand = turn.error_candidates.first().cloned();
        for cl in card_lines {
            let txt = cl
                .spans
                .iter()
                .map(|s| s.content.as_ref())
                .collect::<String>();
            if txt.contains(" Retry ") && txt.contains(" Change model (/model) ") {
                out.push(TaggedStageLine {
                    line: cl,
                    row_action: Some(ClickAction::OpenModelsDrawer),
                    span_actions: vec![(5, 11, ClickAction::RetryLastTurn)],
                });
            } else {
                let row_click = if txt.contains("Suggested models") {
                    first_cand
                        .clone()
                        .map(ClickAction::SelectModel)
                        .or(Some(ClickAction::OpenModelsDrawer))
                } else if txt.contains("/model") {
                    Some(ClickAction::OpenModelsDrawer)
                } else {
                    None
                };
                out.push(TaggedStageLine::row(cl, row_click));
            }
        }
        out.push(TaggedStageLine::plain(Line::default()));
    } else if turn.status == TurnLifecycle::Interrupted {
        out.push(TaggedStageLine::row(
            render_interrupted_pill(width),
            Some(ClickAction::RetryLastTurn),
        ));
        out.push(TaggedStageLine::plain(Line::default()));
    }

    out
}

/// Renders the desktop client's `<AgentTurnRollup />` with 3 fluid states:
/// 1. `LiveWorking`: auto-open real-time card with shimmering active tool headline, 5-step sliding feed,
///    live stopwatch, and live streaming `tool.progress` terminal sub-well.
/// 2. `Folded`: auto-folded 3-line rounded Desktop card (`steps · summary · duration` + right `[files modified +add -del]` pill)
///    the moment tools complete and the assistant's final response streams.
/// 3. `FullExpanded`: full vertical timeline tree + click-to-unfold IDE wells (line-numbered Diff, Terminal, Code, Search, MCP JSON)
///    + consolidated `<AgentDiffGroup />` changed-files summary footer.
fn render_turn_rollup_lines(
    turn: &TurnRecord,
    turn_idx: usize,
    width: usize,
    mode: RollupDisplayMode,
    running_orb: Option<&str>,
    shimmer_tick: usize,
) -> Vec<(Line<'static>, Option<ClickAction>)> {
    let inner_w = width.saturating_sub(4).max(24);
    let max_content_w = inner_w.saturating_sub(3);
    let step_count = turn.action_step_count();
    let dur = format_duration_ms(turn.effective_duration_ms());
    let has_err = turn.has_tool_error();
    let file_badge = turn.summarize_file_changes_badge();

    let border_col = if running_orb.is_some() {
        LIVE_CARD_BORDER
    } else if has_err {
        ERR_CARD_BORDER
    } else {
        CARD_BORDER
    };

    let count_lbl = if step_count > 0 {
        format!(
            "{step_count} {}",
            if step_count == 1 { "step" } else { "steps" }
        )
    } else {
        "execution".to_string()
    };

    // Build right-side spans first (`[ 2 files modified +38 -12 ]  Click / Ctrl+O`) so left headline clips cleanly
    let mut right_spans: Vec<Span<'static>> = Vec::new();
    if let Some((ref f_lbl, add, del)) = file_badge {
        if max_content_w >= 56 {
            right_spans.push(Span::styled(
                format!(" {f_lbl}"),
                Style::default()
                    .fg(Color::Rgb(226, 232, 240))
                    .bg(PILL_INACTIVE_BG)
                    .add_modifier(Modifier::BOLD),
            ));
            if add > 0 || del > 0 {
                right_spans.push(Span::styled(
                    format!(" +{add}"),
                    Style::default()
                        .fg(TIDE_GREEN)
                        .bg(PILL_INACTIVE_BG)
                        .add_modifier(Modifier::BOLD),
                ));
                right_spans.push(Span::styled(
                    format!(" -{del}"),
                    Style::default()
                        .fg(ERR_TITLE_FG)
                        .bg(PILL_INACTIVE_BG)
                        .add_modifier(Modifier::BOLD),
                ));
            }
            right_spans.push(Span::styled(" ", Style::default().bg(PILL_INACTIVE_BG)));
        }
    }
    let hint_txt = match mode {
        RollupDisplayMode::Folded => "  Click / Ctrl+O",
        RollupDisplayMode::LiveWorking => "  Click fold",
        RollupDisplayMode::FullExpanded => "  Click / Ctrl+O",
    };
    if max_content_w >= 42 {
        right_spans.push(Span::styled(
            hint_txt,
            Style::default().fg(TIDE_MUTED).bg(ROLLUP_BG),
        ));
    }
    let right_w = spans_visual_width(&right_spans);

    // Build left-side spans (`>  +  4 steps · Read Cargo.toml · 3.4s` or `v  ◐  Running $ cargo test · 3 steps · 1.8s`)
    let chevron = match mode {
        RollupDisplayMode::Folded => "> ",
        RollupDisplayMode::LiveWorking | RollupDisplayMode::FullExpanded => "v ",
    };
    let mut left_spans: Vec<Span<'static>> = vec![Span::styled(
        chevron,
        Style::default()
            .fg(TIDE_CYAN)
            .bg(ROLLUP_BG)
            .add_modifier(Modifier::BOLD),
    )];

    let meta_tail =
        if let Some((attempt, max, _)) = turn.latest_retry().filter(|_| running_orb.is_some()) {
            format!(" · {count_lbl} · {dur} · retry {attempt}/{max}")
        } else if step_count > 0 {
            format!(" · {count_lbl} · {dur}")
        } else {
            format!(" · {dur}")
        };
    let headline_budget = max_content_w
        .saturating_sub(right_w + UnicodeWidthStr::width(meta_tail.as_str()) + 7)
        .max(12);

    if let Some(orb) = running_orb {
        left_spans.push(Span::styled(
            format!("{orb} "),
            Style::default()
                .fg(TIDE_CYAN)
                .bg(ROLLUP_BG)
                .add_modifier(Modifier::BOLD),
        ));
        let active_txt = truncate_one_line(&turn.active_activity_label(), headline_budget);
        left_spans.extend(build_shimmer_spans(&active_txt, shimmer_tick, ROLLUP_BG));
        left_spans.push(Span::styled(
            meta_tail,
            Style::default().fg(TIDE_MUTED).bg(ROLLUP_BG),
        ));
    } else {
        let (status_glyph, status_col) = if has_err {
            ("! ", ERR_TITLE_FG)
        } else {
            ("+ ", TIDE_GREEN)
        };
        left_spans.push(Span::styled(
            status_glyph,
            Style::default()
                .fg(status_col)
                .bg(ROLLUP_BG)
                .add_modifier(Modifier::BOLD),
        ));
        let raw_summary = turn.activity_summary();
        let settled_txt = if raw_summary.is_empty() {
            count_lbl.clone()
        } else {
            raw_summary
        };
        let clipped_summary = truncate_one_line(&settled_txt, headline_budget);
        left_spans.push(Span::styled(
            clipped_summary,
            Style::default()
                .fg(Color::Rgb(241, 245, 249))
                .bg(ROLLUP_BG)
                .add_modifier(Modifier::BOLD),
        ));
        if settled_txt != count_lbl {
            left_spans.push(Span::styled(
                format!(" · {count_lbl}"),
                Style::default().fg(Color::Rgb(148, 163, 184)).bg(ROLLUP_BG),
            ));
        }
        left_spans.push(Span::styled(
            format!(" · {dur}"),
            Style::default().fg(TIDE_MUTED).bg(ROLLUP_BG),
        ));
    }

    let left_w = spans_visual_width(&left_spans);
    let mut header_row = left_spans;
    if left_w + right_w + 2 <= max_content_w {
        let gap = max_content_w - (left_w + right_w);
        header_row.push(Span::styled(
            " ".repeat(gap),
            Style::default().bg(ROLLUP_BG),
        ));
        header_row.extend(right_spans);
    }

    let toggle_click = Some(ClickAction::ToggleTurnRollup(turn_idx));
    let mut out = vec![
        (
            Line::from(vec![
                Span::raw("  "),
                Span::styled(
                    format!("╭{}╮", "─".repeat(inner_w)),
                    Style::default().fg(border_col),
                ),
            ]),
            toggle_click.clone(),
        ),
        (
            frame_card_row(header_row, inner_w, border_col, ROLLUP_BG),
            toggle_click.clone(),
        ),
    ];

    if mode != RollupDisplayMode::Folded {
        out.push((
            Line::from(vec![
                Span::raw("  "),
                Span::styled(
                    format!("├{}┤", "─".repeat(inner_w)),
                    Style::default().fg(border_col),
                ),
            ]),
            toggle_click.clone(),
        ));

        let live_only = mode == RollupDisplayMode::LiveWorking;
        let live_trailing_note = (live_only && !turn.trailing_text.trim().is_empty())
            .then_some(turn.trailing_text.as_str());
        for (row_spans, row_click) in build_step_content_rows_tagged(
            &turn.steps,
            Some(turn_idx),
            max_content_w,
            ROLLUP_BG,
            running_orb,
            live_only,
            live_trailing_note,
        ) {
            out.push((
                frame_card_row(row_spans, inner_w, border_col, ROLLUP_BG),
                row_click,
            ));
        }

        // Consolidated `<AgentDiffGroup />` changed-files summary section inside FullExpanded card
        if mode == RollupDisplayMode::FullExpanded {
            let changed = turn.consolidated_file_changes();
            if !changed.is_empty() {
                let (summary_lbl, tot_add, tot_del) = turn
                    .summarize_file_changes_badge()
                    .unwrap_or_else(|| ("Files changed".to_string(), 0, 0));
                let sec_title = format!("─ Files · {summary_lbl} (+{tot_add} -{tot_del}) ");
                let sec_w = UnicodeWidthStr::width(sec_title.as_str());
                let rem_dashes = inner_w.saturating_sub(sec_w);
                out.push((
                    Line::from(vec![
                        Span::raw("  "),
                        Span::styled("├", Style::default().fg(border_col)),
                        Span::styled(
                            sec_title,
                            Style::default().fg(TIDE_MUTED).add_modifier(Modifier::BOLD),
                        ),
                        Span::styled(
                            format!("{}┤", "─".repeat(rem_dashes)),
                            Style::default().fg(border_col),
                        ),
                    ]),
                    Some(ClickAction::OpenDiffDrawer),
                ));

                for (path, kind, f_add, f_del) in changed {
                    let (k_badge, k_col) = match kind {
                        FileChangeKind::Created => ("A", TIDE_GREEN),
                        FileChangeKind::Deleted => ("D", ERR_TITLE_FG),
                        FileChangeKind::Modified => ("M", TIDE_AMBER),
                    };
                    let right_stat = format!(" +{f_add} -{f_del}  [/diff]");
                    let path_budget = max_content_w.saturating_sub(right_stat.len() + 8).max(12);
                    let path_clip = truncate_one_line(&path, path_budget);
                    let (dir, base) = split_dir_and_base(&path_clip);
                    let mut f_spans = vec![
                        Span::styled(" ", Style::default().bg(ROLLUP_BG)),
                        Span::styled(
                            format!("[{k_badge}] "),
                            Style::default()
                                .fg(k_col)
                                .bg(ROLLUP_BG)
                                .add_modifier(Modifier::BOLD),
                        ),
                    ];
                    if !dir.is_empty() {
                        f_spans.push(Span::styled(
                            dir,
                            Style::default().fg(TIDE_MUTED).bg(ROLLUP_BG),
                        ));
                    }
                    f_spans.push(Span::styled(
                        base,
                        Style::default()
                            .fg(Color::Rgb(241, 245, 249))
                            .bg(ROLLUP_BG)
                            .add_modifier(Modifier::BOLD),
                    ));
                    let used = spans_visual_width(&f_spans);
                    let right_len = right_stat.len();
                    if used + right_len <= max_content_w {
                        f_spans.push(Span::styled(
                            " ".repeat(max_content_w - used - right_len),
                            Style::default().bg(ROLLUP_BG),
                        ));
                        f_spans.push(Span::styled(
                            format!(" +{f_add}"),
                            Style::default().fg(TIDE_GREEN).bg(ROLLUP_BG),
                        ));
                        f_spans.push(Span::styled(
                            format!(" -{f_del}"),
                            Style::default().fg(ERR_TITLE_FG).bg(ROLLUP_BG),
                        ));
                        f_spans.push(Span::styled(
                            "  [/diff]",
                            Style::default().fg(TIDE_CYAN).bg(ROLLUP_BG),
                        ));
                    }
                    out.push((
                        frame_card_row(f_spans, inner_w, border_col, ROLLUP_BG),
                        Some(ClickAction::OpenDiffDrawer),
                    ));
                }
            }
        }
    }

    out.push((
        Line::from(vec![
            Span::raw("  "),
            Span::styled(
                format!("╰{}╯", "─".repeat(inner_w)),
                Style::default().fg(border_col),
            ),
        ]),
        toggle_click,
    ));
    out
}

pub(crate) fn render_expanded_step_lines(
    steps: &[AgentStepItem],
    width: usize,
) -> Vec<Line<'static>> {
    let content_w = width.saturating_sub(6).max(20);
    build_step_content_rows_tagged(steps, None, content_w, TIDE_SURFACE, None, false, None)
        .into_iter()
        .map(|(mut spans, _)| {
            let mut row = vec![Span::raw("  ")];
            row.append(&mut spans);
            Line::from(row)
        })
        .collect()
}

fn frame_nested_inspector_well(
    tree_prefix: &str,
    title: &str,
    right_meta: &str,
    body_rows: Vec<Vec<Span<'static>>>,
    avail_w: usize,
    outer_bg: Color,
    border_col: Color,
    click: Option<ClickAction>,
) -> Vec<(Vec<Span<'static>>, Option<ClickAction>)> {
    let prefix_w = UnicodeWidthStr::width(tree_prefix);
    let well_inner_w = avail_w.saturating_sub(prefix_w + 2).max(16);
    let meta_str = if right_meta.is_empty() {
        String::new()
    } else {
        format!(" {right_meta} ")
    };
    let meta_w = UnicodeWidthStr::width(meta_str.as_str());
    let title_budget = well_inner_w.saturating_sub(meta_w + 5).max(8);
    let title_clip = truncate_one_line(title, title_budget);
    let title_w = UnicodeWidthStr::width(title_clip.as_str());
    let dashes = "─".repeat(well_inner_w.saturating_sub(title_w + meta_w + 3));

    let mut out = Vec::with_capacity(body_rows.len() + 2);
    let mut top = vec![
        Span::styled(
            tree_prefix.to_string(),
            Style::default().fg(CARD_BORDER).bg(outer_bg),
        ),
        Span::styled("╭─ ", Style::default().fg(border_col).bg(outer_bg)),
        Span::styled(
            title_clip,
            Style::default()
                .fg(Color::Rgb(186, 230, 253))
                .bg(outer_bg)
                .add_modifier(Modifier::BOLD),
        ),
        Span::styled(
            format!(" {dashes}"),
            Style::default().fg(border_col).bg(outer_bg),
        ),
    ];
    if !meta_str.is_empty() {
        top.push(Span::styled(
            meta_str,
            Style::default().fg(TIDE_MUTED).bg(outer_bg),
        ));
    }
    top.push(Span::styled(
        "╮",
        Style::default().fg(border_col).bg(outer_bg),
    ));
    out.push((top, click.clone()));

    for body in body_rows {
        let mut row = vec![
            Span::styled(
                tree_prefix.to_string(),
                Style::default().fg(CARD_BORDER).bg(outer_bg),
            ),
            Span::styled("│", Style::default().fg(border_col).bg(outer_bg)),
        ];
        let mut used = 0usize;
        for sp in body {
            let sw = UnicodeWidthStr::width(sp.content.as_ref());
            if used + sw <= well_inner_w {
                row.push(sp);
                used += sw;
            } else {
                let rem = well_inner_w.saturating_sub(used);
                if rem > 1 {
                    let t = truncate_one_line(sp.content.as_ref(), rem);
                    let tw = UnicodeWidthStr::width(t.as_str());
                    row.push(Span::styled(t, sp.style));
                    used += tw;
                }
                break;
            }
        }
        if used < well_inner_w {
            row.push(Span::styled(
                " ".repeat(well_inner_w - used),
                Style::default().bg(CONSOLE_WELL_BG),
            ));
        }
        row.push(Span::styled(
            "│",
            Style::default().fg(border_col).bg(outer_bg),
        ));
        out.push((row, click.clone()));
    }

    out.push((
        vec![
            Span::styled(
                tree_prefix.to_string(),
                Style::default().fg(CARD_BORDER).bg(outer_bg),
            ),
            Span::styled(
                format!("╰{}╯", "─".repeat(well_inner_w)),
                Style::default().fg(border_col).bg(outer_bg),
            ),
        ],
        click,
    ));
    out
}

fn parse_start_line_from_scope(scope: Option<&str>) -> usize {
    let Some(s) = scope else { return 1 };
    let Some(rest) = s.strip_prefix('L') else {
        return 1;
    };
    let digits: String = rest.chars().take_while(char::is_ascii_digit).collect();
    digits.parse::<usize>().ok().filter(|n| *n > 0).unwrap_or(1)
}

fn build_step_content_rows_tagged(
    steps: &[AgentStepItem],
    turn_idx: Option<usize>,
    avail_w: usize,
    bg: Color,
    running_orb: Option<&str>,
    live_window_only: bool,
    live_trailing_note: Option<&str>,
) -> Vec<(Vec<Span<'static>>, Option<ClickAction>)> {
    let has_live_note = live_trailing_note.is_some_and(|s| !s.trim().is_empty());
    let visible_indices: Vec<usize> = steps
        .iter()
        .enumerate()
        .filter_map(|(i, s)| match s {
            AgentStepItem::Retry { .. } => None,
            AgentStepItem::IntermediateNote(n) if n.trim().is_empty() => None,
            // In compact live-streaming mode, skip settled pure-thought rows unless currently streaming
            AgentStepItem::Reasoning(r) if live_window_only && !r.streaming => None,
            _ => Some(i),
        })
        .collect();

    let mut rows: Vec<(Vec<Span<'static>>, Option<ClickAction>)> = Vec::new();
    let max_live_steps = 5usize;
    let slice_start = if live_window_only && visible_indices.len() > max_live_steps {
        let skipped = visible_indices.len() - max_live_steps;
        rows.push((
            vec![
                Span::styled(" ⋮  ", Style::default().fg(CARD_BORDER).bg(bg)),
                Span::styled(
                    format!("+{skipped} earlier steps completed (click header to view all)"),
                    Style::default().fg(TIDE_MUTED).bg(bg),
                ),
            ],
            turn_idx.map(ClickAction::ToggleTurnRollup),
        ));
        skipped
    } else {
        0
    };

    let shown = &visible_indices[slice_start..];
    for (pos, &step_idx) in shown.iter().enumerate() {
        let is_last = pos + 1 == shown.len() && !has_live_note;
        let branch = if is_last { "╰─ " } else { "├─ " };
        let tree_cont = if is_last { "    " } else { "│   " };
        let step = &steps[step_idx];

        match step {
            AgentStepItem::Reasoning(r) => {
                let dur = if r.streaming {
                    format_duration_ms(r.started_at.elapsed().as_millis() as u64)
                } else {
                    r.duration_ms
                        .map(format_duration_ms)
                        .unwrap_or_else(|| "0.1s".to_string())
                };
                let label = if r.streaming {
                    format!("Thinking... ({dur})")
                } else {
                    format!("Thought for {dur}")
                };
                rows.push((
                    vec![
                        Span::styled(branch, Style::default().fg(CARD_BORDER).bg(bg)),
                        Span::styled("* ", Style::default().fg(TIDE_PURPLE).bg(bg)),
                        Span::styled(
                            label,
                            Style::default()
                                .fg(Color::Rgb(165, 180, 202))
                                .bg(bg)
                                .add_modifier(Modifier::ITALIC),
                        ),
                    ],
                    None,
                ));
                let preview_limit = if live_window_only { 2 } else { 4 };
                let non_empty: Vec<&str> = r
                    .text
                    .lines()
                    .map(str::trim)
                    .filter(|l| !l.is_empty())
                    .collect();
                let start_l = non_empty.len().saturating_sub(preview_limit);
                for line in &non_empty[start_l..] {
                    rows.push((
                        vec![
                            Span::styled(tree_cont, Style::default().fg(CARD_BORDER).bg(bg)),
                            Span::styled("▍ ", Style::default().fg(CARD_BORDER).bg(bg)),
                            Span::styled(
                                truncate_one_line(line, avail_w.saturating_sub(8)),
                                Style::default()
                                    .fg(TIDE_MUTED)
                                    .bg(bg)
                                    .add_modifier(Modifier::ITALIC),
                            ),
                        ],
                        None,
                    ));
                }
            }

            AgentStepItem::Tool(t) => {
                let desc = describe_tool_step(t);
                let is_step_running = t.status == StepStatus::Running;
                let (icon, icon_col) = match t.status {
                    StepStatus::Completed => ("+", TIDE_GREEN),
                    StepStatus::Errored => ("x", ERR_TITLE_FG),
                    StepStatus::Cancelled => ("o", TIDE_AMBER),
                    StepStatus::Running => (running_orb.unwrap_or("*"), TIDE_CYAN),
                };
                let has_expandable_payload = t.error.is_some()
                    || t.diff.as_ref().is_some_and(|d| !d.trim().is_empty())
                    || t.output_preview
                        .as_ref()
                        .is_some_and(|o| !o.trim().is_empty())
                    || t.args_preview
                        .as_ref()
                        .is_some_and(|a| !a.trim().is_empty())
                    || !t.progress_lines.is_empty();
                let caret = if has_expandable_payload {
                    if t.expanded {
                        "v "
                    } else {
                        "> "
                    }
                } else {
                    "  "
                };
                let step_click = turn_idx.map(|ti| ClickAction::ToggleToolStepDetail {
                    turn_idx: ti,
                    step_idx,
                });

                let (badge_fg, badge_bg) = tool_badge_palette(desc.category, desc.badge);
                let active_verb = if is_step_running {
                    &desc.running_verb
                } else {
                    &desc.verb
                };

                let mut spans = vec![
                    Span::styled(branch, Style::default().fg(CARD_BORDER).bg(bg)),
                    Span::styled(caret, Style::default().fg(TIDE_CYAN).bg(bg)),
                    Span::styled(
                        format!("{icon} "),
                        Style::default()
                            .fg(icon_col)
                            .bg(bg)
                            .add_modifier(Modifier::BOLD),
                    ),
                    Span::styled(
                        format!(" {} ", desc.badge),
                        Style::default()
                            .fg(badge_fg)
                            .bg(badge_bg)
                            .add_modifier(Modifier::BOLD),
                    ),
                    Span::styled(" ", Style::default().bg(bg)),
                ];

                // For external MCP tools (`Linear · Create issue`), `active_verb` carries the full title when target is empty
                if desc.target.is_empty() {
                    spans.push(Span::styled(
                        active_verb.clone(),
                        Style::default()
                            .fg(Color::Rgb(241, 245, 249))
                            .bg(bg)
                            .add_modifier(Modifier::BOLD),
                    ));
                } else {
                    spans.push(Span::styled(
                        format!("{:<8} ", active_verb),
                        Style::default().fg(Color::Rgb(165, 180, 202)).bg(bg),
                    ));
                }

                let dur_str = format!(" {}", format_duration_ms(t.live_elapsed_ms()));
                let diff_stat_w = if t.additions > 0 || t.deletions > 0 {
                    format!(" +{} -{} [M]", t.additions, t.deletions).len()
                } else {
                    0
                };
                let meta_w = desc.meta_detail.as_ref().map(|m| m.len() + 3).unwrap_or(0);
                let prefix_used = spans_visual_width(&spans);
                let subj_budget = avail_w
                    .saturating_sub(prefix_used + dur_str.len() + diff_stat_w + meta_w + 10)
                    .max(12);

                if !desc.target.is_empty() {
                    if desc.is_file_path {
                        let subj_trunc = truncate_one_line(&desc.target, subj_budget);
                        let (dir, base) = split_dir_and_base(&subj_trunc);
                        if !dir.is_empty() {
                            spans.push(Span::styled(dir, Style::default().fg(TIDE_MUTED).bg(bg)));
                        }
                        spans.push(Span::styled(
                            base,
                            Style::default()
                                .fg(Color::Rgb(241, 245, 249))
                                .bg(bg)
                                .add_modifier(Modifier::BOLD),
                        ));
                    } else if matches!(desc.category, ToolActionCategory::Command) {
                        spans.push(Span::styled(
                            truncate_one_line(&desc.target, subj_budget),
                            Style::default()
                                .fg(Color::Rgb(226, 232, 240))
                                .bg(CONSOLE_WELL_BG)
                                .add_modifier(Modifier::BOLD),
                        ));
                    } else {
                        spans.push(Span::styled(
                            truncate_one_line(&desc.target, subj_budget),
                            Style::default().fg(Color::Rgb(226, 232, 240)).bg(bg),
                        ));
                    }
                }

                if let Some(ref meta) = desc.meta_detail.as_deref().filter(|s| !s.is_empty()) {
                    spans.push(Span::styled(
                        format!("  {meta}"),
                        Style::default().fg(TIDE_CYAN).bg(bg),
                    ));
                }

                if t.additions > 0 || t.deletions > 0 {
                    spans.push(Span::styled("  ", Style::default().bg(bg)));
                    spans.push(Span::styled(
                        format!("+{}", t.additions),
                        Style::default()
                            .fg(TIDE_GREEN)
                            .bg(bg)
                            .add_modifier(Modifier::BOLD),
                    ));
                    spans.push(Span::styled(" ", Style::default().bg(bg)));
                    spans.push(Span::styled(
                        format!("-{}", t.deletions),
                        Style::default()
                            .fg(ERR_TITLE_FG)
                            .bg(bg)
                            .add_modifier(Modifier::BOLD),
                    ));
                }
                if let Some(ck) = t.change_kind {
                    let ck_col = match ck {
                        FileChangeKind::Created => TIDE_GREEN,
                        FileChangeKind::Deleted => ERR_TITLE_FG,
                        FileChangeKind::Modified => TIDE_AMBER,
                    };
                    spans.push(Span::styled(
                        format!(" [{}]", ck.short_badge()),
                        Style::default()
                            .fg(ck_col)
                            .bg(bg)
                            .add_modifier(Modifier::BOLD),
                    ));
                }
                if t.screen_uri.is_some() {
                    spans.push(Span::styled(
                        " [screen]",
                        Style::default().fg(TIDE_CYAN).bg(bg),
                    ));
                }

                if !t.expanded && !is_step_running {
                    if let Some(ref preview) = t.output_preview {
                        if desc.meta_detail.is_none()
                            || !matches!(desc.category, ToolActionCategory::Search)
                        {
                            let line_cnt = preview.lines().filter(|l| !l.trim().is_empty()).count();
                            if line_cnt > 0 {
                                spans.push(Span::styled(
                                    format!(
                                        " [{} {}]",
                                        line_cnt,
                                        if line_cnt == 1 { "line" } else { "lines" }
                                    ),
                                    Style::default().fg(TIDE_MUTED).bg(bg),
                                ));
                            }
                        }
                    }
                }

                let used = spans_visual_width(&spans);
                let gap = avail_w.saturating_sub(used + dur_str.len());
                if gap > 0 {
                    spans.push(Span::styled(" ".repeat(gap), Style::default().bg(bg)));
                }
                spans.push(Span::styled(
                    dur_str,
                    Style::default()
                        .fg(if is_step_running {
                            TIDE_CYAN
                        } else {
                            TIDE_MUTED
                        })
                        .bg(bg),
                ));
                rows.push((spans, step_click.clone()));

                // 1. Live streaming `tool.progress` mini-console well while the tool is actively running!
                if is_step_running && !t.progress_lines.is_empty() && !t.expanded {
                    let live_slice_start = t.progress_lines.len().saturating_sub(4);
                    let live_joined = t.progress_lines[live_slice_start..].join("\n");
                    let well_w = avail_w
                        .saturating_sub(UnicodeWidthStr::width(tree_cont) + 2)
                        .max(16);
                    let body = render_ide_terminal_rows(&live_joined, well_w, CONSOLE_WELL_BG);
                    let tok_meta = t
                        .live_tokens
                        .filter(|n| *n > 0)
                        .map(|n| format!("{} tok", format_tokens(n)))
                        .unwrap_or_else(|| "streaming".to_string());
                    rows.extend(frame_nested_inspector_well(
                        tree_cont,
                        "live output",
                        &tok_meta,
                        body,
                        avail_w,
                        bg,
                        LIVE_CARD_BORDER,
                        step_click.clone(),
                    ));
                } else if let Some(ref err) = t.error {
                    // 2. Always surface errors immediately (2 lines collapsed, full 28 lines expanded)
                    if t.expanded {
                        let well_w = avail_w
                            .saturating_sub(UnicodeWidthStr::width(tree_cont) + 2)
                            .max(16);
                        let body: Vec<Vec<Span<'static>>> =
                            render_ide_terminal_rows(err, well_w, ERR_BG)
                                .into_iter()
                                .take(28)
                                .collect();
                        rows.extend(frame_nested_inspector_well(
                            tree_cont,
                            "error diagnostic",
                            "failed",
                            body,
                            avail_w,
                            bg,
                            ERR_CARD_BORDER,
                            step_click.clone(),
                        ));
                    } else {
                        for el in err.lines().filter(|l| !l.trim().is_empty()).take(2) {
                            rows.push((
                                vec![
                                    Span::styled(
                                        tree_cont,
                                        Style::default().fg(CARD_BORDER).bg(bg),
                                    ),
                                    Span::styled("! ", Style::default().fg(ERR_TITLE_FG).bg(bg)),
                                    Span::styled(
                                        truncate_one_line(el.trim(), avail_w.saturating_sub(8)),
                                        Style::default().fg(ERR_FG).bg(bg),
                                    ),
                                ],
                                step_click.clone(),
                            ));
                        }
                    }
                } else if t.expanded {
                    // 3. Purpose-built IDE Inspector Wells when clicked open (`t.expanded == true`)
                    let well_w = avail_w
                        .saturating_sub(UnicodeWidthStr::width(tree_cont) + 2)
                        .max(16);
                    if let Some(ref diff) = t.diff.as_deref().filter(|d| !d.trim().is_empty()) {
                        let body: Vec<Vec<Span<'static>>> = render_ide_diff_rows(diff, well_w)
                            .into_iter()
                            .take(120)
                            .collect();
                        let fname = if desc.target.is_empty() {
                            "patch"
                        } else {
                            desc.target.as_str()
                        };
                        let meta = format!("+{} -{}", t.additions, t.deletions);
                        rows.extend(frame_nested_inspector_well(
                            tree_cont,
                            &format!("diff · {fname}"),
                            &meta,
                            body,
                            avail_w,
                            bg,
                            WELL_BORDER,
                            step_click.clone(),
                        ));
                    } else if let Some(ref preview) =
                        t.output_preview.as_deref().filter(|o| !o.trim().is_empty())
                    {
                        let line_cnt = preview.lines().filter(|l| !l.trim().is_empty()).count();
                        match desc.category {
                            ToolActionCategory::Read => {
                                let start_ln =
                                    parse_start_line_from_scope(t.scope_detail.as_deref());
                                let body: Vec<Vec<Span<'static>>> =
                                    render_ide_code_rows(preview, start_ln, well_w)
                                        .into_iter()
                                        .take(80)
                                        .collect();
                                let meta = t
                                    .scope_detail
                                    .clone()
                                    .unwrap_or_else(|| format!("{line_cnt} lines"));
                                rows.extend(frame_nested_inspector_well(
                                    tree_cont,
                                    &desc.target,
                                    &meta,
                                    body,
                                    avail_w,
                                    bg,
                                    WELL_BORDER,
                                    step_click.clone(),
                                ));
                            }
                            ToolActionCategory::Search => {
                                let body: Vec<Vec<Span<'static>>> =
                                    render_ide_search_rows(preview, well_w, CONSOLE_WELL_BG)
                                        .into_iter()
                                        .take(60)
                                        .collect();
                                rows.extend(frame_nested_inspector_well(
                                    tree_cont,
                                    &format!("matches · {}", desc.target),
                                    &format!("{line_cnt} hits"),
                                    body,
                                    avail_w,
                                    bg,
                                    WELL_BORDER,
                                    step_click.clone(),
                                ));
                            }
                            ToolActionCategory::Command | ToolActionCategory::Vcs => {
                                let body: Vec<Vec<Span<'static>>> =
                                    render_ide_terminal_rows(preview, well_w, CONSOLE_WELL_BG)
                                        .into_iter()
                                        .take(64)
                                        .collect();
                                rows.extend(frame_nested_inspector_well(
                                    tree_cont,
                                    &desc.target,
                                    &format!("{line_cnt} lines"),
                                    body,
                                    avail_w,
                                    bg,
                                    WELL_BORDER,
                                    step_click.clone(),
                                ));
                            }
                            _ => {
                                let mut combined = String::new();
                                if let Some(ref args_j) = t.args_preview {
                                    combined.push_str("// Input\n");
                                    combined.push_str(args_j);
                                    combined.push_str("\n\n// Output\n");
                                }
                                combined.push_str(preview);
                                let body: Vec<Vec<Span<'static>>> =
                                    render_ide_code_rows(&combined, 1, well_w)
                                        .into_iter()
                                        .take(64)
                                        .collect();
                                rows.extend(frame_nested_inspector_well(
                                    tree_cont,
                                    &desc.verb,
                                    "payload",
                                    body,
                                    avail_w,
                                    bg,
                                    WELL_BORDER,
                                    step_click.clone(),
                                ));
                            }
                        }
                    } else if let Some(ref args_j) =
                        t.args_preview.as_deref().filter(|a| !a.trim().is_empty())
                    {
                        let body: Vec<Vec<Span<'static>>> = render_ide_code_rows(args_j, 1, well_w)
                            .into_iter()
                            .take(36)
                            .collect();
                        rows.extend(frame_nested_inspector_well(
                            tree_cont,
                            &format!("input · {}", desc.verb),
                            "json",
                            body,
                            avail_w,
                            bg,
                            WELL_BORDER,
                            step_click.clone(),
                        ));
                    } else if !t.progress_lines.is_empty() {
                        let body = render_ide_terminal_rows(
                            &t.progress_lines.join("\n"),
                            well_w,
                            CONSOLE_WELL_BG,
                        );
                        rows.extend(frame_nested_inspector_well(
                            tree_cont,
                            "live output",
                            "streaming",
                            body,
                            avail_w,
                            bg,
                            LIVE_CARD_BORDER,
                            step_click.clone(),
                        ));
                    }
                }
            }

            AgentStepItem::Subagent(sub) => {
                let is_sub_running = matches!(sub.status.as_str(), "running" | "queued");
                let icon = if is_sub_running {
                    running_orb.unwrap_or("*")
                } else if sub.status == "failed" {
                    "x"
                } else {
                    "+"
                };
                let icon_col = if is_sub_running {
                    TIDE_CYAN
                } else if sub.status == "failed" {
                    ERR_TITLE_FG
                } else {
                    TIDE_GREEN
                };
                let live_tool = sub
                    .current_tool
                    .as_deref()
                    .map(|ct| format!(" · {ct}"))
                    .unwrap_or_default();
                let bg_tag = if sub.child_conversation.is_some() {
                    " [Click / Ctrl+B]"
                } else {
                    ""
                };
                rows.push((
                    vec![
                        Span::styled(branch, Style::default().fg(CARD_BORDER).bg(bg)),
                        Span::styled("  ", Style::default().bg(bg)),
                        Span::styled(
                            format!("{icon} "),
                            Style::default()
                                .fg(icon_col)
                                .bg(bg)
                                .add_modifier(Modifier::BOLD),
                        ),
                        Span::styled(
                            " AGENT ",
                            Style::default()
                                .fg(TIDE_PURPLE)
                                .bg(Color::Rgb(32, 22, 48))
                                .add_modifier(Modifier::BOLD),
                        ),
                        Span::styled(" ", Style::default().bg(bg)),
                        Span::styled(
                            sub.agent.clone(),
                            Style::default()
                                .fg(Color::Rgb(241, 245, 249))
                                .bg(bg)
                                .add_modifier(Modifier::BOLD),
                        ),
                        Span::styled(
                            format!(
                                " · {} tools · {}{live_tool}{bg_tag}",
                                sub.tool_calls,
                                format_duration_ms(sub.duration_ms)
                            ),
                            Style::default().fg(TIDE_MUTED).bg(bg),
                        ),
                    ],
                    Some(ClickAction::OpenBackgroundDrawer),
                ));
            }

            AgentStepItem::IntermediateNote(note) => {
                let trimmed = note.trim();
                if !trimmed.is_empty() {
                    let note_w = avail_w.saturating_sub(8).max(12);
                    let mut wrapped_lines: Vec<String> = Vec::new();
                    for raw_ln in trimmed.lines() {
                        let r = raw_ln.trim();
                        if !r.is_empty() {
                            wrapped_lines.extend(wrap_plain_str(r, note_w));
                        }
                    }
                    let max_n = if live_window_only { 2 } else { 12 };
                    let start_n = wrapped_lines.len().saturating_sub(max_n);
                    for (ni, nl) in wrapped_lines[start_n..].iter().enumerate() {
                        let prefix_tree = if ni == 0 { branch } else { tree_cont };
                        rows.push((
                            vec![
                                Span::styled(prefix_tree, Style::default().fg(CARD_BORDER).bg(bg)),
                                Span::styled("▍ ", Style::default().fg(TIDE_CYAN).bg(bg)),
                                Span::styled(
                                    nl.clone(),
                                    Style::default()
                                        .fg(Color::Rgb(186, 198, 216))
                                        .bg(bg)
                                        .add_modifier(Modifier::ITALIC),
                                ),
                            ],
                            None,
                        ));
                    }
                }
            }
            AgentStepItem::Retry { .. } => {}
        }
    }

    if let Some(live_note) = live_trailing_note.map(str::trim).filter(|s| !s.is_empty()) {
        let note_w = avail_w.saturating_sub(8).max(12);
        let mut wrapped_lines: Vec<String> = Vec::new();
        for raw_ln in live_note.lines() {
            let r = raw_ln.trim();
            if !r.is_empty() {
                wrapped_lines.extend(wrap_plain_str(r, note_w));
            }
        }
        let max_live_lines = 6usize;
        let start_n = wrapped_lines.len().saturating_sub(max_live_lines);
        let visible_slice = &wrapped_lines[start_n..];
        for (ni, nl) in visible_slice.iter().enumerate() {
            let prefix_tree = if ni == 0 { "╰─ " } else { "    " };
            let row_sp = vec![
                Span::styled(prefix_tree, Style::default().fg(CARD_BORDER).bg(bg)),
                Span::styled("▍ ", Style::default().fg(TIDE_CYAN).bg(bg)),
                Span::styled(
                    nl.clone(),
                    Style::default().fg(Color::Rgb(203, 213, 225)).bg(bg),
                ),
            ];
            rows.push((row_sp, None));
        }
    }
    rows
}

pub(crate) fn render_inline_ui(
    frame: &mut ratatui::Frame<'_>,
    state: &AppState,
    editor: &ComposerEditor,
    intercept_mode: &PromptInterceptMode,
) {
    clear_click_regions();
    let area = frame.area();
    frame.render_widget(Clear, area);
    frame.render_widget(
        Block::default().style(
            Style::default()
                .bg(TIDE_CANVAS_BG)
                .fg(Color::Rgb(222, 228, 238)),
        ),
        area,
    );

    let inner_width = area.width.saturating_sub(4).max(16) as usize;
    let editor_lines = compute_wrapped_editor_lines(editor.text(), inner_width);
    let composer_h = (editor_lines.len() as u16 + 2).clamp(3, 6.min(area.height.saturating_sub(3)));
    let status_h = 1u16;
    let upper_h = area.height.saturating_sub(composer_h + status_h);

    let chunks = Layout::default()
        .direction(Direction::Vertical)
        .constraints([
            Constraint::Length(upper_h),
            Constraint::Length(composer_h),
            Constraint::Length(status_h),
        ])
        .split(area);

    render_upper_live_region(frame, chunks[0], state, editor);
    render_composer(frame, chunks[1], state, editor, intercept_mode);
    render_status_bar(frame, chunks[2], state);
    paint_mouse_selection(frame.buffer_mut(), state.mouse_selection);
}

pub(crate) fn paint_mouse_selection(
    buf: &mut ratatui::buffer::Buffer,
    sel: Option<MouseTextSelection>,
) {
    let Some((sx, sy, ex, ey)) = sel.and_then(|s| s.normalized_bounds()) else {
        return;
    };
    let area = buf.area;
    if area.width == 0 || area.height == 0 {
        return;
    }
    let min_x = area.x;
    let max_x = area.x.saturating_add(area.width.saturating_sub(1));
    let min_y = area.y;
    let max_y = area.y.saturating_add(area.height.saturating_sub(1));

    let y0 = sy.clamp(min_y, max_y);
    let y1 = ey.clamp(min_y, max_y);
    for y in y0..=y1 {
        let c0 = if y == sy { sx } else { min_x }.clamp(min_x, max_x);
        let c1 = if y == ey { ex } else { max_x }.clamp(min_x, max_x);
        if c0 > c1 {
            continue;
        }
        for x in c0..=c1 {
            let cell = &mut buf[(x, y)];
            cell.set_bg(SELECTION_BG);
            cell.set_fg(SELECTION_FG);
        }
    }
}

fn is_box_border_char(ch: char) -> bool {
    matches!(
        ch,
        '│' | '┃'
            | '║'
            | '╭'
            | '╮'
            | '╰'
            | '╯'
            | '┌'
            | '┐'
            | '└'
            | '┘'
            | '─'
            | '━'
            | '═'
            | '├'
            | '┤'
            | '┬'
            | '┴'
            | '┼'
            | '▌'
            | '▍'
            | '▎'
            | '▏'
    )
}

fn is_pure_horizontal_border_line(s: &str) -> bool {
    let trimmed = s.trim();
    if trimmed.is_empty() {
        return false;
    }
    if trimmed
        .chars()
        .all(|c| c.is_whitespace() || is_box_border_char(c))
    {
        return true;
    }
    trimmed.starts_with(['╭', '┌', '╰', '└', '├'])
        && trimmed.ends_with(['╮', '┐', '╯', '┘', '┤'])
        && trimmed.contains(['─', '━', '═'])
}

fn leading_card_gutter_byte_len(s: &str) -> Option<usize> {
    let mut byte_idx = 0usize;
    let mut chars = s.chars();
    while let Some(c) = chars.next() {
        if c == ' ' {
            byte_idx += 1;
            continue;
        }
        if matches!(c, '│' | '┃' | '║' | '▌' | '▍' | '▎' | '▏') {
            byte_idx += c.len_utf8();
            if chars.as_str().starts_with(' ') {
                byte_idx += 1;
            }
            return Some(byte_idx);
        }
        break;
    }
    None
}

pub(crate) fn extract_selected_text_from_buffer(
    buf: &ratatui::buffer::Buffer,
    bounds: (u16, u16, u16, u16),
) -> String {
    let area = buf.area;
    if area.width == 0 || area.height == 0 {
        return String::new();
    }
    let (sx, sy, ex, ey) = bounds;
    let min_x = area.x;
    let max_x = area.x.saturating_add(area.width.saturating_sub(1));
    let min_y = area.y;
    let max_y = area.y.saturating_add(area.height.saturating_sub(1));

    let y0 = sy.clamp(min_y, max_y);
    let y1 = ey.clamp(min_y, max_y);
    let is_multiline = y0 < y1;

    let mut rows: Vec<String> = Vec::with_capacity((y1 - y0 + 1) as usize);
    for y in y0..=y1 {
        let c0 = if y == sy { sx } else { min_x }.clamp(min_x, max_x);
        let c1 = if y == ey { ex } else { max_x }.clamp(min_x, max_x);
        if c0 > c1 {
            rows.push(String::new());
            continue;
        }
        let mut line = String::with_capacity((c1 - c0 + 1) as usize);
        for x in c0..=c1 {
            let sym = buf[(x, y)].symbol();
            if !sym.is_empty() {
                line.push_str(sym);
            }
        }
        let mut clean = line.trim_end_matches(' ').to_string();
        if is_multiline || c1 == max_x {
            if let Some(stripped) = clean.strip_suffix(['│', '┃', '║']) {
                clean = stripped.trim_end_matches(' ').to_string();
            }
        }
        rows.push(clean);
    }

    if !is_multiline {
        return rows.into_iter().next().unwrap_or_default();
    }

    let has_content_line = rows
        .iter()
        .any(|r| !r.trim().is_empty() && !is_pure_horizontal_border_line(r));
    if has_content_line {
        rows.retain(|r| !is_pure_horizontal_border_line(r));
    }

    // If every non-empty selected row shares the same left card-border gutter (e.g. `  │ `),
    // strip that gutter uniformly while preserving relative code indentation.
    let non_empty: Vec<&str> = rows
        .iter()
        .map(String::as_str)
        .filter(|r| !r.trim().is_empty())
        .collect();
    if !non_empty.is_empty() {
        let gutters: Option<Vec<usize>> = non_empty
            .iter()
            .map(|r| leading_card_gutter_byte_len(r))
            .collect();
        if let Some(lens) = gutters {
            if let Some(&first_len) = lens.first() {
                if lens.iter().all(|&l| l == first_len) {
                    for r in &mut rows {
                        if r.len() >= first_len && r.is_char_boundary(first_len) {
                            r.drain(..first_len);
                        } else if r.trim().is_empty() {
                            r.clear();
                        }
                    }
                }
            }
        }
    }

    while rows.first().is_some_and(|r| r.is_empty()) {
        rows.remove(0);
    }
    while rows.last().is_some_and(|r| r.is_empty()) {
        rows.pop();
    }

    rows.join("\n")
}

pub(crate) fn extract_word_at_buffer_cell(
    buf: &ratatui::buffer::Buffer,
    col: u16,
    row: u16,
) -> Option<((u16, u16), (u16, u16), String)> {
    let area = buf.area;
    if col < area.x
        || row < area.y
        || col >= area.x.saturating_add(area.width)
        || row >= area.y.saturating_add(area.height)
    {
        return None;
    }

    let is_token_cell = |x: u16| -> bool {
        let sym = buf[(x, row)].symbol();
        !sym.is_empty()
            && !sym
                .chars()
                .all(|c| c.is_whitespace() || is_box_border_char(c))
    };

    if !is_token_cell(col) {
        return None;
    }

    let min_x = area.x;
    let max_x = area.x.saturating_add(area.width.saturating_sub(1));
    let mut start_x = col;
    while start_x > min_x && is_token_cell(start_x - 1) {
        start_x -= 1;
    }
    let mut end_x = col;
    while end_x < max_x && is_token_cell(end_x + 1) {
        end_x += 1;
    }

    let mut word = String::new();
    for x in start_x..=end_x {
        let sym = buf[(x, row)].symbol();
        if !sym.is_empty() {
            word.push_str(sym);
        }
    }
    let trimmed = word
        .trim_matches(|c: char| matches!(c, '`' | '"' | '\'' | ',' | ';'))
        .to_string();
    if trimmed.is_empty() {
        None
    } else {
        Some(((start_x, row), (end_x, row), trimmed))
    }
}

fn render_upper_live_region(
    frame: &mut ratatui::Frame<'_>,
    area: Rect,
    state: &AppState,
    editor: &ComposerEditor,
) {
    if area.height == 0 {
        return;
    }

    if let Some(ref pending) = state.pending_interaction {
        // Keep the conversation visible above compact approval/question cards when terminal height permits!
        if area.height >= 24 && !matches!(pending.kind, InteractionKind::PlanReview { .. }) {
            let card_h = 14u16.min(area.height.saturating_sub(8));
            let stage_h = area.height.saturating_sub(card_h);
            render_chat_stage(
                frame,
                Rect {
                    x: area.x,
                    y: area.y,
                    width: area.width,
                    height: stage_h,
                },
                state,
            );
            render_interaction_card(
                frame,
                Rect {
                    x: area.x,
                    y: area.y + stage_h,
                    width: area.width,
                    height: card_h,
                },
                state,
                pending,
            );
        } else {
            render_interaction_card(frame, area, state, pending);
        }
        return;
    }

    if let Some(ref drawer) = state.active_drawer {
        if area.height >= 28 {
            let drawer_h = 18u16.min(area.height.saturating_sub(8));
            let stage_h = area.height.saturating_sub(drawer_h);
            render_chat_stage(
                frame,
                Rect {
                    x: area.x,
                    y: area.y,
                    width: area.width,
                    height: stage_h,
                },
                state,
            );
            render_drawer_card(
                frame,
                Rect {
                    x: area.x,
                    y: area.y + stage_h,
                    width: area.width,
                    height: drawer_h,
                },
                state,
                editor,
                drawer,
            );
        } else {
            render_drawer_card(frame, area, state, editor, drawer);
        }
        return;
    }

    let slash_query = editor.active_slash_query();
    let slash_matches = matching_slash_commands(state, editor);
    let mention_matches = matching_file_mentions(state, editor);

    let max_popup_rows = (area.height.saturating_sub(3) as usize).clamp(4, 11);
    let popup_inner_w = area.width.saturating_sub(2) as usize;
    let is_slash_popup =
        !slash_matches.is_empty() || slash_query.is_some_and(|q| q.trim().is_empty());
    let popup_lines = if is_slash_popup {
        build_slash_popup_lines(
            &slash_matches,
            state.popup_selection,
            state.slash_category_idx,
            slash_query.is_some_and(|q| q.trim().is_empty()),
            max_popup_rows,
            popup_inner_w,
        )
    } else if let Some((_, _, ref items)) = mention_matches {
        build_mention_popup_lines(items, state.popup_selection, popup_inner_w)
    } else {
        Vec::new()
    };

    let popup_h = if popup_lines.is_empty() {
        0u16
    } else {
        (popup_lines.len() as u16 + 2).min(area.height)
    };

    let live_area_h = area.height.saturating_sub(popup_h);
    if live_area_h > 0 {
        let live_rect = Rect {
            x: area.x,
            y: area.y,
            width: area.width,
            height: live_area_h,
        };
        render_chat_stage(frame, live_rect, state);
    }

    if popup_h > 0 {
        let popup_rect = Rect {
            x: area.x,
            y: area.y + live_area_h,
            width: area.width,
            height: popup_h,
        };
        let title = if is_slash_popup {
            let cur = if slash_matches.is_empty() {
                0
            } else {
                state.popup_selection.min(slash_matches.len() - 1) + 1
            };
            format!(
                " Command Menu ({cur}/{} · Left/Right category · Up/Down · Enter open · Tab complete · Esc) ",
                slash_matches.len()
            )
        } else {
            " Context & Files (@git:diff · @git:status · @tree · @file · Tab/Enter · Esc) "
                .to_string()
        };
        let block = Block::default()
            .title(Span::styled(
                title,
                Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
            ))
            .borders(Borders::ALL)
            .border_type(BorderType::Rounded)
            .border_style(Style::default().fg(TIDE_CYAN))
            .style(Style::default().bg(TIDE_SURFACE));
        frame.render_widget(Paragraph::new(popup_lines).block(block), popup_rect);

        let inner_x = popup_rect.x.saturating_add(1);
        let inner_y = popup_rect.y.saturating_add(1);
        let inner_w = popup_rect.width.saturating_sub(2);
        let inner_bottom = popup_rect
            .y
            .saturating_add(popup_rect.height.saturating_sub(1));
        if is_slash_popup {
            let show_cat_bar = slash_query.is_some_and(|q| q.trim().is_empty());
            if show_cat_bar && inner_y < inner_bottom {
                let mut cx = inner_x.saturating_add(1);
                for (ci, name) in SLASH_CATEGORIES.iter().enumerate() {
                    if ci > 0 {
                        cx = cx.saturating_add(1);
                    }
                    let pill_txt = format!(" {name} ");
                    let pw = UnicodeWidthStr::width(pill_txt.as_str()) as u16;
                    let max_w = (inner_x + inner_w).saturating_sub(cx);
                    register_click_region(
                        Rect {
                            x: cx,
                            y: inner_y,
                            width: pw.min(max_w),
                            height: 1,
                        },
                        ClickAction::SlashSelectCategory(ci),
                    );
                    cx = cx.saturating_add(pw);
                }
            }
            if !slash_matches.is_empty() {
                let header_rows = usize::from(show_cat_bar);
                let list_budget = max_popup_rows.saturating_sub(header_rows).max(3);
                let sel = state.popup_selection.min(slash_matches.len() - 1);
                let win = list_budget.min(slash_matches.len());
                let half = win / 2;
                let start = if sel <= half {
                    0
                } else if sel + (win - half) >= slash_matches.len() {
                    slash_matches.len().saturating_sub(win)
                } else {
                    sel - half
                };
                for (vis_i, match_idx) in (start..start + win).enumerate() {
                    let ry = inner_y.saturating_add((header_rows + vis_i) as u16);
                    if ry < inner_bottom {
                        register_click_region(
                            Rect {
                                x: inner_x,
                                y: ry,
                                width: inner_w,
                                height: 1,
                            },
                            ClickAction::SlashExecuteRow(match_idx),
                        );
                    }
                }
            }
        } else if let Some((_, _, ref items)) = mention_matches {
            for i in 0..items.len() {
                let ry = inner_y.saturating_add(i as u16);
                if ry < inner_bottom {
                    register_click_region(
                        Rect {
                            x: inner_x,
                            y: ry,
                            width: inner_w,
                            height: 1,
                        },
                        ClickAction::MentionSelectRow(i),
                    );
                }
            }
        }
    }
}

fn render_local_shell_block_lines(
    command: &str,
    output: &str,
    exit_code: i32,
    width: usize,
) -> Vec<Line<'static>> {
    let inner_w = width.saturating_sub(4).max(22);
    let border_col = if exit_code == 0 {
        CARD_BORDER
    } else {
        ERR_CARD_BORDER
    };
    let status_lbl = if exit_code == 0 {
        " exit 0 ".to_string()
    } else {
        format!(" exit {exit_code} ")
    };
    let status_w = UnicodeWidthStr::width(status_lbl.as_str());
    let cmd_title = format!(
        "$ {}",
        truncate_one_line(command, inner_w.saturating_sub(status_w + 8))
    );
    let cmd_w = UnicodeWidthStr::width(cmd_title.as_str());
    let dashes = "─".repeat(inner_w.saturating_sub(cmd_w + status_w + 3));

    let mut lines = vec![Line::from(vec![
        Span::raw("  "),
        Span::styled("╭─ ", Style::default().fg(border_col)),
        Span::styled(
            cmd_title,
            Style::default()
                .fg(Color::Rgb(241, 245, 249))
                .add_modifier(Modifier::BOLD),
        ),
        Span::styled(format!(" {dashes}"), Style::default().fg(border_col)),
        Span::styled(
            status_lbl,
            Style::default()
                .fg(if exit_code == 0 {
                    TIDE_GREEN
                } else {
                    ERR_TITLE_FG
                })
                .add_modifier(Modifier::BOLD),
        ),
        Span::styled("╮", Style::default().fg(border_col)),
    ])];

    if output.trim().is_empty() {
        let empty_msg = "  (command completed with no stdout/stderr)";
        let pad = " ".repeat(inner_w.saturating_sub(empty_msg.len()));
        lines.push(Line::from(vec![
            Span::raw("  "),
            Span::styled("│", Style::default().fg(border_col)),
            Span::styled(
                format!("{empty_msg}{pad}"),
                Style::default().fg(TIDE_MUTED).bg(CONSOLE_WELL_BG),
            ),
            Span::styled("│", Style::default().fg(border_col)),
        ]));
    } else {
        let rows = render_ide_terminal_rows(output, inner_w, CONSOLE_WELL_BG);
        let total_r = rows.len();
        for r in rows.into_iter().take(60) {
            let mut row_spans = vec![
                Span::raw("  "),
                Span::styled("│", Style::default().fg(border_col)),
            ];
            row_spans.extend(r);
            row_spans.push(Span::styled("│", Style::default().fg(border_col)));
            lines.push(Line::from(row_spans));
        }
        if total_r > 60 {
            let more = format!("  ... +{} lines", total_r - 60);
            let pad = " ".repeat(inner_w.saturating_sub(more.len()));
            lines.push(Line::from(vec![
                Span::raw("  "),
                Span::styled("│", Style::default().fg(border_col)),
                Span::styled(
                    format!("{more}{pad}"),
                    Style::default().fg(TIDE_MUTED).bg(CONSOLE_WELL_BG),
                ),
                Span::styled("│", Style::default().fg(border_col)),
            ]));
        }
    }
    lines.push(Line::from(vec![
        Span::raw("  "),
        Span::styled(
            format!("╰{}╯", "─".repeat(inner_w)),
            Style::default().fg(border_col),
        ),
    ]));
    lines.push(Line::default());
    lines
}

/// Full-stage conversation renderer implementing the desktop client's exact Turn-Anchor streaming UX:
/// - When the user sends a prompt (`anchor_latest_turn == true`), a virtual bottom spacer reserves
///   `stage_h - latest_turn_lines` rows below the latest turn so the user's prompt immediately
///   rises to the top of the viewport, leaving clean open space below for the agent's streaming response.
/// - As tokens stream in, the response grows smoothly top-to-bottom into that open space without
///   shifting the user's prompt or clipping text into a peephole.
/// - Once the response exceeds `stage_h`, the viewport glides down line-by-line (unless the user
///   scrolled up with Mouse Wheel / `PgUp`, pausing auto-follow until `End`).
fn render_chat_stage(frame: &mut ratatui::Frame<'_>, area: Rect, state: &AppState) {
    if area.height == 0 || area.width == 0 {
        return;
    }
    let width = area.width as usize;
    let stage_h = area.height as usize;
    let orb = TIDE_ORB_FRAMES[state.orb_tick % TIDE_ORB_FRAMES.len()];
    let show_work = state.show_work_enabled();
    let has_thinking = state.has_thinking_feature();

    let mut prev_lines: Vec<TaggedStageLine> = Vec::new();

    if state.turns.is_empty() && state.status == RuntimeStatus::Idle {
        if let Some(greeting) = state.app_greeting() {
            prev_lines.push(TaggedStageLine::plain(Line::from(vec![
                Span::styled("  ", Style::default()),
                Span::styled(
                    truncate_one_line(greeting, width.saturating_sub(6)),
                    Style::default().fg(FG_BRIGHT).add_modifier(Modifier::BOLD),
                ),
            ])));
        }
        let missing = state.missing_required_connectors();
        if !missing.is_empty() {
            let names: Vec<&str> = missing.iter().map(|c| c.id.as_str()).collect();
            prev_lines.push(TaggedStageLine::row(
                Line::from(vec![
                    Span::styled("  ! ", Style::default().fg(TIDE_AMBER)),
                    Span::styled(
                        format!(
                            "Required connector(s) not linked: {} -> click or run `/connect`",
                            names.join(", ")
                        ),
                        Style::default().fg(TIDE_AMBER),
                    ),
                ]),
                Some(ClickAction::OpenConnectorsDrawer),
            ));
        }
        let qps = state.quick_prompts();
        if !qps.is_empty() {
            let mut pills = vec![Span::raw("  ")];
            let mut qp_hits = Vec::new();
            let mut cx: u16 = 2;
            for (idx, qp) in qps.iter().take(4).enumerate() {
                if idx > 0 {
                    pills.push(Span::styled("  ", Style::default()));
                    cx = cx.saturating_add(2);
                }
                let key_txt = format!("[Alt+{}] ", idx + 1);
                let lbl_txt = truncate_one_line(&qp.label, 24);
                let pill_w = (UnicodeWidthStr::width(key_txt.as_str())
                    + UnicodeWidthStr::width(lbl_txt.as_str())) as u16;
                qp_hits.push((cx, pill_w, ClickAction::RunQuickPrompt(idx)));
                cx = cx.saturating_add(pill_w);
                pills.push(Span::styled(
                    key_txt,
                    Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                ));
                pills.push(Span::styled(lbl_txt, Style::default().fg(FG_SECONDARY)));
            }
            prev_lines.push(TaggedStageLine {
                line: Line::from(pills),
                row_action: None,
                span_actions: qp_hits,
            });
            prev_lines.push(TaggedStageLine::plain(Line::default()));
        }
    }

    let total_turns = state.turns.len();
    for (idx, turn) in state.turns.iter().enumerate() {
        for (_, cmd, out, code) in state
            .local_shell_blocks
            .iter()
            .filter(|(t_idx, ..)| *t_idx == idx)
        {
            prev_lines.extend(
                render_local_shell_block_lines(cmd, out, *code, width)
                    .into_iter()
                    .map(TaggedStageLine::plain),
            );
        }
        if idx + 1 < total_turns {
            prev_lines.extend(render_turn_lines(
                turn,
                idx,
                width,
                show_work,
                state.expand_steps,
                orb,
                state.shimmer_tick,
                has_thinking,
            ));
        }
    }

    let mut latest_lines: Vec<TaggedStageLine> = Vec::new();
    if let Some(last_turn) = state.turns.last() {
        let last_idx = total_turns.saturating_sub(1);
        latest_lines.extend(render_turn_lines(
            last_turn,
            last_idx,
            width,
            show_work,
            state.expand_steps,
            orb,
            state.shimmer_tick,
            has_thinking,
        ));
    }
    for (_, cmd, out, code) in state
        .local_shell_blocks
        .iter()
        .filter(|(t_idx, ..)| *t_idx >= total_turns)
    {
        latest_lines.extend(
            render_local_shell_block_lines(cmd, out, *code, width)
                .into_iter()
                .map(TaggedStageLine::plain),
        );
    }

    if state.compacting_context {
        latest_lines.push(TaggedStageLine::plain(Line::from(vec![
            Span::styled(format!("  {orb} "), Style::default().fg(TIDE_AMBER)),
            Span::styled(
                "Compacting conversation context...",
                Style::default().fg(TIDE_AMBER),
            ),
        ])));
    }

    if state.active_turn_has_todos && !state.todos.is_empty() {
        let inner_w = width.saturating_sub(4).max(24);
        let total_t = state.todos.len();
        let done_count = state
            .todos
            .iter()
            .filter(|t| t.status == "done" || t.status == "completed")
            .count();
        let bar_cells = 8usize;
        let filled = ((done_count * bar_cells) / total_t.max(1)).min(bar_cells);
        let bar_str = format!(
            "{}{}",
            "━".repeat(filled),
            "─".repeat(bar_cells.saturating_sub(filled))
        );
        let active_todo = state
            .todos
            .iter()
            .find(|t| t.status == "in_progress")
            .or_else(|| {
                state
                    .todos
                    .iter()
                    .find(|t| t.status != "done" && t.status != "completed")
            });

        let mut t_spans = vec![
            Span::styled(
                format!("TASKS  {done_count}/{total_t} "),
                Style::default()
                    .fg(TIDE_CYAN)
                    .bg(ROLLUP_BG)
                    .add_modifier(Modifier::BOLD),
            ),
            Span::styled(
                format!("{bar_str}  "),
                Style::default()
                    .fg(if done_count == total_t {
                        TIDE_GREEN
                    } else {
                        TIDE_CYAN
                    })
                    .bg(ROLLUP_BG),
            ),
        ];
        if let Some(todo) = active_todo {
            t_spans.push(Span::styled(
                format!("{orb} "),
                Style::default().fg(TIDE_CYAN).bg(ROLLUP_BG),
            ));
            t_spans.push(Span::styled(
                truncate_one_line(&todo.title, inner_w.saturating_sub(32)),
                Style::default()
                    .fg(Color::Rgb(241, 245, 249))
                    .bg(ROLLUP_BG)
                    .add_modifier(Modifier::BOLD),
            ));
        } else {
            t_spans.push(Span::styled(
                "+ All tasks completed",
                Style::default()
                    .fg(TIDE_GREEN)
                    .bg(ROLLUP_BG)
                    .add_modifier(Modifier::BOLD),
            ));
        }

        latest_lines.push(TaggedStageLine::row(
            Line::from(vec![
                Span::raw("  "),
                Span::styled(
                    format!("╭{}╮", "─".repeat(inner_w)),
                    Style::default().fg(CARD_BORDER),
                ),
            ]),
            Some(ClickAction::OpenTodosDrawer),
        ));
        latest_lines.push(TaggedStageLine::row(
            frame_card_row(t_spans, inner_w, CARD_BORDER, ROLLUP_BG),
            Some(ClickAction::OpenTodosDrawer),
        ));
        latest_lines.push(TaggedStageLine::row(
            Line::from(vec![
                Span::raw("  "),
                Span::styled(
                    format!("╰{}╯", "─".repeat(inner_w)),
                    Style::default().fg(CARD_BORDER),
                ),
            ]),
            Some(ClickAction::OpenTodosDrawer),
        ));
    }

    if !state.queue.is_empty() {
        let pill_w = width.saturating_sub(2).max(24);
        let preview = state
            .queue
            .last()
            .map(|q| truncate_one_line(&q.message, pill_w.saturating_sub(44)))
            .unwrap_or_default();
        let left_q = vec![
            Span::styled(
                format!("  > QUEUED ({})  ", state.queue.len()),
                Style::default()
                    .fg(TIDE_BLUE)
                    .bg(ROLLUP_BG)
                    .add_modifier(Modifier::BOLD),
            ),
            Span::styled(
                preview,
                Style::default().fg(Color::Rgb(226, 232, 240)).bg(ROLLUP_BG),
            ),
        ];
        let r_hint = "  [Click · Alt+Up edit · /queue] ";
        let l_w = spans_visual_width(&left_q);
        let r_w = UnicodeWidthStr::width(r_hint);
        let mut q_row = vec![Span::raw("  ")];
        q_row.extend(left_q);
        if l_w + r_w <= pill_w {
            q_row.push(Span::styled(
                " ".repeat(pill_w - l_w - r_w),
                Style::default().bg(ROLLUP_BG),
            ));
            q_row.push(Span::styled(
                r_hint,
                Style::default().fg(TIDE_MUTED).bg(ROLLUP_BG),
            ));
        } else {
            q_row.push(Span::styled(
                " ".repeat(pill_w.saturating_sub(l_w)),
                Style::default().bg(ROLLUP_BG),
            ));
        }
        latest_lines.push(TaggedStageLine::row(
            Line::from(q_row),
            Some(ClickAction::OpenQueueDrawer),
        ));
    }

    // Reserve open breathing room below the newly sent user turn (exact the desktop client stage anchor!)
    // so the user prompt rises cleanly to row 0 and the streaming reply fills downward without moving it.
    let top_pad_rows = usize::from(state.anchor_latest_turn && !latest_lines.is_empty());
    let anchor_target_h = stage_h.saturating_sub(top_pad_rows);
    let spacer_rows = if state.anchor_latest_turn && !latest_lines.is_empty() {
        anchor_target_h.saturating_sub(latest_lines.len())
    } else {
        0
    };

    let mut all_lines =
        Vec::with_capacity(prev_lines.len() + top_pad_rows + latest_lines.len() + spacer_rows);
    all_lines.extend(prev_lines);
    if top_pad_rows > 0 {
        all_lines.push(TaggedStageLine::plain(Line::default()));
    }
    all_lines.extend(latest_lines);
    for _ in 0..spacer_rows {
        all_lines.push(TaggedStageLine::plain(Line::default()));
    }

    let total_len = all_lines.len();
    let max_scroll_from_bottom = total_len.saturating_sub(stage_h);
    let effective_from_bottom = state.chat_scroll_from_bottom.min(max_scroll_from_bottom);
    let scroll_top = max_scroll_from_bottom.saturating_sub(effective_from_bottom);

    let mut visible_tagged: Vec<TaggedStageLine> = all_lines
        .into_iter()
        .skip(scroll_top)
        .take(stage_h)
        .collect();
    while visible_tagged.len() < stage_h {
        visible_tagged.push(TaggedStageLine::plain(Line::default()));
    }

    if effective_from_bottom > 0 && stage_h >= 2 {
        let pill_w = width.saturating_sub(2).max(24);
        let hint_txt = if state.status == RuntimeStatus::Running {
            format!(
                "  v Streaming en cours (-{effective_from_bottom} lignes) · [Click / End] suivre en direct"
            )
        } else {
            format!(
                "  v Historique (-{effective_from_bottom} lignes) · [Molette / PgUp] · [Click / End] bas"
            )
        };
        let clipped = truncate_one_line(&hint_txt, pill_w);
        let pad = " ".repeat(pill_w.saturating_sub(UnicodeWidthStr::width(clipped.as_str())));
        visible_tagged[stage_h - 1] = TaggedStageLine::row(
            Line::from(vec![
                Span::raw("  "),
                Span::styled(
                    format!("{clipped}{pad}"),
                    Style::default()
                        .fg(TIDE_CYAN)
                        .bg(ROLLUP_BG)
                        .add_modifier(Modifier::BOLD),
                ),
            ]),
            Some(ClickAction::ScrollToBottom),
        );
    }

    let mut visible = Vec::with_capacity(stage_h);
    for (row_i, item) in visible_tagged.into_iter().enumerate() {
        let y = area.y.saturating_add(row_i as u16);
        if let Some(act) = item.row_action {
            register_click_region(
                Rect {
                    x: area.x,
                    y,
                    width: area.width,
                    height: 1,
                },
                act,
            );
        }
        for (x_off, w, act) in item.span_actions {
            let rx = area.x.saturating_add(x_off);
            let max_w = (area.x + area.width).saturating_sub(rx);
            register_click_region(
                Rect {
                    x: rx,
                    y,
                    width: w.min(max_w),
                    height: 1,
                },
                act,
            );
        }
        visible.push(item.line);
    }

    frame.render_widget(
        Paragraph::new(visible).style(Style::default().bg(TIDE_CANVAS_BG)),
        area,
    );
}

fn render_interaction_card(
    frame: &mut ratatui::Frame<'_>,
    area: Rect,
    state: &AppState,
    pending: &PendingInteraction,
) {
    let width = area.width.saturating_sub(4) as usize;
    let sub_prefix = pending
        .subagent_label
        .as_deref()
        .map(|s| format!("[Subagent {s}] "))
        .unwrap_or_default();

    match &pending.kind {
        InteractionKind::ToolApproval {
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
            scroll_offset,
            approve_label,
            deny_label,
            selected_idx,
        } => {
            let mut lines = Vec::new();
            let short_tool = crate::state::strip_module_prefix(tool_name);
            let target_suffix = file_path
                .as_deref()
                .map(|p| format!(" -> {p}"))
                .unwrap_or_default();
            let label = if !action.is_empty() && action != tool_name {
                format!("  {sub_prefix}{short_tool} ({action}){target_suffix}")
            } else {
                format!("  {sub_prefix}{short_tool}{target_suffix}")
            };
            let mut header = vec![Span::styled(
                label,
                Style::default().fg(FG_BRIGHT).add_modifier(Modifier::BOLD),
            )];
            if let Some(r) = risk.as_deref().filter(|s| !s.is_empty()) {
                header.push(Span::styled(
                    format!("  [{r}]"),
                    Style::default().fg(TIDE_AMBER).add_modifier(Modifier::BOLD),
                ));
            }
            if let Some(gr) = guard_rule.as_deref().filter(|s| !s.is_empty()) {
                header.push(Span::styled(
                    format!("  [guard: {gr}]"),
                    Style::default()
                        .fg(ERR_TITLE_FG)
                        .add_modifier(Modifier::BOLD),
                ));
            }
            lines.push(Line::from(header));

            if let Some(gm) = guard_message.as_deref().filter(|s| !s.is_empty()) {
                lines.push(Line::from(Span::styled(
                    format!("  ! {}", truncate_one_line(gm, width.saturating_sub(4))),
                    Style::default().fg(TIDE_AMBER),
                )));
            } else if let Some(why) = reason.as_deref().filter(|s| !s.is_empty()) {
                lines.push(Line::from(Span::styled(
                    format!("  {}", truncate_one_line(why, width.saturating_sub(2))),
                    Style::default().fg(TIDE_MUTED),
                )));
            }

            let preview_budget = (area.height.saturating_sub(6) as usize).max(2);
            if let Some(diff_txt) = diff_preview.as_deref().filter(|s| !s.trim().is_empty()) {
                let diff_rows = render_diff_lines(diff_txt, width);
                let max_s = diff_rows.len().saturating_sub(preview_budget);
                let start = (*scroll_offset).min(max_s);
                lines.extend(diff_rows.into_iter().skip(start).take(preview_budget));
            } else if let Some(cmd_txt) = shell_command.as_deref().filter(|s| !s.trim().is_empty())
            {
                let wd_lbl = abbreviate_workdir(&state.workdir);
                lines.push(Line::from(vec![
                    Span::styled("  cwd: ", Style::default().fg(TIDE_MUTED)),
                    Span::styled(wd_lbl, Style::default().fg(TIDE_CYAN)),
                ]));
                let cmd_lines: Vec<&str> = cmd_txt.lines().collect();
                let start = (*scroll_offset).min(
                    cmd_lines
                        .len()
                        .saturating_sub(preview_budget.saturating_sub(1)),
                );
                for (ci, cl) in cmd_lines
                    .into_iter()
                    .skip(start)
                    .take(preview_budget.saturating_sub(1).max(1))
                    .enumerate()
                {
                    let prefix = if ci == 0 && start == 0 {
                        "  $ "
                    } else {
                        "    "
                    };
                    let text_t = truncate_one_line(cl, width.saturating_sub(6));
                    let pad = " "
                        .repeat(width.saturating_sub(4 + UnicodeWidthStr::width(text_t.as_str())));
                    lines.push(Line::from(vec![
                        Span::styled(
                            prefix,
                            Style::default()
                                .fg(TIDE_GREEN)
                                .bg(INPUT_BOX_BG)
                                .add_modifier(Modifier::BOLD),
                        ),
                        Span::styled(
                            format!("{text_t}{pad}"),
                            Style::default().fg(FG_BRIGHT).bg(INPUT_BOX_BG),
                        ),
                    ]));
                }
            } else {
                let p_lines: Vec<&str> = preview.lines().collect();
                let start = (*scroll_offset).min(p_lines.len().saturating_sub(preview_budget));
                for pl in p_lines.into_iter().skip(start).take(preview_budget) {
                    lines.push(Line::from(Span::styled(
                        format!("  {}", truncate_one_line(pl, width.saturating_sub(2))),
                        Style::default().fg(Color::Rgb(186, 230, 253)),
                    )));
                }
            }

            lines.push(Line::default());
            let app_lbl = approve_label.as_deref().unwrap_or("Approve once");
            let den_lbl = deny_label.as_deref().unwrap_or("Deny");
            let rule_short = truncate_one_line(suggested_rule, 26);
            let pills = vec![
                format!("[y] {app_lbl}"),
                format!("[p] Always `{rule_short}`"),
                "[a] Session auto".to_string(),
                format!("[n] {den_lbl}"),
            ];
            let (mut pill_line, offsets) =
                build_action_pills_with_offsets("  ", &pills, *selected_idx, &[3]);
            let fb_txt = "  [f] Deny with feedback";
            let fb_x = offsets.last().map(|(x, w, _)| x + w + 2).unwrap_or(2);
            pill_line
                .spans
                .push(Span::styled(fb_txt, Style::default().fg(TIDE_MUTED)));
            let pill_row_idx = lines.len();
            lines.push(pill_line);

            let pill_y = area.y.saturating_add(1 + pill_row_idx as u16);
            if pill_y < area.y.saturating_add(area.height.saturating_sub(1)) {
                let inner_x = area.x.saturating_add(1);
                let inner_end = area.x.saturating_add(area.width.saturating_sub(1));
                for (x_off, w, idx) in offsets {
                    let rx = inner_x.saturating_add(x_off);
                    register_click_region(
                        Rect {
                            x: rx,
                            y: pill_y,
                            width: w.min(inner_end.saturating_sub(rx)),
                            height: 1,
                        },
                        ClickAction::InteractionToolApproval(idx),
                    );
                }
                let fb_rx = inner_x.saturating_add(fb_x);
                register_click_region(
                    Rect {
                        x: fb_rx,
                        y: pill_y,
                        width: 22u16.min(inner_end.saturating_sub(fb_rx)),
                        height: 1,
                    },
                    ClickAction::InteractionToolApproval(4),
                );
            }

            let block = Block::default()
                .title(Span::styled(
                    " Permission Required (Click · Left/Right · Up/Down scroll · Enter · Esc deny) ",
                    Style::default().fg(TIDE_AMBER).add_modifier(Modifier::BOLD),
                ))
                .borders(Borders::ALL)
                .border_type(BorderType::Rounded)
                .border_style(Style::default().fg(TIDE_AMBER))
                .style(Style::default().bg(TIDE_SURFACE));
            frame.render_widget(Paragraph::new(lines).block(block), area);
        }

        InteractionKind::Question {
            question,
            choices,
            recommended,
            allow_multiple,
            min_select,
            max_select,
            allow_custom,
            placeholder,
            multiline,
            selected_idx,
            checked,
            ..
        } => {
            let mut lines = vec![
                Line::from(Span::styled(
                    truncate_one_line(&format!("{sub_prefix}{question}"), width),
                    Style::default().fg(FG_BRIGHT).add_modifier(Modifier::BOLD),
                )),
                Line::default(),
            ];
            for (idx, choice) in choices.iter().enumerate() {
                let is_sel = idx == *selected_idx;
                let prefix = if *allow_multiple {
                    if checked.contains(&idx) {
                        "[x] "
                    } else {
                        "[ ] "
                    }
                } else if is_sel {
                    "> "
                } else {
                    "  "
                };
                let rec_badge = if recommended.as_deref() == Some(choice.as_str()) {
                    " (recommended)"
                } else {
                    ""
                };
                let style = if is_sel {
                    Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD)
                } else {
                    Style::default().fg(FG_SECONDARY)
                };
                lines.push(Line::from(vec![
                    Span::styled(
                        format!(
                            "{prefix}{}",
                            truncate_one_line(choice, width.saturating_sub(18))
                        ),
                        style,
                    ),
                    Span::styled(rec_badge, Style::default().fg(TIDE_GREEN)),
                ]));
            }
            if *allow_custom {
                let is_sel = *selected_idx == choices.len();
                let custom_hint = placeholder
                    .as_deref()
                    .filter(|s| !s.is_empty())
                    .unwrap_or("Type custom answer...");
                let ml_tag = if *multiline { " [multiline]" } else { "" };
                lines.push(Line::from(Span::styled(
                    format!(
                        "{}{custom_hint}{ml_tag} [c]",
                        if is_sel { "> " } else { "  " }
                    ),
                    if is_sel {
                        Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD)
                    } else {
                        Style::default().fg(TIDE_MUTED)
                    },
                )));
            }
            let bounds_hint = if *allow_multiple {
                match (min_select, max_select) {
                    (Some(mn), Some(mx)) => format!(" · Space toggle ({mn}..{mx})"),
                    (Some(mn), None) => format!(" · Space toggle (min {mn})"),
                    (None, Some(mx)) => format!(" · Space toggle (max {mx})"),
                    (None, None) => " · Space toggle".to_string(),
                }
            } else {
                String::new()
            };

            let total_q_rows = choices.len() + usize::from(*allow_custom);
            let inner_x = area.x.saturating_add(1);
            let inner_w = area.width.saturating_sub(2);
            let inner_bottom = area.y.saturating_add(area.height.saturating_sub(1));
            for q_idx in 0..total_q_rows {
                let ry = area.y.saturating_add(1 + (2 + q_idx) as u16);
                if ry < inner_bottom {
                    register_click_region(
                        Rect {
                            x: inner_x,
                            y: ry,
                            width: inner_w,
                            height: 1,
                        },
                        ClickAction::InteractionQuestionChoice(q_idx),
                    );
                }
            }

            let block = Block::default()
                .title(Span::styled(
                    format!(" Question (Click · Up/Down{bounds_hint} · Enter · Esc skip) "),
                    Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                ))
                .borders(Borders::ALL)
                .border_type(BorderType::Rounded)
                .border_style(Style::default().fg(TIDE_CYAN))
                .style(Style::default().bg(TIDE_SURFACE));
            frame.render_widget(Paragraph::new(lines).block(block), area);
        }

        InteractionKind::Form {
            title,
            fields,
            focused_idx,
            validation_error,
        } => {
            let mut lines = vec![Line::from(Span::styled(
                truncate_one_line(&format!("{sub_prefix}{title}"), width),
                Style::default().fg(FG_BRIGHT).add_modifier(Modifier::BOLD),
            ))];
            let body_h = area.height.saturating_sub(4) as usize;
            let skip = focused_idx.saturating_sub(body_h.saturating_sub(2));
            for (idx, f) in fields.iter().enumerate().skip(skip).take(body_h) {
                let is_focus = idx == *focused_idx;
                let req_mark = if f.spec.required { "*" } else { "" };
                let label_style = if is_focus {
                    Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD)
                } else {
                    Style::default().fg(FG_SECONDARY)
                };
                let kind = f.spec.normalized_kind().to_lowercase();
                let val_display = match kind.as_str() {
                    "boolean" | "checkbox" | "switch" => {
                        if f.bool_value {
                            "[x] Yes".to_string()
                        } else {
                            "[ ] No".to_string()
                        }
                    }
                    "select" if !f.spec.options.is_empty() => {
                        let cur = f
                            .spec
                            .options
                            .get(f.selected_opt)
                            .map(String::as_str)
                            .unwrap_or("");
                        format!("< {cur} >")
                    }
                    "multiselect" => f
                        .spec
                        .options
                        .iter()
                        .enumerate()
                        .map(|(oi, opt)| {
                            let mark = if f.multi_checked.contains(&oi) {
                                "[x]"
                            } else {
                                "[ ]"
                            };
                            if oi == f.selected_opt && is_focus {
                                format!(">{mark} {opt}")
                            } else {
                                format!("{mark} {opt}")
                            }
                        })
                        .collect::<Vec<_>>()
                        .join("  "),
                    _ => {
                        if f.text_value.is_empty() {
                            f.spec
                                .placeholder
                                .clone()
                                .unwrap_or_else(|| "(empty)".to_string())
                        } else if f.is_masked() {
                            "*".repeat(f.text_value.chars().count().min(28))
                        } else {
                            f.text_value.clone()
                        }
                    }
                };
                let val_style = if f.text_value.is_empty()
                    && !matches!(
                        kind.as_str(),
                        "boolean" | "checkbox" | "switch" | "select" | "multiselect"
                    ) {
                    Style::default().fg(FG_DIM)
                } else if is_focus {
                    Style::default().fg(FG_BRIGHT).add_modifier(Modifier::BOLD)
                } else {
                    Style::default().fg(FG_BRIGHT)
                };
                let cursor = if is_focus { "|" } else { "" };
                lines.push(Line::from(vec![
                    Span::styled(if is_focus { " > " } else { "   " }, label_style),
                    Span::styled(
                        format!("{:<20}", format!("{}{req_mark}:", f.spec.display_label())),
                        label_style,
                    ),
                    Span::styled(format!("{val_display}{cursor}"), val_style),
                ]));
            }
            if let Some(ref err) = validation_error {
                lines.push(Line::from(Span::styled(
                    format!("  x {err}"),
                    Style::default().fg(TIDE_ROSE),
                )));
            }
            let visible_fields = fields.len().saturating_sub(skip).min(body_h);
            let inner_x = area.x.saturating_add(1);
            let inner_w = area.width.saturating_sub(2);
            let inner_bottom = area.y.saturating_add(area.height.saturating_sub(1));
            for vis_i in 0..visible_fields {
                let ry = area.y.saturating_add(1 + (1 + vis_i) as u16);
                if ry < inner_bottom {
                    register_click_region(
                        Rect {
                            x: inner_x,
                            y: ry,
                            width: inner_w,
                            height: 1,
                        },
                        ClickAction::InteractionFormField(skip + vis_i),
                    );
                }
            }
            let block = Block::default()
                .title(Span::styled(
                    " Form (Click/Tab/Up/Down field · Left/Right/Space toggle · Enter next/submit · Ctrl+S submit) ",
                    Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                ))
                .borders(Borders::ALL)
                .border_type(BorderType::Rounded)
                .border_style(Style::default().fg(TIDE_CYAN))
                .style(Style::default().bg(TIDE_SURFACE));
            frame.render_widget(Paragraph::new(lines).block(block), area);
        }

        InteractionKind::Secret {
            question,
            secret_key,
            placeholder,
            help_url,
            masked_input,
        } => {
            let mut lines = vec![Line::from(Span::styled(
                truncate_one_line(&format!("{sub_prefix}{question}"), width),
                Style::default().fg(FG_BRIGHT).add_modifier(Modifier::BOLD),
            ))];
            if let Some(ref sk) = secret_key {
                lines.push(Line::from(vec![
                    Span::styled("  Key: ", Style::default().fg(TIDE_MUTED)),
                    Span::styled(sk.clone(), Style::default().fg(TIDE_CYAN)),
                ]));
            }
            if let Some(ref url) = help_url {
                lines.push(Line::from(vec![
                    Span::styled("  Help [Ctrl+O]: ", Style::default().fg(TIDE_MUTED)),
                    Span::styled(url.clone(), Style::default().fg(TIDE_BLUE)),
                ]));
            }
            lines.push(Line::default());
            let masked = if masked_input.is_empty() {
                Span::styled(
                    placeholder
                        .as_deref()
                        .unwrap_or("Type or paste secret (never stored in chat history)..."),
                    Style::default().fg(FG_DIM),
                )
            } else {
                Span::styled(
                    format!(
                        "{}| ({} chars)",
                        "*".repeat(masked_input.chars().count().min(36)),
                        masked_input.chars().count()
                    ),
                    Style::default().fg(TIDE_GREEN).add_modifier(Modifier::BOLD),
                )
            };
            lines.push(Line::from(vec![
                Span::styled("  Secret: ", Style::default().fg(TIDE_AMBER)),
                masked,
            ]));

            let block = Block::default()
                .title(Span::styled(
                    " Masked Secret Input (Enter submit sealed · Ctrl+U clear · Esc cancel) ",
                    Style::default().fg(TIDE_AMBER).add_modifier(Modifier::BOLD),
                ))
                .borders(Borders::ALL)
                .border_type(BorderType::Rounded)
                .border_style(Style::default().fg(TIDE_AMBER))
                .style(Style::default().bg(TIDE_SURFACE));
            frame.render_widget(Paragraph::new(lines).block(block), area);
        }

        InteractionKind::Connector {
            question,
            connector_id,
            help_url,
            selected_action,
        } => {
            let mut lines = vec![
                Line::from(Span::styled(
                    truncate_one_line(&format!("{sub_prefix}{question}"), width),
                    Style::default().fg(FG_BRIGHT).add_modifier(Modifier::BOLD),
                )),
                Line::from(vec![
                    Span::styled("  Connector: ", Style::default().fg(TIDE_MUTED)),
                    Span::styled(
                        connector_id.clone(),
                        Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                    ),
                ]),
            ];
            if let Some(ref u) = help_url {
                lines.push(Line::from(Span::styled(
                    format!("  Docs: {u}"),
                    Style::default().fg(TIDE_MUTED),
                )));
            }
            lines.push(Line::default());
            let actions = [
                "[o/Enter] Connect in Browser (OAuth)",
                "[t] Paste access token",
                "[n/Esc] Skip",
            ];
            let mut bar = Vec::new();
            let mut bar_hits = Vec::new();
            let mut cx: u16 = 0;
            for (i, act) in actions.iter().enumerate() {
                let st = if i == *selected_action {
                    Style::default()
                        .fg(FG_ON_ACCENT)
                        .bg(TIDE_CYAN)
                        .add_modifier(Modifier::BOLD)
                } else {
                    Style::default().fg(FG_SECONDARY)
                };
                let txt = format!(" {act} ");
                let pw = UnicodeWidthStr::width(txt.as_str()) as u16;
                bar_hits.push((cx, pw, i));
                cx = cx.saturating_add(pw + 2);
                bar.push(Span::styled(txt, st));
                bar.push(Span::raw("  "));
            }
            if connector_id.to_lowercase().contains("github") {
                let gh_txt = "[g] Use local `gh` CLI";
                let pw = UnicodeWidthStr::width(gh_txt) as u16;
                bar_hits.push((cx, pw, 3));
                bar.push(Span::styled(gh_txt, Style::default().fg(TIDE_GREEN)));
            }
            let bar_row_idx = lines.len();
            lines.push(Line::from(bar));
            let bar_y = area.y.saturating_add(1 + bar_row_idx as u16);
            if bar_y < area.y.saturating_add(area.height.saturating_sub(1)) {
                let inner_x = area.x.saturating_add(1);
                let inner_end = area.x.saturating_add(area.width.saturating_sub(1));
                for (x_off, pw, act_i) in bar_hits {
                    let rx = inner_x.saturating_add(x_off);
                    register_click_region(
                        Rect {
                            x: rx,
                            y: bar_y,
                            width: pw.min(inner_end.saturating_sub(rx)),
                            height: 1,
                        },
                        ClickAction::InteractionConnectorAction(act_i),
                    );
                }
            }

            let block = Block::default()
                .title(Span::styled(
                    " Connector Authorization Required ",
                    Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                ))
                .borders(Borders::ALL)
                .border_type(BorderType::Rounded)
                .border_style(Style::default().fg(TIDE_CYAN))
                .style(Style::default().bg(TIDE_SURFACE));
            frame.render_widget(Paragraph::new(lines).block(block), area);
        }

        InteractionKind::PlanReview {
            revision,
            title,
            markdown,
            scroll_offset,
            selected_action,
        } => {
            let md_lines = render_markdown_lines(markdown, width);
            let body_h = area.height.saturating_sub(4) as usize;
            let max_scroll = md_lines.len().saturating_sub(body_h);
            let start = (*scroll_offset).min(max_scroll);
            let mut lines: Vec<Line<'static>> =
                md_lines.into_iter().skip(start).take(body_h).collect();
            while lines.len() < body_h {
                lines.push(Line::default());
            }

            let actions = [
                "[1/Enter] Approve & Build",
                "[e] Edit in $EDITOR",
                "[r] Request changes",
            ];
            let mut bar = Vec::new();
            let mut bar_hits = Vec::new();
            let mut cx: u16 = 0;
            for (i, act) in actions.iter().enumerate() {
                let st = if i == *selected_action {
                    Style::default()
                        .fg(FG_ON_ACCENT)
                        .bg(TIDE_CYAN)
                        .add_modifier(Modifier::BOLD)
                } else {
                    Style::default().fg(FG_SECONDARY)
                };
                let txt = format!(" {act} ");
                let pw = UnicodeWidthStr::width(txt.as_str()) as u16;
                bar_hits.push((cx, pw, i));
                cx = cx.saturating_add(pw + 2);
                bar.push(Span::styled(txt, st));
                bar.push(Span::raw("  "));
            }
            let bar_row_idx = lines.len();
            lines.push(Line::from(bar));
            let bar_y = area.y.saturating_add(1 + bar_row_idx as u16);
            if bar_y < area.y.saturating_add(area.height.saturating_sub(1)) {
                let inner_x = area.x.saturating_add(1);
                let inner_end = area.x.saturating_add(area.width.saturating_sub(1));
                for (x_off, pw, act_i) in bar_hits {
                    let rx = inner_x.saturating_add(x_off);
                    register_click_region(
                        Rect {
                            x: rx,
                            y: bar_y,
                            width: pw.min(inner_end.saturating_sub(rx)),
                            height: 1,
                        },
                        ClickAction::InteractionPlanAction(act_i),
                    );
                }
            }

            let block = Block::default()
                .title(Span::styled(
                    format!(" Plan v{revision} · {title} (Up/Down scroll) "),
                    Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                ))
                .borders(Borders::ALL)
                .border_type(BorderType::Rounded)
                .border_style(Style::default().fg(TIDE_CYAN))
                .style(Style::default().bg(TIDE_SURFACE));
            frame.render_widget(Paragraph::new(lines).block(block), area);
        }

        InteractionKind::ModeSwitch {
            from_mode,
            to_mode,
            timeout_ms,
        } => {
            let orb = TIDE_ORB_FRAMES[state.orb_tick % TIDE_ORB_FRAMES.len()];
            let secs_hint = timeout_ms
                .map(|ms| format!(" ({:.1}s)", ms as f64 / 1000.0))
                .unwrap_or_default();
            let lines = vec![Line::from(vec![
                Span::styled(format!(" {orb} "), Style::default().fg(TIDE_CYAN)),
                Span::styled(
                    format!("Switching mode {from_mode} -> {to_mode}{secs_hint}... "),
                    Style::default().fg(FG_BRIGHT).add_modifier(Modifier::BOLD),
                ),
                Span::styled("[Esc] Cancel", Style::default().fg(TIDE_MUTED)),
            ])];
            let h = 3.min(area.height);
            let banner_rect = Rect {
                x: area.x,
                y: area.y + area.height - h,
                width: area.width,
                height: h,
            };
            let block = Block::default()
                .borders(Borders::ALL)
                .border_type(BorderType::Rounded)
                .border_style(Style::default().fg(TIDE_CYAN))
                .style(Style::default().bg(TIDE_SURFACE));
            register_click_region(banner_rect, ClickAction::InteractionCancel);
            frame.render_widget(Paragraph::new(lines).block(block), banner_rect);
        }
    }
}

fn build_tab_strip_line(tabs: &[String], active_idx: usize, hint: &str) -> Line<'static> {
    let mut spans = vec![Span::raw("  ")];
    let mut hits = Vec::with_capacity(tabs.len());
    let mut cx: u16 = 2;
    for (idx, label) in tabs.iter().enumerate() {
        if idx > 0 {
            spans.push(Span::raw(" "));
            cx = cx.saturating_add(1);
        }
        let txt = format!(" {label} ");
        let w = UnicodeWidthStr::width(txt.as_str()) as u16;
        hits.push((cx, w, ClickAction::DrawerSelectTab(idx)));
        cx = cx.saturating_add(w);
        if idx == active_idx {
            spans.push(Span::styled(
                txt,
                Style::default()
                    .fg(FG_ON_ACCENT)
                    .bg(TIDE_CYAN)
                    .add_modifier(Modifier::BOLD),
            ));
        } else {
            spans.push(Span::styled(
                txt,
                Style::default()
                    .fg(Color::Rgb(160, 174, 192))
                    .bg(PILL_INACTIVE_BG),
            ));
        }
    }
    if !hint.is_empty() {
        spans.push(Span::styled(
            format!("  {hint}"),
            Style::default().fg(TIDE_MUTED),
        ));
    }
    let line = Line::from(spans);
    PENDING_DRAWER_SPANS.with(|p| p.borrow_mut().push((plain_line_key(&line), hits)));
    line
}

fn build_action_pills_with_offsets(
    prefix: &str,
    labels: &[String],
    active_idx: usize,
    danger_indices: &[usize],
) -> (Line<'static>, Vec<(u16, u16, usize)>) {
    let mut spans = vec![Span::styled(
        prefix.to_string(),
        Style::default().fg(TIDE_MUTED),
    )];
    let mut offsets = Vec::with_capacity(labels.len());
    let mut cx = UnicodeWidthStr::width(prefix) as u16;
    let clamped = active_idx.min(labels.len().saturating_sub(1));
    for (idx, label) in labels.iter().enumerate() {
        if idx > 0 {
            spans.push(Span::raw(" "));
            cx = cx.saturating_add(1);
        }
        let is_danger = danger_indices.contains(&idx);
        let txt = if idx == clamped {
            let bg = if is_danger { ERR_BORDER } else { TIDE_CYAN };
            let fg = if is_danger { FG_BRIGHT } else { FG_ON_ACCENT };
            let t = format!(" > {label} ");
            spans.push(Span::styled(
                t.clone(),
                Style::default().fg(fg).bg(bg).add_modifier(Modifier::BOLD),
            ));
            t
        } else {
            let fg = if is_danger {
                ERR_TITLE_FG
            } else {
                Color::Rgb(203, 213, 225)
            };
            let t = format!(" {label} ");
            spans.push(Span::styled(
                t.clone(),
                Style::default().fg(fg).bg(PILL_INACTIVE_BG),
            ));
            t
        };
        let w = UnicodeWidthStr::width(txt.as_str()) as u16;
        offsets.push((cx, w, idx));
        cx = cx.saturating_add(w);
    }
    (Line::from(spans), offsets)
}

fn build_action_pills_line(
    prefix: &str,
    labels: &[String],
    active_idx: usize,
    danger_indices: &[usize],
) -> Line<'static> {
    let (line, offsets) =
        build_action_pills_with_offsets(prefix, labels, active_idx, danger_indices);
    let hits = offsets
        .into_iter()
        .map(|(x, w, idx)| (x, w, ClickAction::DrawerActivateAction(idx)))
        .collect();
    PENDING_DRAWER_SPANS.with(|p| p.borrow_mut().push((plain_line_key(&line), hits)));
    line
}

fn build_inline_input_line(
    label: &str,
    value: &str,
    placeholder: &str,
    masked: bool,
    focused: bool,
    width: usize,
) -> Line<'static> {
    let label_col = format!("{label:<18}");
    let avail = width.saturating_sub(24).max(16);
    let shown = if value.is_empty() {
        if focused {
            format!("| {placeholder}")
        } else {
            placeholder.to_string()
        }
    } else if masked {
        let stars = "*".repeat(value.chars().count().min(avail.saturating_sub(2)));
        if focused {
            format!("{stars}|")
        } else {
            stars
        }
    } else if focused {
        format!("{value}|")
    } else {
        value.to_string()
    };
    let val_style = if value.is_empty() && !focused {
        Style::default().fg(TIDE_MUTED).bg(INPUT_BOX_BG)
    } else if focused {
        Style::default()
            .fg(FG_BRIGHT)
            .bg(INPUT_BOX_BG)
            .add_modifier(Modifier::BOLD)
    } else {
        Style::default()
            .fg(Color::Rgb(226, 232, 240))
            .bg(INPUT_BOX_BG)
    };
    let padded = format!(
        " {:<w$} ",
        truncate_one_line(&shown, avail.saturating_sub(2)),
        w = avail.saturating_sub(2)
    );
    Line::from(vec![
        Span::styled(
            if focused { "  > " } else { "    " },
            Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
        ),
        Span::styled(
            label_col,
            if focused {
                Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD)
            } else {
                Style::default().fg(TIDE_MUTED)
            },
        ),
        Span::styled(padded, val_style),
    ])
}

pub(crate) fn build_drawer_card_content(
    state: &AppState,
    editor: &ComposerEditor,
    drawer: &ActiveDrawer,
    width: usize,
    body_h: usize,
) -> (String, Vec<Line<'static>>) {
    let body_h = body_h.max(4);
    let orb = TIDE_ORB_FRAMES[state.orb_tick % TIDE_ORB_FRAMES.len()];

    match drawer {
        ActiveDrawer::ControlCenter { tab, selected } => {
            let tabs = vec![
                "1 Overview".to_string(),
                "2 Settings (/config)".to_string(),
                "3 Mode & Policy (/mode)".to_string(),
                "4 Shortcuts".to_string(),
            ];
            let mut rows = vec![
                build_tab_strip_line(&tabs, *tab, "(Tab / 1..4)"),
                Line::default(),
            ];

            match *tab {
                0 => {
                    let who = state
                        .user_label
                        .as_deref()
                        .or_else(|| {
                            state
                                .me
                                .as_ref()
                                .and_then(|m| m.user.as_ref())
                                .and_then(|u| {
                                    u.email
                                        .as_deref()
                                        .filter(|s| !s.is_empty())
                                        .or(u.name.as_deref().filter(|s| !s.is_empty()))
                                        .or(Some(u.id.as_str()))
                                })
                        })
                        .unwrap_or("local developer");
                    let linked_c = state.connectors.iter().filter(|c| c.is_connected()).count();
                    let mcp_cnt = state.mcp_servers.len();
                    rows.push(Line::from(vec![
                        Span::styled("  App: ", Style::default().fg(TIDE_MUTED)),
                        Span::styled(
                            format!("{} ({})", state.app_display_name(), state.agent),
                            Style::default().fg(FG_BRIGHT).add_modifier(Modifier::BOLD),
                        ),
                        Span::styled("  ·  Account: ", Style::default().fg(TIDE_MUTED)),
                        Span::styled(who.to_string(), Style::default().fg(TIDE_GREEN)),
                        Span::styled("  ·  MCP: ", Style::default().fg(TIDE_MUTED)),
                        Span::styled(
                            format!(
                                "{linked_c}/{} app + {mcp_cnt} servers",
                                state.connectors.len()
                            ),
                            Style::default().fg(TIDE_CYAN),
                        ),
                    ]));
                    rows.push(Line::default());

                    let actions = [
                        (
                            "Account & usage (/login)",
                            "The runtime this terminal talks to, usage and sign out",
                        ),
                        (
                            "Select LLM Model & Thinking Effort (/model)",
                            "Filter by family (Anthropic, OpenAI, Google, DeepSeek...) · Alt+M",
                        ),
                        (
                            "Mode & Tool Approval Policy (/mode)",
                            "Plan / Build / Review modes & session auto-approve",
                        ),
                        (
                            "MCP & Connectors Studio (/mcp)",
                            "App connectors, 19-preset MCP catalog, OAuth & JSON import · Ctrl+K",
                        ),
                        (
                            "Applications Launcher (/apps)",
                            "Switch active app.yaml, hot-reload, or install folder",
                        ),
                        (
                            "Sealed Application Secrets (/secrets)",
                            "Manage encrypted {{secret.NAME}} variables on active app",
                        ),
                        (
                            "Preferences & Toggles (/config)",
                            "Thinking effort, show work, step diffs, auto-approve",
                        ),
                    ];
                    let list_h = body_h.saturating_sub(4).max(3);
                    let skip = selected.saturating_sub(list_h.saturating_sub(2));
                    for (idx, (label, sub)) in actions.iter().enumerate().skip(skip).take(list_h) {
                        let is_sel = idx == *selected;
                        let st = if is_sel {
                            Style::default()
                                .fg(FG_BRIGHT)
                                .bg(ROW_SELECTED_BG)
                                .add_modifier(Modifier::BOLD)
                        } else {
                            Style::default().fg(FG_SECONDARY)
                        };
                        rows.push(Line::from(vec![
                            Span::styled(
                                if is_sel { "  > " } else { "    " },
                                Style::default().fg(TIDE_CYAN),
                            ),
                            Span::styled(format!("{:<42}", label), st),
                            Span::styled(
                                truncate_one_line(sub, width.saturating_sub(50)),
                                Style::default().fg(TIDE_MUTED),
                            ),
                        ]));
                    }
                }
                1 => {
                    let eff = if state.reasoning_effort.is_empty() {
                        "default"
                    } else {
                        state.reasoning_effort.as_str()
                    };
                    let mode_lbl = state
                        .active_mode_spec()
                        .and_then(|m| m.label)
                        .unwrap_or_else(|| {
                            if state.mode.is_empty() {
                                "Chat".into()
                            } else {
                                capitalize(&state.mode)
                            }
                        });
                    let settings = [
                        (
                            "Thinking / Reasoning Effort",
                            format!("< {eff} >"),
                            TIDE_CYAN,
                        ),
                        (
                            "Show Agent Work & Step Summary",
                            if state.show_work_enabled() {
                                "[ON]".into()
                            } else {
                                "[OFF]".into()
                            },
                            if state.show_work_enabled() {
                                TIDE_GREEN
                            } else {
                                TIDE_MUTED
                            },
                        ),
                        (
                            "Auto-Expand Step Outputs & Diffs",
                            if state.expand_steps {
                                "[ON]".into()
                            } else {
                                "[OFF]".into()
                            },
                            if state.expand_steps {
                                TIDE_GREEN
                            } else {
                                TIDE_MUTED
                            },
                        ),
                        (
                            "Session Auto-Approve Tool Calls",
                            if state.auto_approve_session {
                                "[ON]".into()
                            } else {
                                "[OFF]".into()
                            },
                            if state.auto_approve_session {
                                TIDE_AMBER
                            } else {
                                TIDE_MUTED
                            },
                        ),
                        (
                            "Active Agent Mode",
                            format!("< {mode_lbl} >"),
                            mode_accent(state),
                        ),
                        (
                            "Active LLM Model (Enter to browse)",
                            if state.model.trim().is_empty() {
                                "none ->".to_string()
                            } else {
                                format!("{} ->", state.model)
                            },
                            TIDE_CYAN,
                        ),
                    ];
                    for (idx, (label, val, val_color)) in settings.iter().enumerate() {
                        let is_sel = idx == *selected;
                        let st = if is_sel {
                            Style::default()
                                .fg(FG_BRIGHT)
                                .bg(ROW_SELECTED_BG)
                                .add_modifier(Modifier::BOLD)
                        } else {
                            Style::default().fg(FG_SECONDARY)
                        };
                        rows.push(Line::from(vec![
                            Span::styled(
                                if is_sel { "  > " } else { "    " },
                                Style::default().fg(TIDE_CYAN),
                            ),
                            Span::styled(format!("{:<38}", label), st),
                            Span::styled(
                                val.clone(),
                                Style::default().fg(*val_color).add_modifier(Modifier::BOLD),
                            ),
                        ]));
                    }
                }
                2 => {
                    let modes = state.available_modes();
                    if modes.is_empty() {
                        rows.push(Line::from(Span::styled(
                            "  This application runs in a single conversational mode.",
                            Style::default().fg(TIDE_MUTED),
                        )));
                    }
                    for (idx, m) in modes.iter().enumerate() {
                        let is_sel = idx == *selected;
                        let is_act = m.id.eq_ignore_ascii_case(&state.mode);
                        let radio = if is_act { "(o)" } else { "( )" };
                        let lbl = m.label.as_deref().unwrap_or(&m.id);
                        let desc = m.description.as_deref().unwrap_or("");
                        let st = if is_sel {
                            Style::default()
                                .fg(FG_BRIGHT)
                                .bg(ROW_SELECTED_BG)
                                .add_modifier(Modifier::BOLD)
                        } else if is_act {
                            Style::default().fg(TIDE_GREEN).add_modifier(Modifier::BOLD)
                        } else {
                            Style::default().fg(FG_SECONDARY)
                        };
                        rows.push(Line::from(vec![
                            Span::styled(
                                if is_sel { "  > " } else { "    " },
                                Style::default().fg(TIDE_CYAN),
                            ),
                            Span::styled(format!("{radio} {:<12}", lbl), st),
                            Span::styled(
                                truncate_one_line(desc, width.saturating_sub(24)),
                                Style::default().fg(TIDE_MUTED),
                            ),
                        ]));
                    }
                    let policy_idx = modes.len();
                    let is_sel = *selected == policy_idx;
                    rows.push(Line::default());
                    rows.push(Line::from(vec![
                        Span::styled(
                            if is_sel { "  > " } else { "    " },
                            Style::default().fg(TIDE_CYAN),
                        ),
                        Span::styled(
                            format!(
                                "{} Auto-approve all tool calls in this session",
                                if state.auto_approve_session {
                                    "[x]"
                                } else {
                                    "[ ]"
                                }
                            ),
                            if is_sel {
                                Style::default()
                                    .fg(FG_BRIGHT)
                                    .bg(ROW_SELECTED_BG)
                                    .add_modifier(Modifier::BOLD)
                            } else {
                                Style::default().fg(FG_SECONDARY)
                            },
                        ),
                    ]));

                    rows.push(Line::default());
                    rows.push(Line::from(Span::styled(
                        "  GRANULAR PROJECT ALLOWLIST (.tide/permissions.json - Enter/Space to revoke)",
                        Style::default().fg(TIDE_MUTED).add_modifier(Modifier::BOLD),
                    )));
                    if state.permission_rules.is_empty() {
                        rows.push(Line::from(Span::styled(
                            "    No persistent tool rules saved yet (choose `[p] Always ...` on any tool prompt).",
                            Style::default().fg(TIDE_MUTED),
                        )));
                    } else {
                        let base_idx = modes.len() + 1;
                        for (ri, rule) in state
                            .permission_rules
                            .iter()
                            .enumerate()
                            .take(body_h.saturating_sub(rows.len()))
                        {
                            let r_sel = *selected == base_idx + ri;
                            let st = if r_sel {
                                Style::default()
                                    .fg(FG_BRIGHT)
                                    .bg(ROW_SELECTED_BG)
                                    .add_modifier(Modifier::BOLD)
                            } else {
                                Style::default().fg(TIDE_GREEN)
                            };
                            rows.push(Line::from(vec![
                                Span::styled(
                                    if r_sel { "  > " } else { "    " },
                                    Style::default().fg(TIDE_CYAN),
                                ),
                                Span::styled(format!("allow  {:<32}", rule.pattern), st),
                                Span::styled(
                                    format!("[{}]", rule.scope),
                                    Style::default().fg(TIDE_MUTED),
                                ),
                            ]));
                        }
                    }
                }
                _ => {
                    let keys = [
                        (
                            "/              ",
                            "Categorized Command Menu with inline ghost text",
                        ),
                        ("Ctrl+K         ", "4-tab MCP & Connectors Studio (/mcp)"),
                        (
                            "Alt+M / Shift+Tab",
                            "Model Studio (/model) · Cycle agent mode (/mode)",
                        ),
                        (
                            "Alt+C / Alt+V  ",
                            "Copy clean code block (/copy) · Paste clipboard PNG",
                        ),
                        (
                            "Alt+D / Alt+E  ",
                            "Live mic voice dictation (/voice) · Edit prompt in $EDITOR",
                        ),
                        (
                            "Ctrl+R / Esc Esc",
                            "Fuzzy prompt history search · Double-Esc rewind turn",
                        ),
                        (
                            "Ctrl+P / Ctrl+S",
                            "Workspace file finder (/files) · Sessions Studio (/sessions)",
                        ),
                        (
                            "# <rule> / /init",
                            "Instant AGENTS.md rule append · Generate AGENTS.md guide",
                        ),
                        (
                            "@git:diff / !cmd",
                            "Smart @git:diff/@tree mentions · Zero-token local shell",
                        ),
                    ];
                    for (k, d) in keys.into_iter().take(body_h.saturating_sub(2)) {
                        rows.push(Line::from(vec![
                            Span::styled(format!("  {k}  "), Style::default().fg(TIDE_CYAN)),
                            Span::styled(d, Style::default().fg(FG_SECONDARY)),
                        ]));
                    }
                }
            }
            (
                " Control Center · Ctrl+G (Tab/1..4 switch tab · Up/Down · Enter/Space · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Account {
            selected_action,
            inline_form,
        } => {
            let mut rows = Vec::new();
            let who = state
                .user_label
                .as_deref()
                .or_else(|| {
                    state
                        .me
                        .as_ref()
                        .and_then(|m| m.user.as_ref())
                        .and_then(|u| {
                            u.email
                                .as_deref()
                                .filter(|s| !s.is_empty())
                                .or(u.name.as_deref().filter(|s| !s.is_empty()))
                                .or(Some(u.id.as_str()))
                        })
                })
                .unwrap_or("Not signed in (local guest)");
            let is_signed_in = state.user_label.is_some()
                || state.me.as_ref().and_then(|m| m.user.as_ref()).is_some();
            let plan_lbl = state
                .user_usage
                .as_ref()
                .and_then(|u| u.plan_name.as_deref().or(u.plan.as_deref()))
                .unwrap_or("-");

            rows.push(Line::from(vec![
                Span::styled("  Account: ", Style::default().fg(TIDE_MUTED)),
                Span::styled(
                    who.to_string(),
                    Style::default()
                        .fg(if is_signed_in { TIDE_GREEN } else { TIDE_AMBER })
                        .add_modifier(Modifier::BOLD),
                ),
                Span::styled("   Plan: ", Style::default().fg(TIDE_MUTED)),
                Span::styled(
                    plan_lbl.to_string(),
                    Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                ),
                Span::styled("   Runtime: ", Style::default().fg(TIDE_MUTED)),
                Span::styled(state.base_url.clone(), Style::default().fg(FG_SECONDARY)),
            ]));

            if let Some(ref su) = state.session_usage {
                rows.push(Line::from(vec![
                    Span::styled("  Session: ", Style::default().fg(TIDE_MUTED)),
                    Span::styled(
                        format!(
                            "in {} · out {} · cache {} · reasoning {}",
                            format_tokens(su.input_tokens),
                            format_tokens(su.output_tokens),
                            format_tokens(su.cache_read_tokens),
                            format_tokens(su.reasoning_tokens)
                        ),
                        Style::default().fg(Color::Rgb(203, 213, 225)),
                    ),
                ]));
            }

            if let Some(ref u) = state.user_usage {
                for line in u.usage.iter().take(2) {
                    let pct = line
                        .limit
                        .filter(|&l| l > 0)
                        .map(|l| ((line.used * 100) / l).min(100))
                        .unwrap_or(0);
                    let bar_w = 18usize;
                    let filled = ((pct as usize) * bar_w) / 100;
                    let lim_s = line
                        .limit
                        .map(format_tokens)
                        .unwrap_or_else(|| "unlimited".into());
                    rows.push(Line::from(vec![
                        Span::styled(
                            format!("  {:<14} ", truncate_one_line(&line.counter, 14)),
                            Style::default().fg(TIDE_MUTED),
                        ),
                        Span::styled(
                            "█".repeat(filled),
                            Style::default().fg(context_pressure_color(pct)),
                        ),
                        Span::styled(
                            "░".repeat(bar_w.saturating_sub(filled)),
                            Style::default().fg(FG_DIM),
                        ),
                        Span::styled(
                            format!("  {} / {lim_s} ({})", format_tokens(line.used), line.period),
                            Style::default().fg(FG_BRIGHT),
                        ),
                    ]));
                }
            }
            rows.push(Line::default());

            if let Some(form) = inline_form {
                match form {
                    AccountInlineForm::CustomEndpoint {
                        focused_field,
                        base_url,
                        masked_token,
                    } => {
                        rows.push(Line::from(Span::styled(
                            "  CONNECT A TIDERT RUNTIME (Tab switch field · Enter save · Esc back)",
                            Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                        )));
                        rows.push(build_inline_input_line(
                            "Runtime Base URL",
                            base_url,
                            "http://127.0.0.1:8000",
                            false,
                            *focused_field == 0,
                            width,
                        ));
                        rows.push(build_inline_input_line(
                            "Bearer / eut Token",
                            masked_token,
                            "Optional bearer token or project key",
                            true,
                            *focused_field == 1,
                            width,
                        ));
                    }
                }
            } else {
                let actions = [
                    (
                        "Connect a TideRT runtime...",
                        "Point CLI to a self-hosted or remote TideRT /v1 server",
                    ),
                    (
                        "Refresh Profile & Quota Usage",
                        "Reload /v1/me and live token counters",
                    ),
                    ("Sign Out", "Forget the token saved for this runtime"),
                ];
                let list_h = body_h.saturating_sub(rows.len()).max(2);
                let skip = selected_action.saturating_sub(list_h.saturating_sub(2));
                for (idx, (lbl, desc)) in actions.iter().enumerate().skip(skip).take(list_h) {
                    let is_sel = idx == *selected_action;
                    let fg = if idx == actions.len() - 1 && !is_sel {
                        ERR_TITLE_FG
                    } else if is_sel {
                        FG_BRIGHT
                    } else {
                        FG_SECONDARY
                    };
                    let st = if is_sel {
                        Style::default()
                            .fg(fg)
                            .bg(ROW_SELECTED_BG)
                            .add_modifier(Modifier::BOLD)
                    } else {
                        Style::default().fg(fg)
                    };
                    rows.push(Line::from(vec![
                        Span::styled(
                            if is_sel { "  > " } else { "    " },
                            Style::default().fg(TIDE_CYAN),
                        ),
                        Span::styled(format!("{:<45}", lbl), st),
                        Span::styled(
                            truncate_one_line(desc, width.saturating_sub(52)),
                            Style::default().fg(TIDE_MUTED),
                        ),
                    ]));
                }
            }

            (
                " Account & usage · /login (Up/Down · Enter select · r refresh · Esc) ".to_string(),
                rows,
            )
        }

        ActiveDrawer::Apps {
            selected,
            action_idx,
            install_path_input,
        } => {
            let mut rows = Vec::new();
            let pills = vec![
                "Switch App".to_string(),
                "Hot-Reload YAML (r)".to_string(),
                "App Secrets (s)".to_string(),
                "+ Install Folder (i)".to_string(),
            ];
            rows.push(build_action_pills_line(
                "  Actions: ",
                &pills,
                *action_idx,
                &[],
            ));
            rows.push(Line::default());

            if let Some(path_buf) = install_path_input {
                rows.push(Line::from(Span::styled(
                    "  INSTALL LOCAL APP.YAML FOLDER OR FILE",
                    Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                )));
                rows.push(build_inline_input_line(
                    "App Folder / Path",
                    path_buf,
                    "./my-agent or /path/to/app.yaml (Enter install · Esc cancel)",
                    false,
                    true,
                    width,
                ));
            } else if state.available_agents.is_empty() {
                rows.push(Line::from(Span::styled(
                    "  No /v1 applications discovered on runtime.",
                    Style::default().fg(TIDE_MUTED),
                )));
            } else {
                let list_h = body_h.saturating_sub(3).max(2);
                let skip = selected.saturating_sub(list_h.saturating_sub(2));
                for (i, app) in state
                    .available_agents
                    .iter()
                    .enumerate()
                    .skip(skip)
                    .take(list_h)
                {
                    let is_sel = i == *selected;
                    let is_cur = app.id == state.agent;
                    let cat = app.category.as_deref().unwrap_or("app");
                    let st = if is_sel {
                        Style::default()
                            .fg(FG_BRIGHT)
                            .bg(ROW_SELECTED_BG)
                            .add_modifier(Modifier::BOLD)
                    } else {
                        Style::default().fg(FG_SECONDARY)
                    };
                    rows.push(Line::from(vec![
                        Span::styled(
                            if is_sel { "  > " } else { "    " },
                            Style::default().fg(TIDE_CYAN),
                        ),
                        Span::styled(format!("{:<22}", truncate_one_line(&app.name, 20)), st),
                        Span::styled(format!(" [{cat}] "), Style::default().fg(TIDE_CYAN)),
                        if is_cur {
                            Span::styled(
                                "[ACTIVE] ",
                                Style::default().fg(TIDE_GREEN).add_modifier(Modifier::BOLD),
                            )
                        } else {
                            Span::raw("")
                        },
                        Span::styled(
                            truncate_one_line(
                                app.description.as_deref().unwrap_or(""),
                                width.saturating_sub(46),
                            ),
                            Style::default().fg(TIDE_MUTED),
                        ),
                    ]));
                }
            }
            (
                " Applications Studio · /apps (Up/Down app · Left/Right action · Enter · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Secrets { selected, editing } => {
            let mut rows = Vec::new();
            rows.push(Line::from(vec![
                Span::styled("  Active App: ", Style::default().fg(TIDE_MUTED)),
                Span::styled(
                    format!("{} ({})", state.app_display_name(), state.agent),
                    Style::default().fg(FG_BRIGHT).add_modifier(Modifier::BOLD),
                ),
                Span::styled(
                    "  ·  Encrypted runtime secrets referenced via {{secret.NAME}}",
                    Style::default().fg(TIDE_MUTED),
                ),
            ]));
            rows.push(Line::default());

            if let Some((field, k_name, v_val)) = editing {
                rows.push(Line::from(Span::styled(
                    "  SET SEALED APPLICATION SECRET (Tab switch field · Enter save & reload · Esc back)",
                    Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                )));
                rows.push(build_inline_input_line(
                    "Secret Name",
                    k_name,
                    "OPENAI_API_KEY / DATABASE_URL / STRIPE_SECRET_KEY",
                    false,
                    *field == 0,
                    width,
                ));
                rows.push(build_inline_input_line(
                    "Secret Value",
                    v_val,
                    "Paste secret value (sealed at rest by daemon)",
                    true,
                    *field == 1,
                    width,
                ));
            } else if state.app_secrets.is_empty() {
                rows.push(Line::from(Span::styled(
                    "  No sealed secrets configured for this app yet. Press Enter or 'n' to add one.",
                    Style::default().fg(TIDE_MUTED),
                )));
            } else {
                let keys: Vec<(&String, &String)> = state.app_secrets.iter().collect();
                let list_h = body_h.saturating_sub(2).max(2);
                let skip = selected.saturating_sub(list_h.saturating_sub(2));
                for (i, (k, masked_preview)) in keys.iter().enumerate().skip(skip).take(list_h) {
                    let is_sel = i == *selected;
                    let st = if is_sel {
                        Style::default()
                            .fg(FG_BRIGHT)
                            .bg(ROW_SELECTED_BG)
                            .add_modifier(Modifier::BOLD)
                    } else {
                        Style::default().fg(FG_SECONDARY)
                    };
                    let preview = if masked_preview.is_empty() {
                        "********"
                    } else {
                        masked_preview.as_str()
                    };
                    rows.push(Line::from(vec![
                        Span::styled(
                            if is_sel { "  > " } else { "    " },
                            Style::default().fg(TIDE_CYAN),
                        ),
                        Span::styled(format!("{:<28}", truncate_one_line(k, 26)), st),
                        Span::styled(
                            format!(" {{{{secret.{k}}}}} "),
                            Style::default().fg(TIDE_CYAN),
                        ),
                        Span::styled(
                            format!("  [SEALED: {preview}]"),
                            Style::default().fg(TIDE_GREEN),
                        ),
                    ]));
                }
            }

            (
                " Sealed Secrets · /secrets (n new · Enter/e update value · d delete · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Models {
            selected,
            provider_tab,
            query,
        } => {
            let filtered = filtered_model_list_by_tab(state, *provider_tab, query);
            let tabs: Vec<String> = MODEL_PROVIDER_TABS
                .iter()
                .map(|s| (*s).to_string())
                .collect();
            let eff = if state.reasoning_effort.is_empty() {
                "default"
            } else {
                state.reasoning_effort.as_str()
            };

            let mut rows = vec![
                build_tab_strip_line(&tabs, *provider_tab, "(Tab family)"),
                Line::from(vec![
                    Span::styled("  Search: ", Style::default().fg(TIDE_CYAN)),
                    Span::styled(
                        format!(
                            "{:<28}",
                            if query.is_empty() {
                                "type to filter models...".to_string()
                            } else {
                                format!("{query}|")
                            }
                        ),
                        if query.is_empty() {
                            Style::default().fg(TIDE_MUTED)
                        } else {
                            Style::default().fg(FG_BRIGHT).add_modifier(Modifier::BOLD)
                        },
                    ),
                    Span::styled("  Thinking (Left/Right): ", Style::default().fg(TIDE_MUTED)),
                    Span::styled(
                        format!("< {eff} >"),
                        Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                    ),
                ]),
            ];

            let list_h = body_h.saturating_sub(2).max(1);
            let skip = selected.saturating_sub(list_h.saturating_sub(2));
            if filtered.is_empty() {
                let empty_msg = if state.gateway_models.is_empty() && query.is_empty() {
                    "  No models configured on the gateway yet. Add one in the tide dev dashboard."
                } else {
                    "  No matching models in this tab. Press Tab or Backspace."
                };
                rows.push(Line::from(Span::styled(
                    empty_msg,
                    Style::default().fg(TIDE_MUTED),
                )));
            } else {
                for (i, (id, source_tag)) in filtered.iter().enumerate().skip(skip).take(list_h) {
                    let is_sel = i == *selected;
                    let is_active = id == &state.model;
                    let st = if is_sel {
                        Style::default()
                            .fg(FG_BRIGHT)
                            .bg(ROW_SELECTED_BG)
                            .add_modifier(Modifier::BOLD)
                    } else if is_active {
                        Style::default().fg(TIDE_GREEN).add_modifier(Modifier::BOLD)
                    } else {
                        Style::default().fg(FG_SECONDARY)
                    };
                    rows.push(Line::from(vec![
                        Span::styled(
                            if is_sel { "  > " } else { "    " },
                            Style::default().fg(TIDE_CYAN),
                        ),
                        Span::styled(format!("{:<38}", truncate_one_line(id, 37)), st),
                        Span::styled(format!(" [{source_tag}]"), Style::default().fg(TIDE_MUTED)),
                        if is_active {
                            Span::styled(
                                "  [ACTIVE]",
                                Style::default().fg(TIDE_GREEN).add_modifier(Modifier::BOLD),
                            )
                        } else {
                            Span::raw("")
                        },
                    ]));
                }
            }
            let pos_label = if filtered.is_empty() {
                "0/0".to_string()
            } else {
                format!("{}/{}", selected + 1, filtered.len())
            };
            (
                format!(
                    " Model Studio · Alt+M ({pos_label} · Tab family · Left/Right thinking · Enter · Esc) "
                ),
                rows,
            )
        }

        ActiveDrawer::Sessions {
            selected,
            searching,
            action_menu_open,
            action_idx,
            confirm_delete,
            inline_rename,
        } => {
            let (running, unread, idle) = state.grouped_conversations();
            let mut rows = Vec::new();

            let pills = vec![
                "Resume".to_string(),
                "Rename (r)".to_string(),
                "Fork (f)".to_string(),
                "Export .md (e)".to_string(),
                "Unread (u)".to_string(),
                if *confirm_delete {
                    "Confirm Delete!".to_string()
                } else {
                    "Delete (d)".to_string()
                },
                "+ New (n)".to_string(),
            ];
            let active_pill = if *action_menu_open { *action_idx } else { 0 };
            rows.push(build_action_pills_line(
                "  Actions: ",
                &pills,
                active_pill,
                &[5],
            ));

            if let Some(rename_buf) = inline_rename {
                rows.push(build_inline_input_line(
                    "Rename Session",
                    rename_buf,
                    "New conversation title (Enter save · Esc cancel)",
                    false,
                    true,
                    width,
                ));
            } else if *searching || !state.sessions_filter_query.is_empty() {
                rows.push(Line::from(vec![
                    Span::styled("  Search: ", Style::default().fg(TIDE_CYAN)),
                    Span::styled(
                        format!(
                            "{}{}",
                            state.sessions_filter_query,
                            if *searching { "|" } else { "" }
                        ),
                        Style::default().fg(FG_BRIGHT),
                    ),
                ]));
            }

            let header_rows = rows.len();
            let mut list_rows = Vec::new();
            let mut selected_visual_row = 0usize;
            let mut flat_idx = 0usize;

            let mut push_section =
                |label: &str,
                 items: &[&TideConversationListItem],
                 kind: &str,
                 out: &mut Vec<Line<'static>>| {
                    if items.is_empty() {
                        return;
                    }
                    out.push(Line::from(Span::styled(
                        format!("  {label}"),
                        Style::default().fg(TIDE_MUTED).add_modifier(Modifier::BOLD),
                    )));
                    for item in items {
                        let is_sel = flat_idx == *selected;
                        if is_sel {
                            selected_visual_row = out.len();
                        }
                        flat_idx += 1;
                        let is_current = state.conversation_id.as_deref() == Some(item.id.as_str());
                        let (indicator, ind_color) = match kind {
                            "running" => (orb, TIDE_CYAN),
                            "unread" => ("*", TIDE_BLUE),
                            _ if is_current => (">", TIDE_GREEN),
                            _ => (" ", FG_DIM),
                        };
                        let rel = format_relative_timestamp(item.updated_at.as_deref());
                        let label_txt = if item.title.trim().is_empty() {
                            "Untitled session"
                        } else {
                            item.title.as_str()
                        };
                        let row_style = if is_sel {
                            Style::default()
                                .fg(FG_BRIGHT)
                                .bg(ROW_SELECTED_BG)
                                .add_modifier(Modifier::BOLD)
                        } else {
                            Style::default().fg(FG_SECONDARY)
                        };
                        out.push(Line::from(vec![
                            Span::styled(format!("  {indicator} "), Style::default().fg(ind_color)),
                            Span::styled(
                                truncate_one_line(label_txt, width.saturating_sub(18)),
                                row_style,
                            ),
                            Span::styled(
                                if rel.is_empty() {
                                    String::new()
                                } else {
                                    format!("  {rel}")
                                },
                                Style::default().fg(TIDE_MUTED),
                            ),
                        ]));
                    }
                };

            push_section("RUNNING", &running, "running", &mut list_rows);
            push_section("UNREAD", &unread, "unread", &mut list_rows);
            push_section("IDLE", &idle, "idle", &mut list_rows);

            if state.conversations_next_cursor.is_some() {
                list_rows.push(Line::from(Span::styled(
                    "  [m] Load older conversations...",
                    Style::default().fg(TIDE_CYAN),
                )));
            }
            if flat_idx == 0 {
                list_rows.push(Line::from(Span::styled(
                    "  No matching conversations.",
                    Style::default().fg(TIDE_MUTED),
                )));
            }

            let avail_h = body_h.saturating_sub(header_rows).max(1);
            let skip = selected_visual_row.saturating_sub(avail_h.saturating_sub(2));
            rows.extend(list_rows.into_iter().skip(skip).take(avail_h));

            (
                " Sessions · Ctrl+S (Up/Down · Left/Right action · / search · Enter · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Files {
            selected,
            searching,
            purpose,
            multi_selected,
            viewing_file,
            custom_path_input,
        } => {
            if let Some((path, content, scroll)) = viewing_file {
                let mut rows = Vec::new();
                for (idx, line) in content.lines().enumerate().skip(*scroll).take(body_h) {
                    rows.push(Line::from(vec![
                        Span::styled(format!("{:>4} │ ", idx + 1), Style::default().fg(FG_DIM)),
                        Span::styled(
                            truncate_one_line(line, width.saturating_sub(8)),
                            Style::default().fg(FG_BRIGHT),
                        ),
                    ]));
                }
                if rows.is_empty() {
                    rows.push(Line::from(Span::styled(
                        "  (empty file)",
                        Style::default().fg(TIDE_MUTED),
                    )));
                }
                (
                    format!(
                        " {path} (Up/Down scroll · e edit in $EDITOR · i @mention · a attach · Esc back) "
                    ),
                    rows,
                )
            } else {
                let filtered = filtered_files_for_purpose(state, purpose);
                let mut rows = Vec::new();

                if let Some(custom_buf) = custom_path_input {
                    rows.push(build_inline_input_line(
                        "Custom File Path",
                        custom_buf,
                        "/path/to/file or relative/path (Enter confirm · Esc back to picker)",
                        false,
                        true,
                        width,
                    ));
                } else {
                    let right_hint = match purpose {
                        FilesDrawerPurpose::Browse => {
                            "Enter preview · i @mention · a attach".to_string()
                        }
                        FilesDrawerPurpose::Attach => format!(
                            "Space toggle [{}] · Enter attach · Tab custom path",
                            multi_selected.len()
                        ),
                        FilesDrawerPurpose::Transcribe => {
                            "Audio files prioritized · Enter transcribe · Tab custom path"
                                .to_string()
                        }
                        FilesDrawerPurpose::IngestKb { kb_id } => {
                            format!("Target KB: {kb_id} · Enter ingest · Tab custom path")
                        }
                    };
                    rows.push(Line::from(vec![
                        Span::styled("  Filter: ", Style::default().fg(TIDE_CYAN)),
                        Span::styled(
                            format!(
                                "{:<24}",
                                if state.files_filter_query.is_empty() {
                                    if *searching {
                                        "|".to_string()
                                    } else {
                                        "type to filter...".to_string()
                                    }
                                } else if *searching {
                                    format!("{}|", state.files_filter_query)
                                } else {
                                    state.files_filter_query.clone()
                                }
                            ),
                            if state.files_filter_query.is_empty() && !*searching {
                                Style::default().fg(TIDE_MUTED)
                            } else {
                                Style::default().fg(FG_BRIGHT)
                            },
                        ),
                        Span::styled(format!("  {right_hint}"), Style::default().fg(TIDE_MUTED)),
                    ]));
                }

                let list_h = body_h.saturating_sub(rows.len()).max(1);
                let skip = selected.saturating_sub(list_h.saturating_sub(2));
                for (i, p) in filtered.iter().enumerate().skip(skip).take(list_h) {
                    let is_sel = i == *selected;
                    let st = if is_sel {
                        Style::default()
                            .fg(FG_BRIGHT)
                            .bg(ROW_SELECTED_BG)
                            .add_modifier(Modifier::BOLD)
                    } else {
                        Style::default().fg(FG_SECONDARY)
                    };
                    let check_prefix = if matches!(purpose, FilesDrawerPurpose::Attach) {
                        if multi_selected.contains(p) {
                            "[x] "
                        } else {
                            "[ ] "
                        }
                    } else {
                        ""
                    };
                    let lower = p.to_lowercase();
                    let is_audio = lower.ends_with(".wav")
                        || lower.ends_with(".mp3")
                        || lower.ends_with(".m4a")
                        || lower.ends_with(".ogg")
                        || lower.ends_with(".flac")
                        || lower.ends_with(".webm");
                    rows.push(Line::from(vec![
                        Span::styled(
                            if is_sel { "  > " } else { "    " },
                            Style::default().fg(TIDE_CYAN),
                        ),
                        if !check_prefix.is_empty() {
                            Span::styled(
                                check_prefix,
                                Style::default().fg(if multi_selected.contains(p) {
                                    TIDE_GREEN
                                } else {
                                    TIDE_MUTED
                                }),
                            )
                        } else {
                            Span::raw("")
                        },
                        Span::styled(p.clone(), st),
                        if is_audio && matches!(purpose, FilesDrawerPurpose::Transcribe) {
                            Span::styled("  [audio]", Style::default().fg(TIDE_GREEN))
                        } else {
                            Span::raw("")
                        },
                    ]));
                }
                if filtered.is_empty() {
                    rows.push(Line::from(Span::styled(
                        "  No matching workspace files (press Tab to enter any path on disk).",
                        Style::default().fg(TIDE_MUTED),
                    )));
                }
                let drawer_title = match purpose {
                    FilesDrawerPurpose::Browse => {
                        " Workspace Files · Ctrl+P (Enter view · i @mention · a attach · Esc) "
                            .to_string()
                    }
                    FilesDrawerPurpose::Attach => {
                        " Attach Files · /attach (Space multi-select · Enter upload · Tab path · Esc) "
                            .to_string()
                    }
                    FilesDrawerPurpose::Transcribe => {
                        " Transcribe Audio · /transcribe (Enter transcribe · Tab custom path · Esc) "
                            .to_string()
                    }
                    FilesDrawerPurpose::IngestKb { kb_id } => format!(
                        " Ingest File into KB `{kb_id}` (Enter ingest · Tab custom path · Esc) "
                    ),
                };
                (drawer_title, rows)
            }
        }

        ActiveDrawer::Workdir {
            current_dir,
            parent_dir,
            entries,
            selected,
        } => {
            let parent_hint = parent_dir
                .as_deref()
                .map(|p| format!("  (Backspace -> {})", abbreviate_workdir(p)))
                .unwrap_or_default();
            let mut rows = vec![Line::from(vec![
                Span::styled("  Current: ", Style::default().fg(TIDE_MUTED)),
                Span::styled(
                    abbreviate_workdir(current_dir),
                    Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                ),
                Span::styled(parent_hint, Style::default().fg(TIDE_MUTED)),
            ])];
            let list_h = body_h.saturating_sub(1).max(1);
            let skip = selected.saturating_sub(list_h.saturating_sub(2));
            for (i, row) in entries.iter().enumerate().skip(skip).take(list_h) {
                let is_sel = i == *selected;
                let st = if is_sel {
                    Style::default()
                        .fg(FG_BRIGHT)
                        .bg(ROW_SELECTED_BG)
                        .add_modifier(Modifier::BOLD)
                } else {
                    Style::default().fg(FG_SECONDARY)
                };
                rows.push(Line::from(vec![
                    Span::styled(
                        if is_sel { "  > " } else { "    " },
                        Style::default().fg(TIDE_CYAN),
                    ),
                    Span::styled(format!("{}/", row.name), st),
                    if row.is_git_repo {
                        Span::styled("  [git]", Style::default().fg(TIDE_CYAN))
                    } else {
                        Span::raw("")
                    },
                ]));
            }
            (
                " Switch Workspace Directory · /cd (Enter browse · s select highlighted · . select current · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Rewind {
            selected,
            action_idx,
        } => {
            let mut rows = Vec::new();
            let pills = vec![
                "Rewind & Edit Prompt".to_string(),
                "Fork Clean Branch Here".to_string(),
            ];
            rows.push(build_action_pills_line(
                "  Mode: ",
                &pills,
                *action_idx,
                &[],
            ));
            rows.push(Line::default());

            if state.turns.is_empty() {
                rows.push(Line::from(Span::styled(
                    "  No turns in this session to rewind.",
                    Style::default().fg(TIDE_MUTED),
                )));
            } else {
                let list_h = body_h.saturating_sub(2).max(1);
                let skip = selected.saturating_sub(list_h.saturating_sub(2));
                for (i, t) in state.turns.iter().enumerate().skip(skip).take(list_h) {
                    let is_sel = i == *selected;
                    let prompt = t.user_prompt.as_deref().unwrap_or("(continuation)");
                    let (files_cnt, add, del) = t.edited_file_stats();
                    let stat = if files_cnt > 0 {
                        format!("  [{files_cnt}f +{add} -{del}]")
                    } else {
                        String::new()
                    };
                    let st = if is_sel {
                        Style::default()
                            .fg(FG_BRIGHT)
                            .bg(ROW_SELECTED_BG)
                            .add_modifier(Modifier::BOLD)
                    } else {
                        Style::default().fg(FG_SECONDARY)
                    };
                    rows.push(Line::from(vec![
                        Span::styled(
                            format!("  {} #{:<2} ", if is_sel { ">" } else { " " }, i + 1),
                            Style::default().fg(TIDE_CYAN),
                        ),
                        Span::styled(
                            truncate_one_line(prompt, width.saturating_sub(16 + stat.len())),
                            st,
                        ),
                        Span::styled(stat, Style::default().fg(TIDE_MUTED)),
                    ]));
                }
            }
            (
                " Rewind & Fork · Alt+R (Up/Down turn · Left/Right mode · Enter · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Queue {
            selected,
            action_idx,
        } => {
            let mut rows = Vec::new();
            let pills = vec![
                "Inject Now (i)".to_string(),
                "Edit in Composer (e)".to_string(),
                "Remove (d)".to_string(),
            ];
            rows.push(build_action_pills_line(
                "  Actions: ",
                &pills,
                *action_idx,
                &[2],
            ));
            rows.push(Line::default());

            if state.queue.is_empty() {
                rows.push(Line::from(Span::styled(
                    "  Mid-turn message queue is empty.",
                    Style::default().fg(TIDE_MUTED),
                )));
            } else {
                for (i, q) in state
                    .queue
                    .iter()
                    .enumerate()
                    .take(body_h.saturating_sub(2))
                {
                    let is_sel = i == *selected;
                    let st = if is_sel {
                        Style::default()
                            .fg(FG_BRIGHT)
                            .bg(ROW_SELECTED_BG)
                            .add_modifier(Modifier::BOLD)
                    } else {
                        Style::default().fg(FG_SECONDARY)
                    };
                    rows.push(Line::from(vec![
                        Span::styled(
                            format!("  {} {}. ", if is_sel { ">" } else { " " }, i + 1),
                            Style::default().fg(TIDE_CYAN),
                        ),
                        Span::styled(truncate_one_line(&q.message, width.saturating_sub(10)), st),
                    ]));
                }
            }
            (
                " Mid-Turn Queue · /queue (Up/Down · Left/Right action · Enter · Esc) ".to_string(),
                rows,
            )
        }

        ActiveDrawer::Background {
            selected,
            viewing_subagent,
        } => {
            if let Some((run_lbl, _, msgs, scroll)) = viewing_subagent {
                let mut rows = Vec::new();
                for m in msgs {
                    let role_color = if m.role == "user" {
                        TIDE_CYAN
                    } else {
                        TIDE_GREEN
                    };
                    rows.push(Line::from(Span::styled(
                        format!("  [{}]", m.role.to_uppercase()),
                        Style::default().fg(role_color).add_modifier(Modifier::BOLD),
                    )));
                    if !m.content.trim().is_empty() {
                        rows.extend(render_markdown_lines(&m.content, width));
                    }
                    for p in &m.parts {
                        if p.get("type").and_then(|v| v.as_str()) == Some("tool") {
                            let tname = p
                                .get("name")
                                .or_else(|| p.get("tool"))
                                .and_then(|v| v.as_str())
                                .unwrap_or("tool");
                            rows.push(Line::from(Span::styled(
                                format!("    + tool: {tname}"),
                                Style::default().fg(TIDE_MUTED),
                            )));
                        }
                    }
                }
                if rows.is_empty() {
                    rows.push(Line::from(Span::styled(
                        "  (no messages emitted by sub-agent yet)",
                        Style::default().fg(TIDE_MUTED),
                    )));
                }
                (
                    format!(
                        " Sub-Agent {run_lbl} (Up/Down scroll · m steer message · r refresh · Esc back) "
                    ),
                    rows.into_iter().skip(*scroll).take(body_h).collect(),
                )
            } else {
                let mut rows = Vec::new();
                let mut flat_idx = 0usize;
                if !state.background_tasks.is_empty() {
                    rows.push(Line::from(Span::styled(
                        "  BACKGROUND TASKS (x cancel selected)",
                        Style::default().fg(TIDE_MUTED).add_modifier(Modifier::BOLD),
                    )));
                    for (_, task) in &state.background_tasks {
                        let is_sel = flat_idx == *selected;
                        flat_idx += 1;
                        let icon = if task.status == "running" { orb } else { "*" };
                        let label = task
                            .label
                            .as_deref()
                            .or(task.tool.as_deref())
                            .unwrap_or(&task.task_id);
                        let elapsed = task
                            .effective_elapsed_ms()
                            .map(|ms| format!(" · {}", format_duration_ms(ms)))
                            .unwrap_or_default();
                        let st = if is_sel {
                            Style::default()
                                .fg(FG_BRIGHT)
                                .bg(ROW_SELECTED_BG)
                                .add_modifier(Modifier::BOLD)
                        } else {
                            Style::default().fg(FG_BRIGHT)
                        };
                        rows.push(Line::from(vec![
                            Span::styled(
                                format!("  {} {icon} ", if is_sel { ">" } else { " " }),
                                Style::default().fg(TIDE_CYAN),
                            ),
                            Span::styled(format!("{label} [{}]{elapsed}", task.status), st),
                        ]));
                    }
                }

                if !state.subagent_runs.is_empty() {
                    if !rows.is_empty() {
                        rows.push(Line::default());
                    }
                    rows.push(Line::from(Span::styled(
                        "  SUB-AGENT RUNS (Enter inspect transcript · m send live steering message)",
                        Style::default().fg(TIDE_MUTED).add_modifier(Modifier::BOLD),
                    )));
                    for rv in &state.subagent_runs {
                        let is_sel = flat_idx == *selected;
                        flat_idx += 1;
                        let icon = if rv.status == "running" { orb } else { "*" };
                        let cur = rv
                            .current_tool
                            .as_deref()
                            .map(|t| format!(" · {t}"))
                            .unwrap_or_default();
                        let st = if is_sel {
                            Style::default()
                                .fg(FG_BRIGHT)
                                .bg(ROW_SELECTED_BG)
                                .add_modifier(Modifier::BOLD)
                        } else {
                            Style::default().fg(FG_SECONDARY)
                        };
                        rows.push(Line::from(vec![
                            Span::styled(
                                format!("  {} {icon} ", if is_sel { ">" } else { " " }),
                                Style::default().fg(TIDE_CYAN),
                            ),
                            Span::styled(
                                format!(
                                    "{}#{} [{}] · {} tools · {}{cur}",
                                    rv.agent,
                                    rv.run,
                                    rv.status,
                                    rv.tool_calls,
                                    format_duration_ms(rv.duration_ms)
                                ),
                                st,
                            ),
                        ]));
                    }
                }

                if rows.is_empty() {
                    rows.push(Line::from(Span::styled(
                        "  No active or historical background tasks or sub-agents.",
                        Style::default().fg(TIDE_MUTED),
                    )));
                }
                (
                    " Background Tasks & Sub-Agents · Ctrl+B (Enter inspect · m steer · x cancel · r refresh) "
                        .to_string(),
                    rows,
                )
            }
        }

        ActiveDrawer::Connectors {
            tab,
            selected,
            action_idx,
            catalog_cat,
            catalog_query,
            catalog_searching,
            custom_form,
            secret_modal,
        } => {
            let linked_cnt = state.connectors.iter().filter(|c| c.is_connected()).count();
            let tabs = vec![
                format!("1 App Connectors ({linked_cnt}/{})", state.connectors.len()),
                format!("2 Installed MCP ({})", state.mcp_servers.len()),
                "3 Catalog (19)".to_string(),
                "4 + Custom / JSON".to_string(),
            ];
            let mut rows = vec![build_tab_strip_line(&tabs, *tab, "(Tab / 1..4)")];

            if let Some(modal) = secret_modal {
                rows.push(Line::default());
                rows.push(Line::from(Span::styled(
                    format!("  {}", modal.title),
                    Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                )));
                rows.push(build_inline_input_line(
                    &modal.label,
                    &modal.value,
                    &modal.placeholder,
                    modal.mask_value,
                    true,
                    width,
                ));
                rows.push(Line::from(Span::styled(
                    "    Enter save & connect · Paste supported · Ctrl+U clear · Esc cancel",
                    Style::default().fg(TIDE_MUTED),
                )));
                return (
                    " MCP & Connectors Studio · Credentials (Enter connect · Esc back) "
                        .to_string(),
                    rows,
                );
            }

            match *tab {
                0 => {
                    if state.connectors.is_empty() {
                        rows.push(Line::default());
                        rows.push(Line::from(Span::styled(
                            "  No native connectors declared in this app.yaml.",
                            Style::default().fg(TIDE_MUTED),
                        )));
                        rows.push(Line::from(Span::styled(
                            "  Press '3' or Tab to install any MCP server from the 19-preset Marketplace Catalog!",
                            Style::default().fg(TIDE_CYAN),
                        )));
                    } else {
                        let sel = (*selected).min(state.connectors.len() - 1);
                        let cur = &state.connectors[sel];
                        let acts = native_connector_actions(cur, state.gh_cli_login.as_deref());
                        let labels: Vec<String> = acts.iter().map(|a| a.1.clone()).collect();
                        let danger: Vec<usize> = acts
                            .iter()
                            .enumerate()
                            .filter_map(|(i, a)| (a.0 == "disconnect").then_some(i))
                            .collect();
                        rows.push(build_action_pills_line(
                            "  Action: ",
                            &labels,
                            *action_idx,
                            &danger,
                        ));

                        if let Some(probe) = state.mcp_probes.get(&cur.id) {
                            let summary = if probe.ok {
                                let sample = if probe.tool_names.is_empty() {
                                    String::new()
                                } else {
                                    format!(
                                        ": {}",
                                        probe
                                            .tool_names
                                            .iter()
                                            .take(5)
                                            .cloned()
                                            .collect::<Vec<_>>()
                                            .join(", ")
                                    )
                                };
                                format!("  + {} live tools ready{sample}", probe.tool_count)
                            } else {
                                format!(
                                    "  ! Probe error: {}",
                                    probe.error.as_deref().unwrap_or("unreachable")
                                )
                            };
                            rows.push(Line::from(Span::styled(
                                truncate_one_line(&summary, width.saturating_sub(2)),
                                Style::default().fg(if probe.ok {
                                    TIDE_GREEN
                                } else {
                                    ERR_TITLE_FG
                                }),
                            )));
                        }

                        let list_h = body_h.saturating_sub(rows.len()).max(2);
                        let skip = sel.saturating_sub(list_h.saturating_sub(2));
                        for (i, c) in state.connectors.iter().enumerate().skip(skip).take(list_h) {
                            let is_sel = i == sel;
                            let ok = c.is_connected();
                            let (badge, badge_color) = if ok {
                                ("[CONNECTED]", TIDE_GREEN)
                            } else if c.required {
                                ("[REQUIRED]", ERR_TITLE_FG)
                            } else {
                                ("[NOT LINKED]", TIDE_AMBER)
                            };
                            let tool_tag = state
                                .mcp_probes
                                .get(&c.id)
                                .filter(|p| p.ok && p.tool_count > 0)
                                .map(|p| format!(" · {} tools", p.tool_count))
                                .unwrap_or_default();
                            let st = if is_sel {
                                Style::default()
                                    .fg(FG_BRIGHT)
                                    .bg(ROW_SELECTED_BG)
                                    .add_modifier(Modifier::BOLD)
                            } else {
                                Style::default().fg(FG_SECONDARY)
                            };
                            rows.push(Line::from(vec![
                                Span::styled(
                                    if is_sel { "  > " } else { "    " },
                                    Style::default().fg(TIDE_CYAN),
                                ),
                                Span::styled(format!("{:<16}", c.id), st),
                                Span::styled(
                                    format!(" {badge:<13}"),
                                    Style::default()
                                        .fg(badge_color)
                                        .add_modifier(Modifier::BOLD),
                                ),
                                Span::styled(
                                    format!("{}{tool_tag}", c.provider),
                                    Style::default().fg(TIDE_MUTED),
                                ),
                            ]));
                        }
                    }
                }

                1 => {
                    if state.mcp_servers.is_empty() {
                        rows.push(Line::default());
                        rows.push(Line::from(Span::styled(
                            "  No user MCP servers installed yet.",
                            Style::default().fg(TIDE_MUTED),
                        )));
                        rows.push(Line::from(Span::styled(
                            "  Press '3' for 1-click Marketplace Catalog (Linear, GitHub, Context7, Supabase, Playwright...) or '4' for Custom/JSON!",
                            Style::default().fg(TIDE_CYAN),
                        )));
                    } else {
                        let sel = (*selected).min(state.mcp_servers.len() - 1);
                        let cur = &state.mcp_servers[sel];
                        let acts = managed_mcp_actions(cur);
                        let labels: Vec<String> = acts.iter().map(|a| a.1.to_string()).collect();
                        let danger: Vec<usize> = acts
                            .iter()
                            .enumerate()
                            .filter_map(|(i, a)| (a.0 == "delete").then_some(i))
                            .collect();
                        rows.push(build_action_pills_line(
                            "  Action: ",
                            &labels,
                            *action_idx,
                            &danger,
                        ));

                        let sid = cur.effective_id();
                        let endpoint = cur
                            .url
                            .as_deref()
                            .filter(|s| !s.is_empty())
                            .or_else(|| cur.command.as_deref().filter(|s| !s.is_empty()))
                            .unwrap_or("-");
                        let probe_txt = if let Some(p) = state.mcp_probes.get(sid) {
                            if p.ok {
                                let names = p
                                    .tool_names
                                    .iter()
                                    .take(4)
                                    .cloned()
                                    .collect::<Vec<_>>()
                                    .join(", ");
                                if names.is_empty() {
                                    format!(" · {} tools ready", p.tool_count)
                                } else {
                                    format!(" · {} tools ({names})", p.tool_count)
                                }
                            } else {
                                format!(
                                    " · auth/probe needed ({})",
                                    truncate_one_line(
                                        p.error.as_deref().unwrap_or("press Browser OAuth or Test"),
                                        34
                                    )
                                )
                            }
                        } else {
                            String::new()
                        };
                        rows.push(Line::from(vec![
                            Span::styled("  Target: ", Style::default().fg(TIDE_MUTED)),
                            Span::styled(
                                truncate_one_line(endpoint, 42),
                                Style::default().fg(Color::Rgb(203, 213, 225)),
                            ),
                            Span::styled(
                                truncate_one_line(&probe_txt, width.saturating_sub(52)),
                                Style::default().fg(TIDE_CYAN),
                            ),
                        ]));

                        let list_h = body_h.saturating_sub(rows.len()).max(2);
                        let skip = sel.saturating_sub(list_h.saturating_sub(2));
                        for (i, s) in state.mcp_servers.iter().enumerate().skip(skip).take(list_h) {
                            let is_sel = i == sel;
                            let id_str = s.effective_id();
                            let probe = state.mcp_probes.get(id_str);
                            let tool_count = probe.map(|p| p.tool_count).or(s.tool_count);
                            let is_ok = probe
                                .map(|p| p.ok)
                                .unwrap_or_else(|| s.status.as_deref() != Some("error"));
                            let status_lbl = if let Some(p) = probe {
                                if p.ok {
                                    format!("[READY · {} tools]", p.tool_count)
                                } else {
                                    "[AUTH / CHECK]".to_string()
                                }
                            } else if let Some(tc) = tool_count {
                                format!("[{tc} tools]")
                            } else {
                                format!("[{}]", s.status.as_deref().unwrap_or("configured"))
                            };
                            let st = if is_sel {
                                Style::default()
                                    .fg(FG_BRIGHT)
                                    .bg(ROW_SELECTED_BG)
                                    .add_modifier(Modifier::BOLD)
                            } else {
                                Style::default().fg(FG_SECONDARY)
                            };
                            rows.push(Line::from(vec![
                                Span::styled(
                                    if is_sel { "  > " } else { "    " },
                                    Style::default().fg(TIDE_CYAN),
                                ),
                                Span::styled(
                                    format!("{:<20}", truncate_one_line(s.effective_name(), 19)),
                                    st,
                                ),
                                Span::styled(
                                    format!(" {:<16}", s.transport),
                                    Style::default().fg(TIDE_CYAN),
                                ),
                                Span::styled(
                                    status_lbl,
                                    Style::default().fg(if is_ok {
                                        TIDE_GREEN
                                    } else {
                                        TIDE_AMBER
                                    }),
                                ),
                            ]));
                        }
                    }
                }

                2 => {
                    let cat = McpCatalogCategory::ALL_FILTERS
                        .get(*catalog_cat)
                        .copied()
                        .unwrap_or(McpCatalogCategory::All);
                    let presets = filtered_mcp_presets(cat, catalog_query);

                    let mut cat_spans =
                        vec![Span::styled("  [ / ]: ", Style::default().fg(TIDE_MUTED))];
                    let mut cat_hits = Vec::new();
                    let mut cat_cx: u16 = 9;
                    for (ci, c_enum) in McpCatalogCategory::ALL_FILTERS.iter().enumerate() {
                        if ci > 0 {
                            cat_spans.push(Span::raw(" "));
                            cat_cx = cat_cx.saturating_add(1);
                        }
                        let txt = format!(" {} ", c_enum.label());
                        let cw = UnicodeWidthStr::width(txt.as_str()) as u16;
                        cat_hits.push((cat_cx, cw, ClickAction::McpSelectCatalogCategory(ci)));
                        cat_cx = cat_cx.saturating_add(cw);
                        if ci == *catalog_cat {
                            cat_spans.push(Span::styled(
                                txt,
                                Style::default()
                                    .fg(FG_ON_ACCENT)
                                    .bg(TIDE_GREEN)
                                    .add_modifier(Modifier::BOLD),
                            ));
                        } else {
                            cat_spans.push(Span::styled(
                                txt,
                                Style::default().fg(TIDE_MUTED).bg(PILL_INACTIVE_BG),
                            ));
                        }
                    }
                    cat_spans.push(Span::styled(
                        "   Search (/): ",
                        Style::default().fg(TIDE_CYAN),
                    ));
                    cat_spans.push(Span::styled(
                        if catalog_query.is_empty() && !*catalog_searching {
                            "all 19 presets".to_string()
                        } else if *catalog_searching {
                            format!("{catalog_query}|")
                        } else {
                            catalog_query.clone()
                        },
                        if catalog_query.is_empty() && !*catalog_searching {
                            Style::default().fg(TIDE_MUTED)
                        } else {
                            Style::default().fg(FG_BRIGHT).add_modifier(Modifier::BOLD)
                        },
                    ));
                    let cat_line = Line::from(cat_spans);
                    PENDING_DRAWER_SPANS
                        .with(|p| p.borrow_mut().push((plain_line_key(&cat_line), cat_hits)));
                    rows.push(cat_line);

                    if presets.is_empty() {
                        rows.push(Line::from(Span::styled(
                            "  No MCP presets match your filter. Press Esc to clear search.",
                            Style::default().fg(TIDE_MUTED),
                        )));
                    } else {
                        let sel = (*selected).min(presets.len() - 1);
                        let cur = presets[sel];
                        let acts = catalog_preset_actions(cur, state);
                        let labels: Vec<String> = acts.iter().map(|a| a.1.clone()).collect();
                        rows.push(build_action_pills_line(
                            "  Install: ",
                            &labels,
                            *action_idx,
                            &[],
                        ));
                        rows.push(Line::from(vec![
                            Span::styled(
                                format!("  {} ({}) · ", cur.name, cur.transport),
                                Style::default().fg(FG_BRIGHT).add_modifier(Modifier::BOLD),
                            ),
                            Span::styled(
                                truncate_one_line(cur.description, width.saturating_sub(30)),
                                Style::default().fg(TIDE_MUTED),
                            ),
                        ]));

                        let list_h = body_h.saturating_sub(rows.len()).max(2);
                        let skip = sel.saturating_sub(list_h.saturating_sub(2));
                        for (i, p) in presets.iter().enumerate().skip(skip).take(list_h) {
                            let is_sel = i == sel;
                            let native_linked = p.native_connector
                                && state
                                    .connectors
                                    .iter()
                                    .any(|c| c.id == p.id && c.is_connected());
                            let mcp_installed =
                                state.mcp_servers.iter().any(|s| s.effective_id() == p.id);
                            let (badge, b_col) = if native_linked {
                                ("[CONNECTED]", TIDE_GREEN)
                            } else if mcp_installed {
                                ("[INSTALLED]", TIDE_CYAN)
                            } else if p.supports_oauth {
                                ("[OAUTH 2.0]", TIDE_BLUE)
                            } else {
                                ("[1-CLICK]", TIDE_MUTED)
                            };
                            let target_preview = if !p.url.is_empty() {
                                p.url
                            } else {
                                p.args.last().copied().unwrap_or(p.command)
                            };
                            let st = if is_sel {
                                Style::default()
                                    .fg(FG_BRIGHT)
                                    .bg(ROW_SELECTED_BG)
                                    .add_modifier(Modifier::BOLD)
                            } else {
                                Style::default().fg(FG_SECONDARY)
                            };
                            rows.push(Line::from(vec![
                                Span::styled(
                                    if is_sel { "  > " } else { "    " },
                                    Style::default().fg(TIDE_CYAN),
                                ),
                                Span::styled(format!("{:<22}", truncate_one_line(p.name, 21)), st),
                                Span::styled(
                                    format!(" {:<10}", p.category.label()),
                                    Style::default().fg(TIDE_MUTED),
                                ),
                                Span::styled(
                                    format!("{badge:<13}"),
                                    Style::default().fg(b_col).add_modifier(Modifier::BOLD),
                                ),
                                Span::styled(
                                    truncate_one_line(target_preview, width.saturating_sub(52)),
                                    Style::default().fg(TIDE_MUTED),
                                ),
                            ]));
                        }
                    }
                }

                _ => {
                    let modes = [
                        "Streamable HTTP",
                        "Remote SSE",
                        "Local Stdio (npx/uvx)",
                        "Paste mcpServers JSON",
                    ];
                    let mode_lbl = modes
                        .get(custom_form.transport_idx)
                        .copied()
                        .unwrap_or(modes[0]);
                    let f0 = custom_form.focused_field == 0;
                    rows.push(Line::from(vec![
                        Span::styled(
                            if f0 { "  > " } else { "    " },
                            Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                        ),
                        Span::styled(
                            format!("{:<18}", "Server Type"),
                            if f0 {
                                Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD)
                            } else {
                                Style::default().fg(TIDE_MUTED)
                            },
                        ),
                        Span::styled(
                            format!(" <  {mode_lbl}  > "),
                            if f0 {
                                Style::default()
                                    .fg(FG_ON_ACCENT)
                                    .bg(TIDE_CYAN)
                                    .add_modifier(Modifier::BOLD)
                            } else {
                                Style::default()
                                    .fg(FG_BRIGHT)
                                    .bg(PILL_INACTIVE_BG)
                                    .add_modifier(Modifier::BOLD)
                            },
                        ),
                        Span::styled(
                            "  (Left/Right switch · Up/Down fields)",
                            Style::default().fg(TIDE_MUTED),
                        ),
                    ]));

                    if custom_form.transport_idx == 3 {
                        rows.push(build_inline_input_line(
                            "mcpServers JSON",
                            &custom_form.json_blob,
                            "Paste {\"mcpServers\": {...}} or press Ctrl+E to open $EDITOR",
                            false,
                            custom_form.focused_field == 1,
                            width,
                        ));
                        let btn_sel = custom_form.focused_field == 2;
                        rows.push(build_action_pills_line(
                            "    Submit:       ",
                            &["Import & Test All JSON Servers".to_string()],
                            if btn_sel { 0 } else { 99 },
                            &[],
                        ));
                        rows.push(Line::from(Span::styled(
                            "    Compatible with Claude Desktop, Claude Code & Cursor mcpServers blocks (Ctrl+E $EDITOR).",
                            Style::default().fg(TIDE_MUTED),
                        )));
                    } else if custom_form.transport_idx == 2 {
                        let auto_id = if custom_form.server_id.is_empty() {
                            sanitize_mcp_server_id(&custom_form.display_name)
                        } else {
                            custom_form.server_id.clone()
                        };
                        rows.push(build_inline_input_line(
                            "Server Name",
                            &custom_form.display_name,
                            "e.g. My Postgres MCP",
                            false,
                            custom_form.focused_field == 1,
                            width,
                        ));
                        rows.push(build_inline_input_line(
                            "Command",
                            &custom_form.command,
                            "npx / uvx / node / python3 / docker",
                            false,
                            custom_form.focused_field == 2,
                            width,
                        ));
                        rows.push(build_inline_input_line(
                            "Arguments",
                            &custom_form.args,
                            "-y @modelcontextprotocol/server-postgres postgresql://...",
                            false,
                            custom_form.focused_field == 3,
                            width,
                        ));
                        rows.push(build_inline_input_line(
                            "Secret Env Key",
                            &custom_form.secret_env_name,
                            "Optional, e.g. DATABASE_URL or API_KEY",
                            false,
                            custom_form.focused_field == 4,
                            width,
                        ));
                        rows.push(build_inline_input_line(
                            "Secret Value",
                            &custom_form.secret_value,
                            "Optional secret value (masked & encrypted)",
                            true,
                            custom_form.focused_field == 5,
                            width,
                        ));
                        let active_btn = if custom_form.focused_field == 6 {
                            0
                        } else if custom_form.focused_field == 7 {
                            1
                        } else {
                            99
                        };
                        rows.push(build_action_pills_line(
                            &format!(
                                "    ID `{}`: ",
                                if auto_id.is_empty() { "auto" } else { &auto_id }
                            ),
                            &[
                                "Probe / Test Draft".to_string(),
                                "Save & Install Server".to_string(),
                            ],
                            active_btn,
                            &[],
                        ));
                    } else {
                        let auth_modes = [
                            "None (Public)",
                            "Browser OAuth 2.0",
                            "Bearer Token / API Key",
                        ];
                        let auth_lbl = auth_modes
                            .get(custom_form.auth_idx)
                            .copied()
                            .unwrap_or(auth_modes[0]);
                        rows.push(build_inline_input_line(
                            "Server Name",
                            &custom_form.display_name,
                            "e.g. Internal Docs MCP",
                            false,
                            custom_form.focused_field == 1,
                            width,
                        ));
                        rows.push(build_inline_input_line(
                            "Endpoint URL",
                            &custom_form.url,
                            "https://mcp.example.com/mcp",
                            false,
                            custom_form.focused_field == 2,
                            width,
                        ));
                        let f3 = custom_form.focused_field == 3;
                        rows.push(Line::from(vec![
                            Span::styled(
                                if f3 { "  > " } else { "    " },
                                Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                            ),
                            Span::styled(
                                format!("{:<18}", "Authentication"),
                                if f3 {
                                    Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD)
                                } else {
                                    Style::default().fg(TIDE_MUTED)
                                },
                            ),
                            Span::styled(
                                format!(" <  {auth_lbl}  > "),
                                if f3 {
                                    Style::default()
                                        .fg(FG_ON_ACCENT)
                                        .bg(TIDE_CYAN)
                                        .add_modifier(Modifier::BOLD)
                                } else {
                                    Style::default().fg(FG_BRIGHT).bg(PILL_INACTIVE_BG)
                                },
                            ),
                            Span::styled("  (Left/Right switch)", Style::default().fg(TIDE_MUTED)),
                        ]));
                        let btn_base = if custom_form.auth_idx == 2 {
                            rows.push(build_inline_input_line(
                                "Bearer Token",
                                &custom_form.secret_value,
                                "Paste token (sent as Authorization: Bearer ...)",
                                true,
                                custom_form.focused_field == 4,
                                width,
                            ));
                            5usize
                        } else {
                            4usize
                        };
                        let active_btn = if custom_form.focused_field == btn_base {
                            0
                        } else if custom_form.focused_field == btn_base + 1 {
                            1
                        } else {
                            99
                        };
                        rows.push(build_action_pills_line(
                            "    Actions:      ",
                            &[
                                "Probe / Test Draft".to_string(),
                                if custom_form.auth_idx == 1 {
                                    "Save & Launch Browser OAuth".to_string()
                                } else {
                                    "Save & Connect Server".to_string()
                                },
                            ],
                            active_btn,
                            &[],
                        ));
                    }

                    if let Some((ok, ref msg)) = custom_form.probe_summary {
                        rows.push(Line::from(Span::styled(
                            format!("    {}", truncate_one_line(msg, width.saturating_sub(6))),
                            Style::default()
                                .fg(if ok { TIDE_GREEN } else { ERR_TITLE_FG })
                                .add_modifier(Modifier::BOLD),
                        )));
                    }
                }
            }

            (
                " MCP & Connectors Studio · /mcp · Ctrl+K (Tab/1..4 tabs · Up/Down · Left/Right action · Enter · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Knowledge {
            selected_kb,
            selected_doc,
            action_idx,
            input_box,
            hits,
        } => {
            let mut rows = Vec::new();
            if state.knowledge_bases.is_empty() {
                rows.push(Line::from(Span::styled(
                    "  No /v1 Knowledge Bases configured on this application.",
                    Style::default().fg(TIDE_MUTED),
                )));
            } else {
                let kb_tabs: Vec<String> = state
                    .knowledge_bases
                    .iter()
                    .map(|kb| {
                        if kb.name.is_empty() {
                            kb.id.clone()
                        } else {
                            kb.name.clone()
                        }
                    })
                    .collect();
                rows.push(build_tab_strip_line(
                    &kb_tabs,
                    *selected_kb,
                    "([ / ] switch KB)",
                ));

                let pills = vec![
                    "Semantic Search (/)".to_string(),
                    "+ Ingest Workspace File (f)".to_string(),
                    "+ Ingest URL (u)".to_string(),
                    "Delete Doc (d)".to_string(),
                ];
                rows.push(build_action_pills_line(
                    "  Actions: ",
                    &pills,
                    *action_idx,
                    &[3],
                ));

                if let Some((is_url, text_buf)) = input_box {
                    rows.push(build_inline_input_line(
                        if *is_url {
                            "Ingest URL"
                        } else {
                            "Semantic Query"
                        },
                        text_buf,
                        if *is_url {
                            "https://docs.example.com/guide (Enter ingest · Esc cancel)"
                        } else {
                            "Ask or search across indexed chunks (Enter search · Esc cancel)"
                        },
                        false,
                        true,
                        width,
                    ));
                } else if !hits.is_empty() {
                    rows.push(Line::from(Span::styled(
                        "  SEMANTIC SEARCH HITS",
                        Style::default().fg(TIDE_GREEN).add_modifier(Modifier::BOLD),
                    )));
                    for h in hits.iter().take(body_h.saturating_sub(rows.len() + 1)) {
                        let sc = h
                            .score
                            .map(|s| format!("{s:.2}"))
                            .unwrap_or_else(|| "-".into());
                        rows.push(Line::from(vec![
                            Span::styled(format!("  [{sc}] "), Style::default().fg(TIDE_CYAN)),
                            Span::styled(
                                truncate_one_line(h.text.trim(), width.saturating_sub(12)),
                                Style::default().fg(FG_BRIGHT),
                            ),
                        ]));
                    }
                } else if state.kb_documents.is_empty() {
                    rows.push(Line::from(Span::styled(
                        "  No documents indexed yet. Select '+ Ingest Workspace File' or '+ Ingest URL'.",
                        Style::default().fg(TIDE_MUTED),
                    )));
                } else {
                    let list_h = body_h.saturating_sub(rows.len()).max(1);
                    let skip = selected_doc.saturating_sub(list_h.saturating_sub(2));
                    for (i, d) in state
                        .kb_documents
                        .iter()
                        .enumerate()
                        .skip(skip)
                        .take(list_h)
                    {
                        let is_sel = i == *selected_doc;
                        let chunks = d
                            .chunks
                            .map(|c| format!("{c} chunks"))
                            .unwrap_or_else(|| "indexing".into());
                        let st = if is_sel {
                            Style::default()
                                .fg(FG_BRIGHT)
                                .bg(ROW_SELECTED_BG)
                                .add_modifier(Modifier::BOLD)
                        } else {
                            Style::default().fg(FG_BRIGHT)
                        };
                        rows.push(Line::from(vec![
                            Span::styled(
                                if is_sel { "  > " } else { "    " },
                                Style::default().fg(TIDE_CYAN),
                            ),
                            Span::styled(format!("{:<32}", truncate_one_line(&d.name, 30)), st),
                            Span::styled(
                                format!(" [{}] · {chunks}", d.status.as_deref().unwrap_or("ready")),
                                Style::default().fg(TIDE_MUTED),
                            ),
                        ]));
                    }
                }
            }
            (
                " Knowledge Studio · /kb ([/] KB · Left/Right action · Enter · Esc) ".to_string(),
                rows,
            )
        }

        ActiveDrawer::Skills {
            tab,
            selected,
            action_idx,
            form,
        } => {
            let tabs = vec![
                format!("1 Saved Skills ({})", state.user_skills.len()),
                format!("2 Starter Templates ({})", STARTER_SKILL_TEMPLATES.len()),
            ];
            let mut rows = vec![build_tab_strip_line(&tabs, *tab, "(Tab / 1..2)")];

            if let Some(draft) = form {
                rows.push(Line::from(Span::styled(
                    "  SKILL BUILDER (Tab next field · Ctrl+E open $EDITOR · Enter save · Esc cancel)",
                    Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                )));
                rows.push(build_inline_input_line(
                    "Slash Command",
                    &draft.name,
                    "e.g. review-pr (invoked as /review-pr)",
                    false,
                    draft.focused_field == 0,
                    width,
                ));
                rows.push(build_inline_input_line(
                    "Description",
                    &draft.description,
                    "Short summary shown in `/` menu",
                    false,
                    draft.focused_field == 1,
                    width,
                ));
                rows.push(build_inline_input_line(
                    "Instructions",
                    &draft.instructions,
                    "Prompt instructions for the agent (press Ctrl+E for multi-line $EDITOR)",
                    false,
                    draft.focused_field == 2,
                    width,
                ));
            } else if *tab == 0 {
                let pills = vec![
                    "Run / Insert".to_string(),
                    "+ New Skill (n)".to_string(),
                    "Edit (e)".to_string(),
                    "Delete (d)".to_string(),
                ];
                rows.push(build_action_pills_line(
                    "  Actions: ",
                    &pills,
                    *action_idx,
                    &[3],
                ));
                if state.user_skills.is_empty() {
                    rows.push(Line::from(Span::styled(
                        "  No custom skills saved yet. Press 'n' to create one or '2' to install a Starter Template!",
                        Style::default().fg(TIDE_MUTED),
                    )));
                } else {
                    let sel = (*selected).min(state.user_skills.len() - 1);
                    if let Some(body) = state.user_skills[sel].instructions.as_deref() {
                        rows.push(Line::from(vec![
                            Span::styled("  Preview: ", Style::default().fg(TIDE_MUTED)),
                            Span::styled(
                                truncate_one_line(body.trim(), width.saturating_sub(13)),
                                Style::default().fg(Color::Rgb(203, 213, 225)),
                            ),
                        ]));
                    }
                    let list_h = body_h.saturating_sub(rows.len()).max(1);
                    let skip = sel.saturating_sub(list_h.saturating_sub(2));
                    for (i, sk) in state.user_skills.iter().enumerate().skip(skip).take(list_h) {
                        let is_sel = i == sel;
                        let st = if is_sel {
                            Style::default()
                                .fg(FG_BRIGHT)
                                .bg(ROW_SELECTED_BG)
                                .add_modifier(Modifier::BOLD)
                        } else {
                            Style::default().fg(FG_SECONDARY)
                        };
                        rows.push(Line::from(vec![
                            Span::styled(
                                if is_sel { "  > " } else { "    " },
                                Style::default().fg(TIDE_CYAN),
                            ),
                            Span::styled(format!("/{:<18}", sk.name.trim_start_matches('/')), st),
                            Span::styled(
                                truncate_one_line(&sk.description, width.saturating_sub(26)),
                                Style::default().fg(TIDE_MUTED),
                            ),
                        ]));
                    }
                }
            } else {
                let pills = vec![
                    "1-Click Install".to_string(),
                    "Customize Before Saving".to_string(),
                ];
                rows.push(build_action_pills_line(
                    "  Template: ",
                    &pills,
                    *action_idx,
                    &[],
                ));
                let sel = (*selected).min(STARTER_SKILL_TEMPLATES.len() - 1);
                rows.push(Line::from(vec![
                    Span::styled("  Prompt: ", Style::default().fg(TIDE_MUTED)),
                    Span::styled(
                        truncate_one_line(
                            STARTER_SKILL_TEMPLATES[sel].instructions,
                            width.saturating_sub(12),
                        ),
                        Style::default().fg(Color::Rgb(203, 213, 225)),
                    ),
                ]));
                for (i, tpl) in STARTER_SKILL_TEMPLATES
                    .iter()
                    .enumerate()
                    .take(body_h.saturating_sub(rows.len()))
                {
                    let is_sel = i == sel;
                    let installed = state
                        .user_skills
                        .iter()
                        .any(|s| s.name.trim_start_matches('/') == tpl.slug);
                    let st = if is_sel {
                        Style::default()
                            .fg(FG_BRIGHT)
                            .bg(ROW_SELECTED_BG)
                            .add_modifier(Modifier::BOLD)
                    } else {
                        Style::default().fg(FG_SECONDARY)
                    };
                    rows.push(Line::from(vec![
                        Span::styled(
                            if is_sel { "  > " } else { "    " },
                            Style::default().fg(TIDE_CYAN),
                        ),
                        Span::styled(format!("/{:<18}", tpl.slug), st),
                        if installed {
                            Span::styled("[INSTALLED] ", Style::default().fg(TIDE_GREEN))
                        } else {
                            Span::raw("")
                        },
                        Span::styled(
                            truncate_one_line(tpl.description, width.saturating_sub(36)),
                            Style::default().fg(TIDE_MUTED),
                        ),
                    ]));
                }
            }
            (
                " Skills Studio · /skills (Tab saved/templates · Left/Right action · Enter · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Snippets {
            selected,
            action_idx,
            form,
        } => {
            let mut rows = Vec::new();
            if let Some(draft) = form {
                rows.push(Line::from(Span::styled(
                    "  PROMPT SNIPPET EDITOR (Tab switch field · Ctrl+E open $EDITOR · Enter save · Esc cancel)",
                    Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                )));
                rows.push(build_inline_input_line(
                    "Snippet Title",
                    &draft.title,
                    "e.g. Strict Rust Production Audit",
                    false,
                    draft.focused_field == 0,
                    width,
                ));
                rows.push(build_inline_input_line(
                    "Prompt Body",
                    &draft.body,
                    "Reusable prompt text (Ctrl+E to edit multi-line in $EDITOR)",
                    false,
                    draft.focused_field == 1,
                    width,
                ));
            } else {
                let pills = vec![
                    "Insert in Composer".to_string(),
                    "Send Immediately".to_string(),
                    "+ New Snippet (n)".to_string(),
                    "Edit (e)".to_string(),
                    "Delete (d)".to_string(),
                ];
                rows.push(build_action_pills_line(
                    "  Actions: ",
                    &pills,
                    *action_idx,
                    &[4],
                ));
                if state.snippets.is_empty() {
                    rows.push(Line::default());
                    rows.push(Line::from(Span::styled(
                        "  No reusable prompt snippets saved yet. Press Enter or 'n' to create one.",
                        Style::default().fg(TIDE_MUTED),
                    )));
                } else {
                    let sel = (*selected).min(state.snippets.len() - 1);
                    rows.push(Line::from(vec![
                        Span::styled("  Preview: ", Style::default().fg(TIDE_MUTED)),
                        Span::styled(
                            truncate_one_line(&state.snippets[sel].body, width.saturating_sub(13)),
                            Style::default().fg(Color::Rgb(203, 213, 225)),
                        ),
                    ]));
                    let list_h = body_h.saturating_sub(rows.len()).max(1);
                    let skip = sel.saturating_sub(list_h.saturating_sub(2));
                    for (i, sn) in state.snippets.iter().enumerate().skip(skip).take(list_h) {
                        let is_sel = i == sel;
                        let st = if is_sel {
                            Style::default()
                                .fg(FG_BRIGHT)
                                .bg(ROW_SELECTED_BG)
                                .add_modifier(Modifier::BOLD)
                        } else {
                            Style::default().fg(FG_SECONDARY)
                        };
                        rows.push(Line::from(vec![
                            Span::styled(
                                if is_sel { "  > " } else { "    " },
                                Style::default().fg(TIDE_CYAN),
                            ),
                            Span::styled(format!("{:<24}", truncate_one_line(&sn.title, 22)), st),
                            Span::styled(
                                truncate_one_line(&sn.body, width.saturating_sub(30)),
                                Style::default().fg(TIDE_MUTED),
                            ),
                        ]));
                    }
                }
            }
            (
                " Prompt Snippets · /snippets (Up/Down · Left/Right action · Enter · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Memory { selected } => {
            let mut rows = Vec::new();
            if let Some(ref g) = state
                .memory
                .as_ref()
                .map(|m| m.goal.as_str())
                .filter(|g| !g.is_empty())
            {
                rows.push(Line::from(vec![
                    Span::styled(
                        "  Session Goal: ",
                        Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                    ),
                    Span::styled((*g).to_string(), Style::default().fg(FG_BRIGHT)),
                ]));
            }
            let items = memory_and_pin_items(state);
            if items.is_empty() {
                rows.push(Line::from(Span::styled(
                    "  No working memory facts or pinned messages yet. Press 'p' to pin the latest assistant reply.",
                    Style::default().fg(TIDE_MUTED),
                )));
            } else {
                let list_h = body_h.saturating_sub(rows.len()).max(1);
                let skip = selected.saturating_sub(list_h.saturating_sub(2));
                for (i, (pin_id, text)) in items.iter().enumerate().skip(skip).take(list_h) {
                    let is_sel = i == *selected;
                    let tag = if pin_id.is_some() { "[PIN] " } else { "[MEM] " };
                    let tag_col = if pin_id.is_some() {
                        TIDE_AMBER
                    } else {
                        TIDE_CYAN
                    };
                    let st = if is_sel {
                        Style::default()
                            .fg(FG_BRIGHT)
                            .bg(ROW_SELECTED_BG)
                            .add_modifier(Modifier::BOLD)
                    } else {
                        Style::default().fg(FG_SECONDARY)
                    };
                    rows.push(Line::from(vec![
                        Span::styled(
                            if is_sel { "  > " } else { "    " },
                            Style::default().fg(TIDE_CYAN),
                        ),
                        Span::styled(
                            tag,
                            Style::default().fg(tag_col).add_modifier(Modifier::BOLD),
                        ),
                        Span::styled(truncate_one_line(text, width.saturating_sub(14)), st),
                    ]));
                }
            }
            (
                " Project & Session Memory · /memory (Enter insert · e edit AGENTS.md · p pin · d unpin · `# <rule>`) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Previews { selected } => {
            let mut rows = Vec::new();
            let previews: Vec<_> = state.previews.values().collect();
            for (i, p) in previews.iter().enumerate() {
                let is_sel = i == *selected;
                let st = if is_sel {
                    Style::default()
                        .fg(FG_BRIGHT)
                        .bg(ROW_SELECTED_BG)
                        .add_modifier(Modifier::BOLD)
                } else {
                    Style::default().fg(FG_BRIGHT)
                };
                rows.push(Line::from(vec![
                    Span::styled(
                        if is_sel { "  > " } else { "    " },
                        Style::default().fg(TIDE_CYAN),
                    ),
                    Span::styled(format!("{} -> ", p.id), Style::default().fg(TIDE_CYAN)),
                    Span::styled(p.url.clone().unwrap_or_else(|| "(no url)".into()), st),
                ]));
            }
            for w in state.widgets.values() {
                rows.push(Line::from(vec![Span::styled(
                    format!("    + widget: {} ({})", w.id, w.kind),
                    Style::default().fg(FG_SECONDARY),
                )]));
            }
            if rows.is_empty() {
                rows.push(Line::from(Span::styled(
                    "  No live previews or widgets emitted in this session.",
                    Style::default().fg(TIDE_MUTED),
                )));
            }
            (
                " Live Previews & Widgets · /previews (Enter/o open browser · i insert URL · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Screens {
            selected,
            action_input,
        } => {
            let mut rows = Vec::new();
            if let Some(act_buf) = action_input {
                rows.push(build_inline_input_line(
                    "Screen Action",
                    act_buf,
                    "JSON payload or action name (Enter send · Esc cancel)",
                    false,
                    true,
                    width,
                ));
                rows.push(Line::default());
            }
            if state.tool_screens.is_empty() {
                rows.push(Line::from(Span::styled(
                    "  No interactive MCP tool screens emitted in this session.",
                    Style::default().fg(TIDE_MUTED),
                )));
            } else {
                for (i, s) in state
                    .tool_screens
                    .iter()
                    .enumerate()
                    .take(body_h.saturating_sub(rows.len()))
                {
                    let is_sel = i == *selected;
                    let st = if is_sel {
                        Style::default()
                            .fg(FG_BRIGHT)
                            .bg(ROW_SELECTED_BG)
                            .add_modifier(Modifier::BOLD)
                    } else {
                        Style::default().fg(FG_BRIGHT)
                    };
                    rows.push(Line::from(vec![
                        Span::styled(
                            if is_sel { "  > " } else { "    " },
                            Style::default().fg(TIDE_CYAN),
                        ),
                        Span::styled(format!("{} [{}] -> {}", s.tool, s.call_id, s.uri), st),
                    ]));
                }
            }
            (
                " Interactive Tool Screens · /screens (Enter send action · o open URI · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Plan {
            revision_idx,
            scroll,
            action_idx,
        } => {
            if state.plans.is_empty() {
                (
                    " Implementation Plans · /plan (Esc close) ".to_string(),
                    vec![Line::from(Span::styled(
                        "  No plans submitted in this session yet (switch to Plan mode with Shift+Tab).",
                        Style::default().fg(TIDE_MUTED),
                    ))],
                )
            } else {
                let idx = (*revision_idx).min(state.plans.len() - 1);
                let plan = &state.plans[idx];
                let status_badge = match plan.status {
                    PlanRevisionStatus::Pending => "Pending review",
                    PlanRevisionStatus::Approved => "Approved",
                    PlanRevisionStatus::EditedAndApproved => "Edited & approved",
                    PlanRevisionStatus::ChangesRequested => "Changes requested",
                };
                let pills = vec![
                    "Edit in $EDITOR (e)".to_string(),
                    "Export PLAN.md (s)".to_string(),
                    "Execute Plan Now".to_string(),
                ];
                let mut rows = vec![build_action_pills_line(
                    "  Actions (Tab): ",
                    &pills,
                    *action_idx,
                    &[],
                )];
                let md = render_markdown_lines(&plan.markdown, width);
                rows.extend(md.into_iter().skip(*scroll).take(body_h.saturating_sub(1)));
                (
                    format!(
                        " Plan v{}/{} · {} [{}] ([/] rev · Tab action · Enter · Esc) ",
                        plan.revision,
                        state.plans.len(),
                        plan.title,
                        status_badge
                    ),
                    rows,
                )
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
            let mut rows = Vec::new();
            let pills = vec![
                "Commit... (c)".to_string(),
                "Approve File (a)".to_string(),
                "Approve All (A)".to_string(),
                if *confirm_revert {
                    "Confirm Revert!".to_string()
                } else {
                    "Revert File (x)".to_string()
                },
                "Open $EDITOR (e)".to_string(),
                if *viewing_history {
                    "Back to Diff (h)".to_string()
                } else {
                    "History (h)".to_string()
                },
            ];
            rows.push(build_action_pills_line(
                "  Review (Tab): ",
                &pills,
                *action_idx,
                &[3],
            ));

            if let Some(msg_buf) = commit_input {
                rows.push(build_inline_input_line(
                    "Commit Message",
                    msg_buf,
                    "feat: describe your changes (Enter commit · Esc cancel)",
                    false,
                    true,
                    width,
                ));
            }

            if *viewing_history {
                if state.file_history.is_empty() {
                    rows.push(Line::from(Span::styled(
                        "  No file edit history snapshots recorded yet.",
                        Style::default().fg(TIDE_MUTED),
                    )));
                } else {
                    let avail = body_h.saturating_sub(rows.len()).max(1);
                    for h in state.file_history.iter().skip(*scroll).take(avail) {
                        rows.push(Line::from(vec![
                            Span::styled(
                                format!(
                                    "  #{} [{}] ",
                                    h.seq.unwrap_or(0),
                                    h.action.as_deref().unwrap_or("edit")
                                ),
                                Style::default().fg(TIDE_CYAN),
                            ),
                            Span::styled(h.path.clone(), Style::default().fg(FG_BRIGHT)),
                            Span::styled(
                                format!(
                                    " (+{} -{})",
                                    h.additions.unwrap_or(0),
                                    h.deletions.unwrap_or(0)
                                ),
                                Style::default().fg(TIDE_MUTED),
                            ),
                        ]));
                    }
                }
            } else if state.diff_files.is_empty() {
                let avail = body_h.saturating_sub(rows.len()).max(1);
                if let Some(ref raw) = state.raw_diff.as_deref().filter(|s| !s.trim().is_empty()) {
                    rows.extend(
                        render_diff_lines(raw, width)
                            .into_iter()
                            .skip(*scroll)
                            .take(avail),
                    );
                } else if !state.changed_files.is_empty() {
                    for (path, action) in state.changed_files.iter().take(avail) {
                        rows.push(Line::from(vec![
                            Span::styled(format!("  [{action}] "), Style::default().fg(TIDE_CYAN)),
                            Span::styled(path.clone(), Style::default().fg(FG_BRIGHT)),
                        ]));
                    }
                } else {
                    rows.push(Line::from(Span::styled(
                        "  Working tree clean in this session (press 'r' to refresh).",
                        Style::default().fg(TIDE_MUTED),
                    )));
                }
            } else {
                let idx = (*selected_file).min(state.diff_files.len() - 1);
                let file_tabs: Vec<String> = state
                    .diff_files
                    .iter()
                    .take(6)
                    .map(|f| {
                        let (_, base) = split_dir_and_base(&f.path);
                        base
                    })
                    .collect();
                rows.push(build_tab_strip_line(
                    &file_tabs,
                    idx.min(5),
                    &format!("({}/{} · Left/Right file)", idx + 1, state.diff_files.len()),
                ));
                let target = &state.diff_files[idx];
                let avail = body_h.saturating_sub(rows.len()).max(1);
                if let Some(d) = target.effective_diff() {
                    rows.extend(
                        render_diff_lines(d, width)
                            .into_iter()
                            .skip(*scroll)
                            .take(avail),
                    );
                }
            }
            (
                " Diff & Review Studio · /diff (Left/Right file · Tab action · Enter · Up/Down scroll · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Replay { scroll, action_idx } => {
            let pills = vec![
                "Run Deterministic Replay (r)".to_string(),
                "Run Live LLM Replay (l)".to_string(),
                "Clear Report (x)".to_string(),
            ];
            let mut rows = vec![build_action_pills_line(
                "  Replay: ",
                &pills,
                *action_idx,
                &[2],
            )];
            if let Some(ref rep) = state.replay_report {
                rows.push(Line::from(vec![
                    Span::styled("  Verdict: ", Style::default().fg(TIDE_MUTED)),
                    Span::styled(
                        rep.verdict
                            .as_deref()
                            .or(rep.status.as_deref())
                            .unwrap_or("completed")
                            .to_string(),
                        Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                    ),
                ]));
                let avail = body_h.saturating_sub(rows.len()).max(1);
                for cmp in rep.comparisons.iter().skip(*scroll).take(avail) {
                    let vcolor = if cmp.verdict == "match" || cmp.same_args {
                        TIDE_GREEN
                    } else {
                        TIDE_AMBER
                    };
                    rows.push(Line::from(vec![
                        Span::styled(
                            format!("  - {:<24}", cmp.tool),
                            Style::default().fg(FG_BRIGHT),
                        ),
                        Span::styled(
                            format!("verdict={} same_args={}", cmp.verdict, cmp.same_args),
                            Style::default().fg(vcolor),
                        ),
                    ]));
                }
            } else {
                rows.push(Line::default());
                rows.push(Line::from(Span::styled(
                    "  Verify tool-call determinism or evaluate a new model against this conversation.",
                    Style::default().fg(TIDE_MUTED),
                )));
            }
            (
                " Conversation Replay · /replay (Left/Right action · Enter · Esc) ".to_string(),
                rows,
            )
        }

        ActiveDrawer::Docs {
            selected,
            viewing_page,
        } => {
            if let Some((slug, content, scroll)) = viewing_page {
                let md = render_markdown_lines(content, width);
                (
                    format!(" Docs: {slug} (Up/Down scroll · Esc back) "),
                    md.into_iter().skip(*scroll).take(body_h).collect(),
                )
            } else {
                let mut rows = Vec::new();
                if state.agent_docs.is_empty() {
                    rows.push(Line::from(Span::styled(
                        "  No documentation pages published by this app.",
                        Style::default().fg(TIDE_MUTED),
                    )));
                } else {
                    for (i, d) in state.agent_docs.iter().enumerate().take(body_h) {
                        let is_sel = i == *selected;
                        let title_s = d.title.as_deref().unwrap_or_else(|| d.effective_slug());
                        let st = if is_sel {
                            Style::default()
                                .fg(FG_BRIGHT)
                                .bg(ROW_SELECTED_BG)
                                .add_modifier(Modifier::BOLD)
                        } else {
                            Style::default().fg(FG_BRIGHT)
                        };
                        rows.push(Line::from(vec![
                            Span::styled(
                                if is_sel { "  > " } else { "    " },
                                Style::default().fg(TIDE_CYAN),
                            ),
                            Span::styled(title_s.to_string(), st),
                        ]));
                    }
                }
                (
                    " Application Docs · /docs (Enter read · Esc close) ".to_string(),
                    rows,
                )
            }
        }

        ActiveDrawer::Context { action_idx } => {
            let pills = vec![
                "Compact Context Now (c)".to_string(),
                "Switch Larger Model".to_string(),
                "Fork Fresh Branch".to_string(),
            ];
            let mut rows = vec![
                build_action_pills_line("  Actions: ", &pills, *action_idx, &[]),
                Line::default(),
            ];
            if let Some(ref cw) = state.context_window {
                let max_tok = cw.limit.or(cw.max_tokens).unwrap_or(128_000);
                let pct = cw
                    .ratio
                    .map(|r| (r * 100.0).round() as u64)
                    .unwrap_or_else(|| {
                        if max_tok > 0 {
                            (cw.used_tokens * 100) / max_tok
                        } else {
                            0
                        }
                    });
                let bar_w = 28usize;
                let filled = ((pct as usize).min(100) * bar_w) / 100;
                let bar_color = context_pressure_color(pct);
                rows.push(Line::from(vec![
                    Span::raw("  "),
                    Span::styled("█".repeat(filled), Style::default().fg(bar_color)),
                    Span::styled(
                        "░".repeat(bar_w.saturating_sub(filled)),
                        Style::default().fg(FG_DIM),
                    ),
                    Span::styled(
                        format!(
                            "  {pct}% · {} / {} tokens (compactions: {})",
                            format_tokens(cw.used_tokens),
                            format_tokens(max_tok),
                            cw.compactions
                        ),
                        Style::default().fg(FG_BRIGHT).add_modifier(Modifier::BOLD),
                    ),
                ]));
                if let Some(ref bd) = cw.breakdown {
                    let parts = [
                        ("System instructions", bd.instructions),
                        ("Tool schemas", bd.tools),
                        ("User messages", bd.user),
                        ("Assistant responses", bd.assistant),
                        ("Tool calls & results", bd.tool_calls + bd.tool_results),
                        ("Summary & recalls", bd.summary + bd.recalls),
                        ("Framing & media", bd.framing + bd.media),
                    ];
                    for (label, tok) in parts {
                        if tok > 0 && rows.len() < body_h {
                            rows.push(Line::from(vec![
                                Span::styled(
                                    format!("  {label:<24}"),
                                    Style::default().fg(FG_SECONDARY),
                                ),
                                Span::styled(
                                    format!("{:>8} tok", format_tokens(tok)),
                                    Style::default().fg(TIDE_CYAN),
                                ),
                            ]));
                        }
                    }
                }
            } else {
                rows.push(Line::from(Span::styled(
                    "  No context token usage recorded yet (start a conversation first).",
                    Style::default().fg(TIDE_MUTED),
                )));
            }
            (
                " Context Window · /context (Left/Right action · Enter · Esc) ".to_string(),
                rows,
            )
        }

        ActiveDrawer::Todos {
            selected,
            goal_input,
        } => {
            let mut rows = Vec::new();
            if let Some(g_buf) = goal_input {
                rows.push(build_inline_input_line(
                    "Session Goal",
                    g_buf,
                    "Set overall objective for this session (Enter save · Esc cancel)",
                    false,
                    true,
                    width,
                ));
                rows.push(Line::default());
            } else if let Some(ref g) = state.goal {
                rows.push(Line::from(vec![
                    Span::styled(
                        "  Goal: ",
                        Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
                    ),
                    Span::styled(g.clone(), Style::default().fg(FG_BRIGHT)),
                    Span::styled("  (press 'g' to edit)", Style::default().fg(TIDE_MUTED)),
                ]));
                rows.push(Line::default());
            }
            if state.todos.is_empty() {
                rows.push(Line::from(Span::styled(
                    "  No tasks created in this session yet (press 'g' to set a session goal).",
                    Style::default().fg(TIDE_MUTED),
                )));
            } else {
                let list_h = body_h.saturating_sub(rows.len()).max(1);
                let skip = selected.saturating_sub(list_h.saturating_sub(2));
                for (i, todo) in state.todos.iter().enumerate().skip(skip).take(list_h) {
                    let is_sel = i == *selected;
                    let (icon, color) = match todo.status.as_str() {
                        "done" | "completed" => ("+", TIDE_GREEN),
                        "in_progress" => (orb, TIDE_CYAN),
                        _ => ("o", TIDE_MUTED),
                    };
                    let st = if is_sel {
                        Style::default()
                            .fg(FG_BRIGHT)
                            .bg(ROW_SELECTED_BG)
                            .add_modifier(Modifier::BOLD)
                    } else {
                        Style::default().fg(FG_BRIGHT)
                    };
                    rows.push(Line::from(vec![
                        Span::styled(
                            if is_sel { "  > " } else { "    " },
                            Style::default().fg(TIDE_CYAN),
                        ),
                        Span::styled(format!("{icon} "), Style::default().fg(color)),
                        Span::styled(todo.title.clone(), st),
                    ]));
                }
            }
            (
                " Session Tasks · /todos (Up/Down · Enter focus task · g edit goal · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Trace { scroll } => {
            let rows = if let Some(last_turn) = state.turns.last() {
                render_expanded_step_lines(&last_turn.steps, width)
                    .into_iter()
                    .skip(*scroll)
                    .take(body_h)
                    .collect()
            } else {
                vec![Line::from(Span::styled(
                    "  No turn steps recorded yet.",
                    Style::default().fg(TIDE_MUTED),
                ))]
            };
            (
                " Turn Trace (Up/Down scroll · Ctrl+O / Esc close) ".to_string(),
                rows,
            )
        }

        ActiveDrawer::HistorySearch { query, selected } => {
            let matches = filtered_prompt_history(editor, query);
            let mut rows = vec![
                build_inline_input_line(
                    "Search History",
                    query,
                    "Type to fuzzy-search past prompts across sessions...",
                    false,
                    true,
                    width,
                ),
                Line::default(),
            ];
            if matches.is_empty() {
                rows.push(Line::from(Span::styled(
                    "  No matching prompts in history yet.",
                    Style::default().fg(TIDE_MUTED),
                )));
            } else {
                let list_h = body_h.saturating_sub(2).max(1);
                let skip = selected.saturating_sub(list_h.saturating_sub(2));
                for (i, item) in matches.iter().enumerate().skip(skip).take(list_h) {
                    let is_sel = i == *selected;
                    let one_line = item.replace('\n', " ↵ ");
                    let st = if is_sel {
                        Style::default()
                            .fg(FG_BRIGHT)
                            .bg(ROW_SELECTED_BG)
                            .add_modifier(Modifier::BOLD)
                    } else {
                        Style::default().fg(FG_SECONDARY)
                    };
                    rows.push(Line::from(vec![
                        Span::styled(
                            if is_sel { "  > " } else { "    " },
                            Style::default().fg(TIDE_CYAN),
                        ),
                        Span::styled(truncate_one_line(&one_line, width.saturating_sub(8)), st),
                    ]));
                }
            }
            (
                " Prompt History Search · Ctrl+R (Up/Down · Enter replace · Tab insert · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Copy { selected } => {
            let cands = latest_turn_copy_candidates(state);
            let mut rows = Vec::new();
            if cands.is_empty() {
                rows.push(Line::from(Span::styled(
                    "  No assistant code blocks or response available to copy.",
                    Style::default().fg(TIDE_MUTED),
                )));
            } else {
                let list_h = body_h.max(1);
                let skip = selected.saturating_sub(list_h.saturating_sub(2));
                for (i, cand) in cands.iter().enumerate().skip(skip).take(list_h) {
                    let is_sel = i == *selected;
                    let key_tag = if i < 9 {
                        format!("[{}] ", i + 1)
                    } else {
                        "    ".to_string()
                    };
                    let st = if is_sel {
                        Style::default()
                            .fg(FG_BRIGHT)
                            .bg(ROW_SELECTED_BG)
                            .add_modifier(Modifier::BOLD)
                    } else {
                        Style::default().fg(FG_SECONDARY)
                    };
                    rows.push(Line::from(vec![
                        Span::styled(
                            if is_sel { "  > " } else { "    " },
                            Style::default().fg(TIDE_CYAN),
                        ),
                        Span::styled(key_tag, Style::default().fg(TIDE_CYAN)),
                        Span::styled(format!("{:<32}", truncate_one_line(&cand.label, 30)), st),
                        Span::styled(
                            truncate_one_line(&cand.preview, width.saturating_sub(44)),
                            Style::default().fg(TIDE_MUTED),
                        ),
                    ]));
                }
            }
            (
                " Copy Clean Code / Markdown · Alt+C · /copy (1..9 or Enter copy · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Doctor {
            selected,
            daemon_latency_ms,
        } => {
            let checks = build_doctor_rows(state, *daemon_latency_ms);
            let mut rows = Vec::new();
            let list_h = body_h.max(1);
            let skip = selected.saturating_sub(list_h.saturating_sub(2));
            for (i, chk) in checks.iter().enumerate().skip(skip).take(list_h) {
                let is_sel = i == *selected;
                let (badge, b_col) = if chk.ok {
                    ("[OK]  ", TIDE_GREEN)
                } else if chk.warn {
                    ("[WARN]", TIDE_AMBER)
                } else {
                    ("[FAIL]", ERR_TITLE_FG)
                };
                let st = if is_sel {
                    Style::default()
                        .fg(FG_BRIGHT)
                        .bg(ROW_SELECTED_BG)
                        .add_modifier(Modifier::BOLD)
                } else {
                    Style::default().fg(FG_BRIGHT)
                };
                rows.push(Line::from(vec![
                    Span::styled(
                        if is_sel { "  > " } else { "    " },
                        Style::default().fg(TIDE_CYAN),
                    ),
                    Span::styled(
                        format!("{badge} "),
                        Style::default().fg(b_col).add_modifier(Modifier::BOLD),
                    ),
                    Span::styled(format!("{:<24}", truncate_one_line(&chk.label, 23)), st),
                    Span::styled(
                        truncate_one_line(&chk.detail, width.saturating_sub(38)),
                        Style::default().fg(Color::Rgb(203, 213, 225)),
                    ),
                ]));
            }
            (
                " System Health & Diagnostics · /doctor (r re-probe · c/Enter copy report · Esc) "
                    .to_string(),
                rows,
            )
        }

        ActiveDrawer::Help => {
            let mut rows = vec![
                Line::from(vec![
                    Span::styled("  Ctrl+K / /mcp  ", Style::default().fg(TIDE_CYAN)),
                    Span::raw("4-tab MCP & Connectors Studio (OAuth, 19 presets, custom & JSON)"),
                ]),
                Line::from(vec![
                    Span::styled("  Alt+C / Alt+V  ", Style::default().fg(TIDE_CYAN)),
                    Span::raw("Alt+C copy clean code block · Alt+V paste clipboard PNG screenshot"),
                ]),
                Line::from(vec![
                    Span::styled("  Alt+D / Alt+E  ", Style::default().fg(TIDE_CYAN)),
                    Span::raw("Alt+D live mic voice dictation · Alt+E edit prompt in $EDITOR"),
                ]),
                Line::from(vec![
                    Span::styled("  Ctrl+R / Escx2 ", Style::default().fg(TIDE_CYAN)),
                    Span::raw(
                        "Ctrl+R fuzzy prompt history · Esc twice rewind · `# <rule>` AGENTS.md",
                    ),
                ]),
            ];
            if state.is_coding_app() {
                rows.push(Line::from(vec![
                    Span::styled("  Shift+Tab      ", Style::default().fg(TIDE_CYAN)),
                    Span::raw("Cycle mode (Plan -> Build -> Review) · /diff review · /permissions"),
                ]));
                rows.push(Line::from(vec![
                    Span::styled("  @git:diff / !  ", Style::default().fg(TIDE_CYAN)),
                    Span::raw("@git:diff @git:status @tree @file · !cmd shell · /init · /doctor"),
                ]));
            } else {
                rows.push(Line::from(vec![
                    Span::styled("  Studios        ", Style::default().fg(TIDE_CYAN)),
                    Span::raw("/login /model /sessions /apps /secrets /skills /kb /doctor"),
                ]));
            }
            (
                format!(
                    " {} Keyboard & Studios (Esc close) ",
                    state.app_display_name()
                ),
                rows,
            )
        }
    }
}

fn render_drawer_card(
    frame: &mut ratatui::Frame<'_>,
    area: Rect,
    state: &AppState,
    editor: &ComposerEditor,
    drawer: &ActiveDrawer,
) {
    PENDING_DRAWER_SPANS.with(|p| p.borrow_mut().clear());
    let width = area.width.saturating_sub(4) as usize;
    let body_h = area.height.saturating_sub(2) as usize;
    let (title, lines) = build_drawer_card_content(state, editor, drawer, width, body_h);
    let pending_spans = PENDING_DRAWER_SPANS.with(|p| std::mem::take(&mut *p.borrow_mut()));

    if area.width >= 16 && area.height >= 2 {
        let close_w = 10u16;
        register_click_region(
            Rect {
                x: (area.x + area.width).saturating_sub(close_w + 1),
                y: area.y,
                width: close_w,
                height: 1,
            },
            ClickAction::CloseDrawer,
        );
    }

    let inner_x = area.x.saturating_add(1);
    let inner_y = area.y.saturating_add(1);
    let inner_w = area.width.saturating_sub(2);
    let inner_end_x = inner_x.saturating_add(inner_w);
    let visible_n = lines.len().min(body_h);

    let selectable_rows: Vec<(usize, bool)> = (0..visible_n)
        .filter_map(|ri| {
            let l = &lines[ri];
            if l.spans.len() < 2 {
                return None;
            }
            let first = l.spans[0].content.as_ref();
            let is_sel = first == "  > "
                || first == " > "
                || l.spans.iter().any(|s| s.style.bg == Some(ROW_SELECTED_BG));
            if is_sel || first == "    " {
                Some((ri, is_sel))
            } else {
                None
            }
        })
        .collect();

    if let Some(sel_pos) = selectable_rows.iter().position(|(_, is_sel)| *is_sel) {
        for (list_pos, (vis_ri, _)) in selectable_rows.iter().enumerate() {
            let delta = (list_pos as isize) - (sel_pos as isize);
            register_click_region(
                Rect {
                    x: inner_x,
                    y: inner_y.saturating_add(*vis_ri as u16),
                    width: inner_w,
                    height: 1,
                },
                ClickAction::DrawerSelectRelativeRow(delta),
            );
        }
    }

    let mut used_pending = vec![false; pending_spans.len()];
    for (vis_ri, line) in lines.iter().take(visible_n).enumerate() {
        let ry = inner_y.saturating_add(vis_ri as u16);
        let key = plain_line_key(line);
        if let Some((pi, (_, hits))) = pending_spans
            .iter()
            .enumerate()
            .find(|(pi, (k, _))| !used_pending[*pi] && k == &key)
        {
            used_pending[pi] = true;
            for (x_off, pw, act) in hits {
                let rx = inner_x.saturating_add(*x_off);
                register_click_region(
                    Rect {
                        x: rx,
                        y: ry,
                        width: (*pw).min(inner_end_x.saturating_sub(rx)),
                        height: 1,
                    },
                    act.clone(),
                );
            }
        }
        if let Some(pos) = key.find("Thinking (Left/Right): ") {
            let prefix_w =
                UnicodeWidthStr::width(&key[..pos + "Thinking (Left/Right): ".len()]) as u16;
            let eff_w =
                UnicodeWidthStr::width(&key[pos + "Thinking (Left/Right): ".len()..]) as u16;
            let rx = inner_x.saturating_add(prefix_w);
            register_click_region(
                Rect {
                    x: rx,
                    y: ry,
                    width: eff_w.max(6).min(inner_end_x.saturating_sub(rx)),
                    height: 1,
                },
                ClickAction::CycleEffort,
            );
        }
    }

    let block = Block::default()
        .title(Span::styled(
            title,
            Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
        ))
        .title_top(
            Line::from(Span::styled(" [x Esc] ", Style::default().fg(TIDE_MUTED)))
                .alignment(Alignment::Right),
        )
        .borders(Borders::ALL)
        .border_type(BorderType::Rounded)
        .border_style(Style::default().fg(TIDE_CYAN))
        .style(Style::default().bg(TIDE_SURFACE));
    frame.render_widget(Paragraph::new(lines).block(block), area);
}

fn render_composer(
    frame: &mut ratatui::Frame<'_>,
    area: Rect,
    state: &AppState,
    editor: &ComposerEditor,
    intercept_mode: &PromptInterceptMode,
) {
    let accent = if state.voice_status_banner.is_some() {
        ERR_TITLE_FG
    } else {
        match intercept_mode {
            PromptInterceptMode::Normal
                if state.status != RuntimeStatus::Running && editor.text().is_empty() =>
            {
                COMPOSER_IDLE_BORDER
            }
            PromptInterceptMode::Normal => mode_accent(state),
            _ => TIDE_AMBER,
        }
    };

    let attachment_chips_title: Option<String> = if *intercept_mode == PromptInterceptMode::Normal
        && !state.pending_attachments.is_empty()
    {
        let chips = state
            .pending_attachments
            .iter()
            .map(|a| match a.size {
                Some(sz) if sz >= 1024 => format!("[+ {} · {}kB]", a.name, sz / 1024),
                _ => format!("[+ {}]", a.name),
            })
            .collect::<Vec<_>>()
            .join(" ");
        Some(format!(" {chips} (Backspace remove) "))
    } else {
        None
    };

    let title_left: Option<String> = match intercept_mode {
        PromptInterceptMode::PlanRevisionFeedback { .. } => {
            Some(" Plan revision feedback (Enter send · Esc cancel) ".into())
        }
        PromptInterceptMode::ToolDenyFeedback { .. } => {
            Some(" Deny feedback (Enter send · Esc cancel) ".into())
        }
        PromptInterceptMode::CustomQuestionAnswer { .. } => {
            Some(" Your answer (Enter send · Esc cancel) ".into())
        }
        PromptInterceptMode::ConnectorTokenInput { connector_id, .. } => Some(format!(
            " Access token for `{connector_id}` (Enter save · Esc cancel) "
        )),
        PromptInterceptMode::SteerSubagentMessage { run_label, .. } => Some(format!(
            " Steer running sub-agent `{run_label}` (Enter inject · Esc cancel) "
        )),
        PromptInterceptMode::RenameSession { .. } => {
            Some(" Rename session (Enter save · Esc cancel) ".into())
        }
        PromptInterceptMode::Normal => attachment_chips_title,
    };

    let right_hint = if state.voice_status_banner.is_some() {
        " Enter transcribe · Esc cancel "
    } else if state.status == RuntimeStatus::Running {
        " Enter queue · Esc cancel "
    } else {
        " Enter send · Alt+D voice · Alt+V img · Alt+E $EDITOR "
    };

    let mut block = Block::default()
        .borders(Borders::ALL)
        .border_type(BorderType::Rounded)
        .border_style(Style::default().fg(accent))
        .style(Style::default().bg(COMPOSER_BG));
    if let Some(tl) = title_left {
        let tl_col = if *intercept_mode == PromptInterceptMode::Normal {
            TIDE_CYAN
        } else {
            TIDE_AMBER
        };
        block = block.title(Span::styled(
            truncate_one_line(&tl, area.width.saturating_sub(6) as usize),
            Style::default().fg(tl_col).add_modifier(Modifier::BOLD),
        ));
    }
    block = block.title_bottom(
        Line::from(Span::styled(right_hint, Style::default().fg(TIDE_MUTED)))
            .alignment(Alignment::Right),
    );

    let inner = block.inner(area);
    frame.render_widget(block, area);

    if *intercept_mode == PromptInterceptMode::Normal && !state.pending_attachments.is_empty() {
        register_click_region(
            Rect {
                x: area.x.saturating_add(1),
                y: area.y,
                width: area.width.saturating_sub(2),
                height: 1,
            },
            ClickAction::RemoveLastAttachment,
        );
    }

    if area.height >= 2 && area.width >= 20 {
        let bot_y = area.y.saturating_add(area.height - 1);
        let hint_w = UnicodeWidthStr::width(right_hint) as u16;
        let hint_x = (area.x + area.width.saturating_sub(1)).saturating_sub(hint_w);
        let reg_sub = |needle: &str, act: ClickAction| {
            if let Some(off) = right_hint.find(needle) {
                register_click_region(
                    Rect {
                        x: hint_x.saturating_add(off as u16),
                        y: bot_y,
                        width: needle.len() as u16,
                        height: 1,
                    },
                    act,
                );
            }
        };
        if state.voice_status_banner.is_some() {
            reg_sub("Enter transcribe", ClickAction::FinishVoiceDictation);
            reg_sub("Esc cancel", ClickAction::CancelVoiceDictation);
        } else if state.status != RuntimeStatus::Running {
            reg_sub("Alt+D voice", ClickAction::StartVoiceDictation);
            reg_sub("Alt+V img", ClickAction::PasteClipboardImage);
            reg_sub("Alt+E $EDITOR", ClickAction::OpenExternalEditor);
        }
    }

    if inner.width < 4 || inner.height == 0 {
        return;
    }

    // Live Microphone Voice Dictation Waveform View
    if let Some((ref backend, ref waveform, secs)) = state.voice_status_banner {
        let mm = secs / 60;
        let ss = secs % 60;
        let line = Line::from(vec![
            Span::styled(
                format!(" * REC {mm:02}:{ss:02}  "),
                Style::default()
                    .fg(ERR_TITLE_FG)
                    .add_modifier(Modifier::BOLD),
            ),
            Span::styled(
                waveform.clone(),
                Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD),
            ),
            Span::styled(
                format!("  ({backend})  Speak now - press Enter to transcribe"),
                Style::default().fg(Color::Rgb(226, 232, 240)),
            ),
        ]);
        frame.render_widget(
            Paragraph::new(vec![line]).style(Style::default().bg(COMPOSER_BG)),
            inner,
        );
        return;
    }

    let text_width = inner.width.saturating_sub(2) as usize;
    let app_name = state.app_display_name();
    let placeholder = match intercept_mode {
        PromptInterceptMode::Normal if state.status == RuntimeStatus::Running => {
            "Queue a follow-up message...".to_string()
        }
        PromptInterceptMode::Normal if state.is_coding_app() => {
            format!("Ask {app_name}, @git:diff, @file, !shell, #rule, or / for commands...")
        }
        PromptInterceptMode::Normal => {
            format!("Message {app_name}, or / for commands...")
        }
        _ => "Type value...".to_string(),
    };

    if editor.text().is_empty() {
        register_click_region(
            inner,
            ClickAction::FocusComposerArea {
                inner_x: inner.x,
                inner_y: inner.y,
                text_width,
                scroll_y: 0,
            },
        );
        let line = Line::from(vec![
            Span::styled(
                "> ",
                Style::default()
                    .fg(accent)
                    .bg(COMPOSER_BG)
                    .add_modifier(Modifier::BOLD),
            ),
            Span::styled(
                placeholder,
                Style::default()
                    .fg(Color::Rgb(100, 116, 139))
                    .bg(COMPOSER_BG),
            ),
        ]);
        frame.render_widget(
            Paragraph::new(vec![line]).style(Style::default().bg(COMPOSER_BG)),
            inner,
        );
        frame.set_cursor_position((inner.x + 2, inner.y));
        return;
    }

    let ghost = if *intercept_mode == PromptInterceptMode::Normal {
        active_slash_ghost_completion(state, editor)
    } else {
        None
    };

    let wrapped = compute_wrapped_editor_lines(editor.text(), text_width);
    let (cursor_row, cursor_col) =
        compute_cursor_grid_pos(editor.text(), editor.cursor(), text_width);
    let visible_h = inner.height as usize;
    let scroll_y = if cursor_row >= visible_h {
        cursor_row - visible_h + 1
    } else {
        0
    };

    let mut rendered_lines = Vec::with_capacity(visible_h);
    let total_wrapped = wrapped.len();
    for (idx, row_str) in wrapped.iter().enumerate().skip(scroll_y).take(visible_h) {
        let prefix = if idx == 0 {
            Span::styled(
                "> ",
                Style::default().fg(accent).add_modifier(Modifier::BOLD),
            )
        } else {
            Span::styled("· ", Style::default().fg(FG_DIM))
        };
        let mut row_spans = vec![
            prefix,
            Span::styled(row_str.clone(), Style::default().fg(FG_BRIGHT)),
        ];
        if idx + 1 == total_wrapped {
            if let Some((ref suffix, ref desc)) = ghost {
                let used = UnicodeWidthStr::width(row_str.as_str())
                    + UnicodeWidthStr::width(suffix.as_str());
                row_spans.push(Span::styled(
                    suffix.clone(),
                    Style::default().fg(Color::Rgb(100, 116, 139)),
                ));
                let rem = text_width.saturating_sub(used + 4);
                if rem > 10 {
                    row_spans.push(Span::styled(
                        format!("  · {}", truncate_one_line(desc, rem)),
                        Style::default().fg(FG_DIM),
                    ));
                }
            }
        }
        rendered_lines.push(Line::from(row_spans));
    }
    register_click_region(
        inner,
        ClickAction::FocusComposerArea {
            inner_x: inner.x,
            inner_y: inner.y,
            text_width,
            scroll_y,
        },
    );
    frame.render_widget(
        Paragraph::new(rendered_lines).style(Style::default().bg(COMPOSER_BG)),
        inner,
    );

    let cx = (inner.x + 2 + cursor_col as u16).min(inner.x + inner.width.saturating_sub(1));
    let cy =
        (inner.y + (cursor_row - scroll_y) as u16).min(inner.y + inner.height.saturating_sub(1));
    frame.set_cursor_position((cx, cy));
}

fn render_status_bar(frame: &mut ratatui::Frame<'_>, area: Rect, state: &AppState) {
    if area.height == 0 {
        return;
    }
    let accent = mode_accent(state);
    let orb = TIDE_ORB_FRAMES[state.orb_tick % TIDE_ORB_FRAMES.len()];
    let is_coding = state.is_coding_app();

    let badge_text = if !state.mode.is_empty() && !state.available_modes().is_empty() {
        let lbl = state
            .active_mode_spec()
            .and_then(|m| m.label)
            .unwrap_or_else(|| state.mode.clone());
        format!(" {} ", lbl.to_uppercase())
    } else {
        format!(" {} ", state.app_display_name())
    };

    let mut left_items: Vec<(Span<'static>, Option<ClickAction>)> = vec![(
        Span::styled(
            badge_text,
            Style::default()
                .fg(FG_ON_ACCENT)
                .bg(accent)
                .add_modifier(Modifier::BOLD),
        ),
        Some(ClickAction::CycleMode),
    )];

    if is_coding {
        left_items.push((Span::styled(" ", Style::default().bg(STATUS_BAR_BG)), None));
        left_items.push((
            Span::styled(
                format!(" {} ", abbreviate_workdir(&state.workdir)),
                Style::default()
                    .fg(Color::Rgb(203, 213, 225))
                    .bg(PILL_INACTIVE_BG),
            ),
            Some(ClickAction::OpenWorkdirDrawer),
        ));
        if let Some(ref b) = state.git_branch {
            left_items.push((Span::styled(" ", Style::default().bg(STATUS_BAR_BG)), None));
            left_items.push((
                Span::styled(
                    format!(" git:{b}"),
                    Style::default()
                        .fg(TIDE_CYAN)
                        .bg(PILL_INACTIVE_BG)
                        .add_modifier(Modifier::BOLD),
                ),
                Some(ClickAction::OpenDiffDrawer),
            ));
            let (_, g_add, g_del) = state.git_diff_stat;
            if g_add > 0 || g_del > 0 {
                left_items.push((
                    Span::styled(
                        format!(" +{g_add}"),
                        Style::default().fg(TIDE_GREEN).bg(PILL_INACTIVE_BG),
                    ),
                    Some(ClickAction::OpenDiffDrawer),
                ));
                left_items.push((
                    Span::styled(
                        format!(" -{g_del}"),
                        Style::default().fg(ERR_TITLE_FG).bg(PILL_INACTIVE_BG),
                    ),
                    Some(ClickAction::OpenDiffDrawer),
                ));
            }
            left_items.push((
                Span::styled(" ", Style::default().bg(PILL_INACTIVE_BG)),
                Some(ClickAction::OpenDiffDrawer),
            ));
        }
        left_items.push((Span::styled(" ", Style::default().bg(STATUS_BAR_BG)), None));
    } else {
        left_items.push((Span::styled(" ", Style::default().bg(STATUS_BAR_BG)), None));
    }

    let model_badge = if state.model.trim().is_empty() {
        " ◆ no model ".to_string()
    } else {
        format!(" ◆ {} ", state.model)
    };
    left_items.push((
        Span::styled(
            model_badge,
            Style::default()
                .fg(Color::Rgb(226, 232, 240))
                .bg(PILL_INACTIVE_BG)
                .add_modifier(Modifier::BOLD),
        ),
        Some(ClickAction::OpenModelsDrawer),
    ));
    if !state.reasoning_effort.is_empty() {
        left_items.push((
            Span::styled(
                format!(" {} ", state.reasoning_effort),
                Style::default().fg(KBD_FG).bg(KBD_BG),
            ),
            Some(ClickAction::CycleEffort),
        ));
    }
    if let Some(notice) = state.active_notice() {
        left_items.push((Span::styled("  ", Style::default().bg(STATUS_BAR_BG)), None));
        left_items.push((
            Span::styled(
                notice.to_string(),
                Style::default()
                    .fg(TIDE_CYAN)
                    .bg(STATUS_BAR_BG)
                    .add_modifier(Modifier::BOLD),
            ),
            None,
        ));
    } else if state.status == RuntimeStatus::Idle {
        left_items.push((Span::styled("  ", Style::default().bg(STATUS_BAR_BG)), None));
        left_items.push((
            Span::styled(" / ", Style::default().fg(KBD_FG).bg(KBD_BG)),
            Some(ClickAction::OpenControlCenter),
        ));
        left_items.push((
            Span::styled(" menu  ", Style::default().fg(TIDE_MUTED).bg(STATUS_BAR_BG)),
            Some(ClickAction::OpenControlCenter),
        ));
        left_items.push((
            Span::styled(" Ctrl+G ", Style::default().fg(KBD_FG).bg(KBD_BG)),
            Some(ClickAction::OpenControlCenter),
        ));
        left_items.push((
            Span::styled(" config", Style::default().fg(TIDE_MUTED).bg(STATUS_BAR_BG)),
            Some(ClickAction::OpenControlCenter),
        ));
    }

    let mut right_items: Vec<(Span<'static>, Option<ClickAction>)> = Vec::new();
    let missing_conns = state.missing_required_connectors().len();
    if missing_conns > 0 {
        right_items.push((
            Span::styled(
                format!(" ! {missing_conns} conn "),
                Style::default()
                    .fg(TIDE_AMBER)
                    .bg(Color::Rgb(42, 30, 14))
                    .add_modifier(Modifier::BOLD),
            ),
            Some(ClickAction::OpenConnectorsDrawer),
        ));
        right_items.push((Span::styled(" ", Style::default().bg(STATUS_BAR_BG)), None));
    }
    let (bg_cnt, sub_cnt) = state.active_background_counts();
    if sub_cnt > 0 || bg_cnt > 0 {
        right_items.push((
            Span::styled(
                format!(" {orb} {}bg/{}sub ", bg_cnt, sub_cnt),
                Style::default().fg(TIDE_CYAN).bg(PILL_INACTIVE_BG),
            ),
            Some(ClickAction::OpenBackgroundDrawer),
        ));
        right_items.push((Span::styled(" ", Style::default().bg(STATUS_BAR_BG)), None));
    }
    let unread_count = state
        .unread_conversations
        .iter()
        .filter(|id| state.conversation_id.as_deref() != Some(id.as_str()))
        .count();
    if unread_count > 0 {
        right_items.push((
            Span::styled(
                format!(" * {unread_count} unread "),
                Style::default()
                    .fg(TIDE_BLUE)
                    .bg(PILL_INACTIVE_BG)
                    .add_modifier(Modifier::BOLD),
            ),
            Some(ClickAction::OpenSessionsDrawer),
        ));
        right_items.push((Span::styled(" ", Style::default().bg(STATUS_BAR_BG)), None));
    }

    if let Some(ref cw) = state.context_window {
        let max_tok = cw.limit.or(cw.max_tokens).unwrap_or(128_000);
        let pct = cw
            .ratio
            .map(|r| (r * 100.0).round() as u64)
            .unwrap_or_else(|| {
                if max_tok > 0 {
                    (cw.used_tokens * 100) / max_tok
                } else {
                    0
                }
            });
        let filled = ((pct.min(100) as usize * 5) + 19) / 100;
        let bar = format!(
            "{}{}",
            "▰".repeat(filled.min(5)),
            "▱".repeat(5usize.saturating_sub(filled.min(5)))
        );
        let color = context_pressure_color(pct);
        right_items.push((
            Span::styled(
                format!(" {bar} {pct}% · {} ", format_tokens(cw.used_tokens)),
                Style::default().fg(color).bg(PILL_INACTIVE_BG),
            ),
            Some(ClickAction::OpenContextDrawer),
        ));
    } else {
        right_items.push((
            Span::styled(
                " ▱▱▱▱▱ 0% · /context ",
                Style::default().fg(TIDE_MUTED).bg(PILL_INACTIVE_BG),
            ),
            Some(ClickAction::OpenContextDrawer),
        ));
    }

    let right_spans: Vec<Span<'static>> = right_items.iter().map(|(s, _)| s.clone()).collect();
    let right_line = Line::from(right_spans).alignment(Alignment::Right);
    let total_right_w = right_line.width() as u16;
    let right_w = (total_right_w + 2).clamp(16, 42);
    let cols = Layout::default()
        .direction(Direction::Horizontal)
        .constraints([Constraint::Min(20), Constraint::Length(right_w)])
        .split(area);

    let mut left_spans = Vec::with_capacity(left_items.len());
    let mut lx = cols[0].x;
    let left_end = cols[0].x.saturating_add(cols[0].width);
    for (sp, act) in left_items {
        let sw = UnicodeWidthStr::width(sp.content.as_ref()) as u16;
        if let Some(a) = act {
            if lx < left_end {
                register_click_region(
                    Rect {
                        x: lx,
                        y: cols[0].y,
                        width: sw.min(left_end.saturating_sub(lx)),
                        height: 1,
                    },
                    a,
                );
            }
        }
        lx = lx.saturating_add(sw);
        left_spans.push(sp);
    }

    let mut rx = (cols[1].x + cols[1].width).saturating_sub(total_right_w);
    let right_end = cols[1].x.saturating_add(cols[1].width);
    for (sp, act) in right_items {
        let sw = UnicodeWidthStr::width(sp.content.as_ref()) as u16;
        if let Some(a) = act {
            if rx < right_end {
                register_click_region(
                    Rect {
                        x: rx,
                        y: cols[1].y,
                        width: sw.min(right_end.saturating_sub(rx)),
                        height: 1,
                    },
                    a,
                );
            }
        }
        rx = rx.saturating_add(sw);
    }

    frame.render_widget(
        Block::default().style(Style::default().bg(STATUS_BAR_BG)),
        area,
    );
    frame.render_widget(
        Paragraph::new(Line::from(left_spans)).style(Style::default().bg(STATUS_BAR_BG)),
        cols[0],
    );
    frame.render_widget(
        Paragraph::new(right_line).style(Style::default().bg(STATUS_BAR_BG)),
        cols[1],
    );
}

fn short_category_tag(cat: &str) -> (&'static str, Color) {
    match cat {
        "MCP" => ("MCP ", TIDE_GREEN),
        "Code & Git" => ("CODE", TIDE_CYAN),
        "Model" => ("MODL", TIDE_PURPLE),
        "Memory" => ("MEM ", TIDE_AMBER),
        "Account" => ("ACCT", TIDE_BLUE),
        _ => ("SESS", TIDE_MUTED),
    }
}

fn build_slash_popup_lines(
    matches: &[SlashCommandSpec],
    selected: usize,
    category_idx: usize,
    show_category_bar: bool,
    max_rows: usize,
    avail_width: usize,
) -> Vec<Line<'static>> {
    let mut out = Vec::new();
    if show_category_bar {
        let mut cat_spans = vec![Span::raw(" ")];
        for (ci, name) in SLASH_CATEGORIES.iter().enumerate() {
            if ci > 0 {
                cat_spans.push(Span::raw(" "));
            }
            if ci == category_idx {
                cat_spans.push(Span::styled(
                    format!(" {name} "),
                    Style::default()
                        .fg(FG_ON_ACCENT)
                        .bg(TIDE_CYAN)
                        .add_modifier(Modifier::BOLD),
                ));
            } else {
                cat_spans.push(Span::styled(
                    format!(" {name} "),
                    Style::default()
                        .fg(Color::Rgb(160, 174, 192))
                        .bg(PILL_INACTIVE_BG),
                ));
            }
        }
        out.push(Line::from(cat_spans));
    }

    if matches.is_empty() {
        out.push(Line::from(Span::styled(
            "   No commands in this category.",
            Style::default().fg(TIDE_MUTED),
        )));
        return out;
    }

    let list_budget = max_rows.saturating_sub(out.len()).max(3);
    let sel = selected.min(matches.len() - 1);
    let win = list_budget.min(matches.len());
    let half = win / 2;
    let start = if sel <= half {
        0
    } else if sel + (win - half) >= matches.len() {
        matches.len().saturating_sub(win)
    } else {
        sel - half
    };

    for (i, m) in matches.iter().enumerate().skip(start).take(win) {
        let is_sel = i == sel;
        let row_bg = if is_sel { Some(ROW_SELECTED_BG) } else { None };
        let (cat_tag, cat_col) = short_category_tag(m.category);
        let mut base_cmd = if is_sel {
            Style::default().fg(TIDE_CYAN).add_modifier(Modifier::BOLD)
        } else {
            Style::default().fg(FG_BRIGHT)
        };
        let mut cat_st = Style::default().fg(cat_col).add_modifier(Modifier::BOLD);
        let mut desc_st = if is_sel {
            Style::default().fg(FG_BRIGHT)
        } else {
            Style::default().fg(TIDE_MUTED)
        };
        let mut badge_st = Style::default().fg(TIDE_GREEN);
        let mut key_st = Style::default().fg(TIDE_CYAN);
        if let Some(bg) = row_bg {
            base_cmd = base_cmd.bg(bg);
            cat_st = cat_st.bg(bg);
            desc_st = desc_st.bg(bg);
            badge_st = badge_st.bg(bg);
            key_st = key_st.bg(bg);
        }

        let cat_str = format!("[{cat_tag}] ");
        let badge_str = m
            .badge
            .as_deref()
            .filter(|b| !b.is_empty())
            .map(|b| format!("({}) ", truncate_one_line(b, 18)))
            .unwrap_or_default();
        let key_str = if m.shortcut.is_empty() {
            String::new()
        } else {
            format!("  {} ", m.shortcut)
        };
        let cat_w = UnicodeWidthStr::width(cat_str.as_str());
        let badge_w = UnicodeWidthStr::width(badge_str.as_str());
        let key_w = UnicodeWidthStr::width(key_str.as_str());
        let used = 16 + cat_w + badge_w + key_w;
        let desc_budget = avail_width.saturating_sub(used + 1).max(12);
        let desc_trunc = truncate_one_line(&m.description, desc_budget);
        let desc_w = UnicodeWidthStr::width(desc_trunc.as_str());
        let pad_len = avail_width.saturating_sub(used + desc_w);

        out.push(Line::from(vec![
            Span::styled(if is_sel { " > " } else { "   " }, base_cmd),
            Span::styled(format!("{:<13}", m.command), base_cmd),
            Span::styled(cat_str, cat_st),
            Span::styled(badge_str, badge_st),
            Span::styled(desc_trunc, desc_st),
            Span::styled(" ".repeat(pad_len), desc_st),
            Span::styled(key_str, key_st),
        ]));
    }
    out
}

fn build_mention_popup_lines(
    items: &[(String, String)],
    selected: usize,
    avail_width: usize,
) -> Vec<Line<'static>> {
    let sel = selected.min(items.len().saturating_sub(1));
    items
        .iter()
        .enumerate()
        .map(|(i, (token, desc))| {
            let is_sel = i == sel;
            let st = if is_sel {
                Style::default()
                    .fg(TIDE_CYAN)
                    .bg(ROW_SELECTED_BG)
                    .add_modifier(Modifier::BOLD)
            } else {
                Style::default().fg(FG_BRIGHT)
            };
            let desc_st = if is_sel {
                Style::default().fg(FG_BRIGHT).bg(ROW_SELECTED_BG)
            } else {
                Style::default().fg(TIDE_MUTED)
            };
            if desc.is_empty() {
                let used = 4 + UnicodeWidthStr::width(token.as_str());
                let pad = " ".repeat(avail_width.saturating_sub(used));
                Line::from(vec![
                    Span::styled(if is_sel { " > @" } else { "   @" }, st),
                    Span::styled(token.clone(), st),
                    Span::styled(pad, st),
                ])
            } else {
                let left_col = format!("{:<16}", token);
                let left_w = 4 + UnicodeWidthStr::width(left_col.as_str()) + 6;
                let d_trunc = truncate_one_line(desc, avail_width.saturating_sub(left_w + 1));
                let pad = " ".repeat(
                    avail_width.saturating_sub(left_w + UnicodeWidthStr::width(d_trunc.as_str())),
                );
                let tag_st = if is_sel {
                    Style::default()
                        .fg(TIDE_GREEN)
                        .bg(ROW_SELECTED_BG)
                        .add_modifier(Modifier::BOLD)
                } else {
                    Style::default().fg(TIDE_GREEN)
                };
                Line::from(vec![
                    Span::styled(if is_sel { " > @" } else { "   @" }, st),
                    Span::styled(left_col, st),
                    Span::styled("[CTX] ", tag_st),
                    Span::styled(d_trunc, desc_st),
                    Span::styled(pad, desc_st),
                ])
            }
        })
        .collect()
}

fn compute_wrapped_editor_lines(text: &str, max_w: usize) -> Vec<String> {
    let width = max_w.max(8);
    let mut rows = Vec::new();
    for logical in text.split('\n') {
        if logical.is_empty() {
            rows.push(String::new());
            continue;
        }
        let mut cur = String::new();
        let mut cur_w = 0usize;
        for ch in logical.chars() {
            let s = ch.to_string();
            let cw = UnicodeWidthStr::width(s.as_str()).max(1);
            if cur_w + cw > width && !cur.is_empty() {
                rows.push(std::mem::take(&mut cur));
                cur_w = 0;
            }
            cur.push(ch);
            cur_w += cw;
        }
        rows.push(cur);
    }
    if rows.is_empty() {
        rows.push(String::new());
    }
    rows
}

fn compute_cursor_grid_pos(text: &str, cursor_byte: usize, max_w: usize) -> (usize, usize) {
    let width = max_w.max(8);
    let prefix = &text[..cursor_byte.min(text.len())];
    let mut row = 0usize;
    let mut col = 0usize;
    for (l_idx, logical) in prefix.split('\n').enumerate() {
        if l_idx > 0 {
            row += 1;
            col = 0;
        }
        for ch in logical.chars() {
            let s = ch.to_string();
            let cw = UnicodeWidthStr::width(s.as_str()).max(1);
            if col + cw > width {
                row += 1;
                col = 0;
            }
            col += cw;
        }
    }
    (row, col)
}

pub(crate) fn compute_byte_from_grid_pos(
    text: &str,
    target_row: usize,
    target_col: usize,
    max_w: usize,
) -> usize {
    let width = max_w.max(8);
    let mut row = 0usize;
    let mut col = 0usize;
    for (byte_idx, ch) in text.char_indices() {
        if row > target_row || (row == target_row && col >= target_col) {
            return byte_idx;
        }
        if ch == '\n' {
            if row == target_row {
                return byte_idx;
            }
            row += 1;
            col = 0;
            continue;
        }
        let s = ch.to_string();
        let cw = UnicodeWidthStr::width(s.as_str()).max(1);
        if col + cw > width {
            if row == target_row {
                return byte_idx;
            }
            row += 1;
            col = 0;
        }
        if row == target_row && col + cw > target_col {
            return byte_idx;
        }
        col += cw;
    }
    text.len()
}

#[cfg(test)]
mod tests {
    use std::collections::BTreeSet;
    use std::time::Instant;

    use super::*;
    use crate::state::{sanitize_provider_error, ToolStepRecord};

    fn line_text(line: &Line<'_>) -> String {
        line.spans.iter().map(|s| s.content.as_ref()).collect()
    }

    #[test]
    fn welcome_user_bubble_rollup_and_error_cards_align_exact_columns() {
        let _ = AppState::new(
            "http://127.0.0.1:18920/v1".into(),
            "tide-build".into(),
            "/home/paul/sandbox/app".into(),
            Some("main".into()),
            "qwen2.5:7b".into(),
            "build".into(),
            BTreeSet::new(),
        );

        let mut turn = TurnRecord::new(Some(
            "Refactor the terminal interface so it matches the desktop layout cleanly.".into(),
        ));
        turn.steps.push(AgentStepItem::Tool(ToolStepRecord {
            id: "call_1".into(),
            name: "fs.edit".into(),
            label: "Edit src/tui_render.rs".into(),
            server: None,
            detail: None,
            progress_tail: None,
            progress_lines: Vec::new(),
            live_tokens: None,
            output_preview: None,
            diff: Some("@@ -10,1 +10,1 @@\n-old line\n+new line".into()),
            error: None,
            additions: 1,
            deletions: 1,
            file_path: Some("src/tui_render.rs".into()),
            shell_command: None,
            scope_detail: None,
            args_preview: None,
            change_kind: Some(FileChangeKind::Modified),
            screen_uri: None,
            status: StepStatus::Completed,
            started_at: Instant::now(),
            duration_ms: Some(240),
            expanded: false,
        }));
        let (title, msg, _) = sanitize_provider_error(
            "",
            "This request requires more credits, or fewer max_tokens. You requested up to 8192 tokens, but can only afford 1135. To increase, visit https://openrouter.ai/settings/credits",
        );
        turn.status = TurnLifecycle::Errored;
        turn.error_title = Some(title);
        turn.error_message = Some(msg);

        let rendered_expanded = render_completed_turn_lines(&turn, 88, true, true);
        let joined = rendered_expanded
            .iter()
            .map(line_text)
            .collect::<Vec<_>>()
            .join("\n");
        assert!(!joined.contains("Turn interrupted"));
        assert!(joined.contains("Not enough credit"));

        // Verify every framed box row (`╭`, `├`, `│`, `╰`) in the output has identical column width
        let box_widths: Vec<usize> = rendered_expanded
            .iter()
            .filter(|l| {
                let txt = line_text(l);
                txt.starts_with("  ╭")
                    || txt.starts_with("  ├")
                    || txt.starts_with("  │")
                    || txt.starts_with("  ╰")
            })
            .map(|l| spans_visual_width(&l.spans))
            .collect();
        assert!(!box_widths.is_empty());
        assert!(
            box_widths.windows(2).all(|w| w[0] == w[1]),
            "Mismatched framed card widths: {box_widths:?}"
        );

        // Verify full-width right-edge extension on wide terminals (e.g. 160 columns)
        let wide_w = 160usize;
        let wide_user = render_user_prompt_card("Hello Tide Build", &[], wide_w);
        assert!(wide_user
            .iter()
            .all(|l| spans_visual_width(&l.spans) == wide_w));
        let wide_collapsed = render_completed_turn_lines(&turn, wide_w, true, false);
        for l in wide_collapsed.iter().filter(|l| !l.spans.is_empty()) {
            assert_eq!(spans_visual_width(&l.spans), wide_w);
        }
    }

    #[test]
    fn renders_all_upgraded_slash_studios_cleanly() {
        use crate::protocol::TideConnector;
        use crate::state::{McpCustomFormState, McpSecretModal, McpSecretTarget};
        use std::collections::BTreeSet;

        let mut state = AppState::new(
            "http://127.0.0.1:18920".into(),
            "tide-build".into(),
            "/home/paul/sandbox/app".into(),
            Some("main".into()),
            "qwen2.5:7b".into(),
            "build".into(),
            BTreeSet::new(),
        );
        state.gh_cli_login = Some("paul".into());
        state.connectors.push(TideConnector {
            id: "github".into(),
            provider: "github".into(),
            status: "connected".into(),
            required: false,
            kind: "mcp".into(),
            mode: "oauth".into(),
        });
        state
            .app_secrets
            .insert("DATABASE_URL".into(), "********".into());

        // 1. MCP Studio Tab 0 (App Connectors with GitHub CLI + OAuth pills)
        let mut ed = ComposerEditor::new();
        ed.load_history(vec!["Refactor auth middleware".into()]);
        let (t0, r0) = build_drawer_card_content(
            &state,
            &ed,
            &ActiveDrawer::Connectors {
                tab: 0,
                selected: 0,
                action_idx: 1,
                catalog_cat: 0,
                catalog_query: String::new(),
                catalog_searching: false,
                custom_form: McpCustomFormState::default(),
                secret_modal: None,
            },
            100,
            14,
        );
        let j0 = r0.iter().map(line_text).collect::<Vec<_>>().join("\n");
        assert!(t0.contains("/mcp"));
        assert!(j0.contains("Connect Browser (OAuth)"));
        assert!(j0.contains("Use gh CLI (@paul)"));
        assert!(j0.contains("[CONNECTED]"));

        // 2. MCP Studio Tab 2 (19-preset Marketplace Catalog)
        let (_, r2) = build_drawer_card_content(
            &state,
            &ed,
            &ActiveDrawer::Connectors {
                tab: 2,
                selected: 0,
                action_idx: 0,
                catalog_cat: 0,
                catalog_query: String::new(),
                catalog_searching: false,
                custom_form: McpCustomFormState::default(),
                secret_modal: None,
            },
            100,
            14,
        );
        let j2 = r2.iter().map(line_text).collect::<Vec<_>>().join("\n");
        assert!(j2.contains("Linear"));
        assert!(j2.contains("1-Click"));

        // 3. MCP Studio Inline Secret Modal (masked input)
        let (_, r_sec) = build_drawer_card_content(
            &state,
            &ed,
            &ActiveDrawer::Connectors {
                tab: 0,
                selected: 0,
                action_idx: 0,
                catalog_cat: 0,
                catalog_query: String::new(),
                catalog_searching: false,
                custom_form: McpCustomFormState::default(),
                secret_modal: Some(McpSecretModal {
                    target: McpSecretTarget::NativeConnector {
                        connector_id: "linear".into(),
                    },
                    title: "CONNECT LINEAR".into(),
                    label: "API Key".into(),
                    placeholder: "lin_api_...".into(),
                    value: "lin_api_secret123".into(),
                    mask_value: true,
                }),
            },
            100,
            14,
        );
        let j_sec = r_sec.iter().map(line_text).collect::<Vec<_>>().join("\n");
        assert!(!j_sec.contains("lin_api_secret123"));
        assert!(j_sec.contains("*****************"));

        // 4. Account Studio + Sealed Secrets + Doctor + HistorySearch + Ghost Completion
        let (_, r_acc) = build_drawer_card_content(
            &state,
            &ed,
            &ActiveDrawer::Account {
                selected_action: 0,
                inline_form: None,
            },
            100,
            14,
        );
        assert!(r_acc
            .iter()
            .map(line_text)
            .any(|l| l.contains("Connect a TideRT runtime")));

        let (_, r_secrets) = build_drawer_card_content(
            &state,
            &ed,
            &ActiveDrawer::Secrets {
                selected: 0,
                editing: None,
            },
            100,
            14,
        );
        assert!(r_secrets
            .iter()
            .map(line_text)
            .any(|l| l.contains("{{secret.DATABASE_URL}}")));

        let (_, r_doc) = build_drawer_card_content(
            &state,
            &ed,
            &ActiveDrawer::Doctor {
                selected: 0,
                daemon_latency_ms: Some(4),
            },
            100,
            14,
        );
        assert!(r_doc
            .iter()
            .map(line_text)
            .any(|l| l.contains("healthy (4ms)")));

        let (_, r_hist) = build_drawer_card_content(
            &state,
            &ed,
            &ActiveDrawer::HistorySearch {
                query: "auth".into(),
                selected: 0,
            },
            100,
            14,
        );
        assert!(r_hist
            .iter()
            .map(line_text)
            .any(|l| l.contains("Refactor auth middleware")));

        ed.set_text("/doc");
        let (ghost_suffix, _) =
            active_slash_ghost_completion(&state, &ed).expect("ghost completion for /doc");
        assert_eq!(ghost_suffix, "tor");
    }

    #[test]
    fn desktop_turn_anchor_pins_prompt_at_top_and_hides_pure_reasoning_steps() {
        use crate::state::ReasoningStepRecord;
        use ratatui::backend::TestBackend;
        use ratatui::Terminal;
        use std::collections::BTreeSet;

        let mut state = AppState::new(
            "http://127.0.0.1:18920/v1".into(),
            "tide-build".into(),
            "/home/paul/sandbox/app".into(),
            Some("main".into()),
            "qwen2.5:7b".into(),
            "build".into(),
            BTreeSet::new(),
        );

        // 1. First completed turn with reasoning ONLY (zero tools) -> NO `+ 1 step` / `action` pill!
        let mut t1 = TurnRecord::new(Some("Hello".into()));
        t1.steps.push(AgentStepItem::Reasoning(ReasoningStepRecord {
            text: "User greeted me, respond politely.".into(),
            streaming: false,
            started_at: Instant::now(),
            duration_ms: Some(420),
        }));
        t1.lead_in_text = "Hello Paul! How can I help you today?".into();
        t1.status = TurnLifecycle::Completed;
        state.turns.push(t1);

        let t1_lines = render_completed_turn_lines(&state.turns[0], 100, true, false);
        let t1_joined = t1_lines
            .iter()
            .map(line_text)
            .collect::<Vec<_>>()
            .join("\n");
        assert!(t1_joined.contains("Hello Paul!"));
        assert!(
            !t1_joined.contains("Ctrl+O"),
            "Pure reasoning chat turn must not show a step rollup pill: {t1_joined}"
        );

        // 2. Dispatching a second turn (`start_optimistic_turn_with_attachments`) anchors Turn 2 at row 1
        // of the chat stage, pushing Turn 1 & the Welcome Banner above the viewport and leaving open space below!
        state.start_optimistic_turn_with_attachments(
            "Explain the streaming module architecture".into(),
            Vec::new(),
        );
        assert!(state.anchor_latest_turn);

        let ed = ComposerEditor::new();
        let mut term = Terminal::new(TestBackend::new(100, 30)).unwrap();
        term.draw(|f| render_inline_ui(f, &state, &ed, &PromptInterceptMode::Normal))
            .unwrap();

        let row1: String = (0..100)
            .map(|x| term.backend().buffer()[(x, 1)].symbol())
            .collect();
        assert!(
            row1.contains("Explain the streaming module architecture"),
            "Expected latest user prompt anchored right at top row 1, got: {row1:?}"
        );

        // 3. Stream several lines of assistant response -> user prompt stays pinned at the EXACT same top row 1!
        if let Some(last) = state.turns.last_mut() {
            last.lead_in_text = "Here is the three-layer architecture:\n\n1. Fullscreen stage\n2. Top anchor\n3. Live streaming".into();
        }
        term.draw(|f| render_inline_ui(f, &state, &ed, &PromptInterceptMode::Normal))
            .unwrap();
        let row1_after: String = (0..100)
            .map(|x| term.backend().buffer()[(x, 1)].symbol())
            .collect();
        assert!(
            row1_after.contains("Explain the streaming module architecture"),
            "User prompt must not jump vertically while streaming into open space: {row1_after:?}"
        );

        // 4. Every single cell of the 100x30 viewport MUST have an explicit 24-bit TrueColor RGB background
        // (zero `Color::Reset` bleed from Ubuntu purple / macOS white / arbitrary terminal themes!).
        let buf = term.backend().buffer();
        for y in 0..30 {
            for x in 0..100 {
                assert!(
                    matches!(buf[(x, y)].bg, Color::Rgb(_, _, _)),
                    "Cell ({x}, {y}) leaked non-TrueColor bg: {:?}",
                    buf[(x, y)].bg
                );
            }
        }
    }

    #[test]
    fn clicking_rollup_and_tool_row_registers_exact_actions() {
        use ratatui::backend::TestBackend;
        use ratatui::Terminal;
        use std::collections::BTreeSet;

        let mut state = AppState::new(
            "http://127.0.0.1:18920/v1".into(),
            "tide-build".into(),
            "/home/paul/sandbox/app".into(),
            Some("main".into()),
            "qwen2.5:7b".into(),
            "build".into(),
            BTreeSet::new(),
        );

        let mut turn = TurnRecord::new(Some("Inspect Cargo.toml".into()));
        turn.steps.push(AgentStepItem::Tool(ToolStepRecord {
            id: "call_read".into(),
            name: "fs.read".into(),
            label: "Read Cargo.toml".into(),
            server: None,
            detail: None,
            progress_tail: None,
            progress_lines: Vec::new(),
            live_tokens: None,
            output_preview: Some("line1\nline2\nline3\nline4\nline5".into()),
            diff: None,
            error: None,
            additions: 0,
            deletions: 0,
            file_path: Some("Cargo.toml".into()),
            shell_command: None,
            scope_detail: Some("L1-5".into()),
            args_preview: None,
            change_kind: None,
            screen_uri: None,
            status: StepStatus::Completed,
            started_at: Instant::now(),
            duration_ms: Some(35),
            expanded: false,
        }));
        turn.trailing_text = "Done reading Cargo.toml.".into();
        turn.status = TurnLifecycle::Completed;
        state.turns.push(turn);

        let ed = ComposerEditor::new();
        let mut term = Terminal::new(TestBackend::new(100, 26)).unwrap();
        term.draw(|f| render_inline_ui(f, &state, &ed, &PromptInterceptMode::Normal))
            .unwrap();

        // Find the rendered rollup row (`Click / Ctrl+O`) and verify left-click resolves to ToggleTurnRollup(0)
        let rollup_y = (0..22u16)
            .find(|&y| {
                let s: String = (0..100)
                    .map(|x| term.backend().buffer()[(x, y)].symbol())
                    .collect();
                s.contains("Read Cargo.toml") && s.contains("Ctrl+O")
            })
            .expect("collapsed rollup row visible");
        assert!(matches!(
            hit_test_click(10, rollup_y),
            Some(ClickAction::ToggleTurnRollup(0))
        ));

        // Expand turn 0 inline -> verify individual tool call row resolves to ToggleToolStepDetail
        state.turns[0].expanded_override = Some(true);
        term.draw(|f| render_inline_ui(f, &state, &ed, &PromptInterceptMode::Normal))
            .unwrap();
        let tool_y = (0..22u16)
            .find(|&y| {
                let s: String = (0..100)
                    .map(|x| term.backend().buffer()[(x, y)].symbol())
                    .collect();
                s.contains("[5 lines]")
            })
            .expect("compact foldable tool row visible");
        assert!(matches!(
            hit_test_click(12, tool_y),
            Some(ClickAction::ToggleToolStepDetail {
                turn_idx: 0,
                step_idx: 0
            })
        ));

        // Expand the individual tool step -> verify all 5 lines unfold inside the card
        if let AgentStepItem::Tool(ref mut t) = state.turns[0].steps[0] {
            t.expanded = true;
        }
        term.draw(|f| render_inline_ui(f, &state, &ed, &PromptInterceptMode::Normal))
            .unwrap();
        let all_screen: String = (0..22u16)
            .map(|y| {
                (0..100)
                    .map(|x| term.backend().buffer()[(x, y)].symbol())
                    .collect::<String>()
            })
            .collect::<Vec<_>>()
            .join("\n");
        assert!(all_screen.contains("line1") && all_screen.contains("line5"));

        // Status bar model pill click resolves to OpenModelsDrawer
        let status_y = 25u16;
        let status_row: String = (0..100)
            .map(|x| term.backend().buffer()[(x, status_y)].symbol())
            .collect();
        let model_x = status_row.find("qwen2.5:7b").expect("model in status bar") as u16;
        assert!(matches!(
            hit_test_click(model_x + 1, status_y),
            Some(ClickAction::OpenModelsDrawer)
        ));

        // Live streaming tool turn: card auto-opens while tool is Running (showing live output well),
        // then auto-folds into the 3-line Desktop `<AgentTurnRollup />` card once tools finish & text streams!
        let mut live_turn = TurnRecord::new(Some("Run tests".into()));
        live_turn.steps.push(AgentStepItem::Tool(ToolStepRecord {
            id: "call_bash".into(),
            name: "bash.run".into(),
            label: "Run `cargo test`".into(),
            server: None,
            detail: None,
            progress_tail: Some("running 23 tests".into()),
            progress_lines: vec![
                "running 23 tests".into(),
                "test state::tests::handles_typed_forms ... ok".into(),
            ],
            live_tokens: None,
            output_preview: None,
            diff: None,
            error: None,
            additions: 0,
            deletions: 0,
            file_path: None,
            shell_command: Some("cargo test".into()),
            scope_detail: None,
            args_preview: None,
            change_kind: None,
            screen_uri: None,
            status: StepStatus::Running,
            started_at: Instant::now(),
            duration_ms: None,
            expanded: false,
        }));
        let live_lines: Vec<String> =
            render_turn_lines(&live_turn, 1, 100, true, false, "◐", 3, true)
                .into_iter()
                .map(|t| line_text(&t.line))
                .collect();
        let live_joined = live_lines.join("\n");
        assert!(
            live_joined.contains("live output") && live_joined.contains("running 23 tests"),
            "Live running tool card must display real-time streaming output well: {live_joined}"
        );

        // Complete the tool (before text arrives) -> goal headline stays contextual to what the agent is doing
        // (and updates immediately when the next reasoning goal streams in), NEVER `Preparing response...` or `Evaluating output`!
        live_turn.focus_goal = Some("Running Rust test suite".into());
        if let AgentStepItem::Tool(ref mut t) = live_turn.steps[0] {
            t.status = StepStatus::Completed;
            t.duration_ms = Some(1420);
            t.output_preview = Some(t.progress_lines.join("\n"));
            t.progress_lines.clear();
        }
        assert_eq!(live_turn.active_activity_label(), "Running Rust test suite");

        // Next `thinking.delta` streams in -> headline updates immediately to the new goal!
        live_turn.steps.push(AgentStepItem::Reasoning(
            crate::state::ReasoningStepRecord {
                text: "Let's check clippy warnings on state.rs and tui.rs.".into(),
                streaming: true,
                started_at: Instant::now(),
                duration_ms: None,
            },
        ));
        assert_eq!(
            live_turn.active_activity_label(),
            "Checking clippy warnings on state.rs and tui.rs"
        );

        // Stream intermediate narration while turn is STILL running -> text MUST stay INSIDE the live working card
        // (between `╭` and `╰`) and NEVER spill outside / collapse the card between tool calls!
        live_turn.trailing_text = "Now checking clippy warnings.".into();
        let mid_lines: Vec<String> =
            render_turn_lines(&live_turn, 1, 100, true, false, "◐", 4, true)
                .into_iter()
                .map(|t| line_text(&t.line))
                .collect();
        let top_border_pos = mid_lines
            .iter()
            .position(|l| l.starts_with("  ╭"))
            .expect("top border");
        let bot_border_pos = mid_lines
            .iter()
            .rposition(|l| l.starts_with("  ╰"))
            .expect("bottom border");
        let note_pos = mid_lines
            .iter()
            .position(|l| l.contains("Now checking clippy warnings."))
            .expect("intermediate note inside card");
        assert!(
            note_pos > top_border_pos && note_pos < bot_border_pos,
            "Intermediate text while turn is running must stay inside the open execution block: {}",
            mid_lines.join("\n")
        );

        // Turn finishes (`TurnLifecycle::Completed`) -> card auto-folds and final prose settles cleanly below!
        live_turn.trailing_text = "All tests passed.".into();
        live_turn.status = TurnLifecycle::Completed;
        let settled_lines: Vec<String> =
            render_turn_lines(&live_turn, 1, 100, true, false, "◐", 5, true)
                .into_iter()
                .map(|t| line_text(&t.line))
                .collect();
        let settled_joined = settled_lines.join("\n");
        let folded_bot = settled_lines
            .iter()
            .rposition(|l| l.starts_with("  ╰"))
            .expect("folded bottom border");
        let final_pos = settled_lines
            .iter()
            .position(|l| l.contains("All tests passed."))
            .expect("final response below folded card");
        assert!(
            !settled_joined.contains("live output")
                && settled_joined.contains("1 step")
                && final_pos > folded_bot,
            "Card must auto-fold cleanly once turn ends with final prose below: {settled_joined}"
        );

        // Even a completed/hydrated turn with ONLY tool calls (and empty trailing_text) must stay folded on reopen!
        live_turn.status = TurnLifecycle::Completed;
        live_turn.trailing_text.clear();
        let reopened_lines: Vec<String> = render_completed_turn_lines(&live_turn, 100, true, false)
            .into_iter()
            .map(|l| line_text(&l))
            .collect();
        let reopened_joined = reopened_lines.join("\n");
        assert!(
            reopened_joined.contains("1 step")
                && reopened_joined.contains("Click / Ctrl+O")
                && !reopened_joined.contains("BASH"),
            "Completed or reopened tool-only turn must default to folded summary card: {reopened_joined}"
        );
    }

    #[test]
    fn renders_zero_fallback_models_and_empty_model_state_cleanly() {
        use crate::tui::filtered_model_list;
        use ratatui::backend::TestBackend;
        use ratatui::Terminal;
        use std::collections::BTreeSet;

        let mut state = AppState::new(
            "http://127.0.0.1:8000/v1".into(),
            "tide-build".into(),
            "/tmp/repo".into(),
            Some("main".into()),
            String::new(),
            "build".into(),
            BTreeSet::new(),
        );

        // 1. Zero built-in / vendor fallback models when gateway has none configured yet
        assert!(filtered_model_list(&state, "").is_empty());

        let ed = ComposerEditor::new();
        let mut term = Terminal::new(TestBackend::new(100, 26)).unwrap();
        term.draw(|f| render_inline_ui(f, &state, &ed, &PromptInterceptMode::Normal))
            .unwrap();
        let status_row: String = (0..100)
            .map(|x| term.backend().buffer()[(x, 25)].symbol())
            .collect();
        assert!(
            status_row.contains("no model"),
            "Status bar must display `no model` when gateway has none: {status_row:?}"
        );

        let (_, empty_drawer) = build_drawer_card_content(
            &state,
            &ed,
            &ActiveDrawer::Models {
                selected: 0,
                query: String::new(),
                provider_tab: 0,
            },
            100,
            14,
        );
        let empty_joined = empty_drawer
            .iter()
            .map(line_text)
            .collect::<Vec<_>>()
            .join("\n");
        assert!(empty_joined.contains("No models configured on the gateway yet"));

        // 2. Once gateway models arrive, ONLY gateway models appear
        state.gateway_models = vec!["qwen2.5:7b".into(), "llama3.2".into()];
        state.model = "qwen2.5:7b".into();
        let listed = filtered_model_list(&state, "");
        assert_eq!(
            listed,
            vec![
                ("qwen2.5:7b".to_string(), "gateway"),
                ("llama3.2".to_string(), "gateway"),
            ]
        );
    }

    #[test]
    fn drag_selection_highlights_buffer_and_extracts_clean_borderless_text() {
        let area = Rect::new(0, 0, 44, 6);
        let mut buf = ratatui::buffer::Buffer::empty(area);
        let rows = [
            "  ╭── python ────────────────────────────╮  ",
            "  │ def refund(order_id):                │  ",
            "  │     return {\"ok\": True}              │  ",
            "  ╰──────────────────────────────────────╯  ",
            "  Run `tide chat billing-concierge` now.    ",
        ];
        for (y, line) in rows.iter().enumerate() {
            buf.set_string(0, y as u16, line, Style::default());
        }

        // 1. Multi-line drag across a boxed code block strips borders while keeping 4-space indentation
        let sel = MouseTextSelection {
            anchor: (0, 0),
            head: (43, 3),
            dragging: true,
        };
        let bounds = sel.normalized_bounds().expect("bounds");
        let extracted = extract_selected_text_from_buffer(&buf, bounds);
        assert_eq!(
            extracted,
            "def refund(order_id):\n    return {\"ok\": True}"
        );

        paint_mouse_selection(&mut buf, Some(sel));
        assert_eq!(buf[(5, 1)].bg, SELECTION_BG);
        assert_eq!(buf[(5, 1)].fg, SELECTION_FG);

        // 2. Single-line drag extracts exact inline command slice
        let inline_sel = MouseTextSelection {
            anchor: (33, 4),
            head: (7, 4),
            dragging: true,
        };
        let inline_txt =
            extract_selected_text_from_buffer(&buf, inline_sel.normalized_bounds().unwrap());
        assert_eq!(inline_txt, "tide chat billing-concierge");

        // 3. Double-click token extraction strips backticks cleanly
        let (_, _, tok) = extract_word_at_buffer_cell(&buf, 20, 4).expect("word");
        assert_eq!(tok, "billing-concierge");
    }
}
