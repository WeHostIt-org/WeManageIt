//! Ingestion (Observe, administrators): how telemetry reaches Core. Agents
//! on servers, OpenTelemetry collectors, ingest tokens (with Revoke),
//! scrape jobs with their targets, profiling targets, and series by source.
//! A new token is shown once, so creating tokens, and editing agents,
//! collectors, scrape jobs and profiles, stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, joined, list, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, row, title_case};
use crate::{TableCell, TableRow};

fn on(v: &Value, key: &str) -> TableCell {
    let yes = v[key].as_bool() == Some(true);
    let mut c = tag_cell(if yes { "On" } else { "Off" }, "");
    c.tone = if yes { 1 } else { 0 };
    c
}

fn mb(bytes: i64) -> String {
    if bytes <= 0 {
        String::new()
    } else {
        format!("{} MB", bytes / 1_048_576)
    }
}

// ---- Agents -----------------------------------------------------------------------

/// Agents keyed by their server.
fn agents(v: Value) -> Vec<Value> {
    let Value::Array(a) = v else { return vec![] };
    a.into_iter()
        .map(|mut x| {
            x["id"] = x["environmentId"].clone();
            x
        })
        .collect()
}

fn agent_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        cell(or_dash(&s(v, "name")).to_string(), if v["default"].as_bool() == Some(true) { "Default settings" } else { "" }, 0),
        cell(title_case(&s(v, "mode")), "", 0),
        cell(joined(v, "sources"), "", 0),
        cell(format!("{} s", n(v, "metricsIntervalSeconds")), "", 0),
        cell(or_dash(&s(v, "version")).to_string(), "", 0),
    ]
}

fn agent_side(v: &Value, _now: i64) -> Side {
    facts(
        &s(v, "name"),
        &[
            ("Mode", title_case(&s(v, "mode"))),
            ("Collects", joined(v, "sources")),
            ("Log Paths", joined(v, "allowPaths")),
            ("Metrics Every", format!("{} s", n(v, "metricsIntervalSeconds"))),
            ("Version", s(v, "version").into_owned()),
        ],
        "Agent settings are changed in the browser.".into(),
    )
}

// ---- Collectors ---------------------------------------------------------------------

fn collector_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let st = s(v, "status");
    let mut c = tag_cell(&st, s(v, "detail").into_owned());
    c.tone = match st.as_ref() {
        "running" | "healthy" | "ok" => 1,
        "stale" | "starting" | "pending" => 2,
        "" => 0,
        _ => 3,
    };
    vec![
        cell(s(v, "name").into_owned(), or_dash(&s(v, "server")).to_string(), 0),
        c,
        cell(or_dash(&s(v, "version")).to_string(), mb(n(v, "memoryBytes")), 0),
        cell(if v["configLoaded"].as_bool() == Some(true) { "Loaded" } else { "Not yet" }, "", 0),
        cell(time(v, "lastSeen", now, "Never"), "", 0),
    ]
}

fn collector_side(v: &Value, now: i64) -> Side {
    let flows: Vec<String> = v["flows"]
        .as_object()
        .map(|o| o.iter().map(|(sig, f)| format!("{sig}: {} accepted, {} refused, {} failed", n(f, "accepted"), n(f, "refused"), n(f, "failed"))).collect())
        .unwrap_or_default();
    facts(
        &s(v, "name"),
        &[
            ("Server", s(v, "server").into_owned()),
            ("State", title_case(&s(v, "status"))),
            ("gRPC", s(v, "grpcUrl").into_owned()),
            ("HTTP", s(v, "httpUrl").into_owned()),
            ("Memory", format!("{} of {}", mb(n(v, "memoryBytes")), or_dash(&mb(n(v, "memoryLimit"))))),
            ("Last Seen", time(v, "lastSeen", now, "Never")),
        ],
        if flows.is_empty() { "No data received yet.".into() } else { flows.join("\n") },
    )
}

// ---- Tokens -----------------------------------------------------------------------

fn token_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let revoked = !s(v, "revokedAt").is_empty();
    let mut st = tag_cell(if revoked { "Revoked" } else { "Active" }, time(v, "revokedAt", now, ""));
    st.tone = if revoked { 0 } else { 1 };
    vec![
        cell(s(v, "name").into_owned(), format!("{}…", s(v, "prefix")), 0),
        cell(joined(v, "signals"), "", 0),
        cell(time(v, "lastUsedAt", now, "Never"), "", 0),
        cell(time(v, "expiresAt", now, "Never"), "", 0),
        st,
    ]
}

fn token_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Starts With", s(v, "prefix").into_owned()),
            ("Signals", joined(v, "signals")),
            ("Series Limit", if n(v, "seriesLimit") > 0 { n(v, "seriesLimit").to_string() } else { "None".into() }),
            ("Created", format!("{} by {}", time(v, "createdAt", now, ""), or_dash(&s(v, "createdBy")))),
            ("Last Used", time(v, "lastUsedAt", now, "Never")),
            ("Expires", time(v, "expiresAt", now, "Never")),
            ("Managed By", s(v, "managedBy").into_owned()),
        ],
        "Revoke refuses data sent with it from now on. New tokens are created in the browser.".into(),
    );
    if s(v, "revokedAt").is_empty() && s(v, "managedBy").is_empty() {
        side.buttons = vec!["ig-revoke"];
    }
    side
}

// ---- Scrape Jobs ----------------------------------------------------------------------

fn job_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let down = n(v, "targetsDown");
    let mut t = tag_cell(if down > 0 { "Some Down" } else { "Up" }, format!("{} up · {} down", n(v, "targetsUp"), down));
    t.tone = if down > 0 { 3 } else { 1 };
    vec![
        cell(s(v, "name").into_owned(), title_case(&s(v, "scraper")), 0),
        cell(list(v, "targets").len().to_string(), format!("every {} s", n(v, "intervalSeconds")), 0),
        t,
        cell(time(v, "lastScrape", now, "Never"), s(v, "lastError").into_owned(), 0),
        on(v, "enabled"),
    ]
}

fn target_row(t: &Value, now: i64) -> TableRow {
    let up = t["up"].as_bool() == Some(true);
    let mut c = tag_cell(if up { "Up" } else { "Down" }, s(t, "error").into_owned());
    c.tone = if up { 1 } else { 3 };
    row("", vec![cell(s(t, "target").into_owned(), time(t, "at", now, ""), 0), c, cell(n(t, "samples").to_string(), "", 0)])
}

fn job_side(v: &Value, now: i64) -> Side {
    let loaded = v.get("detail").is_some();
    let rows = v["detail"].as_array().map(|a| a.iter().map(|t| target_row(t, now)).collect()).unwrap_or_default();
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Target", 200.0), ("State", 110.0), ("Samples", 80.0)],
        rows,
        empty: if loaded { "No targets scraped yet.".into() } else { "Loading targets…".into() },
        text: format!(
            "{}{} every {} s, giving up after {} s.",
            s(v, "scheme"),
            if s(v, "metricsPath").is_empty() { String::new() } else { format!(" {}", s(v, "metricsPath")) },
            n(v, "intervalSeconds"),
            n(v, "timeoutSeconds")
        ),
        buttons: vec![],
    }
}

// ---- Profiles and Stats -------------------------------------------------------------

fn profile_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "service").into_owned(), s(v, "url").into_owned(), 0),
        cell(or_dash(&s(v, "server")).to_string(), "", 0),
        on(v, "enabled"),
        cell(time(v, "updatedAt", now, ""), s(v, "createdBy").into_owned(), 0),
    ]
}

fn profile_side(v: &Value, _now: i64) -> Side {
    facts(
        &s(v, "service"),
        &[
            ("Address", s(v, "url").into_owned()),
            ("Server", s(v, "server").into_owned()),
            ("On", if v["enabled"].as_bool() == Some(true) { "Yes".into() } else { "No".into() }),
        ],
        "Profiling targets are edited in the browser.".into(),
    )
}

/// Series per source, keyed by source.
fn by_source(v: Value) -> Vec<Value> {
    list(&v, "bySource")
        .iter()
        .map(|x| {
            let mut x = x.clone();
            x["id"] = x["source"].clone();
            x
        })
        .collect()
}

fn source_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![cell(or_dash(&s(v, "source")).to_string(), "", 0), cell(n(v, "series").to_string(), "", 0)]
}

fn source_side(v: &Value, _now: i64) -> Side {
    facts(&s(v, "source"), &[("Active Series", n(v, "series").to_string())], String::new())
}

const ACTS: &[Act] = &[Act {
    id: "ig-revoke",
    label: "Revoke",
    primary: false,
    method: "DELETE",
    path: |v| with_id("/api/observe/ingest-tokens/{}", v, "id"),
    body: |_| None,
    confirm: Some("Revoke this token? Data sent with it will be refused."),
    done: "Token revoked.",
}];

pub static INGESTION: Spec = Spec {
    slug: "ingestion",
    crumb: "Observe › Ingestion",
    title: "Ingestion",
    description: "How metrics, logs, traces and profiles reach Core.",
    tab_names: &["Agents", "Collectors", "Tokens", "Scrape Jobs", "Profiles", "Stats"],
    tabs: &[
        Tab {
            path: "/api/observe/agent-logs",
            query: &[],
            items: Items::With(agents),
            admin: true,
            columns: &[("Server", 200.0), ("Mode", 110.0), ("Collects", 250.0), ("Metrics Every", 110.0), ("Version", 90.0)],
            cells: agent_cells,
            side: agent_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No agents send telemetry yet.",
            body: None,
            chart: None,
            demo: || {
                Value::Array(agents(
                    json!([{"environmentId": "e1", "name": "nas-01", "mode": "full", "sources": ["docker", "journal", "files"], "allowPaths": ["/var/log"], "metricsIntervalSeconds": 15, "version": "4.2.0"}]),
                ))
            },
        },
        Tab {
            path: "/api/observe/collectors",
            query: &[],
            items: Items::At("/collectors"),
            admin: true,
            columns: &[("Collector", 200.0), ("State", 140.0), ("Version", 120.0), ("Config", 90.0), ("Last Seen", 130.0)],
            cells: collector_cells,
            side: collector_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No OpenTelemetry collectors.",
            body: None,
            chart: None,
            demo: || json!([{"id": "c1", "name": "otel-edge", "server": "nas-01", "status": "running", "version": "0.112", "memoryBytes": 94371840, "memoryLimit": 268435456, "configLoaded": true, "lastSeen": "2026-11-19T15:00:00Z", "flows": {"traces": {"accepted": 18322, "refused": 0, "failed": 2}}}]),
        },
        Tab {
            path: "/api/observe/ingest-tokens",
            query: &[],
            items: Items::Auto,
            admin: true,
            columns: &[("Token", 220.0), ("Signals", 170.0), ("Last Used", 130.0), ("Expires", 120.0), ("State", 110.0)],
            cells: token_cells,
            side: token_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: ACTS,
            empty: "No ingest tokens.",
            body: None,
            chart: None,
            demo: || json!([{"id": "k1", "name": "laptop otel", "prefix": "wmi_ing_4f2", "signals": ["traces", "logs"], "seriesLimit": 0, "createdBy": "kyle", "createdAt": "2026-10-02T10:00:00Z", "lastUsedAt": "2026-11-19T14:58:00Z"}]),
        },
        Tab {
            path: "/api/observe/scrape-jobs",
            query: &[],
            items: Items::Auto,
            admin: true,
            columns: &[("Job", 200.0), ("Targets", 120.0), ("Health", 150.0), ("Last Scrape", 170.0), ("State", 80.0)],
            cells: job_cells,
            side: job_side,
            detail: Some("/api/observe/scrape-jobs/{id}/targets"),
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No scrape jobs.",
            body: None,
            chart: None,
            demo: || json!([{"id": "s1", "name": "node-exporters", "scraper": "core", "targets": ["10.0.0.5:9100", "10.0.0.6:9100"], "intervalSeconds": 30, "timeoutSeconds": 10, "scheme": "http", "metricsPath": "/metrics", "enabled": true, "lastScrape": "2026-11-19T15:00:00Z", "targetsUp": 1, "targetsDown": 1, "detail": [{"target": "10.0.0.5:9100", "up": true, "samples": 812, "at": "2026-11-19T15:00:00Z"}, {"target": "10.0.0.6:9100", "up": false, "error": "connection refused", "samples": 0}]}]),
        },
        Tab {
            path: "/api/observe/profiles/targets",
            query: &[],
            items: Items::Auto,
            admin: true,
            columns: &[("Service", 300.0), ("Server", 140.0), ("State", 80.0), ("Updated", 150.0)],
            cells: profile_cells,
            side: profile_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No profiling targets.",
            body: None,
            chart: None,
            demo: || json!([{"id": "pt1", "service": "api", "url": "http://10.0.0.5:6060/debug/pprof", "server": "nas-01", "enabled": true, "createdBy": "kyle", "updatedAt": "2026-11-10T10:00:00Z"}]),
        },
        Tab {
            path: "/api/observe/ingest/stats",
            query: &[],
            items: Items::With(by_source),
            admin: true,
            columns: &[("Source", 300.0), ("Active Series", 140.0)],
            cells: source_cells,
            side: source_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "Nothing ingested yet.",
            body: None,
            chart: None,
            demo: || Value::Array(by_source(json!({"bySource": [{"source": "agent", "series": 18233}, {"source": "otlp", "series": 412}]}))),
        },
    ],
    web: "/#Ingestion",
    live: "",
    hint: "Administrators only · OTLP and remote-write addresses, new tokens and editing are in the browser",
};
