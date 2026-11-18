//! Alert Rules (mockup 54): rules that raise alerts or record metrics, with
//! their state and each one's instances. Pause and Resume; creating,
//! editing and importing rules stay in the browser.

use serde_json::{json, Value};

use super::catalog::{n, rows_of, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, title_case};
use crate::TableCell;

fn count(v: &Value, state: &str) -> i64 {
    n(&v["state"], state)
}

fn state(v: &Value) -> TableCell {
    if v["paused"].as_bool() == Some(true) {
        return cell("Paused", "", 0);
    }
    if s(v, "kind") == "recording" {
        return cell("—", "", 0);
    }
    let (f, p) = (count(v, "firing") + count(v, "alerting"), count(v, "pending"));
    if f > 0 {
        cell(format!("{f} Firing"), if p > 0 { format!("{p} pending") } else { String::new() }, 3)
    } else if p > 0 {
        cell(format!("{p} Pending"), "", 2)
    } else {
        cell("Normal", "", 1)
    }
}

fn every(v: &Value) -> String {
    let g = &v["group"];
    let mut parts = vec![s(g, "name").into_owned()];
    if n(g, "intervalSeconds") > 0 {
        parts.push(format!(
            "every {}",
            if n(g, "intervalSeconds") % 60 == 0 { format!("{} min", n(g, "intervalSeconds") / 60) } else { format!("{} s", n(g, "intervalSeconds")) }
        ));
    }
    if !s(v, "for").is_empty() && s(v, "for") != "0s" {
        parts.push(format!("for {}", s(v, "for")));
    }
    parts.retain(|p| !p.is_empty());
    parts.join(" · ")
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    let health = s(v, "health");
    vec![
        cell(s(v, "title").into_owned(), every(v), 0),
        cell(title_case(&s(v, "kind")), "", 0),
        state(v),
        match health.as_ref() {
            "" => cell("—", "", 0),
            "ok" => cell("OK", "", 1),
            "nodata" => cell("No Data", "", 2),
            other => tag_cell(other, s(v, "lastError").into_owned()),
        },
        cell(time(v, "lastEval", now, "Never"), "", 0),
    ]
}

fn labels(v: &Value) -> String {
    v["labels"].as_object().map(|l| l.iter().map(|(k, x)| format!("{k}={}", x.as_str().unwrap_or_default())).collect::<Vec<_>>().join(", ")).unwrap_or_default()
}

/// Its instances, once loaded. (An instance's value is not shown: the app
/// drops fields named "value" on read.)
fn side(v: &Value, now: i64) -> Side {
    let rows = rows_of(v, "detail", |i| {
        let silenced = i["silenced"].as_bool() == Some(true);
        let firing = matches!(s(i, "state").as_ref(), "firing" | "alerting");
        let state = s(i, "state");
        let mut st = tag_cell(if silenced { "silenced" } else { &state }, "");
        if firing && !silenced {
            st.tone = 3;
        }
        let since = time(i, if firing { "firingAt" } else { "startedAt" }, now, "");
        vec![
            cell(if labels(i).is_empty() { "(no labels)".into() } else { labels(i) }, "", 0),
            st,
            cell(if since.is_empty() { time(i, "startedAt", now, "—") } else { since }, "", 0),
        ]
    });
    let paused = v["paused"].as_bool() == Some(true);
    Side {
        title: s(v, "title").into_owned(),
        columns: vec![("Instance", 200.0), ("State", 100.0), ("Since", 110.0)],
        rows,
        empty: if v.get("detail").is_some() { "No instances.".into() } else { "Loading its instances…".into() },
        text: if paused {
            "Paused. Resume starts it again.".into()
        } else {
            "Pause stops it and resolves the alerts it raised; Resume starts it again. Editing is in the browser.".into()
        },
        buttons: if s(v, "provisionedFrom").is_empty() {
            if paused {
                vec!["ar-resume"]
            } else {
                vec!["ar-pause"]
            }
        } else {
            vec![]
        },
    }
}

const ACTS: &[Act] = &[
    Act {
        id: "ar-resume",
        label: "Resume",
        primary: false,
        method: "POST",
        path: |v| if v["paused"].as_bool() == Some(true) { with_id("/api/observe/rules/{}/resume", v, "uid") } else { None },
        body: |_| None,
        confirm: None,
        done: "Resumed.",
    },
    Act {
        id: "ar-pause",
        label: "Pause…",
        primary: true,
        method: "POST",
        path: |v| if v["paused"].as_bool() == Some(true) { None } else { with_id("/api/observe/rules/{}/pause", v, "uid") },
        body: |_| None,
        confirm: Some("Pause this rule? The alerts it raised are resolved until it is resumed."),
        done: "Paused.",
    },
];

pub static RULES: Spec = Spec {
    slug: "rules",
    crumb: "Observe › Alert Rules",
    title: "Alert Rules",
    description: "Rules that raise alerts or record metrics from queries.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/rules",
        query: &[],
        items: Items::Auto,
        admin: false,
        columns: &[("Rule", 320.0), ("Kind", 110.0), ("State", 140.0), ("Health", 130.0), ("Last Evaluated", 150.0)],
        cells,
        side,
        detail: Some("/api/observe/rules/{id}/state"),
        stats: None,
        toolbar: &["ar-resume", "ar-pause"],
        acts: ACTS,
        empty: "No alert rules.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"uid": "r1", "title": "High CPU", "kind": "alert", "group": {"name": "Platform", "intervalSeconds": 60}, "for": "5m", "state": {"firing": 2, "normal": 3}, "health": "ok", "lastEval": "2026-11-18T09:40:40Z",
                 "detail": [{"labels": {"server": "web-01"}, "state": "firing", "firingAt": "2026-11-18T09:25:00Z", "startedAt": "2026-11-18T09:20:00Z"}, {"labels": {"server": "web-02"}, "state": "firing", "silenced": true, "firingAt": "2026-11-18T09:31:00Z"}, {"labels": {"server": "db-01"}, "state": "normal", "startedAt": "2026-11-17T22:00:00Z"}]},
                {"uid": "r2", "title": "Disk filling", "kind": "alert", "group": {"name": "Platform", "intervalSeconds": 60}, "state": {"normal": 12}, "health": "ok", "lastEval": "2026-11-18T09:40:40Z"},
                {"uid": "r3", "title": "api_error_ratio", "kind": "recording", "group": {"name": "SLOs", "intervalSeconds": 30}, "health": "ok", "lastEval": "2026-11-18T09:40:20Z"},
                {"uid": "r4", "title": "Payments 5xx", "kind": "alert", "group": {"name": "Teams"}, "paused": true, "health": "nodata", "lastEval": "2026-11-18T07:40:00Z"}
            ])
        },
    }],
    web: "/#observe/rules",
    live: "api:/observe/rules",
    hint: "Pause… asks once more · Resume · creating, editing and importing rules stay in the browser",
};
