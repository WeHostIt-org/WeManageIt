//! `--demo connect|password|wait|shell|terminal|executions|stepup|server|images|stack|compose|infra|updates|host|hardware|monitoring|kubernetes|templates|servicemap|inbox|alerts|about|search|appearance|light`: the pages with sample data and no
//! server, for screenshots and smoke runs in CI.

use slint::{ComponentHandle, ModelRc, VecModel};
use wmi_desktop_core::models::{Alert, ContainerItem, Environment, EnvironmentConnection, InboxItem, Job, LocalImage};
use wmi_desktop_terminal::Terminal;

use crate::{rows, ActionItem, AppState, AppWindow, Chip, Page, SavedServerItem, Section};

/// A server page's Overview tab (mockup 12).
fn host_page(s: &AppState) {
    use wmi_desktop_core::models::{DiskUsage, HostDetails, HostManagement, HostStatus, InfraServer, Thresholds, TimelineEntry, UsageSample};
    let host = HostDetails {
        hostname: "docker-01".into(),
        operating_system: "Debian GNU/Linux 13 (trixie)".into(),
        architecture: "x86_64".into(),
        kernel: "6.12.48+deb13-amd64".into(),
        cpus: 16,
        memory: 68_719_476_736,
        engine: "Docker".into(),
        engine_version: "28.3.2".into(),
        containers: 42,
        images: 96,
        management: HostManagement { enabled: true, available: true, reason: String::new() },
        status: Some(HostStatus {
            uptime_seconds: 41 * 86_400 + 3600,
            boot_time: "2026-10-08T06:12:00Z".into(),
            running_kernel: "6.12.48+deb13-amd64".into(),
            reboot_required: true,
            reboot_reasons: vec!["linux-image".into()],
        }),
        ..Default::default()
    };
    let disk = |mount: &str, total: i64, used: i64| DiskUsage { mount: mount.into(), fs_type: "ext4".into(), total, used };
    let usage = InfraServer {
        environment_id: "e1".into(),
        name: "docker-01".into(),
        kind: "docker".into(),
        latest: Some(UsageSample {
            cpu: 64.0,
            memory_used: 41_000_000_000,
            memory_total: 68_719_476_736,
            disks: vec![disk("/", 250_000_000_000, 120_000_000_000), disk("/var/lib/docker", 2_000_000_000_000, 1_660_000_000_000)],
        }),
        thresholds: Thresholds { cpu_warning: 60.0, cpu_critical: 90.0 },
        ..Default::default()
    };
    let change = |at: &str, kind: &str, title: &str, level: &str| TimelineEntry { at: at.into(), kind: kind.into(), title: title.into(), level: level.into() };
    let changes = [
        change("2026-11-17T09:12:00Z", "change", "Package openssl 3.5.1 → 3.5.4", "info"),
        change("2026-11-16T22:40:00Z", "alert", "Disk /var/lib/docker above 80%", "warning"),
        change("2026-11-15T14:03:00Z", "change", "Container gitlab image changed", "info"),
        change("2026-11-12T08:14:00Z", "change", "Docker 28.3.1 → 28.3.2", "info"),
        change("2026-11-02T03:00:00Z", "change", "Kernel 6.12.43 → 6.12.48", "info"),
    ];
    let act = |id: &str, label: &str| ActionItem { id: id.into(), label: label.into(), primary: false, needs_row: false };
    s.set_list_area("Infrastructure › Servers".into());
    s.set_list_title("docker-01".into());
    s.set_list_description("tcp://10.0.20.11:2376 · Docker · Agent · last heard 2026-11-17 13:48".into());
    s.set_list_tag("Online".into());
    s.set_list_tag_tone(1);
    s.set_list_header_actions(ModelRc::new(VecModel::from(vec![act("server-terminal", "Open Terminal")])));
    s.set_list_tabs(ModelRc::new(VecModel::from(crate::pages::SERVER_TABS.iter().map(|t| slint::SharedString::from(*t)).collect::<Vec<_>>())));
    s.set_list_tab(0);
    s.set_list_actions(ModelRc::default());
    s.set_list_filter_placeholder("Filter details".into());
    s.set_stats(ModelRc::new(VecModel::from(rows::host_stats(Some(&usage), Some(&host)))));
    s.set_list_main_title("Host".into());
    s.set_list_columns(rows::detail_columns());
    s.set_list_rows(rows::model(rows::host_summary(&host).iter().map(|(l, v, t)| rows::detail_row(l, v, *t)).collect()));
    s.set_list_side_title("Recent Changes".into());
    s.set_list_side_columns(rows::change_columns());
    s.set_list_side_rows(rows::model(changes.iter().enumerate().map(|(i, c)| rows::change_row(c, i)).collect()));
    s.set_list_summary(slint::SharedString::new());
    s.set_list_hint("Usage is sampled every minute · recent changes come from the inventory".into());
    crate::pages::set_row_extras(s, Section::Server, 0);
    s.set_section(Section::Server);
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
    s.set_list_tab(if section == Section::Containers { 1 } else { 0 });
    let servers = [("e1", "web-01"), ("e2", "nas-01")];
    match section {
        Section::Containers => {
            let c = |id: &str, name: &str, image: &str, state: &str, status: &str| ContainerItem {
                id: id.into(),
                names: vec![format!("/{name}")],
                image: image.into(),
                state: state.into(),
                status: status.into(),
                labels: Default::default(),
            };
            let list = [
                ("web-01", c("a3f91c2e7b10", "authentik-server", "ghcr.io/goauthentik/server:2026.8.2", "running", "Up 6 days")),
                ("web-01", c("c4e8f1027d66", "gitlab", "gitlab/gitlab-ce:18.5.1-ce.0", "running", "Up 2 hours (unhealthy)")),
                ("nas-01", c("5be2a91d0c47", "jellyfin", "jellyfin/jellyfin:10.9", "running", "Up 3 days")),
                ("nas-01", c("0d71c6e2b893", "backup-job", "restic/restic:0.17", "exited", "Exited (0) 2 hours ago")),
            ];
            s.set_list_columns(rows::container_columns());
            s.set_list_rows(rows::model(list.iter().map(|(srv, c)| rows::container_row(srv, c)).collect()));
        }
        Section::Images => {
            let img = |id: &str, tag: &str, size: i64, n: i64| LocalImage {
                id: format!("sha256:{id}"),
                tags: if tag.is_empty() { None } else { Some(vec![tag.into()]) },
                size,
                created: "2026-11-12T08:14:00Z".into(),
                containers: n,
                dangling: tag.is_empty(),
            };
            let list = [
                (0, img("4b1e0c9a7d21", "gitlab/gitlab-ce:18.5.1-ce.0", 3_412_000_000, 1)),
                (1, img("8c2f61d0e3a4", "jellyfin/jellyfin:10.9", 812_000_000, 1)),
                (1, img("a6b39e1d0c72", "", 51_000_000, 0)),
            ];
            s.set_list_columns(rows::fleet_columns(rows::image_columns()));
            s.set_list_rows(rows::model(list.iter().map(|(i, im)| rows::fleet_row(rows::image_row(im), servers[*i].0, servers[*i].1)).collect()));
        }
        Section::Networks => {
            let n = |id: &str, name: &str, subnet: &str, used: usize, built: bool| -> wmi_desktop_core::models::DockerNetwork {
                serde_json::from_value(json!({"id": id, "name": name, "driver": "bridge", "scope": "local", "internal": false, "attachable": false, "ipv6": false, "predefined": built, "created": "2026-11-02T09:00:00Z",
                    "subnets": [{"subnet": subnet, "gateway": "", "ipRange": ""}], "containers": (0..used).map(|i| json!({"id": format!("c{i}"), "name": format!("c{i}"), "ipv4": ""})).collect::<Vec<_>>()}))
                .unwrap_or_default()
            };
            let list = [
                (0, n("4f0a91c2d7e3", "authentik_default", "172.20.0.0/16", 2, false)),
                (0, n("9b1c0d2e3f40", "bridge", "172.17.0.0/16", 0, true)),
                (1, n("1a2b3c4d5e6f", "media_default", "172.21.0.0/16", 1, false)),
            ];
            s.set_list_columns(rows::fleet_columns(rows::network_columns()));
            s.set_list_rows(rows::model(list.iter().map(|(i, x)| rows::fleet_row(rows::network_row(x), servers[*i].0, servers[*i].1)).collect()));
        }
        Section::Volumes => {
            let v = |name: &str, size: i64, used: usize| -> wmi_desktop_core::models::DockerVolume {
                serde_json::from_value(json!({"name": name, "driver": "local", "scope": "local", "mountpoint": format!("/var/lib/docker/volumes/{name}/_data"), "created": "2026-11-02T09:00:00Z", "anonymous": false, "size": size,
                    "containers": (0..used).map(|i| json!({"id": format!("c{i}"), "name": format!("c{i}"), "target": "/data", "readOnly": false, "state": "running"})).collect::<Vec<_>>()}))
                .unwrap_or_default()
            };
            let list = [
                (0, v("gitlab_data", 9_100_000_000, 1)),
                (0, v("authentik_media", 42_000_000, 2)),
                (1, v("media_config", 120_000_000, 1)),
                (1, v("old_cache", 4_000_000, 0)),
            ];
            s.set_list_columns(rows::fleet_columns(rows::volume_columns()));
            s.set_list_rows(rows::model(list.iter().map(|(i, x)| rows::fleet_row(rows::volume_row(x), servers[*i].0, servers[*i].1)).collect()));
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

/// The Images page's Image Updates tab (mockup 11), two ticked.
fn updates_page(s: &AppState) {
    use wmi_desktop_core::models::{ImageUpdate, Pinning, UpdateTarget};
    let update = |image: &str, env: &str, pin: &str, risk: &str, stack: &str| ImageUpdate {
        environment_id: env.into(),
        environment: env.into(),
        image: image.into(),
        state: "available".into(),
        remote_digest: "sha256:9f2c41d07be3a65c8e1d".into(),
        containers: vec![format!("{}-1", if stack.is_empty() { "dovecot" } else { stack })],
        outdated: vec![format!("{}-1", if stack.is_empty() { "dovecot" } else { stack })],
        targets: if stack.is_empty() { vec![] } else { vec![UpdateTarget { kind: "stack".into(), id: stack.into(), name: stack.into() }] },
        checked_at: "2026-11-17T13:48:00Z".into(),
        available_since: Some("2026-11-16T22:10:00Z".into()),
        pinning: Pinning { kind: pin.into(), risk: risk.into() },
        ..Default::default()
    };
    let list = [
        update("ghcr.io/goauthentik/server:2026.8", "docker-01", "floating", "moves with patch releases", "authentik"),
        update("gitlab/gitlab-ce:18.5-ce.0", "docker-01", "floating", "moves with patch releases", "gitlab"),
        update("postgres:17-alpine", "docker-01", "floating", "moves with minor releases", "gitlab"),
        update("grafana/grafana:latest", "docker-02", "floating", "latest moves with every release", "monitoring"),
        update("valkey/valkey:8.1", "docker-02", "floating", "", "cache"),
        update("mailcow/dovecot:2.3", "mail-01", "version", "", ""),
    ];
    let act = |id: &str, label: &str, primary: bool| ActionItem { id: id.into(), label: label.into(), primary, needs_row: false };
    s.set_list_area("Infrastructure".into());
    s.set_list_title("Images".into());
    s.set_list_description("Every image on every server, and the newer images their registries offer.".into());
    s.set_list_tag(Default::default());
    s.set_list_header_actions(ModelRc::new(VecModel::from(vec![act("images-check", "Check Now", false), act("images-update", "Update 2 Stacks", true)])));
    s.set_list_tabs(ModelRc::new(VecModel::from(crate::pages::IMAGE_TABS.iter().map(|t| slint::SharedString::from(*t)).collect::<Vec<_>>())));
    s.set_list_tab_counts(ModelRc::new(VecModel::from(["96", "6", "14", "5"].map(slint::SharedString::from).to_vec())));
    s.set_list_tab(1);
    crate::pages::images_heading(s, 1);
    s.set_list_actions(ModelRc::default());
    s.set_list_filter_placeholder("Filter images".into());
    s.set_list_columns(rows::update_columns());
    s.set_list_rows(rows::model(list.iter().enumerate().map(|(i, u)| rows::update_row(u, i < 2)).collect()));
    s.set_stats(crate::pages::update_stats(&list));
    s.set_list_selected(0);
    s.set_list_summary("Checked 2026-11-17 13:48 · 6 updates".into());
    s.set_list_side_columns(rows::pane_columns());
    s.set_list_side_width(360.0);
    s.set_list_side_title(list[0].image.as_str().into());
    s.set_list_side_rows(rows::model(rows::update_details(&list[0])));
    s.set_list_hint("Space ticks an update · Enter opens its stack · updating pulls the new image and redeploys, with live output".into());
    s.set_image_update_count(6);
    crate::pages::set_row_extras(s, Section::Images, 1);
    s.set_section(Section::Images);
}

/// The Infrastructure Overview (mockup 10), with Platforms open.
fn infra_page(s: &AppState) {
    use wmi_desktop_core::models::{InfraCounts, InfraItem, InfraOverview, InfraServer, Thresholds, UsageSample};
    let server = |id: &str, name: &str, tag: &str, cpu: f64, used: i64, total: i64| InfraServer {
        environment_id: id.into(),
        name: name.into(),
        tags: vec![tag.into()],
        kind: "docker".into(),
        latest: Some(UsageSample { cpu, memory_used: used, memory_total: total, disks: vec![] }),
        thresholds: Thresholds { cpu_warning: 60.0, cpu_critical: 90.0 },
    };
    let item = |id: &str, source: &str, level: &str, kind: &str, title: &str, env: &str, detail: &str| InfraItem {
        id: id.into(),
        source: source.into(),
        level: level.into(),
        resource_kind: kind.into(),
        environment_id: "1".into(),
        title: title.into(),
        environment: env.into(),
        detail: detail.into(),
        ..Default::default()
    };
    let mut infra = crate::pages::Infra {
        overview: InfraOverview {
            counts: InfraCounts { servers: 12, online: 11, offline: 1, image_updates: 7, firing: 2, critical: 1, warnings: 2, failed_deployments: 1 },
            servers: vec![
                server("1", "ci-runner-1", "ci", 77.0, 12_000_000_000, 16_000_000_000),
                server("2", "mail-01", "mail", 64.0, 7_100_000_000, 8_000_000_000),
                server("3", "docker-01", "production", 31.0, 18_200_000_000, 32_000_000_000),
                server("4", "docker-02", "production", 12.0, 9_800_000_000, 32_000_000_000),
            ],
            items: vec![
                item("a", "agent", "critical", "environment", "backup-01", "backup-01", "Last seen 2 h ago"),
                item("b", "alert", "warning", "container", "gitlab", "docker-01", "Health check failing for 12 min"),
                item("c", "image-updates", "info", "environment", "7 image updates", "docker-01", "authentik, gitlab and postgres"),
                item("d", "alert", "warning", "stack", "monitoring", "docker-02", "4 of 5 services running"),
                item("e", "deployment", "warning", "", "Deployment of mailcow failed", "mail-01", "On mail-01 · the latest deployment in the last 24 hours"),
            ],
            unavailable: vec![],
        },
        ..Default::default()
    };
    let stack = |name: &str, state: &str| {
        let st = wmi_desktop_core::models::Stack { id: name.into(), name: name.into(), ..Default::default() };
        let status = wmi_desktop_core::models::StackStatus { id: name.into(), state: state.into(), ..Default::default() };
        (st, Some(status), "docker-01".to_string())
    };
    infra.stacks = ["authentik", "gitlab", "mailcow", "nextcloud", "vaultwarden"].iter().map(|n| stack(n, "running")).collect();
    infra.stacks.push(stack("monitoring", "partial"));
    s.set_list_area("Infrastructure".into());
    s.set_list_title("Infrastructure Overview".into());
    s.set_list_description("Everything WeManageIt runs, across every server and platform.".into());
    s.set_list_tag(Default::default());
    s.set_list_header_actions(ModelRc::default());
    s.set_list_tabs(ModelRc::default());
    s.set_list_actions(ModelRc::default());
    crate::pages::infra_look(s);
    s.set_list_rows(rows::model(infra.overview.items.iter().map(rows::attention_card).collect()));
    s.set_list_card_buttons(crate::pages::review_buttons(infra.overview.items.len()));
    s.set_stats(ModelRc::new(VecModel::from(crate::pages::infra_stats(&infra))));
    s.set_image_update_count(7);
    s.set_list_summary(slint::SharedString::new());
    s.set_list_hint("Enter opens a server · each Needs Attention button opens what needs you".into());
    crate::pages::set_row_extras(s, Section::Infra, 0);
    s.set_section(Section::Infra);
}

/// The stack page (mockup 05) on its Environment tab, or its Compose File.
fn stack_page(s: &AppState, compose: bool) {
    let act = |id: &str, label: &str, primary: bool, needs_row: bool| ActionItem { id: id.into(), label: label.into(), primary, needs_row };
    s.set_list_area("Infrastructure › Compose Stacks".into());
    s.set_list_title("authentik".into());
    s.set_list_description("On docker-01 · from Git (main @ 4c1e9a2) · version 18".into());
    s.set_list_tag("Running".into());
    s.set_list_tag_tone(1);
    s.set_list_header_actions(ModelRc::new(VecModel::from(vec![
        act("stack-pull", "Pull Images", false, false),
        act("stack-stop", "Stop", false, false),
        act("stack-redeploy", "Redeploy", true, false),
    ])));
    s.set_list_tabs(ModelRc::new(VecModel::from(crate::pages::STACK_TABS.iter().map(|t| slint::SharedString::from(*t)).collect::<Vec<_>>())));
    s.set_section(Section::Stack);
    crate::pages::set_row_extras(s, Section::Stack, if compose { 2 } else { 3 });
    if compose {
        s.set_list_tab(2);
        s.set_list_text_only(true);
        s.set_list_hint("Read-only here · edit the Compose file in the browser".into());
        s.set_output_title("Compose File".into());
        s.set_output_subtitle("authentik · read-only; edit it in the browser".into());
        s.set_output_actions(ModelRc::new(VecModel::from(vec![act("copy", "Copy", false, false)])));
        s.set_output_text(
            "services:
  server:
    image: ghcr.io/goauthentik/server:2026.8.2
    command: server
    env_file: .env
    ports:
      - \"9000:9000\"
    depends_on:
      - postgresql
  worker:
    image: ghcr.io/goauthentik/server:2026.8.2
    command: worker
    env_file: .env
  postgresql:
    image: postgres:17-alpine
    volumes:
      - database:/var/lib/postgresql/data
volumes:
  database:
"
            .into(),
        );
        s.set_output_visible(true);
        return;
    }
    let c = wmi_desktop_core::models::StackConfiguration {
        env_file: "AUTHENTIK_SECRET_KEY=not-shown
PG_PASS=not-shown
AUTHENTIK_EMAIL__HOST=smtp.example.com
AUTHENTIK_EMAIL__PASSWORD=bao://secret/authentik/smtp#password
AUTHENTIK_ERROR_REPORTING__ENABLED=
"
        .into(),
        bindings: Some([("PG_USER".to_string(), "authentik_db_user".to_string())].into()),
        ..Default::default()
    };
    let env = rows::env_entries(&c);
    s.set_list_tab(3);
    s.set_list_actions(ModelRc::new(VecModel::from(vec![act("reveal", "Show Value", false, true), act("copy-value", "Copy Value", false, true)])));
    s.set_list_hint("Values written in the stack stay masked until you show one · edit them in the browser".into());
    s.set_list_filter_placeholder("Filter variables".into());
    s.set_list_columns(rows::env_columns());
    s.set_list_rows(rows::model(env.iter().map(|e| rows::env_row(e, e.key == "AUTHENTIK_EMAIL__HOST")).collect()));
    s.set_list_selected(2);
    s.set_list_summary(slint::SharedString::new());
}

fn sample_servers() -> Vec<Environment> {
    let server = |id: &str, name: &str, endpoint: &str, kind: &str, mode: &str, asleep: bool, tags: &[&str]| Environment {
        id: id.into(),
        name: name.into(),
        endpoint: endpoint.into(),
        kind: kind.into(),
        tags: Some(tags.iter().map(|t| t.to_string()).collect()),
        connection: Some(EnvironmentConnection { mode: mode.into(), asleep, last_seen: "2026-11-15 09:41".into() }),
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
                | "updates"
                | "host"
                | "hardware"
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
                let mut term = Terminal::new(100, 24);
                term.feed(b"\x1b[1;32mkim@core-01\x1b[0m:\x1b[1;34m~\x1b[0m$ docker ps\r\n");
                term.feed(b"CONTAINER ID   IMAGE          STATUS\r\n");
                term.feed(b"3f2a9c1d4b5e   nginx:1.27     \x1b[32mUp 3 days\x1b[0m\r\n");
                term.feed(b"9b8e7d6c5a4f   postgres:17    \x1b[33mRestarting\x1b[0m\r\n");
                term.feed(b"\x1b[1;32mkim@core-01\x1b[0m:\x1b[1;34m~\x1b[0m$ ");
                let rows: Vec<_> = term.screen().iter().map(rows::term_row).collect();
                s.set_term_rows(ModelRc::new(VecModel::from(rows)));
                s.set_term_tabs(ModelRc::new(VecModel::from(vec![
                    slint::SharedString::from(crate::term::tab_title("core-01", "", "", "/bin/bash")),
                    crate::term::tab_title("web-01", "authentik-worker", "", "/bin/sh").into(),
                ])));
                s.set_term_current(0);
                s.set_term_viewers(crate::term::viewers_text(0).into());
                s.set_term_title("core-01 · Host Shell".into());
                s.set_term_status("Connected".into());
                s.set_term_open(true);
                s.set_section(Section::Terminals);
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
            if which == "updates" {
                updates_page(&s);
            }
            if which == "host" {
                host_page(&s);
            }
            if which == "hardware" {
                hardware_page(&s);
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
            if matches!(which, "server" | "images" | "stack" | "compose") {
                let container = |id: &str, name: &str, image: &str, state: &str, status: &str, stack: &str| ContainerItem {
                    id: id.into(),
                    names: vec![format!("/{name}")],
                    image: image.into(),
                    state: state.into(),
                    status: status.into(),
                    labels: [("com.docker.compose.project".to_string(), stack.to_string())].into_iter().filter(|(_, v)| !v.is_empty()).collect(),
                };
                let list = [
                    container("a3f91c2e7b10", "authentik-server", "ghcr.io/goauthentik/server:2026.8.2", "running", "Up 6 days", "authentik"),
                    container("9e02d1a4c5f3", "authentik-worker", "ghcr.io/goauthentik/server:2026.8.2", "running", "Up 6 days", "authentik"),
                    container("c4e8f1027d66", "gitlab", "gitlab/gitlab-ce:18.5.1-ce.0", "running", "Up 2 hours (unhealthy)", "gitlab"),
                    container("0d71c6e2b893", "uptime-probe", "wemanageit/probe:3.42", "exited", "Exited (0) 3 days ago", ""),
                ];
                s.set_list_area("Infrastructure › Servers".into());
                s.set_list_title("web-01".into());
                s.set_list_description("tcp://10.0.0.11:2376 · Docker · Agent · last heard 09:41".into());
                s.set_list_tag("Online".into());
                s.set_list_tag_tone(1);
                s.set_list_header_actions(ModelRc::new(VecModel::from(vec![ActionItem {
                    id: "server-terminal".into(),
                    label: "Open Terminal".into(),
                    primary: false,
                    needs_row: false,
                }])));
                s.set_list_tabs(ModelRc::new(VecModel::from(crate::pages::SERVER_TABS.iter().map(|t| slint::SharedString::from(*t)).collect::<Vec<_>>())));
                let act = |id: &str, label: &str| ActionItem { id: id.into(), label: label.into(), primary: false, needs_row: true };
                s.set_list_actions(ModelRc::new(VecModel::from(vec![
                    act("start", "Start"),
                    act("stop", "Stop"),
                    act("restart", "Restart"),
                    act("logs", "Logs"),
                    act("terminal", "Open Terminal"),
                ])));
                s.set_list_filter_placeholder("Filter containers".into());
                s.set_list_columns(rows::container_columns());
                s.set_list_rows(rows::model(list.iter().map(|c| rows::container_row("web-01", c)).collect()));
                s.set_list_summary(slint::SharedString::new());
                s.set_list_tab(1);
                crate::pages::set_row_extras(&s, Section::Server, 1);
                s.set_section(Section::Server);
                if which == "images" {
                    let image = |id: &str, tags: &[&str], size: i64, containers: i64, created: &str| LocalImage {
                        id: format!("sha256:{id}"),
                        tags: Some(tags.iter().map(|t| t.to_string()).collect()),
                        size,
                        created: created.into(),
                        containers,
                        dangling: tags.is_empty(),
                    };
                    let list = [
                        image("4b1e0c9a7d21", &["gitlab/gitlab-ce:18.5.1-ce.0"], 3_412_000_000, 1, "2026-11-12T08:14:00Z"),
                        image(
                            "8c2f61d0e3a4",
                            &["ghcr.io/goauthentik/server:2026.8.2", "ghcr.io/goauthentik/server:latest"],
                            712_000_000,
                            2,
                            "2026-11-03T16:40:00Z",
                        ),
                        image("e90a1f2b3c55", &["wemanageit/probe:3.42"], 38_600_000, 0, "2026-10-28T11:02:00Z"),
                        image("17d4c8e2f6b0", &["postgres:17-alpine"], 274_000_000, 1, "2026-10-21T09:30:00Z"),
                        image("a6b39e1d0c72", &[], 1_190_000_000, 0, "2026-09-30T22:15:00Z"),
                    ];
                    s.set_list_tab(6);
                    s.set_list_actions(ModelRc::default());
                    s.set_list_hint("Read-only here · Open in Browser to pull, prune or remove".into());
                    s.set_list_filter_placeholder("Filter images".into());
                    s.set_list_columns(rows::image_columns());
                    s.set_list_rows(rows::model(list.iter().map(rows::image_row).collect()));
                    s.set_list_summary(slint::SharedString::new());
                    crate::pages::set_row_extras(&s, Section::Server, 6);
                }
                if which == "stack" || which == "compose" {
                    stack_page(&s, which == "compose");
                }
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
