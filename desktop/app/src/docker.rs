//! Containers as the web's: one Server at a time (the toolbar's select),
//! the state filter with its counts, a refresh button, rows with the name
//! and image, the state with Docker's status under it, when it was created
//! and its published ports, then each row's actions (Stop or Start,
//! Restart, Logs and More) and the footer's count.
//!
//! Creating and editing a container (the web's editor of ports, mounts and
//! build sources), moving one to another Server (a plan with a data copy)
//! and plugin panels open in the web view; removing is a permanent delete,
//! left to the browser.

use std::sync::Mutex;

use serde_json::json;
use slint::{ModelRc, SharedString, VecModel};
use wmi_desktop_core::models::{ContainerItem, Environment};

use crate::forms::{Field, Form, Kind};
use crate::rows::{cell, columns, row};
use crate::{AppState, Picker, RowButtons, TableMenuItem, TableRow};

/// What the toolbar chose: the Server (environment id) and the state.
#[derive(Default, Clone)]
pub struct Choice {
    pub server: String,
    pub state: String,
    /// The sorted column (Container, State, Created) and whether it runs
    /// backwards; by name at first, as the web.
    pub sort: usize,
    pub desc: bool,
}

static CHOICE: Mutex<Option<Choice>> = Mutex::new(None);
/// The Servers that can list containers (not Kubernetes), from the last fetch.
static SERVERS: Mutex<Vec<Environment>> = Mutex::new(Vec::new());

pub fn choice() -> Choice {
    CHOICE.lock().ok().and_then(|c| c.clone()).unwrap_or_default()
}

pub fn set_servers(envs: &[Environment]) {
    if let Ok(mut s) = SERVERS.lock() {
        *s = envs.iter().filter(|e| e.kind != "kubernetes").cloned().collect();
    }
}

pub fn servers() -> Vec<Environment> {
    SERVERS.lock().map(|s| s.clone()).unwrap_or_default()
}

/// The chosen Server's id: the one chosen while it still exists, else the
/// first.
pub fn server_id(servers: &[Environment]) -> String {
    let c = choice();
    if servers.iter().any(|e| e.id == c.server) {
        c.server
    } else {
        servers.first().map(|e| e.id.clone()).unwrap_or_default()
    }
}

/// The states the filter offers, as the web's: running always, the others
/// when some container is in them (or chosen).
pub const STATES: [&str; 6] = ["running", "exited", "paused", "created", "restarting", "dead"];

fn title(s: &str) -> String {
    let mut c = s.chars();
    c.next().map(|f| f.to_uppercase().collect::<String>() + c.as_str()).unwrap_or_default()
}

/// The state filter's options with their counts, and their values.
fn state_options(counts: &std::collections::BTreeMap<String, usize>, chosen: &str) -> (Vec<String>, Vec<String>) {
    let all: usize = counts.values().sum();
    let mut labels = vec![format!("All states ({all})")];
    let mut values = vec!["all".to_string()];
    for s in STATES.iter().filter(|s| counts.get(**s).copied().unwrap_or(0) > 0 || **s == chosen || **s == "running") {
        labels.push(format!("{} ({})", title(s), counts.get(*s).copied().unwrap_or(0)));
        values.push(s.to_string());
    }
    (labels, values)
}

/// A toolbar choice: the Server (by index into the servers) or the state.
pub fn choose(id: &str, index: i32) {
    let mut c = choice();
    let i = usize::try_from(index).unwrap_or(0);
    match id {
        "server" => {
            if let Some(e) = servers().get(i) {
                c.server = e.id.clone();
            }
        }
        _ => {
            let list = servers();
            let sid = server_id(&list);
            let counts = COUNTS.lock().ok().and_then(|m| m.get(&sid).cloned()).unwrap_or_default();
            let (_, values) = state_options(&counts, &c.state);
            c.state = values.get(i).cloned().unwrap_or_else(|| "all".into());
        }
    }
    if let Ok(mut x) = CHOICE.lock() {
        *x = Some(c);
    }
}

/// A heading clicked: sort by it, or turn the order round.
pub fn sort_clicked(column: i32) {
    let mut c = choice();
    let shift = i32::from(CHECKS.load(std::sync::atomic::Ordering::Relaxed));
    let col = usize::try_from(column - shift).unwrap_or(0);
    if c.sort == col {
        c.desc = !c.desc;
    } else {
        c.sort = col;
        c.desc = false;
    }
    if let Ok(mut x) = CHOICE.lock() {
        *x = Some(c);
    }
}

// Containers ticked for bulk removal (ids), and whether the table has the
// check column (an administrator's), which shifts the sortable headings.
static PICKED: Mutex<std::collections::BTreeSet<String>> = Mutex::new(std::collections::BTreeSet::new());
static CHECKS: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);

fn picked() -> std::collections::BTreeSet<String> {
    PICKED.lock().map(|p| p.clone()).unwrap_or_default()
}

/// Ticks or clears one container.
pub fn toggle(id: &str) {
    if let Ok(mut p) = PICKED.lock() {
        if !p.remove(id) {
            p.insert(id.to_string());
        }
    }
}

/// The select-all box: ticks every removable container shown, or clears
/// them when all are ticked.
pub fn toggle_all(ids: &[String]) {
    if let Ok(mut p) = PICKED.lock() {
        if !ids.is_empty() && ids.iter().all(|i| p.contains(i)) {
            p.clear();
        } else {
            p.extend(ids.iter().cloned());
        }
    }
}

/// Whether a container can be picked for bulk removal: not one something
/// manages.
pub fn removable(c: &ContainerItem) -> bool {
    c.managed_by.is_none()
}

static COUNTS: Mutex<std::collections::BTreeMap<String, std::collections::BTreeMap<String, usize>>> = Mutex::new(std::collections::BTreeMap::new());

pub fn columns_web() -> ModelRc<crate::TableColumn> {
    // The web writes these headings in capitals.
    columns(&[("CONTAINER", 300.0), ("STATE", 220.0), ("CREATED", 140.0), ("PORTS", 170.0)])
}

/// The headings with the administrator's check column first; head is its
/// select-all box ("@check", "@check-on" or "@check-off").
fn columns_checked(head: &str) -> ModelRc<crate::TableColumn> {
    columns(&[(head, 44.0), ("CONTAINER", 300.0), ("STATE", 220.0), ("CREATED", 140.0), ("PORTS", 170.0)])
}

fn day(created: i64) -> String {
    if created <= 0 {
        "—".into()
    } else {
        crate::imageupdates::local(&crate::infra::iso(created), crate::datetime::offset_minutes() as i64).0
    }
}

fn ports(c: &ContainerItem) -> String {
    let list: Vec<String> = c.ports.iter().filter(|p| p.public_port > 0).map(|p| format!("{} → {}", p.public_port, p.private_port)).collect();
    if list.is_empty() {
        "—".into()
    } else {
        list.join(", ")
    }
}

/// A container's row as the web's.
pub fn container_row(c: &ContainerItem) -> TableRow {
    let tone = match c.state.as_str() {
        "running" => 1,
        "exited" => 0,
        _ => 2,
    };
    row(
        &c.id,
        vec![
            crate::rows::stacked(c.name(), c.image.as_str(), "Image", 45),
            crate::rows::stacked(c.state.as_str(), c.status.as_str(), "Status", 60 + tone),
            cell(day(c.created), "", 0),
            cell(ports(c), "", 44),
        ],
    )
}

fn item(id: &str, label: &str) -> TableMenuItem {
    TableMenuItem { id: id.into(), label: label.into() }
}

/// The row's routine actions: Stop and Restart while it runs, else Start
/// (Unpause when paused); Logs.
pub fn row_actions(c: &ContainerItem, operator: bool) -> RowButtons {
    let mut items = vec![];
    if operator {
        match c.state.as_str() {
            "running" => {
                items.push(item("ctr-stop", "@stop"));
                items.push(item("ctr-restart", "@restart"));
            }
            "paused" => items.push(item("ctr-unpause", "@unpause")),
            _ => items.push(item("ctr-start", "@start")),
        }
    }
    items.push(item("logs", "@logs"));
    RowButtons { items: ModelRc::new(VecModel::from(items)) }
}

/// The row's More menu, as the web's (Remove is the browser's).
pub fn row_menu(c: &ContainerItem, operator: bool, admin: bool, servers: usize) -> RowButtons {
    let running = c.state == "running";
    let mut items = vec![];
    if operator && running {
        items.push(item("ctr-pause", "Pause"));
        items.push(item("ctr-kill", "Kill or Send a Signal"));
    }
    // Terminals and moves only where the edition runs them (WeSecureIt
    // keeps Containers without either).
    if admin && running && crate::nav::serves_module("terminals") {
        items.push(item("terminal", "Open Terminal"));
    }
    if admin && running {
        items.push(item("ctr-exec", "Run a Command"));
    }
    if admin {
        items.push(item("inspect", "Inspect"));
    }
    if admin && c.stack().is_empty() && servers > 1 && crate::nav::serves_module("moves") {
        items.push(item("ctr-move", "Move to Another Server"));
    }
    if admin {
        items.push(item("ctr-edit", "Edit / Redeploy"));
        items.push(item("ctr-duplicate", "Duplicate"));
    }
    // A Compose project that is not a Stack yet: Take Over adopts it.
    if admin && !unmanaged_project(c).is_empty() {
        items.push(item("ctr-takeover", "Take Over Project"));
    }
    RowButtons { items: ModelRc::new(VecModel::from(items)) }
}

/// The Compose project of a container that is not a Stack yet: one Core
/// marks as an unmanaged Compose project, or one another tool's labels mark.
pub fn unmanaged_project(c: &ContainerItem) -> String {
    match (&c.managed_by, &c.origin) {
        (Some(m), _) if m.kind == "compose" => m.name.clone(),
        (None, Some(o)) => o.project.clone(),
        _ => String::new(),
    }
}

/// Take Over: saves the container's running Compose project as a Stack in
/// place, as the web's dialog does. Nothing is recreated until it is
/// deployed.
pub fn take_over_form(e: &Environment, c: &ContainerItem) -> Form {
    let project = unmanaged_project(c);
    let path = format!(
        "/api/environments/{}/compose-projects/{}/take-over",
        crate::operations::catalog::urlencode(&e.id),
        crate::operations::catalog::urlencode(&project)
    );
    let mut f = Form::new("ctr-takeover", &format!("Take Over {project}?"), "POST", path, vec![]);
    let mut intro = format!(
        "Saves {project} as a Stack where it runs, with its Compose files, env files and directory. No file is moved or rewritten and no container is recreated until you deploy it. The Server must allow the project's directory with WMI_STACK_DIRS before the Stack runs Compose there."
    );
    if let Some(o) = &c.origin {
        intro = format!("{} {intro}", o.warning);
    }
    f.intro = intro;
    f.submit = "Take Over".into();
    f.base = json!({});
    f.done = format!("{project} is now a Stack. Find it under Compose Stacks.");
    f.answer = Some(|v| crate::stacks::dialogs::taken_over(v).map(|m| format!("{m} Find it under Compose Stacks.")));
    f.saved = Some(|app| app.stk_scripts_after_take_over());
    f
}

/// Draws the Containers page from every Server's containers: returns the
/// shown rows as indexes into `list` with their table rows.
pub fn render(s: &AppState, list: &[(Environment, ContainerItem)], filter: &str, role: &str) -> (Vec<usize>, Vec<TableRow>) {
    let servers = servers();
    let sid = server_id(&servers);
    let c = choice();
    let mut counts = std::collections::BTreeMap::<String, usize>::new();
    for (_, x) in list.iter().filter(|(e, _)| e.id == sid) {
        *counts.entry(x.state.clone()).or_default() += 1;
    }
    let all: usize = counts.values().sum();
    if let Ok(mut m) = COUNTS.lock() {
        m.insert(sid.clone(), counts.clone());
    }
    let state = if c.state.is_empty() { "all".to_string() } else { c.state.clone() };
    let (labels, values) = state_options(&counts, &state);
    let operator = role != "viewer";
    let admin = role == "admin";
    let mut visible = vec![];
    let mut table = vec![];
    let mut acts = vec![];
    let mut menus = vec![];
    let mut order: Vec<usize> = (0..list.len())
        .filter(|i| {
            let (e, x) = &list[*i];
            let hay = format!("{} {} {}", x.name(), x.image, x.id).to_lowercase();
            e.id == sid && (state == "all" || x.state == state) && (filter.is_empty() || hay.contains(filter))
        })
        .collect();
    order.sort_by(|a, b| {
        let (x, y) = (&list[*a].1, &list[*b].1);
        let o = match c.sort {
            1 => x.state.cmp(&y.state).then_with(|| x.name().cmp(&y.name())),
            2 => x.created.cmp(&y.created),
            _ => x.name().to_lowercase().cmp(&y.name().to_lowercase()),
        };
        if c.desc {
            o.reverse()
        } else {
            o
        }
    });
    // An administrator ticks standalone containers for bulk removal, as the
    // web's; the count counts only those shown.
    let ticked = picked();
    let mut shown = 0;
    let mut removable_shown = 0;
    for i in order {
        let x = &list[i].1;
        visible.push(i);
        let mut r = container_row(x);
        if admin {
            let on = removable(x) && ticked.contains(&x.id);
            if removable(x) {
                removable_shown += 1;
            }
            if on {
                shown += 1;
            }
            let mut cells: Vec<crate::TableCell> = vec![cell(
                "",
                "",
                if !removable(x) {
                    22
                } else if on {
                    21
                } else {
                    20
                },
            )];
            cells.extend(slint::Model::iter(&r.cells));
            r.cells = ModelRc::new(VecModel::from(cells));
        }
        table.push(r);
        acts.push(row_actions(x, operator));
        menus.push(row_menu(x, operator, admin, servers.len()));
    }
    CHECKS.store(admin, std::sync::atomic::Ordering::Relaxed);
    let picker = |id: &str, options: Vec<String>, chosen: usize| Picker {
        id: id.into(),
        options: ModelRc::new(VecModel::from(options.into_iter().map(SharedString::from).collect::<Vec<_>>())),
        chosen: chosen as i32,
    };
    let at = servers.iter().position(|e| e.id == sid).unwrap_or(0);
    s.set_list_pickers(ModelRc::new(VecModel::from(vec![picker("server", servers.iter().map(|e| e.name.clone()).collect(), at)])));
    s.set_list_pickers_after(ModelRc::new(VecModel::from(vec![picker("state", labels, values.iter().position(|v| *v == state).unwrap_or(0))])));
    if admin {
        let head = if removable_shown == 0 {
            "@check-off"
        } else if shown == removable_shown {
            "@check-on"
        } else {
            "@check"
        };
        s.set_list_columns(columns_checked(head));
    } else {
        s.set_list_columns(columns_web());
    }
    if admin && shown > 0 {
        s.set_list_bulk(format!("{shown} selected").into());
        s.set_list_bulk_action("Remove Selected".into());
    } else {
        s.set_list_bulk(SharedString::new());
        s.set_list_bulk_action(SharedString::new());
    }
    s.set_list_row_actions(ModelRc::new(VecModel::from(acts)));
    s.set_list_row_menus(ModelRc::new(VecModel::from(menus)));
    s.set_list_actions_title("ACTIONS".into());
    s.set_list_actions_width(170.0);
    s.set_list_row_height(80.0);
    s.set_list_sortable(if admin { 4 } else { 3 });
    s.set_list_sort_column(c.sort as i32 + i32::from(admin));
    s.set_list_sort_desc(c.desc);
    s.set_list_footer(format!("{} of {all} containers", table.len()).into());
    s.set_list_footer_right("Updates live".into());
    s.set_list_summary(SharedString::new());
    (visible, table)
}

/// Clears what the Containers page sets.
pub fn clear(s: &AppState) {
    crate::infra::clear(s);
    crate::operations::market::hide(s);
    crate::imageupdates::clear(s);
    crate::hosts::clear(s);
    crate::environments::clear(s);
    crate::inventory::clear(s);
    s.set_terms_on(false);
    crate::detail::clear(s);
    s.set_list_pickers(ModelRc::default());
    s.set_list_pickers_after(ModelRc::default());
    s.set_list_bulk(SharedString::new());
    s.set_list_bulk_action(SharedString::new());
    s.set_list_row_actions(ModelRc::default());
    s.set_list_row_menus(ModelRc::default());
    s.set_list_actions_title(SharedString::new());
    s.set_list_actions_width(0.0);
    s.set_list_row_height(0.0);
    s.set_list_sortable(0);
    s.set_list_sort_column(-1);
    s.set_list_note(SharedString::new());
    s.set_list_footer(SharedString::new());
    s.set_list_footer_right(SharedString::new());
}

fn base(e: &Environment, c: &ContainerItem) -> String {
    format!("/api/environments/{}/containers/{}", crate::operations::catalog::urlencode(&e.id), crate::operations::catalog::urlencode(&c.id))
}

/// What each lifecycle action does, as the web's confirmations say.
fn impact(verb: &str) -> &'static str {
    match verb {
        "stop" => "Stops the running processes. The container, its writable layer and its volumes stay; start it again to resume.",
        "restart" => "Stops and starts the same container. Its configuration and image are unchanged; connections drop briefly.",
        "pause" => "Freezes its processes without stopping them. Unpause to continue.",
        "start" => "Starts the existing container with its current configuration.",
        _ => "Resumes the frozen processes.",
    }
}

/// Stop, Restart, Pause, Start or Unpause, confirmed as the web does.
pub fn lifecycle_form(e: &Environment, c: &ContainerItem, verb: &str) -> Form {
    let name = c.name();
    let mut f = Form::new("ctr-life", &format!("{} {name}?", title(verb)), "POST", format!("{}/{verb}", base(e, c)), vec![]);
    f.intro = impact(verb).into();
    f.submit = format!("{} Container", title(verb));
    f.base = json!({});
    f.done = format!(
        "{} {name}.",
        match verb {
            "stop" => "Stopped",
            "restart" => "Restarted",
            "pause" => "Paused",
            "start" => "Started",
            _ => "Unpaused",
        }
    );
    f
}

const SIGNALS: [(&str, &str); 7] = [
    ("SIGKILL", "SIGKILL · stop immediately"),
    ("SIGTERM", "SIGTERM · ask to stop"),
    ("SIGINT", "SIGINT · interrupt"),
    ("SIGHUP", "SIGHUP · often reloads configuration"),
    ("SIGQUIT", "SIGQUIT · quit"),
    ("SIGUSR1", "SIGUSR1"),
    ("SIGUSR2", "SIGUSR2"),
];

/// Kill or send a signal: SIGKILL stops it at once; the others go to its
/// main process.
pub fn kill_form(e: &Environment, c: &ContainerItem) -> Form {
    let signal = Field::new("", "Signal", Kind::Select(SIGNALS.iter().map(|(v, l)| (v.to_string(), l.to_string())).collect())).hint(
        "SIGKILL stops the container at once, without a clean shutdown. Other signals are sent to its main process, which decides what to do, such as reloading its configuration on SIGHUP.",
    );
    let mut f = Form::new("ctr-kill", &format!("Kill or Signal {}", c.name()), "POST", format!("{}/kill", base(e, c)), vec![signal]);
    f.data = json!(base(e, c));
    f.base = json!({});
    f.submit = "Kill Container".into();
    // The signal goes in the address, as the web sends it; SIGKILL is the
    // default and needs none.
    f.adjust = |f| {
        let sig = f.fields.first().map(|x| x.choice().to_string()).unwrap_or_default();
        let base = f.data.as_str().unwrap_or_default().to_string();
        f.path = if sig.is_empty() || sig == "SIGKILL" { format!("{base}/kill") } else { format!("{base}/kill?signal={sig}") };
        f.submit = if sig.is_empty() || sig == "SIGKILL" { "Kill Container".into() } else { format!("Send {sig}") };
    };
    f.done = format!("Signal sent to {}.", c.name());
    f
}

/// Duplicate: a new container with the same image and configuration.
pub fn duplicate_form(e: &Environment, c: &ContainerItem) -> Form {
    let name = c.name();
    let copy: String = format!("{name}-copy").chars().take(63).collect();
    let mut intro = format!("Creates a new container with the same image and full configuration, including settings the editor does not show. Named volumes and bind mounts are shared with {name}; anonymous volumes start empty.");
    if !c.stack().is_empty() {
        intro.push_str(&format!(" The copy is not part of the {} Compose project.", c.stack()));
    }
    let mut start = Field::new("start", "Start the copy", Kind::Check);
    start.on = c.state == "running";
    let fields = vec![
        Field::text("name", "Name of the copy")
            .required()
            .value(&copy)
            .valid(valid_name, "Use letters, digits, _ . and -, starting with a letter or digit (at most 63)."),
        Field::new("keepPorts", "Publish the same host ports (they must be free, so usually stop the original first)", Kind::Check),
        start,
    ];
    let mut f = Form::new("ctr-dup", &format!("Duplicate {name}"), "POST", format!("{}/duplicate", base(e, c)), fields);
    f.intro = intro;
    f.submit = "Duplicate Container".into();
    f.done = "Duplicate queued; follow it in Executions.".into();
    f
}

fn valid_name(s: &str) -> bool {
    let mut ch = s.chars();
    matches!(ch.next(), Some(c) if c.is_ascii_alphanumeric()) && s.len() <= 63 && ch.all(|c| c.is_ascii_alphanumeric() || "_.-".contains(c))
}

/// Run a command once, without a terminal; its output goes to Executions.
pub fn exec_form(e: &Environment, c: &ContainerItem) -> Form {
    let mut shell = Field::new("shell", "Run with /bin/sh -c (pipes, variables and quotes work)", Kind::Check);
    shell.on = true;
    let fields = vec![
        Field::new("command", "Command", Kind::Multi)
            .required()
            .placeholder("ls -la /var/log")
            .hint("Runs once without a terminal, like docker exec. Output and the exit status are saved in Executions."),
        shell,
        Field::text("user", "User").hint("Optional, such as root or 1000:1000"),
        Field::text("workdir", "Working Directory").hint("Optional absolute path"),
    ];
    let mut f = Form::new("ctr-exec", &format!("Run a Command in {}", c.name()), "POST", format!("{}/exec", base(e, c)), fields);
    f.submit = "Run Command".into();
    f.done = "Command started; its output is in Executions.".into();
    f
}

#[cfg(test)]
mod tests {
    use super::*;

    fn env() -> Environment {
        Environment { id: "e1".into(), name: "nas-01".into(), ..Default::default() }
    }

    fn ctr(state: &str) -> ContainerItem {
        ContainerItem { id: "c1aa".into(), names: vec!["/jellyfin".into()], image: "jellyfin/jellyfin:10.9".into(), state: state.into(), ..Default::default() }
    }

    #[test]
    fn rows_and_actions_read_as_the_web() {
        let mut c = ctr("running");
        c.ports = vec![wmi_desktop_core::models::ContainerPort { public_port: 8096, private_port: 8096 }];
        let r = container_row(&c);
        let cells: Vec<_> = slint::Model::iter(&r.cells).map(|x| x.text.to_string()).collect();
        assert_eq!(cells[3], "8096 → 8096");
        let a: Vec<_> = slint::Model::iter(&row_actions(&c, true).items).map(|x| x.label.to_string()).collect();
        assert_eq!(a, ["@stop", "@restart", "@logs"]);
        let a: Vec<_> = slint::Model::iter(&row_actions(&ctr("exited"), true).items).map(|x| x.label.to_string()).collect();
        assert_eq!(a, ["@start", "@logs"]);
        let m: Vec<_> = slint::Model::iter(&row_menu(&c, true, true, 2).items).map(|x| x.label.to_string()).collect();
        assert_eq!(m[0], "Pause");
        assert!(m.contains(&"Move to Another Server".to_string()));
        assert!(!m.iter().any(|x| x.contains("Remove")), "removing is the browser's");
    }

    #[test]
    fn forms_send_what_the_web_sends() {
        let mut k = kill_form(&env(), &ctr("running"));
        (k.adjust)(&mut k);
        assert_eq!(k.path, "/api/environments/e1/containers/c1aa/kill");
        k.fields[0].choose("SIGHUP");
        (k.adjust)(&mut k);
        assert_eq!((k.path.as_str(), k.submit.as_str()), ("/api/environments/e1/containers/c1aa/kill?signal=SIGHUP", "Send SIGHUP"));
        let mut d = duplicate_form(&env(), &ctr("running"));
        assert!(d.check());
        assert_eq!(d.body(), json!({"name": "jellyfin-copy", "keepPorts": false, "start": true}));
        d.field("name").unwrap().value = "-bad".into();
        assert!(!d.check());
        let mut x = exec_form(&env(), &ctr("running"));
        x.field("command").unwrap().value = "ls /".into();
        assert_eq!(x.body(), json!({"command": "ls /", "shell": true, "user": "", "workdir": ""}));
        let l = lifecycle_form(&env(), &ctr("running"), "stop");
        assert_eq!((l.title.as_str(), l.submit.as_str()), ("Stop jellyfin?", "Stop Container"));
    }

    #[test]
    fn take_over_is_offered_for_projects_not_managed_yet() {
        use wmi_desktop_core::models::{ContainerManager, ContainerOrigin};
        let menu = |c: &ContainerItem| slint::Model::iter(&row_menu(c, true, true, 1).items).map(|x| x.label.to_string()).collect::<Vec<_>>();
        let mut c = ctr("running");
        assert!(!menu(&c).contains(&"Take Over Project".to_string()), "a standalone container has no project");
        c.managed_by = Some(ContainerManager { kind: "compose".into(), name: "mailcow".into(), reason: String::new() });
        assert!(menu(&c).contains(&"Take Over Project".to_string()));
        let f = take_over_form(&env(), &c);
        assert_eq!((f.path.as_str(), f.submit.as_str()), ("/api/environments/e1/compose-projects/mailcow/take-over", "Take Over"));
        c.managed_by = Some(ContainerManager { kind: "stack".into(), name: "blog".into(), reason: String::new() });
        assert!(!menu(&c).contains(&"Take Over Project".to_string()), "a Stack is managed already");
        c.managed_by = None;
        c.origin = Some(ContainerOrigin { tool: "Komodo".into(), project: "blog".into(), warning: "Komodo may still manage it.".into() });
        assert!(menu(&c).contains(&"Take Over Project".to_string()));
        assert!(take_over_form(&env(), &c).intro.starts_with("Komodo may still manage it."));
        assert!(removable(&c), "a container from another tool can be removed");
    }
}
