//! Alerts (Overview) as the web's: Instance Health for administrators,
//! where alerts are sent, the open or recent alerts with who was notified,
//! and Resolve.

use serde_json::{json, Value};

use super::catalog::{list, n, s, Items, Side, Spec, Tab};
use crate::TableCell;

/// The web's since(): "21 min", "3 h", "2 d".
fn since(from: &str, to: Option<&str>, now: i64) -> String {
    let Some(a) = super::secs(from) else { return "—".into() };
    let b = to.and_then(super::secs).unwrap_or(now);
    let m = ((b - a) as f64 / 60.0).round() as i64;
    if m < 1 {
        "under a minute".into()
    } else if m < 60 {
        format!("{m} min")
    } else if m < 1440 {
        format!("{} h", (m as f64 / 60.0).round() as i64)
    } else {
        format!("{} d", (m as f64 / 1440.0).round() as i64)
    }
}

fn resolved(v: &Value) -> Option<String> {
    v["resolvedAt"].as_str().filter(|x| !x.is_empty()).map(String::from)
}

/// The page's other answer: Instance Health, for administrators.
pub async fn extra(client: &wemanageit::Client, admin: bool) -> Value {
    let health = if admin { client.call("GET", "/api/health/instance", &[], None).await.unwrap_or(Value::Null) } else { Value::Null };
    json!({"admin": admin, "health": health})
}

/// The web harness's health report, for the demo.
pub fn demo_extra() -> Value {
    let at = |secs: i64| crate::operations::oncall::stamp(super::now() - secs);
    json!({"admin": true, "health": {
        "checkedAt": at(26),
        "checks": [
            {"key": "sender", "title": "Notification sender", "ok": false, "level": "warning", "detail": "1 Channel is retrying deliveries", "action": "Open Deliveries to see the error and retry.", "since": at(600)},
            {"key": "db", "title": "Database", "ok": true, "detail": ""},
            {"key": "queue", "title": "Job queue", "ok": true, "detail": ""},
            {"key": "agents", "title": "Agent gateway", "ok": true, "detail": ""}
        ],
        "alerts": []
    }})
}

fn demo_alerts(recent: bool) -> Value {
    let at = |secs: i64| crate::operations::oncall::stamp(super::now() - secs);
    let mut v = vec![
        json!({"id": 301, "type": "server_unreachable", "level": "critical", "title": "media-02 is offline", "message": "The agent has not reported for 21 minutes.",
            "details": {"lastSeen": "21 min ago"}, "startedAt": at(1260), "resolvedAt": null,
            "deliveries": [{"alerter": "Ops email", "event": "open", "state": "sent", "attempts": 1, "error": ""}, {"alerter": "Phone push", "event": "open", "state": "sent", "attempts": 1, "error": ""}]}),
        json!({"id": 300, "type": "server_usage_cpu", "level": "warning", "title": "CPU 83% on nas-01", "message": "Above the 80% warning threshold.",
            "details": {"cpu": "83.2%", "threshold": "80%"}, "startedAt": at(600), "resolvedAt": null,
            "deliveries": [{"alerter": "Team webhook", "event": "open", "state": "failed", "attempts": 3, "error": "503 Service Unavailable"}]}),
    ];
    if recent {
        v.push(json!({"id": 297, "type": "container_state", "level": "critical", "title": "jellyfin stopped", "message": "Exited with code 1.",
            "startedAt": at(7200), "resolvedAt": at(6600),
            "deliveries": [{"alerter": "Ops email", "event": "open", "state": "sent", "attempts": 1, "error": ""}, {"alerter": "Ops email", "event": "resolve", "state": "sent", "attempts": 1, "error": ""}]}));
        v.push(json!({"id": 295, "type": "image_update", "level": "info", "title": "Image update for jellyfin/jellyfin:10.9", "message": "A new digest is published.",
            "startedAt": at(10800), "resolvedAt": at(10800), "deliveries": []}));
    }
    Value::Array(v)
}

fn cells(_v: &Value, _now: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _now: i64) -> Side {
    Side::default()
}

/// The page as the web's.
pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{one, row, sec, t, table, Cx};
    let now = super::now();
    let extra = p.chart.clone().unwrap_or(Value::Null);
    let admin = extra["admin"].as_bool() == Some(true);
    let operator = super::is_operator(st);
    let mut bands = vec![];
    let health = &extra["health"];
    if admin && health.is_object() {
        let checks = list(health, "checks");
        let failing: Vec<&Value> = checks.iter().filter(|c| c["ok"].as_bool() != Some(true)).collect();
        let mut panel = sec("al-health", 2, "Instance Health");
        let checked = s(health, "checkedAt");
        panel.meta = if checked.is_empty() { "Not checked yet".into() } else { format!("Checked {}", crate::infra::ago(&checked, now)).into() };
        let check_row = |cell: crate::KCell| {
            let mut r = row(vec![cell]);
            r.kind = 33;
            r
        };
        let mut rows: Vec<crate::KRow> = vec![];
        if failing.is_empty() {
            rows.push(check_row(t(format!("Core and its workers are healthy: {} checks pass", checks.len())).tone(1)));
        }
        for c in &failing {
            let since = s(c, "since");
            rows.push(check_row(
                t(format!("{}: {}", s(c, "title"), s(c, "detail")))
                    .tone(if s(c, "level") == "critical" { 3 } else { 2 })
                    .sub(s(c, "action").into_owned())
                    .sub2(if since.is_empty() { String::new() } else { format!("Since {}", crate::infra::ago(&since, now)) }),
            ));
        }
        if !failing.is_empty() && checks.len() > failing.len() {
            rows.push(check_row(t(format!("{} other checks pass.", checks.len() - failing.len())).tone(9)));
        }
        panel.rows = super::model(rows);
        bands.push(one(panel));
    }
    if admin {
        let mut line = sec("al-where", 32, "");
        line.rows = super::model(vec![row(vec![
            t("Where alerts are sent is set up under Notifications: "),
            t("Channels").link(),
            t(" and "),
            t("Deliveries").link(),
            t("."),
        ])]);
        bands.push(one(line));
    }
    let open: Vec<&Value> = p.items.iter().filter(|a| resolved(a).is_none()).collect();
    let critical = open.iter().filter(|a| s(a, "level") == "critical").count();
    let mut choose = row(vec![t("")]);
    choose.kind = 2;
    choose.options = crate::kube::strings(&["Open alerts".to_string(), "Open and recent".to_string()]);
    choose.pick = p.tab.clamp(0, 1);
    let mut count = row(vec![t(format!("{} open{}", open.len(), if critical > 0 { format!(" · {critical} critical") } else { String::new() }))]);
    count.kind = 6;
    bands.push(one(crate::panels::filters("al-show", vec![choose, count], &[150.0, 300.0])));
    if p.items.is_empty() {
        let mut empty = sec("al-empty", 14, if p.tab == 0 { "All Clear" } else { "No Alerts Yet" });
        empty.note =
            "Alerts appear when a Server goes offline or crosses a usage threshold, a container stops, a Stack becomes unhealthy, or an image update is found."
                .into();
        bands.push(one(empty));
    } else {
        let rows = p
            .items
            .iter()
            .map(|a| {
                let done = resolved(a);
                let image = s(a, "type") == "image_update";
                let details = a["details"].as_object().map(|d| {
                    let mut kv: Vec<(&String, &Value)> = d.iter().collect();
                    kv.sort_by(|x, y| x.0.cmp(y.0));
                    kv.iter().map(|(k, v)| format!("{k}: {}", v.as_str().map(String::from).unwrap_or_else(|| v.to_string()))).collect::<Vec<_>>().join(" · ")
                });
                let level = s(a, "level");
                let badge = if done.is_some() {
                    t(if image { "notice" } else { "resolved" }).tone(11)
                } else {
                    t(level.as_ref()).tone(match level.as_ref() {
                        "critical" => 13,
                        "warning" => 12,
                        _ => 14,
                    })
                };
                let started = s(a, "startedAt");
                let when = t(super::incoverview::us_long(&started)).sub(match &done {
                    Some(_) if image => "One-time event".to_string(),
                    Some(r) => format!("Lasted {}", since(&started, Some(r), now)),
                    None => format!("Open for {}", since(&started, None, now)),
                });
                let deliveries = list(a, "deliveries");
                let notified = if deliveries.is_empty() {
                    t("").sub("No Channel selected it")
                } else {
                    let mut c = t("").tone(18);
                    c.lines = super::model(
                        deliveries
                            .iter()
                            .map(|d| {
                                let state = s(d, "state");
                                crate::KLine {
                                    text: format!(
                                        "{}{}{}",
                                        s(d, "alerter"),
                                        if s(d, "event") == "resolve" { " ✓" } else { "" },
                                        if state != "sent" { format!(" · {state}") } else { String::new() }
                                    )
                                    .into(),
                                    tone: if state == "sent" { 0 } else { 2 },
                                    ..Default::default()
                                }
                            })
                            .collect(),
                    );
                    c
                };
                let mut title = t(s(a, "title").into_owned()).bold().sub(s(a, "message").into_owned());
                if let Some(d) = details.filter(|d| !d.is_empty()) {
                    title = title.sub2(d);
                }
                let mut resolve = t("");
                if operator && done.is_none() {
                    resolve.button = "Resolve".into();
                }
                row(vec![title, badge, when, notified, resolve])
            })
            .collect();
        bands.push(one(table(sec("al-list", 0, ""), &["ALERT", "LEVEL", "WHEN", "NOTIFIED", ""], &[0.32, 0.13, 0.21, 0.22, 0.12], rows)));
    }
    let meta = String::new();
    crate::panels::show(st, "alerts", &meta, vec![], bands);
}

/// A click: Channels or Deliveries, or Resolve on a row.
pub fn panel_act(app: &std::rc::Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    match (sid, id) {
        ("al-where", "link") => app.open_hash(if row == 1 { "Channels" } else { "Deliveries" }),
        ("al-list", "cell-button") => {
            let items = app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(p.items.clone()) } else { None }).flatten().unwrap_or_default();
            if let Some(a) = items.get(row.max(0) as usize) {
                let id = n(a, "id").to_string();
                app.request(
                    "POST",
                    wemanageit::path("/api/alerts/{id}/resolve", &[("id", &id)]),
                    None,
                    "Alert resolved. It opens again if the problem is still there at the next check.",
                );
            }
        }
        _ => {}
    }
}

/// The choice of open or open and recent alerts.
pub fn panel_pick(app: &crate::App, sid: &str, i: i32) {
    if sid == "al-show" {
        if let Some(ui) = app.ui.upgrade() {
            slint::ComponentHandle::global::<crate::AppState>(&ui).set_list_tab(i);
        }
        app.ops_tab(i);
    }
}

const fn by(query: &'static [(&'static str, &'static str)], demo: fn() -> Value) -> Tab {
    Tab {
        path: "/api/alerts",
        query,
        items: Items::Auto,
        admin: false,
        columns: &[("Alert", 300.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No alerts.",
        body: None,
        chart: None,
        demo,
    }
}

pub static ALERTS: Spec = Spec {
    slug: "alerts",
    crumb: "Overview › Alerts",
    title: "Alerts",
    description: "Problems with Servers, containers and Stacks, as they open and resolve.",
    tab_names: &[],
    tabs: &[by(&[("state", "open")], || demo_alerts(false)), by(&[("state", "all")], || demo_alerts(true))],
    web: "/#Alerts",
    live: "api:/alerts",
    hint: "Resolve here · Channels and Deliveries under Notifications",
};
