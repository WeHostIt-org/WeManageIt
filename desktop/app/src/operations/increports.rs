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

/// The whole answer, drawn as the web's page.
fn whole(mut v: Value) -> Vec<Value> {
    if !v.is_object() {
        return vec![];
    }
    v["id"] = "report".into();
    // The group's name is called key, which the secret filter drops.
    let rename = |g: &mut Value| {
        if let Some(o) = g.as_object_mut() {
            if let Some(k) = o.remove("key") {
                o.insert("group".into(), k);
            }
        }
    };
    rename(&mut v["total"]);
    if let Some(a) = v["groups"].as_array_mut() {
        a.iter_mut().for_each(rename);
    }
    vec![v]
}

/// The total, then each group.
#[cfg(test)]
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

fn cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let key = s(v, "group");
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
        &s(v, "group"),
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

/// The web harness's report by severity.
fn demo() -> Value {
    let g = |key: &str, count: i64, mtta: f64, mttr: f64| json!({"group": key, "count": count, "mtta": mtta, "medianTta": (mtta * 0.7).round(), "p90Tta": (mtta * 2.1).round(), "mttr": mttr, "medianTtr": (mttr * 0.8).round(), "p90Ttr": (mttr * 1.9).round()});
    json!([{
        "total": g("All", 17, 240.0, 5100.0),
        "groups": [g("SEV1", 2, 95.0, 2700.0), g("SEV2", 6, 180.0, 4800.0), g("SEV3", 7, 420.0, 7200.0), g("SEV4", 2, 1500.0, 86400.0)],
        "people": [{"username": "kim", "pages": 11, "offHours": 3}, {"username": "kyle", "pages": 6, "offHours": 1}]
    }])
}

/// The web's Group by choices: the value sent and the word shown.
const GROUPS: [(&str, &str); 5] = [("severity", "Severity"), ("source", "Source"), ("team", "Team"), ("week", "Week"), ("asset", "Asset")];

/// The web's duration: "4 min", "1.5 h", "67 s".
fn duration(x: f64) -> String {
    if x == 0.0 {
        "—".into()
    } else if x < 90.0 {
        format!("{} s", x.round())
    } else if x < 5400.0 {
        format!("{} min", (x / 60.0).round())
    } else if x < 172_800.0 {
        format!("{:.1} h", x / 3600.0)
    } else {
        format!("{:.1} days", x / 86400.0)
    }
}

/// The page as the web's: Group by in the heading, the times table (the
/// total, then each group), then On-Call Load.
pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{one, row, sec, t, table, Cx};
    let v = p.items.first().cloned().unwrap_or(Value::Null);
    let at = p.tab.clamp(0, GROUPS.len() as i32 - 1) as usize;
    let f = |g: &Value, k: &str| duration(g[k].as_f64().unwrap_or(0.0));
    let mut rows = vec![];
    if v["total"].is_object() {
        rows.push(&v["total"]);
    }
    rows.extend(list(&v, "groups"));
    let rows = rows
        .into_iter()
        .map(|g| {
            let key = s(g, "group");
            row(vec![
                t(if key.is_empty() { "—".to_string() } else { key.into_owned() }).bold(),
                t(n(g, "count").to_string()),
                t(f(g, "mtta")),
                t(f(g, "medianTta")),
                t(f(g, "p90Tta")),
                t(f(g, "mttr")),
                t(f(g, "medianTtr")),
                t(f(g, "p90Ttr")),
            ])
        })
        .collect();
    let times = table(
        sec("ir-times", 0, "Time to Acknowledge and Resolve"),
        &[GROUPS[at].0, "Incidents", "MTTA", "Median TTA", "p90 TTA", "MTTR", "Median TTR", "p90 TTR"],
        &[1.2, 1.1, 1.0, 1.4, 1.2, 1.0, 1.4, 1.0],
        rows,
    );
    let mut load = sec("ir-load", 2, "On-Call Load");
    let people = list(&v, "people");
    let line = |text: String| {
        let mut r = row(vec![t(text)]);
        r.kind = 24;
        r
    };
    let mut lines: Vec<_> =
        people.iter().map(|x| line(format!("{}: {} pages, {} outside 08:00–20:00 UTC", s(x, "username"), n(x, "pages"), n(x, "offHours")))).collect();
    if lines.is_empty() {
        lines.push(line("No pages".into()));
    }
    load.rows = super::model(lines);
    crate::panels::show(st, "incident-reports", "Last 30 days", vec![], vec![one(times), one(load)]);
    st.set_kube_head_label("Group by".into());
    st.set_kube_head_options(super::model(GROUPS.iter().map(|g| slint::SharedString::from(g.1)).collect()));
    st.set_kube_head_at(at as i32);
}

/// Group by: the report again, grouped by the choice.
pub fn pick(app: &crate::App, id: &str, i: i32) {
    if id == "head" {
        if let Some(ui) = app.ui.upgrade() {
            slint::ComponentHandle::global::<crate::AppState>(&ui).set_list_tab(i);
        }
        app.ops_tab(i);
    }
}

const COLUMNS: &[(&str, f32)] = &[("Group", 200.0), ("Incidents", 80.0), ("To Acknowledge", 140.0), ("90%", 90.0), ("To Resolve", 150.0), ("90%", 100.0)];

const fn by(query: &'static [(&'static str, &'static str)]) -> Tab {
    Tab {
        path: "/api/incidents/reports",
        query,
        items: Items::With(whole),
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
    tab_names: &[],
    tabs: &[by(&[("groupBy", "severity")]), by(&[("groupBy", "source")]), by(&[("groupBy", "team")]), by(&[("groupBy", "week")]), by(&[("groupBy", "asset")])],
    web: "/#Incident%20reports",
    live: "api:/incidents",
    hint: "The last 30 days · other ranges are in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn durations_as_the_web() {
        assert_eq!(
            (duration(67.0), duration(240.0), duration(9720.0), duration(164_160.0), duration(0.0)),
            ("67 s".into(), "4 min".into(), "2.7 h".into(), "45.6 h".into(), "—".to_string())
        );
    }

    #[test]
    fn group_names_survive_the_secret_filter() {
        let mut v = whole(json!({"total": {"key": "", "count": 2}, "groups": [{"key": "SEV1", "count": 2}]})).remove(0);
        super::super::catalog::scrub(&mut v);
        assert_eq!(s(&v["groups"][0], "group"), "SEV1");
    }

    #[test]
    fn groups_after_the_total() {
        let g = groups(json!({"total": {"count": 2}, "groups": [{"key": "High", "count": 2}]}));
        assert_eq!((s(&g[0], "key"), s(&g[1], "id")), ("All Incidents".into(), "High".into()));
        assert_eq!((span(150), span(5400), span(97_200)), ("2 min".into(), "1 h 30 min".into(), "1 d 3 h".into()));
    }
}
