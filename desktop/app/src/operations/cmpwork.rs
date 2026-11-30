//! Compliance › Policies, Drift, Waivers, Remediation, Reports and
//! Settings, as the web's: a policy written and previewed in a dialog,
//! Check for Drift Now and a change's diff, waivers decided and revoked,
//! plans dry-run, sent for approval and run, reports downloaded and the
//! settings saved in the page.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s};
use super::compliance::{badge, job, when, words, DISCLAIMER};
use super::draft::{self, field, Kind};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::choose;
use crate::kube::{act, one, row, sec, t, table, Cx};

const REPORTS: [&str; 6] = ["framework", "asset", "waivers", "drift", "admissions", "executive"];
const REPORT_FRAMEWORKS: [&str; 6] = ["soc2-2017", "iso27001-2022", "cis-controls-v8", "cis-linux", "cis-docker", "cis-kubernetes"];
const FORMATS: [&str; 3] = ["pdf", "csv", "json"];
const ADMISSION: [&str; 5] = ["off", "audit", "warn", "approve", "enforce"];
const SEVERITY: [&str; 5] = ["critical", "high", "medium", "low", "info"];

#[derive(Clone, Default)]
struct State {
    /// Reports: the report, framework and format chosen.
    report: usize,
    framework: usize,
    format: usize,
    /// Settings as edited (Null: as read).
    settings: Value,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
}

fn state() -> State {
    STATE.with(|x| x.borrow().clone())
}

fn edit(f: impl FnOnce(&mut State)) {
    STATE.with(|x| f(&mut x.borrow_mut()));
}

pub fn reset() {
    STATE.with(|x| *x.borrow_mut() = State::default());
}

pub async fn extra(client: &wemanageit::Client, tab: i32, out: &mut Value) {
    let get = |p: &'static str| async move { client.call("GET", p, &[], None).await.unwrap_or(Value::Null) };
    match tab {
        4 => {
            out["policies"] = get("/api/compliance/policies").await;
            out["templates"] = get("/api/compliance/policies/templates").await;
        }
        6 => out["drift"] = get("/api/compliance/drift").await,
        7 => out["waivers"] = get("/api/compliance/waivers").await,
        8 => out["plans"] = get("/api/compliance/plans").await,
        9 => out["reports"] = get("/api/compliance/reports").await,
        10 => out["settings"] = get("/api/compliance/settings").await,
        _ => {}
    }
}

pub fn bands(tab: i32, e: &Value, admin: bool, operator: bool) -> Vec<crate::KBand> {
    match tab {
        4 => policies(e, operator),
        6 => drift(e, operator),
        7 => waivers(e, admin),
        8 => plans(e, admin, operator),
        9 => reports(e),
        _ => settings(e, admin),
    }
}

fn empty(id: &str, title: &str, note: &str) -> crate::KSec {
    let mut k = sec(id, 14, title);
    k.note = note.into();
    k
}

// ---- Policies -----------------------------------------------------------------------

fn editable(p: &Value, operator: bool) -> bool {
    operator && p["readOnly"].as_bool() != Some(true)
}

fn policies(e: &Value, operator: bool) -> Vec<crate::KBand> {
    let mut bands = vec![];
    if operator {
        let mut names = vec!["New policy from a template…".to_string()];
        names.extend(list(e, "templates").iter().map(|x| s(x, "name").into_owned()));
        let mut bar = crate::panels::filters("cmp-pol-bar", vec![choose("", &names, 0, "")], &[240.0]);
        bar.actions = super::model(vec![act("cmp-pol-new", "New CEL Policy", false)]);
        bands.push(one(bar));
    }
    let rows = list(e, "policies")
        .iter()
        .map(|p| {
            let name = t(s(p, "name").into_owned());
            let subjects: Vec<String> = list(p, "subjects").iter().filter_map(|x| x.as_str().map(String::from)).collect();
            row(vec![
                if editable(p, operator) { name.link() } else { name },
                t(subjects.join(", ")),
                t(s(p, "admission").into_owned()),
                badge(&s(p, "severity")),
                t(n(p, "openFindings").to_string()),
                t(format!("{}{}", s(p, "origin"), if p["readOnly"].as_bool() == Some(true) { " (read-only)" } else { "" })),
            ])
        })
        .collect();
    bands.push(one(table(
        sec("cmp-policies", 0, ""),
        &["Policy", "Applies to", "Admission", "Severity", "Open", "Origin"],
        &[0.26, 0.2, 0.13, 0.13, 0.08, 0.2],
        rows,
    )));
    bands
}

fn options(xs: &[&str]) -> Vec<(String, String)> {
    xs.iter().map(|x| (x.to_string(), x.to_string())).collect()
}

/// New Policy or Change a Policy, as the web's dialog: the condition and
/// message are CEL, unless a template supplies them.
pub fn policy_form(p: &Value) -> Form {
    let id = s(p, "id").into_owned();
    let mut fields = vec![F::text("name", "Name")];
    fields.push(F::text("subjects", "Applies to").hint("compose, container, manifest, image, server, endpoint, asset, promotion, flow, action"));
    let templated = !s(p, "template").is_empty() && id.is_empty();
    if templated {
        fields.push(F::line("", &[(&format!("The template {} supplies the condition and message.", s(p, "template")), 4)]));
    } else {
        let mut expr = F::new("expr", "Condition (CEL, true passes)", FK::Multi);
        expr.rows = 6;
        let mut msg = F::new("message", "Message (CEL string)", FK::Multi);
        msg.rows = 2;
        fields.push(expr);
        fields.push(msg);
    }
    fields.push(
        F::new("admission", "At admission", FK::Select(options(&ADMISSION)))
            .hint("approve holds the change for an approval of exactly that content, valid 24 hours on that server"),
    );
    fields.push(F::new("severity", "Severity", FK::Select(options(&SEVERITY))));
    let (method, path) = if id.is_empty() {
        ("POST", "/api/compliance/policies".to_string())
    } else {
        ("PUT", wemanageit::path("/api/compliance/policies/{id}", &[("id", &id)]))
    };
    let mut f = Form::new("cmp-policy", if id.is_empty() { "New Policy" } else { "Change a Policy" }, method, path, fields);
    for x in f.fields.iter_mut() {
        match x.key {
            "name" => x.value = s(p, "name").into_owned(),
            "subjects" => x.value = list(p, "subjects").iter().filter_map(Value::as_str).collect::<Vec<_>>().join(", "),
            "expr" => x.value = s(p, "expr").into_owned(),
            "message" => x.value = s(p, "message").into_owned(),
            "admission" => x.chosen = ADMISSION.iter().position(|a| *a == s(p, "admission")).unwrap_or(1),
            "severity" => x.chosen = SEVERITY.iter().position(|a| *a == s(p, "severity")).unwrap_or(2),
            _ => {}
        }
    }
    // The web sends the policy as edited.
    f.base = p.clone();
    f.wide = true;
    // Preview on Inventory, then Save, at the left with no Cancel, as the
    // web's button row.
    f.submit = String::new();
    f.cancel = String::new();
    f.buttons = vec![("cmp-pol-preview", "Preview on Inventory".into()), ("cmp-pol-save", "Save".into())];
    f.button_main = "cmp-pol-save";
    f.button_leads = vec![""; 2];
    f.shape = |_, body| {
        let subjects: Vec<String> = body["subjects"].as_str().unwrap_or("").split(',').map(|x| x.trim().to_string()).filter(|x| !x.is_empty()).collect();
        body["subjects"] = json!(subjects);
    };
    f.done = "Policy saved.".into();
    f.saved = Some(|app| app.ops_tab(4));
    f
}

/// Preview on Inventory: the draft condition run on every visible asset
/// of its first subject.
pub fn form_button(app: &crate::App, id: &str) -> bool {
    if id == "cmp-pol-save" {
        app.form_send(None);
        return true;
    }
    if id != "cmp-pol-preview" {
        return false;
    }
    let body = app.form.borrow().as_ref().and_then(|f| {
        let get = |k: &str| f.get(k).map(|x| x.value.clone()).unwrap_or_default();
        let subject = get("subjects").split(',').map(|x| x.trim().to_string()).find(|x| !x.is_empty())?;
        let expr = if f.get("expr").is_some() { get("expr") } else { s(&f.base, "expr").into_owned() };
        if expr.trim().is_empty() {
            return None;
        }
        let params = if f.base["params"].is_object() { f.base["params"].clone() } else { json!({}) };
        Some(json!({"expr": expr, "message": get("message"), "params": params, "subject": subject, "inventory": true}))
    });
    if let Some(body) = body {
        app.form_call("POST", "/api/compliance/policies/test".into(), Some(body), |r| {
            if !s(r, "error").is_empty() {
                return s(r, "error").into_owned();
            }
            let failing = list(r, "failing");
            let names: Vec<String> = failing.iter().take(5).map(|f| s(f, "name").into_owned()).collect();
            format!("{} of {} would fail{}", failing.len(), n(r, "checked"), if names.is_empty() { String::new() } else { format!(": {}", names.join(", ")) })
        });
    }
    true
}

// ---- Drift --------------------------------------------------------------------------

fn detector(x: &str) -> String {
    if x == "git-stack" {
        "Git Stack".into()
    } else {
        x.to_string()
    }
}

fn drift(e: &Value, operator: bool) -> Vec<crate::KBand> {
    let mut bands = vec![];
    if operator {
        let mut bar = crate::panels::filters("cmp-drift-bar", vec![], &[]);
        bar.actions = super::model(vec![act("cmp-drift-check", "Check for Drift Now", false)]);
        bands.push(one(bar));
    }
    let all = list(e, "drift");
    if all.is_empty() {
        bands.push(one(empty("cmp-drift", "No Drift", "What runs matches what was saved, deployed and approved.")));
        return bands;
    }
    let rows = all
        .iter()
        .map(|d| {
            let key = t(s(d, "key").into_owned());
            row(vec![
                t(if s(d, "assetName").is_empty() { s(d, "asset").into_owned() } else { s(d, "assetName").into_owned() }).sub(detector(&s(d, "detector"))),
                if s(d, "diff").is_empty() { key } else { key.link() },
                t(s(d, "kind").into_owned()),
                t(s(d, "desired").into_owned()),
                t(s(d, "actual").into_owned()),
                t(when(&s(d, "firstSeen"))),
            ])
        })
        .collect();
    bands.push(one(table(sec("cmp-drift", 0, ""), &["Asset", "Item", "Kind", "Desired", "Actual", "Since"], &[0.17, 0.17, 0.1, 0.18, 0.18, 0.2], rows)));
    bands
}

/// A change's diff (redacted by Core), as the web's dialog.
pub fn diff_form(d: &Value) -> Form {
    let mut x = F::new("", "", FK::Multi);
    x.value = s(d, "diff").into_owned();
    x.mono = true;
    x.disabled = true;
    x.rows = x.value.lines().count().clamp(3, 20) as u32;
    let mut f = Form::new("cmp-diff", &s(d, "key"), "GET", "", vec![x]);
    f.wide = true;
    f.submit = String::new();
    f.cancel = String::new();
    f
}

// ---- Waivers ------------------------------------------------------------------------

/// A waiver's buttons, in order: Approve and Reject (an administrator, a
/// pending compliance waiver), then Revoke (active or pending).
fn waiver_buttons(w: &Value, admin: bool) -> Vec<&'static str> {
    let mut out = vec![];
    let own = s(w, "source") == "compliance";
    let status = s(w, "status");
    if own && admin && status == "pending" {
        out.extend(["Approve", "Reject"]);
    }
    if own && (status == "active" || status == "pending") {
        out.push("Revoke");
    }
    out
}

fn waivers(e: &Value, admin: bool) -> Vec<crate::KBand> {
    let all = list(e, "waivers");
    if all.is_empty() {
        return vec![one(empty("cmp-waivers", "No Waivers", "Accepted risk, with owners and expiry dates, is listed here."))];
    }
    let rows = all
        .iter()
        .map(|w| {
            let mut reason = t(s(w, "reason").into_owned());
            if s(w, "source") != "compliance" {
                reason.sub = "(vulnerability exception)".into();
            }
            let mut owner = t(s(w, "ownerName").into_owned());
            if s(w, "source") == "compliance" && w["ownerActive"].as_bool() == Some(false) {
                owner.lines = super::model(vec![crate::KLine { kind: 10, text: owner.text.clone(), sub: "owner left".into(), ..Default::default() }]);
                owner.text = "".into();
            }
            let b = waiver_buttons(w, admin);
            let mut first = t("");
            let mut second = t("");
            if let Some(x) = b.first() {
                first.button = (*x).into();
            }
            if let Some(x) = b.get(1) {
                first.button2 = (*x).into();
                first.plain2 = true;
            }
            if let Some(x) = b.get(2) {
                second.button = (*x).into();
            }
            row(vec![
                reason,
                t(s(w, "kind").into_owned()),
                badge(&s(w, "severity")),
                owner,
                t(crate::rows::short_time(&s(w, "expiresAt")).split(", ").next().unwrap_or("").to_string()),
                t(s(w, "status").into_owned()),
                first,
                second,
            ])
        })
        .collect();
    vec![one(table(
        sec("cmp-waivers", 0, ""),
        &["Reason", "Kind", "Severity", "Owner", "Expires", "Status", "", ""],
        &[0.22, 0.11, 0.08, 0.13, 0.09, 0.07, 0.18, 0.12],
        rows,
    ))]
}

fn decide(app: &crate::App, w: &Value, label: &str) {
    let id = s(w, "id").into_owned();
    let (method, path, body) = match label {
        "Approve" | "Reject" => {
            ("POST", format!("{}/decision", wemanageit::path("/api/compliance/waivers/{id}", &[("id", &id)])), Some(json!({"approve": label == "Approve"})))
        }
        _ => ("DELETE", wemanageit::path("/api/compliance/waivers/{id}", &[("id", &id)]), None),
    };
    call(app, method, path, body, 7);
}

// ---- Remediation --------------------------------------------------------------------

fn plan_buttons(p: &Value, admin: bool, operator: bool) -> Vec<&'static str> {
    let status = s(p, "status");
    let mut out = vec![];
    if operator {
        out.push("Dry Run");
    }
    if operator && (status == "draft" || status == "rejected") {
        out.push("Request Approval");
    }
    if admin && status == "approved" {
        out.push("Run");
    }
    out
}

fn plans(e: &Value, admin: bool, operator: bool) -> Vec<crate::KBand> {
    let all = list(e, "plans");
    if all.is_empty() {
        return vec![one(empty("cmp-plans", "No Plans", "Select findings and choose Fix selected to build a plan."))];
    }
    all.iter()
        .enumerate()
        .map(|(i, p)| {
            // The web's plan: its name and status Badge, its steps, then
            // its buttons (Run the primary one).
            let mut k = sec(&format!("cmp-plan-{i}"), 19, &s(p, "name"));
            k.meta = s(p, "status").into_owned().into();
            k.rows = super::model(
                list(p, "steps")
                    .iter()
                    .map(|x| {
                        let status = if s(x, "status").is_empty() { String::new() } else { format!(" — {}", s(x, "status")) };
                        row(vec![t(format!("{}: {} ({}){status}", s(x, "name"), s(x, "label"), list(x, "findings").len()))])
                    })
                    .collect(),
            );
            k.buttons = super::model(plan_buttons(p, admin, operator).iter().map(|b| act(&format!("cmp-plan-do-{b}"), b, *b == "Run")).collect());
            one(k)
        })
        .collect()
}

fn plan_act(app: &crate::App, p: &Value, label: &str) {
    let id = s(p, "id").into_owned();
    let base = wemanageit::path("/api/compliance/plans/{id}", &[("id", &id)]);
    let (path, body) = match label {
        "Dry Run" => (format!("{base}/dry-run"), None),
        "Request Approval" => (format!("{base}/approval"), None),
        _ => (format!("{base}/run"), Some(json!({"when": "now"}))),
    };
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("POST", &path, &[], body).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => {
                // A job (Dry Run, Run) opens as the web's JobDialog.
                if !s(&v, "state").is_empty() && !s(&v, "id").is_empty() {
                    app.show_job_id(s(&v, "id").into_owned());
                }
                app.ops_tab(8);
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

// ---- Reports ------------------------------------------------------------------------

fn reports(e: &Value) -> Vec<crate::KBand> {
    let st = state();
    let mut bar = vec![choose("", &REPORTS.map(String::from), st.report, "")];
    let mut widths = vec![160.0];
    if st.report == 0 {
        bar.push(choose("", &REPORT_FRAMEWORKS.map(String::from), st.framework, ""));
        widths.push(170.0);
    }
    bar.push(choose("", &FORMATS.map(String::from), st.format, ""));
    widths.push(160.0);
    let mut k = crate::panels::filters("cmp-rep-bar", bar, &widths);
    k.actions = super::model(vec![act("cmp-rep-download", "Download", false)]);
    let rows = list(e, "reports")
        .iter()
        .map(|r| {
            let sha = s(r, "sha256");
            row(vec![
                t(when(&s(r, "at"))),
                t(s(r, "kind").into_owned()),
                t(s(r, "format").into_owned()),
                t(format!("{}…", sha.chars().take(16).collect::<String>())).mono(),
                t(s(r, "actor").into_owned()),
            ])
        })
        .collect();
    vec![
        one(k),
        one(words("cmp-rep-note", &format!("{DISCLAIMER} Reports cover the assets you may see; each file's SHA-256 is recorded below."))),
        one(table(sec("cmp-reports", 0, ""), &["When", "Report", "Format", "SHA-256", "By"], &[0.25, 0.18, 0.12, 0.3, 0.15], rows)),
    ]
}

fn download(app: &crate::App) {
    let st = state();
    let kind = REPORTS[st.report.min(5)];
    let format = FORMATS[st.format.min(2)];
    let framework = REPORT_FRAMEWORKS[st.framework.min(5)];
    let Some(client) = app.client() else { return };
    app.summary("Downloading…");
    app.rt.spawn(async move {
        let path = wemanageit::path("/api/compliance/reports/{kind}", &[("kind", kind)]);
        let r = client.download(&path, &[("format", format), ("framework", framework)]).await;
        crate::on_ui(move |app, _| match r {
            Ok(bytes) => {
                // CSV comes as a ZIP of its tables.
                let name = format!("compliance-{kind}.{}", if format == "csv" { "zip" } else { format });
                match wmi_desktop_platform::save_download(&name, &bytes) {
                    Ok(saved) => app.summary(format!("Saved {saved} to Downloads.")),
                    Err(e) => app.summary(format!("Not saved: {e}")),
                }
                app.ops_tab(9);
            }
            Err(e) => app.summary(format!("Not saved: {}", crate::pages::explain(&e))),
        });
    });
}

// ---- Settings -----------------------------------------------------------------------

fn setting_fields(admin: bool) -> Vec<draft::Field> {
    let num = |ptr: &str, label: &str| {
        let mut f = field(ptr, label, Kind::Number).off(!admin);
        f.half = false;
        f
    };
    vec![
        num("/scanHours", "Hours between scheduled scans"),
        num("/tlsHours", "Hours between TLS checks"),
        num("/driftMinutes", "Minutes between drift checks"),
        num("/gitStacks/graceMinutes", "Minutes Git Stack drift lasts before it is a finding"),
        num("/gitStacks/behindAlertHours", "Hours behind origin before it is a medium finding (0: never)"),
        num("/resultDays", "Keep scan results (days)"),
        num("/scoreDays", "Keep score history (days)"),
    ]
}

fn settings_now(e: &Value) -> Value {
    let d = state().settings;
    if d.is_object() {
        d
    } else {
        e["settings"].clone()
    }
}

fn settings(e: &Value, admin: bool) -> Vec<crate::KBand> {
    if !e["settings"].is_object() {
        return vec![];
    }
    let (rows, widths, _) = draft::rows(&setting_fields(admin), &settings_now(e));
    let mut k = sec("cmp-settings", 16, "");
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 3;
    let mut bands = vec![one(k)];
    // Save under the fields, at the left, as the web's button row.
    if admin {
        let mut b = sec("cmp-settings-bar", 11, "");
        b.buttons = super::model(vec![act("cmp-settings-save", "Save", true)]);
        bands.push(one(b));
    }
    bands
}

fn save_settings(app: &crate::App, e: &Value) {
    let d = settings_now(e);
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("PUT", "/api/compliance/settings", &[], Some(d)).await;
        crate::on_ui(move |app, _| match r {
            Ok(_) => {
                edit(|x| x.settings = Value::Null);
                app.summary("Settings saved.");
                app.ops_tab(10);
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

// ---- Clicks -------------------------------------------------------------------------

fn call(app: &crate::App, method: &'static str, path: String, body: Option<Value>, tab: i32) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call(method, &path, &[], body).await;
        crate::on_ui(move |app, _| match r {
            Ok(_) => app.ops_tab(tab),
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

pub fn panel_act(app: &crate::App, e: &Value, sid: &str, id: &str, row: i32, item: i32) -> bool {
    let i = row.max(0) as usize;
    match (sid, id) {
        (_, "cmp-pol-new") => {
            app.open_form(policy_form(&json!({"subjects": ["compose"], "admission": "audit", "severity": "medium", "expr": "true", "message": ""})))
        }
        ("cmp-policies", "link") => {
            if let Some(p) = list(e, "policies").get(i) {
                app.open_form(policy_form(p));
            }
        }
        (_, "cmp-drift-check") => job(app, "/api/compliance/drift/check", json!({})),
        ("cmp-drift", "link") => {
            if let Some(d) = list(e, "drift").get(i) {
                app.open_form(diff_form(d));
            }
        }
        ("cmp-waivers", "cell-button") | ("cmp-waivers", "cell-button2") => {
            let admin = s(&e["me"], "role") == "admin";
            if let Some(w) = list(e, "waivers").get(i) {
                // The first cell holds the first two buttons, the second the third.
                let at = if item == 7 {
                    2
                } else if id == "cell-button2" {
                    1
                } else {
                    0
                };
                if let Some(label) = waiver_buttons(w, admin).get(at) {
                    decide(app, w, label);
                }
            }
        }
        (_, "cmp-rep-download") => download(app),
        (_, "cmp-settings-save") => save_settings(app, e),
        _ => {
            let Some(at) = sid.strip_prefix("cmp-plan-").and_then(|x| x.parse::<usize>().ok()) else { return false };
            if let (Some(label), Some(p)) = (id.strip_prefix("cmp-plan-do-"), list(e, "plans").get(at)) {
                plan_act(app, p, label);
            }
        }
    }
    true
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) -> bool {
    let ix = i.max(0) as usize;
    match (sid, id) {
        ("cmp-pol-bar", "row-0") if ix > 0 => {
            let Some((_, e)) = super::compliance::data(app) else { return true };
            if let Some(x) = list(&e, "templates").get(ix - 1) {
                app.open_form(policy_form(&json!({"template": s(x, "id"), "name": s(x, "name"), "subjects": x["subjects"], "admission": s(x, "admission"), "severity": s(x, "severity")})));
            }
        }
        ("cmp-rep-bar", r) => {
            let st = state();
            let slot = r.trim_start_matches("row-").parse::<usize>().unwrap_or(0);
            // The framework choice shows only for a framework report.
            let which = if st.report == 0 {
                slot
            } else if slot == 0 {
                0
            } else {
                2
            };
            edit(|x| match which {
                0 => x.report = ix.min(REPORTS.len() - 1),
                1 => x.framework = ix.min(REPORT_FRAMEWORKS.len() - 1),
                _ => x.format = ix.min(FORMATS.len() - 1),
            });
            app.render();
        }
        ("cmp-settings", _) => {}
        _ => return false,
    }
    true
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) -> bool {
    if sid != "cmp-settings" {
        return false;
    }
    let Some((_, e)) = super::compliance::data(app) else { return true };
    let admin = s(&e["me"], "role") == "admin";
    let mut d = settings_now(&e);
    if draft::typed(&setting_fields(admin), &mut d, row.max(0) as usize, text) {
        edit(|x| x.settings = d);
        app.render();
    }
    true
}

pub fn demo_form(id: &str, e: &Value) -> Option<Form> {
    match id {
        "policy" => Some(policy_form(&e["policies"][0])),
        "template" => {
            Some(policy_form(&json!({"template": "pinned-tags", "name": "Pinned image tags", "subjects": ["image"], "admission": "audit", "severity": "low"})))
        }
        "diff" => Some(diff_form(&e["drift"][0])),
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn buttons_follow_the_web() {
        let w = json!({"source": "compliance", "status": "pending"});
        assert_eq!(waiver_buttons(&w, true), vec!["Approve", "Reject", "Revoke"]);
        assert_eq!(waiver_buttons(&w, false), vec!["Revoke"]);
        assert!(waiver_buttons(&json!({"source": "vulnerabilities", "status": "active"}), true).is_empty());
        assert_eq!(plan_buttons(&json!({"status": "approved"}), true, true), vec!["Dry Run", "Run"]);
        assert_eq!(plan_buttons(&json!({"status": "draft"}), false, true), vec!["Dry Run", "Request Approval"]);
    }
}
