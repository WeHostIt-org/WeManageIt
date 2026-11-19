//! Versions (Automation, administrators): every saved version of the chosen
//! workspace's items, newest first, with the change from the version before
//! in the side panel and Redeploy. A variable's value is never shown.

use serde_json::{json, Value};

use super::catalog::{facts, n, s, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn version_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), title_case(&s(v, "kind")), 0),
        cell(format!("v{}", n(v, "number")), s(v, "hash").chars().take(8).collect::<String>(), 0),
        cell(or_dash(&s(v, "message")).to_string(), "", 0),
        cell(or_dash(&s(v, "author")).to_string(), time(v, "createdAt", now, ""), 0),
    ]
}

fn version_side(v: &Value, now: i64) -> Side {
    let diff = s(v, "diff");
    let body = if s(v, "kind") == "variable" {
        "A variable's value is not shown in the desktop app.".to_string()
    } else if v.get("diff").is_none() {
        "Loading the change…".into()
    } else if diff.is_empty() {
        "No change from the version before.".into()
    } else {
        diff.into_owned()
    };
    let mut side = facts(
        &format!("{} v{}", s(v, "name"), n(v, "number")),
        &[
            ("Kind", title_case(&s(v, "kind"))),
            ("Note", s(v, "message").into_owned()),
            ("By", s(v, "author").into_owned()),
            ("Saved", time(v, "createdAt", now, "")),
        ],
        body,
    );
    side.buttons = vec!["vr-redeploy"];
    side
}

const ACTS: &[Act] = &[Act {
    id: "vr-redeploy",
    label: "Redeploy",
    primary: true,
    method: "POST",
    path: |v| with_id("/api/item-versions/{}/redeploy", v, "id"),
    body: |v| Some(json!({"message": format!("Redeploy v{} from the desktop app", n(v, "number"))})),
    confirm: Some("Make this version the current one?"),
    done: "Redeployed.",
}];

pub static VERSIONS: Spec = Spec {
    slug: "versions",
    crumb: "Automation › Versions",
    title: "Versions",
    description: "Every saved version of the chosen workspace's items, newest first.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/item-versions",
        query: &[("workspace", "{workspace}")],
        items: Items::Auto,
        admin: true,
        columns: &[("Item", 240.0), ("Version", 110.0), ("Note", 300.0), ("By", 160.0)],
        cells: version_cells,
        side: version_side,
        detail: Some("/api/item-versions/{id}/diff?against=previous"),
        stats: None,
        toolbar: &[],
        acts: ACTS,
        empty: "No versions saved in this workspace.",
        body: None,
        chart: None,
        demo: || json!([{"id": "v9", "name": "Nightly backup", "kind": "procedure", "number": 5, "hash": "a81c2f09e1", "message": "Keep 14 days", "author": "kyle", "createdAt": "2026-11-18T10:00:00Z", "diff": "@@ -3 +3 @@\n-retain: 7\n+retain: 14"}]),
    }],
    web: "/#Versions",
    live: "",
    hint: "Administrators only · the latest 200 · choose the workspace in the page header",
};
