//! The Operations pages (mockups 17–23): Backups, Status, Incidents,
//! On-Call, the Change Calendar and Approvals, and Fleets (mockup 24, under
//! Infrastructure), which works the same way. Each area lives in its own
//! file; this one routes the list page's events to them and holds what they
//! share: the side form, times and the page state.

mod approvals;
pub(crate) mod backups;
pub(crate) mod bkcore;
pub(crate) mod bkcoverage;
pub(crate) mod bkoverview;
pub(crate) mod bkpolicies;
pub(crate) mod bkrecovery;
pub(crate) mod bkrepos;
pub(crate) mod bksnapshots;
pub(crate) mod bkwizard;
pub mod catalog;
mod changes;
pub(crate) mod contacts;
pub mod demo;
mod fleets;
pub(crate) mod incidents;
pub(crate) mod oncall;
pub(crate) mod status;
// Incidents.
pub(crate) mod inbound;
pub(crate) mod incidentrules;
pub(crate) mod incoverview;
pub(crate) mod increports;
// Status.
pub(crate) mod statusoverview;
mod statussettings;
mod vantage;
// Notifications.
pub(crate) mod addonspage;
pub(crate) mod alertspage;
pub(crate) mod channelspage;
pub(crate) mod deliveriespage;
pub(crate) mod eventspage;
pub(crate) mod mynotify;
pub(crate) mod notifyboard;
pub(crate) mod notifyconfig;
mod notifyevents;
pub(crate) mod routespage;
pub(crate) mod sourcespage;
pub(crate) mod subscriberspage;
// Integrations.
mod apiref;
pub(crate) mod gitrepos;
pub(crate) mod gitwebhooks;
mod imports;
pub(crate) mod market;
pub(crate) mod marketplace;
pub(crate) mod registries;
pub(crate) mod sharedconfig;
// Automation.
mod aiusage;
pub(crate) mod apps;
pub(crate) mod correlations;
pub(crate) mod datasources;
pub(crate) mod dependencies;
pub(crate) mod embedpolicy;
pub(crate) mod fileconnections;
pub(crate) mod httproutes;
pub(crate) mod ingestion;
pub(crate) mod logs;
pub(crate) mod metrics;
pub(crate) mod obstime;
pub(crate) mod pipelines;
pub(crate) mod profiles;
pub(crate) mod protocols;
pub(crate) mod rules;
pub(crate) mod shares;
pub(crate) mod shareusers;
pub(crate) mod silences;
pub(crate) mod siteassets;
pub(crate) mod sitechanges;
pub(crate) mod sitereleases;
pub(crate) mod sitereport;
pub(crate) mod snapshots;
pub(crate) mod telemetry;
pub(crate) mod traces;
pub(crate) mod versions;
pub(crate) mod webapps;
pub(crate) mod websites;
pub(crate) mod wscommon;
pub(crate) mod wsfolders;
pub(crate) mod wshome;
pub(crate) mod wssettings;
pub(crate) mod wstrash;
// Infrastructure.
mod resources;
// Security.
mod activity;
// Observe.
// Websites.
pub(crate) mod sitecommon;
// File Sharing.
// Observe (mockups 48–57).
pub mod chart;
mod cost;
mod dashboards;
pub(crate) mod slos;
// Automation (mockups 31–47).
pub(crate) mod builds;
pub(crate) mod checkouts;
pub(crate) mod connections;
pub(crate) mod datatables;
pub(crate) mod delivery;
mod flows;
pub(crate) mod gitops;
pub(crate) mod procedures;
pub(crate) mod promotions;
pub(crate) mod runbooks;
pub(crate) mod schedules;
pub(crate) mod storage;
pub(crate) mod triggers;
pub(crate) mod workers;
// Security & Access (mockups 25–30).
pub(crate) mod account;
pub(crate) mod cmpwork;
pub(crate) mod compliance;
pub(crate) mod draft;
pub(crate) mod fail2ban;
pub(crate) mod idaccess;
pub(crate) mod idelevation;
pub(crate) mod identity;
pub(crate) mod idinspect;
pub(crate) mod idinvites;
pub(crate) mod idlifecycle;
pub(crate) mod idmappings;
pub(crate) mod idpolicy;
pub(crate) mod idprovider;
pub(crate) mod idreviews;
pub(crate) mod idscim;
pub(crate) mod idservices;
pub(crate) mod software;
pub(crate) mod vulnerabilities;
pub(crate) mod vulngov;
pub(crate) mod vulnplans;
pub(crate) mod vulnpolicy;

use std::rc::Rc;

use serde::de::DeserializeOwned;
use serde_json::Value;
use slint::{ComponentHandle, ModelRc, SharedString, VecModel};
use wemanageit::Client;

use crate::pages::{action, clear_side, Data};
use crate::{ActionItem, App, AppState, DeployParam, Section, TableColumn, TableRow};

/// What an Operations page loaded.
pub enum Ops {
    Backups(backups::Page),
    Status(status::Page),
    Incidents(incidents::Page),
    OnCall(oncall::Page),
    Changes(changes::Page),
    Approvals(approvals::Page),
    Fleets(fleets::Page),
    Catalog(catalog::Page),
}

impl Ops {
    pub fn len(&self) -> usize {
        match self {
            Ops::Backups(p) => p.len(),
            Ops::Status(p) => p.len(),
            Ops::Incidents(p) => p.len(),
            Ops::OnCall(p) => p.len(),
            Ops::Changes(p) => p.len(),
            Ops::Approvals(p) => p.len(),
            Ops::Fleets(p) => p.len(),
            Ops::Catalog(p) => p.len(),
        }
    }
}

/// What the Operations pages remember between loads.
#[derive(Default)]
pub struct OpsState {
    /// The side form's fields and what was typed or chosen.
    pub form: Vec<Field>,
    /// What each side-table row opens: an id and a label.
    pub side: Vec<(String, String)>,
    /// The record a detail page shows, such as an incident's id.
    pub focus: String,
    /// The row the side form belongs to, so a reload keeps what was typed.
    pub form_owner: String,
    /// The day and item chosen on the Change Calendar.
    pub pick: Option<(i32, i32)>,
    /// The approvals already seen waiting, so only new ones are announced.
    pub seen_approvals: Option<std::collections::HashSet<String>>,
    /// The fleet deployment plan last reviewed, by deployment id.
    pub plan: Option<(String, wmi_desktop_core::fleets::FleetPlan)>,
    /// An Edge job's runs, by job id.
    pub runs: Option<(String, Vec<wmi_desktop_core::fleets::EdgeRun>)>,
    /// A catalog page's item detail, by id.
    pub detail: Option<(String, Value)>,
    /// The button pressed once and waiting to be pressed again to confirm.
    pub armed: String,
    /// The chosen row's chart answer: its id and what Core sent.
    pub chart: Option<(String, Value)>,
    /// The id of the catalog row chosen last.
    pub chosen: String,
    /// The side row whose button was pressed, while its act runs.
    pub side_row: Option<usize>,
}

/// A field in the side form: its key, label, choices and value.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Field {
    pub key: String,
    pub label: String,
    pub hint: String,
    /// The values behind a choice's labels; empty for typed text.
    pub values: Vec<String>,
    pub labels: Vec<String>,
    pub value: String,
}

impl Field {
    pub fn text(key: &str, label: &str, hint: &str, value: &str) -> Field {
        Field { key: key.into(), label: label.into(), hint: hint.into(), value: value.into(), ..Default::default() }
    }

    pub fn choice(key: &str, label: &str, options: &[(&str, &str)], value: &str) -> Field {
        Field {
            key: key.into(),
            label: label.into(),
            values: options.iter().map(|o| o.0.to_string()).collect(),
            labels: options.iter().map(|o| o.1.to_string()).collect(),
            value: value.into(),
            ..Default::default()
        }
    }

    pub(super) fn param(&self) -> DeployParam {
        let chosen = self.values.iter().position(|v| *v == self.value).unwrap_or(0) as i32;
        DeployParam {
            label: self.label.as_str().into(),
            hint: self.hint.as_str().into(),
            kind: if self.values.is_empty() { 0 } else { 2 },
            value: self.value.as_str().into(),
            options: ModelRc::new(VecModel::from(self.labels.iter().map(|l| SharedString::from(l.as_str())).collect::<Vec<_>>())),
            chosen,
            required: false,
        }
    }
}

/// Connects the Operations callbacks.
pub fn wire(app: &Rc<App>, s: &AppState) {
    let a = app.clone();
    s.on_side_form_edited(move |i, text| a.side_form_edited(i, &text));
    let a = app.clone();
    s.on_side_form_chosen(move |i, c| a.side_form_chosen(i, c));
    let a = app.clone();
    s.on_compose_sent(move || a.ops_compose());
    let a = app.clone();
    s.on_cal_step(move |dir| a.cal_step(dir));
    let a = app.clone();
    s.on_cal_chosen(move |d, e| a.cal_chosen(d, e));
    market::wire(app, s);
}

pub fn is_ops(section: Section) -> bool {
    matches!(
        section,
        Section::Backups
            | Section::Status
            | Section::Incidents
            | Section::Incident
            | Section::Oncall
            | Section::Changes
            | Section::Approvals
            | Section::Fleets
            | Section::Catalog
    )
}

/// The live-update key whose changes refresh a section.
pub fn live_key(section: Section) -> &'static str {
    match section {
        Section::Status => "api:/uptime",
        Section::Incidents | Section::Incident => "api:/incidents",
        Section::Oncall => "api:/oncall",
        Section::Changes => "api:/changes",
        Section::Approvals => "api:/approvals",
        Section::Fleets => "api:/fleets",
        Section::Catalog => catalog::current().live,
        _ => "",
    }
}

pub type Heading = (&'static str, &'static str, &'static str, &'static [&'static str], Vec<ActionItem>, &'static str);

/// A section's breadcrumb, title, description, tabs, toolbar and hint.
pub fn heading(section: Section) -> Heading {
    match section {
        Section::Backups => ("Operations › Backup & Recovery", "Backups", backups::meta(), backups::tabs(), vec![], backups::hint(0)),
        Section::Status => (
            "Operations › Status",
            "Status",
            "Your status pages, the incidents posted on them and planned maintenance.",
            &status::TABS,
            vec![],
            status::hint(0),
        ),
        Section::Incidents => (
            "Operations › Incidents",
            "Incidents",
            "Incidents open from alerts by your incident rules, from inbound integrations, or by hand.",
            &incidents::TABS,
            vec![],
            incidents::hint(section),
        ),
        Section::Oncall => (
            "Operations › On-Call",
            "On-Call",
            "Who is on call now, your shifts and the escalation policies that page people.",
            &oncall::TABS,
            vec![],
            oncall::hint(0),
        ),
        Section::Changes => (
            "Operations › Change Calendar",
            "Change Calendar",
            "What changed, what is planned and when changes are frozen.",
            &changes::TABS,
            vec![],
            changes::hint(0),
        ),
        Section::Approvals => (
            "Operations › Approvals",
            "Approvals",
            "Runs, changes and deploys waiting for someone to approve them.",
            &approvals::TABS,
            vec![],
            approvals::hint(0),
        ),
        Section::Fleets => (
            "Infrastructure › Fleets",
            "Fleets",
            "Group environments by stage, customer, site or business unit, then deploy, run jobs and govern them as one.",
            &fleets::TABS,
            vec![],
            fleets::hint(0),
        ),
        Section::Catalog => {
            let p = catalog::current();
            (p.crumb, p.title, p.description, p.tab_names, vec![], p.hint)
        }
        Section::Incident => ("Operations › Incidents", "Loading…", "", &incidents::DETAIL_TABS, vec![], incidents::hint(section)),
        _ => ("", "", "", &[], vec![], ""),
    }
}

pub fn columns(section: Section, tab: i32) -> ModelRc<TableColumn> {
    match section {
        Section::Backups => backups::table(tab),
        Section::Status => status::table(tab),
        Section::Incidents | Section::Incident => incidents::table(section, tab),
        Section::Oncall => oncall::table(tab),
        Section::Changes => changes::table(tab),
        Section::Approvals => approvals::table(tab),
        Section::Fleets => fleets::table(tab),
        Section::Catalog => catalog::columns_of(tab),
        _ => ModelRc::default(),
    }
}

/// What an empty list says.
pub fn empty(section: Section, tab: i32) -> &'static str {
    match section {
        Section::Backups => backups::empty(tab),
        Section::Status => status::empty(tab),
        Section::Incidents | Section::Incident => incidents::empty(section, tab),
        Section::Oncall => oncall::empty(tab),
        Section::Changes => changes::empty(tab),
        Section::Approvals => approvals::empty(tab),
        Section::Fleets => fleets::empty(tab).1,
        Section::Catalog => catalog::empty(tab),
        _ => "Nothing to show.",
    }
}

/// The web app's page for a section.
pub fn web(section: Section, tab: i32, focus: &str) -> String {
    match section {
        Section::Incidents | Section::Incident => incidents::web(section, focus),
        Section::Backups => "/#Backups".into(),
        Section::Status => status::web(tab).into(),
        Section::Oncall => oncall::web(tab).into(),
        Section::Changes => changes::web(tab).into(),
        Section::Approvals => "/#Approvals".into(),
        Section::Fleets => "/#Fleets".into(),
        Section::Catalog => catalog::current().web.into(),
        _ => String::new(),
    }
}

/// Fetches a section's tab.
pub async fn fetch(client: &Client, section: Section, tab: i32, focus: String) -> wemanageit::Result<(Data, Option<String>)> {
    let ops = match section {
        Section::Backups => Ops::Backups(backups::fetch(client, tab).await?),
        Section::Status => Ops::Status(status::fetch(client, tab).await?),
        Section::Incidents | Section::Incident => Ops::Incidents(incidents::fetch(client, section, tab, &focus).await?),
        Section::Oncall => Ops::OnCall(oncall::fetch(client, tab).await?),
        Section::Approvals => Ops::Approvals(approvals::fetch(client, tab).await?),
        Section::Fleets => Ops::Fleets(fleets::fetch(client, tab).await?),
        Section::Catalog => Ops::Catalog(catalog::fetch(client, tab, focus == "admin").await?),
        Section::Changes => Ops::Changes(changes::fetch(client, tab, focus.parse().unwrap_or(0)).await?),
        _ => return Ok((Data::None, None)),
    };
    Ok((Data::Ops(Box::new(ops)), None))
}

/// Reads a list the server sends bare or as `{items: […]}`.
pub(crate) async fn list<T: DeserializeOwned>(client: &Client, p: &str, query: &[(&str, &str)]) -> wemanageit::Result<Vec<T>> {
    let v = client.call("GET", p, query, None).await?;
    let items = match v {
        Value::Array(_) => v,
        Value::Object(mut o) => o.remove("items").unwrap_or(Value::Array(vec![])),
        _ => Value::Array(vec![]),
    };
    Ok(serde_json::from_value::<Option<Vec<T>>>(items)?.unwrap_or_default())
}

/// The open incidents, for the sidebar's count.
pub async fn open_incidents(client: &Client) -> Option<i32> {
    if !crate::nav::serves_module("incidents") {
        return None;
    }
    incidents::open_count(client).await
}

/// Clears what only Operations pages show, when any page opens.
pub fn clear(s: &AppState) {
    s.set_list_crumbs(ModelRc::default());
    if !s.get_list_card_title().is_empty() {
        s.set_list_card_title(SharedString::new());
        s.set_empty_title(SharedString::new());
        s.set_empty_text(SharedString::new());
    }
    s.set_list_side_facts(ModelRc::default());
    s.set_banner_title(SharedString::new());
    s.set_banner_actions(ModelRc::default());
    s.set_list_side_text(SharedString::new());
    s.set_list_side_form(ModelRc::default());
    s.set_list_side_buttons(ModelRc::default());
    s.set_compose_placeholder(SharedString::new());
    s.set_compose_text(SharedString::new());
    s.set_lanes(ModelRc::default());
    s.set_lane_days(ModelRc::default());
    s.set_cal_days(ModelRc::default());
}

// ---- Times -----------------------------------------------------------------

/// Seconds since 1970 of an RFC 3339 time.
pub fn secs(t: &str) -> Option<i64> {
    let days = crate::rows::days_from(t)?;
    let clock = t.get(11..19)?;
    let mut p = clock.split(':').map(|x| x.parse::<i64>().ok());
    let (h, m, sec) = (p.next()??, p.next()??, p.next()??);
    let rest = &t[19..];
    let rest = rest.trim_start_matches(|c: char| c == '.' || c.is_ascii_digit());
    let offset = match rest.as_bytes().first() {
        Some(b'+') | Some(b'-') if rest.len() >= 6 => {
            let sign = if rest.starts_with('-') { -1 } else { 1 };
            let oh: i64 = rest.get(1..3)?.parse().ok()?;
            let om: i64 = rest.get(4..6)?.parse().ok()?;
            sign * (oh * 3600 + om * 60)
        }
        _ => 0,
    };
    Some(days * 86_400 + h * 3600 + m * 60 + sec - offset)
}

pub fn now() -> i64 {
    std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map(|d| d.as_secs() as i64).unwrap_or(0)
}

/// A span of seconds as `6 min`, `4 h` or `3 d`.
pub fn span(seconds: i64) -> String {
    let s = seconds.max(0);
    if s < 60 {
        "just now".into()
    } else if s < 3600 {
        format!("{} min", s / 60)
    } else if s < 86_400 * 2 {
        format!("{} h", s / 3600)
    } else {
        format!("{} d", s / 86_400)
    }
}

/// How long ago a time was.
pub fn ago(t: &str, now: i64) -> String {
    secs(t).map(|x| span(now - x)).unwrap_or_else(|| "—".into())
}

/// A time as `Today 3:00 AM`, `Yesterday 11:00 PM` or the date and time, in
/// the person's date and time settings (crate::datetime).
pub fn when(t: &str, now: i64) -> String {
    let Some(x) = secs(t) else { return "—".into() };
    let off = crate::datetime::offset_minutes() as i64 * 60;
    let clock = crate::datetime::clock(x);
    match (now + off).div_euclid(86_400) - (x + off).div_euclid(86_400) {
        0 => format!("Today {clock}"),
        1 => format!("Yesterday {clock}"),
        -1 => format!("Tomorrow {clock}"),
        _ => crate::datetime::datetime(x),
    }
}

pub(crate) fn model<T: Clone + 'static>(items: Vec<T>) -> ModelRc<T> {
    ModelRc::new(VecModel::from(items))
}

pub(crate) fn is_admin(s: &AppState) -> bool {
    s.get_role_label() == "Administrator"
}

/// An operator or administrator: who may change things on Status pages.
pub(crate) fn is_operator(s: &AppState) -> bool {
    matches!(s.get_role_label().as_str(), "Administrator" | "Operator")
}

/// A tab's toolbar, side pane, hint and anything that is not a table.
pub fn setup(s: &AppState, section: Section, tab: i32) {
    clear(s);
    match section {
        Section::Backups => {
            backups::setup(s, tab);
            s.set_list_hint(if is_admin(s) { backups::hint(tab) } else { "Backups are for administrators." }.into());
        }
        Section::Status => status::setup(s, tab),
        Section::Approvals => {
            approvals::setup(s, tab);
            s.set_list_hint(approvals::hint(tab).into());
        }
        Section::Catalog => catalog::setup(s, tab),
        Section::Fleets => {
            fleets::setup(s, tab);
            s.set_list_hint(fleets::hint(tab).into());
        }
        Section::Changes => {
            changes::setup(s, tab);
            s.set_list_hint(changes::hint(tab).into());
        }
        Section::Oncall => {
            oncall::setup(s, tab);
            s.set_list_hint(oncall::hint(tab).into());
        }
        Section::Incidents => incidents::setup(s, section, tab),
        Section::Incident => {
            incidents::setup(s, section, tab);
            s.set_list_hint(incidents::hint(section).into());
        }
        _ => {}
    }
    page_heading(s, section, tab);
}

/// Status and On-Call are one desktop page each, but the web has a page per
/// sidebar item: each tab takes that page's title and description, and the
/// sidebar moves between them instead of tabs.
fn page_heading(s: &AppState, section: Section, tab: i32) {
    let (title, description) = match (section, tab) {
        (Section::Status, 1) => {
            ("Incidents", "When something goes wrong, tell the visitors of your status pages what is happening and keep them updated until it is resolved.")
        }
        (Section::Status, 2) => ("Maintenance", "Monitors in a window record maintenance instead of checking, and notify nobody"),
        (Section::Status, _) => {
            ("Status Pages", "Tell your users how your services are doing: public pages of monitors in groups, with incidents, your logo and your own styles.")
        }
        (Section::Oncall, 1) => ("On-Call", "A schedule says who is on call when: one or more rotations, with overrides for swaps and holidays."),
        (Section::Oncall, 2) => ("Escalation Policies", "Who is paged, in what order, until someone acknowledges."),
        (Section::Oncall, _) => ("My On-Call", "Your shifts and the incidents you are on."),
        _ => return,
    };
    s.set_list_title(title.into());
    s.set_list_description(description.into());
    s.set_list_tabs(ModelRc::default());
    s.set_list_filter_off(true);
}

impl App {
    /// Sets up an Operations page after the shared heading: its side pane
    /// and anything that is not a table.
    pub fn ops_setup(&self, section: Section, s: &AppState) {
        if section == Section::Changes {
            let mut ops = self.ops.borrow_mut();
            ops.focus = "0".into();
            ops.pick = None;
        }
        {
            let mut ops = self.ops.borrow_mut();
            ops.plan = None;
            ops.detail = None;
            ops.chart = None;
            ops.runs = None;
            ops.armed.clear();
            if section == Section::Catalog {
                ops.focus = if is_admin(s) { "admin".into() } else { String::new() };
            }
        }
        setup(s, section, 0);
        self.start_form(section, 0);
    }

    /// Opens the form a page always shows (the web's inline New… form).
    pub fn start_form(&self, section: Section, tab: i32) {
        if section != Section::Catalog {
            return;
        }
        let Some(id) = crate::forms::look(catalog::current().slug, tab).and_then(|l| l.start) else { return };
        if crate::forms::open(self, id, None) {
            if let Some(f) = self.form.borrow_mut().as_mut() {
                f.inline = true;
            }
            self.form_paint(true);
        }
    }

    /// A tab on an Operations page: new columns and side pane, then load.
    pub fn ops_tab(&self, tab: i32) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let section = s.get_section();
        // Another tab closes the restore wizard, as the web's.
        bkwizard::close();
        clear_side(&s);
        clear(&s);
        {
            let mut ops = self.ops.borrow_mut();
            ops.pick = None;
            ops.detail = None;
            ops.chart = None;
            ops.armed.clear();
        }
        self.close_pane();
        s.set_list_columns(columns(section, tab));
        s.set_list_rows(ModelRc::default());
        s.set_list_selected(-1);
        s.set_stats(ModelRc::default());
        s.set_list_actions(ModelRc::default());
        s.set_list_header_actions(ModelRc::default());
        setup(&s, section, tab);
        self.start_form(section, tab);
        *self.data.borrow_mut() = Data::None;
        // Status and Incidents say nothing above the table while its
        // placeholder rows show, as the web's; the placeholder is the busy
        // status.
        let quiet = matches!(section, Section::Status | Section::Incidents);
        s.set_list_summary(if quiet { SharedString::new() } else { "Loading…".into() });
        s.set_list_empty("Loading…".into());
        self.load();
    }

    /// The table's rows for the loaded page, the tab and the filter.
    pub fn ops_rows(&self, s: &AppState, ops: &Ops, keep: &dyn Fn(String) -> bool, visible: &mut Vec<usize>, table: &mut Vec<TableRow>) {
        match ops {
            Ops::Backups(p) => backups::rows(s, p, keep, visible, table),
            Ops::Status(p) => status::rows(s, p, keep, visible, table),
            Ops::Incidents(p) => incidents::rows(s, p, keep, visible, table),
            Ops::OnCall(p) => oncall::rows(s, p, keep, visible, table),
            Ops::Changes(p) => changes::rows(s, p, keep, visible, table),
            Ops::Approvals(p) => approvals::rows(s, p, keep, visible, table),
            Ops::Fleets(p) => fleets::rows(s, p, keep, visible, table),
            Ops::Catalog(p) => catalog::rows(s, p, keep, visible, table),
        }
    }

    /// The web app's page for what is shown, down to the record.
    pub fn ops_web(&self, section: Section, tab: i32) -> String {
        let number = self
            .with_ops(|o| match o {
                Ops::Incidents(incidents::Page::Detail(d)) => Some(d.incident.number.to_string()),
                _ => None,
            })
            .flatten()
            .unwrap_or_default();
        web(section, tab, &number)
    }

    /// The note box under a page's table was sent.
    pub fn ops_compose(&self) {
        if self.ui.upgrade().map(|ui| ui.global::<AppState>().get_section()) == Some(Section::Incident) {
            self.incident_note();
        }
    }

    /// The same row is still selected after a reload: refresh the side pane
    /// that shows it (not a job's output, which follows by itself).
    pub fn ops_reselected(&self, row: i32) {
        let Some(i) = usize::try_from(row).ok().and_then(|r| self.visible.borrow().get(r).copied()) else { return };
        let section = self.ui.upgrade().map(|ui| ui.global::<AppState>().get_section());
        match section {
            Some(Section::Status) => self.status_selected(i),
            Some(Section::Oncall) => self.oncall_selected(i),
            Some(Section::Approvals) => self.approvals_selected(i),
            Some(Section::Fleets) => self.fleets_selected(i),
            Some(Section::Catalog) => self.catalog_selected(i),
            _ => {}
        }
    }

    /// Runs `f` with the loaded Operations data, if any.
    fn with_ops<R>(&self, f: impl FnOnce(&Ops) -> R) -> Option<R> {
        match &*self.data.borrow() {
            Data::Ops(o) => Some(f(o)),
            _ => None,
        }
    }

    pub fn ops_selected(&self, row: i32) {
        let Some(i) = usize::try_from(row).ok().and_then(|r| self.visible.borrow().get(r).copied()) else { return };
        let section = self.ui.upgrade().map(|ui| ui.global::<AppState>().get_section());
        match section {
            Some(Section::Backups) => self.backups_selected(i),
            Some(Section::Status) => self.status_selected(i),
            Some(Section::Oncall) => self.oncall_selected(i),
            Some(Section::Approvals) => self.approvals_selected(i),
            Some(Section::Fleets) => self.fleets_selected(i),
            Some(Section::Catalog) => self.catalog_selected(i),
            _ => {}
        }
    }

    pub fn ops_activated(&self, row: i32) {
        let Some(i) = usize::try_from(row).ok().and_then(|r| self.visible.borrow().get(r).copied()) else { return };
        let section = self.ui.upgrade().map(|ui| ui.global::<AppState>().get_section());
        match section {
            Some(Section::Backups) => self.backups_activated(i),
            Some(Section::Status) => self.status_activated(i),
            Some(Section::Incidents) => self.incidents_activated(i),
            _ => {}
        }
    }

    /// A toolbar, header, side or banner button. True when it was ours.
    pub fn ops_action(&self, id: &str, row: i32) -> bool {
        let section = self.ui.upgrade().map(|ui| ui.global::<AppState>().get_section());
        let i = usize::try_from(row).ok().and_then(|r| self.visible.borrow().get(r).copied());
        match section {
            Some(Section::Backups) => self.backups_action(id, i),
            Some(Section::Status) => self.status_action(id, i),
            Some(Section::Incidents) | Some(Section::Incident) => self.incidents_action(id, i),
            Some(Section::Oncall) => self.oncall_action(id, i),
            Some(Section::Changes) => self.changes_action(id, i),
            Some(Section::Approvals) => self.approvals_action(id, i),
            Some(Section::Fleets) => self.fleets_action(id, i),
            Some(Section::Catalog) => self.catalog_action(id, i),
            _ => false,
        }
    }

    pub fn ops_side_activated(&self, row: i32) -> bool {
        let section = self.ui.upgrade().map(|ui| ui.global::<AppState>().get_section());
        match section {
            Some(Section::Backups) => {
                self.backups_side(row);
                true
            }
            Some(Section::Oncall) => {
                self.oncall_side(row);
                true
            }
            Some(Section::Catalog) => {
                self.catalog_side(row);
                true
            }
            _ => false,
        }
    }

    // ---- The side form ------------------------------------------------------

    pub(crate) fn set_form(&self, s: &AppState, fields: Vec<Field>) {
        s.set_list_side_form(model(fields.iter().map(Field::param).collect()));
        let mut ops = self.ops.borrow_mut();
        ops.form = fields;
        ops.form_owner.clear();
    }

    /// The side form for a row: when it is the same row as before (a live
    /// reload), what was typed or chosen stays.
    pub(crate) fn set_owned_form(&self, s: &AppState, owner: &str, mut fields: Vec<Field>) {
        {
            let ops = self.ops.borrow();
            if ops.form_owner == owner {
                for f in &mut fields {
                    if let Some(old) = ops.form.iter().find(|o| o.key == f.key) {
                        f.value = old.value.clone();
                    }
                }
            }
        }
        self.set_form(s, fields);
        self.ops.borrow_mut().form_owner = owner.to_string();
    }

    /// The side form's value for `key`.
    pub(crate) fn form_value(&self, key: &str) -> String {
        self.ops.borrow().form.iter().find(|f| f.key == key).map(|f| f.value.clone()).unwrap_or_default()
    }

    pub fn side_form_edited(&self, i: i32, text: &str) {
        if let Some(f) = self.ops.borrow_mut().form.get_mut(i as usize) {
            f.value = text.to_string();
        }
    }

    pub fn side_form_chosen(&self, i: i32, choice: i32) {
        if let Some(f) = self.ops.borrow_mut().form.get_mut(i as usize) {
            if let Some(v) = f.values.get(choice as usize) {
                f.value = v.clone();
            }
        }
    }
}

/// Header buttons for a page.
pub(crate) fn header(s: &AppState, items: Vec<ActionItem>) {
    s.set_list_header_actions(model(items));
}

pub(crate) fn button(id: &str, label: &str, primary: bool) -> ActionItem {
    action(id, label, primary, false)
}

/// Toolbar buttons for a page.
pub(crate) fn toolbar(s: &AppState, items: Vec<ActionItem>) {
    s.set_list_actions(model(items));
}

pub(crate) fn row_button(id: &str, label: &str, primary: bool) -> ActionItem {
    action(id, label, primary, true)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_times() {
        assert_eq!(secs("1970-01-02T00:00:00Z"), Some(86_400));
        assert_eq!(secs("1970-01-01T01:00:00.123+01:00"), Some(0));
        assert_eq!(span(400), "6 min");
        let now = secs("2026-11-18T12:00:00Z").unwrap();
        assert_eq!(when("2026-11-18T03:00:00Z", now), "Today 3:00 AM");
        assert_eq!(when("2026-11-17T23:00:00Z", now), "Yesterday 11:00 PM");
    }
}
