//! The top bar's menus: the server switcher (mockup 03) and the
//! notifications popover (mockup 07).

use std::rc::Rc;

use slint::{ComponentHandle, ModelRc, VecModel};
use wemanageit::path;
use wmi_desktop_core::models::InboxItem;

use crate::{rows, App, AppState, AppWindow, InboxPreview, Page};

/// How many unread notifications the popover lists.
const PREVIEW: usize = 3;

pub fn wire(app: &Rc<App>, ui: &AppWindow) {
    let s = ui.global::<AppState>();
    let a = app.clone();
    s.on_switch_server(move |i| a.switch_server(i));
    let a = app.clone();
    s.on_inbox_item(move |i| a.inbox_item(i));
    let a = app.clone();
    s.on_inbox_read_all(move || a.post("/api/notifications/read".into(), None, "All marked read."));
}

/// A popover row: the title, and the level and time underneath.
pub fn preview(n: &InboxItem) -> InboxPreview {
    let resolved = n.event == "resolved";
    let tone = match n.level.as_str() {
        _ if resolved => 1,
        "critical" => 3,
        "warning" => 2,
        _ => 1,
    };
    let title = if resolved && !n.title.starts_with("Resolved") { format!("Resolved: {}", n.title) } else { n.title.clone() };
    let mut detail = rows::title_case(if n.level.is_empty() { "info" } else { &n.level });
    if !n.created_at.is_empty() {
        detail = format!("{detail} · {}", rows::short_time(&n.created_at));
    }
    InboxPreview { title: title.into(), detail: detail.into(), tone }
}

impl App {
    /// Fills the popover with the newest unread notifications.
    pub fn show_preview(&self, items: &[InboxItem]) {
        let shown: Vec<&InboxItem> = items.iter().filter(|n| n.read_at.is_none()).take(PREVIEW).collect();
        *self.preview_ids.borrow_mut() = shown.iter().map(|n| n.id).collect();
        if let Some(ui) = self.ui.upgrade() {
            let list: Vec<InboxPreview> = shown.into_iter().map(preview).collect();
            ui.global::<AppState>().set_inbox_preview(ModelRc::new(VecModel::from(list)));
        }
    }

    /// A popover row: mark it read and open WeManageIt in the browser, as
    /// the inbox page does.
    fn inbox_item(&self, row: i32) {
        let id = usize::try_from(row).ok().and_then(|r| self.preview_ids.borrow().get(r).copied());
        if let Some(id) = id {
            self.post(path("/api/notifications/{id}/read", &[("id", &id.to_string())]), None, "Marked read.");
            self.open_browser("");
        }
    }

    /// Switches to another saved server: what is open here closes, and the
    /// saved sign-in connects (or the connect page asks to sign in again).
    fn switch_server(&self, index: i32) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        if index == s.get_saved_current() && self.conn.borrow().is_some() {
            return;
        }
        let Ok(index) = usize::try_from(index) else { return };
        self.close_pane();
        self.poll.stop();
        self.drop_step_up();
        self.close_step_up();
        if let Some(t) = self.term.borrow_mut().take() {
            t.detach();
        }
        *self.server.borrow_mut() = None;
        s.set_term_open(false);
        s.set_error_text(Default::default());
        s.set_page(Page::Connect);
        self.open_saved(&ui, index);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn previews_level_and_resolution() {
        let n = InboxItem { title: "backup-01 is offline".into(), level: "critical".into(), ..Default::default() };
        let p = preview(&n);
        assert_eq!((p.title.as_str(), p.detail.as_str(), p.tone), ("backup-01 is offline", "Critical", 3));
        let r = InboxItem { title: "docker-02 disk space".into(), level: "info".into(), event: "resolved".into(), ..Default::default() };
        let p = preview(&r);
        assert_eq!((p.title.as_str(), p.tone), ("Resolved: docker-02 disk space", 1));
    }
}
