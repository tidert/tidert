use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::time::{Instant, SystemTime, UNIX_EPOCH};

use serde::{Deserialize, Serialize};
use serde_json::Value;

use crate::config::config_dir;
use crate::crypto::base64_standard;
use crate::state::strip_module_prefix;

// ---------------------------------------------------------------------------
// 1. Persistent Cross-Session Prompt History (`~/.config/tidecode/history.jsonl`)
// ---------------------------------------------------------------------------

pub fn history_file_path() -> PathBuf {
    config_dir().join("history.jsonl")
}

#[derive(Serialize, Deserialize)]
struct HistoryRecord {
    prompt: String,
    ts: u64,
}

pub fn load_prompt_history() -> Vec<String> {
    let path = history_file_path();
    let Ok(raw) = std::fs::read_to_string(path) else {
        return Vec::new();
    };
    let mut out: Vec<String> = Vec::new();
    for line in raw.lines() {
        let trimmed = line.trim();
        if trimmed.is_empty() {
            continue;
        }
        if let Ok(rec) = serde_json::from_str::<HistoryRecord>(trimmed) {
            let p = rec.prompt.trim().to_string();
            if !p.is_empty() && out.last() != Some(&p) {
                out.push(p);
            }
        }
    }
    if out.len() > 500 {
        let drop_n = out.len() - 500;
        out.drain(0..drop_n);
    }
    out
}

pub fn append_prompt_history(prompt: &str) {
    let clean = prompt.trim();
    if clean.is_empty() || clean.starts_with('/') {
        return;
    }
    let dir = config_dir();
    if std::fs::create_dir_all(&dir).is_err() {
        return;
    }
    let ts = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0);
    let rec = HistoryRecord {
        prompt: clean.to_string(),
        ts,
    };
    let Ok(line) = serde_json::to_string(&rec) else {
        return;
    };
    let path = history_file_path();
    if let Ok(mut f) = std::fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(&path)
    {
        let _ = writeln!(f, "{line}");
    }
}

// ---------------------------------------------------------------------------
// 2. Granular Project & Global Tool Permission Rules (`.tide/permissions.json`)
// ---------------------------------------------------------------------------

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct PermissionRule {
    pub pattern: String,
    pub scope: String, // "project" | "global"
}

#[derive(Debug, Clone, Default, Serialize, Deserialize)]
struct PermissionStoreFile {
    #[serde(default)]
    allow: Vec<String>,
}

pub fn project_permissions_path(workdir: &str) -> PathBuf {
    Path::new(workdir).join(".tide").join("permissions.json")
}

pub fn global_permissions_path() -> PathBuf {
    config_dir().join("permissions.json")
}

pub fn load_permission_rules(workdir: &str) -> Vec<PermissionRule> {
    let mut rules = Vec::new();
    for (scope, path) in [
        ("project", project_permissions_path(workdir)),
        ("global", global_permissions_path()),
    ] {
        if let Ok(raw) = std::fs::read_to_string(path) {
            if let Ok(parsed) = serde_json::from_str::<PermissionStoreFile>(&raw) {
                for pat in parsed.allow {
                    let clean = pat.trim().to_string();
                    if !clean.is_empty()
                        && !rules
                            .iter()
                            .any(|r: &PermissionRule| r.pattern == clean && r.scope == scope)
                    {
                        rules.push(PermissionRule {
                            pattern: clean,
                            scope: scope.to_string(),
                        });
                    }
                }
            }
        }
    }
    rules
}

pub fn save_permission_rules_for_scope(
    workdir: &str,
    scope: &str,
    rules: &[PermissionRule],
) -> Result<(), String> {
    let target = if scope == "global" {
        global_permissions_path()
    } else {
        project_permissions_path(workdir)
    };
    if let Some(parent) = target.parent() {
        std::fs::create_dir_all(parent).map_err(|e| format!("mkdir failed: {e}"))?;
    }
    let allow: Vec<String> = rules
        .iter()
        .filter(|r| r.scope == scope)
        .map(|r| r.pattern.clone())
        .collect();
    let payload = PermissionStoreFile { allow };
    let raw = serde_json::to_string_pretty(&payload).map_err(|e| e.to_string())?;
    std::fs::write(&target, format!("{raw}\n")).map_err(|e| format!("write failed: {e}"))
}

pub fn derive_smart_permission_rule(
    tool_name: &str,
    shell_cmd: Option<&str>,
    file_path: Option<&str>,
) -> String {
    let short = strip_module_prefix(tool_name);
    let lower = short.to_lowercase();
    if let Some(cmd) = shell_cmd.map(str::trim).filter(|s| !s.is_empty()) {
        let first_seg = cmd
            .split(&['|', '&', ';', '\n'][..])
            .next()
            .unwrap_or(cmd)
            .trim();
        let tokens: Vec<&str> = first_seg.split_whitespace().collect();
        if tokens.len() >= 2
            && matches!(
                tokens[0],
                "cargo"
                    | "git"
                    | "npm"
                    | "pnpm"
                    | "yarn"
                    | "bun"
                    | "pytest"
                    | "python"
                    | "python3"
                    | "go"
                    | "make"
                    | "just"
                    | "docker"
                    | "kubectl"
                    | "gh"
            )
        {
            return format!("{short}({} {}*)", tokens[0], tokens[1]);
        } else if let Some(bin) = tokens.first() {
            return format!("{short}({bin}*)");
        }
    }
    if (lower.contains("edit") || lower.contains("write"))
        && file_path.is_some_and(|p| !p.trim().is_empty())
    {
        return short.to_string();
    }
    short.to_string()
}

pub fn matches_permission_rule(
    pattern: &str,
    tool_name: &str,
    shell_cmd: Option<&str>,
    file_path: Option<&str>,
) -> bool {
    let pat = pattern.trim();
    if pat.is_empty() {
        return false;
    }
    if pat == "*" {
        return true;
    }
    let short = strip_module_prefix(tool_name);
    if let Some(open_paren) = pat.find('(') {
        if let Some(inner) = pat[open_paren + 1..].strip_suffix(')') {
            let rule_tool = pat[..open_paren].trim();
            if !rule_tool.eq_ignore_ascii_case(short) && !rule_tool.eq_ignore_ascii_case(tool_name)
            {
                return false;
            }
            let subject = shell_cmd.or(file_path).unwrap_or("").trim();
            return wildcard_prefix_match(inner.trim(), subject);
        }
    }
    if let Some(prefix) = pat.strip_suffix('*') {
        short.starts_with(prefix) || tool_name.starts_with(prefix)
    } else {
        pat.eq_ignore_ascii_case(short) || pat.eq_ignore_ascii_case(tool_name)
    }
}

fn wildcard_prefix_match(pattern: &str, subject: &str) -> bool {
    if pattern == "*" {
        return true;
    }
    if let Some(prefix) = pattern.strip_suffix('*') {
        subject.starts_with(prefix)
    } else {
        subject == pattern
    }
}

pub fn matches_any_permission_rule(
    rules: &[PermissionRule],
    tool_name: &str,
    shell_cmd: Option<&str>,
    file_path: Option<&str>,
    has_guard_rule: bool,
) -> Option<String> {
    if has_guard_rule {
        return None;
    }
    for r in rules {
        if matches_permission_rule(&r.pattern, tool_name, shell_cmd, file_path) {
            return Some(r.pattern.clone());
        }
    }
    None
}

/// Extracts `(diff_preview, shell_command, file_path)` from an `approval.requested` JSON object
/// so `ToolApproval` can render a real colored unified diff or framed shell command box!
pub fn extract_rich_approval_details(
    tool_name: &str,
    data: &Value,
) -> (Option<String>, Option<String>, Option<String>) {
    let params = data.get("params").unwrap_or(data);
    let file_path = params
        .get("path")
        .or_else(|| params.get("file_path"))
        .or_else(|| params.get("file"))
        .or_else(|| data.get("path"))
        .and_then(Value::as_str)
        .filter(|s| !s.trim().is_empty())
        .map(str::to_string);

    let shell_command = params
        .get("command")
        .or_else(|| params.get("cmd"))
        .or_else(|| params.get("CommandLine"))
        .and_then(Value::as_str)
        .filter(|s| !s.trim().is_empty())
        .map(str::to_string);

    // 1. Explicit unified diff field from runtime
    if let Some(explicit_diff) = data
        .get("diff")
        .or_else(|| params.get("diff"))
        .or_else(|| params.get("patch"))
        .and_then(Value::as_str)
        .filter(|s| !s.trim().is_empty())
    {
        return (Some(explicit_diff.to_string()), shell_command, file_path);
    }

    // 2. If `card` itself looks like a unified diff (`@@`, `--- `, `+++ `, or `+`/`-` lines)
    if let Some(card) = data.get("card").and_then(Value::as_str) {
        let has_diff_markers = card.lines().any(|l| {
            l.starts_with("@@")
                || l.starts_with("+++ ")
                || l.starts_with("--- ")
                || (l.starts_with('+') && !l.starts_with("+++"))
                || (l.starts_with('-') && !l.starts_with("---"))
        });
        if has_diff_markers {
            return (Some(card.to_string()), shell_command, file_path);
        }
    }

    // 3. Synthesize unified diff from `(old_string, new_string)` or `(target, replacement)` or `edits`
    let mut diff_lines: Vec<String> = Vec::new();
    if let Some(ref p) = file_path {
        if let (Some(old_s), Some(new_s)) = (
            params
                .get("old_string")
                .or_else(|| params.get("old_text"))
                .or_else(|| params.get("target"))
                .or_else(|| params.get("Target"))
                .and_then(Value::as_str),
            params
                .get("new_string")
                .or_else(|| params.get("new_text"))
                .or_else(|| params.get("replacement"))
                .or_else(|| params.get("Replacement"))
                .and_then(Value::as_str),
        ) {
            diff_lines.push(format!("--- a/{p}"));
            diff_lines.push(format!("+++ b/{p}"));
            diff_lines.push("@@ edit @@".to_string());
            for l in old_s.lines().take(60) {
                diff_lines.push(format!("-{l}"));
            }
            for l in new_s.lines().take(80) {
                diff_lines.push(format!("+{l}"));
            }
        } else if let Some(edits) = params
            .get("edits")
            .or_else(|| params.get("Edits"))
            .and_then(Value::as_array)
        {
            diff_lines.push(format!("--- a/{p}"));
            diff_lines.push(format!("+++ b/{p}"));
            for (idx, ed) in edits.iter().take(6).enumerate() {
                let old_s = ed
                    .get("old_string")
                    .or_else(|| ed.get("target"))
                    .or_else(|| ed.get("Target"))
                    .and_then(Value::as_str)
                    .unwrap_or("");
                let new_s = ed
                    .get("new_string")
                    .or_else(|| ed.get("replacement"))
                    .or_else(|| ed.get("Replacement"))
                    .and_then(Value::as_str)
                    .unwrap_or("");
                diff_lines.push(format!("@@ hunk #{} @@", idx + 1));
                for l in old_s.lines().take(20) {
                    diff_lines.push(format!("-{l}"));
                }
                for l in new_s.lines().take(25) {
                    diff_lines.push(format!("+{l}"));
                }
            }
        } else if strip_module_prefix(tool_name).contains("write") {
            if let Some(content) = params
                .get("content")
                .or_else(|| params.get("Content"))
                .and_then(Value::as_str)
            {
                diff_lines.push(format!("+++ b/{p} (new/overwrite)"));
                for l in content.lines().take(45) {
                    diff_lines.push(format!("+{l}"));
                }
                let total = content.lines().count();
                if total > 45 {
                    diff_lines.push(format!("@@ ... +{} more lines @@", total - 45));
                }
            }
        }
    }

    let synth = if diff_lines.is_empty() {
        None
    } else {
        Some(diff_lines.join("\n"))
    };
    (synth, shell_command, file_path)
}

// ---------------------------------------------------------------------------
// 3. System Clipboard (OSC 52 + Local Wayland/X11/macOS) & Image Paste (`Alt+V`)
// ---------------------------------------------------------------------------

pub fn detect_clipboard_backend() -> &'static str {
    if command_exists("wl-copy") {
        "wl-copy + OSC 52"
    } else if command_exists("xclip") {
        "xclip + OSC 52"
    } else if command_exists("xsel") {
        "xsel + OSC 52"
    } else if command_exists("pbcopy") {
        "pbcopy + OSC 52"
    } else {
        "OSC 52 terminal sequence"
    }
}

pub fn copy_text_to_clipboard(text: &str) -> Result<&'static str, String> {
    if text.is_empty() {
        return Err("Nothing to copy".into());
    }
    // 1. Always emit OSC 52 (`\x1b]52;c;<base64>\x07`) so SSH/tmux/modern terminals receive it
    let b64 = base64_standard(text.as_bytes());
    if b64.len() <= 100_000 {
        let mut out = std::io::stdout();
        let _ = write!(out, "\x1b]52;c;{b64}\x07");
        let _ = out.flush();
    }

    // 2. Also pipe to native OS clipboard daemon when available
    let candidates: &[(&str, &[&str], Option<&[&str]>, &str)] = &[
        ("wl-copy", &[], Some(&["--primary"]), "Wayland clipboard"),
        (
            "xclip",
            &["-selection", "clipboard"],
            Some(&["-selection", "primary"]),
            "X11 clipboard",
        ),
        (
            "xsel",
            &["--clipboard", "--input"],
            Some(&["--primary", "--input"]),
            "X11 clipboard",
        ),
        ("pbcopy", &[], None, "macOS clipboard"),
        ("clip.exe", &[], None, "Windows clipboard"),
    ];
    for (bin, args, primary_args, label) in candidates {
        if !command_exists(bin) {
            continue;
        }
        if let Ok(mut child) = Command::new(bin)
            .args(*args)
            .stdin(Stdio::piped())
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn()
        {
            if let Some(mut stdin) = child.stdin.take() {
                let _ = stdin.write_all(text.as_bytes());
            }
            if child.wait().is_ok_and(|s| s.success()) {
                // Also mirror into Linux PRIMARY selection so middle-click / Shift+Insert pastes seamlessly
                if let Some(p_args) = primary_args {
                    if let Ok(mut p_child) = Command::new(bin)
                        .args(*p_args)
                        .stdin(Stdio::piped())
                        .stdout(Stdio::null())
                        .stderr(Stdio::null())
                        .spawn()
                    {
                        if let Some(mut p_in) = p_child.stdin.take() {
                            let _ = p_in.write_all(text.as_bytes());
                        }
                        let _ = p_child.wait();
                    }
                }
                return Ok(label);
            }
        }
    }

    Ok("terminal clipboard (OSC 52)")
}

pub fn capture_clipboard_image_png() -> Result<PathBuf, String> {
    let ts = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis())
        .unwrap_or(0);
    let target = std::env::temp_dir().join(format!("tide-clipboard-{ts}.png"));

    // 1. Wayland `wl-paste`
    if command_exists("wl-paste") {
        if let Ok(types_out) = Command::new("wl-paste").arg("--list-types").output() {
            let types_str = String::from_utf8_lossy(&types_out.stdout);
            if types_str.lines().any(|t| t.trim() == "image/png") {
                if let Ok(img_out) = Command::new("wl-paste")
                    .args(["--type", "image/png"])
                    .output()
                {
                    if is_valid_png(&img_out.stdout) {
                        std::fs::write(&target, &img_out.stdout)
                            .map_err(|e| format!("Failed saving clipboard PNG: {e}"))?;
                        return Ok(target);
                    }
                }
            }
        }
    }

    // 2. X11 `xclip`
    if command_exists("xclip") {
        if let Ok(img_out) = Command::new("xclip")
            .args(["-selection", "clipboard", "-t", "image/png", "-o"])
            .output()
        {
            if img_out.status.success() && is_valid_png(&img_out.stdout) {
                std::fs::write(&target, &img_out.stdout)
                    .map_err(|e| format!("Failed saving clipboard PNG: {e}"))?;
                return Ok(target);
            }
        }
    }

    // 3. macOS `pngpaste`
    if command_exists("pngpaste") {
        let ok = Command::new("pngpaste")
            .arg(&target)
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .status()
            .is_ok_and(|s| s.success());
        if ok && target.exists() {
            return Ok(target);
        }
    }

    Err("No PNG image found in system clipboard (take a screenshot first, or use /attach)".into())
}

fn is_valid_png(bytes: &[u8]) -> bool {
    bytes.len() > 24 && bytes.starts_with(b"\x89PNG\r\n\x1a\n")
}

#[derive(Debug, Clone)]
pub struct CopyCandidate {
    pub label: String,
    pub preview: String,
    pub content: String,
}

pub fn extract_copy_candidates(markdown: &str) -> Vec<CopyCandidate> {
    let mut blocks: Vec<(String, Vec<String>)> = Vec::new();
    let mut current: Option<(String, Vec<String>)> = None;

    for line in markdown.lines() {
        let trimmed = line.trim_start();
        if let Some(rest) = trimmed.strip_prefix("```") {
            if let Some(done) = current.take() {
                if !done.1.is_empty() {
                    blocks.push(done);
                }
            } else {
                let lang = rest.trim();
                current = Some((
                    if lang.is_empty() {
                        "code".to_string()
                    } else {
                        lang.to_string()
                    },
                    Vec::new(),
                ));
            }
        } else if let Some((_, ref mut buf)) = current {
            buf.push(line.to_string());
        }
    }
    if let Some(done) = current.take() {
        if !done.1.is_empty() {
            blocks.push(done);
        }
    }

    let mut out = Vec::new();
    // Put latest code blocks first (most common developer need!)
    let total_blocks = blocks.len();
    for (rev_i, (lang, lines)) in blocks.into_iter().rev().enumerate() {
        let num = total_blocks - rev_i;
        let first_non_empty = lines
            .iter()
            .find(|l| !l.trim().is_empty())
            .map(|l| l.trim().to_string())
            .unwrap_or_default();
        let line_cnt = lines.len();
        out.push(CopyCandidate {
            label: format!("Code #{num} [{lang}] ({line_cnt} lines)"),
            preview: first_non_empty,
            content: lines.join("\n"),
        });
    }

    let trimmed_md = markdown.trim();
    if !trimmed_md.is_empty() {
        let first_line = trimmed_md.lines().next().unwrap_or("").trim().to_string();
        out.push(CopyCandidate {
            label: format!(
                "Full Response Markdown ({} chars)",
                trimmed_md.chars().count()
            ),
            preview: first_line,
            content: trimmed_md.to_string(),
        });
    }

    out
}

// ---------------------------------------------------------------------------
// 4. Live Microphone Voice Recording (`/voice` & `Alt+D`)
// ---------------------------------------------------------------------------

pub struct LiveVoiceRecorder {
    pub backend_name: &'static str,
    pub wav_path: PathBuf,
    pub started_at: Instant,
    child: Child,
}

pub fn detect_audio_recorder_name() -> Option<&'static str> {
    for bin in ["pw-record", "arecord", "parecord", "ffmpeg", "rec"] {
        if command_exists(bin) {
            return Some(bin);
        }
    }
    None
}

impl LiveVoiceRecorder {
    pub fn start() -> Result<Self, String> {
        let ts = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .map(|d| d.as_millis())
            .unwrap_or(0);
        let wav_path =
            std::env::temp_dir().join(format!("tide-voice-{}-{ts}.wav", std::process::id()));
        let wav_str = wav_path.to_string_lossy().to_string();

        let attempts: &[(&str, Vec<String>)] = &[
            (
                "pw-record",
                vec![
                    "--rate".into(),
                    "16000".into(),
                    "--channels".into(),
                    "1".into(),
                    wav_str.clone(),
                ],
            ),
            (
                "arecord",
                vec![
                    "-q".into(),
                    "-f".into(),
                    "S16_LE".into(),
                    "-r".into(),
                    "16000".into(),
                    "-c".into(),
                    "1".into(),
                    "-t".into(),
                    "wav".into(),
                    wav_str.clone(),
                ],
            ),
            (
                "parecord",
                vec![
                    "--file-format=wav".into(),
                    "--rate=16000".into(),
                    "--channels=1".into(),
                    wav_str.clone(),
                ],
            ),
            (
                "ffmpeg",
                vec![
                    "-y".into(),
                    "-loglevel".into(),
                    "quiet".into(),
                    "-f".into(),
                    if cfg!(target_os = "macos") {
                        "avfoundation"
                    } else {
                        "pulse"
                    }
                    .into(),
                    "-i".into(),
                    if cfg!(target_os = "macos") {
                        ":0"
                    } else {
                        "default"
                    }
                    .into(),
                    "-ar".into(),
                    "16000".into(),
                    "-ac".into(),
                    "1".into(),
                    wav_str.clone(),
                ],
            ),
            (
                "rec",
                vec![
                    "-q".into(),
                    "-r".into(),
                    "16000".into(),
                    "-c".into(),
                    "1".into(),
                    "-b".into(),
                    "16".into(),
                    wav_str,
                ],
            ),
        ];

        for (bin, args) in attempts {
            if !command_exists(bin) {
                continue;
            }
            if let Ok(child) = Command::new(bin)
                .args(args)
                .stdin(Stdio::null())
                .stdout(Stdio::null())
                .stderr(Stdio::null())
                .spawn()
            {
                return Ok(Self {
                    backend_name: bin,
                    wav_path,
                    started_at: Instant::now(),
                    child,
                });
            }
        }

        Err(
            "No microphone recorder found (install pipewire `pw-record`, `alsa-utils`, or `ffmpeg`)"
                .into(),
        )
    }

    pub fn elapsed_secs(&self) -> u64 {
        self.started_at.elapsed().as_secs()
    }

    pub fn waveform_bar(&self, tick: usize) -> String {
        const BARS: &[char] = &['▂', '▃', '▄', '▅', '▆', '▇', '█'];
        // Estimate live audio energy from recent PCM tail amplitude if file exists!
        let energy = sample_recent_wav_energy(&self.wav_path);
        let mut out = String::with_capacity(48);
        for i in 0..18 {
            let phase = (tick.wrapping_mul(3).wrapping_add(i * 5)) % 11;
            let wave = if phase > 5 { 10 - phase } else { phase }; // 0..=5
            let idx = if energy > 0 {
                (wave + energy).min(6)
            } else {
                (wave / 2).min(2)
            };
            out.push(BARS[idx]);
        }
        out
    }

    pub fn stop_to_wav_file(mut self) -> Result<(PathBuf, u64), String> {
        #[cfg(unix)]
        {
            let pid = self.child.id().to_string();
            let _ = Command::new("kill")
                .args(["-INT", &pid])
                .stdout(Stdio::null())
                .stderr(Stdio::null())
                .status();
        }
        for _ in 0..12 {
            if let Ok(Some(_)) = self.child.try_wait() {
                break;
            }
            std::thread::sleep(std::time::Duration::from_millis(30));
        }
        let _ = self.child.kill();
        let _ = self.child.wait();

        let len = std::fs::metadata(&self.wav_path)
            .map(|m| m.len())
            .map_err(|e| format!("Failed reading recorded audio: {e}"))?;
        if len <= 64 {
            let _ = std::fs::remove_file(&self.wav_path);
            return Err("Recorded audio was empty (check microphone input)".into());
        }
        Ok((self.wav_path, len))
    }

    pub fn cancel(mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
        let _ = std::fs::remove_file(&self.wav_path);
    }
}

fn sample_recent_wav_energy(path: &Path) -> usize {
    use std::io::{Read, Seek, SeekFrom};
    let Ok(mut f) = std::fs::File::open(path) else {
        return 0;
    };
    let Ok(meta) = f.metadata() else {
        return 0;
    };
    if meta.len() < 1068 {
        return 1;
    }
    if f.seek(SeekFrom::End(-1024)).is_err() {
        return 1;
    }
    let mut buf = [0u8; 1024];
    if f.read_exact(&mut buf).is_err() {
        return 1;
    }
    let mut peak: u32 = 0;
    for pair in buf.chunks_exact(2) {
        let s = i16::from_le_bytes([pair[0], pair[1]]).unsigned_abs() as u32;
        if s > peak {
            peak = s;
        }
    }
    match peak {
        0..=180 => 0,
        181..=700 => 1,
        701..=1800 => 2,
        1801..=4500 => 3,
        4501..=9000 => 4,
        _ => 5,
    }
}

// ---------------------------------------------------------------------------
// 5. Smart `@` Context Mentions (`@git:diff`, `@git:status`, `@git:log`, `@tree`)
//    & Live Git Diff Shortstat (`+N -M`)
// ---------------------------------------------------------------------------

pub const SMART_MENTIONS: &[(&str, &str)] = &[
    ("git:diff", "Inject current git diff (staged + unstaged)"),
    ("git:status", "Inject current branch & git status -sb"),
    ("git:log", "Inject latest 15 git commits"),
    ("tree", "Inject clean 2-level workspace file tree"),
];

pub fn expand_smart_mentions(prompt: &str, workdir: &str, workspace_files: &[String]) -> String {
    let mut blocks: Vec<String> = Vec::new();
    let max_chars = 14_000usize;

    if prompt.contains("@git:diff") {
        let raw = run_git_capture(workdir, &["diff", "HEAD"])
            .filter(|s| !s.trim().is_empty())
            .or_else(|| run_git_capture(workdir, &["diff"]))
            .unwrap_or_else(|| "(working tree clean)".into());
        blocks.push(format!(
            "<context source=\"@git:diff\">\n{}\n</context>",
            truncate_chars(&raw, max_chars)
        ));
    }
    if prompt.contains("@git:status") {
        let raw = run_git_capture(workdir, &["status", "-sb"])
            .unwrap_or_else(|| "(not a git repository)".into());
        blocks.push(format!(
            "<context source=\"@git:status\">\n{}\n</context>",
            truncate_chars(&raw, 4_000)
        ));
    }
    if prompt.contains("@git:log") {
        let raw = run_git_capture(workdir, &["log", "--oneline", "-n", "15"])
            .unwrap_or_else(|| "(no git commits)".into());
        blocks.push(format!(
            "<context source=\"@git:log\">\n{}\n</context>",
            truncate_chars(&raw, 4_000)
        ));
    }
    if prompt.contains("@tree") {
        let sample: Vec<&str> = workspace_files
            .iter()
            .filter(|p| p.matches('/').count() <= 2)
            .take(120)
            .map(String::as_str)
            .collect();
        let body = if sample.is_empty() {
            "(empty workspace)".to_string()
        } else {
            sample.join("\n")
        };
        blocks.push(format!("<context source=\"@tree\">\n{body}\n</context>"));
    }

    if blocks.is_empty() {
        prompt.to_string()
    } else {
        format!("{prompt}\n\n{}", blocks.join("\n\n"))
    }
}

pub fn compute_git_diff_shortstat(workdir: &str) -> (usize, usize, usize) {
    let Some(raw) = run_git_capture(workdir, &["diff", "--numstat", "HEAD"])
        .or_else(|| run_git_capture(workdir, &["diff", "--numstat"]))
    else {
        return (0, 0, 0);
    };
    let mut files = 0usize;
    let mut add = 0usize;
    let mut del = 0usize;
    for line in raw.lines() {
        let mut parts = line.split_whitespace();
        let Some(a_str) = parts.next() else { continue };
        let Some(d_str) = parts.next() else { continue };
        files += 1;
        add += a_str.parse::<usize>().unwrap_or(0);
        del += d_str.parse::<usize>().unwrap_or(0);
    }
    (files, add, del)
}

fn run_git_capture(workdir: &str, args: &[&str]) -> Option<String> {
    let out = Command::new("git")
        .args(args)
        .current_dir(workdir)
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .output()
        .ok()?;
    if !out.status.success() {
        return None;
    }
    Some(String::from_utf8_lossy(&out.stdout).trim_end().to_string())
}

fn truncate_chars(s: &str, max_chars: usize) -> String {
    if s.chars().count() <= max_chars {
        s.to_string()
    } else {
        let head: String = s.chars().take(max_chars).collect();
        format!("{head}\n... [truncated]")
    }
}

// ---------------------------------------------------------------------------
// 6. Project Memory (`AGENTS.md`) & `/doctor` Local Checks
// ---------------------------------------------------------------------------

pub fn resolve_project_memory_path(workdir: &str) -> PathBuf {
    let wd = Path::new(workdir);
    for candidate in ["AGENTS.md", "CLAUDE.md"] {
        let p = wd.join(candidate);
        if p.exists() {
            return p;
        }
    }
    wd.join("AGENTS.md")
}

pub fn append_project_memory_rule(workdir: &str, rule: &str) -> Result<PathBuf, String> {
    let clean = rule.trim();
    if clean.is_empty() {
        return Err("Memory rule cannot be empty".into());
    }
    let path = resolve_project_memory_path(workdir);
    let mut existing = std::fs::read_to_string(&path).unwrap_or_default();
    if existing.trim().is_empty() {
        existing = "# Project Memory & Instructions\n\n".to_string();
    } else if !existing.ends_with('\n') {
        existing.push('\n');
    }
    existing.push_str(&format!("- {clean}\n"));
    std::fs::write(&path, existing)
        .map_err(|e| format!("Failed writing {}: {e}", path.display()))?;
    Ok(path)
}

pub fn read_project_memory_rules(workdir: &str) -> (PathBuf, Vec<String>) {
    let path = resolve_project_memory_path(workdir);
    let Ok(raw) = std::fs::read_to_string(&path) else {
        return (path, Vec::new());
    };
    let lines = raw
        .lines()
        .map(str::trim)
        .filter(|l| !l.is_empty() && !l.starts_with('#'))
        .take(25)
        .map(|l| {
            l.trim_start_matches("- ")
                .trim_start_matches("* ")
                .to_string()
        })
        .collect();
    (path, lines)
}

#[derive(Debug, Clone)]
pub struct DoctorCheckRow {
    pub ok: bool,
    pub warn: bool,
    pub label: String,
    pub detail: String,
}

pub fn collect_local_toolchain_checks(
    workdir: &str,
    gh_login: Option<&str>,
) -> Vec<DoctorCheckRow> {
    let mut out = Vec::new();

    let git_ok = command_exists("git");
    let (f_cnt, add, del) = if git_ok {
        compute_git_diff_shortstat(workdir)
    } else {
        (0, 0, 0)
    };
    out.push(DoctorCheckRow {
        ok: git_ok,
        warn: false,
        label: "Git & Workspace".into(),
        detail: if git_ok {
            format!("git installed · {f_cnt} modified file(s) (+{add} -{del})")
        } else {
            "git not found in PATH".into()
        },
    });

    let rg_ok = command_exists("rg");
    out.push(DoctorCheckRow {
        ok: rg_ok,
        warn: !rg_ok,
        label: "Fast Search (ripgrep)".into(),
        detail: if rg_ok {
            "rg detected".into()
        } else {
            "rg not found (falling back to standard search)".into()
        },
    });

    let gh_detail = match gh_login {
        Some(u) => format!("authenticated as @{u} (1-click GitHub MCP ready)"),
        None if command_exists("gh") => "gh installed (not logged in)".into(),
        None => "gh CLI not installed (optional)".into(),
    };
    out.push(DoctorCheckRow {
        ok: gh_login.is_some(),
        warn: gh_login.is_none(),
        label: "GitHub CLI (gh)".into(),
        detail: gh_detail,
    });

    let editor_val = std::env::var("VISUAL")
        .or_else(|_| std::env::var("EDITOR"))
        .unwrap_or_else(|_| "nano / vi (default)".into());
    out.push(DoctorCheckRow {
        ok: true,
        warn: false,
        label: "External $EDITOR".into(),
        detail: format!("{editor_val} (Alt+E prompt edit · Ctrl+E studio edit)"),
    });

    out.push(DoctorCheckRow {
        ok: true,
        warn: false,
        label: "Clipboard & Image Paste".into(),
        detail: format!(
            "{} (Alt+C /copy · Alt+V paste PNG)",
            detect_clipboard_backend()
        ),
    });

    let mic = detect_audio_recorder_name();
    out.push(DoctorCheckRow {
        ok: mic.is_some(),
        warn: mic.is_none(),
        label: "Live Voice Dictation".into(),
        detail: match mic {
            Some(b) => format!("{b} ready (/voice or Alt+D)"),
            None => "no recorder binary (install pipewire or alsa-utils)".into(),
        },
    });

    let (mem_path, mem_rules) = read_project_memory_rules(workdir);
    let mem_exists = mem_path.exists();
    out.push(DoctorCheckRow {
        ok: mem_exists,
        warn: !mem_exists,
        label: "Project Memory".into(),
        detail: if mem_exists {
            format!(
                "{} ({} rules · `# <rule>` to append)",
                mem_path
                    .file_name()
                    .and_then(|s| s.to_str())
                    .unwrap_or("AGENTS.md"),
                mem_rules.len()
            )
        } else {
            "not initialized yet (run `/init` or type `# <rule>`)".into()
        },
    });

    out
}

pub fn command_exists(bin: &str) -> bool {
    let Some(path_var) = std::env::var_os("PATH") else {
        return false;
    };
    for dir in std::env::split_paths(&path_var) {
        let candidate = dir.join(bin);
        if candidate.is_file() {
            return true;
        }
    }
    false
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn derives_and_matches_granular_permission_rules() {
        let r =
            derive_smart_permission_rule("shell.bash", Some("cargo test --lib && echo ok"), None);
        assert_eq!(r, "bash(cargo test*)");
        assert!(matches_permission_rule(
            &r,
            "shell.bash",
            Some("cargo test --release"),
            None
        ));
        assert!(!matches_permission_rule(
            &r,
            "shell.bash",
            Some("rm -rf target"),
            None
        ));
        // Guarded risky tool call must NEVER auto-approve via wildcard rules
        let rules = vec![PermissionRule {
            pattern: "bash(cargo test*)".into(),
            scope: "project".into(),
        }];
        assert!(
            matches_any_permission_rule(&rules, "shell.bash", Some("cargo test"), None, true)
                .is_none()
        );
    }

    #[test]
    fn synthesizes_colored_unified_diff_from_edit_params() {
        let payload = json!({
            "tool": "fs.edit",
            "params": {
                "path": "src/lib.rs",
                "old_string": "let x = 1;",
                "new_string": "let x = 42;\nprintln!(\"{x}\");"
            }
        });
        let (diff, cmd, path) = extract_rich_approval_details("fs.edit", &payload);
        assert_eq!(path.as_deref(), Some("src/lib.rs"));
        assert!(cmd.is_none());
        let d = diff.expect("synthesized diff");
        assert!(d.contains("--- a/src/lib.rs"));
        assert!(d.contains("-let x = 1;"));
        assert!(d.contains("+let x = 42;"));
    }

    #[test]
    fn extracts_code_blocks_latest_first_without_borders() {
        let md = "Intro\n```rust\nfn a() {}\n```\nMiddle\n```bash\ncargo test\n```";
        let cands = extract_copy_candidates(md);
        assert_eq!(cands.len(), 3);
        assert!(cands[0].label.contains("[bash]"));
        assert_eq!(cands[0].content, "cargo test");
        assert!(cands[1].label.contains("[rust]"));
        assert_eq!(cands[1].content, "fn a() {}");
    }
}
