//! The Operations pages (mockups 17–23): Backups, Status, Incidents,
//! On-Call, the Change Calendar and Approvals. Each area lives in its own
//! file; this one routes the list page's events to them and holds what they
//! share: the side form, times and the page state.

mod backups;
pub mod demo;
mod restore;

use std::rc::Rc;

use serde::de::DeserializeOwned;
use serde_json::Value;
use slint::{ComponentHandle, ModelRc, SharedString, VecModel};
use wemanageit::Client;

use crate::pages::{action, clear_side, Data};
use crate::{ActionItem, App, AppState, Section, TableColumn, TableRow};

pub use restore::RestoreForm;

/// What an Operations page loaded.
pub enum Ops {
    Backups(backups::Page),
}

impl Ops {
    pub fn len(&self) -> usize {
        match self {
            Ops::Backups(p) => p.len(),
        }
    }
}

/// What the Operations pages remember between loads.
#[derive(Default)]
pub struct OpsState {
    /// The side form's fields and what was typed or chosen.
    pub form: Vec<Field>,
    /// The open Restore dialog (mockup 18).
    pub restore: Option<RestoreForm>,
    /// What each side-table row opens: an id and a label.
    pub side: Vec<(String, String)>,
}

/// A field in the side form: its key, label, choices and value.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Field {
    pub key: String,
    pub label: String,
    pub hint: String,
    /// The values behind a choice's labels; empty for typed text.
    pub values: Vec<String>,
    pub labels: Vec<String>,
    pub value: String,
}

/// Connects the Operations callbacks.
pub fn wire(app: &Rc<App>, s: &AppState) {
    let a = app.clone();
    s.on_side_form_edited(move |i, text| a.side_form_edited(i, &text));
    let a = app.clone();
    s.on_side_form_chosen(move |i, c| a.side_form_chosen(i, c));
    let a = app.clone();
    s.on_restore_review(move || a.restore_review());
    let a = app.clone();
    s.on_restore_back(move || a.restore_back());
    let a = app.clone();
    s.on_restore_run(move || a.restore_run());
    let a = app.clone();
    s.on_restore_cancel(move || a.close_restore());
}

pub fn is_ops(section: Section) -> bool {
    matches!(section, Section::Backups)
}

/// The live-update key whose changes refresh a section.
pub fn live_key(section: Section) -> &'static str {
    match section {
        Section::Backups => "",
        _ => "",
    }
}

pub type Heading = (&'static str, &'static str, &'static str, &'static [&'static str], Vec<ActionItem>, &'static str);

/// A section's breadcrumb, title, description, tabs, toolbar and hint.
pub fn heading(section: Section) -> Heading {
    match section {
        Section::Backups => {
            ("Operations › Backup & Recovery", "Backups", "Backup policies, their runs and the snapshots they keep.", &backups::TABS, vec![], backups::hint(0))
        }
        _ => ("", "", "", &[], vec![], ""),
    }
}

pub fn columns(section: Section, tab: i32) -> ModelRc<TableColumn> {
    match section {
        Section::Backups => backups::table(tab),
        _ => ModelRc::default(),
    }
}

/// What an empty list says.
pub fn empty(section: Section, tab: i32) -> &'static str {
    match section {
        Section::Backups => backups::empty(tab),
        _ => "Nothing to show.",
    }
}

/// The web app's page for a section.
pub fn web(section: Section) -> String {
    match section {
        Section::Backups => "/#Backups".into(),
        _ => String::new(),
    }
}

/// Fetches a section's tab.
pub async fn fetch(client: &Client, section: Section, tab: i32) -> wemanageit::Result<(Data, Option<String>)> {
    let ops = match section {
        Section::Backups => Ops::Backups(backups::fetch(client, tab).await?),
        _ => return Ok((Data::None, None)),
    };
    Ok((Data::Ops(Box::new(ops)), None))
}

/// Reads a list the server sends bare or as `{items: […]}`.
pub(crate) async fn list<T: DeserializeOwned>(client: &Client, p: &str, query: &[(&str, &str)]) -> wemanageit::Result<Vec<T>> {
    let v = client.call("GET", p, query, None).await?;
    let items = match v {
        Value::Array(_) => v,
        Value::Object(mut o) => o.remove("items").unwrap_or(Value::Array(vec![])),
        _ => Value::Array(vec![]),
    };
    Ok(serde_json::from_value::<Option<Vec<T>>>(items)?.unwrap_or_default())
}

/// Clears what only Operations pages show, when any page opens.
pub fn clear(s: &AppState) {
    s.set_banner_title(SharedString::new());
    s.set_banner_actions(ModelRc::default());
    s.set_list_side_text(SharedString::new());
    s.set_list_side_form(ModelRc::default());
    s.set_list_side_buttons(ModelRc::default());
    s.set_compose_placeholder(SharedString::new());
    s.set_compose_text(SharedString::new());
    s.set_lanes(ModelRc::default());
    s.set_lane_days(ModelRc::default());
    s.set_cal_days(ModelRc::default());
}

// ---- Times -----------------------------------------------------------------

/// Seconds since 1970 of an RFC 3339 time.
pub fn secs(t: &str) -> Option<i64> {
    let days = crate::rows::days_from(t)?;
    let clock = t.get(11..19)?;
    let mut p = clock.split(':').map(|x| x.parse::<i64>().ok());
    let (h, m, sec) = (p.next()??, p.next()??, p.next()??);
    let rest = &t[19..];
    let rest = rest.trim_start_matches(|c: char| c == '.' || c.is_ascii_digit());
    let offset = match rest.as_bytes().first() {
        Some(b'+') | Some(b'-') if rest.len() >= 6 => {
            let sign = if rest.starts_with('-') { -1 } else { 1 };
            let oh: i64 = rest.get(1..3)?.parse().ok()?;
            let om: i64 = rest.get(4..6)?.parse().ok()?;
            sign * (oh * 3600 + om * 60)
        }
        _ => 0,
    };
    Some(days * 86_400 + h * 3600 + m * 60 + sec - offset)
}

pub fn now() -> i64 {
    std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map(|d| d.as_secs() as i64).unwrap_or(0)
}

/// A span of seconds as `6 min`, `4 h` or `3 d`.
pub fn span(seconds: i64) -> String {
    let s = seconds.max(0);
    if s < 60 {
        "just now".into()
    } else if s < 3600 {
        format!("{} min", s / 60)
    } else if s < 86_400 * 2 {
        format!("{} h", s / 3600)
    } else {
        format!("{} d", s / 86_400)
    }
}

/// How long ago a time was.
pub fn ago(t: &str, now: i64) -> String {
    secs(t).map(|x| span(now - x)).unwrap_or_else(|| "—".into())
}

/// A time as `Today 03:00`, `Yesterday 23:00` or `2026-11-12 08:30` (UTC,
/// as the rest of the app shows times).
pub fn when(t: &str, now: i64) -> String {
    let Some(x) = secs(t) else { return "—".into() };
    let clock = t.get(11..16).unwrap_or("");
    match now.div_euclid(86_400) - x.div_euclid(86_400) {
        0 => format!("Today {clock}"),
        1 => format!("Yesterday {clock}"),
        -1 => format!("Tomorrow {clock}"),
        _ => crate::rows::short_time(t),
    }
}

/// How long something took, as `6:12` or `1:02:09`.
pub fn took(from: &str, to: Option<&str>) -> String {
    let (Some(a), Some(b)) = (secs(from), to.and_then(secs)) else { return "—".into() };
    let d = (b - a).max(0);
    if d >= 3600 {
        format!("{}:{:02}:{:02}", d / 3600, d / 60 % 60, d % 60)
    } else {
        format!("{}:{:02}", d / 60, d % 60)
    }
}

pub(crate) fn model<T: Clone + 'static>(items: Vec<T>) -> ModelRc<T> {
    ModelRc::new(VecModel::from(items))
}

fn is_admin(s: &AppState) -> bool {
    s.get_role_label() == "Administrator"
}

/// A tab's toolbar, side pane, hint and anything that is not a table.
pub fn setup(s: &AppState, section: Section, tab: i32) {
    clear(s);
    if section == Section::Backups {
        backups::setup(s, tab);
        s.set_list_hint(if is_admin(s) { backups::hint(tab) } else { "Backups are for administrators." }.into());
    }
}

impl App {
    /// Sets up an Operations page after the shared heading: its side pane
    /// and anything that is not a table.
    pub fn ops_setup(&self, section: Section, s: &AppState) {
        setup(s, section, 0);
    }

    /// A tab on an Operations page: new columns and side pane, then load.
    pub fn ops_tab(&self, tab: i32) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let section = s.get_section();
        clear_side(&s);
        clear(&s);
        self.close_pane();
        s.set_list_columns(columns(section, tab));
        s.set_list_rows(ModelRc::default());
        s.set_list_selected(-1);
        s.set_stats(ModelRc::default());
        s.set_list_actions(ModelRc::default());
        s.set_list_header_actions(ModelRc::default());
        setup(&s, section, tab);
        *self.data.borrow_mut() = Data::None;
        s.set_list_summary("Loading…".into());
        s.set_list_empty("Loading…".into());
        self.load();
    }

    /// The table's rows for the loaded page, the tab and the filter.
    pub fn ops_rows(&self, s: &AppState, ops: &Ops, keep: &dyn Fn(String) -> bool, visible: &mut Vec<usize>, table: &mut Vec<TableRow>) {
        match ops {
            Ops::Backups(p) => backups::rows(s, p, keep, visible, table),
        }
    }

    /// Runs `f` with the loaded Operations data, if any.
    fn with_ops<R>(&self, f: impl FnOnce(&Ops) -> R) -> Option<R> {
        match &*self.data.borrow() {
            Data::Ops(o) => Some(f(o)),
            _ => None,
        }
    }

    pub fn ops_selected(&self, row: i32) {
        let Some(i) = usize::try_from(row).ok().and_then(|r| self.visible.borrow().get(r).copied()) else { return };
        let section = self.ui.upgrade().map(|ui| ui.global::<AppState>().get_section());
        if section == Some(Section::Backups) {
            self.backups_selected(i);
        }
    }

    pub fn ops_activated(&self, row: i32) {
        let Some(i) = usize::try_from(row).ok().and_then(|r| self.visible.borrow().get(r).copied()) else { return };
        let section = self.ui.upgrade().map(|ui| ui.global::<AppState>().get_section());
        if section == Some(Section::Backups) {
            self.backups_activated(i);
        }
    }

    /// A toolbar, header, side or banner button. True when it was ours.
    pub fn ops_action(&self, id: &str, row: i32) -> bool {
        let section = self.ui.upgrade().map(|ui| ui.global::<AppState>().get_section());
        let i = usize::try_from(row).ok().and_then(|r| self.visible.borrow().get(r).copied());
        match section {
            Some(Section::Backups) => self.backups_action(id, i),
            _ => false,
        }
    }

    pub fn ops_side_activated(&self, row: i32) -> bool {
        let section = self.ui.upgrade().map(|ui| ui.global::<AppState>().get_section());
        match section {
            Some(Section::Backups) => {
                self.backups_side(row);
                true
            }
            _ => false,
        }
    }

    // ---- The side form ------------------------------------------------------

    pub fn side_form_edited(&self, i: i32, text: &str) {
        if let Some(f) = self.ops.borrow_mut().form.get_mut(i as usize) {
            f.value = text.to_string();
        }
    }

    pub fn side_form_chosen(&self, i: i32, choice: i32) {
        if let Some(f) = self.ops.borrow_mut().form.get_mut(i as usize) {
            if let Some(v) = f.values.get(choice as usize) {
                f.value = v.clone();
            }
        }
    }
}

/// Toolbar buttons for a page.
pub(crate) fn toolbar(s: &AppState, items: Vec<ActionItem>) {
    s.set_list_actions(model(items));
}

pub(crate) fn row_button(id: &str, label: &str, primary: bool) -> ActionItem {
    action(id, label, primary, true)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_times() {
        assert_eq!(secs("1970-01-02T00:00:00Z"), Some(86_400));
        assert_eq!(secs("1970-01-01T01:00:00.123+01:00"), Some(0));
        assert_eq!(span(400), "6 min");
        assert_eq!(took("2026-01-01T02:30:00Z", Some("2026-01-01T02:36:12Z")), "6:12");
        let now = secs("2026-11-18T12:00:00Z").unwrap();
        assert_eq!(when("2026-11-18T03:00:00Z", now), "Today 03:00");
        assert_eq!(when("2026-11-17T23:00:00Z", now), "Yesterday 23:00");
    }
}
