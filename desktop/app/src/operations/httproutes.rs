//! HTTP Routes (Automation, administrators): addresses on Core that run an
//! action or flow, or serve static files, with their method, sign-in and
//! limits, and the webhook tokens that may call them (with Revoke). Route
//! secrets and new tokens are shown once, so creating and rotating them,
//! and editing routes, stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, joined, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn route_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let on = v["enabled"].as_bool() == Some(true);
    let mut st = tag_cell(if on { "On" } else { "Off" }, "");
    st.tone = if on { 1 } else { 0 };
    let runs = if s(v, "kind") == "static" {
        format!("Static files ({})", n(v, "files"))
    } else if !s(v, "flowId").is_empty() {
        "Runs a flow".into()
    } else {
        "Runs an action".into()
    };
    vec![
        cell(s(v, "name").into_owned(), or_dash(&s(v, "description")).to_string(), 0),
        cell(format!("{} {}", s(v, "method"), s(v, "path")), "", 0),
        cell(runs, title_case(&s(v, "mode")), 0),
        cell(title_case(&s(v, "auth")), if v["hasSecret"].as_bool() == Some(true) { "Secret set" } else { "" }, 0),
        st,
    ]
}

fn route_side(v: &Value, _now: i64) -> Side {
    let limit = |k: &str, unit: &str| if n(v, k) > 0 { format!("{} {unit}", n(v, k)) } else { "None".into() };
    facts(
        &s(v, "name"),
        &[
            ("Address", format!("{} {}", s(v, "method"), s(v, "path"))),
            ("Kind", title_case(&s(v, "kind"))),
            ("Mode", title_case(&s(v, "mode"))),
            ("Sign-In", title_case(&s(v, "auth"))),
            ("Secret", if v["hasSecret"].as_bool() == Some(true) { "Set".into() } else { "None".into() }),
            ("Time Limit", limit("timeoutSeconds", "seconds")),
            ("Rate Limit", limit("rateLimit", "a minute")),
            ("At Once", limit("maxConcurrent", "requests")),
            ("Owner", s(v, "owner").into_owned()),
        ],
        "Editing routes and rotating their secret (shown once) are in the browser.".into(),
    )
}

fn token_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), joined(v, "scopes"), 0),
        cell(time(v, "lastUsed", now, "Never"), "", 0),
        cell(time(v, "expiresAt", now, "Never"), "", 0),
        cell(or_dash(&s(v, "createdBy")).to_string(), time(v, "createdAt", now, ""), 0),
    ]
}

fn token_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("May Call", joined(v, "scopes")),
            ("Last Used", time(v, "lastUsed", now, "Never")),
            ("Expires", time(v, "expiresAt", now, "Never")),
            ("Created", format!("{} by {}", time(v, "createdAt", now, ""), or_dash(&s(v, "createdBy")))),
        ],
        "Revoke stops callers using it at once. New tokens are created in the browser.".into(),
    );
    side.buttons = vec!["wt-revoke"];
    side
}

const ACTS: &[Act] = &[Act {
    id: "wt-revoke",
    label: "Revoke",
    primary: false,
    method: "DELETE",
    path: |v| with_id("/api/webhook-tokens/{}", v, "id"),
    body: |_| None,
    confirm: Some("Press Revoke again: anything calling with this token will be refused."),
    done: "Token revoked.",
}];

pub static HTTP_ROUTES: Spec = Spec {
    slug: "http-routes",
    crumb: "Automation › HTTP Routes",
    title: "HTTP Routes",
    description: "Addresses on Core that run an action or flow or serve files, and the tokens that may call them.",
    tab_names: &["Routes", "Webhook Tokens"],
    tabs: &[
        Tab {
            path: "/api/http-routes",
            query: &[("workspace", "{workspace}")],
            items: Items::Auto,
            admin: true,
            columns: &[("Route", 210.0), ("Address", 230.0), ("Does", 150.0), ("Sign-In", 120.0), ("State", 80.0)],
            cells: route_cells,
            side: route_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No HTTP routes in this workspace.",
            body: None,
            chart: None,
            demo: || json!([{"id": "r1", "name": "Deploy hook", "description": "CI calls this after a build", "method": "POST", "path": "/hooks/deploy", "kind": "run", "actionId": "p1", "mode": "async", "auth": "token", "hasSecret": true, "timeoutSeconds": 60, "rateLimit": 30, "enabled": true, "owner": "kyle"}, {"id": "r2", "name": "Status page", "method": "GET", "path": "/status", "kind": "static", "files": 3, "auth": "none", "enabled": false}]),
        },
        Tab {
            path: "/api/webhook-tokens",
            query: &[("workspace", "{workspace}")],
            items: Items::Auto,
            admin: true,
            columns: &[("Token", 240.0), ("Last Used", 140.0), ("Expires", 140.0), ("Created", 170.0)],
            cells: token_cells,
            side: token_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: ACTS,
            empty: "No webhook tokens.",
            body: None,
            chart: None,
            demo: || json!([{"id": "t1", "name": "GitHub Actions", "scopes": ["routes:run"], "lastUsed": "2026-11-19T07:00:00Z", "expiresAt": "", "createdBy": "kyle", "createdAt": "2026-10-01T10:00:00Z"}]),
        },
    ],
    web: "/#HTTP%20routes",
    live: "",
    hint: "Administrators only · editing routes, rotating secrets and creating tokens are in the browser",
};
