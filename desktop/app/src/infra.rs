//! The Infrastructure Overview as the web's: "Live · updated 2s ago" under
//! the title, the metric strip, Needs Attention in a panel (critical first,
//! then newest; twelve at a time), then the Servers with All / Needs
//! Attention / Offline and a card per Server with its CPU, memory and disk
//! meters against its thresholds. Edit Thresholds is a native form.

use std::sync::Mutex;

use serde_json::json;
use slint::{ModelRc, SharedString, VecModel};
use wmi_desktop_core::models::{InfraItem, InfraServer};

use crate::forms::{Field, Form, Kind};
use crate::pages::Infra;
use crate::{AppState, AttentionRow, MeterRow, ServerCardRow, Stat};

/// The Servers filter: 0 all, 1 needs attention, 2 offline.
static FILTER: Mutex<i32> = Mutex::new(0);
/// Whether every Needs Attention item shows, not only the first twelve.
static ALL: Mutex<bool> = Mutex::new(false);
/// The Servers the cards show, in order (their environment ids).
static SHOWN: Mutex<Vec<String>> = Mutex::new(Vec::new());

const SHOWN_ITEMS: usize = 12;

pub fn set_filter(f: i32) {
    if let Ok(mut x) = FILTER.lock() {
        *x = f;
    }
}

pub fn toggle_all() {
    if let Ok(mut x) = ALL.lock() {
        *x = !*x;
    }
}

/// The environment id of the n-th card shown.
pub fn shown_server(n: i32) -> Option<String> {
    let n = usize::try_from(n).ok()?;
    SHOWN.lock().ok().and_then(|l| l.get(n).cloned())
}

/// Lucide's icon for an item's category, as the web's.
pub fn icon(category: &str) -> &'static str {
    match category {
        "Server" => "M4 2h16a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2z M4 14h16a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2z M6 6h.01 M6 18h.01",
        "Container" => "M21 8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z M3.3 7l8.7 5 8.7-5 M12 22V12",
        "Kubernetes" => "M2 21c.6.5 1.2 1 2.5 1 2.5 0 2.5-2 5-2 1.3 0 1.9.5 2.5 1 .6.5 1.2 1 2.5 1 2.5 0 2.5-2 5-2 1.3 0 1.9.5 2.5 1 M19.38 20A11.6 11.6 0 0 0 21 14l-9-4-9 4c0 2.9.94 5.34 2.81 7.76 M19 13V7a2 2 0 0 0-2-2H7a2 2 0 0 0-2 2v6 M12 10v4 M12 2v3",
        "Stack" => "M12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83z M2 12a1 1 0 0 0 .58.91l8.6 3.91a2 2 0 0 0 1.65 0l8.58-3.9A1 1 0 0 0 22 12 M2 17a1 1 0 0 0 .58.91l8.6 3.91a2 2 0 0 0 1.65 0l8.58-3.9A1 1 0 0 0 22 17",
        "Swarm" => "M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z",
        "Deployment" => "M4.5 16.5c-1.5 1.26-2 5-2 5s3.74-.5 5-2c.71-.84.7-2.13-.09-2.91a2.18 2.18 0 0 0-2.91-.09z M12 15l-3-3a22 22 0 0 1 2-3.95A12.88 12.88 0 0 1 22 2c0 2.72-.78 7.5-6 11a22.35 22.35 0 0 1-4 2z M9 12H4s.55-3.03 2-4c1.62-1.08 5 0 5 0 M12 15v5s3.03-.55 4-2c1.08-1.62 0-5 0-5",
        "Image update" => "M10.268 21a2 2 0 0 0 3.464 0 M22 8c0-2.3-.8-4.3-2-6 M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326 M4 2C2.8 3.7 2 5.7 2 8",
        _ => "M7 18v-6a5 5 0 1 1 10 0v6 M5 21a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-1a2 2 0 0 0-2-2H7a2 2 0 0 0-2 2z M21 12h1 M18.5 4.5L18 5 M2 12h1 M12 2v1 M4.929 4.929l.707.707 M12 12v6",
    }
}

/// "1 hour ago", "40 minutes ago", as the web's Ago.
pub fn ago(at: &str, now: i64) -> String {
    let Some(t) = crate::operations::secs(at) else { return String::new() };
    let diff = now - t;
    let future = diff < -1;
    let seconds = diff.abs();
    let say = |n: i64, unit: &str| {
        let words = format!("{n} {unit}{}", if n == 1 { "" } else { "s" });
        if future {
            format!("in {words}")
        } else {
            format!("{words} ago")
        }
    };
    if seconds < 45 {
        return if seconds <= 1 { "just now".into() } else { say(seconds, "second") };
    }
    let minutes = (seconds as f64 / 60.0).round() as i64;
    if minutes < 60 {
        return say(minutes, "minute");
    }
    let hours = (minutes as f64 / 60.0).round() as i64;
    if hours < 48 {
        return say(hours, "hour");
    }
    say((hours as f64 / 24.0).round() as i64, "day")
}

/// "4s ago", "3 min ago": how fresh a sample is, as the web's.
pub fn freshness(at: &str, now: i64) -> String {
    let s = crate::operations::secs(at).map(|t| (now - t).max(0)).unwrap_or(0);
    if s < 60 {
        format!("{s}s ago")
    } else if s < 3600 {
        format!("{} min ago", s / 60)
    } else if s < 86_400 {
        format!("{} h ago", s / 3600)
    } else {
        format!("{} d ago", s / 86_400)
    }
}

fn pct(n: f64) -> String {
    if n < 10.0 {
        format!("{n:.1}%")
    } else {
        format!("{n:.0}%")
    }
}

/// Bytes in binary units, as the web's hosts page (`3.1 GiB`).
pub(crate) fn bytes(n: i64) -> String {
    if n <= 0 {
        return "0 B".into();
    }
    let units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
    let i = ((n as f64).ln() / 1024f64.ln()).floor().clamp(0.0, (units.len() - 1) as f64) as usize;
    let v = n as f64 / 1024f64.powi(i as i32);
    if i == 0 {
        format!("{v:.0} {}", units[i])
    } else {
        format!("{v:.1} {}", units[i])
    }
}

fn ratio(used: i64, total: i64) -> f64 {
    if total > 0 {
        used as f64 / total as f64 * 100.0
    } else {
        0.0
    }
}

/// A Server card's badge (tag tone and label), as the web's.
pub fn health(s: &InfraServer) -> (i32, &'static str) {
    if let Some(a) = &s.agent {
        if a.revoked {
            return (0, "Revoked");
        }
        if !a.approved {
            return (0, "Waiting for approval");
        }
        if !a.online {
            return (3, "Offline");
        }
    }
    if s.alerts.iter().any(|a| a.level == "critical") {
        return (3, "Critical");
    }
    if !s.alerts.is_empty() {
        return (2, "Warning");
    }
    if s.kind == "kubernetes" {
        return (0, "Cluster");
    }
    if !s.supported {
        return (0, "Direct connection");
    }
    if s.latest.is_none() {
        return (0, "No data");
    }
    (1, "Healthy")
}

/// The Servers a filter shows, in their order.
pub fn filtered(list: &[InfraServer], f: i32) -> Vec<&InfraServer> {
    list.iter()
        .filter(|s| {
            let (tone, label) = health(s);
            match f {
                2 => label == "Offline",
                1 => tone == 2 || tone == 3,
                _ => true,
            }
        })
        .collect()
}

pub fn item_row(i: &InfraItem, now: i64) -> AttentionRow {
    let mut line = vec![i.category.as_str()];
    if !i.environment.is_empty() && i.environment != i.resource_name {
        line.push(i.environment.as_str());
    }
    if !i.detail.is_empty() {
        line.push(i.detail.as_str());
    }
    let level = match i.level.as_str() {
        "critical" => 2,
        "warning" => 1,
        _ => 0,
    };
    let age = ago(&i.at, now);
    AttentionRow {
        icon: icon(&i.category).into(),
        title: i.title.as_str().into(),
        line: line.into_iter().filter(|x| !x.is_empty()).collect::<Vec<_>>().join(" · ").into(),
        level,
        age: if i.source == "agent" { format!("last seen {age}") } else { age }.into(),
        incident: i.incident.as_ref().map(|x| format!("Incident #{}", x.number)).unwrap_or_default().into(),
    }
}

pub fn card(s: &InfraServer, admin: bool, now: i64) -> ServerCardRow {
    let (tone, label) = health(s);
    let offline = label == "Offline";
    let sub = match &s.agent {
        Some(a) => format!("{} · last report {}", if a.online { "Agent online" } else { "Agent offline" }, freshness(&a.last_seen, now)),
        None if s.kind == "kubernetes" => "Kubernetes cluster".into(),
        None => "Direct connection".into(),
    };
    let th = &s.thresholds;
    let mut out =
        ServerCardRow { name: s.name.as_str().into(), sub: sub.into(), badge: label.into(), tone, offline, edit: admin && s.supported, ..Default::default() };
    if !s.supported {
        out.note =
            if s.kind == "kubernetes" { "Clusters report through Kubernetes, not host metrics." } else { "Host metrics require an agent-managed Server." }
                .into();
        return out;
    }
    let Some(l) = &s.latest else {
        out.note = if s.last_error.is_empty() { "Waiting for the first sample.".to_string() } else { s.last_error.clone() }.into();
        return out;
    };
    if !s.last_error.is_empty() && !offline {
        out.error = s.last_error.as_str().into();
    }
    let meter = |label: &str, value: f64, detail: String, w: f64, c: f64| MeterRow {
        label: label.into(),
        shown: pct(value).into(),
        value: value as f32,
        warning: w as f32,
        critical: c as f32,
        detail: detail.into(),
    };
    let mut meters = vec![
        meter("CPU", l.cpu, "Average across all cores".into(), th.cpu_warning, th.cpu_critical),
        meter(
            "Memory",
            ratio(l.memory_used, l.memory_total),
            format!("{} of {}", bytes(l.memory_used), bytes(l.memory_total)),
            th.memory_warning,
            th.memory_critical,
        ),
    ];
    if l.disk_total > 0 {
        meters.push(meter(
            "Disk",
            ratio(l.disk_used, l.disk_total),
            format!("{} of {}", bytes(l.disk_used), bytes(l.disk_total)),
            th.disk_warning,
            th.disk_critical,
        ));
    }
    out.meters = ModelRc::new(VecModel::from(meters));
    out.sampled = format!("{}{}", if offline { "Last values, " } else { "Updated " }, freshness(&l.at, now)).into();
    out
}

/// The metric strip, as the web's (plain numbers, no colour).
pub fn stats(i: &Infra) -> Vec<Stat> {
    let c = &i.overview.counts;
    let card = |label: &str, value: i64, detail: String| Stat { label: label.into(), value: value.to_string().into(), detail: detail.into(), tone: 0 };
    vec![
        card("Servers online", c.online, format!("of {} Servers", c.servers)),
        card("Servers offline", c.offline, if c.offline > 0 { "Agents not reporting".into() } else { String::new() }),
        card("Alerts firing", c.firing, format!("{} critical", c.critical)),
        card("Warnings", c.warnings, String::new()),
        card("Image updates", c.image_updates, if c.failed_deployments > 0 { format!("{} failed deployments", c.failed_deployments) } else { String::new() }),
    ]
}

/// Draws the overview; returns the Needs Attention items shown, as indexes.
pub fn render(s: &AppState, infra: &Infra, admin: bool, now: i64) -> Vec<usize> {
    let o = &infra.overview;
    s.set_infra_on(true);
    s.set_list_main_title(SharedString::new());
    s.set_empty_title(SharedString::new());
    s.set_list_description_keep(true);
    s.set_list_description(
        if o.generated_at.is_empty() { "●  Live".to_string() } else { format!("●  Live · updated {}", freshness(&o.generated_at, now)) }.into(),
    );
    s.set_stats(ModelRc::new(VecModel::from(stats(infra))));
    let all = ALL.lock().map(|x| *x).unwrap_or(false);
    let n = if all { o.items.len() } else { o.items.len().min(SHOWN_ITEMS) };
    s.set_infra_items(ModelRc::new(VecModel::from(o.items[..n].iter().map(|i| item_row(i, now)).collect::<Vec<_>>())));
    s.set_infra_meta("Critical first, then newest".into());
    s.set_infra_more(
        if o.items.len() > SHOWN_ITEMS {
            if all {
                "Show Fewer".to_string()
            } else {
                format!("Show All {}", o.items.len())
            }
        } else {
            String::new()
        }
        .into(),
    );
    let urgent = o.items.iter().filter(|i| i.level != "info").count();
    s.set_infra_quiet(
        if o.items.is_empty() {
            "No firing alerts, threshold breaches, offline agents, waiting image updates or failed deployments on the Servers you can see."
        } else if urgent == 0 {
            " "
        } else {
            ""
        }
        .into(),
    );
    s.set_infra_unchecked(if o.unavailable.is_empty() { String::new() } else { format!("Not checked: {}", o.unavailable.join(", ")) }.into());
    let f = FILTER.lock().map(|x| *x).unwrap_or(0);
    let shown = filtered(&o.servers, f);
    if let Ok(mut l) = SHOWN.lock() {
        *l = shown.iter().map(|x| x.environment_id.clone()).collect();
    }
    s.set_infra_filter(f);
    s.set_infra_servers(ModelRc::new(VecModel::from(shown.iter().map(|x| card(x, admin, now)).collect::<Vec<_>>())));
    s.set_infra_usage(format!("Usage refreshes every {}s while this page is open", if o.live_seconds > 0 { o.live_seconds } else { 10 }).into());
    s.set_infra_servers_empty(
        if o.servers.is_empty() {
            "No Servers yet. Enroll a Server with the WeManageIt agent to see its CPU, memory and disk here."
        } else if shown.is_empty() {
            if f == 2 {
                "Every Server's agent is reporting."
            } else {
                "No Server needs attention."
            }
        } else {
            ""
        }
        .into(),
    );
    (0..n).collect()
}

/// Leaves the overview's own body.
pub fn clear(s: &AppState) {
    s.set_infra_on(false);
}

/// Alert thresholds for a Server, as the web's dialog.
pub fn thresholds_form(sv: &InfraServer) -> Form {
    let th = &sv.thresholds;
    let num = |key: &'static str, label: &str, v: f64| Field { required: true, ..Field::new(key, label, Kind::Number) }.value(&format!("{v}"));
    let fields = vec![
        num("cpuWarning", "CPU warning (%)", th.cpu_warning),
        num("cpuCritical", "CPU critical (%)", th.cpu_critical),
        num("memoryWarning", "Memory warning (%)", th.memory_warning),
        num("memoryCritical", "Memory critical (%)", th.memory_critical),
        num("diskWarning", "Disk warning (%)", th.disk_warning),
        num("diskCritical", "Disk critical (%)", th.disk_critical),
    ];
    let path = format!("/api/monitoring/{}/thresholds", crate::operations::catalog::urlencode(&sv.environment_id));
    let mut f = Form::new("infra-thresholds", &format!("Alert Thresholds · {}", sv.name), "PUT", path, fields);
    f.editing = false;
    f.base = json!({});
    f.submit = "Save Thresholds".into();
    f.done = format!("Thresholds saved for {}.", sv.name);
    f
}

/// The overview the web harness serves too (infra-demo.json), its
/// "ago:N" times made N seconds before `now`.
pub fn demo(now: i64) -> wmi_desktop_core::models::InfraOverview {
    let mut v: serde_json::Value = serde_json::from_str(include_str!("infra-demo.json")).unwrap_or_default();
    times(&mut v, now);
    serde_json::from_value(v).unwrap_or_default()
}

/// A shared fixture's "ago:N" strings as times N seconds before `now`.
pub fn times(v: &mut serde_json::Value, now: i64) {
    match v {
        serde_json::Value::String(s) if s.starts_with("ago:") => {
            let n: i64 = s[4..].parse().unwrap_or(0);
            *s = iso(now - n);
        }
        serde_json::Value::Array(a) => a.iter_mut().for_each(|x| times(x, now)),
        serde_json::Value::Object(o) => o.values_mut().for_each(|x| times(x, now)),
        _ => {}
    }
}

/// Unix seconds as RFC 3339 (UTC).
pub fn iso(t: i64) -> String {
    let day = crate::rows::date(t.div_euclid(86_400));
    let s = t.rem_euclid(86_400);
    format!("{day}T{:02}:{:02}:{:02}Z", s / 3600, s / 60 % 60, s % 60)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_as_the_web() {
        let now = 1_800_000_000;
        let o = demo(now);
        assert_eq!(o.servers.len(), 3);
        let backup = &o.servers[0];
        assert_eq!(health(backup), (3, "Critical"));
        assert_eq!(health(&o.servers[1]), (3, "Offline"));
        assert_eq!(health(&o.servers[2]), (2, "Warning"));
        let c = card(backup, true, now);
        assert_eq!(c.sub.as_str(), "Agent online · last report 4s ago");
        let m: Vec<MeterRow> = slint::Model::iter(&c.meters).collect();
        assert_eq!(m[0].shown.as_str(), "12%");
        assert_eq!(m[1].detail.as_str(), "3.1 GiB of 8.0 GiB");
        assert_eq!(m[2].shown.as_str(), "94%");
        assert_eq!(m[2].detail.as_str(), "1.7 TiB of 1.8 TiB");
        assert_eq!(c.sampled.as_str(), "Updated 4s ago");
        assert_eq!(card(&o.servers[1], true, now).sampled.as_str(), "Last values, 1 h ago");
        let i = item_row(&o.items[0], now);
        assert_eq!(i.line.as_str(), "Server · Above the 90% critical threshold");
        assert_eq!(i.age.as_str(), "1 hour ago");
        assert_eq!(i.incident.as_str(), "Incident #42");
        assert_eq!(item_row(&o.items[1], now).age.as_str(), "last seen 2 hours ago");
        assert_eq!(item_row(&o.items[2], now).line.as_str(), "Deployment · nas-01 · jellyfin exited with code 1");
        assert_eq!(filtered(&o.servers, 1).len(), 3);
        assert_eq!(filtered(&o.servers, 2).len(), 1);
        let f = thresholds_form(backup);
        assert_eq!(f.path, "/api/monitoring/e3/thresholds");
        assert_eq!(f.fields[5].value, "90");
    }
}
