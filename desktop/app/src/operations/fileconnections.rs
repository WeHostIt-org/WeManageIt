//! File Connections (File Sharing), as the web's page: the servers
//! WeManageIt reaches as a client over SFTP, FTPS or WebDAV, filtered by
//! words and protocol, with Browse and Test on each; then the Transfer
//! Jobs, each opening as its own page (the web's ?job=): From And To,
//! What To Transfer, Schedule And Alerts and Recent Runs, with Save, Dry
//! Run and Run Now. New Connection, Edit Connection (with Test), Browse
//! (a connection's folders, with Download) and a job's form are native. A
//! job changed in the Flow Builder is read-only here; Open In Flow
//! Builder and All Runs In Executions open the browser, as does deleting
//! a connection or a job (a permanent delete).

use std::cell::RefCell;
use std::collections::HashMap;
use std::rc::Rc;
use std::sync::Mutex;

use serde_json::{json, Value};

use super::catalog::{list, n, s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::{check, choose, input, legend, muted};
use crate::kube::{act, notice, one, row, sec, t, two_own, Cx};
use crate::{KRow, KSec, TableCell};

/// The protocols a connection speaks: id, words, what the choice card says.
const PROTOCOLS: [(&str, &str, &str); 4] = [
    ("sftp", "SFTP", "SSH Credential, pinned host key"),
    ("ftps", "FTPS", "Explicit or implicit TLS"),
    ("webdav", "WebDAV", "HTTPS URL"),
    ("later", "SMB, NFS", "Later"),
];
/// The list's protocol filter.
const FILTERS: [(&str, &str); 4] = [("", "All Protocols"), ("sftp", "SFTP"), ("ftps", "FTPS"), ("webdav", "WebDAV")];
const MODES: [(&str, &str, &str); 3] = [
    ("copy", "Copy", "Source stays as it is"),
    ("move", "Move", "Source files are removed after a verified copy"),
    ("sync", "Sync", "Make the target match the source"),
];
const WEEKDAYS: [(&str, &str, &str); 7] = [
    ("mon", "Mon", "Monday"),
    ("tue", "Tue", "Tuesday"),
    ("wed", "Wed", "Wednesday"),
    ("thu", "Thu", "Thursday"),
    ("fri", "Fri", "Friday"),
    ("sat", "Sat", "Saturday"),
    ("sun", "Sun", "Sunday"),
];
const OVERWRITE: [(&str, &str); 3] = [("ifNewer", "Replace If Newer"), ("never", "Never Replace"), ("always", "Always Replace")];
const VERIFY: [(&str, &str); 2] = [("sha256", "SHA-256 When Both Ends Support It"), ("size", "Size Only")];
/// The job's panels whose rows are its form.
const FORM_PANELS: [&str; 3] = ["tj-ends", "tj-what", "tj-sched"];

/// The Transfer Job open as its own page ("new" for a new one), read off
/// the UI thread with the page's data.
static OPEN: Mutex<String> = Mutex::new(String::new());

#[derive(Default, Clone)]
struct Filter {
    query: String,
    protocol: usize,
}

#[derive(Default, Clone)]
struct Browse {
    conn: Value,
    dir: String,
    listing: Option<Value>,
    busy: bool,
    error: String,
}

thread_local! {
    static FILTER: RefCell<Filter> = RefCell::new(Filter::default());
    /// A Test's words under a connection's Last Check, by id.
    static TESTING: RefCell<HashMap<String, String>> = RefCell::new(HashMap::new());
    /// The open job's form as changed: (job id, form). Empty: as saved.
    static DRAFT: RefCell<(String, Value)> = const { RefCell::new((String::new(), Value::Null)) };
    /// The last Dry Run's answer.
    static DRY: RefCell<Value> = const { RefCell::new(Value::Null) };
    /// Words over the job's panels: (words, tone 1 info, 3 error).
    static NOTE: RefCell<(String, i32)> = const { RefCell::new((String::new(), 0)) };
    static BROWSE: RefCell<Browse> = RefCell::new(Browse::default());
}

fn open_id() -> String {
    OPEN.lock().map(|o| o.clone()).unwrap_or_default()
}

fn set_open(id: &str) {
    if let Ok(mut o) = OPEN.lock() {
        *o = id.to_string();
    }
}

fn enc(x: &str) -> String {
    crate::search::encode(x)
}

fn yes(v: &Value, key: &str) -> bool {
    v[key].as_bool() == Some(true)
}

fn strs(v: &Value) -> Vec<String> {
    arr(v).iter().filter_map(Value::as_str).map(str::to_string).collect()
}

fn set_note(words: impl Into<String>, tone: i32) {
    NOTE.with(|x| *x.borrow_mut() = (words.into(), tone));
}

// ---- Data ------------------------------------------------------------------------------

fn answer(r: wemanageit::Result<Value>) -> Value {
    match r {
        Ok(v) => v,
        Err(e) => json!({ "error": crate::pages::explain(&e) }),
    }
}

/// The connections and jobs, the workspaces (whose Credentials sign in),
/// and with a job open: the job, the active shares, the connections it may
/// use and the Alerters.
pub async fn extra(client: &wemanageit::Client) -> Value {
    let get = |p: String| async move { client.call("GET", &p, &[], None).await };
    let (connections, error) = match get("/api/file-connections".into()).await {
        Ok(v) => (v, String::new()),
        Err(e) => (Value::Null, crate::pages::explain(&e)),
    };
    let jobs = answer(get("/api/transfer-jobs".into()).await);
    let workspaces = get("/api/workspaces".into()).await.unwrap_or_else(|_| json!([]));
    let id = open_id();
    let mut x = json!({ "connections": connections, "error": error, "jobs": jobs, "workspaces": workspaces, "open": id });
    if !id.is_empty() {
        if id != "new" {
            x["job"] = answer(get(format!("/api/transfer-jobs/{}", enc(&id))).await);
        }
        x["shares"] = get("/api/file-shares".into()).await.unwrap_or_else(|_| json!([]));
        // Only administrators list Alerters; others keep the chosen ones.
        x["alerters"] = get("/api/alerters".into()).await.unwrap_or_else(|_| json!([]));
    }
    x
}

/// The web harness's Alerters, when the demo data has none.
fn demo_alerters() -> Value {
    json!([
        {"id": "al1", "name": "Ops email", "enabled": true},
        {"id": "al2", "name": "Phone push", "enabled": true},
        {"id": "al3", "name": "Team webhook", "enabled": true}
    ])
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let id = open_id();
    let mut x = json!({
        "connections": d["/file-connections"],
        "error": "",
        "jobs": d["/transfer-jobs"],
        "workspaces": d["/workspaces"],
        "open": id,
    });
    if !id.is_empty() {
        if id != "new" {
            x["job"] = d[format!("/transfer-jobs/{id}").as_str()].clone();
        }
        x["shares"] = d["/file-shares"].clone();
        x["alerters"] = if d["/alerters"].is_array() { d["/alerters"].clone() } else { demo_alerters() };
    }
    x
}

/// `file-connections+job` (Photos to offsite), `+job-new` and `+job-flow`
/// (a job changed in the Flow Builder); anything else shows the list.
pub fn demo_view(which: &str) {
    let id = match which {
        "job" => "tj1",
        "job-new" => "new",
        "job-flow" => "tj3",
        _ => "",
    };
    set_open(id);
    DRAFT.with(|x| *x.borrow_mut() = (String::new(), Value::Null));
    DRY.with(|x| *x.borrow_mut() = Value::Null);
    set_note("", 0);
}

/// `+new`, `+edit-sftp`, `+edit-webdav`, `+edit-ftps` and `+browse`
/// (Accountant WebDAV), over the list as the web shots.
pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    let conn = |cid: &str| arr(&x["connections"]).into_iter().find(|c| s(c, "id") == cid);
    let with_creds = |mut f: Form| {
        demo_creds(&mut f);
        f
    };
    match id {
        "new" => Some(with_creds(connection_form(None, &x))),
        "edit-sftp" => conn("fc1").map(|c| with_creds(connection_form(Some(&c), &x))),
        "edit-webdav" => conn("fc2").map(|c| with_creds(connection_form(Some(&c), &x))),
        "edit-ftps" => conn("fc3").map(|c| with_creds(connection_form(Some(&c), &x))),
        "browse" => conn("fc2").map(|c| {
            let d = demo_data();
            let b = Browse { conn: c, dir: "/".into(), listing: Some(d["/file-connections/fc2/files?path=%2F"].clone()), ..Default::default() };
            BROWSE.with(|x| *x.borrow_mut() = b.clone());
            browse_form(&b)
        }),
        _ => None,
    }
}

/// The demo's Credentials of every workspace, as the web harness answers.
fn demo_creds(f: &mut Form) {
    let d = demo_data();
    let mut all = json!({});
    for w in arr(&f.data["workspaces"]) {
        let id = s(&w, "id").into_owned();
        all[&id] = d[format!("/connection-resources?workspaceId={id}").as_str()].clone();
        if all[&id].is_null() {
            all[&id] = json!([]);
        }
    }
    f.data["creds"] = all;
    adjust_conn(f);
}

fn page(app: &crate::App) -> Option<Value> {
    page_data(app).map(|(_, x)| x)
}

fn username(app: &crate::App) -> String {
    use slint::ComponentHandle;
    app.ui.upgrade().map(|ui| ui.global::<crate::AppState>().get_username().to_string()).unwrap_or_default()
}

// ---- Words, as the web's model.ts -------------------------------------------------------

/// The web's connectionProtocolLabel: "FTPS (explicit)".
fn protocol_label(c: &Value) -> String {
    match &*s(c, "protocol") {
        "sftp" => "SFTP".into(),
        "webdav" => "WebDAV".into(),
        "ftps" => format!("FTPS ({})", if s(&c["options"], "tls") == "implicit" { "implicit" } else { "explicit" }),
        p => p.to_uppercase(),
    }
}

/// The web's defaultPort: 22, 21 (990 with implicit TLS), 443.
fn default_port(protocol: &str, tls: &str) -> i64 {
    match protocol {
        "sftp" => 22,
        "ftps" if tls == "implicit" => 990,
        "ftps" => 21,
        _ => 443,
    }
}

/// The web's credentialType: the Credential type a protocol signs in with.
fn credential_type(protocol: &str) -> &'static str {
    if protocol == "sftp" {
        "ssh"
    } else {
        "basic_auth"
    }
}

fn host_text(h: &str) -> String {
    if h.contains(':') {
        format!("[{h}]")
    } else {
        h.to_string()
    }
}

/// The web's connectionAddress: WebDAV as its HTTPS address, the others as
/// host:port with the base folder under it.
fn address(c: &Value) -> (String, String) {
    let base = s(c, "basePath");
    let base = if base == "/" { "" } else { base.as_ref() };
    let port = n(c, "port");
    if s(c, "protocol") == "webdav" {
        let port = if port != 0 && port != 443 { format!(":{port}") } else { String::new() };
        return (format!("https://{}{port}{base}", host_text(&s(c, "host"))), String::new());
    }
    (format!("{}:{port}", host_text(&s(c, "host"))), base.to_string())
}

/// The web's savedByText.
fn saved_by(c: &Value) -> String {
    if s(c, "source") == "ssh-server" {
        "From Infrastructure → SSH Servers".into()
    } else if yes(c, "adminSaved") || s(c, "savedBy").is_empty() {
        "Saved by an administrator".into()
    } else {
        format!("Saved by {}", s(c, "savedBy"))
    }
}

/// The web's credentialText: "cdn-dav (password, pinned certificate)".
fn credential_text(c: &Value) -> String {
    let name = s(c, "credentialName");
    if name.is_empty() {
        return "None".into();
    }
    let sftp = s(c, "protocol") == "sftp";
    let mut parts = vec![if sftp { "ssh" } else { "password" }];
    if !sftp && yes(&c["options"], "pinCertificate") {
        parts.push("pinned certificate");
    }
    format!("{name} ({})", parts.join(", "))
}

/// The web's usedByText.
fn used_by_text(c: &Value) -> String {
    let used = strs(&c["usedBy"]);
    if used.is_empty() {
        "Not Used".into()
    } else {
        used.iter().map(|u| format!("Share “{u}”")).collect::<Vec<_>>().join(" · ")
    }
}

/// The web's checkTime: the time today, else the day.
fn check_time(at: &str, now: i64) -> String {
    let tz = jiff::tz::TimeZone::system();
    let (Ok(ts), Ok(nw)) = (at.parse::<jiff::Timestamp>(), jiff::Timestamp::from_second(now)) else { return String::new() };
    let (d, n) = (ts.to_zoned(tz.clone()), nw.to_zoned(tz));
    if d.date() == n.date() {
        d.strftime("%I:%M %p").to_string()
    } else {
        d.strftime("%b %-d").to_string()
    }
}

/// The web's lastCheckText: (words, cell tone).
fn last_check(c: &Value, now: i64) -> (String, i32) {
    let at = s(c, "lastCheck");
    if at.is_empty() {
        return ("Not Checked".into(), 4);
    }
    let when = check_time(&at, now);
    if yes(c, "lastOk") {
        return (format!("OK · {when}"), 1);
    }
    let result = s(c, "lastResult").to_lowercase();
    let word = if result.contains("certificate") {
        "Certificate Changed"
    } else if result.contains("host key") {
        "Host Key Changed"
    } else {
        "Failed"
    };
    (format!("{word} · {when}"), 3)
}

/// The web's testText.
fn test_text(r: &Value) -> String {
    if !yes(r, "ok") {
        let m = s(r, "message");
        return if m.is_empty() { "Failed".into() } else { m.into_owned() };
    }
    let entries = n(r, "entries");
    let words = if entries == 1 { "1 entry".to_string() } else { format!("{entries} entries") };
    format!("Connected · {words} · {:.1} s", r["seconds"].as_f64().unwrap_or(0.0))
}

fn host_ok(h: &str) -> bool {
    let h = h.trim();
    let scheme = h.find("://").is_some_and(|i| i > 0 && h[..i].chars().all(|c| c.is_ascii_alphabetic()));
    !h.is_empty() && !h.chars().any(|c| c.is_whitespace() || c == '/') && !scheme
}

fn port_ok(p: &str) -> bool {
    p.trim().parse::<i64>().is_ok_and(|n| (1..=65535).contains(&n))
}

fn folder_ok(p: &str) -> bool {
    p.trim().is_empty() || p.trim().starts_with('/')
}

/// The web's connectionProblem: "" when the dialog reads. Each field
/// also shows its own rule (`valid`); Save waits for all of them.
fn connection_problem(name: &str, host: &str, port: &str, base: &str, credential: &str) -> String {
    if name.trim().is_empty() {
        "Enter a name.".into()
    } else if host.trim().is_empty() {
        "Enter the host.".into()
    } else if !host_ok(host) {
        "Enter only the host name or address, without a scheme or path.".into()
    } else if !port_ok(port) {
        "The port must be from 1 to 65535.".into()
    } else if !folder_ok(base) {
        "The base folder is an absolute path, such as /outbound.".into()
    } else if credential.is_empty() {
        "Choose a Credential.".into()
    } else {
        String::new()
    }
}

fn mode_label(m: &str) -> String {
    MODES.iter().find(|x| x.0 == m).map(|x| x.1.to_string()).unwrap_or_else(|| m.to_string())
}

/// The web's scheduleText: "Daily 06:00", "Every 30 minutes".
fn schedule_text(sc: &Value) -> String {
    let tz = s(sc, "timezone");
    let zone = if tz.is_empty() || tz == "UTC" { String::new() } else { format!(" {tz}") };
    let every = n(sc, "every");
    match &*s(sc, "kind") {
        "manual" => "Only When Run".into(),
        "minutes" if every == 1 => "Every minute".into(),
        "minutes" => format!("Every {every} minutes"),
        "hours" if every == 1 => "Every hour".into(),
        "hours" => format!("Every {every} hours"),
        "daily" => format!("Daily {}{zone}", s(sc, "time")),
        "weekly" => {
            let on = strs(&sc["weekdays"]);
            let days: Vec<&str> = WEEKDAYS.iter().filter(|d| on.iter().any(|x| x == d.0)).map(|d| if on.len() == 1 { d.2 } else { d.1 }).collect();
            format!("Weekly, {} {}{zone}", days.join(", "), s(sc, "time"))
        }
        "cron" => format!("Cron {}{zone}", s(sc, "expression")),
        k => k.to_string(),
    }
}

/// The web's whenText in a time zone: "14:30" today, "Tomorrow 06:00",
/// "Sun 02:00" within a week, else "18 Nov 02:00".
fn when_in(at: &str, now: i64, tz: &jiff::tz::TimeZone) -> String {
    let (Ok(ts), Ok(nw)) = (at.parse::<jiff::Timestamp>(), jiff::Timestamp::from_second(now)) else { return String::new() };
    let (d, n) = (ts.to_zoned(tz.clone()), nw.to_zoned(tz.clone()));
    let days = n.date().until(d.date()).map(|s| s.get_days()).unwrap_or(0);
    let clock = d.strftime("%H:%M").to_string();
    match days {
        0 => clock,
        1 => format!("Tomorrow {clock}"),
        -1 => format!("Yesterday {clock}"),
        x if x.abs() < 7 => format!("{} {clock}", d.strftime("%a")),
        _ => d.strftime("%-d %b %H:%M").to_string(),
    }
}

fn when_text(at: &str) -> String {
    when_in(at, super::now(), &jiff::tz::TimeZone::system())
}

/// The web's countText: "1,204".
fn count_text(n: i64) -> String {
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

fn files_text(n: i64) -> String {
    if n == 1 {
        "1 file".into()
    } else {
        format!("{} files", count_text(n))
    }
}

/// The web's transferBytes: decimal units, "318 MB", "1.9 GB".
fn transfer_bytes(n: i64) -> String {
    let units = ["B", "KB", "MB", "GB", "TB"];
    let mut v = n as f64;
    let mut i = 0;
    while v >= 1000.0 && i < units.len() - 1 {
        v /= 1000.0;
        i += 1;
    }
    if v >= 10.0 || i == 0 {
        format!("{} {}", v.round(), units[i])
    } else {
        format!("{} {}", (v * 10.0).round() / 10.0, units[i])
    }
}

/// The web's durationText: "45 s", "3 min 12 s".
fn duration_text(from: &str, to: &str) -> String {
    let (Some(a), Some(b)) = (super::secs(from), super::secs(to)) else { return String::new() };
    let s = (b - a).max(0);
    if s < 60 {
        format!("{s} s")
    } else if s < 3600 {
        format!("{} min {} s", s / 60, s % 60)
    } else {
        format!("{} h {} min", s / 3600, (s % 3600) / 60)
    }
}

/// The web's runText: (words, cell tone, the first failure).
fn run_text(r: Option<&Value>) -> (String, i32, String) {
    let Some(r) = r else { return ("Never Run".into(), 4, String::new()) };
    let first = s(r, "firstFailure").into_owned();
    match &*s(r, "state") {
        "pending" => return ("Queued".into(), 4, String::new()),
        "running" => return ("Running".into(), 4, String::new()),
        "cancelled" => return ("Cancelled".into(), 2, String::new()),
        "failed" => return (if first.is_empty() { "Failed".into() } else { format!("Failed · {first}") }, 3, first),
        _ => {}
    }
    let mut parts = vec!["Done".to_string()];
    if n(r, "copied") > 0 || n(r, "failed") == 0 {
        parts.push(files_text(n(r, "copied")));
    }
    if n(r, "bytes") > 0 {
        parts.push(transfer_bytes(n(r, "bytes")));
    }
    if n(r, "failed") > 0 {
        parts.push(format!("{} failed", count_text(n(r, "failed"))));
        return (parts.join(" · "), 2, first);
    }
    (parts.join(" · "), 1, String::new())
}

/// The web's runsLabel.
fn runs_label(runs: &[Value]) -> String {
    let ok = runs.iter().filter(|r| s(r, "state") == "succeeded").count();
    let bad = runs.iter().filter(|r| s(r, "state") == "failed").count();
    let head = if runs.len() == 1 { "Last run".to_string() } else { format!("Last {} runs", runs.len()) };
    format!("{head}: {ok} succeeded, {bad} failed")
}

fn action_label(a: &str) -> String {
    match a {
        "copy" => "Copy".into(),
        "replace" => "Replace".into(),
        "move" => "Move".into(),
        "trash" => "Move To Trash".into(),
        x => x.to_string(),
    }
}

fn split_patterns(x: &str) -> Vec<String> {
    x.split(',').map(str::trim).filter(|p| !p.is_empty()).map(str::to_string).collect()
}

/// The web's jobForm: the form from a saved job, or a new job's defaults
/// in this computer's time zone.
fn job_form(j: Option<&Value>, zone: &str) -> Value {
    let null = Value::Null;
    let j = j.unwrap_or(&null);
    let sc = &j["schedule"];
    let o = &j["options"];
    let tz = if s(sc, "timezone").is_empty() {
        if zone.is_empty() {
            "UTC".to_string()
        } else {
            zone.to_string()
        }
    } else {
        s(sc, "timezone").into_owned()
    };
    let kind = if s(sc, "kind").is_empty() { "daily".to_string() } else { s(sc, "kind").into_owned() };
    let or = |v: &Value, k: &str, d: &str| if s(v, k).is_empty() { d.to_string() } else { s(v, k).into_owned() };
    let every = if n(sc, "every") > 0 {
        n(sc, "every")
    } else if kind == "hours" {
        1
    } else {
        30
    };
    let days = strs(&sc["weekdays"]);
    let alerters = strs(&j["alerters"]);
    json!({
        "name": s(j, "name"),
        "workspaceId": s(j, "workspaceId"),
        "mode": or(j, "mode", "copy"),
        "sourceKind": or(&j["source"], "kind", "connection"),
        "sourceId": s(&j["source"], "id"),
        "sourcePath": or(&j["source"], "path", "/"),
        "targetKind": or(&j["target"], "kind", "share"),
        "targetId": s(&j["target"], "id"),
        "targetPath": or(&j["target"], "path", "/"),
        "include": strs(&o["include"]).join(", "),
        "exclude": strs(&o["exclude"]).join(", "),
        "newerThan": if n(o, "newerThanDays") > 0 { n(o, "newerThanDays").to_string() } else { String::new() },
        "largerThan": n(o, "largerThan"),
        "overwrite": or(o, "overwrite", "ifNewer"),
        "verify": or(o, "verify", "sha256"),
        "mirrorDeletions": yes(o, "mirrorDeletions"),
        "runs": kind,
        "every": every.to_string(),
        "at": format!("{} {tz}", or(sc, "time", "06:00")),
        "weekdays": if days.is_empty() { vec!["mon".to_string()] } else { days },
        "expression": s(sc, "expression"),
        "timezone": tz,
        "alert": !alerters.is_empty(),
        "alerters": alerters,
    })
}

/// The web's parseAt: "06:00 Europe/London" (the zone optional) as a time
/// and a zone.
fn parse_at(text: &str, zone: &str) -> Option<(String, String)> {
    let mut parts = text.split_whitespace();
    let clock = parts.next()?;
    let tz = parts.next();
    if parts.next().is_some() {
        return None;
    }
    let (h, m) = clock.split_once(':')?;
    let ok = |x: &str, max: u32| (1..=2).contains(&x.len()) && x.chars().all(|c| c.is_ascii_digit()) && x.parse::<u32>().is_ok_and(|v| v <= max);
    if !ok(h, 23) || m.len() != 2 || !ok(m, 59) {
        return None;
    }
    Some((format!("{:02}:{m}", h.parse::<u32>().ok()?), tz.unwrap_or(zone).to_string()))
}

/// The web's jobInput: the request body, or what to fix.
fn job_input(f: &Value, version: Option<i64>) -> Result<Value, String> {
    let name = s(f, "name").trim().to_string();
    if name.is_empty() {
        return Err("Enter a name.".into());
    }
    if name.chars().count() > 70 {
        return Err("The name is at most 70 characters.".into());
    }
    if s(f, "workspaceId").is_empty() {
        return Err("Choose a workspace.".into());
    }
    if s(f, "sourceId").is_empty() {
        return Err("Choose the source.".into());
    }
    if s(f, "targetId").is_empty() {
        return Err("Choose the target.".into());
    }
    if !folder_ok(&s(f, "sourcePath")) || !folder_ok(&s(f, "targetPath")) {
        return Err("A folder is an absolute path, such as /outbound.".into());
    }
    let newer = s(f, "newerThan").trim().to_lowercase();
    let number = newer.trim_end_matches("days").trim_end_matches("day").trim();
    let days = if number.is_empty() { Some(0) } else { number.parse::<i64>().ok().filter(|_| number.chars().all(|c| c.is_ascii_digit())) };
    let Some(days) = days.filter(|d| *d <= 3650) else { return Err("Only Files Newer Than is 0 to 3650 days.".into()) };
    let tz = s(f, "timezone").into_owned();
    let runs = s(f, "runs").into_owned();
    let schedule = match runs.as_str() {
        "manual" => json!({"kind": "manual", "timezone": tz}),
        "minutes" | "hours" => {
            let max = if runs == "minutes" { 59 } else { 23 };
            let every = s(f, "every").trim().parse::<i64>().ok().filter(|e| (1..=max).contains(e));
            let Some(every) = every else {
                return Err(format!("Every N {} is 1 to {max}.", if runs == "minutes" { "Minutes" } else { "Hours" }));
            };
            json!({"kind": runs, "every": every, "timezone": tz})
        }
        "daily" | "weekly" => {
            let Some((time, zone)) = parse_at(&s(f, "at"), &tz) else { return Err("Give the time as HH:MM, then a time zone if needed.".into()) };
            let days = strs(&f["weekdays"]);
            if runs == "weekly" && days.is_empty() {
                return Err("Choose the days to run on.".into());
            }
            let mut sc = json!({"kind": runs, "time": time, "timezone": zone});
            if runs == "weekly" {
                sc["weekdays"] = json!(days);
            }
            sc
        }
        "cron" => {
            let e = s(f, "expression").trim().to_string();
            if e.is_empty() {
                return Err("Give a cron expression, such as 0 2 * * *.".into());
            }
            json!({"kind": "cron", "expression": e, "timezone": tz})
        }
        _ => return Err("Choose when the job runs.".into()),
    };
    let alert = yes(f, "alert");
    let alerters = strs(&f["alerters"]);
    if alert && alerters.is_empty() {
        return Err("Choose the Alerters to alert, or No Alert.".into());
    }
    let path = |k: &str| {
        let p = s(f, k).trim().to_string();
        if p.is_empty() {
            "/".to_string()
        } else {
            p
        }
    };
    let mut body = json!({
        "name": name,
        "workspaceId": s(f, "workspaceId"),
        "mode": s(f, "mode"),
        "source": {"kind": s(f, "sourceKind"), "id": s(f, "sourceId"), "path": path("sourcePath")},
        "target": {"kind": s(f, "targetKind"), "id": s(f, "targetId"), "path": path("targetPath")},
        "options": {
            "include": split_patterns(&s(f, "include")),
            "exclude": split_patterns(&s(f, "exclude")),
            "newerThanDays": days,
            "largerThan": n(f, "largerThan"),
            "overwrite": s(f, "overwrite"),
            "verify": s(f, "verify"),
            "mirrorDeletions": s(f, "mode") == "sync" && yes(f, "mirrorDeletions"),
        },
        "schedule": schedule,
        "alerters": if alert { alerters } else { vec![] },
    });
    if let Some(v) = version {
        body["version"] = json!(v);
    }
    Ok(body)
}

fn zone() -> String {
    jiff::tz::TimeZone::system().iana_name().unwrap_or("UTC").to_string()
}

// ---- The list --------------------------------------------------------------------------

fn shown(x: &Value) -> Vec<Value> {
    let f = FILTER.with(|f| f.borrow().clone());
    let q = f.query.trim().to_lowercase();
    let proto = FILTERS[f.protocol.min(FILTERS.len() - 1)].0;
    arr(&x["connections"])
        .into_iter()
        .filter(|c| proto.is_empty() || s(c, "protocol") == proto)
        .filter(|c| {
            let mut words = vec![s(c, "name").into_owned(), s(c, "host").into_owned(), s(c, "basePath").into_owned(), s(c, "credentialName").into_owned()];
            words.extend(strs(&c["usedBy"]));
            q.is_empty() || words.join(" ").to_lowercase().contains(&q)
        })
        .collect()
}

fn connection_row(c: &Value, now: i64) -> KRow {
    let ssh = s(c, "source") == "ssh-server";
    let name = if ssh { format!("{} (SSH Server)", s(c, "name")) } else { s(c, "name").into_owned() };
    let (addr, folder) = address(c);
    let (check, tone) = last_check(c, now);
    let testing = TESTING.with(|t| t.borrow().get(&*s(c, "id")).cloned().unwrap_or_default());
    let mut acts = t("");
    acts.button = "Browse".into();
    if !ssh {
        acts.button2 = "Test".into();
        acts.plain2 = true;
    }
    row(vec![
        t(name).link().sub(saved_by(c)),
        t(protocol_label(c)),
        t(addr).mono().sub(folder).submono(),
        t(credential_text(c)),
        t(used_by_text(c)),
        t(check).tone(tone).sub(testing),
        acts,
    ])
}

fn end_text(e: &Value) -> String {
    let name = s(e, "name");
    let name = if !name.is_empty() {
        name.into_owned()
    } else if s(e, "kind") == "share" {
        "Unavailable Share".into()
    } else {
        "Unavailable Connection".into()
    };
    let p = s(e, "path");
    if p.is_empty() || p == "/" {
        name
    } else {
        format!("{name} {p}")
    }
}

fn next_run(j: &Value) -> String {
    let next = s(j, "nextRun");
    if !next.is_empty() {
        when_text(&next)
    } else if s(&j["schedule"], "kind") == "manual" {
        "Only When Run".into()
    } else {
        "—".into()
    }
}

fn job_row(j: &Value) -> KRow {
    let note = if yes(j, "flowMissing") {
        "Flow Missing"
    } else if yes(j, "editedInFlowBuilder") {
        "Edited In Flow Builder"
    } else {
        ""
    };
    let (last, tone, first) = run_text(arr(&j["runs"]).first());
    row(vec![
        t(s(j, "name").into_owned()).link().sub(note),
        t(mode_label(&s(j, "mode"))),
        t(format!("{} → {}", end_text(&j["source"]), end_text(&j["target"]))),
        t(schedule_text(&j["schedule"])),
        t(last).tone(tone).sub(first),
        t(next_run(j)),
    ])
}

fn jobs_sec(x: &Value) -> Vec<KSec> {
    let jobs = arr(&x["jobs"]);
    let mut k = crate::kube::table(
        sec("tj-list", 0, "Transfer Jobs"),
        &["JOB", "MODE", "FROM → TO", "SCHEDULE", "LAST RUN", "NEXT RUN"],
        // Last Run wide enough for "Done · 142 files · 1.9 GB" beside Next Run.
        &[0.18, 0.07, 0.25, 0.14, 0.23, 0.13],
        jobs.iter().map(job_row).collect(),
    );
    k.actions = super::model(vec![act("tj-new", "New Transfer Job", true)]);
    if x["jobs"]["error"].is_string() {
        k.error = s(&x["jobs"], "error").into_owned().into();
    } else if !x["jobs"].is_array() {
        k.note = "Loading Transfer Jobs…".into();
    } else if jobs.is_empty() {
        let mut e = sec("tj-empty", 14, "No Transfer Jobs Yet");
        e.note = "A Transfer Job copies, moves or syncs files between shares and File Connections, on a schedule or when run.".into();
        return vec![k, e];
    }
    vec![k]
}

fn draw_list(st: &crate::AppState, x: &Value) {
    // The web's list has no breadcrumbs.
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(FILE_CONNECTIONS.title.into());
    let now = super::now();
    let mut bands = vec![];
    let error = s(x, "error");
    if !error.is_empty() {
        bands.push(one(notice(&error, 3)));
    }
    let f = FILTER.with(|f| f.borrow().clone());
    let list = shown(x);
    let mut k = crate::kube::table(
        sec("fc-list", 0, "File Connections"),
        &["CONNECTION", "PROTOCOL", "ADDRESS", "CREDENTIAL", "USED BY", "LAST CHECK", ""],
        &[0.17, 0.09, 0.21, 0.15, 0.12, 0.13, 0.13],
        list.iter().map(|c| connection_row(c, now)).collect(),
    );
    k.bar = super::model(vec![input("", &f.query, "Filter", ""), choose("", &FILTERS.map(|x| x.1.to_string()), f.protocol, "")]);
    k.footer = "Private network addresses are only reachable for connections an administrator saved. Cloud metadata addresses never are.".into();
    let total = arr(&x["connections"]).len();
    if !x["connections"].is_array() && error.is_empty() {
        k.note = "Loading connections…".into();
    }
    if x["connections"].is_array() && list.is_empty() {
        let mut e = sec("fc-empty", 14, if total > 0 { "No Connection Matches" } else { "No Connections Yet" });
        e.note = "A File Connection signs in to an SFTP, FTPS or WebDAV server with a Credential, so you can browse it or share a folder on it.".into();
        if total == 0 {
            e.buttons = super::model(vec![act("fc-new", "New Connection", true)]);
        }
        bands.push(crate::kube::joined(vec![k, e]));
    } else {
        bands.push(one(k));
    }
    let jobs = jobs_sec(x);
    bands.push(if jobs.len() > 1 { crate::kube::joined(jobs) } else { one(jobs.into_iter().next().unwrap_or_default()) });
    crate::panels::show(
        st,
        "file-connections",
        "Servers WeManageIt reaches as a client: to browse, or to put a gateway share in front of.",
        vec![item("fc-new", "New Connection", true)],
        bands,
    );
}

fn item(id: &str, label: &str, primary: bool) -> crate::ActionItem {
    crate::ActionItem { id: id.into(), label: label.into(), primary, needs_row: false, danger: false }
}

// ---- A Transfer Job --------------------------------------------------------------------

/// What a row of the job's form changes.
#[derive(Clone)]
enum Slot {
    None,
    Text(&'static str),
    Pick(&'static str, Vec<String>),
    Tick(&'static str),
    Member(&'static str, String),
}

struct FormPanel {
    sid: &'static str,
    title: &'static str,
    rows: Vec<(KRow, Slot)>,
    /// Each row in a cell of the grid (else across), and cells a line.
    cells: Vec<bool>,
    per: usize,
}

/// What the form's rows depend on beyond the form itself.
struct JobCx {
    is_new: bool,
    read_only: bool,
    run_as: String,
    owner_note: bool,
}

fn current_job(x: &Value) -> Option<Value> {
    x["job"]["id"].is_string().then(|| x["job"].clone())
}

/// The form as changed, or as the job was saved (a new job's defaults in
/// the default workspace).
fn form_now(x: &Value) -> Value {
    let id = open_id();
    let draft = DRAFT.with(|d| {
        let d = d.borrow();
        (d.0 == id && d.1.is_object()).then(|| d.1.clone())
    });
    if let Some(d) = draft {
        return d;
    }
    let job = current_job(x);
    let mut f = job_form(job.as_ref(), &zone());
    if job.is_none() && s(&f, "workspaceId").is_empty() {
        let ws = arr(&x["workspaces"]);
        let def = ws.iter().find(|w| yes(w, "default")).or(ws.first()).map(|w| s(w, "id").into_owned()).unwrap_or_default();
        f["workspaceId"] = json!(def);
    }
    f
}

fn dirty() -> bool {
    let id = open_id();
    DRAFT.with(|d| d.borrow().0 == id && d.borrow().1.is_object())
}

fn named(list: &Value, keep: fn(&Value) -> bool) -> Option<Vec<(String, String)>> {
    list.as_array().map(|a| a.iter().filter(|v| keep(v)).map(|v| (s(v, "id").into_owned(), s(v, "name").into_owned())).collect())
}

/// The web's End: a Location choice for a share or a File Connection,
/// keeping the saved one choosable when it is no longer listed.
fn location(x: &Value, kind: &str, id: &str, saved: &Value) -> (Vec<String>, Vec<String>, usize) {
    let share = kind == "share";
    let list = if share {
        named(&x["shares"], |v| s(v, "state").is_empty() || s(v, "state") == "active")
    } else {
        named(&x["connections"], |v| s(v, "source") != "ssh-server")
    };
    let Some(mut list) = list else { return (vec!["Loading…".into()], vec![String::new()], 0) };
    if !id.is_empty() && !list.iter().any(|x| x.0 == id) {
        let name = if s(saved, "id") == id && !s(saved, "name").is_empty() {
            s(saved, "name").into_owned()
        } else if share {
            "(Unavailable Share)".into()
        } else {
            "(Unavailable Connection)".into()
        };
        list.push((id.to_string(), name));
    }
    if id.is_empty() {
        let words = match (share, list.is_empty()) {
            (true, false) => "Choose a share",
            (false, false) => "Choose a connection",
            (true, true) => "No Shares",
            (false, true) => "No File Connections",
        };
        list.insert(0, (String::new(), words.into()));
    }
    let at = list.iter().position(|x| x.0 == id).unwrap_or(0);
    (list.iter().map(|x| x.1.clone()).collect(), list.into_iter().map(|x| x.0).collect(), at)
}

fn pick_of(key: &'static str, opts: &[(&str, &str)], at: &str, label: &str, hint: &str) -> (KRow, Slot) {
    let i = opts.iter().position(|o| o.0 == at).unwrap_or(0);
    (choose(label, &opts.iter().map(|o| o.1.to_string()).collect::<Vec<_>>(), i, hint), Slot::Pick(key, opts.iter().map(|o| o.0.to_string()).collect()))
}

fn job_panels(x: &Value, f: &Value, cx: &JobCx) -> Vec<FormPanel> {
    let job = current_job(x).unwrap_or(Value::Null);
    // From And To: the name and workspace, then the two ends side by side.
    let ws = arr(&x["workspaces"]);
    let mut ws_opts: Vec<(String, String)> = ws.iter().map(|w| (s(w, "id").into_owned(), s(w, "name").into_owned())).collect();
    if s(f, "workspaceId").is_empty() {
        ws_opts.insert(0, (String::new(), "Choose a workspace".into()));
    }
    let at = ws_opts.iter().position(|w| w.0 == s(f, "workspaceId")).unwrap_or(0);
    let mut wrow = choose(
        "Workspace",
        &ws_opts.iter().map(|w| w.1.clone()).collect::<Vec<_>>(),
        at,
        if cx.is_new { "The workspace the job’s Flow lives in." } else { "" },
    );
    wrow.off = !cx.is_new;
    let mut ends = vec![
        (input("Name", &s(f, "name"), "", ""), Slot::Text("name")),
        (wrow, Slot::Pick("workspaceId", ws_opts.into_iter().map(|w| w.0).collect())),
        (legend("Source", ""), Slot::None),
        (legend("Target", ""), Slot::None),
    ];
    let kinds: [(&str, &str); 2] = [("connection", "File Connection"), ("share", "Share")];
    let end = |side: &str| -> [(KRow, Slot); 3] {
        let (kind_key, id_key, path_key, saved) =
            if side == "source" { ("sourceKind", "sourceId", "sourcePath", &job["source"]) } else { ("targetKind", "targetId", "targetPath", &job["target"]) };
        let (labels, values, at) = location(x, &s(f, kind_key), &s(f, id_key), saved);
        let ph = if side == "source" { "/outbound" } else { "/northwind/{{date}}" };
        [
            pick_of(kind_key, &kinds, &s(f, kind_key), "Kind", ""),
            (choose("Location", &labels, at, ""), Slot::Pick(id_key, values)),
            // A path, in monospace as the web's.
            (mono_input(input("Folder", &s(f, path_key), ph, "")), Slot::Text(path_key)),
        ]
    };
    for (a, b) in end("source").into_iter().zip(end("target")) {
        ends.push(a);
        ends.push(b);
    }
    let n_ends = ends.len();
    // What To Transfer: the mode, the filters, then Mirror Deletions.
    let mode = s(f, "mode");
    let mut what: Vec<(KRow, Slot)> = MODES
        .iter()
        .map(|(id, label, detail)| {
            let mut r = check(label, detail, mode == *id);
            r.pick = 1;
            (r, Slot::Pick("mode", vec![id.to_string()]))
        })
        .collect();
    what.extend([
        (input("Include", &s(f, "include"), "*.pdf, *.xml", "Comma-separated, such as *.pdf"), Slot::Text("include")),
        (input("Exclude", &s(f, "exclude"), "*.tmp, .~*", ""), Slot::Text("exclude")),
        (input("Only Files Newer Than", &s(f, "newerThan"), "2 days", "Days; empty for all"), Slot::Text("newerThan")),
        pick_of("overwrite", &OVERWRITE, &s(f, "overwrite"), "When A File Exists", ""),
        pick_of("verify", &VERIFY, &s(f, "verify"), "Verify", ""),
    ]);
    let mut mirror = check(
        "Mirror Deletions (Sync Only)",
        "Files gone from the source are moved to .wmi-trash/<date>/ on the target, never removed",
        mode == "sync" && yes(f, "mirrorDeletions"),
    );
    mirror.off = mode != "sync";
    what.push((mirror, Slot::Tick("mirrorDeletions")));
    let mut what_cells = vec![true; what.len()];
    // Mirror Deletions is across, so Verify ends its line.
    if let Some(last) = what_cells.last_mut() {
        *last = false;
    }
    // Schedule And Alerts.
    let runs = s(f, "runs").into_owned();
    let mut run_opts = vec![("daily", "Daily At"), ("minutes", "Every N Minutes")];
    if runs == "hours" {
        run_opts.push(("hours", "Every N Hours"));
    }
    run_opts.extend([("weekly", "Weekly On"), ("cron", "Cron"), ("manual", "Only When Run")]);
    let mut sched = vec![pick_of("runs", &run_opts, &runs, "Runs", "")];
    match runs.as_str() {
        "daily" | "weekly" => sched.push((input("Time", &s(f, "at"), "06:00 Europe/London", "HH:MM, then a time zone"), Slot::Text("at"))),
        "minutes" | "hours" => sched.push((input(if runs == "minutes" { "Minutes" } else { "Hours" }, &s(f, "every"), "", ""), Slot::Text("every"))),
        "cron" => {
            sched.push((input("Cron Expression", &s(f, "expression"), "0 2 * * *", ""), Slot::Text("expression")));
            sched.push((input("Time Zone", &s(f, "timezone"), "", ""), Slot::Text("timezone")));
        }
        _ => {}
    }
    let alert = yes(f, "alert");
    sched.push(pick_of("alert", &[("alert", "Alert Chosen Alerters"), ("none", "No Alert")], if alert { "alert" } else { "none" }, "On Failure", ""));
    let mut run_as = input("Run As", &cx.run_as, "", "");
    run_as.off = true;
    sched.push((run_as, Slot::None));
    let mut sched_cells = vec![true; sched.len()];
    if runs == "weekly" {
        let on = strs(&f["weekdays"]);
        for (d, short, _) in WEEKDAYS {
            sched.push((check(short, "", on.iter().any(|x| x == d)), Slot::Member("weekdays", d.into())));
            sched_cells.push(true);
        }
    }
    if alert {
        let chosen = strs(&f["alerters"]);
        let mut rows: Vec<(KRow, Slot)> = vec![];
        match x["alerters"].as_array() {
            None => rows.push((muted("Loading Alerters…"), Slot::None)),
            Some(list) => {
                let unknown: Vec<&String> = chosen.iter().filter(|id| !list.iter().any(|a| s(a, "id") == id.as_str())).collect();
                if list.is_empty() && unknown.is_empty() {
                    rows.push((muted("No Alerters to choose. An administrator adds them under Notifications → Channels."), Slot::None));
                }
                for a in list {
                    let id = s(a, "id").into_owned();
                    let hint = if a["enabled"].as_bool() == Some(false) { "Disabled" } else { "" };
                    rows.push((check(&s(a, "name"), hint, chosen.contains(&id)), Slot::Member("alerters", id)));
                }
                for id in unknown {
                    let short: String = id.chars().take(8).collect();
                    rows.push((check(&format!("Alerter {short}"), "Only administrators can see its name", true), Slot::Member("alerters", id.clone())));
                }
            }
        }
        sched_cells.extend(rows.iter().map(|_| false));
        sched.extend(rows);
    }
    if cx.owner_note {
        sched.push((muted("Saving makes you the job’s owner: it then runs as you."), Slot::None));
        sched_cells.push(false);
    }
    let mut out = vec![
        FormPanel { sid: "tj-ends", title: "From And To", rows: ends, cells: vec![true; n_ends], per: 2 },
        FormPanel { sid: "tj-what", title: "What To Transfer", rows: what, cells: what_cells, per: 3 },
        FormPanel { sid: "tj-sched", title: "Schedule And Alerts", rows: sched, cells: sched_cells, per: 2 },
    ];
    if cx.read_only {
        for p in &mut out {
            for (r, _) in &mut p.rows {
                r.off = true;
            }
        }
    }
    out
}

/// The rows flowed `per` to a line: a row in a cell takes the next cell,
/// one across takes a line of its own (-1 an empty cell, -2 across).
fn flow(cells: &[bool], per: usize) -> Vec<f32> {
    let mut widths = vec![];
    let mut line: Vec<f32> = vec![];
    let close = |line: &mut Vec<f32>, widths: &mut Vec<f32>| {
        if !line.is_empty() {
            line.resize(per, -1.0);
            widths.append(line);
        }
    };
    for (i, c) in cells.iter().enumerate() {
        if *c {
            line.push(i as f32);
            if line.len() == per {
                close(&mut line, &mut widths);
            }
        } else {
            close(&mut line, &mut widths);
            let mut across = vec![i as f32, -2.0];
            across.resize(per, -1.0);
            widths.extend(across);
        }
    }
    close(&mut line, &mut widths);
    widths
}

fn form_sec(p: FormPanel) -> KSec {
    let mut k = sec(p.sid, 7, p.title);
    k.widths = super::model(flow(&p.cells, p.per));
    let n_rows = p.rows.len() as i32;
    k.rows = super::model(p.rows.into_iter().map(|r| r.0).collect());
    k.cols = if p.per >= 3 { 3 } else { 0 };
    if p.sid == "tj-ends" {
        // Source and Target each in the web's fieldset frame, from the
        // legends (rows 2 and 3) to the folders, an arrow by the locations.
        k.frame_from = 3;
        k.frame_to = n_rows;
        k.frame_arrow = 7;
        // Fields, with the web's .field room inside the fieldsets.
        k.frame_fields = true;
    }
    k
}

fn job_cx(x: &Value, user: &str) -> JobCx {
    let job = current_job(x);
    let is_new = open_id() == "new";
    let dirty = dirty();
    let owner = job.as_ref().map(|j| s(j, "owner").into_owned()).unwrap_or_default();
    let who = if is_new || dirty { user.to_string() } else { owner.clone() };
    JobCx {
        is_new,
        read_only: job.as_ref().is_some_and(|j| yes(j, "editedInFlowBuilder")),
        run_as: format!("{} (needs access to both ends)", if who.is_empty() { "You" } else { who.as_str() }),
        owner_note: job.is_some() && (is_new || dirty) && owner != user,
    }
}

fn runs_sec(job: Option<&Value>, f: &Value) -> KSec {
    let runs = job.map(|j| arr(&j["runs"])).unwrap_or_default();
    let last = runs.first();
    let fact = |label: &str, value: String| row(vec![t(label).sub(value)]);
    let mut rows = vec![];
    if !runs.is_empty() {
        // The web's run dots, oldest first (tone 30, the state in sub; the
        // web's aria label in sub2, read out for the first).
        let label = runs_label(&runs);
        rows.push(row(runs
            .iter()
            .rev()
            .map(|r| {
                let mut c = t("");
                c.tone = 30;
                c.sub = s(r, "state").into_owned().into();
                c.sub2 = label.clone().into();
                c
            })
            .collect()));
    }
    match last {
        Some(r) => {
            let (words, tone, _) = run_text(Some(r));
            let head = words.split(" · ").next().unwrap_or_default().to_string();
            let mut at = when_text(&s(r, "startedAt"));
            let took = duration_text(&s(r, "startedAt"), &s(r, "finishedAt"));
            if !took.is_empty() {
                at = format!("{at} · {took}");
            }
            rows.push(row(vec![t("Last Run").sub(format!("{head} {at}")).tone(tone)]));
            rows.push(fact("Copied", format!("{} · {}", files_text(n(r, "copied")), transfer_bytes(n(r, "bytes")))));
            rows.push(fact("Skipped", format!("{} (unchanged)", count_text(n(r, "skipped")))));
            if n(r, "moved") > 0 {
                rows.push(fact("Moved", count_text(n(r, "moved"))));
            }
            if n(r, "trashed") > 0 {
                rows.push(fact("Moved To Trash", count_text(n(r, "trashed"))));
            }
            rows.push(fact("Failed", count_text(n(r, "failed"))));
        }
        None => rows.push(fact("Last Run", "Never Run".into())),
    }
    let next = job.map(|j| s(j, "nextRun").into_owned()).unwrap_or_default();
    let next = if !next.is_empty() {
        when_text(&next)
    } else if s(f, "runs") == "manual" {
        "Only When Run".into()
    } else {
        String::new()
    };
    rows.push(fact("Next Run", crate::kube::dash(&next)));
    if job.is_some_and(|j| !yes(j, "flowMissing")) {
        rows.push(row(vec![t("").sub("All Runs In Executions").link()]));
    }
    let mut k = sec("tj-runs", 1, "Recent Runs");
    k.rows = super::model(rows);
    k.widths = super::model(vec![300.0]);
    k
}

fn dry_secs(r: &Value) -> Vec<KSec> {
    let fact = |label: &str, value: String| row(vec![t(label).sub(value)]);
    let mut rows = vec![
        fact("Would Copy", format!("{} · {}", files_text(n(r, "copied")), transfer_bytes(n(r, "bytes")))),
        fact("Would Skip", format!("{} (unchanged)", count_text(n(r, "skipped")))),
    ];
    if n(r, "moved") > 0 {
        rows.push(fact("Would Move", count_text(n(r, "moved"))));
    }
    if n(r, "trashed") > 0 {
        rows.push(fact("Would Move To Trash", count_text(n(r, "trashed"))));
    }
    rows.push(fact("Failed", count_text(n(r, "failed"))));
    let mut k = sec("tj-dry", 1, "Dry Run");
    k.meta = "Nothing was changed".into();
    k.rows = super::model(rows);
    k.widths = super::model(vec![300.0]);
    let mut out = vec![k];
    let failures = list(r, "failures");
    if !failures.is_empty() {
        let rows = failures.iter().map(|f| row(vec![t(s(f, "path").into_owned()).mono(), t(s(f, "error").into_owned())])).collect();
        out.push(crate::kube::table(sec("tj-dry-failures", 0, ""), &["Path", "Error"], &[0.5, 0.5], rows));
    }
    let actions = list(r, "actions");
    let rows: Vec<KRow> = actions
        .iter()
        .map(|a| row(vec![t(s(a, "path").into_owned()).mono(), t(action_label(&s(a, "action"))), t(transfer_bytes(n(a, "bytes"))).tone(21)]))
        .collect();
    let mut k = crate::kube::table(sec("tj-dry-actions", 0, ""), &["Path", "Action", "Size"], &[0.6, 0.22, 0.18], rows);
    if actions.is_empty() {
        k.note = "No file would change.".into();
    }
    out.push(k);
    out
}

fn draw_job(st: &crate::AppState, x: &Value) {
    let is_new = open_id() == "new";
    let job = current_job(x);
    let title = if is_new { "New Transfer Job".to_string() } else { job.as_ref().map(|j| s(j, "name").into_owned()).unwrap_or_else(|| "Transfer Job".into()) };
    st.set_list_crumbs(crate::kube::strings(&["File Sharing".into(), "Transfer Jobs".into(), title.clone()]));
    st.set_list_title(title.as_str().into());
    if !is_new && job.is_none() {
        let mut bands = vec![];
        if x["job"]["error"].is_string() {
            bands.push(one(notice(&s(&x["job"], "error"), 3)));
        } else {
            let mut k = sec("tj-loading", 5, "");
            k.rows = super::model(vec![row(vec![t("Loading Transfer Job…").tone(23)])]);
            bands.push(one(k));
        }
        return crate::panels::show(st, "file-connections", "", vec![], bands);
    }
    let f = form_now(x);
    let cx = job_cx(x, &st.get_username());
    let dirty = dirty();
    let mut bands = vec![];
    let (words, tone) = NOTE.with(|n| n.borrow().clone());
    if !words.is_empty() {
        bands.push(one(notice(&words, tone)));
    }
    let mut secs: Vec<KSec> = job_panels(x, &f, &cx).into_iter().map(form_sec).collect();
    let sched = secs.pop().unwrap_or_default();
    let what = secs.pop().unwrap_or_default();
    let ends = secs.pop().unwrap_or_default();
    let callout = notice(
        if cx.read_only {
            "This job’s Flow was changed in the Flow Builder, so this form is read-only. Change it in the Flow Builder."
        } else {
            "Saved as a Flow with one File Transfer node and this schedule. Edit it in the Flow Builder to add steps; this form then becomes read-only."
        },
        0,
    );
    let mut callout = callout;
    callout.id = "tj-callout".into();
    // The web's fs-callout info: the panel with a cyan left edge.
    callout.boxed = true;
    let mut first = two_own(ends, callout, 0.66);
    first.parts = super::model(vec![runs_sec(job.as_ref(), &f)]);
    bands.push(first);
    bands.push(two_own(what, KSec::default(), 0.66));
    bands.push(two_own(sched, KSec::default(), 0.66));
    let dry = DRY.with(|d| d.borrow().clone());
    if dry.is_object() {
        for k in dry_secs(&dry) {
            bands.push(two_own(k, KSec::default(), 0.66));
        }
    }
    let flow_missing = job.as_ref().is_some_and(|j| yes(j, "flowMissing"));
    let mut head = vec![];
    if job.is_some() && !flow_missing {
        head.push(item("tj-flow", "Open In Flow Builder", false));
    }
    let can_run = job.is_some() && !flow_missing && !dirty;
    if !flow_missing {
        head.push(item("tj-dry", "Dry Run", false));
        head.push(item("tj-run", "Run Now", false));
    }
    if !cx.read_only {
        head.push(item("tj-save", "Save", true));
    }
    crate::panels::show(st, "file-connections", "", head, bands);
    if !can_run && !flow_missing {
        st.set_list_header_off("tj-dry".into());
        st.set_list_header_off2("tj-run".into());
    } else if !is_new && !dirty && !cx.read_only {
        st.set_list_header_off("tj-save".into());
    }
    st.set_list_tag(mode_label(&s(&f, "mode")).into());
    // The web's .fs-kind chip (no dot).
    st.set_list_tag_tone(6);
    let mut meta = vec![];
    let ws = arr(&x["workspaces"]).into_iter().find(|w| s(w, "id") == s(&f, "workspaceId")).map(|w| s(&w, "name").into_owned()).unwrap_or_default();
    if !ws.is_empty() {
        meta.push(crate::MetaPart { text: format!("Workspace {ws}").into(), tone: -1 });
    }
    if let Some(j) = &job {
        if !flow_missing {
            // "Flow" then the Flow's name as a link, as the web's.
            meta.push(crate::MetaPart { text: "Flow".into(), tone: -5 });
            meta.push(crate::MetaPart { text: format!("Transfer: {}", s(j, "name")).into(), tone: -4 });
            st.set_list_meta_link("tj-flow".into());
        }
        if !s(j, "owner").is_empty() {
            meta.push(crate::MetaPart { text: format!("Owner {}", s(j, "owner")).into(), tone: -1 });
        }
        if flow_missing {
            meta.push(crate::MetaPart { text: "Flow Missing".into(), tone: 2 });
        } else if cx.read_only {
            meta.push(crate::MetaPart { text: "Edited In Flow Builder".into(), tone: 1 });
        }
    }
    st.set_list_meta(super::model(meta));
    // The web's fs-meta: 16px between its parts.
    st.set_list_meta_gap(16.0);
    // Open In Flow Builder is the web's link button.
    st.set_list_header_link("tj-flow".into());
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (_, x) = data(p);
    st.set_list_tabs(slint::ModelRc::default());
    if open_id().is_empty() {
        draw_list(st, &x);
    } else {
        draw_job(st, &x);
    }
}

// ---- Clicks ----------------------------------------------------------------------------

fn open_job(app: &crate::App, id: &str) {
    set_open(id);
    DRAFT.with(|x| *x.borrow_mut() = (String::new(), Value::Null));
    DRY.with(|x| *x.borrow_mut() = Value::Null);
    set_note("", 0);
    again(app);
}

pub fn crumb(app: &crate::App, i: i32) -> bool {
    let owner = app.ui.upgrade().map(|ui| slint::ComponentHandle::global::<crate::AppState>(&ui).get_kube_owner().to_string()).unwrap_or_default();
    if owner != "file-connections" || open_id().is_empty() || i != 1 {
        return false;
    }
    open_job(app, "");
    true
}

fn flow_link(j: &Value) -> String {
    format!("/#Flows?flow={}", enc(&s(j, "flowId")))
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if !id.starts_with("fc-") && !id.starts_with("tj-") {
        return false;
    }
    let Some(x) = page(app) else { return true };
    let job = current_job(&x);
    match (id, job) {
        ("fc-new", _) => open_connection(app, &x, None),
        ("tj-flow", Some(j)) => app.open_browser(&flow_link(&j)),
        ("tj-dry", Some(j)) => run(app, &j, true),
        ("tj-run", Some(j)) => run(app, &j, false),
        ("tj-save", job) => save(app, &x, job.as_ref()),
        _ => {}
    }
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some(x) = page(app) else { return };
    let r = row.max(0) as usize;
    match (sid, id) {
        (_, "fc-new") => open_connection(app, &x, None),
        (_, "tj-new") => open_job(app, "new"),
        ("fc-list", "link") => {
            let Some(c) = shown(&x).get(r).cloned() else { return };
            if s(&c, "source") == "ssh-server" {
                app.open_browser(&format!("/#ssh/{}/files", enc(&s(&c, "id"))));
            } else {
                open_connection(app, &x, Some(&c));
            }
        }
        ("fc-list", "cell-button") => {
            let Some(c) = shown(&x).get(r).cloned() else { return };
            if s(&c, "source") == "ssh-server" {
                app.open_browser(&format!("/#ssh/{}/files", enc(&s(&c, "id"))));
            } else {
                open_browse(app, &c);
            }
        }
        ("fc-list", "cell-button2") => {
            if let Some(c) = shown(&x).get(r).cloned() {
                test_listed(app, &c);
            }
        }
        ("tj-list", "link") => {
            if let Some(j) = arr(&x["jobs"]).get(r) {
                open_job(app, &s(j, "id"));
            }
        }
        ("tj-runs", "link") => {
            if let Some(j) = current_job(&x) {
                app.open_browser(&format!("/#Executions?q={}", enc(&format!("resource:flow:{}", s(&j, "flowId")))));
            }
        }
        (sid, "toggle") if FORM_PANELS.contains(&sid) => change(app, &x, sid, r, Change::Tick),
        _ => {}
    }
}

/// The list's protocol filter, and the job form's choices.
pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    let i = i.max(0) as usize;
    match (sid, id) {
        ("fc-list", "row-1") => {
            FILTER.with(|f| f.borrow_mut().protocol = i.min(FILTERS.len() - 1));
            app.render();
        }
        (sid, id) if FORM_PANELS.contains(&sid) => {
            let Some(x) = page(app) else { return };
            let r = id.trim_start_matches("row-").parse().unwrap_or(usize::MAX);
            change(app, &x, sid, r, Change::Pick(i));
        }
        _ => {}
    }
}

/// The list's filter, and the job form's boxes.
pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    match (sid, row) {
        ("fc-list", 0) => {
            FILTER.with(|f| f.borrow_mut().query = text.to_string());
            app.render();
        }
        (sid, r) if FORM_PANELS.contains(&sid) => {
            let Some(x) = page(app) else { return };
            change(app, &x, sid, r.max(0) as usize, Change::Text(text.to_string()));
        }
        _ => {}
    }
}

enum Change {
    Text(String),
    Pick(usize),
    Tick,
}

/// A change to a row of the job's form: the draft takes it.
fn change(app: &crate::App, x: &Value, sid: &str, r: usize, how: Change) {
    let mut f = form_now(x);
    let cx = job_cx(x, &username(app));
    if cx.read_only {
        return;
    }
    let Some(panel) = job_panels(x, &f, &cx).into_iter().find(|p| p.sid == sid) else { return };
    let Some((_, slot)) = panel.rows.get(r).cloned() else { return };
    match (slot, how) {
        (Slot::Text(k), Change::Text(v)) => f[k] = json!(v),
        (Slot::Pick(k, values), Change::Pick(i)) => {
            let Some(v) = values.get(i).cloned() else { return };
            match k {
                "alert" => f["alert"] = json!(v == "alert"),
                "sourceKind" | "targetKind" => {
                    if s(&f, k) != v {
                        f[if k == "sourceKind" { "sourceId" } else { "targetId" }] = json!("");
                    }
                    f[k] = json!(v);
                }
                _ => f[k] = json!(v),
            }
        }
        // A mode's radio is a choice of one.
        (Slot::Pick(k, values), Change::Tick) => {
            let Some(v) = values.first().cloned() else { return };
            f[k] = json!(v);
        }
        (Slot::Tick(k), Change::Tick) => f[k] = json!(!yes(&f, k)),
        (Slot::Member(k, v), Change::Tick) => {
            let mut on = strs(&f[k]);
            if let Some(at) = on.iter().position(|x| *x == v) {
                on.remove(at);
            } else {
                on.push(v);
            }
            f[k] = json!(on);
        }
        _ => return,
    }
    DRAFT.with(|d| *d.borrow_mut() = (open_id(), f));
    app.render();
}

fn save(app: &crate::App, x: &Value, job: Option<&Value>) {
    let f = form_now(x);
    let body = match job_input(&f, job.map(|j| n(j, "version"))) {
        Ok(b) => b,
        Err(problem) => {
            set_note(problem, 3);
            return app.render();
        }
    };
    let Some(client) = app.client() else { return };
    let (method, path) = match job {
        Some(j) => ("PUT", format!("/api/transfer-jobs/{}", enc(&s(j, "id")))),
        None => ("POST", "/api/transfer-jobs".to_string()),
    };
    set_note("", 0);
    app.rt.spawn(async move {
        let r = client.call(method, &path, &[], Some(body)).await;
        crate::on_ui(move |app, _| match r {
            Ok(saved) => {
                DRAFT.with(|d| *d.borrow_mut() = (String::new(), Value::Null));
                if open_id() == "new" && !s(&saved, "id").is_empty() {
                    set_open(&s(&saved, "id"));
                }
                set_note("Saved.", 1);
                again(app);
            }
            Err(e) => {
                set_note(crate::pages::explain(&e), 3);
                app.render();
            }
        });
    });
}

/// Run Now, or a Dry Run whose answer shows under the form.
fn run(app: &crate::App, j: &Value, dry: bool) {
    if dirty() {
        return;
    }
    let Some(client) = app.client() else { return };
    let path = format!("/api/transfer-jobs/{}/run", enc(&s(j, "id")));
    set_note(if dry { "Dry Run…" } else { "Running…" }, 0);
    app.render();
    app.rt.spawn(async move {
        let body = if dry { json!({"dryRun": true}) } else { json!({}) };
        let r = client.call("POST", &path, &[], Some(body)).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) if dry => {
                set_note("", 0);
                DRY.with(|d| *d.borrow_mut() = v);
                app.render();
            }
            Ok(_) => {
                set_note("Run started.", 1);
                again(app);
            }
            Err(e) => {
                set_note(crate::pages::explain(&e), 3);
                app.render();
            }
        });
    });
}

/// Test from the list: its words under the connection's Last Check.
fn test_listed(app: &crate::App, c: &Value) {
    let Some(client) = app.client() else { return };
    let id = s(c, "id").into_owned();
    TESTING.with(|t| t.borrow_mut().insert(id.clone(), "Testing…".into()));
    app.render();
    let path = format!("/api/file-connections/{}/test", enc(&id));
    app.rt.spawn(async move {
        let r = client.call("POST", &path, &[], None).await;
        crate::on_ui(move |app, _| {
            let words = match r {
                Ok(v) => test_text(&v),
                Err(e) => crate::pages::explain(&e),
            };
            TESTING.with(|t| t.borrow_mut().insert(id, words));
            again(app);
        });
    });
}

// ---- New Connection and Edit Connection ------------------------------------------------

fn field<'a>(f: &'a Form, label: &str) -> Option<&'a F> {
    f.fields.iter().find(|x| x.label == label || x.about == label)
}

fn val(f: &Form, label: &str) -> String {
    field(f, label).map(|x| x.value.clone()).unwrap_or_default()
}

fn chosen(f: &Form, label: &str) -> String {
    field(f, label).map(|x| x.choice().to_string()).unwrap_or_default()
}

fn callout(about: &str, words: &str, edge: i32) -> F {
    let mut c = F::new("", "", FK::Note);
    c.item = 26;
    c.hint = words.into();
    c.about = about.into();
    c.table_tones = vec![edge];
    c
}

fn open_connection(app: &crate::App, x: &Value, c: Option<&Value>) {
    let mut f = connection_form(c, x);
    if app.client().is_none() {
        demo_creds(&mut f);
    }
    app.open_form(f);
    conn_watch(app);
}

/// New Connection, or Edit Connection (its protocol then stays): the
/// web's ConnectionDialog.
fn connection_form(c: Option<&Value>, x: &Value) -> Form {
    let g = |k: &str| c.map(|v| s(v, k).into_owned()).unwrap_or_default();
    let proto_now = c.map(|v| s(v, "protocol").into_owned()).unwrap_or_else(|| "sftp".into());
    let mut proto = F::new("", "Protocol", FK::Radio(PROTOCOLS.iter().map(|p| (p.0.to_string(), p.1.to_string())).collect()));
    proto.item = 24;
    proto.rows = 4;
    proto.notes = PROTOCOLS.iter().map(|p| p.2.to_string()).collect();
    proto.offs = PROTOCOLS.iter().map(|p| p.0 == "later" || (c.is_some() && p.0 != proto_now)).collect();
    proto.choose(&proto_now);
    let name = F::text("", "Name").value(&g("name")).half();
    let host = F::text("", "Host")
        .value(&g("host"))
        .placeholder("transfer.example.org")
        .half()
        .valid(host_ok, "Enter only the host name or address, without a scheme or path.");
    let tls_now = c.map(|v| s(&v["options"], "tls").into_owned()).unwrap_or_default();
    let port_now = c.map(|v| n(v, "port")).filter(|p| *p > 0).unwrap_or_else(|| default_port(&proto_now, &tls_now));
    let port = F::text("", "Port").value(&port_now.to_string()).half().valid(port_ok, "The port must be from 1 to 65535.");
    let mut tls = F::new("", "TLS", FK::Select(vec![("explicit".into(), "Explicit (AUTH TLS)".into()), ("implicit".into(), "Implicit".into())])).half();
    tls.choose(if tls_now == "implicit" { "implicit" } else { "explicit" });
    let base = F::text("", "Base Folder")
        .value(&g("basePath"))
        .placeholder("/outbound")
        .half()
        .hint("Empty for the server’s root.")
        .valid(folder_ok, "The base folder is an absolute path, such as /outbound.");
    let ws = arr(&x["workspaces"]);
    let mut wopts: Vec<(String, String)> = ws.iter().map(|w| (s(w, "id").into_owned(), s(w, "name").into_owned())).collect();
    let ws_now = c
        .map(|v| s(v, "workspaceId").into_owned())
        .filter(|w| !w.is_empty())
        .or_else(|| ws.iter().find(|w| yes(w, "default")).or(ws.first()).map(|w| s(w, "id").into_owned()))
        .unwrap_or_default();
    if ws_now.is_empty() {
        wopts.insert(0, (String::new(), "Choose a workspace".into()));
    }
    let mut workspace = F::new("", "Workspace", FK::Select(wopts)).half().hint("The workspace whose Credential signs in.");
    workspace.choose(&ws_now);
    let credential = F::new("", "Credential", FK::Select(vec![(String::new(), "Loading…".into())])).half();
    let reach = F::new("", "Reach It", FK::Select(vec![("core".into(), "From Core Directly".into())])).half();
    let mut pin = F::new("", "Pin The Server Certificate", FK::Check).hint("Refuse the connection if the certificate changes");
    pin.on = c.is_some_and(|v| yes(&v["options"], "pinCertificate"));
    let mut fields = vec![proto, name, host, port, tls, base, workspace, credential, reach, pin];
    if c.is_some() {
        let mut result = callout("test", "", 1);
        result.hidden = true;
        fields.push(result);
    }
    let (method, path) = match c {
        Some(v) => ("PUT", format!("/api/file-connections/{}", enc(&s(v, "id")))),
        None => ("POST", "/api/file-connections".to_string()),
    };
    let mut f = Form::new("fc-connection", if c.is_some() { "Edit Connection" } else { "New Connection" }, method, path, fields);
    f.wide = true;
    f.submit = "Save Connection".into();
    // Test beside Cancel, as the web's dialog footer.
    if c.is_some() {
        f.buttons_mid = vec![("fc-test", "Test".into(), "")];
    }
    f.record = c.cloned().unwrap_or(Value::Null);
    f.data = json!({
        "workspaces": ws,
        "creds": {},
        "lastProto": proto_now,
        "lastTls": if tls_now == "implicit" { "implicit" } else { "explicit" },
        "credential": g("credentialId"),
    });
    f.adjust = adjust_conn;
    // The web marks nothing required; Save waits for its checks instead.
    f.ready = |f| {
        let v = |l: &str| f.fields.iter().find(|x| x.label == l).map(|x| x.value.clone()).unwrap_or_default();
        let c = f.fields.iter().find(|x| x.label == "Credential").map(|x| x.choice().to_string()).unwrap_or_default();
        connection_problem(&v("Name"), &v("Host"), &v("Port"), &v("Base Folder"), &c).is_empty()
    };
    f.shape = shape_conn;
    f.saved = Some(again);
    f.watch = Some(conn_watch);
    adjust_conn(&mut f);
    f
}

/// The port follows the protocol while it is still the usual one; TLS and
/// the certificate pin show for the protocols that have them; the
/// Credentials are the workspace's of the protocol's type.
fn adjust_conn(f: &mut Form) {
    let proto = chosen(f, "Protocol");
    let tls = chosen(f, "TLS");
    let (last_proto, last_tls) = (s(&f.data, "lastProto").into_owned(), s(&f.data, "lastTls").into_owned());
    if proto != last_proto || tls != last_tls {
        let was = default_port(&last_proto, &last_tls).to_string();
        if let Some(p) = f.fields.iter_mut().find(|x| x.label == "Port") {
            if p.value.trim() == was || p.value.trim().is_empty() {
                p.value = default_port(&proto, &tls).to_string();
            }
        }
        f.data["lastProto"] = json!(proto);
        f.data["lastTls"] = json!(tls);
    }
    let kind = credential_type(&proto);
    let ws = chosen(f, "Workspace");
    let creds = f.data["creds"][ws.as_str()].clone();
    let keep = {
        let now = chosen(f, "Credential");
        if now.is_empty() {
            s(&f.data, "credential").into_owned()
        } else {
            now
        }
    };
    for x in f.fields.iter_mut() {
        match x.label.as_str() {
            "TLS" => x.hidden = proto != "ftps",
            "Pin The Server Certificate" => x.hidden = proto == "sftp",
            "Credential" => {
                let list: Option<Vec<Value>> = creds.as_array().map(|a| a.iter().filter(|c| s(c, "type") == kind).cloned().collect());
                let word = if kind == "ssh" { "ssh" } else { "password" };
                match &list {
                    None => {
                        x.kind = FK::Select(vec![(String::new(), "Loading…".into())]);
                        x.disabled = true;
                    }
                    Some(l) if l.is_empty() => {
                        x.kind = FK::Select(vec![(String::new(), "No Credentials".into())]);
                        x.disabled = true;
                    }
                    Some(l) => {
                        x.kind = FK::Select(l.iter().map(|c| (s(c, "id").into_owned(), format!("{} ({word})", s(c, "name")))).collect());
                        x.disabled = false;
                    }
                }
                x.choose(&keep);
                if x.choice() != keep {
                    x.chosen = 0;
                }
                x.hint = if list.as_ref().is_some_and(|l| l.is_empty()) {
                    format!(
                        "No {} Credentials in this workspace yet. Add one under Connections → Credentials.",
                        if kind == "ssh" { "SSH" } else { "user and password" }
                    )
                } else if kind == "ssh" {
                    "An SSH Credential; its pinned host keys and allowed hosts apply.".into()
                } else {
                    "A user and password Credential whose allowed hosts name this host.".into()
                };
            }
            _ => {}
        }
    }
}

/// Reads the chosen workspace's Credentials.
fn conn_watch(app: &crate::App) {
    let ws = {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        if f.fields.iter().all(|x| x.label != "Reach It") {
            return;
        }
        let ws = chosen(f, "Workspace");
        if ws.is_empty() || !f.data["creds"][ws.as_str()].is_null() || s(&f.data, "credsFor") == ws {
            return;
        }
        f.data["credsFor"] = json!(ws);
        ws
    };
    let Some(client) = app.client() else { return };
    let path = format!("/api/connection-resources?workspaceId={}", enc(&ws));
    app.rt.spawn(async move {
        let r = client.call("GET", &path, &[], None).await;
        crate::on_ui(move |app, _| {
            {
                let mut slot = app.form.borrow_mut();
                let Some(f) = slot.as_mut() else { return };
                match r {
                    Ok(v) => f.data["creds"][ws.as_str()] = v,
                    Err(e) => {
                        f.data["creds"][ws.as_str()] = json!([]);
                        f.error = crate::pages::explain(&e);
                    }
                }
                (f.adjust)(f);
            }
            app.form_paint(true);
        });
    });
}

fn shape_conn(f: &Form, body: &mut Value) {
    let proto = chosen(f, "Protocol");
    let base = val(f, "Base Folder").trim().to_string();
    let mut b = json!({
        "name": val(f, "Name").trim(),
        "protocol": proto,
        "host": val(f, "Host").trim(),
        "port": val(f, "Port").trim().parse::<i64>().unwrap_or(0),
        "basePath": if base.is_empty() { "/".to_string() } else { base },
        "workspaceId": chosen(f, "Workspace"),
        "credentialId": chosen(f, "Credential"),
        "options": {
            "tls": if proto == "ftps" { chosen(f, "TLS") } else { String::new() },
            "pinCertificate": proto != "sftp" && field(f, "Pin The Server Certificate").is_some_and(|x| x.on),
        },
    });
    if !f.record.is_null() {
        b["version"] = f.record["version"].clone();
    }
    *body = b;
}

/// Test, in Edit Connection's footer: its words in a callout.
pub fn form_button(app: &crate::App, id: &str) -> bool {
    if id != "fc-test" {
        return false;
    }
    conn_test(app);
    true
}

fn conn_test(app: &crate::App) {
    let id = app.form.borrow().as_ref().map(|f| s(&f.record, "id").into_owned()).unwrap_or_default();
    if id.is_empty() {
        return;
    }
    let show = |app: &crate::App, words: String, ok: bool| {
        if let Some(f) = app.form.borrow_mut().as_mut() {
            if let Some(c) = f.fields.iter_mut().find(|x| x.about == "test") {
                c.hidden = false;
                c.hint = words;
                c.table_tones = vec![if ok { 1 } else { 3 }];
            }
        }
        app.form_paint(true);
    };
    show(app, "Testing…".into(), true);
    let Some(client) = app.client() else { return };
    let path = format!("/api/file-connections/{}/test", enc(&id));
    app.rt.spawn(async move {
        let r = client.call("POST", &path, &[], None).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => show(app, test_text(&v), yes(&v, "ok")),
            Err(e) => show(app, crate::pages::explain(&e), false),
        });
    });
}

// ---- Browse ----------------------------------------------------------------------------

fn crumbs(dir: &str) -> Vec<(String, i32, Option<String>)> {
    let parts: Vec<&str> = dir.split('/').filter(|p| !p.is_empty()).collect();
    let mut out = vec![("/".to_string(), if parts.is_empty() { 2 } else { 20 }, (!parts.is_empty()).then(|| "/".to_string()))];
    for (i, p) in parts.iter().enumerate() {
        if i > 0 {
            out.push(("/".into(), 4, None));
        }
        let last = i + 1 == parts.len();
        out.push((p.to_string(), if last { 2 } else { 20 }, (!last).then(|| format!("/{}", parts[..=i].join("/")))));
    }
    out
}

fn join_remote(folder: &str, name: &str) -> String {
    if folder.ends_with('/') {
        format!("{folder}{name}")
    } else {
        format!("{folder}/{name}")
    }
}

fn entries(b: &Browse) -> Vec<Value> {
    let mut e = b.listing.as_ref().map(|l| arr(&l["entries"])).unwrap_or_default();
    e.sort_by(|a, b| (s(b, "type") == "directory").cmp(&(s(a, "type") == "directory")).then_with(|| s(a, "name").cmp(&s(b, "name"))));
    e
}

fn browse_fields(b: &Browse) -> Vec<F> {
    let pieces: Vec<(String, i32)> = crumbs(&b.dir).into_iter().map(|c| (c.0, c.1)).collect();
    let refs: Vec<(&str, i32)> = pieces.iter().map(|p| (p.0.as_str(), p.1)).collect();
    let mut crumbs = F::line("", &refs);
    crumbs.group = "crumbs";
    let mut out = vec![crumbs];
    if b.busy || (b.listing.is_none() && b.error.is_empty()) {
        out.push(F::new("", "Loading folder…", FK::Note));
        return out;
    }
    let list = entries(b);
    if b.listing.is_some() && list.is_empty() {
        out.push(F::new("", "This folder is empty.", FK::Note));
        return out;
    }
    if list.is_empty() {
        return out;
    }
    let mut table = F::new("", "", FK::Note);
    table.table_head = ["NAME", "SIZE", "MODIFIED", ""].map(String::from).to_vec();
    table.table_button = "Download".into();
    table.group = "entry";
    for e in &list {
        let folder = s(e, "type") == "directory";
        let name = if folder { format!("{}/", s(e, "name")) } else { s(e, "name").into_owned() };
        let size = if folder { String::new() } else { crate::detail::bytes(n(e, "size")) };
        let modified = super::schedules::local(&s(e, "modified"), "%-m/%-d/%Y, %-I:%M:%S %p");
        table.table.push(vec![name, size, modified, String::new()]);
        table.table_marks.push(if folder { 1 | 2 } else { 0 });
    }
    out.push(table);
    out
}

fn browse_form(b: &Browse) -> Form {
    let mut f = Form::new("fc-browse", &format!("Browse {}", s(&b.conn, "name")), "GET", "", browse_fields(b));
    f.wide = true;
    f.submit = String::new();
    f.cancel = "Close".into();
    f.error = b.error.clone();
    f.act = Some(browse_act);
    f
}

fn is_browse(f: &Form) -> bool {
    f.title.starts_with("Browse ") && f.path.is_empty() && f.fields.first().is_some_and(|x| x.group == "crumbs")
}

fn browse_paint(app: &crate::App) {
    let b = BROWSE.with(|x| x.borrow().clone());
    {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut().filter(|f| is_browse(f)) else { return };
        f.fields = browse_fields(&b);
        f.error = b.error.clone();
    }
    app.form_paint(true);
}

fn open_browse(app: &crate::App, c: &Value) {
    let b = Browse { conn: c.clone(), dir: "/".into(), ..Default::default() };
    BROWSE.with(|x| *x.borrow_mut() = b.clone());
    app.open_form(browse_form(&b));
    browse_load(app);
}

fn browse_load(app: &crate::App) {
    let Some(client) = app.client() else { return };
    let b = BROWSE.with(|x| {
        let mut x = x.borrow_mut();
        x.busy = true;
        x.error.clear();
        x.clone()
    });
    browse_paint(app);
    let id = s(&b.conn, "id").into_owned();
    let path = format!("/api/file-connections/{}/files", enc(&id));
    let asked = (id, b.dir.clone());
    app.rt.spawn(async move {
        let r = client.call("GET", &path, &[("path", asked.1.as_str())], None).await;
        crate::on_ui(move |app, _| {
            let current = BROWSE.with(|x| {
                let mut x = x.borrow_mut();
                if (s(&x.conn, "id").into_owned(), x.dir.clone()) != asked {
                    return false;
                }
                x.busy = false;
                match r {
                    Ok(v) => x.listing = Some(v),
                    Err(e) => {
                        x.listing = None;
                        x.error = crate::pages::explain(&e);
                    }
                }
                true
            });
            if current {
                browse_paint(app);
            }
        });
    });
}

/// A crumb, a folder's name (200 + the row) or a file's Download (100 +
/// the row).
fn browse_act(app: &crate::App, i: usize, which: usize) {
    let group = app.form.borrow().as_ref().and_then(|f| f.fields.get(i).map(|x| x.group)).unwrap_or("");
    let b = BROWSE.with(|x| x.borrow().clone());
    let open = |dir: String| {
        BROWSE.with(|x| x.borrow_mut().dir = dir);
        browse_load(app);
    };
    match group {
        "crumbs" => {
            if let Some(Some(dir)) = crumbs(&b.dir).get(which).map(|c| c.2.clone()) {
                open(dir);
            }
        }
        "entry" => {
            let Some(e) = entries(&b).get(which % 100).cloned() else { return };
            let at = join_remote(&b.dir, &s(&e, "name"));
            match (s(&e, "type") == "directory", which / 100) {
                (true, 2) => open(at),
                (false, 1) => download(app, &b, &at, &s(&e, "name")),
                _ => {}
            }
        }
        _ => {}
    }
}

/// Downloads a file to Downloads, as the caller.
fn download(app: &crate::App, b: &Browse, at: &str, name: &str) {
    let Some(client) = app.client() else { return };
    let path = format!("/api/file-connections/{}/files/download", enc(&s(&b.conn, "id")));
    let (at, name) = (at.to_string(), name.to_string());
    app.summary("Downloading…");
    app.rt.spawn(async move {
        let r = client.download(&path, &[("path", at.as_str())]).await;
        crate::on_ui(move |app, _| match r {
            Ok(bytes) => match wmi_desktop_platform::save_download(&name, &bytes) {
                Ok(saved) => app.summary(format!("Saved {saved} to Downloads.")),
                Err(e) => app.summary(format!("Not saved: {e}")),
            },
            Err(e) => app.summary(format!("Not saved: {}", crate::pages::explain(&e))),
        });
    });
}

// ---- The page ----------------------------------------------------------------------------

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static FILE_CONNECTIONS: Spec = Spec {
    slug: "file-connections",
    crumb: "File Sharing › File Connections",
    title: "File Connections",
    description: "Servers WeManageIt reaches as a client: to browse, or to put a gateway share in front of.",
    tab_names: &[],
    // The tab's list goes unused: the page reads its own (extra).
    tabs: &[Tab {
        path: "/api/file-connections",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Connection", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No connections.",
        body: None,
        chart: None,
        demo: || json!([[]]),
    }],
    web: "/#File%20Connections",
    live: "api:/file-connections",
    hint: "",
};

/// An input row whose box is in monospace (a path).
fn mono_input(mut r: KRow) -> KRow {
    let mut cells: Vec<crate::KCell> = slint::Model::iter(&r.cells).collect();
    cells[0].mono = true;
    r.cells = super::model(cells);
    r
}

#[cfg(test)]
mod tests {
    use super::*;

    fn conn(id: &str) -> Value {
        arr(&demo_data()["/file-connections"]).into_iter().find(|c| s(c, "id") == id).unwrap_or_default()
    }

    #[test]
    fn words_connections_as_the_web() {
        let (sftp, dav, ftps, ssh) = (conn("fc1"), conn("fc2"), conn("fc3"), conn("e1"));
        assert_eq!(protocol_label(&sftp), "SFTP");
        assert_eq!(protocol_label(&dav), "WebDAV");
        assert_eq!(protocol_label(&ftps), "FTPS (explicit)");
        assert_eq!(address(&sftp), ("backup.example.net:22".into(), "/backups".into()));
        assert_eq!(address(&dav), ("https://dav.shah-accounting.com/remote.php/dav/files/handy".into(), String::new()));
        assert_eq!(address(&json!({"protocol": "sftp", "host": "::1", "port": 2222, "basePath": "/"})), ("[::1]:2222".into(), String::new()));
        assert_eq!(saved_by(&sftp), "Saved by an administrator");
        assert_eq!(saved_by(&ssh), "From Infrastructure → SSH Servers");
        assert_eq!(saved_by(&json!({"savedBy": "dana"})), "Saved by dana");
        assert_eq!(credential_text(&sftp), "offsite-sftp-key (ssh)");
        assert_eq!(credential_text(&ftps), "scanner-ftp (password, pinned certificate)");
        assert_eq!(credential_text(&ssh), "None");
        assert_eq!(used_by_text(&sftp), "Share “Site Backups”");
        assert_eq!(used_by_text(&ssh), "Not Used");
        assert_eq!(last_check(&ssh, 0), ("Not Checked".into(), 4));
        assert!(last_check(&dav, super::super::now()).0.starts_with("Certificate Changed · "));
        assert_eq!(default_port("ftps", "implicit"), 990);
        assert_eq!(default_port("webdav", ""), 443);
        assert_eq!(credential_type("sftp"), "ssh");
        assert_eq!(credential_type("ftps"), "basic_auth");
        assert_eq!(test_text(&json!({"ok": true, "entries": 14, "seconds": 0.42})), "Connected · 14 entries · 0.4 s");
        assert_eq!(test_text(&json!({"ok": false, "message": "refused"})), "refused");
        assert_eq!(connection_problem("", "h", "22", "", "c"), "Enter a name.");
        assert_eq!(connection_problem("a", "sftp://h", "22", "", "c"), "Enter only the host name or address, without a scheme or path.");
        assert_eq!(connection_problem("a", "h", "70000", "", "c"), "The port must be from 1 to 65535.");
        assert_eq!(connection_problem("a", "h", "22", "out", "c"), "The base folder is an absolute path, such as /outbound.");
        assert_eq!(connection_problem("a", "h", "22", "/out", ""), "Choose a Credential.");
        assert_eq!(connection_problem("a", "h", "22", "", "c"), "");
    }

    #[test]
    fn words_jobs_as_the_web() {
        let d = demo_data();
        let jobs = arr(&d["/transfer-jobs"]);
        assert_eq!(schedule_text(&jobs[0]["schedule"]), "Daily 02:30 Europe/London");
        assert_eq!(schedule_text(&jobs[1]["schedule"]), "Every hour");
        assert_eq!(schedule_text(&jobs[2]["schedule"]), "Only When Run");
        assert_eq!(schedule_text(&json!({"kind": "weekly", "weekdays": ["sun"], "time": "02:00", "timezone": "UTC"})), "Weekly, Sunday 02:00");
        assert_eq!(schedule_text(&json!({"kind": "weekly", "weekdays": ["sun", "mon"], "time": "02:00"})), "Weekly, Mon, Sun 02:00");
        assert_eq!(end_text(&jobs[0]["source"]), "Media /photos");
        assert_eq!(end_text(&json!({"kind": "share", "path": "/"})), "Unavailable Share");
        assert_eq!(run_text(arr(&jobs[0]["runs"]).first()).0, "Done · 142 files · 1.9 GB");
        assert_eq!(run_text(arr(&jobs[1]["runs"]).first()).0, "Running");
        assert_eq!(run_text(None), ("Never Run".into(), 4, String::new()));
        assert_eq!(run_text(Some(&json!({"state": "succeeded", "copied": 40, "bytes": 310_000_000, "failed": 2}))).1, 2);
        assert_eq!(run_text(Some(&json!({"state": "failed", "firstFailure": "refused"}))).0, "Failed · refused");
        assert_eq!(runs_label(&arr(&jobs[0]["runs"])), "Last 3 runs: 2 succeeded, 1 failed");
        assert_eq!(count_text(48210), "48,210");
        assert_eq!(count_text(1_204_000), "1,204,000");
        assert_eq!(files_text(1), "1 file");
        assert_eq!(transfer_bytes(318_000_000), "318 MB");
        assert_eq!(transfer_bytes(1_500_000_000), "1.5 GB");
        assert_eq!(transfer_bytes(12), "12 B");
        assert_eq!(duration_text("2026-11-01T08:00:00Z", "2026-11-01T08:21:00Z"), "21 min 0 s");
        assert_eq!(duration_text("2026-11-01T08:00:00Z", ""), "");
        assert_eq!(mode_label("sync"), "Sync");
    }

    #[test]
    fn words_times_near_now() {
        let tz = jiff::tz::TimeZone::UTC;
        let now = "2026-11-25T12:00:00Z".parse::<jiff::Timestamp>().unwrap().as_second();
        assert_eq!(when_in("2026-11-25T08:03:00Z", now, &tz), "08:03");
        assert_eq!(when_in("2026-11-26T08:03:00Z", now, &tz), "Tomorrow 08:03");
        assert_eq!(when_in("2026-11-24T08:03:00Z", now, &tz), "Yesterday 08:03");
        assert_eq!(when_in("2026-11-22T02:00:00Z", now, &tz), "Sun 02:00");
        assert_eq!(when_in("2026-11-01T02:00:00Z", now, &tz), "1 Nov 02:00");
    }

    #[test]
    fn job_form_round_trips() {
        let d = demo_data();
        let j = &d["/transfer-jobs/tj1"];
        let f = job_form(Some(j), "UTC");
        assert_eq!(f["at"], "02:30 Europe/London");
        assert_eq!(f["exclude"], "*.tmp, .DS_Store");
        assert_eq!(f["alert"], true);
        let b = job_input(&f, Some(4)).unwrap();
        assert_eq!(b["schedule"], json!({"kind": "daily", "time": "02:30", "timezone": "Europe/London"}));
        assert_eq!(b["options"]["exclude"], json!(["*.tmp", ".DS_Store"]));
        assert_eq!(b["source"], json!({"kind": "share", "id": "f1", "path": "/photos"}));
        assert_eq!(b["alerters"], json!(["al1"]));
        assert_eq!(b["version"], 4);
        let fresh = job_form(None, "Europe/Berlin");
        assert_eq!(fresh["at"], "06:00 Europe/Berlin");
        assert_eq!(fresh["sourceKind"], "connection");
        assert_eq!(job_input(&fresh, None).unwrap_err(), "Enter a name.");
        let mut g = f.clone();
        g["newerThan"] = json!("2 days");
        assert_eq!(job_input(&g, None).unwrap()["options"]["newerThanDays"], 2);
        g["newerThan"] = json!("soon");
        assert_eq!(job_input(&g, None).unwrap_err(), "Only Files Newer Than is 0 to 3650 days.");
        let mut h = f.clone();
        h["runs"] = json!("minutes");
        h["every"] = json!("90");
        assert_eq!(job_input(&h, None).unwrap_err(), "Every N Minutes is 1 to 59.");
        h["runs"] = json!("weekly");
        h["weekdays"] = json!([]);
        assert_eq!(job_input(&h, None).unwrap_err(), "Choose the days to run on.");
        h["alert"] = json!(true);
        h["alerters"] = json!([]);
        h["runs"] = json!("manual");
        assert_eq!(job_input(&h, None).unwrap_err(), "Choose the Alerters to alert, or No Alert.");
        assert_eq!(parse_at("6:05", "UTC"), Some(("06:05".into(), "UTC".into())));
        assert_eq!(parse_at("24:00", "UTC"), None);
        assert_eq!(parse_at("06:00 Europe/London", "UTC"), Some(("06:00".into(), "Europe/London".into())));
    }

    #[test]
    fn flows_rows_and_folders() {
        assert_eq!(flow(&[true, true, true, false], 2), vec![0.0, 1.0, 2.0, -1.0, 3.0, -2.0]);
        assert_eq!(flow(&[true, true, true, true], 3), vec![0.0, 1.0, 2.0, 3.0, -1.0, -1.0]);
        assert_eq!(join_remote("/", "a"), "/a");
        assert_eq!(join_remote("/a", "b"), "/a/b");
        assert_eq!(crumbs("/photos/2026").iter().map(|c| c.0.as_str()).collect::<Vec<_>>(), vec!["/", "photos", "/", "2026"]);
        assert_eq!(crumbs("/photos/2026")[1].2.as_deref(), Some("/photos"));
    }
}
