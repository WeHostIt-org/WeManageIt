//! Identity & Access › Provisioning, as the web's: the SCIM connectors
//! (New Connector, Edit, Compare, New Token, its token shown once).
//! Removing a connector stays in the browser.

use serde_json::{json, Value};

use super::catalog::{list, n, s};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{act, one, row, sec, t, table, Cx};

pub async fn extra(client: &wemanageit::Client, out: &mut Value) {
    out["scim"] = client.call("GET", "/api/iam/scim", &[], None).await.unwrap_or(Value::Null);
    out["origin"] = json!(client.base_url().trim_end_matches('/'));
}

const REFRESH: &str = "M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8 M21 3v5h-5 M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16 M8 16H3v5";

pub fn bands(extra: &Value) -> Vec<crate::KBand> {
    let rows = list(extra, "scim")
        .iter()
        .map(|c| {
            let mut name = t(s(c, "name").into_owned()).bold();
            let mut how = if s(c, "provider").is_empty() { "No sign-in provider".to_string() } else { format!("Signs in with {}", s(c, "provider")) };
            if !s(c, "identityClaim").is_empty() {
                how += &format!(", linked by {}", s(c, "identityClaim"));
            }
            name.sub = format!("{how} · deactivation {}s", s(c, "deprovision")).into();
            let state = if c["enabled"].as_bool() != Some(true) {
                t("off").tone(4)
            } else if !s(c, "lastError").is_empty() {
                t(s(c, "lastError").into_owned()).tone(2)
            } else if s(c, "lastUsed").is_empty() {
                t("waiting").tone(1)
            } else {
                t(format!("used {}", crate::rows::local_time(&s(c, "lastUsed"), wmi_desktop_platform::utc_offset_minutes() as i64))).tone(1)
            };
            let mut b = t("");
            b.button = "Compare".into();
            b.button2 = "New Token".into();
            b.plain2 = true;
            b.lead2 = REFRESH.into();
            let mut e = t("");
            e.button = "Edit".into();
            e.button2 = "Remove".into();
            row(vec![name, t(format!("{} accounts, {} groups", n(c, "users"), n(c, "groups"))), state, b, e])
        })
        .collect();
    let mut k = table(sec("idscim", 0, "SCIM Provisioning"), &["CONNECTOR", "MANAGES", "STATE", "", ""], &[0.25, 0.13, 0.22, 0.24, 0.16], rows);
    k.meta = "Identity providers create, update, deactivate and group accounts through SCIM 2.0.".into();
    k.note = format!("Tenant URL: {}/scim/v2. Each connector sees only the accounts and groups it created.", s(extra, "origin")).into();
    k.actions = super::model(vec![crate::kube::plus(act("idscim-new", "New Connector", false))]);
    vec![one(k)]
}

// ---- Connector dialog -----------------------------------------------------------------

pub fn connector_form(c: Option<&Value>, providers: &[Value]) -> Form {
    let c = c.cloned().unwrap_or(Value::Null);
    let id = s(&c, "id").into_owned();
    let mut options = vec![(String::new(), "None".to_string())];
    options.extend(providers.iter().map(|p| (s(p, "id").into_owned(), s(p, "name").into_owned())));
    let mut provider = F::new("providerId", "Sign-in provider", FK::Select(options)).hint("The provider these accounts sign in with");
    provider.choose(&s(&c, "providerId"));
    let mut deprovision = F::new(
        "deprovision",
        "When the provider deactivates or deletes an account",
        FK::Select(vec![
            ("suspend".into(), "Suspend it (reactivation lifts it)".into()),
            ("offboard".into(), "Offboard it (only an administrator can reactivate)".into()),
        ]),
    );
    let how = s(&c, "deprovision");
    deprovision.choose(if how.is_empty() { "suspend" } else { &how });
    let mut enabled = F::new("enabled", "Enabled", FK::Check);
    enabled.on = c["enabled"].as_bool() != Some(false);
    let fields = vec![
        F::text("name", "Name").value(&s(&c, "name")).required(),
        provider,
        F::text("identityClaim", "Identity claim (optional)")
            .value(&s(&c, "identityClaim"))
            .hint("The provider's claim that carries the SCIM externalId, such as oid for Entra ID. Links a provisioned account at its first sign-in."),
        deprovision,
        enabled,
    ];
    let (method, path) = if id.is_empty() { ("POST", "/api/iam/scim".to_string()) } else { ("PUT", wemanageit::path("/api/iam/scim/{id}", &[("id", &id)])) };
    let mut f =
        Form::new("idscim-connector", &if id.is_empty() { "New SCIM Connector".to_string() } else { format!("Edit {}", s(&c, "name")) }, method, path, fields);
    f.editing = false;
    f.submit = "Save Connector".into();
    f.done = "Connector saved.".into();
    f.base = json!({"version": n(&c, "version")});
    // A new connector's token comes back once.
    f.reveal = Some(crate::forms::Reveal { pointer: "/token", title: "Copy the Secret Token Now", note: "It is not shown again." });
    f
}

/// New Token asks first, as the web's: the provider must be given the new one.
pub fn token_form(c: &Value) -> Form {
    let mut f = Form::new(
        "idscim-token",
        &format!("New Token for {}", s(c, "name")),
        "POST",
        format!("{}/token", wemanageit::path("/api/iam/scim/{id}", &[("id", &s(c, "id"))])),
        vec![],
    );
    f.intro = format!("Replace {}'s token? The provider must be given the new one.", s(c, "name"));
    f.submit = "New Token".into();
    f.done = "Token replaced.".into();
    f.reveal = Some(crate::forms::Reveal { pointer: "/token", title: "Copy the Secret Token Now", note: "It is not shown again." });
    f
}

/// What Compare shows: accounts by state, groups, and any drift.
pub fn report_form(c: &Value, r: &Value) -> Form {
    let users =
        r["users"].as_object().map(|o| o.iter().map(|(k, v)| format!("{} {k}", v.as_i64().unwrap_or(0))).collect::<Vec<_>>().join(", ")).unwrap_or_default();
    let mut words = format!("Accounts: {}. Groups: {}.", if users.is_empty() { "none".into() } else { users }, n(r, "groups"));
    let drift = list(r, "drift");
    if drift.is_empty() {
        words += "\n\nEverything matches what the provider last sent.";
    } else {
        for d in drift {
            words += &format!("\n• {}", d.as_str().unwrap_or(""));
        }
    }
    let mut f = Form::new("idscim-report", &format!("{} Compared", s(c, "name")), "GET", "", vec![]);
    f.intro = words;
    f.submit = String::new();
    f.cancel = "Close".into();
    f
}

fn open_report(app: &crate::App, c: Value) {
    let Some(client) = app.client() else { return };
    let path = format!("{}/report", wemanageit::path("/api/iam/scim/{id}", &[("id", &s(&c, "id"))]));
    app.rt.spawn(async move {
        let r = client.call("GET", &path, &[], None).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => app.open_form(report_form(&c, &v)),
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

// ---- Events ---------------------------------------------------------------------------

pub fn panel_act(app: &crate::App, extra: &Value, sid: &str, id: &str, row: i32, item: i32) -> bool {
    if !sid.starts_with("idscim") && !id.starts_with("idscim") {
        return false;
    }
    let providers = list(extra, "providers");
    if id == "idscim-new" {
        app.open_form(connector_form(None, providers));
        return true;
    }
    let Some(c) = list(extra, "scim").get(row.max(0) as usize).cloned() else { return true };
    // Column 3 holds Compare and New Token; column 4 Edit and Remove.
    match (id, item) {
        ("cell-button", 3) => open_report(app, c),
        ("cell-button2", 3) => app.open_form(token_form(&c)),
        ("cell-button", 4) => app.open_form(connector_form(Some(&c), providers)),
        // Removing a connector stays in the browser.
        ("cell-button2", 4) => app.open_browser("/#Identity%20%26%20access?tab=scim"),
        _ => {}
    }
    true
}

// ---- Demo -----------------------------------------------------------------------------

pub fn demo_extra(out: &mut Value) {
    out["origin"] = json!("https://core.example.com");
    out["scim"] = json!([
        {"id": "sc1", "name": "Entra ID", "providerId": "p1", "provider": "Example SSO", "identityClaim": "oid", "deprovision": "suspend", "enabled": true,
         "lastUsed": "2026-11-20T09:00:00Z", "lastError": "", "users": 42, "groups": 6, "version": 3},
        {"id": "sc2", "name": "Okta staging", "providerId": "", "provider": "", "identityClaim": "", "deprovision": "offboard", "enabled": false,
         "lastUsed": null, "lastError": "", "users": 0, "groups": 0, "version": 1}
    ]);
}

pub fn demo_report() -> Value {
    json!({"users": {"active": 40, "suspended": 2}, "groups": 6, "drift": ["kim: Core has role operator, the provider sent viewer"]})
}
