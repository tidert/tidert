use std::io::{self, Write};
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

use crossterm::event::{
    self, DisableBracketedPaste, DisableMouseCapture, EnableBracketedPaste, EnableMouseCapture,
};
use crossterm::execute;
use crossterm::terminal::{
    disable_raw_mode, enable_raw_mode, EnterAlternateScreen, LeaveAlternateScreen,
};

static TERMINAL_ACTIVE: AtomicBool = AtomicBool::new(false);

/// ANSI sequence that unconditionally disables:
/// - Bracketed paste (`?2004l`)
/// - Kitty CSI-u keyboard protocol stack (`<u`)
/// - X10 / VT200 / Button-event / Any-event / SGR mouse tracking (`?1000l`, `?1002l`, `?1003l`, `?1006l`)
/// - Focus reporting (`?1004l`)
/// - Alternate screen buffer (`?1049l`)
/// And ensures the cursor remains visible (`?25h`).
pub const SAFE_TTY_RESET_ANSI: &[u8] =
    b"\x1b[?2004l\x1b[<u\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l\x1b[?1004l\x1b[?25h\x1b[?1049l";

/// Synchronously restores the TTY state. Safe to invoke from `Drop`, panic hooks, and signal handlers.
pub fn restore_tty_sync() {
    if !TERMINAL_ACTIVE.swap(false, Ordering::SeqCst) {
        return;
    }
    let mut out = io::stdout();
    let _ = execute!(
        out,
        DisableMouseCapture,
        DisableBracketedPaste,
        LeaveAlternateScreen
    );
    let _ = out.write_all(SAFE_TTY_RESET_ANSI);
    let _ = out.flush();
    let _ = disable_raw_mode();
}

/// Installs a global panic hook that restores raw mode and terminal protocols before printing panic info.
pub fn install_panic_hook() {
    let default_hook = std::panic::take_hook();
    std::panic::set_hook(Box::new(move |info| {
        restore_tty_sync();
        let mut err = io::stderr();
        let _ = err.write_all(b"\r\n");
        let _ = err.flush();
        default_hook(info);
    }));
}

/// Drains any pending terminal query responses (e.g. CPR `\x1b[6n`, stray key releases, or leftover OSC replies)
/// sitting in `stdin` right after entering raw mode so they never leak into the prompt editor.
pub fn drain_pending_stdin(max_wait: Duration) {
    let mut remaining = max_wait;
    let step = Duration::from_millis(4);
    while let Ok(true) = event::poll(remaining.min(step)) {
        let _ = event::read();
        if remaining <= step {
            break;
        }
        remaining -= step;
    }
}

/// RAII guard for raw terminal mode + alternate screen + wheel mouse scrolling + bracketed paste.
pub struct TerminalGuard {
    _private: (),
}

impl TerminalGuard {
    pub fn enter() -> io::Result<Self> {
        enable_raw_mode()?;
        TERMINAL_ACTIVE.store(true, Ordering::SeqCst);

        let mut out = io::stdout();
        // Clear any leaked motion/Kitty modes, enter full-height Alternate Screen, and enable
        // Bracketed Paste + Mouse Wheel capture (Shift+drag still performs native terminal text selection).
        out.write_all(b"\x1b[?1002l\x1b[?1003l\x1b[<u")?;
        execute!(
            out,
            EnterAlternateScreen,
            EnableBracketedPaste,
            EnableMouseCapture
        )?;
        // Explicitly disable ?1002h/?1003h motion tracking so only wheel & clicks are emitted, never hover floods.
        out.write_all(b"\x1b[?1002l\x1b[?1003l")?;
        out.flush()?;

        Ok(Self { _private: () })
    }
}

impl Drop for TerminalGuard {
    fn drop(&mut self) {
        restore_tty_sync();
    }
}
