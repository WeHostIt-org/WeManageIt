//! Registries (Integrations, administrators): container registries Core
//! signs in to for pulls, with Test and the repositories each one lists.
//! Credentials are write-only: only whether one is set is shown. Adding and
//! editing a registry are native forms (forms/integrations.rs); removing
//! one stays in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, list, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash};
use crate::TableCell;

fn provider(p: &str) -> &'static str {
    match p {
        "dockerhub" => "Docker Hub",
        "ghcr" => "GitHub Container Registry",
        "gitlab" => "GitLab",
        "quay" => "Quay.io",
        "google" => "Google Artifact Registry",
        "azure" => "Azure Container Registry",
        "ecr" => "Amazon ECR",
        _ => "Other",
    }
}

fn scope(v: &Value) -> String {
    let e = list(v, "environmentIds").len();
    let g = list(v, "groupIds").len();
    if e + g == 0 {
        "All environments".into()
    } else {
        format!("{e} environments · {g} groups")
    }
}

fn registry_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let mut sign_in = tag_cell(if v["hasSecret"].as_bool() == Some(true) { "Signed In" } else { "Anonymous" }, or_dash(&s(v, "username")).to_string());
    sign_in.tone = if v["hasSecret"].as_bool() == Some(true) { 1 } else { 0 };
    vec![
        cell(s(v, "name").into_owned(), provider(&s(v, "provider")), 0),
        cell(s(v, "address").into_owned(), "", 0),
        sign_in,
        cell(scope(v), "", 0),
        cell(time(v, "updatedAt", now, ""), s(v, "updatedBy").into_owned(), 0),
    ]
}

/// The web's card: name, provider and address, and where it is used.
pub fn card(v: &Value, _now: i64) -> Vec<(&'static str, TableCell)> {
    let mut used = tag_cell(&scope(v), "");
    used.tone = if scope(v) == "All environments" { 1 } else { 2 };
    vec![("", cell(s(v, "name").into_owned(), format!("{} · {}", provider(&s(v, "provider")), s(v, "address")), 0)), ("", used)]
}

fn registry_side(v: &Value, now: i64) -> Side {
    let repos = list(v, "repositories");
    let text = if repos.is_empty() {
        or_dash(&s(v, "message")).to_string()
    } else {
        let mut names: Vec<String> = repos.iter().take(30).map(|r| r.as_str().unwrap_or("").to_string()).collect();
        if repos.len() > 30 {
            names.push(format!("and {} more", repos.len() - 30));
        }
        format!("Repositories: {}", names.join(", "))
    };
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Provider", provider(&s(v, "provider")).into()),
            ("Address", s(v, "address").into_owned()),
            ("User", s(v, "username").into_owned()),
            ("Credential", if v["hasSecret"].as_bool() == Some(true) { "Set".into() } else { "None".into() }),
            ("Own CA", if v["hasCA"].as_bool() == Some(true) { "Yes".into() } else { "No".into() }),
            ("Used By", scope(v)),
            ("Updated", time(v, "updatedAt", now, "")),
        ],
        text,
    );
    side.buttons = vec!["rg-test"];
    side
}

const ACTS: &[Act] = &[Act {
    id: "rg-test",
    label: "Test",
    primary: true,
    method: "POST",
    path: |v| with_id("/api/registries/{}/test", v, "id"),
    body: |_| None,
    confirm: None,
    done: "Signed in to the registry.",
}];

pub static REGISTRIES: Spec = Spec {
    slug: "registries",
    crumb: "Integrations › Registries",
    title: "Registries",
    description:
        "Credentials for private registries, used automatically when containers and Stacks pull images. Browse repositories and pull tags to any environment.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/registries",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("Registry", 220.0), ("Address", 220.0), ("Sign-In", 150.0), ("Used By", 170.0), ("Updated", 140.0)],
        cells: registry_cells,
        side: registry_side,
        detail: Some("/api/registries/{id}/repositories"),
        stats: None,
        toolbar: &[],
        acts: ACTS,
        empty: "No registries yet. Public images need none.",
        body: None,
        chart: None,
        demo: || json!([{"id": "r1", "name": "GitHub", "provider": "ghcr", "address": "ghcr.io", "username": "ops-bot", "hasSecret": true, "hasCA": false, "environmentIds": [], "groupIds": [], "updatedAt": "2026-11-02T09:00:00Z", "updatedBy": "kyle", "repositories": ["acme/api", "acme/web"]}, {"id": "r2", "name": "Harbor", "provider": "custom", "address": "harbor.lan:5000", "username": "", "hasSecret": false, "hasCA": true, "environmentIds": ["e1"], "groupIds": []}]),
    }],
    web: "/#Registries",
    live: "",
    hint: "Administrators only · credentials are write-only and never shown; choose a registry to edit it",
};
