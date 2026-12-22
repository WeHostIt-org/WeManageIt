//! Schedules (Automation), as the web's page: the Schedules and Timeline
//! switch, then a card for each schedule (what it runs, its cron and
//! timezone, its next run and its missed-run policy) with History, Edit and
//! Enable or Disable; a Flow's Schedule node opens in the Flow. New Schedule
//! and Edit build the cron expression as the web's editor does and preview
//! the next five runs in the schedule's timezone. Delete removes a schedule
//! for good, so it opens the page in the browser.

use std::cell::{Cell, RefCell};

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{row, sec, t, Cx};
use crate::TableCell;

/// Lucide's calendar-clock, before a schedule's name.
const CLOCK: &str =
    "M21 7.5V6a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h3.5 M16 2v4 M8 2v4 M3 10h5 M17.5 17.5L16 16.3V14 M16 10a6 6 0 1 0 0 12a6 6 0 1 0 0-12z";

/// The timeline's windows: hours before and after now.
const HOURS: [(i64, &str); 3] = [(24, "24 hours"), (72, "3 days"), (168, "7 days")];
const WEEKDAYS: [&str; 7] = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

thread_local! {
    /// 0: the schedules, 1: the timeline.
    static VIEW: Cell<i32> = const { Cell::new(0) };
    /// The timeline's window (an index into HOURS).
    static WINDOW: Cell<usize> = const { Cell::new(0) };
    /// The schedule a History dialog is about.
    static ASKED: RefCell<Value> = const { RefCell::new(Value::Null) };
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let ws = super::catalog::workspace_id();
    let scope: Vec<(&str, &str)> = if ws.is_empty() { vec![] } else { vec![("workspace", ws.as_str())] };
    let list = |v: wemanageit::Result<Value>| v.unwrap_or_else(|_| json!([]));
    let procedures = list(client.call("GET", "/api/procedures", &scope, None).await);
    // Flows and Actions only where the edition serves them.
    let flows = if crate::nav::serves_module("flows") { list(client.call("GET", "/api/flows", &scope, None).await) } else { json!([]) };
    let actions = if crate::nav::serves_module("actions") { list(client.call("GET", "/api/actions", &scope, None).await) } else { json!([]) };
    let paused = client.call("GET", "/api/jobs/settings", &[], None).await.map(|v| v["paused"].as_bool() == Some(true)).unwrap_or(false);
    let timeline = if VIEW.with(Cell::get) == 1 {
        let hours = HOURS[WINDOW.with(Cell::get)].0.to_string();
        let mut q = vec![("hours", hours.as_str())];
        q.extend(scope.iter().copied());
        list(client.call("GET", "/api/schedules/timeline", &q, None).await)
    } else {
        Value::Null
    };
    json!({ "procedures": procedures, "flows": flows, "actions": actions, "paused": paused, "timeline": timeline })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    json!({
        "procedures": d["/procedures"], "flows": d["/flows"], "actions": d["/actions"], "paused": false,
        "timeline": if VIEW.with(Cell::get) == 1 { d["/schedules/timeline"].clone() } else { Value::Null },
    })
}

// ---- Times --------------------------------------------------------------------------

fn zone(name: &str) -> jiff::tz::TimeZone {
    jiff::tz::TimeZone::get(if name.is_empty() { "UTC" } else { name }).unwrap_or(jiff::tz::TimeZone::UTC)
}

/// A time in a timezone as the web's medium date and long time: "Nov 25,
/// 2026, 7:12:46 AM GMT+1" ("UTC" in UTC).
pub(crate) fn zoned(iso: &str, tz: &str) -> String {
    let Ok(ts) = iso.parse::<jiff::Timestamp>() else { return iso.to_string() };
    let z = ts.to_zoned(zone(tz));
    let off = z.offset().seconds();
    let name = if tz.is_empty() || tz == "UTC" {
        "UTC".to_string()
    } else if off == 0 {
        "GMT".to_string()
    } else {
        let (h, m) = (off.abs() / 3600, off.abs() % 3600 / 60);
        format!("GMT{}{h}{}", if off < 0 { "-" } else { "+" }, if m > 0 { format!(":{m:02}") } else { String::new() })
    };
    format!("{} {name}", z.strftime("%b %-d, %Y, %-I:%M:%S %p"))
}

/// A time in the shown zone (the person's date and time settings, else this
/// computer's), by a strftime pattern. The web's toLocaleString,
/// toLocaleDateString and toLocaleTimeString patterns go through the one
/// formatter (crate::datetime), so they follow the date format and clock.
pub(crate) fn local(iso: &str, pattern: &str) -> String {
    let Ok(ts) = iso.parse::<jiff::Timestamp>() else { return String::new() };
    let secs = ts.as_second();
    match pattern {
        "%-m/%-d/%Y, %-I:%M:%S %p" => crate::datetime::datetime(secs),
        "%-m/%-d/%Y" => crate::datetime::date(secs),
        "%-I:%M:%S %p" => crate::datetime::parts(secs).1,
        _ => ts.to_zoned(crate::datetime::zone()).strftime(pattern).to_string(),
    }
}

/// A cron field's allowed values, lo..=hi, or None when it does not parse.
fn cron_field(spec: &str, lo: u32, hi: u32, week: bool) -> Option<Vec<bool>> {
    let mut on = vec![false; hi as usize + 1];
    for part in spec.split(',') {
        let (range, step) = match part.split_once('/') {
            Some((r, n)) => (r, n.parse::<u32>().ok().filter(|n| *n > 0)?),
            None => (part, 1),
        };
        let (a, b) = if range == "*" {
            (lo, hi)
        } else if let Some((a, b)) = range.split_once('-') {
            (a.parse().ok()?, b.parse().ok()?)
        } else {
            let a: u32 = range.parse().ok()?;
            (a, if part.contains('/') { hi } else { a })
        };
        let top = if week { 7 } else { hi };
        if a < lo || b > top || a > b {
            return None;
        }
        let mut v = a;
        while v <= b {
            on[if week && v == 7 { 0 } else { v as usize }] = true;
            v += step;
        }
    }
    Some(on)
}

/// The next `n` times a cron expression runs after `from`, in a timezone,
/// as Core reads it: when both the day of month and the day of week are
/// limited, either one matches.
pub(crate) fn next_runs(expr: &str, tz: &str, from: jiff::Timestamp, n: usize) -> Result<Vec<String>, String> {
    let f: Vec<&str> = expr.split_whitespace().collect();
    let bad = || "Enter five cron fields: minute, hour, day of month, month and day of week.".to_string();
    if f.len() != 5 {
        return Err(bad());
    }
    let minutes = cron_field(f[0], 0, 59, false).ok_or_else(bad)?;
    let hours = cron_field(f[1], 0, 23, false).ok_or_else(bad)?;
    let doms = cron_field(f[2], 1, 31, false).ok_or_else(bad)?;
    let months = cron_field(f[3], 1, 12, false).ok_or_else(bad)?;
    let dows = cron_field(f[4], 0, 6, true).ok_or_else(bad)?;
    let (any_dom, any_dow) = (f[2] == "*", f[4] == "*");
    let tz = zone(tz);
    let mut day = from.to_zoned(tz.clone()).date();
    let mut out = vec![];
    for _ in 0..(366 * 5) {
        let dom = doms[day.day() as usize];
        let dow = dows[day.weekday().to_sunday_zero_offset() as usize];
        let fits = match (any_dom, any_dow) {
            (true, true) => true,
            (false, true) => dom,
            (true, false) => dow,
            (false, false) => dom || dow,
        };
        if months[day.month() as usize] && fits {
            for h in (0..24).filter(|h| hours[*h as usize]) {
                for m in (0..60).filter(|m| minutes[*m as usize]) {
                    let Ok(z) = day.at(h, m, 0, 0).to_zoned(tz.clone()) else { continue };
                    let ts = z.timestamp();
                    if ts > from {
                        out.push(ts.to_string());
                        if out.len() == n {
                            return Ok(out);
                        }
                    }
                }
            }
        }
        day = day.tomorrow().map_err(|_| bad())?;
    }
    Ok(out)
}

// ---- The cron builder (the web's toCron and fromCron) -------------------------------

#[derive(Clone, Debug, PartialEq)]
struct Builder {
    frequency: String,
    every: u32,
    minute: u32,
    time: String,
    days: Vec<u32>,
    day: u32,
}

impl Default for Builder {
    fn default() -> Self {
        Builder { frequency: "custom".into(), every: 15, minute: 0, time: "02:00".into(), days: vec![1], day: 1 }
    }
}

fn to_cron(b: &Builder) -> String {
    let (h, m) = b.time.split_once(':').map(|(h, m)| (h.parse::<u32>().unwrap_or(0), m.parse::<u32>().unwrap_or(0))).unwrap_or((0, 0));
    match b.frequency.as_str() {
        "minutes" => format!("*/{} * * * *", b.every.clamp(1, 59)),
        "hourly" => format!("{} * * * *", b.minute),
        "daily" => format!("{m} {h} * * *"),
        "weekly" => {
            let mut d = if b.days.is_empty() { vec![1] } else { b.days.clone() };
            d.sort_unstable();
            format!("{m} {h} * * {}", d.iter().map(u32::to_string).collect::<Vec<_>>().join(","))
        }
        "monthly" => format!("{m} {h} {} * *", b.day),
        _ => String::new(),
    }
}

fn from_cron(expr: &str) -> Builder {
    let base = Builder::default();
    let f: Vec<&str> = expr.split_whitespace().collect();
    if f.len() != 5 {
        return base;
    }
    let num = |x: &str| !x.is_empty() && x.chars().all(|c| c.is_ascii_digit());
    let time = |h: &str, m: &str| format!("{h:0>2}:{m:0>2}");
    let (mi, ho, dom, mon, dow) = (f[0], f[1], f[2], f[3], f[4]);
    if let Some(n) = mi.strip_prefix("*/").filter(|n| num(n)) {
        if ho == "*" && dom == "*" && mon == "*" && dow == "*" {
            return Builder { frequency: "minutes".into(), every: n.parse().unwrap_or(15), ..base };
        }
    }
    if num(mi) && ho == "*" && dom == "*" && mon == "*" && dow == "*" {
        return Builder { frequency: "hourly".into(), minute: mi.parse().unwrap_or(0), ..base };
    }
    if num(mi) && num(ho) && mon == "*" {
        if dom == "*" && dow == "*" {
            return Builder { frequency: "daily".into(), time: time(ho, mi), ..base };
        }
        if dom == "*" && dow.split(',').all(|d| d.len() == 1 && num(d)) {
            return Builder { frequency: "weekly".into(), time: time(ho, mi), days: dow.split(',').filter_map(|d| d.parse().ok()).collect(), ..base };
        }
        if num(dom) && dow == "*" {
            return Builder { frequency: "monthly".into(), time: time(ho, mi), day: dom.parse().unwrap_or(1), ..base };
        }
    }
    base
}

// ---- The page -----------------------------------------------------------------------

/// What a schedule runs: (kind, id, name) of every Procedure, Flow and Action.
fn targets(x: &Value) -> Vec<(&'static str, String, String)> {
    let mut out = vec![];
    for (kind, key) in [("procedure", "procedures"), ("flow", "flows"), ("action", "actions")] {
        for v in arr(&x[key]) {
            out.push((kind, s(&v, "id").into_owned(), s(&v, "name").into_owned()));
        }
    }
    out
}

fn target_of(v: &Value) -> String {
    if !s(v, "flowId").is_empty() {
        format!("flow:{}", s(v, "flowId"))
    } else if !s(v, "actionId").is_empty() {
        format!("action:{}", s(v, "actionId"))
    } else {
        format!("procedure:{}", s(v, "procedureId"))
    }
}

fn label(v: &Value, x: &Value) -> String {
    let id = [s(v, "flowId"), s(v, "actionId"), s(v, "procedureId")].into_iter().find(|i| !i.is_empty()).unwrap_or_default();
    targets(x).into_iter().find(|t| t.1 == id).map(|t| t.2).unwrap_or_else(|| {
        if !s(v, "flowId").is_empty() {
            "Flow".into()
        } else if !s(v, "actionId").is_empty() {
            "Action".into()
        } else {
            "Procedure".into()
        }
    })
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (all, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(SCHEDULES.title.into());
    let mut bands = vec![];
    if x["paused"].as_bool() == Some(true) {
        let mut k = sec("sc-paused", 15, "");
        k.note = "The execution queue is paused. Schedules will apply their missed-run policy when it resumes.".into();
        k.note_tone = 2;
        bands.push(crate::kube::one(k));
    }
    let view = VIEW.with(Cell::get);
    let mut switch = sec("sc-view", 27, "");
    switch.actions = super::model(vec![crate::KAct {
        id: "view".into(),
        options: super::model(vec!["Schedules".into(), "Timeline".into()]),
        chosen: view,
        ..Default::default()
    }]);
    bands.push(crate::kube::one(switch));
    if view == 1 {
        bands.push(crate::kube::one(timeline(&x["timeline"])));
    } else if all.is_empty() {
        let any = !targets(&x).is_empty();
        let mut k = sec("sc-empty", 14, if any { "Give Your Workflows a Timetable" } else { "Create a Procedure, Flow or Action First" });
        k.note = if any {
            "Schedule a Procedure, Flow or Action, choose its timezone and preview when it will run."
        } else {
            "Schedules run saved Procedures, Flows and Actions. Add one, then return here."
        }
        .into();
        bands.push(crate::kube::one(k));
    } else {
        for (i, v) in all.iter().enumerate() {
            bands.push(crate::kube::one(card(i, v, &x)));
        }
    }
    let head = vec![crate::ActionItem { id: "sc-new".into(), label: "New Schedule".into(), primary: true, needs_row: false, danger: false }];
    crate::panels::show(st, "schedules", SCHEDULES.description, head, bands);
}

fn card(i: usize, v: &Value, x: &Value) -> crate::KSec {
    let enabled = v["enabled"].as_bool() == Some(true);
    let once = s(v, "kind") == "once";
    let node = !s(v, "nodeId").is_empty();
    let tz = s(v, "timezone");
    let owner = s(v, "owner");
    let mut name = t(s(v, "name").into_owned());
    name.lead = CLOCK.into();
    name.sub = if node { format!("Flow {} · Owned by the Flow · Runs as {owner}", label(v, x)) } else { format!("{} · Owned by {owner}", label(v, x)) }.into();
    if v["primary"].as_bool() == Some(true) {
        name.sub2 = "star".into();
    }
    let ended = !enabled && s(v, "endsAt").parse::<jiff::Timestamp>().is_ok_and(|e| e < jiff::Timestamp::now());
    let mut heading = vec![name];
    if node {
        heading.push(t("Flow Trigger").tone(17));
    }
    heading.push(
        t(if enabled {
            "Enabled"
        } else if ended {
            "Ended"
        } else if once {
            "Done or disabled"
        } else {
            "Disabled"
        })
        .tone(if enabled { 1 } else { 4 }),
    );
    let failures = v["failures"].as_i64().unwrap_or(0);
    if failures > 0 {
        heading.push(t(format!("{failures} failed in a row")).tone(3));
    }
    let fact = |label: &str, mono: String, words: String| {
        let mut c = t(label.to_string());
        c.sub2 = mono.into();
        c.sub = words.into();
        c
    };
    let when = if once {
        fact("ONCE", String::new(), zoned(&if s(v, "runAt").is_empty() { s(v, "nextRun") } else { s(v, "runAt") }, &tz))
    } else {
        fact("CRON / TIMEZONE", s(v, "expression").into_owned(), format!(" · {tz}"))
    };
    let next = if enabled {
        fact("NEXT RUN", String::new(), zoned(&s(v, "nextRun"), &tz))
    } else {
        fact("STATUS", String::new(), "Disabled — re-enabling starts from now".into())
    };
    let third = if node {
        fact("ENDS", String::new(), if s(v, "endsAt").is_empty() { "No end date".into() } else { zoned(&s(v, "endsAt"), &tz) })
    } else {
        fact(
            "MISSED RUNS",
            String::new(),
            format!(
                "{} · Skip overlaps{}",
                if s(v, "missedPolicy") == "once" { "Catch up once" } else { "Skip" },
                if s(v, "checkActionId").is_empty() { "" } else { " · Checked first" }
            ),
        )
    };
    let mut summary = row(vec![when, next, third]);
    summary.kind = 7;
    // Three equal columns across the card, as the web's schedule-summary.
    summary.pick = 9;
    let mut k = sec(&format!("sc-card-{i}"), 24, "");
    k.foot = true;
    k.rows = super::model(vec![row(heading), summary]);
    let mut buttons = vec![crate::kube::act("sc-history", "History", false)];
    if node {
        buttons.push(crate::kube::act("sc-flow", "Open in Flow", false));
    } else {
        buttons.push(crate::kube::act("sc-edit", "Edit", false));
        buttons.push(crate::kube::act("sc-toggle", if enabled { "Disable" } else { "Enable" }, false));
        let mut delete = crate::kube::act("sc-delete", "Delete", false);
        delete.danger = true;
        buttons.push(delete);
    }
    k.buttons = super::model(buttons);
    k
}

fn outcome_tone(o: &Value) -> i32 {
    let (outcome, run) = (s(o, "outcome"), s(o, "runState"));
    if run == "failed" || outcome == "failed" || outcome == "blocked" {
        3
    } else if run == "succeeded" || outcome == "queued" {
        1
    } else if outcome == "checking" {
        2
    } else {
        4
    }
}

/// Past and upcoming runs of every schedule, by day, as the web's timeline.
fn timeline(list: &Value) -> crate::KSec {
    let zone = crate::datetime::zone_name(&crate::datetime::effective().0);
    let mut k = sec("sc-timeline", 28, &format!("Hours before and after now · Times shown in {zone}"));
    k.actions = super::model(vec![crate::KAct {
        id: "hours".into(),
        options: super::model(HOURS.iter().map(|h| slint::SharedString::from(h.1)).collect()),
        chosen: WINDOW.with(Cell::get) as i32,
        ..Default::default()
    }]);
    let entries = arr(list);
    if entries.is_empty() {
        k.note = if list.is_null() { "Loading…" } else { "Nothing ran or is due in this window." }.into();
        return k;
    }
    let mut rows = vec![];
    let mut day = String::new();
    let mut now_shown = false;
    for e in &entries {
        let d = local(&s(e, "at"), "%A, %B %-d");
        if d != day {
            let mut r = row(vec![t(d.clone())]);
            r.kind = 3;
            rows.push(r);
            day = d;
        }
        let upcoming = e["upcoming"].as_bool() == Some(true);
        let badge = if upcoming {
            t("upcoming").tone(4)
        } else {
            let state = [s(e, "runState"), s(e, "jobState"), s(e, "outcome")].into_iter().find(|x| !x.is_empty()).unwrap_or_default();
            t(state.into_owned()).tone(outcome_tone(e))
        };
        let mut target = t(s(e, "target").into_owned());
        if !upcoming {
            target.sub = host_summary(&s(e, "detail")).into();
        }
        let mut r = row(vec![t(local(&s(e, "at"), "%I:%M %p")), t(s(e, "name").into_owned()), target, badge]);
        r.kind = if !upcoming {
            0
        } else if !now_shown {
            now_shown = true;
            2
        } else {
            1
        };
        rows.push(r);
    }
    k.rows = super::model(rows);
    k
}

/// The per-Server summary a Script on Server hosts leaves on its
/// occurrence ("5 Succeeded, 1 Failed, 1 Offline", or "Waiting for
/// Approval"), as the web's hostSummaryOf; other details are not shown.
fn host_summary(detail: &str) -> String {
    const STATUSES: [&str; 9] = ["Succeeded", "Failed", "Offline", "Skipped", "Interrupted", "Cancelled", "Running", "Waiting", "Pending"];
    let first = detail.split("; ").next().unwrap_or_default();
    let counted = || {
        let (num, rest) = first.split_at(first.find(|c: char| !c.is_ascii_digit()).unwrap_or(first.len()));
        !num.is_empty() && rest.strip_prefix(' ').is_some_and(|w| STATUSES.iter().any(|x| w.starts_with(x)))
    };
    if first.starts_with("Waiting for Approval") || first.starts_with("No Servers") || counted() {
        first.to_string()
    } else {
        String::new()
    }
}

// ---- The editor ---------------------------------------------------------------------

fn names(x: &Value, key: &str) -> Vec<(String, String)> {
    let mut o = vec![(String::new(), "None".to_string())];
    o.extend(arr(&x[key]).iter().map(|a| (s(a, "id").into_owned(), s(a, "name").into_owned())));
    o
}

/// New Schedule, or Edit Schedule for `v`.
pub fn schedule_form(v: Option<&Value>, x: &Value) -> Form {
    let blank = json!({});
    let v = v.unwrap_or(&blank);
    let editing = v.get("id").is_some();
    let all = targets(x);
    let mut fields = vec![F::text("name", "Schedule name")
        .value(&s(v, "name"))
        .placeholder("Nightly production refresh")
        .valid(|t| !t.trim().is_empty() && t.chars().count() <= 80, "Enter a name of up to 80 characters.")];
    let options: Vec<(String, String)> = all.iter().map(|(k, id, n)| (format!("{k}:{id}"), n.clone())).collect();
    let mut runs = F::new("_target", "Runs", FK::Select(options))
        .hint("Each run uses the current saved Procedure or Flow, or the deployed Action, with this Schedule's arguments.");
    if editing {
        runs.choose(&target_of(v));
    }
    fields.push(runs);
    let mut kind = F::new("kind", "", FK::Radio(vec![("cron".into(), "Repeating".into()), ("once".into(), "Once".into())]));
    kind.item = 19;
    kind.choose(&s(v, "kind"));
    fields.push(kind);
    let run_at = if s(v, "runAt").is_empty() { (jiff::Timestamp::now() + jiff::SignedDuration::from_hours(1)).to_string() } else { s(v, "runAt").into_owned() };
    fields.push(
        F::text("_runAt", "Run at")
            .hint("Your local time.")
            .value(&local(&run_at, "%Y-%m-%dT%H:%M"))
            .valid(|t| t.parse::<jiff::civil::DateTime>().is_ok(), "Enter a date and time such as 2026-12-24T21:30."),
    );
    let expr = if s(v, "expression").is_empty() { "0 2 * * *".to_string() } else { s(v, "expression").into_owned() };
    let b = from_cron(&expr);
    let mut freq = F::new(
        "_freq",
        "Frequency",
        FK::Select(
            [
                ("minutes", "Every few minutes"),
                ("hourly", "Every hour"),
                ("daily", "Every day"),
                ("weekly", "Every week"),
                ("monthly", "Every month"),
                ("custom", "Custom cron"),
            ]
            .iter()
            .map(|(a, b)| (a.to_string(), b.to_string()))
            .collect(),
        ),
    )
    .half();
    freq.choose(&b.frequency);
    fields.push(freq);
    fields.push(
        F::new("_every", "Every (minutes)", FK::Number)
            .half()
            .value(&b.every.to_string())
            .valid(|t| t.parse::<u32>().is_ok_and(|n| (1..=59).contains(&n)), "Enter 1 to 59."),
    );
    fields.push(
        F::new("_minute", "At minute", FK::Number).half().value(&b.minute.to_string()).valid(|t| t.parse::<u32>().is_ok_and(|n| n <= 59), "Enter 0 to 59."),
    );
    fields.push(F::text("_time", "At time").half().value(&b.time).valid(super::gitops::hhmm, "Enter a time such as 02:00."));
    fields.push(
        F::new("_day", "On day", FK::Number)
            .half()
            .value(&b.day.to_string())
            .valid(|t| t.parse::<u32>().is_ok_and(|n| (1..=31).contains(&n)), "Enter 1 to 31."),
    );
    let mut days = F::new("_days", "", FK::Checks(WEEKDAYS.iter().enumerate().map(|(i, d)| (i.to_string(), d.to_string())).collect()));
    days.across = true;
    days.picked = (0..7).map(|i| b.days.contains(&i)).collect();
    fields.push(days);
    let mut expression = F::text("expression", "Cron expression")
        .hint("Minute · hour · day of month · month · day of week. Example: 0 2 * * * runs daily at 02:00.")
        .value(&expr)
        .valid(|t| !t.trim().is_empty() && t.len() <= 128, "Enter a cron expression.");
    expression.about = expr.clone();
    fields.push(expression);
    let tz = if s(v, "timezone").is_empty() { crate::datetime::zone().iana_name().unwrap_or("UTC").to_string() } else { s(v, "timezone").into_owned() };
    fields.push(
        F::text("timezone", "Timezone")
            .hint("IANA name, such as America/Toronto, Europe/London or UTC.")
            .value(&tz)
            .valid(|t| jiff::tz::TimeZone::get(t.trim()).is_ok(), "Enter an IANA timezone name."),
    );
    let mut preview = F::new("", "Next Five Occurrences", FK::Note);
    preview.item = 18;
    preview.group = "preview";
    fields.push(preview);
    let mut args_head = F::new("", "Arguments", FK::Note);
    args_head.item = 2;
    args_head.group = "args";
    fields.push(args_head);
    let mut args = F::new("_args", "Arguments (JSON)", FK::Multi)
        .value(&serde_json::to_string_pretty(&if v["args"].is_object() { v["args"].clone() } else { json!({}) }).unwrap_or_else(|_| "{}".into()));
    args.mono = true;
    args.rows = 5;
    args.valid = Some((|t| serde_json::from_str::<Value>(t).is_ok_and(|v| v.is_object()), "Enter a JSON object."));
    fields.push(args);
    let mut primary = F::new("primary", "Primary Schedule of this Action", FK::Check);
    primary.on = v["primary"].as_bool() == Some(true);
    fields.push(primary);
    let mut missed = F::new(
        "missedPolicy",
        "After downtime or queue pause",
        FK::Select(vec![("skip".into(), "Skip missed runs".into()), ("once".into(), "Run once to catch up".into())]),
    );
    missed.choose(&s(v, "missedPolicy"));
    fields.push(missed);
    let mut note = F::new("", "", FK::Note)
        .hint("Runs less than one minute late are accepted. Catch-up combines missed runs into one. An active run causes the overlapping run to be skipped.");
    note.item = 6;
    fields.push(note);
    let open = [s(v, "checkActionId"), s(v, "errorHandlerId"), s(v, "recoveryHandlerId")].iter().any(|x| !x.is_empty());
    let mut toggle = F::line("", &[("Checks and Handlers", if open { 25 } else { 24 })]);
    toggle.group = "toggle";
    toggle.about = if open { "open".into() } else { String::new() };
    fields.push(toggle);
    for (key, label, hint, value) in [
        (
            "checkActionId",
            "Check before running",
            "An Action that receives state, scheduledFor and schedule. false skips the run; a list (or {items, state}) starts one run per new item with the item's fields as arguments, and its state comes back next time.",
            s(v, "checkActionId"),
        ),
        ("errorHandlerId", "On failure", "Receives error, failures, schedule, scheduledFor and jobs after a failed occurrence.", s(v, "errorHandlerId")),
        ("recoveryHandlerId", "On recovery", "Receives failures, schedule and scheduledFor after the first success that follows failures.", s(v, "recoveryHandlerId")),
    ] {
        let mut a = F::new(key, label, FK::Select(names(x, "actions"))).hint(hint);
        a.choose(&value);
        a.group = "handler";
        fields.push(a);
    }
    let mut status = F::new("_enabled", "Schedule status", FK::Select(vec![("enabled".into(), "Enabled".into()), ("disabled".into(), "Disabled".into())]));
    status.choose(if v["enabled"].as_bool() == Some(false) { "disabled" } else { "enabled" });
    fields.push(status);
    let mut owner = F::new("", "", FK::Note).hint("Saving starts a fresh schedule from now and makes you its execution owner. Already queued jobs continue.");
    owner.item = 6;
    fields.push(owner);
    let (method, path) =
        if editing { ("PUT", format!("/api/schedules/{}", crate::search::encode(&s(v, "id")))) } else { ("POST", "/api/schedules".to_string()) };
    let mut f = Form::new("sc-form", if editing { "Edit Schedule" } else { "New Schedule" }, method, path, fields);
    f.wide = true;
    f.submit = "Save Schedule".into();
    f.base = json!({ "version": v["version"].as_i64().unwrap_or(0) });
    f.adjust = adjust;
    f.press = |f, i, _| {
        if f.fields[i].group == "toggle" {
            let open = f.fields[i].about.is_empty();
            f.fields[i].about = if open { "open".into() } else { String::new() };
            if let Some(tone) = f.fields[i].table_tones.first_mut() {
                *tone = if open { 25 } else { 24 };
            }
        }
    };
    f.ready = |f| f.fields.iter().any(|x| x.group == "preview" && x.tag == "ok");
    f.shape = shape;
    f.done = "Schedule saved.".into();
    f.saved = Some(again);
    adjust(&mut f);
    f
}

fn value(f: &Form, key: &str) -> String {
    f.get(key).map(|x| x.value.trim().to_string()).unwrap_or_default()
}

fn builder_of(f: &Form) -> Builder {
    let n = |k: &str| value(f, k).parse::<u32>().unwrap_or(0);
    Builder {
        frequency: f.get("_freq").map(|x| x.choice().to_string()).unwrap_or_default(),
        every: n("_every"),
        minute: n("_minute"),
        time: value(f, "_time"),
        days: f.get("_days").map(|x| x.picked.iter().enumerate().filter(|(_, p)| **p).map(|(i, _)| i as u32).collect()).unwrap_or_default(),
        day: n("_day"),
    }
}

/// Keeps the builder and the expression in step (whichever changed), shows
/// the fields for the choices made and previews the next runs.
fn adjust(f: &mut Form) {
    let once = f.get("kind").is_some_and(|x| x.choice() == "once");
    let target = f.get("_target").map(|x| x.choice().to_string()).unwrap_or_default();
    let kind = target.split(':').next().unwrap_or_default().to_string();
    let typed = value(f, "expression");
    let builder = builder_of(f);
    let signature = format!("{builder:?}");
    let expr_before = f.get("expression").map(|x| x.about.clone()).unwrap_or_default();
    let builder_before = f.get("_freq").map(|x| x.about.clone()).unwrap_or_default();
    if typed != expr_before {
        // The expression was typed: the builder reads it back.
        let b = from_cron(&typed);
        if let Some(x) = f.field("_freq") {
            x.choose(&b.frequency);
        }
        for (k, v) in [("_every", b.every.to_string()), ("_minute", b.minute.to_string()), ("_time", b.time.clone()), ("_day", b.day.to_string())] {
            if let Some(x) = f.field(k) {
                x.value = v;
            }
        }
        if let Some(x) = f.field("_days") {
            x.picked = (0..7).map(|i| b.days.contains(&i)).collect();
        }
    } else if signature != builder_before && builder.frequency != "custom" {
        let cron = to_cron(&builder);
        if let Some(x) = f.field("expression") {
            x.value = cron;
        }
    }
    let expression = value(f, "expression");
    let builder = builder_of(f);
    if let Some(x) = f.field("expression") {
        x.about = expression.clone();
    }
    if let Some(x) = f.field("_freq") {
        x.about = format!("{builder:?}");
    }
    let freq = builder.frequency.clone();
    for (key, shown) in [
        ("_runAt", once),
        ("_freq", !once),
        ("_every", !once && freq == "minutes"),
        ("_minute", !once && freq == "hourly"),
        ("_time", !once && ["daily", "weekly", "monthly"].contains(&freq.as_str())),
        ("_day", !once && freq == "monthly"),
        ("_days", !once && freq == "weekly"),
        ("expression", !once),
        ("_args", kind != "procedure"),
        ("primary", kind != "procedure"),
    ] {
        if let Some(x) = f.field(key) {
            x.hidden = !shown;
        }
    }
    // The other half of Frequency's row when nothing goes beside it.
    if let Some(x) = f.field("_freq") {
        x.ends_row = freq == "custom" || freq == "weekly";
    }
    if let Some(x) = f.field("primary") {
        x.label = format!("Primary Schedule of this {}", if kind == "flow" { "Flow" } else { "Action" });
    }
    let open = f.fields.iter().any(|x| x.group == "toggle" && !x.about.is_empty());
    for x in f.fields.iter_mut() {
        if x.group == "args" {
            x.hidden = kind == "procedure";
        }
        if x.group == "handler" {
            x.hidden = !open || (x.key == "checkActionId" && kind == "procedure");
        }
    }
    let tz = value(f, "timezone");
    let preview: Result<Vec<String>, String> = if once {
        value(f, "_runAt")
            .parse::<jiff::civil::DateTime>()
            .ok()
            .and_then(|d| d.to_zoned(crate::datetime::zone()).ok())
            .map(|z| vec![z.timestamp().to_string()])
            .ok_or_else(|| "Enter a date and time such as 2026-12-24T21:30.".to_string())
    } else if jiff::tz::TimeZone::get(&tz).is_err() {
        Err(format!("Unknown timezone {tz:?}."))
    } else {
        next_runs(&expression, &tz, jiff::Timestamp::now(), 5)
    };
    if let Some(p) = f.fields.iter_mut().find(|x| x.group == "preview") {
        p.label = if once { "Runs Once" } else { "Next Five Occurrences" }.into();
        p.about = if once { String::new() } else { "Local times skipped by daylight saving do not run. Repeated local times can run twice.".into() };
        match preview {
            Ok(list) if !list.is_empty() => {
                p.hint = list.iter().enumerate().map(|(i, at)| format!("{}. {}", i + 1, zoned(at, &tz))).collect::<Vec<_>>().join("\n");
                p.tag = "ok".into();
            }
            Ok(_) => {
                p.hint = "It never runs.".into();
                p.tag = String::new();
            }
            Err(e) => {
                p.hint = e;
                p.tag = String::new();
            }
        }
    }
}

/// The body the web sends.
fn shape(f: &Form, body: &mut Value) {
    let target = f.get("_target").map(|x| x.choice().to_string()).unwrap_or_default();
    let (kind, id) = target.split_once(':').unwrap_or(("procedure", ""));
    let once = f.get("kind").is_some_and(|x| x.choice() == "once");
    let pick = |k: &str| f.get(k).map(|x| x.choice().to_string()).unwrap_or_default();
    let run_at = if once {
        value(f, "_runAt")
            .parse::<jiff::civil::DateTime>()
            .ok()
            .and_then(|d| d.to_zoned(crate::datetime::zone()).ok())
            .map(|z| json!(z.timestamp().to_string()))
            .unwrap_or(Value::Null)
    } else {
        Value::Null
    };
    let args: Value = serde_json::from_str(&value(f, "_args")).unwrap_or_else(|_| json!({}));
    *body = json!({
        "name": value(f, "name"),
        "procedureId": if kind == "procedure" { id } else { "" },
        "flowId": if kind == "flow" { id } else { "" },
        "actionId": if kind == "action" { id } else { "" },
        "kind": if once { "once" } else { "cron" },
        "expression": if once { String::new() } else { value(f, "expression") },
        "timezone": value(f, "timezone"),
        "runAt": run_at,
        "missedPolicy": pick("missedPolicy"),
        "enabled": pick("_enabled") == "enabled",
        "args": if kind == "procedure" { json!({}) } else { args },
        "primary": kind != "procedure" && f.get("primary").is_some_and(|x| x.on),
        "checkActionId": if kind == "procedure" { String::new() } else { pick("checkActionId") },
        "errorHandlerId": pick("errorHandlerId"),
        "recoveryHandlerId": pick("recoveryHandlerId"),
        "version": body["version"].as_i64().unwrap_or(0),
    });
}

/// A schedule's latest occurrences with their runs, checks and handlers.
fn history_form(v: &Value, list: &Value) -> Form {
    ASKED.with(|a| *a.borrow_mut() = v.clone());
    let tz = s(v, "timezone");
    let mut intro = F::new("", "", FK::Note).hint(&format!("Latest 100 occurrences. Times shown in {tz}."));
    intro.item = 6;
    let mut fields = vec![intro];
    let all = arr(list);
    if all.is_empty() {
        let mut none = F::new("", "", FK::Note).hint("No occurrences recorded yet.");
        none.item = 13;
        fields.push(none);
    }
    for o in &all {
        let mut r = F::new("", &zoned(&s(o, "due"), &tz), FK::Note).hint(&s(o, "detail"));
        r.item = 1;
        let state = [s(o, "runState"), s(o, "jobState"), s(o, "outcome")].into_iter().find(|x| !x.is_empty()).unwrap_or_default();
        r.chips = vec![(state.into_owned(), outcome_tone(o))];
        // Each button's execution, in order.
        let mut jobs: Vec<(String, String)> = vec![];
        if !s(o, "checkJobId").is_empty() {
            jobs.push(("View Check".into(), s(o, "checkJobId").into_owned()));
        }
        let runs: Vec<String> = if !arr(&o["jobs"]).is_empty() {
            arr(&o["jobs"]).iter().filter_map(Value::as_str).map(String::from).collect()
        } else if !s(o, "jobId").is_empty() {
            vec![s(o, "jobId").into_owned()]
        } else {
            vec![]
        };
        let many = runs.len() > 1;
        for (n, j) in runs.into_iter().enumerate() {
            jobs.push((if many { format!("View Execution {}", n + 1) } else { "View Execution".into() }, j));
        }
        if !s(o, "handlerJobId").is_empty() {
            jobs.push(("View Handler".into(), s(o, "handlerJobId").into_owned()));
        }
        jobs.truncate(2);
        if let Some((l, _)) = jobs.first() {
            r.button = l.clone();
        }
        if let Some((l, _)) = jobs.get(1) {
            r.button2 = l.clone();
        }
        r.notes = jobs.into_iter().map(|j| j.1).collect();
        fields.push(r);
    }
    let mut f = Form::new("sc-history", &format!("{} · History", s(v, "name")), "GET", String::new(), fields);
    f.wide = true;
    f.submit = String::new();
    f.cancel = String::new();
    f.act = Some(|app, i, which| {
        let job = app.form.borrow().as_ref().and_then(|f| f.fields.get(i).and_then(|x| x.notes.get(which).cloned()));
        if let Some(j) = job {
            app.close_form();
            app.show_job_id(j);
        }
    });
    f
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "sc-new" {
        return false;
    }
    if let Some((_, x)) = page_data(app) {
        if targets(&x).is_empty() {
            app.summary("Create a Procedure, Flow or Action first.");
        } else {
            app.open_form(schedule_form(None, &x));
        }
    }
    true
}

pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    match (sid, id) {
        ("sc-view", "view") => VIEW.with(|v| v.set(i.clamp(0, 1))),
        ("sc-timeline", "hours") => WINDOW.with(|w| w.set((i.max(0) as usize).min(HOURS.len() - 1))),
        _ => return,
    }
    again(app);
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, _row: i32, _item: i32) {
    let Some((all, x)) = page_data(app) else { return };
    let Some(v) = sid.strip_prefix("sc-card-").and_then(|i| i.parse::<usize>().ok()).and_then(|i| all.get(i)) else { return };
    let path = format!("/api/schedules/{}", crate::search::encode(&s(v, "id")));
    match id {
        "sc-edit" => app.open_form(schedule_form(Some(v), &x)),
        "sc-history" => {
            ASKED.with(|a| *a.borrow_mut() = v.clone());
            super::vulnerabilities::call(app, "GET", format!("{path}/history"), None, |app, list| {
                let v = ASKED.with(|a| a.borrow().clone());
                app.open_form(history_form(&v, list));
            });
        }
        // Enable or Disable sends the whole schedule back, as the web's.
        "sc-toggle" => {
            let mut body = json!({});
            for k in [
                "name",
                "procedureId",
                "flowId",
                "actionId",
                "kind",
                "expression",
                "timezone",
                "runAt",
                "missedPolicy",
                "args",
                "primary",
                "checkActionId",
                "errorHandlerId",
                "recoveryHandlerId",
                "version",
            ] {
                body[k] = v[k].clone();
            }
            body["enabled"] = json!(v["enabled"].as_bool() != Some(true));
            super::vulnerabilities::call(app, "PUT", path, Some(body), |app, _| again(app));
        }
        "sc-flow" => app.open_browser(&format!("/#Flows?flow={}", crate::search::encode(&s(v, "flowId")))),
        // Deleting a schedule is for good: in the browser.
        "sc-delete" => app.open_browser(SCHEDULES.web),
        _ => {}
    }
}

/// The demo's dialogs: new, edit (the first), edit2 (the primary Action
/// schedule), once and history.
pub fn demo_form(id: &str) -> Option<Form> {
    let d = demo_data();
    let x = demo_extra();
    let all = arr(&d["/schedules"]);
    match id {
        "new" => Some(schedule_form(None, &x)),
        "edit" => Some(schedule_form(all.first(), &x)),
        "edit2" => Some(schedule_form(all.get(1), &x)),
        "once" => Some(schedule_form(all.get(3), &x)),
        "history" => Some(history_form(&all[0], &d["/schedules/sc1/history"])),
        _ => None,
    }
}

/// The demo's timeline view.
pub fn demo_view(timeline: bool) {
    VIEW.with(|v| v.set(i32::from(timeline)));
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static SCHEDULES: Spec = Spec {
    slug: "schedules",
    crumb: "Automation › Schedules",
    title: "Schedules",
    description: "Run your Procedures, Flows and Actions on a timetable or once, with checks and failure handlers.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/schedules",
        query: &[("workspace", "{workspace}")],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Schedule", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No schedules in this workspace.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/schedules"]]),
    }],
    web: "/#Schedules",
    live: "api:/schedules",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_builder_writes_cron_as_the_web() {
        let b = Builder { frequency: "weekly".into(), time: "07:30".into(), days: vec![5, 1], ..Builder::default() };
        assert_eq!(to_cron(&b), "30 7 * * 1,5");
        assert_eq!(from_cron("30 7 * * 1,5"), Builder { frequency: "weekly".into(), time: "07:30".into(), days: vec![1, 5], ..Builder::default() });
        assert_eq!(from_cron("*/10 * * * *").frequency, "minutes");
        assert_eq!(from_cron("15 * * * *").minute, 15);
        assert_eq!(from_cron("0 2 1 * *").frequency, "monthly");
        assert_eq!(from_cron("0 2 * 1 *").frequency, "custom");
    }

    #[test]
    fn next_runs_follow_the_timezone() {
        let from: jiff::Timestamp = "2026-11-24T12:00:00Z".parse().unwrap();
        let runs = next_runs("0 2 * * *", "Europe/Berlin", from, 3).unwrap();
        assert_eq!(runs, ["2026-11-25T01:00:00Z", "2026-11-26T01:00:00Z", "2026-11-27T01:00:00Z"]);
        assert_eq!(zoned(&runs[0], "Europe/Berlin"), "Nov 25, 2026, 2:00:00 AM GMT+1");
        assert_eq!(zoned(&runs[0], "UTC"), "Nov 25, 2026, 1:00:00 AM UTC");
        assert!(next_runs("0 2 * *", "UTC", from, 1).is_err());
        let weekdays = next_runs("0 8 * * 1-5", "UTC", from, 4).unwrap();
        assert_eq!(weekdays.last().unwrap(), "2026-11-30T08:00:00Z");
    }

    #[test]
    fn the_editor_sends_the_web_body() {
        let d = demo_data();
        let f = schedule_form(arr(&d["/schedules"]).get(1), &demo_extra());
        let body = f.body();
        assert_eq!(body["actionId"], "a2");
        assert_eq!(body["procedureId"], "");
        assert_eq!(body["expression"], "15 * * * *");
        assert_eq!(body["primary"], true);
        assert_eq!(body["checkActionId"], "a1");
        assert_eq!(body["enabled"], true);
        assert_eq!(body["version"], 7);
        assert!(body.get("_freq").is_none());
        assert!((f.ready)(&f));
    }
}
