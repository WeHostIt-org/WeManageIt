//! Profiles (Observe), as the web's page: continuous profiles from the
//! Pyroscope add-on. The service, profile type, label filters and time
//! range are native, as are the timeline, the Top Table (each function's
//! Self and Total, or for Diff its share in each range and the change) and
//! the function search. The flame graph itself is the web's rich viewer
//! (zoom, hover, colours by package): Open the Flame Graph, or a function
//! in the table, opens it in the embedded web view with this view's state.
//! Single and Diff are the page's two tabs (0 and 1).

use std::cell::{Cell, RefCell};
use std::collections::HashMap;
use std::rc::Rc;
use std::sync::Mutex;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{arr, data, demo_data, page_data};
use crate::kube::tabs::{choose, input};
use crate::kube::{act, row, sec, t, Cx};

use crate::TableCell;

/// Lucide's plus, trash-2 and flame.
const PLUS: &str = "M5 12h14 M12 5v14";
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2 M10 11v6 M14 11v6";
const FLAME: &str = "M8.5 14.5A2.5 2.5 0 0 0 11 12c0-1.38-.5-2-1-3-1.072-2.143-.224-4.054 2-6 .5 2.5 2 4.9 4 6.5 2 1.6 3 3.5 3 5.5a7 7 0 1 1-14 0c0-1.153.433-2.294 1-3a2.5 2.5 0 0 0 2.5 2.5z";

/// The web's time presets: (label, from).
const PRESETS: [(&str, &str); 11] = [
    ("Last 5 minutes", "now-5m"),
    ("Last 15 minutes", "now-15m"),
    ("Last 30 minutes", "now-30m"),
    ("Last 1 hour", "now-1h"),
    ("Last 3 hours", "now-3h"),
    ("Last 6 hours", "now-6h"),
    ("Last 12 hours", "now-12h"),
    ("Last 24 hours", "now-24h"),
    ("Last 2 days", "now-2d"),
    ("Last 7 days", "now-7d"),
    ("Last 30 days", "now-30d"),
];

/// Functions the Top Table lists before Show All.
const LIMIT: usize = 100;

/// The page's state, as the web keeps it in the address. A Mutex: the
/// page's answers are read off the UI thread.
#[derive(Clone, PartialEq)]
struct State {
    service: String,
    /// A profile type id; empty picks CPU when there is one.
    kind: String,
    /// Label filters applied, and as being edited.
    filters: Vec<(String, String)>,
    draft: Vec<(String, String)>,
    /// The range's start (empty: now-1h) and end (empty: now).
    from: String,
    to: String,
    /// Search Functions.
    q: String,
    /// Show All in the Top Table.
    all: bool,
}

static STATE: Mutex<State> = Mutex::new(State {
    service: String::new(),
    kind: String::new(),
    filters: Vec::new(),
    draft: Vec::new(),
    from: String::new(),
    to: String::new(),
    q: String::new(),
    all: false,
});

thread_local! {
    /// The tab shown: 0 Single, 1 Diff.
    static TAB: Cell<i32> = const { Cell::new(0) };
    /// The Top Table's functions in the order shown.
    static SHOWN: RefCell<Vec<String>> = const { RefCell::new(Vec::new()) };
    /// The Timeline's window (epoch ms), for a range dragged across it.
    static WINDOW: Cell<(i64, i64)> = const { Cell::new((0, 0)) };
}

fn state() -> State {
    STATE.lock().map(|s| s.clone()).unwrap_or_else(|e| (*e.into_inner()).clone())
}

fn change(f: impl FnOnce(&mut State)) {
    if let Ok(mut s) = STATE.lock() {
        f(&mut s);
    }
}

fn to_of(st: &State) -> String {
    if st.to.is_empty() {
        "now".into()
    } else {
        st.to.clone()
    }
}

fn from_of(st: &State) -> String {
    if st.from.is_empty() {
        "now-1h".into()
    } else {
        st.from.clone()
    }
}

// ---- Selectors, ranges and requests (as profiles/state.ts and api.ts) ------------------

/// The web's selectorOf: empty when it selects everything.
pub(crate) fn selector_of(service: &str, filters: &[(String, String)]) -> String {
    let quote = |v: &str| serde_json::to_string(v).unwrap_or_default();
    let mut parts = vec![];
    if !service.is_empty() {
        parts.push(format!("service_name={}", quote(service)));
    }
    for (k, v) in filters {
        let k = k.trim();
        if !k.is_empty() && !v.is_empty() && k != "service_name" {
            parts.push(format!("{k}={}", quote(v)));
        }
    }
    if parts.is_empty() {
        String::new()
    } else {
        format!("{{{}}}", parts.join(", "))
    }
}

/// A time the API takes (now, now-6h, ms) as milliseconds.
fn to_ms(t: &str, now: i64) -> i64 {
    let t = t.trim();
    if t == "now" || t.is_empty() {
        return now;
    }
    if let Some(rel) = t.strip_prefix("now-") {
        let (n, unit) = rel.split_at(rel.len().saturating_sub(1));
        let ms = match unit {
            "s" => 1000,
            "m" => 60_000,
            "h" => 3_600_000,
            "d" => 86_400_000,
            "w" => 7 * 86_400_000,
            "M" => 30 * 86_400_000,
            "y" => 365 * 86_400_000,
            _ => 0,
        };
        return n.parse::<i64>().map(|n| now - n * ms).unwrap_or(now);
    }
    t.parse().unwrap_or(now)
}

/// The web's describeRange: a preset's words, or From to To.
fn describe(from: &str, to: &str) -> String {
    let words = |t: &str| match t.parse::<i64>() {
        Ok(ms) => super::wscommon::when(&crate::infra::iso(ms / 1000)),
        Err(_) => t.to_string(),
    };
    match PRESETS.iter().find(|p| p.1 == from) {
        Some(p) if to == "now" => p.0.to_string(),
        _ => format!("{} to {}", words(from), words(to)),
    }
}

/// An absolute side of a diff in words, as toLocaleString.
fn describe_ms(r: &(String, String)) -> String {
    let at = |ms: &str| super::wscommon::when(&crate::infra::iso(ms.parse::<i64>().unwrap_or(0) / 1000));
    format!("{} to {}", at(&r.0), at(&r.1))
}

/// The web's defaultDiff without a deploy: the two halves of the range.
fn halves(from: &str, to: &str, now_ms: i64) -> ((String, String), (String, String)) {
    let a = to_ms(from, now_ms);
    let z = to_ms(to, now_ms);
    let mid = a as f64 + (z - a) as f64 / 2.0;
    let ms = |n: f64| format!("{}", n.round() as i64);
    ((ms(a as f64), ms(mid)), (ms(mid), ms(z as f64)))
}

fn series_body(kind: &str, selector: &str, from: &str, to: &str) -> Value {
    json!({ "profileType": kind, "selector": selector, "from": from, "to": to })
}

fn flame_body(kind: &str, selector: &str, from: &str, to: &str) -> Value {
    json!({ "profileType": kind, "selector": selector, "from": from, "to": to, "maxNodes": 8192 })
}

fn diff_body(kind: &str, selector: &str, b: &(String, String), c: &(String, String)) -> Value {
    json!({
        "profileType": kind,
        "baseline": { "selector": selector, "from": b.0, "to": b.1 },
        "comparison": { "selector": selector, "from": c.0, "to": c.1 },
        "maxNodes": 8192,
    })
}

/// The web's bestType after the chosen one: CPU when there is one, else
/// the first.
fn best(types: &[Value], chosen: &str) -> Option<Value> {
    types
        .iter()
        .find(|t| !chosen.is_empty() && s(t, "id") == chosen)
        .or_else(|| types.iter().find(|t| s(t, "id").starts_with("process_cpu:cpu:")))
        .or_else(|| types.iter().find(|t| s(t, "label") == "CPU"))
        .or_else(|| types.first())
        .cloned()
}

async fn read(client: &wemanageit::Client, path: &str, q: &[(&str, &str)]) -> Result<Value, String> {
    client.call("GET", path, q, None).await.map_err(|e| e.to_string())
}

async fn send(client: &wemanageit::Client, path: &str, body: Value) -> Result<Value, String> {
    client.call("POST", path, &[], Some(body)).await.map_err(|e| e.to_string())
}

fn keep(out: &mut Value, key: &str, r: Result<Value, String>) {
    match r {
        Ok(v) => out[key] = v,
        Err(e) => out[format!("{key}Error").as_str()] = json!(e),
    }
}

fn scoped(st: &State) -> bool {
    st.filters.iter().any(|(k, v)| k.trim() == "wmi_environment" && !v.is_empty())
}

pub async fn extra(client: &wemanageit::Client, tab: i32) -> Value {
    let st = state();
    let from = from_of(&st);
    let to = to_of(&st);
    let mut out = json!({ "from": from });
    match read(client, "/api/observe/profiles/status", &[]).await {
        Ok(v) => out["status"] = v,
        Err(e) => {
            out["statusError"] = json!(e);
            return out;
        }
    }
    if out["status"]["store"]["installed"].as_bool() != Some(true) {
        return out;
    }
    let range = [("from", from.as_str()), ("to", to.as_str())];
    match read(client, "/api/observe/profiles/types", &range).await {
        Ok(v) => out["types"] = if v.is_array() { v } else { json!([]) },
        Err(e) => out["typesError"] = json!(e),
    }
    let others = selector_of("", &st.filters);
    let mut q = range.to_vec();
    if !others.is_empty() {
        q.push(("selector", others.as_str()));
    }
    match read(client, "/api/observe/profiles/labels/service_name/values", &q).await {
        Ok(v) => out["services"] = if v.is_array() { v } else { json!([]) },
        Err(e) => out["servicesError"] = json!(e),
    }
    if scoped(&st) {
        out["environments"] = read(client, "/api/environments", &[]).await.unwrap_or(json!([]));
    }
    let Some(kind) = best(&arr(&out["types"]), &st.kind) else { return out };
    let id = s(&kind, "id").into_owned();
    let selector = selector_of(&st.service, &st.filters);
    out["type"] = kind;
    out["selector"] = json!(selector);
    let series = send(client, "/api/observe/profiles/series", series_body(&id, &selector, &from, &to)).await;
    keep(&mut out, "series", series);
    if tab == 1 {
        let (b, c) = halves(&from, &to_of(&st), super::now() * 1000);
        let diff = send(client, "/api/observe/profiles/diff", diff_body(&id, &selector, &b, &c)).await;
        keep(&mut out, "diff", diff);
        out["sides"] = json!({ "baseline": [b.0, b.1], "comparison": [c.0, c.1] });
    } else {
        let flame = send(client, "/api/observe/profiles/flamegraph", flame_body(&id, &selector, &from, &to)).await;
        keep(&mut out, "flame", flame);
    }
    out
}

/// The demo's samples moved to end now.
fn rebased(series: &Value) -> Value {
    let mut v = series.clone();
    let last = arr(&v["series"]).iter().flat_map(|x| arr(&x["points"])).filter_map(|p| p[0].as_i64()).max().unwrap_or(0);
    let shift = super::now() * 1000 - last;
    if let Some(list) = v["series"].as_array_mut() {
        for x in list {
            if let Some(points) = x["points"].as_array_mut() {
                for p in points {
                    if let Some(at) = p[0].as_i64() {
                        p[0] = json!(at + shift);
                    }
                }
            }
        }
    }
    v
}

pub fn demo_extra(tab: i32) -> Value {
    let d = demo_data();
    let st = state();
    let from = from_of(&st);
    let types = d["/observe/profiles/types"].clone();
    let envs: Value = serde_json::from_str(include_str!("../environments-demo.json")).unwrap_or_default();
    let mut out = json!({
        "from": from,
        "status": d["/observe/profiles/status"],
        "types": types,
        "services": d["/observe/profiles/labels/service_name/values"],
        "environments": envs["environments"],
    });
    if let Some(kind) = best(&arr(&types), &st.kind) {
        out["type"] = kind;
        out["selector"] = json!(selector_of(&st.service, &st.filters));
        out["series"] = rebased(&d["/observe/profiles/series"]);
        if tab == 1 {
            let (b, c) = halves(&from, &to_of(&st), super::now() * 1000);
            out["sides"] = json!({ "baseline": [b.0, b.1], "comparison": [c.0, c.1] });
            out["diff"] = d["/observe/profiles/diff"].clone();
        } else {
            out["flame"] = d["/observe/profiles/flamegraph"].clone();
        }
    }
    out
}

// ---- The flame graph's numbers (as profiles/flame.ts) ----------------------------------

#[derive(Default)]
struct Node {
    label: String,
    total: f64,
    own: f64,
    total_r: f64,
    parent: Option<usize>,
    children: Vec<usize>,
}

struct Layout {
    boxes: Vec<Node>,
    roots: Vec<usize>,
    diff: bool,
    total: f64,
    total_r: f64,
    unit: String,
}

/// The web's layout: the API's depth-first nodes as a tree.
fn layout(d: &Value) -> Layout {
    let nodes = arr(&d["nodes"]);
    let diff = nodes.iter().any(|n| n.get("totalRight").is_some());
    let num = |v: &Value| v.as_f64().unwrap_or(0.0);
    let mut boxes: Vec<Node> = vec![];
    let mut stack: Vec<usize> = vec![];
    let mut roots = vec![];
    for n in &nodes {
        let level = (n["level"].as_u64().unwrap_or(0) as usize).min(stack.len());
        stack.truncate(level);
        let i = boxes.len();
        let parent = stack.last().copied();
        boxes.push(Node {
            label: s(n, "label").into_owned(),
            total: num(&n["total"]),
            own: num(&n["self"]),
            total_r: num(&n["totalRight"]),
            parent,
            children: vec![],
        });
        match parent {
            Some(p) => boxes[p].children.push(i),
            None => roots.push(i),
        }
        stack.push(i);
    }
    let total = d["total"].as_f64().filter(|t| *t != 0.0).unwrap_or_else(|| roots.iter().map(|r| boxes[*r].total).sum());
    let total_r = d["totalRight"].as_f64().unwrap_or_else(|| roots.iter().map(|r| boxes[*r].total_r).sum());
    Layout { boxes, roots, diff, total, total_r, unit: s(d, "unit").into_owned() }
}

#[derive(Default, Clone, Debug)]
struct TopRow {
    label: String,
    own: f64,
    total: f64,
    total_r: f64,
}

/// The web's topFunctions: Self and Total per function, a recursive one's
/// Total counted once, at its outermost call; the root "total" left out.
fn top(l: &Layout) -> Vec<TopRow> {
    fn walk(l: &Layout, i: usize, open: &mut HashMap<String, usize>, rows: &mut Vec<TopRow>, at: &mut HashMap<String, usize>) {
        let b = &l.boxes[i];
        let r = *at.entry(b.label.clone()).or_insert_with(|| {
            rows.push(TopRow { label: b.label.clone(), ..Default::default() });
            rows.len() - 1
        });
        rows[r].own += b.own;
        if open.get(&b.label).copied().unwrap_or(0) == 0 {
            rows[r].total += b.total;
            rows[r].total_r += b.total_r;
        }
        *open.entry(b.label.clone()).or_insert(0) += 1;
        for c in &b.children {
            walk(l, *c, open, rows, at);
        }
        if let Some(n) = open.get_mut(&b.label) {
            *n -= 1;
        }
    }
    let mut rows = vec![];
    let mut at = HashMap::new();
    for &r in &l.roots {
        if l.boxes[r].label == "total" {
            for &c in &l.boxes[r].children {
                walk(l, c, &mut HashMap::new(), &mut rows, &mut at);
            }
        } else {
            walk(l, r, &mut HashMap::new(), &mut rows, &mut at);
        }
    }
    rows
}

/// The web's matching: how many frames name q, and the value they cover
/// (counted once where matches nest).
fn matching(l: &Layout, q: &str) -> (usize, f64) {
    let needle = q.trim().to_lowercase();
    let mut hit = vec![false; l.boxes.len()];
    let (mut n, mut total) = (0, 0.0);
    if needle.is_empty() {
        return (0, 0.0);
    }
    for (i, b) in l.boxes.iter().enumerate() {
        if !b.label.to_lowercase().contains(&needle) {
            continue;
        }
        hit[i] = true;
        n += 1;
        let mut p = b.parent;
        let mut inside = false;
        while let Some(a) = p {
            if hit[a] {
                inside = true;
                break;
            }
            p = l.boxes[a].parent;
        }
        if !inside {
            total += b.total;
        }
    }
    (n, total)
}

/// Grafana's getDecimalsForValue.
fn decimals(v: f64) -> usize {
    if v == 0.0 || !v.is_finite() {
        return 0;
    }
    let log10 = (v.abs().ln() / std::f64::consts::LN_10).floor();
    let mut dec = -log10 + 1.0;
    if v / 10f64.powf(-dec) > 2.25 {
        dec += 1.0;
    }
    dec.max(0.0) as usize
}

fn fixed(v: f64) -> String {
    format!("{:.*}", decimals(v), v)
}

fn scaled(mut v: f64, factor: f64, units: &[&str]) -> String {
    let mut step = 0;
    while v.abs() >= factor && step + 1 < units.len() {
        v /= factor;
        step += 1;
    }
    format!("{}{}", fixed(v), units[step])
}

/// The web's formatProfileValue: nanoseconds as a duration, bytes in IEC
/// units, counts as numbers.
fn value(v: f64, unit: &str) -> String {
    match unit {
        "nanoseconds" | "ns" => {
            let a = v.abs();
            let (x, u) = if a < 1e3 {
                (v, " ns")
            } else if a < 1e6 {
                (v / 1e3, " µs")
            } else if a < 1e9 {
                (v / 1e6, " ms")
            } else if a < 6e10 {
                (v / 1e9, " s")
            } else if a < 3.6e12 {
                (v / 6e10, " min")
            } else if a < 8.64e13 {
                (v / 3.6e12, " hour")
            } else {
                (v / 8.64e13, " day")
            };
            format!("{}{u}", fixed(x))
        }
        "bytes" => scaled(v, 1024.0, &[" B", " KiB", " MiB", " GiB", " TiB", " PiB"]),
        _ if v < 1000.0 => format!("{v:.0}"),
        _ => scaled(v, 1000.0, &["", " K", " Mil", " Bil", " Tri", " Quadr"]),
    }
}

fn share(part: f64, whole: f64) -> String {
    if whole > 0.0 {
        let r = part / whole;
        format!("{:.*}%", if r < 0.001 { 3 } else { 2 }, r * 100.0)
    } else {
        "0%".into()
    }
}

fn share_change(r: &TopRow, l: &Layout) -> f64 {
    let left = if l.total > 0.0 { r.total / l.total } else { 0.0 };
    let right = if l.total_r > 0.0 { r.total_r / l.total_r } else { 0.0 };
    right - left
}

/// The web's changeText.
fn change_text(change: f64) -> String {
    let pp = change * 100.0;
    if pp.abs() < 0.1 {
        return "About the same".into();
    }
    format!("{}{:.2} points ({} in Comparison)", if pp > 0.0 { "+" } else { "−" }, pp.abs(), if pp > 0.0 { "more" } else { "less" })
}

// ---- The page -----------------------------------------------------------------------

fn words(id: &str, text: &str) -> crate::KSec {
    let mut k = sec(id, 5, "");
    k.rows = super::model(vec![row(vec![t(text).tone(23)])]);
    k
}

fn services(x: &Value, st: &State) -> Vec<String> {
    let mut list: Vec<String> = arr(&x["services"]).iter().filter_map(Value::as_str).map(str::to_string).collect();
    if !st.service.is_empty() && !list.contains(&st.service) {
        list.insert(0, st.service.clone());
    }
    list
}

/// The web's scopeText: the Server, Stack and container the filters name.
fn scope(x: &Value, st: &State) -> String {
    let label = |k: &str| st.filters.iter().find(|(n, v)| n.trim() == k && !v.is_empty()).map(|(_, v)| v.clone());
    let Some(env) = label("wmi_environment") else { return "Every Server and service you may read".into() };
    let name = arr(&x["environments"]).iter().find(|e| s(e, "id") == env).map(|e| s(e, "name").into_owned()).unwrap_or(env);
    let mut parts = vec![format!("Server {name}")];
    if let Some(stack) = label("compose_project") {
        parts.push(format!("Stack {stack}"));
    }
    if let Some(c) = label("container") {
        parts.push(format!("Container {c}"));
    }
    parts.join(" · ")
}

/// The web's panelUnit: nanoseconds and bytes as Grafana's units.
fn chart_unit(unit: &str) -> &'static str {
    match unit {
        "nanoseconds" | "ns" => "@ns",
        "bytes" => "@bytes",
        _ => "",
    }
}

/// The range's window in epoch ms.
fn window(from: &str, to: &str) -> (i64, i64) {
    let now = super::now() * 1000;
    (to_ms(from, now), to_ms(to, now))
}

/// A timeline over the range, as the web's Viz: about `px` wide and 110
/// high, the area under its line tinted, no title (its panel names it) and
/// no legend; a drag across it picks a range when `pick`.
fn timeline(series: &Value, label: &str, unit: &str, (a, b): (i64, i64), px: f64, pick: bool) -> crate::ChartData {
    use super::chart::{Plot, Series};
    let list = arr(&series["series"])
        .iter()
        .map(|x| Series { name: label.to_string(), points: arr(&x["points"]).iter().filter_map(|p| Some((p[0].as_f64()?, p[1].as_f64()))).collect(), tone: 0 })
        .collect();
    let plot =
        Plot { series: list, unit: chart_unit(unit).into(), window: Some((a as f64, b as f64)), fill: true, quiet: true, pickable: pick, ..Default::default() };
    super::chart::data_at(&plot, (110.0 / px) as f32, px)
}

/// The Selection panel: service, profile type, label filters and links.
fn selection(x: &Value, st: &State, types: &[Value], kind: Option<&Value>) -> Vec<crate::KSec> {
    let list = services(x, st);
    let mut svc = vec!["All services".to_string()];
    svc.extend(list.iter().cloned());
    let at = list.iter().position(|v| *v == st.service).map_or(0, |i| i + 1);
    let (names, chosen) = if types.is_empty() {
        (vec!["No profile types yet".to_string()], 0)
    } else {
        let id = kind.map(|k| s(k, "id").into_owned()).unwrap_or_default();
        (types.iter().map(|t| s(t, "label").into_owned()).collect(), types.iter().position(|t| s(t, "id") == id).unwrap_or(0))
    };
    // The web's Selection card: its heading, the two selects, then the
    // Label Filters fieldset (pairs and Add), and the links under it.
    let mut sel = sec("pf-sel", 5, "Selection");
    sel.meta = scope(x, st).into();
    sel.bar = super::model(vec![choose("Service", &svc, at, ""), choose("Profile Type", &names, chosen, "")]);
    let mut parts = vec![sel];
    let first = parts.len();
    for (i, (k, v)) in st.draft.iter().enumerate() {
        let mut bar = crate::panels::filters(&format!("pf-pair-{i}"), vec![input("", k, "label", ""), input("", v, "value", "")], &[240.0, 240.0]);
        let mut remove = act("pf-remove", "Remove", false);
        remove.lead = TRASH.into();
        bar.actions = super::model(vec![remove]);
        parts.push(bar);
    }
    let mut add = act("pf-add-pair", "Add", false);
    add.lead = PLUS.into();
    let mut acts = vec![add];
    // Filters are a draft applied together, so typing does not query.
    if st.draft != st.filters {
        acts.push(act("pf-apply", "Apply Filters", true));
        acts.push(act("pf-discard", "Discard Changes", false));
    }
    for k in ["typesError", "servicesError"] {
        if !s(x, k).is_empty() {
            parts.push(crate::kube::notice(&s(x, k), 3));
        }
    }
    let mut links = vec![];
    if let Some(k) = kind {
        links.push(act("pf-explore", "Open in Explore", false));
        if s(k, "id").to_lowercase().contains("cpu") && scoped(st) {
            links.push(act("pf-cpu", "Open CPU Metrics in Explore", false));
        }
    }
    let mut foot = sec("pf-add", 7, "");
    foot.menu = true;
    foot.buttons = super::model(acts);
    foot.fieldset = 3;
    parts.push(foot);
    // The box runs from the first pair (or Add alone) to Add.
    let last = parts.len() - 1;
    let open = (first..last).find(|&i| parts[i].id.starts_with("pf-pair-")).unwrap_or(last);
    for p in parts.iter_mut().take(last).skip(open) {
        p.fieldset = 2;
    }
    parts[open].fieldset = if open == last { 4 } else { 1 };
    parts[open].legend = "Label Filters".into();
    // The links on their own line, as the web's.
    if !links.is_empty() {
        let mut more = sec("pf-links", 7, "");
        more.menu = true;
        // Close under the box, as the web's (kube.slint FieldsetPart).
        more.fieldset = 5;
        more.buttons = super::model(links);
        parts.push(more);
    }
    parts
}

/// The search, its matches, and the Top Table of a profile or a diff.
fn viewer(d: &Value, st: &State) -> Vec<crate::KSec> {
    SHOWN.with(|x| x.borrow_mut().clear());
    if d.is_null() {
        return vec![];
    }
    let l = layout(d);
    if l.boxes.is_empty() || (l.total <= 0.0 && l.total_r <= 0.0) {
        return vec![words("pf-none", "No profile samples for this selection.")];
    }
    let mut out = vec![];
    if !st.q.trim().is_empty() {
        let (n, total) = matching(&l, &st.q);
        out.push(words("pf-found", &format!("{n} {}, {} ({})", if n == 1 { "match" } else { "matches" }, value(total, &l.unit), share(total, l.total))));
    }
    let mut rows = top(&l);
    if l.diff {
        rows.sort_by(|a, b| share_change(b, &l).abs().partial_cmp(&share_change(a, &l).abs()).unwrap_or(std::cmp::Ordering::Equal));
    } else {
        rows.sort_by(|a, b| b.own.partial_cmp(&a.own).unwrap_or(std::cmp::Ordering::Equal));
    }
    let n = rows.len();
    out.push(words(
        "pf-caption",
        &format!(
            "{n} {}{}. Choose one to mark it in the flame graph.",
            if n == 1 { "function" } else { "functions" },
            if l.diff { ", by change in share" } else { "" }
        ),
    ));
    let shown: Vec<&TopRow> = rows.iter().take(if st.all { n } else { LIMIT }).collect();
    SHOWN.with(|x| *x.borrow_mut() = shown.iter().map(|r| r.label.clone()).collect());
    let cells: Vec<crate::KRow> = shown
        .iter()
        .map(|r| {
            let name = t(r.label.clone()).link().mono();
            if l.diff {
                let c = share_change(r, &l);
                let mut change = t(if c.abs() < 0.001 { change_text(c) } else { String::new() });
                if c.abs() >= 0.001 {
                    change.lines =
                        super::model(vec![crate::KLine { kind: 14, tone: if c > 0.0 { 3 } else { 1 }, text: change_text(c).into(), ..Default::default() }]);
                }
                row(vec![name, t(share(r.total, l.total)).tone(21), t(share(r.total_r, l.total_r)).tone(21), change])
            } else {
                row(vec![name, t(value(r.own, &l.unit)).tone(21).sub(share(r.own, l.total)), t(value(r.total, &l.unit)).tone(21).sub(share(r.total, l.total))])
            }
        })
        .collect();
    let table = if l.diff {
        crate::kube::table(sec("pf-top", 0, ""), &["Function", "Baseline", "Comparison", "Change"], &[0.46, 0.14, 0.14, 0.26], cells)
    } else {
        crate::kube::table(sec("pf-top", 0, ""), &["Function", "Self", "Total"], &[0.6, 0.2, 0.2], cells)
    };
    out.push(table);
    if n > shown.len() {
        let mut more = crate::panels::filters("pf-more", vec![], &[]);
        more.actions = super::model(vec![act("pf-all", &format!("Show All {n} Functions"), false)]);
        out.push(more);
    }
    out
}

/// The flame graph's head: its title, Search Functions and Open the Flame Graph.
fn viewer_head(id: &str, title: &str, meta: String, st: &State, error: &str) -> crate::KSec {
    let mut head = crate::panels::filters(id, vec![input("", &st.q, "Search functions", "")], &[320.0]);
    head.title = title.into();
    head.meta = meta.into();
    head.error = error.into();
    let mut open = act("pf-open-flame", "Open the Flame Graph", false);
    open.lead = FLAME.into();
    head.actions = super::model(vec![open]);
    head
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (_, x) = data(p);
    let diff = p.tab == 1;
    TAB.with(|t| t.set(p.tab));
    let admin = super::is_admin(st);
    let state = state();
    let from = from_of(&state);
    let to = to_of(&state);
    st.set_list_crumbs(crate::kube::strings(&["Observe".into(), "Profiles".into()]));
    st.set_list_title(PROFILES.title.into());
    st.set_list_tabs(slint::ModelRc::default());
    let status = if x["status"].is_object() { x["status"].clone() } else { p.items.first().cloned().unwrap_or(Value::Null) };
    let installed = status["store"]["installed"].as_bool() == Some(true);
    let mut bands = vec![];
    if !s(&x, "statusError").is_empty() {
        bands.push(crate::kube::one(crate::kube::notice(&s(&x, "statusError"), 3)));
    }
    if status.is_object() && !installed {
        let mut e = sec("pf-store", 14, "No Profile Store");
        let admin_here = admin || status["admin"].as_bool() == Some(true);
        e.note = if admin_here {
            "Install the Pyroscope add-on to keep profiles. It is one of the Core add-ons in the Marketplace."
        } else {
            "Install the Pyroscope add-on to keep profiles. Ask an administrator to install it."
        }
        .into();
        if admin_here {
            e.buttons = super::model(vec![act("pf-addons", "Open Core Add-ons", true)]);
        }
        bands.push(crate::kube::one(e));
    }
    if installed {
        let types = arr(&x["types"]);
        let kind = x["type"].is_object().then(|| x["type"].clone());
        bands.push(crate::kube::joined(selection(&x, &state, &types, kind.as_ref())));
        if x["types"].is_array() && types.is_empty() {
            let mut e = sec("pf-none-yet", 14, "No Profiles Yet");
            e.note = "Nothing has sent profiles in this time range. Profiles come from Profile Targets the Alloy Gateway scrapes (Ingestion › Profiles), a Profiler on a Server (Profile This Server on its Observe tab), or an application's Pyroscope SDK.".into();
            bands.push(crate::kube::one(e));
        }
        if let Some(k) = kind {
            let label = s(&k, "label").into_owned();
            let unit = if s(&k, "unit").is_empty() { s(&x["series"], "unit").into_owned() } else { s(&k, "unit").into_owned() };
            let selector = s(&x, "selector").into_owned();
            if diff {
                let pair = |k: &str| {
                    let a = &x["sides"][k];
                    (a[0].as_str().unwrap_or_default().to_string(), a[1].as_str().unwrap_or_default().to_string())
                };
                let (b, c) = (pair("baseline"), pair("comparison"));
                let range = window(&from, &to);
                let mut base = sec("pf-baseline", 36, "Baseline");
                base.meta = format!("{}.", describe_ms(&b)).into();
                base.plot = timeline(&x["series"], &label, &unit, range, 380.0, false);
                base.error = s(&x, "seriesError").into_owned().into();
                let mut comp = sec("pf-comparison", 36, "Comparison");
                comp.meta = format!("{}.", describe_ms(&c)).into();
                comp.plot = timeline(&x["series"], &label, &unit, range, 380.0, false);
                comp.error = s(&x, "seriesError").into_owned().into();
                bands.push(crate::kube::two_own(base, comp, 0.5));
                let stack = state.filters.iter().any(|(k, v)| k.trim() == "compose_project" && !v.is_empty()) && scoped(&state);
                let meta = if stack { "No deploy in this range: the first half against the second" } else { "The first half of the range against the second" };
                let mut parts = vec![viewer_head("pf-diff", "Diff", meta.into(), &state, &s(&x, "diffError"))];
                if x["diff"].is_null() && s(&x, "diffError").is_empty() {
                    parts.push(words("pf-wait", "Comparing profiles…"));
                }
                parts.extend(viewer(&x["diff"], &state));
                bands.push(crate::kube::joined(parts));
            } else {
                let range = window(&from, &to);
                WINDOW.with(|w| w.set(range));
                let mut tl = sec("pf-timeline", 36, "Timeline");
                tl.meta = format!("{label} over {}. Drag across it to narrow the range.", describe(&from, &to).to_lowercase()).into();
                tl.plot = timeline(&x["series"], &label, &unit, range, 880.0, true);
                tl.error = s(&x, "seriesError").into_owned().into();
                bands.push(crate::kube::one(tl));
                let meta = format!("{label}, {}", if selector.is_empty() { "all services" } else { &selector });
                let mut parts = vec![viewer_head("pf-flame", "Flame Graph", meta, &state, &s(&x, "flameError"))];
                parts.extend(viewer(&x["flame"], &state));
                bands.push(crate::kube::joined(parts));
            }
        }
    }
    let item = |id: &str, label: &str, primary: bool| crate::ActionItem { id: id.into(), label: label.into(), primary, needs_row: false, danger: false };
    // The web's toolbar: Single, Diff, the range button, Refresh, Copy Link.
    let head = vec![
        item("pf-single", "Single", false),
        item("pf-diff", "Diff", false),
        item("pf-time", &describe(&from, &to), false),
        item("pf-refresh", "@refresh", false),
        item("pf-copy", "Copy Link", false),
    ];
    crate::panels::show(st, "profiles", PROFILES.description, head, bands);
    // Single and Diff are toggles, the chosen one pressed, as the web's.
    st.set_list_header_pressed(if diff { "pf-diff" } else { "pf-single" }.into());
}

/// The demo's dialogs: the Time Range.
pub fn demo_form(id: &str) -> Option<crate::forms::Form> {
    (id == "time").then(time_form)
}

/// The range button's dialog: the web's TimePicker (presets, From and To).
fn time_form() -> crate::forms::Form {
    let st = state();
    super::obstime::dialog("pf-time", &from_of(&st), &to_of(&st), |app, body| {
        let (from, to) = super::obstime::chosen(&body);
        change(|s| {
            s.from = from;
            s.to = to;
            s.all = false;
        });
        app.close_form();
        reload(app);
    })
}

// ---- Links into the web ---------------------------------------------------------------

/// The web's profilesHash: this view in the address, so the flame graph
/// opens on it.
fn profiles_hash(st: &State, diff: bool, q: &str) -> String {
    let e = crate::search::encode;
    let mut p = vec![];
    if !st.service.is_empty() {
        p.push(format!("service={}", e(&st.service)));
    }
    if !st.kind.is_empty() {
        p.push(format!("type={}", e(&st.kind)));
    }
    let f: Vec<&(String, String)> = st.filters.iter().filter(|(k, _)| !k.trim().is_empty()).collect();
    if !f.is_empty() {
        p.push(format!("f={}", e(&json!(f).to_string())));
    }
    p.push(format!("from={}", e(&from_of(st))));
    p.push(format!("to={}", e(&to_of(st))));
    if diff {
        p.push("mode=diff".into());
    }
    if !q.is_empty() {
        p.push(format!("q={}", e(q)));
    }
    format!("/#observe/profiles?{}", p.join("&"))
}

/// Explore on the profile store with this view's query, as the web's link.
fn explore_hash(kind: &str, selector: &str, from: &str, to: &str) -> String {
    let q = json!([{
        "refId": "A",
        "datasource": { "uid": "wmi-profiles" },
        "profileTypeId": kind,
        "labelSelector": if selector.is_empty() { "{}" } else { selector },
        "queryType": "both",
    }]);
    format!(
        "/#observe/explore?ds=wmi-profiles&queries={}&from={}&to={}",
        crate::search::encode(&q.to_string()),
        crate::search::encode(from),
        crate::search::encode(to)
    )
}

fn reload(app: &crate::App) {
    app.ops_tab(TAB.with(Cell::get));
}

pub fn header(app: &crate::App, id: &str) -> bool {
    match id {
        "pf-single" => app.ops_tab(0),
        "pf-diff" => app.ops_tab(1),
        "pf-refresh" => reload(app),
        "pf-time" => app.open_form(time_form()),
        "pf-copy" => {
            let st = state();
            let origin = app.client().map(|c| c.base_url().trim_end_matches('/').to_string()).unwrap_or_default();
            let link = format!("{origin}{}", profiles_hash(&st, TAB.with(Cell::get) == 1, &st.q));
            if arboard::Clipboard::new().and_then(|mut c| c.set_text(link)).is_ok() {
                app.summary("Link copied.");
            } else {
                app.summary("Could not copy the link.");
            }
        }
        _ => return false,
    }
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let st = state();
    let diff = TAB.with(Cell::get) == 1;
    match (sid, id) {
        // A range dragged across the Timeline (ten-thousandths of it), as
        // the web's onRange: the range becomes that window.
        ("pf-timeline", "range") => {
            let (a, b) = WINDOW.with(Cell::get);
            if b > a {
                let at = |n: i32| (a + ((b - a) as f64 * n.clamp(0, 10_000) as f64 / 10_000.0).round() as i64).to_string();
                change(|s| {
                    s.from = at(row);
                    s.to = at(item);
                    s.all = false;
                });
                reload(app);
            }
        }
        (_, "pf-remove") => {
            if let Some(i) = sid.strip_prefix("pf-pair-").and_then(|i| i.parse::<usize>().ok()) {
                change(|s| {
                    if i < s.draft.len() {
                        s.draft.remove(i);
                    }
                });
                app.render();
            }
        }
        (_, "pf-add-pair") => {
            change(|s| s.draft.push((String::new(), String::new())));
            app.render();
        }
        (_, "pf-apply") => {
            change(|s| {
                s.filters = s.draft.iter().filter(|(k, v)| !k.trim().is_empty() && !v.is_empty()).cloned().collect();
                s.draft = s.filters.clone();
                s.all = false;
            });
            reload(app);
        }
        (_, "pf-discard") => {
            change(|s| s.draft = s.filters.clone());
            app.render();
        }
        (_, "pf-explore") => {
            let Some((_, x)) = page_data(app) else { return };
            app.open_web(&explore_hash(&s(&x["type"], "id"), &s(&x, "selector"), &from_of(&st), &to_of(&st)));
        }
        // The CPU metrics link reads the Server's inventory: on the web page.
        (_, "pf-cpu") | (_, "pf-open-flame") => app.open_web(&profiles_hash(&st, diff, &st.q)),
        ("pf-top", "link") => {
            if let Some(f) = SHOWN.with(|x| x.borrow().get(row.max(0) as usize).cloned()) {
                app.open_web(&profiles_hash(&st, diff, &f));
            }
        }
        (_, "pf-all") => {
            change(|s| s.all = true);
            app.render();
        }
        (_, "pf-addons") => app.open_hash("Marketplace"),
        _ => {}
    }
}

/// The time range (the header's choice), the service and the profile type.
pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    let i = i.max(0) as usize;
    match (sid, id) {
        ("pf-sel", "row-0") => {
            let Some((_, x)) = page_data(app) else { return };
            let list = services(&x, &state());
            change(|s| {
                s.service = if i == 0 { String::new() } else { list.get(i - 1).cloned().unwrap_or_default() };
                s.all = false;
            });
        }
        ("pf-sel", "row-1") => {
            let Some((_, x)) = page_data(app) else { return };
            let Some(t) = arr(&x["types"]).get(i).cloned() else { return };
            let id = s(&t, "id").into_owned();
            change(|st| {
                st.kind = id;
                st.all = false;
            });
        }
        _ => return,
    }
    reload(app);
}

/// Typing a label filter (a draft) or Search Functions.
pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    if let Some(i) = sid.strip_prefix("pf-pair-").and_then(|i| i.parse::<usize>().ok()) {
        change(|s| {
            if let Some(p) = s.draft.get_mut(i) {
                if row == 0 {
                    p.0 = text.to_string();
                } else {
                    p.1 = text.to_string();
                }
            }
        });
    } else if sid == "pf-flame" || sid == "pf-diff" {
        change(|s| s.q = text.to_string());
    } else {
        return;
    }
    app.render();
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static PROFILES: Spec = Spec {
    slug: "profiles",
    crumb: "Observe › Profiles",
    title: "Profiles",
    description: "Where CPU time and memory go, by function, from continuous profiling",
    tab_names: &[],
    // The store's status; the types, timeline and profile come with the
    // page (extra), for the range and selection chosen.
    tabs: &[Tab {
        path: "/api/observe/profiles/status",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Profile", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No profiles.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/observe/profiles/status"]]),
    }],
    web: "/#observe/profiles",
    live: "api:/observe/profiles",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_requests_are_the_webs() {
        let filters = vec![("wmi_environment".to_string(), "e1".to_string()), ("service_name".into(), "x".into()), (" ".into(), "y".into())];
        let sel = selector_of("checkout", &filters);
        assert_eq!(sel, "{service_name=\"checkout\", wmi_environment=\"e1\"}");
        assert_eq!(selector_of("", &[]), "");
        let id = "process_cpu:cpu:nanoseconds:cpu:nanoseconds";
        assert_eq!(series_body(id, &sel, "now-1h", "now"), json!({ "profileType": id, "selector": sel, "from": "now-1h", "to": "now" }));
        assert_eq!(flame_body(id, "", "now-6h", "now"), json!({ "profileType": id, "selector": "", "from": "now-6h", "to": "now", "maxNodes": 8192 }));
        let now = 1_800_000_000_000;
        let (b, c) = halves("now-1h", "now", now);
        assert_eq!(b, ((now - 3_600_000).to_string(), (now - 1_800_000).to_string()));
        assert_eq!(c, ((now - 1_800_000).to_string(), now.to_string()));
        assert_eq!(
            diff_body(id, "", &b, &c),
            json!({ "profileType": id, "baseline": { "selector": "", "from": b.0, "to": b.1 }, "comparison": { "selector": "", "from": c.0, "to": c.1 }, "maxNodes": 8192 })
        );
    }

    #[test]
    fn the_top_table_counts_as_the_web() {
        // total > main > (work > work (recursion), gc)
        let d = json!({ "unit": "nanoseconds", "total": 0, "nodes": [
            { "level": 0, "label": "total", "total": 100, "self": 0 },
            { "level": 1, "label": "main", "total": 100, "self": 10 },
            { "level": 2, "label": "work", "total": 70, "self": 40 },
            { "level": 3, "label": "work", "total": 30, "self": 30 },
            { "level": 2, "label": "gc", "total": 20, "self": 20 },
        ]});
        let l = layout(&d);
        assert_eq!(l.total, 100.0);
        assert!(!l.diff);
        let rows = top(&l);
        let work = rows.iter().find(|r| r.label == "work").unwrap();
        assert_eq!((work.own, work.total), (70.0, 70.0));
        assert!(rows.iter().all(|r| r.label != "total"));
        assert_eq!(matching(&l, "WORK"), (2, 70.0));
        assert_eq!(value(1_864_000_000.0, "nanoseconds"), "1.86 s");
        assert_eq!(value(3_145_728.0, "bytes"), "3.00 MiB");
        assert_eq!(value(12.0, "count"), "12");
        assert_eq!(share(7.0, 100.0), "7.00%");
        assert_eq!(change_text(0.0123), "+1.23 points (more in Comparison)");
    }
}
