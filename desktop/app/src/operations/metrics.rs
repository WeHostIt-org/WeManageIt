//! Metrics (mockup 50): every metric WeManageIt collects. Choosing one
//! draws it over the chosen range (counters as a rate); breakdowns by label
//! and cardinality stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, s, Chart, Items, Request, Side, Spec, Tab};
use super::chart::{frames, query, series_of, short, timeseries, Plot};
use crate::rows::cell;
use crate::TableCell;

/// Counters (names ending in _total, _count, _sum or _bucket) are drawn as
/// a rate, as the browser does.
fn counter(name: &str) -> bool {
    ["_total", "_count", "_sum", "_bucket"].iter().any(|e| name.ends_with(e))
}

fn expr(name: &str) -> String {
    if counter(name) {
        format!("sum(rate({name}[5m]))")
    } else {
        format!("sum({name})")
    }
}

fn names(v: Value) -> Vec<Value> {
    v.as_array().map(|a| a.iter().filter_map(Value::as_str).map(|n| json!({"id": n, "name": n})).collect()).unwrap_or_default()
}

fn cells(v: &Value, _: i64) -> Vec<TableCell> {
    let name = s(v, "name");
    vec![cell(name.as_ref(), "", 0), cell(if counter(&name) { "Counter (Rate)" } else { "Gauge" }, "", 0)]
}

fn side(v: &Value, _: i64) -> Side {
    let name = s(v, "name");
    let vals: Vec<f64> = series_of(frames(&v["chart"], None).0).iter().flat_map(|x| x.points.iter().filter_map(|p| p.1).collect::<Vec<_>>()).collect();
    let stat = |f: fn(f64, f64) -> f64| vals.iter().cloned().reduce(f).map(short).unwrap_or_default();
    let mut side = facts(
        &name,
        &[("Query", expr(&name)), ("Last", vals.last().map(|l| short(*l)).unwrap_or_default()), ("Highest", stat(f64::max)), ("Lowest", stat(f64::min))],
        "Breakdowns by label and cardinality are in the browser.".into(),
    );
    side.columns = vec![("", 100.0), ("", 300.0)];
    side
}

fn request(v: &Value) -> Option<Request> {
    let name = s(v, "name");
    (!name.is_empty()).then(|| Request::post("/api/observe/query", query("wmi-metrics", &expr(&name), &name)))
}

fn draw(resp: &Value, v: &Value) -> Plot {
    timeseries(resp, None, &expr(&s(v, "name")), if counter(&s(v, "name")) { " /s" } else { "" })
}

pub static METRICS: Spec = Spec {
    slug: "metrics",
    crumb: "Observe › Metrics",
    title: "Metrics",
    description: "Every metric WeManageIt collects.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/datasources/wmi-metrics/metadata",
        query: &[("what", "metrics")],
        items: Items::With(names),
        admin: false,
        columns: &[("Metric", 420.0), ("Kind", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No metrics yet, or none you may read.",
        body: None,
        chart: Some(Chart { request, draw, side: true, ranged: true, demo: || Value::Null }),
        demo: || {
            let t: Vec<Value> = (0..80).map(|i| json!(1_763_400_000_000i64 + i * 270_000)).collect();
            let v: Vec<Value> = (0..80).map(|i| json!(410.0 + 90.0 * ((i as f64) / 6.0).sin() + 20.0 * ((i as f64) * 1.3).sin())).collect();
            let mut list = names(json!([
                "container_cpu_usage_seconds_total",
                "container_memory_working_set_bytes",
                "http_requests_total",
                "node_load1",
                "node_filesystem_avail_bytes"
            ]));
            list[2]["chart"] = json!({"results": {"A": {"frames": [{"fields": [{"name": "Time", "type": "time", "values": t}, {"name": "Value", "type": "number", "config": {"displayNameFromDS": "http_requests_total"}, "values": v}]}]}}});
            list.swap(0, 2);
            Value::Array(list)
        },
    }],
    web: "/#observe/metrics",
    live: "",
    hint: "Choose a metric to draw it · counters are drawn as a rate · breakdowns and cardinality stay in the browser",
};
