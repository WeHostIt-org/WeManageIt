//! Incident Rules (Incidents, administrators): which alerts, executions,
//! vulnerabilities, events and compliance findings open an incident, are
//! suppressed or ignored, in evaluation order. Turn On and Turn Off switch
//! a rule. Writing rules, reordering and testing stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, joined, list, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, title_case};
use crate::TableCell;

fn yes(v: &Value, key: &str) -> bool {
    v[key].as_bool() == Some(true)
}

/// Whether the rule can be sent back whole. Label matchers and detail
/// matches hold fields the app drops on read (their values), so those rules
/// are switched in the browser.
fn whole(v: &Value) -> bool {
    let c = &v["conditions"];
    list(c, "labelMatchers").is_empty() && c.get("detailEquals").is_none_or(|d| d.as_object().is_none_or(|o| o.is_empty()))
}

pub fn severity(level: i64) -> String {
    match level {
        1 => "Critical".into(),
        2 => "High".into(),
        3 => "Medium".into(),
        4 => "Low".into(),
        _ => "—".into(),
    }
}

fn conditions(v: &Value) -> String {
    let c = &v["conditions"];
    let mut parts = vec![];
    for (k, label) in [
        ("types", "Types"),
        ("environments", "Servers"),
        ("stacks", "Stacks"),
        ("monitors", "Monitors"),
        ("monitorTags", "Monitor Tags"),
        ("assets", "Assets"),
        ("integrations", "Integrations"),
        ("tags", "Tags"),
    ] {
        if !joined(c, k).is_empty() {
            parts.push(format!("{label}: {}", joined(c, k)));
        }
    }
    if !s(c, "minLevel").is_empty() {
        parts.push(format!("At least {}", title_case(&s(c, "minLevel"))));
    }
    if !list(c, "labelMatchers").is_empty() {
        parts.push(format!("{} label matchers", list(c, "labelMatchers").len()));
    }
    parts.join(" · ")
}

fn cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let mut on = tag_cell(if yes(v, "enabled") { "On" } else { "Off" }, "");
    on.tone = if yes(v, "enabled") { 1 } else { 0 };
    vec![
        cell(n(v, "position").to_string(), "", 0),
        cell(s(v, "name").into_owned(), if s(v, "builtin").is_empty() { "".into() } else { "Built in".to_string() }, 0),
        cell(title_case(&s(v, "source")), "", 0),
        cell(title_case(&s(v, "action")), if s(v, "action") == "incident" { severity(n(v, "severity")) } else { String::new() }, 0),
        cell(if s(v, "escalationPolicyId").is_empty() { "No policy" } else { "Pages" }, "", 0),
        on,
    ]
}

fn side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Turned On", if yes(v, "enabled") { "Yes".into() } else { "No".into() }),
            ("Source", title_case(&s(v, "source"))),
            ("Matches", conditions(v)),
            ("Action", title_case(&s(v, "action"))),
            ("Severity", severity(n(v, "severity"))),
            ("Title", s(v, "title").into_owned()),
            ("Group By", s(v, "groupKey").into_owned()),
            ("Group Minutes", n(v, "groupMinutes").to_string()),
            ("Auto-Resolve", if yes(v, "autoResolve") { "Yes".into() } else { "No".into() }),
            ("Stop Here", if yes(v, "stop") { "Yes".into() } else { "No".into() }),
            ("Changed", time(v, "updatedAt", now, "")),
        ],
        if whole(v) {
            "Rules run in order; the first that matches decides unless it lets later rules run.".into()
        } else {
            "This rule matches labels or details, so it is switched and edited in the browser.".into()
        },
    );
    if whole(v) {
        side.buttons = vec![if yes(v, "enabled") { "ir-off" } else { "ir-on" }];
    }
    side
}

fn switch(v: &Value, on: bool) -> Option<Value> {
    let mut b = v.clone();
    if let Some(o) = b.as_object_mut() {
        o.insert("enabled".into(), on.into());
        o.remove("sideRow");
    }
    Some(b)
}

const ACTS: &[Act] = &[
    Act {
        id: "ir-on",
        label: "Turn On",
        primary: true,
        method: "PUT",
        path: |v| if yes(v, "enabled") || !whole(v) { None } else { with_id("/api/incident-rules/{}", v, "id") },
        body: |v| switch(v, true),
        confirm: None,
        done: "Rule turned on.",
    },
    Act {
        id: "ir-off",
        label: "Turn Off…",
        primary: false,
        method: "PUT",
        path: |v| if yes(v, "enabled") && whole(v) { with_id("/api/incident-rules/{}", v, "id") } else { None },
        body: |v| switch(v, false),
        confirm: Some("Turn this rule off? What it matched goes to the next rule."),
        done: "Rule turned off.",
    },
];

pub static INCIDENT_RULES: Spec = Spec {
    slug: "incident-rules",
    crumb: "Incidents › Incident Rules",
    title: "Incident Rules",
    description: "What opens an incident, what is suppressed and what is ignored, in the order rules run.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/incident-rules",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("#", 40.0), ("Rule", 220.0), ("Source", 110.0), ("Action", 130.0), ("Escalation", 100.0), ("State", 80.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &["ir-on", "ir-off"],
        acts: ACTS,
        empty: "No incident rules.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "r1", "position": 1, "name": "Critical Alerts", "builtin": "critical-alerts", "enabled": true, "source": "alert", "conditions": {"minLevel": "critical"}, "action": "incident", "severity": 1, "escalationPolicyId": "p1", "groupKey": "server", "groupMinutes": 10, "title": "{{title}}", "autoResolve": true, "version": 3},
                {"id": "r2", "position": 2, "name": "Maintenance Noise", "enabled": true, "source": "alert", "conditions": {"types": ["container_state"], "stacks": ["backup"]}, "action": "suppress", "version": 1},
                {"id": "r3", "position": 3, "name": "Failed Deploys", "enabled": false, "source": "execution", "conditions": {"types": ["stack.deploy"]}, "action": "incident", "severity": 3, "groupKey": "stack", "version": 2},
                {"id": "r4", "position": 4, "name": "Payments Errors", "enabled": true, "source": "event", "conditions": {"labelMatchers": [{"label": "service", "op": "="}]}, "action": "incident", "severity": 2, "escalationPolicyId": "p2", "version": 5}
            ])
        },
    }],
    web: "/#Incident%20rules",
    live: "api:/incident-rules",
    hint: "Administrators only · Turn Off… asks once more · writing, reordering and testing rules stay in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_whole_rules_switch() {
        let rules = (INCIDENT_RULES.tabs[0].demo)();
        assert!(whole(&rules[2]));
        assert!(!whole(&rules[3]));
        assert_eq!(side(&rules[3], 0).buttons.len(), 0);
        assert_eq!(switch(&rules[2], true).unwrap()["enabled"], json!(true));
        assert_eq!(conditions(&rules[1]), "Types: container_state · Stacks: backup");
    }
}
