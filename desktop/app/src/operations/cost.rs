//! Cost (mockup 57): what servers and stacks cost this month, the last 13
//! months, and budgets. Amounts are shown as Core sends them (decimal text),
//! never added up here. Budgets, manual costs, assignments and settings
//! stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, list, n, s, stat, Chart, Items, Request, Side, Spec, Tab};
use super::chart::{Plot, Series};
use crate::rows::{cell, title_case};
use crate::{Stat, TableCell};

/// Money as people read it: "€ 1,842.10". The amount stays Core's text,
/// with thousands marked.
pub fn money(m: &Value) -> String {
    let amount = s(m, "amount");
    if amount.is_empty() {
        return "—".into();
    }
    let (sign, digits) = amount.strip_prefix('-').map_or(("", amount.as_ref()), |d| ("−", d));
    let (whole, frac) = digits.split_once('.').unwrap_or((digits, ""));
    let mut grouped = String::new();
    for (i, c) in whole.chars().enumerate() {
        if i > 0 && (whole.len() - i) % 3 == 0 {
            grouped.push(',');
        }
        grouped.push(c);
    }
    let frac = format!("{frac:0<2}");
    let symbol = match s(m, "currency").as_ref() {
        "EUR" | "" => "€".to_string(),
        "USD" => "$".into(),
        "GBP" => "£".into(),
        other => other.to_string(),
    };
    format!("{sign}{symbol} {grouped}.{}", &frac[..2])
}

/// A month-on-month change: a fraction, shown as +4% (as the browser does).
fn change(v: &Value) -> crate::TableCell {
    match v["change"].as_f64() {
        None => cell(if s(&v["lastMonth"], "amount").trim_start_matches(['0', '.']).is_empty() { "New" } else { "—" }, "", 0),
        Some(c) => {
            let p = (c * 100.0).round() as i64;
            if p == 0 {
                cell("No change", "", 0)
            } else {
                cell(format!("{}{}%", if p > 0 { "+" } else { "−" }, p.abs()), "", if p > 0 { 2 } else { 1 })
            }
        }
    }
}

/// The top servers and stacks; the first row also carries the month's
/// totals for the cards above.
fn top(v: Value) -> Vec<Value> {
    let mut rows = vec![];
    for (key, kind) in [("topServers", "Server"), ("topStacks", "Stack")] {
        for r in list(&v, key) {
            let mut r = r.clone();
            r["kind"] = json!(kind);
            rows.push(r);
        }
    }
    if let Some(first) = rows.first_mut() {
        first["month"] =
            json!({"spend": v["spend"], "forecast": v["forecast"], "lastMonth": v["lastMonth"], "unattached": v["unattached"], "restricted": v["restricted"]});
    }
    rows
}

fn totals(items: &[Value]) -> Vec<Stat> {
    let Some(m) = items.first().map(|f| &f["month"]) else { return vec![] };
    let unattached = s(&m["unattached"], "amount").trim_start_matches(['0', '.']).is_empty();
    vec![
        stat("Spend", money(&m["spend"]), "so far", 0),
        stat("Forecast", money(&m["forecast"]), "this month", 0),
        stat("Last Month", money(&m["lastMonth"]), "", 0),
        stat(
            "Unattached",
            money(&m["unattached"]),
            if m["restricted"].as_bool() == Some(true) { "only what you may read" } else { "" },
            if unattached { 0 } else { 2 },
        ),
    ]
}

fn row_cells(v: &Value, _: i64) -> Vec<TableCell> {
    let sub = [s(v, "kind").into_owned(), s(v, "server").into_owned(), s(v, "source").into_owned()]
        .into_iter()
        .filter(|x| !x.is_empty())
        .collect::<Vec<_>>()
        .join(" · ");
    vec![
        cell(s(v, "label").into_owned(), sub, 0),
        cell(money(&v["spend"]), "", 0),
        cell(money(&v["forecast"]), "", 0),
        cell(money(&v["lastMonth"]), "", 0),
        change(v),
    ]
}

fn row_side(v: &Value, _: i64) -> Side {
    let trend = list(v, "trend").iter().filter_map(Value::as_str).collect::<Vec<_>>();
    facts(
        &s(v, "label"),
        &[
            ("Spend", money(&v["spend"])),
            ("Forecast", money(&v["forecast"])),
            ("Last Month", money(&v["lastMonth"])),
            ("Account", s(v, "account").into_owned()),
            ("Source", s(v, "source").into_owned()),
            ("Months", if trend.is_empty() { String::new() } else { format!("{} months of history", trend.len()) }),
        ],
        "Its items, shares and budgets are in the browser.".into(),
    )
}

fn trend_request(_: &Value) -> Option<Request> {
    Some(Request::get("/api/costs/trend?months=13"))
}

/// Monthly spend as bars, oldest first; Core's text is read as a number
/// only to draw it.
fn trend(resp: &Value, _: &Value) -> Plot {
    let months = resp.as_array().cloned().unwrap_or_default();
    let points = months.iter().enumerate().map(|(i, m)| (i as f64, s(&m["spend"], "amount").parse::<f64>().ok())).collect();
    let label = |m: Option<&Value>| m.map(|m| s(m, "month").into_owned()).unwrap_or_default();
    let currency = months.first().map(|m| s(&m["spend"], "currency").into_owned()).unwrap_or_default();
    Plot {
        title: format!("Last {} months", months.len()),
        series: vec![Series { name: "Spend".into(), points, tone: 0 }],
        bars: true,
        unit: if currency.is_empty() { String::new() } else { format!(" {currency}") },
        start: label(months.first()),
        end: label(months.last()),
        ..Default::default()
    }
}

fn budget_cells(v: &Value, _: i64) -> Vec<TableCell> {
    let b = &v["budget"];
    let level = s(v, "level");
    let tone = match level.as_ref() {
        "exceeded" => 3,
        "warning" => 2,
        _ => 1,
    };
    vec![
        cell(s(b, "name").into_owned(), s(v, "scopeLabel").into_owned(), 0),
        cell(money(&v["limit"]), "", 0),
        cell(money(&v["spent"]), v["percent"].as_f64().map(|p| format!("{p:.0}%")).unwrap_or_default(), 0),
        cell(money(&v["forecast"]), v["forecastPercent"].as_f64().map(|p| format!("{p:.0}%")).unwrap_or_default(), 0),
        cell(title_case(&level), "", tone),
    ]
}

fn budget_side(v: &Value, _: i64) -> Side {
    let b = &v["budget"];
    facts(
        &s(b, "name"),
        &[
            ("Covers", s(v, "scopeLabel").into_owned()),
            ("Limit", money(&v["limit"])),
            ("Warns At", if n(b, "warnAt") > 0 { format!("{}%", n(b, "warnAt")) } else { String::new() }),
            ("Alerts At", if n(b, "alertAt") > 0 { format!("{}%", n(b, "alertAt")) } else { String::new() }),
            ("On Forecast", if b["onForecast"].as_bool() == Some(true) { "Yes".into() } else { String::new() }),
        ],
        "Budgets are set in the browser.".into(),
    )
}

const ROW_COLUMNS: &[(&str, f32)] = &[("Name", 300.0), ("Spend", 130.0), ("Forecast", 130.0), ("Last Month", 130.0), ("Change", 110.0)];

fn breakdown_demo(kind: &str) -> Value {
    json!([
        {"label": if kind == "Server" { "web-01" } else { "shop" }, "kind": kind, "spend": {"amount": "312.40", "currency": "EUR"}, "forecast": {"amount": "448.00", "currency": "EUR"}, "lastMonth": {"amount": "430.10", "currency": "EUR"}, "change": 0.04},
        {"label": if kind == "Server" { "db-01" } else { "wiki" }, "kind": kind, "spend": {"amount": "288.00", "currency": "EUR"}, "forecast": {"amount": "412.20", "currency": "EUR"}, "lastMonth": {"amount": "420.00", "currency": "EUR"}, "change": -0.02}
    ])
}

pub static COST: Spec = Spec {
    slug: "cost",
    crumb: "Observe › Cost",
    title: "Cost",
    description: "What your servers and stacks cost, month by month.",
    tab_names: &["Overview", "Servers", "Stacks", "Budgets"],
    tabs: &[
        Tab {
            path: "/api/costs/summary",
            query: &[],
            items: Items::With(top),
            admin: false,
            columns: ROW_COLUMNS,
            cells: row_cells,
            side: row_side,
            detail: None,
            stats: Some(totals),
            toolbar: &[],
            acts: &[],
            empty: "No costs yet, or none you may read.",
            body: None,
            chart: Some(Chart {
                request: trend_request,
                draw: trend,
                side: false,
                ranged: false,
                demo: || {
                    let a = [2100, 2180, 2210, 2300, 2280, 2350, 2400, 2390, 2420, 2460, 2480, 2512, 1842];
                    Value::Array(a.iter().enumerate().map(|(i, x)| json!({"month": format!("{}-{:02}", 2025 + (i + 10) / 12, (i + 10) % 12 + 1), "spend": {"amount": format!("{x}.00"), "currency": "EUR"}})).collect())
                },
            }),
            demo: || {
                Value::Array(top(json!({
                    "spend": {"amount": "1842.10", "currency": "EUR"}, "forecast": {"amount": "2640.00", "currency": "EUR"}, "lastMonth": {"amount": "2512.33", "currency": "EUR"}, "unattached": {"amount": "120.00", "currency": "EUR"},
                    "topServers": [{"label": "web-01", "source": "Hetzner", "spend": {"amount": "312.40", "currency": "EUR"}, "forecast": {"amount": "448.00", "currency": "EUR"}, "lastMonth": {"amount": "430.10", "currency": "EUR"}, "change": 0.04},
                                   {"label": "db-01", "source": "AWS", "spend": {"amount": "288.00", "currency": "EUR"}, "forecast": {"amount": "412.20", "currency": "EUR"}, "lastMonth": {"amount": "420.00", "currency": "EUR"}, "change": -0.02}],
                    "topStacks": [{"label": "shop", "server": "web-01", "spend": {"amount": "190.10", "currency": "EUR"}, "forecast": {"amount": "272.00", "currency": "EUR"}, "lastMonth": {"amount": "260.00", "currency": "EUR"}, "change": 0.05}]
                })))
            },
        },
        Tab {
            path: "/api/costs/breakdown",
            query: &[("by", "server")],
            items: Items::At("/rows"),
            admin: false,
            columns: ROW_COLUMNS,
            cells: row_cells,
            side: row_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No server costs this month.",
            body: None,
            chart: None,
            demo: || breakdown_demo("Server"),
        },
        Tab {
            path: "/api/costs/breakdown",
            query: &[("by", "stack")],
            items: Items::At("/rows"),
            admin: false,
            columns: ROW_COLUMNS,
            cells: row_cells,
            side: row_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No stack costs this month.",
            body: None,
            chart: None,
            demo: || breakdown_demo("Stack"),
        },
        Tab {
            path: "/api/costs/budgets",
            query: &[],
            items: Items::At("/budgets"),
            admin: false,
            columns: &[("Budget", 280.0), ("Limit", 130.0), ("Spent", 140.0), ("Forecast", 140.0), ("Level", 110.0)],
            cells: budget_cells,
            side: budget_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No budgets.",
            body: None,
            chart: None,
            demo: || {
                json!([{"budget": {"name": "Production", "warnAt": 80, "alertAt": 100, "onForecast": true}, "scopeLabel": "Environment production", "limit": {"amount": "2500.00", "currency": "EUR"},
                        "spent": {"amount": "1842.10", "currency": "EUR"}, "percent": 73.7, "forecast": {"amount": "2640.00", "currency": "EUR"}, "forecastPercent": 105.6, "level": "warning"}])
            },
        },
    ],
    web: "/#Cost",
    live: "api:/costs",
    hint: "This month, as Core reports it · budgets, manual costs, assignments and settings stay in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn money_keeps_cores_text() {
        assert_eq!(money(&json!({"amount": "1842.1", "currency": "EUR"})), "€ 1,842.10");
        assert_eq!(money(&json!({"amount": "-12.345", "currency": "USD"})), "−$ 12.34");
        assert_eq!(money(&json!({"amount": "1000000.00", "currency": "CHF"})), "CHF 1,000,000.00");
        assert_eq!(money(&json!(null)), "—");
    }
}
