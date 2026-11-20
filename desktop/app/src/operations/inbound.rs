//! Inbound Integrations (Incidents, administrators): endpoints other tools
//! post events to (Events v2, Alertmanager, Grafana or generic), with how
//! many arrived and the last error. Turn On and Turn Off switch one. Only
//! the token's last four characters are ever shown; adding one and
//! rotating its token (shown once) stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use super::incidentrules::severity;
use crate::rows::{cell, or_dash};
use crate::TableCell;

fn yes(v: &Value, key: &str) -> bool {
    v[key].as_bool() == Some(true)
}

fn format(f: &str) -> String {
    match f {
        "events_v2" => "Events v2".into(),
        "alertmanager" => "Alertmanager".into(),
        "grafana" => "Grafana".into(),
        _ => "Generic".into(),
    }
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    let mut state = tag_cell(
        if !yes(v, "enabled") {
            "Off"
        } else if s(v, "lastError").is_empty() {
            "On"
        } else {
            "Error"
        },
        s(v, "lastError").into_owned(),
    );
    state.tone = if !yes(v, "enabled") {
        0
    } else if s(v, "lastError").is_empty() {
        1
    } else {
        3
    };
    vec![
        cell(s(v, "name").into_owned(), "", 0),
        cell(format(&s(v, "format")), "", 0),
        cell(format!("…{}", s(v, "tokenHint")), "", 0),
        cell(n(v, "eventsTotal").to_string(), "", 0),
        cell(time(v, "lastEventAt", now, "Never"), "", 0),
        state,
    ]
}

fn side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Format", format(&s(v, "format"))),
            ("Endpoint", s(v, "endpoint").into_owned()),
            ("Token", format!("Ends in {}", s(v, "tokenHint"))),
            ("Default Severity", severity(n(v, "defaultSeverity"))),
            ("Events", n(v, "eventsTotal").to_string()),
            ("Last Event", time(v, "lastEventAt", now, "Never")),
            ("Last Error", or_dash(&s(v, "lastError")).to_string()),
        ],
        "Senders post to the endpoint with the header Authorization: Token <token>. Rotating the token shows the new one once, in the browser.".into(),
    );
    side.buttons = vec![if yes(v, "enabled") { "in-off" } else { "in-on" }];
    side
}

/// Only `enabled` changes; the rest of the integration goes back as Core
/// holds it (record.rs).
fn switch(_: &Value, on: bool) -> Option<Value> {
    Some(json!({"enabled": on}))
}

const ACTS: &[Act] = &[
    Act {
        id: "in-on",
        label: "Turn On",
        primary: true,
        method: "MERGE /api/incident-integrations id,name,format,enabled,defaultSeverity,assetId,escalationPolicyId,version",
        path: |v| if yes(v, "enabled") { None } else { with_id("/api/incident-integrations/{}", v, "id") },
        body: |v| switch(v, true),
        confirm: None,
        done: "Integration turned on.",
    },
    Act {
        id: "in-off",
        label: "Turn Off…",
        primary: false,
        method: "MERGE /api/incident-integrations id,name,format,enabled,defaultSeverity,assetId,escalationPolicyId,version",
        path: |v| if yes(v, "enabled") { with_id("/api/incident-integrations/{}", v, "id") } else { None },
        body: |v| switch(v, false),
        confirm: Some("Turn this integration off? Events posted to it are refused until it is on again."),
        done: "Integration turned off.",
    },
];

pub static INBOUND: Spec = Spec {
    slug: "inbound",
    crumb: "Incidents › Inbound Integrations",
    title: "Inbound Integrations",
    description: "Endpoints other tools post events to, to open and resolve incidents.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/incident-integrations",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("Integration", 200.0), ("Format", 120.0), ("Token", 80.0), ("Events", 80.0), ("Last Event", 130.0), ("State", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &["in-on", "in-off"],
        acts: ACTS,
        empty: "No inbound integrations. Add one in the browser.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "i1", "name": "Prometheus", "format": "alertmanager", "tokenHint": "Q7xa", "enabled": true, "defaultSeverity": 2, "eventsTotal": 1284, "lastEventAt": "2026-11-18T09:40:00Z", "lastError": "", "endpoint": "https://wmi.example.com/hooks/incidents/events/i1", "version": 2},
                {"id": "i2", "name": "Grafana Cloud", "format": "grafana", "tokenHint": "m2Pk", "enabled": true, "defaultSeverity": 3, "eventsTotal": 52, "lastEventAt": "2026-11-17T21:05:00Z", "lastError": "Unknown alert state \"nodata\"", "endpoint": "https://wmi.example.com/hooks/incidents/events/i2", "version": 1},
                {"id": "i3", "name": "Old PagerDuty Bridge", "format": "events_v2", "tokenHint": "z9Rr", "enabled": false, "defaultSeverity": 1, "eventsTotal": 0, "endpoint": "https://wmi.example.com/hooks/incidents/events/i3", "version": 4}
            ])
        },
    }],
    web: "/#Inbound%20integrations",
    live: "api:/incident-integrations",
    hint: "Administrators only · only a token's last four characters are shown · adding integrations and rotating tokens stay in the browser",
};
