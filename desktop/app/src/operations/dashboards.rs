//! Dashboards (mockup 48): your dashboards and the ones shared with you.
//! Choosing one lists its widgets and draws its first time-series widget
//! over the chosen range; the full grid and editing stay in the browser.

use serde_json::{json, Value};

use super::catalog::{joined, list, n, rows_of, s, time, Chart, Items, Request, Side, Spec, Tab};
use super::chart::{range, timeseries, Plot};
use crate::rows::{cell, title_case};
use crate::TableCell;

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    let widgets = if v["widgets"].is_array() { list(v, "widgets").len() as i64 } else { n(v, "widgets") };
    vec![
        cell(s(v, "name").into_owned(), s(v, "description").into_owned(), 0),
        cell(widgets.to_string(), "", 0),
        cell(joined(v, "tags"), "", 0),
        cell(title_case(&s(v, "access")), "", 0),
        cell(time(v, "updatedAt", now, "—"), "", 0),
    ]
}

/// A widget's kind: "obs.timeseries" is Time Series.
fn kind(w: &Value) -> String {
    let t = s(w, "type");
    match t.strip_prefix("obs.").unwrap_or(&t) {
        "timeseries" => "Time Series".into(),
        "bargauge" => "Bar Gauge".into(),
        "barchart" => "Bar Chart".into(),
        "piechart" => "Pie Chart".into(),
        "alertlist" => "Alert List".into(),
        other => title_case(other),
    }
}

/// The first time-series widget, which the side pane draws.
fn charted(v: &Value) -> Option<&Value> {
    list(v, "widgets").iter().find(|w| s(w, "type") == "obs.timeseries" && w["config"]["targets"].is_array())
}

fn side(v: &Value, _: i64) -> Side {
    let rows = if v["widgets"].is_array() {
        rows_of(v, "widgets", |w| {
            vec![cell(if s(w, "title").is_empty() { "Untitled".into() } else { s(w, "title").into_owned() }, "", 0), cell(kind(w), "", 0)]
        })
    } else {
        vec![]
    };
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Widget", 240.0), ("Kind", 140.0)],
        rows,
        empty: if v["widgets"].is_array() { "No widgets.".into() } else { "Loading its widgets…".into() },
        text: "The first time-series widget is drawn above over the chosen range; the full grid opens in the browser.".into(),
        buttons: vec![],
    }
}

fn request(v: &Value) -> Option<Request> {
    let w = charted(v)?;
    let body = json!({
        "from": range().1, "to": "now", "dashboard": s(v, "id"),
        "panels": [{"id": s(w, "id"), "queries": w["config"]["targets"], "maxDataPoints": 300}]
    });
    Some(Request::post("/api/observe/query", body))
}

fn draw(resp: &Value, v: &Value) -> Plot {
    match charted(v) {
        Some(w) => timeseries(resp, Some(&s(w, "id")), &s(w, "title"), ""),
        None => Plot { note: "This dashboard has no time-series widget.".into(), ..Default::default() },
    }
}

pub static DASHBOARDS: Spec = Spec {
    slug: "dashboards",
    crumb: "Observe › Dashboards",
    title: "Dashboards",
    description: "Your dashboards and the ones shared with you.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/dashboards",
        query: &[],
        items: Items::Auto,
        admin: false,
        columns: &[("Dashboard", 340.0), ("Widgets", 90.0), ("Tags", 140.0), ("Access", 90.0), ("Updated", 150.0)],
        cells,
        side,
        detail: Some("/api/dashboards/{id}"),
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No dashboards yet.",
        body: None,
        chart: Some(Chart { request, draw, side: true, ranged: true, demo: || Value::Null }),
        demo: || {
            let line = |k: f64| (0..60).map(|i| json!(40.0 + 25.0 * ((i as f64) / (5.0 * k)).sin() + 8.0 * ((i as f64) * 1.7).sin())).collect::<Vec<_>>();
            let t: Vec<Value> = (0..60).map(|i| json!(1_763_400_000_000i64 + i * 360_000)).collect();
            let frame = |name: &str, k: f64| json!({"fields": [{"name": "Time", "type": "time", "values": t}, {"name": "Value", "type": "number", "config": {"displayNameFromDS": name}, "values": line(k)}]});
            json!([
                {"id": "d1", "name": "Platform health", "description": "CPU, memory and errors across production", "tags": ["prod", "sre"], "access": "edit", "updatedAt": "2026-11-18T08:10:00Z",
                 "widgets": [{"id": "w1", "type": "obs.timeseries", "title": "CPU by server", "config": {"targets": []}}, {"id": "w2", "type": "obs.timeseries", "title": "Memory"},
                             {"id": "w3", "type": "obs.stat", "title": "Errors (5 min)"}, {"id": "w4", "type": "obs.alertlist", "title": "Recent alerts"}],
                 "chart": {"panels": {"w1": {"results": {"A": {"frames": [frame("web-01", 1.0), frame("web-02", 1.6), frame("db-01", 3.0)]}}}}}},
                {"id": "d2", "name": "Orders API", "tags": ["api"], "access": "view", "widgets": 8, "updatedAt": "2026-11-16T14:00:00Z"},
                {"id": "d3", "name": "Cost overview", "tags": ["finance"], "access": "admin", "widgets": 5, "updatedAt": "2026-10-30T10:00:00Z"}
            ])
        },
    }],
    web: "/#Dashboard",
    live: "api:/dashboards",
    hint:
        "Choose a dashboard for its widgets and first chart · Range: … in the header changes the range · the full grid, editing and sharing stay in the browser",
};
