//! Explore (mockup 49): the queries you ran before, drawn again over the
//! chosen range, and the data sources. Writing new queries, split view and
//! the inspector stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, list, s, tag_cell, time, Chart, Items, Request, Side, Spec, Tab};
use super::chart::{frames, range, series_of, short, timeseries, Plot};
use crate::rows::{cell, row, title_case};
use crate::TableCell;

/// A data source's name for people: wmi-metrics is Metrics.
fn source(uid: &str) -> String {
    match uid {
        "wmi-metrics" => "Metrics".into(),
        "wmi-logs" => "Logs".into(),
        "wmi-traces" => "Traces".into(),
        "wmi-profiles" => "Profiles".into(),
        "wmi-inventory" => "Inventory".into(),
        "" => "—".into(),
        other => other.into(),
    }
}

fn expr(v: &Value) -> String {
    list(v, "queries").iter().map(|q| s(q, "expr").into_owned()).find(|e| !e.is_empty()).unwrap_or_else(|| "(no expression)".into())
}

fn history_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let q = list(v, "queries").len();
    vec![
        cell(expr(v), if q > 1 { format!("and {} more", q - 1) } else { s(v, "comment").into_owned() }, 0),
        cell(source(&s(v, "datasource")), "", 0),
        cell(time(v, "at", now, "—"), "", 0),
        cell(if v["starred"].as_bool() == Some(true) { "★" } else { "" }, "", 0),
    ]
}

/// The series drawn, with their last and highest values.
fn history_side(v: &Value, now: i64) -> Side {
    let resp = &v["chart"];
    let rows = series_of(frames(resp, None).0)
        .iter()
        .take(20)
        .enumerate()
        .map(|(i, x)| {
            let vals: Vec<f64> = x.points.iter().filter_map(|p| p.1).collect();
            let last = vals.last().map(|l| short(*l)).unwrap_or_else(|| "—".into());
            let max = vals.iter().cloned().reduce(f64::max).map(short).unwrap_or_else(|| "—".into());
            row(&i.to_string(), vec![cell(x.name.as_str(), "", 0), cell(last, "", 0), cell(max, "", 0)])
        })
        .collect();
    Side {
        title: format!("{} · {}", source(&s(v, "datasource")), time(v, "at", now, "")),
        columns: vec![("Series", 220.0), ("Last", 80.0), ("Max", 80.0)],
        rows,
        empty: if resp.is_null() { "Running it again…".into() } else { "No series.".into() },
        text: "Drawn again over the chosen range. New queries are written in the browser.".into(),
        buttons: vec![],
    }
}

fn request(v: &Value) -> Option<Request> {
    let queries: Vec<Value> = list(v, "queries")
        .iter()
        .take(26)
        .map(|q| {
            let mut q = q.clone();
            q["maxDataPoints"] = json!(300);
            q
        })
        .collect();
    (!queries.is_empty()).then(|| Request::post("/api/observe/query", json!({"from": range().1, "to": "now", "queries": queries})))
}

fn draw(resp: &Value, v: &Value) -> Plot {
    timeseries(resp, None, &expr(v), "")
}

fn source_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let h = &v["health"];
    let health = if h.is_object() {
        if h["ok"].as_bool() == Some(true) {
            tag_cell("healthy", time(h, "at", now, ""))
        } else {
            tag_cell("failing", s(h, "error").into_owned())
        }
    } else {
        cell("—", "", 0)
    };
    vec![
        cell(s(v, "name").into_owned(), title_case(&s(v, "kind")), 0),
        cell(s(v, "queryLanguage").to_uppercase(), "", 0),
        cell(if v["isDefault"].as_bool() == Some(true) { "Yes" } else { "" }, "", 0),
        cell(if v["builtin"].as_bool() == Some(true) { "Built In" } else { "Added" }, "", 0),
        health,
    ]
}

fn source_side(v: &Value, _: i64) -> Side {
    let caps = v["capabilities"]
        .as_object()
        .map(|o| o.iter().filter(|(_, x)| x.as_bool() == Some(true)).map(|(k, _)| title_case(k)).collect::<Vec<_>>().join(", "))
        .unwrap_or_default();
    facts(
        &s(v, "name"),
        &[
            ("Kind", title_case(&s(v, "kind"))),
            ("Language", s(v, "queryLanguage").to_uppercase()),
            ("Can Read", caps),
            ("Problem", s(&v["health"], "error").into_owned()),
        ],
        "Addresses and credentials are not shown. Adding and editing sources is in the browser.".into(),
    )
}

pub static EXPLORE: Spec = Spec {
    slug: "explore",
    crumb: "Observe › Explore",
    title: "Explore",
    description: "The queries you ran before, drawn again, and the data sources.",
    tab_names: &["Query History", "Data Sources"],
    tabs: &[
        Tab {
            path: "/api/observe/history",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Query", 420.0), ("Source", 110.0), ("Ran", 150.0), ("Starred", 80.0)],
            cells: history_cells,
            side: history_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No queries yet. Queries you run in the browser's Explore show here.",
            body: None,
            chart: Some(Chart { request, draw, side: true, ranged: true, demo: || Value::Null }),
            demo: || {
                let t: Vec<Value> = (0..60).map(|i| json!(1_763_400_000_000i64 + i * 360_000)).collect();
                let wave =
                    |lo: f64, hi: f64, k: f64| (0..60).map(|i| json!(lo + (hi - lo) * (0.5 + 0.35 * ((i as f64) / (4.0 * k)).sin()))).collect::<Vec<_>>();
                let frame = |name: &str, v: Vec<Value>| json!({"fields": [{"name": "Time", "type": "time", "values": t}, {"name": "Value", "type": "number", "config": {"displayNameFromDS": name}, "values": v}]});
                json!([
                    {"id": 3, "datasource": "wmi-metrics", "queries": [{"refId": "A", "expr": "sum(rate(http_requests_total{job=\"api\"}[5m])) by (code)", "legendFormat": "{{code}}"}], "at": "2026-11-18T09:12:00Z", "starred": true,
                     "chart": {"results": {"A": {"frames": [frame("200", wave(120.0, 260.0, 1.0)), frame("500", wave(2.0, 14.0, 0.7))]}}}},
                    {"id": 2, "datasource": "wmi-logs", "queries": [{"refId": "A", "expr": "sum by (level)(count_over_time({app=\"web\"}[1m]))"}], "at": "2026-11-18T08:40:00Z"},
                    {"id": 1, "datasource": "wmi-metrics", "queries": [{"refId": "A", "expr": "node_load1"}], "at": "2026-11-17T16:00:00Z"}
                ])
            },
        },
        Tab {
            path: "/api/observe/datasources",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Source", 260.0), ("Language", 110.0), ("Default", 90.0), ("Origin", 110.0), ("Health", 200.0)],
            cells: source_cells,
            side: source_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No data sources.",
            body: None,
            chart: None,
            demo: || {
                json!([
                    {"uid": "wmi-metrics", "name": "Metrics", "kind": "prometheus", "queryLanguage": "promql", "isDefault": true, "builtin": true, "health": {"ok": true, "at": "2026-11-18T09:00:00Z"}, "capabilities": {"metrics": true, "alerting": true}},
                    {"uid": "wmi-logs", "name": "Logs", "kind": "loki", "queryLanguage": "logql", "builtin": true, "health": {"ok": true, "at": "2026-11-18T09:00:00Z"}, "capabilities": {"logs": true}},
                    {"uid": "ext", "name": "Old Prometheus", "kind": "prometheus", "queryLanguage": "promql", "url": "https://u:p@prom", "health": {"ok": false, "error": "connection refused"}}
                ])
            },
        },
    ],
    web: "/#observe/explore",
    live: "api:/observe/history",
    hint: "Choose a query to draw it again · Range: … changes the range · writing queries, split view and the inspector stay in the browser",
};
