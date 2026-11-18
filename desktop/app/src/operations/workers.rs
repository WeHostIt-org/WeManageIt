//! Workers (mockup 35): worker groups with their workers, and the queue.
//! Group scripts and tokens stay in the browser.

use serde_json::{json, Value};

use super::catalog::{joined, list, n, rows_of, s, time, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn alive(v: &Value) -> usize {
    list(v, "workers").iter().filter(|w| w["alive"].as_bool() == Some(true)).count()
}

fn cells(v: &Value, _: i64) -> Vec<TableCell> {
    let total = list(v, "workers").len();
    let up = alive(v);
    vec![
        cell(s(v, "name").into_owned(), if v["dedicated"].as_bool() == Some(true) { "Dedicated" } else { "" }, 0),
        cell(format!("{up} of {total} alive"), "", if up < total { 2 } else { 0 }),
        cell(n(v, "running").to_string(), "", 0),
        cell(n(v, "pending").to_string(), "", if n(v, "pending") > 0 { 2 } else { 0 }),
        cell(n(v, "concurrency").to_string(), "", 0),
        cell(or_dash(&joined(v, "tags")).to_string(), "", 0),
    ]
}

fn side(v: &Value, now: i64) -> Side {
    let rows = rows_of(v, "workers", |w| {
        vec![
            cell(
                s(w, "name").into_owned(),
                if w["alive"].as_bool() == Some(true) { String::new() } else { "not alive".into() },
                if w["alive"].as_bool() == Some(true) { 0 } else { 3 },
            ),
            cell(s(w, "version").into_owned(), format!("{} {}", s(w, "os"), s(w, "arch")), 0),
            cell(time(w, "lastSeen", now, "—"), "", 0),
        ]
    });
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Worker", 150.0), ("Version", 120.0), ("Last Seen", 120.0)],
        rows,
        empty: "No workers in this group.".into(),
        text: format!("Concurrency {}. Scripts and tokens stay in the browser.", n(v, "concurrency")),
        buttons: vec![],
    }
}

fn pool_cells(v: &Value, _: i64) -> Vec<TableCell> {
    let oldest = n(v, "oldestSeconds");
    vec![
        cell(s(v, "name").into_owned(), title_case(&s(v, "kind")), 0),
        cell(
            n(v, "pending").to_string(),
            if oldest > 0 { format!("oldest {}", super::span(oldest)) } else { String::new() },
            if n(v, "pending") > 0 { 2 } else { 0 },
        ),
        cell(n(v, "running").to_string(), "", 0),
        cell(n(v, "slots").to_string(), "", 0),
        cell(
            n(v, "workers").to_string(),
            if n(v, "lost") > 0 { format!("{} lost", n(v, "lost")) } else { String::new() },
            if n(v, "lost") > 0 { 3 } else { 0 },
        ),
    ]
}

fn pool_side(v: &Value, _: i64) -> Side {
    super::catalog::facts(
        &s(v, "name"),
        &[("Kind", title_case(&s(v, "kind"))), ("Tags", joined(v, "tags")), ("Waiting", n(v, "pending").to_string()), ("Running", n(v, "running").to_string())],
        String::new(),
    )
}

pub static WORKERS: Spec = Spec {
    slug: "workers",
    crumb: "Automation › Workers",
    title: "Workers",
    description: "Worker groups that run executions, their workers and the queue.",
    tab_names: &["Groups", "Queue"],
    tabs: &[
        Tab {
            path: "/api/worker-groups",
            query: &[],
            items: Items::Auto,
            admin: true,
            columns: &[("Group", 220.0), ("Workers", 150.0), ("Running", 90.0), ("Waiting", 90.0), ("Concurrency", 110.0), ("Tags", 160.0)],
            cells,
            side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No worker groups.",
            body: None,
            chart: None,
            demo: || {
                let w = |name: &str, alive: bool, seen: &str| json!({"name": name, "version": "3.42.0", "os": "linux", "arch": "amd64", "alive": alive, "lastSeen": seen});
                json!([
                    {"name": "default", "concurrency": 8, "running": 3, "pending": 0, "workers": [w("core-1", true, "2026-11-18T09:40:00Z"), w("core-2", true, "2026-11-18T09:40:00Z")]},
                    {"name": "gpu", "dedicated": true, "concurrency": 2, "running": 1, "pending": 4, "tags": ["gpu", "cuda"], "initScript": "export TOKEN=x",
                     "workers": [w("gpu-01", true, "2026-11-18T09:40:00Z"), w("gpu-02", false, "2026-11-18T09:26:00Z")]},
                    {"name": "edge", "concurrency": 4, "tags": ["edge"], "workers": [w("e1", true, "2026-11-18T09:40:00Z")]}
                ])
            },
        },
        Tab {
            path: "/api/queue",
            query: &[],
            items: Items::At("/pools"),
            admin: true,
            columns: &[("Pool", 240.0), ("Waiting", 150.0), ("Running", 100.0), ("Slots", 100.0), ("Workers", 120.0)],
            cells: pool_cells,
            side: pool_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "Nothing queued.",
            body: None,
            chart: None,
            demo: || json!([{"name": "default", "kind": "group", "pending": 0, "running": 3, "slots": 16, "workers": 2}]),
        },
    ],
    web: "/#Workers",
    live: "api:/worker-groups",
    hint: "Groups: workers and how busy they are · Queue: what is waiting in each pool · tokens, scripts and editing stay in the browser",
};
