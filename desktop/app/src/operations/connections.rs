//! Connections (mockup 43): resources, credentials and resource types in
//! the workspace. Test; values, sealed fields and OAuth tokens are never
//! read, and connecting, editing and removing stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, first, joined, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn resource_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), s(v, "description").into_owned(), 0),
        cell(title_case(&s(v, "type")), "", 0),
        cell(or_dash(&s(v, "folder")).to_string(), "", 0),
        cell(title_case(&s(v, "access")), "", 0),
        cell(time(v, "updatedAt", now, "—"), s(v, "updatedBy").into_owned(), 0),
    ]
}

fn resource_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Type", title_case(&s(v, "type"))),
            ("Folder", s(v, "folder").into_owned()),
            ("Access", title_case(&s(v, "access"))),
            ("Updated", format!("{} by {}", time(v, "updatedAt", now, ""), s(v, "updatedBy"))),
        ],
        "Its settings and sealed fields are not shown here. Test contacts the system it points at.".into(),
    );
    if matches!(s(v, "access").as_ref(), "use" | "edit" | "") {
        side.buttons = vec!["cn-test"];
    }
    side
}

fn credential_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), title_case(&s(v, "type")), 0),
        tag_cell(&s(v, "status"), s(v, "error").into_owned()),
        cell(or_dash(&s(v, "connectedBy")).to_string(), time(v, "connectedAt", now, ""), 0),
        cell(n(v, "uses").to_string(), "", 0),
        cell(time(v, "lastUsedAt", now, "Never"), s(v, "lastUsedIn").into_owned(), 0),
    ]
}

fn credential_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Status", title_case(&s(v, "status"))),
            ("Allowed Hosts", joined(v, "allowedHosts")),
            ("Connected", format!("{} {}", s(v, "connectedBy"), time(v, "connectedAt", now, ""))),
            ("Refreshed", time(v, "refreshedAt", now, "")),
            ("Expires", time(v, "expiresAt", now, "")),
            ("Last Used", time(v, "lastUsedAt", now, "")),
        ],
        "Tokens are never shown. Connecting and reconnecting are in the browser.".into(),
    );
    side.buttons = vec!["cn-test"];
    side
}

fn type_cells(v: &Value, _: i64) -> Vec<TableCell> {
    vec![
        cell(first(v, &["title", "name"]).into_owned(), s(v, "description").into_owned(), 0),
        cell(s(v, "name").into_owned(), "", 0),
        cell(if v["builtin"].as_bool() == Some(true) { "Built In" } else { "Custom" }, "", 0),
        cell(if v["testable"].as_bool() == Some(true) { "Yes" } else { "No" }, "", 0),
    ]
}

fn type_side(v: &Value, _: i64) -> Side {
    facts(
        &first(v, &["title", "name"]),
        &[
            ("Name", s(v, "name").into_owned()),
            ("Kind", if v["credential"].as_bool() == Some(true) { "Credential".into() } else { "Resource".into() }),
            ("Description", s(v, "description").into_owned()),
        ],
        "Types are edited in the browser.".into(),
    )
}

const ACTS: &[Act] = &[Act {
    id: "cn-test",
    label: "Test",
    primary: true,
    method: "POST",
    path: |v| with_id("/api/connection-resources/{}/test", v, "id"),
    body: |_| None,
    confirm: None,
    done: "Tested.",
}];

pub static CONNECTIONS: Spec = Spec {
    slug: "connections",
    crumb: "Automation › Connections",
    title: "Connections",
    description: "Databases, services and accounts that scripts and flows connect to.",
    tab_names: &["Resources", "Credentials", "Types"],
    tabs: &[
        Tab {
            path: "/api/connection-resources",
            query: &[("workspaceId", "{workspace}")],
            items: Items::Auto,
            admin: false,
            columns: &[("Resource", 320.0), ("Type", 140.0), ("Folder", 140.0), ("Access", 90.0), ("Updated", 160.0)],
            cells: resource_cells,
            side: resource_side,
            detail: None,
            stats: None,
            toolbar: &["cn-test"],
            acts: ACTS,
            empty: "No resources in this workspace.",
            body: None,
            chart: None,
            demo: || {
                json!([
                    {"id": "c1", "name": "orders-db", "description": "Primary Postgres", "type": "postgresql", "folder": "data", "access": "edit", "value": {"host": "db"}, "secrets": ["password"], "updatedBy": "alex", "updatedAt": "2026-11-12T10:00:00Z"},
                    {"id": "c2", "name": "slack-ops", "type": "slack", "access": "use", "updatedBy": "kyle", "updatedAt": "2026-10-02T10:00:00Z"}
                ])
            },
        },
        Tab {
            path: "/api/credentials",
            query: &[("workspaceId", "{workspace}")],
            items: Items::At("/credentials"),
            admin: false,
            columns: &[("Credential", 280.0), ("Status", 160.0), ("Connected By", 160.0), ("Uses", 70.0), ("Last Used", 170.0)],
            cells: credential_cells,
            side: credential_side,
            detail: None,
            stats: None,
            toolbar: &["cn-test"],
            acts: ACTS,
            empty: "No credentials in this workspace.",
            body: None,
            chart: None,
            demo: || json!([{"id": "k1", "name": "GitHub (ops bot)", "type": "github", "status": "connected", "connectedBy": "kyle", "connectedAt": "2026-09-01T10:00:00Z", "uses": 14, "lastUsedAt": "2026-11-18T07:00:00Z", "lastUsedIn": "flow onboard"}]),
        },
        Tab {
            path: "/api/resource-types",
            query: &[("workspaceId", "{workspace}")],
            items: Items::Auto,
            admin: false,
            columns: &[("Type", 320.0), ("Name", 160.0), ("Source", 110.0), ("Testable", 90.0)],
            cells: type_cells,
            side: type_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No resource types.",
            body: None,
            chart: None,
            demo: || json!([{"id": "t1", "name": "postgresql", "title": "PostgreSQL", "builtin": true, "testable": true}, {"id": "t2", "name": "acme-api", "title": "Acme API", "testable": false}]),
        },
    ],
    web: "/#Connections",
    live: "api:/connection-resources",
    hint: "Test contacts the system · values, sealed fields and tokens are never shown · connecting and editing stay in the browser",
};
