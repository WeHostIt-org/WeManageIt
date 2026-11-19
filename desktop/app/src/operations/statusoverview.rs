//! Status Overview (Status): monitors by state, what needs attention and
//! maintenance windows, from one summary.

use serde_json::{json, Value};

use super::catalog::{facts, list, n, s, tag_cell, time, Items, Side, Spec, Tab};
use crate::rows::cell;
use crate::TableCell;

fn summary(v: Value) -> Vec<Value> {
    let mut row = v["counts"].clone();
    if !row.is_object() {
        return vec![];
    }
    row["id"] = "summary".into();
    for k in ["uptime24h", "checks", "overran", "scheduler"] {
        row[k] = v[k].clone();
    }
    vec![row]
}

fn uptime(v: &Value) -> String {
    v["uptime24h"].as_f64().map(|f| format!("{:.2}%", f * 100.0)).unwrap_or_else(|| "—".into())
}

fn summary_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let tone = |k: &str, t: i32| if n(v, k) > 0 { t } else { 0 };
    vec![
        cell(n(v, "total").to_string(), "", 0),
        cell(n(v, "up").to_string(), "", tone("up", 1)),
        cell(n(v, "down").to_string(), "", tone("down", 3)),
        cell(n(v, "pending").to_string(), "", tone("pending", 2)),
        cell(n(v, "maintenance").to_string(), "", 0),
        cell(n(v, "paused").to_string(), "", 0),
        cell(uptime(v), "", 0),
    ]
}

fn summary_side(v: &Value, _now: i64) -> Side {
    facts(
        "Monitors",
        &[
            ("Total", n(v, "total").to_string()),
            ("Up", n(v, "up").to_string()),
            ("Down", n(v, "down").to_string()),
            ("Pending", n(v, "pending").to_string()),
            ("Maintenance", n(v, "maintenance").to_string()),
            ("Paused", n(v, "paused").to_string()),
            ("Unknown", n(v, "unknown").to_string()),
            ("Uptime, 24 Hours", uptime(v)),
            ("Checks Since Start", n(v, "checks").to_string()),
            ("Skipped (Still Running)", n(v, "overran").to_string()),
            ("Scheduler", if v["scheduler"].as_bool() == Some(true) { "Running".into() } else { "Not running on this Core".into() }),
        ],
        "Monitors themselves are on the Status page.".into(),
    )
}

fn attention_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let cert = s(v, "kind") == "certificate";
    let status = s(v, "status");
    vec![
        cell(s(v, "name").into_owned(), "", 0),
        tag_cell(if cert { "Certificate" } else { &status }, ""),
        cell(s(v, "message").into_owned(), "", 0),
        cell(time(v, "since", now, ""), if cert { "expires" } else { "since" }, 0),
    ]
}

fn attention_side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "name"),
        &[("Problem", s(v, "message").into_owned()), ("Since", time(v, "since", now, ""))],
        "Open the Status page for the monitor's checks.".into(),
    )
}

fn window_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let mut on = tag_cell(if v["on"].as_bool() == Some(true) { "On Now" } else { "Scheduled" }, "");
    if v["on"].as_bool() != Some(true) {
        on.tone = 0;
    }
    vec![
        cell(s(v, "title").into_owned(), "", 0),
        on,
        cell(time(v, "from", now, ""), "", 0),
        cell(time(v, "to", now, ""), "", 0),
        cell(list(v, "monitorIds").len().to_string(), "", 0),
    ]
}

fn window_side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "title"),
        &[("From", time(v, "from", now, "")), ("To", time(v, "to", now, "")), ("Monitors", list(v, "monitorIds").len().to_string())],
        "Windows are scheduled on the Status page's Maintenance tab.".into(),
    )
}

fn demo() -> Value {
    json!({
        "counts": {"total": 42, "up": 38, "down": 1, "pending": 1, "maintenance": 2, "paused": 0, "unknown": 0},
        "uptime24h": 0.9987, "checks": 120_455, "overran": 3, "scheduler": true,
        "attention": [
            {"monitorId": "m1", "name": "GitLab", "status": "down", "message": "HTTP 502", "since": "2026-11-18T09:52:00Z", "kind": "status"},
            {"monitorId": "m2", "name": "Home Assistant", "status": "pending", "message": "Timeout after 10 s", "since": "2026-11-18T09:58:00Z", "kind": "status"},
            {"monitorId": "m3", "name": "files.example.com", "message": "Certificate expires in 6 days", "since": "2026-11-24T00:00:00Z", "kind": "certificate"}
        ],
        "maintenance": [{"id": "w1", "title": "NAS Firmware", "on": true, "from": "2026-11-18T09:00:00Z", "to": "2026-11-18T11:00:00Z", "monitorIds": ["a", "b"]}]
    })
}

pub static STATUS_OVERVIEW: Spec = Spec {
    slug: "status-overview",
    crumb: "Status › Overview",
    title: "Status Overview",
    description: "Every monitor by state, what needs attention and maintenance under way.",
    tab_names: &["Monitors", "Needs Attention", "Maintenance"],
    tabs: &[
        Tab {
            path: "/api/uptime/overview",
            query: &[],
            items: Items::With(summary),
            admin: false,
            columns: &[
                ("Monitors", 90.0),
                ("Up", 80.0),
                ("Down", 80.0),
                ("Pending", 90.0),
                ("Maintenance", 110.0),
                ("Paused", 80.0),
                ("Uptime, 24 Hours", 150.0),
            ],
            cells: summary_cells,
            side: summary_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No monitors yet.",
            body: None,
            chart: None,
            demo: || Value::Array(summary(demo())),
        },
        Tab {
            path: "/api/uptime/overview",
            query: &[],
            items: Items::At("/attention"),
            admin: false,
            columns: &[("Monitor", 200.0), ("State", 120.0), ("Problem", 280.0), ("When", 140.0)],
            cells: attention_cells,
            side: attention_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "Nothing needs attention.",
            body: None,
            chart: None,
            demo: || demo()["attention"].clone(),
        },
        Tab {
            path: "/api/uptime/overview",
            query: &[],
            items: Items::At("/maintenance"),
            admin: false,
            columns: &[("Window", 220.0), ("State", 110.0), ("From", 140.0), ("To", 140.0), ("Monitors", 90.0)],
            cells: window_cells,
            side: window_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No maintenance windows.",
            body: None,
            chart: None,
            demo: || demo()["maintenance"].clone(),
        },
    ],
    web: "/#Status%20overview",
    live: "api:/uptime/overview",
    hint: "Monitors, status pages and maintenance are managed on the Status page",
};
