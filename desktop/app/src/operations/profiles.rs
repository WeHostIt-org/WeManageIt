//! Profiles (mockup 53): the profile types collected, and each one's total
//! over the chosen range. The flame graph, top functions and comparisons
//! stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, first, s, Chart, Items, Request, Side, Spec, Tab};
use super::chart::{range, short, Plot, Series};
use crate::rows::{cell, title_case};
use crate::TableCell;

fn cells(v: &Value, _: i64) -> Vec<TableCell> {
    vec![cell(first(v, &["label", "id"]).into_owned(), "", 0), cell(title_case(&s(v, "group")), "", 0), cell(title_case(&s(v, "unit")), "", 0)]
}

fn side(v: &Value, _: i64) -> Side {
    let points: Vec<f64> = v["chart"]["series"]
        .as_array()
        .map(|a| a.iter().flat_map(|x| x["points"].as_array().cloned().unwrap_or_default()).filter_map(|p| p[1].as_f64()).collect())
        .unwrap_or_default();
    facts(
        &first(v, &["label", "id"]),
        &[
            ("Type", s(v, "id").into_owned()),
            ("Unit", title_case(&s(v, "unit"))),
            ("Highest", points.iter().cloned().reduce(f64::max).map(short).unwrap_or_default()),
        ],
        "The flame graph, top functions and comparisons are in the browser.".into(),
    )
}

fn request(v: &Value) -> Option<Request> {
    let id = s(v, "id");
    let step = (range().3 / 300).max(15);
    (!id.is_empty()).then(|| {
        Request::post("/api/observe/profiles/series", json!({"profileType": id, "selector": "{}", "from": range().1, "to": "now", "groupBy": [], "step": step}))
    })
}

/// Profiles send [time, value] pairs, unlike the query API.
fn draw(resp: &Value, v: &Value) -> Plot {
    let series = resp["series"]
        .as_array()
        .map(|a| {
            a.iter()
                .enumerate()
                .map(|(i, x)| {
                    let labels = x["labels"]
                        .as_object()
                        .map(|l| l.iter().map(|(k, x)| format!("{k}={}", x.as_str().unwrap_or_default())).collect::<Vec<_>>().join(", "))
                        .unwrap_or_default();
                    let points = x["points"].as_array().map(|p| p.iter().filter_map(|p| Some((p[0].as_f64()?, p[1].as_f64()))).collect()).unwrap_or_default();
                    Series { name: if labels.is_empty() { "Total".into() } else { labels }, points, tone: (i % 6) as i32 }
                })
                .collect()
        })
        .unwrap_or_default();
    Plot { title: format!("{} over time", first(v, &["label", "id"])), series, start: range().2.into(), end: "Now".into(), ..Default::default() }
}

pub static PROFILES: Spec = Spec {
    slug: "profiles",
    crumb: "Observe › Profiles",
    title: "Profiles",
    description: "Where CPU and memory go, by profile type.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/profiles/types",
        query: &[("from", "{from}"), ("to", "now")],
        items: Items::Auto,
        admin: false,
        columns: &[("Profile", 300.0), ("Group", 200.0), ("Unit", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No profiles in this range, or the profiling store is not installed.",
        body: None,
        chart: Some(Chart { request, draw, side: true, ranged: true, demo: || Value::Null }),
        demo: || {
            let pts: Vec<Value> = (0..60).map(|i| json!([1_763_400_000_000i64 + i * 360_000, 1.8 + 0.5 * ((i as f64) / 5.0).sin()])).collect();
            json!([
                {"id": "process_cpu:cpu:nanoseconds:cpu:nanoseconds", "label": "CPU", "group": "process_cpu", "unit": "nanoseconds", "chart": {"series": [{"labels": {}, "points": pts}]}},
                {"id": "memory:alloc_space:bytes:space:bytes", "label": "Allocated Memory", "group": "memory", "unit": "bytes"},
                {"id": "memory:inuse_space:bytes:space:bytes", "label": "In-Use Memory", "group": "memory", "unit": "bytes"},
                {"id": "goroutine:goroutine:count:goroutine:count", "label": "Goroutines", "group": "goroutine", "unit": "count"}
            ])
        },
    }],
    web: "/#observe/profiles",
    live: "",
    hint: "Choose a profile type for its trend · Range: … changes the range · the flame graph and comparisons stay in the browser",
};
