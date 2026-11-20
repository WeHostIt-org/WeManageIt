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
    cards: false,
},
Look {
    slug: "git",
    tab: 0,
    add: Some(("gr-add", "Add Repository")),
    empty: Some((
        "Connect Your First Repository",
        "Add public or private repositories from any supported HTTPS Git server. Each repository can use its own account and deployment target.",
    )),
    side: None,
    edit: None,
    cards: true,
},
Look {
    slug: "git",
    tab: 1,
    add: Some(("ga-add", "Add Account")),
    empty: Some(("Keep Credentials Organized", "Save separate accounts for different providers, servers or teams. Tokens are encrypted and never included in account listings.")),
    side: None,
    edit: None,
    cards: true,
},
Look {
    slug: "webhooks",
    tab: 0,
    add: Some(("wh-add", "New Webhook")),
    empty: Some((
        "Connect a Push to an Action",
        "Save a repository, then create a webhook for its branch. Each push then fetches, deploys, refreshes or runs what you choose.",
    )),
    side: None,
    edit: None,
    cards: false,
}];

/// Opens the form a button names; false when it is not one of these.
pub fn open(app: &App, id: &str, item: Option<&Value>) -> bool {
    match id {
        "rg-add" => registry(app, None),
        "rg-edit" => registry(app, item.cloned()),
        "gr-add" => repository(app, None),
        "gr-edit" => repository(app, item.cloned()),
        "ga-add" => app.open_form(account_form(None)),
        "ga-edit" => app.open_form(account_form(item)),
        "wh-add" => webhook(app, None),
        "wh-edit" => webhook(app, item.cloned()),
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

pub fn repository_form(item: Option<&Value>, accounts: &Value, envs: &Value) -> Form {
    let providers = ["gitlab", "github", "gitea", "forgejo", "bitbucket", "generic"].iter().map(|p| (p.to_string(), p.to_string())).collect();
    let accounts = options(("", "Public repository — no account"), accounts, |a| {
        format!("{} · {}", a["name"].as_str().unwrap_or_default(), a["address"].as_str().unwrap_or_default())
    });
    let envs = options(("", "Sync only"), envs, |e| e["name"].as_str().unwrap_or_default().to_string());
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
        Field::new("", "", Kind::Note).hint(
            "Saving changes clears the previous snapshot. Pending jobs with the old configuration will fail for review. A deployment uses the configured project name and can update an existing project with that name.",
        ),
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
