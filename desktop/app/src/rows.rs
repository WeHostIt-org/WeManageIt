//! Turns API models into table and terminal rows for the UI.

use slint::{Color, ModelRc, SharedString, VecModel};
use wmi_desktop_core::models::{
    Alert, AssetAttributes, AssetDetail, AssetSummary, ContainerItem, DeployRecord, Disk, DockerNetwork, DockerVolume, Environment, HostDetails, ImageUpdate,
    InboxItem, InfraItem, InfraServer, Job, LocalImage, Monitor, Stack, StackConfiguration, StackService, StackStatus, TerminalSession, TimelineEntry,
    UptimeBeat,
};
use wmi_desktop_terminal::Row;

use crate::{Stat, TableCell, TableColumn, TableRow, TermRow, TermRun};

pub(crate) fn cell(text: impl Into<SharedString>, sub: impl Into<SharedString>, tone: i32) -> TableCell {
    TableCell { text: text.into(), sub: sub.into(), tone }
}

pub(crate) fn columns(cols: &[(&str, f32)]) -> ModelRc<TableColumn> {
    ModelRc::new(VecModel::from(cols.iter().map(|(t, w)| TableColumn { title: (*t).into(), width: *w }).collect::<Vec<_>>()))
}

pub(crate) fn row(id: &str, cells: Vec<TableCell>) -> TableRow {
    TableRow { id: id.into(), cells: ModelRc::new(VecModel::from(cells)), button: Default::default() }
}

pub(crate) fn or_dash(s: &str) -> &str {
    if s.is_empty() {
        "—"
    } else {
        s
    }
}

/// `2026-11-15T10:04:31.5Z` as `2026-11-15 10:04`.
pub fn short_time(t: &str) -> String {
    if t.len() >= 16 && t.as_bytes()[10] == b'T' {
        format!("{} {}", &t[..10], &t[11..16])
    } else {
        or_dash(t).to_string()
    }
}

/// `stack.deploy` as `Stack Deploy`, for states and kinds the server sends
/// in lower case.
pub fn title_case(s: &str) -> String {
    s.split(['.', '_', '-', ' '])
        .filter(|w| !w.is_empty())
        .map(|w| {
            let mut c = w.chars();
            c.next().map(|f| f.to_uppercase().collect::<String>() + c.as_str()).unwrap_or_default()
        })
        .collect::<Vec<_>>()
        .join(" ")
}

pub fn server_columns() -> ModelRc<TableColumn> {
    columns(&[("Name", 320.0), ("Kind", 140.0), ("Connection", 160.0), ("Last Seen", 200.0), ("Tags", 240.0)])
}

pub fn container_columns() -> ModelRc<TableColumn> {
    columns(&[("Container", 300.0), ("State", 140.0), ("Image", 320.0), ("Stack", 160.0), ("Server", 180.0), ("Status", 180.0)])
}

/// A container's state as a Tag: good when running and healthy.
pub fn container_state(state: &str, status: &str) -> (String, i32) {
    let status = status.to_ascii_lowercase();
    match state {
        "running" if status.contains("unhealthy") => ("Unhealthy".into(), 2),
        "running" => ("Running".into(), 1),
        "restarting" => ("Restarting".into(), 2),
        "paused" => ("Paused".into(), 2),
        "dead" => ("Dead".into(), 3),
        "exited" => ("Exited".into(), 0),
        other => (title_case(or_dash(other)), 0),
    }
}

pub fn container_row(server: &str, c: &ContainerItem) -> TableRow {
    let (state, tone) = container_state(&c.state, &c.status);
    let short_id: String = c.id.chars().take(12).collect();
    row(
        &c.id,
        vec![
            cell(c.name(), short_id, 0),
            cell(state, "", tone),
            cell(or_dash(&c.image), "", 0),
            cell(or_dash(c.stack()), "", 0),
            cell(or_dash(server), "", 0),
            cell(or_dash(&c.status), "", 0),
        ],
    )
}

pub fn job_columns() -> ModelRc<TableColumn> {
    columns(&[("Execution", 340.0), ("State", 130.0), ("Resource", 260.0), ("Started By", 160.0), ("Started", 170.0), ("Finished", 170.0)])
}

pub fn job_state(state: &str) -> (String, i32) {
    let tone = match state {
        "succeeded" => 1,
        "pending" | "standby" => 2,
        "failed" => 3,
        "running" => 4,
        _ => 0,
    };
    (title_case(or_dash(state)), tone)
}

pub fn job_row(j: &Job) -> TableRow {
    let (state, tone) = job_state(&j.state);
    let label = if j.label.is_empty() { title_case(&j.kind) } else { j.label.clone() };
    row(
        &j.id,
        vec![
            cell(label, j.kind.as_str(), 0),
            cell(state, "", tone),
            cell(or_dash(&j.resource), "", 0),
            cell(or_dash(&j.actor), "", 0),
            cell(short_time(j.started_at.as_deref().unwrap_or(&j.created_at)), "", 0),
            cell(short_time(j.finished_at.as_deref().unwrap_or("")), "", 0),
        ],
    )
}

pub fn alert_columns() -> ModelRc<TableColumn> {
    columns(&[("Alert", 380.0), ("Level", 120.0), ("Resource", 240.0), ("Opened", 170.0), ("State", 170.0)])
}

pub fn level(level: &str) -> (String, i32) {
    let tone = match level {
        "critical" | "error" => 3,
        "warning" => 2,
        _ => 4,
    };
    (title_case(or_dash(level)), tone)
}

pub fn alert_row(a: &Alert) -> TableRow {
    let (lvl, tone) = level(&a.level);
    let resource = match (a.environment.as_str(), a.resource_name.as_str()) {
        ("", r) => r.to_string(),
        (e, "") => e.to_string(),
        (e, r) if e == r => e.to_string(),
        (e, r) => format!("{e} › {r}"),
    };
    let state = match &a.resolved_at {
        Some(t) => (format!("Resolved {}", short_time(t)), 0),
        None => ("Open".to_string(), 3),
    };
    let mut r = row(
        &a.id.to_string(),
        vec![
            cell(a.title.as_str(), a.message.as_str(), 0),
            cell(lvl, "", tone),
            cell(or_dash(&resource), "", 0),
            cell(short_time(&a.started_at), "", 0),
            cell(state.0, "", state.1),
        ],
    );
    r.button = alert_target(a).into();
    r
}

/// What an alert's row button opens (mockup 07): its container or server
/// in the app, or the alert in the browser.
pub fn alert_target(a: &Alert) -> &'static str {
    match (a.environment_id.is_empty(), a.resource_kind.as_str()) {
        (false, "container") => "Open Container",
        (false, _) => "Open Server",
        (true, _) => "Open in Browser",
    }
}

pub fn inbox_columns() -> ModelRc<TableColumn> {
    columns(&[("Notification", 420.0), ("Level", 120.0), ("Server", 200.0), ("When", 170.0), ("Read", 120.0)])
}

pub fn inbox_row(n: &InboxItem) -> TableRow {
    let (lvl, tone) = level(&n.level);
    let read = if n.read_at.is_some() { ("Read", 0) } else { ("Unread", 4) };
    row(
        &n.id.to_string(),
        vec![
            cell(n.title.as_str(), n.message.as_str(), 0),
            cell(lvl, "", tone),
            cell(or_dash(&n.environment), "", 0),
            cell(short_time(&n.created_at), "", 0),
            cell(read.0, "", read.1),
        ],
    )
}

pub fn terminal_columns() -> ModelRc<TableColumn> {
    columns(&[("Session", 320.0), ("State", 130.0), ("Target", 260.0), ("Owner", 160.0), ("Last Activity", 170.0), ("Viewers", 100.0)])
}

pub fn terminal_row(t: &TerminalSession) -> TableRow {
    let state = match (t.state.as_str(), t.exit_code) {
        ("running", _) => ("Running".to_string(), 1),
        (_, Some(code)) => (format!("Ended ({code})"), 0),
        (s, None) => (title_case(or_dash(s)), 0),
    };
    let target = if t.target == "container" { format!("{} › {}", t.environment, t.container) } else { format!("{} (host)", t.environment) };
    let name = if t.name.is_empty() { t.id.chars().take(8).collect() } else { t.name.clone() };
    row(
        &t.id,
        vec![
            cell(name, or_dash(&t.shell), 0),
            cell(state.0, "", state.1),
            cell(target, "", 0),
            cell(or_dash(&t.owner), "", 0),
            cell(short_time(&t.last_activity), "", 0),
            cell(t.attached.to_string(), "", 0),
        ],
    )
}

pub fn stack_columns() -> ModelRc<TableColumn> {
    columns(&[("Stack", 300.0), ("State", 130.0), ("Containers", 130.0), ("Health", 140.0), ("Last Deploy", 220.0), ("Updated", 170.0)])
}

pub fn stack_state(state: &str) -> (String, i32) {
    let tone = match state {
        "running" => 1,
        "partial" => 2,
        _ => 0,
    };
    (title_case(if state.is_empty() { "unknown" } else { state }), tone)
}

pub fn stack_row(stack: &Stack, status: Option<&StackStatus>, server: &str) -> TableRow {
    let (state, tone) = stack_state(status.map(|s| s.state.as_str()).unwrap_or(""));
    let containers = status.map(|s| format!("{} of {}", s.running, s.containers)).unwrap_or_else(|| "—".into());
    let health = status.map(|s| title_case(or_dash(&s.health))).unwrap_or_else(|| "—".into());
    let deploy = status
        .and_then(|s| s.last_deploy.as_ref())
        .map(|d| (format!("{} {}", title_case(&d.state), short_time(&d.finished)), if d.state == "failed" { 3 } else { 0 }))
        .unwrap_or_else(|| ("—".into(), 0));
    row(
        &stack.id,
        vec![
            cell(stack.name.as_str(), or_dash(server), 0),
            cell(state, "", tone),
            cell(containers, "", 0),
            cell(health, "", 0),
            cell(deploy.0, "", deploy.1),
            cell(short_time(&stack.updated), "", 0),
        ],
    )
}

/// The Infrastructure Overview's Busiest Servers (mockup 10).
pub fn busy_columns() -> ModelRc<TableColumn> {
    columns(&[("Server", 240.0), ("CPU", 190.0), ("Memory", 170.0), ("Containers", 110.0)])
}

/// A server's row: CPU as a meter that turns amber and red at its own
/// thresholds, memory used of total, and its container count.
pub fn busy_row(s: &InfraServer, containers: Option<i64>) -> TableRow {
    let (cpu, memory) = match &s.latest {
        Some(l) => {
            let t = &s.thresholds;
            let tone = if t.cpu_critical > 0.0 && l.cpu >= t.cpu_critical {
                12
            } else if t.cpu_warning > 0.0 && l.cpu >= t.cpu_warning {
                11
            } else {
                10
            };
            let memory = if l.memory_total > 0 { format!("{} / {}", bytes(l.memory_used), bytes(l.memory_total)) } else { "—".into() };
            (cell(format!("{:.0}%", l.cpu), format!("{:.3}", l.cpu / 100.0), tone), memory)
        }
        None => (cell("No sample", "", 0), "—".into()),
    };
    row(
        &s.environment_id,
        vec![
            cell(s.name.as_str(), s.tags.first().map(String::as_str).unwrap_or(""), 0),
            cpu,
            cell(memory, "", 0),
            cell(containers.map(|n| n.to_string()).unwrap_or_else(|| "—".into()), "", 0),
        ],
    )
}

pub fn attention_columns() -> ModelRc<TableColumn> {
    columns(&[("State", 120.0), ("What", 380.0)])
}

/// What a Needs Attention item's tag says.
pub fn attention_tag(i: &InfraItem) -> (String, i32) {
    match (i.source.as_str(), i.level.as_str()) {
        ("image-updates", _) => ("Update".into(), 4),
        ("agent", _) => ("Offline".into(), 3),
        ("deployment", _) => ("Failed".into(), 3),
        (_, "critical") => ("Critical".into(), 3),
        (_, "warning") => ("Warning".into(), 2),
        (_, level) => (title_case(or_dash(level)), 4),
    }
}

/// The label of a Needs Attention item's button, by what it opens.
pub fn attention_button(i: &InfraItem) -> &'static str {
    match (i.source.as_str(), i.resource_kind.as_str()) {
        ("image-updates", _) => "Review",
        (_, "stack") => "Open Stack",
        (_, "container") => "Logs",
        ("deployment", _) => "Open in Browser",
        (_, "environment") if !i.environment_id.is_empty() => "Open Server",
        _ => "Open in Browser",
    }
}

pub fn attention_row(i: &InfraItem) -> TableRow {
    let (tag, tone) = attention_tag(i);
    let mut about = Vec::new();
    if !i.environment.is_empty() && i.environment != i.resource_name && i.environment != i.title && !i.detail.contains(&i.environment) {
        about.push(i.environment.as_str());
    }
    if !i.detail.is_empty() {
        about.push(i.detail.as_str());
    }
    let mut r = row(&i.id, vec![cell(tag, "", tone), cell(i.title.as_str(), about.join(" · "), 0)]);
    r.button = attention_button(i).into();
    r
}

/// The stack page's Overview: a label and a value per row.
/// `3542400` seconds as `41 days`.
pub fn uptime(seconds: i64) -> String {
    match seconds {
        s if s <= 0 => "—".into(),
        s if s < 3600 => format!("{} min", s / 60),
        s if s < 86_400 => format!("{} h", s / 3600),
        s if s < 172_800 => "1 day".into(),
        s => format!("{} days", s / 86_400),
    }
}

type Detail = (String, String, i32);

fn d(label: &str, value: impl Into<String>, tone: i32) -> Detail {
    (label.to_string(), value.into(), tone)
}

/// The host page's Host panel (mockup 12).
pub fn host_summary(h: &HostDetails) -> Vec<Detail> {
    let system = [h.operating_system.as_str(), h.architecture.as_str()].iter().filter(|x| !x.is_empty()).copied().collect::<Vec<_>>().join(" · ");
    let mut out = vec![
        d("Hostname", h.hostname.clone(), 0),
        d("System", system, 0),
        d("Kernel", h.status.as_ref().map(|s| s.running_kernel.clone()).filter(|k| !k.is_empty()).unwrap_or_else(|| h.kernel.clone()), 0),
        d("Engine", format!("{} {}", h.engine, h.engine_version).trim().to_string(), 0),
        d("Containers", format!("{} · {} images", h.containers, h.images), 0),
    ];
    if let Some(s) = &h.status {
        out.push(d("Up", uptime(s.uptime_seconds), 0));
        if s.reboot_required {
            let why = if s.reboot_reasons.is_empty() { "Restart needed".to_string() } else { format!("Restart needed: {}", s.reboot_reasons.join(", ")) };
            out.push(d("Restart", why, 2));
        }
    }
    out
}

/// The host page's Host tab: the engine's settings.
pub fn engine_details(h: &HostDetails) -> Vec<Detail> {
    let management = match (h.management.enabled, h.management.available) {
        (true, _) => "On".to_string(),
        (false, true) => "Off".to_string(),
        (false, false) => format!("Not available{}", if h.management.reason.is_empty() { String::new() } else { format!(": {}", h.management.reason) }),
    };
    vec![
        d("Engine", format!("{} {} · API {}", h.engine, h.engine_version, or_dash(&h.api_version)), 0),
        d("Storage Driver", h.storage_driver.clone(), 0),
        d("Logging Driver", h.logging_driver.clone(), 0),
        d(
            "Cgroup",
            format!("{} {}", h.cgroup_driver, if h.cgroup_version.is_empty() { String::new() } else { format!("v{}", h.cgroup_version) }).trim().to_string(),
            0,
        ),
        d("Root Directory", h.root_dir.clone(), 0),
        d("Runtimes", format!("{} (default {})", h.runtimes.join(", "), or_dash(&h.default_runtime)), 0),
        d("Security", h.security_options.iter().map(|o| o.trim_start_matches("name=")).collect::<Vec<_>>().join(", "), 0),
        d("CPUs", h.cpus.to_string(), 0),
        d("Memory", bytes(h.memory), 0),
        d("Host Management", management, 0),
    ]
}

/// The host page's Hardware panel: the inventory's facts about the machine.
pub fn hardware_details(a: Option<&AssetAttributes>, h: Option<&HostDetails>, today: &str) -> Vec<Detail> {
    let mut out = Vec::new();
    if let Some(a) = a {
        let place = [a.site.as_str(), a.location.as_str(), a.rack.as_str()].iter().filter(|x| !x.is_empty()).copied().collect::<Vec<_>>().join(" · ");
        out.extend([
            d("Manufacturer", a.manufacturer.clone(), 0),
            d("Model", a.model.clone(), 0),
            d("Serial", a.serial.clone(), 0),
            d("Asset Tag", a.asset_tag.clone(), 0),
            d("Site / Rack", place, 0),
            d("Lifecycle", title_case(&a.lifecycle), 0),
            d("Warranty End", a.warranty_end.clone(), warranty_tone(&a.warranty_end, today)),
        ]);
    }
    if let Some(h) = h {
        out.push(d("CPU", format!("{} cores · {}", h.cpus, or_dash(&h.architecture)), 0));
        out.push(d("Memory", bytes(h.memory), 0));
    }
    out
}

/// Amber within 90 days of a warranty's end, red after it.
pub fn warranty_tone(end: &str, today: &str) -> i32 {
    if end.is_empty() || today.is_empty() {
        0
    } else if end < today {
        3
    } else if end <= add_days(today, 90).as_str() {
        2
    } else {
        0
    }
}

/// Days since 1970-01-01 as `YYYY-MM-DD`.
pub fn date(days: i64) -> String {
    // Howard Hinnant's civil_from_days.
    let z = days + 719_468;
    let era = z.div_euclid(146_097);
    let doe = z - era * 146_097;
    let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let day = doy - (153 * mp + 2) / 5 + 1;
    let month = if mp < 10 { mp + 3 } else { mp - 9 };
    let year = yoe + era * 400 + i64::from(month <= 2);
    format!("{year:04}-{month:02}-{day:02}")
}

/// Today's date in UTC.
pub fn today() -> String {
    let secs = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map(|d| d.as_secs() as i64).unwrap_or(0);
    date(secs / 86_400)
}

pub(crate) fn days_from(date: &str) -> Option<i64> {
    let mut parts = date.get(..10)?.split('-').map(|p| p.parse::<i64>().ok());
    let (y, m, dd) = (parts.next()??, parts.next()??, parts.next()??);
    let y = if m <= 2 { y - 1 } else { y };
    let era = y.div_euclid(400);
    let yoe = y - era * 400;
    let mp = if m > 2 { m - 3 } else { m + 9 };
    let doy = (153 * mp + 2) / 5 + dd - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    Some(era * 146_097 + doe - 719_468)
}

fn add_days(date_text: &str, n: i64) -> String {
    days_from(date_text).map(|x| date(x + n)).unwrap_or_default()
}

/// The host page's resource cards: CPU, memory, the fullest disk and uptime.
pub fn host_stats(usage: Option<&InfraServer>, h: Option<&HostDetails>) -> Vec<Stat> {
    let card = |label: &str, value: String, detail: String, tone: i32| Stat { label: label.into(), value: value.into(), detail: detail.into(), tone };
    let latest = usage.and_then(|u| u.latest.as_ref());
    let cores = h.map(|h| format!("{} cores", h.cpus)).unwrap_or_default();
    let mut out = vec![match (latest, usage) {
        (Some(l), Some(u)) => {
            let tone = if u.thresholds.cpu_critical > 0.0 && l.cpu >= u.thresholds.cpu_critical {
                3
            } else if u.thresholds.cpu_warning > 0.0 && l.cpu >= u.thresholds.cpu_warning {
                2
            } else {
                0
            };
            card("CPU", format!("{:.0}%", l.cpu), cores, tone)
        }
        _ => card("CPU", "—".into(), cores, 0),
    }];
    out.push(match latest {
        Some(l) if l.memory_total > 0 => card("Memory", bytes(l.memory_used), format!("of {}", bytes(l.memory_total)), 0),
        _ => card("Memory", "—".into(), h.map(|h| format!("{} installed", bytes(h.memory))).unwrap_or_default(), 0),
    });
    let fullest = latest
        .and_then(|l| l.disks.iter().filter(|x| x.total > 0).max_by(|a, b| (a.used as f64 / a.total as f64).total_cmp(&(b.used as f64 / b.total as f64))));
    out.push(match fullest {
        Some(x) => {
            let pct = x.used as f64 * 100.0 / x.total as f64;
            card(
                "Fullest Disk",
                format!("{pct:.0}%"),
                format!("{} · {} of {}", x.mount, bytes(x.used), bytes(x.total)),
                if pct >= 90.0 {
                    3
                } else if pct >= 80.0 {
                    2
                } else {
                    0
                },
            )
        }
        None => card("Fullest Disk", "—".into(), "No sample".into(), 0),
    });
    let up = h.and_then(|h| h.status.as_ref());
    out.push(card(
        "Up",
        up.map(|s| uptime(s.uptime_seconds)).unwrap_or_else(|| "—".into()),
        match up {
            Some(s) if s.reboot_required => "Restart needed".into(),
            Some(s) => format!("since {}", short_time(&s.boot_time)),
            None => "Needs host management".into(),
        },
        if up.is_some_and(|s| s.reboot_required) { 2 } else { 0 },
    ));
    out
}

pub fn change_columns() -> ModelRc<TableColumn> {
    columns(&[("When", 120.0), ("Change", 300.0)])
}

pub fn change_row(t: &TimelineEntry, i: usize) -> TableRow {
    let tone = match (t.kind.as_str(), t.level.as_str()) {
        (_, "critical") => 3,
        ("alert" | "incident", _) => 2,
        _ => 0,
    };
    row(&i.to_string(), vec![cell(short_time(&t.at), "", 0), cell(t.title.as_str(), if tone == 3 { "Critical".to_string() } else { title_case(&t.kind) }, 0)])
}

pub fn disk_columns() -> ModelRc<TableColumn> {
    columns(&[("Disk", 200.0), ("Model", 260.0), ("Size", 120.0), ("Type", 140.0), ("Serial", 200.0)])
}

pub fn disk_row(x: &Disk) -> TableRow {
    let model = [x.vendor.as_str(), x.model.as_str()].iter().filter(|v| !v.is_empty()).copied().collect::<Vec<_>>().join(" ");
    let kind = format!(
        "{}{}",
        if x.rotational { "HDD" } else { "SSD" },
        if x.transport.is_empty() { String::new() } else { format!(" · {}", x.transport.to_uppercase()) }
    );
    row(
        &x.path,
        vec![
            cell(x.name.as_str(), x.path.as_str(), 0),
            cell(or_dash(&model), "", 0),
            cell(bytes(x.size_bytes), "", 0),
            cell(kind, "", 0),
            cell(or_dash(&x.serial), "", 0),
        ],
    )
}

pub fn asset_columns() -> ModelRc<TableColumn> {
    columns(&[("Asset", 300.0), ("Health", 130.0), ("Location", 200.0), ("Owner", 160.0), ("Project", 160.0), ("Tags", 200.0)])
}

pub fn health(h: &str) -> (String, i32) {
    match h {
        "ok" => ("OK".into(), 1),
        "degraded" => ("Degraded".into(), 2),
        "down" => ("Down".into(), 3),
        "maintenance" => ("Maintenance".into(), 4),
        other => (title_case(if other.is_empty() { "unknown" } else { other }), 0),
    }
}

pub fn asset_row(a: &AssetSummary, kind: &str) -> TableRow {
    let (h, tone) = health(&a.health);
    row(
        &a.id,
        vec![
            cell(a.name.as_str(), kind, 0),
            cell(h, "", tone),
            cell(or_dash(&a.location), "", 0),
            cell(a.owner.as_ref().map(|o| o.name.as_str()).unwrap_or("—"), "", 0),
            cell(a.project.as_ref().map(|o| o.name.as_str()).unwrap_or("—"), "", 0),
            cell(a.tags.as_deref().unwrap_or_default().join(", "), "", 0),
        ],
    )
}

pub fn hardware_columns() -> ModelRc<TableColumn> {
    columns(&[
        ("Name", 220.0),
        ("Manufacturer", 140.0),
        ("Model", 180.0),
        ("Serial", 150.0),
        ("Asset Tag", 120.0),
        ("Site / Rack", 160.0),
        ("Lifecycle", 120.0),
        ("Warranty End", 140.0),
    ])
}

pub fn hardware_row(a: &AssetDetail, kind: &str, today: &str) -> TableRow {
    let t = &a.attributes;
    let place = [t.site.as_str(), t.rack.as_str()].iter().filter(|x| !x.is_empty()).copied().collect::<Vec<_>>().join(" · ");
    // A retired machine's ended warranty needs no one.
    let tone = if matches!(t.lifecycle.as_str(), "retired" | "disposed") { 0 } else { warranty_tone(&t.warranty_end, today) };
    row(
        &a.summary.id,
        vec![
            cell(a.summary.name.as_str(), kind, 0),
            cell(or_dash(&t.manufacturer), "", 0),
            cell(or_dash(&t.model), "", 0),
            cell(or_dash(&t.serial), "", 0),
            cell(or_dash(&t.asset_tag), "", 0),
            cell(or_dash(&place), "", 0),
            cell(or_dash(&title_case(&t.lifecycle)), "", 0),
            cell(or_dash(&t.warranty_end), "", tone),
        ],
    )
}

pub fn check_columns() -> ModelRc<TableColumn> {
    columns(&[("Check", 300.0), ("State", 130.0), ("Recent", 140.0), ("Latency", 100.0)])
}

/// A check's state as a tag, and its place in the list: failing first.
pub fn check_state(status: &str) -> (String, i32, u8) {
    match status {
        "down" => ("Failing".into(), 3, 0),
        "pending" => ("Pending".into(), 2, 1),
        "maintenance" => ("Maintenance".into(), 4, 2),
        "up" => ("Passing".into(), 1, 4),
        "paused" => ("Paused".into(), 0, 5),
        _ => ("Unknown".into(), 0, 3),
    }
}

/// What a check looks at: `HTTP · gitlab/-/health`.
pub fn check_target(m: &Monitor) -> String {
    let spec = |k: &str| m.spec.get(k).and_then(|v| v.as_str()).unwrap_or("").to_string();
    let port = m.spec.get("port").and_then(|v| v.as_i64());
    let what = match (spec("url"), spec("hostname")) {
        (url, _) if !url.is_empty() => url.trim_start_matches("https://").trim_start_matches("http://").to_string(),
        (_, host) if !host.is_empty() => port.map(|p| format!("{host}:{p}")).unwrap_or(host),
        _ => m.resource.as_ref().map(|r| if r.label.is_empty() { r.name.clone() } else { r.label.clone() }).unwrap_or_default(),
    };
    let kind = match m.kind.as_str() {
        "http" | "tcp" | "dns" | "smtp" | "ssh" => m.kind.to_uppercase(),
        k => title_case(k),
    };
    if what.is_empty() {
        kind
    } else {
        format!("{kind} · {what}")
    }
}

/// Recent latencies as path commands in a 100 × 24 box; failed checks sit
/// on the floor.
pub fn sparkline(beats: &[UptimeBeat]) -> String {
    let values: Vec<f64> = beats.iter().map(|b| if b.status == 0 { 0.0 } else { b.latency_ms.unwrap_or(0) as f64 }).collect();
    if values.len() < 2 {
        return String::new();
    }
    let top = values.iter().copied().fold(1.0, f64::max);
    let step = 100.0 / (values.len() - 1) as f64;
    values
        .iter()
        .enumerate()
        .map(|(i, v)| format!("{} {:.1} {:.1}", if i == 0 { "M" } else { "L" }, i as f64 * step, 22.0 - v / top * 20.0))
        .collect::<Vec<_>>()
        .join(" ")
}

pub fn check_row(m: &Monitor) -> TableRow {
    let (state, tone, _) = check_state(&m.state.status);
    let latency = match (m.state.status.as_str(), m.state.latency_ms) {
        ("down", _) | (_, None) => "—".to_string(),
        (_, Some(ms)) => format!("{ms} ms"),
    };
    let line = if m.state.status == "down" { 31 } else { 30 };
    row(&m.id, vec![cell(m.name.as_str(), check_target(m), 0), cell(state, "", tone), cell("", sparkline(&m.state.recent), line), cell(latency, "", 0)])
}

/// A check's facts, for checks with no logs to follow.
pub fn check_text(m: &Monitor) -> String {
    let (state, _, _) = check_state(&m.state.status);
    let mut out = vec![format!("State: {state}"), format!("Checks: {}", check_target(m))];
    if !m.state.message.is_empty() {
        out.push(format!("Last result: {}", m.state.message));
    }
    if let Some(at) = &m.state.last_check {
        out.push(format!("Last checked: {}", short_time(at)));
    }
    if let Some(at) = &m.state.last_change {
        out.push(format!("In this state since: {}", short_time(at)));
    }
    if let Some(u) = m.state.uptime24h {
        out.push(format!("Uptime, 24 h: {:.2}%", u * 100.0));
    }
    if let Some(l) = m.state.avg_latency24h {
        out.push(format!("Average latency, 24 h: {l:.0} ms"));
    }
    out.join("\n")
}

/// Keeps the log lines that contain `filter`, ignoring case.
pub fn filter_lines(text: &str, filter: &str) -> String {
    if filter.is_empty() {
        return text.to_string();
    }
    let f = filter.to_lowercase();
    text.lines().filter(|l| l.to_lowercase().contains(&f)).collect::<Vec<_>>().join("\n")
}

/// A narrow detail pane beside a list.
pub fn pane_columns() -> ModelRc<TableColumn> {
    columns(&[("Detail", 110.0), ("Value", 230.0)])
}

pub fn detail_columns() -> ModelRc<TableColumn> {
    columns(&[("Detail", 220.0), ("Value", 700.0)])
}

pub fn detail_row(label: &str, value: &str, tone: i32) -> TableRow {
    row(label, vec![cell(label, "", 0), cell(or_dash(value), "", tone)])
}

pub fn service_columns() -> ModelRc<TableColumn> {
    columns(&[("Service", 260.0), ("Health", 140.0), ("Containers", 130.0), ("Image", 380.0), ("Status", 220.0)])
}

pub fn service_row(s: &StackService) -> TableRow {
    let (health, tone) = match s.state.as_str() {
        _ if s.ignored => ("Ignored".to_string(), 0),
        "healthy" => ("Healthy".to_string(), 1),
        "starting" => ("Starting".to_string(), 2),
        "unhealthy" => ("Unhealthy".to_string(), 3),
        other => (title_case(or_dash(other)), 0),
    };
    let running = s.containers.iter().filter(|c| c.state == "running").count();
    let first = s.containers.first();
    row(
        &s.name,
        vec![
            cell(s.name.as_str(), "", 0),
            cell(health, "", tone),
            cell(format!("{running} of {}", s.containers.len()), "", 0),
            cell(or_dash(first.map(|c| c.image.as_str()).unwrap_or("")), "", 0),
            cell(or_dash(first.map(|c| c.status.as_str()).unwrap_or("")), "", 0),
        ],
    )
}

/// Where an environment variable's value comes from.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum EnvSource {
    /// Written in the stack's environment: may be a secret, so masked.
    Value,
    /// A bao:// reference to OpenBao; the reference itself is not secret.
    Secret,
    /// Bound to a Shared Value by name.
    Shared,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct EnvEntry {
    pub key: String,
    pub value: String,
    pub source: EnvSource,
}

/// The variables of a stack's environment, in file order, then its Shared
/// Value bindings by name. Comments and blank lines are left out.
pub fn env_entries(c: &StackConfiguration) -> Vec<EnvEntry> {
    let mut out: Vec<EnvEntry> = c
        .env_file
        .lines()
        .filter_map(|line| {
            let line = line.trim();
            if line.is_empty() || line.starts_with('#') {
                return None;
            }
            let line = line.strip_prefix("export ").unwrap_or(line);
            let (key, value) = line.split_once('=').unwrap_or((line, ""));
            let value = value.trim().trim_matches(|q| q == '"' || q == '\'').to_string();
            let source = if value.starts_with("bao://") { EnvSource::Secret } else { EnvSource::Value };
            Some(EnvEntry { key: key.trim().to_string(), value, source })
        })
        .collect();
    for (key, name) in c.bindings.iter().flatten() {
        out.push(EnvEntry { key: key.clone(), value: name.clone(), source: EnvSource::Shared });
    }
    out
}

pub fn env_columns() -> ModelRc<TableColumn> {
    columns(&[("Variable", 300.0), ("Value", 440.0), ("Source", 200.0)])
}

/// The mask the server uses for env values.
pub const MASK: &str = "••••••";

/// A variable's row. Written values stay masked unless `revealed`.
pub fn env_row(e: &EnvEntry, revealed: bool) -> TableRow {
    let (value, source) = match e.source {
        EnvSource::Value if e.value.is_empty() => ("Empty".to_string(), "Stack environment"),
        EnvSource::Value if !revealed => (MASK.to_string(), "Stack environment"),
        EnvSource::Value => (e.value.clone(), "Stack environment"),
        EnvSource::Secret => (e.value.clone(), "OpenBao secret"),
        EnvSource::Shared => (e.value.clone(), "Shared Value"),
    };
    row(&e.key, vec![cell(e.key.as_str(), "", 0), cell(value, "", 0), cell(source, "", 0)])
}

pub fn deploy_columns() -> ModelRc<TableColumn> {
    columns(&[("Commit", 200.0), ("Branch", 200.0), ("Deployed By", 200.0), ("Deployed", 200.0)])
}

pub fn deploy_row(d: &DeployRecord) -> TableRow {
    let commit: String = d.commit.chars().take(10).collect();
    row(
        &d.id.to_string(),
        vec![cell(or_dash(&commit), "", 0), cell(or_dash(&d.branch), "", 0), cell(or_dash(&d.actor), "", 0), cell(short_time(&d.deployed_at), "", 0)],
    )
}

/// A size in bytes as `1.4 GB` (decimal units, as the web app shows them);
/// a negative size is unknown.
pub fn bytes(n: i64) -> String {
    if n < 0 {
        return "—".into();
    }
    let units = ["B", "kB", "MB", "GB", "TB"];
    let mut v = n as f64;
    let mut u = 0;
    while v >= 1000.0 && u < units.len() - 1 {
        v /= 1000.0;
        u += 1;
    }
    if u == 0 {
        format!("{n} B")
    } else if v < 10.0 {
        format!("{v:.1} {}", units[u])
    } else {
        format!("{v:.0} {}", units[u])
    }
}

/// How many containers use something: `None`, `1 Container`, `3 Containers`.
fn used_by(n: usize) -> String {
    match n {
        0 => "None".into(),
        1 => "1 Container".into(),
        n => format!("{n} Containers"),
    }
}

/// The fleet pages' columns: a server's tab's columns with Server added.
pub fn fleet_columns(cols: ModelRc<TableColumn>) -> ModelRc<TableColumn> {
    use slint::Model;
    let mut list: Vec<TableColumn> = cols.iter().collect();
    list.insert(1, TableColumn { title: "Server".into(), width: 160.0 });
    ModelRc::new(VecModel::from(list))
}

/// A server's tab's row with its server added second; the id names both.
pub fn fleet_row(r: TableRow, server_id: &str, server: &str) -> TableRow {
    use slint::Model;
    let mut cells: Vec<TableCell> = r.cells.iter().collect();
    cells.insert(1, cell(or_dash(server), "", 0));
    TableRow { id: format!("{server_id}|{}", r.id).into(), cells: ModelRc::new(VecModel::from(cells)), button: r.button }
}

pub fn update_columns() -> ModelRc<TableColumn> {
    columns(&[("", 36.0), ("Image", 330.0), ("Pinning", 130.0), ("State", 160.0), ("Used By", 200.0), ("Server", 150.0)])
}

/// An image update's id: its server and reference.
pub fn update_id(u: &ImageUpdate) -> String {
    format!("{}|{}", u.environment_id, u.image)
}

pub fn update_state(u: &ImageUpdate) -> (String, i32) {
    match u.state.as_str() {
        "available" => ("Available".into(), 4),
        "current" => ("Current".into(), 1),
        "local" => ("Built Here".into(), 0),
        "error" => ("Check Failed".into(), 3),
        other => (title_case(or_dash(other)), 0),
    }
}

/// What an update redeploys, by name: its stacks, then containers.
pub fn update_targets(u: &ImageUpdate) -> String {
    let mut names: Vec<&str> = u.targets.iter().filter(|t| t.kind == "stack").map(|t| t.name.as_str()).collect();
    names.extend(u.targets.iter().filter(|t| t.kind != "stack").map(|t| t.name.as_str()));
    if names.is_empty() {
        names = u.containers.iter().map(String::as_str).collect();
    }
    names.join(", ")
}

pub fn update_row(u: &ImageUpdate, checked: bool) -> TableRow {
    let (state, tone) = update_state(u);
    let since = u.available_since.as_deref().map(|t| format!("since {}", short_time(t))).unwrap_or_default();
    let digest: String = u.remote_digest.trim_start_matches("sha256:").chars().take(12).collect();
    let sub = if !u.message.is_empty() {
        u.message.clone()
    } else if digest.is_empty() {
        since
    } else {
        format!("new digest {digest}")
    };
    // Only an image with targets can be updated from here.
    let check = if u.targets.is_empty() || u.state != "available" { cell("", "", 0) } else { cell("", "", if checked { 21 } else { 20 }) };
    row(
        &update_id(u),
        vec![
            check,
            cell(u.image.as_str(), sub, 0),
            cell(title_case(or_dash(&u.pinning.kind)), "", if u.pinning.risk.is_empty() { 0 } else { 2 }),
            cell(state, "", tone),
            cell(or_dash(&update_targets(u)), "", 0),
            cell(or_dash(&u.environment), "", 0),
        ],
    )
}

/// The detail pane beside the update list (mockup 11).
pub fn update_details(u: &ImageUpdate) -> Vec<TableRow> {
    let (state, tone) = update_state(u);
    let digest: String = u.remote_digest.trim_start_matches("sha256:").chars().take(19).collect();
    let pinning = if u.pinning.risk.is_empty() { title_case(or_dash(&u.pinning.kind)) } else { format!("{}: {}", title_case(&u.pinning.kind), u.pinning.risk) };
    vec![
        detail_row("State", &state, tone),
        detail_row("Server", &u.environment, 0),
        detail_row("Pinning", &pinning, if u.pinning.risk.is_empty() { 0 } else { 2 }),
        detail_row("New Digest", &digest, 0),
        detail_row("Used By", &update_targets(u), 0),
        detail_row("Still Old", &u.outdated.join(", "), 0),
        detail_row("Available", &u.available_since.as_deref().map(short_time).unwrap_or_default(), 0),
        detail_row("Checked", &short_time(&u.checked_at), 0),
    ]
}

pub fn image_columns() -> ModelRc<TableColumn> {
    columns(&[("Image", 380.0), ("State", 130.0), ("Size", 120.0), ("Used By", 150.0), ("Created", 170.0)])
}

/// An image: the first tag (more under it), or `<none>` and the short id.
pub fn image_row(i: &LocalImage) -> TableRow {
    let id = i.id.trim_start_matches("sha256:");
    let short: String = id.chars().take(12).collect();
    let tags = i.tags.as_deref().unwrap_or_default();
    let (name, sub) = match tags {
        [] => ("<none>".to_string(), short),
        [one] => (one.clone(), short),
        [first, rest @ ..] => (first.clone(), format!("{short} · +{} more", rest.len())),
    };
    let (state, tone) = if i.dangling {
        ("Dangling", 2)
    } else if i.containers > 0 {
        ("In Use", 1)
    } else {
        ("Unused", 0)
    };
    row(
        &i.id,
        vec![
            cell(name, sub, 0),
            cell(state, "", tone),
            cell(bytes(i.size), "", 0),
            cell(used_by(i.containers.max(0) as usize), "", 0),
            cell(short_time(&i.created), "", 0),
        ],
    )
}

pub fn network_columns() -> ModelRc<TableColumn> {
    columns(&[("Network", 320.0), ("Driver", 130.0), ("Scope", 110.0), ("Subnet", 220.0), ("Used By", 150.0), ("Created", 170.0)])
}

pub fn network_row(n: &DockerNetwork) -> TableRow {
    let short: String = n.id.chars().take(12).collect();
    let sub = match (n.predefined, n.internal) {
        (true, _) => format!("{short} · Built In"),
        (_, true) => format!("{short} · Internal"),
        _ => short,
    };
    let subnet = n.subnets.as_deref().unwrap_or_default().iter().map(|s| s.subnet.as_str()).filter(|s| !s.is_empty()).collect::<Vec<_>>().join(", ");
    row(
        &n.id,
        vec![
            cell(or_dash(&n.name), sub, 0),
            cell(or_dash(&n.driver), "", 0),
            cell(title_case(or_dash(&n.scope)), "", 0),
            cell(or_dash(&subnet), "", 0),
            cell(used_by(n.containers.as_ref().map_or(0, Vec::len)), "", 0),
            cell(short_time(&n.created), "", 0),
        ],
    )
}

pub fn volume_columns() -> ModelRc<TableColumn> {
    columns(&[("Volume", 340.0), ("Driver", 120.0), ("Size", 120.0), ("Used By", 150.0), ("Mount Point", 300.0), ("Created", 170.0)])
}

pub fn volume_row(v: &DockerVolume) -> TableRow {
    let shown: String = if v.anonymous { v.name.chars().take(12).collect() } else { v.name.clone() };
    row(
        &v.name,
        vec![
            cell(or_dash(&shown), if v.anonymous { "Anonymous" } else { "" }, 0),
            cell(or_dash(&v.driver), "", 0),
            cell(bytes(v.size), "", 0),
            cell(used_by(v.containers.as_ref().map_or(0, Vec::len)), "", 0),
            cell(or_dash(&v.mountpoint), "", 0),
            cell(short_time(&v.created), "", 0),
        ],
    )
}

pub fn model(rows: Vec<TableRow>) -> ModelRc<TableRow> {
    ModelRc::new(VecModel::from(rows))
}

pub fn kind_label(kind: &str) -> String {
    match kind {
        "docker" => "Docker".into(),
        "podman" => "Podman".into(),
        "kubernetes" => "Kubernetes".into(),
        "local" => "This Server".into(),
        "" => "—".into(),
        other => {
            let mut c = other.chars();
            c.next().map(|f| f.to_uppercase().collect::<String>() + c.as_str()).unwrap_or_default()
        }
    }
}

/// The connection cell: its mode, as a Tag coloured by health.
pub fn connection(env: &Environment) -> (String, i32) {
    match &env.connection {
        None => ("Direct".into(), 0),
        Some(c) if c.asleep => ("Asleep".into(), 2),
        Some(c) => {
            let mode = match c.mode.as_str() {
                "agent" => "Agent",
                "edge" => "Edge Agent",
                "direct" | "" => "Direct",
                other => other,
            };
            (mode.to_string(), 1)
        }
    }
}

pub fn server_row(env: &Environment) -> TableRow {
    let (conn, tone) = connection(env);
    let last_seen = env.connection.as_ref().map(|c| c.last_seen.as_str()).filter(|s| !s.is_empty()).unwrap_or("—");
    let tags = env.tags.as_deref().unwrap_or_default().join(", ");
    let cells = vec![
        cell(env.name.as_str(), env.endpoint.as_str(), 0),
        cell(kind_label(&env.kind), "", 0),
        cell(conn, "", tone),
        cell(last_seen, "", 0),
        cell(if tags.is_empty() { "—".to_string() } else { tags }, "", 0),
    ];
    row(&env.id, cells)
}

pub fn server_rows(list: &[Environment]) -> ModelRc<TableRow> {
    model(list.iter().map(server_row).collect())
}

fn color((r, g, b): (u8, u8, u8)) -> Color {
    Color::from_rgb_u8(r, g, b)
}

pub fn term_row(row: &Row) -> TermRow {
    let runs: Vec<TermRun> = row.runs.iter().map(|r| TermRun { text: r.text.as_str().into(), fg: color(r.fg), bg: color(r.bg), bold: r.bold }).collect();
    TermRow { runs: ModelRc::new(VecModel::from(runs)) }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn checks_and_sparklines() {
        let beat = |status, ms| UptimeBeat { status, latency_ms: Some(ms), ..Default::default() };
        assert_eq!(sparkline(&[beat(1, 10), beat(1, 20)]), "M 0.0 12.0 L 100.0 2.0");
        assert_eq!(sparkline(&[beat(0, 50), beat(1, 50)]), "M 0.0 22.0 L 100.0 2.0");
        assert_eq!(sparkline(&[beat(1, 5)]), "");
        assert_eq!(check_state("down").0, "Failing");
        let m = Monitor { kind: "http".into(), spec: serde_json::json!({"url": "http://gitlab/-/health"}), ..Default::default() };
        assert_eq!(check_target(&m), "HTTP · gitlab/-/health");
        assert_eq!(filter_lines("a puma\nb nginx\nc PUMA", "puma"), "a puma\nc PUMA");
    }

    #[test]
    fn dates_and_warranties() {
        assert_eq!(date(0), "1970-01-01");
        assert_eq!(date(20_775), "2026-11-18");
        assert_eq!(add_days("2026-11-18", 90), "2027-02-16");
        assert_eq!(add_days("2028-02-28", 1), "2028-02-29");
        assert_eq!(warranty_tone("2026-08-31", "2026-11-18"), 3);
        assert_eq!(warranty_tone("2027-01-15", "2026-11-18"), 2);
        assert_eq!(warranty_tone("2027-03-01", "2026-11-18"), 0);
        assert_eq!(warranty_tone("", "2026-11-18"), 0);
        assert_eq!(uptime(41 * 86_400), "41 days");
        assert_eq!(uptime(90), "1 min");
    }
    use slint::Model;
    use wmi_desktop_core::models::EnvironmentConnection;

    #[test]
    fn sizes_in_decimal_units() {
        assert_eq!(bytes(0), "0 B");
        assert_eq!(bytes(999), "999 B");
        assert_eq!(bytes(38_600_000), "39 MB");
        assert_eq!(bytes(3_412_000_000), "3.4 GB");
        assert_eq!(bytes(-1), "—");
    }

    #[test]
    fn lists_images_and_updates_across_servers() {
        use wmi_desktop_core::models::{Pinning, UpdateTarget};
        let text = |r: &TableRow, i: usize| r.cells.row_data(i).unwrap();
        let r = fleet_row(image_row(&LocalImage { id: "sha256:ab".into(), tags: Some(vec!["a:1".into()]), ..Default::default() }), "e1", "docker-01");
        assert_eq!((r.id.as_str(), text(&r, 1).text.as_str()), ("e1|sha256:ab", "docker-01"));
        assert_eq!(fleet_columns(image_columns()).row_data(1).unwrap().title.as_str(), "Server");

        let mut u = ImageUpdate {
            environment_id: "e1".into(),
            environment: "docker-01".into(),
            image: "postgres:17".into(),
            state: "available".into(),
            remote_digest: "sha256:0123456789abcdef".into(),
            targets: vec![
                UpdateTarget { kind: "container".into(), id: "pg".into(), name: "pg".into() },
                UpdateTarget { kind: "stack".into(), id: "s1".into(), name: "gitlab".into() },
            ],
            pinning: Pinning { kind: "floating".into(), risk: "moves".into() },
            ..Default::default()
        };
        let r = update_row(&u, true);
        assert_eq!(text(&r, 0).tone, 21);
        assert_eq!(text(&r, 1).sub.as_str(), "new digest 0123456789ab");
        assert_eq!((text(&r, 2).text.as_str(), text(&r, 2).tone), ("Floating", 2));
        assert_eq!(text(&r, 4).text.as_str(), "gitlab, pg");
        assert_eq!(update_id(&u), "e1|postgres:17");
        u.targets.clear();
        assert_eq!(text(&update_row(&u, false), 0).tone, 0);
    }

    #[test]
    fn shows_busy_servers_and_what_needs_attention() {
        use wmi_desktop_core::models::{Thresholds, UsageSample};
        let text = |r: &TableRow, i: usize| r.cells.row_data(i).unwrap();
        let mut s = InfraServer {
            environment_id: "e1".into(),
            name: "mail-01".into(),
            tags: vec!["mail".into()],
            latest: Some(UsageSample { cpu: 64.4, memory_used: 7_100_000_000, memory_total: 8_000_000_000, disks: vec![] }),
            thresholds: Thresholds { cpu_warning: 60.0, cpu_critical: 90.0 },
            ..Default::default()
        };
        let r = busy_row(&s, Some(18));
        assert_eq!((text(&r, 1).text.as_str(), text(&r, 1).sub.as_str(), text(&r, 1).tone), ("64%", "0.644", 11));
        assert_eq!(text(&r, 2).text.as_str(), "7.1 GB / 8.0 GB");
        assert_eq!(text(&r, 3).text.as_str(), "18");
        s.latest = None;
        assert_eq!(text(&busy_row(&s, None), 1).text.as_str(), "No sample");

        let item =
            |source: &str, kind: &str| InfraItem { source: source.into(), resource_kind: kind.into(), environment_id: "e1".into(), ..Default::default() };
        assert_eq!(attention_button(&item("agent", "environment")), "Open Server");
        assert_eq!(attention_button(&item("alert", "stack")), "Open Stack");
        assert_eq!(attention_button(&item("alert", "container")), "Logs");
        assert_eq!(attention_button(&item("image-updates", "environment")), "Review");
        assert_eq!(attention_button(&item("deployment", "")), "Open in Browser");
        assert_eq!(attention_tag(&item("agent", "environment")), ("Offline".to_string(), 3));
    }

    #[test]
    fn masks_written_values_in_a_stack_environment() {
        let c = StackConfiguration {
            env_file: "# comment\n\nexport DB_PASSWORD=\"hunter2\"\nAPI=bao://secret/web#key\nEMPTY=\n".into(),
            bindings: Some([("SMTP".to_string(), "smtp_password".to_string())].into()),
            ..Default::default()
        };
        let e = env_entries(&c);
        let keys: Vec<&str> = e.iter().map(|x| x.key.as_str()).collect();
        assert_eq!(keys, ["DB_PASSWORD", "API", "EMPTY", "SMTP"]);
        assert_eq!(e[0].value, "hunter2");
        let value = |x: &EnvEntry, shown| env_row(x, shown).cells.row_data(1).unwrap().text.to_string();
        assert_eq!(value(&e[0], false), MASK);
        assert_eq!(value(&e[0], true), "hunter2");
        assert_eq!(value(&e[1], false), "bao://secret/web#key");
        assert_eq!(value(&e[2], false), "Empty");
        assert_eq!(value(&e[3], false), "smtp_password");
    }

    #[test]
    fn shows_images_networks_and_volumes() {
        let text = |r: &TableRow, i: usize| r.cells.row_data(i).unwrap();
        let img = LocalImage {
            id: "sha256:4b1e0c9a7d21ff".into(),
            tags: Some(vec!["a:1".into(), "a:latest".into()]),
            size: 1_500_000,
            containers: 2,
            ..Default::default()
        };
        let r = image_row(&img);
        assert_eq!((text(&r, 0).text.as_str(), text(&r, 0).sub.as_str()), ("a:1", "4b1e0c9a7d21 · +1 more"));
        assert_eq!((text(&r, 1).text.as_str(), text(&r, 1).tone), ("In Use", 1));
        assert_eq!(text(&r, 3).text.as_str(), "2 Containers");
        let dangling = image_row(&LocalImage { id: "sha256:ab".into(), dangling: true, ..Default::default() });
        assert_eq!((text(&dangling, 0).text.as_str(), text(&dangling, 1).text.as_str()), ("<none>", "Dangling"));

        let net = DockerNetwork {
            id: "n1".into(),
            name: "bridge".into(),
            predefined: true,
            scope: "local".into(),
            subnets: Some(vec![wmi_desktop_core::models::NetworkSubnet { subnet: "172.17.0.0/16".into(), gateway: String::new() }]),
            ..Default::default()
        };
        let r = network_row(&net);
        assert_eq!(
            (text(&r, 0).sub.as_str(), text(&r, 2).text.as_str(), text(&r, 3).text.as_str(), text(&r, 4).text.as_str()),
            ("n1 · Built In", "Local", "172.17.0.0/16", "None")
        );

        let vol =
            DockerVolume { name: "0123456789abcdef0123".into(), anonymous: true, size: -1, containers: Some(vec![Default::default()]), ..Default::default() };
        let r = volume_row(&vol);
        assert_eq!(
            (text(&r, 0).text.as_str(), text(&r, 0).sub.as_str(), text(&r, 2).text.as_str(), text(&r, 3).text.as_str()),
            ("0123456789ab", "Anonymous", "—", "1 Container")
        );
    }

    #[test]
    fn shows_a_server() {
        let env = Environment {
            id: "e1".into(),
            name: "web-01".into(),
            endpoint: "tcp://10.0.0.5:2376".into(),
            kind: "docker".into(),
            tags: Some(vec!["prod".into(), "eu".into()]),
            connection: Some(EnvironmentConnection { mode: "agent".into(), last_seen: "2026-11-15T10:00:00Z".into(), ..Default::default() }),
        };
        let row = server_row(&env);
        let texts: Vec<String> = row.cells.iter().map(|c| c.text.to_string()).collect();
        assert_eq!(texts, ["web-01", "Docker", "Agent", "2026-11-15T10:00:00Z", "prod, eu"]);
        assert_eq!(row.cells.row_data(0).unwrap().sub, "tcp://10.0.0.5:2376");
        assert_eq!(row.cells.row_data(2).unwrap().tone, 1);
    }

    #[test]
    fn formats_times_and_titles() {
        assert_eq!(short_time("2026-11-15T10:04:31.5Z"), "2026-11-15 10:04");
        assert_eq!(short_time(""), "—");
        assert_eq!(title_case("stack.deploy"), "Stack Deploy");
        assert_eq!(container_state("running", "Up 2 hours (unhealthy)"), ("Unhealthy".to_string(), 2));
        assert_eq!(job_state("failed"), ("Failed".to_string(), 3));
    }

    #[test]
    fn shows_alerts_against_their_resource() {
        let a = Alert {
            id: 7,
            level: "warning".into(),
            title: "Container unhealthy".into(),
            environment: "docker-01".into(),
            resource_name: "gitlab".into(),
            ..Default::default()
        };
        let r = alert_row(&a);
        assert_eq!(r.id, "7");
        assert_eq!(r.cells.row_data(2).unwrap().text, "docker-01 › gitlab");
        assert_eq!(r.cells.row_data(4).unwrap().text, "Open");
    }

    #[test]
    fn marks_sleeping_servers() {
        let env = Environment { connection: Some(EnvironmentConnection { asleep: true, ..Default::default() }), ..Default::default() };
        let row = server_row(&env);
        let conn = row.cells.row_data(2).unwrap();
        assert_eq!((conn.text.as_str(), conn.tone), ("Asleep", 2));
        assert_eq!(row.cells.row_data(4).unwrap().text, "—");
    }
}

#[cfg(test)]
mod alert_tests {
    use super::*;

    #[test]
    fn alert_buttons_name_their_target() {
        let a = |env: &str, kind: &str| Alert { environment_id: env.into(), resource_kind: kind.into(), ..Default::default() };
        assert_eq!(alert_target(&a("e1", "container")), "Open Container");
        assert_eq!(alert_target(&a("e1", "environment")), "Open Server");
        assert_eq!(alert_target(&a("", "backup")), "Open in Browser");
        assert_eq!(alert_row(&a("e1", "")).button.as_str(), "Open Server");
    }
}
