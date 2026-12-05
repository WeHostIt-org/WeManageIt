//! Alert Rules (Observe), as the web's page: the verdict over every rule's
//! instances, the search and the Kind and State filters, then a panel for
//! each folder with its groups' rules (their states, health and last
//! evaluation, with Edit and Pause or Resume). A rule opens as its own page:
//! its folder, group and health, Pause or Resume, Delete and Edit, its
//! Instances, State History and Queries on tabs, and its Details beside
//! them.
//!
//! Native: everything but Delete. New Rule and Edit open the web's editor
//! as a dialog (name and kind, queries and expressions with the condition,
//! timing and states, labels, notification text and maintenance windows,
//! with Preview); a query is a monospace text box rather than the web's
//! language editors. Import checks a Prometheus or Grafana rule file with a
//! dry run, then imports it. Deleting a rule removes its state and history
//! for good, so it opens the page in the browser.

use std::cell::{Cell, RefCell};
use std::rc::Rc;
use std::sync::Mutex;

use serde_json::{json, Map, Value};
use slint::ComponentHandle;

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::{choose, input};
use crate::kube::{row, sec, t, Cx};
use crate::TableCell;

/// Lucide's plus and trash-2.
const PLUS: &str = "M5 12h14 M12 5v14";
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2 M10 11v6 M14 11v6";

/// The data source of a server-side expression.
pub(crate) const EXPR: &str = "__expr__";

const KINDS: [(&str, &str); 3] = [("", "Alerting and recording"), ("alert", "Alerting"), ("record", "Recording")];
const STATES: [(&str, &str); 7] =
    [("", "Any state"), ("firing", "Firing"), ("pending", "Pending"), ("normal", "Normal"), ("nodata", "No data"), ("error", "Error"), ("paused", "Paused")];
const RANGES: [i64; 8] = [300, 600, 900, 1800, 3600, 10800, 21600, 86400];
const REDUCERS: [&str; 6] = ["last", "mean", "min", "max", "sum", "count"];
const EVALUATORS: [(&str, &str); 4] = [("gt", "is above"), ("lt", "is below"), ("within_range", "is within"), ("outside_range", "is outside")];
const TYPES: [(&str, &str); 5] =
    [("math", "Math"), ("reduce", "Reduce"), ("threshold", "Threshold"), ("resample", "Resample"), ("classic_conditions", "Classic condition")];
const NO_DATA: [(&str, &str); 4] = [("NoData", "Show No data"), ("Alerting", "Fire"), ("OK", "Treat as normal"), ("KeepLast", "Keep the last state")];
const EXEC_ERR: [(&str, &str); 4] = [("Error", "Show Error"), ("Alerting", "Fire"), ("OK", "Treat as normal"), ("KeepLast", "Keep the last state")];
const SEVERITIES: [(&str, &str); 4] = [("", "None"), ("critical", "Critical"), ("warning", "Warning"), ("info", "Information")];
const MODES: [(&str, &str); 3] = [("", "Keep (strict)"), ("dropNN", "Drop"), ("replaceNN", "Replace with a value")];
const DOWN: [&str; 5] = ["mean", "min", "max", "sum", "last"];
const UP: [(&str, &str); 3] = [("fillna", "Leave gaps"), ("pad", "Repeat the last value"), ("backfilling", "Use the next value")];
/// The annotations the editor has boxes for; the rest are "Other annotations".
const ANNOTATIONS: [&str; 3] = ["summary", "description", "runbook_url"];
const DETAIL_TABS: [&str; 3] = ["Instances", "State History", "Queries"];

/// The rule open as its own page (the web's ?uid=), read off the UI
/// thread with the page's data.
static OPEN: Mutex<String> = Mutex::new(String::new());

fn open_uid() -> String {
    OPEN.lock().map(|o| o.clone()).unwrap_or_default()
}

fn set_open(uid: &str) {
    if let Ok(mut o) = OPEN.lock() {
        *o = uid.to_string();
    }
}

#[derive(Default, Clone)]
struct Filter {
    search: String,
    /// Places in KINDS and STATES.
    kind: usize,
    state: usize,
}

thread_local! {
    static FILTER: RefCell<Filter> = RefCell::new(Filter::default());
    /// The open rule's tab: Instances, State History or Queries.
    static TAB: Cell<i32> = const { Cell::new(0) };
}

// ---- Data ------------------------------------------------------------------------------

/// The rules (read here, not through the tab: the catalog drops label
/// names such as env and every instance's value), the folders, the data
/// sources and maintenance windows the editor offers, and the open rule's
/// instances and history.
pub async fn extra(client: &wemanageit::Client) -> Value {
    let get = |p: String| async move { client.call("GET", &p, &[], None).await };
    let (rules, error) = match get("/api/observe/rules".into()).await {
        Ok(v) => (v, String::new()),
        Err(e) => (Value::Null, crate::pages::explain(&e)),
    };
    let folders = get("/api/dashboard-folders".into()).await.unwrap_or_else(|_| json!([]));
    let (sources, sources_error) = match get("/api/observe/datasources".into()).await {
        Ok(v) => (v, String::new()),
        Err(e) => (json!([]), crate::pages::explain(&e)),
    };
    // Maintenance windows are Status's: only where the edition serves uptime.
    let windows = if crate::nav::serves_module("uptime") { get("/api/uptime/maintenance".into()).await.unwrap_or_else(|_| json!([])) } else { json!([]) };
    let uid = open_uid();
    let (state, history) = if uid.is_empty() {
        (Value::Null, Value::Null)
    } else {
        let e = crate::search::encode(&uid);
        (answer(get(format!("/api/observe/rules/{e}/state")).await), answer(get(format!("/api/observe/rules/{e}/history")).await))
    };
    json!({
        "rules": rules,
        "error": error,
        "folders": folders,
        "sources": sources,
        "sourcesError": sources_error,
        "windows": windows,
        "open": uid,
        "state": state,
        "history": history,
    })
}

fn answer(r: wemanageit::Result<Value>) -> Value {
    match r {
        Ok(v) => json!({ "data": v }),
        Err(e) => json!({ "error": crate::pages::explain(&e) }),
    }
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let uid = open_uid();
    json!({
        "rules": d["/observe/rules"],
        "error": "",
        "folders": d["/dashboard-folders"],
        "sources": d["/observe/datasources"],
        "sourcesError": "",
        // The web harness's maintenance windows (Status › Maintenance).
        "windows": [{ "id": "w1", "title": "NAS firmware update" }, { "id": "w2", "title": "Weekly media restart" }],
        "open": uid,
        "state": { "data": d[format!("/observe/rules/{uid}/state").as_str()] },
        "history": { "data": d[format!("/observe/rules/{uid}/history").as_str()] },
    })
}

/// The demo with High CPU open (`rules+open`, `rules+history`,
/// `rules+queries`); anything else shows the list.
pub fn demo_view(which: &str) {
    let tab = match which {
        "open" => 0,
        "history" => 1,
        "queries" => 2,
        _ => {
            set_open("");
            return;
        }
    };
    set_open("r1");
    TAB.with(|t| t.set(tab));
}

fn page(app: &crate::App) -> Option<Value> {
    page_data(app).map(|(_, x)| x)
}

fn ago(iso: &str) -> String {
    crate::infra::ago(iso, super::now())
}

fn enc(x: &str) -> String {
    crate::search::encode(x)
}

/// String(v), as the web shows a value.
fn text_of(v: &Value) -> String {
    match v {
        Value::String(x) => x.clone(),
        Value::Null => String::new(),
        other => other.to_string(),
    }
}

/// A number as JavaScript writes it: 60, 93.4, 0.0042.
fn number(v: &Value) -> String {
    if let Some(i) = v.as_i64() {
        return i.to_string();
    }
    match v.as_f64() {
        Some(f) if f.fract() == 0.0 && f.abs() < 1e15 => format!("{}", f as i64),
        Some(f) => format!("{f}"),
        None => text_of(v),
    }
}

/// An instance's value, or Unknown.
fn value_text(v: &Value) -> String {
    if v.is_null() {
        "Unknown".into()
    } else {
        number(v)
    }
}

/// Number(text) as JSON: empty is 0, and what is not a number is null.
fn num_of(text: &str) -> Value {
    let t = text.trim();
    if t.is_empty() {
        return json!(0);
    }
    t.parse::<i64>().map(Value::from).or_else(|_| t.parse::<f64>().map(Value::from)).unwrap_or(Value::Null)
}

/// The web's stateTone: a Status tone (1 good, 2 warn, 3 bad, 4 neutral,
/// 9 unknown) and its word.
pub(crate) fn state_tone(k: &str) -> (i32, String) {
    let (tone, word) = match k {
        "normal" => (1, "Normal"),
        "pending" => (2, "Pending"),
        "firing" => (3, "Firing"),
        "recovering" => (2, "Recovering"),
        "nodata" => (9, "No data"),
        "error" => (3, "Error"),
        "recorded" => (4, "Recorded"),
        other => return (4, other.to_string()),
    };
    (tone, word.to_string())
}

/// The web's healthTone.
fn health_tone(h: &str) -> (i32, String) {
    let (tone, word) = match h {
        "ok" => (1, "Healthy"),
        "error" => (3, "Evaluation error"),
        "nodata" => (9, "No data"),
        "paused" => (4, "Paused"),
        "unknown" => (9, "Not evaluated yet"),
        other => return (9, if other.is_empty() { "Unknown".to_string() } else { other.to_string() }),
    };
    (tone, word.to_string())
}

/// A Status tone as the header's Status level.
fn meta_level(tone: i32) -> i32 {
    match tone {
        1 => 3,
        2 => 1,
        3 => 2,
        9 => 5,
        _ => 4,
    }
}

/// A Status tone as a dialog table's badge (0 neutral, 1 good, 2 warn, 3 bad).
fn badge_tone(tone: i32) -> i32 {
    if (1..=3).contains(&tone) {
        tone
    } else {
        0
    }
}

/// The web's labelsText: name=value, without __name__.
pub(crate) fn labels_text(l: &Value) -> String {
    l.as_object()
        .map(|o| o.iter().filter(|(k, _)| k.as_str() != "__name__").map(|(k, v)| format!("{k}={}", text_of(v))).collect::<Vec<_>>().join(", "))
        .unwrap_or_default()
}

fn status(tone: i32, text: impl Into<String>) -> crate::KLine {
    crate::KLine { kind: 2, tone, text: text.into().into(), ..Default::default() }
}

/// Small grey words under a cell (the web's ox-detail).
fn small(text: impl Into<String>) -> crate::KLine {
    crate::KLine { kind: 12, text: text.into().into(), ..Default::default() }
}

fn lines_cell(lines: Vec<crate::KLine>) -> crate::KCell {
    let mut c = t("");
    c.lines = super::model(lines);
    c
}

/// The web's StateCounts: a Status for each state with instances.
fn state_counts(state: &Value) -> Vec<crate::KLine> {
    let mut out = vec![];
    // The web's order: what needs attention first.
    const ORDER: [&str; 7] = ["firing", "pending", "recovering", "error", "nodata", "normal", "recorded"];
    if let Some(o) = state.as_object() {
        let mut keys: Vec<&String> = o.keys().collect();
        keys.sort_by_key(|k| ORDER.iter().position(|x| x == k).unwrap_or(ORDER.len()));
        for k in keys {
            let n = o[k.as_str()].as_i64().unwrap_or(0);
            if n > 0 {
                let (tone, word) = state_tone(k);
                out.push(status(tone, format!("{n} {}", word.to_lowercase())));
            }
        }
    }
    if out.is_empty() {
        out.push(status(9, "No instances"));
    }
    out
}

fn folder_name(x: &Value, id: &str) -> String {
    if id.is_empty() {
        return "General".into();
    }
    arr(&x["folders"]).iter().find(|f| s(f, "id") == id).map(|f| s(f, "title").into_owned()).unwrap_or_else(|| "A folder you cannot see".into())
}

fn paused(r: &Value) -> bool {
    r["paused"].as_bool() == Some(true)
}

/// The rules the search and filters keep.
fn filtered(x: &Value) -> Vec<Value> {
    let f = FILTER.with(|f| f.borrow().clone());
    let q = f.search.to_lowercase();
    let kind = KINDS.get(f.kind).map_or("", |k| k.0);
    let state = STATES.get(f.state).map_or("", |k| k.0);
    arr(&x["rules"])
        .into_iter()
        .filter(|r| {
            (q.is_empty() || format!("{} {}", s(r, "title"), labels_text(&r["labels"])).to_lowercase().contains(&q))
                && (kind.is_empty() || s(r, "kind") == kind)
                && (state.is_empty() || if state == "paused" { paused(r) } else { r["state"][state].as_i64().unwrap_or(0) > 0 })
        })
        .collect()
}

/// Rules by folder, then group, in the order first seen.
type Groups = Vec<(String, Vec<(String, Vec<Value>)>)>;

fn grouped(list: &[Value]) -> Groups {
    let mut out: Groups = vec![];
    for r in list {
        let folder = s(&r["group"], "folderId").into_owned();
        let group = s(&r["group"], "name").into_owned();
        let at = match out.iter().position(|f| f.0 == folder) {
            Some(i) => i,
            None => {
                out.push((folder, vec![]));
                out.len() - 1
            }
        };
        let groups = &mut out[at].1;
        match groups.iter_mut().find(|g| g.0 == group) {
            Some(g) => g.1.push(r.clone()),
            None => groups.push((group, vec![r.clone()])),
        }
    }
    out
}

/// What every rule's instances add up to: firing, pending and errors.
fn totals(rules: &[Value]) -> (i64, i64, i64) {
    let sum = |k: &str| rules.iter().map(|r| r["state"][k].as_i64().unwrap_or(0)).sum::<i64>();
    (sum("firing"), sum("pending"), sum("error"))
}

fn can_write(app: &crate::App) -> bool {
    app.ui.upgrade().is_some_and(|ui| super::is_operator(&ui.global::<crate::AppState>()))
}

fn item(id: &str, label: &str, primary: bool) -> crate::ActionItem {
    crate::ActionItem { id: id.into(), label: label.into(), primary, needs_row: false, danger: false }
}

// ---- The list --------------------------------------------------------------------------

fn rule_row(r: &Value, write: bool) -> crate::KRow {
    let detail = if s(r, "kind") == "record" {
        format!("Records {}", s(&r["record"], "metric"))
    } else {
        let l = labels_text(&r["labels"]);
        if l.is_empty() {
            "No labels".into()
        } else {
            l
        }
    };
    let h = if paused(r) { "paused".to_string() } else { s(r, "health").into_owned() };
    let (ht, hw) = health_tone(&h);
    let mut health = vec![status(ht, hw)];
    if !s(r, "lastError").is_empty() {
        health.push(small(s(r, "lastError").into_owned()));
    }
    let last = if s(r, "lastEval").is_empty() { "Never".to_string() } else { ago(&s(r, "lastEval")) };
    let mut cells = vec![
        t(s(r, "title").into_owned()).link().sub(detail),
        {
            let mut c = lines_cell(state_counts(&r["state"]));
            c.tone = 30;
            c
        },
        lines_cell(health),
        t(last),
    ];
    if write {
        let mut b = t("");
        b.button = "Edit".into();
        b.button2 = if paused(r) { "Resume" } else { "Pause" }.into();
        b.plain2 = true;
        cells.push(b);
    }
    row(cells)
}

fn list_bands(x: &Value, write: bool, missing: bool) -> Vec<crate::KBand> {
    use crate::kube::{notice, one};
    let mut bands = vec![];
    let error = s(x, "error");
    if !error.is_empty() {
        bands.push(one(notice(&error, 3)));
    }
    if missing {
        bands.push(one(notice("That rule is not available: it may have been deleted, or you may not see its folder.", 3)));
    }
    let rules = arr(&x["rules"]);
    let loaded = x["rules"].is_array();
    // The verdict, as the web's.
    if loaded {
        let (firing, pending, errors) = totals(&rules);
        let (words, tone) = if firing > 0 {
            (format!("{firing} {} firing", if firing == 1 { "instance is" } else { "instances are" }), 3)
        } else if pending > 0 {
            (format!("{pending} pending, none firing"), 2)
        } else {
            ("Nothing is firing".to_string(), 1)
        };
        let mut v = sec("ar-verdict", 15, "");
        v.note = words.into();
        v.note_tone = tone;
        // The errors on the same line, as the web's.
        if errors > 0 {
            v.columns = super::model(vec![slint::SharedString::from(format!("{errors} with evaluation errors"))]);
        }
        bands.push(one(v));
    }
    let f = FILTER.with(|f| f.borrow().clone());
    let kinds: Vec<String> = KINDS.iter().map(|k| k.1.to_string()).collect();
    let states: Vec<String> = STATES.iter().map(|k| k.1.to_string()).collect();
    bands.push(one(crate::panels::filters(
        "ar-filters",
        vec![input("Search", &f.search, "Title or label", ""), choose("Kind", &kinds, f.kind, ""), choose("State", &states, f.state, "")],
        &[260.0, 220.0, 170.0],
    )));
    if loaded && rules.is_empty() {
        let mut e = sec("ar-empty", 14, "No Alert Rules Yet");
        e.note = format!(
            "Rules evaluate queries on a schedule and raise alerts in {} when a condition holds. You can also import Prometheus or Grafana rule files.",
            crate::nav::product()
        )
        .into();
        if write {
            e.buttons = super::model(vec![crate::kube::act("ar-new", "New Rule", true)]);
        }
        bands.push(one(e));
    }
    for (fi, (folder, groups)) in grouped(&filtered(x)).iter().enumerate() {
        let n: usize = groups.iter().map(|g| g.1.len()).sum();
        let (cols, widths): (Vec<&str>, Vec<f32>) = if write {
            (vec!["Rule", "State", "Health", "Last evaluation", ""], vec![0.27, 0.25, 0.15, 0.15, 0.18])
        } else {
            (vec!["Rule", "State", "Health", "Last evaluation"], vec![0.33, 0.29, 0.2, 0.18])
        };
        // The web's folder card: its heading, then each group's line over
        // the group's own table.
        let mut parts = vec![];
        for (gi, (g, list)) in groups.iter().enumerate() {
            let every = list.first().map(|r| number(&r["group"]["intervalSeconds"])).unwrap_or_default();
            let mut line = sec(&format!("ar-group-{fi}-{gi}"), 5, if gi == 0 { folder_name(x, folder) } else { String::new() }.as_str());
            if gi == 0 {
                line.meta = format!("{n} rules").into();
            }
            line.rows = super::model(vec![row(vec![t(format!("Group {g} · every {every} s"))])]);
            parts.push(line);
            let rows = list.iter().map(|r| rule_row(r, write)).collect();
            parts.push(crate::kube::table(sec(&format!("ar-folder-{fi}-{gi}"), 0, ""), &cols, &widths, rows));
        }
        bands.push(crate::kube::joined(parts));
    }
    bands
}

// ---- A rule's page ---------------------------------------------------------------------

fn instances_sec(state: &Value) -> crate::KSec {
    if let Some(e) = state["error"].as_str() {
        return crate::kube::notice(e, 3);
    }
    let mut k = sec("ar-instances", 0, "");
    if !state["data"].is_array() {
        k.note = "Loading its instances…".into();
        return k;
    }
    let list = arr(&state["data"]);
    if list.is_empty() {
        k.note = "No instances yet.".into();
        return k;
    }
    let rows = list
        .iter()
        .map(|i| {
            let l = labels_text(&i["labels"]);
            let (tone, word) = state_tone(&s(i, "state"));
            let mut st = vec![status(tone, word)];
            if i["silenced"].as_bool() == Some(true) {
                st.push(small("Silenced"));
            }
            row(vec![
                t(if l.is_empty() { "No labels".to_string() } else { l }),
                lines_cell(st),
                t(value_text(&i["value"])).tone(21),
                t(ago(&s(i, "startedAt"))),
            ])
        })
        .collect();
    crate::kube::table(k, &["Labels", "State", "Value", "Since"], &[0.44, 0.2, 0.14, 0.22], rows)
}

fn history_sec(hist: &Value) -> crate::KSec {
    if let Some(e) = hist["error"].as_str() {
        return crate::kube::notice(e, 3);
    }
    let mut k = sec("ar-history", 0, "");
    if !hist["data"].is_array() {
        k.note = "Loading its history…".into();
        return k;
    }
    let list = arr(&hist["data"]);
    if list.is_empty() {
        k.note = "No state changes yet.".into();
        return k;
    }
    let rows = list
        .iter()
        .map(|h| {
            let from = s(h, "from").into_owned();
            let from = if from.is_empty() { "New".to_string() } else { state_tone(&from).1 };
            let (tone, word) = state_tone(&s(h, "to"));
            let mut change = t(format!("{from} →"));
            change.lines = super::model(vec![status(tone, word)]);
            row(vec![t(super::wscommon::when(&s(h, "at"))), t(labels_text(&h["labels"])), change, t(value_text(&h["value"])).tone(21)])
        })
        .collect();
    crate::kube::table(k, &["When", "Labels", "Change", "Value"], &[0.26, 0.34, 0.24, 0.16], rows)
}

fn queries_sec(r: &Value) -> crate::KSec {
    let mut k = sec("ar-queries", 2, "");
    let condition = s(r, "condition").into_owned();
    let rows: Vec<crate::KRow> = arr(&r["queries"])
        .iter()
        .map(|q| {
            let mut cells = vec![t(s(q, "refId").into_owned()).bold()];
            if is_expr(q) {
                cells.push(t(format!("Expression {}:", text_of(&q["type"]))));
                cells.push(t(text_of(&q["expression"])).mono());
            } else {
                let code = ["expr", "query", "rawSql"].iter().find(|k| !q[**k].is_null()).map(|k| text_of(&q[*k])).unwrap_or_else(|| q.to_string());
                cells.push(t(code).mono());
            }
            if s(q, "refId") == condition {
                cells.push(t("Condition").tone(5));
            }
            let mut x = row(cells);
            x.kind = 27;
            x
        })
        .collect();
    if rows.is_empty() {
        k.note = "No queries.".into();
    }
    k.rows = super::model(rows);
    k
}

fn details_sec(r: &Value) -> crate::KSec {
    let fact = |label: &str, value: String| row(vec![t(label).sub(if value.is_empty() { "—".to_string() } else { value })]);
    let runbook = s(&r["annotations"], "runbook_url").into_owned();
    let took = r["lastDurationMs"].as_f64().filter(|ms| *ms != 0.0).map(|_| format!("{} ms", number(&r["lastDurationMs"]))).unwrap_or_else(|| "Unknown".into());
    let mut rows = vec![
        fact("Pending period", s(r, "for").into_owned()),
        fact("Keep firing for", s(r, "keepFiringFor").into_owned()),
        fact("No data", s(r, "noDataState").into_owned()),
        fact("Errors", s(r, "execErrState").into_owned()),
        fact("Labels", labels_text(&r["labels"])),
        fact("Summary", s(&r["annotations"], "summary").into_owned()),
        row(vec![if runbook.is_empty() { t("Runbook").sub("—") } else { t("Runbook").sub(runbook).link() }]),
        fact("Last evaluation", if s(r, "lastEval").is_empty() { "Never".into() } else { ago(&s(r, "lastEval")) }),
        fact("Took", took),
        fact("Changed by", s(r, "updatedBy").into_owned()),
    ];
    if !s(r, "lastError").is_empty() {
        rows.push(row(vec![t("").sub(s(r, "lastError").into_owned()).tone(3)]));
    }
    let mut k = sec("ar-details", 1, "Details");
    k.rows = super::model(rows);
    k.widths = super::model(vec![300.0]);
    k
}

fn draw_detail(st: &crate::AppState, x: &Value, r: &Value, write: bool) {
    use crate::kube::{notice, one};
    let null = Value::Null;
    let mine = s(x, "open") == s(r, "uid");
    let (state, hist) = if mine { (&x["state"], &x["history"]) } else { (&null, &null) };
    let tab = TAB.with(Cell::get).clamp(0, 2);
    st.set_list_title((&*s(r, "title")).into());
    let mut bands = vec![];
    if !s(r, "provisionedFrom").is_empty() {
        bands.push(one(notice(&format!("Provisioned from {}; edits here may be replaced.", s(r, "provisionedFrom")), 0)));
    }
    if !s(r, "sloId").is_empty() {
        bands.push(one(notice("Managed by an SLO; change the SLO instead.", 0)));
    }
    // The tabs carry their counts once read, as the web's badges.
    let count = |v: &Value| v["data"].as_array().map(|a| a.len());
    let label = |l: &str, n: Option<usize>| n.map_or_else(|| l.to_string(), |n| format!("{l} {n}"));
    let mut tabs = sec("ar-tabs", 23, "");
    let mut tr = row(vec![t(label(DETAIL_TABS[0], count(state))), t(label(DETAIL_TABS[1], count(hist))), t(DETAIL_TABS[2])]);
    tr.pick = tab;
    tabs.rows = super::model(vec![tr]);
    bands.push(one(tabs));
    let main = match tab {
        0 => instances_sec(state),
        1 => history_sec(hist),
        _ => queries_sec(r),
    };
    bands.push(crate::kube::two_own(main, details_sec(r), 0.64));
    let mut head = vec![item("ar-back", "All Rules", false)];
    if write {
        head.push(item("ar-toggle", if paused(r) { "Resume" } else { "Pause" }, false));
        head.push(item("ar-delete", "Delete", false));
        head.push(item("ar-edit", "Edit", true));
    }
    crate::panels::show(st, "rules", "", head, bands);
    let h = if paused(r) { "paused".to_string() } else { s(r, "health").into_owned() };
    let (ht, hw) = health_tone(&h);
    st.set_list_tag(if s(r, "kind") == "record" { "Recording rule" } else { "Alert rule" }.into());
    st.set_list_meta(super::model(vec![
        crate::MetaPart {
            text: format!(
                "{} · {} · every {} s ·",
                folder_name(x, &s(&r["group"], "folderId")),
                s(&r["group"], "name"),
                number(&r["group"]["intervalSeconds"])
            )
            .into(),
            tone: -1,
        },
        crate::MetaPart { text: hw.into(), tone: meta_level(ht) },
    ]));
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (_, x) = data(p);
    let write = super::is_operator(st);
    st.set_list_crumbs(crate::kube::strings(&["Observe".into(), "Alert Rules".into()]));
    st.set_list_tabs(slint::ModelRc::default());
    // The editor is the page, as the web's: Observe / Alert Rules / the rule.
    if st.get_form_open() && st.get_form_place() == 7 {
        let title = st.get_form_title().to_string();
        let crumb = title.strip_prefix("Edit ").unwrap_or(&title).to_string();
        st.set_list_crumbs(crate::kube::strings(&["Observe".into(), "Alert Rules".into(), crumb]));
        st.set_list_title(title.into());
        st.set_list_tag("".into());
        st.set_list_meta(slint::ModelRc::default());
        return crate::panels::show(st, "rules", "", vec![], vec![]);
    }
    let open = open_uid();
    let rules = arr(&x["rules"]);
    if !open.is_empty() {
        if let Some(r) = rules.iter().find(|r| s(r, "uid") == open) {
            return draw_detail(st, &x, r, write);
        }
    }
    st.set_list_title(RULES.title.into());
    let missing = !open.is_empty() && x["rules"].is_array();
    let head = if write { vec![item("ar-import", "Import", false), item("ar-new", "New Rule", true)] } else { vec![] };
    crate::panels::show(st, "rules", RULES.description, head, list_bands(&x, write, missing));
}

// ---- Clicks ----------------------------------------------------------------------------

fn current(x: &Value) -> Option<Value> {
    let open = open_uid();
    arr(&x["rules"]).into_iter().find(|r| s(r, "uid") == open)
}

fn open(app: &crate::App, uid: &str) {
    set_open(uid);
    TAB.with(|t| t.set(0));
    again(app);
}

/// Pause or Resume, as the web's (without asking).
fn toggle(app: &crate::App, r: &Value) {
    let what = if paused(r) { "resume" } else { "pause" };
    super::vulnerabilities::call(app, "POST", format!("/api/observe/rules/{}/{what}", enc(&s(r, "uid"))), None, |app, _| again(app));
}

/// The editor opens as the page, in place of the list or the rule.
fn edit_page(app: &crate::App, f: Form) {
    app.open_form(f);
    app.render();
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if !id.starts_with("ar-") {
        return false;
    }
    let Some(x) = page(app) else { return true };
    match id {
        "ar-new" => edit_page(app, rule_form(None, &x)),
        "ar-import" => app.open_form(import_form(&x)),
        "ar-back" => open(app, ""),
        "ar-edit" => {
            if let Some(r) = current(&x) {
                edit_page(app, rule_form(Some(&r), &x));
            }
        }
        "ar-toggle" => {
            if let Some(r) = current(&x) {
                toggle(app, &r);
            }
        }
        // Deleting removes the rule's state and history for good: the browser asks and does it.
        "ar-delete" => {
            if let Some(r) = current(&x) {
                app.open_browser(&format!("{}?uid={}", RULES.web, enc(&s(&r, "uid"))));
            }
        }
        _ => return false,
    }
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some(x) = page(app) else { return };
    match (sid, id) {
        ("ar-tabs", "tab") => {
            TAB.with(|t| t.set(row.clamp(0, 2)));
            app.render();
        }
        ("ar-details", "link") => {
            let url = current(&x).map(|r| s(&r["annotations"], "runbook_url").into_owned()).unwrap_or_default();
            if url.starts_with("https://") || url.starts_with("http://") {
                let _ = wmi_desktop_platform::open_url(&url);
            }
        }
        (_, "ar-new") => edit_page(app, rule_form(None, &x)),
        _ => {
            // Each group's own table: ar-folder-<folder>-<group>.
            let Some((fi, gi)) = sid.strip_prefix("ar-folder-").and_then(|i| i.split_once('-')) else { return };
            let (Ok(fi), Ok(gi)) = (fi.parse::<usize>(), gi.parse::<usize>()) else { return };
            let groups = grouped(&filtered(&x));
            let Some((_, gs)) = groups.get(fi) else { return };
            let Some((_, list)) = gs.get(gi) else { return };
            let Some(r) = list.get(row.max(0) as usize) else { return };
            match id {
                "link" => open(app, &s(r, "uid")),
                "cell-button" if can_write(app) => edit_page(app, rule_form(Some(r), &x)),
                "cell-button2" if can_write(app) => toggle(app, r),
                _ => {}
            }
        }
    }
}

/// The Kind and State filters.
pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    let i = i.max(0) as usize;
    match (sid, id) {
        ("ar-filters", "row-1") => FILTER.with(|f| f.borrow_mut().kind = i.min(KINDS.len() - 1)),
        ("ar-filters", "row-2") => FILTER.with(|f| f.borrow_mut().state = i.min(STATES.len() - 1)),
        _ => return,
    }
    app.render();
}

/// The search.
pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    if (sid, row) != ("ar-filters", 0) {
        return;
    }
    FILTER.with(|f| f.borrow_mut().search = text.to_string());
    app.render();
}

// ---- The editor ------------------------------------------------------------------------

/// The rule being edited: the rule as the web's RuleInput, its labels
/// other than severity, and its annotations other than the three with
/// boxes of their own.
struct Draft {
    rule: Value,
    labels: Vec<(String, String)>,
    extra: Vec<(String, String)>,
}

fn blank_rule() -> Value {
    json!({
        "title": "",
        "kind": "alert",
        "group": { "name": "", "folderId": "", "intervalSeconds": 60 },
        "queries": [],
        "condition": "",
        "for": "5m",
        "keepFiringFor": "0s",
        "noDataState": "NoData",
        "execErrState": "Error",
        "labels": { "severity": "warning" },
        "annotations": {},
        "record": null,
        "paused": false,
        "muteWindows": [],
    })
}

fn is_expr(q: &Value) -> bool {
    s(&q["datasource"], "uid") == EXPR
}

fn type_of(q: &Value) -> String {
    q["type"].as_str().unwrap_or("math").to_string()
}

/// The data sources a rule can query.
fn alerting(x: &Value) -> Vec<Value> {
    arr(&x["sources"]).into_iter().filter(|s0| s0["capabilities"]["alerting"].as_bool() == Some(true)).collect()
}

/// The web's nextRefId: the first free letter.
fn next_ref(taken: &[Value]) -> String {
    for i in 0..26u8 {
        let r = ((b'A' + i) as char).to_string();
        if !taken.iter().any(|q| s(q, "refId") == r) {
            return r;
        }
    }
    "Z".into()
}

fn profiles(ds: &Value) -> bool {
    s(ds, "uid") == "wmi-profiles" || s(ds, "kind") == "pyroscope" || s(ds, "queryLanguage") == "pyroscope"
}

/// The web's newTarget.
fn new_target(ds: &Value, taken: &[Value]) -> Value {
    let mut q = json!({ "refId": next_ref(taken), "datasource": { "uid": ds["uid"], "type": ds["kind"] } });
    let lang = s(ds, "queryLanguage");
    if lang == "promql" || lang == "logql" {
        q["expr"] = json!("");
    }
    if lang == "traceql" {
        q["limit"] = json!(20);
    }
    if profiles(ds) {
        q["profileTypeId"] = json!("");
        q["labelSelector"] = json!("{}");
        q["queryType"] = json!("both");
    }
    if lang == "sql" {
        q["rawSql"] = json!("");
        q["format"] = json!("table");
    }
    q
}

/// The field a source's query text is in; None for the web's JSON editor.
fn text_key(ds: &Value) -> Option<&'static str> {
    if profiles(ds) {
        return None;
    }
    match &*s(ds, "queryLanguage") {
        "promql" | "logql" => Some("expr"),
        "traceql" => Some("query"),
        "sql" | "influxql" => Some("rawSql"),
        _ => None,
    }
}

fn lang_word(ds: &Value) -> &'static str {
    match &*s(ds, "queryLanguage") {
        "promql" => "PromQL",
        "logql" => "LogQL",
        "traceql" => "TraceQL",
        "sql" => "SQL",
        "influxql" => "InfluxQL",
        _ => "JSON",
    }
}

/// A query's own fields as JSON, for a source without a text box.
fn json_of(q: &Value) -> String {
    let mut o = q.as_object().cloned().unwrap_or_default();
    for k in ["refId", "datasource", "relativeTimeRange"] {
        o.remove(k);
    }
    serde_json::to_string_pretty(&Value::Object(o)).unwrap_or_default()
}

/// A new rule starts with a query on the first alerting source, a reduce
/// and a threshold, as Grafana does (and the web).
fn seed(rule: &mut Value, alerting: &[Value]) {
    if !arr(&rule["queries"]).is_empty() || alerting.is_empty() {
        return;
    }
    let ds = alerting.iter().find(|d| d["isDefault"].as_bool() == Some(true)).unwrap_or(&alerting[0]);
    let mut a = new_target(ds, &[]);
    a["relativeTimeRange"] = json!({ "from": 600, "to": 0 });
    rule["queries"] = json!([
        a,
        { "refId": "B", "datasource": { "uid": EXPR, "type": EXPR }, "type": "reduce", "expression": "A", "reducer": "last" },
        { "refId": "C", "datasource": { "uid": EXPR, "type": EXPR }, "type": "threshold", "expression": "B", "conditions": [{ "evaluator": { "type": "gt", "params": [0] } }] },
    ]);
    rule["condition"] = json!("C");
}

fn pairs(obj: &Value, skip: &[&str]) -> Vec<(String, String)> {
    obj.as_object().map(|o| o.iter().filter(|(k, _)| !skip.contains(&k.as_str())).map(|(k, v)| (k.clone(), text_of(v))).collect()).unwrap_or_default()
}

fn pair_list(v: &Value) -> Vec<(String, String)> {
    arr(v).iter().map(|p| (text_of(&p[0]), text_of(&p[1]))).collect()
}

fn pair_json(list: &[(String, String)]) -> Value {
    Value::Array(list.iter().map(|(k, v)| json!([k, v])).collect())
}

/// The first condition's evaluator, or the web's default.
fn ev_of(q: &Value) -> Value {
    let e = &q["conditions"][0]["evaluator"];
    if e.is_object() {
        e.clone()
    } else {
        json!({ "type": "gt", "params": [0] })
    }
}

/// The web's setEv: the first condition's evaluator, the rest kept.
fn set_ev(q: &mut Value, e: Value) {
    let conds = arr(&q["conditions"]);
    let mut first = conds.first().cloned().filter(Value::is_object).unwrap_or_else(|| json!({}));
    first["evaluator"] = e;
    let mut list = vec![first];
    list.extend(conds.into_iter().skip(1));
    q["conditions"] = Value::Array(list);
}

/// A new expression of a type, as the web's type select makes it.
fn fresh_expr(q: &Value, ty: &str, others: &[String]) -> Value {
    let first = others.first().cloned().unwrap_or_default();
    let expression = if ty == "math" { String::new() } else { first.clone() };
    let source = if first.is_empty() { "A".to_string() } else { first };
    let mut e = json!({
        "refId": q["refId"],
        "datasource": q["datasource"],
        "type": ty,
        "expression": expression,
    });
    match ty {
        "reduce" => e["reducer"] = json!("last"),
        "threshold" => e["conditions"] = json!([{ "evaluator": { "type": "gt", "params": [0] } }]),
        "resample" => {
            e["window"] = json!("1m");
            e["downsampler"] = json!("mean");
            e["upsampler"] = json!("fillna");
        }
        "classic_conditions" => {
            e["conditions"] = json!([{
                "evaluator": { "type": "gt", "params": [0] },
                "operator": { "type": "and" },
                "query": { "params": [source] },
                "reducer": { "type": "last" },
            }])
        }
        _ => {}
    }
    e
}

/// The web's input(): the labels with severity, the annotations with
/// their boxes first, and the record for a recording rule.
fn input_of(d: &Draft) -> Value {
    let mut b = d.rule.clone();
    let mut labels = Map::new();
    for (k, v) in &d.labels {
        if !k.trim().is_empty() {
            labels.insert(k.clone(), json!(v));
        }
    }
    if let Some(sev) = d.rule["labels"]["severity"].as_str().filter(|x| !x.is_empty()) {
        labels.insert("severity".into(), json!(sev));
    }
    let mut notes = Map::new();
    for k in ANNOTATIONS {
        if let Some(v) = d.rule["annotations"][k].as_str().filter(|x| !x.is_empty()) {
            notes.insert(k.to_string(), json!(v));
        }
    }
    for (k, v) in &d.extra {
        if !k.trim().is_empty() {
            notes.insert(k.clone(), json!(v));
        }
    }
    b["labels"] = Value::Object(labels);
    b["annotations"] = Value::Object(notes);
    b["record"] = if s(&d.rule, "kind") == "record" {
        if d.rule["record"].is_object() {
            d.rule["record"].clone()
        } else {
            json!({ "metric": "", "from": d.rule["condition"] })
        }
    } else {
        Value::Null
    };
    b
}

fn opts(list: &[(&str, &str)]) -> Vec<(String, String)> {
    list.iter().map(|(v, l)| (v.to_string(), l.to_string())).collect()
}

fn plain<S: AsRef<str>>(list: &[S]) -> Vec<(String, String)> {
    list.iter().map(|x| (x.as_ref().to_string(), x.as_ref().to_string())).collect()
}

fn heading(text: &str) -> F {
    let mut h = F::new("", text, FK::Note);
    h.item = 2;
    h
}

fn words(text: &str) -> F {
    let mut n = F::new("", "", FK::Note).hint(text);
    n.item = 6;
    n
}

/// A text box; `about` keeps what it showed, so only a change is taken.
fn text_field(label: &str, value: &str) -> F {
    let mut f = F::text("", label).value(value);
    f.about = value.to_string();
    f
}

fn number_field(label: &str, value: String) -> F {
    let mut f = F::new("", label, FK::Number).value(&value);
    f.about = value;
    f
}

/// A choice; `about` keeps the option it showed.
fn select(label: &str, options: Vec<(String, String)>, value: &str) -> F {
    let mut f = F::new("", label, FK::Select(options));
    f.choose(value);
    f.about = f.choice().to_string();
    f
}

fn button(label: &str, lead: &'static str) -> F {
    let mut b = F::new("", "", FK::Note);
    b.button = label.into();
    b.lead = lead;
    b
}

fn add(out: &mut Vec<(String, F)>, id: &str, f: F) {
    out.push((id.to_string(), f));
}

/// A query's box (the web's ox-query section): its first row opens the
/// frame, its last shown row closes it.
fn frame(block: &mut [(String, F)]) {
    let n = block.len();
    for (i, (_, f)) in block.iter_mut().enumerate() {
        f.frame = if i == 0 { 1 } else { 2 };
    }
    match (1..n).rev().find(|i| !block[*i].1.hidden) {
        Some(last) => block[last].1.frame = 3,
        None => {
            if let Some(b) = block.first_mut() {
                b.1.frame = 4;
            }
        }
    }
}

/// A box on a query's line at its own width, as the web's selects: about
/// its longest choice, or a short box for words and numbers.
fn own_width(mut f: F) -> F {
    f.inline = true;
    f.px = match &f.kind {
        FK::Select(o) => o.iter().map(|x| x.1.chars().count()).max().unwrap_or(4) as f32 * 7.5 + 58.0,
        _ => 120.0,
    };
    f
}

/// A box of an expression's options line, its label above (the web's
/// ox-options).
fn option(f: F) -> F {
    let mut f = own_width(f);
    f.above = true;
    f
}

/// A query's or expression's head line: its letter in bold, the bin icon
/// at the far end when it can go.
fn head_line(q: &Value, removable: bool) -> F {
    let mut head = F::new("", &s(q, "refId"), FK::Note);
    head.inline = true;
    if removable {
        head.button = "Remove".into();
        head.lead = TRASH;
    }
    head
}

fn query_fields(out: &mut Vec<(String, F)>, n: usize, q: &Value, sources: &[Value], removable: bool) {
    add(out, &format!("q{n}:remove"), head_line(q, removable));
    let uid = s(&q["datasource"], "uid").into_owned();
    let ds = sources.iter().find(|x| s(x, "uid") == uid);
    let mut list = vec![];
    if ds.is_none() {
        list.push((uid.clone(), format!("{uid} (not available)")));
    }
    list.extend(sources.iter().map(|x| (s(x, "uid").into_owned(), s(x, "name").into_owned())));
    add(out, &format!("q{n}:ds"), own_width(select("Data source", list, &uid)));
    let from = q["relativeTimeRange"]["from"].as_i64().unwrap_or(600);
    let ranges = RANGES.iter().map(|x| (x.to_string(), if *x < 3600 { format!("{} minutes", x / 60) } else { format!("{} hours", x / 3600) })).collect();
    let mut range = own_width(select("Reads the last", ranges, &from.to_string()));
    // The web's label wraps to its narrowest, "Reads / the last".
    range.before = "Reads the last".into();
    range.before_w = 52.0;
    range.ends_row = true;
    add(out, &format!("q{n}:range"), range);
    let key = ds.and_then(text_key);
    let (label, value) = match key {
        Some(k) => (format!("Query ({})", ds.map_or("JSON", lang_word)), text_of(&q[k])),
        None => ("Query (JSON)".to_string(), json_of(q)),
    };
    let mut text = F::new("", &label, FK::Multi).value(&value);
    if key.is_none() {
        text = text.valid(|t| serde_json::from_str::<Value>(t).is_ok_and(|v| v.is_object()), "Enter a JSON object.");
    }
    text.about = value;
    text.mono = true;
    text.rows = 4;
    text.hidden = ds.is_none();
    add(out, &format!("q{n}:text"), text);
    let mut none = words("This data source is not available to you or cannot be used in rules.");
    none.hidden = ds.is_some();
    add(out, &format!("q{n}:none"), none);
}

fn expression_fields(out: &mut Vec<(String, F)>, n: usize, q: &Value, others: &[String]) {
    let id = |w: &str| format!("q{n}:{w}");
    let ty = type_of(q);
    add(out, &id("remove"), head_line(q, true));
    let mut kind = own_width(select("Expression", opts(&TYPES), &ty));
    kind.before = "Expression".into();
    kind.ends_row = true;
    add(out, &id("type"), kind);
    let expression = text_of(&q["expression"]);
    // The formula takes the line, as the web's ox-wide.
    let mut formula = text_field("Formula", &expression).placeholder("$A / $B * 100");
    formula.inline = true;
    formula.above = true;
    formula.hidden = ty != "math";
    add(out, &id("formula"), formula);
    let mut input = option(select("Input", plain(others), &expression));
    input.hidden = ty == "math" || ty == "classic_conditions";
    add(out, &id("input"), input);
    let mut reducer = option(select("Function", plain(&REDUCERS), q["reducer"].as_str().unwrap_or("last")));
    reducer.hidden = ty != "reduce";
    add(out, &id("reducer"), reducer);
    let mode = q["settings"]["mode"].as_str().unwrap_or("").to_string();
    let mut m = option(select("Non-numbers", opts(&MODES), &mode));
    m.hidden = ty != "reduce";
    add(out, &id("mode"), m);
    let with = &q["settings"]["replaceWithValue"];
    let mut replace = option(number_field("Replace with", if with.is_null() { "0".into() } else { number(with) }));
    replace.hidden = ty != "reduce" || mode != "replaceNN";
    add(out, &id("replace"), replace);
    let c0 = &q["conditions"][0];
    let mut when = option(select("When", plain(&REDUCERS), c0["reducer"]["type"].as_str().unwrap_or("last")));
    when.hidden = ty != "classic_conditions";
    add(out, &id("when"), when);
    let of_value = c0["query"]["params"][0].as_str().map(str::to_string).unwrap_or_else(|| others.first().cloned().unwrap_or_default());
    let mut of = option(select("Of", plain(others), &of_value));
    of.hidden = ty != "classic_conditions";
    add(out, &id("of"), of);
    let ev = ev_of(q);
    let ev_type = s(&ev, "type").into_owned();
    let range = ev_type.contains("range");
    let thr = ty == "threshold" || ty == "classic_conditions";
    let mut e = option(select("Fires when the input", opts(&EVALUATORS), &ev_type));
    e.hidden = !thr;
    add(out, &id("ev"), e);
    let param = |i: usize| ev["params"].get(i).map_or_else(|| "0".to_string(), number);
    let mut p0 = option(number_field(if range { "From" } else { "Value" }, param(0)));
    p0.hidden = !thr;
    add(out, &id("p0"), p0);
    let mut p1 = option(number_field("To", param(1)));
    p1.hidden = !thr || !range;
    add(out, &id("p1"), p1);
    let mut window = option(text_field("Window", q["window"].as_str().unwrap_or("1m")));
    window.hidden = ty != "resample";
    add(out, &id("window"), window);
    let mut down = option(select("Downsample with", plain(&DOWN), q["downsampler"].as_str().unwrap_or("mean")));
    down.hidden = ty != "resample";
    add(out, &id("down"), down);
    let mut up = option(select("Upsample with", opts(&UP), q["upsampler"].as_str().unwrap_or("fillna")));
    up.hidden = ty != "resample";
    add(out, &id("up"), up);
}

/// Name and value boxes on a line each, with Remove, then Add (the web's Pairs).
fn pair_fields(out: &mut Vec<(String, F)>, legend: &str, p: char, list: &[(String, String)], hidden: bool) {
    let mut l = F::new("", legend, FK::Note);
    l.item = 6;
    l.frame = 1;
    l.hidden = hidden;
    add(out, "", l);
    for (i, (k, v)) in list.iter().enumerate() {
        let mut kf = text_field(&format!("{legend}: name {}", i + 1), k).placeholder("name");
        kf.inline = true;
        kf.button = "Remove".into();
        kf.frame = 2;
        kf.hidden = hidden;
        add(out, &format!("{p}{i}:k"), kf);
        let mut vf = text_field(&format!("{legend}: value {}", i + 1), v).placeholder("value");
        vf.inline = true;
        vf.frame = 2;
        vf.hidden = hidden;
        add(out, &format!("{p}{i}:v"), vf);
    }
    let mut a = button("Add", PLUS);
    a.frame = 3;
    a.hidden = hidden;
    add(out, &format!("{p}add"), a);
}

/// Preview's answer: whether it would fire, and its instances.
fn preview_fields(out: &mut Vec<(String, F)>, p: &Value) {
    if !p.is_object() {
        return;
    }
    let error = s(p, "error").into_owned();
    if !error.is_empty() {
        add(out, "", F::line("", &[(error.as_str(), 27)]));
    }
    let inst = arr(&p["instances"]);
    let firing = inst.iter().filter(|i| s(i, "state") == "firing").count();
    let (said, tone) = if inst.is_empty() {
        ("No instances: the condition returned no data".to_string(), 10)
    } else if firing > 0 {
        (format!("{firing} of {} would fire now", inst.len()), 13)
    } else {
        (format!("None of {} would fire now", inst.len()), 11)
    };
    add(out, "", F::line("", &[(said.as_str(), tone)]));
    if !inst.is_empty() {
        let mut tbl = F::new("", "", FK::Note);
        tbl.table_head = vec!["Labels".into(), "State".into(), "Value".into()];
        tbl.table = inst
            .iter()
            .map(|i| {
                let l = labels_text(&i["labels"]);
                vec![if l.is_empty() { "No labels".to_string() } else { l }, state_tone(&s(i, "state")).1, value_text(&i["value"])]
            })
            .collect();
        tbl.table_tones = inst.iter().map(|i| badge_tone(state_tone(&s(i, "state")).0)).collect();
        tbl.badge_col = 1;
        add(out, "", tbl);
    }
}

fn metric_ok(t: &str) -> bool {
    let mut c = t.chars();
    c.next().is_some_and(|f| f.is_ascii_alphabetic() || f == '_' || f == ':') && c.all(|x| x.is_ascii_alphanumeric() || x == '_' || x == ':')
}

/// The editor's fields, each with its id: every field the rule can show,
/// those that do not apply hidden, so a choice never changes how many
/// there are.
fn build(d: &Draft, data: &Value) -> Vec<(String, F)> {
    let r = &d.rule;
    let alert = s(r, "kind") != "record";
    let sources = arr(&data["sources"]);
    let queries = arr(&r["queries"]);
    let refs: Vec<String> = queries.iter().map(|q| s(q, "refId").into_owned()).collect();
    let mut out: Vec<(String, F)> = vec![];

    add(&mut out, "", heading("1. Name and Kind"));
    add(&mut out, "title", text_field("Title", &s(r, "title")).required().quarter().valid(|t| t.chars().count() <= 190, "Enter up to 190 characters."));
    add(
        &mut out,
        "kind",
        select("Kind", opts(&[("alert", "Alerting rule: raises alerts"), ("record", "Recording rule: writes a new metric")]), &s(r, "kind")).quarter(),
    );
    let mut folders = vec![(String::new(), "General".to_string())];
    folders.extend(arr(&data["folders"]).iter().map(|f| (s(f, "id").into_owned(), s(f, "title").into_owned())));
    add(&mut out, "folder", select("Folder", folders, &s(&r["group"], "folderId")).quarter());
    add(&mut out, "group", text_field("Group", &s(&r["group"], "name")).required().quarter().hint("Rules in a group are evaluated together, in order."));
    let mut every = number_field("Evaluate every (seconds)", number(&r["group"]["intervalSeconds"]))
        .quarter()
        .valid(|t| t.parse::<f64>().is_ok_and(|n| (10.0..=86400.0).contains(&n)), "Enter 10 to 86400 seconds.");
    every.ends_row = true;
    add(&mut out, "interval", every);

    add(&mut out, "", heading("2. Queries and Expressions").hint("The condition decides when the rule fires"));
    for (n, q) in queries.iter().enumerate() {
        let others: Vec<String> = refs.iter().enumerate().filter(|(i, _)| *i != n).map(|(_, x)| x.clone()).collect();
        let start = out.len();
        if is_expr(q) {
            expression_fields(&mut out, n, q, &others);
            // An expression's box on the raised colour, as the web's ox-expr.
            for (_, f) in &mut out[start..] {
                f.tint = true;
            }
        } else {
            query_fields(&mut out, n, q, &sources, queries.len() > 1);
        }
        frame(&mut out[start..]);
    }
    let mut more = button("Add a Query", PLUS);
    more.button2 = "Add an Expression".into();
    more.lead2 = PLUS;
    more.button_off = if sources.is_empty() { 1 } else { 0 };
    add(&mut out, "add", more);
    let current =
        if alert { s(r, "condition").into_owned() } else { r["record"]["from"].as_str().map(str::to_string).unwrap_or_else(|| s(r, "condition").into_owned()) };
    let mut cond = select(if alert { "Condition" } else { "Record the result of" }, plain(&refs), &current).half();
    cond.ends_row = alert;
    add(&mut out, "cond", cond);
    let mut metric = text_field("New metric name", r["record"]["metric"].as_str().unwrap_or(""))
        .half()
        .required()
        .valid(metric_ok, "Use letters, digits, _ and :, not starting with a digit.");
    metric.hidden = alert;
    add(&mut out, "metric", metric);
    add(&mut out, "preview", button("Preview", ""));
    preview_fields(&mut out, &data["preview"]);

    let mut h3 = heading("3. Timing and States");
    h3.hidden = !alert;
    add(&mut out, "", h3);
    let mut pending = text_field("Pending period", &s(r, "for")).half().hint("How long the condition must hold before firing, such as 5m.");
    pending.hidden = !alert;
    add(&mut out, "for", pending);
    let mut keep = text_field("Keep firing for", &s(r, "keepFiringFor")).half().hint("Keeps firing this long after the condition clears.");
    keep.hidden = !alert;
    add(&mut out, "keep", keep);
    let mut nodata = select("When there is no data", opts(&NO_DATA), &s(r, "noDataState")).half();
    nodata.hidden = !alert;
    add(&mut out, "nodata", nodata);
    let mut execerr = select("When evaluation fails", opts(&EXEC_ERR), &s(r, "execErrState")).half();
    execerr.hidden = !alert;
    add(&mut out, "execerr", execerr);

    add(&mut out, "", heading(if alert { "4. Labels and Notification Text" } else { "3. Labels" }));
    let mut sev = select("Severity", opts(&SEVERITIES), r["labels"]["severity"].as_str().unwrap_or("")).half();
    sev.ends_row = true;
    sev.hidden = !alert;
    add(&mut out, "severity", sev);
    pair_fields(&mut out, "Labels", 'l', &d.labels, false);
    let note = |k: &str| r["annotations"][k].as_str().unwrap_or("").to_string();
    let mut summary = text_field("Summary", &note("summary")).placeholder("CPU above 90% on {{ $labels.instance }}");
    summary.hidden = !alert;
    add(&mut out, "summary", summary);
    let mut description = F::new("", "Description", FK::Multi).value(&note("description"));
    description.about = note("description");
    description.rows = 3;
    description.hidden = !alert;
    add(&mut out, "description", description);
    let mut runbook = text_field("Runbook address", &note("runbook_url"));
    runbook.hidden = !alert;
    add(&mut out, "runbook", runbook);
    pair_fields(&mut out, "Other annotations", 'a', &d.extra, !alert);
    // Maintenance windows are Status's (uptime): without it there is no
    // fieldset, for alert rules too.
    let mute_hidden = !alert || !crate::nav::serves_module("uptime");
    let mut legend = F::new("", "Mute during maintenance windows", FK::Note);
    legend.item = 6;
    legend.frame = 1;
    legend.hidden = mute_hidden;
    add(&mut out, "", legend);
    let windows = arr(&data["windows"]);
    let muted: Vec<String> = arr(&r["muteWindows"]).iter().map(text_of).collect();
    if windows.is_empty() {
        let mut none = words("No maintenance windows. Create them under Status → Maintenance.");
        none.frame = 3;
        none.hidden = mute_hidden;
        add(&mut out, "", none);
    } else {
        let mut c = F::new("", "", FK::Checks(windows.iter().map(|w| (s(w, "id").into_owned(), s(w, "title").into_owned())).collect()));
        c.picked = windows.iter().map(|w| muted.contains(&s(w, "id").into_owned())).collect();
        c.frame = 3;
        c.hidden = mute_hidden;
        add(&mut out, "mute", c);
    }
    out
}

fn draft(f: &Form) -> Draft {
    Draft { rule: f.data["rule"].clone(), labels: pair_list(&f.data["labels"]), extra: pair_list(&f.data["extra"]) }
}

fn ids(f: &Form) -> Vec<String> {
    arr(&f.data["ids"]).iter().map(text_of).collect()
}

/// The choices shown, so a change of one is noticed.
fn signature(f: &Form) -> String {
    f.fields.iter().filter(|x| matches!(x.kind, FK::Select(_))).map(|x| x.chosen.to_string()).collect::<Vec<_>>().join(",")
}

/// Puts the draft's fields in the form (keeping the errors shown on them).
fn rebuild(f: &mut Form, d: Draft) {
    let built = build(&d, &f.data);
    let same = built.len() == f.fields.len();
    let (list, mut fields): (Vec<String>, Vec<F>) = built.into_iter().unzip();
    if same {
        for (n, o) in fields.iter_mut().zip(&f.fields) {
            if n.error.is_empty() {
                n.error = o.error.clone();
            }
        }
    }
    f.fields = fields;
    f.data["ids"] = json!(list);
    f.data["rule"] = d.rule;
    f.data["labels"] = pair_json(&d.labels);
    f.data["extra"] = pair_json(&d.extra);
    let sig = signature(f);
    f.data["sig"] = json!(sig);
}

/// The mute windows ticked: those of other windows kept, these in or out.
fn mute_list(was: &Value, windows: &[Value], picked: &[bool]) -> Value {
    let mut list: Vec<String> = arr(was).iter().map(text_of).collect();
    for (w, on) in windows.iter().zip(picked) {
        let id = s(w, "id").into_owned();
        let has = list.contains(&id);
        if *on && !has {
            list.push(id);
        } else if !*on && has {
            list.retain(|x| *x != id);
        }
    }
    json!(list)
}

/// A query's or expression's box changed.
fn query_value(q: &mut Value, what: &str, x: &F, sel: &str, sources: &[Value]) {
    match what {
        "range" => q["relativeTimeRange"] = json!({ "from": sel.parse::<i64>().unwrap_or(600), "to": 0 }),
        "text" => {
            let uid = s(&q["datasource"], "uid").into_owned();
            match sources.iter().find(|d| s(d, "uid") == uid).and_then(text_key) {
                Some(k) => q[k] = json!(x.value),
                None => {
                    if let Ok(Value::Object(o)) = serde_json::from_str::<Value>(&x.value) {
                        let mut n = Value::Object(o);
                        for k in ["refId", "datasource", "relativeTimeRange"] {
                            if !q[k].is_null() {
                                n[k] = q[k].clone();
                            }
                        }
                        *q = n;
                    }
                }
            }
        }
        "formula" => q["expression"] = json!(x.value),
        "input" => q["expression"] = json!(sel),
        "reducer" => q["reducer"] = json!(sel),
        "mode" | "replace" => {
            let mut st = if q["settings"].is_object() { q["settings"].clone() } else { json!({}) };
            if what == "mode" {
                st["mode"] = json!(sel);
            } else {
                st["replaceWithValue"] = num_of(&x.value);
            }
            q["settings"] = st;
        }
        "when" | "of" => {
            let mut c = q["conditions"][0].clone();
            if !c.is_object() {
                c = json!({ "evaluator": ev_of(q) });
            }
            if what == "when" {
                c["reducer"] = json!({ "type": sel });
            } else {
                c["query"] = json!({ "params": [sel] });
            }
            q["conditions"] = json!([c]);
        }
        "p0" | "p1" => {
            let mut ev = ev_of(q);
            let params = arr(&ev["params"]);
            let typed = num_of(&x.value);
            let list = if what == "p0" {
                let mut l = vec![typed];
                l.extend(params.into_iter().skip(1));
                l
            } else {
                vec![params.first().cloned().unwrap_or(json!(0)), typed]
            };
            ev["params"] = Value::Array(list);
            set_ev(q, ev);
        }
        "window" => q["window"] = json!(x.value),
        "down" => q["downsampler"] = json!(sel),
        "up" => q["upsampler"] = json!(sel),
        _ => {}
    }
}

/// Reads the boxes into the draft. Only what changed is taken, so a rule
/// keeps what the editor does not show, as the web's. Changing an
/// expression's type, a query's data source or a threshold's comparison
/// reshapes it as the web's do, after the boxes' values are in.
fn sync(f: &Form) -> Draft {
    let mut d = draft(f);
    let sources = arr(&f.data["sources"]);
    let windows = arr(&f.data["windows"]);
    let mut later: Vec<(usize, String, String)> = vec![];
    for (x, id) in f.fields.iter().zip(ids(f)) {
        let sel = x.choice().to_string();
        let changed = match x.kind {
            FK::Select(_) => sel != x.about,
            FK::Note => false,
            FK::Checks(_) => true,
            _ => x.value != x.about,
        };
        if !changed || id.is_empty() {
            continue;
        }
        if let Some((head, what)) = id.split_once(':') {
            let n = head[1..].parse::<usize>().unwrap_or(usize::MAX);
            match head.chars().next() {
                Some('q') => {
                    if matches!(what, "type" | "ds" | "ev") {
                        later.push((n, what.to_string(), sel));
                    } else if let Some(q) = d.rule["queries"].get_mut(n) {
                        query_value(q, what, x, &sel, &sources);
                    }
                }
                Some('l') | Some('a') => {
                    let list = if head.starts_with('l') { &mut d.labels } else { &mut d.extra };
                    if let Some(p) = list.get_mut(n) {
                        if what == "k" {
                            p.0 = x.value.clone();
                        } else {
                            p.1 = x.value.clone();
                        }
                    }
                }
                _ => {}
            }
            continue;
        }
        let r = &mut d.rule;
        match id.as_str() {
            "title" => r["title"] = json!(x.value),
            "kind" => r["kind"] = json!(sel),
            "folder" => r["group"]["folderId"] = json!(sel),
            "group" => r["group"]["name"] = json!(x.value),
            "interval" => r["group"]["intervalSeconds"] = num_of(&x.value),
            "cond" => {
                if s(r, "kind") == "record" {
                    let metric = r["record"]["metric"].as_str().unwrap_or("").to_string();
                    r["record"] = json!({ "metric": metric, "from": sel });
                }
                r["condition"] = json!(sel);
            }
            "metric" => {
                let from = r["record"]["from"].as_str().map(str::to_string).unwrap_or_else(|| s(r, "condition").into_owned());
                r["record"] = json!({ "from": from, "metric": x.value });
            }
            "for" => r["for"] = json!(x.value),
            "keep" => r["keepFiringFor"] = json!(x.value),
            "nodata" => r["noDataState"] = json!(sel),
            "execerr" => r["execErrState"] = json!(sel),
            "severity" => {
                if !r["labels"].is_object() {
                    r["labels"] = json!({});
                }
                r["labels"]["severity"] = json!(sel);
            }
            "summary" | "description" | "runbook" => {
                if !r["annotations"].is_object() {
                    r["annotations"] = json!({});
                }
                let k = if id == "runbook" { "runbook_url" } else { id.as_str() };
                r["annotations"][k] = json!(x.value);
            }
            "mute" => {
                let was: Vec<bool> = {
                    let now: Vec<String> = arr(&r["muteWindows"]).iter().map(text_of).collect();
                    windows.iter().map(|w| now.contains(&s(w, "id").into_owned())).collect()
                };
                if was != x.picked {
                    r["muteWindows"] = mute_list(&r["muteWindows"], &windows, &x.picked);
                }
            }
            _ => {}
        }
    }
    for (n, what, sel) in later {
        let qs = arr(&d.rule["queries"]);
        let Some(q) = qs.get(n) else { continue };
        let others: Vec<String> = qs.iter().enumerate().filter(|(i, _)| *i != n).map(|(_, x)| s(x, "refId").into_owned()).collect();
        let new = match what.as_str() {
            "type" => {
                if sel == type_of(q) {
                    continue;
                }
                fresh_expr(q, &sel, &others)
            }
            "ds" => {
                if sel == s(&q["datasource"], "uid") {
                    continue;
                }
                let Some(ds) = sources.iter().find(|x| s(x, "uid") == sel) else { continue };
                let rel = if q["relativeTimeRange"].is_object() { q["relativeTimeRange"].clone() } else { json!({ "from": 600, "to": 0 }) };
                let mut fresh = new_target(ds, &[]);
                fresh["refId"] = q["refId"].clone();
                fresh["relativeTimeRange"] = rel;
                fresh
            }
            "ev" => {
                let ev = ev_of(q);
                if sel == s(&ev, "type") {
                    continue;
                }
                let p = arr(&ev["params"]);
                let p0 = p.first().cloned().unwrap_or(json!(0));
                let params = if sel.contains("range") { vec![p0, p.get(1).cloned().unwrap_or(json!(100))] } else { vec![p0] };
                let mut q2 = q.clone();
                set_ev(&mut q2, json!({ "type": sel, "params": params }));
                q2
            }
            _ => continue,
        };
        d.rule["queries"][n] = new;
    }
    d
}

/// A choice that changes what shows rebuilds the fields.
fn adjust(f: &mut Form) {
    if f.data["sig"].as_str() == Some(signature(f).as_str()) {
        return;
    }
    let d = sync(f);
    rebuild(f, d);
}

/// New Rule, or Edit: the web's RuleEditor, a page of section cards.
fn rule_form(r: Option<&Value>, x: &Value) -> Form {
    let sources = alerting(x);
    let mut rule = r.cloned().unwrap_or_else(blank_rule);
    seed(&mut rule, &sources);
    let d = Draft { labels: pairs(&rule["labels"], &["severity"]), extra: pairs(&rule["annotations"], &ANNOTATIONS), rule };
    let (method, path) = match r {
        Some(r) => ("PUT", format!("/api/observe/rules/{}", enc(&s(r, "uid")))),
        None => ("POST", "/api/observe/rules".to_string()),
    };
    let title = r.map(|r| format!("Edit {}", s(r, "title"))).unwrap_or_else(|| "New Rule".into());
    let mut f = Form::new("ar-rule", &title, method, path, vec![]);
    // The web's editor page: the list gives way to it, its buttons at the left.
    f.inline = true;
    f.place = 7;
    f.left = true;
    f.data = json!({ "editor": "rule", "sources": sources, "folders": x["folders"], "windows": x["windows"], "preview": null });
    rebuild(&mut f, d);
    f.submit = if r.is_some() { "Save the Rule" } else { "Create the Rule" }.into();
    f.error = s(x, "sourcesError").into_owned();
    f.shape = |f, body| *body = input_of(&sync(f));
    f.adjust = adjust;
    f.act = Some(editor_act);
    // Saved: the rule opens, as the web's.
    f.answer = Some(|v| {
        set_open(&s(v, "uid"));
        TAB.with(|t| t.set(0));
        Ok("Rule saved.".into())
    });
    f.saved = Some(again);
    f
}

/// Add a Query or Expression, Remove, a label's or annotation's Add and
/// Remove, and Preview.
fn editor_act(app: &crate::App, i: usize, which: usize) {
    let id = app.form.borrow().as_ref().and_then(|f| f.data["ids"].get(i).and_then(Value::as_str).map(str::to_string)).unwrap_or_default();
    if id == "preview" {
        return preview(app);
    }
    {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        let mut d = sync(f);
        let sources = arr(&f.data["sources"]);
        let qs = arr(&d.rule["queries"]);
        let index = |p: char, tail: &str| id.strip_prefix(p).and_then(|x| x.strip_suffix(tail)).and_then(|n| n.parse::<usize>().ok());
        if id == "add" {
            let q = if which == 0 {
                let Some(ds) = sources.first() else { return };
                let mut q = new_target(ds, &qs);
                q["relativeTimeRange"] = json!({ "from": 600, "to": 0 });
                q
            } else {
                json!({ "refId": next_ref(&qs), "datasource": { "uid": EXPR, "type": EXPR }, "type": "math", "expression": "" })
            };
            let mut list = qs;
            list.push(q);
            d.rule["queries"] = Value::Array(list);
        } else if let Some(n) = index('q', ":remove") {
            let mut list = qs;
            if n < list.len() {
                list.remove(n);
            }
            d.rule["queries"] = Value::Array(list);
        } else if id == "ladd" {
            d.labels.push(Default::default());
        } else if id == "aadd" {
            d.extra.push(Default::default());
        } else if let Some(n) = index('l', ":k") {
            if n < d.labels.len() {
                d.labels.remove(n);
            }
        } else if let Some(n) = index('a', ":k") {
            if n < d.extra.len() {
                d.extra.remove(n);
            }
        } else {
            return;
        }
        rebuild(f, d);
    }
    app.form_paint(true);
}

/// Preview: Core evaluates the rule as it stands, once.
fn preview(app: &crate::App) {
    let Some(client) = app.client() else { return };
    let body = {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        let d = sync(f);
        let body = json!({ "rule": input_of(&d) });
        f.data["preview"] = Value::Null;
        f.error.clear();
        rebuild(f, d);
        body
    };
    app.form_paint(true);
    app.rt.spawn(async move {
        let r = client.call("POST", "/api/observe/rules/preview", &[], Some(body)).await;
        crate::on_ui(move |app, _| {
            if let Some(f) = app.form.borrow_mut().as_mut().filter(|f| f.data["editor"] == "rule") {
                match r {
                    Ok(v) => f.data["preview"] = v,
                    Err(e) => f.error = crate::pages::explain(&e),
                }
                let d = sync(f);
                rebuild(f, d);
            }
            app.form_paint(true);
        });
    });
}

// ---- Import ----------------------------------------------------------------------------

/// The fields before the dry run's answer.
const IMPORT_FIELDS: usize = 5;

fn import_body(f: &Form, dry: bool) -> Value {
    json!({
        "format": f.fields[0].choice(),
        "content": f.fields[2].value,
        "folderId": f.fields[1].choice(),
        "dryRun": dry,
    })
}

/// What a dry run (or an import with problems) found.
fn plan_fields(p: &Value) -> Vec<F> {
    let rules = arr(&p["rules"]);
    let bad = rules.iter().filter(|x| !s(x, "error").is_empty()).count();
    let dry = p["dryRun"].as_bool() == Some(true);
    let summary = format!(
        "{}{} rules {}{}.",
        if dry { "Dry run: " } else { "" },
        rules.len() - bad,
        if dry { "would be imported" } else { "imported" },
        if bad > 0 { format!(", {bad} with problems") } else { String::new() }
    );
    let mut out = vec![F::line("", &[(summary.as_str(), 0)])];
    for e in arr(&p["errors"]) {
        out.push(F::line("", &[(text_of(&e).as_str(), 27)]));
    }
    for x in &rules {
        let title = s(&x["rule"], "title").into_owned();
        if s(x, "error").is_empty() {
            out.push(F::line("", &[(format!("{title} in group {}", s(&x["rule"]["group"], "name")).as_str(), 26)]));
        } else {
            let title = if title.is_empty() { "A rule".to_string() } else { title };
            out.push(F::line("", &[(format!("{title}: {}", s(x, "error")).as_str(), 27)]));
        }
    }
    out
}

fn set_plan(f: &mut Form, plan: Value) {
    f.fields.truncate(IMPORT_FIELDS);
    f.fields[4].hidden = true;
    f.fields.extend(plan_fields(&plan));
    f.data["planned"] = json!(format!("{}\n{}", f.fields[0].choice(), f.fields[2].value));
    f.data["plan"] = plan;
}

/// Import: the format, the folder and the file's contents; Check (Dry
/// Run) first, then Import.
fn import_form(x: &Value) -> Form {
    let format =
        select("Format", opts(&[("prometheus", "Prometheus rule file (YAML)"), ("grafana", "Grafana alerting provisioning (YAML or JSON)")]), "prometheus")
            .half();
    let mut folders = vec![(String::new(), "General".to_string())];
    folders.extend(arr(&x["folders"]).iter().map(|f| (s(f, "id").into_owned(), s(f, "title").into_owned())));
    let folder = select("Folder", folders, "").half();
    let mut content = F::new("", "File contents", FK::Multi);
    content.mono = true;
    content.rows = 12;
    let check = button("Check (Dry Run)", "");
    let note = words("Run a dry run first; Import is offered once it has been checked.");
    let mut f = Form::new("ar-import", "Import Rules", "POST", "/api/observe/rules/import", vec![format, folder, content, check, note]);
    // The web's editor page: the list gives way to it, its buttons at the left.
    f.inline = true;
    f.place = 7;
    f.left = true;
    f.submit = "Import".into();
    f.data = json!({ "editor": "import", "plan": null, "planned": "" });
    f.ready = |f| f.data["plan"]["dryRun"].as_bool() == Some(true) && arr(&f.data["plan"]["rules"]).iter().any(|x| s(x, "error").is_empty());
    // A change to the format or the contents needs another dry run.
    f.adjust = |f| {
        if f.data["plan"].is_object() && f.data["planned"].as_str() != Some(format!("{}\n{}", f.fields[0].choice(), f.fields[2].value).as_str()) {
            f.data["plan"] = Value::Null;
            f.fields.truncate(IMPORT_FIELDS);
            f.fields[4].hidden = false;
        }
    };
    f.shape = |f, body| *body = import_body(f, false);
    f.act = Some(|app, i, _| {
        if i == 3 {
            import_send(app, true);
        }
    });
    f.local = Some(|app, _| import_send(app, false));
    f
}

fn import_send(app: &crate::App, dry: bool) {
    let Some(client) = app.client() else { return };
    let body = {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        if f.fields.len() < IMPORT_FIELDS {
            return;
        }
        if f.fields[2].value.trim().is_empty() {
            f.error = "Paste the file's contents first.".into();
            drop(slot);
            return app.form_paint(true);
        }
        f.error.clear();
        f.busy = true;
        import_body(f, dry)
    };
    app.form_paint(true);
    app.rt.spawn(async move {
        let r = client.call("POST", "/api/observe/rules/import", &[], Some(body)).await;
        crate::on_ui(move |app, _| {
            let done = {
                let mut slot = app.form.borrow_mut();
                let Some(f) = slot.as_mut().filter(|f| f.data["editor"] == "import") else { return };
                f.busy = false;
                match r {
                    Ok(v) => {
                        let problems = !arr(&v["errors"]).is_empty() || arr(&v["rules"]).iter().any(|x| !s(x, "error").is_empty());
                        if dry || problems {
                            set_plan(f, v);
                            false
                        } else {
                            true
                        }
                    }
                    Err(e) => {
                        f.error = crate::pages::explain(&e);
                        false
                    }
                }
            };
            if done {
                app.close_form();
                app.summary("Rules imported.");
                again(app);
            } else {
                app.form_paint(true);
            }
        });
    });
}

// ---- The demo --------------------------------------------------------------------------

pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    let rule = |uid: &str| arr(&x["rules"]).into_iter().find(|r| s(r, "uid") == uid);
    match id {
        "new" => Some(rule_form(None, &x)),
        "edit" => rule("r1").map(|r| rule_form(Some(&r), &x)),
        "record" => rule("r3").map(|r| rule_form(Some(&r), &x)),
        "preview" => rule("r1").map(|r| {
            let mut f = rule_form(Some(&r), &x);
            f.data["preview"] = demo_data()["/observe/rules/preview"].clone();
            let d = sync(&f);
            rebuild(&mut f, d);
            f
        }),
        "import" => Some(import_form(&x)),
        "import-checked" => {
            let mut f = import_form(&x);
            f.fields[2].value = "groups:\n  - name: node\n    rules:\n      - alert: Node down\n        expr: up == 0\n".into();
            set_plan(&mut f, demo_data()["/observe/rules/import"].clone());
            Some(f)
        }
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static RULES: Spec = Spec {
    slug: "rules",
    crumb: "Observe › Alert Rules",
    title: "Alert Rules",
    description: "Alerting and recording rules, by folder and group",
    tab_names: &[],
    // The tab's list goes unused: the page reads the rules again whole
    // (extra), since the catalog drops label names such as env.
    tabs: &[Tab {
        path: "/api/observe/rules",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Rule", 320.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No alert rules.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/observe/rules"]]),
    }],
    web: "/#observe/rules",
    live: "api:/observe/rules",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn saving_a_rule_sends_what_the_web_sends() {
        let f = demo_form("edit").expect("edit");
        assert_eq!(f.method, "PUT");
        assert_eq!(f.path, "/api/observe/rules/r1");
        let b = f.body();
        let r = arr(&demo_data()["/observe/rules"]).into_iter().find(|r| s(r, "uid") == "r1").expect("r1");
        // The rule as read, its labels and annotations rebuilt as the web's.
        assert_eq!(b["uid"], "r1");
        assert_eq!(b["title"], "High CPU");
        assert_eq!(b["group"], json!({ "id": "g1", "name": "Hosts", "folderId": "df1", "intervalSeconds": 60 }));
        assert_eq!(b["queries"], r["queries"]);
        assert_eq!(b["condition"], "C");
        assert_eq!(b["labels"], json!({ "severity": "critical", "team": "platform" }));
        assert_eq!(b["annotations"], json!({ "summary": "CPU above 90% on {{ $labels.instance }}", "runbook_url": "https://runbooks.example.com/high-cpu" }));
        assert_eq!(b["record"], Value::Null);
        assert_eq!(b["muteWindows"], json!(["w1"]));
        assert_eq!(b["version"], 4);
    }

    #[test]
    fn a_new_rule_starts_as_the_webs() {
        let mut f = demo_form("new").expect("new");
        assert_eq!(f.method, "POST");
        assert_eq!(f.path, "/api/observe/rules");
        let b = f.body();
        let refs: Vec<String> = arr(&b["queries"]).iter().map(|q| s(q, "refId").into_owned()).collect();
        assert_eq!(refs, ["A", "B", "C"]);
        assert_eq!(
            b["queries"][0],
            json!({ "refId": "A", "datasource": { "uid": "wmi-metrics", "type": "wmi-metrics" }, "expr": "", "relativeTimeRange": { "from": 600, "to": 0 } })
        );
        assert_eq!(b["queries"][2]["conditions"], json!([{ "evaluator": { "type": "gt", "params": [0] } }]));
        assert_eq!(b["condition"], "C");
        assert_eq!(b["labels"], json!({ "severity": "warning" }));
        assert_eq!(b["annotations"], json!({}));
        assert_eq!(b["record"], Value::Null);
        assert_eq!(b["muteWindows"], json!([]));
        assert_eq!(b["group"], json!({ "name": "", "folderId": "", "intervalSeconds": 60 }));
        // Typing the query and choosing "is within" reshapes as the web's.
        let at = |f: &Form, id: &str| ids(f).iter().position(|x| x == id).expect(id);
        let n = f.fields.len();
        let q = at(&f, "q0:text");
        f.fields[q].value = "up == 0".into();
        let ev = at(&f, "q2:ev");
        f.fields[ev].choose("within_range");
        (f.adjust)(&mut f);
        assert_eq!(f.fields.len(), n, "a choice keeps the fields");
        let b = f.body();
        assert_eq!(b["queries"][0]["expr"], "up == 0");
        assert_eq!(b["queries"][2]["conditions"], json!([{ "evaluator": { "type": "within_range", "params": [0, 100] } }]));
        // A recording rule records the condition's result.
        let kind = at(&f, "kind");
        f.fields[kind].choose("record");
        (f.adjust)(&mut f);
        assert_eq!(f.fields.len(), n);
        assert_eq!(f.body()["record"], json!({ "metric": "", "from": "C" }));
    }

    #[test]
    fn the_verdict_counts_every_instance() {
        let x = demo_extra();
        assert_eq!(totals(&arr(&x["rules"])), (2, 1, 1));
        let groups = grouped(&arr(&x["rules"]));
        assert_eq!(groups.iter().map(|g| g.0.as_str()).collect::<Vec<_>>(), ["df1", "df2", ""]);
        assert_eq!(labels_text(&json!({ "__name__": "x", "team": "a" })), "team=a");
        assert_eq!(number(&json!(93.4)), "93.4");
        assert_eq!(number(&json!(60.0)), "60");
    }
}
