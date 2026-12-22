//! Shares (File Sharing), as the web's page: the summary tiles, then the
//! shares with their source, access, protocols, usage and state, filtered
//! by name, source and state. Choosing a share opens it as the web's own
//! page: its usage, grants and links, then the Access, Links, Protocols
//! and Activity tabs. New Share, Edit, Grant Access (and a grant's Edit),
//! New Link, Revoke, Archive, Restore, Confirm Mount and the share's
//! protocol and anonymous switches are native. Browse Files opens the
//! File Share page in the browser (a file manager).

use std::cell::{Cell, RefCell};
use std::rc::Rc;
use std::sync::Mutex;

use serde_json::{json, Value};

use super::catalog::{s, stat, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::detail::bytes;
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::{choose, input};
use crate::kube::{row, sec, t, Cx};
use crate::{KLine, TableCell};

const SOURCES: [(&str, &str); 5] =
    [("", "All Sources"), ("folder", "Folder"), ("mount", "Disk Or Mount"), ("volume", "Docker Volume"), ("remote", "Remote (Gateway)")];
const STATES: [(&str, &str); 3] = [("active", "Active"), ("archived", "Archived"), ("all", "All")];
const TABS: [&str; 4] = ["Access", "Links", "Protocols", "Activity"];
/// The protocols a share can allow, in the web's order.
const PROTOCOLS: [(&str, &str); 5] = [("web", "Web"), ("sftp", "SFTP"), ("scp", "SCP"), ("webdav", "WebDAV"), ("ftps", "FTPS")];
/// The protocols a share may open to the username "anonymous".
const ANONYMOUS: [&str; 3] = ["sftp", "scp", "webdav"];
const LEVELS: [(&str, &str, &str); 4] = [
    ("read", "Read", "List and download"),
    ("upload", "Upload Only", "Upload new files; sees only their own uploads"),
    ("write", "Read And Write", "Also replace, rename, make folders, delete"),
    ("manage", "Manage", "Also make links and grant others"),
];
const ACTIONS: [(&str, &str); 5] = [("", "All Actions"), ("uploads", "Uploads"), ("downloads", "Downloads"), ("changes", "Changes"), ("refused", "Refused")];

/// The share open as its own page (the web's ?share=), read off the UI
/// thread with the page's data.
static OPEN: Mutex<String> = Mutex::new(String::new());
/// The list's state filter, read when fetching.
static STATE: Mutex<usize> = Mutex::new(0);
/// The activity filters (protocol, action), read when fetching.
static ACTIVITY: Mutex<(usize, usize)> = Mutex::new((0, 0));

#[derive(Default, Clone)]
struct Filter {
    query: String,
    source: usize,
    grants: String,
}

thread_local! {
    static FILTER: RefCell<Filter> = RefCell::new(Filter::default());
    static TAB: Cell<usize> = const { Cell::new(0) };
}

fn open_id() -> String {
    OPEN.lock().map(|o| o.clone()).unwrap_or_default()
}

fn set_open(id: &str) {
    if let Ok(mut o) = OPEN.lock() {
        *o = id.to_string();
    }
}

fn state_at() -> usize {
    STATE.lock().map(|s| *s).unwrap_or(0).min(STATES.len() - 1)
}

fn activity_at() -> (usize, usize) {
    ACTIVITY.lock().map(|a| *a).unwrap_or((0, 0))
}

fn enc(x: &str) -> String {
    crate::search::encode(x)
}

// ---- Data ------------------------------------------------------------------------------

fn answer(r: wemanageit::Result<Value>) -> Value {
    match r {
        Ok(v) => v,
        Err(e) => json!({ "error": crate::pages::explain(&e) }),
    }
}

fn activity_query() -> String {
    let (p, a) = activity_at();
    let proto = if p == 0 { "" } else { PROTOCOLS.get(p - 1).map_or("", |x| x.0) };
    format!("action={}&protocol={proto}", ACTIONS.get(a).map_or("", |x| x.0))
}

/// The shares of the chosen state, the summary (only for people who
/// manage file sharing), the File Connections a gateway share names, and
/// the open share with its grants, links, activity and the instance's
/// protocols.
pub async fn extra(client: &wemanageit::Client) -> Value {
    let get = |p: String| async move { client.call("GET", &p, &[], None).await };
    let state = STATES[state_at()].0;
    let (list, error) = match get(format!("/api/file-shares?state={state}&q=")).await {
        Ok(v) => (v, String::new()),
        Err(e) => (Value::Null, crate::pages::explain(&e)),
    };
    let summary = get("/api/file-sharing/summary".into()).await.unwrap_or(Value::Null);
    let connections = get("/api/file-connections".into()).await.unwrap_or_else(|_| json!([]));
    let servers = get("/api/agents".into()).await.unwrap_or_else(|_| json!([]));
    let id = open_id();
    let mut x = json!({ "list": list, "error": error, "summary": summary, "connections": connections, "servers": servers, "open": id });
    if !id.is_empty() {
        let share = answer(get(format!("/api/file-shares/{}", enc(&id))).await);
        let sid = s(&share, "id").into_owned();
        if !sid.is_empty() {
            x["grants"] = answer(get(format!("/api/file-shares/{sid}/grants")).await);
            x["links"] = answer(get(format!("/api/file-shares/{sid}/links")).await);
            x["activity"] = answer(get(format!("/api/file-shares/{sid}/activity?{}", activity_query())).await);
            x["protocols"] = get("/api/file-protocols".into()).await.unwrap_or(Value::Null);
        }
        x["share"] = share;
    }
    x
}

/// The first of these demo paths that has data.
fn first(d: &Value, paths: &[String]) -> Value {
    paths.iter().map(|p| &d[p.as_str()]).find(|v| !v.is_null()).cloned().unwrap_or(Value::Null)
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let state = STATES[state_at()].0;
    let all = first(&d, &["/file-shares?state=all&q=".into(), "/file-shares".into()]);
    let mut list = first(&d, &[format!("/file-shares?state={state}&q="), format!("/file-shares?state={state}")]);
    if list.is_null() {
        list = json!(arr(&all).into_iter().filter(|v| state == "all" || s(v, "state") == state).collect::<Vec<_>>());
    }
    let id = open_id();
    let mut x = json!({
        "list": list,
        "error": "",
        "summary": d["/file-sharing/summary"],
        "connections": first(&d, &["/file-connections".into()]),
        "servers": serde_json::from_str::<Value>(include_str!("../servers-demo.json")).unwrap_or_default()["agents"].clone(),
        "open": id,
    });
    if !id.is_empty() {
        let mut share = d[format!("/file-shares/{id}").as_str()].clone();
        if share.is_null() {
            share = arr(&all).into_iter().chain(arr(&x["list"])).find(|v| s(v, "id") == id).unwrap_or(Value::Null);
        }
        x["grants"] = d[format!("/file-shares/{id}/grants").as_str()].clone();
        x["links"] = d[format!("/file-shares/{id}/links").as_str()].clone();
        x["activity"] = first(&d, &[format!("/file-shares/{id}/activity?{}", activity_query()), format!("/file-shares/{id}/activity?action=&protocol=")]);
        x["protocols"] = d["/file-protocols"].clone();
        x["share"] = share;
    }
    x
}

/// `shares+open` (Media's Access), `+links`, `+protocols`, `+activity`,
/// `+scans` (a changed mount) and `+archived` (the list of archived
/// shares); anything else shows the active list.
pub fn demo_view(which: &str) {
    if let Ok(mut st) = STATE.lock() {
        *st = if which == "archived" { 1 } else { 0 };
    }
    let (id, tab) = match which {
        "open" => ("f1", 0),
        "links" => ("f1", 1),
        "protocols" => ("f1", 2),
        "activity" => ("f1", 3),
        "scans" => ("f2", 0),
        // The dialogs open over Media, as the web shots.
        "edit" | "grant" | "grant-edit" | "archive" => ("f1", 0),
        "link" => ("f1", 1),
        "oldprojects" => ("f9", 0),
        "sitebackups" => ("f3", 0),
        "grafana" => ("f4", 0),
        _ => ("", 0),
    };
    set_open(id);
    TAB.with(|t| t.set(tab));
}

fn page(app: &crate::App) -> Option<Value> {
    page_data(app).map(|(_, x)| x)
}

fn admin(app: &crate::App) -> bool {
    use slint::ComponentHandle;
    app.ui.upgrade().is_some_and(|ui| super::is_admin(&ui.global::<crate::AppState>()))
}

// ---- Words, as the web's model.ts ------------------------------------------------------

pub fn protocol(p: &str) -> String {
    PROTOCOLS.iter().find(|x| x.0 == p).map(|x| x.1.to_string()).unwrap_or_else(|| p.to_uppercase())
}

pub fn protocol_list(list: &[Value]) -> String {
    let words: Vec<String> = list.iter().filter_map(Value::as_str).map(protocol).collect();
    if words.is_empty() {
        "Any".into()
    } else {
        words.join(", ")
    }
}

fn strs(v: &Value) -> Vec<String> {
    arr(v).iter().filter_map(Value::as_str).map(str::to_string).collect()
}

fn source_label(src: &str) -> &'static str {
    match src {
        "mount" => "Disk Or Mount",
        "volume" => "Docker Volume",
        "remote" => "Gateway",
        _ => "Folder",
    }
}

fn level_label(l: &str) -> String {
    LEVELS.iter().find(|x| x.0 == l).map(|x| x.1.to_string()).unwrap_or_else(|| l.to_string())
}

fn connection_name(v: &Value, x: &Value) -> String {
    let named = s(v, "connection");
    if !named.is_empty() {
        return named.into_owned();
    }
    arr(&x["connections"]).iter().find(|c| s(c, "id") == s(v, "connectionId")).map(|c| s(c, "name").into_owned()).unwrap_or_else(|| "File Connection".into())
}

fn source_where(v: &Value, x: &Value) -> String {
    if s(v, "source") == "remote" {
        connection_name(v, x)
    } else {
        crate::kube::dash(&s(v, "server"))
    }
}

fn usage_percent(v: &Value) -> Option<i64> {
    let quota = v["quotaBytes"].as_i64().filter(|q| *q > 0)?;
    let used = v["usedBytes"].as_i64().unwrap_or(0);
    Some(((used as f64 / quota as f64) * 100.0).round().min(100.0) as i64)
}

/// The web's shareState: its words and Status tone.
fn share_state(v: &Value) -> (String, i32) {
    if s(v, "state") == "archived" {
        return ("Archived".into(), 4);
    }
    if v["mountChanged"].as_bool() == Some(true) {
        return ("Mount Changed".into(), 3);
    }
    if s(v, "source") != "remote" && v["hostManagement"].as_bool() == Some(false) {
        return ("Host Management Off".into(), 3);
    }
    if let Some(pct) = usage_percent(v).filter(|p| *p >= 90) {
        return (format!("Quota {pct}%"), 2);
    }
    if s(v, "source") == "volume" {
        return ("Read Only On This Server".into(), 2);
    }
    ("Available".into(), 1)
}

/// "Dec 31, 2026", the web's expiryText; Never when there is none.
fn day(at: &str) -> String {
    if at.is_empty() {
        return "Never".into();
    }
    super::schedules::local(at, "%b %-d, %Y")
}

/// An expiry within the coming week.
fn soon(at: &str) -> bool {
    super::secs(at).is_some_and(|t| {
        let now = super::now();
        t > now && t - now < 7 * 86400
    })
}

fn expiry_cell(at: &str) -> crate::KCell {
    if soon(at) {
        t(crate::infra::ago(at, super::now())).tone(2)
    } else {
        t(day(at))
    }
}

fn ln(kind: i32, text: impl Into<String>) -> KLine {
    KLine { kind, text: text.into().into(), ..Default::default() }
}

fn lines(v: Vec<KLine>) -> crate::KCell {
    let mut c = t("");
    c.lines = super::model(v);
    c
}

fn plural(n: i64, one: &str, many: &str) -> String {
    if n == 1 {
        format!("1 {one}")
    } else {
        format!("{n} {many}")
    }
}

/// The web's sizeText: a size in the units people type, or empty.
fn size_text(n: Option<i64>) -> String {
    let Some(n) = n else { return String::new() };
    for (u, f) in [("TB", 1e12), ("GB", 1e9), ("MB", 1e6), ("KB", 1e3)] {
        if n as f64 >= f && (n as f64) % (f / 100.0) == 0.0 {
            let v = (n as f64 / f * 100.0).round() / 100.0;
            return format!("{v} {u}");
        }
    }
    n.to_string()
}

/// The web's parseSize: None for empty, Err for what it cannot read.
fn parse_size(input: &str) -> Result<Option<i64>, ()> {
    let s: String = input.trim().to_lowercase().replace(',', "");
    if s.is_empty() {
        return Ok(None);
    }
    let digits: String = s.chars().take_while(|c| c.is_ascii_digit() || *c == '.').collect();
    let unit = s[digits.len()..].trim();
    let n: f64 = digits.parse().map_err(|_| ())?;
    let f = match if unit.is_empty() { "b" } else { unit } {
        "b" => 1.0,
        "k" | "kb" => 1e3,
        "m" | "mb" => 1e6,
        "g" | "gb" => 1e9,
        "t" | "tb" => 1e12,
        "kib" => 1024.0,
        "mib" => 1024.0 * 1024.0,
        "gib" => 1024f64.powi(3),
        "tib" => 1024f64.powi(4),
        _ => return Err(()),
    };
    let b = (n * f).round() as i64;
    if b > 0 {
        Ok(Some(b))
    } else {
        Err(())
    }
}

/// The web's slugOf.
fn slug_of(name: &str) -> String {
    let mut out = String::new();
    for c in name.to_lowercase().chars() {
        if c.is_ascii_alphanumeric() {
            out.push(c);
        } else if !out.ends_with('-') {
            out.push('-');
        }
    }
    let t: String = out.trim_matches('-').chars().take(63).collect();
    t.trim_end_matches('-').to_string()
}

fn valid_slug(s: &str) -> bool {
    let b = s.as_bytes();
    !b.is_empty()
        && b.len() <= 63
        && (b[0].is_ascii_lowercase() || b[0].is_ascii_digit())
        && b.iter().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || *c == b'-')
        && !s.ends_with('-')
}

/// The web's addressProblem: "" when every address or network reads.
pub(crate) fn address_problem(list: &str) -> String {
    for raw in split_list(list) {
        let mut parts = raw.split('/');
        let addr = parts.next().unwrap_or_default();
        let bits = parts.next();
        let v4 = addr.split('.').count() == 4 && addr.split('.').all(|o| !o.is_empty() && o.len() <= 3 && o.chars().all(|c| c.is_ascii_digit()));
        let v6 = addr.contains(':') && addr.chars().all(|c| c.is_ascii_hexdigit() || c == ':' || c == '.');
        if parts.next().is_some() || (!v4 && !v6) {
            return format!("{raw} is not an address or network (such as 10.0.0.0/8)");
        }
        if v4 && addr.split('.').any(|o| o.parse::<u32>().unwrap_or(0) > 255) {
            return format!("{raw} is not an IPv4 address");
        }
        if let Some(bits) = bits {
            let max = if v4 { 32 } else { 128 };
            if bits.parse::<u32>().map_or(true, |b| b > max) {
                return format!("{raw} has a prefix length above {max}");
            }
        }
    }
    String::new()
}

fn split_list(s: &str) -> Vec<String> {
    s.split(|c: char| c == ',' || c.is_whitespace()).map(str::trim).filter(|x| !x.is_empty()).map(str::to_string).collect()
}

fn anonymous_text(list: &[String]) -> String {
    if list.is_empty() {
        "Off".into()
    } else {
        format!("Read over {}", list.iter().map(|p| protocol(p)).collect::<Vec<_>>().join(", "))
    }
}

fn link_state(st: &str) -> (&'static str, i32) {
    match st {
        "active" => ("Active", 1),
        "expired" => ("Expired", 4),
        "revoked" => ("Revoked", 4),
        "limit" => ("Limit Reached", 4),
        "locked" => ("Locked", 3),
        _ => ("Unavailable", 4),
    }
}

fn link_kind(l: &Value) -> &'static str {
    if s(l, "kind") == "dropbox" {
        "Drop Box"
    } else if s(l, "target") == "file" {
        "Files (One File)"
    } else if l["allowUpload"].as_bool() == Some(true) {
        "Files + Upload"
    } else {
        "Files"
    }
}

fn link_protection(l: &Value) -> String {
    let out = if l["protected"].as_bool() == Some(true) { "Password" } else { "None" };
    let uploads = s(l, "kind") == "dropbox" || l["allowUpload"].as_bool() == Some(true);
    match l["maxUploadBytes"].as_i64().filter(|n| *n > 0 && uploads) {
        Some(n) => format!("{out} · {} per upload", size_text(Some(n))),
        None => out.into(),
    }
}

fn link_use(l: &Value) -> String {
    let uploads = plural(l["uploads"].as_i64().unwrap_or(0), "upload", "uploads");
    if s(l, "kind") == "dropbox" {
        return uploads;
    }
    let downloads = match l["maxDownloads"].as_i64() {
        Some(m) => format!("{} of {m}", l["downloads"].as_i64().unwrap_or(0)),
        None => l["downloads"].as_i64().unwrap_or(0).to_string(),
    };
    if l["allowUpload"].as_bool() == Some(true) {
        format!("{downloads} · {uploads}")
    } else {
        downloads
    }
}

fn outcome(o: &str) -> (String, i32) {
    let tone = if o == "success" {
        1
    } else if o.starts_with("refused") || o.starts_with("failed") {
        3
    } else {
        2
    };
    if o == "success" {
        return ("Done".into(), tone);
    }
    let (head, rest) = o.split_once(':').map_or((o, None), |(h, r)| (h, Some(r.trim())));
    let mut word = head.to_string();
    if let Some(c) = word.get_mut(0..1) {
        c.make_ascii_uppercase();
    }
    (rest.map_or(word.clone(), |r| format!("{word} · {r}")), tone)
}

fn action_label(a: &str) -> String {
    match a {
        "upload" => "Upload".into(),
        "download" => "Download".into(),
        "zip" => "Download As Zip".into(),
        "mkdir" => "New Folder".into(),
        "rename" => "Rename".into(),
        "delete" => "Delete".into(),
        "signin" => "Sign-In".into(),
        other => crate::rows::title_case(other),
    }
}

// ---- The list --------------------------------------------------------------------------

fn source_cell(v: &Value, x: &Value) -> crate::KCell {
    let src = s(v, "source");
    let place = match src.as_ref() {
        "volume" => s(v, "volume").into_owned(),
        "remote" => s(v, "path").into_owned(),
        _ => {
            let id = s(v, "mountIdentity");
            if id.is_empty() {
                s(v, "path").into_owned()
            } else {
                format!("{} ({id})", s(v, "path"))
            }
        }
    };
    let who = if src == "remote" { connection_name(v, x) } else { s(v, "server").into_owned() };
    let mut k = ln(17, who);
    k.sub = source_label(&src).into();
    lines(vec![k, ln(13, place)])
}

fn usage_cell(v: &Value) -> crate::KCell {
    if s(v, "source") == "remote" {
        return t("Not measured").sub("Remote location");
    }
    let used = bytes(v["usedBytes"].as_i64().unwrap_or(0));
    let quota = v["quotaBytes"].as_i64().filter(|q| *q > 0);
    let words = quota.map_or(used.clone(), |q| format!("{used} of {}", bytes(q)));
    match usage_percent(v) {
        Some(pct) => {
            let mut m = ln(16, "");
            m.marks = super::model(vec![pct as i32]);
            m.tone = if pct >= 90 { 2 } else { 0 };
            lines(vec![ln(0, words), m])
        }
        None => t(words).sub("No quota"),
    }
}

fn share_row(v: &Value, x: &Value) -> crate::KRow {
    let (word, tone) = share_state(v);
    let mut st = t(word).tone(tone);
    if v["writable"].as_bool() == Some(false) && !s(v, "writesUnavailable").is_empty() {
        st = st.sub(s(v, "writesUnavailable").into_owned());
    }
    let links = v["links"].as_i64().unwrap_or(0);
    let mut access = if links > 0 { format!("{links} links") } else { "No links".into() };
    if v["readOnly"].as_bool() == Some(true) {
        access.push_str(" · Read Only share");
    }
    crate::kube::menu_row(
        vec![
            t(s(v, "name").into_owned()).link().sub(format!("/{}", s(v, "slug"))).submono(),
            source_cell(v, x),
            t(plural(v["grants"].as_i64().unwrap_or(0), "grant", "grants")).sub(access),
            t(protocol_list(&arr(&v["protocols"]))),
            usage_cell(v),
            st,
        ],
        &[("Open", false, false), ("Activity", false, false), ("Browse Files", false, false)],
    )
}

fn shown(x: &Value) -> Vec<Value> {
    let f = FILTER.with(|f| f.borrow().clone());
    let q = f.query.trim().to_lowercase();
    let src = SOURCES[f.source.min(SOURCES.len() - 1)].0;
    arr(&x["list"])
        .into_iter()
        .filter(|v| src.is_empty() || s(v, "source") == src)
        .filter(|v| q.is_empty() || [s(v, "name"), s(v, "slug"), s(v, "server"), s(v, "path"), s(v, "volume")].iter().any(|w| w.to_lowercase().contains(&q)))
        .collect()
}

fn manager(st: &crate::AppState, x: &Value) -> bool {
    super::is_admin(st) || x["summary"].is_object()
}

/// The empty list's title, naming the chosen state, as the web's.
fn empty_title(state: usize, filtered: bool) -> &'static str {
    match (filtered, STATES[state].0) {
        (true, _) => "No Share Matches",
        (_, "active") => "No Active Shares",
        (_, "archived") => "No Archived Shares",
        _ => "No Shares Yet",
    }
}

fn draw_list(st: &crate::AppState, x: &Value) {
    use crate::kube::{notice, one};
    let manage = manager(st, x);
    // The web's list has no breadcrumbs.
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(SHARES.title.into());
    let sm = &x["summary"];
    let n = |k: &str| sm[k].as_i64().unwrap_or(0);
    let description = if sm.is_object() { format!("{} active · {} archived", n("shares"), n("archived")) } else { SHARES.description.to_string() };
    let mut bands = vec![];
    let error = s(x, "error");
    if !error.is_empty() {
        bands.push(one(notice(&error, 3)));
    }
    if sm.is_object() {
        let mut strip = sec("sh-strip", 6, "");
        strip.stats = super::model(vec![
            stat("Shares", n("shares"), &format!("{} on servers · {} volumes · {} gateway", n("onServers"), n("volumes"), n("gateway")), 0),
            stat("People With Access", n("people"), &format!("{} Share Users · {} users", n("shareUsers"), n("users")), 0),
            stat("Active Links", n("links"), &format!("{} expire this week", n("linksExpiringSoon")), 0),
            stat("Transferred, 24 Hours", bytes(n("bytes24h")), &format!("{} files · {} refused", n("files24h"), n("refused24h")), 0),
        ]);
        bands.push(one(strip));
    }
    let f = FILTER.with(|f| f.borrow().clone());
    let list = shown(x);
    let rows: Vec<crate::KRow> = list.iter().map(|v| share_row(v, x)).collect();
    let mut k = crate::kube::table(
        sec("sh-list", 0, "Shares"),
        &["SHARE", "SOURCE", "ACCESS", "PROTOCOLS", "USAGE", "STATE"],
        &[0.17, 0.2, 0.16, 0.14, 0.15, 0.18],
        rows,
    );
    k.bar = super::model(vec![
        input("", &f.query, "Filter by name, server or path", ""),
        choose("", &SOURCES.map(|x| x.1.to_string()), f.source, ""),
        choose("", &STATES.map(|x| x.1.to_string()), state_at(), ""),
    ]);
    let total = arr(&x["list"]).len();
    if x["list"].is_array() {
        k.footer = format!("Showing {} of {total} · Usage measured hourly and adjusted by every write through WeManageIt", list.len()).into();
    }
    if x["list"].is_array() && list.is_empty() {
        let filtered = total > 0 || !f.query.trim().is_empty() || f.source > 0;
        let mut e = sec("sh-empty", 14, empty_title(state_at(), filtered));
        e.note = if manage {
            "A share is a folder, disk or Docker volume on a server, with the people who may use it."
        } else {
            "You manage no shares. People with File sharing management, or a Manage grant on a share, see them here."
        }
        .into();
        let mut buttons = vec![];
        if manage && !filtered {
            buttons.push(crate::kube::act("sh-new", "New Share", true));
        }
        // The count is unknown to people who cannot read the summary.
        if state_at() == 0 && !filtered && !(sm.is_object() && n("archived") == 0) {
            buttons.push(crate::kube::act("sh-archived", "Show Archived Shares", false));
        }
        e.buttons = super::model(buttons);
        bands.push(crate::kube::joined(vec![k, e]));
    } else {
        bands.push(one(k));
    }
    let head = if manage { vec![item("sh-new", "New Share", true)] } else { vec![] };
    crate::panels::show(st, "shares", &description, head, bands);
}

fn item(id: &str, label: &str, primary: bool) -> crate::ActionItem {
    crate::ActionItem { id: id.into(), label: label.into(), primary, needs_row: false, danger: false }
}

// ---- A share ---------------------------------------------------------------------------

fn share_manager(st: &crate::AppState, v: &Value) -> bool {
    super::is_admin(st) || v["manage"].as_bool() == Some(true)
}

fn grants_sec(x: &Value, v: &Value) -> crate::KSec {
    let all = arr(&x["grants"]);
    let q = FILTER.with(|f| f.borrow().grants.to_lowercase());
    let shown: Vec<&Value> = all.iter().filter(|g| q.is_empty() || format!("{} {}", s(g, "name"), s(g, "detail")).to_lowercase().contains(&q)).collect();
    let rows: Vec<crate::KRow> = shown
        .iter()
        .map(|g| {
            let mut who = ln(17, s(g, "name").into_owned());
            if s(g, "kind") == "share" {
                who = ln(0, s(g, "name").into_owned());
            }
            let members = g["members"].as_i64().unwrap_or(0);
            let detail =
                if s(g, "principal") != "user" && members > 0 { format!("{} · {members} members", s(g, "detail")) } else { s(g, "detail").into_owned() };
            let mut first = vec![who];
            if s(g, "kind") == "share" {
                let mut tag = ln(17, "");
                tag.sub = "Share User".into();
                first = vec![ln(0, s(g, "name").into_owned()), tag];
            }
            first.push(ln(12, detail));
            let cidrs = strs(&g["allowCidrs"]);
            // One address a line: the cell breaks only after a comma, never
            // inside an address.
            let addr = if cidrs.is_empty() { t("Any") } else { t(cidrs.join(",\n")).mono() };
            let mut b = t("");
            b.button = "Edit".into();
            b.button2 = "Revoke".into();
            let _ = v;
            row(vec![lines(first), t(level_label(&s(g, "level"))), expiry_cell(&s(g, "expiresAt")), addr, t(protocol_list(&arr(&g["protocols"]))), b])
        })
        .collect();
    let mut k = crate::kube::table(
        sec("sh-grants", 0, "Who Has Access"),
        &["PRINCIPAL", "LEVEL", "EXPIRES", "ADDRESSES", "PROTOCOLS", ""],
        &[0.24, 0.12, 0.12, 0.2, 0.11, 0.21],
        rows,
    );
    // The filter in the heading, at the right, as the web's.
    k.actions = super::model(vec![crate::KAct {
        id: "filter".into(),
        label: "Filter".into(),
        trail: "search".into(),
        lead: FILTER.with(|f| f.borrow().grants.clone()).into(),
        ..Default::default()
    }]);
    if x["grants"]["error"].is_string() {
        k.error = s(&x["grants"], "error").into_owned().into();
    } else if !x["grants"].is_array() {
        k.note = "Loading grants…".into();
    } else if all.is_empty() {
        k.note = "Nobody has access yet. Grant Access gives people or groups a level on this share.".into();
    }
    k.footer = format!("Showing {} of {} · Changes reach open sessions at once", shown.len(), all.len()).into();
    k
}

fn facts_sec(v: &Value, x: &Value) -> crate::KSec {
    let fact = |label: &str, value: String| row(vec![t(label).sub(value)]);
    let path = if s(v, "source") == "volume" { s(v, "volume") } else { s(v, "path") }.into_owned();
    let mut rows = vec![fact("Source", format!("{} on {}", source_label(&s(v, "source")), source_where(v, x))), fact("Path", path)];
    if s(v, "source") != "remote" {
        let hm = v["hostManagement"].as_bool() == Some(true);
        rows.push(row(vec![t("Host Management").sub(if hm { "On" } else { "Off" }).tone(if hm { 1 } else { 3 })]));
        let fc = v["allowChanges"].as_bool() == Some(true);
        rows.push(row(vec![t("File Changes").sub(if fc { "Allowed" } else { "Not Allowed" }).sub2("needed for write grants and uploads").tone(if fc {
            1
        } else {
            2
        })]));
    }
    let quota = v["quotaBytes"].as_i64().filter(|q| *q > 0).map_or("None".to_string(), bytes);
    let max = v["maxFileBytes"].as_i64().filter(|q| *q > 0).map(|m| format!(" · max file {}", bytes(m))).unwrap_or_default();
    rows.extend([
        fact("Read Only", if v["readOnly"].as_bool() == Some(true) { "Yes" } else { "No" }.into()),
        fact("Quota", format!("{quota}{max}")),
        fact("Hidden Files", if v["showHidden"].as_bool() == Some(true) { "Shown" } else { "Hidden" }.into()),
        fact("Protocols", protocol_list(&arr(&v["protocols"]))),
        fact("Anonymous", anonymous_text(&strs(&v["anonymous"]["protocols"]))),
        fact("Created", format!("{} · {}", crate::kube::dash(&s(v, "createdBy")), super::schedules::local(&s(v, "createdAt"), "%-m/%-d/%Y"))),
    ]);
    let mut k = sec("sh-facts", 1, "Share");
    k.rows = super::model(rows);
    if v["writable"].as_bool() == Some(false) && !s(v, "writesUnavailable").is_empty() {
        k.note = format!("Only Read works now: {}.", s(v, "writesUnavailable")).into();
    }
    k
}

fn links_sec(x: &Value, v: &Value, manage: bool) -> Vec<crate::KSec> {
    let web = strs(&v["protocols"]).iter().any(|p| p == "web");
    let active = s(v, "state") == "active";
    let all = arr(&x["links"]);
    let rows: Vec<crate::KRow> = all
        .iter()
        .map(|l| {
            let (word, tone) = link_state(&s(l, "state"));
            let st = s(l, "state");
            let mut uses = t(link_use(l));
            if st == "limit" {
                uses = lines(vec![ln(0, link_use(l)), KLine { kind: 2, tone, text: word.into(), ..Default::default() }]);
            }
            let expires = if st == "active" || st == "limit" {
                expiry_cell(&s(l, "expiresAt"))
            } else {
                let under = if st == "revoked" && !s(l, "revokedAt").is_empty() {
                    day(&s(l, "revokedAt"))
                } else if st == "locked" && !s(l, "lockedUntil").is_empty() {
                    format!("Until {}", super::schedules::local(&s(l, "lockedUntil"), "%-I:%M:%S %p"))
                } else {
                    day(&s(l, "expiresAt"))
                };
                t(word).tone(tone).sub(under)
            };
            let mut b = t("");
            if manage && st != "revoked" {
                b.button = "Revoke".into();
                b.red = true;
            }
            row(vec![
                t(s(l, "label").into_owned()).sub(format!("…/s/…{}", s(l, "hint"))).submono(),
                t(link_kind(l)),
                t(s(l, "path").into_owned()).mono(),
                t(link_protection(l)),
                uses,
                expires,
                t(crate::kube::dash(&s(l, "createdByName"))),
                b,
            ])
        })
        .collect();
    let mut k = crate::kube::table(
        sec("sh-links", 0, "Links"),
        &["Link", "Kind", "Folder Or File", "Protection", "Downloads", "Expires", "Created By", ""],
        &[0.16, 0.11, 0.13, 0.12, 0.11, 0.13, 0.13, 0.11],
        rows,
    );
    if manage && active && web {
        k.actions = super::model(vec![crate::kube::act("sh-new-link", "New Link", true)]);
    }
    if x["links"]["error"].is_string() {
        k.error = s(&x["links"], "error").into_owned().into();
    } else if !x["links"].is_array() {
        k.note = "Loading links…".into();
    } else if all.is_empty() {
        k.note = "No links yet. A link lets anyone who has it download files, or upload them to a drop box, without an account.".into();
    }
    k.footer = "Links are shown once, when they are made. Links stop working when their creator loses access.".into();
    let mut out = vec![];
    if !web && active {
        out.push(crate::kube::notice("Links are web pages: allow Web on this share before making one.", 2));
    }
    out.push(k);
    out
}

/// Whether the instance serves a protocol: Some(on), or None when this
/// person cannot read the instance's settings.
fn instance_on(x: &Value, p: &str) -> Option<bool> {
    if p == "web" {
        return Some(true);
    }
    let list = x["protocols"].as_array()?;
    let row = |q: &str| list.iter().find(|r| s(r, "protocol") == q);
    if p == "scp" {
        let sftp = row("sftp");
        return Some(sftp.is_some_and(|r| r["enabled"].as_bool() == Some(true) && r["options"]["scp"].as_bool() == Some(true)));
    }
    Some(row(p).is_some_and(|r| r["enabled"].as_bool() == Some(true)))
}

fn ssh_port(x: &Value) -> String {
    arr(&x["protocols"])
        .iter()
        .find(|r| s(r, "protocol") == "sftp")
        .and_then(|r| s(r, "listen").rsplit_once(':').map(|(_, p)| p.to_string()))
        .unwrap_or_else(|| "2222".into())
}

/// The instance's own address, as the web's location.origin.
fn origin(host: &str) -> (String, String) {
    let host = host.trim_end_matches('/');
    let base = if host.contains("://") { host.to_string() } else { format!("https://{host}") };
    let host = base.split("://").nth(1).unwrap_or(&base).split(['/', ':']).next().unwrap_or_default().to_string();
    (base, host)
}

fn protocols_secs(x: &Value, v: &Value, manage: bool, is_admin: bool, server: &str) -> (crate::KSec, crate::KSec) {
    let allowed = strs(&v["protocols"]);
    let active = s(v, "state") == "active";
    let (base, host) = origin(server);
    let slug = enc(&s(v, "slug"));
    let port = ssh_port(x);
    let rows: Vec<crate::KRow> = PROTOCOLS
        .iter()
        .map(|(id, label)| {
            let on = allowed.iter().any(|p| p == id);
            let inst = instance_on(x, id);
            let off = inst == Some(false);
            let setting = match inst {
                None => t("—").tone(0),
                Some(false) => t("Off").tone(4),
                Some(true) => match *id {
                    "sftp" | "scp" => t(format!("On · :{port}")).tone(1),
                    "webdav" => t("On · /dav/").tone(1),
                    _ => t("On").tone(1),
                },
            };
            let address = if off && !on {
                t("Turn on in Protocols").tone(23)
            } else if !on {
                t("—")
            } else {
                t(match *id {
                    "web" => format!("{base}/files/{slug}/"),
                    "sftp" => format!("sftp://{host}:{port}/{slug}"),
                    "scp" => format!("scp://{host}:{port}/{slug}"),
                    "webdav" => format!("{base}/dav/{slug}/"),
                    _ => "—".into(),
                })
                .mono()
            };
            let mut sw = t(if on { "On" } else { "Off" });
            sw.tone = if !manage || !active || (off && !on) { 20 } else { 19 };
            sw.on = on;
            row(vec![t(if *id == "web" { "Web (File Share Page)".to_string() } else { label.to_string() }), setting, sw, address])
        })
        .collect();
    let k = crate::kube::table(
        sec("sh-protocols", 0, "Protocols For This Share"),
        &["Protocol", "Instance Setting", "This Share", "Address"],
        &[0.22, 0.2, 0.16, 0.42],
        rows,
    );
    let anon = strs(&v["anonymous"]["protocols"]);
    let mut rows = vec![{
        let mut r = row(vec![t("Allow Anonymous Read")]);
        r.kind = 4;
        r
    }];
    for p in ANONYMOUS {
        let checked = anon.iter().any(|a| a == p);
        let may = allowed.iter().any(|a| a == p);
        let mut c = t(protocol(p));
        if !may {
            c = c.sub(format!("Allow {} on this share first", protocol(p)));
        }
        let mut r = row(vec![c]);
        r.kind = 5;
        r.on = checked;
        r.off = !is_admin || !active || (!checked && !may);
        rows.push(r);
    }
    // "anonymous" as code, as the web's.
    let mut said = t("Username ");
    said.sub = "anonymous".into();
    said.sub2 = " with any password, over the protocols chosen. Anonymous access only lists and downloads; uploads from people without an account go through a drop-box link.".into();
    said.mono = true;
    let mut words = row(vec![said]);
    words.kind = 6;
    rows.push(words);
    // The web's callouts come under the words: a warn one for a
    // non-administrator, then the info one.
    let callout = |words: &str, tone: i32| {
        let mut c = t(words);
        c.tone = tone;
        let mut r = row(vec![c]);
        r.kind = 56;
        r
    };
    if !is_admin {
        rows.push(callout("Only an instance administrator can change anonymous access.", 2));
    }
    rows.push(callout("Grants can narrow protocols further. A grant that lists none uses the protocols allowed here.", 0));
    let mut a = sec("sh-anonymous", 7, "Anonymous Access");
    // The legend and its checks in the web's fieldset frame.
    a.frame_from = 1;
    a.frame_to = 1 + ANONYMOUS.len() as i32;
    a.rows = super::model(rows);
    (k, a)
}

fn activity_sec(x: &Value) -> crate::KSec {
    let items = if x["activity"]["items"].is_array() { arr(&x["activity"]["items"]) } else { vec![] };
    let rows: Vec<crate::KRow> = items
        .iter()
        .map(|e| {
            let (word, tone) = outcome(&s(e, "outcome"));
            let size = e["bytes"].as_i64().filter(|b| *b > 0).map_or("—".to_string(), bytes);
            row(vec![
                t(crate::infra::ago(&s(e, "at"), super::now())),
                t(s(e, "who").into_owned()),
                t(action_label(&s(e, "action"))),
                t(crate::kube::dash(&s(e, "path"))).mono(),
                t(size).tone(21),
                t(protocol_list(&[e["protocol"].clone()])),
                t(crate::kube::dash(&s(e, "address"))).mono(),
                t(word).tone(tone),
            ])
        })
        .collect();
    let mut k = crate::kube::table(
        sec("sh-activity", 0, "Activity"),
        &["TIME", "WHO", "ACTION", "PATH", "SIZE", "PROTOCOL", "ADDRESS", "OUTCOME"],
        &[0.12, 0.11, 0.1, 0.17, 0.08, 0.09, 0.13, 0.2],
        rows,
    );
    let (p, a) = activity_at();
    let mut protos = vec!["All Protocols".to_string()];
    protos.extend(PROTOCOLS.iter().map(|x| x.1.to_string()));
    k.bar = super::model(vec![choose("", &protos, p, ""), choose("", &ACTIONS.map(|x| x.1.to_string()), a, "")]);
    if x["activity"]["error"].is_string() {
        k.error = s(&x["activity"], "error").into_owned().into();
    } else if !x["activity"].is_object() {
        k.note = "Loading activity…".into();
    } else if items.is_empty() {
        k.note = "Nothing yet.".into();
    }
    k.footer = "Every transfer is also in the audit trail (fileshare.upload, fileshare.download). Kept here for 90 days.".into();
    if x["activity"]["before"].as_i64().unwrap_or(0) > 0 {
        k.buttons = super::model(vec![crate::kube::act("sh-older", "Show Older", false)]);
    }
    k
}

fn draw_share(st: &crate::AppState, x: &Value, v: &Value) {
    use crate::kube::{notice, one};
    let manage = share_manager(st, v);
    let name = s(v, "name").into_owned();
    st.set_list_crumbs(crate::kube::strings(&["File Sharing".into(), "Shares".into(), name.clone()]));
    st.set_list_title(name.as_str().into());
    let mut bands = vec![];
    let archived = s(v, "state") == "archived";
    if v["mountChanged"].as_bool() == Some(true) {
        // The web's bad fs-callout, its lead bold and a link button.
        let mut n = notice(&format!("A different disk, or none, is mounted at {} than when the share was made, so access is refused.", s(v, "path")), 3);
        n.boxed = true;
        n.legend = "Mount Changed.".into();
        if manage {
            n.buttons = super::model(vec![crate::kube::act("sh-mount", "Confirm The Disk Now Mounted", false)]);
        }
        bands.push(one(n));
    }
    if archived {
        bands.push(one(notice("This share is archived: nobody can use it, and its links were revoked. Restore it to bring its grants back.", 0)));
    }
    let grants = arr(&x["grants"]);
    let count = |pred: &dyn Fn(&Value) -> bool| grants.iter().filter(|g| pred(g)).count();
    let users = count(&|g| s(g, "principal") == "user" && s(g, "kind") != "share");
    let share_users = count(&|g| s(g, "principal") == "user" && s(g, "kind") == "share");
    let groups = count(&|g| s(g, "principal") != "user");
    let usage = if s(v, "source") == "remote" { "Not measured".to_string() } else { bytes(v["usedBytes"].as_i64().unwrap_or(0)) };
    let mut detail = v["quotaBytes"].as_i64().filter(|q| *q > 0).map_or("No quota".to_string(), |q| format!("of {} quota", bytes(q)));
    if !s(v, "usedAt").is_empty() {
        detail.push_str(&format!(" · scanned {}", super::wscommon::when(&s(v, "usedAt"))));
    }
    let mut strip = sec("sh-share-strip", 6, "");
    strip.stats = super::model(vec![
        stat("Usage", usage, &detail, 0),
        stat("Grants", v["grants"].as_i64().unwrap_or(0), &format!("{users} users · {share_users} Share Users · {groups} groups"), 0),
        stat("Links", v["links"].as_i64().unwrap_or(0), "", 0),
    ]);
    bands.push(one(strip));
    let tab = TAB.with(Cell::get).min(3);
    let mut tabs = sec("sh-tabs", 23, "");
    let mut tr = row(vec![
        // The counts in the tabs' pills, as the web's tab badges.
        t(TABS[0]).sub(v["grants"].as_i64().unwrap_or(0).to_string()),
        t(TABS[1]).sub(v["links"].as_i64().unwrap_or(0).to_string()),
        t(TABS[2]),
        t(TABS[3]),
    ]);
    tr.pick = tab as i32;
    tabs.rows = super::model(vec![tr]);
    bands.push(one(tabs));
    match tab {
        1 => bands.extend(links_sec(x, v, manage).into_iter().map(one)),
        2 => {
            let server = st.get_server_host().to_string();
            let (k, a) = protocols_secs(x, v, manage, super::is_admin(st), &server);
            bands.push(crate::kube::two_own(k, a, 0.68));
        }
        3 => bands.push(one(activity_sec(x))),
        _ => bands.push(crate::kube::two_own(grants_sec(x, v), facts_sec(v, x), 0.68)),
    }
    let mut head = vec![item("sh-browse", "Browse Files", false)];
    if manage {
        head.push(item("sh-edit", "Edit", false));
        head.push(if archived { item("sh-restore", "Restore", false) } else { item("sh-archive", "Archive", false) });
    }
    if !archived {
        head.push(item("sh-grant", "Grant Access", true));
    }
    crate::panels::show(st, "shares", "", head, bands);
    st.set_list_tag(source_label(&s(v, "source")).into());
    st.set_list_tag_tone(6);
    let (word, tone) = share_state(v);
    let path = if s(v, "source") == "volume" { s(v, "volume") } else { s(v, "path") };
    let mut meta = vec![
        crate::MetaPart { text: format!("{} {}", if s(v, "source") == "remote" { "Connection" } else { "Server" }, source_where(v, x)).into(), tone: -1 },
        // The path and slug as code, as the web's.
        crate::MetaPart { text: path.as_ref().into(), tone: -2 },
        crate::MetaPart { text: "Slug".into(), tone: -5 },
        crate::MetaPart { text: s(v, "slug").into_owned().into(), tone: -2 },
    ];
    meta.push(crate::MetaPart { text: word.into(), tone: meta_level(tone) });
    st.set_list_meta(super::model(meta));
    // The web's fs-meta: 16px between its parts.
    st.set_list_meta_gap(16.0);
    // Browse Files is the web's link button.
    st.set_list_header_link("sh-browse".into());
}

/// A cell tone as a Status level (3 good, 1 warning, 2 bad, 4 neutral).
fn meta_level(tone: i32) -> i32 {
    match tone {
        1 => 3,
        2 => 1,
        3 => 2,
        _ => 4,
    }
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (_, x) = data(p);
    st.set_list_tabs(slint::ModelRc::default());
    let id = open_id();
    if !id.is_empty() {
        if x["share"]["id"].is_string() {
            return draw_share(st, &x, &x["share"]);
        }
        // Still reading, or gone: the crumbs and any error.
        st.set_list_crumbs(crate::kube::strings(&["File Sharing".into(), "Shares".into(), "Share".into()]));
        st.set_list_title("Share".into());
        let mut bands = vec![];
        if x["share"]["error"].is_string() {
            bands.push(crate::kube::one(crate::kube::notice(&s(&x["share"], "error"), 3)));
        } else {
            let mut k = sec("sh-loading", 5, "");
            k.rows = super::model(vec![row(vec![t("Loading share…").tone(23)])]);
            bands.push(crate::kube::one(k));
        }
        return crate::panels::show(st, "shares", "", vec![], bands);
    }
    draw_list(st, &x);
}

// ---- Clicks ----------------------------------------------------------------------------

fn open(app: &crate::App, id: &str, tab: usize) {
    set_open(id);
    TAB.with(|t| t.set(tab));
    FILTER.with(|f| f.borrow_mut().grants.clear());
    again(app);
}

pub fn crumb(app: &crate::App, i: i32) -> bool {
    let owner = app.ui.upgrade().map(|ui| slint::ComponentHandle::global::<crate::AppState>(&ui).get_kube_owner().to_string()).unwrap_or_default();
    if owner != "shares" || open_id().is_empty() || i != 1 {
        return false;
    }
    open(app, "", 0);
    true
}

fn current(x: &Value) -> Option<Value> {
    x["share"]["id"].is_string().then(|| x["share"].clone())
}

fn browse(app: &crate::App, v: &Value) {
    app.open_browser(&format!("/files/{}/", enc(&s(v, "slug"))));
}

fn post(app: &crate::App, path: String) {
    super::vulnerabilities::call(app, "POST", path, None, |app, _| again(app));
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if !id.starts_with("sh-") {
        return false;
    }
    let Some(x) = page(app) else { return true };
    let v = current(&x);
    match (id, v) {
        ("sh-new", _) => open_new(app, &x),
        ("sh-browse", Some(v)) => browse(app, &v),
        ("sh-edit", Some(v)) => app.open_form(share_form(Some(&v), &x, admin(app))),
        ("sh-archive", Some(v)) => app.open_form(archive_form(&v)),
        ("sh-restore", Some(v)) => post(app, format!("/api/file-shares/{}/restore", enc(&s(&v, "id")))),
        ("sh-grant", Some(v)) => open_grant(app, &v, None),
        _ => {}
    }
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some(x) = page(app) else { return };
    let r = row.max(0) as usize;
    match (sid, id) {
        (_, "sh-new") => open_new(app, &x),
        (_, "sh-archived") => {
            if let Ok(mut st) = STATE.lock() {
                *st = 1;
            }
            again(app);
        }
        ("sh-tabs", "tab") => {
            TAB.with(|t| t.set(r.min(3)));
            app.render();
        }
        ("sh-list", "link") => {
            if let Some(v) = shown(&x).get(r) {
                open(app, &s(v, "id"), 0);
            }
        }
        ("sh-list", "menu") => {
            let Some(v) = shown(&x).get(r).cloned() else { return };
            match item {
                0 => open(app, &s(&v, "id"), 0),
                1 => open(app, &s(&v, "id"), 3),
                _ => browse(app, &v),
            }
        }
        (_, "sh-mount") => {
            if let Some(v) = current(&x) {
                post(app, format!("/api/file-shares/{}/confirm-mount", enc(&s(&v, "id"))));
            }
        }
        (_, "sh-new-link") => {
            if let Some(v) = current(&x) {
                app.open_form(link_form(&v));
            }
        }
        (_, "sh-older") => {}
        ("sh-grants", "cell-button" | "cell-button2") => {
            let Some(v) = current(&x) else { return };
            let q = FILTER.with(|f| f.borrow().grants.to_lowercase());
            let list: Vec<Value> =
                arr(&x["grants"]).into_iter().filter(|g| q.is_empty() || format!("{} {}", s(g, "name"), s(g, "detail")).to_lowercase().contains(&q)).collect();
            let Some(g) = list.get(r) else { return };
            if id == "cell-button" {
                open_grant(app, &v, Some(g));
            } else {
                app.open_form(revoke_grant_form(&v, g));
            }
        }
        ("sh-links", "cell-button") => {
            let Some(v) = current(&x) else { return };
            if let Some(l) = arr(&x["links"]).get(r) {
                app.open_form(revoke_link_form(&v, l));
            }
        }
        ("sh-protocols", "cell-check") => {
            let Some(v) = current(&x) else { return };
            let Some((p, _)) = PROTOCOLS.get(r) else { return };
            let mut list = strs(&v["protocols"]);
            if list.iter().any(|x| x == p) {
                list.retain(|x| x != p);
            } else {
                list.push(p.to_string());
            }
            save_share(app, &v, json!({ "protocols": list }));
        }
        ("sh-anonymous", "check" | "toggle" | "row-check") => {
            let Some(v) = current(&x) else { return };
            // Row 0 is the legend; the protocols follow.
            let Some(p) = r.checked_sub(1).and_then(|i| ANONYMOUS.get(i)) else { return };
            let mut list = strs(&v["anonymous"]["protocols"]);
            if list.iter().any(|x| x == p) {
                list.retain(|x| x != p);
            } else {
                list.push(p.to_string());
            }
            save_share(app, &v, json!({ "anonymous": { "protocols": list, "upload": false } }));
        }
        _ => {}
    }
}

/// The web's shareUpdate with a change: PUT the share whole.
fn save_share(app: &crate::App, v: &Value, change: Value) {
    let mut body = json!({
        "name": v["name"], "slug": v["slug"], "description": v["description"], "readOnly": v["readOnly"],
        "allowSystem": v["allowSystem"], "quotaBytes": v["quotaBytes"], "maxFileBytes": v["maxFileBytes"],
        "protocols": v["protocols"], "showHidden": v["showHidden"], "anonymous": v["anonymous"], "version": v["version"],
    });
    if let (Some(b), Some(c)) = (body.as_object_mut(), change.as_object()) {
        for (k, val) in c {
            b.insert(k.clone(), val.clone());
        }
    }
    super::vulnerabilities::call(app, "PUT", format!("/api/file-shares/{}", enc(&s(v, "id"))), Some(body), |app, _| again(app));
}

/// The filters: Source and State on the list; Protocol and Action on Activity.
pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    let i = i.max(0) as usize;
    match (sid, id) {
        ("sh-list", "row-1") => FILTER.with(|f| f.borrow_mut().source = i.min(SOURCES.len() - 1)),
        ("sh-list", "row-2") => {
            if let Ok(mut st) = STATE.lock() {
                *st = i.min(STATES.len() - 1);
            }
            return again(app);
        }
        ("sh-activity", "row-0") => {
            if let Ok(mut a) = ACTIVITY.lock() {
                a.0 = i.min(PROTOCOLS.len());
            }
            return again(app);
        }
        ("sh-activity", "row-1") => {
            if let Ok(mut a) = ACTIVITY.lock() {
                a.1 = i.min(ACTIONS.len() - 1);
            }
            return again(app);
        }
        _ => return,
    }
    app.render();
}

/// The searches.
pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    match (sid, row) {
        ("sh-list", 0) => FILTER.with(|f| f.borrow_mut().query = text.to_string()),
        ("sh-grants", 0) => FILTER.with(|f| f.borrow_mut().grants = text.to_string()),
        _ => return,
    }
    app.render();
}

// ---- New Share and Edit ----------------------------------------------------------------

fn servers(x: &Value) -> Vec<Value> {
    arr(&x["servers"]).into_iter().filter(|a| a["revoked"].as_bool() != Some(true)).collect()
}

fn gateways(x: &Value) -> Vec<Value> {
    arr(&x["connections"]).into_iter().filter(|c| s(c, "source").is_empty() || s(c, "source") == "connection").collect()
}

fn connection_label(c: &Value) -> String {
    let proto = match &*s(c, "protocol") {
        "ftps" => "FTPS",
        "webdav" => "WebDAV",
        _ => "SFTP",
    };
    let port = c["port"].as_i64().map(|p| format!(":{p}")).unwrap_or_default();
    format!("{} ({proto} · {}{port})", s(c, "name"), s(c, "host"))
}

fn field<'a>(f: &'a Form, label: &str) -> Option<&'a F> {
    f.fields.iter().find(|x| x.label == label || x.about == label)
}

fn val(f: &Form, label: &str) -> String {
    field(f, label).map(|x| x.value.clone()).unwrap_or_default()
}

fn on(f: &Form, label: &str) -> bool {
    field(f, label).is_some_and(|x| x.on)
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

fn open_new(app: &crate::App, x: &Value) {
    let mut f = share_form(None, x, admin(app));
    if app.client().is_none() {
        // The demo: every server's sources, as the web harness answers.
        let d = demo_data();
        let mut all = json!({});
        for sv in servers(x) {
            let id = s(&sv, "id").into_owned();
            all[&id] = first(&d, &[format!("/file-shares/sources?environment={id}")]);
        }
        f.data["sources"] = all;
        adjust_share(&mut f);
    }
    app.open_form(f);
    share_watch(app);
}

/// New Share, or Edit (the source then stays): the web's ShareDialog.
fn share_form(v: Option<&Value>, x: &Value, is_admin: bool) -> Form {
    let g = |k: &str| v.map(|v| s(v, k).into_owned()).unwrap_or_default();
    let mut fields = vec![
        F::text("", "Name").value(&g("name")).half(),
        F::text("", "Slug")
            .value(&g("slug"))
            .half()
            .hint(&format!("In paths: /{} on the File Share page and over protocols.", if g("slug").is_empty() { "slug".into() } else { g("slug") })),
        F::text("", "Description").value(&g("description")),
    ];
    if let Some(v) = v {
        let path = if s(v, "source") == "volume" { s(v, "volume") } else { s(v, "path") };
        let where_ = format!("{} on {}", source_label(&s(v, "source")), source_where(v, x));
        fields.push(F::line("", &[("Source", 4), (where_.as_str(), 0)]));
        fields.push(F::line("", &[("Path", 4), (path.as_ref(), 2)]));
    } else {
        let mut legend = F::new("", "Source", FK::Note);
        legend.item = 6;
        legend.frame = 1;
        fields.push(legend);
        let mut source = F::new(
            "",
            "Source choice",
            FK::Radio(vec![
                ("folder".into(), "Folder On A Server".into()),
                ("mount".into(), "Disk Or Mount".into()),
                ("volume".into(), "Docker Volume".into()),
                ("remote".into(), "Remote Location".into()),
            ]),
        );
        source.item = 24;
        source.rows = 4;
        source.frame = 2;
        source.notes = vec![
            "A path on a server with an agent".into(),
            "A whole disk or mount point on a server".into(),
            "A local volume on a server’s Docker".into(),
            "A File Connection; WeManageIt is the gateway".into(),
        ];
        fields.push(source);
        let conns = gateways(x);
        let mut copts: Vec<(String, String)> = conns.iter().map(|c| (s(c, "id").into_owned(), connection_label(c))).collect();
        if copts.is_empty() {
            copts.push((String::new(), "No File Connections".into()));
        }
        let mut conn = F::new("", "File Connection", FK::Select(copts)).half();
        conn.group = "remote";
        conn.frame = 2;
        if conns.is_empty() {
            conn.hint = "No File Connections yet. Add one under File Sharing → File Connections.".into();
            conn.disabled = true;
        }
        fields.push(conn);
        let mut remote = F::text("", "Remote Folder").placeholder("/").half().hint("A folder under the connection’s base folder, such as /outbound.");
        remote.group = "remote";
        remote.frame = 2;
        fields.push(remote);
        let mut gw = callout(
            "gateway",
            "People sign in to WeManageIt, and WeManageIt signs in to the remote server with the connection’s Credential. The remote server sees WeManageIt, not the person: Activity here is the record of who did what.",
            1,
        );
        gw.group = "remote";
        gw.frame = 2;
        fields.push(gw);
        let list = servers(x);
        let mut sopts: Vec<(String, String)> = list
            .iter()
            .map(|a| {
                let off = a["online"].as_bool() == Some(false);
                (s(a, "id").into_owned(), format!("{}{}", s(a, "name"), if off { " (offline)" } else { "" }))
            })
            .collect();
        if sopts.is_empty() {
            sopts.push((String::new(), "No servers".into()));
        }
        let mut server = F::new("", "Server", FK::Select(sopts)).half();
        server.group = "local";
        server.frame = 2;
        fields.push(server);
        let mut folder = F::text("", "Folder").half().hint("An absolute path on the server, such as /srv/exchange.");
        folder.group = "folder";
        folder.frame = 2;
        fields.push(folder);
        let mut mount = F::new("", "Disk Or Mount", FK::Select(vec![(String::new(), "Choose a mount".into())])).half();
        mount.group = "mount";
        mount.frame = 2;
        fields.push(mount);
        let mut volume = F::new("", "Volume", FK::Select(vec![(String::new(), "Choose a volume".into())])).half();
        volume.group = "volume";
        volume.frame = 2;
        fields.push(volume);
        for (about, words, edge) in [
            ("host", "", 1),
            ("mount-note", "If a different disk is later mounted here, the share shows ", 0),
            ("volume-note", "Docker volumes are shared read-only: the agent never changes files under /var/lib/docker.", 0),
        ] {
            let mut c = callout(about, words, edge);
            if about == "mount-note" {
                // "Mount Changed" in bold, as the web's.
                c.placeholder = "Mount Changed".into();
                c.value = " and refuses access until you confirm it.".into();
            }
            c.frame = 2;
            if about == "volume-note" {
                c.label = "Read Only On This Server.".into();
            }
            fields.push(c);
        }
        for i in 0..3 {
            let mut c = callout(&format!("problem-{i}"), "", 3);
            c.frame = 2;
            fields.push(c);
        }
        if let Some(last) = fields.last_mut() {
            last.frame = 3;
        }
    }
    let mut legend = F::new("", "Limits", FK::Note);
    legend.item = 6;
    legend.frame = 1;
    fields.push(legend);
    let size = |k: &str| v.and_then(|v| v[k].as_i64()).filter(|n| *n > 0);
    let mut quota =
        F::text("", "Quota").value(&size_text(size("quotaBytes"))).placeholder("500 GB").half().hint("Counted by WeManageIt; scanned hourly. Empty for none.");
    quota.frame = 2;
    fields.push(quota);
    let mut max = F::text("", "Max File Size").value(&size_text(size("maxFileBytes"))).placeholder("20 GB").half().hint("Empty for none.");
    max.frame = 2;
    fields.push(max);
    let flag = |k: &str| v.is_some_and(|v| v[k].as_bool() == Some(true));
    let mut ro = F::new("", "Read Only", FK::Check).hint("Every grant is capped at Read");
    ro.on = flag("readOnly");
    ro.frame = 2;
    fields.push(ro);
    let mut hidden = F::new("", "Show Hidden Files", FK::Check).hint("Dot files; upload part files are always hidden");
    hidden.on = flag("showHidden");
    hidden.frame = if is_admin { 2 } else { 3 };
    fields.push(hidden);
    if is_admin {
        let mut sys = F::new("", "Allow System Folder", FK::Check)
            .hint("Share a folder such as /etc or /var/lib. Administrators only; you are asked to confirm it’s you.");
        sys.on = flag("allowSystem");
        sys.frame = 3;
        fields.push(sys);
    }
    let mut legend = F::new("", "Protocols", FK::Note);
    legend.item = 6;
    legend.frame = 1;
    fields.push(legend);
    let mut protos = F::new("", "Protocols choice", FK::Checks(PROTOCOLS.iter().map(|(a, b)| (a.to_string(), b.to_string())).collect()));
    protos.across = true;
    // Unlabelled under its legend: no item draws a label.
    protos.item = 27;
    protos.frame = 2;
    let have = v.map(|v| strs(&v["protocols"])).unwrap_or_else(|| vec!["web".into()]);
    protos.picked = PROTOCOLS.iter().map(|(p, _)| have.iter().any(|h| h == p)).collect();
    fields.push(protos);
    let mut words = F::new("", "", FK::Note);
    words.item = 6;
    words.hint = "The web File Share page works now; SFTP, SCP, WebDAV and FTPS answer once an administrator turns them on.".into();
    words.frame = 3;
    fields.push(words);
    let (method, path) = match v {
        Some(v) => ("PUT", format!("/api/file-shares/{}", enc(&s(v, "id")))),
        None => ("POST", "/api/file-shares".to_string()),
    };
    let mut f = Form::new("sh-share", if v.is_some() { "Edit Share" } else { "New Share" }, method, path, fields);
    f.wide = true;
    f.submit = if v.is_some() { "Save Changes" } else { "Create Share" }.into();
    if v.is_none() {
        f.aside = "Next: grant access on the share’s Access tab".into();
    }
    f.record = v.cloned().unwrap_or(Value::Null);
    f.data = json!({ "sources": {}, "slugTouched": v.is_some(), "servers": servers(x) });
    f.adjust = adjust_share;
    f.ready = |f| share_problem(f).is_empty();
    f.shape = shape_share;
    f.saved = Some(again);
    f.watch = Some(share_watch);
    adjust_share(&mut f);
    f
}

fn share_problem(f: &Form) -> String {
    let editing = !f.record.is_null();
    let source = chosen(f, "Source choice");
    let remote = source == "remote";
    let path = if remote { val(f, "Remote Folder") } else { val(f, "Folder") };
    if val(f, "Name").trim().is_empty() {
        "Enter a name.".into()
    } else if !valid_slug(&val(f, "Slug")) {
        "The slug is lowercase letters, digits and dashes.".into()
    } else if parse_size(&val(f, "Quota")).is_err() || parse_size(&val(f, "Max File Size")).is_err() {
        "Write sizes as numbers with a unit, such as 500 GB.".into()
    } else if !editing && remote && chosen(f, "File Connection").is_empty() {
        "Choose a File Connection.".into()
    } else if !editing && remote && !path.trim().starts_with('/') {
        "Enter the remote folder as a path, such as /outbound.".into()
    } else if !editing && ((source == "folder" && !path.trim().starts_with('/')) || (source == "mount" && !chosen(f, "Disk Or Mount").starts_with('/'))) {
        // As the web's: a mount is a path too.
        "Enter the folder as an absolute path, such as /srv/exchange.".into()
    } else if !editing && source == "volume" && chosen(f, "Volume").is_empty() {
        "Choose a volume.".into()
    } else {
        String::new()
    }
}

/// What shows for the chosen source; the slug follows the name until
/// typed; the mounts, volumes and host callout follow the server.
fn adjust_share(f: &mut Form) {
    let editing = !f.record.is_null();
    let name = val(f, "Name");
    let touched = f.data["slugTouched"].as_bool() == Some(true);
    let last = f.data["lastSlug"].as_str().unwrap_or_default().to_string();
    if let Some(slug) = f.fields.iter_mut().find(|x| x.label == "Slug") {
        if !touched {
            if slug.value != last {
                // Typed by hand: the name no longer sets it.
                f.data["slugTouched"] = json!(true);
            } else {
                slug.value = slug_of(&name);
            }
        }
        slug.value = slug.value.to_lowercase();
        slug.hint = format!("In paths: /{} on the File Share page and over protocols.", if slug.value.is_empty() { "slug" } else { slug.value.as_str() });
        f.data["lastSlug"] = json!(slug.value);
    }
    if editing {
        return;
    }
    let source = chosen(f, "Source choice");
    let server = chosen(f, "Server");
    let src = f.data["sources"][server.as_str()].clone();
    let server_name = arr(&f.data["servers"]).iter().find(|a| s(a, "id") == server).map(|a| s(a, "name").into_owned()).unwrap_or_default();
    let mounts: Vec<(String, String)> = std::iter::once((String::new(), "Choose a mount".to_string()))
        .chain(arr(&src["mounts"]).iter().map(|m| {
            let p = s(m, "path").into_owned();
            let id = s(m, "identity");
            let extra = if id.is_empty() { String::new() } else { format!(" · {id}") };
            let root = if p == "/" { " (the root cannot be shared)" } else { "" };
            (p.clone(), format!("{p} · {}{extra}{root}", s(m, "fsType")))
        }))
        .collect();
    let volumes: Vec<(String, String)> = std::iter::once((String::new(), "Choose a volume".to_string()))
        .chain(arr(&src["volumes"]).iter().map(|v| {
            let local = s(v, "driver") == "local";
            (s(v, "name").into_owned(), format!("{} · {}{}", s(v, "name"), s(v, "driver"), if local { "" } else { " (only local volumes)" }))
        }))
        .collect();
    let problems = strs(&src["problems"]);
    let hm = src["hostManagement"].as_bool() == Some(true);
    let ac = src["allowChanges"].as_bool() == Some(true);
    for x in f.fields.iter_mut() {
        match x.group {
            "remote" => x.hidden = source != "remote",
            "local" => x.hidden = source == "remote",
            "folder" => x.hidden = source != "folder",
            "mount" => {
                x.hidden = source != "mount";
                let keep = x.choice().to_string();
                x.kind = FK::Select(mounts.clone());
                x.choose(&keep);
            }
            "volume" => {
                x.hidden = source != "volume";
                let keep = x.choice().to_string();
                x.kind = FK::Select(volumes.clone());
                x.choose(&keep);
            }
            _ => {}
        }
        match x.about.as_str() {
            "host" => {
                x.hidden = source == "remote" || !src.is_object() || server_name.is_empty();
                x.chips = vec![
                    (format!("Host Management {}", if hm { "On" } else { "Off" }), if hm { 3 } else { 2 }),
                    (format!("File Changes {}", if ac { "Allowed" } else { "Not Allowed" }), if ac { 3 } else { 1 }),
                ];
                x.hint = format!(
                    "on {server_name}. {}",
                    if !hm {
                        "Turn on Host Management on this server before sharing its files."
                    } else if ac {
                        "Write grants and uploads are available."
                    } else {
                        "Grants are limited to Read until an administrator turns on Allow File Changes for this server."
                    }
                );
                x.table_tones = vec![if hm && ac { 1 } else { 3 }];
            }
            "mount-note" => x.hidden = source != "mount",
            "volume-note" => x.hidden = source != "volume",
            a if a.starts_with("problem-") => {
                let i: usize = a[8..].parse().unwrap_or(0);
                x.hidden = source == "remote" || i >= problems.len();
                x.hint = problems.get(i).cloned().unwrap_or_default();
            }
            _ => {}
        }
    }
    close_source_frame(f);
}

/// The Source group's box closes under its last shown field (frame 3), so
/// a hidden problem line never takes the box's bottom edge and padding.
fn close_source_frame(f: &mut Form) {
    let end = f.fields.iter().position(|x| x.label == "Limits" && x.frame == 1).unwrap_or(f.fields.len());
    let inside: Vec<usize> = (0..end).filter(|&i| matches!(f.fields[i].frame, 2 | 3)).collect();
    let last = inside.iter().rev().find(|&&i| !f.fields[i].hidden).copied();
    for i in inside {
        f.fields[i].frame = if Some(i) == last { 3 } else { 2 };
    }
}

/// Reads a server's mounts and volumes when it is chosen.
fn share_watch(app: &crate::App) {
    let server = {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        if !f.record.is_null() || f.fields.iter().all(|x| x.label != "Server") {
            return;
        }
        let server = chosen(f, "Server");
        if server.is_empty() || !f.data["sources"][server.as_str()].is_null() || s(&f.data, "sourcesFor") == server {
            (f.adjust)(f);
            return;
        }
        f.data["sourcesFor"] = json!(server);
        server
    };
    let Some(client) = app.client() else { return };
    let path = format!("/api/file-shares/sources?environment={}", enc(&server));
    app.rt.spawn(async move {
        let r = client.call("GET", &path, &[], None).await;
        crate::on_ui(move |app, _| {
            {
                let mut slot = app.form.borrow_mut();
                let Some(f) = slot.as_mut() else { return };
                match r {
                    Ok(v) => f.data["sources"][server.as_str()] = v,
                    Err(e) => f.error = crate::pages::explain(&e),
                }
                (f.adjust)(f);
            }
            app.form_paint(true);
        });
    });
}

fn shape_share(f: &Form, body: &mut Value) {
    let picked = field(f, "Protocols choice").map(|x| PROTOCOLS.iter().zip(&x.picked).filter(|(_, on)| **on).map(|((p, _), _)| json!(p)).collect::<Vec<_>>());
    let mut b = json!({
        "name": val(f, "Name").trim(),
        "slug": val(f, "Slug"),
        "description": val(f, "Description").trim(),
        "readOnly": on(f, "Read Only"),
        "quotaBytes": parse_size(&val(f, "Quota")).ok().flatten(),
        "maxFileBytes": parse_size(&val(f, "Max File Size")).ok().flatten(),
        "protocols": picked.unwrap_or_default(),
        "showHidden": on(f, "Show Hidden Files"),
        "allowSystem": on(f, "Allow System Folder"),
    });
    if !f.record.is_null() {
        b["version"] = f.record["version"].clone();
    } else {
        let source = chosen(f, "Source choice");
        b["source"] = json!(source);
        if source == "remote" {
            b["connectionId"] = json!(chosen(f, "File Connection"));
            b["path"] = json!(val(f, "Remote Folder").trim());
        } else {
            b["environmentId"] = json!(chosen(f, "Server"));
            b["path"] = json!(match source.as_str() {
                "volume" => String::new(),
                "mount" => chosen(f, "Disk Or Mount"),
                _ => val(f, "Folder").trim().to_string(),
            });
            b["volume"] = json!(if source == "volume" { chosen(f, "Volume") } else { String::new() });
        }
    }
    *body = b;
}

// ---- Grant Access ----------------------------------------------------------------------

fn open_grant(app: &crate::App, v: &Value, g: Option<&Value>) {
    let is_manager = admin(app) || s(v, "level") != "manage";
    let mut f = grant_form(v, g, is_manager);
    if g.is_none() && app.client().is_none() {
        let d = demo_data();
        f.data["principals"] = first(&d, &[format!("/file-shares/{}/principals?q=", s(v, "id")), "/file-shares/f1/principals?q=".into()]);
        f.data["principalsFor"] = json!("");
        adjust_grant(&mut f);
    }
    app.open_form(f);
    if g.is_none() {
        grant_watch(app);
    }
}

fn principal_label(p: &Value) -> (String, String) {
    let name = s(p, "name").into_owned();
    let label = if s(p, "kind") == "share" { format!("{name} · Share User") } else { name.clone() };
    let note = match &*s(p, "principal") {
        "user" => s(p, "detail").into_owned(),
        "group" => {
            let d = s(p, "detail");
            if d.is_empty() {
                "WeManageIt group".into()
            } else {
                format!("WeManageIt group · {d}")
            }
        }
        _ => format!("Directory group from {name} ({})", s(p, "detail")),
    };
    (label, note)
}

/// Grant Access, or a grant's Edit: the web's GrantDialog.
fn grant_form(v: &Value, g: Option<&Value>, is_manager: bool) -> Form {
    let mut fields = vec![];
    if let Some(g) = g {
        let who = format!("{} · {}", s(g, "name"), s(g, "detail"));
        fields.push(F::line("", &[("Who", 4), (who.as_str(), 0)]));
    } else {
        fields.push(F::text("", "Who").hint("Users, Share Users, WeManageIt groups, or a directory group from an SSO or LDAP provider"));
        let mut picker = F::new("", "People and groups", FK::Radio(vec![]));
        picker.item = 25;
        picker.placeholder = "Nobody matches.".into();
        picker.chosen = usize::MAX;
        fields.push(picker);
        let mut dg = F::text("", "Directory Group");
        dg.hidden = true;
        fields.push(dg);
    }
    let writable = v["writable"].as_bool() != Some(false);
    let mut level = F::new("", "Level", FK::Radio(LEVELS.iter().map(|(a, b, _)| (a.to_string(), b.to_string())).collect()));
    level.item = 24;
    // Three to a line, as the web dialog fits them.
    level.rows = 3;
    level.notes = LEVELS.iter().map(|l| l.2.to_string()).collect();
    level.offs = LEVELS.iter().map(|(id, _, _)| !((*id == "read" || writable) && (*id != "manage" || is_manager))).collect();
    level.choose(&g.map(|g| s(g, "level").into_owned()).unwrap_or_else(|| "read".into()));
    fields.push(level);
    if !writable {
        fields.push(callout("", &format!("Only Read can be granted now: {}.", s(v, "writesUnavailable")), 0));
    }
    let expires = g.map(|g| s(g, "expiresAt").chars().take(10).collect::<String>()).unwrap_or_default();
    fields.push(
        F::text("", "Expires")
            .value(&expires)
            .placeholder("yyyy-mm-dd")
            .half()
            .hint("Empty for never.")
            .valid(|t| t.is_empty() || t.parse::<jiff::civil::Date>().is_ok(), "Enter a day such as 2026-12-31."),
    );
    let addr = F::text("", "Allowed Addresses")
        .value(&g.map(|g| strs(&g["allowCidrs"]).join(", ")).unwrap_or_default())
        .half()
        .hint("Comma-separated addresses or networks; empty allows any");
    fields.push(addr);
    let mut legend = F::new("", "Allowed Protocols", FK::Note);
    legend.item = 6;
    legend.frame = 1;
    fields.push(legend);
    let allowed: Vec<(String, String)> =
        PROTOCOLS.iter().filter(|(p, _)| strs(&v["protocols"]).iter().any(|a| a == p)).map(|(a, b)| (a.to_string(), b.to_string())).collect();
    let have = g.map(|g| strs(&g["protocols"])).unwrap_or_default();
    let mut protos = F::new("", "Allowed Protocols choice", FK::Checks(allowed.clone()));
    protos.picked = allowed.iter().map(|(p, _)| have.iter().any(|h| h == p)).collect();
    protos.across = true;
    // Unlabelled under its legend: no item draws a label.
    protos.item = 27;
    protos.frame = 2;
    fields.push(protos);
    let mut none = F::new("", "", FK::Note);
    none.item = 6;
    none.hint = "None chosen: every protocol the share allows.".into();
    none.frame = 3;
    fields.push(none);
    fields.push(F::text("", "Note").value(&g.map(|g| s(g, "note").into_owned()).unwrap_or_default()));
    let sid = enc(&s(v, "id"));
    let (method, path) = match g {
        Some(g) => ("PUT", format!("/api/file-shares/{sid}/grants/{}", enc(&s(g, "id")))),
        None => ("POST", format!("/api/file-shares/{sid}/grants")),
    };
    let mut f = Form::new("sh-grant", if g.is_some() { "Edit Access" } else { "Grant Access" }, method, path, fields);
    f.medium = true;
    f.submit = if g.is_some() { "Save Changes" } else { "Grant Access" }.into();
    f.aside = "Recorded as".into();
    f.aside_code = if g.is_some() { "fileshare.grant.update" } else { "fileshare.grant.create" }.into();
    f.record = g.cloned().unwrap_or(Value::Null);
    f.data = json!({ "principals": null, "principalsFor": null, "who": null });
    f.adjust = adjust_grant;
    f.ready = |f| grant_problem(f).is_empty();
    f.shape = |f, body| {
        let picked = field(f, "Allowed Protocols choice")
            .map(|x| {
                if let FK::Checks(o) = &x.kind {
                    o.iter().zip(&x.picked).filter(|(_, p)| **p).map(|((a, _), _)| json!(a)).collect::<Vec<_>>()
                } else {
                    vec![]
                }
            })
            .unwrap_or_default();
        let expires = val(f, "Expires");
        let at = if expires.trim().is_empty() { Value::Null } else { json!(end_of_day(expires.trim())) };
        let mut b = json!({
            "level": chosen(f, "Level"),
            "expiresAt": at,
            "allowCidrs": split_list(&val(f, "Allowed Addresses")),
            "protocols": picked,
            "note": val(f, "Note"),
        });
        if f.record.is_null() {
            let who = &f.data["who"];
            let kind = s(who, "principal").into_owned();
            let id = s(who, "id").into_owned();
            b["principal"] = json!(kind);
            b["userId"] = json!(if kind == "user" { id.clone() } else { String::new() });
            b["groupId"] = json!(if kind == "group" { id.clone() } else { String::new() });
            b["providerId"] = json!(if kind == "directory-group" { id } else { String::new() });
            b["directoryGroup"] = json!(if kind == "directory-group" { val(f, "Directory Group").trim().to_string() } else { String::new() });
        }
        *body = b;
    };
    f.saved = Some(again);
    f.watch = Some(grant_watch);
    adjust_grant(&mut f);
    f
}

fn grant_problem(f: &Form) -> String {
    let bad = address_problem(&val(f, "Allowed Addresses"));
    if !bad.is_empty() {
        return bad;
    }
    if f.record.is_null() {
        if !f.data["who"].is_object() {
            return "Choose who gets access.".into();
        }
        if s(&f.data["who"], "principal") == "directory-group" && val(f, "Directory Group").trim().is_empty() {
            return "Enter the directory group’s name.".into();
        }
    }
    String::new()
}

/// The picker: the people and groups that match what is typed; choosing
/// one puts its name in the box and hides the list.
fn adjust_grant(f: &mut Form) {
    if !f.record.is_null() {
        return;
    }
    let found = arr(&f.data["principals"]);
    let typed = val(f, "Who");
    // Choosing from the list: the chosen one becomes who.
    if let Some(p) = field(f, "People and groups") {
        if p.chosen < found.len() && !p.hidden {
            let who = found[p.chosen].clone();
            f.data["who"] = who.clone();
            f.data["whoName"] = json!(s(&who, "name"));
        }
    }
    // Typing again after choosing clears the choice, as the web's.
    if f.data["who"].is_object() && typed != s(&f.data, "whoName") {
        f.data["who"] = Value::Null;
    }
    let who = f.data["who"].clone();
    let chosen_name = s(&who, "name").into_owned();
    for x in f.fields.iter_mut() {
        match x.label.as_str() {
            "Who" if who.is_object() => x.value = chosen_name.clone(),
            "People and groups" => {
                x.hidden = who.is_object();
                let labels: Vec<(String, String)> = found.iter().map(|p| (s(p, "id").into_owned(), principal_label(p).0)).collect();
                x.notes = found.iter().map(|p| principal_label(p).1).collect();
                x.kind = FK::Radio(labels);
                x.chosen = usize::MAX;
                x.placeholder = if f.data["principals"].is_array() { "Nobody matches.".into() } else { "Loading…".into() };
            }
            "Directory Group" => {
                x.hidden = s(&who, "principal") != "directory-group";
                x.hint = format!("The group’s name as {chosen_name} reports it at sign-in.");
            }
            _ => {}
        }
    }
}

/// Reads the people and groups matching what is typed.
fn grant_watch(app: &crate::App) {
    let (q, sid) = {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        if !f.record.is_null() || f.fields.iter().all(|x| x.label != "Who") {
            return;
        }
        let q = if f.data["who"].is_object() { return } else { val(f, "Who") };
        if f.data["principalsFor"].as_str() == Some(q.as_str()) {
            return;
        }
        f.data["principalsFor"] = json!(q);
        let sid = f.path.trim_start_matches("/api/file-shares/").trim_end_matches("/grants").to_string();
        (q, sid)
    };
    let Some(client) = app.client() else {
        // The demo filters the one list it has.
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        let d = demo_data();
        let all = first(&d, &[format!("/file-shares/{sid}/principals?q="), "/file-shares/f1/principals?q=".into()]);
        let ql = q.to_lowercase();
        f.data["principals"] = json!(arr(&all)
            .into_iter()
            .filter(|p| ql.is_empty() || format!("{} {}", s(p, "name"), s(p, "detail")).to_lowercase().contains(&ql))
            .collect::<Vec<_>>());
        (f.adjust)(f);
        drop(slot);
        return app.form_paint(true);
    };
    let path = format!("/api/file-shares/{sid}/principals?q={}", enc(&q));
    app.rt.spawn(async move {
        let r = client.call("GET", &path, &[], None).await;
        crate::on_ui(move |app, _| {
            {
                let mut slot = app.form.borrow_mut();
                let Some(f) = slot.as_mut() else { return };
                if f.data["principalsFor"].as_str() != Some(q.as_str()) {
                    return;
                }
                match r {
                    Ok(v) => f.data["principals"] = if v.is_array() { v } else { json!([]) },
                    Err(e) => f.error = crate::pages::explain(&e),
                }
                (f.adjust)(f);
            }
            app.form_paint(true);
        });
    });
}

fn revoke_grant_form(v: &Value, g: &Value) -> Form {
    let mut words = F::new("", "", FK::Note);
    words.item = 6;
    words.hint = format!("{} loses {} access to {} at once, on every protocol.", s(g, "name"), level_label(&s(g, "level")), s(v, "name"));
    let mut f = Form::new("sh-revoke", "Revoke Access", "DELETE", format!("/api/file-shares/{}/grants/{}", enc(&s(v, "id")), enc(&s(g, "id"))), vec![words]);
    f.submit = "Revoke".into();
    f.danger = true;
    f.saved = Some(again);
    f
}

fn archive_form(v: &Value) -> Form {
    let mut words = F::new("", "", FK::Note);
    words.item = 6;
    words.hint = format!(
        "Archiving stops every kind of access to {} at once and revokes its links. Grants are kept for a restore, and no file is touched.",
        s(v, "name")
    );
    let mut f = Form::new("sh-archive", "Archive Share", "POST", format!("/api/file-shares/{}/archive", enc(&s(v, "id"))), vec![words]);
    f.submit = "Archive".into();
    f.danger = true;
    f.saved = Some(again);
    f
}

// ---- Links -----------------------------------------------------------------------------

/// The end of a chosen day, local time, as RFC 3339 (the web's
/// new Date(day + "T23:59:59").toISOString()).
fn end_of_day(day: &str) -> String {
    format!("{day}T23:59:59")
        .parse::<jiff::civil::DateTime>()
        .ok()
        .and_then(|d| d.to_zoned(crate::datetime::zone()).ok())
        .map(|z| z.timestamp().to_string())
        .unwrap_or_else(|| day.to_string())
}

fn day_after(days: i64) -> String {
    let ts = jiff::Timestamp::from_second(super::now() + days * 86400).unwrap_or(jiff::Timestamp::UNIX_EPOCH);
    ts.to_zoned(crate::datetime::zone()).strftime("%Y-%m-%d").to_string()
}

/// New Link: the web's NewLinkDialog. The address is shown once.
fn link_form(v: &Value) -> Form {
    let writable = v["writable"].as_bool() != Some(false);
    let mut kind = F::new("", "Kind", FK::Radio(vec![("files".into(), "Files".into()), ("dropbox".into(), "Drop Box".into())]));
    kind.item = 24;
    kind.rows = 2;
    kind.notes = vec!["A page listing a folder, or one file, to download".into(), "Upload only; visitors never see other files".into()];
    kind.offs = vec![false, !writable];
    let mut fields = vec![kind];
    if !writable {
        fields.push(callout("", &format!("Only download links can be made now: {}.", s(v, "writesUnavailable")), 0));
    }
    fields.extend([
        F::text("", "Folder Or File").value("/").half().hint("A path in the share; / is the whole share."),
        F::text("", "Label").half().hint("Empty: the folder’s or file’s name."),
        F::text("", "Expires").value(&day_after(7)).placeholder("yyyy-mm-dd").half().hint("Required · at most 365 days"),
        F::text("", "Download Limit").half().hint("Empty for no limit."),
        F::new("", "Password", FK::Secret).half().hint("Optional · 8 to 72 characters"),
        F::text("", "Upload Size Limit").placeholder("2 GB").half().hint("Per file · empty for none."),
        F::text("", "Message").hint("Shown to visitors on the link’s page."),
    ]);
    let mut up = F::new("", "Allow Upload", FK::Check).hint("Visitors may add files to this folder. Existing files are never replaced.");
    up.disabled = !writable;
    fields.push(up);
    let mut notify = F::new("", "Notify Me", FK::Check);
    notify.on = true;
    fields.push(notify);
    let mut f = Form::new("sh-link", "New Link", "POST", format!("/api/file-shares/{}/links", enc(&s(v, "id"))), fields);
    f.medium = true;
    f.submit = "Create Link".into();
    f.aside = "Recorded as".into();
    f.aside_code = "fileshare.link.create".into();
    f.adjust = |f| {
        let dropbox = chosen(f, "Kind") == "dropbox";
        let uploads = dropbox || on(f, "Allow Upload");
        for x in f.fields.iter_mut() {
            match x.label.as_str() {
                "Folder Or File" | "Folder" => x.label = if dropbox { "Folder" } else { "Folder Or File" }.into(),
                "Download Limit" => x.hidden = dropbox,
                "Allow Upload" => x.hidden = dropbox,
                "Upload Size Limit" => x.hidden = !uploads,
                "Notify Me" => {
                    x.hint = if dropbox { "When someone uploads" } else { "When someone uploads or the download limit is reached" }.into();
                }
                _ => {}
            }
        }
        // The odd field ends its row, as the web's grid.
        let shown: Vec<usize> = f.fields.iter().enumerate().filter(|(_, x)| x.half && !x.hidden).map(|(i, _)| i).collect();
        for (n, i) in shown.iter().enumerate() {
            f.fields[*i].ends_row = n == shown.len() - 1 && shown.len() % 2 == 1;
        }
    };
    f.ready = |f| link_problem(f).is_empty();
    f.shape = |f, body| {
        let dropbox = chosen(f, "Kind") == "dropbox";
        let uploads = dropbox || on(f, "Allow Upload");
        let path = if dropbox { val(f, "Folder") } else { val(f, "Folder Or File") };
        let max = val(f, "Download Limit");
        *body = json!({
            "kind": if dropbox { "dropbox" } else { "files" },
            "path": path.trim(),
            "allowUpload": !dropbox && on(f, "Allow Upload"),
            "password": val(f, "Password"),
            "expiresAt": end_of_day(val(f, "Expires").trim()),
            "maxDownloads": if !dropbox && !max.trim().is_empty() { json!(max.trim().parse::<i64>().unwrap_or(0)) } else { Value::Null },
            "maxUploadBytes": if uploads { json!(parse_size(&val(f, "Upload Size Limit")).ok().flatten()) } else { Value::Null },
            "notify": on(f, "Notify Me"),
            "label": val(f, "Label").trim(),
            "message": val(f, "Message").trim(),
        });
    };
    // The address comes back once: shown, never kept.
    f.reveal = Some(crate::forms::Reveal {
        pointer: "/url",
        title: "Link Created",
        note: "Shown once. Copy it now and pass it on: WeManageIt keeps only a hash, so this address will not be shown again.",
    });
    f.saved = Some(again);
    (f.adjust)(&mut f);
    f
}

fn link_problem(f: &Form) -> String {
    let dropbox = chosen(f, "Kind") == "dropbox";
    let path = if dropbox { val(f, "Folder") } else { val(f, "Folder Or File") };
    let expires = val(f, "Expires");
    let password = val(f, "Password");
    let max = val(f, "Download Limit");
    if !path.trim().starts_with('/') {
        return "Enter the folder or file as a path in the share, such as /2026/10.".into();
    }
    if expires.trim().is_empty() {
        return "Choose when the link expires.".into();
    }
    if expires.trim().parse::<jiff::civil::Date>().is_err() || expires.trim() <= day_after(0).as_str() && expires.trim() < day_after(1).as_str() {
        return "The expiry must be in the future.".into();
    }
    if expires.trim() > day_after(365).as_str() {
        return "A link can last at most 365 days.".into();
    }
    if !password.is_empty() && !(8..=72).contains(&password.len()) {
        return "A link password is 8 to 72 characters.".into();
    }
    if !dropbox && !max.trim().is_empty() && max.trim().parse::<i64>().map_or(true, |n| !(1..=1_000_000).contains(&n)) {
        return "The download limit is a whole number from 1 to 1,000,000.".into();
    }
    if (dropbox || on(f, "Allow Upload")) && parse_size(&val(f, "Upload Size Limit")).is_err() {
        return "Write the upload size limit as a number with a unit, such as 2 GB.".into();
    }
    String::new()
}

fn revoke_link_form(v: &Value, l: &Value) -> Form {
    let mut words = F::new("", "", FK::Note);
    words.item = 6;
    words.hint = format!("“{}” stops working at once for everyone who has it. This cannot be undone; make a new link to share again.", s(l, "label"));
    let mut f =
        Form::new("sh-revoke-link", "Revoke Link", "POST", format!("/api/file-shares/{}/links/{}/revoke", enc(&s(v, "id")), enc(&s(l, "id"))), vec![words]);
    f.submit = "Revoke".into();
    f.danger = true;
    f.saved = Some(again);
    f
}

// ---- The demo's dialogs ----------------------------------------------------------------

pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    let d = demo_data();
    let share = |sid: &str| {
        let all = first(&d, &["/file-shares?state=all&q=".into(), "/file-shares?state=active&q=".into(), "/file-shares".into()]);
        d[format!("/file-shares/{sid}").as_str()]
            .clone()
            .as_object()
            .map(|_| d[format!("/file-shares/{sid}").as_str()].clone())
            .or_else(|| arr(&all).into_iter().find(|v| s(v, "id") == sid))
    };
    let source = |which: &str| {
        let mut f = share_form(None, &x, true);
        let mut all = json!({});
        for sv in servers(&x) {
            let sid = s(&sv, "id").into_owned();
            all[&sid] = first(&d, &[format!("/file-shares/sources?environment={sid}")]);
        }
        f.data["sources"] = all;
        if let Some(src) = f.fields.iter_mut().find(|x| x.label == "Source choice") {
            src.choose(which);
        }
        adjust_share(&mut f);
        f
    };
    match id {
        "new" => Some(source("folder")),
        "new-mount" => Some(source("mount")),
        "new-volume" => Some(source("volume")),
        "new-remote" => Some(source("remote")),
        "edit" => share("f1").map(|v| share_form(Some(&v), &x, true)),
        "grant" => share("f1").map(|v| {
            let mut f = grant_form(&v, None, true);
            f.data["principals"] = first(&d, &["/file-shares/f1/principals?q=".into()]);
            f.data["principalsFor"] = json!("");
            adjust_grant(&mut f);
            f
        }),
        "grant-edit" => share("f1").and_then(|v| arr(&d["/file-shares/f1/grants"]).first().map(|g| grant_form(&v, Some(g), true))),
        "link" => share("f1").map(|v| link_form(&v)),
        "archive" => share("f1").map(|v| archive_form(&v)),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static SHARES: Spec = Spec {
    slug: "shares",
    crumb: "File Sharing › Shares",
    title: "Shares",
    description: "Folders, disks and Docker volumes on your servers, shared with the people you choose.",
    tab_names: &[],
    // The tab's list goes unused: the page reads its own (extra).
    tabs: &[Tab {
        path: "/api/file-shares",
        query: &[("state", "active")],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Share", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No shares.",
        body: None,
        chart: None,
        demo: || json!([[]]),
    }],
    web: "/#Shares",
    live: "api:/file-shares",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn sizes_read_and_write_as_the_web() {
        assert_eq!(parse_size("500 GB"), Ok(Some(500_000_000_000)));
        assert_eq!(parse_size("20GiB"), Ok(Some(20 * 1024 * 1024 * 1024)));
        assert_eq!(parse_size(""), Ok(None));
        assert!(parse_size("lots").is_err());
        assert_eq!(size_text(Some(2_000_000_000_000)), "2 TB");
        assert_eq!(size_text(Some(1_500_000_000)), "1.5 GB");
        assert_eq!(size_text(None), "");
    }

    #[test]
    fn slugs_and_addresses() {
        assert_eq!(slug_of("Site Backups 2026!"), "site-backups-2026");
        assert!(valid_slug("media"));
        assert!(!valid_slug("Media"));
        assert!(!valid_slug("media-"));
        assert_eq!(address_problem("10.0.0.0/8, 192.168.1.4"), "");
        assert_eq!(address_problem("10.0.0.0/40"), "10.0.0.0/40 has a prefix length above 32");
        assert_eq!(address_problem("nas"), "nas is not an address or network (such as 10.0.0.0/8)");
    }

    #[test]
    fn an_empty_list_names_its_state() {
        assert_eq!(empty_title(0, false), "No Active Shares");
        assert_eq!(empty_title(1, false), "No Archived Shares");
        assert_eq!(empty_title(2, false), "No Shares Yet");
        assert_eq!(empty_title(0, true), "No Share Matches");
    }

    #[test]
    fn states_and_outcomes() {
        assert_eq!(share_state(&json!({"state": "archived"})).0, "Archived");
        assert_eq!(share_state(&json!({"state": "active", "mountChanged": true})).0, "Mount Changed");
        assert_eq!(share_state(&json!({"state": "active", "source": "folder", "hostManagement": true, "quotaBytes": 100, "usedBytes": 95})).0, "Quota 95%");
        assert_eq!(outcome("refused: level is Read"), ("Refused · level is Read".to_string(), 3));
        assert_eq!(outcome("success").0, "Done");
        assert_eq!(link_use(&json!({"kind": "files", "downloads": 3, "maxDownloads": 10, "uploads": 0})), "3 of 10");
        assert_eq!(protocol_list(&[json!("web"), json!("webdav")]), "Web, WebDAV");
    }
}
