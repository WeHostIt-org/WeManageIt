//! Telemetry Storage (Observe, administrators), as the web's page: how much
//! each signal holds, the thresholds past which Postgres is not the right
//! store (with the recommendation), the engine per signal, the storage
//! add-ons, and retention. Switching a signal's store (an installed add-on
//! or an external address, optionally copying the data) and saving
//! retention are native. An engine's bearer token is write-only: the
//! dialog only says whether one is stored.
//!
//! The page reads /observe/settings; /observe/storage comes with it, each
//! threshold's measured amount renamed to `measured` before the secret
//! filter (which drops any field called `value`).

use std::cell::{Cell, RefCell};
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, demo_data};
use super::draft::{self, field, Kind as DK};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::muted;
use crate::kube::{act, row, sec, t, Cx};
use crate::TableCell;

const SIGNALS: [&str; 3] = ["metrics", "logs", "traces"];

thread_local! {
    /// The retention being changed (Null: as read).
    static DRAFT: RefCell<Value> = const { RefCell::new(Value::Null) };
    /// Saved since the last change, as the web's Saved beside the button.
    static SAVED: Cell<bool> = const { Cell::new(false) };
}

/// The storage answer, each threshold's `value` kept as `measured`, then
/// without secrets.
fn storage(mut v: Value) -> Value {
    if let Some(list) = v.get_mut("thresholds").and_then(Value::as_array_mut) {
        for t in list.iter_mut() {
            if let Some(o) = t.as_object_mut() {
                if let Some(x) = o.remove("value") {
                    o.insert("measured".into(), x);
                }
            }
        }
    }
    super::catalog::scrub(&mut v);
    v
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    match client.call("GET", "/api/observe/storage", &[], None).await {
        Ok(v) => json!({ "storage": storage(v) }),
        Err(e) => json!({ "error": crate::pages::explain(&e) }),
    }
}

pub fn demo_extra() -> Value {
    json!({ "storage": storage(demo_data()["/observe/storage"].clone()) })
}

/// The web's engines per signal: (kind, name).
fn engines(signal: &str) -> Vec<(&'static str, &'static str)> {
    match signal {
        "metrics" => vec![("postgres", "Postgres (built in)"), ("victoriametrics", "VictoriaMetrics")],
        "logs" => vec![("postgres", "Postgres (built in)"), ("victorialogs", "VictoriaLogs")],
        "traces" => vec![("postgres", "Postgres (built in)"), ("jaeger", "Jaeger v2"), ("victoriatraces", "VictoriaTraces (experimental)")],
        _ => vec![],
    }
}

fn engine_name(signal: &str, kind: &str) -> String {
    engines(signal).iter().find(|(k, _)| *k == kind).map(|(_, n)| n.to_string()).unwrap_or_else(|| kind.to_string())
}

fn migration_words(m: &str) -> String {
    match m {
        "copying" => "Copying data".into(),
        "verified" => "Copy verified".into(),
        "done" => "Migrated".into(),
        other => other.to_string(),
    }
}

/// A number as the web's toLocaleString: thousands separated, at most
/// `digits` decimals without trailing zeros.
fn num(v: &Value, digits: usize) -> String {
    let Some(f) = v.as_f64() else { return "NaN".into() };
    let text = format!("{:.*}", digits, f.abs());
    let (int, frac) = match text.split_once('.') {
        Some((a, b)) => (a.to_string(), b.trim_end_matches('0').to_string()),
        None => (text.clone(), String::new()),
    };
    let mut out = String::new();
    for (i, c) in int.chars().enumerate() {
        if i > 0 && (int.len() - i) % 3 == 0 {
            out.push(',');
        }
        out.push(c);
    }
    if !frac.is_empty() {
        out = format!("{out}.{frac}");
    }
    if f < 0.0 && out.chars().any(|c| c.is_ascii_digit() && c != '0') {
        out = format!("-{out}");
    }
    out
}

/// The web's bytes(n ?? -1).
fn size(v: &Value) -> String {
    super::storage::bytes(v.as_f64().map(|f| f as i64).unwrap_or(-1))
}

fn title(sig: &str) -> String {
    let mut c = sig.chars();
    c.next().map(|f| f.to_uppercase().chain(c).collect()).unwrap_or_default()
}

// ---- The page ---------------------------------------------------------------------------

fn usage(st: &Value) -> crate::KSec {
    let u = &st["usage"];
    let stat = |label: &str, value: String, detail: String| crate::Stat { label: label.into(), value: value.into(), detail: detail.into(), tone: 0 };
    let mut k = sec("ts-usage", 6, "");
    k.stats = super::model(vec![
        stat("Active series", num(&u["activeSeries"], 3), "seen in the last hour".into()),
        stat("Metric storage", size(&u["bytes"]["metrics"]), String::new()),
        stat("Log streams", num(&u["logStreams"], 3), size(&u["bytes"]["logs"])),
        stat("Trace storage", size(&u["bytes"]["traces"]), String::new()),
    ]);
    k
}

fn thresholds(st: &Value) -> crate::KSec {
    let rows = arr(&st["thresholds"])
        .iter()
        .map(|x| {
            let mut state = if x["exceeded"].as_bool() == Some(true) { t("Above").tone(27) } else { t("Within").tone(26) };
            if !s(x, "recommendation").is_empty() {
                state = state.sub(s(x, "recommendation").into_owned());
            }
            row(vec![
                t(s(x, "measure").into_owned()).bold(),
                t(s(x, "signal").into_owned()),
                t(num(&x["measured"], 2)).tone(21),
                t(num(&x["limit"], 3)).tone(21),
                state,
            ])
        })
        .collect();
    let mut k = crate::kube::table(
        sec("ts-thresholds", 0, "Thresholds"),
        &["Measure", "Signal", "Now", "Comfortable up to", "State"],
        &[0.27, 0.11, 0.12, 0.16, 0.34],
        rows,
    );
    k.meta = "Past these, an engine serves better than Postgres".into();
    k
}

fn where_words(st: &Value, b: &Value) -> String {
    let kind = s(b, "kind");
    if kind.is_empty() || kind == "postgres" {
        return format!("{}'s database", crate::nav::product());
    }
    let addon = s(b, "addon");
    if !addon.is_empty() {
        let name = arr(&st["addons"]).iter().find(|a| s(a, "id") == addon).map(|a| s(a, "name").into_owned()).unwrap_or_else(|| addon.to_string());
        return format!("Add-on {name}");
    }
    let url = s(b, "url");
    if url.is_empty() {
        "Unknown".into()
    } else {
        url.into_owned()
    }
}

fn backend(st: &Value, sig: &str) -> Value {
    let b = &st["backends"][sig];
    if b.is_object() {
        b.clone()
    } else {
        json!({ "kind": "postgres" })
    }
}

/// Whether the edition serves storage engines (the web's withEngines):
/// they are Core add-ons or addresses only full WeManageIt switches to. A
/// standalone app keeps every signal in Postgres and can only move a
/// store back there.
fn engines_served() -> bool {
    crate::nav::serves_module("addons")
}

fn engines_panel(st: &Value) -> crate::KSec {
    let rows = SIGNALS
        .iter()
        .map(|sig| {
            let b = backend(st, sig);
            let mut engine = t(engine_name(sig, &s(&b, "kind")));
            if b["experimental"].as_bool() == Some(true) {
                engine = engine.sub("Experimental");
            }
            let m = s(&b, "migration");
            let mut migration = if m.is_empty() { t("None") } else { t(migration_words(&m)).tone(if m == "done" { 26 } else { 27 }) };
            let progress = s(&st["migrationProgress"], sig);
            if !progress.is_empty() {
                migration = migration.sub(progress.into_owned());
            }
            let mut change = t("");
            // Without engines a store can only move back to Postgres.
            if engines_served() || s(&b, "kind") != "postgres" {
                change.button = "Change".into();
            }
            row(vec![t(title(sig)).bold(), engine, t(where_words(st, &b)), migration, change])
        })
        .collect();
    let mut k = crate::kube::table(sec("ts-engines", 0, "Engines"), &["Signal", "Engine", "Where", "Migration", ""], &[0.14, 0.22, 0.28, 0.24, 0.12], rows);
    k.meta = "The store per signal".into();
    k
}

fn addons_panel(st: &Value) -> crate::KSec {
    let addons = arr(&st["addons"]);
    if addons.is_empty() {
        let mut k = sec("ts-addons", 7, "Installed Add-Ons");
        draft::push_across(
            &mut k,
            muted("No storage add-ons are installed. Install VictoriaMetrics, VictoriaLogs or Jaeger as Core add-ons, or use an external address."),
        );
        k.cols = 3;
        return k;
    }
    let rows = addons
        .iter()
        .map(|a| {
            let installed = a["installed"].as_bool() == Some(true);
            let in_use = a["inUse"].as_bool() == Some(true);
            let state = s(a, "state");
            let tone = if state == "running" {
                26
            } else if installed {
                27
            } else {
                29
            };
            let word = if !state.is_empty() {
                state.into_owned()
            } else if installed {
                "Installed".into()
            } else {
                "Not installed".into()
            };
            let mut st_cell = t(word).tone(tone);
            if in_use {
                st_cell = st_cell.sub("In use");
            }
            let mut b = t("");
            if !in_use && installed {
                b.button = format!("Use as {} Store", s(a, "signal")).into();
            }
            row(vec![t(s(a, "name").into_owned()).bold(), t(s(a, "signal").into_owned()), st_cell, t(s(a, "server").into_owned()), b])
        })
        .collect();
    crate::kube::table(sec("ts-addons", 0, "Installed Add-Ons"), &["Add-on", "For", "State", "Server", ""], &[0.22, 0.12, 0.22, 0.2, 0.24], rows)
}

// ---- Retention --------------------------------------------------------------------------

fn retention_fields() -> Vec<draft::Field> {
    let logs: Vec<(String, String)> =
        [("errors", "Warnings and errors"), ("all", "Everything"), ("off", "Off")].iter().map(|(a, b)| (a.to_string(), b.to_string())).collect();
    vec![
        field("/rawDays", "Raw metric samples (days)", DK::Number).hint("Up to 400"),
        field("/fiveMinDays", "5-minute rollups (days)", DK::Number).hint("At least the raw days"),
        field("/hourDays", "Hourly rollups (days)", DK::Number).hint("At least the 5-minute days"),
        field("/logDays", "Logs (days)", DK::Number).hint("Up to 400"),
        field("/traceDays", "Traces (days)", DK::Number).hint("Up to 90"),
        field("/agentLogs", "Default agent log collection", DK::Select(logs)),
    ]
}

const DAYS: [&str; 5] = ["rawDays", "fiveMinDays", "hourDays", "logDays", "traceDays"];

fn retention(settings: &Value) -> Value {
    let d = DRAFT.with(|d| d.borrow().clone());
    if d.is_object() {
        return d;
    }
    let r = &settings["retention"];
    let mut v = json!({ "agentLogs": s(settings, "agentLogs") });
    for k in DAYS {
        v[k] = r[k].clone();
    }
    v
}

/// What Save Retention sends: the settings as read, with the retention
/// and agent log default from the draft (as the web's PUT).
fn retention_body(settings: &Value, d: &Value) -> Result<Value, String> {
    let b = draft::body(&retention_fields(), d)?;
    let mut out = if settings.is_object() { settings.clone() } else { json!({}) };
    let mut r = json!({});
    for k in DAYS {
        r[k] = b[k].clone();
    }
    out["retention"] = r;
    out["agentLogs"] = b["agentLogs"].clone();
    Ok(out)
}

fn retention_panel(settings: &Value) -> crate::KSec {
    let (rows, widths, _) = draft::rows(&retention_fields(), &retention(settings));
    let mut k = sec("ts-retention", 7, "Retention");
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 3;
    draft::push_across(&mut k, muted("Retention applies to the Postgres store; engines keep their own retention."));
    if SAVED.with(Cell::get) {
        let mut r = row(vec![t("Saved").tone(26)]);
        r.kind = 27;
        draft::push_across(&mut k, r);
    }
    k.buttons = super::model(vec![act("ts-retention-save", "Save Retention", true)]);
    k.foot = true;
    k
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let settings = p.items.first().cloned().unwrap_or(Value::Null);
    let x = p.chart.clone().unwrap_or(Value::Null);
    st.set_list_crumbs(crate::kube::strings(&["Observe".into(), "Telemetry Storage".into()]));
    st.set_list_title(TELEMETRY_STORAGE.title.into());
    let mut bands = vec![];
    if !s(&x, "error").is_empty() {
        bands.push(crate::kube::one(crate::kube::notice(&s(&x, "error"), 3)));
    }
    let store = &x["storage"];
    if store.is_object() {
        if store["trigram"]["available"].as_bool() != Some(true) {
            let reason = s(&store["trigram"], "reason");
            let mut k = sec("ts-trigram", 15, "");
            k.note = "Fast text search is unavailable".into();
            k.note_tone = 2;
            k.boxed = true;
            k.meta = format!(
                "The pg_trgm extension could not be created{}. Log search falls back to slower scans; ask your database administrator to allow it.",
                if reason.is_empty() { String::new() } else { format!(" ({reason})") }
            )
            .into();
            bands.push(crate::kube::one(k));
        }
        bands.push(crate::kube::one(usage(store)));
        bands.push(crate::kube::one(thresholds(store)));
        bands.push(crate::kube::one(engines_panel(store)));
        if engines_served() {
            bands.push(crate::kube::one(addons_panel(store)));
        }
    } else if s(&x, "error").is_empty() {
        let mut k = sec("ts-measuring", 7, "");
        draft::push_across(&mut k, muted("Measuring the store…"));
        k.cols = 3;
        bands.push(crate::kube::one(k));
    }
    if settings.is_object() {
        bands.push(crate::kube::one(retention_panel(&settings)));
    }
    crate::panels::show(st, "telemetry-storage", TELEMETRY_STORAGE.description, vec![], bands);
}

// ---- Store for a signal ------------------------------------------------------------------

fn val(f: &Form, key: &str) -> String {
    f.get(key).map(|x| x.value.clone()).unwrap_or_default()
}

fn choice(f: &Form, key: &str) -> String {
    f.get(key).map(|x| x.choice().to_string()).unwrap_or_default()
}

fn on(f: &Form, key: &str) -> bool {
    f.get(key).is_some_and(|x| x.on)
}

fn check(key: &'static str, label: &str, value: bool) -> F {
    let mut c = F::new(key, label, FK::Check);
    c.on = value;
    c
}

/// The web's BackendForm: the engine, then where it runs (an installed
/// add-on of that signal or an external address with an optional bearer
/// token), and whether to copy the data.
fn backend_form(signal: &str, st: &Value) -> Form {
    let current = backend(st, signal);
    let addons: Vec<Value> = arr(&st["addons"]).into_iter().filter(|a| s(a, "signal") == signal && a["installed"].as_bool() == Some(true)).collect();
    let mut note = F::new("", "", FK::Note).hint("Changing a store asks you to confirm your sign-in. Queries keep working while data is copied.");
    note.item = 15;
    // Without engines the only choice is to move back to Postgres.
    let with = engines_served();
    let choices: Vec<(String, String)> =
        engines(signal).into_iter().filter(|(k, _)| with || *k == "postgres").map(|(k, n)| (k.to_string(), n.to_string())).collect();
    let mut kind = F::new("_kind", "Engine", FK::Select(choices));
    kind.choose(&if with { s(&current, "kind").into_owned() } else { "postgres".to_string() });
    let mut place =
        F::new("_where", "Where it runs", FK::Radio(vec![("addon".into(), "An installed add-on".into()), ("url".into(), "An external address".into())]));
    place.item = 17;
    place.offs = vec![addons.is_empty(), false];
    place.choose(if addons.is_empty() { "url" } else { "addon" });
    let mut addon =
        F::new("_addon", "Add-on", FK::Select(addons.iter().map(|a| (s(a, "id").into_owned(), format!("{} on {}", s(a, "name"), s(a, "server")))).collect()));
    addon.choose(&s(&current, "addon"));
    let url = F::text("_url", "Address").placeholder("https://victoria.example.com:8428").value(&s(&current, "url")).required();
    // Write-only: the dialog says whether one is stored, never what.
    let token = F::new(
        "_token",
        if current["hasToken"].as_bool() == Some(true) { "Bearer token (stored; leave empty to keep)" } else { "Bearer token (optional)" },
        FK::Secret,
    );
    let fields = vec![
        note,
        kind,
        place,
        addon,
        url,
        token,
        check("_private", "Allow a private network address", current["allowPrivate"].as_bool() == Some(true)),
        check("_migrate", "Copy existing data to the new store", true),
        check("_experimental", "I understand VictoriaTraces is experimental and its data may need to be discarded later", false),
    ];
    let mut f =
        Form::new("ts-backend", &format!("Store for {signal}"), "POST", format!("/api/observe/storage/backends/{}", crate::search::encode(signal)), fields);
    // The web's Observe dialog: its buttons at the left.
    f.left = true;
    f.submit = "Switch the Store".into();
    f.cancel = "Cancel".into();
    f.done = String::new();
    f.adjust = adjust;
    f.ready = |f| choice(f, "_kind") != "victoriatraces" || on(f, "_experimental");
    f.shape = |f, body| *body = backend_body(f);
    f.saved = Some(again);
    adjust(&mut f);
    f
}

/// Shows what the chosen engine and place need, as the web's.
fn adjust(f: &mut Form) {
    let kind = choice(f, "_kind");
    let engine = kind != "postgres";
    let addon = choice(f, "_where") == "addon";
    for x in f.fields.iter_mut() {
        match x.key {
            "_where" => x.hidden = !engine,
            "_addon" => x.hidden = !engine || !addon,
            "_url" | "_token" | "_private" => x.hidden = !engine || addon,
            "_experimental" => x.hidden = kind != "victoriatraces",
            _ => {}
        }
    }
}

/// The web's body: the kind and migrate for Postgres, else the place, the
/// token (empty keeps the stored one) and the experimental consent.
fn backend_body(f: &Form) -> Value {
    let kind = choice(f, "_kind");
    let migrate = on(f, "_migrate");
    if kind == "postgres" {
        return json!({ "kind": kind, "migrate": migrate });
    }
    let addon = choice(f, "_where") == "addon";
    json!({
        "kind": kind,
        "addon": if addon { choice(f, "_addon") } else { String::new() },
        "url": if addon { String::new() } else { val(f, "_url") },
        "allowPrivate": addon || on(f, "_private"),
        "token": val(f, "_token"),
        "experimental": on(f, "_experimental"),
        "migrate": migrate,
    })
}

// ---- Clicks -----------------------------------------------------------------------------

/// The settings (the page's item) and the storage answer.
fn page(app: &crate::App) -> Option<(Value, Value)> {
    app.with_ops(|o| {
        if let super::Ops::Catalog(p) = o {
            Some((p.items.first().cloned().unwrap_or(Value::Null), p.chart.clone().unwrap_or(Value::Null)))
        } else {
            None
        }
    })
    .flatten()
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((settings, x)) = page(app) else { return };
    let st = &x["storage"];
    match (sid, id) {
        ("ts-engines", "cell-button") => {
            if let Some(sig) = SIGNALS.get(row.max(0) as usize) {
                app.open_form(backend_form(sig, st));
            }
        }
        ("ts-addons", "cell-button") => {
            if let Some(a) = arr(&st["addons"]).get(row.max(0) as usize) {
                let sig = s(a, "signal");
                if SIGNALS.contains(&&*sig) {
                    app.open_form(backend_form(&sig, st));
                }
            }
        }
        (_, "ts-retention-save") => {
            let body = match retention_body(&settings, &retention(&settings)) {
                Ok(b) => b,
                Err(e) => return app.summary(e),
            };
            super::vulnerabilities::call(app, "PUT", "/api/observe/settings".into(), Some(body), |app, _| {
                DRAFT.with(|d| *d.borrow_mut() = Value::Null);
                SAVED.with(|s| s.set(true));
                again(app);
            });
        }
        _ => {}
    }
}

enum Change {
    Text(String),
    Pick(usize),
}

fn change(app: &crate::App, sid: &str, row: i32, how: Change) {
    if sid != "ts-retention" {
        return;
    }
    let Some((settings, _)) = page(app) else { return };
    let mut d = retention(&settings);
    let fields = retention_fields();
    let r = row.max(0) as usize;
    let changed = match how {
        Change::Text(t) => draft::typed(&fields, &mut d, r, &t),
        Change::Pick(p) => draft::picked(&fields, &mut d, r, p),
    };
    if changed {
        DRAFT.with(|x| *x.borrow_mut() = d);
        SAVED.with(|s| s.set(false));
        app.render();
    }
}

pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    change(app, sid, id.trim_start_matches("row-").parse().unwrap_or(-1), Change::Pick(i.max(0) as usize));
}

pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    change(app, sid, row, Change::Text(text.to_string()));
}

/// The demo's dialogs: Change on each signal, and Traces with
/// VictoriaTraces chosen (the experimental consent).
pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    let st = &x["storage"];
    match id {
        "metrics" | "logs" | "traces" => Some(backend_form(id, st)),
        "traces-vt" => {
            let mut f = backend_form("traces", st);
            if let Some(k) = f.field("_kind") {
                k.choose("victoriatraces");
            }
            if let Some(w) = f.field("_where") {
                w.choose("url");
            }
            adjust(&mut f);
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

pub static TELEMETRY_STORAGE: Spec = Spec {
    slug: "telemetry-storage",
    crumb: "Observe › Telemetry Storage",
    title: "Telemetry Storage",
    description: "Where metrics, logs and traces are kept, for how long, and when to move them",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/settings",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Signal", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No settings.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/observe/settings"]]),
    }],
    web: "/#Telemetry%20storage",
    live: "api:/observe/storage",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    fn sample() -> Value {
        storage(json!({
            "usage": { "activeSeries": 62418, "logStreams": 1284, "bytes": { "metrics": 1073741824_i64 } },
            "trigram": { "available": true },
            "thresholds": [{ "signal": "metrics", "measure": "Active series", "value": 62418.0, "limit": 50000.0, "exceeded": true, "recommendation": "Consider VictoriaMetrics." }],
            "addons": [
                { "id": "ad-vm", "name": "VictoriaMetrics", "signal": "metrics", "installed": true, "server": "obs-01", "url": "", "state": "running", "inUse": false },
                { "id": "ad-vl", "name": "VictoriaLogs", "signal": "logs", "installed": true, "server": "obs-01", "url": "", "state": "running", "inUse": false }
            ],
            "backends": {
                "metrics": { "kind": "postgres", "allowPrivate": false, "hasToken": false },
                "traces": { "kind": "jaeger", "url": "https://jaeger.example.com:4318", "allowPrivate": false, "hasToken": true }
            }
        }))
    }

    #[test]
    fn the_store_dialog_sends_what_the_web_sends() {
        let st = sample();
        assert_eq!(num(&st["thresholds"][0]["measured"], 2), "62,418");
        assert_eq!(num(&json!(1234.5678), 2), "1,234.57");
        assert_eq!(size(&st["usage"]["bytes"]["metrics"]), "1.0 GiB");
        assert_eq!(size(&st["usage"]["bytes"]["logs"]), "Unknown");

        // Metrics: an installed add-on is offered first.
        let mut f = backend_form("metrics", &st);
        assert_eq!(f.title, "Store for metrics");
        assert_eq!(f.path, "/api/observe/storage/backends/metrics");
        assert_eq!(f.body(), json!({ "kind": "postgres", "migrate": true }));
        f.field("_kind").unwrap().choose("victoriametrics");
        adjust(&mut f);
        assert!(!f.get("_addon").unwrap().hidden && f.get("_url").unwrap().hidden);
        assert_eq!(
            f.body(),
            json!({ "kind": "victoriametrics", "addon": "ad-vm", "url": "", "allowPrivate": true, "token": "", "experimental": false, "migrate": true })
        );

        // Traces: no add-on, so an external address; the stored token is
        // never shown, only said to be stored.
        let mut f = backend_form("traces", &st);
        assert_eq!(f.get("_where").unwrap().choice(), "url");
        assert_eq!(f.get("_token").unwrap().label, "Bearer token (stored; leave empty to keep)");
        assert!(f.get("_token").unwrap().value.is_empty());
        f.field("_kind").unwrap().choose("victoriatraces");
        adjust(&mut f);
        assert!(!(f.ready)(&f));
        f.field("_experimental").unwrap().on = true;
        f.field("_migrate").unwrap().on = false;
        assert!((f.ready)(&f));
        assert_eq!(
            f.body(),
            json!({ "kind": "victoriatraces", "addon": "", "url": "https://jaeger.example.com:4318", "allowPrivate": false, "token": "", "experimental": true, "migrate": false })
        );
    }

    #[test]
    fn retention_sends_the_settings_with_the_draft() {
        let settings = json!({
            "enabled": true, "retention": { "rawDays": 15, "fiveMinDays": 90, "hourDays": 400, "logDays": 7, "traceDays": 3 },
            "budgets": { "maxSeries": 10000 }, "agentLogs": "errors", "version": 4
        });
        let fields = retention_fields();
        let mut d = retention(&settings);
        assert!(draft::typed(&fields, &mut d, 0, "30"));
        assert!(draft::picked(&fields, &mut d, 5, 1));
        let b = retention_body(&settings, &d).unwrap();
        assert_eq!(b["retention"], json!({ "rawDays": 30, "fiveMinDays": 90, "hourDays": 400, "logDays": 7, "traceDays": 3 }));
        assert_eq!(b["agentLogs"], "all");
        assert_eq!(b["version"], 4);
        assert_eq!(b["budgets"]["maxSeries"], 10000);
        assert!(draft::typed(&fields, &mut d, 3, "a week"));
        assert!(retention_body(&settings, &d).is_err());
    }
}
