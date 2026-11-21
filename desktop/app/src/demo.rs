//! `--demo connect|password|wait|shell|terminal|executions|stepup|server|images|stack|compose|infra|updates|environments|hosts|hosts-off|hosts-devices|hosts-disks|server-host|host|hardware|monitoring|kubernetes|templates|servicemap|inbox|alerts|about|search|appearance|light`: the pages with sample data and no
//! server, for screenshots and smoke runs in CI.

use slint::{ComponentHandle, ModelRc, VecModel};
use wmi_desktop_core::models::{Alert, ContainerItem, Environment, EnvironmentConnection, InboxItem, Job};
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
    crate::inventory::draw(s, &v, true, wmi_desktop_platform::utc_offset_minutes() as i64);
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
    crate::environments::draw(s, &v, true, crate::operations::now(), wmi_desktop_platform::utc_offset_minutes() as i64);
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
    crate::hosts::draw(s, &v, true, true, wmi_desktop_platform::utc_offset_minutes() as i64);
}

/// The Service Map (mockup 16), authentik-server chosen.
fn service_map_page(s: &AppState) {
    use crate::servicemap;
    use wmi_desktop_core::models::{Graph, GraphEdge, GraphNode};
    let node = |id: &str, kind: &str, health: &str, group: &str| GraphNode {
        id: id.into(),
        name: id.into(),
        kind: kind.into(),
        health: health.into(),
        group: group.into(),
        ..Default::default()
    };
    let edge = |from: &str, to: &str, kind: &str| GraphEdge { from: from.into(), to: to.into(), kind: kind.into(), ..Default::default() };
    let g = Graph {
        nodes: vec![
            node("authentik", "stack", "ok", ""),
            node("gitlab-stack", "stack", "ok", ""),
            node("authentik-server", "container", "ok", ""),
            node("postgres-authentik", "container", "ok", ""),
            node("gitlab", "container", "down", ""),
            node("gitlab-runner", "container", "ok", ""),
            node("postgres-gitlab", "container", "ok", ""),
            node("traefik", "container", "ok", "Edge"),
            node("Internet", "endpoint", "", "Edge"),
        ],
        edges: vec![
            edge("authentik-server", "authentik", "part-of"),
            edge("postgres-authentik", "authentik", "part-of"),
            edge("gitlab", "gitlab-stack", "part-of"),
            edge("gitlab-runner", "gitlab-stack", "part-of"),
            edge("postgres-gitlab", "gitlab-stack", "part-of"),
            edge("authentik-server", "postgres-authentik", "depends-on"),
            edge("gitlab", "postgres-gitlab", "depends-on"),
            edge("gitlab-runner", "gitlab", "depends-on"),
            edge("traefik", "authentik-server", "routes-to"),
            edge("traefik", "gitlab", "routes-to"),
            edge("Internet", "traefik", "routes-to"),
        ],
        ..Default::default()
    };
    let mut m = servicemap::layout(g);
    m.frames.iter_mut().for_each(|f| f.0 = f.0.replace("GITLAB-STACK", "GITLAB"));
    let i = m.nodes.iter().position(|n| n.name == "authentik-server");
    let (hot, cold) = servicemap::edge_paths(&m, i);
    s.set_list_area("Infrastructure".into());
    s.set_list_title("Service Map".into());
    s.set_list_description("How services reach each other, from container networks, published ports and observed traffic.".into());
    s.set_list_tag(Default::default());
    s.set_list_header_actions(ModelRc::default());
    s.set_list_tabs(ModelRc::new(VecModel::from(servicemap::TABS.iter().map(|t| slint::SharedString::from(*t)).collect::<Vec<_>>())));
    s.set_list_tab(0);
    s.set_list_actions(ModelRc::default());
    s.set_list_filter_placeholder("Find a service".into());
    s.set_list_columns(servicemap::table_columns());
    s.set_list_summary(slint::SharedString::new());
    s.set_map_nodes(servicemap::map_nodes(&m, i));
    s.set_map_frames(servicemap::map_frames(&m));
    s.set_map_hot(hot.into());
    s.set_map_cold(cold.into());
    s.set_map_width(m.width);
    s.set_map_height(m.height);
    s.set_list_side_columns(rows::pane_columns());
    s.set_list_side_width(340.0);
    s.set_list_side_title("authentik-server".into());
    s.set_list_side_rows(rows::model(servicemap::details(&m, i.unwrap_or(0)).iter().map(|(l, v, t)| rows::detail_row(l, v, *t)).collect()));
    s.set_list_hint("Click a service to see what it reaches · arrow keys move between services · Enter opens it in the browser".into());
    s.set_section(Section::Servicemap);
}

/// App Templates (mockup 15) with the Deploy dialog open.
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
        "swarm" => (Kind::Swarm, Section::Swarm),
        "proxmox" => (Kind::Proxmox, Section::Proxmox),
        _ => (Kind::Azure, Section::Azure),
    };
    crate::pages::reset_look(s);
    s.set_list_title(platforms::title(kind).into());
    s.set_list_description(platforms::description(kind).into());
    s.set_list_actions(ModelRc::default());
    s.set_list_tabs(ModelRc::default());
    let header = match kind {
        Kind::Proxmox => vec![crate::pages::action("browser", "+  Add Cluster", true, false)],
        Kind::Azure => vec![crate::pages::action("browser", "+  Connect Azure", true, false)],
        _ => vec![],
    };
    s.set_list_header_actions(ModelRc::new(VecModel::from(header)));
    s.set_list_filter_off(true);
    s.set_list_rows(ModelRc::default());
    let (title, text, button) = platforms::empty(kind);
    s.set_empty_title(title.into());
    s.set_empty_text(text.into());
    s.set_empty_action(if button.is_empty() { ActionItem::default() } else { crate::pages::action("browser", button, true, false) });
    s.set_section(section);
}

fn templates_page(s: &AppState) {
    crate::pages::reset_look(s);
    s.set_list_description(
        "Built-in, community and custom application templates for Compose and Kubernetes, and the catalogs that let operators deploy them themselves.".into(),
    );
    use wmi_desktop_core::models::AppTemplate;
    let t = |title: &str, what: &str| AppTemplate {
        id: title.into(),
        name: title.to_lowercase(),
        title: title.into(),
        categories: vec![what.into()],
        kind: "compose".into(),
        ..Default::default()
    };
    let list = [
        t("Vaultwarden", "Password manager"),
        t("Nextcloud", "Files and collaboration"),
        t("Uptime Kuma", "Status monitoring"),
        t("Gitea", "Git hosting"),
        t("Paperless-ngx", "Documents"),
        t("Immich", "Photos"),
    ];
    s.set_list_area("Infrastructure".into());
    s.set_list_title("App Templates".into());
    s.set_list_description(
        "Built-in, community and custom application templates for Compose and Kubernetes, and the catalogs that let operators deploy them themselves.".into(),
    );
    s.set_list_tag(Default::default());
    s.set_list_header_actions(ModelRc::default());
    s.set_list_tabs(ModelRc::default());
    s.set_list_actions(ModelRc::default());
    s.set_list_filter_placeholder("Filter app templates".into());
    s.set_list_rows(rows::model(list.iter().map(crate::templates::card).collect()));
    s.set_list_summary(slint::SharedString::new());
    s.set_list_hint("Choose a template to deploy it · add sources and edit templates in the browser".into());
    s.set_section(Section::Templates);
    let param = |label: &str, kind: i32, value: &str| crate::DeployParam {
        label: label.into(),
        hint: Default::default(),
        kind,
        value: value.into(),
        options: ModelRc::default(),
        chosen: 0,
        required: kind == 1,
    };
    s.set_deploy_title("Deploy Vaultwarden".into());
    s.set_deploy_text("Creates a Compose stack from the template and deploys it. Its output follows live.".into());
    s.set_deploy_name("vaultwarden".into());
    s.set_deploy_servers(ModelRc::new(VecModel::from(vec![slint::SharedString::from("docker-02"), "docker-01".into()])));
    s.set_deploy_server(0);
    s.set_deploy_params(ModelRc::new(VecModel::from(vec![
        param("Domain", 0, "vault.example.com"),
        param("Admin token", 1, "k3Jq9vTzP2mWx7Lr"),
        param("Data volume", 0, "vaultwarden-data"),
    ])));
    s.set_deploy_open(true);
}

/// A Kubernetes cluster's Workloads tab (mockup 14), nextcloud chosen.
fn kubernetes_page(s: &AppState) {
    use crate::platforms;
    let workload = |name: &str, kind: &str, ready: i64, desired: i64, state: &str, image: &str, created: &str| {
        serde_json::json!({"name": name, "namespace": "apps", "kind": kind, "ready": ready, "desired": desired, "updated": ready, "available": ready,
            "state": state, "images": [image], "created": created, "revision": "7", "problems": if ready < desired { vec!["Back-off restarting failed container (×14)"] } else { vec![] }})
    };
    let list = [
        workload("nextcloud", "Deployment", 1, 2, "failing", "nextcloud:31.0.9-apache", "2026-11-06T10:00:00Z"),
        workload("vaultwarden", "Deployment", 1, 1, "healthy", "vaultwarden/server:1.34.3", "2026-10-09T10:00:00Z"),
        workload("postgres", "StatefulSet", 1, 1, "healthy", "postgres:17-alpine", "2026-10-09T10:00:00Z"),
        workload("backup-nightly", "CronJob", 0, 0, "idle", "restic/restic:0.18", "2026-10-09T10:00:00Z"),
        workload("node-exporter", "DaemonSet", 3, 3, "healthy", "prom/node-exporter:1.9", "2026-10-09T10:00:00Z"),
    ];
    let tab = &platforms::tabs(platforms::Kind::Kubernetes)[0];
    s.set_list_area("Infrastructure › Kubernetes".into());
    s.set_list_title("k3s-prod".into());
    s.set_list_description("Kubernetes · agent://k3s-1".into());
    s.set_list_tag(Default::default());
    s.set_list_header_actions(ModelRc::default());
    s.set_list_tabs(ModelRc::new(VecModel::from(
        platforms::tabs(platforms::Kind::Kubernetes).iter().map(|t| slint::SharedString::from(t.title)).collect::<Vec<_>>(),
    )));
    s.set_list_tab(0);
    s.set_list_actions(ModelRc::default());
    s.set_list_filter_placeholder("Filter workloads".into());
    s.set_list_columns(platforms::columns(tab));
    s.set_list_rows(rows::model(list.iter().enumerate().map(|(i, v)| platforms::row(v, tab, i, "2026-11-18")).collect()));
    s.set_list_selected(0);
    s.set_list_summary(slint::SharedString::new());
    s.set_list_side_columns(rows::pane_columns());
    s.set_list_side_width(360.0);
    s.set_list_side_title("nextcloud".into());
    s.set_list_side_rows(rows::model(platforms::details(&list[0]).iter().map(|(l, v, t)| rows::detail_row(l, v, *t)).collect()));
    s.set_list_hint("Read-only here · deploy, scale and edit in the browser".into());
    s.set_platform_kind(Section::Kubernetes);
    s.set_section(Section::Platform);
}

/// Monitoring (mockup 13): gitlab failing, its logs beside the checks.
fn monitoring_page(s: &AppState) {
    use wmi_desktop_core::models::{Monitor, MonitorResource, MonitorState, UptimeBeat};
    let beats = |ms: &[i64], down_from: usize| {
        ms.iter()
            .enumerate()
            .map(|(i, m)| UptimeBeat { status: if i >= down_from { 0 } else { 1 }, latency_ms: Some(*m), ..Default::default() })
            .collect::<Vec<_>>()
    };
    let check = |name: &str, kind: &str, spec: serde_json::Value, env: &str, status: &str, ms: Option<i64>, recent: Vec<UptimeBeat>| Monitor {
        id: name.into(),
        name: name.into(),
        kind: kind.into(),
        spec,
        active: true,
        resource: Some(MonitorResource { kind: "stack".into(), environment_id: env.into(), id: name.into(), ..Default::default() }),
        state: MonitorState { status: status.into(), latency_ms: ms, recent, ..Default::default() },
    };
    let curve = [120, 118, 124, 119, 121, 140, 122, 118, 160, 210, 260, 300];
    let list = [
        check("gitlab", "http", serde_json::json!({"url": "http://gitlab/-/health"}), "docker-01", "down", None, beats(&curve, 9)),
        check("backup-01", "push", serde_json::json!({}), "backup-01", "down", None, beats(&[30, 31, 30, 29, 30, 31, 30, 30, 0, 0, 0, 0], 8)),
        check(
            "mail-01 smtp",
            "smtp",
            serde_json::json!({"hostname": "mail-01", "port": 25}),
            "mail-01",
            "pending",
            Some(840),
            beats(&[400, 420, 450, 520, 600, 640, 700, 760, 800, 820, 830, 840], 99),
        ),
        check(
            "authentik",
            "http",
            serde_json::json!({"url": "http://authentik:9000/-/health/live/"}),
            "docker-01",
            "up",
            Some(42),
            beats(&[40, 44, 41, 39, 42, 45, 40, 43, 41, 42, 44, 42], 99),
        ),
        check("postgres-authentik", "docker", serde_json::json!({}), "docker-01", "up", Some(8), beats(&[8, 8, 9, 8, 8, 8, 9, 8, 8, 8, 8, 8], 99)),
    ];
    let logs = "14:21:07 puma     Booting Puma, 4 workers
14:21:09 sidekiq  Redis connection established
14:21:12 puma     Worker 2 (pid 811) timed out after 60 s
14:21:12 nginx    upstream gitlab-workhorse: 502
14:21:15 gitaly   disk usage at 86% on /var/opt/gitlab
14:21:21 puma     Worker 2 (pid 902) booted
14:21:30 nginx    upstream gitlab-workhorse: 502
14:21:44 puma     Worker 0 (pid 802) timed out after 60 s
14:21:46 sidekiq  Job PipelineScheduleWorker done: 0.41 s
14:21:52 nginx    upstream gitlab-workhorse: 502";
    let act = |id: &str, label: &str| ActionItem { id: id.into(), label: label.into(), primary: false, needs_row: false };
    s.set_list_area("Infrastructure".into());
    s.set_list_title("Monitoring".into());
    s.set_list_description("Health checks and logs for every service, as the agents report them.".into());
    s.set_list_tag(Default::default());
    s.set_list_header_actions(ModelRc::default());
    s.set_list_tabs(ModelRc::new(VecModel::from(crate::pages::MONITOR_TABS.iter().map(|t| slint::SharedString::from(*t)).collect::<Vec<_>>())));
    s.set_list_tab_counts(ModelRc::new(VecModel::from(["58", ""].map(slint::SharedString::from).to_vec())));
    s.set_list_tab(0);
    s.set_list_actions(ModelRc::default());
    s.set_list_filter_placeholder("Filter checks".into());
    s.set_list_columns(rows::check_columns());
    s.set_list_rows(rows::model(list.iter().map(rows::check_row).collect()));
    s.set_list_selected(0);
    s.set_list_summary("2 failing · 1 pending · 55 passing".into());
    s.set_list_hint("Choose a check to follow its service's logs beside it · add and edit checks in the browser".into());
    s.set_output_title("gitlab".into());
    s.set_output_subtitle("Failing · HTTP 502 from http://gitlab/-/health".into());
    s.set_output_actions(ModelRc::new(VecModel::from(vec![act("pause", "Pause"), act("copy", "Copy")])));
    s.set_output_filterable(true);
    s.set_output_text(logs.into());
    s.set_output_visible(true);
    crate::pages::set_row_extras(s, Section::Monitoring, 0);
    s.set_section(Section::Monitoring);
}

/// The Hardware page (mockup 12): one warranty ending soon, one ended.
fn hardware_page(s: &AppState) {
    use wmi_desktop_core::models::{AssetAttributes, AssetDetail, AssetSummary};
    let asset = |name: &str, kind: &str, make: &str, model: &str, serial: &str, tag: &str, site: &str, rack: &str, life: &str, warranty: &str| AssetDetail {
        summary: AssetSummary { id: name.into(), kind: kind.into(), name: name.into(), ..Default::default() },
        attributes: AssetAttributes {
            manufacturer: make.into(),
            model: model.into(),
            serial: serial.into(),
            asset_tag: tag.into(),
            site: site.into(),
            rack: rack.into(),
            lifecycle: life.into(),
            warranty_end: warranty.into(),
            ..Default::default()
        },
    };
    let list = [
        asset("docker-01", "Server", "Dell", "PowerEdge R650xs", "7GK2XR3", "WM-0142", "Amsterdam", "R3 U12", "in_use", "2027-03-01"),
        asset("docker-02", "Server", "Dell", "PowerEdge R650xs", "7GK2XR4", "WM-0143", "Amsterdam", "R3 U14", "in_use", "2027-03-01"),
        asset("pve-01", "Server", "Supermicro", "SYS-1029P-WTR", "S41239810", "WM-0098", "Amsterdam", "R2 U20", "in_use", "2027-01-15"),
        asset("backup-01", "Server", "HPE", "ProLiant DL380 Gen10", "CZJ9310K2L", "WM-0061", "Rotterdam", "R1 U08", "in_use", "2026-08-31"),
        asset("core-sw-01", "Switch", "Ubiquiti", "USW-Pro-48-PoE", "F4E2C6A1B0D3", "WM-0120", "Amsterdam", "R3 U42", "in_use", "2028-05-20"),
        asset("ups-01", "UPS", "APC", "SMT3000RMI2U", "AS2041123456", "WM-0077", "Amsterdam", "R3 U01", "in_use", "2026-12-31"),
        asset("old-nas", "Storage", "Synology", "RS1219+", "1980PEN012345", "WM-0034", "Rotterdam", "R1 U30", "retired", "2025-02-28"),
    ];
    let act = |id: &str, label: &str| ActionItem { id: id.into(), label: label.into(), primary: false, needs_row: false };
    s.set_list_area("Inventory & Maps".into());
    s.set_list_title("Hardware".into());
    s.set_list_description("Servers and equipment with their lifecycle, warranty and location.".into());
    s.set_list_tag(Default::default());
    s.set_list_header_actions(ModelRc::new(VecModel::from(vec![act("inventory-browser", "Import CSV"), act("inventory-browser", "Export CSV")])));
    s.set_list_tabs(ModelRc::default());
    s.set_list_actions(ModelRc::default());
    s.set_list_filter_placeholder("Filter hardware".into());
    s.set_list_columns(rows::hardware_columns());
    s.set_list_rows(rows::model(list.iter().map(|a| rows::hardware_row(a, &a.summary.kind, "2026-11-18")).collect()));
    s.set_list_summary(slint::SharedString::new());
    s.set_list_hint("Warranty dates turn amber 90 days before they end · Enter opens the asset in the browser".into());
    crate::pages::set_row_extras(s, Section::Hardware, 0);
    s.set_section(Section::Hardware);
}

/// Terminals as the web's page, from the records the web harness serves
/// too (terminals-demo.json), with the first session's terminal shown.
fn terminals_page(s: &AppState) {
    let (list, settings) = crate::terminals::demo(crate::operations::now());
    crate::terminals::keep_settings(Some(settings));
    let act = |id: &str, label: &str, primary: bool| ActionItem { id: id.into(), label: label.into(), primary, needs_row: false };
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
    let act = |id: &str, label: &str, primary: bool| ActionItem { id: id.into(), label: label.into(), primary, needs_row: false };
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
    crate::imageupdates::draw(s, &v, true, wmi_desktop_platform::utc_offset_minutes() as i64);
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
        crate::hosts::draw(s, &h, true, false, wmi_desktop_platform::utc_offset_minutes() as i64);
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

pub fn show(ui: &AppWindow, which: &str) {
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
                | "terminal"
                | "stepup"
                | "server"
                | "images"
                | "containers"
                | "fleet-images"
                | "networks"
                | "volumes"
                | "stacks"
                | "swarm"
                | "proxmox"
                | "azure"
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
                | "servicemap"
                | "backups"
                | "restore"
                | "status"
                | "incident"
                | "oncall"
                | "status-pages"
                | "maintenance"
                | "oncall-schedules"
                | "incidents"
                | "changes"
                | "approvals"
                | "fleets"
                | "fleets-deployments"
                | "fleets-jobs"
                | "fleets-policies"
                | "inbox"
                | "alerts"
                | "about"
                | "search"
                | "appearance"
                | "light"
        ) || crate::operations::catalog::index_of(name).is_some() =>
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
            }])));
            s.set_list_columns(rows::server_columns());
            s.set_list_actions(ModelRc::default());
            s.set_list_title("Your Server Fleet".into());
            // The fleet's look only on the Servers page itself.
            if which == "shell" {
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
            if which == "shell" {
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
                s.set_list_rows(rows::model(fleet.agents.iter().map(crate::servers::card).collect()));
                s.set_list_card_buttons(ModelRc::new(VecModel::from(fleet.agents.iter().map(|a| crate::servers::buttons(a, true)).collect::<Vec<_>>())));
                s.set_list_card_height(crate::servers::RICH);
                s.set_list_card_per_row(3);
                s.set_list_sections(crate::servers::sections(&fleet));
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
                let answer = serde_json::json!({"groups": [
                    {"type": "server", "label": "Servers", "hits": [{"type": "server", "id": "e1", "name": "docker-01", "detail": "10.0.10.21 · production"}]},
                    {"type": "container", "label": "Containers", "more": true, "hits": [
                        {"type": "container", "id": "c1", "name": "gitlab", "context": [{"type": "server", "id": "e1", "name": "docker-01"}], "detail": "gitlab/gitlab-ce:18.5.1-ce.0", "nav": {"environmentId": "e1"}},
                        {"type": "container", "id": "c2", "name": "gitlab-runner", "context": [{"type": "server", "id": "e3", "name": "ci-runner-1"}], "detail": "gitlab/gitlab-runner:v18.5.0", "nav": {"environmentId": "e3"}}
                    ]},
                    {"type": "stack", "label": "Compose Stacks", "hits": [{"type": "stack", "id": "s1", "name": "gitlab", "context": [{"type": "server", "id": "e1", "name": "docker-01"}]}]},
                    {"type": "monitor", "label": "Monitors", "hits": [{"type": "monitor", "id": "m1", "name": "gitlab.wehostit.org", "detail": "HTTPS · up 99.98%"}]}
                ]});
                let (rows, hits) = crate::search::rows(&answer);
                s.set_search_text("gitlab".into());
                s.set_search_hit_count(hits.len() as i32);
                s.set_search_rows(ModelRc::new(VecModel::from(rows)));
                s.set_search_selected(1);
                s.set_search_open(true);
            }
            if which == "appearance" {
                s.set_settings_location(r"C:\Users\kim\AppData\Roaming\WeManageIt Desktop\settings.json".into());
                s.set_theme_choice(1);
                s.set_compact_choice(true);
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
            if which == "alerts" {
                let alert = |id: i64, title: &str, message: &str, level: &str, env: &str, kind: &str, name: &str, at: &str| Alert {
                    id,
                    title: title.into(),
                    message: message.into(),
                    level: level.into(),
                    environment: env.into(),
                    environment_id: if env.is_empty() { String::new() } else { format!("e-{env}") },
                    resource_kind: kind.into(),
                    resource_name: name.into(),
                    started_at: at.into(),
                    ..Default::default()
                };
                let list = [
                    alert(1, "Server offline", "No agent heartbeat for 2 h", "critical", "backup-01", "environment", "backup-01", "2026-11-15T12:02:00Z"),
                    alert(2, "Container unhealthy", "gitlab health check failing", "warning", "docker-01", "container", "gitlab", "2026-11-15T11:48:00Z"),
                    alert(3, "Memory above 85%", "7.1 of 8 GB for 10 min", "warning", "mail-01", "environment", "mail-01", "2026-11-15T10:31:00Z"),
                    alert(4, "Backup older than 26 h", "Policy: nightly-volumes", "warning", "", "backup", "nightly-volumes", "2026-11-15T08:00:00Z"),
                ];
                s.set_list_area("Alerts".into());
                s.set_list_title("Alerts".into());
                s.set_list_description("Open alerts first, then the most recent. Delivery to this app follows your notification settings.".into());
                s.set_list_tabs(ModelRc::new(VecModel::from(vec!["Open".into(), "Resolved".into(), "All".into()])));
                s.set_list_columns(rows::alert_columns());
                s.set_list_rows(rows::model(list.iter().map(rows::alert_row).collect()));
                s.set_list_summary(slint::SharedString::new());
                crate::pages::set_row_extras(&s, Section::Alerts, 0);
                s.set_section(Section::Alerts);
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
                hosts_page(&s, "hosts");
                let v = crate::hosts::demo("e1", 0, crate::operations::now());
                let f = if which == "hosts-enable" { Some(crate::hosts::enable_form("e2")) } else { v.windows.as_ref().map(crate::hosts::windows_form) };
                if let Some(f) = f {
                    crate::forms::paint(&s, &f, true);
                    s.set_form_open(true);
                }
            }
            if matches!(which, "host" | "hosts" | "hosts-off" | "hosts-devices" | "hosts-disks") {
                hosts_page(&s, which);
            }
            if which == "hardware" {
                hardware_page(&s);
            }
            if which.starts_with("inventory") {
                inventory_page(&s, which);
            }
            if which == "monitoring" {
                monitoring_page(&s);
            }
            if which == "kubernetes" {
                kubernetes_page(&s);
            }
            if which == "templates" {
                templates_page(&s);
            }
            if matches!(which, "containers" | "fleet-images" | "networks" | "volumes" | "stacks") {
                fleet_page(&s, which);
            }
            if matches!(which, "swarm" | "proxmox" | "azure") {
                platform_empty(&s, which);
            }
            if which == "servicemap" {
                service_map_page(&s);
            }
            if crate::operations::demo::PAGES.contains(&which) {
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
