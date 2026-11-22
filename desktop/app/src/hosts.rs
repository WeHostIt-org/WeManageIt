//! Hosts as the web's page (modules/hosts/Hosts.tsx): what an engine runs
//! on (the host's facts, a restart notice, Plugins and Engine), Package
//! Updates with reviewed plans and their maintenance windows, Teleport
//! Access, and Host Management with its PCI Devices and Physical Disks.
//! The Files tab is the web's file manager, kept in the in-app web view.
//! The Hosts page and a Server's Host tab both draw it, with
//! ui/components/hosts.slint.

use std::sync::Mutex;

use serde::Deserialize;
use serde_json::{json, Value};
use slint::{ModelRc, SharedString, VecModel};
use wemanageit::Client;

use crate::forms::{Field, Form, Kind};
use crate::infra::bytes;
use crate::{AppState, DetailCell, DetailFact, DetailPanel, DetailRow, HostPkg, HostPlugin, HostRun, HostSession, HostTag};

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Managed {
    pub name: String,
    pub enabled: bool,
    pub types: Vec<String>,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default)]
pub struct Plugins {
    pub volume: Vec<String>,
    pub network: Vec<String>,
    pub log: Vec<String>,
    pub authorization: Vec<String>,
    pub managed: Vec<Managed>,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default)]
pub struct Management {
    pub enabled: bool,
    pub available: bool,
    pub reason: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Status {
    pub uptime_seconds: i64,
    pub boot_time: String,
    pub reboot_required: bool,
    pub reboot_reasons: Vec<String>,
    pub reboot_packages: Vec<String>,
}

/// `GET /api/environments/{id}/host`.
#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Host {
    pub hostname: String,
    pub operating_system: String,
    pub kernel: String,
    pub architecture: String,
    pub cpus: i64,
    pub memory: i64,
    pub engine: String,
    pub engine_version: String,
    pub api_version: String,
    pub storage_driver: String,
    pub driver_status: Vec<(String, String)>,
    pub logging_driver: String,
    pub cgroup_driver: String,
    pub cgroup_version: String,
    pub root_dir: String,
    pub default_runtime: String,
    pub runtimes: Vec<String>,
    pub security_options: Vec<String>,
    pub containers: i64,
    pub images: i64,
    pub plugins: Plugins,
    pub management: Management,
    pub status: Option<Status>,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Device {
    pub address: String,
    pub class: String,
    pub class_name: String,
    pub vendor_id: String,
    pub device_id: String,
    pub vendor_name: String,
    pub device_name: String,
    pub driver: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Part {
    pub name: String,
    pub size_bytes: i64,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Disk {
    pub name: String,
    pub path: String,
    pub size_bytes: i64,
    pub model: String,
    pub vendor: String,
    pub serial: String,
    pub transport: String,
    pub rotational: bool,
    pub removable: bool,
    pub partitions: Vec<Part>,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default)]
pub struct Pkg {
    pub name: String,
    pub current: String,
    pub available: String,
    pub repository: String,
    pub security: bool,
}

/// `GET /api/environments/{id}/host/updates`.
#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Check {
    pub distribution: String,
    pub manager: String,
    pub updates: Vec<Pkg>,
    pub security: i64,
    pub reboot_required: bool,
    pub metadata_at: Option<String>,
    pub checked_at: String,
    pub command: String,
    pub evidence: String,
    pub error: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct RunEvidence {
    pub gate: String,
    pub upgraded: Option<Vec<String>>,
    pub remaining: Option<Vec<String>>,
    pub rebooted: bool,
    pub boot_after: Option<String>,
    pub procedure_state: String,
    pub verified: bool,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Run {
    pub id: String,
    pub status: String,
    pub job_id: String,
    pub requested_by: String,
    #[serde(rename = "override")]
    pub override_reason: String,
    pub scheduled_for: Option<String>,
    pub message: String,
    pub created_at: String,
    pub evidence: RunEvidence,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Plan {
    pub id: String,
    pub packages: Vec<Pkg>,
    pub reboot: String,
    pub commands: Vec<String>,
    pub digest: String,
    pub created_by: String,
    pub created_at: String,
    pub stale: bool,
    pub runs: Vec<Run>,
}

#[derive(Debug, Clone, Default, Deserialize, serde::Serialize)]
#[serde(default)]
pub struct Window {
    pub name: String,
    pub days: Vec<i64>,
    pub start: String,
    pub end: String,
    pub timezone: String,
}

/// `GET /api/host-updates/settings`.
#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Windows {
    pub windows: Vec<Window>,
    pub require_window: bool,
    pub reboot_minutes: i64,
    pub version: i64,
    pub open: bool,
    pub next_window: Option<String>,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default)]
pub struct Procedure {
    pub id: String,
    pub name: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Node {
    pub hostname: String,
    pub connection_name: String,
    pub cluster: String,
    pub version: String,
    pub web_url: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Session {
    pub user: String,
    pub impersonator: String,
    pub login: String,
    pub started_at: String,
    pub ended_at: Option<String>,
    pub recording_url: String,
}

/// `GET /api/servers/{id}/teleport`.
#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default)]
pub struct Teleport {
    pub nodes: Vec<Node>,
    pub sessions: Vec<Session>,
    pub terminals: Vec<Value>,
}

/// What the page shows, and what was chosen on it.
#[derive(Debug, Clone, Default)]
pub struct View {
    /// (id, name) of each engine; the picker shows on the Hosts page only.
    pub envs: Vec<(String, String)>,
    pub env: String,
    pub host: Option<Host>,
    pub error: String,
    pub devices: Option<Vec<Device>>,
    pub disks: Option<Vec<Disk>>,
    pub host_error: String,
    pub check: Option<Check>,
    pub check_error: String,
    pub plans: Vec<Plan>,
    pub windows: Option<Windows>,
    pub procedures: Vec<Procedure>,
    pub teleport: Option<Teleport>,
    /// 0 Files, 1 PCI Devices, 2 Physical Disks.
    pub tab: usize,
    pub chosen: Vec<String>,
    pub reboot: usize,
    pub procedure: usize,
    pub notice: String,
    pub busy: bool,
}

static VIEW: Mutex<Option<View>> = Mutex::new(None);

pub fn view() -> View {
    VIEW.lock().ok().and_then(|v| v.clone()).unwrap_or_default()
}

/// Keeps a fresh read; what was chosen stays while it is the same engine.
pub fn keep(mut v: View) {
    if let Ok(mut slot) = VIEW.lock() {
        if let Some(old) = slot.as_ref().filter(|o| o.env == v.env) {
            v.tab = old.tab;
            v.chosen = old.chosen.clone();
            v.reboot = old.reboot;
            v.procedure = old.procedure;
            v.notice = old.notice.clone();
        }
        *slot = Some(v);
    }
}

/// Changes what was chosen on the page.
pub fn change(f: impl FnOnce(&mut View)) {
    if let Ok(mut slot) = VIEW.lock() {
        let mut v = slot.take().unwrap_or_default();
        f(&mut v);
        *slot = Some(v);
    }
}

/// The engine shown: the one chosen before, else the first.
pub fn chosen_env(envs: &[(String, String)]) -> String {
    let old = view().env;
    if envs.iter().any(|e| e.0 == old) {
        old
    } else {
        envs.first().map(|e| e.0.clone()).unwrap_or_default()
    }
}

/// Reads an engine's host as the web does; the administrators' parts
/// (packages, Teleport, devices and disks) are read when allowed.
pub async fn fetch(client: &Client, envs: Vec<(String, String)>, env: String) -> View {
    let enc = crate::search::encode(&env);
    let base = format!("/api/environments/{enc}/host");
    let tab = if view().env == env { view().tab } else { 0 };
    let mut v = View { envs, env: env.clone(), tab, ..Default::default() };
    if env.is_empty() {
        return v;
    }
    match client.call_as::<Host>("GET", &base, &[], None).await {
        Ok(h) => v.host = Some(h),
        Err(e) => v.error = crate::pages::explain(&e),
    }
    v.teleport = client.call_as::<Teleport>("GET", &format!("/api/servers/{enc}/teleport"), &[], None).await.ok();
    if v.host.as_ref().map(|h| h.management.enabled).unwrap_or(false) {
        let (updates_path, plans_path) = (format!("{base}/updates"), format!("{base}/update-plans"));
        let (check, plans, windows, procedures) = tokio::join!(
            client.call_as::<Check>("GET", &updates_path, &[], None),
            client.call_as::<Vec<Plan>>("GET", &plans_path, &[], None),
            client.call_as::<Windows>("GET", "/api/host-updates/settings", &[], None),
            client.call_as::<Vec<Procedure>>("GET", "/api/procedures", &[], None),
        );
        v.check = check.ok();
        v.plans = plans.unwrap_or_default();
        v.windows = windows.ok();
        v.procedures = procedures.unwrap_or_default();
        match tab {
            1 => match client.call_as::<Vec<Device>>("GET", &format!("{base}/devices"), &[], None).await {
                Ok(d) => v.devices = Some(d),
                Err(e) => v.host_error = crate::pages::explain(&e),
            },
            2 => match client.call_as::<Vec<Disk>>("GET", &format!("{base}/disks"), &[], None).await {
                Ok(d) => v.disks = Some(d),
                Err(e) => v.host_error = crate::pages::explain(&e),
            },
            _ => {}
        }
    }
    v
}

/// How long a host has been up, to the minute, as the web's uptime().
pub fn uptime(seconds: i64) -> String {
    let (d, h, m) = (seconds / 86_400, seconds % 86_400 / 3600, seconds % 3600 / 60);
    let mut out = vec![];
    if d > 0 {
        out.push(format!("{d}d"));
    }
    if d > 0 || h > 0 {
        out.push(format!("{h}h"));
    }
    out.push(format!("{m}m"));
    out.join(" ")
}

/// A time as the browser's toLocaleString (`11/20/2026, 8:58:00 PM`).
pub fn when(t: &str, offset: i64) -> String {
    let (d, h) = crate::imageupdates::local(t, offset);
    format!("{d}, {h}")
}

pub fn facts(h: &Host, offset: i64) -> Vec<DetailFact> {
    let fact = |l: &str, v: String| DetailFact {
        label: l.to_uppercase().into(),
        value: if v.is_empty() { "—".into() } else { v.into() },
        mono: l == "Root directory",
    };
    let cgroup = [h.cgroup_driver.clone(), if h.cgroup_version.is_empty() { String::new() } else { format!("v{}", h.cgroup_version) }]
        .into_iter()
        .filter(|x| !x.is_empty())
        .collect::<Vec<_>>()
        .join(" · ");
    let mut f = vec![
        fact("Hostname", h.hostname.clone()),
        fact("Operating system", h.operating_system.clone()),
        fact("Kernel", h.kernel.clone()),
        fact("Architecture", h.architecture.clone()),
        fact("CPUs", h.cpus.to_string()),
        fact("Memory", bytes(h.memory)),
        fact("Engine", format!("{} {}", h.engine, h.engine_version)),
        fact("API version", h.api_version.clone()),
        fact("Storage driver", h.storage_driver.clone()),
        fact("Logging driver", h.logging_driver.clone()),
        fact("Cgroup", cgroup),
        fact("Root directory", h.root_dir.clone()),
    ];
    if let Some(s) = &h.status {
        f.push(fact("Up for", format!("{} · since {}", uptime(s.uptime_seconds), when(&s.boot_time, offset))));
        f.push(fact("Restart", if s.reboot_required { "Needed" } else { "Not needed" }.into()));
    }
    f
}

/// The facts four to a row, as the web's grid; the last row is filled
/// with blanks so its columns line up.
pub fn fact_rows(mut f: Vec<DetailFact>) -> Vec<HostTag> {
    while f.len() % 4 != 0 {
        f.push(DetailFact::default());
    }
    f.chunks(4)
        .map(|c| HostTag {
            extra: if c.iter().any(|x| x.value.chars().count() > 28) { "tall".into() } else { SharedString::new() },
            lines: model(c.to_vec()),
            ..Default::default()
        })
        .collect()
}

fn strs(v: &[String]) -> ModelRc<SharedString> {
    ModelRc::new(VecModel::from(v.iter().map(|s| SharedString::from(s.as_str())).collect::<Vec<_>>()))
}

/// How many chips fit on a line of the panel's value column (about 360
/// pixels: 6 a letter and 20 a chip's frame and gap).
pub fn first_line(chips: &[String]) -> usize {
    let mut used = 0;
    for (i, c) in chips.iter().enumerate() {
        used += c.chars().count() * 6 + 20;
        if used > 360 && i > 0 {
            return i;
        }
    }
    chips.len()
}

fn tag(label: &str, chips: &[String]) -> HostTag {
    let n = first_line(chips);
    HostTag {
        label: label.to_uppercase().into(),
        chips: strs(&chips[..n]),
        more: strs(&chips[n..]),
        none: if chips.is_empty() { "None reported".into() } else { SharedString::new() },
        ..Default::default()
    }
}

/// The Plugins panel's lines.
pub fn plugins(h: &Host) -> Vec<HostTag> {
    let p = &h.plugins;
    let mut installed = HostTag { label: "INSTALLED".into(), ..Default::default() };
    if p.managed.is_empty() {
        installed.none = "No managed plugins".into();
    }
    installed.plugins = ModelRc::new(VecModel::from(
        p.managed.iter().map(|m| HostPlugin { name: m.name.as_str().into(), on: m.enabled, types: m.types.join(", ").into() }).collect::<Vec<_>>(),
    ));
    vec![tag("Volume", &p.volume), tag("Network", &p.network), tag("Logging", &p.log), tag("Authorization", &p.authorization), installed]
}

/// The Engine panel's lines.
pub fn engine(h: &Host) -> Vec<HostTag> {
    let mut runtimes = tag("Runtimes", &h.runtimes);
    if !h.default_runtime.is_empty() {
        runtimes.extra = format!("Default: {}", h.default_runtime).into();
    }
    let mut storage = HostTag { label: "STORAGE".into(), ..Default::default() };
    if h.driver_status.is_empty() {
        storage.none = "No driver status".into();
    }
    storage.lines = ModelRc::new(VecModel::from(
        h.driver_status.iter().map(|(k, v)| DetailFact { label: format!("{k}:").into(), value: v.as_str().into(), mono: true }).collect::<Vec<_>>(),
    ));
    let security: Vec<String> = h.security_options.iter().map(|s| s.strip_prefix("name=").unwrap_or(s).to_string()).collect();
    let inventory = HostTag { label: "INVENTORY".into(), text: format!("{} containers · {} images", h.containers, h.images).into(), ..Default::default() };
    vec![runtimes, storage, tag("Security", &security), inventory]
}

fn cell(text: &str, sub: &str, mono: bool) -> DetailCell {
    DetailCell { text: text.into(), sub: sub.into(), mono, tone: -1, ..Default::default() }
}

/// The PCI Devices table, as the web's.
pub fn devices_table(list: &[Device]) -> DetailPanel {
    let rows: Vec<DetailRow> = list
        .iter()
        .map(|d| {
            let name = if d.device_name.is_empty() { format!("Device {}", d.device_id) } else { d.device_name.clone() };
            let vendor = if d.vendor_name.is_empty() { format!("Vendor {}", d.vendor_id) } else { d.vendor_name.clone() };
            let cells = vec![
                cell(&d.address, "", true),
                cell(if d.class_name.is_empty() { &d.class } else { &d.class_name }, "", false),
                cell(&name, &format!("{vendor} [{}:{}]", d.vendor_id, d.device_id), false),
                cell(if d.driver.is_empty() { "—" } else { &d.driver }, "", true),
            ];
            DetailRow { cells: ModelRc::new(VecModel::from(cells)) }
        })
        .collect();
    table(&["ADDRESS", "CLASS", "DEVICE", "DRIVER"], &[18.0, 22.0, 45.0, 15.0], rows, "No PCI devices reported.")
}

/// The Physical Disks table, as the web's.
pub fn disks_table(list: &[Disk]) -> DetailPanel {
    let rows: Vec<DetailRow> = list
        .iter()
        .map(|d| {
            let model = [d.vendor.as_str(), d.model.as_str()].into_iter().filter(|x| !x.is_empty()).collect::<Vec<_>>().join(" ");
            let mut sub = if model.is_empty() { "Unknown model".to_string() } else { model };
            if !d.serial.is_empty() {
                sub = format!("{sub} · {}", d.serial);
            }
            let mut kind = if d.rotational { "HDD".to_string() } else { "SSD".to_string() };
            if !d.transport.is_empty() {
                kind = format!("{kind} · {}", d.transport.to_uppercase());
            }
            if d.removable {
                kind.push_str(" · removable");
            }
            let parts = if d.partitions.is_empty() {
                "—".to_string()
            } else {
                d.partitions.iter().map(|p| format!("{} ({})", p.name, bytes(p.size_bytes))).collect::<Vec<_>>().join(", ")
            };
            let cells = vec![cell(&d.path, &sub, false), cell(&bytes(d.size_bytes), "", false), cell(&kind, "", false), cell(&parts, "", false)];
            DetailRow { cells: ModelRc::new(VecModel::from(cells)) }
        })
        .collect();
    table(&["DISK", "SIZE", "TYPE", "PARTITIONS"], &[34.0, 14.0, 20.0, 32.0], rows, "No physical disks reported.")
}

fn table(cols: &[&str], widths: &[f32], rows: Vec<DetailRow>, empty: &str) -> DetailPanel {
    DetailPanel {
        columns: ModelRc::new(VecModel::from(cols.iter().map(|c| SharedString::from(*c)).collect::<Vec<_>>())),
        widths: ModelRc::new(VecModel::from(widths.to_vec())),
        empty: if rows.is_empty() { empty.into() } else { SharedString::new() },
        rows: ModelRc::new(VecModel::from(rows)),
        ..Default::default()
    }
}

fn refresh_command(manager: &str) -> &'static str {
    match manager {
        "apt" => "apt update",
        "dnf" => "dnf makecache",
        "apk" => "apk update",
        "zypper" => "zypper refresh",
        _ => "",
    }
}

fn run_tone(status: &str) -> i32 {
    // Tag tones: 1 good, 2 warning, 3 bad, 0 neutral.
    match status {
        "succeeded" => 1,
        "failed" => 3,
        "running" => 2,
        _ => 0,
    }
}

/// A run's line, as the web's update-events list.
pub fn run_line(p: &Plan, r: &Run, offset: i64) -> String {
    let e = &r.evidence;
    let upgraded = e.upgraded.clone().unwrap_or_default();
    let mut t = if upgraded.is_empty() { p.packages.iter().map(|u| u.name.clone()).collect::<Vec<_>>().join(", ") } else { upgraded.join(", ") };
    if e.rebooted {
        t.push_str(&format!(" · restarted (up since {})", when(e.boot_after.as_deref().unwrap_or_default(), offset)));
    }
    if !e.procedure_state.is_empty() {
        t.push_str(&format!(" · Procedure {}", e.procedure_state));
    }
    if e.verified {
        t.push_str(" · verified");
    }
    let remaining = e.remaining.clone().unwrap_or_default();
    if !remaining.is_empty() {
        t.push_str(&format!(" · still pending: {}", remaining.join(", ")));
    }
    if !e.gate.is_empty() {
        t.push_str(&format!(" · backup gate {}", e.gate));
    }
    if !r.override_reason.is_empty() {
        t.push_str(&format!(" · outside the windows: {}", r.override_reason));
    }
    if r.status == "scheduled" {
        if let Some(at) = &r.scheduled_for {
            t.push_str(&format!(" · starts {}", when(at, offset)));
        }
    }
    if r.status == "failed" {
        t.push_str(&format!(" · {}", r.message));
    }
    t.push_str(&format!(" · {}", r.requested_by));
    t
}

/// Every run of every plan, newest plan first, as the web lists them.
pub fn runs(v: &View) -> Vec<(&Plan, &Run)> {
    v.plans.iter().flat_map(|p| p.runs.iter().map(move |r| (p, r))).collect()
}

fn active(v: &View) -> bool {
    v.plans.iter().any(|p| p.runs.iter().any(|r| matches!(r.status.as_str(), "scheduled" | "queued" | "running")))
}

pub const RESTARTS: [(&str, &str); 3] = [("if-required", "When the Server asks for one"), ("always", "Always"), ("never", "Never")];

fn model<T: Clone + 'static>(v: Vec<T>) -> ModelRc<T> {
    ModelRc::new(VecModel::from(v))
}

/// An error as shown on the page: a refusal because an agent option is
/// off on the chosen Server becomes the web's explanation, with the key
/// of its Change Agent Options.
fn refusal(v: &View, error: &str) -> (String, String) {
    crate::agentopts::shown(error, &v.env, &server_name(v))
}

/// The chosen Server's name.
pub fn server_name(v: &View) -> String {
    v.envs.iter().find(|e| e.0 == v.env).map(|e| e.1.clone()).unwrap_or_default()
}

/// Draws the page. `picker` shows the engine choice (the Hosts page).
pub fn draw(s: &AppState, v: &View, admin: bool, picker: bool, offset: i64) {
    s.set_hosts_on(true);
    s.set_host_picker(picker);
    s.set_host_envs(strs(&v.envs.iter().map(|e| e.1.clone()).collect::<Vec<_>>()));
    s.set_host_env(v.envs.iter().position(|e| e.0 == v.env).map(|i| i as i32).unwrap_or(-1));
    s.set_host_none(v.envs.is_empty());
    let (e, k) = refusal(v, &v.error);
    s.set_host_error(e.into());
    s.set_host_error_key(k.into());
    s.set_host_admin(admin);
    s.set_host_busy(v.busy);
    s.set_host_notice(v.notice.as_str().into());
    let Some(h) = &v.host else {
        s.set_host_loaded(false);
        return;
    };
    s.set_host_loaded(true);
    s.set_host_fact_rows(model(fact_rows(facts(h, offset))));
    s.set_host_restart(match &h.status {
        Some(st) if st.reboot_required => {
            let mut t = format!("This Server needs a restart: {}.", st.reboot_reasons.join("; "));
            if !st.reboot_packages.is_empty() {
                t.push_str(&format!(" Waiting on: {}.", st.reboot_packages.join(", ")));
            }
            t.into()
        }
        _ => SharedString::new(),
    });
    s.set_host_plugins(model(plugins(h)));
    s.set_host_engine(model(engine(h)));
    let m = &h.management;
    s.set_host_mgmt_on(m.enabled);
    s.set_host_mgmt_available(m.available);
    s.set_host_mgmt_text(
        if m.available {
            "Browse and download this Server's files, and see its PCI devices and physical disks. Off by default; the agent must also run with -host-root. Changing files also needs Allow File Changes on the Files tab. Downloads and changes are recorded in Activity.".to_string()
        } else {
            format!("{}.", m.reason)
        }
        .into(),
    );
    s.set_host_tab(v.tab as i32);
    let (e, k) = refusal(v, &v.host_error);
    s.set_host_tab_error(e.into());
    s.set_host_tab_error_key(k.into());
    let t = match v.tab {
        1 => v.devices.as_deref().map(devices_table),
        2 => v.disks.as_deref().map(disks_table),
        _ => None,
    };
    s.set_host_table_on(t.is_some());
    s.set_host_table(t.unwrap_or_default());
    // Package Updates: administrators, with Host Management on.
    let pkg = admin && m.enabled;
    s.set_host_pkg_on(pkg);
    draw_packages(s, v, offset);
    // Teleport Access: shown once a Teleport node matches the Server.
    let tp = v.teleport.as_ref().filter(|t| admin && !t.nodes.is_empty());
    s.set_host_tp_on(tp.is_some());
    if let Some(t) = tp {
        s.set_host_tp_nodes(model(
            t.nodes
                .iter()
                .map(|n| {
                    let mut meta = format!("{} · {}", n.connection_name, n.cluster);
                    if !n.version.is_empty() {
                        meta.push_str(&format!(" · Teleport {}", n.version));
                    }
                    DetailFact { label: n.hostname.as_str().into(), value: meta.into(), mono: false }
                })
                .collect(),
        ));
        s.set_host_tp_terminals(!t.terminals.is_empty());
        s.set_host_tp_sessions(model(
            t.sessions
                .iter()
                .map(|x| HostSession {
                    user: x.user.as_str().into(),
                    via: if x.impersonator.is_empty() { SharedString::new() } else { format!("via {}", x.impersonator).into() },
                    login: x.login.as_str().into(),
                    started: crate::infra::ago(&x.started_at, crate::operations::now()).into(),
                    ended: x.ended_at.as_deref().map(|t| crate::infra::ago(t, crate::operations::now())).unwrap_or_else(|| "Running".into()).into(),
                })
                .collect(),
        ));
    }
}

fn draw_packages(s: &AppState, v: &View, offset: i64) {
    let (e, k) = refusal(v, &v.check_error);
    s.set_host_pkg_error(e.into());
    s.set_host_pkg_error_key(k.into());
    let Some(c) = &v.check else {
        s.set_host_pkg_checked(false);
        return;
    };
    s.set_host_pkg_checked(true);
    s.set_host_pkg_system(if c.distribution.is_empty() { "Unknown system".into() } else { c.distribution.as_str().into() });
    let mut line = String::new();
    if !c.manager.is_empty() {
        line.push_str(&format!(" · {}", c.manager));
    }
    line.push_str(&format!(" · checked {}", when(&c.checked_at, offset)));
    s.set_host_pkg_line(line.into());
    let (e, k) = refusal(v, &c.error);
    s.set_host_pkg_failed(e.into());
    s.set_host_pkg_failed_key(k.into());
    let mut summary = if c.updates.is_empty() {
        "Up to date.".to_string()
    } else if c.security > 0 {
        format!("{} updates pending, {} for security.", c.updates.len(), c.security)
    } else {
        format!("{} updates pending.", c.updates.len())
    };
    if c.reboot_required {
        summary.push_str(" A restart is needed.");
    }
    s.set_host_pkg_summary(summary.into());
    let (age, warn) = match &c.metadata_at {
        Some(at) => {
            let days = (crate::operations::now() - crate::operations::secs(at).unwrap_or(crate::operations::now())) as f64 / 86_400.0;
            let mut t = format!("Package lists refreshed {}", when(at, offset));
            if days > 7.0 {
                let how = refresh_command(&c.manager);
                let how = if how.is_empty() { "with its package manager".to_string() } else { format!("({how})") };
                t.push_str(&format!(" — {} days ago. Refresh them on the Server {how} for current results.", days.floor()));
            }
            (t, days > 7.0)
        }
        None => (String::new(), false),
    };
    s.set_host_pkg_age(age.into());
    s.set_host_pkg_age_warn(warn);
    s.set_host_pkgs(model(
        c.updates
            .iter()
            .take(500)
            .map(|u| HostPkg {
                name: u.name.as_str().into(),
                security: u.security,
                version: if u.current.is_empty() { u.available.clone() } else { format!("{} → {}", u.current, u.available) }.into(),
                from: u.repository.as_str().into(),
                chosen: v.chosen.contains(&u.name),
            })
            .collect(),
    ));
    s.set_host_pkg_chosen(
        if v.chosen.is_empty() { format!("All {} pending packages.", c.updates.len()) } else { format!("{} selected.", v.chosen.len()) }.into(),
    );
    s.set_host_restarts(strs(&RESTARTS.iter().map(|r| r.1.to_string()).collect::<Vec<_>>()));
    s.set_host_restart_index(v.reboot as i32);
    let mut procs = vec!["None".to_string()];
    procs.extend(v.procedures.iter().map(|p| p.name.clone()));
    s.set_host_procedures(strs(&procs));
    s.set_host_procedure_index(v.procedure as i32);
    s.set_host_evidence(format!("$ {}\n{}", c.command, c.evidence).into());
    // The latest plan, with Run Now while nothing is under way.
    let latest = v.plans.first().filter(|_| c.error.is_empty());
    s.set_host_plan_on(latest.is_some());
    if let Some(p) = latest {
        s.set_host_plan_by(format!(" by {} · {} · {} package(s) · restart {}", p.created_by, when(&p.created_at, offset), p.packages.len(), p.reboot).into());
        s.set_host_plan_stale(p.stale);
        s.set_host_plan_commands(p.commands.iter().map(|c| format!("$ {c}")).collect::<Vec<_>>().join("\n").into());
        let w = v.windows.clone().unwrap_or_default();
        s.set_host_plan_runnable(!p.stale && !active(v));
        s.set_host_plan_reason(w.require_window && !w.open);
        s.set_host_plan_window(match (&v.windows, &w.next_window) {
            (Some(_), Some(at)) if !w.open => format!("Run in the Next Window ({})", when(at, offset)).into(),
            _ => SharedString::new(),
        });
    }
    s.set_host_runs(model(
        runs(v)
            .into_iter()
            .map(|(p, r)| HostRun {
                status: r.status.as_str().into(),
                tone: run_tone(&r.status),
                text: run_line(p, r, offset).into(),
                at: when(&r.created_at, offset).into(),
                job: !r.job_id.is_empty(),
                cancel: r.status == "scheduled",
            })
            .collect(),
    ));
    s.set_host_windows_on(v.windows.is_some() && c.error.is_empty());
    if let Some(w) = &v.windows {
        s.set_host_windows_line(
            format!(
                "Maintenance Windows · {}",
                if w.open {
                    "open now".to_string()
                } else {
                    w.next_window.as_deref().map(|t| format!("next {}", when(t, offset))).unwrap_or_else(|| "none".into())
                }
            )
            .into(),
        );
    }
}

pub fn clear(s: &AppState) {
    s.set_hosts_on(false);
}

/// The confirmation the web asks before turning Host Management on.
pub fn enable_form(env: &str) -> Form {
    let mut f = Form::new("host-enable", "Enable Host Management?", "PUT", format!("/api/environments/{}/host/settings", crate::search::encode(env)), vec![]);
    f.intro = "Administrators will be able to browse and download files from this Server's filesystem, and see its PCI devices and disks. Host files can contain credentials. Browsing and downloads are read-only unless Allow File Changes is turned on in the Files tab; downloads and changes are recorded in Activity."
        .into();
    f.submit = "Enable Host Management".into();
    f.base = json!({ "enabled": true });
    f.done = "Host Management enabled.".into();
    f
}

const DAYS: [&str; 7] = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

/// A time as the web's time box holds it (02:00).
fn hhmm(t: &str) -> bool {
    let Some((h, m)) = t.trim().split_once(':') else { return false };
    h.len() == 2 && m.len() == 2 && h.parse::<u8>().is_ok_and(|h| h < 24) && m.parse::<u8>().is_ok_and(|m| m < 60)
}

/// Fields a window takes in the editor: name and timezone, starts and
/// ends, then its days with Remove.
const PER_WINDOW: usize = 5;

/// One window's fields, framed as the web's fieldset.
fn window_fields(w: &Window) -> Vec<Field> {
    let mut name = Field::text("", "Window name").value(&w.name).half();
    name.frame = 1;
    let tz = Field::text("", "Window timezone").value(&w.timezone).half();
    let mut starts = Field::text("", "Starts").value(&w.start).half().valid(hhmm, "Enter a time such as 02:00.");
    starts.frame = 2;
    let ends = Field::text("", "Ends").value(&w.end).half().valid(hhmm, "Enter a time such as 04:00.");
    let mut days = Field::new("", "", Kind::Checks(DAYS.iter().map(|d| (d.to_string(), d.to_string())).collect()));
    days.picked = (0..7).map(|d| w.days.contains(&d)).collect();
    days.across = true;
    days.button = "Remove".into();
    days.frame = 3;
    vec![name, tz, starts, ends, days]
}

/// The windows the editor holds, in order.
fn windows_of(f: &Form) -> Vec<Window> {
    let n = f.fields.iter().position(|x| x.button == "Add Window").unwrap_or(0);
    f.fields[..n]
        .chunks(PER_WINDOW)
        .filter(|c| c.len() == PER_WINDOW)
        .map(|c| Window {
            name: c[0].value.trim().into(),
            timezone: c[1].value.trim().into(),
            start: c[2].value.trim().into(),
            end: c[3].value.trim().into(),
            days: c[4].picked.iter().enumerate().filter(|(_, on)| **on).map(|(d, _)| d as i64).collect(),
        })
        .collect()
}

/// Remove takes its window's fields out; Add Window adds the web's
/// default window (weekday nights, UTC) before the button.
fn windows_press(f: &mut Form, i: usize, _: usize) {
    if f.fields[i].button == "Add Window" {
        let w = Window { name: "Nightly".into(), days: vec![1, 2, 3, 4, 5], start: "02:00".into(), end: "04:00".into(), timezone: "UTC".into() };
        for (k, x) in window_fields(&w).into_iter().enumerate() {
            f.fields.insert(i + k, x);
        }
    } else if f.fields[i].button == "Remove" && i + 1 >= PER_WINDOW {
        f.fields.drain(i + 1 - PER_WINDOW..=i);
    }
}

/// Maintenance Windows, as the web's editor under the fold-out: a framed
/// group per window, Add Window, then when updates may run.
pub fn windows_form(w: &Windows) -> Form {
    let mut fields: Vec<Field> = w.windows.iter().flat_map(window_fields).collect();
    let mut add = Field::new("", "", Kind::Note);
    add.button = "Add Window".into();
    fields.push(add);
    let mut require = Field::new("requireWindow", "Run package updates only in these windows, unless given a reason", Kind::Check);
    require.on = w.require_window;
    fields.push(require);
    fields.push(
        Field::new("rebootMinutes", "Allow for a restart (minutes)", Kind::Number)
            .value(&w.reboot_minutes.to_string())
            .valid(|t| t.parse::<i64>().map(|n| (2..=120).contains(&n)).unwrap_or(false), "Enter 2 to 120 minutes."),
    );
    let mut f = Form::new("host-windows", "Maintenance Windows", "PUT", "/api/host-updates/settings", fields);
    f.submit = "Save Windows".into();
    f.done = "Maintenance windows saved.".into();
    f.base = json!({ "version": w.version });
    f.inline = true;
    f.stay = true;
    f.plain = true;
    f.press = windows_press;
    f.shape = |f, body: &mut Value| {
        body["windows"] = json!(windows_of(f));
        if let Some(n) = body["rebootMinutes"].as_str().and_then(|t| t.parse::<i64>().ok()) {
            body["rebootMinutes"] = json!(n);
        }
    };
    f
}

/// `--demo`: the records the web harness serves too (hosts-demo.json).
pub fn demo(env: &str, tab: usize, now: i64) -> View {
    let mut v: Value = serde_json::from_str(include_str!("hosts-demo.json")).unwrap_or_default();
    crate::infra::times(&mut v, now);
    if let Some(t) = v["settings"]["nextWindow"].as_str().and_then(|t| t.strip_prefix("ahead:")).and_then(|n| n.parse::<i64>().ok()) {
        v["settings"]["nextWindow"] = json!(crate::infra::iso(now + t));
    }
    let read = |k: &str| v[k].clone();
    let host: Option<Host> = serde_json::from_value(v["hosts"][env].clone()).ok();
    let enabled = host.as_ref().map(|h| h.management.enabled).unwrap_or(false);
    View {
        envs: vec![("e1".into(), "nas-01".into()), ("e2".into(), "media-02".into())],
        env: env.into(),
        host,
        devices: (tab == 1).then(|| serde_json::from_value(read("devices")).unwrap_or_default()),
        disks: (tab == 2).then(|| serde_json::from_value(read("disks")).unwrap_or_default()),
        check: enabled.then(|| serde_json::from_value(read("updates")).unwrap_or_default()),
        plans: if enabled { serde_json::from_value(read("plans")).unwrap_or_default() } else { vec![] },
        windows: enabled.then(|| serde_json::from_value(read("settings")).unwrap_or_default()),
        procedures: serde_json::from_value(read("procedures")).unwrap_or_default(),
        tab,
        ..Default::default()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use slint::Model;

    #[test]
    fn reads_as_the_web() {
        let v = demo("e1", 2, 1_800_000_000);
        let h = v.host.as_ref().unwrap();
        let f = facts(h, 0);
        assert_eq!(f.len(), 14);
        assert_eq!(f[5].value.as_str(), "32.0 GiB");
        assert_eq!(f[10].value.as_str(), "systemd · v2");
        assert!(f[11].mono);
        assert_eq!(f[12].value.as_str().split(" · ").next(), Some("12d 0h 2m"));
        assert_eq!(engine(h)[2].chips.row_count(), 3);
        let logging = &plugins(h)[2];
        assert_eq!((logging.chips.row_count(), logging.more.row_count()), (6, 1));
        assert_eq!(v.disks.as_ref().unwrap()[1].partitions.len(), 1);
        let d = disks_table(v.disks.as_ref().unwrap());
        assert_eq!(d.rows.row_count(), 3);
        assert_eq!(uptime(59), "0m");
        assert_eq!(uptime(3600), "1h 0m");
        assert_eq!(v.check.as_ref().unwrap().updates.len(), 4);
        let (p, r) = runs(&v)[0];
        assert_eq!(run_line(p, r, 0), "tzdata · kyle");
        assert!(v.windows.as_ref().unwrap().next_window.as_deref().unwrap().starts_with("2027"));
        let none = demo("e2", 0, 1_800_000_000);
        assert!(none.check.is_none());
    }

    #[test]
    fn windows_editor_adds_and_removes() {
        let w = Windows {
            windows: vec![Window {
                name: "Nightly".into(),
                days: vec![1, 2, 3, 4, 5],
                start: "02:00".into(),
                end: "04:00".into(),
                timezone: "Europe/London".into(),
            }],
            reboot_minutes: 10,
            ..Default::default()
        };
        let mut f = windows_form(&w);
        assert_eq!(windows_of(&f)[0].days, vec![1, 2, 3, 4, 5]);
        let add = f.fields.iter().position(|x| x.button == "Add Window").unwrap();
        windows_press(&mut f, add, 0);
        let ws = windows_of(&f);
        assert_eq!(ws.len(), 2);
        assert_eq!(ws[1].timezone, "UTC");
        windows_press(&mut f, PER_WINDOW - 1, 0);
        let ws = windows_of(&f);
        assert_eq!(ws.len(), 1);
        assert_eq!(ws[0].timezone, "UTC");
        assert!(hhmm("02:00") && !hhmm("25:00") && !hhmm("2:00"));
    }
}
