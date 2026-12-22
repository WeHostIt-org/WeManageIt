//! A Server's and a Compose Stack's pages as the web's (ServerWorkspace and
//! StackWorkspace): breadcrumbs, the title with its kind, a line of facts
//! with Status parts, the metric strip, the web's tabs, and the Overview's
//! panels (ui/components/detail.slint). Relationships sit under every tab.

use std::collections::BTreeMap;
use std::sync::Mutex;

use slint::{ModelRc, SharedString, VecModel};
use wmi_desktop_core::models::{
    ChangeDecision, ContainerItem, EngineHealth, Environment, HostDetails, InfraServer, MetricHistory, MetricPoint, Relationships, Stack, StackServices,
    StackSource,
};

use serde_json::json;
use wemanageit::{path, Client};

use crate::{AppState, ChartTick, DetailCell, DetailFact, DetailLink, DetailPanel, DetailRow, MetaPart, Stat};

pub(crate) fn model<T: Clone + 'static>(v: Vec<T>) -> ModelRc<T> {
    ModelRc::new(VecModel::from(v))
}

pub(crate) fn strings<S: AsRef<str>>(v: &[S]) -> ModelRc<SharedString> {
    model(v.iter().map(|s| SharedString::from(s.as_ref())).collect())
}

/// The web workspace's bytes: whole numbers from 10 up ("22 GiB").
pub fn bytes(n: i64) -> String {
    if n < 0 {
        return "Unknown".into();
    }
    let units = ["B", "KiB", "MiB", "GiB", "TiB"];
    let mut v = n as f64;
    let mut i = 0;
    while v >= 1024.0 && i < units.len() - 1 {
        v /= 1024.0;
        i += 1;
    }
    if v >= 10.0 || i == 0 {
        format!("{} {}", v.round(), units[i])
    } else {
        format!("{v:.1} {}", units[i])
    }
}

/// Whether a Server is reached through its agent.
pub fn is_agent(env: &Environment) -> bool {
    env.endpoint.starts_with("agent://")
}

pub(crate) fn stat(label: &str, value: String, detail: String) -> Stat {
    Stat { label: label.into(), value: value.into(), detail: detail.into(), tone: 0 }
}

pub(crate) fn plain(text: &str) -> MetaPart {
    MetaPart { text: text.into(), tone: -1 }
}

fn status(text: &str, tone: i32) -> MetaPart {
    MetaPart { text: text.into(), tone }
}

fn fact(label: &str, value: &str, mono: bool) -> DetailFact {
    DetailFact { label: label.into(), value: value.into(), mono }
}

pub(crate) fn text(t: &str) -> DetailCell {
    DetailCell { text: t.into(), tone: -1, ..Default::default() }
}

fn mono(t: &str) -> DetailCell {
    DetailCell { text: t.into(), tone: -1, mono: true, ..Default::default() }
}

pub(crate) fn tone_cell(t: &str, tone: i32) -> DetailCell {
    DetailCell { text: t.into(), tone, ..Default::default() }
}

pub(crate) fn panel(title: &str) -> DetailPanel {
    DetailPanel { title: title.into(), ..Default::default() }
}

pub(crate) fn table(p: &mut DetailPanel, columns: &[&str], widths: &[f32], rows: Vec<Vec<DetailCell>>) {
    p.columns = strings(columns);
    // Fractions of the row, as the cells are sized from them.
    let sum: f32 = widths.iter().sum::<f32>().max(0.001);
    p.widths = model(widths.iter().map(|w| w / sum).collect());
    p.rows = model(rows.into_iter().map(|cells| DetailRow { cells: model(cells) }).collect());
}

/// The web's FrozenChip: a freeze window's hold on deploying here.
fn freeze(gate: Option<&ChangeDecision>) -> Option<MetaPart> {
    let d = gate?;
    if d.outcome.is_empty() || d.outcome == "allow" {
        return None;
    }
    let label = match d.outcome.as_str() {
        "approval" => "Approval Required",
        "warn" => "Freeze Warning",
        _ => "Frozen",
    };
    let until = d.until.as_deref().filter(|u| !u.is_empty()).map(|u| format!(" until {}", crate::rows::short_time(u))).unwrap_or_default();
    Some(status(&format!("{label}{until}"), if d.outcome == "warn" { 1 } else { 2 }))
}

/// The page's Relationships panel, as the web's RelatedPanel; none when the
/// asset is not in the inventory.
pub fn relationships(rels: Option<&Relationships>) -> Option<DetailPanel> {
    let r = rels?;
    let mut p = panel("Relationships");
    p.buttons = strings(&["Open in Inventory", "Show on Service Map"]);
    if r.edges.is_empty() {
        p.empty_title = "No relationships yet".into();
        p.empty = "The inventory has not linked this to anything it runs on, stores on or serves.".into();
        return Some(p);
    }
    let verb = |k: &str, out: bool| -> String {
        let (a, b) = match k {
            "runs-on" => ("runs on", "hosts"),
            "part-of" => ("part of", "contains"),
            "depends-on" => ("depends on", "needed by"),
            "routes-to" => ("routes to", "receives from"),
            "backed-up-by" => ("backed up by", "backs up"),
            "monitored-by" => ("monitored by", "monitors"),
            "stores-on" => ("stores on", "holds data of"),
            "provisions" => ("provisions", "provisioned by"),
            _ => (k, k),
        };
        if out { a } else { b }.to_string()
    };
    let health = |h: &str| match h {
        "down" => ("Down", 2),
        "degraded" => ("Degraded", 1),
        "maintenance" => ("Maintenance", 4),
        "ok" => ("OK", 3),
        _ => ("Unknown", 4),
    };
    let mut rows = vec![];
    for (out, label) in [(true, "Relies on"), (false, "Used by")] {
        let edges: Vec<_> = r.edges.iter().filter(|e| if out { e.from == r.asset } else { e.to == r.asset }).collect();
        if edges.is_empty() {
            continue;
        }
        rows.push(vec![DetailCell { text: format!("{label} · {}", edges.len()).into(), tone: -1, ..Default::default() }, text(""), text("")]);
        for e in edges {
            let other = if out { &e.to } else { &e.from };
            let n = r.nodes.iter().find(|n| &n.id == other);
            let (h, t) = health(n.map(|n| n.health.as_str()).unwrap_or(""));
            rows.push(vec![
                text(&verb(&e.kind, out)),
                DetailCell { text: n.map(|n| n.name.clone()).unwrap_or_else(|| other.clone()).into(), link: true, tone: -1, ..Default::default() },
                tone_cell(h, t),
            ]);
        }
    }
    table(&mut p, &["Relationship", "Asset", "Health"], &[1.0, 2.0, 1.0], rows);
    Some(p)
}

/// A Server's page and what the web reads for it.
#[derive(Debug, Clone, Default)]
pub struct ServerView {
    pub env: Environment,
    pub health: Option<EngineHealth>,
    /// Why the engine could not be reached, if it could not.
    pub failure: String,
    /// When the engine last answered (Unix seconds).
    pub checked: i64,
    pub host: Option<HostDetails>,
    pub monitored: Option<InfraServer>,
    pub history: Option<MetricHistory>,
    pub containers: Option<Vec<ContainerItem>>,
    pub container_error: String,
    pub stacks: Vec<Stack>,
    pub gate: Option<ChangeDecision>,
    pub relations: Option<Relationships>,
}

static SERVER: Mutex<Option<ServerView>> = Mutex::new(None);
static STACK: Mutex<Option<StackView>> = Mutex::new(None);

/// The Server page's view as last read (or just its Server, before then).
pub fn server_view(env: &Environment) -> ServerView {
    SERVER.lock().ok().and_then(|v| v.clone()).filter(|v| v.env.id == env.id).unwrap_or_else(|| ServerView { env: env.clone(), ..Default::default() })
}

pub fn keep_server(v: ServerView) {
    if let Ok(mut s) = SERVER.lock() {
        *s = Some(v);
    }
}

/// The Stack page's view as last read.
pub fn stack_view(st: &Stack, server: &str) -> StackView {
    STACK.lock().ok().and_then(|v| v.clone()).filter(|v| v.stack.id == st.id).unwrap_or_else(|| StackView {
        stack: st.clone(),
        server: server.into(),
        ..Default::default()
    })
}

pub fn keep_stack(v: StackView) {
    if let Ok(mut s) = STACK.lock() {
        *s = Some(v);
    }
}

/// What the web's change check says about deploying to these.
async fn gate(client: &Client, servers: &[&str], stacks: &[&str]) -> Option<ChangeDecision> {
    client.call_as("POST", "/api/changes/check", &[], Some(json!({ "kind": "compose.deploy", "servers": servers, "stacks": stacks }))).await.ok()
}

async fn related(client: &Client, key: &str) -> Option<Relationships> {
    client.call_as("GET", &format!("{}/relationships", path("/api/inventory/assets/{id}", &[("id", key)])), &[], None).await.ok()
}

/// Reads a Server's page as the web does: the engine, its host, usage and
/// (on the Overview) its last hour, containers, Stacks, any freeze and its
/// relationships.
pub async fn fetch_server(client: &Client, env: &Environment, history: bool, now: i64) -> ServerView {
    let id = env.id.as_str();
    let health_path = path("/api/environments/{id}/health", &[("id", id)]);
    let host_path = path("/api/environments/{id}/host", &[("id", id)]);
    let containers_path = path("/api/environments/{id}/containers", &[("id", id)]);
    let key = format!("server:{id}");
    let ids = [id];
    // Each read only where the edition runs its module, as the web's.
    let serves = crate::nav::serves_module;
    let (engine, monitors, stacked) = (serves("containers"), serves("monitoring"), serves("stacks"));
    let (health, host, monitoring, hist, containers, stacks, gate, relations) = tokio::join!(
        async {
            if engine {
                Some(crate::pagecache::get_as::<EngineHealth>(client, &health_path, &[]).await)
            } else {
                None
            }
        },
        async {
            if serves("hosts") {
                crate::pagecache::get_as::<HostDetails>(client, &host_path, &[]).await.ok()
            } else {
                None
            }
        },
        async {
            if monitors {
                client.call_as::<Vec<InfraServer>>("GET", "/api/monitoring", &[], None).await.ok()
            } else {
                None
            }
        },
        async {
            if history && monitors {
                client.call_as::<MetricHistory>("GET", "/api/monitoring/history", &[("range", "1h"), ("environment", id)], None).await.ok()
            } else {
                None
            }
        },
        async {
            if engine {
                Some(crate::pagecache::get_as::<Vec<ContainerItem>>(client, &containers_path, &[]).await)
            } else {
                None
            }
        },
        async {
            if stacked {
                crate::pagecache::get_as::<Vec<Stack>>(client, "/api/stacks", &[]).await.ok()
            } else {
                None
            }
        },
        async {
            if serves("changes") {
                gate(client, &ids, &[]).await
            } else {
                None
            }
        },
        async {
            if serves("inventory") {
                related(client, &key).await
            } else {
                None
            }
        },
    );
    let (health, failure) = match health {
        Some(Ok(h)) => (Some(h), String::new()),
        Some(Err(e)) => (None, e.to_string()),
        None => (None, String::new()),
    };
    let (containers, container_error) = match containers {
        Some(Ok(c)) => (Some(c), String::new()),
        Some(Err(e)) => (None, e.to_string()),
        None => (None, String::new()),
    };
    ServerView {
        env: env.clone(),
        checked: if health.is_some() { now } else { 0 },
        health,
        failure,
        host,
        monitored: monitoring.and_then(|l| l.into_iter().find(|m| m.environment_id == env.id)),
        history: hist,
        containers,
        container_error,
        stacks: stacks.unwrap_or_default(),
        gate,
        relations,
    }
}

/// Reads a Stack's page as the web does: its running services, where its
/// files come from, any freeze and its relationships.
pub async fn fetch_stack(client: &Client, st: &Stack, server: &str) -> StackView {
    let services_path = path("/api/stacks/{id}/services", &[("id", &st.id)]);
    let source_path = path("/api/stacks/{id}/source", &[("id", &st.id)]);
    let key = format!("stack:{}", st.id);
    let ids = [st.id.as_str()];
    let (services, source, gate, relations) = tokio::join!(
        client.call_as::<StackServices>("GET", &services_path, &[], None),
        client.call_as::<StackSource>("GET", &source_path, &[], None),
        gate(client, &[], &ids),
        related(client, &key),
    );
    let (services, service_error) = match services {
        Ok(s) => (Some(s), String::new()),
        Err(e) => (None, e.to_string()),
    };
    let (source, source_error) = match source {
        Ok(s) => (Some(s), String::new()),
        Err(e) => (None, e.to_string()),
    };
    StackView { stack: st.clone(), server: server.into(), services, service_error, source, source_error, gate, relations }
}

/// A group on the Workloads table: a Compose project (saved as a Stack or
/// not) or a lone container.
pub struct Workload<'a> {
    pub name: String,
    pub project: bool,
    pub stack: Option<&'a Stack>,
    pub containers: Vec<&'a ContainerItem>,
}

pub fn workloads<'a>(containers: &'a [ContainerItem], stacks: &'a [Stack], env: &str) -> Vec<Workload<'a>> {
    let mut out: BTreeMap<String, Workload<'a>> = BTreeMap::new();
    for c in containers {
        let project = c.stack();
        let key = if project.is_empty() { format!("c:{}", c.name()) } else { format!("p:{project}") };
        out.entry(key)
            .or_insert_with(|| Workload {
                name: if project.is_empty() { c.name() } else { project.to_string() },
                project: !project.is_empty(),
                stack: (!project.is_empty()).then(|| stacks.iter().find(|s| s.environment_id == env && s.name == project)).flatten(),
                containers: vec![],
            })
            .containers
            .push(c);
    }
    for s in stacks.iter().filter(|s| s.environment_id == env) {
        out.entry(format!("p:{}", s.name)).or_insert_with(|| Workload { name: s.name.clone(), project: true, stack: Some(s), containers: vec![] });
    }
    let mut list: Vec<Workload<'a>> = out.into_values().collect();
    list.sort_by(|a, b| a.name.cmp(&b.name));
    list
}

/// The Server page's tabs, as the web's (Statistics for Docker, Fail2ban
/// for an agent): (id, label).
pub fn server_tabs(env: &Environment) -> Vec<(&'static str, &'static str)> {
    // WeRecoverIt's Server page has one tab: its backups (recover.rs).
    if crate::recover::reduced() {
        return vec![("overview", "Overview")];
    }
    let mut t = vec![("overview", "Overview"), ("containers", "Containers")];
    if env.kind == "docker" || env.kind.is_empty() {
        t.push(("statistics", "Statistics"));
    }
    t.extend([("networks", "Networking"), ("volumes", "Storage"), ("images", "Images"), ("software", "Software"), ("host", "Host"), ("observe", "Observe")]);
    if is_agent(env) {
        t.push(("fail2ban", "Fail2ban"));
    }
    t.push(("cost", "Cost"));
    // Only the tabs the edition runs, as the web's serverTabServed.
    t.retain(|(id, _)| id == &"overview" || crate::nav::serves_module(tab_module(id)));
    t
}

/// A tab's place on a Server's page: 0, the Overview, when it has no such tab.
pub fn server_tab_at(env: &Environment, id: &str) -> i32 {
    server_tabs(env).iter().position(|t| t.0 == id).unwrap_or(0) as i32
}

/// The module a Server page tab needs.
fn tab_module(id: &str) -> &'static str {
    match id {
        "software" => "software",
        "host" => "hosts",
        "observe" => "observability",
        "fail2ban" => "fail2ban",
        "cost" => "costs",
        _ => "containers",
    }
}

/// The heading, metric strip and tabs of a Server's page.
pub fn server_header(s: &AppState, v: &ServerView, admin: bool, now: i64) {
    let env = &v.env;
    let agent = is_agent(env);
    let engine = if v.health.as_ref().is_some_and(|h| h.engine == "Podman") { "Podman" } else { "Docker" };
    s.set_list_crumbs(strings(&["Infrastructure", "Environments", env.name.as_str()]));
    s.set_list_title(env.name.as_str().into());
    s.set_list_tag(if agent { format!("Agent · {engine}") } else { engine.to_string() }.into());
    s.set_list_tag_tone(5);
    let mut meta = vec![];
    let tags = env.tags.clone().unwrap_or_default();
    if !tags.is_empty() {
        meta.push(plain(&format!("{} ·", tags.join(" · "))));
    }
    // The engine's state needs Containers; without it nothing reads it.
    let engine = crate::nav::serves_module("containers");
    if engine {
        meta.push(if !v.failure.is_empty() {
            status("Unreachable", 2)
        } else if v.health.is_some() {
            status(if agent { "Agent connected" } else { "Engine connected" }, 3)
        } else {
            status("Checking", 0)
        });
    }
    meta.extend(freeze(v.gate.as_ref()));
    let mut tail = vec![];
    if v.checked > 0 {
        tail.push(format!("checked {}", crate::infra::ago(&crate::infra::iso(v.checked), now)));
    }
    let latest = v.monitored.as_ref().filter(|m| m.supported).and_then(|m| m.latest.as_ref());
    if let Some(l) = latest {
        tail.push(format!("telemetry {}", crate::infra::ago(&l.at, now)));
    }
    if !tail.is_empty() {
        // Without the engine's state the tags' separator already leads.
        let lead = if meta.last().is_some_and(|m| m.text.as_str().ends_with('·')) { "" } else { "· " };
        meta.push(plain(&format!("{lead}{}", tail.join(" · "))));
    }
    s.set_list_meta(model(meta));
    let mut actions = vec![];
    if admin && agent && crate::nav::serves_module("terminals") {
        actions.push(crate::pages::action("server-host-terminal", "Open Host Terminal", false, false));
    }
    actions.push(crate::pages::action("server-refresh", "Refresh", false, false));
    s.set_list_header_actions(model(actions));
    let running = v.containers.as_ref().map(|c| c.iter().filter(|x| x.state == "running").count()).unwrap_or(0);
    let projects = v.containers.as_ref().map(|c| workloads(c, &v.stacks, &env.id).iter().filter(|w| w.project).count()).unwrap_or(0);
    let pct = |used: i64, total: i64| if total > 0 { (used as f64 / total as f64 * 100.0).round() as i64 } else { 0 };
    let mut stats = vec![
        stat(
            "CPU",
            latest.map(|l| format!("{:.0}%", l.cpu)).unwrap_or_else(|| "Unknown".into()),
            match &v.health {
                Some(h) => format!("{} logical cores", h.cpus),
                None if agent => "Waiting for the agent".into(),
                None => "Engine not reporting".into(),
            },
        ),
        stat(
            "Memory",
            match (latest, &v.health) {
                (Some(l), _) => format!("{} / {}", bytes(l.memory_used), bytes(l.memory_total)),
                (None, Some(h)) => format!("{} total", bytes(h.memory)),
                _ => "Unknown".into(),
            },
            latest.map(|l| format!("{}% used", pct(l.memory_used, l.memory_total))).unwrap_or_else(|| "Usage needs an agent-managed Server".into()),
        ),
        stat(
            "Storage",
            latest.map(|l| format!("{} / {}", bytes(l.disk_used), bytes(l.disk_total))).unwrap_or_else(|| "Unknown".into()),
            latest.map(|l| format!("{}% used", pct(l.disk_used, l.disk_total))).unwrap_or_else(|| "Usage needs an agent-managed Server".into()),
        ),
    ];
    // Workloads are containers: only where the edition runs them.
    if engine {
        stats.push(stat(
            "Workloads",
            v.containers.as_ref().map(|c| format!("{} containers", c.len())).unwrap_or_else(|| "Unknown".into()),
            if v.containers.is_some() {
                format!("{projects} Compose projects · {running} running")
            } else if !v.failure.is_empty() {
                "Engine unreachable".into()
            } else {
                "Loading".into()
            },
        ));
    }
    s.set_stats(model(stats));
    let tabs = server_tabs(env);
    s.set_list_tabs(strings(&tabs.iter().map(|t| t.1).collect::<Vec<_>>()));
    s.set_list_tab_counts(strings(
        &tabs
            .iter()
            .map(|t| if t.0 == "containers" { v.containers.as_ref().map(|c| c.len().to_string()).unwrap_or_default() } else { String::new() })
            .collect::<Vec<_>>(),
    ));
}

/// "05:20 PM" in local time, as the web's chart ticks.
fn clock(t: i64, offset: i64) -> String {
    let local = (t + offset * 60).rem_euclid(86400);
    let (h, m) = (local / 3600, local % 3600 / 60);
    let (h12, half) = (if h % 12 == 0 { 12 } else { h % 12 }, if h < 12 { "AM" } else { "PM" });
    format!("{h12:02}:{m:02} {half}")
}

/// Path commands for a 0–100 series over the last hour, in a 1000 × 300
/// box; a gap in the samples starts a new line.
pub fn line(points: &[MetricPoint], value: fn(&MetricPoint) -> f64, from: i64, to: i64, dashed: bool) -> String {
    let span = (to - from).max(1) as f64;
    let mut out = String::new();
    let mut last: Option<(f64, f64)> = None;
    for p in points {
        let Some(t) = crate::operations::secs(&p.at) else { continue };
        let x = (t - from) as f64 / span * 1000.0;
        let y = 300.0 - value(p).clamp(0.0, 100.0) * 3.0;
        match last {
            Some((lx, ly)) if dashed => {
                // Dashes of 12 with gaps of 8 along the segment.
                let len = ((x - lx).powi(2) + (y - ly).powi(2)).sqrt().max(0.001);
                let mut d = 0.0;
                while d < len {
                    let e = (d + 12.0).min(len);
                    out.push_str(&format!(
                        "M{:.1} {:.1} L{:.1} {:.1} ",
                        lx + (x - lx) * d / len,
                        ly + (y - ly) * d / len,
                        lx + (x - lx) * e / len,
                        ly + (y - ly) * e / len
                    ));
                    d += 20.0;
                }
            }
            Some(_) => out.push_str(&format!("L{x:.1} {y:.1} ")),
            None if !dashed => out.push_str(&format!("M{x:.1} {y:.1} ")),
            None => {}
        }
        last = Some((x, y));
    }
    out.trim_end().to_string()
}

/// The Resource Use chart, its ticks, legend and data.
fn chart(s: &AppState, points: &[MetricPoint], now: i64, offset: i64) {
    let from = now - 3600;
    s.set_detail_chart_a(line(points, |p| p.cpu, from, now, false).into());
    s.set_detail_chart_b(line(points, |p| p.memory, from, now, true).into());
    let step = 600;
    let local_from = from + offset * 60;
    let first = (local_from + step - 1).div_euclid(step) * step - offset * 60;
    let ticks: Vec<ChartTick> =
        (0..7).map(|k| first + k * step).filter(|t| *t <= now).map(|t| ChartTick { at: ((t - from) as f32 / 3600.0), text: clock(t, offset).into() }).collect();
    s.set_detail_chart_ticks(model(ticks));
    let now_of = |f: fn(&MetricPoint) -> f64| points.last().map(|p| format!(" · now {:.1}%", f(p))).unwrap_or_default();
    s.set_detail_chart_legend(strings(&[format!("CPU{}", now_of(|p| p.cpu)), format!("Memory{}", now_of(|p| p.memory))]));
    let mut data = panel("");
    let rows = points
        .iter()
        .map(|p| {
            vec![
                text(&crate::operations::secs(&p.at).map(|t| clock(t, offset)).unwrap_or_default()),
                text(&format!("{:.1}", p.cpu)),
                text(&format!("{:.1}", p.memory)),
            ]
        })
        .collect();
    table(&mut data, &["Time", "CPU (%)", "Memory (%)"], &[1.0, 1.0, 1.0], rows);
    s.set_detail_chart_data(data);
}

/// The Server page's Overview.
pub fn server_overview(s: &AppState, v: &ServerView, now: i64) {
    let env = &v.env;
    let agent = is_agent(env);
    let offset = crate::datetime::offset_minutes() as i64;
    let series = v.history.as_ref().and_then(|h| h.series.iter().find(|x| x.environment_id == env.id));
    let mut usage = panel("Resource Use");
    match (v.monitored.as_ref().filter(|m| m.supported), series) {
        (Some(_), Some(sr)) => {
            usage.meta = format!("Last hour · {}-minute averages", (v.history.as_ref().map(|h| h.bucket_seconds).unwrap_or(60) as f64 / 60.0).round()).into();
            usage.chart = true;
            chart(s, &sr.points, now, offset);
        }
        _ => {
            usage.note = if agent {
                match v.monitored.as_ref().map(|m| m.last_error.as_str()).filter(|e| !e.is_empty()) {
                    Some(e) => format!("Metrics could not be collected: {e}"),
                    None => "No samples in the last hour yet. The agent reports on the monitoring interval.".into(),
                }
            } else {
                "CPU, memory and disk history come from agent-managed Servers. This engine is connected directly, so only its capacity is known.".into()
            }
            .into();
        }
    }
    let mut facts_list = vec![
        fact("Address", &env.endpoint, true),
        fact("Runtime", &v.health.as_ref().map(|h| format!("Docker {}", h.version)).unwrap_or_else(|| "Unknown".into()), false),
        fact(
            "Operating system",
            &v.host
                .as_ref()
                .map(|h| h.operating_system.clone())
                .filter(|o| !o.is_empty())
                .or_else(|| v.health.as_ref().map(|h| h.os.clone()).filter(|o| !o.is_empty()))
                .unwrap_or_else(|| "Unknown".into()),
            false,
        ),
        fact("Capacity", &v.health.as_ref().map(|h| format!("{} cores · {}", h.cpus, bytes(h.memory))).unwrap_or_else(|| "Unknown".into()), false),
        fact(
            "Connection",
            &if agent {
                match env.connection.as_ref().filter(|c| c.mode == "async") {
                    Some(c) => format!("Agent, checks in every {}s", c.checkin_seconds),
                    None => "Agent, live".into(),
                }
            } else if env.has_tls {
                "Mutual TLS".into()
            } else {
                "Local socket".into()
            },
            false,
        ),
    ];
    if let Some(st) = v.host.as_ref().and_then(|h| h.status.as_ref()) {
        facts_list.push(fact("Uptime", &format!("{} days", (st.uptime_seconds as f64 / 86400.0).round()), false));
        facts_list.push(fact("Restart needed", if st.reboot_required { "Yes" } else { "No" }, false));
    }
    let mut facts = panel("Server Facts");
    facts.facts = model(facts_list);
    // Operational Context links only to what the edition runs.
    let mut links = vec![];
    if crate::nav::serves_module("backuppolicies") {
        links.push(DetailLink {
            label: "Recovery Points".into(),
            text: format!("Backup policies and copies for {}, with their freshness and restore tests", env.name).into(),
        });
    }
    if crate::nav::serves_module("vulnerabilities") {
        links.push(DetailLink { label: "Vulnerabilities".into(), text: format!("Findings in images running on {}", env.name).into() });
    }
    let mut context = panel("Operational Context");
    context.links = model(links.clone());
    let mut work = panel("Workloads");
    if !v.container_error.is_empty() {
        work.empty = format!("Inventory unavailable: {}", v.container_error).into();
    } else if let Some(list) = &v.containers {
        let groups = workloads(list, &v.stacks, &env.id);
        work.meta = format!("{} on this Server", groups.len()).into();
        if groups.is_empty() {
            work.empty = "No containers or saved Stacks on this Server yet.".into();
        }
        let rows = groups
            .iter()
            .map(|g| {
                let n = g.containers.len();
                let up = g.containers.iter().filter(|c| c.state == "running").count();
                let unhealthy = g.containers.iter().filter(|c| c.status.contains("unhealthy")).count();
                let state = if n == 0 {
                    tone_cell("Not running", 4)
                } else if unhealthy > 0 {
                    tone_cell(&format!("{unhealthy} unhealthy"), 1)
                } else if up == n {
                    tone_cell(&format!("{up} running"), 3)
                } else {
                    tone_cell(&format!("{up} of {n} running"), if up > 0 { 1 } else { 4 })
                };
                let sub = if !g.project {
                    "Container".to_string()
                } else if g.stack.is_some() {
                    format!("Compose Stack · {n} container{}", if n == 1 { "" } else { "s" })
                } else {
                    format!("Compose project, not saved in {}", crate::nav::product())
                };
                let mut images: Vec<&str> = vec![];
                for c in &g.containers {
                    if !images.contains(&c.image.as_str()) {
                        images.push(&c.image);
                    }
                }
                let images = if images.is_empty() { "—".to_string() } else { images.join(", ") };
                vec![DetailCell { text: g.name.as_str().into(), sub: sub.into(), link: true, tone: -1, ..Default::default() }, state, mono(&images)]
            })
            .collect();
        table(&mut work, &["Workload", "State", "Images"], &[1.4, 1.0, 2.4], rows);
    } else {
        work.empty = "Loading workloads…".into();
    }
    s.set_detail_left(usage);
    s.set_detail_right(facts);
    let mut rest = vec![];
    if !links.is_empty() {
        rest.push(context);
    }
    if crate::nav::serves_module("containers") {
        rest.push(work);
    }
    rest.extend(relationships(v.relations.as_ref()));
    s.set_detail_panels(model(rest));
    s.set_detail_on(true);
}

/// A Compose Stack's page and what the web reads for it.
#[derive(Debug, Clone, Default)]
pub struct StackView {
    pub stack: Stack,
    pub server: String,
    pub services: Option<StackServices>,
    pub service_error: String,
    pub source: Option<StackSource>,
    pub source_error: String,
    pub gate: Option<ChangeDecision>,
    pub relations: Option<Relationships>,
}

fn short(c: &str) -> String {
    c.chars().take(12).collect()
}

/// The Stack page's tabs, as the web's: (id, label).
pub fn stack_tabs(st: &Stack) -> Vec<(&'static str, &'static str)> {
    let mut t = vec![("overview", "Overview")];
    if st.configuration.source == "git" {
        t.push(("info", "Info"));
    }
    t.extend([("configuration", "Configuration"), ("software", "Software"), ("logs", "Logs"), ("observe", "Observe"), ("cost", "Cost")]);
    t
}

fn source_label(src: Option<&StackSource>) -> &'static str {
    match src {
        None => "Compose Stack",
        Some(s) if s.owner.as_ref().is_some_and(|o| o.kind == "sync") => "Git managed · Resource sync",
        Some(s) if s.owner.is_some() => "Git managed · repository",
        Some(s) if s.mode == "git" => "Git Stack",
        Some(s) if s.mode == "host" => "Host files",
        Some(_) => "Edited in WeManageIt",
    }
}

/// The heading, metric strip and tabs of a Stack's page.
pub fn stack_header(s: &AppState, v: &StackView, now: i64) {
    let st = &v.stack;
    let declared = st.services.clone().unwrap_or_default();
    let server = if v.server.is_empty() { "an unknown environment" } else { v.server.as_str() };
    s.set_list_crumbs(strings(&["Infrastructure", if v.server.is_empty() { "Server" } else { v.server.as_str() }, "Compose Stacks", st.name.as_str()]));
    s.set_list_title(st.name.as_str().into());
    s.set_list_tag(source_label(v.source.as_ref()).into());
    s.set_list_tag_tone(5);
    let health = v.services.as_ref().map(|x| x.health.as_str()).filter(|h| !h.is_empty()).unwrap_or("unknown");
    let tone = match health {
        "healthy" | "running" => 3,
        "degraded" | "partial" => 1,
        "stopped" => 4,
        "down" => 2,
        _ => 0,
    };
    let mut meta = vec![
        plain(&format!("{} service{} on {server} ·", declared.len(), if declared.len() == 1 { "" } else { "s" })),
        status(&if health == "unknown" { "Health unknown".to_string() } else { crate::rows::title_case(health) }, tone),
        plain(&format!("· version {} saved {}", st.version, crate::infra::ago(&st.updated, now))),
    ];
    meta.extend(freeze(v.gate.as_ref()));
    s.set_list_meta(model(meta));
    s.set_list_header_actions(model(vec![crate::pages::action("stack-review", "Review and Deploy", true, false)]));
    let instances: Vec<_> = v.services.as_ref().map(|x| x.services.iter().flat_map(|sv| sv.containers.iter()).collect()).unwrap_or_default();
    let running = instances.iter().filter(|c| c.state == "running").count();
    let (source_value, source_detail) = match &v.source {
        None => ("…".to_string(), "Loading".to_string()),
        Some(src) => match (&src.owner, &src.git) {
            (Some(o), _) => (
                o.name.clone(),
                if o.drift {
                    "Changed here since the last sync".into()
                } else if o.git_only {
                    "Git-only: change it in Git".into()
                } else {
                    "Matches the last sync".into()
                },
            ),
            (None, Some(g)) => (
                if g.repository.is_empty() { "Git".into() } else { g.repository.clone() },
                if g.deployed.is_empty() {
                    "Not deployed yet".into()
                } else if !g.latest.is_empty() && g.latest != g.deployed {
                    format!("{} available", short(&g.latest))
                } else {
                    format!("At {}", short(&g.deployed))
                },
            ),
            (None, None) => (
                if src.mode == "host" { "Host files" } else { "WeManageIt" }.into(),
                format!("{} file{}", src.files.len(), if src.files.len() == 1 { "" } else { "s" }),
            ),
        },
    };
    s.set_stats(model(vec![
        stat(
            "Services",
            declared.len().to_string(),
            v.services
                .as_ref()
                .map(|x| format!("{} ignored for health", x.services.iter().filter(|s| s.ignored).count()))
                .unwrap_or_else(|| "Declared in the definition".into()),
        ),
        stat(
            "Instances",
            if v.services.is_some() { instances.len().to_string() } else { "Unknown".into() },
            if v.services.is_some() {
                format!("{running} running")
            } else if !v.service_error.is_empty() {
                "Engine unreachable".into()
            } else {
                "Loading".into()
            },
        ),
        stat("Source", source_value, source_detail),
        stat("Version", format!("v{}", st.version), format!("saved {}", crate::infra::ago(&st.updated, now))),
    ]));
    let tabs = stack_tabs(st);
    s.set_list_tabs(strings(&tabs.iter().map(|t| t.1).collect::<Vec<_>>()));
    s.set_list_tab_counts(ModelRc::default());
}

/// The Stack page's Overview.
pub fn stack_overview(s: &AppState, v: &StackView) {
    let st = &v.stack;
    let declared = st.services.clone().unwrap_or_default();
    let mut services = panel("Services");
    if let Some(sv) = &v.services {
        let n: usize = sv.services.iter().map(|x| x.containers.len()).sum();
        services.meta = format!("{n} instance{}", if n == 1 { "" } else { "s" }).into();
    }
    if !v.service_error.is_empty() {
        services.empty = format!("Running state unavailable: {}", v.service_error).into();
    }
    let rows = declared
        .iter()
        .map(|d| {
            let live = v.services.as_ref().and_then(|x| x.services.iter().find(|s| s.name == d.name));
            let list = live.map(|l| l.containers.clone()).unwrap_or_default();
            let names: Vec<String> =
                list.iter().map(|c| c.names.first().map(|n| n.trim_start_matches('/').to_string()).unwrap_or_else(|| short(&c.id))).collect();
            let name = DetailCell {
                text: d.name.as_str().into(),
                sub: if live.is_some_and(|l| l.ignored) { "Ignored for Stack health".into() } else { SharedString::new() },
                tone: -1,
                links: strings(&names),
                ..Default::default()
            };
            let image = mono(&if d.build {
                "Built from source".to_string()
            } else if !d.image.is_empty() {
                d.image.clone()
            } else {
                list.first().map(|c| c.image.clone()).unwrap_or_else(|| "—".into())
            });
            let state = if v.services.is_none() {
                tone_cell("Unknown", 0)
            } else if list.is_empty() {
                tone_cell("No container", 4)
            } else {
                let tone = |c: &wmi_desktop_core::models::ServiceContainer| {
                    if c.state == "running" {
                        if c.status.contains("unhealthy") {
                            1
                        } else {
                            3
                        }
                    } else if c.state == "exited" {
                        4
                    } else {
                        1
                    }
                };
                // One Status per container, in the first one's tone.
                DetailCell {
                    tone: tone(&list[0]),
                    lines: strings(&list.iter().map(|c| if c.status.is_empty() { c.state.clone() } else { c.status.clone() }).collect::<Vec<_>>()),
                    ..Default::default()
                }
            };
            vec![name, image, state]
        })
        .collect();
    table(&mut services, &["Service / container", "Image", "State"], &[1.0, 1.4, 0.75], rows);
    let mut source = panel("Deployment Source");
    match &v.source {
        _ if !v.source_error.is_empty() => source.note = format!("Source unavailable: {}", v.source_error).into(),
        None => source.note = "Loading…".into(),
        Some(src) => match (&src.owner, &src.git) {
            (Some(o), _) => {
                let mut f = vec![
                    fact(if o.kind == "sync" { "Resource sync" } else { "Git repository" }, &o.name, false),
                    fact("Repository", &o.repository, false),
                    fact("Branch", &o.branch, false),
                    fact("Path", if o.path.is_empty() { "repository root" } else { &o.path }, true),
                ];
                if !o.applied_commit.is_empty() {
                    f.push(fact("Applied commit", &short(&o.applied_commit), true));
                }
                if !o.applied_at.is_empty() {
                    f.push(fact("Applied", &crate::infra::ago(&o.applied_at, crate::operations::now()), false));
                }
                source.facts = model(f);
                source.note = format!(
                    "{}\n\n{}",
                    if o.drift {
                        "The saved definition was changed in WeManageIt after the sync applied it. The next sync will replace it with Git."
                    } else {
                        "No configuration drift from the last sync"
                    },
                    if o.git_only {
                        "Git-only: manual saves are refused. Change the Compose file in Git, review it there, then the sync deploys the reviewed commit."
                    } else {
                        "Changes made here are overwritten by the next sync. Prefer a reviewed change in Git."
                    }
                )
                .into();
            }
            (None, Some(g)) => {
                let mut f = vec![
                    fact("Repository", &g.repository, false),
                    fact("Branch", &if g.pinned.is_empty() { g.branch.clone() } else { format!("Pinned to {}", short(&g.pinned)) }, false),
                    fact("Run directory", if g.run_directory.is_empty() { "repository root" } else { &g.run_directory }, true),
                    fact("Files", &src.files.join(", "), false),
                    if g.deployed.is_empty() { fact("Deployed commit", "Not deployed yet", false) } else { fact("Deployed commit", &short(&g.deployed), true) },
                ];
                if !g.latest.is_empty() && g.latest != g.deployed {
                    f.push(fact("Latest fetched", &short(&g.latest), true));
                }
                source.facts = model(f);
                source.note = "Each deploy fetches the commit with its files and runs Compose in a project directory on the Server. Change the repository and file paths under Configuration.".into();
            }
            (None, None) => {
                source.facts = model(vec![
                    fact("Source", if src.mode == "host" { "Compose files on the Server" } else { "Edited in WeManageIt" }, false),
                    fact("Files", &if src.mode == "host" { src.host_files.join(", ") } else { src.files.join(", ") }, false),
                    fact("Version", &format!("v{}", src.version), false),
                ]);
                source.note = "Edits are validated before saving and deploy only when you choose Deploy. Each save keeps a new version.".into();
            }
        },
    }
    let server = if v.server.is_empty() { "this Server" } else { v.server.as_str() };
    let mut context = panel("Operational Context");
    context.links = model(vec![
        DetailLink {
            label: "Backup Policies".into(),
            text: format!("Recovery points for {server}, where this Stack's volumes and databases are protected").into(),
        },
        DetailLink { label: "Vulnerabilities".into(), text: format!("Findings whose image or package matches {}, on its Server", st.name).into() },
        DetailLink { label: "Deployment History".into(), text: "Validation and deploy runs, with their output".into() },
    ]);
    s.set_detail_left(services);
    s.set_detail_right(source);
    let mut rest = vec![context];
    rest.extend(relationships(v.relations.as_ref()));
    s.set_detail_panels(model(rest));
    s.set_detail_on(true);
}

/// The records the web harness serves too (detail-demo.json,
/// docker-demo.json and infra-demo.json), with the harness's last hour.
fn demo_records(now: i64) -> serde_json::Value {
    let mut v: serde_json::Value = serde_json::from_str(include_str!("detail-demo.json")).unwrap_or_default();
    crate::infra::times(&mut v, now);
    v
}

pub fn demo_server(now: i64) -> ServerView {
    let v = demo_records(now);
    let docker: serde_json::Value = serde_json::from_str(include_str!("docker-demo.json")).unwrap_or_default();
    let env: Environment = serde_json::from_value(v["environment"].clone()).unwrap_or_default();
    let points = (0..60)
        .map(|i| {
            let f = i as f64;
            MetricPoint {
                at: crate::infra::iso(now - (59 - i) * 60),
                cpu: 40.0 + 30.0 * (f / 6.0).sin() + (i % 7) as f64,
                memory: 60.0 + 5.0 * (f / 11.0).sin(),
                disk: Some(57.0),
            }
        })
        .collect();
    ServerView {
        health: serde_json::from_value(v["health"].clone()).ok(),
        checked: now,
        host: serde_json::from_value(v["host"].clone()).ok(),
        monitored: crate::infra::demo(now).servers.into_iter().find(|m| m.environment_id == env.id),
        history: Some(MetricHistory {
            range: "1h".into(),
            bucket_seconds: 60,
            series: vec![wmi_desktop_core::models::MetricSeries { environment_id: env.id.clone(), points }],
        }),
        containers: serde_json::from_value(docker["containers"][&env.id].clone()).ok(),
        stacks: serde_json::from_value(v["stacks"].clone()).unwrap_or_default(),
        gate: Some(ChangeDecision { outcome: "allow".into(), ..Default::default() }),
        relations: Some(Relationships { asset: format!("server:{}", env.id), ..Default::default() }),
        env,
        ..Default::default()
    }
}

pub fn demo_stack(now: i64) -> StackView {
    let v = demo_records(now);
    let stack: Stack = serde_json::from_value(v["stacks"][0].clone()).unwrap_or_default();
    StackView {
        services: serde_json::from_value(v["services"][&stack.id].clone()).ok(),
        source: serde_json::from_value(v["sources"][&stack.id].clone()).ok(),
        server: v["environment"]["name"].as_str().unwrap_or_default().to_string(),
        gate: Some(ChangeDecision { outcome: "allow".into(), ..Default::default() }),
        relations: Some(Relationships { asset: format!("stack:{}", stack.id), ..Default::default() }),
        stack,
        ..Default::default()
    }
}

/// Clears what these pages set.
pub fn clear(s: &AppState) {
    s.set_detail_on(false);
    s.set_detail_left(DetailPanel::default());
    s.set_detail_right(DetailPanel::default());
    s.set_detail_panels(ModelRc::default());
    s.set_detail_after(ModelRc::default());
    s.set_list_crumbs(ModelRc::default());
    s.set_list_meta(ModelRc::default());
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_as_the_web() {
        assert_eq!(bytes(23_622_320_128), "22 GiB");
        assert_eq!(bytes(34_359_738_368), "32 GiB");
        assert_eq!(bytes(6_817_428_165_427), "6.2 TiB");
        assert_eq!(bytes(11_984_516_513_382), "11 TiB");
        assert_eq!(clock(17 * 3600 + 20 * 60, 0), "05:20 PM");
        assert_eq!(clock(0, 0), "12:00 AM");
        let env = Environment { id: "e1".into(), kind: "docker".into(), endpoint: "unix:///var/run/docker.sock".into(), ..Default::default() };
        assert_eq!(server_tabs(&env).len(), 10);
        // View Containers opens the Containers tab.
        assert_eq!(server_tabs(&env)[server_tab_at(&env, "containers") as usize].0, "containers");
        assert_eq!(server_tab_at(&env, "nothing"), 0);
        let c = |name: &str, project: &str, state: &str| ContainerItem {
            names: vec![format!("/{name}")],
            state: state.into(),
            labels: [("com.docker.compose.project".to_string(), project.to_string())].into_iter().filter(|(_, v)| !v.is_empty()).collect(),
            ..Default::default()
        };
        let list = [c("jellyfin", "media", "running"), c("sonarr", "media", "running"), c("backup-job", "", "exited")];
        let stacks = [
            Stack { name: "media".into(), environment_id: "e1".into(), ..Default::default() },
            Stack { name: "downloads".into(), environment_id: "e1".into(), ..Default::default() },
        ];
        let w = workloads(&list, &stacks, "e1");
        assert_eq!(w.iter().map(|g| g.name.as_str()).collect::<Vec<_>>(), ["backup-job", "downloads", "media"]);
        assert_eq!(w[2].containers.len(), 2);
        assert!(w[1].stack.is_some() && w[1].containers.is_empty());
    }
}
