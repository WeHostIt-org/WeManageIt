//! Notifications Overview and Event Types drawn as the web's: the figures,
//! Needs Attention and Recent Events; Event Types is still Coming Soon on
//! the web, so here too.

use serde_json::{json, Value};

use super::catalog::{list, n, s};

/// The overview's other answer: unsent deliveries, for administrators.
pub async fn extra(client: &wemanageit::Client, admin: bool) -> Value {
    let deliveries = if admin { client.call("GET", "/api/alert-deliveries", &[("state", "unsent")], None).await.unwrap_or(Value::Null) } else { Value::Null };
    json!({"admin": admin, "deliveries": deliveries})
}

/// The web harness's unsent deliveries, for the demo.
pub fn demo_extra() -> Value {
    json!({"admin": true, "deliveries": {"pending": 1, "failed": 1, "exhausted": 1, "deliveries": [
        {"alerter": "Team webhook", "alerterId": "al3", "state": "failed"},
        {"alerter": "Team webhook", "alerterId": "al3", "state": "exhausted"},
        {"alerter": "Phone push", "alerterId": "al2", "state": "pending"}
    ]}})
}

/// The web harness's overview, for the demo.
pub fn demo_overview() -> Value {
    let at = |secs: i64| crate::operations::oncall::stamp(super::now() - secs);
    let ev = |id: i64, source: &str, severity: &str, action: &str, title: &str, secs: i64| json!({"id": id, "source": source, "severity": severity, "action": action, "title": title, "receivedAt": at(secs)});
    json!([{"events24h": 47, "bySeverity": {"critical": 4, "warning": 9, "info": 34}, "sources": 3, "eventTypes": 11, "recent": [
        ev(5108, "Alerts", "critical", "open", "media-02 is offline", 1260),
        ev(5107, "Alerts", "warning", "open", "CPU 83% on nas-01", 600),
        ev(5106, "GitHub", "info", "event", "kyle pushed 3 commits to media-stack/main", 2400),
        ev(5105, "Alerts", "critical", "resolve", "jellyfin stopped", 6600),
        ev(5104, "Alerts", "critical", "open", "jellyfin stopped", 7200),
        ev(5103, "Grafana", "warning", "open", "High request latency on proxy", 9000)
    ]}])
}

/// The web's eventStatus: Resolved, or the severity, with its tone.
fn event_status(e: &Value) -> (String, i32) {
    if s(e, "action") == "resolve" {
        return ("Resolved".into(), 1);
    }
    let sev = s(e, "severity");
    let tone = match sev.as_ref() {
        "critical" => 3,
        "warning" => 2,
        _ => 4,
    };
    (crate::rows::title_case(&sev), tone)
}

pub fn draw_overview(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{one, row, sec, t, table, Cx};
    let now = super::now();
    let o = p.items.first().cloned().unwrap_or(Value::Null);
    let extra = p.chart.clone().unwrap_or(Value::Null);
    let admin = extra["admin"].as_bool() == Some(true);
    let d = &extra["deliveries"];
    let known = d.is_object();
    let meta = if o.is_object() {
        let sources = n(&o, "sources");
        format!("Events from {sources} {}, of {} event types.", if sources == 1 { "source" } else { "sources" }, n(&o, "eventTypes"))
    } else {
        "Loading…".into()
    };
    let stat = |label: &str, value: String, detail: &str| crate::Stat { label: label.into(), value: value.into(), detail: detail.into(), tone: 0 };
    let unknown = |v: &Value, k: &str| if v.is_object() { n(v, k).to_string() } else { "Unknown".into() };
    let mut stats = vec![
        stat("Events, 24 h", unknown(&o, "events24h"), ""),
        stat("Critical", if o.is_object() { n(&o["bySeverity"], "critical").to_string() } else { "Unknown".into() }, ""),
        stat("Warning", if o.is_object() { n(&o["bySeverity"], "warning").to_string() } else { "Unknown".into() }, ""),
    ];
    if admin {
        stats.push(stat("Retrying", unknown(d, "failed"), "deliveries"));
        stats.push(stat("Given Up", unknown(d, "exhausted"), "need a retry"));
    }
    let mut strip = sec("no-strip", 6, "");
    strip.stats = super::model(stats);
    let mut bands = vec![one(strip)];
    // The Channels with deliveries retrying or given up, in order.
    let mut failing: Vec<(String, String)> = vec![];
    for x in list(d, "deliveries") {
        let state = s(x, "state");
        let id = s(x, "alerterId").into_owned();
        if (state == "failed" || state == "exhausted") && !failing.iter().any(|f| f.0 == id) {
            failing.push((id, s(x, "alerter").into_owned()));
        }
    }
    let exhausted = n(d, "exhausted");
    let mut attention = sec("no-attention", 2, "Needs Attention");
    if known {
        attention.meta = (failing.len() as i64 + i64::from(exhausted > 0)).to_string().into();
    }
    let line = |text: String, tone: i32, button: &str| {
        let mut r = row(vec![t(text).tone(tone)]);
        r.kind = 34;
        if !button.is_empty() {
            r.options = crate::kube::strings(&[button.to_string()]);
        }
        r
    };
    let mut rows = vec![];
    if !known {
        rows.push(line("Loading…".into(), 4, ""));
    } else if failing.is_empty() && exhausted == 0 {
        rows.push(line("Every Channel is delivering".into(), 1, ""));
    } else {
        if exhausted > 0 {
            rows.push(line(format!("{exhausted} {}", if exhausted == 1 { "delivery given up" } else { "deliveries given up" }), 3, "Open Deliveries"));
        }
        for (_, name) in &failing {
            rows.push(line(format!("Channel {name} is failing"), 2, "Open Channels"));
        }
    }
    attention.rows = super::model(rows);
    let recent = list(&o, "recent");
    let events = if recent.is_empty() {
        let mut e = sec("no-recent", 2, "Recent Events");
        let mut r = row(vec![t(if o.is_object() { "No events yet. Alerts appear here as they open and resolve." } else { "Loading…" })]);
        r.kind = 23;
        e.rows = super::model(vec![r]);
        e
    } else {
        let rows = recent
            .iter()
            .map(|e| {
                let (word, tone) = event_status(e);
                let mut c = t("");
                c.lines = super::model(vec![crate::KLine { text: word.into(), sub: s(e, "title").as_ref().into(), tone, kind: 9, ..Default::default() }]);
                let when = crate::infra::ago(&s(e, "receivedAt"), now);
                row(vec![t(when), c, t(s(e, "source").into_owned())])
            })
            .collect();
        table(sec("no-recent", 0, "Recent Events"), &["Time", "Event", "Source"], &[0.2, 0.65, 0.15], rows)
    };
    if admin {
        bands.push(crate::KBand { a: attention, b: events, pair: true, wa: 0.4, ..Default::default() });
    } else {
        bands.push(one(events));
    }
    crate::panels::show(st, "notify-overview", &meta, vec![], bands);
}

/// Event Types: the web's Coming Soon page.
pub fn draw_types(st: &crate::AppState, _p: &super::catalog::Page) {
    use crate::kube::{one, sec};
    let mut soon = sec("et-soon", 14, "Coming Soon");
    soon.foot = true;
    soon.note = "This part of Notifications is still being built. Alerts keep being delivered through Channels and their direct rules as before.".into();
    crate::panels::show(st, "event-types", "The kinds of event each source sends, with their fields and default severity.", vec![], vec![one(soon)]);
}

/// Open Deliveries or Open Channels.
pub fn act(app: &std::rc::Rc<crate::App>, sid: &str, id: &str, row: i32) {
    if sid != "no-attention" || id != "button" {
        return;
    }
    let first_is_exhausted = app
        .with_ops(|o| if let super::Ops::Catalog(p) = o { p.chart.as_ref().map(|c| n(&c["deliveries"], "exhausted") > 0) } else { None })
        .flatten()
        .unwrap_or(false);
    app.open_hash(if row == 0 && first_is_exhausted { "Deliveries" } else { "Channels" });
}

/// The overview as one item, for the panels.
pub fn whole(v: Value) -> Vec<Value> {
    vec![v]
}
