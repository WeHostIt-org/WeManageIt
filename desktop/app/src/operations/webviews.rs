//! Web Views: boards of web pages people keep at hand, the web apps found in
//! containers on each server, and the Embed Policy that decides what may be
//! embedded. Boards and web apps are listed here with their addresses;
//! viewing them, and editing boards and the policy, stay in the browser
//! until the desktop app can show web pages itself.

use serde_json::{json, Value};

use super::catalog::{facts, joined, list, n, s, tag_cell, time, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, row, title_case};
use crate::{TableCell, TableRow};

// ---- Boards ----------------------------------------------------------------------

fn board_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), "", 0),
        cell(if s(v, "layout") == "tabs" { "Tabs" } else { "Grid" }, "", 0),
        cell(list(v, "items").len().to_string(), "", 0),
        cell(time(v, "updatedAt", now, ""), format!("v{}", n(v, "version")), 0),
    ]
}

fn tile_row(i: &Value) -> TableRow {
    let blocked = s(i, "blocked");
    let mut c = if blocked.is_empty() { cell(title_case(&s(i, "sandbox")), "", 0) } else { tag_cell("Blocked", blocked.into_owned()) };
    if c.tone != 0 {
        c.tone = 3;
    }
    row("", vec![cell(or_dash(&s(i, "title")).to_string(), s(i, "url").into_owned(), 0), c])
}

fn board_side(v: &Value, _now: i64) -> Side {
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Page", 280.0), ("Sandbox", 110.0)],
        rows: list(v, "items").iter().map(tile_row).collect(),
        empty: "This board is empty.".into(),
        text: "Viewing and editing boards is in the browser.".into(),
        buttons: vec![],
    }
}

// ---- Web Apps ----------------------------------------------------------------------

fn server_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![cell(s(v, "name").into_owned(), joined(v, "tags"), 0), cell(or_dash(&s(v, "endpoint")).to_string(), "", 0)]
}

fn app_row(a: &Value) -> TableRow {
    let urls: Vec<String> = list(a, "urls").iter().filter(|u| u["allowed"].as_bool() != Some(false)).map(|u| s(u, "url").into_owned()).collect();
    let st = s(a, "state");
    let mut c = tag_cell(&st, s(a, "health").into_owned());
    c.tone = if st == "running" { 1 } else { 0 };
    row("", vec![cell(or_dash(&s(a, "name")).to_string(), or_dash(&urls.join(", ")).to_string(), 0), c])
}

fn server_side(v: &Value, _now: i64) -> Side {
    let loaded = v.get("apps").is_some();
    let mut text: Vec<String> = list(v, "notes").iter().filter_map(|x| x.as_str().map(str::to_string)).collect();
    if !s(v, "address").is_empty() {
        text.insert(0, format!("Reached at {}", s(v, "address")));
    }
    text.push("Opening a web app is in the browser.".into());
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Web App", 290.0), ("State", 100.0)],
        rows: list(v, "apps").iter().map(app_row).collect(),
        empty: if loaded { "No web apps found on this server.".into() } else { "Looking for web apps…".into() },
        text: text.join(" · "),
        buttons: vec![],
    }
}

// ---- Embed Policy ---------------------------------------------------------------------

/// The policy as one row.
fn policy(v: Value) -> Vec<Value> {
    if !v.is_object() {
        return vec![];
    }
    let mut p = v;
    p["id"] = "policy".into();
    vec![p]
}

fn policy_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(format!("{} and up", title_case(&s(v, "anyUrlRole"))), "may embed any address", 0),
        cell(list(v, "allowedHosts").len().to_string(), "allowed hosts", 0),
        cell(if v["allowHttp"].as_bool() == Some(true) { "Allowed" } else { "HTTPS only" }, "", 0),
        cell(time(v, "updatedAt", now, ""), "", 0),
    ]
}

fn policy_side(v: &Value, now: i64) -> Side {
    facts(
        "Embed Policy",
        &[
            ("Any Address", format!("{} and up", title_case(&s(v, "anyUrlRole")))),
            ("Allowed Hosts", joined(v, "allowedHosts")),
            ("Plain HTTP", if v["allowHttp"].as_bool() == Some(true) { "Allowed".into() } else { "Not allowed".into() }),
            ("Check Pages First", if v["probe"].as_bool() == Some(true) { "Yes".into() } else { "No".into() }),
            ("Updated", time(v, "updatedAt", now, "")),
        ],
        "Others may embed only the allowed hosts. Changing the policy is in the browser.".into(),
    )
}

pub static WEB_VIEWS: Spec = Spec {
    slug: "web-views",
    crumb: "Web Views",
    title: "Web Views",
    description: "Boards of web pages, the web apps on each server, and what may be embedded.",
    tab_names: &["Boards", "Web Apps", "Embed Policy"],
    tabs: &[
        Tab {
            path: "/api/web-views/boards",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Board", 280.0), ("Layout", 100.0), ("Pages", 80.0), ("Updated", 150.0)],
            cells: board_cells,
            side: board_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No boards yet. Make one in the browser.",
            body: None,
            chart: None,
            demo: || json!([{"id": "b1", "name": "Home lab", "layout": "grid", "version": 3, "updatedAt": "2026-11-17T10:00:00Z", "items": [{"id": "i1", "title": "Grafana", "url": "https://grafana.lan", "sandbox": "standard"}, {"id": "i2", "title": "Router", "url": "http://192.168.1.1", "sandbox": "isolated", "blocked": "Plain HTTP is not allowed"}]}]),
        },
        Tab {
            path: "/api/environments",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Server", 260.0), ("Endpoint", 360.0)],
            cells: server_cells,
            side: server_side,
            detail: Some("/api/environments/{id}/web-apps"),
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No servers.",
            body: None,
            chart: None,
            demo: || json!([{"id": "e1", "name": "nas-01", "endpoint": "unix:///var/run/docker.sock", "address": "192.168.1.20", "apps": [{"name": "jellyfin", "state": "running", "health": "healthy", "urls": [{"url": "http://192.168.1.20:8096", "allowed": true}]}]}]),
        },
        Tab {
            path: "/api/web-views/settings",
            query: &[],
            items: Items::With(policy),
            admin: true,
            columns: &[("Who May Embed Anything", 260.0), ("Allowed Hosts", 140.0), ("Plain HTTP", 120.0), ("Updated", 150.0)],
            cells: policy_cells,
            side: policy_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No policy set.",
            body: None,
            chart: None,
            demo: || {
                Value::Array(policy(
                    json!({"anyUrlRole": "operator", "allowedHosts": ["grafana.lan", "*.example.com"], "allowHttp": false, "probe": true, "version": 2, "updatedAt": "2026-11-01T10:00:00Z"}),
                ))
            },
        },
    ],
    web: "/#Boards",
    live: "",
    hint: "Viewing boards and web apps, and editing boards and the policy, are in the browser for now",
};
