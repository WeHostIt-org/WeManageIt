//! Identity & Access › Elevation and Sessions, as the web's: elevation
//! requests with Approve, Deny and Revoke (at once, as the web) and what was done while
//! elevated; every signed-in session, with End (asks first).

use serde_json::{json, Value};

use super::catalog::{list, n, s};
use crate::forms::Form;
use crate::kube::{one, row, sec, t, table, Cx};

pub async fn extra(client: &wemanageit::Client, tab: i32, out: &mut Value) {
    let get = |p: &'static str| async move { client.call("GET", p, &[], None).await.unwrap_or(Value::Null) };
    if tab == 9 {
        out["elevations"] = get("/api/authentication/elevations").await;
        out["me"] = json!(s(&get("/api/me").await, "username"));
    } else {
        out["sessions"] = get("/api/authentication/sessions").await;
    }
}

fn ago(x: &str) -> String {
    crate::infra::ago(x, super::now())
}

// ---- Elevation ----------------------------------------------------------------------

fn live(state: &str) -> bool {
    matches!(state, "pending" | "approved" | "active")
}

pub fn elevation_bands(extra: &Value) -> Vec<crate::KBand> {
    let me = s(extra, "me").into_owned();
    let all = list(extra, "elevations");
    let mut intro = sec("idel-intro", 11, "");
    intro.note = (
        "People request a higher role for a limited time with a reason. Someone else approves it (two people for administrator when the policy says so); the requester confirms it's them to start it, and it ends on its own. Everything they do meanwhile is listed with the request."
    )
    .into();
    let rows = all
        .iter()
        .map(|e| {
            let mut req = t(format!("{}: {} → {}", s(e, "username"), s(e, "baseRole"), s(e, "role")));
            req.sub = format!("{} minutes · {}", n(e, "minutes"), ago(&s(e, "requestedAt"))).into();
            let mut why = t(s(e, "justification").into_owned());
            let usage = list(e, "usage");
            if !usage.is_empty() {
                let lines: Vec<String> = usage.iter().map(|u| format!("{} · {} · {}", s(u, "action"), ago(&s(u, "at")), s(u, "outcome"))).collect();
                why.sub = format!("{} Actions While Elevated\n{}", usage.len(), lines.join("\n")).into();
            }
            let st = s(e, "state").into_owned();
            let approvals = list(e, "approvals");
            let words = if st == "pending" {
                format!("Waiting · {} of {} approvals", approvals.len(), n(e, "requiredApprovals"))
            } else if st == "active" {
                "Active".into()
            } else {
                st.clone()
            };
            let mut state = t(words).tone(match st.as_str() {
                "approved" => 1,
                "pending" | "active" => 2,
                _ => 4,
            });
            let mut sub = vec![];
            if st == "active" && !s(e, "expiresAt").is_empty() {
                sub.push(format!("ends {}", ago(&s(e, "expiresAt"))));
            }
            if !approvals.is_empty() {
                sub.push(format!("approved by {}", approvals.iter().map(|a| s(a, "by").into_owned()).collect::<Vec<_>>().join(", ")));
            }
            state.sub = sub.join("\n").into();
            let mut b = t("");
            let can_decide = st == "pending" && s(e, "username") != me.as_str() && !approvals.iter().any(|a| s(a, "by") == me.as_str());
            if can_decide {
                b.button = "Approve".into();
                b.button2 = "Deny".into();
                b.plain2 = true;
            }
            let mut r = t("");
            if live(&st) {
                r.button = "Revoke".into();
                r.red = true;
            }
            row(vec![req, why, state, b, r])
        })
        .collect();
    let mut k = if all.is_empty() {
        let mut k = sec("idel-list", 2, "Requests");
        k.rows = super::model(vec![crate::kube::tabs::muted("No requests yet.")]);
        k
    } else {
        table(sec("idel-list", 0, "Requests"), &["Request", "Why", "State", "", ""], &[0.24, 0.3, 0.2, 0.16, 0.1], rows)
    };
    k.meta = format!("{} waiting", all.iter().filter(|e| s(e, "state") == "pending").count()).into();
    vec![one(intro), one(k)]
}

// ---- Sessions -----------------------------------------------------------------------

pub fn session_bands(extra: &Value) -> Vec<crate::KBand> {
    let all = list(extra, "sessions");
    let rows = all
        .iter()
        .map(|x| {
            let mut who = t(s(x, "username").into_owned());
            who.link = true;
            if x["current"].as_bool() == Some(true) {
                who.sub = "You".into();
            }
            let mut b = t(super::identity::browser(&s(x, "userAgent")));
            b.sub = if s(x, "address").is_empty() { "Unknown address".into() } else { s(x, "address").into_owned().into() };
            let (words, tone) = match s(x, "assurance").as_ref() {
                "single" => ("One factor", 4),
                "mfa" => ("Second factor", 1),
                "phishing-resistant" => ("Passkey", 1),
                _ => ("Unknown", 4),
            };
            let mut proven = t(words).tone(tone);
            proven.sub = s(x, "method").into_owned().into();
            let mut last = t(ago(&s(x, "lastSeen")));
            last.sub = format!("ends {}", ago(&s(x, "expiresAt"))).into();
            let mut end = t("");
            if x["current"].as_bool() != Some(true) {
                end.button = "End".into();
                end.lead = "M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4 M16 17l5-5-5-5 M21 12H9".into();
            }
            row(vec![who, b, proven, last, end])
        })
        .collect();
    let mut k =
        table(sec("idses-list", 0, "Signed-In Sessions"), &["Person", "Browser", "Proven with", "Last active", ""], &[0.18, 0.28, 0.2, 0.2, 0.14], rows);
    k.meta = all.len().to_string().into();
    vec![one(k)]
}

/// End a session: it is signed out at its next request.
pub fn end_form(x: &Value) -> Form {
    let mut f = Form::new(
        "idses-end",
        &format!("End {}'s Session?", s(x, "username")),
        "DELETE",
        wemanageit::path("/api/authentication/sessions/{id}", &[("id", &s(x, "id"))]),
        vec![],
    );
    f.intro = format!(
        "{} at {} is signed out at its next request.",
        super::identity::browser(&s(x, "userAgent")),
        if s(x, "address").is_empty() { "an unknown address".into() } else { s(x, "address").into_owned() }
    );
    f.submit = "End Session".into();
    f.danger = true;
    f.done = "Session ended.".into();
    f
}

// ---- Events -------------------------------------------------------------------------

fn data(app: &crate::App) -> Option<Value> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(p.chart.clone().unwrap_or(Value::Null)) } else { None }).flatten()
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, item: i32) -> bool {
    if sid != "idel-list" && sid != "idses-list" {
        return false;
    }
    let Some(extra) = data(app) else { return true };
    let i = row.max(0) as usize;
    if sid == "idses-list" {
        if let Some(x) = list(&extra, "sessions").get(i) {
            match id {
                "link" => super::identity::open(app, &s(x, "userId")),
                "cell-button" => app.open_form(end_form(x)),
                _ => {}
            }
        }
        return true;
    }
    let Some(e) = list(&extra, "elevations").get(i).cloned() else { return true };
    let decision = format!("{}/decision", wemanageit::path("/api/authentication/elevations/{id}", &[("id", &s(&e, "id"))]));
    match (id, item) {
        ("cell-button", 3) => app.request("POST", decision, Some(json!({"approve": true, "note": ""})), "Approved."),
        ("cell-button2", 3) => app.request("POST", decision, Some(json!({"approve": false, "note": ""})), "Denied."),
        ("cell-button", 4) => app.request("DELETE", wemanageit::path("/api/me/elevations/{id}", &[("id", &s(&e, "id"))]), None, "Elevation revoked."),
        _ => {}
    }
    true
}

pub fn demo_extra(out: &mut Value) {
    out["elevations"] = json!([
        {"id": "e1", "userId": "u2", "username": "kyle", "role": "admin", "baseRole": "operator", "justification": "Rotate the backup repository keys after the audit",
         "minutes": 60, "state": "pending", "requiredApprovals": 2, "approvals": [{"by": "lee", "at": "2026-11-23T09:00:00Z", "note": ""}], "requestedAt": "2026-11-23T08:30:00Z"},
        {"id": "e2", "userId": "u3", "username": "sam", "role": "operator", "baseRole": "viewer", "justification": "Restart the media stack during the incident",
         "minutes": 30, "state": "active", "requiredApprovals": 1, "approvals": [{"by": "kim", "at": "2026-11-23T10:00:00Z", "note": ""}],
         "requestedAt": "2026-11-23T09:50:00Z", "expiresAt": "2026-11-23T23:40:00Z",
         "usage": [{"at": "2026-11-23T10:05:00Z", "action": "POST /api/stacks/media/restart", "resource": "media", "outcome": "ok"}]},
        {"id": "e3", "userId": "u3", "username": "sam", "role": "admin", "baseRole": "viewer", "justification": "Check the settings",
         "minutes": 15, "state": "denied", "requiredApprovals": 1, "approvals": [], "requestedAt": "2026-11-01T09:00:00Z"}
    ]);
    if out["me"].is_null() {
        out["me"] = json!("kim");
    }
    out["sessions"] = json!([
        {"id": "s1", "userId": "u1", "username": "kim", "userAgent": "Mozilla/5.0 (Windows NT 10.0) Chrome/130.0", "address": "10.0.0.12", "method": "Example SSO",
         "assurance": "phishing-resistant", "current": true, "createdAt": "2026-11-23T08:00:00Z", "lastSeen": "2026-11-23T10:00:00Z", "expiresAt": "2026-11-24T08:00:00Z"},
        {"id": "s2", "userId": "u2", "username": "kyle", "userAgent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) Firefox/132.0", "address": "", "method": "Password",
         "assurance": "mfa", "current": false, "createdAt": "2026-11-22T08:00:00Z", "lastSeen": "2026-11-23T09:00:00Z", "expiresAt": "2026-11-24T09:00:00Z"},
        {"id": "s3", "userId": "u3", "username": "sam", "userAgent": "Mozilla/5.0 (X11; Linux x86_64) Chrome/129.0", "address": "10.0.0.40", "method": "Password",
         "assurance": "single", "current": false, "createdAt": "2026-11-20T08:00:00Z", "lastSeen": "2026-11-21T09:00:00Z", "expiresAt": "2026-11-27T09:00:00Z"}
    ]);
}
