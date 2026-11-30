//! Metrics Browser (Observe), as the web's page: search the metric names,
//! read what is known about one (its type and labels), see it over the
//! range and broken down by its labels as small multiples, and, for
//! administrators, the cardinality. Querying with PromQL is Explore's, a
//! rich editor, in the embedded web view.

use std::rc::Rc;
use std::sync::Mutex;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::chart::{frames, series_of, Plot};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::kube::tabs::input;
use crate::kube::{row, sec, t, Cx};
use crate::TableCell;

/// The source, the chosen metric and what is typed in Search metrics.
struct View {
    uid: String,
    metric: String,
    search: String,
}

static VIEW: Mutex<View> = Mutex::new(View { uid: String::new(), metric: String::new(), search: String::new() });

fn view() -> (String, String, String) {
    VIEW.lock().map(|v| (v.uid.clone(), v.metric.clone(), v.search.clone())).unwrap_or_default()
}

fn set_view(f: impl FnOnce(&mut View)) {
    if let Ok(mut v) = VIEW.lock() {
        f(&mut v);
    }
}

/// The web's counterLike: names ending in _total, _count, _sum or _bucket.
fn counter_like(m: &str) -> bool {
    ["_total", "_count", "_sum", "_bucket"].iter().any(|e| m.ends_with(e))
}

/// The expression drawn: a counter as its per-second rate.
fn base(m: &str) -> String {
    if counter_like(m) {
        format!("rate({m}[5m])")
    } else {
        m.to_string()
    }
}

fn kind_of(m: &str) -> &'static str {
    if m.ends_with("_bucket") {
        "Histogram bucket"
    } else if m.ends_with("_total") {
        "Counter"
    } else if m.ends_with("_count") || m.ends_with("_sum") {
        "Summary or histogram part"
    } else {
        "Unknown (likely a gauge)"
    }
}

fn metric_sources(all: &Value) -> Vec<Value> {
    arr(all).into_iter().filter(|d| s(d, "queryLanguage").eq_ignore_ascii_case("promql")).collect()
}

/// The overall line: the sum of the metric (or of its rate).
fn overall_body(uid: &str, metric: &str) -> Value {
    let (from, to) = super::obstime::get("metrics");
    json!({ "from": from, "to": to, "queries": [{ "refId": "A", "datasource": { "uid": uid }, "expr": format!("sum({})", base(metric)), "legendFormat": metric }] })
}

/// The small multiples: one panel per label, the top 8 values each.
fn panels_body(uid: &str, metric: &str, labels: &[String]) -> Value {
    let (from, to) = super::obstime::get("metrics");
    let b = base(metric);
    let panels: Vec<Value> = labels
        .iter()
        .map(|l| {
            json!({ "id": l, "maxDataPoints": 200, "queries": [{
                "refId": "A", "datasource": { "uid": uid },
                "expr": format!("topk(8, sum by ({l}) ({b}))"), "legendFormat": format!("{{{{{l}}}}}"),
            }] })
        })
        .collect();
    json!({ "from": from, "to": to, "panels": panels })
}

/// The labels with a few values break the metric down best: 2 to 50
/// values, fewest first, at most six.
fn breakdown(counts: &[(String, usize)]) -> Vec<String> {
    let mut useful: Vec<&(String, usize)> = counts.iter().filter(|(_, n)| *n > 1 && *n <= 50).collect();
    useful.sort_by_key(|(_, n)| *n);
    useful.into_iter().take(6).map(|(l, _)| l.clone()).collect()
}

fn strings(v: &Value) -> Vec<String> {
    arr(v).iter().filter_map(|x| x.as_str().map(str::to_string)).collect()
}

fn counts_of(x: &Value) -> Vec<(String, usize)> {
    arr(&x["counts"]).iter().map(|p| (p[0].as_str().unwrap_or_default().to_string(), p[1].as_u64().unwrap_or(0) as usize)).collect()
}

fn cardinality_path(metric: &str) -> String {
    if metric.is_empty() {
        "/observe/cardinality".into()
    } else {
        format!("/observe/cardinality?metric={}", crate::search::encode(metric))
    }
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let sources = client.call("GET", "/api/observe/datasources", &[], None).await.unwrap_or(Value::Null);
    let promql = metric_sources(&sources);
    let (mut uid, metric, _) = view();
    if uid.is_empty() {
        uid = "wmi-metrics".into();
    }
    if !promql.is_empty() && !promql.iter().any(|d| s(d, "uid") == uid) {
        uid = s(&promql[0], "uid").into_owned();
    }
    let meta = |q: String| format!("/api/observe/datasources/{}/metadata?{q}", crate::search::encode(&uid));
    let mut error = String::new();
    let names = match client.call("GET", &meta("what=metrics".into()), &[], None).await {
        Ok(v) => strings(&v),
        Err(e) => {
            error = e.to_string();
            vec![]
        }
    };
    let (mut counts, mut detail_error) = (vec![], String::new());
    let (mut overall, mut breakdowns, mut labels) = (Value::Null, Value::Null, vec![]);
    if !metric.is_empty() {
        let m = crate::search::encode(&metric);
        match client.call("GET", &meta(format!("what=labels&match={m}")), &[], None).await {
            Ok(v) => {
                for l in strings(&v).into_iter().filter(|l| l != "__name__") {
                    let q = format!("what=values&label={}&match={m}", crate::search::encode(&l));
                    let n = client.call("GET", &meta(q), &[], None).await.map(|v| arr(&v).len()).unwrap_or(0);
                    counts.push((l, n));
                }
            }
            Err(e) => detail_error = e.to_string(),
        }
        overall =
            client.call("POST", "/api/observe/query", &[], Some(overall_body(&uid, &metric))).await.unwrap_or_else(|e| json!({ "chartError": e.to_string() }));
        labels = breakdown(&counts);
        if !labels.is_empty() {
            breakdowns = client
                .call("POST", "/api/observe/query", &[], Some(panels_body(&uid, &metric, &labels)))
                .await
                .unwrap_or_else(|e| json!({ "chartError": e.to_string() }));
        }
    }
    let (cardinality, card_error) = match client.call("GET", &format!("/api{}", cardinality_path(&metric)), &[], None).await {
        Ok(v) => (v, String::new()),
        Err(e) => (Value::Null, e.to_string()),
    };
    json!({
        "sources": promql, "uid": uid, "names": names, "metric": metric, "error": error,
        "counts": counts.iter().map(|(l, n)| json!([l, n])).collect::<Vec<_>>(), "labels": labels, "detailError": detail_error,
        "overall": overall, "breakdowns": breakdowns, "cardinality": cardinality, "cardError": card_error,
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let (_, metric, _) = view();
    let uid = "wmi-metrics";
    let meta = format!("/observe/datasources/{uid}/metadata");
    let names = strings(&d[format!("{meta}?what=metrics").as_str()]);
    let mut counts = vec![];
    let (mut overall, mut breakdowns, mut labels) = (Value::Null, Value::Null, vec![]);
    if !metric.is_empty() {
        for l in strings(&d[format!("{meta}?what=labels&match={metric}").as_str()]).into_iter().filter(|l| l != "__name__") {
            let n = arr(&d[format!("{meta}?what=values&label={l}&match={metric}").as_str()]).len();
            counts.push((l, n));
        }
        overall = d[format!("/observe/query#sum({})", base(&metric)).as_str()].clone();
        labels = breakdown(&counts);
        if !labels.is_empty() {
            breakdowns = d["/observe/query#panels"].clone();
        }
    }
    json!({
        "sources": metric_sources(&d["/observe/datasources"]), "uid": uid, "names": names, "metric": metric, "error": "",
        "counts": counts.iter().map(|(l, n)| json!([l, n])).collect::<Vec<_>>(), "labels": labels, "detailError": "",
        "overall": overall, "breakdowns": breakdowns, "cardinality": d[cardinality_path(&metric).as_str()], "cardError": "",
    })
}

/// Names that match what is typed, as the web's filter.
fn shown(names: &[String], search: &str) -> Vec<String> {
    let q = search.to_lowercase();
    names.iter().filter(|n| q.is_empty() || n.to_lowercase().contains(&q)).cloned().collect()
}

/// A number as the web's toLocaleString: 12,345.
fn grouped(n: u64) -> String {
    let d = n.to_string();
    let mut out = String::new();
    for (i, c) in d.chars().enumerate() {
        if i > 0 && (d.len() - i) % 3 == 0 {
            out.push(',');
        }
        out.push(c);
    }
    out
}

/// A panel of one muted line.
fn muted(id: &str, title: &str, text: &str) -> crate::KSec {
    let mut k = sec(id, 2, title);
    let mut r = row(vec![t(text)]);
    r.kind = 36;
    k.rows = super::model(vec![r]);
    k
}

fn plot(resp: &Value, panel: Option<&str>) -> Plot {
    let (frames, mut error) = frames(resp, panel);
    if let Some(e) = resp["chartError"].as_str() {
        error = e.to_string();
    }
    let series = series_of(frames);
    if series.is_empty() && error.is_empty() {
        error = "No data in this range.".into();
    }
    let (start, end) = super::obstime::ends("metrics");
    Plot { title: String::new(), series, bars: false, note: error, start, end, ..Default::default() }
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (_, x) = data(p);
    let (_, chosen, search) = view();
    let admin = super::is_admin(st);
    st.set_list_crumbs(crate::kube::strings(&["Observe".into(), "Metrics Browser".into()]));
    st.set_list_title(METRICS.title.into());
    let mut bands = vec![];
    if !s(&x, "error").is_empty() {
        bands.push(crate::kube::one(crate::kube::notice(&s(&x, "error"), 3)));
    }
    // Metrics: the names, searched; the chosen one marked.
    let names = strings(&x["names"]);
    let list = shown(&names, &search);
    let mut left = if list.is_empty() {
        muted("mt-metrics", "Metrics", "No metric matches.")
    } else {
        // The web's namelist: names centred, the chosen one raised.
        let rows: Vec<crate::KRow> = list
            .iter()
            .take(500)
            .map(|n| {
                let mut r = row(vec![t(n.clone())]);
                r.kind = 39;
                r.on = *n == chosen;
                r
            })
            .collect();
        let mut k = sec("mt-metrics", 2, "Metrics");
        k.rows = super::model(rows);
        k
    };
    left.meta = format!("{} of {}", list.len(), names.len()).into();
    // The source (when there are several) over the search, a row each.
    let sources = arr(&x["sources"]);
    let mut bar = vec![];
    if sources.len() > 1 {
        let opts: Vec<String> = sources.iter().map(|d| s(d, "name").into_owned()).collect();
        let at = sources.iter().position(|d| s(d, "uid") == s(&x, "uid")).unwrap_or(0);
        bar.push(crate::kube::tabs::choose("", &opts, at, ""));
    }
    bar.push(input("Search metrics", &search, "node_cpu", ""));
    left.bar = super::model(bar);
    left.cols = 1;
    if list.len() > 500 {
        left.footer = "The first 500 are listed; search to narrow.".into();
    }
    // The chosen metric, or a word on choosing one.
    let metric = s(&x, "metric").into_owned();
    let mut right = vec![];
    if metric.is_empty() {
        right.push(muted("mt-choose", "Choose a Metric", "Pick a metric on the left to see its labels and breakdowns."));
    } else {
        let counts = counts_of(&x);
        let labels = strings(&x["labels"]);
        let mut detail = sec("mt-detail", 1, &metric);
        detail.meta = if counter_like(&metric) { "Counter: shown as a per-second rate" } else { "Shown as the raw value" }.into();
        detail.actions = super::model(vec![crate::kube::act("mt-explore", "Open in Explore", false)]);
        detail.error = s(&x, "detailError").into_owned().into();
        let known = if counts.is_empty() { "Unknown".to_string() } else { counts.iter().map(|(l, n)| format!("{l} ({n})")).collect::<Vec<_>>().join(", ") };
        detail.rows = super::model(vec![row(vec![t("Type").sub(kind_of(&metric)), t("Labels").sub(known)])]);
        detail.widths = super::model(vec![320.0]);
        if labels.is_empty() && !counts.is_empty() {
            detail.footer = "No label has between 2 and 50 values to break down by.".into();
        }
        // The overall chart in the same card, as the web's.
        detail.plot = super::chart::data(&plot(&x["overall"], None), 0.24);
        // By Label: a chart per label, two to a row, in the same card as the
        // web's.
        if !labels.is_empty() {
            let plots = labels
                .iter()
                .map(|l| {
                    let n = counts.iter().find(|c| c.0 == *l).map_or(0, |c| c.1);
                    // Half the card wide: its ticks spaced for that.
                    let mut p = super::chart::data_at(&plot(&x["breakdowns"], Some(l.as_str())), 0.45, 280.0);
                    p.title = format!("By {l}").into();
                    p.title_sub = format!("({n} values)").into();
                    p
                })
                .collect();
            detail.plots = super::model(plots);
            detail.legend = "By Label".into();
        }
        right.push(detail);
    }
    // Cardinality, for administrators: the metrics with most series beside
    // the labels with most values.
    if admin {
        let c = &x["cardinality"];
        let mut card = if c.is_object() {
            let ms: Vec<Value> = arr(&c["metrics"]).into_iter().take(20).collect();
            let ls: Vec<Value> = arr(&c["labels"]).into_iter().take(20).collect();
            let rows = (0..ms.len().max(ls.len()))
                .map(|i| {
                    let mut cells = match ms.get(i) {
                        Some(m) => {
                            let n = m["series"].as_u64().unwrap_or(0);
                            let num = if n > 10_000 { format!("{} High", grouped(n)) } else { grouped(n) };
                            vec![t(s(m, "name").into_owned()).link(), t(num).tone(21)]
                        }
                        None => vec![t(""), t("")],
                    };
                    match ls.get(i) {
                        Some(l) => cells.extend([t(s(l, "name").into_owned()), t(grouped(l["values"].as_u64().unwrap_or(0))).tone(21)]),
                        None => cells.extend([t(""), t("")]),
                    }
                    row(cells)
                })
                .collect();
            let of = if metric.is_empty() { "Label".to_string() } else { format!("Label of {metric}") };
            crate::kube::table(sec("mt-card", 0, "Cardinality"), &["Metric", "Series", of.as_str(), "Values"], &[0.34, 0.16, 0.34, 0.16], rows)
        } else {
            muted("mt-card", "Cardinality", "Measuring…")
        };
        card.meta = "Administrators".into();
        card.error = s(&x, "cardError").into_owned().into();
        right.push(card);
    }
    let last = right.pop().unwrap_or_else(|| sec("", 11, ""));
    let mut band = crate::kube::two_own(left, last, 0.3);
    band.parts = super::model(right);
    bands.push(band);
    crate::panels::show(st, "metrics", METRICS.description, vec![super::obstime::action("metrics")], bands);
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    super::obstime::header(app, "metrics", id)
}

fn choose(app: &crate::App, metric: String) {
    set_view(|v| v.metric = metric);
    again(app);
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((_, x)) = page_data(app) else { return };
    let r = row.max(0) as usize;
    match (sid, id) {
        ("mt-metrics", "link") => {
            let (_, _, search) = view();
            if let Some(m) = shown(&strings(&x["names"]), &search).get(r) {
                choose(app, m.clone());
            }
        }
        ("mt-card", "link") => {
            if let Some(m) = arr(&x["cardinality"]["metrics"]).get(r) {
                choose(app, s(m, "name").into_owned());
            }
        }
        (_, "mt-explore") => {
            let uid = s(&x, "uid").into_owned();
            let metric = s(&x, "metric").into_owned();
            super::obstime::open_explore("metrics", &uid, json!([{ "refId": "A", "datasource": { "uid": uid }, "expr": base(&metric) }]));
        }
        _ => {}
    }
}

pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    if (sid, id) != ("mt-metrics", "row-0") {
        return;
    }
    let Some((_, x)) = page_data(app) else { return };
    if let Some(d) = arr(&x["sources"]).get(i.max(0) as usize) {
        let uid = s(d, "uid").into_owned();
        set_view(|v| {
            v.uid = uid;
            v.metric.clear();
        });
        again(app);
    }
}

/// Search metrics filters the names already read.
pub fn edit(app: &crate::App, sid: &str, _row: i32, text: &str) {
    if sid == "mt-metrics" {
        set_view(|v| v.search = text.to_string());
        app.render();
    }
}

/// The demo's views: "pick" chooses http_requests_total.
pub fn demo_view(which: &str) {
    set_view(|v| {
        v.uid.clear();
        v.search.clear();
        v.metric = if which == "pick" { "http_requests_total".into() } else { String::new() };
    });
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static METRICS: Spec = Spec {
    slug: "metrics",
    crumb: "Observe › Metrics Browser",
    title: "Metrics Browser",
    description: "Find a metric, see its labels and how it breaks down",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/datasources",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Metric", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No metrics.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/observe/datasources"]]),
    }],
    web: "/#observe/metrics",
    live: "",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_queries_are_the_webs() {
        let (from, to) = super::super::obstime::get("metrics");
        assert_eq!(
            overall_body("wmi-metrics", "http_requests_total"),
            json!({ "from": from, "to": to, "queries": [{ "refId": "A", "datasource": { "uid": "wmi-metrics" }, "expr": "sum(rate(http_requests_total[5m]))", "legendFormat": "http_requests_total" }] })
        );
        assert_eq!(overall_body("wmi-metrics", "node_load1")["queries"][0]["expr"], json!("sum(node_load1)"));
        assert_eq!(
            panels_body("wmi-metrics", "http_requests_total", &["code".into()]),
            json!({ "from": from, "to": to, "panels": [{ "id": "code", "maxDataPoints": 200, "queries": [{
                "refId": "A", "datasource": { "uid": "wmi-metrics" },
                "expr": "topk(8, sum by (code) (rate(http_requests_total[5m])))", "legendFormat": "{{code}}" }] }] })
        );
        let counts = vec![("instance".to_string(), 1), ("handler".to_string(), 12), ("code".to_string(), 4), ("le".to_string(), 80)];
        assert_eq!(breakdown(&counts), vec!["code".to_string(), "handler".to_string()]);
        assert_eq!(kind_of("http_request_duration_seconds_bucket"), "Histogram bucket");
        assert_eq!(shown(&["node_cpu_seconds_total".into(), "up".into()], "CPU"), vec!["node_cpu_seconds_total".to_string()]);
        assert_eq!(grouped(1234567), "1,234,567");
        assert_eq!(cardinality_path("a:b"), "/observe/cardinality?metric=a%3Ab");
    }
}
