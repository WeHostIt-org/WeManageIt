//! Share Users (File Sharing), as the web's page: accounts that reach
//! only the shares granted to them, filtered by name, sign-in kind and
//! state, each with how it signs in, its protocol secrets (named, never a
//! value), shares, last use, expiry and state. New Share User and Edit are
//! native, as are Send Invitation, Generate New Password, Suspend and
//! Resume; a password or set-up link Core returns is shown once.

use std::cell::RefCell;
use std::rc::Rc;
use std::sync::Mutex;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use super::shares::protocol;
use crate::forms::{Field as F, Form, Kind as FK, Reveal};
use crate::kube::tabs::{choose, input};
use crate::kube::{sec, t, Cx};
use crate::TableCell;

const KINDS: [(&str, &str); 4] = [("", "All Sign-In Kinds"), ("local", "Local"), ("ldap", "LDAP"), ("sso", "SSO")];
const STATES: [(&str, &str); 4] = [("active", "Active"), ("suspended", "Suspended"), ("expired", "Expired"), ("", "All")];
/// Most SSH keys a new Share User may start with, as the web's.
const MOST_KEYS: usize = 20;

/// The list's sign-in kind and state, read when fetching.
static FILTER: Mutex<(usize, usize)> = Mutex::new((0, 0));

thread_local! {
    static QUERY: RefCell<String> = const { RefCell::new(String::new()) };
}

fn filter() -> (usize, usize) {
    FILTER.lock().map(|f| *f).unwrap_or((0, 0))
}

fn query_string() -> String {
    let (k, st) = filter();
    format!("state={}&source={}&q=", STATES[st.min(3)].0, KINDS[k.min(3)].0)
}

fn enc(x: &str) -> String {
    crate::search::encode(x)
}

// ---- Data ------------------------------------------------------------------------------

/// The Share Users of the chosen kind and state, the sign-in providers and
/// the active shares the new dialog offers.
pub async fn extra(client: &wemanageit::Client) -> Value {
    let get = |p: String| async move { client.call("GET", &p, &[], None).await };
    let (list, error) = match get(format!("/api/share-users?{}", query_string())).await {
        Ok(v) => (v, String::new()),
        Err(e) => (Value::Null, crate::pages::explain(&e)),
    };
    let providers = get("/api/share-users/providers".into()).await.unwrap_or_else(|_| json!([]));
    let shares = get("/api/file-shares?state=active".into()).await.unwrap_or_else(|_| json!([]));
    json!({ "list": list, "error": error, "providers": providers, "shares": shares })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    json!({
        "list": d[format!("/share-users?{}", query_string()).as_str()],
        "error": "",
        "providers": d["/share-users/providers"],
        "shares": d["/file-shares?state=active"],
    })
}

/// `share-users+all` lists every state.
pub fn demo_view(which: &str) {
    if let Ok(mut f) = FILTER.lock() {
        *f = (0, if which == "all" { 3 } else { 0 });
    }
    QUERY.with(|q| q.borrow_mut().clear());
}

fn page(app: &crate::App) -> Option<Value> {
    page_data(app).map(|(_, x)| x)
}

// ---- Words, as the web's model.ts ------------------------------------------------------

fn signs_in_with(u: &Value) -> String {
    let provider = s(u, "provider");
    match &*s(u, "source") {
        "ldap" => format!("LDAP · {}", if provider.is_empty() { "Directory" } else { &provider }),
        "sso" => format!("SSO · {}", if provider.is_empty() { "Provider" } else { &provider }),
        _ if u["hasPassword"].as_bool() != Some(true) => "SSH keys only".into(),
        _ if u["twoFactor"].as_bool() == Some(true) => "Local password · two-factor".into(),
        _ => "Local password".into(),
    }
}

fn protocol_secrets(u: &Value) -> String {
    let mut parts = vec![];
    if u["fileAccessPassword"].as_bool() == Some(true) {
        parts.push("File access password".to_string());
    }
    let keys = u["sshKeys"].as_i64().unwrap_or(0);
    if keys > 0 {
        parts.push(if keys == 1 { "1 SSH key".into() } else { format!("{keys} SSH keys") });
    }
    if !parts.is_empty() {
        return parts.join(", ");
    }
    if s(u, "source") == "ldap" {
        return "Directory password (live)".into();
    }
    if s(u, "source") == "local" && u["hasPassword"].as_bool() == Some(true) && u["twoFactor"].as_bool() != Some(true) {
        return "Account password".into();
    }
    "None".into()
}

/// The web's shareUserState: words and a Status tone.
fn user_state(u: &Value) -> (&'static str, i32) {
    match &*s(u, "state") {
        "active" => ("Active", 1),
        "expired" => ("Suspended (Expired)", 4),
        "pending" => ("Pending", 2),
        _ if s(u, "statusReason") == "Expired" => ("Suspended (Expired)", 4),
        _ => ("Suspended", 4),
    }
}

fn last_used(u: &Value) -> String {
    let at = s(u, "lastUsed");
    if at.is_empty() {
        return "Never".into();
    }
    let day = super::schedules::local(&at, "%-d %b");
    let via = s(u, "lastProtocol");
    if via.is_empty() {
        day
    } else {
        format!("{day} · {}", protocol(&via))
    }
}

fn day(at: &str) -> String {
    if at.is_empty() {
        return "Never".into();
    }
    super::schedules::local(at, "%b %-d, %Y")
}

fn soon(at: &str) -> bool {
    super::secs(at).is_some_and(|t| {
        let now = super::now();
        t > now && t - now < 7 * 86400
    })
}

fn name(u: &Value) -> String {
    let d = s(u, "displayName");
    if d.is_empty() {
        s(u, "username").into_owned()
    } else {
        d.into_owned()
    }
}

// ---- The page --------------------------------------------------------------------------

fn shown(x: &Value) -> Vec<Value> {
    let q = QUERY.with(|q| q.borrow().trim().to_lowercase());
    arr(&x["list"])
        .into_iter()
        .filter(|u| q.is_empty() || [s(u, "username"), s(u, "displayName"), s(u, "email")].iter().any(|w| w.to_lowercase().contains(&q)))
        .collect()
}

/// The row's menu, as the web's: Edit, then what this one allows.
fn menu(u: &Value) -> Vec<(&'static str, &'static str)> {
    let active = s(u, "state") == "active";
    let local = s(u, "source") == "local";
    let mut m = vec![("Edit", "edit")];
    if local && !s(u, "email").is_empty() && active {
        m.push(("Send Invitation", "invite"));
    }
    if local && active {
        m.push(("Generate New Password", "password"));
    }
    m.push(if active { ("Suspend", "suspend") } else { ("Resume", "resume") });
    m
}

fn user_row(u: &Value) -> crate::KRow {
    let mut sub = vec![s(u, "username").into_owned()];
    if s(u, "source") == "ldap" && !s(u, "directoryName").is_empty() {
        sub.push(s(u, "directoryName").into_owned());
    }
    if !s(u, "email").is_empty() {
        sub.push(s(u, "email").into_owned());
    }
    let shares: Vec<String> = arr(&u["shares"]).iter().filter_map(Value::as_str).map(str::to_string).collect();
    let expires = s(u, "expiresAt");
    let exp = if soon(&expires) { t(day(&expires)).tone(2) } else { t(day(&expires)) };
    let (word, tone) = user_state(u);
    let items: Vec<(&str, bool, bool)> = menu(u).iter().map(|(l, _)| (*l, false, false)).collect();
    crate::kube::menu_row(
        vec![
            t(name(u)).link().sub(sub.join(" · ")),
            t(signs_in_with(u)),
            t(protocol_secrets(u)),
            t(if shares.is_empty() { "None".to_string() } else { shares.join(", ") }),
            t(last_used(u)),
            exp,
            t(word).tone(tone),
        ],
        &items,
    )
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{notice, one};
    let (_, x) = data(p);
    st.set_list_crumbs(crate::kube::strings(&["File Sharing".into(), "Share Users".into()]));
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(SHARE_USERS.title.into());
    let mut bands = vec![];
    let error = s(&x, "error");
    if !error.is_empty() {
        bands.push(one(notice(&error, 3)));
    }
    let list = shown(&x);
    let mut k = crate::kube::wide_table(
        sec("su-list", 0, "Share Users"),
        &["Share User", "Signs In With", "Protocol Secrets", "Shares", "Last Used", "Expires", "State"],
        &[545.0, 222.0, 240.0, 150.0, 150.0, 150.0, 190.0],
        list.iter().map(user_row).collect(),
    );
    let (kind, state) = filter();
    let q = QUERY.with(|q| q.borrow().clone());
    k.bar = super::model(vec![
        input("", &q, "Filter by name or email", ""),
        choose("", &KINDS.map(|x| x.1.to_string()), kind, ""),
        choose("", &STATES.map(|x| x.1.to_string()), state, ""),
    ]);
    k.footer = "Expired Share Users are suspended, never removed. Membership of a directory group with access can create Share Users on first sign-in.".into();
    if x["list"].is_array() && list.is_empty() {
        let filtered = !q.is_empty() || kind != 0 || state != 0;
        let mut e = sec("su-empty", 14, if filtered { "No Share User Matches" } else { "No Share Users Yet" });
        e.note =
            "Share Users are people outside your organisation who reach only the shares you grant them, on the File Share page and over file programs.".into();
        bands.push(crate::kube::joined(vec![k, e]));
    } else {
        bands.push(one(k));
    }
    let head = vec![crate::ActionItem { id: "su-new".into(), label: "New Share User".into(), primary: true, needs_row: false, danger: false }];
    crate::panels::show(st, "share-users", SHARE_USERS.description, head, bands);
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "su-new" {
        return false;
    }
    if let Some(x) = page(app) {
        app.open_form(user_form(None, &x));
    }
    true
}

/// Send Invitation, Generate New Password, Suspend and Resume: a password
/// comes back once; an invitation says where it went.
fn act(app: &crate::App, u: &Value, what: &str) {
    let Some(client) = app.client() else { return };
    let path = format!("/api/share-users/{}/{what}", enc(&s(u, "id")));
    let body = (what == "password").then(|| json!({ "generate": true }));
    let who = name(u);
    let email = s(u, "email").into_owned();
    let what = what.to_string();
    app.rt.spawn(async move {
        let r = client.call("POST", &path, &[], body).await;
        crate::on_ui(move |app, _| match r {
            Ok(out) => {
                if let Some(pw) = out["password"].as_str().filter(|p| !p.is_empty()) {
                    app.reveal_secret(&format!("New Password For {who}"), "Shown once. Pass it on securely; WeManageIt keeps only a hash.", pw.to_string());
                } else if what == "invite" {
                    app.summary(format!("Invitation sent: a set-up link valid for 72 hours went to {email}."));
                }
                again(app);
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some(x) = page(app) else { return };
    if sid != "su-list" && id != "su-new" {
        return;
    }
    if id == "su-new" {
        return app.open_form(user_form(None, &x));
    }
    let Some(u) = shown(&x).into_iter().nth(row.max(0) as usize) else { return };
    match id {
        "link" => app.open_form(user_form(Some(&u), &x)),
        "menu" => match menu(&u).get(item.max(0) as usize).map(|m| m.1) {
            Some("edit") => app.open_form(user_form(Some(&u), &x)),
            Some(what) => act(app, &u, what),
            None => {}
        },
        _ => {}
    }
}

pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    let i = i.max(0) as usize;
    let Ok(mut f) = FILTER.lock() else { return };
    match (sid, id) {
        ("su-list", "row-1") => f.0 = i.min(3),
        ("su-list", "row-2") => f.1 = i.min(3),
        _ => return,
    }
    drop(f);
    again(app);
}

pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    if (sid, row) != ("su-list", 0) {
        return;
    }
    QUERY.with(|q| *q.borrow_mut() = text.to_string());
    app.render();
}

// ---- New Share User and Edit -----------------------------------------------------------

fn field<'a>(f: &'a Form, label: &str) -> Option<&'a F> {
    f.fields.iter().find(|x| x.label == label)
}

fn val(f: &Form, label: &str) -> String {
    field(f, label).map(|x| x.value.clone()).unwrap_or_default()
}

fn chosen(f: &Form, label: &str) -> String {
    field(f, label).map(|x| x.choice().to_string()).unwrap_or_default()
}

/// The end of a chosen day, local time, as RFC 3339; null for none.
fn end_of_day(d: &str) -> Value {
    let d = d.trim();
    if d.is_empty() {
        return Value::Null;
    }
    format!("{d}T23:59:59")
        .parse::<jiff::civil::DateTime>()
        .ok()
        .and_then(|x| x.to_zoned(jiff::tz::TimeZone::system()).ok())
        .map(|z| json!(z.timestamp().to_string()))
        .unwrap_or(Value::Null)
}

fn valid_day(t: &str) -> bool {
    t.trim().is_empty() || t.trim().parse::<jiff::civil::Date>().is_ok()
}

fn legend(label: &str) -> F {
    let mut l = F::new("", label, FK::Note);
    l.item = 6;
    l.frame = 1;
    l
}

fn cards(label: &str, options: &[(&str, &str, &str)]) -> F {
    let mut c = F::new("", label, FK::Radio(options.iter().map(|(a, b, _)| (a.to_string(), b.to_string())).collect()));
    c.item = 24;
    c.rows = options.len() as u32;
    c.notes = options.iter().map(|o| o.2.to_string()).collect();
    c.frame = 3;
    c
}

fn callout(group: &'static str, words: &str) -> F {
    let mut c = F::new("", "", FK::Note);
    c.item = 26;
    c.hint = words.into();
    c.table_tones = vec![1];
    c.group = group;
    c
}

fn key_fields(n: usize) -> Vec<F> {
    let mut key = F::new("", &format!("Public Key {n}"), FK::Multi).hint("ed25519, ECDSA, or RSA of 3072 bits or more");
    key.rows = 3;
    key.mono = false;
    key.frame = 2;
    key.group = "keys";
    key.about = "key".into();
    let mut kn = F::text("", &format!("Key Name {n}")).half();
    kn.frame = 2;
    kn.group = "keys";
    let mut ke = F::text("", &format!("Key Expires {n}")).half().placeholder("YYYY-MM-DD").valid(valid_day, "Enter a day such as 2026-12-31.");
    ke.frame = 2;
    ke.group = "keys";
    vec![key, kn, ke]
}

/// The web's keyProblem: "" when the public key reads (or is empty).
fn key_problem(text: &str) -> String {
    let t = text.trim();
    if t.is_empty() {
        return String::new();
    }
    if t.contains("PRIVATE KEY") {
        return "That is a private key: paste the public key (the .pub file).".into();
    }
    let kinds = [
        "ssh-ed25519",
        "ecdsa-sha2-nistp256",
        "ecdsa-sha2-nistp384",
        "ecdsa-sha2-nistp521",
        "ssh-rsa",
        "sk-ssh-ed25519@openssh.com",
        "sk-ecdsa-sha2-nistp256@openssh.com",
    ];
    let mut parts = t.splitn(3, ' ');
    let kind = parts.next().unwrap_or_default();
    let body = parts.next().unwrap_or_default();
    if !kinds.contains(&kind) || body.is_empty() || !body.chars().all(|c| c.is_ascii_alphanumeric() || c == '+' || c == '/' || c == '=') {
        return "Paste one public key, such as the contents of ~/.ssh/id_ed25519.pub.".into();
    }
    String::new()
}

/// The typed keys: (public key, name, expires).
fn keys_of(f: &Form) -> Vec<(String, String, String)> {
    let k: Vec<&F> = f.fields.iter().filter(|x| x.group == "keys").collect();
    k.chunks(3).filter(|c| c.len() == 3).map(|c| (c[0].value.trim().to_string(), c[1].value.clone(), c[2].value.clone())).collect()
}

/// New Share User, or Edit: the web's ShareUserDialog.
fn user_form(u: Option<&Value>, x: &Value) -> Form {
    let g = |k: &str| u.map(|u| s(u, k).into_owned()).unwrap_or_default();
    let mut fields = vec![];
    if u.is_none() {
        let mut l = legend("Signs In With");
        l.frame = 1;
        fields.push(l);
        fields.push(cards(
            "Kind",
            &[
                ("local", "Local Account", "Password and/or SSH keys kept by WeManageIt"),
                ("ldap", "LDAP Directory", "Directory password, checked live on every sign-in"),
                ("sso", "Single Sign-On", "OIDC or SAML on the File Share page; a file access password or key for protocols"),
            ],
        ));
    }
    let mut username = F::text("", "Username").value(&g("username")).half();
    username.disabled = u.is_some();
    username.group = "local";
    fields.push(username);
    let mut display = F::text("", "Display Name").value(&g("displayName")).half();
    display.group = "local";
    fields.push(display);
    let mut email = F::text("", "Email").value(&g("email")).half();
    email.group = "local";
    fields.push(email);
    let expires = g("expiresAt").chars().take(10).collect::<String>();
    let mut exp =
        F::text("", "Expires").value(&expires).half().placeholder("YYYY-MM-DD").hint("Suspended at expiry").valid(valid_day, "Enter a day such as 2026-12-31.");
    exp.group = "local";
    fields.push(exp);
    if u.is_none() {
        let mut l = legend("Password");
        l.group = "new-local";
        fields.push(l);
        let mut pw = cards(
            "Password Mode",
            &[
                ("invite", "Send Invitation", "They choose a password from an emailed link (72 hours)"),
                ("generate", "Set Now", "Generate one to pass on yourself"),
                ("none", "No Password", "SSH keys only"),
            ],
        );
        pw.group = "new-local";
        fields.push(pw);
        let mut l = legend("SSH Keys");
        l.group = "new-local";
        fields.push(l);
        fields.extend(key_fields(1));
        let mut more = F::new("", "", FK::Note);
        more.button = "Add Another Key".into();
        more.frame = 3;
        more.group = "new-local";
        fields.push(more);
    }
    let mut ss =
        F::new("", "Self-Service", FK::Check).hint("They may change their password, add or revoke keys and set a file access password on the File Share page");
    ss.on = u.map(|u| u["selfService"].as_bool() == Some(true)).unwrap_or(true);
    ss.group = "local";
    fields.push(ss);
    if u.is_none() {
        let providers = arr(&x["providers"]);
        let dirs: Vec<(String, String)> =
            providers.iter().filter(|p| matches!(&*s(p, "kind"), "ldap" | "ad")).map(|p| (s(p, "id").into_owned(), s(p, "name").into_owned())).collect();
        let ssos: Vec<(String, String)> =
            providers.iter().filter(|p| !matches!(&*s(p, "kind"), "ldap" | "ad")).map(|p| (s(p, "id").into_owned(), s(p, "name").into_owned())).collect();
        let or = |l: Vec<(String, String)>, none: &str| if l.is_empty() { vec![(String::new(), none.to_string())] } else { l };
        let mut dir = F::new("", "Directory", FK::Select(or(dirs, "No LDAP or AD providers"))).half();
        dir.group = "ldap";
        fields.push(dir);
        let mut account = F::text("", "Directory Account").half();
        account.group = "ldap";
        fields.push(account);
        let mut lexp = F::text("", "Expires ").half().placeholder("YYYY-MM-DD").hint("Suspended at expiry").valid(valid_day, "Enter a day such as 2026-12-31.");
        lexp.group = "ldap";
        lexp.ends_row = true;
        fields.push(lexp);
        fields.push(callout(
            "ldap",
            "Protocols check the directory password live (a bind as the user). A disabled directory account cannot sign in at its next attempt. SMB cannot check directory passwords: SMB needs a file access password.",
        ));
        let mut prov = F::new("", "Provider", FK::Select(or(ssos, "No single sign-on providers"))).half();
        prov.group = "sso";
        fields.push(prov);
        let mut semail = F::text("", "Email ").half().hint("Linked at their first sign-in with this provider");
        semail.group = "sso";
        fields.push(semail);
        let mut sexp =
            F::text("", "Expires  ").half().placeholder("YYYY-MM-DD").hint("Suspended at expiry").valid(valid_day, "Enter a day such as 2026-12-31.");
        sexp.group = "sso";
        sexp.ends_row = true;
        fields.push(sexp);
        fields.push(callout(
            "sso",
            "They sign in to the File Share page with SSO. For SFTP, WebDAV or FTPS they create a file access password or add an SSH key on My Access, after a fresh SSO sign-in.",
        ));
        fields.push(legend("Initial Access"));
        let mut shares = vec![(String::new(), "None yet".to_string())];
        shares.extend(arr(&x["shares"]).iter().map(|v| (s(v, "id").into_owned(), s(v, "name").into_owned())));
        let mut share = F::new("", "Share", FK::Select(shares));
        share.frame = 2;
        share.half = true;
        fields.push(share);
        let mut level = F::new(
            "",
            "Level",
            FK::Select(vec![("upload".into(), "Upload Only".into()), ("read".into(), "Read".into()), ("write".into(), "Read And Write".into())]),
        );
        level.frame = 2;
        level.half = true;
        fields.push(level);
        let mut addr = F::text("", "Allowed Addresses").half();
        addr.frame = 3;
        addr.ends_row = true;
        fields.push(addr);
    }
    let (method, path) = match u {
        Some(u) => ("PUT", format!("/api/share-users/{}", enc(&s(u, "id")))),
        None => ("POST", "/api/share-users".to_string()),
    };
    let mut f = Form::new("su-user", if u.is_some() { "Edit Share User" } else { "New Share User" }, method, path, fields);
    f.wide = true;
    f.submit = if u.is_some() { "Save Changes" } else { "Create Share User" }.into();
    f.aside = "They cannot open the main WeManageIt app and have no role in it.".into();
    f.record = u.cloned().unwrap_or(Value::Null);
    f.adjust = adjust;
    f.ready = |f| problem(f).is_empty();
    f.press = press;
    f.shape = shape;
    f.reveal =
        Some(Reveal { pointer: "/password", title: "Password For The New Share User", note: "Shown once. Pass it on securely; WeManageIt keeps only a hash." });
    f.reveals = vec![
        Reveal { pointer: "/link", title: "Invitation Created", note: "Shown once. Pass it on securely; WeManageIt keeps only a hash." },
        Reveal { pointer: "/warning", title: "Share User Created", note: "" },
    ];
    f.saved = Some(again);
    adjust(&mut f);
    f
}

fn kind_of(f: &Form) -> String {
    if f.record.is_null() {
        chosen(f, "Kind")
    } else {
        s(&f.record, "source").into_owned()
    }
}

fn adjust(f: &mut Form) {
    let editing = !f.record.is_null();
    let kind = kind_of(f);
    let local = kind == "local" || editing;
    let share = chosen(f, "Share");
    let problems: Vec<String> = f.fields.iter().filter(|x| x.about == "key").map(|x| key_problem(&x.value)).collect();
    let mut k = 0;
    for x in f.fields.iter_mut() {
        match x.group {
            "local" => x.hidden = !local,
            "new-local" | "keys" => x.hidden = editing || kind != "local",
            "ldap" => x.hidden = editing || kind != "ldap",
            "sso" => x.hidden = editing || kind != "sso",
            _ => {}
        }
        if x.about == "key" {
            let p = problems.get(k).cloned().unwrap_or_default();
            x.hint = if p.is_empty() { "ed25519, ECDSA, or RSA of 3072 bits or more".into() } else { p };
            k += 1;
        }
        if matches!(x.label.as_str(), "Level" | "Allowed Addresses") {
            x.disabled = share.is_empty();
        }
        if x.button == "Add Another Key" {
            x.button_off = if problems.len() >= MOST_KEYS { 1 } else { 0 };
        }
    }
}

fn press(f: &mut Form, i: usize, _which: usize) {
    if f.fields.get(i).map(|x| x.button.as_str()) != Some("Add Another Key") {
        return;
    }
    let n = f.fields.iter().filter(|x| x.about == "key").count();
    if n >= MOST_KEYS {
        return;
    }
    for (k, x) in key_fields(n + 1).into_iter().enumerate() {
        f.fields.insert(i + k, x);
    }
    adjust(f);
}

fn problem(f: &Form) -> String {
    if !f.record.is_null() {
        return String::new();
    }
    let kind = kind_of(f);
    let bad = super::shares::address_problem(&val(f, "Allowed Addresses"));
    if !bad.is_empty() {
        return bad;
    }
    let keys: Vec<_> = keys_of(f).into_iter().filter(|k| !k.0.is_empty()).collect();
    for k in &keys {
        let p = key_problem(&k.0);
        if !p.is_empty() {
            return p;
        }
    }
    let mode = chosen(f, "Password Mode");
    if kind == "local" {
        if val(f, "Username").trim().len() < 3 {
            return "Enter a username of at least 3 characters.".into();
        }
        if mode == "none" && keys.is_empty() {
            return "Without a password, add at least one SSH key.".into();
        }
        if mode == "invite" && val(f, "Email").trim().is_empty() {
            return "Add an email address to send the invitation to.".into();
        }
    }
    if kind == "ldap" && val(f, "Directory Account").trim().is_empty() {
        return "Enter the directory account.".into();
    }
    String::new()
}

fn shape(f: &Form, body: &mut Value) {
    if !f.record.is_null() {
        *body = json!({
            "displayName": val(f, "Display Name"),
            "email": val(f, "Email"),
            "expiresAt": end_of_day(&val(f, "Expires")),
            "selfService": field(f, "Self-Service").is_some_and(|x| x.on),
            "note": f.record["note"],
        });
        return;
    }
    let kind = kind_of(f);
    let (email, expires, provider) = match kind.as_str() {
        "ldap" => (String::new(), val(f, "Expires "), chosen(f, "Directory")),
        "sso" => (val(f, "Email "), val(f, "Expires  "), chosen(f, "Provider")),
        _ => (val(f, "Email"), val(f, "Expires"), String::new()),
    };
    let account = val(f, "Directory Account").trim().to_string();
    let keys: Vec<Value> = keys_of(f)
        .into_iter()
        .filter(|k| !k.0.is_empty())
        .map(|(key, name, exp)| json!({ "publicKey": key, "name": name, "expiresAt": end_of_day(&exp) }))
        .collect();
    let share = chosen(f, "Share");
    let grants = if share.is_empty() {
        json!([])
    } else {
        let cidrs: Vec<String> =
            val(f, "Allowed Addresses").split(|c: char| c == ',' || c.is_whitespace()).filter(|x| !x.is_empty()).map(str::to_string).collect();
        json!([{ "shareId": share, "level": chosen(f, "Level"), "allowCidrs": cidrs }])
    };
    *body = json!({
        "source": kind,
        "username": if kind == "ldap" { account.clone() } else { val(f, "Username").trim().to_string() },
        "displayName": val(f, "Display Name"),
        "email": email,
        "expiresAt": end_of_day(&expires),
        "passwordMode": if kind == "local" { chosen(f, "Password Mode") } else { "none".into() },
        "sshKeys": if kind == "local" { json!(keys) } else { json!([]) },
        "selfService": field(f, "Self-Service").is_some_and(|x| x.on),
        "providerId": if kind == "local" { String::new() } else { provider },
        "directoryUsername": if kind == "ldap" { account } else { String::new() },
        "grants": grants,
    });
}

pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    let new = |kind: &str| {
        let mut f = user_form(None, &x);
        if let Some(k) = f.fields.iter_mut().find(|x| x.label == "Kind") {
            k.choose(kind);
        }
        adjust(&mut f);
        f
    };
    let edit = |who: &str| {
        let d = demo_data();
        arr(&d["/share-users?state=&source=&q="]).into_iter().find(|u| s(u, "username") == who).map(|u| user_form(Some(&u), &x))
    };
    match id {
        "new" => Some(new("local")),
        "new-ldap" => Some(new("ldap")),
        "new-sso" => Some(new("sso")),
        "edit" | "edit-local" => edit("mara"),
        "edit-ldap" => edit("jweber"),
        "edit-sso" => edit("priya"),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static SHARE_USERS: Spec = Spec {
    slug: "share-users",
    crumb: "File Sharing › Share Users",
    title: "Share Users",
    description: "Accounts that reach only the shares granted to them. They also appear in Identity & Access → Users with the Share User tag.",
    tab_names: &[],
    // The tab's list goes unused: the page reads its own (extra).
    tabs: &[Tab {
        path: "/api/share-users",
        query: &[("state", "active")],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Share User", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No Share Users.",
        body: None,
        chart: None,
        demo: || json!([[]]),
    }],
    web: "/#Share%20Users",
    live: "api:/share-users",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn words_as_the_web() {
        let u = json!({"source": "local", "hasPassword": true, "twoFactor": true, "sshKeys": 0, "fileAccessPassword": false, "state": "active"});
        assert_eq!(signs_in_with(&u), "Local password · two-factor");
        assert_eq!(protocol_secrets(&u), "None");
        let l = json!({"source": "ldap", "provider": "Home Directory", "sshKeys": 1});
        assert_eq!(signs_in_with(&l), "LDAP · Home Directory");
        assert_eq!(protocol_secrets(&l), "1 SSH key");
        assert_eq!(user_state(&json!({"state": "suspended", "statusReason": "Expired"})).0, "Suspended (Expired)");
        assert_eq!(key_problem("-----BEGIN OPENSSH PRIVATE KEY-----"), "That is a private key: paste the public key (the .pub file).");
        assert_eq!(key_problem("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIA kim@nas"), "");
        assert_eq!(menu(&json!({"state": "active", "source": "local", "email": "a@b"})).len(), 4);
    }
}
