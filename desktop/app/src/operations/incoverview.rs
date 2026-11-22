//! Incidents Overview and Incident Settings (Incidents): what is open now,
//! who is on call, and how incidents are grouped, reopened and kept.

use serde_json::{json, Value};

use super::catalog::{facts, joined, list, n, s, stat, tag_cell, time, Items, Side, Spec, Tab};
use super::incidentrules::severity;
use crate::rows::{cell, or_dash, title_case};
use crate::{Stat, TableCell};

fn open_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let sev = n(v, "severity");
    let mut s_cell = cell(severity(sev), "", 0);
    s_cell.tone = match sev {
        1 => 3,
        2 => 2,
        _ => 0,
    };
    let suppressed = s(v, "suppressed");
    vec![
        cell(format!("INC-{}", n(v, "number")), "", 0),
        cell(s(v, "title").into_owned(), if suppressed.is_empty() { String::new() } else { format!("Suppressed ({suppressed})") }, 0),
        s_cell,
        tag_cell(&s(v, "state"), ""),
        cell(or_dash(&s(v, "commander")).to_string(), "", 0),
        cell(time(v, "triggeredAt", now, ""), format!("{} signals", n(v, "signalCount")), 0),
    ]
}

fn open_side(v: &Value, now: i64) -> Side {
    facts(
        &format!("INC-{} {}", n(v, "number"), s(v, "title")),
        &[
            ("Severity", severity(n(v, "severity"))),
            ("State", title_case(&s(v, "state"))),
            ("Commander", s(v, "commander").into_owned()),
            ("Opened", time(v, "triggeredAt", now, "")),
            ("Signals", n(v, "signalCount").to_string()),
        ],
        "Open the Incidents page to acknowledge, update and resolve it.".into(),
    )
}

fn open_stats(items: &[Value]) -> Vec<Stat> {
    let sev = |l: i64| items.iter().filter(|v| n(v, "severity") == l).count();
    let waiting = items.iter().filter(|v| s(v, "state") == "triggered").count();
    vec![
        stat("Open", items.len(), "", 0),
        stat("Critical", sev(1), "", if sev(1) > 0 { 3 } else { 0 }),
        stat("High", sev(2), "", if sev(2) > 0 { 2 } else { 0 }),
        stat("Not Acknowledged", waiting, "", if waiting > 0 { 2 } else { 0 }),
    ]
}

/// The page's other answers: the schedules, the last 30 days' report and,
/// for administrators, the incident rules.
pub async fn extra(client: &wemanageit::Client, admin: bool) -> Value {
    let schedules = client.call("GET", "/api/oncall/schedules", &[], None).await.unwrap_or(Value::Null);
    let report = client.call("GET", "/api/incidents/reports", &[], None).await.unwrap_or(Value::Null);
    let rules = if admin { client.call("GET", "/api/incident-rules", &[], None).await.unwrap_or(Value::Null) } else { Value::Null };
    json!({"schedules": schedules, "report": report, "rules": rules})
}

/// The web harness's schedule and report, for the demo.
pub fn demo_extra() -> Value {
    let until = crate::operations::oncall::stamp(super::now() + 86400 * 3);
    json!({
        "schedules": [{"id": "s1", "name": "Infrastructure", "team": "Ops", "onCall": {"id": "u2", "name": "kim", "until": until}}],
        "report": {"total": {"count": 17, "mtta": 240, "medianTta": 168, "mttr": 5100, "medianTtr": 4080, "ackWithin5Minutes": 0.8}},
        "rules": null
    })
}

/// The web's duration: "4 min", "1.5 h".
fn duration(x: f64) -> String {
    if x == 0.0 {
        "—".into()
    } else if x < 90.0 {
        format!("{} s", x.round())
    } else if x < 5400.0 {
        format!("{} min", (x / 60.0).round())
    } else if x < 172_800.0 {
        format!("{:.1} h", x / 3600.0)
    } else {
        format!("{:.1} days", x / 86400.0)
    }
}

/// "11/25/2026, 12:44:14 AM": the web's toLocaleString (en-US, local).
pub(crate) fn us_long(t: &str) -> String {
    let Some(x) = crate::operations::secs(t) else { return t.to_string() };
    let s = crate::operations::oncall::stamp(x + wmi_desktop_platform::utc_offset_minutes() as i64 * 60);
    let (y, m, d) = (&s[0..4], s[5..7].parse::<u32>().unwrap_or(1), s[8..10].parse::<u32>().unwrap_or(1));
    let h = s[11..13].parse::<u32>().unwrap_or(0);
    let (h12, ap) = (if h % 12 == 0 { 12 } else { h % 12 }, if h < 12 { "AM" } else { "PM" });
    format!("{m}/{d}/{y}, {h12}:{}:{} {ap}", &s[14..16], &s[17..19])
}

/// The page as the web's: the verdict, Turn Incidents On when no rule is
/// on, the last 30 days' figures, Open Incidents and On Call Now.
pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{one, row, sec, t, Cx};
    let open: Vec<wmi_desktop_core::ops::Incident> = p.items.iter().filter_map(|v| serde_json::from_value(v.clone()).ok()).collect();
    let extra = p.chart.clone().unwrap_or(Value::Null);
    let sev1 = open.iter().filter(|x| x.severity == 1).count();
    let meta = if open.is_empty() {
        "No open incidents".to_string()
    } else {
        format!("{} open{}", open.len(), if sev1 > 0 { format!(", {sev1} SEV1") } else { String::new() })
    };
    let mut bands = vec![];
    let rules = list(&extra, "rules");
    if extra["rules"].is_array() && !rules.iter().any(|r| r["enabled"].as_bool() == Some(true)) && rules.iter().any(|r| s(r, "builtin") == "critical-alerts") {
        let mut on = sec("io-turn-on", 14, "Turn Incidents On");
        on.note = "No incident rule is on, so alerts do not open incidents yet. The built-in rule opens a SEV2 incident for every critical alert. It pages nobody until you give it an escalation policy, and Alerters keep notifying as before.".into();
        on.buttons = super::model(vec![crate::kube::act("io-turn-on", "Turn On", true)]);
        bands.push(one(on));
    }
    let total = &extra["report"]["total"];
    if total.is_object() {
        let f = |k: &str| total[k].as_f64().unwrap_or(0.0);
        let stat = |label: &str, value: String, detail: String| crate::Stat { label: label.into(), value: value.into(), detail: detail.into(), tone: 0 };
        let mut strip = sec("io-strip", 6, "");
        strip.stats = super::model(vec![
            stat("Incidents", n(total, "count").to_string(), String::new()),
            stat("MTTA", duration(f("mtta")), format!("median {}", duration(f("medianTta")))),
            stat("MTTR", duration(f("mttr")), format!("median {}", duration(f("medianTtr")))),
            stat("Acknowledged within 5 min", format!("{}%", (f("ackWithin5Minutes") * 100.0).round()), String::new()),
        ]);
        bands.push(one(strip));
    }
    let mut table = super::incidents::incident_table("io-open", "Open Incidents", &open, super::now());
    table.meta = open.len().to_string().into();
    if open.is_empty() {
        table = sec("io-open", 2, "Open Incidents");
        table.meta = "0".into();
        let mut r = row(vec![t("No open incidents").tone(1)]);
        r.kind = 23;
        table.rows = super::model(vec![r]);
    }
    bands.push(one(table));
    let schedules = list(&extra, "schedules");
    let mut oncall = sec("io-oncall", 2, "On Call Now");
    let rows: Vec<_> = if schedules.is_empty() {
        let mut r = row(vec![t("No schedules yet. Add one under On-call.")]);
        r.kind = 24;
        vec![r]
    } else {
        schedules
            .iter()
            .map(|x| {
                let who = &x["onCall"];
                let right = if who.is_object() {
                    let until = s(who, "until");
                    t(s(who, "name").into_owned()).sub(if until.is_empty() { String::new() } else { format!("until {}", us_long(&until)) })
                } else {
                    t("Nobody on call").tone(3)
                };
                let team = s(x, "team");
                let mut r = row(vec![t(s(x, "name").into_owned()).link().sub(if team.is_empty() { String::new() } else { format!(" · {team}") }), right]);
                r.kind = 25;
                r
            })
            .collect()
    };
    oncall.rows = super::model(rows);
    bands.push(one(oncall));
    crate::panels::show(st, "incidents-overview", &meta, vec![], bands);
}

/// A click: an open incident, a schedule (On-Call), or Turn On.
pub fn panel_act(app: &std::rc::Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let page = app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some((p.items.clone(), p.chart.clone().unwrap_or(Value::Null))) } else { None }).flatten();
    let Some((items, extra)) = page else { return };
    match (sid, id) {
        ("io-open", "link") => {
            if let Some(id) = items.get(row.max(0) as usize).map(|v| s(v, "id").into_owned()) {
                app.open_incident(&id);
            }
        }
        ("io-oncall", "link") => app.open_hash("On-call"),
        (_, "io-turn-on") => {
            let rule = list(&extra, "rules").iter().find(|r| s(r, "builtin") == "critical-alerts").cloned();
            if let Some(mut r) = rule {
                let rid = s(&r, "id").into_owned();
                r["enabled"] = json!(true);
                app.request("PUT", wemanageit::path("/api/incident-rules/{id}", &[("id", &rid)]), Some(r), "Incidents turned on.");
            }
        }
        _ => {}
    }
}

pub static INCIDENTS_OVERVIEW: Spec = Spec {
    slug: "incidents-overview",
    crumb: "Incidents › Overview",
    title: "Incidents Overview",
    description: "Open incidents and who is on call now.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/incidents",
        query: &[("state", "open"), ("limit", "100")],
        items: Items::Auto,
        admin: false,
        columns: &[("Incident", 80.0), ("Title", 300.0), ("Severity", 90.0), ("State", 120.0), ("Commander", 120.0), ("Opened", 140.0)],
        cells: open_cells,
        side: open_side,
        detail: None,
        stats: Some(open_stats),
        toolbar: &[],
        acts: &[],
        empty: "No open incidents.",
        body: None,
        chart: None,
        demo: || {
            // The web harness's open incidents.
            let at = |secs: i64| crate::operations::oncall::stamp(super::now() - secs);
            json!([
                {"id": "a", "number": 42, "title": "media-02 is offline", "severity": 1, "state": "triggered", "commander": "", "triggeredAt": at(1260), "signalCount": 3},
                {"id": "b", "number": 41, "title": "Jellyfin answers 502 on the public address", "severity": 2, "state": "acknowledged", "commander": "kim", "triggeredAt": at(3600), "signalCount": 5},
                {"id": "c", "number": 40, "title": "Disk on nas-01 above 90%", "severity": 3, "state": "investigating", "commander": "kyle", "triggeredAt": at(14400), "signalCount": 2}
            ])
        },
    }],
    web: "/#Incidents%20overview",
    live: "api:/incidents",
    hint: "Acknowledge, update and resolve on the Incidents page · overrides on the On-Call page",
};

fn settings_row(mut v: Value) -> Vec<Value> {
    v["id"] = "settings".into();
    vec![v]
}

fn settings_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        cell(format!("{} min", n(v, "groupMinutes")), "", 0),
        cell(format!("{} min", n(v, "reopenMinutes")), "", 0),
        cell(format!("{} h", n(v, "linkHours")), "", 0),
        cell(format!("{} days", n(v, "retentionDays")), "", 0),
    ]
}

fn settings_side(v: &Value, _now: i64) -> Side {
    facts(
        "Incident Settings",
        &[
            ("Group Signals For", format!("{} min", n(v, "groupMinutes"))),
            ("Reopen Within", format!("{} min", n(v, "reopenMinutes"))),
            ("Link Related For", format!("{} h", n(v, "linkHours"))),
            ("Keep Incidents", format!("{} days", n(v, "retentionDays"))),
            ("Audit Details In Timeline", if v["timelineAuditDetails"].as_bool() == Some(true) { "Yes".into() } else { "No".into() }),
            ("Private Hosts", joined(v, "privateHosts")),
        ],
        "Changed in the browser.".into(),
    )
}

thread_local! {
    /// The settings as typed, by key ("" until read).
    static DRAFT: std::cell::RefCell<Option<Value>> = const { std::cell::RefCell::new(None) };
}

const NUMBERS: [(&str, &str); 4] = [
    ("groupMinutes", "Group signals about the same service within (minutes)"),
    ("reopenMinutes", "Reopen instead of opening again within (minutes)"),
    ("linkHours", "Acknowledge links last (hours)"),
    ("retentionDays", "Keep resolved incidents and reviews (days)"),
];

/// The page as the web's form: four numbers, the private hosts and the
/// audit tick, with Save.
pub fn draw_settings(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{row, sec, t, two, Cx};
    let v = DRAFT.with(|d| d.borrow_mut().get_or_insert_with(|| p.items.first().cloned().unwrap_or(Value::Null)).clone());
    let mut rows = vec![];
    for (k, label) in NUMBERS {
        let mut r = row(vec![t(label).sub2(n(&v, k).to_string())]);
        r.kind = 1;
        rows.push(r);
    }
    let hosts: Vec<String> = list(&v, "privateHosts").iter().filter_map(|x| x.as_str().map(String::from)).collect();
    let mut h = row(vec![
        t("Private hosts people may page through").sub2(hosts.join("\n")),
        t("One per line, such as ntfy.internal; others on private addresses are refused"),
    ]);
    h.kind = 3;
    rows.push(h);
    let mut a = row(vec![t("Show audit details on timelines to everyone who can read the incident")]);
    a.kind = 5;
    a.on = v["timelineAuditDetails"].as_bool() == Some(true);
    rows.push(a);
    let mut f = sec("is-form", 16, "");
    f.rows = super::model(rows);
    f.buttons = super::model(vec![crate::kube::act("is-save", "Save", true)]);
    crate::panels::show(st, "incident-settings", "", vec![], vec![two(f, sec("", 99, ""), 0.59)]);
}

pub fn settings_edit(row: i32, text: &str) {
    DRAFT.with(|d| {
        let mut d = d.borrow_mut();
        let Some(v) = d.as_mut() else { return };
        match row {
            0..=3 => v[NUMBERS[row as usize].0] = text.trim().parse::<i64>().map(Value::from).unwrap_or(Value::from(text.trim())),
            4 => v["privateHosts"] = json!(text.lines().map(str::trim).filter(|x| !x.is_empty()).collect::<Vec<_>>()),
            _ => {}
        }
    });
}

pub fn settings_act(app: &crate::App, id: &str) {
    match id {
        "toggle" => {
            DRAFT.with(|d| {
                if let Some(v) = d.borrow_mut().as_mut() {
                    v["timelineAuditDetails"] = json!(v["timelineAuditDetails"].as_bool() != Some(true));
                }
            });
            app.render();
        }
        "is-save" => {
            let Some(mut v) = DRAFT.with(|d| d.borrow().clone()) else { return };
            if let Some(o) = v.as_object_mut() {
                o.remove("id");
            }
            DRAFT.with(|d| *d.borrow_mut() = None);
            app.request("PUT", "/api/incidents/settings".into(), Some(v), "Saved.");
        }
        _ => {}
    }
}

pub static INCIDENT_SETTINGS: Spec = Spec {
    slug: "incident-settings",
    crumb: "Incidents › Incident Settings",
    title: "Incident Settings",
    description: "How signals are grouped, when incidents reopen and how long they are kept.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/incidents/settings",
        query: &[],
        items: Items::With(settings_row),
        admin: true,
        columns: &[("Group Signals For", 160.0), ("Reopen Within", 140.0), ("Link Related For", 150.0), ("Keep Incidents", 140.0)],
        cells: settings_cells,
        side: settings_side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No settings.",
        body: None,
        chart: None,
        demo: || json!([{"id": "settings", "groupMinutes": 10, "reopenMinutes": 60, "linkHours": 24, "retentionDays": 365, "timelineAuditDetails": true, "privateHosts": ["ntfy.internal", "nas-01.lan"]}]),
    }],
    web: "/#Incident%20settings",
    live: "api:/incidents/settings",
    hint: "Administrators only · changed in the browser",
};
