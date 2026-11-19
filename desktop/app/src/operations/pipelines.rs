//! Pipelines (Automation): data pipelines in the chosen workspace, their
//! models with freshness and rows, problems and recent runs, and Run. The
//! model graph, metrics, backfills and rollbacks stay in the browser.

use serde_json::{json, Value};

use super::catalog::{list, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, row, title_case};
use crate::{TableCell, TableRow};

fn pipeline_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let mode = match (v["autoRefresh"].as_bool() == Some(true), v["runOnSourceChange"].as_bool() == Some(true)) {
        (_, true) => "When sources change",
        (true, _) => "On a schedule",
        _ => "By hand",
    };
    vec![
        cell(s(v, "name").into_owned(), or_dash(&s(v, "description")).to_string(), 0),
        cell(or_dash(&s(v, "folder")).to_string(), "", 0),
        cell(mode, "", 0),
        cell(title_case(&s(v, "access")), or_dash(&s(v, "owner")).to_string(), 0),
        cell(time(v, "updatedAt", now, ""), format!("v{}", n(v, "version")), 0),
    ]
}

fn model_row(m: &Value, now: i64) -> TableRow {
    let fresh = m["fresh"].as_bool();
    let mut f = tag_cell(
        match fresh {
            Some(true) => "Fresh",
            Some(false) => "Stale",
            None => "Not Run",
        },
        time(m, "lastSuccess", now, ""),
    );
    f.tone = match fresh {
        Some(true) => 1,
        Some(false) => 2,
        None => 0,
    };
    row("", vec![cell(s(m, "name").into_owned(), title_case(&s(m, "materialize")), 0), f, cell(n(m, "lastRows").to_string(), "", 0)])
}

fn pipeline_side(v: &Value, now: i64) -> Side {
    let loaded = v.get("models").is_some();
    let mut text = vec![];
    for p in list(v, "problems") {
        text.push(format!("Problem in {}: {}", s(p, "action"), s(p, "error")));
    }
    if !s(v, "error").is_empty() {
        text.push(s(v, "error").into_owned());
    }
    let runs: Vec<String> = list(v, "runs")
        .iter()
        .take(5)
        .map(|r| format!("{} {} ({})", title_case(&s(r, "state")), time(r, "createdAt", now, ""), or_dash(&s(r, "reason"))))
        .collect();
    if !runs.is_empty() {
        text.push(format!("Recent runs: {}", runs.join(" · ")));
    }
    if text.is_empty() {
        text.push("No runs yet.".into());
    }
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Model", 170.0), ("Freshness", 140.0), ("Rows", 80.0)],
        rows: list(v, "models").iter().map(|m| model_row(m, now)).collect(),
        empty: if loaded { "No models.".into() } else { "Loading models…".into() },
        text: text.join("\n"),
        buttons: if s(v, "access") == "read" { vec![] } else { vec!["pl-run"] },
    }
}

const ACTS: &[Act] = &[Act {
    id: "pl-run",
    label: "Run Pipeline",
    primary: true,
    method: "POST",
    path: |v| with_id("/api/pipelines/{}/run", v, "id"),
    body: |_| Some(json!({})),
    confirm: Some("Press Run Pipeline again to rebuild every model."),
    done: "Pipeline run started.",
}];

pub static PIPELINES: Spec = Spec {
    slug: "pipelines",
    crumb: "Automation › Pipelines",
    title: "Pipelines",
    description: "Data pipelines in the chosen workspace: their models, freshness and runs.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/pipelines",
        query: &[("workspaceId", "{workspace}")],
        items: Items::Auto,
        admin: false,
        columns: &[("Pipeline", 250.0), ("Folder", 130.0), ("Runs", 160.0), ("Your Access", 130.0), ("Updated", 130.0)],
        cells: pipeline_cells,
        side: pipeline_side,
        detail: Some("/api/pipelines/{id}"),
        stats: None,
        toolbar: &[],
        acts: ACTS,
        empty: "No pipelines in this workspace.",
        body: None,
        chart: None,
        demo: || json!([{"id": "p1", "name": "Sales rollup", "description": "Daily revenue by region", "folder": "Finance", "autoRefresh": true, "access": "edit", "owner": "kyle", "version": 4, "updatedAt": "2026-11-18T10:00:00Z", "models": [{"name": "orders_clean", "materialize": "table", "fresh": true, "lastSuccess": "2026-11-19T06:00:00Z", "lastRows": 18233}, {"name": "revenue_daily", "materialize": "incremental", "fresh": false, "lastRows": 412}], "runs": [{"state": "succeeded", "reason": "schedule", "createdAt": "2026-11-19T06:00:00Z"}]}]),
    }],
    web: "/#Pipelines",
    live: "",
    hint: "Choose the workspace in the page header · the model graph, metrics, backfills and rollbacks are in the browser",
};
