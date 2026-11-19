//! Incident Reports (Incidents): the last 30 days' incidents grouped by
//! severity, source, team, week or asset, with time to acknowledge and
//! resolve, and who was paged. Read-only.

use serde_json::{json, Value};

use super::catalog::{facts, list, n, s, Items, Side, Spec, Tab};
use crate::rows::cell;
use crate::TableCell;

/// Seconds as `4 min`, `2 h 10 min` or `3 d 4 h`.
pub fn span(secs: i64) -> String {
    match secs {
        x if x <= 0 => "—".into(),
        x if x < 60 => format!("{x} s"),
        x if x < 3600 => format!("{} min", x / 60),
        x if x < 86_400 => format!("{} h {} min", x / 3600, x % 3600 / 60),
        x => format!("{} d {} h", x / 86_400, x % 86_400 / 3600),
    }
}

/// The total, then each group.
fn groups(v: Value) -> Vec<Value> {
    let mut out = vec![];
    if v["total"].is_object() {
        let mut t = v["total"].clone();
        t["key"] = "All Incidents".into();
        t["id"] = "total".into();
        out.push(t);
    }
    out.extend(list(&v, "groups").iter().cloned().map(|mut g| {
        g["id"] = g["key"].clone();
        g
    }));
    out
}

fn people(v: Value) -> Vec<Value> {
    list(&v, "people").to_vec()
}

fn cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let key = s(v, "key");
    vec![
        cell(if key.is_empty() { "—".into() } else { key.into_owned() }, "", 0),
        cell(n(v, "count").to_string(), "", 0),
        cell(span(n(v, "mtta")), format!("median {}", span(n(v, "medianTta"))), 0),
        cell(span(n(v, "p90Tta")), "", 0),
        cell(span(n(v, "mttr")), format!("median {}", span(n(v, "medianTtr"))), 0),
        cell(span(n(v, "p90Ttr")), "", 0),
    ]
}

fn side(v: &Value, _now: i64) -> Side {
    let within = v["ackWithin5Minutes"].as_f64().map(|f| format!("{:.0}%", f * 100.0)).unwrap_or_default();
    facts(
        &s(v, "key"),
        &[
            ("Incidents", n(v, "count").to_string()),
            ("Mean To Acknowledge", span(n(v, "mtta"))),
            ("Median To Acknowledge", span(n(v, "medianTta"))),
            ("90% Acknowledged In", span(n(v, "p90Tta"))),
            ("Acknowledged In 5 Min", within),
            ("Mean To Mitigate", span(n(v, "mttm"))),
            ("Mean To Resolve", span(n(v, "mttr"))),
            ("Median To Resolve", span(n(v, "medianTtr"))),
            ("90% Resolved In", span(n(v, "p90Ttr"))),
        ],
        "The last 30 days. Other ranges are in the browser.".into(),
    )
}

fn person_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![cell(s(v, "username").into_owned(), "", 0), cell(n(v, "pages").to_string(), "", 0), cell(n(v, "offHours").to_string(), "outside 08:00–20:00 UTC", 0)]
}

fn person_side(v: &Value, _now: i64) -> Side {
    facts(&s(v, "username"), &[("Pages", n(v, "pages").to_string()), ("Off Hours", n(v, "offHours").to_string())], "Pages in the last 30 days.".into())
}

fn demo() -> Value {
    json!([
        {"key": "All Incidents", "count": 24, "mtta": 260, "medianTta": 140, "p90Tta": 900, "mttr": 5400, "medianTtr": 2700, "p90Ttr": 16200, "mttm": 1900, "ackWithin5Minutes": 0.71},
        {"key": "Critical", "count": 3, "mtta": 90, "medianTta": 75, "p90Tta": 160, "mttr": 3100, "medianTtr": 2900, "p90Ttr": 4800},
        {"key": "High", "count": 8, "mtta": 210, "medianTta": 130, "p90Tta": 600, "mttr": 6100, "medianTtr": 3300, "p90Ttr": 14400},
        {"key": "Medium", "count": 13, "mtta": 340, "medianTta": 180, "p90Tta": 1200, "mttr": 5600, "medianTtr": 2400, "p90Ttr": 17000}
    ])
}

const COLUMNS: &[(&str, f32)] = &[("Group", 200.0), ("Incidents", 80.0), ("To Acknowledge", 140.0), ("90%", 90.0), ("To Resolve", 150.0), ("90%", 100.0)];

const fn by(query: &'static [(&'static str, &'static str)]) -> Tab {
    Tab {
        path: "/api/incidents/reports",
        query,
        items: Items::With(groups),
        admin: false,
        columns: COLUMNS,
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No incidents in the last 30 days.",
        body: None,
        chart: None,
        demo,
    }
}

pub static INCIDENT_REPORTS: Spec = Spec {
    slug: "incident-reports",
    crumb: "Incidents › Incident Reports",
    title: "Incident Reports",
    description: "How quickly incidents of the last 30 days were acknowledged and resolved, and who was paged.",
    tab_names: &["By Severity", "By Source", "By Team", "By Week", "By Asset", "On-Call Load"],
    tabs: &[
        by(&[("groupBy", "severity")]),
        by(&[("groupBy", "source")]),
        by(&[("groupBy", "team")]),
        by(&[("groupBy", "week")]),
        by(&[("groupBy", "asset")]),
        Tab {
            path: "/api/incidents/reports",
            query: &[],
            items: Items::With(people),
            admin: false,
            columns: &[("Person", 200.0), ("Pages", 90.0), ("Off Hours", 200.0)],
            cells: person_cells,
            side: person_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "Nobody was paged in the last 30 days.",
            body: None,
            chart: None,
            demo: || json!([{"username": "kyle", "pages": 9, "offHours": 4}, {"username": "sam", "pages": 6, "offHours": 1}]),
        },
    ],
    web: "/#Incident%20reports",
    live: "api:/incidents",
    hint: "The last 30 days · other ranges are in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn groups_after_the_total() {
        let g = groups(json!({"total": {"count": 2}, "groups": [{"key": "High", "count": 2}]}));
        assert_eq!((s(&g[0], "key"), s(&g[1], "id")), ("All Incidents".into(), "High".into()));
        assert_eq!((span(150), span(5400), span(97_200)), ("2 min".into(), "1 h 30 min".into(), "1 d 3 h".into()));
    }
}
