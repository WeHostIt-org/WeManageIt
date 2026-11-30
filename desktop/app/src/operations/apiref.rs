//! API (Integrations): every operation Core's OpenAPI document describes,
//! with its method, path, area and who may call it. Paths are flattened to
//! rows before the secret filter, since path keys such as
//! `/api/secret-backends` would otherwise be dropped. Trying a call stays in
//! the browser's explorer.

use serde_json::{json, Value};

use super::catalog::{facts, s, tag_cell, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

const METHODS: &[&str] = &["get", "post", "put", "patch", "delete"];

/// One row per operation, sorted by path then method.
fn operations(v: Value) -> Vec<Value> {
    let Some(paths) = v["paths"].as_object() else { return vec![] };
    let mut out = vec![];
    for (path, ops) in paths {
        for m in METHODS {
            let Some(op) = ops.get(*m) else { continue };
            let tag = op["tags"].as_array().and_then(|t| t.first()).and_then(Value::as_str).unwrap_or("");
            out.push(json!({
                "id": format!("{} {path}", m.to_uppercase()),
                "method": m.to_uppercase(),
                "path": path,
                "summary": op["summary"].as_str().or(op["description"].as_str()).unwrap_or(""),
                "area": tag,
                "access": op["x-access"].as_str().unwrap_or(""),
                "opName": op["operationId"].as_str().unwrap_or(""),
            }));
        }
    }
    out
}

fn method_cell(m: &str) -> TableCell {
    let mut c = tag_cell(m, "");
    c.text = m.into();
    c.tone = match m {
        "GET" => 1,
        "DELETE" => 3,
        _ => 2,
    };
    c
}

fn op_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        method_cell(&s(v, "method")),
        cell(s(v, "path").into_owned(), "", 0),
        cell(or_dash(&s(v, "summary")).to_string(), "", 0),
        cell(title_case(&s(v, "area")), "", 0),
        cell(title_case(&s(v, "access")), "", 0),
    ]
}

fn op_side(v: &Value, _now: i64) -> Side {
    facts(
        &s(v, "id"),
        &[
            ("Does", s(v, "summary").into_owned()),
            ("Area", title_case(&s(v, "area"))),
            ("Who May Call", title_case(&s(v, "access"))),
            ("Operation", s(v, "opName").into_owned()),
        ],
        "Requests and responses can be tried in the API explorer in the browser.".into(),
    )
}

pub static API: Spec = Spec {
    slug: "api",
    crumb: "Integrations › API",
    title: "API",
    description: "Every operation Core offers, as its OpenAPI document describes it.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/openapi.json",
        query: &[],
        items: Items::Raw(operations),
        admin: false,
        columns: &[("Method", 80.0), ("Path", 300.0), ("Does", 320.0), ("Area", 130.0), ("Who", 110.0)],
        cells: op_cells,
        side: op_side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "Core did not describe its API.",
        body: None,
        chart: None,
        demo: || {
            Value::Array(operations(json!({"paths": {
                "/api/servers": {"get": {"summary": "List servers", "tags": ["servers"], "x-access": "viewer", "operationId": "listServers"}, "post": {"summary": "Add a server", "tags": ["servers"], "x-access": "admin"}},
                "/api/secret-backends/{id}": {"delete": {"summary": "Remove a secret backend", "tags": ["shared-configuration"], "x-access": "admin"}}
            }})))
        },
    }],
    web: "/#API",
    live: "",
    hint: "Read only · try calls in the API explorer in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn flattens_paths() {
        let rows = (API.tabs[0].demo)();
        let rows = rows.as_array().unwrap();
        assert_eq!(rows.len(), 3);
        assert!(rows.iter().any(|r| s(r, "id") == "DELETE /api/secret-backends/{id}"));
    }
}
