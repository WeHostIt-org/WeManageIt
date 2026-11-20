//! On-Call (mockup 21): who is on call now, my shifts this week drawn as
//! lanes, my incidents and action items, the schedules with a form to cover
//! a shift, and the escalation policies.

use serde_json::json;
use slint::{ComponentHandle, ModelRc, SharedString};
use wemanageit::{path, Client};
use wmi_desktop_core::ops::{EscalationPolicy, MyOnCall, OnCallSchedule, ScheduleOverride, Shift, ShiftPage};

use super::{button, now, secs, span, Field, Ops};
use crate::rows::{cell, columns, or_dash, row, title_case};
use crate::{App, AppState, Lane, LaneSegment, TableColumn, TableRow};

pub const TABS: [&str; 3] = ["My On-Call", "Schedules", "Escalation Policies"];

const WEEKDAYS: [&str; 7] = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const DAY: i64 = 86_400;

/// My On-Call: my shifts, incidents and action items, and each schedule's
/// shifts this week (from the start of today, UTC).
pub struct Mine {
    pub my: MyOnCall,
    pub week: Vec<(OnCallSchedule, Vec<Shift>)>,
    pub start: i64,
}

pub enum Page {
    Mine(Box<Mine>),
    Schedules(Vec<OnCallSchedule>),
    Policies(Vec<EscalationPolicy>, Vec<OnCallSchedule>),
}

impl Page {
    pub fn len(&self) -> usize {
        match self {
            Page::Mine(m) => m.my.shifts.len(),
            Page::Schedules(l) => l.len(),
            Page::Policies(l, _) => l.len(),
        }
    }
}

pub fn hint(tab: i32) -> &'static str {
    match tab {
        1 => "Choose a schedule to see its overrides and cover a shift yourself · editing rotations and overrides for others stays in the browser",
        2 => "Steps, delays and who each step pages · editing policies stays in the browser",
        _ => "Your shifts for the next 30 days · Enter on an incident opens it",
    }
}

pub fn empty(tab: i32) -> &'static str {
    match tab {
        1 => "No on-call schedules yet. Create one in the browser.",
        2 => "No escalation policies yet. Create one in the browser.",
        _ => "You have no shifts in the next 30 days.",
    }
}

pub fn web(tab: i32) -> &'static str {
    match tab {
        2 => "/#Escalation%20policies",
        _ => "/#On-call",
    }
}

pub fn table(tab: i32) -> ModelRc<TableColumn> {
    match tab {
        1 => columns(&[("Schedule", 260.0), ("On Call Now", 220.0), ("Next", 220.0), ("Team", 140.0)]),
        2 => columns(&[("Policy", 240.0), ("Steps", 420.0), ("Repeats", 100.0), ("Team", 140.0)]),
        _ => columns(&[("When", 220.0), ("Schedule", 220.0), ("Length", 90.0)]),
    }
}

pub fn setup(s: &AppState, tab: i32) {
    match tab {
        1 => super::header(s, vec![button("oncall-new-1", "+  New Schedule", true)]),
        2 => super::header(s, vec![button("oncall-new-2", "+  New Policy", true)]),
        _ => {}
    }
    match tab {
        0 => {
            s.set_list_side_title("My Incidents and Action Items".into());
            s.set_list_side_columns(columns(&[("Item", 300.0), ("State", 110.0), ("Since", 80.0)]));
            s.set_list_side_width(520.0);
            s.set_list_side_empty("Nothing open is yours.".into());
            s.set_lanes_title("Schedules This Week".into());
        }
        1 => {
            s.set_list_side_title("Choose a schedule".into());
            s.set_list_side_columns(columns(&[("Override", 240.0), ("When", 160.0)]));
            s.set_list_side_width(420.0);
            s.set_list_side_empty("No overrides coming up.".into());
        }
        _ => {}
    }
}

pub async fn fetch(client: &Client, tab: i32) -> wemanageit::Result<Page> {
    let schedules: Vec<OnCallSchedule> = super::list(client, "/api/oncall/schedules", &[]).await?;
    Ok(match tab {
        1 => Page::Schedules(schedules),
        2 => Page::Policies(super::list(client, "/api/escalation-policies", &[]).await?, schedules),
        _ => {
            let my: MyOnCall = client.call_as("GET", "/api/me/oncall", &[], None).await?;
            let start = now().div_euclid(DAY) * DAY;
            let (from, to) = (stamp(start), stamp(start + 7 * DAY));
            let mut week = vec![];
            for x in schedules.into_iter().take(8) {
                let p = path("/api/oncall/schedules/{id}/shifts", &[("id", &x.id)]);
                let shifts: ShiftPage = client.call_as("GET", &p, &[("from", from.as_str()), ("to", to.as_str())], None).await.unwrap_or_default();
                week.push((x, shifts.shifts));
            }
            Page::Mine(Box::new(Mine { my, week, start }))
        }
    })
}

/// Seconds since 1970 as RFC 3339 in UTC.
pub fn stamp(x: i64) -> String {
    let d = x.rem_euclid(DAY);
    format!("{}T{:02}:{:02}:{:02}Z", crate::rows::date(x.div_euclid(DAY)), d / 3600, d / 60 % 60, d % 60)
}

/// `Fri 09:00` within the coming week, otherwise `Tue 25 Nov`.
pub fn day_time(t: &str, now: i64) -> String {
    const MONTHS: [&str; 12] = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
    let Some(x) = secs(t) else { return "—".into() };
    let day = x.div_euclid(DAY);
    let weekday = WEEKDAYS[(day + 4).rem_euclid(7) as usize];
    if (x - now).abs() < 6 * DAY {
        format!("{weekday} {}", t.get(11..16).unwrap_or(""))
    } else {
        let month = t.get(5..7).and_then(|m| m.parse::<usize>().ok()).and_then(|m| MONTHS.get(m - 1)).unwrap_or(&"");
        format!("{weekday} {} {month}", t.get(8..10).unwrap_or("").trim_start_matches('0'))
    }
}

/// A typed `2026-11-20 09:00` (UTC, as the app shows times) as RFC 3339.
pub fn typed_time(text: &str) -> Option<String> {
    let t = text.trim().replace(' ', "T");
    let t = if t.len() == 16 { format!("{t}:00Z") } else { t };
    secs(&t).map(stamp)
}

/// A shift's span: `Now – Fri 09:00` or `Fri 09:00 – Sun 09:00`.
fn shift_span(x: &Shift, now: i64) -> String {
    let started = secs(&x.starts).is_some_and(|s| s <= now);
    format!("{} – {}", if started { "Now".to_string() } else { day_time(&x.starts, now) }, day_time(&x.ends, now))
}

/// The lanes: each schedule's shifts across the week, mine in cyan and
/// overrides in amber.
fn lanes(m: &Mine, me: &str) -> Vec<Lane> {
    let week = (7 * DAY) as f32;
    m.week
        .iter()
        .map(|(x, shifts)| Lane {
            label: x.name.as_str().into(),
            segments: super::model(
                shifts
                    .iter()
                    .filter(|sh| !sh.user_id.is_empty())
                    .filter_map(|sh| {
                        let a = (secs(&sh.starts)? - m.start).max(0) as f32;
                        let b = (secs(&sh.ends)? - m.start).min(7 * DAY) as f32;
                        (b > a).then(|| {
                            let over = sh.layer == "override";
                            LaneSegment {
                                from: a / week,
                                width: (b - a) / week,
                                label: if over { format!("{} (override)", sh.name) } else { sh.name.clone() }.into(),
                                tone: if sh.user_id == me {
                                    4
                                } else if over {
                                    2
                                } else {
                                    0
                                },
                            }
                        })
                    })
                    .collect(),
            ),
        })
        .collect()
}

/// The banner: on call now (and until when, and who is next), or the next shift.
fn banner(s: &AppState, m: &Mine, n: i64) {
    let mine = m.my.shifts.first();
    let open = m.my.incidents.len();
    let yours = match open {
        0 => String::new(),
        1 => "1 open incident is yours".into(),
        k => format!("{k} open incidents are yours"),
    };
    let (tag, tone, title, mut about) = match mine {
        Some(x) if m.my.on_call_now => {
            let next = m
                .week
                .iter()
                .find(|(sc, _)| sc.id == x.layer)
                .and_then(|(_, sh)| sh.iter().find(|o| o.starts == x.ends && o.user_id != x.user_id))
                .map(|o| format!("then {}", o.name))
                .unwrap_or_default();
            ("On call now", 1, x.name.clone(), vec![format!("until {}", day_time(&x.ends, n)), next])
        }
        Some(x) => ("Not on call", 0, format!("Next: {}", x.name), vec![format!("from {}", day_time(&x.starts, n))]),
        None => ("Not on call", 0, "No shifts coming up".to_string(), vec![]),
    };
    about.push(yours);
    about.retain(|p| !p.is_empty());
    s.set_banner_tag(tag.into());
    s.set_banner_tone(tone);
    s.set_banner_title(title.into());
    s.set_banner_text(about.join(" · ").into());
    s.set_banner_actions(super::model(vec![button("oncall-override", "Add Override…", false)]));
}

fn targets(v: &serde_json::Value, schedules: &[OnCallSchedule]) -> String {
    let list = v.as_array().cloned().unwrap_or_default();
    let mut people = 0;
    let mut names = vec![];
    for t in &list {
        let (kind, id) = (t["kind"].as_str().unwrap_or(""), t["id"].as_str().unwrap_or(""));
        match kind {
            "schedule" => names.push(schedules.iter().find(|x| x.id == id).map(|x| x.name.clone()).unwrap_or_else(|| "a schedule".into())),
            "user" => people += 1,
            other => names.push(title_case(other)),
        }
    }
    if people > 0 {
        names.push(format!("{people} {}", if people == 1 { "person" } else { "people" }));
    }
    names.join(", ")
}

pub fn rows(s: &AppState, p: &Page, keep: &dyn Fn(String) -> bool, visible: &mut Vec<usize>, table: &mut Vec<TableRow>) {
    let n = now();
    match p {
        Page::Mine(m) => {
            let me = m.my.shifts.first().map(|x| x.user_id.clone()).unwrap_or_default();
            banner(s, m, n);
            let days: Vec<SharedString> = (0..7).map(|d| SharedString::from(WEEKDAYS[((m.start / DAY + d) + 4).rem_euclid(7) as usize])).collect();
            s.set_lane_days(super::model(days));
            s.set_lanes(super::model(lanes(m, &me)));
            for (i, x) in m.my.shifts.iter().enumerate() {
                if keep(x.name.clone()) {
                    visible.push(i);
                    let length = secs(&x.ends).zip(secs(&x.starts)).map(|(b, a)| span(b - a.max(n))).unwrap_or_default();
                    table.push(row(&format!("{i}"), vec![cell(shift_span(x, n), "", 0), cell(x.name.as_str(), "", 0), cell(length, "", 0)]));
                }
            }
            let mut side = vec![];
            for x in &m.my.incidents {
                let (st, tone) = super::incidents::state(&x.state);
                side.push(row(
                    &format!("i:{}", x.id),
                    vec![
                        cell(format!("#{} {}", x.number, x.title), format!("Incident · SEV{}", x.severity), 0),
                        cell(st, "", tone),
                        cell(super::ago(&x.triggered_at, n), "", 0),
                    ],
                ));
            }
            for x in &m.my.action_items {
                side.push(row(
                    &format!("a:{}", x.id),
                    vec![
                        cell(x.title.as_str(), format!("Action item from #{}", x.number), 0),
                        cell(title_case(or_dash(&x.state)), "", 0),
                        cell(super::ago(&x.created_at, n), "", 0),
                    ],
                ));
            }
            s.set_list_side_rows(crate::rows::model(side));
        }
        Page::Schedules(list) => {
            for (i, x) in list.iter().enumerate() {
                if keep(format!("{} {}", x.name, x.team)) {
                    visible.push(i);
                    let now_cell = match &x.on_call {
                        Some(p) => cell(p.name.as_str(), p.until.as_deref().map(|t| format!("until {}", day_time(t, n))).unwrap_or_default(), 0),
                        None => cell("Nobody", "", 3),
                    };
                    let next = match &x.next {
                        Some(sh) => cell(sh.name.as_str(), format!("from {}", day_time(&sh.starts, n)), 0),
                        None => cell("—", "", 0),
                    };
                    table.push(row(&x.id, vec![cell(x.name.as_str(), x.warnings.join(" · "), 0), now_cell, next, cell(or_dash(&x.team), "", 0)]));
                }
            }
        }
        Page::Policies(list, schedules) => {
            for (i, x) in list.iter().enumerate() {
                if keep(format!("{} {}", x.name, x.team)) {
                    visible.push(i);
                    let steps = x
                        .steps
                        .iter()
                        .map(|st| {
                            format!(
                                "{}: {}{}",
                                st.position,
                                or_dash(&targets(&st.targets, schedules)),
                                if st.delay_minutes > 0 { format!(" after {} min", st.delay_minutes) } else { String::new() }
                            )
                        })
                        .collect::<Vec<_>>()
                        .join(" → ");
                    let repeats = if x.repeats > 0 { format!("{} times", x.repeats) } else { "No".into() };
                    table.push(row(
                        &x.id,
                        vec![
                            cell(x.name.as_str(), x.warnings.join(" · "), if x.warnings.is_empty() { 0 } else { 2 }),
                            cell(steps, "", 0),
                            cell(repeats, "", 0),
                            cell(or_dash(&x.team), "", 0),
                        ],
                    ));
                }
            }
        }
    }
}

/// The form to cover a shift on a schedule, starting at the next hour.
fn override_form() -> Vec<Field> {
    let start = (now() / 3600 + 1) * 3600;
    let show = |x: i64| stamp(x)[..16].replace('T', " ");
    vec![
        Field::text("starts", "Starts (UTC)", "2026-11-20 09:00", &show(start)),
        Field::text("ends", "Ends (UTC)", "2026-11-21 09:00", &show(start + DAY)),
        Field::text("reason", "Reason", "Why you are covering", ""),
    ]
}

impl App {
    fn oncall_page<R>(&self, f: impl FnOnce(&Page) -> R) -> Option<R> {
        self.with_ops(|o| match o {
            Ops::OnCall(p) => Some(f(p)),
            _ => None,
        })
        .flatten()
    }

    fn chosen_schedule(&self, i: usize) -> Option<OnCallSchedule> {
        self.oncall_page(|p| if let Page::Schedules(l) = p { l.get(i).cloned() } else { None }).flatten()
    }

    /// A schedule was chosen: its coming overrides and the form to add one.
    pub(super) fn oncall_selected(&self, i: usize) {
        let Some(x) = self.chosen_schedule(i) else { return };
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        s.set_list_side_title(format!("Overrides · {}", x.name).into());
        self.set_owned_form(&s, &x.id, override_form());
        s.set_list_side_buttons(super::model(vec![button("oncall-add", "Add Override", true)]));
        let Some(client) = self.client() else { return };
        let id = x.id.clone();
        self.rt.spawn(async move {
            let p = path("/api/oncall/schedules/{id}/overrides", &[("id", &id)]);
            let list: wemanageit::Result<Vec<ScheduleOverride>> = super::list(&client, &p, &[]).await;
            crate::on_ui(move |_, ui| {
                let s = ui.global::<AppState>();
                let n = now();
                let rows = list
                    .unwrap_or_default()
                    .iter()
                    .filter(|o| secs(&o.ends).is_some_and(|e| e > n))
                    .map(|o| {
                        row(
                            &o.id,
                            vec![cell(o.username.as_str(), o.reason.as_str(), 0), cell(day_time(&o.starts, n), format!("to {}", day_time(&o.ends, n)), 0)],
                        )
                    })
                    .collect();
                s.set_list_side_rows(crate::rows::model(rows));
            });
        });
    }

    pub(super) fn oncall_side(&self, row: i32) {
        let id = self.ui.upgrade().and_then(|ui| slint::Model::row_data(&ui.global::<AppState>().get_list_side_rows(), row as usize)).map(|r| r.id.to_string());
        match id.as_deref().and_then(|id| id.split_once(':')) {
            Some(("i", id)) => self.open_incident(id),
            Some(("a", _)) => self.open_browser("/#Incidents"),
            _ => {}
        }
    }

    pub(super) fn oncall_action(&self, id: &str, i: Option<usize>) -> bool {
        match id {
            "oncall-new-1" => self.open_browser(web(1)),
            "oncall-new-2" => self.open_browser(web(2)),
            "oncall-override" => {
                if let Some(ui) = self.ui.upgrade() {
                    ui.global::<AppState>().set_list_tab(1);
                }
                self.ops_tab(1);
            }
            "oncall-add" => {
                let Some(x) = i.and_then(|i| self.chosen_schedule(i)) else {
                    self.summary("Choose a schedule first.");
                    return true;
                };
                let (Some(starts), Some(ends)) = (typed_time(&self.form_value("starts")), typed_time(&self.form_value("ends"))) else {
                    self.summary("Write the start and end as 2026-11-20 09:00.");
                    return true;
                };
                let reason = self.form_value("reason");
                if let Some(ui) = self.ui.upgrade() {
                    ui.global::<AppState>().set_list_side_form(ModelRc::default());
                }
                self.ops.borrow_mut().form_owner.clear();
                self.request(
                    "POST",
                    path("/api/oncall/schedules/{id}/overrides", &[("id", &x.id)]),
                    Some(json!({"starts": starts, "ends": ends, "reason": reason.trim()})),
                    "Override added.",
                );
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
    fn reads_times_and_targets() {
        assert_eq!(typed_time("2026-11-20 09:00").as_deref(), Some("2026-11-20T09:00:00Z"));
        assert_eq!(typed_time("tomorrow"), None);
        let now = secs("2026-11-18T12:00:00Z").unwrap();
        assert_eq!(day_time("2026-11-20T09:00:00Z", now), "Fri 09:00");
        assert_eq!(day_time("2026-11-25T09:00:00Z", now), "Wed 25 Nov");
        let sc = vec![OnCallSchedule { id: "s1".into(), name: "Homelab primary".into(), ..Default::default() }];
        let t = serde_json::json!([{"kind": "schedule", "id": "s1"}, {"kind": "user", "id": "u"}]);
        assert_eq!(targets(&t, &sc), "Homelab primary, 1 person");
    }
}
