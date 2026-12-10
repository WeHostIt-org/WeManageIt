//! Vulnerabilities › Exceptions, Coverage, Reports, SBOMs, Gate and
//! Advisory Data, as the web's: exceptions asked for, approved, rejected,
//! revoked and withdrawn; SBOMs imported and downloaded; reports
//! downloaded and sent to the Alerters, AI drafts asked for and reviewed;
//! the advisory database refreshed or uploaded and the settings saved.
//! Deleting an SBOM stays in the browser. Remediation is in vulnplans.rs,
//! Policy in vulnpolicy.rs.

use serde_json::{json, Value};

use super::catalog::{list, n, s};
use super::vulnerabilities::{again, badges, call, date, day, empty, heading, job, line, lines, resources, short, words};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{act, one, row, sec, t, table, Cx};

const CHECK: &str = "M20 6 9 17l-5-5";
const X: &str = "M18 6 6 18 M6 6l12 12";
const FILE_UP: &str = "M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z M14 2v4a2 2 0 0 0 2 2h4 M12 12v6 M15 15l-3-3-3 3";
const REFRESH: &str = "M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8 M21 3v5h-5 M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16 M8 16H3v5";
const SEND: &str = "M14.536 21.686a.5.5 0 0 0 .937-.024l6.5-19a.496.496 0 0 0-.635-.635l-19 6.5a.5.5 0 0 0-.024.937l7.93 3.18a2 2 0 0 1 1.112 1.11z M21.854 2.147l-10.94 10.939";

pub const KIND_LABELS: [(&str, &str); 4] = [("accept", "Risk acceptance"), ("suppress", "Suppression"), ("gate", "Gate exception"), ("mitigate", "Mitigation")];
/// The web's reports: kind, label and hint.
pub const REPORTS: [(&str, &str, &str); 5] = [
    ("summary", "Summary", "Evidence freshness, unresolved risk, recovery readiness and the most urgent findings."),
    ("vulnerabilities", "Vulnerabilities", "Every open finding with its priority, workflow, owner and due date."),
    ("sboms", "SBOM inventory", "Every SBOM with its coverage, last scan and open findings."),
    ("backups", "Backup coverage", "Each Server's backup policies and last successful backup."),
    ("remediation", "Remediation", "Plans and runs with their outcomes and verified findings."),
];

pub fn reset() {}

pub fn kind_label(k: &str) -> String {
    KIND_LABELS.iter().find(|x| x.0 == k).map(|x| x.1.to_string()).unwrap_or_else(|| k.to_string())
}

/// A cell badge for a tone (1 good, 2 warn, 3 bad, else neutral).
fn badge(words: &str, tone: i32) -> crate::KCell {
    t(words).tone(10 + if (1..=3).contains(&tone) { tone } else { 4 })
}

fn exception_tone(x: &str) -> i32 {
    match x {
        "pending" => 2,
        "approved" => 1,
        _ => 4,
    }
}

pub async fn extra(client: &wemanageit::Client, tab: i32, out: &mut Value) {
    let get = |p: &'static str| async move { client.call("GET", p, &[], None).await.unwrap_or(Value::Null) };
    match tab {
        1 => out["exceptions"] = get("/api/vulnerabilities/exceptions").await,
        2 => super::vulnplans::extra(client, out).await,
        4 => {
            out["reports"] = get("/api/vulnerabilities/reports").await;
            if s(&out["me"], "role") != "viewer" {
                out["drafts"] = get("/api/vulnerabilities/drafts").await;
            }
        }
        6 => out["gate"] = get("/api/vulnerabilities/gate").await,
        _ => {}
    }
}

pub fn bands(tab: i32, e: &Value, o: &Value, admin: bool, operator: bool) -> Vec<crate::KBand> {
    match tab {
        1 => exceptions_tab(e, o, admin, operator),
        2 => super::vulnplans::bands(e, o, admin, operator),
        3 => coverage_tab(o),
        4 => reports_tab(e, o, admin, operator),
        5 => sboms_tab(o, admin),
        6 => gate_tab(e, o),
        7 => super::vulnpolicy::bands(o, admin),
        _ => advisory_tab(o, admin),
    }
}

/// The list as an array whether Core sends it bare or as {items}.
pub fn items(v: &Value) -> Vec<Value> {
    if let Some(a) = v.as_array() {
        a.clone()
    } else {
        list(v, "items").to_vec()
    }
}

// ---- Exceptions ---------------------------------------------------------------------

fn exceptions_tab(e: &Value, o: &Value, admin: bool, operator: bool) -> Vec<crate::KBand> {
    let mut intro =
        "Approved exceptions cover findings until they expire, or until a covered finding changes: another version, a higher severity or new exploitation."
            .to_string();
    if o["policy"]["secondApprover"].as_bool() == Some(true) {
        intro.push_str(" Someone other than the requester approves.");
    }
    let mut bar = words("vu-ex-bar", &intro);
    if operator {
        bar.buttons = super::model(vec![act("vu-ex-ask", "Ask for an Exception", false)]);
    }
    let all = items(&e["exceptions"]);
    if all.is_empty() {
        return vec![one(bar), one(empty("vu-ex", "No Exceptions", "Ask for one from a finding, or here for gate exceptions."))];
    }
    let me = s(&e["me"], "username").into_owned();
    let second = o["policy"]["secondApprover"].as_bool() == Some(true);
    let rows = all.iter().map(|x| exception_row(x, admin, &me, second)).collect();
    vec![one(bar), one(table(sec("vu-ex", 0, ""), &["EXCEPTION", "SCOPE", "JUSTIFICATION", "STATUS", "ACTIONS"], &[0.22, 0.12, 0.26, 0.18, 0.22], rows))]
}

fn exception_row(x: &Value, admin: bool, me: &str, second: bool) -> crate::KRow {
    let mut ex = t(kind_label(&s(x, "kind"))).bold();
    let mut el = vec![];
    if !s(x, "advisory").is_empty() {
        let pkg = if s(x, "package").is_empty() { String::new() } else { format!(" in {}", s(x, "package")) };
        el.push(line(13, format!("{}{pkg}", s(x, "advisory")), 0));
    }
    if s(x, "kind") == "mitigate" {
        el.push(line(12, format!("{}, residual risk {}", s(x, "mitigation"), s(x, "residualRisk")), 0));
    }
    if x["containment"].is_object() {
        let plugin = s(&x["containment"], "plugin");
        el.push(line(
            12,
            format!(
                "Access restricted through {}, restored {}",
                if plugin.is_empty() { "a plugin".into() } else { plugin.into_owned() },
                if s(x, "restoreWhen") == "fixed" { "when fixed" } else { "when it ends" }
            ),
            0,
        ));
    }
    if s(x, "status") == "approved" && s(x, "kind") != "gate" {
        el.push(line(12, format!("{} findings covered", n(x, "findings")), 0));
    }
    ex.lines = super::model(el);
    let scope = if s(x, "scope") == "all" {
        "Everywhere".to_string()
    } else if !s(x, "scopeName").is_empty() {
        s(x, "scopeName").into_owned()
    } else {
        s(x, "scopeId").into_owned()
    };
    let just = lines(vec![line(12, s(x, "justification").into_owned(), 0), line(3, format!("{}, {}", s(x, "requester"), day(&s(x, "requestedAt"))), 0)]);
    let status = s(x, "status").into_owned();
    let mut sl = vec![badges(&[(status.as_str(), exception_tone(&status))])];
    if !s(x, "decidedBy").is_empty() {
        let note = if s(x, "decisionNote").is_empty() { String::new() } else { format!(": {}", s(x, "decisionNote")) };
        sl.push(line(12, format!("{}{note}", s(x, "decidedBy")), 0));
    }
    sl.push(line(12, format!("Until {}", day(&s(x, "expiresAt"))), 0));
    if !s(x, "review").is_empty() {
        sl.push(badges(&[("Needs review", 2)]));
        sl.push(line(3, s(x, "review").into_owned(), 0));
    }
    let pending = status == "pending";
    let mine = s(x, "requester") == me;
    let what = if s(x, "advisory").is_empty() { s(x, "scopeName").into_owned() } else { s(x, "advisory").into_owned() };
    let mut acts = t("");
    if admin && pending {
        acts.icons = super::model(vec![
            crate::KIcon { d: CHECK.into(), label: format!("Approve {} {what}", kind_label(&s(x, "kind"))).into(), off: second && mine },
            crate::KIcon { d: X.into(), label: format!("Reject {} {what}", kind_label(&s(x, "kind"))).into(), off: false },
        ]);
    }
    if (status == "approved" && admin) || (pending && (admin || mine)) {
        acts.button = (if pending && !admin { "Withdraw" } else { "Revoke" }).into();
    }
    // Approve and Reject framed, before Revoke, as the web's button row.
    acts.first = true;
    row(vec![ex, t(scope), just, lines(sl), acts])
}

/// Today plus n days, as yyyy-mm-dd.
fn in_days(d: i64) -> String {
    crate::rows::date(super::now() / 86_400 + d)
}

/// The web's ExceptionForm: what, until when, the advisory and package,
/// where and why.
pub fn exception_form(preset: &Value, ctx: &Value) -> Form {
    let kind = if s(preset, "kind").is_empty() { "accept".to_string() } else { s(preset, "kind").into_owned() };
    let kinds: Vec<(String, String)> = [
        ("accept", "Accept the risk"),
        ("suppress", "Suppress (does not apply)"),
        ("mitigate", "Mitigate (no fix; record what limits it)"),
        ("gate", "Let deployments through the gate"),
    ]
    .iter()
    .map(|x| (x.0.into(), x.1.into()))
    .collect();
    let mut k = F::new("kind", "Exception", FK::Select(kinds.clone())).half();
    k.chosen = kinds.iter().position(|x| x.0 == kind).unwrap_or(0);
    let mut expires = F::text("expires", "Expires").half().hint("At most a year; it is re-evaluated before then.");
    expires.value = in_days(30);
    expires.placeholder = "yyyy-mm-dd".into();
    let mitigations: Vec<(String, String)> = [
        ("disable-feature", "Vulnerable feature disabled"),
        ("restrict-network", "Network access restricted"),
        ("configuration", "Configuration change"),
        ("other", "Other"),
    ]
    .iter()
    .map(|x| (x.0.into(), x.1.into()))
    .collect();
    let mut mit = F::new("mitigation", "Mitigation", FK::Select(mitigations)).half();
    mit.chosen = 1;
    mit.group = "mitigate";
    let mut risk = F::new(
        "residualRisk",
        "Residual risk",
        FK::Select(vec![("low".into(), "Low".into()), ("medium".into(), "Medium".into()), ("high".into(), "High".into())]),
    )
    .half()
    .hint("What is left with the mitigation in place.");
    risk.chosen = 1;
    risk.group = "mitigate";
    let mut adv = F::text("advisory", "Advisory").half();
    adv.value = s(preset, "advisory").into_owned();
    adv.mono = true;
    adv.group = "advisory";
    let mut pkg = F::text("package", "Package").half().hint("Empty: every package with this advisory.");
    pkg.value = s(preset, "package").into_owned();
    pkg.mono = true;
    pkg.group = "advisory";
    let scope = if s(preset, "scope").is_empty() { "all".to_string() } else { s(preset, "scope").into_owned() };
    let scopes: Vec<(String, String)> =
        [("all", "Everywhere"), ("environment", "One Server"), ("artifact", "One image or SBOM")].iter().map(|x| (x.0.into(), x.1.into())).collect();
    let mut sc = F::new("scope", "Scope", FK::Select(scopes.clone())).half();
    sc.chosen = scopes.iter().position(|x| x.0 == scope).unwrap_or(0);
    let mut servers = vec![(String::new(), "Choose…".to_string())];
    servers.extend(list(ctx, "environments").iter().map(|x| (s(x, "id").into_owned(), s(x, "name").into_owned())));
    let mut srv = F::new("serverId", "Server", FK::Select(servers.clone())).half();
    srv.chosen = servers.iter().position(|x| x.0 == s(preset, "scopeId")).unwrap_or(0);
    srv.group = "environment";
    let mut arts = vec![(String::new(), "Choose…".to_string())];
    arts.extend(list(ctx, "artifacts").iter().map(|x| (s(x, "id").into_owned(), s(x, "name").into_owned())));
    let mut art = F::new("artifactId", "Image or SBOM", FK::Select(arts.clone())).half();
    art.chosen = arts.iter().position(|x| x.0 == s(preset, "scopeId")).unwrap_or(0);
    art.group = "artifact";
    let just = F::new("justification", "Justification", FK::Multi).hint("Why it is acceptable, and what limits the risk. An administrator reviews it.");
    let mut f =
        Form::new("vu-exception", "Ask for an Exception", "POST", "/api/vulnerabilities/exceptions", vec![k, expires, mit, risk, adv, pkg, sc, srv, art, just]);
    f.wide = true;
    f.submit = "Ask for Approval".into();
    f.adjust = adjust_exception;
    adjust_exception(&mut f);
    f.ready = |f| f.get("justification").is_some_and(|x| !x.value.trim().is_empty());
    f.shape = |_, body| {
        let kind = body["kind"].as_str().unwrap_or("accept").to_string();
        let gate = kind == "gate";
        let mut scope = body["scope"].as_str().unwrap_or("all").to_string();
        if gate && scope == "all" {
            scope = "environment".into();
        }
        let scope_id = match scope.as_str() {
            "environment" => body["serverId"].clone(),
            "artifact" => body["artifactId"].clone(),
            _ => json!(""),
        };
        let day = body["expires"].as_str().unwrap_or("").trim().to_string();
        let mut out = json!({
            "kind": kind,
            "advisory": if gate { json!("") } else { body["advisory"].clone() },
            "package": if gate { json!("") } else { body["package"].clone() },
            "scope": scope,
            "scopeId": scope_id,
            "justification": body["justification"],
            "expiresAt": format!("{day}T23:59:00Z"),
        });
        if kind == "mitigate" {
            out["mitigation"] = body["mitigation"].clone();
            out["residualRisk"] = body["residualRisk"].clone();
        }
        *body = out;
    };
    f.done = "Exception requested.".into();
    f.saved = Some(again);
    f
}

/// What the exception form shows for the kind and scope chosen.
fn adjust_exception(f: &mut Form) {
    let pick = |f: &Form, key: &str| f.get(key).map(|x| x.chosen).unwrap_or(0);
    let kind = pick(f, "kind");
    let gate = kind == 3;
    let mitigate = kind == 2;
    // A gate exception is never everywhere.
    if gate {
        if let Some(sc) = f.fields.iter_mut().find(|x| x.key == "scope") {
            if sc.chosen == 0 {
                sc.chosen = 1;
            }
        }
    }
    let scope = pick(f, "scope");
    for x in f.fields.iter_mut() {
        x.hidden = match x.group {
            "mitigate" => !mitigate,
            "advisory" => gate,
            "environment" => scope != 1,
            "artifact" => scope != 2,
            _ => false,
        };
        if x.key == "advisory" {
            x.required = !gate;
        }
        if x.key == "serverId" || x.key == "artifactId" {
            x.required = !x.hidden;
        }
    }
}

/// The web's decision dialog: approve or reject with a note.
fn decision_form(x: &Value, approve: bool) -> Form {
    let mut body = vec![(kind_label(&s(x, "kind")), 1)];
    if !s(x, "advisory").is_empty() {
        body.push((s(x, "advisory").into_owned(), 2));
    }
    body.push((format!(": {}", s(x, "justification")), 0));
    let pieces: Vec<(&str, i32)> = body.iter().map(|p| (p.0.as_str(), p.1)).collect();
    let mut fields = vec![F::line("", &pieces)];
    if approve && s(x, "kind") != "gate" {
        fields.push(F::line("", &[("It covers the matching findings as they are now. If one changes, it stops covering it and asks for review.", 4)]));
    }
    fields.push(F::text("note", "Note"));
    let path = wemanageit::path("/api/vulnerabilities/exceptions/{id}/decision", &[("id", &s(x, "id"))]);
    let mut f = Form::new("vu-decide", if approve { "Approve Exception" } else { "Reject Exception" }, "PUT", &path, fields);
    f.base = json!({"approve": approve});
    f.submit = (if approve { "Approve" } else { "Reject" }).into();
    f.danger = !approve;
    f.done = (if approve { "Approved." } else { "Rejected." }).into();
    f.saved = Some(again);
    f
}

// ---- Coverage -----------------------------------------------------------------------

fn coverage_tab(o: &Value) -> Vec<crate::KBand> {
    let intro = words(
        "vu-cov-intro",
        "What the last scan of each Server covered, kept apart from what it found: a Server with no findings is only covered if it was scanned.",
    );
    let crit = &o["policy"]["criticality"];
    let rows = list(o, "coverage")
        .iter()
        .map(|c| {
            let env = s(c, "environmentId");
            let level = crit[env.as_ref()].as_str().unwrap_or("medium").to_string();
            let mut server = t(s(c, "environment").into_owned()).bold();
            server.lines = super::model(vec![line(12, format!("Criticality {level}"), 0)]);
            let scanned = !s(c, "scannedAt").is_empty();
            let last = if scanned {
                let mut x = t(date(&s(c, "scannedAt")));
                x.lines = super::model(vec![line(12, if s(c, "scope") == "images" { "every image" } else { "images used by containers" }, 0)]);
                x
            } else {
                badge("Never scanned", 2)
            };
            let images = if scanned { format!("{} of {} with SBOMs", n(c, "sboms"), n(c, "images")) } else { "—".into() };
            let (hl, ht) = match s(c, "host").as_ref() {
                "covered" => ("Packages covered".to_string(), 1),
                "failed" => ("Packages not read".to_string(), 2),
                "not-agent" => ("No agent".to_string(), 4),
                "" => ("—".to_string(), 4),
                other => (other.to_string(), 4),
            };
            let mut hostl = vec![badges(&[(hl.as_str(), ht)])];
            if !s(c, "hostError").is_empty() {
                hostl.push(line(3, s(c, "hostError").into_owned(), 0));
            }
            let (failed, unsup, stale) = (n(c, "failed"), n(c, "unsupported"), n(c, "stale"));
            let gaps = if failed + unsup + stale == 0 && scanned {
                badge("None", 1)
            } else {
                let mut g = vec![];
                if failed > 0 {
                    g.push(line(12, format!("{failed} images not scanned"), 0));
                }
                if unsup > 0 {
                    g.push(line(12, format!("{unsup} unsupported"), 0));
                }
                if stale > 0 {
                    g.push(line(12, format!("{stale} on stale data"), 0));
                }
                lines(g)
            };
            row(vec![server, last, t(images), lines(hostl), gaps])
        })
        .collect();
    vec![one(intro), one(table(sec("vu-cov", 0, ""), &["SERVER", "LAST SCAN", "IMAGES", "SERVER PACKAGES", "GAPS"], &[0.22, 0.22, 0.18, 0.2, 0.18], rows))]
}

// ---- Reports ------------------------------------------------------------------------

fn reports_tab(e: &Value, o: &Value, admin: bool, operator: bool) -> Vec<crate::KBand> {
    let viewer = !operator;
    // Backup coverage needs backup policies, which WeSecureIt leaves out.
    let with_backups = crate::nav::serves_module("backuppolicies");
    let rows = REPORTS
        .iter()
        .filter(|r| !((viewer || !with_backups) && r.0 == "backups"))
        .map(|r| {
            let mut name = t(r.1).bold();
            let hint = if r.0 == "summary" && !with_backups { "Evidence freshness, unresolved risk and the most urgent findings." } else { r.2 };
            name.lines = super::model(vec![line(3, hint, 0)]);
            // The web's MD, CSV and JSON links.
            let dl = lines(vec![crate::KLine { kind: 15, text: "MD".into(), sub: "CSV".into(), icon: "JSON".into(), ..Default::default() }]);
            let mut send = t("");
            if admin {
                send.button = "Alerters".into();
                send.lead = SEND.into();
            }
            row(vec![name, dl, send])
        })
        .collect();
    let weekly = if o["policy"]["reports"]["weekly"].as_bool() == Some(true) { " and is on" } else { "" };
    let mut bands = vec![
        one(table(sec("vu-reports", 0, ""), &["REPORT", "DOWNLOAD", "SEND"], &[0.55, 0.3, 0.15], rows)),
        one(words("vu-rep-cli", &format!("Also with the CLI: wmi report summary --format md. Weekly delivery is set under Policy{weekly}."))),
    ];
    let sent = items(&e["reports"]);
    if !sent.is_empty() {
        bands.push(one(heading("vu-h-sent", "Sent")));
        let all: Vec<String> = sent.iter().take(10).map(|r| format!("{} · {} · {}", date(&s(r, "at")), s(r, "actor"), s(r, "summary"))).collect();
        bands.push(one(words(
            "vu-sent",
            &all.join(
                "
",
            ),
        )));
    }
    if operator {
        bands.push(one(heading("vu-h-drafts", "AI Drafts")));
        let ai = o["policy"]["ai"]["enabled"].as_bool() == Some(true);
        let drafts = items(&e["drafts"]);
        if ai || !drafts.is_empty() {
            let mut b = words("vu-draft-bar", "");
            if ai {
                b.buttons = super::model(vec![act("vu-draft-weekly", "Draft This Week's Report", false)]);
            }
            bands.push(one(b));
            if !drafts.is_empty() {
                bands.push(one(drafts_table(&drafts, admin)));
            }
        } else {
            bands.push(one(words("vu-draft-off", "AI drafts are off; an administrator can turn them on under Policy.")));
        }
    }
    bands
}

fn draft_tone(x: &str) -> i32 {
    match x {
        "draft" => 2,
        "reviewed" => 1,
        "failed" => 3,
        _ => 4,
    }
}

fn drafts_table(drafts: &[Value], admin: bool) -> crate::KSec {
    let rows = drafts
        .iter()
        .map(|d| {
            let status = s(d, "status").into_owned();
            let label = if status == "draft" { "not reviewed".to_string() } else { status.clone() };
            let mut title = t(s(d, "title").into_owned()).bold();
            let model = if s(d, "model").is_empty() { String::new() } else { format!(" · {}", s(d, "model")) };
            let mut tl = vec![line(3, format!("{}, {}{model}", s(d, "createdBy"), date(&s(d, "createdAt"))), 0)];
            if !s(d, "error").is_empty() {
                tl.push(line(14, s(d, "error").into_owned(), 3));
            }
            if !s(d, "content").is_empty() {
                tl.push(line(13, s(d, "content").into_owned(), 0));
            }
            if !s(d, "reviewedBy").is_empty() {
                let note = if s(d, "note").is_empty() { String::new() } else { format!(": {}", s(d, "note")) };
                tl.push(line(3, format!("{status} by {}{note}", s(d, "reviewedBy")), 0));
            }
            title.lines = super::model(tl);
            let mut acts = t("");
            if admin && status == "draft" {
                acts.button = "Mark Reviewed".into();
                acts.button2 = "Reject".into();
                acts.plain2 = true;
            }
            row(vec![lines(vec![badges(&[(label.as_str(), draft_tone(&status))])]), title, acts])
        })
        .collect();
    table(sec("vu-drafts", 0, ""), &["Status", "Draft", ""], &[0.16, 0.6, 0.24], rows)
}

fn download(app: &crate::App, kind: &'static str, format: &'static str) {
    let Some(client) = app.client() else { return };
    app.summary("Downloading…");
    app.rt.spawn(async move {
        let path = wemanageit::path("/api/vulnerabilities/reports/{kind}", &[("kind", kind)]);
        let r = client.download(&path, &[("format", format)]).await;
        crate::on_ui(move |app, _| match r {
            Ok(bytes) => match wmi_desktop_platform::save_download(&format!("vulnerabilities-{kind}.{format}"), &bytes) {
                Ok(saved) => app.summary(format!("Saved {saved} to Downloads.")),
                Err(e) => app.summary(format!("Not saved: {e}")),
            },
            Err(e) => app.summary(format!("Not saved: {}", crate::pages::explain(&e))),
        });
    });
}

fn download_sbom(app: &crate::App, a: &Value, spdx: bool) {
    let Some(client) = app.client() else { return };
    let id = s(a, "id").into_owned();
    let name = format!("{}{}.json", s(a, "name").replace(['/', ':', '\\'], "_"), if spdx { ".spdx" } else { "" });
    app.summary("Downloading…");
    app.rt.spawn(async move {
        let path = wemanageit::path("/api/vulnerabilities/artifacts/{id}/sbom", &[("id", &id)]);
        let q: &[(&str, &str)] = if spdx { &[("format", "spdx")] } else { &[] };
        let r = client.download(&path, q).await;
        crate::on_ui(move |app, _| match r {
            Ok(bytes) => match wmi_desktop_platform::save_download(&name, &bytes) {
                Ok(saved) => app.summary(format!("Saved {saved} to Downloads.")),
                Err(e) => app.summary(format!("Not saved: {e}")),
            },
            Err(e) => app.summary(format!("Not saved: {}", crate::pages::explain(&e))),
        });
    });
}

// ---- SBOMs --------------------------------------------------------------------------

fn sboms_tab(o: &Value, admin: bool) -> Vec<crate::KBand> {
    let mut bar =
        words("vu-sb-bar", "SBOMs are kept once per image ID and platform, and per Server, so new advisories are matched without exporting images again.");
    if admin {
        let mut b = act("vu-sb-import", "Import SBOM", false);
        b.lead = FILE_UP.into();
        bar.buttons = super::model(vec![b]);
    }
    let all = list(o, "artifacts");
    if all.is_empty() {
        return vec![one(bar), one(empty("vu-sb", "No SBOMs Yet", "Scan a Server to make SBOMs of its images and packages, or import one."))];
    }
    let rows = all.iter().map(sbom_row).collect();
    vec![
        one(bar),
        one(table(sec("vu-sb", 0, ""), &["SBOM", "COVERAGE", "OPEN", "LAST SCAN", "USED BY", "ACTIONS"], &[0.24, 0.16, 0.16, 0.16, 0.16, 0.12], rows)),
    ]
}

fn sbom_row(a: &Value) -> crate::KRow {
    let kind = match s(a, "kind").as_ref() {
        "image" => "Image",
        "host" => "Server",
        "sbom" => "Imported",
        _ => "",
    };
    let ident = match s(a, "kind").as_ref() {
        "image" => format!("{} · {}", short(&s(a, "identity")), s(a, "platform")),
        "host" => "operating system packages".into(),
        _ => short(&s(a, "identity")),
    };
    let name = s(a, "name").into_owned();
    let sbom = lines(vec![
        badges(&[(kind, 4)]),
        crate::KLine { kind: 1, text: name.as_str().into(), ..Default::default() },
        line(13, ident, 0),
        line(12, format!("{} components · {}", n(a, "components"), s(a, "format")), 0),
    ]);
    let (cl, ct) = match s(a, "coverage").as_ref() {
        "supported" => ("Checked".to_string(), 1),
        "eosl" => ("End of support".to_string(), 2),
        "unsupported" => ("Not checked".to_string(), 2),
        "pending" => ("Not scanned yet".to_string(), 4),
        x => (x.to_string(), 4),
    };
    let mut cov = vec![badges(&[(cl.as_str(), ct)])];
    if !s(a, "os").is_empty() {
        cov.push(line(12, s(a, "os").into_owned(), 0));
    }
    for x in list(a, "notes") {
        cov.push(line(3, x.as_str().unwrap_or("").to_string(), 0));
    }
    let open = counts(&a["open"]);
    let ls = &a["lastScan"];
    let last = if ls.is_object() {
        let (l, tn) = match s(ls, "status").as_ref() {
            "supported" => ("Scanned".to_string(), 1),
            "eosl" => ("Scanned · end of support".to_string(), 2),
            "unsupported" => ("Unsupported".to_string(), 2),
            "stale" => ("Stale advisory data".to_string(), 2),
            "error" => ("Error".to_string(), 3),
            x => (x.to_string(), 4),
        };
        let mut v = vec![badges(&[(l.as_str(), tn)]), line(12, date(&s(ls, "at")), 0)];
        if !s(ls, "error").is_empty() {
            v.push(line(3, s(ls, "error").into_owned(), 0));
        }
        lines(v)
    } else {
        lines(vec![badges(&[("Not scanned", 4)])])
    };
    // The web's download links: the SBOM as stored, and as SPDX when it is CycloneDX.
    let spdx = if s(a, "format") == "cyclonedx" { "SPDX" } else { "" };
    let acts = lines(vec![crate::KLine { kind: 15, text: "SBOM".into(), sub: spdx.into(), ..Default::default() }]);
    row(vec![sbom, lines(cov), open, last, lines(resources(a)), acts])
}

/// The web's Counts: a badge per severity with open findings.
fn counts(open: &Value) -> crate::KCell {
    let mut b: Vec<(String, i32)> = vec![];
    for sev in super::vulnerabilities::SEVERITIES {
        let k = n(open, sev);
        if k > 0 {
            b.push((format!("{k} {}", sev.to_lowercase()), super::vulnerabilities::severity_tone(sev)));
        }
    }
    if b.is_empty() {
        return lines(vec![badges(&[("None open", 1)])]);
    }
    let rows: Vec<crate::KLine> = b.chunks(1).map(|c| badges(&c.iter().map(|x| (x.0.as_str(), x.1)).collect::<Vec<_>>())).collect();
    lines(rows)
}

/// The web's Import SBOM dialog: a name and a JSON file.
fn import_form() -> Form {
    let name = F::text("name", "Name").hint("Such as the product or appliance it describes.").required();
    let mut file = F::new("file", "SBOM file", FK::Note).hint("CycloneDX or SPDX JSON, up to 32 MiB.");
    file.button = "Choose File".into();
    file.label = "SBOM file".into();
    let mut f = Form::new("vu-import", "Import SBOM", "POST", "/api/vulnerabilities/sboms", vec![name, file]);
    f.wide = true;
    f.submit = "Import and Scan".into();
    f.data = json!({"content": ""});
    f.ready = |f| !s(&f.data, "content").is_empty() && f.get("name").is_some_and(|x| !x.value.trim().is_empty());
    f.act = Some(|app, _, _| {
        let Some(path) = wmi_desktop_platform::pick_file("Choose an SBOM", "JSON files", "*.json") else { return };
        let content = match std::fs::read_to_string(&path) {
            Ok(c) => c,
            Err(e) => return app.summary(format!("Not read: {e}")),
        };
        let stem = path.file_stem().map(|x| x.to_string_lossy().into_owned()).unwrap_or_default();
        let shown = path.file_name().map(|x| x.to_string_lossy().into_owned()).unwrap_or_default();
        if let Some(f) = app.form.borrow_mut().as_mut() {
            f.data["content"] = json!(content);
            if let Some(n) = f.fields.iter_mut().find(|x| x.key == "name") {
                if n.value.trim().is_empty() {
                    n.value = stem;
                }
            }
            if let Some(x) = f.fields.iter_mut().find(|x| x.key == "file") {
                x.hint = shown;
            }
        }
        app.render();
    });
    f.local = Some(|app, body| {
        let content = app.form.borrow().as_ref().map(|f| s(&f.data, "content").into_owned()).unwrap_or_default();
        app.close_form();
        job(app, "/api/vulnerabilities/sboms".into(), json!({"name": body["name"], "content": content}));
    });
    f
}

// ---- Gate ---------------------------------------------------------------------------

fn gate_tab(e: &Value, o: &Value) -> Vec<crate::KBand> {
    let p = &o["policy"]["gate"];
    let kev = if p["kev"].as_bool() == Some(true) { " and known exploitation" } else { "" };
    // The build gate holds up Image builds, where the edition runs them.
    let with_builds = crate::nav::serves_module("builds");
    let mut k = sec("vu-gate-line", 32, "");
    let mut cells = vec![t("Deployments: "), t(s(p, "deployments").into_owned()).bold()];
    if with_builds {
        cells.push(t(" · builds: "));
        cells.push(t(s(p, "builds").into_owned()).bold());
    }
    cells.push(t(format!(
        " · blocking at {}{kev} · stale scans {}, unsupported {}, failed {}. Change it under Policy.",
        s(p, "priority"),
        s(p, "stale"),
        s(p, "unsupported"),
        s(p, "failed")
    )));
    k.rows = super::model(vec![row(cells)]);
    let all = items(&e["gate"]);
    if all.is_empty() {
        let words =
            if with_builds { "Deployments and builds are recorded here once a gate is on." } else { "Deployments are recorded here once a gate is on." };
        return vec![one(k), one(empty("vu-gate", "No Gate Decisions Yet", words))];
    }
    let rows = all
        .iter()
        .map(|d| {
            let mut what = t(s(d, "subject").into_owned()).bold();
            what.lines = super::model(vec![line(12, format!("{} on {}", s(d, "kind"), s(d, "environment")), 0)]);
            let outcome = s(d, "outcome").into_owned();
            let tone = match outcome.as_str() {
                "passed" => 1,
                "warned" => 2,
                "blocked" => 3,
                _ => 4,
            };
            let mut ol = vec![badges(&[(outcome.as_str(), tone)])];
            let used = list(d, "exceptions").len();
            if used > 0 {
                ol.push(line(12, format!("{used} exception used"), 0));
            }
            let reasons = list(d, "reasons");
            let rl = if reasons.is_empty() {
                vec![line(3, "Nothing found", 0)]
            } else {
                let mut v: Vec<crate::KLine> = reasons.iter().take(4).map(|r| line(12, r.as_str().unwrap_or("").to_string(), 0)).collect();
                if reasons.len() > 4 {
                    v.push(line(3, format!("and {} more", reasons.len() - 4), 0));
                }
                v
            };
            row(vec![t(date(&s(d, "at"))), what, lines(ol), lines(rl)])
        })
        .collect();
    vec![one(k), one(table(sec("vu-gate", 0, ""), &["WHEN", "WHAT", "OUTCOME", "REASONS"], &[0.2, 0.26, 0.16, 0.38], rows))]
}

// ---- Advisory Data ------------------------------------------------------------------

fn advisory_tab(o: &Value, admin: bool) -> Vec<crate::KBand> {
    let d = &o["database"];
    let db = &d["db"];
    let mut bands = vec![];
    let mut panel = table(sec("vu-db", 0, "Advisory Database"), &["", ""], &[0.2, 0.8], vec![]);
    let mut rows = vec![];
    let scanner2 = if d["installed"].as_bool() == Some(true) { format!("Trivy {}", s(d, "version")) } else { "Not installed".into() };
    let mut c = t(scanner2);
    c.lines = super::model(vec![line(3, format!("adapter {}", s(d, "adapter")), 0)]);
    rows.push(row(vec![t("Scanner").bold(), c]));
    if db.is_object() {
        let stale = d["stale"].as_bool() == Some(true);
        rows.push(row(vec![
            t("Database").bold(),
            lines(vec![
                line(0, format!("Updated {}", date(&s(db, "updatedAt"))), 0),
                badges(&[(if stale { "Stale" } else { "Current" }, if stale { 2 } else { 1 })]),
                line(12, format!("Next update {} · on Core since {}", date(&s(db, "nextUpdate")), date(&s(db, "downloadedAt"))), 0),
            ]),
        ]));
    } else {
        rows.push(row(vec![t("Database").bold(), badge("Not downloaded", 3)]));
    }
    let origin2 = if s(d, "origin").is_empty() { "—".to_string() } else { s(d, "origin").into_owned() };
    let mut oc = t(origin2);
    if !s(db, "source").is_empty() {
        oc.lines = super::model(vec![line(3, s(db, "source").into_owned(), 0)]);
    }
    rows.push(row(vec![t("Source").bold(), oc]));
    // The scheduled full scan of every Server.
    let fs = &o["fullScan"];
    if fs.is_object() {
        let last = if s(fs, "last").is_empty() { "Never".to_string() } else { date(&s(fs, "last")) };
        let next = if s(fs, "next").is_empty() { "Off".to_string() } else { date(&s(fs, "next")) };
        rows.push(row(vec![t("Last Full Scan").bold(), t(last)]));
        rows.push(row(vec![t("Next Full Scan").bold(), t(next)]));
    }
    panel.rows = super::model(rows);
    // Facts, without the table's heading row.
    panel.columns = slint::ModelRc::default();
    // The web's two cards: the database on the left (its buttons and the
    // offline words under its facts), the settings (each field across)
    // on the right.
    if !s(d, "refreshError").is_empty() {
        panel.error = format!("The last refresh failed: {}", s(d, "refreshError")).into();
    }
    if admin {
        let mut r = act("vu-db-refresh", "Refresh Now", false);
        r.lead = REFRESH.into();
        let mut u = act("vu-db-upload", "Upload Database", false);
        u.lead = FILE_UP.into();
        panel.bar_acts = super::model(vec![r, u]);
    }
    panel.bar_after = true;
    panel.footer = "Offline: download db.tar.gz of ghcr.io/aquasecurity/trivy-db:2 elsewhere (with oras pull) and upload it here.".into();
    if !admin {
        bands.push(one(panel));
        return bands;
    }
    let fields: Vec<super::draft::Field> = setting_fields()
        .into_iter()
        .map(|mut f| {
            f.half = false;
            f
        })
        .collect();
    let (rows, widths, _) = super::draft::rows_per(&fields, &settings_now(o), 2);
    let mut k = sec("vu-set", 7, "Settings");
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 2;
    k.buttons = super::model(vec![act("vu-set-save", "Save Settings", true)]);
    k.foot = true;
    bands.push(crate::kube::two_own(panel, k, 0.49));
    bands
}

thread_local! {
    /// Advisory Data's settings as edited (Null: as read).
    static SETTINGS: std::cell::RefCell<Value> = const { std::cell::RefCell::new(Value::Null) };
}

fn setting_fields() -> Vec<super::draft::Field> {
    use super::draft::{field, Kind};
    vec![
        field("/autoScan", "Scan Servers when their images change (pulls, deployments, builds)", Kind::Check),
        field(
            "/scope",
            "Scan",
            Kind::Select(vec![("containers".into(), "Images used by containers".into()), ("images".into(), "Every image on the Server".into())]),
        ),
        field("/maxAgeHours", "Stale after (hours)", Kind::Number).hint("Results from an older advisory database are marked stale."),
        field("/autoRefresh", "Download the advisory database when it is due (off for offline installations)", Kind::Check),
        field("/dbRepository", "Database mirror", Kind::Text).hint("Optional registry repository, such as registry.example.org/mirror/trivy-db:2."),
        field(
            "/fullScan",
            "Full Scan",
            Kind::Select(vec![("off".into(), "Off".into()), ("daily".into(), "Daily".into()), ("weekly".into(), "Weekly".into())]),
        )
        .hint("Scans every reachable Server and its own packages. Servers take turns, and one scanned in the last six hours is skipped."),
        field("/fullScanTime", "Full Scan Time", Kind::Text).hint("HH:MM in the instance time zone, such as 03:00."),
        field("/fullScanDay", "Full Scan Day (weekly)", Kind::Number).hint("0 is Sunday, 6 is Saturday."),
    ]
}

fn settings_now(o: &Value) -> Value {
    let d = SETTINGS.with(|x| x.borrow().clone());
    if d.is_object() {
        d
    } else {
        o["settings"].clone()
    }
}

fn settings_set(app: &crate::App, d: Value) {
    SETTINGS.with(|x| *x.borrow_mut() = d);
    app.render();
}

fn upload_database(app: &crate::App) {
    let Some(path) = wmi_desktop_platform::pick_file("Choose a Database Archive", "Database archives", "*.gz;*.tgz") else { return };
    let bytes = match std::fs::read(&path) {
        Ok(b) => b,
        Err(e) => return app.summary(format!("Not read: {e}")),
    };
    let Some(client) = app.client() else { return };
    app.summary("Uploading…");
    app.rt.spawn(async move {
        let headers = vec![("Content-Type".to_string(), "application/gzip".to_string()), ("X-WMI-Request".to_string(), "1".to_string())];
        let r = client.passthrough("POST", "/api/vulnerabilities/database", &headers, bytes).await;
        crate::on_ui(move |app, _| match r {
            Ok(p) => {
                let v: Value = serde_json::from_slice(&p.body).unwrap_or(Value::Null);
                if p.status < 300 {
                    app.show_job_id(s(&v, "id").into_owned());
                } else {
                    app.summary(if s(&v, "error").is_empty() { "Upload failed".to_string() } else { s(&v, "error").into_owned() });
                }
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

// ---- Clicks -------------------------------------------------------------------------

pub fn panel_act(app: &crate::App, o: &Value, e: &Value, sid: &str, id: &str, row: i32, item: i32) -> bool {
    if super::vulnplans::panel_act(app, o, e, sid, id, row, item) {
        return true;
    }
    if super::vulnpolicy::panel_act(app, o, sid, id, row, item) {
        return true;
    }
    let i = row.max(0) as usize;
    match (sid, id) {
        (_, "vu-ex-ask") => {
            let ctx = ctx_of(app, o, e);
            app.open_form(exception_form(&json!({"kind": "gate", "scope": "environment"}), &ctx));
        }
        ("vu-ex", "cell-icon") => {
            if let Some(x) = items(&e["exceptions"]).get(i) {
                app.open_form(decision_form(x, item % 100 == 0));
            }
        }
        ("vu-ex", "cell-button") => {
            if let Some(x) = items(&e["exceptions"]).get(i) {
                let path = wemanageit::path("/api/vulnerabilities/exceptions/{id}", &[("id", &s(x, "id"))]);
                call(app, "DELETE", path, None, |app, _| again(app));
            }
        }
        ("vu-reports", "cell-icon") => {
            let shown: Vec<&(&str, &str, &str)> =
                REPORTS.iter().filter(|r| !(r.0 == "backups" && (s(&e["me"], "role") == "viewer" || !crate::nav::serves_module("backuppolicies")))).collect();
            if let Some(r) = shown.get(i) {
                let format = ["md", "csv", "json"][(item % 100).clamp(0, 2) as usize];
                download(app, r.0, format);
            }
        }
        ("vu-reports", "cell-button") => {
            let shown: Vec<&(&str, &str, &str)> =
                REPORTS.iter().filter(|r| !(r.0 == "backups" && (s(&e["me"], "role") == "viewer" || !crate::nav::serves_module("backuppolicies")))).collect();
            if let Some(r) = shown.get(i) {
                let path = wemanageit::path("/api/vulnerabilities/reports/{kind}/send", &[("kind", r.0)]);
                call(app, "POST", path, Some(json!({})), |app, v| {
                    app.summary(format!("Sent {} to the Alerters.", n(v, "sent")));
                    again(app);
                });
            }
        }
        (_, "vu-draft-weekly") => job(app, "/api/vulnerabilities/drafts".into(), json!({"kind": "weekly"})),
        ("vu-drafts", "cell-button") | ("vu-drafts", "cell-button2") => {
            if let Some(d) = items(&e["drafts"]).get(i) {
                let path = wemanageit::path("/api/vulnerabilities/drafts/{id}/review", &[("id", &s(d, "id"))]);
                call(app, "PUT", path, Some(json!({"approve": id == "cell-button", "note": ""})), |app, _| again(app));
            }
        }
        (_, "vu-sb-import") => app.open_form(import_form()),
        ("vu-sb", "cell-icon") => {
            if let Some(a) = list(o, "artifacts").get(i) {
                download_sbom(app, a, item % 100 == 1);
            }
        }
        (_, "vu-db-refresh") => job(app, "/api/vulnerabilities/refresh".into(), json!({})),
        (_, "vu-db-upload") => upload_database(app),
        ("vu-set", "toggle") => {
            let mut d = settings_now(o);
            if super::draft::ticked(&setting_fields(), &mut d, i) {
                settings_set(app, d);
            }
        }
        (_, "vu-set-save") => {
            let body = match super::draft::body(&setting_fields(), &settings_now(o)) {
                Ok(b) => b,
                Err(e) => {
                    return {
                        app.summary(e);
                        true
                    }
                }
            };
            call(app, "PUT", "/api/vulnerabilities/settings".into(), Some(body), |app, _| {
                SETTINGS.with(|x| *x.borrow_mut() = Value::Null);
                app.summary("Settings saved.");
                again(app);
            });
        }
        _ => return false,
    }
    true
}

fn ctx_of(app: &crate::App, o: &Value, e: &Value) -> Value {
    let _ = app;
    json!({
        "people": o["people"],
        "artifacts": o["artifacts"],
        "environments": super::vulnerabilities::servers(e).iter().map(|x| json!({"id": x.0, "name": x.1})).collect::<Vec<_>>(),
    })
}

pub fn panel_pick(app: &crate::App, o: &Value, e: &Value, sid: &str, id: &str, i: i32) -> bool {
    if super::vulnplans::panel_pick(app, o, e, sid, id, i) || super::vulnpolicy::panel_pick(app, o, sid, id, i) {
        return true;
    }
    if sid == "vu-set" {
        let mut d = settings_now(o);
        let row = id.trim_start_matches("row-").parse::<usize>().unwrap_or(0);
        if super::draft::picked(&setting_fields(), &mut d, row, i.max(0) as usize) {
            settings_set(app, d);
        }
        return true;
    }
    false
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) -> bool {
    if super::vulnplans::panel_edit(app, sid, row, text) || super::vulnpolicy::panel_edit(app, sid, row, text) {
        return true;
    }
    if sid != "vu-set" {
        return false;
    }
    let Some((o, _)) = super::vulnerabilities::data(app) else { return true };
    let mut d = settings_now(&o);
    if super::draft::typed(&setting_fields(), &mut d, row.max(0) as usize, text) {
        SETTINGS.with(|x| *x.borrow_mut() = d);
    }
    true
}

pub fn demo_form(id: &str, o: &Value, e: &Value, ctx: &Value) -> Option<Form> {
    match id {
        "exception" => Some(exception_form(&json!({"kind": "gate", "scope": "environment"}), ctx)),
        "approve" => items(&e["exceptions"]).first().map(|x| decision_form(x, true)),
        "import" => Some(import_form()),
        _ => super::vulnplans::demo_form(id, o, e, ctx),
    }
}
