//! Data Tables (mockup 45): the workspace database's tables and views, by
//! schema. Structure only: rows are customer data and are never read here;
//! browsing rows, SQL and every change stay in the browser.

use serde_json::{json, Value};

use super::catalog::{list, n, rows_of, s, Items, Side, Spec, Tab};
use crate::rows::{cell, title_case};
use crate::TableCell;

/// Schemas flattened into one list of tables.
fn tables(v: Value) -> Vec<Value> {
    let schemas = match v {
        Value::Array(a) => a,
        _ => vec![],
    };
    schemas
        .into_iter()
        .flat_map(|sc| {
            let schema = s(&sc, "name").into_owned();
            list(&sc, "tables")
                .iter()
                .map(|t| {
                    let mut t = t.clone();
                    t["schema"] = json!(schema);
                    t["id"] = json!(format!("{schema}.{}", s(&t, "name")));
                    t
                })
                .collect::<Vec<_>>()
        })
        .collect()
}

fn cells(v: &Value, _: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), "", 0),
        cell(s(v, "schema").into_owned(), "", 0),
        cell(title_case(&s(v, "kind")), "", 0),
        cell(format!("~{}", n(v, "rows")), "", 0),
        cell(list(v, "columns").len().to_string(), "", 0),
    ]
}

fn side(v: &Value, _: i64) -> Side {
    let rows = rows_of(v, "columns", |c| {
        let sub = if c["nullable"].as_bool() == Some(true) { "Optional".to_string() } else { "Required".to_string() };
        vec![cell(s(c, "name").into_owned(), sub, 0), cell(s(c, "type").into_owned(), "", 0)]
    });
    Side {
        title: format!("{}.{}", s(v, "schema"), s(v, "name")),
        columns: vec![("Column", 220.0), ("Type", 160.0)],
        rows,
        empty: "No columns.".into(),
        text: "Rows are not read here. Browsing rows, SQL and changes are in the browser.".into(),
        buttons: vec![],
    }
}

pub static DATATABLES: Spec = Spec {
    slug: "datatables",
    crumb: "Automation › Data Tables",
    title: "Data Tables",
    description: "Tables and views in the workspace's database.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/workspaces/{workspace}/datatables/schema",
        query: &[],
        items: Items::With(tables),
        admin: false,
        columns: &[("Table", 280.0), ("Schema", 140.0), ("Kind", 160.0), ("Rows", 110.0), ("Columns", 100.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No tables, or no database is set up for this workspace.",
        body: None,
        chart: None,
        demo: || {
            Value::Array(tables(json!([
                {"name": "public", "tables": [
                    {"name": "orders", "kind": "table", "rows": 182400, "key": ["id"], "columns": [{"name": "id", "type": "bigint"}, {"name": "customer", "type": "text"}, {"name": "total", "type": "numeric", "nullable": true}]},
                    {"name": "daily_totals", "kind": "materialized view", "rows": 365, "columns": [{"name": "day", "type": "date"}, {"name": "total", "type": "numeric"}]}
                ]},
                {"name": "audit", "tables": [{"name": "events", "kind": "table", "rows": 2100000, "columns": [{"name": "at", "type": "timestamptz"}]}]}
            ])))
        },
    }],
    web: "/#Data%20tables",
    live: "api:/workspaces",
    hint: "Structure only · rows, SQL and changes stay in the browser",
};
