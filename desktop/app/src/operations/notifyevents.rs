//! Notifications Overview, Notification Events and Event Types
//! (Notifications): what arrived in the last day, every event with the
//! routes it ran and what was delivered, and the event types sources send.
//! Cancel stops a route run that is waiting (a delay, digest or
//! acknowledgement). Payloads and step traces stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, list, n, s, side_pick, stat, tag_cell, time, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, row, title_case};
use crate::{Stat, TableCell, TableRow};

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

fn event_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let title = s(v, "title");
    let counts = &v["routes"];
    let routes = if s(counts, "state").is_empty() { n(counts, "routes").to_string() } else { title_case(&s(counts, "state")) };
    vec![
        cell(time(v, "receivedAt", now, ""), "", 0),
        level(v),
        cell(if title.is_empty() { s(v, "type").into_owned() } else { title.into_owned() }, s(v, "type").into_owned(), 0),
        cell(or_dash(&s(v, "source")).to_string(), "", 0),
        cell(routes, "", 0),
    ]
}

/// Events with their route counts, which Core keeps beside the list.
fn events(v: Value) -> Vec<Value> {
    let counts = v["counts"].clone();
    list(&v, "events")
        .iter()
        .cloned()
        .map(|mut e| {
            let id = e["id"].as_i64().map(|i| i.to_string()).unwrap_or_else(|| s(&e, "id").into_owned());
            e["routes"] = counts[&id].clone();
            e
        })
        .collect()
}

fn run_row(r: &Value) -> TableRow {
    let waiting = s(r, "state") == "waiting";
    TableRow {
        button: if waiting { "Cancel".into() } else { "".into() },
        ..row(
            "ne-cancel",
            vec![
                cell(s(r, "route").into_owned(), "", 0),
                tag_cell(&s(r, "state"), ""),
                cell(or_dash(&title_case(&s(r, "step").replace('_', " "))).to_string(), "", 0),
            ],
        )
    }
}

fn event_side(v: &Value, now: i64) -> Side {
    // Its detail (runs, deliveries, unmatched routes) merges into the event.
    let d = v;
    let loaded = v.get("runs").is_some();
    let sent: Vec<String> = list(d, "deliveries").iter().map(|x| format!("{} ({}): {}", s(x, "channel"), s(x, "kind"), title_case(&s(x, "state")))).collect();
    let mut text = vec![format!("{} from {}", s(v, "type"), or_dash(&s(v, "source")))];
    if !s(&v["subject"], "name").is_empty() {
        text.push(format!("About {}", s(&v["subject"], "name")));
    }
    if !sent.is_empty() {
        text.push(format!("Sent to {}", sent.join(", ")));
    }
    if !list(d, "unmatched").is_empty() {
        text.push(format!("{} routes did not match", list(d, "unmatched").len()));
    }
    text.push(format!("Received {}", time(v, "receivedAt", now, "")));
    Side {
        title: or_dash(&s(v, "title")).to_string(),
        columns: vec![("Route", 170.0), ("State", 110.0), ("Step", 100.0)],
        rows: list(d, "runs").iter().map(run_row).collect(),
        empty: if loaded { "No route matched it.".into() } else { "Loading its routes…".into() },
        text: text.join(" · "),
        buttons: vec![],
    }
}

fn cancel(v: &Value) -> Option<String> {
    let r = side_pick(v, list(v, "runs").to_vec())?;
    let id = r["id"].as_i64().map(|i| i.to_string()).unwrap_or_else(|| s(&r, "id").into_owned());
    (s(&r, "state") == "waiting").then(|| format!("/api/notify/runs/{id}/cancel"))
}

const ACTS: &[Act] = &[Act {
    id: "ne-cancel",
    label: "Cancel",
    primary: false,
    method: "POST",
    path: cancel,
    body: |_| None,
    confirm: Some("Cancel this route run? Its later steps do not happen."),
    done: "Route run cancelled.",
}];

fn demo_events() -> Value {
    json!([
        {"id": 912, "type": "backup.failed", "source": "WeManageIt", "severity": "critical", "action": "open", "title": "Backup failed: Photos", "subject": {"kind": "backup", "name": "Photos"}, "receivedAt": "2026-11-18T09:41:00Z", "routes": {"routes": 2, "sent": 3},
         "runs": [{"id": 77, "route": "Critical To On-Call", "state": "done", "step": "send"}, {"id": 78, "route": "Daily Digest", "state": "waiting", "step": "digest"}],
         "deliveries": [{"channel": "Ops Discord", "kind": "discord", "state": "sent"}, {"channel": "Kyle", "kind": "push", "state": "sent"}], "unmatched": []},
        {"id": 911, "type": "monitor.down", "source": "Status", "severity": "warning", "action": "open", "title": "Home Assistant is down", "receivedAt": "2026-11-18T09:38:00Z", "routes": {"routes": 1, "state": "digest"}},
        {"id": 910, "type": "monitor.up", "source": "Status", "severity": "info", "action": "resolve", "title": "GitLab is up", "receivedAt": "2026-11-18T09:20:00Z", "routes": {"routes": 1}},
        {"id": 909, "type": "github.push", "source": "GitHub", "severity": "info", "action": "event", "title": "", "receivedAt": "2026-11-18T09:02:00Z", "routes": {"routes": 0}}
    ])
}

pub static NOTIFY_EVENTS: Spec = Spec {
    slug: "notify-events",
    crumb: "Notifications › Events",
    title: "Notification Events",
    description: "Every event the sources sent, the routes it ran and where it was delivered.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/notify/events",
        query: &[("limit", "200")],
        items: Items::With(events),
        admin: false,
        columns: &[("When", 130.0), ("Level", 100.0), ("Event", 330.0), ("Source", 130.0), ("Routes", 90.0)],
        cells: event_cells,
        side: event_side,
        detail: Some("/api/notify/events/{id}"),
        stats: None,
        toolbar: &[],
        acts: ACTS,
        empty: "No events yet.",
        body: None,
        chart: None,
        demo: demo_events,
    }],
    web: "/#Notification%20events",
    live: "api:/notify/events",
    hint: "The latest 200 events · choose one for its routes and deliveries · Cancel on a waiting run asks once more · payloads and traces are in the browser",
};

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

/// The recent events, each carrying the counts for the stats above.
fn recent(v: Value) -> Vec<Value> {
    let mut o = v.clone();
    if let Some(m) = o.as_object_mut() {
        m.remove("recent");
    }
    list(&v, "recent")
        .iter()
        .cloned()
        .map(|mut e| {
            e["overview"] = o.clone();
            e
        })
        .collect()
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
    title: "Notifications Overview",
    description: "What the sources sent in the last day.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/notify/overview",
        query: &[],
        items: Items::With(recent),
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
        demo: || {
            let o =
                json!({"events24h": 148, "bySeverity": {"info": 120, "warning": 25, "critical": 3}, "sources": 6, "eventTypes": 41, "recent": demo_events()});
            Value::Array(recent(o))
        },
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
    description: "The kinds of event Core, sources and plugins send, which routes match on.",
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

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn cancels_only_waiting_runs() {
        let mut v = demo_events()[0].clone();
        v["sideRow"] = json!(1);
        assert_eq!(cancel(&v).as_deref(), Some("/api/notify/runs/78/cancel"));
        v["sideRow"] = json!(0);
        assert_eq!(cancel(&v), None);
        let e = events(json!({"events": [{"id": 5}], "counts": {"5": {"routes": 2}}}));
        assert_eq!(n(&e[0]["routes"], "routes"), 2);
    }
}
