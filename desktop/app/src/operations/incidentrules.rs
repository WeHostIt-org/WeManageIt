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
        "Rules run in order; the first that matches decides unless it lets later rules run.".into(),
    );
    side.buttons = vec![if yes(v, "enabled") { "ir-off" } else { "ir-on" }];
    side
}

/// Only `enabled` changes: matchers and everything else go back as Core
/// holds them (record.rs).
fn switch(_: &Value, on: bool) -> Option<Value> {
    Some(json!({"enabled": on}))
}

const ACTS: &[Act] = &[
    Act {
        id: "ir-on",
        label: "Turn On",
        primary: true,
        method: "MERGE /api/incident-rules id,name,position,enabled,source,conditions,action,severity,assetId,escalationPolicyId,groupKey,groupMinutes,title,autoResolve,stop,builtin,version",
        path: |v| if yes(v, "enabled") { None } else { with_id("/api/incident-rules/{}", v, "id") },
        body: |v| switch(v, true),
        confirm: None,
        done: "Rule turned on.",
    },
    Act {
        id: "ir-off",
        label: "Turn Off…",
        primary: false,
        method: "MERGE /api/incident-rules id,name,position,enabled,source,conditions,action,severity,assetId,escalationPolicyId,groupKey,groupMinutes,title,autoResolve,stop,builtin,version",
        path: |v| if yes(v, "enabled") { with_id("/api/incident-rules/{}", v, "id") } else { None },
        body: |v| switch(v, false),
        confirm: Some("Turn this rule off? What it matched goes to the next rule."),
        done: "Rule turned off.",
    },
];

thread_local! {
    /// Test the Rules: type, level and title, and what the test said.
    static SAMPLE: std::cell::RefCell<(String, usize, String, String)> = std::cell::RefCell::new(("container_state".into(), 2, "web-1 stopped".into(), String::new()));
}

const LEVELS: [&str; 3] = ["info", "warning", "critical"];

/// The page as the web's: the rules in order with a tick and up and down,
/// then Test the Rules.
pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{one, row, sec, t, Cx};
    let last = p.items.len().saturating_sub(1);
    let mut rules = sec("ir-rules", 2, "Rules");
    rules.rows = super::model(
        p.items
            .iter()
            .enumerate()
            .map(|(i, v)| {
                let sev = n(v, "severity");
                let words = format!(
                    "{} → {}{}{}",
                    s(v, "source"),
                    s(v, "action"),
                    if sev > 0 { format!(" SEV{sev}") } else { String::new() },
                    if s(v, "escalationPolicyId").is_empty() { " · no policy" } else { " · pages" }
                );
                let mut r = row(vec![t(s(v, "name").into_owned()), t(words).tone(9)]);
                r.kind = 26;
                r.on = yes(v, "enabled");
                r.pick = i32::from(i == 0) + if i == last { 2 } else { 0 };
                r
            })
            .collect(),
    );
    let (kind, level, title, result) = SAMPLE.with(|x| x.borrow().clone());
    let mut test = sec("ir-test", 7, "Test the Rules");
    let mut a = row(vec![t("").sub("Alert type").sub2(kind)]);
    a.kind = 1;
    let mut b = row(vec![t("")]);
    b.kind = 2;
    b.options = super::model(LEVELS.iter().map(|x| slint::SharedString::from(*x)).collect());
    b.pick = level as i32;
    let mut c = row(vec![t("").sub("Title").sub2(title)]);
    c.kind = 1;
    c.options = super::model(vec![slint::SharedString::from("Test")]);
    test.rows = super::model(vec![a, b, c]);
    test.footer = result.into();
    crate::panels::show(st, "incident-rules", "Evaluated in order; the first that matches decides", vec![], vec![one(rules), one(test)]);
}

/// A rule's tick, up or down, and Test.
pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, item: i32) {
    let items = app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(p.items.clone()) } else { None }).flatten().unwrap_or_default();
    let r = row.max(0) as usize;
    match (sid, id) {
        ("ir-rules", "toggle") => {
            let Some(v) = items.get(r) else { return };
            let on = !yes(v, "enabled");
            let act = &ACTS[if on { 0 } else { 1 }];
            if let (Some(p), Some(b)) = ((act.path)(v), (act.body)(v)) {
                app.request(act.method, p, Some(b), act.done);
            }
        }
        ("ir-rules", "button") => {
            let mut ids: Vec<Value> = items.iter().map(|v| v["id"].clone()).collect();
            let to = if item == 0 { r.checked_sub(1) } else { Some(r + 1).filter(|x| *x < ids.len()) };
            if let Some(to) = to {
                let x = ids.remove(r);
                ids.insert(to, x);
                app.request("POST", "/api/incident-rules/reorder".into(), Some(json!({"ids": ids})), "Rules reordered.");
            }
        }
        ("ir-test", "row-button") => {
            let (kind, level, title, _) = SAMPLE.with(|x| x.borrow().clone());
            let Some(client) = app.client() else { return };
            app.rt.spawn(async move {
                let body = json!({"type": kind, "level": LEVELS[level], "title": title});
                let res = client.call("POST", "/api/incident-rules/test", &[], Some(body)).await;
                crate::on_ui(move |app, _| {
                    let words = match res {
                        Ok(v) if v["matched"].is_object() => {
                            format!("“{}”: {}, SEV{}, titled “{}”", s(&v["matched"], "name"), s(&v, "action"), n(&v, "severity"), s(&v, "title"))
                        }
                        Ok(_) => "No rule matches; no incident opens.".to_string(),
                        Err(e) => format!("Not done: {}", crate::pages::explain(&e)),
                    };
                    SAMPLE.with(|x| x.borrow_mut().3 = words);
                    app.load();
                });
            });
        }
        _ => {}
    }
}

/// The level chosen for the test.
pub fn panel_pick(id: &str, i: i32) {
    if id == "row-1" {
        SAMPLE.with(|x| x.borrow_mut().1 = i.clamp(0, 2) as usize);
    }
}

/// Typing the test's type or title.
pub fn panel_edit(row: i32, text: &str) {
    SAMPLE.with(|x| match row {
        0 => x.borrow_mut().0 = text.to_string(),
        2 => x.borrow_mut().2 = text.to_string(),
        _ => {}
    });
}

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
            // The web harness's rules.
            json!([
                {"id": "r1", "position": 1, "name": "Critical alerts open a SEV2", "builtin": "critical-alerts", "enabled": true, "source": "alerts", "conditions": {"level": "critical"}, "action": "incident", "severity": 2, "escalationPolicyId": "ep1", "groupKey": "{{resource}}", "title": "{{title}}", "autoResolve": true, "stop": true, "version": 3},
                {"id": "r2", "position": 2, "name": "Ignore alerts during maintenance", "enabled": true, "source": "status", "conditions": {"types": ["container_state"], "stacks": ["backup"]}, "action": "suppress", "stop": true, "version": 1},
                {"id": "r3", "position": 3, "name": "Warnings open a SEV4", "enabled": false, "source": "alerts", "conditions": {"level": "warning"}, "action": "incident", "severity": 4, "groupKey": "{{resource}}", "title": "{{title}}", "autoResolve": true, "version": 1}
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
    fn every_rule_switches_and_sends_only_the_change() {
        let rules = (INCIDENT_RULES.tabs[0].demo)();
        // The write sends only the change; record.rs keeps the rest.
        assert_eq!(side(&rules[2], 0).buttons.len(), 1);
        assert_eq!(switch(&rules[2], true).unwrap(), json!({"enabled": true}));
        assert_eq!(conditions(&rules[1]), "Types: container_state · Stacks: backup");
    }
}
