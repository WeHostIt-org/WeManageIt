//! Integrations forms: what the web's Integrations pages add and edit.

use serde_json::Value;

use super::{Field, Form, Kind, Look};
use crate::operations::catalog::urlencode;
use crate::{on_ui, App};

pub static LOOKS: &[Look] = &[Look {
    slug: "registries",
    tab: 0,
    add: Some(("rg-add", "Add Registry")),
    empty: None,
    side: Some((
        "Add a Registry",
        "Store credentials for Docker Hub, GitHub, GitLab, Quay, Google, Azure, Amazon ECR or your own registry. Pulls of matching images use them automatically.",
    )),
    edit: Some("rg-edit"),
}];

/// Opens the form a button names; false when it is not one of these.
pub fn open(app: &App, id: &str, item: Option<&Value>) -> bool {
    match id {
        "rg-add" => registry(app, None),
        "rg-edit" => registry(app, item.cloned()),
        _ => return false,
    }
    true
}

/// A form with sample choices for `--demo`.
pub fn demo(id: &str, item: Option<&Value>) -> Option<Form> {
    let groups = serde_json::json!([{"id": "g1", "name": "Edge"}, {"id": "g2", "name": "Home"}]);
    let envs = serde_json::json!([{"id": "e1", "name": "nas-01"}, {"id": "e2", "name": "pi-garage"}, {"id": "e3", "name": "vps-fra"}]);
    match id {
        "rg-add" => Some(registry_form(None, &groups, &envs)),
        "rg-edit" => {
            let mut f = registry_form(item, &groups, &envs);
            (f.adjust)(&mut f);
            f.fill(item?, REGISTRY_INPUT);
            f.load = None;
            Some(f)
        }
        _ => None,
    }
}

/// A button beside Save.
pub fn button(app: &App, id: &str) {
    if id == "rg-form-test" {
        let path = app.form.borrow().as_ref().filter(|f| f.method == "PUT").map(|f| format!("{}/test", f.path));
        match path {
            Some(p) => app.form_call("POST", p, None, |v| v["message"].as_str().unwrap_or("Signed in to the registry.").to_string()),
            None => app.summary("Save the registry first."),
        }
    }
}

// ---- Registries ------------------------------------------------------------------

/// (key, label, fixed address, placeholder, user label, secret label, fixed user name)
type Preset = (&'static str, &'static str, bool, &'static str, &'static str, &'static str, &'static str);

const PROVIDERS: &[Preset] = &[
    ("dockerhub", "Docker Hub", true, "docker.io", "Docker ID", "Personal access token", ""),
    ("ghcr", "GitHub Container Registry", true, "ghcr.io", "GitHub user name", "Personal access token with read:packages", ""),
    ("gitlab", "GitLab", false, "registry.gitlab.com", "User name or deploy token user", "Access token or deploy token", ""),
    ("quay", "Quay.io", true, "quay.io", "User or robot account", "Password or robot token", ""),
    ("google", "Google Artifact Registry", false, "europe-docker.pkg.dev", "User name", "Service account JSON key", "_json_key"),
    ("azure", "Azure Container Registry", false, "myregistry.azurecr.io", "Service principal ID or admin user", "Password", ""),
    ("ecr", "Amazon ECR", false, "123456789012.dkr.ecr.eu-west-1.amazonaws.com", "Access key ID", "Secret access key", ""),
    ("custom", "Other / self-hosted", false, "registry.example.com:5000", "User name", "Password or token", ""),
];

const REGISTRY_INPUT: &[&str] = &["name", "provider", "address", "username", "secretFile", "environmentIds", "groupIds", "version"];

/// Reads the groups and environments the registry may be limited to, then
/// opens its form (a new one when `item` is None).
fn registry(app: &App, item: Option<Value>) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let groups = client.call("GET", "/api/fleets/groups", &[], None).await.unwrap_or(Value::Null);
        let envs = client.call("GET", "/api/environments", &[], None).await.unwrap_or(Value::Null);
        on_ui(move |app, _| app.open_form(registry_form(item.as_ref(), &groups, &envs)));
    });
}

fn named(v: &Value, suffix: &str) -> Vec<(String, String)> {
    let list = v.as_array().or_else(|| v["items"].as_array()).cloned().unwrap_or_default();
    list.iter()
        .filter_map(|x| {
            let id = x["id"].as_str()?.to_string();
            let name = x["name"].as_str().unwrap_or(&id).to_string();
            Some((id, format!("{name}{suffix}")))
        })
        .collect()
}

pub fn registry_form(item: Option<&Value>, groups: &Value, envs: &Value) -> Form {
    let providers: Vec<(String, String)> = PROVIDERS.iter().map(|p| (p.0.to_string(), p.1.to_string())).collect();
    let fields = vec![
        Field::new("provider", "Provider", Kind::Select(providers)),
        // The provider last applied (hidden, not sent): a new choice resets
        // the address and user name.
        Field { hidden: true, ..Field::text("provider", "_last") },
        Field::text("name", "Name").required(),
        Field::text("address", "Registry address").required().hint("Host name and optional port, as it appears in image names.").value("docker.io"),
        Field::text("username", "User").required(),
        Field::new("", "Secret", Kind::Choice(vec![("store".into(), "Store Encrypted".into()), ("file".into(), "Read From a File on Core".into())])),
        Field::text("secretFile", "Secret file")
            .required()
            .placeholder("/run/secrets/registry_token")
            .hint("Absolute path on Core, such as a Docker secret. It is read each time the registry is used and never shown."),
        Field::new("secret", "Password or token", Kind::Secret).required(),
        Field::new("", "Use For", Kind::Note).hint(
            "Leave every environment and group unchecked to use these credentials everywhere. A registry limited to an environment takes priority there, then one limited to a group the environment belongs to.",
        ),
        Field::new("groupIds", "", Kind::Checks(named(groups, " (group)"))),
        Field::new("environmentIds", "", Kind::Checks(named(envs, ""))),
        Field::new("ca", "CA certificate (optional)", Kind::Multi),
    ];
    let mut f = match item {
        Some(r) => {
            let id = r["id"].as_str().unwrap_or_default();
            let mut f = Form::new("rg-edit", r["name"].as_str().unwrap_or("Registry"), "PUT", format!("/api/registries/{}", urlencode(id)), fields);
            f.load = Some(("/api/registries".into(), REGISTRY_INPUT.to_vec()));
            f.buttons = vec![("rg-form-test", "Test Connection".into())];
            f
        }
        None => Form::new("rg-add", "Add Registry", "POST", "/api/registries", fields),
    };
    f.inline = true;
    f.stay = true;
    f.done = "Registry saved.".into();
    f.adjust = registry_adjust;
    f.shape = registry_shape;
    f
}

fn preset(key: &str) -> &'static Preset {
    PROVIDERS.iter().find(|p| p.0 == key).unwrap_or(&PROVIDERS[PROVIDERS.len() - 1])
}

fn registry_adjust(f: &mut Form) {
    let provider = f.get("provider").map(|x| x.choice().to_string()).unwrap_or_default();
    let p = preset(&provider);
    let last = f.fields.iter().find(|x| x.label == "_last").map(|x| x.value.clone()).unwrap_or_default();
    if !last.is_empty() && last != provider {
        // A new provider: its fixed address, and its user name when it has one.
        let address = if p.2 { p.3.to_string() } else { String::new() };
        if let Some(a) = f.field("address") {
            a.value = address;
        }
        if let Some(u) = f.field("username") {
            if !p.6.is_empty() {
                u.value = p.6.into();
            } else if u.value == "_json_key" {
                u.value.clear();
            }
        }
    }
    if let Some(x) = f.fields.iter_mut().find(|x| x.label == "_last") {
        x.value = provider.clone();
    }
    // Once the record is read: a stored secret file means the file choice.
    let read = f.record.is_object() && f.fields.iter().any(|x| x.label == "_last" && !x.on);
    if read {
        let file = f.record["secretFile"].as_str().is_some_and(|s| !s.is_empty());
        if let Some(x) = f.fields.iter_mut().find(|x| x.label == "_last") {
            x.on = true;
        }
        if let Some(c) = f.fields.iter_mut().find(|x| x.label == "Secret") {
            c.chosen = usize::from(file);
        }
    }
    let from_file = f.get("Secret").is_some_and(|x| x.chosen == 1);
    let has_secret = f.record["hasSecret"].as_bool() == Some(true);
    let has_ca = f.record["hasCA"].as_bool() == Some(true);
    let editing = f.editing;
    if let Some(a) = f.field("address") {
        a.disabled = p.2;
        a.placeholder = p.3.into();
    }
    if let Some(u) = f.field("username") {
        u.label = p.4.into();
    }
    if let Some(s) = f.fields.iter_mut().find(|x| x.label == "Secret") {
        s.hint = p.5.into();
    }
    if let Some(x) = f.field("secretFile") {
        x.hidden = !from_file;
    }
    if let Some(s) = f.field("secret") {
        s.hidden = from_file;
        s.kind = if provider == "google" { Kind::Multi } else { Kind::Secret };
        s.required = !editing;
        s.hint = if editing && has_secret { "Stored. Leave empty to keep it.".into() } else { "Stored encrypted and never shown again.".into() };
    }
    if let Some(c) = f.field("ca") {
        c.hidden = provider != "custom";
        c.hint = if has_ca {
            "Stored. Paste a new PEM to replace it. Docker engines must trust it separately.".into()
        } else {
            "PEM, for browsing a registry with a private certificate authority from Core. Docker engines must trust it separately.".into()
        };
    }
}

fn registry_shape(f: &Form, b: &mut Value) {
    let Some(o) = b.as_object_mut() else { return };
    let from_file = f.get("Secret").map(|x| x.chosen == 1).unwrap_or(false);
    if !from_file {
        o.insert("secretFile".into(), "".into());
    }
    let secret = f.get("secret").map(|x| x.value.clone()).unwrap_or_default();
    if from_file || secret.is_empty() {
        o.remove("secret");
    } else {
        o.insert("secret".into(), secret.into());
    }
    let ca = f.get("ca").map(|x| x.value.trim().to_string()).unwrap_or_default();
    if ca.is_empty() || f.get("ca").is_some_and(|x| x.hidden) {
        o.remove("ca");
    }
    // The fixed address is sent although the field is disabled.
    if let Some(a) = f.get("address") {
        o.insert("address".into(), a.value.clone().into());
    }
    if !o.contains_key("version") {
        o.insert("version".into(), 0.into());
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn envs() -> (Value, Value) {
        (json!([{"id": "g1", "name": "Edge"}]), json!([{"id": "e1", "name": "nas-01"}]))
    }

    #[test]
    fn a_new_registry_sends_what_core_takes() {
        let (g, e) = envs();
        let mut f = registry_form(None, &g, &e);
        (f.adjust)(&mut f);
        f.field("name").unwrap().value = "Hub".into();
        f.field("username").unwrap().value = "me".into();
        f.field("secret").unwrap().value = "tok".into();
        f.field("environmentIds").unwrap().picked = vec![true];
        assert!(f.check(), "{:?}", f.fields.iter().map(|x| &x.error).collect::<Vec<_>>());
        assert_eq!(
            f.body(),
            json!({"provider": "dockerhub", "name": "Hub", "address": "docker.io", "username": "me", "secret": "tok", "secretFile": "", "groupIds": [], "environmentIds": ["e1"], "version": 0})
        );
    }

    #[test]
    fn a_provider_sets_its_address_and_fields() {
        let (g, e) = envs();
        let mut f = registry_form(None, &g, &e);
        (f.adjust)(&mut f);
        f.field("provider").unwrap().choose("google");
        (f.adjust)(&mut f);
        assert_eq!(f.get("username").unwrap().value, "_json_key");
        assert_eq!(f.get("address").unwrap().value, "", "a provider without a fixed address asks for one");
        assert!(!f.get("address").unwrap().disabled);
        assert_eq!(f.get("secret").unwrap().kind, Kind::Multi);
        assert!(f.get("ca").unwrap().hidden);
        f.field("provider").unwrap().choose("custom");
        (f.adjust)(&mut f);
        assert!(!f.get("ca").unwrap().hidden);
        assert_eq!(f.get("username").unwrap().value, "", "the Google user name goes");
    }

    #[test]
    fn editing_keeps_the_stored_secret() {
        let (g, e) = envs();
        let item = json!({"id": "r1", "name": "Quay"});
        let mut f = registry_form(Some(&item), &g, &e);
        (f.adjust)(&mut f);
        let record = json!({"id": "r1", "name": "Quay", "provider": "quay", "address": "quay.io", "username": "bot", "hasSecret": true, "secretFile": "", "environmentIds": [], "groupIds": ["g1"], "version": 4, "updatedAt": "x"});
        f.fill(&record, REGISTRY_INPUT);
        assert_eq!(f.get("address").unwrap().value, "quay.io", "filling is not a provider change");
        assert!(f.check());
        let b = f.body();
        assert!(b.get("secret").is_none());
        assert_eq!(b["groupIds"], json!(["g1"]));
        assert_eq!(b["version"], 4);
        assert!(b.get("updatedAt").is_none());
    }

    #[test]
    fn a_secret_file_replaces_the_secret() {
        let (g, e) = envs();
        let mut f = registry_form(None, &g, &e);
        (f.adjust)(&mut f);
        f.fields.iter_mut().find(|x| x.label == "Secret").unwrap().chosen = 1;
        (f.adjust)(&mut f);
        assert!(f.get("secret").unwrap().hidden && !f.get("secretFile").unwrap().hidden);
        f.field("name").unwrap().value = "n".into();
        f.field("username").unwrap().value = "u".into();
        f.field("secretFile").unwrap().value = "/run/secrets/x".into();
        assert!(f.check());
        let b = f.body();
        assert_eq!(b["secretFile"], "/run/secrets/x");
        assert!(b.get("secret").is_none());
    }
}
