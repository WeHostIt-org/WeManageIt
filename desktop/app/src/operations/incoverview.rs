//! Incidents Overview and Incident Settings (Incidents): what is open now,
//! who is on call, and how incidents are grouped, reopened and kept.

use serde_json::{json, Value};

use super::catalog::{facts, joined, n, s, stat, tag_cell, time, Items, Side, Spec, Tab};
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

fn oncall_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let who = &v["onCall"];
    let mut c =
        if who.is_object() { cell(s(who, "name").into_owned(), format!("until {}", time(who, "until", now, "")), 0) } else { cell("Nobody on call", "", 0) };
    if !who.is_object() {
        c.tone = 2;
    }
    vec![cell(s(v, "name").into_owned(), "", 0), cell(or_dash(&s(v, "team")).to_string(), "", 0), c]
}

fn oncall_side(v: &Value, now: i64) -> Side {
    let who = &v["onCall"];
    facts(
        &s(v, "name"),
        &[("Team", s(v, "team").into_owned()), ("On Call", s(who, "name").into_owned()), ("Until", time(who, "until", now, ""))],
        "Overrides and shifts are on the On-Call page.".into(),
    )
}

pub static INCIDENTS_OVERVIEW: Spec = Spec {
    slug: "incidents-overview",
    crumb: "Incidents › Overview",
    title: "Incidents Overview",
    description: "Open incidents and who is on call now.",
    tab_names: &["Open Incidents", "On Call Now"],
    tabs: &[
        Tab {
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
                json!([
                    {"id": "a", "number": 41, "title": "GitLab is down", "severity": 1, "state": "triggered", "commander": "", "triggeredAt": "2026-11-18T09:52:00Z", "signalCount": 3},
                    {"id": "b", "number": 40, "title": "Disk filling on nas-01", "severity": 2, "state": "acknowledged", "commander": "kyle", "triggeredAt": "2026-11-18T07:10:00Z", "signalCount": 1},
                    {"id": "c", "number": 39, "title": "Backup overdue: Photos", "severity": 3, "state": "investigating", "commander": "sam", "triggeredAt": "2026-11-17T23:00:00Z", "signalCount": 2, "suppressed": ""}
                ])
            },
        },
        Tab {
            path: "/api/oncall/schedules",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Schedule", 220.0), ("Team", 160.0), ("On Call", 260.0)],
            cells: oncall_cells,
            side: oncall_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No on-call schedules.",
            body: None,
            chart: None,
            demo: || json!([{"id": "s1", "name": "Homelab Primary", "team": "Ops", "onCall": {"name": "Kyle Handy", "until": "2026-11-20T09:00:00Z"}}, {"id": "s2", "name": "Weekend Backup", "team": "Ops", "onCall": null}]),
        },
    ],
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
        demo: || json!([{"id": "settings", "groupMinutes": 10, "reopenMinutes": 60, "linkHours": 24, "retentionDays": 365, "timelineAuditDetails": true, "privateHosts": ["10.0.0.0/8", "nas-01.lan"]}]),
    }],
    web: "/#Incident%20settings",
    live: "api:/incidents/settings",
    hint: "Administrators only · changed in the browser",
};
