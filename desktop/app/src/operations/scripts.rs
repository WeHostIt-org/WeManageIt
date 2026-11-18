//! Scripts (mockup 47): the workspace's scripts and their recent runs. Run
//! (with default arguments) and Cancel; code, arguments, results and the
//! editor stay in the browser.

use serde_json::{json, Value};

use super::catalog::{cancel_job, n, rows_of, run_cell, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, title_case};
use crate::TableCell;

fn last(v: &Value) -> &Value {
    &v["lastRun"]
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    let r = last(v);
    vec![
        cell(s(v, "name").into_owned(), s(v, "description").into_owned(), 0),
        cell(title_case(&s(v, "runtime")), "", 0),
        cell(format!("v{}", n(v, "version")), "", 0),
        run_cell(r, now, &s(r, "actor")),
        cell(time(v, "updatedAt", now, "—"), s(v, "updatedBy").into_owned(), 0),
    ]
}

/// Recent runs, once loaded.
fn side(v: &Value, now: i64) -> Side {
    let rows = rows_of(v, "detail", |r| {
        let kind = if r["test"].as_bool() == Some(true) { "Test" } else { "Run" };
        vec![cell(time(r, "createdAt", now, "—"), format!("{kind} · v{}", n(r, "version")), 0), tag_cell(&s(r, "state"), s(r, "actor").into_owned())]
    });
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Started", 200.0), ("State", 180.0)],
        rows: rows.into_iter().take(20).collect(),
        empty: if v.get("detail").is_some() { "No runs yet.".into() } else { "Loading its runs…".into() },
        text: "Run uses the default arguments and asks once more. Code, arguments and results are not shown here.".into(),
        buttons: if cancel_job(last(v)).is_some() { vec!["sc-cancel", "sc-run"] } else { vec!["sc-run"] },
    }
}

const ACTS: &[Act] = &[
    Act {
        id: "sc-cancel",
        label: "Cancel",
        primary: false,
        method: "POST",
        path: |v| cancel_job(last(v)),
        body: |_| None,
        confirm: None,
        done: "Canceling the run.",
    },
    Act {
        id: "sc-run",
        label: "Run…",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/actions/{}/run", v, "id"),
        body: |v| Some(json!({"version": n(v, "version"), "arguments": {}})),
        confirm: Some("Run this script now, with its default arguments?"),
        done: "Script started; it shows on Executions.",
    },
];

pub static SCRIPTS: Spec = Spec {
    slug: "scripts",
    crumb: "Automation › Scripts",
    title: "Scripts",
    description: "Scripts in the workspace, run by hand, from flows or on a schedule.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/actions",
        query: &[("workspace", "{workspace}")],
        items: Items::Auto,
        admin: true,
        columns: &[("Script", 320.0), ("Runtime", 120.0), ("Version", 90.0), ("Last Run", 220.0), ("Updated", 150.0)],
        cells,
        side,
        detail: Some("/api/actions/{id}/runs"),
        stats: None,
        toolbar: &["sc-cancel", "sc-run"],
        acts: ACTS,
        empty: "No scripts in this workspace.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "a1", "name": "export-orders", "description": "Orders to Parquet", "runtime": "python", "version": 6, "updatedBy": "alex", "updatedAt": "2026-11-11T10:00:00Z",
                 "lastRun": {"id": "j7", "state": "succeeded", "actor": "schedule", "createdAt": "2026-11-18T03:00:00Z"},
                 "detail": [{"id": "j7", "state": "succeeded", "actor": "schedule", "version": 6, "createdAt": "2026-11-18T03:00:00Z"}, {"id": "j6", "state": "failed", "actor": "kyle", "test": true, "version": 6, "createdAt": "2026-11-17T15:00:00Z"}]},
                {"id": "a2", "name": "rotate-logs", "runtime": "bash", "version": 2, "updatedBy": "kyle", "updatedAt": "2026-09-20T10:00:00Z"}
            ])
        },
    }],
    web: "/#Actions",
    live: "api:/actions",
    hint: "Run… uses the default arguments (asks once more) · Cancel stops a run · code, arguments and results stay in the browser",
};
