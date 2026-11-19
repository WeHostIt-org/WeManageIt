//! Resources (Infrastructure, inventory): the inventory's projects, the
//! matches it suggests between assets that look like the same thing (with
//! Accept and Reject), and the sources it collects from (with Collect Now,
//! for administrators). Assets themselves are on the Inventory page.

use serde_json::{json, Value};

use super::catalog::{facts, list, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn project_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), or_dash(&s(v, "description")).to_string(), 0),
        cell(n(v, "assets").to_string(), "", 0),
        cell(or_dash(&s(v, "ownerGroup")).to_string(), "", 0),
        cell(time(v, "createdAt", now, ""), s(v, "createdBy").into_owned(), 0),
    ]
}

fn project_side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "name"),
        &[
            ("About", s(v, "description").into_owned()),
            ("Assets", n(v, "assets").to_string()),
            ("Owners", s(v, "ownerGroup").into_owned()),
            ("Created", format!("{} by {}", time(v, "createdAt", now, ""), or_dash(&s(v, "createdBy")))),
        ],
        "Projects are created, edited and deleted in the browser.".into(),
    )
}

/// Matches with their shared identifiers' values renamed, since the secret
/// filter drops any field called `value`.
fn matches(v: Value) -> Vec<Value> {
    let Value::Array(a) = v else { return vec![] };
    a.into_iter()
        .map(|mut m| {
            let ids: Vec<String> = list(&m, "identifiers").iter().map(|i| format!("{} {}", s(i, "scheme"), s(i, "value"))).collect();
            m["shared"] = ids.join(", ").into();
            m
        })
        .collect()
}

fn match_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let st = s(v, "state");
    let mut c = tag_cell(&st, s(v, "decidedBy").into_owned());
    c.tone = match st.as_ref() {
        "suggested" => 2,
        "accepted" => 1,
        _ => 0,
    };
    vec![
        cell(s(&v["a"], "name").into_owned(), title_case(&s(v, "aKind")), 0),
        cell(s(&v["b"], "name").into_owned(), title_case(&s(v, "bKind")), 0),
        cell(or_dash(&s(v, "shared")).to_string(), if v["conflict"].as_bool() == Some(true) { "Conflicting details" } else { "" }, 0),
        c,
        cell(time(v, "createdAt", now, ""), "", 0),
    ]
}

fn match_side(v: &Value, _now: i64) -> Side {
    let mut side = facts(
        &format!("{} and {}", s(&v["a"], "name"), s(&v["b"], "name")),
        &[
            ("First", format!("{} ({})", s(&v["a"], "name"), title_case(&s(v, "aKind")))),
            ("Second", format!("{} ({})", s(&v["b"], "name"), title_case(&s(v, "bKind")))),
            ("Shared Identifiers", s(v, "shared").into_owned()),
            ("Conflict", if v["conflict"].as_bool() == Some(true) { "Yes".into() } else { "No".into() }),
            ("State", title_case(&s(v, "state"))),
        ],
        "Accept merges them into one asset; Reject keeps them apart.".into(),
    );
    if s(v, "state") == "suggested" {
        side.buttons = vec!["rs-accept", "rs-reject"];
    }
    side
}

fn source_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let bad = !s(v, "error").is_empty() || v["unreachable"].as_bool() == Some(true);
    let mut st = tag_cell(if bad { "Error" } else { "OK" }, s(v, "error").into_owned());
    st.tone = if bad { 3 } else { 1 };
    vec![
        cell(title_case(&s(v, "source")), "", 0),
        cell(n(v, "assets").to_string(), format!("{} links", n(v, "edges")), 0),
        cell(time(v, "lastFinished", now, "Never"), format!("{} ms", n(v, "durationMs")), 0),
        st,
    ]
}

fn source_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &title_case(&s(v, "source")),
        &[
            ("Assets", n(v, "assets").to_string()),
            ("Links", n(v, "edges").to_string()),
            ("Last Started", time(v, "lastStarted", now, "Never")),
            ("Last Finished", time(v, "lastFinished", now, "Never")),
            ("Took", format!("{} ms", n(v, "durationMs"))),
            ("Last Error", s(v, "error").into_owned()),
        ],
        "Collect Now gathers from this source straight away.".into(),
    );
    side.buttons = vec!["rs-collect"];
    side
}

/// Sources keyed by name.
fn sources(v: Value) -> Vec<Value> {
    let Value::Array(a) = v else { return vec![] };
    a.into_iter()
        .map(|mut x| {
            x["id"] = x["source"].clone();
            x
        })
        .collect()
}

const ACTS: &[Act] = &[
    Act {
        id: "rs-accept",
        label: "Accept",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/inventory/matches/{}/decision", v, "id"),
        body: |_| Some(json!({"decision": "accept"})),
        confirm: Some("Press Accept again to merge these into one asset."),
        done: "Match accepted.",
    },
    Act {
        id: "rs-reject",
        label: "Reject",
        primary: false,
        method: "POST",
        path: |v| with_id("/api/inventory/matches/{}/decision", v, "id"),
        body: |_| Some(json!({"decision": "reject"})),
        confirm: None,
        done: "Match rejected.",
    },
    Act {
        id: "rs-collect",
        label: "Collect Now",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/inventory/sources/{}/collect", v, "id"),
        body: |_| None,
        confirm: None,
        done: "Collecting.",
    },
];

pub static RESOURCES: Spec = Spec {
    slug: "resources",
    crumb: "Infrastructure › Resources",
    title: "Resources",
    description: "The inventory's projects, the matches it suggests between assets, and where it collects from.",
    tab_names: &["Projects", "Matches", "Sources"],
    tabs: &[
        Tab {
            path: "/api/inventory/projects",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Project", 280.0), ("Assets", 80.0), ("Owners", 180.0), ("Created", 160.0)],
            cells: project_cells,
            side: project_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No projects.",
            body: None,
            chart: None,
            demo: || json!([{"id": "pr1", "name": "Media", "description": "Streaming and storage", "ownerGroup": "home-ops", "assets": 14, "createdBy": "kyle", "createdAt": "2026-08-01T10:00:00Z"}]),
        },
        Tab {
            path: "/api/inventory/matches",
            query: &[],
            items: Items::Raw(matches),
            admin: false,
            columns: &[("Asset", 170.0), ("Looks Like", 170.0), ("Shared Identifiers", 230.0), ("State", 110.0), ("Found", 120.0)],
            cells: match_cells,
            side: match_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: ACTS,
            empty: "No matches to review.",
            body: None,
            chart: None,
            demo: || {
                Value::Array(matches(
                    json!([{"id": "m1", "a": {"name": "nas-01"}, "b": {"name": "NAS (Proxmox VM 104)"}, "aKind": "server", "bKind": "vm", "identifiers": [{"scheme": "mac", "value": "bc:24:11:9a:00:12"}], "conflict": false, "state": "suggested", "createdAt": "2026-11-18T10:00:00Z"}]),
                ))
            },
        },
        Tab {
            path: "/api/inventory/sources",
            query: &[],
            items: Items::With(sources),
            admin: true,
            columns: &[("Source", 200.0), ("Assets", 130.0), ("Last Collected", 170.0), ("State", 160.0)],
            cells: source_cells,
            side: source_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: ACTS,
            empty: "No sources.",
            body: None,
            chart: None,
            demo: || {
                Value::Array(sources(
                    json!([{"source": "proxmox", "lastStarted": "2026-11-19T06:00:00Z", "lastFinished": "2026-11-19T06:00:04Z", "durationMs": 4120, "assets": 38, "edges": 52, "error": ""}]),
                ))
            },
        },
    ],
    web: "/#Resources",
    live: "",
    hint: "Matches need inventory managers · sources are for administrators · assets are on the Inventory page",
};
