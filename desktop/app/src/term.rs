//! Attached terminals (mockup 08), one per tab: each emulator and its
//! screen rows live on the UI thread; bytes come and go through the
//! `wmi.terminal.v1` transport on the Tokio runtime.

use std::rc::Rc;

use slint::{Model, ModelRc, VecModel};
use tokio::sync::mpsc::UnboundedSender;
use wmi_desktop_terminal::transport::Input;
use wmi_desktop_terminal::{key_bytes, Terminal};

use crate::{rows, TermRow};

/// The size the app opens terminals at.
pub const COLS: u16 = 120;
pub const ROWS: u16 = 32;

pub struct Session {
    pub id: String,
    /// The tab's label, such as "docker-01 · Host Shell".
    pub title: String,
    /// "Connecting…", "Connected" or why it ended.
    pub status: String,
    /// Other people attached when this app attached.
    pub viewers: i64,
    term: Terminal,
    model: Rc<VecModel<TermRow>>,
    input: Option<UnboundedSender<Input>>,
}

impl Session {
    pub fn new(id: &str, title: String, viewers: i64) -> Self {
        let term = Terminal::new(COLS as usize, ROWS as usize);
        let model = Rc::new(VecModel::from(term.screen().iter().map(rows::term_row).collect::<Vec<_>>()));
        Session { id: id.to_string(), title, status: "Connecting…".into(), viewers, term, model, input: None }
    }

    /// The screen, for the view's `rows`.
    pub fn rows(&self) -> ModelRc<TermRow> {
        ModelRc::from(self.model.clone())
    }

    /// The transport is connected: size the server's terminal to ours.
    pub fn connected(&mut self, input: UnboundedSender<Input>) {
        let _ = input.send(Input::Resize { cols: COLS, rows: ROWS });
        self.input = Some(input);
        self.status = "Connected".into();
    }

    /// Output from the shell: draws the rows that changed and answers the
    /// terminal's queries (cursor position and the like).
    pub fn feed(&mut self, bytes: &[u8]) {
        self.term.feed(bytes);
        for (i, row) in self.term.changes() {
            let row = rows::term_row(&row);
            if i < self.model.row_count() {
                self.model.set_row_data(i, row);
            } else {
                self.model.push(row);
            }
        }
        for reply in self.term.take_replies() {
            self.send(Input::Bytes(reply.into_bytes()));
        }
    }

    /// A key press in the view.
    pub fn key(&self, text: &str, ctrl: bool) {
        let bytes = key_bytes(text, ctrl);
        if !bytes.is_empty() {
            self.send(Input::Bytes(bytes));
        }
    }

    /// The screen as text, for Ctrl+Shift+C (the view has no mouse
    /// selection yet, so this copies the whole screen).
    pub fn text(&self) -> String {
        self.term.text()
    }

    /// Ctrl+Shift+V: the clipboard's text, typed into the shell.
    pub fn paste(&self, text: &str) {
        let text = text.replace("\r\n", "\r").replace('\n', "\r");
        if !text.is_empty() {
            self.send(Input::Bytes(text.into_bytes()));
        }
    }

    /// Leaves the session running on the server.
    pub fn detach(&self) {
        self.send(Input::Detach);
    }

    fn send(&self, input: Input) {
        if let Some(tx) = &self.input {
            let _ = tx.send(input);
        }
    }
}

/// A tab's label, as mockup 08 has them: "docker-01 · Host Shell" for a
/// server, "authentik-worker · sh" for a container.
pub fn tab_title(environment: &str, container: &str, name: &str, shell: &str) -> String {
    let shell = shell.rsplit('/').next().unwrap_or_default();
    let title = if !container.is_empty() {
        let container = container.trim_start_matches('/');
        if shell.is_empty() {
            container.to_string()
        } else {
            format!("{container} · {shell}")
        }
    } else if !environment.is_empty() {
        format!("{environment} · Host Shell")
    } else {
        name.to_string()
    };
    if title.is_empty() {
        "Terminal".into()
    } else {
        title
    }
}

/// The header's note on who else is watching.
pub fn viewers_text(n: i64) -> String {
    match n {
        1 => "1 other viewer".into(),
        n => format!("{} other viewers", n.max(0)),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn tab_titles() {
        assert_eq!(tab_title("docker-01", "", "", "/bin/bash"), "docker-01 · Host Shell");
        assert_eq!(tab_title("docker-01", "/authentik-worker", "", "/bin/sh"), "authentik-worker · sh");
        assert_eq!(tab_title("", "", "ops", ""), "ops");
        assert_eq!(tab_title("", "", "", ""), "Terminal");
        assert_eq!(viewers_text(0), "0 other viewers");
        assert_eq!(viewers_text(1), "1 other viewer");
    }
}
