//! Notifications Overview and Event Types (Notifications): what arrived
//! in the last day and the event types sources send. Events is
//! eventspage.rs.

use serde_json::{json, Value};

use super::catalog::{facts, n, s, stat, tag_cell, time, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::{Stat, TableCell};

pub fn level(v: &Value) -> TableCell {
    if s(v, "action") == "resolve" {
        let mut c = tag_cell("Resolved", "");
        c.tone = 1;
        return c;
    }
    let sev = s(v, "severity");
    let mut c = tag_cell(&title_case(&sev), "");
    c.tone = match sev.as_ref() {
        "critical" => 3,
        "warning" => 2,
        _ => 0,
    };
    c
}

// ---- Overview ------------------------------------------------------------------------

fn overview_stats(items: &[Value]) -> Vec<Stat> {
    let Some(o) = items.first().map(|e| &e["overview"]) else { return vec![] };
    let by = &o["bySeverity"];
    vec![
        stat("Events, 24 Hours", n(o, "events24h"), "", 0),
        stat("Critical", n(by, "critical"), "", if n(by, "critical") > 0 { 3 } else { 0 }),
        stat("Warning", n(by, "warning"), "", if n(by, "warning") > 0 { 2 } else { 0 }),
        stat("Sources", n(o, "sources"), &format!("{} event types", n(o, "eventTypes")), 0),
    ]
}

fn recent_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(time(v, "receivedAt", now, ""), "", 0),
        level(v),
        cell(or_dash(&s(v, "title")).to_string(), s(v, "type").into_owned(), 0),
        cell(or_dash(&s(v, "source")).to_string(), "", 0),
    ]
}

fn recent_side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "title"),
        &[("Type", s(v, "type").into_owned()), ("Source", s(v, "source").into_owned()), ("Received", time(v, "receivedAt", now, ""))],
        "Its routes and deliveries are on the Notification Events page.".into(),
    )
}

pub static NOTIFY_OVERVIEW: Spec = Spec {
    slug: "notify-overview",
    crumb: "Notifications › Overview",
    title: "Notifications",
    description: "What the sources sent in the last day.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/notify/overview",
        query: &[],
        // The whole answer, drawn as panels (notifyboard.rs).
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("When", 130.0), ("Level", 100.0), ("Event", 380.0), ("Source", 150.0)],
        cells: recent_cells,
        side: recent_side,
        detail: None,
        stats: Some(overview_stats),
        toolbar: &[],
        acts: &[],
        empty: "No events in the last day.",
        body: None,
        chart: None,
        demo: super::notifyboard::demo_overview,
    }],
    web: "/#Notifications%20overview",
    live: "api:/notify/events",
    hint: "The 10 latest events · Deliveries shows what is retrying or given up",
};

// ---- Event types ------------------------------------------------------------------------

/// Event types; their `key` (the type, not a secret) is kept as `type`.
fn types(v: Value) -> Vec<Value> {
    let Value::Array(a) = v else { return vec![] };
    a.into_iter()
        .map(|mut t| {
            if let Some(o) = t.as_object_mut() {
                if let Some(k) = o.remove("key") {
                    o.insert("id".into(), k.clone());
                    o.insert("type".into(), k);
                }
            }
            t
        })
        .collect()
}

fn type_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "type").into_owned(), s(v, "label").into_owned(), 0),
        cell(title_case(&s(v, "origin")), "", 0),
        cell(title_case(&s(v, "defaultSeverity")), "", 0),
        if v["confirmed"].as_bool() == Some(true) { tag_cell("Confirmed", "") } else { tag_cell("New", "") },
    ]
}

fn type_side(v: &Value, _now: i64) -> Side {
    facts(
        &s(v, "type"),
        &[
            ("Label", s(v, "label").into_owned()),
            ("Description", s(v, "description").into_owned()),
            ("Comes From", title_case(&s(v, "origin"))),
            ("Default Level", title_case(&s(v, "defaultSeverity"))),
        ],
        "Routes match events by these types.".into(),
    )
}

pub static EVENT_TYPES: Spec = Spec {
    slug: "event-types",
    crumb: "Notifications › Event Types",
    title: "Event Types",
    description: "The kinds of event each source sends, with their fields and default severity.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/notify/event-types",
        query: &[],
        items: Items::Raw(types),
        admin: false,
        columns: &[("Type", 300.0), ("Comes From", 120.0), ("Default Level", 120.0), ("State", 110.0)],
        cells: type_cells,
        side: type_side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No event types.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"type": "backup.failed", "label": "Backup Failed", "origin": "core", "defaultSeverity": "critical", "confirmed": true},
                {"type": "monitor.down", "label": "Monitor Down", "origin": "core", "defaultSeverity": "warning", "confirmed": true},
                {"type": "github.push", "label": "Push", "origin": "source", "defaultSeverity": "info", "confirmed": false}
            ])
        },
    }],
    web: "/#Event%20types",
    live: "api:/notify/event-types",
    hint: "Routes match events by type",
};
