//! Environments (Infrastructure): every Docker and Kubernetes environment
//! Core manages, how it connects, its health and the security restrictions
//! set on it. Adding, editing, restrictions and forgetting an environment
//! stay in the browser; their bearer tokens and client keys are write-only.

use serde_json::{json, Value};

use super::catalog::{facts, joined, n, s, tag_cell, time, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

const RULES: &[(&str, &str)] = &[
    ("denyBindMounts", "Bind mounts"),
    ("denyPrivileged", "Privileged containers"),
    ("denyHostNamespaces", "Host namespaces"),
    ("denyDevices", "Devices"),
    ("denyCapabilities", "Added capabilities"),
    ("denyTerminals", "Terminals"),
    ("denyHostShells", "Host shells"),
    ("denyTeleport", "Teleport"),
];

fn denied(v: &Value) -> Vec<&'static str> {
    RULES.iter().filter(|(k, _)| v["security"][*k].as_bool() == Some(true)).map(|(_, l)| *l).collect()
}

fn connection(v: &Value) -> String {
    match s(&v["connection"], "mode").as_ref() {
        "" | "direct" => "Direct".into(),
        "agent" => "Agent".into(),
        "checkin" => format!("Checks in every {} s", n(&v["connection"], "checkinSeconds")),
        other => title_case(other),
    }
}

fn env_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let c = &v["connection"];
    let mut st = if c["asleep"].as_bool() == Some(true) { tag_cell("Asleep", "") } else { tag_cell("Connected", time(c, "lastSeen", now, "")) };
    st.tone = if c["asleep"].as_bool() == Some(true) { 2 } else { 1 };
    if s(c, "lastSeen").is_empty() && c["asleep"].as_bool() != Some(true) {
        st = cell("", "", 0);
    }
    let d = denied(v);
    vec![
        cell(s(v, "name").into_owned(), joined(v, "tags"), 0),
        cell(if s(v, "kind") == "kubernetes" { "Kubernetes" } else { "Docker" }, if v["hasTLS"].as_bool() == Some(true) { "TLS" } else { "" }, 0),
        cell(or_dash(&s(v, "endpoint")).to_string(), connection(v), 0),
        cell(if d.is_empty() { "None".to_string() } else { format!("{} denied", d.len()) }, "", 0),
        st,
    ]
}

fn env_side(v: &Value, now: i64) -> Side {
    let d = denied(v);
    let health = if v.get("engine").is_some() || v.get("containers").is_some() {
        format!(
            "{} {} on {} · {} CPUs · {} of {} containers running",
            title_case(&s(v, "engine")),
            s(v, "version"),
            or_dash(&s(v, "os")),
            n(v, "cpus"),
            n(v, "running"),
            n(v, "containers")
        )
    } else {
        "Health not loaded.".to_string()
    };
    facts(
        &s(v, "name"),
        &[
            ("Kind", if s(v, "kind") == "kubernetes" { "Kubernetes".into() } else { "Docker".into() }),
            ("Endpoint", s(v, "endpoint").into_owned()),
            ("Connection", connection(v)),
            ("Last Seen", time(&v["connection"], "lastSeen", now, "")),
            ("TLS", if v["hasTLS"].as_bool() == Some(true) { "Yes".into() } else { "No".into() }),
            ("Tags", joined(v, "tags")),
            ("Denied", d.join(", ")),
        ],
        format!("{health}\n\nAdding, editing, restrictions and forgetting are in the browser."),
    )
}

pub static ENVIRONMENTS: Spec = Spec {
    slug: "environments",
    crumb: "Infrastructure › Environments",
    title: "Environments",
    description: "Every Docker and Kubernetes environment, how it connects and what is denied on it.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/environments",
        query: &[],
        items: Items::Auto,
        admin: false,
        columns: &[("Environment", 200.0), ("Kind", 110.0), ("Endpoint", 260.0), ("Restrictions", 110.0), ("State", 150.0)],
        cells: env_cells,
        side: env_side,
        detail: Some("/api/environments/{id}/health"),
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No environments yet. Add one in the browser.",
        body: None,
        chart: None,
        demo: || json!([{"id": "e1", "name": "nas-01", "endpoint": "unix:///var/run/docker.sock", "tags": ["home"], "hasTLS": false, "kind": "docker", "security": {"denyPrivileged": true, "denyHostShells": true}, "connection": {"mode": "agent", "lastSeen": "2026-11-19T15:00:00Z"}, "engine": "docker", "version": "27.3", "os": "Debian 12", "cpus": 8, "containers": 31, "running": 29}, {"id": "e2", "name": "k3s-lab", "endpoint": "https://10.0.0.20:6443", "kind": "kubernetes", "hasTLS": true, "connection": {"mode": "checkin", "checkinSeconds": 60, "asleep": true}}]),
    }],
    web: "/#Environments",
    live: "",
    hint: "Adding, editing, restrictions and forgetting environments are in the browser",
};
