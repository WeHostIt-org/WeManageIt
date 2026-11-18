//! Traces (mockup 52): requests, errors and latency by service, from the
//! service map over the chosen range, and whom each service calls. Trace
//! search and each trace's waterfall stay in the browser.

use std::collections::BTreeMap;

use serde_json::{json, Value};

use super::catalog::{list, n, rows_of, s, Items, Side, Spec, Tab};
use super::chart::{frames, range, short};
use crate::rows::cell;
use crate::TableCell;

/// A frame's column by name, case-insensitive.
fn column<'a>(frame: &'a Value, name: &str) -> &'a [Value] {
    frame["fields"]
        .as_array()
        .and_then(|f| f.iter().find(|x| x["name"].as_str().is_some_and(|n| n.eq_ignore_ascii_case(name))))
        .and_then(|x| x["values"].as_array())
        .map(Vec::as_slice)
        .unwrap_or(&[])
}

fn num(v: Option<&Value>) -> f64 {
    v.and_then(|x| x.as_f64().or_else(|| x.as_str().and_then(|t| t.parse().ok()))).unwrap_or(0.0)
}

/// One row per service, as the browser reads the map: requests and errors
/// summed over the calls into it and the slowest p95, or from the nodes
/// when there are no calls.
fn services(v: Value) -> Vec<Value> {
    let (frames, _) = frames(&v, None);
    let edges = frames.iter().find(|f| f["name"] == "edges" || f["meta"]["type"] == "node-graph-edges");
    let nodes = frames.iter().find(|f| f["name"] == "nodes" || f["meta"]["type"] == "node-graph-nodes");
    let mut out: BTreeMap<String, (f64, f64, Option<f64>, Vec<Value>)> = BTreeMap::new();
    if let Some(e) = edges {
        let (src, dst, reqs, errs, p95) =
            (column(e, "source"), column(e, "target"), column(e, "mainstat"), column(e, "secondarystat"), column(e, "detail__p95_ms"));
        for (i, t) in dst.iter().enumerate() {
            let t = t.as_str().map(str::to_string).unwrap_or_else(|| t.to_string());
            let r = out.entry(t.clone()).or_default();
            r.0 += num(reqs.get(i));
            r.1 += num(errs.get(i));
            if let Some(p) = p95.get(i).and_then(Value::as_f64) {
                r.2 = Some(r.2.unwrap_or(0.0).max(p));
            }
            if let Some(from) = src.get(i).and_then(Value::as_str) {
                out.entry(from.to_string()).or_default().3.push(json!({"service": t, "requests": num(reqs.get(i)), "errors": num(errs.get(i))}));
            }
        }
    } else if let Some(nd) = nodes {
        let (ids, main, rate) = (column(nd, "id"), column(nd, "mainstat"), column(nd, "arc__errors"));
        for (i, id) in ids.iter().enumerate() {
            let reqs = num(main.get(i));
            out.insert(id.as_str().unwrap_or_default().to_string(), (reqs, (reqs * num(rate.get(i))).round(), None, vec![]));
        }
    }
    let mut rows: Vec<Value> =
        out.into_iter().map(|(name, (r, e, p, calls))| json!({"id": name, "name": name, "requests": r, "errors": e, "p95": p, "calls": calls})).collect();
    rows.sort_by(|a, b| num(b.get("requests")).total_cmp(&num(a.get("requests"))));
    rows
}

fn rate(v: &Value) -> f64 {
    let r = num(v.get("requests"));
    if r > 0.0 {
        num(v.get("errors")) / r
    } else {
        0.0
    }
}

fn cells(v: &Value, _: i64) -> Vec<TableCell> {
    let e = rate(v);
    let tone = if e >= 0.05 {
        3
    } else if e >= 0.01 {
        2
    } else {
        1
    };
    vec![
        cell(s(v, "name").into_owned(), "", 0),
        cell(short(num(v.get("requests"))), "", 0),
        cell(format!("{:.1}%", e * 100.0), format!("{} errors", short(num(v.get("errors")))), tone),
        cell(v["p95"].as_f64().map(|p| format!("{p:.0} ms")).unwrap_or_else(|| "—".into()), "", 0),
    ]
}

fn side(v: &Value, _: i64) -> Side {
    let rows = rows_of(v, "calls", |c| {
        let r = num(c.get("requests"));
        vec![
            cell(s(c, "service").into_owned(), "", 0),
            cell(short(r), "", 0),
            cell(if r > 0.0 { format!("{:.1}%", num(c.get("errors")) / r * 100.0) } else { "—".into() }, "", 0),
        ]
    });
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Calls", 200.0), ("Requests", 100.0), ("Errors", 90.0)],
        rows,
        empty: if list(v, "calls").is_empty() && n(v, "requests") == 0 { "No calls in this range.".into() } else { "It calls no other service.".into() },
        text: "Requests and errors over the chosen range, from the service map. Trace search and the waterfall are in the browser.".into(),
        buttons: vec![],
    }
}

fn body() -> Value {
    json!({"from": range().1, "to": "now", "queries": [{"refId": "A", "datasource": {"uid": "wmi-traces"}, "queryType": "serviceMap"}]})
}

pub static TRACES: Spec = Spec {
    slug: "traces",
    crumb: "Observe › Traces",
    title: "Traces",
    description: "Requests, errors and latency by service.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/query",
        query: &[],
        items: Items::Raw(services),
        admin: false,
        columns: &[("Service", 300.0), ("Requests", 130.0), ("Errors", 160.0), ("Slowest p95", 140.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No traces in this range, or none you may read.",
        body: Some(body),
        chart: None,
        demo: || {
            let col = |name: &str, v: Value| json!({"name": name, "values": v});
            Value::Array(services(json!({"results": {"A": {"frames": [{"name": "edges", "fields": [
                col("source", json!(["web", "api", "api", "web"])), col("target", json!(["api", "postgres", "payments", "cdn"])),
                col("mainStat", json!([412, 1100, 38, 930])), col("secondaryStat", json!([5, 0, 2, 1])), col("detail__p95_ms", json!([84, 3, 410, 12]))
            ]}]}}})))
        },
    }],
    web: "/#observe/traces",
    live: "api:/observe/storage",
    hint: "From the service map · Range: … changes the range · trace search and each trace's waterfall stay in the browser",
};
