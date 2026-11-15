//! An attached terminal (mockup 08): the emulator and its screen rows live
//! on the UI thread; bytes come and go through the `wmi.terminal.v1`
//! transport on the Tokio runtime.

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
    pub title: String,
    term: Terminal,
    model: Rc<VecModel<TermRow>>,
    input: Option<UnboundedSender<Input>>,
}

impl Session {
    pub fn new(id: &str, title: &str) -> Self {
        let term = Terminal::new(COLS as usize, ROWS as usize);
        let model = Rc::new(VecModel::from(term.screen().iter().map(rows::term_row).collect::<Vec<_>>()));
        Session { id: id.to_string(), title: title.to_string(), term, model, input: None }
    }

    /// The screen, for the view's `rows`.
    pub fn rows(&self) -> ModelRc<TermRow> {
        ModelRc::from(self.model.clone())
    }

    /// The transport is connected: size the server's terminal to ours.
    pub fn connected(&mut self, input: UnboundedSender<Input>) {
        let _ = input.send(Input::Resize { cols: COLS, rows: ROWS });
        self.input = Some(input);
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
