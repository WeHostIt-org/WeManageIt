//! The workspace Overview as the web's (resources/Overview.tsx): what needs
//! action first, then where you were, then the estate's health. Every
//! number comes from a real source; a source that cannot be read says so
//! instead of reading as zero.

use std::collections::HashMap;
use std::sync::Mutex;

use slint::SharedString;
use wemanageit::{path, Client};
use wmi_desktop_core::models::{Attention, AttentionItem, EngineHealth, Environment, Summary};
use wmi_desktop_core::settings::Visit;

use crate::detail::{model, panel, plain, stat, table, text, tone_cell};
use crate::{AppState, DetailCell, DetailItem, DetailPanel, MetaPart};

/// What the Overview reads.
#[derive(Debug, Clone, Default)]
pub struct OverviewView {
    pub summary: Option<Summary>,
    pub attention: Option<Attention>,
    pub envs: Vec<Environment>,
    pub health: HashMap<String, EngineHealth>,
    /// Why an engine could not be reached, by environment.
    pub failures: HashMap<String, String>,
    /// A part that could not be read.
    pub error: String,
    /// How often the web checks engines (its refresh setting).
    pub refresh_seconds: i64,
}

static VIEW: Mutex<Option<OverviewView>> = Mutex::new(None);

pub fn view() -> OverviewView {
    VIEW.lock().ok().and_then(|v| v.clone()).unwrap_or_default()
}

pub fn keep(v: OverviewView) {
    if let Ok(mut s) = VIEW.lock() {
        *s = Some(v);
    }
}

/// Reads the summary, what needs attention, the environments and each
/// engine's health, as the web does.
pub async fn fetch(client: &Client) -> OverviewView {
    let (summary, attention, envs, settings) = tokio::join!(
        client.call_as::<Summary>("GET", "/api/summary", &[], None),
        client.call_as::<Attention>("GET", "/api/attention", &[], None),
        client.call_as::<Vec<Environment>>("GET", "/api/environments", &[], None),
        client.call("GET", "/api/settings", &[], None),
    );
    let mut error = String::new();
    let summary = summary.map_err(|e| error = e.to_string()).ok();
    let attention = attention.map_err(|e| error = e.to_string()).ok();
    let envs = envs.map_err(|e| error = e.to_string()).unwrap_or_default();
    let refresh_seconds = settings.ok().and_then(|v| v["refreshSeconds"].as_i64()).filter(|n| *n > 0).unwrap_or(15);
    let checks = envs.iter().filter(|e| e.kind != "kubernetes").map(|e| {
        let p = path("/api/environments/{id}/health", &[("id", &e.id)]);
        let id = e.id.clone();
        async move { (id, client.call_as::<EngineHealth>("GET", &p, &[], None).await) }
    });
    let mut health = HashMap::new();
    let mut failures = HashMap::new();
    for (id, answer) in futures_util::future::join_all(checks).await {
        match answer {
            Ok(h) => {
                health.insert(id, h);
            }
            Err(e) => {
                failures.insert(id, e.to_string());
            }
        }
    }
    OverviewView { summary, attention, envs, health, failures, error, refresh_seconds }
}

/// An engine's error as one readable line.
pub fn failure_summary(error: &str) -> String {
    let e = error.to_lowercase();
    let has = |words: &[&str]| words.iter().any(|w| e.contains(w));
    if has(&["connection refused", "actively refused", "connectex"]) {
        return "Connection refused".into();
    }
    if has(&["timeout", "timed out", "deadline exceeded"]) {
        return "Timed out".into();
    }
    if has(&["no such host", "lookup"]) {
        return "Host not found".into();
    }
    if has(&["x509", "certificate", "tls"]) {
        return "TLS certificate problem".into();
    }
    if has(&["forbidden", "unauthorized", "unauthorised", "401", "403"]) {
        return "Access denied".into();
    }
    if error.chars().count() > 80 {
        format!("{}…", error.chars().take(77).collect::<String>())
    } else {
        error.to_string()
    }
}

fn plural(n: usize, word: &str) -> String {
    format!("{n} {word}{}", if n == 1 { "" } else { "s" })
}

/// The environments that could not be reached, first in Needs Attention.
pub fn offline(v: &OverviewView) -> Vec<&Environment> {
    v.envs.iter().filter(|e| e.kind != "kubernetes" && v.failures.contains_key(&e.id)).collect()
}

/// What a Needs Attention line opens, in order: unreachable engines, then
/// the first twelve items.
pub enum Target<'a> {
    Engine(&'a Environment),
    Item(&'a AttentionItem),
}

pub fn targets(v: &OverviewView) -> Vec<Target<'_>> {
    let mut out: Vec<Target> = offline(v).into_iter().map(Target::Engine).collect();
    out.extend(v.attention.iter().flat_map(|a| a.items.iter().take(12)).map(Target::Item));
    out
}

fn icon_for(i: &AttentionItem) -> &'static str {
    match i.source.as_str() {
        "approval" => "badge-check",
        "vulnerabilities" => "shield-alert",
        "executions" => "history",
        "certificates" => "key-round",
        _ => match i.page.as_str() {
            "Monitoring" | "Servers" => "server",
            "Containers" => "box",
            "Compose stacks" => "layers",
            "Backups" => "database-backup",
            _ => "siren",
        },
    }
}

/// Draws the page: its heading, the estate summary, Needs Attention and
/// Continue Working side by side, and Estate Health.
pub fn draw(s: &AppState, v: &OverviewView, recent: &[Visit], admin: bool, now: i64) {
    s.set_list_crumbs(model(vec![]));
    s.set_list_title("Operations Overview".into());
    s.set_list_tag(SharedString::new());
    let mut meta = if v.envs.is_empty() { "No environments yet".to_string() } else { plural(v.envs.len(), "environment") };
    if let Some(a) = &v.attention {
        meta.push_str(&format!(" · updated {}", crate::infra::ago(&a.generated_at, now)));
    }
    let mut parts = vec![plain(&meta)];
    if !v.error.is_empty() {
        parts.push(MetaPart { text: format!("Part of the overview could not be loaded: {}", v.error).into(), tone: 2 });
    }
    s.set_list_meta(model(parts));
    s.set_list_header_actions(model(vec![crate::pages::action("overview-refresh", "Refresh", false, false)]));
    s.set_list_tabs(model(vec![]));

    let off = offline(v);
    let open = v.attention.as_ref().map(|a| a.items.len()).unwrap_or(0) + off.len();
    let connected = v.envs.iter().filter(|e| v.health.contains_key(&e.id)).count();
    let unreachable = v.envs.iter().filter(|e| v.failures.contains_key(&e.id)).count();
    let running: i64 = v.health.values().map(|h| h.running).sum();
    let total: i64 = v.health.values().map(|h| h.containers).sum();
    let critical = v.attention.as_ref().map(|a| a.items.iter().filter(|i| i.level == "critical").count()).unwrap_or(0);
    let approvals = v.attention.as_ref().map(|a| a.items.iter().filter(|i| i.source == "approval").count()).unwrap_or(0);
    let join = |parts: Vec<String>| parts.into_iter().filter(|p| !p.is_empty()).collect::<Vec<_>>().join(" · ");
    let checking = v.envs.len().saturating_sub(connected + unreachable);
    let mut stats = vec![
        stat(
            "Environments",
            v.envs.len().to_string(),
            if v.envs.is_empty() {
                "None connected yet".into()
            } else {
                join(vec![
                    format!("{connected} connected"),
                    if unreachable > 0 { format!("{unreachable} unreachable") } else { String::new() },
                    if checking > 0 { format!("{checking} checking") } else { String::new() },
                ])
            },
        ),
        stat(
            "Workloads",
            if connected > 0 { total.to_string() } else { "Unknown".into() },
            if connected > 0 {
                format!("{running} running · {} stopped{}", total - running, if unreachable > 0 { " · excludes unreachable engines" } else { "" })
            } else {
                "No engine is reporting".into()
            },
        ),
    ];
    stats.push(match v.summary.as_ref().and_then(|x| x.backups.as_ref()) {
        Some(b) => stat(
            "Backups",
            if b.policies > 0 { format!("{} {}", b.policies, if b.policies == 1 { "policy" } else { "policies" }) } else { "None".into() },
            if b.policies == 0 {
                "Nothing is protected yet".into()
            } else if b.attention > 0 {
                format!("{} need attention", b.attention)
            } else {
                "No policy needs attention".into()
            },
        ),
        None => match &v.summary {
            Some(x) => stat(
                "Servers",
                x.servers.total.to_string(),
                if x.servers.offline > 0 {
                    format!("{} offline", x.servers.offline)
                } else if x.servers.total > 0 {
                    "All online".into()
                } else {
                    "No agent-managed Servers".into()
                },
            ),
            None => stat("Servers", "…".into(), "Loading".into()),
        },
    });
    stats.push(stat(
        "Needs attention",
        if v.attention.is_some() { open.to_string() } else { "…".into() },
        if v.attention.is_some() {
            let s = join(vec![
                if critical > 0 { format!("{critical} critical") } else { String::new() },
                if !off.is_empty() { format!("{} unreachable", off.len()) } else { String::new() },
                if approvals > 0 { format!("{approvals} awaiting your answer") } else { String::new() },
            ]);
            if s.is_empty() {
                "Nothing open".into()
            } else {
                s
            }
        } else {
            "Loading".into()
        },
    ));
    s.set_stats(model(stats));

    // Needs Attention.
    let mut needs = panel("Needs Attention");
    match &v.attention {
        None => needs.note = "Loading what needs attention…".into(),
        Some(a) if open == 0 => {
            needs.quiet = "No issues requiring attention".into();
            needs.empty = format!(
                "Checked {}: no open warnings or critical alerts, approvals, actionable vulnerabilities{}.",
                crate::infra::ago(&a.generated_at, now),
                if admin { ", failed executions or expiring certificates" } else { "" }
            )
            .into();
        }
        Some(a) => {
            needs.meta = "Critical first, then newest".into();
            needs.item_button = "Review".into();
            let mut items: Vec<DetailItem> = off
                .iter()
                .map(|e| DetailItem {
                    icon: crate::nav::icon("server"),
                    title: format!("{} is unreachable", e.name).into(),
                    text: failure_summary(v.failures.get(&e.id).map(String::as_str).unwrap_or_default()).into(),
                    reason: "Engine not responding".into(),
                    tone: 2,
                    at: SharedString::new(),
                })
                .collect();
            items.extend(a.items.iter().take(12).map(|i| DetailItem {
                icon: crate::nav::icon(icon_for(i)),
                title: i.title.as_str().into(),
                text: [i.resource_name.as_str(), i.detail.as_str()].iter().filter(|x| !x.is_empty()).copied().collect::<Vec<_>>().join(" · ").into(),
                reason: i.reason.as_str().into(),
                tone: if i.level == "critical" { 2 } else { 1 },
                at: crate::infra::ago(&i.at, now).into(),
            }));
            needs.items = model(items);
            let mut notes = vec![];
            if a.items.len() > 12 {
                notes.push(plain(&format!("{} more are on their pages.", a.items.len() - 12)));
            }
            if !a.unavailable.is_empty() {
                notes.push(MetaPart { text: format!("Not checked: {}", a.unavailable.join(", ")).into(), tone: 0 });
            }
            needs.notes = model(notes);
        }
    }

    // Continue Working.
    let mut cont = panel("Continue Working");
    cont.meta = "In this app".into();
    if recent.is_empty() {
        cont.note = "Pages and resources you open appear here, so you can pick up where you left off.".into();
    } else {
        cont.items = model(
            recent
                .iter()
                .take(6)
                .map(|r| DetailItem {
                    title: r.title.as_str().into(),
                    text: [r.kind.clone(), r.context.clone(), crate::infra::ago(&crate::infra::iso(r.at), now)]
                        .into_iter()
                        .filter(|x| !x.is_empty())
                        .collect::<Vec<_>>()
                        .join(" · ")
                        .into(),
                    tone: -1,
                    ..Default::default()
                })
                .collect(),
        );
    }

    // Estate Health.
    let mut estate = panel("Estate Health");
    if v.envs.is_empty() {
        estate.empty_title = "Every Fleet Starts with One".into();
        estate.empty = "Add a local or remote Docker engine, an agent-managed Server or a Kubernetes cluster to start managing your workloads.".into();
    } else {
        estate.meta = format!("Engines checked every {}s", v.refresh_seconds).into();
        let rows = v
            .envs
            .iter()
            .map(|e| {
                let h = v.health.get(&e.id);
                let failure = v.failures.get(&e.id);
                let (state, tone) = if e.kind == "kubernetes" {
                    ("See cluster", 4)
                } else if h.is_some() {
                    ("Connected", 3)
                } else if failure.is_some() {
                    ("Unreachable", 2)
                } else {
                    ("Checking", 0)
                };
                let runtime = if e.kind == "kubernetes" {
                    "Kubernetes".to_string()
                } else if let Some(h) = h {
                    format!("Docker {}", h.version)
                } else if crate::detail::is_agent(e) {
                    "Agent".into()
                } else {
                    "Docker".into()
                };
                let tags = e.tags.as_ref().map(|t| t.join(", ")).filter(|t| !t.is_empty()).unwrap_or_else(|| "—".into());
                vec![
                    DetailCell {
                        text: e.name.as_str().into(),
                        sub: failure.map(|f| failure_summary(f)).unwrap_or_default().into(),
                        link: true,
                        tone: -1,
                        ..Default::default()
                    },
                    tone_cell(state, tone),
                    text(&h.map(|h| format!("{} running of {}", h.running, h.containers)).unwrap_or_else(|| "Unknown".into())),
                    text(&runtime),
                    text(&tags),
                ]
            })
            .collect();
        table(&mut estate, &["Resource", "State", "Workloads", "Runtime", "Tags"], &[1.0, 1.2, 1.4, 1.2, 0.6], rows);
    }

    s.set_detail_left(needs);
    s.set_detail_right(cont);
    s.set_detail_panels(model(vec![estate]));
    s.set_detail_after(model(Vec::<DetailPanel>::new()));
    s.set_detail_on(true);
}

/// The shared fixture the web harness serves too (overview-demo.json).
pub fn demo(now: i64) -> (OverviewView, Vec<Visit>) {
    let mut v: serde_json::Value = serde_json::from_str(include_str!("overview-demo.json")).unwrap_or_default();
    crate::infra::times(&mut v, now);
    let detail: serde_json::Value = serde_json::from_str(include_str!("detail-demo.json")).unwrap_or_default();
    let mut health: HashMap<String, EngineHealth> = serde_json::from_value(v["health"].clone()).unwrap_or_default();
    if let Ok(h) = serde_json::from_value(detail["health"].clone()) {
        health.insert("e1".into(), h);
    }
    let recent = v["recent"]
        .as_array()
        .into_iter()
        .flatten()
        .map(|r| {
            let hash = r["hash"].as_str().unwrap_or_default().to_string();
            let page = crate::nav::ITEMS.iter().find(|it| it.page == hash);
            Visit {
                title: page.map(|p| p.label.to_string()).unwrap_or_else(|| r["title"].as_str().unwrap_or_default().to_string()),
                kind: page.map(|p| p.area_name().to_string()).unwrap_or_else(|| r["kind"].as_str().unwrap_or_default().to_string()),
                context: r["context"].as_str().unwrap_or_default().to_string(),
                at: now - r["ago"].as_i64().unwrap_or(0),
                hash,
            }
        })
        .collect();
    (
        OverviewView {
            summary: serde_json::from_value(v["summary"].clone()).ok(),
            attention: serde_json::from_value(v["attention"].clone()).ok(),
            envs: serde_json::from_value(v["environments"].clone()).unwrap_or_default(),
            health,
            refresh_seconds: 15,
            ..Default::default()
        },
        recent,
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_as_the_web() {
        assert_eq!(failure_summary("dial tcp 10.0.0.9:2376: connect: connection refused"), "Connection refused");
        assert_eq!(failure_summary("x509: certificate signed by unknown authority"), "TLS certificate problem");
        let (v, recent) = demo(1_800_000_000);
        assert_eq!(targets(&v).len(), 5);
        assert_eq!(recent.len(), 4);
        assert_eq!(recent[2].kind, "Backup & Recovery");
    }
}
