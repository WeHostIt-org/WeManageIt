//! Integrations forms: what the web's Integrations pages add and edit.

use serde_json::Value;

use super::{Field, Form, Kind, Look, BASE};
use crate::operations::catalog::urlencode;
use crate::{on_ui, App};

pub static LOOKS: &[Look] = &[
    // A column of cards, with the editor (or its empty panel) beside it.
    Look {
        slug: "registries",
        add: Some(("rg-add", "Add Registry")),
        side: Some((
            "Add a Registry",
            "Store credentials for Docker Hub, GitHub, GitLab, Quay, Google, Azure, Amazon ECR or your own registry. Pulls of matching images use them automatically.",
        )),
        edit: Some("rg-edit"),
        cards: true,
        per_row: 1,
        card_width: 260.0,
        card: Some(crate::operations::registries::card),
        ..BASE
    },
    // Two large cards to a row, each with its own buttons.
    Look {
        slug: "git",
        card: Some(crate::operations::gitrepos::card),
        add: Some(("gr-add", "Add Repository")),
        empty: Some((
            "Connect Your First Repository",
            "Add public or private repositories from any supported HTTPS Git server. Each repository can use its own account and deployment target.",
        )),
        cards: true,
        per_row: 2,
        buttons: true,
        side_off: true,
        ..BASE
    },
    Look {
        slug: "git",
        tab: 1,
        bare: true,
        add: Some(("ga-add", "Add Account")),
        empty: Some(("Keep Credentials Organized", "Save separate accounts for different providers, servers or teams. Tokens are encrypted and never included in account listings.")),
        cards: true,
        per_row: 2,
        buttons: true,
        side_off: true,
        ..BASE
    },
    // A plain list: name, repository and branch, state, then its buttons.
    Look {
        slug: "webhooks",
        card: Some(crate::operations::gitwebhooks::card),
        add: Some(("wh-add", "New Webhook")),
        empty: Some((
            "Connect a Push to an Action",
            "Save a repository, then create a webhook for its branch. Each push then fetches, deploys, refreshes or runs what you choose.",
        )),
        cards: true,
        per_row: 1,
        flat: true,
        buttons: true,
        side_off: true,
        ..BASE
    },
    // A plain list of names with Edit, and the New Shared Value form under it.
    Look {
        slug: "shared-configuration",
        card: Some(crate::operations::sharedconfig::card),
        cards: true,
        per_row: 1,
        card_width: 960.0,
        flat: true,
        buttons: true,
        side_off: true,
        place: 1,
        start: Some("sv-add"),
        ..BASE
    },
    Look {
        slug: "shared-configuration",
        tab: 1,
        bare: true,
        add: Some(("sb-add", "Add Backend")),
        empty: Some((
            "No Secret Backends",
            "Add OpenBao, HashiCorp Vault, Azure Key Vault or AWS Secrets Manager to keep secrets where they already live; connection resources read them for each run and never store them.",
        )),
        cards: true,
        per_row: 1,
        card_width: 960.0,
        flat: true,
        buttons: true,
        side_off: true,
        ..BASE
    },
    // The web's search, navigation down the left, and plugin cards.
    Look {
        slug: "marketplace",
        card: Some(crate::operations::marketplace::card),
        cards: true,
        per_row: 3,
        card_width: 300.0,
        buttons: true,
        side_off: true,
        tabs_side: true,
        filter: Some("Search names, descriptions and keywords"),
        ..BASE
    },
    Look {
        slug: "marketplace",
        tab: 1,
        bare: true,
        cards: true,
        per_row: 3,
        card_width: 300.0,
        buttons: true,
        side_off: true,
        tabs_side: true,
        filter: Some("Search names, descriptions and keywords"),
        ..BASE
    },
    Look {
        slug: "marketplace",
        tab: 2,
        bare: true,
        add: Some(("mk-catalog-add", "Add Catalog")),
        cards: true,
        per_row: 1,
        flat: true,
        buttons: true,
        side_off: true,
        tabs_side: true,
        filter: Some("Search names, descriptions and keywords"),
        ..BASE
    },
    Look {
        slug: "marketplace",
        tab: 3,
        bare: true,
        cards: true,
        per_row: 3,
        card_width: 300.0,
        buttons: true,
        side_off: true,
        tabs_side: true,
        filter: Some("Search names, descriptions and keywords"),
        ..BASE
    },
    // The Read a Source form on the page, past imports under it.
    Look {
        slug: "import",
        bare: true,
        cards: true,
        per_row: 1,
        flat: true,
        buttons: true,
        side_off: true,
        place: 2,
        start: Some("im-start"),
        ..BASE
    },
];

/// Opens the form a button names; false when it is not one of these.
pub fn open(app: &App, id: &str, item: Option<&Value>) -> bool {
    match id {
        "rg-add" => registry(app, None),
        "rg-edit" => registry(app, item.cloned()),
        "gr-add" => repository(app, None),
        "gr-edit" => repository(app, item.cloned()),
        // Move Everything To Another Repository, and Merge Into the first
        // repository with the same remote (repomove.rs).
        "gr-move" | "gr-merge" => match item {
            Some(r) => {
                let target = if id == "gr-merge" { r["sameRemote"][0]["id"].as_str().unwrap_or_default().to_string() } else { String::new() };
                let from = (r["id"].as_str().unwrap_or_default().to_string(), r["name"].as_str().unwrap_or_default().to_string());
                app.repo_move_open(Some(from), vec![], target);
            }
            None => app.summary("Choose a repository first."),
        },
        "ga-add" => app.open_form(account_form(None)),
        "ga-edit" => app.open_form(account_form(item)),
        "wh-add" => webhook(app, None),
        "wh-edit" => webhook(app, item.cloned()),
        "sv-add" => app.open_form(shared_value_form(None)),
        "sv-edit" => app.open_form(shared_value_form(item)),
        "mk-install" => match item {
            Some(o) => plugin_review(app, o.clone()),
            None => app.summary("Choose a plugin first."),
        },
        "mk-catalog-add" => app.open_form(catalog_form()),
        "mk-area" => match item {
            Some(p) => app.open_form(area_form(p)),
            None => app.summary("Choose a plugin first."),
        },
        "mk-token" => match item {
            Some(c) => app.open_form(token_form(c)),
            None => app.summary("Choose a catalog first."),
        },
        "mk-addon-install" => match item {
            Some(a) => addon(app, a.clone()),
            None => app.summary("Choose an add-on first."),
        },
        "im-start" => app.open_form(import_form()),
        "im-map" | "im-apply" => match item.and_then(|p| p["id"].as_str()) {
            Some(plan) => import_plan(app, id == "im-map", plan.to_string()),
            None => app.summary("Choose an import first."),
        },
        "sb-add" => backend(app, None),
        "sb-edit" => backend(app, item.cloned()),
        "sb-test" => match item {
            Some(b) => app.open_form(test_read_form(b)),
            None => app.summary("Choose a backend first."),
        },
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
        "gr-add" => Some(repository_form(None, &serde_json::json!([{"id": "a1", "name": "GitHub", "address": "https://github.com"}]), &envs)),
        "ga-add" => Some(account_form(None)),
        "sv-add" => Some(shared_value_form(None)),
        "im-start" => Some(import_form()),
        "sb-add" => Some(backend_form(None, &serde_json::json!([{"id": "w1", "name": "Platform"}, {"id": "w2", "name": "Media"}]))),
        "wh-add" => Some(webhook_form(
            None,
            serde_json::json!({"repos": [{"id": "g1", "name": "media-stack"}], "stacks": [], "syncs": [], "procedures": [], "builds": [], "flows": [], "checkouts": []}),
        )),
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

/// A row's button that shows a secret once; true when it is one of these.
pub fn act(app: &App, id: &str, path: &str) -> bool {
    match id {
        "gr-secret" => app.reveal_call("POST", path.to_string(), "Webhook Setup — Copy the Secret Now", |v, origin| {
            let secret = v["secret"].as_str()?.to_string();
            let note = format!(
                "URL: {origin}{}\n\nConfigure JSON push events with this secret in your Git provider. Making a new secret stops the previous one. Use an externally reachable HTTPS address in production.",
                v["path"].as_str().unwrap_or_default()
            );
            Some((secret, note))
        }),
        "wh-secret" => app.reveal_call("POST", path.to_string(), "Configure Your Git Provider", |v, origin| {
            let secret = v["secret"].as_str()?.to_string();
            let note = format!(
                "Webhook URL: {origin}{}\n\nAdd a push webhook with this URL and secret at your Git provider. Copy the secret now: closing this dialog discards the only copy.",
                v["path"].as_str().unwrap_or_default()
            );
            Some((secret, note))
        }),
        _ => return false,
    }
    true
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
    // Server groups belong to Fleets; editions without it (WeSecureIt)
    // limit registries to environments only.
    let with_groups = crate::nav::serves_module("fleets");
    app.rt.spawn(async move {
        let groups = if with_groups { client.call("GET", "/api/fleets/groups", &[], None).await.unwrap_or(Value::Null) } else { Value::Null };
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
    let with_groups = crate::nav::serves_module("fleets");
    let use_for = if with_groups {
        "Leave every environment and group unchecked to use these credentials everywhere. A registry limited to an environment takes priority there, then one limited to a group the environment belongs to."
    } else {
        "Leave every environment unchecked to use these credentials everywhere. A registry limited to an environment takes priority there."
    };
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
        Field::new("", "Use For", Kind::Note).hint(use_for),
        Field { hidden: !with_groups, ..Field::new("groupIds", "", Kind::Checks(named(groups, " (group)"))) },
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

// ---- Git repositories and accounts -------------------------------------------

const REPO_INPUT: &[&str] = &[
    "name",
    "url",
    "provider",
    "accountId",
    "branch",
    "commit",
    "composePath",
    "environmentId",
    "project",
    "webhook",
    "autoDeploy",
    "repositoryFiles",
    "version",
];
const ACCOUNT_INPUT: &[&str] = &["name", "address", "username", "kind", "api", "appId", "installationId", "projectId"];

/// Reads the accounts and environments a repository can use, then opens
/// its form.
fn repository(app: &App, item: Option<Value>) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let accounts = client.call("GET", "/api/git/accounts", &[], None).await.unwrap_or(Value::Null);
        let envs = client.call("GET", "/api/environments", &[], None).await.unwrap_or(Value::Null);
        on_ui(move |app, _| app.open_form(repository_form(item.as_ref(), &accounts, &envs)));
    });
}

fn options(first: (&str, &str), v: &Value, label: fn(&Value) -> String) -> Vec<(String, String)> {
    let list = v.as_array().or_else(|| v["items"].as_array()).cloned().unwrap_or_default();
    std::iter::once((first.0.to_string(), first.1.to_string())).chain(list.iter().filter_map(|x| Some((x["id"].as_str()?.to_string(), label(x))))).collect()
}

/// `git+error` in the demo: Add Repository after a save that failed, a
/// required field left empty and Core's sentence placed under the field it
/// names.
pub fn demo_error() -> Form {
    let mut f = repository_form(None, &Value::Null, &Value::Null);
    if let Some(x) = f.field("url") {
        x.value = "git@git.example.org:team/services.git".into();
    }
    f.check();
    f.place_error("Repository URL must start with https://.".into());
    f
}

pub fn repository_form(item: Option<&Value>, accounts: &Value, envs: &Value) -> Form {
    let providers = ["gitlab", "github", "gitea", "forgejo", "bitbucket", "generic"].iter().map(|p| (p.to_string(), p.to_string())).collect();
    let accounts = options(("", "Public repository — no account"), accounts, |a| {
        format!("{} · {}", a["name"].as_str().unwrap_or_default(), a["address"].as_str().unwrap_or_default())
    });
    let envs = options(("", "Sync only"), envs, |e| e["name"].as_str().unwrap_or_default().to_string());
    // Only a synced repository has a snapshot to lose.
    let synced = item.is_some_and(|r| !r["lastCommit"].as_str().unwrap_or_default().is_empty());
    let fields = vec![
        Field::text("name", "Repository name").required().placeholder("Production services"),
        Field::new("provider", "Provider", Kind::Select(providers)),
        Field::text("url", "Repository URL").required().placeholder("https://git.example.org/team/services.git").hint("Direct HTTPS clone URL. Embedded credentials, SSH URLs and redirects are not supported."),
        Field::new("accountId", "Git account", Kind::Select(accounts)),
        Field::text("branch", "Branch").required().value("main").hint("Short branch name, for example main or release/stable."),
        Field::text("commit", "Pinned commit").hint("Optional full 40-character SHA. A pin overrides the branch and ignores push webhooks."),
        Field::text("composePath", "Compose file path").placeholder("compose.yaml").hint(
            "Optional repository-relative file, for example deploy/compose.yaml. On its own it must be self-contained and image-based; deploy with the repository's files (below) for relative build contexts, .env and companion files. For several Compose files, an environment, webhooks and image updates, use a Git Stack.",
        ),
        Field::new("environmentId", "Deployment environment", Kind::Select(envs)),
        Field::text("project", "Compose project name").placeholder("my-services"),
        Field::new("repositoryFiles", "Deploy with the repository's files", Kind::Check).hint(
            "Keeps the commit's files in a project directory on the Server, so relative bind mounts, env_file, configs, includes and build contexts work. Needs a server whose agent runs with -projects, or Core's local engine. Files the containers create there are kept between deploys.",
        ),
        Field::new("webhook", "Enable push webhooks", Kind::Check)
            .hint("GitHub, GitLab, Gitea and Forgejo push events only. After saving, make a webhook secret from the repository and configure it with your provider."),
        Field::new("autoDeploy", "Automatically deploy matching pushes to the selected project", Kind::Check),
        Field::new("", "", Kind::Note).hint(if synced {
            "Saving changes clears the previous snapshot. Pending jobs with the old configuration will fail for review. A deployment uses the configured project name and can update an existing project with that name."
        } else {
            "A deployment uses the configured project name and can update an existing project with that name."
        }),
    ];
    let mut f = match item {
        Some(r) => {
            let mut f =
                Form::new("gr-edit", "Edit Repository", "PUT", format!("/api/git/repositories/{}", urlencode(r["id"].as_str().unwrap_or_default())), fields);
            f.load = Some(("/api/git/repositories".into(), REPO_INPUT.to_vec()));
            f
        }
        None => Form::new("gr-add", "Add Repository", "POST", "/api/git/repositories", fields),
    };
    f.submit = "Save Repository".into();
    f.done = "Repository saved.".into();
    f.adjust = |f| {
        let hook = f.get("webhook").is_some_and(|x| x.on);
        if let Some(a) = f.field("autoDeploy") {
            a.hidden = !hook;
        }
    };
    f.shape = |f, b| {
        let hook = f.get("webhook").is_some_and(|x| x.on);
        b["autoDeploy"] = (hook && f.get("autoDeploy").is_some_and(|x| x.on)).into();
        if b.get("version").is_none() {
            b["version"] = 0.into();
        }
    };
    f
}

pub fn account_form(item: Option<&Value>) -> Form {
    let fields = vec![
        Field::text("name", "Account name").required().placeholder("Work GitLab"),
        Field::text("address", "Account address")
            .required()
            .placeholder("https://git.example.org/team")
            .hint("HTTPS server address, optionally scoped to a group path. Credentials are only sent to repositories under this address."),
        Field::text("username", "Git username").hint("Use the username required by your provider for HTTPS token authentication."),
        Field::new("token", "Access token", Kind::Secret),
        Field { hidden: true, ..Field::new("", "Remove saved token", Kind::Check) },
        Field::new("ca", "CA certificate", Kind::Multi),
        Field { hidden: true, ..Field::new("", "Remove saved CA certificate", Kind::Check) },
    ];
    let mut f = match item {
        Some(a) => {
            let mut f =
                Form::new("ga-edit", "Edit Git Account", "PUT", format!("/api/git/accounts/{}", urlencode(a["id"].as_str().unwrap_or_default())), fields);
            f.load = Some(("/api/git/accounts".into(), ACCOUNT_INPUT.to_vec()));
            f
        }
        None => Form::new("ga-add", "Add Git Account", "POST", "/api/git/accounts", fields),
    };
    f.submit = "Save Account".into();
    f.done = "Account saved.".into();
    f.adjust = |f| {
        let (token, ca) = (f.record["hasToken"].as_bool() == Some(true), f.record["hasCA"].as_bool() == Some(true));
        let editing = f.editing;
        if let Some(a) = f.field("address") {
            a.disabled = editing;
        }
        if let Some(t) = f.field("token") {
            t.hint = if token {
                "A token is saved. Leave blank to keep it; enter a replacement to rotate it.".into()
            } else {
                "Optional for public repositories. Use a token with repository read access.".into()
            };
        }
        if let Some(c) = f.field("ca") {
            c.hint = if ca {
                "A CA certificate is saved. Leave blank to keep it.".into()
            } else {
                "Optional PEM CA certificate for a self-hosted server. Certificate verification stays enabled.".into()
            };
        }
        if let Some(x) = f.field("Remove saved token") {
            x.hidden = !token;
        }
        if let Some(x) = f.field("Remove saved CA certificate") {
            x.hidden = !ca;
        }
    };
    f.shape = |f, b| {
        let Some(o) = b.as_object_mut() else { return };
        for (key, clear) in [("token", "Remove saved token"), ("ca", "Remove saved CA certificate")] {
            let value = f.get(key).map(|x| x.value.trim().to_string()).unwrap_or_default();
            if f.get(clear).is_some_and(|x| x.on && !x.hidden) {
                o.insert(key.into(), "".into());
            } else if value.is_empty() {
                o.remove(key);
            } else {
                o.insert(key.into(), value.into());
            }
        }
    };
    f
}

#[cfg(test)]
mod git_tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn only_a_synced_repository_warns_about_its_snapshot() {
        let warns = |item: Option<Value>| {
            let f = repository_form(item.as_ref(), &json!([]), &json!([]));
            f.fields.iter().any(|x| x.hint.contains("clears the previous snapshot"))
        };
        assert!(!warns(None));
        assert!(!warns(Some(json!({"id": "r1", "lastCommit": ""}))));
        assert!(warns(Some(json!({"id": "r1", "lastCommit": "abc"}))));
    }

    #[test]
    fn a_repository_sends_its_settings() {
        let mut f = repository_form(None, &json!([{"id": "a1", "name": "GH", "address": "https://github.com"}]), &json!([{"id": "e1", "name": "nas"}]));
        (f.adjust)(&mut f);
        assert!(f.get("autoDeploy").unwrap().hidden, "deploy on push needs webhooks");
        f.field("name").unwrap().value = "svc".into();
        f.field("url").unwrap().value = "https://g/x.git".into();
        f.field("accountId").unwrap().choose("a1");
        f.field("autoDeploy").unwrap().on = true;
        assert!(f.check());
        let b = f.body();
        assert_eq!(b["accountId"], "a1");
        assert_eq!(b["environmentId"], "");
        assert_eq!(b["autoDeploy"], false);
        assert_eq!(b["version"], 0);
        assert_eq!(b["branch"], "main");
    }

    #[test]
    fn an_account_keeps_or_clears_its_token() {
        let mut f = account_form(Some(&json!({"id": "a1"})));
        f.fill(
            &json!({"id": "a1", "name": "GH", "address": "https://github.com", "username": "bot", "hasToken": true, "hasCA": false, "kind": "token"}),
            ACCOUNT_INPUT,
        );
        assert!(f.get("address").unwrap().disabled);
        assert!(!f.get("Remove saved token").unwrap().hidden && f.get("Remove saved CA certificate").unwrap().hidden);
        let b = f.body();
        assert!(b.get("token").is_none() && b.get("ca").is_none());
        assert_eq!(b["kind"], "token", "provider settings the form does not show are kept");
        f.field("Remove saved token").unwrap().on = true;
        assert_eq!(f.body()["token"], "");
        f.field("Remove saved token").unwrap().on = false;
        f.field("token").unwrap().value = "new".into();
        assert_eq!(f.body()["token"], "new");
    }
}

// ---- Git webhooks --------------------------------------------------------------

const WEBHOOK_INPUT: &[&str] = &["name", "repositoryId", "action", "targetId", "planDigest", "enabled", "version"];

const ACTIONS: &[(&str, &str, &str)] = &[
    ("git.sync", "Fetch repository", "Fetches an isolated snapshot of the pushed commit. It does not keep a working checkout on the host."),
    ("git.deploy", "Deploy repository Compose", "Deploys the repository's Compose file at the pushed commit."),
    ("stack.deploy", "Deploy Git Stack", "Deploys the Git Stack at the pushed commit, with its files, environment and deploy steps. Only Git Stacks deploying from this repository are listed."),
    ("stack.refresh", "Refresh saved Stack", "Updates the saved Compose definition without deploying it. The Stack must match the repository's environment and project; host files are not supported."),
    ("gitops.refresh", "Refresh resource sync plan", "Builds a plan for the pushed commit. Review and apply it from Resource syncs."),
    ("gitops.apply", "Apply reviewed resource sync plan", "First review the plan in Resource syncs. This trigger only accepts its exact commit and digest. A newer plan requires updating this approval."),
    ("procedure.run", "Run Procedure", "Runs the saved Procedure with its normal target snapshots. Git steps inside the Procedure keep their own configured refs."),
    ("flow.run", "Run Flow", "Runs the saved Flow with its default inputs, as one execution with its steps as child executions."),
    ("build.run", "Build image", "Builds the pushed commit. A push that arrives while an earlier build of this trigger is still queued or running cancels it, so only the newest commit finishes."),
    ("checkout.pull", "Pull checkout", "Pulls the pushed commit into the checkout and runs its scripts. On a Builder, each push clones afresh on a Server the Builder chooses and then runs the saved command, such as a build or tests."),
];

/// Reads what a trigger can point at, then opens its form.
fn webhook(app: &App, item: Option<Value>) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let mut data = serde_json::Map::new();
        for (key, path) in [
            ("repos", "/api/git/repositories"),
            ("stacks", "/api/stacks"),
            ("syncs", "/api/gitops/syncs"),
            ("procedures", "/api/procedures"),
            ("builds", "/api/builds"),
            ("flows", "/api/flows"),
            ("checkouts", "/api/checkouts"),
        ] {
            let v = client.call("GET", path, &[], None).await.unwrap_or(Value::Null);
            let list = v.as_array().cloned().or_else(|| v["items"].as_array().cloned()).unwrap_or_default();
            data.insert(key.into(), Value::Array(list));
        }
        on_ui(move |app, _| app.open_form(webhook_form(item.as_ref(), Value::Object(data))));
    });
}

/// The targets an action can run for a repository, as the web lists them.
fn targets(data: &Value, action: &str, repo: &str) -> Vec<Value> {
    let of = |k: &str| data[k].as_array().cloned().unwrap_or_default();
    let git_stack = |s: &Value| s["configuration"]["source"] == "git";
    match action {
        "stack.deploy" => of("stacks").into_iter().filter(|s| git_stack(s) && s["configuration"]["git"]["repositoryId"] == repo).collect(),
        "stack.refresh" => of("stacks").into_iter().filter(|s| !git_stack(s)).collect(),
        "procedure.run" => of("procedures"),
        "flow.run" => of("flows"),
        "build.run" => of("builds").into_iter().filter(|b| b["source"] == "git" && b["repositoryId"] == repo).collect(),
        "checkout.pull" => of("checkouts").into_iter().filter(|c| c["repositoryId"] == repo).collect(),
        _ => of("syncs").into_iter().filter(|s| s["repositoryId"] == repo).collect(),
    }
}

pub fn webhook_form(item: Option<&Value>, data: Value) -> Form {
    let repos = options(("", "Choose a repository"), &data["repos"], |r| r["name"].as_str().unwrap_or_default().to_string());
    let first_repo = repos.get(1).map(|r| r.0.clone()).unwrap_or_default();
    let actions = ACTIONS.iter().map(|a| (a.0.to_string(), a.1.to_string())).collect();
    let mut repo = Field::new("repositoryId", "Source repository", Kind::Select(repos))
        .hint("Only pushes to this repository's configured branch are accepted. Pinned repositories cannot receive triggers.");
    repo.required = true;
    repo.choose(&first_repo);
    let mut target = Field::new("targetId", "Target", Kind::Select(vec![]));
    target.required = true;
    let fields = vec![
        Field::text("name", "Name").required(),
        repo,
        Field::new("action", "Action", Kind::Select(actions)),
        target,
        // The target as read, until the targets are listed.
        Field { hidden: true, ..Field::text("targetId", "_target") },
        Field::new("", "", Kind::Note),
        Field { disabled: true, ..Field::text("", "Reviewed commit") },
        Field { required: true, ..Field::new("", "I reviewed and approve this exact plan", Kind::Check) },
        Field { on: true, ..Field::new("enabled", "Enabled", Kind::Check) },
        Field::new("", "", Kind::Note).hint("After saving, make a secret and configure a push webhook at your Git provider."),
    ];
    let mut f = match item {
        Some(t) => {
            let mut f = Form::new("wh-edit", "Edit Git Webhook", "PUT", format!("/api/webhooks/{}", urlencode(t["id"].as_str().unwrap_or_default())), fields);
            f.load = Some(("/api/webhooks".into(), WEBHOOK_INPUT.to_vec()));
            f
        }
        None => Form::new("wh-add", "New Git Webhook", "POST", "/api/webhooks", fields),
    };
    f.data = data;
    f.done = "Webhook saved.".into();
    f.adjust = webhook_adjust;
    f.shape = |f, b| {
        let action = f.get("action").map(|x| x.choice().to_string()).unwrap_or_default();
        let target = f.get("Target").map(|x| x.choice().to_string()).unwrap_or_default();
        b["targetId"] = if action.starts_with("git.") { "".into() } else { target.clone().into() };
        let repo = f.get("repositoryId").map(|x| x.choice().to_string()).unwrap_or_default();
        let digest =
            targets(&f.data, &action, &repo).into_iter().find(|t| t["id"] == target.as_str()).and_then(|t| t["planDigest"].as_str().map(str::to_string));
        b["planDigest"] = if action == "gitops.apply" { digest.unwrap_or_default().into() } else { "".into() };
        if b.get("version").is_none() {
            b["version"] = 0.into();
        }
    };
    f
}

fn webhook_adjust(f: &mut Form) {
    let action = f.get("action").map(|x| x.choice().to_string()).unwrap_or_default();
    let repo = f.get("repositoryId").map(|x| x.choice().to_string()).unwrap_or_default();
    let list = targets(&f.data, &action, &repo);
    // Right after the record is read, its target; else the one chosen.
    let read = f.record.is_object() && f.get("_target").is_some_and(|x| !x.on);
    let want =
        if read { f.get("_target").map(|x| x.value.clone()).unwrap_or_default() } else { f.get("Target").map(|x| x.choice().to_string()).unwrap_or_default() };
    let options = options(("", "Choose a target"), &Value::Array(list.clone()), |t| t["name"].as_str().or(t["id"].as_str()).unwrap_or_default().to_string());
    let needs = !action.starts_with("git.");
    let apply = action == "gitops.apply";
    if let Some(t) = f.field("Target") {
        t.kind = Kind::Select(options);
        t.chosen = 0;
        t.choose(&want);
        t.hidden = !needs;
    }
    let chosen = f.get("Target").map(|x| x.choice().to_string()).unwrap_or_default();
    if let Some(x) = f.field("_target") {
        x.on = x.on || read;
        x.value = chosen.clone();
    }
    let plan = list.iter().find(|t| t["id"] == chosen.as_str()).cloned().unwrap_or(Value::Null);
    if let Some(n) =
        f.fields.iter_mut().find(|x| x.kind == Kind::Note && x.hint != "After saving, make a secret and configure a push webhook at your Git provider.")
    {
        n.hint = ACTIONS.iter().find(|a| a.0 == action).map(|a| a.2).unwrap_or_default().into();
    }
    if let Some(c) = f.field("Reviewed commit") {
        c.hidden = !apply;
        c.value = plan["planCommit"].as_str().unwrap_or("No plan available").into();
    }
    if let Some(c) = f.field("I reviewed and approve this exact plan") {
        c.hidden = !apply;
        c.disabled = plan["planDigest"].as_str().unwrap_or_default().is_empty();
        if c.disabled {
            c.on = false;
        }
    }
}

#[cfg(test)]
mod webhook_tests {
    use super::*;
    use serde_json::json;

    fn data() -> Value {
        json!({"repos": [{"id": "g1", "name": "media"}, {"id": "g2", "name": "lab"}], "stacks": [
            {"id": "s1", "name": "media", "configuration": {"source": "git", "git": {"repositoryId": "g1"}}},
            {"id": "s2", "name": "plain", "configuration": {"source": "compose"}}],
            "syncs": [{"id": "y1", "name": "infra", "repositoryId": "g1", "planDigest": "d1", "planCommit": "abc"}],
            "procedures": [], "builds": [], "flows": [{"id": "f7", "name": "nightly"}], "checkouts": []})
    }

    #[test]
    fn targets_follow_the_action_and_repository() {
        let mut f = webhook_form(None, data());
        (f.adjust)(&mut f);
        assert!(f.get("Target").unwrap().hidden, "fetching needs no target");
        f.field("action").unwrap().choose("stack.deploy");
        (f.adjust)(&mut f);
        let Kind::Select(o) = &f.get("Target").unwrap().kind else { panic!() };
        assert_eq!(o.iter().map(|x| x.0.as_str()).collect::<Vec<_>>(), vec!["", "s1"]);
        f.field("name").unwrap().value = "push".into();
        assert!(!f.check(), "a target must be chosen");
        f.field("Target").unwrap().choose("s1");
        assert!(f.check());
        let b = f.body();
        assert_eq!(
            (b["targetId"].as_str(), b["action"].as_str(), b["repositoryId"].as_str(), b["planDigest"].as_str()),
            (Some("s1"), Some("stack.deploy"), Some("g1"), Some(""))
        );
        assert!(b.get("_target").is_none());
    }

    #[test]
    fn applying_a_plan_needs_the_approval() {
        let mut f = webhook_form(None, data());
        f.field("name").unwrap().value = "apply".into();
        f.field("action").unwrap().choose("gitops.apply");
        (f.adjust)(&mut f);
        f.field("Target").unwrap().choose("y1");
        (f.adjust)(&mut f);
        assert_eq!(f.get("Reviewed commit").unwrap().value, "abc");
        assert!(!f.check());
        f.field("I reviewed and approve this exact plan").unwrap().on = true;
        assert!(f.check());
        assert_eq!(f.body()["planDigest"], "d1");
    }

    #[test]
    fn editing_keeps_the_saved_target() {
        let mut f = webhook_form(Some(&json!({"id": "w2"})), data());
        (f.adjust)(&mut f);
        f.fill(&json!({"id": "w2", "name": "lab nightly", "repositoryId": "g2", "action": "flow.run", "targetId": "f7", "enabled": false, "version": 5, "hasSecret": true}), WEBHOOK_INPUT);
        assert_eq!(f.get("Target").unwrap().choice(), "f7");
        let b = f.body();
        assert_eq!((b["targetId"].as_str(), b["enabled"].as_bool(), b["version"].as_i64()), (Some("f7"), Some(false), Some(5)));
    }
}

// ---- Shared values ----------------------------------------------------------------

fn value_name(s: &str) -> bool {
    let mut c = s.chars();
    c.next().is_some_and(|f| f.is_ascii_alphabetic() || f == '_') && c.all(|x| x.is_ascii_alphanumeric() || x == '_') && s.len() <= 128
}

/// A shared value. Stored values are never shown, not even variables:
/// editing replaces the value, except a secret, which an empty field keeps.
pub fn shared_value_form(item: Option<&Value>) -> Form {
    let stored = item.map(|v| v["kind"].as_str().unwrap_or("Secret").to_lowercase()).unwrap_or_default();
    let types = vec![
        ("secret".to_string(), "Secret (hidden after saving)".to_string()),
        ("variable".to_string(), "Variable (visible to administrators)".to_string()),
        ("reference".to_string(), "OpenBao reference (read from OpenBao when used)".to_string()),
    ];
    let mut kind = Field::new("", "Value type", Kind::Select(types));
    kind.choose(if stored.is_empty() { "secret" } else { &stored });
    let mut name = Field::text("", "Shared value name").required().valid(value_name, "Letters, digits and _, not starting with a digit.");
    let mut f = Form::new("sv", "New Shared Value", "PUT", "/api/shared-values/", vec![]);
    if let Some(v) = item {
        name.value = v["name"].as_str().unwrap_or_default().into();
        name.disabled = true;
        f.title = "Update Value".into();
        f.editing = true;
        f.record = serde_json::json!({"stored": stored, "version": v["version"]});
    } else {
        f.editing = false;
    }
    f.fields = vec![
        name,
        kind,
        Field::new("", "Shared value", Kind::Secret),
        Field::new("", "", Kind::Note).hint("The desktop app never shows a stored value. Enter the whole value to replace it."),
    ];
    f.submit = "Save Shared Value".into();
    f.done = "Shared value saved.".into();
    f.adjust = |f| {
        let name = f.get("Shared value name").map(|x| x.value.trim().to_string()).unwrap_or_default();
        f.path = format!("/api/shared-values/{}", urlencode(&name));
        let kind = f.get("Value type").map(|x| x.choice().to_string()).unwrap_or_default();
        let keep = f.editing && kind == "secret" && f.record["stored"] == "secret";
        if let Some(v) = f.field("Shared value") {
            v.required = !keep;
            if kind == "reference" {
                v.label = "Reference".into();
                v.kind = Kind::Text;
                v.placeholder = "bao://secret/web/db#password".into();
                v.hint = "bao://<mount>/<path>#<key>, read from the default OpenBao or Vault backend each time the value is used.".into();
                v.valid = Some((|s| s.starts_with("bao://") && s.len() > 6, "A reference starts with bao://"));
            } else {
                v.label = "Shared value".into();
                v.kind = Kind::Secret;
                v.placeholder.clear();
                v.hint = if keep { "Leave blank to retain the stored secret.".into() } else { String::new() };
                v.valid = None;
            }
        }
    };
    f.shape = |f, b| {
        let kind = f.get("Value type").map(|x| x.choice().to_string()).unwrap_or_default();
        let value = f.get("Shared value").map(|x| x.value.clone()).unwrap_or_default();
        let keep = f.editing && kind == "secret" && f.record["stored"] == "secret" && value.is_empty();
        *b = serde_json::json!({"secret": kind != "variable", "reference": kind == "reference", "version": f.record["version"].as_i64().unwrap_or(0)});
        if !keep {
            b["value"] = value.trim_end_matches('\n').into();
        }
    };
    f
}

// ---- Secret backends ---------------------------------------------------------------

const BACKEND_INPUT: &[&str] = &["name", "kind", "config", "workspaces", "prefixes", "default", "version"];

fn backend(app: &App, item: Option<Value>) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let ws = client.call("GET", "/api/workspaces", &[], None).await.unwrap_or(Value::Null);
        on_ui(move |app, _| app.open_form(backend_form(item.as_ref(), &ws)));
    });
}

fn vault_like(kind: &str) -> bool {
    kind == "vault" || kind == "openbao"
}

pub fn backend_form(item: Option<&Value>, workspaces: &Value) -> Form {
    let kinds = [("openbao", "OpenBao"), ("vault", "HashiCorp Vault"), ("azure", "Azure Key Vault"), ("aws", "AWS Secrets Manager")]
        .iter()
        .map(|(a, b)| (a.to_string(), b.to_string()))
        .collect();
    let mut kind = Field::new("kind", "Kind", Kind::Select(kinds));
    kind.choose("vault");
    let mut fields = vec![
        Field::text("name", "Name").required().hint("Resources refer to $secret:<name>/<key>.").valid(
            |s| s.len() <= 40 && s.starts_with(|c: char| c.is_ascii_lowercase()) && s.chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-'),
            "Lowercase letters, digits and -, starting with a letter.",
        ),
        kind,
        Field::new("", "", Kind::Note).hint(
            "Core created this backend for the OpenBao add-on and keeps its address, certificate and AppRole up to date. Manage the add-on in Integrations › Marketplace › Core Add-Ons › OpenBao.",
        ),
        Field::text("config.address", "Address").required(),
        Field::text("config.mount", "KV version 2 mount").hint("secret when empty"),
        Field::text("config.namespace", "Namespace"),
        Field::text("config.roleId", "AppRole role ID").hint("Leave empty to sign in with a token"),
        Field::new("config.caCert", "CA certificate", Kind::Multi)
            .placeholder("-----BEGIN CERTIFICATE-----")
            .hint("PEM. Core trusts only this certificate for the server; leave empty to use the system's CAs."),
        Field::new("default", "Default backend for bao:// references", Kind::Check),
        Field::text("config.vaultUrl", "Vault URL").required().hint("https://<name>.vault.azure.net"),
        Field::text("config.tenantId", "Tenant ID").required(),
        Field::text("config.clientId", "Client ID").required().hint("Needs the Get secret permission"),
        Field::text("config.authorityHost", "Authority host").hint("For sovereign clouds; https://login.microsoftonline.com when empty"),
        Field::text("config.region", "Region").required().hint("eu-west-1"),
        Field::text("config.accessKeyId", "Access key ID").required().hint("Needs secretsmanager:GetSecretValue"),
        Field::text("config.endpoint", "Endpoint").hint("Only for LocalStack or a VPC endpoint"),
        Field::new("secret", "Token", Kind::Secret),
        Field::new("", "Workspaces that may use it", Kind::Note).hint("Members of these workspaces may refer to this backend in their resources. Administrators' resources may always."),
    ];
    let list = workspaces.as_array().or_else(|| workspaces["items"].as_array()).cloned().unwrap_or_default();
    for w in &list {
        let (id, name) = (w["id"].as_str().unwrap_or_default(), w["name"].as_str().unwrap_or_default());
        let mut check = Field::new("", name, Kind::Check);
        check.placeholder = id.into();
        fields.push(check);
        let mut prefix = Field::text("", &format!("Path prefix for {name}")).placeholder("Any path · or secret/team-a");
        prefix.hint = id.into();
        fields.push(prefix);
    }
    let mut f = match item {
        Some(b) => {
            let mut f = Form::new(
                "sb-edit",
                &format!("Edit {}", b["name"].as_str().unwrap_or("Backend")),
                "PUT",
                format!("/api/secret-backends/{}", urlencode(b["id"].as_str().unwrap_or_default())),
                fields,
            );
            f.load = Some(("/api/secret-backends".into(), BACKEND_INPUT.to_vec()));
            f.submit = "Save Backend".into();
            f
        }
        None => {
            let mut f = Form::new("sb-add", "Add a Secret Backend", "POST", "/api/secret-backends", fields);
            f.submit = "Add Backend".into();
            f
        }
    };
    f.data = Value::Array(list);
    f.done = "Backend saved.".into();
    f.adjust = backend_adjust;
    f.shape = |f, b| {
        let kind = f.get("kind").map(|x| x.choice().to_string()).unwrap_or_default();
        let mut allowed = vec![];
        let mut prefixes = serde_json::Map::new();
        for w in f.data.as_array().into_iter().flatten() {
            let (id, name) = (w["id"].as_str().unwrap_or_default(), w["name"].as_str().unwrap_or_default());
            if f.get(name).is_some_and(|x| x.on) {
                allowed.push(Value::from(id));
                let p = f.get(&format!("Path prefix for {name}")).map(|x| x.value.trim().to_string()).unwrap_or_default();
                if vault_like(&kind) && !p.is_empty() {
                    prefixes.insert(id.into(), p.into());
                }
            }
        }
        b["workspaces"] = Value::Array(allowed);
        b["prefixes"] = Value::Object(prefixes);
        b["default"] = (vault_like(&kind) && f.get("default").is_some_and(|x| x.on)).into();
        let secret = f.get("secret").map(|x| x.value.clone()).unwrap_or_default();
        b["secret"] = secret.into();
        if b.get("version").is_none() {
            b["version"] = 0.into();
        }
        // Only the chosen kind's settings, kept from the record when editing.
        if let Some(c) = b.get_mut("config").and_then(Value::as_object_mut) {
            let keep: &[&str] = match kind.as_str() {
                "azure" => &["vaultUrl", "tenantId", "clientId", "authorityHost"],
                "aws" => &["region", "accessKeyId", "endpoint"],
                _ => &["address", "mount", "namespace", "roleId", "caCert"],
            };
            if !f.editing {
                c.retain(|k, _| keep.contains(&k.as_str()));
            }
        }
    };
    f
}

fn backend_adjust(f: &mut Form) {
    let kind = f.get("kind").map(|x| x.choice().to_string()).unwrap_or_default();
    let managed = f.record["managed"].as_bool() == Some(true);
    let editing = f.editing;
    let vault = vault_like(&kind);
    let has_secret = f.record["hasSecret"].as_bool() == Some(true);
    // Once the record is read: its workspaces and their prefixes.
    let read = f.record.is_object() && f.get("kind").is_some_and(|x| !x.on);
    if read {
        if let Some(k) = f.field("kind") {
            k.on = true;
        }
        let allowed: Vec<String> = f.record["workspaces"].as_array().into_iter().flatten().filter_map(|x| x.as_str().map(str::to_string)).collect();
        let prefixes = f.record["prefixes"].clone();
        for w in f.data.as_array().cloned().into_iter().flatten() {
            let (id, name) = (w["id"].as_str().unwrap_or_default(), w["name"].as_str().unwrap_or_default());
            if let Some(c) = f.field(name) {
                c.on = allowed.iter().any(|a| a == id);
            }
            if let Some(p) = f.field(&format!("Path prefix for {name}")) {
                p.value = prefixes[id].as_str().unwrap_or_default().into();
            }
        }
    }
    let role = f.get("config.roleId").is_some_and(|x| !x.value.trim().is_empty());
    for x in &mut f.fields {
        let key = x.key;
        let azure = ["config.vaultUrl", "config.tenantId", "config.clientId", "config.authorityHost"].contains(&key);
        let aws = ["config.region", "config.accessKeyId", "config.endpoint"].contains(&key);
        let vaultish = ["config.address", "config.mount", "config.namespace", "config.roleId", "config.caCert", "default"].contains(&key);
        if azure {
            x.hidden = kind != "azure";
        } else if aws {
            x.hidden = kind != "aws";
        } else if vaultish {
            x.hidden = !vault;
        }
        if key.starts_with("config.") || key == "name" {
            x.disabled = managed;
        }
        if key == "kind" {
            x.disabled = editing;
        }
        if x.kind == Kind::Note && x.label.is_empty() {
            x.hidden = !managed;
        }
        if x.label.starts_with("Path prefix for ") {
            x.hidden = true;
        }
    }
    // A prefix shows beside each allowed workspace, for OpenBao and Vault.
    for w in f.data.as_array().cloned().into_iter().flatten() {
        let name = w["name"].as_str().unwrap_or_default().to_string();
        let on = f.get(&name).is_some_and(|x| x.on);
        if let Some(p) = f.field(&format!("Path prefix for {name}")) {
            p.hidden = !(vault && on);
            p.hint.clear();
        }
    }
    if let Some(a) = f.field("config.address") {
        a.hint = if kind == "openbao" { "https://bao.example:8200".into() } else { "https://vault.example:8200".into() };
    }
    if let Some(n) = f.field("config.namespace") {
        n.hint = if kind == "openbao" { String::new() } else { "Vault Enterprise only".into() };
    }
    if let Some(s) = f.field("secret") {
        s.label = if vault {
            if role {
                "AppRole secret ID".into()
            } else if kind == "openbao" {
                "OpenBao token".into()
            } else {
                "Vault token".into()
            }
        } else if kind == "azure" {
            "Client secret".into()
        } else {
            "Secret access key".into()
        };
        s.required = !editing;
        s.hint = if has_secret { "Stored · leave empty to keep".into() } else { String::new() };
    }
    if let Some(n) = f.fields.iter_mut().find(|x| x.label == "Workspaces that may use it") {
        n.hint = if vault {
            "Members of these workspaces may refer to this backend in their resources. Administrators' resources may always. A path prefix limits a workspace's bao:// references to one folder.".into()
        } else {
            "Members of these workspaces may refer to this backend in their resources. Administrators' resources may always.".into()
        };
    }
}

/// Test Read: reads one key from a backend; Core says whether it worked,
/// never the value.
pub fn test_read_form(b: &Value) -> Form {
    let hint = match b["kind"].as_str().unwrap_or_default() {
        "azure" => "A secret name: db-password",
        "aws" => "A secret name or ARN, optionally with #field of its JSON: prod/db#password",
        _ => "A path in the mount, optionally with #field (default value): apps/db#password",
    };
    let mut f = Form::new(
        "sb-test",
        &format!("Test Read · {}", b["name"].as_str().unwrap_or_default()),
        "POST",
        format!("/api/secret-backends/{}/test", urlencode(b["id"].as_str().unwrap_or_default())),
        vec![Field::text("key", "Key").required().placeholder(hint)],
    );
    f.intro = "Reads one key to check the backend. The value is never sent to the app.".into();
    f.submit = "Test Read".into();
    f.stay = true;
    f.answer = Some(|v| {
        let ms = v["milliseconds"].as_i64().unwrap_or(0);
        let m = v["message"].as_str().unwrap_or_default();
        if v["ok"].as_bool() == Some(true) {
            Ok(format!("{m} · {ms} ms"))
        } else {
            Err(m.to_string())
        }
    });
    f
}

#[cfg(test)]
mod shared_tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn a_stored_secret_is_kept_and_a_variable_replaced() {
        let mut f = shared_value_form(Some(&json!({"name": "DB_PASSWORD", "kind": "Secret", "version": 3})));
        (f.adjust)(&mut f);
        assert_eq!(f.path, "/api/shared-values/DB_PASSWORD");
        assert!(f.check());
        assert_eq!(f.body(), json!({"secret": true, "reference": false, "version": 3}));
        f.field("Value type").unwrap().choose("variable");
        (f.adjust)(&mut f);
        assert!(!f.check(), "a variable needs its whole value: the app never shows the stored one");
        f.field("Shared value").unwrap().value = "db.lan".into();
        assert!(f.check());
        assert_eq!(f.body(), json!({"secret": false, "reference": false, "version": 3, "value": "db.lan"}));
    }

    #[test]
    fn names_and_references_are_checked() {
        let mut f = shared_value_form(None);
        f.field("Shared value name").unwrap().value = "9bad".into();
        f.field("Value type").unwrap().choose("reference");
        (f.adjust)(&mut f);
        f.field("Reference").unwrap().value = "secret/x".into();
        assert!(!f.check());
        assert_eq!(f.get("Reference").unwrap().error, "A reference starts with bao://");
        f.field("Shared value name").unwrap().value = "API_URL".into();
        f.field("Reference").unwrap().value = "bao://secret/web#url".into();
        (f.adjust)(&mut f);
        assert!(f.check());
        assert_eq!(f.body()["reference"], true);
        assert_eq!(f.path, "/api/shared-values/API_URL");
    }

    #[test]
    fn a_backend_sends_its_kind_settings_and_workspaces() {
        let ws = json!([{"id": "w1", "name": "Platform"}]);
        let mut f = backend_form(None, &ws);
        f.field("kind").unwrap().choose("aws");
        f.field("Platform").unwrap().on = true;
        (f.adjust)(&mut f);
        assert!(f.get("config.address").unwrap().hidden && !f.get("config.region").unwrap().hidden);
        assert!(f.get("Path prefix for Platform").unwrap().hidden, "prefixes are for OpenBao and Vault");
        f.field("name").unwrap().value = "aws-prod".into();
        f.field("config.region").unwrap().value = "eu-west-1".into();
        f.field("config.accessKeyId").unwrap().value = "AKIA".into();
        assert!(!f.check(), "a new backend needs its secret");
        f.field("secret").unwrap().value = "s".into();
        assert!(f.check());
        let b = f.body();
        assert_eq!(b["config"], json!({"region": "eu-west-1", "accessKeyId": "AKIA", "endpoint": ""}));
        assert_eq!(b["workspaces"], json!(["w1"]));
        assert_eq!(b["default"], false);
    }

    #[test]
    fn editing_a_backend_keeps_its_workspaces_and_secret() {
        let ws = json!([{"id": "w1", "name": "Platform"}, {"id": "w2", "name": "Media"}]);
        let mut f = backend_form(Some(&json!({"id": "b1", "name": "bao"})), &ws);
        (f.adjust)(&mut f);
        f.fill(&json!({"id": "b1", "name": "bao", "kind": "openbao", "config": {"address": "https://b:8200", "mount": "kv", "extra": 1}, "hasSecret": true, "workspaces": ["w2"], "prefixes": {"w2": "media"}, "default": true, "version": 2}), BACKEND_INPUT);
        assert!(f.get("Media").unwrap().on && !f.get("Path prefix for Media").unwrap().hidden);
        assert!(f.check());
        let b = f.body();
        assert_eq!(b["secret"], "", "an empty secret keeps the stored one");
        assert_eq!(b["prefixes"], json!({"w2": "media"}));
        assert_eq!(b["config"]["extra"], 1);
        assert_eq!(b["default"], true);
    }
}

// ---- Marketplace -------------------------------------------------------------------

/// What a plugin asks to be granted, exactly as the web's review sends it
/// (pluginkit compares them with the manifest).
pub fn grants(m: &Value) -> Vec<String> {
    let strs = |v: &Value| -> Vec<String> { v.as_array().into_iter().flatten().filter_map(|x| x.as_str().map(str::to_string)).collect() };
    let mut out = vec![];
    out.extend(strs(&m["permissions"]["operations"]).into_iter().map(|o| format!("operation:{o}")));
    out.extend(strs(&m["host"]).into_iter().map(|h| format!("host:{h}")));
    out.extend(strs(&m["egress"]).into_iter().map(|e| format!("egress:{e}")));
    for h in m["hooks"].as_array().into_iter().flatten() {
        let id = h["id"].as_str().unwrap_or_default();
        out.push(format!("hook:{id}"));
        if h["authorization"].as_bool() == Some(true) || h["authorization"].as_str().is_some_and(|s| !s.is_empty()) {
            out.push(format!("hook:{id}:authorization"));
        }
        out.extend(strs(&h["host"]).into_iter().map(|g| format!("hook:{id}:host:{g}")));
        if let Some(a) = h["actAs"].as_str().filter(|a| !a.is_empty()) {
            out.push(format!("hook:{id}:actAs:{a}"));
        }
    }
    for a in m["connection"]["auth"].as_array().into_iter().flatten() {
        out.push(format!("auth:{}:{}", a["host"].as_str().unwrap_or_default(), a["type"].as_str().unwrap_or_default()));
    }
    if truthy(&m["connection"]["scopes"]) {
        out.push("scopes".into());
    }
    if let Some(h) = m["handlers"].as_object() {
        for (name, x) in h {
            if truthy(&x["approval"]) {
                out.push(format!("approval:{name}"));
            }
        }
    }
    let c = &m["contributes"];
    if truthy(&c["assets"]) {
        out.push("assets".into());
    }
    if truthy(&c["costs"]) {
        out.push("costs".into());
    }
    out.extend(c["provisioners"].as_array().into_iter().flatten().map(|p| format!("provisioner:{}", p["id"].as_str().unwrap_or_default())));
    out.extend(c["imports"].as_array().into_iter().flatten().map(|p| format!("import:{}", p["id"].as_str().unwrap_or_default())));
    let share = &m["connection"]["share"];
    if let Some(fields) = share["fields"].as_object() {
        let kind = share["kind"].as_str().unwrap_or_default();
        for (target, source) in fields {
            out.push(format!("share:{kind}:{target}={}", source.as_str().unwrap_or_default()));
        }
    }
    out.extend(c["complianceFacts"].as_array().into_iter().flatten().map(|f| format!("compliance:{}", f["family"].as_str().unwrap_or_default())));
    if c["complianceChecks"].as_array().is_some_and(|a| !a.is_empty()) {
        out.push("compliance:checks".into());
    }
    out
}

/// JavaScript's truthiness, for the fields the web tests that way.
fn truthy(v: &Value) -> bool {
    match v {
        Value::Null => false,
        Value::Bool(b) => *b,
        Value::Number(n) => n.as_f64().is_some_and(|x| x != 0.0),
        Value::String(s) => !s.is_empty(),
        _ => true,
    }
}

/// Reads the offer again without dropping anything (the page's copy has
/// secret-named fields removed), then opens its review.
fn plugin_review(app: &App, chosen: Value) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let market = client.call("GET", "/api/marketplace", &[], None).await;
        on_ui(move |app, _| match market {
            Ok(market) => {
                let id = chosen["id"].as_str().unwrap_or_default();
                let source = chosen["source"].as_str().unwrap_or_default();
                let offer = market["offers"].as_array().into_iter().flatten().find(|o| o["manifest"]["id"] == id && o["source"] == source).cloned();
                let installed = market["installed"].as_array().into_iter().flatten().find(|i| i["id"] == id).cloned();
                match offer {
                    Some(o) => app.open_form(review_form(&o, installed.as_ref())),
                    None => app.summary("That plugin is no longer on offer; refresh the page."),
                }
            }
            Err(e) => app.summary(format!("Not done: {}", crate::pages::explain(&e))),
        });
    });
}

/// The review before installing or updating a plugin: what it adds, what
/// it reaches, and the grants sent with the install.
pub fn review_form(offer: &Value, installed: Option<&Value>) -> Form {
    let m = &offer["manifest"];
    let (name, version) = (m["name"].as_str().unwrap_or_default(), m["version"].as_str().unwrap_or_default());
    let update = installed.is_some_and(|i| i["version"].as_str() != Some(version));
    let title = if update { format!("Review the Update to {name} {version}") } else { format!("Review {name} Before Installing") };
    let mut notes = vec![];
    let publisher = m["publisher"].as_str().unwrap_or_default();
    notes.push(Field::new("", &format!("{name} {version}"), Kind::Note).hint(&format!(
        "By {publisher}, from {}. Trust: {}.",
        offer["sourceName"].as_str().unwrap_or_default(),
        offer["tier"].as_str().unwrap_or_default()
    )));
    if offer["tier"] != "official" {
        notes.push(
            Field::new("", "Not Reviewed", Kind::Note)
                .hint(&format!("The WeManageIt project has not reviewed this plugin. Install it only if you trust {publisher}.")),
        );
    }
    let page = &m["page"];
    let tabs: Vec<&str> = page["tabs"].as_array().into_iter().flatten().filter_map(|t| t["label"].as_str()).collect();
    let writes = m["handlers"].as_object().map(|h| h.values().filter(|x| x["mode"] != "read").count()).unwrap_or(0);
    notes.push(Field::new("", "It Adds", Kind::Note).hint(&format!(
        "{} {}",
        if page.is_object() {
            format!("A page at Integrations › {} with {}.", page["title"].as_str().unwrap_or_default(), tabs.join(", "))
        } else {
            "No page of its own.".into()
        },
        if writes > 0 {
            format!("{writes} action{} that can change things in the systems it reaches.", if writes == 1 { "" } else { "s" })
        } else {
            "It only reads.".into()
        }
    )));
    let hosts: Vec<String> = m["egress"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|e| e.as_str())
        .map(|e| e.split(" via ").next().unwrap_or(e).split(" pin ").next().unwrap_or(e).to_string())
        .collect();
    let secrets: Vec<&str> =
        m["connection"]["fields"].as_array().into_iter().flatten().filter(|f| f["type"] == "secret").filter_map(|f| f["label"].as_str()).collect();
    let ops = offer["operations"].as_array().cloned().unwrap_or_default();
    let unavailable: Vec<&str> = ops.iter().filter(|o| o["access"] == "unavailable").filter_map(|o| o["name"].as_str()).collect();
    notes.push(Field::new("", "It Can Reach", Kind::Note).hint(&format!(
        "Network: {}. Secrets: {}. WeManageIt: {}.",
        if hosts.is_empty() { "no network access".into() } else { format!("only {}", hosts.join(", ")) },
        if secrets.is_empty() { "it stores none".into() } else { format!("{} (encrypted, passed only to its own handlers, never shown)", secrets.join(", ")) },
        if ops.is_empty() {
            "nothing".into()
        } else {
            format!("{} operation{} as the administrator using it", ops.len(), if ops.len() == 1 { "" } else { "s" })
        }
    )));
    if !unavailable.is_empty() {
        notes.push(Field::new("", "Cannot Install", Kind::Note).hint(&format!(
            "This WeManageIt does not offer {} to plugins. Update WeManageIt, or ask {publisher} for a version that does not need it.",
            unavailable.join(", ")
        )));
    } else {
        notes.push(
            Field::new("", "", Kind::Note)
                .hint("Installing runs as an execution: the bundle is checked against the digest you reviewed, then added. It is recorded in Activity."),
        );
    }
    let cross = installed.is_some_and(|i| {
        i["source"] != offer["source"]
            && !(i["source"].as_str().unwrap_or_default().starts_with("upload:") && offer["source"].as_str().unwrap_or_default().starts_with("upload:"))
    });
    if cross {
        let from = installed.and_then(|i| i["sourceName"].as_str()).unwrap_or_default();
        notes.push(Field {
            required: true,
            ..Field::new(
                "",
                &format!(
                    "Replace {name} from {from} with this one from {}, wiping its connections and stored data",
                    offer["sourceName"].as_str().unwrap_or_default()
                ),
                Kind::Check,
            )
        });
    }
    let mut f = Form::new("mk-install", &title, "POST", "/api/plugins/install", notes);
    f.base = serde_json::json!({
        "source": offer["source"], "id": m["id"], "version": m["version"], "digest": offer["digest"],
        "grants": grants(m), "replaceSource": cross,
    });
    f.submit = if update { "Update".into() } else { "Install".into() };
    f.done = format!("Installing {name} {version}. It runs as an execution; the plugin appears under Installed when it finishes.");
    if !unavailable.is_empty() {
        // Nothing to send: Core would refuse it.
        f.submit = String::new();
    }
    f
}

/// Appears In: the workspace area whose sidebar also lists an installed
/// plugin under Plugins, besides Integrations (the web's AppearsIn.tsx;
/// PUT /api/plugins/{id}/area). The plugin's own choice is marked.
pub fn area_form(p: &Value) -> Form {
    use crate::nav::{area_by_id, AREAS, AREA_IDS};
    let integrations = AREA_IDS[area_by_id("integrations")];
    let suggested = p["suggestedArea"].as_str().filter(|x| !x.is_empty()).unwrap_or(integrations).to_string();
    let current = p["area"].as_str().filter(|x| !x.is_empty()).unwrap_or(integrations).to_string();
    let mark = |id: &str| if id == suggested { " (Suggested by Plugin)" } else { "" };
    let mut options: Vec<(String, String)> =
        AREAS.iter().zip(AREA_IDS.iter()).filter(|(_, id)| **id != integrations).map(|(a, id)| (id.to_string(), format!("{}{}", a.name, mark(id)))).collect();
    options.push((integrations.to_string(), format!("Integrations Only{}", mark(integrations))));
    let hint = if p["areaChosen"].as_str().is_some_and(|x| !x.is_empty()) {
        let named = if suggested == integrations { "Integrations only".to_string() } else { AREAS[area_by_id(&suggested)].name.to_string() };
        format!("An administrator chose this. The plugin suggests {named}.")
    } else {
        "Following the plugin's suggestion, also after it updates.".into()
    };
    let mut area = Field::new("area", "Appears In", Kind::Select(options)).hint(&hint);
    area.choose(&current);
    let title = p.pointer("/manifest/page/title").or(p.pointer("/manifest/name")).and_then(|v| v.as_str()).unwrap_or("this plugin").to_string();
    let mut f = Form::new("mk-area", "Appears In", "PUT", format!("/api/plugins/{}/area", urlencode(p["id"].as_str().unwrap_or_default())), vec![area]);
    f.intro = format!("Integrations lists every plugin. Choose another workspace area whose sidebar also lists {title} under Plugins.");
    f.submit = "Save".into();
    f.editing = false;
    f.done = "Saved.".into();
    // The sidebar lists plugins from /api/plugins; read them again.
    f.saved = Some(|_| on_ui(|app, _| app.load_nav_plugins()));
    f
}

pub fn catalog_form() -> Form {
    let mut f = Form::new(
        "mk-catalog-add",
        "Add Catalog",
        "POST",
        "/api/marketplace/catalogs",
        vec![
            Field::text("name", "Name").required(),
            Field::text("url", "Index URL").required().placeholder("https://plugins.example.com/index.json"),
            Field::new("publicKey", "Signing key", Kind::Multi).hint("The catalog's public key. Its index must be signed with it."),
            Field::new("tier", "Trust", Kind::Select(vec![("community".into(), "Community".into()), ("private".into(), "Private".into())])),
            Field::new("token", "Access token", Kind::Secret)
                .hint("For catalogs behind authentication. A GitLab deploy token needs read_package_registry. It is encrypted and only sent to the catalog's own host."),
            Field::new("tokenType", "Token type", Kind::Select(token_types())),
        ],
    );
    f.submit = "Add Catalog".into();
    f.done = "Catalog added.".into();
    f.shape = |f, b| {
        if f.get("token").is_some_and(|x| x.value.is_empty()) {
            b["token"] = "".into();
            b["tokenType"] = "".into();
        }
    };
    f
}

fn token_types() -> Vec<(String, String)> {
    vec![
        ("deploy".into(), "GitLab deploy token".into()),
        ("private".into(), "GitLab access token (personal, project or group)".into()),
        ("bearer".into(), "Bearer token".into()),
    ]
}

/// A catalog's access token: a new one is checked; empty clears it.
pub fn token_form(c: &Value) -> Form {
    let saved = c["tokenSaved"].as_bool() == Some(true);
    let mut kind = Field::new("tokenType", "Token type", Kind::Select(token_types()));
    kind.choose(c["tokenType"].as_str().unwrap_or("deploy"));
    let mut token = Field::new("token", "Access token", Kind::Secret).hint(
        "For catalogs behind authentication. A GitLab deploy token needs read_package_registry. It is encrypted and only sent to the catalog's own host.",
    );
    if saved {
        token.placeholder = "Saved. Leave blank to clear it.".into();
    }
    let mut f = Form::new(
        "mk-token",
        &format!("Access Token for {}", c["name"].as_str().unwrap_or_default()),
        "PUT",
        format!("/api/marketplace/catalogs/{}/token", urlencode(c["id"].as_str().unwrap_or_default())),
        vec![token, kind],
    );
    if c["official"].as_bool() == Some(true) {
        f.intro = "The official catalog is public and needs no token. Set one only when this installation reads the catalog from a private mirror.".into();
    }
    f.editing = false;
    f.record = serde_json::json!({"saved": saved});
    f.adjust = |f| {
        let empty = f.get("token").is_some_and(|x| x.value.is_empty());
        f.submit = if !empty || f.record["saved"] != true { "Save and Check".into() } else { "Clear the Token".into() };
    };
    f.shape = |f, b| {
        b["token"] = f.get("token").map(|x| x.value.clone()).unwrap_or_default().into();
    };
    f.done = "Token saved and checked.".into();
    f
}

/// Installs a Core add-on as a Stack on a Docker server.
fn addon(app: &App, a: Value) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let envs = client.call("GET", "/api/environments", &[], None).await.unwrap_or(Value::Null);
        on_ui(move |app, _| app.open_form(addon_form(&a, &envs)));
    });
}

pub fn addon_form(a: &Value, envs: &Value) -> Form {
    let docker: Vec<Value> =
        envs.as_array().or_else(|| envs["items"].as_array()).cloned().unwrap_or_default().into_iter().filter(|e| e["kind"] != "kubernetes").collect();
    let servers: Vec<(String, String)> =
        docker.iter().filter_map(|e| Some((e["id"].as_str()?.to_string(), e["name"].as_str().unwrap_or_default().to_string()))).collect();
    let id = a["id"].as_str().unwrap_or_default();
    let generated: Vec<&str> = a["generated"].as_array().into_iter().flatten().filter_map(Value::as_str).collect();
    let fp = &a["footprint"];
    let mut env = Field::new("environmentId", "Server", Kind::Select(servers.clone()));
    env.required = true;
    let mut fields = vec![
        env,
        Field::text("name", "Stack name").required().value(&format!("wmi-{id}")).hint("Lowercase letters, digits, dashes and underscores.").valid(
            |s| s.chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-' || c == '_'),
            "Lowercase letters, digits, dashes and underscores.",
        ),
    ];
    if a["heavy"].as_bool() == Some(true) {
        fields.push(Field::new("", "Heavy", Kind::Note).hint(&format!("Choose a Server with enough memory. {}", fp["note"].as_str().unwrap_or_default())));
    }
    let params = a["parameters"].as_array().cloned().unwrap_or_default();
    if !params.is_empty() {
        fields.push(Field::new("", "Settings", Kind::Note));
    }
    for p in &params {
        let pname = p["name"].as_str().unwrap_or_default();
        let label = p["label"].as_str().unwrap_or(pname);
        let options: Vec<(String, String)> = p["options"]
            .as_array()
            .into_iter()
            .flatten()
            .map(|o| {
                let v = o["value"].as_str().or(o.as_str()).unwrap_or_default().to_string();
                (v.clone(), o["label"].as_str().map(str::to_string).unwrap_or(v))
            })
            .collect();
        let kind = match p["type"].as_str().unwrap_or("text") {
            "password" => Kind::Secret,
            "select" if !options.is_empty() => Kind::Select(options),
            "boolean" => Kind::Choice(vec![("false".into(), "No".into()), ("true".into(), "Yes".into())]),
            _ => Kind::Text,
        };
        // A field the form keeps under its parameter's name.
        let mut x = Field::new("", label, kind);
        x.placeholder = pname.to_string();
        x.hint = if generated.contains(&pname) { "Leave empty to generate one.".into() } else { p["description"].as_str().unwrap_or_default().into() };
        x.required = p["required"].as_bool() == Some(true) && !generated.contains(&pname);
        let default = p["default"].as_str().unwrap_or_default();
        match &x.kind {
            Kind::Secret => {}
            Kind::Select(_) | Kind::Choice(_) => x.choose(default),
            _ => x.value = default.into(),
        }
        fields.push(x);
    }
    let mut f = Form::new(
        "mk-addon-install",
        &format!("Install {}", a["name"].as_str().unwrap_or_default()),
        "POST",
        format!("/api/addons/{}/install", urlencode(id)),
        fields,
    );
    f.intro = format!(
        "Deploys {} {} as a Stack, with images pinned by digest. It needs about {} of memory and {}. Settings are stored encrypted; secrets left empty are generated and never shown here.",
        a["name"].as_str().unwrap_or_default(),
        a["version"].as_str().unwrap_or_default(),
        fp["memory"].as_str().unwrap_or("?"),
        fp["cpu"].as_str().unwrap_or("?")
    );
    if servers.is_empty() {
        f.intro.push_str(" Add a Docker Server first: add-ons run as Compose Stacks.");
        f.submit = String::new();
    } else {
        f.submit = "Install".into();
    }
    f.editing = false;
    f.done = "Installing the add-on. Follow it under Executions.".into();
    f.shape = |f, b| {
        let mut values = serde_json::Map::new();
        for x in f.fields.iter().filter(|x| x.key.is_empty() && !x.placeholder.is_empty() && x.kind != Kind::Note) {
            let v = match &x.kind {
                Kind::Select(_) | Kind::Choice(_) => x.choice().to_string(),
                _ => x.value.clone(),
            };
            values.insert(x.placeholder.clone(), v.into());
        }
        b["values"] = Value::Object(values);
    };
    f
}

#[cfg(test)]
mod market_tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn grants_follow_the_web() {
        let m = json!({"permissions": {"operations": ["stacks.read"]}, "egress": ["https://ha.lan via server"], "hooks": [{"id": "h", "authorization": true, "host": ["x"], "actAs": "admin"}],
            "connection": {"auth": [{"host": "ha.lan", "type": "bearer"}], "scopes": ["a"], "share": {"kind": "k", "fields": {"t": "s"}}},
            "handlers": {"sync": {"approval": {"x": 1}}, "read": {}}, "contributes": {"assets": {"a": 1}, "provisioners": [{"id": "p"}], "complianceChecks": [1]}});
        assert_eq!(
            grants(&m),
            vec![
                "operation:stacks.read",
                "egress:https://ha.lan via server",
                "hook:h",
                "hook:h:authorization",
                "hook:h:host:x",
                "hook:h:actAs:admin",
                "auth:ha.lan:bearer",
                "scopes",
                "approval:sync",
                "assets",
                "provisioner:p",
                "share:k:t=s",
                "compliance:checks"
            ]
        );
    }

    #[test]
    fn the_review_sends_the_reviewed_digest() {
        let offer = json!({"manifest": {"id": "ha", "name": "HA", "version": "2.0.0", "publisher": "p", "handlers": {}}, "source": "catalog:official", "sourceName": "WeManageIt", "tier": "official", "digest": "sha256:1"});
        let installed = json!({"id": "ha", "version": "1.0.0", "source": "catalog:mirror", "sourceName": "Mirror"});
        let mut f = review_form(&offer, Some(&installed));
        assert_eq!(f.submit, "Update");
        assert!(!f.check(), "replacing a plugin from another catalog must be ticked");
        f.fields.iter_mut().find(|x| x.kind == Kind::Check).unwrap().on = true;
        assert!(f.check());
        assert_eq!(f.body(), json!({"source": "catalog:official", "id": "ha", "version": "2.0.0", "digest": "sha256:1", "grants": [], "replaceSource": true}));
    }

    #[test]
    fn an_addon_sends_its_settings() {
        let a = json!({"id": "valkey", "name": "Valkey", "version": "8", "footprint": {"memory": "256 MB", "cpu": "0.5 CPU"}, "generated": ["password"],
            "parameters": [{"name": "password", "label": "Password", "type": "password"}, {"name": "maxmemory", "label": "Max memory", "default": "128mb"}]});
        let mut f = addon_form(&a, &json!([{"id": "e1", "name": "nas", "kind": "docker"}, {"id": "k", "name": "k8s", "kind": "kubernetes"}]));
        f.fields[0].choose("e1");
        assert!(f.check(), "a generated secret may stay empty");
        assert_eq!(f.body(), json!({"environmentId": "e1", "name": "wmi-valkey", "values": {"password": "", "maxmemory": "128mb"}}));
    }
}

// ---- Import ------------------------------------------------------------------------

/// Reads Komodo or Portainer once. The credentials are used for this read
/// only; Core keeps what the source returns, encrypted, with the import.
pub fn import_form() -> Form {
    let mut f = Form::new(
        "im-start",
        "Read a Source",
        "POST",
        "/api/imports",
        vec![
            Field::new("source", "Import from", Kind::Choice(vec![("komodo".into(), "Komodo".into()), ("portainer".into(), "Portainer".into())])),
            Field::text("address", "Address").required(),
            Field::text("key", "API key").required().hint("Settings → Profile → API keys, from an administrator so secrets and accounts are included"),
            Field { required: true, ..Field::new("secret", "API secret", Kind::Secret) },
            Field { required: true, ..Field::new("token", "Access token", Kind::Secret) }.hint("My account → Access tokens, from an administrator"),
            Field::new("", "", Kind::Note).hint(
                "Credentials are used for this read only and are not saved. What the source returns, including secrets, is stored encrypted with the import until you delete it. Uploading Komodo resource TOML files stays in the browser.",
            ),
        ],
    );
    f.editing = false;
    f.submit = "Read".into();
    f.done = "Read. Choose the import to map its servers and import its items.".into();
    f.adjust = |f| {
        let komodo = f.get("source").is_some_and(|x| x.choice() == "komodo");
        let name = if komodo { "Komodo" } else { "Portainer" };
        f.submit = format!("Read {name}");
        if let Some(a) = f.field("address") {
            a.label = format!("{name} address");
            a.hint = if komodo {
                "Komodo Core's URL, such as https://komodo.example.org".into()
            } else {
                "Portainer's URL, such as https://portainer.example.org:9443".into()
            };
        }
        for (key, show) in [("key", komodo), ("secret", komodo), ("token", !komodo)] {
            if let Some(x) = f.field(key) {
                x.hidden = !show;
            }
        }
    };
    f
}

/// Reads an import's plan (and the servers it can map to), then opens the
/// mapping or the choice of items.
fn import_plan(app: &App, map: bool, id: String) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let plan = client.call("GET", &format!("/api/imports/{}", urlencode(&id)), &[], None).await;
        let envs = client.call("GET", "/api/environments", &[], None).await.unwrap_or(Value::Null);
        on_ui(move |app, _| match plan {
            Ok(p) => app.open_form(if map { mapping_form(&p, &envs) } else { apply_form(&p) }),
            Err(e) => app.summary(format!("Not done: {}", crate::pages::explain(&e))),
        });
    });
}

pub fn mapping_form(plan: &Value, envs: &Value) -> Form {
    let docker = options(
        ("", "Not mapped"),
        &Value::Array(
            envs.as_array().or_else(|| envs["items"].as_array()).cloned().unwrap_or_default().into_iter().filter(|e| e["kind"] != "kubernetes").collect(),
        ),
        |e| e["name"].as_str().unwrap_or_default().to_string(),
    );
    let mut fields = vec![];
    for s in plan["servers"].as_array().into_iter().flatten() {
        let mut x = Field::new("", s["name"].as_str().unwrap_or_default(), Kind::Select(docker.clone()));
        x.choose(s["environmentId"].as_str().unwrap_or_default());
        fields.push(x);
    }
    if fields.is_empty() {
        fields.push(Field::new("", "", Kind::Note).hint("This import has no servers to map."));
    }
    let id = plan["id"].as_str().unwrap_or_default();
    let mut f = Form::new("im-map", "Map Servers", "PUT", format!("/api/imports/{}/mapping", urlencode(id)), fields);
    f.intro = "Choose the WeManageIt server each source server's resources go to. Items on an unmapped server cannot be imported.".into();
    f.data = plan.clone();
    f.shape = |f, b| {
        let mut servers = serde_json::Map::new();
        for s in f.data["servers"].as_array().into_iter().flatten() {
            let name = s["name"].as_str().unwrap_or_default();
            servers.insert(name.into(), f.get(name).map(|x| x.choice().to_string()).unwrap_or_default().into());
        }
        *b = serde_json::json!({"servers": servers, "version": f.data["version"]});
    };
    f.done = "Mapping saved.".into();
    f
}

/// The items to import: only new ones can be chosen; those Core suggests
/// start ticked.
pub fn apply_form(plan: &Value) -> Form {
    let items: Vec<Value> = plan["items"].as_array().cloned().unwrap_or_default();
    let new: Vec<&Value> = items.iter().filter(|i| i["status"] == "new").collect();
    let options: Vec<(String, String)> = new
        .iter()
        .map(|i| {
            let server = i["server"].as_str().filter(|s| !s.is_empty()).map(|s| format!(" · {s}")).unwrap_or_default();
            (
                i["key"].as_str().unwrap_or_default().to_string(),
                format!("{} ({}){server}", i["name"].as_str().unwrap_or_default(), i["kind"].as_str().unwrap_or_default()),
            )
        })
        .collect();
    let mut pick = Field::new("items", "Items to import", Kind::Checks(options));
    pick.picked = new.iter().map(|i| i["selected"].as_bool() == Some(true)).collect();
    let others = items.len() - new.len();
    let id = plan["id"].as_str().unwrap_or_default();
    let mut f = Form::new(
        "im-apply",
        "Import the Selected Items?",
        "POST",
        format!("/api/imports/{}/apply", urlencode(id)),
        vec![
            pick,
            Field {
                on: true,
                ..Field::new(
                    "deploy",
                    "Start containers and deploy stacks that were running at the source (when the environment does not already run them)",
                    Kind::Check,
                )
            },
        ],
    );
    f.intro = format!(
        "The chosen items are created in WeManageIt. Existing resources are not changed. Progress and results are saved in Executions.{}",
        if others > 0 { format!(" {others} item(s) are already here, need their server mapped, or are not supported.") } else { String::new() }
    );
    f.base = serde_json::json!({"version": plan["version"]});
    f.editing = false;
    f.submit = "Import".into();
    f.done = "Import started. Progress and results are in Executions.".into();
    f.adjust = |f| {
        let n = f.get("items").map(|x| x.picked.iter().filter(|p| **p).count()).unwrap_or(0);
        f.submit = format!("Import {n} Item(s)");
    };
    f
}

#[cfg(test)]
mod import_tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn reading_a_source_sends_only_its_credentials() {
        let mut f = import_form();
        f.field("source").unwrap().choose("portainer");
        (f.adjust)(&mut f);
        f.field("address").unwrap().value = "https://p:9443".into();
        f.field("token").unwrap().value = "t".into();
        assert!(f.check());
        assert_eq!(f.body(), json!({"source": "portainer", "address": "https://p:9443", "token": "t"}));
    }

    #[test]
    fn mapping_and_applying_follow_the_plan() {
        let plan = json!({"id": "i1", "version": 4, "servers": [{"name": "srv-a", "environmentId": ""}],
            "items": [{"key": "stack:a", "name": "a", "kind": "stack", "status": "new", "selected": true}, {"key": "stack:b", "name": "b", "kind": "stack", "status": "exists"}]});
        let mut m = mapping_form(&plan, &json!([{"id": "e1", "name": "nas", "kind": "docker"}]));
        m.fields[0].choose("e1");
        assert_eq!(m.body(), json!({"servers": {"srv-a": "e1"}, "version": 4}));
        let mut a = apply_form(&plan);
        (a.adjust)(&mut a);
        assert_eq!(a.submit, "Import 1 Item(s)");
        assert_eq!(a.body(), json!({"version": 4, "items": ["stack:a"], "deploy": true}));
    }
}
