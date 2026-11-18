//! Checkouts (mockup 36): Git repositories checked out on servers. Pull,
//! and Run Command for the saved command. Core sends a checkout's
//! environment decrypted, so it is dropped on read and never shown; its
//! commands are not shown either.

use serde_json::{json, Value};

use super::catalog::{facts, first, s, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash};
use crate::TableCell;

fn short(commit: &str) -> String {
    commit.chars().take(7).collect()
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), "", 0),
        cell(or_dash(&s(v, "repository")).to_string(), "", 0),
        cell(or_dash(&first(v, &["server", "environmentId"])).to_string(), "", 0),
        cell(or_dash(&short(&s(v, "lastCommit"))).to_string(), "", 0),
        cell(time(v, "syncedAt", now, "Never"), "", 0),
    ]
}

fn side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Repository", s(v, "repository").into_owned()),
            ("Server", s(v, "server").into_owned()),
            ("Builder", s(v, "builderName").into_owned()),
            ("Commit", short(&s(v, "lastCommit"))),
            ("Synced", time(v, "syncedAt", now, "Never")),
        ],
        "Its environment and commands are not shown here. Run Command runs the saved command and asks once more.".into(),
    );
    side.buttons = vec!["co-run", "co-pull"];
    side
}

const ACTS: &[Act] = &[
    Act {
        id: "co-pull",
        label: "Pull",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/checkouts/{}/pull", v, "id"),
        body: |_| None,
        confirm: None,
        done: "Pulling; it shows on Executions.",
    },
    Act {
        id: "co-run",
        label: "Run Command…",
        primary: false,
        method: "POST",
        path: |v| with_id("/api/checkouts/{}/run", v, "id"),
        body: |_| Some(json!({})),
        confirm: Some("Run this checkout's saved command on its server?"),
        done: "Running the saved command; it shows on Executions.",
    },
];

pub static CHECKOUTS: Spec = Spec {
    slug: "checkouts",
    crumb: "Automation › Checkouts",
    title: "Checkouts",
    description: "Git repositories checked out on servers, with their commands.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/checkouts",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("Checkout", 240.0), ("Repository", 220.0), ("Server", 160.0), ("Commit", 110.0), ("Synced", 150.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &["co-run", "co-pull"],
        acts: ACTS,
        empty: "No checkouts.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "c1", "name": "site-builder", "repository": "infra/site", "server": "web-01", "lastCommit": "a91c2e7f00", "syncedAt": "2026-11-18T08:10:00Z", "env": {"DEPLOY_KEY": "s3cret"}},
                {"id": "c2", "name": "ansible", "repository": "ops/ansible", "server": "docker-03", "lastCommit": "4f2a91c0aa", "syncedAt": "2026-11-17T17:40:00Z"}
            ])
        },
    }],
    web: "/#Checkouts",
    live: "api:/checkouts",
    hint: "Pull fetches the latest commit · Run Command… runs the saved command (asks once more) · output shows on Executions · editing and removing stay in the browser",
};
