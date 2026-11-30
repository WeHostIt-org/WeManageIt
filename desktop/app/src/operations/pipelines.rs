//! Pipelines (Automation workspace), as the web's page: data models built
//! from a folder's annotated SQL Actions into the workspace's data tables.
//! The pipeline chosen shows its facts and Run Pipeline, the scripts that
//! are not models, its graph of sources and models in dependency order
//! (drawn as a table of the nodes, step by step, with what each reads:
//! there is no graph widget), the semantic layer's measures, and its runs.
//!
//! All native: New Pipeline and Settings, Run Pipeline and following the
//! run, a model's inspector (freshness, tests, contract, column lineage,
//! partitions) with Run with Downstream, Backfill Partitions (it rebuilds
//! partitions as a new run, without asking first, as the web's) and
//! Versions (View Rows, and Roll Back, which publishes an old version's
//! rows as a new version and keeps the others), Show Measures, and a run's
//! steps with their tests.

use std::cell::RefCell;
use std::rc::Rc;
use std::sync::Mutex;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::{check, choose, muted};
use crate::kube::{act, row, sec, t, Cx};
use crate::TableCell;

/// Lucide's play, settings-2, history and rotate-ccw.
const PLAY: &str = "M6 3l14 9-14 9z";
const SETTINGS: &str = "M14 17H5 M19 7h-9 M17 14a3 3 0 1 0 0 6a3 3 0 1 0 0-6z M7 4a3 3 0 1 0 0 6a3 3 0 1 0 0-6z";
const HISTORY: &str = "M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8 M3 3v5h5 M12 7v5l4 2";

/// The pipeline chosen, for the workspace it was chosen in. A Mutex: the
/// page's data is read off the UI thread.
static CHOSEN: Mutex<(String, String)> = Mutex::new((String::new(), String::new()));

fn chosen(ws: &str) -> String {
    CHOSEN.lock().map(|c| if c.0 == ws { c.1.clone() } else { String::new() }).unwrap_or_default()
}

fn set_chosen(id: &str) {
    let ws = super::catalog::workspace_id();
    if let Ok(mut c) = CHOSEN.lock() {
        *c = (ws, id.to_string());
    }
}

#[derive(Default, Clone)]
struct Semantic {
    /// The pipeline the choices are for.
    pipeline: String,
    measures: Vec<String>,
    dimensions: Vec<String>,
    /// The last Show Measures answer.
    metrics: Value,
}

#[derive(Default, Clone)]
struct Versions {
    pipeline: String,
    model: String,
    edit: bool,
    list: Vec<Value>,
    /// The rows of the version viewed, and its number.
    rows: Value,
    viewing: i64,
}

thread_local! {
    /// The last run started here and its state: (pipeline, run).
    static RUN: RefCell<(String, Value)> = const { RefCell::new((String::new(), Value::Null)) };
    static SEM: RefCell<Semantic> = RefCell::new(Semantic::default());
    /// The model open in the inspector, with its pipeline's detail.
    static OPEN: RefCell<(Value, String)> = const { RefCell::new((Value::Null, String::new())) };
    static VERS: RefCell<Versions> = RefCell::new(Versions::default());
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let ws = super::catalog::workspace_id();
    let mut error = String::new();
    let list = match client.call("GET", "/api/pipelines", &[("workspaceId", ws.as_str())], None).await {
        Ok(v) => v,
        Err(e) => {
            error = crate::pages::explain(&e);
            Value::Null
        }
    };
    let id = pick_id(&list, &chosen(&ws));
    // The detail is read here, not through the tab: its models' key and
    // accepted values are names the catalog would drop as secrets.
    let detail = if id.is_empty() {
        Value::Null
    } else {
        match client.call("GET", &format!("/api/pipelines/{}", crate::search::encode(&id)), &[], None).await {
            Ok(v) => v,
            Err(e) => {
                error = crate::pages::explain(&e);
                Value::Null
            }
        }
    };
    json!({
        "workspace": super::wscommon::workspace(client).await,
        "pipelines": list,
        "detail": detail,
        "error": error,
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let list = d["/pipelines?workspaceId=w1"].clone();
    let id = pick_id(&list, &CHOSEN.lock().map(|c| c.1.clone()).unwrap_or_default());
    json!({
        "workspace": super::wscommon::demo_workspace(),
        "pipelines": list,
        "detail": d[format!("/pipelines/{id}").as_str()],
        "error": "",
    })
}

/// The pipeline shown: the one chosen while it is listed, else the first.
fn pick_id(list: &Value, chosen: &str) -> String {
    let all = arr(list);
    if !chosen.is_empty() && all.iter().any(|p| s(p, "id") == chosen) {
        return chosen.to_string();
    }
    all.first().map(|p| s(p, "id").into_owned()).unwrap_or_default()
}

/// The demo with a run going (`pipelines+running`) or measures shown
/// (`pipelines+metrics`); anything else shows neither.
pub fn demo_view(which: &str) {
    let d = demo_data();
    RUN.with(|r| *r.borrow_mut() = if which == "running" { ("p1".into(), d["/pipelines/p1/runs/pr4"].clone()) } else { (String::new(), Value::Null) });
    SEM.with(|x| {
        *x.borrow_mut() = if which == "metrics" {
            Semantic { pipeline: "p1".into(), measures: vec!["revenue".into()], dimensions: vec!["region".into()], metrics: d["/pipelines/p1/metrics"].clone() }
        } else {
            Semantic::default()
        }
    });
}

fn ago(iso: &str) -> String {
    crate::infra::ago(iso, super::now())
}

fn enc(x: &str) -> String {
    crate::search::encode(x)
}

/// The web's develop: who creates pipelines.
fn can_develop(w: &Value) -> bool {
    matches!(s(w, "role").as_ref(), "owner" | "admin" | "developer")
}

fn can_run(d: &Value) -> bool {
    matches!(s(d, "access").as_ref(), "run" | "edit")
}

/// The web's short: a table's name without its schema.
fn short(name: &str) -> String {
    name.rsplit('.').next().unwrap_or(name).to_string()
}

/// The web's stateTone: good, warn, bad or neutral (1, 2, 3, 0).
fn tone(state: &str) -> i32 {
    match state {
        "succeeded" | "fresh" => 1,
        "failed" => 3,
        "stale" | "running" | "pending" => 2,
        _ => 0,
    }
}

/// The tone as an unframed Status cell (26 good, 27 warn, 28 bad, 29 neutral).
fn status_cell(state: &str) -> i32 {
    [29, 26, 27, 28][tone(state) as usize]
}

/// The tone as a dialog's badge piece (10 neutral, 11 good, 12 warn, 13 bad).
fn badge(state: &str) -> i32 {
    10 + tone(state)
}

fn fresh_label(f: &str) -> &'static str {
    match f {
        "fresh" => "Fresh",
        "stale" => "Stale",
        "never" => "Not built yet",
        _ => "No freshness",
    }
}

fn strings(v: &Value) -> Vec<String> {
    arr(v).iter().filter_map(Value::as_str).map(str::to_string).collect()
}

/// The web's testLabel.
fn test_label(t: &Value) -> String {
    let cols = strings(&t["columns"]);
    let first = cols.first().cloned().unwrap_or_default();
    match s(t, "kind").as_ref() {
        "relationship" => format!("{first} → {}", s(t, "ref")),
        "accepted_values" => format!("{first} in {}", strings(&t["values"]).join(", ")),
        k => format!("{} {}", k.replacen('_', " ", 1), cols.join(", ")),
    }
}

fn running(run: &Value) -> bool {
    matches!(s(run, "state").as_ref(), "pending" | "running")
}

fn models(d: &Value) -> Vec<Value> {
    arr(&d["models"])
}

fn model_of(d: &Value, name: &str) -> Option<Value> {
    models(d).into_iter().find(|m| s(m, "name") == name)
}

/// The graph's nodes by depth, as the web's layout: sources first (step
/// 0), each model one step after its furthest upstream model, each step's
/// nodes by name.
fn nodes(d: &Value) -> Vec<(String, usize)> {
    let mut depth: Vec<(String, usize)> = vec![];
    let set = |depth: &mut Vec<(String, usize)>, name: String, n: usize| match depth.iter_mut().find(|x| x.0 == name) {
        Some(x) => x.1 = n,
        None => depth.push((name, n)),
    };
    for src in strings(&d["sources"]) {
        set(&mut depth, src, 0);
    }
    for m in models(d) {
        let n = 1 + strings(&m["upstream"]).iter().map(|u| depth.iter().find(|x| x.0 == *u).map_or(0, |x| x.1)).max().unwrap_or(0);
        set(&mut depth, s(&m, "name").into_owned(), n);
    }
    depth.sort_by(|a, b| a.1.cmp(&b.1).then_with(|| a.0.cmp(&b.0)));
    depth
}

/// The web's ResultTable cell: NULL, JSON for objects, else the value.
fn result_cell(v: &Value) -> String {
    match v {
        Value::Null => "NULL".into(),
        Value::String(x) => x.clone(),
        other => other.to_string(),
    }
}

fn result_heads(r: &Value) -> Vec<String> {
    arr(&r["columns"]).iter().map(|c| s(c, "name").into_owned()).collect()
}

fn result_rows(r: &Value) -> Vec<Vec<String>> {
    arr(&r["rows"]).iter().map(|row| arr(row).iter().map(result_cell).collect()).collect()
}

/// The words under a result: its rows and time, or rows affected.
fn result_words(r: &Value) -> String {
    let ms = r["milliseconds"].as_i64().unwrap_or(0);
    if arr(&r["columns"]).is_empty() {
        let n = r["affected"].as_i64().unwrap_or(0);
        return format!("{n} row{} affected · {ms} ms", if n == 1 { "" } else { "s" });
    }
    let n = arr(&r["rows"]).len();
    format!("{n} row{}{} · {ms} ms", if n == 1 { "" } else { "s" }, if r["truncated"].as_bool() == Some(true) { " (the first 1000)" } else { "" })
}

fn words(id: &str, title: &str, rows: Vec<crate::KRow>) -> crate::KSec {
    let mut k = sec(id, 7, title);
    let n = rows.len();
    k.rows = super::model(rows);
    k.widths = super::model((0..n).flat_map(|i| [i as f32, -2.0]).collect::<Vec<_>>());
    k.cols = 2;
    k
}

/// Pieces side by side on a line, as the web's plain-list items.
fn pieces(cells: Vec<crate::KCell>) -> crate::KRow {
    let mut r = row(cells);
    r.kind = 27;
    r
}

// ---- The page --------------------------------------------------------------------------

fn pipeline_band(d: &Value) -> crate::KBand {
    let mut rows = vec![];
    if !s(d, "description").is_empty() {
        rows.push(muted(&s(d, "description")));
    }
    let mut head = words("pl-pipeline", &s(d, "name"), rows);
    head.meta = if s(d, "folder").is_empty() { "Its folder was deleted".into() } else { format!("Folder {}", s(d, "folder")).into() };
    let (pid, run) = RUN.with(|r| r.borrow().clone());
    let run = if pid == s(d, "id") { run } else { Value::Null };
    let mut actions = vec![];
    if s(d, "access") == "edit" {
        let mut b = act("pl-settings", "Settings", false);
        b.lead = SETTINGS.into();
        actions.push(b);
    }
    if can_run(d) {
        let mut b = act("pl-run", "Run Pipeline", true);
        b.lead = PLAY.into();
        b.off = running(&run);
        actions.push(b);
    }
    head.actions = super::model(actions);
    let mut parts = vec![head];
    if !s(d, "error").is_empty() {
        let mut e = sec("pl-error", 15, "");
        e.note = s(d, "error").as_ref().into();
        e.note_tone = 3;
        parts.push(e);
    }
    let refreshes: Vec<&str> =
        [(d["autoRefresh"].as_bool() == Some(true), "when stale"), (d["runOnSourceChange"].as_bool() == Some(true), "when sources change")]
            .into_iter()
            .filter(|x| x.0)
            .map(|x| x.1)
            .collect();
    let sources: Vec<String> = strings(&d["sources"]).iter().map(|x| short(x)).collect();
    let fact = |label: &str, value: String| t(label).sub(value);
    let mut r = row(vec![
        fact("Models", models(d).len().to_string()),
        fact("Sources", if sources.is_empty() { "None".into() } else { sources.join(", ") }),
        fact("Refreshes", if refreshes.is_empty() { "Only when run".into() } else { refreshes.join(", ") }),
        fact("Runs as", s(d, "owner").into_owned()),
    ]);
    r.kind = 7;
    let mut facts = sec("pl-facts", 24, "");
    facts.rows = super::model(vec![r]);
    parts.push(facts);
    if run.is_object() {
        let mut st = sec("pl-status", 15, "");
        let state = s(&run, "state");
        st.note = if running(&run) {
            "Running…".to_string()
        } else if state == "succeeded" {
            "The run succeeded".to_string()
        } else {
            format!("The run failed: {}", s(&run, "error"))
        }
        .into();
        st.note_tone = match tone(&state) {
            0 => 4,
            n => n,
        };
        parts.push(st);
    }
    crate::kube::joined(parts)
}

fn problems_band(d: &Value) -> crate::KBand {
    let rows = arr(&d["problems"]).iter().map(|p| pieces(vec![t(format!("{}:", s(p, "action"))).bold(), t(s(p, "error").into_owned()).tone(23)])).collect();
    crate::kube::one(words("pl-problems", "Scripts That Are Not Models", rows))
}

fn graph_band(d: &Value) -> crate::KBand {
    if models(d).is_empty() {
        let mut k = sec("pl-graph-empty", 14, "No Models in This Folder");
        k.note = "Add SQL Actions that start with -- @model schema.table.".into();
        return crate::kube::joined(vec![sec("pl-graph-head", 7, "Graph"), k]);
    }
    // A column a step, its nodes under each other, as the web's graph.
    let all = nodes(d);
    let mut cols: Vec<Vec<crate::KCell>> = vec![];
    for (name, depth) in &all {
        while cols.len() <= *depth {
            cols.push(vec![]);
        }
        let cell = match model_of(d, name) {
            Some(m) => {
                let partition = if m["partition"].is_object() { format!(" · by {}", s(&m["partition"], "grain")) } else { String::new() };
                let rows = m["lastRows"].as_i64().map_or("—".to_string(), |n| n.to_string());
                let fresh = s(&m, "fresh");
                let mut c = t(short(name)).link().sub(format!("{}{partition} · {rows} rows", s(&m, "materialize"))).tone(status_cell(&fresh));
                c.sub2 = fresh_label(&fresh).into();
                c
            }
            None => {
                let mut c = t(short(name)).sub("Source");
                c.mono = true;
                c
            }
        };
        cols[*depth].push(cell);
    }
    let mut k = sec("pl-graph", 35, "Graph");
    let (lines, dashes) = graph_lines(d, &all);
    k.columns = super::model(vec![lines.into(), dashes.into()]);
    k.rows = super::model(cols.into_iter().filter(|c| !c.is_empty()).map(row).collect());
    // A model's inspector opens as a card beside the graph (kind 99 stands
    // for it; the graph takes the whole width while none is open).
    crate::kube::two_own(k, crate::kube::inspector_slot("pl-inspector"), 0.48)
}

/// The graph's lines (each model from what it reads) and its sources'
/// dashed outlines, in the pixels kube.slint lays the nodes out in: 16px
/// padding, 200px columns 36px apart, nodes 12px apart, each 64px high.
fn graph_lines(d: &Value, all: &[(String, usize)]) -> (String, String) {
    const PAD: f32 = 16.0;
    const COL: f32 = 200.0;
    let mut depths: Vec<usize> = all.iter().map(|n| n.1).collect();
    depths.dedup();
    let mut at: Vec<(String, f32, f32, f32)> = vec![];
    for (ci, depth) in depths.iter().enumerate() {
        let mut y = PAD;
        for (name, _) in all.iter().filter(|n| n.1 == *depth) {
            let h = 64.0;
            at.push((name.clone(), PAD + ci as f32 * (COL + 36.0), y, h));
            y += h + 12.0;
        }
    }
    let find = |n: &str| at.iter().find(|x| x.0 == n);
    let mut lines = String::new();
    for m in models(d) {
        let Some(&(_, x2, y2, h2)) = find(&s(&m, "name")) else { continue };
        let mut from = strings(&m["reads"]);
        from.extend(strings(&m["upstream"]));
        from.sort();
        from.dedup();
        for r in from {
            let Some(&(_, x1, y1, h1)) = find(&r) else { continue };
            let (ax, ay, bx, by) = (x1 + COL, y1 + h1 / 2.0, x2, y2 + h2 / 2.0);
            let mid = (bx - ax) / 2.0;
            lines.push_str(&format!("M{ax} {ay} C{} {ay} {} {by} {bx} {by} ", ax + mid, bx - mid));
        }
    }
    // Dashes 5px long, 4px apart, round each source's box.
    let mut dashes = String::new();
    for (name, x, y, h) in &at {
        if model_of(d, name).is_some() {
            continue;
        }
        let side = |dashes: &mut String, (x0, y0): (f32, f32), (dx, dy): (f32, f32), len: f32| {
            let mut t = 0.0;
            while t < len {
                let e = (t + 5.0).min(len);
                dashes.push_str(&format!("M{} {} L{} {} ", x0 + dx * t, y0 + dy * t, x0 + dx * e, y0 + dy * e));
                t += 9.0;
            }
        };
        let (x, y, w, h) = (x + 0.5, y + 0.5, COL - 1.0, h - 1.0);
        side(&mut dashes, (x, y), (1.0, 0.0), w);
        side(&mut dashes, (x + w, y), (0.0, 1.0), h);
        side(&mut dashes, (x + w, y + h), (-1.0, 0.0), w);
        side(&mut dashes, (x, y + h), (0.0, -1.0), h);
    }
    (lines.trim_end().to_string(), dashes.trim_end().to_string())
}

/// The node at a column of the graph and its place in it.
fn graph_node(d: &Value, col: usize, at: usize) -> Option<String> {
    let all = nodes(d);
    let mut depths: Vec<usize> = all.iter().map(|n| n.1).collect();
    depths.dedup();
    let depth = *depths.get(col)?;
    all.into_iter().filter(|n| n.1 == depth).nth(at).map(|n| n.0)
}

/// A fieldset's legend without the rule after it, as the web's pl-choices.
fn heading_row(text: &str) -> crate::KRow {
    let mut r = row(vec![t(text).tone(1)]);
    r.kind = 4;
    r
}

fn semantic_band(d: &Value) -> crate::KBand {
    let sem = semantic(d);
    let measures = arr(&d["semantic"]["measures"]);
    let dims = arr(&d["semantic"]["dimensions"]);
    let mut rows = vec![heading_row("Measures")];
    rows.extend(measures.iter().map(|m| {
        let about = if s(m, "description").is_empty() { s(m, "sql") } else { s(m, "description") };
        check(&s(m, "name"), &about, sem.measures.contains(&s(m, "name").into_owned()))
    }));
    rows.push(heading_row("By"));
    rows.extend(dims.iter().map(|x| check(&s(x, "name"), "", sem.dimensions.contains(&s(x, "name").into_owned()))));
    let mut k = words("pl-semantic", "Semantic Layer", rows);
    let mut b = act("pl-metrics", "Show Measures", false);
    b.off = sem.measures.is_empty();
    k.buttons = super::model(vec![b]);
    k.foot = true;
    let mut parts = vec![k];
    let r = &sem.metrics;
    if r.is_object() {
        let heads = result_heads(r);
        if !heads.is_empty() {
            let cols: Vec<&str> = heads.iter().map(String::as_str).collect();
            let rows = result_rows(r)
                .into_iter()
                .zip(arr(&r["rows"]))
                .map(|(cells, raw)| row(cells.into_iter().zip(arr(&raw)).map(|(c, v)| if v.is_null() { t(c).tone(23) } else { t(c) }).collect()))
                .collect();
            parts.push(crate::kube::table(sec("pl-metrics-table", 0, ""), &cols, &vec![1.0; cols.len()], rows));
        }
        parts.push(words("pl-metrics-words", "", vec![muted(&result_words(r))]));
    }
    crate::kube::joined(parts)
}

fn runs_band(d: &Value) -> crate::KBand {
    let runs = arr(&d["runs"]);
    if runs.is_empty() {
        let mut k = sec("pl-runs-empty", 14, "No Runs Yet");
        k.note = "Run the pipeline to build its models.".into();
        return crate::kube::joined(vec![sec("pl-runs-head", 7, "Runs"), k]);
    }
    let rows = runs
        .iter()
        .map(|r| {
            let names = strings(&r["models"]);
            let parts = arr(&r["partitions"]).len();
            let mut on = if names.is_empty() { "All".to_string() } else { names.iter().map(|n| short(n)).collect::<Vec<_>>().join(", ") };
            if parts > 0 {
                on.push_str(&format!(" · {parts} partition(s)"));
            }
            row(vec![
                t(s(r, "reason").into_owned()).link(),
                t(s(r, "state").into_owned()).tone(status_cell(&s(r, "state"))),
                t(on),
                t(s(r, "actor").into_owned()),
                t(ago(&s(r, "createdAt"))),
            ])
        })
        .collect();
    crate::kube::one(crate::kube::table(sec("pl-runs", 0, "Runs"), &["Run", "State", "Models", "By", "Started"], &[0.32, 0.12, 0.28, 0.12, 0.16], rows))
}

/// The measures and dimensions chosen, for this pipeline.
fn semantic(d: &Value) -> Semantic {
    SEM.with(|x| {
        let x = x.borrow();
        if x.pipeline == s(d, "id") {
            x.clone()
        } else {
            Semantic { pipeline: s(d, "id").into_owned(), ..Semantic::default() }
        }
    })
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (_, x) = data(p);
    let develop = can_develop(&x["workspace"]);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(PIPELINES.title.into());
    let mut bands = vec![];
    if !s(&x, "error").is_empty() {
        bands.push(crate::kube::one(crate::kube::notice(&s(&x, "error"), 3)));
    }
    let list = arr(&x["pipelines"]);
    if x["pipelines"].is_array() && list.is_empty() {
        let mut k = sec("pl-none", 14, "No Pipelines Yet");
        k.note = if develop {
            "Put SQL Actions with an @model header in a folder, then create a pipeline for that folder."
        } else {
            "Developers create pipelines from folders of SQL models."
        }
        .into();
        bands.push(crate::kube::one(k));
    }
    let d = &x["detail"];
    if !list.is_empty() {
        let names: Vec<String> = list.iter().map(|p| s(p, "name").into_owned()).collect();
        let at = list.iter().position(|p| s(p, "id") == s(d, "id")).unwrap_or(0);
        bands.push(crate::kube::one(crate::panels::filters("pl-picker", vec![choose("Pipeline", &names, at, "")], &[320.0])));
    }
    if d.is_object() {
        bands.push(pipeline_band(d));
        if !arr(&d["problems"]).is_empty() {
            bands.push(problems_band(d));
        }
        bands.push(graph_band(d));
        if !arr(&d["semantic"]["measures"]).is_empty() {
            bands.push(semantic_band(d));
        }
        bands.push(runs_band(d));
    }
    let head = if develop {
        vec![crate::ActionItem { id: "pl-new".into(), label: "New Pipeline".into(), primary: false, needs_row: false, danger: false }]
    } else {
        vec![]
    };
    crate::panels::show(st, "pipelines", PIPELINES.description, head, bands);
    // The web shows New Pipeline in place of the role, and nothing for
    // those who may not develop: no role_header here.
}

// ---- Runs ------------------------------------------------------------------------------

/// Starts a run (`run` or `backfill`); the last run's status goes at once,
/// as the web's.
fn start(app: &crate::App, pipeline: &str, body: Value, path: &str) {
    RUN.with(|r| *r.borrow_mut() = (pipeline.to_string(), Value::Null));
    app.render();
    super::vulnerabilities::call(app, "POST", format!("/api/pipelines/{}/{path}", enc(pipeline)), Some(body), |app, v| {
        RUN.with(|r| r.borrow_mut().1 = v.clone());
        app.render();
        follow(app);
    });
}

/// Follows the run until it ends, every second, then reads the page again.
fn follow(app: &crate::App) {
    let (pid, run) = RUN.with(|r| r.borrow().clone());
    if !running(&run) {
        return;
    }
    let Some(client) = app.client() else { return };
    let id = s(&run, "id").into_owned();
    let path = format!("/api/pipelines/{}/runs/{}", enc(&pid), enc(&id));
    app.rt.background(async move {
        loop {
            tokio::time::sleep(std::time::Duration::from_secs(1)).await;
            let r = client.call("GET", &path, &[], None).await;
            let done = match &r {
                Ok(v) => !running(v),
                Err(_) => true,
            };
            let id = id.clone();
            crate::on_ui(move |app, _| match r {
                Ok(v) => {
                    let mine = RUN.with(|x| {
                        let mut x = x.borrow_mut();
                        let mine = s(&x.1, "id") == id;
                        if mine {
                            x.1 = v.clone();
                        }
                        mine
                    });
                    if mine && !running(&v) {
                        again(app);
                    } else if mine {
                        app.render();
                    }
                }
                Err(e) => app.summary(crate::pages::explain(&e)),
            });
            if done {
                return;
            }
        }
    });
}

/// A run's steps, as the web's run dialog.
fn run_form(run: &Value) -> Form {
    let mut fields = vec![];
    let state = s(run, "state").into_owned();
    let mut status: Vec<(&str, i32)> = vec![(state.as_str(), badge(&state))];
    let err = s(run, "error").into_owned();
    if !err.is_empty() {
        status.push((err.as_str(), 4));
    }
    fields.push(F::line("", &status));
    let steps = arr(&run["steps"]);
    let mut tbl = F::new("", "", FK::Note);
    tbl.table_head = vec!["Model".into(), "State".into(), "Rows".into(), "Tests".into()];
    tbl.table = steps
        .iter()
        .map(|st| {
            let tests: Vec<String> = arr(&st["tests"])
                .iter()
                .map(|x| {
                    let label = test_label(&x["test"]);
                    if x["passed"].as_bool() == Some(true) {
                        label
                    } else {
                        format!("{label} ({})", x["failing"].as_i64().unwrap_or(0))
                    }
                })
                .collect();
            vec![
                short(&s(st, "model")),
                s(st, "state").into_owned(),
                st["rows"].as_i64().map_or("—".to_string(), |n| n.to_string()),
                if tests.is_empty() { "—".to_string() } else { tests.join(", ") },
            ]
        })
        .collect();
    tbl.table_tones = steps.iter().map(|st| tone(&s(st, "state"))).collect();
    tbl.badge_col = 1;
    tbl.table_notes = steps.iter().map(|st| s(st, "error").into_owned()).collect();
    tbl.table_details = steps
        .iter()
        .map(|st| {
            let failed = arr(&st["tests"]).iter().filter(|x| x["passed"].as_bool() != Some(true)).count();
            vec![s(st, "partition").into_owned(), String::new(), String::new(), if failed > 0 { format!("{failed} failed") } else { String::new() }]
        })
        .collect();
    fields.push(tbl);
    let mut f = Form::new("pl-run", &s(run, "reason"), "GET", String::new(), fields);
    f.wide = true;
    f.submit = String::new();
    f.cancel = "Close".into();
    f
}

fn open_run(app: &crate::App, pipeline: &str, run: &str) {
    super::vulnerabilities::call(app, "GET", format!("/api/pipelines/{}/runs/{}", enc(pipeline), enc(run)), None, |app, v| app.open_form(run_form(v)));
}

// ---- Settings --------------------------------------------------------------------------

const EMPTY_SEMANTIC: &str = "{\n  \"measures\": [],\n  \"dimensions\": []\n}";

/// New Pipeline, or a pipeline's Settings.
fn settings_form(p: Option<&Value>, x: &Value, folders: &[Value]) -> Form {
    let mut opts = vec![(String::new(), "Choose a folder".to_string())];
    opts.extend(folders.iter().map(|f| (s(f, "id").into_owned(), s(f, "name").into_owned())));
    let mut folder = F::new("folderId", "Models folder", FK::Select(opts)).half().hint("Its SQL Actions with an @model header are the pipeline's models.");
    folder.required = true;
    folder.choose(&p.map(|p| s(p, "folderId").into_owned()).unwrap_or_default());
    let name = F::text("name", "Name")
        .value(&p.map(|p| s(p, "name").into_owned()).unwrap_or_default())
        .required()
        .half()
        .valid(|t| t.chars().count() <= 80, "Enter up to 80 characters.");
    let about = F::text("description", "Description")
        .value(&p.map(|p| s(p, "description").into_owned()).unwrap_or_default())
        .valid(|t| t.chars().count() <= 500, "Enter up to 500 characters.");
    let mut auto = F::new("autoRefresh", "Refresh models when their freshness lapses", FK::Check);
    auto.on = p.is_some_and(|p| p["autoRefresh"].as_bool() == Some(true));
    let mut sources = F::new("runOnSourceChange", "Run models when a table they read is written through Data tables", FK::Check);
    sources.on = p.is_some_and(|p| p["runOnSourceChange"].as_bool() == Some(true));
    let mut who = F::new("", "", FK::Note).hint("Automatic runs act as you, the last person to save the pipeline.");
    who.item = 6;
    let text = match p.map(|p| &p["semantic"]).filter(|v| v.is_object()) {
        Some(v) => serde_json::to_string_pretty(v).unwrap_or_default(),
        None => EMPTY_SEMANTIC.to_string(),
    };
    let mut semantic = F::new("_semantic", "Semantic layer (measures and dimensions, JSON)", FK::Multi)
        .value(&text)
        .valid(|t| serde_json::from_str::<Value>(t).is_ok(), "The semantic layer is not valid JSON");
    semantic.mono = true;
    semantic.rows = 8;
    let (method, path) = match p {
        Some(p) => ("PUT", format!("/api/pipelines/{}", enc(&s(p, "id")))),
        None => ("POST", "/api/pipelines".to_string()),
    };
    let title = p.map(|p| format!("{} Settings", s(p, "name"))).unwrap_or_else(|| "New Pipeline".into());
    let mut f = Form::new("pl-settings", &title, method, path, vec![name, folder, about, auto, sources, who, semantic]);
    f.wide = true;
    f.submit = if p.is_some() { "Save Pipeline" } else { "Create Pipeline" }.into();
    f.base = json!({ "workspaceId": s(&x["workspace"], "id"), "version": p.map(|p| p["version"].clone()).unwrap_or(json!(0)) });
    f.shape = |f, body| {
        let text = f.get("_semantic").map(|x| x.value.trim().to_string()).unwrap_or_default();
        body["semantic"] = serde_json::from_str(if text.is_empty() { "{}" } else { text.as_str() }).unwrap_or_else(|_| json!({}));
        if let Some(o) = body.as_object_mut() {
            o.remove("_semantic");
        }
    };
    // The saved pipeline is the one shown, as the web's onSaved(id).
    f.answer = Some(|v| {
        set_chosen(&s(v, "id"));
        Ok("Pipeline saved.".into())
    });
    f.saved = Some(again);
    f
}

// ---- The inspector (the web's model panel, beside the graph) --------------------------

fn heading(text: &str) -> F {
    F::line("", &[(text, 5)])
}

fn note(text: &str) -> F {
    let mut n = F::new("", "", FK::Note).hint(text);
    n.item = 6;
    n
}

fn button(label: &str, lead: &'static str, group: &'static str) -> F {
    let mut b = F::new("", "", FK::Note);
    b.button = label.into();
    b.lead = lead;
    b.group = group;
    b
}

/// A model: its facts, tests, contract, column lineage and partitions, with
/// Run with Downstream, Backfill Partitions and Versions.
fn inspector(d: &Value, m: &Value) -> Form {
    let run = can_run(d);
    let mut fields = vec![];
    let mut head = None;
    if run {
        // In the card's header, as the web's.
        head = Some(fields.len());
        let mut b = button("Run with Downstream", PLAY, "downstream");
        b.hidden = true;
        fields.push(b);
    }
    let fresh = s(m, "fresh").into_owned();
    let freshness = format!("{}{}", fresh_label(&fresh), if s(m, "freshness").is_empty() { String::new() } else { format!(" ({})", s(m, "freshness")) });
    let p = &m["partition"];
    // The web's Facts, three a line.
    fields.extend(super::connections::fact_grid(
        vec![
            ("Builds".into(), s(m, "name").into_owned(), 0),
            ("Freshness".into(), freshness, 14 + tone(&fresh)),
            ("Last built".into(), if s(m, "lastSuccess").is_empty() { "Never".to_string() } else { ago(&s(m, "lastSuccess")) }, 0),
            ("Rows".into(), m["lastRows"].as_i64().map_or("Unknown".to_string(), |n| n.to_string()), 0),
            ("Key".into(), strings(&m["key"]).join(", "), 0),
            ("Partitioned".into(), if p.is_object() { format!("by {} of {}", s(p, "grain"), s(p, "column")) } else { "No".into() }, 0),
            ("Action".into(), s(m, "action").into_owned(), 0),
        ],
        3,
    ));
    fields.push(heading("Tests"));
    let tests = arr(&m["tests"]);
    if tests.is_empty() {
        fields.push(note("No data tests."));
    }
    fields.extend(tests.iter().map(|x| F::line("", &[(test_label(x).as_str(), 2)])));
    let contract = arr(&m["contract"]);
    let requires = arr(&m["requires"]);
    if !contract.is_empty() || !requires.is_empty() {
        fields.push(heading("Contract"));
        fields.extend(contract.iter().map(|c| F::line("", &[(format!("{} {}", s(c, "name"), s(c, "type")).as_str(), 2)])));
        fields.extend(
            requires.iter().map(|r| F::line("", &[("Requires", 0), (format!("{}({})", s(r, "table"), strings(&r["columns"]).join(", ")).as_str(), 2)])),
        );
    }
    fields.push(heading("Column Lineage"));
    match m["lineage"].as_object().filter(|o| !o.is_empty()) {
        None => fields.push(note("The SQL's columns could not be traced.")),
        Some(o) => {
            let mut tbl = F::new("", "", FK::Note);
            tbl.table_head = vec!["Column".into(), "From".into()];
            // A break after each dot, so a long schema.table.column wraps
            // inside the inspector.
            tbl.table = o
                .iter()
                .map(|(c, from)| vec![c.clone(), if arr(from).is_empty() { "—".to_string() } else { strings(from).join("  ").replace('.', ".\u{200B}") }])
                .collect();
            // Both columns in mono, as the web's code.
            tbl.rows = 3;
            fields.push(tbl);
        }
    }
    if p.is_object() {
        fields.push(heading("Partitions"));
        let parts = arr(&m["partitions"]);
        if parts.is_empty() {
            fields.push(note("None built yet."));
        }
        for x in parts.iter().take(10) {
            let rest = format!("· {} rows · {}", x["rows"].as_i64().unwrap_or(0), ago(&s(x, "at")));
            fields.push(F::line("", &[(&*s(x, "partition"), 2), (rest.as_str(), 0)]));
        }
        if run && s(p, "grain") != "key" {
            fields.push(button("Backfill Partitions", "", "backfill"));
        }
    }
    if s(m, "materialize") != "view" {
        fields.push(button("Versions", HISTORY, "versions"));
    }
    let mut f = Form::new("pl-model", &short(&s(m, "name")), "GET", String::new(), fields);
    // The materialization beside the title, as the web's badge.
    f.tag = s(m, "materialize").into_owned();
    f.head = head;
    f.place = 5;
    // Beside the graph, as the web's inspector.
    f.inline = true;
    f.submit = String::new();
    f.cancel = "Close".into();
    // Versions and Backfill come back to it when they close.
    f.keep = true;
    f.act = Some(inspector_act);
    f
}

fn open_model(app: &crate::App, d: &Value, name: &str) {
    let Some(m) = model_of(d, name) else { return };
    OPEN.with(|o| *o.borrow_mut() = (d.clone(), name.to_string()));
    app.open_form(inspector(d, &m));
}

fn inspector_act(app: &crate::App, i: usize, _which: usize) {
    let group = app.form.borrow().as_ref().and_then(|f| f.fields.get(i).map(|x| x.group)).unwrap_or("");
    let (d, name) = OPEN.with(|o| o.borrow().clone());
    let Some(m) = model_of(&d, &name) else { return };
    match group {
        "downstream" => {
            app.drop_forms();
            start(app, &s(&d, "id"), json!({ "models": [name], "downstream": true }), "run");
        }
        "backfill" => app.open_form(backfill_form(&d, &m)),
        "versions" => {
            VERS.with(|v| {
                *v.borrow_mut() = Versions { pipeline: s(&d, "id").into_owned(), model: name.clone(), edit: s(&d, "access") == "edit", ..Versions::default() }
            });
            load_versions(app);
        }
        _ => {}
    }
}

// ---- Backfill --------------------------------------------------------------------------

/// Numbers between dashes, each of its width (4-2 or 4-2-2), the month and
/// day in range, as the web's month and date inputs give them.
fn dated(t: &str, parts: usize) -> bool {
    let p: Vec<&str> = t.split('-').collect();
    let widths = [4, 2, 2];
    if p.len() != parts || p.iter().zip(widths).any(|(x, w)| x.len() != w || !x.chars().all(|c| c.is_ascii_digit())) {
        return false;
    }
    let month: u32 = p[1].parse().unwrap_or(0);
    let day: u32 = p.get(2).map_or(1, |d| d.parse().unwrap_or(0));
    (1..=12).contains(&month) && (1..=31).contains(&day)
}

fn day_ok(t: &str) -> bool {
    dated(t, 3)
}

fn month_ok(t: &str) -> bool {
    dated(t, 2)
}

/// Backfill a partitioned model: from and to (days or months).
fn backfill_form(d: &Value, m: &Value) -> Form {
    let grain = s(&m["partition"], "grain").into_owned();
    let day = grain == "day";
    let mut words = F::new("", "", FK::Note).hint(&format!("Rebuilds each {grain} from the first to the last, then the models downstream."));
    words.item = 6;
    let date = |key: &'static str, label: &str| {
        let mut f = F::text(key, label).required().half().placeholder(if day { "YYYY-MM-DD" } else { "YYYY-MM" });
        f = if day { f.valid(day_ok, "Enter a day as YYYY-MM-DD.") } else { f.valid(month_ok, "Enter a month as YYYY-MM.") };
        f
    };
    let mut f = Form::new(
        "pl-backfill",
        &format!("Backfill {}", short(&s(m, "name"))),
        "POST",
        format!("/api/pipelines/{}/backfill", enc(&s(d, "id"))),
        vec![words, date("from", "From"), date("to", "To")],
    );
    f.submit = "Backfill".into();
    f.base = json!({ "model": s(m, "name") });
    f.data = json!({ "pipeline": s(d, "id") });
    f.local = Some(|app, body| {
        let pipeline = app.form.borrow().as_ref().map(|f| s(&f.data, "pipeline").into_owned()).unwrap_or_default();
        app.drop_forms();
        start(app, &pipeline, body, "backfill");
    });
    f
}

// ---- Versions --------------------------------------------------------------------------

fn load_versions(app: &crate::App) {
    let v = VERS.with(|v| v.borrow().clone());
    super::vulnerabilities::call(app, "GET", format!("/api/pipelines/{}/snapshots?model={}", enc(&v.pipeline), enc(&v.model)), None, |app, list| {
        VERS.with(|v| v.borrow_mut().list = arr(list));
        app.open_form(versions_form());
    });
}

/// The model's versions: View Rows on each (its version number), Roll Back
/// on the older ones, and the rows of the version viewed.
fn versions_form() -> Form {
    let v = VERS.with(|v| v.borrow().clone());
    let mut fields =
        vec![note("Each publication keeps a copy of the table. The last five are kept; rolling back publishes an old version's rows as a new version.")];
    if v.list.is_empty() {
        fields.push(note("No versions yet."));
    } else {
        let latest = v.list[0]["version"].as_i64();
        let mut tbl = F::new("", "", FK::Note);
        tbl.table_head = vec!["Version".into(), "Rows".into(), "Columns".into(), "From".into(), "When".into()];
        if v.edit {
            tbl.table_head.push(String::new());
            tbl.table_button = "Roll Back".into();
        }
        tbl.table = v
            .list
            .iter()
            .map(|x| {
                let mut r = vec![
                    format!("v{}", x["version"].as_i64().unwrap_or(0)),
                    x["rows"].as_i64().unwrap_or(0).to_string(),
                    arr(&x["columns"]).iter().map(|c| s(c, "name").into_owned()).collect::<Vec<_>>().join(", "),
                    if s(x, "runId").is_empty() { s(x, "reason").into_owned() } else { "A pipeline run".into() },
                    ago(&s(x, "createdAt")),
                ];
                if v.edit {
                    r.push(String::new());
                }
                r
            })
            .collect();
        // The version is a link to its rows; the newest has no Roll Back.
        tbl.table_marks = v.list.iter().map(|x| if v.edit && x["version"].as_i64() == latest { 1 | 2 } else { 1 }).collect();
        tbl.group = "versions";
        fields.push(tbl);
    }
    if v.rows.is_object() {
        let mut h = F::new("", &format!("Version {}", v.viewing), FK::Note);
        h.item = 2;
        fields.push(h);
        let heads = result_heads(&v.rows);
        if !heads.is_empty() {
            let mut tbl = F::new("", "", FK::Note);
            tbl.table_head = heads;
            tbl.table = result_rows(&v.rows);
            fields.push(tbl);
        }
        fields.push(note(&result_words(&v.rows)));
    }
    let mut f = Form::new("pl-versions", &format!("Versions of {}", short(&v.model)), "GET", String::new(), fields);
    f.wide = true;
    f.submit = String::new();
    f.cancel = "Close".into();
    f.act = Some(versions_act);
    f
}

fn versions_act(app: &crate::App, _i: usize, which: usize) {
    let v = VERS.with(|v| v.borrow().clone());
    match which {
        w if w >= 200 => {
            let Some(x) = v.list.get(which - 200) else { return };
            let n = x["version"].as_i64().unwrap_or(0);
            VERS.with(|v| v.borrow_mut().viewing = n);
            let path = format!("/api/pipelines/{}/snapshots/rows?model={}&version={n}&limit=50", enc(&v.pipeline), enc(&v.model));
            super::vulnerabilities::call(app, "GET", path, None, |app, rows| {
                VERS.with(|v| v.borrow_mut().rows = rows.clone());
                app.open_form(versions_form());
            });
        }
        100..=199 => {
            let Some(x) = v.list.get(which - 100) else { return };
            let body = json!({ "model": v.model, "version": x["version"] });
            super::vulnerabilities::call(app, "POST", format!("/api/pipelines/{}/rollback", enc(&v.pipeline)), Some(body), |app, _| {
                again(app);
                load_versions(app);
            });
        }
        _ => {}
    }
}

// ---- Clicks ----------------------------------------------------------------------------

fn page(app: &crate::App) -> Option<(Vec<Value>, Value)> {
    page_data(app)
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "pl-new" {
        return false;
    }
    if let Some((folders, x)) = page(app) {
        app.open_form(settings_form(None, &x, &folders));
    }
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some((folders, x)) = page(app) else { return };
    let d = &x["detail"];
    let r = row.max(0) as usize;
    match (sid, id) {
        (_, "pl-settings") => app.open_form(settings_form(Some(d), &x, &folders)),
        (_, "pl-run") => start(app, &s(d, "id"), json!({}), "run"),
        ("pl-graph", "link") => {
            if let Some(name) = graph_node(d, r, item.max(0) as usize) {
                open_model(app, d, &name);
            }
        }
        ("pl-runs", "link" | "row") => {
            if let Some(run) = arr(&d["runs"]).get(r) {
                open_run(app, &s(d, "id"), &s(run, "id"));
            }
        }
        ("pl-semantic", "toggle") => {
            let measures = arr(&d["semantic"]["measures"]);
            let dims = arr(&d["semantic"]["dimensions"]);
            let mut sem = semantic(d);
            let flip = |list: &mut Vec<String>, name: String| {
                if let Some(at) = list.iter().position(|x| *x == name) {
                    list.remove(at);
                } else {
                    list.push(name);
                }
            };
            // The legend, the measures, the legend, the dimensions.
            if (1..=measures.len()).contains(&r) {
                flip(&mut sem.measures, s(&measures[r - 1], "name").into_owned());
            } else if let Some(x) = r.checked_sub(measures.len() + 2).and_then(|i| dims.get(i)) {
                flip(&mut sem.dimensions, s(x, "name").into_owned());
            } else {
                return;
            }
            SEM.with(|x| *x.borrow_mut() = sem);
            app.render();
        }
        (_, "pl-metrics") => {
            let sem = semantic(d);
            if sem.measures.is_empty() {
                return;
            }
            SEM.with(|x| *x.borrow_mut() = sem.clone());
            let body = json!({ "measures": sem.measures, "dimensions": sem.dimensions });
            super::vulnerabilities::call(app, "POST", format!("/api/pipelines/{}/metrics", enc(&s(d, "id"))), Some(body), |app, v| {
                SEM.with(|x| x.borrow_mut().metrics = v.clone());
                app.render();
            });
        }
        _ => {}
    }
}

/// The pipeline picker: another pipeline, without the last one's run.
pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    if (sid, id) != ("pl-picker", "row-0") {
        return;
    }
    let Some((_, x)) = page(app) else { return };
    let Some(p) = arr(&x["pipelines"]).get(i.max(0) as usize).cloned() else { return };
    set_chosen(&s(&p, "id"));
    RUN.with(|r| *r.borrow_mut() = (String::new(), Value::Null));
    again(app);
}

/// No text boxes on the page itself.
pub fn edit(_app: &crate::App, _sid: &str, _row: i32, _text: &str) {}

pub fn demo_form(id: &str) -> Option<Form> {
    let d = demo_data();
    let x = demo_extra();
    let folders = arr(&d["/workspaces/w1/folders"]);
    let detail = d["/pipelines/p1"].clone();
    let daily = model_of(&detail, "analytics.orders_daily")?;
    OPEN.with(|o| *o.borrow_mut() = (detail.clone(), "analytics.orders_daily".into()));
    let versions = |rows: bool| {
        VERS.with(|v| {
            *v.borrow_mut() = Versions {
                pipeline: "p1".into(),
                model: "analytics.orders_daily".into(),
                edit: true,
                list: arr(&d["/pipelines/p1/snapshots?model=analytics.orders_daily"]),
                rows: if rows { d["/pipelines/p1/snapshots/rows"].clone() } else { Value::Null },
                viewing: if rows { 4 } else { 0 },
            }
        });
        versions_form()
    };
    match id {
        "new" => Some(settings_form(None, &x, &folders)),
        "settings" => Some(settings_form(Some(&detail), &x, &folders)),
        "inspect" => Some(inspector(&detail, &daily)),
        "inspect-clean" => model_of(&detail, "staging.orders_clean").map(|m| inspector(&detail, &m)),
        "backfill" => Some(backfill_form(&detail, &daily)),
        "versions" => Some(versions(false)),
        "rows" => Some(versions(true)),
        "run" => Some(run_form(&d["/pipelines/p1/runs/pr1"])),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static PIPELINES: Spec = Spec {
    slug: "pipelines",
    crumb: "Automation › Pipelines",
    title: "Pipelines",
    description: "Data models built from SQL Actions into the workspace's data tables, in dependency order, tested and versioned.",
    tab_names: &[],
    // The tab reads the folders (for Settings); the pipelines and the one
    // shown come with the page (extra), since a model's key and accepted
    // values are kept.
    tabs: &[Tab {
        path: "/api/workspaces/{workspace}/folders",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Pipeline", 280.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No pipelines in this workspace.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/workspaces/w1/folders"]]),
    }],
    web: "/#Pipelines",
    live: "",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    fn detail() -> Value {
        json!({
            "id": "p1", "name": "Orders analytics", "description": "Rolled up by day.", "folderId": "f1", "folder": "Imports",
            "autoRefresh": true, "runOnSourceChange": false, "owner": "dana", "version": 3, "access": "edit",
            "semantic": { "measures": [{ "name": "revenue", "model": "a.d", "sql": "sum(revenue)", "description": "" }], "dimensions": [] },
            "sources": ["shop.orders"],
            "models": [
                { "name": "s.c", "materialize": "table", "partition": null, "upstream": [], "reads": ["shop.orders"] },
                { "name": "a.d", "materialize": "incremental", "partition": { "grain": "day", "column": "day" }, "upstream": ["s.c"], "reads": ["s.c", "shop.orders"] },
                { "name": "a.b", "materialize": "view", "partition": null, "upstream": [], "reads": ["shop.orders"] },
            ],
        })
    }

    #[test]
    fn settings_send_what_the_web_sends() {
        let x = json!({ "workspace": { "id": "w1", "role": "owner" } });
        let folders = vec![json!({ "id": "f1", "name": "Imports" }), json!({ "id": "f2", "name": "Maintenance" })];
        let f = settings_form(Some(&detail()), &x, &folders);
        assert_eq!((f.method, f.path.as_str(), f.submit.as_str()), ("PUT", "/api/pipelines/p1", "Save Pipeline"));
        assert_eq!(
            f.body(),
            json!({
                "workspaceId": "w1", "name": "Orders analytics", "description": "Rolled up by day.", "folderId": "f1",
                "autoRefresh": true, "runOnSourceChange": false,
                "semantic": { "measures": [{ "name": "revenue", "model": "a.d", "sql": "sum(revenue)", "description": "" }], "dimensions": [] },
                "version": 3,
            })
        );
        let mut n = settings_form(None, &x, &folders);
        assert_eq!((n.method, n.title.as_str(), n.submit.as_str()), ("POST", "New Pipeline", "Create Pipeline"));
        n.field("name").expect("name").value = "Stats".into();
        assert_eq!(n.body()["semantic"], json!({ "measures": [], "dimensions": [] }));
        assert_eq!(n.body()["folderId"], "");
        assert_eq!(n.body()["version"], 0);
        // A folder must be chosen, and the semantic layer must be JSON.
        assert!(!n.check());
        n.field("folderId").expect("folder").choose("f2");
        n.field("_semantic").expect("semantic").value = "{ nope".into();
        assert!(!n.check());
    }

    #[test]
    fn backfill_and_the_graph_read_as_the_web() {
        let d = detail();
        let m = model_of(&d, "a.d").expect("model");
        let mut f = backfill_form(&d, &m);
        f.field("from").expect("from").value = "2026-11-20".into();
        f.field("to").expect("to").value = "2026-11-22".into();
        assert!(f.check());
        assert_eq!(f.body(), json!({ "model": "a.d", "from": "2026-11-20", "to": "2026-11-22" }));
        assert_eq!(f.path, "/api/pipelines/p1/backfill");
        // Sources first, then each model a step after its upstream, by name.
        let n = nodes(&d);
        let n: Vec<(&str, usize)> = n.iter().map(|(a, b)| (a.as_str(), *b)).collect();
        assert_eq!(n, vec![("shop.orders", 0), ("a.b", 1), ("s.c", 1), ("a.d", 2)]);
        assert!(!day_ok("2026-13-01") && !day_ok("2026-11") && month_ok("2026-11") && !month_ok("2026-1"));
        assert_eq!(test_label(&json!({ "kind": "accepted_values", "columns": ["region"], "values": ["eu", "us"] })), "region in eu, us");
        assert_eq!(test_label(&json!({ "kind": "not_null", "columns": ["day", "region"] })), "not null day, region");
        assert_eq!(test_label(&json!({ "kind": "relationship", "columns": ["c"], "ref": "shop.customers.id" })), "c → shop.customers.id");
    }
}
