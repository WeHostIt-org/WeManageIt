//! Backups' Snapshots tab as the web's (web/src/modules/backups/Snapshots.tsx):
//! the filters, the repositories removed with their kept snapshots (Add
//! Again), the catalog with Test Restore, Restore (planned, reviewed, then
//! run), Browse (listing, Download, Restore This Directory) and Hold or
//! Release, and Load More. Removing a record is permanent: the browser
//! does it.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};
use wemanageit::Client;

use crate::forms::{Field, Form, Kind};
use crate::kube::{one, row, sec, t, Cx};
use crate::{App, AppState, KCell, KIcon, KLine};

/// What the tab reads.
#[derive(Clone, Default)]
pub struct Data {
    /// GET /api/backup-snapshots: items, nextCursor, hosts, detached.
    pub page: Value,
    /// Policies and repositories to filter by: (id, name).
    pub policies: Vec<(String, String)>,
    pub repositories: Vec<(String, String)>,
    /// Servers that restore and browse: Docker environments with the agent.
    pub servers: Vec<(String, String)>,
    /// Reading the policies, repositories or Servers failed.
    pub error: String,
}

/// The filters, as the web's (dates as typed, yyyy-mm-dd).
#[derive(Clone, Default, PartialEq, Debug)]
struct Filter {
    policy: String,
    repository: String,
    host: String,
    provenance: String,
    from: String,
    to: String,
}

/// The Browse dialog's state.
#[derive(Clone, Default)]
struct Browse {
    snap: Value,
    servers: Vec<(String, String)>,
    dir: String,
    server: String,
    cross_ok: bool,
    listing: Option<Value>,
    busy: bool,
    error: String,
}

/// The restore dialog's state: the plan once reviewed, and the first
/// step's fields to go Back to.
#[derive(Clone, Default)]
struct Restore {
    snap: Value,
    plan: Option<Value>,
    saved: Vec<Field>,
}

thread_local! {
    static FILTER: RefCell<Filter> = RefCell::new(Filter::default());
    /// The policy Policies' Snapshots link last gave, applied once.
    static SEEN: RefCell<Option<String>> = const { RefCell::new(None) };
    /// Snapshots Load More added, and the cursor after them.
    static MORE: RefCell<(Vec<Value>, Option<String>)> = const { RefCell::new((Vec::new(), None)) };
    /// What the tab drew last, for its clicks.
    static SHOWN: RefCell<Data> = RefCell::new(Data::default());
    /// The page's notice (after Add Again).
    static NOTICE: RefCell<String> = const { RefCell::new(String::new()) };
    static BROWSE: RefCell<Browse> = RefCell::new(Browse::default());
    static RESTORE: RefCell<Restore> = RefCell::new(Restore::default());
    /// The repository Add Again is adding.
    static READD: RefCell<String> = const { RefCell::new(String::new()) };
}

const ORIGINS: [(&str, &str); 3] = [("", "Any"), ("backup", "Made by a policy"), ("imported", "Imported")];
const OVERWRITE: [(&str, &str); 4] = [
    ("if-changed", "Overwrite files that differ from the backup"),
    ("if-newer", "Overwrite only files older than the backup"),
    ("always", "Overwrite every file the backup holds"),
    ("never", "Never overwrite; restore only missing files"),
];
const STEPS: [&str; 4] = ["Recovery point", "Target", "Review", "Validate"];
const DAY: i64 = 86_400;

// Lucide icons, as the web's buttons.
const FLASK: &str = "M10 2v7.527a2 2 0 0 1-.211.896L4.72 20.55a1 1 0 0 0 .9 1.45h12.76a1 1 0 0 0 .9-1.45l-5.069-10.127A2 2 0 0 1 14 9.527V2 M8.5 2h7 M7 16h10";
const ROTATE: &str = "M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8 M3 3v5h5";
const FOLDER_OPEN: &str = "M6 14l1.5-2.9A2 2 0 0 1 9.24 10H20a2 2 0 0 1 1.94 2.5l-1.54 6a2 2 0 0 1-1.95 1.5H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H18a2 2 0 0 1 2 2v2";
const LOCK: &str = "M5 11h14a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-7a2 2 0 0 1 2-2z M7 11V7a5 5 0 0 1 10 0v4";
const LOCK_OPEN: &str = "M5 11h14a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-7a2 2 0 0 1 2-2z M7 11V7a5 5 0 0 1 9.9-1";
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2";
const DOWNLOAD: &str = "M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4 M7 10l5 5 5-5 M12 15V3";

fn s<'a>(v: &'a Value, k: &str) -> &'a str {
    v[k].as_str().unwrap_or("")
}
/// A number that may come as a float (the harness's 3.2 GiB).
fn n(v: &Value, k: &str) -> i64 {
    v[k].as_i64().or_else(|| v[k].as_f64().map(|f| f as i64)).unwrap_or(0)
}
fn strs(v: &Value) -> Vec<String> {
    v.as_array().into_iter().flatten().filter_map(Value::as_str).map(String::from).collect()
}
fn short(x: &Value) -> String {
    s(x, "snapshot").chars().take(8).collect()
}
fn size(b: i64) -> String {
    super::bkoverview::size(b)
}
/// The web's toLocaleString (en-US).
fn when(t: &str) -> String {
    super::incoverview::us_long(t)
}
/// The web's toLocaleDateString (en-US).
fn date(t: &str) -> String {
    let long = when(t);
    long.split_once(", ").map_or(long.clone(), |x| x.0.to_string())
}
/// 18420 as 18,420 (the web's toLocaleString).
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
fn opts(o: &[(&str, &str)]) -> Vec<(String, String)> {
    o.iter().map(|(a, b)| (a.to_string(), b.to_string())).collect()
}
fn note(text: &str) -> Field {
    Field::new("", "", Kind::Note).hint(text)
}

/// A typed date (yyyy-mm-dd) at a local time of day, in UTC as Core
/// takes it; None when it is not a date.
fn local_day(d: &str, at: &str) -> Option<String> {
    let d = d.trim();
    if d.len() != 10 || d.as_bytes()[4] != b'-' || d.as_bytes()[7] != b'-' {
        return None;
    }
    let x = super::secs(&format!("{d}T{at}Z"))?;
    Some(super::oncall::stamp(x - wmi_desktop_platform::utc_offset_minutes() as i64 * 60))
}
fn is_day(d: &str) -> bool {
    local_day(d, "00:00:00").is_some()
}

/// The list's query, as the web's: From is the start of its day, Through
/// the end of its day.
fn query(f: &Filter, cursor: &str) -> Vec<(&'static str, String)> {
    let mut q = vec![];
    for (k, v) in [("policy", &f.policy), ("repository", &f.repository), ("host", &f.host), ("provenance", &f.provenance)] {
        if !v.is_empty() {
            q.push((k, v.clone()));
        }
    }
    if let Some(x) = local_day(&f.from, "00:00:00") {
        q.push(("from", x));
    }
    if let Some(x) = local_day(&f.to, "00:00:00").and_then(|x| super::secs(&x)) {
        q.push(("to", super::oncall::stamp(x + DAY)));
    }
    if !cursor.is_empty() {
        q.push(("cursor", cursor.to_string()));
    }
    q
}

/// Opens the list on one policy (Policies' and the Overview's Snapshots).
pub fn start_with(policy: &str) {
    FILTER.with(|f| f.borrow_mut().policy = policy.to_string());
    SEEN.with(|x| *x.borrow_mut() = Some(policy.to_string()));
}

/// Takes the policy backups::snapshot_policy() names, once each time it
/// changes.
fn take_policy() {
    let p = super::backups::snapshot_policy();
    if SEEN.with(|x| x.borrow().as_deref() != Some(p.as_str())) {
        start_with(&p);
    }
}

fn named(v: wemanageit::Result<Value>) -> Result<Vec<Value>, String> {
    let mut v = v.map_err(|e| crate::pages::explain(&e))?;
    super::catalog::scrub(&mut v);
    if v.get("environments").is_some() {
        v = v["environments"].take();
    }
    Ok(v.as_array().cloned().unwrap_or_default())
}
fn pairs(list: &[Value]) -> Vec<(String, String)> {
    list.iter().map(|x| (s(x, "id").to_string(), s(x, "name").to_string())).collect()
}
/// The web's agentServers: Docker environments reached through the agent.
fn agent_servers(list: &[Value]) -> Vec<(String, String)> {
    pairs(&list.iter().filter(|x| s(x, "kind") == "docker" && s(x, "endpoint").starts_with("agent://")).cloned().collect::<Vec<_>>())
}

pub async fn fetch(client: &Client) -> wemanageit::Result<Data> {
    take_policy();
    MORE.with(|m| *m.borrow_mut() = (vec![], None));
    let q = query(&FILTER.with(|f| f.borrow().clone()), "");
    let q: Vec<(&str, &str)> = q.iter().map(|(k, v)| (*k, v.as_str())).collect();
    let (page, p, r, e) = tokio::join!(
        client.call("GET", "/api/backup-snapshots", &q, None),
        client.call("GET", "/api/backup-policies", &[], None),
        client.call("GET", "/api/backup-repositories", &[], None),
        client.call("GET", "/api/environments", &[], None),
    );
    let mut page = page?;
    super::catalog::scrub(&mut page);
    let mut d = Data { page, ..Default::default() };
    let mut errors = vec![];
    match (named(p), named(r)) {
        (Ok(p), Ok(r)) => {
            d.policies = pairs(&p);
            d.repositories = pairs(&r);
        }
        (Err(x), _) | (_, Err(x)) => errors.push(x),
    }
    match named(e) {
        Ok(e) => d.servers = agent_servers(&e),
        Err(x) => errors.push(x),
    }
    d.error = errors.join("\n");
    Ok(d)
}

// ---- The list ----

/// Every snapshot shown: the page's, then Load More's.
fn items(d: &Data) -> Vec<Value> {
    let mut all = d.page["items"].as_array().cloned().unwrap_or_default();
    MORE.with(|m| all.extend(m.borrow().0.iter().cloned()));
    all
}
fn next_cursor(d: &Data) -> String {
    MORE.with(|m| m.borrow().1.clone()).unwrap_or_else(|| s(&d.page, "nextCursor").to_string())
}

fn choice_row(label: &str, options: Vec<String>, pick: usize) -> crate::KRow {
    let mut r = row(vec![t(label)]);
    r.kind = 2;
    r.options = super::model(options.into_iter().map(Into::into).collect::<Vec<slint::SharedString>>());
    r.pick = pick as i32;
    r
}
fn date_row(label: &str, value: &str) -> crate::KRow {
    let mut r = row(vec![t(label).sub("yyyy-mm-dd").sub2(value)]);
    r.kind = 1;
    r
}

/// The filters' choices: "Any", then each (value, label).
fn filter_options(d: &Data) -> [Vec<(String, String)>; 4] {
    let any = || vec![(String::new(), "Any".to_string())];
    let mut p = any();
    p.extend(d.policies.iter().cloned());
    let mut r = any();
    r.extend(d.repositories.iter().cloned());
    let mut h = any();
    h.extend(strs(&d.page["hosts"]).into_iter().map(|x| (x.clone(), x)));
    [p, r, h, opts(&ORIGINS)]
}

fn icon(d: &str, label: String, off: bool) -> KIcon {
    KIcon { d: d.into(), label: label.into(), off }
}

/// One snapshot as the web's row.
fn snapshot_row(x: &Value, servers: bool) -> crate::KRow {
    let id8 = short(x);
    let tags = strs(&x["tags"]);
    let mut snap = t(id8.clone()).mono();
    if !tags.is_empty() {
        snap = snap.sub(tags.join(", ")).submono();
    }
    if x["hold"].is_object() {
        let h = &x["hold"];
        let until = if s(h, "expiresAt").is_empty() { String::new() } else { format!(" · until {}", date(s(h, "expiresAt"))) };
        snap.lines = super::model(vec![KLine { kind: 2, tone: 4, text: format!("Held: {}{until}", s(h, "reason")).into(), ..Default::default() }]);
    }
    let mut policy = t(crate::kube::dash(s(x, "policyName")));
    if !s(x, "source").is_empty() {
        let vol = if s(x, "volume").is_empty() { String::new() } else { format!(" · volume {}", s(x, "volume")) };
        policy = policy.sub(format!("{}{vol}", s(x, "source")));
    }
    let paths = strs(&x["paths"]);
    let mut path = t(paths.first().cloned().unwrap_or_default()).mono();
    if paths.len() > 1 {
        path = path.sub(format!("and {} more", paths.len() - 1));
    }
    let bytes = n(x, "bytes");
    let mut sz = t(if bytes > 0 { size(bytes) } else { "—".into() });
    if n(x, "files") > 0 {
        let added = if n(x, "added") > 0 { format!(", {} added", size(n(x, "added"))) } else { String::new() };
        sz = sz.sub(format!("{} files{added}", thousands(n(x, "files"))));
    }
    let origin = if s(x, "provenance") == "backup" {
        t("Backup run").tone(11)
    } else {
        let product = crate::nav::product();
        let by = if s(x, "recordedBy").is_empty() { product.as_str() } else { s(x, "recordedBy") };
        t("Imported").tone(14).sub(format!("by {by} {}", date(s(x, "recordedAt"))))
    };
    let tested = if x["lastTest"].is_object() {
        let passed = s(&x["lastTest"], "status") == "passed";
        t(if passed { "Restores" } else { "Test failed" }).tone(if passed { 11 } else { 13 }).sub(date(s(&x["lastTest"], "at")))
    } else {
        t("").sub("Not tested")
    };
    let detached = s(x, "repositoryId").is_empty();
    let off = detached || !servers;
    let held = x["hold"].is_object();
    let actions = KCell {
        icons: super::model(vec![
            icon(FLASK, format!("Test restoring {id8}"), off),
            icon(ROTATE, format!("Restore {id8}"), off),
            icon(FOLDER_OPEN, format!("Browse {id8}"), off),
            icon(if held { LOCK_OPEN } else { LOCK }, format!("{} {id8}", if held { "Release" } else { "Hold" }), s(x, "policyId").is_empty()),
            icon(TRASH, format!("Remove record of {id8}"), false),
        ]),
        ..Default::default()
    };
    row(vec![t(when(s(x, "time"))), snap, t(s(x, "repositoryName")), policy, t(s(x, "host")), path, sz, origin, tested, actions])
}

/// Draws the tab (owner "backup-snapshots").
pub fn draw(st: &AppState, d: &Data, meta: &str) {
    SHOWN.with(|x| *x.borrow_mut() = d.clone());
    let f = FILTER.with(|f| f.borrow().clone());
    let mut bands = vec![];
    let mut bar = sec("snap-bar", 11, "");
    bar.note =
        format!("Every snapshot {} knows of, in every repository: made by policies, or found in a repository and imported.", crate::nav::product()).into();
    bands.push(one(bar));

    let [p, r, h, o] = filter_options(d);
    let at = |list: &[(String, String)], v: &str| list.iter().position(|x| x.0 == v).unwrap_or(0);
    let labels = |list: &[(String, String)]| list.iter().map(|x| x.1.clone()).collect::<Vec<_>>();
    let mut grid = sec("snap-filter", 16, "");
    grid.rows = super::model(vec![
        choice_row("Policy", labels(&p), at(&p, &f.policy)),
        choice_row("Repository", labels(&r), at(&r, &f.repository)),
        choice_row("Host", labels(&h), at(&h, &f.host)),
        choice_row("Origin", labels(&o), at(&o, &f.provenance)),
        date_row("From", &f.from),
        date_row("Through", &f.to),
    ]);
    grid.widths = super::model(vec![0.0, 1.0, 2.0, 3.0, 4.0, 5.0]);
    bands.push(one(grid));

    if !d.error.is_empty() {
        bands.push(one(crate::kube::notice(&d.error, 3)));
    }
    let notice = NOTICE.with(|x| x.borrow().clone());
    if !notice.is_empty() {
        bands.push(one(crate::kube::notice(&notice, 0)));
    }
    for (i, x) in d.page["detached"].as_array().into_iter().flatten().enumerate() {
        // The web's tinted notice: the name bold, the path monospaced.
        let mut k = sec(&format!("snap-detached-{i}"), 20, "");
        k.rows = super::model(vec![row(vec![t(s(x, "name")), t(s(x, "url"))])]);
        k.note = format!(
            "was removed from {}. Its {} snapshots are kept here, and are still in the repository. To restore from them, add it again at the same location with its password and credentials.",
            crate::nav::product(),
            n(x, "snapshots")
        )
        .into();
        k.buttons = super::model(vec![crate::kube::act("snap-readd", &format!("Add {} Again", s(x, "name")), false)]);
        bands.push(one(k));
    }

    let all = items(d);
    if d.page.is_object() && all.is_empty() {
        let mut e = sec("snap-empty", 14, "No Snapshots");
        e.note = "Snapshots appear here after backups, and when a repository's catalog is synchronized or imported.".into();
        bands.push(one(e));
    }
    if !all.is_empty() {
        let servers = !d.servers.is_empty();
        let rows = all.iter().map(|x| snapshot_row(x, servers)).collect();
        bands.push(one(crate::kube::wide_table(
            sec("snap-list", 0, ""),
            &["TIME", "SNAPSHOT", "REPOSITORY", "POLICY", "HOST", "PATHS", "SIZE", "ORIGIN", "TESTED", "ACTIONS"],
            // The web's column widths in pixels; the table scrolls sideways.
            &[200.0, 410.0, 130.0, 220.0, 110.0, 260.0, 160.0, 150.0, 140.0, 230.0],
            rows,
        )));
    }
    if !next_cursor(d).is_empty() {
        let mut more = sec("snap-more", 11, "");
        more.buttons = super::model(vec![crate::kube::act("snap-more", "Load More", false)]);
        bands.push(one(more));
    }
    crate::panels::show(st, "backup-snapshots", meta, vec![], bands);
}

fn shown() -> Data {
    SHOWN.with(|x| x.borrow().clone())
}

/// A click: Add Again, Load More, or a row's icon buttons. Removing a
/// record is permanent: the browser does it.
pub fn act(app: &Rc<App>, sid: &str, id: &str, row: i32, item: i32) {
    let d = shown();
    match (sid, id) {
        (_, "snap-readd") => {
            let i = sid.strip_prefix("snap-detached-").and_then(|i| i.parse::<usize>().ok()).unwrap_or(0);
            if let Some(x) = d.page["detached"].get(i) {
                app.open_form(readd_form(x));
            }
        }
        (_, "snap-more") => load_more(app, &d),
        ("snap-list", "cell-icon") => {
            let Some(x) = usize::try_from(row).ok().and_then(|r| items(&d).get(r).cloned()) else { return };
            match item % 100 {
                0 => test_restore(app, &x),
                1 => app.open_form(restore_form(&x, &d.servers, None)),
                2 => open_browse(app, &x, &d.servers),
                3 => app.open_form(hold_form(&x)),
                4 => app.open_browser("/#Backups"),
                _ => {}
            }
        }
        _ => {}
    }
}

/// A filter's choice: read the list again, as the web's.
pub fn pick(app: &App, sid: &str, id: &str, i: i32) {
    if sid != "snap-filter" {
        return;
    }
    let lists = filter_options(&shown());
    let Some(k) = id.strip_prefix("row-").and_then(|k| k.parse::<usize>().ok()).filter(|k| *k < 4) else { return };
    let v = lists[k].get(i.max(0) as usize).map(|x| x.0.clone()).unwrap_or_default();
    FILTER.with(|f| {
        let mut f = f.borrow_mut();
        match k {
            0 => f.policy = v,
            1 => f.repository = v,
            2 => f.host = v,
            _ => f.provenance = v,
        }
    });
    app.ops_tab(2);
}

/// Typing a date: read again once it is a whole date, or empty.
pub fn edit(app: &App, sid: &str, row: i32, text: &str) {
    if sid != "snap-filter" || !(4..=5).contains(&row) {
        return;
    }
    FILTER.with(|f| {
        let mut f = f.borrow_mut();
        if row == 4 {
            f.from = text.trim().to_string();
        } else {
            f.to = text.trim().to_string();
        }
    });
    if text.trim().is_empty() || is_day(text) {
        app.ops_tab(2);
    }
}

fn load_more(app: &App, d: &Data) {
    let cursor = next_cursor(d);
    let Some(client) = app.client() else { return };
    let q = query(&FILTER.with(|f| f.borrow().clone()), &cursor);
    app.summary("Reading more snapshots…");
    app.rt.spawn(async move {
        let q2: Vec<(&str, &str)> = q.iter().map(|(k, v)| (*k, v.as_str())).collect();
        let r = client.call("GET", "/api/backup-snapshots", &q2, None).await;
        crate::on_ui(move |app, _| match r {
            Ok(mut v) => {
                super::catalog::scrub(&mut v);
                MORE.with(|m| {
                    let mut m = m.borrow_mut();
                    m.0.extend(v["items"].as_array().cloned().unwrap_or_default());
                    m.1 = Some(s(&v, "nextCursor").to_string());
                });
                app.summary("");
                app.render();
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

/// Test Restore: restores into a temporary directory, reads it back and
/// removes it; the execution shows.
fn test_restore(app: &App, x: &Value) {
    let Some(client) = app.client() else { return };
    let (id, id8) = (s(x, "id").to_string(), short(x));
    app.summary("Working…");
    app.rt.spawn(async move {
        let r = client.call("POST", &wemanageit::path("/api/backup-snapshots/{id}/restore-test", &[("id", &id)]), &[], Some(json!({}))).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => {
                app.summary(format!("Test restore of {id8} queued."));
                app.show_job(&super::backups::job(s(&v, "id"), &format!("Test restore {id8}")));
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

// ---- Hold and Release (HoldDialog) ----

fn hold_form(x: &Value) -> Form {
    let id8 = short(x);
    let held = x["hold"].is_object();
    let path = wemanageit::path("/api/backup-snapshots/{id}/hold", &[("id", s(x, "id"))]);
    let fields = if held {
        vec![]
    } else {
        vec![
            Field::text("reason", "Reason")
                .required()
                .hint("Recorded with your name in Activity.")
                .valid(|v| v.chars().count() <= 300, "At most 300 characters."),
            Field::text("", "Release automatically on")
                .placeholder("yyyy-mm-dd")
                .hint("Optional. Empty holds it until released.")
                .valid(is_day, "Enter a date as yyyy-mm-dd."),
        ]
    };
    let mut f = Form::new("bk-hold", &format!("{} {id8}", if held { "Release" } else { "Hold" }), if held { "DELETE" } else { "PUT" }, path, fields);
    f.intro = if held {
        let h = &x["hold"];
        format!("Held by {}: {}. Once released, the next run of {} may forget it under its retention.", s(h, "by"), s(h, "reason"), s(x, "policyName"))
    } else {
        format!(
            "Keeps this recovery point through {}'s retention in {} until you release it. Someone with the repository password can still delete it with restic directly; for that, use append-only or object-locked storage.",
            s(x, "policyName"),
            s(x, "repositoryName")
        )
    };
    f.submit = if held { "Release Hold" } else { "Hold Snapshot" }.into();
    f.done = if held { format!("Released {id8}.") } else { format!("Held {id8}.") };
    f.shape = |f, b| {
        if f.method == "DELETE" {
            *b = json!({});
            return;
        }
        let until = f.get("Release automatically on").map(|x| x.value.trim().to_string()).unwrap_or_default();
        b["expiresAt"] = local_day(&until, "23:59:59").map_or(Value::Null, Value::from);
    };
    f
}

// ---- Add Again (AddAgain) ----

fn readd_form(d: &Value) -> Form {
    let name = s(d, "name");
    READD.with(|x| *x.borrow_mut() = name.to_string());
    let mut legend = Field::new("", "Backend credentials", Kind::Note)
        .hint("Such as AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY, or RESTIC_REST_USERNAME and RESTIC_REST_PASSWORD.");
    legend.item = 6;
    let mut add = Field::new("", "", Kind::Note);
    add.button = "Add Variable".into();
    add.lead = "M5 12h14 M12 5v14";
    add.group = "var-add";
    let fields = vec![
        Field::text("", "Name").value(name).required(),
        Field::text("", "Location").value(s(d, "url")).hint("As restic names it.").required(),
        Field::new("", "Repository password", Kind::Secret).required(),
        legend,
        add,
    ];
    let mut f = Form::new("bk-readd", &format!("Add {name} again"), "POST", "/api/backup-repositories", fields);
    f.editing = false;
    f.intro = format!(
        "The repository's password and backend credentials were deleted with its record. Enter them again; the {} kept snapshots attach to it when the location matches. A repository of another kind (S3, SFTP, rclone) can also be added under Repositories, with the same location.",
        n(d, "snapshots")
    );
    f.submit = "Add Again".into();
    f.press = readd_press;
    f.shape = |f, b| *b = readd_body(f);
    f.answer = Some(|v| {
        let name = READD.with(|x| x.borrow().clone());
        let said = format!("{name} is back: {} snapshots are attached to it again.", n(v, "reattached"));
        NOTICE.with(|x| *x.borrow_mut() = said.clone());
        Ok(said)
    });
    f
}

/// The body the web's AddAgain sends: the password and variables go only
/// here, never to a log.
fn readd_body(f: &Form) -> Value {
    let get = |l: &str| f.get(l).map(|x| x.value.clone()).unwrap_or_default();
    let mut env = serde_json::Map::new();
    for (i, x) in f.fields.iter().enumerate() {
        if x.group == "var-name" && !x.value.trim().is_empty() {
            let v = f.fields.get(i + 1).filter(|v| v.group == "var-value").map(|v| v.value.clone()).unwrap_or_default();
            env.insert(x.value.trim().to_string(), json!(v));
        }
    }
    json!({"name": get("Name"), "kind": "restic", "url": get("Location"), "password": get("Repository password"), "env": env})
}

/// Add Variable and each variable's Remove, as the web's Variables.
fn readd_press(f: &mut Form, i: usize, _which: usize) {
    match f.fields.get(i).map(|x| x.group) {
        Some("var-add") => {
            let mut key = Field::text("", "").placeholder("NAME");
            key.inline = true;
            key.button = "Remove".into();
            key.group = "var-name";
            let mut value = Field::new("", "", Kind::Secret).placeholder("Value");
            value.inline = true;
            value.weight = 1.4;
            value.group = "var-value";
            f.fields.insert(i, value);
            f.fields.insert(i, key);
        }
        Some("var-name") => {
            f.fields.remove(i);
            if f.fields.get(i).is_some_and(|x| x.group == "var-value") {
                f.fields.remove(i);
            }
        }
        _ => {}
    }
    let mut k = 0;
    for x in f.fields.iter_mut() {
        if x.group == "var-name" {
            k += 1;
            x.label = format!("Variable {k} name");
        } else if x.group == "var-value" {
            x.label = format!("Variable {k} value");
        }
    }
}

// ---- Browse (BrowseDialog) ----

fn server_name(servers: &[(String, String)], id: &str) -> String {
    servers.iter().find(|x| x.0 == id).map(|x| x.1.clone()).unwrap_or_default()
}
fn through(host: &str, servers: &[(String, String)]) -> Vec<(String, String)> {
    let mut o = vec![(String::new(), format!("{host} (made this snapshot)"))];
    o.extend(servers.iter().cloned());
    o
}
fn cross_label(name: &str) -> String {
    format!("Let {name} read this repository: it receives the repository's credentials")
}
impl Browse {
    fn cross(&self) -> bool {
        !self.server.is_empty() && server_name(&self.servers, &self.server) != s(&self.snap, "host")
    }
    fn confirm(&self) -> String {
        if self.cross() && self.cross_ok {
            server_name(&self.servers, &self.server)
        } else {
            String::new()
        }
    }
    /// The crumbs: words, style and the directory each opens.
    fn crumbs(&self) -> Vec<(String, i32, Option<String>)> {
        let parts: Vec<&str> = self.dir.split('/').filter(|p| !p.is_empty()).collect();
        let mut out = vec![("/".to_string(), 20, Some("/".to_string()))];
        for (i, p) in parts.iter().enumerate() {
            if i > 0 {
                out.push(("/".into(), 4, None));
            }
            out.push((p.to_string(), 20, Some(format!("/{}", parts[..=i].join("/")))));
        }
        out
    }
}

fn browse_fields(b: &Browse) -> Vec<Field> {
    let host = s(&b.snap, "host");
    let mut server = Field::new("", "Read through", Kind::Select(through(host, &b.servers)));
    server.choose(&b.server);
    server.group = "server";
    let mut cross = Field::new("", &cross_label(&server_name(&b.servers, &b.server)), Kind::Check);
    cross.on = b.cross_ok;
    cross.hidden = !b.cross();
    cross.group = "cross";
    let mut out = vec![server, cross];
    if let Some(l) = &b.listing {
        out.push(note(&if l["origin"] == true {
            format!("Read through {}, which made this snapshot.", s(l, "server"))
        } else {
            format!("{host} made this snapshot; read through {} instead.", s(l, "server"))
        }));
    }
    let pieces: Vec<(String, i32)> = b.crumbs().into_iter().map(|c| (c.0, c.1)).collect();
    let refs: Vec<(&str, i32)> = pieces.iter().map(|p| (p.0.as_str(), p.1)).collect();
    let mut crumbs = Field::line("", &refs);
    crumbs.group = "crumbs";
    out.push(crumbs);
    if b.dir != "/" {
        let mut dir = Field::new("", "", Kind::Note);
        dir.button = "Download as ZIP".into();
        dir.button2 = "Restore This Directory".into();
        dir.lead = DOWNLOAD;
        dir.lead2 = ROTATE;
        // Flat and at the right, as the web's.
        dir.pressed = -3;
        dir.group = "dirbtn";
        out.push(dir);
    }
    if b.busy {
        out.push(note("Reading the snapshot…"));
    }
    if let (Some(l), false) = (&b.listing, b.busy) {
        let entries = l["entries"].as_array().cloned().unwrap_or_default();
        if entries.is_empty() {
            out.push(note("Empty directory"));
        }
        // The web's table: a folder's name opens it, the icon downloads
        // (a folder as ZIP); a link has neither.
        let mut table = Field::new("", "", Kind::Note);
        table.table_head = ["NAME", "SIZE", "MODIFIED", "MODE", "OWNER", "ACTIONS"].map(String::from).to_vec();
        table.table_button = "Download".into();
        table.table_icon = DOWNLOAD.into();
        // The mode column is monospaced.
        table.rows = 1 << 3;
        table.group = "entry";
        for e in &entries {
            let kind = s(e, "type");
            let owner = format!(
                "{}:{}",
                if s(e, "user").is_empty() { n(e, "uid").to_string() } else { s(e, "user").to_string() },
                if s(e, "group").is_empty() { n(e, "gid").to_string() } else { s(e, "group").to_string() }
            );
            let sz = if kind == "file" { size(n(e, "size")) } else { "—".into() };
            let modified = if s(e, "modTime").is_empty() { String::new() } else { when(s(e, "modTime")) };
            table.table.push(vec![s(e, "name").to_string(), sz, modified, s(e, "mode").to_string(), owner, String::new()]);
            let link = if s(e, "link").is_empty() { String::new() } else { format!("→ {}", s(e, "link")) };
            table.table_details.push(vec![link, String::new(), String::new(), String::new(), String::new(), String::new()]);
            table.table_marks.push(match kind {
                "dir" => 1 | 4,
                "file" => 8,
                _ => 2 | 8,
            });
        }
        if !entries.is_empty() {
            out.push(table);
        }
        if l["truncated"] == true {
            out.push(note(&format!("Showing the first {} entries.", entries.len())));
        }
    }
    out
}

fn browse_form(b: &Browse) -> Form {
    let mut f = Form::new("bk-browse", &format!("Browse {}", short(&b.snap)), "GET", "", browse_fields(b));
    f.wide = true;
    f.submit = String::new();
    // The X closes it, as the web's; no Close button under the list.
    f.cancel = String::new();
    f.error = b.error.clone();
    f.act = Some(browse_act);
    f.watch = Some(browse_watch);
    f
}

fn is_browse(f: &Form) -> bool {
    f.title.starts_with("Browse ") && f.path.is_empty()
}

/// Shows the state in the open Browse dialog.
fn browse_paint(app: &App) {
    let b = BROWSE.with(|x| x.borrow().clone());
    {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut().filter(|f| is_browse(f)) else { return };
        f.fields = browse_fields(&b);
        f.error = b.error.clone();
    }
    app.form_paint(true);
}

fn open_browse(app: &App, x: &Value, servers: &[(String, String)]) {
    let b = Browse { snap: x.clone(), servers: servers.to_vec(), dir: "/".into(), ..Default::default() };
    BROWSE.with(|x| *x.borrow_mut() = b.clone());
    app.open_form(browse_form(&b));
    browse_load(app);
}

/// Lists the directory, unless another Server waits for its tick.
fn browse_load(app: &App) {
    let b = BROWSE.with(|x| x.borrow().clone());
    if b.cross() && !b.cross_ok {
        BROWSE.with(|x| x.borrow_mut().listing = None);
        return browse_paint(app);
    }
    let Some(client) = app.client() else { return };
    BROWSE.with(|x| {
        let mut x = x.borrow_mut();
        x.busy = true;
        x.error.clear();
    });
    browse_paint(app);
    let mut q = vec![("path", b.dir.clone())];
    if !b.server.is_empty() {
        q.push(("environmentId", b.server.clone()));
    }
    if !b.confirm().is_empty() {
        q.push(("confirmServer", b.confirm()));
    }
    let id = s(&b.snap, "id").to_string();
    let asked = (id.clone(), b.dir.clone(), b.server.clone(), b.cross_ok);
    app.rt.spawn(async move {
        let q2: Vec<(&str, &str)> = q.iter().map(|(k, v)| (*k, v.as_str())).collect();
        let r = client.call("GET", &wemanageit::path("/api/backup-snapshots/{id}/browse", &[("id", &id)]), &q2, None).await;
        crate::on_ui(move |app, _| {
            let current = BROWSE.with(|x| {
                let mut x = x.borrow_mut();
                if (s(&x.snap, "id").to_string(), x.dir.clone(), x.server.clone(), x.cross_ok) != asked {
                    return false;
                }
                x.busy = false;
                match r {
                    Ok(mut v) => {
                        super::catalog::scrub(&mut v);
                        x.listing = Some(v);
                    }
                    Err(e) => x.error = crate::pages::explain(&e),
                }
                true
            });
            if current {
                browse_paint(app);
            }
        });
    });
}

/// The Server or its tick changed: list again.
fn browse_watch(app: &App) {
    let chosen = app.form.borrow().as_ref().filter(|f| is_browse(f)).map(|f| {
        let server = f.fields.iter().find(|x| x.group == "server").map(|x| x.choice().to_string()).unwrap_or_default();
        let on = f.fields.iter().find(|x| x.group == "cross").is_some_and(|x| x.on);
        (server, on)
    });
    let Some((server, on)) = chosen else { return };
    let changed = BROWSE.with(|x| {
        let mut x = x.borrow_mut();
        if x.server != server {
            x.server = server;
            x.cross_ok = false;
            true
        } else if x.cross_ok != on {
            x.cross_ok = on;
            true
        } else {
            false
        }
    });
    if changed {
        browse_load(app);
    }
}

/// A crumb, Download, Restore This Directory, or a row's folder link or
/// download icon.
fn browse_act(app: &App, i: usize, which: usize) {
    let group = {
        let slot = app.form.borrow();
        let Some(f) = slot.as_ref() else { return };
        f.fields.get(i).map(|x| x.group).unwrap_or("")
    };
    let b = BROWSE.with(|x| x.borrow().clone());
    let open = |dir: String| {
        BROWSE.with(|x| x.borrow_mut().dir = dir);
        browse_load(app);
    };
    match group {
        "crumbs" => {
            if let Some(Some(dir)) = b.crumbs().get(which).map(|c| c.2.clone()) {
                open(dir);
            }
        }
        "dirbtn" if which == 0 => download(app, &b, &b.dir, true),
        "dirbtn" => {
            let servers = b.servers.clone();
            app.close_form();
            app.open_form(restore_form(&b.snap, &servers, Some(&b.dir)));
        }
        // 100 + the row downloads it, 200 + the row opens a folder.
        "entry" => {
            let Some(e) = b.listing.as_ref().and_then(|l| l["entries"].get(which % 100)).cloned() else { return };
            let path = s(&e, "path").to_string();
            match (s(&e, "type"), which / 100) {
                ("dir", 2) => open(path),
                ("dir", 1) => download(app, &b, &path, true),
                ("file", 1) => download(app, &b, &path, false),
                _ => {}
            }
        }
        _ => {}
    }
}

/// Downloads a file, or a directory as ZIP: a single-use ticket, then the
/// file it names, saved to Downloads.
fn download(app: &App, b: &Browse, path: &str, archive: bool) {
    let Some(client) = app.client() else { return };
    let id = s(&b.snap, "id").to_string();
    let body = json!({"path": path, "archive": archive, "environmentId": b.server, "confirmServer": b.confirm()});
    app.summary("Downloading…");
    app.rt.spawn(async move {
        let result = async {
            let ticket = client.call("POST", &wemanageit::path("/api/backup-snapshots/{id}/download", &[("id", &id)]), &[], Some(body)).await?;
            let bytes = client.download(s(&ticket, "url"), &[]).await?;
            Ok::<_, wemanageit::Error>((s(&ticket, "filename").to_string(), bytes))
        }
        .await;
        crate::on_ui(move |app, _| match result {
            Ok((name, bytes)) => match wmi_desktop_platform::save_download(if name.is_empty() { "snapshot-download" } else { &name }, &bytes) {
                Ok(saved) => app.summary(format!("Saved {saved} to Downloads.")),
                Err(e) => app.summary(format!("Not saved: {e}")),
            },
            Err(e) => {
                let said = crate::pages::explain(&e);
                BROWSE.with(|x| x.borrow_mut().error = said.clone());
                browse_paint(app);
                app.summary(format!("Not saved: {said}"));
            }
        });
    });
}

// ---- Restore (ReviewedRestore) ----

/// The steps line: done and later steps muted, the current one bold.
fn steps(current: usize) -> Field {
    let words: Vec<String> = STEPS.iter().enumerate().map(|(i, w)| format!("{}  {w}", i + 1)).collect();
    let pieces: Vec<(&str, i32)> = words.iter().enumerate().map(|(i, w)| (w.as_str(), if i == current { 1 } else { 4 })).collect();
    Field::line("", &pieces)
}

fn facts(heads: &[&str], values: Vec<String>) -> Field {
    let mut x = Field::new("", "", Kind::Note);
    x.item = 10;
    x.table_head = heads.iter().map(|h| h.to_string()).collect();
    x.table = vec![values];
    x
}

/// Restore for a snapshot read elsewhere (WeRecoverIt's Server page), as
/// the Snapshots tab's Restore.
pub(crate) fn restore_point(x: &Value, servers: &[(String, String)]) -> Form {
    restore_form(x, servers, None)
}

fn restore_form(x: &Value, servers: &[(String, String)], path: Option<&str>) -> Form {
    let id8 = short(x);
    let host = s(x, "host");
    let mut fields = vec![steps(0)];
    fields.push(facts(
        &["Snapshot", "Taken", "From", "Repository", "Policy", "Size"],
        vec![
            id8.clone(),
            when(s(x, "time")),
            host.to_string(),
            s(x, "repositoryName").to_string(),
            if s(x, "policyName").is_empty() { "Not from a policy".into() } else { s(x, "policyName").to_string() },
            format!("{} · {} files", size(n(x, "bytes")), thousands(n(x, "files"))),
        ],
    ));
    let mut what = Field::new("", "What", Kind::Note);
    what.group = "what";
    let mut whole = Field::new("what", "", Kind::Radio(opts(&[("whole", "The whole snapshot"), ("selected", "Selected files and directories")])));
    whole.group = "what";
    if path.is_some() {
        whole.choose("selected");
    }
    let mut paths = Field::new("paths", "Paths in the snapshot", Kind::Lines)
        .value(path.unwrap_or(""))
        .hint("One per line, as Browse shows them, such as /srv/app/config.yml.");
    paths.rows = 3;
    paths.group = "what";
    let mut target = Field::new("", "Target", Kind::Note);
    target.group = "target";
    let mut dest = Field::new(
        "destination",
        "",
        Kind::Radio(opts(&[
            ("directory", "Isolated: into another directory, empty or new (recommended for drills; live data is untouched)"),
            ("original", "In place: back to the original location (overwrites live data; you confirm by typing the snapshot ID)"),
        ])),
    );
    dest.group = "target";
    let mut dir = Field::text("target", "Directory on the Server").required();
    dir.group = "target";
    let mut over = Field::new("overwrite", "Existing files", Kind::Select(opts(&OVERWRITE)));
    over.group = "target";
    let mut through_f = Field::new("environmentId", "Restore through", Kind::Select(through(host, servers)))
        .hint("By default the Server that made the snapshot, which must be online. Another Server receives the repository's credentials.");
    through_f.group = "server";
    let mut cross = Field::new("", "", Kind::Check);
    cross.group = "cross";
    fields.extend([what, whole, paths, target, dest, dir, over, through_f, cross]);
    let mut f = Form::new("bk-restore", &format!("Restore {id8}"), "POST", "/api/backup-restores/plan", fields);
    f.editing = false;
    f.wide = true;
    f.submit = "Review Restore".into();
    f.data = json!({"step": 0, "host": host, "servers": servers.iter().map(|x| json!([x.0, x.1])).collect::<Vec<_>>()});
    f.adjust = restore_adjust;
    f.shape = restore_shape;
    f.ready = restore_ready;
    f.local = Some(restore_local);
    f.act = Some(restore_act);
    RESTORE.with(|r| *r.borrow_mut() = Restore { snap: x.clone(), ..Default::default() });
    f
}

fn chosen(f: &Form, key: &str) -> String {
    f.fields.iter().find(|x| x.key == key).map(|x| x.choice().to_string()).unwrap_or_default()
}

/// The first step: what shows for the choices, the cross-Server tick, and
/// the fieldsets' frames round what shows.
fn restore_adjust(f: &mut Form) {
    if f.data["step"] != 0 {
        return;
    }
    let selected = chosen(f, "what") == "selected";
    let original = chosen(f, "destination") == "original";
    let server = chosen(f, "environmentId");
    let name = f.data["servers"]
        .as_array()
        .into_iter()
        .flatten()
        .find(|x| x[0] == server.as_str())
        .map(|x| x[1].as_str().unwrap_or("").to_string())
        .unwrap_or_default();
    let cross = !server.is_empty() && name != s(&f.data, "host");
    for x in f.fields.iter_mut() {
        match x.key {
            "paths" => x.hidden = !selected,
            "target" => x.hidden = original,
            "overwrite" => x.hidden = !original,
            _ => {}
        }
        if x.group == "cross" {
            x.hidden = !cross;
            x.label = cross_label(&name);
            if !cross {
                x.on = false;
            }
        }
    }
    for group in ["what", "target"] {
        let shown: Vec<usize> = f.fields.iter().enumerate().filter(|(_, x)| x.group == group && !x.hidden).map(|(i, _)| i).collect();
        for (k, i) in shown.iter().enumerate() {
            f.fields[*i].frame = if k == 0 {
                1
            } else if k + 1 == shown.len() {
                3
            } else {
                2
            };
        }
    }
}

/// The plan request, or the run's once reviewed.
fn restore_shape(f: &Form, b: &mut Value) {
    if f.data["step"] == 1 {
        let confirm = f.fields.iter().find(|x| x.group == "confirm").map(|x| x.value.trim().to_string()).unwrap_or_default();
        let digest = RESTORE.with(|r| r.borrow().plan.as_ref().map(|p| s(p, "digest").to_string()).unwrap_or_default());
        *b = json!({"digest": digest, "confirm": confirm});
        return;
    }
    let selected = chosen(f, "what") == "selected";
    let paths: Vec<String> = if selected {
        f.get("paths").map(|x| x.value.lines().map(str::trim).filter(|l| !l.is_empty()).map(String::from).collect()).unwrap_or_default()
    } else {
        vec![]
    };
    let server = chosen(f, "environmentId");
    let cross = f.fields.iter().find(|x| x.group == "cross").filter(|x| !x.hidden && x.on);
    let confirm_server = match cross {
        Some(_) => f.data["servers"]
            .as_array()
            .into_iter()
            .flatten()
            .find(|x| x[0] == server.as_str())
            .map(|x| x[1].as_str().unwrap_or("").to_string())
            .unwrap_or_default(),
        None => String::new(),
    };
    let snap = RESTORE.with(|r| s(&r.borrow().snap, "id").to_string());
    *b = json!({
        "snapshotId": snap,
        "paths": paths,
        "destination": chosen(f, "destination"),
        "target": f.get("target").map(|x| x.value.clone()).unwrap_or_default(),
        "overwrite": chosen(f, "overwrite"),
        "environmentId": server,
        "confirmServer": confirm_server,
    });
}

/// Restore waits for the typed confirmation, and for a path not skipped.
fn restore_ready(f: &Form) -> bool {
    if f.data["step"] != 1 {
        return true;
    }
    let Some(plan) = RESTORE.with(|r| r.borrow().plan.clone()) else { return false };
    let typed = f.fields.iter().find(|x| x.group == "confirm").map(|x| x.value.trim().to_string()).unwrap_or_default();
    let sources = plan["sources"].as_array().cloned().unwrap_or_default();
    let all_skipped = !sources.is_empty() && sources.iter().all(|x| s(x, "status") == "skipped");
    (s(&plan, "confirm").is_empty() || typed == s(&plan, "confirm")) && !all_skipped
}

/// The review: what the plan restores, overwrites and skips.
fn review_fields(snap: &Value, plan: &Value) -> Vec<Field> {
    let paths = strs(&plan["paths"]);
    let server = s(plan, "server");
    let mut what = if s(plan, "destination") == "original" {
        format!("Restores {} back where {} on {server}.", paths.join(", "), if paths.len() == 1 { "it was" } else { "they were" })
    } else {
        format!("Restores {} into {} on {server}.", if paths.is_empty() { "the whole snapshot".to_string() } else { paths.join(", ") }, s(plan, "target"))
    };
    what += &if plan["origin"] == true {
        " That Server made this snapshot.".to_string()
    } else {
        format!(" {} made this snapshot; {server} reads it instead.", s(snap, "host"))
    };
    let p = &plan["plan"];
    let mut out = vec![steps(2), note(&what)];
    out.push(facts(
        &["New", "Overwritten", "Unchanged", "Written"],
        vec![n(p, "restored").to_string(), n(p, "updated").to_string(), n(p, "unchanged").to_string(), size(n(p, "bytes"))],
    ));
    let sources = plan["sources"].as_array().cloned().unwrap_or_default();
    let skipped = sources.iter().filter(|x| s(x, "status") == "skipped").count();
    if skipped > 0 {
        out.push(note(&format!(
            "{skipped} of {} paths will be skipped. Restoring them in place while containers use them could corrupt their data: stop the containers, plan the restore again, then start them.",
            sources.len()
        )));
        let mut t = Field::new("", "", Kind::Note);
        t.table_head = vec!["PATH".into(), "RESULT".into()];
        t.badge_col = 1;
        t.rows = 1;
        for x in &sources {
            let skip = s(x, "status") == "skipped";
            t.table.push(vec![s(x, "path").to_string(), if skip { "Skipped" } else { "Restored" }.into()]);
            t.table_tones.push(if skip { 2 } else { 1 });
            t.table_notes.push(s(x, "reason").to_string());
        }
        out.push(t);
    }
    let changes = p["items"].as_array().cloned().unwrap_or_default();
    if !changes.is_empty() {
        let mut t = Field::new("", "", Kind::Note);
        t.table_head = vec!["ACTION".into(), "PATH".into(), "SIZE".into()];
        t.badge_col = 0;
        t.rows = 2;
        for x in &changes {
            let over = s(x, "action") == "updated";
            t.table.push(vec![
                if over { "Overwrite" } else { "New" }.into(),
                s(x, "path").to_string(),
                if n(x, "size") > 0 { size(n(x, "size")) } else { "—".into() },
            ]);
            t.table_tones.push(if over { 2 } else { 1 });
        }
        out.push(t);
        if p["truncated"] == true {
            out.push(note(&format!("Showing the first {} changes.", changes.len())));
        }
    }
    let integrity = if snap["lastTest"].is_object() {
        format!("Last restore test {}, {}", s(&snap["lastTest"], "status"), when(s(&snap["lastTest"], "at")))
    } else {
        "Not restore-tested; the repository's own check is on Repositories".into()
    };
    out.push(facts(
        &["Repository integrity", "Application validation"],
        vec![integrity, "Not part of a restore. Afterwards, check the application, or run a restore test with recovery checks on this snapshot.".into()],
    ));
    out.push(note(
        "When it runs, the restore plans again first, and stops without writing anything if the destination or the snapshot changed since this review.",
    ));
    let confirm = s(plan, "confirm");
    if !confirm.is_empty() {
        let label = if plan["origin"] == true {
            format!("Type {confirm} to restore over the original location")
        } else {
            format!("Type {confirm} to restore onto {server}, which did not make this snapshot")
        };
        let mut c = Field::text("", &label);
        c.group = "confirm";
        out.push(c);
    }
    let mut back = Field::new("", "", Kind::Note);
    back.button = "Back".into();
    back.group = "back";
    out.push(back);
    out
}

/// Turns the open dialog into the review of this plan.
fn to_review(f: &mut Form, plan: Value) {
    let snap = RESTORE.with(|r| r.borrow().snap.clone());
    RESTORE.with(|r| {
        let mut r = r.borrow_mut();
        r.saved = std::mem::take(&mut f.fields);
        r.plan = Some(plan.clone());
    });
    f.fields = review_fields(&snap, &plan);
    f.title = format!("Review the restore of {}", short(&snap));
    f.submit = "Restore".into();
    f.lead = ROTATE;
    f.danger = s(&plan, "destination") == "original";
    f.data["step"] = json!(1);
    f.error.clear();
}

/// Review Restore plans on the server; Restore runs the reviewed plan.
fn restore_local(app: &App, body: Value) {
    let Some(client) = app.client() else { return };
    let plan = RESTORE.with(|r| r.borrow().plan.clone());
    if let Some(f) = app.form.borrow_mut().as_mut() {
        f.busy = true;
        if plan.is_none() {
            f.submit = "Planning…".into();
        }
    }
    app.form_paint(true);
    app.rt.spawn(async move {
        match plan {
            None => {
                let r = client.call("POST", "/api/backup-restores/plan", &[], Some(body)).await;
                crate::on_ui(move |app, _| {
                    if let Some(f) = app.form.borrow_mut().as_mut() {
                        f.busy = false;
                        f.submit = "Review Restore".into();
                        match r {
                            Ok(mut p) => {
                                super::catalog::scrub(&mut p);
                                to_review(f, p);
                            }
                            Err(e) => f.error = crate::pages::explain(&e),
                        }
                    }
                    app.form_paint(true);
                });
            }
            Some(p) => {
                let path = wemanageit::path("/api/backup-restores/{id}/run", &[("id", s(&p, "id"))]);
                let r = client.call("POST", &path, &[], Some(body)).await;
                crate::on_ui(move |app, _| match r {
                    Ok(v) => {
                        let id8 = RESTORE.with(|r| short(&r.borrow().snap));
                        app.close_form();
                        app.summary(format!("Restore of {id8} queued."));
                        app.show_job(&super::backups::job(s(&v, "id"), &format!("Restore {id8}")));
                    }
                    Err(e) => {
                        if let Some(f) = app.form.borrow_mut().as_mut() {
                            f.busy = false;
                            f.error = crate::pages::explain(&e);
                        }
                        app.form_paint(true);
                    }
                });
            }
        }
    });
}

/// Back: the first step again, as it was.
fn restore_act(app: &App, i: usize, _which: usize) {
    {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        if f.fields.get(i).map(|x| x.group) != Some("back") {
            return;
        }
        let (snap, saved) = RESTORE.with(|r| {
            let mut r = r.borrow_mut();
            r.plan = None;
            (r.snap.clone(), std::mem::take(&mut r.saved))
        });
        f.fields = saved;
        f.title = format!("Restore {}", short(&snap));
        f.submit = "Review Restore".into();
        f.lead = "";
        f.danger = false;
        f.data["step"] = json!(0);
        f.error.clear();
        (f.adjust)(f);
    }
    app.form_paint(true);
}

// ---- The web harness ----

const GIB: f64 = 1_073_741_824.0;

fn hex(x: &str) -> String {
    format!("{x}4e7a1c90b2d35f68a0c1e2d3b4f5a6978877665544332211").chars().take(64).collect()
}

/// The harness's /backup-snapshots, policies, repositories and Servers.
fn demo_data() -> Data {
    let now = super::now();
    let ago = |x: i64| super::oncall::stamp(now - x);
    let repos = [("br1", "nas-local", "/srv/backups/restic"), ("br2", "B2 offsite", "s3:https://s3.us-west-004.backblazeb2.com/acme-home-backups/servers")];
    let pols = [("bp1", "Media library"), ("bp2", "App databases"), ("bp3", "Docker volumes")];
    #[allow(clippy::too_many_arguments)]
    let snap = |id: &str,
                sha: &str,
                repo: &str,
                policy: &str,
                host: &str,
                paths: &[&str],
                tags: &[&str],
                bytes: f64,
                files: i64,
                added: i64,
                time: i64,
                extra: Value| {
        let r = repos.iter().find(|x| x.0 == repo).copied().unwrap_or(("", "", ""));
        let pol = pols.iter().find(|x| x.0 == policy).map_or("", |x| x.1);
        let mut v = json!({"id": id, "snapshot": hex(sha), "repositoryId": repo, "repositoryName": r.1, "repositoryUrl": r.2, "time": ago(time), "host": host,
            "paths": paths, "tags": tags, "bytes": bytes.round() as i64, "files": files, "added": added, "policyId": policy, "policyName": pol, "source": "", "volume": "",
            "runId": "", "jobId": "", "provenance": "backup", "recordedBy": "", "recordedAt": ago(time), "lastTest": null});
        if let (Some(o), Some(e)) = (v.as_object_mut(), extra.as_object()) {
            o.extend(e.clone());
        }
        v
    };
    const H: i64 = 3600;
    let items = vec![
        snap(
            "sn1",
            "9f2c41ab",
            "br1",
            "bp1",
            "nas-01",
            &["/srv/media/library", "/srv/media/photos"],
            &["wmi", "media"],
            3.2 * GIB,
            18420,
            512_000_000,
            5 * H,
            json!({"source": "media", "runId": "r11", "jobId": "jb-r11", "lastTest": {"status": "passed", "at": ago(8 * DAY)}}),
        ),
        snap(
            "sn2",
            "c71e09d4",
            "br2",
            "bp1",
            "nas-01",
            &["/srv/media/library", "/srv/media/photos"],
            &["wmi", "media"],
            3.2 * GIB,
            18420,
            512_000_000,
            5 * H - 400,
            json!({"source": "media", "runId": "r11", "jobId": "jb-r11"}),
        ),
        snap(
            "sn3",
            "5ad08e3f",
            "br1",
            "bp1",
            "nas-01",
            &["/var/lib/docker/volumes/media_config/_data"],
            &["wmi", "container"],
            2.1 * GIB,
            3410,
            41_000_000,
            5 * H - 120,
            json!({"source": "jellyfin", "volume": "media_config", "lastTest": {"status": "passed", "at": ago(2 * DAY)}}),
        ),
        snap(
            "sn4",
            "e83b2c17",
            "br2",
            "bp2",
            "media-02",
            &["/var/lib/docker/volumes/redis_data/_data"],
            &["wmi", "volume"],
            412_000_000.0,
            6,
            36_000_000,
            72 * H,
            json!({"source": "redis", "volume": "redis_data", "hold": {"reason": "Before the Redis 7.4 upgrade", "by": "kim", "expiresAt": super::oncall::stamp(now + 21 * DAY)}}),
        ),
        snap(
            "sn5",
            "0b4f6a92",
            "br1",
            "bp3",
            "nas-01",
            &["/var/lib/docker/volumes/media_config/_data", "/var/lib/docker/volumes/paperless_data/_data", "/var/lib/docker/volumes/vaultwarden_data/_data"],
            &["wmi", "volumes"],
            6.4 * GIB,
            51230,
            88_000_000,
            26 * H,
            json!({"source": "volumes", "runId": "r31", "jobId": "jb-r31", "lastTest": {"status": "failed", "at": ago(DAY)}}),
        ),
        snap(
            "sn6",
            "71d2e5c0",
            "br2",
            "",
            "media-02",
            &["/srv/app/postgres"],
            &[],
            1.1 * GIB,
            1288,
            0,
            175 * DAY,
            json!({"provenance": "imported", "recordedBy": "kyle", "recordedAt": ago(170 * DAY)}),
        ),
    ];
    Data {
        page: json!({"items": items, "nextCursor": "", "hosts": ["media-02", "nas-01"], "detached": [{"key": "usb", "name": "usb-archive", "url": "/mnt/usb-archive/restic", "snapshots": 14}]}),
        policies: pols.iter().map(|x| (x.0.to_string(), x.1.to_string())).collect(),
        repositories: repos.iter().map(|x| (x.0.to_string(), x.1.to_string())).collect(),
        servers: vec![("e1".into(), "nas-01".into()), ("e2".into(), "media-02".into())],
        error: String::new(),
    }
}

/// The harness's listing of a directory of sn1.
fn demo_listing(dir: &str) -> Value {
    let now = super::now();
    let d = |name: &str, kind: &str, size: i64, mode: &str, age: i64| {
        json!({"name": name, "type": kind, "path": format!("{}/{name}", if dir == "/" { "" } else { dir }), "size": size, "mode": mode,
            "modTime": super::oncall::stamp(now - age), "uid": 1000, "gid": 1000, "user": "media", "group": "media"})
    };
    let entries = match dir {
        "/" => vec![d("srv", "dir", 0, "drwxr-xr-x", 30 * DAY)],
        "/srv" => vec![d("media", "dir", 0, "drwxr-xr-x", 2 * DAY)],
        "/srv/media" => vec![d("library", "dir", 0, "drwxr-xr-x", 6 * 3600), d("photos", "dir", 0, "drwxr-xr-x", DAY)],
        _ => {
            let mut e = vec![
                d("Films", "dir", 0, "drwxr-xr-x", 3 * DAY),
                d("Series", "dir", 0, "drwxr-xr-x", 6 * 3600),
                d("library.db", "file", 184_549_376, "-rw-r--r--", 6 * 3600),
                d("README.txt", "file", 2140, "-rw-r--r--", 90 * DAY),
                d("current", "symlink", 0, "lrwxrwxrwx", 9 * DAY),
            ];
            e[4]["link"] = json!("Series/2026");
            e
        }
    };
    json!({"id": "sn1", "path": dir, "server": "nas-01", "environmentId": "e1", "origin": true, "host": "nas-01", "truncated": false, "entries": entries})
}

/// The harness's restore plan.
fn demo_plan() -> Value {
    json!({"id": "pl1", "snapshot": hex("9f2c41ab"), "repository": "nas-local", "server": "nas-01", "origin": true, "destination": "directory", "target": "/srv/restore",
        "paths": ["/srv/media/library"], "overwrite": "if-changed", "digest": format!("sha256:{}", hex("aa")), "confirm": "9f2c41ab",
        "sources": [{"path": "/srv/media/library", "status": "ok"}],
        "plan": {"restored": 18210, "updated": 0, "unchanged": 0, "bytes": (3.1 * GIB) as i64,
            "items": [{"action": "restore", "path": "/srv/restore/srv/media/library/library.db", "size": 184_549_376}, {"action": "restore", "path": "/srv/restore/srv/media/library/README.txt", "size": 2140}], "truncated": true}})
}

/// The web harness's snapshots, for screenshots; `which` names a dialog
/// demo_after opens over them.
pub fn demo(_st: &AppState, _which: &str) -> Data {
    FILTER.with(|f| *f.borrow_mut() = Filter::default());
    SEEN.with(|x| *x.borrow_mut() = Some(super::backups::snapshot_policy()));
    MORE.with(|m| *m.borrow_mut() = (vec![], None));
    NOTICE.with(|x| x.borrow_mut().clear());
    demo_data()
}

/// After the demo tab is drawn: opens what `which` names: "restore"
/// (Restore 9f2c41ab), "review" (its review), "browse" (Browse 9f2c41ab
/// in /srv/media/library), "hold" (Hold 9f2c41ab), "release" (Release
/// e83b2c17) or "readd" (Add usb-archive again).
pub fn demo_after(st: &AppState, which: &str) {
    let d = demo_data();
    let list = items(&d);
    let (sn1, sn4) = (&list[0], &list[3]);
    let mut f = match which {
        "restore" => restore_form(sn1, &d.servers, None),
        "review" => {
            let mut f = restore_form(sn1, &d.servers, None);
            (f.adjust)(&mut f);
            to_review(&mut f, demo_plan());
            f
        }
        "browse" => {
            let dir = "/srv/media/library";
            let b = Browse { snap: sn1.clone(), servers: d.servers.clone(), dir: dir.into(), listing: Some(demo_listing(dir)), ..Default::default() };
            BROWSE.with(|x| *x.borrow_mut() = b.clone());
            browse_form(&b)
        }
        "hold" => hold_form(sn1),
        "release" => hold_form(sn4),
        "readd" => readd_form(&d.page["detached"][0]),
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
    fn queries_as_the_web() {
        let f = Filter { policy: "bp1".into(), provenance: "imported".into(), from: "2026-11-01".into(), to: "2026-11-02".into(), ..Default::default() };
        let q = query(&f, "c9");
        let keys: Vec<&str> = q.iter().map(|x| x.0).collect();
        assert_eq!(keys, ["policy", "provenance", "from", "to", "cursor"]);
        let (from, to) = (super::super::secs(&q[2].1).unwrap(), super::super::secs(&q[3].1).unwrap());
        assert_eq!(to - from, 2 * DAY);
        assert!(query(&Filter { from: "2026-1-1".into(), ..Default::default() }, "").is_empty());
        assert_eq!(thousands(18420), "18,420");
    }

    #[test]
    fn rows_read_as_the_web() {
        let d = demo_data();
        let list = items(&d);
        let r = snapshot_row(&list[3], true);
        let cells: Vec<KCell> = slint::Model::iter(&r.cells).collect();
        assert_eq!(cells[1].text, "e83b2c17");
        assert_eq!(cells[1].sub, "wmi, volume");
        assert!(slint::Model::row_data(&cells[1].lines, 0).unwrap().text.starts_with("Held: Before the Redis 7.4 upgrade · until "));
        assert_eq!(cells[3].sub, "redis · volume redis_data");
        assert_eq!(cells[6].sub, "6 files, 34.3 MiB added");
        let icons: Vec<KIcon> = slint::Model::iter(&cells[9].icons).collect();
        assert_eq!(icons[3].label, "Release e83b2c17");
        let imported: Vec<KCell> = slint::Model::iter(&snapshot_row(&list[5], true).cells).collect();
        assert_eq!((imported[3].text.as_str(), imported[7].text.as_str(), imported[7].tone), ("—", "Imported", 14));
        let off: Vec<KIcon> = slint::Model::iter(&slint::Model::row_data(&snapshot_row(&list[5], false).cells, 9).unwrap().icons).collect();
        assert!(off[0].off && off[3].off && !off[4].off);
    }

    #[test]
    fn restore_sends_what_the_web_sends() {
        let d = demo_data();
        let list = items(&d);
        let mut f = restore_form(&list[0], &d.servers, Some("/srv/media/library"));
        (f.adjust)(&mut f);
        f.field("target").unwrap().value = "/srv/restore".into();
        f.field("environmentId").unwrap().choose("e2");
        (f.adjust)(&mut f);
        let cross = f.fields.iter().position(|x| x.group == "cross").unwrap();
        assert!(!f.fields[cross].hidden);
        f.fields[cross].on = true;
        assert_eq!(
            f.body(),
            json!({"snapshotId": "sn1", "paths": ["/srv/media/library"], "destination": "directory", "target": "/srv/restore", "overwrite": "if-changed", "environmentId": "e2", "confirmServer": "media-02"})
        );
        to_review(&mut f, demo_plan());
        assert!(!restore_ready(&f));
        let c = f.fields.iter().position(|x| x.group == "confirm").unwrap();
        f.fields[c].value = "9f2c41ab".into();
        assert!(restore_ready(&f));
        assert_eq!(f.body(), json!({"digest": demo_plan()["digest"], "confirm": "9f2c41ab"}));
    }

    #[test]
    fn add_again_sends_its_variables() {
        let d = demo_data();
        let mut f = readd_form(&d.page["detached"][0]);
        let add = f.fields.iter().position(|x| x.group == "var-add").unwrap();
        readd_press(&mut f, add, 0);
        readd_press(&mut f, add + 2, 0);
        // Removing the first renumbers the second.
        readd_press(&mut f, add, 0);
        assert_eq!(f.fields[add].label, "Variable 1 name");
        assert_eq!(f.fields[add + 2].group, "var-add");
        f.fields[add].value = "AWS_ACCESS_KEY_ID".into();
        f.fields[add + 1].value = "k".into();
        f.field("Repository password").unwrap().value = "pw".into();
        assert_eq!(
            f.body(),
            json!({"name": "usb-archive", "kind": "restic", "url": "/mnt/usb-archive/restic", "password": "pw", "env": {"AWS_ACCESS_KEY_ID": "k"}})
        );
    }

    #[test]
    fn browse_crumbs_open_their_directory() {
        let b = Browse { dir: "/srv/media".into(), ..Default::default() };
        let c = b.crumbs();
        assert_eq!(c.iter().map(|x| x.0.as_str()).collect::<Vec<_>>(), ["/", "srv", "/", "media"]);
        assert_eq!(c[3].2.as_deref(), Some("/srv/media"));
        assert!(c[2].2.is_none());
    }
}
