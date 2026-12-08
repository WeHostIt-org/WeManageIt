//! `--demo connect|password|wait|shell|terminal|executions|stepup|server|images|stack|compose|infra|updates|environments|hosts|hosts-off|hosts-devices|hosts-disks|server-host|host|hardware|monitoring|kubernetes|templates|servicemap|servicemap-table|inbox|alerts|about|search|appearance|light`: the pages with sample data and no
//! server, for screenshots and smoke runs in CI.

use slint::{ComponentHandle, ModelRc, VecModel};
use wmi_desktop_core::models::{ContainerItem, Environment, EnvironmentConnection, InboxItem, Job};
use wmi_desktop_terminal::Terminal;

use crate::{rows, ActionItem, AppState, AppWindow, Chip, Page, SavedServerItem, Section};

/// Inventory as the web's page, from the records the web harness serves too
/// (inventory-demo.json): inventory, inventory-<tab> or inventory-<dialog>.
fn inventory_page(s: &AppState, which: &str) {
    let tab = match which {
        "inventory-projects" | "inventory-project" => 1,
        "inventory-matches" => 2,
        "inventory-settings" => 3,
        _ => 0,
    };
    let mut v = crate::inventory::demo(tab, crate::operations::now());
    if which == "inventory-bulk" || which == "inventory-selected" {
        v.selected = vec!["a1".into(), "a2".into()];
    }
    s.set_section(Section::Inventory);
    s.set_list_area("Infrastructure".into());
    s.set_list_title("Inventory".into());
    s.set_list_description("Everything WeManageIt knows, how it relates, who owns it and how critical it is.".into());
    s.set_list_tag(Default::default());
    s.set_list_tabs(ModelRc::default());
    s.set_list_header_actions(ModelRc::new(slint::VecModel::from(vec![crate::pages::action("inventory-map", "Service Map", false, false)])));
    crate::docker::clear(s);
    s.set_list_side_off(true);
    s.set_list_cards(true);
    s.set_list_filter_off(true);
    s.set_list_rows(ModelRc::default());
    s.set_list_actions(ModelRc::default());
    s.set_list_summary(slint::SharedString::new());
    s.set_list_hint(slint::SharedString::new());
    crate::inventory::draw(s, &v, true, crate::datetime::offset_minutes() as i64);
    let dialog = match which {
        "inventory-new" => Some(crate::inventory::new_asset_form(&v.groups)),
        "inventory-import" => Some(crate::inventory::import_form()),
        "inventory-bulk" => Some(crate::inventory::bulk_form(&v.selected, &v.groups, &v.projects)),
        "inventory-project" => Some(crate::inventory::project_form(v.projects.first(), &v.groups)),
        _ => None,
    };
    if let Some(mut f) = dialog {
        (f.adjust)(&mut f);
        crate::forms::paint(s, &f, true);
        s.set_form_open(true);
    } else if tab == 3 {
        crate::forms::paint(s, &crate::inventory::settings_form(&v.settings), true);
    }
}

/// Environments as the web's page, from the records the web harness serves
/// too (environments-demo.json).
fn environments_page(s: &AppState, which: &str) {
    let v = crate::environments::demo(crate::operations::now());
    s.set_section(Section::Environments);
    s.set_list_area("Infrastructure".into());
    s.set_list_title("Environments".into());
    s.set_list_description("A clear view of every engine you manage.".into());
    s.set_list_tag(Default::default());
    s.set_list_tabs(ModelRc::default());
    s.set_list_header_actions(ModelRc::new(slint::VecModel::from(vec![crate::pages::action("env-connect", "+  Connect Environment", true, false)])));
    crate::docker::clear(s);
    s.set_list_side_off(true);
    s.set_list_cards(true);
    s.set_list_filter_off(true);
    s.set_list_rows(ModelRc::default());
    s.set_list_actions(ModelRc::default());
    s.set_list_summary(slint::SharedString::new());
    s.set_list_hint(slint::SharedString::new());
    crate::environments::draw(s, &v, true, crate::operations::now(), crate::datetime::offset_minutes() as i64);
    // Its dialogs: environments-<form>.
    let e = v.envs.first().cloned().unwrap_or_default();
    let mut form = match which {
        "environments-connect" => Some(crate::environments::connect_form("https://core.example.com")),
        "environments-docker" | "environments-kubernetes" | "environments-cloud" | "environments-kubeconfig" | "environments-socket" => {
            let mut f = crate::environments::connect_form("https://core.example.com");
            f.fields[0].choose(which.trim_start_matches("environments-"));
            Some(f)
        }
        "environments-edit" => Some(crate::environments::edit_form(&v.envs[1])),
        "environments-security" => Some(crate::environments::security_form(&e)),
        "environments-details" => v.details.get("e1").map(crate::environments::details_form),
        "environments-omni" => Some(crate::environments::omni_form("https://acme.omni.siderolabs.io", true)),
        "environments-cluster" => Some(crate::environments::cluster_form(&["small".into(), "large".into()])),
        _ => None,
    };
    if let Some(f) = form.as_mut() {
        (f.adjust)(f);
        crate::forms::paint(s, f, true);
        s.set_form_open(true);
    }
}

/// Hosts as the web's page, from the records the web harness serves too
/// (hosts-demo.json): nas-01 with Host Management on, on its Files, PCI
/// Devices or Physical Disks tab.
fn hosts_page(s: &AppState, which: &str) {
    let tab = match which {
        "hosts-devices" => 1,
        "hosts-disks" => 2,
        _ => 0,
    };
    let v = crate::hosts::demo(if which == "hosts-off" { "e2" } else { "e1" }, tab, crate::operations::now());
    s.set_section(Section::Hosts);
    s.set_list_area("Infrastructure".into());
    s.set_list_title("Hosts".into());
    s.set_list_description("What each engine runs on, and the hardware underneath it.".into());
    s.set_list_tag(Default::default());
    s.set_list_tabs(ModelRc::default());
    s.set_list_header_actions(ModelRc::default());
    crate::docker::clear(s);
    s.set_list_side_off(true);
    s.set_list_cards(true);
    s.set_list_filter_off(true);
    s.set_list_rows(ModelRc::default());
    s.set_list_actions(ModelRc::default());
    s.set_list_summary(slint::SharedString::new());
    s.set_list_hint(slint::SharedString::new());
    crate::hosts::draw(s, &v, true, true, crate::datetime::offset_minutes() as i64);
}

/// The Service Map as the web's, with the inventory demo's graph:
/// servicemap shows jellyfin chosen, servicemap-table the map as a table.
fn service_map_page(s: &AppState, which: &str) {
    crate::servicemap::reset();
    crate::servicemap::keep(crate::servicemap::demo());
    crate::servicemap::demo_choose(if which == "servicemap" { "a4" } else { "" }, which == "servicemap-table");
    s.set_list_area("Infrastructure".into());
    s.set_list_title("Service Map".into());
    s.set_list_description("How what you run depends on each other, with health from monitors, alerts and incidents.".into());
    s.set_list_tag(Default::default());
    s.set_list_header_actions(ModelRc::new(VecModel::from(vec![crate::pages::action("sm-inventory", "Inventory", false, false)])));
    s.set_list_tabs(ModelRc::default());
    s.set_list_actions(ModelRc::default());
    s.set_list_filter_off(true);
    s.set_list_side_off(true);
    s.set_list_summary(slint::SharedString::new());
    s.set_list_hint(slint::SharedString::new());
    crate::servicemap::draw(s, &crate::servicemap::view(), &crate::servicemap::choice(), crate::datetime::offset_minutes() as i64);
    s.set_section(Section::Servicemap);
}

/// Compose Stacks as the web's: the saved Stacks and the workspace, a new
/// Stack (stacks), authentik (stacks-sel) or the Git Stack media
/// (stacks-git) chosen, or one of the page's dialogs over it.
fn stacks_page(s: &AppState, which: &str) {
    use crate::stacks::{self, dialogs};
    use serde_json::json;
    stacks::reset();
    let now = crate::operations::now();
    let mut v = stacks::demo(now);
    // A Stack of host files with an Update script, for the Commands card.
    if which == "stacks-commands" {
        if let Some(x) = v.stacks.iter_mut().find(|x| x["id"] == "s2") {
            x["configuration"]["source"] = json!("host");
            x["configuration"]["workingDirectory"] = json!("/opt/stacks/downloads");
            x["configuration"]["hostFiles"] = json!(["compose.yaml"]);
            x["configuration"]["commands"] = json!({"update": {"mode": "script", "command": "./update.sh --pull", "timeoutSeconds": 1800}});
        }
    }
    stacks::keep(v.clone());
    let sel = match which {
        "stacks" | "stacks-bulk" | "stacks-bulk-confirm" => "",
        "stacks-commands" => "s2",
        "stacks-git" | "stacks-move" => "s1",
        _ => "s3",
    };
    stacks::set_choice(|c| {
        c.selected = sel.into();
        c.services = stacks::demo_services(sel);
        c.services_for = sel.into();
        c.form_for = Some(sel.into());
        c.filters_open = which == "stacks-filters";
        if which.starts_with("stacks-bulk") {
            c.picked = vec!["s1".into(), "s2".into(), "s3".into()];
        }
    });
    crate::pages::fleet_heading(s, Section::Stacks);
    s.set_list_tabs(ModelRc::default());
    s.set_list_actions(ModelRc::default());
    s.set_list_hint(slint::SharedString::new());
    s.set_list_summary(slint::SharedString::new());
    s.set_list_cards(true);
    s.set_list_filter_off(true);
    s.set_list_side_off(true);
    s.set_side_empty_title(slint::SharedString::new());
    s.set_section(Section::Stacks);
    stacks::draw(s, &v, &stacks::choice(), now);
    let x = stacks::stack(&v, sel).cloned().unwrap_or_default();
    let raw: serde_json::Value = serde_json::from_str(include_str!("stacks-demo.json")).unwrap_or_default();
    let dialog = match which {
        "stacks-confirm" => {
            let mut f = dialogs::confirm_form(&x, "deploy", None);
            let at = f.fields.iter().position(|y| y.key == "_impact").unwrap_or(f.fields.len());
            f.fields.retain(|y| y.key != "_impact");
            f.fields.splice(at..at, crate::impact::rows(Some(&json!({"down": [], "hidden": 0, "policy": {}})), "authentik"));
            Some(f)
        }
        "stacks-pull" | "stacks-pull-result" => {
            let mut f = dialogs::pull_form(&x, &v, None);
            f.fields.retain(|y| y.key != "_impact");
            f.fields.extend(crate::impact::rows(Some(&json!({"down": [], "hidden": 0, "policy": {}})), "authentik"));
            if which == "stacks-pull-result" {
                let r = json!({"services": [
                    {"service": "redis", "image": "redis:7-alpine", "running": {"id": "sha256:3f1c9a07be52d4e8"}, "before": {"digest": "sha256:9d2b5e61fa0c7a33"}, "after": {"digest": "sha256:9d2b5e61fa0c7a33"}, "state": "current", "recreate": false},
                    {"service": "server", "image": "ghcr.io/goauthentik/server:2024.10", "running": {"digest": "sha256:a81c40d2e9b7f615"}, "before": {"digest": "sha256:a81c40d2e9b7f615"}, "after": {"digest": "sha256:c0e7d93b14a2f860"}, "state": "updated", "recreate": true}
                ]});
                crate::stacks::pull::done(&mut f, &r, &json!({"state": "succeeded", "output": "Pulling server ... done"}));
            }
            Some(f)
        }
        "stacks-shared" => Some(dialogs::shared_form(raw["sharedValues"].as_array().map(Vec::as_slice).unwrap_or(&[]), None)),
        "stacks-shared-value" => {
            let list = raw["sharedValues"].as_array().map(Vec::as_slice).unwrap_or(&[]);
            Some(dialogs::shared_form(list, list.get(2)))
        }
        "stacks-import" => Some(dialogs::import_form("e1", "media-02", raw["projects"].as_array().map(Vec::as_slice), &["authentik".to_string()])),
        "stacks-adopt" => Some(dialogs::adopt_form(
            Some(&[json!({"id": "s1", "name": "media", "workingDirectory": "/etc/komodo/stacks/media/deploy", "outcome": "found"})]),
            false,
        )),
        "stacks-details" => Some(dialogs::details_form(&x, v.resources.iter().find(|r| r["id"] == "s3"))),
        "stacks-move" => {
            let mut f = dialogs::move_form(&x, &v);
            dialogs::demo_plan(&mut f);
            Some(f)
        }
        "stacks-bulk-confirm" => {
            let ids = stacks::choice().picked;
            let (run, skipped) = stacks::bulk::plan("start", &v, &ids);
            Some(stacks::bulk::confirm_form("start", &v, &run, &skipped))
        }
        "stacks-takeover" => Some(dialogs::take_over_form("e2", "nextcloud")),
        "stacks-bao" => {
            let mut f = dialogs::reference_form();
            dialogs::demo_bao(&mut f);
            Some(f)
        }
        _ => None,
    };
    match dialog {
        Some(f) => {
            crate::forms::paint(s, &f, true);
            s.set_form_open(true);
        }
        None => {
            let f = stacks::settings_form(&v, stacks::stack(&v, sel), "", "https://wmi.example");
            s.set_form_place(4);
            crate::forms::paint(s, &f, true);
            s.set_form_open(true);
        }
    }
}

/// The fleet pages (Containers, Images, Networks, Volumes, Compose Stacks)
/// with the web's heading, header buttons and search.
fn fleet_page(s: &AppState, which: &str) {
    use serde_json::json;
    let section = match which {
        "containers" => Section::Containers,
        "fleet-images" => Section::Images,
        "networks" => Section::Networks,
        "volumes" => Section::Volumes,
        _ => Section::Stacks,
    };
    crate::pages::fleet_heading(s, section);
    s.set_list_summary(slint::SharedString::new());
    s.set_list_tab(0);
    let servers = [("e1", "web-01"), ("e2", "nas-01")];
    match section {
        Section::Containers => {
            // The records the web harness serves too (docker-demo.json).
            let v: serde_json::Value = serde_json::from_str(include_str!("docker-demo.json")).unwrap_or_default();
            let envs: Vec<wmi_desktop_core::models::Environment> = serde_json::from_value(v["servers"].clone()).unwrap_or_default();
            crate::docker::set_servers(&envs);
            let list: Vec<_> = envs
                .iter()
                .flat_map(|e| {
                    let items: Vec<ContainerItem> = serde_json::from_value(v["containers"][&e.id].clone()).unwrap_or_default();
                    items.into_iter().map(move |c| (e.clone(), c))
                })
                .collect();
            let (_, table) = crate::docker::render(s, &list, "", "admin");
            s.set_list_rows(rows::model(table));
        }
        Section::Images | Section::Networks | Section::Volumes => {
            // The records the web harness serves too (docker-demo.json).
            let v: serde_json::Value = serde_json::from_str(include_str!("docker-demo.json")).unwrap_or_default();
            let envs: Vec<wmi_desktop_core::models::Environment> = serde_json::from_value(v["servers"].clone()).unwrap_or_default();
            let mut fl = crate::pages::Fleet::default();
            for (i, e) in envs.iter().enumerate() {
                for item in v["images"][&e.id].as_array().into_iter().flatten() {
                    fl.images.extend(serde_json::from_value(item.clone()).ok().map(|x| (i, x)));
                }
                for item in v["networks"][&e.id].as_array().into_iter().flatten() {
                    fl.networks.extend(serde_json::from_value(item.clone()).ok().map(|x| (i, x)));
                }
                for item in v["volumes"][&e.id].as_array().into_iter().flatten() {
                    fl.volumes.extend(serde_json::from_value(item.clone()).ok().map(|x| (i, x)));
                }
            }
            fl.envs = envs;
            let (_, table) = match section {
                Section::Networks => crate::engine::networks(s, &fl, "admin"),
                Section::Volumes => crate::engine::volumes(s, &fl, "admin"),
                _ => crate::engine::images(s, &fl, "", "admin"),
            };
            s.set_list_rows(rows::model(table));
        }
        _ => {
            let st = |id: &str, name: &str| -> wmi_desktop_core::models::Stack {
                serde_json::from_value(json!({"id": id, "name": name, "environmentId": "e1", "updatedAt": "2026-11-12T08:14:00Z"})).unwrap_or_default()
            };
            let list = [(0, st("s1", "authentik")), (0, st("s2", "gitlab")), (1, st("s3", "media"))];
            s.set_list_columns(rows::stack_columns());
            s.set_list_rows(rows::model(list.iter().map(|(i, x)| rows::stack_row(x, None, servers[*i].1)).collect()));
        }
    }
    s.set_list_selected(-1);
    s.set_section(section);
}

/// A platform page with nothing connected: the web's empty panel.
fn platform_empty(s: &AppState, which: &str) {
    use crate::platforms::{self, Kind};
    let (kind, section) = match which {
        "swarm" | "swarm-connect" => (Kind::Swarm, Section::Swarm),
        "proxmox" | "proxmox-add" => (Kind::Proxmox, Section::Proxmox),
        _ => (Kind::Azure, Section::Azure),
    };
    crate::pages::reset_look(s);
    s.set_list_title(platforms::title(kind).into());
    s.set_list_description(platforms::description(kind).into());
    s.set_list_actions(ModelRc::default());
    s.set_list_tabs(ModelRc::default());
    let header = match kind {
        Kind::Azure => vec![crate::pages::action("aci-connect", "+  Connect Azure", true, false)],
        _ => vec![],
    };
    s.set_list_header_actions(ModelRc::new(VecModel::from(header)));
    s.set_list_filter_off(true);
    if kind == Kind::Proxmox {
        s.set_list_actions(ModelRc::new(VecModel::from(vec![crate::pages::action("proxmox-add", "+  Add Cluster", true, false)])));
        s.set_list_filter_wide(true);
    }
    s.set_list_rows(ModelRc::default());
    let (title, text, button) = platforms::empty(kind);
    s.set_empty_title(title.into());
    s.set_empty_text(text.into());
    let id = if kind == Kind::Kubernetes { "kube-connect" } else { "swarm-connect" };
    s.set_empty_action(if button.is_empty() { ActionItem::default() } else { crate::pages::action(id, button, true, false) });
    if kind == Kind::Swarm {
        s.set_list_crumbs(ModelRc::new(VecModel::from(vec![slint::SharedString::from("Infrastructure"), slint::SharedString::from("Docker Swarm")])));
    }
    s.set_section(section);
}

fn templates_page(s: &AppState, which: &str) {
    crate::pages::reset_look(s);
    crate::docker::clear(s);
    s.set_section(Section::Templates);
    s.set_list_area("Infrastructure".into());
    s.set_list_title("App Templates".into());
    s.set_list_description(
        "Built-in, community and custom application templates for Compose and Kubernetes, and the catalogs that let operators deploy them themselves.".into(),
    );
    s.set_list_tabs(ModelRc::default());
    s.set_list_header_actions(ModelRc::default());
    s.set_list_hint(slint::SharedString::new());
    s.set_list_cards(true);
    s.set_list_filter_off(true);
    s.set_list_side_off(true);
    s.set_list_rows(ModelRc::default());
    let tab = match which {
        "templates-deployed" | "templates-reject" | "templates-confirm" => 1,
        "templates-templates" | "templates-import" => 2,
        "templates-catalogs" | "templates-catalog" => 3,
        _ => 0,
    };
    s.set_list_tab(tab);
    let v = crate::templates::demo(crate::operations::now());
    let mut c = crate::templates::Choice::default();
    if which == "templates-confirm" {
        c.confirm = "d2".into();
    }
    crate::templates::draw(s, &v, &c, true, crate::datetime::offset_minutes() as i64);
    let dialog = match which {
        "templates-deploy" => {
            let t = &v.templates[2];
            Some(crate::templates::deploy_form(t, None, &crate::templates::targets(&v, t, None, true), true))
        }
        "templates-reject" => Some(crate::templates::reject_form(&v.deployments[0])),
        "templates-import" => Some(crate::templates::import_form()),
        "templates-catalog" => Some(crate::templates::catalog_form(Some(&v.catalogs[0]), &v)),
        _ => None,
    };
    if let Some(f) = dialog {
        crate::forms::paint(s, &f, true);
        s.set_form_open(true);
    }
}

/// A Kubernetes cluster as the web's, from the web harness's demo cluster:
/// kubernetes is the Cluster tab, kube-<tab> another tab (kube-workloads@shop
/// with a namespace chosen), and kube-<tab>+<dialog> a dialog over it.
fn kubernetes_page(s: &AppState, which: &str) {
    let rest = which.strip_prefix("kube-").unwrap_or("overview");
    let (page, dialog) = rest.split_once('+').unwrap_or((rest, ""));
    let (tab, ns) = page.split_once('@').unwrap_or((page, ""));
    crate::kube::reset();
    let v = crate::kube::demo(tab, ns);
    crate::kube::keep(v.clone());
    crate::kube::set_origin("https://wmi.example.com");
    s.set_list_actions(ModelRc::default());
    s.set_list_hint(slint::SharedString::new());
    s.set_list_summary(slint::SharedString::new());
    s.set_list_cards(true);
    s.set_list_filter_off(true);
    s.set_list_side_off(true);
    s.set_side_empty_title(slint::SharedString::new());
    s.set_section(Section::Kubernetes);
    crate::kube::draw(s, &v, &crate::kube::choice(), crate::operations::now());
    if let Some(mut f) = crate::kube::demo_dialog(&format!("kube-{dialog}")) {
        (f.adjust)(&mut f);
        crate::forms::paint(s, &f, true);
        s.set_form_open(true);
    }
}

/// Monitoring as the web's page, from the Servers the web harness serves
/// (infra-demo.json) and the same hour of samples.
fn monitoring_page(s: &AppState) {
    crate::pages::reset_look(s);
    crate::docker::clear(s);
    s.set_section(Section::Monitoring);
    s.set_list_area("Infrastructure".into());
    s.set_list_title("Monitoring".into());
    s.set_list_description("CPU, memory and disk across your Servers, with the history to see what changed.".into());
    s.set_list_tabs(ModelRc::default());
    s.set_list_header_actions(ModelRc::default());
    s.set_list_hint(slint::SharedString::new());
    s.set_list_cards(true);
    s.set_list_filter_off(true);
    s.set_list_side_off(true);
    s.set_list_rows(ModelRc::default());
    let now = crate::operations::now();
    crate::monitoring::draw(s, &crate::monitoring::demo(now), true, now, crate::datetime::offset_minutes() as i64);
}

/// Terminals as the web's page, from the records the web harness serves
/// too (terminals-demo.json), with the first session's terminal shown.
fn terminals_page(s: &AppState) {
    let (list, settings) = crate::terminals::demo(crate::operations::now());
    crate::terminals::keep_settings(Some(settings));
    let act = |id: &str, label: &str, primary: bool| ActionItem { id: id.into(), label: label.into(), primary, needs_row: false, danger: false };
    s.set_section(Section::Terminals);
    s.set_list_area("Infrastructure".into());
    s.set_list_title("Terminals".into());
    s.set_list_description(
        "Shells on your Servers and inside containers. Sessions keep running when you close the tab, and other administrators can join them.".into(),
    );
    s.set_list_tag(Default::default());
    s.set_list_tabs(ModelRc::default());
    crate::docker::clear(s);
    s.set_list_header_actions(ModelRc::new(VecModel::from(vec![
        act("term-ssh", "SSH Logins", false),
        act("term-settings", "Terminal Settings", false),
        act("term-new", "New Terminal", true),
    ])));
    s.set_list_side_off(true);
    s.set_list_cards(true);
    s.set_list_filter_off(true);
    s.set_list_rows(ModelRc::default());
    s.set_list_actions(ModelRc::default());
    s.set_list_summary(slint::SharedString::new());
    s.set_list_hint("Choose a session to show its terminal · Ctrl+Shift+C and V copy and paste".into());
    s.set_terms_on(true);
    s.set_term_items(ModelRc::new(VecModel::from(crate::terminals::items(&list, &list[0].id))));
    let mut term = Terminal::new(100, 24);
    term.feed(b"\x1b[1;32mkyle@nas-01\x1b[0m:\x1b[1;34m~\x1b[0m$ docker ps --format '{{.Names}}  {{.Status}}'\r\n");
    term.feed(b"jellyfin    \x1b[32mUp 3 days\x1b[0m\r\nsonarr      \x1b[32mUp 3 days\x1b[0m\r\nbackup-job  \x1b[31mExited (1) 12 minutes ago\x1b[0m\r\n");
    term.feed(b"\x1b[1;32mkyle@nas-01\x1b[0m:\x1b[1;34m~\x1b[0m$ ");
    let rows: Vec<_> = term.screen().iter().map(rows::term_row).collect();
    s.set_term_rows(ModelRc::new(VecModel::from(rows)));
    s.set_term_title(list[0].name.as_str().into());
    s.set_term_sub(crate::terminals::sub(&list[0]).into());
    s.set_term_status("Connected".into());
    s.set_term_hint(crate::terminals::hint().into());
    s.set_term_ended(false);
    s.set_term_closed(false);
    s.set_term_open(true);
}

/// Image Updates as the web's page, from the records the web harness
/// serves too (imageupdates-demo.json).
fn updates_page(s: &AppState) {
    let now = crate::operations::now();
    let v = crate::imageupdates::demo(now);
    let act = |id: &str, label: &str, primary: bool| ActionItem { id: id.into(), label: label.into(), primary, needs_row: false, danger: false };
    s.set_section(Section::ImageUpdates);
    s.set_list_area("Infrastructure".into());
    s.set_list_title("Image Updates".into());
    s.set_list_description("Know when the images you run change in their registries, and update containers and Stacks automatically where you choose.".into());
    s.set_list_tag(Default::default());
    s.set_list_tabs(ModelRc::default());
    crate::docker::clear(s);
    s.set_list_header_actions(ModelRc::new(VecModel::from(vec![act("updates-check", "Check Now", true)])));
    s.set_list_side_off(true);
    s.set_list_cards(true);
    s.set_list_filter_off(true);
    s.set_list_rows(ModelRc::default());
    s.set_list_actions(ModelRc::default());
    s.set_list_summary(slint::SharedString::new());
    s.set_list_hint("Update Now pulls the new image and redeploys, with live output · settings save with Save Settings".into());
    s.set_image_update_count(3);
    crate::imageupdates::draw(s, &v, true, crate::datetime::offset_minutes() as i64);
    let f = crate::imageupdates::settings_form(&v, true);
    crate::forms::paint(s, &f, true);
    s.set_form_open(true);
}

/// The Infrastructure Overview, from the records the web harness serves
/// too (infra-demo.json).
/// The workspace Overview from the records the web harness serves too.
fn overview_page(s: &AppState) {
    let now = crate::operations::now();
    let (v, recent) = crate::overview::demo(now);
    s.set_section(Section::Overview);
    s.set_list_area(slint::SharedString::new());
    s.set_list_description(slint::SharedString::new());
    crate::docker::clear(s);
    s.set_list_side_off(true);
    s.set_list_cards(true);
    s.set_list_filter_off(true);
    s.set_list_rows(ModelRc::default());
    s.set_list_actions(ModelRc::default());
    s.set_list_summary(slint::SharedString::new());
    crate::overview::draw(s, &v, &recent, true, now);
}

fn infra_page(s: &AppState) {
    let now = crate::operations::now();
    let infra = crate::pages::Infra { overview: crate::infra::demo(now), ..Default::default() };
    s.set_list_area("Infrastructure".into());
    s.set_list_title("Infrastructure Overview".into());
    s.set_list_tag(Default::default());
    s.set_list_header_actions(ModelRc::default());
    s.set_list_tabs(ModelRc::default());
    s.set_list_actions(ModelRc::default());
    crate::pages::infra_look(s);
    crate::infra::render(s, &infra, true, now);
    s.set_list_rows(ModelRc::default());
    s.set_image_update_count(infra.overview.counts.image_updates as i32);
    s.set_list_summary(slint::SharedString::new());
    s.set_list_hint("Enter opens a server · each Review button opens what needs you".into());
    crate::pages::set_row_extras(s, Section::Infra, 0);
    s.set_section(Section::Infra);
}

/// A Server's page from the records the web harness serves too: its
/// Overview, or its Images tab.
fn server_page(s: &AppState, which: &str) {
    let now = crate::operations::now();
    let v = crate::detail::demo_server(now);
    s.set_section(Section::Server);
    s.set_list_area("Infrastructure › Servers".into());
    s.set_list_description(slint::SharedString::new());
    crate::docker::clear(s);
    s.set_list_side_off(true);
    s.set_list_summary(slint::SharedString::new());
    if which == "images" {
        let docker: serde_json::Value = serde_json::from_str(include_str!("docker-demo.json")).unwrap_or_default();
        let mut fl = crate::pages::Fleet { envs: vec![v.env.clone()], ..Default::default() };
        for item in docker["images"][&v.env.id].as_array().into_iter().flatten() {
            fl.images.extend(serde_json::from_value(item.clone()).ok().map(|im| (0, im)));
        }
        crate::docker::set_servers(std::slice::from_ref(&v.env));
        s.set_list_filter_wide(true);
        s.set_list_filter_placeholder("Find an image…".into());
        let (_, rows) = crate::engine::images(s, &fl, "", "admin");
        s.set_list_rows(rows::model(rows));
        let mut acts: Vec<ActionItem> = slint::Model::iter(&s.get_list_header_actions()).collect();
        acts.extend(slint::Model::iter(&s.get_list_actions()));
        s.set_list_actions(ModelRc::new(VecModel::from(acts)));
        s.set_list_pickers(ModelRc::default());
        s.set_detail_after(ModelRc::new(VecModel::from(crate::detail::relationships(v.relations.as_ref()).into_iter().collect::<Vec<_>>())));
    } else if which == "server-host" {
        s.set_list_cards(true);
        s.set_list_filter_off(true);
        s.set_list_rows(ModelRc::default());
        let mut h = crate::hosts::demo("e1", 0, now);
        h.envs.retain(|e| e.0 == "e1");
        crate::hosts::draw(s, &h, true, false, crate::datetime::offset_minutes() as i64);
    } else {
        s.set_list_cards(true);
        s.set_list_filter_off(true);
        s.set_list_rows(ModelRc::default());
        crate::detail::server_overview(s, &v, now);
    }
    crate::detail::server_header(s, &v, true, now);
    let tab = crate::detail::server_tabs(&v.env)
        .iter()
        .position(|t| {
            t.0 == match which {
                "images" => "images",
                "server-host" => "host",
                _ => "overview",
            }
        })
        .unwrap_or(0);
    s.set_list_tab(tab as i32);
    crate::pages::set_row_extras(s, Section::Server, tab as i32);
}

/// The stack page (mockup 05) on its Environment tab, or its Compose File.
fn stack_page(s: &AppState) {
    let now = crate::operations::now();
    let v = crate::detail::demo_stack(now);
    s.set_section(Section::Stack);
    s.set_list_area("Infrastructure › Compose Stacks".into());
    s.set_list_description(slint::SharedString::new());
    crate::docker::clear(s);
    s.set_list_side_off(true);
    s.set_list_cards(true);
    s.set_list_filter_off(true);
    s.set_list_rows(ModelRc::default());
    s.set_list_summary(slint::SharedString::new());
    crate::detail::stack_header(s, &v, now);
    crate::detail::stack_overview(s, &v);
    s.set_list_tab(0);
}

fn sample_servers() -> Vec<Environment> {
    let server = |id: &str, name: &str, endpoint: &str, kind: &str, mode: &str, asleep: bool, tags: &[&str]| Environment {
        id: id.into(),
        name: name.into(),
        endpoint: endpoint.into(),
        kind: kind.into(),
        tags: Some(tags.iter().map(|t| t.to_string()).collect()),
        connection: Some(EnvironmentConnection { mode: mode.into(), asleep, last_seen: "2026-11-15 09:41".into(), ..Default::default() }),
        has_tls: false,
    };
    vec![
        server("1", "core-01", "unix:///var/run/docker.sock", "local", "direct", false, &["core"]),
        server("2", "web-01", "tcp://10.0.0.11:2376", "docker", "agent", false, &["prod", "eu-west"]),
        server("3", "web-02", "tcp://10.0.0.12:2376", "docker", "agent", false, &["prod", "eu-west"]),
        server("4", "build-01", "edge", "podman", "edge", true, &["ci"]),
        server("5", "k8s-prod", "https://10.0.1.1:6443", "kubernetes", "agent", false, &["prod"]),
    ]
}

/// "loading" is the fleet still loading, with the top bar and a form's
/// skeleton; "<slug>-busy" is that slug's form with its button busy
/// (docs/DESIGN.md, Loading States).
pub fn show(ui: &AppWindow, which: &str) {
    let (base, busy) = match which.strip_suffix("-busy") {
        Some(b) => (b, true),
        None => (if which == "loading" { "shell" } else { which }, false),
    };
    let s = ui.global::<AppState>();
    // The web harness has one invitation waiting on every page, so the
    // sidebar's Workspace Home count shows everywhere (the live app polls
    // it every minute).
    s.set_invitations_count(1);
    // A demo dialog closes on Cancel and Esc, as the app's, so a keyboard
    // check can see it go and the focus come back.
    let w = ui.as_weak();
    s.on_form_cancel(move || {
        if let Some(ui) = w.upgrade() {
            ui.global::<AppState>().set_form_open(false);
        }
    });
    show_page(ui, base);
    if which == "loading" {
        s.set_list_rows(ModelRc::default());
        s.set_list_empty("Loading…".into());
        s.set_list_cards(false);
        s.set_top_progress(true);
        s.set_form_title("Edit Server".into());
        s.set_form_loading(true);
        s.set_form_open(true);
    }
    if busy {
        s.set_form_busy(true);
    }
}

/// `--edition <id>`: the connect page names the edition, and a sample page
/// the edition does not serve shows Not Included, as the app does
/// (`--demo not-included` shows it for Compose Stacks).
pub fn edition(ui: &AppWindow, which: &str, id: &str) {
    let Some(e) = wmi_desktop_core::edition::Edition::known(id).filter(|e| !e.is_full()) else { return };
    let s = ui.global::<AppState>();
    s.set_checked_product(e.product.as_str().into());
    s.set_checked_middle(e.wordmark_middle().into());
    s.set_chips(ModelRc::new(VecModel::from(vec![
        Chip { text: "HTTPS".into(), tone: 1 },
        Chip { text: format!("{} Server", e.product).into(), tone: 1 },
        Chip { text: "API Compatible".into(), tone: 1 },
    ])));
    if s.get_page() != Page::Shell {
        return;
    }
    // WeRecoverIt's Servers and Server page, with sample backups.
    if id == "backup" && crate::recover::demo(&s, which) {
        return;
    }
    let slug = crate::operations::catalog::PAGES.get(s.get_catalog_page().max(0) as usize).map_or("", |p| p.slug);
    let item = if which == "not-included" {
        crate::nav::ITEMS.iter().find(|it| it.page == "Compose stacks")
    } else {
        crate::nav::item_for_section(s.get_section(), slug, s.get_platform_kind())
    };
    if let Some(it) = item.filter(|it| !crate::nav::demo_serves(it.page)) {
        s.set_not_included_page(it.label.into());
        s.set_not_included_area(it.area_name().into());
        s.set_list_title(it.label.into());
        s.set_form_open(false);
        s.set_section(Section::NotIncluded);
    }
}

fn show_page(ui: &AppWindow, which: &str) {
    let s = ui.global::<AppState>();
    s.set_saved(ModelRc::new(VecModel::from(vec![
        SavedServerItem { name: "Production".into(), detail: "wmi.example.com · signed out".into(), tone: 0 },
        SavedServerItem { name: "Lab".into(), detail: "lab.example.com · signed out".into(), tone: 0 },
    ])));
    s.set_address("https://wmi.example.com".into());
    s.set_server_name("Production".into());
    s.set_chips(ModelRc::new(VecModel::from(vec![
        Chip { text: "HTTPS".into(), tone: 1 },
        Chip { text: "WeManageIt Server".into(), tone: 1 },
        Chip { text: "API Compatible".into(), tone: 1 },
    ])));
    s.set_check_text("Ready to sign in.".into());
    s.set_checked_ok(true);
    match which {
        "wait" => {
            s.set_user_code("K7Q-4MX".into());
            s.set_waiting_host("wmi.example.com".into());
            s.set_waiting_text("Waiting for the browser… (expires in 4:58)".into());
            s.set_page(Page::Waiting);
        }
        name if matches!(
            name,
            "shell"
                | "agent-options"
                | "agent-options-docker"
                | "agent-options-old"
                | "terminal"
                | "stepup"
                | "server"
                | "images"
                | "containers"
                | "fleet-images"
                | "networks"
                | "volumes"
                | "stacks"
                | "stacks-sel"
                | "stacks-git"
                | "stacks-filters"
                | "stacks-confirm"
                | "stacks-pull"
                | "stacks-pull-result"
                | "stacks-shared"
                | "stacks-shared-value"
                | "stacks-import"
                | "stacks-adopt"
                | "stacks-move"
                | "stacks-details"
                | "stacks-bao"
                | "stacks-bulk"
                | "stacks-bulk-confirm"
                | "stacks-takeover"
                | "stacks-commands"
                | "swarm"
                | "proxmox"
                | "azure"
                | "swarm-connect"
                | "proxmox-add"
                | "aci-connect"
                | "stack"
                | "compose"
                | "infra"
                | "overview"
                | "updates"
                | "terminals"
                | "terminal-new"
                | "terminal-settings"
                | "ssh-logins"
                | "host"
                | "hosts"
                | "hosts-off"
                | "environments"
                | "environments-connect"
                | "environments-docker"
                | "environments-kubernetes"
                | "environments-cloud"
                | "environments-kubeconfig"
                | "environments-socket"
                | "environments-edit"
                | "environments-security"
                | "environments-details"
                | "environments-omni"
                | "environments-cluster"
                | "hosts-enable"
                | "hosts-windows"
                | "hosts-devices"
                | "hosts-disks"
                | "server-host"
                | "hardware"
                | "inventory"
                | "inventory-projects"
                | "inventory-matches"
                | "inventory-settings"
                | "inventory-new"
                | "inventory-import"
                | "inventory-bulk"
                | "inventory-selected"
                | "inventory-project"
                | "monitoring"
                | "kubernetes"
                | "templates"
                | "templates-deployed"
                | "templates-templates"
                | "templates-catalogs"
                | "templates-deploy"
                | "templates-reject"
                | "templates-import"
                | "templates-catalog"
                | "templates-confirm"
                | "servicemap"
                | "servicemap-table"
                | "backups"
                | "restore"
                | "status"
                | "incident"
                | "oncall"
                | "status-pages"
                | "maintenance"
                | "maintenance-window"
                | "maintenance-new"
                | "status-incident"
                | "status-new-incident"
                | "oncall-schedules"
                | "oncall-new"
                | "oncall-override"
                | "oncall-policies"
                | "oncall-policy"
                | "oncall-new-policy"
                | "my-oncall"
                | "my-oncall-add"
                | "my-oncall-verify"
                | "incidents"
                | "changes"
                | "approvals"
                | "fleets"
                | "fleets-deployments"
                | "fleets-jobs"
                | "fleets-policies"
                | "inbox"
                | "about"
                | "not-included"
                | "search"
                | "appearance"
                | "date-time"
                | "sections"
                | "light"
        ) || crate::operations::catalog::index_of(name).is_some()
            || name.starts_with("kube-")
            || name.starts_with("bk-") =>
        {
            s.set_server_label("Production".into());
            s.set_server_host("wmi.example.com".into());
            s.set_username("kim".into());
            s.set_initials("KI".into());
            s.set_role_label("Administrator".into());
            s.set_live_state(1);
            s.set_server_version_text("Server 4.2.0 · API compatible".into());
            let list = sample_servers();
            s.set_server_count(list.len() as i32);
            s.set_open_alerts(2);
            s.set_unread_count(3);
            s.set_list_area("Infrastructure".into());
            s.set_list_title("Servers".into());
            s.set_list_description("Connect Linux hosts through an outbound agent. Manage their containers and Stacks from this workspace.".into());
            s.set_list_filter_placeholder("Filter servers".into());
            s.set_list_summary(slint::SharedString::new());
            s.set_list_hint("Enter opens a server · ↑ and ↓ move the selection".into());
            s.set_list_actions(ModelRc::new(VecModel::from(vec![ActionItem {
                id: "terminal".into(),
                label: "Open Terminal".into(),
                primary: false,
                needs_row: true,
                danger: false,
            }])));
            s.set_list_columns(rows::server_columns());
            s.set_list_actions(ModelRc::default());
            s.set_list_title("Your Server Fleet".into());
            // The fleet's look only on the Servers page itself.
            if which == "shell" || which.starts_with("agent-options") {
                s.set_list_filter_placeholder("production, toronto…".into());
                s.set_list_filter_label("Find a Server".into());
                s.set_list_filter_hint("Search Server names or tags.".into());
                s.set_list_cards(true);
                s.set_stats_compact(true);
                s.set_stats_note("Agents connect over HTTPS. No inbound port is needed on your Servers.".into());
                s.set_list_header_actions(ModelRc::new(VecModel::from(vec![
                    crate::pages::action("srv-refresh", "@refresh", false, false),
                    crate::pages::action("srv-key", "+  Create Onboarding Key", true, false),
                ])));
            }
            if which == "shell" || which.starts_with("agent-options") {
                // The records the web harness serves too (servers-demo.json).
                let v: serde_json::Value = serde_json::from_str(include_str!("servers-demo.json")).unwrap_or_default();
                let fleet = crate::servers::Fleet {
                    agents: serde_json::from_value(v["agents"].clone()).unwrap_or_default(),
                    keys: serde_json::from_value(v["keys"].clone()).ok(),
                    ssh: serde_json::from_value(v["ssh"].clone()).ok(),
                };
                let on = fleet.agents.iter().filter(|a| a.online).count();
                let rev = fleet.agents.iter().filter(|a| a.revoked).count();
                s.set_stats(crate::pages::fleet_stats(on, fleet.agents.len() - on - rev, rev));
                s.set_list_rows(rows::model(crate::servers::cards(&fleet.agents.iter().collect::<Vec<_>>())));
                s.set_list_card_buttons(ModelRc::new(VecModel::from(fleet.agents.iter().map(|a| crate::servers::buttons(a, true)).collect::<Vec<_>>())));
                s.set_list_card_height(crate::servers::RICH);
                s.set_list_card_per_row(3);
                s.set_list_sections(crate::servers::sections(&fleet));
                // Change Agent Options over the page: agent-options for a
                // system service, -docker for a container, -old for an
                // agent that does not report its options.
                if let Some(rest) = which.strip_prefix("agent-options") {
                    let (id, method) = match rest {
                        "-docker" => ("e2", "docker"),
                        "-old" => ("e3", "systemd"),
                        _ => ("e1", "systemd"),
                    };
                    let flags = ["-host-root", "-backups", "-uptime", "-docker-restricted", "-builds"];
                    let command = if method == "docker" {
                        String::new()
                    } else {
                        format!("curl -fsSL https://wmi.example.com/install.sh | sh -s -- --update-options {}", flags.join(" "))
                    };
                    let result =
                        serde_json::json!({"method": method, "command": command, "flags": flags, "unavailable": [], "pinnedAuthority": method != "docker"});
                    let mut f = crate::agentopts::demo_form(&v["agents"], id, result, if id == "e1" { &["builds"] } else { &[] });
                    (f.adjust)(&mut f);
                    crate::forms::paint(&s, &f, true);
                    s.set_form_open(true);
                }
            } else {
                s.set_list_rows(rows::server_rows(&list));
            }
            if which == "terminal" {
                // The terminal shows on the Terminals page, as the web's.
                terminals_page(&s);
            } else {
                s.set_section(Section::Servers);
            }
            if which == "stepup" {
                s.set_step_up_text("Your security policy asks for a fresh check before you pull and redeploy authentik.".into());
                s.set_step_up_mode(0);
                s.set_step_up_open(true);
            }
            if which == "search" {
                // The level of detail comes from --search-detail (main.rs);
                // the hits carry everything Full shows, as Core sends it.
                crate::searchdetail::set_types(serde_json::json!({"types": [
                    {"name": "server", "label": "Servers", "fields": [{"name": "address", "label": "Address", "key": true}]},
                    {"name": "container", "label": "Containers", "fields": [{"name": "image", "label": "Image", "key": true}]},
                    {"name": "stack", "label": "Compose stacks", "fields": []},
                    {"name": "monitor", "label": "Monitors", "fields": [{"name": "kind", "label": "Kind", "key": true}]}
                ]}));
                let answer = serde_json::json!({"groups": [
                    {"type": "server", "label": "Servers", "hits": [{"type": "server", "id": "e1", "name": "docker-01", "detail": "10.0.10.21 · production", "tags": ["production"], "fields": [{"name": "address", "value": "10.0.10.21"}], "changed": "2026-12-07T16:20:00Z"}]},
                    {"type": "container", "label": "Containers", "more": true, "hits": [
                        {"type": "container", "id": "c1", "name": "gitlab", "context": [{"type": "server", "id": "e1", "name": "docker-01"}, {"type": "stack", "id": "s1", "name": "gitlab"}], "detail": "gitlab/gitlab-ce:18.5.1-ce.0", "nav": {"environmentId": "e1"}, "status": "running", "tags": ["prod", "git"], "snippet": {"field": "image", "text": "gitlab/gitlab-ce:18.5.1-ce.0", "matches": [[0, 6]]}, "fields": [{"name": "image", "value": "gitlab/gitlab-ce:18.5.1-ce.0"}], "changed": "2026-12-08T09:30:00Z"},
                        {"type": "container", "id": "c2", "name": "gitlab-runner", "context": [{"type": "server", "id": "e3", "name": "ci-runner-1"}], "detail": "gitlab/gitlab-runner:v18.5.0", "nav": {"environmentId": "e3"}, "status": "exited", "snippet": {"field": "image", "text": "gitlab/gitlab-runner:v18.5.0", "matches": [[0, 6]]}, "fields": [{"name": "image", "value": "gitlab/gitlab-runner:v18.5.0"}], "changed": "2026-12-01T11:05:00Z"}
                    ]},
                    {"type": "stack", "label": "Compose Stacks", "hits": [{"type": "stack", "id": "s1", "name": "gitlab", "context": [{"type": "server", "id": "e1", "name": "docker-01"}], "status": "running", "changed": "2026-11-30T08:00:00Z"}]},
                    {"type": "monitor", "label": "Monitors", "hits": [{"type": "monitor", "id": "m1", "name": "gitlab.example.com", "detail": "HTTPS · up 99.98%", "status": "up", "snippet": {"field": "keyword", "text": "https://gitlab.example.com/users/sign_in", "matches": [[8, 14]]}, "fields": [{"name": "kind", "value": "HTTPS"}]}]}
                ]});
                let (rows, hits) = crate::search::rows(&answer);
                s.set_search_text("gitlab".into());
                s.set_search_hit_count(hits.len() as i32);
                s.set_search_rows(ModelRc::new(VecModel::from(rows)));
                s.set_search_selected(1);
                s.set_search_open(true);
            }
            // Date And Time on the Appearance page, with a person's own
            // choices (Berlin, Year-Month-Day, 24-hour, weeks from Monday).
            if which == "date-time" {
                crate::datetime::set(
                    Some(crate::datetime::parse(&serde_json::json!({"timeZone": "Europe/Berlin", "dateFormat": "ymd", "clock": "24", "weekStart": "monday"}))),
                    None,
                );
                crate::datetime::show(&s, "Saved to your account.");
                s.set_settings_location(r"C:\Users\kim\AppData\Roaming\WeManageIt Desktop\settings.json".into());
                s.set_section(Section::Appearance);
            }
            if which == "sections" {
                s.set_section(Section::Sections);
            }
            if which == "appearance" {
                s.set_settings_location(r"C:\Users\kim\AppData\Roaming\WeManageIt Desktop\settings.json".into());
                s.set_theme_choice(1);
                s.set_density_choice(0);
                s.set_section(Section::Appearance);
                s.set_account_open(true);
            }
            if which == "light" {
                s.set_theme_choice(1);
            }
            if which == "about" {
                s.set_app_version(env!("CARGO_PKG_VERSION").into());
                s.set_settings_location(r"C:\Users\kim\AppData\Roaming\WeManageIt Desktop\settings.json".into());
                s.set_update_version("0.2.0".into());
                s.set_update_text("Version 0.2.0 is downloaded and verified. It installs when you quit.".into());
                s.set_update_action("Restart to Update".into());
                s.set_section(Section::About);
            }
            if which == "inbox" {
                let item = |title: &str, level: &str, event: &str, at: &str| {
                    crate::menus::preview(&InboxItem {
                        title: title.into(),
                        level: level.into(),
                        event: event.into(),
                        created_at: at.into(),
                        ..Default::default()
                    })
                };
                let list = vec![
                    item("backup-01 is offline", "critical", "opened", "2026-11-15T12:02:00Z"),
                    item("gitlab is unhealthy", "warning", "opened", "2026-11-15T11:48:00Z"),
                    item("docker-02 disk space", "info", "resolved", "2026-11-15T09:12:00Z"),
                ];
                s.set_inbox_preview(ModelRc::new(VecModel::from(list)));
                s.set_inbox_open(true);
            }
            if which == "infra" {
                infra_page(&s);
            }
            if which == "overview" {
                overview_page(&s);
            }
            if which == "updates" {
                updates_page(&s);
            }
            if which == "terminals" {
                terminals_page(&s);
            }
            if matches!(which, "terminal-new" | "terminal-settings" | "ssh-logins") {
                terminals_page(&s);
                let mut f = match which {
                    "terminal-new" => crate::terminals::new_form(serde_json::json!({
                        "envs": [{"id": "e1", "name": "nas-01", "agent": true}, {"id": "e2", "name": "media-02", "agent": false}],
                        "containers": {"e1": [{"name": "jellyfin", "image": "jellyfin/jellyfin:10.9"}, {"name": "sonarr", "image": "linuxserver/sonarr:4"}]},
                        "ssh": {}, "teleport": {}, "logins": {}
                    })),
                    "terminal-settings" => crate::terminals::settings_form(&crate::terminals::settings().unwrap_or_default()),
                    _ => crate::terminals::logins_form(
                        serde_json::json!([{"id": "r1", "subjectKind": "role", "subject": "admin", "subjectName": "admin", "logins": ["deploy", "www-data"], "serverTags": [], "stepUp": true}]),
                        serde_json::json!({}),
                    ),
                };
                (f.adjust)(&mut f);
                crate::forms::paint(&s, &f, true);
                s.set_form_open(true);
            }
            if which.starts_with("environments") {
                environments_page(&s, which);
            }
            if which == "hosts-enable" || which == "hosts-windows" {
                // Enabling is asked on media-02, which has it off, as the web's.
                hosts_page(&s, if which == "hosts-enable" { "hosts-off" } else { "hosts" });
                let v = crate::hosts::demo("e1", 0, crate::operations::now());
                let f = if which == "hosts-enable" { Some(crate::hosts::enable_form("e2")) } else { v.windows.as_ref().map(crate::hosts::windows_form) };
                if let Some(f) = f {
                    // The windows editor sits in the page, under its fold-out.
                    s.set_form_place(if which == "hosts-windows" { 4 } else { 0 });
                    crate::forms::paint(&s, &f, true);
                    s.set_form_open(true);
                }
            }
            if matches!(which, "host" | "hosts" | "hosts-off" | "hosts-devices" | "hosts-disks") {
                hosts_page(&s, which);
            }
            if which == "hardware" {
                s.set_section(Section::Hardware);
                s.set_list_area("Infrastructure".into());
                s.set_list_title("Hardware".into());
                s.set_list_description("Servers and equipment with their lifecycle, warranty and location.".into());
                s.set_list_tabs(ModelRc::default());
                s.set_list_hint(slint::SharedString::new());
                crate::docker::clear(&s);
                s.set_list_header_actions(ModelRc::new(slint::VecModel::from(vec![
                    crate::pages::action("hw-import", "Import CSV", false, false),
                    crate::pages::action("hw-export", "Export CSV", false, false),
                ])));
                s.set_list_cards(true);
                s.set_list_filter_off(true);
                s.set_list_side_off(true);
                s.set_list_rows(ModelRc::default());
                let now = crate::operations::now();
                crate::inventory::draw_hardware(&s, &crate::inventory::hardware_demo(now), &crate::rows::date(now.div_euclid(86_400)));
            }
            if which.starts_with("inventory") {
                inventory_page(&s, which);
            }
            if which == "monitoring" {
                monitoring_page(&s);
            }
            if which == "kubernetes" || which.starts_with("kube-") {
                kubernetes_page(&s, which);
            }
            if which.starts_with("templates") {
                templates_page(&s, which);
            }
            if matches!(which, "containers" | "fleet-images" | "networks" | "volumes") {
                fleet_page(&s, which);
            }
            if which.starts_with("stacks") {
                stacks_page(&s, which);
            }
            if matches!(which, "swarm" | "proxmox" | "azure" | "swarm-connect" | "proxmox-add" | "aci-connect") {
                platform_empty(&s, which);
                let envs = serde_json::json!([{"id": "e1", "name": "nas-01", "kind": "docker", "endpoint": "tcp://10.0.0.21:2376"}, {"id": "e2", "name": "media-02", "kind": "docker", "endpoint": "tcp://10.0.0.22:2376"}, {"id": "e3", "name": "edge-ber-1", "kind": "docker", "endpoint": "agent://edge-ber-1"}]);
                let dialog = match which {
                    "swarm-connect" => {
                        // Two managers ticked, so the order they are tried in shows.
                        let mut f = crate::forms::infra::swarm_form(&envs);
                        for n in ["media-02", "nas-01"] {
                            if let Some(c) = f.field(n) {
                                c.on = true;
                            }
                            (f.adjust)(&mut f);
                        }
                        Some(f)
                    }
                    "proxmox-add" => Some(crate::forms::infra::proxmox_form()),
                    "aci-connect" => Some(crate::forms::infra::azure_form()),
                    _ => None,
                };
                if let Some(f) = dialog {
                    crate::forms::paint(&s, &f, true);
                    s.set_form_open(true);
                }
            }
            if which.starts_with("servicemap") {
                service_map_page(&s, which);
            }
            if crate::operations::demo::PAGES.contains(&which) || which.starts_with("bk-") {
                crate::operations::demo::page(&s, which);
            }
            if crate::operations::catalog::index_of(which).is_some() {
                crate::operations::demo::catalog(&s, which);
            }
            if matches!(which, "server" | "images" | "server-host") {
                server_page(&s, which);
            }
            if matches!(which, "stack" | "compose") {
                stack_page(&s);
            }
            s.set_page(Page::Shell);
        }
        "executions" => {
            s.set_server_label("Production".into());
            s.set_server_host("wmi.example.com".into());
            s.set_username("kim".into());
            s.set_initials("KI".into());
            s.set_live_state(1);
            let job = |id: &str, label: &str, kind: &str, state: &str, resource: &str| Job {
                id: id.into(),
                label: label.into(),
                kind: kind.into(),
                state: state.into(),
                resource: resource.into(),
                actor: "kim".into(),
                created_at: "2026-11-15T14:02:00Z".into(),
                ..Default::default()
            };
            let jobs = [
                job("1", "Redeploy authentik", "stack.deploy", "running", "docker-01 › authentik"),
                job("2", "Restic backup: volumes", "backup.run", "running", "docker-02"),
                job("3", "Pull images authentik", "stack.pull", "succeeded", "docker-01 › authentik"),
                job("4", "Upgrade agent", "agent.upgrade", "failed", "backup-01"),
            ];
            s.set_list_area("Automation".into());
            s.set_list_title("Executions".into());
            s.set_list_description("Every queued, running and finished job, newest first.".into());
            s.set_list_tabs(ModelRc::new(VecModel::from(vec!["All".into(), "Running".into(), "Failed".into()])));
            s.set_list_columns(rows::job_columns());
            s.set_list_rows(rows::model(jobs.iter().map(rows::job_row).collect()));
            s.set_list_selected(0);
            s.set_list_summary(slint::SharedString::new());
            s.set_output_title("Redeploy authentik".into());
            s.set_output_subtitle("stack.deploy · Running · started by kim".into());
            s.set_output_text(
                "Pulling server (ghcr.io/goauthentik/server:2026.8.2)…\nRecreating authentik-server … done\nRecreating authentik-worker …".into(),
            );
            s.set_output_visible(true);
            s.set_section(Section::Executions);
            s.set_page(Page::Shell);
        }
        "password" => {
            s.set_password_mode(true);
            s.set_password_user("kim".into());
            s.set_password_step(crate::password::CODE);
            s.set_page(Page::Connect);
        }
        _ => s.set_page(Page::Connect),
    }
}
