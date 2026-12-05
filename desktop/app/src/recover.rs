//! WeRecoverIt's Servers (the backup edition), as the web's
//! (agents/ServerCard, RecoverServer and serverBackup): each card has its
//! connection and backup badges, the connection rows and a Backups block
//! with Back Up Now; a Server's page is its backups, recovery points,
//! policies, read-only agent options, and connection and trust. Every
//! other edition keeps the full Servers page (servers.rs, detail.rs).
//! The backup routes are for administrators, so only they see backups.

use std::sync::Mutex;

use serde_json::{json, Value};
use slint::{ModelRc, SharedString, VecModel};
use wemanageit::{path, Client};
use wmi_desktop_core::models::{Agent, BackupRetention, ServerBackup, ServerPolicy, ServerRun, ServerSource};

use crate::detail::{model, panel, plain, strings, table, text, tone_cell};
use crate::rows::{cell, row};
use crate::servers::{act, fold, stamp, wrap, LINE, VALUE};
use crate::{AppState, CardButtons, DetailCell, DetailFact, DetailPanel, MetaPart, Stat, TableRow};

/// Whether the Servers page is WeRecoverIt's: the backup edition only.
pub fn reduced() -> bool {
    crate::nav::edition_id() == "backup"
}

/// The backup badge: its words and Tag tone (0 neutral, 1 good, 2 warning,
/// 3 bad).
pub fn badge(status: &str) -> (&'static str, i32) {
    match status {
        "unprotected" => ("Not Backed Up", 0),
        "never" => ("Not Backed Up Yet", 0),
        "failed" => ("Backup Failed", 3),
        "partial" => ("Backup Partly Failed", 2),
        "running" => ("Backing Up", 0),
        "overdue" => ("Backup Overdue", 2),
        "protected" => ("Protected", 1),
        _ => ("Backup Unknown", 0),
    }
}

/// A Tag tone as a Status level (0 info, 1 warning, 2 bad, 3 good,
/// 4 neutral), for a heading's line and a table's cells.
fn status_tone(tag: i32) -> i32 {
    match tag {
        1 => 3,
        2 => 1,
        3 => 2,
        _ => 4,
    }
}

fn plural(n: usize, one: &str, many: &str) -> String {
    format!("{n} {}", if n == 1 { one } else { many })
}

fn enabled(b: &ServerBackup) -> Vec<&ServerPolicy> {
    b.policies.iter().filter(|p| p.enabled).collect()
}

/// `1 policy` or `3 policies`: the enabled ones.
pub fn policy_count(b: &ServerBackup) -> String {
    plural(enabled(b).len(), "policy", "policies")
}

/// The web's toLocaleString, in this computer's time zone.
fn when(t: &str) -> String {
    stamp(t)
}

fn minutes(r: &ServerRun) -> i64 {
    let (Some(start), Some(end)) = (crate::operations::secs(&r.started_at), r.finished_at.as_deref().and_then(crate::operations::secs)) else { return 0 };
    ((end - start) as f64 / 60.0).round().max(1.0) as i64
}

/// How the last run went, as the web's lastRunText.
pub fn last_run_text(r: &ServerRun) -> String {
    let at = when(r.finished_at.as_deref().unwrap_or(&r.started_at));
    let error = if r.error.is_empty() { String::new() } else { format!(": {}", r.error) };
    match r.status.as_str() {
        "succeeded" => format!("{at}, succeeded ({} min)", minutes(r)),
        "running" => format!("Started {}, running", when(&r.started_at)),
        "partial" => format!("{at}, partly failed{error}"),
        _ => format!("{at}, failed{error}"),
    }
}

/// When it backs up next, as the web's nextText.
pub fn next_text(b: &ServerBackup, online: bool) -> String {
    if !online {
        "Waiting for the Server to connect".into()
    } else if enabled(b).is_empty() {
        "No policy backs it up".into()
    } else {
        b.next_run.as_deref().map(when).unwrap_or_else(|| "Not scheduled; run it from Back Up Now".into())
    }
}

fn source_text(s: &ServerSource) -> String {
    match s.kind.as_str() {
        "path" => format!("Paths {}", s.paths.as_deref().unwrap_or_default().join(", ")),
        "volume" => format!("Volume {}", s.volume),
        "volumes" => "Every Docker volume".into(),
        "command" => "Command output".into(),
        "container" => format!("Container {}", s.container),
        "machine" if s.mode == "block" => "Whole-disk image".into(),
        "machine" => "Machine image".into(),
        k => k.to_string(),
    }
}

fn retention_text(r: Option<&BackupRetention>) -> String {
    let kept: Vec<String> = r
        .map(|r| {
            [("last", r.last), ("hourly", r.hourly), ("daily", r.daily), ("weekly", r.weekly), ("monthly", r.monthly), ("yearly", r.yearly)]
                .iter()
                .filter(|(_, n)| *n > 0)
                .map(|(k, n)| format!("{n} {k}"))
                .collect()
        })
        .unwrap_or_default();
    if kept.is_empty() {
        "keep everything".into()
    } else {
        format!("keep {}", kept.join(", "))
    }
}

/// A policy in a line: its sources, schedule, what it keeps and where.
pub fn policy_text(p: &ServerPolicy) -> String {
    [
        p.sources.iter().map(source_text).collect::<Vec<_>>().join("; "),
        if p.schedule.is_empty() { "manual only".into() } else { format!("{} ({})", p.schedule, p.timezone) },
        retention_text(p.retention.as_ref()),
        p.destinations.iter().map(|d| d.name.as_str()).collect::<Vec<_>>().join(", "),
    ]
    .into_iter()
    .filter(|x| !x.is_empty())
    .collect::<Vec<_>>()
    .join(" · ")
}

pub fn failing(b: Option<&ServerBackup>) -> bool {
    b.is_some_and(|b| b.status == "failed" || b.status == "partial")
}

pub fn can_back_up_now(a: &Agent, b: Option<&ServerBackup>) -> bool {
    a.online && a.approved && !a.revoked && b.is_some_and(|b| !enabled(b).is_empty())
}

pub fn can_wake(a: &Agent) -> bool {
    a.mode == "async" && (a.asleep || !a.online) && !a.revoked
}

/// The run View Failure opens: the last run's execution, when it failed.
pub fn failed_job(b: Option<&ServerBackup>) -> Option<String> {
    b.filter(|b| failing(Some(b))).and_then(|b| b.last_run.as_ref()).map(|r| r.job_id.clone()).filter(|j| !j.is_empty())
}

fn run_label(status: &str) -> String {
    match status {
        "succeeded" => "Succeeded",
        "partial" => "Partly Failed",
        "failed" => "Failed",
        "interrupted" => "Interrupted",
        "cancelled" => "Cancelled",
        "running" => "Running",
        s => s,
    }
    .to_string()
}

/// A run's Status level: good, warning, bad or neutral.
fn run_tone(status: &str) -> i32 {
    match status {
        "succeeded" => 3,
        "partial" => 1,
        "failed" | "interrupted" | "cancelled" => 2,
        _ => 4,
    }
}

/// Back Up Now's notice: `db-01: 2 backups queued. Executions shows their
/// progress.`, with `name` empty on the Server's own page.
pub fn queued(name: &str, answer: &Value) -> String {
    let n = answer["jobs"].as_array().map_or(0, Vec::len);
    let running: Vec<&str> = answer["running"].as_array().into_iter().flatten().filter_map(Value::as_str).collect();
    let head = format!("{}{n} backup{} queued", if name.is_empty() { String::new() } else { format!("{name}: ") }, if n == 1 { "" } else { "s" });
    if running.is_empty() {
        format!("{head}. Executions shows their progress.")
    } else {
        format!("{head}; already running: {}.", running.join(", "))
    }
}

// ---- The list ----

/// What the Servers page read for backups: one per agent Server, by
/// Server ID. None when not read (another edition, or not an
/// administrator).
static BACKUPS: Mutex<Option<Vec<ServerBackup>>> = Mutex::new(None);

pub fn keep_list(list: Option<Vec<ServerBackup>>) {
    if let Ok(mut b) = BACKUPS.lock() {
        *b = list;
    }
}

pub fn list() -> Option<Vec<ServerBackup>> {
    BACKUPS.lock().ok().and_then(|b| b.clone())
}

pub fn of<'a>(list: Option<&'a [ServerBackup]>, id: &str) -> Option<&'a ServerBackup> {
    list.and_then(|l| l.iter().find(|b| b.environment_id == id))
}

/// Every Server's backups, for administrators of WeRecoverIt.
pub async fn fetch_list(client: &Client) -> Option<Vec<ServerBackup>> {
    client.call_as::<Option<Vec<ServerBackup>>>("GET", "/api/backup-servers", &[], None).await.ok().map(Option::unwrap_or_default)
}

/// The fleet summary with Backup Failing (administrators).
pub fn stats(agents: &[Agent], backups: Option<&[ServerBackup]>) -> ModelRc<Stat> {
    let stat = |label: &str, n: usize| Stat { label: label.into(), value: n.to_string().into(), detail: SharedString::new(), tone: 0 };
    let on = agents.iter().filter(|a| a.online).count();
    let off = agents.iter().filter(|a| !a.online && !a.revoked).count();
    let rev = agents.iter().filter(|a| a.revoked).count();
    let mut out = vec![stat("Online", on), stat("Offline", off), stat("Revoked", rev)];
    if backups.is_some() {
        out.push(stat("Backup Failing", agents.iter().filter(|a| !a.revoked && failing(of(backups, &a.id))).count()));
    }
    ModelRc::new(VecModel::from(out))
}

/// Characters of a value in the Backups block (narrower than the card's)
/// and of its sentences.
const BLOCK_VALUE: usize = VALUE - 3;
const BLOCK_LINE: usize = LINE - 4;

/// A Server's card: the name as a link (tone 60), its connection and
/// backup badges (sub "badge"), its tags, the connection rows kept, then
/// the Backups block (tones 54 to 57) for administrators.
pub fn card(a: &Agent, b: Option<&ServerBackup>, admin: bool) -> TableRow {
    let (badge_text, tone) = crate::servers::state(a);
    let mut cells = vec![cell(a.name.as_str(), "server", 60), cell(badge_text, "", tone)];
    if let Some(b) = b.filter(|_| a.approved && !a.revoked) {
        let (t, tn) = badge(&b.status);
        cells.push(cell(t, "badge", tn));
    }
    cells.extend(a.tags.iter().flatten().map(|t| cell(t.as_str(), "", 50)));
    cells.extend(crate::servers::details(a).into_iter().filter(|(l, _)| !matches!(*l, "Runs" | "Last snapshot")).map(|(l, v)| cell(fold(&v, VALUE), l, 51)));
    if admin && !a.revoked {
        cells.push(cell("Backups", "", 54));
        match b {
            None => cells.push(cell(fold("Backup state is not available.", BLOCK_LINE), "", 56)),
            Some(b) if enabled(b).is_empty() => {
                let first = if b.last_success.is_some() { "No enabled policy backs it up now." } else { "Not backed up yet. No policy covers this Server." };
                let then = if a.approved { "Add it to a policy on the Backups page." } else { "After approval, add it to a policy on the Backups page." };
                cells.push(cell(fold(&format!("{first} {then}"), BLOCK_LINE), "", 56));
            }
            Some(b) => {
                let mut rows = vec![("Last backup", b.last_run.as_ref().map(last_run_text).unwrap_or_else(|| "None yet".into()))];
                if let (Some(r), Some(ok)) = (&b.last_run, &b.last_success) {
                    if r.status != "succeeded" {
                        rows.push(("Last success", crate::infra::ago(ok, crate::operations::now())));
                    }
                }
                rows.push(("Next backup", next_text(b, a.online)));
                rows.push(("Policies", policy_count(b)));
                if let (true, Some(newest)) = (b.recovery_points > 0, &b.newest_point) {
                    rows.push(("Recovery points", format!("{}, newest {}", b.recovery_points, when(newest))));
                }
                cells.extend(rows.into_iter().map(|(l, v)| cell(fold(&v, BLOCK_VALUE), l, 55)));
            }
        }
        cells.push(cell("", "", 57));
    }
    row(&a.id, cells)
}

/// The cards in rows of three, each with room after its rows so every
/// footer in a grid row starts at the same line (servers::cards).
pub fn cards(agents: &[&Agent], backups: Option<&[ServerBackup]>, admin: bool) -> Vec<TableRow> {
    crate::servers::even(agents.iter().map(|a| card(a, of(backups, &a.id), admin)).collect())
}

/// A card's buttons, as the web's ServerCard in WeRecoverIt: Approve or
/// Back Up Now, View Failure, then Edit, Change Agent Options, Wake and
/// Revoke; none for others than administrators.
pub fn buttons(a: &Agent, b: Option<&ServerBackup>, admin: bool) -> CardButtons {
    let mut items = vec![];
    if admin {
        if !a.approved && !a.revoked {
            items.push(act("srv-approve", "Approve", true));
        }
        if can_back_up_now(a, b) {
            items.push(act("srv-backup", "Back Up Now", true));
        }
        if failed_job(b).is_some() {
            items.push(act("srv-failure", "View Failure", false));
        }
        items.push(act("srv-edit", "@edit", false));
        if !a.revoked && !a.recovery {
            items.push(act("srv-opts", "Change Agent Options", false));
        }
        if can_wake(a) {
            items.push(act("srv-wake", "Wake", false));
        }
        if !a.revoked {
            items.push(act("srv-revoke", "Revoke", false));
        }
    }
    let starts = wrap(&items);
    CardButtons { items: ModelRc::new(VecModel::from(items)), starts: ModelRc::new(VecModel::from(starts)) }
}

// ---- A Server's page ----

/// A Server's page in WeRecoverIt: its agent and, for administrators,
/// its backups with the recovery points.
#[derive(Debug, Clone, Default)]
pub struct View {
    pub id: String,
    pub name: String,
    pub agent: Option<Agent>,
    pub backup: Option<ServerBackup>,
    /// Why its backups could not be read, if they could not.
    pub error: String,
    pub loaded: bool,
    /// The agent Servers a recovery point can be restored through.
    pub servers: Vec<(String, String)>,
}

static VIEW: Mutex<Option<View>> = Mutex::new(None);

pub fn keep(v: View) {
    if let Ok(mut s) = VIEW.lock() {
        *s = Some(v);
    }
}

/// The page as last read, or just its Server before then.
pub fn view(id: &str, name: &str) -> View {
    VIEW.lock().ok().and_then(|v| v.clone()).filter(|v| v.id == id).unwrap_or_else(|| View { id: id.into(), name: name.into(), ..Default::default() })
}

pub async fn fetch(client: &Client, id: &str, name: &str, admin: bool) -> View {
    let detail = path("/api/backup-servers/{id}", &[("id", id)]);
    let (agents, backup) = tokio::join!(client.call_as::<Option<Vec<Agent>>>("GET", "/api/agents", &[], None), async {
        if admin {
            Some(client.call_as::<ServerBackup>("GET", &detail, &[], None).await)
        } else {
            None
        }
    });
    let agents = agents.ok().flatten().unwrap_or_default();
    let (backup, error) = match backup {
        Some(Ok(b)) => (Some(b), String::new()),
        Some(Err(e)) => (None, crate::pages::explain(&e)),
        None => (None, String::new()),
    };
    View {
        id: id.into(),
        name: name.into(),
        agent: agents.iter().find(|a| a.id == id).cloned(),
        backup,
        error,
        loaded: true,
        servers: agents.iter().filter(|a| a.kind != "kubernetes" && !a.revoked).map(|a| (a.id.clone(), a.name.clone())).collect(),
    }
}

/// The page's heading: its name, both badges and a line of facts, with
/// Back Up Now, Edit and Revoke for administrators; one Overview tab and
/// no metric strip.
pub fn header(s: &AppState, v: &View, admin: bool, now: i64) {
    let name = v.agent.as_ref().map_or(v.name.as_str(), |a| a.name.as_str());
    s.set_list_crumbs(strings(&["Infrastructure", "Servers", name]));
    s.set_list_title(name.into());
    s.set_list_tag(SharedString::new());
    let mut meta = vec![];
    match &v.agent {
        Some(a) => {
            let (t, tone) = crate::servers::state(a);
            meta.push(MetaPart { text: t.into(), tone: status_tone(tone) });
            if let Some(b) = v.backup.as_ref().filter(|_| a.approved && !a.revoked) {
                let (t, tone) = badge(&b.status);
                meta.push(MetaPart { text: t.into(), tone: status_tone(tone) });
            }
            let tags = a.tags.clone().unwrap_or_default();
            let mut line = if tags.is_empty() { String::new() } else { format!("{} · ", tags.join(" · ")) };
            line += if a.mode == "async" { "Async" } else { "Standard" };
            line += " connection";
            if !a.last_seen.is_empty() {
                line += &format!(" · last connected {}", crate::infra::ago(&a.last_seen, now));
            }
            if !a.certificate_expires.is_empty() {
                line += &format!(" · certificate expires {}", crate::servers::day(&a.certificate_expires));
            }
            meta.push(plain(&line));
        }
        None => meta.push(MetaPart { text: "Unknown".into(), tone: 4 }),
    }
    s.set_list_meta(model(meta));
    let mut actions = vec![];
    if let (true, Some(a)) = (admin, &v.agent) {
        if can_back_up_now(a, v.backup.as_ref()) {
            actions.push(crate::pages::action("server-backup", "Back Up Now", true, false));
        }
        actions.push(crate::pages::action("server-edit", "@edit", false, false));
        if !a.revoked {
            actions.push(crate::pages::action("server-revoke", "Revoke", false, false));
        }
    }
    s.set_list_header_actions(model(actions));
    s.set_stats(ModelRc::default());
    s.set_list_tabs(strings(&["Overview"]));
    s.set_list_tab_counts(ModelRc::default());
}

fn fact(label: &str, value: String) -> DetailFact {
    DetailFact { label: label.into(), value: value.into(), mono: false }
}

/// The agent options a backup Server may run with: (id, name, about).
const OPTIONS: [(&str, &str, &str); 3] = [
    ("backups", "Backups", "Back up folders and Docker volumes with restic, to repositories set in WeManageIt."),
    ("machine-backups", "Machine Images", "Image every file system or whole disk, with the disk layout for bare-metal restores. Includes Backups."),
    ("backup-commands", "Backup Commands", "Run backup hooks, database dumps and recovery checks as the agent's user. Includes Backups."),
];

/// The panels: Backup Summary, Recovery Points and Policies Covering This
/// Server (administrators), Agent Options and Connection And Trust.
pub fn overview(s: &AppState, v: &View, admin: bool, now: i64) {
    let mut summary = panel("Backup Summary");
    let mut panels = vec![];
    let mut right = DetailPanel::default();
    if !admin {
        summary.note = "An administrator sees this Server\u{2019}s backups here.".into();
    } else if let Some(b) = &v.backup {
        let last = b.last_run.as_ref();
        summary.facts = model(vec![
            fact(
                "Last Backup",
                match last {
                    // The web's value and detail: one line, so the detail
                    // alone, which already says how it ended.
                    Some(r) => last_run_text(r),
                    None => "Not backed up yet".into(),
                },
            ),
            fact("Last Success", b.last_success.as_deref().map(|t| crate::infra::ago(t, now)).unwrap_or_else(|| "Never".into())),
            fact("Next Backup", next_text(b, v.agent.as_ref().is_some_and(|a| a.online))),
            fact("Recovery Points", b.recovery_points.to_string()),
        ]);
        let mut notes = vec![];
        if enabled(b).is_empty() {
            notes.push(plain("No policy covers this Server. Add it to a policy on the Backups page."));
        }
        if let (true, Some(r)) = (failing(Some(b)), last) {
            notes.push(MetaPart { text: if b.status == "partial" { "The Last Backup Partly Failed" } else { "The Last Backup Failed" }.into(), tone: 2 });
            let error = if r.error.is_empty() { String::new() } else { format!(": {}", r.error) };
            notes.push(plain(&format!("{}{error}. Fix the cause, then run Back Up Now.", r.policy)));
            let mut buttons = vec![];
            if failed_job(Some(b)).is_some() {
                buttons.push("View Failure");
            }
            buttons.push("Open Repository");
            summary.buttons = strings(&buttons);
        }
        summary.notes = model(notes);

        let mut points = panel("Recovery Points");
        if b.points.is_empty() {
            points.empty = "No recovery points yet.".into();
        } else {
            let rows = b
                .points
                .iter()
                .map(|p| {
                    vec![
                        text(&when(&p.time)),
                        text(&p.policy),
                        text(&p.repository),
                        text(&crate::detail::bytes(p.bytes)),
                        if p.repository_id.is_empty() { text("") } else { DetailCell { text: "Restore".into(), link: true, tone: -1, ..Default::default() } },
                    ]
                })
                .collect();
            table(&mut points, &["Taken", "Policy", "Repository", "Size", ""], &[1.6, 1.2, 1.2, 0.8, 0.7], rows);
        }
        let mut policies = panel("Policies Covering This Server");
        policies.buttons = strings(&["Add To A Policy"]);
        if b.policies.is_empty() {
            policies.empty = "No policy backs up this Server.".into();
        } else {
            let rows = b
                .policies
                .iter()
                .map(|p| {
                    let state = if !p.enabled {
                        tone_cell("Disabled", 4)
                    } else {
                        p.last_run.as_ref().map(|r| tone_cell(&run_label(&r.status), run_tone(&r.status))).unwrap_or_else(|| text(""))
                    };
                    vec![DetailCell { text: p.name.as_str().into(), sub: policy_text(p).into(), tone: -1, ..Default::default() }, state]
                })
                .collect();
            table(&mut policies, &["Policy", "Last Run"], &[3.0, 1.0], rows);
        }
        panels.push(points);
        panels.push(policies);
    } else if !v.error.is_empty() {
        summary.note = v.error.as_str().into();
    } else if v.loaded {
        summary.note = "Backup state is not available.".into();
    } else {
        summary.note = "Loading backups…".into();
    }
    if let Some(a) = &v.agent {
        let mut opts = panel("Agent Options");
        opts.note = "What this Server\u{2019}s agent may do for backups. They are switched on from the Server; Change Agent Options writes the command.".into();
        if admin && !a.revoked && !a.recovery {
            opts.buttons = strings(&["Change Agent Options"]);
        }
        let rows = OPTIONS
            .iter()
            .map(|(id, name, about)| {
                let on = a.options.as_ref().map(|o| o.iter().any(|x| x == id));
                let state = match on {
                    None => tone_cell("Unknown", 4),
                    Some(true) => tone_cell("On", 3),
                    Some(false) => tone_cell("Off", 4),
                };
                vec![DetailCell { text: (*name).into(), sub: (*about).into(), tone: -1, ..Default::default() }, state]
            })
            .collect();
        table(&mut opts, &["Option", "State"], &[3.0, 1.0], rows);
        let mut trust = panel("Connection And Trust");
        let mut facts = vec![fact(
            "Connection",
            if a.mode == "async" {
                format!("Async, checks in every {}", crate::servers::every(a.checkin_seconds))
            } else {
                "Standard, always connected".into()
            },
        )];
        if !a.transport.is_empty() {
            facts.push(fact(
                "Reaches Core over",
                format!("{}{}", crate::servers::transport(&a.transport), if a.require_mtls { " · mutual TLS required" } else { "" }),
            ));
        }
        if let Some(m) = crate::servers::trust_mode(&a.trust_mode) {
            facts.push(fact("Trusts for Core", m.into()));
        }
        trust.facts = model(facts);
        let mut notes = vec![];
        match &a.trust_problem {
            Some(p) => {
                notes.push(MetaPart { text: "Agent Can\u{2019}t Verify Core\u{2019}s Certificate".into(), tone: 2 });
                notes.push(plain(&format!(
                    "Core\u{2019}s certificate is issued by {}, which this agent does not trust (reported {}). Settings → Security → Agent Trust says how to fix it.",
                    p.issuer,
                    crate::infra::ago(&p.at, now)
                )));
            }
            None => notes.push(plain("No trust problems.")),
        }
        if !a.approved {
            notes.push(plain("Waiting for approval: only read requests reach it until an administrator approves it on the Servers page."));
        }
        trust.notes = model(notes);
        panels.push(opts);
        right = trust;
    }
    s.set_detail_left(summary);
    s.set_detail_right(right);
    s.set_detail_panels(model(panels));
    s.set_detail_on(true);
}

/// A recovery point as Restore's form reads a snapshot.
pub fn point_json(v: &View, i: usize) -> Option<Value> {
    let p = v.backup.as_ref()?.points.get(i)?;
    if p.repository_id.is_empty() {
        return None;
    }
    Some(json!({
        "id": p.id, "snapshot": p.snapshot, "time": p.time, "host": p.host, "paths": p.paths, "bytes": p.bytes,
        "repositoryId": p.repository_id, "repositoryName": p.repository, "policyId": p.policy_id, "policyName": p.policy,
    }))
}

// ---- Create Onboarding Key ----

/// What Save Your Onboarding Key says in WeRecoverIt: where the key goes,
/// and how to start the agent with the backup flag for this Core.
pub fn key_note(origin: &str) -> String {
    format!(
        "This key is shown once. Store it securely and place it in /etc/wemanageit/enrollment.key on each Server, readable only by the agent service user.\n\n\
         Install the Linux agent, then start it with your Core HTTPS address and the backup flag:\n\n\
         wemanageit-agent -core {origin} -backups\n\n\
         -backups lets the agent run backups and restores. Add -machine-backups as well if you want machine images. Without these flags the Server enrols but cannot be backed up.\n\n\
         After enrolment, the agent uses its own certificate. Keep its identity file across restarts.\n\n\
         For intermittent or outbound-only links, add -async -checkin 5m: the Server checks in on a timer and connects live only when there is work, such as a scheduled backup."
    )
}

// ---- The demo ----

/// Sample backups for the Servers in servers-demo.json (e1 protected, e2
/// failed, e3 never run), as the web harness's.
pub fn demo_list(now: i64) -> Vec<ServerBackup> {
    let at = |ago: i64| crate::infra::iso(now - ago);
    let policy = |id: &str, name: &str, last: Option<Value>| {
        json!({"id": id, "name": name, "enabled": true, "sources": [{"name": "app", "kind": "path", "paths": ["/srv/app"]}, {"name": "volumes", "kind": "volumes"}],
            "schedule": "0 1 * * *", "timezone": "UTC", "nextRun": at(-6 * 3600), "retention": {"daily": 14, "weekly": 8},
            "destinations": [{"repositoryId": "r1", "name": "offsite-a"}], "lastRun": last, "lastSuccess": at(26 * 3600)})
    };
    let ok = json!({"policyId": "p1", "policy": "Nightly", "status": "succeeded", "error": "", "jobId": "j1", "startedAt": at(5 * 3600 + 240), "finishedAt": at(5 * 3600)});
    let bad = json!({"policyId": "p1", "policy": "Nightly", "status": "failed", "error": "repository is locked", "jobId": "j2", "startedAt": at(4 * 3600 + 60), "finishedAt": at(4 * 3600)});
    let list = json!([
        {"environmentId": "e1", "server": "nas-01", "status": "protected", "lastRun": ok, "lastSuccess": at(5 * 3600), "nextRun": at(-6 * 3600),
         "policies": [policy("p1", "Nightly", Some(ok.clone()))], "recoveryPoints": 14, "newestPoint": at(5 * 3600), "staleHours": 48,
         "points": [
            {"id": "s1", "snapshot": "9f2c41ab77", "time": at(5 * 3600), "policyId": "p1", "policy": "Nightly", "repositoryId": "r1", "repository": "offsite-a", "host": "nas-01", "paths": ["/srv/app"], "bytes": 23_622_320_128_i64},
            {"id": "s2", "snapshot": "1b07d3e4c2", "time": at(29 * 3600), "policyId": "p1", "policy": "Nightly", "repositoryId": "r1", "repository": "offsite-a", "host": "nas-01", "paths": ["/srv/app"], "bytes": 23_404_216_320_i64}
         ]},
        {"environmentId": "e2", "server": "media-02", "status": "failed", "lastRun": bad, "lastSuccess": at(28 * 3600), "nextRun": at(-6 * 3600),
         "policies": [policy("p1", "Nightly", Some(bad.clone())), {"id": "p2", "name": "Weekly Images", "enabled": false, "sources": [{"name": "disk", "kind": "machine", "mode": "block"}], "schedule": "", "timezone": "UTC", "destinations": [], "retention": null}],
         "recoveryPoints": 6, "newestPoint": at(28 * 3600), "staleHours": 48, "points": []},
        {"environmentId": "e3", "server": "edge-ber-1", "status": "unprotected", "lastRun": null, "lastSuccess": null, "nextRun": null, "policies": [], "recoveryPoints": 0, "newestPoint": null, "staleHours": 48, "points": []}
    ]);
    serde_json::from_value(list).unwrap_or_default()
}

/// `--demo shell|server --edition backup`: the Servers page or nas-01's
/// page with sample backups. False for other pages.
pub fn demo(s: &AppState, which: &str) -> bool {
    let now = crate::operations::now();
    let v: Value = serde_json::from_str(include_str!("servers-demo.json")).unwrap_or_default();
    let agents: Vec<Agent> = serde_json::from_value(v["agents"].clone()).unwrap_or_default();
    let list = demo_list(now);
    match which {
        "shell" => {
            s.set_list_title("Your Servers".into());
            s.set_list_description("Connect Linux Servers through an outbound agent so they can be backed up and restored.".into());
            s.set_stats(stats(&agents, Some(&list)));
            let shown: Vec<&Agent> = agents.iter().collect();
            s.set_list_rows(crate::rows::model(cards(&shown, Some(&list), true)));
            s.set_list_card_buttons(ModelRc::new(VecModel::from(agents.iter().map(|a| buttons(a, of(Some(&list), &a.id), true)).collect::<Vec<_>>())));
            let fleet = crate::servers::Fleet { agents: agents.clone(), keys: serde_json::from_value(v["keys"].clone()).ok(), ssh: None };
            s.set_list_sections(crate::servers::sections(&fleet));
            true
        }
        "server" => {
            let Some(a) = agents.first().cloned() else { return false };
            let view = View {
                id: a.id.clone(),
                name: a.name.clone(),
                backup: list.into_iter().next(),
                agent: Some(Agent { options: Some(vec!["backups".into()]), ..a }),
                loaded: true,
                ..Default::default()
            };
            s.set_list_cards(true);
            s.set_list_filter_off(true);
            s.set_list_rows(ModelRc::default());
            header(s, &view, true, now);
            s.set_list_tab(0);
            overview(s, &view, true, now);
            s.set_detail_after(ModelRc::default());
            s.set_list_hint("Back Up Now queues every enabled policy that backs this Server up".into());
            true
        }
        _ => false,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use slint::Model as _;

    fn agent() -> Agent {
        serde_json::from_value(json!({"id": "e1", "name": "nas-01", "online": true, "kind": "docker", "mode": "standard", "transport": "mtls", "certificateExpires": "2027-02-01T12:00:00Z", "lastSeen": "2026-11-20T04:41:00Z"})).unwrap()
    }

    #[test]
    fn cards_read_as_werecoverit() {
        let now = 1_800_000_000;
        let list = demo_list(now);
        let a = agent();
        let r = card(&a, of(Some(&list), "e1"), true);
        let texts: Vec<(String, String, i32)> = r.cells.iter().map(|c| (c.text.to_string(), c.sub.to_string(), c.tone)).collect();
        assert!(texts.contains(&("Protected".into(), "badge".into(), 1)));
        assert!(!texts.iter().any(|t| t.1 == "Runs"), "no Runs row: {texts:?}");
        assert!(texts.iter().any(|t| t.1 == "Policies" && t.0 == "1 policy"));
        assert!(texts.iter().any(|t| t.0 == "Backups" && t.2 == 54));
        let ids = |b: CardButtons| slint::Model::iter(&b.items).map(|x| x.id.to_string()).collect::<Vec<_>>();
        assert_eq!(ids(buttons(&a, of(Some(&list), "e1"), true)), ["srv-backup", "srv-edit", "srv-opts", "srv-revoke"]);
        // Offline and failed: no Back Up Now, View Failure, and the next
        // backup waits for the Server.
        let off = Agent { online: false, mode: "async".into(), ..a.clone() };
        let failed = of(Some(&list), "e2");
        assert_eq!(ids(buttons(&off, failed, true)), ["srv-failure", "srv-edit", "srv-opts", "srv-wake", "srv-revoke"]);
        assert_eq!(next_text(failed.unwrap(), false), "Waiting for the Server to connect");
        // Others than administrators see no backups and no buttons.
        let plain = card(&a, None, false);
        assert!(!plain.cells.iter().any(|c| c.tone == 54));
        assert_eq!(buttons(&a, None, false).items.iter().count(), 0);
        let st: Vec<Stat> = slint::Model::iter(&stats(&[a.clone(), Agent { id: "e2".into(), ..a.clone() }], Some(&list))).collect();
        assert_eq!((st[3].label.as_str(), st[3].value.as_str()), ("Backup Failing", "1"));
    }

    #[test]
    fn words_match_the_web() {
        let p = ServerPolicy {
            schedule: "0 1 * * *".into(),
            timezone: "UTC".into(),
            sources: vec![ServerSource { kind: "path".into(), paths: Some(vec!["/srv/share".into()]), ..Default::default() }],
            retention: Some(BackupRetention { daily: 14, ..Default::default() }),
            destinations: vec![wmi_desktop_core::models::ServerDestination { repository_id: "r1".into(), name: "offsite-a".into() }],
            ..Default::default()
        };
        assert_eq!(policy_text(&p), "Paths /srv/share · 0 1 * * * (UTC) · keep 14 daily · offsite-a");
        assert_eq!(retention_text(None), "keep everything");
        assert_eq!(queued("db-01", &json!({"jobs": [{}, {}], "running": []})), "db-01: 2 backups queued. Executions shows their progress.");
        assert_eq!(queued("db-01", &json!({"jobs": [], "running": ["Nightly"]})), "db-01: 0 backups queued; already running: Nightly.");
        assert_eq!(queued("", &json!({"jobs": [{}]})), "1 backup queued. Executions shows their progress.");
        assert_eq!(badge("partial"), ("Backup Partly Failed", 2));
        assert!(key_note("https://wmi.example.com").contains("wemanageit-agent -core https://wmi.example.com -backups"));
    }
}
