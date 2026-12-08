//! Compose Stacks as the web's page: the saved Stacks in a column with
//! their search, filters and sort, and beside it the chosen Stack's
//! workspace: its details, the settings form (settings.rs), the actions
//! bar and its services. ui/components/stacks.slint draws it.
//!
//! Saving, Validate, Deploy, Start, Stop, Tear Down, Pull Images, Move,
//! the details, shared values, adopting directories and importing a
//! project are native (dialogs.rs). Forget is a permanent delete of the
//! saved definition, and deleting a shared value is permanent too: both
//! stay in the browser. Logs open the Stack's own page.

pub mod bulk;
pub mod dialogs;
pub mod filters;
pub mod pull;
pub mod settings;

use std::sync::Mutex;

use serde_json::{json, Value};
use slint::{ComponentHandle, ModelRc, SharedString, VecModel};
use wemanageit::Client;

use crate::{App, AppState, StkCtr, StkRow, StkSvc};

pub use dialogs::{button, details_form, pull_form, reference_form};
pub use settings::settings_form;

/// What the page read.
#[derive(Clone, Default)]
pub struct View {
    pub stacks: Vec<Value>,
    pub status: Vec<Value>,
    pub envs: Vec<Value>,
    pub repos: Vec<Value>,
    pub updates: Value,
    pub drift: Vec<Value>,
    pub resources: Vec<Value>,
    pub automations: Vec<Value>,
    pub error: String,
}

/// The filters of the web's FilterBar.
#[derive(Clone, Default, PartialEq)]
pub struct Filters {
    pub servers: Vec<String>,
    pub states: Vec<String>,
    pub sources: Vec<String>,
    pub repo: String,
    pub branch: String,
    pub behind: bool,
    pub drifted: bool,
    pub auto: String,
    pub updates: bool,
    pub webhook: bool,
    pub tags: Vec<String>,
    pub deploy: String,
    pub within: String,
}

/// What the person chose on the page.
#[derive(Clone, Default)]
pub struct Choice {
    pub search: String,
    pub sort: usize,
    pub group: bool,
    pub filters: Filters,
    /// The chosen Stack's id, or empty for a new one.
    pub selected: String,
    /// The project being imported, when Import Project chose one.
    pub import: String,
    /// The chosen Stack's services (GET /stacks/{id}/services).
    pub services: Value,
    pub services_for: String,
    /// The settings form's body as opened, to tell when it has changed.
    pub clean: Value,
    pub dirty: bool,
    /// Which Stack the open settings form is for ("" new).
    pub form_for: Option<String>,
    /// The Filters panel is open.
    pub filters_open: bool,
    pub output: String,
    /// The Stacks ticked for an action on several at once (kept when a
    /// filter hides them).
    pub picked: Vec<String>,
}

static VIEW: Mutex<Option<View>> = Mutex::new(None);
static CHOICE: Mutex<Option<Choice>> = Mutex::new(None);

pub fn view() -> View {
    VIEW.lock().ok().and_then(|v| v.clone()).unwrap_or_default()
}

pub fn keep(v: View) {
    if let Ok(mut slot) = VIEW.lock() {
        *slot = Some(v);
    }
}

pub fn choice() -> Choice {
    CHOICE.lock().ok().and_then(|c| c.clone()).unwrap_or_default()
}

pub fn set_choice(f: impl FnOnce(&mut Choice)) {
    let mut c = choice();
    f(&mut c);
    if let Ok(mut slot) = CHOICE.lock() {
        *slot = Some(c);
    }
}

pub fn reset() {
    if let Ok(mut slot) = CHOICE.lock() {
        *slot = None;
    }
}

pub const SORTS: [&str; 5] = ["Name", "Server", "Status", "Last Deployed", "Services"];

fn s(v: &Value, k: &str) -> String {
    v[k].as_str().unwrap_or_default().to_string()
}

fn list(v: wemanageit::Result<Value>) -> Vec<Value> {
    v.ok().and_then(|x| x.as_array().cloned()).unwrap_or_default()
}

/// Reads what the web's page reads on load.
pub async fn fetch(client: &Client) -> View {
    let ((stacks, status), (envs, repos, updates), (drift, resources, automations)) = futures_util::future::join3(
        futures_util::future::join(crate::pagecache::get(client, "/api/stacks", &[]), crate::pagecache::get(client, "/api/stacks/status", &[])),
        futures_util::future::join3(
            crate::pagecache::get(client, "/api/environments", &[]),
            client.call("GET", "/api/git/repositories", &[], None),
            client.call("GET", "/api/image-updates", &[], None),
        ),
        futures_util::future::join3(
            client.call("GET", "/api/compliance/drift", &[("state", "open")], None),
            client.call("GET", "/api/resources", &[("kind", "stack"), ("limit", "500"), ("offset", "0")], None),
            client.call("GET", "/api/gitops/automations", &[], None),
        ),
    )
    .await;
    let error = stacks.as_ref().err().map(crate::pages::explain).unwrap_or_default();
    View {
        stacks: list(stacks),
        status: list(status),
        envs: list(envs).into_iter().filter(docker).collect(),
        repos: list(repos),
        updates: updates.unwrap_or(Value::Null),
        drift: list(drift),
        resources: resources.ok().and_then(|r| r["items"].as_array().cloned()).unwrap_or_default(),
        automations: list(automations),
        error,
    }
}

/// A Docker environment: the kinds a Stack runs on.
fn docker(e: &Value) -> bool {
    matches!(e["kind"].as_str().unwrap_or("docker"), "docker" | "agent" | "socket" | "local" | "" | "dockerhost")
}

/// The records the web harness serves too (stacks-demo.json), with "ago:N"
/// N seconds before `now`.
pub fn demo(now: i64) -> View {
    let raw: Value = serde_json::from_str(include_str!("../stacks-demo.json")).unwrap_or_default();
    let v = crate::templates::ago(raw, now);
    let arr = |k: &str| v[k].as_array().cloned().unwrap_or_default();
    View {
        stacks: arr("stacks"),
        status: arr("status"),
        envs: arr("environments"),
        repos: arr("repositories"),
        updates: v["imageUpdates"].clone(),
        drift: arr("drift"),
        resources: v["resources"]["items"].as_array().cloned().unwrap_or_default(),
        automations: arr("automations"),
        error: String::new(),
    }
}

pub fn demo_services(id: &str) -> Value {
    let raw: Value = serde_json::from_str(include_str!("../stacks-demo.json")).unwrap_or_default();
    raw["services"][id].clone()
}

pub fn env_name(v: &View, id: &str) -> String {
    v.envs.iter().find(|e| e["id"] == id).map(|e| s(e, "name")).unwrap_or_default()
}

pub fn stack<'a>(v: &'a View, id: &str) -> Option<&'a Value> {
    v.stacks.iter().find(|x| x["id"] == id)
}

fn status<'a>(v: &'a View, id: &str) -> Option<&'a Value> {
    v.status.iter().find(|x| x["id"] == id)
}

fn source(x: &Value) -> String {
    let src = x["configuration"]["source"].as_str().unwrap_or("editor");
    if src.is_empty() {
        "editor".into()
    } else {
        src.into()
    }
}

fn behind(x: &Value) -> bool {
    source(x) == "git" && !s(x, "gitLatest").is_empty() && !s(x, "gitCommit").is_empty() && s(x, "gitLatest") != s(x, "gitCommit")
}

fn drift_count(v: &View, id: &str) -> usize {
    let asset = format!("stack:{id}");
    v.drift
        .iter()
        .filter(|d| d["asset"] == asset.as_str() && matches!(d["detector"].as_str(), Some("git-stack") | Some("stack")) && d["key"] != "behind")
        .count()
}

pub fn has_update(v: &View, id: &str) -> bool {
    v.updates["images"]
        .as_array()
        .into_iter()
        .flatten()
        .any(|i| i["state"] == "available" && i["targets"].as_array().into_iter().flatten().any(|t| t["kind"] == "stack" && t["id"] == id))
}

pub fn policy<'a>(v: &'a View, id: &str) -> Option<&'a Value> {
    v.updates["policies"].as_array().into_iter().flatten().find(|p| p["kind"] == "stack" && p["target"] == id)
}

fn resource<'a>(v: &'a View, id: &str) -> Option<&'a Value> {
    v.resources.iter().find(|r| r["id"] == id)
}

fn state(v: &View, id: &str) -> String {
    status(v, id).map(|x| s(x, "state")).unwrap_or_default()
}

fn state_label(st: &str) -> &'static str {
    match st {
        "running" => "Running",
        "partial" => "Partly Running",
        "stopped" => "Stopped",
        _ => "Unknown",
    }
}

fn source_label(src: &str) -> &'static str {
    match src {
        "host" => "Host Files",
        "git" => "Git",
        _ => "Editor",
    }
}

fn last_deploy(v: &View, id: &str) -> (String, i64) {
    let d = status(v, id).map(|x| x["lastDeploy"].clone()).unwrap_or(Value::Null);
    let t = d["finished"].as_str().and_then(crate::operations::secs).unwrap_or(0);
    (s(&d, "state"), t)
}

fn repo_name(v: &View, id: &str) -> String {
    v.repos.iter().find(|r| r["id"] == id).map(|r| s(r, "name")).unwrap_or_default()
}

/// The web's search: name, server, repository, branch, run directory, file
/// paths and the declared services' names and images.
fn matches(v: &View, x: &Value, q: &str) -> (bool, Vec<String>) {
    if q.is_empty() {
        return (true, vec![]);
    }
    let q = q.to_lowercase();
    let has = |t: &str| t.to_lowercase().contains(&q);
    let c = &x["configuration"];
    let git = &c["git"];
    let mut hay = vec![s(x, "name"), env_name(v, &s(x, "environmentId")), repo_name(v, &s(git, "repositoryId")), s(git, "branch"), s(git, "runDirectory")];
    for k in [&git["filePaths"], &c["hostFiles"]] {
        hay.extend(k.as_array().into_iter().flatten().filter_map(Value::as_str).map(str::to_string));
    }
    let lines: Vec<String> = x["services"]
        .as_array()
        .into_iter()
        .flatten()
        .filter(|sv| has(&s(sv, "name")) || has(&s(sv, "image")))
        .map(|sv| format!("{} · {}", s(sv, "name"), if s(sv, "image").is_empty() { "no image".into() } else { s(sv, "image") }))
        .collect();
    (hay.iter().any(|h| has(h)) || !lines.is_empty(), lines)
}

fn passes(v: &View, x: &Value, f: &Filters, now: i64) -> bool {
    let id = s(x, "id");
    let server = env_name(v, &s(x, "environmentId"));
    let git = &x["configuration"]["git"];
    let tags: Vec<String> =
        resource(v, &id).and_then(|r| r["tags"].as_array().cloned()).unwrap_or_default().iter().filter_map(|t| t.as_str().map(str::to_string)).collect();
    let auto = policy(v, &id).is_some();
    let (deploy, at) = last_deploy(v, &id);
    (f.servers.is_empty() || f.servers.contains(&server))
        && (f.states.is_empty() || f.states.contains(&state(v, &id)))
        && (f.sources.is_empty() || f.sources.contains(&source(x)))
        && (f.repo.is_empty() || repo_name(v, &s(git, "repositoryId")) == f.repo)
        && (f.branch.is_empty() || s(git, "branch") == f.branch)
        && (!f.behind || behind(x))
        && (!f.drifted || drift_count(v, &id) > 0)
        && (f.auto.is_empty() || (f.auto == "on") == auto)
        && (!f.updates || has_update(v, &id))
        && (!f.webhook || x["configuration"]["webhook"]["enabled"] == true)
        && f.tags.iter().all(|t| tags.contains(t))
        && (f.deploy.is_empty() || (f.deploy == "never" && deploy.is_empty()) || deploy == f.deploy)
        && (f.within.is_empty() || {
            let days: i64 = f.within.parse().unwrap_or(0);
            at > 0 && now - at <= days * 86400
        })
}

/// The chips of the chosen filters, as the web's FilterBar shows them.
pub fn chips(f: &Filters) -> Vec<String> {
    let mut c: Vec<String> = f.servers.iter().map(|x| format!("Server: {x}")).collect();
    c.extend(f.states.iter().map(|x| state_label(x).to_string()));
    c.extend(f.sources.iter().map(|x| source_label(x).to_string()));
    if !f.repo.is_empty() {
        c.push(format!("Repository: {}", f.repo));
    }
    if !f.branch.is_empty() {
        c.push(format!("Branch: {}", f.branch));
    }
    if f.behind {
        c.push("Git Behind".into());
    }
    if f.drifted {
        c.push("Drifted from Git".into());
    }
    if !f.auto.is_empty() {
        c.push(if f.auto == "on" { "Auto Update On" } else { "Auto Update Off" }.into());
    }
    if f.updates {
        c.push("Image Updates Available".into());
    }
    if f.webhook {
        c.push("Webhook On".into());
    }
    c.extend(f.tags.iter().map(|x| format!("Tag: {x}")));
    if !f.deploy.is_empty() {
        c.push(format!(
            "Last Deploy: {}",
            match f.deploy.as_str() {
                "succeeded" => "Succeeded",
                "failed" => "Failed",
                _ => "Never",
            }
        ));
    }
    if !f.within.is_empty() {
        c.push(format!(
            "Deployed Within {}",
            match f.within.as_str() {
                "1" => "1 Day",
                "7" => "7 Days",
                _ => "30 Days",
            }
        ));
    }
    c
}

/// Removes the n-th chip's filter.
#[allow(unused_assignments)]
pub fn drop_chip(f: &mut Filters, n: usize) {
    let mut k = n;
    macro_rules! list_take {
        ($l:expr) => {
            if k < $l.len() {
                $l.remove(k);
                return;
            }
            k -= $l.len();
        };
    }
    list_take!(f.servers);
    list_take!(f.states);
    list_take!(f.sources);
    macro_rules! one {
        ($cond:expr, $clear:expr) => {
            if $cond {
                if k == 0 {
                    $clear;
                    return;
                }
                k -= 1;
            }
        };
    }
    one!(!f.repo.is_empty(), f.repo.clear());
    one!(!f.branch.is_empty(), f.branch.clear());
    one!(f.behind, f.behind = false);
    one!(f.drifted, f.drifted = false);
    one!(!f.auto.is_empty(), f.auto.clear());
    one!(f.updates, f.updates = false);
    one!(f.webhook, f.webhook = false);
    list_take!(f.tags);
    one!(!f.deploy.is_empty(), f.deploy.clear());
    one!(!f.within.is_empty(), f.within.clear());
}

/// The Stacks shown, sorted, with their service lines: (index, lines).
pub fn shown(v: &View, c: &Choice, now: i64) -> Vec<(usize, Vec<String>)> {
    let mut out: Vec<(usize, Vec<String>)> = v
        .stacks
        .iter()
        .enumerate()
        .filter_map(|(i, x)| {
            let (ok, lines) = matches(v, x, c.search.trim());
            (ok && passes(v, x, &c.filters, now)).then_some((i, lines))
        })
        .collect();
    let name = |i: usize| s(&v.stacks[i], "name").to_lowercase();
    let rank = |st: &str| match st {
        "partial" => 0,
        "stopped" => 1,
        "unknown" | "" => 2,
        _ => 3,
    };
    out.sort_by(|a, b| {
        let (x, y) = (&v.stacks[a.0], &v.stacks[b.0]);
        let by = match c.sort {
            1 => env_name(v, &s(x, "environmentId")).to_lowercase().cmp(&env_name(v, &s(y, "environmentId")).to_lowercase()),
            2 => rank(&state(v, &s(x, "id"))).cmp(&rank(&state(v, &s(y, "id")))),
            3 => last_deploy(v, &s(y, "id")).1.cmp(&last_deploy(v, &s(x, "id")).1),
            4 => y["services"].as_array().map_or(0, Vec::len).cmp(&x["services"].as_array().map_or(0, Vec::len)),
            _ => std::cmp::Ordering::Equal,
        };
        by.then_with(|| name(a.0).cmp(&name(b.0)))
    });
    if c.group {
        out.sort_by_key(|(i, _)| {
            let n = env_name(v, &s(&v.stacks[*i], "environmentId"));
            (n.is_empty(), n.to_lowercase())
        });
    }
    out
}

fn state_dot(st: &str) -> i32 {
    match st {
        "running" => 1,
        "partial" => 2,
        "stopped" => 3,
        "" => 0,
        _ => 4,
    }
}

/// Draws the page.
pub fn draw(st: &AppState, v: &View, c: &Choice, now: i64) {
    st.set_stk_on(true);
    st.set_stk_filters_open(c.filters_open);
    st.set_stk_filters(filters::model(v, c));
    st.set_stk_error(v.error.as_str().into());
    st.set_stk_no_env(v.envs.is_empty() && v.error.is_empty());
    let rows = shown(v, c, now);
    let mut items: Vec<StkRow> = vec![];
    let mut last_group: Option<String> = None;
    for (i, lines) in &rows {
        let x = &v.stacks[*i];
        let id = s(x, "id");
        let server = env_name(v, &s(x, "environmentId"));
        if c.group && last_group.as_deref() != Some(server.as_str()) {
            let n = rows.iter().filter(|(j, _)| env_name(v, &s(&v.stacks[*j], "environmentId")) == server).count();
            items.push(StkRow {
                header: true,
                name: if server.is_empty() { "Server hidden".into() } else { server.as_str().into() },
                count: n as i32,
                ..Default::default()
            });
            last_group = Some(server.clone());
        }
        items.push(StkRow {
            header: false,
            id: id.as_str().into(),
            name: s(x, "name").into(),
            server: if c.group {
                SharedString::new()
            } else if server.is_empty() {
                "Unknown environment".into()
            } else {
                server.as_str().into()
            },
            drift: drift_count(v, &id) > 0,
            lines: ModelRc::new(VecModel::from(lines.iter().map(|l| SharedString::from(l.as_str())).collect::<Vec<_>>())),
            state: state_dot(&state(v, &id)),
            selected: id == c.selected,
            picked: c.picked.contains(&id),
            count: 0,
        });
    }
    st.set_stk_rows(ModelRc::new(VecModel::from(items)));
    // Ticking several Stacks for one action, as the web's bulk bar.
    let shown_ids: Vec<String> = rows.iter().map(|(i, _)| s(&v.stacks[*i], "id")).collect();
    let picked: Vec<String> = c.picked.iter().filter(|p| stack(v, p).is_some()).cloned().collect();
    st.set_stk_shown_count(shown_ids.len() as i32);
    st.set_stk_all_shown(!shown_ids.is_empty() && shown_ids.iter().all(|i| picked.contains(i)));
    st.set_stk_updates_shown(bulk::with_updates(v, &shown_ids).len() as i32);
    st.set_stk_drift_shown(bulk::drifted(v, &shown_ids).len() as i32);
    st.set_stk_picked_count(picked.len() as i32);
    st.set_stk_lead(bulk::suggested(v, &picked).into());
    st.set_stk_rehome(!bulk::git_ids(v, &picked).is_empty());
    st.set_stk_total(v.stacks.len() as i32);
    let n = rows.len();
    let word = if v.stacks.len() == 1 { "Stack" } else { "Stacks" };
    st.set_stk_count_text(if n == v.stacks.len() { format!("{n} {word}") } else { format!("{n} of {} {word}", v.stacks.len()) }.into());
    st.set_stk_empty(
        if v.stacks.is_empty() {
            "Saved definitions will appear here."
        } else if rows.is_empty() {
            "No Stack matches these filters."
        } else {
            ""
        }
        .into(),
    );
    st.set_stk_search(c.search.as_str().into());
    st.set_stk_sorts(ModelRc::new(VecModel::from(SORTS.iter().map(|x| SharedString::from(*x)).collect::<Vec<_>>())));
    st.set_stk_sort(c.sort as i32);
    let ch = chips(&c.filters);
    st.set_stk_filtered(!ch.is_empty() || !c.search.is_empty());
    st.set_stk_chips(ModelRc::new(VecModel::from(ch.iter().map(|x| SharedString::from(x.as_str())).collect::<Vec<_>>())));
    st.set_stk_dirty(c.dirty);
    // The workspace.
    let sel = stack(v, &c.selected);
    let name = sel.map(|x| s(x, "name")).unwrap_or_default();
    st.set_stk_selected(name.as_str().into());
    let r = sel.and_then(|_| resource(v, &c.selected));
    st.set_stk_desc(r.map(|r| s(r, "description")).unwrap_or_default().into());
    let strs = |a: &Value, k: &str| -> Vec<SharedString> { a[k].as_array().into_iter().flatten().filter_map(|x| x.as_str().map(SharedString::from)).collect() };
    st.set_stk_tags(ModelRc::new(VecModel::from(r.map(|r| strs(r, "tags")).unwrap_or_default())));
    let links: Vec<SharedString> =
        r.and_then(|r| r["links"].as_array().cloned()).unwrap_or_default().iter().map(|l| SharedString::from(s(l, "title"))).collect();
    st.set_stk_has_details(r.is_some());
    st.set_stk_links(ModelRc::new(VecModel::from(links)));
    st.set_stk_import(c.import.as_str().into());
    st.set_stk_update(sel.is_some() && has_update(v, &c.selected) && !c.dirty);
    st.set_stk_output(c.output.as_str().into());
    st.set_stk_save(if c.import.is_empty() { "Save Definition" } else { "Import Stack" }.into());
    // Services.
    let svc = if sel.is_some() && c.services_for == c.selected { &c.services } else { &Value::Null };
    st.set_stk_services_on(sel.is_some());
    st.set_stk_services_loading(sel.is_some() && c.services_for != c.selected);
    let health = s(svc, "health");
    st.set_stk_health(health.as_str().into());
    st.set_stk_health_tone(match health.as_str() {
        "healthy" => 1,
        "unhealthy" => 3,
        _ => 0,
    });
    let ignored: Vec<String> = sel
        .and_then(|x| x["configuration"]["ignoredServices"].as_array().cloned())
        .unwrap_or_default()
        .iter()
        .filter_map(|x| x.as_str().map(str::to_string))
        .collect();
    let svcs: Vec<StkSvc> = svc["services"]
        .as_array()
        .into_iter()
        .flatten()
        .map(|x| {
            let name = s(x, "name");
            let ign = x["ignored"] == true || ignored.contains(&name);
            let state = s(x, "state");
            StkSvc {
                name: name.as_str().into(),
                badge: if ign { "Ignored for health".into() } else { state.as_str().into() },
                tone: if ign {
                    0
                } else if state == "healthy" {
                    1
                } else {
                    2
                },
                ignored: ign,
                containers: ModelRc::new(VecModel::from(
                    x["containers"]
                        .as_array()
                        .into_iter()
                        .flatten()
                        .map(|k| {
                            let n =
                                k["Names"][0].as_str().map(|n| n.trim_start_matches('/').to_string()).unwrap_or_else(|| s(k, "Id").chars().take(12).collect());
                            StkCtr { name: n.into(), image: s(k, "Image").into(), status: s(k, "Status").into(), running: k["State"] == "running" }
                        })
                        .collect::<Vec<_>>(),
                )),
            }
        })
        .collect();
    st.set_stk_svcs(ModelRc::new(VecModel::from(svcs)));
}

pub fn clear(st: &AppState) {
    st.set_stk_on(false);
    st.set_stk_rows(ModelRc::default());
    st.set_stk_svcs(ModelRc::default());
}

impl App {
    pub(crate) fn redraw_stacks(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let st = slint::ComponentHandle::global::<AppState>(&ui);
        let v = view();
        draw(&st, &v, &choice(), crate::operations::now());
        self.stk_settings_sync();
        self.stk_services_sync();
    }

    /// Opens the settings form for the chosen Stack when it is not open yet
    /// (and nothing unsaved would be lost).
    fn stk_settings_sync(&self) {
        let c = choice();
        let want = c.selected.clone();
        let open = self.form.borrow().as_ref().is_some_and(|f| f.inline && f.settings) || self.form_under.borrow().is_some();
        if open && c.form_for.as_deref() == Some(want.as_str()) {
            return;
        }
        if open && c.dirty {
            return;
        }
        self.stk_open_settings();
    }

    pub(crate) fn stk_open_settings(&self) {
        let v = view();
        let c = choice();
        if v.envs.is_empty() {
            return;
        }
        let origin = self.client().map(|x| x.base_url().trim_end_matches('/').to_string()).unwrap_or_default();
        let form = settings_form(&v, stack(&v, &c.selected), &c.import, &origin);
        let clean = form.body();
        set_choice(|c| {
            c.form_for = Some(c.selected.clone());
            c.clean = clean;
            c.dirty = false;
        });
        if let Some(ui) = self.ui.upgrade() {
            ui.global::<AppState>().set_form_place(4);
        }
        self.open_form(form);
    }

    /// Reads the chosen Stack's services when they are not read yet.
    fn stk_services_sync(&self) {
        let c = choice();
        if c.selected.is_empty() || c.services_for == c.selected {
            return;
        }
        let Some(client) = self.client() else {
            set_choice(|c| {
                c.services = demo_services(&c.selected);
                c.services_for = c.selected.clone();
            });
            return;
        };
        let id = c.selected.clone();
        self.rt.spawn(async move {
            let r = client.call("GET", &format!("/api/stacks/{}/services", crate::search::encode(&id)), &[], None).await;
            crate::on_ui(move |app, _| {
                set_choice(|c| {
                    if c.selected == id {
                        c.services = r.unwrap_or(Value::Null);
                        c.services_for = id.clone();
                    }
                });
                app.redraw_stacks();
            });
        });
    }

    /// The settings form changed: is it now different from what was opened?
    pub(crate) fn stk_watch(&self) {
        let body = self.form.borrow().as_ref().map(|f| f.body());
        let Some(body) = body else { return };
        let c = choice();
        // Use Custom Secret waits for 24 characters, as the web's.
        let short = self.form.borrow().as_ref().and_then(|f| f.get("Custom secret").map(|x| (x.value.chars().count() < 24) as u8));
        if let Some(off) = short {
            let changed = self.form.borrow_mut().as_mut().and_then(|f| f.fields.iter_mut().find(|x| x.label == "Custom secret")).is_some_and(|x| {
                let was = x.button_off;
                x.button_off = off;
                was != off
            });
            if changed {
                self.form_paint(true);
            }
        }
        let dirty = body != c.clean;
        if dirty != c.dirty {
            set_choice(|c| c.dirty = dirty);
            if let Some(f) = self.form.borrow_mut().as_mut() {
                settings::mark(f, dirty, !c.selected.is_empty());
            }
            self.form_paint(true);
            if let Some(ui) = self.ui.upgrade() {
                draw(&ui.global::<AppState>(), &view(), &choice(), crate::operations::now());
            }
        }
    }

    fn stk_choose(&self, id: &str) {
        if choice().dirty {
            return;
        }
        set_choice(|c| {
            c.selected = id.to_string();
            c.import.clear();
            c.output.clear();
            c.form_for = None;
        });
        self.drop_forms();
        self.redraw_stacks();
    }

    pub(crate) fn stk_act(&self, what: &str) {
        let v = view();
        let c = choice();
        let sel = stack(&v, &c.selected).cloned();
        let busy = self.form.borrow().as_ref().is_some_and(|f| f.busy);
        match what {
            "new" => {
                if c.dirty || busy {
                    return;
                }
                set_choice(|c| {
                    c.selected.clear();
                    c.import.clear();
                    c.output.clear();
                    c.form_for = None;
                });
                self.drop_forms();
                self.redraw_stacks();
            }
            "shared" => self.stk_shared(),
            "adopt" => self.stk_adopt(),
            "import" => {
                if c.dirty || busy {
                    return;
                }
                self.stk_import();
            }
            "filters" => {
                set_choice(|c| c.filters_open = !c.filters_open);
                self.redraw_stacks();
            }
            "clear" => {
                set_choice(|c| {
                    c.search.clear();
                    c.filters = Filters::default();
                });
                self.redraw_stacks();
            }
            "page" => {
                if let Some(x) = sel {
                    if let Ok(stack) = serde_json::from_value::<wmi_desktop_core::models::Stack>(x.clone()) {
                        let server = env_name(&v, &s(&x, "environmentId"));
                        self.open_stack(crate::pages::StackPage { stack, server });
                    }
                }
            }
            "details" => {
                if let Some(x) = sel {
                    self.open_form(details_form(&x, resource(&v, &c.selected)));
                }
            }
            "pick-all" | "pick-updates" | "pick-drifted" => {
                let now = crate::operations::now();
                let shown: Vec<String> = shown(&v, &c, now).iter().map(|(i, _)| s(&v.stacks[*i], "id")).collect();
                let all = !shown.is_empty() && shown.iter().all(|i| c.picked.contains(i));
                let add = match what {
                    "pick-updates" => bulk::with_updates(&v, &shown),
                    "pick-drifted" => bulk::drifted(&v, &shown),
                    _ => shown.clone(),
                };
                set_choice(|c| {
                    if what == "pick-all" && all {
                        c.picked.retain(|i| !shown.contains(i));
                    } else {
                        for i in add {
                            if !c.picked.contains(&i) {
                                c.picked.push(i);
                            }
                        }
                    }
                });
                self.redraw_stacks();
            }
            "pick-clear" => {
                set_choice(|c| c.picked.clear());
                self.redraw_stacks();
            }
            w if w.starts_with("bulk:") => {
                if !busy {
                    self.stk_bulk_open(&w[5..]);
                }
            }
            // Change Repository: the ticked Git Stacks move to another saved repository.
            "rehome" => {
                let stacks: Vec<(String, String)> =
                    bulk::git_ids(&v, &c.picked).iter().filter_map(|i| stack(&v, i).map(|x| (i.clone(), s(x, "name")))).collect();
                if !stacks.is_empty() && !busy {
                    self.repo_move_open(None, stacks, String::new());
                }
            }
            // Review Git Differences: the web's drift review (file diffs,
            // Deploy From Git, Keep Server Changes) on the Stack's own page,
            // in the app's web view.
            w if w.starts_with("review:") => {
                let id = &w[7..];
                if stack(&v, id).is_some() {
                    self.open_browser(&format!("/#stack/{}/overview", crate::search::encode(id)));
                }
            }
            "save" => self.form_send(None),
            "services" => {
                set_choice(|c| c.services_for.clear());
                self.redraw_stacks();
            }
            // A link of the Stack opens in the browser (web addresses only).
            w if w.starts_with("link:") => {
                let n: usize = w[5..].parse().unwrap_or(usize::MAX);
                let url = resource(&v, &c.selected).map(|r| s(&r["links"][n], "url")).unwrap_or_default();
                if url.starts_with("https://") || url.starts_with("http://") {
                    let _ = wmi_desktop_platform::open_url(&url);
                }
            }
            _ => {
                let Some(x) = sel else { return };
                if c.dirty || busy {
                    return;
                }
                match what {
                    "validate" => self.stk_run(&x, "validate", json!({}), "Validate"),
                    "deploy" | "start" | "stop" | "down" => {
                        let f = dialogs::confirm_form(&x, what, None);
                        let title = f.title.clone();
                        self.open_form(f);
                        if what != "start" {
                            let id = s(&x, "id");
                            self.impact_load(title, ("POST", format!("/api/stacks/{id}/{what}")), s(&x, "name"), format!("compose.{what}"), vec![id]);
                        }
                    }
                    "pull" => {
                        let f = pull_form(&x, &v, None);
                        let title = f.title.clone();
                        self.open_form(f);
                        let id = s(&x, "id");
                        self.impact_load(title, ("POST", format!("/api/stacks/{id}/deploy")), s(&x, "name"), String::new(), vec![]);
                    }
                    "move" => self.stk_move(&x),
                    // Forgetting deletes the saved definition for good: the browser does it.
                    "forget" => self.open_browser("/#Compose%20stacks"),
                    _ => {}
                }
            }
        }
    }

    /// A service's button: Logs, Deploy, Start, Stop, Pull, or Ignore.
    pub(crate) fn stk_svc(&self, what: &str, i: i32) {
        let v = view();
        let c = choice();
        let Some(x) = stack(&v, &c.selected).cloned() else { return };
        let name = c.services["services"][i.max(0) as usize]["name"].as_str().unwrap_or_default().to_string();
        if name.is_empty() {
            return;
        }
        match what {
            "logs" => self.stk_act("page"),
            "deploy" | "start" | "stop" => self.open_form(dialogs::confirm_form(&x, what, Some(&name))),
            "pull" => self.open_form(pull_form(&x, &v, Some(&name))),
            "ignore" => {
                if let Some(f) = self.form.borrow_mut().as_mut() {
                    settings::toggle_ignored(f, &name);
                }
                self.form_paint(true);
                self.stk_watch();
            }
            _ => {}
        }
    }

    /// Sends a Compose action and follows its execution, as the web's.
    pub(crate) fn stk_run(&self, x: &Value, action: &str, mut body: Value, label: &str) {
        if body.get("version").is_none() {
            body["version"] = x["version"].clone();
        }
        if body.get("services").is_none() {
            body["services"] = json!([]);
        }
        set_choice(|c| c.output = "Execution queued. Progress is available in Executions.".into());
        let p = format!("/api/stacks/{}/{}", crate::search::encode(&s(x, "id")), action);
        self.run_stack(p, &s(x, "name"), body, label);
        self.redraw_stacks();
    }
}

pub fn wire(app: &std::rc::Rc<App>, s: &AppState) {
    let a = app.clone();
    s.on_stk_act(move |what| a.stk_act(&what));
    let a = app.clone();
    s.on_stk_filter_check(move |g, i, on| {
        set_choice(|c| filters::check(&view(), c, g.max(0) as usize, i.max(0) as usize, on));
        a.redraw_stacks();
    });
    let a = app.clone();
    s.on_stk_filter_pick(move |g, i| {
        set_choice(|c| filters::pick(&view(), c, g.max(0) as usize, i.max(0) as usize));
        a.redraw_stacks();
    });
    let a = app.clone();
    s.on_stk_pick(move |i| {
        let rows = a.ui.upgrade().map(|ui| slint::ComponentHandle::global::<AppState>(&ui).get_stk_rows());
        if let Some(r) = rows.and_then(|r| slint::Model::row_data(&r, i.max(0) as usize)) {
            if !r.header {
                a.stk_choose(&r.id);
            }
        }
    });
    let a = app.clone();
    s.on_stk_tick(move |i, on| {
        let rows = a.ui.upgrade().map(|ui| slint::ComponentHandle::global::<AppState>(&ui).get_stk_rows());
        if let Some(r) = rows.and_then(|r| slint::Model::row_data(&r, i.max(0) as usize)) {
            if !r.header {
                let id = r.id.to_string();
                set_choice(|c| {
                    c.picked.retain(|x| *x != id);
                    if on {
                        c.picked.push(id);
                    }
                });
                a.redraw_stacks();
            }
        }
    });
    let a = app.clone();
    s.on_stk_search_edited(move |t| {
        set_choice(|c| c.search = t.to_string());
        a.redraw_stacks();
    });
    let a = app.clone();
    s.on_stk_sort_chosen(move |i| {
        set_choice(|c| c.sort = i.max(0) as usize);
        a.redraw_stacks();
    });
    let a = app.clone();
    s.on_stk_chip(move |i| {
        set_choice(|c| drop_chip(&mut c.filters, i.max(0) as usize));
        a.redraw_stacks();
    });
    let a = app.clone();
    s.on_stk_svc(move |what, i| a.stk_svc(&what, i));
    let a = app.clone();
    s.on_stk_terminal(move |svc, ctr| a.stk_terminal(svc, ctr));
}

impl App {
    /// The terminal button beside a running container: the container
    /// terminal, as the web's.
    fn stk_terminal(&self, svc: i32, ctr: i32) {
        let v = view();
        let c = choice();
        let Some(x) = stack(&v, &c.selected) else { return };
        let k = &c.services["services"][svc.max(0) as usize]["containers"][ctr.max(0) as usize];
        let id = s(k, "Id");
        if id.is_empty() {
            return;
        }
        let env = s(x, "environmentId");
        let title = k["Names"][0].as_str().unwrap_or_default().trim_start_matches('/').to_string();
        self.open_terminal(json!({"kind": "container", "environmentId": env, "container": id}), title);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn filters_sorts_and_groups_as_the_web() {
        let now = crate::operations::now();
        let v = demo(now);
        let mut c = Choice::default();
        let names = |c: &Choice| shown(&v, c, now).iter().map(|(i, _)| s(&v.stacks[*i], "name")).collect::<Vec<_>>();
        assert_eq!(names(&c), vec!["authentik", "downloads", "media"]);
        c.sort = 2;
        assert_eq!(names(&c), vec!["media", "downloads", "authentik"], "partial, stopped, then running");
        c.sort = 0;
        c.search = "redis".into();
        let rows = shown(&v, &c, now);
        assert_eq!(rows.len(), 1);
        assert_eq!(rows[0].1, vec!["redis · redis:7-alpine".to_string()]);
        c.search.clear();
        c.filters.sources = vec!["git".into()];
        assert_eq!(names(&c), vec!["media"]);
        c.filters.behind = true;
        assert_eq!(names(&c), vec!["media"]);
        assert_eq!(chips(&c.filters), vec!["Git".to_string(), "Git Behind".to_string()]);
        drop_chip(&mut c.filters, 0);
        assert!(c.filters.sources.is_empty() && c.filters.behind);
    }
}
