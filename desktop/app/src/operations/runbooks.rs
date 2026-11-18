//! Runbooks (mockup 32): step-by-step guides and their runs. Starting a
//! run, working through its steps and editing stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, first, n, run_cell, s, tag_cell, time, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash};
use crate::TableCell;

fn progress(v: &Value) -> String {
    let p = &v["progress"];
    if p.is_object() {
        format!("{} of {} steps", n(p, "done"), n(p, "total"))
    } else {
        String::new()
    }
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    let last = &v["lastRun"];
    let mut run = run_cell(last, now, "");
    if super::catalog::running(last) {
        run.sub = progress(last).into();
    }
    vec![
        cell(s(v, "name").into_owned(), s(v, "description").into_owned(), 0),
        cell(or_dash(&s(v, "owner")).to_string(), "", 0),
        cell(if n(v, "published") > 0 { format!("v{}", n(v, "published")) } else { "Draft".into() }, "", 0),
        cell(n(v, "openRuns").to_string(), "", 0),
        run,
    ]
}

fn side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "name"),
        &[
            ("Owner", s(v, "owner").into_owned()),
            ("Published", if n(v, "published") > 0 { format!("v{}", n(v, "published")) } else { "Not yet".into() }),
            ("Open Runs", n(v, "openRuns").to_string()),
            ("Updated", time(v, "updatedAt", now, "")),
        ],
        "Runs are worked through step by step in the browser.".into(),
    )
}

fn run_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(format!("#{} {}", n(v, "number"), s(v, "title")), s(v, "runbookName").into_owned(), 0),
        cell(or_dash(&first(&v["subject"], &["name"])).to_string(), "", 0),
        tag_cell(&s(v, "state"), ""),
        cell(progress(v), "", 0),
        cell(time(v, "startedAt", now, "—"), s(v, "startedBy").into_owned(), 0),
    ]
}

fn run_side(v: &Value, now: i64) -> Side {
    facts(
        &format!("#{} {}", n(v, "number"), s(v, "title")),
        &[
            ("Runbook", s(v, "runbookName").into_owned()),
            ("Progress", progress(v)),
            ("Started", format!("{} by {}", time(v, "startedAt", now, ""), s(v, "startedBy"))),
            ("Finished", time(v, "finishedAt", now, "")),
        ],
        "Open in Browser works through the steps.".into(),
    )
}

pub static RUNBOOKS: Spec = Spec {
    slug: "runbooks",
    crumb: "Automation › Runbooks",
    title: "Runbooks",
    description: "Step-by-step guides for people, with checks and commands, and their runs.",
    tab_names: &["Runbooks", "Runs"],
    tabs: &[
        Tab {
            path: "/api/runbooks",
            query: &[("workspace", "{workspace}")],
            items: Items::Auto,
            admin: false,
            columns: &[("Runbook", 340.0), ("Owner", 120.0), ("Published", 110.0), ("Open Runs", 100.0), ("Last Run", 170.0)],
            cells,
            side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No runbooks in this workspace.",
            body: None,
            chart: None,
            demo: || {
                json!([
                    {"id": "r1", "name": "Restore a Postgres database", "owner": "alex", "published": 7, "openRuns": 1,
                     "lastRun": {"state": "running", "startedAt": "2026-11-18T09:00:00Z", "progress": {"done": 4, "total": 11}}},
                    {"id": "r2", "name": "Rotate the GitLab runner token", "owner": "kyle", "published": 3, "openRuns": 0, "lastRun": {"state": "completed", "startedAt": "2026-11-16T10:12:00Z"}},
                    {"id": "r3", "name": "Onboard a new server", "owner": "sam", "published": 12, "openRuns": 0}
                ])
            },
        },
        Tab {
            path: "/api/runbook-runs",
            query: &[("workspace", "{workspace}")],
            items: Items::At("/runs"),
            admin: false,
            columns: &[("Run", 320.0), ("Subject", 150.0), ("State", 120.0), ("Progress", 130.0), ("Started", 160.0)],
            cells: run_cells,
            side: run_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No runs yet.",
            body: None,
            chart: None,
            demo: || json!([{"id": "x", "number": 41, "title": "Restore orders DB", "runbookName": "Restore a Postgres database", "state": "running", "progress": {"done": 4, "total": 11}, "startedBy": "alex", "startedAt": "2026-11-18T09:00:00Z"}]),
        },
    ],
    web: "/#Runbooks",
    live: "api:/runbooks",
    hint: "Runbooks and their runs · starting a run, working through steps and editing stay in the browser",
};
