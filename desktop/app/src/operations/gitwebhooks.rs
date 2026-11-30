//! Git Webhooks (Integrations, administrators): push triggers that fetch a
//! repository, deploy, refresh or apply a resource sync, or run a
//! Procedure, Flow, build or checkout pull. The side panel lists recent
//! deliveries with their outcome and job. Creating, editing, turning off and
//! making a trigger's secret (shown once) are native (forms/).

use serde_json::{json, Value};

use super::catalog::{list, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, row, title_case};
use crate::{TableCell, TableRow};

fn action(a: &str) -> String {
    match a {
        "git.sync" => "Fetch Repository".into(),
        "git.deploy" => "Deploy Repository Compose".into(),
        "stack.deploy" => "Deploy Git Stack".into(),
        "stack.refresh" => "Refresh Saved Stack".into(),
        "gitops.refresh" => "Refresh Resource Sync Plan".into(),
        "gitops.apply" => "Apply Reviewed Resource Sync Plan".into(),
        "procedure.run" => "Run Procedure".into(),
        "flow.run" => "Run Flow".into(),
        "build.run" => "Build Image".into(),
        "checkout.pull" => "Pull Checkout".into(),
        other => title_case(other),
    }
}

fn trigger_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let on = v["enabled"].as_bool() == Some(true);
    let mut st = tag_cell(if on { "On" } else { "Off" }, "");
    st.tone = if on { 1 } else { 0 };
    let mut secret = tag_cell(if v["hasSecret"].as_bool() == Some(true) { "Signed" } else { "No Secret" }, "");
    secret.tone = if v["hasSecret"].as_bool() == Some(true) { 1 } else { 2 };
    vec![cell(s(v, "name").into_owned(), "", 0), cell(action(&s(v, "action")), or_dash(&s(v, "targetId")).to_string(), 0), secret, st]
}

/// The web's row: name, what a push does, and whether it is on.
pub fn card(v: &Value, _now: i64) -> Vec<(&'static str, TableCell)> {
    let on = v["enabled"].as_bool() == Some(true);
    let mut st = tag_cell(if on { "Enabled" } else { "Disabled" }, "");
    st.tone = if on { 1 } else { 4 };
    vec![("", cell(s(v, "name").into_owned(), "", 0)), ("", cell(action(&s(v, "action")), or_dash(&s(v, "targetId")).to_string(), 0)), ("", st)]
}

fn delivery_row(d: &Value, now: i64) -> TableRow {
    let outcome = s(d, "outcome");
    let mut c = tag_cell(&outcome, s(d, "detail").into_owned());
    c.tone = match outcome.as_ref() {
        "accepted" | "started" | "succeeded" => 1,
        "ignored" | "duplicate" => 0,
        _ => 3,
    };
    let commit: String = s(d, "commit").chars().take(8).collect();
    row(
        "",
        vec![
            cell(time(d, "receivedAt", now, ""), "", 0),
            cell(or_dash(&s(d, "ref")).to_string(), commit, 0),
            c,
            cell(or_dash(&title_case(&s(d, "jobState"))).to_string(), "", 0),
        ],
    )
}

fn trigger_side(v: &Value, now: i64) -> Side {
    let loaded = v.get("items").is_some();
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Received", 120.0), ("Ref", 140.0), ("Outcome", 110.0), ("Job", 90.0)],
        rows: list(v, "items").iter().map(|d| delivery_row(d, now)).collect(),
        empty: if loaded { "No deliveries yet.".into() } else { "Loading deliveries…".into() },
        text: format!("{} · Repository {}", action(&s(v, "action")), or_dash(&s(v, "repositoryId"))),
        buttons: vec!["wh-edit", "wh-secret", if v["enabled"].as_bool() == Some(true) { "wh-off" } else { "wh-on" }],
    }
}

const ACTS: &[Act] = &[
    Act { id: "wh-edit", label: "Edit", primary: false, method: "FORM", path: |_| Some(String::new()), body: |_| None, confirm: None, done: "" },
    Act {
        id: "wh-secret",
        label: "Secret",
        primary: false,
        method: "POST",
        path: |v| with_id("/api/webhooks/{}/secret", v, "id"),
        body: |_| None,
        confirm: Some("Make a new secret? A current secret stops working immediately."),
        done: "",
    },
    Act {
        id: "wh-off",
        label: "Turn Off…",
        primary: false,
        method: "MERGE /api/webhooks id,name,repositoryId,action,targetId,planDigest,enabled,version",
        path: |v| if v["enabled"].as_bool() == Some(true) { with_id("/api/webhooks/{}", v, "id") } else { None },
        body: |_| Some(json!({"enabled": false})),
        confirm: Some("Turn this trigger off? Pushes are recorded but set nothing off until it is on again."),
        done: "Trigger turned off.",
    },
    Act {
        id: "wh-on",
        label: "Turn On",
        primary: true,
        method: "MERGE /api/webhooks id,name,repositoryId,action,targetId,planDigest,enabled,version",
        path: |v| if v["enabled"].as_bool() == Some(true) { None } else { with_id("/api/webhooks/{}", v, "id") },
        body: |_| Some(json!({"enabled": true})),
        confirm: None,
        done: "Trigger turned on.",
    },
];

pub static GIT_WEBHOOKS: Spec = Spec {
    slug: "webhooks",
    crumb: "Integrations › Git Webhooks",
    title: "Git Webhooks",
    description: "Turn authenticated pushes into queued deployments and workflows.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/webhooks",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("Trigger", 220.0), ("Does", 320.0), ("Secret", 120.0), ("State", 90.0)],
        cells: trigger_cells,
        side: trigger_side,
        detail: Some("/api/webhooks/{id}/deliveries"),
        stats: None,
        toolbar: &[],
        acts: ACTS,
        empty: "No webhook triggers yet.",
        body: None,
        chart: None,
        demo: || json!([{"id": "w1", "name": "media-stack push", "repositoryId": "g1", "action": "git.deploy", "targetId": "", "enabled": true, "hasSecret": true, "version": 2, "items": [{"sequence": 4, "ref": "refs/heads/main", "commit": "4f2a9c81d0e3", "outcome": "accepted", "detail": "", "jobState": "succeeded", "receivedAt": "2026-11-19T08:00:00Z"}]}, {"id": "w2", "name": "lab nightly", "repositoryId": "g2", "action": "flow.run", "targetId": "f7", "enabled": false, "hasSecret": false}]),
    }],
    web: "/#Git%20webhooks",
    live: "",
    hint: "Administrators only · Turn Off… and Secret ask once more · a secret is shown once; removing stays in the browser",
};
