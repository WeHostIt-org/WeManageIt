//! Compliance (Security & Access) as the web's page: Overview, Findings,
//! Frameworks, Benchmarks, Policies, Admission, Drift, Waivers,
//! Remediation, Reports and Settings. Findings are filtered, ticked and
//! fixed (a remediation plan) or waived here; a finding opens its controls,
//! rationale, fix, evidence and history. Benchmarks scan and assign,
//! policies are written and previewed, drift is checked, waivers decided
//! and revoked, plans dry-run, sent for approval and run, reports
//! downloaded and the settings saved, all here (cmpwork.rs has the tabs
//! from Policies on).

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s, stat, Items, Spec, Tab};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::{choose, input, muted};
use crate::kube::{one, row, sec, t, table, two, Cx};

pub const TABS: [&str; 11] =
    ["Overview", "Findings", "Frameworks", "Benchmarks", "Policies", "Admission", "Drift", "Waivers", "Remediation", "Reports", "Settings"];

pub const DISCLAIMER: &str = "Automated checks support these controls; they do not establish compliance. Control owners and auditors decide.";

const STATES: [&str; 4] = ["open", "waived", "resolved", "all"];
const SEVERITIES: [&str; 6] = ["", "critical", "high", "medium", "low", "info"];

#[derive(Clone, Default)]
pub(crate) struct State {
    pub tab: i32,
    /// Findings: the state and severity chosen, the words searched and the
    /// findings ticked (by id).
    state: usize,
    severity: usize,
    q: String,
    selected: Vec<String>,
    /// Frameworks: the one shown (empty: the first).
    pub framework: String,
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
    super::cmpwork::reset();
}

/// The web's pct: 86.4%, or — when there is no score.
pub fn pct(v: &Value) -> String {
    v.as_f64().map(|x| format!("{x:.1}%")).unwrap_or_else(|| "—".into())
}

/// The web's when: toLocaleString, or — .
pub fn when(x: &str) -> String {
    if x.is_empty() {
        "—".into()
    } else {
        crate::rows::short_time(x)
    }
}

/// A severity as the web's Badge (neutral, as the web draws it).
pub fn badge(x: &str) -> crate::KCell {
    t(x).tone(14)
}

/// The web's h3 between panels.
pub fn heading(id: &str, words: &str) -> crate::KSec {
    sec(id, 19, words)
}

/// Muted words between panels (the web's muted paragraph).
pub fn words(id: &str, w: &str) -> crate::KSec {
    let mut k = sec(id, 11, "");
    k.note = w.into();
    k
}

pub async fn extra(client: &wemanageit::Client, tab: i32) -> Value {
    let get = |p: String| async move { client.call("GET", &p, &[], None).await.unwrap_or(Value::Null) };
    let st = state();
    let mut out = json!({ "me": get("/api/me".into()).await });
    match tab {
        1 => {
            let q = [("state", STATES[st.state.min(3)]), ("severity", SEVERITIES[st.severity.min(5)]), ("limit", "500")];
            out["findings"] = client.call("GET", "/api/compliance/findings", &q, None).await.unwrap_or(Value::Null);
        }
        2 => {
            out["frameworks"] = get("/api/compliance/frameworks".into()).await;
            let id = if st.framework.is_empty() { s(&out["frameworks"][0], "id").into_owned() } else { st.framework.clone() };
            if !id.is_empty() {
                out["framework"] = get(wemanageit::path("/api/compliance/frameworks/{id}", &[("id", &id)])).await;
            }
        }
        3 => {
            out["assignments"] = get("/api/compliance/assignments".into()).await;
            out["benchmarks"] = get("/api/compliance/benchmarks".into()).await;
            out["endpoints"] = get("/api/compliance/endpoints".into()).await;
        }
        5 => out["admissions"] = get("/api/compliance/admissions".into()).await,
        _ => super::cmpwork::extra(client, tab, &mut out).await,
    }
    out
}

fn overview(p: &super::catalog::Page) -> Value {
    p.items.first().cloned().unwrap_or(Value::Null)
}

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

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let e = p.chart.clone().unwrap_or(Value::Null);
    let tab = p.tab.clamp(0, TABS.len() as i32 - 1);
    edit(|x| x.tab = tab);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(crate::kube::strings(&TABS.map(String::from)));
    st.set_list_tab_counts(slint::ModelRc::default());
    st.set_list_tab(tab);
    st.set_list_title(COMPLIANCE.title.into());
    let (admin, operator) = role(st, &e);
    let bands = match tab {
        0 => overview_tab(&overview(p)),
        1 => findings_tab(&e, operator),
        2 => frameworks_tab(&e, operator),
        3 => benchmarks_tab(&e, admin, operator),
        5 => admissions_tab(&e),
        _ => super::cmpwork::bands(tab, &e, admin, operator),
    };
    crate::panels::show(st, "compliance", COMPLIANCE.description, vec![], bands);
}

// ---- Overview -----------------------------------------------------------------------

fn overview_tab(o: &Value) -> Vec<crate::KBand> {
    if !o.is_object() {
        return vec![one(muted_panel("cmp-loading", "Loading…"))];
    }
    let score = &o["score"];
    let mut top = vec![stat("Effective score", pct(&score["effective"]), &format!("raw {} · {} assets", pct(&score["raw"]), n(score, "assets")), 0)];
    for sev in ["critical", "high", "medium", "low"] {
        top.push(stat(sev, n(&o["open"], sev), "open findings", 14));
    }
    let mut first = sec("cmp-sum", 18, "");
    first.stats = super::model(top);
    let drift: i64 = o["drift"].as_object().map(|m| m.values().filter_map(Value::as_i64).sum()).unwrap_or(0);
    let mut second = sec("cmp-sum2", 18, "");
    second.stats = super::model(vec![
        stat("Drift", drift, &format!("{} new findings this week", n(o, "newThisWeek")), 0),
        stat("Waiting", n(o, "pendingApprovals"), &format!("{} changes blocked in 7 days", n(o, "blockedLast7Days")), 0),
    ]);
    let mut bands = vec![one(first), two(second, sec("cmp-blank", 11, ""), 0.4), one(heading("cmp-h-fw", "Frameworks")), one(words("cmp-disc", DISCLAIMER))];
    let rows = list(o, "frameworks")
        .iter()
        .map(|f| {
            row(vec![
                t(s(f, "name").into_owned()),
                t(pct(&f["score"]["effective"])),
                t(pct(&f["score"]["raw"])),
                t(n(f, "passing").to_string()),
                t(n(f, "failing").to_string()),
                t(n(f, "manual").to_string()),
            ])
        })
        .collect();
    bands.push(one(table(
        sec("cmp-fw", 0, ""),
        &["Framework", "Effective", "Raw", "Passing controls", "Failing controls", "Manual"],
        &[0.3, 0.12, 0.1, 0.19, 0.18, 0.11],
        rows,
    )));
    bands.push(one(heading("cmp-h-low", "Lowest Scores")));
    let lowest = list(o, "lowestAssets");
    if lowest.is_empty() {
        let mut k = sec("cmp-low", 14, "Nothing scanned yet");
        k.note = "Scans run daily; start one from Benchmarks.".into();
        bands.push(one(k));
    } else {
        let rows = lowest
            .iter()
            .map(|a| {
                row(vec![
                    t(s(a, "name").into_owned()),
                    t(pct(&a["score"]["effective"])),
                    t(n(&a["score"], "failed").to_string()),
                    t(n(&a["score"], "waived").to_string()),
                ])
            })
            .collect();
        bands.push(one(table(sec("cmp-low", 0, ""), &["Asset", "Effective", "Failed", "Waived"], &[0.35, 0.25, 0.2, 0.2], rows)));
    }
    let expiring = list(o, "waiversExpiring").len();
    if expiring > 0 {
        // The web's notice: words and a link, sending "link".
        let mut k = sec("cmp-expiring", 32, "");
        k.rows = super::model(vec![row(vec![
            t(format!("{expiring} waiver{} expire within 14 days. ", if expiring == 1 { "" } else { "s" })),
            t("Review Them").link(),
        ])]);
        bands.push(one(k));
    }
    bands
}

pub fn muted_panel(id: &str, words: &str) -> crate::KSec {
    let mut k = sec(id, 2, "");
    k.rows = super::model(vec![muted(words)]);
    k
}

// ---- Findings -----------------------------------------------------------------------

/// The findings shown: the answer for the state and severity, then the
/// words searched (title, asset or check), as Core's q.
fn shown(e: &Value) -> Vec<Value> {
    let q = state().q.trim().to_lowercase();
    list(&e["findings"], "items")
        .iter()
        .filter(|f| q.is_empty() || format!("{} {} {} {}", s(f, "title"), s(f, "assetName"), s(f, "asset"), s(f, "checkId")).to_lowercase().contains(&q))
        .cloned()
        .collect()
}

fn findings_tab(e: &Value, operator: bool) -> Vec<crate::KBand> {
    let st = state();
    let items = shown(e);
    let mut sevs = vec!["Any severity".to_string()];
    sevs.extend(SEVERITIES[1..].iter().map(|x| x.to_string()));
    let bar =
        vec![choose("", &STATES.map(String::from), st.state, ""), choose("", &sevs, st.severity, ""), input("", &st.q, "Search title, asset or check", "")];
    let picked = st.selected.len();
    let buttons = operator && picked > 0;
    let k = if items.is_empty() {
        let mut k = sec("cmp-findings", 14, "No Findings");
        k.note = "Nothing matches, or nothing has been scanned yet.".into();
        k
    } else {
        let rows = items
            .iter()
            .map(|f| {
                let mut tick = t(format!("Select {}", s(f, "title"))).tone(19);
                tick.on = st.selected.contains(&s(f, "id").into_owned());
                row(vec![
                    tick,
                    badge(&s(f, "severity")),
                    t(s(f, "title").into_owned()).link(),
                    t(if s(f, "assetName").is_empty() { s(f, "asset").into_owned() } else { s(f, "assetName").into_owned() }),
                    t(s(f, "source").into_owned()),
                    t(s(f, "state").into_owned()),
                    t(when(&s(f, "lastSeen"))),
                ])
            })
            .collect();
        table(sec("cmp-findings", 0, ""), &["", "Severity", "Finding", "Asset", "Source", "State", "Last seen"], &[0.05, 0.1, 0.2, 0.15, 0.1, 0.07, 0.15], rows)
    };
    // The search takes what the selects and buttons leave of the line.
    let mut f = crate::panels::filters("cmp-find-bar", bar, &[160.0, 160.0, if buttons { 380.0 } else { 700.0 }]);
    if buttons {
        f.actions =
            super::model(vec![crate::kube::act("cmp-fix", &format!("Fix Selected ({picked})"), true), crate::kube::act("cmp-waive", "Request Waiver", false)]);
    }
    vec![one(f), one(k)]
}

/// A finding as the web's dialog: severity, asset and check; rationale;
/// fix; evidence; controls; history; the disclaimer.
fn finding_form(d: &Value) -> Form {
    let mut fields = vec![F::line(
        "",
        &[(&s(d, "severity"), 10), (&format!("{} · {}", if s(d, "assetName").is_empty() { s(d, "asset") } else { s(d, "assetName") }, s(d, "checkId")), 0)],
    )];
    if !s(d, "rationale").is_empty() {
        fields.push(F::line("", &[(&s(d, "rationale"), 4)]));
    }
    let fix = s(&d["fix"], "text");
    fields.push(F::line("", &[("Fix", 5)]));
    fields.push(F::line("", &[(if fix.is_empty() { "No suggested fix." } else { &fix }, 4)]));
    fields.push(F::line("", &[("Evidence", 5)]));
    let mut ev = F::new("", "", FK::Multi);
    ev.value = serde_json::to_string_pretty(&d["evidence"]).unwrap_or_default();
    ev.mono = true;
    ev.disabled = true;
    ev.rows = ev.value.lines().count().clamp(2, 12) as u32;
    fields.push(ev);
    fields.push(F::line("", &[("Controls", 5)]));
    let controls: Vec<String> = list(d, "controls").iter().map(|c| format!("{} {} ({})", s(c, "framework"), s(c, "control"), s(c, "strength"))).collect();
    fields.push(F::line("", &[(&if controls.is_empty() { "None".to_string() } else { controls.join(", ") }, 4)]));
    fields.push(F::line("", &[("History", 5)]));
    for ev in list(d, "events") {
        fields.push(F::line("", &[(&format!("• {} — {} {}", when(&s(ev, "at")), s(ev, "kind"), s(ev, "actor")), 0)]));
    }
    fields.push(F::line("", &[(DISCLAIMER, 4)]));
    let mut f = Form::new("cmp-finding", &s(d, "title"), "GET", "", fields);
    f.wide = true;
    // Only the X closes it, as the web's Modal.
    f.submit = String::new();
    f.cancel = String::new();
    f
}

fn open_finding(app: &crate::App, id: &str, e: &Value) {
    // The demo has its finding beside the list.
    if let Some(d) = e.get("finding").filter(|d| s(d, "id") == id) {
        return app.open_form(finding_form(d));
    }
    let Some(client) = app.client() else { return };
    let path = wemanageit::path("/api/compliance/findings/{id}", &[("id", id)]);
    app.rt.spawn(async move {
        let r = client.call("GET", &path, &[], None).await;
        crate::on_ui(move |app, _| match r {
            Ok(d) => app.open_form(finding_form(&d)),
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

/// Request a Waiver for the findings ticked, as the web's WaiverForm.
fn waiver_form(findings: &[String], owner: &str) -> Form {
    let in30 = crate::rows::date(super::now() / 86_400 + 30);
    let mut expires =
        F::text("expires", "Expires").hint("Required: at most 365 days, 90 for critical findings. High and critical waivers need an approval.").required();
    expires.value = in30;
    let fields = vec![
        F::new(
            "kind",
            "Kind",
            FK::Select(vec![
                ("accept".into(), "Accept the risk".into()),
                ("compensating".into(), "Compensating control".into()),
                ("false-positive".into(), "False positive".into()),
            ]),
        ),
        F::new("reason", "Reason", FK::Multi).required(),
        expires,
    ];
    let mut f = Form::new("cmp-waive", &format!("Waive {} Finding(s)", findings.len()), "POST", "/api/compliance/waivers", fields);
    f.base = json!({"findings": findings, "ownerId": owner});
    f.submit = "Request Waiver".into();
    f.ready = |f| f.get("reason").is_some_and(|x| !x.value.trim().is_empty());
    f.shape = |_, body| {
        let day = body["expires"].as_str().unwrap_or("").trim().to_string();
        body["expiresAt"] = json!(format!("{day}T23:59:00Z"));
        if let Some(m) = body.as_object_mut() {
            m.remove("expires");
        }
    };
    f.done = "Waiver requested.".into();
    f.saved = Some(|app| {
        edit(|x| x.selected.clear());
        app.ops_tab(1);
    });
    f
}

fn plan_selected(app: &crate::App) {
    let ids = state().selected;
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("POST", "/api/compliance/plans", &[], Some(json!({"findings": ids}))).await;
        crate::on_ui(move |app, _| match r {
            Ok(_) => {
                edit(|x| x.selected.clear());
                app.summary("Plan created: see Remediation.");
                app.ops_tab(1);
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

// ---- Frameworks ---------------------------------------------------------------------

fn frameworks_tab(e: &Value, operator: bool) -> Vec<crate::KBand> {
    let all = list(e, "frameworks");
    let fw = &e["framework"];
    let names: Vec<String> = all.iter().map(|f| format!("{} {}", s(f, "name"), s(f, "version"))).collect();
    let at = all.iter().position(|f| s(f, "id") == s(fw, "id")).unwrap_or(0);
    let bar = crate::panels::filters("cmp-fw-bar", vec![choose("", &names, at, "")], &[260.0]);
    let mut note = sec("cmp-fw-note", 4, "");
    note.note = DISCLAIMER.into();
    note.note_tone = 0;
    let mut bands = vec![one(bar), one(note)];
    if fw.is_object() {
        let rows = list(fw, "controls")
            .iter()
            .map(|c| {
                let checks = list(c, "checks").len();
                let manual = c["manual"].as_bool() == Some(true) && operator;
                let state = s(c, "state").into_owned();
                row(vec![
                    t(s(c, "control").into_owned()),
                    t(s(c, "title").into_owned()),
                    badge(&state),
                    t(n(c, "passed").to_string()),
                    t(n(c, "failed").to_string()),
                    t(n(c, "waived").to_string()),
                    t(format!("{checks}{}", if manual { " · manual evidence" } else { "" })),
                ])
            })
            .collect();
        bands.push(one(table(
            sec("cmp-controls", 0, ""),
            &["Control", "Title", "State", "Passed", "Failed", "Waived", "Checks"],
            &[0.08, 0.4, 0.12, 0.09, 0.09, 0.09, 0.13],
            rows,
        )));
    }
    bands
}

// ---- Benchmarks ---------------------------------------------------------------------

fn benchmarks_tab(e: &Value, admin: bool, operator: bool) -> Vec<crate::KBand> {
    let benches = list(e, "benchmarks");
    let name_of = |id: &str| benches.iter().find(|b| s(b, "id") == id).map(|b| s(b, "name").into_owned()).unwrap_or_else(|| id.to_string());
    let lone = |label: &str| {
        let mut c = t("");
        if admin {
            c.button = label.into();
        }
        c
    };
    let rows = list(e, "assignments")
        .iter()
        .map(|a| {
            row(vec![
                t(name_of(&s(a, "benchmarkId"))),
                t(s(a, "schedule").into_owned()),
                t(if a["enabled"].as_bool() == Some(true) { "yes" } else { "no" }),
                t(when(&s(a, "lastRun"))),
                lone("Scan Now"),
            ])
        })
        .collect();
    let mut bands = vec![
        one(heading("cmp-h-as", "Assignments")),
        one(table(sec("cmp-assign", 0, ""), &["Benchmark", "Schedule", "Enabled", "Last run", ""], &[0.3, 0.15, 0.12, 0.25, 0.18], rows)),
        one(heading("cmp-h-bm", "Benchmarks")),
    ];
    let rows = benches
        .iter()
        .map(|b| {
            let checks = list(b, "checks").len();
            row(vec![
                t(s(b, "name").into_owned()),
                t(s(b, "assetKind").into_owned()),
                t(s(b, "source").into_owned()),
                t(if checks == 0 { "from the tool".to_string() } else { checks.to_string() }),
                lone("Assign to All"),
            ])
        })
        .collect();
    bands.push(one(table(sec("cmp-bench", 0, ""), &["Benchmark", "Assets", "Source", "Checks", ""], &[0.3, 0.15, 0.15, 0.2, 0.2], rows)));
    bands.push(one(heading("cmp-h-tls", "TLS Endpoints")));
    let rows = list(e, "endpoints")
        .iter()
        .map(|x| {
            let posture = &x["posture"];
            row(vec![
                t(format!("{}:{}{}", s(x, "host"), n(x, "port"), if x["internal"].as_bool() == Some(true) { " (internal)" } else { "" })),
                t(s(x, "source").into_owned()),
                t(if x["daysLeft"].is_number() { format!("{} days left", n(x, "daysLeft")) } else { "—".into() }),
                t(if posture.is_object() { format!("{} passed, {} failed", n(posture, "passed"), n(posture, "failed")) } else { "not checked".into() }),
            ])
        })
        .collect();
    bands.push(one(table(sec("cmp-tls", 0, ""), &["Endpoint", "Source", "Certificate", "Posture"], &[0.35, 0.2, 0.2, 0.25], rows)));
    if !operator {
        bands.push(one(words("cmp-tls-note", "Operators and administrators start scans.")));
    }
    bands
}

/// Starts a job and shows it, as the web's JobDialog.
pub(crate) fn job(app: &crate::App, path: &'static str, body: Value) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("POST", path, &[], Some(body)).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => app.show_job_id(s(&v, "id").into_owned()),
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

fn assign(app: &crate::App, id: &str) {
    let Some(client) = app.client() else { return };
    let body = json!({"benchmarkId": id, "schedule": "daily"});
    app.rt.spawn(async move {
        let r = client.call("POST", "/api/compliance/assignments", &[], Some(body)).await;
        crate::on_ui(move |app, _| match r {
            Ok(_) => app.ops_tab(3),
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

// ---- Admission ----------------------------------------------------------------------

fn admissions_tab(e: &Value) -> Vec<crate::KBand> {
    let all = list(e, "admissions");
    if all.is_empty() {
        let mut k = sec("cmp-adm", 14, "No Admission Decisions");
        k.note = "Changes that break admission policies are listed here.".into();
        return vec![one(k)];
    }
    let rows = all
        .iter()
        .map(|a| {
            let breaches: Vec<String> = list(a, "breaches").iter().map(|b| format!("{}: {}", s(b, "name"), s(b, "message"))).collect();
            row(vec![
                t(when(&s(a, "at"))),
                t(format!("{}: {}", s(a, "hook"), s(a, "subject"))),
                badge(&s(a, "outcome")),
                t(breaches.join("; ")),
                t(s(a, "actor").into_owned()),
            ])
        })
        .collect();
    vec![one(table(sec("cmp-adm", 0, ""), &["When", "Change", "Outcome", "Breaches", "By"], &[0.2, 0.2, 0.12, 0.38, 0.1], rows))]
}

// ---- Clicks -------------------------------------------------------------------------

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, item: i32) {
    let Some((_, e)) = data(app) else { return };
    if super::cmpwork::panel_act(app, &e, sid, id, row, item) {
        return;
    }
    let i = row.max(0) as usize;
    match (sid, id) {
        ("cmp-sum", "stat") if row >= 1 => app.ops_tab(1),
        ("cmp-expiring", "link") => app.ops_tab(7),
        (_, "cmp-fix") => plan_selected(app),
        (_, "cmp-waive") => {
            let owner = s(&e["me"], "id").into_owned();
            app.open_form(waiver_form(&state().selected, &owner));
        }
        ("cmp-findings", "link") => {
            if let Some(f) = shown(&e).get(i) {
                open_finding(app, &s(f, "id"), &e);
            }
        }
        ("cmp-findings", "cell-check") => {
            if let Some(f) = shown(&e).get(i) {
                let fid = s(f, "id").into_owned();
                edit(|x| {
                    if let Some(at) = x.selected.iter().position(|y| *y == fid) {
                        x.selected.remove(at);
                    } else {
                        x.selected.push(fid);
                    }
                });
                app.render();
            }
        }
        ("cmp-assign", "cell-button") => {
            if let Some(a) = list(&e, "assignments").get(i) {
                job(app, "/api/compliance/scans", json!({"assignmentId": s(a, "id")}));
            }
        }
        ("cmp-bench", "cell-button") => {
            if let Some(b) = list(&e, "benchmarks").get(i) {
                assign(app, &s(b, "id"));
            }
        }
        _ => {}
    }
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    if super::cmpwork::panel_pick(app, sid, id, i) {
        return;
    }
    let ix = i.max(0) as usize;
    match (sid, id) {
        ("cmp-find-bar", "row-0") => {
            edit(|x| {
                x.state = ix.min(STATES.len() - 1);
                x.selected.clear();
            });
            app.ops_tab(1);
        }
        ("cmp-find-bar", "row-1") => {
            edit(|x| {
                x.severity = ix.min(SEVERITIES.len() - 1);
                x.selected.clear();
            });
            app.ops_tab(1);
        }
        ("cmp-fw-bar", "row-0") => {
            let Some((_, e)) = data(app) else { return };
            if let Some(f) = list(&e, "frameworks").get(ix) {
                let fid = s(f, "id").into_owned();
                edit(|x| x.framework = fid);
                app.ops_tab(2);
            }
        }
        _ => {}
    }
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    if super::cmpwork::panel_edit(app, sid, row, text) {
        return;
    }
    if sid == "cmp-find-bar" && row == 2 {
        edit(|x| x.q = text.to_string());
        app.render();
    }
}

// ---- Page and demo ------------------------------------------------------------------

/// The records the web harness serves too (compliance-demo.json), by path,
/// with "ago:N" N seconds before now.
pub fn demo_data() -> Value {
    let raw: Value = serde_json::from_str(include_str!("../compliance-demo.json")).unwrap_or_default();
    crate::templates::ago(raw, super::now())
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let st = state();
    let fw = if st.framework.is_empty() { "cis-docker".to_string() } else { st.framework.clone() };
    let mut findings = d["/compliance/findings"].clone();
    let (want, sev) = (STATES[st.state.min(3)], SEVERITIES[st.severity.min(5)]);
    if let Some(items) = findings["items"].as_array_mut() {
        items.retain(|f| (want == "all" || s(f, "state") == want) && (sev.is_empty() || s(f, "severity") == sev));
    }
    json!({
        "me": {"id": "u1", "username": "kim", "role": "admin"},
        "findings": findings,
        "finding": d["/compliance/findings/c1"],
        "frameworks": d["/compliance/frameworks"],
        "framework": d[format!("/compliance/frameworks/{fw}").as_str()],
        "assignments": d["/compliance/assignments"],
        "benchmarks": d["/compliance/benchmarks"],
        "endpoints": d["/compliance/endpoints"],
        "policies": d["/compliance/policies"],
        "templates": d["/compliance/policies/templates"],
        "admissions": d["/compliance/admissions"],
        "drift": d["/compliance/drift"],
        "waivers": d["/compliance/waivers"],
        "plans": d["/compliance/plans"],
        "reports": d["/compliance/reports"],
        "settings": d["/compliance/settings"],
    })
}

/// The demo opens a tab's dialog (`compliance~t:N+formid`).
pub fn demo_form(id: &str) -> Option<Form> {
    let e = demo_extra();
    match id {
        "finding" => Some(finding_form(&e["finding"])),
        "waive" => Some(waiver_form(&["c1".into(), "c2".into()], "u1")),
        _ => super::cmpwork::demo_form(id, &e),
    }
}

/// The demo ticks findings (`compliance~t:1+tick`).
pub fn demo_tick() {
    edit(|x| x.selected = vec!["c1".into(), "c2".into()]);
}

pub static COMPLIANCE: Spec = Spec {
    slug: "compliance",
    crumb: "Security & Access › Compliance",
    title: "Compliance",
    description: "Hardening benchmarks, policies as code, configuration drift, waivers and auditor reports for the Servers, Stacks, clusters and endpoints you may see.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/compliance/overview",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Compliance", 200.0)],
        cells: |_, _| vec![],
        side: |v, _| super::catalog::facts(&s(v, "name"), &[], String::new()),
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "Loading compliance…",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/compliance/overview"]]),
    }],
    web: "/#Compliance",
    live: "api:/compliance",
    hint: "Findings: tick to fix or waive · a finding opens its fix and evidence · importing frameworks and deleting policies, plans and endpoints are in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn findings_filter_by_words() {
        let e = demo_extra();
        assert_eq!(shown(&e).len(), 4);
        edit(|x| x.q = "ROOT".into());
        assert_eq!(shown(&e).len(), 1);
        reset();
        assert_eq!(pct(&json!(86.44)), "86.4%");
        assert_eq!(pct(&Value::Null), "—");
    }
}
