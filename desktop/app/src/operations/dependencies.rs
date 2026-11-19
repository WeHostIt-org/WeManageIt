//! Dependencies (Automation, administrators): package sets actions install
//! (Python, Node and the like) and the dependency caches kept on servers.
//! Registries and cache settings, editing sets and removing caches stay in
//! the browser (a cache's key, needed to remove it, is not kept here).

use serde_json::{json, Value};

use super::catalog::{facts, joined, list, s, tag_cell, time, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn packages(v: &Value) -> Vec<String> {
    s(v, "content").lines().map(str::trim).filter(|l| !l.is_empty() && !l.starts_with('#')).map(str::to_string).collect()
}

fn set_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let mut d = tag_cell(if v["default"].as_bool() == Some(true) { "Default" } else { "" }, "");
    d.tone = 1;
    vec![
        cell(s(v, "name").into_owned(), "", 0),
        cell(title_case(&s(v, "ecosystem")), "", 0),
        cell(packages(v).len().to_string(), "", 0),
        d,
        cell(time(v, "updatedAt", now, ""), s(v, "updatedBy").into_owned(), 0),
    ]
}

fn set_side(v: &Value, _now: i64) -> Side {
    let p = packages(v);
    facts(
        &s(v, "name"),
        &[("Ecosystem", title_case(&s(v, "ecosystem"))), ("Default", if v["default"].as_bool() == Some(true) { "Yes".into() } else { "No".into() })],
        if p.is_empty() { "No packages.".into() } else { format!("Packages:\n{}", p.join("\n")) },
    )
}

fn cache_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(or_dash(&s(v, "environment")).to_string(), "", 0),
        cell(title_case(&s(v, "installer")), s(v, "image").into_owned(), 0),
        cell(list(v, "packages").len().to_string(), "", 0),
        cell(or_dash(&s(v, "volume")).to_string(), if v["fromS3"].as_bool() == Some(true) { "Restored from S3" } else { "" }, 0),
        cell(time(v, "usedAt", now, ""), "", 0),
    ]
}

fn cache_side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "environment"),
        &[
            ("Installer", title_case(&s(v, "installer"))),
            ("Image", s(v, "image").into_owned()),
            ("Volume", s(v, "volume").into_owned()),
            ("Last Used", time(v, "usedAt", now, "")),
            ("Packages", joined(v, "packages")),
        ],
        "Caches are removed in the browser.".into(),
    )
}

/// Caches keyed by server and volume, since their own key is filtered out.
fn caches(v: Value) -> Vec<Value> {
    let Value::Array(a) = v else { return vec![] };
    a.into_iter()
        .map(|mut c| {
            c["id"] = format!("{}/{}", s(&c, "environmentId"), s(&c, "volume")).into();
            c
        })
        .collect()
}

pub static DEPENDENCIES: Spec = Spec {
    slug: "dependencies",
    crumb: "Automation › Dependencies",
    title: "Dependencies",
    description: "Package sets actions install, and the dependency caches kept on servers.",
    tab_names: &["Dependency Sets", "Caches On Servers"],
    tabs: &[
        Tab {
            path: "/api/action-dependency-sets",
            query: &[("workspace", "{workspace}")],
            items: Items::Auto,
            admin: true,
            columns: &[("Set", 240.0), ("Ecosystem", 120.0), ("Packages", 90.0), ("", 90.0), ("Updated", 140.0)],
            cells: set_cells,
            side: set_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No dependency sets in this workspace.",
            body: None,
            chart: None,
            demo: || json!([{"id": "d1", "name": "Data tools", "ecosystem": "python", "content": "pandas==2.2\nrequests\n# pinned for now\npyarrow", "default": true, "updatedAt": "2026-11-01T10:00:00Z", "updatedBy": "kyle"}]),
        },
        Tab {
            path: "/api/action-dependencies/caches",
            query: &[],
            items: Items::With(caches),
            admin: true,
            columns: &[("Server", 160.0), ("Installer", 200.0), ("Packages", 90.0), ("Volume", 200.0), ("Last Used", 130.0)],
            cells: cache_cells,
            side: cache_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No caches on servers yet.",
            body: None,
            chart: None,
            demo: || {
                Value::Array(caches(
                    json!([{"environmentId": "e1", "environment": "nas-01", "volume": "wmi-deps-pip-3f2a", "installer": "pip", "image": "python:3.12-slim", "packages": ["pandas", "requests", "pyarrow"], "fromS3": false, "usedAt": "2026-11-19T06:00:00Z"}]),
                ))
            },
        },
    ],
    web: "/#Dependencies",
    live: "",
    hint: "Administrators only · editing sets, registries and cache settings, and removing caches, are in the browser",
};
