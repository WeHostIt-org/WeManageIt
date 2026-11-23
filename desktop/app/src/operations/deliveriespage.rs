//! Deliveries as the web's: every message sent through a Channel by state,
//! with the counts, how retries back off, and Retry Now.

use serde_json::{json, Value};

use super::catalog::{list, n, s, Items, Side, Spec, Tab};
use crate::TableCell;

/// The choices, as the web's select: (state asked for, label).
const STATES: [(&str, &str); 5] = [("unsent", "Not sent yet"), ("pending", "Waiting"), ("failed", "Retrying"), ("exhausted", "Given up"), ("sent", "Sent")];

fn demo_all() -> Vec<Value> {
    let ago = |x: i64| super::oncall::stamp(super::now() - x);
    let ahead = |x: i64| super::oncall::stamp(super::now() + x);
    vec![
        json!({"id": 911, "alertId": 300, "alertTitle": "CPU 83% on nas-01", "level": "warning", "alerter": "Team webhook", "alerterId": "al3", "event": "open", "state": "failed", "attempts": 3, "maxAttempts": 8, "nextAttempt": ahead(240), "lastError": "POST https://hooks.lan/wmi: 503 Service Unavailable", "createdAt": ago(600), "sentAt": null}),
        json!({"id": 905, "alertId": 296, "alertTitle": "Backup of App databases failed", "level": "critical", "alerter": "Team webhook", "alerterId": "al3", "event": "open", "state": "exhausted", "attempts": 8, "maxAttempts": 8, "nextAttempt": null, "lastError": "dial tcp 10.0.0.40:443: i/o timeout", "createdAt": ago(9 * 3600), "sentAt": null}),
        json!({"id": 912, "alertId": 301, "alertTitle": "media-02 is offline", "level": "critical", "alerter": "Phone push", "alerterId": "al2", "event": "open", "state": "pending", "attempts": 0, "maxAttempts": 8, "nextAttempt": ahead(20), "lastError": "", "createdAt": ago(30), "sentAt": null}),
        json!({"id": 910, "alertId": 301, "alertTitle": "media-02 is offline", "level": "critical", "alerter": "Ops email", "alerterId": "al1", "event": "open", "state": "sent", "attempts": 1, "maxAttempts": 8, "nextAttempt": null, "lastError": "", "createdAt": ago(1260), "sentAt": ago(1250)}),
        json!({"id": 902, "alertId": 297, "alertTitle": "jellyfin stopped", "level": "critical", "alerter": "Ops email", "alerterId": "al1", "event": "resolve", "state": "sent", "attempts": 1, "maxAttempts": 8, "nextAttempt": null, "lastError": "", "createdAt": ago(6600), "sentAt": ago(6590)}),
    ]
}

/// The web harness's answer for a state, for the demo.
fn demo_for(state: &str) -> Value {
    let all = demo_all();
    let shown: Vec<Value> = all.iter().filter(|d| if state == "unsent" { s(d, "state") != "sent" } else { s(d, "state") == state }).cloned().collect();
    let count = |x: &str| all.iter().filter(|d| s(d, "state") == x).count();
    json!([{"pending": count("pending"), "failed": count("failed"), "exhausted": count("exhausted"), "deliveries": shown}])
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{one, row, sec, t, table, Cx};
    let v = p.items.first().cloned().unwrap_or(Value::Null);
    let mut bands = vec![];
    let mut choose = row(vec![t("")]);
    choose.kind = 2;
    choose.options = crate::kube::strings(&STATES.iter().map(|x| x.1.to_string()).collect::<Vec<_>>());
    choose.pick = p.tab.clamp(0, STATES.len() as i32 - 1);
    let mut controls = vec![choose];
    if v.is_object() {
        let mut count = row(vec![t(format!("{} waiting · {} retrying · {} given up", n(&v, "pending"), n(&v, "failed"), n(&v, "exhausted")))]);
        count.kind = 6;
        controls.push(count);
    }
    bands.push(one(crate::panels::filters("dl-show", controls, &[150.0, 400.0])));
    let ds = list(&v, "deliveries");
    let most = ds.first().map(|d| n(d, "maxAttempts")).filter(|m| *m > 0).unwrap_or(8);
    // Muted words, as the web's.
    let mut note = sec("dl-note", 32, "");
    note.rows = super::model(vec![row(vec![t(format!(
        "A failed delivery is retried after 30 seconds, then twice as long each time up to an hour, at most {most} times; then it gives up until you retry it."
    ))])]);
    bands.push(one(note));
    if v.is_object() && ds.is_empty() {
        let mut e = sec("dl-empty", 14, "Nothing here");
        e.note = "No deliveries in this state.".into();
        bands.push(one(e));
    } else {
        let rows = ds
            .iter()
            .map(|d| {
                let title = format!("{}{}", if s(d, "event") == "resolve" { "Resolved: " } else { "" }, s(d, "alertTitle"));
                let state = s(d, "state");
                let mut badge = t(state.as_ref()).tone(match state.as_ref() {
                    "sent" => 11,
                    "failed" => 12,
                    "exhausted" => 13,
                    _ => 14,
                });
                let next = s(d, "nextAttempt");
                let sent = s(d, "sentAt");
                if !next.is_empty() {
                    badge = badge.sub(format!("next {}", super::incoverview::us_long(&next)));
                } else if !sent.is_empty() {
                    badge = badge.sub(super::incoverview::us_long(&sent));
                }
                let retry = if matches!(state.as_ref(), "failed" | "exhausted") { t("Retry Now").link() } else { t("") };
                row(vec![
                    t(title).bold().sub(s(d, "lastError").into_owned()),
                    t(s(d, "alerter").into_owned()),
                    badge,
                    t(format!("{} of {}", n(d, "attempts"), n(d, "maxAttempts"))),
                    retry,
                ])
            })
            .collect();
        bands.push(one(table(sec("dl-list", 0, ""), &["ALERT", "CHANNEL", "STATE", "ATTEMPTS", ""], &[0.38, 0.15, 0.24, 0.13, 0.1], rows)));
    }
    crate::panels::show(st, "deliveries", DELIVERIES.description, vec![], bands);
}

/// Retry Now on a row.
pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32) {
    if sid != "dl-list" || id != "link" {
        return;
    }
    let items = app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(p.items.clone()) } else { None }).flatten().unwrap_or_default();
    let Some(d) = items.first().map(|v| list(v, "deliveries").to_vec()).and_then(|ds| ds.get(row.max(0) as usize).cloned()) else { return };
    app.request("POST", wemanageit::path("/api/alert-deliveries/{id}/retry", &[("id", &n(&d, "id").to_string())]), None, "Retrying now.");
}

/// The choice of state.
pub fn panel_pick(app: &crate::App, sid: &str, i: i32) {
    if sid == "dl-show" {
        if let Some(ui) = app.ui.upgrade() {
            slint::ComponentHandle::global::<crate::AppState>(&ui).set_list_tab(i);
        }
        app.ops_tab(i);
    }
}

fn cells(_v: &Value, _now: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _now: i64) -> Side {
    Side::default()
}

const fn by(query: &'static [(&'static str, &'static str)], demo: fn() -> Value) -> Tab {
    Tab {
        path: "/api/alert-deliveries",
        query,
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Alert", 300.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No deliveries in this state.",
        body: None,
        chart: None,
        demo,
    }
}

pub static DELIVERIES: Spec = Spec {
    slug: "deliveries",
    crumb: "Notifications › Deliveries",
    title: "Deliveries",
    description: "Every message sent through a Channel, waiting, retrying or given up on, with its attempts.",
    tab_names: &[],
    tabs: &[
        by(&[("state", "unsent")], || demo_for("unsent")),
        by(&[("state", "pending")], || demo_for("pending")),
        by(&[("state", "failed")], || demo_for("failed")),
        by(&[("state", "exhausted")], || demo_for("exhausted")),
        by(&[("state", "sent")], || demo_for("sent")),
    ],
    web: "/#Deliveries",
    live: "api:/alert-deliveries",
    hint: "Administrators only · Retry Now sends a retrying or given-up message again",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_demo_counts_as_the_web() {
        let v = &demo_for("unsent")[0];
        assert_eq!((n(v, "pending"), n(v, "failed"), n(v, "exhausted")), (1, 1, 1));
        assert_eq!(list(v, "deliveries").len(), 3);
        assert_eq!(list(&demo_for("sent")[0], "deliveries").len(), 2);
    }
}
