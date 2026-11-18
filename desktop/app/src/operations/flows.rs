//! Flows (mockup 46): flows in the workspace, their last runs, and how they
//! did this week. Run (for flows without inputs) and Cancel; the builder,
//! run inputs and node outputs stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, n, run_cell, running, s, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn last(v: &Value) -> &Value {
    &v["lastRun"]
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    let r = last(v);
    vec![
        cell(s(v, "name").into_owned(), s(v, "description").into_owned(), 0),
        cell(format!("v{}", n(v, "version")), "", 0),
        run_cell(r, now, &s(r, "actor")),
        cell(if n(v, "savedMinutes") > 0 { format!("{} min", n(v, "savedMinutes")) } else { "—".into() }, "", 0),
        cell(time(v, "updatedAt", now, "—"), s(v, "updatedBy").into_owned(), 0),
    ]
}

fn side(v: &Value, now: i64) -> Side {
    let r = last(v);
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Version", format!("v{}", n(v, "version"))),
            ("Access", title_case(&s(v, "access"))),
            ("Last Run", if r.is_object() { format!("{} {}", title_case(&s(r, "state")), time(r, "createdAt", now, "")) } else { String::new() }),
            ("Saves", if n(v, "savedMinutes") > 0 { format!("{} min a run", n(v, "savedMinutes")) } else { String::new() }),
        ],
        "Run starts it with no inputs and asks once more; flows that need inputs are run from the browser. Inputs and outputs are not shown here.".into(),
    );
    if matches!(s(v, "access").as_ref(), "run" | "write" | "") {
        side.buttons = if running(r) { vec!["fl-cancel", "fl-run"] } else { vec!["fl-run"] };
    }
    side
}

const ACTS: &[Act] = &[
    Act {
        id: "fl-cancel",
        label: "Cancel",
        primary: false,
        method: "POST",
        path: |v| if running(last(v)) { with_id("/api/flow-runs/{}/cancel", last(v), "jobId") } else { None },
        body: |_| None,
        confirm: None,
        done: "Canceling the run.",
    },
    Act {
        id: "fl-run",
        label: "Run…",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/flows/{}/run", v, "id"),
        body: |v| Some(json!({"version": n(v, "version"), "input": {}})),
        confirm: Some("Run this flow now, with no inputs?"),
        done: "Flow started; it shows on Executions.",
    },
];

/// The period's totals beside the one before, one row per measure.
fn insights(v: Value) -> Vec<Value> {
    let (cur, prev) = (&v["current"], &v["previous"]);
    let row = |id: &str, label: &str, key: &str, fmt: fn(i64) -> String| {
        let d = n(cur, key) - n(prev, key);
        let change = if d == 0 { "—".to_string() } else { format!("{}{}", if d > 0 { "+" } else { "−" }, fmt(d.abs())) };
        json!({"id": id, "label": label, "current": fmt(n(cur, key)), "previous": fmt(n(prev, key)), "delta": d, "change": change})
    };
    let count: fn(i64) -> String = |x| x.to_string();
    let secs: fn(i64) -> String = |x| {
        if x >= 3600 {
            format!("{:.1} h", x as f64 / 3600.0)
        } else if x >= 60 {
            format!("{} min", x / 60)
        } else {
            format!("{x} s")
        }
    };
    vec![
        row("runs", "Runs", "runs", count),
        row("succeeded", "Succeeded", "succeeded", count),
        row("failed", "Failed", "failed", count),
        row("cancelled", "Canceled", "cancelled", count),
        row("average", "Average Time", "averageSeconds", secs),
        row("saved", "Time Saved", "savedSeconds", secs),
    ]
}

fn insight_cells(v: &Value, _: i64) -> Vec<TableCell> {
    let d = n(v, "delta");
    let bad = matches!(s(v, "id").as_ref(), "failed" | "cancelled" | "average");
    let tone = if d == 0 {
        0
    } else if (d > 0) != bad {
        1
    } else {
        3
    };
    vec![
        cell(s(v, "label").into_owned(), "", 0),
        cell(s(v, "current").into_owned(), "", 0),
        cell(or_dash(&s(v, "previous")).to_string(), "", 0),
        cell(s(v, "change").into_owned(), "", tone),
    ]
}

fn insight_side(v: &Value, _: i64) -> Side {
    facts(
        &s(v, "label"),
        &[("Last 7 Days", s(v, "current").into_owned()), ("7 Days Before", s(v, "previous").into_owned())],
        "Your flows' runs over the last week, beside the week before.".into(),
    )
}

pub static FLOWS: Spec = Spec {
    slug: "flows",
    crumb: "Automation › Flows",
    title: "Flows",
    description: "Visual workflows across scripts, connections and people.",
    tab_names: &["Flows", "Insights"],
    tabs: &[
        Tab {
            path: "/api/flows",
            query: &[("workspace", "{workspace}")],
            items: Items::Auto,
            admin: false,
            columns: &[("Flow", 320.0), ("Version", 90.0), ("Last Run", 220.0), ("Saves", 100.0), ("Updated", 150.0)],
            cells,
            side,
            detail: None,
            stats: None,
            toolbar: &["fl-cancel", "fl-run"],
            acts: ACTS,
            empty: "No flows in this workspace.",
            body: None,
            chart: None,
            demo: || {
                json!([
                    {"id": "f1", "name": "Onboard a customer", "description": "Create accounts, send welcome", "version": 9, "access": "write", "savedMinutes": 25, "updatedBy": "sam", "updatedAt": "2026-11-10T10:00:00Z",
                     "lastRun": {"jobId": "j1", "state": "running", "actor": "kyle", "createdAt": "2026-11-18T09:20:00Z", "startedAt": "2026-11-18T09:20:00Z"}},
                    {"id": "f2", "name": "Nightly report", "version": 3, "access": "run", "updatedBy": "alex", "updatedAt": "2026-10-01T10:00:00Z",
                     "lastRun": {"jobId": "j2", "state": "succeeded", "actor": "schedule", "createdAt": "2026-11-18T02:00:00Z", "startedAt": "2026-11-18T02:00:00Z"}}
                ])
            },
        },
        Tab {
            path: "/api/flows/insights",
            query: &[("period", "7d"), ("workspace", "{workspace}")],
            items: Items::With(insights),
            admin: false,
            columns: &[("Measure", 260.0), ("Last 7 Days", 160.0), ("7 Days Before", 160.0), ("Change", 120.0)],
            cells: insight_cells,
            side: insight_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No runs yet.",
            body: None,
            chart: None,
            demo: || {
                Value::Array(insights(json!({
                    "current": {"runs": 412, "succeeded": 398, "failed": 9, "cancelled": 5, "averageSeconds": 74, "savedSeconds": 61200},
                    "previous": {"runs": 380, "succeeded": 360, "failed": 14, "cancelled": 6, "averageSeconds": 81, "savedSeconds": 55800}
                })))
            },
        },
    ],
    web: "/#Flows",
    live: "api:/flows",
    hint: "Run… starts a flow with no inputs (asks once more) · Cancel stops a run · the builder, inputs and outputs stay in the browser",
};
