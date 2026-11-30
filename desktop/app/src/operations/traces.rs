//! Traces (Observe), as the web's page: services by rate, errors and
//! duration (RED) from the service graph, the calls between them, and
//! trace search. A trace's waterfall is a rich viewer: a found trace opens
//! in Explore in the embedded web view, as does the drawn service graph.

use std::rc::Rc;
use std::sync::Mutex;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::kube::tabs::{check, choose, input};
use crate::kube::{act, row, sec, t, Cx};
use crate::TableCell;

const UID: &str = "wmi-traces";

/// The search's fields, as the web's, and whether it was run.
#[derive(Clone, Default)]
struct Search {
    service: String,
    span: String,
    min: String,
    errors: bool,
    searched: bool,
}

static SEARCH: Mutex<Search> = Mutex::new(Search { service: String::new(), span: String::new(), min: String::new(), errors: false, searched: false });

fn search() -> Search {
    SEARCH.lock().map(|v| v.clone()).unwrap_or_default()
}

fn set_search(f: impl FnOnce(&mut Search)) {
    if let Ok(mut v) = SEARCH.lock() {
        f(&mut v);
    }
}

fn graph_body() -> Value {
    let (from, to) = super::obstime::get("traces");
    json!({ "from": from, "to": to, "queries": [{ "refId": "A", "datasource": { "uid": UID }, "queryType": "serviceMap" }] })
}

/// The search as the web sends it: its fields, then a limit of 50.
fn search_target(q: &Search) -> Value {
    json!({ "refId": "A", "datasource": { "uid": UID }, "serviceName": q.service, "spanName": q.span, "minDuration": q.min, "errorsOnly": q.errors, "limit": 50 })
}

fn search_body(q: &Search) -> Value {
    let (from, to) = super::obstime::get("traces");
    json!({ "from": from, "to": to, "queries": [search_target(q)] })
}

fn strings(v: &Value) -> Vec<String> {
    arr(v).iter().filter_map(|x| x.as_str().map(str::to_string)).collect()
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let q = search();
    let mut error = String::new();
    let services = match client.call("GET", &format!("/api/observe/datasources/{UID}/metadata?what=services"), &[], None).await {
        Ok(v) => strings(&v),
        Err(e) => {
            error = e.to_string();
            vec![]
        }
    };
    let graph = match client.call("POST", "/api/observe/query", &[], Some(graph_body())).await {
        Ok(v) => v,
        Err(e) => {
            error = e.to_string();
            Value::Null
        }
    };
    let found = if q.searched {
        match client.call("POST", "/api/observe/query", &[], Some(search_body(&q))).await {
            Ok(v) => v,
            Err(e) => {
                error = e.to_string();
                Value::Null
            }
        }
    } else {
        Value::Null
    };
    json!({ "services": services, "graph": graph, "found": found, "error": error })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let q = search();
    json!({
        "services": d[format!("/observe/datasources/{UID}/metadata?what=services").as_str()],
        "graph": d["/observe/query#serviceMap"],
        "found": if q.searched { d["/observe/query#search"].clone() } else { Value::Null },
        "error": "",
    })
}

// ---- Reading the frames -------------------------------------------------------------

/// Every frame of an answer, in refId order, as the web's framesOf.
fn all_frames(v: &Value) -> Vec<Value> {
    let Some(results) = v["results"].as_object() else { return vec![] };
    let mut keys: Vec<&String> = results.keys().collect();
    keys.sort();
    keys.iter().flat_map(|k| arr(&results[k.as_str()]["frames"])).collect()
}

/// A frame's column by name, as the web's fieldOf.
fn column(frame: &Value, name: &str) -> Vec<Value> {
    frame["fields"].as_array().and_then(|f| f.iter().find(|x| x["name"] == name)).map(|x| arr(&x["values"])).unwrap_or_default()
}

/// The web's Number(): a number, or one in words; None when it is not one.
fn number(v: Option<&Value>) -> Option<f64> {
    let n = match v {
        Some(Value::Number(x)) => x.as_f64(),
        Some(Value::String(t)) => t.trim().parse::<f64>().ok(),
        Some(Value::Null) => Some(0.0),
        _ => None,
    };
    n.filter(|x| x.is_finite())
}

/// One service's requests, errors and slowest p95.
#[derive(Debug, PartialEq)]
struct Red {
    service: String,
    requests: f64,
    errors: f64,
    p95: Option<f64>,
}

/// The web's red: counts per service from the edges into it and the
/// slowest p95 of those, or from the nodes when there are no edges; most
/// requests first.
fn red(frames: &[Value], services: &[String]) -> Vec<Red> {
    let edges = frames.iter().find(|f| f["name"] == "edges" || f["meta"]["type"] == "node-graph-edges");
    let nodes = frames.iter().find(|f| f["name"] == "nodes" || f["meta"]["type"] == "node-graph-nodes");
    let mut out: Vec<Red> = services.iter().map(|s| Red { service: s.clone(), requests: 0.0, errors: 0.0, p95: None }).collect();
    let at = |out: &mut Vec<Red>, name: &str| -> usize {
        match out.iter().position(|r| r.service == name) {
            Some(i) => i,
            None => {
                out.push(Red { service: name.to_string(), requests: 0.0, errors: 0.0, p95: None });
                out.len() - 1
            }
        }
    };
    let text = |v: &Value| v.as_str().map(str::to_string).unwrap_or_else(|| v.to_string());
    if let Some(e) = edges {
        let (target, reqs, errs, p95) = (column(e, "target"), column(e, "mainstat"), column(e, "secondarystat"), column(e, "detail__p95_ms"));
        for (i, tg) in target.iter().enumerate() {
            let k = at(&mut out, &text(tg));
            out[k].requests += number(reqs.get(i)).unwrap_or(0.0);
            out[k].errors += number(errs.get(i)).unwrap_or(0.0);
            if let Some(p) = p95.get(i).and_then(|x| if x.is_null() { None } else { number(Some(x)) }) {
                out[k].p95 = Some(out[k].p95.unwrap_or(0.0).max(p));
            }
        }
    } else if let Some(nd) = nodes {
        let (ids, main, rate) = (column(nd, "id"), column(nd, "mainstat"), column(nd, "arc__errors"));
        for (i, id) in ids.iter().enumerate() {
            let n = number(main.get(i)).unwrap_or(0.0);
            let k = at(&mut out, &text(id));
            out[k] = Red { service: text(id), requests: n, errors: (n * number(rate.get(i)).unwrap_or(0.0)).round(), p95: None };
        }
    }
    out.sort_by(|a, b| b.requests.total_cmp(&a.requests));
    out
}

/// The web's durationText: a span of milliseconds briefly.
fn duration_text(ms: Option<f64>) -> String {
    match ms {
        Some(ms) if ms.is_finite() => {
            if ms < 1.0 {
                format!("{:.0} µs", ms * 1000.0)
            } else if ms < 1000.0 {
                if ms < 10.0 {
                    format!("{ms:.1} ms")
                } else {
                    format!("{ms:.0} ms")
                }
            } else if ms < 60_000.0 {
                format!("{:.2} s", ms / 1000.0)
            } else {
                format!("{:.1} min", ms / 60_000.0)
            }
        }
        _ => "Unknown".into(),
    }
}

/// A value as the web's cellText.
fn cell_text(v: &Value) -> String {
    match v {
        Value::Null => String::new(),
        Value::String(x) => x.clone(),
        Value::Number(x) => match x.as_i64() {
            Some(i) => i.to_string(),
            None => x.as_f64().map(|f| format!("{}", (f * 1e6).round() / 1e6)).unwrap_or_default(),
        },
        Value::Bool(b) => b.to_string(),
        other => other.to_string(),
    }
}

/// Epoch milliseconds as the viewer's local date and time.
fn started(v: Option<&Value>) -> String {
    let ms = number(v).unwrap_or(0.0);
    if ms <= 0.0 {
        return "Unknown".into();
    }
    match jiff::Timestamp::from_millisecond(ms as i64) {
        Ok(ts) => crate::rows::short_time(&ts.to_string()),
        Err(_) => "Unknown".into(),
    }
}

/// One call between services on the graph.
struct Call {
    from: String,
    to: String,
    requests: f64,
    errors: f64,
}

/// A count as the web's graph shows it: whole numbers without a point.
fn count_text(v: f64) -> String {
    // No minus on a zero (a sum of nothing is -0).
    let v = if v == 0.0 { 0.0 } else { v };
    if v.fract() == 0.0 {
        format!("{v:.0}")
    } else {
        format!("{v:.1}")
    }
}

/// The web's service graph laid out: a column per call depth (273px
/// apart), each column's services 177px apart and centred, circles of
/// radius 48 holding the requests they receive, a red arc for their error
/// share, and arrows labelled "requests · errors". Each column keeps the
/// order of order (the nodes frame's ids), then of the calls, as the web's.
fn service_graph(mut k: crate::KSec, calls: &[Call], order: &[String]) -> crate::KSec {
    const R: f64 = 48.0;
    const DX: f64 = 273.0;
    const DY: f64 = 177.0;
    const SIDE: f64 = 70.0;
    const TOP: f64 = 60.0;
    let mut names: Vec<String> = order.to_vec();
    for c in calls {
        for n in [&c.from, &c.to] {
            if !names.contains(n) {
                names.push(n.clone());
            }
        }
    }
    // Depth: the longest chain of calls into a service (cycles stop growing).
    let mut depth = vec![0usize; names.len()];
    for _ in 0..names.len() {
        let mut moved = false;
        for c in calls {
            let (a, b) = (names.iter().position(|n| *n == c.from), names.iter().position(|n| *n == c.to));
            if let (Some(a), Some(b)) = (a, b) {
                if a != b && depth[b] < depth[a] + 1 && depth[a] + 1 < names.len() {
                    depth[b] = depth[a] + 1;
                    moved = true;
                }
            }
        }
        if !moved {
            break;
        }
    }
    let deepest = depth.iter().copied().max().unwrap_or(0);
    let columns: Vec<Vec<usize>> = (0..=deepest).map(|d| (0..names.len()).filter(|&i| depth[i] == d).collect()).collect();
    let most = columns.iter().map(Vec::len).max().unwrap_or(1).max(1) as f64;
    let gh = TOP + 2.0 * R + (most - 1.0) * DY + 50.0;
    let gw = 2.0 * (SIDE + R) + deepest as f64 * DX;
    let mut at = vec![(0.0, 0.0); names.len()];
    for (d, col) in columns.iter().enumerate() {
        let n = col.len() as f64;
        for (j, &i) in col.iter().enumerate() {
            at[i] = (SIDE + R + d as f64 * DX, TOP + R + (j as f64 + (most - n) / 2.0) * DY);
        }
    }
    let nodes = names
        .iter()
        .enumerate()
        .map(|(i, name)| {
            let reqs: f64 = calls.iter().filter(|c| c.to == *name).map(|c| c.requests).sum();
            let errs: f64 = calls.iter().filter(|c| c.to == *name).map(|c| c.errors).sum();
            let (cx, cy) = at[i];
            let arc = if reqs > 0.0 && errs > 0.0 {
                // Clockwise from the top, at least a visible tick.
                let a = (errs / reqs * 360.0).clamp(3.0, 359.0).to_radians();
                let (ex, ey) = (cx + R * a.sin(), cy - R * a.cos());
                format!("M{cx:.1} {:.1} A{R} {R} 0 {} 1 {ex:.1} {ey:.1}", cy - R, u8::from(a > std::f64::consts::PI))
            } else {
                String::new()
            };
            crate::GNode { x: cx as f32, y: cy as f32, count: count_text(reqs).into(), name: name.as_str().into(), arc: arc.into() }
        })
        .collect::<Vec<_>>();
    let edges = calls
        .iter()
        .filter_map(|c| {
            let a = at[names.iter().position(|n| *n == c.from)?];
            let b = at[names.iter().position(|n| *n == c.to)?];
            let (dx, dy) = (b.0 - a.0, b.1 - a.1);
            let len = (dx * dx + dy * dy).sqrt();
            if len < 1.0 {
                return None;
            }
            let (ux, uy) = (dx / len, dy / len);
            let (sx, sy) = (a.0 + ux * (R + 6.0), a.1 + uy * (R + 6.0));
            let (tx, ty) = (b.0 - ux * (R + 8.0), b.1 - uy * (R + 8.0));
            let (bx, by) = (tx - ux * 14.0, ty - uy * 14.0);
            let (px, py) = (-uy, ux);
            // The words above the line's middle.
            let side = if py > 0.0 { -1.0 } else { 1.0 };
            let (mx, my) = ((sx + tx) / 2.0 + px * 14.0 * side, (sy + ty) / 2.0 + py * 14.0 * side);
            Some(crate::GEdge {
                line: format!("M{sx:.1} {sy:.1} L{bx:.1} {by:.1}").into(),
                head: format!("M{tx:.1} {ty:.1} L{:.1} {:.1} L{:.1} {:.1} Z", bx + px * 7.0, by + py * 7.0, bx - px * 7.0, by - py * 7.0).into(),
                label: format!("{} · {}", count_text(c.requests), count_text(c.errors)).into(),
                lx: mx as f32,
                ly: my as f32,
            })
        })
        .collect::<Vec<_>>();
    k.gnodes = super::model(nodes);
    k.gedges = super::model(edges);
    k.gw = gw as f32;
    k.gh = gh as f32;
    k
}

/// A panel of one muted line.
fn muted(id: &str, title: &str, text: &str) -> crate::KSec {
    let mut k = sec(id, 2, title);
    let mut r = row(vec![t(text)]);
    r.kind = 36;
    k.rows = super::model(vec![r]);
    k
}

/// The found traces' frame: the first with trace IDs, else the first.
fn found_frame(x: &Value) -> Option<Value> {
    let fr = all_frames(&x["found"]);
    fr.iter().find(|f| !column(f, "traceID").is_empty()).or(fr.first()).cloned()
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (_, x) = data(p);
    let q = search();
    st.set_list_crumbs(crate::kube::strings(&["Observe".into(), "Traces".into()]));
    st.set_list_title(TRACES.title.into());
    let mut bands = vec![];
    if !s(&x, "error").is_empty() {
        bands.push(crate::kube::one(crate::kube::notice(&s(&x, "error"), 3)));
    }
    let services = strings(&x["services"]);
    let graph = all_frames(&x["graph"]);
    let rows = red(&graph, &services);
    let seconds = super::obstime::span("traces").max(1) as f64;
    // Services: rate, errors and duration.
    let mut table = if rows.is_empty() {
        muted("tr-services", "Services", "No spans in this time range. Send OpenTelemetry traces to /otlp/v1/traces (see Ingestion).")
    } else {
        let body = rows
            .iter()
            .map(|r| {
                let rate = if r.requests > 0.0 { r.errors / r.requests } else { 0.0 };
                let errors = if r.requests == 0.0 {
                    t("Unknown").tone(31)
                } else if r.errors > 0.0 {
                    t(format!("{} ({:.1}%)", r.errors, rate * 100.0)).tone(if rate > 0.05 { 28 } else { 27 })
                } else {
                    t("None").tone(26)
                };
                row(vec![
                    t(r.service.clone()),
                    t(if r.requests > 0.0 { format!("{:.2}", r.requests / seconds) } else { "None called".into() }).tone(21),
                    errors,
                    t(duration_text(r.p95)).tone(21),
                    crate::KCell { light: true, ..t("Find Traces").link() },
                ])
            })
            .collect();
        // The web's roomier rows and its columns' shares.
        let mut k = crate::kube::table(
            sec("tr-services", 0, "Services"),
            &["Service", "Requests per second", "Errors", "p95 duration", ""],
            &[0.24, 0.2, 0.3, 0.12, 0.14],
            body,
        );
        k.roomy = true;
        k
    };
    table.meta = format!("{} seen", rows.len()).into();
    bands.push(crate::kube::one(table));
    // Service Graph: the calls between services, drawn as the web's graph.
    let edges = graph.iter().find(|f| f["name"] == "edges" || f["meta"]["type"] == "node-graph-edges");
    let mut map = match edges.filter(|e| !column(e, "source").is_empty()) {
        Some(e) => {
            let (src, dst, reqs, errs) = (column(e, "source"), column(e, "target"), column(e, "mainstat"), column(e, "secondarystat"));
            let calls: Vec<Call> = src
                .iter()
                .enumerate()
                .map(|(i, from)| Call {
                    from: cell_text(from),
                    to: dst.get(i).map(cell_text).unwrap_or_default(),
                    requests: reqs.get(i).and_then(|x| number(Some(x))).unwrap_or(0.0),
                    errors: errs.get(i).and_then(|x| number(Some(x))).unwrap_or(0.0),
                })
                .collect();
            let nodes = graph.iter().find(|f| f["name"] == "nodes" || f["meta"]["type"] == "node-graph-nodes");
            let order: Vec<String> = nodes.map(|n| column(n, "id").iter().map(cell_text).collect()).unwrap_or_default();
            service_graph(sec("tr-graph", 45, "Service Graph"), &calls, &order)
        }
        None => muted("tr-graph", "Service Graph", "No data in this range."),
    };
    map.meta = "Calls between services; the data table lists every edge".into();
    bands.push(crate::kube::one(map)); // Trace Search.
    let mut opts = vec!["Any service".to_string()];
    opts.extend(services.iter().cloned());
    let at = services.iter().position(|x| *x == q.service).map_or(0, |i| i + 1);
    let found = found_frame(&x);
    let mut finder = match (&found, x["found"].is_null()) {
        (_, true) => sec("tr-search", 2, "Trace Search"),
        (None, false) => muted("tr-search", "Trace Search", "No traces match."),
        (Some(f), false) if !column(f, "traceID").is_empty() => {
            let ids = column(f, "traceID");
            let col = |n: &str| column(f, n);
            let (start, svc, name, dur, spans, errs) = (col("start"), col("rootService"), col("rootName"), col("durationMs"), col("spans"), col("errors"));
            let body = ids
                .iter()
                .enumerate()
                .map(|(i, id)| {
                    let e = number(errs.get(i)).unwrap_or(0.0);
                    row(vec![
                        t(cell_text(id).chars().take(16).collect::<String>()).mono().link(),
                        t(started(start.get(i))),
                        t(svc.get(i).map(cell_text).unwrap_or_default()),
                        t(name.get(i).map(cell_text).unwrap_or_default()),
                        t(duration_text(number(dur.get(i)))).tone(21),
                        t(spans.get(i).map(cell_text).unwrap_or_default()).tone(21),
                        if e > 0.0 { t(format!("{e} failed")).tone(28) } else { t("None").tone(26) },
                    ])
                })
                .collect();
            let mut k = crate::kube::table(
                sec("tr-search", 0, "Trace Search"),
                &["Trace", "Started", "Root service", "Root span", "Duration", "Spans", "Errors"],
                &[0.15, 0.19, 0.14, 0.2, 0.1, 0.08, 0.14],
                body,
            );
            k.meta = format!("{} {} found", ids.len(), if ids.len() == 1 { "trace" } else { "traces" }).into();
            k
        }
        // Not a list of traces: the frame as a table, as the web's FrameTable.
        (Some(f), false) => {
            let fields = arr(&f["fields"]);
            let names: Vec<String> = fields.iter().map(|x| s(x, "name").into_owned()).collect();
            let n = fields.iter().map(|x| arr(&x["values"]).len()).max().unwrap_or(0);
            let body = (0..n.min(200)).map(|i| row(fields.iter().map(|x| t(cell_text(&x["values"][i]))).collect())).collect();
            let heads: Vec<&str> = names.iter().map(String::as_str).collect();
            crate::kube::table(sec("tr-search", 0, "Trace Search"), &heads, &vec![1.0; heads.len().max(1)], body)
        }
    };
    finder.actions = super::model(vec![act("tr-explore", "Open in Explore", false)]);
    finder.bar = super::model(vec![
        choose("Service", &opts, at, ""),
        input("Span name", &q.span, "", ""),
        input("Longer than", &q.min, "250ms", ""),
        check("Errors only", "", q.errors),
    ]);
    finder.bar_acts = super::model(vec![act("tr-find", "Search Traces", true)]);
    bands.push(crate::kube::one(finder));
    crate::panels::show(st, "traces", TRACES.description, vec![super::obstime::action("traces")], bands);
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    super::obstime::header(app, "traces", id)
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((_, x)) = page_data(app) else { return };
    let r = row.max(0) as usize;
    match (sid, id) {
        // Find Traces: search that service now.
        ("tr-services", "link") => {
            let rows = red(&all_frames(&x["graph"]), &strings(&x["services"]));
            if let Some(svc) = rows.get(r) {
                let name = svc.service.clone();
                set_search(|q| {
                    q.service = name;
                    q.searched = true;
                });
                again(app);
            }
        }
        (_, "tr-find") => {
            set_search(|q| q.searched = true);
            again(app);
        }
        ("tr-search", "toggle") => {
            set_search(|q| q.errors = !q.errors);
            app.render();
        }
        // A trace's waterfall is Explore's, in the embedded web view.
        ("tr-search", "link") => {
            let id = found_frame(&x).map(|f| column(&f, "traceID")).and_then(|ids| ids.get(r).map(cell_text)).unwrap_or_default();
            if !id.is_empty() {
                super::obstime::open_explore("traces", UID, json!([{ "refId": "A", "datasource": { "uid": UID }, "query": id }]));
            }
        }
        (_, "tr-explore") => super::obstime::open_explore("traces", UID, json!([search_target(&search())])),
        (_, "tr-graph-web") => app.open_web(TRACES.web),
        _ => {}
    }
}

pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    if (sid, id) != ("tr-search", "row-0") {
        return;
    }
    let Some((_, x)) = page_data(app) else { return };
    let name = if i <= 0 { String::new() } else { strings(&x["services"]).get(i as usize - 1).cloned().unwrap_or_default() };
    set_search(|q| q.service = name);
    app.render();
}

pub fn edit(_app: &crate::App, sid: &str, row: i32, text: &str) {
    if sid != "tr-search" {
        return;
    }
    set_search(|q| match row {
        1 => q.span = text.to_string(),
        2 => q.min = text.to_string(),
        _ => {}
    });
}

/// The demo's views: "search" shows the traces found.
pub fn demo_view(which: &str) {
    set_search(|q| *q = Search { searched: which == "search", ..Search::default() });
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static TRACES: Spec = Spec {
    slug: "traces",
    crumb: "Observe › Traces",
    title: "Traces",
    description: "Services by rate, errors and duration, how they call each other, and trace search",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/datasources",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Service", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No traces.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/observe/datasources"]]),
    }],
    web: "/#observe/traces",
    live: "api:/observe/storage",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_queries_are_the_webs() {
        let (from, to) = super::super::obstime::get("traces");
        assert_eq!(
            graph_body(),
            json!({ "from": from, "to": to, "queries": [{ "refId": "A", "datasource": { "uid": "wmi-traces" }, "queryType": "serviceMap" }] })
        );
        let q = Search { service: "api".into(), min: "250ms".into(), ..Search::default() };
        assert_eq!(
            search_body(&q),
            json!({ "from": from, "to": to, "queries": [{ "refId": "A", "datasource": { "uid": "wmi-traces" },
                "serviceName": "api", "spanName": "", "minDuration": "250ms", "errorsOnly": false, "limit": 50 }] })
        );
        let col = |name: &str, v: Value| json!({ "name": name, "values": v });
        let frames = vec![json!({ "name": "edges", "fields": [
            col("source", json!(["web", "api"])), col("target", json!(["api", "postgres"])),
            col("mainstat", json!([400, 1100])), col("secondarystat", json!([30, 0])), col("detail__p95_ms", json!([84.0, 3.0]))
        ] })];
        let rows = red(&frames, &["web".to_string()]);
        assert_eq!(rows[0], Red { service: "postgres".into(), requests: 1100.0, errors: 0.0, p95: Some(3.0) });
        assert_eq!(rows[1].service, "api");
        assert_eq!(rows[2], Red { service: "web".into(), requests: 0.0, errors: 0.0, p95: None });
        assert_eq!(duration_text(Some(84.0)), "84 ms");
        assert_eq!(duration_text(Some(1520.0)), "1.52 s");
        assert_eq!(duration_text(None), "Unknown");
    }
    #[test]
    fn lays_out_the_graph_as_the_web() {
        let call = |a: &str, b: &str, r: f64, e: f64| Call { from: a.into(), to: b.into(), requests: r, errors: e };
        let k = service_graph(
            sec("g", 45, "Service Graph"),
            &[call("web", "api", 14400.0, 86.0), call("web", "search", 5100.0, 0.0), call("api", "postgres", 39600.0, 0.0)],
            &[],
        );
        use slint::Model;
        let n: Vec<crate::GNode> = k.gnodes.iter().collect();
        // web alone in the first column, centred between api and search.
        assert_eq!(n[0].x, 118.0);
        assert_eq!(n[0].y, (n[1].y + n[2].y) / 2.0);
        assert_eq!(n[1].count.as_str(), "14400");
        assert!(!n[1].arc.is_empty() && n[2].arc.is_empty());
        assert_eq!(k.gedges.row_count(), 3);
        assert_eq!(k.gedges.row_data(0).unwrap().label.as_str(), "14400 · 86");
    }
}
