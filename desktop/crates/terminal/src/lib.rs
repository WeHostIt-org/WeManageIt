//! Terminal emulation for host shells and container consoles.
//!
//! alacritty_terminal parses the byte stream into a grid; [`Terminal`]
//! turns the visible screen into rows of styled runs for the UI and reports
//! only the rows that changed, so the view keeps the laid-out text of the
//! rest. The bytes come from Core over the `wmi.terminal.v1` WebSocket
//! ([`transport`]).
//!
//! The terminal answers the program's queries (cursor position, device
//! attributes): [`Terminal::take_replies`] returns them and the caller must
//! send them back, or shells such as PowerShell never start.

pub mod transport;

use std::sync::{Arc, Mutex};

use alacritty_terminal::event::{Event, EventListener};
use alacritty_terminal::grid::Dimensions;
use alacritty_terminal::index::{Column, Line};
use alacritty_terminal::term::cell::Flags;
use alacritty_terminal::term::{Config, Term};
use alacritty_terminal::vte::ansi::{Color, Processor, Rgb};

/// An sRGB color.
pub type Rgb8 = (u8, u8, u8);

/// A stretch of a row with one style.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Run {
    pub text: String,
    pub fg: Rgb8,
    pub bg: Rgb8,
    pub bold: bool,
}

/// One screen row.
#[derive(Debug, Clone, PartialEq, Eq, Default)]
pub struct Row {
    pub runs: Vec<Run>,
}

/// The colors a terminal draws with.
#[derive(Debug, Clone)]
pub struct Palette {
    pub fg: Rgb8,
    pub bg: Rgb8,
    pub ansi: [Rgb8; 16],
}

impl Default for Palette {
    /// Graphite's dark terminal palette.
    fn default() -> Self {
        Palette {
            fg: (0xd7, 0xde, 0xe5),
            bg: (0x0b, 0x0e, 0x11),
            ansi: [
                (0x15, 0x19, 0x1d),
                (0xff, 0x9b, 0x98),
                (0x79, 0xdf, 0xa0),
                (0xff, 0xd1, 0x7d),
                (0x52, 0x9c, 0xff),
                (0xf3, 0x31, 0xc5),
                (0x00, 0xcb, 0xea),
                (0xc3, 0xcc, 0xd5),
                (0x53, 0x60, 0x6c),
                (0xff, 0xb4, 0xb2),
                (0x9b, 0xeb, 0xb8),
                (0xff, 0xe0, 0xa6),
                (0x8c, 0xbd, 0xff),
                (0xff, 0x7b, 0xdb),
                (0x56, 0xe5, 0xfa),
                (0xf3, 0xf5, 0xf7),
            ],
        }
    }
}

impl Palette {
    fn indexed(&self, i: u8) -> Rgb8 {
        match i {
            0..=15 => self.ansi[i as usize],
            16..=231 => {
                let i = i - 16;
                let v = |x: u8| if x == 0 { 0 } else { 55 + x * 40 };
                (v(i / 36), v(i / 6 % 6), v(i % 6))
            }
            _ => {
                let g = 8 + (i - 232) * 10;
                (g, g, g)
            }
        }
    }

    fn color(&self, c: Color, fg: bool) -> Rgb8 {
        match c {
            Color::Spec(Rgb { r, g, b }) => (r, g, b),
            Color::Indexed(i) => self.indexed(i),
            Color::Named(n) => {
                let i = n as usize;
                if i < 16 {
                    self.ansi[i]
                } else if fg {
                    self.fg
                } else {
                    self.bg
                }
            }
        }
    }
}

/// Collects the replies the terminal owes the program.
#[derive(Clone, Default)]
struct Listener(Arc<Mutex<Vec<String>>>);

impl EventListener for Listener {
    fn send_event(&self, event: Event) {
        if let Event::PtyWrite(text) = event {
            if let Ok(mut q) = self.0.lock() {
                q.push(text);
            }
        }
    }
}

struct Size {
    cols: usize,
    lines: usize,
}

impl Dimensions for Size {
    fn total_lines(&self) -> usize {
        self.lines
    }
    fn screen_lines(&self) -> usize {
        self.lines
    }
    fn columns(&self) -> usize {
        self.cols
    }
}

pub struct Terminal {
    term: Term<Listener>,
    replies: Listener,
    parser: Processor,
    palette: Palette,
    cols: usize,
    lines: usize,
    /// What each row showed last time, to report only changed rows.
    last: Vec<String>,
}

impl Terminal {
    pub fn new(cols: usize, lines: usize) -> Self {
        let replies = Listener::default();
        let term = Term::new(Config::default(), &Size { cols, lines }, replies.clone());
        Terminal { term, replies, parser: Processor::new(), palette: Palette::default(), cols, lines, last: Vec::new() }
    }

    pub fn size(&self) -> (usize, usize) {
        (self.cols, self.lines)
    }

    /// Changes the size; send the same size to Core with
    /// [`transport::resize_message`].
    pub fn resize(&mut self, cols: usize, lines: usize) {
        let (cols, lines) = (cols.max(2), lines.max(1));
        self.term.resize(Size { cols, lines });
        self.cols = cols;
        self.lines = lines;
        self.last.clear();
    }

    /// Feeds bytes from the program.
    pub fn feed(&mut self, bytes: &[u8]) {
        self.parser.advance(&mut self.term, bytes);
    }

    /// Replies to send back to the program, in order.
    pub fn take_replies(&self) -> Vec<String> {
        self.replies.0.lock().map(|mut q| std::mem::take(&mut *q)).unwrap_or_default()
    }

    /// The whole visible screen.
    pub fn screen(&self) -> Vec<Row> {
        self.rows().into_iter().map(|(r, _)| r).collect()
    }

    /// The rows that changed since the last call, with their index. After a
    /// resize (or on the first call) every row is reported.
    pub fn changes(&mut self) -> Vec<(usize, Row)> {
        let rows = self.rows();
        let all = self.last.len() != rows.len();
        if all {
            self.last = vec![String::new(); rows.len()];
        }
        let mut out = Vec::new();
        for (i, (row, key)) in rows.into_iter().enumerate() {
            if all || self.last[i] != key {
                self.last[i] = key;
                out.push((i, row));
            }
        }
        out
    }

    /// The plain text of the screen, for copying.
    pub fn text(&self) -> String {
        self.screen().iter().map(|r| r.runs.iter().map(|x| x.text.as_str()).collect::<String>().trim_end().to_string()).collect::<Vec<_>>().join("\n")
    }

    /// Rows of runs with the same colors and weight, each with a key
    /// describing its content.
    fn rows(&self) -> Vec<(Row, String)> {
        let grid = self.term.grid();
        let mut out = Vec::with_capacity(self.lines);
        for l in 0..self.lines {
            let row = &grid[Line(l as i32)];
            let mut runs: Vec<Run> = Vec::new();
            let mut text = String::new();
            let mut cur: Option<(Rgb8, Rgb8, bool)> = None;
            let mut key = String::with_capacity(self.cols * 2);
            for c in 0..self.cols {
                let cell = &row[Column(c)];
                if cell.flags.contains(Flags::WIDE_CHAR_SPACER) {
                    continue;
                }
                let (mut fg, mut bg) = (self.palette.color(cell.fg, true), self.palette.color(cell.bg, false));
                if cell.flags.contains(Flags::INVERSE) {
                    std::mem::swap(&mut fg, &mut bg);
                }
                let style = (fg, bg, cell.flags.contains(Flags::BOLD));
                if cur != Some(style) {
                    if let Some((fg, bg, bold)) = cur {
                        runs.push(Run { text: std::mem::take(&mut text), fg, bg, bold });
                    }
                    cur = Some(style);
                    key.push_str(&format!("\u{1}{style:?}"));
                }
                let ch = if cell.c == '\0' { ' ' } else { cell.c };
                text.push(ch);
                key.push(ch);
            }
            if let Some((fg, bg, bold)) = cur {
                runs.push(Run { text, fg, bg, bold });
            }
            out.push((Row { runs }, key));
        }
        out
    }
}

/// The bytes a key press sends to the shell. `text` is what the UI reports
/// for the key (Slint's `KeyEvent.text`: printable text, or one of its key
/// codes for arrows, Home, Delete and the like) and `ctrl` whether Control
/// was held. Modifier and function keys on their own send nothing.
pub fn key_bytes(text: &str, ctrl: bool) -> Vec<u8> {
    let seq: &[u8] = match text {
        "\u{F700}" => b"\x1b[A",
        "\u{F701}" => b"\x1b[B",
        "\u{F703}" => b"\x1b[C",
        "\u{F702}" => b"\x1b[D",
        "\u{F729}" => b"\x1b[H",
        "\u{F72B}" => b"\x1b[F",
        "\u{F72C}" => b"\x1b[5~",
        "\u{F72D}" => b"\x1b[6~",
        "\u{7f}" => b"\x1b[3~",
        "\u{8}" => b"\x7f",
        "\n" | "\r" => b"\r",
        _ => b"",
    };
    if !seq.is_empty() {
        return seq.to_vec();
    }
    if text.chars().any(|c| ('\u{10}'..='\u{18}').contains(&c) || ('\u{F700}'..='\u{F8FF}').contains(&c)) {
        return Vec::new();
    }
    if ctrl {
        if let [c] = text.as_bytes() {
            let c = c.to_ascii_lowercase();
            match c {
                b'a'..=b'z' => return vec![c - b'a' + 1],
                b'[' => return vec![0x1b],
                b'\\' => return vec![0x1c],
                b']' => return vec![0x1d],
                b' ' | b'@' => return vec![0],
                _ => {}
            }
        }
    }
    text.as_bytes().to_vec()
}

#[cfg(test)]
mod tests {
    #[test]
    fn maps_keys_to_shell_bytes() {
        use super::key_bytes;
        assert_eq!(key_bytes("a", false), b"a");
        assert_eq!(key_bytes("c", true), [3]);
        assert_eq!(key_bytes("\n", false), b"\r");
        assert_eq!(key_bytes("\u{F700}", false), b"\x1b[A");
        assert_eq!(key_bytes("\u{8}", false), [0x7f]);
        assert!(key_bytes("\u{10}", false).is_empty());
        assert!(key_bytes("\u{F704}", false).is_empty());
        assert_eq!(key_bytes("é", false), "é".as_bytes());
    }

    use super::*;

    #[test]
    fn renders_styled_text() {
        let mut t = Terminal::new(20, 3);
        t.feed(b"plain \x1b[1;31mred\x1b[0m\r\nnext");
        let screen = t.screen();
        assert_eq!(screen.len(), 3);
        assert_eq!(screen[0].runs[0].text, "plain ");
        assert_eq!(screen[0].runs[1].text, "red");
        assert!(screen[0].runs[1].bold);
        assert_eq!(screen[0].runs[1].fg, Palette::default().ansi[1]);
        assert_eq!(t.text(), "plain red\nnext\n");
    }

    #[test]
    fn reports_only_changed_rows() {
        let mut t = Terminal::new(10, 3);
        assert_eq!(t.changes().len(), 3);
        t.feed(b"\x1b[2;1Hx");
        let changed = t.changes();
        assert_eq!(changed.len(), 1);
        assert_eq!(changed[0].0, 1);
        assert!(t.changes().is_empty());
        t.resize(12, 4);
        assert_eq!(t.changes().len(), 4);
    }

    #[test]
    fn answers_cursor_position_queries() {
        // ConPTY asks for the cursor position before a shell starts.
        let mut t = Terminal::new(10, 3);
        t.feed(b"ab\x1b[6n");
        assert_eq!(t.take_replies(), vec!["\x1b[1;3R".to_string()]);
        assert!(t.take_replies().is_empty());
    }
}
