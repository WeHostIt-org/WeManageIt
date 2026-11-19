//! Vantage Points (Status): the agents that run checks from other places,
//! the agents waiting for approval, Core's own canaries and the watchers
//! that alert when Core is unreachable. Approve, Trust, Untrust and
//! Withdraw act on an agent; Dismiss forgets a request (it comes back if
//! the agent asks again). Defaults and watchers are edited in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, joined, list, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash};
use crate::TableCell;

fn yes(v: &Value, key: &str) -> bool {
    v[key].as_bool() == Some(true)
}

fn agent_state(v: &Value) -> TableCell {
    let st = s(v, "state");
    let mut c = tag_cell(
        &st,
        if !yes(v, "enabled") {
            "Not approved"
        } else if yes(v, "trusted") {
            "Trusted"
        } else {
            ""
        },
    );
    c.tone = match st.as_ref() {
        "fresh" => 1,
        "stale" => 2,
        "offline" => 3,
        _ => 0,
    };
    c
}

fn agent_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let plan = if !s(v, "planError").is_empty() {
        s(v, "planError").into_owned()
    } else if n(v, "plan") != n(v, "runningPlan") {
        format!("Plan {} sent, running {}", n(v, "plan"), n(v, "runningPlan"))
    } else {
        format!("Plan {}", n(v, "plan"))
    };
    vec![
        cell(s(v, "name").into_owned(), joined(v, "tags"), 0),
        agent_state(v),
        cell(n(v, "monitors").to_string(), if n(v, "late") > 0 { format!("{} late", n(v, "late")) } else { String::new() }, 0),
        cell(time(v, "lastResults", now, "Never"), if s(v, "mode") == "async" { "checks in on an interval" } else { "" }, 0),
        cell(if n(v, "watcher") > 0 { format!("Watcher {}", n(v, "watcher")) } else { "—".into() }, "", 0),
        cell(plan, "", if s(v, "planError").is_empty() { 0 } else { 3 }),
    ]
}

fn agent_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("State", crate::rows::title_case(&s(v, "state"))),
            (
                "Approved",
                if !yes(v, "enabled") {
                    "No".into()
                } else if s(v, "enabledBy").is_empty() {
                    "Yes".into()
                } else {
                    format!("Yes, {} by {}", time(v, "enabledAt", now, ""), s(v, "enabledBy"))
                },
            ),
            ("Trusted", if yes(v, "trusted") { "Yes: it may run checks that use credentials".into() } else { "No".into() }),
            ("Tags", joined(v, "tags")),
            ("Monitors", joined(v, "names")),
            ("Last Results", time(v, "lastResults", now, "Never")),
            ("Last Seen", time(v, "lastSeen", now, "Never")),
            ("Results", n(v, "results").to_string()),
            ("Late", n(v, "late").to_string()),
            ("Core Address", s(v, "coreAddress").into_owned()),
        ],
        "Trust lets this agent run checks that use stored credentials.".into(),
    );
    if s(v, "state") != "revoked" {
        side.buttons = match (yes(v, "enabled"), yes(v, "trusted")) {
            (false, _) => vec!["va-approve"],
            (true, false) => vec!["va-withdraw", "va-trust"],
            (true, true) => vec!["va-withdraw", "va-untrust"],
        };
    }
    side
}

fn request_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), joined(v, "tags"), 0),
        cell(time(v, "firstAt", now, ""), "", 0),
        cell(time(v, "lastAt", now, ""), "", 0),
        cell(n(v, "posts").to_string(), "", 0),
    ]
}

fn request_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Tags", joined(v, "tags")),
            ("First Asked", time(v, "firstAt", now, "")),
            ("Last Asked", time(v, "lastAt", now, "")),
            ("Times", n(v, "posts").to_string()),
        ],
        "Approve lets it run checks; Dismiss forgets the request until it asks again.".into(),
    );
    side.buttons = vec!["va-dismiss", "va-approve"];
    side
}

fn canary_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let state = if yes(v, "skipped") { tag_cell("Skipped", "") } else { tag_cell(if yes(v, "up") { "Up" } else { "Down" }, "") };
    vec![
        cell(s(v, "target").into_owned(), "", 0),
        state,
        cell(if n(v, "latencyMs") > 0 { format!("{} ms", n(v, "latencyMs")) } else { "—".into() }, "", 0),
        cell(or_dash(&s(v, "message")).to_string(), "", 0),
    ]
}

fn canary_side(v: &Value, _now: i64) -> Side {
    facts(
        &s(v, "target"),
        &[("Result", s(v, "message").into_owned())],
        "Canaries tell a Core outage from a network one: when they fail too, Core holds alerts.".into(),
    )
}

fn watcher_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![cell(n(v, "priority").to_string(), "", 0), cell(s(v, "name").into_owned(), "", 0), cell(list(v, "alerters").len().to_string(), "Channels", 0)]
}

fn watcher_side(v: &Value, _now: i64) -> Side {
    facts(
        &s(v, "name"),
        &[("Priority", n(v, "priority").to_string()), ("Channels", list(v, "alerters").len().to_string())],
        "Watchers alert these Channels when Core stops answering. Edit them in the browser.".into(),
    )
}

fn agent_put(v: &Value, enabled: bool, trusted: bool) -> Option<Value> {
    let _ = v;
    Some(json!({"enabled": enabled, "trusted": trusted}))
}

const ACTS: &[Act] = &[
    Act {
        id: "va-approve",
        label: "Approve",
        primary: true,
        method: "PUT",
        path: |v| if yes(v, "enabled") { None } else { with_id("/api/uptime/vantage/agents/{}", v, "id") },
        body: |v| agent_put(v, true, false),
        confirm: None,
        done: "Agent approved.",
    },
    Act {
        id: "va-trust",
        label: "Trust…",
        primary: false,
        method: "PUT",
        path: |v| if yes(v, "enabled") && !yes(v, "trusted") { with_id("/api/uptime/vantage/agents/{}", v, "id") } else { None },
        body: |v| agent_put(v, true, true),
        confirm: Some("Trust this agent? It may then run checks that use stored credentials."),
        done: "Agent trusted.",
    },
    Act {
        id: "va-untrust",
        label: "Untrust",
        primary: false,
        method: "PUT",
        path: |v| if yes(v, "trusted") { with_id("/api/uptime/vantage/agents/{}", v, "id") } else { None },
        body: |v| agent_put(v, true, false),
        confirm: None,
        done: "Agent no longer trusted.",
    },
    Act {
        id: "va-withdraw",
        label: "Withdraw…",
        primary: false,
        method: "PUT",
        path: |v| if yes(v, "enabled") { with_id("/api/uptime/vantage/agents/{}", v, "id") } else { None },
        body: |v| agent_put(v, false, false),
        confirm: Some("Withdraw this agent's approval? It stops running checks."),
        done: "Approval withdrawn.",
    },
    Act {
        id: "va-dismiss",
        label: "Dismiss",
        primary: false,
        method: "DELETE",
        path: |v| with_id("/api/uptime/vantage/requests/{}", v, "id"),
        body: |_| None,
        confirm: None,
        done: "Request dismissed; it comes back if the agent asks again.",
    },
];

fn demo() -> Value {
    json!({
        "core": {"canaries": [
            {"target": "1.1.1.1", "up": true, "latencyMs": 12, "message": "OK"},
            {"target": "https://www.google.com", "up": true, "latencyMs": 48, "message": "HTTP 200"},
            {"target": "router.lan", "skipped": true, "message": "Skipped: canaries only"}
        ]},
        "agents": [
            {"id": "a1", "name": "office-01", "tags": ["office"], "state": "fresh", "enabled": true, "trusted": true, "monitors": 12, "names": ["GitLab", "Printers"], "lastResults": "2026-11-18T09:59:30Z", "watcher": 1, "plan": 7, "runningPlan": 7, "late": 0},
            {"id": "a2", "name": "vps-fra", "tags": ["cloud", "eu"], "state": "stale", "enabled": true, "trusted": false, "mode": "async", "monitors": 20, "lastResults": "2026-11-18T09:40:00Z", "watcher": 2, "plan": 9, "runningPlan": 8, "late": 3},
            {"id": "a3", "name": "pi-garage", "tags": [], "state": "offline", "enabled": false, "monitors": 0, "plan": 0, "runningPlan": 0}
        ],
        "requests": [{"id": "q1", "name": "laptop-sam", "tags": ["roaming"], "firstAt": "2026-11-18T08:00:00Z", "lastAt": "2026-11-18T09:55:00Z", "posts": 14}],
        "watchers": [{"agentId": "a1", "name": "office-01", "priority": 1, "alerters": ["c1", "c2"]}, {"agentId": "a2", "name": "vps-fra", "priority": 2, "alerters": ["c1"]}]
    })
}

pub static VANTAGE: Spec = Spec {
    slug: "vantage",
    crumb: "Status › Vantage Points",
    title: "Vantage Points",
    description: "Agents that check your monitors from other places, and how Core tells its own outage from yours.",
    tab_names: &["Agents", "Waiting For Approval", "Canaries", "Watchers"],
    tabs: &[
        Tab {
            path: "/api/uptime/vantage",
            query: &[],
            items: Items::At("/agents"),
            admin: false,
            columns: &[("Agent", 170.0), ("State", 130.0), ("Monitors", 90.0), ("Last Results", 170.0), ("Watcher", 90.0), ("Plan", 200.0)],
            cells: agent_cells,
            side: agent_side,
            detail: None,
            stats: None,
            toolbar: &["va-approve"],
            acts: ACTS,
            empty: "No agents run checks yet.",
            body: None,
            chart: None,
            demo: || demo()["agents"].clone(),
        },
        Tab {
            path: "/api/uptime/vantage",
            query: &[],
            items: Items::At("/requests"),
            admin: true,
            columns: &[("Agent", 200.0), ("First Asked", 150.0), ("Last Asked", 150.0), ("Times", 80.0)],
            cells: request_cells,
            side: request_side,
            detail: None,
            stats: None,
            toolbar: &["va-dismiss", "va-approve"],
            acts: ACTS,
            empty: "No agents are waiting.",
            body: None,
            chart: None,
            demo: || demo()["requests"].clone(),
        },
        Tab {
            path: "/api/uptime/vantage",
            query: &[],
            items: Items::At("/core/canaries"),
            admin: false,
            columns: &[("Target", 240.0), ("State", 100.0), ("Latency", 90.0), ("Result", 240.0)],
            cells: canary_cells,
            side: canary_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No canaries.",
            body: None,
            chart: None,
            demo: || demo()["core"]["canaries"].clone(),
        },
        Tab {
            path: "/api/uptime/vantage",
            query: &[],
            items: Items::At("/watchers"),
            admin: false,
            columns: &[("Priority", 80.0), ("Agent", 220.0), ("Alerts", 160.0)],
            cells: watcher_cells,
            side: watcher_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No watchers. Choose them in the browser.",
            body: None,
            chart: None,
            demo: || demo()["watchers"].clone(),
        },
    ],
    web: "/#Vantage%20points",
    live: "api:/uptime/vantage",
    hint: "Trust… and Withdraw… ask once more · defaults and watchers are edited in the browser",
};
