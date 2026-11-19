//! Apps (Automation, administrators): small web apps published from a
//! workspace, with their framework, address, who may open them and the
//! deployed build. The side panel lists builds; Deploy builds and publishes
//! the saved version. The code editor and previews stay in the browser.

use serde_json::{json, Value};

use super::catalog::{list, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, row, title_case};
use crate::{TableCell, TableRow};

fn access(a: &str) -> &'static str {
    match a {
        "anonymous" => "Anyone",
        "guests" => "Members And Guests",
        _ => "Members",
    }
}

fn app_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let d = &v["deployed"];
    let mut dep = if d.is_object() { tag_cell(&format!("Deployed v{}", n(d, "version")), "") } else { tag_cell("Not Deployed", "") };
    dep.text = if d.is_object() { format!("Deployed v{}", n(d, "version")).into() } else { "Not Deployed".into() };
    dep.tone = if d.is_object() { 1 } else { 2 };
    vec![
        cell(s(v, "name").into_owned(), or_dash(&s(v, "description")).to_string(), 0),
        cell(format!("/apps/{}", s(v, "path")), title_case(&s(v, "framework")), 0),
        cell(access(&s(v, "access")), if s(v, "runAs") == "viewer" { "Runs as the viewer" } else { "Runs as the publisher" }, 0),
        dep,
        cell(time(v, "updatedAt", now, ""), s(v, "updatedBy").into_owned(), 0),
    ]
}

fn build_row(b: &Value, now: i64) -> TableRow {
    let mut st = tag_cell(&s(b, "state"), or_dash(&s(b, "error")).to_string());
    if s(b, "error").is_empty() {
        st.sub = "".into();
    }
    row(
        "",
        vec![
            cell(format!("v{}", n(b, "version")), if b["preview"].as_bool() == Some(true) { "Preview" } else { "" }, 0),
            st,
            cell(time(b, "createdAt", now, ""), s(b, "createdBy").into_owned(), 0),
        ],
    )
}

fn app_side(v: &Value, now: i64) -> Side {
    let loaded = v.get("builds").is_some();
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Build", 90.0), ("State", 130.0), ("Started", 160.0)],
        rows: list(v, "builds").iter().map(|b| build_row(b, now)).collect(),
        empty: if loaded { "Not built yet.".into() } else { "Loading builds…".into() },
        text: format!(
            "Saved version {} · published by {} · Deploy builds and publishes it. The code editor is in the browser.",
            n(v, "version"),
            or_dash(&s(v, "publisher"))
        ),
        buttons: vec!["ap-deploy"],
    }
}

const ACTS: &[Act] = &[Act {
    id: "ap-deploy",
    label: "Deploy",
    primary: true,
    method: "POST",
    path: |v| with_id("/api/apps/{}/deploy", v, "id"),
    body: |v| Some(json!({"version": v["version"].as_i64().unwrap_or(0)})),
    confirm: Some("Press Deploy again to build and publish the saved version."),
    done: "Deploy started.",
}];

pub static APPS: Spec = Spec {
    slug: "apps",
    crumb: "Automation › Apps",
    title: "Apps",
    description: "Small web apps published from the chosen workspace, and their builds.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/apps",
        query: &[("workspace", "{workspace}")],
        items: Items::Auto,
        admin: true,
        columns: &[("App", 230.0), ("Address", 200.0), ("Who May Open", 170.0), ("Deployed", 130.0), ("Updated", 140.0)],
        cells: app_cells,
        side: app_side,
        detail: Some("builds=/api/apps/{id}/builds"),
        stats: None,
        toolbar: &[],
        acts: ACTS,
        empty: "No apps in this workspace.",
        body: None,
        chart: None,
        demo: || json!([{"id": "a1", "name": "Shift board", "description": "Who is on call this week", "path": "shifts", "framework": "react", "version": 7, "access": "members", "runAs": "publisher", "deployed": {"version": 6}, "publisher": "kyle", "updatedAt": "2026-11-18T10:00:00Z", "updatedBy": "kyle", "builds": [{"version": 6, "state": "succeeded", "createdBy": "kyle", "createdAt": "2026-11-17T10:00:00Z"}]}, {"id": "a2", "name": "Parts", "path": "parts", "framework": "html", "version": 1, "access": "anonymous", "runAs": "viewer"}]),
    }],
    web: "/#Apps",
    live: "",
    hint: "Administrators only · choose the workspace in the page header · the code editor, previews and settings are in the browser",
};
