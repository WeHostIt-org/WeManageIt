//! Identity & Access › Security Policy, as the web's: findings and
//! emergency access side by side, the policy in four panels (Sessions,
//! Factors, Step-Up with Use Recommended, Temporary Elevation and
//! History) saved together, and the policy's history.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s};
use super::draft::{self, field, note, Field, Kind};
use crate::kube::{act, one, row, sec, t, table, Cx};

thread_local! {
    /// The policy as edited (Null: as saved).
    static DRAFT: RefCell<Value> = const { RefCell::new(Value::Null) };
}

/// The operations that need a step-up unless an administrator says
/// otherwise: destructive restores and backup deletion.
const RECOMMENDED: [&str; 7] = [
    "POST /api/backup-restores/{id}/run",
    "POST /api/backup-repositories/{id}/restore",
    "DELETE /api/backup-repositories/{id}",
    "DELETE /api/backups/{name}",
    "DELETE /api/backup-snapshots/{id}",
    "POST /api/proxmox/{id}/backups/restore",
    "POST /api/kubernetes-protection/{plan}/restore",
];

const PANELS: [&str; 4] = ["idpol-sessions", "idpol-factors", "idpol-stepup", "idpol-elev"];

pub async fn extra(client: &wemanageit::Client, out: &mut Value) {
    let get = |p: &'static str| async move { client.call("GET", p, &[], None).await.unwrap_or(Value::Null) };
    out["summary"] = get("/api/authentication/security-summary").await;
    out["policy"] = get("/api/authentication/policy").await;
    out["history"] = get("/api/authentication/policy/history").await;
}

fn draft_now(extra: &Value) -> Value {
    let d = DRAFT.with(|x| x.borrow().clone());
    if d.is_object() {
        d
    } else {
        extra["policy"].clone()
    }
}

fn roles() -> Vec<(String, String)> {
    ["viewer", "operator", "admin"].iter().map(|r| (r.to_string(), r.to_string())).collect()
}

fn fields(sid: &str) -> Vec<Field> {
    match sid {
        "idpol-sessions" => vec![
            field("/sessionHours", "Sessions last (hours)", Kind::Number).hint("1–720. Providers can set a shorter limit."),
            field("/idleMinutes", "Sign out after inactivity (minutes)", Kind::Number).hint("0 never; otherwise 5–1440."),
        ],
        "idpol-factors" => {
            let mut pw = field("/passwordless", "Allow passwordless sign-in with passkeys registered for it", Kind::Check);
            pw.half = false;
            vec![
                field("/mfaRoles", "A second factor is required for", Kind::Checks(roles())),
                field("/phishingResistantRoles", "A passkey (phishing-resistant) is required for", Kind::Checks(roles())),
                note("A session below its role's requirement can only manage its own security until the person confirms with the required factor. A provider's own MFA counts only when its sign-in policy trusts it."),
                pw,
            ]
        }
        "idpol-stepup" => {
            let mut f = field("/stepUpOperations", "Operations that need a fresh confirmation", Kind::Lines).hint(
                "One per line, as METHOD and API path. Applies to browser sessions; a sign-in in the last five minutes also counts. Account-security changes always need one.",
            );
            f.half = false;
            vec![f]
        }
        "idpol-elev" => vec![
            field("/maxElevationMinutes", "Longest elevation (minutes)", Kind::Number).hint("15–480."),
            field("/historyDays", "Keep policy history (days)", Kind::Number).hint("30–3650."),
            field("/twoPersonAdmin", "Administrator elevation needs two approvers", Kind::Check),
        ],
        _ => vec![],
    }
}

fn ago(x: &str) -> String {
    crate::infra::ago(x, super::now())
}

/// What a change changed, as the web's: key: before → after; …
fn changed(before: &Value, after: &Value) -> String {
    let (Some(b), Some(a)) = (before.as_object(), after.as_object()) else { return String::new() };
    let mut keys: Vec<&String> = b.keys().chain(a.keys()).collect();
    keys.dedup();
    let mut seen = std::collections::HashSet::new();
    keys.retain(|k| seen.insert(*k));
    keys.iter()
        .filter(|k| b.get(**k) != a.get(**k))
        .map(|k| format!("{k}: {} → {}", b.get(*k).unwrap_or(&Value::Null), a.get(*k).unwrap_or(&Value::Null)))
        .collect::<Vec<_>>()
        .join("; ")
}

fn strings(v: &Value) -> Vec<String> {
    v.as_array().map(|a| a.iter().filter_map(|x| x.as_str().map(str::to_string)).collect()).unwrap_or_default()
}

fn findings(m: &Value) -> crate::KSec {
    let f = strings(&m["findings"]);
    let mut k = sec("idpol-findings", 1, "Findings");
    k.meta = f.len().to_string().into();
    let mut rows = vec![];
    if f.is_empty() {
        rows.push(row(vec![t("").sub("Nothing needs attention").tone(1)]));
    }
    rows.extend(f.iter().map(|x| row(vec![t("").sub(x.clone()).tone(2)])));
    let facts = vec![
        row(vec![t("Administrators").sub(n(m, "administrators").to_string())]),
        row(vec![t("Local administrators").sub(n(m, "localAdmins").to_string())]),
        row(vec![t("Active without a second factor").sub(n(m, "activeWithoutMfa").to_string())]),
        row(vec![t("Elevations active / waiting").sub(format!("{} / {}", n(m, "activeElevations"), n(m, "pendingElevations")))]),
        row(vec![t("Suspicious sign-ins, 7 days").sub(n(m, "suspiciousSignIns").to_string())]),
    ];
    rows.extend(super::identity::per_line(facts, 2));
    for (label, key) in [
        ("Administrators without a second factor", "adminsWithoutMfa"),
        ("Cannot meet the factor policy yet", "mfaRequiredMissing"),
        ("Administrators granted by mappings", "adminsFromMappings"),
        ("Failing providers", "staleProviders"),
        ("Unused API keys", "unusedApiKeys"),
    ] {
        let l = strings(&m[key]);
        if !l.is_empty() {
            rows.push(row(vec![t("").sub(format!("{label}: {}", l.join(", ")))]));
        }
    }
    k.rows = super::model(rows);
    k.widths = super::model(vec![220.0]);
    k
}

fn emergency(m: &Value) -> crate::KSec {
    let e = list(m, "emergencyAccounts");
    let mut k = sec("idpol-emergency", 2, "Emergency Access");
    k.meta = e.len().to_string().into();
    let mut rows = vec![crate::kube::tabs::muted(
        "Emergency accounts are administrators with a local password and a second factor. Provider enforcement never blocks them, so they work during a provider outage, and every sign-in alerts administrators. Mark one on a person's page. Prove it still works by confirming with its second factor under Account & security at least every 90 days.",
    )];
    if e.is_empty() {
        rows.push(row(vec![t("No emergency account").tone(2)]));
    }
    for a in e {
        let mut c = t(s(a, "username").into_owned()).bold();
        if s(a, "verifiedAt").is_empty() {
            c.sub = "never tested".into();
            c.tone = 2;
        } else {
            c.sub = format!("tested {}", ago(&s(a, "verifiedAt"))).into();
        }
        rows.push(row(vec![c]));
    }
    k.rows = super::model(rows);
    k
}

pub fn bands(extra: &Value) -> Vec<crate::KBand> {
    let mut bands = vec![];
    let m = &extra["summary"];
    if m.is_object() {
        // Each at its own height, as the web's.
        bands.push(crate::kube::two_own(findings(m), emergency(m), 0.5));
    }
    let p = draft_now(extra);
    if p.is_object() {
        for (sid, title) in PANELS.iter().zip(["Sessions", "Factors", "Step-Up", "Temporary Elevation and History"]) {
            let (rows, widths, _) = draft::rows(&fields(sid), &p);
            let mut k = sec(sid, 7, title);
            k.rows = super::model(rows);
            k.widths = super::model(widths);
            k.cols = 3;
            if *sid == "idpol-stepup" {
                k.actions = super::model(vec![act("idpol-recommended", "Use Recommended", false)]);
            }
            bands.push(one(k));
        }
        let mut save = sec("idpol-save", 16, "");
        save.buttons = super::model(vec![act("idpol-save", "Save Security Policy", true)]);
        bands.push(one(save));
    }
    let h = list(extra, "history");
    let mut k = if h.is_empty() {
        let mut k = sec("idpol-history", 2, "Policy History");
        k.rows = super::model(vec![crate::kube::tabs::muted("No changes recorded yet.")]);
        k
    } else {
        let rows = h
            .iter()
            .map(|c| {
                let what = changed(&c["before"], &c["after"]);
                row(vec![
                    t(s(c, "kind").into_owned()).bold().sub(ago(&s(c, "createdAt"))),
                    t(if what.is_empty() { "—".into() } else { what }).mono(),
                    t(s(c, "actor").into_owned()),
                ])
            })
            .collect();
        table(sec("idpol-history", 0, "Policy History"), &["Change", "What changed", "By"], &[0.22, 0.6, 0.18], rows)
    };
    k.meta = h.len().to_string().into();
    bands.push(one(k));
    bands
}

fn data(app: &crate::App) -> Option<Value> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(p.chart.clone().unwrap_or(Value::Null)) } else { None }).flatten()
}

fn save(app: &crate::App, extra: &Value) {
    let d = draft_now(extra);
    let all: Vec<Field> = PANELS.iter().flat_map(|p| fields(p)).collect();
    let mut body = match draft::body(&all, &d) {
        Ok(b) => b,
        Err(e) => {
            app.summary(e);
            return;
        }
    };
    // Lines as the web sends them: trimmed, without empty ones (no
    // splitting on commas).
    body["stepUpOperations"] = json!(strings(&d["stepUpOperations"]).iter().map(|l| l.trim().to_string()).filter(|l| !l.is_empty()).collect::<Vec<_>>());
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("PUT", "/api/authentication/policy", &[], Some(body)).await;
        crate::on_ui(move |app, _| match r {
            Ok(_) => {
                DRAFT.with(|x| *x.borrow_mut() = Value::Null);
                app.summary("Security policy saved.");
                app.ops_tab(11);
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

enum Change {
    Text(String),
    Pick(usize),
    Tick,
}

fn change(app: &crate::App, sid: &str, row: i32, how: Change) {
    let Some(extra) = data(app) else { return };
    let f = fields(sid);
    let mut d = draft_now(&extra);
    let r = row.max(0) as usize;
    let changed = match how {
        Change::Text(x) => draft::typed(&f, &mut d, r, &x),
        Change::Pick(i) => draft::picked(&f, &mut d, r, i),
        Change::Tick => draft::ticked(&f, &mut d, r),
    };
    if changed {
        DRAFT.with(|x| *x.borrow_mut() = d);
        app.render();
    }
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32) -> bool {
    if !sid.starts_with("idpol") && !id.starts_with("idpol") {
        return false;
    }
    let Some(extra) = data(app) else { return true };
    match id {
        "idpol-save" => save(app, &extra),
        "idpol-recommended" => {
            let mut d = draft_now(&extra);
            d["stepUpOperations"] = json!(RECOMMENDED);
            DRAFT.with(|x| *x.borrow_mut() = d);
            app.render();
        }
        "toggle" if PANELS.contains(&sid) => change(app, sid, row, Change::Tick),
        _ => {}
    }
    true
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) -> bool {
    if !PANELS.contains(&sid) {
        return false;
    }
    change(app, sid, id.trim_start_matches("row-").parse().unwrap_or(-1), Change::Pick(i.max(0) as usize));
    true
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) -> bool {
    if !PANELS.contains(&sid) {
        return false;
    }
    change(app, sid, row, Change::Text(text.to_string()));
    true
}

pub fn demo_extra(out: &mut Value) {
    out["summary"] = json!({
        "administrators": 3, "adminsWithoutMfa": ["lee"], "adminsFromMappings": ["sam"], "activeWithoutMfa": 4, "mfaRequiredMissing": ["lee"],
        "dormantAdmins": [], "staleProviders": [], "unusedApiKeys": ["old-deploy"],
        "emergencyAccounts": [{"username": "breakglass", "verifiedAt": "2026-10-01T10:00:00Z", "hasFactor": true}, {"username": "breakglass2", "verifiedAt": null, "hasFactor": true}],
        "localAdmins": 2, "activeElevations": 1, "pendingElevations": 1, "suspiciousSignIns": 0,
        "findings": ["1 administrator has no second factor", "An emergency account has never been tested"]
    });
    out["policy"] = json!({
        "sessionHours": 12, "idleMinutes": 60, "mfaRoles": ["admin"], "phishingResistantRoles": [], "passwordless": true,
        "stepUpOperations": ["DELETE /api/backups/{name}"], "twoPersonAdmin": true, "maxElevationMinutes": 120, "historyDays": 365
    });
    out["history"] = json!([
        {"id": 2, "kind": "policy", "target": "", "before": {"sessionHours": 24, "twoPersonAdmin": false}, "after": {"sessionHours": 12, "twoPersonAdmin": true}, "actor": "kim", "createdAt": "2026-11-20T10:00:00Z"},
        {"id": 1, "kind": "policy", "target": "", "before": {"mfaRoles": []}, "after": {"mfaRoles": ["admin"]}, "actor": "kyle", "createdAt": "2026-10-02T10:00:00Z"}
    ]);
}
