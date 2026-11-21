//! Fleets (mockup 24): groups of servers, the fleet deployments across
//! them with each one's plan, Edge jobs and governance policies. Editing
//! stays in the browser.
//!
//! Variables are never shown: the models drop them while reading, and a
//! plan's changed lines (which show the definition with variables filled
//! in) are counted, not shown.

use std::collections::HashSet;

use serde_json::json;
use slint::{ComponentHandle, ModelRc, SharedString};
use wemanageit::{path, Client};
use wmi_desktop_core::fleets::{EdgeJob, EdgeRun, FleetDeployment, FleetGroup, FleetPlan, FleetPolicy, PlanTarget};

use super::{button, now, when, Ops};
use crate::rows::{cell, columns, or_dash, row, title_case};
use crate::{App, AppState, Stat, TableColumn, TableRow};

pub const TABS: [&str; 4] = ["Groups", "Deployments", "Edge Jobs", "Policies"];

/// Everything on the page, loaded together so every tab has its count and
/// deployments know their drift.
#[derive(Default, Clone)]
pub struct Page {
    pub tab: i32,
    pub groups: Vec<FleetGroup>,
    pub deployments: Vec<FleetDeployment>,
    pub jobs: Vec<EdgeJob>,
    /// None when you are not an administrator.
    pub policies: Option<Vec<FleetPolicy>>,
    /// The environments you can see, for "of N you can see".
    pub environments: usize,
}

impl Page {
    pub fn len(&self) -> usize {
        match self.tab {
            0 => self.groups.len(),
            1 => self.deployments.len(),
            2 => self.jobs.len(),
            _ => self.policies.as_ref().map_or(0, Vec::len),
        }
    }

    /// The web's Targets: the groups' names, then the environments chosen by
    /// name.
    fn target_names(&self, group_ids: &[String], environment_ids: &[String]) -> String {
        let mut names: Vec<String> =
            group_ids.iter().map(|id| self.groups.iter().find(|g| g.id == *id).map_or("unknown group", |g| g.name.as_str()).to_string()).collect();
        for id in environment_ids {
            let known = self.groups.iter().flat_map(|g| g.members.iter()).find(|m| m.id == *id).map(|m| m.name.clone());
            let known =
                known.or_else(|| self.deployments.iter().flat_map(|d| d.targets.iter()).find(|t| t.environment_id == *id).map(|t| t.environment.clone()));
            names.push(known.unwrap_or_else(|| "unknown".into()));
        }
        names.join(", ")
    }
}

pub fn hint(_tab: i32) -> &'static str {
    "Choose a row to see it below. Device variables and Compose definitions stay in the browser."
}

/// The web's quiet state for an empty tab: (title, text).
pub fn empty(tab: i32) -> (&'static str, &'static str) {
    match tab {
        0 => (
            "No groups yet",
            "Group environments by stage, customer, site or business unit, or gather agent-managed Servers into an Edge group. Fleet deployments, Edge jobs, policies and access then target the group instead of each environment.",
        ),
        1 => ("No fleet deployments", "Put one Compose definition on every environment of a group, with per-group and per-device variables, from an inline definition or a Git repository."),
        2 => ("No Edge jobs", "Run a script across selected servers, now or on a schedule. Each server's run is an execution with its own output; asynchronous agents run it at their next check-in."),
        _ => ("No policies", "Set registry, Docker and Kubernetes rules and self-service guardrails for groups. Report on them first, then enforce them to block deployments that break them."),
    }
}

pub fn table(tab: i32) -> ModelRc<TableColumn> {
    match tab {
        0 => columns(&[("Group", 300.0), ("Segments", 230.0), ("Members", 100.0), ("Chosen by", 240.0), ("Your access", 120.0)]),
        2 => columns(&[("Job", 320.0), ("Schedule", 240.0), ("Last run", 240.0)]),
        3 => columns(&[("Policy", 300.0), ("Groups", 200.0), ("Mode", 220.0), ("Last check", 180.0)]),
        _ => columns(&[("Deployment", 280.0), ("Targets", 240.0), ("Source", 180.0), ("Environments", 180.0)]),
    }
}

/// The web's names for what a group segments by.
pub fn purpose(p: &str) -> &str {
    match p {
        "stage" => "Stage (dev, staging, production)",
        "customer" => "Customer",
        "site" => "Site or location",
        "business-unit" => "Business unit",
        "other" => "Other",
        x => x,
    }
}

/// Each tab is the web's pair of cards: the list, and the chosen row below.
pub fn setup(s: &AppState, tab: i32) {
    s.set_list_side_width(0.0);
    let (title, new) = match tab {
        0 => ("Groups", "+  New Group"),
        1 => ("Fleet Deployments", "+  New Deployment"),
        2 => ("Edge Jobs", "+  New Edge Job"),
        _ => ("Governance Policies", "+  New Policy"),
    };
    s.set_list_card_title(title.into());
    super::toolbar(s, vec![button("fl-new", new, true)]);
    let (et, ex) = empty(tab);
    s.set_empty_title(et.into());
    s.set_empty_text(ex.into());
    s.set_list_side_title(SharedString::new());
    s.set_list_side_columns(ModelRc::default());
}

pub async fn fetch(client: &Client, tab: i32) -> wemanageit::Result<Page> {
    let (groups, deployments, jobs, policies) = tokio::join!(
        super::list::<FleetGroup>(client, "/api/fleets/groups", &[]),
        super::list::<FleetDeployment>(client, "/api/fleets/deployments", &[]),
        super::list::<EdgeJob>(client, "/api/fleets/edge-jobs", &[]),
        super::list::<FleetPolicy>(client, "/api/fleets/policies", &[]),
    );
    let environments = client.call("GET", "/api/environments", &[], None).await.ok().and_then(|v| v.as_array().map(Vec::len)).unwrap_or(0);
    Ok(Page { tab, groups: groups?, deployments: deployments?, jobs: jobs?, policies: policies.ok(), environments })
}

/// The web's Source: the Git file, reconciled or not, or Inline.
fn source(d: &FleetDeployment) -> String {
    match d.source.as_str() {
        "git" => format!("{}{}", or_dash(&d.file), if d.auto_reconcile { " · reconciled" } else { "" }),
        _ => "Inline".into(),
    }
}

/// The web's metric strip: groups, environments in groups, deployments,
/// Edge jobs and (for administrators) policy attention.
pub fn stats(p: &Page) -> ModelRc<Stat> {
    let stat = |label: &str, n: usize, detail: String| Stat { label: label.into(), value: n.to_string().into(), detail: detail.into(), tone: 0 };
    let covered: HashSet<&str> = p.groups.iter().flat_map(|g| g.members.iter().map(|m| m.id.as_str())).collect();
    let mut list = vec![
        stat("Groups", p.groups.len(), format!("{} Edge", p.groups.iter().filter(|g| g.kind == "edge").count())),
        stat("Environments in groups", covered.len(), format!("of {} you can see", p.environments)),
        stat("Fleet deployments", p.deployments.len(), format!("{} targets deployed", p.deployments.iter().map(|d| d.targets.len()).sum::<usize>())),
        stat("Edge jobs", p.jobs.len(), format!("{} scheduled", p.jobs.iter().filter(|j| !j.schedule.is_empty() && j.enabled).count())),
    ];
    if let Some(policies) = &p.policies {
        let reports = || policies.iter().filter_map(|x| x.report.as_ref());
        let findings: usize = reports().map(|r| r.findings.len()).sum();
        let drifted: usize = reports().map(|r| r.drift.len()).sum();
        list.push(stat("Policy attention", findings + drifted, format!("{findings} findings · {drifted} drifted")));
    }
    ModelRc::new(slint::VecModel::from(list))
}

pub fn rows(s: &AppState, p: &Page, keep: &dyn Fn(String) -> bool, visible: &mut Vec<usize>, table: &mut Vec<TableRow>) {
    let policies = p.policies.as_ref().map(|l| l.len().to_string()).unwrap_or_default();
    s.set_list_tab_counts(super::model(
        [p.groups.len().to_string(), p.deployments.len().to_string(), p.jobs.len().to_string(), policies].into_iter().map(SharedString::from).collect(),
    ));
    s.set_stats(stats(p));
    s.set_list_filter_off(true);
    match p.tab {
        0 => {
            for (i, g) in p.groups.iter().enumerate() {
                let chosen = [
                    (!g.environment_ids.is_empty()).then(|| format!("{} chosen", g.environment_ids.len())),
                    (!g.match_tags.is_empty()).then(|| format!("tags {} {}", if g.match_mode == "all" { "all of" } else { "any of" }, g.match_tags.join(", "))),
                ]
                .into_iter()
                .flatten()
                .collect::<Vec<_>>()
                .join(" · ");
                let sub = match (g.kind == "edge", g.description.is_empty()) {
                    (true, true) => "Edge".to_string(),
                    (true, false) => format!("Edge · {}", g.description),
                    _ => g.description.clone(),
                };
                if !keep(format!("{} {sub} {chosen}", g.name)) {
                    continue;
                }
                visible.push(i);
                table.push(row(
                    &g.id,
                    vec![
                        cell(g.name.as_str(), sub, 40),
                        cell(purpose(&g.purpose), "", 0),
                        cell(g.members.len().to_string(), "", 0),
                        cell(or_dash(&chosen), "", 0),
                        cell(title_case(&g.role), "", 0),
                    ],
                ));
            }
        }
        1 => {
            for (i, d) in p.deployments.iter().enumerate() {
                let targets = p.target_names(&d.group_ids, &d.environment_ids);
                if !keep(format!("{} {} {targets}", d.name, d.project)) {
                    continue;
                }
                visible.push(i);
                let failed = d.targets.iter().filter(|t| t.state == "failed").count();
                table.push(row(
                    &d.id,
                    vec![
                        cell(d.name.as_str(), format!("Compose project {}", d.project), 40),
                        cell(targets, "", 0),
                        cell(source(d), "", 0),
                        cell(format!("{} deployed", d.targets.len()), if failed > 0 { format!("{failed} failed last time") } else { String::new() }, 0),
                    ],
                ));
            }
        }
        2 => {
            let n = now();
            for (i, j) in p.jobs.iter().enumerate() {
                let sub = match (j.host_access, j.description.is_empty()) {
                    (true, true) => "Host access".to_string(),
                    (true, false) => format!("Host access · {}", j.description),
                    _ => j.description.clone(),
                };
                if !keep(format!("{} {sub} {}", j.name, j.schedule)) {
                    continue;
                }
                visible.push(i);
                let schedule = if j.schedule.is_empty() {
                    cell("On demand", "", 0)
                } else {
                    let next = if j.enabled {
                        format!("Next {}", j.next_run.as_deref().map(|t| when(t, n)).unwrap_or_else(|| "never".into()))
                    } else {
                        "Paused".into()
                    };
                    cell(format!("{} {}", j.schedule, j.timezone), next, 0)
                };
                let last = match &j.last_run {
                    Some(r) => cell(when(&r.started_at, n), run_summary(r), 0),
                    None => cell("Never", "", 0),
                };
                table.push(row(&j.id, vec![cell(j.name.as_str(), sub, 40), schedule, last]));
            }
        }
        _ => {
            let n = now();
            for (i, x) in p.policies.iter().flatten().enumerate() {
                if !keep(format!("{} {}", x.name, x.description)) {
                    continue;
                }
                visible.push(i);
                let groups: Vec<&str> =
                    x.group_ids.iter().map(|id| p.groups.iter().find(|g| g.id == *id).map_or("unknown group", |g| g.name.as_str())).collect();
                let mode = format!("{}{}", if x.enforce { "Enforced" } else { "Report only" }, if x.auto_remediate { " · remediates drift" } else { "" });
                let checked = x.checked_at.as_deref().map(|t| when(t, n)).unwrap_or_default();
                let last = match &x.report {
                    Some(r) => {
                        let tone = if r.findings.len() + r.drift.len() > 0 { 42 } else { 41 };
                        cell(format!("{}/{} compliant", r.compliant, r.environments), checked, tone)
                    }
                    None => cell("Not checked", checked, 0),
                };
                table.push(row(
                    &x.id,
                    vec![cell(x.name.as_str(), x.description.as_str(), 40), cell(or_dash(&groups.join(", ")), "", 0), cell(mode, "", 0), last],
                ));
            }
        }
    }
}

/// `2 succeeded · 1 failed`: a run's servers by state.
fn run_summary(r: &EdgeRun) -> String {
    let mut counts: Vec<(&str, usize)> = Vec::new();
    for t in &r.targets {
        match counts.iter_mut().find(|(s, _)| *s == t.state.as_str()) {
            Some(c) => c.1 += 1,
            None => counts.push((t.state.as_str(), 1)),
        }
    }
    counts.iter().map(|(s, n)| format!("{n} {s}")).collect::<Vec<_>>().join(" · ")
}

/// What a plan does on one server, and why.
fn plan_row(t: &PlanTarget) -> TableRow {
    let (action, tone) = match t.action.as_str() {
        "create" => ("Create", 4),
        "update" => ("Update", 2),
        "blocked" => ("Blocked", 3),
        "unchanged" => ("Unchanged", 0),
        other => (other, 0),
    };
    let note = if !t.missing.is_empty() {
        format!("Left for Compose: {}", t.missing.join(", "))
    } else if let Some(f) = t.findings.first() {
        f.message.clone()
    } else if !t.problem.is_empty() {
        t.problem.clone()
    } else if t.action == "update" {
        format!("+{} −{} lines", t.diff.0, t.diff.1)
    } else if t.action == "create" {
        "new on this server".into()
    } else {
        String::new()
    };
    row(&t.environment_id, vec![cell(t.environment.as_str(), "", 0), cell(action, "", tone), cell(note, "", 0)])
}

/// The servers a deploy would change (created or updated).
fn changing(plan: &FleetPlan) -> Vec<&PlanTarget> {
    plan.targets.iter().filter(|t| t.action == "create" || t.action == "update").collect()
}

/// `2 unchanged · 1 update · 1 blocked · commit 4f2a91c0ab`, as the web.
fn plan_summary(_d: &FleetDeployment, plan: &FleetPlan) -> String {
    let mut parts = vec![];
    for action in ["unchanged", "create", "update", "blocked"] {
        let n = plan.targets.iter().filter(|t| t.action == action).count();
        if n > 0 {
            parts.push(format!("{n} {action}"));
        }
    }
    let mut text = parts.join(" · ");
    if !plan.commit.is_empty() {
        text.push_str(&format!(" · commit {}", &plan.commit[..plan.commit.len().min(10)]));
    }
    text
}

fn servers_word(n: usize) -> String {
    format!("{n} Server{}", if n == 1 { "" } else { "s" })
}

/// A deployment's card: where it runs, or its plan once reviewed.
pub fn deployment_side(s: &AppState, d: &FleetDeployment, plan: Option<&FleetPlan>) {
    s.set_list_side_title(d.name.as_str().into());
    s.set_list_side_buttons(super::model(vec![
        button("fl-edit", "Edit", false),
        button("fl-plan", "Review Changes", false),
        button(if plan.is_some() { "fl-deploy-go" } else { "fl-deploy" }, "Deploy Changes", true),
    ]));
    let n = now();
    let mut notes: Vec<String> = vec![];
    if !d.description.is_empty() {
        notes.push(d.description.clone());
    }
    match plan {
        Some(plan) => {
            notes.push(format!("{}. Review each environment, then deploy. Unchanged environments are skipped; blocked ones never run.", plan_summary(d, plan)));
            s.set_list_side_columns(columns(&[("Environment", 240.0), ("Change", 140.0), ("Details", 360.0)]));
            s.set_list_side_rows(crate::rows::model(plan.targets.iter().map(plan_row).collect()));
            s.set_list_side_empty("The deployment targets no environments.".into());
        }
        None => {
            let last = d.targets.iter().filter_map(|t| t.deployed_at.as_deref()).max();
            let mut line = format!("Last deployed {}", last.map(|t| when(t, n)).unwrap_or_else(|| "never".into()));
            if !d.commit.is_empty() {
                line.push_str(&format!(" from commit {}", &d.commit[..d.commit.len().min(10)]));
            }
            if let (true, Some(r)) = (d.auto_reconcile, d.reconciled_at.as_deref()) {
                line.push_str(&format!(" · reconciled {}", when(r, n)));
            }
            notes.push(line);
            s.set_list_side_columns(columns(&[("Environment", 240.0), ("Last execution", 160.0), ("Deployed", 240.0)]));
            let rows = d
                .targets
                .iter()
                .map(|t| {
                    let (tag, tone) = super::backups::status(&t.state);
                    let at = t.deployed_at.as_deref().map(|x| when(x, n)).unwrap_or_else(|| "never".into());
                    row(
                        &t.environment_id,
                        vec![
                            cell(t.environment.as_str(), "", 0),
                            cell(tag, "", tone),
                            cell(at, if t.deployed_by.is_empty() { String::new() } else { format!("by {}", t.deployed_by) }, 0),
                        ],
                    )
                })
                .collect();
            s.set_list_side_rows(crate::rows::model(rows));
            s.set_list_side_empty("Not deployed yet.".into());
        }
    }
    s.set_list_side_text(notes.join("\n").into());
}

/// The chosen row's card below the list, as the web's.
pub fn side(s: &AppState, p: &Page, i: usize, plan: Option<&FleetPlan>, runs: Option<&[EdgeRun]>) {
    s.set_list_side_facts(ModelRc::default());
    s.set_list_side_text(SharedString::new());
    match p.tab {
        0 => {
            if let Some(g) = p.groups.get(i) {
                group_side(s, g);
            }
        }
        1 => {
            if let Some(d) = p.deployments.get(i) {
                deployment_side(s, d, plan);
            }
        }
        2 => {
            if let Some(j) = p.jobs.get(i) {
                job_side(s, j, runs);
            }
        }
        _ => {
            if let Some(x) = p.policies.as_ref().and_then(|l| l.get(i)) {
                policy_side(s, x);
            }
        }
    }
}

fn facts(s: &AppState, list: &[(&str, String)]) {
    let list: Vec<Stat> = list.iter().map(|(l, v)| Stat { label: (*l).into(), value: v.as_str().into(), detail: SharedString::new(), tone: 0 }).collect();
    s.set_list_side_facts(ModelRc::new(slint::VecModel::from(list)));
}

fn group_side(s: &AppState, g: &FleetGroup) {
    s.set_list_side_title(g.name.as_str().into());
    let admin = g.role == "admin";
    s.set_list_side_buttons(if admin {
        super::model(vec![button("fl-access", "Access", false), button("fl-edit", "Edit", false)])
    } else {
        ModelRc::default()
    });
    let people = if !admin {
        "—".to_string()
    } else if g.access.is_empty() {
        "Administrators only".into()
    } else {
        g.access.iter().map(|a| format!("{} ({})", a.username, a.role)).collect::<Vec<_>>().join(", ")
    };
    facts(
        s,
        &[
            ("Kind", if g.kind == "edge" { "Edge group (agent Servers only)" } else { "Environment group" }.into()),
            ("Segments", purpose(&g.purpose).into()),
            (
                "Variables",
                if admin {
                    if g.variable_names.is_empty() {
                        "None".into()
                    } else {
                        g.variable_names.join(", ")
                    }
                } else {
                    "Administrators only".into()
                },
            ),
            ("People with access", people),
            ("Updated", format!("{} by {}", crate::rows::short_time(&g.updated_at), or_dash(&g.updated_by))),
        ],
    );
    s.set_list_side_columns(columns(&[("Environment", 300.0), ("Type", 200.0), ("Member because", 200.0)]));
    let rows = g
        .members
        .iter()
        .map(|m| {
            let kind = if m.kind == "kubernetes" {
                "Kubernetes"
            } else if m.edge {
                "Agent Server"
            } else {
                "Docker"
            };
            row(&m.id, vec![cell(m.name.as_str(), "", 0), cell(kind, "", 0), cell(if m.explicit { "Chosen" } else { "Tag match" }, "", 0)])
        })
        .collect();
    s.set_list_side_rows(crate::rows::model(rows));
    s.set_list_side_empty("No environments match yet. Choose environments or tags; Edge groups only hold agent-managed Servers.".into());
}

fn job_side(s: &AppState, j: &EdgeJob, runs: Option<&[EdgeRun]>) {
    s.set_list_side_title(j.name.as_str().into());
    s.set_list_side_buttons(super::model(vec![button("fl-edit", "Edit", false), button("fl-run", "Run Now", true)]));
    let n = now();
    facts(
        s,
        &[
            ("Runs in", if j.host_access { "The host (privileged, host namespaces, chroot)".into() } else { format!("A container of {}", or_dash(&j.image)) }),
            ("Timeout", format!("{} min", (j.timeout_seconds as f64 / 60.0).round() as i64)),
            ("Updated", format!("{} by {}", crate::rows::short_time(&j.updated_at), or_dash(&j.updated_by))),
        ],
    );
    // Every run, newest first, one row per server.
    let fallback: Vec<EdgeRun> = j.last_run.iter().cloned().collect();
    let runs = runs.unwrap_or(&fallback);
    s.set_list_side_columns(columns(&[("Run", 220.0), ("Server", 200.0), ("State", 130.0), ("Problem", 240.0)]));
    let mut rows = vec![];
    for r in runs {
        let by = if r.trigger == "schedule" { "Scheduled".to_string() } else { format!("Run by {}", or_dash(&r.actor)) };
        for (k, t) in r.targets.iter().enumerate() {
            let (tag, tone) = super::backups::status(&t.state);
            let first = k == 0;
            rows.push(row(
                &format!("{}-{}", r.id, t.environment_id),
                vec![
                    if first { cell(when(&r.started_at, n), by.as_str(), 0) } else { cell("", "", 0) },
                    cell(t.environment.as_str(), "", 0),
                    cell(tag, "", tone),
                    cell(t.problem.as_str(), "", 0),
                ],
            ));
        }
    }
    s.set_list_side_rows(crate::rows::model(rows));
    s.set_list_side_empty("Not run yet.".into());
}

fn policy_side(s: &AppState, x: &FleetPolicy) {
    s.set_list_side_title(x.name.as_str().into());
    s.set_list_side_buttons(super::model(vec![
        button("fl-edit", "Edit", false),
        button("fl-check", "Check Now", false),
        button("fl-remediate", "Remediate Drift", true),
    ]));
    s.set_list_side_columns(columns(&[("Environment", 220.0), ("Where", 220.0), ("Finding", 320.0)]));
    let Some(r) = &x.report else {
        s.set_list_side_text("Not checked yet. Policies are checked every 5 minutes, or now.".into());
        s.set_list_side_columns(ModelRc::default());
        s.set_list_side_rows(ModelRc::default());
        return;
    };
    let plural = |n: usize, w: &str| format!("{n} {w}{}", if n == 1 { "" } else { "s" });
    let mut text = format!(
        "{} of {} environments compliant · {} · {} · checked {}",
        r.compliant,
        r.environments,
        plural(r.findings.len(), "finding"),
        plural(r.drift.len(), "drifted target"),
        x.checked_at.as_deref().map(|t| when(t, now())).unwrap_or_else(|| "never".into())
    );
    for p in &r.problems {
        text = format!("{text}\n{p}");
    }
    s.set_list_side_text(text.into());
    let mut rows = vec![];
    for d in &r.drift {
        let why = match d.state.as_str() {
            "changed" => "Saved Stack changed outside the deployment",
            "missing" => "Stack removed since it was deployed",
            _ => "Never deployed here",
        };
        rows.push(row(&d.environment_id, vec![cell(d.environment.as_str(), "", 0), cell(d.deployment.as_str(), "Fleet deployment", 0), cell(why, "Drift", 2)]));
    }
    for f in &r.findings {
        rows.push(row(
            &f.environment_id,
            vec![cell(f.environment.as_str(), "", 0), cell(f.resource.as_str(), f.source.as_str(), 0), cell(f.message.as_str(), f.rule.as_str(), 0)],
        ));
    }
    s.set_list_side_rows(crate::rows::model(rows));
    s.set_list_side_empty("Every environment complies.".into());
}

impl App {
    fn fleets_page<R>(&self, f: impl FnOnce(&Page) -> R) -> Option<R> {
        self.with_ops(|o| match o {
            Ops::Fleets(p) => Some(f(p)),
            _ => None,
        })
        .flatten()
    }

    /// A row was chosen (or reloaded): its card below the list. An Edge
    /// job's runs are read when it is chosen.
    pub(super) fn fleets_selected(&self, i: usize) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let (plan, runs) = {
            let o = self.ops.borrow();
            (o.plan.clone(), o.runs.clone())
        };
        let job = self.fleets_page(|p| {
            let plan = p.deployments.get(i).and_then(|d| plan.as_ref().filter(|(id, _)| *id == d.id).map(|(_, x)| x));
            let job = p.jobs.get(i).filter(|_| p.tab == 2).map(|j| j.id.clone());
            let runs = job.as_ref().and_then(|id| runs.as_ref().filter(|(j, _)| j == id).map(|(_, r)| r.as_slice()));
            side(&s, p, i, plan, runs);
            job.filter(|_| runs.is_none())
        });
        if let Some(Some(id)) = job {
            self.fleets_runs(id);
        }
    }

    fn fleets_runs(&self, id: String) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let runs: wemanageit::Result<Option<Vec<EdgeRun>>> =
                client.call_as("GET", &path("/api/fleets/edge-jobs/{id}/runs", &[("id", &id)]), &[], None).await;
            crate::on_ui(move |app, ui| {
                let Ok(runs) = runs else { return };
                app.ops.borrow_mut().runs = Some((id, runs.unwrap_or_default()));
                let row = ui.global::<AppState>().get_list_selected();
                if let Some(i) = usize::try_from(row).ok().and_then(|r| app.visible.borrow().get(r).copied()) {
                    app.fleets_selected(i);
                }
            });
        });
    }

    /// New Group and Edit Group: the environments to choose from first.
    fn fleets_group(&self, group: Option<FleetGroup>) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let envs = client.call("GET", "/api/environments", &[], None).await;
            crate::on_ui(move |app, _| {
                let envs: Vec<crate::forms::fleets::Env> = envs
                    .ok()
                    .and_then(|v| v.as_array().cloned())
                    .unwrap_or_default()
                    .iter()
                    .map(|e| {
                        let s = |k: &str| e[k].as_str().unwrap_or_default().to_string();
                        (s("id"), s("name"), s("endpoint").starts_with("agent://"))
                    })
                    .collect();
                app.open_form(crate::forms::fleets::group_form(&envs, group.as_ref()));
            });
        });
    }

    /// A group's Access: everyone who is not an administrator.
    fn fleets_access(&self, group: FleetGroup) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let users = client.call("GET", "/api/users", &[], None).await;
            crate::on_ui(move |app, _| match users {
                Ok(v) => {
                    let people: Vec<crate::forms::fleets::Person> = v
                        .as_array()
                        .into_iter()
                        .flatten()
                        .map(|u| {
                            let s = |k: &str| u[k].as_str().unwrap_or_default().to_string();
                            (s("id"), s("username"), s("role"))
                        })
                        .collect();
                    app.open_form(crate::forms::fleets::access_form(&group, &people));
                }
                Err(e) => app.summary(crate::pages::explain(&e)),
            });
        });
    }

    pub(super) fn fleets_action(&self, id: &str, i: Option<usize>) -> bool {
        if !id.starts_with("fl-") {
            return false;
        }
        let tab = self.fleets_page(|p| p.tab).unwrap_or(0);
        if id == "fl-new" {
            // The deployment, Edge job and policy editors hold a Compose
            // definition, a script or a rule set with its test pane: the
            // web view's.
            if tab == 0 {
                self.fleets_group(None);
            } else {
                self.open_browser("/#Fleets");
            }
            return true;
        }
        if id == "fl-edit" || id == "fl-access" {
            let group = i.and_then(|i| self.fleets_page(|p| p.groups.get(i).cloned()).flatten()).filter(|_| tab == 0);
            match (id, group) {
                ("fl-access", Some(g)) => self.fleets_access(g),
                // Variables never reach the app, so a group that has some is
                // edited in the web view.
                ("fl-edit", Some(g)) if g.variable_names.is_empty() => self.fleets_group(Some(g)),
                _ => self.open_browser("/#Fleets"),
            }
            return true;
        }
        let Some(i) = i else {
            self.summary("Choose a row first.");
            return true;
        };
        let chosen = self.fleets_page(|p| match id {
            "fl-plan" | "fl-deploy" | "fl-deploy-go" => p.deployments.get(i).map(|d| d.id.clone()),
            "fl-run" => p.jobs.get(i).map(|j| j.id.clone()),
            "fl-cancel" => p.jobs.get(i).and_then(|j| j.last_run.as_ref()).map(|r| r.id.clone()),
            _ => p.policies.as_ref().and_then(|l| l.get(i)).map(|x| x.id.clone()),
        });
        let Some(Some(target)) = chosen else {
            self.summary(if id == "fl-cancel" { "That job has no run to cancel." } else { "Choose a row first." });
            return true;
        };
        match id {
            // Deploy… reviews the plan first; its Deploy to N Servers button
            // deploys exactly what the plan showed.
            "fl-plan" | "fl-deploy" => self.fleets_review(target),
            "fl-deploy-go" => {
                let plan = self.ops.borrow_mut().plan.take();
                let Some((_, plan)) = plan.filter(|(d, _)| *d == target) else {
                    self.fleets_review(target);
                    return true;
                };
                let ids: Vec<&str> = changing(&plan).iter().map(|t| t.environment_id.as_str()).collect();
                let done = format!("Deploying to {}; each deploy shows on Executions.", servers_word(ids.len()).to_lowercase());
                self.request(
                    "POST",
                    path("/api/fleets/deployments/{id}/deploy", &[("id", &target)]),
                    Some(json!({"environmentIds": ids, "commit": plan.commit})),
                    &done,
                );
            }
            "fl-run" => {
                self.request("POST", path("/api/fleets/edge-jobs/{id}/run", &[("id", &target)]), None, "Edge job started; each server shows on Executions.")
            }
            "fl-cancel" => self.request("POST", path("/api/fleets/edge-runs/{id}/cancel", &[("id", &target)]), None, "Canceling what is still running."),
            "fl-check" => self.request("POST", path("/api/fleets/policies/{id}/check", &[("id", &target)]), None, "Policy checked."),
            "fl-remediate" => self.request(
                "POST",
                path("/api/fleets/policies/{id}/remediate", &[("id", &target)]),
                None,
                "Remediating: the expected definitions are deploying again.",
            ),
            _ => return false,
        }
        true
    }

    /// Asks Core for a deployment's plan and shows it in the side pane.
    fn fleets_review(&self, id: String) {
        let Some(client) = self.client() else { return };
        self.summary("Reviewing the plan…");
        self.rt.spawn(async move {
            let plan: wemanageit::Result<FleetPlan> = client.call_as("GET", &path("/api/fleets/deployments/{id}/plan", &[("id", &id)]), &[], None).await;
            crate::on_ui(move |app, ui| {
                let s = ui.global::<AppState>();
                match plan {
                    Ok(plan) => {
                        app.ops.borrow_mut().plan = Some((id, plan));
                        app.summary("Plan ready.");
                        let row = s.get_list_selected();
                        if let Some(i) = usize::try_from(row).ok().and_then(|r| app.visible.borrow().get(r).copied()) {
                            app.fleets_selected(i);
                        }
                    }
                    Err(e) => app.summary(crate::pages::explain(&e)),
                }
            });
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use slint::Model;
    use wmi_desktop_core::fleets::FleetMember;

    fn page() -> Page {
        let member = |id: &str| FleetMember { id: id.into(), name: id.into(), ..Default::default() };
        Page {
            tab: 1,
            groups: vec![
                FleetGroup { id: "g1".into(), name: "Edge sites".into(), members: vec![member("a"), member("b")], ..Default::default() },
                FleetGroup { id: "g2".into(), name: "Lab".into(), members: vec![member("b"), member("c")], ..Default::default() },
            ],
            policies: Some(vec![serde_json::from_str(r#"{"report":{"drift":[{"deploymentId":"d1","environmentId":"a","state":"changed"}]}}"#).unwrap()]),
            ..Default::default()
        }
    }

    #[test]
    fn rows_read_as_the_web() {
        let p = page();
        assert_eq!(p.target_names(&["g1".into(), "g2".into()], &["c".into()]), "Edge sites, Lab, c");
        let d = FleetDeployment { source: "git".into(), file: "compose.yml".into(), auto_reconcile: true, ..Default::default() };
        assert_eq!(source(&d), "compose.yml · reconciled");
        assert_eq!(purpose("business-unit"), "Business unit");
    }

    #[test]
    fn plans_say_why_without_showing_values() {
        let t: PlanTarget = serde_json::from_str(r#"{"environment":"edge-muc-1","action":"blocked","missing":["SITE_ID"]}"#).unwrap();
        assert_eq!(plan_row(&t).cells.row_data(2).map(|c| c.text.to_string()), Some("Left for Compose: SITE_ID".into()));
        let u: PlanTarget = serde_json::from_str(r#"{"environment":"edge-ber-1","action":"update","diff":"- image: a:1\n+ image: a:2\n"}"#).unwrap();
        assert_eq!(plan_row(&u).cells.row_data(2).map(|c| c.text.to_string()), Some("+1 −1 lines".into()));
        let d = FleetDeployment { file: "main".into(), ..Default::default() };
        let plan = FleetPlan { commit: "4f2a91c0".into(), targets: vec![t, u] };
        assert_eq!(plan_summary(&d, &plan), "1 update · 1 blocked · commit 4f2a91c0");
        assert_eq!(changing(&plan).len(), 1);
    }
}
