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

use super::{button, now, row_button, when, Ops};
use crate::rows::{cell, columns, or_dash, row, title_case};
use crate::{App, AppState, Stat, TableColumn, TableRow};

pub const TABS: [&str; 4] = ["Groups", "Deployments", "Edge Jobs", "Policies"];

/// Everything on the page, loaded together so every tab has its count and
/// deployments know their drift.
#[derive(Default)]
pub struct Page {
    pub tab: i32,
    pub groups: Vec<FleetGroup>,
    pub deployments: Vec<FleetDeployment>,
    pub jobs: Vec<EdgeJob>,
    /// None when you are not an administrator.
    pub policies: Option<Vec<FleetPolicy>>,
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

    /// The servers a deployment or Edge job targets: its groups' members
    /// and the servers chosen by name.
    pub fn servers(&self, group_ids: &[String], environment_ids: &[String]) -> usize {
        let mut ids: HashSet<&str> = environment_ids.iter().map(String::as_str).collect();
        for g in self.groups.iter().filter(|g| group_ids.contains(&g.id)) {
            ids.extend(g.members.iter().map(|m| m.id.as_str()));
        }
        ids.len()
    }

    /// `Group Edge sites` or `Groups Edge sites, Lab`.
    fn group_names(&self, group_ids: &[String]) -> String {
        let names: Vec<&str> = group_ids.iter().map(|id| self.groups.iter().find(|g| g.id == *id).map_or("unknown group", |g| g.name.as_str())).collect();
        match names.len() {
            0 => String::new(),
            1 => format!("Group {}", names[0]),
            _ => format!("Groups {}", names.join(", ")),
        }
    }

    /// The servers policies found drifted for a deployment, if you may see
    /// policies.
    fn drifted(&self, deployment_id: &str) -> Option<usize> {
        let policies = self.policies.as_ref()?;
        let servers: HashSet<&str> = policies
            .iter()
            .filter_map(|p| p.report.as_ref())
            .flat_map(|r| r.drift.iter())
            .filter(|d| d.deployment_id == deployment_id)
            .map(|d| d.environment_id.as_str())
            .collect();
        Some(servers.len())
    }
}

pub fn hint(_tab: i32) -> &'static str {
    "Groups: servers and how they are matched · Deployments: Review Plan, then deploy · Edge Jobs: Run Now, Cancel · Policies: Check Now, Remediate · editing stays in the browser"
}

pub fn empty(tab: i32) -> &'static str {
    match tab {
        0 => "No groups yet. Groups are made in the browser.",
        1 => "No fleet deployments yet. They are made in the browser.",
        2 => "No Edge jobs yet. They are made in the browser.",
        _ => "No policies yet, or they are for administrators.",
    }
}

pub fn table(tab: i32) -> ModelRc<TableColumn> {
    match tab {
        0 => columns(&[("Group", 320.0), ("Kind", 110.0), ("Servers", 90.0), ("Matched By", 220.0), ("Updated", 150.0)]),
        2 => columns(&[("Edge Job", 300.0), ("Schedule", 150.0), ("Servers", 80.0), ("Next Run", 150.0), ("Last Run", 170.0)]),
        3 => columns(&[("Policy", 300.0), ("Mode", 120.0), ("Compliant", 110.0), ("Drift", 100.0), ("Checked", 150.0)]),
        _ => columns(&[("Deployment", 300.0), ("Source", 190.0), ("Servers", 80.0), ("State", 120.0), ("Last Deploy", 150.0)]),
    }
}

pub fn setup(s: &AppState, tab: i32) {
    s.set_list_side_width(440.0);
    match tab {
        0 => {
            super::toolbar(s, vec![button("fl-open", "+  New Group", true)]);
            s.set_list_side_title("Choose a group".into());
            s.set_list_side_columns(columns(&[("Server", 220.0), ("Member By", 180.0)]));
            s.set_list_side_empty("Choose a group to see its servers.".into());
        }
        1 => {
            super::toolbar(
                s,
                vec![row_button("fl-plan", "Review Plan", false), row_button("fl-deploy", "Deploy…", false), button("fl-open", "+  New Deployment", true)],
            );
            s.set_list_side_title("Choose a deployment".into());
            s.set_list_side_columns(columns(&[("Server", 150.0), ("Last Deploy", 120.0), ("When", 140.0)]));
            s.set_list_side_empty("Choose a deployment to see where it runs.".into());
        }
        2 => {
            super::toolbar(
                s,
                vec![row_button("fl-run", "Run Now", false), row_button("fl-cancel", "Cancel", false), button("fl-open", "+  New Edge Job", true)],
            );
            s.set_list_side_title("Choose an Edge job".into());
            s.set_list_side_columns(columns(&[("Server", 150.0), ("State", 110.0), ("Problem", 160.0)]));
            s.set_list_side_empty("Choose an Edge job to see its last run.".into());
        }
        _ => {
            super::toolbar(
                s,
                vec![row_button("fl-check", "Check Now", false), row_button("fl-remediate", "Remediate", false), button("fl-open", "+  New Policy", true)],
            );
            s.set_list_side_title("Choose a policy".into());
            s.set_list_side_columns(columns(&[("Server", 140.0), ("Finding", 110.0), ("Detail", 170.0)]));
            s.set_list_side_empty("Choose a policy to see its findings and drift.".into());
        }
    }
}

pub async fn fetch(client: &Client, tab: i32) -> wemanageit::Result<Page> {
    let (groups, deployments, jobs, policies) = tokio::join!(
        super::list::<FleetGroup>(client, "/api/fleets/groups", &[]),
        super::list::<FleetDeployment>(client, "/api/fleets/deployments", &[]),
        super::list::<EdgeJob>(client, "/api/fleets/edge-jobs", &[]),
        super::list::<FleetPolicy>(client, "/api/fleets/policies", &[]),
    );
    Ok(Page { tab, groups: groups?, deployments: deployments?, jobs: jobs?, policies: policies.ok() })
}

/// A deployment's state: failures first, then drift, then a deploy under
/// way. Without policies (not an administrator) drift is unknown.
fn state(p: &Page, d: &FleetDeployment) -> (String, i32) {
    let failed = d.targets.iter().filter(|t| t.state == "failed").count();
    let busy = d.targets.iter().any(|t| matches!(t.state.as_str(), "pending" | "running" | "queued"));
    match (failed, p.drifted(&d.id)) {
        _ if d.targets.is_empty() => ("Not Deployed".into(), 0),
        (f, _) if f > 0 => (format!("{f} Failed"), 3),
        (_, Some(n)) if n > 0 => (format!("{n} Drifted"), 2),
        _ if busy => ("Deploying".into(), 4),
        (_, Some(_)) => ("In Sync".into(), 1),
        _ => ("Deployed".into(), 1),
    }
}

/// The newest deploy: when, and by whom.
fn last_deploy(d: &FleetDeployment) -> Option<(&str, &str)> {
    d.targets.iter().filter_map(|t| t.deployed_at.as_deref().map(|at| (at, t.deployed_by.as_str()))).max_by(|a, b| a.0.cmp(b.0))
}

fn source(d: &FleetDeployment) -> String {
    match d.source.as_str() {
        "git" if !d.commit.is_empty() => format!("Git · {}@{}", or_dash(&d.file), &d.commit[..d.commit.len().min(7)]),
        "git" => format!("Git · {}", or_dash(&d.file)),
        _ => "Compose".into(),
    }
}

/// An Edge run's outcome as a tag.
fn run_state(r: &EdgeRun) -> (String, i32) {
    let failed = r.targets.iter().filter(|t| matches!(t.state.as_str(), "failed" | "canceled") || !t.problem.is_empty()).count();
    if r.targets.iter().any(|t| matches!(t.state.as_str(), "pending" | "running")) {
        ("Running".into(), 4)
    } else if failed > 0 {
        (format!("{failed} Failed"), 3)
    } else {
        ("Succeeded".into(), 1)
    }
}

/// The web's metric strip: groups, environments in groups, deployments,
/// Edge jobs and (for administrators) policy attention.
pub fn stats(p: &Page) -> ModelRc<Stat> {
    let stat = |label: &str, n: usize, detail: String| Stat { label: label.into(), value: n.to_string().into(), detail: detail.into(), tone: 0 };
    let covered: HashSet<&str> = p.groups.iter().flat_map(|g| g.members.iter().map(|m| m.id.as_str())).collect();
    let mut list = vec![
        stat("Groups", p.groups.len(), format!("{} Edge", p.groups.iter().filter(|g| g.kind == "edge").count())),
        stat("Environments in groups", covered.len(), "across every group".into()),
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
    let n = now();
    let policies = p.policies.as_ref().map(|l| l.len().to_string()).unwrap_or_default();
    s.set_list_tab_counts(super::model(
        [p.groups.len().to_string(), p.deployments.len().to_string(), p.jobs.len().to_string(), policies].into_iter().map(SharedString::from).collect(),
    ));
    s.set_stats(stats(p));
    s.set_list_filter_off(true);
    match p.tab {
        0 => {
            for (i, g) in p.groups.iter().enumerate() {
                let kind = if g.kind == "edge" { ("Edge", 4) } else { ("Environment", 0) };
                let matched = if g.match_tags.is_empty() {
                    "Chosen servers".to_string()
                } else {
                    format!("{} of tags {}", if g.match_mode == "all" { "All" } else { "Any" }, g.match_tags.join(", "))
                };
                let sub = if g.description.is_empty() { title_case(&g.purpose.replace('-', " ")) } else { g.description.clone() };
                if !keep(format!("{} {sub} {matched}", g.name)) {
                    continue;
                }
                visible.push(i);
                table.push(row(
                    &g.id,
                    vec![
                        cell(g.name.as_str(), sub, 0),
                        cell(kind.0, "", kind.1),
                        cell(g.members.len().to_string(), "", 0),
                        cell(matched, "", 0),
                        cell(when(&g.updated_at, n), if g.updated_by.is_empty() { String::new() } else { format!("by {}", g.updated_by) }, 0),
                    ],
                ));
            }
        }
        1 => {
            for (i, d) in p.deployments.iter().enumerate() {
                let mut sub = p.group_names(&d.group_ids);
                if d.auto_reconcile {
                    sub = if sub.is_empty() { "Auto-reconcile".into() } else { format!("{sub} · auto-reconcile") };
                }
                let (tag, tone) = state(p, d);
                if !keep(format!("{} {sub} {} {tag}", d.name, d.project)) {
                    continue;
                }
                visible.push(i);
                let (at, by) = last_deploy(d)
                    .map(|(at, by)| (when(at, n), if by.is_empty() { String::new() } else { format!("by {by}") }))
                    .unwrap_or(("Never".into(), String::new()));
                table.push(row(
                    &d.id,
                    vec![
                        cell(d.name.as_str(), sub, 0),
                        cell(source(d), "", 0),
                        cell(p.servers(&d.group_ids, &d.environment_ids).to_string(), "", 0),
                        cell(tag, "", tone),
                        cell(at, by, 0),
                    ],
                ));
            }
        }
        2 => {
            for (i, j) in p.jobs.iter().enumerate() {
                let schedule = if j.schedule.is_empty() { "On demand".to_string() } else { j.schedule.clone() };
                if !keep(format!("{} {} {schedule}", j.name, j.description)) {
                    continue;
                }
                visible.push(i);
                let next = match (&j.next_run, j.enabled) {
                    (_, false) => ("Paused".to_string(), 2),
                    (Some(t), _) => (when(t, n), 0),
                    (None, _) => ("—".into(), 0),
                };
                let last = j.last_run.as_ref().map(|r| (when(&r.started_at, n), run_state(r)));
                table.push(row(
                    &j.id,
                    vec![
                        cell(j.name.as_str(), j.description.as_str(), 0),
                        cell(schedule, if j.schedule.is_empty() { "" } else { j.timezone.as_str() }, 0),
                        cell(p.servers(&j.group_ids, &j.environment_ids).to_string(), "", 0),
                        cell(next.0, "", next.1),
                        match last {
                            Some((at, (tag, tone))) => cell(tag, at, tone),
                            None => cell("Never", "", 0),
                        },
                    ],
                ));
            }
        }
        _ => {
            for (i, x) in p.policies.iter().flatten().enumerate() {
                if !keep(format!("{} {}", x.name, x.description)) {
                    continue;
                }
                visible.push(i);
                let (compliant, drift) = match &x.report {
                    Some(r) => {
                        let tone = if r.compliant < r.environments { 3 } else { 1 };
                        let drift = r.drift.len();
                        (cell(format!("{} of {}", r.compliant, r.environments), "", tone), cell(drift.to_string(), "", if drift > 0 { 2 } else { 0 }))
                    }
                    None => (cell("Not checked", "", 0), cell("—", "", 0)),
                };
                let mode = if x.enforce { ("Enforced", 4) } else { ("Report Only", 0) };
                table.push(row(
                    &x.id,
                    vec![
                        cell(x.name.as_str(), x.description.as_str(), 0),
                        cell(mode.0, if x.auto_remediate { "auto-remediate" } else { "" }, mode.1),
                        compliant,
                        drift,
                        cell(x.checked_at.as_deref().map(|t| when(t, n)).unwrap_or_else(|| "Never".into()), "", 0),
                    ],
                ));
            }
        }
    }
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
        format!("Missing variable{} {}", if t.missing.len() == 1 { "" } else { "s" }, t.missing.join(", "))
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

/// `Plan at main@4f2a91c · 2 unchanged · 1 update · 1 blocked`.
fn plan_summary(d: &FleetDeployment, plan: &FleetPlan) -> String {
    let mut parts =
        vec![if plan.commit.is_empty() { "Plan".to_string() } else { format!("Plan at {}@{}", or_dash(&d.file), &plan.commit[..plan.commit.len().min(7)]) }];
    for action in ["unchanged", "create", "update", "blocked"] {
        let n = plan.targets.iter().filter(|t| t.action == action).count();
        if n > 0 {
            parts.push(format!("{n} {}", if action == "create" { "new" } else { action }));
        }
    }
    parts.join(" · ")
}

fn servers_word(n: usize) -> String {
    format!("{n} Server{}", if n == 1 { "" } else { "s" })
}

/// The side pane for a deployment: where it runs, or its plan once
/// reviewed.
pub fn deployment_side(s: &AppState, d: &FleetDeployment, plan: Option<&FleetPlan>) {
    s.set_list_side_title(d.name.as_str().into());
    let open = button("fl-open", "Open Deployment", false);
    match plan {
        Some(plan) => {
            let go = changing(plan).len();
            s.set_list_side_columns(columns(&[("Server", 150.0), ("Action", 100.0), ("Note", 170.0)]));
            s.set_list_side_rows(crate::rows::model(plan.targets.iter().map(plan_row).collect()));
            s.set_list_side_empty("The deployment targets no servers.".into());
            let after = if go == 0 { "Nothing to deploy." } else { "Deploying skips blocked servers; each deploy shows on Executions." };
            s.set_list_side_text(
                format!("{}. {after} Variables and changed lines are never shown here; Open Deployment shows the diff in the browser.", plan_summary(d, plan))
                    .into(),
            );
            let mut buttons = vec![open];
            if go > 0 {
                buttons.push(button("fl-deploy-go", &format!("Deploy to {}", servers_word(go)), true));
            }
            s.set_list_side_buttons(super::model(buttons));
        }
        None => {
            let n = now();
            s.set_list_side_columns(columns(&[("Server", 150.0), ("Last Deploy", 120.0), ("When", 140.0)]));
            let rows = d
                .targets
                .iter()
                .map(|t| {
                    let (tag, tone) = super::backups::status(&t.state);
                    let at = t.deployed_at.as_deref().map(|x| when(x, n)).unwrap_or_else(|| "—".into());
                    row(&t.environment_id, vec![cell(t.environment.as_str(), "", 0), cell(tag, "", tone), cell(at, t.deployed_by.as_str(), 0)])
                })
                .collect();
            s.set_list_side_rows(crate::rows::model(rows));
            s.set_list_side_empty("Not deployed yet.".into());
            s.set_list_side_text(
                format!("Compose project {}. Review Plan shows what deploying would change on each server. Variables are never shown.", d.project).into(),
            );
            s.set_list_side_buttons(super::model(vec![open, button("fl-plan", "Review Plan", true)]));
        }
    }
}

fn group_side(s: &AppState, g: &FleetGroup) {
    s.set_list_side_title(g.name.as_str().into());
    let rows = g
        .members
        .iter()
        .map(|m| {
            row(&m.id, vec![cell(m.name.as_str(), if m.edge { "Edge agent" } else { "" }, 0), cell(if m.explicit { "Chosen" } else { "Tag match" }, "", 0)])
        })
        .collect();
    s.set_list_side_rows(crate::rows::model(rows));
    s.set_list_side_empty("No servers match this group yet.".into());
    s.set_list_side_text(if g.kind == "edge" { "An Edge group holds agent-managed servers only." } else { "" }.into());
    s.set_list_side_buttons(ModelRc::default());
}

fn job_side(s: &AppState, j: &EdgeJob) {
    s.set_list_side_title(j.name.as_str().into());
    let n = now();
    let (rows, text) = match &j.last_run {
        Some(r) => (
            r.targets
                .iter()
                .map(|t| {
                    let (tag, tone) = super::backups::status(&t.state);
                    row(&t.environment_id, vec![cell(t.environment.as_str(), "", 0), cell(tag, "", tone), cell(or_dash(&t.problem), "", 0)])
                })
                .collect(),
            format!(
                "Last run {} by {} ({}). Image {}. Each server's output shows on Executions.",
                when(&r.started_at, n),
                or_dash(&r.actor),
                r.trigger,
                or_dash(&j.image)
            ),
        ),
        None => (vec![], format!("Not run yet. Image {}.", or_dash(&j.image))),
    };
    s.set_list_side_rows(crate::rows::model(rows));
    s.set_list_side_empty("No servers in the last run.".into());
    s.set_list_side_text(text.into());
    s.set_list_side_buttons(ModelRc::default());
}

fn policy_side(s: &AppState, x: &FleetPolicy) {
    s.set_list_side_title(x.name.as_str().into());
    let mut rows = vec![];
    let mut text = if x.enforce { "Enforced: deploys that break it are blocked." } else { "Report only." }.to_string();
    if let Some(r) = &x.report {
        for f in &r.findings {
            rows.push(row(
                &f.environment_id,
                vec![cell(f.environment.as_str(), "", 0), cell("Finding", f.rule.as_str(), 3), cell(f.message.as_str(), f.resource.as_str(), 0)],
            ));
        }
        for d in &r.drift {
            rows.push(row(
                &d.environment_id,
                vec![cell(d.environment.as_str(), "", 0), cell("Drift", title_case(&d.state), 2), cell(d.deployment.as_str(), "", 0)],
            ));
        }
        if !r.problems.is_empty() {
            text = format!("{text} {}", r.problems.join(" "));
        }
        if !r.drift.is_empty() {
            text = format!("{text} Remediate deploys the expected definitions again.");
        }
    }
    s.set_list_side_rows(crate::rows::model(rows));
    s.set_list_side_empty(if x.report.is_some() { "Every server complies." } else { "Not checked yet. Check Now checks it." }.into());
    s.set_list_side_text(text.into());
    s.set_list_side_buttons(ModelRc::default());
}

impl App {
    fn fleets_page<R>(&self, f: impl FnOnce(&Page) -> R) -> Option<R> {
        self.with_ops(|o| match o {
            Ops::Fleets(p) => Some(f(p)),
            _ => None,
        })
        .flatten()
    }

    /// A row was chosen (or reloaded): its side pane.
    pub(super) fn fleets_selected(&self, i: usize) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let plan = self.ops.borrow().plan.clone();
        self.fleets_page(|p| match p.tab {
            0 => p.groups.get(i).map(|g| group_side(&s, g)),
            1 => p.deployments.get(i).map(|d| deployment_side(&s, d, plan.as_ref().filter(|(id, _)| *id == d.id).map(|(_, x)| x))),
            2 => p.jobs.get(i).map(|j| job_side(&s, j)),
            _ => p.policies.as_ref().and_then(|l| l.get(i)).map(|x| policy_side(&s, x)),
        });
    }

    pub(super) fn fleets_action(&self, id: &str, i: Option<usize>) -> bool {
        if !id.starts_with("fl-") {
            return false;
        }
        if id == "fl-open" {
            self.open_browser("/#Fleets");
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
    use wmi_desktop_core::fleets::{FleetMember, FleetTarget};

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
    fn counts_servers_and_states() {
        let p = page();
        assert_eq!(p.servers(&["g1".into(), "g2".into()], &["d".into(), "a".into()]), 4);
        assert_eq!(p.group_names(&["g1".into(), "g2".into()]), "Groups Edge sites, Lab");
        let target = |st: &str| FleetTarget { state: st.into(), ..Default::default() };
        let mut d = FleetDeployment { id: "d1".into(), targets: vec![target("succeeded")], ..Default::default() };
        assert_eq!(state(&p, &d), ("1 Drifted".to_string(), 2));
        d.targets.push(target("failed"));
        assert_eq!(state(&p, &d), ("1 Failed".to_string(), 3));
        d.id = "d2".into();
        d.targets.pop();
        assert_eq!(state(&p, &d), ("In Sync".to_string(), 1));
        let none = Page { policies: None, ..page() };
        assert_eq!(state(&none, &d).0, "Deployed");
    }

    #[test]
    fn plans_say_why_without_showing_values() {
        let t: PlanTarget = serde_json::from_str(r#"{"environment":"edge-muc-1","action":"blocked","missing":["SITE_ID"]}"#).unwrap();
        assert_eq!(plan_row(&t).cells.row_data(2).map(|c| c.text.to_string()), Some("Missing variable SITE_ID".into()));
        let u: PlanTarget = serde_json::from_str(r#"{"environment":"edge-ber-1","action":"update","diff":"- image: a:1\n+ image: a:2\n"}"#).unwrap();
        assert_eq!(plan_row(&u).cells.row_data(2).map(|c| c.text.to_string()), Some("+1 −1 lines".into()));
        let d = FleetDeployment { file: "main".into(), ..Default::default() };
        let plan = FleetPlan { commit: "4f2a91c0".into(), targets: vec![t, u] };
        assert_eq!(plan_summary(&d, &plan), "Plan at main@4f2a91c · 1 update · 1 blocked");
        assert_eq!(changing(&plan).len(), 1);
    }
}
