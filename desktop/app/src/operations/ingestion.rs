//! Ingestion (Observe, administrators), as the web's page: how metrics,
//! logs, traces and profiles reach WeManageIt, on seven tabs. Agents (what
//! each Server's agent collects), Collectors (the Alloy Gateway with its
//! state and throughput, and configuration for a collector you run
//! yourself), OTLP and Remote Write (the addresses and ready-made
//! configuration), Tokens (ingest tokens), Scrape Jobs (and their
//! targets), Profiles (the store, the Profilers and Profile Targets) and
//! Stats (the write counters).
//!
//! Native: editing an agent's collection, a gateway's configuration,
//! your own collector's configuration, copying addresses, New Token (its
//! token shown once), New and Edit Scrape Job, a job's targets, and New
//! and Edit Profile Target. In the browser: revoking a token (it takes a
//! credential away), and deleting a scrape job or a Profile Target.

use std::cell::{Cell, RefCell};
use std::rc::Rc;

use serde_json::{json, Map, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{arr, data, demo_data, page_data};
use super::draft::{self, field, Kind as DK};
use crate::forms::{Field as F, Form, Kind as FK, Reveal};
use crate::kube::tabs::muted;
use crate::kube::{act, row, sec, t, Cx};
use crate::TableCell;

/// Lucide's plus and copy.
const PLUS: &str = "M5 12h14 M12 5v14";
const COPY: &str = "M10 8h12a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H10a2 2 0 0 1-2-2V10a2 2 0 0 1 2-2z M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2";

const TABS: [&str; 7] = ["Agents", "Collectors", "OTLP and Remote Write", "Tokens", "Scrape Jobs", "Profiles", "Stats"];

/// Whether the edition serves Core's add-ons (the web's withAddons): the
/// Alloy Gateway, the Profilers and the profile store.
fn addons() -> bool {
    crate::nav::serves_module("addons")
}

/// The tabs the edition shows: Collectors and Profiles need add-ons. The
/// page's tab index counts these.
fn tabs() -> Vec<&'static str> {
    let with = addons();
    TABS.into_iter().filter(|t| with || !matches!(*t, "Collectors" | "Profiles")).collect()
}

/// The page's description: profiles reach Core only through add-ons.
fn description() -> String {
    let what = if addons() { "metrics, logs, traces and profiles" } else { "metrics, logs and traces" };
    format!("How {what} reach {}", crate::nav::product())
}

/// The web's signals: (value, words).
const SIGNALS: [(&str, &str); 3] = [("metrics", "Metrics"), ("logs", "Logs"), ("traces", "Traces")];

thread_local! {
    static TAB: Cell<i32> = const { Cell::new(0) };
    /// Your Own Collector's choices (Null: the web's defaults) and the
    /// configuration Core rendered for them (None: the page's own).
    static OWN: RefCell<Value> = const { RefCell::new(Value::Null) };
    static RENDER: RefCell<Option<Value>> = const { RefCell::new(None) };
    /// The name a request in flight is about.
    static NOTE: RefCell<String> = const { RefCell::new(String::new()) };
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let get = |p: &'static str| async move { client.call("GET", p, &[], None).await.unwrap_or(Value::Null) };
    // Your Own Collector is on the OTLP tab too, which every edition
    // shows, so its configuration is always read.
    let render = client.call("POST", "/api/observe/collectors/render", &[], Some(own_body(&own()))).await.unwrap_or(Value::Null);
    // The collectors (the Alloy Gateway) and profiles come from add-ons:
    // without them Core has none to read.
    let with = addons();
    let addon = |p: &'static str| async move {
        if with {
            client.call("GET", p, &[], None).await.unwrap_or(Value::Null)
        } else {
            Value::Null
        }
    };
    json!({
        "collectors": addon("/api/observe/collectors").await,
        "tokens": get("/api/observe/ingest-tokens").await,
        "jobs": get("/api/observe/scrape-jobs").await,
        "profiles": addon("/api/observe/profiles/status").await,
        "targets": addon("/api/observe/profiles/targets").await,
        "stats": get("/api/observe/ingest/stats").await,
        "environments": get("/api/environments").await,
        "render": render,
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    json!({
        "collectors": d["/observe/collectors"],
        "tokens": d["/observe/ingest-tokens"],
        "jobs": d["/observe/scrape-jobs"],
        "profiles": d["/observe/profiles/status"],
        "targets": d["/observe/profiles/targets"],
        "stats": d["/observe/ingest/stats"],
        "environments": d["environments"],
        "render": d["/observe/collectors/render"],
    })
}

/// Reads the page again on the tab it shows.
fn reload(app: &crate::App) {
    app.ops_tab(TAB.with(Cell::get));
}

fn ago(iso: &str) -> String {
    crate::infra::ago(iso, super::now())
}

/// Core's address (the web's location.origin).
fn origin() -> String {
    crate::APP
        .with(|a| a.borrow().as_ref().and_then(|app| app.conn.borrow().as_ref().map(|c| c.address.trim_end_matches('/').to_string())))
        .unwrap_or_else(|| "http://127.0.0.1:5179".into())
}

/// The web's location.host.
fn host() -> String {
    let o = origin();
    o.split_once("://").map(|(_, h)| h.to_string()).unwrap_or(o)
}

/// A list of strings.
fn strs(v: &Value) -> Vec<String> {
    arr(v).iter().map(|x| x.as_str().map(str::to_string).unwrap_or_else(|| x.to_string())).collect()
}

/// The web's splitList: a comma or newline separated list.
fn split_list(text: &str) -> Vec<String> {
    text.split(['\n', ',']).map(str::trim).filter(|x| !x.is_empty()).map(str::to_string).collect()
}

/// toLocaleString of a count: 1,482.
fn thousands(n: i64) -> String {
    let digits = n.abs().to_string();
    let mut out = String::new();
    for (i, c) in digits.chars().enumerate() {
        if i > 0 && (digits.len() - i) % 3 == 0 {
            out.push(',');
        }
        out.push(c);
    }
    if n < 0 {
        format!("-{out}")
    } else {
        out
    }
}

fn number(v: &Value) -> i64 {
    v.as_i64().or_else(|| v.as_f64().map(|f| f.round() as i64)).unwrap_or(0)
}

fn environments(x: &Value) -> Vec<Value> {
    arr(&x["environments"])
}

fn env_name(x: &Value, id: &str) -> Option<String> {
    environments(x).iter().find(|e| s(e, "id") == id).map(|e| s(e, "name").into_owned())
}

/// The Servers to choose from, after a first choice.
fn env_options(x: &Value, first: &str) -> Vec<(String, String)> {
    let mut o = vec![(String::new(), first.to_string())];
    o.extend(environments(x).iter().map(|e| (s(e, "id").into_owned(), s(e, "name").into_owned())));
    o
}

fn opts(list: &[(&str, &str)]) -> Vec<(String, String)> {
    list.iter().map(|(v, w)| (v.to_string(), w.to_string())).collect()
}

/// Words on the page, as the web's muted p.
fn para(id: &str, text: &str) -> crate::KSec {
    let mut k = sec(id, 11, "");
    k.note = text.into();
    k
}

/// Buttons at the left on the page, as the web's button-row.
fn button_row(id: &str, buttons: Vec<crate::KAct>) -> crate::KSec {
    let mut k = sec(id, 11, "");
    k.buttons = super::model(buttons);
    k
}

fn empty(id: &str, title: &str, text: &str) -> crate::KSec {
    let mut e = sec(id, 14, title);
    e.note = text.into();
    e
}

fn copy_text(text: &str) -> bool {
    arboard::Clipboard::new().and_then(|mut c| c.set_text(text.to_string())).is_ok()
}

/// A panel of draft rows: the rows before them, then the fields, `per` to a line.
fn panel(id: &str, title: &str, head: Vec<crate::KRow>, fields: &[draft::Field], v: &Value, per: usize) -> crate::KSec {
    let across = |i: usize| -> Vec<f32> {
        if per == 3 {
            vec![i as f32, -2.0, -1.0]
        } else {
            vec![i as f32, -2.0]
        }
    };
    let at = head.len();
    let mut widths: Vec<f32> = (0..at).flat_map(across).collect();
    let mut rows = head;
    let (rs, ws, _) = draft::rows_per(fields, v, per);
    widths.extend(ws.iter().map(|w| if *w >= 0.0 { w + at as f32 } else { *w }));
    rows.extend(rs);
    let mut k = sec(id, 7, title);
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = per as i32;
    k
}

/// A fact of the web's facts list: its name, then its value (tone 1 to 4
/// a Status).
fn fact(label: &str, value: impl Into<String>, tone: i32, mono: bool) -> crate::KCell {
    let mut c = t(label).sub(value).tone(tone);
    c.mono = mono;
    c
}

/// Facts, `per` to a line, each `width` wide.
fn facts(id: &str, title: &str, list: Vec<crate::KCell>, per: usize, width: f32) -> crate::KSec {
    let mut k = sec(id, 1, title);
    k.rows = super::model(list.chunks(per).map(|c| row(c.to_vec())).collect());
    k.widths = super::model(vec![width]);
    k
}

// ---- Agents ----------------------------------------------------------------------------

const MODE_WORDS: [(&str, &str); 3] = [("errors", "Warnings and errors"), ("all", "Everything"), ("off", "Off")];
const SRC_KINDS: [(&str, &str); 3] = [("containers", "Containers"), ("journald", "journald"), ("file", "Files")];
const SRC_MODES: [(&str, &str); 4] = [("", "As the Server"), ("errors", "Warnings and errors"), ("all", "Everything"), ("off", "Off")];

fn agents_bands(agents: &[Value]) -> Vec<crate::KBand> {
    let mut parts =
        vec![para("ig-agents-words", "Agents send Server metrics and, by default, warning and error log lines. Choose per Server what they collect.")];
    if agents.is_empty() {
        parts.push(empty("ig-agents-none", "No Servers with Agents", "Add a Server under Infrastructure; its agent then appears here."));
        return parts.into_iter().map(crate::kube::one).collect();
    }
    let rows = agents
        .iter()
        .map(|a| {
            let mut name = t(s(a, "name").into_owned()).bold();
            if a["default"].as_bool() == Some(true) {
                name.sub = "Using the defaults".into();
            }
            let mode = s(a, "mode");
            let words = MODE_WORDS.iter().find(|(k, _)| *k == mode).map(|(_, w)| w.to_string()).unwrap_or_else(|| mode.to_string());
            let kinds: Vec<String> = arr(&a["sources"]).iter().map(|x| s(x, "kind").into_owned()).collect();
            let sources = if kinds.is_empty() { "Containers and journald".to_string() } else { kinds.join(", ") };
            let redact = if a["redact"].as_bool() == Some(true) { t("On").tone(26) } else { t("Off").tone(27) };
            let mut edit = t("");
            edit.button = "Edit".into();
            row(vec![
                name,
                t(words).tone(if mode == "off" { 29 } else { 26 }),
                t(sources),
                t(format!("{} s", number(&a["metricsIntervalSeconds"]))).tone(21),
                redact,
                edit,
            ])
        })
        .collect();
    let mut table = crate::kube::table(
        sec("ig-agents", 0, ""),
        &["Server", "Logs", "Sources", "Metrics every", "Redaction", ""],
        &[0.19, 0.2, 0.25, 0.15, 0.12, 0.09],
        rows,
    );
    // On the page, as the web's.
    table.bare = true;
    parts.push(table);
    parts.into_iter().map(crate::kube::one).collect()
}

fn list_key(kind: &str) -> &'static str {
    match kind {
        "journald" => "units",
        "file" => "paths",
        _ => "labels",
    }
}

fn list_label(kind: &str) -> &'static str {
    match kind {
        "journald" => "Units (comma separated, empty for all)",
        "file" => "Paths (globs, comma separated)",
        _ => "Container labels (k=v, comma separated)",
    }
}

/// A source's five rows: its kind, its list, its lines, its multi-line
/// start and Remove Source.
fn source_fields(src: &Value) -> Vec<F> {
    let kind = s(src, "kind").into_owned();
    let mut k = F::new("", "Kind", FK::Select(opts(&SRC_KINDS))).half();
    k.choose(&kind);
    k.group = "src-kind";
    let mut l = F::text("", list_label(&kind)).value(&strs(&src[list_key(&kind)]).join(", ")).half();
    l.group = "src-list";
    let mut m = F::new("", "Lines", FK::Select(opts(&SRC_MODES))).half();
    m.choose(&s(src, "mode"));
    m.group = "src-mode";
    let mut ml = F::text("", "Multi-line start (pattern)").value(&s(src, "multilineStart")).half();
    ml.group = "src-ml";
    let mut rm = F::new("", "", FK::Note);
    rm.button = "Remove Source".into();
    rm.group = "src-remove";
    vec![k, l, m, ml, rm]
}

/// Collection on a Server, as the web's AgentForm.
fn agent_form(a: &Value) -> Form {
    let mut init = a.clone();
    if !init["sources"].is_array() {
        init["sources"] = json!([]);
    }
    if !init["allowPaths"].is_array() {
        init["allowPaths"] = json!([]);
    }
    let sources = arr(&init["sources"]);
    let mut mode = F::new("mode", "Log lines", FK::Select(opts(&[("errors", "Warnings and errors (default)"), ("all", "Everything"), ("off", "Off")]))).half();
    mode.choose(&s(a, "mode"));
    let every = F::new("metricsIntervalSeconds", "Metrics interval (seconds)", FK::Number)
        .value(&a["metricsIntervalSeconds"].as_i64().map(|n| n.to_string()).unwrap_or_default())
        .required()
        .valid(|t| t.parse::<i64>().is_ok_and(|n| (5..=3600).contains(&n)), "Enter 5 to 3600 seconds.")
        .half();
    let mut redact = F::new("redact", "Redact secrets (tokens, passwords, keys) in lines before sending", FK::Check);
    redact.on = a["redact"].as_bool() == Some(true);
    let mut legend = F::new("", "Sources", FK::Note);
    legend.item = 6;
    legend.frame = 1;
    let mut fields = vec![mode, every, redact, legend];
    for src in &sources {
        fields.extend(source_fields(src));
    }
    let mut add = F::new("", "", FK::Note);
    add.button = "Add a Source".into();
    add.lead = PLUS;
    add.group = "src-add";
    fields.push(add);
    let mut paths = F::new("", "Allowed file paths", FK::Multi)
        .value(&strs(&init["allowPaths"]).join("\n"))
        .hint("The agent reads files only under these paths; one per line.");
    paths.rows = 3;
    paths.group = "allow";
    fields.push(paths);
    let path = format!("/api/observe/agent-logs/{}", crate::search::encode(&s(a, "environmentId")));
    let mut f = Form::new("ig-agent", &format!("Collection on {}", s(a, "name")), "PUT", path, fields);
    // The web's Observe dialog: its buttons at the left.
    f.left = true;
    f.wide = true;
    f.base = init;
    f.data = json!({ "orig": sources, "kinds": sources.iter().map(|x| s(x, "kind").into_owned()).collect::<Vec<_>>() });
    f.adjust = agent_adjust;
    f.press = agent_press;
    f.shape = agent_shape;
    f.done = "Collection saved.".into();
    f.saved = Some(reload);
    f
}

/// The sources' fields frame inside the fieldset, and a source whose kind
/// changed shows that kind's list, as the web's.
fn agent_adjust(f: &mut Form) {
    let mut idx = 0;
    let mut i = 0;
    while i < f.fields.len() {
        match f.fields[i].group {
            "src-kind" => {
                let kind = f.fields[i].choice().to_string();
                let before = f.data["kinds"][idx].as_str().unwrap_or_default().to_string();
                if kind != before && i + 1 < f.fields.len() {
                    // Keep what was typed for the kind it was.
                    let typed = split_list(&f.fields[i + 1].value);
                    if typed != strs(&f.data["orig"][idx][list_key(&before)]) && f.data["orig"][idx].is_object() {
                        f.data["orig"][idx][list_key(&before)] = json!(typed);
                    }
                    let now = strs(&f.data["orig"][idx][list_key(&kind)]).join(", ");
                    f.fields[i + 1].value = now;
                    f.fields[i + 1].label = list_label(&kind).into();
                    if let Some(k) = f.data["kinds"].as_array_mut().and_then(|a| a.get_mut(idx)) {
                        *k = json!(kind);
                    }
                }
                f.fields[i].frame = 2;
                idx += 1;
            }
            "src-list" | "src-mode" | "src-ml" | "src-remove" => f.fields[i].frame = 2,
            "src-add" => f.fields[i].frame = 3,
            _ => {}
        }
        i += 1;
    }
}

fn agent_press(f: &mut Form, i: usize, _which: usize) {
    let idx = f.fields[..i].iter().filter(|x| x.group == "src-kind").count();
    match f.fields.get(i).map(|x| x.group) {
        Some("src-remove") if i >= 4 => {
            f.fields.drain(i - 4..=i);
            for key in ["orig", "kinds"] {
                if let Some(a) = f.data[key].as_array_mut() {
                    if idx > 0 && idx - 1 < a.len() {
                        a.remove(idx - 1);
                    }
                }
            }
        }
        Some("src-add") => {
            let new = json!({ "kind": "file", "paths": [] });
            for (n, x) in source_fields(&new).into_iter().enumerate() {
                f.fields.insert(i + n, x);
            }
            if let Some(a) = f.data["orig"].as_array_mut() {
                a.push(new);
            }
            if let Some(a) = f.data["kinds"].as_array_mut() {
                a.push(json!("file"));
            }
        }
        _ => {}
    }
}

/// The web's body: the agent as read, with the sources as edited (keys
/// left unset stay out) and the allowed paths split.
fn agent_shape(f: &Form, body: &mut Value) {
    let mut sources = vec![];
    let mut idx = 0;
    for (j, x) in f.fields.iter().enumerate() {
        if x.group != "src-kind" {
            continue;
        }
        let mut o: Map<String, Value> = f.data["orig"][idx].as_object().cloned().unwrap_or_default();
        idx += 1;
        let kind = x.choice().to_string();
        o.insert("kind".into(), json!(kind));
        let key = list_key(&kind);
        let typed = f.fields.get(j + 1).map(|l| split_list(&l.value)).unwrap_or_default();
        if typed != strs(o.get(key).unwrap_or(&Value::Null)) {
            o.insert(key.into(), json!(typed));
        }
        match f.fields.get(j + 2).map(|m| m.choice().to_string()).unwrap_or_default() {
            m if m.is_empty() => {
                o.remove("mode");
            }
            m => {
                o.insert("mode".into(), json!(m));
            }
        }
        let ml = f.fields.get(j + 3).map(|m| m.value.clone()).unwrap_or_default();
        if ml.is_empty() {
            o.remove("multilineStart");
        } else {
            o.insert("multilineStart".into(), json!(ml));
        }
        sources.push(Value::Object(o));
    }
    body["sources"] = Value::Array(sources);
    let allow = f.fields.iter().find(|x| x.group == "allow").map(|x| split_list(&x.value)).unwrap_or_default();
    body["allowPaths"] = json!(allow);
}

// ---- Collectors ------------------------------------------------------------------------

/// The web's statusTone and statusWords, as a Status tone (1 good, 2
/// warn, 3 bad, 4 neutral, 9 unknown).
fn collector_state(st: &str) -> (String, i32) {
    match st {
        "running" => ("Running".into(), 1),
        "installing" => ("Installing".into(), 4),
        "pending" => ("Awaiting approval".into(), 4),
        "unhealthy" => ("Unhealthy".into(), 3),
        "installed" => ("Not running".into(), 2),
        other => (other.to_string(), 9),
    }
}

/// A Compose memory limit such as 512m or 1g, in bytes.
fn limit_bytes(limit: &str) -> i64 {
    let (n, shift) = match (limit.strip_suffix('m'), limit.strip_suffix('g')) {
        (Some(n), _) => (n, 20),
        (_, Some(n)) => (n, 30),
        _ => return 0,
    };
    if n.is_empty() || !n.chars().all(|c| c.is_ascii_digit()) {
        return 0;
    }
    n.parse::<i64>().map(|v| v << shift).unwrap_or(0)
}

fn mib(bytes: i64) -> String {
    format!("{} MiB", (bytes as f64 / (1u64 << 20) as f64).round() as i64)
}

fn rate(v: &Value) -> String {
    match v.as_f64() {
        None => "–".into(),
        Some(v) if v >= 100.0 => format!("{}/s", v.round() as i64),
        Some(v) => format!("{v:.1}/s"),
    }
}

fn collectors(x: &Value) -> Vec<Value> {
    arr(&x["collectors"]["collectors"])
}

fn collector_panel(i: usize, c: &Value) -> crate::KBand {
    let limit = limit_bytes(&s(c, "memoryLimit"));
    let reported = s(c, "reportedHash");
    let matches = if reported.is_empty() { None } else { Some(reported == s(c, "configHash")) };
    let mut list = vec![fact("Server", s(c, "server").into_owned(), 0, false)];
    if !s(c, "detail").is_empty() {
        list.push(fact("Detail", s(c, "detail").into_owned(), 0, false));
    }
    let version = s(c, "version");
    list.push(fact("Version", if version.is_empty() { "Not reported yet".to_string() } else { version.into_owned() }, 0, false));
    list.push(if c["configLoaded"].as_bool() == Some(false) {
        fact("Configuration", "The last configuration failed to load", 3, false)
    } else {
        match matches {
            Some(false) => fact("Configuration", "Runs a different configuration from the one WeManageIt wrote", 2, false),
            Some(true) => fact("Configuration", "Runs the configuration WeManageIt wrote", 1, false),
            None => fact("Configuration", "Not reported yet", 0, false),
        }
    });
    let memory = match c["memoryBytes"].as_i64() {
        None => "Not reported yet".to_string(),
        Some(b) if limit > 0 => format!("{} of {} ({} %)", mib(b), mib(limit), (b as f64 / limit as f64 * 100.0).round() as i64),
        Some(b) => mib(b),
    };
    list.push(fact("Memory", memory, 0, false));
    let last = s(c, "lastSeen");
    list.push(fact("Last sent", if last.is_empty() { "Not yet".to_string() } else { ago(&last) }, 0, false));
    let grpc = s(c, "grpcUrl");
    if !grpc.is_empty() {
        list.push(fact("OTLP/gRPC", grpc.trim_start_matches("http://").to_string(), 0, true));
    }
    let http = s(c, "httpUrl");
    if !http.is_empty() {
        list.push(fact("OTLP/HTTP", http.into_owned(), 0, true));
    }
    let syslog = s(&c["settings"], "SYSLOG");
    if !syslog.is_empty() && syslog != "off" {
        list.push(fact("Syslog", format!("{} on port {}, TCP and UDP", syslog.to_uppercase(), s(&c["settings"], "SYSLOG_PORT")), 0, false));
    }
    let mut k = facts(&format!("ig-col-{i}"), &s(c, "name"), list, 4, 220.0);
    let (words, tone) = collector_state(&s(c, "status"));
    k.meta = words.into();
    k.note_tone = tone;
    k.actions = super::model(vec![act("ig-config", "View Configuration", false)]);
    let rows = SIGNALS
        .iter()
        .map(|(id, label)| {
            let f = &c["flows"][*id];
            let failed = f["failed"].as_f64().unwrap_or(0.0);
            row(vec![
                t(*label).bold(),
                t(rate(&f["accepted"])).tone(21),
                t(rate(&f["refused"])).tone(21),
                t(rate(&f["failed"])).tone(if failed != 0.0 { 28 } else { 21 }),
            ])
        })
        .collect();
    let table = crate::kube::table(sec(&format!("ig-flows-{i}"), 0, ""), &["Signal", "Received", "Refused", "Failed to send"], &[0.4, 0.2, 0.2, 0.2], rows);
    crate::kube::joined(vec![k, table])
}

fn collectors_bands(x: &Value) -> Vec<crate::KBand> {
    let mut head = vec![para(
        "ig-col-words",
        "The Alloy Gateway is a Core add-on that receives OpenTelemetry over gRPC and HTTP, and syslog, and forwards it to Core. WeManageIt writes its configuration and issues its token. Each application's data keeps its own ingest token, so it stays scoped to that token's Server and workspace.",
    )];
    let data = &x["collectors"];
    if data.is_object() {
        let core = if s(data, "core").is_empty() { origin() } else { s(data, "core").into_owned() };
        head.push(crate::kube::notice(
            &if data["grpc"].as_bool() == Some(true) {
                format!("OTLP over gRPC is accepted at Core's own address ({core}) and passed to the gateway. Senders still need an ingest token.")
            } else {
                "OTLP over gRPC needs a running Alloy Gateway. OTLP over HTTP works without one.".to_string()
            },
            0,
        ));
        if collectors(x).is_empty() {
            head.push(empty(
                "ig-col-none",
                "No Collectors",
                "Install the Alloy Gateway from Integrations › Marketplace › Core Add-Ons. It then appears here with its state and throughput.",
            ));
        }
    }
    let mut bands: Vec<crate::KBand> = head.into_iter().map(crate::kube::one).collect();
    for (i, c) in collectors(x).iter().enumerate() {
        bands.push(collector_panel(i, c));
    }
    bands.push(own_band(x));
    bands
}

/// A gateway's configuration, as the web's ConfigDialog.
fn config_form(name: &str, v: &Value) -> Form {
    let mut words = F::new("", "", FK::Note).hint(
        "WeManageIt wrote this Alloy configuration when the gateway was installed. It holds no secrets: the token and Core's certificate authority come from the container's environment.",
    );
    words.item = 6;
    let mut copy = F::new("", "", FK::Note);
    copy.button = "Copy the Configuration".into();
    copy.lead = COPY;
    copy.group = "copy";
    let mut code = F::new("", "", FK::Note).hint(&s(v, "config"));
    code.item = 9;
    let hash = F::line("", &[("SHA-256", 4), (&*s(v, "hash"), 3)]);
    let mut f = Form::new("ig-config", &format!("{name} Configuration"), "GET", String::new(), vec![words, copy, code, hash]);
    f.wide = true;
    f.submit = String::new();
    f.cancel = "Close".into();
    f.data = json!({ "config": s(v, "config") });
    f.press = |f, i, _| {
        let text = s(&f.data, "config").into_owned();
        if copy_text(&text) {
            if let Some(x) = f.fields.get_mut(i) {
                x.button = "Copied".into();
            }
        } else {
            f.error = "Could not copy; select the configuration instead.".into();
        }
    };
    f
}

// ---- Your own collector ----------------------------------------------------------------

fn own() -> Value {
    let d = OWN.with(|o| o.borrow().clone());
    if d.is_object() {
        d
    } else {
        json!({ "format": "alloy", "signals": ["metrics", "logs", "traces"], "syslog": "" })
    }
}

fn own_body(d: &Value) -> Value {
    json!({ "format": d["format"], "signals": d["signals"], "syslog": d["syslog"] })
}

fn own_fields() -> Vec<draft::Field> {
    vec![
        field(
            "/format",
            "Collector",
            DK::Radio(vec![("alloy".into(), "Grafana Alloy".into(), String::new()), ("otelcol".into(), "OpenTelemetry Collector".into(), String::new())]),
        ),
        field("/signals", "Signals", DK::Checks(opts(&SIGNALS))),
        field("/syslog", "Syslog", DK::Select(opts(&[("", "Off"), ("rfc5424", "RFC 5424"), ("rfc3164", "RFC 3164 (BSD)")]))),
    ]
}

/// What Core rendered for the choices, or None when nothing is chosen.
fn own_out(x: &Value) -> Option<Value> {
    let d = own();
    if arr(&d["signals"]).is_empty() && s(&d, "syslog").is_empty() {
        return None;
    }
    let v = RENDER.with(|r| r.borrow().clone()).unwrap_or_else(|| x["render"].clone());
    v.is_object().then_some(v)
}

fn own_band(x: &Value) -> crate::KBand {
    let d = own();
    let out = own_out(x);
    let mut words = "Configuration for a collector you run yourself. Create an ingest token on the Tokens tab and set it as WMI_INGEST_TOKEN in the collector's environment.".to_string();
    if out.as_ref().is_some_and(|o| o["ca"].as_bool() == Some(true)) {
        words.push_str(" Core's certificate is not publicly trusted, so the configuration also trusts Core's own authority.");
    }
    let mut k = panel("ig-own", "Your Own Collector", vec![muted(&words)], &own_fields(), &d, 3);
    if out.is_some() {
        let mut c = act("ig-own-copy", "Copy the Configuration", false);
        c.lead = COPY.into();
        k.actions = super::model(vec![c]);
    }
    let mut parts = vec![k];
    if arr(&d["signals"]).is_empty() && s(&d, "syslog").is_empty() {
        parts.push(crate::kube::notice("Choose at least one signal.", 3));
    }
    if let Some(o) = out {
        let mut code = sec("ig-own-code", 9, "");
        code.note = s(&o, "config").into_owned().into();
        parts.push(code);
    }
    crate::kube::joined(parts)
}

/// Asks Core for the configuration of the choices.
fn render_own(app: &crate::App) {
    let d = own();
    if arr(&d["signals"]).is_empty() && s(&d, "syslog").is_empty() {
        return app.render();
    }
    app.render();
    super::vulnerabilities::call(app, "POST", "/api/observe/collectors/render".into(), Some(own_body(&d)), |app, v| {
        RENDER.with(|r| *r.borrow_mut() = Some(v.clone()));
        app.render();
    });
}

// ---- OTLP and Remote Write ---------------------------------------------------------------

fn endpoints() -> Vec<(String, String)> {
    let o = origin();
    let mut list: Vec<(String, String)> = vec![
        ("OTLP metrics".into(), format!("{o}/otlp/v1/metrics")),
        ("OTLP logs".into(), format!("{o}/otlp/v1/logs")),
        ("OTLP traces".into(), format!("{o}/otlp/v1/traces")),
        ("Prometheus remote write".into(), format!("{o}/ingest/v1/write")),
        ("Prometheus text import".into(), format!("{o}/ingest/v1/import/prometheus")),
    ];
    // gRPC arrives through the Alloy Gateway, a Core add-on.
    if addons() {
        list.push(("OTLP over gRPC (through the Alloy Gateway)".into(), host()));
    }
    list
}

fn remote_write() -> String {
    format!("remote_write:\n  - url: {}/ingest/v1/write\n    authorization:\n      type: Bearer\n      credentials: <ingest token>", origin())
}

/// "OTLP metrics" as "OTLP Metrics": the words of a copy button.
fn title_words(text: &str) -> String {
    const SMALL: [&str; 5] = ["the", "and", "of", "to", "a"];
    text.split(' ')
        .enumerate()
        .map(|(i, w)| {
            if i > 0 && SMALL.contains(&w) {
                w.to_string()
            } else {
                let mut c = w.chars();
                c.next().map(|f| f.to_uppercase().collect::<String>() + c.as_str()).unwrap_or_default()
            }
        })
        .collect::<Vec<_>>()
        .join(" ")
}

fn otlp_bands(x: &Value) -> Vec<crate::KBand> {
    let mut bands = vec![crate::kube::one(crate::kube::notice(
        "Every sender authenticates with an ingest token (Tokens tab) as Authorization: Bearer wmi_ingest_…. Data is tagged with the token's Server and workspace.",
        0,
    ))];
    let rows = endpoints()
        .into_iter()
        .map(|(k, v)| {
            let mut b = t("");
            b.button = format!("Copy the {} Address", title_words(&k)).into();
            b.lead = COPY.into();
            row(vec![t(k).bold(), t(v).mono(), b])
        })
        .collect();
    bands.push(crate::kube::one(crate::kube::table(sec("ig-endpoints", 0, ""), &["Signal", "Address (POST)", ""], &[0.3, 0.42, 0.28], rows)));
    bands.push(own_band(x));
    let mut prom = sec("ig-remote-write", 9, "Prometheus remote_write");
    prom.note = remote_write().into();
    let mut c = act("ig-prom-copy", "Copy the Configuration", false);
    c.lead = COPY.into();
    prom.actions = super::model(vec![c]);
    bands.push(crate::kube::one(prom));
    bands
}

// ---- Tokens ----------------------------------------------------------------------------

fn tokens(x: &Value) -> Vec<Value> {
    arr(&x["tokens"])
}

fn tokens_bands(x: &Value) -> Vec<crate::KBand> {
    let mut bands = vec![crate::kube::one(button_row("ig-token-bar", vec![crate::kube::plus(act("ig-token-new", "New Token", true))]))];
    let list = tokens(x);
    if x["tokens"].is_array() && list.is_empty() {
        bands.push(crate::kube::one(para("ig-tokens-none", "No ingest tokens yet.")));
        return bands;
    }
    let now = super::now();
    let rows = list
        .iter()
        .map(|tk| {
            let by = if s(tk, "managedBy").is_empty() {
                format!("by {}", s(tk, "createdBy"))
            } else {
                format!("managed by {} for a Core add-on", crate::nav::product())
            };
            let name = t(s(tk, "name").into_owned()).bold().sub(format!("{}… · {by}", s(tk, "prefix")));
            let env = s(tk, "environmentId");
            let server = env_name(x, &env).unwrap_or_else(|| if env.is_empty() { "Instance level".to_string() } else { env.to_string() });
            let revoked = !s(tk, "revokedAt").is_empty();
            let expires = s(tk, "expiresAt");
            let expired = super::secs(&expires).is_some_and(|e| e < now);
            let mut state = if revoked {
                t("Revoked").tone(29)
            } else if expired {
                t("Expired").tone(27)
            } else {
                t("Active").tone(26)
            };
            if !expires.is_empty() && !revoked {
                state.sub = format!("Expires {}", ago(&expires)).into();
            }
            let used = s(tk, "lastUsedAt");
            let mut b = t("");
            if !revoked {
                b.button = "Revoke".into();
            }
            row(vec![name, t(strs(&tk["signals"]).join(", ")), t(server), state, t(if used.is_empty() { "Never".to_string() } else { ago(&used) }), b])
        })
        .collect();
    bands.push(crate::kube::one(crate::kube::table(
        sec("ig-tokens", 0, ""),
        &["Name", "Signals", "Server", "State", "Last used", ""],
        &[0.27, 0.16, 0.15, 0.16, 0.14, 0.12],
        rows,
    )));
    bands
}

/// A fixed label's two boxes: its name (with Remove) and its value.
fn pair_fields(n: usize) -> Vec<F> {
    let mut k = F::text("", &format!("Fixed labels: name {n}")).placeholder("name");
    k.inline = true;
    k.button = "Remove".into();
    k.group = "pair-k";
    k.frame = 2;
    let mut v = F::text("", &format!("Fixed labels: value {n}")).placeholder("value");
    v.inline = true;
    v.group = "pair-v";
    v.frame = 2;
    vec![k, v]
}

/// New Ingest Token, as the web's TokenForm; the token is shown once.
fn token_form(x: &Value) -> Form {
    let name = F::text("name", "Name").required();
    let mut signals = F::new("signals", "Signals it may send", FK::Checks(opts(&SIGNALS)));
    signals.picked = vec![true; SIGNALS.len()];
    let server = F::new("environmentId", "Server", FK::Select(env_options(x, "None (instance level, administrators)")))
        .hint("Data is labelled with this Server, so only people who may read it see it.");
    let mut legend = F::new("", "Fixed labels", FK::Note);
    legend.item = 6;
    legend.frame = 1;
    let mut add = F::new("", "", FK::Note);
    add.button = "Add".into();
    add.lead = PLUS;
    add.group = "pair-add";
    add.frame = 3;
    let num = |key: &'static str, label: &str, v: &str| F::new(key, label, FK::Number).value(v).required().half();
    let series = num("seriesLimit", "Series limit (0 for the default)", "0").valid(|t| t.parse::<i64>().is_ok_and(|n| n >= 0), "Enter 0 or more.");
    let bytes = num("bytesPerSecond", "Bytes per second (0 for no limit)", "0").valid(|t| t.parse::<i64>().is_ok_and(|n| n >= 0), "Enter 0 or more.");
    let days = num("expiresInDays", "Expires after (days)", "365").valid(|t| t.parse::<i64>().is_ok_and(|n| (1..=3650).contains(&n)), "Enter 1 to 3650 days.");
    let mut sign = F::new("", "", FK::Note).hint("Creating a token asks you to confirm your sign-in.");
    sign.item = 6;
    let mut f =
        Form::new("ig-token", "New Ingest Token", "POST", "/api/observe/ingest-tokens", vec![name, signals, server, legend, add, series, bytes, days, sign]);
    // The web's Observe dialog: its buttons at the left.
    f.left = true;
    f.submit = "Create the Token".into();
    f.base = json!({ "workspaceId": "" });
    f.ready = |f| f.get("signals").is_some_and(|x| x.picked.iter().any(|p| *p));
    f.press = |f, i, _| match f.fields.get(i).map(|x| x.group) {
        Some("pair-k") if i + 1 < f.fields.len() => {
            f.fields.drain(i..=i + 1);
        }
        Some("pair-add") => {
            let n = f.fields.iter().filter(|x| x.group == "pair-k").count() + 1;
            for (k, x) in pair_fields(n).into_iter().enumerate() {
                f.fields.insert(i + k, x);
            }
        }
        _ => {}
    };
    f.shape = |f, body| {
        let mut labels = Map::new();
        for (j, x) in f.fields.iter().enumerate() {
            if x.group == "pair-k" && !x.value.trim().is_empty() {
                labels.insert(x.value.clone(), json!(f.fields.get(j + 1).map(|v| v.value.clone()).unwrap_or_default()));
            }
        }
        body["fixedLabels"] = Value::Object(labels);
        for k in ["seriesLimit", "bytesPerSecond", "expiresInDays"] {
            if body[k].is_null() {
                body[k] = json!(0);
            }
        }
    };
    f.reveal = Some(Reveal { pointer: "/token", title: "Copy This Token Now", note: "It is shown only once. Senders send it as Authorization: Bearer." });
    f.done = "Token created.".into();
    f.saved = Some(reload);
    f
}

// ---- Scrape jobs -----------------------------------------------------------------------

fn jobs(x: &Value) -> Vec<Value> {
    arr(&x["jobs"])
}

fn jobs_bands(x: &Value) -> Vec<crate::KBand> {
    let mut bands = vec![crate::kube::one(button_row("ig-job-bar", vec![crate::kube::plus(act("ig-job-new", "New Scrape Job", true))]))];
    let list = jobs(x);
    if x["jobs"].is_array() && list.is_empty() {
        bands.push(crate::kube::one(para(
            "ig-jobs-none",
            &format!("No scrape jobs. A job reads Prometheus /metrics endpoints on a schedule, from {} or an agent.", crate::nav::product()),
        )));
        return bands;
    }
    let rows = list
        .iter()
        .map(|j| {
            let name =
                t(s(j, "name").into_owned()).bold().sub(format!("every {} s · {}://…{}", number(&j["intervalSeconds"]), s(j, "scheme"), s(j, "metricsPath")));
            let by = if s(j, "scraper") == "agent" {
                let a = s(j, "agentServer");
                format!("The agent on {}", env_name(x, &a).unwrap_or_else(|| a.into_owned()))
            } else {
                crate::nav::product()
            };
            let (up, down) = (number(&j["targetsUp"]), number(&j["targetsDown"]));
            let targets = if j["enabled"].as_bool() != Some(true) {
                t("Disabled").tone(29)
            } else if down > 0 {
                t(format!("{down} down, {up} up")).tone(28)
            } else if up > 0 {
                t(format!("{up} up")).tone(26)
            } else {
                t("Not scraped yet").tone(29)
            };
            let last = s(j, "lastScrape");
            let mut when = t(if last.is_empty() { "Never".to_string() } else { ago(&last) });
            if !s(j, "lastError").is_empty() {
                when.sub = s(j, "lastError").into_owned().into();
            }
            let mut b = t("");
            b.button = "Targets".into();
            b.button2 = "Edit".into();
            b.plain2 = true;
            let mut d = t("");
            d.button = "Delete".into();
            row(vec![name, t(by), targets, when, b, d])
        })
        .collect();
    bands.push(crate::kube::one(crate::kube::table(
        sec("ig-jobs", 0, ""),
        &["Job", "Scraped by", "Targets", "Last scrape", "", ""],
        &[0.25, 0.18, 0.15, 0.2, 0.14, 0.08],
        rows,
    )));
    bands
}

fn new_job() -> Value {
    json!({
        "name": "", "scraper": "core", "agentServer": "", "targets": [],
        "discovery": { "containers": false, "httpSd": "" },
        "intervalSeconds": 60, "timeoutSeconds": 10, "metricsPath": "/metrics", "scheme": "http",
        "honorLabels": false, "relabel": [], "metricRelabel": [], "basicUser": "", "allowPrivate": false,
        "sampleLimit": 0, "environmentId": "", "enabled": true,
    })
}

fn discovery_label(scraper: &str) -> String {
    format!(
        "Containers labelled prometheus.io/scrape=true on {}",
        if scraper == "agent" { "the agent's Server" } else { "the Server the data is labelled with" }
    )
}

/// New Scrape Job and Edit, as the web's ScrapeForm.
fn scrape_form(job: Option<&Value>, x: &Value) -> Form {
    let j = job.cloned().unwrap_or_else(new_job);
    let num = |v: &Value| v.as_i64().map(|n| n.to_string()).unwrap_or_default();
    let name = F::text("name", "Name").value(&s(&j, "name")).required().half();
    let mut scraper = F::new("scraper", "Scraped by", FK::Select(opts(&[("core", crate::nav::product().as_str()), ("agent", "An agent")]))).half();
    scraper.choose(&s(&j, "scraper"));
    let mut agent = F::new("agentServer", "Agent", FK::Select(env_options(x, "Choose a Server"))).required().half();
    agent.choose(&s(&j, "agentServer"));
    agent.group = "agent";
    let mut env = F::new("environmentId", "Label data with Server", FK::Select(env_options(x, "None (instance level)"))).half();
    env.choose(&s(&j, "environmentId"));
    let mut scheme = F::new("scheme", "Scheme", FK::Select(opts(&[("http", "http"), ("https", "https")]))).half();
    scheme.choose(&s(&j, "scheme"));
    let path = F::text("metricsPath", "Metrics path").value(&s(&j, "metricsPath")).half();
    let interval = F::new("intervalSeconds", "Interval (seconds)", FK::Number)
        .value(&num(&j["intervalSeconds"]))
        .valid(|t| t.parse::<i64>().is_ok_and(|n| n >= 5), "Enter 5 or more.")
        .half();
    let timeout = F::new("timeoutSeconds", "Timeout (seconds)", FK::Number)
        .value(&num(&j["timeoutSeconds"]))
        .valid(|t| t.parse::<i64>().is_ok_and(|n| n >= 1), "Enter 1 or more.")
        .half();
    let sample = F::new("sampleLimit", "Sample limit (0 for none)", FK::Number)
        .value(&num(&j["sampleLimit"]))
        .valid(|t| t.parse::<i64>().is_ok_and(|n| n >= 0), "Enter 0 or more.")
        .half();
    let mut targets = F::new("targets", "Targets (host:port, one per line)", FK::Lines).value(&strs(&j["targets"]).join("\n"));
    targets.rows = 4;
    let mut legend = F::new("", "Discovery", FK::Note);
    legend.item = 6;
    legend.frame = 1;
    let mut containers = F::new("discovery.containers", &discovery_label(&s(&j, "scraper")), FK::Check);
    containers.on = j["discovery"]["containers"].as_bool() == Some(true);
    containers.group = "containers";
    containers.frame = 2;
    // A Server's containers only where the edition runs them, or a job
    // that already discovers them.
    containers.hidden = !containers.on && !crate::nav::serves_module("containers");
    let mut sd = F::text("discovery.httpSd", "HTTP service discovery address").value(&s(&j["discovery"], "httpSd"));
    sd.frame = 3;
    let basic = F::text("basicUser", "Basic auth user").value(&s(&j, "basicUser")).half();
    let has_password = j["auth"]["basicPassword"].as_bool() == Some(true);
    let has_bearer = j["auth"]["bearerToken"].as_bool() == Some(true);
    let mut password = F::new("", if has_password { "Basic auth password: stored" } else { "Basic auth password" }, FK::Secret)
        .placeholder(if has_password { "Leave empty to keep" } else { "" })
        .half();
    password.group = "password";
    let mut bearer = F::new("", if has_bearer { "Bearer token: stored" } else { "Bearer token" }, FK::Secret)
        .placeholder(if has_bearer { "Leave empty to keep" } else { "" })
        .half();
    bearer.group = "bearer";
    let mut fields = vec![name, scraper, agent, env, scheme, path, interval, timeout, sample, targets, legend, containers, sd, basic, password, bearer];
    if has_password || has_bearer {
        let mut rm = F::new("", "", FK::Note);
        let mut words = vec![];
        if has_password {
            words.push("Remove the Stored Password");
        }
        if has_bearer {
            words.push("Remove the Stored Token");
        }
        rm.button = words[0].into();
        rm.button2 = words.get(1).map(|w| w.to_string()).unwrap_or_default();
        rm.group = "remove-stored";
        fields.push(rm);
    }
    let mut honor = F::new("honorLabels", "Honor labels from the target", FK::Check);
    honor.on = j["honorLabels"].as_bool() == Some(true);
    let private_words = format!("Allow private network addresses (needed for targets on your own network when {} scrapes)", crate::nav::product());
    let mut private = F::new("allowPrivate", &private_words, FK::Check);
    private.on = j["allowPrivate"].as_bool() == Some(true);
    let mut enabled = F::new("enabled", "Enabled", FK::Check);
    enabled.on = j["enabled"].as_bool() != Some(false);
    let rl = if j["relabel"].is_null() { json!([]) } else { j["relabel"].clone() };
    let mut relabel = F::new("", "Relabel rules (Prometheus relabel_configs as JSON)", FK::Multi)
        .value(&serde_json::to_string_pretty(&rl).unwrap_or_else(|_| "[]".into()))
        .valid(|t| t.trim().is_empty() || serde_json::from_str::<Value>(t).is_ok(), "Relabel rules are not valid JSON.");
    relabel.mono = true;
    relabel.rows = 4;
    relabel.group = "relabel";
    fields.extend([honor, private, enabled, relabel]);
    let (method, path, title) = match job {
        Some(jb) => ("PUT", format!("/api/observe/scrape-jobs/{}", crate::search::encode(&s(jb, "id"))), format!("Edit {}", s(jb, "name"))),
        None => ("POST", "/api/observe/scrape-jobs".to_string(), "New Scrape Job".to_string()),
    };
    let mut f = Form::new("ig-job", &title, method, path, fields);
    // The web's Observe dialog: its buttons at the left.
    f.left = true;
    f.wide = true;
    f.submit = if job.is_some() { "Save" } else { "Create the Job" }.into();
    f.base = j;
    f.data = json!({ "password": has_password, "bearer": has_bearer });
    f.adjust = |f| {
        let agent = f.get("scraper").is_some_and(|x| x.choice() == "agent");
        let label = discovery_label(if agent { "agent" } else { "core" });
        let (password, bearer) = (f.data["password"].as_bool() == Some(true), f.data["bearer"].as_bool() == Some(true));
        for x in f.fields.iter_mut() {
            match x.group {
                "agent" => x.hidden = !agent,
                "containers" => x.label = label.clone(),
                // Typed (or marked for removal), the label no longer says stored.
                "password" => x.label = if password && x.value.is_empty() { "Basic auth password: stored" } else { "Basic auth password" }.into(),
                "bearer" => x.label = if bearer && x.value.is_empty() { "Bearer token: stored" } else { "Bearer token" }.into(),
                _ => {}
            }
        }
    };
    f.press = |f, i, which| {
        let Some(b) = f.fields.get(i).filter(|x| x.group == "remove-stored") else { return };
        let words = if which == 0 { b.button.clone() } else { b.button2.clone() };
        let group = if words.contains("Password") { "password" } else { "bearer" };
        // The web's "-": Core removes the stored value.
        if let Some(x) = f.fields.iter_mut().find(|x| x.group == group) {
            x.value = "-".into();
        }
    };
    f.shape = |f, body| {
        let text = |g: &str| f.fields.iter().find(|x| x.group == g).map(|x| x.value.clone()).unwrap_or_default();
        let rl = text("relabel");
        body["relabel"] = if rl.trim().is_empty() { json!([]) } else { serde_json::from_str(&rl).unwrap_or(json!([])) };
        body["basicPassword"] = json!(text("password"));
        body["bearerToken"] = json!(text("bearer"));
        body["targets"] = json!(strs(&body["targets"]).iter().flat_map(|l| split_list(l)).collect::<Vec<_>>());
        for k in ["intervalSeconds", "timeoutSeconds", "sampleLimit"] {
            if body[k].is_null() {
                body[k] = json!(0);
            }
        }
    };
    f.done = "Scrape job saved.".into();
    f.saved = Some(reload);
    f
}

/// A job's targets, as the web's Targets dialog.
fn targets_form(name: &str, list: &[Value]) -> Form {
    let mut table = F::new("", "", FK::Note);
    table.table_head = ["Target", "State", "Samples", "Duration", "Scraped"].map(String::from).to_vec();
    table.table = list
        .iter()
        .map(|t| {
            vec![
                s(t, "target").into_owned(),
                if t["up"].as_bool() == Some(true) { "Up" } else { "Down" }.to_string(),
                number(&t["samples"]).to_string(),
                format!("{:.0} ms", t["durationSeconds"].as_f64().unwrap_or(0.0) * 1000.0),
                ago(&s(t, "at")),
            ]
        })
        .collect();
    table.table_tones = list.iter().map(|t| if t["up"].as_bool() == Some(true) { 1 } else { 3 }).collect();
    table.table_notes = list.iter().map(|t| s(t, "error").into_owned()).collect();
    table.badge_col = 1;
    let mut fields = vec![table];
    if list.is_empty() {
        let mut n = F::new("", "", FK::Note).hint("No targets yet.");
        n.item = 6;
        fields.push(n);
    }
    let mut f = Form::new("ig-targets", &format!("Targets of {name}"), "GET", String::new(), fields);
    f.wide = true;
    f.submit = String::new();
    f.cancel = "Close".into();
    f
}

// ---- Profiles --------------------------------------------------------------------------

/// The web's stateTone, as a Status tone (its tests in its order).
fn state_tone(st: &str) -> i32 {
    let l = st.to_lowercase();
    if l.contains("running") || l.contains("healthy") || l.contains("ok") {
        1
    } else if l.contains("unhealthy") || l.contains("failed") || l.contains("error") {
        3
    } else if st.is_empty() {
        9
    } else {
        4
    }
}

fn state_word(st: &str) -> String {
    let mut c = st.chars();
    c.next().map(|f| f.to_uppercase().collect::<String>() + c.as_str()).unwrap_or_else(|| "Unknown".into())
}

fn profiles_bands(x: &Value) -> Vec<crate::KBand> {
    let st = &x["profiles"];
    let mut bands = vec![];
    if st.is_object() {
        let store = &st["store"];
        let installed = store["installed"].as_bool() == Some(true);
        let store_fact = if installed {
            let server = if s(store, "server").is_empty() { "Core".to_string() } else { s(store, "server").into_owned() };
            fact("Store", format!("Pyroscope on {server}: {}", state_word(&s(store, "state"))), state_tone(&s(store, "state")), false)
        } else {
            fact("Store", "Not installed", 2, false)
        };
        let gateways = arr(&st["gateways"]);
        let gw = if gateways.is_empty() {
            fact("Alloy Gateways", "None installed. The Gateway scrapes Core's own profiles and the Profile Targets below.", 0, false)
        } else {
            let all = gateways.iter().all(|g| g["profiles"].as_bool() == Some(true));
            let words = gateways
                .iter()
                .map(|g| {
                    format!(
                        "{} on {}: {}",
                        s(g, "name"),
                        s(g, "server"),
                        if g["profiles"].as_bool() == Some(true) { "Collecting profiles" } else { "Not collecting profiles" }
                    )
                })
                .collect::<Vec<_>>()
                .join("; ");
            fact("Alloy Gateways", words, if all { 1 } else { 2 }, false)
        };
        let mut k = facts("ig-pf-status", "Status", vec![store_fact, gw], 2, 420.0);
        k.meta = "The store, the collectors that send profiles, and the Profilers".into();
        if !installed {
            k.actions = super::model(vec![act("ig-pyroscope", "Install the Pyroscope Add-on", false)]);
        }
        let mut parts = vec![k];
        let stale: Vec<String> = gateways.iter().filter(|g| g["profiles"].as_bool() != Some(true)).map(|g| s(g, "name").into_owned()).collect();
        if !stale.is_empty() {
            parts.push(crate::kube::notice(&format!("Reinstall the Alloy Gateway to collect Core's profiles ({}).", stale.join(", ")), 0));
        }
        let profilers = arr(&st["profilers"]);
        let rows = profilers
            .iter()
            .map(|p| {
                row(vec![
                    t(s(p, "server").into_owned()).bold(),
                    t(s(p, "name").into_owned()),
                    t(state_word(&s(p, "status"))).tone(match state_tone(&s(p, "status")) {
                        1 => 26,
                        2 => 27,
                        3 => 28,
                        _ => 29,
                    }),
                ])
            })
            .collect();
        let mut table = crate::kube::table(sec("ig-profilers", 0, "Profilers"), &["Server", "Add-on", "State"], &[0.35, 0.35, 0.3], rows);
        if profilers.is_empty() {
            table.note = "No Server has a Profiler. Profile This Server on a Server's Observe tab installs one, for whole-host CPU profiles.".into();
        }
        parts.push(table);
        bands.push(crate::kube::joined(parts));
    }
    let list = arr(&x["targets"]);
    let rows: Vec<crate::KRow> = list
        .iter()
        .map(|p| {
            let mut detail = format!("Changed {}", ago(&s(p, "updatedAt")));
            if !s(p, "createdBy").is_empty() {
                detail.push_str(&format!(" · added by {}", s(p, "createdBy")));
            }
            let env = s(p, "environmentId");
            let server = if !s(p, "server").is_empty() { s(p, "server").into_owned() } else { env_name(x, &env).unwrap_or_else(|| env.to_string()) };
            let server = if server.is_empty() { t("None (administrators only)").tone(23) } else { t(server) };
            let enabled = if p["enabled"].as_bool() == Some(true) { t("Enabled").tone(26) } else { t("Disabled").tone(29) };
            let mut b = t("");
            b.button = "Edit".into();
            b.button2 = "Delete".into();
            b.plain2 = true;
            row(vec![t(s(p, "service").into_owned()).bold().sub(detail), t(s(p, "url").into_owned()).mono(), server, enabled, b])
        })
        .collect();
    let none = rows.is_empty();
    let mut k =
        crate::kube::table(sec("ig-pf-targets", 0, "Profile Targets"), &["Service", "URL", "Server", "Enabled", ""], &[0.24, 0.28, 0.18, 0.12, 0.18], rows);
    k.meta = "Go applications serving /debug/pprof that the Alloy Gateway scrapes every 15 s".into();
    k.actions = super::model(vec![crate::kube::plus(act("ig-pf-new", "New Profile Target", true))]);
    if none {
        bands.push(crate::kube::joined(vec![
            k,
            empty(
                "ig-pf-none",
                "No Profile Targets",
                "Add a Go application's address (http://host:port) to have the Alloy Gateway scrape its CPU, memory, goroutine, mutex and block profiles.",
            ),
        ]));
    } else {
        bands.push(crate::kube::one(k));
    }
    bands
}

fn url_ok(t: &str) -> bool {
    let l = t.trim().to_lowercase();
    let rest = l.strip_prefix("http://").or_else(|| l.strip_prefix("https://"));
    rest.and_then(|r| r.chars().next()).is_some_and(|c| c != '/' && !c.is_whitespace())
}

/// New Profile Target and Edit, as the web's TargetForm.
fn target_form(p: Option<&Value>, x: &Value) -> Form {
    let service = F::text("service", "Service name")
        .value(&p.map(|p| s(p, "service").into_owned()).unwrap_or_default())
        .required()
        .hint("Profiles are labelled service_name with it.");
    let url = F::text("url", "URL")
        .value(&p.map(|p| s(p, "url").into_owned()).unwrap_or_default())
        .placeholder("http://api:6060")
        .required()
        .hint("http(s)://host:port, with a path prefix if /debug/pprof is not at the root. The Alloy Gateway must reach it.")
        .valid(url_ok, "The URL must start with http:// or https:// and name a host, such as http://api:6060.");
    let mut env = F::new("environmentId", "Server", FK::Select(env_options(x, "None (administrators only)")))
        .hint("Labels the profiles with the Server, so people who may read it see them. Without one only administrators do.");
    env.choose(&p.map(|p| s(p, "environmentId").into_owned()).unwrap_or_default());
    let mut enabled = F::new("enabled", "Enabled", FK::Check);
    enabled.on = p.is_none_or(|p| p["enabled"].as_bool() == Some(true));
    let (method, path, title) = match p {
        Some(p) => ("PUT", format!("/api/observe/profiles/targets/{}", crate::search::encode(&s(p, "id"))), format!("Edit {}", s(p, "service"))),
        None => ("POST", "/api/observe/profiles/targets".to_string(), "New Profile Target".to_string()),
    };
    let mut f = Form::new("ig-pf-target", &title, method, path, vec![service, url, env, enabled]);
    // The web's Observe dialog: its buttons at the left.
    f.left = true;
    f.submit = if p.is_some() { "Save" } else { "Add the Target" }.into();
    if let Some(p) = p {
        f.base = json!({ "version": p["version"] });
    }
    f.shape = |_, body| {
        for k in ["service", "url"] {
            let v = s(body, k).trim().to_string();
            body[k] = json!(v);
        }
    };
    f.done = "Profile Target saved.".into();
    f.saved = Some(reload);
    f
}

// ---- Stats -----------------------------------------------------------------------------

fn stats_bands(x: &Value) -> Vec<crate::KBand> {
    let mut bands = vec![crate::kube::one(button_row("ig-stats-bar", vec![act("ig-refresh", "@refresh", false)]))];
    let st = &x["stats"];
    if !st.is_object() {
        return bands;
    }
    let c = &st["counters"];
    let n = |k: &str| if c[k].is_null() { "Unknown".to_string() } else { thousands(number(&c[k])) };
    let stat = |label: &str, value: String, detail: String| crate::Stat { label: label.into(), value: value.into(), detail: detail.into(), tone: 0 };
    let mut strip = sec("ig-strip", 6, "");
    strip.stats = super::model(vec![
        stat("Samples written", n("samplesWritten"), format!("{} dropped", n("samplesDropped"))),
        stat("Series created", n("seriesCreated"), format!("{} refused by limits", n("seriesRefused"))),
        stat("Log lines", n("linesWritten"), String::new()),
        stat("Spans", n("spansWritten"), String::new()),
        stat("Flush errors", n("flushErrors"), if c["lastFlushMs"].is_null() { String::new() } else { format!("last flush {} ms", number(&c["lastFlushMs"])) }),
        stat("Live tails", n("liveTails"), String::new()),
    ]);
    bands.push(crate::kube::one(strip));
    if number(&c["flushErrors"]) > 0 {
        let mut w = sec("ig-flush", 15, "");
        w.note = "Some writes failed to flush; see Service logs.".into();
        w.note_tone = 2;
        bands.push(crate::kube::one(w));
    }
    let rows = arr(&st["bySource"])
        .iter()
        .map(|b| {
            let src = s(b, "source");
            row(vec![t(if src.is_empty() { "Unlabelled".to_string() } else { src.into_owned() }).bold(), t(thousands(number(&b["series"]))).tone(21)])
        })
        .collect();
    bands.push(crate::kube::one(crate::kube::table(sec("ig-sources", 0, "Active Series by Source"), &["Source", "Series"], &[0.7, 0.3], rows)));
    bands
}

// ---- The page --------------------------------------------------------------------------

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (agents, x) = data(p);
    // The index counts the tabs shown, which the edition may make fewer.
    let shown = tabs();
    let tab = p.tab.clamp(0, shown.len() as i32 - 1);
    TAB.with(|t| t.set(tab));
    st.set_list_crumbs(crate::kube::strings(&["Observe".into(), "Ingestion".into()]));
    st.set_list_tabs(crate::kube::strings(&shown.iter().map(|t| t.to_string()).collect::<Vec<_>>()));
    st.set_list_tab_counts(crate::kube::strings(&vec![String::new(); shown.len()]));
    st.set_list_tab(tab);
    st.set_list_title(INGESTION.title.into());
    let bands = match shown.get(tab as usize).copied().unwrap_or("Stats") {
        "Agents" => agents_bands(&agents),
        "Collectors" => collectors_bands(&x),
        "OTLP and Remote Write" => otlp_bands(&x),
        "Tokens" => tokens_bands(&x),
        "Scrape Jobs" => jobs_bands(&x),
        "Profiles" => profiles_bands(&x),
        _ => stats_bands(&x),
    };
    crate::panels::show(st, "ingestion", &description(), vec![], bands);
}

/// The page has no header buttons: the web's are on its tabs.
pub fn header(_app: &crate::App, _id: &str) -> bool {
    false
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some((agents, x)) = page_data(app) else { return };
    let r = row.max(0) as usize;
    match (sid, id) {
        ("ig-agents", "cell-button") => {
            if let Some(a) = agents.get(r) {
                app.open_form(agent_form(a));
            }
        }
        (_, "ig-config") => {
            let Some(c) = sid.strip_prefix("ig-col-").and_then(|i| i.parse::<usize>().ok()).and_then(|i| collectors(&x).get(i).cloned()) else { return };
            NOTE.with(|n| *n.borrow_mut() = s(&c, "name").into_owned());
            super::vulnerabilities::call(app, "GET", format!("/api/observe/collectors/{}/config", crate::search::encode(&s(&c, "id"))), None, |app, v| {
                app.open_form(config_form(&NOTE.with(|n| n.borrow().clone()), v));
            });
        }
        (_, "ig-own-copy") => {
            let text = own_out(&x).map(|o| s(&o, "config").into_owned()).unwrap_or_default();
            app.summary(if copy_text(&text) { "Configuration copied." } else { "Could not copy the configuration." });
        }
        ("ig-own", "toggle") => change(app, row, Change::Tick),
        ("ig-endpoints", "cell-button") => {
            if let Some((k, v)) = endpoints().get(r) {
                app.summary(if copy_text(v) { format!("The {k} address is copied.") } else { "Could not copy the address.".to_string() });
            }
        }
        (_, "ig-prom-copy") => app.summary(if copy_text(&remote_write()) { "Configuration copied." } else { "Could not copy the configuration." }),
        (_, "ig-token-new") => app.open_form(token_form(&x)),
        // Revoking a token takes a credential away: the browser asks and does it.
        ("ig-tokens", "cell-button") => app.open_browser(INGESTION.web),
        (_, "ig-job-new") => app.open_form(scrape_form(None, &x)),
        ("ig-jobs", "cell-button") if item == 4 => {
            let Some(j) = jobs(&x).get(r).cloned() else { return };
            NOTE.with(|n| *n.borrow_mut() = s(&j, "name").into_owned());
            super::vulnerabilities::call(app, "GET", format!("/api/observe/scrape-jobs/{}/targets", crate::search::encode(&s(&j, "id"))), None, |app, v| {
                app.open_form(targets_form(&NOTE.with(|n| n.borrow().clone()), &arr(v)));
            });
        }
        ("ig-jobs", "cell-button2") => {
            if let Some(j) = jobs(&x).get(r) {
                app.open_form(scrape_form(Some(j), &x));
            }
        }
        // Deleting a job is permanent: the browser asks and does it.
        ("ig-jobs", "cell-button") => app.open_browser(INGESTION.web),
        (_, "ig-pyroscope") => {
            if let Some(i) = super::catalog::index_of("marketplace") {
                app.choose_catalog(i as i32);
            }
        }
        (_, "ig-pf-new") => app.open_form(target_form(None, &x)),
        ("ig-pf-targets", "cell-button") => {
            if let Some(p) = arr(&x["targets"]).get(r) {
                app.open_form(target_form(Some(p), &x));
            }
        }
        // Deleting a Profile Target is permanent: the browser asks and does it.
        ("ig-pf-targets", "cell-button2") => app.open_browser(INGESTION.web),
        (_, "ig-refresh") => reload(app),
        _ => {}
    }
}

enum Change {
    Tick,
    Pick(usize),
}

/// A choice of Your Own Collector changed: keep it and ask Core again.
fn change(app: &crate::App, row: i32, how: Change) {
    // The words come first.
    let Some(i) = (row.max(0) as usize).checked_sub(1) else { return };
    let mut d = own();
    let fields = own_fields();
    let changed = match how {
        Change::Tick => draft::ticked(&fields, &mut d, i),
        Change::Pick(p) => draft::picked(&fields, &mut d, i, p),
    };
    if changed {
        OWN.with(|o| *o.borrow_mut() = d);
        render_own(app);
    }
}

pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    if sid == "ig-own" {
        change(app, id.trim_start_matches("row-").parse().unwrap_or(-1), Change::Pick(i.max(0) as usize));
    }
}

/// The page has no text boxes of its own; its forms are dialogs.
pub fn edit(_app: &crate::App, _sid: &str, _row: i32, _text: &str) {}

pub fn demo_form(id: &str) -> Option<Form> {
    let d = demo_data();
    let x = demo_extra();
    let agents = arr(&d["/observe/agent-logs"]);
    match id {
        "agent" => agents.get(1).map(agent_form),
        "config" => Some(config_form("Alloy Gateway", &d["/observe/collectors/col1/config"])),
        "token" => Some(token_form(&x)),
        "new-job" => Some(scrape_form(None, &x)),
        "job" => jobs(&x).get(1).map(|j| scrape_form(Some(j), &x)),
        "targets" => Some(targets_form("node-exporters", &arr(&d["/observe/scrape-jobs/sj1/targets"]))),
        "new-target" => Some(target_form(None, &x)),
        "target" => arr(&x["targets"]).first().map(|p| target_form(Some(p), &x)),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static INGESTION: Spec = Spec {
    slug: "ingestion",
    crumb: "Observe › Ingestion",
    title: "Ingestion",
    description: "How metrics, logs, traces and profiles reach WeManageIt",
    tab_names: &[],
    // The tab reads the agents; the rest come whole with the page (extra).
    tabs: &[Tab {
        path: "/api/observe/agent-logs",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Server", 200.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No Servers with agents.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/observe/agent-logs"]]),
    }],
    web: "/#Ingestion",
    live: "api:/observe/ingest-tokens",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn an_agent_form_sends_what_the_web_sends() {
        let mut f = demo_form("agent").expect("agent");
        assert_eq!(f.method, "PUT");
        assert_eq!(f.path, "/api/observe/agent-logs/e2");
        let b = f.body();
        assert_eq!(b["mode"], "all");
        assert_eq!(b["metricsIntervalSeconds"], 30);
        assert_eq!(b["redact"], false);
        assert_eq!(b["version"], 4);
        assert_eq!(b["allowPaths"], json!(["/var/log"]));
        // The sources as read: keys never set stay out.
        assert_eq!(b["sources"][0], json!({ "kind": "containers", "labels": ["com.example.team=media"] }));
        assert_eq!(b["sources"][1], json!({ "kind": "journald", "units": ["sshd.service", "docker.service"], "mode": "errors" }));
        assert_eq!(b["sources"][2]["multilineStart"], "^\\d{4}-");
        // Add a Source adds a file source, as the web's; Remove Source takes the first away.
        let add = f.fields.iter().position(|x| x.group == "src-add").expect("add");
        (f.press)(&mut f, add, 0);
        (f.adjust)(&mut f);
        let rm = f.fields.iter().position(|x| x.group == "src-remove").expect("remove");
        (f.press)(&mut f, rm, 0);
        (f.adjust)(&mut f);
        let b = f.body();
        let sources = arr(&b["sources"]);
        assert_eq!(sources.len(), 3);
        assert_eq!(sources[0]["kind"], "journald");
        assert_eq!(sources[2], json!({ "kind": "file", "paths": [] }));
    }

    #[test]
    fn a_new_token_sends_what_the_web_sends() {
        let mut f = demo_form("token").expect("token");
        f.field("name").expect("name").value = "laptop".into();
        let add = f.fields.iter().position(|x| x.group == "pair-add").expect("add");
        (f.press)(&mut f, add, 0);
        f.fields[add].value = "team".into();
        f.fields[add + 1].value = "media".into();
        let b = f.body();
        assert_eq!(f.path, "/api/observe/ingest-tokens");
        assert_eq!(b["name"], "laptop");
        assert_eq!(b["signals"], json!(["metrics", "logs", "traces"]));
        assert_eq!(b["environmentId"], "");
        assert_eq!(b["workspaceId"], "");
        assert_eq!(b["fixedLabels"], json!({ "team": "media" }));
        assert_eq!(b["seriesLimit"], 0);
        assert_eq!(b["bytesPerSecond"], 0);
        assert_eq!(b["expiresInDays"], 365);
        assert!(f.reveal.is_some());
    }

    #[test]
    fn a_scrape_job_sends_what_the_web_sends() {
        let f = demo_form("job").expect("job");
        assert_eq!(f.method, "PUT");
        assert_eq!(f.path, "/api/observe/scrape-jobs/sj2");
        let b = f.body();
        assert_eq!(b["scraper"], "agent");
        assert_eq!(b["agentServer"], "e2");
        assert_eq!(b["discovery"]["containers"], true);
        assert_eq!(b["relabel"][0]["target_label"], "container");
        // A stored password is kept: empty is sent.
        assert_eq!(b["basicPassword"], "");
        assert_eq!(b["bearerToken"], "");
        assert_eq!(b["version"], 2);
        let n = demo_form("new-job").expect("new");
        let b = n.body();
        assert_eq!(n.method, "POST");
        assert_eq!(b["intervalSeconds"], 60);
        assert_eq!(b["targets"], json!([]));
        assert_eq!(b["relabel"], json!([]));
        let t = demo_form("target").expect("target");
        let b = t.body();
        assert_eq!(b, json!({ "service": "orders-api", "url": "http://orders-api:6060", "environmentId": "e2", "enabled": true, "version": 2 }));
    }
}
