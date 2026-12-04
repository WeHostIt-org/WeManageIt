//! Backups as the web's page (web/src/modules/backups): Overview,
//! Policies, Snapshots, Recovery, Repositories, Coverage and Core
//! Database, each a tab of panels drawn by its own module. Every backup
//! route is for administrators.

use std::rc::Rc;

use slint::ModelRc;
use wemanageit::Client;
use wmi_desktop_core::models::Job;

use super::Ops;
use crate::rows::{or_dash, title_case};
use crate::{App, AppState, TableColumn, TableRow};

/// The web's sections, in the order an operator works through backups.
pub const TABS: [&str; 7] = ["Overview", "Policies", "Snapshots", "Recovery", "Repositories", "Coverage", "Core Database"];

/// The web's ResourceHeader meta.
pub const META: &str = "Servers' files, containers, whole machines and databases with restic, and snapshots of Core's own database";

/// The one tab an edition without backup policies keeps.
pub const CORE_ONLY: [&str; 1] = ["Core Database"];

/// Whether the shown edition serves backup policies. Without them the
/// page is Core Database alone, as the web's.
pub fn policies() -> bool {
    crate::nav::serves_module("backuppolicies")
}

/// The tabs the page shows.
pub fn tabs() -> &'static [&'static str] {
    if policies() {
        &TABS
    } else {
        &CORE_ONLY
    }
}

/// The page's meta, for the edition shown.
pub fn meta() -> &'static str {
    if policies() {
        META
    } else {
        "Snapshots of Core's own database"
    }
}

/// The tab drawn for a shown tab's index.
fn drawn(tab: i32) -> i32 {
    if policies() {
        tab
    } else {
        TABS.len() as i32 - 1
    }
}

/// What an edition without backup policies says above Core Database.
pub fn not_included() -> String {
    let product = crate::nav::product();
    format!(
        "Backups of your servers' files, containers, machines and databases are part of the full WeManageIt, and of WeRecoverIt. {product} keeps snapshots of its own database here."
    )
}

thread_local! {
    /// The policy Snapshots shows, chosen from the Overview.
    static POLICY: std::cell::RefCell<String> = const { std::cell::RefCell::new(String::new()) };
}

/// Opens Snapshots for one policy, as the web's onSnapshots.
pub fn snapshots_of(app: &App, policy: &str) {
    POLICY.with(|p| *p.borrow_mut() = policy.to_string());
    super::bksnapshots::start_with(policy);
    app.ops_tab(2);
}

/// The policy Snapshots was opened for ("" for every policy).
pub fn snapshot_policy() -> String {
    POLICY.with(|p| p.borrow().clone())
}

pub enum Page {
    Overview(Box<super::bkoverview::Overview>),
    Policies(Box<super::bkpolicies::Data>),
    Snapshots(Box<super::bksnapshots::Data>),
    Repositories(Box<super::bkrepos::Data>),
    Recovery(Box<super::bkrecovery::Data>),
    Coverage(Box<super::bkcoverage::Data>),
    Core(Box<super::bkcore::Data>),
}

impl Page {
    pub fn len(&self) -> usize {
        match self {
            Page::Overview(o) => o.d["recent"].as_array().map_or(0, Vec::len),
            Page::Policies(d) => d.policies.len(),
            Page::Snapshots(d) => d.page["items"].as_array().map_or(0, Vec::len),
            Page::Repositories(d) => d.repositories.len(),
            Page::Recovery(d) => d.items.len(),
            Page::Coverage(_) => 0,
            Page::Core(d) => d.d["snapshots"].as_array().map_or(0, Vec::len),
        }
    }
}

pub fn hint(_tab: i32) -> &'static str {
    ""
}

pub fn empty(_tab: i32) -> &'static str {
    ""
}

/// Every tab is panels, as the web's; none uses the list's table.
pub fn table(_tab: i32) -> ModelRc<TableColumn> {
    ModelRc::default()
}

pub fn setup(s: &AppState, _tab: i32) {
    crate::panels::frame(s);
    s.set_list_tabs(crate::kube::strings(&tabs().iter().map(|t| t.to_string()).collect::<Vec<_>>()));
    s.set_list_crumbs(crate::kube::strings(&["Backup & Recovery".into(), "Backups".into()]));
}

pub async fn fetch(client: &Client, tab: i32) -> wemanageit::Result<Page> {
    Ok(match drawn(tab) {
        0 => Page::Overview(Box::new(super::bkoverview::fetch(client).await?)),
        1 => Page::Policies(Box::new(super::bkpolicies::fetch(client).await?)),
        2 => Page::Snapshots(Box::new(super::bksnapshots::fetch(client).await?)),
        3 => Page::Recovery(Box::new(super::bkrecovery::fetch(client).await?)),
        4 => Page::Repositories(Box::new(super::bkrepos::fetch(client).await?)),
        5 => Page::Coverage(Box::new(super::bkcoverage::fetch(client).await?)),
        _ => Page::Core(Box::new(super::bkcore::fetch(client).await?)),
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

pub fn rows(s: &AppState, p: &Page, _keep: &dyn Fn(String) -> bool, _visible: &mut Vec<usize>, _table: &mut Vec<TableRow>) {
    match p {
        Page::Overview(o) => super::bkoverview::draw(s, o, META),
        Page::Policies(d) => super::bkpolicies::draw(s, d, META),
        Page::Repositories(d) => super::bkrepos::draw(s, d, META),
        Page::Recovery(d) => {
            if !super::bkwizard::draw(s) {
                super::bkrecovery::draw(s, d, META)
            }
        }
        Page::Coverage(d) => super::bkcoverage::draw(s, d, META),
        Page::Core(d) => super::bkcore::draw(s, d, meta()),
        Page::Snapshots(d) => super::bksnapshots::draw(s, d, META),
    }
}

pub(super) fn job(id: &str, label: &str) -> Job {
    Job { id: id.into(), label: label.into(), kind: "backup.run".into(), ..Default::default() }
}

/// A click on a Backups panel page, by the tab drawn.
pub fn panel_act(app: &Rc<App>, sid: &str, id: &str, row: i32, item: i32) {
    // A copy, so nothing is borrowed while a click opens another tab.
    let o = app.with_ops(|o| match o {
        Ops::Backups(Page::Overview(x)) => {
            Some(super::bkoverview::Overview { d: x.d.clone(), points: x.points.clone(), tests: x.tests.clone(), repos: x.repos.clone() })
        }
        _ => None,
    });
    if let Some(Some(o)) = o {
        super::bkoverview::act(app, &o, sid, id, row, item);
    }
}

/// A click on the Recovery tab.
pub fn recovery_act(app: &Rc<App>, sid: &str, id: &str, row: i32) {
    let d = app.with_ops(|o| match o {
        Ops::Backups(Page::Recovery(x)) => Some((**x).clone()),
        _ => None,
    });
    if let Some(Some(d)) = d {
        super::bkrecovery::act(app, &d, sid, id, row);
    }
}

/// A click on the Core Database tab.
pub fn core_act(app: &Rc<App>, sid: &str, id: &str, row: i32, item: i32) {
    let d = app.with_ops(|o| match o {
        Ops::Backups(Page::Core(x)) => Some((**x).clone()),
        _ => None,
    });
    if let Some(Some(d)) = d {
        super::bkcore::act(app, &d, sid, id, row, item);
    }
}

impl App {
    pub(super) fn backups_selected(&self, _i: usize) {}

    pub(super) fn backups_activated(&self, _i: usize) {}

    pub(super) fn backups_action(&self, _id: &str, _i: Option<usize>) -> bool {
        false
    }

    pub(super) fn backups_side(&self, _row: i32) {}
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn says_how_a_run_went() {
        assert_eq!(status("passed"), ("Passed".to_string(), 1));
        assert_eq!(status("error"), ("Failed".to_string(), 3));
    }
}
