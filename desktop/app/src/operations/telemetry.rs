//! Telemetry Storage (Observe, administrators): how much Core stores, the
//! thresholds that call for a bigger backend, where metrics, logs and traces
//! are kept, and the storage add-ons. Each threshold's measured amount is
//! renamed before the secret filter, which drops any field called `value`.
//! Switching backends and changing retention stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, s, tag_cell, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn amount(x: &Value) -> String {
    match x {
        Value::Number(n) if n.as_f64().unwrap_or(0.0) >= 1_000_000.0 => format!("{:.1}M", n.as_f64().unwrap_or(0.0) / 1e6),
        Value::Number(n) => n.to_string(),
        Value::String(t) => t.clone(),
        _ => "—".into(),
    }
}

/// Thresholds with their measured amount kept as `measured`.
fn thresholds(v: Value) -> Vec<Value> {
    v["thresholds"]
        .as_array()
        .map(|a| {
            a.iter()
                .map(|t| {
                    let mut t = t.clone();
                    t["measured"] = t["value"].clone();
                    t["id"] = format!("{}/{}", s(&t, "signal"), s(&t, "measure")).into();
                    t
                })
                .collect()
        })
        .unwrap_or_default()
}

fn threshold_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let over = v["exceeded"].as_bool() == Some(true);
    let mut st = tag_cell(if over { "Over" } else { "Within" }, "");
    st.tone = if over { 2 } else { 1 };
    vec![
        cell(title_case(&s(v, "signal")), title_case(&s(v, "measure").replace(['_', '-'], " ")), 0),
        cell(amount(&v["measured"]), "", 0),
        cell(amount(&v["limit"]), "", 0),
        st,
    ]
}

fn threshold_side(v: &Value, _now: i64) -> Side {
    facts(
        &title_case(&s(v, "signal")),
        &[("Measure", title_case(&s(v, "measure"))), ("Now", amount(&v["measured"])), ("Limit", amount(&v["limit"]))],
        or_dash(&s(v, "recommendation")).to_string(),
    )
}

/// Backends from the map of signal to backend.
fn backends(v: Value) -> Vec<Value> {
    v["backends"]
        .as_object()
        .map(|o| {
            o.iter()
                .map(|(signal, b)| {
                    let mut b = b.clone();
                    b["id"] = signal.clone().into();
                    b["signal"] = signal.clone().into();
                    b
                })
                .collect()
        })
        .unwrap_or_default()
}

fn backend_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let mig = s(&v["migration"], "state");
    vec![
        cell(title_case(&s(v, "signal")), "", 0),
        cell(title_case(&s(v, "kind")), or_dash(&s(v, "addon")).to_string(), 0),
        cell(or_dash(&s(v, "url")).to_string(), "", 0),
        cell(if mig.is_empty() { String::new() } else { title_case(&mig) }, if v["experimental"].as_bool() == Some(true) { "Experimental" } else { "" }, 0),
    ]
}

fn backend_side(v: &Value, _now: i64) -> Side {
    facts(
        &title_case(&s(v, "signal")),
        &[
            ("Backend", title_case(&s(v, "kind"))),
            ("Add-On", s(v, "addon").into_owned()),
            ("Address", s(v, "url").into_owned()),
            ("Private Addresses", if v["allowPrivate"].as_bool() == Some(true) { "Allowed".into() } else { "Not allowed".into() }),
            ("Credential", if v["hasToken"].as_bool() == Some(true) { "Set".into() } else { "None".into() }),
            ("Moving Data", title_case(&s(&v["migration"], "state"))),
        ],
        "Switching backends is in the browser.".into(),
    )
}

fn addon_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let state = s(v, "state");
    let mut st = tag_cell(if v["installed"].as_bool() == Some(true) { &state } else { "Not Installed" }, "");
    if v["installed"].as_bool() != Some(true) {
        st.tone = 0;
    }
    vec![
        cell(s(v, "name").into_owned(), title_case(&s(v, "signal")), 0),
        cell(or_dash(&s(v, "server")).to_string(), s(v, "url").into_owned(), 0),
        st,
        cell(if v["inUse"].as_bool() == Some(true) { "In use" } else { "" }, "", 0),
    ]
}

fn addon_side(v: &Value, _now: i64) -> Side {
    facts(
        &s(v, "name"),
        &[
            ("Signal", title_case(&s(v, "signal"))),
            ("Server", s(v, "server").into_owned()),
            ("Address", s(v, "url").into_owned()),
            ("State", title_case(&s(v, "state"))),
            ("In Use", if v["inUse"].as_bool() == Some(true) { "Yes".into() } else { "No".into() }),
        ],
        "Storage add-ons are installed from Marketplace.".into(),
    )
}

fn demo() -> Value {
    json!({
        "usage": {"activeSeries": 18645, "logStreams": 212, "bytes": 4_294_967_296_i64},
        "thresholds": [{"signal": "metrics", "measure": "active_series", "value": 18645, "limit": 1_000_000, "exceeded": false, "recommendation": "The built-in store is enough."}],
        "backends": {"metrics": {"kind": "builtin", "url": ""}, "traces": {"kind": "tempo", "addon": "tempo", "url": "http://tempo:3200", "hasToken": false}},
        "addons": [{"id": "tempo", "name": "Tempo", "signal": "traces", "installed": true, "server": "nas-01", "url": "http://tempo:3200", "state": "running", "inUse": true}]
    })
}

pub static TELEMETRY_STORAGE: Spec = Spec {
    slug: "telemetry-storage",
    crumb: "Observe › Telemetry Storage",
    title: "Telemetry Storage",
    description: "How much telemetry Core keeps, where it is stored, and when to move to a bigger backend.",
    tab_names: &["Thresholds", "Backends", "Add-Ons"],
    tabs: &[
        Tab {
            path: "/api/observe/storage",
            query: &[],
            items: Items::Raw(thresholds),
            admin: true,
            columns: &[("Signal", 220.0), ("Now", 120.0), ("Limit", 120.0), ("", 100.0)],
            cells: threshold_cells,
            side: threshold_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No thresholds.",
            body: None,
            chart: None,
            demo: || Value::Array(thresholds(demo())),
        },
        Tab {
            path: "/api/observe/storage",
            query: &[],
            items: Items::With(backends),
            admin: true,
            columns: &[("Signal", 120.0), ("Backend", 180.0), ("Address", 280.0), ("Moving Data", 140.0)],
            cells: backend_cells,
            side: backend_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No backends.",
            body: None,
            chart: None,
            demo: || Value::Array(backends(demo())),
        },
        Tab {
            path: "/api/observe/storage",
            query: &[],
            items: Items::At("/addons"),
            admin: true,
            columns: &[("Add-On", 200.0), ("Where", 260.0), ("State", 140.0), ("", 90.0)],
            cells: addon_cells,
            side: addon_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No storage add-ons.",
            body: None,
            chart: None,
            demo: || demo()["addons"].clone(),
        },
    ],
    web: "/#Telemetry%20storage",
    live: "",
    hint: "Administrators only · switching backends, retention and settings are in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn keeps_measured_amount() {
        use super::super::catalog::n;
        let mut t = thresholds(demo());
        super::super::catalog::scrub(&mut t[0]);
        assert_eq!(n(&t[0], "measured"), 18645);
    }
}
