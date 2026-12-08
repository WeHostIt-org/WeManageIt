//! Activity (Security & Access, administrators): the audit log, newest
//! first, with each entry's details in the side panel. Filters beyond the
//! search box, older pages, verifying the hash chain, export, retention and
//! forwarding stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, n, s, tag_cell, time, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn entry_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let out = s(v, "outcome");
    let mut c = tag_cell(&out, "");
    c.tone = match out.as_ref() {
        "success" | "ok" | "allowed" => 1,
        "denied" | "failure" | "failed" | "error" => 3,
        _ => 0,
    };
    vec![
        crate::rows::stacked(s(v, "action").into_owned(), format!("{} · {}", title_case(&s(v, "category")), time(v, "at", now, "")), "Category and When", 0),
        crate::rows::stacked(or_dash(&s(v, "actor")).to_string(), s(v, "address").into_owned(), "Address", 0),
        cell(or_dash(&s(v, "resource")).to_string(), "", 44),
        c,
    ]
}

fn entry_side(v: &Value, now: i64) -> Side {
    let details = match &v["details"] {
        Value::Null => String::new(),
        d => serde_json::to_string_pretty(d).unwrap_or_default(),
    };
    facts(
        &s(v, "action"),
        &[
            ("When", time(v, "at", now, "")),
            ("Who", s(v, "actor").into_owned()),
            ("From", s(v, "address").into_owned()),
            ("Resource", s(v, "resource").into_owned()),
            ("Outcome", title_case(&s(v, "outcome"))),
            ("Category", title_case(&s(v, "category"))),
            ("Entry", format!("{} · #{}", s(v, "id"), n(v, "seq"))),
            ("Digest", s(v, "digest").into_owned()),
        ],
        if details.is_empty() { "No details.".into() } else { details },
    )
}

pub static ACTIVITY: Spec = Spec {
    slug: "activity",
    crumb: "Security & Access › Activity",
    title: "Activity",
    description:
        "Every change, operation, sensitive read, failed sign-in and refused request, newest first. Entries are chained so changes to recorded history show up.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/audit",
        query: &[],
        items: Items::Auto,
        admin: true,
        // Stacked as the web's Audit table (DESIGN.md, "Stacked Cells"): the
        // action with its category and time, the person with their address.
        columns: &[("Action", 280.0), ("Person", 180.0), ("Resource", 240.0), ("Result", 110.0)],
        cells: entry_cells,
        side: entry_side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "Nothing logged yet.",
        body: None,
        chart: None,
        demo: || json!([{"id": "ev1", "seq": 9921, "actor": "kyle", "address": "10.0.0.5", "action": "stack.deploy", "resource": "stack:media", "outcome": "success", "category": "change", "details": {"version": 12}, "at": "2026-11-19T15:01:00Z", "digest": "sha256:1f…"}, {"id": "ev2", "seq": 9920, "actor": "unknown", "address": "203.0.113.9", "action": "auth.login", "resource": "", "outcome": "denied", "category": "auth", "at": "2026-11-19T14:40:00Z"}]),
    }],
    web: "/#Activity",
    live: "",
    hint: "Administrators only · the latest 200 entries · other filters, older pages and export are in the browser",
};
