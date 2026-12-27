use ratatui::style::{Color, Modifier, Style};
use ratatui::text::{Line, Span};
use unicode_width::UnicodeWidthStr;

const MD_PROSE: Color = Color::Rgb(222, 228, 238);
const MD_BOLD_PROSE: Color = Color::Rgb(240, 244, 249);
const MD_MUTED: Color = Color::Rgb(118, 131, 152);
const MD_BORDER: Color = Color::Rgb(34, 42, 56);
const MD_SKY: Color = Color::Rgb(56, 189, 248);
const MD_CYAN: Color = Color::Rgb(14, 165, 233);
const MD_CODE_BG: Color = Color::Rgb(11, 14, 20);
const MD_CODE_HDR_BG: Color = Color::Rgb(16, 20, 29);
const MD_CODE_COPY_FG: Color = Color::Rgb(125, 211, 252);
// Soft, matte inline `code` highlight inside prose harmonized with deep obsidian `#07090D` canvas
const MD_INLINE_CODE_FG: Color = Color::Rgb(182, 198, 218);
const MD_INLINE_CODE_BG: Color = Color::Rgb(19, 24, 34);
const MD_GUTTER: Color = Color::Rgb(74, 88, 110);

// 4-Ink + Type token palette matching the desktop client `<CodeBlock />`
const INK_PLAIN: Color = Color::Rgb(226, 232, 240);
const INK_PUNCT: Color = Color::Rgb(148, 163, 184);
const INK_KEYWORD: Color = Color::Rgb(56, 189, 248);
const INK_STRING: Color = Color::Rgb(52, 211, 153);
const INK_NUMBER: Color = Color::Rgb(251, 191, 36);
const INK_COMMENT: Color = Color::Rgb(100, 116, 139);
const INK_TYPE: Color = Color::Rgb(167, 139, 250);

// Full-row diff surfaces matching the desktop client `<AgentDiffGroup />`
const DIFF_ADD_FG: Color = Color::Rgb(52, 211, 153);
const DIFF_ADD_BG: Color = Color::Rgb(13, 38, 26);
const DIFF_DEL_FG: Color = Color::Rgb(251, 113, 133);
const DIFF_DEL_BG: Color = Color::Rgb(45, 17, 24);
const DIFF_HUNK_FG: Color = Color::Rgb(56, 189, 248);
const DIFF_HUNK_BG: Color = Color::Rgb(18, 27, 43);

pub struct TaggedMarkdownLine {
    pub line: Line<'static>,
    /// Present on fenced code-block header rows: `(language_label, clean_raw_code)` for 1-click clipboard copy!
    pub copy_code: Option<(String, String)>,
}

/// Renders Markdown prose, 2-tone framed `<CodeBlock />` cards with line numbers, token highlighting
/// & 1-click copy headers, dual-gutter unified diffs, closed box-drawing tables, checklists, and GitHub alerts.
pub fn render_markdown_lines(markdown: &str, max_width: usize) -> Vec<Line<'static>> {
    render_markdown_lines_tagged(markdown, max_width)
        .into_iter()
        .map(|t| t.line)
        .collect()
}

pub fn render_markdown_lines_tagged(markdown: &str, max_width: usize) -> Vec<TaggedMarkdownLine> {
    let width = max_width.max(28);
    let inner_card_w = width.saturating_sub(4).max(22);
    let full_bar_w = width.saturating_sub(2).max(22);
    let prose_style = Style::default().fg(MD_PROSE);
    let mut out: Vec<TaggedMarkdownLine> = Vec::new();
    let raw_lines: Vec<&str> = markdown.lines().collect();
    let mut i = 0usize;

    let push_plain = |buf: &mut Vec<TaggedMarkdownLine>, line: Line<'static>| {
        buf.push(TaggedMarkdownLine {
            line,
            copy_code: None,
        });
    };

    while i < raw_lines.len() {
        let line = raw_lines[i];
        let trimmed = line.trim_start();

        // 1. Fenced code block (` ```lang ... ``` `) -> 2-Tone Desktop `<CodeBlock />` Card
        if let Some(fence_rest) = trimmed.strip_prefix("```") {
            let lang_raw = fence_rest.trim();
            let header_label = if lang_raw.is_empty() {
                "CODE".to_string()
            } else {
                truncate_width(&lang_raw.to_uppercase(), inner_card_w.saturating_sub(24))
            };
            let is_diff =
                lang_raw.eq_ignore_ascii_case("diff") || lang_raw.eq_ignore_ascii_case("patch");

            i += 1;
            let mut block_raw_lines: Vec<&str> = Vec::new();
            while i < raw_lines.len() {
                let code_line = raw_lines[i];
                if code_line.trim_start().starts_with("```") {
                    i += 1;
                    break;
                }
                block_raw_lines.push(code_line);
                i += 1;
            }

            let raw_joined = block_raw_lines.join("\n");
            let line_cnt = block_raw_lines.len();
            let copy_payload =
                (!raw_joined.trim().is_empty()).then(|| (header_label.clone(), raw_joined.clone()));

            // Top rounded border
            out.push(TaggedMarkdownLine {
                line: Line::from(vec![
                    Span::raw("  "),
                    Span::styled(
                        format!("╭{}╮", "─".repeat(inner_card_w)),
                        Style::default().fg(MD_BORDER),
                    ),
                ]),
                copy_code: copy_payload.clone(),
            });

            // 2-Tone Header Bar (`│  RUST   14 lines                      [Click / Alt+C copy] │`)
            let pill_txt = format!(" {header_label} ");
            let cnt_txt = if line_cnt > 0 {
                format!(
                    "  {line_cnt} {}",
                    if line_cnt == 1 { "line" } else { "lines" }
                )
            } else {
                String::new()
            };
            let copy_hint = if inner_card_w >= 46 && copy_payload.is_some() {
                "[Click / Alt+C copy] "
            } else {
                ""
            };
            let left_hdr_w = 1
                + UnicodeWidthStr::width(pill_txt.as_str())
                + UnicodeWidthStr::width(cnt_txt.as_str());
            let right_hdr_w = UnicodeWidthStr::width(copy_hint);
            let hdr_gap = inner_card_w.saturating_sub(left_hdr_w + right_hdr_w);
            let mut hdr_spans = vec![
                Span::raw("  "),
                Span::styled("│", Style::default().fg(MD_BORDER)),
                Span::styled(" ", Style::default().bg(MD_CODE_HDR_BG)),
                Span::styled(
                    pill_txt,
                    Style::default()
                        .fg(Color::Rgb(15, 23, 42))
                        .bg(MD_SKY)
                        .add_modifier(Modifier::BOLD),
                ),
                Span::styled(cnt_txt, Style::default().fg(MD_MUTED).bg(MD_CODE_HDR_BG)),
                Span::styled(" ".repeat(hdr_gap), Style::default().bg(MD_CODE_HDR_BG)),
            ];
            if !copy_hint.is_empty() {
                hdr_spans.push(Span::styled(
                    copy_hint,
                    Style::default().fg(MD_CODE_COPY_FG).bg(MD_CODE_HDR_BG),
                ));
            }
            hdr_spans.push(Span::styled("│", Style::default().fg(MD_BORDER)));
            out.push(TaggedMarkdownLine {
                line: Line::from(hdr_spans),
                copy_code: copy_payload.clone(),
            });

            // Header-body divider
            out.push(TaggedMarkdownLine {
                line: Line::from(vec![
                    Span::raw("  "),
                    Span::styled(
                        format!("├{}┤", "─".repeat(inner_card_w)),
                        Style::default().fg(MD_BORDER),
                    ),
                ]),
                copy_code: copy_payload,
            });

            if block_raw_lines.is_empty() {
                push_plain(
                    &mut out,
                    Line::from(vec![
                        Span::raw("  "),
                        Span::styled("│", Style::default().fg(MD_BORDER)),
                        Span::styled(" ".repeat(inner_card_w), Style::default().bg(MD_CODE_BG)),
                        Span::styled("│", Style::default().fg(MD_BORDER)),
                    ]),
                );
            } else if is_diff {
                for diff_row in render_ide_diff_rows(&raw_joined, inner_card_w) {
                    let mut row_spans = vec![
                        Span::raw("  "),
                        Span::styled("│", Style::default().fg(MD_BORDER)),
                    ];
                    row_spans.extend(diff_row);
                    row_spans.push(Span::styled("│", Style::default().fg(MD_BORDER)));
                    push_plain(&mut out, Line::from(row_spans));
                }
            } else {
                let gutter_w = 8usize; // `" {:>4} │ "`
                let code_avail = inner_card_w.saturating_sub(gutter_w + 1).max(10);
                for (ln_idx, code_line) in block_raw_lines.iter().enumerate() {
                    let line_no = ln_idx + 1;
                    let expanded_tabs = code_line.replace('\t', "    ");
                    for (seg_idx, seg) in wrap_code_str(&expanded_tabs, code_avail)
                        .into_iter()
                        .enumerate()
                    {
                        let gutter = if seg_idx == 0 {
                            format!(" {:>4} │ ", line_no)
                        } else {
                            "      │ ".to_string()
                        };
                        let mut row_spans = vec![
                            Span::raw("  "),
                            Span::styled("│", Style::default().fg(MD_BORDER)),
                            Span::styled(gutter, Style::default().fg(MD_GUTTER).bg(MD_CODE_BG)),
                        ];
                        let token_spans = tokenize_code_spans(&seg, MD_CODE_BG);
                        let tok_w: usize = token_spans
                            .iter()
                            .map(|sp| UnicodeWidthStr::width(sp.content.as_ref()))
                            .sum();
                        let pad = " ".repeat(inner_card_w.saturating_sub(gutter_w + tok_w));
                        row_spans.extend(token_spans);
                        row_spans.push(Span::styled(pad, Style::default().bg(MD_CODE_BG)));
                        row_spans.push(Span::styled("│", Style::default().fg(MD_BORDER)));
                        push_plain(&mut out, Line::from(row_spans));
                    }
                }
            }

            push_plain(
                &mut out,
                Line::from(vec![
                    Span::raw("  "),
                    Span::styled(
                        format!("╰{}╯", "─".repeat(inner_card_w)),
                        Style::default().fg(MD_BORDER),
                    ),
                ]),
            );
            continue;
        }

        // 2. Markdown Table block (`| A | B |`)
        if is_table_row(trimmed) {
            let mut table_rows: Vec<Vec<String>> = Vec::new();
            while i < raw_lines.len() && is_table_row(raw_lines[i].trim_start()) {
                let row_str = raw_lines[i].trim();
                if !is_table_separator(row_str) {
                    table_rows.push(parse_table_cells(row_str));
                }
                i += 1;
            }
            if !table_rows.is_empty() {
                for tl in render_table(&table_rows, width) {
                    push_plain(&mut out, tl);
                }
            }
            continue;
        }

        // 3. Empty line
        if trimmed.is_empty() {
            if !out.last().is_some_and(|l| l.line.spans.is_empty()) {
                push_plain(&mut out, Line::default());
            }
            i += 1;
            continue;
        }

        // 4. Horizontal rule (`---`, `***`, `___`)
        if trimmed == "---" || trimmed == "***" || trimmed == "___" {
            push_plain(
                &mut out,
                Line::from(Span::styled(
                    format!("  {}", "─".repeat(full_bar_w)),
                    Style::default().fg(MD_BORDER),
                )),
            );
            i += 1;
            continue;
        }

        // 5. Headings (`#`, `##`, `###`, `####`)
        if let Some((level, heading_text)) = parse_heading(trimmed) {
            if !out.is_empty() && !out.last().is_some_and(|l| l.line.spans.is_empty()) {
                push_plain(&mut out, Line::default());
            }
            match level {
                1 => {
                    let st = Style::default().fg(MD_SKY).add_modifier(Modifier::BOLD);
                    let mut max_line_w = 0usize;
                    for wrapped_spans in
                        wrap_inline_spans(heading_text, st, width.saturating_sub(4))
                    {
                        max_line_w = max_line_w.max(spans_width(&wrapped_spans));
                        let mut spans = vec![Span::raw("  ")];
                        spans.extend(wrapped_spans);
                        push_plain(&mut out, Line::from(spans));
                    }
                    let rule_w = max_line_w.clamp(12, inner_card_w);
                    push_plain(
                        &mut out,
                        Line::from(Span::styled(
                            format!("  {}", "─".repeat(rule_w)),
                            Style::default().fg(MD_BORDER),
                        )),
                    );
                }
                2 => {
                    let st = Style::default()
                        .fg(Color::Rgb(241, 245, 249))
                        .add_modifier(Modifier::BOLD);
                    for (idx, wrapped_spans) in
                        wrap_inline_spans(heading_text, st, width.saturating_sub(6))
                            .into_iter()
                            .enumerate()
                    {
                        let prefix = if idx == 0 {
                            Span::styled("  ▍ ", Style::default().fg(MD_CYAN))
                        } else {
                            Span::raw("    ")
                        };
                        let mut spans = vec![prefix];
                        spans.extend(wrapped_spans);
                        push_plain(&mut out, Line::from(spans));
                    }
                }
                _ => {
                    let st = Style::default()
                        .fg(Color::Rgb(226, 232, 240))
                        .add_modifier(Modifier::BOLD);
                    for wrapped_spans in
                        wrap_inline_spans(heading_text, st, width.saturating_sub(4))
                    {
                        let mut spans = vec![Span::raw("  ")];
                        spans.extend(wrapped_spans);
                        push_plain(&mut out, Line::from(spans));
                    }
                }
            }
            i += 1;
            continue;
        }

        // 6. GitHub Alerts & Blockquotes (`> [!IMPORTANT]`, `> text`)
        if let Some(quote_rest) = trimmed.strip_prefix('>') {
            let clean = quote_rest.strip_prefix(' ').unwrap_or(quote_rest).trim();
            if let Some((badge, accent, tint_bg)) = parse_github_alert(clean) {
                let callout_w = full_bar_w;
                let badge_w = UnicodeWidthStr::width(badge);
                let pad_hdr = " ".repeat(callout_w.saturating_sub(badge_w + 2));
                push_plain(
                    &mut out,
                    Line::from(vec![
                        Span::raw("  "),
                        Span::styled("▍ ", Style::default().fg(accent).bg(tint_bg)),
                        Span::styled(
                            format!("{badge}{pad_hdr}"),
                            Style::default()
                                .fg(accent)
                                .bg(tint_bg)
                                .add_modifier(Modifier::BOLD),
                        ),
                    ]),
                );
                i += 1;
                while i < raw_lines.len() {
                    let next_t = raw_lines[i].trim_start();
                    let Some(q) = next_t.strip_prefix('>') else {
                        break;
                    };
                    let body = q.strip_prefix(' ').unwrap_or(q);
                    for body_spans in wrap_inline_spans(
                        body,
                        Style::default().fg(MD_PROSE).bg(tint_bg),
                        callout_w.saturating_sub(3),
                    ) {
                        let used_w = spans_width(&body_spans);
                        let pad = " ".repeat(callout_w.saturating_sub(used_w + 2));
                        let mut spans = vec![
                            Span::raw("  "),
                            Span::styled("▍ ", Style::default().fg(accent).bg(tint_bg)),
                        ];
                        spans.extend(body_spans);
                        spans.push(Span::styled(pad, Style::default().bg(tint_bg)));
                        push_plain(&mut out, Line::from(spans));
                    }
                    i += 1;
                }
                continue;
            }

            for wrapped_spans in wrap_inline_spans(
                clean,
                Style::default()
                    .fg(Color::Rgb(186, 198, 216))
                    .add_modifier(Modifier::ITALIC),
                width.saturating_sub(6),
            ) {
                let mut spans = vec![Span::styled("  ▍ ", Style::default().fg(MD_BORDER))];
                spans.extend(wrapped_spans);
                push_plain(&mut out, Line::from(spans));
            }
            i += 1;
            continue;
        }

        // 7. Checklists & Bullet lists (`- [x]`, `- [ ]`, `- `, `* `)
        if let Some(bullet_body) = trimmed
            .strip_prefix("- ")
            .or_else(|| trimmed.strip_prefix("* "))
        {
            let indent_spaces = line.len() - trimmed.len();
            let pad = " ".repeat(2 + indent_spaces.min(8));
            let (marker, marker_style, item_style, rest_text) = if let Some(done_body) = bullet_body
                .strip_prefix("[x] ")
                .or_else(|| bullet_body.strip_prefix("[X] "))
            {
                (
                    "[+] ",
                    Style::default().fg(INK_STRING).add_modifier(Modifier::BOLD),
                    prose_style,
                    done_body,
                )
            } else if let Some(todo_body) = bullet_body.strip_prefix("[ ] ") {
                (
                    "[ ] ",
                    Style::default().fg(MD_MUTED),
                    prose_style,
                    todo_body,
                )
            } else {
                (
                    "• ",
                    Style::default().fg(MD_SKY).add_modifier(Modifier::BOLD),
                    prose_style,
                    bullet_body,
                )
            };

            let marker_w = UnicodeWidthStr::width(marker);
            let avail = width.saturating_sub(pad.len() + marker_w + 1).max(16);
            let hanging = format!("{pad}{}", " ".repeat(marker_w));
            for (idx, wrapped_spans) in wrap_inline_spans(rest_text, item_style, avail)
                .into_iter()
                .enumerate()
            {
                let mut spans = Vec::new();
                if idx == 0 {
                    spans.push(Span::raw(pad.clone()));
                    spans.push(Span::styled(marker.to_string(), marker_style));
                } else {
                    spans.push(Span::raw(hanging.clone()));
                }
                spans.extend(wrapped_spans);
                push_plain(&mut out, Line::from(spans));
            }
            i += 1;
            continue;
        }

        // 8. Ordered list (`1. item`)
        if let Some((num_prefix, item_body)) = parse_numbered_item(trimmed) {
            let prefix = format!("  {num_prefix}. ");
            let avail = width.saturating_sub(prefix.len() + 1).max(16);
            let hanging = " ".repeat(prefix.len());
            for (idx, wrapped_spans) in wrap_inline_spans(item_body, prose_style, avail)
                .into_iter()
                .enumerate()
            {
                let mut spans = Vec::new();
                if idx == 0 {
                    spans.push(Span::styled(
                        prefix.clone(),
                        Style::default().fg(MD_SKY).add_modifier(Modifier::BOLD),
                    ));
                } else {
                    spans.push(Span::raw(hanging.clone()));
                }
                spans.extend(wrapped_spans);
                push_plain(&mut out, Line::from(spans));
            }
            i += 1;
            continue;
        }

        // 9. Standard paragraph line
        for wrapped_spans in wrap_inline_spans(trimmed, prose_style, width.saturating_sub(3)) {
            let mut spans = vec![Span::raw("  ")];
            spans.extend(wrapped_spans);
            push_plain(&mut out, Line::from(spans));
        }
        i += 1;
    }

    while out.last().is_some_and(|l| l.line.spans.is_empty()) {
        out.pop();
    }
    out
}

/// Renders a unified diff string with dual old/new line-number gutters, syntax-highlighted tokens,
/// and full-row tinted emerald additions, rose deletions, and sky hunk headers.
pub fn render_diff_lines(diff: &str, max_width: usize) -> Vec<Line<'static>> {
    let width = max_width.max(24);
    let bar_w = width.saturating_sub(2).max(18);
    render_ide_diff_rows(diff, bar_w)
        .into_iter()
        .map(|mut row| {
            let mut spans = vec![Span::raw("  ")];
            spans.append(&mut row);
            Line::from(spans)
        })
        .collect()
}

fn parse_unified_hunk_numbers(header: &str) -> Option<(usize, usize, String)> {
    let after = header.strip_prefix("@@ -")?;
    let end_at = after.find(" @@")?;
    let range_part = &after[..end_at];
    let trailing = after[end_at + 3..].trim().to_string();
    let mut parts = range_part.split_whitespace();
    let old_spec = parts.next()?;
    let new_spec = parts.next()?.strip_prefix('+')?;
    let old_start: usize = old_spec.split(',').next()?.parse().ok()?;
    let new_start: usize = new_spec.split(',').next()?.parse().ok()?;
    Some((old_start, new_start, trailing))
}

fn spans_width(spans: &[Span<'_>]) -> usize {
    spans
        .iter()
        .map(|s| UnicodeWidthStr::width(s.content.as_ref()))
        .sum()
}

/// Builds exact-width (`bar_w`) syntax-highlighted unified diff rows with dual old/new line-number gutters.
pub fn render_ide_diff_rows(diff: &str, bar_w: usize) -> Vec<Vec<Span<'static>>> {
    let bar_w = bar_w.max(20);
    let show_line_nums = bar_w >= 44;
    let gutter_w = if show_line_nums { 13 } else { 3 }; // ` 123 123 │ + ` (13) or ` + ` (3)
    let code_budget = bar_w.saturating_sub(gutter_w + 1).max(8);

    let mut out: Vec<Vec<Span<'static>>> = Vec::new();
    let mut old_ln: Option<usize> = None;
    let mut new_ln: Option<usize> = None;

    for raw in diff.lines() {
        if raw.starts_with("diff --git ") || raw.starts_with("index ") {
            continue;
        }
        if raw.starts_with("--- ") || raw.starts_with("+++ ") {
            continue;
        }
        let expanded = raw.replace('\t', "    ");
        if expanded.starts_with("@@") {
            if let Some((o, n, ctx)) = parse_unified_hunk_numbers(&expanded) {
                old_ln = Some(o);
                new_ln = Some(n);
                let label = if ctx.is_empty() {
                    format!(" @@ -{o} +{n} @@")
                } else {
                    format!(" @@ -{o} +{n} @@  {ctx}")
                };
                let clipped = truncate_width(&label, bar_w.saturating_sub(1));
                let pad =
                    " ".repeat(bar_w.saturating_sub(UnicodeWidthStr::width(clipped.as_str())));
                out.push(vec![Span::styled(
                    format!("{clipped}{pad}"),
                    Style::default().fg(DIFF_HUNK_FG).bg(DIFF_HUNK_BG),
                )]);
            } else {
                old_ln = None;
                new_ln = None;
            }
            continue;
        }

        let (kind, body, row_bg, sign_fg, sign_ch) = if let Some(rest) = expanded.strip_prefix('+')
        {
            ('+', rest, DIFF_ADD_BG, DIFF_ADD_FG, '+')
        } else if let Some(rest) = expanded.strip_prefix('-') {
            ('-', rest, DIFF_DEL_BG, DIFF_DEL_FG, '-')
        } else {
            let rest = expanded.strip_prefix(' ').unwrap_or(expanded.as_str());
            (' ', rest, MD_CODE_BG, MD_MUTED, ' ')
        };

        let (o_str, n_str) = match kind {
            '-' => {
                let s = old_ln
                    .map(|n| format!("{n:>4}"))
                    .unwrap_or_else(|| "    ".into());
                if let Some(ref mut n) = old_ln {
                    *n += 1;
                }
                (s, "    ".to_string())
            }
            '+' => {
                let s = new_ln
                    .map(|n| format!("{n:>4}"))
                    .unwrap_or_else(|| "    ".into());
                if let Some(ref mut n) = new_ln {
                    *n += 1;
                }
                ("    ".to_string(), s)
            }
            _ => {
                let os = old_ln
                    .map(|n| format!("{n:>4}"))
                    .unwrap_or_else(|| "    ".into());
                let ns = new_ln
                    .map(|n| format!("{n:>4}"))
                    .unwrap_or_else(|| "    ".into());
                if let Some(ref mut n) = old_ln {
                    *n += 1;
                }
                if let Some(ref mut n) = new_ln {
                    *n += 1;
                }
                (os, ns)
            }
        };

        for (wrap_i, chunk) in wrap_code_str(body, code_budget).into_iter().enumerate() {
            let mut row = Vec::new();
            if show_line_nums {
                let gutter_nums = if wrap_i == 0 {
                    format!(" {o_str} {n_str} ")
                } else {
                    "           ".to_string()
                };
                row.push(Span::styled(
                    gutter_nums,
                    Style::default().fg(Color::Rgb(100, 116, 139)).bg(row_bg),
                ));
                row.push(Span::styled(
                    format!("│{}", if wrap_i == 0 { sign_ch } else { ' ' }),
                    Style::default()
                        .fg(sign_fg)
                        .bg(row_bg)
                        .add_modifier(Modifier::BOLD),
                ));
                row.push(Span::styled(" ", Style::default().bg(row_bg)));
            } else {
                row.push(Span::styled(
                    format!(" {} ", if wrap_i == 0 { sign_ch } else { ' ' }),
                    Style::default()
                        .fg(sign_fg)
                        .bg(row_bg)
                        .add_modifier(Modifier::BOLD),
                ));
            }
            row.extend(tokenize_code_spans(&chunk, row_bg));
            let used = spans_width(&row);
            if used < bar_w {
                row.push(Span::styled(
                    " ".repeat(bar_w - used),
                    Style::default().bg(row_bg),
                ));
            }
            out.push(row);
        }
    }

    if out.is_empty() {
        let msg = " (no textual diff changes)";
        let pad = " ".repeat(bar_w.saturating_sub(msg.len()));
        out.push(vec![Span::styled(
            format!("{msg}{pad}"),
            Style::default().fg(MD_MUTED).bg(MD_CODE_BG),
        )]);
    }
    out
}

/// Builds exact-width (`bar_w`) line-numbered, syntax-highlighted code viewer rows for `Read` tool inspectors.
pub fn render_ide_code_rows(
    code: &str,
    start_line: usize,
    bar_w: usize,
) -> Vec<Vec<Span<'static>>> {
    let bar_w = bar_w.max(20);
    let gutter_w = 8usize; // `  123 │ `
    let code_budget = bar_w.saturating_sub(gutter_w + 1).max(8);
    let base_ln = start_line.max(1);
    let mut out = Vec::new();

    for (idx, raw) in code.lines().enumerate() {
        let ln = base_ln + idx;
        let expanded = raw.replace('\t', "    ");
        for (wrap_i, chunk) in wrap_code_str(&expanded, code_budget)
            .into_iter()
            .enumerate()
        {
            let mut row = vec![
                Span::styled(
                    if wrap_i == 0 {
                        format!(" {ln:>4} ")
                    } else {
                        "      ".to_string()
                    },
                    Style::default()
                        .fg(Color::Rgb(100, 116, 139))
                        .bg(MD_CODE_BG),
                ),
                Span::styled("│ ", Style::default().fg(MD_BORDER).bg(MD_CODE_BG)),
            ];
            row.extend(tokenize_code_spans(&chunk, MD_CODE_BG));
            let used = spans_width(&row);
            if used < bar_w {
                row.push(Span::styled(
                    " ".repeat(bar_w - used),
                    Style::default().bg(MD_CODE_BG),
                ));
            }
            out.push(row);
        }
    }
    out
}

/// Builds exact-width (`bar_w`) dark console terminal rows with semantic status highlighting (`ok`, `PASS`, `error`, `warning`).
pub fn render_ide_terminal_rows(output: &str, bar_w: usize, bg: Color) -> Vec<Vec<Span<'static>>> {
    let bar_w = bar_w.max(20);
    let text_budget = bar_w.saturating_sub(3).max(8);
    let mut out = Vec::new();

    for raw in output.lines() {
        let clean = raw.replace('\t', "    ");
        let lower = clean.trim().to_lowercase();
        let fg = if lower.starts_with("error")
            || lower.contains("error[e")
            || lower.contains("failed")
            || lower.contains("panicked at")
            || lower.starts_with("fatal:")
        {
            DIFF_DEL_FG
        } else if lower.starts_with("warning:") || lower.starts_with("warn ") {
            INK_NUMBER
        } else if lower.ends_with("... ok")
            || lower.starts_with("test result: ok")
            || lower.starts_with("pass ")
            || lower.starts_with("finished ")
        {
            DIFF_ADD_FG
        } else {
            Color::Rgb(203, 213, 225)
        };

        for chunk in wrap_code_str(&clean, text_budget) {
            let txt = format!("  {chunk}");
            let used = UnicodeWidthStr::width(txt.as_str());
            let pad = " ".repeat(bar_w.saturating_sub(used));
            out.push(vec![Span::styled(
                format!("{txt}{pad}"),
                Style::default().fg(fg).bg(bg),
            )]);
        }
    }
    out
}

/// Formats ripgrep (`file:line:match`) and file-search (`path/to/file.rs`) outputs into structured IDE match rows.
pub fn render_ide_search_rows(output: &str, bar_w: usize, bg: Color) -> Vec<Vec<Span<'static>>> {
    let bar_w = bar_w.max(20);
    let mut out = Vec::new();

    for raw in output.lines().filter(|l| !l.trim().is_empty()) {
        let clean = raw.replace('\t', "  ");
        let trimmed = clean.trim();
        let mut row: Vec<Span<'static>> = vec![Span::styled("  ", Style::default().bg(bg))];

        if let Some((path_part, line_no, snippet)) = split_rg_hit(trimmed) {
            let (dir, base) = match path_part.rfind('/') {
                Some(i) => (&path_part[..=i], &path_part[i + 1..]),
                None => ("", path_part),
            };
            let path_used = UnicodeWidthStr::width(path_part) + line_no.len() + 4;
            if path_used + 10 < bar_w {
                if !dir.is_empty() {
                    row.push(Span::styled(
                        dir.to_string(),
                        Style::default().fg(MD_MUTED).bg(bg),
                    ));
                }
                row.push(Span::styled(
                    base.to_string(),
                    Style::default()
                        .fg(MD_SKY)
                        .bg(bg)
                        .add_modifier(Modifier::BOLD),
                ));
                row.push(Span::styled(
                    format!(":{line_no}  "),
                    Style::default()
                        .fg(INK_NUMBER)
                        .bg(bg)
                        .add_modifier(Modifier::BOLD),
                ));
                let rem = bar_w.saturating_sub(spans_width(&row) + 1).max(6);
                let snip_clip = truncate_width(snippet.trim(), rem);
                row.extend(tokenize_code_spans(&snip_clip, bg));
            } else {
                let clip = truncate_width(trimmed, bar_w.saturating_sub(3));
                row.push(Span::styled(
                    clip,
                    Style::default().fg(Color::Rgb(226, 232, 240)).bg(bg),
                ));
            }
        } else if !trimmed.contains(' ') && (trimmed.contains('/') || trimmed.contains('.')) {
            let clip = truncate_width(trimmed, bar_w.saturating_sub(3));
            let (dir, base) = match clip.rfind('/') {
                Some(i) => (&clip[..=i], &clip[i + 1..]),
                None => ("", clip.as_str()),
            };
            if !dir.is_empty() {
                row.push(Span::styled(
                    dir.to_string(),
                    Style::default().fg(MD_MUTED).bg(bg),
                ));
            }
            row.push(Span::styled(
                base.to_string(),
                Style::default()
                    .fg(Color::Rgb(241, 245, 249))
                    .bg(bg)
                    .add_modifier(Modifier::BOLD),
            ));
        } else {
            let clip = truncate_width(trimmed, bar_w.saturating_sub(3));
            row.push(Span::styled(
                clip,
                Style::default().fg(Color::Rgb(203, 213, 225)).bg(bg),
            ));
        }

        let used = spans_width(&row);
        if used < bar_w {
            row.push(Span::styled(
                " ".repeat(bar_w - used),
                Style::default().bg(bg),
            ));
        }
        out.push(row);
    }
    out
}

fn split_rg_hit(line: &str) -> Option<(&str, &str, &str)> {
    let first_colon = line.find(':')?;
    if first_colon == 0 || first_colon > 96 {
        return None;
    }
    let path = &line[..first_colon];
    if path.contains(' ') {
        return None;
    }
    let rest = &line[first_colon + 1..];
    let second_colon = rest.find(':')?;
    let line_no = &rest[..second_colon];
    if line_no.is_empty() || !line_no.chars().all(|c| c.is_ascii_digit()) {
        return None;
    }
    Some((path, line_no, &rest[second_colon + 1..]))
}

/// Token-level syntax highlighter matching the desktop client's 4-Ink + Type palette.
fn tokenize_code_spans(line: &str, bg: Color) -> Vec<Span<'static>> {
    if line.is_empty() {
        return Vec::new();
    }
    let trimmed = line.trim_start();
    let leading_len = line.len() - trimmed.len();
    let mut spans: Vec<Span<'static>> = Vec::new();
    if leading_len > 0 {
        spans.push(Span::styled(
            line[..leading_len].to_string(),
            Style::default().fg(INK_PLAIN).bg(bg),
        ));
    }

    // Whole-line comments (`//`, `--`, `# `)
    if trimmed.starts_with("//")
        || trimmed.starts_with("--")
        || (trimmed.starts_with('#') && !trimmed.starts_with("#[") && !trimmed.starts_with("#!["))
    {
        spans.push(Span::styled(
            trimmed.to_string(),
            Style::default()
                .fg(INK_COMMENT)
                .bg(bg)
                .add_modifier(Modifier::ITALIC),
        ));
        return spans;
    }

    let chars: Vec<char> = trimmed.chars().collect();
    let mut idx = 0usize;
    while idx < chars.len() {
        let ch = chars[idx];

        // Trailing `//` comment
        if ch == '/' && idx + 1 < chars.len() && chars[idx + 1] == '/' {
            let rest: String = chars[idx..].iter().collect();
            spans.push(Span::styled(
                rest,
                Style::default()
                    .fg(INK_COMMENT)
                    .bg(bg)
                    .add_modifier(Modifier::ITALIC),
            ));
            break;
        }

        // String literal (`"..."`, `'...'`, `` `...` ``)
        if ch == '"' || ch == '`' || (ch == '\'' && is_likely_char_or_str_quote(&chars, idx)) {
            let quote = ch;
            let mut s = String::new();
            s.push(quote);
            idx += 1;
            while idx < chars.len() {
                let c = chars[idx];
                s.push(c);
                idx += 1;
                if c == '\\' && idx < chars.len() {
                    s.push(chars[idx]);
                    idx += 1;
                    continue;
                }
                if c == quote {
                    break;
                }
            }
            spans.push(Span::styled(s, Style::default().fg(INK_STRING).bg(bg)));
            continue;
        }

        // Numeric literal
        if ch.is_ascii_digit()
            && (idx == 0 || !(chars[idx - 1].is_ascii_alphanumeric() || chars[idx - 1] == '_'))
        {
            let mut num = String::new();
            while idx < chars.len()
                && (chars[idx].is_ascii_hexdigit()
                    || matches!(chars[idx], '.' | '_' | 'x' | 'X' | 'o' | 'b'))
            {
                num.push(chars[idx]);
                idx += 1;
            }
            spans.push(Span::styled(num, Style::default().fg(INK_NUMBER).bg(bg)));
            continue;
        }

        // Identifier / Keyword / Type
        if ch.is_ascii_alphabetic() || ch == '_' {
            let mut ident = String::new();
            while idx < chars.len() && (chars[idx].is_ascii_alphanumeric() || chars[idx] == '_') {
                ident.push(chars[idx]);
                idx += 1;
            }
            let color = if is_code_keyword(&ident) {
                INK_KEYWORD
            } else if ident
                .chars()
                .next()
                .is_some_and(|first| first.is_ascii_uppercase())
                && ident.len() > 1
            {
                INK_TYPE
            } else {
                INK_PLAIN
            };
            spans.push(Span::styled(ident, Style::default().fg(color).bg(bg)));
            continue;
        }

        // Whitespace run
        if ch.is_whitespace() {
            let mut ws = String::new();
            while idx < chars.len() && chars[idx].is_whitespace() {
                ws.push(chars[idx]);
                idx += 1;
            }
            spans.push(Span::styled(ws, Style::default().fg(INK_PLAIN).bg(bg)));
            continue;
        }

        // Punctuation / Operators
        let mut punct = String::new();
        punct.push(ch);
        idx += 1;
        spans.push(Span::styled(punct, Style::default().fg(INK_PUNCT).bg(bg)));
    }

    spans
}

fn is_likely_char_or_str_quote(chars: &[char], idx: usize) -> bool {
    // Avoid treating Rust lifetimes (`'a`, `'static`) as string literals
    if idx + 2 < chars.len() && chars[idx + 1] != '\\' && chars[idx + 2] == '\'' {
        return true;
    }
    if idx + 3 < chars.len() && chars[idx + 1] == '\\' && chars[idx + 3] == '\'' {
        return true;
    }
    // Single-quoted string in JS/Python/Shell: look for a closing `'` after non-identifier chars or spaces
    if let Some(rel_end) = chars[idx + 1..].iter().position(|c| *c == '\'') {
        let between = &chars[idx + 1..idx + 1 + rel_end];
        if rel_end == 0
            || between
                .iter()
                .any(|c| !c.is_ascii_alphanumeric() && *c != '_')
        {
            return true;
        }
    }
    false
}

fn is_code_keyword(ident: &str) -> bool {
    matches!(
        ident,
        "fn" | "pub"
            | "let"
            | "mut"
            | "const"
            | "static"
            | "async"
            | "await"
            | "match"
            | "if"
            | "else"
            | "for"
            | "while"
            | "loop"
            | "return"
            | "break"
            | "continue"
            | "struct"
            | "enum"
            | "impl"
            | "trait"
            | "type"
            | "use"
            | "mod"
            | "crate"
            | "where"
            | "in"
            | "as"
            | "ref"
            | "move"
            | "function"
            | "export"
            | "import"
            | "from"
            | "default"
            | "class"
            | "interface"
            | "extends"
            | "implements"
            | "new"
            | "try"
            | "catch"
            | "finally"
            | "throw"
            | "typeof"
            | "def"
            | "elif"
            | "except"
            | "with"
            | "lambda"
            | "yield"
            | "pass"
            | "raise"
            | "func"
            | "package"
            | "defer"
            | "go"
            | "select"
            | "case"
            | "switch"
            | "var"
            | "val"
            | "true"
            | "false"
            | "null"
            | "nil"
            | "None"
            | "Some"
            | "Ok"
            | "Err"
            | "self"
            | "Self"
    )
}

fn parse_heading(trimmed: &str) -> Option<(usize, &str)> {
    let hashes = trimmed.chars().take_while(|c| *c == '#').count();
    if (1..=6).contains(&hashes) {
        let rest = trimmed[hashes..].strip_prefix(' ')?;
        return Some((hashes, rest.trim()));
    }
    None
}

fn parse_github_alert(s: &str) -> Option<(&'static str, Color, Color)> {
    match s {
        "[!NOTE]" => Some(("NOTE", MD_SKY, Color::Rgb(16, 28, 44))),
        "[!TIP]" => Some(("TIP", INK_STRING, Color::Rgb(14, 34, 26))),
        "[!IMPORTANT]" => Some(("IMPORTANT", INK_TYPE, Color::Rgb(26, 20, 44))),
        "[!WARNING]" => Some(("WARNING", INK_NUMBER, Color::Rgb(38, 28, 14))),
        "[!CAUTION]" => Some(("CAUTION", DIFF_DEL_FG, Color::Rgb(40, 16, 24))),
        _ => None,
    }
}

fn parse_numbered_item(trimmed: &str) -> Option<(&str, &str)> {
    let dot = trimmed.find(". ")?;
    let prefix = &trimmed[..dot];
    if !prefix.is_empty() && prefix.chars().all(|c| c.is_ascii_digit()) {
        Some((prefix, &trimmed[dot + 2..]))
    } else {
        None
    }
}

fn is_table_row(trimmed: &str) -> bool {
    trimmed.starts_with('|') && trimmed.ends_with('|') && trimmed.len() >= 3
}

fn is_table_separator(trimmed: &str) -> bool {
    trimmed.trim_matches('|').split('|').all(|cell| {
        let c = cell.trim();
        !c.is_empty() && c.chars().all(|ch| ch == '-' || ch == ':')
    })
}

fn parse_table_cells(row: &str) -> Vec<String> {
    row.trim_matches('|')
        .split('|')
        .map(|c| c.trim().to_string())
        .collect()
}

fn render_table(rows: &[Vec<String>], max_width: usize) -> Vec<Line<'static>> {
    let cols = rows.iter().map(Vec::len).max().unwrap_or(0);
    if cols == 0 {
        return Vec::new();
    }
    let clean_rows: Vec<Vec<String>> = rows
        .iter()
        .map(|r| r.iter().map(|c| strip_inline_markdown(c)).collect())
        .collect();
    let max_col_width = (max_width.saturating_sub(cols * 3 + 4) / cols).max(6);
    let mut widths = vec![4usize; cols];
    for row in &clean_rows {
        for (c_idx, cell) in row.iter().enumerate() {
            widths[c_idx] = widths[c_idx]
                .max(UnicodeWidthStr::width(cell.as_str()))
                .min(max_col_width);
        }
    }

    let border_st = Style::default().fg(MD_BORDER);
    let top_bars = widths
        .iter()
        .map(|w| "─".repeat(*w + 2))
        .collect::<Vec<_>>()
        .join("┬");
    let mid_bars = widths
        .iter()
        .map(|w| "─".repeat(*w + 2))
        .collect::<Vec<_>>()
        .join("┼");
    let bot_bars = widths
        .iter()
        .map(|w| "─".repeat(*w + 2))
        .collect::<Vec<_>>()
        .join("┴");

    let mut out = Vec::new();
    out.push(Line::from(Span::styled(
        format!("  ╭{top_bars}╮"),
        border_st,
    )));

    for (r_idx, row) in clean_rows.iter().enumerate() {
        let is_hdr = r_idx == 0;
        let cell_bg = if is_hdr { Some(MD_CODE_HDR_BG) } else { None };
        let mut spans = vec![Span::styled("  │", border_st)];
        for (c_idx, col_w) in widths.iter().enumerate() {
            let val = row.get(c_idx).map(String::as_str).unwrap_or("");
            let truncated = pad_or_truncate_width(val, *col_w);
            let mut st = if is_hdr {
                Style::default().fg(MD_SKY).add_modifier(Modifier::BOLD)
            } else {
                Style::default().fg(MD_PROSE)
            };
            if let Some(bg) = cell_bg {
                st = st.bg(bg);
            }
            spans.push(Span::styled(format!(" {truncated} "), st));
            spans.push(Span::styled("│", border_st));
        }
        out.push(Line::from(spans));

        if is_hdr && clean_rows.len() > 1 {
            out.push(Line::from(Span::styled(
                format!("  ├{mid_bars}┤"),
                border_st,
            )));
        }
    }

    out.push(Line::from(Span::styled(
        format!("  ╰{bot_bars}╯"),
        border_st,
    )));
    out
}

fn truncate_width(s: &str, max_w: usize) -> String {
    if UnicodeWidthStr::width(s) <= max_w {
        return s.to_string();
    }
    let mut out = String::new();
    let mut used = 0usize;
    for ch in s.chars() {
        let cw = UnicodeWidthStr::width(ch.encode_utf8(&mut [0; 4]) as &str);
        if used + cw + 1 > max_w {
            break;
        }
        out.push(ch);
        used += cw;
    }
    out.push('…');
    out
}

fn pad_or_truncate_width(s: &str, width: usize) -> String {
    let cur = UnicodeWidthStr::width(s);
    if cur <= width {
        format!("{s}{}", " ".repeat(width - cur))
    } else {
        let mut out = String::new();
        let mut used = 0usize;
        for ch in s.chars() {
            let cw = UnicodeWidthStr::width(ch.encode_utf8(&mut [0; 4]) as &str);
            if used + cw + 1 > width {
                break;
            }
            out.push(ch);
            used += cw;
        }
        out.push('…');
        let rem = width.saturating_sub(used + 1);
        out.push_str(&" ".repeat(rem));
        out
    }
}

fn strip_inline_markdown(text: &str) -> String {
    parse_inline_spans(text, Style::default())
        .into_iter()
        .map(|sp| sp.content.into_owned())
        .collect()
}

/// Parses inline `` `code` ``, `**bold**`, `*italic*`, `~~strike~~`, `[label](url)`, and bare `https://...` URLs
/// using calm monochrome typography (no colored keyword/inline-code highlights inside normal prose).
pub fn parse_inline_spans(text: &str, base_style: Style) -> Vec<Span<'static>> {
    let mut spans: Vec<Span<'static>> = Vec::new();
    let mut buf = String::new();
    let mut i = 0usize;
    let bytes = text.as_bytes();

    while i < bytes.len() {
        // Inline `code` -> soft matte dusty-slate highlight on subtle dark capsule (highlighted without glare)
        if bytes[i] == b'`' {
            if let Some(end_rel) = text[i + 1..].find('`') {
                if !buf.is_empty() {
                    spans.push(Span::styled(std::mem::take(&mut buf), base_style));
                }
                let code_content = &text[i + 1..i + 1 + end_rel];
                let mut code_st = base_style.fg(MD_INLINE_CODE_FG);
                if base_style.bg.is_none() {
                    code_st = code_st.bg(MD_INLINE_CODE_BG);
                }
                spans.push(Span::styled(code_content.to_string(), code_st));
                i += end_rel + 2;
                continue;
            }
        }

        // Bold `**text**` or `__text__`
        if text[i..].starts_with("**") || text[i..].starts_with("__") {
            let delim = &text[i..i + 2];
            if let Some(end_rel) = text[i + 2..].find(delim) {
                if end_rel > 0 {
                    if !buf.is_empty() {
                        spans.push(Span::styled(std::mem::take(&mut buf), base_style));
                    }
                    let bold_content = &text[i + 2..i + 2 + end_rel];
                    let mut bold_st = base_style.add_modifier(Modifier::BOLD);
                    if bold_st.fg.is_none() || bold_st.fg == Some(MD_PROSE) {
                        bold_st = bold_st.fg(MD_BOLD_PROSE);
                    }
                    spans.push(Span::styled(bold_content.to_string(), bold_st));
                    i += end_rel + 4;
                    continue;
                }
            }
        }

        // Strikethrough `~~text~~`
        if text[i..].starts_with("~~") {
            if let Some(end_rel) = text[i + 2..].find("~~") {
                if end_rel > 0 {
                    if !buf.is_empty() {
                        spans.push(Span::styled(std::mem::take(&mut buf), base_style));
                    }
                    let strike_content = &text[i + 2..i + 2 + end_rel];
                    let strike_st = base_style.fg(MD_MUTED).add_modifier(Modifier::CROSSED_OUT);
                    spans.push(Span::styled(strike_content.to_string(), strike_st));
                    i += end_rel + 4;
                    continue;
                }
            }
        }

        // Italic `*text*` (single asterisk without leading/trailing whitespace)
        if bytes[i] == b'*' && !text[i..].starts_with("**") {
            let after_star = &text[i + 1..];
            if !after_star.is_empty() && !after_star.starts_with(char::is_whitespace) {
                if let Some(end_rel) = after_star.find('*') {
                    let inner = &after_star[..end_rel];
                    if !inner.is_empty() && !inner.ends_with(char::is_whitespace) {
                        if !buf.is_empty() {
                            spans.push(Span::styled(std::mem::take(&mut buf), base_style));
                        }
                        spans.push(Span::styled(
                            inner.to_string(),
                            base_style.add_modifier(Modifier::ITALIC),
                        ));
                        i += end_rel + 2;
                        continue;
                    }
                }
            }
        }

        // Markdown link `[label](url)`
        if bytes[i] == b'[' {
            if let Some(close_br) = text[i + 1..].find("](") {
                let after_open_paren = i + 1 + close_br + 2;
                if let Some(close_paren) = text[after_open_paren..].find(')') {
                    if !buf.is_empty() {
                        spans.push(Span::styled(std::mem::take(&mut buf), base_style));
                    }
                    let label = strip_inline_markdown(&text[i + 1..i + 1 + close_br]);
                    let mut link_st = base_style.fg(MD_SKY).add_modifier(Modifier::UNDERLINED);
                    if let Some(bg) = base_style.bg {
                        link_st = link_st.bg(bg);
                    }
                    spans.push(Span::styled(label, link_st));
                    i = after_open_paren + close_paren + 1;
                    continue;
                }
            }
        }

        // Bare URL (`https://...` or `http://...`)
        if text[i..].starts_with("https://") || text[i..].starts_with("http://") {
            let rest = &text[i..];
            let raw_url_len = rest
                .find(|c: char| c.is_whitespace() || matches!(c, ')' | ']' | '>' | '"'))
                .unwrap_or(rest.len());
            let trimmed_url = rest[..raw_url_len].trim_end_matches(['.', ',', ';', ':']);
            if trimmed_url.len() > 8 {
                if !buf.is_empty() {
                    spans.push(Span::styled(std::mem::take(&mut buf), base_style));
                }
                let mut url_st = base_style.fg(MD_SKY).add_modifier(Modifier::UNDERLINED);
                if let Some(bg) = base_style.bg {
                    url_st = url_st.bg(bg);
                }
                spans.push(Span::styled(trimmed_url.to_string(), url_st));
                i += trimmed_url.len();
                continue;
            }
        }

        let ch = text[i..].chars().next().expect("valid utf8");
        buf.push(ch);
        i += ch.len_utf8();
    }

    if !buf.is_empty() {
        spans.push(Span::styled(buf, base_style));
    }
    spans
}

fn push_merged_span(line: &mut Vec<Span<'static>>, text: &str, style: Style) {
    if text.is_empty() {
        return;
    }
    if let Some(last) = line.last_mut() {
        if last.style == style {
            let mut merged = last.content.to_string();
            merged.push_str(text);
            *last = Span::styled(merged, style);
            return;
        }
    }
    line.push(Span::styled(text.to_string(), style));
}

fn trim_trailing_span_spaces(line: &mut Vec<Span<'static>>) {
    while let Some(last) = line.last_mut() {
        let trimmed = last.content.trim_end_matches(' ');
        if trimmed.len() == last.content.len() {
            break;
        }
        if trimmed.is_empty() {
            line.pop();
        } else {
            *last = Span::styled(trimmed.to_string(), last.style);
            break;
        }
    }
}

/// Parses inline Markdown first, then word-wraps the styled spans to `max_width` so multi-word
/// `` `code` ``, `**bold**`, and `[links](url)` never leak raw backticks or asterisks across line breaks.
fn wrap_inline_spans(text: &str, base_style: Style, max_width: usize) -> Vec<Vec<Span<'static>>> {
    let limit = max_width.max(12);
    if text.is_empty() {
        return vec![Vec::new()];
    }
    let parsed = parse_inline_spans(text, base_style);
    if spans_width(&parsed) <= limit {
        return vec![parsed];
    }

    let mut lines: Vec<Vec<Span<'static>>> = Vec::new();
    let mut cur_line: Vec<Span<'static>> = Vec::new();
    let mut cur_w = 0usize;

    for sp in parsed {
        let style = sp.style;
        for token in sp.content.split_inclusive(' ') {
            let tok_w = UnicodeWidthStr::width(token);
            if cur_w + tok_w <= limit {
                push_merged_span(&mut cur_line, token, style);
                cur_w += tok_w;
            } else if tok_w > limit {
                if !cur_line.is_empty() {
                    trim_trailing_span_spaces(&mut cur_line);
                    lines.push(std::mem::take(&mut cur_line));
                    cur_w = 0;
                }
                let mut chunk = String::new();
                for ch in token.chars() {
                    let cs = ch.to_string();
                    let cw = UnicodeWidthStr::width(cs.as_str()).max(1);
                    if cur_w + cw > limit && (!cur_line.is_empty() || !chunk.is_empty()) {
                        push_merged_span(&mut cur_line, &chunk, style);
                        chunk.clear();
                        lines.push(std::mem::take(&mut cur_line));
                        cur_w = 0;
                    }
                    chunk.push(ch);
                    cur_w += cw;
                }
                push_merged_span(&mut cur_line, &chunk, style);
            } else {
                if !cur_line.is_empty() {
                    trim_trailing_span_spaces(&mut cur_line);
                    lines.push(std::mem::take(&mut cur_line));
                }
                let trimmed_lead = token.trim_start_matches(' ');
                cur_w = UnicodeWidthStr::width(trimmed_lead);
                if !trimmed_lead.is_empty() {
                    push_merged_span(&mut cur_line, trimmed_lead, style);
                }
            }
        }
    }

    if !cur_line.is_empty() {
        trim_trailing_span_spaces(&mut cur_line);
        lines.push(cur_line);
    }
    if lines.is_empty() {
        lines.push(Vec::new());
    }
    lines
}

fn wrap_code_str(text: &str, max_width: usize) -> Vec<String> {
    let limit = max_width.max(8);
    if text.is_empty() {
        return vec![String::new()];
    }
    if UnicodeWidthStr::width(text) <= limit {
        return vec![text.to_string()];
    }
    let mut rows = Vec::new();
    let mut cur = String::new();
    let mut cur_w = 0usize;
    for ch in text.chars() {
        let s = ch.to_string();
        let cw = UnicodeWidthStr::width(s.as_str()).max(1);
        if cur_w + cw > limit && !cur.is_empty() {
            rows.push(std::mem::take(&mut cur));
            cur_w = 0;
        }
        cur.push(ch);
        cur_w += cw;
    }
    if !cur.is_empty() {
        rows.push(cur);
    }
    rows
}

pub fn wrap_plain_str(text: &str, max_width: usize) -> Vec<String> {
    let limit = max_width.max(12);
    if text.is_empty() {
        return vec![String::new()];
    }
    if UnicodeWidthStr::width(text) <= limit {
        return vec![text.to_string()];
    }

    let mut lines = Vec::new();
    let mut current = String::new();
    let mut current_w = 0usize;

    for word in text.split_inclusive(' ') {
        let word_w = UnicodeWidthStr::width(word);
        if current_w + word_w <= limit {
            current.push_str(word);
            current_w += word_w;
        } else if word_w > limit {
            if !current.is_empty() {
                lines.push(current.trim_end().to_string());
                current.clear();
                current_w = 0;
            }
            for ch in word.chars() {
                let ch_s = ch.to_string();
                let cw = UnicodeWidthStr::width(ch_s.as_str()).max(1);
                if current_w + cw > limit && !current.is_empty() {
                    lines.push(std::mem::take(&mut current));
                    current_w = 0;
                }
                current.push(ch);
                current_w += cw;
            }
        } else {
            if !current.is_empty() {
                lines.push(current.trim_end().to_string());
            }
            current = word.to_string();
            current_w = word_w;
        }
    }

    if !current.is_empty() {
        lines.push(current);
    }
    if lines.is_empty() {
        lines.push(String::new());
    }
    lines
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn renders_tables_alerts_checklists_and_code_fences() {
        let md = "# Blueprint\n\n> [!IMPORTANT]\n> Zero mouse tracking enabled.\n\n| Layer | Tech |\n| --- | --- |\n| TUI | Ratatui |\n\n- [x] Escape filter\n- [ ] Live test\n\n```rust\npub fn greet(name: &str) -> usize {\n    // Return greeting length\n    let count = 42;\n    println!(\"Hello {name}\");\n    count\n}\n```\n\n```diff\n-old\n+new\n```";
        let lines = render_markdown_lines(md, 84);
        assert!(lines.len() >= 18);
    }

    #[test]
    fn inline_prose_keywords_use_matte_highlight_without_neon_glare() {
        let prose =
            "The file `tui.rs` uses `AppState` and **Ratatui** for smooth terminal rendering.";
        let lines = render_markdown_lines(prose, 54);
        assert!(lines.len() >= 2);
        let mut saw_inline_code = false;
        for line in &lines {
            for sp in &line.spans {
                // Inline `code` inside prose never uses neon `rgb(125, 211, 252)`
                assert_ne!(sp.style.fg, Some(Color::Rgb(125, 211, 252)));
                if sp.content.contains("tui.rs") {
                    saw_inline_code = true;
                    assert_eq!(sp.style.fg, Some(MD_INLINE_CODE_FG));
                    assert_eq!(sp.style.bg, Some(MD_INLINE_CODE_BG));
                }
                assert!(!sp.content.contains('`'));
                assert!(!sp.content.contains("**"));
            }
        }
        assert!(saw_inline_code);
    }
}
