//! GitOps Automation (mockup 39) and Resource Syncs (mockup 40). Run Now
//! and Refresh Plan; applying a sync and enabling automations stay in the
//! browser, where the diff is reviewed. A plan's diff is not shown.

use serde_json::{json, Value};

use super::catalog::{facts, n, rows_of, s, tag_cell, time, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn every(v: &Value) -> String {
    let mut parts = vec![];
    if n(v, "pollMinutes") > 0 {
        parts.push(format!("Poll {} min", n(v, "pollMinutes")));
    }
    if n(v, "reconcileMinutes") > 0 {
        parts.push(format!("reconcile {} min", n(v, "reconcileMinutes")));
    }
    if parts.is_empty() {
        "By hand".into()
    } else {
        parts.join(" · ")
    }
}

fn auto_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let head: String = s(v, "headCommit").chars().take(7).collect();
    let mut state = tag_cell(if v["enabled"].as_bool() == Some(true) { "enabled" } else { "disabled" }, "");
    if v["pending"].as_bool() == Some(true) {
        state.sub = "change pending".into();
    }
    vec![
        cell(s(v, "targetName").into_owned(), "", 0),
        cell(title_case(&s(v, "targetKind")), "", 0),
        cell(every(v), "", 0),
        cell(or_dash(&head).to_string(), "", 0),
        if s(v, "lastJobState").is_empty() { cell("Never", "", 0) } else { tag_cell(&s(v, "lastJobState"), time(v, "lastRunAt", now, "")) },
        state,
    ]
}

fn auto_side(v: &Value, now: i64) -> Side {
    let windows = super::catalog::list(v, "windows")
        .iter()
        .map(|w| format!("{} {}–{}", super::catalog::joined(w, "days"), s(w, "start"), s(w, "end")))
        .collect::<Vec<_>>()
        .join("; ");
    let mut side = facts(
        &s(v, "targetName"),
        &[
            ("Target", title_case(&s(v, "targetKind"))),
            ("Applies", if v["autoApply"].as_bool() == Some(true) { "By itself".into() } else { "After review".into() }),
            ("Windows", if windows.is_empty() { String::new() } else { format!("{windows} {}", s(v, "timezone")) }),
            ("Checked", time(v, "lastCheckedAt", now, "Never")),
            ("Message", s(v, "message").into_owned()),
        ],
        "Run Now checks Git and applies as the automation is set up; it asks once more.".into(),
    );
    side.buttons = vec!["go-run"];
    side
}

const AUTO_ACTS: &[Act] = &[Act {
    id: "go-run",
    label: "Run Now…",
    primary: true,
    method: "POST",
    path: |v| {
        let (kind, id) = (s(v, "targetKind"), s(v, "targetId"));
        (!kind.is_empty() && !id.is_empty()).then(|| format!("/api/gitops/automations/{kind}/{id}/run"))
    },
    body: |_| None,
    confirm: Some("Check Git and apply as this automation is set up?"),
    done: "Running; it shows on Executions.",
}];

pub static GITOPS: Spec = Spec {
    slug: "gitops",
    crumb: "Automation › GitOps Automation",
    title: "GitOps Automation",
    description: "Repositories, syncs and stacks kept in step with Git on a timer.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/gitops/automations",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("Target", 200.0), ("Kind", 100.0), ("Every", 240.0), ("Head", 100.0), ("Last Run", 150.0), ("State", 140.0)],
        cells: auto_cells,
        side: auto_side,
        detail: None,
        stats: None,
        toolbar: &["go-run"],
        acts: AUTO_ACTS,
        empty: "No GitOps automations.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "g1", "targetKind": "sync", "targetId": "s1", "targetName": "infra", "enabled": true, "pollMinutes": 5, "reconcileMinutes": 60, "autoApply": true, "headCommit": "4f2a91c0",
                 "lastJobState": "succeeded", "lastRunAt": "2026-11-18T09:00:00Z", "windows": [{"days": ["Mon", "Fri"], "start": "08:00", "end": "18:00"}], "timezone": "Europe/Berlin"},
                {"id": "g2", "targetKind": "stack", "targetId": "w", "targetName": "web", "enabled": true, "pollMinutes": 10, "pending": true, "headCommit": "a91c2e7f", "lastJobState": "failed", "lastRunAt": "2026-11-18T08:30:00Z"}
            ])
        },
    }],
    web: "/#GitOps%20automation",
    live: "api:/gitops",
    hint: "Run Now… asks once more · enabling and editing stay in the browser",
};

fn summary(v: &Value) -> String {
    let parts: Vec<String> =
        v["summary"].as_object().map(|o| o.iter().filter_map(|(k, x)| x.as_i64().filter(|c| *c > 0).map(|c| format!("{c} {k}"))).collect()).unwrap_or_default();
    if parts.is_empty() {
        "No changes".into()
    } else {
        parts.join(" · ")
    }
}

fn at_commit(v: &Value, key: &str, commit: &str, now: i64) -> String {
    let c: String = s(v, commit).chars().take(7).collect();
    let t = time(v, key, now, "Never");
    if c.is_empty() {
        t
    } else {
        format!("{t} · {c}")
    }
}

fn sync_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), if v["prune"].as_bool() == Some(true) { "Prune on" } else { "" }, 0),
        cell(or_dash(&s(v, "path")).to_string(), "", 0),
        cell(summary(v), "", 0),
        cell(time(v, "plannedAt", now, "Never"), "", 0),
        cell(time(v, "appliedAt", now, "Never"), s(v, "appliedCommit").chars().take(7).collect::<String>(), 0),
    ]
}

/// The plan's steps, once loaded: what each item would do, never its diff.
fn sync_side(v: &Value, now: i64) -> Side {
    let rows = rows_of(v, "steps", |st| {
        vec![cell(format!("{} {}", title_case(&s(st, "kind")), s(st, "name")), s(st, "environment").into_owned(), 0), tag_cell(&s(st, "action"), "")]
    });
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Item", 260.0), ("Action", 120.0)],
        rows,
        empty: if v.get("steps").is_some() { "Nothing to change.".into() } else { "Loading the plan…".into() },
        text: format!(
            "Planned {}. Refresh Plan reads Git again without changing anything. Applying, and each change's diff, are in the browser.",
            at_commit(v, "plannedAt", "planCommit", now)
        ),
        buttons: vec!["rs-refresh"],
    }
}

const SYNC_ACTS: &[Act] = &[Act {
    id: "rs-refresh",
    label: "Refresh Plan",
    primary: true,
    method: "POST",
    path: |v| super::catalog::with_id("/api/gitops/syncs/{}/refresh", v, "id"),
    body: |_| None,
    confirm: None,
    done: "Planning again; nothing changes until it is applied.",
}];

pub static SYNCS: Spec = Spec {
    slug: "syncs",
    crumb: "Automation › Resource Syncs",
    title: "Resource Syncs",
    description: "Configuration kept in Git and applied to WeManageIt.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/gitops/syncs",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("Sync", 200.0), ("Path", 140.0), ("Plan", 220.0), ("Planned", 150.0), ("Applied", 150.0)],
        cells: sync_cells,
        side: sync_side,
        detail: Some("/api/gitops/syncs/{id}/plan"),
        stats: None,
        toolbar: &["rs-refresh"],
        acts: SYNC_ACTS,
        empty: "No resource syncs.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "s1", "name": "infra", "path": "wmi/", "prune": true, "summary": {"create": 2, "update": 1}, "planCommit": "4f2a91c0", "plannedAt": "2026-11-18T09:00:00Z",
                 "appliedCommit": "9e02d1a4", "appliedAt": "2026-11-17T17:00:00Z",
                 "steps": [{"kind": "stack", "name": "web", "action": "update", "diff": "-a\n+b"}, {"kind": "schedule", "name": "nightly", "action": "create"}, {"kind": "procedure", "name": "patch", "action": "create"}]},
                {"id": "s2", "name": "team-a", "path": "teams/a/", "summary": {}, "plannedAt": "2026-11-18T08:00:00Z", "appliedAt": "2026-11-18T08:01:00Z"}
            ])
        },
    }],
    web: "/#Resource%20syncs",
    live: "api:/gitops",
    hint: "Refresh Plan is a dry run · applying stays in the browser, where the diff is reviewed",
};
