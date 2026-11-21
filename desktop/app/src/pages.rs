//! The list pages (mockups 03, 04, 06, 07 and 08): Servers, Containers,
//! Executions, Alerts, Notifications and Terminals share one Slint page;
//! this module fills it for the chosen section and runs its actions.
//!
//! Every fetch carries the generation it was made for, so a slow answer for
//! a section the person already left is dropped.

use std::rc::Rc;
use std::time::Duration;

use serde_json::json;
use slint::{ComponentHandle, ModelRc, SharedString, VecModel};
use tokio::sync::watch;
use wemanageit::{path, Client, Error};
use wmi_desktop_core::models::{
    Alert, AssetDetail, AssetKinds, AssetPage, ContainerItem, ContainerPage, DockerNetwork, DockerVolume, Environment, ImageUpdate, ImageUpdates, Inbox,
    InboxItem, InfraOverview, Job, JobPage, LocalImage, Logs, Monitor, Stack, StackStatus, TerminalSession,
};
use wmi_desktop_core::settings::Visit;
use wmi_desktop_terminal::transport::{self, Output};

use crate::platforms::{self, Cluster, Kind};
use crate::stepup::Retry;
use crate::{on_ui, rows, term, ActionItem, App, AppState, AppWindow, Section, Stat, TableMenuItem};

/// What the current section shows, in the order the server sent it.
#[derive(Default)]
pub enum Data {
    #[default]
    None,
    Servers(Vec<Environment>),
    Containers(Vec<(Environment, ContainerItem)>),
    Jobs(Vec<Job>),
    Alerts(Vec<Alert>),
    Inbox(Vec<InboxItem>),
    Terminals(Vec<TerminalSession>),
    /// Each stack with its state and its server's name.
    Stacks(Vec<(Stack, Option<StackStatus>, String)>),
    /// The Infrastructure Overview (mockup 10).
    Infra(Box<Infra>),
    /// Images, Networks or Volumes on every server (mockup 11).
    Fleet(Box<Fleet>),
    /// Inventory or Hardware: assets with their kind's label (mockup 12).
    Assets(Box<Assets>),
    /// Monitoring's health checks, failing first (mockup 13).
    Checks(Vec<Monitor>),
    /// A platform's clusters, or a cluster tab's rows, as the API sent
    /// them (mockup 14).
    Platform(Vec<serde_json::Value>),
    /// App Templates and the servers they can go to (mockup 15).
    Templates(Box<crate::templates::TemplateList>),
    /// The Service Map, laid out (mockup 16).
    Map(Box<crate::servicemap::ServiceMap>),
    /// An Operations page (mockups 17–23).
    Ops(Box<crate::operations::Ops>),
    /// A Server's or a Stack's page, drawn from its view (detail.rs).
    Detail,
}

/// The platform a section lists, if it is one.
pub fn kind_of(section: Section) -> Option<Kind> {
    match section {
        Section::Swarm => Some(Kind::Swarm),
        Section::Kubernetes => Some(Kind::Kubernetes),
        Section::Proxmox => Some(Kind::Proxmox),
        Section::Azure => Some(Kind::Azure),
        _ => None,
    }
}

fn section_of(kind: Kind) -> Section {
    match kind {
        Kind::Swarm => Section::Swarm,
        Kind::Kubernetes => Section::Kubernetes,
        Kind::Proxmox => Section::Proxmox,
        Kind::Azure => Section::Azure,
    }
}

/// The Monitoring page's tabs.
pub const MONITOR_TABS: [&str; 2] = ["Checks", "Service Logs"];

/// What the Inventory and Hardware pages list.
#[derive(Default)]
pub struct Assets {
    pub items: Vec<(AssetDetail, String)>,
    pub hardware: bool,
    pub today: String,
}

/// What the fleet-wide Images, Networks and Volumes pages list. Each item
/// carries the index of its server in envs.
#[derive(Default)]
pub struct Fleet {
    pub envs: Vec<Environment>,
    pub images: Vec<(usize, LocalImage)>,
    pub networks: Vec<(usize, DockerNetwork)>,
    pub volumes: Vec<(usize, DockerVolume)>,
    pub updates: Vec<ImageUpdate>,
    pub stacks: Vec<(Stack, Option<StackStatus>, String)>,
    pub last_check: Option<String>,
}

impl Fleet {
    /// The updates the Image Updates tab lists: those available.
    pub fn available(&self) -> impl Iterator<Item = (usize, &ImageUpdate)> {
        self.updates.iter().enumerate().filter(|(_, u)| u.state == "available")
    }
}

/// What the Infrastructure Overview shows.
#[derive(Default)]
pub struct Infra {
    pub overview: InfraOverview,
    pub envs: Vec<Environment>,
    pub stacks: Vec<(Stack, Option<StackStatus>, String)>,
}

/// The stack page (mockup 05): the stack, its state and its server.
#[derive(Clone)]
pub struct StackPage {
    pub stack: Stack,
    pub server: String,
}

/// What the split pane under the list shows.
pub enum Pane {
    Job { id: String, active: bool, output: String },
    Logs { container: String },
}

/// The live-update key whose changes refresh each section.
fn live_key(section: Section) -> &'static str {
    match section {
        Section::Environments
        | Section::Servers
        | Section::Server
        | Section::Hosts
        | Section::Containers
        | Section::Infra
        | Section::Images
        | Section::Networks
        | Section::Volumes => "api:/environments",
        Section::Stacks | Section::Stack => "api:/stacks",
        Section::Executions => "api:/jobs",
        Section::Overview | Section::Alerts => "api:/alerts",
        Section::Notifications => "api:/notifications",
        Section::Terminals => "api:/terminals",
        section if crate::operations::is_ops(section) => crate::operations::live_key(section),
        _ => "",
    }
}

/// Every key the app follows while signed in.
pub const LIVE_KEYS: [&str; 12] = [
    "api:/environments",
    "api:/stacks",
    "api:/jobs",
    "api:/alerts",
    "api:/notifications",
    "api:/terminals",
    "api:/uptime",
    "api:/incidents",
    "api:/oncall",
    "api:/changes",
    "api:/approvals",
    "api:/fleets",
];

/// The fleet pages' heading as the web's: title, description, header buttons
/// and the search across the page (the demo uses it; choose_section sets the
/// same).
/// Clears what one page's look leaves behind (the demo moves between
/// pages without choose_section).
pub(crate) fn reset_look(s: &AppState) {
    s.set_stats(ModelRc::default());
    s.set_stats_compact(false);
    s.set_list_filter_label(SharedString::new());
    s.set_list_filter_hint(SharedString::new());
    s.set_list_filter_wide(false);
    s.set_list_cards(false);
    s.set_list_card_buttons(ModelRc::default());
    s.set_list_card_per_row(0);
    s.set_list_card_width(0.0);
    s.set_list_card_height(0.0);
    s.set_list_sections(ModelRc::default());
    s.set_side_empty_title(SharedString::new());
    crate::docker::clear(s);
}

pub(crate) fn fleet_heading(s: &AppState, section: Section) {
    let (title, description, header, find): (&str, &str, Vec<ActionItem>, &str) = match section {
        Section::Containers => (
            "Containers",
            "The things you run, and everything you need to keep them running.",
            vec![action("img-pull", "Pull Image", false, false), action("browser", "+  Create Container", true, false)],
            "Find a container or image…",
        ),
        Section::Images => (
            "Images",
            "What each engine has pulled or built, what uses it, and what is out of date.",
            vec![action("img-pull", "+  Pull Image", true, false)],
            "Find an image…",
        ),
        Section::Networks => (
            "Networks",
            "How your containers reach each other and the outside world.",
            vec![action("net-add", "+  Create Network", true, false)],
            "Find a network…",
        ),
        Section::Volumes => (
            "Volumes",
            "Data your containers keep between restarts and replacements.",
            vec![action("vol-add", "+  Create Volume", true, false)],
            "Find a volume…",
        ),
        _ => (
            "Compose Stacks",
            "A definition, a few services, and a home on your infrastructure.",
            vec![action("browser", "+  New Stack", true, false)],
            "Find a Stack…",
        ),
    };
    if section == Section::Stacks {
        stacks_look(s);
    }
    s.set_stats(ModelRc::default());
    s.set_stats_compact(false);
    s.set_list_filter_label(SharedString::new());
    s.set_list_filter_hint(SharedString::new());
    s.set_list_cards(false);
    s.set_list_card_buttons(ModelRc::default());
    s.set_list_card_per_row(0);
    s.set_list_card_width(0.0);
    s.set_side_empty_title(SharedString::new());
    s.set_list_title(title.into());
    s.set_list_description(description.into());
    s.set_list_header_actions(ModelRc::new(VecModel::from(header)));
    s.set_list_filter_wide(true);
    s.set_list_filter_placeholder(find.into());
    s.set_list_tabs(ModelRc::new(VecModel::from(
        match section {
            Section::Stacks => vec!["All", "Running", "Stopped"],
            _ => vec![],
        }
        .into_iter()
        .map(SharedString::from)
        .collect::<Vec<_>>(),
    )));
    s.set_list_actions(ModelRc::new(VecModel::from(match section {
        Section::Containers => vec![action("ctr-refresh", "@refresh", false, false)],
        _ => vec![],
    })));
}

/// Compose Stacks as the web's: saved Stacks in a column, and the
/// "choose one" panel beside it.
pub(crate) fn stacks_look(s: &AppState) {
    s.set_list_cards(true);
    s.set_list_card_per_row(1);
    s.set_list_card_width(340.0);
    s.set_side_empty_title("Choose a Stack".into());
    s.set_side_empty_text("Open a saved Stack to see its services, deploy it and read its Compose file. New Stack opens the editor.".into());
}

/// The web's first-run panel on Servers.
pub(crate) fn servers_empty(s: &AppState, empty: bool) {
    if empty {
        s.set_empty_title("Connect Your First Server".into());
        s.set_empty_text("Use Add Environment to get a one-line install command for a Linux Server, or create an onboarding key and install the agent yourself. Enrolled Servers appear here automatically.".into());
        s.set_empty_action(action("srv-key", "+  Create Onboarding Key", true, false));
    } else {
        s.set_empty_title(SharedString::new());
    }
}

/// The fleet summary's counts.
pub(crate) fn fleet_stats(online: usize, offline: usize, revoked: usize) -> ModelRc<Stat> {
    let stat = |label: &str, n: usize| Stat { label: label.into(), value: n.to_string().into(), detail: SharedString::new(), tone: 0 };
    ModelRc::new(VecModel::from(vec![stat("Online", online), stat("Offline", offline), stat("Revoked", revoked)]))
}

pub(crate) fn action(id: &str, label: &str, primary: bool, needs_row: bool) -> ActionItem {
    ActionItem { id: id.into(), label: label.into(), primary, needs_row }
}

pub(crate) fn strings(items: &[&str]) -> ModelRc<SharedString> {
    ModelRc::new(VecModel::from(items.iter().map(|s| SharedString::from(*s)).collect::<Vec<_>>()))
}

/// A friendly sentence for a failed call.
pub fn explain(e: &Error) -> String {
    if e.needs_step_up() {
        return "Confirm it's you: sign in again in the browser, then try again.".into();
    }
    match e.status() {
        Some(401) => "Your sign-in has ended. Sign in again.".into(),
        Some(403) => "Your role cannot do this on this server.".into(),
        Some(404) => "It no longer exists.".into(),
        Some(409) => format!("Not possible right now: {e}"),
        _ => e.to_string(),
    }
}

pub fn wire(app: &Rc<App>, ui: &AppWindow) {
    let s = ui.global::<AppState>();
    let a = app.clone();
    s.on_choose_section(move |section| a.choose_section(section));
    let a = app.clone();
    s.on_choose_catalog(move |page| a.choose_catalog(page));
    let a = app.clone();
    s.on_refresh(move || a.load());
    let a = app.clone();
    s.on_list_tab_chosen(move |tab| a.tab_chosen(tab));
    let a = app.clone();
    s.on_list_filter_edited(move |_| a.render());
    let a = app.clone();
    s.on_list_selected_changed(move |row| a.selection_changed(row));
    let a = app.clone();
    s.on_list_activated(move |row| a.activated(row));
    let a = app.clone();
    s.on_list_action(move |id, row| a.list_action(&id, row));
    let a = app.clone();
    s.on_list_side_activated(move |row| a.side_activated(row));
    let a = app.clone();
    s.on_section_action(move |section, id, row| a.section_action(&section, &id, row));
    let a = app.clone();
    s.on_infra_filter_chosen(move |f| {
        crate::infra::set_filter(f);
        a.render();
    });
    let a = app.clone();
    s.on_infra_more_clicked(move || {
        crate::infra::toggle_all();
        a.render();
    });
    let a = app.clone();
    s.on_infra_server_open(move |n| a.infra_server(n, false));
    let a = app.clone();
    s.on_infra_thresholds(move |n| a.infra_server(n, true));
    let a = app.clone();
    s.on_infra_incident(move |i| {
        let number = match (&*a.data.borrow(), usize::try_from(i).ok()) {
            (Data::Infra(infra), Some(i)) => infra.overview.items.get(i).and_then(|x| x.incident.as_ref()).map(|x| x.number.to_string()),
            _ => None,
        };
        if let Some(n) = number {
            a.open_incident(&n);
        }
    });
    let a = app.clone();
    s.on_detail_link(move |p, i| a.detail_link(p, i));
    let a = app.clone();
    s.on_detail_cell(move |p, r, c, k| a.detail_cell(p, r, c, k));
    let a = app.clone();
    s.on_detail_button(move |p, i| a.detail_button(p, i));
    let a = app.clone();
    s.on_detail_item(move |p, i| a.detail_item(p, i));
    let a = app.clone();
    s.on_term_pick(move |i| a.term_pick(i));
    let a = app.clone();
    s.on_term_reconnect(move || a.term_reconnect());
    let a = app.clone();
    s.on_host_env_pick(move |i| a.host_env_pick(i));
    let a = app.clone();
    s.on_host_refresh(move || a.load());
    let a = app.clone();
    s.on_host_enable(move || a.host_enable());
    let a = app.clone();
    s.on_host_disable(move || a.host_disable());
    let a = app.clone();
    s.on_host_tab_pick(move |i| a.host_tab_pick(i));
    let a = app.clone();
    s.on_host_reload(move || a.load());
    let a = app.clone();
    s.on_host_files(move || a.host_files());
    let a = app.clone();
    s.on_host_check(move || a.host_check());
    let a = app.clone();
    s.on_host_pkg_toggle(move |i| a.host_pkg_toggle(i));
    let a = app.clone();
    s.on_host_review(move |r, p| a.host_review(r, p));
    let a = app.clone();
    s.on_host_run(move |w, r| a.host_run(w, r.to_string()));
    let a = app.clone();
    s.on_host_run_job(move |i| a.host_run_job(i));
    let a = app.clone();
    s.on_host_run_cancel(move |i| a.host_run_cancel(i));
    let a = app.clone();
    s.on_host_windows(move || a.host_windows());
    let a = app.clone();
    s.on_host_tp_open(move |i| a.host_tp_link(i, false));
    let a = app.clone();
    s.on_host_tp_recording(move |i| a.host_tp_link(i, true));
    let a = app.clone();
    s.on_inv_tab_chosen(move |i| a.inv_tab(i));
    let a = app.clone();
    s.on_inv_query_edited(move |t| a.inv_query(&t));
    let a = app.clone();
    s.on_inv_pick(move |id, i| a.inv_pick(&id, i));
    let a = app.clone();
    s.on_inv_sort_by(move |f| a.inv_sort(&f));
    let a = app.clone();
    s.on_inv_check(move |i, on| a.inv_check(i, on));
    let a = app.clone();
    s.on_inv_open(move |i| a.inv_open(i));
    let a = app.clone();
    s.on_inv_attend(move |w| a.inv_attend(&w));
    let a = app.clone();
    s.on_inv_act(move |w| a.inv_act(&w));
    let a = app.clone();
    s.on_inv_page(move |d| a.inv_page(d));
    let a = app.clone();
    s.on_inv_project(move |i, w| a.inv_project(i, &w));
    let a = app.clone();
    s.on_inv_match(move |i, w| a.inv_match(i, &w));
    let a = app.clone();
    s.on_inv_collect(move |i| a.inv_collect(i));
    let a = app.clone();
    s.on_inv_back_repo(move |i, r| a.inv_back("repo", i, Some(r), None));
    let a = app.clone();
    s.on_inv_back_paths(move |i, p| a.inv_back("paths", i, None, Some(p.to_string())));
    let a = app.clone();
    s.on_inv_back_remove(move |i| a.inv_back("remove", i, None, None));
    let a = app.clone();
    s.on_inv_back_add(move || a.inv_back("add", -1, None, None));
    let a = app.clone();
    s.on_inv_back_save(move || a.inv_back_save());
    let a = app.clone();
    s.on_env_open(move |i| a.env_open(i));
    let a = app.clone();
    s.on_env_secure(move |i| a.env_secure(i));
    let a = app.clone();
    s.on_env_edit(move |i| a.env_edit(i));
    let a = app.clone();
    s.on_env_forget(move |_| a.open_browser("/#Environments"));
    let a = app.clone();
    s.on_env_details(move |i| a.env_details(i));
    let a = app.clone();
    s.on_env_link(move |i, k| a.env_link(i, k));
    let a = app.clone();
    s.on_env_connect(move || a.env_connect());
    let a = app.clone();
    s.on_omni_connect(move || a.omni_connect());
    let a = app.clone();
    s.on_omni_new(move || a.omni_new());
    let a = app.clone();
    s.on_omni_check(move |i| a.omni_check(i));
    let a = app.clone();
    s.on_omni_delete(move |_| a.open_browser("/#Environments"));
    let a = app.clone();
    s.on_upd_toggle(move |r, t| a.upd_toggle(r, t));
    let a = app.clone();
    s.on_upd_apply(move |r, t| a.upd_apply(r, t));
    let a = app.clone();
    s.on_upd_exclude(move |i, text| a.upd_exclude(i, &text));
    let a = app.clone();
    s.on_upd_decide(move |i, d, note| a.upd_decide(i, &d, &note));
    let a = app.clone();
    s.on_upd_job(move |i| {
        if let Some(e) = crate::imageupdates::view().events.get(i.max(0) as usize) {
            a.show_job_id(e.job_id.clone());
        }
    });
    let a = app.clone();
    s.on_upd_decision_job(move |i| {
        if let Some(d) = crate::imageupdates::view().decisions.get(i.max(0) as usize) {
            a.show_job_id(d.job_id.clone());
        }
    });
    let a = app.clone();
    s.on_list_crumb(move |i| a.crumb(i));
    let a = app.clone();
    s.on_list_picker_chosen(move |id, index| {
        if id == "images" {
            let sid = crate::docker::server_id(&crate::docker::servers());
            crate::engine::choose_filter(index, !crate::engine::updates(&sid).is_empty());
        } else {
            crate::docker::choose(&id, index);
        }
        a.render();
    });
    let a = app.clone();
    s.on_list_sort_clicked(move |c| {
        crate::docker::sort_clicked(c);
        a.render();
    });
    let a = app.clone();
    s.on_list_toggled(move |row| a.toggled(row));
    let a = app.clone();
    s.on_open_web_page(move |page| a.open_browser(&format!("/#{}", crate::search::encode(&page))));
    let a = app.clone();
    s.on_output_action(move |id| a.output_action(&id));
    let a = app.clone();
    s.on_output_filter_edited(move |_| a.refilter());
    crate::templates::wire(app, &s);
    crate::operations::wire(app, &s);
    let a = app.clone();
    s.on_map_chosen(move |i| a.choose_service(i));
    let a = app.clone();
    s.on_map_step(move |d| {
        let n = match &*a.data.borrow() {
            Data::Map(m) => m.nodes.len() as i32,
            _ => 0,
        };
        if n > 0 {
            a.choose_service((a.map_selected.get() + d).rem_euclid(n));
        }
    });
    let a = app.clone();
    s.on_map_opened(move || a.open_service(a.map_selected.get()));
    let a = app.clone();
    s.on_output_close(move || a.close_pane());
    let a = app.clone();
    s.on_term_input(move |text, ctrl| a.term_key(&text, ctrl));
    let a = app.clone();
    s.on_term_copy(move || {
        let text = a.terms.borrow().get(a.term_current.get()).map(|t| t.text());
        if let (Some(text), Ok(mut clip)) = (text, arboard::Clipboard::new()) {
            let _ = clip.set_text(text);
            a.summary("Copied the terminal screen.");
        }
    });
    let a = app.clone();
    s.on_term_paste(move || {
        let text = arboard::Clipboard::new().and_then(|mut c| c.get_text()).unwrap_or_default();
        if let Some(t) = a.terms.borrow().get(a.term_current.get()) {
            t.paste(&text);
        }
    });
    let a = app.clone();
    s.on_term_tab_chosen(move |i| a.term_tab(i));
    let a = app.clone();
    s.on_term_tab_close(move |i| a.term_tab_close(i));
    let a = app.clone();
    s.on_term_new(move || a.term_new());
    let a = app.clone();
    s.on_term_detach(move || a.detach_terminal());
    let a = app.clone();
    s.on_term_close(move || a.close_terminal());
}

impl App {
    pub fn client(&self) -> Option<Client> {
        self.conn.borrow().as_ref().map(|c| c.client.clone())
    }

    fn state(&self) -> Option<AppWindow> {
        self.ui.upgrade()
    }

    pub(crate) fn summary(&self, text: impl Into<SharedString>) {
        if let Some(ui) = self.state() {
            ui.global::<AppState>().set_list_summary(text.into());
        }
    }

    /// Reads the servers, then opens a form that chooses one.
    fn with_servers(&self, make: fn(&serde_json::Value) -> crate::forms::Form) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let envs = client.call("GET", "/api/environments", &[], None).await;
            on_ui(move |app, _| match envs {
                Ok(e) => {
                    let mut f = make(&e);
                    let chosen = crate::docker::choice().server;
                    if let Some(x) = f.fields.iter_mut().find(|x| x.label == "Server").filter(|_| !chosen.is_empty()) {
                        x.choose(&chosen);
                    }
                    app.open_form(f)
                }
                Err(e) => app.summary(format!("Not done: {}", explain(&e))),
            });
        });
    }

    /// Reads the agents for the fleet summary (Online, Offline, Revoked).
    fn fleet_stats(&self) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let agents = client.call("GET", "/api/agents", &[], None).await;
            on_ui(move |_, ui| {
                let s = ui.global::<AppState>();
                if s.get_section() != Section::Servers {
                    return;
                }
                let (on, off, rev) = crate::forms::infra::fleet_counts(&agents.unwrap_or_default());
                s.set_stats(fleet_stats(on, off, rev));
            });
        });
    }

    /// Shows a catalog page (Phases 4–6) by its index.
    pub fn choose_catalog(&self, page: i32) {
        crate::operations::catalog::choose(page.max(0) as usize);
        if let Some(ui) = self.state() {
            ui.global::<AppState>().set_catalog_page(page);
        }
        self.choose_section(Section::Catalog);
    }

    /// Shows a section: its heading, tabs and toolbar, then loads it.
    pub fn choose_section(&self, section: Section) {
        if section != Section::Web {
            self.web_leave();
        }
        if section == Section::Server {
            let env = self.server.borrow().clone();
            if let Some(env) = env {
                self.open_server(env);
            }
            return;
        }
        if section == Section::Stack {
            let page = self.stack.borrow().clone();
            if let Some(page) = page {
                self.open_stack(page);
            }
            return;
        }
        if section == Section::Platform {
            let page = self.platform.borrow().clone();
            if let Some(page) = page {
                self.open_platform(page);
            }
            return;
        }
        let Some(ui) = self.state() else { return };
        self.close_pane();
        let s = ui.global::<AppState>();
        s.set_section(section);
        s.set_list_text_only(false);
        clear_side(&s);
        self.close_form();
        s.set_empty_title(SharedString::new());
        s.set_side_empty_title(SharedString::new());
        s.set_list_cards(section == Section::Servers);
        s.set_stats_compact(section == Section::Servers);
        s.set_list_card_buttons(ModelRc::default());
        s.set_list_card_per_row(if section == Section::Servers { 3 } else { 0 });
        s.set_list_card_width(0.0);
        s.set_list_card_height(0.0);
        s.set_list_sections(ModelRc::default());
        crate::docker::clear(&s);
        s.set_list_flat(false);
        s.set_list_side_off(false);
        s.set_list_tabs_side(false);
        s.set_form_place(0);
        s.set_list_filter_off(kind_of(section).is_some());
        if section == Section::Stacks {
            stacks_look(&s);
        }
        s.set_stats_note(if section == Section::Servers { "Agents connect over HTTPS. No inbound port is needed on your Servers." } else { "" }.into());
        let fleet = section == Section::Servers;
        s.set_list_filter_label(if fleet { "Find a Server" } else { "" }.into());
        s.set_list_filter_hint(if fleet { "Search Server names or tags." } else { "" }.into());
        s.set_list_tag(SharedString::new());
        // Adding a server is a form in the web app (mockup 03 has the button).
        let header = match section {
            Section::Servers => vec![action("srv-refresh", "@refresh", false, false), action("srv-key", "+  Create Onboarding Key", true, false)],
            Section::Images => vec![action("img-pull", "+  Pull Image", true, false)],
            Section::Containers => vec![action("img-pull", "Pull Image", false, false), action("browser", "+  Create Container", true, false)],
            Section::Networks => vec![action("net-add", "+  Create Network", true, false)],
            Section::Volumes => vec![action("vol-add", "+  Create Volume", true, false)],
            Section::Stacks => vec![action("browser", "+  New Stack", true, false)],
            Section::Proxmox => vec![action("browser", "+  Add Cluster", true, false)],
            Section::Azure => vec![action("browser", "+  Connect Azure", true, false)],
            Section::Environments if crate::operations::is_admin(&s) => vec![action("env-connect", "+  Connect Environment", true, false)],
            Section::Terminals => vec![
                action("term-ssh", "SSH Logins", false, false),
                action("term-settings", "Terminal Settings", false, false),
                action("term-new", "New Terminal", true, false),
            ],
            _ => vec![],
        };
        // The web's search runs across the page.
        s.set_list_filter_wide(matches!(section, Section::Images | Section::Containers | Section::Networks | Section::Volumes | Section::Stacks));
        s.set_list_filter_placeholder(
            match section {
                Section::Images => "Find an image…",
                Section::Containers => "Find a container or image…",
                Section::Networks => "Find a network…",
                Section::Volumes => "Find a volume…",
                Section::Stacks => "Find a Stack…",
                _ => "",
            }
            .into(),
        );
        s.set_list_header_actions(ModelRc::new(VecModel::from(header)));
        if section == Section::Terminals && !self.terms.borrow().is_empty() {
            s.set_term_open(true);
        }
        let (area, title, description, tabs, actions, hint): (&str, &str, &str, &[&str], Vec<ActionItem>, &str) = match section {
            Section::Images => ("Infrastructure", "Images", "What each engine has pulled or built, what uses it, and what is out of date.", &[], vec![], ""),
            Section::Networks => (
                "Infrastructure",
                "Networks",
                "How your containers reach each other and the outside world.",
                &[],
                vec![],
                "Enter opens the server's Networks tab · removing a network is the browser's",
            ),
            Section::Volumes => (
                "Infrastructure",
                "Volumes",
                "Data your containers keep between restarts and replacements.",
                &[],
                vec![],
                "Enter opens the server's Volumes tab · removing a volume is the browser's",
            ),
            Section::Infra => (
                "Infrastructure",
                "Infrastructure Overview",
                "Everything WeManageIt runs, across every server and platform.",
                &[],
                vec![],
                "Enter opens a server · each Needs Attention button opens what needs you",
            ),
            Section::Overview => ("", "Operations Overview", "", &[], vec![], "Review opens what needs you · choose a page to pick up where you left off"),
            Section::ImageUpdates => (
                "Infrastructure",
                "Image Updates",
                "Know when the images you run change in their registries, and update containers and Stacks automatically where you choose.",
                &[],
                vec![],
                "Update Now pulls the new image and redeploys, with live output · settings save with Save Settings",
            ),
            Section::Swarm | Section::Kubernetes | Section::Proxmox | Section::Azure => {
                let kind = kind_of(section).unwrap_or(Kind::Swarm);
                (
                    "Infrastructure",
                    platforms::title(kind),
                    platforms::description(kind),
                    &[],
                    vec![],
                    "Enter opens a cluster's page · connect and change clusters in the browser",
                )
            }
            Section::Servicemap => (
                "Infrastructure",
                "Service Map",
                "How what you run depends on each other, with health from monitors, alerts and incidents.",
                &crate::servicemap::TABS,
                vec![],
                "Click a service to see what it reaches · arrow keys move between services · Enter opens it in the browser",
            ),
            Section::Templates => (
                "Infrastructure",
                "App Templates",
                "Built-in, community and custom application templates for Compose and Kubernetes, and the catalogs that let operators deploy them themselves.",
                &[],
                vec![],
                "Choose a template to deploy it · add sources and edit templates in the browser",
            ),
            Section::Monitoring => (
                "Infrastructure",
                "Monitoring",
                "CPU, memory and disk across your Servers, with the history to see what changed.",
                &MONITOR_TABS,
                vec![],
                "Choose a check to follow its service's logs beside it · add and edit checks in the browser",
            ),
            Section::Environments => ("Infrastructure", "Environments", "A clear view of every engine you manage.", &[], vec![], ""),
            Section::Hosts => ("Inventory & Maps", "Hosts", "What each engine runs on, and the hardware underneath it.", &[], vec![], ""),
            Section::Inventory => {
                ("Inventory & Maps", "Inventory", "Everything WeManageIt knows, how it relates, who owns it and how critical it is.", &[], vec![], "")
            }
            Section::Hardware => (
                "Inventory & Maps",
                "Hardware",
                "Servers and equipment with their lifecycle, warranty and location.",
                &[],
                vec![],
                "Warranty dates turn amber 90 days before they end · Enter opens the asset in the browser",
            ),
            Section::Servers => (
                "Infrastructure",
                "Your Server Fleet",
                "Connect Linux hosts through an outbound agent. Manage their containers and Stacks from this workspace.",
                &[],
                vec![],
                "Enter opens a server · ↑ and ↓ move the selection",
            ),
            Section::Containers => (
                "Infrastructure",
                "Containers",
                "The things you run, and everything you need to keep them running.",
                &[],
                vec![action("ctr-refresh", "@refresh", false, false)],
                "Enter shows a container's logs",
            ),
            Section::Executions => (
                "Automation",
                "Executions",
                "Every queued, running and finished job, newest first.",
                &["All", "Running", "Failed"],
                vec![action("cancel", "Cancel", false, true)],
                "Selecting a row opens its live output underneath",
            ),
            Section::Alerts => (
                "Alerts",
                "Alerts",
                "Problems with Servers, containers and Stacks, as they open and resolve.",
                &["Open", "Resolved", "All"],
                vec![action("resolve", "Resolve", false, true)],
                "Enter opens the alert in your browser",
            ),
            Section::Notifications => (
                "Alerts",
                "Notifications",
                "Your inbox of alerts opened and resolved.",
                &["All", "Unread"],
                vec![action("read", "Mark Read", false, true), action("read-all", "Mark All Read", false, false)],
                "Enter marks a notification read and opens it in your browser",
            ),
            Section::Stacks => (
                "Infrastructure",
                "Compose Stacks",
                "A definition, a few services, and a home on your infrastructure.",
                &["All", "Running", "Stopped"],
                vec![
                    action("deploy", "Deploy", true, true),
                    action("redeploy", "Pull and Redeploy", false, true),
                    action("pull", "Pull Images", false, true),
                    action("stop", "Stop", false, true),
                    action("compose", "Compose File", false, true),
                    action("history", "History", false, true),
                ],
                "Enter opens a stack · actions show their live output underneath",
            ),
            Section::Terminals => (
                "Infrastructure",
                "Terminals",
                "Shells on your Servers and inside containers. Sessions keep running when you close the tab, and other administrators can join them.",
                &[],
                vec![],
                "Choose a session to show its terminal · Ctrl+Shift+C and V copy and paste",
            ),
            section => crate::operations::heading(section),
        };
        s.set_list_area(area.into());
        s.set_list_title(title.into());
        s.set_list_description(description.into());
        s.set_list_tabs(strings(tabs));
        s.set_list_tab(0);
        s.set_list_actions(ModelRc::new(VecModel::from(actions)));
        set_row_extras(&s, section, 0);
        s.set_stats(ModelRc::default());
        s.set_list_hint(hint.into());
        s.set_list_filter(SharedString::new());
        s.set_list_filter_placeholder(
            match section {
                Section::Servers => "production, toronto…".to_string(),
                Section::Images => "Find an image…".to_string(),
                Section::Containers => "Find a container or image…".to_string(),
                Section::Networks => "Find a network…".to_string(),
                Section::Volumes => "Find a volume…".to_string(),
                Section::Stacks => "Find a Stack…".to_string(),
                _ => format!("Filter {}", title.to_lowercase()),
            }
            .into(),
        );
        s.set_list_selected(-1);
        s.set_list_rows(ModelRc::default());
        s.set_list_columns(match section {
            Section::Infra => rows::attention_card_columns(),
            Section::Images => rows::fleet_columns(rows::image_columns()),
            Section::Networks => rows::fleet_columns(rows::network_columns()),
            Section::Volumes => rows::fleet_columns(rows::volume_columns()),
            Section::Servers | Section::Hosts => rows::server_columns(),
            Section::Inventory => rows::asset_columns(),
            Section::Monitoring => rows::check_columns(),
            Section::Servicemap => crate::servicemap::table_columns(),
            Section::Swarm | Section::Kubernetes | Section::Proxmox | Section::Azure => {
                platforms::columns(platforms::list(kind_of(section).unwrap_or(Kind::Swarm)))
            }
            Section::Hardware => rows::hardware_columns(),
            Section::Containers => rows::container_columns(),
            Section::Executions => rows::job_columns(),
            Section::Alerts => rows::alert_columns(),
            Section::Notifications => rows::inbox_columns(),
            Section::Stacks => rows::stack_columns(),
            section => crate::operations::columns(section, 0),
        });
        *self.data.borrow_mut() = Data::None;
        self.visible.borrow_mut().clear();
        s.set_list_tab_counts(ModelRc::default());
        if crate::operations::is_ops(section) {
            self.ops_setup(section, &s);
        }
        if section == Section::Images {
            self.checked.borrow_mut().clear();
            s.set_list_header_actions(ModelRc::new(VecModel::from(vec![action("images-check", "Check Now", false, false)])));
            s.set_list_hint(images_hint(0).into());
        }
        if section == Section::Servicemap {
            self.map_selected.set(-1);
            s.set_list_side_columns(rows::pane_columns());
            s.set_list_side_width(340.0);
            s.set_list_side_title("Choose a service".into());
            s.set_list_side_empty("Choose a service to see what it reaches and what reaches it.".into());
            s.set_list_filter_placeholder("Find a service".into());
        }
        if section == Section::Hardware {
            s.set_list_header_actions(ModelRc::new(VecModel::from(vec![
                action("inventory-browser", "Import CSV", false, false),
                action("inventory-browser", "Export CSV", false, false),
            ])));
        }
        if section == Section::Inventory {
            s.set_list_header_actions(ModelRc::new(VecModel::from(vec![action("inventory-map", "Service Map", false, false)])));
            // A fresh page each visit, as the web's.
            crate::inventory::change(|v| *v = crate::inventory::View::default());
            s.set_list_cards(true);
            s.set_list_filter_off(true);
            s.set_list_side_off(true);
            self.redraw_inv();
        }
        if section == Section::Infra {
            infra_look(&s);
        }
        // Executions and terminals change without list events; poll them.
        // The overview's usage is sampled live while someone looks at it.
        if matches!(section, Section::Executions | Section::Terminals | Section::Infra | Section::Monitoring | Section::Overview) {
            let weak = self.ui.clone();
            let every = match section {
                Section::Infra => 10,
                // The web checks engines every refreshSeconds (15 by default).
                Section::Overview => crate::overview::view().refresh_seconds.clamp(5, 3600) as u64,
                Section::Monitoring => 15,
                _ => 5,
            };
            self.poll.start(slint::TimerMode::Repeated, Duration::from_secs(every), move || {
                if weak.upgrade().is_some() {
                    on_ui(|app, _| app.load());
                }
            });
        } else {
            self.poll.stop();
        }
        if section == Section::About || section == Section::Appearance {
            return;
        }
        if section == Section::Later {
            self.open_browser("");
            return;
        }
        s.set_list_summary("Loading…".into());
        s.set_list_empty("Loading…".into());
        self.load();
    }

    /// A Server's page as the web's: breadcrumbs, its kind, a line of facts,
    /// the metric strip and the web's tabs (detail.rs).
    pub fn open_server(&self, env: Environment) {
        let Some(ui) = self.state() else { return };
        self.close_pane();
        let s = ui.global::<AppState>();
        s.set_section(Section::Server);
        s.set_list_area("Infrastructure › Servers".into());
        s.set_list_description(SharedString::new());
        s.set_list_text_only(false);
        clear_side(&s);
        self.remember_visit(Visit { hash: format!("server/{}", env.id), title: env.name.clone(), kind: "Server".into(), ..Default::default() });
        *self.server.borrow_mut() = Some(env);
        self.show_server_tab(0);
    }

    /// The id of the Server page's chosen tab.
    fn server_tab_id(&self) -> &'static str {
        let tab = self.server_tab.get().max(0) as usize;
        self.server.borrow().as_ref().and_then(|e| crate::detail::server_tabs(e).get(tab).map(|t| t.0)).unwrap_or("overview")
    }

    fn tab_chosen(&self, tab: i32) {
        self.close_form();
        match self.state().map(|ui| ui.global::<AppState>().get_section()) {
            Some(Section::Server) => self.show_server_tab(tab),
            Some(Section::Stack) => self.show_stack_tab(tab),
            Some(Section::Images) => {
                self.images_tab(tab);
                self.render();
            }
            Some(Section::Monitoring) => self.monitoring_tab(tab),
            Some(Section::Platform) => self.show_platform_tab(tab),
            Some(section) if crate::operations::is_ops(section) => self.ops_tab(tab),
            _ => self.render(),
        }
    }

    /// Chooses a service on the Service Map: redraws its edges in cyan and
    /// fills the detail pane.
    fn choose_service(&self, i: i32) {
        self.map_selected.set(i);
        self.draw_map();
    }

    fn draw_map(&self) {
        let Some(ui) = self.state() else { return };
        let s = ui.global::<AppState>();
        let data = self.data.borrow();
        let Data::Map(m) = &*data else { return };
        let selected = usize::try_from(self.map_selected.get()).ok().filter(|i| *i < m.nodes.len());
        let (hot, cold) = crate::servicemap::edge_paths(m, selected);
        s.set_map_nodes(crate::servicemap::map_nodes(m, selected));
        s.set_map_frames(crate::servicemap::map_frames(m));
        s.set_map_hot(hot.into());
        s.set_map_cold(cold.into());
        s.set_map_width(m.width);
        s.set_map_height(m.height);
        match selected {
            Some(i) => {
                s.set_list_side_title(m.nodes[i].name.as_str().into());
                s.set_list_side_rows(rows::model(crate::servicemap::details(m, i).iter().map(|(l, v, t)| rows::detail_row(l, v, *t)).collect()));
            }
            None => {
                s.set_list_side_title("Choose a service".into());
                s.set_list_side_rows(ModelRc::default());
            }
        }
    }

    /// Opens a service's asset page in the browser.
    fn open_service(&self, i: i32) {
        let target = match &*self.data.borrow() {
            Data::Map(m) if m.grouped => Some("/#Service%20map".to_string()),
            Data::Map(m) => usize::try_from(i).ok().and_then(|i| m.nodes.get(i)).map(|n| format!("/#inventory/asset/{}", n.id)),
            _ => None,
        };
        if let Some(t) = target {
            self.open_browser(&t);
        }
    }

    /// A cluster's page (mockup 14): its state and summary in the heading,
    /// its platform's tabs, and a detail pane for the chosen row.
    pub fn open_platform(&self, page: Cluster) {
        let Some(ui) = self.state() else { return };
        self.close_pane();
        let s = ui.global::<AppState>();
        s.set_section(Section::Platform);
        s.set_platform_kind(section_of(page.kind));
        s.set_list_area(format!("Infrastructure › {}", platforms::title(page.kind)).into());
        s.set_list_title(page.name.as_str().into());
        s.set_list_description(page.about.as_str().into());
        let tone = platforms::state_tone(&page.state);
        s.set_list_tag(rows::title_case(&page.state).into());
        s.set_list_tag_tone(if tone == 0 { 4 } else { tone });
        s.set_list_header_actions(ModelRc::default());
        s.set_list_tabs(strings(&platforms::tabs(page.kind).iter().map(|t| t.title).collect::<Vec<_>>()));
        s.set_list_tab_counts(ModelRc::default());
        s.set_list_text_only(false);
        s.set_stats(ModelRc::default());
        s.set_list_menu(ModelRc::default());
        s.set_list_button_width(0.0);
        *self.platform.borrow_mut() = Some(page);
        self.show_platform_tab(0);
    }

    fn show_platform_tab(&self, tab: i32) {
        let Some(ui) = self.state() else { return };
        let Some(page) = self.platform.borrow().clone() else { return };
        let Some(spec) = platforms::tabs(page.kind).get(tab.max(0) as usize) else { return };
        let s = ui.global::<AppState>();
        self.close_pane();
        self.poll.stop();
        self.platform_tab.set(tab);
        s.set_list_tab(tab);
        clear_side(&s);
        s.set_list_columns(platforms::columns(spec));
        s.set_list_side_columns(rows::pane_columns());
        s.set_list_side_width(360.0);
        s.set_list_side_title("Details".into());
        s.set_list_side_empty("Choose a row to see its details.".into());
        let logs = platforms::has_logs(page.kind, spec.title);
        s.set_list_actions(ModelRc::new(VecModel::from(if logs { vec![action("platform-logs", "Logs", false, true)] } else { vec![] })));
        s.set_list_hint(
            if logs {
                "Read-only here · Enter follows the logs · deploy, scale and edit in the browser"
            } else {
                "Read-only here · deploy, scale and edit in the browser"
            }
            .into(),
        );
        s.set_list_filter_placeholder(format!("Filter {}", spec.title.to_lowercase()).into());
        s.set_list_filter(SharedString::new());
        s.set_list_selected(-1);
        s.set_list_rows(ModelRc::default());
        *self.data.borrow_mut() = Data::None;
        self.visible.borrow_mut().clear();
        s.set_list_summary("Loading…".into());
        s.set_list_empty("Loading…".into());
        self.load();
    }

    /// The detail pane for the chosen row of a cluster's tab.
    fn platform_pane(&self, row: i32) {
        let Some(ui) = self.state() else { return };
        let s = ui.global::<AppState>();
        let item = self.index(row).and_then(|i| match &*self.data.borrow() {
            Data::Platform(list) => list.get(i).cloned(),
            _ => None,
        });
        match item {
            Some(v) => {
                let title = platforms::text(platforms::at(&v, "name"));
                s.set_list_side_title(if title.is_empty() { "Details".into() } else { title.into() });
                s.set_list_side_rows(rows::model(platforms::details(&v).iter().map(|(l, v, t)| rows::detail_row(l, v, *t)).collect()));
            }
            None => {
                s.set_list_side_title("Details".into());
                s.set_list_side_rows(ModelRc::default());
            }
        }
    }

    /// Follows the logs of a cluster tab's row, where the platform has them.
    fn platform_logs(&self, row: i32) {
        let Some(page) = self.platform.borrow().clone() else { return };
        let Some(spec) = platforms::tabs(page.kind).get(self.platform_tab.get().max(0) as usize) else { return };
        let item = self.index(row).and_then(|i| match &*self.data.borrow() {
            Data::Platform(list) => list.get(i).cloned(),
            _ => None,
        });
        let Some(v) = item else { return };
        if let Some((url, query)) = platforms::logs(page.kind, spec.title, &page.id, &v) {
            let name = platforms::row_id(&v, spec, 0);
            let query: Vec<(&str, &str)> = query.iter().map(|(k, v)| (*k, v.as_str())).collect();
            self.follow_logs(
                &format!("Logs · {name}"),
                &format!("{} · last 500 lines, following", page.name),
                url,
                &query,
                format!("platform:{}:{name}", page.id),
            );
        }
    }

    /// Monitoring's Checks or Service Logs tab: both follow logs beside
    /// the list.
    fn monitoring_tab(&self, tab: i32) {
        let Some(ui) = self.state() else { return };
        let s = ui.global::<AppState>();
        self.close_pane();
        s.set_list_columns(if tab == 1 { rows::stack_columns() } else { rows::check_columns() });
        s.set_list_hint(
            if tab == 1 {
                "Choose a stack to follow every service's logs in one stream"
            } else {
                "Choose a check to follow its service's logs beside it · add and edit checks in the browser"
            }
            .into(),
        );
        s.set_list_filter_placeholder(if tab == 1 { "Filter stacks" } else { "Filter checks" }.into());
        s.set_list_filter(SharedString::new());
        s.set_list_selected(-1);
        s.set_list_rows(ModelRc::default());
        *self.data.borrow_mut() = Data::None;
        self.visible.borrow_mut().clear();
        s.set_list_summary("Loading…".into());
        s.set_list_empty("Loading…".into());
        self.load();
    }

    /// A check's logs when it watches a stack or a container; otherwise
    /// its facts.
    fn show_check(&self, m: &Monitor) {
        let (state, _, _) = rows::check_state(&m.state.status);
        let subtitle = if m.state.message.is_empty() { state } else { format!("{state} · {}", m.state.message) };
        let key = format!("check:{}", m.id);
        match m.resource.as_ref() {
            Some(r) if r.kind == "stack" && !r.id.is_empty() => {
                self.follow_logs(&m.name, &subtitle, path("/api/stacks/{id}/logs", &[("id", &r.id)]), &[], key);
            }
            Some(r) if r.kind == "container" && !r.environment_id.is_empty() && !r.name.is_empty() => {
                let url = path("/api/environments/{id}/containers/{container}/logs", &[("id", &r.environment_id), ("container", &r.name)]);
                self.follow_logs(&m.name, &subtitle, url, &[], key);
            }
            _ => self.show_text(&m.name, &subtitle, &rows::check_text(m)),
        }
    }

    /// Every service of a stack in one stream.
    fn show_stack_logs(&self, stack: &Stack, server: &str) {
        let url = path("/api/stacks/{id}/logs", &[("id", &stack.id)]);
        let about = format!("{} · every service, last 500 lines, following", if server.is_empty() { "Unknown server" } else { server });
        self.follow_logs(&format!("Logs · {}", stack.name), &about, url, &[], format!("stack:{}", stack.id));
    }

    /// Shows the logs again through the pane's filter.
    fn refilter(&self) {
        let Some(ui) = self.state() else { return };
        if !matches!(self.pane.borrow().as_ref(), Some(Pane::Logs { .. })) {
            return;
        }
        let s = ui.global::<AppState>();
        s.set_output_text(rows::filter_lines(&self.log_raw.borrow(), &s.get_output_filter()).into());
    }

    /// Shows one of the Server page's tabs. Overview, Containers,
    /// Networking, Storage and Images are drawn here; the others are the
    /// web's own tabs, shown inside the window.
    fn show_server_tab(&self, tab: i32) {
        let Some(ui) = self.state() else { return };
        let s = ui.global::<AppState>();
        let Some(env) = self.server.borrow().clone() else { return };
        let tabs = crate::detail::server_tabs(&env);
        let id = tabs.get(tab.max(0) as usize).map(|t| t.0).unwrap_or("overview");
        if !matches!(id, "overview" | "containers" | "networks" | "volumes" | "images" | "host") {
            s.set_list_tab(self.server_tab.get());
            return self.open_browser(&format!("/#server/{}/{id}", crate::search::encode(&env.id)));
        }
        self.close_pane();
        self.poll.stop();
        self.server_tab.set(tab);
        s.set_list_tab(tab);
        clear_side(&s);
        self.close_form();
        crate::docker::clear(&s);
        s.set_empty_title(SharedString::new());
        s.set_list_cards(id == "overview" || id == "host");
        s.set_list_card_buttons(ModelRc::default());
        s.set_list_sections(ModelRc::default());
        s.set_list_flat(false);
        s.set_list_side_off(true);
        s.set_list_tabs_side(false);
        s.set_stats_compact(false);
        s.set_list_filter_off(id == "overview" || id == "host");
        s.set_list_filter_wide(id != "overview" && id != "host");
        s.set_list_filter_label(SharedString::new());
        s.set_list_main_title(SharedString::new());
        s.set_list_filter_placeholder(
            match id {
                "containers" => "Find a container or image…",
                "networks" => "Find a network…",
                "volumes" => "Find a volume…",
                "images" => "Find an image…",
                _ => "",
            }
            .into(),
        );
        s.set_list_hint(
            match id {
                "overview" => "Choose a workload to open it · Refresh reads the Server again",
                "containers" => "Enter opens a container's logs · the buttons act on its row",
                "host" => "Files open in the in-app web view",
                _ => "Removing and pruning stay in the browser",
            }
            .into(),
        );
        s.set_list_actions(ModelRc::default());
        s.set_list_filter(SharedString::new());
        s.set_list_selected(-1);
        s.set_list_rows(ModelRc::default());
        set_row_extras(&s, Section::Server, tab);
        let admin = crate::operations::is_admin(&s);
        crate::detail::server_header(&s, &crate::detail::server_view(&env), admin, crate::operations::now());
        *self.data.borrow_mut() = Data::None;
        self.visible.borrow_mut().clear();
        s.set_list_summary(SharedString::new());
        s.set_list_empty("Loading…".into());
        self.load();
    }

    /// Redraws the Server page's heading, and Relationships under a list
    /// tab, from its view.
    fn server_chrome(&self, s: &AppState) {
        let Some(env) = self.server.borrow().clone() else { return };
        let v = crate::detail::server_view(&env);
        let id = self.server_tab_id();
        // A scoped list's own buttons sit in its toolbar, as the web's.
        if matches!(id, "networks" | "volumes" | "images") {
            let mut acts: Vec<ActionItem> = slint::Model::iter(&s.get_list_header_actions()).collect();
            acts.extend(slint::Model::iter(&s.get_list_actions()));
            s.set_list_actions(ModelRc::new(VecModel::from(acts)));
        }
        s.set_list_pickers(ModelRc::default());
        crate::detail::server_header(s, &v, crate::operations::is_admin(s), crate::operations::now());
        s.set_list_tab(self.server_tab.get());
        if id == "overview" {
            crate::detail::server_overview(s, &v, crate::operations::now());
            s.set_detail_after(ModelRc::default());
        } else if id == "host" {
            s.set_detail_on(false);
            s.set_detail_after(ModelRc::default());
            s.set_list_cards(true);
            s.set_list_filter_off(true);
            s.set_list_side_off(true);
            crate::hosts::draw(s, &crate::hosts::view(), crate::operations::is_admin(s), false, wmi_desktop_platform::utc_offset_minutes() as i64);
        } else {
            s.set_detail_on(false);
            s.set_detail_after(ModelRc::new(VecModel::from(crate::detail::relationships(v.relations.as_ref()).into_iter().collect::<Vec<_>>())));
        }
    }

    /// A Compose Stack's page as the web's: breadcrumbs, its source, a line
    /// of facts, the metric strip and the web's tabs (detail.rs).
    pub fn open_stack(&self, page: StackPage) {
        let Some(ui) = self.state() else { return };
        self.close_pane();
        let s = ui.global::<AppState>();
        s.set_section(Section::Stack);
        s.set_list_area("Infrastructure › Compose Stacks".into());
        s.set_list_description(SharedString::new());
        s.set_list_text_only(false);
        clear_side(&s);
        let same = self.stack.borrow().as_ref().is_some_and(|p| p.stack.id == page.stack.id);
        if !same {
            self.stack_tab.set(0);
        }
        self.remember_visit(Visit {
            hash: format!("stack/{}", page.stack.id),
            title: page.stack.name.clone(),
            kind: "Stack".into(),
            context: page.server.clone(),
            ..Default::default()
        });
        *self.stack.borrow_mut() = Some(page);
        self.show_stack_tab(self.stack_tab.get());
    }

    /// The id of the Stack page's chosen tab.
    fn stack_tab_id(&self) -> &'static str {
        let tab = self.stack_tab.get().max(0) as usize;
        self.stack.borrow().as_ref().and_then(|p| crate::detail::stack_tabs(&p.stack).get(tab).map(|t| t.0)).unwrap_or("overview")
    }

    /// Shows one of the Stack page's tabs. The Overview is drawn here and
    /// Logs follows every service in the log viewer; Info (the Git file
    /// viewer), Configuration (the Compose editor), Software, Observe and
    /// Cost are the web's own tabs, shown inside the window.
    fn show_stack_tab(&self, tab: i32) {
        let Some(ui) = self.state() else { return };
        let s = ui.global::<AppState>();
        let Some(page) = self.stack.borrow().clone() else { return };
        let tabs = crate::detail::stack_tabs(&page.stack);
        let id = tabs.get(tab.max(0) as usize).map(|t| t.0).unwrap_or("overview");
        if id == "logs" {
            s.set_list_tab(self.stack_tab.get());
            return self.show_stack_logs(&page.stack, &page.server);
        }
        if id != "overview" {
            s.set_list_tab(self.stack_tab.get());
            return self.open_browser(&format!("/#stack/{}/{id}", crate::search::encode(&page.stack.id)));
        }
        self.close_pane();
        self.poll.stop();
        self.stack_tab.set(tab);
        s.set_list_tab(tab);
        clear_side(&s);
        self.close_form();
        crate::docker::clear(&s);
        s.set_empty_title(SharedString::new());
        s.set_list_cards(true);
        s.set_list_card_buttons(ModelRc::default());
        s.set_list_sections(ModelRc::default());
        s.set_list_flat(false);
        s.set_list_side_off(true);
        s.set_list_tabs_side(false);
        s.set_stats_compact(false);
        s.set_list_filter_off(true);
        s.set_list_filter_wide(false);
        s.set_list_filter_label(SharedString::new());
        s.set_list_main_title(SharedString::new());
        s.set_list_filter_placeholder(SharedString::new());
        s.set_list_hint("Choose a container to follow its logs · Review and Deploy opens the Compose editor".into());
        s.set_list_actions(ModelRc::default());
        s.set_list_pickers(ModelRc::default());
        s.set_list_filter(SharedString::new());
        s.set_list_selected(-1);
        s.set_list_rows(ModelRc::default());
        s.set_list_columns(ModelRc::default());
        set_row_extras(&s, Section::Stack, tab);
        crate::detail::stack_header(&s, &crate::detail::stack_view(&page.stack, &page.server), crate::operations::now());
        *self.data.borrow_mut() = Data::None;
        self.visible.borrow_mut().clear();
        s.set_list_summary(SharedString::new());
        s.set_list_empty("Loading…".into());
        self.load();
    }

    /// Redraws the Stack page's heading and Overview from its view.
    fn stack_chrome(&self, s: &AppState) {
        let Some(p) = self.stack.borrow().clone() else { return };
        let v = crate::detail::stack_view(&p.stack, &p.server);
        s.set_list_pickers(ModelRc::default());
        crate::detail::stack_header(s, &v, crate::operations::now());
        s.set_list_tab(self.stack_tab.get());
        crate::detail::stack_overview(s, &v);
        s.set_detail_after(ModelRc::default());
    }

    /// A Needs Attention item's button or Enter: opens the server, stack or
    /// container logs it is about, or its page in the browser.
    fn side_activated(&self, row: i32) {
        if self.ops_side_activated(row) {
            return;
        }
        enum Go {
            Server(Environment),
            Stack(StackPage),
            Logs(Environment, ContainerItem),
            Section(Section),
            Job(String),
        }
        let admin = self.state().is_some_and(|ui| crate::operations::is_admin(&ui.global::<AppState>()));
        let go = {
            let data = self.data.borrow();
            let Data::Infra(infra) = &*data else { return };
            let Some(item) = usize::try_from(row).ok().and_then(|r| infra.overview.items.get(r)) else { return };
            let env = infra.envs.iter().find(|e| e.id == item.environment_id).cloned();
            let stack = infra.stacks.iter().find(|(st, _, _)| st.id == item.resource_id);
            let job = item.job_id.clone().filter(|j| !j.is_empty() && admin);
            match (item.source.as_str(), item.resource_kind.as_str(), env, stack) {
                ("threshold", ..) => Go::Section(Section::Monitoring),
                ("image-updates", ..) => Go::Section(Section::ImageUpdates),
                ("deployment", ..) if job.is_some() => Go::Job(job.unwrap_or_default()),
                (_, "stack", _, Some((st, _, server))) => Go::Stack(StackPage { stack: st.clone(), server: server.clone() }),
                (_, "container", Some(_), _) if item.category == "Kubernetes" => Go::Section(Section::Kubernetes),
                (_, "container", Some(env), _) => {
                    let id = if item.resource_id.is_empty() { item.resource_name.clone() } else { item.resource_id.clone() };
                    Go::Logs(env, ContainerItem { id, names: vec![format!("/{}", item.resource_name)], ..Default::default() })
                }
                (_, "swarm", ..) => Go::Section(Section::Swarm),
                (_, _, Some(env), _) => Go::Server(env),
                _ => Go::Section(Section::Servers),
            }
        };
        match go {
            Go::Server(env) => self.open_server(env),
            Go::Stack(page) => self.open_stack(page),
            Go::Logs(env, c) => self.show_logs(&env, &c),
            Go::Section(section) => self.choose_section(section),
            Go::Job(id) => {
                self.choose_section(Section::Executions);
                if let Some(ui) = self.state() {
                    ui.global::<AppState>().set_list_filter(id.into());
                }
            }
        }
    }

    /// Sets up the Images page for a tab: its columns, the detail pane and
    /// the header buttons (mockup 11).
    fn images_tab(&self, tab: i32) {
        let Some(ui) = self.state() else { return };
        let s = ui.global::<AppState>();
        s.set_list_columns(if tab == 1 { rows::update_columns() } else { rows::fleet_columns(rows::image_columns()) });
        s.set_list_hint(images_hint(tab).into());
        images_heading(&s, tab);
        s.set_list_selected(-1);
        clear_side(&s);
        if tab == 1 {
            s.set_list_side_columns(rows::pane_columns());
            s.set_list_side_width(360.0);
            s.set_list_side_title("Choose an update".into());
            s.set_list_side_empty("Its details show here.".into());
        }
        let targets = self.checked_targets();
        let mut header = vec![action("images-check", "Check Now", tab == 1 && targets.is_empty(), false)];
        if tab == 1 && !targets.is_empty() {
            let stacks = targets.iter().filter(|t| t.0 == "stack").count();
            let label = match (stacks, targets.len() - stacks) {
                (1, 0) => "Update 1 Stack".to_string(),
                (n, 0) => format!("Update {n} Stacks"),
                (0, 1) => "Update 1 Container".to_string(),
                (0, n) => format!("Update {n} Containers"),
                (_, _) => format!("Update {} Stacks and Containers", targets.len()),
            };
            header.push(action("images-update", &label, true, false));
        }
        s.set_list_header_actions(ModelRc::new(VecModel::from(header)));
    }

    /// The ticked updates' targets, once each: (kind, server, target, name).
    fn checked_targets(&self) -> Vec<(String, String, String, String)> {
        let checked = self.checked.borrow();
        let data = self.data.borrow();
        let Data::Fleet(fl) = &*data else { return vec![] };
        let mut out: Vec<(String, String, String, String)> = Vec::new();
        for (_, u) in fl.available().filter(|(_, u)| checked.contains(&rows::update_id(u))) {
            for t in &u.targets {
                let item = (t.kind.clone(), u.environment_id.clone(), t.id.clone(), t.name.clone());
                if !out.iter().any(|o| o.0 == item.0 && o.1 == item.1 && o.2 == item.2) {
                    out.push(item);
                }
            }
        }
        out
    }

    /// Space or a checkbox on the Image Updates tab ticks an update.
    fn toggled(&self, row: i32) {
        let Some(i) = self.index(row) else { return };
        let id = match &*self.data.borrow() {
            Data::Fleet(fl) => fl.updates.get(i).filter(|u| u.state == "available" && !u.targets.is_empty()).map(rows::update_id),
            _ => None,
        };
        let Some(id) = id else { return };
        {
            let mut checked = self.checked.borrow_mut();
            if !checked.remove(&id) {
                checked.insert(id);
            }
        }
        self.images_tab(1);
        self.render();
        if let Some(ui) = self.state() {
            ui.global::<AppState>().set_list_selected(row);
        }
        self.update_pane();
    }

    /// The detail pane beside the update list shows the selected update.
    fn update_pane(&self) {
        let Some(ui) = self.state() else { return };
        let s = ui.global::<AppState>();
        if s.get_list_tab() != 1 {
            return;
        }
        let i = self.index(s.get_list_selected());
        let data = self.data.borrow();
        let u = match (&*data, i) {
            (Data::Fleet(fl), Some(i)) => fl.updates.get(i),
            _ => None,
        };
        match u {
            Some(u) => {
                s.set_list_side_title(u.image.as_str().into());
                s.set_list_side_rows(rows::model(rows::update_details(u)));
            }
            None => {
                s.set_list_side_title("Choose an update".into());
                s.set_list_side_rows(ModelRc::default());
            }
        }
    }

    /// The web app's page for what the desktop shows now, for Open in
    /// Browser: a server's or a stack's page, or the start page.
    pub fn web_page(&self) -> String {
        let section = self.state().map(|ui| ui.global::<AppState>().get_section());
        match section {
            Some(Section::Infra) => "/#Infrastructure%20overview".to_string(),
            Some(Section::Images) if self.state().is_some_and(|ui| ui.global::<AppState>().get_list_tab() == 1) => "/#Image%20updates".to_string(),
            Some(Section::Images) => "/#Images".to_string(),
            Some(Section::Networks) => "/#Networks".to_string(),
            Some(Section::Hosts) => "/#Hosts".to_string(),
            Some(Section::Environments) => "/#Environments".to_string(),
            Some(Section::Monitoring) => "/#Monitors".to_string(),
            Some(Section::Templates) => "/#App%20templates".to_string(),
            Some(Section::Servicemap) => "/#Service%20map".to_string(),
            Some(Section::Platform) => self.platform.borrow().as_ref().map(|p| platforms::web(p.kind).to_string()).unwrap_or_default(),
            Some(section) if kind_of(section).is_some() => platforms::web(kind_of(section).unwrap_or(Kind::Swarm)).to_string(),
            Some(Section::Inventory) => "/#Inventory".to_string(),
            Some(section) if crate::operations::is_ops(section) => {
                self.ops_web(section, self.state().map(|ui| ui.global::<AppState>().get_list_tab()).unwrap_or(0))
            }
            Some(Section::Hardware) => "/#Hardware".to_string(),
            Some(Section::Volumes) => "/#Volumes".to_string(),
            Some(Section::Server) => self.server.borrow().as_ref().map(|e| format!("/#server/{}/overview", e.id)).unwrap_or_default(),
            Some(Section::Stack) => self.stack.borrow().as_ref().map(|p| format!("/#stack/{}/{}", p.stack.id, self.stack_tab_id())).unwrap_or_default(),
            _ => String::new(),
        }
    }

    /// Fetches the current section.
    pub fn load(&self) {
        let Some(ui) = self.state() else { return };
        let Some(client) = self.client() else { return };
        let section = ui.global::<AppState>().get_section();
        let server = self.server.borrow().clone();
        let stack = self.stack.borrow().clone();
        let tab = match section {
            Section::Stack => self.stack_tab.get(),
            Section::Monitoring => ui.global::<AppState>().get_list_tab(),
            Section::Platform => self.platform_tab.get(),
            section if crate::operations::is_ops(section) => ui.global::<AppState>().get_list_tab(),
            _ => self.server_tab.get(),
        };
        let platform = self.platform.borrow().clone();
        let focus = self.ops.borrow().focus.clone();
        let generation = self.generation.get() + 1;
        self.generation.set(generation);
        self.rt.spawn(async move {
            let result = match (section, platform) {
                (Section::Platform, Some(p)) => cluster_tab(&client, &p, tab).await,
                (section, _) if kind_of(section).is_some() => clusters(&client, kind_of(section).unwrap_or(Kind::Swarm)).await,
                (section, _) if crate::operations::is_ops(section) => crate::operations::fetch(&client, section, tab, focus).await,
                _ => fetch(&client, section, server, stack, tab).await,
            };
            on_ui(move |app, ui| {
                if app.generation.get() != generation {
                    return;
                }
                let s = ui.global::<AppState>();
                match result {
                    Ok((data, note)) => {
                        if let (Data::Servers(list), Section::Servers) = (&data, section) {
                            s.set_server_count(list.len() as i32);
                            servers_empty(&s, list.is_empty());
                            app.fleet_stats();
                        }
                        *app.data.borrow_mut() = data;
                        s.set_list_empty(
                            match section {
                                Section::Infra => "No servers yet.",
                                Section::Images => match s.get_list_tab() {
                                    1 => "Every image is current.",
                                    2 => "No unused images.",
                                    3 => "No dangling images.",
                                    _ => "No images match.",
                                },
                                Section::Networks => "No networks match.",
                                Section::Volumes => "No volumes match.",
                                Section::Servers => "No servers yet.",
                                Section::Containers => "No containers match.",
                                Section::Executions => "No executions match.",
                                Section::Alerts => "No alerts match.",
                                Section::Notifications => "Your inbox is empty.",
                                Section::Terminals => "No terminal sessions. Open one from Servers or Containers.",
                                Section::Stacks => "No Compose stacks match.",
                                Section::Hosts => "No hosts yet.",
                                Section::Environments => "No environments yet.",
                                Section::Templates => "No templates yet. Add a template source in the browser.",
                                Section::Servicemap => "The inventory has no services yet.",
                                Section::Swarm | Section::Kubernetes | Section::Proxmox | Section::Azure => "None connected yet. Connect one in the browser.",
                                Section::Platform => "Nothing here.",
                                Section::Monitoring if s.get_list_tab() == 1 => "No Compose stacks yet.",
                                Section::Monitoring => "No health checks yet. Add them in the browser under Monitors.",
                                Section::Inventory => "The inventory is empty.",
                                Section::Hardware => "No hardware in the inventory yet. Add machines in the browser.",
                                Section::Server => match app.server_tab_id() {
                                    "containers" => "No containers on this Server match.",
                                    "networks" => "No networks on this Server match.",
                                    "volumes" => "No volumes on this Server match.",
                                    "images" => "No images on this Server match.",
                                    _ => "",
                                },
                                section => crate::operations::empty(section, s.get_list_tab()),
                            }
                            .into(),
                        );
                        app.render();
                        if let Some(note) = note {
                            s.set_list_summary(format!("{} · {note}", s.get_list_summary()).into());
                        }
                    }
                    Err(e) => {
                        let text = explain(&e);
                        s.set_list_empty(text.clone().into());
                        s.set_list_summary(text.into());
                    }
                }
            });
        });
    }

    /// Redraws the table from the loaded data, the tab and the filter.
    pub fn render(&self) {
        let Some(ui) = self.state() else { return };
        let s = ui.global::<AppState>();
        // The server page's tabs choose what loads, not a filter.
        let tab = if matches!(s.get_section(), Section::Server | Section::Stack | Section::Monitoring | Section::Platform) { -1 } else { s.get_list_tab() };
        let spec = match s.get_section() {
            Section::Platform => self.platform.borrow().as_ref().and_then(|p| platforms::tabs(p.kind).get(self.platform_tab.get().max(0) as usize)),
            section => kind_of(section).map(platforms::list),
        };
        let today = rows::today();
        let filter = s.get_list_filter().to_lowercase();
        let selected_id = self.selected_id();
        let data = self.data.borrow();
        let keep = |hay: String| filter.is_empty() || hay.to_lowercase().contains(&filter);
        let mut visible = Vec::new();
        let mut table = Vec::new();
        let mut auto_attach: Option<TerminalSession> = None;
        let total = match &*data {
            Data::None => 0,
            Data::Servers(l) => l.len(),
            Data::Containers(l) => l.len(),
            Data::Jobs(l) => l.len(),
            Data::Alerts(l) => l.len(),
            Data::Inbox(l) => l.len(),
            Data::Terminals(l) => l.len(),
            Data::Stacks(l) => l.len(),
            Data::Infra(i) => i.overview.servers.len(),
            Data::Assets(a) => a.items.len(),
            Data::Checks(l) => l.len(),
            Data::Platform(l) => l.len(),
            Data::Templates(t) => t.items.len(),
            Data::Map(m) => m.nodes.len(),
            Data::Ops(o) => o.len(),
            Data::Detail => 0,
            Data::Fleet(fl) => match s.get_section() {
                Section::Networks => fl.networks.len(),
                Section::Volumes => fl.volumes.len(),
                _ => match tab {
                    1 => fl.available().count(),
                    2 => fl.images.iter().filter(|(_, im)| im.containers == 0 && !im.dangling).count(),
                    3 => fl.images.iter().filter(|(_, im)| im.dangling).count(),
                    _ => fl.images.len(),
                },
            },
        };
        let checked = self.checked.borrow();
        let mut checks_summary = None;
        let mut redraw_map = false;
        match &*data {
            Data::None | Data::Detail => {}
            Data::Stacks(list) => {
                for (i, (stack, status, server)) in list.iter().enumerate() {
                    let state = status.as_ref().map(|s| s.state.as_str()).unwrap_or("");
                    let tab_ok = match tab {
                        1 => matches!(state, "running" | "partial"),
                        2 => state == "stopped",
                        _ => true,
                    };
                    if tab_ok && keep(format!("{} {server}", stack.name)) {
                        visible.push(i);
                        table.push(rows::stack_row(stack, status.as_ref(), server));
                    }
                }
            }
            Data::Servers(list) if s.get_section() == Section::Servers => {
                let fleet = crate::servers::fleet();
                let admin = crate::operations::is_admin(&s);
                let mut shown = vec![];
                let mut buttons = vec![];
                for (i, a) in fleet.agents.iter().enumerate().take(list.len()) {
                    if keep(format!("{} {}", a.name, a.tags.as_deref().unwrap_or_default().join(" "))) {
                        visible.push(i);
                        table.push(crate::servers::card(a));
                        buttons.push(crate::servers::buttons(a, admin));
                        shown.push(a);
                    }
                }
                s.set_list_card_buttons(ModelRc::new(VecModel::from(buttons)));
                s.set_list_card_height(crate::servers::RICH);
                s.set_list_sections(if admin { crate::servers::sections(&fleet) } else { ModelRc::default() });
            }
            Data::Servers(list) => {
                for (i, e) in list.iter().enumerate() {
                    if keep(format!("{} {} {} {}", e.name, e.endpoint, e.kind, e.tags.as_deref().unwrap_or_default().join(" "))) {
                        visible.push(i);
                        table.push(rows::server_row(e));
                    }
                }
            }
            Data::Containers(list) if matches!(s.get_section(), Section::Containers | Section::Server) => {
                if s.get_section() == Section::Server {
                    if let Some(e) = self.server.borrow().as_ref() {
                        crate::docker::set_servers(std::slice::from_ref(e));
                    }
                }
                let role = if crate::operations::is_admin(&s) {
                    "admin"
                } else if s.get_role_label() == "Viewer" {
                    "viewer"
                } else {
                    "operator"
                };
                let (v, t) = crate::docker::render(&s, list, &filter, role);
                visible = v;
                table = t;
            }
            Data::Containers(list) => {
                for (i, (e, c)) in list.iter().enumerate() {
                    if (tab == 0 && c.state != "running") || !keep(format!("{} {} {} {} {}", c.name(), c.image, c.stack(), e.name, c.id)) {
                        continue;
                    }
                    visible.push(i);
                    table.push(rows::container_row(&e.name, c));
                }
            }
            Data::Jobs(list) => {
                for (i, j) in list.iter().enumerate() {
                    let tab_ok = match tab {
                        1 => j.is_active(),
                        2 => j.state == "failed",
                        _ => true,
                    };
                    if tab_ok && keep(format!("{} {} {} {}", j.label, j.kind, j.resource, j.actor)) {
                        visible.push(i);
                        table.push(rows::job_row(j));
                    }
                }
            }
            Data::Alerts(list) => {
                for (i, a) in list.iter().enumerate() {
                    let tab_ok = match tab {
                        0 => a.resolved_at.is_none(),
                        1 => a.resolved_at.is_some(),
                        _ => true,
                    };
                    if tab_ok && keep(format!("{} {} {} {}", a.title, a.message, a.environment, a.resource_name)) {
                        visible.push(i);
                        table.push(rows::alert_row(a));
                    }
                }
            }
            Data::Inbox(list) => {
                for (i, n) in list.iter().enumerate() {
                    if (tab == 1 && n.read_at.is_some()) || !keep(format!("{} {} {}", n.title, n.message, n.environment)) {
                        continue;
                    }
                    visible.push(i);
                    table.push(rows::inbox_row(n));
                }
            }
            Data::Terminals(list) => {
                visible = (0..list.len()).collect();
                s.set_terms_on(true);
                s.set_list_cards(true);
                s.set_list_filter_off(true);
                s.set_list_side_off(true);
                s.set_list_summary(SharedString::new());
                // As the web: the first running session shows when none is open.
                if self.terms.borrow().is_empty() {
                    if let Some(first) = list.iter().find(|t| t.state == "running").cloned() {
                        auto_attach = Some(first);
                    }
                }
                let current = self.terms.borrow().get(self.term_current.get()).map(|x| x.id.clone()).unwrap_or_default();
                s.set_term_items(ModelRc::new(VecModel::from(crate::terminals::items(list, &current))));
            }
            Data::Map(m) => {
                for (i, n) in m.nodes.iter().enumerate() {
                    if keep(format!("{} {}", n.name, n.kind)) {
                        visible.push(i);
                        table.push(crate::servicemap::table_row(m, i));
                    }
                }
                // Find a service: the first match is chosen on the map.
                if !filter.is_empty() {
                    if let Some(first) = visible.first() {
                        self.map_selected.set(*first as i32);
                    }
                }
                redraw_map = true;
            }
            Data::Templates(list) => {
                for (i, (t, _)) in list.items.iter().enumerate() {
                    if keep(format!("{} {} {} {}", t.title, t.name, t.description, t.categories.join(" "))) {
                        visible.push(i);
                        table.push(crate::templates::card(t));
                    }
                }
            }
            Data::Platform(list) => {
                if let Some(spec) = spec {
                    for (i, v) in list.iter().enumerate() {
                        if keep(platforms::haystack(v)) {
                            visible.push(i);
                            table.push(platforms::row(v, spec, i, &today));
                        }
                    }
                }
            }
            Data::Checks(list) => {
                for (i, m) in list.iter().enumerate() {
                    if keep(format!("{} {} {}", m.name, rows::check_target(m), m.state.message)) {
                        visible.push(i);
                        table.push(rows::check_row(m));
                    }
                }
                let count = |st: &str| list.iter().filter(|m| m.state.status == st).count();
                let counts = [list.len().to_string(), String::new()].map(SharedString::from);
                s.set_list_tab_counts(ModelRc::new(VecModel::from(counts.to_vec())));
                checks_summary = Some(format!("{} failing · {} pending · {} passing", count("down"), count("pending"), count("up")));
            }
            Data::Assets(a) => {
                for (i, (x, kind)) in a.items.iter().enumerate() {
                    let (sm, at) = (&x.summary, &x.attributes);
                    if keep(format!("{} {kind} {} {} {} {}", sm.name, sm.location, at.manufacturer, at.model, at.serial)) {
                        visible.push(i);
                        table.push(if a.hardware { rows::hardware_row(x, kind, &a.today) } else { rows::asset_row(sm, kind) });
                    }
                }
            }
            Data::Ops(o) => self.ops_rows(&s, o, &keep, &mut visible, &mut table),
            Data::Infra(infra) => {
                visible = crate::infra::render(&s, infra, crate::operations::is_admin(&s), crate::operations::now());
                s.set_list_card_buttons(ModelRc::default());
                s.set_image_update_count(infra.overview.counts.image_updates as i32);
            }
            Data::Fleet(fl)
                if matches!(s.get_section(), Section::Networks | Section::Volumes | Section::Server) || (s.get_section() == Section::Images && tab != 1) =>
            {
                let role = if crate::operations::is_admin(&s) {
                    "admin"
                } else if s.get_role_label() == "Viewer" {
                    "viewer"
                } else {
                    "operator"
                };
                let page = match (s.get_section(), self.server_tab_id()) {
                    (Section::Server, "networks") | (Section::Networks, _) => Section::Networks,
                    (Section::Server, "volumes") | (Section::Volumes, _) => Section::Volumes,
                    _ => Section::Images,
                };
                if s.get_section() == Section::Server {
                    if let Some(e) = self.server.borrow().as_ref() {
                        crate::docker::set_servers(std::slice::from_ref(e));
                    }
                }
                let (v, t) = match page {
                    Section::Networks => crate::engine::networks(&s, fl, role),
                    Section::Volumes => crate::engine::volumes(&s, fl, role),
                    _ => {
                        s.set_image_update_count(fl.available().count() as i32);
                        crate::engine::images(&s, fl, &filter, role)
                    }
                };
                visible = v;
                table = t;
            }
            Data::Fleet(fl) => {
                let env = |i: usize| fl.envs.get(i).map(|e| (e.id.as_str(), e.name.as_str())).unwrap_or(("", ""));
                match s.get_section() {
                    Section::Networks => {
                        for (i, (e, n)) in fl.networks.iter().enumerate() {
                            let (id, name) = env(*e);
                            if keep(format!("{} {} {name}", n.name, n.driver)) {
                                visible.push(i);
                                table.push(rows::fleet_row(rows::network_row(n), id, name));
                            }
                        }
                    }
                    Section::Volumes => {
                        for (i, (e, v)) in fl.volumes.iter().enumerate() {
                            let (id, name) = env(*e);
                            if keep(format!("{} {} {name}", v.name, v.driver)) {
                                visible.push(i);
                                table.push(rows::fleet_row(rows::volume_row(v), id, name));
                            }
                        }
                    }
                    _ if tab == 1 => {
                        s.set_stats(update_stats(&fl.updates));
                        for (i, u) in fl.available() {
                            if keep(format!("{} {} {}", u.image, u.environment, rows::update_targets(u))) {
                                visible.push(i);
                                table.push(rows::update_row(u, checked.contains(&rows::update_id(u))));
                            }
                        }
                    }
                    _ => {
                        for (i, (e, im)) in fl.images.iter().enumerate() {
                            let shown = match tab {
                                2 => im.containers == 0 && !im.dangling,
                                3 => im.dangling,
                                _ => true,
                            };
                            let (id, name) = env(*e);
                            if shown && keep(format!("{} {} {name}", im.tags.as_deref().unwrap_or_default().join(" "), im.id)) {
                                visible.push(i);
                                table.push(rows::fleet_row(rows::image_row(im), id, name));
                            }
                        }
                    }
                }
                if s.get_section() == Section::Images {
                    let unused = fl.images.iter().filter(|(_, im)| im.containers == 0 && !im.dangling).count();
                    let dangling = fl.images.iter().filter(|(_, im)| im.dangling).count();
                    let counts = [fl.images.len(), fl.available().count(), unused, dangling].map(|n| SharedString::from(n.to_string()));
                    s.set_list_tab_counts(ModelRc::new(VecModel::from(counts.to_vec())));
                    s.set_image_update_count(fl.available().count() as i32);
                }
            }
        }
        drop(checked);
        drop(data);
        // Keep the same row selected when it is still shown.
        let mut reselect = selected_id.and_then(|id| table.iter().position(|r| r.id == id.as_str())).map(|i| i as i32).unwrap_or(-1);
        if reselect < 0 && s.get_section() == Section::Fleets && !table.is_empty() {
            reselect = 0;
        }
        let shown = table.len();
        *self.visible.borrow_mut() = visible;

        if let Some(kind) = kind_of(s.get_section()).filter(|_| table.is_empty() && !matches!(*self.data.borrow(), Data::None)) {
            let (title, text, button) = platforms::empty(kind);
            s.set_empty_title(title.into());
            s.set_empty_text(text.into());
            s.set_empty_action(if button.is_empty() { ActionItem::default() } else { action("browser", button, true, false) });
        }
        s.set_list_rows(rows::model(table));
        s.set_list_selected(reselect);
        if reselect >= 0 && crate::operations::is_ops(s.get_section()) {
            self.ops_reselected(reselect);
        }
        // The web shows no count; only a filtered list says how much is hidden.
        s.set_list_summary(
            if shown == total || s.get_list_actions_width() > 0.0 || s.get_infra_on() { String::new() } else { format!("{shown} of {total} shown") }.into(),
        );
        if s.get_section() == Section::Platform {
            self.platform_pane(reselect);
        }
        if s.get_section() == Section::Server {
            self.server_chrome(&s);
            s.set_list_summary(SharedString::new());
        }
        if s.get_section() == Section::Stack {
            self.stack_chrome(&s);
            s.set_list_summary(SharedString::new());
        }
        if s.get_section() == Section::Overview {
            s.set_list_cards(true);
            s.set_list_filter_off(true);
            s.set_list_side_off(true);
            s.set_list_description(SharedString::new());
            let recent = self.recent();
            crate::overview::draw(&s, &crate::overview::view(), &recent, crate::operations::is_admin(&s), crate::operations::now());
            s.set_list_summary(SharedString::new());
        }
        if s.get_section() == Section::ImageUpdates {
            self.draw_updates(&s);
        }
        if s.get_section() == Section::Inventory {
            s.set_list_cards(true);
            s.set_list_filter_off(true);
            s.set_list_side_off(true);
            self.redraw_inv();
        }
        if s.get_section() == Section::Environments {
            s.set_list_cards(true);
            s.set_list_filter_off(true);
            s.set_list_side_off(true);
            s.set_list_summary(SharedString::new());
            self.redraw_envs();
        }
        if s.get_section() == Section::Hosts {
            s.set_list_cards(true);
            s.set_list_filter_off(true);
            s.set_list_side_off(true);
            s.set_list_summary(SharedString::new());
            crate::hosts::draw(&s, &crate::hosts::view(), crate::operations::is_admin(&s), true, wmi_desktop_platform::utc_offset_minutes() as i64);
        }
        if let Some(first) = auto_attach {
            // After this drawing: attaching chooses the page again.
            on_ui(move |app, _| {
                if app.terms.borrow().is_empty() {
                    app.attach_terminal(first);
                }
            });
        }
        if redraw_map {
            self.draw_map();
        }
        if let Some(text) = checks_summary {
            s.set_list_summary(if shown == total { text } else { format!("{shown} of {total} shown · {text}") }.into());
        }
        if s.get_section() == Section::Images && tab == 1 {
            let checked = match &*self.data.borrow() {
                Data::Fleet(fl) => fl.last_check.as_deref().map(rows::short_time).unwrap_or_else(|| "never".into()),
                _ => String::new(),
            };
            s.set_list_summary(format!("Checked {checked} · {shown} update{}", if shown == 1 { "" } else { "s" }).into());
            self.update_pane();
        }
    }

    /// The id of the selected row, if any.
    fn selected_id(&self) -> Option<SharedString> {
        let ui = self.state()?;
        let s = ui.global::<AppState>();
        let row = s.get_list_selected();
        if row < 0 {
            return None;
        }
        slint::Model::row_data(&s.get_list_rows(), row as usize).map(|r| r.id)
    }

    /// The index into the loaded data of a table row.
    fn index(&self, row: i32) -> Option<usize> {
        usize::try_from(row).ok().and_then(|r| self.visible.borrow().get(r).copied())
    }

    fn selection_changed(&self, row: i32) {
        if self.state().is_some_and(|ui| crate::operations::is_ops(ui.global::<AppState>().get_section())) {
            self.ops_selected(row);
            return;
        }
        if self.state().is_some_and(|ui| ui.global::<AppState>().get_section() == Section::Images) {
            self.update_pane();
            return;
        }
        let Some(i) = self.index(row) else { return };
        if self.state().is_some_and(|ui| ui.global::<AppState>().get_section() == Section::Platform) {
            self.platform_pane(row);
            return;
        }
        if self.state().is_some_and(|ui| ui.global::<AppState>().get_section() == Section::Servicemap) {
            if let Some(i) = self.index(row) {
                self.choose_service(i as i32);
            }
            return;
        }
        let monitoring = self.state().is_some_and(|ui| ui.global::<AppState>().get_section() == Section::Monitoring);
        if monitoring {
            let (check, stack) = match &*self.data.borrow() {
                Data::Checks(list) => (list.get(i).cloned(), None),
                Data::Stacks(list) => (None, list.get(i).map(|(st, _, server)| (st.clone(), server.clone()))),
                _ => (None, None),
            };
            if let Some(m) = check {
                self.show_check(&m);
            }
            if let Some((st, server)) = stack {
                self.show_stack_logs(&st, &server);
            }
            return;
        }
        let job = match &*self.data.borrow() {
            Data::Jobs(list) => list.get(i).cloned(),
            _ => None,
        };
        if let Some(job) = job {
            self.show_job(&job);
        }
    }

    fn activated(&self, row: i32) {
        let section = self.state().map(|ui| ui.global::<AppState>().get_section());
        if section.is_some_and(crate::operations::is_ops) {
            self.ops_activated(row);
            return;
        }
        if section == Some(Section::Monitoring) {
            self.selection_changed(row);
            return;
        }
        if section == Some(Section::Platform) {
            self.platform_logs(row);
            return;
        }
        if section == Some(Section::Infra) {
            self.side_activated(row);
            return;
        }
        if section == Some(Section::Servicemap) {
            if let Some(i) = self.index(row) {
                self.open_service(i as i32);
            }
            return;
        }
        if section == Some(Section::Templates) {
            if let Some(i) = self.index(row) {
                self.open_deploy(i);
            }
            return;
        }
        if let Some(kind) = section.and_then(kind_of) {
            let item = self.index(row).and_then(|i| match &*self.data.borrow() {
                Data::Platform(list) => list.get(i).cloned(),
                _ => None,
            });
            if let Some(v) = item {
                self.open_platform(platforms::cluster(kind, &v));
            }
            return;
        }
        let Some(i) = self.index(row) else { return };
        enum Next {
            Server(Environment),
            Logs(Environment, ContainerItem),
            Job(Job),
            Browser,
            Read(i64),
            Attach(TerminalSession),
            Stack(StackPage),
            ServerTab(Environment, &'static str),
            Page(String),
        }
        let next = match &*self.data.borrow() {
            Data::Servers(l) => l.get(i).map(|e| Next::Server(e.clone())),
            Data::Containers(l) => l.get(i).map(|(e, c)| Next::Logs(e.clone(), c.clone())),
            Data::Jobs(l) => l.get(i).map(|j| Next::Job(j.clone())),
            Data::Alerts(_) => Some(Next::Browser),
            Data::Inbox(l) => l.get(i).map(|n| Next::Read(n.id)),
            Data::Terminals(l) => l.get(i).map(|t| Next::Attach(t.clone())),
            Data::Stacks(l) => l.get(i).map(|(s, _, server)| Next::Stack(StackPage { stack: s.clone(), server: server.clone() })),
            Data::Infra(infra) => {
                let id = infra.overview.servers.get(i).map(|sv| sv.environment_id.clone()).unwrap_or_default();
                infra.envs.iter().find(|e| e.id == id).map(|e| Next::Server(e.clone()))
            }
            Data::Fleet(fl) => {
                let section = self.state().map(|ui| ui.global::<AppState>().get_section());
                let tab = self.state().map(|ui| ui.global::<AppState>().get_list_tab()).unwrap_or(0);
                let server = |e: usize, t: &'static str| fl.envs.get(e).map(|env| Next::ServerTab(env.clone(), t));
                match section {
                    Some(Section::Networks) => fl.networks.get(i).and_then(|(e, _)| server(*e, "networks")),
                    Some(Section::Volumes) => fl.volumes.get(i).and_then(|(e, _)| server(*e, "volumes")),
                    _ if tab == 1 => fl.updates.get(i).and_then(|u| {
                        let stack = u.targets.iter().find(|t| t.kind == "stack").and_then(|t| fl.stacks.iter().find(|(st, _, _)| st.id == t.id));
                        match stack {
                            Some((st, _, server)) => Some(Next::Stack(StackPage { stack: st.clone(), server: server.clone() })),
                            None => fl.envs.iter().find(|e| e.id == u.environment_id).map(|e| Next::ServerTab(e.clone(), "containers")),
                        }
                    }),
                    _ => fl.images.get(i).and_then(|(e, _)| server(*e, "images")),
                }
            }
            Data::Assets(a) => a.items.get(i).map(|(x, _)| Next::Page(format!("/#inventory/asset/{}", x.summary.id))),
            Data::Checks(_) | Data::Platform(_) | Data::Templates(_) | Data::Map(_) | Data::Ops(_) | Data::None | Data::Detail => None,
        };
        match next {
            Some(Next::Server(env)) => self.open_server(env),
            Some(Next::Logs(e, c)) => self.show_logs(&e, &c),
            Some(Next::Job(j)) => self.show_job(&j),
            Some(Next::Browser) => self.open_browser(""),
            Some(Next::Page(page)) => self.open_browser(&page),
            Some(Next::Read(id)) => {
                self.post(path("/api/notifications/{id}/read", &[("id", &id.to_string())]), None, "Marked read.");
                self.open_browser("");
            }
            Some(Next::Attach(t)) => self.attach_terminal(t),
            Some(Next::Stack(page)) => self.open_stack(page),
            Some(Next::ServerTab(env, id)) => {
                let tab = crate::detail::server_tabs(&env).iter().position(|t| t.0 == id).unwrap_or(0) as i32;
                self.open_server(env);
                self.show_server_tab(tab);
            }
            None => {}
        }
    }

    /// Wake: the async Server stays connected after its next check-in.
    fn server_wake(&self, a: wmi_desktop_core::models::Agent) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let answer = client.call("POST", &format!("/api/agents/{}/wake", crate::operations::catalog::urlencode(&a.id)), &[], None).await;
            on_ui(move |app, _| match answer {
                Ok(v) => app.summary(crate::servers::woke(&a.name, &v)),
                Err(e) => app.summary(format!("Not done: {}", explain(&e))),
            });
        });
    }

    /// Add or Edit SSH Server: every workspace with its SSH Credentials
    /// (connection resources of type ssh), as the web's dialog reads them.
    fn ssh_form(&self, s: Option<wmi_desktop_core::models::SshServer>) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let mut logins: crate::servers::Logins = vec![];
            let list = client.call("GET", "/api/workspaces", &[], None).await;
            for w in list.ok().and_then(|v| v.as_array().cloned()).unwrap_or_default() {
                let id = w["id"].as_str().unwrap_or_default().to_string();
                let path = format!("/api/connection-resources?workspaceId={}", crate::operations::catalog::urlencode(&id));
                let creds = client.call("GET", &path, &[], None).await.ok().and_then(|v| v.as_array().cloned()).unwrap_or_default();
                let creds = creds
                    .iter()
                    .filter(|c| c["type"] == "ssh")
                    .map(|c| (c["id"].as_str().unwrap_or_default().to_string(), c["name"].as_str().unwrap_or_default().to_string()))
                    .collect();
                let first = w["default"].as_bool().unwrap_or(false);
                let entry = (id, w["name"].as_str().unwrap_or_default().to_string(), creds);
                if first {
                    logins.insert(0, entry);
                } else {
                    logins.push(entry);
                }
            }
            on_ui(move |app, _| {
                let fleet = crate::servers::fleet();
                app.open_form(crate::servers::ssh_form(s.as_ref(), &logins, &fleet.agents));
            });
        });
    }

    /// A Server card on the overview: its page, or its alert thresholds.
    /// The page's asset key in the inventory (server:… or stack:…).
    fn asset_key(&self) -> String {
        let section = self.state().map(|ui| ui.global::<AppState>().get_section());
        match section {
            Some(Section::Stack) => self.stack.borrow().as_ref().map(|p| format!("stack:{}", p.stack.id)).unwrap_or_default(),
            _ => self.server.borrow().as_ref().map(|e| format!("server:{}", e.id)).unwrap_or_default(),
        }
    }

    /// A breadcrumb on a Server's or Stack's page.
    fn crumb(&self, i: i32) {
        let section = self.state().map(|ui| ui.global::<AppState>().get_section());
        match (section, i) {
            (Some(Section::Stack), 1) => self.open_server_of_stack(),
            (Some(Section::Stack), _) => self.choose_section(Section::Stacks),
            _ => self.open_browser("/#Environments"),
        }
    }

    /// Opens the Server a Stack runs on.
    fn open_server_of_stack(&self) {
        let Some(page) = self.stack.borrow().clone() else { return };
        let Some(client) = self.client() else { return };
        let id = page.stack.environment_id.clone();
        self.rt.spawn(async move {
            let envs: Vec<Environment> = client.call_as("GET", "/api/environments", &[], None).await.unwrap_or_default();
            if let Some(env) = envs.into_iter().find(|e| e.id == id) {
                on_ui(move |app, _| app.open_server(env));
            }
        });
    }

    /// An Operational Context link.
    fn detail_link(&self, panel: i32, i: i32) {
        let section = self.state().map(|ui| ui.global::<AppState>().get_section());
        if panel != 2 {
            return;
        }
        match (section, i) {
            (_, 0) => self.choose_section(Section::Backups),
            (_, 1) => self.open_browser("/#Vulnerabilities"),
            (Some(Section::Stack), 2) => self.choose_section(Section::Executions),
            _ => {}
        }
    }

    /// A link in an Overview table: a workload, a service's container or a
    /// related asset.
    fn detail_cell(&self, panel: i32, row: i32, col: i32, k: i32) {
        let section = self.state().map(|ui| ui.global::<AppState>().get_section());
        if section == Some(Section::Overview) {
            if panel == 2 && col == 0 {
                if let Some(env) = crate::overview::view().envs.get(row.max(0) as usize).cloned() {
                    self.open_server(env);
                }
            }
            return;
        }
        let rels = match section {
            Some(Section::Stack) => self.stack.borrow().as_ref().map(|p| crate::detail::stack_view(&p.stack, &p.server).relations).unwrap_or_default(),
            _ => self.server.borrow().as_ref().map(|e| crate::detail::server_view(e).relations).unwrap_or_default(),
        };
        let is_rels = panel >= 100 || (section == Some(Section::Stack) && panel == 3) || (section == Some(Section::Server) && panel == 4);
        if is_rels {
            // The rows run: a heading, its edges, a heading, its edges.
            let Some(r) = rels else { return };
            let mut list = vec![];
            for out in [true, false] {
                let edges: Vec<_> = r.edges.iter().filter(|e| if out { e.from == r.asset } else { e.to == r.asset }).collect();
                if !edges.is_empty() {
                    list.push(None);
                    list.extend(edges.into_iter().map(|e| Some(if out { e.to.clone() } else { e.from.clone() })));
                }
            }
            if let Some(Some(id)) = list.get(row.max(0) as usize) {
                self.open_browser(&format!("/#inventory/asset/{}", crate::search::encode(id)));
            }
            return;
        }
        match section {
            Some(Section::Server) if panel == 3 && col == 0 => {
                let Some(env) = self.server.borrow().clone() else { return };
                let v = crate::detail::server_view(&env);
                let Some(list) = v.containers.as_ref() else { return };
                let groups = crate::detail::workloads(list, &v.stacks, &env.id);
                let Some(g) = groups.get(row.max(0) as usize) else { return };
                match (g.project, g.stack, g.containers.first()) {
                    (true, Some(st), _) => {
                        let page = StackPage { stack: st.clone(), server: env.name.clone() };
                        self.open_stack(page);
                    }
                    (_, _, Some(c)) => {
                        let c = (*c).clone();
                        self.show_logs(&env, &c);
                    }
                    _ => {}
                }
            }
            Some(Section::Stack) if panel == 0 && col == 0 && k >= 0 => {
                let Some(p) = self.stack.borrow().clone() else { return };
                let v = crate::detail::stack_view(&p.stack, &p.server);
                let declared = p.stack.services.clone().unwrap_or_default();
                let Some(d) = declared.get(row.max(0) as usize) else { return };
                let live = v.services.as_ref().and_then(|x| x.services.iter().find(|s| s.name == d.name).cloned());
                let Some(c) = live.and_then(|l| l.containers.get(k as usize).cloned()) else { return };
                let env = Environment { id: p.stack.environment_id.clone(), name: p.server.clone(), ..Default::default() };
                let item = ContainerItem {
                    id: c.id.clone(),
                    names: c.names.clone(),
                    image: c.image.clone(),
                    state: c.state.clone(),
                    status: c.status.clone(),
                    ..Default::default()
                };
                self.show_logs(&env, &item);
            }
            _ => {}
        }
    }

    /// A line of the Overview's Needs Attention (Review) or Continue
    /// Working.
    fn detail_item(self: &Rc<Self>, panel: i32, i: i32) {
        let v = crate::overview::view();
        if panel == 1 {
            let recent = self.recent();
            if let Some(visit) = recent.get(i.max(0) as usize) {
                self.open_hash(&visit.hash.clone());
            }
            return;
        }
        let targets = crate::overview::targets(&v);
        match targets.get(i.max(0) as usize) {
            Some(crate::overview::Target::Engine(e)) => self.open_server((*e).clone()),
            Some(crate::overview::Target::Item(item)) => {
                if item.page == "Containers" && !item.environment_id.is_empty() {
                    self.choose_section(Section::Containers);
                    if let Some(ui) = self.state() {
                        ui.global::<AppState>().set_list_filter(item.resource_name.as_str().into());
                    }
                    self.render();
                } else if item.page == "Compose stacks" && !item.resource_id.is_empty() {
                    self.open_hash(&format!("stack/{}", item.resource_id));
                } else {
                    let page = if crate::nav::ITEMS.iter().any(|it| it.page == item.page) { item.page.as_str() } else { "Alerts" };
                    self.open_hash(page);
                }
            }
            None => {}
        }
    }

    /// Image Updates as the web's page, with Schedule and Notifications
    /// always open.
    fn draw_updates(&self, s: &AppState) {
        let v = crate::imageupdates::view();
        let admin = crate::operations::is_admin(s);
        s.set_list_cards(true);
        s.set_list_filter_off(true);
        s.set_list_side_off(true);
        s.set_list_summary(SharedString::new());
        s.set_list_header_actions(ModelRc::new(VecModel::from(if admin { vec![action("updates-check", "Check Now", true, false)] } else { vec![] })));
        crate::imageupdates::draw(s, &v, admin, wmi_desktop_platform::utc_offset_minutes() as i64);
        let open = self.form.borrow().as_ref().map(|f| f.path == "/api/image-updates/settings");
        match open {
            Some(true) => {
                // Saving moves the version on; the next save sends the new one.
                if let Some(f) = self.form.borrow_mut().as_mut() {
                    if !f.busy {
                        f.base["version"] = json!(v.settings.version);
                    }
                }
            }
            Some(false) => {}
            None => self.open_form(crate::imageupdates::settings_form(&v, admin)),
        }
    }

    /// Turns automatic updates on or off for an image's target.
    fn upd_toggle(&self, row: i32, target: i32) {
        let v = crate::imageupdates::view();
        let Some(img) = v.images.get(row.max(0) as usize) else { return };
        let Some(t) = img.targets.get(target.max(0) as usize) else { return };
        let (method, p, body) = match crate::imageupdates::policy_for(&v, &t.kind, &t.id, &img.environment_id) {
            Some(existing) => ("DELETE", path("/api/image-updates/policies/{id}", &[("id", &existing.id)]), None),
            None => (
                "PUT",
                "/api/image-updates/policies".to_string(),
                Some(json!({"kind": t.kind, "environmentId": img.environment_id, "target": t.id, "excluded": []})),
            ),
        };
        self.upd_call(method, p, body, String::new());
    }

    /// Update Now for an image's target, following the execution.
    fn upd_apply(&self, row: i32, target: i32) {
        let v = crate::imageupdates::view();
        let Some(img) = v.images.get(row.max(0) as usize) else { return };
        let Some(t) = img.targets.get(target.max(0) as usize) else { return };
        self.run_stack("/api/image-updates/apply".into(), &t.name, json!({"kind": t.kind, "environmentId": img.environment_id, "target": t.id}), "Update Now");
    }

    /// Saves the services a Stack's automatic updates leave out.
    fn upd_exclude(&self, i: i32, text: &str) {
        let v = crate::imageupdates::view();
        let Some(p) = v.policies.get(i.max(0) as usize) else { return };
        let excluded: Vec<&str> = text.split(',').map(str::trim).filter(|x| !x.is_empty()).collect();
        if excluded.join(", ") == p.excluded.join(", ") {
            return;
        }
        let body = json!({"kind": p.kind, "environmentId": p.environment_id, "target": p.target, "excluded": excluded});
        self.upd_call("PUT", "/api/image-updates/policies".into(), Some(body), format!("Excluded services saved for {}.", p.target_name));
    }

    /// Keeps the data after a rollback, or records that it is restored.
    fn upd_decide(&self, i: i32, decision: &str, note: &str) {
        let v = crate::imageupdates::view();
        let Some(d) = v.decisions.get(i.max(0) as usize) else { return };
        let done = if decision == "keep" {
            format!("Kept the data. Updates of {} resume.", d.name)
        } else {
            format!("Recorded. Restore the data from a snapshot taken before the update (Backups → Snapshots); updates of {} resume.", d.name)
        };
        self.upd_call("POST", path("/api/image-updates/decisions/{id}", &[("id", &d.id)]), Some(json!({"decision": decision, "note": note})), done);
    }

    /// Sends an Image Updates change, then reloads the page.
    fn upd_call(&self, method: &'static str, p: String, body: Option<serde_json::Value>, done: String) {
        let Some(client) = self.client() else { return };
        if let Some(ui) = self.state() {
            let s = ui.global::<AppState>();
            s.set_upd_busy(true);
            s.set_upd_message(SharedString::new());
        }
        self.rt.spawn(async move {
            let result = client.call(method, &p, &[], body).await;
            on_ui(move |app, ui| {
                let s = ui.global::<AppState>();
                s.set_upd_busy(false);
                match result {
                    Ok(_) => s.set_upd_message(done.into()),
                    Err(e) => app.summary(explain(&e)),
                }
                app.load();
            });
        });
    }

    /// The engine whose host shows (the Hosts page's choice, or the Server).
    fn host_env(&self) -> String {
        crate::hosts::view().env
    }

    /// Sends a Hosts request, then reads the page again; done shows under
    /// Update Packages, an error where the web shows it.
    /// Draws Environments from what is kept.
    fn redraw_envs(&self) {
        let Some(ui) = self.state() else { return };
        let s = ui.global::<AppState>();
        crate::environments::draw(
            &s,
            &crate::environments::view(),
            crate::operations::is_admin(&s),
            crate::operations::now(),
            wmi_desktop_platform::utc_offset_minutes() as i64,
        );
    }

    /// View Containers (the Server's page) or View Cluster.
    fn env_open(&self, i: i32) {
        let Some(e) = crate::environments::env(i) else { return };
        if e["kind"] == "kubernetes" {
            self.open_platform(crate::platforms::cluster(crate::platforms::Kind::Kubernetes, &e));
        } else if let Ok(env) = serde_json::from_value::<Environment>(e) {
            self.open_server(env);
        }
    }

    fn env_connect(&self) {
        let origin = self.client().map(|c| c.base_url().trim_end_matches('/').to_string()).unwrap_or_default();
        self.open_form(crate::environments::connect_form(&origin));
    }

    fn env_edit(&self, i: i32) {
        if let Some(e) = crate::environments::env(i) {
            self.open_form(crate::environments::edit_form(&e));
        }
    }

    fn env_secure(&self, i: i32) {
        if let Some(e) = crate::environments::env(i) {
            self.open_form(crate::environments::security_form(&e));
        }
    }

    fn env_details(&self, i: i32) {
        let Some(e) = crate::environments::env(i) else { return };
        let id = e["id"].as_str().unwrap_or_default().to_string();
        if let Some(d) = crate::environments::view().details.get(&id) {
            self.open_form(crate::environments::details_form(d));
        }
    }

    /// A quick link opens in the system browser (web addresses only).
    fn env_link(&self, i: i32, k: i32) {
        let Some(e) = crate::environments::env(i) else { return };
        let id = e["id"].as_str().unwrap_or_default().to_string();
        let url =
            crate::environments::view().details.get(&id).and_then(|d| d["links"].get(k.max(0) as usize).and_then(|l| l["url"].as_str()).map(str::to_string));
        if let Some(u) = url.filter(|u| u.starts_with("https://") || u.starts_with("http://")) {
            let _ = wmi_desktop_platform::open_url(&u);
        }
    }

    fn omni_connect(&self) {
        let o = crate::environments::view().omni.unwrap_or_default();
        self.open_form(crate::environments::omni_form(o["endpoint"].as_str().unwrap_or_default(), o["connected"].as_bool() == Some(true)));
    }

    fn omni_new(&self) {
        let o = crate::environments::view().omni.unwrap_or_default();
        let classes: Vec<String> = o["machineClasses"].as_array().into_iter().flatten().filter_map(|c| c.as_str()).map(str::to_string).collect();
        self.open_form(crate::environments::cluster_form(&classes));
    }

    /// Check Now on a Talos cluster being provisioned.
    fn omni_check(&self, i: i32) {
        let (Some(c), Some(client)) = (crate::environments::cluster(i), self.client()) else { return };
        let p = format!("/api/kubernetes/omni/clusters/{}/check", crate::search::encode(c["id"].as_str().unwrap_or_default()));
        let name = c["name"].as_str().unwrap_or_default().to_string();
        self.summary(format!("Checking {name}…"));
        self.rt.spawn(async move {
            let result = client.call("POST", &p, &[], None).await;
            on_ui(move |app, _| {
                match result {
                    Ok(_) => app.summary(format!("Checked {name}.")),
                    Err(e) => app.summary(format!("Not checked: {}", explain(&e))),
                }
                app.load();
            });
        });
    }

    /// Read Contexts in Connect an Environment: Core lists the kubeconfig's
    /// contexts, which fill the Context choice.
    pub(crate) fn env_contexts(&self) {
        let Some(client) = self.client() else { return };
        let kubeconfig = self.form.borrow().as_ref().and_then(|f| f.get("kubeconfig").map(|x| x.value.clone())).unwrap_or_default();
        if kubeconfig.trim().is_empty() {
            if let Some(f) = self.form.borrow_mut().as_mut() {
                f.error = "Paste the kubeconfig first.".into();
            }
            return self.form_paint(true);
        }
        if let Some(f) = self.form.borrow_mut().as_mut() {
            f.busy = true;
            f.error.clear();
        }
        self.form_paint(false);
        self.rt.spawn(async move {
            let result = client.call("POST", "/api/kubeconfig/contexts", &[], Some(json!({ "kubeconfig": kubeconfig }))).await;
            on_ui(move |app, _| {
                if let Some(f) = app.form.borrow_mut().as_mut() {
                    f.busy = false;
                    match result {
                        Ok(list) => crate::environments::contexts(f, &list),
                        Err(e) => f.error = explain(&e),
                    }
                }
                app.form_paint(true);
            });
        });
    }

    fn host_call(&self, method: &'static str, p: String, body: Option<serde_json::Value>, done: &'static str, then: fn(&App, serde_json::Value)) {
        let Some(client) = self.client() else { return };
        crate::hosts::change(|v| {
            v.busy = true;
            v.check_error.clear();
        });
        self.redraw_hosts();
        self.rt.spawn(async move {
            let result = client.call(method, &p, &[], body).await;
            on_ui(move |app, _| {
                crate::hosts::change(|v| {
                    v.busy = false;
                    match &result {
                        Ok(_) if !done.is_empty() => v.notice = done.into(),
                        Ok(_) => {}
                        Err(e) => v.check_error = explain(e),
                    }
                });
                if let Ok(answer) = result {
                    then(app, answer);
                }
                app.redraw_hosts();
                app.load();
            });
        });
    }

    /// Draws Hosts again from what is kept (a choice, or busy).
    fn redraw_hosts(&self) {
        let Some(ui) = self.state() else { return };
        let s = ui.global::<AppState>();
        let picker = s.get_section() == Section::Hosts;
        crate::hosts::draw(&s, &crate::hosts::view(), crate::operations::is_admin(&s), picker, wmi_desktop_platform::utc_offset_minutes() as i64);
    }

    fn host_env_pick(&self, i: i32) {
        let v = crate::hosts::view();
        if let Some(e) = v.envs.get(i.max(0) as usize) {
            let id = e.0.clone();
            crate::hosts::change(|v| v.env = id);
            self.load();
        }
    }

    fn host_enable(&self) {
        self.open_form(crate::hosts::enable_form(&self.host_env()));
    }

    fn host_disable(&self) {
        let p = format!("/api/environments/{}/host/settings", crate::search::encode(&self.host_env()));
        self.host_call("PUT", p, Some(serde_json::json!({ "enabled": false })), "", |_, _| {});
    }

    fn host_tab_pick(&self, i: i32) {
        crate::hosts::change(|v| v.tab = i.clamp(0, 2) as usize);
        self.redraw_hosts();
        if i > 0 {
            self.load();
        }
    }

    fn host_files(&self) {
        self.open_browser(&format!("/#server/{}/host", crate::search::encode(&self.host_env())));
    }

    fn host_check(&self) {
        let p = format!("/api/environments/{}/host/updates/check", crate::search::encode(&self.host_env()));
        self.host_call("POST", p, None, "", |_, _| {});
    }

    fn host_pkg_toggle(&self, i: i32) {
        let v = crate::hosts::view();
        let Some(name) = v.check.as_ref().and_then(|c| c.updates.get(i.max(0) as usize)).map(|u| u.name.clone()) else { return };
        crate::hosts::change(|v| {
            if let Some(at) = v.chosen.iter().position(|n| *n == name) {
                v.chosen.remove(at);
            } else {
                v.chosen.push(name);
            }
        });
        self.redraw_hosts();
    }

    fn host_review(&self, restart: i32, procedure: i32) {
        let v = crate::hosts::view();
        let reboot = crate::hosts::RESTARTS.get(restart.max(0) as usize).map(|r| r.0).unwrap_or("if-required");
        let procedure_id = if procedure > 0 { v.procedures.get(procedure as usize - 1).map(|p| p.id.clone()).unwrap_or_default() } else { String::new() };
        crate::hosts::change(|v| {
            v.reboot = restart.max(0) as usize;
            v.procedure = procedure.max(0) as usize;
        });
        let p = format!("/api/environments/{}/host/update-plans", crate::search::encode(&v.env));
        let body = serde_json::json!({ "packages": v.chosen, "reboot": reboot, "procedureId": procedure_id });
        self.host_call("POST", p, Some(body), "Plan ready to review.", |_, _| {});
    }

    fn host_run(&self, window: bool, reason: String) {
        let v = crate::hosts::view();
        let Some(plan) = v.plans.first() else { return };
        let p = path("/api/host-update-plans/{id}/run", &[("id", &plan.id)]);
        let body = serde_json::json!({ "digest": plan.digest, "when": if window { "window" } else { "now" }, "override": reason });
        if window {
            self.host_call("POST", p, Some(body), "Scheduled for the next window.", |_, _| {});
        } else {
            self.host_call("POST", p, Some(body), "Package update started.", |app, answer| {
                if let Some(id) = answer["id"].as_str() {
                    app.show_job_id(id.to_string());
                }
            });
        }
    }

    fn host_run_job(&self, i: i32) {
        let v = crate::hosts::view();
        if let Some((_, r)) = crate::hosts::runs(&v).get(i.max(0) as usize) {
            self.show_job_id(r.job_id.clone());
        }
    }

    fn host_run_cancel(&self, i: i32) {
        let v = crate::hosts::view();
        let Some(id) = crate::hosts::runs(&v).get(i.max(0) as usize).map(|(_, r)| r.id.clone()) else { return };
        self.host_call("POST", path("/api/host-update-runs/{id}/cancel", &[("id", &id)]), None, "Cancelled.", |_, _| {});
    }

    fn host_windows(&self) {
        if let Some(w) = crate::hosts::view().windows {
            self.open_form(crate::hosts::windows_form(&w));
        }
    }

    fn host_tp_link(&self, i: i32, recording: bool) {
        let v = crate::hosts::view();
        let Some(t) = v.teleport else { return };
        let url = if recording {
            t.sessions.get(i.max(0) as usize).map(|s| s.recording_url.clone())
        } else {
            t.nodes.get(i.max(0) as usize).map(|n| n.web_url.clone())
        };
        if let Some(u) = url.filter(|u| u.starts_with("https://") || u.starts_with("http://")) {
            let _ = wmi_desktop_platform::open_url(&u);
        }
    }

    /// An execution named by id, in the split pane.
    fn show_job_id(&self, id: String) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            if let Ok(job) = client.call_as::<Job>("GET", &path("/api/jobs/{id}", &[("id", &id)]), &[], None).await {
                on_ui(move |app, _| app.show_job(&job));
            }
        });
    }

    /// Opens a visit's place: a sidebar page, "server/<id>" or "stack/<id>".
    pub fn open_hash(self: &Rc<Self>, hash: &str) {
        if let Some(i) = crate::nav::ITEMS.iter().position(|it| it.page == hash) {
            return self.open_item(i);
        }
        let Some(client) = self.client() else { return };
        let (kind, id) = hash.split_once('/').unwrap_or(("", ""));
        let (kind, id) = (kind.to_string(), id.to_string());
        self.rt.spawn(async move {
            let envs: Vec<Environment> = client.call_as("GET", "/api/environments", &[], None).await.unwrap_or_default();
            if kind == "server" {
                if let Some(env) = envs.into_iter().find(|e| e.id == id) {
                    on_ui(move |app, _| app.open_server(env));
                }
                return;
            }
            let stacks: Vec<Stack> = client.call_as("GET", "/api/stacks", &[], None).await.unwrap_or_default();
            if let Some(stack) = stacks.into_iter().find(|s| s.id == id) {
                let server = envs.iter().find(|e| e.id == stack.environment_id).map(|e| e.name.clone()).unwrap_or_default();
                on_ui(move |app, _| app.open_stack(StackPage { stack, server }));
            }
        });
    }

    /// Open in Inventory or Show on Service Map.
    fn detail_button(&self, _panel: i32, i: i32) {
        let key = crate::search::encode(&self.asset_key());
        self.open_browser(&if i == 0 { format!("/#inventory/asset/{key}") } else { format!("/#inventory/map?focus={key}") });
    }

    fn infra_server(&self, n: i32, thresholds: bool) {
        let Some(id) = crate::infra::shown_server(n) else { return };
        let found = match &*self.data.borrow() {
            Data::Infra(infra) => infra.overview.servers.iter().find(|s| s.environment_id == id).cloned().map(|sv| {
                let env = infra.envs.iter().find(|e| e.id == id).cloned().unwrap_or_else(|| Environment {
                    id: id.clone(),
                    name: sv.name.clone(),
                    ..Default::default()
                });
                (sv, env)
            }),
            _ => None,
        };
        let Some((sv, env)) = found else { return };
        if thresholds {
            self.open_form(crate::infra::thresholds_form(&sv));
        } else {
            self.open_server(env);
        }
    }

    /// An Images, Networks or Volumes button: the toolbar's, the header's
    /// or a row's.
    fn engine_action(&self, id: &str, row: i32) {
        let sid = crate::docker::server_id(&crate::docker::servers());
        match id {
            "eng-refresh" => return self.load(),
            "eng-measure" => {
                crate::engine::measure(&sid);
                return self.load();
            }
            "eng-check" => return self.engine_check(sid),
            "eng-pull" => return self.open_form(crate::engine::pull_form(&sid, "")),
            _ => {}
        }
        let (im, net, vol) = match (&*self.data.borrow(), self.index(row)) {
            (Data::Fleet(fl), Some(i)) => {
                (fl.images.get(i).map(|x| x.1.clone()), fl.networks.get(i).map(|x| x.1.clone()), fl.volumes.get(i).map(|x| x.1.clone()))
            }
            _ => (None, None, None),
        };
        let admin = self.state().is_some_and(|ui| crate::operations::is_admin(&ui.global::<AppState>()));
        match (id, im, net, vol) {
            ("eng-pull-update", Some(im), _, _) => {
                let ups = crate::engine::updates(&sid);
                let tag = im.tags.iter().flatten().find(|t| ups.get(*t).is_some_and(|u| u.status == "available")).cloned().unwrap_or_default();
                self.open_form(crate::engine::pull_form(&sid, &tag));
            }
            ("eng-layers" | "eng-inspect", Some(im), _, _) => self.image_detail(sid, im, id == "eng-layers"),
            ("eng-net-details", _, Some(n), _) => {
                let acts = if admin && n.containers.as_ref().is_some_and(|c| !c.is_empty()) {
                    vec![action("eng-disconnect", "Disconnect a Container", false, false), action("copy", "Copy", false, false)]
                } else {
                    vec![action("copy", "Copy", false, false)]
                };
                let text = crate::engine::network_text(&n);
                let title = format!("Network {}", n.name);
                crate::engine::keep_network(&sid, &n);
                let _stop = self.open_pane(&title, "", acts);
                *self.pane.borrow_mut() = None;
                if let Some(ui) = self.state() {
                    ui.global::<AppState>().set_output_text(text.into());
                }
            }
            ("eng-connect", _, Some(n), _) => self.with_containers(sid.clone(), move |c| crate::engine::connect_form(&sid, &n, c)),
            ("eng-vol-details", _, _, Some(v)) => self.show_text(&format!("Volume {}", v.name), "", &crate::engine::volume_text(&v)),
            ("eng-attach", _, _, Some(v)) => self.with_containers(sid.clone(), move |c| crate::engine::attach_form(&sid, &v, c)),
            _ => {}
        }
    }

    /// Opens a form that needs the containers of a Server.
    fn with_containers<F: FnOnce(&serde_json::Value) -> crate::forms::Form + Send + 'static>(&self, sid: String, make: F) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let p = path("/api/environments/{id}/containers", &[("id", &sid)]);
            let list = client.call("GET", &p, &[], None).await;
            on_ui(move |app, _| match list {
                Ok(l) => app.open_form(make(&l)),
                Err(e) => app.summary(format!("Not done: {}", explain(&e))),
            });
        });
    }

    /// Check for Updates on the chosen Server: each tag's answer shows on
    /// its row, and the filter offers Updates Available.
    fn engine_check(&self, sid: String) {
        let Some(client) = self.client() else { return };
        self.summary("Checking for updates…");
        self.rt.spawn(async move {
            let p = path("/api/environments/{id}/images/updates", &[("id", &sid)]);
            let result = client.call("POST", &p, &[], None).await;
            on_ui(move |app, _| match result {
                Ok(v) => {
                    crate::engine::set_updates(&sid, &v);
                    app.render();
                    app.summary("Checked for updates.");
                }
                Err(e) => app.summary(explain(&e)),
            });
        });
    }

    /// An image's layers or its inspection, in the split pane.
    fn image_detail(&self, sid: String, im: LocalImage, layers: bool) {
        let Some(client) = self.client() else { return };
        let name = im.tags.as_ref().and_then(|t| t.first().cloned()).unwrap_or_else(|| im.id.trim_start_matches("sha256:").chars().take(12).collect());
        let title = format!("{name} · {}", if layers { "Layers" } else { "Inspection" });
        self.show_text(&title, "", "Loading…");
        let p = path("/api/environments/{id}/images/{image}/{what}", &[("id", &sid), ("image", &im.id), ("what", if layers { "history" } else { "inspect" })]);
        self.rt.spawn(async move {
            let result = client.call("GET", &p, &[], None).await;
            on_ui(move |app, ui| {
                if ui.global::<AppState>().get_output_title().as_str() != title {
                    return;
                }
                let text = match result {
                    Ok(v) if layers => crate::engine::layers_text(&v),
                    Ok(v) => serde_json::to_string_pretty(&v).unwrap_or_default(),
                    Err(e) => explain(&e),
                };
                app.show_text(&title, "", &text);
            });
        });
    }

    /// A Containers row's action, or the toolbar's refresh.
    fn container_action(&self, id: &str, row: i32) {
        if id == "ctr-refresh" {
            return self.load();
        }
        let item = match (&*self.data.borrow(), self.index(row)) {
            (Data::Containers(l), Some(i)) => l.get(i).cloned(),
            _ => None,
        };
        let Some((e, c)) = item else { return };
        match id {
            "ctr-kill" => self.open_form(crate::docker::kill_form(&e, &c)),
            "ctr-duplicate" => self.open_form(crate::docker::duplicate_form(&e, &c)),
            "ctr-exec" => self.open_form(crate::docker::exec_form(&e, &c)),
            // The web's editor (ports, mounts, build sources) and its move
            // plan with a data copy: the web view's.
            "ctr-edit" | "ctr-move" => self.open_browser("/#Containers"),
            verb => self.open_form(crate::docker::lifecycle_form(&e, &c, verb.trim_start_matches("ctr-"))),
        }
    }

    /// A button in a section under the cards (Servers: SSH Servers,
    /// Onboarding Keys).
    fn section_action(&self, section: &str, id: &str, row: i32) {
        let fleet = crate::servers::fleet();
        let i = usize::try_from(row).ok();
        match (section, id) {
            ("Onboarding Keys", "key-revoke") => {
                if let Some(k) = i.and_then(|i| fleet.keys.as_ref().and_then(|l| l.get(i))) {
                    self.open_form(crate::servers::revoke_form("key", &k.id, &k.name));
                }
            }
            ("SSH Servers", "ssh-add") => self.ssh_form(None),
            ("SSH Servers", "edit") => {
                if let Some(x) = i.and_then(|i| fleet.ssh.as_ref().and_then(|l| l.get(i))) {
                    self.ssh_form(Some(x.clone()));
                }
            }
            // Each opens its Files page: the web view's.
            ("SSH Servers", "open") => {
                if let Some(x) = i.and_then(|i| fleet.ssh.as_ref().and_then(|l| l.get(i))) {
                    self.open_browser(&format!("/#ssh/{}", crate::operations::catalog::urlencode(&x.id)));
                }
            }
            _ => self.open_browser("/#Servers"),
        }
    }

    fn list_action(&self, id: &str, row: i32) {
        if self.ops_action(id, row) {
            return;
        }
        if id.starts_with("ctr-") {
            return self.container_action(id, row);
        }
        if id.starts_with("eng-") {
            return self.engine_action(id, row);
        }
        match id {
            "srv-key" => return self.open_form(crate::forms::infra::onboarding_key_form()),
            "srv-refresh" => return self.load(),
            "srv-approve" | "srv-wake" | "srv-revoke" | "srv-ssh" => {
                let agent = self.index(row).and_then(|i| crate::servers::fleet().agents.get(i).cloned());
                let Some(a) = agent else { return };
                match id {
                    "srv-approve" => self.open_form(crate::servers::approve_form(&a)),
                    "srv-revoke" => self.open_form(crate::servers::revoke_form("server", &a.id, &a.name)),
                    // SSH certificate setup shows how to trust the CA on the
                    // host: the web view's.
                    "srv-ssh" => self.open_browser("/#Servers"),
                    _ => self.server_wake(a),
                }
                return;
            }
            "img-pull" => return self.with_servers(crate::forms::infra::pull_form),
            "net-add" => return self.with_servers(crate::forms::infra::network_form),
            "vol-add" => return self.with_servers(crate::forms::infra::volume_form),
            "infra-review" => return self.side_activated(row),
            "inventory-map" => return self.choose_section(Section::Servicemap),
            "srv-edit" => {
                let env = match (&*self.data.borrow(), self.index(row)) {
                    (Data::Servers(list), Some(i)) => list.get(i).cloned(),
                    _ => None,
                };
                if let Some(e) = env {
                    self.open_form(crate::forms::infra::server_form(&e.id, &e.name));
                }
                return;
            }
            _ => {}
        }
        if id == "server-refresh" || id == "overview-refresh" {
            return self.load();
        }
        if id == "server-terminal" || id == "server-host-terminal" {
            let env = self.server.borrow().clone();
            if let Some(e) = env {
                let body = json!({"target": "server", "environmentId": e.id, "cols": term::COLS, "rows": term::ROWS});
                self.open_terminal(body, format!("{} (host)", e.name));
            }
            return;
        }
        if id == "platform-logs" {
            self.platform_logs(row);
            return;
        }
        if id == "inventory-browser" {
            self.open_browser(&self.web_page());
            return;
        }
        match id {
            "env-connect" => return self.env_connect(),
            "term-new" => return self.term_new(),
            "term-settings" => return self.term_settings(),
            "term-ssh" => return self.term_ssh(),
            _ => {}
        }
        if id == "updates-check" {
            self.run_stack("/api/image-updates/check".into(), "every Docker environment", json!({"apply": true}), "Check Now");
            return;
        }
        if id == "images-check" {
            self.run_stack("/api/image-updates/check".into(), "every server", json!({}), "Check Now");
            return;
        }
        if id == "images-update" {
            let targets = self.checked_targets();
            for (kind, env, target, name) in &targets {
                let body = json!({"kind": kind, "environmentId": env, "target": target});
                self.run_stack("/api/image-updates/apply".into(), name, body, "Update");
            }
            self.checked.borrow_mut().clear();
            self.images_tab(1);
            self.render();
            return;
        }
        if id == "stack-review" {
            // The web's Review and Deploy is its Compose editor's review.
            let page = self.stack.borrow().clone();
            if let Some(p) = page {
                self.open_browser(&format!("/#stack/{}/configuration", crate::search::encode(&p.stack.id)));
            }
            return;
        }
        match id {
            "open" => return self.activated(row),
            "browser" | "add-server" => return self.open_browser(&self.web_page()),
            "row-button" => return self.alert_button(row),
            _ => {}
        }
        let i = self.index(row);
        enum Do {
            Inspect(Environment, ContainerItem),
            Post(String, Option<serde_json::Value>, String),
            Delete(String, String),
            Logs(Environment, ContainerItem),
            Open(serde_json::Value, String),
            Attach(TerminalSession),
            Stack(String, String, serde_json::Value, String),
            Text(String, String),
            History(String),
        }
        let todo = {
            let data = self.data.borrow();
            match (&*data, id, i) {
                (Data::Servers(l), "terminal", Some(i)) => l.get(i).map(|e| {
                    Do::Open(json!({"target": "server", "environmentId": e.id, "cols": term::COLS, "rows": term::ROWS}), format!("{} (host)", e.name))
                }),
                (Data::Containers(l), "logs", Some(i)) => l.get(i).map(|(e, c)| Do::Logs(e.clone(), c.clone())),
                (Data::Containers(l), "inspect", Some(i)) => l.get(i).map(|(e, c)| Do::Inspect(e.clone(), c.clone())),
                (Data::Containers(l), "terminal", Some(i)) => l.get(i).map(|(e, c)| {
                    Do::Open(
                        json!({"target": "container", "environmentId": e.id, "container": c.id, "cols": term::COLS, "rows": term::ROWS}),
                        format!("{} › {}", e.name, c.name()),
                    )
                }),
                (Data::Containers(l), verb @ ("start" | "stop" | "restart"), Some(i)) => l.get(i).map(|(e, c)| {
                    let done = match verb {
                        "start" => "Started",
                        "stop" => "Stopped",
                        _ => "Restarted",
                    };
                    Do::Post(
                        path("/api/environments/{id}/containers/{container}/{action}", &[("id", &e.id), ("container", &c.id), ("action", verb)]),
                        None,
                        format!("{done} {}.", c.name()),
                    )
                }),
                (Data::Jobs(l), "cancel", Some(i)) => {
                    l.get(i).map(|j| Do::Post(path("/api/jobs/{id}/cancel", &[("id", &j.id)]), None, "Cancellation requested.".into()))
                }
                (Data::Alerts(l), "resolve", Some(i)) => {
                    l.get(i).map(|a| Do::Post(path("/api/alerts/{id}/resolve", &[("id", &a.id.to_string())]), None, "Alert resolved.".into()))
                }
                (Data::Inbox(l), "read", Some(i)) => {
                    l.get(i).map(|n| Do::Post(path("/api/notifications/{id}/read", &[("id", &n.id.to_string())]), None, "Marked read.".into()))
                }
                (Data::Inbox(_), "read-all", _) => Some(Do::Post("/api/notifications/read".into(), None, "All marked read.".into())),
                (Data::Terminals(l), "attach", Some(i)) => l.get(i).map(|t| Do::Attach(t.clone())),
                (Data::Terminals(l), "close", Some(i)) => l.get(i).map(|t| Do::Delete(path("/api/terminals/{id}", &[("id", &t.id)]), "Session closed.".into())),
                (Data::Stacks(l), verb @ ("deploy" | "redeploy" | "pull" | "stop"), Some(i)) => l.get(i).map(|(s, _, _)| {
                    let (action, body, label) = match verb {
                        "deploy" => ("deploy", json!({}), "Deploy"),
                        "redeploy" => ("deploy", json!({"pull": true}), "Pull and Redeploy"),
                        "pull" => ("pull", json!({}), "Pull Images"),
                        _ => ("stop", json!({}), "Stop"),
                    };
                    Do::Stack(path("/api/stacks/{id}/{action}", &[("id", &s.id), ("action", action)]), s.name.clone(), body, label.to_string())
                }),
                (Data::Stacks(l), "compose", Some(i)) => l.get(i).map(|(s, _, _)| Do::Text(s.name.clone(), s.definition.clone())),
                (Data::Stacks(l), "history", Some(i)) => l.get(i).map(|(s, _, _)| Do::History(s.name.clone())),
                _ => None,
            }
        };
        match todo {
            Some(Do::Post(p, body, done)) => self.post(p, body, &done),
            Some(Do::Delete(p, done)) => self.request("DELETE", p, None, &done),
            Some(Do::Logs(e, c)) => self.show_logs(&e, &c),
            Some(Do::Inspect(e, c)) => self.inspect(&e, &c),
            Some(Do::Open(body, title)) => self.open_terminal(body, title),
            Some(Do::Attach(t)) => self.attach_terminal(t),
            Some(Do::Stack(p, name, body, label)) => self.run_stack(p, &name, body, &label),
            Some(Do::Text(name, definition)) => self.show_text(&format!("Compose File · {name}"), "Read-only; edit it in the browser.", &definition),
            Some(Do::History(name)) => {
                self.choose_section(Section::Executions);
                if let Some(ui) = self.state() {
                    ui.global::<AppState>().set_list_filter(name.into());
                }
            }
            None => {}
        }
    }

    /// Queues a stack action and follows its execution in the split pane
    /// (mockup 05).
    pub(crate) fn run_stack(&self, p: String, name: &str, body: serde_json::Value, label: &str) {
        self.send_stack(p, name.to_string(), body, label.to_string(), None);
    }

    /// [`App::run_stack`], with a step-up proof when the person has just
    /// confirmed it's them.
    pub(crate) fn send_stack(&self, p: String, name: String, body: serde_json::Value, label: String, proof: Option<String>) {
        let Some(client) = self.client() else { return };
        self.summary("Working…");
        self.rt.spawn(async move {
            let headers: Vec<(&str, &str)> = proof.as_deref().map(|p| vec![("X-WMI-Step-Up", p)]).unwrap_or_default();
            let result = client.call_with_headers("POST", &p, &[], Some(body.clone()), &headers).await;
            let result: wemanageit::Result<Job> = result.and_then(|v| serde_json::from_value(v).map_err(Error::from));
            let asked = proof.is_some();
            on_ui(move |app, _| match result {
                Ok(job) => {
                    app.summary(format!("{label}: {name} queued."));
                    app.show_job(&job);
                    app.load();
                }
                Err(e) if e.needs_step_up() && !asked => {
                    app.summary("Waiting for you to confirm it's you…");
                    app.ask_step_up(&e, Retry::Stack { path: p, name, body, label });
                }
                Err(e) => app.summary(explain(&e)),
            });
        });
    }

    /// Shows fixed text in the split pane.
    pub(crate) fn show_text(&self, title: &str, subtitle: &str, text: &str) {
        let _stop = self.open_pane(title, subtitle, vec![action("copy", "Copy", false, false)]);
        *self.pane.borrow_mut() = None;
        if let Some(ui) = self.state() {
            ui.global::<AppState>().set_output_text(if text.is_empty() { "Empty.".into() } else { text.into() });
        }
    }

    pub(crate) fn post(&self, p: String, body: Option<serde_json::Value>, done: &str) {
        self.request("POST", p, body, done);
    }

    /// Runs an action, says how it went, and reloads the list.
    pub(crate) fn request(&self, method: &'static str, p: String, body: Option<serde_json::Value>, done: &str) {
        self.send_request(method, p, body, done.to_string(), None);
    }

    /// [`App::request`], with a step-up proof when the person has just
    /// confirmed it's them. A step-up 403 opens Confirm It's You.
    pub(crate) fn send_request(&self, method: &'static str, p: String, body: Option<serde_json::Value>, done: String, proof: Option<String>) {
        let Some(client) = self.client() else { return };
        self.summary("Working…");
        self.rt.spawn(async move {
            let headers: Vec<(&str, &str)> = proof.as_deref().map(|p| vec![("X-WMI-Step-Up", p)]).unwrap_or_default();
            // MERGE <read path>: the full record from Core with only the
            // change applied (record.rs), so nothing the app does not show is lost.
            let result = match crate::record::merge_read(method) {
                Some((read, fields)) => crate::record::write(&client, read, &fields, &p, body.as_ref().unwrap_or(&serde_json::Value::Null), &headers).await,
                None => client.call_with_headers(method, &p, &[], body.clone(), &headers).await,
            };
            let asked = proof.is_some();
            on_ui(move |app, _| {
                match result {
                    Ok(_) => app.summary(done),
                    Err(e) if e.needs_step_up() && !asked => {
                        app.summary("Waiting for you to confirm it's you…");
                        app.ask_step_up(&e, Retry::Request { method, path: p, body, done });
                        return;
                    }
                    Err(e) => app.summary(explain(&e)),
                }
                app.load();
                app.refresh_counts();
            });
        });
    }

    /// Shows WeManageIt's web app at `page` (a path under the server):
    /// inside the window when it can (webpage.rs), else in the browser.
    pub fn open_browser(&self, page: &str) {
        if let Some(app) = crate::APP.with(|a| a.borrow().clone()) {
            app.open_web(page);
        }
    }

    /// Opens WeManageIt's web app at `page` in the system browser.
    pub fn open_external(&self, page: &str) {
        if let Some(c) = self.conn.borrow().as_ref() {
            let _ = wmi_desktop_platform::open_url(&format!("{}{page}", c.address));
        }
    }

    /// The open-alert and unread counts in the sidebar, and an OS
    /// notification for each inbox item that arrived since the last look.
    /// The server already applies the person's inbox settings (minimum level
    /// and alert types), so whatever reaches the inbox is worth showing.
    pub fn refresh_counts(&self) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let alerts: wemanageit::Result<Vec<Alert>> = client.call_as("GET", "/api/alerts", &[("state", "open"), ("limit", "1000")], None).await;
            let inbox: wemanageit::Result<Inbox> = client.call_as("GET", "/api/notifications", &[("unread", "true"), ("limit", "20")], None).await;
            let incidents = crate::operations::open_incidents(&client).await;
            on_ui(move |app, ui| {
                let s = ui.global::<AppState>();
                if let Ok(a) = alerts {
                    s.set_open_alerts(a.len() as i32);
                }
                if let Some(n) = incidents {
                    s.set_incidents_count(n);
                }
                if let Ok(i) = inbox {
                    s.set_unread_count(i.unread as i32);
                    let items = i.items.unwrap_or_default();
                    app.show_preview(&items);
                    app.notify_new(items);
                }
            });
        });
    }

    /// Raises OS notifications for unread inbox items not seen before. The
    /// first look after connecting only remembers what is there.
    fn notify_new(&self, items: Vec<InboxItem>) {
        let mut seen = self.seen.borrow_mut();
        let first = seen.is_none();
        let seen = seen.get_or_insert_with(Default::default);
        let fresh = new_items(seen, items);
        if first || fresh.is_empty() {
            return;
        }
        let Some(address) = self.conn.borrow().as_ref().map(|c| c.address.clone()) else { return };
        let open = move || {
            let _ = wmi_desktop_platform::open_url(&address);
        };
        for n in fresh.iter().take(3) {
            let body = if n.environment.is_empty() { n.message.clone() } else { format!("{} · {}", n.environment, n.message) };
            wmi_desktop_platform::notify::show(&n.title, &body, Some(Box::new(open.clone())));
        }
        if fresh.len() > 3 {
            let more = fresh.len() - 3;
            wmi_desktop_platform::notify::show(&format!("{more} More Notifications"), "Open WeManageIt to see the rest of your inbox.", Some(Box::new(open)));
        }
    }

    /// A live-update key changed: refresh the counts, and the list when it
    /// shows that kind of thing (at most once a second).
    pub fn on_live(&self, key: &str) {
        if matches!(key, "api:/alerts" | "api:/notifications" | "api:/incidents") {
            self.refresh_counts();
        }
        if key == "api:/approvals" {
            self.poll_approvals();
        }
        let Some(ui) = self.state() else { return };
        let section = ui.global::<AppState>().get_section();
        let server_page = matches!(section, Section::Server | Section::Stack) && matches!(key, "api:/stacks" | "api:/jobs");
        if (live_key(section) != key && !server_page) || self.reload.running() {
            return;
        }
        self.reload.start(slint::TimerMode::SingleShot, Duration::from_secs(1), || on_ui(|app, _| app.load()));
    }

    // The split pane --------------------------------------------------------

    fn open_pane(&self, title: &str, subtitle: &str, actions: Vec<ActionItem>) -> watch::Receiver<bool> {
        self.stop_pane();
        let (tx, rx) = watch::channel(false);
        *self.pane_stop.borrow_mut() = Some(tx);
        if let Some(ui) = self.state() {
            let s = ui.global::<AppState>();
            s.set_output_title(title.into());
            s.set_output_subtitle(subtitle.into());
            s.set_output_text("Loading…".into());
            s.set_output_actions(ModelRc::new(VecModel::from(actions)));
            s.set_output_filterable(false);
            s.set_output_filter(SharedString::new());
            s.set_output_visible(true);
        }
        rx
    }

    fn stop_pane(&self) {
        if let Some(tx) = self.pane_stop.borrow_mut().take() {
            let _ = tx.send(true);
        }
    }

    pub fn close_pane(&self) {
        self.stop_pane();
        *self.pane.borrow_mut() = None;
        if let Some(ui) = self.state() {
            let s = ui.global::<AppState>();
            s.set_output_visible(false);
            s.set_output_text(SharedString::new());
        }
    }

    /// An execution's output, following it while it runs.
    pub(crate) fn show_job(&self, job: &Job) {
        let Some(client) = self.client() else { return };
        let Some(router) = self.conn.borrow().as_ref().map(|c| c.router.clone()) else { return };
        let label = if job.label.is_empty() { rows::title_case(&job.kind) } else { job.label.clone() };
        let mut stop = self.open_pane(&label, &format!("{} · {}", job.kind, rows::job_state(&job.state).0), job_actions(job.is_active()));
        *self.pane.borrow_mut() = Some(Pane::Job { id: job.id.clone(), active: job.is_active(), output: String::new() });
        let id = job.id.clone();
        self.rt.spawn(async move {
            let mut changed = router.subscribe(&format!("job:{id}"));
            loop {
                let result: wemanageit::Result<Job> = client.call_as("GET", &path("/api/jobs/{id}", &[("id", &id)]), &[], None).await;
                let active = result.as_ref().map(|j| j.is_active()).unwrap_or(false);
                let shown = id.clone();
                on_ui(move |app, ui| app.job_loaded(ui, &shown, result));
                if !active {
                    return;
                }
                tokio::select! {
                    _ = stop.changed() => return,
                    _ = changed.changed() => {}
                    _ = tokio::time::sleep(Duration::from_secs(2)) => {}
                }
            }
        });
    }

    fn job_loaded(&self, ui: &AppWindow, id: &str, result: wemanageit::Result<Job>) {
        let mut pane = self.pane.borrow_mut();
        let Some(Pane::Job { id: shown, active, output }) = pane.as_mut() else { return };
        if shown.as_str() != id {
            return;
        }
        let s = ui.global::<AppState>();
        match result {
            Ok(job) => {
                s.set_output_subtitle(
                    format!("{} · {} · started by {}", job.kind, rows::job_state(&job.state).0, if job.actor.is_empty() { "—" } else { &job.actor }).into(),
                );
                if job.is_active() != *active {
                    *active = job.is_active();
                    s.set_output_actions(ModelRc::new(VecModel::from(job_actions(*active))));
                }
                if *output != job.output {
                    *output = job.output.clone();
                    s.set_output_text(if job.output.is_empty() { "No output yet.".into() } else { job.output.into() });
                }
            }
            Err(e) => s.set_output_text(explain(&e).into()),
        }
    }

    /// A container's Docker inspection, read-only in the split pane. The
    /// server masks environment values.
    fn inspect(&self, env: &Environment, c: &ContainerItem) {
        let Some(client) = self.client() else { return };
        let p = path("/api/environments/{id}/containers/{container}/inspect", &[("id", &env.id), ("container", &c.id)]);
        let title = format!("Inspect · {}", c.name());
        self.show_text(&title, "Environment values are masked.", "Loading…");
        self.rt.spawn(async move {
            let result = client.call("GET", &p, &[], None).await;
            on_ui(move |app, ui| {
                let s = ui.global::<AppState>();
                if s.get_output_title().as_str() != title {
                    return;
                }
                let text = match result {
                    Ok(v) => serde_json::to_string_pretty(&v).unwrap_or_default(),
                    Err(e) => explain(&e),
                };
                app.show_text(&title, "Environment values are masked.", &text);
            });
        });
    }

    /// An alert's row button (mockup 07): its container or server in the
    /// app, or WeManageIt in the browser when it has no server.
    fn alert_button(&self, row: i32) {
        let Some(i) = self.index(row) else { return };
        let alert = match &*self.data.borrow() {
            Data::Alerts(l) => l.get(i).cloned(),
            _ => None,
        };
        let Some(alert) = alert else { return };
        if alert.environment_id.is_empty() {
            return self.open_browser("");
        }
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let envs: wemanageit::Result<Vec<Environment>> = client.call_as("GET", "/api/environments", &[], None).await;
            on_ui(move |app, ui| {
                let env = envs.ok().and_then(|l| l.into_iter().find(|e| e.id == alert.environment_id));
                let Some(env) = env else {
                    app.summary("That server is no longer there.");
                    return;
                };
                app.open_server(env);
                if alert.resource_kind == "container" && !alert.resource_name.is_empty() {
                    ui.global::<AppState>().set_list_filter(alert.resource_name.as_str().into());
                }
            });
        });
    }

    /// A container's last 500 log lines, refreshed every few seconds.
    fn show_logs(&self, env: &Environment, c: &ContainerItem) {
        let p = path("/api/environments/{id}/containers/{container}/logs", &[("id", &env.id), ("container", &c.id)]);
        self.follow_logs(&format!("Logs · {}", c.name()), &format!("{} · last 500 lines, following", env.name), p, &[], c.id.clone());
    }

    /// Follows logs at `p` in the split pane; `key` names what they belong to.
    fn follow_logs(&self, title: &str, subtitle: &str, p: String, query: &[(&str, &str)], key: String) {
        let Some(client) = self.client() else { return };
        let mut stop = self.open_pane(title, subtitle, log_actions(false));
        *self.pane.borrow_mut() = Some(Pane::Logs { container: key.clone() });
        self.paused.set(false);
        self.log_raw.borrow_mut().clear();
        if let Some(ui) = self.state() {
            ui.global::<AppState>().set_output_filterable(true);
        }
        let mut query: Vec<(String, String)> = query.iter().map(|(k, v)| (k.to_string(), v.to_string())).collect();
        query.push(("tail".into(), "500".into()));
        let container = key;
        self.rt.spawn(async move {
            let query: Vec<(&str, &str)> = query.iter().map(|(k, v)| (k.as_str(), v.as_str())).collect();
            let mut last = String::new();
            loop {
                let result: wemanageit::Result<Logs> = client.call_as("GET", &p, &query, None).await;
                let failed = result.is_err();
                let text = match result {
                    Ok(l) if l.logs.is_empty() => "No log lines.".to_string(),
                    Ok(l) => l.logs,
                    Err(e) => explain(&e),
                };
                if text != last {
                    last = text.clone();
                    let container = container.clone();
                    on_ui(move |app, _| {
                        if matches!(app.pane.borrow().as_ref(), Some(Pane::Logs { container: c, .. }) if *c == container) {
                            *app.log_raw.borrow_mut() = text;
                            if !app.paused.get() {
                                app.refilter();
                            }
                        }
                    });
                }
                if failed {
                    return;
                }
                tokio::select! {
                    _ = stop.changed() => return,
                    _ = tokio::time::sleep(Duration::from_secs(3)) => {}
                }
            }
        });
    }

    fn output_action(&self, id: &str) {
        let Some(ui) = self.state() else { return };
        match id {
            "eng-disconnect" => {
                if let Some((sid, n)) = crate::engine::kept_network() {
                    self.open_form(crate::engine::disconnect_form(&sid, &n));
                }
            }
            "copy" => {
                let text = ui.global::<AppState>().get_output_text().to_string();
                if let Ok(mut clip) = arboard::Clipboard::new() {
                    let _ = clip.set_text(text);
                }
            }
            "pause" => {
                let paused = !self.paused.get();
                self.paused.set(paused);
                ui.global::<AppState>().set_output_actions(ModelRc::new(VecModel::from(log_actions(paused))));
                if !paused {
                    self.refilter();
                }
            }
            "cancel" => {
                let job = match self.pane.borrow().as_ref() {
                    Some(Pane::Job { id, .. }) => Some(id.clone()),
                    _ => None,
                };
                if let Some(id) = job {
                    self.post(path("/api/jobs/{id}/cancel", &[("id", &id)]), None, "Cancellation requested.");
                }
            }
            _ => {}
        }
    }

    // Terminals --------------------------------------------------------------

    fn open_terminal(&self, body: serde_json::Value, title: String) {
        let Some(client) = self.client() else { return };
        self.summary("Opening a terminal…");
        self.rt.spawn(async move {
            let result: wemanageit::Result<TerminalSession> = client.call_as("POST", "/api/terminals", &[], Some(body)).await;
            on_ui(move |app, _| match result {
                Ok(mut session) => {
                    if session.name.is_empty() {
                        session.name = title;
                    }
                    app.attach_terminal(session);
                }
                Err(e) => app.summary(explain(&e)),
            });
        });
    }

    /// Shows the open terminals: the tabs, and the chosen one's screen.
    pub(crate) fn show_terminals(&self) {
        let Some(ui) = self.state() else { return };
        let s = ui.global::<AppState>();
        let terms = self.terms.borrow();
        let current = self.term_current.get().min(terms.len().saturating_sub(1));
        self.term_current.set(current);
        let tabs: Vec<SharedString> = terms.iter().map(|t| SharedString::from(t.title.as_str())).collect();
        s.set_term_tabs(ModelRc::new(VecModel::from(tabs)));
        s.set_term_current(current as i32);
        if let Some(t) = terms.get(current) {
            s.set_term_rows(t.rows());
            s.set_term_title(t.title.as_str().into());
            s.set_term_status(t.status.as_str().into());
            s.set_term_viewers(term::viewers_text(t.viewers).into());
            s.set_term_closed(t.status.starts_with("Disconnected") || t.status.starts_with("Could not connect"));
            s.set_term_ended(false);
            s.set_term_sub(SharedString::new());
            if let Data::Terminals(list) = &*self.data.borrow() {
                if let Some(x) = list.iter().find(|x| x.id == t.id) {
                    s.set_term_title(if x.name.is_empty() { t.title.as_str() } else { x.name.as_str() }.into());
                    s.set_term_sub(crate::terminals::sub(x).into());
                    s.set_term_ended(x.state == "exited");
                }
                s.set_term_items(ModelRc::new(VecModel::from(crate::terminals::items(list, &t.id))));
            }
        }
        s.set_term_hint(crate::terminals::hint().into());
        s.set_term_open(!terms.is_empty());
    }

    /// Sets a session's status, and shows it when its tab is the chosen one.
    fn term_status(&self, id: &str, status: String) {
        let mut terms = self.terms.borrow_mut();
        let Some(i) = terms.iter().position(|t| t.id == id) else { return };
        terms[i].status = status.clone();
        if i == self.term_current.get() {
            if let Some(ui) = self.state() {
                ui.global::<AppState>().set_term_status(status.into());
            }
        }
    }

    pub(crate) fn term_key(&self, text: &str, ctrl: bool) {
        if let Some(t) = self.terms.borrow().get(self.term_current.get()) {
            t.key(text, ctrl);
        }
    }

    pub(crate) fn term_tab(&self, index: i32) {
        if let Ok(i) = usize::try_from(index) {
            self.term_current.set(i);
            self.show_terminals();
        }
    }

    /// A tab's ×: detaches it (the session keeps running on the server).
    pub(crate) fn term_tab_close(&self, index: i32) {
        let Ok(i) = usize::try_from(index) else { return };
        let gone = {
            let mut terms = self.terms.borrow_mut();
            if i >= terms.len() {
                return;
            }
            terms.remove(i)
        };
        gone.detach();
        let current = self.term_current.get();
        let left = self.terms.borrow().len();
        if current > 0 && (i < current || current >= left) {
            self.term_current.set(current - 1);
        }
        self.after_terminal_gone();
    }

    /// New Terminal: the web's dialog, with what it chooses from read first.
    pub(crate) fn term_new(&self) {
        let Some(client) = self.client() else { return };
        self.summary("Loading servers and containers…");
        self.rt.spawn(async move {
            let settings = client.call_as::<crate::terminals::Settings>("GET", "/api/terminals/settings", &[], None).await.ok();
            let data = crate::terminals::new_context(&client).await;
            on_ui(move |app, _| {
                crate::terminals::keep_settings(settings);
                match data {
                    Ok(d) => {
                        app.summary("");
                        app.open_form(crate::terminals::new_form(d));
                    }
                    Err(e) => app.summary(explain(&e)),
                }
            });
        });
    }

    /// Terminal Settings, read fresh.
    fn term_settings(&self) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let answer = client.call_as::<crate::terminals::Settings>("GET", "/api/terminals/settings", &[], None).await;
            on_ui(move |app, _| match answer {
                Ok(s) => {
                    crate::terminals::keep_settings(Some(s.clone()));
                    app.open_form(crate::terminals::settings_form(&s));
                }
                Err(e) => app.summary(explain(&e)),
            });
        });
    }

    /// SSH Logins: the rules, and the groups and users a rule can name.
    pub(crate) fn term_ssh(&self) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let (rules, groups, users) = tokio::join!(
                client.call("GET", "/api/ssh-logins", &[], None),
                client.call("GET", "/api/iam/groups", &[], None),
                client.call("GET", "/api/users", &[], None),
            );
            on_ui(move |app, _| match rules {
                Ok(r) => {
                    let people = serde_json::json!({"groups": groups.unwrap_or_default(), "users": users.unwrap_or_default()});
                    app.open_form(crate::terminals::logins_form(r, people));
                }
                Err(e) => app.summary(explain(&e)),
            });
        });
    }

    /// Opens the terminal New Terminal asks for, then shows it; an error
    /// stays in the dialog.
    pub(crate) fn open_terminal_form(&self, body: serde_json::Value) {
        let Some(client) = self.client() else { return };
        if let Some(f) = self.form.borrow_mut().as_mut() {
            f.busy = true;
        }
        self.form_paint(true);
        self.rt.spawn(async move {
            let result: wemanageit::Result<TerminalSession> = client.call_as("POST", "/api/terminals", &[], Some(body)).await;
            on_ui(move |app, _| match result {
                Ok(session) => {
                    app.close_form();
                    app.attach_terminal(session);
                }
                Err(e) => {
                    if let Some(f) = app.form.borrow_mut().as_mut() {
                        f.busy = false;
                        f.error = explain(&e);
                    }
                    app.form_paint(true);
                }
            });
        });
    }

    /// A session in the Terminals list: its terminal shows.
    fn term_pick(&self, i: i32) {
        let t = match &*self.data.borrow() {
            Data::Terminals(l) => l.get(i.max(0) as usize).cloned(),
            _ => None,
        };
        if let Some(t) = t {
            self.attach_terminal(t);
        }
    }

    /// Reconnect: attaches the chosen session again.
    fn term_reconnect(&self) {
        let id = self.terms.borrow().get(self.term_current.get()).map(|t| t.id.clone());
        let t = match &*self.data.borrow() {
            Data::Terminals(l) => l.iter().find(|x| Some(&x.id) == id.as_ref()).cloned(),
            _ => None,
        };
        let Some(t) = t else { return };
        let i = self.term_current.get() as i32;
        self.term_tab_close(i);
        self.attach_terminal(t);
    }

    /// Detaches every terminal, on sign-out or switching servers.
    pub(crate) fn detach_all_terminals(&self) {
        for t in self.terms.borrow_mut().drain(..) {
            t.detach();
        }
        self.term_current.set(0);
        if let Some(ui) = self.state() {
            ui.global::<AppState>().set_term_open(false);
        }
    }

    fn attach_terminal(&self, session: TerminalSession) {
        let Some(client) = self.client() else { return };
        let existing = self.terms.borrow().iter().position(|t| t.id == session.id);
        if let Some(i) = existing {
            self.term_current.set(i);
            self.choose_section(Section::Terminals);
            self.show_terminals();
            return;
        }
        let title = term::tab_title(&session.environment, &session.container, &session.name, &session.shell);
        let t = term::Session::new(&session.id, title, session.attached);
        {
            let mut terms = self.terms.borrow_mut();
            terms.push(t);
            self.term_current.set(terms.len() - 1);
        }
        self.choose_section(Section::Terminals);
        self.show_terminals();
        let id = session.id.clone();
        self.rt.spawn(async move {
            match transport::attach(&client, &id).await {
                Ok(mut attached) => {
                    let input = attached.input.clone();
                    let shown = id.clone();
                    on_ui(move |app, _| {
                        let found = app.terms.borrow_mut().iter_mut().find(|t| t.id == shown).map(|t| t.connected(input)).is_some();
                        if found {
                            app.term_status(&shown, "Connected".into());
                        }
                    });
                    while let Some(out) = attached.output.recv().await {
                        let shown = id.clone();
                        let end = !matches!(out, Output::Bytes(_));
                        on_ui(move |app, _| app.terminal_output(&shown, out));
                        if end {
                            break;
                        }
                    }
                }
                Err(e) => {
                    let text = explain(&e);
                    on_ui(move |app, _| app.term_status(&id, format!("Could not connect: {text}")));
                }
            }
        });
    }

    fn terminal_output(&self, id: &str, out: Output) {
        let status = match out {
            Output::Bytes(b) => {
                if let Some(t) = self.terms.borrow_mut().iter_mut().find(|t| t.id == id) {
                    t.feed(&b);
                }
                return;
            }
            Output::Exit(code) => format!("The session ended (exit code {code})."),
            Output::Detached => "Disconnected. The session may still be running; reattach it from Terminals.".into(),
        };
        self.term_status(id, status);
    }

    fn after_terminal_gone(&self) {
        if self.terms.borrow().is_empty() {
            if let Some(ui) = self.state() {
                ui.global::<AppState>().set_term_open(false);
            }
            self.choose_section(Section::Terminals);
        } else {
            self.show_terminals();
        }
    }

    /// Detach: the chosen tab closes and its session keeps running.
    fn detach_terminal(&self) {
        self.term_tab_close(self.term_current.get() as i32);
    }

    /// Close Session: ends the chosen tab's session on the server.
    fn close_terminal(&self) {
        let ended = self.state().map(|ui| ui.global::<AppState>().get_term_ended()).unwrap_or(false);
        if ended {
            // Removing an ended session deletes its output: the browser's.
            return self.open_browser("/#Terminals");
        }
        let id = self.terms.borrow().get(self.term_current.get()).map(|t| t.id.clone());
        self.detach_terminal();
        if let Some(id) = id {
            self.request("DELETE", path("/api/terminals/{id}", &[("id", &id)]), None, "Session closed.");
        }
    }
}

/// The items not in `seen`, which now remembers them all. `seen` is cut
/// back to the current unread items so it does not grow forever.
fn new_items(seen: &mut std::collections::HashSet<i64>, items: Vec<InboxItem>) -> Vec<InboxItem> {
    let fresh: Vec<InboxItem> = items.iter().filter(|n| !seen.contains(&n.id)).cloned().collect();
    *seen = items.iter().map(|n| n.id).collect();
    fresh
}

/// Each view's ⋮ menu (mockups 03 and 04) and per-row buttons (mockup 07).
/// The menu's ids are list actions.
pub fn set_row_extras(s: &AppState, section: Section, tab: i32) {
    let menu: &[(&str, &str)] = match (section, tab) {
        (Section::Servers | Section::Hosts, _) => &[("open", "Open"), ("terminal", "Open Terminal"), ("browser", "Open in Browser")],
        (Section::Containers, _) | (Section::Server, 1) => &[
            ("logs", "Logs"),
            ("terminal", "Open Terminal (exec)"),
            ("inspect", "Inspect"),
            ("restart", "Restart"),
            ("stop", "Stop"),
            ("browser", "Open in Browser"),
        ],
        (Section::Stacks, _) => &[("open", "Open"), ("redeploy", "Pull and Redeploy"), ("pull", "Pull Images"), ("stop", "Stop"), ("compose", "Compose File")],
        _ => &[],
    };
    let items: Vec<TableMenuItem> = menu.iter().map(|(id, label)| TableMenuItem { id: (*id).into(), label: (*label).into() }).collect();
    s.set_list_menu(ModelRc::new(VecModel::from(items)));
    let buttons = section == Section::Alerts;
    s.set_list_button_width(if buttons { 170.0 } else { 0.0 });
}

/// The logs pane's buttons.
fn log_actions(paused: bool) -> Vec<ActionItem> {
    vec![action("pause", if paused { "Resume" } else { "Pause" }, false, false), action("copy", "Copy", false, false)]
}

fn job_actions(active: bool) -> Vec<ActionItem> {
    let mut actions = vec![action("copy", "Copy Output", false, false)];
    if active {
        actions.push(action("cancel", "Cancel", false, false));
    }
    actions
}

/// Fetches what a section lists. The note is added to the summary (servers
/// that could not be reached, a page limit).
/// The containers on `envs` (Kubernetes has none), with a note when some
/// servers could not be reached or lists were cut short.
async fn containers_on(client: &Client, envs: &[Environment]) -> (Data, Option<String>) {
    let pages = futures_util::future::join_all(envs.iter().filter(|e| e.kind != "kubernetes").map(|e| {
        let p = path("/api/environments/{id}/containers/page", &[("id", &e.id)]);
        async move {
            let page: wemanageit::Result<ContainerPage> = client.call_as("GET", &p, &[("limit", "200"), ("sort", "name")], None).await;
            (e.clone(), page)
        }
    }))
    .await;
    let mut out = Vec::new();
    let mut failed = 0;
    let mut capped = false;
    for (env, page) in pages {
        match page {
            Ok(page) => {
                capped |= page.total > page.items.len() as i64;
                out.extend(page.items.into_iter().map(|c| (env.clone(), c)));
            }
            Err(_) => failed += 1,
        }
    }
    let mut notes = Vec::new();
    if failed > 0 {
        notes.push(format!("{failed} server(s) could not be reached"));
    }
    if capped {
        notes.push("the first 200 per server".to_string());
    }
    (Data::Containers(out), if notes.is_empty() { None } else { Some(notes.join(" · ")) })
}

/// Every stack with its state and server name, sorted by name.
async fn stacks(client: &Client) -> wemanageit::Result<Vec<(Stack, Option<StackStatus>, String)>> {
    let stacks: Vec<Stack> = client.call_as("GET", "/api/stacks", &[], None).await?;
    // States and server names make the list readable; it still shows
    // without them.
    let states: Vec<StackStatus> = client.call_as("GET", "/api/stacks/status", &[], None).await.unwrap_or_default();
    let envs: Vec<Environment> = client.call_as("GET", "/api/environments", &[], None).await.unwrap_or_default();
    let mut rows: Vec<(Stack, Option<StackStatus>, String)> = stacks
        .into_iter()
        .map(|s| {
            let status = states.iter().find(|x| x.id == s.id).cloned();
            let server = envs.iter().find(|e| e.id == s.environment_id).map(|e| e.name.clone()).unwrap_or_default();
            (s, status, server)
        })
        .collect();
    rows.sort_by_key(|r| r.0.name.to_lowercase());
    Ok(rows)
}

async fn jobs(client: &Client) -> wemanageit::Result<(Vec<Job>, Option<String>)> {
    let page: JobPage = client.call_as("GET", "/api/jobs", &[], None).await?;
    let more = page.next_cursor != 0;
    Ok((page.items, more.then(|| "the newest 50".to_string())))
}

/// The Infrastructure Overview: the overview itself, then counts the cards
/// need. Only the overview is required; the rest show as unknown without.
async fn infra(client: &Client) -> wemanageit::Result<(Data, Option<String>)> {
    let overview: InfraOverview = client.call_as("GET", "/api/infrastructure/overview", &[], None).await?;
    let envs: Vec<Environment> = client.call_as("GET", "/api/environments", &[], None).await.unwrap_or_default();
    let stacks = stacks(client).await.unwrap_or_default();
    let note = (!overview.unavailable.is_empty()).then(|| format!("could not read {}", overview.unavailable.join(", ")));
    let infra = Infra { overview, envs, stacks };
    Ok((Data::Infra(Box::new(infra)), note))
}

/// Images, Networks or Volumes from every server that has a Docker engine,
/// with a note when some could not be read. Images also reads the image
/// updates and the stacks they redeploy.
async fn fleet(client: &Client, section: Section, only: Option<&Environment>) -> wemanageit::Result<(Data, Option<String>)> {
    let envs: Vec<Environment> = match only {
        Some(e) => vec![e.clone()],
        None => client.call_as("GET", "/api/environments", &[], None).await?,
    };
    let what = match section {
        Section::Networks => "networks",
        Section::Volumes => "volumes",
        _ => "images",
    };
    let lists = futures_util::future::join_all(envs.iter().enumerate().filter(|(_, e)| e.kind != "kubernetes").map(|(i, e)| {
        let p = path("/api/environments/{id}/{what}", &[("id", &e.id), ("what", what)]);
        let sized = what == "volumes" && crate::engine::measured(&e.id);
        async move {
            let q: &[(&str, &str)] = if sized { &[("sizes", "true")] } else { &[] };
            (i, client.call_as::<serde_json::Value>("GET", &p, q, None).await)
        }
    }))
    .await;
    let mut fl = Fleet::default();
    let mut failed = 0;
    for (i, list) in lists {
        let Ok(serde_json::Value::Array(items)) = list else {
            failed += 1;
            continue;
        };
        for item in items {
            match section {
                Section::Networks => fl.networks.extend(serde_json::from_value(item).ok().map(|n| (i, n))),
                Section::Volumes => fl.volumes.extend(serde_json::from_value(item).ok().map(|v| (i, v))),
                _ => fl.images.extend(serde_json::from_value(item).ok().map(|im| (i, im))),
            }
        }
    }
    if section == Section::Images {
        // Updates are for administrators; others see the images alone.
        if let Ok(u) = client.call_as::<ImageUpdates>("GET", "/api/image-updates", &[], None).await {
            fl.updates = u.images;
            fl.last_check = u.settings.last_run;
        }
        fl.stacks = stacks(client).await.unwrap_or_default();
    }
    fl.envs = envs;
    let note = (failed > 0).then(|| format!("{failed} server(s) could not be reached"));
    Ok((Data::Fleet(Box::new(fl)), note))
}

/// The hint under each Images tab.
fn images_hint(tab: i32) -> &'static str {
    match tab {
        1 => "Space ticks an update · Enter opens its stack · updating pulls the new image and redeploys, with live output",
        _ => "Enter opens the server's Images tab · removing and pruning images is the browser's",
    }
}

/// The overview as the web's: the metric strip, then Needs Attention as one
/// list across the page.
pub(crate) fn infra_look(s: &AppState) {
    s.set_list_cards(true);
    s.set_list_flat(true);
    s.set_list_card_per_row(1);
    s.set_list_side_off(true);
    s.set_list_filter_off(true);
    s.set_list_main_title("Needs Attention".into());
    s.set_list_columns(rows::attention_card_columns());
    s.set_empty_title("No infrastructure warnings".into());
    s.set_empty_text("No firing alerts, threshold breaches, offline agents, waiting image updates or failed deployments on the Servers you can see.".into());
}

/// The web's Image Updates summary: images with updates and the last check.
pub(crate) fn update_stats(list: &[ImageUpdate]) -> ModelRc<Stat> {
    let waiting: Vec<&ImageUpdate> = list.iter().filter(|u| u.state == "available").collect();
    let old: usize = waiting.iter().map(|u| u.outdated.len()).sum();
    let last = list.iter().map(|u| u.checked_at.as_str()).max().unwrap_or_default();
    let stat = |label: &str, value: String, detail: String| Stat { label: label.into(), value: value.into(), detail: detail.into(), tone: 0 };
    ModelRc::new(VecModel::from(vec![
        stat("Images with updates", waiting.len().to_string(), format!("{old} container(s) run an older image")),
        stat(
            "Last check",
            if last.is_empty() { "Never".into() } else { rows::short_time(last).split(' ').next().unwrap_or_default().to_string() },
            rows::short_time(last).split(' ').nth(1).unwrap_or_default().to_string(),
        ),
    ]))
}

/// Images and Image Updates are one desktop page; Image Updates reads as
/// the web's own page (its title and description, no Images tabs).
pub(crate) fn images_heading(s: &AppState, tab: i32) {
    if tab == 1 {
        s.set_list_title("Image Updates".into());
        s.set_list_description(
            "Know when the images you run change in their registries, and update containers and Stacks automatically where you choose.".into(),
        );
        s.set_list_tabs(ModelRc::default());
    } else {
        s.set_list_title("Images".into());
        s.set_list_description("What each engine has pulled or built, what uses it, and what is out of date.".into());
        s.set_list_tabs(ModelRc::default());
    }
}

/// Takes away the second table only the Infrastructure Overview has.
pub(crate) fn clear_side(s: &AppState) {
    crate::operations::clear(s);
    s.set_list_main_title(SharedString::new());
    s.set_list_side_title(SharedString::new());
    s.set_list_side_columns(ModelRc::default());
    s.set_list_side_rows(ModelRc::default());
    s.set_list_side_button_width(0.0);
    s.set_list_side_width(0.0);
}

/// A platform's clusters.
async fn clusters(client: &Client, kind: Kind) -> wemanageit::Result<(Data, Option<String>)> {
    let spec = platforms::list(kind);
    let answer: serde_json::Value = client.call_as("GET", spec.path, &[], None).await?;
    let mut list = platforms::items(answer, spec.items);
    if kind == Kind::Kubernetes {
        list.retain(|v| platforms::text(platforms::at(v, "kind")) == "kubernetes");
    }
    Ok((Data::Platform(list), None))
}

/// The rows of a cluster's tab.
async fn cluster_tab(client: &Client, page: &Cluster, tab: i32) -> wemanageit::Result<(Data, Option<String>)> {
    let Some(spec) = platforms::tabs(page.kind).get(tab.max(0) as usize) else { return Ok((Data::None, None)) };
    let answer: serde_json::Value = client.call_as("GET", &path(spec.path, &[("id", &page.id)]), &[], None).await?;
    Ok((Data::Platform(platforms::items(answer, spec.items)), None))
}

/// The most hardware assets the Hardware page reads in detail.
const HARDWARE_CAP: usize = 200;

/// The Inventory page (every asset) or the Hardware page (assets of the
/// hardware kinds, each read in detail for its manufacturer and warranty).
async fn assets(client: &Client, hardware: bool) -> wemanageit::Result<(Data, Option<String>)> {
    let kinds: AssetKinds = client.call_as("GET", "/api/inventory/kinds", &[], None).await.unwrap_or_default();
    let label = |k: &str| kinds.kinds.iter().find(|x| x.kind == k).map(|x| x.label.clone()).filter(|l| !l.is_empty()).unwrap_or_else(|| rows::title_case(k));
    let today = rows::today();
    if !hardware {
        let page: AssetPage = client.call_as("GET", "/api/inventory/assets", &[("limit", "500")], None).await?;
        let note = (page.total > page.items.len() as i64).then(|| format!("the first {} of {}", page.items.len(), page.total));
        let items = page
            .items
            .into_iter()
            .map(|a| {
                let l = label(&a.kind);
                (AssetDetail { summary: a, ..Default::default() }, l)
            })
            .collect();
        return Ok((Data::Assets(Box::new(Assets { items, hardware, today })), note));
    }
    let mut summaries = Vec::new();
    for k in kinds.kinds.iter().filter(|k| k.hardware) {
        let page: AssetPage = client.call_as("GET", "/api/inventory/assets", &[("kind", k.kind.as_str()), ("limit", "500")], None).await?;
        summaries.extend(page.items);
    }
    summaries.sort_by_key(|a| a.name.to_lowercase());
    let note = (summaries.len() > HARDWARE_CAP).then(|| format!("the first {HARDWARE_CAP} of {}", summaries.len()));
    summaries.truncate(HARDWARE_CAP);
    let details = futures_util::future::join_all(summaries.iter().map(|a| {
        let p = path("/api/inventory/assets/{id}", &[("id", &a.id)]);
        async move { client.call_as::<AssetDetail>("GET", &p, &[], None).await }
    }))
    .await;
    let items = summaries
        .into_iter()
        .zip(details)
        .map(|(sm, d)| {
            let l = label(&sm.kind);
            (d.unwrap_or(AssetDetail { summary: sm, ..Default::default() }), l)
        })
        .collect();
    Ok((Data::Assets(Box::new(Assets { items, hardware, today })), note))
}

async fn fetch(
    client: &Client,
    section: Section,
    server: Option<Environment>,
    stack: Option<StackPage>,
    tab: i32,
) -> wemanageit::Result<(Data, Option<String>)> {
    Ok(match section {
        Section::Stack => {
            let Some(p) = stack else { return Ok((Data::None, None)) };
            crate::detail::keep_stack(crate::detail::fetch_stack(client, &p.stack, &p.server).await);
            (Data::Detail, None)
        }
        Section::Server => {
            let Some(env) = server else { return Ok((Data::None, None)) };
            let id = crate::detail::server_tabs(&env).get(tab.max(0) as usize).map(|t| t.0).unwrap_or("overview");
            let view = crate::detail::fetch_server(client, &env, id == "overview", crate::operations::now()).await;
            let data = match id {
                "containers" => Data::Containers(view.containers.clone().unwrap_or_default().into_iter().map(|c| (env.clone(), c)).collect()),
                "networks" => fleet(client, Section::Networks, Some(&env)).await?.0,
                "volumes" => fleet(client, Section::Volumes, Some(&env)).await?.0,
                "images" => fleet(client, Section::Images, Some(&env)).await?.0,
                "host" => {
                    crate::hosts::keep(crate::hosts::fetch(client, vec![(env.id.clone(), env.name.clone())], env.id.clone()).await);
                    Data::Detail
                }
                _ => Data::Detail,
            };
            crate::detail::keep_server(view);
            (data, None)
        }
        Section::Infra => infra(client).await?,
        Section::Images | Section::Networks | Section::Volumes => fleet(client, section, None).await?,
        Section::Servers => (Data::Servers(crate::servers::fetch(client).await?), None),
        Section::Templates => crate::templates::fetch(client).await?,
        Section::Servicemap => crate::servicemap::fetch(client).await?,
        Section::Monitoring if tab == 1 => (Data::Stacks(stacks(client).await?), None),
        Section::Monitoring => {
            let mut list: Vec<Monitor> = client.call_as("GET", "/api/uptime/monitors", &[("recent", "1")], None).await?;
            list.sort_by_key(|m| (rows::check_state(&m.state.status).2, m.name.to_lowercase()));
            (Data::Checks(list), None)
        }
        Section::Environments => {
            crate::environments::keep(crate::environments::fetch(client).await);
            (Data::Detail, None)
        }
        Section::Hosts => {
            let envs: Vec<Environment> = client.call_as("GET", "/api/environments", &[], None).await?;
            let list: Vec<(String, String)> = envs.into_iter().filter(|e| e.kind != "kubernetes").map(|e| (e.id, e.name)).collect();
            let env = crate::hosts::chosen_env(&list);
            crate::hosts::keep(crate::hosts::fetch(client, list, env).await);
            (Data::Detail, None)
        }
        Section::Inventory => {
            let v = crate::inventory::view();
            crate::inventory::keep(crate::inventory::fetch(client, v.tab, v.f).await);
            (Data::Detail, None)
        }
        Section::Hardware => assets(client, true).await?,
        Section::Containers => {
            let envs: Vec<Environment> = client.call_as("GET", "/api/environments", &[], None).await?;
            crate::docker::set_servers(&envs);
            containers_on(client, &envs).await
        }
        Section::Executions => {
            let (list, note) = jobs(client).await?;
            (Data::Jobs(list), note)
        }
        Section::Overview => {
            crate::overview::keep(crate::overview::fetch(client).await);
            (Data::Detail, None)
        }
        Section::ImageUpdates => {
            crate::imageupdates::keep(client.call_as("GET", "/api/image-updates", &[], None).await?);
            (Data::Detail, None)
        }
        Section::Alerts => (Data::Alerts(client.call_as("GET", "/api/alerts", &[("limit", "500")], None).await?), None),
        Section::Notifications => {
            let inbox: Inbox = client.call_as("GET", "/api/notifications", &[("limit", "200")], None).await?;
            (Data::Inbox(inbox.items.unwrap_or_default()), None)
        }
        Section::Stacks => (Data::Stacks(stacks(client).await?), None),
        Section::Terminals => {
            if let Ok(s) = client.call_as::<crate::terminals::Settings>("GET", "/api/terminals/settings", &[], None).await {
                on_ui(move |_, _| crate::terminals::keep_settings(Some(s)));
            }
            (Data::Terminals(client.call_as("GET", "/api/terminals", &[], None).await?), None)
        }
        _ => (Data::None, None),
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn follows_the_right_live_key() {
        assert_eq!(live_key(Section::Overview), "api:/alerts");
        assert_eq!(live_key(Section::Containers), "api:/environments");
        assert!(LIVE_KEYS.contains(&live_key(Section::Stacks)));
    }
}

#[cfg(test)]
mod notify_tests {
    use super::*;

    #[test]
    fn notifies_only_new_items() {
        let item = |id| InboxItem { id, title: format!("Alert {id}"), ..Default::default() };
        let mut seen = std::collections::HashSet::new();
        assert_eq!(new_items(&mut seen, vec![item(1), item(2)]).len(), 2);
        let fresh = new_items(&mut seen, vec![item(3), item(1), item(2)]);
        assert_eq!(fresh.iter().map(|n| n.id).collect::<Vec<_>>(), [3]);
        // Read items drop out of the set.
        new_items(&mut seen, vec![item(3)]);
        assert_eq!(seen.len(), 1);
    }
}
