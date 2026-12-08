//! The Platforms pages (mockup 14): Docker Swarm, Kubernetes, Proxmox and
//! Azure Containers share one pattern. Each lists its clusters; a cluster's
//! page has tabs, a table and a detail pane for the chosen row.
//!
//! The tables are read straight from the API's JSON through column specs,
//! so each platform is a list of tabs rather than a set of models. Changing
//! anything (deploys, YAML, scaling) stays in the browser.

use serde_json::Value;
use slint::{ModelRc, SharedString, VecModel};

use crate::{rows, TableCell, TableColumn, TableRow};

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Kind {
    Swarm,
    Kubernetes,
    Proxmox,
    Azure,
}

/// How a column reads its value from an item. Paths are dot-separated keys;
/// the first that holds something wins.
pub enum Get {
    /// Text, with a second line.
    Name(&'static [&'static str], &'static [&'static str]),
    Text(&'static [&'static str]),
    /// A state, drawn as a tag.
    State(&'static [&'static str]),
    /// `ready / wanted`, green when they match.
    Ready(&'static str, &'static str),
    /// A time, shown as its age: `12 d`.
    Age(&'static [&'static str]),
    Bytes(&'static [&'static str]),
    /// An array of strings (or of objects with the key), joined.
    List(&'static str, &'static str),
    /// A count of an array's items.
    Count(&'static str),
}

pub struct Col {
    pub title: &'static str,
    pub width: f32,
    pub get: Get,
}

/// A tab of a cluster's page: where its rows come from and how they show.
pub struct Tab {
    pub title: &'static str,
    /// The API path; `{id}` is the cluster.
    pub path: &'static str,
    /// The key that holds the list, or "" when the answer is the list.
    pub items: &'static str,
    pub cols: &'static [Col],
    /// The key that names a row, for its id and the detail pane's title.
    pub name: &'static str,
}

/// The value at a dot-separated path.
pub fn at<'a>(v: &'a Value, path: &str) -> Option<&'a Value> {
    if path.is_empty() {
        return Some(v);
    }
    path.split('.').try_fold(v, |v, k| match v {
        Value::Object(m) => m.get(k),
        Value::Array(a) => k.parse::<usize>().ok().and_then(|i| a.get(i)),
        _ => None,
    })
}

/// A scalar as text; empty for null, objects and arrays.
pub fn text(v: Option<&Value>) -> String {
    match v {
        Some(Value::String(s)) => s.clone(),
        Some(Value::Number(n)) => n.to_string(),
        Some(Value::Bool(b)) => if *b { "Yes" } else { "No" }.to_string(),
        _ => String::new(),
    }
}

fn first(v: &Value, paths: &[&str]) -> String {
    paths.iter().map(|p| text(at(v, p))).find(|t| !t.is_empty()).unwrap_or_default()
}

fn number(v: &Value, path: &str) -> Option<f64> {
    match at(v, path)? {
        Value::Number(n) => n.as_f64(),
        Value::String(s) => s.parse().ok(),
        _ => None,
    }
}

/// A state's tag tone: green for healthy words, amber for passing ones,
/// red for failures.
pub fn state_tone(state: &str) -> i32 {
    let s = state.to_lowercase();
    if [
        "running",
        "ready",
        "active",
        "online",
        "ok",
        "healthy",
        "succeeded",
        "bound",
        "available",
        "complete",
        "up",
        "true",
        "yes",
        "connected",
        "leader",
        "reachable",
    ]
    .iter()
    .any(|w| s == *w)
    {
        1
    } else if ["fail", "error", "crash", "down", "offline", "unreachable", "lost", "notready", "not ready", "rejected", "unhealthy", "backoff"]
        .iter()
        .any(|w| s.contains(w))
    {
        3
    } else if ["pending", "starting", "stopped", "paused", "drain", "updating", "creating", "unknown", "warning", "degraded"].iter().any(|w| s.contains(w)) {
        2
    } else {
        0
    }
}

/// `2026-10-08T06:12:00Z` as `41 d` before `today` (YYYY-MM-DD).
pub fn age(time: &str, today: &str) -> String {
    match (rows::days_from(time), rows::days_from(today)) {
        (Some(t), Some(n)) if n >= t => match n - t {
            0 => "Today".into(),
            d if d < 365 => format!("{d} d"),
            d => format!("{} y", d / 365),
        },
        _ => "—".into(),
    }
}

fn cell(text: impl Into<SharedString>, sub: impl Into<SharedString>, tone: i32) -> TableCell {
    TableCell { text: text.into(), sub: sub.into(), tone, ..Default::default() }
}

pub fn columns(tab: &Tab) -> ModelRc<TableColumn> {
    ModelRc::new(VecModel::from(tab.cols.iter().map(|c| TableColumn { title: c.title.into(), width: c.width }).collect::<Vec<_>>()))
}

fn read(v: &Value, get: &Get, today: &str) -> TableCell {
    let dash = |s: String| if s.is_empty() { "—".to_string() } else { s };
    match get {
        Get::Name(a, b) => cell(dash(first(v, a)), first(v, b), 0),
        Get::Text(a) => cell(dash(first(v, a)), "", 0),
        Get::State(a) => {
            let s = first(v, a);
            let tone = state_tone(&s);
            if s.is_empty() {
                cell("—", "", 0)
            } else {
                cell(rows::title_case(&s), "", if tone == 0 { 4 } else { tone })
            }
        }
        Get::Ready(ready, want) => match (number(v, ready), number(v, want)) {
            (Some(r), Some(w)) => cell(format!("{r} / {w}"), "", if r >= w { 1 } else { 2 }),
            (Some(r), None) => cell(format!("{r}"), "", 0),
            _ => cell("—", "", 0),
        },
        Get::Age(a) => cell(age(&first(v, a), today), "", 0),
        Get::Bytes(a) => cell(a.iter().find_map(|p| number(v, p)).map(|n| rows::bytes(n as i64)).unwrap_or_else(|| "—".into()), "", 0),
        Get::List(path, key) => {
            let items = match at(v, path) {
                Some(Value::Array(list)) => {
                    list.iter().map(|x| if key.is_empty() { text(Some(x)) } else { text(at(x, key)) }).filter(|s| !s.is_empty()).collect::<Vec<_>>()
                }
                _ => vec![],
            };
            cell(dash(items.join(", ")), "", 0)
        }
        Get::Count(path) => cell(
            match at(v, path) {
                Some(Value::Array(list)) => list.len().to_string(),
                Some(Value::Object(m)) => m.len().to_string(),
                _ => "—".into(),
            },
            "",
            0,
        ),
    }
}

/// A row's id: its name key with a namespace when there is one.
pub fn row_id(v: &Value, tab: &Tab, i: usize) -> String {
    let name = first(v, &[tab.name, "id", "name"]);
    let ns = first(v, &["namespace", "metadata.namespace"]);
    match (ns.is_empty(), name.is_empty()) {
        (_, true) => i.to_string(),
        (true, false) => name,
        (false, false) => format!("{ns}/{name}"),
    }
}

pub fn row(v: &Value, tab: &Tab, i: usize, today: &str) -> TableRow {
    let cells: Vec<TableCell> = tab.cols.iter().map(|c| read(v, &c.get, today)).collect();
    TableRow { id: row_id(v, tab, i).into(), cells: ModelRc::new(VecModel::from(cells)), button: Default::default() }
}

/// What a filter matches: every scalar at the top of the item.
pub fn haystack(v: &Value) -> String {
    match v {
        Value::Object(m) => m.values().map(|x| text(Some(x))).collect::<Vec<_>>().join(" "),
        other => text(Some(other)),
    }
}

/// The items of a tab's answer.
pub fn items(answer: Value, key: &str) -> Vec<Value> {
    let list = if key.is_empty() { Some(answer) } else { at(&answer, key).cloned() };
    match list {
        Some(Value::Array(a)) => a,
        _ => vec![],
    }
}

/// The detail pane: the item's scalars and short lists, labelled.
pub fn details(v: &Value) -> Vec<(String, String, i32)> {
    let mut out = Vec::new();
    let Value::Object(m) = v else { return out };
    for (k, x) in m {
        let value = match x {
            Value::Array(a) if a.iter().all(|i| !i.is_object() && !i.is_array()) => a.iter().map(|i| text(Some(i))).collect::<Vec<_>>().join(", "),
            Value::Object(_) | Value::Array(_) | Value::Null => continue,
            other => text(Some(other)),
        };
        // Times read better short.
        let value =
            if value.len() >= 19 && value.as_bytes().get(10) == Some(&b'T') && rows::days_from(&value).is_some() { rows::short_time(&value) } else { value };
        if value.is_empty() || k.to_lowercase().contains("secret") || k.to_lowercase().contains("token") || k.to_lowercase().contains("password") {
            continue;
        }
        let tone = if k.to_lowercase().contains("state") || k.to_lowercase().contains("status") { state_tone(&value) } else { 0 };
        out.push((label(k), value, tone));
    }
    out
}

/// `readyReplicas` as `Ready Replicas`.
pub fn label(key: &str) -> String {
    let mut out = String::new();
    for (i, c) in key.chars().enumerate() {
        if i == 0 {
            out.extend(c.to_uppercase());
        } else if c.is_uppercase() {
            out.push(' ');
            out.push(c);
        } else if c == '_' {
            out.push(' ');
        } else {
            out.push(c);
        }
    }
    out
}

/// A cluster, as its platform's list shows it.
#[derive(Clone, Debug)]
pub struct Cluster {
    pub kind: Kind,
    pub id: String,
    pub name: String,
    pub about: String,
    pub state: String,
}

pub fn title(kind: Kind) -> &'static str {
    match kind {
        Kind::Swarm => "Docker Swarm",
        Kind::Kubernetes => "Kubernetes",
        Kind::Proxmox => "Proxmox",
        Kind::Azure => "Azure Container Instances",
    }
}

pub fn description(kind: Kind) -> &'static str {
    match kind {
        Kind::Swarm => "Swarms reached through their manager Servers",
        Kind::Kubernetes => "Clusters WeManageIt reaches through an agent or a kubeconfig.",
        Kind::Proxmox => "Proxmox VE clusters' nodes, Guests and storage, polled every 30 seconds and operated with a scoped API token.",
        Kind::Azure => "Run containers in Azure without servers to manage, next to the rest of your fleet.",
    }
}

/// The web's empty panel and its button, when nothing is connected.
pub fn empty(kind: Kind) -> (&'static str, &'static str, &'static str) {
    match kind {
        Kind::Swarm => (
            "No Swarms Connected",
            "Choose one or more Docker Servers that are managers of the Swarm. WeManageIt uses the first one that answers, so the Swarm stays manageable while a manager is down.",
            "Connect a Swarm",
        ),
        Kind::Kubernetes => (
            "No Clusters Connected",
            "Connect a cluster from Environments with its API address and a token, by importing a kubeconfig, or by running the WeManageIt agent inside the cluster.",
            "+  Connect Cluster",
        ),
        Kind::Proxmox => (
            "No Proxmox Clusters Yet",
            "Add a cluster with an API token. The PVEAuditor role reads everything; the operator privileges in the documentation let WeManageIt start, stop, migrate and snapshot Guests.",
            "",
        ),
        Kind::Azure => ("No Azure Subscription Connected", "Connect a subscription with a service principal to list, create, start, stop and delete container groups and read their logs.", ""),
    }
}

/// The web app's page for the platform.
pub fn web(kind: Kind) -> &'static str {
    match kind {
        Kind::Swarm => "/#Docker%20Swarm",
        Kind::Kubernetes => "/#Kubernetes",
        Kind::Proxmox => "/#Proxmox",
        Kind::Azure => "/#Azure%20containers",
    }
}

const SWARMS: Tab = Tab {
    title: "Docker Swarm",
    path: "/api/swarms",
    items: "",
    name: "name",
    cols: &[
        Col { title: "Swarm", width: 260.0, get: Get::Name(&["name"], &["description"]) },
        Col { title: "Health", width: 120.0, get: Get::State(&["health"]) },
        Col { title: "Summary", width: 280.0, get: Get::Text(&["healthSummary"]) },
        Col { title: "Managers", width: 220.0, get: Get::List("managers", "name") },
        Col { title: "Checked", width: 100.0, get: Get::Age(&["checkedAt"]) },
    ],
};

const CLUSTERS: Tab = Tab {
    title: "Kubernetes",
    path: "/api/environments",
    items: "",
    name: "name",
    cols: &[Col { title: "Cluster", width: 300.0, get: Get::Name(&["name"], &["endpoint"]) }, Col { title: "Tags", width: 260.0, get: Get::List("tags", "") }],
};

const PROXMOX: Tab = Tab {
    title: "Proxmox",
    path: "/api/proxmox",
    items: "",
    name: "name",
    cols: &[
        Col { title: "Cluster", width: 300.0, get: Get::Name(&["name"], &["url"]) },
        Col { title: "Nodes", width: 90.0, get: Get::Text(&["nodes"]) },
        Col { title: "Guests", width: 90.0, get: Get::Text(&["guests"]) },
        Col { title: "Last Error", width: 260.0, get: Get::Text(&["error"]) },
        Col { title: "Discovered", width: 110.0, get: Get::Age(&["discoveredAt"]) },
    ],
};

const ACI: Tab = Tab {
    title: "Azure Containers",
    path: "/api/aci/connections",
    items: "",
    name: "name",
    cols: &[
        Col { title: "Connection", width: 300.0, get: Get::Name(&["name"], &["subscriptionId"]) },
        Col { title: "Resource Group", width: 200.0, get: Get::Text(&["resourceGroup"]) },
        Col { title: "Location", width: 140.0, get: Get::Text(&["location"]) },
        Col { title: "Updated", width: 100.0, get: Get::Age(&["updatedAt"]) },
    ],
};

/// The list of a platform's clusters.
pub fn list(kind: Kind) -> &'static Tab {
    match kind {
        Kind::Swarm => &SWARMS,
        Kind::Kubernetes => &CLUSTERS,
        Kind::Proxmox => &PROXMOX,
        Kind::Azure => &ACI,
    }
}

const SWARM_TABS: &[Tab] = &[
    Tab {
        title: "Services",
        path: "/api/swarms/{id}/services",
        items: "",
        name: "name",
        cols: &[
            Col { title: "Service", width: 240.0, get: Get::Name(&["name"], &["stack"]) },
            Col { title: "Mode", width: 110.0, get: Get::Text(&["mode"]) },
            Col { title: "Running", width: 100.0, get: Get::Ready("running", "desired") },
            Col { title: "Image", width: 300.0, get: Get::Text(&["image"]) },
            Col { title: "Updated", width: 90.0, get: Get::Age(&["updatedAt"]) },
        ],
    },
    Tab {
        title: "Nodes",
        path: "/api/swarms/{id}/nodes",
        items: "",
        name: "hostname",
        cols: &[
            Col { title: "Node", width: 240.0, get: Get::Name(&["hostname"], &["role"]) },
            Col { title: "State", width: 110.0, get: Get::State(&["state"]) },
            Col { title: "Availability", width: 120.0, get: Get::State(&["availability"]) },
            Col { title: "Engine", width: 110.0, get: Get::Text(&["engineVersion"]) },
            Col { title: "CPUs", width: 70.0, get: Get::Text(&["cpus"]) },
            Col { title: "Memory", width: 100.0, get: Get::Bytes(&["memory"]) },
        ],
    },
    Tab {
        title: "Stacks",
        path: "/api/swarms/{id}/stacks",
        items: "",
        name: "name",
        cols: &[
            Col { title: "Stack", width: 240.0, get: Get::Name(&["name"], &["updatedBy"]) },
            Col { title: "Services", width: 90.0, get: Get::Text(&["services"]) },
            Col { title: "Tasks", width: 100.0, get: Get::Ready("running", "desired") },
            Col { title: "Networks", width: 90.0, get: Get::Text(&["networks"]) },
            Col { title: "Secrets", width: 80.0, get: Get::Text(&["secrets"]) },
            Col { title: "Updated", width: 90.0, get: Get::Age(&["updatedAt"]) },
        ],
    },
    Tab {
        title: "Tasks",
        path: "/api/swarms/{id}/tasks",
        items: "tasks",
        name: "id",
        cols: &[
            Col { title: "Task", width: 240.0, get: Get::Name(&["service"], &["node"]) },
            Col { title: "State", width: 110.0, get: Get::State(&["state"]) },
            Col { title: "Desired", width: 100.0, get: Get::Text(&["desiredState"]) },
            Col { title: "Image", width: 260.0, get: Get::Text(&["image"]) },
            Col { title: "Message", width: 200.0, get: Get::Text(&["error", "message"]) },
            Col { title: "Since", width: 80.0, get: Get::Age(&["timestamp"]) },
        ],
    },
];

const KUBE_TABS: &[Tab] = &[
    Tab {
        title: "Workloads",
        path: "/api/environments/{id}/kubernetes/workloads",
        items: "workloads",
        name: "name",
        cols: &[
            Col { title: "Workload", width: 220.0, get: Get::Name(&["name"], &["namespace"]) },
            Col { title: "Kind", width: 120.0, get: Get::Text(&["kind"]) },
            Col { title: "Ready", width: 90.0, get: Get::Ready("ready", "desired") },
            Col { title: "State", width: 110.0, get: Get::State(&["state"]) },
            Col { title: "Image", width: 280.0, get: Get::List("images", "") },
            Col { title: "Age", width: 70.0, get: Get::Age(&["created"]) },
        ],
    },
    Tab {
        title: "Nodes",
        path: "/api/environments/{id}/kubernetes",
        items: "nodes",
        name: "name",
        cols: &[
            Col { title: "Node", width: 220.0, get: Get::Name(&["name"], &["kubeletVersion"]) },
            Col { title: "Ready", width: 90.0, get: Get::State(&["ready"]) },
            Col { title: "Roles", width: 160.0, get: Get::List("roles", "") },
            Col { title: "OS", width: 220.0, get: Get::Text(&["osImage"]) },
            Col { title: "CPUs", width: 70.0, get: Get::Text(&["cpus"]) },
            Col { title: "Memory", width: 100.0, get: Get::Bytes(&["memory"]) },
        ],
    },
    Tab {
        title: "Services",
        path: "/api/environments/{id}/kubernetes/services",
        items: "",
        name: "name",
        cols: &[
            Col { title: "Service", width: 220.0, get: Get::Name(&["name"], &["namespace"]) },
            Col { title: "Type", width: 120.0, get: Get::Text(&["type"]) },
            Col { title: "Cluster IP", width: 140.0, get: Get::Text(&["clusterIP"]) },
            Col { title: "Ports", width: 200.0, get: Get::List("ports", "") },
            Col { title: "Endpoints", width: 100.0, get: Get::Text(&["endpoints"]) },
        ],
    },
    Tab {
        title: "Ingresses",
        path: "/api/environments/{id}/kubernetes/ingresses",
        items: "",
        name: "name",
        cols: &[
            Col { title: "Ingress", width: 220.0, get: Get::Name(&["name"], &["namespace"]) },
            Col { title: "Hosts", width: 280.0, get: Get::List("hosts", "") },
            Col { title: "Class", width: 120.0, get: Get::Text(&["class"]) },
            Col { title: "Addresses", width: 180.0, get: Get::List("addresses", "") },
        ],
    },
    Tab {
        title: "Config Maps",
        path: "/api/environments/{id}/kubernetes/configmaps",
        items: "",
        name: "name",
        cols: &[
            Col { title: "Config Map", width: 240.0, get: Get::Name(&["name"], &["namespace"]) },
            Col { title: "Keys", width: 300.0, get: Get::List("keys", "") },
            Col { title: "Size", width: 90.0, get: Get::Bytes(&["size"]) },
            Col { title: "Age", width: 70.0, get: Get::Age(&["created"]) },
        ],
    },
    Tab {
        title: "Storage",
        path: "/api/environments/{id}/kubernetes/storage",
        items: "claims",
        name: "name",
        cols: &[
            Col { title: "Claim", width: 240.0, get: Get::Name(&["name"], &["namespace"]) },
            Col { title: "Phase", width: 100.0, get: Get::State(&["phase"]) },
            Col { title: "Capacity", width: 100.0, get: Get::Text(&["capacity", "requested"]) },
            Col { title: "Class", width: 140.0, get: Get::Text(&["storageClass"]) },
            Col { title: "Used By", width: 220.0, get: Get::List("usedBy", "") },
        ],
    },
    Tab {
        title: "Namespaces",
        path: "/api/environments/{id}/kubernetes/namespaces",
        items: "namespaces",
        name: "name",
        cols: &[
            Col { title: "Namespace", width: 260.0, get: Get::Name(&["name"], &[]) },
            Col { title: "Phase", width: 110.0, get: Get::State(&["phase"]) },
            Col { title: "System", width: 90.0, get: Get::Text(&["system"]) },
            Col { title: "Age", width: 80.0, get: Get::Age(&["created"]) },
        ],
    },
];

const PROXMOX_TABS: &[Tab] = &[
    Tab {
        title: "Guests",
        path: "/api/proxmox/{id}/inventory",
        items: "guests",
        name: "name",
        cols: &[
            Col { title: "Guest", width: 240.0, get: Get::Name(&["name"], &["node"]) },
            Col { title: "ID", width: 80.0, get: Get::Text(&["vmid"]) },
            Col { title: "Type", width: 90.0, get: Get::Text(&["type"]) },
            Col { title: "Status", width: 110.0, get: Get::State(&["status"]) },
            Col { title: "Memory", width: 100.0, get: Get::Bytes(&["maxMem"]) },
            Col { title: "Disk", width: 100.0, get: Get::Bytes(&["maxDisk"]) },
            Col { title: "Tags", width: 180.0, get: Get::List("tags", "") },
        ],
    },
    Tab {
        title: "Nodes",
        path: "/api/proxmox/{id}/inventory",
        items: "nodes",
        name: "name",
        cols: &[
            Col { title: "Node", width: 240.0, get: Get::Name(&["name"], &[]) },
            Col { title: "Status", width: 110.0, get: Get::State(&["status"]) },
            Col { title: "CPUs", width: 80.0, get: Get::Text(&["maxCpu"]) },
            Col { title: "Memory", width: 110.0, get: Get::Bytes(&["maxMem"]) },
        ],
    },
    Tab {
        title: "Storage",
        path: "/api/proxmox/{id}/inventory",
        items: "storage",
        name: "name",
        cols: &[
            Col { title: "Storage", width: 220.0, get: Get::Name(&["name"], &["node"]) },
            Col { title: "Type", width: 100.0, get: Get::Text(&["type"]) },
            Col { title: "Status", width: 110.0, get: Get::State(&["status"]) },
            Col { title: "Used", width: 100.0, get: Get::Bytes(&["used"]) },
            Col { title: "Total", width: 100.0, get: Get::Bytes(&["total"]) },
        ],
    },
];

const ACI_TABS: &[Tab] = &[Tab {
    title: "Container Groups",
    path: "/api/aci/connections/{id}/groups",
    items: "",
    name: "name",
    cols: &[
        Col { title: "Group", width: 240.0, get: Get::Name(&["name"], &["resourceGroup"]) },
        Col { title: "State", width: 110.0, get: Get::State(&["state"]) },
        Col { title: "OS", width: 90.0, get: Get::Text(&["osType"]) },
        Col { title: "IP", width: 140.0, get: Get::Text(&["ip", "fqdn"]) },
        Col { title: "Containers", width: 100.0, get: Get::Count("containers") },
        Col { title: "Restart Policy", width: 130.0, get: Get::Text(&["restartPolicy"]) },
    ],
}];

/// A cluster page's tabs.
pub fn tabs(kind: Kind) -> &'static [Tab] {
    match kind {
        Kind::Swarm => SWARM_TABS,
        Kind::Kubernetes => KUBE_TABS,
        Kind::Proxmox => PROXMOX_TABS,
        Kind::Azure => ACI_TABS,
    }
}

/// A cluster from its platform's list.
pub fn cluster(kind: Kind, v: &Value) -> Cluster {
    let get = |k: &str| text(at(v, k));
    let (about, state) = match kind {
        Kind::Swarm => {
            let managers = match at(v, "managers") {
                Some(Value::Array(m)) => m.len(),
                _ => 0,
            };
            (format!("Docker Swarm · {managers} manager{} · {}", if managers == 1 { "" } else { "s" }, get("healthSummary")), get("health"))
        }
        Kind::Kubernetes => (format!("Kubernetes · {}", get("endpoint")), String::new()),
        Kind::Proxmox => (
            format!("Proxmox · {} · {} nodes · {} guests", get("url"), get("nodes"), get("guests")),
            if get("error").is_empty() { "connected".into() } else { "error".into() },
        ),
        Kind::Azure => (format!("Azure Container Instances · {} · {}", get("resourceGroup"), get("location")), String::new()),
    };
    Cluster { kind, id: get("id"), name: get("name"), about: about.trim_end_matches(" · ").to_string(), state }
}

/// Whether a tab's rows have logs to follow.
pub fn has_logs(kind: Kind, tab: &str) -> bool {
    matches!((kind, tab), (Kind::Swarm, "Services") | (Kind::Azure, "Container Groups"))
}

/// Where a row's logs are: a Swarm service's, or the first container of an
/// Azure container group.
pub fn logs(kind: Kind, tab: &str, cluster: &str, v: &Value) -> Option<(String, Vec<(&'static str, String)>)> {
    let get = |k: &str| text(at(v, k));
    match (kind, tab) {
        (Kind::Swarm, "Services") => {
            Some((wemanageit::path("/api/swarms/{id}/services/{service}/logs", &[("id", cluster), ("service", &get("name"))]), vec![]))
        }
        (Kind::Azure, "Container Groups") => {
            let container = get("containers.0.name");
            (!container.is_empty()).then(|| {
                let p = wemanageit::path(
                    "/api/aci/connections/{id}/groups/{rg}/{name}/containers/{container}/logs",
                    &[("id", cluster), ("rg", &get("resourceGroup")), ("name", &get("name")), ("container", &container)],
                );
                (p, vec![])
            })
        }
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    const COLS: &[Col] = &[
        Col { title: "Workload", width: 200.0, get: Get::Name(&["name"], &["namespace"]) },
        Col { title: "Ready", width: 90.0, get: Get::Ready("ready", "replicas") },
        Col { title: "State", width: 90.0, get: Get::State(&["status.phase", "state"]) },
        Col { title: "Images", width: 200.0, get: Get::List("images", "") },
        Col { title: "Age", width: 60.0, get: Get::Age(&["created"]) },
    ];
    const TAB: Tab = Tab { title: "Workloads", path: "", items: "items", cols: COLS, name: "name" };

    #[test]
    fn reads_rows_from_json() {
        let answer = json!({"items": [{"name": "nextcloud", "namespace": "apps", "ready": 1, "replicas": 2, "state": "Running",
            "images": ["nextcloud:31"], "created": "2026-11-06T10:00:00Z", "token": "x"}]});
        let list = items(answer, TAB.items);
        let r = row(&list[0], &TAB, 0, "2026-11-18");
        let cells: Vec<TableCell> = slint::Model::iter(&r.cells).collect();
        assert_eq!(r.id.as_str(), "apps/nextcloud");
        assert_eq!((cells[0].text.as_str(), cells[0].sub.as_str()), ("nextcloud", "apps"));
        assert_eq!((cells[1].text.as_str(), cells[1].tone), ("1 / 2", 2));
        assert_eq!((cells[2].text.as_str(), cells[2].tone), ("Running", 1));
        assert_eq!(cells[3].text.as_str(), "nextcloud:31");
        assert_eq!(cells[4].text.as_str(), "12 d");
        let d = details(&list[0]);
        assert!(d.iter().any(|(l, v, _)| l == "Name" && v == "nextcloud"));
        assert!(!d.iter().any(|(l, _, _)| l == "Token"));
    }

    #[test]
    fn tones_and_labels() {
        assert_eq!(state_tone("CrashLoopBackOff"), 3);
        assert_eq!(state_tone("running"), 1);
        assert_eq!(state_tone("drain"), 2);
        assert_eq!(label("readyReplicas"), "Ready Replicas");
        assert_eq!(text(at(&json!({"a": [{"b": 3}]}), "a.0.b")), "3");
    }
}
