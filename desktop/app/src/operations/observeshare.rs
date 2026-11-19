//! Correlations and Snapshots (Observe). Correlations link a field in one
//! data source's results to a query in another; Snapshots are dashboards
//! frozen and shared by link. Both are read here: editing correlations,
//! deleting either, and opening a snapshot (which needs its link) stay in
//! the browser.

use serde_json::{json, Value};

use super::catalog::{facts, list, s, time, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn correlation_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "label").into_owned(), or_dash(&s(v, "description")).to_string(), 0),
        cell(or_dash(&s(v, "sourceUid")).to_string(), s(v, "field").into_owned(), 0),
        cell(or_dash(&s(&v["target"], "datasourceUid")).to_string(), "", 0),
        cell(list(v, "transform").len().to_string(), "", 0),
    ]
}

fn correlation_side(v: &Value, _now: i64) -> Side {
    let steps: Vec<String> = list(v, "transform").iter().map(|t| format!("{} {}", title_case(&s(t, "type")), or_dash(&s(t, "field")))).collect();
    let query = match &v["target"]["query"] {
        Value::Null => String::new(),
        q => serde_json::to_string_pretty(q).unwrap_or_default(),
    };
    facts(
        &s(v, "label"),
        &[
            ("From", s(v, "sourceUid").into_owned()),
            ("Field", s(v, "field").into_owned()),
            ("To", s(&v["target"], "datasourceUid").into_owned()),
            ("Transforms", steps.join(", ")),
        ],
        if query.is_empty() { "Editing correlations is in the browser.".into() } else { format!("Query:\n{query}") },
    )
}

pub static CORRELATIONS: Spec = Spec {
    slug: "correlations",
    crumb: "Observe › Correlations",
    title: "Correlations",
    description: "Links from a field in one data source's results to a query in another.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/correlations",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("Correlation", 260.0), ("From", 200.0), ("To", 180.0), ("Transforms", 100.0)],
        cells: correlation_cells,
        side: correlation_side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No correlations.",
        body: None,
        chart: None,
        demo: || json!([{"id": "co1", "label": "Logs to traces", "description": "Open the trace for a log line", "sourceUid": "logs", "field": "traceID", "target": {"datasourceUid": "traces", "query": {"query": "${traceID}"}}, "transform": [{"type": "regex", "field": "message"}]}]),
    }],
    web: "/#Correlations",
    live: "",
    hint: "Administrators only · adding, editing and deleting are in the browser",
};

fn snapshot_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), "", 0),
        cell(or_dash(&s(v, "createdBy")).to_string(), time(v, "createdAt", now, ""), 0),
        cell(time(v, "expiresAt", now, "Never"), "", 0),
    ]
}

fn snapshot_side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "name"),
        &[("Shared By", s(v, "createdBy").into_owned()), ("Taken", time(v, "createdAt", now, "")), ("Expires", time(v, "expiresAt", now, "Never"))],
        "A snapshot opens from its link, which only its creator was given. Open and delete snapshots in the browser.".into(),
    )
}

pub static SNAPSHOTS: Spec = Spec {
    slug: "snapshots",
    crumb: "Observe › Snapshots",
    title: "Snapshots",
    description: "Dashboards frozen at a moment and shared by link. Administrators see everyone's.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/snapshots",
        query: &[],
        items: Items::Auto,
        admin: false,
        columns: &[("Snapshot", 320.0), ("Shared By", 200.0), ("Expires", 150.0)],
        cells: snapshot_cells,
        side: snapshot_side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No snapshots.",
        body: None,
        chart: None,
        demo: || json!([{"id": "sn1", "name": "Outage 14 Nov", "createdBy": "kyle", "createdAt": "2026-11-14T22:00:00Z", "expiresAt": "2026-12-14T22:00:00Z"}]),
    }],
    web: "/#Snapshots",
    live: "",
    hint: "Opening a snapshot needs its link · deleting is in the browser",
};
