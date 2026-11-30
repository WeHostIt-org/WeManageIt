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
    /// My contact methods and when each pages me.
    pub methods: Vec<serde_json::Value>,
    pub rules: serde_json::Value,
    pub week: Vec<(OnCallSchedule, Vec<Shift>)>,
    pub start: i64,
}

pub enum Page {
    Mine(Box<Mine>),
    /// The schedules, the chosen one's shifts and overrides, and the
    /// people (for New Schedule and Override).
    Schedules(Vec<OnCallSchedule>, Box<Chosen>, Vec<serde_json::Value>),
    /// The policies, the schedules, and the policy opened (read on its
    /// own, with who each step pages now).
    Policies(Vec<EscalationPolicy>, Vec<OnCallSchedule>, Option<Box<EscalationPolicy>>),
}

impl Page {
    pub fn len(&self) -> usize {
        match self {
            Page::Mine(m) => m.my.shifts.len(),
            Page::Schedules(l, ..) => l.len(),
            Page::Policies(l, ..) => l.len(),
        }
    }
}

pub fn hint(tab: i32) -> &'static str {
    match tab {
        1 => "",
        2 => "Steps, delays and who each step pages · editing policies stays in the browser",
        _ => "",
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
        0 => "/#My%20on-call",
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
        1 => {
            crate::panels::frame(s);
            super::header(s, vec![button("oncall-new-1", "+  New Schedule", true)]);
        }
        2 => {
            crate::panels::frame(s);
            super::header(s, vec![button("oncall-new-2", "+  New Policy", true)]);
        }
        _ => crate::panels::frame(s),
    }
}

pub async fn fetch(client: &Client, tab: i32) -> wemanageit::Result<Page> {
    let schedules: Vec<OnCallSchedule> = super::list(client, "/api/oncall/schedules", &[]).await?;
    Ok(match tab {
        1 => {
            // The chosen schedule (or the first): its next two weeks, as
            // Core gives them, and the overrides still to come.
            let id = schedules.iter().find(|x| x.id == chosen_id()).or(schedules.first()).map(|x| x.id.clone()).unwrap_or_default();
            let mut chosen = Chosen { id: id.clone(), ..Default::default() };
            if !id.is_empty() {
                let shifts: ShiftPage = client.call_as("GET", &path("/api/oncall/schedules/{id}/shifts", &[("id", &id)]), &[], None).await.unwrap_or_default();
                chosen.shifts = shifts.shifts;
                let n = now();
                chosen.overrides = super::list::<ScheduleOverride>(client, &path("/api/oncall/schedules/{id}/overrides", &[("id", &id)]), &[])
                    .await
                    .unwrap_or_default()
                    .into_iter()
                    .filter(|o| secs(&o.ends).is_some_and(|e| e > n))
                    .collect();
            }
            let users = super::list::<serde_json::Value>(client, "/api/users", &[]).await.unwrap_or_default();
            Page::Schedules(schedules, Box::new(chosen), users)
        }
        2 => {
            let list: Vec<EscalationPolicy> = super::list(client, "/api/escalation-policies", &[]).await?;
            let id = OPEN_POLICY.with(|c| c.borrow().clone());
            let open = if list.iter().any(|x| x.id == id) {
                client.call_as::<EscalationPolicy>("GET", &path("/api/escalation-policies/{id}", &[("id", &id)]), &[], None).await.ok().map(Box::new)
            } else {
                None
            };
            Page::Policies(list, schedules, open)
        }
        _ => {
            let my: MyOnCall = client.call_as("GET", "/api/me/oncall", &[], None).await?;
            let start = now().div_euclid(DAY) * DAY;
            let _ = schedules;
            let methods = super::list::<serde_json::Value>(client, "/api/me/contact-methods", &[]).await.unwrap_or_default();
            let rules: serde_json::Value = client.call("GET", "/api/me/notification-rules", &[], None).await.unwrap_or_default();
            Page::Mine(Box::new(Mine { my, methods, rules, week: vec![], start }))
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
            draw_mine(s, m);
            if s.get_kube_on() {
                return;
            }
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
        Page::Schedules(list, chosen, _) => {
            draw_schedules(s, list, chosen);
            if s.get_kube_on() {
                return;
            }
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
        Page::Policies(list, schedules, open) => {
            draw_policies(s, list, open.as_deref());
            if s.get_kube_on() {
                return;
            }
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

// ---- On-Call (the web's page: schedules beside the chosen one) ----

thread_local! {
    /// The schedule chosen on On-Call (empty: the first).
    static CHOSEN: std::cell::RefCell<String> = const { std::cell::RefCell::new(String::new()) };
}

fn chosen_id() -> String {
    CHOSEN.with(|c| c.borrow().clone())
}

/// The chosen schedule's next two weeks and overrides.
#[derive(Default)]
pub struct Chosen {
    pub id: String,
    pub shifts: Vec<Shift>,
    pub overrides: Vec<ScheduleOverride>,
}

/// "Tue, Nov 17, 09:44 PM": the web's fmt (en-US, local time).
fn us_time(t: &str) -> String {
    const MONTHS: [&str; 12] = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
    let Some(x) = secs(t) else { return or_dash(t).to_string() };
    let x = x + wmi_desktop_platform::utc_offset_minutes() as i64 * 60;
    let s = stamp(x);
    let (m, d) = (s[5..7].parse::<usize>().unwrap_or(1), s[8..10].parse::<u32>().unwrap_or(1));
    let (h, min) = (s[11..13].parse::<u32>().unwrap_or(0), &s[14..16]);
    let wd = WEEKDAYS[((x.div_euclid(DAY)) + 4).rem_euclid(7) as usize];
    let (h12, ap) = (if h % 12 == 0 { 12 } else { h % 12 }, if h < 12 { "AM" } else { "PM" });
    format!("{wd}, {} {d}, {h12:02}:{min} {ap}", MONTHS[m - 1])
}

fn draw_schedules(st: &AppState, list: &[OnCallSchedule], chosen: &Chosen) {
    use crate::kube::{one, row as krow, sec, t, two, Cx};
    let meta = format!("{} schedules", list.len());
    let actions = vec![button("oncall-new-1", "+  New Schedule", true)];
    if list.is_empty() {
        let mut e = sec("oc-empty", 14, "No Schedules");
        e.note = "A schedule says who is on call when: one or more rotations, with overrides for swaps and holidays. Escalation policies page whoever it puts on call.".into();
        crate::panels::show(st, "oncall", &meta, actions, vec![one(e)]);
        return;
    }
    let current = list.iter().find(|x| x.id == chosen.id).or(list.first());
    let mut left = sec("oc-schedules", 2, "Schedules");
    left.rows = super::model(
        list.iter()
            .map(|x| {
                let who = match &x.on_call {
                    Some(p) => t(p.name.as_str()),
                    None => t("Nobody on call").tone(3),
                };
                let mut r = krow(vec![t(x.name.as_str()).link(), who]);
                r.kind = 24;
                r.on = current.is_some_and(|c| c.id == x.id);
                r
            })
            .collect(),
    );
    let Some(c) = current else { return };
    let mut right = sec("oc-schedule", 2, &c.name);
    right.meta = format!("{}{}", c.timezone, if c.team.is_empty() { String::new() } else { format!(" · {}", c.team) }).into();
    right.actions = super::model(vec![
        {
            let mut o = crate::kube::act("oc-override", "Override", false);
            o.lead = CALENDAR_PLUS.into();
            o
        },
        crate::kube::act("oc-feed", "Calendar Feed", false),
    ]);
    let mut rows = vec![];
    for w in &c.warnings {
        let mut r = krow(vec![t(w.as_str()).tone(2)]);
        r.kind = 23;
        rows.push(r);
    }
    let heading = |text: &str| {
        let mut r = krow(vec![t(text)]);
        r.kind = 21;
        r
    };
    rows.push(heading("Next Two Weeks"));
    for s in &chosen.shifts {
        let mut r = krow(vec![
            t(format!("{} – {}", us_time(&s.starts), us_time(&s.ends))),
            if s.user_id.is_empty() { t("Nobody on call").tone(3) } else { t(s.name.as_str()) },
        ]);
        r.kind = 22;
        rows.push(r);
    }
    if !chosen.overrides.is_empty() {
        rows.push(heading("Overrides"));
        for o in &chosen.overrides {
            let mut r = krow(vec![t(format!("{}: {} – {}", o.username, us_time(&o.starts), us_time(&o.ends))).sub(if o.reason.is_empty() {
                String::new()
            } else {
                format!(" · {}", o.reason)
            })]);
            r.kind = 23;
            rows.push(r);
        }
    }
    right.rows = super::model(rows);
    crate::panels::show(st, "oncall", &meta, actions, vec![two(left, right, 0.34)]);
}

// Lucide calendar-plus and send, as the web's buttons.
const CALENDAR_PLUS: &str = "M16 19h6 M16 2v4 M19 16v6 M21 12.598V6a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h8.5 M3 10h18 M8 2v4";
const SEND: &str = "M14.536 21.686a.5.5 0 0 0 .937-.024l6.5-19a.496.496 0 0 0-.635-.635l-19 6.5a.5.5 0 0 0-.024.937l7.93 3.18a2 2 0 0 1 1.112 1.11z M21.854 2.147l-10.94 10.939";

// ---- My On-Call (the web's page) ----

const DELAYS: [(&str, &str); 4] = [("off", "Off"), ("0", "At once"), ("5", "After 5 min"), ("15", "After 15 min")];

/// "11/18/2026, 12:34:30 AM": the web's toLocaleString (en-US, local).
fn us_long(t: &str) -> String {
    let Some(x) = secs(t) else { return or_dash(t).to_string() };
    let s = stamp(x + wmi_desktop_platform::utc_offset_minutes() as i64 * 60);
    let (y, m, d) = (&s[0..4], s[5..7].parse::<u32>().unwrap_or(1), s[8..10].parse::<u32>().unwrap_or(1));
    let h = s[11..13].parse::<u32>().unwrap_or(0);
    let (h12, ap) = (if h % 12 == 0 { 12 } else { h % 12 }, if h < 12 { "AM" } else { "PM" });
    format!("{m}/{d}/{y}, {h12}:{}:{} {ap}", &s[14..16], &s[17..19])
}

/// The delay a method pages at for an urgency: its choice index.
fn delay_at(rules: &serde_json::Value, urgency: &str, id: &str) -> usize {
    let d = rules[urgency].as_array().into_iter().flatten().find(|r| r["contactMethodId"].as_str() == Some(id)).and_then(|r| r["delayMinutes"].as_i64());
    match d {
        Some(0) => 1,
        Some(5) => 2,
        Some(15) => 3,
        Some(_) => 1,
        None => 0,
    }
}

fn draw_mine(st: &AppState, m: &Mine) {
    use crate::kube::{one, row as krow, sec, t, table as ktable, Cx};
    let meta = if m.my.on_call_now { "You are on call now" } else { "Not on call now" };
    let compact = |cells| {
        let mut r = krow(cells);
        r.kind = 24;
        r
    };
    let mut shifts = sec("my-shifts", 2, "Your Shifts");
    shifts.meta = "Next 30 days".into();
    let mut rows: Vec<_> = m.my.shifts.iter().map(|s| compact(vec![t(format!("{}: {} – {}", s.name, us_long(&s.starts), us_long(&s.ends)))])).collect();
    if rows.is_empty() {
        rows.push(compact(vec![t("No shifts")]));
    }
    shifts.rows = super::model(rows);
    let mut incs = sec("my-incidents", 2, "Incidents You Are On");
    let mut rows: Vec<_> =
        m.my.incidents
            .iter()
            .map(|x| {
                let (words, tone) = super::incidents::state(&x.state);
                compact(vec![
                    t(format!("INC-{}: {}", x.number, x.title)).link(),
                    t(super::incidents::sev_words(x.severity)).tone(5),
                    t(words).tone(if tone == 0 { 4 } else { tone }),
                ])
            })
            .collect();
    if rows.is_empty() {
        rows.push(compact(vec![t("None open")]));
    }
    incs.rows = super::model(rows);
    let methods = if m.methods.is_empty() {
        let mut e = sec("my-methods-empty", 14, "No Contact Methods");
        e.note = "Add how incident pages reach you: email, SMS, a push app, chat, Apprise or a webhook. Send a test to verify each one, then choose when it pages you for each urgency.".into();
        e.buttons = super::model(vec![crate::kube::act("my-add", "+  Add a Contact Method", true)]);
        e
    } else {
        let choices: Vec<slint::SharedString> = DELAYS.iter().map(|d| d.1.into()).collect();
        let rows = m
            .methods
            .iter()
            .map(|c| {
                let id = c["id"].as_str().unwrap_or("");
                let verified = c["verified"].as_bool().unwrap_or(false);
                let pick = |u: &str| t(DELAYS[delay_at(&m.rules, u, id)].1).tone(10);
                let mut buttons = t("");
                buttons.button = "Test".into();
                buttons.lead = SEND.into();
                buttons.button2 = "Remove".into();
                let mut r = krow(vec![
                    t(c["label"].as_str().unwrap_or("")).sub(format!("{} · {}", c["kind"].as_str().unwrap_or(""), c["hint"].as_str().unwrap_or(""))),
                    t(if verified { "Verified" } else { "Not verified" }).tone(if verified { 1 } else { 2 }),
                    pick("high"),
                    pick("low"),
                    buttons,
                ]);
                r.options = super::model(choices.clone());
                r
            })
            .collect();
        let mut k =
            ktable(sec("my-methods", 0, "Contact Methods"), &["Method", "Verified", "High urgency", "Low urgency", ""], &[2.0, 1.1, 1.75, 1.75, 1.6], rows);
        k.actions = super::model(vec![crate::kube::act("my-add", "+  Add", false)]);
        k
    };
    crate::panels::show(st, "my-oncall", meta, vec![], vec![one(shifts), one(incs), one(methods)]);
}

impl App {
    fn mine<T>(&self, f: impl FnOnce(&Mine) -> T) -> Option<T> {
        self.oncall_page(|p| if let Page::Mine(m) = p { Some(f(m)) } else { None }).flatten()
    }
}

/// A click on My On-Call: an incident, Add, Test, Remove, or a delay.
pub fn mine_act(app: &App, sid: &str, id: &str, row: i32, item: i32) {
    let r = row.max(0) as usize;
    match (sid, id) {
        ("my-incidents", "link") => {
            if let Some(Some(x)) = app.mine(|m| m.my.incidents.get(r).map(|x| x.id.clone())) {
                app.open_incident(&x);
            }
        }
        (_, "my-add") => app.open_form(crate::operations::contacts::add_form("/api/me/contact-methods")),
        ("my-methods", "cell-button") => {
            if let Some(Some(c)) = app.mine(|m| m.methods.get(r).cloned()) {
                crate::operations::contacts::test(app, "/api/me/contact-methods", &c);
            }
        }
        // Removing a contact method is permanent: the browser does it.
        ("my-methods", "cell-button2") => app.open_browser(web(0)),
        ("my-methods", "cell-choice") => {
            let (col, i) = ((item / 100) as usize, (item % 100) as usize);
            let urgency = if col == 2 { "high" } else { "low" };
            let Some(Some((cid, mut rules))) = app.mine(|m| m.methods.get(r).map(|c| (c["id"].as_str().unwrap_or("").to_string(), m.rules.clone()))) else {
                return;
            };
            if !rules.is_object() {
                rules = json!({"high": [], "low": []});
            }
            let mut list: Vec<serde_json::Value> =
                rules[urgency].as_array().cloned().unwrap_or_default().into_iter().filter(|x| x["contactMethodId"].as_str() != Some(cid.as_str())).collect();
            if let Some(d) = DELAYS.get(i).and_then(|d| d.0.parse::<i64>().ok()) {
                list.push(json!({"contactMethodId": cid, "delayMinutes": d}));
            }
            rules[urgency] = json!(list);
            app.request("PUT", "/api/me/notification-rules".into(), Some(rules), "Saved.");
        }
        _ => {}
    }
}

thread_local! {
    /// The escalation policy opened (empty: none, as the web).
    static OPEN_POLICY: std::cell::RefCell<String> = const { std::cell::RefCell::new(String::new()) };
}

/// The web's Escalation Policies: the list, and the policy opened with
/// who each step pages now.
fn draw_policies(st: &AppState, list: &[EscalationPolicy], open: Option<&EscalationPolicy>) {
    use crate::kube::{one, row as krow, sec, t, two, Cx};
    let meta = format!("{} policies", list.len());
    let actions = vec![button("oncall-new-2", "+  New Policy", true)];
    let mut left = sec("ep-policies", 2, "Policies");
    let mut rows: Vec<_> = list
        .iter()
        .map(|p| {
            let steps = format!("{} steps{}", p.steps.len(), if p.repeats > 0 { format!(", repeats {}×", p.repeats) } else { String::new() });
            let mut r = krow(vec![t(p.name.as_str()).link(), t("").sub(steps)]);
            r.kind = 24;
            r.on = open.is_some_and(|o| o.id == p.id);
            r
        })
        .collect();
    if list.is_empty() {
        let mut r = krow(vec![t("No policies yet")]);
        r.kind = 24;
        rows.push(r);
    }
    left.rows = super::model(rows);
    let Some(o) = open else {
        crate::panels::show(st, "policies", &meta, actions, vec![two(left, sec("", 99, ""), 0.34)]);
        return;
    };
    let mut right = sec("ep-policy", 2, &o.name);
    right.meta = o.team.clone().into();
    let mut rows = vec![];
    let line = |cells| {
        let mut r = krow(cells);
        r.kind = 23;
        r
    };
    for w in &o.warnings {
        rows.push(line(vec![t(w.as_str()).tone(2)]));
    }
    for s in o.now.as_array().into_iter().flatten() {
        let n = s["position"].as_i64().unwrap_or(0);
        let people: Vec<String> = s["people"]
            .as_array()
            .into_iter()
            .flatten()
            .map(|p| {
                let name = p["name"].as_str().unwrap_or("");
                match p["schedule"].as_str() {
                    Some(x) if !x.is_empty() => format!("{name} ({x})"),
                    _ => name.to_string(),
                }
            })
            .collect();
        let who = if people.is_empty() { "nobody right now".to_string() } else { people.join(", ") };
        let wait = format!(" · then waits {} min", s["delayMinutes"].as_i64().unwrap_or(0));
        rows.push(line(vec![t(format!("{n}.  Step {n}")).bold(), t(format!(": pages {who}")).sub(wait)]));
    }
    let mut quiet = if o.fallback == "admins" {
        "If nobody acknowledges, administrators are alerted.".to_string()
    } else {
        "If nobody acknowledges, the incident stays triggered.".to_string()
    };
    if o.ack_timeout_minutes > 0 {
        quiet += &format!(" Acknowledgements lapse after {} minutes.", o.ack_timeout_minutes);
    }
    rows.push(line(vec![t(quiet).tone(9)]));
    right.rows = super::model(rows);
    let _ = one;
    crate::panels::show(st, "policies", &meta, actions, vec![two(left, right, 0.34)]);
}

/// The web's New Escalation Policy: step 1 pages a schedule, then a
/// second schedule or a repeat, then administrators.
pub fn policy_form(schedules: &[OnCallSchedule]) -> crate::forms::Form {
    use crate::forms::{Field as F, Form, Kind};
    let names: Vec<(String, String)> = schedules.iter().map(|s| (s.id.clone(), s.name.clone())).collect();
    let mut first_opts = vec![(String::new(), "Choose a schedule".to_string())];
    first_opts.extend(names.clone());
    let mut first = F::new("", "Step 1 pages", Kind::Select(first_opts)).required();
    first.group = "first";
    if let Some(s) = schedules.first() {
        first.choose(&s.id);
    }
    let mut second_opts = vec![(String::new(), "Repeat step 1 once, then alert administrators".to_string())];
    second_opts.extend(names);
    let mut second = F::new("", "Then, if nobody acknowledges", Kind::Select(second_opts));
    second.group = "second";
    let mut delay = F::new("", "Minutes to wait for an acknowledgement", Kind::Number).value("10").required();
    delay.group = "delay";
    let fields = vec![F::text("name", "Name").required(), first, second, delay];
    let mut f = Form::new("policy-new", "New Escalation Policy", "POST", "/api/escalation-policies", fields);
    f.editing = false;
    f.submit = "Create".into();
    f.ready = |f| f.fields.iter().any(|x| x.group == "first" && !x.choice().is_empty());
    f.shape = |f, b| {
        let get = |g: &str| f.fields.iter().find(|x| x.group == g);
        let delay = get("delay").and_then(|x| x.value.trim().parse::<i64>().ok()).unwrap_or(10).clamp(1, 1440);
        let mut steps = vec![];
        for g in ["first", "second"] {
            let id = get(g).map(|x| x.choice().to_string()).unwrap_or_default();
            if !id.is_empty() {
                steps.push(json!({"delayMinutes": delay, "targets": [{"kind": "schedule", "id": id}]}));
            }
        }
        b["steps"] = json!(steps);
        b["repeats"] = json!(1);
        b["fallback"] = json!("admins");
    };
    f.done = "Policy created.".into();
    f
}

/// A click on Escalation Policies: open a policy.
pub fn policies_act(app: &App, sid: &str, id: &str, row: i32) {
    if (sid, id) != ("ep-policies", "link") {
        return;
    }
    let id = app.oncall_page(|p| if let Page::Policies(l, ..) = p { l.get(row.max(0) as usize).map(|x| x.id.clone()) } else { None }).flatten();
    if let Some(id) = id {
        OPEN_POLICY.with(|c| *c.borrow_mut() = id);
        app.load();
    }
}

/// A click on On-Call's panels: a schedule, Override, Calendar Feed.
pub fn panel_act(app: &App, sid: &str, id: &str, row: i32, _item: i32) {
    match (sid, id) {
        ("oc-schedules", "link") => {
            let id = app.oncall_page(|p| if let Page::Schedules(l, ..) = p { l.get(row.max(0) as usize).map(|x| x.id.clone()) } else { None }).flatten();
            if let Some(id) = id {
                CHOSEN.with(|c| *c.borrow_mut() = id);
                app.load();
            }
        }
        ("oc-schedule", "oc-override") => {
            if let Some((x, users)) = app.shown_schedule() {
                let admin = app.ui.upgrade().is_some_and(|ui| super::is_admin(&ui.global::<AppState>()));
                app.open_form(override_dialog(&x, &users, admin));
            }
        }
        // The private calendar address is shown once.
        ("oc-schedule", "oc-feed") => {
            if let Some((x, _)) = app.shown_schedule() {
                app.reveal_call("POST", path("/api/oncall/schedules/{id}/ics", &[("id", &x.id)]), "Calendar Feed", |v, _| {
                    v["url"].as_str().map(|u| (u.to_string(), "Subscribe to this address in your calendar. It is shown once.".to_string()))
                });
            }
        }
        _ => {}
    }
}

/// A local `2026-11-21 09:00` as RFC 3339, or None.
fn local_typed(text: &str) -> Option<String> {
    typed_time(text).and_then(|t| secs(&t)).map(|x| stamp(x - wmi_desktop_platform::utc_offset_minutes() as i64 * 60))
}

fn local_now_box(x: i64) -> String {
    stamp(x + wmi_desktop_platform::utc_offset_minutes() as i64 * 60)[..16].replace('T', " ")
}

fn is_local_time(t: &str) -> bool {
    local_typed(t).is_some()
}

fn people(users: &[serde_json::Value]) -> Vec<(String, String)> {
    users.iter().map(|u| (u["id"].as_str().unwrap_or("").to_string(), u["username"].as_str().unwrap_or("").to_string())).collect()
}

/// The web's New Schedule: one weekly or daily rotation of the people
/// chosen, in order.
pub fn schedule_form(users: &[serde_json::Value]) -> crate::forms::Form {
    use crate::forms::{Field as F, Form, Kind};
    let today9 = now().div_euclid(DAY) * DAY + 9 * 3600 - wmi_desktop_platform::utc_offset_minutes() as i64 * 60;
    let mut rotation = F::new("", "Rotation", Kind::Select(vec![("daily".into(), "Daily".into()), ("weekly".into(), "Weekly".into())]));
    rotation.choose("weekly");
    rotation.group = "rotation";
    let mut handoff = F::text("", "First handoff").placeholder("YYYY-MM-DD HH:MM").valid(is_local_time, "Write it as YYYY-MM-DD HH:MM.").required();
    handoff.value = local_now_box(today9);
    handoff.group = "handoff";
    let mut who = F::new("", "People, in rotation order", Kind::Checks(people(users)));
    who.group = "people";
    who.required = true;
    let fields = vec![
        F::text("name", "Name").required(),
        F::text("timezone", "Time zone").hint("An IANA zone such as Europe/London").value("UTC").required(),
        rotation,
        handoff,
        who,
    ];
    let mut f = Form::new("oncall-new", "New Schedule", "POST", "/api/oncall/schedules", fields);
    f.editing = false;
    f.submit = "Create".into();
    f.ready = |f| f.fields.iter().any(|x| x.group == "people" && x.picked.contains(&true));
    f.shape = |f, b| {
        let get = |g: &str| f.fields.iter().find(|x| x.group == g);
        let rotation = get("rotation").map(|x| x.choice().to_string()).unwrap_or_default();
        let handoff = get("handoff").and_then(|x| local_typed(&x.value)).unwrap_or_default();
        let participants: Vec<String> = get("people")
            .and_then(
                |x| if let Kind::Checks(o) = &x.kind { Some(o.iter().zip(&x.picked).filter(|(_, p)| **p).map(|(o, _)| o.0.clone()).collect()) } else { None },
            )
            .unwrap_or_default();
        b["layers"] = json!([{"name": "Primary", "rotation": rotation, "handoff": handoff, "participants": participants, "restrictions": []}]);
    };
    f.done = "Schedule created.".into();
    f
}

/// The web's Override: who covers, from and until when, and why.
pub fn override_dialog(x: &OnCallSchedule, users: &[serde_json::Value], admin: bool) -> crate::forms::Form {
    use crate::forms::{Field as F, Form, Kind};
    let mut options = vec![(String::new(), "Me".to_string())];
    options.extend(people(users));
    let mut who = F::new("userId", "Who", Kind::Select(options));
    if !admin {
        who.hint = "Leave empty to take the shift yourself".into();
    }
    let time =
        |key: &'static str, label: &str| F::text(key, label).placeholder("YYYY-MM-DD HH:MM").valid(is_local_time, "Write it as YYYY-MM-DD HH:MM.").required();
    let fields = vec![who, time("starts", "From"), time("ends", "Until"), F::text("reason", "Reason")];
    let mut f = Form::new("oncall-override", &format!("Override {}", x.name), "POST", path("/api/oncall/schedules/{id}/overrides", &[("id", &x.id)]), fields);
    f.editing = false;
    f.submit = "Add Override".into();
    f.shape = |_, b| {
        for k in ["starts", "ends"] {
            let t = b[k].as_str().and_then(local_typed).unwrap_or_default();
            b[k] = json!(t);
        }
    };
    f.done = "Override added.".into();
    f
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
        self.oncall_page(|p| if let Page::Schedules(l, ..) = p { l.get(i).cloned() } else { None }).flatten()
    }

    /// The schedule shown on On-Call, and the people.
    fn shown_schedule(&self) -> Option<(OnCallSchedule, Vec<serde_json::Value>)> {
        self.oncall_page(|p| {
            if let Page::Schedules(l, c, users) = p {
                l.iter().find(|x| x.id == c.id).or(l.first()).cloned().map(|x| (x, users.clone()))
            } else {
                None
            }
        })
        .flatten()
    }

    fn oncall_users(&self) -> Vec<serde_json::Value> {
        self.oncall_page(|p| if let Page::Schedules(_, _, u) = p { u.clone() } else { vec![] }).unwrap_or_default()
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
            "oncall-new-1" => {
                let users = self.oncall_users();
                self.open_form(schedule_form(&users));
            }
            "oncall-new-2" => {
                let schedules = self.oncall_page(|p| if let Page::Policies(_, s, _) = p { s.clone() } else { vec![] }).unwrap_or_default();
                self.open_form(policy_form(&schedules));
            }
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
    fn new_schedule_and_override_post_as_the_web() {
        let users = vec![serde_json::json!({"id": "u1", "username": "kyle"}), serde_json::json!({"id": "u2", "username": "kim"})];
        let mut f = schedule_form(&users);
        f.field("name").unwrap().value = "Infrastructure".into();
        f.fields.iter_mut().find(|x| x.group == "people").unwrap().picked = vec![false, true];
        assert!(f.check() && (f.ready)(&f));
        let b = f.body();
        assert_eq!((b["name"].as_str(), b["timezone"].as_str()), (Some("Infrastructure"), Some("UTC")));
        assert_eq!((b["layers"][0]["rotation"].as_str(), b["layers"][0]["participants"].clone()), (Some("weekly"), serde_json::json!(["u2"])));
        let x = OnCallSchedule { id: "s1".into(), name: "Infrastructure".into(), ..Default::default() };
        let mut o = override_dialog(&x, &users, true);
        o.field("starts").unwrap().value = "2026-11-26 21:44".into();
        o.field("ends").unwrap().value = "2026-11-27 21:44".into();
        assert!(o.check());
        let b = o.body();
        assert_eq!((b["userId"].as_str(), o.path.as_str()), (Some(""), "/api/oncall/schedules/s1/overrides"));
        assert!(b["starts"].as_str().is_some_and(|t| t.ends_with('Z')));
    }

    #[test]
    fn new_policy_posts_as_the_web() {
        let s = vec![OnCallSchedule { id: "s1".into(), name: "Infrastructure".into(), ..Default::default() }];
        let mut f = policy_form(&s);
        f.field("name").unwrap().value = "Primary".into();
        assert!(f.check() && (f.ready)(&f));
        let b = f.body();
        assert_eq!(b["steps"], serde_json::json!([{"delayMinutes": 10, "targets": [{"kind": "schedule", "id": "s1"}]}]));
        assert_eq!((b["repeats"].as_i64(), b["fallback"].as_str()), (Some(1), Some("admins")));
    }

    #[test]
    fn reads_delays_as_the_web() {
        let rules = serde_json::json!({"high": [{"contactMethodId": "cm2", "delayMinutes": 0}, {"contactMethodId": "cm1", "delayMinutes": 5}], "low": [{"contactMethodId": "cm1", "delayMinutes": 15}]});
        assert_eq!(
            (delay_at(&rules, "high", "cm1"), delay_at(&rules, "low", "cm1"), delay_at(&rules, "high", "cm2"), delay_at(&rules, "low", "cm2")),
            (2, 3, 1, 0)
        );
    }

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
