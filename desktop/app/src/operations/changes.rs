//! The Change Calendar (mockup 22): a week of what changed and what is
//! planned, with freeze windows drawn behind it, and the freezes, change
//! requests and break-glass overrides as lists.

use serde_json::{json, Value};
use slint::{ComponentHandle, ModelRc, SharedString};
use wemanageit::{path, Client};
use wmi_desktop_core::ops::{ChangeCalendar, ChangeEvent, ChangeOverride, ChangeRequest, Freeze, PlannedChange};

use super::{button, now, row_button, secs, when, Field, Ops};
use crate::rows::{cell, columns, detail_row, or_dash, row, title_case};
use crate::{App, AppState, CalDay, CalEvent, TableColumn, TableRow};

pub const TABS: [&str; 4] = ["Calendar", "Freeze Windows", "Change Requests", "Overrides"];

const DAY: i64 = 86_400;
const WEEKDAYS: [&str; 7] = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const MONTHS: [&str; 12] = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];

pub struct Week {
    pub cal: ChangeCalendar,
    /// The first day of the week shown, at midnight in the shown zone (as
    /// UTC seconds).
    pub start: i64,
}

pub enum Page {
    Calendar(Box<Week>),
    Freezes(Vec<Freeze>),
    Requests(Vec<ChangeRequest>),
    Overrides(Vec<ChangeOverride>),
}

impl Page {
    pub fn len(&self) -> usize {
        match self {
            Page::Calendar(w) => w.cal.events.len() + w.cal.planned.len(),
            Page::Freezes(l) => l.len(),
            Page::Requests(l) => l.len(),
            Page::Overrides(l) => l.len(),
        }
    }
}

/// Something drawn on a day: a change that happened or one planned.
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Item {
    Done(usize),
    Planned(usize),
}

pub fn hint(tab: i32) -> &'static str {
    match tab {
        1 => {
            "Each freeze, its scope and mode (block, approval, warn) and whether it is on now · creating freezes is for administrators and stays in the browser"
        }
        2 => "Yours and pending requests · they are approved on the Approvals page · Cancel Request withdraws one of yours",
        3 => "Break-glass overrides and how many changes went through under each · creating overrides stays in the browser",
        _ => "Choose a change to see its details · a change inside a freeze that holds it for approval can be requested here",
    }
}

pub fn empty(tab: i32) -> &'static str {
    match tab {
        1 => "No freeze windows.",
        2 => "No change requests.",
        3 => "No overrides.",
        _ => "Nothing changed or planned this week.",
    }
}

pub fn web(tab: i32) -> &'static str {
    match tab {
        1 => "/#Change%20calendar/freezes",
        2 => "/#Change%20calendar/requests",
        3 => "/#Change%20calendar/overrides",
        _ => "/#Change%20calendar",
    }
}

pub fn table(tab: i32) -> ModelRc<TableColumn> {
    match tab {
        1 => columns(&[("Freeze", 260.0), ("Mode", 110.0), ("Scope", 260.0), ("Now", 100.0)]),
        2 => columns(&[("Request", 340.0), ("State", 120.0), ("Freezes", 200.0), ("Requested", 200.0)]),
        3 => columns(&[("Override", 320.0), ("By", 140.0), ("From", 150.0), ("To", 150.0), ("Changes", 90.0)]),
        _ => columns(&[("Change", 400.0), ("When", 160.0)]),
    }
}

pub fn setup(s: &AppState, tab: i32) {
    super::header(s, vec![button("chg-request", "Request Change…", false)]);
    match tab {
        0 => {
            s.set_list_side_title("Choose a change".into());
            s.set_list_side_columns(columns(&[("Detail", 110.0), ("Value", 230.0)]));
            s.set_list_side_width(340.0);
            s.set_list_side_empty("Choose a change on the calendar to see its details.".into());
        }
        2 => super::toolbar(s, vec![row_button("chg-cancel", "Cancel Request", false)]),
        _ => {}
    }
}

/// Midnight, in the shown zone, of the first day of the week `offset` weeks
/// from this one; weeks start on the person's First Day Of The Week
/// (crate::datetime).
pub fn week_of(now: i64, offset: i64) -> i64 {
    crate::datetime::week_start(now, offset, crate::datetime::first_day(), off())
}

/// The shown zone's offset from UTC, in seconds.
fn off() -> i64 {
    crate::datetime::offset_minutes() as i64 * 60
}

pub async fn fetch(client: &Client, tab: i32, offset: i64) -> wemanageit::Result<Page> {
    Ok(match tab {
        1 => Page::Freezes(super::list(client, "/api/changes/freezes", &[]).await?),
        2 => Page::Requests(super::list(client, "/api/changes/requests", &[]).await?),
        3 => Page::Overrides(super::list(client, "/api/changes/overrides", &[]).await?),
        _ => {
            let start = week_of(now(), offset);
            let (from, to) = (super::oncall::stamp(start), super::oncall::stamp(start + 7 * DAY));
            let cal = client.call_as("GET", "/api/changes/calendar", &[("from", from.as_str()), ("to", to.as_str())], None).await?;
            Page::Calendar(Box::new(Week { cal, start }))
        }
    })
}

/// `17 – 23 November` (or across months, `29 December – 4 January`).
pub fn range(start: i64) -> String {
    let date = |x: i64| crate::rows::date((x + off()).div_euclid(DAY));
    let (a, b) = (date(start), date(start + 6 * DAY));
    let month = |d: &str| d.get(5..7).and_then(|m| m.parse::<usize>().ok()).and_then(|m| MONTHS.get(m - 1)).copied().unwrap_or("");
    let day = |d: &str| d.get(8..10).unwrap_or("").trim_start_matches('0').to_string();
    if month(&a) == month(&b) {
        format!("{} – {} {}", day(&a), day(&b), month(&b))
    } else {
        format!("{} {} – {} {}", day(&a), month(&a), day(&b), month(&b))
    }
}

/// What each day shows, in time order.
pub fn days(w: &Week) -> Vec<Vec<Item>> {
    let mut out = vec![vec![]; 7];
    let mut put = |at: &str, item: Item| {
        if let Some(x) = secs(at) {
            let d = (x - w.start).div_euclid(DAY);
            if (0..7).contains(&d) {
                out[d as usize].push((x, item));
            }
        }
    };
    for (i, e) in w.cal.events.iter().enumerate() {
        put(&e.at, Item::Done(i));
    }
    for (i, p) in w.cal.planned.iter().enumerate() {
        put(&p.at, Item::Planned(i));
    }
    out.into_iter()
        .map(|mut d| {
            d.sort_by_key(|(x, _)| *x);
            d.into_iter().map(|(_, i)| i).collect()
        })
        .collect()
}

fn denied(e: &ChangeEvent) -> bool {
    matches!(e.decision.as_str(), "block" | "blocked" | "denied" | "deny")
}

/// An item's line on the calendar and its tone.
fn item_text(w: &Week, item: Item) -> (String, i32) {
    match item {
        Item::Done(i) => {
            let e = &w.cal.events[i];
            let at = secs(&e.at).map(crate::datetime::clock).unwrap_or_default();
            if denied(e) {
                (format!("{at} {} · denied by freeze", e.label), 3)
            } else {
                (format!("{at} {}", e.label), if e.state == "failed" { 3 } else { 1 })
            }
        }
        Item::Planned(i) => {
            let p = &w.cal.planned[i];
            let at = secs(&p.at).map(crate::datetime::clock).unwrap_or_default();
            match p.conflict.as_str() {
                "" => (format!("{at} {}", p.label), 4),
                "warn" => (format!("{at} {} · in a freeze", p.label), 4),
                _ => (format!("{at} {} conflicts with freeze", p.label), 4),
            }
        }
    }
}

/// The calendar's days with their items and the freeze drawn behind.
fn cal_days(w: &Week, items: &[Vec<Item>]) -> Vec<CalDay> {
    let today = (now() + off()).div_euclid(DAY);
    (0..7)
        .map(|d| {
            let from = w.start + d * DAY;
            let local = (from + off()).div_euclid(DAY);
            let date = crate::rows::date(local);
            let label = format!("{} {}", WEEKDAYS[(local + 4).rem_euclid(7) as usize], date.get(8..10).unwrap_or("").trim_start_matches('0'));
            let band = w.cal.freezes.iter().find(|f| secs(&f.from).is_some_and(|a| a < from + DAY) && secs(&f.to).is_some_and(|b| b > from));
            let (band, band_from) = match band {
                Some(f) => {
                    let a = secs(&f.from).unwrap_or(from);
                    if a > from {
                        (format!("{} · {} · from {}", f.title, f.mode, crate::datetime::clock(a)), (a - from) as f32 / DAY as f32)
                    } else {
                        (f.title.clone(), 0.0)
                    }
                }
                None => (String::new(), 0.0),
            };
            CalDay {
                label: label.into(),
                today: local == today,
                events: super::model(
                    items[d as usize]
                        .iter()
                        .map(|i| {
                            let (text, tone) = item_text(w, *i);
                            CalEvent { text: text.into(), tone }
                        })
                        .collect(),
                ),
                band: band.into(),
                band_from,
            }
        })
        .collect()
}

/// A JSON scope or schedule in a few words.
pub fn summary(v: &Value) -> String {
    let Some(o) = v.as_object() else { return String::new() };
    let mut out = vec![];
    for (k, x) in o {
        let text = match x {
            Value::Array(a) if !a.is_empty() => {
                a.iter().map(|y| y.as_str().map(str::to_string).unwrap_or_else(|| y.to_string())).collect::<Vec<_>>().join(", ")
            }
            Value::String(t) if !t.is_empty() => t.clone(),
            Value::Bool(true) => "yes".into(),
            _ => continue,
        };
        out.push(format!("{}: {text}", title_case(k)));
    }
    if out.is_empty() {
        "Everything".into()
    } else {
        out.join(" · ")
    }
}

pub fn rows(s: &AppState, p: &Page, keep: &dyn Fn(String) -> bool, visible: &mut Vec<usize>, table: &mut Vec<TableRow>) {
    let n = now();
    match p {
        Page::Calendar(w) => {
            let items = days(w);
            s.set_cal_range(range(w.start).into());
            s.set_cal_days(super::model(cal_days(w, &items)));
            for (i, item) in items.iter().flatten().enumerate() {
                let (text, tone) = item_text(w, *item);
                let at = match item {
                    Item::Done(k) => &w.cal.events[*k].at,
                    Item::Planned(k) => &w.cal.planned[*k].at,
                };
                if keep(text.clone()) {
                    visible.push(i);
                    table.push(row(&format!("{i}"), vec![cell(text, "", tone), cell(when(at, n), "", 0)]));
                }
            }
        }
        Page::Freezes(list) => {
            for (i, x) in list.iter().enumerate().filter(|(_, x)| x.archived_at.is_none()) {
                if keep(format!("{} {}", x.title, x.mode)) {
                    visible.push(i);
                    let tone = match x.mode.as_str() {
                        "block" => 3,
                        "approval" => 2,
                        _ => 0,
                    };
                    table.push(row(
                        &x.id,
                        vec![
                            cell(x.title.as_str(), if x.enabled { summary(&x.schedule) } else { "Turned off".into() }, 0),
                            cell(title_case(&x.mode), "", tone),
                            cell(summary(&x.scope), "", 0),
                            if x.on { cell("On now", "", 2) } else { cell("—", "", 0) },
                        ],
                    ));
                }
            }
        }
        Page::Requests(list) => {
            for (i, x) in list.iter().enumerate() {
                if keep(format!("{} {} {} {}", x.number, x.label, x.state, x.requested_by)) {
                    visible.push(i);
                    let tone = match x.state.as_str() {
                        "pending" => 2,
                        "approved" => 1,
                        "rejected" | "expired" => 3,
                        _ => 0,
                    };
                    table.push(row(
                        &x.id,
                        vec![
                            cell(format!("#{} {}", x.number, x.label), x.reason.as_str(), 0),
                            cell(title_case(&x.state), x.pass_until.as_deref().map(|t| format!("until {}", when(t, n))).unwrap_or_default(), tone),
                            cell(or_dash(&x.freezes.join(", ")), "", 0),
                            cell(or_dash(&x.requested_by), when(&x.created_at, n), 0),
                        ],
                    ));
                }
            }
        }
        Page::Overrides(list) => {
            for (i, x) in list.iter().enumerate() {
                if keep(format!("{} {} {}", x.number, x.reason, x.actor)) {
                    visible.push(i);
                    table.push(row(
                        &x.id,
                        vec![
                            cell(format!("#{} {}", x.number, x.reason), x.freezes.join(", "), 0),
                            cell(or_dash(&x.actor), "", 0),
                            cell(when(&x.starts_at, n), "", 0),
                            cell(
                                when(&x.ends_at, n),
                                if x.revoked_at.is_some() {
                                    "Revoked"
                                } else if x.active {
                                    "Active"
                                } else {
                                    ""
                                },
                                if x.active { 2 } else { 0 },
                            ),
                            cell(x.changes.to_string(), "", 0),
                        ],
                    ));
                }
            }
        }
    }
}

/// The details of a chosen change for the side pane.
fn details(w: &Week, item: Item) -> (String, Vec<TableRow>, String, bool, String) {
    let n = now();
    let list = |a: &[String]| a.join(", ");
    match item {
        Item::Done(i) => {
            let e = &w.cal.events[i];
            let rows = vec![
                detail_row("When", &when(&e.at, n), 0),
                detail_row("By", &e.actor, 0),
                detail_row("Class", &title_case(&e.class), 0),
                detail_row("Servers", &list(&e.servers), 0),
                detail_row("Stacks", &list(&e.stacks), 0),
                detail_row("Decision", &title_case(&e.decision), if denied(e) { 3 } else { 0 }),
                detail_row("State", &title_case(&e.state), 0),
            ];
            let text = if denied(e) { "A change inside a blocking freeze needs an approved change request or a break-glass override." } else { "" };
            (e.label.clone(), rows, text.into(), denied(e), String::new())
        }
        Item::Planned(i) => {
            let p = &w.cal.planned[i];
            let until = p.until.as_deref().and_then(|t| t.get(11..16)).map(|t| format!(" – {t}")).unwrap_or_default();
            let mut rows = vec![
                detail_row("When", &format!("{}{until}", when(&p.at, n)), 0),
                detail_row("Source", &format!("{}{}", title_case(&p.source), if p.automatic { " · automatic" } else { "" }), 0),
                detail_row("Class", &title_case(&p.class), 0),
                detail_row("Servers", &list(&p.servers), 0),
                detail_row("Stacks", &list(&p.stacks), 0),
            ];
            if !p.conflict.is_empty() {
                rows.push(detail_row("Conflict", &format!("{} in a freeze", title_case(&p.conflict)), 2));
            }
            let text = match p.conflict.as_str() {
                "" => "",
                "wait" | "skip" => "Automatic changes wait or are skipped while the freeze is on.",
                _ => "A change inside a blocking freeze needs an approved change request or a break-glass override.",
            };
            (p.label.clone(), rows, text.into(), !p.conflict.is_empty() && !p.automatic, p.link.clone())
        }
    }
}

/// The body that asks for a change to go ahead during a freeze.
pub fn request_body(w: &Week, item: Item, reason: &str) -> Value {
    let (kind, resource, label, class, servers, stacks) = match item {
        Item::Done(i) => {
            let e = &w.cal.events[i];
            (&e.kind, &e.id, &e.label, &e.class, &e.servers, &e.stacks)
        }
        Item::Planned(i) => {
            let p: &PlannedChange = &w.cal.planned[i];
            (&p.kind, &p.id, &p.label, &p.class, &p.servers, &p.stacks)
        }
    };
    json!({"kind": kind, "resource": resource, "label": label, "class": class, "servers": servers, "stacks": stacks, "reason": reason.trim()})
}

impl App {
    fn changes_page<R>(&self, f: impl FnOnce(&Page) -> R) -> Option<R> {
        self.with_ops(|o| match o {
            Ops::Changes(p) => Some(f(p)),
            _ => None,
        })
        .flatten()
    }

    /// The previous or next week, or this one (0).
    pub(super) fn cal_step(&self, dir: i32) {
        let offset = if dir == 0 { 0 } else { self.ops.borrow().focus.parse::<i64>().unwrap_or(0) + i64::from(dir) };
        {
            let mut ops = self.ops.borrow_mut();
            ops.focus = offset.to_string();
            ops.pick = None;
        }
        if let Some(ui) = self.ui.upgrade() {
            let s = ui.global::<AppState>();
            s.set_list_side_title("Choose a change".into());
            s.set_list_side_rows(ModelRc::default());
            s.set_list_side_text(SharedString::new());
            s.set_list_side_buttons(ModelRc::default());
            s.set_list_side_form(ModelRc::default());
        }
        self.load();
    }

    /// The item at a day and position on the calendar.
    fn picked(&self, day: i32, e: i32) -> Option<Item> {
        self.changes_page(|p| match p {
            Page::Calendar(w) => days(w).get(day as usize).and_then(|d| d.get(e as usize).copied()),
            _ => None,
        })
        .flatten()
    }

    /// A change on the calendar was chosen: its details beside it.
    pub(super) fn cal_chosen(&self, day: i32, e: i32) {
        let Some(item) = self.picked(day, e) else { return };
        self.ops.borrow_mut().pick = Some((day, e));
        let shown = self.changes_page(|p| if let Page::Calendar(w) = p { Some(details(w, item)) } else { None }).flatten();
        let (Some((title, rows, text, ask, link)), Some(ui)) = (shown, self.ui.upgrade()) else { return };
        let s = ui.global::<AppState>();
        s.set_list_side_title(title.into());
        s.set_list_side_rows(crate::rows::model(rows));
        s.set_list_side_text(text.into());
        s.set_list_side_form(ModelRc::default());
        let mut buttons = vec![];
        if ask {
            buttons.push(button("chg-request", "Request Change…", false));
        }
        if !link.is_empty() {
            buttons.push(button("chg-open", "Open Schedule", false));
        }
        s.set_list_side_buttons(super::model(buttons));
        self.ops.borrow_mut().side = vec![(link, String::new())];
    }

    pub(super) fn changes_action(&self, id: &str, i: Option<usize>) -> bool {
        match id {
            "chg-open" => {
                let link = self.ops.borrow().side.first().map(|l| l.0.clone()).unwrap_or_default();
                if !link.is_empty() {
                    self.open_browser(&format!("/{}", link.trim_start_matches('/')));
                }
            }
            "chg-request" => {
                let Some((d, e)) = self.ops.borrow().pick else {
                    self.summary("Choose a planned or refused change on the calendar first; other requests start in the browser.");
                    return true;
                };
                if self.picked(d, e).is_none() {
                    return true;
                }
                if let Some(ui) = self.ui.upgrade() {
                    let s = ui.global::<AppState>();
                    self.set_form(&s, vec![Field::text("reason", "Reason", "Why this cannot wait (10 to 2000 characters)", "")]);
                    s.set_list_side_buttons(super::model(vec![button("chg-send", "Send Request", true)]));
                }
            }
            "chg-send" => {
                let Some((d, e)) = self.ops.borrow().pick else { return true };
                let reason = self.form_value("reason");
                if reason.trim().chars().count() < 10 {
                    self.summary("Say why the change cannot wait, in at least 10 characters.");
                    return true;
                }
                let body =
                    self.changes_page(|p| if let Page::Calendar(w) = p { self.picked(d, e).map(|it| request_body(w, it, &reason)) } else { None }).flatten();
                let Some(body) = body else { return true };
                if let Some(ui) = self.ui.upgrade() {
                    let s = ui.global::<AppState>();
                    self.set_form(&s, vec![]);
                    s.set_list_side_buttons(ModelRc::default());
                }
                self.request("POST", "/api/changes/requests".into(), Some(body), "Change requested. It is approved on the Approvals page.");
            }
            "chg-cancel" => {
                let x = i.and_then(|i| self.changes_page(|p| if let Page::Requests(l) = p { l.get(i).cloned() } else { None }).flatten());
                match x {
                    Some(x) if x.state == "pending" => {
                        self.request("POST", path("/api/changes/requests/{id}/cancel", &[("id", &x.id)]), Some(json!({})), "Request cancelled.")
                    }
                    Some(_) => self.summary("Only a pending request can be cancelled."),
                    None => self.summary("Choose a request first."),
                }
            }
            _ => return false,
        }
        true
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn lays_out_a_week() {
        let now = secs("2026-11-18T12:00:00Z").unwrap();
        let start = week_of(now, 0);
        // Automatic in the United States (the tests' locale): weeks start on
        // Sunday.
        assert_eq!(super::super::oncall::stamp(start), "2026-11-15T00:00:00Z");
        assert_eq!(range(start), "15 – 21 November");
        assert_eq!(range(week_of(now, 6)), "27 December – 2 January");
        let cal: ChangeCalendar = serde_json::from_value(json!({
            "events": [{"id": "e", "at": "2026-11-17T09:12:00Z", "label": "gitlab redeploy", "decision": "allow"}],
            "planned": [{"id": "p", "at": "2026-11-19T20:00:00Z", "label": "Proxmox 9.1 upgrade", "conflict": "block", "kind": "proxmox.update"}],
            "freezes": [{"title": "Weekend freeze", "mode": "block", "from": "2026-11-20T18:00:00Z", "to": "2026-11-23T00:00:00Z"}]
        }))
        .unwrap();
        let w = Week { cal, start };
        let d = days(&w);
        assert_eq!((d[2].clone(), d[4].clone()), (vec![Item::Done(0)], vec![Item::Planned(0)]));
        let c = cal_days(&w, &d);
        assert_eq!((c[5].band.as_str(), c[5].band_from), ("Weekend freeze · block · from 6:00 PM", 0.75));
        assert_eq!(c[6].band.as_str(), "Weekend freeze");
        let b = request_body(&w, Item::Planned(0), " Security fix ");
        assert_eq!((b["kind"].as_str(), b["reason"].as_str()), (Some("proxmox.update"), Some("Security fix")));
    }
}
