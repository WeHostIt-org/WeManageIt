//! Subscribers (Notifications): the people and audiences routes send to,
//! with Restore from the trash. Destinations and contact details that hold secrets are never
//! shown. Editors stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, list, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, row, title_case};
use crate::TableCell;

fn yes(v: &Value, key: &str) -> bool {
    v[key].as_bool() == Some(true)
}

// ---- Subscribers ---------------------------------------------------------------------------

fn person_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), s(v, "reference").into_owned(), 0),
        cell(title_case(&s(v, "kind")), "", 0),
        cell(or_dash(&s(v, "timezone")).to_string(), "", 0),
        if s(v, "deletedAt").is_empty() { cell(time(v, "updatedAt", now, ""), "", 0) } else { tag_cell("In Trash", time(v, "deletedAt", now, "")) },
    ]
}

fn person_side(v: &Value, now: i64) -> Side {
    let rows = list(v, "detail")
        .iter()
        .enumerate()
        .map(|(i, m)| {
            let mut st = tag_cell(if yes(m, "verified") { "Verified" } else { "Not Verified" }, "");
            st.tone = if yes(m, "verified") { 1 } else { 2 };
            row(
                &i.to_string(),
                vec![
                    cell(or_dash(&s(m, "label")).to_string(), title_case(&s(m, "kind")), 0),
                    cell(s(m, "hint").into_owned(), "", 0),
                    st,
                    cell(time(m, "lastSentAt", now, "Never"), "", 0),
                ],
            )
        })
        .collect();
    let gone = !s(v, "deletedAt").is_empty();
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Method", 120.0), ("Sends To", 140.0), ("State", 100.0), ("Last Sent", 90.0)],
        rows,
        empty: if v.get("detail").is_some() { "No contact methods.".into() } else { "Loading contact methods…".into() },
        text: if gone {
            "Restore brings them back with their contact methods.".into()
        } else {
            format!("{} · {} · editing and preferences are in the browser", title_case(&s(v, "kind")), or_dash(&s(v, "locale")))
        },
        buttons: if gone { vec!["sb-restore"] } else { vec![] },
    }
}

fn audience_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), s(v, "description").into_owned(), 0),
        cell(title_case(&s(v, "kind")), "", 0),
        cell(or_dash(&s(v, "follows")).to_string(), "", 0),
        cell(n(v, "reaches").to_string(), "", 0),
        if s(v, "deletedAt").is_empty() { cell("", "", 0) } else { tag_cell("In Trash", time(v, "deletedAt", now, "")) },
    ]
}

fn audience_side(v: &Value, _now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Kind", title_case(&s(v, "kind"))),
            ("Follows", s(v, "follows").into_owned()),
            ("Reaches Now", n(v, "reaches").to_string()),
            ("Members", list(v, "members").len().to_string()),
        ],
        "Audiences are edited in the browser.".into(),
    );
    if !s(v, "deletedAt").is_empty() {
        side.buttons = vec!["au-restore"];
    }
    side
}

const PEOPLE: &[(&str, f32)] = &[("Name", 240.0), ("Kind", 110.0), ("Time Zone", 160.0), ("Changed", 150.0)];
const AUDIENCES: &[(&str, f32)] = &[("Audience", 240.0), ("Kind", 100.0), ("Follows", 180.0), ("Reaches Now", 110.0), ("", 130.0)];

fn people_demo() -> Value {
    json!([
        {"id": "p1", "name": "Kyle Handy", "reference": "kyle", "kind": "user", "timezone": "Europe/London", "locale": "en-GB", "updatedAt": "2026-11-01T10:00:00Z",
         "detail": [{"id": "m1", "kind": "email", "label": "Work Email", "hint": "k…@example.com", "verified": true}, {"id": "m2", "kind": "push", "label": "Phone", "hint": "Pixel 8", "verified": true}]},
        {"id": "p2", "name": "Building Manager", "reference": "external", "kind": "external", "timezone": "Europe/London", "updatedAt": "2026-10-20T10:00:00Z"}
    ])
}

pub static SUBSCRIBERS: Spec = Spec {
    slug: "subscribers",
    crumb: "Notifications › Subscribers",
    title: "Subscribers",
    description: "People and outside contacts who receive notifications, with their audiences.",
    tab_names: &["People", "Audiences", "People In Trash", "Audiences In Trash"],
    tabs: &[
        Tab {
            path: "/api/notify/subscribers",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: PEOPLE,
            cells: person_cells,
            side: person_side,
            detail: Some("/api/notify/subscribers/{id}/contact-methods"),
            stats: None,
            toolbar: &[],
            acts: ACTS,
            empty: "No subscribers.",
            body: None,
            chart: None,
            demo: people_demo,
        },
        Tab {
            path: "/api/notify/audiences",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: AUDIENCES,
            cells: audience_cells,
            side: audience_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: ACTS,
            empty: "No audiences.",
            body: None,
            chart: None,
            demo: || json!([{"id": "a1", "name": "Admins", "description": "Everyone with the administrator role", "kind": "group", "follows": "Administrators", "reaches": 3, "members": []}, {"id": "a2", "name": "On Call Now", "kind": "oncall", "follows": "Homelab Primary", "reaches": 1}]),
        },
        Tab {
            path: "/api/notify/subscribers",
            query: &[("trash", "1")],
            items: Items::Auto,
            admin: false,
            columns: PEOPLE,
            cells: person_cells,
            side: person_side,
            detail: Some("/api/notify/subscribers/{id}/contact-methods"),
            stats: None,
            toolbar: &["sb-restore"],
            acts: ACTS,
            empty: "The trash is empty.",
            body: None,
            chart: None,
            demo: || json!([{"id": "p9", "name": "Former Contractor", "kind": "external", "deletedAt": "2026-11-05T10:00:00Z"}]),
        },
        Tab {
            path: "/api/notify/audiences",
            query: &[("trash", "1")],
            items: Items::Auto,
            admin: false,
            columns: AUDIENCES,
            cells: audience_cells,
            side: audience_side,
            detail: None,
            stats: None,
            toolbar: &["au-restore"],
            acts: ACTS,
            empty: "The trash is empty.",
            body: None,
            chart: None,
            demo: || json!([{"id": "a9", "name": "Night Shift", "kind": "list", "reaches": 0, "deletedAt": "2026-11-03T10:00:00Z"}]),
        },
    ],
    web: "/#Subscribers",
    live: "api:/notify/subscribers",
    hint: "Adding and editing people, audiences, contact methods and preferences are in the browser",
};

// ---- Acts ------------------------------------------------------------------------------------

const ACTS: &[Act] = &[
    Act {
        id: "sb-restore",
        label: "Restore",
        primary: true,
        method: "POST",
        path: |v| if s(v, "deletedAt").is_empty() { None } else { with_id("/api/notify/subscribers/{}/restore", v, "id") },
        body: |_| None,
        confirm: None,
        done: "Subscriber restored.",
    },
    Act {
        id: "au-restore",
        label: "Restore",
        primary: true,
        method: "POST",
        path: |v| if s(v, "deletedAt").is_empty() { None } else { with_id("/api/notify/audiences/{}/restore", v, "id") },
        body: |_| None,
        confirm: None,
        done: "Audience restored.",
    },
];
