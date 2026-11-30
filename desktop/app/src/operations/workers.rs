//! Workers (Automation, administrators), as the web's page: the Queue and
//! Concurrency panel (what waits and for how long, each pool's slots, and
//! start delay, concurrency and waiting over a range), then a card for
//! each worker group with its workers. New Worker Group, Edit, Issue or
//! Replace Token (shown once) and Events are native; Delete removes the
//! group for good, so it opens the page in the browser.

use std::cell::Cell;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{row, sec, t, Cx};
use crate::linechart::{Point, Series};
use crate::TableCell;

/// Lucide's server, before a worker's name.
const SERVER: &str = "M4 2h16a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2z M4 14h16a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2z M6 6h.01 M6 18h.01";
/// Lucide's key-round, before Issue Token.
const KEY: &str = "M2.586 17.414A2 2 0 0 0 2 18.828V21a1 1 0 0 0 1 1h3a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h1a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h.172a2 2 0 0 0 1.414-.586l.814-.814a6.5 6.5 0 1 0-4-4z M16.5 7.5h.01";

const RANGES: [&str; 5] = ["1h", "6h", "24h", "7d", "30d"];

thread_local! {
    /// The history range shown (24h at first).
    static RANGE: Cell<usize> = const { Cell::new(2) };
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let range = RANGES[RANGE.with(Cell::get)];
    let get = |p: &'static str, q: Vec<(&'static str, &'static str)>| async move { client.call("GET", p, &q, None).await.unwrap_or(Value::Null) };
    json!({
        "queue": get("/api/queue", vec![]).await,
        "history": get("/api/queue/history", vec![("range", range)]).await,
        "actions": get("/api/actions", vec![]).await,
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    json!({ "queue": d["/queue"], "history": d["/queue/history"], "actions": d["/actions"] })
}

/// A wait in the largest unit that keeps it readable, as the web's.
pub fn seconds(s: f64) -> String {
    if !s.is_finite() || s < 0.0 {
        "Unknown".into()
    } else if s < 1.0 {
        "under 1 s".into()
    } else if s < 90.0 {
        format!("{} s", s.round())
    } else if s < 5400.0 {
        format!("{} min", (s / 60.0).round())
    } else if s < 172_800.0 {
        if s < 36_000.0 {
            format!("{:.1} h", s / 3600.0)
        } else {
            format!("{:.0} h", s / 3600.0)
        }
    } else {
        format!("{} d", (s / 86_400.0).round())
    }
}

fn tag_name(t: &str) -> String {
    if t.is_empty() {
        "untagged".into()
    } else {
        t.into()
    }
}

fn num(v: &Value, k: &str) -> f64 {
    v[k].as_f64().unwrap_or(0.0)
}

fn int(v: &Value, k: &str) -> i64 {
    v[k].as_i64().unwrap_or(0)
}

fn secs(v: &Value, k: &str) -> i64 {
    super::secs(&s(v, k)).unwrap_or(0)
}

// ---- The queue ----------------------------------------------------------------------

fn queue_parts(x: &Value) -> Vec<crate::KSec> {
    let q = &x["queue"];
    let mut head = sec("wk-queue", 6, "Queue and Concurrency");
    head.actions = super::model(vec![crate::KAct {
        id: "range".into(),
        options: super::model(RANGES.iter().map(|r| slint::SharedString::from(*r)).collect()),
        chosen: RANGE.with(Cell::get) as i32,
        trail: "seg".into(),
        ..Default::default()
    }]);
    if q.is_null() {
        head.kind = 5;
        head.note = "Loading…".into();
        return vec![head];
    }
    let pools = arr(&q["pools"]);
    let core = pools.iter().find(|p| s(p, "kind") == "core");
    let groups: Vec<&Value> = pools.iter().filter(|p| s(p, "kind") == "group").collect();
    let hour = |w: &str| arr(&q["delay"]).into_iter().find(|d| s(d, "where") == w);
    let delay_detail = |w: &str| match hour(w) {
        Some(d) => format!("p95, last hour · p50 {}", seconds(num(&d, "p50"))),
        None => "Nothing started in the last hour".into(),
    };
    let stat = |label: &str, value: String, detail: String| crate::Stat { label: label.into(), value: value.into(), detail: detail.into(), tone: 0 };
    let waiting = int(q, "waiting");
    head.stats = super::model(vec![
        stat("Waiting now", waiting.to_string(), if waiting > 0 { format!("Oldest {}", seconds(num(q, "waitingSeconds"))) } else { "Nothing waiting".into() }),
        stat("Core start delay", hour("core").map(|d| seconds(num(&d, "p95"))).unwrap_or_else(|| "None".into()), delay_detail("core")),
        stat("Worker start delay", hour("workers").map(|d| seconds(num(&d, "p95"))).unwrap_or_else(|| "None".into()), delay_detail("workers")),
        stat(
            "Core slots",
            core.map(|c| format!("{} of {}", int(c, "running"), int(c, "slots"))).unwrap_or_else(|| "Unknown".into()),
            if core.is_some_and(|c| c["paused"].as_bool() == Some(true)) { "Executions are paused".into() } else { "Shared slots".into() },
        ),
        stat(
            "Worker slots",
            if groups.is_empty() {
                "No groups".into()
            } else {
                format!("{} of {}", groups.iter().map(|p| int(p, "running")).sum::<i64>(), groups.iter().map(|p| int(p, "slots")).sum::<i64>())
            },
            if groups.is_empty() { String::new() } else { format!("{} live workers", groups.iter().map(|p| int(p, "workers")).sum::<i64>()) },
        ),
    ]);
    let mut parts = vec![head];
    let unserved: Vec<String> = arr(&q["unserved"]).iter().filter_map(Value::as_str).map(tag_name).collect();
    if !unserved.is_empty() {
        let mut n = sec("wk-unserved", 15, "");
        n.note =
            format!("No pool runs {}: their executions wait until a worker group has the tag, or Core runs it (Settings › Executions)", unserved.join(", "))
                .into();
        n.note_tone = 2;
        parts.push(n);
    }
    let rows = pools
        .iter()
        .map(|p| {
            let core = s(p, "kind") == "core";
            let mut name = t(if core { "Core".to_string() } else { s(p, "name").into_owned() }).bold();
            if !s(p, "dedicated").is_empty() {
                name.sub = "Dedicated to one Action".into();
            }
            let tags: Vec<String> = arr(&p["tags"]).iter().filter_map(Value::as_str).map(tag_name).collect();
            let pending = int(p, "pending");
            let mut running = t(format!("{} of {}", int(p, "running"), int(p, "slots")));
            if int(p, "slots") > 0 && int(p, "running") >= int(p, "slots") {
                running.sub = "Every slot is in use".into();
            }
            let workers = if core {
                if p["paused"].as_bool() == Some(true) {
                    t("Paused").tone(2)
                } else {
                    t("Running").tone(1)
                }
            } else if int(p, "workers") == 0 {
                t("No live workers").tone(3)
            } else {
                let mut c = t(format!("{} live", int(p, "workers")));
                if int(p, "lost") > 0 {
                    c.sub = format!("{} lost", int(p, "lost")).into();
                }
                c
            };
            row(vec![
                name,
                t(if tags.is_empty() { "—".into() } else { tags.join(", ") }),
                t(pending.to_string()),
                t(if pending > 0 { seconds(num(p, "oldestSeconds")) } else { "—".into() }),
                running,
                workers,
            ])
        })
        .collect();
    let mut pools = crate::kube::table(
        sec("wk-pools", 0, ""),
        &["Pool", "Tags", "Waiting", "Oldest wait", "Running", "Workers"],
        &[0.24, 0.13, 0.12, 0.15, 0.13, 0.2],
        rows,
    );
    pools.boxed = true;
    parts.push(pools);
    let mut charts = sec("wk-charts", 26, "");
    charts.figs = super::model(figures(&x["history"], 330.0));
    parts.push(charts);
    parts
}

/// The three charts: start delay, concurrency and waiting over the range.
fn figures(h: &Value, w: f64) -> Vec<crate::LineFig> {
    let offset = wmi_desktop_platform::utc_offset_minutes() as i64 * 60;
    let (from, to) = (super::secs(&s(h, "from")), super::secs(&s(h, "to")));
    let delays = |w: &str| Series {
        label: crate::rows::title_case(w),
        points: arr(&h["delay"]).iter().filter(|d| s(d, "where") == w).map(|d| Point { at: secs(d, "at"), value: d["p95"].as_f64() }).collect(),
    };
    let mut core = delays("core");
    core.label = "Core".into();
    let mut workers = delays("workers");
    workers.label = "Workers".into();
    // Charts sum the pools; each pool's own numbers are in the table.
    let sum = |key: &str, label: &str| {
        let mut at: std::collections::BTreeMap<i64, f64> = std::collections::BTreeMap::new();
        for p in arr(&h["pools"]) {
            for pt in arr(&p["points"]) {
                *at.entry(secs(&pt, "at")).or_default() += num(&pt, key);
            }
        }
        Series { label: label.into(), points: at.into_iter().map(|(t, v)| Point { at: t, value: Some(v) }).collect() }
    };
    if h.is_null() {
        return vec![];
    }
    vec![
        crate::linechart::build("Start delay (p95)", &[core, workers], " s", 10.0, from, to, w, offset),
        crate::linechart::build("Concurrency, all pools", &[sum("running", "Running (peak)"), sum("slots", "Slots")], "", 0.0, from, to, w, offset),
        crate::linechart::build("Waiting, all pools", &[sum("pending", "Waiting")], "", 0.0, from, to, w, offset),
    ]
}

// ---- The page -----------------------------------------------------------------------

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (all, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(WORKERS.title.into());
    let mut bands = vec![crate::kube::joined(queue_parts(&x))];
    if all.is_empty() {
        let mut k = sec("wk-empty", 14, "No Worker Groups");
        k.note = "Core runs untagged work itself. Create a group, give Actions or Flow steps its tag, and start wmi-worker with the group's token on the machines that should run them.".into();
        bands.push(crate::kube::one(k));
    }
    for (i, g) in all.iter().enumerate() {
        bands.push(crate::kube::one(group_card(i, g)));
    }
    let head = vec![
        crate::ActionItem { id: "wk-refresh".into(), label: "Refresh".into(), primary: false, needs_row: false, danger: false },
        crate::ActionItem { id: "wk-new".into(), label: "New Worker Group".into(), primary: true, needs_row: false, danger: false },
    ];
    crate::panels::show(st, "workers", WORKERS.description, head, bands);
}

fn group_card(i: usize, g: &Value) -> crate::KSec {
    let workers = arr(&g["workers"]);
    let live = workers.iter().filter(|w| w["alive"].as_bool() == Some(true)).count();
    let tags: Vec<String> = arr(&g["tags"]).iter().filter_map(Value::as_str).map(String::from).collect();
    let words = s(g, "description");
    let rows = workers
        .iter()
        .map(|w| {
            let mut name = t(s(w, "name").into_owned());
            name.lead = SERVER.into();
            name.sub = s(w, "version").as_ref().into();
            let mut host = t(s(w, "hostname").into_owned());
            host.sub = format!("{}/{}", s(w, "os"), s(w, "arch")).into();
            let runtimes: Vec<&str> = w["runtimes"].as_array().map(|a| a.iter().filter_map(Value::as_str).collect()).unwrap_or_default();
            let alive = w["alive"].as_bool() == Some(true);
            let mut seen = t(if alive { "live" } else { "lost" }).tone(if alive { 11 } else { 13 });
            seen.sub = crate::rows::short_time(&s(w, "lastSeen")).into();
            row(vec![name, host, t(if runtimes.is_empty() { "—".into() } else { runtimes.join(", ") }), t(int(w, "running").to_string()), seen])
        })
        .collect();
    let mut k = crate::kube::table(
        sec(&format!("wk-group-{i}"), 0, &s(g, "name")),
        &["WORKER", "HOST", "RUNTIMES", "RUNNING", "LAST SEEN"],
        &[0.17, 0.18, 0.23, 0.15, 0.27],
        rows,
    );
    k.note = format!(
        "{} · tags {} · {} at once per worker{}",
        if words.is_empty() { "No description" } else { words.as_ref() },
        if tags.is_empty() { "none".to_string() } else { tags.join(", ") },
        int(g, "concurrency"),
        if s(g, "dedicated").is_empty() { "" } else { " · dedicated to one Action" }
    )
    .into();
    k.boxed = true;
    if workers.is_empty() {
        k.footer = "No worker has connected yet.".into();
    }
    let badge = |label: String, tone: i32| crate::KAct { id: "".into(), label: label.into(), trail: "badge".into(), chosen: tone, ..Default::default() };
    let pending = int(g, "pending");
    let mut heads = vec![
        badge(format!("{live} live"), if live > 0 { 1 } else { 2 }),
        badge(format!("{pending} waiting"), if pending > 0 { 2 } else { 4 }),
        badge(format!("{} running", int(g, "running")), 4),
    ];
    if g["autoscale"]["enabled"].as_bool() == Some(true) {
        heads.push(badge(format!("Autoscales {}–{}", int(&g["autoscale"], "min"), int(&g["autoscale"], "max")), 4));
    }
    k.actions = super::model(heads);
    let mut token = crate::kube::act("wk-token", if g["hasToken"].as_bool() == Some(true) { "Replace Token" } else { "Issue Token" }, false);
    token.lead = KEY.into();
    let mut delete = crate::kube::act("wk-delete", "Delete", false);
    delete.danger = true;
    k.buttons = super::model(vec![crate::kube::act("wk-edit", "Edit", false), token, crate::kube::act("wk-events", "Events", false), delete]);
    k
}

// ---- Dialogs ------------------------------------------------------------------------

fn actions_of(x: &Value) -> Vec<(String, String)> {
    arr(&x["actions"]).iter().map(|a| (s(a, "id").into_owned(), s(a, "name").into_owned())).collect()
}

fn group_form(g: Option<&Value>, x: &Value) -> Form {
    let blank = json!({"name": "", "description": "", "tags": [], "concurrency": 2, "dedicated": "", "initScript": "", "periodicScript": "", "periodicMinutes": 0,
        "autoscale": {"enabled": false, "min": 0, "max": 4, "actionId": ""}, "version": 0});
    let g = g.cloned().unwrap_or(blank);
    let editing = int(&g, "version") > 0;
    let mut name =
        F::text("name", "Name").half().hint("Lowercase letters, digits and dashes.").value(&s(&g, "name")).valid(|t| !t.trim().is_empty(), "Enter a name.");
    name.disabled = editing;
    let tags: Vec<String> = arr(&g["tags"]).iter().filter_map(Value::as_str).map(String::from).collect();
    let tags =
        F::text("tags", "Tags").half().hint("Comma-separated, such as gpu, windows. Work with one of them goes to these workers.").value(&tags.join(", "));
    let description = F::text("description", "Description").half().value(&s(&g, "description"));
    let concurrency = F::new("concurrency", "Runs at once per worker", FK::Number)
        .half()
        .value(&int(&g, "concurrency").to_string())
        .valid(|t| t.trim().parse::<i64>().is_ok_and(|n| (1..=64).contains(&n)), "Enter 1 to 64.");
    let mut dedicated_options = vec![(String::new(), "Any work with its tags".to_string())];
    dedicated_options.extend(actions_of(x).into_iter().map(|(id, n)| (format!("action:{id}"), n)));
    let mut dedicated = F::new("dedicated", "Dedicated to an Action", FK::Select(dedicated_options)).half().hint("Only this Action's runs, for throughput.");
    dedicated.choose(&s(&g, "dedicated"));
    let periodic = F::new("periodicMinutes", "Periodic script every (minutes)", FK::Number)
        .half()
        .hint("0 turns it off.")
        .value(&int(&g, "periodicMinutes").to_string())
        .valid(|t| t.trim().parse::<i64>().is_ok_and(|n| (0..=1440).contains(&n)), "Enter 0 to 1440.");
    let mut init = F::new("initScript", "Initialization script", FK::Multi)
        .hint("Runs in the worker's shell when it starts (install binaries, mount drives).")
        .value(&s(&g, "initScript"));
    init.rows = 4;
    let mut periodic_script =
        F::new("periodicScript", "Periodic script", FK::Multi).hint("Runs every few minutes (clean caches, rotate files).").value(&s(&g, "periodicScript"));
    periodic_script.rows = 3;
    let a = &g["autoscale"];
    let mut legend = F::new("", "Autoscaling", FK::Note);
    legend.item = 6;
    legend.frame = 1;
    let mut on = F::new("autoscale.enabled", "Start and stop workers with an Action as the queue changes", FK::Check);
    on.on = a["enabled"].as_bool() == Some(true);
    on.frame = 2;
    let mut min = F::new("autoscale.min", "Minimum workers", FK::Number).half().value(&int(a, "min").to_string());
    min.frame = 2;
    let mut max = F::new("autoscale.max", "Maximum workers", FK::Number).half().value(&int(a, "max").to_string());
    max.frame = 2;
    let mut scaling = vec![(String::new(), "Choose an Action".to_string())];
    scaling.extend(actions_of(x));
    let mut action = F::new("autoscale.actionId", "Scaling Action", FK::Select(scaling)).half().hint("Gets group, desired, current, pending and running.");
    action.choose(&s(a, "actionId"));
    action.frame = 3;
    action.ends_row = true;
    let fields = vec![name, tags, description, concurrency, dedicated, periodic, init, periodic_script, legend, on, min, max, action];
    let (method, path) =
        if editing { ("PUT", format!("/api/worker-groups/{}", crate::search::encode(&s(&g, "name")))) } else { ("POST", "/api/worker-groups".to_string()) };
    let mut f = Form::new("wk-form", &if editing { format!("Edit {}", s(&g, "name")) } else { "New Worker Group".to_string() }, method, path, fields);
    f.wide = true;
    f.submit = "Save Worker Group".into();
    // The whole group goes back, as the web sends it.
    let mut base = g.clone();
    if let Some(o) = base.as_object_mut() {
        for k in ["workers", "pending", "running", "hasToken"] {
            o.remove(k);
        }
    }
    f.base = base;
    f.shape = |_, body| {
        let tags: Vec<String> = s(body, "tags").split(',').map(|t| t.trim().to_string()).filter(|t| !t.is_empty()).collect();
        body["tags"] = json!(tags);
        for k in ["concurrency", "periodicMinutes"] {
            if let Some(n) = body[k].as_str().and_then(|t| t.trim().parse::<i64>().ok()) {
                body[k] = json!(n);
            }
        }
        for k in ["min", "max"] {
            if let Some(n) = body["autoscale"][k].as_str().and_then(|t| t.trim().parse::<i64>().ok()) {
                body["autoscale"][k] = json!(n);
            }
        }
    };
    f.done = "Worker group saved.".into();
    f.saved = Some(again);
    f
}

fn events_form(group: &str, list: &Value) -> Form {
    let events = arr(list);
    let mut fields = vec![];
    if events.is_empty() {
        let mut none = F::new("", "", FK::Note).hint("Nothing yet.");
        none.item = 6;
        fields.push(none);
    }
    for e in &events {
        let kind = s(e, "kind");
        let tone = if kind.contains("fail") || kind == "lost" { 13 } else { 10 };
        let at = crate::rows::short_time(&s(e, "at"));
        fields.push(F::line("", &[(&kind, tone), (&at, 4), (&s(e, "message"), 0)]));
    }
    let mut f = Form::new("wk-events", &format!("Events of {group}"), "GET", String::new(), fields);
    f.wide = true;
    // No footer: the web closes it with its cross only.
    f.submit = String::new();
    f.cancel = String::new();
    f
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    match id {
        "wk-refresh" => again(app),
        "wk-new" => {
            if let Some((_, x)) = page_data(app) {
                app.open_form(group_form(None, &x));
            }
        }
        _ => return false,
    }
    true
}

pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    if sid == "wk-queue" && id == "range" {
        RANGE.with(|r| r.set((i.max(0) as usize).min(RANGES.len() - 1)));
        again(app);
    }
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, _row: i32, _item: i32) {
    let Some((all, x)) = page_data(app) else { return };
    let Some(g) = sid.strip_prefix("wk-group-").and_then(|i| i.parse::<usize>().ok()).and_then(|i| all.get(i)) else { return };
    let name = crate::search::encode(&s(g, "name"));
    match id {
        "wk-edit" => app.open_form(group_form(Some(g), &x)),
        "wk-token" => super::vulnerabilities::call(app, "POST", format!("/api/worker-groups/{name}/token"), None, |app, v| {
            let url = app.client().map(|c| c.base_url().trim_end_matches('/').to_string()).unwrap_or_default();
            app.reveal_secret(
                "Worker Token",
                "Shown once. Start workers with it; the previous token stops working.",
                format!("wmi-worker --url {url} --token {} --name $(hostname)", s(v, "token")),
            );
            again(app);
        }),
        "wk-events" => {
            let group = s(g, "name").into_owned();
            EVENTS_OF.with(|e| *e.borrow_mut() = group);
            super::vulnerabilities::call(app, "GET", format!("/api/worker-groups/{name}/events"), None, |app, v| {
                let group = EVENTS_OF.with(|e| e.borrow().clone());
                app.open_form(events_form(&group, v));
            });
        }
        // Deleting a group is for good: in the browser.
        "wk-delete" => app.open_browser(WORKERS.web),
        _ => {}
    }
}

thread_local! {
    static EVENTS_OF: std::cell::RefCell<String> = const { std::cell::RefCell::new(String::new()) };
}

/// The demo's dialogs.
pub fn demo_form(id: &str) -> Option<Form> {
    let d = demo_data();
    let x = demo_extra();
    let first = &d["/worker-groups"][0];
    match id {
        "new" => Some(group_form(None, &x)),
        "edit" => Some(group_form(Some(first), &x)),
        "events" => Some(events_form(
            "gpu",
            &json!([
                {"id": 1, "at": crate::infra::iso(super::now() - 600), "kind": "joined", "message": "render-02 connected"},
                {"id": 2, "at": crate::infra::iso(super::now() - 5400), "kind": "lost", "message": "win-build stopped reporting"}
            ]),
        )),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static WORKERS: Spec = Spec {
    slug: "workers",
    crumb: "Automation › Workers",
    title: "Workers",
    description: "Pools of workers, by tag, that run Actions and Flow steps on other machines: GPUs, Windows, private networks.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/worker-groups",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Group", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No worker groups.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/worker-groups"]]),
    }],
    web: "/#Workers",
    live: "api:/worker-groups",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;
    use slint::Model;

    #[test]
    fn waits_read_as_the_web() {
        assert_eq!(seconds(0.4), "under 1 s");
        assert_eq!(seconds(40.0), "40 s");
        assert_eq!(seconds(95.0), "2 min");
        assert_eq!(seconds(7200.0), "2.0 h");
        let parts = queue_parts(&demo_extra());
        assert_eq!(parts.len(), 4);
        assert_eq!(parts[0].stats.row_data(0).unwrap().value.as_str(), "3");
        assert_eq!(parts[0].stats.row_data(3).unwrap().value.as_str(), "3 of 8");
        assert_eq!(parts[0].stats.row_data(4).unwrap().value.as_str(), "2 of 5");
        assert_eq!(parts[3].figs.row_count(), 3);
    }

    #[test]
    fn the_form_sends_numbers_and_tags() {
        let d = demo_data();
        let f = group_form(Some(&d["/worker-groups"][0]), &demo_extra());
        let body = f.body();
        assert_eq!(body["tags"], json!(["gpu"]));
        assert_eq!(body["concurrency"], 2);
        assert_eq!(body["autoscale"]["max"], 4);
        assert!(body.get("workers").is_none());
    }
}
