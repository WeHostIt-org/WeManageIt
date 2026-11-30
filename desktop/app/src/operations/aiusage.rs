//! AI Usage (Automation): what the chosen workspace's flows spent on AI
//! models this month, by model, by flow and by provider against its monthly
//! limit. Token counts are renamed before the secret filter, which would
//! otherwise drop any field with "token" in its name. Limits and prices are
//! set in the browser.

use serde_json::{json, Map, Value};

use super::catalog::{facts, n, s, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

/// Renames `…Tokens`/`tokens` fields so they survive the filter.
fn untoken(v: &Value) -> Value {
    match v {
        Value::Object(o) => {
            let mut out = Map::new();
            for (k, x) in o {
                let k = match k.as_str() {
                    "tokens" => "used".to_string(),
                    other => other.replace("Tokens", "Count"),
                };
                out.insert(k, untoken(x));
            }
            Value::Object(out)
        }
        Value::Array(a) => Value::Array(a.iter().map(untoken).collect()),
        other => other.clone(),
    }
}

fn section(v: &Value, key: &str, id: fn(&Value) -> String) -> Vec<Value> {
    v[key]
        .as_array()
        .map(|a| {
            a.iter()
                .map(|x| {
                    let mut x = untoken(x);
                    x["id"] = id(&x).into();
                    x
                })
                .collect()
        })
        .unwrap_or_default()
}

fn models(v: Value) -> Vec<Value> {
    section(&v, "models", |x| format!("{}/{}", s(x, "provider"), s(x, "model")))
}

fn flows(v: Value) -> Vec<Value> {
    section(&v, "flows", |x| s(x, "flowId").into_owned())
}

fn providers(v: Value) -> Vec<Value> {
    section(&v, "providers", |x| s(x, "provider").into_owned())
}

fn usd(v: &Value, key: &str) -> String {
    format!("${:.2}", v[key].as_f64().unwrap_or(0.0))
}

fn thousands(x: i64) -> String {
    match x {
        x if x >= 1_000_000 => format!("{:.1}M", x as f64 / 1e6),
        x if x >= 10_000 => format!("{}k", x / 1000),
        x => x.to_string(),
    }
}

fn model_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let unpriced = n(v, "unpricedCalls");
    vec![
        cell(s(v, "model").into_owned(), title_case(&s(v, "provider")), 0),
        cell(n(v, "calls").to_string(), if unpriced > 0 { format!("{unpriced} without a price") } else { String::new() }, 0),
        cell(thousands(n(v, "inputCount")), "", 0),
        cell(thousands(n(v, "outputCount")), "", 0),
        cell(thousands(n(v, "cacheReadCount") + n(v, "cacheWriteCount")), "", 0),
        cell(usd(v, "costUsd"), "", 0),
    ]
}

fn model_side(v: &Value, _now: i64) -> Side {
    facts(
        &s(v, "model"),
        &[
            ("Provider", title_case(&s(v, "provider"))),
            ("Calls", n(v, "calls").to_string()),
            ("Without A Price", n(v, "unpricedCalls").to_string()),
            ("Input", n(v, "inputCount").to_string()),
            ("Output", n(v, "outputCount").to_string()),
            ("Cache Read", n(v, "cacheReadCount").to_string()),
            ("Cache Write", n(v, "cacheWriteCount").to_string()),
            ("Cost", usd(v, "costUsd")),
        ],
        "Prices for models are set in the browser.".into(),
    )
}

fn flow_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        cell(or_dash(&s(v, "name")).to_string(), "", 0),
        cell(n(v, "calls").to_string(), "", 0),
        cell(thousands(n(v, "used")), "", 0),
        cell(usd(v, "costUsd"), "", 0),
    ]
}

fn flow_side(v: &Value, _now: i64) -> Side {
    facts(&s(v, "name"), &[("Calls", n(v, "calls").to_string()), ("Tokens", n(v, "used").to_string()), ("Cost", usd(v, "costUsd"))], String::new())
}

fn limit(p: &Value) -> String {
    let e = &p["effective"];
    let mut parts = vec![];
    if e["monthlyUsd"].as_f64().unwrap_or(0.0) > 0.0 {
        parts.push(usd(e, "monthlyUsd"));
    }
    if n(e, "monthlyCount") > 0 {
        parts.push(format!("{} tokens", thousands(n(e, "monthlyCount"))));
    }
    if parts.is_empty() {
        "No limit".into()
    } else {
        parts.join(" · ")
    }
}

fn provider_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        cell(or_dash(&s(v, "title")).to_string(), s(v, "provider").into_owned(), 0),
        cell(usd(v, "spentUsd"), "", 0),
        cell(thousands(n(v, "used")), "", 0),
        cell(limit(v), "", 0),
    ]
}

fn provider_side(v: &Value, _now: i64) -> Side {
    let one = |x: &Value| {
        let mut p = vec![];
        if x["monthlyUsd"].as_f64().unwrap_or(0.0) > 0.0 {
            p.push(usd(x, "monthlyUsd"));
        }
        if n(x, "monthlyCount") > 0 {
            p.push(format!("{} tokens", n(x, "monthlyCount")));
        }
        if p.is_empty() {
            "None".to_string()
        } else {
            p.join(" · ")
        }
    };
    facts(
        &s(v, "title"),
        &[
            ("Spent", usd(v, "spentUsd")),
            ("Tokens", n(v, "used").to_string()),
            ("Instance Limit", one(&v["instance"])),
            ("Workspace Limit", one(&v["workspace"])),
            ("Applies", limit(v)),
        ],
        "Monthly limits are set in the browser.".into(),
    )
}

fn demo() -> Value {
    json!({
        "month": "2026-11",
        "models": [{"provider": "anthropic", "model": "claude-sonnet-5-5", "calls": 412, "unpricedCalls": 0, "inputTokens": 1830000, "outputTokens": 220000, "cacheReadTokens": 900000, "cacheWriteTokens": 40000, "costUsd": 9.42}],
        "flows": [{"flowId": "f1", "name": "Triage alerts", "calls": 380, "tokens": 1900000, "costUsd": 8.1}],
        "providers": [{"provider": "anthropic", "title": "Anthropic", "spentUsd": 9.42, "tokens": 2990000, "instance": {"monthlyUsd": 50}, "workspace": {}, "effective": {"monthlyUsd": 50}}]
    })
}

const COLS_MODELS: &[(&str, f32)] = &[("Model", 220.0), ("Calls", 120.0), ("Input", 90.0), ("Output", 90.0), ("Cache", 90.0), ("Cost", 90.0)];

pub static AI_USAGE: Spec = Spec {
    slug: "ai-usage",
    crumb: "Automation › AI Usage",
    title: "AI Usage",
    description: "What the chosen workspace's flows spent on AI models this month.",
    tab_names: &["By Model", "By Flow", "Providers"],
    tabs: &[
        Tab {
            path: "/api/flows/ai/usage",
            query: &[("workspaceId", "{workspace}")],
            items: Items::Raw(models),
            admin: false,
            columns: COLS_MODELS,
            cells: model_cells,
            side: model_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No AI calls this month.",
            body: None,
            chart: None,
            demo: || Value::Array(models(demo())),
        },
        Tab {
            path: "/api/flows/ai/usage",
            query: &[("workspaceId", "{workspace}")],
            items: Items::Raw(flows),
            admin: false,
            columns: &[("Flow", 300.0), ("Calls", 100.0), ("Tokens", 120.0), ("Cost", 100.0)],
            cells: flow_cells,
            side: flow_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No flow called a model this month.",
            body: None,
            chart: None,
            demo: || Value::Array(flows(demo())),
        },
        Tab {
            path: "/api/flows/ai/usage",
            query: &[("workspaceId", "{workspace}")],
            items: Items::Raw(providers),
            admin: false,
            columns: &[("Provider", 220.0), ("Spent", 110.0), ("Tokens", 120.0), ("Monthly Limit", 220.0)],
            cells: provider_cells,
            side: provider_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No providers used this month.",
            body: None,
            chart: None,
            demo: || Value::Array(providers(demo())),
        },
    ],
    web: "/#AI%20usage",
    live: "",
    hint: "This month · choose the workspace in the page header · other months, limits and prices are in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn keeps_token_counts() {
        let mut rows = models(demo());
        super::super::catalog::scrub(&mut rows[0]);
        assert_eq!(n(&rows[0], "inputCount"), 1_830_000);
        assert_eq!(model_cells(&rows[0], 0)[2].text, "1.8M");
    }
}
