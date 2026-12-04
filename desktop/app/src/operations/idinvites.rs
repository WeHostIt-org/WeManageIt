//! Identity & Access › Invitations, as the web's: Invite Someone in the
//! page (the link is shown once) and the invitations with Revoke, which
//! asks first.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s};
use super::draft::{self, field, Field, Kind};
use crate::forms::Form;
use crate::kube::{act, one, row, sec, t, table, Cx};

thread_local! {
    /// Invite Someone as typed (Null: blank).
    static DRAFT: RefCell<Value> = const { RefCell::new(Value::Null) };
}

fn draft_now() -> Value {
    let d = DRAFT.with(|x| x.borrow().clone());
    if d.is_object() {
        d
    } else {
        json!({"email": "", "note": "", "providerId": "", "role": "viewer", "days": 7, "accountDays": 0, "grants": {}})
    }
}

pub async fn extra(client: &wemanageit::Client, out: &mut Value) {
    let get = |p: &'static str| async move { client.call("GET", p, &[], None).await.unwrap_or(Value::Null) };
    out["invitations"] = get("/api/authentication/invitations").await;
    // Workspaces are optional context; a standalone app has none.
    if crate::nav::serves_module("workspaces") {
        out["workspaces"] = get("/api/workspaces").await;
    }
}

fn fields(extra: &Value) -> Vec<Field> {
    let mut providers = vec![(String::new(), "Any provider, or a local password".to_string())];
    providers.extend(
        list(extra, "providers")
            .iter()
            .filter(|p| p["enabled"].as_bool() != Some(false) && s(&p["policy"], "provisioning") != "off")
            .map(|p| (s(p, "id").into_owned(), format!("{} only", s(p, "name")))),
    );
    let mut f = vec![
        field("/email", "Email (optional)", Kind::Text).hint("Recorded on the account; not used to match a sign-in."),
        field("/providerId", "Sign in with", Kind::Select(providers)),
        field("/role", "Role", Kind::Select(vec![("viewer".into(), "viewer".into()), ("operator".into(), "operator".into())]))
            .hint("Administrator is granted separately, never by invitation."),
        field("/days", "Invitation valid for (days)", Kind::Number),
        field("/accountDays", "Account expires after (days)", Kind::Number).hint("For contractors. 0 keeps the account until someone disables it."),
        field("/note", "Note (optional)", Kind::Text),
    ];
    let ws = list(extra, "workspaces");
    if !ws.is_empty() {
        f.push(field("", "Automation workspaces", Kind::Note));
        for w in ws {
            f.push(field(
                format!("/grants/{}", s(w, "id")),
                s(w, "name").into_owned(),
                Kind::Select(vec![(String::new(), "No access".into()), ("viewer".into(), "viewer".into()), ("admin".into(), "admin".into())]),
            ));
        }
    }
    f
}

pub fn bands(extra: &Value) -> Vec<crate::KBand> {
    let d = draft_now();
    let (rows, widths, _) = draft::rows(&fields(extra), &d);
    let mut k = sec("idinv-new", 7, "Invite Someone");
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 3;
    let mut b = act("idinv-create", "Create Invitation", true);
    b.lead = "M14.536 21.686a.5.5 0 0 0 .937-.024l6.5-19a.496.496 0 0 0-.635-.635l-19 6.5a.5.5 0 0 0-.024.937l7.93 3.18a2 2 0 0 1 1.112 1.11z M21.854 2.147l-10.94 10.939".into();
    k.buttons = super::model(vec![b]);
    k.foot = true;
    let ws = list(extra, "workspaces");
    let ws_name = |id: &str| ws.iter().find(|w| s(w, "id") == id).map(|w| s(w, "name").into_owned()).unwrap_or_else(|| "a removed workspace".into());
    let all = list(extra, "invitations");
    let rows = all
        .iter()
        .map(|i| {
            let name = [s(i, "email"), s(i, "note")].into_iter().find(|x| !x.is_empty()).map(|x| x.into_owned()).unwrap_or_else(|| "Unnamed invitation".into());
            let mut who = t(name);
            who.sub = format!("{}, {}", s(i, "createdBy"), crate::infra::ago(&s(i, "createdAt"), super::now())).into();
            let mut access =
                t(format!("{}{}", s(i, "role"), if s(i, "provider").is_empty() { String::new() } else { format!(" · {} only", s(i, "provider")) }));
            let mut sub: Vec<String> = list(i, "workspaces").iter().map(|w| format!("{} {}", ws_name(&s(w, "id")), s(w, "role"))).collect();
            if n(i, "accountDays") > 0 {
                sub.push(format!("Account expires {} days after accepting", n(i, "accountDays")));
            }
            access.sub = sub.join("\n").into();
            let st = s(i, "state").into_owned();
            let mut state = t(if st == "accepted" { format!("Accepted by {}", s(i, "acceptedBy")) } else { st.clone() }).tone(match st.as_str() {
                "open" => 1,
                "expired" => 2,
                _ => 4,
            });
            if st == "open" {
                state.sub = format!("Expires {}", crate::infra::ago(&s(i, "expiresAt"), super::now())).into();
            }
            let mut b = t("");
            if st == "open" {
                b.button = "Revoke".into();
            }
            row(vec![who, access, state, b])
        })
        .collect();
    let mut list_k = if all.is_empty() {
        let mut k = sec("idinv-list", 2, "Invitations");
        k.rows = super::model(vec![crate::kube::tabs::muted("No invitations yet.")]);
        k
    } else {
        table(sec("idinv-list", 0, "Invitations"), &["Invitation", "Access", "State", ""], &[0.32, 0.3, 0.24, 0.14], rows)
    };
    list_k.meta = format!("{} open", all.iter().filter(|i| s(i, "state") == "open").count()).into();
    vec![one(k), one(list_k)]
}

/// Revoke This Invitation? The link stops working; the record stays.
pub fn revoke_form(i: &Value) -> Form {
    let mut f = Form::new(
        "idinv-revoke",
        "Revoke This Invitation?",
        "DELETE",
        wemanageit::path("/api/authentication/invitations/{id}", &[("id", &s(i, "id"))]),
        vec![],
    );
    f.intro = "The link stops working at once. Accounts already created stay.".into();
    f.submit = "Revoke".into();
    f.done = "Invitation revoked.".into();
    f
}

fn data(app: &crate::App) -> Option<Value> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(p.chart.clone().unwrap_or(Value::Null)) } else { None }).flatten()
}

fn create(app: &crate::App) {
    let d = draft_now();
    let grants: Vec<Value> = d["grants"]
        .as_object()
        .map(|m| m.iter().filter(|(_, r)| r.as_str().is_some_and(|x| !x.is_empty())).map(|(id, r)| json!({"id": id, "role": r})).collect())
        .unwrap_or_default();
    let num = |k: &str| d[k].as_i64().or_else(|| d[k].as_str().and_then(|x| x.trim().parse().ok())).unwrap_or(0);
    let body = json!({
        "email": s(&d, "email").trim(), "note": s(&d, "note").trim(), "providerId": d["providerId"], "role": d["role"],
        "days": num("days"), "accountDays": num("accountDays"), "workspaces": grants,
    });
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("POST", "/api/authentication/invitations", &[], Some(body)).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => {
                DRAFT.with(|x| {
                    let mut d = draft_now();
                    d["email"] = json!("");
                    d["note"] = json!("");
                    d["grants"] = json!({});
                    *x.borrow_mut() = d;
                });
                let link = if s(&v, "link").is_empty() { s(&v, "token").into_owned() } else { s(&v, "link").into_owned() };
                let note = if s(&v, "link").is_empty() {
                    "Send this to the person you invited. It is shown once. Set the public address in Security to get a full link; they can open the sign-in page with ?invite= and this token."
                } else {
                    "Send this link to the person you invited. It is shown once; anyone with it can accept the invitation until it expires."
                };
                app.reveal_secret("Invitation Created", note, link);
                app.ops_tab(6);
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

enum Change {
    Text(String),
    Pick(usize),
}

fn change(app: &crate::App, row: i32, how: Change) {
    let Some(extra) = data(app) else { return };
    let f = fields(&extra);
    let mut d = draft_now();
    let r = row.max(0) as usize;
    let changed = match how {
        Change::Text(x) => draft::typed(&f, &mut d, r, &x),
        Change::Pick(i) => draft::picked(&f, &mut d, r, i),
    };
    if changed {
        DRAFT.with(|x| *x.borrow_mut() = d);
        app.render();
    }
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32) -> bool {
    if !sid.starts_with("idinv") && !id.starts_with("idinv") {
        return false;
    }
    match (sid, id) {
        (_, "idinv-create") => create(app),
        ("idinv-list", "cell-button") => {
            if let Some(i) = data(app).and_then(|e| list(&e, "invitations").get(row.max(0) as usize).cloned()) {
                app.open_form(revoke_form(&i));
            }
        }
        _ => {}
    }
    true
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) -> bool {
    if sid != "idinv-new" {
        return false;
    }
    change(app, id.trim_start_matches("row-").parse().unwrap_or(-1), Change::Pick(i.max(0) as usize));
    true
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) -> bool {
    if sid != "idinv-new" {
        return false;
    }
    change(app, row, Change::Text(text.to_string()));
    true
}

pub fn demo_extra(out: &mut Value) {
    out["invitations"] = json!([
        {"id": "i1", "email": "dana@example.com", "note": "", "providerId": "p1", "provider": "Example SSO", "role": "operator", "createdBy": "kyle",
         "createdAt": "2026-11-20T10:00:00Z", "expiresAt": "2026-11-27T10:00:00Z", "acceptedAt": null, "acceptedBy": "", "state": "open",
         "workspaces": [{"id": "w1", "role": "viewer"}], "accountDays": 90},
        {"id": "i2", "email": "", "note": "Auditor", "providerId": "", "provider": "", "role": "viewer", "createdBy": "kim",
         "createdAt": "2026-10-01T10:00:00Z", "expiresAt": "2026-10-08T10:00:00Z", "acceptedAt": "2026-10-02T10:00:00Z", "acceptedBy": "sam", "state": "accepted",
         "workspaces": [], "accountDays": 0},
        {"id": "i3", "email": "old@example.com", "note": "", "providerId": "", "provider": "", "role": "viewer", "createdBy": "kim",
         "createdAt": "2026-08-01T10:00:00Z", "expiresAt": "2026-08-08T10:00:00Z", "acceptedAt": null, "acceptedBy": "", "state": "expired",
         "workspaces": [], "accountDays": 0}
    ]);
}
