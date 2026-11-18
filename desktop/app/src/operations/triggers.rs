//! Triggers (mockup 34): events from mail, queues and services that start a
//! flow or a script. Read-only: addresses and endpoints carry a token and
//! configurations can hold broker credentials, so neither is shown.

use serde_json::{json, Value};

use super::catalog::{facts, n, s, tag_cell, time, Items, Side, Spec, Tab};
use crate::rows::{cell, title_case};
use crate::TableCell;

fn starts(v: &Value) -> &'static str {
    if !s(v, "flowId").is_empty() {
        "Flow"
    } else if !s(v, "actionId").is_empty() {
        "Script"
    } else {
        "—"
    }
}

fn kind(v: &Value) -> String {
    match s(v, "kind").as_ref() {
        k @ ("amqp" | "mqtt" | "sqs" | "nats") => k.to_uppercase(),
        "gdrive" => "Google Drive".into(),
        "gcalendar" => "Google Calendar".into(),
        "pubsub" => "Pub/Sub".into(),
        "eventgrid" => "Event Grid".into(),
        k => title_case(k),
    }
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), s(v, "description").into_owned(), 0),
        cell(kind(v), "", 0),
        cell(starts(v), "", 0),
        cell(n(v, "events").to_string(), "", 0),
        cell(time(v, "lastEventAt", now, "Never"), "", 0),
        tag_cell(&s(v, "status"), s(v, "lastError").into_owned()),
    ]
}

fn side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "name"),
        &[
            ("Kind", kind(v)),
            ("Starts", starts(v).into()),
            ("State", title_case(&s(v, "status"))),
            ("Error", s(v, "lastError").into_owned()),
            ("Events", n(v, "events").to_string()),
            ("Last Event", time(v, "lastEventAt", now, "Never")),
        ],
        "Addresses and endpoints carry a token, so they show only in the browser, with enabling and editing.".into(),
    )
}

pub static TRIGGERS: Spec = Spec {
    slug: "triggers",
    crumb: "Automation › Triggers",
    title: "Triggers",
    description: "Events from mail, queues and services that start a flow or a script.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/triggers",
        query: &[("workspace", "{workspace}")],
        items: Items::Auto,
        admin: true,
        columns: &[("Trigger", 280.0), ("Kind", 120.0), ("Starts", 100.0), ("Events", 100.0), ("Last Event", 150.0), ("State", 140.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No triggers in this workspace.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "t1", "name": "Support mailbox", "kind": "email", "flowId": "f1", "events": 1204, "lastEventAt": "2026-11-18T09:31:00Z", "status": "listening", "address": "x+token@in.example.com"},
                {"id": "t2", "name": "Orders queue", "description": "orders.created", "kind": "amqp", "actionId": "a1", "events": 88310, "lastEventAt": "2026-11-18T09:40:00Z", "status": "listening"},
                {"id": "t3", "name": "Nextcloud uploads", "kind": "nextcloud", "flowId": "f3", "events": 12, "lastEventAt": "2026-11-16T14:02:00Z", "status": "error", "lastError": "auth failed"}
            ])
        },
    }],
    web: "/#Triggers",
    live: "api:/triggers",
    hint: "Read-only here · addresses, endpoints and tokens, enabling and editing stay in the browser",
};
