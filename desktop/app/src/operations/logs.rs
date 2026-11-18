//! Logs (mockup 51): how many lines came in by level over the chosen
//! range, and the latest 200 lines. Searching with LogQL and live tail stay
//! in the browser.

use serde_json::{json, Map, Value};

use super::catalog::{facts, first, tag_cell, Chart, Items, Request, Side, Spec, Tab};
use super::chart::{frames, range, Plot, Series};
use crate::rows::cell;
use crate::TableCell;

const SELECTOR: &str = "{level=~\".+\"}";

/// The latest lines: Core sends a logs frame as columns; each row becomes
/// one object, with its labels flattened in.
fn lines(v: Value) -> Vec<Value> {
    let (frames, _) = frames(&v, None);
    let Some(f) = frames.iter().find(|f| f["meta"]["type"] == "logs").or(frames.first()) else { return vec![] };
    let fields = f["fields"].as_array().cloned().unwrap_or_default();
    let n = fields.iter().map(|x| x["values"].as_array().map_or(0, Vec::len)).max().unwrap_or(0);
    (0..n)
        .map(|i| {
            let mut o = Map::new();
            for x in &fields {
                let name = x["name"].as_str().unwrap_or_default().to_ascii_lowercase();
                let val = x["values"][i].clone();
                match (name.as_str(), val) {
                    ("labels", Value::Object(l)) => {
                        for (k, lv) in l {
                            o.entry(format!("label:{k}")).or_insert(lv);
                        }
                    }
                    ("labels", Value::String(text)) => {
                        if let Ok(Value::Object(l)) = serde_json::from_str::<Value>(&text) {
                            for (k, lv) in l {
                                o.entry(format!("label:{k}")).or_insert(lv);
                            }
                        }
                    }
                    (_, val) => {
                        o.insert(name, val);
                    }
                }
            }
            o.insert("id".into(), json!(i));
            Value::Object(o)
        })
        .collect()
}

fn line(v: &Value) -> String {
    first(v, &["line", "body", "message", "msg"]).into_owned()
}

fn level(v: &Value) -> String {
    first(v, &["level", "detected_level", "label:level", "label:detected_level"]).to_ascii_lowercase()
}

fn service(v: &Value) -> String {
    first(v, &["label:service", "label:service_name", "label:app", "label:container", "label:job"]).into_owned()
}

/// A line's time as the clock shows it: epoch milliseconds, nanoseconds or
/// RFC 3339 text.
fn when(v: &Value) -> String {
    let t = &v[["time", "timestamp", "ts"].iter().find(|k| v.get(**k).is_some()).copied().unwrap_or("time")];
    // Epoch milliseconds (or nanoseconds), as a UTC clock like the rest of the app.
    let clock = |ms: f64| {
        let secs = (if ms > 1e15 { ms / 1e6 } else { ms } / 1000.0) as i64;
        let d = secs.rem_euclid(86_400);
        format!("{:02}:{:02}:{:02}", d / 3600, d / 60 % 60, d % 60)
    };
    match t {
        Value::Number(x) => x.as_f64().map(clock),
        Value::String(text) if text.len() >= 19 && text.as_bytes()[10] == b'T' => text.get(11..19).map(str::to_string),
        Value::String(text) => text.parse::<f64>().ok().map(clock),
        _ => None,
    }
    .unwrap_or_else(|| "—".into())
}

fn cells(v: &Value, _: i64) -> Vec<TableCell> {
    let lv = level(v);
    vec![cell(when(v), "", 0), if lv.is_empty() { cell("—", "", 0) } else { tag_cell(&lv, "") }, cell(service(v), "", 0), cell(line(v), "", 0)]
}

fn side(v: &Value, _: i64) -> Side {
    let mut labels: Vec<(String, String)> = v
        .as_object()
        .map(|o| {
            o.iter()
                .filter_map(|(k, x)| k.strip_prefix("label:").map(|k| (k.to_string(), x.as_str().map(str::to_string).unwrap_or_else(|| x.to_string()))))
                .collect()
        })
        .unwrap_or_default();
    labels.sort();
    let pairs: Vec<(&str, String)> = labels.iter().map(|(k, x)| (k.as_str(), x.clone())).collect();
    let mut side = facts(&when(v), &pairs, line(v));
    side.empty = "No labels.".into();
    side
}

fn body() -> Value {
    json!({"from": range().1, "to": "now", "queries": [{"refId": "A", "datasource": {"uid": "wmi-logs"}, "expr": SELECTOR, "maxLines": 200}]})
}

fn request(_: &Value) -> Option<Request> {
    let step = (range().3 / 80).max(10);
    let expr = format!("sum by (level) (count_over_time({SELECTOR} [{step}s]))");
    Some(Request::post(
        "/api/observe/query",
        json!({"from": range().1, "to": "now", "queries": [{"refId": "A", "datasource": {"uid": "wmi-logs"}, "expr": expr, "legendFormat": "{{level}}", "maxDataPoints": 80}]}),
    ))
}

/// Lines by level as stacked bars, errors red and warnings amber.
fn draw(resp: &Value, _: &Value) -> Plot {
    let (frames, error) = frames(resp, None);
    let mut series: Vec<Series> = super::chart::series_of(frames);
    for x in &mut series {
        let name = x.name.trim_start_matches("level=").to_ascii_lowercase();
        x.tone = match name.as_str() {
            "error" | "err" | "fatal" | "critical" | "crit" => 4,
            "warn" | "warning" => 2,
            "info" => 0,
            "debug" | "trace" => 5,
            _ => 1,
        };
        x.name = name;
    }
    Plot { title: "Lines by level".into(), series, bars: true, note: error, start: range().2.into(), end: "Now".into(), ..Default::default() }
}

pub static LOGS: Spec = Spec {
    slug: "logs",
    crumb: "Observe › Logs",
    title: "Logs",
    description: "Recent log lines and how many came in, by level.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/query",
        query: &[],
        items: Items::Raw(lines),
        admin: false,
        columns: &[("Time", 100.0), ("Level", 100.0), ("Service", 140.0), ("Line", 560.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No lines in this range, or none you may read.",
        body: Some(body),
        chart: Some(Chart { request, draw, side: false, ranged: true, demo: demo_chart }),
        demo: || {
            let rows = [
                ("2026-11-18T09:41:02Z", "error", "api", "upstream timed out after 30s (GET /orders)"),
                ("2026-11-18T09:41:01Z", "info", "web", "GET /health 200 2ms"),
                ("2026-11-18T09:40:58Z", "warn", "worker", "retrying job 4411 (attempt 2)"),
                ("2026-11-18T09:40:57Z", "info", "api", "POST /orders 201 48ms"),
            ];
            let col = |i: usize| rows.iter().map(|r| json!([r.0, r.1, r.2, r.3][i])).collect::<Vec<_>>();
            let labels: Vec<Value> = rows.iter().map(|r| json!({"service": r.2, "level": r.1, "host": "web-01"})).collect();
            Value::Array(lines(json!({"results": {"A": {"frames": [{"meta": {"type": "logs"}, "fields": [
                {"name": "Time", "type": "time", "values": col(0)}, {"name": "Line", "type": "string", "values": col(3)}, {"name": "labels", "type": "other", "values": labels}
            ]}]}}})))
        },
    }],
    web: "/#observe/logs",
    live: "",
    hint: "The latest 200 lines · Range: … changes the range · searching with LogQL and live tail stay in the browser",
};

/// The demo's chart: three levels over the range.
fn demo_chart() -> Value {
    let t: Vec<Value> = (0..40).map(|i| json!(1_763_400_000_000i64 + i * 540_000)).collect();
    let wave = |lo: f64, hi: f64, p: f64| (0..40).map(|i| json!((lo + (hi - lo) * (0.5 + 0.4 * ((i as f64) / 4.0 + p).sin())).round())).collect::<Vec<_>>();
    let frame = |l: &str, v: Vec<Value>| json!({"fields": [{"name": "Time", "type": "time", "values": t}, {"name": "Value", "type": "number", "config": {"displayNameFromDS": l}, "values": v}]});
    json!({"results": {"A": {"frames": [frame("info", wave(200.0, 500.0, 0.0)), frame("warn", wave(10.0, 60.0, 2.0)), frame("error", wave(0.0, 25.0, 4.0))]}}})
}
