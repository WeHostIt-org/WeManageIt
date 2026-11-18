//! SLOs (mockup 56): service level objectives with each one's report: what
//! it achieved, the error budget left and how fast it burns. Creating and
//! editing stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, list, n, s, time, Chart, Items, Request, Side, Spec, Tab};
use super::chart::{Plot, Series};
use crate::rows::{cell, title_case};
use crate::TableCell;

const WINDOWS: [&str; 4] = ["1h", "6h", "1d", "3d"];

fn pct(f: f64) -> String {
    let p = f * 100.0;
    if (p - p.round()).abs() < 1e-9 {
        format!("{p:.0}%")
    } else if p >= 99.0 {
        format!("{p:.2}%")
    } else {
        format!("{p:.1}%")
    }
}

fn sli(v: &Value) -> String {
    let i = &v["sli"];
    match s(i, "type").as_ref() {
        "ratio" => "Ratio of good to all".into(),
        "threshold" => format!("Threshold · {} {}", s(i, "op"), s(i, "threshold")),
        other => title_case(other),
    }
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), if s(v, "description").is_empty() { sli(v) } else { s(v, "description").into_owned() }, 0),
        cell(v["target"].as_f64().map(pct).unwrap_or_else(|| "—".into()), "", 0),
        cell(format!("{} d", n(v, "windowDays")), "", 0),
        cell(list(v, "rules").len().to_string(), "", 0),
        cell(time(v, "updatedAt", now, "—"), s(v, "createdBy").into_owned(), 0),
    ]
}

/// The report, once loaded.
fn side(v: &Value, _: i64) -> Side {
    let r = &v["chart"];
    let burn = |w: &str| r["burnRates"][w].as_f64().map(|b| format!("{b:.1}×")).unwrap_or_default();
    let mut pairs = vec![
        ("Target", v["target"].as_f64().map(pct).unwrap_or_default()),
        ("Achieved", r["achieved"].as_f64().map(pct).unwrap_or_default()),
        ("Budget Left", r["budgetRemaining"].as_f64().map(pct).unwrap_or_default()),
    ];
    for w in WINDOWS {
        pairs.push((["Burn 1 h", "Burn 6 h", "Burn 1 d", "Burn 3 d"][WINDOWS.iter().position(|x| *x == w).unwrap_or(0)], burn(w)));
    }
    let errors = r["errors"].as_array().map(|e| e.iter().filter_map(Value::as_str).collect::<Vec<_>>().join(" ")).unwrap_or_default();
    let mut side = facts(
        &s(v, "name"),
        &pairs,
        if errors.is_empty() { "A burn rate over 1× spends the budget before the window ends. Editing is in the browser.".into() } else { errors },
    );
    if r.is_null() {
        side.empty = "Loading its report…".into();
    }
    side
}

fn request(v: &Value) -> Option<Request> {
    super::catalog::with_id("/api/observe/slos/{}/report", v, "id").map(Request::get)
}

fn draw(resp: &Value, _: &Value) -> Plot {
    let points = WINDOWS.iter().enumerate().map(|(i, w)| (i as f64, resp["burnRates"][w].as_f64())).collect();
    let tone = if WINDOWS.iter().any(|w| resp["burnRates"][w].as_f64().is_some_and(|b| b > 1.0)) { 2 } else { 0 };
    Plot {
        title: "Burn rate".into(),
        series: vec![Series { name: "1 h · 6 h · 1 d · 3 d".into(), points, tone }],
        bars: true,
        unit: "×".into(),
        start: "1 h".into(),
        end: "3 d".into(),
        ..Default::default()
    }
}

pub static SLOS: Spec = Spec {
    slug: "slos",
    crumb: "Observe › SLOs",
    title: "SLOs",
    description: "Service level objectives, their error budgets and how fast they burn.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/slos",
        query: &[],
        items: Items::Auto,
        admin: false,
        columns: &[("SLO", 340.0), ("Target", 100.0), ("Window", 90.0), ("Rules", 80.0), ("Updated", 150.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No SLOs yet.",
        body: None,
        chart: Some(Chart { request, draw, side: true, ranged: false, demo: || Value::Null }),
        demo: || {
            json!([
                {"id": "o1", "name": "Checkout availability", "sli": {"type": "ratio"}, "target": 0.999, "windowDays": 30, "rules": ["a", "b"], "createdBy": "sam", "updatedAt": "2026-11-02T10:00:00Z",
                 "chart": {"achieved": 0.99952, "budgetRemaining": 0.52, "burnRates": {"1h": 0.4, "6h": 0.8, "1d": 1.6, "3d": 0.9}}},
                {"id": "o2", "name": "API latency", "sli": {"type": "threshold", "op": "lt", "threshold": 300}, "target": 0.99, "windowDays": 30, "rules": ["c", "d"], "updatedAt": "2026-10-20T10:00:00Z"},
                {"id": "o3", "name": "Login", "sli": {"type": "ratio"}, "target": 0.995, "windowDays": 7, "rules": ["e", "f"], "updatedAt": "2026-09-12T10:00:00Z"}
            ])
        },
    }],
    web: "/#observe/slos",
    live: "api:/observe/slos",
    hint: "Choose an SLO for its report · creating and editing stay in the browser",
};
