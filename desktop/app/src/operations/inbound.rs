//! Inbound Integrations (Incidents, administrators): endpoints other tools
//! post events to (Events v2, Alertmanager, Grafana or generic), with how
//! many arrived and the last error. Turn On and Turn Off switch one. Only
//! the token's last four characters are ever shown; adding one and
//! rotating its token (shown once) stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use super::incidentrules::severity;
use crate::rows::{cell, or_dash};
use crate::TableCell;

fn yes(v: &Value, key: &str) -> bool {
    v[key].as_bool() == Some(true)
}

fn format(f: &str) -> String {
    match f {
        "events_v2" => "Events v2".into(),
        "alertmanager" => "Alertmanager".into(),
        "grafana" => "Grafana".into(),
        _ => "Generic".into(),
    }
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    let mut state = tag_cell(
        if !yes(v, "enabled") {
            "Off"
        } else if s(v, "lastError").is_empty() {
            "On"
        } else {
            "Error"
        },
        s(v, "lastError").into_owned(),
    );
    state.tone = if !yes(v, "enabled") {
        0
    } else if s(v, "lastError").is_empty() {
        1
    } else {
        3
    };
    vec![
        cell(s(v, "name").into_owned(), "", 0),
        cell(format(&s(v, "format")), "", 0),
        cell(format!("…{}", s(v, "tokenHint")), "", 0),
        cell(n(v, "eventsTotal").to_string(), "", 0),
        cell(time(v, "lastEventAt", now, "Never"), "", 0),
        state,
    ]
}

fn side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Format", format(&s(v, "format"))),
            ("Endpoint", s(v, "endpoint").into_owned()),
            ("Token", format!("Ends in {}", s(v, "tokenHint"))),
            ("Default Severity", severity(n(v, "defaultSeverity"))),
            ("Events", n(v, "eventsTotal").to_string()),
            ("Last Event", time(v, "lastEventAt", now, "Never")),
            ("Last Error", or_dash(&s(v, "lastError")).to_string()),
        ],
        "Senders post to the endpoint with the header Authorization: Token <token>. Rotating the token shows the new one once, in the browser.".into(),
    );
    side.buttons = vec![if yes(v, "enabled") { "in-off" } else { "in-on" }];
    side
}

/// Only `enabled` changes; the rest of the integration goes back as Core
/// holds it (record.rs).
fn switch(_: &Value, on: bool) -> Option<Value> {
    Some(json!({"enabled": on}))
}

const ACTS: &[Act] = &[
    Act {
        id: "in-on",
        label: "Turn On",
        primary: true,
        method: "MERGE /api/incident-integrations id,name,format,enabled,defaultSeverity,assetId,escalationPolicyId,version",
        path: |v| if yes(v, "enabled") { None } else { with_id("/api/incident-integrations/{}", v, "id") },
        body: |v| switch(v, true),
        confirm: None,
        done: "Integration turned on.",
    },
    Act {
        id: "in-off",
        label: "Turn Off…",
        primary: false,
        method: "MERGE /api/incident-integrations id,name,format,enabled,defaultSeverity,assetId,escalationPolicyId,version",
        path: |v| if yes(v, "enabled") { with_id("/api/incident-integrations/{}", v, "id") } else { None },
        body: |v| switch(v, false),
        confirm: Some("Turn this integration off? Events posted to it are refused until it is on again."),
        done: "Integration turned off.",
    },
];

thread_local! {
    /// The new integration's name and format.
    static NEW: std::cell::RefCell<(String, usize, usize)> = const { std::cell::RefCell::new((String::new(), 0, 0)) };
}

const FORMATS: [(&str, &str); 4] =
    [("alertmanager", "Alertmanager"), ("grafana", "Grafana"), ("events_v2", "Events v2 (PagerDuty-shaped)"), ("generic", "Generic")];

/// The page as the web's: each integration on a line, then the add form.
pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{one, row, sec, t, Cx};
    let now = super::now();
    let mut list = sec("in-list", 7, "Integrations");
    let mut rows: Vec<_> = p
        .items
        .iter()
        .map(|v| {
            let last = s(v, "lastEventAt");
            let mut cells = vec![
                t(s(v, "name").into_owned()).bold(),
                t(s(v, "format").into_owned()).tone(5),
                t(format!("token …{}", s(v, "tokenHint"))).tone(9),
                t(format!(
                    "· {} events{}",
                    n(v, "eventsTotal"),
                    if last.is_empty() { String::new() } else { format!(", last {}", crate::infra::ago(&last, now)) }
                ))
                .tone(9),
            ];
            if !s(v, "lastError").is_empty() {
                cells.push(t(s(v, "lastError").into_owned()).tone(3));
            }
            let mut r = row(cells);
            r.kind = 27;
            r
        })
        .collect();
    if rows.is_empty() {
        let mut r = row(vec![t("No integrations")]);
        r.kind = 27;
        rows.push(r);
    }
    let (name, format, _) = NEW.with(|x| x.borrow().clone());
    // The boxes come after the lines; typing and choosing count from them.
    NEW.with(|x| x.borrow_mut().2 = rows.len());
    let mut a = row(vec![t("").sub("Name").sub2(name)]);
    a.kind = 1;
    let mut b = row(vec![t("")]);
    b.kind = 2;
    b.options = super::model(FORMATS.iter().map(|f| slint::SharedString::from(f.1)).collect());
    b.pick = format as i32;
    rows.push(a);
    rows.push(b);
    list.rows = super::model(rows);
    list.buttons = super::model(vec![crate::kube::act("in-add", "Add", false)]);
    crate::panels::show(st, "inbound", "Events from Alertmanager, Grafana and other systems", vec![], vec![one(list)]);
}

/// Add: the endpoint and its token, shown once.
pub fn panel_act(app: &crate::App, id: &str) {
    if id != "in-add" {
        return;
    }
    let (name, format, _) = NEW.with(|x| x.borrow().clone());
    if name.trim().is_empty() {
        app.summary("Write a name first.");
        return;
    }
    let Some(client) = app.client() else { return };
    let origin = client.base_url().trim_end_matches('/').to_string();
    app.summary("Working…");
    app.rt.spawn(async move {
        let res = client.call("POST", "/api/incident-integrations", &[], Some(json!({"name": name.trim(), "format": FORMATS[format].0}))).await;
        crate::on_ui(move |app, _| {
            match res {
                Ok(v) => {
                    NEW.with(|x| x.borrow_mut().0.clear());
                    let endpoint = s(&v, "endpoint");
                    let at = if endpoint.starts_with('/') { format!("{origin}{endpoint}") } else { endpoint.into_owned() };
                    match v["token"].as_str() {
                        Some(token) => {
                            app.summary("Integration added. Copy the token now; it is not shown again.");
                            app.reveal_secret(
                                "Copy the Token Now",
                                &format!("Send events to {at} with the header Authorization: Token <this token>. The token is not shown again."),
                                token.to_string(),
                            );
                        }
                        None => app.summary("Integration added."),
                    }
                }
                Err(e) => app.summary(format!("Not done: {}", crate::pages::explain(&e))),
            }
            app.load();
        });
    });
}

pub fn panel_pick(id: &str, i: i32) {
    NEW.with(|x| {
        let mut x = x.borrow_mut();
        if id == format!("row-{}", x.2 + 1) {
            x.1 = i.clamp(0, 3) as usize;
        }
    });
}

pub fn panel_edit(row: i32, text: &str) {
    NEW.with(|x| {
        let mut x = x.borrow_mut();
        if row as usize == x.2 {
            x.0 = text.to_string();
        }
    });
}

pub static INBOUND: Spec = Spec {
    slug: "inbound",
    crumb: "Incidents › Inbound Integrations",
    title: "Inbound Integrations",
    description: "Endpoints other tools post events to, to open and resolve incidents.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/incident-integrations",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("Integration", 200.0), ("Format", 120.0), ("Token", 80.0), ("Events", 80.0), ("Last Event", 130.0), ("State", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &["in-on", "in-off"],
        acts: ACTS,
        empty: "No inbound integrations. Add one in the browser.",
        body: None,
        chart: None,
        demo: || {
            // The web harness's integrations.
            let ago = |x: i64| super::oncall::stamp(super::now() - x);
            json!([
                {"id": "i1", "name": "Prometheus", "format": "alertmanager", "tokenHint": "3f9a", "enabled": true, "defaultSeverity": 2, "eventsTotal": 128, "lastEventAt": ago(1800), "lastError": "", "endpoint": "/api/incident-integrations/ii1/events", "version": 2},
                {"id": "i2", "name": "Grafana Cloud", "format": "grafana", "tokenHint": "b71c", "enabled": true, "defaultSeverity": 3, "eventsTotal": 4, "lastEventAt": ago(86400 * 2), "lastError": "Unknown alert state \"pending\"", "endpoint": "/api/incident-integrations/ii2/events", "version": 1}
            ])
        },
    }],
    web: "/#Inbound%20integrations",
    live: "api:/incident-integrations",
    hint: "Administrators only · only a token's last four characters are shown · adding integrations and rotating tokens stay in the browser",
};
