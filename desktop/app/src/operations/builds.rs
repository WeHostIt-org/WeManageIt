//! Image Builds (mockup 37) and Build Runners (mockup 38). Build Now and
//! Check; build arguments, Dockerfiles, cloud credentials and setup
//! scripts are not shown.

use serde_json::{json, Value};

use super::catalog::{facts, first, joined, list, n, rows_of, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn source(v: &Value) -> String {
    match s(v, "source").as_ref() {
        "git" => {
            let commit: String = first(v, &["lastCommit", "commit"]).chars().take(7).collect();
            format!("Git · {}{}", or_dash(&s(v, "branch")), if commit.is_empty() { String::new() } else { format!("@{commit}") })
        }
        "inline" => "Inline Dockerfile".into(),
        "host" => "Folder on the server".into(),
        other => title_case(other),
    }
}

fn build_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), if n(v, "number") > 0 { format!("#{}", n(v, "number")) } else { String::new() }, 0),
        cell(source(v), "", 0),
        cell(or_dash(&s(v, "image")).to_string(), "", 0),
        cell(or_dash(&first(v, &["builderName", "environment"])).to_string(), "", 0),
        cell(time(v, "lastBuiltAt", now, "Never"), "", 0),
        cell(if v["push"].as_bool() == Some(true) { "Yes" } else { "No" }, "", 0),
    ]
}

fn build_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Source", source(v)),
            ("Image", s(v, "image").into_owned()),
            ("Tags", joined(v, "tags")),
            ("Runner", first(v, &["builderName", "environment"]).into_owned()),
            ("Last Built", time(v, "lastBuiltAt", now, "Never")),
            ("Last Images", joined(v, "lastImages")),
        ],
        "Build arguments, secrets and the Dockerfile are not shown here. Build Now shows on Executions.".into(),
    );
    side.buttons = vec!["ib-run"];
    side
}

const BUILD_ACTS: &[Act] = &[Act {
    id: "ib-run",
    label: "Build Now",
    primary: true,
    method: "POST",
    path: |v| with_id("/api/builds/{}/run", v, "id"),
    body: |_| None,
    confirm: None,
    done: "Building; it shows on Executions.",
}];

pub static BUILDS: Spec = Spec {
    slug: "builds",
    crumb: "Automation › Image Builds",
    title: "Image Builds",
    description: "Images built from Git or a Dockerfile, on your build runners.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/builds",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("Build", 200.0), ("Source", 200.0), ("Image", 260.0), ("Runner", 130.0), ("Last Built", 140.0), ("Push", 70.0)],
        cells: build_cells,
        side: build_side,
        detail: None,
        stats: None,
        toolbar: &["ib-run"],
        acts: BUILD_ACTS,
        empty: "No image builds.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "b1", "name": "wmi-web", "number": 214, "source": "git", "branch": "main", "lastCommit": "a91c2e7f", "image": "registry.example.com/wmi/web", "tags": ["latest", "3.42.0"],
                 "builderName": "docker-03", "lastBuiltAt": "2026-11-18T07:12:00Z", "push": true, "args": {"NPM_TOKEN": "x"}},
                {"id": "b2", "name": "probe", "number": 33, "source": "inline", "image": "wemanageit/probe", "builderName": "AWS spot", "lastBuiltAt": "2026-11-16T10:00:00Z"}
            ])
        },
    }],
    web: "/#Image%20builds",
    live: "api:/builds",
    hint: "Build Now builds (and pushes, when set) and shows on Executions · editing stays in the browser",
};

fn runner_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let servers = list(v, "servers");
    let online = servers.iter().filter(|x| x["online"].as_bool() == Some(true)).count();
    let busy = list(v, "instances").iter().filter(|i| matches!(s(i, "state").as_ref(), "running" | "pending" | "launching")).count();
    vec![
        cell(s(v, "name").into_owned(), s(&v["aws"], "region").into_owned(), 0),
        cell(if s(v, "kind") == "aws" { "AWS".to_string() } else { "Servers".into() }, "", 0),
        cell(n(v, "slots").to_string(), "", 0),
        cell(if servers.is_empty() { "—".into() } else { format!("{online} of {} online", servers.len()) }, "", if online < servers.len() { 2 } else { 0 }),
        cell(if s(v, "kind") == "aws" { format!("{busy} running") } else { "—".into() }, "", 0),
        cell(time(v, "updatedAt", now, "—"), "", 0),
    ]
}

fn runner_side(v: &Value, _: i64) -> Side {
    let rows = rows_of(v, "servers", |x| {
        let state = if x["online"].as_bool() != Some(true) {
            "offline"
        } else if x["busy"].as_bool() == Some(true) {
            "running"
        } else {
            "online"
        };
        vec![cell(s(x, "name").into_owned(), "", 0), tag_cell(state, "")]
    });
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Server", 220.0), ("State", 160.0)],
        rows,
        empty: "Builds start cloud instances on demand.".into(),
        text: "Check confirms the runner can take a build. Cloud credentials and the setup script stay in the browser.".into(),
        buttons: vec!["br-check"],
    }
}

const RUNNER_ACTS: &[Act] = &[Act {
    id: "br-check",
    label: "Check",
    primary: true,
    method: "POST",
    path: |v| with_id("/api/builders/{}/check", v, "id"),
    body: |_| None,
    confirm: None,
    done: "Runner checked.",
}];

pub static RUNNERS: Spec = Spec {
    slug: "runners",
    crumb: "Automation › Build Runners",
    title: "Build Runners",
    description: "Where image builds run: your servers, or cloud instances started on demand.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/builders",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("Runner", 240.0), ("Kind", 100.0), ("Slots", 80.0), ("Servers", 150.0), ("Instances", 120.0), ("Updated", 140.0)],
        cells: runner_cells,
        side: runner_side,
        detail: None,
        stats: None,
        toolbar: &["br-check"],
        acts: RUNNER_ACTS,
        empty: "No build runners.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "r1", "name": "docker-03", "kind": "servers", "slots": 2, "updatedAt": "2026-10-30T10:00:00Z", "servers": [{"name": "docker-03", "online": true}]},
                {"id": "r2", "name": "AWS spot", "kind": "aws", "slots": 4, "aws": {"region": "eu-central-1", "accessKeyId": "AKIA", "setup": "#!/bin/sh"}, "instances": [{"state": "running"}], "updatedAt": "2026-11-12T10:00:00Z"}
            ])
        },
    }],
    web: "/#Build%20runners",
    live: "api:/builders",
    hint: "Check tests a runner · cloud credentials and setup scripts stay in the browser",
};
