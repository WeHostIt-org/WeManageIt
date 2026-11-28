//! Identity & Access › Service Accounts, as the web's: the accounts (New
//! Service Account, Edit, Keys with New Key and Rotate, each key shown
//! once) and the trusted token issuers (Trust an Issuer, Edit with its
//! rules, Test a Token). Revoking a key and removing an issuer stay in the
//! browser.

use serde_json::{json, Value};

use super::catalog::{list, n, s};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{act, one, row, sec, t, table, Cx};

pub async fn extra(client: &wemanageit::Client, out: &mut Value) {
    let get = |p: &'static str| async move { client.call("GET", p, &[], None).await.unwrap_or(Value::Null) };
    out["services"] = get("/api/iam/service-accounts").await;
    out["issuers"] = get("/api/iam/jwt-issuers").await;
}

fn when(x: &str) -> String {
    if x.is_empty() {
        "never".into()
    } else {
        crate::rows::local_time(x, wmi_desktop_platform::utc_offset_minutes() as i64)
    }
}

fn day(x: &str) -> String {
    crate::imageupdates::local(x, wmi_desktop_platform::utc_offset_minutes() as i64).0
}

/// People who can own an account (not other service accounts).
fn owners(users: &[Value]) -> Vec<Value> {
    users.iter().filter(|u| matches!(s(u, "kind").as_ref(), "" | "person")).cloned().collect()
}

const BOT: &str = "M12 8V4H8 M4 8h16v12H4z M2 14h2 M20 14h2 M15 13v2 M9 13v2";
const KEY: &str = "M2.586 17.414A2 2 0 0 0 2 18.828V21a1 1 0 0 0 1 1h3a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h1a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h.172a2 2 0 0 0 1.414-.586l.814-.814a6.5 6.5 0 1 0-4-4z M16.5 7.5a.5.5 0 1 0 0-1a.5.5 0 1 0 0 1z";
pub(crate) const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2";
const SHIELD: &str = "M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z M9 12l2 2l4-4";

pub fn bands(extra: &Value) -> Vec<crate::KBand> {
    let accounts = list(extra, "services");
    let rows = accounts
        .iter()
        .map(|a| {
            let mut name = t(s(a, "name").into_owned()).bold();
            name.sub = s(a, "purpose").into_owned().into();
            name.lead = BOT.into();
            let mut state = t(s(a, "status").into_owned()).tone(if s(a, "status") == "active" { 1 } else { 2 });
            if !s(a, "expiresAt").is_empty() {
                state.sub = format!("until {}", day(&s(a, "expiresAt"))).into();
            }
            let mut b = t("");
            b.button = format!("Keys ({})", n(a, "keys")).into();
            b.lead = KEY.into();
            b.button2 = "Edit".into();
            b.plain2 = true;
            row(vec![name, t(s(a, "role").into_owned()), t(s(a, "owner").into_owned()), state, t(when(&s(a, "lastUsed"))), b])
        })
        .collect();
    let mut k =
        table(sec("ids-accounts", 0, "Service Accounts"), &["ACCOUNT", "ROLE", "OWNER", "STATE", "LAST USED", ""], &[0.28, 0.1, 0.12, 0.14, 0.16, 0.2], rows);
    k.meta = "Automation identities: they never sign in, and act only through keys and trusted tokens.".into();
    k.actions = super::model(vec![crate::kube::plus(act("ids-account-new", "New Service Account", false))]);
    let issuers = list(extra, "issuers");
    let rows = issuers
        .iter()
        .map(|i| {
            let mut name = t(s(i, "name").into_owned()).bold();
            name.sub = format!("{} · {}\naudience {}", s(i, "kind"), s(i, "issuer"), s(i, "audience")).into();
            let rules: Vec<String> = list(i, "rules")
                .iter()
                .map(|r| {
                    let what =
                        [s(r, "repository"), s(r, "subject")].into_iter().find(|x| !x.is_empty()).map(|x| x.into_owned()).unwrap_or_else(|| "claims".into());
                    let most = if s(r, "role").is_empty() { String::new() } else { format!(" (at most {})", s(r, "role")) };
                    format!("{what} → {}{most}", s(r, "serviceAccount"))
                })
                .collect();
            let state = if i["enabled"].as_bool() != Some(true) {
                t("off").tone(4)
            } else if !s(i, "lastError").is_empty() {
                t(s(i, "lastError").into_owned()).tone(2)
            } else {
                t(format!("used {}", when(&s(i, "lastUsed")))).tone(1)
            };
            let mut b = t("");
            b.button = "Test a Token".into();
            b.lead = SHIELD.into();
            b.button2 = "Edit".into();
            b.plain2 = true;
            let mut remove = t("");
            remove.icons = super::model(vec![crate::KIcon { d: TRASH.into(), label: format!("Remove {}", s(i, "name")).into(), off: false }]);
            row(vec![name, t(rules.join("\n")), state, b, remove])
        })
        .collect();
    let mut i = table(sec("ids-issuers", 0, "Trusted Token Issuers"), &["ISSUER", "RULES", "STATE", "", ""], &[0.3, 0.22, 0.2, 0.22, 0.06], rows);
    i.meta = "Signed JWTs from these issuers act as service accounts; CI pipelines exchange their tokens for short-lived keys.".into();
    let mut trust = crate::kube::plus(act("ids-issuer-new", "Trust an Issuer", false));
    trust.off = accounts.is_empty();
    i.actions = super::model(vec![trust]);
    if accounts.is_empty() {
        i.note = "Create a service account first.".into();
    }
    vec![one(k), one(i)]
}

// ---- Service account dialog ---------------------------------------------------------

pub fn account_form(a: Option<&Value>, users: &[Value]) -> Form {
    let a = a.cloned().unwrap_or(Value::Null);
    let id = s(&a, "id").into_owned();
    let people = owners(users);
    let mut fields = vec![];
    if id.is_empty() {
        fields.push(F::text("name", "Name").required().hint("3–64 characters without spaces"));
    }
    fields.push(F::text("purpose", "Purpose").value(&s(&a, "purpose")).required().hint("What it is for, for its owner and reviewers"));
    let mut role = F::new("role", "Role", FK::Select(["viewer", "operator", "admin"].iter().map(|r| (r.to_string(), r.to_string())).collect()));
    let current = if id.is_empty() { "viewer".to_string() } else { s(&a, "role").into_owned() };
    role.choose(&current);
    fields.push(role);
    let mut owner =
        F::new("ownerId", "Accountable owner", FK::Select(people.iter().map(|p| (s(p, "id").into_owned(), s(p, "username").into_owned())).collect()));
    owner.choose(&s(&a, "ownerId"));
    fields.push(owner);
    let expires = s(&a, "expiresAt");
    fields.push(F::text("expiresAt", "Expires (optional)").value(expires.get(..10).unwrap_or("")).placeholder("yyyy-mm-dd"));
    if !id.is_empty() {
        let mut sus = F::new("suspended", "Suspended: its keys and tokens stop working until it is reactivated", FK::Check);
        sus.on = s(&a, "status") == "suspended";
        fields.push(sus);
    }
    let (method, path) = if id.is_empty() {
        ("POST", "/api/iam/service-accounts".to_string())
    } else {
        ("PUT", wemanageit::path("/api/iam/service-accounts/{id}", &[("id", &id)]))
    };
    let mut f =
        Form::new("ids-account", &if id.is_empty() { "New Service Account".to_string() } else { format!("Edit {}", s(&a, "name")) }, method, path, fields);
    f.editing = false;
    f.submit = "Save".into();
    f.done = "Service account saved.".into();
    f.base = json!({"name": a["name"], "status": if id.is_empty() { "active".into() } else { s(&a, "status").into_owned() }});
    f.shape = |_, body: &mut Value| {
        let day = body["expiresAt"].as_str().unwrap_or("").trim().to_string();
        body["expiresAt"] = if day.is_empty() { Value::Null } else { json!(format!("{day}T00:00:00Z")) };
        if let Some(on) = body.get("suspended").and_then(Value::as_bool) {
            body["status"] = json!(if on { "suspended" } else { "active" });
        }
        if let Some(o) = body.as_object_mut() {
            o.remove("suspended");
        }
    };
    f
}

// ---- Keys dialog --------------------------------------------------------------------

fn keys_path(id: &str) -> String {
    format!("{}/keys", wemanageit::path("/api/iam/service-accounts/{id}", &[("id", id)]))
}

/// Keys of an account, as the web's dialog: New Key (name and days), the
/// overlap when rotating, then the keys with Rotate. The key made is shown
/// once in the app's secret dialog.
pub fn keys_form(a: &Value, keys: &[Value]) -> Form {
    let now = super::now();
    let name = F::text("name", "Key name").value("deploy").required().half();
    let days = F::new("days", "Days", FK::Number).value("90").half();
    let overlap = F::new("overlap", "Overlap when rotating (hours)", FK::Number).value("24").hint("The old key keeps working this long, at most a week");
    let mut table = F::new("", "", FK::Note);
    table.table_head = vec!["Key".into(), "Expires".into(), "Last Used".into(), "From".into()];
    table.table = keys
        .iter()
        .map(|k| {
            vec![
                format!("{} ({})", s(k, "name"), s(k, "role")),
                when(&s(k, "expiresAt")),
                when(&s(k, "lastUsed")),
                if s(k, "source").is_empty() { s(k, "createdBy").into_owned() } else { "Token exchange".into() },
            ]
        })
        .collect();
    table.table_button = "Rotate".into();
    // Exchanged keys and expired ones have no Rotate.
    table.table_marks = keys.iter().map(|k| if s(k, "source").is_empty() && super::secs(&s(k, "expiresAt")).unwrap_or(0) > now { 0 } else { 2 }).collect();
    let mut f = Form::new("ids-keys", &format!("Keys of {}", s(a, "name")), "POST", keys_path(&s(a, "id")), vec![name, days, overlap, table]);
    f.wide = true;
    f.cancel = "Close".into();
    f.submit = "New Key".into();
    f.lead = "M5 12h14 M12 5v14";
    f.stay = true;
    f.done = "Key made. Copy it now; it is not shown again.".into();
    f.reveal = Some(crate::forms::Reveal { pointer: "/key", title: "Copy This Key Now", note: "It is not shown again." });
    f.data = json!({"account": a, "keys": keys});
    f.buttons = vec![("ids-key-delete", "Revoke a Key".into())];
    f.shape = |_, body: &mut Value| {
        body["days"] = json!(body["days"].as_str().and_then(|d| d.trim().parse::<i64>().ok()).unwrap_or(90));
        if let Some(o) = body.as_object_mut() {
            o.remove("overlap");
        }
    };
    f.saved = Some(|app| {
        let a = app.form.borrow().as_ref().map(|f| f.data["account"].clone()).unwrap_or_default();
        open_keys(app, a);
    });
    f.act = Some(|app, field, which| {
        // A row's Rotate: 100 + the row.
        if which < 100 {
            return;
        }
        let (a, key, hours) = {
            let slot = app.form.borrow();
            let Some(f) = slot.as_ref() else { return };
            let key = f.data["keys"].get(which - 100).cloned().unwrap_or_default();
            let hours = f.fields.iter().find(|x| x.key == "overlap").and_then(|x| x.value.trim().parse::<i64>().ok()).unwrap_or(24);
            let _ = field;
            (f.data["account"].clone(), key, hours)
        };
        let path = format!("{}/{}/rotate", keys_path(&s(&a, "id")), crate::search::encode(&s(&key, "id")));
        let Some(client) = app.client() else { return };
        app.summary("Working…");
        app.rt.spawn(async move {
            let r = client.call("POST", &path, &[], Some(json!({"overlapHours": hours}))).await;
            crate::on_ui(move |app, _| match r {
                Ok(v) => {
                    if let Some(secret) = v["key"].as_str() {
                        app.reveal_secret("Copy This Key Now", "It is not shown again.", secret.to_string());
                    }
                    app.summary("Key rotated.");
                    open_keys(app, a);
                }
                Err(e) => app.summary(crate::pages::explain(&e)),
            });
        });
    });
    f
}

pub fn open_keys(app: &crate::App, a: Value) {
    let Some(client) = app.client() else { return };
    let path = keys_path(&s(&a, "id"));
    app.rt.spawn(async move {
        let r = client.call("GET", &path, &[], None).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => app.open_form(keys_form(&a, v.as_array().map(Vec::as_slice).unwrap_or(&[]))),
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

// ---- Issuer dialog ------------------------------------------------------------------

/// Fields a rule takes: its Rule N heading, acts as, at most, repository, refs, environments,
/// subject, pull requests, protected refs, then Remove Rule.
const PER_RULE: usize = 10;

fn split(x: &str) -> Vec<String> {
    x.split([',', '\n']).map(str::trim).filter(|x| !x.is_empty()).map(String::from).collect()
}

fn rule_fields(r: &Value, accounts: &[Value], n: usize) -> Vec<F> {
    let mut acts =
        F::new("", "Acts as", FK::Select(accounts.iter().map(|a| (s(a, "id").into_owned(), format!("{} ({})", s(a, "name"), s(a, "role")))).collect()));
    acts.choose(&s(r, "serviceAccountId"));
    acts.half = true;
    acts.frame = 2;
    let mut head = F::new("", &format!("Rule {}", n + 1), FK::Note);
    head.frame = 1;
    let mut most = F::new(
        "",
        "At most (optional)",
        FK::Select(vec![(String::new(), "The account's role".into()), ("viewer".into(), "viewer".into()), ("operator".into(), "operator".into())]),
    );
    most.choose(&s(r, "role"));
    most.half = true;
    most.frame = 2;
    let join = |k: &str| list(r, k).iter().filter_map(Value::as_str).collect::<Vec<_>>().join(", ");
    let mut repo = F::text("", "Repository (owner/name)").value(&s(r, "repository")).half();
    repo.frame = 2;
    let mut refs = F::text("", "Refs (optional)").value(&join("refs")).hint("Such as refs/heads/main, refs/tags/v*").half();
    refs.frame = 2;
    let mut envs = F::text("", "Environments (optional)").value(&join("environments")).half();
    envs.frame = 2;
    let mut subject = F::text("", "Subject").value(&s(r, "subject")).hint("Exact, or a prefix ending in *").half();
    subject.frame = 2;
    let mut prs = F::new("", "Admit pull-request and merge-request pipelines (they may run code from forks)", FK::Check);
    prs.on = r["allowPullRequests"].as_bool() == Some(true);
    prs.frame = 2;
    let mut protected = F::new("", "Only protected branches and tags", FK::Check);
    protected.on = r["requireProtectedRef"].as_bool() == Some(true);
    protected.frame = 2;
    let mut remove = F::new("", "", FK::Note);
    remove.button = "Remove Rule".into();
    remove.frame = 3;
    vec![head, acts, most, repo, refs, envs, subject, prs, protected, remove]
}

fn pick(x: &F) -> String {
    match &x.kind {
        FK::Select(o) => o.get(x.chosen).map(|v| v.0.clone()).unwrap_or_default(),
        _ => x.value.trim().to_string(),
    }
}

fn rules_start(f: &Form) -> usize {
    f.fields
        .iter()
        .position(|x| x.kind == FK::Note && x.label.starts_with("Rule "))
        .unwrap_or_else(|| f.fields.iter().position(|x| x.button == "Add a Rule").unwrap_or(0))
}

fn rules_of(f: &Form) -> Vec<Value> {
    let start = rules_start(f);
    let end = f.fields.iter().position(|x| x.button == "Add a Rule").unwrap_or(start);
    f.fields[start..end]
        .chunks(PER_RULE)
        .filter(|c| c.len() == PER_RULE)
        .map(|c| {
            json!({
                "serviceAccountId": pick(&c[1]), "role": pick(&c[2]), "repository": pick(&c[3]),
                "refs": split(&c[4].value), "environments": split(&c[5].value), "subject": pick(&c[6]),
                "allowPullRequests": c[7].on, "requireProtectedRef": c[8].on, "conditions": [],
            })
        })
        .collect()
}

fn blank_rule(accounts: &[Value]) -> Value {
    json!({"serviceAccountId": accounts.first().map(|a| s(a, "id").into_owned()).unwrap_or_default(), "subject": "", "role": "", "repository": "", "refs": [], "environments": [], "allowPullRequests": false, "requireProtectedRef": false})
}

/// Trust a Token Issuer and Edit, as the web's dialog: the issuer, then a
/// framed group per rule (what a CI kind asks, or a subject), Add a Rule,
/// and Trusted.
pub fn issuer_form(i: Option<&Value>, accounts: &[Value]) -> Form {
    let i = i.cloned().unwrap_or_else(|| {
        json!({"id": "", "name": "", "kind": "github", "issuer": "", "audience": "", "jwksUrl": "", "keys": "", "algorithms": ["RS256", "ES256"],
            "maxMinutes": 60, "exchangeMinutes": 15, "rules": [blank_rule(accounts)], "enabled": true, "version": 0})
    });
    let id = s(&i, "id").into_owned();
    let mut kind = F::new(
        "kind",
        "Kind",
        FK::Select(vec![("github".into(), "GitHub Actions".into()), ("gitlab".into(), "GitLab CI".into()), ("generic".into(), "Other signed JWTs".into())]),
    );
    kind.choose(&s(&i, "kind"));
    kind.half = true;
    let mut fields = vec![
        F::text("name", "Name").value(&s(&i, "name")).required().half(),
        kind,
        F::text("issuer", "Issuer").value(&s(&i, "issuer")).half(),
        F::text("audience", "Audience").value(&s(&i, "audience")).required().hint("A value only these tokens carry, never a sign-in client ID").half(),
        F::text("jwksUrl", "Key set URL (optional)").value(&s(&i, "jwksUrl")).hint("Empty uses the issuer's OpenID discovery").half(),
        F::new("maxMinutes", "Longest token life (minutes)", FK::Number).value(&n(&i, "maxMinutes").to_string()).half(),
        F::new("exchangeMinutes", "Exchanged keys last (minutes)", FK::Number).value(&n(&i, "exchangeMinutes").to_string()).half(),
    ];
    for (k, r) in list(&i, "rules").iter().enumerate() {
        fields.extend(rule_fields(r, accounts, k));
    }
    let mut add = F::new("", "", FK::Note);
    add.button = "Add a Rule".into();
    add.lead = "M5 12h14 M12 5v14";
    fields.push(add);
    let mut trusted = F::new("enabled", "Trusted", FK::Check);
    trusted.on = i["enabled"].as_bool() != Some(false);
    fields.push(trusted);
    let (method, path) =
        if id.is_empty() { ("POST", "/api/iam/jwt-issuers".to_string()) } else { ("PUT", wemanageit::path("/api/iam/jwt-issuers/{id}", &[("id", &id)])) };
    let mut f =
        Form::new("ids-issuer", &if id.is_empty() { "Trust a Token Issuer".to_string() } else { format!("Edit {}", s(&i, "name")) }, method, path, fields);
    f.wide = true;
    f.editing = false;
    f.submit = "Save Issuer".into();
    f.done = "Issuer saved.".into();
    f.base = json!({"keys": i["keys"], "algorithms": i["algorithms"], "version": i["version"]});
    f.data = json!({"accounts": accounts});
    f.press = |f, at, _| {
        let accounts: Vec<Value> = f.data["accounts"].as_array().cloned().unwrap_or_default();
        if f.fields[at].button == "Add a Rule" {
            let n = rules_of(f).len();
            for (k, x) in rule_fields(&blank_rule(&accounts), &accounts, n).into_iter().enumerate() {
                f.fields.insert(at + k, x);
            }
        } else if f.fields[at].button == "Remove Rule" && at + 1 >= PER_RULE {
            f.fields.drain(at + 1 - PER_RULE..=at);
        }
    };
    // What a rule asks follows the kind, as the web's; the issuer's hint too.
    f.adjust = |f| {
        let kind = f.fields.iter().find(|x| x.key == "kind").map(pick).unwrap_or_default();
        let ci = kind != "generic";
        if let Some(x) = f.fields.iter_mut().find(|x| x.key == "issuer") {
            x.hint = match kind.as_str() {
                "github" => "Empty for https://token.actions.githubusercontent.com",
                "gitlab" => "Empty for https://gitlab.com",
                _ => "The exact iss value",
            }
            .into();
        }
        let start = rules_start(f);
        let end = f.fields.iter().position(|x| x.button == "Add a Rule").unwrap_or(start);
        let count = (end - start) / PER_RULE;
        for r in 0..count {
            let c = start + r * PER_RULE;
            f.fields[c + 3].label = if kind == "gitlab" { "Project path".into() } else { "Repository (owner/name)".into() };
            for k in [3, 4, 5, 7] {
                f.fields[c + k].hidden = !ci;
            }
            f.fields[c + 6].hidden = ci;
            f.fields[c + 8].hidden = kind != "gitlab";
            f.fields[c].label = format!("Rule {}", r + 1);
            // One rule left keeps it: the web shows Remove Rule only with more.
            f.fields[c + 9].button = if count > 1 { "Remove Rule".into() } else { String::new() };
        }
    };
    f.shape = |f, body: &mut Value| {
        body["rules"] = json!(rules_of(f));
        for k in ["maxMinutes", "exchangeMinutes"] {
            body[k] = json!(body[k].as_str().and_then(|x| x.trim().parse::<i64>().ok()).unwrap_or(0));
        }
    };
    f
}

/// Test a Token: checked, not used.
pub fn tester_form(i: &Value) -> Form {
    let mut token = F::new("token", "Token", FK::Multi).hint("Checked, not used: it can still be exchanged afterwards");
    token.rows = 4;
    let mut f = Form::new(
        "ids-test",
        &format!("Test a Token From {}", s(i, "name")),
        "POST",
        format!("{}/test", wemanageit::path("/api/iam/jwt-issuers/{id}", &[("id", &s(i, "id"))])),
        vec![token],
    );
    f.wide = true;
    f.editing = false;
    f.submit = "Test".into();
    f.stay = true;
    f.ready = |f| f.fields.first().is_some_and(|x| !x.value.trim().is_empty());
    f.answer = Some(|v| {
        if v["ok"].as_bool() == Some(true) {
            Ok(format!(
                "Admitted by rule {} as {} ({}).\n{}",
                n(v, "rule"),
                s(v, "serviceAccount"),
                s(v, "role"),
                serde_json::to_string_pretty(&v["claims"]).unwrap_or_default()
            ))
        } else {
            Err(format!("Refused: {}", s(v, "error")))
        }
    });
    f
}

// ---- Events -------------------------------------------------------------------------

pub fn panel_act(app: &crate::App, extra: &Value, sid: &str, id: &str, row: i32, users: &[Value]) -> bool {
    if !sid.starts_with("ids-") && !id.starts_with("ids-") {
        return false;
    }
    let i = row.max(0) as usize;
    let accounts = list(extra, "services");
    let issuers = list(extra, "issuers");
    match (sid, id) {
        (_, "ids-account-new") => app.open_form(account_form(None, users)),
        ("ids-accounts", "cell-button") => {
            if let Some(a) = accounts.get(i) {
                open_keys(app, a.clone());
            }
        }
        ("ids-accounts", "cell-button2") => {
            if let Some(a) = accounts.get(i) {
                app.open_form(account_form(Some(a), users));
            }
        }
        (_, "ids-issuer-new") => app.open_form(issuer_form(None, accounts)),
        ("ids-issuers", "cell-button") => {
            if let Some(x) = issuers.get(i) {
                app.open_form(tester_form(x));
            }
        }
        ("ids-issuers", "cell-button2") => {
            if let Some(x) = issuers.get(i) {
                app.open_form(issuer_form(Some(x), accounts));
            }
        }
        // Removing an issuer stays in the browser.
        ("ids-issuers", "cell-icon") => app.open_browser("/#Identity%20%26%20access?tab=services"),
        _ => {}
    }
    true
}

// ---- Demo ---------------------------------------------------------------------------

pub fn demo_extra(out: &mut Value) {
    out["services"] = json!([
        {"id": "sa1", "name": "ci-deployer", "purpose": "Deploys Stacks from CI", "role": "operator", "status": "active", "ownerId": "u2", "owner": "kyle", "expiresAt": null, "lastUsed": "2026-11-20T09:00:00Z", "keys": 2},
        {"id": "sa2", "name": "backup-audit", "purpose": "Reads backup reports nightly", "role": "viewer", "status": "suspended", "ownerId": "u1", "owner": "kim", "expiresAt": "2027-03-01T00:00:00Z", "lastUsed": null, "keys": 0}
    ]);
    out["issuers"] = json!([
        {"id": "ji1", "name": "GitHub Actions", "kind": "github", "issuer": "https://token.actions.githubusercontent.com", "audience": "wemanageit", "jwksUrl": "", "keys": "", "algorithms": ["RS256"],
         "maxMinutes": 60, "exchangeMinutes": 15, "enabled": true, "lastUsed": "2026-11-20T09:00:00Z", "lastError": "", "version": 2,
         "rules": [{"serviceAccountId": "sa1", "serviceAccount": "ci-deployer", "subject": "", "conditions": [], "role": "", "repository": "example/infra", "refs": ["refs/heads/main"], "environments": [], "allowPullRequests": false, "requireProtectedRef": false}]}
    ]);
}

pub fn demo_keys() -> Vec<Value> {
    json!([
        {"id": "k1", "name": "deploy", "role": "operator", "expiresAt": "2027-02-01T00:00:00Z", "lastUsed": "2026-11-20T09:00:00Z", "createdBy": "kyle", "source": ""},
        {"id": "k2", "name": "exchanged", "role": "operator", "expiresAt": "2026-11-20T09:15:00Z", "lastUsed": null, "createdBy": "", "source": "ji1"}
    ])
    .as_array()
    .cloned()
    .unwrap_or_default()
}
