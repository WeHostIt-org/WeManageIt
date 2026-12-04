//! Environments as the web's page: a card for each Docker or Kubernetes
//! environment (whether it answers, how it connects, what it refuses, its
//! tags and details, and how much it runs), then Talos Clusters From Sidero
//! Omni for administrators. Connecting, editing, security restrictions,
//! details, the Omni connection and new Talos clusters are the shared form
//! layer's dialogs. Forgetting an environment, deleting a Talos cluster and
//! disconnecting Omni are permanent, so they stay in the browser.

use std::collections::HashMap;
use std::sync::Mutex;

use serde_json::{json, Value};
use slint::{ModelRc, SharedString, VecModel};
use wemanageit::Client;

use crate::forms::{Field, Form, Kind, Reveal};
use crate::{AppState, EnvCard, EnvRow, OmniRow};

/// What a security restriction refuses: (key, label, what it covers).
pub const RULES: [(&str, &str, &str); 8] = [
    ("denyBindMounts", "Bind mounts", "Host paths mounted into containers. Named volumes stay allowed."),
    ("denyPrivileged", "Privileged containers", "Full access to the host."),
    ("denyHostNamespaces", "Host namespaces", "The host's network, process, IPC, UTS and user namespaces."),
    ("denyDevices", "Host devices", "Device mappings, device rules and GPUs."),
    ("denyCapabilities", "Added capabilities", "Extra kernel capabilities, security options such as unconfined profiles, and sysctls."),
    ("denyTerminals", "Terminals and commands", "Container and Server terminals, and one-off commands."),
    ("denyHostShells", "Host shells", "Shells through the agent on the Server. Teleport terminals stay allowed."),
    ("denyTeleport", "Teleport terminals", "Server terminals opened through Teleport."),
];

#[derive(Clone, Default)]
pub struct View {
    pub envs: Vec<Value>,
    pub health: HashMap<String, Value>,
    pub failures: HashMap<String, String>,
    pub details: HashMap<String, Value>,
    pub omni: Option<Value>,
    pub omni_error: String,
    pub error: String,
    pub loaded: bool,
    /// The edition does not run Containers, so engines are not checked.
    pub unchecked: bool,
}

static VIEW: Mutex<Option<View>> = Mutex::new(None);

pub fn view() -> View {
    VIEW.lock().ok().and_then(|v| v.clone()).unwrap_or_default()
}

pub fn keep(v: View) {
    if let Ok(mut slot) = VIEW.lock() {
        *slot = Some(v);
    }
}

fn s(v: &Value, k: &str) -> String {
    v[k].as_str().unwrap_or_default().to_string()
}

/// The environment shown at this place on the page.
pub fn env(i: i32) -> Option<Value> {
    view().envs.get(i.max(0) as usize).cloned()
}

/// Reads the environments, each one's health, their details and Omni.
pub async fn fetch(client: &Client) -> View {
    let mut v = View { loaded: true, ..Default::default() };
    match client.call("GET", "/api/environments", &[], None).await {
        Ok(Value::Array(a)) => v.envs = a,
        Ok(_) => {}
        Err(e) => {
            v.error = crate::pages::explain(&e);
            return v;
        }
    }
    // Engine health is the Containers module's (and a cluster's, the
    // Kubernetes module's); Omni is Kubernetes'. Each only where the
    // edition runs it.
    let (engines, kube) = (crate::nav::serves_module("containers"), crate::nav::serves_module("kubernetes"));
    let ids: Vec<String> = v.envs.iter().filter(|e| if s(e, "kind") == "kubernetes" { kube } else { engines }).map(|e| s(e, "id")).collect();
    let health = futures_util::future::join_all(ids.iter().map(|id| {
        let path = format!("/api/environments/{}/health", crate::search::encode(id));
        async move { client.call("GET", &path, &[], None).await }
    }))
    .await;
    for (id, h) in ids.iter().zip(health) {
        match h {
            Ok(x) => {
                v.health.insert(id.clone(), x);
            }
            Err(e) => {
                v.failures.insert(id.clone(), crate::pages::explain(&e));
            }
        }
    }
    let (details, omni) = tokio::join!(client.call("GET", "/api/resources", &[("kind", "environment"), ("limit", "500"), ("offset", "0")], None), async {
        if kube {
            Some(client.call("GET", "/api/kubernetes/omni", &[], None).await)
        } else {
            None
        }
    });
    if let Ok(page) = details {
        for r in page["items"].as_array().into_iter().flatten() {
            v.details.insert(s(r, "id"), r.clone());
        }
    }
    match omni {
        Some(Ok(o)) => v.omni = Some(o),
        Some(Err(e)) => v.omni_error = crate::pages::explain(&e),
        None => {}
    }
    v.unchecked = !engines;
    v
}

/// A check-in interval as the web's: 30s, 5m, 1h.
pub fn every(secs: i64) -> String {
    if secs > 0 && secs % 3600 == 0 {
        format!("{}h", secs / 3600)
    } else if secs > 0 && secs % 60 == 0 {
        format!("{}m", secs / 60)
    } else {
        format!("{secs}s")
    }
}

/// "Refuses privileged containers, host shells", or empty.
pub fn refuses(e: &Value) -> String {
    let on: Vec<&str> = RULES.iter().filter(|r| e["security"][r.0].as_bool() == Some(true)).map(|r| r.1).collect();
    if on.is_empty() {
        String::new()
    } else {
        format!("Refuses {}", on.join(", ").to_lowercase())
    }
}

/// How many lines a text takes when wrapped at about `per` letters.
pub fn lines(text: &str, per: usize) -> i32 {
    let mut n = 1;
    let mut used = 0;
    for w in text.split_whitespace() {
        let len = w.chars().count();
        if used > 0 && used + 1 + len > per {
            n += 1;
            used = len;
        } else {
            used += if used > 0 { len + 1 } else { len };
        }
    }
    n
}

/// Letters a line of a card holds at 14 pixels.
const PER_LINE: usize = 40;

/// The card of one environment.
pub fn card(e: &Value, v: &View, admin: bool, offset: i64) -> EnvCard {
    let id = s(e, "id");
    let kube = s(e, "kind") == "kubernetes";
    let h = v.health.get(&id);
    let fail = v.failures.get(&id);
    let mut kind = if kube {
        "Kubernetes cluster".to_string()
    } else if h.is_some_and(|h| s(h, "engine") == "Podman") {
        let h = h.unwrap_or(&Value::Null);
        format!("Podman {} (Docker API {})", s(h, "version"), s(h, "apiVersion"))
    } else {
        "Docker engine".to_string()
    };
    let c = &e["connection"];
    if c.is_object() {
        if s(c, "mode") == "async" {
            kind += &format!(" · Async agent, checks in every {}", every(c["checkinSeconds"].as_i64().unwrap_or(0)));
        } else {
            kind += " · Standard agent";
        }
    }
    let asleep = if s(c, "mode") == "async" && c["asleep"].as_bool() == Some(true) {
        let at = s(c, "snapshotAt");
        let when = if at.is_empty() {
            "its next check-in".to_string()
        } else {
            let full = crate::hosts::when(&at, offset);
            full.split_once(", ").map(|(_, t)| t.to_string()).unwrap_or(full)
        };
        format!("Asleep. Showing the snapshot from {when}.")
    } else {
        String::new()
    };
    let refuses = refuses(e);
    let (badge, tone) = if h.is_some() {
        ("Connected", 1)
    } else if fail.is_some() {
        ("Unreachable", 3)
    } else if v.unchecked && !kube {
        // The edition does not run Containers, so no engine is checked.
        ("", 0)
    } else {
        ("Checking", 0)
    };
    let d = v.details.get(&id);
    let description = d.map(|d| s(d, "description")).unwrap_or_default();
    let links: Vec<SharedString> = d.and_then(|d| d["links"].as_array()).into_iter().flatten().map(|l| SharedString::from(s(l, "title"))).collect();
    let details = match d {
        Some(_) if admin => {
            if description.is_empty() && links.is_empty() {
                "Add Details"
            } else {
                "Edit Details"
            }
        }
        _ => "",
    };
    let error = match fail {
        Some(f) => f.clone(),
        None if kube => "Contacting cluster…".into(),
        None if v.unchecked => String::new(),
        None => "Contacting Docker engine…".into(),
    };
    let tags: Vec<SharedString> = e["tags"].as_array().into_iter().flatten().filter_map(Value::as_str).map(SharedString::from).collect();
    let n = |k: &str| h.and_then(|h| h[k].as_i64()).unwrap_or(0);
    EnvCard {
        name: s(e, "name").into(),
        endpoint: s(e, "endpoint").into(),
        kind: kind.into(),
        asleep_lines: lines(&asleep, PER_LINE),
        asleep: asleep.into(),
        refuses_lines: lines(&refuses, PER_LINE - 3),
        refuses: refuses.into(),
        tags: ModelRc::new(VecModel::from(tags)),
        badge: badge.into(),
        tone,
        description_lines: lines(&description, PER_LINE),
        description: description.into(),
        links: ModelRc::new(VecModel::from(links)),
        details: details.into(),
        facts: h.is_some(),
        running: n("running").to_string().into(),
        running_label: if kube { "pods running" } else { "running" }.into(),
        cpus: n("cpus").to_string().into(),
        memory: ((n("memory") as f64) / 1_073_741_824.0).round().to_string().into(),
        error_lines: lines(&error, PER_LINE).min(4),
        error: error.into(),
        kube,
        secure: s(e, "kind") == "docker",
    }
}

/// A Talos cluster's row.
fn omni_row(c: &Value, now: i64) -> OmniRow {
    let (state, level) = match s(c, "state").as_str() {
        "ready" => ("Connected", 3),
        "error" => ("Not connected", 2),
        _ => ("Provisioning", 1),
    };
    OmniRow {
        name: s(c, "name").into(),
        state: state.into(),
        level,
        message: s(c, "message").into(),
        created: crate::infra::ago(&s(c, "createdAt"), now).into(),
        provisioning: s(c, "state") == "provisioning",
    }
}

pub fn draw(st: &AppState, v: &View, admin: bool, now: i64, offset: i64) {
    st.set_envs_on(true);
    st.set_envs_loaded(v.loaded);
    st.set_envs_admin(admin);
    st.set_envs_omni(crate::nav::serves_module("kubernetes"));
    st.set_envs_containers(crate::nav::serves_module("containers"));
    st.set_envs_error(v.error.as_str().into());
    let cards: Vec<EnvCard> = v.envs.iter().map(|e| card(e, v, admin, offset)).collect();
    let rows: Vec<EnvRow> = cards
        .chunks(3)
        .enumerate()
        .map(|(i, c)| EnvRow {
            cards: ModelRc::new(VecModel::from(c.to_vec())),
            first: (i * 3) as i32,
            fill: ModelRc::new(VecModel::from(vec![0; 3 - c.len()])),
        })
        .collect();
    st.set_envs_rows(ModelRc::new(VecModel::from(rows)));
    let o = v.omni.clone().unwrap_or(Value::Null);
    let connected = o["connected"].as_bool() == Some(true);
    st.set_omni_connected(connected);
    st.set_omni_meta(if connected { s(&o, "endpoint") } else { "Not connected".into() }.into());
    let error = if !v.omni_error.is_empty() { v.omni_error.clone() } else { s(&o, "problem") };
    st.set_omni_error(error.into());
    let clusters: Vec<OmniRow> = o["clusters"].as_array().into_iter().flatten().map(|c| omni_row(c, now)).collect();
    st.set_omni_note(
        if v.omni.is_some() && clusters.is_empty() {
            if connected {
                "No clusters yet. New clusters are built from Omni machine classes and connected here once Omni reports them ready."
            } else {
                "Connect Omni with a service account key to provision Talos Linux clusters on its machines."
            }
        } else {
            ""
        }
        .into(),
    );
    st.set_omni_rows(ModelRc::new(VecModel::from(clusters)));
}

pub fn clear(st: &AppState) {
    st.set_envs_on(false);
}

/// The Talos cluster at this row.
pub fn cluster(i: i32) -> Option<Value> {
    view().omni.and_then(|o| o["clusters"].get(i.max(0) as usize).cloned())
}

// The forms.

const CONNECTIONS: [(&str, &str); 6] = [
    ("agent", "Linux server (install script)"),
    ("docker", "Docker engine"),
    ("kubernetes", "Kubernetes API"),
    ("kubeconfig", "Import kubeconfig"),
    ("cloud", "Managed cluster (EKS, AKS, GKE)"),
    ("socket", "Docker host through a read-only socket proxy"),
];

/// The provider fields of a managed cluster: (key, label, hint, provider,
/// secret).
const CLOUD: [(&str, &str, &str, &str, bool); 12] = [
    ("auth.cluster", "Cluster name", "", "*", false),
    ("auth.region", "Region", "Such as eu-west-1.", "eks", false),
    (
        "auth.accessKeyId",
        "Access key ID",
        "An IAM user or role key that may describe the cluster and is mapped to a Kubernetes group with an EKS access entry.",
        "eks",
        false,
    ),
    ("auth.secretAccessKey", "Secret access key", "", "eks", true),
    ("auth.subscriptionId", "Subscription ID", "", "aks", false),
    ("auth.resourceGroup", "Resource group", "", "aks", false),
    ("auth.tenantId", "Tenant ID", "", "aks", false),
    (
        "auth.clientId",
        "Client ID",
        "A service principal with the Azure Kubernetes Service Cluster User role and a Kubernetes role (Entra ID integration).",
        "aks",
        false,
    ),
    ("auth.clientSecret", "Client secret", "", "aks", true),
    ("auth.project", "Project ID", "", "gke", false),
    ("auth.location", "Region or zone", "Such as europe-west1.", "gke", false),
    ("auth.serviceAccountJson", "Service account key", "The JSON key of a service account with the Kubernetes Engine Developer role, or more.", "gke", true),
];

const PROVIDERS: [(&str, &str); 3] = [("eks", "Amazon EKS"), ("aks", "Azure AKS"), ("gke", "Google GKE")];

fn opts(list: &[(&str, &str)]) -> Vec<(String, String)> {
    list.iter().map(|(a, b)| (a.to_string(), b.to_string())).collect()
}

fn tags_of(text: &str) -> Value {
    json!(text.split(',').map(str::trim).filter(|t| !t.is_empty()).collect::<Vec<_>>())
}

fn pem(key: &'static str, label: &str) -> Field {
    Field::new(key, label, Kind::Multi).required()
}

/// Connect an Environment: one form for every way of connecting, showing
/// the fields of the chosen one. `origin` is Core's address, which the
/// install command connects back to.
pub fn connect_form(origin: &str) -> Form {
    // Kubernetes connections only where the edition runs Kubernetes.
    let kube = crate::nav::serves_module("kubernetes");
    let kinds: Vec<(&str, &str)> = CONNECTIONS.iter().copied().filter(|(k, _)| kube || !matches!(*k, "kubernetes" | "kubeconfig" | "cloud")).collect();
    let mut type_ = Field::new("", "Connection", Kind::Radio(opts(&kinds)));
    // In a box with its name on the border, as the web's fieldset.
    type_.item = 14;
    type_.chosen = 0;
    let mut fields = vec![
        type_,
        // The install script's, a plain paragraph as the web's.
        {
            let mut n = Field::new("", "", Kind::Note)
                .hint("Generate a command to paste on a Linux Server. It installs the agent, enrols the Server and adds it here as an environment.");
            n.item = 13;
            n
        },
        Field::text("agent.name", "Server name")
            .hint("Optional; defaults to the Server's hostname. Names must be unique.")
            .placeholder("production-toronto-01"),
        Field::text("agent.tags", "Tags").hint("Separate tags with commas.").placeholder("production, toronto"),
        {
            let mut m = Field::new("method", "Install as", Kind::Radio(opts(&[("systemd", "System service (systemd)"), ("docker", "Docker container")])));
            m.item = 14;
            m
        },
        {
            let mut h = Field::new("", "What Should This Server Allow?", Kind::Note);
            h.item = 2;
            h
        },
        Field::new("", "", Kind::Note)
            .hint(&format!("These are set on the Server, not from {}: change them later with Change Agent Options on the Server.", crate::nav::product())),
    ];
    // The options a new Server can start with, as the web's list; only
    // Restrict Docker is on at first.
    let allow: Vec<&crate::agentopts::Opt> = crate::agentopts::OPTIONS.iter().filter(|o| !crate::agentopts::install_key(o.id).is_empty()).collect();
    for (i, o) in allow.iter().enumerate() {
        let mut x = Field::new("", o.name, Kind::Check).hint(o.about);
        x.item = 12;
        x.group = "allow";
        x.on = o.id == "docker-restricted";
        x.frame = if i == 0 {
            1
        } else if i == allow.len() - 1 {
            3
        } else {
            2
        };
        fields.push(x);
    }
    {
        let mut w = Field::new("", "", Kind::Note);
        w.group = "allow-warn";
        w.error = "Image builds are refused while Docker is restricted; untick Restrict Docker for a build server.".into();
        w.hidden = true;
        fields.push(w);
    }
    fields.extend([
        {
            let mut f = Field::new("hours", "Command valid for", Kind::Select(opts(&[("1", "1 hour"), ("24", "24 hours"), ("168", "7 days")])));
            f.chosen = 1;
            f
        },
        // A direct connection's.
        Field::text("name", "Environment name").placeholder("Production · Toronto").required(),
        Field::text("endpoint", "Docker endpoint").value("unix:///var/run/docker.sock").required(),
        Field::new("kubeconfig", "Kubeconfig", Kind::Multi)
            .hint("Paste it. Embedded certificates and tokens are needed: kubectl config view --minify --flatten --raw. Only the chosen context is kept, encrypted.")
            .required(),
        Field::new("context", "Context", Kind::Select(vec![])).hint("Read Contexts lists the kubeconfig's contexts.").required(),
        Field::new("provider", "Provider", Kind::Select(opts(&PROVIDERS))),
    ]);
    for (key, label, hint, _, secret) in CLOUD {
        fields.push(Field::new(key, label, if secret { Kind::Secret } else { Kind::Text }).hint(hint).required());
    }
    fields.extend([
        Field::new("", "", Kind::Note).hint("WeManageIt reads the cluster's address from the provider, stores the credentials encrypted and signs in with short-lived tokens."),
        Field::text("tags", "Tags").hint("Separate tags with commas.").placeholder("production, toronto"),
        Field::new("tls.ca", "CA certificate (PEM)", Kind::Multi).required(),
        Field::new("auth", "Authenticate with", Kind::Radio(opts(&[("token", "Bearer token"), ("certificate", "Client certificate")]))),
        Field::new("tls.token", "Bearer token", Kind::Secret).hint("A service account token with read access. Encrypted at rest and never returned.").required(),
        pem("tls.certificate", "Client certificate (PEM)"),
        Field::new("tls.key", "Client private key (PEM)", Kind::Secret).hint("Encrypted at rest and never returned through the API.").required(),
        Field::new("", "", Kind::Note).hint(
            &format!("A host you cannot install an agent on, such as a NAS or a customer's server, can be watched through a read-only Docker socket proxy. {} then reads its containers' state for container monitors, and nothing else. These hosts are not environments: they can be watched but not managed, so they do not appear in Infrastructure. You add them under Status.", crate::nav::product()),
        ),
    ]);
    let mut f = Form::new("env-connect", "Connect an Environment", "POST", "/api/environments", fields);
    f.data = json!({ "origin": origin, "existing": Value::Null });
    f.adjust = adjust;
    f.shape = shape;
    f.done = "Environment saved.".into();
    f
}

/// Connect an Environment opened on the Kubernetes API choice, as the
/// Kubernetes page's Connect Cluster.
pub fn connect_cluster_form(origin: &str) -> Form {
    let mut f = connect_form(origin);
    f.fields[0].chosen = CONNECTIONS.iter().position(|c| c.0 == "kubernetes").unwrap_or(0);
    f
}

/// Edit Environment: its name, endpoint, tags and, when asked, new
/// credentials (the saved ones are never shown).
pub fn edit_form(e: &Value) -> Form {
    let mut f = connect_form("");
    f.title = "Edit Environment".into();
    let kube = s(e, "kind") == "kubernetes";
    f.fields[0].choose(if kube { "kubernetes" } else { "docker" });
    f.fields[0].hidden = true;
    if let Some(x) = f.field("name") {
        x.value = s(e, "name");
    }
    if let Some(x) = f.field("endpoint") {
        x.value = s(e, "endpoint");
    }
    if let Some(x) = f.field("tags") {
        x.value = e["tags"].as_array().into_iter().flatten().filter_map(Value::as_str).collect::<Vec<_>>().join(", ");
    }
    let mut replace = Field::new("", "Replace saved credentials", Kind::Check);
    replace.hidden = true;
    f.fields.insert(1, replace);
    f.method = "PUT";
    f.editing = true;
    f.data["existing"] = e.clone();
    f.done = "Environment saved.".into();
    (f.adjust)(&mut f);
    f
}

fn show(f: &mut Form, label: &str, on: bool) {
    for x in f.fields.iter_mut().filter(|x| x.label == label || x.key == label || (!x.hint.is_empty() && x.hint.starts_with(label))) {
        x.hidden = !on;
    }
}

/// Keeps the connection form to the fields of the chosen connection.
fn adjust(f: &mut Form) {
    let kind = f.fields[0].choice().to_string();
    let existing = f.data["existing"].clone();
    let editing = existing.is_object();
    let endpoint = f.get("endpoint").map(|x| x.value.clone()).unwrap_or_default();
    let agent_env = endpoint.starts_with("agent://");
    let remote = kind == "docker" && endpoint.starts_with("https:");
    let has_tls = existing["hasTLS"].as_bool() == Some(true);
    let replace = f.get("Replace saved credentials").map(|x| x.on).unwrap_or(false);
    let credentials = !has_tls || replace;
    let method = f.get("Install as").map(|x| x.choice() == "docker").unwrap_or(false);
    let provider = f.get("Provider").map(|x| x.choice().to_string()).unwrap_or_default();
    let token = f.get("Authenticate with").map(|x| x.choice() == "token").unwrap_or(true);
    let agent = kind == "agent";
    let direct = kind == "docker" || kind == "kubernetes";
    show(f, "Generate a command", agent);
    for l in ["Server name", "Install as", "What Should This Server Allow?", "Command valid for"] {
        show(f, l, agent);
    }
    // The option list: what was ticked is kept in data between changes.
    let before: std::collections::BTreeSet<String> = match f.data["allowTicked"].as_array() {
        Some(l) => l.iter().filter_map(|x| x.as_str()).map(str::to_string).collect(),
        None => ["docker-restricted".to_string()].into(),
    };
    let now = {
        let mut rows: Vec<&mut Field> = f.fields.iter_mut().filter(|x| x.group == "allow").collect();
        let now = crate::agentopts::tick_rows(&mut rows, &before, if method { "docker" } else { "systemd" });
        for x in rows {
            x.hidden = !agent;
        }
        now
    };
    for x in f.fields.iter_mut().filter(|x| x.group == "allow-warn") {
        x.hidden = !(agent && now.contains("builds") && now.contains("docker-restricted"));
    }
    if let Some(n) = f.fields.iter_mut().find(|x| x.hint.starts_with("These are set on the Server")) {
        n.hidden = !agent;
    }
    f.data["allowTicked"] = json!(now.iter().collect::<Vec<_>>());
    show(f, "Environment name", !agent && kind != "socket");
    show(f, "Docker endpoint", direct);
    show(f, "Kubernetes API server", direct);
    show(f, "Kubeconfig", kind == "kubeconfig");
    show(f, "Context", kind == "kubeconfig");
    show(f, "Provider", kind == "cloud");
    for (key, _, _, p, _) in CLOUD {
        let on = kind == "cloud" && (p == "*" || p == provider);
        if let Some(x) = f.field(key) {
            x.hidden = !on;
        }
    }
    show(f, "WeManageIt reads the cluster", kind == "cloud");
    if let Some(x) = f.field("agent.tags") {
        x.hidden = !agent;
    }
    if let Some(x) = f.field("tags") {
        x.hidden = agent || kind == "socket";
    }
    show(f, "A host you cannot install", kind == "socket");
    show(f, "Replace saved credentials", editing && (remote || kind == "kubernetes") && has_tls && !agent_env);
    let tls_docker = remote && credentials;
    let tls_kube = kind == "kubernetes" && credentials && !agent_env;
    if let Some(x) = f.field("tls.ca") {
        x.hidden = !(tls_docker || tls_kube);
        x.label = if tls_kube { "Cluster CA certificate (PEM)" } else { "CA certificate (PEM)" }.into();
        x.hint = if tls_kube { "Optional when the API server uses a publicly trusted certificate." } else { "" }.into();
        x.required = tls_docker;
    }
    show(f, "Authenticate with", tls_kube);
    show(f, "tls.token", tls_kube && token);
    show(f, "tls.certificate", tls_docker || (tls_kube && !token));
    show(f, "tls.key", tls_docker || (tls_kube && !token));
    // The endpoint's label and hint follow the connection.
    let kube = kind == "kubernetes";
    if let Some(x) = f.field("endpoint") {
        x.label = if kube { "Kubernetes API server" } else { "Docker endpoint" }.into();
        x.placeholder = if kube { "https://k8s.example.com:6443" } else { "" }.into();
        x.disabled = agent_env;
        x.hint = if agent_env {
            "Managed by an outbound agent. Connection identity cannot be changed."
        } else if kube {
            "HTTPS address of the API server, such as https://k8s.example.com:6443."
        } else {
            "Use a mounted local socket (Docker: unix:///var/run/docker.sock; Podman: unix:///run/podman/podman.sock, or a rootless one under /run/user/<uid>/) or an HTTPS Docker API secured with client certificates."
        }
        .into();
    }
    if let Some(x) = f.field("name") {
        x.required = kind != "kubeconfig";
        x.hint = if kind == "kubeconfig" { "Optional; defaults to the context name." } else { "" }.into();
    }
    if editing {
        f.method = "PUT";
        f.path = format!("/api/{}/{}", if agent_env { "agents" } else { "environments" }, crate::search::encode(&s(&existing, "id")));
    } else {
        f.method = "POST";
        f.path = match kind.as_str() {
            "agent" => "/api/agents/install",
            "kubeconfig" => "/api/kubeconfig/import",
            "cloud" => "/api/kubernetes/cloud",
            _ => "/api/environments",
        }
        .into();
    }
    f.submit = match kind.as_str() {
        "agent" => "Generate Install Command",
        "kubeconfig" => "Import Cluster",
        "socket" => "Open Status → Docker Sockets",
        _ => "Save Environment",
    }
    .into();
    f.local = if kind == "socket" {
        Some(|app, _| {
            app.close_form();
            crate::on_ui(|app, _| app.open_hash("Docker sockets"));
        })
    } else {
        None
    };
    f.buttons = if kind == "kubeconfig" { vec![("env-contexts", "Read Contexts".into())] } else { vec![] };
    f.reveal = (kind == "agent").then_some(Reveal {
        pointer: "/command",
        title: "Install Command",
        note: "Run this on the Linux Server as a user who can use sudo. It installs the agent, enrols it and connects it here; no inbound port is needed. It contains a single-use onboarding key and is shown once.",
    });
    f.done = if agent { "Install command made. The Server appears here once it connects." } else { "Environment saved." }.into();
}

fn val(f: &Form, key: &str) -> String {
    f.get(key).map(|x| x.value.trim().to_string()).unwrap_or_default()
}

/// Builds the body Core takes for the chosen connection.
fn shape(f: &Form, body: &mut Value) {
    let kind = f.fields[0].choice().to_string();
    let existing = &f.data["existing"];
    let editing = existing.is_object();
    let tags = tags_of(&val(f, "tags"));
    *body = match kind.as_str() {
        "agent" => {
            let systemd = f.get("Install as").map(|x| x.choice() != "docker").unwrap_or(true);
            let mut b = json!({
                "name": val(f, "agent.name"),
                "tags": tags_of(&val(f, "agent.tags")),
                "core": f.data["origin"],
                "method": if systemd { "systemd" } else { "docker" },
                "hours": f.get("hours").and_then(|x| x.choice().parse::<i64>().ok()).unwrap_or(24),
            });
            // Every option a new Server can start with, on when ticked and
            // the method can carry it.
            for x in f.fields.iter().filter(|x| x.group == "allow") {
                if let Some(o) = crate::agentopts::OPTIONS.iter().find(|o| o.name == x.label) {
                    b[crate::agentopts::install_key(o.id)] = json!(x.on && crate::agentopts::available(o, if systemd { "systemd" } else { "docker" }));
                }
            }
            b
        }
        "kubeconfig" => {
            json!({ "name": val(f, "name"), "kubeconfig": f.get("kubeconfig").map(|x| x.value.clone()).unwrap_or_default(), "context": f.get("context").map(|x| x.choice().to_string()).unwrap_or_default(), "tags": tags })
        }
        "cloud" => {
            let provider = f.get("Provider").map(|x| x.choice().to_string()).unwrap_or_default();
            let mut auth = json!({ "provider": provider });
            for (key, ..) in CLOUD.iter().filter(|c| c.3 == "*" || c.3 == provider) {
                auth[key.trim_start_matches("auth.")] = json!(f.get(key).map(|x| x.value.clone()).unwrap_or_default());
            }
            json!({ "name": val(f, "name"), "tags": tags, "auth": auth })
        }
        _ => {
            let mut out = json!({ "name": val(f, "name"), "tags": tags });
            let endpoint = val(f, "endpoint");
            if !endpoint.starts_with("agent://") {
                out["endpoint"] = json!(endpoint);
            }
            if !editing {
                out["kind"] = json!(kind);
            }
            let shown = |k: &str| f.get(k).is_some_and(|x| !x.hidden);
            if shown("tls.ca") {
                let mut tls = json!({ "ca": f.get("tls.ca").map(|x| x.value.clone()).unwrap_or_default() });
                for k in ["tls.token", "tls.certificate", "tls.key"] {
                    if shown(k) {
                        tls[k.trim_start_matches("tls.")] = json!(f.get(k).map(|x| x.value.clone()).unwrap_or_default());
                    }
                }
                out["tls"] = tls;
            }
            out
        }
    };
}

/// Fills the Context choice from Core's reading of the kubeconfig.
pub fn contexts(f: &mut Form, list: &Value) {
    let items: Vec<&Value> = list.as_array().into_iter().flatten().collect();
    let options: Vec<(String, String)> = items
        .iter()
        .filter(|c| s(c, "problem").is_empty())
        .map(|c| {
            let mut label = format!("{} · {}", s(c, "name"), if s(c, "server").is_empty() { s(c, "cluster") } else { s(c, "server") });
            if !s(c, "auth").is_empty() {
                label += &format!(" · {}", s(c, "auth"));
            }
            (s(c, "name"), label)
        })
        .collect();
    let problems: Vec<String> = items.iter().filter(|c| !s(c, "problem").is_empty()).map(|c| format!("{}: {}", s(c, "name"), s(c, "problem"))).collect();
    let current = items.iter().find(|c| c["current"].as_bool() == Some(true) && s(c, "problem").is_empty()).map(|c| s(c, "name"));
    if let Some(x) = f.field("context") {
        x.kind = Kind::Select(options);
        x.chosen = 0;
        if let Some(c) = current {
            x.choose(&c);
        }
        x.hint = if problems.is_empty() { String::new() } else { format!("Not usable: {}.", problems.join("; ")) };
    }
}

/// Security Restrictions: what the environment refuses, for everyone.
pub fn security_form(e: &Value) -> Form {
    let mut fields = vec![Field::new("", "Refuse", Kind::Note)];
    fields.extend(RULES.into_iter().map(|(key, label, hint)| {
        let mut x = Field::new(key, label, Kind::Check).hint(hint);
        x.on = e["security"][key].as_bool() == Some(true);
        x
    }));
    let mut f = Form::new(
        "env-security",
        &format!("Security Restrictions · {}", s(e, "name")),
        "PUT",
        format!("/api/environments/{}/security", crate::search::encode(&s(e, "id"))),
        fields,
    );
    f.intro = "Refused on this environment for everyone, administrators included: container edits, Compose Stacks, Git deployments, resource syncs, Procedures and moves. Existing containers keep running; replacing one that breaks a restriction is refused. Changes are recorded in Activity.".into();
    f.submit = "Save Restrictions".into();
    f.done = "Security restrictions saved.".into();
    f
}

/// The quick link rows' fields: (title, address).
const LINKS: [(&str, &str); 10] = [
    ("link0.title", "link0.url"),
    ("link1.title", "link1.url"),
    ("link2.title", "link2.url"),
    ("link3.title", "link3.url"),
    ("link4.title", "link4.url"),
    ("link5.title", "link5.url"),
    ("link6.title", "link6.url"),
    ("link7.title", "link7.url"),
    ("link8.title", "link8.url"),
    ("link9.title", "link9.url"),
];

fn web_address(t: &str) -> bool {
    t.starts_with("https://") || t.starts_with("http://")
}

/// Details: the description, tags and quick links of an environment.
pub fn details_form(d: &Value) -> Form {
    let links: Vec<Value> = d["links"].as_array().cloned().unwrap_or_default();
    let mut fields = vec![
        Field::new("description", "Description", Kind::Multi)
            .hint("Up to 500 characters.")
            .value(&s(d, "description"))
            .valid(|t| t.chars().count() <= 500, "Keep it to 500 characters."),
        Field::text("tags", "Tags")
            .hint("Comma separated, up to 20. These are the environment's tags, also used by Servers and Procedures.")
            .value(&d["tags"].as_array().into_iter().flatten().filter_map(Value::as_str).collect::<Vec<_>>().join(", "))
            .valid(|t| t.split(',').filter(|x| !x.trim().is_empty()).count() <= 20, "Up to 20 tags."),
    ];
    for (i, (title, url)) in LINKS.iter().enumerate() {
        let l = links.get(i);
        fields.push(
            Field::text(title, if i == 0 { "Quick Links" } else { "" }).placeholder("Runbook").value(&l.map(|l| s(l, "title")).unwrap_or_default()).half(),
        );
        fields.push(
            Field::text(url, if i == 0 { " " } else { "" })
                .placeholder("https://")
                .value(&l.map(|l| s(l, "url")).unwrap_or_default())
                .valid(web_address, "Enter an address starting https://.")
                .half(),
        );
    }
    let mut f = Form::new(
        "env-details",
        &format!("Details · {}", s(d, "name")),
        "PUT",
        format!("/api/resources/environment/{}", crate::search::encode(&s(d, "id"))),
        fields,
    );
    f.data = json!({ "links": links.len().max(1) });
    f.submit = "Save Details".into();
    f.done = "Details saved.".into();
    f.adjust = |f| {
        let n = f.data["links"].as_u64().unwrap_or(1) as usize;
        for (i, (title, url)) in LINKS.iter().enumerate() {
            for k in [title, url] {
                if let Some(x) = f.field(k) {
                    x.hidden = i >= n;
                }
            }
        }
        f.buttons = if n < LINKS.len() { vec![("env-add-link", "+  Add Link".into())] } else { vec![] };
    };
    f.shape = |f, body| {
        body["tags"] = tags_of(body["tags"].as_str().unwrap_or_default());
        let mut links = vec![];
        for (title, url) in LINKS {
            let (t, u) = (val(f, title), val(f, url));
            if !u.is_empty() {
                links.push(json!({ "title": t, "url": u }));
            }
            if let Some(o) = body.as_object_mut() {
                o.remove(title.split('.').next().unwrap_or_default());
            }
        }
        body["links"] = json!(links);
    };
    f
}

/// Add Link: one more quick link row.
pub fn add_link(f: &mut Form) {
    let n = f.data["links"].as_u64().unwrap_or(1) + 1;
    f.data["links"] = json!(n.min(LINKS.len() as u64));
    (f.adjust)(f);
}

/// Connect Sidero Omni (Disconnect is in the browser).
pub fn omni_form(endpoint: &str, connected: bool) -> Form {
    let fields = vec![
        Field::text("endpoint", "Omni address")
            .hint("Such as https://acme.omni.siderolabs.io.")
            .value(endpoint)
            .required()
            .valid(|t| t.starts_with("https://") || t.starts_with("http://"), "Enter the address, starting https://."),
        Field::new("key", "Service account key", Kind::Secret)
            .hint("omnictl serviceaccount create wemanageit --role Operator prints it. Stored encrypted.")
            .required(),
    ];
    let mut f = Form::new("omni-connect", "Connect Sidero Omni", "PUT", "/api/kubernetes/omni", fields);
    f.editing = false;
    f.submit = "Connect".into();
    f.done = "Sidero Omni connected.".into();
    if connected {
        f.buttons = vec![("omni-disconnect", "Disconnect".into())];
    }
    f
}

/// New Talos Cluster from Omni's machine classes.
pub fn cluster_form(classes: &[String]) -> Form {
    let class = |key: &'static str, label: &str, pick: usize| {
        let mut x = Field::new(key, label, Kind::Select(classes.iter().map(|c| (c.clone(), c.clone())).collect())).required();
        x.chosen = pick.min(classes.len().saturating_sub(1));
        x
    };
    let mut planes = Field::new("controlPlanes", "Control plane machines", Kind::Select(opts(&[("1", "1"), ("3", "3"), ("5", "5")])));
    planes.chosen = 1;
    let fields = vec![
        Field::text("name", "Name").hint("Lowercase letters, digits and dashes.").required().valid(
            |t| !t.is_empty() && t.chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-'),
            "Use lowercase letters, digits and dashes.",
        ),
        Field::text("kubernetesVersion", "Kubernetes version").hint("Such as 1.33.2.").required().half(),
        Field::text("talosVersion", "Talos version").hint("Such as 1.10.5.").required().half(),
        planes.half(),
        class("controlPlaneClass", "Control plane class", 0).half(),
        Field::new("workers", "Workers", Kind::Number)
            .value("2")
            .valid(|t| t.parse::<i64>().map(|n| (0..=200).contains(&n)).unwrap_or(false), "Enter 0 to 200 workers.")
            .half(),
        class("workerClass", "Worker class", 1).half(),
        Field::new("", "", Kind::Note).hint(
            "Omni allocates machines from the classes and installs Talos. When the cluster is ready, WeManageIt connects it as a Kubernetes environment.",
        ),
    ];
    let mut f = Form::new("omni-create", "New Talos Cluster", "POST", "/api/kubernetes/omni/clusters", fields);
    f.submit = "Create Cluster".into();
    f.done = "Talos cluster requested. It connects here once Omni reports it ready.".into();
    f.shape = |_, body| {
        if let Some(n) = body["controlPlanes"].as_str().and_then(|t| t.parse::<i64>().ok()) {
            body["controlPlanes"] = json!(n);
        }
    };
    f
}

/// `--demo`: the records the web harness serves too (environments-demo.json).
pub fn demo(now: i64) -> View {
    let mut v: Value = serde_json::from_str(include_str!("environments-demo.json")).unwrap_or_default();
    crate::infra::times(&mut v, now);
    let map = |k: &str| -> HashMap<String, Value> { v[k].as_object().map(|o| o.iter().map(|(a, b)| (a.clone(), b.clone())).collect()).unwrap_or_default() };
    View {
        envs: v["environments"].as_array().cloned().unwrap_or_default(),
        health: map("health"),
        failures: HashMap::new(),
        details: v["resources"]["items"].as_array().into_iter().flatten().map(|r| (s(r, "id"), r.clone())).collect(),
        omni: Some(v["omni"].clone()),
        omni_error: String::new(),
        error: String::new(),
        loaded: true,
        unchecked: false,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_as_the_web() {
        let v = demo(crate::operations::now());
        let c = card(&v.envs[0], &v, true, 0);
        assert_eq!(c.badge.as_str(), "Connected");
        assert_eq!(c.kind.as_str(), "Docker engine · Standard agent");
        assert_eq!(c.refuses.as_str(), "Refuses privileged containers, host shells");
        assert_eq!((c.running.as_str(), c.cpus.as_str(), c.memory.as_str()), ("12", "8", "32"));
        assert_eq!(c.details.as_str(), "Edit Details");
        let p = card(&v.envs[1], &v, true, 0);
        assert_eq!(p.kind.as_str(), "Podman 5.2.5 (Docker API 1.41) · Standard agent");
        assert_eq!(p.details.as_str(), "Add Details");
        assert_eq!(every(300), "5m");
        assert_eq!(every(7200), "2h");
        assert_eq!(lines("one two three", 7), 2);
    }

    #[test]
    fn connect_cluster_opens_on_the_kubernetes_api() {
        let mut f = connect_cluster_form("https://core.example");
        (f.adjust)(&mut f);
        assert_eq!(CONNECTIONS[f.fields[0].chosen].0, "kubernetes");
        assert!(f.fields.iter().any(|x| !x.hidden && x.key == "tls.ca"));
        assert!(f.fields.iter().all(|x| x.hidden || x.label != "Install as"));
    }

    #[test]
    fn connect_form_follows_the_choice() {
        let mut f = connect_form("https://core.example");
        (f.adjust)(&mut f);
        let shown = |f: &Form| f.fields.iter().filter(|x| !x.hidden).map(|x| x.label.clone()).collect::<Vec<_>>();
        assert!(shown(&f).contains(&"Install as".to_string()));
        assert_eq!(f.path, "/api/agents/install");
        f.fields[0].choose("docker");
        (f.adjust)(&mut f);
        assert!(shown(&f).contains(&"Docker endpoint".to_string()));
        assert!(!shown(&f).contains(&"Install as".to_string()));
        if let Some(x) = f.field("name") {
            x.value = "nas-02".into();
        }
        let body = f.body();
        assert_eq!(body["kind"], "docker");
        assert_eq!(body["endpoint"], "unix:///var/run/docker.sock");
        assert!(body.get("tls").is_none());
        f.fields[0].choose("cloud");
        (f.adjust)(&mut f);
        assert_eq!(f.path, "/api/kubernetes/cloud");
        assert!(shown(&f).contains(&"Access key ID".to_string()));
        assert!(!shown(&f).contains(&"Client ID".to_string()));
    }

    #[test]
    fn details_send_links() {
        let v = demo(crate::operations::now());
        let mut f = details_form(&v.details["e1"]);
        (f.adjust)(&mut f);
        assert_eq!(f.fields.iter().filter(|x| !x.hidden).count(), 4);
        add_link(&mut f);
        if let Some(x) = f.field("link1.url") {
            x.value = "https://grafana.example.com".into();
        }
        let body = f.body();
        assert_eq!(body["links"][0]["title"], "Runbook");
        assert_eq!(body["links"][1]["url"], "https://grafana.example.com");
        assert!(body.get("link0").is_none());
        assert_eq!(body["tags"][0], "home");
    }
}
