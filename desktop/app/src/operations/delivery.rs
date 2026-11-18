//! Delivery Settings (mockup 42): how the workspace promotes, what it
//! protects and how it syncs with Git, as read-only settings. Git Pull and
//! Git Push; saving settings and rotating the Git secret stay in the
//! browser. The Git webhook (its address carries a secret) is never read.

use serde_json::{json, Value};

use super::catalog::{facts, joined, n, s, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash};
use crate::TableCell;

fn yes(v: &Value, key: &str) -> String {
    if v[key].as_bool() == Some(true) { "Yes" } else { "No" }.into()
}

/// One row per setting, each carrying the workspace's id for the buttons.
fn settings(v: Value) -> Vec<Value> {
    let ws = s(&v, "workspaceId").into_owned();
    let git = &v["git"];
    let interval = n(git, "intervalSeconds");
    let rows: Vec<(&str, &str, String, String)> = vec![
        ("promotes-to", "Promotes To", joined(&v, "promotesTo"), "Pairing".into()),
        ("promotes-from", "Promotes From", joined(&v, "promotesFrom"), "Pairing".into()),
        ("protected", "Protected", yes(&v, "protected"), "Protection".into()),
        ("approvals", "Approvals Needed", n(&v, "requireApprovals").to_string(), "Protection".into()),
        ("ci", "CI Must Pass", yes(&v, "requireCi"), "Protection".into()),
        (
            "bypass",
            "May Bypass",
            [joined(&v, "bypassUsers"), joined(&v, "bypassGroups")].iter().filter(|x| !x.is_empty()).cloned().collect::<Vec<_>>().join(", "),
            "Protection".into(),
        ),
        ("forks", "Restrict Forks", yes(&v, "restrictForks"), "Restrictions".into()),
        ("public-apps", "Restrict Public Apps", yes(&v, "restrictPublicApps"), "Restrictions".into()),
        ("public-links", "Restrict Public Links", yes(&v, "restrictPublicLinks"), "Restrictions".into()),
        ("git-path", "Git Folder", s(git, "path").into_owned(), "Git Sync".into()),
        (
            "git-mode",
            "Git Sync",
            [("pull", "pull"), ("push", "push"), ("prune", "prune")]
                .iter()
                .filter(|(k, _)| git[*k].as_bool() == Some(true))
                .map(|x| x.1)
                .collect::<Vec<_>>()
                .join(", "),
            "Git Sync".into(),
        ),
        ("git-every", "Sync Every", if interval > 0 { format!("{} min", interval / 60) } else { String::new() }, "Git Sync".into()),
        ("git-status", "Last Sync", s(git, "status").into_owned(), "Git Sync".into()),
    ];
    let synced = s(git, "syncedAt").into_owned();
    let error = s(git, "error").into_owned();
    rows.into_iter()
        .map(|(id, label, value, group)| {
            let mut o = json!({"id": id, "label": label, "setting": value, "group": group, "workspaceId": ws});
            if id == "git-status" {
                o["syncedAt"] = json!(synced);
                o["problem"] = json!(error);
            }
            o
        })
        .collect()
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    let sub = if s(v, "id") == "git-status" { time(v, "syncedAt", now, "") } else { String::new() };
    let tone = if !s(v, "problem").is_empty() { 3 } else { 0 };
    vec![cell(s(v, "label").into_owned(), "", 0), cell(or_dash(&s(v, "setting")).to_string(), sub, tone), cell(s(v, "group").into_owned(), "", 0)]
}

fn side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "label"),
        &[
            ("Value", s(v, "setting").into_owned()),
            ("Section", s(v, "group").into_owned()),
            ("Synced", time(v, "syncedAt", now, "")),
            ("Problem", s(v, "problem").into_owned()),
        ],
        "Git Pull brings the workspace in line with Git; Git Push commits it to Git. Both ask once more. Settings are changed in the browser.".into(),
    );
    side.buttons = vec!["dl-push", "dl-pull"];
    side
}

const ACTS: &[Act] = &[
    Act {
        id: "dl-push",
        label: "Git Push…",
        primary: false,
        method: "POST",
        path: |v| with_id("/api/workspaces/{}/git/push", v, "workspaceId"),
        body: |_| None,
        confirm: Some("Commit this workspace to its Git folder?"),
        done: "Pushing to Git.",
    },
    Act {
        id: "dl-pull",
        label: "Git Pull…",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/workspaces/{}/git/pull", v, "workspaceId"),
        body: |_| None,
        confirm: Some("Change this workspace's items to match Git?"),
        done: "Pulling from Git.",
    },
];

pub static DELIVERY: Spec = Spec {
    slug: "delivery",
    crumb: "Automation › Delivery Settings",
    title: "Delivery Settings",
    description: "How this workspace promotes, what it protects and how it syncs with Git.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/workspaces/{workspace}/delivery",
        query: &[],
        items: Items::With(settings),
        admin: true,
        columns: &[("Setting", 260.0), ("Value", 340.0), ("Section", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &["dl-push", "dl-pull"],
        acts: ACTS,
        empty: "No delivery settings.",
        body: None,
        chart: None,
        demo: || {
            Value::Array(settings(json!({
                "workspaceId": "w1", "promotesTo": ["Production"], "protected": true, "requireApprovals": 2, "requireCi": true, "bypassUsers": ["kyle"],
                "restrictForks": true, "git": {"path": "workspaces/platform", "pull": true, "push": true, "intervalSeconds": 300, "status": "synced", "syncedAt": "2026-11-18T09:10:00Z", "webhook": "https://x/?secret=1"}
            })))
        },
    }],
    web: "/#Delivery%20settings",
    live: "api:/workspaces",
    hint: "Read-only settings · Git Pull… and Git Push… ask once more · saving settings and the Git webhook stay in the browser",
};
