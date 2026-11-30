//! Shared Configuration (Integrations, administrators): the names of shared
//! values Stacks and actions use, with their type, and the secret backends
//! (OpenBao, Vault, Azure Key Vault, AWS Secrets Manager) resources read
//! from. Values themselves are never shown: not secrets, not variables, not
//! references. Adding and editing (forms/integrations.rs) never read a
//! value back; Test Read says only whether a key could be read.

use serde_json::{json, Value};

use super::catalog::{facts, joined, s, tag_cell, time, Act, Items, Side, Spec, Tab};
use crate::rows::cell;
use crate::TableCell;

/// Names and types only. `secret` and `value` would be dropped by the
/// secret filter anyway; the type is kept under a name it leaves alone.
fn names(v: Value) -> Vec<Value> {
    let Value::Array(a) = v else { return vec![] };
    a.iter()
        .map(|x| {
            let kind = if x["reference"].as_bool() == Some(true) {
                "Reference"
            } else if x["secret"].as_bool() == Some(true) {
                "Secret"
            } else {
                "Variable"
            };
            json!({"id": x["name"], "name": x["name"], "kind": kind, "version": x["version"]})
        })
        .collect()
}

fn value_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let kind = s(v, "kind");
    let mut c = tag_cell(&kind, "");
    c.tone = if kind == "Secret" { 2 } else { 0 };
    vec![cell(s(v, "name").into_owned(), "", 0), c]
}

/// The web's row: the name alone.
pub fn card(v: &Value, _now: i64) -> Vec<(&'static str, TableCell)> {
    vec![("", cell(s(v, "name").into_owned(), "", 0))]
}

fn value_side(v: &Value, _now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[("Type", s(v, "kind").into_owned()), ("Use As", format!("${{{}}}", s(v, "name")))],
        "Values are not shown in the desktop app. Edit replaces the value.".into(),
    );
    side.buttons = vec!["sv-edit"];
    side
}

fn kind(k: &str) -> &'static str {
    match k {
        "openbao" => "OpenBao",
        "vault" => "HashiCorp Vault",
        "azure" => "Azure Key Vault",
        "aws" => "AWS Secrets Manager",
        _ => "Other",
    }
}

fn place(v: &Value) -> String {
    let c = &v["config"];
    match s(v, "kind").as_ref() {
        "vault" | "openbao" => format!("{} · {}", s(c, "address"), s(c, "mount")),
        "azure" => s(c, "vaultUrl").into_owned(),
        _ => {
            let e = s(c, "endpoint");
            if e.is_empty() {
                s(c, "region").into_owned()
            } else {
                format!("{} · {e}", s(c, "region"))
            }
        }
    }
}

fn backend_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let mut d = tag_cell(if v["default"].as_bool() == Some(true) { "Default" } else { "" }, "");
    d.tone = 1;
    let ws = if v["workspaces"].as_array().is_none_or(|w| w.is_empty()) { "All workspaces".into() } else { joined(v, "workspaces") };
    vec![
        cell(s(v, "name").into_owned(), kind(&s(v, "kind")), 0),
        cell(place(v), "", 0),
        cell(ws, "", 0),
        d,
        cell(time(v, "updatedAt", now, ""), s(v, "updatedBy").into_owned(), 0),
    ]
}

fn backend_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Kind", kind(&s(v, "kind")).into()),
            ("Where", place(v)),
            ("Namespace", s(&v["config"], "namespace").into_owned()),
            ("Credential", if v["hasSecret"].as_bool() == Some(true) { "Set".into() } else { "None".into() }),
            ("Managed By Core", if v["managed"].as_bool() == Some(true) { "Yes".into() } else { "No".into() }),
            ("Updated", time(v, "updatedAt", now, "")),
        ],
        "Credentials stay sealed on Core. Test Read says only whether a key could be read.".into(),
    );
    side.buttons = vec!["sb-edit", "sb-test"];
    side
}

/// Opens a form (forms/integrations.rs).
const fn form(id: &'static str, label: &'static str) -> Act {
    Act { id, label, primary: false, method: "FORM", path: |_| Some(String::new()), body: |_| None, confirm: None, done: "" }
}

pub static SHARED_CONFIGURATION: Spec = Spec {
    slug: "shared-configuration",
    crumb: "Integrations › Shared Configuration",
    title: "Shared Configuration",
    description: "Manage variables and secrets used by containers, Compose Stacks, and builds.

Workspace values for container environments, Compose interpolation, and build configuration. Changes affect future submissions; accepted jobs keep their snapshots. Stored secret values are never returned here.",
    tab_names: &["Shared Values", "Secret Backends"],
    tabs: &[
        Tab {
            path: "/api/shared-values",
            query: &[],
            items: Items::Raw(names),
            admin: true,
            columns: &[("Name", 320.0), ("Type", 140.0)],
            cells: value_cells,
            side: value_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[form("sv-edit", "Edit")],
            empty: "No shared values.",
            body: None,
            chart: None,
            demo: || {
                Value::Array(names(
                    json!([{"name": "DB_HOST", "value": "x", "secret": false, "version": 1}, {"name": "DB_PASSWORD", "secret": true, "version": 3}, {"name": "SMTP", "reference": true, "secret": false, "version": 1}]),
                ))
            },
        },
        Tab {
            path: "/api/secret-backends",
            query: &[],
            items: Items::Auto,
            admin: true,
            columns: &[("Backend", 200.0), ("Where", 280.0), ("Workspaces", 160.0), ("", 80.0), ("Updated", 140.0)],
            cells: backend_cells,
            side: backend_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[form("sb-edit", "Edit"), form("sb-test", "Test Read")],
            empty: "No secret backends.",
            body: None,
            chart: None,
            demo: || json!([{"id": "b1", "name": "openbao", "kind": "openbao", "config": {"address": "https://openbao.lan:8200", "mount": "kv"}, "hasSecret": true, "workspaces": [], "default": true, "managed": true, "updatedAt": "2026-11-01T10:00:00Z", "updatedBy": "kyle"}]),
        },
    ],
    web: "/#Shared%20configuration",
    live: "api:/secret-backends",
    hint: "Administrators only · values are never shown here; editing replaces a value, and an empty secret keeps the stored one",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn keeps_names_not_values() {
        let rows = (SHARED_CONFIGURATION.tabs[0].demo)();
        let text = rows.to_string();
        assert!(text.contains("DB_PASSWORD") && text.contains("Secret") && !text.contains("\"value\""));
    }
}
