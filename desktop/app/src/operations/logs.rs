//! Logs Browser (Observe), as the web's page: the services (or any label's
//! values) found in the logs, lines by level over the range, the latest
//! lines of a chosen service, and the labels with most values, each one
//! step from Explore. Searching with LogQL is Explore's, a rich editor, in
//! the embedded web view.

use std::rc::Rc;
use std::sync::Mutex;

use serde_json::{json, Map, Value};

use super::catalog::{first, s, Items, Side, Spec, Tab};
use super::chart::{frames, Plot, Series};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::kube::{row, sec, t, Cx};
use crate::TableCell;

/// The source, the label the services are grouped by and the chosen value.
static VIEW: Mutex<(String, String, String)> = Mutex::new((String::new(), String::new(), String::new()));

fn view() -> (String, String, String) {
    VIEW.lock().map(|v| v.clone()).unwrap_or_default()
}

fn set_view(f: impl FnOnce(&mut (String, String, String))) {
    if let Ok(mut v) = VIEW.lock() {
        f(&mut v);
    }
}

/// The log view's options, as the web's logs panel in the Logs Browser:
/// Time on, Labels off, Wrap lines on, Prettify JSON off, no dedupe,
/// newest first; and the lines whose details are open.
struct Opts {
    time: bool,
    labels: bool,
    wrap: bool,
    pretty: bool,
    dedupe: usize,
    oldest: bool,
    open: Vec<usize>,
}

static OPTS: Mutex<Opts> = Mutex::new(Opts { time: true, labels: false, wrap: true, pretty: false, dedupe: 0, oldest: false, open: Vec::new() });

fn opts<R>(f: impl FnOnce(&mut Opts) -> R) -> Option<R> {
    OPTS.lock().ok().map(|mut o| f(&mut o))
}

const DEDUPE: [&str; 4] = ["None", "Exact", "Numbers", "Signature"];
const ORDER: [&str; 2] = ["Newest first", "Oldest first"];
const CHEVRON_RIGHT: &str = "M9 18l6-6-6-6";
const CHEVRON_DOWN: &str = "M6 9l6 6 6-6";

/// A line's key for dedupe, as the web's: the words, the words with
/// numbers as 0, or only what is not a letter or digit.
fn signature(body: &str, how: usize) -> String {
    match how {
        1 => body.to_string(),
        2 => {
            let mut out = String::new();
            let mut num = false;
            for c in body.chars() {
                if c.is_ascii_digit() || (num && c == '.') {
                    if !num {
                        out.push('0');
                    }
                    num = true;
                } else {
                    num = false;
                    out.push(c);
                }
            }
            out
        }
        _ => body.chars().filter(|c| !c.is_alphanumeric()).collect(),
    }
}

/// A JSON body indented, as the web's Prettify JSON; None when it is not.
fn prettify(body: &str) -> Option<String> {
    let t = body.trim();
    if !t.starts_with('{') && !t.starts_with('[') {
        return None;
    }
    serde_json::from_str::<Value>(t).ok().and_then(|v| serde_json::to_string_pretty(&v).ok())
}

const PREFERRED: [&str; 7] = ["service", "service_name", "app", "container", "job", "unit", "host"];

fn quote(v: &str) -> String {
    format!("\"{}\"", v.replace('\\', "\\\\").replace('"', "\\\""))
}

/// The web's selector: the chosen value, or every line with the label.
fn selector(group: &str, pick: &str) -> String {
    if group.is_empty() {
        String::new()
    } else if pick.is_empty() {
        format!("{{{group}=~\".+\"}}")
    } else {
        format!("{{{group}={}}}", quote(pick))
    }
}

fn log_sources(all: &Value) -> Vec<Value> {
    arr(all).into_iter().filter(|d| s(d, "queryLanguage") == "logql").collect()
}

/// The group to show: the one chosen, else the web's preferred labels, a
/// label with several values, or the first.
fn group_of(chosen: &str, labels: &[String], values: &Map<String, Value>) -> String {
    if !chosen.is_empty() && labels.iter().any(|l| l == chosen) {
        return chosen.to_string();
    }
    PREFERRED
        .iter()
        .find(|p| labels.iter().any(|l| l == *p))
        .map(|p| p.to_string())
        .or_else(|| labels.iter().find(|l| values.get(*l).and_then(Value::as_array).is_some_and(|v| v.len() > 1)).cloned())
        .or_else(|| labels.first().cloned())
        .unwrap_or_default()
}

fn query(uid: &str, q: Value) -> Value {
    let (from, to) = super::obstime::get("logs");
    let mut one = json!({ "refId": "A", "datasource": { "uid": uid } });
    if let (Some(o), Some(add)) = (one.as_object_mut(), q.as_object()) {
        o.extend(add.clone());
    }
    json!({ "from": from, "to": to, "queries": [one] })
}

fn volume_body(uid: &str, sel: &str) -> Value {
    let step = (super::obstime::span("logs") / 80).max(10);
    query(uid, json!({ "expr": format!("sum by (level) (count_over_time({sel} [{step}s]))"), "legendFormat": "{{level}}" }))
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let sources = client.call("GET", "/api/observe/datasources", &[], None).await.unwrap_or(Value::Null);
    let logs = log_sources(&sources);
    let (mut uid, group, pick) = view();
    if !logs.iter().any(|d| s(d, "uid") == uid) {
        uid = logs.first().map(|d| s(d, "uid").into_owned()).unwrap_or_else(|| "wmi-logs".into());
    }
    let meta = |what: String| format!("/api/observe/datasources/{}/metadata?{what}", crate::search::encode(&uid));
    let mut error = String::new();
    let labels: Vec<String> = match client.call("GET", &meta("what=labels".into()), &[], None).await {
        Ok(v) => arr(&v).iter().filter_map(|x| x.as_str().map(str::to_string)).collect(),
        Err(e) => {
            error = e.to_string();
            vec![]
        }
    };
    let mut values = Map::new();
    for l in &labels {
        let v = client.call("GET", &meta(format!("what=values&label={}", crate::search::encode(l))), &[], None).await.unwrap_or(json!([]));
        values.insert(l.clone(), if v.is_array() { v } else { json!([]) });
    }
    let group = group_of(&group, &labels, &values);
    let sel = selector(&group, &pick);
    let volume = if sel.is_empty() {
        Value::Null
    } else {
        client.call("POST", "/api/observe/query", &[], Some(volume_body(&uid, &sel))).await.unwrap_or_else(|e| json!({ "chartError": e.to_string() }))
    };
    let lines = if pick.is_empty() || sel.is_empty() {
        Value::Null
    } else {
        client.call("POST", "/api/observe/query", &[], Some(query(&uid, json!({ "expr": sel, "maxLines": 200 })))).await.unwrap_or(Value::Null)
    };
    json!({ "sources": logs, "uid": uid, "labels": labels, "values": values, "group": group, "volume": volume, "lines": lines, "error": error })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let (_, group, pick) = view();
    let uid = "wmi-logs";
    let meta = format!("/observe/datasources/{uid}/metadata");
    let labels: Vec<String> = arr(&d[format!("{meta}?what=labels").as_str()]).iter().filter_map(|x| x.as_str().map(str::to_string)).collect();
    let mut values = Map::new();
    for l in &labels {
        values.insert(l.clone(), d[format!("{meta}?what=values&label={l}").as_str()].clone());
    }
    let group = group_of(&group, &labels, &values);
    let lines = if pick.is_empty() { Value::Null } else { d["/observe/query#lines"].clone() };
    json!({
        "sources": log_sources(&d["/observe/datasources"]), "uid": uid, "labels": labels, "values": values,
        "group": group, "volume": d["/observe/query#volume"], "lines": lines, "error": "",
    })
}

/// The latest lines: Core sends a logs frame as columns; each row becomes
/// one object, with its labels flattened in.
fn lines(v: &Value) -> Vec<Value> {
    let (frames, _) = frames(v, None);
    let Some(f) = frames.iter().find(|f| f["meta"]["type"] == "logs").or(frames.first()) else { return vec![] };
    let fields = f["fields"].as_array().cloned().unwrap_or_default();
    let n = fields.iter().map(|x| x["values"].as_array().map_or(0, Vec::len)).max().unwrap_or(0);
    (0..n)
        .map(|i| {
            let mut o = Map::new();
            for x in &fields {
                let name = x["name"].as_str().unwrap_or_default().to_ascii_lowercase();
                let val = x["values"][i].clone();
                let labels = match &val {
                    Value::Object(l) => Some(l.clone()),
                    Value::String(text) if name == "labels" => serde_json::from_str::<Map<String, Value>>(text).ok(),
                    _ => None,
                };
                match (name.as_str(), labels) {
                    ("labels", Some(l)) => {
                        for (k, lv) in l {
                            o.entry(format!("label:{k}")).or_insert(lv);
                        }
                    }
                    _ => {
                        o.insert(name, val);
                    }
                }
            }
            Value::Object(o)
        })
        .collect()
}

/// A line's level: its tone and word, as the web's log view.
fn level_of(l: &Value) -> (i32, &'static str) {
    match first(l, &["level", "detected_level", "label:level", "label:detected_level"]).to_ascii_lowercase().as_str() {
        "error" | "err" | "fatal" | "critical" | "crit" => (28, "Error"),
        "warn" | "warning" => (27, "Warning"),
        "info" => (26, "Info"),
        "debug" | "trace" => (29, "Debug"),
        _ => (29, "Unknown"),
    }
}

/// The time to sort lines by.
fn time_key(l: &Value) -> f64 {
    let t = &l[["time", "timestamp", "ts"].iter().find(|k| l.get(**k).is_some()).copied().unwrap_or("time")];
    match t {
        Value::Number(x) => x.as_f64().unwrap_or(0.0),
        Value::String(s) => s.parse::<jiff::Timestamp>().map(|ts| ts.as_millisecond() as f64).or_else(|_| s.parse::<f64>()).unwrap_or(0.0),
        _ => 0.0,
    }
}

/// The lines as the web's log view: its bar (Time, Labels, Wrap lines,
/// Prettify JSON, Dedupe, Order), then a line each: the chevron that opens
/// its details, the level, the time, its labels and the words.
fn log_view(mut k: crate::KSec, found: &[Value]) -> crate::KSec {
    use crate::kube::tabs::{check, choose};
    let o = opts(|o| (o.time, o.labels, o.wrap, o.pretty, o.dedupe, o.oldest, o.open.clone())).unwrap_or((true, false, true, false, 0, false, vec![]));
    let (time, labels, wrap, pretty, dedupe, oldest, open) = o;
    let pick = |label: &str, options: &[&str], at: usize| {
        let mut r = choose(label, &options.iter().map(|x| x.to_string()).collect::<Vec<_>>(), at, "");
        r.kind = 41;
        r
    };
    k.bar = super::model(vec![
        check("Time", "", time),
        check("Labels", "", labels),
        check("Wrap lines", "", wrap),
        check("Prettify JSON", "", pretty),
        pick("Dedupe", &DEDUPE, dedupe),
        pick("Order", &ORDER, usize::from(oldest)),
    ]);
    k.logs = true;
    let mut lines: Vec<&Value> = found.iter().collect();
    lines.sort_by(|a, b| {
        let (x, y) = (time_key(a), time_key(b));
        if oldest {
            x.total_cmp(&y)
        } else {
            y.total_cmp(&x)
        }
    });
    // Dedupe: a line the same as the one before (by the strategy) counts
    // there instead.
    let mut kept: Vec<(&Value, usize)> = vec![];
    for l in lines {
        let body = first(l, &["line", "body", "message", "msg"]);
        if dedupe > 0 {
            if let Some(last) = kept.last_mut() {
                let lb = first(last.0, &["line", "body", "message", "msg"]);
                if level_of(last.0) == level_of(l) && signature(&lb, dedupe) == signature(&body, dedupe) {
                    last.1 += 1;
                    continue;
                }
            }
        }
        kept.push((l, 0));
    }
    let mut rows = vec![];
    for (i, (l, dup)) in kept.iter().enumerate() {
        let (tone, word) = level_of(l);
        let is_open = open.contains(&i);
        let mut chevron = t("");
        // Small, a line high (kube.slint).
        chevron.light = true;
        chevron.icons = super::model(vec![crate::KIcon {
            d: if is_open { CHEVRON_DOWN } else { CHEVRON_RIGHT }.into(),
            label: if is_open { "Hide details" } else { "Show details" }.into(),
            off: false,
        }]);
        let raw = first(l, &["line", "body", "message", "msg"]).into_owned();
        let body = if pretty { prettify(&raw).unwrap_or(raw) } else { raw };
        let body = if *dup > 0 { format!("{body}  ×{}", dup + 1) } else { body };
        let mut words = t(body).mono();
        words.clip = !wrap;
        let mut cells = vec![chevron, t(word).tone(tone)];
        if time {
            let mut w = t(when(l)).mono();
            w.light = true;
            w.clip = true;
            cells.push(w);
        }
        if labels {
            let pairs: Vec<String> = l
                .as_object()
                .map(|m| m.iter().filter_map(|(k, v)| k.strip_prefix("label:").map(|k| format!("{k}={}", v.as_str().unwrap_or_default()))).collect())
                .unwrap_or_default();
            let mut w = t(pairs.join(" ")).mono();
            w.light = true;
            cells.push(w);
        }
        cells.push(words);
        rows.push(row(cells));
        // The line's details under it: its level and labels, as the web's.
        if is_open {
            let mut facts = vec![format!("Level  {}", first(l, &["level", "detected_level", "label:level"]))];
            if let Some(m) = l.as_object() {
                facts.extend(m.iter().filter_map(|(k, v)| k.strip_prefix("label:").map(|k| format!("{k}  {}", v.as_str().unwrap_or_default()))));
            }
            let mut d = vec![t(""), t("")];
            if time {
                d.push(t(""));
            }
            if labels {
                d.push(t(""));
            }
            d.push(t(facts.join("\n")));
            let mut r = row(d);
            r.kind = 42;
            rows.push(r);
        }
    }
    // In pixels, as the web's line: the chevron, the level (5.5rem), the
    // time and labels at their own width; the text takes the rest (0), and
    // the total of the others ends the list (kube.slint).
    let mut widths = vec![32.0, 92.0];
    if time {
        widths.push(172.0);
    }
    if labels {
        widths.push(220.0);
    }
    let fixed: f32 = widths.iter().sum();
    widths.extend([0.0, fixed]);
    let mut k = crate::kube::table(k, &[], &widths, rows);
    // As pixels (table() makes shares of them).
    k.widths = super::model(widths);
    k
}

/// A line's time as the clock shows it, in the viewer's time zone.
fn when(v: &Value) -> String {
    let t = &v[["time", "timestamp", "ts"].iter().find(|k| v.get(**k).is_some()).copied().unwrap_or("time")];
    let offset = wmi_desktop_platform::utc_offset_minutes() as i64 * 60;
    let secs = match t {
        Value::Number(x) => x.as_f64().map(|ms| (if ms > 1e15 { ms / 1e6 } else { ms } / 1000.0) as i64),
        Value::String(text) => {
            text.parse::<jiff::Timestamp>().ok().map(|ts| ts.as_second()).or_else(|| text.parse::<f64>().ok().map(|ms| (ms / 1000.0) as i64))
        }
        _ => None,
    };
    match secs {
        // The web's log view: the local date and time.
        Some(s) => jiff::Timestamp::from_second(s + offset).map(|t| t.strftime("%Y-%m-%d %H:%M:%S").to_string()).unwrap_or_else(|_| "—".into()),
        None => "—".into(),
    }
}

/// Lines by level as stacked bars, errors red and warnings amber.
fn levels(resp: &Value) -> Plot {
    let (frames, mut error) = frames(resp, None);
    if let Some(e) = resp["chartError"].as_str() {
        error = e.to_string();
    }
    let mut series: Vec<Series> = super::chart::series_of(frames);
    for x in &mut series {
        let name = x.name.trim_start_matches("level=").trim_matches(|c| c == '{' || c == '}').to_ascii_lowercase();
        x.tone = match name.as_str() {
            "error" | "err" | "fatal" | "critical" | "crit" => 4,
            "warn" | "warning" => 2,
            "info" => 0,
            "debug" | "trace" => 5,
            _ => 1,
        };
        x.name = name;
    }
    if series.is_empty() && error.is_empty() {
        error = "No data in this range.".into();
    }
    let (start, end) = super::obstime::ends("logs");
    Plot { title: String::new(), series, bars: true, note: error, start, end, ..Default::default() }
}

fn strings(v: &Value) -> Vec<String> {
    arr(v).iter().filter_map(|x| x.as_str().map(str::to_string)).collect()
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (_, x) = data(p);
    let (_, _, pick) = view();
    let group = s(&x, "group").into_owned();
    let labels = strings(&x["labels"]);
    st.set_list_crumbs(crate::kube::strings(&["Observe".into(), "Logs Browser".into()]));
    st.set_list_title(LOGS.title.into());
    let mut bands = vec![];
    if !s(&x, "error").is_empty() {
        bands.push(crate::kube::one(crate::kube::notice(&s(&x, "error"), 3)));
    }
    // Services: the group's values, the chosen one marked.
    let mut services = sec("lg-services", 0, "Services");
    let mut acts = vec![];
    let sources = arr(&x["sources"]);
    if sources.len() > 1 {
        let names: Vec<String> = sources.iter().map(|d| s(d, "name").into_owned()).collect();
        let at = sources.iter().position(|d| s(d, "uid") == s(&x, "uid")).unwrap_or(0);
        acts.push(crate::kube::pick("lg-source", &names, at));
    }
    let by: Vec<String> = labels.iter().map(|l| format!("By {l}")).collect();
    acts.push(crate::kube::pick("lg-group", &by, labels.iter().position(|l| *l == group).unwrap_or(0)));
    services.actions = super::model(acts);
    let names = strings(&x["values"][group.as_str()]);
    if labels.is_empty() {
        services.kind = 11;
        services.note = "No logs in the store yet. Agents send warnings and errors by default; see Ingestion.".into();
    } else {
        // The web's namelist: names centred, the chosen one raised.
        let rows: Vec<crate::KRow> = names
            .iter()
            .map(|v| {
                let mut r = row(vec![t(v.clone())]);
                r.kind = 39;
                r.on = *v == pick;
                r
            })
            .collect();
        services.kind = 2;
        services.rows = super::model(rows);
    }
    // Levels Over Time.
    let mut chart = sec("lg-levels", 36, &if pick.is_empty() { "Levels Over Time".to_string() } else { format!("Levels Over Time: {group} {pick}") });
    chart.meta = "Lines per interval, by level".into();
    chart.plot = super::chart::data(&levels(&x["volume"]), 0.22);
    let mut parts = vec![chart];
    // Latest Lines of the chosen value.
    if !pick.is_empty() {
        let found = lines(&x["lines"]);
        let mut latest = sec("lg-lines", 0, &format!("Latest Lines: {pick}"));
        latest.actions = super::model(vec![crate::kube::act("lg-explore-lines", "Open in Explore", false)]);
        if found.is_empty() {
            latest.kind = 11;
            latest.note = "No lines in this range.".into();
        } else {
            latest = log_view(latest, &found);
        }
        parts.push(latest);
    }
    // Top Labels, by number of values.
    let mut top: Vec<(String, Vec<String>)> = labels.iter().map(|l| (l.clone(), strings(&x["values"][l.as_str()]))).collect();
    top.sort_by_key(|x| std::cmp::Reverse(x.1.len()));
    top.truncate(12);
    let rows = top
        .iter()
        .map(|(l, v)| {
            let mut ex = v.iter().take(5).cloned().collect::<Vec<_>>().join(", ");
            if v.len() > 5 {
                ex.push_str(", …");
            }
            row(vec![t(l.clone()).link(), t(v.len().to_string()).tone(21), t(ex)])
        })
        .collect();
    let mut labels_sec = crate::kube::table(sec("lg-top", 0, "Top Labels"), &["Label", "Values", "Examples"], &[0.25, 0.12, 0.63], rows);
    labels_sec.meta = "By number of values".into();
    let mut band = crate::kube::two_own(services, labels_sec, 0.3);
    band.parts = super::model(parts);
    bands.push(band);
    let head = vec![
        super::obstime::action("logs"),
        crate::ActionItem { id: "lg-explore".into(), label: "Open in Explore".into(), primary: false, needs_row: false, danger: false },
    ];
    crate::panels::show(st, "logs", "Services, levels over time and the labels in your logs", head, bands);
}

// ---- Clicks -------------------------------------------------------------------------

fn explore(x: &Value, all: bool) {
    let (_, _, pick) = view();
    let uid = s(x, "uid").into_owned();
    let mut sel = selector(&s(x, "group"), &pick);
    if all && sel.is_empty() {
        sel = "{level=~\".+\"}".into();
    }
    super::obstime::open_explore("logs", &uid, json!([{ "refId": "A", "datasource": { "uid": uid }, "expr": sel }]));
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if super::obstime::header(app, "logs", id) {
        return true;
    }
    if id != "lg-explore" {
        return false;
    }
    if let Some((_, x)) = page_data(app) {
        explore(&x, true);
    }
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((_, x)) = page_data(app) else { return };
    let group = s(&x, "group").into_owned();
    match (sid, id) {
        ("lg-services", "link") => {
            let names = strings(&x["values"][group.as_str()]);
            if let Some(v) = names.get(row.max(0) as usize) {
                let v = v.clone();
                set_view(|w| {
                    w.1 = group.clone();
                    w.2 = if w.2 == v { String::new() } else { v };
                });
                opts(|o| o.open.clear());
                again(app);
            }
        }
        ("lg-top", "link") => {
            let labels = strings(&x["labels"]);
            let mut top: Vec<(String, usize)> = labels.iter().map(|l| (l.clone(), arr(&x["values"][l.as_str()]).len())).collect();
            top.sort_by_key(|x| std::cmp::Reverse(x.1));
            if let Some((l, _)) = top.get(row.max(0) as usize) {
                let l = l.clone();
                set_view(|w| {
                    w.1 = l;
                    w.2.clear();
                });
                again(app);
            }
        }
        (_, "lg-explore-lines") => explore(&x, false),
        // The log view's ticks: Time, Labels, Wrap lines, Prettify JSON.
        ("lg-lines", "toggle") => {
            opts(|o| match row {
                0 => o.time = !o.time,
                1 => o.labels = !o.labels,
                2 => o.wrap = !o.wrap,
                3 => o.pretty = !o.pretty,
                _ => {}
            });
            app.render();
        }
        // A chevron: the row's line (details rows come after open lines).
        ("lg-lines", "cell-icon") => {
            opts(|o| {
                let mut at = 0usize;
                let mut r = 0i32;
                loop {
                    if r == row {
                        break;
                    }
                    r += if o.open.contains(&at) { 2 } else { 1 };
                    if r > row {
                        return;
                    }
                    at += 1;
                }
                if let Some(p) = o.open.iter().position(|x| *x == at) {
                    o.open.remove(p);
                } else {
                    o.open.push(at);
                }
            });
            app.render();
        }
        _ => {}
    }
}

pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    let Some((_, x)) = page_data(app) else { return };
    match (sid, id) {
        // Dedupe and Order: the lines' order changes, so details close.
        ("lg-lines", "row-4") => {
            opts(|o| {
                o.dedupe = i.clamp(0, 3) as usize;
                o.open.clear();
            });
            app.render();
        }
        ("lg-lines", "row-5") => {
            opts(|o| {
                o.oldest = i == 1;
                o.open.clear();
            });
            app.render();
        }
        ("lg-services", "lg-group") => {
            if let Some(l) = strings(&x["labels"]).get(i.max(0) as usize) {
                let l = l.clone();
                set_view(|w| {
                    w.1 = l;
                    w.2.clear();
                });
                again(app);
            }
        }
        ("lg-services", "lg-source") => {
            if let Some(d) = arr(&x["sources"]).get(i.max(0) as usize) {
                let uid = s(d, "uid").into_owned();
                set_view(|w| *w = (uid, String::new(), String::new()));
                again(app);
            }
        }
        _ => {}
    }
}

/// The demo's dialogs: the Time Range.
pub fn demo_form(id: &str) -> Option<crate::forms::Form> {
    (id == "time").then(|| super::obstime::form("logs"))
}

/// The demo's views: "pick" chooses the api service.
pub fn demo_view(which: &str) {
    set_view(|w| *w = (String::new(), String::new(), if which == "pick" { "api".into() } else { String::new() }));
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static LOGS: Spec = Spec {
    slug: "logs",
    crumb: "Observe › Logs Browser",
    title: "Logs Browser",
    description: "Services, levels over time and the labels in your logs",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/datasources",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Label", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No logs.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/observe/datasources"]]),
    }],
    web: "/#observe/logs",
    live: "",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_queries_are_the_webs() {
        assert_eq!(selector("service", "api"), "{service=\"api\"}");
        assert_eq!(selector("service", ""), "{service=~\".+\"}");
        assert_eq!(selector("", ""), "");
        let labels = vec!["host".to_string(), "service".to_string()];
        assert_eq!(group_of("", &labels, &Map::new()), "service");
        assert_eq!(group_of("host", &labels, &Map::new()), "host");
        let body = volume_body("wmi-logs", "{service=~\".+\"}");
        assert_eq!(body["queries"][0]["legendFormat"], json!("{{level}}"));
        assert!(body["queries"][0]["expr"].as_str().unwrap().starts_with("sum by (level) (count_over_time({service=~\".+\"} ["));
        let rows = lines(&json!({ "results": { "A": { "frames": [{ "meta": { "type": "logs" }, "fields": [
            { "name": "labels", "values": [{ "level": "error", "service": "api" }] },
            { "name": "Line", "values": ["boom"] },
        ] }] } } }));
        assert_eq!(rows[0]["label:level"], json!("error"));
        assert_eq!(rows[0]["line"], json!("boom"));
    }

    #[test]
    fn dedupes_and_prettifies_as_the_web() {
        assert_eq!(signature("took 12.5 ms in 3 tries", 2), "took 0 ms in 0 tries");
        assert_eq!(signature("GET /a 200", 3), " / ");
        assert_eq!(prettify("{\"a\":1}").as_deref(), Some("{\n  \"a\": 1\n}"));
        assert_eq!(prettify("plain words"), None);
    }
}
