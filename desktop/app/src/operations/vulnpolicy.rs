//! Vulnerabilities › Policy, as the web's: the exploitation data (KEV and
//! EPSS) refreshed or uploaded, and the policy edited in the page —
//! criticality, days to remediate, gates, exceptions and feeds,
//! maintenance windows, remediation runs, the weekly report, AI drafts,
//! access, retention, patching and automatic plans — then saved.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s};
use super::draft::{self, field, note, Kind};
use super::vulnerabilities::{again, badges, date, day, job, line, lines, servers, source_label, words};
use crate::forms::Form;
use crate::kube::tabs::choose;
use crate::kube::{act, row, sec, t, table, Cx};

const REFRESH: &str = "M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8 M21 3v5h-5 M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16 M8 16H3v5";
const FILE_UP: &str = "M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z M14 2v4a2 2 0 0 0 2 2h4 M12 12v6 M15 15l-3-3-3 3";
const DAYS: [&str; 7] = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const SOURCES: [&str; 5] = ["image-digest", "image-tag", "app-release", "plugin-version", "os-package"];

#[derive(Clone, Default)]
struct State {
    /// The policy as edited (Null: as read).
    policy: Value,
    /// The feed to upload: 0 KEV, 1 EPSS.
    feed: usize,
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

fn opts(v: &[&str]) -> Vec<(String, String)> {
    v.iter().map(|x| (x.to_string(), x.to_string())).collect()
}

fn pairs(v: &[(&str, &str)]) -> Vec<(String, String)> {
    v.iter().map(|x| (x.0.to_string(), x.1.to_string())).collect()
}

/// The policy as edited, with what the page keeps beside it: who is
/// limited (/_limit) and the approval groups as words.
fn policy_now(o: &Value) -> Value {
    let d = state().policy;
    if d.is_object() {
        return d;
    }
    let mut p = o["policy"].clone();
    // A Server without a criticality is medium, as the web shows it.
    for c in list(o, "coverage") {
        let id = s(c, "environmentId").into_owned();
        if !id.is_empty() && p["criticality"][&id].is_null() {
            p["criticality"][&id] = json!("medium");
        }
    }
    if let Some(m) = p["access"].as_object() {
        let limit: serde_json::Map<String, Value> = m.keys().map(|k| (k.clone(), json!(true))).collect();
        p["_limit"] = Value::Object(limit);
    }
    if let Some(g) = p["patching"]["approval"]["groups"].as_array() {
        let words: Vec<String> = g.iter().filter_map(|x| x.as_str().map(String::from)).collect();
        p["patching"]["approval"]["groups"] = json!(words.join(", "));
    }
    p
}

/// The policy's sections: (id, heading, fields, buttons).
fn sections(o: &Value, p: &Value, admin: bool) -> Vec<(String, String, Vec<draft::Field>, Vec<crate::KAct>)> {
    let off = !admin;
    let f = |ptr: &str, label: &str, kind: Kind| field(ptr, label, kind).off(off);
    let envs: Vec<(String, String)> = servers(&json!({"environments": o["environments"]}))
        .into_iter()
        .chain(list(o, "coverage").iter().map(|c| (s(c, "environmentId").into_owned(), s(c, "environment").into_owned())))
        .fold(vec![], |mut acc: Vec<(String, String)>, x| {
            if !acc.iter().any(|y| y.0 == x.0) {
                acc.push(x);
            }
            acc
        });
    let mut out = vec![];
    // Server criticality.
    let crit: Vec<draft::Field> =
        envs.iter().map(|e| f(&format!("/criticality/{}", e.0), &e.1, Kind::Select(opts(&["low", "medium", "high", "critical"])))).collect();
    out.push(("vu-pol-crit".to_string(), "Server Criticality".to_string(), crit, vec![]));
    out.push((
        "vu-pol-sla".into(),
        "Days to Remediate".into(),
        ["P1", "P2", "P3", "P4"].iter().map(|b| f(&format!("/sla/{b}"), b, Kind::Number)).collect(),
        vec![],
    ));
    let gate3 = opts(&["off", "warn", "block"]);
    let allow = opts(&["allow", "warn", "block"]);
    let mut gates = vec![f("/gate/deployments", "Deployments", Kind::Select(gate3.clone()))];
    // The build gate holds up Image builds, where the edition runs them.
    if crate::nav::serves_module("builds") {
        gates.push(f("/gate/builds", "Builds", Kind::Select(gate3)));
    }
    gates.extend([
        f("/gate/priority", "Block findings at or above", Kind::Select(opts(&["P1", "P2", "P3", "P4"]))),
        f("/gate/kev", "Also block anything known to be exploited", Kind::Check),
        f("/gate/stale", "Stale advisory data", Kind::Select(allow.clone())),
        f("/gate/unsupported", "Unsupported scans", Kind::Select(allow.clone())),
        f("/gate/failed", "Images not scanned", Kind::Select(allow)),
    ]);
    out.push(("vu-pol-gate".into(), "Gates".into(), gates, vec![]));
    out.push((
        "vu-pol-feeds".into(),
        "Exceptions and Feeds".into(),
        vec![
            f("/secondApprover", "Exceptions need an approver other than the requester", Kind::Check),
            f("/kevUrl", "KEV feed", Kind::Text),
            f("/epssUrl", "EPSS feed", Kind::Text),
        ],
        vec![],
    ));
    // Maintenance windows.
    let mut win = vec![];
    for (i, _) in list(p, "windows").iter().enumerate() {
        win.push(note(format!("Window {}", i + 1)));
        win.push(f(&format!("/windows/{i}/name"), "Window name", Kind::Text));
        win.push(f(&format!("/windows/{i}/timezone"), "Window timezone", Kind::Text));
        win.push(f(&format!("/windows/{i}/start"), "Starts", Kind::Text).placeholder("hh:mm"));
        win.push(f(&format!("/windows/{i}/end"), "Ends", Kind::Text).placeholder("hh:mm"));
        win.push(f(&format!("/windows/{i}/days"), "Days", Kind::Checks(DAYS.iter().enumerate().map(|(k, d)| (k.to_string(), d.to_string())).collect())));
    }
    let mut wb = vec![];
    if admin {
        for i in 0..list(p, "windows").len() {
            wb.push(act(&format!("vu-pol-win-rm-{i}"), &format!("Remove Window {}", i + 1), false));
        }
        wb.push(act("vu-pol-win-add", "Add Window", false));
    }
    out.push(("vu-pol-win".into(), "Maintenance Windows".into(), win, wb));
    // A backup before each step needs backup policies. Where the edition has
    // none (WeSecureIt), one the full WeManageIt set shows, to be turned off.
    let with_backups = crate::nav::serves_module("backuppolicies");
    let backup_set = o["policy"]["remediation"]["backupMaxAgeHours"].as_f64().unwrap_or(0.0) > 0.0;
    let mut runs = vec![f("/remediation/requireWindow", "Run only in maintenance windows, unless overridden with a reason", Kind::Check)];
    if with_backups {
        runs.push(f("/remediation/backupMaxAgeHours", "Backup no older than (hours)", Kind::Number).hint("0 turns the backup gate off."));
    } else if backup_set {
        runs.push(
            f("/remediation/backupMaxAgeHours", "Backup no older than (hours)", Kind::Number)
                .hint(format!("Backups are not included in {}: set 0 to run fixes here.", crate::nav::product())),
        );
    }
    runs.extend([
        f("/remediation/batchSize", "Batch size", Kind::Number).hint("After the canary step."),
        f("/remediation/failureLimit", "Stop after failed steps", Kind::Number),
        f("/remediation/healthSeconds", "Health wait (seconds)", Kind::Number),
        f("/remediation/stepMinutes", "Step time (minutes)", Kind::Number)
            .hint("How long one change may take, such as a Compose up waiting for health checks, before the step fails and rolls back. 5–240."),
    ]);
    if with_backups {
        runs.push(f("/remediation/backupFirst", "Back the Server up first when it has no recent backup", Kind::Check));
    }
    out.push(("vu-pol-runs".into(), "Remediation Runs".into(), runs, vec![]));
    out.push((
        "vu-pol-weekly".into(),
        "Weekly Report".into(),
        vec![
            f("/reports/weekly", "Send the summary to the Alerters every week", Kind::Check),
            f("/reports/day", "Report day", Kind::Select(DAYS.iter().enumerate().map(|(k, d)| (k.to_string(), d.to_string())).collect())),
            f("/reports/hour", "Report hour", Kind::Number),
        ],
        vec![],
    ));
    let key_hint = if p["ai"]["hasKey"].as_bool() == Some(true) { "Saved · leave empty to keep" } else { "" };
    out.push((
        "vu-pol-ai".into(),
        "AI Drafts".into(),
        vec![
            note("Optional drafts written by Claude from the evidence here (never secrets): weekly reports, triage, update risks and runbooks. People review them; nothing runs from them."),
            f("/ai/enabled", "Turn on AI drafts", Kind::Check),
            f("/ai/model", "Model", Kind::Text),
            f("/ai/baseUrl", "API address", Kind::Text),
            f("/ai/apiKey", "Claude API key", Kind::Secret).placeholder(key_hint),
            f("/ai/weekly", "Draft a weekly report too", Kind::Check),
        ],
        vec![],
    ));
    let mut acc = vec![note("Limit people who are not administrators to some Servers. People not limited see every Server.")];
    for person in list(o, "people") {
        let id = s(person, "id").into_owned();
        acc.push(f(&format!("/_limit/{id}"), &format!("Limit {}", s(person, "username")), Kind::Check));
        if p["_limit"][&id].as_bool() == Some(true) {
            acc.push(f(&format!("/access/{id}"), "", Kind::Checks(envs.clone())));
        }
    }
    out.push(("vu-pol-access".into(), "Access".into(), acc, vec![]));
    let ret = [
        ("resolvedDays", "Resolved findings"),
        ("scanDays", "Scan history"),
        ("decisionDays", "Gate decisions"),
        ("runDays", "Remediation runs"),
        ("draftDays", "AI drafts"),
        ("reportDays", "Sent reports"),
        ("backupRunDays", "Backup run history"),
        ("planArchiveDays", "Idle remediation plans, then archived"),
        ("planDeleteDays", "Archived remediation plans"),
    ];
    out.push((
        "vu-pol-ret".into(),
        "Retention (Days; 0 Keeps Forever)".into(),
        ret.iter().filter(|(k, _)| with_backups || *k != "backupRunDays").map(|(k, l)| f(&format!("/retention/{k}"), l, Kind::Number)).collect(),
        vec![],
    ));
    if p["patching"].is_object() {
        let mut pf = vec![
            f("/patching/autoCheck", "Check for fixes after each scan (pulls candidate images)", Kind::Check),
            f("/patching/keepPulled", "Keep checked images", Kind::Check),
            f("/patching/refresh", "Refresh package lists first", Kind::Check),
            f("/patching/osv", "Ask OSV where missing fixes are", Kind::Check),
            f("/patching/tags", "Tags", Kind::Select(pairs(&[("patch", "Patch releases"), ("minor", "Minor releases"), ("major", "Major releases")]))),
            f("/patching/maxPerImage", "Tags per image", Kind::Number),
            f("/patching/recheckDays", "Recheck after (days)", Kind::Number),
            f(
                "/patching/reboot",
                "Restart the Server",
                Kind::Select(pairs(&[("window", "Inside a maintenance window"), ("always", "When the run runs"), ("never", "Never; I restart it")])),
            ),
            f(
                "/patching/approval/mode",
                "Plans are approved",
                Kind::Select(pairs(&[("review", "By an administrator's review"), ("approvals", "In Approvals")])),
            ),
        ];
        if s(&p["patching"]["approval"], "mode") == "approvals" {
            pf.push(f("/patching/approval/groups", "Approval groups", Kind::Text).hint("Comma-separated workspace groups; empty: any administrator"));
            pf.push(f("/patching/approval/expiresHours", "Approvals wait (hours)", Kind::Number));
        }
        pf.push(f(
            "/patching/approval/noSelfApproval",
            "Four eyes: nobody approves their own plan (in Approvals), or an override or Procedure substitutions they set",
            Kind::Check,
        ));
        out.push(("vu-pol-patch".into(), "Patching".into(), pf, vec![]));
        let mut rules = vec![note(
            "A rule approves and schedules plans for the next maintenance window, without a person: only updates from the chosen sources, up to the chosen risk, never merge requests, and Server restarts only when allowed.",
        )];
        let mut rb = vec![];
        for (i, _) in list(&p["patching"], "auto").iter().enumerate() {
            rules.push(f(&format!("/patching/auto/{i}/name"), "Rule name", Kind::Text));
            rules.push(f(&format!("/patching/auto/{i}/maxRisk"), "Up to risk", Kind::Select(pairs(&[("low", "Low"), ("medium", "Medium"), ("high", "High")]))));
            rules.push(f(
                &format!("/patching/auto/{i}/sources"),
                "Sources",
                Kind::Checks(SOURCES.iter().map(|x| (x.to_string(), source_label(x).to_string())).collect()),
            ));
            rules.push(f(&format!("/patching/auto/{i}/reboot"), "May restart Servers", Kind::Check));
            if admin {
                rb.push(act(&format!("vu-pol-rule-rm-{i}"), &format!("Remove Rule {}", i + 1), false));
            }
        }
        if admin {
            rb.push(act("vu-pol-rule-add", "Add a Rule", false));
        }
        out.push(("vu-pol-auto".into(), "Automatic Plans".into(), rules, rb));
    }
    out
}

/// The web's two panels side by side: the exploitation data on the left,
/// the policy (its fields two to a line) on the right, each a card of
/// its own so neither waits on the other's height.
pub fn bands(o: &Value, admin: bool) -> Vec<crate::KBand> {
    let left = intel(o, admin);
    let p = policy_now(o);
    let (rows, widths, _) = merged(o, &p, admin);
    let mut right = sec("vu-pol", 7, "Policy");
    right.rows = super::model(rows);
    right.widths = super::model(widths);
    right.cols = 2;
    if admin {
        right.buttons = super::model(vec![act("vu-pol-save", "Save Policy", true)]);
        right.foot = true;
    }
    vec![crate::kube::two_own(left, right, 0.49)]
}

/// Where a row of the merged form comes from: its section and its row
/// there, or (a row of buttons) its buttons' ids.
type Place = (String, usize, Vec<String>);

/// Every section's rows in one form: a heading across, its fields two to
/// a line, then its buttons across.
fn merged(o: &Value, p: &Value, admin: bool) -> (Vec<crate::KRow>, Vec<f32>, Vec<Place>) {
    let mut rows = vec![];
    let mut widths = vec![];
    let mut places: Vec<Place> = vec![];
    for (id, head, fields, buttons) in sections(o, p, admin) {
        let mut h = crate::kube::tabs::legend(&head, "");
        h.cells = super::model(vec![t(head.clone()).tone(1)]);
        widths.extend([rows.len() as f32, -2.0]);
        rows.push(h);
        places.push((String::new(), 0, vec![]));
        let (rs, ws, _) = draft::rows_per(&fields, p, 2);
        let at = rows.len() as f32;
        widths.extend(ws.iter().map(|w| if *w >= 0.0 { w + at } else { *w }));
        for (i, r) in rs.into_iter().enumerate() {
            rows.push(r);
            places.push((id.clone(), i, vec![]));
        }
        if !buttons.is_empty() {
            let r = crate::KRow { cells: super::model(buttons.iter().map(|b| t(b.label.to_string())).collect()), kind: 31, ..Default::default() };
            widths.extend([rows.len() as f32, -2.0]);
            rows.push(r);
            places.push((String::new(), 0, buttons.iter().map(|b| b.id.to_string()).collect()));
        }
    }
    (rows, widths, places)
}

/// Row `row` of the merged form.
fn place(o: &Value, p: &Value, row: i32) -> Option<Place> {
    merged(o, p, true).2.into_iter().nth(row.max(0) as usize)
}

fn intel(o: &Value, admin: bool) -> crate::KSec {
    let i = &o["intel"];
    let mut rows = vec![];
    let kev = if s(i, "kevVersion").is_empty() {
        lines(vec![badges(&[("Not loaded", 2)])])
    } else {
        let mut c = t(format!("CISA KEV {}, {} vulnerabilities", s(i, "kevVersion"), n(i, "kevCount")));
        if !s(i, "kevFetched").is_empty() {
            c.lines = super::model(vec![line(12, format!("Released {} · loaded {}", date(&s(i, "kevReleased")), date(&s(i, "kevFetched"))), 0)]);
        }
        c
    };
    rows.push(row(vec![t("Known exploited").bold(), kev]));
    let epss = if s(i, "epssModel").is_empty() {
        lines(vec![badges(&[("Not loaded", 2)])])
    } else {
        let mut c = t(format!("FIRST EPSS {}, {} CVEs", s(i, "epssModel"), n(i, "epssCount")));
        if !s(i, "epssFetched").is_empty() {
            c.lines = super::model(vec![line(12, format!("Scored {} · loaded {}", day(&s(i, "epssDate")), date(&s(i, "epssFetched"))), 0)]);
        }
        c
    };
    rows.push(row(vec![t("Exploit likelihood").bold(), epss]));
    rows.push(row(vec![t("Source").bold(), t(if s(i, "origin").is_empty() { "—".to_string() } else { s(i, "origin").into_owned() })]));
    let mut panel = table(sec("vu-intel", 0, "Exploitation Data"), &["", ""], &[0.2, 0.8], vec![]);
    panel.rows = super::model(rows);
    // Facts, without the table's heading row.
    panel.columns = slint::ModelRc::default();
    if !s(i, "error").is_empty() {
        panel.error = format!("The last refresh failed: {}", s(i, "error")).into();
    }
    if admin {
        panel.bar = super::model(vec![choose("", &["KEV catalog (JSON)".to_string(), "EPSS scores (CSV)".to_string()], state().feed, "")]);
        panel.bar_after = true;
        let mut r = act("vu-intel-refresh", "Refresh Now", false);
        r.lead = REFRESH.into();
        let mut u = act("vu-intel-upload", "Upload", false);
        u.lead = FILE_UP.into();
        panel.bar_acts = super::model(vec![r, u]);
    }
    let _ = words;
    panel
}

fn upload_feed(app: &crate::App) {
    let epss = state().feed == 1;
    let picked = if epss {
        wmi_desktop_platform::pick_file("Choose EPSS Scores", "CSV files", "*.csv;*.gz")
    } else {
        wmi_desktop_platform::pick_file("Choose a KEV Catalog", "JSON files", "*.json")
    };
    let Some(path) = picked else { return };
    let bytes = match std::fs::read(&path) {
        Ok(b) => b,
        Err(e) => return app.summary(format!("Not read: {e}")),
    };
    let Some(client) = app.client() else { return };
    app.summary("Uploading…");
    app.rt.spawn(async move {
        let headers = vec![("Content-Type".to_string(), "application/octet-stream".to_string()), ("X-WMI-Request".to_string(), "1".to_string())];
        let url = format!("/api/vulnerabilities/intel?feed={}", if epss { "epss" } else { "kev" });
        let r = client.passthrough("POST", &url, &headers, bytes).await;
        crate::on_ui(move |app, _| match r {
            Ok(p) => {
                let v: Value = serde_json::from_slice(&p.body).unwrap_or(Value::Null);
                if p.status < 300 {
                    app.summary(format!("Loaded {}.", v["loaded"]));
                    again(app);
                } else {
                    app.summary(if s(&v, "error").is_empty() { "Upload failed".to_string() } else { s(&v, "error").into_owned() });
                }
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

/// The policy as Core takes it: days as sorted numbers, groups as a list,
/// an empty key left out, and the settings' version.
fn policy_body(o: &Value) -> Result<Value, String> {
    let p = policy_now(o);
    let all: Vec<draft::Field> = sections(o, &p, true).into_iter().flat_map(|x| x.2).collect();
    let mut b = draft::body(&all, &p)?;
    if let Some(ws) = b["windows"].as_array_mut() {
        for w in ws {
            let mut d: Vec<i64> = w["days"]
                .as_array()
                .map(|a| a.iter().filter_map(|x| x.as_i64().or_else(|| x.as_str().and_then(|y| y.parse().ok()))).collect())
                .unwrap_or_default();
            d.sort_unstable();
            d.dedup();
            w["days"] = json!(d);
        }
    }
    if let Some(g) = b["patching"]["approval"]["groups"].as_str().map(String::from) {
        let v: Vec<String> = g.split(',').map(|x| x.trim().to_string()).filter(|x| !x.is_empty()).collect();
        b["patching"]["approval"]["groups"] = json!(v);
    }
    if b["ai"]["apiKey"].as_str().unwrap_or("").is_empty() {
        if let Some(m) = b["ai"].as_object_mut() {
            m.remove("apiKey");
        }
    }
    if let Some(m) = b.as_object_mut() {
        m.remove("_limit");
    }
    b["version"] = o["settings"]["version"].clone();
    Ok(b)
}

fn changed(app: &crate::App, p: Value) {
    edit(|x| x.policy = p);
    app.render();
}

pub fn panel_act(app: &crate::App, o: &Value, sid: &str, id: &str, row: i32, item: i32) -> bool {
    let mut p = policy_now(o);
    if sid == "vu-pol" && id != "vu-pol-save" {
        let Some((sec_id, at, ids)) = place(o, &p, row) else { return true };
        if id == "cell-button" {
            let Some(b) = ids.get(item.max(0) as usize) else { return true };
            return panel_act(app, o, "", b, -1, -1);
        }
        return sec_id.is_empty() || panel_act(app, o, &sec_id, id, at as i32, item);
    }
    match (sid, id) {
        (_, "vu-intel-refresh") => job(app, "/api/vulnerabilities/intel/refresh".into(), json!({})),
        (_, "vu-intel-upload") => upload_feed(app),
        (_, "vu-pol-win-add") => {
            let w = json!({"name": "Nightly", "days": [1, 2, 3, 4, 5], "start": "02:00", "end": "04:00", "timezone": "UTC"});
            match p["windows"].as_array_mut() {
                Some(a) => a.push(w),
                None => p["windows"] = json!([w]),
            }
            changed(app, p);
        }
        (_, "vu-pol-rule-add") => {
            let r = json!({"name": "Rebuilt tags", "sources": ["image-digest"], "priorities": [], "maxRisk": "low", "reboot": false});
            match p["patching"]["auto"].as_array_mut() {
                Some(a) => a.push(r),
                None => p["patching"]["auto"] = json!([r]),
            }
            changed(app, p);
        }
        (_, "vu-pol-save") => match policy_body(o) {
            Ok(body) => super::vulnerabilities::call(app, "PUT", "/api/vulnerabilities/policy".into(), Some(body), |app, _| {
                reset();
                app.summary("Policy saved; priorities and due dates were updated.");
                again(app);
            }),
            Err(e) => app.summary(e),
        },
        (_, x) if x.starts_with("vu-pol-win-rm-") || x.starts_with("vu-pol-rule-rm-") => {
            let at = x.rsplit('-').next().and_then(|k| k.parse::<usize>().ok()).unwrap_or(usize::MAX);
            let arr = if x.starts_with("vu-pol-win") { p["windows"].as_array_mut() } else { p["patching"]["auto"].as_array_mut() };
            if let Some(a) = arr {
                if at < a.len() {
                    a.remove(at);
                }
            }
            changed(app, p);
        }
        (sec_id, "toggle") if sec_id.starts_with("vu-pol-") => {
            let Some(fields) = sections(o, &p, true).into_iter().find(|x| x.0 == sec_id).map(|x| x.2) else { return true };
            let (_, _, map) = draft::rows(&fields, &p);
            let ptr = map.get(row.max(0) as usize).and_then(|m| fields.get(m.0)).map(|f| f.ptr.clone()).unwrap_or_default();
            if draft::ticked(&fields, &mut p, row.max(0) as usize) {
                if let Some(uid) = ptr.strip_prefix("/_limit/") {
                    if p["_limit"][uid].as_bool() == Some(true) {
                        p["access"][uid] = json!([]);
                    } else if let Some(m) = p["access"].as_object_mut() {
                        m.remove(uid);
                    }
                }
                changed(app, p);
            }
        }
        _ => return false,
    }
    true
}

pub fn panel_pick(app: &crate::App, o: &Value, sid: &str, id: &str, i: i32) -> bool {
    if sid == "vu-intel" {
        edit(|x| x.feed = i.max(0) as usize);
        return true;
    }
    if sid != "vu-pol" && !sid.starts_with("vu-pol-") {
        return false;
    }
    let mut p = policy_now(o);
    let row = id.trim_start_matches("row-").parse::<i32>().unwrap_or(0);
    let (sid, row) = if sid == "vu-pol" {
        match place(o, &p, row) {
            Some((s, at, _)) if !s.is_empty() => (s, at),
            _ => return true,
        }
    } else {
        (sid.to_string(), row.max(0) as usize)
    };
    let Some(fields) = sections(o, &p, true).into_iter().find(|x| x.0 == sid).map(|x| x.2) else { return true };
    if draft::picked(&fields, &mut p, row, i.max(0) as usize) {
        // The day is a number in Core's policy.
        if let Some(d) = p["reports"]["day"].as_str().and_then(|x| x.parse::<i64>().ok()) {
            p["reports"]["day"] = json!(d);
        }
        changed(app, p);
    }
    true
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) -> bool {
    if sid != "vu-pol" && !sid.starts_with("vu-pol-") {
        return false;
    }
    let Some((o, _)) = super::vulnerabilities::data(app) else { return true };
    let mut p = policy_now(&o);
    let (sid, row) = if sid == "vu-pol" {
        match place(&o, &p, row) {
            Some((s, at, _)) if !s.is_empty() => (s, at),
            _ => return true,
        }
    } else {
        (sid.to_string(), row.max(0) as usize)
    };
    let Some(fields) = sections(&o, &p, true).into_iter().find(|x| x.0 == sid).map(|x| x.2) else { return true };
    if draft::typed(&fields, &mut p, row, text) {
        edit(|x| x.policy = p);
    }
    true
}

pub fn demo_form(_id: &str, _o: &Value) -> Option<Form> {
    None
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn policy_saves_as_core_takes_it() {
        reset();
        let o = json!({
            "settings": {"version": 7},
            "policy": {"windows": [{"name": "N", "days": [3, 1], "start": "02:00", "end": "04:00", "timezone": "UTC"}],
                       "ai": {"apiKey": ""}, "access": {"u2": ["e1"]},
                       "patching": {"approval": {"mode": "approvals", "groups": ["ops", "sec"]}, "auto": []}},
            "people": [{"id": "u2", "username": "lee"}],
        });
        let p = policy_now(&o);
        assert_eq!(p["patching"]["approval"]["groups"], "ops, sec");
        assert_eq!(p["_limit"]["u2"], true);
        let b = policy_body(&o).unwrap();
        assert_eq!(b["version"], 7);
        assert_eq!(b["windows"][0]["days"], json!([1, 3]));
        assert_eq!(b["patching"]["approval"]["groups"], json!(["ops", "sec"]));
        assert!(b["ai"].get("apiKey").is_none());
        assert!(b.get("_limit").is_none());
    }
}
