use std::time::{Duration, Instant};

use crossterm::event::{KeyCode, KeyEvent, KeyEventKind, KeyModifiers};

/// Duration during which split ANSI CSI/OSC escape sequence tails (e.g. from laggy SSH/tmux
/// or mouse/Kitty/OSC terminal bursts) are absorbed after an `ESC [` / `ESC ]` / `ESC O` prefix.
const ESCAPE_BURST_WINDOW: Duration = Duration::from_millis(60);

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum BurstKind {
    Csi,
    Osc,
    Ss3,
}

/// Stateful keyboard filter that guarantees stray terminal escape sequences, key-release frames,
/// SGR mouse tracking bursts (`\x1b[<35;80;20M`), Kitty CSI-u tails (`110;1:3u`), and asynchronous
/// OSC replies (`\x1b]11;rgb:0d0d/1111/1717`) can NEVER type infinite characters into the prompt.
pub struct EscapeBurstFilter {
    active_burst: Option<(BurstKind, Instant)>,
    last_bare_esc_at: Option<Instant>,
}

impl Default for EscapeBurstFilter {
    fn default() -> Self {
        Self::new()
    }
}

impl EscapeBurstFilter {
    pub fn new() -> Self {
        Self {
            active_burst: None,
            last_bare_esc_at: None,
        }
    }

    /// Returns `true` if `key` is a genuine user key press/repeat that should be handled by the UI,
    /// or `false` if it is a key-release event, control garbage, or part of a split escape burst.
    pub fn allow_key(&mut self, key: KeyEvent) -> bool {
        self.allow_key_at(key, Instant::now())
    }

    pub fn allow_key_at(&mut self, key: KeyEvent, now: Instant) -> bool {
        // Lock 1: Never process Kitty key-release events as input strokes.
        if key.kind == KeyEventKind::Release {
            return false;
        }

        // Expire stale burst windows so normal human typing is never blocked.
        if let Some((_, started)) = self.active_burst {
            if now.saturating_duration_since(started) > ESCAPE_BURST_WINDOW {
                self.active_burst = None;
            }
        }
        if let Some(esc_at) = self.last_bare_esc_at {
            if now.saturating_duration_since(esc_at) > ESCAPE_BURST_WINDOW {
                self.last_bare_esc_at = None;
            }
        }

        // Check if we are currently absorbing the tail of a split CSI / OSC / SS3 sequence.
        if let Some((kind, _)) = self.active_burst {
            match key.code {
                KeyCode::Char(c) if !key.modifiers.contains(KeyModifiers::CONTROL) => {
                    match kind {
                        BurstKind::Csi => {
                            let b = c as u32;
                            // CSI parameter & intermediate bytes: 0x20..=0x3F (`0-9`, `;`, `<`, `>`, `?`, `:`)
                            if (0x20..=0x3F).contains(&b) {
                                self.active_burst = Some((BurstKind::Csi, now));
                                return false;
                            }
                            // CSI final byte: 0x40..=0x7E (`M`, `m`, `u`, `R`, `~`, `A-Z`, etc.)
                            if (0x40..=0x7E).contains(&b) {
                                self.active_burst = None;
                                return false;
                            }
                            self.active_burst = None;
                        }
                        BurstKind::Osc => {
                            // OSC ST terminator (`ESC \` -> either Esc then `\` or `Alt + '\'`)
                            if c == '\\' {
                                self.active_burst = None;
                                return false;
                            }
                            if !key.modifiers.contains(KeyModifiers::ALT) && c.is_ascii_graphic() {
                                self.active_burst = Some((BurstKind::Osc, now));
                                return false;
                            }
                            self.active_burst = None;
                        }
                        BurstKind::Ss3 => {
                            // SS3 has a single final byte (e.g. `P`, `Q`, `R`, `S`, `A-D`)
                            self.active_burst = None;
                            return false;
                        }
                    }
                }
                KeyCode::Esc => {
                    // ST (`ESC \`) terminator inside OSC
                    if kind == BurstKind::Osc {
                        self.active_burst = Some((BurstKind::Osc, now));
                        return false;
                    }
                    self.active_burst = None;
                }
                _ => {
                    self.active_burst = None;
                }
            }
        }

        // Case A: Split packet where `\x1b` arrived alone first (`crossterm` emitted bare `KeyCode::Esc`),
        // followed within 60ms by `[` (CSI), `]` (OSC), or `O` (SS3).
        if self.last_bare_esc_at.is_some() && key.modifiers == KeyModifiers::NONE {
            match key.code {
                KeyCode::Char('[') => {
                    self.last_bare_esc_at = None;
                    self.active_burst = Some((BurstKind::Csi, now));
                    return false;
                }
                KeyCode::Char(']') => {
                    self.last_bare_esc_at = None;
                    self.active_burst = Some((BurstKind::Osc, now));
                    return false;
                }
                KeyCode::Char('O') => {
                    self.last_bare_esc_at = None;
                    self.active_burst = Some((BurstKind::Ss3, now));
                    return false;
                }
                _ => {
                    self.last_bare_esc_at = None;
                }
            }
        }

        // Record bare `Esc` timestamp in case a split CSI/OSC payload follows in the next read() packet.
        if key.code == KeyCode::Esc && key.modifiers == KeyModifiers::NONE {
            self.last_bare_esc_at = Some(now);
            return true;
        }

        // Case B: Single-read unrecognized sequence where `crossterm` reported `ALT + '['` / `ALT + ']'` / `ALT + 'O'`.
        if key.modifiers == KeyModifiers::ALT {
            match key.code {
                KeyCode::Char('[') => {
                    self.active_burst = Some((BurstKind::Csi, now));
                    return false;
                }
                KeyCode::Char(']') => {
                    self.active_burst = Some((BurstKind::Osc, now));
                    return false;
                }
                KeyCode::Char('O') => {
                    self.active_burst = Some((BurstKind::Ss3, now));
                    return false;
                }
                _ => {}
            }
        }

        // Reject raw control characters disguised as KeyCode::Char.
        if let KeyCode::Char(c) = key.code {
            if c.is_control() && !key.modifiers.contains(KeyModifiers::CONTROL) {
                return false;
            }
        }

        true
    }
}

/// Strips raw ANSI CSI/OSC escape sequences and non-printable control characters from pasted text,
/// normalizing `\r\n` and `\r` into `\n`.
pub fn sanitize_pasted_text(raw: &str) -> String {
    let mut out = String::with_capacity(raw.len());
    let mut chars = raw.chars().peekable();

    while let Some(ch) = chars.next() {
        if ch == '\x1b' {
            match chars.peek().copied() {
                Some('[') => {
                    let _ = chars.next();
                    for c in chars.by_ref() {
                        let code = c as u32;
                        if (0x40..=0x7E).contains(&code) {
                            break;
                        }
                    }
                }
                Some(']') => {
                    let _ = chars.next();
                    let mut prev_esc = false;
                    for c in chars.by_ref() {
                        if c == '\x07' || (prev_esc && c == '\\') {
                            break;
                        }
                        prev_esc = c == '\x1b';
                    }
                }
                Some(_) => {
                    let _ = chars.next();
                }
                None => {}
            }
            continue;
        }
        if ch == '\r' {
            if chars.peek() == Some(&'\n') {
                let _ = chars.next();
            }
            out.push('\n');
            continue;
        }
        if ch == '\n' || ch == '\t' || !ch.is_control() {
            out.push(ch);
        }
    }
    out
}

#[derive(Debug, Clone)]
pub struct PastedBlock {
    pub placeholder: String,
    pub content: String,
}

/// Multi-line Unicode text editor for the terminal prompt with history navigation,
/// atomic Bracketed Paste chips (`[Pasted #1: 42 lines]`), `@file` mention query detection,
/// and `/command` slash palette detection.
#[derive(Debug, Clone, Default)]
pub struct ComposerEditor {
    text: String,
    cursor: usize,
    history: Vec<String>,
    history_idx: Option<usize>,
    draft_before_history: String,
    pasted_blocks: Vec<PastedBlock>,
    next_paste_id: usize,
}

impl ComposerEditor {
    pub fn new() -> Self {
        Self::default()
    }

    pub fn text(&self) -> &str {
        &self.text
    }

    pub fn cursor(&self) -> usize {
        self.cursor
    }

    pub fn set_cursor_byte(&mut self, byte_idx: usize) {
        let mut idx = byte_idx.min(self.text.len());
        while idx > 0 && !self.text.is_char_boundary(idx) {
            idx -= 1;
        }
        self.cursor = idx;
    }

    pub fn history(&self) -> &[String] {
        &self.history
    }

    pub fn load_history(&mut self, items: Vec<String>) {
        self.history = items;
        if self.history.len() > 500 {
            let drop_n = self.history.len() - 500;
            self.history.drain(0..drop_n);
        }
        self.history_idx = None;
    }

    pub fn is_empty(&self) -> bool {
        self.text.trim().is_empty()
    }

    pub fn clear(&mut self) {
        self.text.clear();
        self.cursor = 0;
        self.history_idx = None;
        self.pasted_blocks.clear();
    }

    pub fn set_text(&mut self, value: impl Into<String>) {
        self.text = value.into();
        self.cursor = self.text.len();
        self.history_idx = None;
    }

    pub fn insert_char(&mut self, ch: char) {
        if ch.is_control() && ch != '\n' && ch != '\t' {
            return;
        }
        if ch == '\t' {
            self.text.insert_str(self.cursor, "  ");
            self.cursor += 2;
        } else {
            self.text.insert(self.cursor, ch);
            self.cursor += ch.len_utf8();
        }
    }

    pub fn insert_str(&mut self, s: &str) {
        self.text.insert_str(self.cursor, s);
        self.cursor += s.len();
    }

    pub fn insert_newline(&mut self) {
        self.insert_char('\n');
    }

    /// Handles a trailing `\` + `Enter` continuation: replaces trailing `\` before cursor with `\n`.
    pub fn try_backslash_newline(&mut self) -> bool {
        if self.cursor > 0 && self.text[..self.cursor].ends_with('\\') {
            self.cursor -= 1;
            self.text.remove(self.cursor);
            self.insert_newline();
            true
        } else {
            false
        }
    }

    /// Inserts pasted text cleanly. Multi-line pastes (>= 4 lines or >= 280 chars) collapse into
    /// an inline `[Pasted #N: M lines]` chip that expands losslessly on submit.
    pub fn insert_paste(&mut self, raw: &str) {
        let cleaned = sanitize_pasted_text(raw);
        if cleaned.is_empty() {
            return;
        }
        let line_count = cleaned.lines().count().max(1);
        if line_count >= 4 || cleaned.len() >= 280 {
            self.next_paste_id += 1;
            let id = self.next_paste_id;
            let placeholder = if line_count > 1 {
                format!("[Pasted #{id}: {line_count} lines]")
            } else {
                format!("[Pasted #{id}: {} chars]", cleaned.chars().count())
            };
            self.insert_str(&placeholder);
            self.pasted_blocks.push(PastedBlock {
                placeholder,
                content: cleaned,
            });
        } else {
            self.insert_str(&cleaned);
        }
    }

    /// Expands any `[Pasted #N: ...]` chips back into their full text, records history, and resets the editor.
    pub fn take_submission(&mut self) -> Option<String> {
        if self.text.trim().is_empty() {
            return None;
        }
        let mut expanded = self.text.clone();
        for block in &self.pasted_blocks {
            if expanded.contains(&block.placeholder) {
                expanded = expanded.replace(&block.placeholder, &block.content);
            }
        }
        let trimmed_history = self.text.trim().to_string();
        if self.history.last() != Some(&trimmed_history) {
            self.history.push(trimmed_history);
            if self.history.len() > 500 {
                self.history.remove(0);
            }
        }
        self.clear();
        Some(expanded)
    }

    pub fn backspace(&mut self) {
        if self.cursor == 0 {
            return;
        }
        // If cursor sits right at the end of a `[Pasted #N: ...]` placeholder, remove the whole chip cleanly.
        if let Some(chip_len) = self
            .pasted_blocks
            .iter()
            .find(|b| self.text[..self.cursor].ends_with(&b.placeholder))
            .map(|b| b.placeholder.len())
        {
            let start = self.cursor - chip_len;
            self.text.replace_range(start..self.cursor, "");
            self.cursor = start;
            return;
        }
        let prev = prev_char_boundary(&self.text, self.cursor);
        self.text.replace_range(prev..self.cursor, "");
        self.cursor = prev;
    }

    pub fn delete_forward(&mut self) {
        if self.cursor >= self.text.len() {
            return;
        }
        let next = next_char_boundary(&self.text, self.cursor);
        self.text.replace_range(self.cursor..next, "");
    }

    pub fn delete_word_back(&mut self) {
        if self.cursor == 0 {
            return;
        }
        let target = word_left_boundary(&self.text, self.cursor);
        self.text.replace_range(target..self.cursor, "");
        self.cursor = target;
    }

    pub fn kill_to_line_start(&mut self) {
        let start = current_line_start(&self.text, self.cursor);
        if start < self.cursor {
            self.text.replace_range(start..self.cursor, "");
            self.cursor = start;
        }
    }

    pub fn kill_to_line_end(&mut self) {
        let end = current_line_end(&self.text, self.cursor);
        if self.cursor < end {
            self.text.replace_range(self.cursor..end, "");
        } else if self.cursor < self.text.len() {
            self.delete_forward();
        }
    }

    pub fn move_left(&mut self) {
        if self.cursor > 0 {
            self.cursor = prev_char_boundary(&self.text, self.cursor);
        }
    }

    pub fn move_right(&mut self) {
        if self.cursor < self.text.len() {
            self.cursor = next_char_boundary(&self.text, self.cursor);
        }
    }

    pub fn move_word_left(&mut self) {
        self.cursor = word_left_boundary(&self.text, self.cursor);
    }

    pub fn move_word_right(&mut self) {
        self.cursor = word_right_boundary(&self.text, self.cursor);
    }

    pub fn move_line_start(&mut self) {
        self.cursor = current_line_start(&self.text, self.cursor);
    }

    pub fn move_line_end(&mut self) {
        self.cursor = current_line_end(&self.text, self.cursor);
    }

    pub fn move_up_or_history(&mut self) {
        let line_start = current_line_start(&self.text, self.cursor);
        if line_start > 0 {
            let col_chars = self.text[line_start..self.cursor].chars().count();
            let prev_line_end = line_start - 1;
            let prev_line_start = current_line_start(&self.text, prev_line_end);
            self.cursor = advance_chars(&self.text, prev_line_start, prev_line_end, col_chars);
            return;
        }
        // On first line -> navigate prompt history older
        if self.history.is_empty() {
            return;
        }
        let next_idx = match self.history_idx {
            None => {
                self.draft_before_history = self.text.clone();
                self.history.len() - 1
            }
            Some(0) => 0,
            Some(i) => i - 1,
        };
        self.history_idx = Some(next_idx);
        self.text = self.history[next_idx].clone();
        self.cursor = self.text.len();
    }

    pub fn move_down_or_history(&mut self) {
        let line_end = current_line_end(&self.text, self.cursor);
        if line_end < self.text.len() {
            let line_start = current_line_start(&self.text, self.cursor);
            let col_chars = self.text[line_start..self.cursor].chars().count();
            let next_line_start = line_end + 1;
            let next_line_end = current_line_end(&self.text, next_line_start);
            self.cursor = advance_chars(&self.text, next_line_start, next_line_end, col_chars);
            return;
        }
        // On last line -> navigate prompt history newer
        let Some(idx) = self.history_idx else {
            return;
        };
        if idx + 1 < self.history.len() {
            let next_idx = idx + 1;
            self.history_idx = Some(next_idx);
            self.text = self.history[next_idx].clone();
            self.cursor = self.text.len();
        } else {
            self.history_idx = None;
            self.text = std::mem::take(&mut self.draft_before_history);
            self.cursor = self.text.len();
        }
    }

    /// If the user is typing a leading `/command` token (no newline before cursor, cursor in first token),
    /// returns the slash query without the leading `/`.
    pub fn active_slash_query(&self) -> Option<&str> {
        let trimmed_start = self.text.trim_start_matches(' ');
        let leading_spaces = self.text.len() - trimmed_start.len();
        if !trimmed_start.starts_with('/') || self.cursor <= leading_spaces {
            return None;
        }
        if self.text.contains('\n') {
            return None;
        }
        let first_space = trimmed_start
            .find(char::is_whitespace)
            .unwrap_or(trimmed_start.len());
        let token_end = leading_spaces + first_space;
        if self.cursor > token_end {
            return None;
        }
        Some(&self.text[leading_spaces + 1..self.cursor])
    }

    /// If the token right before `cursor` starts with `@` (at beginning of text or after whitespace),
    /// returns `(at_byte_index, cursor_byte_index, query_after_at)`.
    pub fn active_mention_query(&self) -> Option<(usize, usize, &str)> {
        let before = &self.text[..self.cursor];
        let token_start = before
            .rfind(char::is_whitespace)
            .map(|idx| idx + before[idx..].chars().next().map_or(1, char::len_utf8))
            .unwrap_or(0);
        let token = &before[token_start..];
        let query = token.strip_prefix('@')?;
        if query.contains('@') {
            return None;
        }
        Some((token_start, self.cursor, query))
    }

    pub fn complete_mention(&mut self, start_byte: usize, end_byte: usize, file_path: &str) {
        let replacement = format!("@{file_path} ");
        self.text.replace_range(start_byte..end_byte, &replacement);
        self.cursor = start_byte + replacement.len();
    }

    pub fn complete_slash_command(&mut self, command: &str, trailing_space: bool) {
        let clean = if command.starts_with('/') {
            command.to_string()
        } else {
            format!("/{command}")
        };
        self.text = if trailing_space {
            format!("{clean} ")
        } else {
            clean
        };
        self.cursor = self.text.len();
    }
}

fn prev_char_boundary(s: &str, idx: usize) -> usize {
    s[..idx].char_indices().last().map_or(0, |(i, _)| i)
}

fn next_char_boundary(s: &str, idx: usize) -> usize {
    s[idx..]
        .chars()
        .next()
        .map_or(s.len(), |c| idx + c.len_utf8())
}

fn current_line_start(s: &str, idx: usize) -> usize {
    s[..idx].rfind('\n').map_or(0, |pos| pos + 1)
}

fn current_line_end(s: &str, idx: usize) -> usize {
    s[idx..].find('\n').map_or(s.len(), |pos| idx + pos)
}

fn advance_chars(s: &str, start: usize, end: usize, count: usize) -> usize {
    s[start..end]
        .char_indices()
        .nth(count)
        .map_or(end, |(offset, _)| start + offset)
}

fn word_left_boundary(s: &str, idx: usize) -> usize {
    let before = &s[..idx];
    let trimmed = before.trim_end_matches(char::is_whitespace);
    if trimmed.is_empty() {
        return 0;
    }
    trimmed
        .rfind(|c: char| c.is_whitespace() || "/.-_@".contains(c))
        .map(|pos| {
            let next = pos + trimmed[pos..].chars().next().map_or(1, char::len_utf8);
            if next >= trimmed.len() {
                pos
            } else {
                next
            }
        })
        .unwrap_or(0)
}

fn word_right_boundary(s: &str, idx: usize) -> usize {
    let after = &s[idx..];
    let mut chars = after.char_indices().peekable();
    while let Some((_, c)) = chars.peek() {
        if c.is_whitespace() {
            let _ = chars.next();
        } else {
            break;
        }
    }
    while let Some((offset, c)) = chars.next() {
        if c.is_whitespace() || "/.-_@".contains(c) {
            return idx + offset + c.len_utf8();
        }
    }
    s.len()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn blocks_kitty_key_release_and_split_sgr_mouse_bursts() {
        let mut filter = EscapeBurstFilter::new();
        let t0 = Instant::now();

        // 1. Kitty key-release event must NEVER pass
        let release = KeyEvent::new_with_kind(
            KeyCode::Char('a'),
            KeyModifiers::NONE,
            KeyEventKind::Release,
        );
        assert!(!filter.allow_key_at(release, t0));

        // 2. Split SGR mouse motion sequence: `\x1b` + `[<35;80;20M`
        // crossterm parses split ESC + '[' as Alt+'[', followed by '<','3','5',';','8','0',';','2','0','M'
        assert!(!filter.allow_key_at(KeyEvent::new(KeyCode::Char('['), KeyModifiers::ALT), t0));
        for (i, ch) in "<35;80;20M".chars().enumerate() {
            let ev = KeyEvent::new(KeyCode::Char(ch), KeyModifiers::NONE);
            assert!(
                !filter.allow_key_at(ev, t0 + Duration::from_millis(i as u64)),
                "mouse byte {ch} leaked!"
            );
        }

        // 3. Normal character immediately after CSI final byte 'M' MUST be allowed!
        assert!(filter.allow_key_at(
            KeyEvent::new(KeyCode::Char('h'), KeyModifiers::NONE),
            t0 + Duration::from_millis(12)
        ));
    }

    #[test]
    fn blocks_split_osc_11_background_color_reply() {
        let mut filter = EscapeBurstFilter::new();
        let t0 = Instant::now();

        // Split `\x1b]11;rgb:0d0d/1111/1717\x1b\`
        assert!(!filter.allow_key_at(KeyEvent::new(KeyCode::Char(']'), KeyModifiers::ALT), t0));
        for ch in "11;rgb:0d0d/1111/1717".chars() {
            assert!(!filter.allow_key_at(
                KeyEvent::new(KeyCode::Char(ch), KeyModifiers::NONE),
                t0 + Duration::from_millis(2)
            ));
        }
        assert!(!filter.allow_key_at(
            KeyEvent::new(KeyCode::Esc, KeyModifiers::NONE),
            t0 + Duration::from_millis(3)
        ));
        assert!(!filter.allow_key_at(
            KeyEvent::new(KeyCode::Char('\\'), KeyModifiers::NONE),
            t0 + Duration::from_millis(4)
        ));
        // Subsequent user typing works normally
        assert!(filter.allow_key_at(
            KeyEvent::new(KeyCode::Char('k'), KeyModifiers::NONE),
            t0 + Duration::from_millis(5)
        ));

        // Also test split packet where crossterm emitted bare KeyCode::Esc first, then '[' + '<35;80;20M',
        // and OSC terminated by Alt+'\'
        let t1 = t0 + Duration::from_millis(100);
        assert!(filter.allow_key_at(KeyEvent::new(KeyCode::Esc, KeyModifiers::NONE), t1));
        assert!(!filter.allow_key_at(
            KeyEvent::new(KeyCode::Char('['), KeyModifiers::NONE),
            t1 + Duration::from_millis(4)
        ));
        for ch in "<35;80;20M".chars() {
            assert!(!filter.allow_key_at(
                KeyEvent::new(KeyCode::Char(ch), KeyModifiers::NONE),
                t1 + Duration::from_millis(5)
            ));
        }
        assert!(filter.allow_key_at(
            KeyEvent::new(KeyCode::Esc, KeyModifiers::NONE),
            t1 + Duration::from_millis(9)
        ));
        assert!(!filter.allow_key_at(
            KeyEvent::new(KeyCode::Char(']'), KeyModifiers::NONE),
            t1 + Duration::from_millis(13)
        ));
        for ch in "11;rgb:0d0d/1111/1717".chars() {
            assert!(!filter.allow_key_at(
                KeyEvent::new(KeyCode::Char(ch), KeyModifiers::NONE),
                t1 + Duration::from_millis(14)
            ));
        }
        assert!(!filter.allow_key_at(
            KeyEvent::new(KeyCode::Char('\\'), KeyModifiers::ALT),
            t1 + Duration::from_millis(15)
        ));
        assert!(filter.allow_key_at(
            KeyEvent::new(KeyCode::Char('z'), KeyModifiers::NONE),
            t1 + Duration::from_millis(16)
        ));
    }

    #[test]
    fn sanitizes_ansi_and_collapses_multiline_pastes() {
        let mut ed = ComposerEditor::new();
        ed.insert_str("Fix this:\n");
        let raw_paste = "\x1b[31mline1\x1b[0m\r\nline2\r\nline3\r\nline4\r\nline5";
        ed.insert_paste(raw_paste);
        assert!(ed.text().contains("[Pasted #1: 5 lines]"));

        let submitted = ed.take_submission().expect("submission");
        assert_eq!(submitted, "Fix this:\nline1\nline2\nline3\nline4\nline5");
    }

    #[test]
    fn detects_slash_and_file_mention_queries() {
        let mut ed = ComposerEditor::new();
        ed.insert_str("/mod");
        assert_eq!(ed.active_slash_query(), Some("mod"));

        ed.set_text("Inspect @src/tu");
        let (start, end, q) = ed.active_mention_query().expect("mention");
        assert_eq!(q, "src/tu");
        ed.complete_mention(start, end, "src/tui.rs");
        assert_eq!(ed.text(), "Inspect @src/tui.rs ");
    }
}
