//! Backups' Repositories tab as the web's (web/src/modules/backups/
//! Repositories.tsx): the toolbar with Sync All and Add Repository, the
//! repositories table, Queue and Catalog Sync, and Bandwidth with its
//! limits, a limit's form and the Effective Limits (Bandwidth.tsx). The
//! editor (every backend's fields, write-only credentials and variables as
//! Variables.tsx), Measure, Sync, Check Integrity, Check Schedule, Restore,
//! Keys (Keys.tsx), Replication (Replication.tsx), Import and Test are
//! dialogs here. Deleting a repository, revoking a key, removing a limit and
//! revealing a password stay in the browser.

use std::rc::Rc;
use std::sync::Mutex;

use serde_json::{json, Map, Value};
use wemanageit::Client;

use super::backups::Page;
use super::Ops;
use crate::forms::{Field as F, Form, Kind};
use crate::kube::{one, row, sec, t, Cx};
use crate::{App, AppState, KCell, KLine, KMenu, KRow, KSec};

/// What the tab reads. Each answer fails on its own, as the web's panels.
#[derive(Clone, Default)]
pub struct Data {
    pub repositories: Vec<Value>,
    /// Why the repositories could not be read ("" when they were).
    pub error: String,
    /// Queue and Catalog Sync, or why it could not be read.
    pub settings: Option<Value>,
    pub settings_error: String,
    /// Bandwidth: the limits set and which applies to each repository.
    pub limits: Vec<Value>,
    pub effective: Vec<Value>,
    pub limits_error: String,
    /// Every Server, as the web's /environments.
    pub environments: Vec<Value>,
    pub policies: Vec<Value>,
}

/// What is being typed or chosen on the tab, and what the last action
/// said, kept across reloads.
#[derive(Clone)]
struct Panel {
    notice: String,
    error: String,
    minutes: Option<String>,
    hours: Option<String>,
    queue_notice: String,
    queue_error: String,
    scope: usize,
    target: String,
    upload: String,
    download: String,
    limit_notice: String,
    limit_error: String,
    preview_env: String,
    preview_policy: String,
}

impl Default for Panel {
    fn default() -> Panel {
        Panel {
            notice: String::new(),
            error: String::new(),
            minutes: None,
            hours: None,
            queue_notice: String::new(),
            queue_error: String::new(),
            scope: 0,
            target: String::new(),
            upload: "0".into(),
            download: "0".into(),
            limit_notice: String::new(),
            limit_error: String::new(),
            preview_env: String::new(),
            preview_policy: String::new(),
        }
    }
}

static PANEL: Mutex<Option<Panel>> = Mutex::new(None);
/// The job a dialog queued: its label (set when the dialog opens) and id
/// (set from Core's answer), followed once the dialog closes.
static JOB: Mutex<(String, String)> = Mutex::new((String::new(), String::new()));

fn panel() -> Panel {
    PANEL.lock().ok().and_then(|p| p.clone()).unwrap_or_default()
}

fn set_panel(f: impl FnOnce(&mut Panel)) {
    if let Ok(mut slot) = PANEL.lock() {
        f(slot.get_or_insert_with(Panel::default));
    }
}

fn s<'a>(v: &'a Value, k: &str) -> &'a str {
    v[k].as_str().unwrap_or("")
}
fn n(v: &Value, k: &str) -> i64 {
    v[k].as_i64().or_else(|| v[k].as_f64().map(|f| f as i64)).unwrap_or(0)
}
fn arr(v: &Value, k: &str) -> Vec<Value> {
    v[k].as_array().cloned().unwrap_or_default()
}
fn strs(v: &Value) -> Vec<String> {
    v.as_array().into_iter().flatten().filter_map(|x| x.as_str().map(String::from)).collect()
}

/// The web's toLocaleString and toLocaleDateString.
fn stamp(t: &str) -> String {
    crate::rows::short_time(t)
}
fn day(t: &str) -> String {
    let full = stamp(t);
    full.split(", ").next().unwrap_or("").to_string()
}

/// 20480 as 20,480 (the web's toLocaleString of a number).
fn grouped(x: i64) -> String {
    let digits = x.abs().to_string();
    let mut out = String::new();
    for (i, c) in digits.chars().enumerate() {
        if i > 0 && (digits.len() - i) % 3 == 0 {
            out.push(',');
        }
        out.push(c);
    }
    if x < 0 {
        format!("-{out}")
    } else {
        out
    }
}

// ---- Reading ----

/// The name of the shared value a repository's password comes from is not
/// a secret, but its field name reads as one: keep it under another name
/// before scrubbing.
fn keep_names(v: &mut Value) {
    if let Some(a) = v.as_array_mut() {
        for o in a.iter_mut().filter_map(Value::as_object_mut) {
            if let Some(name) = o.get("passwordSecret").cloned() {
                o.insert("passwordSharedName".into(), name);
            }
        }
    }
}

fn list(v: wemanageit::Result<Value>, at: Option<&str>) -> Result<Vec<Value>, String> {
    match v {
        Ok(mut v) => {
            super::catalog::scrub(&mut v);
            if let Some(k) = at.filter(|k| v.get(*k).is_some()) {
                v = v[k].take();
            }
            Ok(v.as_array().cloned().unwrap_or_default())
        }
        Err(e) => Err(crate::pages::explain(&e)),
    }
}

pub async fn fetch(client: &Client) -> wemanageit::Result<Data> {
    let p = panel();
    let mut q: Vec<(&str, &str)> = vec![];
    if !p.preview_env.is_empty() {
        q.push(("environmentId", &p.preview_env));
        if !p.preview_policy.is_empty() {
            q.push(("policyId", &p.preview_policy));
        }
    }
    let (r, st, l, e, pol) = tokio::join!(
        client.call("GET", "/api/backup-repositories", &[], None),
        client.call("GET", "/api/backup-repositories/settings", &[], None),
        client.call("GET", "/api/backup-limits", &q, None),
        client.call("GET", "/api/environments", &[], None),
        client.call("GET", "/api/backup-policies", &[], None),
    );
    let mut d = Data::default();
    match r.map(|mut v| {
        keep_names(&mut v);
        v
    }) {
        r @ Ok(_) => d.repositories = list(r, None).unwrap_or_default(),
        Err(e) => d.error = crate::pages::explain(&e),
    }
    match st {
        Ok(mut v) => {
            super::catalog::scrub(&mut v);
            d.settings = Some(v);
        }
        Err(e) => d.settings_error = crate::pages::explain(&e),
    }
    match l {
        Ok(mut v) => {
            super::catalog::scrub(&mut v);
            d.limits = arr(&v, "limits");
            d.effective = arr(&v, "effective");
        }
        Err(e) => d.limits_error = crate::pages::explain(&e),
    }
    d.environments = list(e, Some("environments")).unwrap_or_default();
    d.policies = list(pol, None).unwrap_or_default();
    Ok(d)
}

/// The Servers policies, tests and maintenance run on: (id, name).
fn servers(d: &Data) -> Vec<(String, String)> {
    d.environments
        .iter()
        .filter(|x| s(x, "kind") == "docker" && s(x, "endpoint").starts_with("agent://"))
        .map(|x| (s(x, "id").to_string(), s(x, "name").to_string()))
        .collect()
}

fn data(app: &App) -> Option<Data> {
    app.with_ops(|o| match o {
        Ops::Backups(Page::Repositories(d)) => Some((**d).clone()),
        _ => None,
    })
    .flatten()
}

// ---- The tab ----

const KINDS: [(&str, &str); 6] = [
    ("local", "Directory on the Server"),
    ("s3", "S3-compatible storage"),
    ("sftp", "SFTP server"),
    ("rclone", "rclone backend"),
    ("rest", "REST server"),
    ("restic", "Other restic repository"),
];

fn kind_label(kind: &str) -> String {
    KINDS.iter().find(|k| k.0 == kind).map_or(kind.to_string(), |k| k.1.to_string())
}

/// A connection test's badge, as the web's CheckBadge: (label, tone).
fn check_label(state: &str) -> (String, i32) {
    match state {
        "ready" => ("Opens".into(), 1),
        "uninitialized" => ("Empty · created by the first backup".into(), 2),
        "wrong-password" => ("Wrong password".into(), 3),
        "unreachable" => ("Unreachable".into(), 3),
        other => (other.to_string(), 4),
    }
}

/// What follows the badge: from {server} · {when} · {message}.
fn check_words(c: &Value) -> String {
    let mut w = format!("from {}", s(c, "server"));
    if !s(c, "at").is_empty() {
        w += &format!(" · {}", stamp(s(c, "at")));
    }
    if !s(c, "message").is_empty() && s(c, "state") != "uninitialized" {
        w += &format!(" · {}", s(c, "message"));
    }
    w
}

fn line(kind: i32, text: impl Into<String>) -> KLine {
    KLine { kind, text: text.into().into(), ..Default::default() }
}
fn status(tone: i32, text: impl Into<String>, sub: impl Into<String>) -> KLine {
    KLine { kind: 2, tone, text: text.into().into(), sub: sub.into().into(), ..Default::default() }
}

/// The Status column: what runs or waits, Disabled, the storage's lock,
/// the last test, the last integrity check and its schedule.
fn status_lines(r: &Value) -> Vec<KLine> {
    let mut l = vec![];
    if r["active"].is_object() {
        l.push(status(2, format!("{} · {}", s(&r["active"], "label"), s(&r["active"], "state")), ""));
    }
    let queue = arr(r, "queue");
    if !queue.is_empty() {
        l.push(line(3, format!("Waiting: {}", queue.iter().map(|q| s(q, "label")).collect::<Vec<_>>().join(", "))));
    }
    let enabled = r["enabled"].as_bool() != Some(false);
    if !enabled {
        l.push(status(4, "Disabled", ""));
    }
    match s(r, "immutability") {
        "" => {}
        "object-lock" => l.push(status(4, "Object lock", "")),
        _ => l.push(status(4, "Append-only", "")),
    }
    if r["check"].is_object() {
        let (label, tone) = check_label(s(&r["check"], "state"));
        l.push(status(tone, label, check_words(&r["check"])));
    } else if enabled {
        l.push(line(3, "Not tested"));
    }
    let v = &r["verify"];
    if v.is_object() {
        if s(v, "status") == "ok" {
            l.push(status(1, "Intact", format!("{} checked {}", s(v, "mode"), stamp(s(v, "at")))));
        } else {
            let damaged = s(v, "status") == "damaged";
            l.push(status(
                if damaged { 3 } else { 2 },
                if damaged { "Damaged" } else { "Check failed" },
                format!("{} checked {} from {}", s(v, "mode"), stamp(s(v, "at")), s(v, "server")),
            ));
        }
    }
    let sch = &r["verifySchedule"];
    if sch.is_object() {
        let next = s(sch, "nextRun");
        l.push(line(
            3,
            format!("Checked on schedule {}{}", s(sch, "schedule"), if next.is_empty() { String::new() } else { format!(", next {}", stamp(next)) }),
        ));
    }
    l
}

/// What a row's menu does.
#[derive(Clone, Debug, PartialEq)]
enum Do {
    Maintain(&'static str),
    Schedule,
    Restore,
    Keys,
    Replication,
    Import,
    Test,
    Repair,
    Follow(String, String),
}

/// A row's menu, in the web's order of its icon buttons: (label, what it
/// does, whether it is shut).
fn menu(r: &Value, servers: usize, count: usize) -> Vec<(String, Do, bool)> {
    let none = servers == 0;
    let busy = r["active"].is_object();
    let mut m = vec![
        ("Measure".to_string(), Do::Maintain("measure"), none || busy),
        ("Sync Catalog".into(), Do::Maintain("sync"), none),
        ("Check Integrity".into(), Do::Maintain("verify"), none || busy),
        ("Check Schedule".into(), Do::Schedule, none),
        ("Restore".into(), Do::Restore, none || busy),
        ("Keys".into(), Do::Keys, none),
        ("Replication".into(), Do::Replication, none || count < 2),
        ("Import History".into(), Do::Import, none),
        ("Test Connection".into(), Do::Test, none),
    ];
    if r["verify"].is_object() && s(&r["verify"], "status") != "ok" {
        m.push(("Repair Steps".into(), Do::Repair, false));
    }
    let mut follow = |j: &Value| m.push((format!("Follow {}", s(j, "label")), Do::Follow(s(j, "id").into(), s(j, "label").into()), false));
    if r["active"].is_object() {
        follow(&r["active"]);
    }
    for q in arr(r, "queue") {
        follow(&q);
    }
    m
}

fn repo_row(r: &Value, servers: usize, count: usize) -> KRow {
    let mut snaps = t(n(r, "snapshots").to_string());
    if !s(r, "importedAt").is_empty() {
        snaps = snaps.sub(format!("imported by {} {}", s(r, "importedBy"), day(s(r, "importedAt"))));
    }
    if !s(r, "syncError").is_empty() {
        snaps.lines = super::model(vec![status(3, format!("Not synchronized: {}", s(r, "syncError")), "")]);
    } else if !s(r, "syncedAt").is_empty() {
        snaps.lines = super::model(vec![line(3, format!("synchronized {}", stamp(s(r, "syncedAt"))))]);
    }
    let has = r["hasPassword"].as_bool() == Some(true);
    let mut cred = t(if has { "Password set" } else { "No password" }).tone(if has { 11 } else { 12 });
    let keys = strs(&r["envKeys"]);
    if !keys.is_empty() {
        cred = cred.sub(keys.join(", ")).submono();
    }
    let size = &r["size"];
    let stored = if size.is_object() {
        t(super::bkoverview::size(n(size, "bytes"))).sub(format!("measured {} from {}", stamp(s(size, "at")), s(size, "server")))
    } else {
        t("").sub("Not measured")
    };
    // The web's Edit and Delete icon buttons; its other icon buttons are
    // in the row's menu after them, so the row fits.
    let name = s(r, "name");
    let actions = KCell {
        icons: super::model(vec![
            crate::KIcon { d: "M17 3a2.85 2.83 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5Z M15 5l4 4".into(), label: format!("Edit {name}").into(), off: false },
            crate::KIcon {
                d: "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2".into(),
                label: format!("Delete {name}").into(),
                off: false,
            },
        ]),
        ..Default::default()
    };
    let mut k = row(vec![
        t(s(r, "name")).bold(),
        t(s(r, "url")).mono().sub(kind_label(s(r, "kind"))),
        t(n(r, "policies").to_string()),
        snaps,
        cred,
        stored,
        KCell { lines: super::model(status_lines(r)), ..Default::default() },
        actions,
    ]);
    k.menu = super::model(menu(r, servers, count).into_iter().map(|(label, _, off)| KMenu { label: label.into(), danger: false, off }).collect());
    k
}

fn text_row(label: &str, value: &str, hint: &str) -> KRow {
    let mut cells = vec![t(label).sub2(value)];
    if !hint.is_empty() {
        cells.push(t(hint));
    }
    let mut r = row(cells);
    r.kind = 1;
    r
}
fn choice_row(label: &str, options: &[String], pick: usize) -> KRow {
    let mut r = row(vec![t(label)]);
    r.kind = 2;
    r.options = crate::kube::strings(options);
    r.pick = pick as i32;
    r
}
fn words_row(text: &str) -> KRow {
    let mut r = row(vec![t(text)]);
    r.kind = 6;
    r
}

/// The settings that are typed: as typed, else as Core holds them.
fn queue_values(v: &Value, p: &Panel) -> (String, String) {
    let minutes = p.minutes.clone().unwrap_or_else(|| ((v["deadlineSeconds"].as_f64().unwrap_or(0.0) / 60.0).round() as i64).to_string());
    let hours = p.hours.clone().unwrap_or_else(|| match &v["syncHours"] {
        Value::Null => String::new(),
        x => x.to_string(),
    });
    (minutes, hours)
}

fn queue(d: &Data, p: &Panel) -> KSec {
    let mut q = sec("bkr-queue", 7, "Queue and Catalog Sync");
    let Some(v) = &d.settings else {
        q.error = d.settings_error.as_str().into();
        return q;
    };
    let (minutes, hours) = queue_values(v, p);
    let mut rows = vec![
        text_row(
            "Wait for a busy repository (minutes)",
            &minutes,
            "Backups, retention, checks, measurements and restores of one repository run one at a time. Work waiting longer than this fails, and says what held the repository.",
        ),
        text_row(
            "Sync catalogs every (hours)",
            &hours,
            "Synchronizes the catalog of every enabled repository, from a Server of a policy using it, as you. 0: only after backups and when asked.",
        ),
    ];
    let mut widths = vec![];
    let err = if !p.queue_error.is_empty() { p.queue_error.as_str() } else { s(v, "syncError") };
    q.error = err.into();
    if !p.queue_notice.is_empty() {
        rows.push(words_row(&p.queue_notice));
        widths.extend([2.0, -2.0]);
    }
    widths.extend([0.0, 1.0]);
    q.rows = super::model(rows);
    q.widths = super::model(widths);
    q.buttons = super::model(vec![crate::kube::act("bkr-queue-save", "Save", true)]);
    // At the right under a rule, as the web's.
    q.foot = true;
    q
}

/// Which a limit can be for: (id, name), by the chosen scope.
fn targets(d: &Data, scope: usize) -> Vec<(String, String)> {
    let named = |l: &[Value]| l.iter().map(|x| (s(x, "id").to_string(), s(x, "name").to_string())).collect::<Vec<_>>();
    match scope {
        0 => named(&d.environments),
        1 => named(&d.policies),
        _ => named(&d.repositories),
    }
}

const SCOPES: [(&str, &str); 3] = [("server", "A Server"), ("policy", "A policy"), ("repository", "A repository")];

fn rate(kib: i64, from: &str) -> String {
    if kib == 0 {
        "unlimited".into()
    } else {
        format!("{} KiB/s ({from})", grouped(kib))
    }
}

fn bandwidth(d: &Data, p: &Panel) -> Vec<KSec> {
    let per = |v: i64| if v == 0 { "—".to_string() } else { format!("{v} KiB/s") };
    let rows = d
        .limits
        .iter()
        .map(|l| {
            row(vec![
                t(s(l, "name")).sub(s(l, "scope")),
                t(per(n(l, "uploadKiB"))),
                t(per(n(l, "downloadKiB"))),
                KCell { button: "Remove".into(), ..Default::default() },
            ])
        })
        .collect();
    let mut b = crate::kube::table(sec("bkr-limits", 0, "Bandwidth"), &["FOR", "UPLOAD", "DOWNLOAD", ""], &[2.8, 2.4, 2.4, 1.6], rows);
    b.note = "Limits bound backups, restores, checks and other repository work, in KiB/s. A Server's limit applies to everything its agent does; a policy's to its backups; a repository's to all work with it. The lowest limit set applies. Agents apply them with restic's own limits.".into();
    b.error = d.limits_error.as_str().into();

    let mut f = sec("bkr-limit", 7, "");
    let choices = targets(d, p.scope);
    let mut which = vec!["Choose…".to_string()];
    which.extend(choices.iter().map(|c| c.1.clone()));
    let at = choices.iter().position(|c| c.0 == p.target).map_or(0, |i| i + 1);
    let mut rows = vec![
        choice_row("Limit for", &SCOPES.map(|x| x.1.to_string()), p.scope),
        choice_row("Which", &which, at),
        text_row("Upload (KiB/s)", &p.upload, "0 is no limit."),
        text_row("Download (KiB/s)", &p.download, "0 is no limit."),
    ];
    let mut widths = vec![];
    if !p.limit_notice.is_empty() {
        rows.push(words_row(&p.limit_notice));
        widths.extend([4.0, -2.0]);
    }
    widths.extend([0.0, 1.0, 2.0, 3.0]);
    f.rows = super::model(rows);
    f.widths = super::model(widths);
    f.error = p.limit_error.as_str().into();
    let mut save = crate::kube::act("bkr-limit-save", "Save Limit", true);
    save.off = p.target.is_empty();
    f.buttons = super::model(vec![save]);

    let mut e = sec("bkr-effective", 7, "Effective Limits");
    let mut envs = vec!["Choose…".to_string()];
    envs.extend(d.environments.iter().map(|x| s(x, "name").to_string()));
    let env_at = d.environments.iter().position(|x| s(x, "id") == p.preview_env).map_or(0, |i| i + 1);
    let pols = preview_policies(d, &p.preview_env);
    let mut pol_names = vec!["Any work, no policy".to_string()];
    pol_names.extend(pols.iter().map(|x| s(x, "name").to_string()));
    let pol_at = pols.iter().position(|x| s(x, "id") == p.preview_policy).map_or(0, |i| i + 1);
    let mut rows = vec![choice_row("Server", &envs, env_at), choice_row("Policy (backups)", &pol_names, pol_at)];
    let mut widths = vec![0.0, 1.0];
    for x in &d.effective {
        widths.extend([rows.len() as f32, -2.0]);
        rows.push(words_row(&format!(
            "•  {}: upload {}, download {}",
            s(x, "repository"),
            rate(n(x, "uploadKiB"), s(x, "uploadFrom")),
            rate(n(x, "downloadKiB"), s(x, "downloadFrom"))
        )));
    }
    e.rows = super::model(rows);
    e.widths = super::model(widths);
    vec![b, f, e]
}

/// The policies Effective Limits offers: those of the chosen Server.
fn preview_policies<'a>(d: &'a Data, env: &str) -> Vec<&'a Value> {
    d.policies.iter().filter(|x| env.is_empty() || s(x, "environmentId") == env).collect()
}

/// Draws the tab (owner "backup-repos").
pub fn draw(st: &AppState, d: &Data, meta: &str) {
    let p = panel();
    let count = d.repositories.len();
    let servers = servers(d).len();
    let mut bands = vec![];
    let mut bar = sec("bkr-bar", 11, "");
    bar.note = "Encrypted restic repositories. Several policies can share one.".into();
    let mut sync = crate::kube::act("bkr-sync", "Sync All", false);
    sync.lead = crate::kube::REFRESH.into();
    sync.off = count == 0;
    bar.buttons = super::model(vec![sync, crate::kube::plus(crate::kube::act("bkr-add", "Add Repository", true))]);
    bands.push(one(bar));
    for e in [&d.error, &p.error].into_iter().filter(|e| !e.is_empty()) {
        bands.push(one(crate::kube::notice(e, 3)));
    }
    if !p.notice.is_empty() {
        bands.push(one(crate::kube::notice(&p.notice, 0)));
    }
    if d.error.is_empty() && count == 0 {
        let mut e = sec("bkr-empty", 14, "No Repositories Yet");
        e.note = "Add a repository for backup policies to save to: a directory on the Server, S3-compatible storage, SFTP, a REST server or rclone.".into();
        bands.push(one(e));
    } else if count > 0 {
        let rows = d.repositories.iter().map(|r| repo_row(r, servers, count)).collect();
        bands.push(one(crate::kube::wide_table(
            sec("bkr-repos", 0, ""),
            &["NAME", "REPOSITORY", "POLICIES", "SNAPSHOTS", "CREDENTIALS", "STORED", "STATUS", "ACTIONS"],
            &[110.0, 580.0, 100.0, 280.0, 230.0, 190.0, 340.0, 150.0],
            rows,
        )));
    }
    bands.push(one(queue(d, &p)));
    for b in bandwidth(d, &p) {
        bands.push(one(b));
    }
    crate::panels::show(st, "backup-repos", meta, vec![], bands);
}

// ---- Clicks, choices and typing ----

/// Sends a request and hands its answer (or what went wrong) back on the
/// UI thread.
fn call(app: &App, method: &'static str, path: String, body: Option<Value>, done: impl FnOnce(&App, Result<Value, String>) + Send + 'static) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call(method, &path, &[], body).await.map_err(|e| crate::pages::explain(&e));
        crate::on_ui(move |app, _| done(app, r));
    });
}

fn repo_path(id: &str, tail: &str) -> String {
    format!("{}{tail}", wemanageit::path("/api/backup-repositories/{id}", &[("id", id)]))
}

/// The text as the number the web's Number() makes of it.
fn number(text: &str) -> Option<Value> {
    let t = text.trim();
    t.parse::<i64>()
        .map(Value::from)
        .ok()
        .or_else(|| t.parse::<f64>().ok().filter(|f| f.is_finite()).map(|f| if f.fract() == 0.0 { Value::from(f as i64) } else { Value::from(f) }))
}

/// The body Queue and Catalog Sync saves, or what is wrong with the input.
fn queue_body(minutes: &str, hours: &str, version: i64) -> Result<Value, String> {
    let m = number(minutes).and_then(|v| v.as_f64()).ok_or("Wait for a busy repository must be a number.")?;
    let h = number(hours).ok_or("Sync catalogs every must be a number.")?;
    Ok(json!({"deadlineSeconds": (m * 60.0).round() as i64, "syncHours": h, "version": version}))
}

/// The body Save Limit sends.
fn limit_body(scope: usize, target: &str, upload: &str, download: &str) -> Result<Value, String> {
    let kib = |x: &str, what: &str| number(x).and_then(|v| v.as_f64()).map(|f| f as i64).ok_or(format!("{what} must be a number."));
    Ok(json!({"scope": SCOPES[scope.min(2)].0, "target": target, "uploadKiB": kib(upload, "Upload")?, "downloadKiB": kib(download, "Download")?}))
}

pub fn act(app: &Rc<App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some(d) = data(app) else { return };
    let repo = usize::try_from(row).ok().and_then(|r| d.repositories.get(r)).cloned();
    match (sid, id) {
        (_, "bkr-add") => open_editor(app, None),
        (_, "bkr-sync") => {
            set_panel(|p| {
                p.notice.clear();
                p.error.clear();
            });
            call(app, "POST", "/api/backup-repositories/sync".into(), None, |app, r| {
                match r {
                    Ok(v) => {
                        let queued = strs(&v["queued"]);
                        let mut words =
                            vec![if queued.is_empty() { "Nothing to synchronize.".to_string() } else { format!("Synchronizing {}.", queued.join(", ")) }];
                        words.extend(arr(&v, "skipped").iter().map(|x| format!("{}: {}", s(x, "name"), s(x, "reason"))));
                        set_panel(|p| p.notice = words.join(" "));
                    }
                    Err(e) => set_panel(|p| p.error = e),
                }
                app.load();
            });
        }
        ("bkr-repos", "cell-icon") if item % 100 == 0 => {
            if let Some(r) = repo {
                open_editor(app, Some(r));
            }
        }
        // Deleting a repository, and removing a limit, are the browser's.
        ("bkr-repos", "cell-icon") | ("bkr-limits", "cell-button") => app.open_browser("/#Backups"),
        ("bkr-repos", "menu") => {
            let Some(r) = repo else { return };
            let Some((_, what, off)) = menu(&r, servers(&d).len(), d.repositories.len()).into_iter().nth(item.max(0) as usize) else { return };
            if off {
                return;
            }
            let list = servers(&d);
            match what {
                Do::Maintain(action) => open(app, maintenance_form(&r, action, &list)),
                Do::Schedule => app.open_form(schedule_form(&r, &list)),
                Do::Restore => open(app, restore_form(&r, &list)),
                Do::Keys => open_keys(app, &r, &list),
                Do::Replication => open_replication(app, &r, &d.repositories, &list),
                Do::Import => app.open_form(import_form(&r, &list)),
                Do::Test => app.open_form(test_form(&r, &list)),
                Do::Repair => app.open_form(repair_form(&r)),
                Do::Follow(id, label) => app.show_job(&super::backups::job(&id, &label)),
            }
        }
        (_, "bkr-queue-save") => {
            let Some(v) = &d.settings else { return };
            let p = panel();
            let (minutes, hours) = queue_values(v, &p);
            let body = match queue_body(&minutes, &hours, n(v, "version")) {
                Ok(b) => b,
                Err(e) => {
                    set_panel(|p| p.queue_error = e);
                    return app.render();
                }
            };
            call(app, "PUT", "/api/backup-repositories/settings".into(), Some(body), |app, r| {
                set_panel(|p| match r {
                    Ok(_) => {
                        p.minutes = None;
                        p.hours = None;
                        p.queue_error.clear();
                        p.queue_notice = "Saved. Work already waiting keeps its deadline.".into();
                    }
                    Err(e) => p.queue_error = e,
                });
                app.load();
            });
        }
        (_, "bkr-limit-save") => {
            let p = panel();
            if p.target.is_empty() {
                return;
            }
            let body = match limit_body(p.scope, &p.target, &p.upload, &p.download) {
                Ok(b) => b,
                Err(e) => {
                    set_panel(|p| p.limit_error = e);
                    return app.render();
                }
            };
            // No upload and no download limit removes the limit: the browser does that.
            if body["uploadKiB"] == 0 && body["downloadKiB"] == 0 {
                return app.open_browser("/#Backups");
            }
            call(app, "PUT", "/api/backup-limits".into(), Some(body), |app, r| {
                set_panel(|p| match r {
                    Ok(_) => {
                        p.limit_error.clear();
                        p.limit_notice = "Limit saved.".into();
                    }
                    Err(e) => p.limit_error = e,
                });
                app.load();
            });
        }
        _ => {}
    }
}

/// A dialog that queues a job: its label, to follow it once queued.
fn open(app: &App, (form, label): (Form, String)) {
    if let Ok(mut j) = JOB.lock() {
        *j = (label, String::new());
    }
    app.open_form(form);
}

pub fn pick(app: &App, sid: &str, id: &str, i: i32) {
    let Some(d) = data(app) else { return };
    let i = i.max(0) as usize;
    match (sid, id) {
        ("bkr-limit", "row-0") => set_panel(|p| {
            p.scope = i.min(2);
            p.target.clear();
        }),
        ("bkr-limit", "row-1") => {
            let p = panel();
            let id = i.checked_sub(1).and_then(|i| targets(&d, p.scope).get(i).map(|x| x.0.clone())).unwrap_or_default();
            set_panel(|p| p.target = id);
        }
        ("bkr-effective", "row-0") => {
            let id = i.checked_sub(1).and_then(|i| d.environments.get(i)).map(|x| s(x, "id").to_string()).unwrap_or_default();
            set_panel(|p| {
                p.preview_env = id;
                p.preview_policy.clear();
            });
            return app.load();
        }
        ("bkr-effective", "row-1") => {
            let p = panel();
            let id = i.checked_sub(1).and_then(|i| preview_policies(&d, &p.preview_env).get(i).map(|x| s(x, "id").to_string())).unwrap_or_default();
            set_panel(|p| p.preview_policy = id);
            return app.load();
        }
        _ => return,
    }
    app.render();
}

pub fn edit(_app: &App, sid: &str, row: i32, text: &str) {
    let text = text.to_string();
    set_panel(|p| match (sid, row) {
        ("bkr-queue", 0) => p.minutes = Some(text),
        ("bkr-queue", 1) => p.hours = Some(text),
        ("bkr-limit", 2) => p.upload = text,
        ("bkr-limit", 3) => p.download = text,
        _ => {}
    });
}

// ---- Dialogs ----

fn server_select(key: &'static str, label: &str, servers: &[(String, String)], chosen: &str) -> F {
    let mut f = F::new(key, label, Kind::Select(servers.to_vec()));
    f.choose(chosen);
    f.required = true;
    f
}

fn note(hint: &str) -> F {
    F::new("", "", Kind::Note).hint(hint)
}

/// The web's CheckMode: how deeply a check reads.
fn check_mode(mode: &str, sample: i64) -> Vec<F> {
    let mut m = F::new(
        "mode",
        "Check",
        Kind::Select(
            [("metadata", "Structure and metadata only"), ("sampled", "Also read a sample of the data"), ("full", "Also read all of the data")]
                .iter()
                .map(|(a, b)| (a.to_string(), b.to_string()))
                .collect(),
        ),
    )
    .hint("Reading data finds damaged files the structure check cannot, and takes longer: it downloads what it reads.");
    m.choose(mode);
    let sample = F::new("sample", "Sample (%)", Kind::Number).value(&sample.to_string());
    vec![m, sample]
}

/// Shows the sample only when a sample is read.
fn mode_adjust(f: &mut Form) {
    let sampled = f.get("mode").is_some_and(|m| m.choice() == "sampled");
    if let Some(x) = f.field("sample") {
        x.hidden = !sampled;
    }
}

/// The sample is sent whatever the mode, as the web's.
fn with_sample(f: &Form, b: &mut Value) {
    if b.get("sample").is_none() {
        let v = f.get("sample").and_then(|x| number(&x.value)).unwrap_or(json!(10));
        b["sample"] = v;
    }
}

fn job_answer(v: &Value) -> Result<String, String> {
    if let Ok(mut j) = JOB.lock() {
        j.1 = s(v, "id").to_string();
    }
    Ok("Queued.".into())
}

fn follow(app: &App) {
    let (label, id) = JOB.lock().map(|mut j| std::mem::take(&mut *j)).unwrap_or_default();
    if !id.is_empty() {
        app.show_job(&super::backups::job(&id, &label));
    }
}

/// Measure, Check Integrity or Sync Catalog of a repository from a Server.
fn maintenance_form(r: &Value, action: &'static str, servers: &[(String, String)]) -> (Form, String) {
    let (title, about, button) = match action {
        "measure" => ("Measure ", "Reads what the repository stores, after deduplication and compression, from a Server that can reach it.", "Measure"),
        "verify" => ("Check Integrity of ", "Checks the repository's structure and metadata (restic check) from a Server that can reach it, without reading every file's data.", "Check"),
        _ => (
            "Sync Catalog of ",
            "Lists the repository's snapshots from a Server that can reach it: snapshots made elsewhere are added to the catalog, and records of snapshots no longer there are removed. Nothing in the repository changes.",
            "Sync",
        ),
    };
    let first = servers.first().map(|x| x.0.as_str()).unwrap_or("");
    let mut fields = vec![server_select("environmentId", "From", servers, first)];
    if action == "verify" {
        fields.extend(check_mode("metadata", 10));
    }
    let name = s(r, "name");
    let mut f = Form::new("bkr-maintain", &format!("{title}{name}"), "POST", repo_path(s(r, "id"), &format!("/{action}")), fields);
    f.intro = format!("{about} It runs as maintenance of the repository, one at a time.");
    f.submit = button.into();
    f.editing = false;
    if action == "verify" {
        f.adjust = mode_adjust;
        f.shape = with_sample;
    }
    f.answer = Some(job_answer);
    f.saved = Some(follow);
    (f, format!("{title}{name}"))
}

/// When a repository's integrity is checked on a schedule of its own.
fn schedule_form(r: &Value, servers: &[(String, String)]) -> Form {
    let cur = &r["verifySchedule"];
    let has = cur.is_object();
    let schedule = if has { s(cur, "schedule") } else { "0 4 * * 0" };
    let zone = if has && !s(cur, "timezone").is_empty() {
        s(cur, "timezone").to_string()
    } else {
        std::env::var("TZ").ok().filter(|z| !z.trim().is_empty()).unwrap_or_else(|| "UTC".into())
    };
    let mode = if has { s(cur, "mode") } else { "sampled" };
    let sample = if has && n(cur, "sample") > 0 { n(cur, "sample") } else { 10 };
    let server = if has && !s(cur, "environmentId").is_empty() { s(cur, "environmentId") } else { servers.first().map(|x| x.0.as_str()).unwrap_or("") };
    let mut fields = vec![
        F::text("schedule", "Cron schedule")
            .value(schedule)
            .required()
            .hint("Five fields: minute hour day month weekday, such as 0 4 * * 0 for Sundays at 04:00."),
        F::text("timezone", "Timezone").value(&zone),
    ];
    fields.extend(check_mode(mode, sample));
    fields.push(server_select("environmentId", "From", servers, server));
    if has {
        let mut off = F::new("", "", Kind::Note);
        off.button = "Turn Off".into();
        fields.push(off);
    }
    let name = s(r, "name");
    let mut f = Form::new("bkr-schedule", &format!("Check Schedule of {name}"), "PUT", repo_path(s(r, "id"), "/verify-schedule"), fields);
    f.intro = format!(
        "Checks the repository's integrity on a schedule of its own, separate from the policies that save to it. It runs as the Procedure \"Repository check: {name}\" and its Schedule."
    );
    f.submit = "Save Schedule".into();
    f.done = "Check schedule saved.".into();
    f.adjust = mode_adjust;
    f.shape = with_sample;
    f.act = Some(|app, _, _| {
        let Some(path) = app.form.borrow().as_ref().map(|f| f.path.clone()) else { return };
        call(app, "PUT", path, Some(json!({"schedule": ""})), |app, r| match r {
            Ok(_) => {
                app.close_form();
                app.summary("Check schedule turned off.");
                app.load();
            }
            Err(e) => form_error(app, e),
        });
    });
    f
}

fn form_error(app: &App, e: String) {
    if let Some(f) = app.form.borrow_mut().as_mut() {
        f.busy = false;
        f.error = e;
    }
    app.form_paint(true);
}

/// Restores a snapshot into an empty or new directory on a Server.
fn restore_form(r: &Value, servers: &[(String, String)]) -> (Form, String) {
    let first = servers.first().map(|x| x.0.as_str()).unwrap_or("");
    let fields = vec![
        server_select("environmentId", "Server", servers, first),
        F::text("snapshot", "Snapshot").value("latest").required().hint("Its ID, or latest."),
        F::text("path", "Directory in the snapshot")
            .hint("Restore only this directory's contents, such as /srv/app. Empty: the whole snapshot, under its full paths."),
        F::text("target", "Restore into").required().hint("An absolute directory on the Server, empty or new, such as /srv/restore."),
    ];
    let name = s(r, "name");
    let mut f = Form::new("bkr-restore", &format!("Restore from {name}"), "POST", repo_path(s(r, "id"), "/restore"), fields);
    f.intro = "Restores into an empty or new directory on the Server, never over existing files. The Server's agent must be allowed to write there.".into();
    f.submit = "Restore".into();
    f.editing = false;
    f.answer = Some(job_answer);
    f.saved = Some(follow);
    (f, format!("Restore from {name}"))
}

/// Reads a repository's snapshots into the catalog from a Server.
fn import_form(r: &Value, servers: &[(String, String)]) -> Form {
    let first = servers.first().map(|x| x.0.as_str()).unwrap_or("");
    let mut f = Form::new(
        "bkr-import",
        &format!("Import the History of {}", s(r, "name")),
        "POST",
        repo_path(s(r, "id"), "/import"),
        vec![server_select("environmentId", "From", servers, first)],
    );
    f.intro = "Lists the repository's snapshots from a Server that can reach it, and adds them to the catalog as imported, whatever made them. Nothing in the repository changes; its policy and its original Server are not needed.".into();
    f.submit = "Import Snapshots".into();
    f.cancel = "Close".into();
    f.editing = false;
    f.stay = true;
    f.answer = Some(|v| {
        let hosts = strs(&v["hosts"]);
        Ok(format!(
            "{} snapshots, {} new{}",
            n(v, "snapshots"),
            n(v, "added"),
            if hosts.is_empty() { String::new() } else { format!(" · from {}", hosts.join(", ")) }
        ))
    });
    f
}

/// A connection test's outcome: the badge and its words, bad when it does
/// not open.
fn check_answer(v: &Value) -> Result<String, String> {
    let (label, tone) = check_label(s(v, "state"));
    let words = format!("{label} · {}", check_words(v));
    if tone == 3 {
        Err(words)
    } else {
        Ok(words)
    }
}

/// Tests a saved repository from a Server.
fn test_form(r: &Value, servers: &[(String, String)]) -> Form {
    let first = servers.first().map(|x| x.0.as_str()).unwrap_or("");
    let mut f = Form::new(
        "bkr-test",
        &format!("Test {}", s(r, "name")),
        "POST",
        "/api/backup-repositories/test",
        vec![server_select("environmentId", "From", servers, first)],
    );
    f.intro = "Opens the repository from a Server with its password, without changing anything. An empty repository is created by the first backup.".into();
    f.submit = "Test Connection".into();
    f.cancel = "Close".into();
    f.editing = false;
    f.stay = true;
    f.data = json!({"id": s(r, "id")});
    f.shape = |f, b| b["id"] = f.data["id"].clone();
    f.answer = Some(check_answer);
    f
}

/// A damaged repository's message, packs and repair steps (the web's
/// details under its badge).
fn repair_form(r: &Value) -> Form {
    let v = &r["verify"];
    let mut fields = vec![];
    if !s(v, "message").is_empty() {
        fields.push(note(s(v, "message")));
    }
    let packs = strs(&v["packs"]);
    if !packs.is_empty() {
        fields.push(F::line("", &[("Affected packs:", 0), (packs.join(", ").as_str(), 2)]));
    }
    for (i, g) in strs(&v["guidance"]).iter().enumerate() {
        fields.push(F::line("", &[(format!("{}.", i + 1).as_str(), 1), (g.as_str(), 0)]));
    }
    let damaged = s(v, "status") == "damaged";
    let mut f = Form::new("bkr-repair", &format!("Repair Steps for {}", s(r, "name")), "GET", "", fields);
    f.intro = format!("{} · {} checked {} from {}", if damaged { "Damaged" } else { "Check failed" }, s(v, "mode"), stamp(s(v, "at")), s(v, "server"));
    f.submit = String::new();
    f.cancel = "Close".into();
    f
}

// ---- Replication ----

fn open_replication(app: &App, r: &Value, all: &[Value], servers: &[(String, String)]) {
    let (r, all, servers) = (r.clone(), all.to_vec(), servers.to_vec());
    call(app, "GET", repo_path(s(&r, "id"), "/replication"), None, move |app, got| match got {
        Ok(mut v) => {
            super::catalog::scrub(&mut v);
            app.open_form(replication_form(&r, &all, &servers, &v, super::now()));
        }
        Err(e) => app.summary(format!("Could not read the replication: {e}")),
    });
}

/// Which repository this one copies from, through which Server.
fn replication_form(r: &Value, all: &[Value], servers: &[(String, String)], cur: &Value, now: i64) -> Form {
    let name = s(r, "name");
    let mut fields = vec![];
    if !s(cur, "copiedAt").is_empty() {
        let ok = s(cur, "status") == "succeeded";
        fields.push(F::line("", &[(s(cur, "message"), if ok { 11 } else { 13 }), (crate::infra::ago(s(cur, "copiedAt"), now).as_str(), 4)]));
    }
    let mut sources = vec![(String::new(), "Nothing: not replicated".to_string())];
    sources.extend(all.iter().filter(|x| s(x, "id") != s(r, "id")).map(|x| (s(x, "id").to_string(), s(x, "name").to_string())));
    let mut from = F::new("from", "Copy from", Kind::Select(sources));
    from.choose(s(cur, "from"));
    fields.push(from);
    let server = if s(cur, "environmentId").is_empty() { servers.first().map(|x| x.0.as_str()).unwrap_or("") } else { s(cur, "environmentId") };
    fields.push(
        server_select("environmentId", "Through Server", servers, server)
            .hint("Its agent reaches both repositories. Repositories that need different values of the same backend variable cannot be copied by one restic."),
    );
    fields.push(note("To copy on a schedule, add the step \"Copy snapshots into a backup repository\" to a scheduled Procedure."));
    if !s(cur, "from").is_empty() {
        let mut copy = F::new("", "", Kind::Note);
        copy.button = "Copy Now".into();
        fields.push(copy);
    }
    let mut f = Form::new("bkr-replication", &format!("Replication into {name}"), "PUT", repo_path(s(r, "id"), "/replication"), fields);
    f.intro = format!(
        "Copies the snapshots of another repository into {name} with restic copy, so a second location holds the same recovery points. A copy adds what is missing and never deletes: snapshots forgotten in the source stay here until this repository's own retention or a person removes them."
    );
    f.submit = "Save Replication".into();
    f.cancel = "Close".into();
    f.done = "Replication saved.".into();
    f.data = json!({"id": s(r, "id"), "name": name});
    f.adjust = |f| {
        let from = f.get("from").map(|x| x.choice().is_empty()).unwrap_or(true);
        if let Some(x) = f.field("environmentId") {
            x.hidden = from;
        }
    };
    f.shape = |_, b| {
        if b["from"].as_str().unwrap_or("").is_empty() || b.get("environmentId").is_none() {
            b["environmentId"] = json!("");
        }
    };
    f.act = Some(|app, _, _| {
        let Some(d) = app.form.borrow().as_ref().map(|f| f.data.clone()) else { return };
        let label = format!("Copy into {}", s(&d, "name"));
        call(app, "POST", repo_path(s(&d, "id"), "/copy"), Some(json!({})), move |app, r| match r {
            Ok(v) => {
                app.close_form();
                app.show_job(&super::backups::job(s(&v, "id"), &label));
                app.load();
            }
            Err(e) => form_error(app, e),
        });
    });
    f
}

// ---- Keys ----

fn open_keys(app: &App, r: &Value, servers: &[(String, String)]) {
    let server = servers.first().map(|x| x.0.clone()).unwrap_or_default();
    let mut f = keys_form(r, servers, &server, &Value::Null);
    f.notice = "Reading the keys…".into();
    app.open_form(f);
    load_keys(app);
}

/// Reads the keys through the Server chosen and redraws the dialog.
fn load_keys(app: &App) {
    let Some(d) = app.form.borrow().as_ref().map(|f| f.data.clone()) else { return };
    let (id, server) = (s(&d, "id").to_string(), s(&d, "server").to_string());
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let path = repo_path(&id, "/keys");
        let got = client.call("GET", &path, &[("environmentId", server.as_str())], None).await.map_err(|e| crate::pages::explain(&e));
        crate::on_ui(move |app, _| {
            let mut slot = app.form.borrow_mut();
            let Some(f) = slot.as_mut() else { return };
            if s(&f.data, "id") != id || s(&f.data, "server") != server {
                return;
            }
            if f.notice == "Reading the keys…" {
                f.notice.clear();
            }
            match got {
                Ok(mut v) => {
                    super::catalog::scrub(&mut v);
                    if !s(&v, "error").is_empty() {
                        f.error = s(&v, "error").to_string();
                    }
                    let repo = f.data["repo"].clone();
                    let list = pairs(&f.data["servers"]);
                    let fresh = keys_form(&repo, &list, &server, &v);
                    f.fields = fresh.fields;
                    f.data = fresh.data;
                }
                Err(e) => f.error = e,
            }
            drop(slot);
            app.form_paint(true);
        });
    });
}

fn pairs(v: &Value) -> Vec<(String, String)> {
    v.as_array().into_iter().flatten().map(|x| (x[0].as_str().unwrap_or("").to_string(), x[1].as_str().unwrap_or("").to_string())).collect()
}

/// The Keys dialog: the Server to work through, Rotate, the password
/// versions, the keys the repository holds and the reveals recorded.
fn keys_form(r: &Value, servers: &[(String, String)], server: &str, keys: &Value) -> Form {
    let mut fields = vec![server_select("", "Through Server", servers, server)];
    fields[0].group = "keys-server";
    if keys["shared"].as_bool() == Some(true) {
        fields.push(note(&format!("This repository's password is a shared value. Rotate it outside {}, then update the shared value.", crate::nav::product())));
    } else {
        let mut legend = F::new("", "Rotate", Kind::Note);
        legend.item = 6;
        legend.frame = 1;
        let mut pw = F::new("", "New password", Kind::Secret)
            .hint("Bring your own (12 characters or more), or leave empty to generate one. The new key is added and checked before the old one is removed.");
        pw.group = "keys-password";
        pw.frame = 2;
        let mut rotate = F::new("", "", Kind::Note);
        rotate.button = "Rotate Key".into();
        rotate.group = "keys-rotate";
        rotate.frame = 3;
        fields.extend([legend, pw, rotate]);
    }
    if keys.is_object() {
        let heading = |label: &str| {
            let mut h = F::new("", label, Kind::Note);
            h.item = 2;
            h
        };
        fields.push(heading("Password Versions"));
        for v in arr(keys, "versions") {
            let state = s(&v, "state");
            let tone = match state {
                "active" => 11,
                "pending" => 12,
                "failed" => 13,
                _ => 10,
            };
            let mut words = format!("Version {}", n(&v, "version"));
            if !s(&v, "resticKey").is_empty() {
                words += &format!(" · key {}", s(&v, "resticKey").chars().take(8).collect::<String>());
            }
            if !s(&v, "createdBy").is_empty() {
                words += &format!(" · by {}", s(&v, "createdBy"));
            }
            if !s(&v, "message").is_empty() {
                words += &format!(" · {}", s(&v, "message"));
            }
            fields.push(F::line("", &[(state, tone), (words.as_str(), 0), (stamp(s(&v, "createdAt")).as_str(), 4)]));
        }
        fields.push(heading("Keys in the Repository"));
        for k in arr(keys, "keys") {
            let current = k["current"].as_bool() == Some(true);
            let mut x = F::new("", &s(&k, "id").chars().take(8).collect::<String>(), Kind::Note);
            x.item = 1;
            x.hint = format!(
                "{} · {}@{}{}",
                if current { format!("in use by {}", crate::nav::product()) } else { "another key".to_string() },
                s(&k, "user"),
                s(&k, "host"),
                if s(&k, "created").is_empty() { String::new() } else { format!(" · {}", stamp(s(&k, "created"))) }
            );
            if !current {
                x.button = "Revoke".into();
                x.group = "keys-revoke";
            }
            fields.push(x);
        }
        fields.push(heading("Reveal for Recovery"));
        let mut reveal = note(
            "Shows the password in use, after signing in within five minutes. Each reveal is recorded with its reason. Revealing it is done in the browser.",
        );
        reveal.button = "Reveal in the Browser".into();
        reveal.group = "keys-reveal";
        fields.push(reveal);
        for x in arr(keys, "reveals") {
            fields.push(F::line("", &[(format!("{}: {} · {}", s(&x, "revealedBy"), s(&x, "reason"), stamp(s(&x, "at"))).as_str(), 0)]));
        }
    }
    let mut f = Form::new("bkr-keys", &format!("Keys of {}", s(r, "name")), "GET", "", fields);
    f.intro = "The repository's password opens its restic key, which protects the backups. It is separate from Core's master.key, which only encrypts the passwords Core stores: keep a copy of this password somewhere Core is not, to restore without Core.".into();
    f.submit = String::new();
    f.cancel = "Close".into();
    f.data = json!({"id": s(r, "id"), "server": server, "repo": r, "servers": servers.iter().map(|x| json!([x.0, x.1])).collect::<Vec<_>>()});
    f.watch = Some(|app| {
        let changed = {
            let mut slot = app.form.borrow_mut();
            let Some(f) = slot.as_mut() else { return };
            let chosen = f.fields.iter().find(|x| x.group == "keys-server").map(|x| x.choice().to_string()).unwrap_or_default();
            let changed = chosen != s(&f.data, "server");
            if changed {
                f.data["server"] = json!(chosen);
                f.error.clear();
            }
            changed
        };
        if changed {
            load_keys(app);
        }
    });
    f.act = Some(|app, i, _| {
        let (group, body, id) = {
            let slot = app.form.borrow();
            let Some(f) = slot.as_ref() else { return };
            let Some(x) = f.fields.get(i) else { return };
            let pw = f.fields.iter().find(|x| x.group == "keys-password").map(|x| x.value.clone()).unwrap_or_default();
            (x.group, json!({"environmentId": s(&f.data, "server"), "newPassword": pw}), s(&f.data, "id").to_string())
        };
        match group {
            "keys-rotate" => {
                if let Some(f) = app.form.borrow_mut().as_mut() {
                    f.busy = true;
                    f.error.clear();
                    f.notice.clear();
                }
                app.form_paint(false);
                call(app, "POST", repo_path(&id, "/keys/rotate"), Some(body), |app, r| {
                    if let Some(f) = app.form.borrow_mut().as_mut() {
                        f.busy = false;
                        match r {
                            Ok(_) => {
                                f.notice = "Rotated. The new password is in use.".into();
                                for x in f.fields.iter_mut().filter(|x| x.group == "keys-password") {
                                    x.value.clear();
                                }
                            }
                            Err(e) => f.error = e,
                        }
                    }
                    app.form_paint(true);
                    load_keys(app);
                });
            }
            // Revoking a key and revealing the password are the browser's.
            "keys-revoke" | "keys-reveal" => {
                app.close_form();
                app.open_browser("/#Backups");
            }
            _ => {}
        }
    });
    f
}

// ---- The editor ----

/// A backend's field, as the web's KindField.
#[derive(Clone, Copy)]
struct Spec {
    kind: &'static str,
    key: &'static str,
    label: &'static str,
    hint: &'static str,
    placeholder: &'static str,
    required: bool,
    options: &'static [(&'static str, &'static str)],
    multiline: bool,
    checkbox: bool,
}

const NONE: Spec = Spec { kind: "", key: "", label: "", hint: "", placeholder: "", required: false, options: &[], multiline: false, checkbox: false };

const SPECS: [Spec; 18] = [
    Spec {
        kind: "local",
        key: "config.path",
        label: "Directory",
        hint: "An absolute path on the policy's Server, mounted into the agent's container.",
        placeholder: "/srv/backups/restic",
        required: true,
        ..NONE
    },
    Spec {
        kind: "s3",
        key: "config.provider",
        label: "Service",
        required: true,
        options: &[("aws", "Amazon S3"), ("minio", "MinIO"), ("b2", "Backblaze B2"), ("r2", "Cloudflare R2"), ("other", "Another S3-compatible service")],
        ..NONE
    },
    Spec {
        kind: "s3",
        key: "config.endpoint",
        label: "Endpoint",
        hint: "Not needed for Amazon S3. Such as https://s3.us-west-004.backblazeb2.com or https://<account>.r2.cloudflarestorage.com.",
        placeholder: "https://minio.example.org:9000",
        ..NONE
    },
    Spec { kind: "s3", key: "config.bucket", label: "Bucket", required: true, ..NONE },
    Spec {
        kind: "s3",
        key: "config.prefix",
        label: "Prefix",
        hint: "A folder in the bucket, so several repositories share it.",
        placeholder: "servers/storage-01",
        ..NONE
    },
    Spec { kind: "s3", key: "config.region", label: "Region", hint: "Such as eu-west-1; R2 uses auto.", placeholder: "us-east-1", ..NONE },
    Spec { kind: "sftp", key: "config.host", label: "Host", required: true, placeholder: "nas.example.org", ..NONE },
    Spec { kind: "sftp", key: "config.port", label: "Port", placeholder: "22", ..NONE },
    Spec { kind: "sftp", key: "config.user", label: "User", required: true, ..NONE },
    Spec {
        kind: "sftp",
        key: "config.path",
        label: "Directory",
        hint: "The repository's directory on the server.",
        placeholder: "/backups/storage-01",
        required: true,
        ..NONE
    },
    Spec { kind: "sftp", key: "config.auth", label: "Sign in with", required: true, options: &[("key", "A private key"), ("password", "A password")], ..NONE },
    Spec {
        kind: "sftp",
        key: "config.hostKey",
        label: "Host key",
        hint: "The server's SSH host key, as ssh-keyscan -t ed25519 host prints it. Connections to a server with another key fail.",
        placeholder: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAA…",
        required: true,
        multiline: true,
        ..NONE
    },
    Spec {
        kind: "rclone",
        key: "config.backend",
        label: "Backend",
        hint: "Any rclone backend by its name: drive (Google Drive), onedrive, azureblob, dropbox, webdav, b2…",
        placeholder: "drive",
        required: true,
        ..NONE
    },
    Spec { kind: "rclone", key: "config.path", label: "Path", hint: "The repository's folder on the backend.", placeholder: "backups/storage-01", ..NONE },
    Spec {
        kind: "rclone",
        key: "config.options",
        label: "Options",
        hint: "One per line as key = value, as in rclone.conf. Secret ones (token, client_secret, key) go under More variables, named in lowercase.",
        placeholder: "account = mystorage",
        multiline: true,
        ..NONE
    },
    Spec {
        kind: "rest",
        key: "config.url",
        label: "Address",
        hint: "The REST server and the repository's path on it.",
        placeholder: "https://backups.example.org:8000/storage-01",
        required: true,
        ..NONE
    },
    Spec { kind: "rest", key: "config.ca", label: "CA certificate", hint: "For a server with a private CA, in PEM format.", multiline: true, ..NONE },
    Spec {
        kind: "rest",
        key: "config.appendOnly",
        label: "Append-only server",
        hint: "rest-server --append-only: snapshots are never forgotten or pruned there.",
        checkbox: true,
        ..NONE
    },
];

/// A backend's write-only credentials: (kind, the sign-in it needs or "",
/// variable, label).
const CREDS: [(&str, &str, &str, &str); 6] = [
    ("s3", "", "AWS_ACCESS_KEY_ID", "Access key ID"),
    ("s3", "", "AWS_SECRET_ACCESS_KEY", "Secret access key"),
    ("sftp", "password", "SFTP_PASSWORD", "Password for the server"),
    ("sftp", "key", "SFTP_PRIVATE_KEY", "Private key"),
    ("rest", "", "RESTIC_REST_USERNAME", "User"),
    ("rest", "", "RESTIC_REST_PASSWORD", "Password for the server"),
];

/// The credentials a backend asks for, as the web's credentials(config).
fn credentials(kind: &str, auth: &str) -> Vec<&'static str> {
    CREDS.iter().filter(|c| c.0 == kind && (c.1.is_empty() || (c.1 == "password") == (auth == "password"))).map(|c| c.2).collect()
}

const RESTIC_HINT: &str = "Where restic keeps the backups: an absolute path on the policy's Server (mounted into the agent's container), or s3:, sftp:, rest:, rclone:, b2:, azure:, gs: or swift: followed by its address. It is created by the first backup.";

fn open_editor(app: &App, repo: Option<Value>) {
    let Some(d) = data(app) else { return };
    let list = servers(&d);
    // Without Stacks there are no shared values to read: the repository
    // keeps the ones it already uses and takes no new ones.
    if !crate::nav::serves_module("stacks") {
        let mut names: Vec<String> = vec![];
        if let Some(r) = &repo {
            let shared = r["sharedEnv"].as_object().into_iter().flatten().filter_map(|(_, v)| v.as_str());
            for n in std::iter::once(s(r, "passwordSecret")).chain(shared) {
                if !n.is_empty() && !names.iter().any(|x| x == n) {
                    names.push(n.to_string());
                }
            }
        }
        app.open_form(editor_form(repo.as_ref(), &list, &names));
        return;
    }
    call(app, "GET", "/api/stack-values".into(), None, move |app, r| {
        let names: Vec<String> =
            r.ok().and_then(|v| v.as_array().cloned()).unwrap_or_default().iter().map(|x| s(x, "name").to_string()).filter(|x| !x.is_empty()).collect();
        app.open_form(editor_form(repo.as_ref(), &list, &names));
    });
}

/// Where a credential comes from: typed here or a shared value.
fn from_select(label: &str, values: &[String], chosen: &str) -> F {
    let mut o = vec![(String::new(), "Typed here".to_string())];
    o.extend(values.iter().map(|v| (v.clone(), format!("Shared value {v}"))));
    if !chosen.is_empty() && !values.iter().any(|v| v == chosen) {
        o.push((chosen.to_string(), format!("Shared value {chosen}")));
    }
    let mut f = F::new("", label, Kind::Select(o)).half();
    f.choose(chosen);
    f
}

const SAVED: &str = "Saved · leave empty to keep";

/// Add Repository, or Edit a repository: every backend's fields (those of
/// the kind chosen show), its credentials, the password, more variables,
/// deletions, Enabled, and a connection test.
fn editor_form(repo: Option<&Value>, servers: &[(String, String)], values: &[String]) -> Form {
    let r = repo.cloned().unwrap_or(Value::Null);
    let editing = repo.is_some();
    let kind = if editing { s(&r, "kind") } else { "s3" };
    let config = if r["config"].is_object() { r["config"].clone() } else { json!({"provider": "aws"}) };
    let env_keys = strs(&r["envKeys"]);
    let shared = &r["sharedEnv"];
    let mut fields = vec![F::text("name", "Name").value(s(&r, "name")).required()];
    let mut k = F::new("kind", "Kind", Kind::Select(KINDS.iter().map(|(a, b)| (a.to_string(), b.to_string())).collect()));
    k.choose(kind);
    fields.push(k);
    let mut url = F::text("url", "Repository").value(s(&r, "url")).required().placeholder("s3:https://s3.amazonaws.com/bucket/server-01").hint(RESTIC_HINT);
    url.group = "url";
    fields.push(url);
    for sp in SPECS {
        let ck = &sp.key["config.".len()..];
        let v = &config[ck];
        let mut f = if sp.checkbox {
            let mut f = F::new(sp.key, sp.label, Kind::Check);
            f.on = v.as_bool() == Some(true);
            f
        } else if !sp.options.is_empty() {
            let mut f = F::new(sp.key, sp.label, Kind::Select(sp.options.iter().map(|(a, b)| (a.to_string(), b.to_string())).collect()));
            f.choose(v.as_str().unwrap_or(""));
            f.half = true;
            f
        } else {
            let mut f = F::new(sp.key, sp.label, if sp.multiline { Kind::Multi } else { Kind::Text });
            f.value = v.as_str().map(String::from).unwrap_or_else(|| if v.is_null() { String::new() } else { v.to_string() });
            if sp.multiline {
                f.rows = 3;
            } else {
                f.half = true;
            }
            f
        };
        f.hint = sp.hint.into();
        f.placeholder = sp.placeholder.into();
        f.required = sp.required;
        f.setting = sp.kind.into();
        fields.push(f);
    }
    for (ck, _, var, label) in CREDS {
        let saved = env_keys.iter().any(|k| k == var);
        let mut from = from_select(&format!("{label} from"), values, shared[var].as_str().unwrap_or(""));
        from.group = var;
        from.setting = ck.into();
        let mut x = F::new("", label, Kind::Secret).half();
        x.group = var;
        x.setting = ck.into();
        x.required = !saved;
        if saved {
            x.placeholder = SAVED.into();
        }
        fields.extend([from, x]);
    }
    let mut pw_from = from_select("Password from", values, s(&r, "passwordSharedName"));
    pw_from.group = "pw-from";
    let has_pw = r["hasPassword"].as_bool() == Some(true);
    let mut pw = F::new("", "Password", Kind::Secret).half();
    pw.group = "pw";
    pw.required = !has_pw;
    if has_pw {
        pw.placeholder = SAVED.into();
    }
    fields.extend([
        pw_from,
        pw,
        note(&format!(
            "restic encrypts the repository with it on the server. Keep a copy elsewhere: restoring needs it, also without {}.",
            crate::nav::product()
        )),
    ]);
    let mut legend = F::new("", "More variables", Kind::Note);
    legend.item = 6;
    legend.group = "vars";
    fields.push(legend);
    // Saved variables other than the kind's credentials, as the web's rows.
    let auth = config["auth"].as_str().unwrap_or("");
    let own = credentials(kind, auth);
    for key in env_keys.iter().filter(|k| !own.contains(&k.as_str())) {
        let mut x = F::new("", key, Kind::Secret).placeholder(SAVED);
        x.group = "var-saved";
        x.button = "Remove".into();
        fields.push(x);
    }
    let mut add = F::new("", "", Kind::Note);
    add.button = "Add Variable".into();
    add.lead = "M5 12h14 M12 5v14";
    add.group = "var-add";
    fields.push(add);
    let mut del = F::new(
        "immutability",
        "Deletions",
        Kind::Select(
            [
                ("", "Allowed: retention forgets and prunes"),
                ("append-only", "Append-only: the storage refuses deletions"),
                ("object-lock", "Object lock (WORM): objects are kept for the bucket's retention"),
            ]
            .iter()
            .map(|(a, b)| (a.to_string(), b.to_string()))
            .collect(),
        ),
    )
    .hint(&format!(
        "Describes the storage; it does not configure it. {} never forgets or prunes snapshots in storage that refuses deletions.",
        crate::nav::product()
    ));
    del.choose(s(&r, "immutability"));
    fields.push(del);
    let mut en = F::new("enabled", "Enabled: policies save to it (disabled repositories are left out of their runs)", Kind::Check);
    en.on = r["enabled"].as_bool() != Some(false);
    fields.push(en);
    if !servers.is_empty() {
        let mut test = F::new("", "Test from", Kind::Select(servers.to_vec())).hint("Opens the repository from this Server without changing it.");
        test.group = "test-from";
        test.button = "Test Connection".into();
        fields.push(test);
    }
    let (method, path) = if editing { ("PUT", repo_path(s(&r, "id"), "")) } else { ("POST", "/api/backup-repositories".to_string()) };
    let mut f = Form::new("bkr-editor", &if editing { format!("Edit {}", s(&r, "name")) } else { "Add Repository".into() }, method, path, fields);
    f.wide = true;
    f.submit = "Save Repository".into();
    f.done = "Repository saved.".into();
    f.record = r;
    f.adjust = editor_adjust;
    f.shape = |f, b| *b = editor_body(f);
    f.act = Some(editor_act);
    editor_adjust(&mut f);
    f
}

fn chosen(f: &Form, key: &str) -> String {
    f.fields.iter().find(|x| x.key == key && !x.hidden).map(|x| x.choice().to_string()).unwrap_or_default()
}

/// Shows the fields of the kind chosen, the credentials its sign-in needs,
/// the boxes of what is typed here, and the deletions an append-only
/// server allows.
fn editor_adjust(f: &mut Form) {
    let kind = f.get("kind").map(|x| x.choice().to_string()).unwrap_or_default();
    for x in f.fields.iter_mut() {
        if x.group == "url" {
            x.hidden = kind != "restic";
        } else if !x.setting.is_empty() {
            x.hidden = x.setting != kind;
        }
    }
    let auth = chosen(f, "config.auth");
    let creds = credentials(&kind, &auth);
    let mut typed = true;
    let mut halves = 0;
    let last_half = f.fields.iter().rposition(|x| !x.hidden && x.key.starts_with("config.") && matches!(x.kind, Kind::Text | Kind::Select(_)));
    for (i, x) in f.fields.iter_mut().enumerate() {
        if x.key.starts_with("config.") && !x.hidden && matches!(x.kind, Kind::Text | Kind::Select(_)) {
            halves += 1;
            x.half = true;
            if Some(i) == last_half && halves % 2 == 1 {
                x.half = false;
            }
        }
        let cred = CREDS.iter().any(|c| c.2 == x.group);
        if cred && x.setting == kind {
            x.hidden = !creds.contains(&x.group);
        }
        // A box shows only while its value is typed here.
        if cred || x.group == "pw-from" || x.group == "pw" {
            if matches!(x.kind, Kind::Select(_)) {
                typed = x.choice().is_empty();
            } else if x.group == "pw" || !x.hidden {
                x.hidden = !typed;
            }
        }
        if x.group == "vars" {
            x.label = if kind == "restic" { "Backend credentials".into() } else { "More variables".into() };
            x.hint = if kind == "rclone" {
                "Secret rclone options, named in lowercase as in rclone.conf (such as token from rclone authorize, client_secret or key); write-only.".into()
            } else {
                "Environment variables only restic receives, such as AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY, B2_ACCOUNT_ID or RESTIC_REST_PASSWORD.".into()
            };
        }
    }
    let append_only = kind == "rest" && f.fields.iter().any(|x| x.key == "config.appendOnly" && x.on);
    if let Some(d) = f.field("immutability") {
        if append_only && !d.disabled {
            d.choose("append-only");
        }
        d.disabled = append_only;
    }
}

/// A private key pasted into a one-line box loses its line breaks: put
/// them back around and inside the PEM body.
fn pem(text: &str) -> String {
    let t = text.trim();
    if t.contains('\n') || !t.starts_with("-----BEGIN") {
        return text.to_string();
    }
    let Some(head_end) = t[5..].find("-----").map(|i| i + 10) else { return text.to_string() };
    let Some(foot) = t.rfind("-----END") else { return text.to_string() };
    if foot < head_end {
        return text.to_string();
    }
    let body: String = t[head_end..foot].chars().filter(|c| !c.is_whitespace()).collect();
    let lines: Vec<String> = body.as_bytes().chunks(70).map(|c| String::from_utf8_lossy(c).into_owned()).collect();
    format!("{}\n{}\n{}\n", &t[..head_end], lines.join("\n"), &t[foot..])
}

/// The body the web's editor sends.
fn editor_body(f: &Form) -> Value {
    let r = &f.record;
    let kind = f.get("kind").map(|x| x.choice().to_string()).unwrap_or_default();
    let mut config = if r["config"].is_object() { r["config"].clone() } else { json!({"provider": "aws"}) };
    for x in f.fields.iter().filter(|x| !x.hidden && x.key.starts_with("config.")) {
        let k = &x.key["config.".len()..];
        let had = config.get(k).is_some();
        match &x.kind {
            Kind::Check if x.on || had => config[k] = json!(x.on),
            Kind::Select(_) => config[k] = json!(x.choice()),
            Kind::Text | Kind::Multi if !x.value.is_empty() || had => config[k] = json!(x.value),
            _ => {}
        }
    }
    let restic = kind == "restic";
    let mut shared: Map<String, Value> = r["sharedEnv"].as_object().cloned().unwrap_or_default();
    let mut env = Map::new();
    let saved = strs(&r["envKeys"]);
    let mut pending_name: Option<String> = None;
    let mut cred_from = String::new();
    let mut pw_from = String::new();
    let mut password = String::new();
    for x in &f.fields {
        match x.group {
            "var-saved" => {
                env.insert(x.label.clone(), json!(x.value));
            }
            "var-name" => pending_name = Some(x.value.trim().to_string()),
            "var-value" => {
                if let Some(name) = pending_name.take().filter(|n| !n.is_empty()) {
                    env.insert(name, json!(x.value));
                }
            }
            "pw-from" => pw_from = x.choice().to_string(),
            "pw" => password = x.value.clone(),
            g if CREDS.iter().any(|c| c.2 == g) && x.setting == kind => {
                if matches!(x.kind, Kind::Select(_)) {
                    cred_from = if x.hidden { String::new() } else { x.choice().to_string() };
                    if !x.hidden {
                        if cred_from.is_empty() {
                            shared.remove(g);
                        } else {
                            shared.insert(g.to_string(), json!(cred_from));
                        }
                    }
                } else if !x.hidden && cred_from.is_empty() {
                    if !x.value.is_empty() {
                        let v = if g == "SFTP_PRIVATE_KEY" { pem(&x.value) } else { x.value.clone() };
                        env.insert(g.to_string(), json!(v));
                    } else if saved.iter().any(|k| k == g) {
                        // Empty keeps the saved value (Core's mergeEnv).
                        env.insert(g.to_string(), json!(""));
                    }
                }
            }
            _ => {}
        }
    }
    env.retain(|k, _| !shared.contains_key(k));
    let append_only = kind == "rest" && config["appendOnly"] == true;
    json!({
        "name": f.get("name").map(|x| x.value.clone()).unwrap_or_default(),
        "kind": kind,
        "config": if restic { json!({}) } else { config },
        "url": if restic { f.get("url").map(|x| x.value.clone()).unwrap_or_default() } else { String::new() },
        "password": if pw_from.is_empty() { password } else { String::new() },
        "passwordSecret": pw_from,
        "sharedEnv": shared,
        "env": env,
        "enabled": f.get("enabled").is_some_and(|x| x.on),
        "immutability": if append_only { String::new() } else { f.get("immutability").map(|x| x.choice().to_string()).unwrap_or_default() },
        "version": n(r, "version"),
    })
}

/// The editor's own buttons: remove or add a variable, test the connection.
fn editor_act(app: &App, i: usize, _: usize) {
    let test = {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        let Some(group) = f.fields.get(i).map(|x| x.group) else { return };
        match group {
            "var-saved" => {
                f.fields.remove(i);
                None
            }
            "var-value" => {
                f.fields.remove(i);
                if i > 0 && f.fields[i - 1].group == "var-name" {
                    f.fields.remove(i - 1);
                }
                None
            }
            "var-add" => {
                let mut name = F::new("", "", Kind::Text).placeholder("NAME").half();
                name.group = "var-name";
                let mut value = F::new("", "", Kind::Secret).placeholder("Value").half();
                value.group = "var-value";
                value.button = "Remove".into();
                f.fields.insert(i, value);
                f.fields.insert(i, name);
                None
            }
            "test-from" => Some(json!({"environmentId": f.fields[i].choice(), "id": s(&f.record, "id"), "repository": f.body()})),
            _ => None,
        }
    };
    match test {
        Some(body) => app.form_call("POST", "/api/backup-repositories/test".into(), Some(body), |v| match check_answer(v) {
            Ok(w) | Err(w) => w,
        }),
        None => {
            if let Some(f) = app.form.borrow_mut().as_mut() {
                (f.adjust)(f);
            }
            app.form_paint(true);
        }
    }
}

// ---- The harness ----

/// The web harness's repositories, limits and Servers; `which` names a
/// dialog or editor to open over them ("" for none).
pub fn demo(_st: &AppState, _which: &str) -> Data {
    set_panel(|p| *p = Panel::default());
    demo_data()
}

fn demo_data() -> Data {
    let now = super::now();
    let ago = |x: i64| super::oncall::stamp(now - x);
    let ahead = |x: i64| super::oncall::stamp(now + x);
    const GIB: i64 = 1_073_741_824;
    const DAY: i64 = 86_400;
    let repositories = vec![
        json!({"id": "br1", "name": "nas-local", "kind": "local", "config": {"path": "/srv/backups/restic"}, "url": "/srv/backups/restic", "hasPassword": true, "envKeys": [], "policies": 2, "version": 3,
            "createdAt": ago(DAY * 210), "enabled": true, "immutability": "", "check": {"state": "ready", "message": "", "server": "nas-01", "at": ago(DAY)}, "passwordSharedName": "", "sharedEnv": {},
            "snapshots": 126, "importedAt": null, "importedBy": "", "syncedAt": ago(1800), "syncError": "",
            "verify": {"status": "ok", "mode": "read 10% of data", "message": "", "packs": [], "server": "nas-01", "at": ago(DAY), "guidance": []},
            "verifySchedule": {"schedule": "0 4 * * 0", "timezone": "Europe/London", "mode": "subset", "sample": 10, "environmentId": "e1", "nextRun": ahead(DAY * 3)},
            "size": {"bytes": 268 * GIB, "uncompressed": 341 * GIB, "snapshots": 126, "at": ago(3600), "server": "nas-01"}, "active": null, "queue": []}),
        json!({"id": "br2", "name": "B2 offsite", "kind": "s3", "config": {"provider": "b2", "endpoint": "https://s3.us-west-004.backblazeb2.com", "bucket": "acme-home-backups", "prefix": "servers", "region": "us-west-004"},
            "url": "s3:https://s3.us-west-004.backblazeb2.com/acme-home-backups/servers", "hasPassword": true, "envKeys": ["AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"], "policies": 2, "version": 5,
            "createdAt": ago(DAY * 180), "enabled": true, "immutability": "object-lock", "check": {"state": "ready", "message": "", "server": "media-02", "at": ago(7200)}, "passwordSharedName": "", "sharedEnv": {},
            "snapshots": 88, "importedAt": ago(DAY * 170), "importedBy": "kyle", "syncedAt": ago(3600), "syncError": "",
            "verify": {"status": "ok", "mode": "structure", "message": "", "packs": [], "server": "nas-01", "at": ago(DAY * 6), "guidance": []}, "verifySchedule": null,
            "size": {"bytes": 144 * GIB, "uncompressed": 190 * GIB, "snapshots": 88, "at": ago(7200), "server": "media-02"},
            "active": {"id": "jq1", "label": "Integrity check", "state": "running"},
            "queue": [{"id": "jq2", "label": "App databases", "state": "waiting", "reason": "Waiting for the integrity check to release the repository"}]}),
    ];
    let env = |id: &str, name: &str| json!({"id": id, "name": name, "kind": "docker", "endpoint": format!("agent://{name}")});
    Data {
        repositories,
        error: String::new(),
        settings: Some(json!({"deadlineSeconds": 1800, "syncHours": 6, "syncError": "", "version": 2})),
        settings_error: String::new(),
        limits: vec![
            json!({"scope": "repository", "target": "br2", "name": "B2 offsite", "uploadKiB": 5120, "downloadKiB": 0}),
            json!({"scope": "server", "target": "e2", "name": "media-02", "uploadKiB": 0, "downloadKiB": 20480}),
            json!({"scope": "policy", "target": "bp1", "name": "Media library", "uploadKiB": 8192, "downloadKiB": 0}),
        ],
        effective: vec![
            json!({"repositoryId": "br1", "repository": "nas-local", "uploadKiB": 0, "uploadFrom": "", "downloadKiB": 0, "downloadFrom": ""}),
            json!({"repositoryId": "br2", "repository": "B2 offsite", "uploadKiB": 5120, "uploadFrom": "repository B2 offsite", "downloadKiB": 20480, "downloadFrom": "server media-02"}),
        ],
        limits_error: String::new(),
        environments: vec![env("e1", "nas-01"), env("e2", "media-02")],
        policies: vec![
            json!({"id": "bp1", "name": "Media library", "environmentId": "e1"}),
            json!({"id": "bp2", "name": "App databases", "environmentId": "e2"}),
            json!({"id": "bp3", "name": "Docker volumes", "environmentId": "e1"}),
        ],
    }
}

/// The web harness's keys of a repository.
fn demo_keys(now: i64) -> Value {
    let ago = |x: i64| super::oncall::stamp(now - x);
    const DAY: i64 = 86_400;
    json!({"shared": false,
        "versions": [{"version": 2, "resticKey": "a1b2c3d4", "state": "active", "createdBy": "kyle", "createdAt": ago(DAY * 40), "retiredAt": null, "message": ""},
            {"version": 1, "resticKey": "9e8d7c6b", "state": "retired", "createdBy": "kyle", "createdAt": ago(DAY * 210), "retiredAt": ago(DAY * 40), "message": "Rotated after a laptop was lost"}],
        "reveals": [{"version": 2, "revealedBy": "kyle", "reason": "Offline recovery drill", "at": ago(DAY * 12)}],
        "keys": [{"id": "a1b2c3d4e5f60718293a4b5c6d7e8f90", "user": "root", "host": "nas-01", "created": ago(DAY * 40), "current": true},
            {"id": "5f4e3d2c1b0a99887766554433221100", "user": "kyle", "host": "laptop", "created": ago(DAY * 90), "current": false}]})
}

/// After the demo tab is drawn: opens the dialog or editor `which` names
/// ("new" Add Repository, "edit" Edit nas-local, "keys" Keys of nas-local).
pub fn demo_after(st: &AppState, which: &str) {
    let d = demo_data();
    let list = servers(&d);
    let form = match which {
        "new" => editor_form(None, &list, &[]),
        "edit" => editor_form(d.repositories.first(), &list, &[]),
        "keys" => keys_form(&d.repositories[0], &list, &list[0].0, &demo_keys(super::now())),
        _ => return,
    };
    crate::forms::paint(st, &form, true);
    st.set_form_open(true);
}

#[cfg(test)]
mod tests {
    use super::*;

    fn set(f: &mut Form, key: &str, value: &str) {
        f.fields.iter_mut().find(|x| x.key == key && !x.hidden).expect(key).value = value.into();
    }

    #[test]
    fn a_new_s3_repository_sends_the_webs_body() {
        let servers = vec![("e1".to_string(), "nas-01".to_string())];
        let mut f = editor_form(None, &servers, &[]);
        set(&mut f, "name", "B2 offsite");
        set(&mut f, "config.bucket", "acme");
        for (g, v) in [("AWS_ACCESS_KEY_ID", "AKIA"), ("AWS_SECRET_ACCESS_KEY", "shh"), ("pw", "correct horse")] {
            f.fields.iter_mut().find(|x| x.group == g && x.kind == Kind::Secret).unwrap().value = v.into();
        }
        assert!(f.check());
        assert_eq!(
            f.body(),
            json!({"name": "B2 offsite", "kind": "s3", "config": {"provider": "aws", "bucket": "acme"}, "url": "", "password": "correct horse", "passwordSecret": "",
                "sharedEnv": {}, "env": {"AWS_ACCESS_KEY_ID": "AKIA", "AWS_SECRET_ACCESS_KEY": "shh"}, "enabled": true, "immutability": "", "version": 0})
        );
        assert_eq!(f.method, "POST");
    }

    #[test]
    fn editing_keeps_saved_secrets_and_sends_no_password() {
        let d = demo_data();
        let mut f = editor_form(d.repositories.get(1), &servers(&d), &[]);
        assert!(f.check(), "saved credentials and password are not required again");
        let b = f.body();
        assert_eq!(b["env"], json!({"AWS_ACCESS_KEY_ID": "", "AWS_SECRET_ACCESS_KEY": ""}));
        assert_eq!((b["password"].as_str(), b["immutability"].as_str(), b["version"].as_i64()), (Some(""), Some("object-lock"), Some(5)));
        assert_eq!(f.path, "/api/backup-repositories/br2");
        // A credential from a shared value is not sent as a variable.
        let mut f2 = editor_form(d.repositories.get(1), &servers(&d), &["b2-key".to_string()]);
        f2.fields.iter_mut().find(|x| x.group == "AWS_ACCESS_KEY_ID" && matches!(x.kind, Kind::Select(_))).unwrap().choose("b2-key");
        editor_adjust(&mut f2);
        let b = f2.body();
        assert_eq!(b["sharedEnv"], json!({"AWS_ACCESS_KEY_ID": "b2-key"}));
        assert_eq!(b["env"], json!({"AWS_SECRET_ACCESS_KEY": ""}));
    }

    #[test]
    fn a_local_repository_and_a_restic_one() {
        let d = demo_data();
        let f = editor_form(d.repositories.first(), &servers(&d), &[]);
        assert_eq!(
            f.body(),
            json!({"name": "nas-local", "kind": "local", "config": {"path": "/srv/backups/restic"}, "url": "", "password": "", "passwordSecret": "", "sharedEnv": {}, "env": {}, "enabled": true, "immutability": "", "version": 3})
        );
        let mut f = editor_form(None, &[], &[]);
        f.field("kind").unwrap().choose("restic");
        editor_adjust(&mut f);
        set(&mut f, "name", "Old");
        set(&mut f, "url", "/mnt/restic");
        let b = f.body();
        assert_eq!((b["config"].clone(), b["url"].as_str()), (json!({}), Some("/mnt/restic")));
    }

    #[test]
    fn sftp_asks_for_the_credential_its_sign_in_needs() {
        assert_eq!(credentials("sftp", "key"), vec!["SFTP_PRIVATE_KEY"]);
        assert_eq!(credentials("sftp", "password"), vec!["SFTP_PASSWORD"]);
        assert_eq!(credentials("local", ""), Vec::<&str>::new());
        let key = "-----BEGIN OPENSSH PRIVATE KEY----- b3Blbn NzaC1r -----END OPENSSH PRIVATE KEY-----";
        assert_eq!(pem(key), "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1r\n-----END OPENSSH PRIVATE KEY-----\n");
    }

    #[test]
    fn settings_limits_and_maintenance_bodies() {
        assert_eq!(queue_body("30", "6", 2).unwrap(), json!({"deadlineSeconds": 1800, "syncHours": 6, "version": 2}));
        assert!(queue_body("soon", "6", 2).is_err());
        assert_eq!(limit_body(2, "br2", "5120", "0").unwrap(), json!({"scope": "repository", "target": "br2", "uploadKiB": 5120, "downloadKiB": 0}));
        let r = json!({"id": "br1", "name": "nas-local"});
        let servers = vec![("e1".to_string(), "nas-01".to_string())];
        let (f, label) = maintenance_form(&r, "verify", &servers);
        assert_eq!(f.body(), json!({"environmentId": "e1", "mode": "metadata", "sample": 10}));
        assert_eq!((f.path.as_str(), label.as_str()), ("/api/backup-repositories/br1/verify", "Check Integrity of nas-local"));
        let (f, label) = maintenance_form(&r, "measure", &servers);
        assert_eq!((f.body(), label.as_str()), (json!({"environmentId": "e1"}), "Measure nas-local"));
        let (f, _) = restore_form(&r, &servers);
        let mut f = f;
        set(&mut f, "target", "/srv/restore");
        assert_eq!(f.body(), json!({"environmentId": "e1", "snapshot": "latest", "path": "", "target": "/srv/restore"}));
        let f = replication_form(&r, &[r.clone(), json!({"id": "br2", "name": "B2"})], &servers, &json!({"from": "", "environmentId": ""}), 0);
        assert_eq!(f.body(), json!({"from": "", "environmentId": ""}));
        assert_eq!(grouped(20480), "20,480");
        assert_eq!(rate(5120, "repository B2 offsite"), "5,120 KiB/s (repository B2 offsite)");
    }

    #[test]
    fn a_row_menu_is_shut_as_the_webs_buttons() {
        let d = demo_data();
        let m = menu(&d.repositories[1], 2, 2);
        assert!(m[0].2, "Measure waits for the running check");
        assert!(!m[1].2);
        assert_eq!(m.last().map(|x| x.1.clone()), Some(Do::Follow("jq2".into(), "App databases".into())));
        let m = menu(&d.repositories[0], 2, 1);
        assert!(m[6].2, "Replication needs another repository");
    }
}
