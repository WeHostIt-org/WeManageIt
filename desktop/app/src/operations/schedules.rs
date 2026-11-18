//! Schedules (mockup 33): when procedures, flows and scripts run by
//! themselves, with each schedule's recent runs. Enabling, disabling and
//! editing stay in the browser (Core takes the whole schedule back, with
//! its arguments).

use serde_json::{json, Value};

use super::catalog::{n, rows_of, s, tag_cell, time, Items, Side, Spec, Tab};
use crate::rows::{cell, title_case};
use crate::TableCell;

fn target(v: &Value) -> &'static str {
    if !s(v, "flowId").is_empty() {
        "Flow"
    } else if !s(v, "actionId").is_empty() {
        "Script"
    } else {
        "Procedure"
    }
}

fn when(v: &Value, now: i64) -> String {
    if s(v, "kind") == "once" {
        time(v, "runAt", now, "—")
    } else {
        format!("{} · {}", s(v, "expression"), if s(v, "timezone").is_empty() { "UTC".into() } else { s(v, "timezone") })
    }
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    let failures = n(v, "failures");
    let mut state = tag_cell(if v["enabled"].as_bool() == Some(true) { "enabled" } else { "disabled" }, "");
    if failures > 0 {
        state.sub = super::catalog::plural(failures as usize, "failure").into();
    }
    vec![
        cell(s(v, "name").into_owned(), if s(v, "nodeId").is_empty() { target(v).to_string() } else { format!("{} · from a flow", target(v)) }, 0),
        cell(title_case(&s(v, "kind")), "", 0),
        cell(when(v, now), "", 0),
        cell(time(v, "nextRun", now, "—"), "", 0),
        state,
    ]
}

/// The schedule's recent runs, once its history has loaded.
fn side(v: &Value, now: i64) -> Side {
    let rows = rows_of(v, "detail", |h| vec![cell(time(h, "due", now, "—"), "", 0), tag_cell(&s(h, "outcome"), ""), cell(s(h, "detail").into_owned(), "", 0)]);
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Due", 140.0), ("Outcome", 110.0), ("Detail", 150.0)],
        rows: rows.into_iter().take(20).collect(),
        empty: if v.get("detail").is_some() { "No runs yet.".into() } else { "Loading its runs…".into() },
        text: format!("{} · {}. Arguments are not shown.", target(v), when(v, now)),
        buttons: vec![],
    }
}

pub static SCHEDULES: Spec = Spec {
    slug: "schedules",
    crumb: "Automation › Schedules",
    title: "Schedules",
    description: "When procedures, flows and scripts run by themselves.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/schedules",
        query: &[("workspace", "{workspace}")],
        items: Items::Auto,
        admin: false,
        columns: &[("Schedule", 320.0), ("Runs", 90.0), ("When", 240.0), ("Next Run", 150.0), ("State", 130.0)],
        cells,
        side,
        detail: Some("/api/schedules/{id}/history"),
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No schedules in this workspace.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "s1", "name": "Nightly backups check", "procedureId": "p9", "kind": "cron", "expression": "0 3 * * *", "timezone": "UTC", "enabled": true, "nextRun": "2026-11-19T03:00:00Z",
                 "detail": [{"due": "2026-11-18T03:00:00Z", "outcome": "ran"}, {"due": "2026-11-17T03:00:00Z", "outcome": "ran"}, {"due": "2026-11-16T03:00:00Z", "outcome": "failed", "detail": "exit 1"}]},
                {"id": "s2", "name": "Weekly patch", "procedureId": "p1", "kind": "cron", "expression": "0 4 * * 0", "timezone": "Europe/Berlin", "enabled": true, "failures": 1, "nextRun": "2026-11-22T03:00:00Z"},
                {"id": "s3", "name": "Quarterly report", "flowId": "f2", "kind": "once", "runAt": "2026-12-31T09:00:00Z", "enabled": false}
            ])
        },
    }],
    web: "/#Schedules",
    live: "api:/schedules",
    hint: "Choose a schedule for its recent runs · enabling, disabling and editing stay in the browser",
};
