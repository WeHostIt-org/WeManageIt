//! Protocols (File Sharing, administrators), as the web's page: SFTP and
//! SCP, WebDAV and FTPS as Core serves them, the SMB and NFS LAN
//! connectors, anonymous access limits and the File Share page. Every
//! panel's form is native: the listen addresses and limits, the switches
//! (turning one on asks for step-up through the client), Rotate Host Key
//! (confirmed first), Verify, Copy of the host keys, and Add Connector and
//! a connector's Edit. File Share Page opens the page in the browser.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};
use slint::Model as _;

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::{check, input, muted};
use crate::kube::{act, row, sec, t, Cx};
use crate::{KLine, KRow, TableCell};

const DESCRIPTION: &str = "Every protocol is off until an administrator turns it on. Turning one on asks you to confirm it’s you.";

thread_local! {
    /// What is being changed in each panel's form, by panel (sftp, ftps,
    /// anon, page); a value that is absent is as saved.
    static DRAFT: RefCell<Value> = const { RefCell::new(Value::Null) };
    /// The last save's error, as the web's ErrorBox over the panels.
    static ERROR: RefCell<String> = const { RefCell::new(String::new()) };
    /// Core's own address, for WebDAV's.
    static ORIGIN: RefCell<String> = const { RefCell::new(String::new()) };
}

fn enc(x: &str) -> String {
    crate::search::encode(x)
}

fn set_error(e: &str) {
    ERROR.with(|x| *x.borrow_mut() = e.to_string());
}

// ---- Data ------------------------------------------------------------------------------

/// The protocols, the File Share page, the anonymous limits and the LAN
/// connectors, read together as the web's page.
pub async fn extra(client: &wemanageit::Client) -> Value {
    let mut x = json!({ "error": "" });
    for (k, p) in
        [("protocols", "/api/file-protocols"), ("page", "/api/file-page"), ("settings", "/api/file-sharing/settings"), ("connectors", "/api/file-connectors")]
    {
        match client.call("GET", p, &[], None).await {
            Ok(v) => x[k] = v,
            Err(e) => {
                if s(&x, "error").is_empty() {
                    x["error"] = json!(crate::pages::explain(&e));
                }
            }
        }
    }
    x
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    json!({
        "error": "",
        "protocols": d["/file-protocols"],
        "page": d["/file-page"],
        "settings": d["/file-sharing/settings"],
        "connectors": d["/file-connectors"],
    })
}

/// The demo shows the page as saved.
pub fn demo_view(_which: &str) {
    DRAFT.with(|d| *d.borrow_mut() = Value::Null);
    set_error("");
}

fn page(app: &crate::App) -> Option<Value> {
    page_data(app).map(|(_, x)| x)
}

fn proto<'a>(x: &'a Value, p: &str) -> Option<&'a Value> {
    x["protocols"].as_array()?.iter().find(|v| s(v, "protocol") == p)
}

/// WebDAV and FTPS show only where this Core serves them.
fn served<'a>(x: &'a Value, p: &str) -> Option<&'a Value> {
    proto(x, p).filter(|v| v["available"].as_bool() == Some(true))
}

fn yes(v: &Value, k: &str) -> bool {
    v[k].as_bool() == Some(true)
}

fn num_text(v: &Value) -> String {
    match v {
        Value::Number(n) => n.to_string(),
        Value::String(x) => x.clone(),
        _ => String::new(),
    }
}

/// The web's Number(text) for a body: a whole number, a fraction, or null.
fn number(x: &str) -> Value {
    match x.trim().parse::<f64>() {
        Ok(n) if n.fract() == 0.0 && n.abs() < 9e15 => json!(n as i64),
        Ok(n) if n.is_finite() => json!(n),
        _ => Value::Null,
    }
}

fn strs(v: &Value) -> Vec<String> {
    arr(v).iter().filter_map(Value::as_str).map(str::to_string).collect()
}

// ---- The drafts ------------------------------------------------------------------------

fn draft_text(panel: &str, key: &str, saved: &str) -> String {
    DRAFT.with(|d| d.borrow()[panel][key].as_str().map(str::to_string)).unwrap_or_else(|| saved.to_string())
}

fn draft_on(panel: &str, key: &str, saved: bool) -> bool {
    DRAFT.with(|d| d.borrow()[panel][key].as_bool()).unwrap_or(saved)
}

fn set_draft(panel: &str, key: &str, v: Value) {
    DRAFT.with(|d| d.borrow_mut()[panel][key] = v);
}

fn clear_draft(panel: &str) {
    DRAFT.with(|d| {
        if let Some(o) = d.borrow_mut().as_object_mut() {
            o.remove(panel);
        }
    });
}

#[derive(Clone, PartialEq)]
struct Sftp {
    listen: String,
    idle: String,
    total: String,
    per: String,
    scp: bool,
    rsa: bool,
}

impl Sftp {
    fn saved(p: &Value) -> Sftp {
        let o = &p["options"];
        let listen = s(p, "listen");
        Sftp {
            listen: if listen.is_empty() { ":2222".into() } else { listen.into_owned() },
            idle: num_text(&o["idleMinutes"]),
            total: num_text(&o["maxConnections"]),
            per: num_text(&o["maxPerAddress"]),
            scp: yes(o, "scp"),
            rsa: yes(o, "rsaKey"),
        }
    }
    fn now(p: &Value) -> Sftp {
        let v = Sftp::saved(p);
        Sftp {
            listen: draft_text("sftp", "listen", &v.listen),
            idle: draft_text("sftp", "idle", &v.idle),
            total: draft_text("sftp", "total", &v.total),
            per: draft_text("sftp", "per", &v.per),
            scp: draft_on("sftp", "scp", v.scp),
            rsa: draft_on("sftp", "rsa", v.rsa),
        }
    }
    fn problem(&self) -> String {
        let at_least_one = |x: &str| x.trim().parse::<f64>().is_ok_and(|n| n >= 1.0);
        let bad = listen_problem(&self.listen);
        if !bad.is_empty() {
            bad
        } else if !(at_least_one(&self.total) && at_least_one(&self.per) && at_least_one(&self.idle)) {
            "Connections and idle minutes must be at least 1".into()
        } else {
            String::new()
        }
    }
}

#[derive(Clone, PartialEq)]
struct Ftps {
    listen: String,
    implicit: String,
    range: String,
    host: String,
    plain: bool,
}

impl Ftps {
    fn saved(p: &Value) -> Ftps {
        let o = &p["options"];
        let listen = s(p, "listen");
        Ftps {
            listen: if listen.is_empty() { ":2121".into() } else { listen.into_owned() },
            implicit: s(o, "implicitListen").into_owned(),
            range: passive_range(o["passiveStart"].as_i64(), o["passiveEnd"].as_i64()),
            host: s(o, "passiveHost").into_owned(),
            plain: yes(o, "allowPlain"),
        }
    }
    fn now(p: &Value) -> Ftps {
        let v = Ftps::saved(p);
        Ftps {
            listen: draft_text("ftps", "listen", &v.listen),
            implicit: draft_text("ftps", "implicit", &v.implicit),
            range: draft_text("ftps", "range", &v.range),
            host: draft_text("ftps", "host", &v.host),
            plain: draft_on("ftps", "plain", v.plain),
        }
    }
    fn problem(&self) -> String {
        let implicit = if self.implicit.trim().is_empty() { String::new() } else { listen_problem(&self.implicit) };
        [listen_problem(&self.listen), implicit, passive_ports(&self.range).2, ipv4_problem(&self.host)].into_iter().find(|p| !p.is_empty()).unwrap_or_default()
    }
}

#[derive(Clone, PartialEq)]
struct Anon {
    conn: String,
    share: String,
    sessions: String,
}

impl Anon {
    fn saved(v: &Value) -> Anon {
        Anon { conn: num_text(&v["anonConnMbps"]), share: num_text(&v["anonShareMbps"]), sessions: num_text(&v["anonSessions"]) }
    }
    fn now(v: &Value) -> Anon {
        let a = Anon::saved(v);
        Anon { conn: draft_text("anon", "conn", &a.conn), share: draft_text("anon", "share", &a.share), sessions: draft_text("anon", "sessions", &a.sessions) }
    }
    fn problem(&self) -> String {
        [limit_problem(&self.conn, 100000), limit_problem(&self.share, 100000), limit_problem(&self.sessions, 10000)]
            .into_iter()
            .find(|p| !p.is_empty())
            .unwrap_or_default()
    }
}

#[derive(Clone, PartialEq)]
struct PageForm {
    title: String,
    help: String,
    host: String,
}

impl PageForm {
    fn saved(v: &Value) -> PageForm {
        PageForm { title: s(v, "title").into_owned(), help: s(v, "helpText").into_owned(), host: s(v, "hostname").into_owned() }
    }
    fn now(v: &Value) -> PageForm {
        let p = PageForm::saved(v);
        PageForm { title: draft_text("page", "title", &p.title), help: draft_text("page", "help", &p.help), host: draft_text("page", "host", &p.host) }
    }
}

// ---- Words, as the web's model.ts ------------------------------------------------------

/// "Dec 4, 2026", the web's day(); empty for none.
fn day(at: &str) -> String {
    if at.is_empty() {
        return String::new();
    }
    super::schedules::local(at, "%b %-d, %Y")
}

/// The web's listenerText: a tone (1 good, 2 warn, 3 bad, 0 neutral) and words.
fn listener_text(p: &Value) -> (i32, String) {
    let st = &p["state"];
    if !yes(p, "enabled") {
        return (0, "Off".to_string());
    }
    let err = s(st, "error");
    if !err.is_empty() {
        return (3, err.into_owned());
    }
    if !yes(st, "listening") {
        return (2, "Starting…".into());
    }
    let n = st["sessions"].as_i64().unwrap_or(0);
    let sessions = format!("{n} Session{}", if n == 1 { "" } else { "s" });
    let address = s(st, "address");
    let port = match address.rfind(':') {
        Some(i) => format!(":{}", &address[i + 1..]),
        None => address.into_owned(),
    };
    if s(st, "role") == "standby" {
        return (1, format!("Listening On {port} · Forwarding To The Active Core"));
    }
    (1, format!("Listening On {port} · {sessions}"))
}

/// The web's listenProblem: host:port or :port, as the server checks it.
fn listen_problem(x: &str) -> String {
    let say = "Use host:port or :port, such as :2222";
    let x = x.trim();
    let Some(i) = x.rfind(':') else { return say.into() };
    let (host, port) = (&x[..i], &x[i + 1..]);
    let bracketed = host.len() > 2
        && host.starts_with('[')
        && host.ends_with(']')
        && host[1..host.len() - 1].chars().all(|c| c.is_ascii_hexdigit() || c == ':' || c == '.');
    let plain = host.chars().all(|c| c.is_ascii_digit() || c == '.');
    if !(bracketed || plain) || port.is_empty() || !port.bytes().all(|b| b.is_ascii_digit()) {
        return say.into();
    }
    if !port.parse::<u64>().is_ok_and(|n| (1..=65535).contains(&n)) {
        return "The port must be from 1 to 65535".into();
    }
    String::new()
}

fn ftps_text(p: &Value) -> (i32, String) {
    if yes(p, "enabled") && s(&p["state"], "role") == "standby" {
        return (0, "Served By The Active Core".to_string());
    }
    listener_text(p)
}

/// The web's passivePorts: (start, end, problem).
fn passive_ports(x: &str) -> (i64, i64, String) {
    let bad = (0, 0, "Use a range, such as 50000–50099".to_string());
    let Some((a, b)) = x.trim().split_once(['-', '–']) else { return bad };
    let (a, b) = (a.trim(), b.trim());
    let digits = |x: &str| !x.is_empty() && x.bytes().all(|c| c.is_ascii_digit());
    if !digits(a) || !digits(b) {
        return bad;
    }
    let start = a.parse::<i64>().unwrap_or(i64::MAX);
    let end = b.parse::<i64>().unwrap_or(i64::MAX);
    let problem = if start < 1024 || end > 65535 {
        "Passive ports must be from 1024 to 65535"
    } else if start > end {
        "The first passive port must not be above the last"
    } else if end - start + 1 > 1000 {
        "Use at most 1000 passive ports"
    } else {
        ""
    };
    (start, end, problem.into())
}

fn passive_range(start: Option<i64>, end: Option<i64>) -> String {
    format!("{}–{}", start.unwrap_or(50000), end.unwrap_or(50099))
}

fn ipv4_problem(x: &str) -> String {
    let x = x.trim();
    if x.is_empty() {
        return String::new();
    }
    let parts: Vec<&str> = x.split('.').collect();
    if parts.len() != 4 || parts.iter().any(|p| !(1..=3).contains(&p.len()) || !p.bytes().all(|b| b.is_ascii_digit()) || p.parse::<u32>().unwrap_or(256) > 255)
    {
        return "The passive address must be an IPv4 address".into();
    }
    String::new()
}

fn webdav_text(p: &Value) -> (i32, String) {
    if !yes(p, "enabled") {
        return (0, "Off".into());
    }
    let err = s(&p["state"], "error");
    if !err.is_empty() {
        return (3, err.into_owned());
    }
    (1, "Serving /dav/ On Core’s HTTPS Address".into())
}

/// The web's pageHostText: the hostname's status line, None without one.
fn page_host_text(p: &Value) -> Option<(i32, String)> {
    match &*s(p, "state") {
        "pending" => Some((2, "Pending Verification".into())),
        "failed" => Some((3, "Verification Failed".into())),
        "verified" => {
            let c = &p["certificate"];
            let state = s(c, "state");
            let weak = state == "failed" || state == "unavailable";
            let words = if c.is_object() { format!(" · {}", certificate_text(c)) } else { String::new() };
            Some((if weak { 2 } else { 1 }, format!("Verified{words}")))
        }
        _ => None,
    }
}

fn certificate_text(c: &Value) -> String {
    let state = s(c, "state");
    let until = s(c, "notAfter");
    if !until.is_empty() && (state == "valid" || state == "internal") {
        return format!("certificate valid until {}", day(&until));
    }
    match &*state {
        "waiting" => "certificate pending".into(),
        "proxy" => "certificate from the proxy".into(),
        "unavailable" => "no certificate".into(),
        other => format!("certificate {other}"),
    }
}

fn same_site_problem(error: &str) -> bool {
    error.to_lowercase().contains("same site as core")
}

fn mbps_text(n: i64) -> String {
    if n > 0 {
        format!("{n} Mbit/s")
    } else {
        "No Limit".into()
    }
}

fn limit_problem(value: &str, max: i64) -> String {
    let ok = value.trim().parse::<f64>().is_ok_and(|n| n.fract() == 0.0 && n >= 0.0 && n <= max as f64);
    if ok {
        String::new()
    } else {
        format!("Enter a whole number from 0 (no limit) to {max}.")
    }
}

fn connector_protocol_label(p: &str) -> String {
    match p {
        "nfs" => "NFS v3".into(),
        "smb" => "SMB 3.1.1".into(),
        other => other.to_uppercase(),
    }
}

/// The web's connectorStateText: tone, words, the line under them and a
/// command after that line.
fn connector_state_text(c: &Value) -> (i32, String, String, String) {
    let detail = s(c, "stateDetail").trim().to_string();
    let out = |tone: i32, text: &str| (tone, text.to_string(), detail.clone(), String::new());
    match &*s(c, "state") {
        "listening" => out(1, "Listening"),
        "starting" => out(0, "Starting"),
        "off" => out(0, "Off"),
        "option-missing" => {
            let p = s(c, "protocol");
            (2, "Agent Option Missing".into(), "Reinstall with".into(), format!("--file-connector {}", if p.is_empty() { "nfs" } else { &*p }))
        }
        "agent-too-old" => (2, "Agent Too Old".into(), if detail.is_empty() { "Upgrade the agent".into() } else { detail.clone() }, String::new()),
        "port-in-use" => out(3, "Port In Use"),
        "offline" => out(2, "Offline"),
        _ => out(3, "Error"),
    }
}

/// A listen entry's address without its port.
fn listen_host(l: &str) -> String {
    let x = l.trim();
    if let Some(rest) = x.strip_prefix('[') {
        if let Some((inner, after)) = rest.split_once(']') {
            if after.is_empty() || after.strip_prefix(':').is_some_and(|p| !p.is_empty() && p.bytes().all(|b| b.is_ascii_digit())) {
                return inner.to_string();
            }
        }
    }
    if let Some((h, p)) = x.split_once(':') {
        if !h.is_empty() && h.chars().all(|c| c.is_ascii_digit() || c == '.') && !p.is_empty() && p.bytes().all(|b| b.is_ascii_digit()) {
            return h.to_string();
        }
    }
    x.to_string()
}

fn split_list(x: &str) -> Vec<String> {
    x.split(|c: char| c == ',' || c.is_whitespace()).map(str::trim).filter(|w| !w.is_empty()).map(str::to_string).collect()
}

fn cidr_list(x: &str) -> Vec<String> {
    let mut out: Vec<String> = vec![];
    for w in split_list(x) {
        if !out.contains(&w) {
            out.push(w);
        }
    }
    out
}

fn address_problem(list: &str) -> String {
    for raw in split_list(list) {
        let mut parts = raw.split('/');
        let addr = parts.next().unwrap_or_default();
        let bits = parts.next();
        let extra = parts.next();
        let octets: Vec<&str> = addr.split('.').collect();
        let v4 = octets.len() == 4 && octets.iter().all(|o| (1..=3).contains(&o.len()) && o.bytes().all(|b| b.is_ascii_digit()));
        let v6 = addr.contains(':') && addr.chars().all(|c| c.is_ascii_hexdigit() || c == ':' || c == '.');
        if extra.is_some() || (!v4 && !v6) {
            return format!("{raw} is not an address or network (such as 10.0.0.0/8)");
        }
        if v4 && octets.iter().any(|o| o.parse::<u32>().unwrap_or(0) > 255) {
            return format!("{raw} is not an IPv4 address");
        }
        if let Some(b) = bits {
            let max = if v4 { 32 } else { 128 };
            if b.is_empty() || !b.bytes().all(|c| c.is_ascii_digit()) || !b.parse::<u32>().is_ok_and(|n| n <= max) {
                return format!("{raw} has a prefix length above {max}");
            }
        }
    }
    String::new()
}

fn connector_option_text(info: &Value) -> String {
    if !info.is_object() {
        return "checking…".into();
    }
    let problem = s(info, "problem");
    if !problem.is_empty() {
        return problem.into_owned();
    }
    let list = strs(&info["protocols"]);
    format!("connector option: {}", if list.is_empty() { "none".to_string() } else { list.join(", ") })
}

fn elsewhere_lines(c: &Value) -> Vec<String> {
    arr(&c["shares"])
        .iter()
        .filter(|x| yes(x, "elsewhere"))
        .map(|x| {
            let on = s(x, "server");
            format!("{} lives on {}: its traffic passes through {}", s(x, "name"), if on.is_empty() { "Core" } else { &*on }, s(c, "server"))
        })
        .collect()
}

/// The web's connectorProblem: "" when the connector can be saved.
fn connector_problem(env: &str, listen: &[String], cidrs: &str, shares: &[String], identity: &str, enabled: bool) -> String {
    if env.is_empty() {
        return "Choose a server.".into();
    }
    if listen.is_empty() {
        return "Choose at least one address to listen on.".into();
    }
    if listen.len() > 8 {
        return "Choose at most 8 addresses to listen on.".into();
    }
    if cidr_list(cidrs).is_empty() {
        return "Clients Allowed is required: the private networks NFS clients connect from.".into();
    }
    let bad = address_problem(cidrs);
    if !bad.is_empty() {
        return bad;
    }
    if enabled && (shares.is_empty() || identity.is_empty()) {
        return "A connector that is turned on needs at least one share and an identity.".into();
    }
    String::new()
}

/// Core's own address, as the web's location.origin.
fn origin(host: &str) -> String {
    let host = host.trim_end_matches('/');
    if host.contains("://") {
        host.to_string()
    } else {
        format!("https://{host}")
    }
}

// ---- The panels ------------------------------------------------------------------------

/// A heading inside a panel's column, without the legend's rule.
fn heading(label: &str) -> KRow {
    KRow { cells: super::model(vec![t(label).tone(1)]), kind: 4, ..Default::default() }
}

/// The web's CopyRow: the words in a box that is read only, and Copy.
fn copy_row(text: &str) -> KRow {
    let mut r = input("", text, "", "");
    r.off = true;
    r.options = crate::kube::strings(&["Copy".to_string()]);
    r
}

/// A Status on a line of its own.
fn status_row(text: &str, tone: i32) -> KRow {
    KRow { cells: super::model(vec![t(text).tone(if tone == 0 { 4 } else { tone })]), kind: 27, ..Default::default() }
}

/// A sentence with its middle words bold.
fn sentence(a: &str, bold: &str, b: &str) -> KRow {
    KRow { cells: super::model(vec![t(a), t(bold), t(b)]), kind: 30, ..Default::default() }
}

/// A line of buttons; tone 1 draws one disabled.
fn buttons(list: &[(&str, bool)]) -> KRow {
    KRow { cells: super::model(list.iter().map(|(l, off)| t(*l).tone(if *off { 1 } else { 0 })).collect()), kind: 31, ..Default::default() }
}

fn push(rows: &mut Vec<KRow>, col: &mut Vec<i32>, r: KRow) {
    rows.push(r);
    col.push(rows.len() as i32 - 1);
}

/// The web's panel of a form grid beside a column of its own, in three
/// columns: each left line's two rows, then the right column's row.
fn grid3(rows: &mut Vec<KRow>, left: &[(i32, i32)], right: &[i32]) -> Vec<f32> {
    let mut w = vec![];
    let mut filler = -1;
    let mut empty = |rows: &mut Vec<KRow>| {
        if filler < 0 {
            rows.push(muted(""));
            filler = rows.len() as i32 - 1;
        }
        filler
    };
    for i in 0..left.len().max(right.len()) {
        let c = right.get(i).copied().unwrap_or(-1);
        let (mut a, mut b) = left.get(i).copied().unwrap_or((-1, -1));
        // A line packs its rows to the left: empty cells before the right
        // column hold its place.
        if a < 0 {
            a = empty(rows);
        }
        if b < 0 && c >= 0 {
            b = empty(rows);
        }
        w.extend([a as f32, b as f32, c as f32]);
    }
    w
}

/// The panel's state in its heading, as the web's Status, and its switch.
fn head_state(k: &mut crate::KSec, (tone, text): (i32, String), id: &str, on: bool, off: bool) {
    k.meta = text.into();
    k.note_tone = if tone == 0 { 9 } else { tone };
    // The web's switch: a box labelled Turned On, so the state beside it is
    // not said twice (Off, Off).
    let mut sw = act(id, "Turned On", false);
    sw.trail = "check".into();
    sw.chosen = i32::from(on);
    sw.off = off;
    k.actions = super::model(vec![sw]);
}

fn save_button(k: &mut crate::KSec, id: &str, problem: &str) {
    let mut b = act(id, "Save", true);
    b.off = !problem.is_empty();
    k.buttons = super::model(vec![b]);
}

/// A host key as the web's: the whole key in monospace, wrapped at the
/// column's width, with Copy beside it (cell-button, column 1).
fn key_row(text: &str) -> KRow {
    let mut copy = t("");
    copy.button = "Copy".into();
    KRow { cells: super::model(vec![t(text).mono(), copy]), kind: 29, ..Default::default() }
}

fn key_rows(rows: &mut Vec<KRow>, col: &mut Vec<i32>, k: &Value) {
    push(rows, col, key_row(&format!("{} {}", s(k, "algorithm"), s(k, "fingerprint"))));
    push(rows, col, key_row(&s(k, "knownHosts")));
}

fn sftp_sec(p: &Value) -> crate::KSec {
    let now = Sftp::now(p);
    let changed = now != Sftp::saved(p);
    let problem = now.problem();
    let mut rows = vec![
        input("Listen Address", &now.listen, "", "Port 2222 keeps clear of the server’s own SSH"),
        input("Idle Timeout (Minutes)", &now.idle, "", ""),
        input("Max Connections", &now.total, "", ""),
        input("Per Address", &now.per, "", ""),
        heading("Host Key"),
        check("Allow SCP", "The legacy protocol for scp -O. OpenSSH 9 and later use SFTP for scp anyway.", now.scp),
        check("Offer An RSA Host Key", "For clients too old for Ed25519", now.rsa),
    ];
    let mut right = vec![4];
    let key = &p["hostKey"];
    let old = &p["oldHostKey"];
    if !key.is_object() {
        push(&mut rows, &mut right, muted("WeManageIt makes an Ed25519 host key when SFTP is first turned on. It is the same on every Core."));
    } else if old.is_object() {
        // The heading carries these words under it, so the first key
        // follows them rather than waiting for the grid's next line.
        rows[4] =
            KRow { cells: super::model(vec![t("Host Key").tone(1).sub(format!("Answering until {}:", day(&s(old, "until"))))]), kind: 4, ..Default::default() };
        key_rows(&mut rows, &mut right, old);
        push(&mut rows, &mut right, muted("New key, announced to clients that support it, answering after that:"));
        key_rows(&mut rows, &mut right, key);
    } else {
        key_rows(&mut rows, &mut right, key);
    }
    if p["rsaHostKey"].is_object() {
        push(&mut rows, &mut right, muted("RSA key:"));
        key_rows(&mut rows, &mut right, &p["rsaHostKey"]);
    }
    if key.is_object() {
        push(&mut rows, &mut right, buttons(&[("Rotate Host Key", old.is_object())]));
        let note =
            if old.is_object() { format!("The old key is offered until {}.", day(&s(old, "until"))) } else { "The old key is offered for 7 more days.".into() };
        push(&mut rows, &mut right, muted(&note));
    }
    let mut widths = grid3(&mut rows, &[(0, 1), (2, 3), (5, -1), (6, -1)], &right);
    if changed && !problem.is_empty() {
        rows.push(status_row(&problem, 2));
        widths.extend([rows.len() as f32 - 1.0, -2.0, -1.0]);
    }
    let mut k = sec("pr-sftp", 7, "SFTP and SCP");
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 3;
    let on = yes(p, "enabled");
    head_state(&mut k, listener_text(p), "pr-sftp-switch", on, !on && !problem.is_empty());
    if changed {
        save_button(&mut k, "pr-sftp-save", &problem);
    }
    k
}

fn webdav_sec(p: &Value) -> crate::KSec {
    let base = ORIGIN.with(|o| o.borrow().clone());
    let rows = vec![
        copy_row(&format!("{base}/dav/")),
        muted(
            "Served at /dav/ on Core’s own HTTPS address, with Core’s HTTPS certificate. Basic authentication over TLS with file access passwords; no cookies.",
        ),
    ];
    let mut k = sec("pr-webdav", 7, "WebDAV");
    k.rows = super::model(rows);
    k.widths = super::model(vec![0.0, -2.0, 1.0, -2.0]);
    k.cols = 2;
    head_state(&mut k, webdav_text(p), "pr-webdav-switch", yes(p, "enabled"), false);
    k
}

fn ftps_sec(p: &Value) -> crate::KSec {
    let now = Ftps::now(p);
    let changed = now != Ftps::saved(p);
    let problem = now.problem();
    let mut rows = vec![
        input("Explicit TLS Port", &now.listen, "", ""),
        input("Implicit TLS Port", &now.implicit, "Off (990)", ""),
        input("Passive Ports", &now.range, "", ""),
        input("Passive Address", &now.host, "The address the client reached", "The address clients connect to for data"),
        heading("Plain FTP"),
        check(
            "Allow Plain FTP",
            "Usernames, passwords and files cross the network unencrypted. Never for administrators, two-factor or SSO accounts. Recommended only for anonymous read-only shares.",
            now.plain,
        ),
        sentence("When on, plain FTP is ", "Not Encrypted", ": anonymous read-only access only."),
    ];
    let mut widths = grid3(&mut rows, &[(0, 1), (2, 3)], &[4, 5, 6]);
    if changed && !problem.is_empty() {
        rows.push(status_row(&problem, 2));
        widths.extend([rows.len() as f32 - 1.0, -2.0, -1.0]);
    }
    let mut k = sec("pr-ftps", 7, "FTPS");
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 3;
    let on = yes(p, "enabled");
    head_state(&mut k, ftps_text(p), "pr-ftps-switch", on, !on && !problem.is_empty());
    if changed {
        save_button(&mut k, "pr-ftps-save", &problem);
    }
    k
}

fn lines_cell(v: Vec<KLine>) -> crate::KCell {
    let mut c = t("");
    c.lines = super::model(v);
    c
}

fn ln(kind: i32, text: impl Into<String>) -> KLine {
    KLine { kind, text: text.into().into(), ..Default::default() }
}

fn connectors_sec(x: &Value) -> crate::KSec {
    let list = arr(&x["connectors"]);
    let mut rows: Vec<KRow> = list
        .iter()
        .map(|c| {
            let names: Vec<String> = arr(&c["shares"]).iter().map(|x| s(x, "name").into_owned()).collect();
            let mut shares = names.join(", ");
            if !names.is_empty() && !s(c, "identity").is_empty() {
                shares.push_str(&format!(" (read only, as {})", s(c, "identity")));
            }
            let mut lines = vec![ln(0, shares)];
            lines.extend(elsewhere_lines(c).into_iter().map(|l| ln(3, l)));
            let (tone, text, sub, code) = connector_state_text(c);
            let mut state = t(text).tone(if tone == 0 { 4 } else { tone });
            let under = [sub, code].into_iter().filter(|w| !w.is_empty()).collect::<Vec<_>>().join(" ");
            if !under.is_empty() {
                state = state.sub(under);
            }
            let mut edit = t("");
            edit.button = "Edit".into();
            row(vec![
                t(s(c, "server").into_owned()).bold(),
                t(connector_protocol_label(&s(c, "protocol"))),
                t(strs(&c["listen"]).join(", ")).mono(),
                t(strs(&c["allowCidrs"]).join(", ")).mono(),
                lines_cell(lines),
                state,
                edit,
            ])
        })
        .collect();
    if list.is_empty() {
        rows.push(row(vec![t("No connectors yet.").tone(23)]));
    }
    let mut k = crate::kube::table(
        sec("pr-conn", 0, "SMB and NFS: LAN Connectors"),
        &["Server", "Protocol", "Listens On", "Clients Allowed", "Shares Presented", "State", ""],
        &[0.07, 0.08, 0.15, 0.18, 0.26, 0.17, 0.09],
        rows,
    );
    k.note = "SMB and NFS never listen on Core. A server on the customer’s network presents chosen shares to that network only, and carries the traffic to Core over its own encrypted connection. The server’s agent must be installed with --file-connector; Core cannot turn that on.".into();
    k.actions = super::model(vec![act("pr-conn-add", "Add Connector", true)]);
    k
}

fn anon_sec(v: &Value) -> crate::KSec {
    let now = Anon::now(v);
    let changed = now != Anon::saved(v);
    let problem = now.problem();
    let mut rows = vec![
        input("Per Connection (Mbit/s)", &now.conn, "", &format!("0 for no limit · now {}", mbps_text(v["anonConnMbps"].as_i64().unwrap_or(0)))),
        input("Per Share (Mbit/s)", &now.share, "", "All anonymous connections to one share together · 0 for no limit"),
        input("Anonymous Connections", &now.sessions, "", "At most at once on this Core · 0 for no limit"),
        sentence("Shares open to the username ", "anonymous", " on their Protocols tab. Anonymous access only lists and downloads."),
    ];
    let mut widths = vec![0.0, 1.0, 2.0, -1.0, 3.0, -2.0];
    if changed && !problem.is_empty() {
        rows.push(status_row(&problem, 2));
        widths.extend([rows.len() as f32 - 1.0, -2.0]);
    }
    let active = v["anonActive"].as_i64().unwrap_or(0);
    let mut k = sec("pr-anon", 7, "Anonymous Access");
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 2;
    k.meta = format!("{active} Anonymous {} Now", if active == 1 { "Connection" } else { "Connections" }).into();
    if changed {
        save_button(&mut k, "pr-anon-save", &problem);
    }
    k
}

fn page_sec(v: &Value) -> crate::KSec {
    let now = PageForm::now(v);
    let host_changed = now.host.trim() != s(v, "hostname");
    let saved = PageForm::saved(v);
    let changed = now.title != saved.title || now.help != saved.help || host_changed;
    let mut path = input("Path On Core", &s(v, "path"), "", "");
    path.off = true;
    let mut rows = vec![path, input("Hostname", &now.host, "None", ""), input("Title", &now.title, "", ""), input("Help Text", &now.help, "", "")];
    // The hostname's state, under its box.
    let mut under = vec![];
    if let Some((tone, text)) = page_host_text(v).filter(|_| !host_changed) {
        push(&mut rows, &mut under, status_row(&text, tone));
        let (record, token) = (s(v, "record"), s(v, "token"));
        if s(v, "state") != "verified" && !record.is_empty() && !token.is_empty() {
            push(&mut rows, &mut under, muted("Add a TXT record named"));
            push(&mut rows, &mut under, copy_row(&record));
            push(&mut rows, &mut under, muted("with the value"));
            push(&mut rows, &mut under, copy_row(&token));
            push(&mut rows, &mut under, muted("then point the hostname at Core."));
            push(&mut rows, &mut under, buttons(&[("Verify", false)]));
        }
        let check_error = s(&v["check"], "error");
        if !check_error.is_empty() {
            push(&mut rows, &mut under, muted(&check_error));
        }
        let cert_error = s(&v["certificate"], "error");
        if s(v, "state") == "verified" && !cert_error.is_empty() {
            push(&mut rows, &mut under, muted(&cert_error));
        }
    }
    let mut widths = vec![0.0, 1.0];
    if !under.is_empty() {
        rows.push(muted(""));
        let filler = rows.len() as f32 - 1.0;
        for r in under {
            widths.extend([filler, r as f32]);
        }
    }
    widths.extend([2.0, 3.0]);
    let error = draft_text("page", "sameSiteError", "");
    if !error.is_empty() && host_changed {
        rows.push(status_row(&error, 2));
        widths.extend([rows.len() as f32 - 1.0, -2.0]);
        rows.push(check("Same Site As Core", "", draft_on("page", "sameSite", false)));
        widths.extend([rows.len() as f32 - 1.0, -2.0]);
    }
    let mut k = sec("pr-page", 7, "File Share Page");
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 2;
    if changed {
        save_button(&mut k, "pr-page-save", "");
    }
    k
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{notice, one};
    let (_, x) = data(p);
    ORIGIN.with(|o| *o.borrow_mut() = origin(&st.get_server_host()));
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(PROTOCOLS.title.into());
    let mut bands = vec![];
    let mut error = ERROR.with(|e| e.borrow().clone());
    if error.is_empty() {
        error = s(&x, "error").into_owned();
    }
    if !error.is_empty() {
        bands.push(one(notice(&error, 3)));
    }
    if arr(&x["protocols"]).iter().any(|p| s(&p["state"], "role") == "standby") {
        bands.push(one(notice(
            "This Core is a standby: it forwards SFTP connections to the active Core with the client’s address. Sessions are counted there. FTPS is served by the active Core only.",
            0,
        )));
    }
    if !x["protocols"].is_array() || !x["page"].is_object() {
        if error.is_empty() {
            let mut k = sec("pr-loading", 5, "");
            k.rows = super::model(vec![row(vec![t("Loading protocols…").tone(23)])]);
            bands.push(one(k));
        }
    } else {
        if let Some(p) = proto(&x, "sftp") {
            bands.push(one(sftp_sec(p)));
        }
        if let Some(p) = served(&x, "webdav") {
            bands.push(one(webdav_sec(p)));
        }
        if let Some(p) = served(&x, "ftps") {
            bands.push(one(ftps_sec(p)));
        }
        if x["connectors"].is_array() {
            bands.push(one(connectors_sec(&x)));
        }
        if x["settings"].is_object() {
            bands.push(one(anon_sec(&x["settings"])));
        }
        bands.push(one(page_sec(&x["page"])));
    }
    let head = vec![crate::ActionItem { id: "pr-files".into(), label: "File Share Page".into(), primary: false, needs_row: false, danger: false }];
    crate::panels::show(st, "protocols", DESCRIPTION, head, bands);
}

// ---- Clicks ----------------------------------------------------------------------------

fn copy_text(text: &str) -> bool {
    arboard::Clipboard::new().and_then(|mut c| c.set_text(text.to_string())).is_ok()
}

/// Sends a change; done reads the answer.
fn send(app: &crate::App, method: &'static str, path: &str, body: Option<Value>, done: fn(&crate::App, Result<Value, String>)) {
    let Some(client) = app.client() else { return };
    let path = path.to_string();
    app.rt.spawn(async move {
        let r = client.call(method, &path, &[], body).await.map_err(|e| crate::pages::explain(&e));
        crate::on_ui(move |app, _| done(app, r));
    });
}

fn finish(app: &crate::App, r: Result<Value, String>, panel: &str) {
    match r {
        Ok(_) => {
            clear_draft(panel);
            set_error("");
            again(app);
        }
        Err(e) => {
            set_error(&e);
            app.render();
        }
    }
}

fn done_sftp(app: &crate::App, r: Result<Value, String>) {
    finish(app, r, "sftp");
}

fn done_ftps(app: &crate::App, r: Result<Value, String>) {
    finish(app, r, "ftps");
}

fn done_anon(app: &crate::App, r: Result<Value, String>) {
    finish(app, r, "anon");
}

fn done_plain(app: &crate::App, r: Result<Value, String>) {
    finish(app, r, "");
}

fn done_page(app: &crate::App, r: Result<Value, String>) {
    match r {
        Err(e) if same_site_problem(&e) => {
            set_draft("page", "sameSiteError", json!(e));
            app.render();
        }
        other => finish(app, other, "page"),
    }
}

fn save_sftp(app: &crate::App, p: &Value, enabled: bool) {
    let now = Sftp::now(p);
    let problem = now.problem();
    if !problem.is_empty() && (enabled || Sftp::saved(p) != now) {
        return app.summary(problem);
    }
    let body = json!({
        "enabled": enabled,
        "listen": now.listen.trim(),
        "version": p["version"],
        "options": {
            "scp": now.scp,
            "rsaKey": now.rsa,
            "maxConnections": number(&now.total),
            "maxPerAddress": number(&now.per),
            "idleMinutes": number(&now.idle),
        },
    });
    set_error("");
    send(app, "PUT", "/api/file-protocols/sftp", Some(body), done_sftp);
}

fn save_ftps(app: &crate::App, p: &Value, enabled: bool) {
    let now = Ftps::now(p);
    let problem = now.problem();
    if !problem.is_empty() && (enabled || Ftps::saved(p) != now) {
        return app.summary(problem);
    }
    let (start, end, _) = passive_ports(&now.range);
    let mut options = if p["options"].is_object() { p["options"].clone() } else { json!({}) };
    options["implicitListen"] = json!(now.implicit.trim());
    options["passiveStart"] = json!(start);
    options["passiveEnd"] = json!(end);
    options["passiveHost"] = json!(now.host.trim());
    options["allowPlain"] = json!(now.plain);
    let body = json!({ "enabled": enabled, "listen": now.listen.trim(), "version": p["version"], "options": options });
    set_error("");
    send(app, "PUT", "/api/file-protocols/ftps", Some(body), done_ftps);
}

fn save_page(app: &crate::App, v: &Value) {
    let now = PageForm::now(v);
    let host_changed = now.host.trim() != s(v, "hostname");
    let mut body = json!({ "title": now.title, "helpText": now.help });
    if host_changed {
        body["hostname"] = json!(now.host.trim());
        if draft_on("page", "sameSite", false) {
            body["sameSite"] = json!(true);
        }
    }
    set_error("");
    send(app, "PUT", "/api/file-page", Some(body), done_page);
}

/// The panel a row was drawn in, built again to read it.
fn section(x: &Value, sid: &str) -> Option<crate::KSec> {
    match sid {
        "pr-sftp" => proto(x, "sftp").map(sftp_sec),
        "pr-webdav" => served(x, "webdav").map(webdav_sec),
        "pr-page" => x["page"].is_object().then(|| page_sec(&x["page"])),
        _ => None,
    }
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "pr-files" {
        return false;
    }
    app.open_browser("/files/");
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some(x) = page(app) else { return };
    let r = row.max(0) as usize;
    match (sid, id) {
        (_, "pr-sftp-switch" | "pr-sftp-save") => {
            if let Some(p) = proto(&x, "sftp") {
                let on = yes(p, "enabled");
                save_sftp(app, p, if id == "pr-sftp-save" { on } else { !on });
            }
        }
        (_, "pr-webdav-switch") => {
            if let Some(p) = served(&x, "webdav") {
                // Turning WebDAV on asks for step-up; the client handles it.
                let body = json!({ "enabled": !yes(p, "enabled"), "listen": "", "options": p["options"], "version": p["version"] });
                set_error("");
                send(app, "PUT", "/api/file-protocols/webdav", Some(body), done_plain);
            }
        }
        (_, "pr-ftps-switch" | "pr-ftps-save") => {
            if let Some(p) = served(&x, "ftps") {
                let on = yes(p, "enabled");
                save_ftps(app, p, if id == "pr-ftps-save" { on } else { !on });
            }
        }
        (_, "pr-anon-save") => {
            let now = Anon::now(&x["settings"]);
            let problem = now.problem();
            if !problem.is_empty() {
                return app.summary(problem);
            }
            let body = json!({ "anonConnMbps": number(&now.conn), "anonShareMbps": number(&now.share), "anonSessions": number(&now.sessions) });
            set_error("");
            send(app, "PUT", "/api/file-sharing/settings", Some(body), done_anon);
        }
        (_, "pr-page-save") => save_page(app, &x["page"]),
        (_, "pr-conn-add") => open_connector(app, None),
        ("pr-conn", "cell-button") => {
            if let Some(c) = arr(&x["connectors"]).get(r) {
                open_connector(app, Some(c));
            }
        }
        ("pr-sftp", "toggle") => {
            if let Some(p) = proto(&x, "sftp") {
                let now = Sftp::now(p);
                match r {
                    5 => set_draft("sftp", "scp", json!(!now.scp)),
                    6 => set_draft("sftp", "rsa", json!(!now.rsa)),
                    _ => return,
                }
                app.render();
            }
        }
        ("pr-ftps", "toggle") => {
            if let Some(p) = served(&x, "ftps") {
                if r == 5 {
                    set_draft("ftps", "plain", json!(!Ftps::now(p).plain));
                    app.render();
                }
            }
        }
        ("pr-page", "toggle") => {
            set_draft("page", "sameSite", json!(!draft_on("page", "sameSite", false)));
            app.render();
        }
        (_, "row-button") => {
            let text = section(&x, sid).and_then(|k| k.rows.row_data(r)).and_then(|rw| rw.cells.row_data(0)).map(|c| c.sub2.to_string()).unwrap_or_default();
            if !text.is_empty() {
                app.summary(if copy_text(&text) { "Copied." } else { "Could not copy; select the words instead." });
            }
        }
        ("pr-sftp", "cell-button") if item == 1 => {
            // A host key's Copy.
            let text = section(&x, sid).and_then(|k| k.rows.row_data(r)).and_then(|rw| rw.cells.row_data(0)).map(|c| c.text.to_string()).unwrap_or_default();
            if !text.is_empty() {
                app.summary(if copy_text(&text) { "Copied." } else { "Could not copy; select the words instead." });
            }
        }
        ("pr-sftp", "cell-button") => {
            // Rotate Host Key, once the old key has gone.
            if proto(&x, "sftp").is_some_and(|p| p["hostKey"].is_object() && !p["oldHostKey"].is_object()) {
                app.open_form(rotate_form());
            }
        }
        ("pr-page", "cell-button") => {
            set_error("");
            send(app, "POST", "/api/file-page/domain/verify", None, done_plain);
        }
        _ => {}
    }
}

/// No choices in the panels.
pub fn pick(_app: &crate::App, _sid: &str, _id: &str, _i: i32) {}

/// Typing in a panel's boxes.
pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    let key = match (sid, row) {
        ("pr-sftp", 0..=3) => ("sftp", ["listen", "idle", "total", "per"][row as usize]),
        ("pr-ftps", 0..=3) => ("ftps", ["listen", "implicit", "range", "host"][row as usize]),
        ("pr-anon", 0..=2) => ("anon", ["conn", "share", "sessions"][row as usize]),
        ("pr-page", 1..=3) => ("page", ["", "host", "title", "help"][row as usize]),
        _ => return,
    };
    set_draft(key.0, key.1, json!(text));
    if key == ("page", "host") {
        set_draft("page", "sameSiteError", json!(""));
        set_draft("page", "sameSite", json!(false));
    }
    app.render();
}

// ---- Rotate Host Key -------------------------------------------------------------------

fn rotate_form() -> Form {
    let mut words = F::new("", "", FK::Note);
    words.item = 6;
    words.hint = "Rotate the SSH host key? The current key keeps answering for 7 days while clients learn the new one; after that, clients that did not learn it warn about a changed key.".into();
    let mut f = Form::new("pr-rotate", "Rotate Host Key", "POST", "/api/file-protocols/sftp/rotate-key", vec![words]);
    f.submit = "Rotate Host Key".into();
    f.danger = true;
    f.saved = Some(again);
    f
}

// ---- Add Connector and Edit ------------------------------------------------------------

fn val(f: &Form, key: &str) -> String {
    f.get(key).map(|x| x.value.clone()).unwrap_or_default()
}

fn chosen(f: &Form, key: &str) -> String {
    f.get(key).map(|x| x.choice().to_string()).unwrap_or_default()
}

/// The values a Checks field has ticked, and all its values.
fn ticks(f: &Form, key: &str) -> (Vec<String>, Vec<String>) {
    match f.get(key).map(|x| (&x.kind, &x.picked)) {
        Some((FK::Checks(o), picked)) => {
            (o.iter().zip(picked).filter(|(_, p)| **p).map(|(o, _)| o.0.clone()).collect(), o.iter().map(|o| o.0.clone()).collect())
        }
        _ => (vec![], vec![]),
    }
}

fn connector_form(c: Option<&Value>) -> Form {
    let editing = c.is_some();
    let rec = c.cloned().unwrap_or(Value::Null);
    let mut server = F::new("server", "Server", FK::Select(vec![(String::new(), "Loading…".into())])).half();
    server.disabled = editing;
    let mut protocol = F::new("protocol", "Protocol", FK::Select(vec![("smb".into(), "SMB (Not Available)".into()), ("nfs".into(), "NFS".into())])).half();
    protocol.choose("nfs");
    let mut legend = F::new("", "Listen On", FK::Note);
    legend.item = 6;
    legend.frame = 1;
    let mut asking = F::new("asking", "", FK::Note);
    asking.item = 6;
    asking.hint = "Asking the server’s agent…".into();
    asking.frame = 2;
    let mut none = F::new("noaddr", "", FK::Note);
    none.item = 6;
    none.frame = 2;
    none.hidden = true;
    let mut listen = F::new("listen", "", FK::Checks(vec![]));
    listen.frame = 3;
    let cidrs = F::text("cidrs", "Clients Allowed")
        .value(&strs(&rec["allowCidrs"]).join(", "))
        .placeholder("10.20.0.0/22")
        .hint("Required. Checked by the agent before any NFS traffic is read.");
    let shares = F::new("shares", "Shares", FK::Checks(vec![]));
    let q = F::text("q", "Identity").placeholder("Find a person or Share User");
    let mut idopts = vec![(String::new(), "Choose an identity".to_string())];
    if editing && !s(&rec, "identityId").is_empty() {
        idopts.push((s(&rec, "identityId").into_owned(), s(&rec, "identity").into_owned()));
    }
    let mut identity =
        F::new("identity", "", FK::Select(idopts)).hint("Whose grants the connector uses. NFS has no per-person sign-in; access is always read only.");
    identity.choose(&s(&rec, "identityId"));
    let mut enabled = F::new("enabled", "Turned On", FK::Check);
    enabled.on = match c {
        Some(c) => yes(c, "enabled"),
        None => true,
    };
    let fields = vec![server, protocol, legend, asking, none, listen, cidrs, shares, q, identity, enabled];
    let (method, path) = match c {
        Some(c) => ("PUT", format!("/api/file-connectors/{}", enc(&s(c, "id")))),
        None => ("POST", "/api/file-connectors".to_string()),
    };
    let mut f = Form::new("pr-connector", if editing { "Edit Connector" } else { "Add Connector" }, method, path, fields);
    f.wide = true;
    f.submit = if editing { "Save" } else { "Add Connector" }.into();
    f.record = rec.clone();
    f.data = json!({
        "kind": "connector",
        "servers": null,
        "shares": null,
        "info": null,
        "people": [],
        "listen": rec["listen"].as_array().cloned().unwrap_or_default(),
        "listenFor": s(&rec, "environmentId"),
        "chosen": arr(&rec["shares"]).iter().map(|x| s(x, "id").into_owned()).collect::<Vec<_>>(),
    });
    f.adjust = adjust_connector;
    f.ready = |f| connector_problem_of(f).is_empty();
    f.shape = |f, body| {
        let mut b = json!({
            "environmentId": chosen(f, "server"),
            "protocol": "nfs",
            "listen": f.data["listen"],
            "allowCidrs": cidr_list(&val(f, "cidrs")),
            "shares": f.data["chosen"],
            "identityId": chosen(f, "identity"),
            "enabled": f.get("enabled").is_some_and(|x| x.on),
            "options": if f.record["options"].is_object() { f.record["options"].clone() } else { json!({ "uid": 0, "gid": 0 }) },
        });
        if !f.record.is_null() {
            b["version"] = f.record["version"].clone();
        }
        *body = b;
    };
    f.saved = Some(again);
    f.watch = Some(connector_watch);
    adjust_connector(&mut f);
    f
}

fn connector_problem_of(f: &Form) -> String {
    connector_problem(
        &chosen(f, "server"),
        &strs(&f.data["listen"]),
        &val(f, "cidrs"),
        &strs(&f.data["chosen"]),
        &chosen(f, "identity"),
        f.get("enabled").is_some_and(|x| x.on),
    )
}

/// The first share the people picker can ask about.
fn any_share(f: &Form) -> String {
    let first = |v: &Value| v.as_array().and_then(|a| a.first()).map(|x| s(x, "id").into_owned());
    first(&f.data["shares"]).or_else(|| first(&f.record["shares"])).unwrap_or_default()
}

/// Keeps the dialog as the web's: the server's choice with what its agent
/// allows, the addresses it reports, the shares, and the identities.
fn adjust_connector(f: &mut Form) {
    let editing = !f.record.is_null();
    let rec = f.record.clone();
    // The addresses as ticked now, before the choices change.
    let (on, all) = ticks(f, "listen");
    let mut listen = strs(&f.data["listen"]);
    if !all.is_empty() {
        listen.retain(|l| !all.iter().any(|o| listen_host(o) == listen_host(l)) || on.iter().any(|o| listen_host(o) == listen_host(l)));
        for o in &on {
            if !listen.iter().any(|l| listen_host(l) == listen_host(o)) {
                listen.push(o.clone());
            }
        }
    }
    let (on_shares, all_shares) = ticks(f, "shares");
    let mut picked: Vec<String> = strs(&f.data["chosen"]).into_iter().filter(|x| !all_shares.contains(x)).collect();
    picked.extend(on_shares);
    // The server: the first usable one when nothing is chosen yet.
    let servers: Vec<Value> = arr(&f.data["servers"]).into_iter().filter(|a| !yes(a, "revoked")).collect();
    let mut server = chosen(f, "server");
    if editing {
        server = s(&rec, "environmentId").into_owned();
    } else if server.is_empty() {
        server = servers.first().map(|a| s(a, "id").into_owned()).unwrap_or_default();
    }
    if s(&f.data, "listenFor") != server {
        listen.clear();
        f.data["listenFor"] = json!(server);
    }
    let info = if s(&f.data, "infoFor") == server { f.data["info"].clone() } else { Value::Null };
    let option = connector_option_text(&info);
    let mut sopts: Vec<(String, String)> = vec![];
    if server.is_empty() {
        sopts.push((String::new(), if f.data["servers"].is_array() { "Choose a server" } else { "Loading…" }.into()));
    }
    if editing && !servers.iter().any(|a| s(a, "id") == server) {
        sopts.push((server.clone(), format!("{} ({option})", s(&rec, "server"))));
    }
    for a in &servers {
        let id = s(a, "id").into_owned();
        let label = if id == server { format!("{} ({option})", s(a, "name")) } else { s(a, "name").into_owned() };
        sopts.push((id, label));
    }
    // The addresses the agent reports, and any it no longer does.
    let interfaces = arr(&info["interfaces"]);
    let extra: Vec<String> = listen.iter().filter(|l| !interfaces.iter().any(|i| s(i, "address") == listen_host(l))).cloned().collect();
    let mut lopts = vec![];
    let mut lnotes = vec![];
    let mut loffs = vec![];
    let mut lpicked = vec![];
    for i in &interfaces {
        let address = s(i, "address").into_owned();
        let private = yes(i, "private");
        lopts.push((address.clone(), format!("{address} ({})", s(i, "name"))));
        lnotes.push(if private { String::new() } else { "Public address: never".into() });
        loffs.push(!private);
        lpicked.push(private && listen.iter().any(|l| listen_host(l) == address));
    }
    for l in &extra {
        lopts.push((l.clone(), l.clone()));
        lnotes.push(String::new());
        loffs.push(false);
        lpicked.push(true);
    }
    // The shares: active ones, then presented ones no longer listed.
    let listed = arr(&f.data["shares"]);
    let mut choices: Vec<(String, String, bool, &str)> = listed
        .iter()
        .map(|x| {
            (
                s(x, "id").into_owned(),
                format!("{} (on {})", s(x, "name"), or_core(&s(x, "server"))),
                strs(&x["protocols"]).iter().any(|p| p == "nfs"),
                "NFS Not Allowed",
            )
        })
        .collect();
    if f.data["shares"].is_array() {
        for x in arr(&rec["shares"]) {
            if !listed.iter().any(|l| s(l, "id") == s(&x, "id")) {
                choices.push((s(&x, "id").into_owned(), format!("{} (on {})", s(&x, "name"), or_core(&s(&x, "server"))), false, "Archived"));
            }
        }
    }
    // The identities: the one saved, then the people found.
    let people = arr(&f.data["people"]);
    let mut identities: Vec<(String, String)> = vec![(String::new(), "Choose an identity".into())];
    let saved_id = s(&rec, "identityId").into_owned();
    if !saved_id.is_empty() && !people.iter().any(|p| s(p, "id") == saved_id) {
        identities.push((saved_id.clone(), s(&rec, "identity").into_owned()));
    }
    for p in &people {
        let (name, detail) = (s(p, "name"), s(p, "detail"));
        identities.push((s(p, "id").into_owned(), if name == detail { name.into_owned() } else { format!("{name} ({detail})") }));
    }
    let asking = !info.is_object() && !server.is_empty();
    let empty = info.is_object() && interfaces.is_empty() && extra.is_empty();
    let problem = s(&info, "problem");
    for x in f.fields.iter_mut() {
        match x.key {
            "server" => {
                x.kind = FK::Select(sopts.clone());
                x.chosen = 0;
                x.choose(&server);
            }
            "protocol" => x.choose("nfs"),
            "asking" => x.hidden = !asking,
            "noaddr" => {
                x.hidden = !empty;
                x.hint = if problem.is_empty() { "The agent reports no addresses.".into() } else { problem.to_string() };
            }
            "listen" => {
                x.kind = FK::Checks(lopts.clone());
                x.notes = lnotes.clone();
                x.offs = loffs.clone();
                x.picked = lpicked.clone();
            }
            "shares" => {
                x.kind =
                    FK::Checks(choices.iter().map(|(id, name, ok, why)| (id.clone(), if *ok { name.clone() } else { format!("{name} · {why}") })).collect());
                x.offs = choices.iter().map(|(id, _, ok, _)| !ok && !picked.contains(id)).collect();
                x.picked = choices.iter().map(|(id, _, _, _)| picked.contains(id)).collect();
            }
            "identity" => {
                let keep = x.choice().to_string();
                x.kind = FK::Select(identities.clone());
                x.chosen = 0;
                x.choose(&keep);
            }
            _ => {}
        }
    }
    f.data["listen"] = json!(listen);
    f.data["chosen"] = json!(picked);
}

fn or_core(x: &str) -> String {
    if x.is_empty() {
        "Core".into()
    } else {
        x.to_string()
    }
}

fn put_servers(f: &mut Form, r: Result<Value, String>) {
    match r {
        Ok(v) => f.data["servers"] = if v.is_array() { v } else { json!([]) },
        Err(e) => {
            f.data["servers"] = json!([]);
            f.error = e;
        }
    }
}

fn put_shares(f: &mut Form, r: Result<Value, String>) {
    match r {
        Ok(v) => f.data["shares"] = if v.is_array() { v } else { json!([]) },
        Err(e) => f.error = e,
    }
}

fn put_info(f: &mut Form, r: Result<Value, String>) {
    f.data["info"] = match r {
        Ok(v) if v.is_object() => v,
        Ok(_) => json!({ "protocols": [], "interfaces": [] }),
        Err(e) => json!({ "protocols": [], "interfaces": [], "problem": e }),
    };
}

fn put_people(f: &mut Form, r: Result<Value, String>) {
    match r {
        Ok(v) => {
            let q = val(f, "q").to_lowercase();
            let demo = yes(&f.data, "demo");
            let people: Vec<Value> = arr(&v)
                .into_iter()
                .filter(|p| s(p, "principal") == "user")
                .filter(|p| !demo || q.is_empty() || format!("{} {}", s(p, "name"), s(p, "detail")).to_lowercase().contains(&q))
                .collect();
            f.data["people"] = json!(people);
        }
        Err(e) => f.error = e,
    }
}

type Put = fn(&mut Form, Result<Value, String>);

/// Reads a path for the open dialog; the demo answers from its data (at
/// `demo`, or the path without /api).
fn fetch(app: &crate::App, path: String, demo: String, put: Put) {
    let Some(client) = app.client() else {
        let d = demo_data();
        let key = if demo.is_empty() { path.trim_start_matches("/api").to_string() } else { demo };
        let v = d[key.as_str()].clone();
        {
            let mut slot = app.form.borrow_mut();
            let Some(f) = slot.as_mut() else { return };
            put(f, if v.is_null() { Err("Not in the demo.".into()) } else { Ok(v) });
            (f.adjust)(f);
        }
        return app.form_paint(true);
    };
    app.rt.spawn(async move {
        let r = client.call("GET", &path, &[], None).await.map_err(|e| crate::pages::explain(&e));
        crate::on_ui(move |app, _| {
            {
                let mut slot = app.form.borrow_mut();
                let Some(f) = slot.as_mut() else { return };
                if s(&f.data, "kind") != "connector" {
                    return;
                }
                put(f, r);
                (f.adjust)(f);
            }
            app.form_paint(true);
        });
    });
}

/// Reads the servers and shares when the dialog opens, the chosen
/// server's addresses, and the people matching what is typed.
fn connector_watch(app: &crate::App) {
    let mut jobs: Vec<(String, String, Put)> = vec![];
    {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        if s(&f.data, "kind") != "connector" {
            return;
        }
        if f.data["servers"].is_null() && !yes(&f.data, "serversAsked") {
            f.data["serversAsked"] = json!(true);
            jobs.push(("/api/agents".into(), String::new(), put_servers));
            jobs.push(("/api/file-shares?state=active".into(), String::new(), put_shares));
        }
        let server = chosen(f, "server");
        if !server.is_empty() && s(&f.data, "infoFor") != server {
            f.data["infoFor"] = json!(server);
            f.data["info"] = Value::Null;
            jobs.push((format!("/api/file-connectors/servers/{}", enc(&server)), String::new(), put_info));
        }
        let any = any_share(f);
        let q = val(f, "q");
        let key = format!("{any}|{q}");
        if !any.is_empty() && s(&f.data, "peopleFor") != key {
            f.data["peopleFor"] = json!(key);
            jobs.push((format!("/api/file-shares/{}/principals?q={}", enc(&any), enc(&q)), format!("/file-shares/{any}/principals?q="), put_people));
        }
    }
    for (path, demo, put) in jobs {
        fetch(app, path, demo, put);
    }
}

/// The demo's dialog with everything read, as the web's harness answers.
fn demo_fill(f: &mut Form) {
    let d = demo_data();
    f.data["demo"] = json!(true);
    f.data["serversAsked"] = json!(true);
    f.data["servers"] = if d["/agents"].is_array() { d["/agents"].clone() } else { d["environments"].clone() };
    f.data["shares"] =
        if d["/file-shares?state=active"].is_array() { d["/file-shares?state=active"].clone() } else { d["/file-shares?state=active&q="].clone() };
    adjust_connector(f);
    let server = chosen(f, "server");
    f.data["infoFor"] = json!(server);
    put_info(f, Ok(d[format!("/file-connectors/servers/{server}").as_str()].clone()));
    let any = any_share(f);
    f.data["peopleFor"] = json!(format!("{any}|"));
    put_people(f, Ok(d[format!("/file-shares/{any}/principals?q=").as_str()].clone()));
    adjust_connector(f);
}

fn open_connector(app: &crate::App, c: Option<&Value>) {
    let mut f = connector_form(c);
    if app.client().is_none() {
        demo_fill(&mut f);
    }
    app.open_form(f);
    connector_watch(app);
}

// ---- The demo's dialogs ----------------------------------------------------------------

/// `connector-new`, `connector-edit` (the NFS connector), `connector-edit-smb`
/// and `rotate`.
pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    let list = arr(&x["connectors"]);
    let mut f = match id {
        "connector-new" => connector_form(None),
        "connector-edit" => connector_form(list.iter().find(|c| s(c, "protocol") == "nfs")),
        "connector-edit-smb" => connector_form(list.iter().find(|c| s(c, "protocol") == "smb")),
        "rotate" => return Some(rotate_form()),
        _ => return None,
    };
    demo_fill(&mut f);
    Some(f)
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static PROTOCOLS: Spec = Spec {
    slug: "protocols",
    crumb: "File Sharing › Protocols",
    title: "Protocols",
    description: DESCRIPTION,
    tab_names: &[],
    // The tab's list goes unused: the page reads its own (extra).
    tabs: &[Tab {
        path: "/api/file-protocols",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Protocol", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No protocols.",
        body: None,
        chart: None,
        demo: || json!([[]]),
    }],
    web: "/#Protocols",
    live: "api:/file-protocols",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn listen_addresses_and_ports() {
        assert_eq!(listen_problem(":2222"), "");
        assert_eq!(listen_problem("0.0.0.0:2121"), "");
        assert_eq!(listen_problem("[::1]:22"), "");
        assert_eq!(listen_problem("2222"), "Use host:port or :port, such as :2222");
        assert_eq!(listen_problem("files:22"), "Use host:port or :port, such as :2222");
        assert_eq!(listen_problem(":70000"), "The port must be from 1 to 65535");
        assert_eq!(passive_ports("50000–50099"), (50000, 50099, String::new()));
        assert_eq!(passive_ports(" 50000 - 50099 ").2, "");
        assert_eq!(passive_ports("80-90").2, "Passive ports must be from 1024 to 65535");
        assert_eq!(passive_ports("6000-5000").2, "The first passive port must not be above the last");
        assert_eq!(passive_ports("2000-4000").2, "Use at most 1000 passive ports");
        assert_eq!(passive_ports("lots").2, "Use a range, such as 50000–50099");
        assert_eq!(passive_range(None, None), "50000–50099");
        assert_eq!(ipv4_problem(""), "");
        assert_eq!(ipv4_problem("203.0.113.9"), "");
        assert_eq!(ipv4_problem("203.0.113"), "The passive address must be an IPv4 address");
    }

    #[test]
    fn limits_and_states() {
        assert_eq!(limit_problem("0", 100), "");
        assert_eq!(limit_problem("1.5", 100), "Enter a whole number from 0 (no limit) to 100.");
        assert_eq!(limit_problem("", 100), "Enter a whole number from 0 (no limit) to 100.");
        assert_eq!(mbps_text(20), "20 Mbit/s");
        assert_eq!(mbps_text(0), "No Limit");
        let p = json!({"enabled": true, "state": {"listening": true, "address": "0.0.0.0:2222", "sessions": 3, "role": "active", "error": ""}});
        assert_eq!(listener_text(&p), (1, "Listening On :2222 · 3 Sessions".to_string()));
        assert_eq!(listener_text(&json!({"enabled": false})), (0, "Off".into()));
        let standby = json!({"enabled": true, "state": {"listening": false, "role": "standby"}});
        assert_eq!(ftps_text(&standby), (0, "Served By The Active Core".into()));
        assert_eq!(webdav_text(&json!({"enabled": true, "state": {}})).1, "Serving /dav/ On Core’s HTTPS Address");
        assert_eq!(page_host_text(&json!({"state": "none"})), None);
        assert_eq!(page_host_text(&json!({"state": "verified", "certificate": {"state": "waiting"}})), Some((1, "Verified · certificate pending".to_string())));
        assert_eq!(page_host_text(&json!({"state": "verified", "certificate": {"state": "unavailable"}})), Some((2, "Verified · no certificate".to_string())));
        assert!(same_site_problem("The hostname is on the same site as Core"));
    }

    #[test]
    fn connectors() {
        assert_eq!(connector_protocol_label("nfs"), "NFS v3");
        assert_eq!(connector_protocol_label("smb"), "SMB 3.1.1");
        let missing = connector_state_text(&json!({"state": "option-missing", "protocol": "nfs"}));
        assert_eq!(missing, (2, "Agent Option Missing".to_string(), "Reinstall with".to_string(), "--file-connector nfs".to_string()));
        assert_eq!(connector_state_text(&json!({"state": "agent-too-old"})).2, "Upgrade the agent");
        assert_eq!(listen_host("10.0.0.5:2049"), "10.0.0.5");
        assert_eq!(listen_host("[fd00::1]:2049"), "fd00::1");
        assert_eq!(listen_host("192.168.1.5"), "192.168.1.5");
        assert_eq!(cidr_list("10.0.0.0/8, 10.0.0.0/8 192.168.1.0/24"), vec!["10.0.0.0/8", "192.168.1.0/24"]);
        assert_eq!(connector_option_text(&Value::Null), "checking…");
        assert_eq!(connector_option_text(&json!({"protocols": ["smb", "nfs"]})), "connector option: smb, nfs");
        let c =
            json!({"server": "nas-01", "shares": [{"name": "Grafana Data", "server": "media-02", "elsewhere": true}, {"name": "Media", "elsewhere": false}]});
        assert_eq!(elsewhere_lines(&c), vec!["Grafana Data lives on media-02: its traffic passes through nas-01"]);
        let l = vec!["10.0.0.5".to_string()];
        let sh = vec!["f1".to_string()];
        assert_eq!(connector_problem("", &l, "10.0.0.0/8", &sh, "u1", true), "Choose a server.");
        assert_eq!(connector_problem("e1", &[], "10.0.0.0/8", &sh, "u1", true), "Choose at least one address to listen on.");
        assert_eq!(connector_problem("e1", &l, "", &sh, "u1", true), "Clients Allowed is required: the private networks NFS clients connect from.");
        assert_eq!(connector_problem("e1", &l, "10.0.0.0/40", &sh, "u1", true), "10.0.0.0/40 has a prefix length above 32");
        assert_eq!(connector_problem("e1", &l, "10.0.0.0/8", &[], "u1", true), "A connector that is turned on needs at least one share and an identity.");
        assert_eq!(connector_problem("e1", &l, "10.0.0.0/8", &[], "", false), "");
    }

    #[test]
    fn the_demo_dialog_reads_the_server() {
        let f = demo_form("connector-edit").expect("a dialog");
        assert_eq!(chosen(&f, "server"), "e1");
        let (on, all) = ticks(&f, "listen");
        assert_eq!(all, vec!["192.168.1.5", "10.8.0.1", "84.21.7.103"]);
        assert_eq!(on, vec!["192.168.1.5"]);
        assert_eq!(chosen(&f, "identity"), "u3");
        assert_eq!(strs(&f.data["chosen"]), vec!["f1", "f4"]);
    }
}
