//! Backups' Policies tab as the web's (web/src/modules/backups/Policies.tsx):
//! the list with Back Up Now, History, Health Check and Edit; New Policy
//! and Edit open the web's Editor as a native form, sending the body the
//! web's save() sends. Delete is in the browser.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Map, Value};
use wemanageit::Client;

use super::backups::Page;
use super::Ops;
use crate::forms::{Field, Form, Kind};
use crate::kube::{one, row, sec, t, Cx};
use crate::{App, AppState, KCell, KLine};

/// What the tab reads.
#[derive(Clone, Default)]
pub struct Data {
    pub policies: Vec<Value>,
    pub repositories: Vec<Value>,
    /// Servers backups run on: Docker environments with the agent.
    pub servers: Vec<(String, String)>,
}

thread_local! {
    /// The warnings Core gave the last save, shown over the list.
    static WARNINGS: RefCell<Vec<String>> = const { RefCell::new(Vec::new()) };
    /// The open editor's draft.
    static ED: RefCell<Option<Ed>> = const { RefCell::new(None) };
    /// The health check status the last answer gave.
    static HC: RefCell<Value> = const { RefCell::new(Value::Null) };
}

fn s<'a>(v: &'a Value, k: &str) -> &'a str {
    v[k].as_str().unwrap_or("")
}
fn strs(v: &Value) -> Vec<String> {
    v.as_array().into_iter().flatten().filter_map(Value::as_str).map(String::from).collect()
}
fn num(x: &str) -> i64 {
    x.trim().parse::<f64>().map(|f| f as i64).unwrap_or(0)
}
fn lines(x: &str) -> Vec<String> {
    x.lines().map(str::trim).filter(|l| !l.is_empty()).map(String::from).collect()
}
fn when(t: &str) -> String {
    super::incoverview::us_long(t)
}

pub async fn fetch(client: &Client) -> wemanageit::Result<Data> {
    let (p, r, e) = tokio::join!(
        client.call("GET", "/api/backup-policies", &[], None),
        client.call("GET", "/api/backup-repositories", &[], None),
        client.call("GET", "/api/environments", &[], None),
    );
    let list = |v: wemanageit::Result<Value>| -> wemanageit::Result<Vec<Value>> {
        let mut v = v?;
        super::catalog::scrub(&mut v);
        if v.get("environments").is_some() {
            v = v["environments"].take();
        }
        Ok(v.as_array().cloned().unwrap_or_default())
    };
    let servers = list(e)?
        .iter()
        .filter(|x| s(x, "kind") == "docker" && s(x, "endpoint").starts_with("agent://"))
        .map(|x| (s(x, "id").to_string(), s(x, "name").to_string()))
        .collect();
    Ok(Data { policies: list(p)?, repositories: list(r)?, servers })
}

// ---- The list ----

const CONSISTENCY_WORDS: [(&str, &str); 4] =
    [("none", "copied while it runs"), ("exec", "with commands inside it"), ("pause", "paused for the copy"), ("stop", "stopped for the copy")];

/// A source as the web's describe().
pub fn describe(x: &Value) -> String {
    match s(x, "kind") {
        "path" => strs(&x["paths"]).join(", "),
        "volume" => format!("volume {}", s(x, "volume")),
        "volumes" => {
            let skip = strs(&x["skip"]);
            if skip.is_empty() {
                "every volume".into()
            } else {
                format!("every volume except {}", skip.join(", "))
            }
        }
        "command" => format!("{} → {}", s(x, "command"), s(x, "filename")),
        "container" => {
            let c = if s(x, "consistency").is_empty() { "none" } else { s(x, "consistency") };
            let words = CONSISTENCY_WORDS.iter().find(|w| w.0 == c).map_or("", |w| w.1);
            format!("container {}{}, {words}", s(x, "container"), if x["includeImage"] == true { " with its image" } else { "" })
        }
        "machine" if s(x, "mode") == "block" => {
            format!("disk images of {}{}", strs(&x["devices"]).join(", "), if s(x, "snapshot") == "lvm" { " through LVM snapshots" } else { "" })
        }
        "machine" => "every local file system and the disk layout".into(),
        _ => String::new(),
    }
}

/// The web's Badge tones for a run's status, as cell tones.
fn badge(status: &str) -> i32 {
    match status {
        "succeeded" => 11,
        "partial" => 12,
        "failed" | "interrupted" => 13,
        _ => 14,
    }
}

const PLAY: &str = "M6 3l14 9-14 9V3z";
const HISTORY: &str = "M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8 M3 3v5h5 M12 7v5l4 2";
const PULSE: &str = "M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.3 1.5 4.05 3 5.5l7 7Z M3.22 12H9.5l.5-1 2 4.5 2-7 1.5 3.5h5.27";
const PENCIL: &str = "M17 3a2.85 2.83 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5Z M15 5l4 4";
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2";

/// Draws the tab (owner "backup-policies").
pub fn draw(st: &AppState, d: &Data, meta: &str) {
    let mut bands = vec![];
    let mut bar = sec("pol-bar", 11, "");
    bar.note = "Files, Docker volumes and database dumps on your Servers, backed up with restic: deduplicated, incremental and encrypted on the Server.".into();
    let mut new = crate::kube::plus(crate::kube::act("pol-new", "New Policy", true));
    new.off = d.servers.is_empty() || d.repositories.is_empty();
    bar.buttons = super::model(vec![new]);
    bands.push(one(bar));
    let warnings = WARNINGS.with(|w| w.borrow().clone());
    if !warnings.is_empty() {
        bands.push(one(crate::kube::notice(&warnings.join("\n"), 2)));
    }
    if d.policies.is_empty() {
        let mut e = sec("pol-empty", 14, "No Backup Policies Yet");
        e.note = if d.servers.is_empty() {
            "Backup policies run on Servers with the WeManageIt agent. Connect one and start its agent with -backups."
        } else if d.repositories.is_empty() {
            "Add a repository to save to, then create a policy for a Server."
        } else {
            "Create a policy to back up a Server's files, volumes and databases."
        }
        .into();
        if d.repositories.is_empty() {
            e.buttons = super::model(vec![crate::kube::act("pol-add-repo", "Add a Repository", false)]);
        }
        bands.push(one(e));
        crate::panels::show(st, "backup-policies", meta, vec![], bands);
        return;
    }
    let rows = d
        .policies
        .iter()
        .map(|p| {
            let mut name = t(s(p, "name")).bold().sub(s(p, "server"));
            if p["enabled"] == false {
                name.lines = super::model(vec![KLine { kind: 2, tone: 4, text: "Disabled".into(), ..Default::default() }]);
            }
            let sources = KCell {
                lines: super::model(
                    p["sources"]
                        .as_array()
                        .into_iter()
                        .flatten()
                        .map(|x| KLine { kind: 6, text: s(x, "name").into(), sub: describe(x).into(), ..Default::default() })
                        .collect(),
                ),
                ..Default::default()
            };
            let repos: Vec<&str> = p["destinations"].as_array().into_iter().flatten().map(|x| s(x, "name")).collect();
            let schedule = if s(p, "schedule").is_empty() {
                t("").sub("Manual")
            } else {
                let next = s(p, "nextRun");
                t(s(p, "schedule")).mono().sub(if next.is_empty() { "Paused".to_string() } else { format!("Next {}", when(next)) })
            };
            let last = if p["lastRun"].is_object() {
                let st = s(&p["lastRun"], "status");
                t(st).tone(badge(st)).sub(when(s(&p["lastRun"], "startedAt")))
            } else {
                t("").sub("Never")
            };
            let name_of = s(p, "name");
            let icon = |d: &str, label: String| crate::KIcon { d: d.into(), label: label.into(), off: false };
            let mut actions = t("");
            actions.icons = super::model(vec![
                icon(PLAY, format!("Back up {name_of} now")),
                icon(HISTORY, format!("History of {name_of}")),
                icon(PULSE, format!("Health check of {name_of}")),
                icon(PENCIL, format!("Edit {name_of}")),
                icon(TRASH, format!("Delete {name_of}")),
            ]);
            row(vec![name, sources, t(repos.join(" → ")), schedule, last, actions])
        })
        .collect();
    let list = crate::kube::wide_table(
        sec("pol-list", 0, ""),
        &["POLICY", "SOURCES", "REPOSITORIES", "SCHEDULE", "LAST RUN", "ACTIONS"],
        &[150.0, 400.0, 180.0, 210.0, 190.0, 230.0],
        rows,
    );
    bands.push(one(list));
    crate::panels::show(st, "backup-policies", meta, vec![], bands);
}

fn data(app: &App) -> Option<Data> {
    app.with_ops(|o| match o {
        Ops::Backups(Page::Policies(d)) => Some((**d).clone()),
        _ => None,
    })
    .flatten()
}

/// A click on the tab: New Policy, a row's buttons, Add a Repository.
/// Delete is permanent: the browser does it.
pub fn act(app: &Rc<App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some(d) = data(app) else { return };
    let p = usize::try_from(row).ok().and_then(|r| d.policies.get(r)).cloned();
    match (sid, id) {
        (_, "pol-new") => app.open_form(editor(None, &d)),
        (_, "pol-add-repo") => app.ops_tab(4),
        ("pol-list", "cell-icon") => {
            let Some(p) = p else { return };
            match item % 100 {
                0 => back_up(app, &p),
                1 => history(app, &p),
                2 => app.open_form(health_form(&p)),
                3 => app.open_form(editor(Some(&p), &d)),
                // Delete is permanent: the browser does it.
                _ => app.open_browser("/#Backups"),
            }
        }
        _ => {}
    }
}

pub fn pick(_app: &App, _sid: &str, _id: &str, _i: i32) {}

pub fn edit(_app: &App, _sid: &str, _row: i32, _text: &str) {}

/// Back Up Now: queues a run and follows it, as the web's JobDialog.
fn back_up(app: &App, p: &Value) {
    let Some(client) = app.client() else { return };
    let (id, name) = (s(p, "id").to_string(), s(p, "name").to_string());
    app.summary("Working…");
    app.rt.spawn(async move {
        let r = client.call("POST", &wemanageit::path("/api/backup-policies/{id}/run", &[("id", &id)]), &[], None).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => {
                app.summary(format!("Back Up Now: {name} queued."));
                app.show_job(&super::backups::job(s(&v, "id"), &format!("Backup {name}")));
                app.load();
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

// ---- History (the web's Runs) ----

/// A run's repositories, as the web's lines.
fn run_lines(r: &Value) -> Vec<String> {
    r["result"]["destinations"]
        .as_array()
        .into_iter()
        .flatten()
        .map(|d| {
            let added: i64 = d["snapshots"].as_array().into_iter().flatten().map(|x| x["bytesAdded"].as_i64().unwrap_or(0)).sum();
            let mut l = format!("{}: {}, {} added", s(d, "name"), s(d, "status"), super::bkoverview::size(added));
            let ret = &d["retention"];
            match s(ret, "status") {
                "applied" => l += &format!(", kept {}, forgot {}", ret["kept"].as_i64().unwrap_or(0), ret["forgotten"].as_array().map_or(0, Vec::len)),
                "skipped" => l += ", retention skipped",
                "failed" => l += &format!(", retention failed: {}", s(ret, "error")),
                _ => {}
            }
            l
        })
        .collect()
}

fn history_form(p: &Value, runs: Option<&[Value]>) -> Form {
    let mut f = Form::new("bk-history", &format!("History of {}", s(p, "name")), "GET", "", vec![]);
    f.wide = true;
    f.submit = String::new();
    f.cancel = "Close".into();
    f.data = json!({"history": true, "name": s(p, "name")});
    f.act = Some(history_act);
    f.server = (s(p, "environmentId").to_string(), s(p, "server").to_string());
    fill_history(&mut f, runs);
    f
}

fn fill_history(f: &mut Form, runs: Option<&[Value]>) {
    let Some(runs) = runs else {
        f.loading = true;
        return;
    };
    f.loading = false;
    if runs.is_empty() {
        f.fields = vec![Field::new("", "", Kind::Note).hint("No runs yet.")];
        return;
    }
    let mut table = Field::new("", "", Kind::Note);
    table.table_head = vec!["STARTED".into(), "OUTCOME".into(), "REPOSITORIES".into(), "OUTPUT".into()];
    table.badge_col = 1;
    table.table_button = "Output".into();
    for r in runs {
        table.table.push(vec![when(s(r, "startedAt")), s(r, "status").to_string(), String::new(), String::new()]);
        table.table_tones.push(badge(s(r, "status")) - 10);
        let mut notes = vec![];
        if !s(r, "error").is_empty() {
            // A refusal reads as the web's explanation.
            notes.push(crate::agentopts::shown(s(r, "error"), &f.server.0, &f.server.1).0);
        }
        let (added, removed) = (strs(&r["added"]), strs(&r["removed"]));
        if !added.is_empty() {
            notes.push(format!("New volumes: {}", added.join(", ")));
        }
        if !removed.is_empty() {
            notes.push(format!("Volumes gone: {}", removed.join(", ")));
        }
        table.table_notes.push(notes.join("\n"));
        let trigger = if s(r, "trigger") == "manual" { "Manual" } else { "Procedure" };
        table.table_details.push(vec![trigger.into(), String::new(), run_lines(r).join("\n"), String::new()]);
    }
    f.data["jobs"] = Value::from(runs.iter().map(|r| Value::from(s(r, "jobId"))).collect::<Vec<_>>());
    f.fields = vec![table];
}

fn history(app: &App, p: &Value) {
    app.open_form(history_form(p, None));
    let Some(client) = app.client() else { return };
    let id = s(p, "id").to_string();
    let title = format!("History of {}", s(p, "name"));
    app.rt.spawn(async move {
        let r = client.call("GET", &wemanageit::path("/api/backup-policies/{id}", &[("id", &id)]), &[], None).await;
        crate::on_ui(move |app, _| {
            {
                let mut slot = app.form.borrow_mut();
                let Some(f) = slot.as_mut().filter(|f| f.title == title) else { return };
                match r {
                    Ok(mut v) => {
                        super::catalog::scrub(&mut v);
                        let runs = v["runs"].as_array().cloned().unwrap_or_default();
                        fill_history(f, Some(&runs));
                    }
                    Err(e) => {
                        f.loading = false;
                        f.error = crate::pages::explain(&e);
                    }
                }
            }
            app.form_paint(true);
        });
    });
}

/// A row's Output: the run's execution, in place of the history.
fn history_act(app: &App, _i: usize, which: usize) {
    let chosen = app
        .form
        .borrow()
        .as_ref()
        .map(|f| (f.data["jobs"].get(which.wrapping_sub(100)).and_then(Value::as_str).unwrap_or("").to_string(), s(&f.data, "name").to_string()));
    let Some((job, name)) = chosen.filter(|c| !c.0.is_empty()) else { return };
    app.close_form();
    app.show_job(&super::backups::job(&job, &format!("Backup {name}")));
}

// ---- Health check (Healthcheck.tsx) ----

fn health_status(st: &Value) -> String {
    let mut l = format!("Pinging {}", s(st, "host"));
    if !s(st, "lastPingAt").is_empty() {
        l += &format!(" · last {} {}", s(st, "lastEvent"), when(s(st, "lastPingAt")));
    }
    if !s(st, "lastError").is_empty() {
        l += &format!(" · {}", s(st, "lastError"));
    }
    l
}

/// The health check's fields for a status: what it pings, the URL box
/// (never filled in) and Send Test Ping and Remove when one is set.
fn health_fields(f: &mut Form, st: &Value) {
    let on = st["configured"] == true;
    let mut status = Field::new("", "", Kind::Note).hint(&health_status(st));
    status.hidden = !on;
    let url = Field::text("url", "Ping URL").placeholder("https://hc-ping.com/…").hint(if on {
        "A ping URL is set and never shown. Enter a new one to replace it."
    } else {
        "The check's ping URL, such as https://hc-ping.com/<uuid>."
    });
    let mut more = Field::new("", "", Kind::Note);
    more.button = "Send Test Ping".into();
    more.button2 = "Remove".into();
    more.hidden = !on;
    f.fields = vec![status, url, more];
    f.data["status"] = st.clone();
}

fn health_form(p: &Value) -> Form {
    let base = wemanageit::path("/api/backup-policies/{id}/healthcheck", &[("id", s(p, "id"))]);
    let mut f = Form::new("bk-health", &format!("Health check of {}", s(p, "name")), "PUT", base, vec![]);
    f.intro = "Each run pings a Healthchecks.io check (or a self-hosted Healthchecks): start when it begins, then success or fail with a summary, under the execution's run ID. A backup interrupted and tried again is only logged, so the check never reports success early; a cancelled run fails it.".into();
    f.cancel = "Close".into();
    f.stay = true;
    f.done = "Saved.".into();
    f.ready = |f| f.get("url").is_some_and(|x| !x.value.trim().is_empty());
    f.answer = Some(|v| {
        HC.with(|h| *h.borrow_mut() = v.clone());
        Ok("Saved.".into())
    });
    f.saved = Some(|app| {
        let st = HC.with(|h| h.borrow().clone());
        health_update(app, st, None);
    });
    f.act = Some(health_act);
    health_fields(&mut f, if p["healthcheck"].is_object() { &p["healthcheck"] } else { &Value::Null });
    f
}

/// Shows a new status (and the notice) in the open health check dialog.
fn health_update(app: &App, mut st: Value, notice: Option<&str>) {
    super::catalog::scrub(&mut st);
    if let Some(f) = app.form.borrow_mut().as_mut().filter(|f| f.title.starts_with("Health check of ")) {
        health_fields(f, &st);
        if let Some(n) = notice {
            f.notice = n.into();
        }
    }
    app.form_paint(true);
}

/// Send Test Ping and Remove, as the web's.
fn health_act(app: &App, _i: usize, which: usize) {
    let Some(base) = app.form.borrow().as_ref().map(|f| f.path.clone()) else { return };
    let Some(client) = app.client() else { return };
    let (method, path, body, done) = if which == 0 {
        ("POST", format!("{base}/test"), None, "Sent a test ping (logged, the check's state is unchanged).")
    } else {
        ("PUT", base, Some(json!({"url": ""})), "Removed.")
    };
    if let Some(f) = app.form.borrow_mut().as_mut() {
        f.busy = true;
        f.error.clear();
        f.notice.clear();
    }
    app.form_paint(false);
    app.rt.spawn(async move {
        let r = client.call(method, &path, &[], body).await;
        crate::on_ui(move |app, _| {
            if let Some(f) = app.form.borrow_mut().as_mut() {
                f.busy = false;
            }
            match r {
                Ok(v) => {
                    health_update(app, v, Some(done));
                    app.load();
                }
                Err(e) => {
                    if let Some(f) = app.form.borrow_mut().as_mut() {
                        f.error = crate::pages::explain(&e);
                    }
                    app.form_paint(true);
                }
            }
        });
    });
}

// ---- The editor (the web's Editor) ----

const KINDS: [(&str, &str); 6] = [
    ("path", "Files and directories"),
    ("volume", "One Docker volume"),
    ("volumes", "Every Docker volume"),
    ("command", "Command output"),
    ("container", "A container (data, configuration, image)"),
    ("machine", "The whole machine (image)"),
];
const KEEPS: [(&str, &str); 6] =
    [("last", "Last"), ("hourly", "Hourly"), ("daily", "Daily"), ("weekly", "Weekly"), ("monthly", "Monthly"), ("yearly", "Yearly")];
const SECTIONS: [&str; 6] = ["General", "Sources", "Destinations", "Schedule & Retention", "Hooks & Consistency", "Review"];

/// A source being edited, with list fields as text (the web's Draft).
#[derive(Clone, Default, Debug)]
struct Src {
    name: String,
    kind: String,
    paths: String,
    volume: String,
    skip: String,
    command: String,
    args: String,
    filename: String,
    timeout: String,
    container: String,
    consistency: String,
    pre: String,
    post: String,
    image: bool,
    mode: String,
    devices: String,
    snapshot: String,
}

impl Src {
    fn of(x: &Value) -> Src {
        let or = |k: &str, d: &str| if s(x, k).is_empty() { d.to_string() } else { s(x, k).to_string() };
        Src {
            name: s(x, "name").into(),
            kind: or("kind", "path"),
            paths: strs(&x["paths"]).join("\n"),
            volume: s(x, "volume").into(),
            skip: strs(&x["skip"]).join("\n"),
            command: s(x, "command").into(),
            args: strs(&x["args"]).join("\n"),
            filename: s(x, "filename").into(),
            timeout: x["timeout"].as_i64().unwrap_or(0).to_string(),
            container: s(x, "container").into(),
            consistency: or("consistency", "pause"),
            pre: strs(&x["preExec"]).join("\n"),
            post: strs(&x["postExec"]).join("\n"),
            image: x["includeImage"] == true,
            mode: or("mode", "filesystem"),
            devices: strs(&x["devices"]).join("\n"),
            snapshot: or("snapshot", "none"),
        }
    }

    /// The source sent, as the web's sourceOf.
    fn sent(&self) -> Value {
        let (name, kind) = (&self.name, &self.kind);
        match kind.as_str() {
            "path" => json!({"name": name, "kind": kind, "paths": lines(&self.paths)}),
            "volume" => json!({"name": name, "kind": kind, "volume": self.volume.trim()}),
            "volumes" => json!({"name": name, "kind": kind, "skip": lines(&self.skip)}),
            "command" => {
                json!({"name": name, "kind": kind, "command": self.command.trim(), "args": lines(&self.args), "filename": self.filename.trim(), "timeout": num(&self.timeout)})
            }
            "container" => {
                let exec = self.consistency == "exec";
                json!({"name": name, "kind": kind, "container": self.container.trim(), "consistency": self.consistency,
                    "preExec": if exec { lines(&self.pre) } else { vec![] }, "postExec": if exec { lines(&self.post) } else { vec![] },
                    "includeImage": self.image, "timeout": if exec { num(&self.timeout) } else { 0 }})
            }
            _ if self.mode == "block" => json!({"name": name, "kind": kind, "mode": "block", "devices": lines(&self.devices), "snapshot": self.snapshot}),
            _ => json!({"name": name, "kind": kind, "mode": "filesystem"}),
        }
    }
}

#[derive(Clone, Debug)]
struct Hook {
    name: String,
    phase: String,
    command: String,
    args: String,
    timeout: String,
    on_failure: String,
}

/// A write-only variable: a saved value is never shown; empty keeps it.
#[derive(Clone, Debug)]
struct Var {
    key: String,
    value: String,
    saved: bool,
}

#[derive(Clone, Default, Debug)]
struct Draft {
    name: String,
    server: String,
    enabled: bool,
    sources: Vec<Src>,
    excludes: String,
    hooks: Vec<Hook>,
    vars: Vec<Var>,
    dests: Vec<String>,
    /// The repository chosen under Add repository.
    pick: String,
    keep: [String; 6],
    /// The retention as read, whose keys the web sends back.
    retention: Value,
    prune: bool,
    recover: bool,
    attempts: String,
    wait: String,
    schedule: String,
    timezone: String,
}

/// Which part of a source a field edits.
#[derive(Clone, Copy, PartialEq, Debug)]
enum S {
    Name,
    Kind,
    Paths,
    Volume,
    Skip,
    Command,
    Filename,
    Args,
    Timeout,
    Container,
    Consistency,
    Pre,
    Post,
    ExecTimeout,
    Image,
    Mode,
    Devices,
    Snapshot,
    MachineNote,
}

#[derive(Clone, Copy, PartialEq, Debug)]
enum H {
    Name,
    Phase,
    Command,
    Args,
    Timeout,
    OnFailure,
}

/// What each field of the editor is.
#[derive(Clone, Copy, PartialEq, Debug)]
enum Id {
    Other,
    Name,
    Server,
    Enabled,
    Src(usize, S),
    RemoveSrc(usize),
    AddSrc,
    Items,
    Excludes,
    Dest(usize),
    AddRepo,
    Keep(usize),
    Prune,
    Recover,
    Attempts,
    Wait,
    Schedule,
    Timezone,
    Hook(usize, H),
    RemoveHook(usize),
    AddHook,
    Var(usize),
    VarValue(usize),
    AddVar,
    Review,
    Locked,
    Preview,
}

/// The editor: the policy edited (None for a new one), what it chooses
/// from, the draft and what the checks answered.
#[derive(Clone)]
struct Ed {
    policy: Option<Value>,
    servers: Vec<(String, String)>,
    repos: Vec<Value>,
    d: Draft,
    ids: Vec<Id>,
    items: Option<Vec<Value>>,
    preview: Option<Value>,
    preview_error: String,
    previewing: bool,
}

fn local_zone() -> String {
    std::env::var("TZ").ok().filter(|z| !z.trim().is_empty()).unwrap_or_else(|| "UTC".into())
}

impl Ed {
    fn new(policy: Option<&Value>, data: &Data) -> Ed {
        let p = policy.cloned().unwrap_or(Value::Null);
        let some = policy.is_some();
        let ret = if p["retention"].is_object() { p["retention"].clone() } else { json!({}) };
        let sources: Vec<Src> = if some {
            p["sources"].as_array().into_iter().flatten().map(Src::of).collect()
        } else {
            vec![Src::of(&json!({"name": "files", "kind": "path", "paths": []}))]
        };
        let d = Draft {
            name: s(&p, "name").into(),
            server: if some { s(&p, "environmentId").into() } else { data.servers.first().map(|x| x.0.clone()).unwrap_or_default() },
            enabled: p["enabled"] != false,
            sources,
            excludes: strs(&p["excludes"]).join("\n"),
            hooks: p["hooks"]
                .as_array()
                .into_iter()
                .flatten()
                .map(|h| Hook {
                    name: s(h, "name").into(),
                    phase: s(h, "phase").into(),
                    command: s(h, "command").into(),
                    args: strs(&h["args"]).join("\n"),
                    timeout: h["timeout"].as_i64().unwrap_or(0).to_string(),
                    on_failure: s(h, "onFailure").into(),
                })
                .collect(),
            vars: strs(&p["envKeys"]).into_iter().map(|key| Var { key, value: String::new(), saved: true }).collect(),
            dests: if some {
                p["destinations"].as_array().into_iter().flatten().map(|x| s(x, "repositoryId").to_string()).collect()
            } else {
                data.repositories.first().map(|r| vec![s(r, "id").to_string()]).unwrap_or_default()
            },
            pick: String::new(),
            keep: KEEPS.map(|(k, _)| ret[k].as_i64().map(|n| n.to_string()).unwrap_or_default()),
            prune: ret["prune"] == true,
            retention: ret,
            recover: p["recovery"].is_object(),
            attempts: p["recovery"]["attempts"].as_i64().unwrap_or(2).to_string(),
            wait: p["recovery"]["waitMinutes"].as_i64().unwrap_or(30).to_string(),
            schedule: if some { s(&p, "schedule").into() } else { "0 2 * * *".into() },
            timezone: if some && !s(&p, "timezone").is_empty() { s(&p, "timezone").into() } else { local_zone() },
        };
        let mut servers = data.servers.clone();
        if some && !d.server.is_empty() && !servers.iter().any(|x| x.0 == d.server) {
            servers.push((d.server.clone(), s(&p, "server").to_string()));
        }
        Ed {
            policy: policy.cloned(),
            servers,
            repos: data.repositories.clone(),
            d,
            ids: vec![],
            items: None,
            preview: None,
            preview_error: String::new(),
            previewing: false,
        }
    }

    fn repo_name(&self, id: &str) -> String {
        self.repos.iter().find(|r| s(r, "id") == id).map(|r| s(r, "name").to_string()).unwrap_or_else(|| id.to_string())
    }

    fn unused(&self) -> Vec<(String, String)> {
        self.repos.iter().filter(|r| !self.d.dests.iter().any(|d| d == s(r, "id"))).map(|r| (s(r, "id").to_string(), s(r, "name").to_string())).collect()
    }

    /// The kept counts that are set: (count, label).
    fn kept(&self) -> Vec<(i64, &'static str)> {
        KEEPS.iter().zip(&self.d.keep).filter(|(_, v)| num(v) > 0).map(|((_, l), v)| (num(v), *l)).collect()
    }

    /// The retention sent: the web's object, or null when nothing is kept.
    fn retention(&self) -> Value {
        if self.kept().is_empty() {
            return Value::Null;
        }
        let mut r = self.d.retention.as_object().cloned().unwrap_or_default();
        for ((k, _), v) in KEEPS.iter().zip(&self.d.keep) {
            if !v.trim().is_empty() || r.contains_key(*k) {
                r.insert(k.to_string(), json!(num(v)));
            }
        }
        if self.d.prune || r.contains_key("prune") {
            r.insert("prune".into(), json!(self.d.prune));
        }
        Value::Object(r)
    }

    /// The body the web's save() sends.
    fn body(&self) -> Value {
        let d = &self.d;
        let mut env = Map::new();
        for v in d.vars.iter().filter(|v| !v.key.trim().is_empty()) {
            env.insert(v.key.trim().to_string(), json!(v.value));
        }
        json!({
            "name": d.name,
            "environmentId": d.server,
            "enabled": d.enabled,
            "sources": d.sources.iter().map(Src::sent).collect::<Vec<_>>(),
            "excludes": lines(&d.excludes),
            "hooks": d.hooks.iter().map(|h| json!({"name": h.name, "phase": h.phase, "command": h.command, "args": lines(&h.args), "timeout": num(&h.timeout), "onFailure": h.on_failure})).collect::<Vec<_>>(),
            "env": env,
            "destinations": d.dests.iter().map(|id| json!({"repositoryId": id})).collect::<Vec<_>>(),
            "retention": self.retention(),
            "recovery": if d.recover { json!({"attempts": num(&d.attempts), "waitMinutes": num(&d.wait)}) } else { Value::Null },
            "schedule": d.schedule,
            "timezone": d.timezone,
            "version": self.policy.as_ref().and_then(|p| p["version"].as_i64()).unwrap_or(0),
        })
    }
}

fn opts(o: &[(&str, &str)]) -> Vec<(String, String)> {
    o.iter().map(|(a, b)| (a.to_string(), b.to_string())).collect()
}
fn note(text: &str) -> Field {
    Field::new("", "", Kind::Note).hint(text)
}
fn heading(label: &str) -> Field {
    let mut f = Field::new("", label, Kind::Note);
    f.item = 2;
    f.setting = label.into();
    f
}
fn legend(label: &str) -> Field {
    let mut f = Field::new("", label, Kind::Note);
    f.item = 6;
    f
}
fn buttons(label: &str, b1: &str, b2: &str) -> Field {
    let mut f = Field::new("", label, Kind::Note);
    f.button = b1.into();
    f.button2 = b2.into();
    f
}
fn multi(label: &str, value: &str, rows: u32) -> Field {
    let mut f = Field::new("", label, Kind::Multi).value(value);
    f.rows = rows;
    f
}
fn select(label: &str, o: Vec<(String, String)>, value: &str) -> Field {
    let mut f = Field::new("", label, Kind::Select(o));
    f.choose(value);
    f
}
fn check(label: &str, on: bool) -> Field {
    let mut f = Field::new("", label, Kind::Check);
    f.on = on;
    f
}
fn number(label: &str, value: &str) -> Field {
    Field::new("", label, Kind::Number).value(value)
}

/// The editor's fields for the draft, each with what it edits.
fn build(ed: &Ed) -> (Vec<Field>, Vec<Id>) {
    let d = &ed.d;
    let mut out: Vec<(Field, Id)> = vec![];
    let mut push = |f: Field, id: Id| out.push((f, id));

    push(heading("General"), Id::Other);
    push(Field::text("", "Name").value(&d.name).required().half(), Id::Name);
    push(select("Server", ed.servers.clone(), &d.server).hint("restic runs here, through its agent started with -backups.").half(), Id::Server);
    push(check("Enabled: runs on its schedule and from Procedures", d.enabled), Id::Enabled);

    push(heading("Sources"), Id::Other);
    push(note("Each source is its own snapshot in every repository. Paths are read as the agent sees them: when it runs in a container, mount them (and /var/lib/docker/volumes for volumes) at the same paths."), Id::Other);
    for (i, x) in d.sources.iter().enumerate() {
        let src = |p: S| Id::Src(i, p);
        push(legend(&format!("Source {}", i + 1)), Id::Other);
        push(Field::text("", "Source name").value(&x.name).required().half(), src(S::Name));
        push(select("Kind", opts(&KINDS), &x.kind).half(), src(S::Kind));
        push(
            multi("Paths", &x.paths, 3)
                .placeholder("/srv/app\n/etc/nginx")
                .hint("Absolute paths on the Server, one per line. With backup mounts on the agent, host paths such as C:/Data too."),
            src(S::Paths),
        );
        push(Field::text("", "Volume").value(&x.volume), src(S::Volume));
        push(multi("Leave out", &x.skip, 2).hint("Volume names to skip, one per line. Volumes added later are included at the next run."), src(S::Skip));
        push(
            Field::text("", "Command")
                .value(&x.command)
                .placeholder("docker")
                .hint("Its standard output is streamed into the snapshot, such as a database dump. Needs -backup-commands.")
                .half(),
            src(S::Command),
        );
        push(Field::text("", "Saved as").value(&x.filename).placeholder("database.sql").half(), src(S::Filename));
        push(multi("Arguments", &x.args, 3).placeholder("exec\npostgres\npg_dumpall\n-U\npostgres").hint("One per line, no shell.").half(), src(S::Args));
        push(number("Timeout (seconds)", &x.timeout).hint("0: no limit.").half(), src(S::Timeout));
        push(
            Field::text("", "Container").value(&x.container).placeholder("postgres-1").required().hint(
                "Its name on the policy's Server. Its volumes, bind mounts, configuration and Compose files are captured together as one recovery point.",
            ),
            src(S::Container),
        );
        let mut c = Field::new(
            "",
            "Consistency",
            Kind::Radio(opts(&[
                ("pause", "Pause for the copy"),
                ("exec", "Run commands inside it"),
                ("stop", "Stop for the copy"),
                ("none", "Copy while it runs"),
            ])),
        );
        c.notes = vec![
            "Freezes the container while its data is copied, then resumes it. No writes land mid-copy; seconds of stall.".into(),
            "Application-consistent: a dump or flush before the copy (needs -backup-commands). Keeps running.".into(),
            "Fully consistent; the container is down for the copy and started again after.".into(),
            "No downtime, crash-consistent at best. For static content.".into(),
        ];
        c.choose(&x.consistency);
        push(c, src(S::Consistency));
        push(
            multi("Before the copy, inside the container", &x.pre, 4)
                .required()
                .placeholder("pg_dumpall\n-U\npostgres\n-f\n/var/lib/postgresql/data/dump.sql")
                .hint("Command and arguments, one per line, no shell. Write the dump onto one of its volumes.")
                .half(),
            src(S::Pre),
        );
        push(
            multi("After the copy", &x.post, 4)
                .placeholder("rm\n/var/lib/postgresql/data/dump.sql")
                .hint("Runs even when the copy fails, such as removing the dump.")
                .half(),
            src(S::Post),
        );
        push(number("Command timeout (seconds)", &x.timeout).hint("0: 300 seconds."), src(S::ExecTimeout));
        push(
            check("Also save the image, for images built locally or from registries that may go away (otherwise restores pull its recorded digest)", x.image),
            src(S::Image),
        );
        let mut m = Field::new("", "Image", Kind::Radio(opts(&[("filesystem", "Every local file system"), ("block", "Whole disks, block by block")])));
        m.notes = vec![
            "Deduplicated file-level image with the partition tables, LVM and bootloader recorded, for bare-metal restores and single files alike. Network and pseudo file systems are left out.".into(),
            "Each device as a raw image. Exact, but files cannot be browsed; in-use disks are crash-consistent unless read through LVM snapshots.".into(),
        ];
        m.choose(&x.mode);
        push(m, src(S::Mode));
        push(multi("Devices", &x.devices, 2).required().placeholder("/dev/vda").hint("Block devices, one per line.").half(), src(S::Devices));
        push(
            select("Read through", opts(&[("none", "The device as it is"), ("lvm", "An LVM snapshot of each logical volume")]), &x.snapshot).half(),
            src(S::Snapshot),
        );
        push(
            note("Needs the agent running as root on the host with -machine-backups; it reads every file on the Server. Restores boot the machine from recovery media (Backups → Recovery)."),
            src(S::MachineNote),
        );
        push(buttons("", "Remove Source", ""), Id::RemoveSrc(i));
    }
    push(buttons("", "Add Source", "Check Sources"), Id::AddSrc);
    push(Field::new("", "", Kind::Note), Id::Items);
    push(multi("Exclude", &d.excludes, 2).hint("restic patterns for files not to back up, one per line, such as *.tmp or /srv/app/cache."), Id::Excludes);

    push(heading("Destinations"), Id::Other);
    push(note("Saved to in this order. Each is a separate copy; one failing does not stop the others, and the run then reports a partial backup."), Id::Other);
    let n = d.dests.len();
    for (i, id) in d.dests.iter().enumerate() {
        let mut f = Field::new("", &format!("{}. {}", i + 1, ed.repo_name(id)), Kind::Note);
        f.button = "Move Up".into();
        f.button2 = "Move Down".into();
        f.button3 = "Remove".into();
        f.button_off = match (i == 0, i + 1 == n) {
            (true, true) => 3,
            (true, false) => 1,
            (false, true) => 2,
            _ => 0,
        };
        push(f, Id::Dest(i));
    }
    let mut choose = vec![(String::new(), "Choose…".to_string())];
    choose.extend(ed.unused());
    let mut add = select("Add repository", choose, &d.pick);
    add.button = "Add".into();
    push(add, Id::AddRepo);

    push(heading("Schedule & Retention"), Id::Other);
    push(legend("Retention"), Id::Other);
    push(note("After each run, keep this many of the policy's snapshots of each source in each repository, and forget the rest. Nothing is forgotten in a repository a source was not saved to, or in append-only and object-locked storage. Leave every field empty to keep everything."), Id::Other);
    for (k, (_, label)) in KEEPS.iter().enumerate() {
        push(number(&format!("Keep {}", label.to_lowercase()), &d.keep[k]).half(), Id::Keep(k));
    }
    push(check("Prune: remove the data only forgotten snapshots used (takes longer, and locks the repository meanwhile)", d.prune), Id::Prune);
    push(legend("Interruptions"), Id::Other);
    push(check("Try again when the connection to the Server is lost during a backup", d.recover), Id::Recover);
    push(number("More attempts", &d.attempts).hint("1–5.").half(), Id::Attempts);
    push(number("Minutes to wait for reconnection", &d.wait).hint("How long each attempt waits for the connection to return.").half(), Id::Wait);
    push(
        note(&format!(
            "Without this, an interrupted backup fails. Restores are never tried again, and neither is anything interrupted by restarting {}.",
            crate::nav::product()
        )),
        Id::Other,
    );
    push(legend("Schedule"), Id::Other);
    push(
        Field::text("", "Cron schedule")
            .value(&d.schedule)
            .hint("Five fields: minute hour day month weekday. Empty: run only manually and from Procedures.")
            .half(),
        Id::Schedule,
    );
    push(Field::text("", "Timezone").value(&d.timezone).half(), Id::Timezone);

    push(heading("Hooks & Consistency"), Id::Other);
    push(legend("Hooks"), Id::Other);
    push(note("Commands on the Server before and after the backups, such as pausing an application. Post hooks always run, with WMI_BACKUP_STATUS set to succeeded, partial or failed. Recovery checks run only in restore tests, on the restored data at WMI_RESTORE_DIR (a path such as /srv/app at WMI_RESTORE_DIR/srv/app), such as importing a database dump into a throwaway container; exiting 0 passes. Needs -backup-commands."), Id::Other);
    for (i, h) in d.hooks.iter().enumerate() {
        let hk = |p: H| Id::Hook(i, p);
        push(legend(&format!("Hook {}", i + 1)), Id::Other);
        push(Field::text("", "Hook name").value(&h.name).half(), hk(H::Name));
        push(
            select(
                "When",
                opts(&[("pre", "Before the backup"), ("post", "After the backup"), ("check", "On restored data, in restore tests (recovery check)")]),
                &h.phase,
            )
            .half(),
            hk(H::Phase),
        );
        push(Field::text("", "Hook command").value(&h.command).half(), hk(H::Command));
        push(multi("Hook arguments", &h.args, 2).hint("One per line.").half(), hk(H::Args));
        push(number("Deadline (seconds)", &h.timeout).half(), hk(H::Timeout));
        push(
            select("If it fails", opts(&[("fail", "Fail"), ("continue", "Report and continue")]), &h.on_failure)
                .hint("Before: stop the backup. After: fail the run.")
                .half(),
            hk(H::OnFailure),
        );
        push(buttons("", "Remove Hook", ""), Id::RemoveHook(i));
    }
    push(buttons("", "Add Hook", ""), Id::AddHook);
    push(legend("Variables for hooks and commands"), Id::Other);
    push(note("Such as database passwords. Values are encrypted, never shown again, kept from restic and replaced with [redacted] in output."), Id::Other);
    for (i, v) in d.vars.iter().enumerate() {
        let mut key = Field::text("", &format!("Variable {} name", i + 1)).value(&v.key).placeholder("NAME");
        key.inline = true;
        key.button = "Remove".into();
        push(key, Id::Var(i));
        let mut value = Field::new("", &format!("Variable {} value", if v.key.is_empty() { (i + 1).to_string() } else { v.key.clone() }), Kind::Secret)
            .value(&v.value)
            .placeholder(if v.saved { "Saved · leave empty to keep" } else { "Value" });
        value.inline = true;
        value.weight = 1.4;
        push(value, Id::VarValue(i));
    }
    push(buttons("", "Add Variable", ""), Id::AddVar);

    push(heading("Review"), Id::Other);
    push(Field::new("", "", Kind::Note), Id::Review);
    push(note("Retention does not forget or prune in append-only or object-locked repositories; those keep every snapshot."), Id::Locked);
    push(note("Saving changes the policy only. Its next run uses this configuration; nothing is backed up or forgotten now."), Id::Other);
    if ed.policy.is_some() {
        push(buttons("", "Preview Retention Now", ""), Id::Preview);
    } else {
        push(note("Retention can be previewed once the policy has been saved and has snapshots."), Id::Preview);
    }
    out.into_iter().unzip()
}

/// Reads what was typed and chosen into the draft.
fn sync(f: &Form, ed: &mut Ed) {
    if ed.ids.len() != f.fields.len() {
        return;
    }
    let ids = ed.ids.clone();
    let d = &mut ed.d;
    for (x, id) in f.fields.iter().zip(ids) {
        let v = x.value.clone();
        match id {
            Id::Name => d.name = v,
            Id::Server => d.server = x.choice().into(),
            Id::Enabled => d.enabled = x.on,
            Id::Src(i, p) => {
                let Some(s) = d.sources.get_mut(i) else { continue };
                match p {
                    S::Name => s.name = v,
                    S::Kind => s.kind = x.choice().into(),
                    S::Paths => s.paths = v,
                    S::Volume => s.volume = v,
                    S::Skip => s.skip = v,
                    S::Command => s.command = v,
                    S::Filename => s.filename = v,
                    S::Args => s.args = v,
                    S::Timeout if s.kind == "command" => s.timeout = v,
                    S::ExecTimeout if s.kind == "container" => s.timeout = v,
                    S::Container => s.container = v,
                    S::Consistency => s.consistency = x.choice().into(),
                    S::Pre => s.pre = v,
                    S::Post => s.post = v,
                    S::Image => s.image = x.on,
                    S::Mode => s.mode = x.choice().into(),
                    S::Devices => s.devices = v,
                    S::Snapshot => s.snapshot = x.choice().into(),
                    _ => {}
                }
            }
            Id::Excludes => d.excludes = v,
            Id::AddRepo => d.pick = x.choice().into(),
            Id::Keep(k) => d.keep[k] = v,
            Id::Prune => d.prune = x.on,
            Id::Recover => d.recover = x.on,
            Id::Attempts => d.attempts = v,
            Id::Wait => d.wait = v,
            Id::Schedule => d.schedule = v,
            Id::Timezone => d.timezone = v,
            Id::Hook(i, p) => {
                let Some(h) = d.hooks.get_mut(i) else { continue };
                match p {
                    H::Name => h.name = v,
                    H::Phase => h.phase = x.choice().into(),
                    H::Command => h.command = v,
                    H::Args => h.args = v,
                    H::Timeout => h.timeout = v,
                    H::OnFailure => h.on_failure = x.choice().into(),
                }
            }
            // A saved variable's name stays: only its value can change.
            Id::Var(i) => {
                if let Some(r) = d.vars.get_mut(i).filter(|r| !r.saved) {
                    r.key = v;
                }
            }
            Id::VarValue(i) => {
                if let Some(r) = d.vars.get_mut(i) {
                    r.value = v;
                }
            }
            _ => {}
        }
    }
}

/// Whether a source's field shows for its kind.
fn shows(x: &Src, p: S) -> bool {
    let k = x.kind.as_str();
    match p {
        S::Name | S::Kind => true,
        S::Paths => k == "path",
        S::Volume => k == "volume",
        S::Skip => k == "volumes",
        S::Command | S::Filename | S::Args | S::Timeout => k == "command",
        S::Container | S::Consistency | S::Image => k == "container",
        S::Pre | S::Post | S::ExecTimeout => k == "container" && x.consistency == "exec",
        S::Mode | S::MachineNote => k == "machine",
        S::Devices | S::Snapshot => k == "machine" && x.mode == "block",
    }
}

/// The review's facts, as the web's.
fn facts(ed: &Ed) -> Vec<(&'static str, String)> {
    let d = &ed.d;
    let kept = ed.kept();
    vec![
        ("Server", ed.servers.iter().find(|x| x.0 == d.server).map(|x| x.1.clone()).unwrap_or_else(|| "Choose a Server".into())),
        ("Sources", d.sources.iter().map(|x| if x.name.is_empty() { "unnamed" } else { x.name.as_str() }).collect::<Vec<_>>().join(", ")),
        ("Destinations", {
            let l: Vec<String> = d.dests.iter().enumerate().map(|(i, id)| format!("{}. {}", i + 1, ed.repo_name(id))).collect();
            if l.is_empty() {
                "None: add at least one".into()
            } else {
                l.join(", ")
            }
        }),
        ("Schedule", if d.schedule.is_empty() { "Manual and Procedures only".into() } else { format!("{} ({})", d.schedule, d.timezone) }),
        ("Retention", {
            if kept.is_empty() {
                "Keeps every snapshot".into()
            } else {
                kept.iter().map(|(n, l)| format!("{n} {}", l.to_lowercase())).collect::<Vec<_>>().join(", ") + if d.prune { ", then prune" } else { "" }
            }
        }),
        ("Hooks", if d.hooks.is_empty() { "None".into() } else { d.hooks.iter().map(|h| format!("{} ({})", h.name, h.phase)).collect::<Vec<_>>().join(", ") }),
        ("Interrupted runs", if d.recover { format!("{} more attempts, waiting {} minutes each", d.attempts, d.wait) } else { "Fail".into() }),
    ]
}

/// What shows, the review and what the checks answered.
fn refresh(f: &mut Form, ed: &Ed) {
    if ed.ids.len() != f.fields.len() {
        return;
    }
    let d = &ed.d;
    let locked = d.dests.iter().any(|id| ed.repos.iter().any(|r| s(r, "id") == id && !s(r, "immutability").is_empty()));
    for (x, id) in f.fields.iter_mut().zip(&ed.ids) {
        x.hidden = match *id {
            Id::Src(i, p) => d.sources.get(i).is_some_and(|s| !shows(s, p)),
            Id::RemoveSrc(_) => d.sources.len() <= 1,
            Id::Items => ed.items.is_none(),
            Id::AddRepo => ed.unused().is_empty(),
            Id::Attempts | Id::Wait => !d.recover,
            Id::Locked => !(locked && !ed.kept().is_empty()),
            _ => false,
        };
        match *id {
            Id::AddSrc => x.button_off = if d.server.is_empty() { 2 } else { 0 },
            Id::Items => {
                let items = ed.items.clone().unwrap_or_default();
                x.table = vec![];
                x.table_tones = vec![];
                for it in &items {
                    let left = s(it, "reason") == "Left out by the policy";
                    let (word, tone) = if it["protected"] == true {
                        ("Protected", 1)
                    } else if left {
                        ("Left out", 0)
                    } else {
                        ("Skipped", 2)
                    };
                    let mut about = s(it, "source").to_string();
                    if !s(it, "reason").is_empty() {
                        let name = ed.servers.iter().find(|x| x.0 == d.server).map(|x| x.1.as_str()).unwrap_or("");
                        about += &format!(" · {}", crate::agentopts::shown(s(it, "reason"), &d.server, name).0);
                    }
                    x.table.push(vec![word.into(), s(it, "target").into(), about]);
                    x.table_tones.push(tone);
                }
                x.badge_col = 0;
                x.rows = 2;
            }
            Id::Review => {
                x.table = facts(ed).into_iter().map(|(k, v)| vec![k.to_string(), v]).collect();
            }
            Id::Preview if ed.policy.is_some() => {
                x.button = if ed.previewing { "Asking the Server…".into() } else { "Preview Retention Now".into() };
                x.button_off = if ed.previewing { 1 } else { 0 };
                x.error = ed.preview_error.clone();
                preview_table(x, ed.preview.as_ref());
            }
            _ => {}
        }
    }
}

/// The retention preview as the web's list: each repository, what it
/// keeps and would forget.
fn preview_table(x: &mut Field, p: Option<&Value>) {
    x.table = vec![];
    x.table_tones = vec![];
    x.table_details = vec![];
    let Some(p) = p else { return };
    x.badge_col = 1;
    for d in p["destinations"].as_array().into_iter().flatten() {
        let (keep, remove) = (d["keep"].as_array().cloned().unwrap_or_default(), d["remove"].as_array().cloned().unwrap_or_default());
        let (word, tone, detail) = if !s(d, "error").is_empty() {
            (s(d, "error").to_string(), 3, String::new())
        } else if !s(d, "reason").is_empty() {
            (s(d, "reason").to_string(), 0, String::new())
        } else {
            let held = keep.iter().filter(|k| k["held"] == true).count();
            let word = format!("Keeps {}{}, would forget {}", keep.len(), if held > 0 { format!(" ({held} held)") } else { String::new() }, remove.len());
            let detail = if remove.is_empty() {
                String::new()
            } else {
                let times: Vec<String> = remove.iter().take(5).map(|r| when(s(r, "time"))).collect();
                format!(
                    "Forgets snapshots from {}{}. {}",
                    times.join(", "),
                    if remove.len() > 5 { format!(" and {} more", remove.len() - 5) } else { String::new() },
                    if p["prune"] == true { "Their data is pruned in the same run." } else { "Their data stays in the repository until a prune." }
                )
            };
            (word, if remove.is_empty() { 1 } else { 2 }, detail)
        };
        x.table.push(vec![s(d, "name").to_string(), word]);
        x.table_tones.push(tone);
        x.table_details.push(vec![detail, String::new()]);
    }
}

fn with_ed<R>(f: impl FnOnce(&mut Ed) -> R) -> Option<R> {
    ED.with(|e| e.borrow_mut().as_mut().map(f))
}

fn adjust(f: &mut Form) {
    with_ed(|ed| {
        sync(f, ed);
        refresh(f, ed);
    });
}

/// Builds the fields again after one is added, removed or moved.
fn rebuild(f: &mut Form, ed: &mut Ed) {
    let (fields, ids) = build(ed);
    f.fields = fields;
    ed.ids = ids;
    refresh(f, ed);
}

/// The editor's buttons: add, remove and move run here; Check Sources and
/// Preview Retention ask Core.
fn editor_act(app: &App, i: usize, which: usize) {
    let Some(id) = with_ed(|ed| ed.ids.get(i).copied()).flatten() else { return };
    match (id, which) {
        (Id::AddSrc, 1) => return check_sources(app),
        (Id::Preview, _) => return preview(app),
        _ => {}
    }
    {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        with_ed(|ed| {
            sync(f, ed);
            let d = &mut ed.d;
            match (id, which) {
                (Id::RemoveSrc(k), _) if k < d.sources.len() => {
                    d.sources.remove(k);
                }
                (Id::AddSrc, _) => d.sources.push(Src::of(&json!({"name": format!("source-{}", d.sources.len() + 1), "kind": "path"}))),
                (Id::Dest(k), 0) if k > 0 => d.dests.swap(k, k - 1),
                (Id::Dest(k), 1) if k + 1 < d.dests.len() => d.dests.swap(k, k + 1),
                (Id::Dest(k), 2) if k < d.dests.len() => {
                    d.dests.remove(k);
                }
                (Id::AddRepo, _) if !d.pick.is_empty() => {
                    let pick = std::mem::take(&mut d.pick);
                    d.dests.push(pick);
                }
                (Id::RemoveHook(k), _) if k < d.hooks.len() => {
                    d.hooks.remove(k);
                }
                (Id::AddHook, _) => d.hooks.push(Hook {
                    name: format!("hook-{}", d.hooks.len() + 1),
                    phase: "pre".into(),
                    command: String::new(),
                    args: String::new(),
                    timeout: "300".into(),
                    on_failure: "fail".into(),
                }),
                (Id::Var(k), _) if k < d.vars.len() => {
                    d.vars.remove(k);
                }
                (Id::AddVar, _) => d.vars.push(Var { key: String::new(), value: String::new(), saved: false }),
                _ => {}
            }
            rebuild(f, ed);
        });
    }
    app.form_paint(true);
}

/// Check Sources: what each source would back up on the Server now.
fn check_sources(app: &App) {
    let Some(client) = app.client() else { return };
    let body = {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        let Some(body) = with_ed(|ed| {
            sync(f, ed);
            ed.items = None;
            refresh(f, ed);
            json!({"environmentId": ed.d.server, "sources": ed.d.sources.iter().map(Src::sent).collect::<Vec<_>>(), "excludes": lines(&ed.d.excludes)})
        }) else {
            return;
        };
        f.busy = true;
        body
    };
    app.form_paint(true);
    app.rt.spawn(async move {
        let r = client.call("POST", "/api/backup-policies/preview", &[], Some(body)).await;
        crate::on_ui(move |app, _| {
            {
                let mut slot = app.form.borrow_mut();
                let Some(f) = slot.as_mut().filter(|f| f.data["editor"] == true) else { return };
                f.busy = false;
                with_ed(|ed| {
                    match r {
                        Ok(mut v) => {
                            super::catalog::scrub(&mut v);
                            ed.items = Some(v.as_array().cloned().unwrap_or_default());
                            f.error.clear();
                        }
                        Err(e) => f.error = crate::pages::explain(&e),
                    }
                    refresh(f, ed);
                });
            }
            app.form_paint(true);
        });
    });
}

/// Preview Retention Now: what the draft retention would keep and forget
/// in each repository now, without changing anything.
fn preview(app: &App) {
    let Some(client) = app.client() else { return };
    let request = {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        with_ed(|ed| {
            let id = s(ed.policy.as_ref()?, "id").to_string();
            sync(f, ed);
            ed.previewing = true;
            ed.preview = None;
            refresh(f, ed);
            Some((wemanageit::path("/api/backup-policies/{id}/retention-preview", &[("id", &id)]), json!({"retention": ed.retention()})))
        })
        .flatten()
    };
    let Some((path, body)) = request else { return };
    app.form_paint(true);
    app.rt.spawn(async move {
        let r = client.call("POST", &path, &[], Some(body)).await;
        crate::on_ui(move |app, _| {
            {
                let mut slot = app.form.borrow_mut();
                let Some(f) = slot.as_mut().filter(|f| f.data["editor"] == true) else { return };
                with_ed(|ed| {
                    ed.previewing = false;
                    match r {
                        Ok(mut v) => {
                            super::catalog::scrub(&mut v);
                            ed.preview = Some(v);
                            ed.preview_error.clear();
                        }
                        Err(e) => ed.preview_error = crate::pages::explain(&e),
                    }
                    refresh(f, ed);
                });
            }
            app.form_paint(true);
        });
    });
}

/// After saving: Core's warnings go over the list, as the web's notice.
fn saved_answer(v: &Value) -> Result<String, String> {
    let w = strs(&v["warnings"]);
    WARNINGS.with(|x| *x.borrow_mut() = w.clone());
    Ok(if w.is_empty() { "Policy saved.".into() } else { w.join(" ") })
}

/// New Policy (None) or Edit: the web's Editor.
fn editor(policy: Option<&Value>, data: &Data) -> Form {
    let mut ed = Ed::new(policy, data);
    let (title, method, path, meta) = match policy {
        Some(p) => (
            format!("Edit {}", s(p, "name")),
            "PUT",
            wemanageit::path("/api/backup-policies/{id}", &[("id", s(p, "id"))]),
            format!("Version {} · changes apply from the next run", p["version"].as_i64().unwrap_or(0)),
        ),
        None => (
            "New Backup Policy".to_string(),
            "POST",
            "/api/backup-policies".to_string(),
            "Nothing runs until you save and the schedule or a Procedure starts it".to_string(),
        ),
    };
    let mut f = Form::new("backup-policy", &title, method, path, vec![]);
    f.intro = meta;
    f.wide = true;
    f.submit = "Save Policy".into();
    f.index = vec![(String::new(), SECTIONS.iter().map(|x| x.to_string()).collect())];
    f.data = json!({"editor": true});
    f.adjust = adjust;
    f.shape = |f, b| {
        if let Some(body) = ED.with(|e| {
            e.borrow().as_ref().map(|ed| {
                let mut ed = ed.clone();
                sync(f, &mut ed);
                ed.body()
            })
        }) {
            *b = body;
        }
    };
    f.ready = |f| f.get("Server").is_some_and(|x| !x.choice().is_empty()) && ED.with(|e| e.borrow().as_ref().is_some_and(|ed| !ed.d.dests.is_empty()));
    f.answer = Some(saved_answer);
    f.act = Some(editor_act);
    let (fields, ids) = build(&ed);
    f.fields = fields;
    ed.ids = ids;
    refresh(&mut f, &ed);
    WARNINGS.with(|w| w.borrow_mut().clear());
    ED.with(|e| *e.borrow_mut() = Some(ed));
    f
}

// ---- The web harness ----

fn demo_data() -> (Data, Vec<(String, Vec<Value>)>) {
    let now = super::now();
    let ago = |x: i64| super::oncall::stamp(now - x);
    let ahead = |x: i64| super::oncall::stamp(now + x);
    // The harness's bkRun: (name, status, bytes added, kept, forgot, error).
    let run = |id: &str, trigger: &str, status: &str, error: &str, started: i64, dur: i64, dests: &[(&str, &str, i64, i64, usize, &str)]| -> Value {
        let dests: Vec<Value> = dests
            .iter()
            .map(|(name, st, bytes, kept, forgot, err)| {
                let failed = *st == "failed";
                json!({"name": name, "status": st, "error": err,
                    "snapshots": if failed { json!([]) } else { json!([{"status": "saved", "bytesAdded": bytes}]) },
                    "retention": if failed { json!({"status": "skipped", "reason": "the backup failed", "kept": 0, "forgotten": []}) }
                        else { json!({"status": "applied", "kept": kept, "forgotten": (0..*forgot).map(|i| format!("f{i}")).collect::<Vec<_>>(), "pruned": *forgot > 0}) }})
            })
            .collect();
        json!({"id": id, "jobId": format!("jb-{id}"), "trigger": trigger, "status": status, "error": error, "startedAt": ago(started), "finishedAt": ago(started - dur),
            "added": [], "removed": [], "result": {"destinations": dests}})
    };
    const H: i64 = 3600;
    let both = |a: i64, ka: i64, fa: usize, b: i64, kb: i64, fb: usize| [("nas-local", "succeeded", a, ka, fa, ""), ("B2 offsite", "succeeded", b, kb, fb, "")];
    let r11 = run("r11", "procedure", "succeeded", "", 5 * H, 640, &both(512_000_000, 23, 1, 512_000_000, 23, 0));
    let r21 =
        run("r21", "procedure", "failed", "repository is locked by another process", 9 * H, 20, &[("B2 offsite", "failed", 0, 0, 0, "repository is locked")]);
    let r31 = run("r31", "manual", "succeeded", "", 26 * H, 300, &[("nas-local", "succeeded", 88_000_000, 6, 0, "")]);
    let policies = vec![
        json!({"id": "bp1", "name": "Media library", "environmentId": "e1", "server": "nas-01", "enabled": true,
            "sources": [{"name": "media", "kind": "path", "paths": ["/srv/media/library", "/srv/media/photos"]}, {"name": "jellyfin", "kind": "container", "container": "jellyfin", "consistency": "pause", "includeImage": true, "preExec": [], "postExec": [], "timeout": 0}],
            "excludes": ["*.tmp", "**/.cache"], "hooks": [], "retention": {"daily": 7, "weekly": 4, "monthly": 12, "prune": true}, "recovery": {"attempts": 2, "waitMinutes": 30}, "envKeys": [],
            "destinations": [{"repositoryId": "br1", "name": "nas-local"}, {"repositoryId": "br2", "name": "B2 offsite"}], "schedule": "0 2 * * *", "timezone": "Europe/London", "nextRun": ahead(14 * H),
            "lastRun": r11, "healthcheck": {"configured": true, "host": "hc-ping.com", "lastEvent": "success", "lastPingAt": ago(5 * H - 640), "lastError": ""}, "version": 4}),
        json!({"id": "bp2", "name": "App databases", "environmentId": "e2", "server": "media-02", "enabled": true,
            "sources": [{"name": "postgres", "kind": "container", "container": "postgres", "consistency": "exec", "preExec": ["pg_dumpall -U postgres -f /var/lib/postgresql/dump.sql"], "postExec": ["rm /var/lib/postgresql/dump.sql"], "includeImage": false, "timeout": 600}, {"name": "redis", "kind": "volume", "volume": "redis_data"}],
            "excludes": [], "hooks": [{"name": "redis-save", "phase": "pre", "command": "docker", "args": ["exec", "redis", "redis-cli", "SAVE"], "timeout": 60, "onFailure": "continue"}], "retention": {"last": 4, "daily": 14, "weekly": 8, "prune": true}, "recovery": {"attempts": 3, "waitMinutes": 15}, "envKeys": ["PGUSER"],
            "destinations": [{"repositoryId": "br2", "name": "B2 offsite"}], "schedule": "0 */6 * * *", "timezone": "Europe/London", "nextRun": ahead(3 * H),
            "lastRun": r21, "healthcheck": {"configured": true, "host": "hc.lan", "lastEvent": "fail", "lastPingAt": ago(9 * H - 20), "lastError": ""}, "version": 7}),
        json!({"id": "bp3", "name": "Docker volumes", "environmentId": "e1", "server": "nas-01", "enabled": true,
            "sources": [{"name": "volumes", "kind": "volumes", "skip": ["old_cache"]}, {"name": "system", "kind": "machine", "mode": "filesystem"}],
            "excludes": [], "hooks": [], "retention": {"last": 10, "prune": false}, "recovery": null, "envKeys": [],
            "destinations": [{"repositoryId": "br1", "name": "nas-local"}], "schedule": "", "timezone": "Europe/London", "nextRun": null,
            "lastRun": r31, "healthcheck": null, "version": 2}),
    ];
    let runs = vec![
        (
            "bp1".to_string(),
            vec![
                policies[0]["lastRun"].clone(),
                run("r10", "procedure", "succeeded", "", 29 * H, 702, &both(431_000_000, 23, 1, 431_000_000, 23, 1)),
                run(
                    "r09",
                    "procedure",
                    "partial",
                    "B2 offsite: connection reset",
                    53 * H,
                    1210,
                    &[("nas-local", "succeeded", 610_000_000, 23, 0, ""), ("B2 offsite", "failed", 0, 0, 0, "connection reset by peer")],
                ),
                run("r08", "manual", "succeeded", "", 70 * H, 655, &both(120_000_000, 22, 0, 120_000_000, 22, 0)),
            ],
        ),
        (
            "bp2".to_string(),
            vec![
                policies[1]["lastRun"].clone(),
                run(
                    "r20",
                    "procedure",
                    "failed",
                    "repository is locked by another process",
                    15 * H,
                    18,
                    &[("B2 offsite", "failed", 0, 0, 0, "repository is locked")],
                ),
                run("r19", "procedure", "succeeded", "", 72 * H, 95, &[("B2 offsite", "succeeded", 36_000_000, 40, 2, "")]),
            ],
        ),
        (
            "bp3".to_string(),
            vec![policies[2]["lastRun"].clone(), run("r30", "manual", "succeeded", "", 8 * 86_400, 280, &[("nas-local", "succeeded", 940_000_000, 5, 0, "")])],
        ),
    ];
    let repositories = vec![
        json!({"id": "br1", "name": "nas-local", "kind": "local", "enabled": true, "immutability": "", "envKeys": [], "policies": 2, "snapshots": 126}),
        json!({"id": "br2", "name": "B2 offsite", "kind": "s3", "enabled": true, "immutability": "object-lock", "envKeys": ["AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"], "policies": 2, "snapshots": 88}),
    ];
    let servers = vec![("e1".to_string(), "nas-01".to_string()), ("e2".to_string(), "media-02".to_string())];
    (Data { policies, repositories, servers }, runs)
}

/// The web harness's policies; `which` names a dialog or editor to open
/// over them ("" for none).
pub fn demo(_st: &AppState, _which: &str) -> Data {
    demo_data().0
}

/// After the demo tab is drawn: opens what `which` names: "new" (the
/// editor for a new policy), "edit" (Media library's editor), "history"
/// (Media library's runs) or "health" (its health check).
pub fn demo_after(st: &AppState, which: &str) {
    let (d, runs) = demo_data();
    let media = &d.policies[0];
    let mut f = match which {
        "new" => editor(None, &d),
        "edit" => editor(Some(media), &d),
        "history" => history_form(media, runs.iter().find(|r| r.0 == "bp1").map(|r| r.1.as_slice())),
        "health" => health_form(media),
        _ => return,
    };
    (f.adjust)(&mut f);
    crate::forms::paint(st, &f, true);
    st.set_form_open(true);
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn describes_sources_as_the_web() {
        let (d, _) = demo_data();
        let words: Vec<String> = d.policies.iter().flat_map(|p| p["sources"].as_array().cloned().unwrap_or_default()).map(|x| describe(&x)).collect();
        assert_eq!(
            words,
            [
                "/srv/media/library, /srv/media/photos",
                "container jellyfin with its image, paused for the copy",
                "container postgres, with commands inside it",
                "volume redis_data",
                "every volume except old_cache",
                "every local file system and the disk layout",
            ]
        );
        assert_eq!(
            describe(&json!({"kind": "machine", "mode": "block", "devices": ["/dev/vda"], "snapshot": "lvm"})),
            "disk images of /dev/vda through LVM snapshots"
        );
        assert_eq!(describe(&json!({"kind": "command", "command": "docker", "filename": "db.sql"})), "docker → db.sql");
    }

    #[test]
    fn saves_the_body_the_web_sends() {
        let (d, _) = demo_data();
        let ed = Ed::new(Some(&d.policies[1]), &d);
        let b = ed.body();
        assert_eq!(
            b,
            json!({
                "name": "App databases", "environmentId": "e2", "enabled": true,
                "sources": [
                    {"name": "postgres", "kind": "container", "container": "postgres", "consistency": "exec", "preExec": ["pg_dumpall -U postgres -f /var/lib/postgresql/dump.sql"], "postExec": ["rm /var/lib/postgresql/dump.sql"], "includeImage": false, "timeout": 600},
                    {"name": "redis", "kind": "volume", "volume": "redis_data"}],
                "excludes": [],
                "hooks": [{"name": "redis-save", "phase": "pre", "command": "docker", "args": ["exec", "redis", "redis-cli", "SAVE"], "timeout": 60, "onFailure": "continue"}],
                "env": {"PGUSER": ""},
                "destinations": [{"repositoryId": "br2"}],
                "retention": {"last": 4, "daily": 14, "weekly": 8, "prune": true},
                "recovery": {"attempts": 3, "waitMinutes": 15},
                "schedule": "0 */6 * * *", "timezone": "Europe/London", "version": 7
            })
        );
        // A new policy: the web's defaults; nothing kept sends null.
        let n = Ed::new(None, &d).body();
        assert_eq!(n["sources"], json!([{"name": "files", "kind": "path", "paths": []}]));
        assert_eq!(n["destinations"], json!([{"repositoryId": "br1"}]));
        assert_eq!((n["retention"].clone(), n["recovery"].clone(), n["version"].clone()), (Value::Null, Value::Null, json!(0)));
        assert_eq!(n["schedule"], "0 2 * * *");
    }

    #[test]
    fn edits_reach_the_body() {
        let (d, _) = demo_data();
        let mut ed = Ed::new(Some(&d.policies[0]), &d);
        let (mut fields, ids) = build(&ed);
        ed.ids = ids.clone();
        let at = |id: Id| ids.iter().position(|x| *x == id).unwrap();
        fields[at(Id::Src(1, S::Kind))].choose("machine");
        fields[at(Id::Src(1, S::Mode))].choose("block");
        fields[at(Id::Src(1, S::Devices))].value = "/dev/vda\n\n/dev/vdb".into();
        fields[at(Id::Keep(2))].value = String::new();
        let mut f = Form::new("t", "T", "PUT", "/x", fields);
        f.fields[at(Id::Recover)].on = false;
        sync(&f, &mut ed);
        let b = ed.body();
        assert_eq!(b["sources"][1], json!({"name": "jellyfin", "kind": "machine", "mode": "block", "devices": ["/dev/vda", "/dev/vdb"], "snapshot": "none"}));
        assert_eq!(b["retention"], json!({"daily": 0, "weekly": 4, "monthly": 12, "prune": true}));
        assert_eq!(b["recovery"], Value::Null);
        refresh(&mut f, &ed);
        assert!(!f.fields[at(Id::Src(1, S::Devices))].hidden && f.fields[at(Id::Src(1, S::Container))].hidden);
    }

    #[test]
    fn history_reads_as_the_web() {
        let (_, runs) = demo_data();
        let r = &runs[0].1[2];
        assert_eq!(run_lines(r), ["nas-local: succeeded, 581.7 MiB added, kept 23, forgot 0", "B2 offsite: failed, 0 B added, retention skipped"]);
    }
}
