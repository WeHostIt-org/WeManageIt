//! Security & Sign-In, as the web's: the authenticator app, passkeys,
//! recovery codes, your name and email, linked logins, API keys, access
//! reviews you own, temporary access and your signed-in sessions, two
//! panels to a line. Name, email, a local password, API keys, recovery
//! codes, review decisions, temporary access and signing out are done
//! here; a new key and new recovery codes are shown once through the
//! reveal dialog. Passkeys and the authenticator app (which need the
//! browser's security prompts), linking logins, and removing a
//! credential or a key happen in the browser.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s, Items, Spec, Tab};
use super::draft::{self, field, note, Field, Kind};
use crate::forms::Form;
use crate::kube::{one, row, sec, t, table, Cx};

thread_local! {
    /// The forms as typed, by panel (Null: as loaded).
    static DRAFTS: RefCell<Value> = RefCell::new(json!({}));
}

fn draft_of(key: &str, start: Value) -> Value {
    let d = DRAFTS.with(|x| x.borrow()[key].clone());
    if d.is_object() {
        d
    } else {
        start
    }
}

fn keep(key: &str, v: Value) {
    DRAFTS.with(|x| x.borrow_mut()[key] = v);
}

pub fn reset() {
    DRAFTS.with(|x| *x.borrow_mut() = json!({}));
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let get = |p: &'static str| async move { client.call("GET", p, &[], None).await.unwrap_or(Value::Null) };
    json!({
        "keys": get("/api/me/api-keys").await,
        "sessions": get("/api/me/sessions").await,
        "account": get("/api/me/account").await,
        "reviews": get("/api/me/reviews").await,
        "elevations": get("/api/me/elevations").await,
        "me": get("/api/me").await,
        // Whether a local sign-in exists, under a name the page's
        // scrubbing keeps (it drops any field named for a password).
        "local": get("/api/me/security").await["localPassword"].as_bool() == Some(true),
    })
}

fn info(p: &super::catalog::Page) -> Value {
    p.items.first().cloned().unwrap_or(Value::Null)
}

fn data(app: &crate::App) -> Option<(Value, Value)> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some((info(p), p.chart.clone().unwrap_or(Value::Null))) } else { None }).flatten()
}

fn buttons(labels: &[&str]) -> crate::KRow {
    let mut r = row(labels.iter().map(|l| t(*l)).collect());
    r.kind = 31;
    r
}

/// 2027-02-11… as the web's toLocaleDateString: 2/11/2027.
fn day(at: &str) -> String {
    let p: Vec<u32> = at.get(..10).unwrap_or("").split('-').filter_map(|x| x.parse().ok()).collect();
    match p.as_slice() {
        [y, m, d] => format!("{m}/{d}/{y}"),
        _ => "never".into(),
    }
}

/// Settings rows one under another, each across, so form rows can follow.
fn stacked(id: &str, title: &str, rows: Vec<crate::KRow>) -> crate::KSec {
    let mut k = sec(id, 7, title);
    k.cols = 3;
    for r in rows {
        draft::push_across(&mut k, r);
    }
    k
}

fn lone(label: &str) -> crate::KCell {
    let mut c = t("");
    c.button = label.into();
    c
}

fn across(mut f: Field) -> Field {
    f.half = false;
    f
}

/// A panel of draft rows, every field across, as the web's stacked forms.
fn form_panel(id: &str, title: &str, fields: &[Field], d: &Value) -> crate::KSec {
    let (rows, widths, _) = draft::rows(fields, d);
    let mut k = sec(id, 7, title);
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 3;
    k
}

// ---- Panels -------------------------------------------------------------------------

fn authenticator(i: &Value) -> crate::KSec {
    let on = i["totp"].as_bool() == Some(true);
    let mut k = sec("acc-totp", 7, "Authenticator App");
    k.meta = if on { "Enabled" } else { "Not enabled" }.into();
    k.note_tone = if on { 1 } else { 4 };
    k.rows = super::model(vec![
        crate::kube::tabs::muted("Use a six-digit code from your authenticator after your primary sign-in."),
        buttons(&[if on { "Remove Authenticator" } else { "Set Up Authenticator" }]),
    ]);
    k
}

fn passkeys(i: &Value) -> crate::KSec {
    let mut rows = vec![crate::kube::tabs::muted("Verify sign-ins using a device PIN, biometric check, or security key.")];
    for (n, pk) in list(i, "passkeys").iter().enumerate() {
        // A rule between passkeys, as the web's.
        if n > 0 {
            rows.push(crate::KRow { kind: 55, cells: super::model(vec![t("")]), ..Default::default() });
        }
        let mut r = row(vec![t(s(pk, "name").into_owned()), lone("Remove Passkey")]);
        r.kind = 27;
        rows.push(r);
    }
    rows.push(crate::kube::tabs::muted("Adding a passkey uses your browser's security prompt."));
    rows.push(buttons(&["Add Passkey"]));
    let mut k = sec("acc-passkeys", 7, "Passkeys as a Second Factor");
    k.rows = super::model(rows);
    k
}

fn recovery(i: &Value) -> crate::KSec {
    let mut k = sec("acc-recovery", 7, "Recovery Codes");
    k.rows = super::model(vec![
        crate::kube::tabs::muted(&format!(
            "{} unused codes. Each code replaces your second factor once. Keep them somewhere safe outside this workspace.",
            n(i, "recoveryRemaining")
        )),
        buttons(&["Replace Recovery Codes", "Test My Second Factor"]),
    ]);
    k
}

fn name_fields(a: &Value) -> Vec<Field> {
    let managed = a["nameManaged"].as_bool() == Some(true);
    vec![
        note(format!(
            "You sign in as {}, which does not change.{}",
            s(a, "username"),
            if managed { " Your directory sets the name shown for you." } else { " Choose the name shown for you." }
        )),
        across(field("/displayName", "Display name", Kind::Text).hint("Leave empty to show your username.").off(managed)),
    ]
}

fn email_fields(a: &Value) -> Vec<Field> {
    let mut words = if s(a, "email").is_empty() {
        "No email address: you cannot reset a forgotten password yourself.".to_string()
    } else {
        format!("Password reset links go to {}.", s(a, "email"))
    };
    if a["local"].as_bool() == Some(false) {
        words += " This account signs in through an identity provider, so its password is reset there.";
    }
    vec![
        note(words),
        across(field("/email", "Email address", Kind::Text).hint("Leave empty to remove it.")),
        across(field("/current", "Current password", Kind::Secret)),
    ]
}

fn profile_draft(a: &Value) -> Value {
    draft_of("profile", json!({"displayName": s(a, "displayName"), "email": s(a, "email"), "current": ""}))
}

/// Name and Email, each its own card as the web's (AccountEmail).
fn name_card(a: &Value) -> crate::KSec {
    let mut k = form_panel("acc-profile", "Name", &name_fields(a), &profile_draft(a));
    // The username in bold, as the web's <strong>.
    use slint::Model as _;
    let user = s(a, "username").into_owned();
    let lead = format!("You sign in as {user}");
    let rows: Vec<crate::KRow> = k
        .rows
        .iter()
        .map(|mut r| {
            let text = r.cells.row_data(0).map(|c| c.text.to_string()).unwrap_or_default();
            if r.kind == 6 && !user.is_empty() && text.starts_with(&lead) {
                let mut c = t("You sign in as ");
                c.sub = user.as_str().into();
                c.sub2 = text[lead.len()..].into();
                r.cells = super::model(vec![c]);
            }
            r
        })
        .collect();
    k.rows = super::model(rows);
    draft::push_across(&mut k, buttons(&["Save Name"]));
    k
}

fn email_card(a: &Value) -> crate::KSec {
    let mut k = form_panel("acc-email", "Email", &email_fields(a), &profile_draft(a));
    draft::push_across(&mut k, buttons(&["Save Email"]));
    k
}

fn linked(i: &Value, local: bool) -> crate::KSec {
    let mut rows = vec![crate::kube::tabs::muted(if local { "Local password is available." } else { "This account uses an external identity provider." })];
    for x in list(i, "identities") {
        let mut r = row(vec![t(s(x, "name").into_owned()), lone("Unlink")]);
        r.kind = 27;
        rows.push(r);
    }
    let links: Vec<String> = unlinked(i).iter().map(|p| format!("Link {}", s(p, "name"))).collect();
    if !links.is_empty() {
        let refs: Vec<&str> = links.iter().map(String::as_str).collect();
        rows.push(buttons(&refs));
    }
    let mut k = stacked("acc-linked", "Linked Login Methods", rows);
    if !local {
        let d = draft_of("password", json!({"password": ""}));
        let (prows, _, _) = draft::rows(&[across(field("/password", "Add a local password", Kind::Secret))], &d);
        for r in prows {
            draft::push_across(&mut k, r);
        }
        draft::push_across(&mut k, buttons(&["Set Local Password"]));
    }
    k
}

/// The providers this account has no login from yet, as the web's: only
/// these get a Link button.
fn unlinked(i: &Value) -> Vec<&Value> {
    let ids = list(i, "identities");
    list(i, "providers").iter().filter(|p| !ids.iter().any(|x| s(x, "name") == s(p, "name") && s(x, "kind") == s(p, "kind"))).collect()
}

/// The rows before the local-password field in Linked Login Methods.
fn linked_head(i: &Value) -> usize {
    1 + list(i, "identities").len() + usize::from(!unlinked(i).is_empty())
}

fn key_fields(role: &str) -> Vec<Field> {
    let mut roles = vec![("viewer".to_string(), "Viewer".to_string())];
    if role != "viewer" {
        roles.push(("operator".into(), "Operator".into()));
    }
    if role == "admin" {
        roles.push(("admin".into(), "Administrator".into()));
    }
    vec![
        across(field("/name", "API key name", Kind::Text)),
        across(field("/role", "API key role", Kind::Select(roles))),
        across(field("/days", "API key lifetime (days)", Kind::Number)),
    ]
}

fn api_keys(e: &Value, role: &str) -> crate::KSec {
    let mut rows = vec![crate::kube::tabs::muted(
        "Keys inherit your account restrictions and can be limited to a lower role. They cannot change account-security settings.",
    )];
    for k in list(e, "keys") {
        let mut c = t(s(k, "name").into_owned()).bold();
        let expires = s(k, "expiresAt");
        c.sub = format!("{} · expires {}", s(k, "role"), day(&expires)).into();
        let mut r = row(vec![c, lone("Revoke Key")]);
        r.kind = 27;
        rows.push(r);
    }
    let d = draft_of("key", json!({"name": "", "role": "viewer", "days": 30}));
    let (frows, _, _) = draft::rows(&key_fields(role), &d);
    let mut k = stacked("acc-keys", "API Keys", rows);
    for r in frows {
        draft::push_across(&mut k, r);
    }
    draft::push_across(&mut k, buttons(&["Create API Key"]));
    k
}

fn key_head(e: &Value) -> usize {
    1 + list(e, "keys").len()
}

fn reviews(e: &Value) -> Option<crate::KSec> {
    let r = &e["reviews"];
    let items = list(r, "items");
    let people = list(r, "people");
    if items.is_empty() && people.is_empty() {
        return None;
    }
    let rows: Vec<crate::KRow> = items
        .iter()
        .map(|i| {
            let mut who = t(s(i, "username").into_owned()).bold();
            who.sub =
                format!("{} · {} · due {}", s(i, "review"), super::idreviews::snapshot_words(&i["snapshot"]), crate::infra::ago(&s(i, "dueAt"), super::now()))
                    .into();
            let dec = s(i, "decision").into_owned();
            let mut b = t("");
            b.button = if dec == "retain" { "✓ Retain" } else { "Retain" }.into();
            b.button2 = if dec == "revoke" { "✓ Revoke" } else { "Revoke" }.into();
            b.plain2 = true;
            row(vec![who, b])
        })
        .collect();
    let mut k = table(sec("acc-reviews", 0, "Access Reviews and People You Own"), &[], &[0.66, 0.34], rows);
    k.meta = format!("{} to decide", items.iter().filter(|i| s(i, "decision").is_empty()).count()).into();
    if !people.is_empty() {
        k.footer = format!(
            "You are accountable for {}.",
            people.iter().map(|p| format!("{} ({}, {})", s(p, "username"), s(p, "role"), s(p, "status"))).collect::<Vec<_>>().join(", ")
        )
        .into();
    }
    Some(k)
}

fn open_elevation(e: &Value) -> Option<Value> {
    list(e, "elevations").iter().find(|x| matches!(s(x, "state").as_ref(), "pending" | "approved" | "active")).cloned()
}

fn elevation_fields(role: &str) -> Vec<Field> {
    let mut roles = vec![];
    if role == "viewer" {
        roles.push(("operator".to_string(), "operator".to_string()));
    }
    roles.push(("admin".into(), "admin".into()));
    vec![
        field("/role", "Role", Kind::Select(roles)),
        field("/minutes", "For (minutes)", Kind::Number).hint("5–240."),
        field("/justification", "Why", Kind::Text).hint("Approvers and the audit log see it."),
    ]
}

fn elevation(e: &Value, role: &str) -> Option<crate::KSec> {
    let open = open_elevation(e);
    if role == "admin" && open.is_none() {
        return None;
    }
    let intro = crate::kube::tabs::muted("Ask for a higher role for a limited time. Someone else approves it, and it ends on its own.");
    let mut k = match &open {
        Some(o) => {
            let mut k = sec("acc-elev", 7, "Temporary Access");
            let mut what = t(format!("{} → {}", s(o, "baseRole"), s(o, "role"))).bold();
            what.sub = format!("for {} minutes: {}", n(o, "minutes"), s(o, "justification")).into();
            let mut wr = row(vec![what]);
            wr.kind = 27;
            let st = s(o, "state").into_owned();
            let approvals = list(o, "approvals").len();
            let words = match st.as_str() {
                "pending" => format!("Waiting · {approvals} of {} approvals", n(o, "requiredApprovals")),
                "approved" => "Approved · start it when you need it".into(),
                _ => format!("Active · ends {}", crate::infra::ago(&s(o, "expiresAt"), super::now())),
            };
            let mut sr = row(vec![t(words).tone(if st == "approved" { 1 } else { 2 })]);
            sr.kind = 27;
            let mut labels = vec![];
            if st == "approved" {
                labels.push("Start Now");
            }
            labels.push(if st == "active" { "End Now" } else { "Cancel Request" });
            k.rows = super::model(vec![intro, wr, sr, buttons(&labels)]);
            k
        }
        None => {
            let d = draft_of("elev", json!({"role": if role == "viewer" { "operator" } else { "admin" }, "minutes": 60, "justification": ""}));
            let mut k = form_panel("acc-elev", "Temporary Access", &elevation_fields(role), &d);
            use slint::Model;
            let mut rows: Vec<crate::KRow> = vec![intro];
            rows.extend(k.rows.iter());
            let widths: Vec<f32> = k.widths.iter().map(|w| if w >= 0.0 { w + 1.0 } else { w }).collect();
            let mut w = vec![0.0, -2.0, -1.0];
            w.extend(widths);
            k.rows = super::model(rows);
            k.widths = super::model(w);
            draft::push_across(&mut k, buttons(&["Request"]));
            k
        }
    };
    k.id = "acc-elev".into();
    Some(k)
}

fn sessions(e: &Value) -> crate::KSec {
    let all = list(e, "sessions");
    let mut k = super::identity::sessions_table("acc-sessions", all, true, super::now());
    k.title = "Signed-In Sessions".into();
    k.note = "Browsers signed in to your account. Sign out any you do not recognise, then change your password.".into();
    k
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let i = info(p);
    let e = p.chart.clone().unwrap_or(Value::Null);
    let role = s(&e["me"], "role").into_owned();
    let role = if role.is_empty() {
        if super::is_admin(st) {
            "admin".to_string()
        } else if super::is_operator(st) {
            "operator".into()
        } else {
            "viewer".into()
        }
    } else {
        role
    };
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(ACCOUNT.title.into());
    let mut bands = vec![];
    let mut notice = sec("acc-notice", 11, "");
    notice.note = "Security changes require a sign-in within the last five minutes. If that window expires, sign out and sign in again.".into();
    bands.push(one(notice));
    if i.is_object() {
        // The web's two column stacks, each card at its own height: second
        // factors and logins on the left, name, email and keys on the right.
        let card = |mut k: crate::KSec| {
            k.card = true;
            k
        };
        let left = vec![authenticator(&i), passkeys(&i), recovery(&i), linked(&i, e["local"].as_bool() == Some(true))];
        let mut right = vec![];
        if e["account"].is_object() {
            right.push(name_card(&e["account"]));
            right.push(email_card(&e["account"]));
        }
        right.push(api_keys(&e, &role));
        bands.push(crate::kube::columns(left.into_iter().map(card).collect(), right.into_iter().map(card).collect()));
        // Wide cards span both columns.
        let mut wide: Vec<crate::KSec> = vec![];
        wide.extend(reviews(&e));
        wide.extend(elevation(&e, &role));
        wide.push(sessions(&e));
        for k in wide {
            bands.push(one(card(k)));
        }
    }
    if role == "admin" {
        let mut k = sec("acc-sso", 7, "Single Sign-On and Accounts");
        k.card = true;
        k.rows = super::model(vec![
            crate::kube::tabs::muted("Identity providers, sign-in settings, approvals and everyone's access are managed in Identity & access."),
            buttons(&["Open Identity & Access"]),
        ]);
        bands.push(one(k));
    }
    crate::panels::show(st, "account", ACCOUNT.description, vec![], bands);
}

// ---- Actions ------------------------------------------------------------------------

fn browser(app: &crate::App) {
    app.open_browser("/#settings/account?card=sign-in");
}

/// Sign this session out? (as the web's credential confirm).
fn signout_form(x: &Value) -> Form {
    let mut f = Form::new(
        "acc-signout",
        &format!("Sign Out {}?", super::identity::browser(&s(x, "userAgent"))),
        "DELETE",
        wemanageit::path("/api/me/sessions/{id}", &[("id", &s(x, "id"))]),
        vec![],
    );
    f.intro =
        "This removes this credential from your account. Removing a login method signs out other sessions. Keep a working primary login and a recovery method."
            .into();
    f.submit = "Confirm Removal".into();
    f.danger = true;
    f.done = "Session signed out.".into();
    f
}

fn call(app: &crate::App, method: &'static str, path: String, body: Option<Value>, done: impl FnOnce(&crate::App, Value) + Send + 'static) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call(method, &path, &[], body).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => done(app, v),
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

fn reload(app: &crate::App) {
    app.ops_tab(0);
}

fn save_name(app: &crate::App, a: &Value) {
    let d = draft_of("profile", json!({"displayName": s(a, "displayName")}));
    call(app, "PUT", "/api/me/profile".into(), Some(json!({"displayName": s(&d, "displayName")})), |app, _| {
        app.summary("Name saved; it shows after you reload.");
        reload(app);
    });
}

fn save_email(app: &crate::App, a: &Value) {
    let d = draft_of("profile", json!({"email": s(a, "email"), "current": ""}));
    call(app, "PUT", "/api/me/email".into(), Some(json!({"email": s(&d, "email"), "current": s(&d, "current")})), |app, v| {
        DRAFTS.with(|x| {
            let mut x = x.borrow_mut();
            if x["profile"].is_object() {
                x["profile"]["current"] = json!("");
            }
        });
        app.summary(if s(&v, "email").is_empty() { "Email removed." } else { "Email saved." });
        reload(app);
    });
}

fn set_password(app: &crate::App) {
    let d = draft_of("password", json!({"password": ""}));
    call(app, "POST", "/api/me/password".into(), Some(json!({"current": "", "password": s(&d, "password")})), |app, _| {
        keep("password", Value::Null);
        app.summary("Local password set. Sign in again.");
        reload(app);
    });
}

fn create_key(app: &crate::App) {
    let d = draft_of("key", json!({"name": "", "role": "viewer", "days": 30}));
    let days = d["days"].as_i64().or_else(|| s(&d, "days").trim().parse().ok()).unwrap_or(0);
    call(app, "POST", "/api/me/api-keys".into(), Some(json!({"name": s(&d, "name").trim(), "role": d["role"], "days": days})), |app, v| {
        keep("key", Value::Null);
        app.reveal_secret(
            "Save Your API Key",
            "This key is shown once. Store it securely. Send it as an Authorization: Bearer header; mutations also need X-WMI-Request: 1.",
            s(&v, "key").into_owned(),
        );
        reload(app);
    });
}

fn replace_codes(app: &crate::App) {
    call(app, "POST", "/api/me/recovery".into(), Some(json!({})), |app, v| {
        let codes: Vec<String> = list(&v, "recoveryCodes").iter().filter_map(|c| c.as_str().map(str::to_string)).collect();
        app.reveal_secret(
            "Save Your Recovery Codes",
            "These codes are shown once. Each works for one sign-in. Generating a new set replaces every previous code.",
            codes.join("\n"),
        );
        reload(app);
    });
}

fn request_elevation(app: &crate::App, role: &str) {
    let d = draft_of("elev", json!({"role": if role == "viewer" { "operator" } else { "admin" }, "minutes": 60, "justification": ""}));
    let minutes = d["minutes"].as_i64().or_else(|| s(&d, "minutes").trim().parse().ok()).unwrap_or(0);
    let body = json!({"role": d["role"], "minutes": minutes, "justification": s(&d, "justification").trim()});
    call(app, "POST", "/api/me/elevations".into(), Some(body), |app, v| {
        let mut d = draft_of("elev", Value::Null);
        if d.is_object() {
            d["justification"] = json!("");
            keep("elev", d);
        }
        let k = n(&v, "requiredApprovals");
        app.summary(format!("Requested. It needs {k} approval{}.", if k == 1 { "" } else { "s" }));
        reload(app);
    });
}

pub fn panel_act(app: &std::rc::Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some((i, e)) = data(app) else { return };
    let r = row.max(0) as usize;
    let role = s(&e["me"], "role").into_owned();
    let label = |k: &crate::KSec| -> String {
        use slint::Model;
        k.rows.row_data(r).and_then(|x| x.cells.row_data(item.max(0) as usize)).map(|c| c.text.to_string()).unwrap_or_default()
    };
    match (sid, id) {
        ("acc-totp" | "acc-passkeys", _) => browser(app),
        ("acc-recovery", "cell-button") => {
            if item == 0 {
                replace_codes(app);
            } else {
                browser(app);
            }
        }
        ("acc-profile", "cell-button") => save_name(app, &e["account"]),
        ("acc-email", "cell-button") => save_email(app, &e["account"]),
        ("acc-linked", "cell-button") => {
            if label(&linked(&i, e["local"].as_bool() == Some(true))) == "Set Local Password" {
                set_password(app);
            } else {
                browser(app);
            }
        }
        ("acc-keys", "cell-button") => {
            if label(&api_keys(&e, &role)) == "Create API Key" {
                create_key(app);
            } else {
                browser(app);
            }
        }
        ("acc-reviews", "cell-button" | "cell-button2") => {
            if let Some(it) = list(&e["reviews"], "items").get(r) {
                let path = wemanageit::path("/api/authentication/reviews/{rid}/items/{uid}", &[("rid", &s(it, "reviewId")), ("uid", &s(it, "userId"))]);
                let decision = if id == "cell-button" { "retain" } else { "revoke" };
                app.request("PUT", path, Some(json!({"decision": decision, "note": ""})), "");
            }
        }
        ("acc-elev", "cell-button") => match open_elevation(&e) {
            Some(o) => {
                let base = wemanageit::path("/api/me/elevations/{id}", &[("id", &s(&o, "id"))]);
                let st = s(&o, "state").into_owned();
                if label(&elevation(&e, &role).unwrap_or_default()) == "Start Now" {
                    let words = format!("You are {} for {} minutes.", s(&o, "role"), n(&o, "minutes"));
                    call(app, "POST", format!("{base}/activate"), None, move |app, _| {
                        app.summary(words);
                        reload(app);
                    });
                } else {
                    call(app, "DELETE", base, None, move |app, _| {
                        app.summary(if st == "active" { "Elevation ended." } else { "Request cancelled." });
                        reload(app);
                    });
                }
            }
            None => request_elevation(app, &role),
        },
        ("acc-sessions", "cell-button") => {
            if let Some(x) = list(&e, "sessions").get(r) {
                app.open_form(signout_form(x));
            }
        }
        ("acc-sso", "cell-button") => app.open_hash("Identity & access"),
        _ => {}
    }
}

fn edit_in(app: &crate::App, sid: &str, row: i32, how: Edit) {
    let Some((i, e)) = data(app) else { return };
    let role = s(&e["me"], "role").into_owned();
    let r = row.max(0) as usize;
    let (key, fields, at, start) = match sid {
        "acc-profile" | "acc-email" => {
            let a = &e["account"];
            let start = json!({"displayName": s(a, "displayName"), "email": s(a, "email"), "current": ""});
            ("profile", if sid == "acc-profile" { name_fields(a) } else { email_fields(a) }, r, start)
        }
        "acc-linked" => match r.checked_sub(linked_head(&i)) {
            Some(at) => ("password", vec![across(field("/password", "Add a local password", Kind::Secret))], at, json!({"password": ""})),
            None => return,
        },
        "acc-keys" => match r.checked_sub(key_head(&e)) {
            Some(at) => ("key", key_fields(&role), at, json!({"name": "", "role": "viewer", "days": 30})),
            None => return,
        },
        "acc-elev" if open_elevation(&e).is_none() => match r.checked_sub(1) {
            Some(at) => {
                ("elev", elevation_fields(&role), at, json!({"role": if role == "viewer" { "operator" } else { "admin" }, "minutes": 60, "justification": ""}))
            }
            None => return,
        },
        _ => return,
    };
    let mut d = draft_of(key, start);
    let changed = match how {
        Edit::Text(x) => draft::typed(&fields, &mut d, at, &x),
        Edit::Pick(p) => draft::picked(&fields, &mut d, at, p),
    };
    if changed {
        keep(key, d);
        app.render();
    }
}

enum Edit {
    Text(String),
    Pick(usize),
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    edit_in(app, sid, id.trim_start_matches("row-").parse().unwrap_or(-1), Edit::Pick(i.max(0) as usize));
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    edit_in(app, sid, row, Edit::Text(text.to_string()));
}

// ---- Page ---------------------------------------------------------------------------

pub static ACCOUNT: Spec = Spec {
    slug: "account",
    crumb: "Security & Access › Security & Sign-In",
    title: "Security & Sign-In",
    description: "Protect your account, connect login methods, and manage access for your tools.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/me/security",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Method", 200.0)],
        cells: |_, _| vec![],
        side: |v, _| super::catalog::facts(&s(v, "name"), &[], String::new()),
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "Loading account security…",
        body: None,
        chart: None,
        demo: || {
            json!([{ "totp": true, "passkey": true, "recoveryRemaining": 8,
                   "passkeys": [{"id": "p1", "name": "YubiKey 5C"}, {"id": "p2", "name": "MacBook Touch ID"}],
                   "identities": [{"id": "i1", "name": "Example SSO", "kind": "oidc"}],
                   "providers": [{"id": "p1", "name": "Example SSO", "kind": "oidc"}, {"id": "p2", "name": "Office directory", "kind": "ldap"}]}])
        },
    }],
    web: "/#settings/account?card=sign-in",
    live: "",
    hint:
        "Passkeys, the authenticator app, linking logins and removing a credential or key open in the browser · a new key and new recovery codes are shown once",
};

pub fn demo_extra() -> Value {
    let ago = |mins: i64| super::oncall::stamp(super::now() - mins * 60);
    json!({
        "keys": [{"id": "k1", "name": "Backup automation", "role": "operator", "scopes": [], "lastUsed": ago(60), "expiresAt": "2027-02-11T00:00:00Z"}],
        "sessions": [
            {"id": "s1", "userAgent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Edg/131.0", "current": true, "address": "10.0.0.24", "method": "passkey", "assurance": "phishing-resistant", "createdAt": ago(2880), "lastSeen": ago(1), "expiresAt": ago(-10000)},
            {"id": "s2", "userAgent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) Safari/605.1.15", "address": "10.0.0.31", "method": "password", "assurance": "mfa", "createdAt": ago(8640), "lastSeen": ago(300), "expiresAt": ago(-8640)}
        ],
        "account": {"username": "kim", "displayName": "Kim Lee", "nameManaged": false, "email": "kim@example.com", "role": "admin", "local": true},
        "reviews": {"items": [], "people": []},
        "elevations": [],
        "me": {"username": "kim", "role": "admin"},
        "local": true
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn rows_line_up_with_the_forms() {
        let e = demo_extra();
        let a = &e["account"];
        // Name: a note, the name box, then Save Name; Email: a note, two
        // boxes, then Save Email, each its own card.
        use slint::Model;
        assert_eq!(name_card(a).rows.row_count(), 3);
        // The username bold in the note, as the web's <strong>.
        let note = name_card(a).rows.iter().find(|r| r.kind == 6).and_then(|r| r.cells.row_data(0)).expect("note");
        assert_eq!((note.text.as_str(), note.sub.as_str()), ("You sign in as ", "kim"));
        assert_eq!(email_card(a).rows.row_count(), 4);
        assert_eq!(key_head(&e), 2);
        let i = (ACCOUNT.tabs[0].demo)();
        // Example SSO is linked, so only Office directory gets a Link button.
        let links: Vec<String> = unlinked(&i[0]).iter().map(|p| s(p, "name").into_owned()).collect();
        assert_eq!(links, ["Office directory"]);
        assert_eq!(linked_head(&i[0]), 3);
        // Keys are never in the page's data.
        assert!(!e.to_string().contains("wmi_"));
    }
}
