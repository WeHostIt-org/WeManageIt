//! Git Repositories (Integrations, administrators): repositories Core
//! deploys Compose projects from, with Sync, Deploy and Convert to a Git
//! Stack, and the Git accounts they sign in with. The side panel shows the
//! last synced Compose file. Adding and editing repositories and accounts,
//! and making a webhook secret (shown once), are native (forms/).

use serde_json::{json, Value};

use super::catalog::{facts, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn yes(v: &Value, key: &str) -> bool {
    v[key].as_bool() == Some(true)
}

fn short(commit: &str) -> String {
    commit.chars().take(8).collect()
}

fn repo_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let mut sync = tag_cell(if s(v, "syncedAt").is_empty() { "Not Synced" } else { "Synced" }, time(v, "syncedAt", now, ""));
    sync.tone = if s(v, "syncedAt").is_empty() { 2 } else { 1 };
    let mode = match (yes(v, "webhook"), yes(v, "autoDeploy")) {
        (true, true) => "Push deploys",
        (true, false) => "Push syncs",
        _ => "Manual",
    };
    vec![
        cell(s(v, "name").into_owned(), title_case(&s(v, "provider")), 0),
        cell(s(v, "url").into_owned(), format!("{} · {}", or_dash(&s(v, "branch")), or_dash(&s(v, "composePath"))), 0),
        cell(or_dash(&s(v, "project")).to_string(), "", 0),
        cell(short(&s(v, "lastCommit")), "", 0),
        cell(mode, "", 0),
        sync,
    ]
}

/// The web's card: name, provider and access, address, then its facts.
pub fn card(v: &Value, now: i64) -> Vec<(&'static str, TableCell)> {
    let c = repo_cells(v, now);
    let access = if s(v, "accountId").is_empty() { "Public access" } else { "Signed in" };
    let mode = match (yes(v, "webhook"), yes(v, "autoDeploy")) {
        (true, true) => "Sync & deploy",
        (true, false) => "Sync",
        _ => "Disabled",
    };
    let mut out = vec![("", cell(s(v, "name").into_owned(), format!("{} · {access}", s(v, "provider")), 0)), ("", cell(s(v, "url").into_owned(), "", 0))];
    let same = same_line(v);
    if !same.is_empty() {
        out.push(("", cell(same, "", 0)));
    }
    out.extend([
        ("Source", cell(s(v, "branch").into_owned(), "", 0)),
        ("Deployment", cell(or_dash(&s(v, "project")).to_string(), "", 0)),
        ("Last commit", cell(or_dash(&short(&s(v, "lastCommit"))).to_string(), "", 0)),
        ("Push events", cell(mode, "", 0)),
        ("", c[5].clone()),
    ]);
    out
}

/// The list, each repository told the others with the same remote (Core's
/// `remote`, the address reduced to host and path) as `sameRemote`, and
/// how many repositories there are as `repositories`: for Same remote as,
/// Merge Into and Move Everything To Another Repository.
fn same_remote(v: Value) -> Vec<Value> {
    let mut list = match v {
        Value::Array(a) => a,
        Value::Object(mut o) => o.remove("items").and_then(|x| x.as_array().cloned()).unwrap_or_default(),
        _ => vec![],
    };
    let all: Vec<(String, String, String)> = list.iter().map(|r| (s(r, "id").into_owned(), s(r, "name").into_owned(), s(r, "remote").into_owned())).collect();
    let n = list.len();
    for r in list.iter_mut() {
        let (id, remote) = (s(r, "id").into_owned(), s(r, "remote").into_owned());
        let same: Vec<Value> = all.iter().filter(|o| o.0 != id && !remote.is_empty() && o.2 == remote).map(|o| json!({"id": o.0, "name": o.1})).collect();
        r["sameRemote"] = json!(same);
        r["repositories"] = json!(n);
    }
    list
}

/// "Same remote as …" for a repository that has a twin.
fn same_line(v: &Value) -> String {
    let names: Vec<&str> = v["sameRemote"].as_array().into_iter().flatten().filter_map(|o| o["name"].as_str()).collect();
    if names.is_empty() {
        String::new()
    } else {
        format!("Same remote as {}", names.join(", "))
    }
}

fn repo_side(v: &Value, now: i64) -> Side {
    let compose = s(v, "content");
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Address", s(v, "url").into_owned()),
            ("Branch", s(v, "branch").into_owned()),
            ("Pinned Commit", s(v, "commit").into_owned()),
            ("Compose File", s(v, "composePath").into_owned()),
            ("Project", s(v, "project").into_owned()),
            ("Webhook", if yes(v, "webhook") { "On".into() } else { "Off".into() }),
            ("Deploy On Push", if yes(v, "autoDeploy") { "Yes".into() } else { "No".into() }),
            ("Last Commit", s(v, "lastCommit").into_owned()),
            ("Synced", time(v, "syncedAt", now, "Never")),
        ],
        if compose.is_empty() { "No Compose file saved yet. Sync fetches it.".into() } else { format!("Synced Compose file:\n\n{compose}") },
    );
    // In the web's order: Sync, Deploy, Convert, Edit, Webhook Secret.
    // Then Move Everything To Another Repository, and Merge Into for a
    // repository with the same remote as another.
    side.buttons = vec!["gr-sync", "gr-deploy", "gr-convert", "gr-edit"];
    if v["repositories"].as_u64().unwrap_or(0) > 1 {
        side.buttons.push("gr-move");
    }
    if v["sameRemote"].as_array().is_some_and(|a| !a.is_empty()) {
        side.buttons.push("gr-merge");
    }
    if yes(v, "webhook") {
        side.buttons.push("gr-secret");
    }
    side
}

fn account_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let mut sign_in = tag_cell(if yes(v, "hasToken") { "Signed In" } else { "Anonymous" }, or_dash(&s(v, "username")).to_string());
    sign_in.tone = if yes(v, "hasToken") { 1 } else { 0 };
    vec![cell(s(v, "name").into_owned(), "", 0), cell(s(v, "address").into_owned(), "", 0), sign_in, cell(if yes(v, "hasCA") { "Own CA" } else { "" }, "", 0)]
}

fn account_side(v: &Value, _now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Address", s(v, "address").into_owned()),
            ("User", s(v, "username").into_owned()),
            ("Access Token", if yes(v, "hasToken") { "Set".into() } else { "None".into() }),
            ("Own CA", if yes(v, "hasCA") { "Yes".into() } else { "No".into() }),
        ],
        "Tokens are write-only and never shown.".into(),
    );
    side.buttons = vec!["ga-edit"];
    side
}

/// Opens a form (forms/integrations.rs).
const fn form(id: &'static str, label: &'static str) -> Act {
    Act { id, label, primary: false, method: "FORM", path: |_| Some(String::new()), body: |_| None, confirm: None, done: "" }
}

const ACCOUNT_ACTS: &[Act] = &[form("ga-edit", "Edit Account")];

const ACTS: &[Act] = &[
    form("gr-edit", "Edit"),
    form("gr-move", "Move Everything To Another Repository"),
    form("gr-merge", "Merge Into Same Remote"),
    Act {
        id: "gr-secret",
        label: "Webhook Secret",
        primary: false,
        method: "POST",
        path: |v| with_id("/api/git/repositories/{}/webhook-secret", v, "id"),
        body: |_| None,
        confirm: Some("Make a new webhook secret? The previous one stops working."),
        done: "",
    },
    Act {
        id: "gr-sync",
        label: "Sync",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/git/repositories/{}/sync", v, "id"),
        body: |_| None,
        confirm: None,
        done: "Sync started.",
    },
    Act {
        id: "gr-deploy",
        label: "Deploy",
        primary: false,
        method: "POST",
        path: |v| with_id("/api/git/repositories/{}/deploy", v, "id"),
        body: |_| None,
        confirm: Some("Deploy the synced commit to its server?"),
        done: "Deploy started.",
    },
    Act {
        id: "gr-convert",
        label: "Convert To Git Stack",
        primary: false,
        method: "POST",
        path: |v| with_id("/api/git/repositories/{}/convert", v, "id"),
        body: |v| Some(json!({"version": v["version"].as_i64().unwrap_or(0)})),
        confirm: Some("Make a Git Stack deploy from this repository? Nothing is deployed yet."),
        done: "Converted to a Git Stack. Review it under Infrastructure, then deploy.",
    },
];

pub static GIT_REPOSITORIES: Spec = Spec {
    slug: "git",
    crumb: "Integrations › Git Repositories",
    title: "Git Repositories",
    description: "Your sources, accounts and deployment destinations — in one place.",
    tab_names: &["Repositories", "Accounts"],
    tabs: &[
        Tab {
            path: "/api/git/repositories",
            query: &[],
            items: Items::With(same_remote),
            admin: true,
            columns: &[("Repository", 170.0), ("Address", 270.0), ("Project", 110.0), ("Commit", 90.0), ("On Push", 110.0), ("Sync", 120.0)],
            cells: repo_cells,
            side: repo_side,
            detail: Some("/api/git/repositories/{id}/snapshot"),
            stats: None,
            toolbar: &["gr-convert"],
            acts: ACTS,
            empty: "No repositories yet.",
            body: None,
            chart: None,
            demo: || json!([{"id": "g1", "name": "media-stack", "provider": "github", "url": "https://github.com/acme/media-stack.git", "branch": "main", "composePath": "compose.yaml", "project": "media", "webhook": true, "autoDeploy": true, "version": 3, "lastCommit": "4f2a9c81d0e3", "syncedAt": "2026-11-19T08:00:00Z", "content": "services:\n  jellyfin:\n    image: jellyfin/jellyfin:10.10"}, {"id": "g2", "name": "lab-tools", "provider": "gitlab", "url": "https://gitlab.lan/ops/lab-tools.git", "branch": "", "composePath": "docker-compose.yml", "project": "", "version": 1}]),
        },
        Tab {
            path: "/api/git/accounts",
            query: &[],
            items: Items::Auto,
            admin: true,
            columns: &[("Account", 200.0), ("Address", 280.0), ("Sign-In", 160.0), ("", 100.0)],
            cells: account_cells,
            side: account_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: ACCOUNT_ACTS,
            empty: "No Git accounts. Public repositories need none.",
            body: None,
            chart: None,
            demo: || json!([{"id": "a1", "name": "GitHub", "address": "https://github.com", "username": "ops-bot", "hasToken": true, "hasCA": false}]),
        },
    ],
    web: "/#Git%20repositories",
    live: "",
    hint: "Administrators only · tokens and webhook secrets are never shown again after they are made; removing stays in the browser",
};
