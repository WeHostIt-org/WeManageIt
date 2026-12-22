//! Vulnerabilities (Security & Access) as the web's page: the P1–P4,
//! Exploited and Overdue counts, the notices about the scanner and its
//! data, and nine tabs: Findings, Exceptions, Remediation, Coverage,
//! Reports, SBOMs, Gate, Policy and Advisory Data. Findings are filtered
//! as the web's; a finding opens its priority, fixes, facts, workflow,
//! evidence and history, where its workflow is saved, fixes checked and
//! planned, an exception asked for and the finding disputed. Scan a Server
//! starts a scan. The other tabs are in vulngov.rs (Exceptions, Coverage,
//! Reports, SBOMs, Gate, Advisory Data), vulnplans.rs (Remediation) and
//! vulnpolicy.rs (Policy).

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s, stat, Items, Spec, Tab};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::{check, choose, input};
use crate::kube::{one, row, sec, t, table, two, Cx};

pub const STATES: [(&str, &str); 8] = [
    ("open", "Open"),
    ("overdue", "Overdue"),
    ("uncertain", "Uncertain"),
    ("accepted", "Risk accepted"),
    ("suppressed", "Suppressed"),
    ("disputed", "Disputed"),
    ("resolved", "Resolved"),
    ("all", "All"),
];
pub const BUCKETS: [&str; 4] = ["P1", "P2", "P3", "P4"];
pub const SEVERITIES: [&str; 5] = ["CRITICAL", "HIGH", "MEDIUM", "LOW", "UNKNOWN"];
pub const WORKFLOWS: [(&str, &str); 6] = [
    ("new", "New"),
    ("investigating", "Investigating"),
    ("fix_pending", "Fix pending"),
    ("mitigated", "Mitigated"),
    ("accepted", "Risk accepted"),
    ("verified", "Verified"),
];
const INGRESS: [(&str, &str); 4] =
    [("", "Any ingress"), ("public", "Public through ingress"), ("unauthenticated", "Public without authentication"), ("private", "Private access only")];
/// The web's fixStates: label and tone (1 good, 2 warn, 3 bad, 4 neutral).
pub const FIX_STATES: [(&str, &str, i32); 6] = [
    ("available", "Fix available", 1),
    ("likely", "Probably fixed by an update", 2),
    ("update-insufficient", "Updates do not fix it", 2),
    ("no-fix", "No fix exists", 3),
    ("no-candidate", "No update provides the fix", 2),
    ("unchecked", "Not checked for fixes", 4),
];
const PAGE: usize = 100;

#[derive(Clone, Default)]
pub(crate) struct State {
    pub tab: i32,
    /// Findings: the filters as the web's toolbar (an index into each
    /// list; 0 is "any"), the words searched and how many are shown.
    state: usize,
    priority: usize,
    severity: usize,
    server: usize,
    owner: usize,
    workflow: usize,
    ingress: usize,
    fix: usize,
    fixable: bool,
    kev: bool,
    q: String,
    shown: usize,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
}

pub(crate) fn state() -> State {
    STATE.with(|x| x.borrow().clone())
}

pub(crate) fn edit(f: impl FnOnce(&mut State)) {
    STATE.with(|x| f(&mut x.borrow_mut()));
}

pub fn reset() {
    STATE.with(|x| *x.borrow_mut() = State::default());
    super::vulnplans::reset();
    super::vulngov::reset();
}

// ---- Shared helpers ------------------------------------------------------------------

/// The web's day(): toLocaleDateString, or — .
pub fn day(x: &str) -> String {
    if x.is_empty() {
        "—".into()
    } else {
        crate::rows::short_time(x).split(", ").next().unwrap_or("").to_string()
    }
}

/// The web's date(): toLocaleString, or — .
pub fn date(x: &str) -> String {
    if x.is_empty() {
        "—".into()
    } else {
        crate::rows::short_time(x)
    }
}

/// The web's short(): the first 12 of a digest without sha256:.
pub fn short(x: &str) -> String {
    x.trim_start_matches("sha256:").chars().take(12).collect()
}

pub fn severity_tone(x: &str) -> i32 {
    match x {
        "CRITICAL" | "HIGH" => 3,
        "MEDIUM" => 2,
        _ => 4,
    }
}

pub fn bucket_tone(x: &str) -> i32 {
    match x {
        "P1" => 3,
        "P2" => 2,
        _ => 4,
    }
}

pub fn workflow_label(x: &str) -> String {
    WORKFLOWS.iter().find(|w| w.0 == x).map(|w| w.1.to_string()).unwrap_or_else(|| x.to_string())
}

pub fn fix_state(x: &str) -> (&'static str, i32) {
    let f = FIX_STATES.iter().find(|f| f.0 == x).unwrap_or(&FIX_STATES[5]);
    (f.1, f.2)
}

/// A cell line of up to three of the web's Badges, each (words, tone).
pub fn badges(items: &[(&str, i32)]) -> crate::KLine {
    let get = |i: usize| items.get(i).map(|x| (x.0.to_string(), x.1)).unwrap_or_default();
    let (a, b, c) = (get(0), get(1), get(2));
    crate::KLine { kind: 11, text: a.0.into(), tone: a.1, sub: b.0.into(), icon: c.0.into(), marks: super::model(vec![b.1, c.1]), ..Default::default() }
}

/// A cell line of the kind given (12 small, 13 small mono muted, 3 small
/// muted, 14 small in a tone).
pub fn line(kind: i32, text: impl Into<String>, tone: i32) -> crate::KLine {
    crate::KLine { kind, text: text.into().into(), tone, ..Default::default() }
}

/// A cell of lines only.
pub fn lines(l: Vec<crate::KLine>) -> crate::KCell {
    let mut c = t("");
    c.lines = super::model(l);
    c
}

/// A form line's style for a tone (the web's Badge in a dialog).
pub fn form_tone(tone: i32) -> i32 {
    match tone {
        1 => 11,
        2 => 12,
        3 => 13,
        _ => 10,
    }
}

/// The web's Resources: where an SBOM or finding is used.
pub fn resources(v: &Value) -> Vec<crate::KLine> {
    let all = list(v, "resources");
    if all.is_empty() {
        return vec![line(3, "Not in use", 0)];
    }
    let mut out: Vec<crate::KLine> = all
        .iter()
        .take(3)
        .map(|r| line(3, format!("{} · {}", s(r, "environment"), if s(r, "kind") == "host" { "server packages".into() } else { s(r, "name") }), 0))
        .collect();
    if all.len() > 3 {
        out.push(line(3, format!("and {} more", all.len() - 3), 0));
    }
    out
}

/// The servers (Docker environments) as (id, name).
pub fn servers(e: &Value) -> Vec<(String, String)> {
    let all = if e["environments"].is_array() { e["environments"].clone() } else { e["environments"]["items"].clone() };
    all.as_array()
        .map(|a| {
            a.iter().filter(|x| s(x, "kind") == "docker" || s(x, "kind").is_empty()).map(|x| (s(x, "id").into_owned(), s(x, "name").into_owned())).collect()
        })
        .unwrap_or_default()
}

pub fn notice(id: &str, words: &str, tone: i32) -> crate::KSec {
    let mut k = sec(id, 4, "");
    k.note = words.into();
    k.note_tone = tone;
    k
}

/// Muted words between panels (the web's muted paragraph).
pub fn words(id: &str, w: &str) -> crate::KSec {
    let mut k = sec(id, 11, "");
    k.note = w.into();
    k
}

/// The web's h4 between panels.
pub fn heading(id: &str, words: &str) -> crate::KSec {
    sec(id, 19, words)
}

pub fn empty(id: &str, title: &str, note: &str) -> crate::KSec {
    let mut k = sec(id, 14, title);
    k.note = note.into();
    k
}

pub(crate) fn job(app: &crate::App, path: String, body: Value) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("POST", &path, &[], Some(body)).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => app.show_job_id(s(&v, "id").into_owned()),
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

/// Sends a request and reads the tab again (or says what failed).
pub(crate) fn call(app: &crate::App, method: &'static str, path: String, body: Option<Value>, done: fn(&crate::App, &Value)) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call(method, &path, &[], body).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => done(app, &v),
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

pub(crate) fn again(app: &crate::App) {
    app.ops_tab(state().tab);
}

// ---- Data ---------------------------------------------------------------------------

fn findings_query(st: &State) -> Vec<(&'static str, String)> {
    let mut q = vec![("state", STATES[st.state.min(7)].0.to_string()), ("limit", st.shown.max(PAGE).to_string())];
    if st.priority > 0 {
        q.push(("priority", BUCKETS[(st.priority - 1).min(3)].into()));
    }
    if st.severity > 0 {
        q.push(("severity", SEVERITIES[(st.severity - 1).min(4)].into()));
    }
    if st.workflow > 0 {
        q.push(("workflow", WORKFLOWS[(st.workflow - 1).min(5)].0.into()));
    }
    if st.ingress > 0 {
        q.push(("ingress", INGRESS[st.ingress.min(3)].0.into()));
    }
    if st.fix > 0 {
        q.push(("fix", FIX_STATES[(st.fix - 1).min(5)].0.into()));
    }
    if st.fixable {
        q.push(("fixable", "true".into()));
    }
    if st.kev {
        q.push(("kev", "true".into()));
    }
    if !st.q.trim().is_empty() {
        q.push(("q", st.q.trim().into()));
    }
    q
}

/// The owner chosen: "", me, none or a person's id.
fn owner_value(st: &State, people: &[Value]) -> String {
    match st.owner {
        0 => String::new(),
        1 => "me".into(),
        2 => "none".into(),
        k => people.get(k - 3).map(|p| s(p, "id").into_owned()).unwrap_or_default(),
    }
}

pub async fn extra(client: &wemanageit::Client, tab: i32, o: &Value) -> Value {
    let get = |p: String| async move { client.call("GET", &p, &[], None).await.unwrap_or(Value::Null) };
    let st = state();
    let mut out = json!({ "me": get("/api/me".into()).await, "environments": get("/api/environments".into()).await });
    match tab {
        0 => {
            let mut q = findings_query(&st);
            let srv = servers(&out);
            if st.server > 0 {
                if let Some(x) = srv.get(st.server - 1) {
                    q.push(("environment", x.0.clone()));
                }
            }
            let owner = owner_value(&st, list(o, "people"));
            if !owner.is_empty() {
                q.push(("owner", owner));
            }
            let q: Vec<(&str, &str)> = q.iter().map(|(k, v)| (*k, v.as_str())).collect();
            out["findings"] = client.call("GET", "/api/vulnerabilities/findings", &q, None).await.unwrap_or(Value::Null);
        }
        _ => super::vulngov::extra(client, tab, &mut out).await,
    }
    out
}

fn overview(p: &super::catalog::Page) -> Value {
    p.items.first().cloned().unwrap_or(Value::Null)
}

/// The overview and the tab's own records.
pub(crate) fn data(app: &crate::App) -> Option<(Value, Value)> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some((overview(p), p.chart.clone().unwrap_or(Value::Null))) } else { None }).flatten()
}

pub(crate) fn role(st: &crate::AppState, e: &Value) -> (bool, bool) {
    let r = s(&e["me"], "role");
    if r.is_empty() {
        (super::is_admin(st), super::is_operator(st))
    } else {
        (r == "admin", r == "admin" || r == "operator")
    }
}

fn tab_names(o: &Value) -> Vec<String> {
    let pending = n(o, "pendingExceptions");
    vec![
        "Findings".into(),
        if pending > 0 { format!("Exceptions ({pending} pending)") } else { "Exceptions".into() },
        "Remediation".into(),
        "Coverage".into(),
        "Reports".into(),
        format!("SBOMs ({})", list(o, "artifacts").len()),
        "Gate".into(),
        "Policy".into(),
        "Advisory Data".into(),
    ]
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let e = p.chart.clone().unwrap_or(Value::Null);
    let o = overview(p);
    let tab = p.tab.clamp(0, 8);
    edit(|x| x.tab = tab);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tab_counts(slint::ModelRc::default());
    st.set_list_title(VULNERABILITIES.title.into());
    let (admin, operator) = role(st, &e);
    let mut head = vec![];
    if admin {
        head.push(crate::ActionItem { id: "vu-scan".into(), label: "Scan a Server".into(), primary: true, needs_row: false, danger: false });
    }
    if !o.is_object() {
        st.set_list_tabs(slint::ModelRc::default());
        crate::panels::show(st, "vulnerabilities", VULNERABILITIES.description, head, vec![one(words("vu-loading", "Loading…"))]);
        return;
    }
    // The web's tabs sit under the notices and counts.
    st.set_list_tabs(slint::ModelRc::default());
    let mut bands = notices(&o);
    bands.extend(counts(&o));
    let mut tabs = sec("vu-tabs", 23, "");
    let mut names = row(tab_names(&o).into_iter().map(t).collect());
    names.pick = tab;
    tabs.rows = super::model(vec![names]);
    bands.push(one(tabs));
    bands.extend(match tab {
        0 => findings_tab(&e, &o),
        _ => super::vulngov::bands(tab, &e, &o, admin, operator),
    });
    crate::panels::show(st, "vulnerabilities", VULNERABILITIES.description, head, bands);
}

/// The web's alerts and notices over the counts.
fn notices(o: &Value) -> Vec<crate::KBand> {
    let d = &o["database"];
    let mut out = vec![];
    if d.is_object() && d["installed"].as_bool() != Some(true) {
        out.push(one(notice("vu-n-scanner", &format!("No scanner: {}", s(d, "error")), 3)));
    }
    if d["installed"].as_bool() == Some(true) && !d["db"].is_object() {
        out.push(one(notice(
            "vu-n-db",
            "No advisory data yet: scans cannot match SBOMs until the database is downloaded or uploaded. Results are not \"no findings\".",
            3,
        )));
    }
    if d["db"].is_object() && d["stale"].as_bool() == Some(true) {
        out.push(one(notice(
            "vu-n-stale",
            &format!(
                "The advisory database is from {}, older than {} hours: recent advisories are missing.",
                date(&s(&d["db"], "updatedAt")),
                n(&o["settings"], "maxAgeHours")
            ),
            0,
        )));
    }
    if s(&o["intel"], "kevVersion").is_empty() {
        out.push(one(notice(
            "vu-n-intel",
            "No exploitation data yet: priorities use severity, exposure and criticality only until KEV and EPSS are loaded.",
            0,
        )));
    }
    let unsupported = list(o, "artifacts").iter().filter(|a| s(a, "coverage") == "unsupported").count();
    if unsupported > 0 {
        out.push(one(notice(
            "vu-n-unsup",
            &format!(
                "{unsupported} SBOM{} not checked: the scanner does not support what they contain. See SBOMs.",
                if unsupported == 1 { " was" } else { "s were" }
            ),
            0,
        )));
    }
    let unscanned = list(o, "coverage").iter().filter(|c| s(c, "scannedAt").is_empty()).count();
    if unscanned > 0 {
        out.push(one(notice(
            "vu-n-unscanned",
            &format!("{unscanned} Server{} never been scanned. See Coverage.", if unscanned == 1 { " has" } else { "s have" }),
            0,
        )));
    }
    out
}

/// The web's update-summary boxes: P1–P4 open, Exploited, then Overdue
/// on a second line.
fn counts(o: &Value) -> Vec<crate::KBand> {
    let mut top: Vec<crate::Stat> = BUCKETS.iter().map(|b| stat(b, n(&o["buckets"], b), "open", 20 + bucket_tone(b))).collect();
    top.push(stat("Exploited", n(o, "exploited"), "known exploited, open", 0));
    let mut first = sec("vu-sum", 18, "");
    first.stats = super::model(top);
    let mut second = sec("vu-sum2", 18, "");
    second.stats = super::model(vec![stat("Overdue", n(o, "overdue"), &format!("{} uncertain · {} accepted", n(o, "uncertain"), n(o, "accepted")), 0)]);
    vec![one(first), two(second, sec("vu-sum-blank", 11, ""), 0.19)]
}

// ---- Findings -----------------------------------------------------------------------

fn findings_tab(e: &Value, o: &Value) -> Vec<crate::KBand> {
    let st = state();
    let people = list(o, "people");
    let srv = servers(e);
    let mut prios = vec!["Any priority".to_string()];
    prios.extend(BUCKETS.iter().map(|x| x.to_string()));
    let mut sevs = vec!["Any severity".to_string()];
    sevs.extend(SEVERITIES.iter().map(|x| format!("{}{}", &x[..1], x[1..].to_lowercase())));
    let mut servs = vec!["Every Server".to_string()];
    servs.extend(srv.iter().map(|x| x.1.clone()));
    let mut owners = vec!["Any owner".to_string(), "Mine".into(), "Unassigned".into()];
    owners.extend(people.iter().map(|p| s(p, "username").into_owned()));
    let mut flows = vec!["Any workflow".to_string()];
    flows.extend(WORKFLOWS.iter().map(|w| w.1.to_string()));
    let mut fixes = vec!["Any fix state".to_string()];
    fixes.extend(FIX_STATES.iter().map(|f| f.1.to_string()));
    let first = crate::panels::filters(
        "vu-bar",
        vec![
            choose("", &STATES.map(|x| x.1.to_string()), st.state, ""),
            choose("", &prios, st.priority, ""),
            choose("", &sevs, st.severity, ""),
            choose("", &servs, st.server, ""),
            choose("", &owners, st.owner, ""),
            choose("", &flows, st.workflow, ""),
            choose("", &INGRESS.map(|x| x.1.to_string()), st.ingress, ""),
        ],
        &[118.0, 118.0, 122.0, 118.0, 112.0, 122.0, 200.0],
    );
    let second = crate::panels::filters(
        "vu-bar2",
        vec![
            input("", &st.q, "CVE, package, image or digest", ""),
            choose("", &fixes, st.fix, ""),
            check("Fix available", "", st.fixable),
            check("Known exploited", "", st.kev),
        ],
        &[500.0, 200.0, 120.0, 150.0],
    );
    let items = list(&e["findings"], "items");
    let total = n(&e["findings"], "total").max(items.len() as i64);
    if items.is_empty() {
        let note = if st.state == 0 { "Nothing open matches. A finding shows here once a scan matches an advisory." } else { "Nothing matches these filters." };
        return vec![one(first), one(second), one(empty("vu-findings", "No Findings", note))];
    }
    let rows = items.iter().map(finding_row).collect();
    let k = table(sec("vu-findings", 0, ""), &["PRIORITY", "ADVISORY", "PACKAGE", "AFFECTED", "WORKFLOW"], &[0.13, 0.25, 0.19, 0.14, 0.29], rows);
    let mut more = words("vu-more", &format!("Showing {} of {total}", items.len()));
    if (items.len() as i64) < total {
        more.buttons = super::model(vec![crate::kube::act("vu-more", "Show More", false)]);
    }
    vec![one(first), one(second), one(k), one(more)]
}

fn finding_row(f: &Value) -> crate::KRow {
    let bucket = s(f, "bucket");
    let mut b = vec![(bucket.as_ref(), bucket_tone(&bucket))];
    if f["kev"].as_bool() == Some(true) {
        b.push(("Exploited", 3));
    }
    let mut detail = format!("{} · {}", n(f, "priority"), s(f, "severity").to_lowercase());
    if let Some(x) = f["epss"].as_f64() {
        detail.push_str(&format!(" · EPSS {:.0}%", x * 100.0));
    }
    let prio = lines(vec![badges(&b), line(12, detail, 0)]);
    let mut adv = t(s(f, "advisory").into_owned()).link();
    adv.mono = true;
    let mut al = vec![];
    let aliases: Vec<String> = list(f, "aliases").iter().filter_map(|x| x.as_str().map(String::from)).collect();
    if !aliases.is_empty() {
        al.push(line(13, aliases.join(", "), 0));
    }
    if !s(f, "title").is_empty() {
        al.push(line(3, s(f, "title").into_owned(), 0));
    }
    adv.lines = super::model(al);
    let mut pkg = t(s(f, "package").into_owned());
    pkg.mono = true;
    pkg.bold = true;
    let fixed = s(f, "fixed");
    let to = if fixed.is_empty() { format!("no fix ({})", s(f, "status").replace('_', " ")) } else { fixed.into_owned() };
    let mut pl = vec![line(13, format!("{} → {to}", s(f, "installed")), 0)];
    let fs = s(f, "fixState");
    if !fs.is_empty() && fs != "unchecked" && s(f, "resolvedAt").is_empty() {
        let (label, tone) = fix_state(&fs);
        pl.push(line(14, label, tone));
    }
    pkg.lines = super::model(pl);
    let mut aff = t(s(&f["artifact"], "name").into_owned());
    aff.bold = true;
    aff.lines = super::model(resources(f));
    let ex = &f["exception"];
    let state = if !s(f, "resolvedAt").is_empty() {
        ("Resolved".to_string(), 1)
    } else if ex.is_object() {
        ((if s(ex, "kind") == "accept" { "Risk accepted" } else { "Suppressed" }).to_string(), 4)
    } else if f["disputed"].as_bool() == Some(true) {
        ("Disputed".to_string(), 4)
    } else {
        (workflow_label(&s(f, "workflow")), if s(f, "workflow") == "new" { 2 } else { 4 })
    };
    let mut w: Vec<(&str, i32)> = vec![(state.0.as_str(), state.1)];
    if f["overdue"].as_bool() == Some(true) {
        w.push(("Overdue", 3));
    }
    match s(f, "ingress").as_ref() {
        "unauthenticated" => w.push(("Public, no authentication", 3)),
        "authenticated" => w.push(("Public", 2)),
        _ => {}
    }
    if !s(f, "uncertain").is_empty() {
        w.push(("Uncertain", 2));
    }
    let owner = s(&f["owner"], "username");
    let flow = lines(vec![
        badges(&w),
        line(12, format!("{} · due {}", if owner.is_empty() { "Unassigned".into() } else { owner.into_owned() }, day(&s(f, "dueAt"))), 0),
    ]);
    row(vec![prio, adv, pkg, aff, flow])
}

// ---- The finding --------------------------------------------------------------------

/// What the finding's dialog needs beyond the finding: who is looking,
/// the people, whether AI drafts are on, the servers and SBOMs.
fn context(o: &Value, e: &Value, admin: bool, operator: bool) -> Value {
    json!({
        "admin": admin,
        "operator": operator,
        "people": o["people"],
        "ai": o["policy"]["ai"]["enabled"].as_bool() == Some(true),
        "artifacts": o["artifacts"],
        "environments": servers(e).iter().map(|x| json!({"id": x.0, "name": x.1})).collect::<Vec<_>>(),
    })
}

/// The web's FindingDialog: badges, title, priority rationale, package,
/// fixes, facts, workflow form, evidence, history and dispute.
pub fn finding_form(d: &Value, fx: &Value, ctx: &Value) -> Form {
    let admin = ctx["admin"].as_bool() == Some(true);
    let operator = ctx["operator"].as_bool() == Some(true);
    let mut fields = vec![];
    // Badges.
    let mut b: Vec<(String, i32)> = vec![(s(d, "bucket").into_owned(), form_tone(bucket_tone(&s(d, "bucket"))))];
    if d["kev"].as_bool() == Some(true) {
        b.push(("Exploited".into(), 13));
    }
    b.push((s(d, "severity").into_owned(), form_tone(severity_tone(&s(d, "severity")))));
    let score = d["score"].as_f64().unwrap_or(0.0);
    if score > 0.0 {
        b.push((format!("CVSS {score:.1}"), 4));
    }
    if !s(d, "resolvedAt").is_empty() {
        b.push(("Resolved".into(), 11));
    }
    if d["disputed"].as_bool() == Some(true) {
        b.push(("Disputed".into(), 10));
    }
    if d["overdue"].as_bool() == Some(true) {
        b.push(("Overdue".into(), 13));
    }
    match s(d, "ingress").as_ref() {
        "unauthenticated" => b.push(("Public, no authentication".into(), 13)),
        "authenticated" => b.push(("Public".into(), 12)),
        _ => {}
    }
    let pieces: Vec<(&str, i32)> = b.iter().map(|x| (x.0.as_str(), x.1)).collect();
    fields.push(F::line("", &pieces));
    if !s(d, "title").is_empty() {
        fields.push(F::line("", &[(&s(d, "title"), 0)]));
    }
    let aliases: Vec<String> = list(d, "aliases").iter().filter_map(|x| x.as_str().map(String::from)).collect();
    if !aliases.is_empty() {
        fields.push(F::line("", &[("Also known as", 4), (&aliases.join(", "), 3)]));
    }
    if !s(d, "uncertain").is_empty() {
        fields.push(note_box(&format!("Uncertain: {}.", s(d, "uncertain"))));
    }
    if d["disputed"].as_bool() == Some(true) {
        fields.push(note_box(&format!("Disputed: {}", s(d, "disputeNote"))));
    }
    let ex = &d["exception"];
    if ex.is_object() {
        fields.push(note_box(&format!(
            "{} by {} until {}: {}",
            if s(ex, "kind") == "accept" { "Risk accepted" } else { "Suppressed" },
            s(ex, "approvedBy"),
            day(&s(ex, "expiresAt")),
            s(ex, "justification")
        )));
    }
    // Priority and its rationale.
    fields.push(F::line("", &[(&format!("Priority {}", s(d, "bucket")), 5), (&format!("({} of 100)", n(d, "priority")), 4)]));
    let mut r = F::new("", "", FK::Note);
    for x in list(d, "rationale") {
        let p = n(x, "points");
        r.table.push(vec![s(x, "factor").into_owned(), s(x, "detail").into_owned(), format!("{}{p}", if p > 0 { "+" } else { "" })]);
        let src = if s(x, "asOf").is_empty() { s(x, "source").into_owned() } else { format!("{} · {}", s(x, "source"), day(&s(x, "asOf"))) };
        r.table_details.push(vec![String::new(), src, String::new()]);
    }
    if !r.table.is_empty() {
        fields.push(r);
    }
    // Package and fix.
    fields.push(F::line("", &[("Package", 4), (&format!("{} {}", s(d, "package"), s(d, "installed")), 2)]));
    if !s(d, "purl").is_empty() {
        fields.push(F::line("", &[(&s(d, "purl"), 3)]));
    }
    if s(d, "fixed").is_empty() {
        fields.push(F::line("", &[("Fixed in", 4), (&format!("No fixed version ({})", s(d, "status").replace('_', " ")), 4)]));
    } else {
        fields.push(F::line("", &[("Fixed in", 4), (&s(d, "fixed"), 2)]));
    }
    fields.extend(fixes_fields(d, fx, operator));
    // Facts.
    let src_name = if s(d, "source").is_empty() { "—".to_string() } else { s(d, "source").into_owned() };
    let mut source: Vec<(&str, i32)> = vec![("Advisory source", 4), (src_name.as_str(), 0)];
    if !s(d, "url").is_empty() {
        source.push(("Advisory", 20));
    }
    fields.push(F::line("vu-src", &source));
    let a = &d["artifact"];
    let kind = match s(a, "kind").as_ref() {
        "image" => "Image",
        "host" => "Server",
        "sbom" => "Imported",
        _ => "",
    };
    let mut place = format!("{kind} {}", s(a, "name"));
    if !s(a, "platform").is_empty() && s(a, "platform") != "host" {
        place.push_str(&format!(" ({})", s(a, "platform")));
    }
    if !s(a, "os").is_empty() {
        place.push_str(&format!(" · {}", s(a, "os")));
    }
    fields.push(F::line("", &[("In", 4), (&place, 0)]));
    for l in resources(d) {
        fields.push(F::line("", &[(&l.text, 4)]));
    }
    fields.push(F::line("", &[("Seen", 4), (&format!("First {} · last {}", date(&s(d, "firstSeen")), date(&s(d, "lastSeen"))), 0)]));
    let owner = s(&d["owner"], "username");
    let flow =
        format!("{}{} · due {}", workflow_label(&s(d, "workflow")), if owner.is_empty() { String::new() } else { format!(" · {owner}") }, day(&s(d, "dueAt")));
    fields.push(F::line("", &[("Workflow", 4), (&flow, 0)]));
    if !s(d, "workflowNote").is_empty() {
        fields.push(F::line("", &[(&s(d, "workflowNote"), 4)]));
    }
    // The workflow form.
    if operator {
        let current = s(d, "workflow").into_owned();
        let resolved = !s(d, "resolvedAt").is_empty();
        let states: Vec<(String, String)> = WORKFLOWS
            .iter()
            .filter(|w| (w.0 != "accepted" && w.0 != "mitigated") || current == w.0)
            .map(|w| {
                let label = if w.0 == "verified" && !resolved { format!("{} (after a scan no longer reports it)", w.1) } else { w.1.to_string() };
                (w.0.to_string(), label)
            })
            .collect();
        let mut state = F::new("state", "State", FK::Select(states.clone())).half();
        state.chosen = states.iter().position(|x| x.0 == current).unwrap_or(0);
        let mut people: Vec<(String, String)> = vec![(String::new(), "Nobody".into())];
        people.extend(list(ctx, "people").iter().map(|p| (s(p, "id").into_owned(), s(p, "username").into_owned())));
        let mut who = F::new("ownerId", "Owner", FK::Select(people.clone())).half();
        who.chosen = people.iter().position(|x| x.0 == s(&d["owner"], "id")).unwrap_or(0);
        let mut due = F::text("due", "Due").half();
        due.value = s(d, "dueAt").chars().take(10).collect();
        due.placeholder = "yyyy-mm-dd".into();
        let note = F::text("note", "Note").hint("Recorded in the history.");
        fields.extend([state, who, due, note]);
        let mut acts = F::new("vu-wf-acts", "", FK::Note);
        let mut labels = vec!["Due Date From Policy".to_string()];
        if !ex.is_object() {
            labels.push("Ask for an Exception".into());
        }
        if ctx["ai"].as_bool() == Some(true) {
            labels.push("Draft a Triage".into());
        }
        labels.push("Save Workflow".into());
        acts.button = labels[0].clone();
        acts.button2 = labels.get(1).cloned().unwrap_or_default();
        acts.button3 = labels.get(2).cloned().unwrap_or_default();
        acts.button4 = labels.get(3).cloned().unwrap_or_default();
        acts.pressed = -5;
        fields.push(acts);
    }
    // Evidence and history.
    fields.push(F::line("", &[("Evidence", 5)]));
    if let Some(ev) = d["evidence"].as_object() {
        for (scanner, x) in ev {
            let mut small =
                format!("{} · advisory database of {} · reported {}", s(x, "adapter"), date(&s(&x["db"], "updatedAt")), s(x, "status").replace('_', " "));
            if !s(x, "fixed").is_empty() {
                small.push_str(&format!(", fixed in {}", s(x, "fixed")));
            }
            small.push_str(&format!(" · {} · {}", s(x, "source"), date(&s(x, "seenAt"))));
            fields.push(F::line("", &[(&format!("• {scanner} {}", s(x, "version")), 1), (&small, 4)]));
        }
    }
    fields.push(F::line("", &[("History", 5)]));
    for (i, x) in list(d, "events").iter().enumerate() {
        let actor = if s(x, "actor").is_empty() { String::new() } else { format!(" · {}", s(x, "actor")) };
        fields.push(F::line("", &[(&format!("{}.", i + 1), 4), (&s(x, "kind"), 10), (&date(&s(x, "at")), 4), (&format!("{}{actor}", s(x, "detail")), 4)]));
    }
    if admin {
        if d["disputed"].as_bool() == Some(true) {
            let mut w = F::new("vu-dispute", "", FK::Note);
            w.button = "Withdraw Dispute".into();
            fields.push(w);
        } else {
            let mut w = F::text("disputeNote", "");
            w.placeholder = "Why this does not apply".into();
            w.button = "Dispute".into();
            fields.push(w);
        }
    }
    let mut f =
        Form::new("vu-finding", &s(d, "advisory"), "PUT", format!("/api/vulnerabilities/findings/{}/workflow", super::catalog::urlencode(&s(d, "id"))), fields);
    f.wide = true;
    f.submit = String::new();
    f.cancel = String::new();
    f.data = json!({"finding": d, "fixes": fx, "ctx": ctx});
    f.shape = |f, body| {
        let due = body["due"].as_str().unwrap_or("").trim().to_string();
        let was: String = s(&f.data["finding"], "dueAt").chars().take(10).collect();
        let mut out = json!({"state": body["state"], "ownerId": body["ownerId"], "note": body["note"]});
        if !due.is_empty() && due != was {
            out["dueAt"] = json!(format!("{due}T23:59:00Z"));
        }
        *body = out;
    };
    f.done = "Workflow saved.".into();
    f.stay = true;
    f.saved = Some(|app| {
        let id = app.form.borrow().as_ref().map(|f| s(&f.data["finding"], "id").into_owned()).unwrap_or_default();
        open_finding(app, &id, "");
        again(app);
    });
    f.act = Some(finding_button);
    f
}

/// The web's notice box inside a dialog.
fn note_box(words: &str) -> F {
    let mut x = F::new("", "", FK::Note);
    x.hint = words.into();
    x.frame = 4;
    x
}

/// The web's FindingFixes: the state, Check for Fixes and Plan This Fix,
/// the updates checked, what helps until it is fixed.
fn fixes_fields(d: &Value, fx: &Value, operator: bool) -> Vec<F> {
    let mut out = vec![];
    if !fx.is_object() {
        return out;
    }
    let (label, tone) = fix_state(&s(fx, "state"));
    let checked = format!("checked {}", day(&s(fx, "checkedAt")));
    out.push(F::line("", &[("Fixes", 5), (label, form_tone(tone)), (&checked, 4)]));
    let id = s(d, "id");
    let candidates = list(fx, "candidates");
    if operator {
        let clears = candidates.iter().any(|c| list(c, "verdicts").iter().any(|v| s(v, "findingId") == id && s(v, "verdict") == "clears"));
        let mut b = F::new("vu-fix-acts", "", FK::Note);
        b.button = "Check for Fixes".into();
        if clears {
            b.button2 = "Plan This Fix".into();
            b.pressed = -5;
        }
        out.push(b);
    }
    if s(fx, "state") == "unchecked" && candidates.is_empty() {
        out.push(F::line(
            "",
            &[(
                "Nothing has been checked yet. A check pulls newer images (or asks the Server's package manager) and scans them before anything is offered.",
                4,
            )],
        ));
    }
    if !candidates.is_empty() {
        let mut tbl = F::new("", "", FK::Note);
        tbl.table_head = vec!["UPDATE".into(), "FOR THIS FINDING".into(), "RISK".into()];
        for c in candidates {
            let det = &c["detail"];
            let name = if det["app"].is_object() {
                format!("{} {}", s(&det["app"], "label"), s(&det["app"], "version"))
            } else if det["plugin"].is_object() {
                format!("{} plugin {}", s(&det["plugin"], "name"), s(&det["plugin"], "version"))
            } else if s(c, "source") == "os-package" {
                format!("Packages on {}", s(c, "environment"))
            } else if !s(det, "reference").is_empty() {
                s(det, "reference").into_owned()
            } else {
                s(c, "candidate").into_owned()
            };
            let mut small = source_label(&s(c, "source")).to_string();
            let change = s(det, "change");
            if !change.is_empty() && change != "app" && change != "plugin" {
                small.push_str(&format!(" · {change}"));
            }
            if !s(c, "environment").is_empty() {
                small.push_str(&format!(" · {}", s(c, "environment")));
            }
            if !s(det, "digest").is_empty() {
                small.push_str(&format!(" · {}", short(&s(det, "digest"))));
            }
            if n(c, "clears") > 0 {
                small.push_str(&format!(" · clears {}", n(c, "clears")));
            }
            let v = list(c, "verdicts").iter().find(|v| s(v, "findingId") == id);
            let verdict = v.map(|v| s(v, "verdict").into_owned()).unwrap_or_else(|| "unknown".into());
            let words = match verdict.as_str() {
                "clears" => "Clears it",
                "likely" => "Probably clears it",
                "still-affected" => "Still has it",
                _ => "Could not tell",
            };
            let mut under = vec![];
            if let Some(v) = v {
                if !s(v, "evidence").is_empty() {
                    under.push(s(v, "evidence").into_owned());
                }
            }
            if !s(c, "error").is_empty() {
                under.push(s(c, "error").into_owned());
            }
            let adds = list(det, "introduces");
            if !adds.is_empty() {
                let first: Vec<String> = adds
                    .iter()
                    .take(3)
                    .map(|a| {
                        format!(
                            "{} ({}{})",
                            s(a, "advisory"),
                            s(a, "severity").to_lowercase(),
                            if a["kev"].as_bool() == Some(true) { ", exploited" } else { "" }
                        )
                    })
                    .collect();
                under.push(format!("Adds {}: {}", adds.len(), first.join(", ")));
            }
            tbl.table.push(vec![name, words.to_string(), s(c, "risk").into_owned()]);
            tbl.table_details.push(vec![small, under.join(" · "), String::new()]);
            tbl.table_tones.push(match s(c, "risk").as_ref() {
                "low" => 1,
                "medium" => 2,
                "high" => 3,
                _ => 0,
            });
        }
        out.push(tbl);
    }
    let sug = list(fx, "suggestions");
    if !sug.is_empty() {
        out.push(F::line("", &[("Until it is fixed", 5)]));
        for x in sug {
            out.push(F::line("", &[(&format!("•  {}", s(x, "detail")), 0)]));
        }
    }
    if !s(fx, "recheckAt").is_empty() {
        out.push(F::line("", &[(&format!("Looked at again on {}.", day(&s(fx, "recheckAt"))), 4)]));
    }
    out
}

pub fn source_label(x: &str) -> &'static str {
    match x {
        "image-digest" => "Same tag, rebuilt",
        "image-tag" => "Newer tag",
        "app-release" => "App release",
        "plugin-version" => "Plugin version",
        "os-package" => "Server packages",
        _ => "",
    }
}

/// A button in the finding's dialog: (field, which button).
fn finding_button(app: &crate::App, at: usize, which: usize) {
    let picked = app.form.borrow().as_ref().and_then(|f| {
        let x = f.fields.get(at)?;
        let label = [&x.button, &x.button2, &x.button3, &x.button4].get(which).map(|l| l.to_string()).unwrap_or_default();
        Some((x.key, label, f.data.clone(), f.get("disputeNote").map(|d| d.value.clone()).unwrap_or_default()))
    });
    let Some((key, label, data, dispute)) = picked else { return };
    let d = &data["finding"];
    let id = s(d, "id").into_owned();
    let enc = super::catalog::urlencode(&id);
    match (key, label.as_str()) {
        ("vu-src", _) => {
            let url = s(d, "url").into_owned();
            if !url.is_empty() {
                let _ = wmi_desktop_platform::open_url(&url);
            }
        }
        (_, "Save Workflow") => app.form_send(None),
        (_, "Due Date From Policy") => {
            app.form_call("PUT", format!("/api/vulnerabilities/findings/{enc}/workflow"), Some(json!({"resetDue": true})), |_| {
                "The due date follows the policy again.".into()
            });
            reopen_later(app, &id);
        }
        (_, "Ask for an Exception") => {
            let a = &d["artifact"];
            let preset = json!({"kind": "accept", "advisory": d["advisory"], "package": d["package"], "scope": "artifact", "scopeId": a["id"]});
            let mut f = super::vulngov::exception_form(&preset, &data["ctx"]);
            f.saved = Some(again);
            app.open_form(f);
        }
        (_, "Draft a Triage") => app.form_call("POST", "/api/vulnerabilities/drafts".into(), Some(json!({"kind": "triage", "subject": id})), |_| {
            "Triage draft requested; it appears under Reports for review.".into()
        }),
        (_, "Check for Fixes") => {
            app.close_form();
            job(app, "/api/vulnerabilities/candidates/check".into(), json!({"findingId": id}));
        }
        (_, "Plan This Fix") => {
            let name = format!("Fix {}", s(d, "advisory"));
            app.form_call("POST", "/api/vulnerabilities/plans".into(), Some(json!({"name": name, "filter": {"findings": [id]}})), |p| {
                format!("{} is a draft plan on the Remediation tab, ready for review.", s(p, "name"))
            });
        }
        (_, "Withdraw Dispute") => {
            app.form_call("PUT", format!("/api/vulnerabilities/findings/{enc}/dispute"), Some(json!({"disputed": false, "note": ""})), |_| {
                "Dispute withdrawn.".into()
            });
            reopen_later(app, &id);
        }
        (_, "Dispute") => {
            if dispute.trim().is_empty() {
                return;
            }
            app.form_call("PUT", format!("/api/vulnerabilities/findings/{enc}/dispute"), Some(json!({"disputed": true, "note": dispute})), |_| {
                "Disputed.".into()
            });
            reopen_later(app, &id);
        }
        _ => {}
    }
}

/// Reads the finding again after a change, so the dialog shows it.
fn reopen_later(app: &crate::App, id: &str) {
    let id = id.to_string();
    app.rt.spawn(async move {
        tokio::time::sleep(std::time::Duration::from_millis(600)).await;
        crate::on_ui(move |app, _| {
            let notice = app.form.borrow().as_ref().map(|f| f.notice.clone()).unwrap_or_default();
            open_finding(app, &id, &notice);
            again(app);
        });
    });
}

pub(crate) fn open_finding(app: &crate::App, id: &str, notice: &str) {
    let Some((o, e)) = data(app) else { return };
    let (admin, operator) = app.ui.upgrade().map(|ui| role(&slint::ComponentHandle::global::<crate::AppState>(&ui), &e)).unwrap_or((false, false));
    let ctx = context(&o, &e, admin, operator);
    let notice = notice.to_string();
    // The demo has its finding beside the list.
    if let Some(d) = e.get("finding").filter(|d| s(d, "id") == id) {
        let mut f = finding_form(d, &e["fixes"], &ctx);
        f.notice = notice;
        return app.open_form(f);
    }
    let Some(client) = app.client() else { return };
    let enc = super::catalog::urlencode(id);
    app.rt.spawn(async move {
        let d = client.call("GET", &format!("/api/vulnerabilities/findings/{enc}"), &[], None).await;
        let fx = client.call("GET", &format!("/api/vulnerabilities/findings/{enc}/fixes"), &[], None).await.unwrap_or(Value::Null);
        crate::on_ui(move |app, _| match d {
            Ok(d) => {
                let mut f = finding_form(&d, &fx, &ctx);
                f.notice = notice;
                app.open_form(f);
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

// ---- Scan a Server ------------------------------------------------------------------

pub fn scan_form(e: &Value) -> Form {
    let srv: Vec<(String, String)> = servers(e);
    let fields = vec![
        F::new("environmentId", "Server", FK::Select(srv)).hint("Images are exported once per image ID to make their SBOM; later scans reuse it."),
        F::new("host", "Require the Server's own packages (needs its agent with -host-root; agent Servers include them when they can)", FK::Check),
    ];
    let mut f = Form::new("vu-scan", "Scan a Server", "POST", "/api/vulnerabilities/scan", fields);
    f.submit = "Scan".into();
    f.lead = "M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z";
    f.local = Some(|app, body| {
        app.close_form();
        job(app, "/api/vulnerabilities/scan".into(), body);
    });
    f
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "vu-scan" {
        return false;
    }
    if let Some((_, e)) = data(app) {
        app.open_form(scan_form(&e));
    }
    true
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, item: i32) {
    let Some((o, e)) = data(app) else { return };
    if super::vulngov::panel_act(app, &o, &e, sid, id, row, item) {
        return;
    }
    let i = row.max(0) as usize;
    match (sid, id) {
        ("vu-tabs", "tab") => app.ops_tab(row),
        ("vu-findings", "link") => {
            if let Some(f) = list(&e["findings"], "items").get(i) {
                open_finding(app, &s(f, "id"), "");
            }
        }
        (_, "vu-more") => {
            let shown = list(&e["findings"], "items").len();
            edit(|x| x.shown = shown + PAGE);
            app.ops_tab(0);
        }
        ("vu-bar2", "toggle") => {
            edit(|x| match row {
                2 => x.fixable = !x.fixable,
                _ => x.kev = !x.kev,
            });
            app.ops_tab(0);
        }
        _ => {}
    }
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    let Some((o, e)) = data(app) else { return };
    if super::vulngov::panel_pick(app, &o, &e, sid, id, i) {
        return;
    }
    let ix = i.max(0) as usize;
    match (sid, id) {
        ("vu-bar", "row-0") => edit(|x| x.state = ix),
        ("vu-bar", "row-1") => edit(|x| x.priority = ix),
        ("vu-bar", "row-2") => edit(|x| x.severity = ix),
        ("vu-bar", "row-3") => edit(|x| x.server = ix),
        ("vu-bar", "row-4") => edit(|x| x.owner = ix),
        ("vu-bar", "row-5") => edit(|x| x.workflow = ix),
        ("vu-bar", "row-6") => edit(|x| x.ingress = ix),
        ("vu-bar2", "row-1") => edit(|x| x.fix = ix),
        _ => return,
    }
    edit(|x| x.shown = 0);
    app.ops_tab(0);
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    if super::vulngov::panel_edit(app, sid, row, text) {
        return;
    }
    if sid == "vu-bar2" && row == 0 {
        edit(|x| {
            x.q = text.to_string();
            x.shown = 0;
        });
        // The web waits 200 ms after typing; here a search reads on Enter
        // or after the typing settles.
        let typed = text.to_string();
        app.rt.spawn(async move {
            tokio::time::sleep(std::time::Duration::from_millis(400)).await;
            crate::on_ui(move |app, _| {
                if state().q == typed {
                    app.ops_tab(0);
                }
            });
        });
    }
}

// ---- Page and demo ------------------------------------------------------------------

/// The records the web harness serves too (vulnerabilities-demo.json), by
/// path, with "ago:N" N seconds before now.
pub fn demo_data() -> Value {
    let raw: Value = serde_json::from_str(include_str!("../vulnerabilities-demo.json")).unwrap_or_default();
    crate::templates::ago(raw, super::now())
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let st = state();
    let mut findings = d["/vulnerabilities/findings"].clone();
    let want = STATES[st.state.min(7)].0;
    if let Some(items) = findings["items"].as_array_mut() {
        items.retain(|f| match want {
            "open" => s(f, "resolvedAt").is_empty(),
            "overdue" => f["overdue"].as_bool() == Some(true),
            "accepted" => s(f, "workflow") == "accepted",
            _ => true,
        });
        if st.priority > 0 {
            items.retain(|f| s(f, "bucket") == BUCKETS[st.priority - 1]);
        }
        if st.kev {
            items.retain(|f| f["kev"].as_bool() == Some(true));
        }
        let q = st.q.trim().to_lowercase();
        if !q.is_empty() {
            items.retain(|f| format!("{} {} {}", s(f, "advisory"), s(f, "package"), s(&f["artifact"], "name")).to_lowercase().contains(&q));
        }
        let total = items.len();
        findings["total"] = json!(total);
    }
    json!({
        "me": {"id": "u1", "username": "kim", "role": "admin"},
        "environments": [{"id": "e1", "name": "nas-01", "kind": "docker"}, {"id": "e2", "name": "media-02", "kind": "docker"}],
        "findings": findings,
        "finding": d["/vulnerabilities/findings/f1"],
        "fixes": d["/vulnerabilities/findings/f1/fixes"],
        "exceptions": d["/vulnerabilities/exceptions"],
        "gate": d["/vulnerabilities/gate"],
        "plans": d["/vulnerabilities/plans"],
        "plan": d["/vulnerabilities/plans/p1"],
        "runs": d["/vulnerabilities/runs"],
        "reports": d["/vulnerabilities/reports"],
        "drafts": d["/vulnerabilities/drafts"],
    })
}

/// The demo opens a dialog (`vulnerabilities~t:N+formid`).
pub fn demo_form(id: &str) -> Option<Form> {
    let e = demo_extra();
    let o = demo_data()["/vulnerabilities"].clone();
    let ctx = context(&o, &e, true, true);
    match id {
        "finding" => Some(finding_form(&e["finding"], &e["fixes"], &ctx)),
        "scan" => Some(scan_form(&e)),
        _ => super::vulngov::demo_form(id, &o, &e, &ctx),
    }
}

pub static VULNERABILITIES: Spec = Spec {
    slug: "vulnerabilities",
    crumb: "Security & Access › Vulnerabilities",
    title: "Vulnerabilities",
    description: "Known vulnerabilities in the images your Servers run and in their packages, prioritized by exploitation, exposure and criticality.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/vulnerabilities",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Vulnerabilities", 200.0)],
        cells: |_, _| vec![],
        side: |v, _| super::catalog::facts(&s(v, "name"), &[], String::new()),
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "Loading vulnerabilities…",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/vulnerabilities"]]),
    }],
    web: "/#Vulnerabilities",
    live: "api:/vulnerabilities",
    hint: "Findings: a finding opens its fixes and workflow · deleting SBOMs and plans is in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn findings_ask_as_the_web() {
        reset();
        edit(|x| {
            x.priority = 1;
            x.kev = true;
            x.q = " ssh ".into();
        });
        let q = findings_query(&state());
        assert!(q.contains(&("priority", "P1".into())));
        assert!(q.contains(&("kev", "true".into())));
        assert!(q.contains(&("q", "ssh".into())));
        assert!(q.contains(&("state", "open".into())));
        reset();
    }

    #[test]
    fn finding_rows_read_as_the_web() {
        let d = demo_data();
        let f = &d["/vulnerabilities/findings"]["items"][0];
        let r = finding_row(f);
        let cells: Vec<crate::KCell> = slint::Model::iter(&r.cells).collect();
        let prio: Vec<crate::KLine> = slint::Model::iter(&cells[0].lines).collect();
        assert_eq!(prio[0].text.as_str(), "P1");
        assert_eq!(prio[0].sub.as_str(), "Exploited");
        assert_eq!(prio[1].text.as_str(), "81 · critical · EPSS 41%");
        assert_eq!(cells[1].text.as_str(), "CVE-2024-6387");
        let flow: Vec<crate::KLine> = slint::Model::iter(&cells[4].lines).collect();
        assert_eq!(flow[0].sub.as_str(), "Overdue");
        assert_eq!(flow[0].icon.as_str(), "Public, no authentication");
        assert_eq!(bucket_tone("P2"), 2);
        assert_eq!(fix_state("bogus").0, "Not checked for fixes");
    }
}
