//! Backups (mockup 17): the dashboard, policies with Run Now, snapshots
//! with Restore (mockup 18, restore.rs) and restore tests. Every backup
//! route is for administrators.

use serde_json::json;
use slint::{ComponentHandle, ModelRc};
use wemanageit::{path, Client};
use wmi_desktop_core::models::Job;
use wmi_desktop_core::ops::{BackupDashboard, BackupPolicy, BackupRun, RestoreTest, SnapshotPage};

use super::{ago, model, now, row_button, took, when, Ops};
use crate::pages::Data;
use crate::rows::{bytes, cell, or_dash, row, title_case};
use crate::{on_ui, App, AppState, Stat, TableColumn, TableRow};

pub const TABS: [&str; 4] = ["Overview", "Policies", "Snapshots", "Restore Tests"];

pub enum Page {
    Overview(Box<BackupDashboard>),
    Policies(Vec<BackupPolicy>),
    Snapshots(Box<SnapshotPage>),
    Tests(Vec<RestoreTest>),
}

impl Page {
    pub fn len(&self) -> usize {
        match self {
            Page::Overview(d) => d.recent.len(),
            Page::Policies(l) => l.len(),
            Page::Snapshots(p) => p.items.len(),
            Page::Tests(l) => l.len(),
        }
    }
}

pub fn hint(tab: i32) -> &'static str {
    match tab {
        1 => "Choose a policy to see its last 50 runs · Run Now queues a backup · edit policies in the browser",
        2 => "Enter or Restore… restores a snapshot · Browse Files and holds are in the browser",
        3 => "Choosing a test follows its output",
        _ => "Choosing a run follows its output · Repositories, Coverage, Recovery and Core Database stay in the browser",
    }
}

pub fn empty(tab: i32) -> &'static str {
    match tab {
        1 => "No backup policies yet. Add one in the browser.",
        2 => "No snapshots match.",
        3 => "No restore tests yet.",
        _ => "No backup runs yet.",
    }
}

pub fn table(tab: i32) -> ModelRc<TableColumn> {
    use crate::rows::columns;
    match tab {
        1 => columns(&[("Policy", 280.0), ("Server", 160.0), ("State", 120.0), ("Last Run", 180.0), ("Next Run", 180.0)]),
        2 => columns(&[("Snapshot", 200.0), ("Policy", 180.0), ("Host", 150.0), ("Size", 110.0), ("Files", 100.0), ("Restore Test", 170.0), ("Hold", 100.0)]),
        3 => columns(&[("Test", 200.0), ("Policy", 180.0), ("Server", 150.0), ("Result", 120.0), ("Verified", 160.0), ("Took", 90.0)]),
        _ => columns(&[("Recent Run", 240.0), ("Server", 140.0), ("Result", 120.0), ("Added", 100.0), ("Started", 160.0), ("Took", 80.0)]),
    }
}

pub fn setup(s: &AppState, tab: i32) {
    match tab {
        0 => {
            s.set_list_side_title("Needs Attention".into());
            s.set_list_side_columns(crate::rows::columns(&[("State", 100.0), ("What", 230.0)]));
            s.set_list_side_width(380.0);
            s.set_list_side_button_width(96.0);
            s.set_list_side_empty("Nothing needs you right now.".into());
        }
        1 => {
            super::toolbar(s, vec![row_button("run-now", "Run Now", true)]);
            s.set_list_side_title("Recent Runs".into());
            s.set_list_side_columns(crate::rows::columns(&[("Run", 170.0), ("Result", 120.0)]));
            s.set_list_side_width(330.0);
            s.set_list_side_empty("Choose a policy to see its runs.".into());
        }
        2 => super::toolbar(s, vec![row_button("restore", "Restore…", true), row_button("browse", "Browse Files", false)]),
        _ => {}
    }
}

pub async fn fetch(client: &Client, tab: i32) -> wemanageit::Result<Page> {
    Ok(match tab {
        1 => Page::Policies(super::list(client, "/api/backup-policies", &[]).await?),
        2 => Page::Snapshots(Box::new(client.call_as("GET", "/api/backup-snapshots", &[("limit", "200")], None).await?)),
        3 => Page::Tests(super::list(client, "/api/backup-restore-tests", &[("limit", "200")]).await?),
        _ => Page::Overview(Box::new(client.call_as("GET", "/api/backup-dashboard", &[], None).await?)),
    })
}

/// A run's or test's status as a tag.
pub fn status(st: &str) -> (String, i32) {
    match st {
        "succeeded" | "success" | "passed" | "ok" => (title_case(st), 1),
        "failed" | "error" => ("Failed".into(), 3),
        "partial" | "warning" => ("Partial".into(), 2),
        "running" | "queued" | "started" => (title_case(st), 4),
        other => (title_case(or_dash(other)), 0),
    }
}

/// The Overview's cards: policies, runs that succeeded and failed in the
/// last 7 days, and what is kept.
fn stats(d: &BackupDashboard) -> Vec<Stat> {
    let week = &d.trend[d.trend.len().saturating_sub(7)..];
    let ok: i64 = week.iter().map(|t| t.succeeded).sum();
    let failed: i64 = week.iter().map(|t| t.failed + t.partial).sum();
    let card = |label: &str, value: String, detail: String, tone: i32| Stat { label: label.into(), value: value.into(), detail: detail.into(), tone };
    vec![
        card("Policies", d.policies.to_string(), format!("{} enabled", d.enabled_policies), 0),
        card("Succeeded", ok.to_string(), "Runs, last 7 days".into(), if ok > 0 { 1 } else { 0 }),
        card("Failed", failed.to_string(), "Runs, last 7 days".into(), if failed > 0 { 3 } else { 0 }),
        card("Snapshots", d.snapshots.to_string(), format!("{} stored in {} repositories", bytes(d.stored_bytes), d.repositories), 0),
    ]
}

/// A Needs Attention item's tag, from the server's reason.
fn attention_tag(reason: &str) -> (&'static str, i32) {
    let r = reason.to_lowercase();
    if r.contains("fail") || r.contains("error") {
        ("Failed", 3)
    } else if r.contains("overdue") || r.contains("no successful") || r.contains("stale") {
        ("Overdue", 2)
    } else if r.contains("test") {
        ("Untested", 2)
    } else if r.contains("disabled") || r.contains("off") {
        ("Disabled", 0)
    } else {
        ("Attention", 2)
    }
}

pub fn rows(s: &AppState, p: &Page, keep: &dyn Fn(String) -> bool, visible: &mut Vec<usize>, table: &mut Vec<TableRow>) {
    let now = now();
    match p {
        Page::Overview(d) => {
            for (i, r) in d.recent.iter().enumerate() {
                if keep(format!("{} {} {}", r.policy_name, r.server, r.status)) {
                    let (tag, tone) = status(&r.status);
                    visible.push(i);
                    table.push(row(
                        &r.id,
                        vec![
                            cell(r.policy_name.as_str(), title_case(&r.trigger), 0),
                            cell(or_dash(&r.server), "", 0),
                            cell(tag, "", tone),
                            cell(if r.bytes_added > 0 { bytes(r.bytes_added) } else { "—".into() }, "", 0),
                            cell(when(&r.started_at, now), "", 0),
                            cell(took(&r.started_at, r.finished_at.as_deref()), "", 0),
                        ],
                    ));
                }
            }
            s.set_stats(model(stats(d)));
            let side = d
                .attention
                .iter()
                .map(|a| {
                    let (tag, tone) = attention_tag(&a.reason);
                    let mut r = row(&a.policy_id, vec![cell(tag, "", tone), cell(a.policy_name.as_str(), a.reason.as_str(), 0)]);
                    r.button = "Run Now".into();
                    r
                })
                .collect();
            s.set_list_side_rows(crate::rows::model(side));
        }
        Page::Policies(list) => {
            for (i, x) in list.iter().enumerate() {
                if keep(format!("{} {}", x.name, x.server)) {
                    visible.push(i);
                    let last = x.last_run.as_ref().and_then(|v| v.get("startedAt").or_else(|| v.get("at"))).and_then(|v| v.as_str()).unwrap_or("");
                    let last_status = x.last_run.as_ref().and_then(|v| v.get("status")).and_then(|v| v.as_str()).unwrap_or("");
                    let (tag, tone) = if last_status.is_empty() { ("—".to_string(), 0) } else { status(last_status) };
                    table.push(row(
                        &x.id,
                        vec![
                            cell(x.name.as_str(), if x.schedule.is_empty() { "Manual only".to_string() } else { x.schedule.clone() }, 0),
                            cell(or_dash(&x.server), "", 0),
                            if x.enabled { cell("Enabled", "", 1) } else { cell("Disabled", "", 0) },
                            cell(if last.is_empty() { tag.clone() } else { when(last, now) }, if last.is_empty() { String::new() } else { tag }, tone),
                            cell(x.next_run.as_deref().map(|t| when(t, now)).unwrap_or_else(|| "—".into()), "", 0),
                        ],
                    ));
                }
            }
        }
        Page::Snapshots(page) => {
            for (i, x) in page.items.iter().enumerate() {
                if keep(format!("{} {} {} {}", x.snapshot, x.policy_name, x.host, x.paths.join(" "))) {
                    visible.push(i);
                    let test = match &x.last_test {
                        Some(t) => {
                            let (tag, tone) = status(&t.status);
                            cell(format!("{tag} {} ago", ago(&t.at, now)), "", tone)
                        }
                        None => cell("Not tested", "", 0),
                    };
                    table.push(row(
                        &x.id,
                        vec![
                            cell(when(&x.time, now), x.snapshot.chars().take(8).collect::<String>(), 0),
                            cell(or_dash(&x.policy_name), x.repository_name.as_str(), 0),
                            cell(or_dash(&x.host), "", 0),
                            cell(bytes(x.bytes), "", 0),
                            cell(x.files.to_string(), "", 0),
                            test,
                            if x.hold.is_some() { cell("Held", "", 4) } else { cell("", "", 0) },
                        ],
                    ));
                }
            }
            if !page.next_cursor.is_empty() {
                s.set_list_hint("The newest 200 snapshots are shown · older ones are in the browser · Enter or Restore… restores one".into());
            }
        }
        Page::Tests(list) => {
            for (i, x) in list.iter().enumerate() {
                if keep(format!("{} {} {}", x.policy, x.server, x.status)) {
                    visible.push(i);
                    let (tag, tone) = status(&x.status);
                    let seconds = x.seconds.round() as i64;
                    table.push(row(
                        &x.id,
                        vec![
                            cell(when(&x.started_at, now), x.snapshot.chars().take(8).collect::<String>(), 0),
                            cell(or_dash(&x.policy), "", 0),
                            cell(or_dash(&x.server), "", 0),
                            cell(tag, if x.problem_count > 0 { format!("{} problems", x.problem_count) } else { String::new() }, tone),
                            cell(format!("{} files", x.verified), bytes(x.verified_bytes), 0),
                            cell(format!("{}:{:02}", seconds / 60, seconds % 60), "", 0),
                        ],
                    ));
                }
            }
        }
    }
}

fn job(id: &str, label: &str) -> Job {
    Job { id: id.into(), label: label.into(), kind: "backup.run".into(), ..Default::default() }
}

impl App {
    fn backups_page<R>(&self, f: impl FnOnce(&Page) -> R) -> Option<R> {
        self.with_ops(|o| match o {
            Ops::Backups(p) => Some(f(p)),
            _ => None,
        })
        .flatten()
    }

    pub(super) fn backups_selected(&self, i: usize) {
        enum Next {
            Job(Box<Job>),
            Runs(String),
        }
        let next = self.backups_page(|p| match p {
            Page::Overview(d) => {
                d.recent.get(i).filter(|r| !r.job_id.is_empty()).map(|r| Next::Job(Box::new(job(&r.job_id, &format!("Backup {}", r.policy_name)))))
            }
            Page::Tests(l) => l.get(i).filter(|t| !t.job_id.is_empty()).map(|t| Next::Job(Box::new(job(&t.job_id, &format!("Restore Test {}", t.policy))))),
            Page::Policies(l) => l.get(i).map(|x| Next::Runs(x.id.clone())),
            Page::Snapshots(_) => None,
        });
        match next.flatten() {
            Some(Next::Job(j)) => self.show_job(&j),
            Some(Next::Runs(id)) => self.policy_runs(id),
            None => {}
        }
    }

    pub(super) fn backups_activated(&self, i: usize) {
        let snapshot = self.backups_page(|p| match p {
            Page::Snapshots(page) => page.items.get(i).cloned(),
            _ => None,
        });
        match snapshot.flatten() {
            Some(x) => self.open_restore(x),
            None => self.backups_selected(i),
        }
    }

    pub(super) fn backups_action(&self, id: &str, i: Option<usize>) -> bool {
        match id {
            "run-now" => {
                let policy = i.and_then(|i| {
                    self.backups_page(|p| if let Page::Policies(l) = p { l.get(i).map(|x| (x.id.clone(), x.name.clone())) } else { None }).flatten()
                });
                if let Some((id, name)) = policy {
                    self.run_stack(path("/api/backup-policies/{id}/run", &[("id", &id)]), &name, json!({}), "Run Now");
                }
                true
            }
            "restore" => {
                if let Some(i) = i {
                    self.backups_activated(i);
                }
                true
            }
            "browse" => {
                self.open_browser("/#Backups");
                true
            }
            _ => false,
        }
    }

    /// A Needs Attention button runs that policy now; a policy's run
    /// follows its output.
    pub(super) fn backups_side(&self, row: i32) {
        let Some(r) = usize::try_from(row).ok() else { return };
        let attention = self
            .backups_page(|p| if let Page::Overview(d) = p { d.attention.get(r).map(|a| (a.policy_id.clone(), a.policy_name.clone())) } else { None })
            .flatten();
        if let Some((id, name)) = attention {
            self.run_stack(path("/api/backup-policies/{id}/run", &[("id", &id)]), &name, json!({}), "Run Now");
            return;
        }
        let run = self.ops.borrow().side.get(r).cloned();
        if let Some((id, label)) = run {
            self.show_job(&job(&id, &label));
        }
    }

    /// Fills the side pane with a policy's last runs.
    fn policy_runs(&self, id: String) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let policy: wemanageit::Result<BackupPolicy> = client.call_as("GET", &path("/api/backup-policies/{id}", &[("id", &id)]), &[], None).await;
            on_ui(move |app, ui| {
                let s = ui.global::<AppState>();
                if !matches!(&*app.data.borrow(), Data::Ops(o) if matches!(**o, Ops::Backups(Page::Policies(_)))) {
                    return;
                }
                match policy {
                    Ok(p) => {
                        let now = now();
                        let runs: Vec<&BackupRun> = p.runs.iter().collect();
                        app.ops.borrow_mut().side = runs.iter().map(|r| (r.job_id.clone(), format!("Backup {}", p.name))).collect();
                        let rows = runs
                            .iter()
                            .map(|r| {
                                let (tag, tone) = status(&r.status);
                                row(&r.id, vec![cell(when(&r.started_at, now), title_case(&r.trigger), 0), cell(tag, r.error.as_str(), tone)])
                            })
                            .collect();
                        s.set_list_side_title(format!("Recent Runs · {}", p.name).into());
                        s.set_list_side_rows(crate::rows::model(rows));
                        s.set_list_side_empty("No runs yet. Run Now starts one.".into());
                    }
                    Err(e) => s.set_list_side_empty(crate::pages::explain(&e).into()),
                }
            });
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn counts_the_last_week() {
        let d: BackupDashboard = serde_json::from_str(
            r#"{"policies":9,"enabledPolicies":8,"snapshots":412,"storedBytes":1000,"repositories":2,
            "trend":[{"day":"a","succeeded":9,"failed":5},{"day":"b","succeeded":4,"failed":1,"partial":1}]}"#,
        )
        .unwrap();
        let s = stats(&d);
        assert_eq!((s[1].value.as_str(), s[2].value.as_str()), ("13", "7"));
        assert_eq!(attention_tag("repository locked: run failed").0, "Failed");
        assert_eq!(status("passed"), ("Passed".to_string(), 1));
    }
}
