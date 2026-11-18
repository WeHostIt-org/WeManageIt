//! Procedures (mockup 31): staged steps run across servers. Run Now and
//! Cancel; editing, webhooks and step arguments stay in the browser.

use serde_json::{json, Value};

use super::catalog::{cancel_job, first, list, n, plural, s, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, row};
use crate::TableCell;

fn steps(v: &Value) -> usize {
    list(v, "stages").iter().map(|st| list(st, "steps").len()).sum()
}

/// The last run, once the detail (its executions) has loaded.
fn last(v: &Value) -> &Value {
    list(v, "items").first().unwrap_or(&Value::Null)
}

fn cells(v: &Value, _: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), s(v, "description").into_owned(), 0),
        cell(format!("{} · {}", plural(list(v, "stages").len(), "stage"), plural(steps(v), "step")), "", 0),
        cell(if v["webhook"].as_bool() == Some(true) { "Yes" } else { "—" }, "", 0),
        cell(format!("v{}", n(v, "version")), "", 0),
    ]
}

fn side(v: &Value, now: i64) -> Side {
    let rows = list(v, "stages")
        .iter()
        .enumerate()
        .map(|(i, st)| row(&i.to_string(), vec![cell(first(st, &["name"]).into_owned(), "", 0), cell(list(st, "steps").len().to_string(), "", 0)]))
        .collect();
    let run = last(v);
    let ran = if run.is_object() { format!("Last run: {} {}. ", s(run, "state"), super::catalog::time(run, "createdAt", now, "")) } else { String::new() };
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Stage", 260.0), ("Steps", 120.0)],
        rows,
        empty: "No stages.".into(),
        text: format!("{ran}Runs with administrator rights on its targets; Run Now asks once more. Step arguments are not shown here."),
        buttons: if cancel_job(run).is_some() { vec!["pr-cancel", "pr-run"] } else { vec!["pr-run"] },
    }
}

const ACTS: &[Act] = &[
    Act {
        id: "pr-run",
        label: "Run Now…",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/procedures/{}/run", v, "id"),
        body: |v| Some(json!({"version": n(v, "version")})),
        confirm: Some("Run this procedure on its targets now?"),
        done: "Procedure started; it shows on Executions.",
    },
    Act {
        id: "pr-cancel",
        label: "Cancel",
        primary: false,
        method: "POST",
        path: |v| cancel_job(last(v)),
        body: |_| None,
        confirm: None,
        done: "Canceling the run.",
    },
];

pub static PROCEDURES: Spec = Spec {
    slug: "procedures",
    crumb: "Automation › Procedures",
    title: "Procedures",
    description: "Staged steps run across your servers, by hand, on a schedule or from a webhook.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/procedures",
        query: &[("workspace", "{workspace}")],
        items: Items::Auto,
        admin: true,
        columns: &[("Procedure", 340.0), ("Stages", 200.0), ("Webhook", 100.0), ("Version", 100.0)],
        cells,
        side,
        detail: Some("/api/jobs?kind=procedure.run&resource=procedure:{id}"),
        stats: None,
        toolbar: &["pr-cancel", "pr-run"],
        acts: ACTS,
        empty: "No procedures in this workspace.",
        body: None,
        chart: None,
        demo: || {
            let stage = |name: &str, k: usize| json!({"name": name, "steps": vec![json!({"action": "x"}); k]});
            json!([
                {"id": "p1", "name": "Patch Docker hosts", "description": "Drain, update, reboot, check", "version": 12, "webhook": true,
                 "stages": [stage("Drain", 2), stage("Update", 3), stage("Reboot", 2), stage("Check", 2)]},
                {"id": "p2", "name": "Rotate TLS certificates", "version": 4, "stages": [stage("Renew", 2), stage("Reload", 1)]},
                {"id": "p3", "name": "Clean old images", "description": "docker image prune on every host", "version": 2, "webhook": true, "stages": [stage("Prune", 1)]}
            ])
        },
    }],
    web: "/#Procedures",
    live: "api:/procedures",
    hint: "Run Now… asks once more and the run shows on Executions · Cancel stops a run under way · editing, webhooks and their secrets stay in the browser",
};
