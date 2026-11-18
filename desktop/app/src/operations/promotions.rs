//! Changes & Promotion (mockup 41): requests to copy items from one
//! workspace to another. Refresh, Approve and Reject; applying, closing and
//! each change's diff stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, first, list, plural, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::cell;
use crate::TableCell;

fn route(v: &Value) -> String {
    let to = if s(v, "remoteId").is_empty() {
        first(v, &["targetName", "targetId"]).into_owned()
    } else {
        format!("{} (remote)", first(v, &["remoteWorkspace", "remoteId"]))
    };
    format!("{} → {to}", first(v, &["sourceName", "sourceId"]))
}

fn reviews(v: &Value) -> String {
    let r = list(v, "reviews");
    let yes = r.iter().filter(|x| x["approve"].as_bool() == Some(true)).count();
    let no = r.len() - yes;
    match (yes, no) {
        (0, 0) => "None yet".into(),
        (y, 0) => format!("{y} approved"),
        (y, n) => format!("{y} approved · {n} rejected"),
    }
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    let title = if s(v, "message").is_empty() { route(v) } else { s(v, "message").into_owned() };
    vec![
        cell(title, route(v), 0),
        cell(plural(list(v, "items").len(), "item"), "", 0),
        tag_cell(&s(v, "status"), ""),
        cell(reviews(v), "", 0),
        cell(time(v, "createdAt", now, "—"), s(v, "createdBy").into_owned(), 0),
    ]
}

fn side(v: &Value, now: i64) -> Side {
    let items = list(v, "items").iter().map(|i| format!("{} {}", s(i, "kind"), s(i, "name"))).collect::<Vec<_>>().join(", ");
    let mut side = facts(
        &route(v),
        &[
            ("Items", items),
            ("Status", s(v, "status").into_owned()),
            ("Reviews", reviews(v)),
            ("Requested", format!("{} by {}", time(v, "createdAt", now, ""), s(v, "createdBy"))),
            ("Applied", time(v, "appliedAt", now, "")),
        ],
        "Approve and Reject ask once more; you cannot review your own request. Applying, and each change's diff, are in the browser.".into(),
    );
    if s(v, "status") == "open" {
        side.buttons = vec!["pm-refresh", "pm-reject", "pm-approve"];
    }
    side
}

const ACTS: &[Act] = &[
    Act {
        id: "pm-refresh",
        label: "Refresh",
        primary: false,
        method: "POST",
        path: |v| with_id("/api/promotions/{}/refresh", v, "id"),
        body: |_| None,
        confirm: None,
        done: "Comparing again; the target does not change.",
    },
    Act {
        id: "pm-reject",
        label: "Reject…",
        primary: false,
        method: "POST",
        path: |v| with_id("/api/promotions/{}/review", v, "id"),
        body: |_| Some(json!({"approve": false, "comment": ""})),
        confirm: Some("Reject this promotion?"),
        done: "Rejected.",
    },
    Act {
        id: "pm-approve",
        label: "Approve…",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/promotions/{}/review", v, "id"),
        body: |_| Some(json!({"approve": true, "comment": ""})),
        confirm: Some("Approve this promotion? It is applied separately."),
        done: "Approved.",
    },
];

pub static PROMOTIONS: Spec = Spec {
    slug: "promotions",
    crumb: "Automation › Changes & Promotion",
    title: "Changes & Promotion",
    description: "Requests to copy items from this workspace to another, with their reviews.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/promotions",
        query: &[("workspace", "{workspace}")],
        items: Items::Auto,
        admin: true,
        columns: &[("Promotion", 340.0), ("Items", 90.0), ("Status", 110.0), ("Reviews", 170.0), ("Requested", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &["pm-refresh", "pm-reject", "pm-approve"],
        acts: ACTS,
        empty: "No promotions in this workspace.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "m1", "sourceName": "Platform", "targetName": "Production", "message": "Nightly backups v4", "status": "open", "items": [{"kind": "procedure", "name": "backups"}, {"kind": "schedule", "name": "nightly"}],
                 "reviews": [{"reviewer": "sam", "approve": true}], "createdBy": "alex", "createdAt": "2026-11-18T08:00:00Z"},
                {"id": "m2", "sourceName": "Platform", "remoteId": "r1", "remoteWorkspace": "EU", "status": "applied", "items": [{"kind": "flow", "name": "onboard"}],
                 "reviews": [{"approve": true}, {"approve": true}], "createdBy": "kyle", "createdAt": "2026-11-15T10:00:00Z", "appliedAt": "2026-11-15T12:00:00Z"}
            ])
        },
    }],
    web: "/#Changes%20%26%20promotion",
    live: "api:/promotions",
    hint: "Approve… and Reject… ask once more · applying, closing and new promotions stay in the browser",
};
