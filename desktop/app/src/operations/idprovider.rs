//! An identity provider's page (Identity & Access › Providers › Configure),
//! as the web's: Health & Diagnostics, Connection, Who Can Use WeManageIt,
//! Sign-In Policy, Credentials and Migration; and Add Identity Provider,
//! which chooses the type and connects it. The forms are drawn in the page
//! (draft.rs), as the web's. Removing a rule stays in the browser.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s};
use super::draft::{self, field, note, Field, Kind};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{act, one, row, sec, t, table, two, Cx};

/// How many tabs a provider's page has.
const TAB_COUNT: usize = 6;

/// The provider page's tabs; the third names the app the edition is.
pub fn tabs() -> [String; TAB_COUNT] {
    [
        "Health & Diagnostics".into(),
        "Connection".into(),
        format!("Who Can Use {}", crate::nav::product()),
        "Sign-In Policy".into(),
        "Credentials".into(),
        "Migration".into(),
    ]
}

/// The web's provider types: (key, name, kind, issuer, blurb).
const TEMPLATES: [(&str, &str, &str, &str, &str); 10] = [
    ("oidc", "OpenID Connect", "oidc", "", "Any standard OIDC provider"),
    ("entra", "Microsoft Entra ID", "oidc", "https://login.microsoftonline.com/TENANT-ID/v2.0", "Work and school accounts"),
    ("google", "Google", "google", "https://accounts.google.com", "Google Workspace and accounts"),
    ("keycloak", "Keycloak", "oidc", "https://identity.example.org/realms/workspace", "A Keycloak realm"),
    ("authentik", "Authentik", "oidc", "https://identity.example.org/application/o/wemanageit/", "An Authentik application"),
    ("okta", "Okta", "oidc", "https://TENANT.okta.com/oauth2/default", "An Okta authorization server"),
    ("github", "GitHub", "github", "https://github.com", "GitHub accounts; reports no groups"),
    ("saml", "SAML 2.0", "saml", "", "Shibboleth, ADFS and other SAML identity providers"),
    ("ldap", "LDAP", "ldap", "ldaps://directory.example.org:636", "A directory over LDAPS"),
    ("ad", "Active Directory", "ad", "ldaps://dc.example.org:636", "Domain controllers over LDAPS"),
];

const ICONS: [(&str, &str); 9] = [
    ("", "Default for the type"),
    ("key", "Key"),
    ("building", "Building"),
    ("cloud", "Cloud"),
    ("shield", "Shield"),
    ("users", "People"),
    ("globe", "Globe"),
    ("github", "GitHub"),
    ("google", "Google"),
];

const INSTANCE_ROLES: [(&str, &str); 3] = [("viewer", "Viewer"), ("operator", "Operator"), ("admin", "Administrator")];
const WORKSPACE_ROLES: [&str; 4] = ["viewer", "operator", "developer", "admin"];

#[derive(Clone, Default)]
pub(crate) struct State {
    /// The provider open, by id; "new" adds one.
    pub open: String,
    pub tab: i32,
    /// The type chosen when adding.
    template: String,
    /// The connection as edited (Null: as read). Secrets typed here are
    /// sent once and dropped.
    conn: Value,
    /// The sign-in policy as edited (Null: as read).
    policy: Value,
    /// Check Connection's answer.
    checks: Value,
    /// The renames previewed.
    renames: Value,
    /// Where groups come from, as chosen: {choice, custom}.
    source: Value,
    /// The rule being added: {value, source, access}.
    rule: Value,
    /// Try It: {user, values, result, error}.
    try_it: Value,
    /// Migration: {target, transfer, text, preview}.
    mig: Value,
    /// Stage New Credentials: {secret, ca}.
    stage: Value,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
}

pub(crate) fn state() -> State {
    STATE.with(|x| x.borrow().clone())
}

fn edit(f: impl FnOnce(&mut State)) {
    STATE.with(|x| f(&mut x.borrow_mut()));
}

pub fn reset() {
    STATE.with(|x| *x.borrow_mut() = State::default());
}

pub fn is_open() -> bool {
    !state().open.is_empty()
}

/// Opens a provider (or "new"), on its first tab; "" closes it.
pub fn open(app: &crate::App, id: &str) {
    edit(|x| {
        *x = State { open: id.to_string(), template: "oidc".into(), ..State::default() };
    });
    if let Some(ui) = app.ui.upgrade() {
        slint::ComponentHandle::global::<crate::AppState>(&ui).set_list_tab(0);
    }
    app.ops_tab(0);
}

/// The demo opens a provider (`identity^<id>` or `identity^<id>^<tab>`).
pub fn demo_open(id: &str, tab: i32) {
    edit(|x| {
        x.open = id.to_string();
        x.tab = tab;
        x.template = "oidc".into();
    });
}

fn provider_path(id: &str, tail: &str) -> String {
    format!("{}{tail}", wemanageit::path("/api/authentication/providers/{id}", &[("id", id)]))
}

/// What the provider page reads besides the providers.
pub async fn extra(client: &wemanageit::Client, tab: i32, out: &mut Value) {
    let st = state();
    let get = |p: String| async move { client.call("GET", &p, &[], None).await.unwrap_or(Value::Null) };
    out["settings"] = get("/api/authentication/settings".into()).await;
    if st.open == "new" {
        return;
    }
    // Workspaces are optional context; a standalone app has none.
    if crate::nav::serves_module("workspaces") {
        out["workspaces"] = get("/api/workspaces".into()).await;
    }
    match tab {
        2 => {
            out["hints"] = get(provider_path(&st.open, "/access-hints")).await;
            out["mappings"] = client.call("GET", "/api/authentication/mappings", &[("provider", st.open.as_str())], None).await.unwrap_or(Value::Null);
            out["teams"] = get("/api/iam/groups".into()).await;
            out["users"] = get("/api/authentication/users".into()).await;
        }
        5 => {
            out["users"] = get("/api/authentication/users".into()).await;
            out["migrations"] = get(provider_path(&st.open, "/migrations")).await;
        }
        _ => {}
    }
}

fn provider(extra: &Value) -> Option<Value> {
    let id = state().open;
    list(extra, "providers").iter().find(|p| s(p, "id") == id).cloned()
}

fn reports_claims(kind: &str) -> bool {
    matches!(kind, "oidc" | "google" | "saml")
}

fn is_directory(kind: &str) -> bool {
    kind == "ldap" || kind == "ad"
}

fn ago(at: &str) -> String {
    crate::infra::ago(at, super::now())
}

fn muted_sec(id: &str, title: &str, words: &str) -> crate::KSec {
    let mut k = sec(id, 2, title);
    let mut r = row(vec![t(words)]);
    r.kind = 36;
    k.rows = super::model(vec![r]);
    k
}

/// A settings section from draft fields.
fn form_sec(id: &str, title: &str, fields: &[Field], v: &Value) -> crate::KSec {
    let (rows, widths, _) = draft::rows(fields, v);
    let mut k = sec(id, 7, title);
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 3;
    k
}

fn status_meta(words: &str, cell_tone: i32) -> crate::MetaPart {
    crate::MetaPart {
        text: words.into(),
        tone: match cell_tone {
            1 => 3,
            2 => 1,
            3 => 2,
            4 => 4,
            _ => 5,
        },
    }
}

// ---- Drawing ------------------------------------------------------------------------

pub fn draw(st: &crate::AppState, p: &super::catalog::Page, extra: &Value) {
    let tab = p.tab.clamp(0, TAB_COUNT as i32 - 1);
    edit(|x| x.tab = tab);
    if state().open == "new" {
        return draw_new(st, extra);
    }
    let Some(pr) = provider(extra) else {
        st.set_list_tabs(slint::ModelRc::default());
        st.set_list_tab_counts(slint::ModelRc::default());
        st.set_list_crumbs(crate::kube::strings(&["Security & Access".into(), "Identity & Access".into(), "Provider".into()]));
        st.set_list_title("Provider".into());
        let k = muted_sec("idp-gone", "Provider", if list(extra, "providers").is_empty() { "Loading…" } else { "This provider no longer exists." });
        crate::panels::show(st, "identity", "", vec![], vec![one(k)]);
        return;
    };
    let name = s(&pr, "name").into_owned();
    st.set_list_crumbs(crate::kube::strings(&["Security & Access".into(), "Identity & Access".into(), name.clone()]));
    st.set_list_title(name.into());
    let warnings = list(&pr, "warnings").len();
    let counts: Vec<String> = (0..TAB_COUNT)
        .map(|i| match i {
            0 if warnings > 0 => warnings.to_string(),
            4 if pr["staged"].as_bool() == Some(true) => "Staged".into(),
            _ => String::new(),
        })
        .collect();
    st.set_list_tabs(crate::kube::strings(&tabs()));
    st.set_list_tab_counts(crate::kube::strings(&counts));
    st.set_list_tab(tab);
    let bands = match tab {
        0 => health_tab(&pr),
        1 => connection_tab(Some(&pr), extra),
        2 => access_tab(&pr, extra),
        3 => policy_tab(&pr, extra),
        4 => credentials_tab(&pr),
        _ => migration_tab(&pr, extra),
    };
    crate::panels::show(st, "identity", "", vec![], bands);
    let (words, tone) = super::identity::provider_state(&pr);
    st.set_list_meta(super::model(vec![
        crate::MetaPart { text: super::identity::kind_name(&s(&pr, "kind")).into(), tone: -1 },
        status_meta(words, tone),
        crate::MetaPart { text: format!("· {} · version {}", super::identity::provisioning_words(&pr), n(&pr, "version")).into(), tone: -1 },
    ]));
}

fn draw_new(st: &crate::AppState, extra: &Value) {
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_tab_counts(slint::ModelRc::default());
    st.set_list_crumbs(crate::kube::strings(&["Security & Access".into(), "Identity & Access".into(), "Add Provider".into()]));
    st.set_list_title("Add an Identity Provider".into());
    let bands = connection_tab(None, extra);
    crate::panels::show(st, "identity", "Choose the type, then connect it. Sign-in policy, tests and mappings follow on its page.", vec![], bands);
}

// ---- Health & Diagnostics -----------------------------------------------------------

fn health_tab(p: &Value) -> Vec<crate::KBand> {
    let mut bands = vec![];
    let warnings = list(p, "warnings");
    if !warnings.is_empty() {
        let mut k = sec("idp-attention", 2, "Needs Attention");
        k.meta = warnings.len().to_string().into();
        k.rows = super::model(warnings.iter().map(|w| row(vec![t(w.as_str().unwrap_or("")).tone(2)])).collect());
        bands.push(one(k));
    }
    let h = &p["health"];
    let kind = s(p, "kind").into_owned();
    let mut k = sec("idp-health", 1, "Health");
    let mut facts = vec![
        row(vec![t("Enabled").sub(if p["enabled"].as_bool() == Some(true) { "Yes" } else { "No: only test sign-ins work" })]),
        row(vec![t("Last successful sign-in").sub(if s(h, "lastSuccess").is_empty() { "None recorded".into() } else { ago(&s(h, "lastSuccess")) })]),
        row(vec![t("Last failure").sub(if s(h, "lastFailure").is_empty() {
            "None recorded".into()
        } else {
            format!("{} · {}", ago(&s(h, "lastFailure")), s(h, "lastError"))
        })]),
    ];
    if is_directory(&kind) {
        let mut c = t("Directory sync").sub(if !s(p, "syncError").is_empty() {
            s(p, "syncError").into_owned()
        } else if !s(p, "lastSync").is_empty() {
            ago(&s(p, "lastSync"))
        } else {
            "Never".into()
        });
        if !s(p, "syncError").is_empty() {
            c.tone = 3;
        }
        facts.push(row(vec![c]));
    } else {
        facts.push(row(vec![t("Issuer").sub(s(p, "issuer").into_owned())]));
    }
    let groups = s(&p["directory"], "groups").into_owned();
    facts.push(row(vec![t("Groups from").sub(if groups.is_empty() { "Not read".to_string() } else { groups })]));
    let hours = n(&p["policy"], "entitlementHours");
    facts.push(row(vec![t("Group evidence stays valid").sub(format!("{} hours", if hours == 0 { 168 } else { hours }))]));
    facts.push(row(vec![t("").sub(
        "Test sign-ins work before the provider is enabled. They record the claims the provider sends, redacted, and never create an account or a session.",
    )]));
    // Two facts to a line, as the web's Facts grid; the note under them.
    let note_row = facts.pop();
    let mut facts = super::identity::per_line(facts, 2);
    facts.extend(note_row);
    let checks = state().checks;
    for c in checks.as_array().into_iter().flatten() {
        let mut x = t(s(c, "name").into_owned()).sub(s(c, "detail").into_owned());
        x.tone = if c["ok"].as_bool() == Some(true) { 1 } else { 3 };
        facts.push(row(vec![x]));
    }
    if let Some(e) = checks.get("error").and_then(Value::as_str) {
        let mut x = t("Check Connection").sub(e);
        x.tone = 3;
        facts.push(row(vec![x]));
    }
    k.rows = super::model(facts);
    k.widths = super::model(vec![220.0]);
    k.actions = super::model(vec![act("idp-check", "Check Connection", false), act("idp-test", "Test Sign-In", false)]);
    bands.push(two(k, last_test(p), 0.5));
    bands
}

fn last_test(p: &Value) -> crate::KSec {
    let test = &p["health"]["test"];
    if !test.is_object() {
        return muted_sec(
            "idp-test-last",
            "Last Test",
            &format!("Not tested yet. A test sign-in shows exactly what {} reports and what the role mappings would grant.", s(p, "name")),
        );
    }
    let mut k = sec("idp-test-last", 1, "Last Test");
    k.meta = format!("{}, {}", if s(test, "by").is_empty() { "An administrator".into() } else { s(test, "by").into_owned() }, ago(&s(test, "at"))).into();
    let mut outcome = t("Outcome").sub(if test["ok"].as_bool() == Some(true) {
        format!("Signed in{}", if test["staged"].as_bool() == Some(true) { " with staged credentials" } else { "" })
    } else {
        s(test, "error").into_owned()
    });
    outcome.tone = if test["ok"].as_bool() == Some(true) { 1 } else { 3 };
    let mut facts = vec![row(vec![outcome])];
    if !s(test, "subject").is_empty() {
        facts.push(row(vec![t("Subject").sub(s(test, "subject").into_owned())]));
    }
    if !s(&p["policy"], "tenantClaim").is_empty() {
        let allowed = test["tenantAllowed"].as_bool() == Some(true);
        let mut c = t("Tenant").sub(format!(
            "{}{}",
            if s(test, "tenant").is_empty() { "Missing".into() } else { s(test, "tenant").into_owned() },
            if allowed { " · allowed" } else { " · not allowed" }
        ));
        c.tone = if allowed { 1 } else { 3 };
        facts.push(row(vec![c]));
    }
    if !s(&p["directory"], "groups").is_empty() {
        facts.push(row(vec![t("Groups").sub(if test["groupsComplete"].as_bool() == Some(true) {
            format!("{} reported", list(test, "groups").len())
        } else {
            "Incomplete: access would be left unchanged".into()
        })]));
    }
    let a = &test["account"];
    if a.is_object() {
        facts.push(row(vec![t("New account name").sub(if !s(a, "username").is_empty() {
            format!(
                "{}, from {}{}",
                s(a, "username"),
                s(a, "usernameClaim"),
                if test["usernameTaken"].as_bool() == Some(true) { " · taken, so a suffix is added" } else { "" }
            )
        } else {
            "No usable claim: a generated name is used".into()
        })]));
        facts.push(row(vec![t("New account email").sub(if !s(a, "email").is_empty() {
            format!("{}, from {}", s(a, "email"), s(a, "emailClaim"))
        } else if a["emailUnverified"].as_bool() == Some(true) {
            format!("Not used: {} is marked unverified", s(a, "emailClaim"))
        } else {
            "None reported".into()
        })]));
    }
    let ev = &test["mapping"];
    if ev.is_object() {
        let words = if ev["denied"].as_bool() == Some(true) {
            "Nothing: a deny rule matches".to_string()
        } else {
            let mut parts = vec![];
            if !s(ev, "role").is_empty() {
                parts.push(format!("instance {}", s(ev, "role")));
            }
            for r in ev["workspaces"].as_object().into_iter().flat_map(|m| m.values()) {
                parts.push(format!("workspace {}", r.as_str().unwrap_or("")));
            }
            if parts.is_empty() {
                "Nothing".into()
            } else {
                parts.join(", ")
            }
        };
        facts.push(row(vec![t("Mappings would grant").sub(words)]));
    }
    let mut facts = super::identity::per_line(facts, 2);
    let groups: Vec<&str> = list(test, "groups").iter().filter_map(Value::as_str).collect();
    if !groups.is_empty() {
        let mut c = t("Groups reported").sub(groups.join(", "));
        c.submono = true;
        facts.push(row(vec![c]));
    }
    let claims = list(test, "claims");
    if !claims.is_empty() {
        let mut c = t(format!("{} Claims, Redacted", claims.len()))
            .sub(claims.iter().map(|c| format!("{} ({}): {}", s(c, "name"), s(c, "type"), s(c, "value"))).collect::<Vec<_>>().join("\n"));
        c.submono = true;
        facts.push(row(vec![c]));
    }
    k.rows = super::model(facts);
    k.widths = super::model(vec![220.0]);
    k
}

fn directory_test_form(p: &Value) -> Form {
    let mut fields = vec![
        F::new("_about", "Checks a directory account's password and reads its groups. No account or session is created.", FK::Note),
        F::text("username", "Directory username").required(),
        F::new("password", "Password", FK::Secret).required(),
    ];
    if p["staged"].as_bool() == Some(true) {
        fields.push(F::new("staged", "Use the staged credentials", FK::Check));
    }
    let mut f = Form::new("idp-directory-test", &format!("Test Sign-In to {}", s(p, "name")), "POST", provider_path(&s(p, "id"), "/test"), fields);
    f.submit = "Test Sign-In".into();
    f.done = "Test sign-in recorded under Last Test.".into();
    f
}

// ---- Connection ---------------------------------------------------------------------

/// The connection as edited, or as read from the provider (or the chosen
/// type's defaults when adding).
fn conn_draft(p: Option<&Value>) -> Value {
    let d = state().conn;
    if d.is_object() {
        return d;
    }
    let empty = json!({"bindDN": "", "baseDN": "", "userAttribute": "uid", "idAttribute": "entryUUID", "filter": "(objectClass=person)", "provision": false, "syncMinutes": 0});
    match p {
        Some(p) => {
            let mut dir = empty;
            if let Some(m) = p["directory"].as_object() {
                for (k, v) in m {
                    dir[k] = v.clone();
                }
            }
            json!({
                "id": p["id"], "name": p["name"], "kind": p["kind"], "issuer": p["issuer"], "clientId": p["clientId"],
                "enabled": p["enabled"], "hasSecret": p["hasSecret"], "hasCA": p["hasCA"], "directory": dir,
            })
        }
        None => template_draft(&state().template),
    }
}

fn template_draft(key: &str) -> Value {
    let (_, name, kind, issuer, _) = TEMPLATES.iter().find(|x| x.0 == key).copied().unwrap_or(TEMPLATES[0]);
    let mut dir = json!({"bindDN": "", "baseDN": "", "userAttribute": "uid", "idAttribute": "entryUUID", "filter": "(objectClass=person)", "provision": false, "syncMinutes": 0});
    if key == "saml" {
        dir["idAttribute"] = json!("");
        dir["userAttribute"] = json!("");
        dir["filter"] = json!("");
    } else if key == "ad" {
        dir["userAttribute"] = json!("sAMAccountName");
        dir["idAttribute"] = json!("objectGUID");
        dir["filter"] = json!("(&(objectCategory=person)(objectClass=user))");
    }
    json!({"id": "", "name": name, "kind": kind, "issuer": issuer, "clientId": "", "enabled": false, "hasSecret": false, "hasCA": false, "directory": dir})
}

/// The Connection sections: (section id, title, fields).
fn conn_sections(d: &Value) -> Vec<(&'static str, &'static str, Vec<Field>)> {
    let kind = s(d, "kind").into_owned();
    let saved = !s(d, "id").is_empty();
    let directory = is_directory(&kind);
    let mut out = vec![];
    out.push((
        "idp-conn-provider",
        "Provider",
        vec![
            field("/name", "Provider display name", Kind::Text).hint("Shown on the sign-in button."),
            field(
                "/issuer",
                if directory {
                    "Directory LDAPS address"
                } else if kind == "saml" {
                    "Identity provider entity ID"
                } else {
                    "Issuer address"
                },
                Kind::Text,
            )
            .hint(if saved {
                "Fixed once saved: it is part of every identity's namespace. Add another provider to change it."
            } else if kind == "saml" {
                "Leave empty to take it from the metadata."
            } else {
                "The provider's exact issuer. Replace example hostnames and tenant IDs."
            })
            .off(saved || kind == "github" || kind == "google"),
        ],
    ));
    if kind == "saml" {
        out.push((
            "idp-conn-saml",
            "SAML",
            vec![
                field("/samlMetadataUrl", "Identity provider metadata URL", Kind::Text)
                    .hint("Fetched again daily, so a new signing certificate is picked up. Or paste the metadata below."),
                field("/samlMetadata", "Identity provider metadata (XML)", Kind::Text).hint(if saved {
                    "Leave both empty to keep the current metadata."
                } else {
                    ""
                }),
                field("/directory/idAttribute", "Subject attribute (optional)", Kind::Text)
                    .hint("An attribute to use as the stable subject instead of the NameID. Fixed once saved.")
                    .off(saved),
            ],
        ));
    } else if directory {
        let keep = d["hasSecret"].as_bool() == Some(true);
        out.push((
            "idp-conn-directory",
            "Directory Search",
            vec![
                field("/directory/bindDN", "Search bind DN", Kind::Text),
                field("/bindPassword", "Search bind password", Kind::Secret).hint(if keep {
                    "Leave blank to keep the saved password; rotate it under Credentials."
                } else {
                    ""
                }),
                field("/directory/baseDN", "Search base DN", Kind::Text),
                field("/directory/filter", "Directory user filter", Kind::Text)
                    .hint("Only the people allowed here. Directory-managed accounts outside it are disabled at the next full sync."),
                field("/directory/userAttribute", "Directory username attribute", Kind::Text),
                field("/directory/idAttribute", "Immutable ID attribute", Kind::Text)
                    .hint("entryUUID for LDAP, objectGUID for Active Directory. Fixed once saved.")
                    .off(saved),
                field("/directory/syncMinutes", "Automatic synchronization (minutes)", Kind::Number).hint("0 turns it off; otherwise 15–1440."),
                field("/directory/provision", "Provision directory users as viewers", Kind::Check),
            ],
        ));
    } else {
        let keep = d["hasSecret"].as_bool() == Some(true);
        out.push((
            "idp-conn-client",
            "Client",
            vec![
                field("/clientId", "OAuth client ID", Kind::Text).hint(if saved { "Fixed once saved." } else { "" }).off(saved),
                field("/clientSecret", "OAuth client secret", Kind::Secret).hint(if keep {
                    "Leave blank to keep the saved secret; rotate it under Credentials."
                } else {
                    ""
                }),
            ],
        ));
    }
    if kind != "github" {
        let mut g = vec![field(
            "/directory/groups",
            if directory {
                "Group attribute (optional)"
            } else if kind == "saml" {
                "Groups attribute (optional)"
            } else {
                "Groups claim (optional)"
            },
            Kind::Text,
        )
        .hint(if directory {
            "The attribute listing a person's groups, such as memberOf. Role mappings match its values exactly."
        } else if kind == "saml" {
            "The attribute listing a person's groups. Role mappings match its values exactly; prefer stable group IDs."
        } else {
            "The ID token claim listing a person's groups, such as groups. Role mappings match its values exactly; prefer stable group IDs."
        })];
        if kind == "ad" && !s(&d["directory"], "groups").is_empty() {
            g.push(field("/directory/nestedGroups", "Include nested groups (a failed lookup leaves access unchanged)", Kind::Check));
        }
        out.push(("idp-conn-groups", "Groups", g));
    }
    let ca = d["hasCA"].as_bool() == Some(true);
    let mut trust = vec![field("/ca", "Private CA certificate (optional)", Kind::Lines).hint(if ca {
        "A private CA is saved. Leave blank to keep it."
    } else {
        "PEM certificate for a private provider. Certificate checks stay on."
    })];
    if ca {
        trust.push(field("/clearCA", "Remove saved private CA", Kind::Check));
    }
    // The enable tick on a line of its own above Save, as the web's.
    let mut on = field(
        "/enabled",
        if d["enabled"].as_bool() == Some(true) { "Enabled: shown on the sign-in page" } else { "Enable this identity provider" },
        Kind::Check,
    );
    on.half = false;
    trust.push(on);
    out.push(("idp-conn-trust", "Trust", trust));
    out
}

fn connection_tab(p: Option<&Value>, extra: &Value) -> Vec<crate::KBand> {
    let mut bands = vec![];
    let d = conn_draft(p);
    let kind = s(&d, "kind").into_owned();
    let public = s(&extra["settings"], "publicURL").into_owned();
    if let Some(p) = p.filter(|p| is_directory(&s(p, "kind"))) {
        let mut k = sec("idp-sync", 14, "Directory");
        k.note = if p["enabled"].as_bool() == Some(true) { "Synchronize the directory's accounts now." } else { "Enable the provider to synchronize." }.into();
        let mut b = act("idp-sync", "Sync Directory", false);
        b.off = p["enabled"].as_bool() != Some(true);
        k.buttons = super::model(vec![b]);
        bands.push(one(k));
    }
    if p.is_none() {
        // The provider types, a radio each.
        let chosen = state().template;
        let mut k = sec("idp-type", 7, "Provider Type");
        k.rows = super::model(
            TEMPLATES
                .iter()
                .map(|(key, name, _, _, blurb)| {
                    let mut r = crate::kube::tabs::check(name, blurb, *key == chosen);
                    r.pick = 1;
                    r
                })
                .collect(),
        );
        // The types side by side, as the web's cards.
        k.widths = super::model(draft::flow(&[true; TEMPLATES.len()]));
        k.cols = 3;
        bands.push(one(k));
    }
    let sections = conn_sections(&d);
    let last = sections.len() - 1;
    for (i, (id, title, fields)) in sections.iter().enumerate() {
        let mut k = form_sec(id, title, fields, &d);
        // Where the provider sends people back, once saved.
        let saved = !s(&d, "id").is_empty();
        if *id == "idp-conn-client" || *id == "idp-conn-saml" {
            let (label, url, before) = if *id == "idp-conn-client" {
                ("Callback URL", format!("{public}/auth/callback/{}", s(&d, "id")), "Shown after saving. Register it with the provider.")
            } else {
                (
                    "Service provider metadata",
                    format!("{public}/auth/saml/{}/metadata", s(&d, "id")),
                    "Shown after saving. Give it (or its entity ID and ACS URL) to the identity provider.",
                )
            };
            let words = if saved && !public.is_empty() {
                url
            } else if public.is_empty() {
                format!(
                    "Set the public workspace URL first; the {} is built from it.",
                    if *id == "idp-conn-client" { "callback" } else { "service provider's identity" }
                )
            } else {
                before.to_string()
            };
            let mut r = if saved && !public.is_empty() { crate::kube::tabs::input(label, &words, "", "") } else { crate::kube::tabs::legend(label, &words) };
            r.off = true;
            draft::push_across(&mut k, r);
        }
        if *id == "idp-conn-directory" {
            if let Some(p) = p {
                k.meta = if !s(p, "syncError").is_empty() {
                    "Sync failing".into()
                } else if !s(p, "lastSync").is_empty() {
                    format!("synced {}", ago(&s(p, "lastSync"))).into()
                } else {
                    "".into()
                };
                k.note_tone = if s(p, "syncError").is_empty() { 0 } else { 3 };
            }
        }
        if i == last {
            let mut acts = vec![];
            if p.is_none() {
                acts.push(act("idp-cancel", "Cancel", false));
            }
            acts.push(act("idp-conn-save", "Save Identity Provider", true));
            k.buttons = super::model(acts);
            k.foot = true;
            if p.is_none() {
                draft::push_across(
                    &mut k,
                    crate::kube::tabs::muted("Tip: leave it disabled, save, then use Test sign-in on the provider's page before enabling it."),
                );
            }
        }
        bands.push(one(k));
    }
    let _ = kind;
    bands
}

fn conn_change(app: &crate::App, sid: &str, row: i32, how: Change) {
    let Some(extra) = data(app) else { return };
    let p = provider(&extra);
    let p = if state().open == "new" { None } else { p };
    if sid == "idp-type" {
        if let (Change::Tick, Some(x)) = (&how, TEMPLATES.get(row.max(0) as usize)) {
            let key = x.0.to_string();
            edit(|st| {
                st.template = key.clone();
                st.conn = template_draft(&key);
            });
            app.render();
        }
        return;
    }
    let mut d = conn_draft(p.as_ref());
    let sections = conn_sections(&d);
    let Some((_, _, fields)) = sections.iter().find(|x| x.0 == sid) else { return };
    let r = row.max(0) as usize;
    let changed = match how {
        Change::Text(x) => draft::typed(fields, &mut d, r, &x),
        Change::Tick => draft::ticked(fields, &mut d, r),
        Change::Pick(i) => draft::picked(fields, &mut d, r, i),
    };
    if changed {
        edit(|st| st.conn = d);
        app.render();
    }
}

fn conn_save(app: &crate::App) {
    let Some(extra) = data(app) else { return };
    let adding = state().open == "new";
    let p = if adding { None } else { provider(&extra) };
    let d = conn_draft(p.as_ref());
    let mut fields = vec![];
    for (_, _, f) in conn_sections(&d) {
        fields.extend(f);
    }
    let body = match draft::body(&fields, &d) {
        Ok(b) => b,
        Err(e) => return app.summary(e),
    };
    // The provider as read, with the connection over it.
    let mut out = p.clone().unwrap_or_else(|| json!({}));
    if let (Some(o), Some(b)) = (out.as_object_mut(), body.as_object()) {
        for (k, v) in b {
            o.insert(k.clone(), v.clone());
        }
    }
    out["ca"] = json!(list(&body, "ca").iter().filter_map(Value::as_str).collect::<Vec<_>>().join("\n"));
    for k in ["clientSecret", "bindPassword", "samlMetadataUrl", "samlMetadata"] {
        if !out[k].is_string() {
            out[k] = json!("");
        }
    }
    out["clearCA"] = json!(body["clearCA"].as_bool() == Some(true));
    let (method, path) = if adding { ("POST", "/api/authentication/providers".to_string()) } else { ("PUT", provider_path(&s(&d, "id"), "")) };
    let Some(client) = app.client() else { return };
    app.summary("Working…");
    app.rt.spawn(async move {
        let r = client.call(method, &path, &[], Some(out)).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => {
                app.summary("Connection saved.");
                // The secrets typed are dropped with the draft.
                edit(|st| st.conn = Value::Null);
                if adding {
                    open(app, &s(&v, "id"));
                } else {
                    app.load();
                }
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

// ---- Who Can Use WeManageIt ---------------------------------------------------------

/// A rule the guided table shows: allow, matching one value of the groups
/// claim or of one other list claim: (claim, value).
fn simple_rule(r: &Value) -> Option<(String, String)> {
    if s(r, "effect") != "allow" {
        return None;
    }
    let conds = list(r, "conditions");
    if !s(r, "group").is_empty() && conds.is_empty() {
        return Some((String::new(), s(r, "group").into_owned()));
    }
    if s(r, "group").is_empty() && conds.len() == 1 && s(&conds[0], "op") == "contains" && list(&conds[0], "values").len() == 1 {
        return Some((s(&conds[0], "claim").into_owned(), list(&conds[0], "values")[0].as_str().unwrap_or("").to_string()));
    }
    None
}

fn access_words(r: &Value, workspaces: &[Value]) -> String {
    let target = s(r, "target");
    if target.starts_with("group:") {
        return format!("Member of {}", s(r, "targetName"));
    }
    if let Some(id) = target.strip_prefix("workspace:") {
        let name = workspaces.iter().find(|w| s(w, "id") == id).map(|w| s(w, "name").into_owned()).unwrap_or_else(|| s(r, "targetName").into_owned());
        return format!("{name}: workspace {}", s(r, "role"));
    }
    INSTANCE_ROLES.iter().find(|x| x.0 == s(r, "role")).map(|x| x.1.to_string()).unwrap_or_else(|| s(r, "role").into_owned())
}

fn vendor(p: &Value) -> &'static str {
    let i = s(p, "issuer").to_lowercase();
    if i.contains("/application/o/") {
        "authentik"
    } else if i.contains("/realms/") {
        "keycloak"
    } else if i.contains("login.microsoftonline.com") {
        "entra"
    } else if i.contains("okta.com") {
        "okta"
    } else {
        ""
    }
}

fn setup_hint(p: &Value, claim: &str) -> String {
    match vendor(p) {
        "authentik" if claim == "groups" => "Authentik sends groups with its default profile scope. If it is missing, check that the provider in Authentik includes that scope mapping.".into(),
        "authentik" => format!("Authentik does not send {claim} by default. In Authentik, add a scope mapping under Customization → Property Mappings that returns it (for example return {{\"{claim}\": [...]}}), add the mapping to this provider's scopes, and request that scope under Connection."),
        "keycloak" => format!("In Keycloak, add a mapper to the client's dedicated scope: Group Membership for groups (turn off Full group path for plain names), or User Realm Role for roles, with the token claim name {claim}."),
        "entra" => "Entra ID sends group object IDs, not names, in groups, and app roles in roles. Emit only the groups assigned to the application to stay under the 200-group limit.".into(),
        _ => format!("Ask the provider to include {claim} in the ID token, as a list of values."),
    }
}

/// The source as chosen: (choice, custom name, claim).
fn source_choice(p: &Value) -> (String, String, String) {
    let current = s(&p["directory"], "groups").into_owned();
    let preset = current == "groups" || current == "roles";
    let st = state().source;
    let choice = if st.is_object() {
        s(&st, "choice").into_owned()
    } else if current.is_empty() {
        "groups".into()
    } else if preset {
        current.clone()
    } else {
        "custom".into()
    };
    let custom = if st.is_object() {
        s(&st, "custom").into_owned()
    } else if preset {
        String::new()
    } else {
        current
    };
    let claim = if choice == "custom" { custom.trim().to_string() } else { choice.clone() };
    (choice, custom, claim)
}

/// The access choices of Add a Rule: (value, words).
fn access_choices(extra: &Value) -> Vec<(String, String)> {
    let mut out: Vec<(String, String)> = INSTANCE_ROLES.iter().map(|(r, l)| (format!("instance:{r}"), l.to_string())).collect();
    for w in list(extra, "workspaces") {
        for r in WORKSPACE_ROLES {
            out.push((format!("workspace:{}:{r}", s(w, "id")), format!("{}: {r}", s(w, "name"))));
        }
    }
    for g in list(extra, "teams").iter().filter(|g| g["everyone"].as_bool() != Some(true)) {
        let role = if s(g, "role").is_empty() { String::new() } else { format!(" ({})", s(g, "role")) };
        out.push((format!("group:{}", s(g, "id")), format!("Member of {}{role}", s(g, "name"))));
    }
    out
}

/// The claims a rule can match: the groups claim first.
fn rule_sources(p: &Value, hints: &Value) -> Vec<String> {
    let groups = s(&p["directory"], "groups").into_owned();
    let mut out = vec![groups.clone()];
    for c in list(hints, "claims") {
        let name = s(c, "claim").into_owned();
        if name != groups {
            out.push(name);
        }
    }
    out.retain(|x| !x.is_empty());
    out
}

fn rule_draft(p: &Value, hints: &Value) -> Value {
    let r = state().rule;
    if r.is_object() {
        return r;
    }
    json!({"value": "", "source": rule_sources(p, hints).first().cloned().unwrap_or_default(), "access": "instance:operator"})
}

fn admins(extra: &Value) -> usize {
    let u = list(extra, "users");
    if u.is_empty() {
        return 2;
    }
    u.iter().filter(|x| s(x, "role") == "admin" && s(x, "status") == "active").count()
}

fn rule_fields(p: &Value, extra: &Value, d: &Value) -> Vec<Field> {
    let hints = &extra["hints"];
    let sources = rule_sources(p, hints);
    let known = list(hints, "claims").iter().find(|c| s(c, "claim") == s(d, "source")).cloned().unwrap_or(Value::Null);
    let ph = list(&known, "values").first().map(|x| s(x, "value").into_owned()).unwrap_or_else(|| "wemanageit_admin".into());
    let mut f = vec![field("/value", "SSO group or role", Kind::Text).placeholder(ph)];
    if sources.len() > 1 {
        f.push(field("/source", "Reported in", Kind::Select(sources.iter().map(|x| (x.clone(), x.clone())).collect())));
    }
    f.push(field("/access", format!("{} access", crate::nav::product()), Kind::Select(access_choices(extra))));
    // What recent sign-ins say about the value.
    let v = s(d, "value").trim().to_string();
    let values = list(&known, "values");
    let exact = values.iter().find(|x| s(x, "value") == v.as_str());
    let case_only = if exact.is_none() { values.iter().find(|x| s(x, "value").to_lowercase() == v.to_lowercase()) } else { None };
    let id_shaped = v.len() >= 24 && v.chars().all(|c| c.is_ascii_hexdigit() || c == '-');
    let looks_ids = known["looksLikeIds"].as_bool() == Some(true);
    let people = |x: &Value| if n(x, "people") == 1 { "1 person".to_string() } else { format!("{} people", n(x, "people")) };
    if !v.is_empty() {
        if let Some(x) = exact {
            f.push(note(format!("✓ Reported by {} at recent sign-ins", people(x))));
        }
        if let Some(x) = case_only {
            f.push(note(format!("Recent sign-ins report “{}”, in different case. Matching is case-sensitive.", s(x, "value"))));
        }
        if looks_ids && !id_shaped {
            f.push(note(format!(
                "{} reports IDs here, such as {}, not names. A display name never matches; use the ID.",
                s(p, "name"),
                values.first().map(|x| s(x, "value").into_owned()).unwrap_or_default()
            )));
        }
        if exact.is_none() && case_only.is_none() && n(hints, "sampled") > 0 && !(looks_ids && !id_shaped) {
            f.push(note(format!("No recent sign-in reported “{v}” in {}. Check the exact spelling, or try it below.", s(d, "source"))));
        }
    }
    if s(d, "access") == "instance:admin" {
        f.push(note(if admins(extra) > 1 {
            "Needs a second administrator to approve. Administrator rules wait until another administrator approves them under Role mappings."
        } else {
            "Needs a second administrator to approve. You are the only administrator, so no one can approve it. Map this group to Operator instead and keep your own administrator account: rules never lower a role set by hand."
        }));
    }
    f
}

fn access_tab(p: &Value, extra: &Value) -> Vec<crate::KBand> {
    let mut bands = vec![];
    let kind = s(p, "kind").into_owned();
    let name = s(p, "name").into_owned();
    // The app the edition is, in the tab's words.
    let product = crate::nav::product();
    let who = format!("Who Can Use {product}");
    if !(reports_claims(&kind) || is_directory(&kind)) {
        bands.push(one(muted_sec(
            "idp-access",
            &who,
            &format!("{name} does not report groups or roles, so access cannot follow them. Invite people, or set their role under Users."),
        )));
        return bands;
    }
    let hints = &extra["hints"];
    if reports_claims(&kind) {
        // Where Groups and Roles Come From.
        let current = s(&p["directory"], "groups").into_owned();
        let (choice, custom, claim) = source_choice(p);
        let mut k = sec("idp-source", 7, "Where Groups and Roles Come From");
        k.meta = if current.is_empty() { "Not read".into() } else { format!("Reading {current}").into() };
        k.note_tone = if current.is_empty() { 2 } else { 1 };
        let mut rows = vec![crate::kube::tabs::muted("The claim that lists someone's groups or roles")];
        for (v, l) in [("groups", "Groups (groups)"), ("roles", "Roles (roles)"), ("custom", "Another claim")] {
            let mut r = crate::kube::tabs::check(l, "", choice == v);
            r.pick = 1;
            rows.push(r);
        }
        if choice == "custom" {
            rows.push(crate::kube::tabs::input("Claim name", &custom, "", "Exact name, with dots for nested fields."));
        }
        let seen = list(hints, "claims").iter().find(|c| s(c, "claim") == claim.as_str()).cloned();
        if hints.is_object() && !claim.is_empty() {
            rows.push(crate::kube::tabs::muted(&match &seen {
                Some(c) => {
                    let n = list(c, "values").len();
                    format!("✓ {} seen in recent sign-ins", if n == 1 { "1 value".into() } else { format!("{n} values") })
                }
                None if n(hints, "sampled") > 0 => format!("None of the last {} sign-ins reported {claim}", n(hints, "sampled")),
                None => format!("No sign-ins yet: run Test sign-in to see what {name} sends."),
            }));
        }
        if !claim.is_empty() && (seen.is_none() || n(hints, "sampled") == 0) {
            rows.push(crate::kube::tabs::muted(&setup_hint(p, &claim)));
        }
        let others: Vec<String> = list(hints, "claims")
            .iter()
            .filter(|c| s(c, "claim") != claim.as_str() && !list(c, "values").is_empty())
            .map(|c| s(c, "claim").into_owned())
            .collect();
        if !others.is_empty() {
            rows.push(crate::kube::tabs::muted(&format!("Recent sign-ins also reported {}. Rules can match those too.", others.join(", "))));
        }
        // The choices side by side, as the web's fieldset.
        let cells: Vec<bool> = (0..rows.len()).map(|i| (1..=4).contains(&i) && !(i == 4 && choice != "custom")).collect();
        k.widths = super::model(draft::flow(&cells));
        k.cols = 3;
        k.rows = super::model(rows);
        let mut b = act("idp-source-save", &format!("Read Groups and Roles From {}", if claim.is_empty() { "This Claim" } else { &claim }), false);
        b.off = claim.is_empty() || claim == current;
        k.buttons = super::model(vec![b]);
        k.foot = true;
        bands.push(one(k));
    }
    // The rules.
    let workspaces = list(extra, "workspaces");
    let rules = list(extra, "mappings");
    let simple: Vec<(&Value, (String, String))> = rules.iter().filter_map(|r| simple_rule(r).map(|x| (r, x))).collect();
    let advanced = rules.len() - simple.len();
    let mut k = if simple.is_empty() {
        muted_sec("idp-rules", &who, &format!("No rules yet. Everyone {name} admits starts as a viewer, or with their invitation's access."))
    } else {
        let rows = simple
            .iter()
            .map(|(r, (claim, value))| {
                let mut v = t(value.clone()).mono();
                if !claim.is_empty() {
                    v.sub = format!("in {claim}").into();
                }
                let pending = s(r, "status") == "pending";
                let st = t(if pending { "Waiting for a second administrator" } else { "Active" }).tone(if pending { 2 } else { 1 });
                let mut b = t("");
                b.button = "Remove".into();
                row(vec![v, t(access_words(r, workspaces)), st, b])
            })
            .collect();
        let access = format!("{product} access");
        table(sec("idp-rules", 0, &who), &["SSO group or role", access.as_str(), "State", ""], &[0.34, 0.28, 0.26, 0.12], rows)
    };
    k.meta = if simple.len() == 1 { "1 rule".into() } else { format!("{} rules", simple.len()).into() };
    let mut require = crate::kube::tabs::check(
        "Only people matching a rule can sign in",
        &format!("Others are refused at sign-in through {name}. Their password or another linked provider still works."),
        p["policy"]["requireMapping"].as_bool() == Some(true),
    );
    require.cells = super::model({
        use slint::Model;
        require.cells.iter().collect()
    });
    let mut intro = row(vec![t(format!(
        "Each rule gives people {name} reports in a group or role access in {product}. Matching is exact and case-sensitive. When several rules match, the highest access wins."
    ))]);
    intro.kind = 6;
    k.bar = super::model(vec![intro, require]);
    k.cols = 1;
    if advanced > 0 {
        k.note = format!(
            "{} manage those under Role mappings.",
            if advanced == 1 {
                "1 more rule uses deny or several conditions;".to_string()
            } else {
                format!("{advanced} more rules use deny or several conditions;")
            }
        )
        .into();
    }
    bands.push(one(k));
    // Add a Rule.
    let d = rule_draft(p, hints);
    let fields = rule_fields(p, extra, &d);
    let mut add = form_sec("idp-rule", "Add a Rule", &fields, &d);
    if rule_sources(p, hints).is_empty() {
        add = muted_sec("idp-rule", "Add a Rule", "Choose where groups and roles come from first.");
    } else {
        let mut b = crate::kube::plus(act("idp-rule-add", "Add Rule", true));
        b.off = s(&d, "value").trim().is_empty();
        let mut acts = vec![b];
        if s(&d, "access") == "instance:admin" && admins(extra) <= 1 {
            acts.insert(0, act("idp-rule-operator", "Map to Operator Instead", false));
        }
        add.buttons = super::model(acts);
        add.foot = true;
    }
    bands.push(one(add));
    // Try It.
    bands.push(one(try_it(p, extra)));
    if hints.is_object() && (n(hints, "incomplete") > 0 || n(hints, "unread") > 0) {
        let mut k = sec("idp-group-lists", 2, "Group Lists to Check");
        let mut rows = vec![];
        let inc = n(hints, "incomplete");
        if inc > 0 {
            rows.push(row(vec![t(format!(
                "{} had an incomplete group list. {name} left the {} claim out, or sent a link instead of the list because there were too many groups. {product} then keeps those people's access as it was rather than guess. To fix it, make {name} send the claim at every sign-in, and limit it to the groups this application needs.",
                if inc == 1 { "1 recent sign-in".to_string() } else { format!("{inc} recent sign-ins") },
                if s(hints, "groupsClaim").is_empty() { "groups".into() } else { s(hints, "groupsClaim").into_owned() }
            ))]));
        }
        let un = n(hints, "unread");
        if un > 0 {
            let mut r = row(vec![t(format!(
                "{} not signed in since groups were read; rules apply at their next sign-in.",
                if un == 1 { "1 person has".to_string() } else { format!("{un} people have") }
            ))]);
            r.kind = 36;
            rows.push(r);
        }
        k.rows = super::model(rows);
        bands.push(one(k));
    }
    bands
}

fn try_fields(extra: &Value, d: &Value) -> Vec<Field> {
    let mut users = vec![(String::new(), "Enter groups or roles instead".to_string())];
    users.extend(list(&extra["hints"], "recent").iter().map(|u| (s(u, "userId").into_owned(), s(u, "username").into_owned())));
    let mut f = vec![field("/user", "A recent sign-in", Kind::Select(users))];
    if s(d, "user").is_empty() {
        f.push(field("/values", "Groups or roles", Kind::Lines).hint("One per line, exactly as reported."));
    }
    f
}

fn try_it(p: &Value, extra: &Value) -> crate::KSec {
    let d = state().try_it;
    let d = if d.is_object() { d } else { json!({"user": "", "values": []}) };
    let mut k = form_sec("idp-try", "Try It", &try_fields(extra, &d), &d);
    k.buttons = super::model(vec![act("idp-try-run", "Try", false)]);
    k.foot = true;
    k.error = s(&d, "error").into_owned().into();
    let ev = &d["result"]["subject"];
    if ev.is_object() {
        let ws: Vec<String> =
            ev["workspaces"].as_object().into_iter().flat_map(|m| m.values()).map(|r| format!("workspace {}", r.as_str().unwrap_or(""))).collect();
        let groups = ev["groups"].as_object().map(|m| m.len()).unwrap_or(0);
        let nothing = ev["denied"].as_bool() != Some(true) && s(ev, "role").is_empty() && ws.is_empty();
        let (words, tone) = if ev["denied"].as_bool() == Some(true) {
            ("Refused: a deny rule matches".to_string(), 3)
        } else if nothing {
            if p["policy"]["requireMapping"].as_bool() == Some(true) {
                ("Refused: no rule matches".into(), 3)
            } else {
                ("No rule matches: keeps viewer, or the role set by hand".into(), 4)
            }
        } else {
            let mut parts = vec![];
            if !s(ev, "role").is_empty() {
                parts.push(INSTANCE_ROLES.iter().find(|x| x.0 == s(ev, "role")).map(|x| x.1.to_string()).unwrap_or_else(|| s(ev, "role").into_owned()));
            }
            parts.extend(ws);
            parts.extend((0..groups).map(|_| "an instance group".to_string()));
            (parts.join(", "), 1)
        };
        let mut lines = vec![];
        if ev["capped"].as_bool() == Some(true) {
            lines.push("Lowered to the provider's ceiling.".to_string());
        }
        let matched: Vec<String> = list(ev, "matched")
            .iter()
            .map(|m| {
                if !s(m, "group").is_empty() {
                    s(m, "group").into_owned()
                } else {
                    list(m, "conditions")
                        .iter()
                        .map(|c| list(c, "values").iter().filter_map(Value::as_str).collect::<Vec<_>>().join(" or "))
                        .collect::<Vec<_>>()
                        .join(", ")
                }
            })
            .collect();
        if !matched.is_empty() {
            lines.push(format!("Matched {}.", matched.join(", ")));
        }
        lines.extend(list(ev, "problems").iter().filter_map(Value::as_str).map(String::from));
        if !s(ev, "role").is_empty() && s(ev, "role") != "admin" {
            lines.push("A higher role set by hand stays: rules raise roles, never lower one set by hand.".into());
        }
        let mut r = crate::kube::tabs::legend(&words, &lines.join("\n"));
        r.cells = super::model({
            use slint::Model;
            let mut c: Vec<crate::KCell> = r.cells.iter().collect();
            c[0].tone = tone;
            c
        });
        draft::push_across(&mut k, r);
    }
    k
}

fn try_run(app: &crate::App) {
    let Some(extra) = data(app) else { return };
    let Some(p) = provider(&extra) else { return };
    let d = state().try_it;
    let user = s(&d, "user").into_owned();
    let values: Vec<String> =
        list(&d, "values").iter().filter_map(Value::as_str).flat_map(|x| x.split(',')).map(|x| x.trim().to_string()).filter(|x| !x.is_empty()).collect();
    let mut body = json!({"providerId": p["id"]});
    if user.is_empty() {
        body["groups"] = json!(values);
        let claim = s(&p["directory"], "groups").into_owned();
        body["claims"] = if claim.is_empty() { json!({}) } else { json!({ claim: values }) };
    } else {
        body["userId"] = json!(user);
    }
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("POST", "/api/authentication/mappings/simulate", &[], Some(body)).await;
        crate::on_ui(move |app, _| {
            edit(|st| {
                let mut d = if st.try_it.is_object() { st.try_it.clone() } else { json!({"user": "", "values": []}) };
                match r {
                    Ok(v) => {
                        d["result"] = v;
                        d["error"] = json!("");
                    }
                    Err(e) => {
                        d["result"] = Value::Null;
                        d["error"] = json!(crate::pages::explain(&e));
                    }
                }
                st.try_it = d;
            });
            app.render();
        });
    });
}

fn rule_add(app: &crate::App) {
    let Some(extra) = data(app) else { return };
    let Some(p) = provider(&extra) else { return };
    let d = rule_draft(&p, &extra["hints"]);
    let v = s(&d, "value").trim().to_string();
    if v.is_empty() {
        return;
    }
    let source = s(&d, "source").into_owned();
    let mut body =
        if source == s(&p["directory"], "groups") { json!({"group": v}) } else { json!({"conditions": [{"claim": source, "op": "contains", "values": [v]}]}) };
    body["providerId"] = p["id"].clone();
    body["effect"] = json!("allow");
    let access = s(&d, "access").into_owned();
    let parts: Vec<&str> = access.split(':').collect();
    match parts.as_slice() {
        ["instance", role] => {
            body["target"] = json!("instance");
            body["role"] = json!(role);
            body["allowAdmin"] = json!(*role == "admin");
        }
        ["workspace", id, role] => {
            body["target"] = json!(format!("workspace:{id}"));
            body["role"] = json!(role);
        }
        ["group", id] => {
            body["target"] = json!(format!("group:{id}"));
            body["role"] = json!("viewer");
        }
        _ => return,
    }
    let done = if access == "instance:admin" {
        format!("Added. {v} becomes administrator once a second administrator approves the rule under Role mappings.")
    } else {
        format!("Added the rule for {v}.")
    };
    edit(|st| st.rule = Value::Null);
    app.request("POST", "/api/authentication/mappings".into(), Some(body), &done);
}

/// Saves the provider with a change, as the web's saveProvider.
fn save_provider(app: &crate::App, p: &Value, change: impl FnOnce(&mut Value), done: &str) {
    let mut body = p.clone();
    change(&mut body);
    app.request("PUT", provider_path(&s(p, "id"), ""), Some(body), done);
}

// ---- Sign-In Policy -----------------------------------------------------------------

fn policy_draft(p: &Value) -> Value {
    let d = state().policy;
    let mut d = if d.is_object() { d } else { p["policy"].clone() };
    // The self-signup tick stands for the provisioning setting.
    let prov = s(&d, "provisioning").into_owned();
    d["_signup"] = json!(prov == "jit" || (prov.is_empty() && p["signup"]["open"].as_bool() == Some(true)));
    d
}

/// The Sign-In Policy panels: (section id, title, fields).
fn policy_sections(p: &Value, d: &Value, workspaces: &[Value]) -> Vec<(&'static str, &'static str, Vec<Field>)> {
    let kind = s(p, "kind").into_owned();
    let name = s(p, "name").into_owned();
    let sso = reports_claims(&kind);
    let dir = is_directory(&kind);
    let pairs = |x: &[(&str, &str)]| x.iter().map(|(a, b)| (a.to_string(), b.to_string())).collect::<Vec<_>>();
    let mut out = vec![(
        "idp-pol-button",
        "Sign-In Button",
        vec![
            field("/icon", "Icon", Kind::Select(pairs(&ICONS))),
            field("/order", "Order", Kind::Number).hint("Lower numbers come first."),
            field("/default", "Offer this provider first", Kind::Check),
            field("/domains", "Email domains", Kind::Lines)
                .hint("One per line. People who enter an address at these domains are pointed here. This is a convenience, never proof of identity."),
        ],
    )];
    let mut admits = vec![];
    if !dir {
        let mut legend = note("New accounts");
        legend.half = true;
        admits.push(legend);
        admits.push(field("/_signup", format!("Allow self-signup through {name}"), Kind::Check));
        if d["_signup"].as_bool() != Some(true) {
            admits.push(field(
                "/provisioning",
                "Without self-signup",
                Kind::Select(pairs(&[("invite", "Only with an invitation"), ("off", "Never: existing accounts only")])),
            ));
        }
        admits.push(field(
            "/approval",
            "Approval for new accounts",
            Kind::Select(pairs(&[("", "Follow the approval setting"), ("required", "Always wait for approval"), ("none", "Activate immediately")])),
        ));
    } else {
        admits.push(note("Directory accounts are provisioned by the directory's own setting under Security."));
    }
    if sso {
        admits.push(field("/tenantClaim", "Tenant claim", Kind::Text).hint("Such as tid (Entra ID) or hd (Google). Leave empty to accept every tenant."));
        admits.push(field("/tenants", "Allowed tenants", Kind::Lines).hint("One per line."));
    }
    if p["signup"].is_object() && !dir {
        admits.push(note(format!("Now: {}", s(&p["signup"], "reason"))));
    }
    admits.push(note(
        "The instance's sign-up mode under Sign-in settings decides whether any provider may add accounts. New accounts start as viewers (or with an invitation's access); access rules may then grant more.",
    ));
    out.push(("idp-pol-admits", "Who It Admits", admits));
    if sso {
        out.push((
            "idp-pol-names",
            "Account Names",
            vec![
                note(format!(
                    "New accounts are named from {name}'s claims. A name another account holds gets a suffix, such as kyle-2. Names and email addresses never link to an existing account: only the exact subject does."
                )),
                field("/usernameClaim", "Username claim", Kind::Text)
                    .placeholder("preferred_username")
                    .hint("Leave empty to try preferred_username, then the email address (its local part first), name and nickname."),
                field("/emailClaim", "Email claim", Kind::Text).placeholder("email").hint("Not used when the provider marks the address unverified, or when another account already uses it."),
                field("/syncProfile", format!("Update display name and email from {name} at each sign-in"), Kind::Check),
                note("Usernames never change at sign-in. Accounts a directory or SCIM manages keep their own name and email."),
            ],
        ));
    }
    let mut required = vec![
        note(format!("People listed here must sign in with {name}: passwords and other linked providers are refused. Emergency accounts are exempt.")),
        field("/enforceRoles", "Roles", Kind::Checks(["viewer", "operator", "admin"].iter().map(|r| (r.to_string(), r.to_string())).collect())),
    ];
    if !workspaces.is_empty() {
        required.push(field(
            "/enforceWorkspaces",
            "Members of these workspaces",
            Kind::Checks(workspaces.iter().map(|w| (s(w, "id").into_owned(), s(w, "name").into_owned())).collect()),
        ));
    }
    out.push(("idp-pol-required", "Required For", required));
    out.push((
        "idp-pol-grant",
        "What Mappings May Grant",
        vec![
            field("/maxRole", "Ceiling", Kind::Select(pairs(&[("", "Administrator (rules must confirm it)"), ("operator", "Operator"), ("viewer", "Viewer")])))
                .hint("Rules can never grant more than this, whatever they say."),
            field("/entitlementHours", "Group evidence stays valid for (hours)", Kind::Number)
                .hint("Provider-granted access is withdrawn when the provider has not confirmed it for this long. 0 means 168 (a week)."),
            field("/requireMapping", "Refuse sign-in when no rule grants access", Kind::Check),
            field("/secretExpires", "Credential expiry", Kind::Date)
                .hint("When the client secret or bind password expires, if the provider says. A warning appears 30 days before."),
        ],
    ));
    let mut strength = vec![];
    if sso {
        strength.push(field("/trustMfa", format!("Trust {name}'s own second factor, when its claims say it was used"), Kind::Check));
        if d["trustMfa"].as_bool() == Some(true) {
            strength.push(field("/mfaValues", "acr or amr values meaning a second factor", Kind::Lines).hint("One per line, such as mfa or otp."));
            strength.push(field("/phishingResistantValues", "Values meaning a phishing-resistant factor", Kind::Lines).hint("Such as hwk or phr."));
            strength.push(
                field("/maxAuthAgeMinutes", "Only when signed in at the provider within (minutes)", Kind::Number).hint("Checks auth_time; 0 does not check."),
            );
        }
        strength.push(note(format!(
            "Without trust, or when the claims are missing, a sign-in through {name} counts as one factor. Logouts at {name} end {} sessions when it sends back-channel logouts to /auth/backchannel/{}.",
            crate::nav::product(),
            s(p, "id")
        )));
    }
    strength.push(
        field("/reauthHours", "Sign in again after (hours)", Kind::Number)
            .hint("Caps sessions from this provider, for providers that cannot send logouts. 0 uses the session policy."),
    );
    // Guest accounts use only apps, which a standalone edition does not run.
    if !dir && crate::nav::serves_module("apps") {
        strength.push(field(
            "/guests",
            format!("Guests: new sign-ins become guest accounts that use only the apps admitting {name}'s guests (people already linked or invited keep their accounts)"),
            Kind::Check,
        ));
    }
    out.push(("idp-pol-strength", "Sign-In Strength and Logout", strength));
    out
}

fn policy_tab(p: &Value, extra: &Value) -> Vec<crate::KBand> {
    let d = policy_draft(p);
    let sections = policy_sections(p, &d, list(extra, "workspaces"));
    let last = sections.len() - 1;
    let mut bands = vec![];
    for (i, (id, title, fields)) in sections.iter().enumerate() {
        let mut k = form_sec(id, title, fields, &d);
        if i == last {
            k.buttons = super::model(vec![act("idp-pol-save", "Save Sign-In Policy", true)]);
            k.foot = true;
        }
        bands.push(one(k));
    }
    if !is_directory(&s(p, "kind")) {
        bands.push(one(renames(p)));
    }
    bands
}

fn policy_change(app: &crate::App, sid: &str, row: i32, how: Change) {
    let Some(extra) = data(app) else { return };
    let Some(p) = provider(&extra) else { return };
    let mut d = policy_draft(&p);
    let sections = policy_sections(&p, &d, list(&extra, "workspaces"));
    let Some((_, _, fields)) = sections.iter().find(|x| x.0 == sid) else { return };
    let r = row.max(0) as usize;
    let before = d["_signup"].as_bool() == Some(true);
    let changed = match how {
        Change::Text(x) => draft::typed(fields, &mut d, r, &x),
        Change::Tick => draft::ticked(fields, &mut d, r),
        Change::Pick(i) => draft::picked(fields, &mut d, r, i),
    };
    if !changed {
        return;
    }
    if d["_signup"].as_bool() == Some(true) && !before {
        d["provisioning"] = json!("jit");
    } else if d["_signup"].as_bool() != Some(true) && before {
        d["provisioning"] = json!("invite");
    }
    edit(|st| st.policy = d);
    app.render();
}

fn policy_save(app: &crate::App) {
    let Some(extra) = data(app) else { return };
    let Some(p) = provider(&extra) else { return };
    let d = policy_draft(&p);
    let mut fields = vec![];
    for (_, _, f) in policy_sections(&p, &d, list(&extra, "workspaces")) {
        fields.extend(f);
    }
    // Lists the panels hide are kept as they are.
    let mut policy = match draft::body(&fields, &d) {
        Ok(b) => b,
        Err(e) => return app.summary(e),
    };
    if let Some(o) = policy.as_object_mut() {
        o.remove("_signup");
    }
    edit(|st| st.policy = Value::Null);
    save_provider(app, &p, |b| b["policy"] = policy, "Sign-in policy saved.");
}

fn renames(p: &Value) -> crate::KSec {
    let plan = state().renames;
    let mut k;
    let renames = list(&plan, "renames");
    let skipped = list(&plan, "skipped");
    let intro = format!(
        "Accounts {} created before names came from claims are called {}- followed by 16 characters. Preview the names the claims of their last sign-in give them. Usernames set any other way are never changed.",
        s(p, "name"),
        s(p, "kind")
    );
    if !renames.is_empty() {
        let rows =
            renames.iter().map(|r| row(vec![t(s(r, "from").into_owned()).mono(), t(s(r, "to").into_owned()), t(s(r, "claim").into_owned()).mono()])).collect();
        k = table(sec("idp-renames", 0, "Rename From Last Sign-In"), &["Current name", "New name", "From claim"], &[0.36, 0.36, 0.28], rows);
        let mut r = row(vec![t(intro)]);
        r.kind = 6;
        k.bar = super::model(vec![r]);
        k.cols = 1;
    } else {
        k = sec("idp-renames", 2, "Rename From Last Sign-In");
        let mut rows = vec![{
            let mut r = row(vec![t(intro)]);
            r.kind = 36;
            r
        }];
        if plan.is_object() && skipped.is_empty() {
            let mut r = row(vec![t(format!("No accounts from {} carry a generated name.", s(p, "name")))]);
            r.kind = 36;
            rows.push(r);
        }
        k.rows = super::model(rows);
    }
    if !skipped.is_empty() {
        k.note = format!(
            "{} cannot be renamed yet: {}",
            skipped.len(),
            skipped.iter().map(|r| format!("{}: {}", s(r, "from"), s(r, "reason"))).collect::<Vec<_>>().join("; ")
        )
        .into();
    }
    if let Some(e) = plan.get("error").and_then(Value::as_str) {
        k.error = e.into();
    }
    let mut acts = vec![act("idp-renames-preview", if plan.is_object() { "Preview Again" } else { "Preview Renames" }, false)];
    if !renames.is_empty() {
        acts.push(act(
            "idp-renames-run",
            &if renames.len() == 1 { "Rename 1 Account".to_string() } else { format!("Rename {} Accounts", renames.len()) },
            true,
        ));
    }
    k.buttons = super::model(acts);
    k.foot = true;
    k
}

fn renames_run(app: &crate::App, apply: bool) {
    let id = state().open;
    let Some(client) = app.client() else { return };
    let path = provider_path(&id, "/renames");
    app.rt.spawn(async move {
        let r = client.call(if apply { "POST" } else { "GET" }, &path, &[], None).await;
        crate::on_ui(move |app, _| {
            match r {
                Ok(v) if apply => {
                    let n = list(&v, "renames").len();
                    app.summary(if n == 1 {
                        "Renamed 1 account. The old name is kept in the audit log.".to_string()
                    } else {
                        format!("Renamed {n} accounts. The old names are kept in the audit log.")
                    });
                    edit(|st| st.renames = Value::Null);
                }
                Ok(v) => edit(|st| st.renames = v),
                Err(e) => edit(|st| st.renames = json!({"error": crate::pages::explain(&e)})),
            }
            app.render();
        });
    });
}

// ---- Credentials --------------------------------------------------------------------

fn credentials_tab(p: &Value) -> Vec<crate::KBand> {
    let directory = is_directory(&s(p, "kind"));
    let staged = p["staged"].as_bool() == Some(true);
    let test = &p["health"]["test"];
    let passed = staged && test["ok"].as_bool() == Some(true) && test["staged"].as_bool() == Some(true);
    let rollback = p["rollback"].as_bool() == Some(true) || p["rollback"].is_object();
    let mut k = sec("idp-rotation", 2, "Rotation");
    let step = |words: &str, under: &str, tone: i32| row(vec![t(words).tone(tone).sub(under)]);
    k.rows = super::model(vec![
        step(if staged { "New credentials staged" } else { "Nothing staged" }, "The live credentials stay in use until promotion.", if staged { 1 } else { 4 }),
        step(
            if passed {
                "Test with staged credentials passed"
            } else if staged {
                "Not tested with the staged credentials"
            } else {
                "Test"
            },
            "",
            if passed {
                1
            } else if staged {
                2
            } else {
                4
            },
        ),
        step(if rollback { "Previous credentials kept for rollback" } else { "Promote" }, "", if rollback { 1 } else { 4 }),
    ]);
    let mut acts = vec![];
    if staged {
        acts.push(act("idp-test-staged", "Test Staged Credentials", false));
        let mut b = act("idp-promote", "Promote", false);
        b.off = !passed;
        acts.push(b);
        acts.push(act("idp-discard", "Discard", false));
    }
    if rollback {
        acts.push(act("idp-restore", "Restore Previous", false));
    }
    k.buttons = super::model(acts);
    k.foot = true;
    let d = stage_draft();
    let mut stage = form_sec("idp-stage", "Stage New Credentials", &stage_fields(directory), &d);
    stage.buttons = super::model(vec![act("idp-stage-run", "Stage", false)]);
    stage.foot = true;
    vec![one(k), one(stage)]
}

fn stage_fields(directory: bool) -> Vec<Field> {
    vec![
        if directory { field("/bindPassword", "New search-account password", Kind::Secret) } else { field("/clientSecret", "New client secret", Kind::Secret) },
        field("/ca", "New CA certificate (PEM)", Kind::Lines).hint("Only when the provider's certificate authority changes."),
    ]
}

fn stage_draft() -> Value {
    let d = state().stage;
    if d.is_object() {
        d
    } else {
        json!({})
    }
}

fn confirm_form(p: &Value, promote: bool) -> Form {
    let name = s(p, "name");
    let mut f = Form::new(
        if promote { "idp-promote" } else { "idp-restore" },
        &if promote { format!("Use the Staged Credentials for {name}?") } else { format!("Restore the Previous Credentials for {name}?") },
        "POST",
        provider_path(&s(p, "id"), if promote { "/rotation/promote" } else { "/rotation/rollback" }),
        vec![F::new("_about", "Sign-ins already in progress must start again. The credentials being replaced are kept, so this can be undone.", FK::Note)],
    );
    f.submit = if promote { "Promote" } else { "Restore Previous" }.into();
    f.done = if promote { "Promoted. The previous credentials are kept for rollback." } else { "Previous credentials restored." }.into();
    f
}

// ---- Migration ----------------------------------------------------------------------

fn mig_draft(p: &Value, providers: &[Value]) -> Value {
    let d = state().mig;
    if d.is_object() {
        return d;
    }
    let first = providers.iter().find(|x| s(x, "id") != s(p, "id")).map(|x| s(x, "id").into_owned()).unwrap_or_default();
    json!({"target": first, "transfer": true, "people": []})
}

fn mig_fields(p: &Value, providers: &[Value]) -> Vec<Field> {
    let others: Vec<(String, String)> =
        providers.iter().filter(|x| s(x, "id") != s(p, "id")).map(|x| (s(x, "id").into_owned(), s(x, "name").into_owned())).collect();
    vec![
        note("Each person needs the exact subject the new provider reports for them. Emails and names are never matched, and existing subjects are never reinterpreted."),
        field("/target", "Target provider", Kind::Select(others)),
        field("/transfer", format!("Move roles and workspace grants {} gave them", s(p, "name")), Kind::Check),
        field("/people", "People", Kind::Lines).hint("One per line: username, a space, then their subject at the target."),
    ]
}

fn mig_plan(d: &Value, users: &[Value]) -> Value {
    let items: Vec<Value> = list(d, "people")
        .iter()
        .filter_map(Value::as_str)
        .map(str::trim)
        .filter(|l| !l.is_empty())
        .map(|l| {
            let mut parts = l.split_whitespace();
            let name = parts.next().unwrap_or("");
            let subject = parts.collect::<Vec<_>>().join(" ");
            let id = users.iter().find(|u| s(u, "username") == name).map(|u| s(u, "id").into_owned()).unwrap_or_else(|| name.to_string());
            json!({"userId": id, "subject": subject})
        })
        .collect();
    json!({"targetId": d["target"], "transferRoles": d["transfer"].as_bool() == Some(true), "items": items})
}

fn migration_tab(p: &Value, extra: &Value) -> Vec<crate::KBand> {
    let providers = list(extra, "providers");
    if providers.iter().all(|x| s(x, "id") == s(p, "id")) {
        return vec![one(muted_sec(
            "idp-migrate",
            "Migrate to Another Provider",
            "Add another identity provider first; people move to it by the exact subject it reports.",
        ))];
    }
    let d = mig_draft(p, providers);
    let mut k = form_sec("idp-migrate", "Migrate to Another Provider", &mig_fields(p, providers), &d);
    let preview = &d["preview"];
    if preview.is_object() {
        for i in list(preview, "items") {
            let who = if s(i, "username").is_empty() { s(i, "userId").into_owned() } else { s(i, "username").into_owned() };
            let mut r =
                crate::kube::tabs::legend(&who, &format!("→ {}", if s(i, "subject").is_empty() { "no subject".into() } else { s(i, "subject").into_owned() }));
            r.cells = super::model({
                use slint::Model;
                let mut c: Vec<crate::KCell> = r.cells.iter().collect();
                c[0].tone = if i["ready"].as_bool() == Some(true) { 1 } else { 3 };
                c
            });
            draft::push_across(&mut k, r);
        }
    }
    k.error = s(&d, "error").into_owned().into();
    let mut pv = act("idp-mig-preview", "Preview", false);
    pv.off = list(&d, "people").iter().filter_map(Value::as_str).all(|x| x.trim().is_empty());
    let mut go = act("idp-mig-run", &format!("Migrate {}", list(preview, "items").len()), false);
    go.off = preview["ready"].as_bool() != Some(true);
    k.buttons = super::model(vec![pv, go]);
    k.foot = true;
    let history = list(extra, "migrations");
    let mut h = if history.is_empty() {
        muted_sec("idp-mig-history", "Migration History", "No migrations from this provider.")
    } else {
        let mut k = sec("idp-mig-history", 2, "Migration History");
        k.rows = super::model(
            history
                .iter()
                .map(|m| {
                    let mut by = format!("{}, {}", s(m, "createdBy"), ago(&s(m, "createdAt")));
                    if !s(m, "rolledBackAt").is_empty() {
                        by += &format!(" · rolled back by {}", s(m, "rolledBackBy"));
                    }
                    let mut c = t(format!("{} to {}", list(m, "items").len(), s(m, "target"))).bold().sub(by);
                    if s(m, "rolledBackAt").is_empty() {
                        c.button = "Roll Back".into();
                    }
                    row(vec![c])
                })
                .collect(),
        );
        k
    };
    h.meta = history.len().to_string().into();
    vec![one(k), one(h)]
}

fn mig_run(app: &crate::App, apply: bool) {
    let Some(extra) = data(app) else { return };
    let Some(p) = provider(&extra) else { return };
    let d = mig_draft(&p, list(&extra, "providers"));
    let plan = mig_plan(&d, list(&extra, "users"));
    if apply {
        edit(|st| st.mig = Value::Null);
        app.request("POST", provider_path(&s(&p, "id"), "/migrations"), Some(plan), "Migrated. The source identities stay until you remove them.");
        return;
    }
    let Some(client) = app.client() else { return };
    let path = provider_path(&s(&p, "id"), "/migrations/preview");
    app.rt.spawn(async move {
        let r = client.call("POST", &path, &[], Some(plan)).await;
        crate::on_ui(move |app, _| {
            edit(|st| {
                let mut d = st.mig.clone();
                if !d.is_object() {
                    d = d_default(&d);
                }
                match r {
                    Ok(v) => {
                        d["preview"] = v;
                        d["error"] = json!("");
                    }
                    Err(e) => d["error"] = json!(crate::pages::explain(&e)),
                }
                st.mig = d;
            });
            app.render();
        });
    });
}

fn d_default(_: &Value) -> Value {
    json!({"target": "", "transfer": true, "people": []})
}

fn rollback_form(m: &Value, p: &Value) -> Form {
    let mut f = Form::new(
        "idp-mig-rollback",
        &format!("Roll Back the Move of {} to {}?", list(m, "items").len(), s(m, "target")),
        "POST",
        wemanageit::path("/api/authentication/migrations/{id}/rollback", &[("id", &s(m, "id"))]),
        vec![F::new(
            "_about",
            &format!("The identities this migration added are removed, and role ownership it moved goes back to {}.", s(p, "name")),
            FK::Note,
        )],
    );
    f.submit = "Roll Back".into();
    f.done = "Migration rolled back.".into();
    f
}

// ---- Events -------------------------------------------------------------------------

enum Change {
    Text(String),
    Tick,
    Pick(usize),
}

fn data(app: &crate::App) -> Option<Value> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(p.chart.clone().unwrap_or(Value::Null)) } else { None }).flatten()
}

/// A change to one of the page's forms; false when the section is not one.
fn change(app: &crate::App, sid: &str, row: i32, how: Change) -> bool {
    if sid == "idp-type" || sid.starts_with("idp-conn-") {
        conn_change(app, sid, row, how);
    } else if sid.starts_with("idp-pol-") {
        policy_change(app, sid, row, how);
    } else if sid == "idp-source" {
        let Some(extra) = data(app) else { return true };
        let Some(p) = provider(&extra) else { return true };
        let (mut choice, mut custom, _) = source_choice(&p);
        match how {
            // The legend, then groups, roles, another claim, the name.
            Change::Tick => match row {
                1 => choice = "groups".into(),
                2 => choice = "roles".into(),
                3 => choice = "custom".into(),
                _ => return true,
            },
            Change::Text(x) if row == 4 => custom = x,
            _ => return true,
        }
        edit(|st| st.source = json!({"choice": choice, "custom": custom}));
        app.render();
    } else if sid == "idp-rule" || sid == "idp-try" || sid == "idp-stage" || sid == "idp-migrate" {
        let Some(extra) = data(app) else { return true };
        let Some(p) = provider(&extra) else { return true };
        let r = row.max(0) as usize;
        let (mut d, fields) = match sid {
            "idp-rule" => {
                let d = rule_draft(&p, &extra["hints"]);
                let f = rule_fields(&p, &extra, &d);
                (d, f)
            }
            "idp-try" => {
                let d = state().try_it;
                let d = if d.is_object() { d } else { json!({"user": "", "values": []}) };
                let f = try_fields(&extra, &d);
                (d, f)
            }
            "idp-stage" => (stage_draft(), stage_fields(is_directory(&s(&p, "kind")))),
            _ => {
                let d = mig_draft(&p, list(&extra, "providers"));
                (d, mig_fields(&p, list(&extra, "providers")))
            }
        };
        let changed = match how {
            Change::Text(x) => draft::typed(&fields, &mut d, r, &x),
            Change::Tick => draft::ticked(&fields, &mut d, r),
            Change::Pick(i) => draft::picked(&fields, &mut d, r, i),
        };
        if changed {
            if sid == "idp-migrate" {
                d["preview"] = Value::Null;
            }
            edit(|st| match sid {
                "idp-rule" => st.rule = d,
                "idp-try" => st.try_it = d,
                "idp-stage" => st.stage = d,
                _ => st.mig = d,
            });
            app.render();
        }
    } else {
        return false;
    }
    true
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32) -> bool {
    if !sid.starts_with("idp-") && !id.starts_with("idp-") {
        return false;
    }
    if id == "toggle" {
        return change(app, sid, row, Change::Tick);
    }
    let Some(extra) = data(app) else { return true };
    let p = provider(&extra).unwrap_or(Value::Null);
    let pid = s(&p, "id").into_owned();
    let i = row.max(0) as usize;
    match (sid, id) {
        (_, "idp-cancel") => {
            edit(|st| st.open.clear());
            app.ops_tab(1);
        }
        (_, "idp-conn-save") => conn_save(app),
        (_, "idp-sync") => app.request("POST", provider_path(&pid, "/sync"), Some(json!({})), "Synchronized the directory."),
        (_, "idp-check") => {
            let Some(client) = app.client() else { return true };
            let path = provider_path(&pid, "/check");
            app.summary("Checking…");
            app.rt.spawn(async move {
                let r = client.call("POST", &path, &[], None).await;
                crate::on_ui(move |app, _| {
                    edit(|st| st.checks = r.unwrap_or_else(|e| json!({"error": crate::pages::explain(&e)})));
                    app.summary("");
                    app.render();
                });
            });
        }
        (_, "idp-test") | (_, "idp-test-staged") => {
            let staged = id == "idp-test-staged";
            if is_directory(&s(&p, "kind")) {
                if staged {
                    app.summary("Use Test Sign-In on Health & Diagnostics and tick Use the staged credentials.");
                } else {
                    app.open_form(directory_test_form(&p));
                }
                return true;
            }
            // The provider's sign-in page opens in the browser, which comes
            // back to Last Test.
            let Some(client) = app.client() else { return true };
            let path = provider_path(&pid, "/test");
            app.rt.spawn(async move {
                let r = client.call("POST", &path, &[], Some(json!({"staged": staged}))).await;
                crate::on_ui(move |app, _| match r {
                    Ok(v) if !s(&v, "url").is_empty() => {
                        let _ = wmi_desktop_platform::open_url(&s(&v, "url"));
                        app.summary("The test sign-in opened in the browser.");
                    }
                    Ok(_) => app.summary("No test address came back."),
                    Err(e) => app.summary(crate::pages::explain(&e)),
                });
            });
        }
        (_, "idp-source-save") => {
            let (_, _, claim) = source_choice(&p);
            let done =
                if claim.is_empty() { "Groups and roles are no longer read.".to_string() } else { format!("Groups and roles are now read from {claim}.") };
            edit(|st| st.source = Value::Null);
            save_provider(app, &p, |b| b["directory"]["groups"] = json!(claim), &done);
        }
        ("idp-rules", "toggle") => {}
        ("idp-rules", "cell-button") => {
            // Removing a rule stays in the browser.
            let _ = i;
            app.open_browser(&format!("/?provider={}#Identity%20%26%20access", crate::search::encode(&pid)));
        }
        (_, "idp-rule-add") => rule_add(app),
        (_, "idp-rule-operator") => {
            let d = rule_draft(&p, &extra["hints"]);
            let mut d = d;
            d["access"] = json!("instance:operator");
            edit(|st| st.rule = d);
            app.render();
        }
        (_, "idp-try-run") => try_run(app),
        (_, "idp-pol-save") => policy_save(app),
        (_, "idp-renames-preview") => renames_run(app, false),
        (_, "idp-renames-run") => renames_run(app, true),
        (_, "idp-promote") => app.open_form(confirm_form(&p, true)),
        (_, "idp-restore") => app.open_form(confirm_form(&p, false)),
        // Discarding staged credentials deletes them: in the browser.
        (_, "idp-discard") => app.open_browser(&format!("/?provider={}#Identity%20%26%20access", crate::search::encode(&pid))),
        (_, "idp-stage-run") => {
            let d = stage_draft();
            let body = json!({
                "clientSecret": s(&d, "clientSecret"),
                "bindPassword": s(&d, "bindPassword"),
                "ca": list(&d, "ca").iter().filter_map(Value::as_str).collect::<Vec<_>>().join("\n"),
            });
            edit(|st| st.stage = Value::Null);
            app.request("PUT", provider_path(&pid, "/rotation"), Some(body), "Staged. Test a sign-in with the staged credentials, then promote them.");
        }
        (_, "idp-mig-preview") => mig_run(app, false),
        (_, "idp-mig-run") => mig_run(app, true),
        ("idp-mig-history", "cell-button") => {
            if let Some(m) = list(&extra, "migrations").get(i) {
                app.open_form(rollback_form(m, &p));
            }
        }
        _ => {}
    }
    true
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) -> bool {
    if !sid.starts_with("idp-") {
        return false;
    }
    let row: i32 = id.trim_start_matches("row-").parse().unwrap_or(-1);
    change(app, sid, row, Change::Pick(i.max(0) as usize))
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) -> bool {
    if !sid.starts_with("idp-") {
        return false;
    }
    change(app, sid, row, Change::Text(text.to_string()))
}

/// The crumbs go back to the providers.
pub fn crumb(app: &crate::App) -> bool {
    if !is_open() {
        return false;
    }
    edit(|st| st.open.clear());
    if let Some(ui) = app.ui.upgrade() {
        slint::ComponentHandle::global::<crate::AppState>(&ui).set_list_tab(1);
    }
    app.ops_tab(1);
    true
}

// ---- Demo ---------------------------------------------------------------------------

pub fn demo_extra(out: &mut Value) {
    // The first provider as Core describes one in full.
    if let Some(p) = out["providers"].get_mut(0) {
        p["clientId"] = json!("wemanageit");
        p["hasSecret"] = json!(true);
        p["hasCA"] = json!(false);
        p["version"] = json!(4);
        p["warnings"] = json!(["The client secret expires in 12 days."]);
        p["directory"] = json!({"groups": "groups"});
        p["signup"] = json!({"open": false, "reason": "Invitation only: self-signup is off for this provider"});
        p["policy"] = json!({"default": true, "order": 0, "icon": "", "domains": ["example.com"], "provisioning": "invite", "approval": "", "tenantClaim": "", "tenants": [],
            "usernameClaim": "", "emailClaim": "", "syncProfile": true, "enforceRoles": ["admin"], "enforceWorkspaces": [], "maxRole": "", "entitlementHours": 0,
            "requireMapping": false, "secretExpires": "2026-12-05", "trustMfa": true, "mfaValues": ["mfa"], "phishingResistantValues": [], "maxAuthAgeMinutes": 0, "reauthHours": 0, "guests": false});
        p["health"]["test"] = json!({"ok": true, "at": "2026-11-20T09:00:00Z", "by": "kyle", "subject": "4f1c9a2e", "groupsComplete": true, "groups": ["ops", "media"],
            "account": {"username": "kyle", "usernameClaim": "preferred_username", "email": "kyle@example.com", "emailClaim": "email"},
            "mapping": {"role": "operator", "workspaces": {"w1": "operator"}}, "claims": [{"name": "email", "type": "string", "value": "k…@example.com"}]});
    }
    out["workspaces"] = json!([{"id": "w1", "name": "Media"}, {"id": "w2", "name": "Payments"}]);
    out["hints"] = json!({
        "groupsClaim": "groups",
        "claims": [
            {"claim": "groups", "values": [{"value": "wemanageit_admin", "people": 2}, {"value": "platform", "people": 6}], "looksLikeIds": false},
            {"claim": "roles", "values": [{"value": "ops", "people": 3}], "looksLikeIds": false}
        ],
        "recent": [{"userId": "u2", "username": "kyle", "lastLogin": null}],
        "incomplete": 1, "unread": 2, "sampled": 12
    });
    out["mappings"] = json!([
        {"id": "m1", "effect": "allow", "group": "wemanageit_admin", "target": "instance", "role": "admin", "status": "active"},
        {"id": "m2", "effect": "allow", "group": "platform", "target": "workspace:w1", "targetName": "Media", "role": "operator", "status": "pending"}
    ]);
    out["teams"] = json!([{"id": "grp1", "name": "Platform"}, {"id": "grp2", "name": "Media team"}]);
    out["users"] = json!([{"id": "u1", "username": "kim", "role": "admin", "status": "active"}, {"id": "u2", "username": "kyle", "role": "operator", "status": "active"}, {"id": "u3", "username": "sam", "role": "viewer", "status": "pending"}]);
    out["migrations"] = json!([{"id": "mg1", "target": "Okta", "items": [{}, {}], "createdBy": "kyle", "createdAt": "2026-10-02T10:00:00Z"}]);
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_rules_as_the_web() {
        assert_eq!(simple_rule(&json!({"effect": "allow", "group": "ops"})), Some((String::new(), "ops".into())));
        assert_eq!(
            simple_rule(&json!({"effect": "allow", "conditions": [{"claim": "roles", "op": "contains", "values": ["x"]}]})),
            Some(("roles".into(), "x".into()))
        );
        assert_eq!(simple_rule(&json!({"effect": "deny", "group": "ops"})), None);
        let ws = vec![json!({"id": "w1", "name": "Platform"})];
        assert_eq!(access_words(&json!({"target": "workspace:w1", "role": "operator"}), &ws), "Platform: workspace operator");
        assert_eq!(access_words(&json!({"target": "instance", "role": "admin"}), &ws), "Administrator");
        let plan = mig_plan(&json!({"target": "p2", "transfer": true, "people": ["kyle sub-1", "", "nobody x y"]}), &[json!({"id": "u1", "username": "kyle"})]);
        assert_eq!(plan["items"], json!([{"userId": "u1", "subject": "sub-1"}, {"userId": "nobody", "subject": "x y"}]));
        let d = template_draft("ad");
        assert_eq!(d["directory"]["idAttribute"], "objectGUID");
        assert_eq!(conn_sections(&d).iter().map(|x| x.1).collect::<Vec<_>>(), vec!["Provider", "Directory Search", "Groups", "Trust"]);
    }
}
