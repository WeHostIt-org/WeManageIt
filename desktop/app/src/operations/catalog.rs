//! The list-and-detail pages of Phases 4 to 6 (mockups 25 on): Security &
//! Access, Automation and Observe. Each page is a [`Spec`]: its tabs, the
//! Core list each tab reads, the columns and side pane drawn from a list
//! item, and the buttons that act on it. Editors and builders stay in the
//! browser.
//!
//! Secrets never reach a page: [`scrub`] drops every field whose name says
//! it holds one (passwords, tokens, secrets, keys, variables) as soon as a
//! response is read, and the columns name the fields they show.

use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::Mutex;

use serde_json::Value;
use slint::{ComponentHandle, Model, ModelRc, SharedString};
use wemanageit::Client;

use super::chart::Plot;
use super::{button, model, now, row_button, Ops};
use crate::rows::{cell, columns, row};
use crate::{ActionItem, App, AppState, Stat, TableCell, TableColumn, TableRow};

/// A page: its heading, tabs and where it lives in the browser.
pub struct Spec {
    /// The `--demo` name.
    pub slug: &'static str,
    pub crumb: &'static str,
    pub title: &'static str,
    pub description: &'static str,
    pub tabs: &'static [Tab],
    pub tab_names: &'static [&'static str],
    /// The web app's page, such as `/#Vulnerabilities`.
    pub web: &'static str,
    /// The live-update key whose changes reload the page.
    pub live: &'static str,
    pub hint: &'static str,
}

/// What a side pane shows for the chosen item.
#[derive(Default)]
pub struct Side {
    pub title: String,
    pub columns: Vec<(&'static str, f32)>,
    pub rows: Vec<TableRow>,
    pub empty: String,
    pub text: String,
    /// Ids of the tab's [`Act`]s to show as buttons, primary last.
    pub buttons: Vec<&'static str>,
}

/// A button that sends one request about the chosen item.
pub struct Act {
    pub id: &'static str,
    pub label: &'static str,
    pub primary: bool,
    pub method: &'static str,
    /// The request's path for an item; None when it does not apply.
    pub path: fn(&Value) -> Option<String>,
    pub body: fn(&Value) -> Option<Value>,
    /// Asked once before sending: press the button again to confirm.
    pub confirm: Option<&'static str>,
    pub done: &'static str,
}

/// Counts over a whole list.
pub type Stats = fn(&[Value]) -> Vec<Stat>;

/// Where a tab's list is in Core's response.
pub enum Items {
    /// A bare list, or `{items: […]}`.
    Auto,
    /// At a JSON pointer, such as `/servers`.
    At(&'static str),
    /// Made from the whole response before secret-named fields are dropped
    /// (Core's query answers keep their numbers in `values`); what it makes
    /// is scrubbed.
    Raw(fn(Value) -> Vec<Value>),
    /// Made from the response (already scrubbed).
    With(fn(Value) -> Vec<Value>),
}

/// A tab: the list it reads and how an item is drawn.
pub struct Tab {
    /// The GET path of the list.
    pub path: &'static str,
    pub query: &'static [(&'static str, &'static str)],
    /// Where the list is in the response.
    pub items: Items,
    /// Only administrators may read it.
    pub admin: bool,
    pub columns: &'static [(&'static str, f32)],
    pub cells: fn(&Value, i64) -> Vec<TableCell>,
    pub side: fn(&Value, i64) -> Side,
    /// A GET path for an item's detail (`{id}` is its id); the side pane is
    /// then drawn from the detail.
    pub detail: Option<&'static str>,
    /// Counts over the whole list, above the table.
    pub stats: Option<Stats>,
    /// Toolbar buttons (they need a chosen row).
    pub toolbar: &'static [&'static str],
    pub acts: &'static [Act],
    pub empty: &'static str,
    /// A body to POST instead of a GET, such as a query.
    pub body: Option<fn() -> Value>,
    /// A chart above the table, or in the side pane for the chosen row.
    pub chart: Option<Chart>,
    /// Sample items for `--demo`.
    pub demo: fn() -> Value,
}

/// A request a chart reads.
pub struct Request {
    pub method: &'static str,
    pub path: String,
    pub body: Option<Value>,
}

impl Request {
    pub fn get(path: impl Into<String>) -> Request {
        Request { method: "GET", path: path.into(), body: None }
    }

    pub fn post(path: impl Into<String>, body: Value) -> Request {
        Request { method: "POST", path: path.into(), body: Some(body) }
    }
}

/// A chart (mockups 48–57): what it reads and how it is drawn.
pub struct Chart {
    /// The request for the chosen row (Null for the page's chart); None
    /// draws without one.
    pub request: fn(&Value) -> Option<Request>,
    /// Draws Core's answer for a row (or Null).
    pub draw: fn(&Value, &Value) -> Plot,
    /// In the side pane for the chosen row; else above the table.
    pub side: bool,
    /// It reads the chosen time range (Range: … in the header).
    pub ranged: bool,
    /// The page chart's sample answer for `--demo` (a row's is its `chart`).
    pub demo: fn() -> Value,
}

/// Every page, in sidebar order. The sidebar's indexes point here.
pub static PAGES: &[&Spec] = &[
    &super::vulnerabilities::VULNERABILITIES,
    &super::software::SOFTWARE,
    &super::compliance::COMPLIANCE,
    &super::fail2ban::FAIL2BAN,
    &super::account::ACCOUNT,
    &super::identity::IDENTITY,
    &super::procedures::PROCEDURES,
    &super::runbooks::RUNBOOKS,
    &super::schedules::SCHEDULES,
    &super::triggers::TRIGGERS,
    &super::workers::WORKERS,
    &super::checkouts::CHECKOUTS,
    &super::builds::BUILDS,
    &super::builds::RUNNERS,
    &super::gitops::GITOPS,
    &super::gitops::SYNCS,
    &super::promotions::PROMOTIONS,
    &super::delivery::DELIVERY,
    &super::connections::CONNECTIONS,
    &super::storage::STORAGE,
    &super::datatables::DATATABLES,
    &super::flows::FLOWS,
    &super::dashboards::DASHBOARDS,
    &super::metrics::METRICS,
    &super::logs::LOGS,
    &super::traces::TRACES,
    &super::profiles::PROFILES,
    &super::rules::RULES,
    &super::silences::SILENCES,
    &super::slos::SLOS,
    &super::datasources::DATASOURCES,
    &super::cost::COST,
    &super::shares::SHARES,
    &super::shareusers::SHARE_USERS,
    &super::protocols::PROTOCOLS,
    &super::fileconnections::FILE_CONNECTIONS,
    &super::incidentrules::INCIDENT_RULES,
    &super::inbound::INBOUND,
    &super::increports::INCIDENT_REPORTS,
    &super::incoverview::INCIDENTS_OVERVIEW,
    &super::alertspage::ALERTS,
    &super::incoverview::INCIDENT_SETTINGS,
    &super::statusoverview::STATUS_OVERVIEW,
    &super::vantage::VANTAGE,
    &super::statussettings::STATUS_SETTINGS,
    &super::statussettings::DOCKER_SOCKETS,
    &super::statussettings::UPTIME_IMPORT,
    &super::notifyevents::NOTIFY_OVERVIEW,
    &super::eventspage::EVENTS,
    &super::notifyevents::EVENT_TYPES,
    &super::sourcespage::SOURCES,
    &super::routespage::ROUTES,
    &super::addonspage::ADD_ONS,
    &super::notifyconfig::NOTIFY_SETTINGS,
    &super::mynotify::MY_NOTIFICATIONS,
    &super::channelspage::CHANNELS,
    &super::subscriberspage::SUBSCRIBERS,
    &super::deliveriespage::DELIVERIES,
    &super::marketplace::MARKETPLACE,
    &super::apiref::API,
    &super::registries::REGISTRIES,
    &super::gitrepos::GIT_REPOSITORIES,
    &super::gitwebhooks::GIT_WEBHOOKS,
    &super::sharedconfig::SHARED_CONFIGURATION,
    &super::imports::IMPORT,
    &super::wshome::WORKSPACE_HOME,
    &super::wsfolders::FOLDERS,
    &super::wstrash::TRASH_PAGE,
    &super::wssettings::WORKSPACE_SETTINGS,
    &super::apps::APPS,
    &super::aiusage::AI_USAGE,
    &super::pipelines::PIPELINES,
    &super::dependencies::DEPENDENCIES,
    &super::httproutes::HTTP_ROUTES,
    &super::versions::VERSIONS,
    &super::resources::RESOURCES,
    &super::activity::ACTIVITY,
    &super::ingestion::INGESTION,
    &super::telemetry::TELEMETRY_STORAGE,
    &super::correlations::CORRELATIONS,
    &super::snapshots::SNAPSHOTS,
    &super::websites::WEBSITES,
    &super::sitereleases::SITE_RELEASES,
    &super::sitereport::SITE_REPORT,
    &super::siteassets::ASSETS,
    &super::sitechanges::CHANGES,
    &super::webapps::WEB_APPS,
    &super::embedpolicy::EMBED_POLICY,
];

static CURRENT: AtomicUsize = AtomicUsize::new(0);

/// The page the sidebar chose last.
pub fn current() -> &'static Spec {
    PAGES.get(CURRENT.load(Ordering::Relaxed)).copied().unwrap_or(PAGES[0])
}

pub fn choose(index: usize) {
    // Another page closes an open event and clears the Events filters.
    if index != CURRENT.load(Ordering::Relaxed) {
        super::eventspage::reset();
        super::sourcespage::reset();
        super::routespage::reset();
        super::notifyconfig::reset();
        super::subscriberspage::reset();
        super::software::reset();
        super::fail2ban::reset();
        super::identity::reset();
        super::account::reset();
        super::compliance::reset();
        super::vulnerabilities::reset();
        super::vulnpolicy::reset();
    }
    CURRENT.store(index.min(PAGES.len() - 1), Ordering::Relaxed);
}

/// The live-update keys the catalog pages follow, each once.
pub fn live_keys() -> Vec<&'static str> {
    let mut keys: Vec<&'static str> = PAGES.iter().map(|p| p.live).filter(|k| !k.is_empty()).collect();
    keys.sort_unstable();
    keys.dedup();
    keys.retain(|k| !crate::pages::LIVE_KEYS.contains(k));
    keys
}

pub fn index_of(slug: &str) -> Option<usize> {
    let slug = slug.split([':', '+', '~']).next().unwrap_or(slug);
    PAGES.iter().position(|p| p.slug == slug)
}

fn tab_of(spec: &'static Spec, tab: i32) -> &'static Tab {
    spec.tabs.get(tab.max(0) as usize).unwrap_or(&spec.tabs[0])
}

/// What a catalog page loaded: one tab's items.
pub struct Page {
    pub spec: &'static Spec,
    pub tab: i32,
    pub items: Vec<Value>,
    /// Set when the tab is for administrators and you are not one.
    pub refused: bool,
    /// The Automation workspace shown, for a page that reads one.
    pub workspace: String,
    /// The answer for the page's chart, when it has one.
    pub chart: Option<Value>,
}

impl Page {
    pub fn len(&self) -> usize {
        self.items.len()
    }
}

// ---- Reading -----------------------------------------------------------------

/// Field names that hold secrets: matched in lowercase, anywhere in the name.
const SECRET_PARTS: [&str; 9] = ["password", "passwd", "passphrase", "secret", "token", "privatekey", "private_key", "apikey", "credentialvalue"];
/// Field names that hold secrets when they are the whole name.
const SECRET_NAMES: [&str; 9] = ["key", "env", "envs", "variables", "vars", "value", "values", "cookie", "authorization"];
/// Endings that say a field is about a secret, not the secret itself.
const SAFE_ENDINGS: [&str; 10] = ["id", "ids", "at", "count", "prefix", "name", "hint", "expires", "set", "configured"];

fn is_secret(name: &str) -> bool {
    let n = name.to_ascii_lowercase();
    // Flags such as hasSecret say whether one is set.
    if n.starts_with("has") || SAFE_ENDINGS.iter().any(|e| n.ends_with(e) && n.len() > e.len()) {
        return false;
    }
    SECRET_NAMES.contains(&n.as_str()) || SECRET_PARTS.iter().any(|p| n.contains(p))
}

/// Drops every field that holds a secret, at any depth.
pub fn scrub(v: &mut Value) {
    match v {
        Value::Object(o) => {
            o.retain(|k, _| !is_secret(k));
            o.values_mut().for_each(scrub);
        }
        Value::Array(a) => a.iter_mut().for_each(scrub),
        _ => {}
    }
}

/// The list in a response.
pub fn items(mut v: Value, at: &Items) -> Vec<Value> {
    if let Items::Raw(f) = at {
        let mut list = f(v);
        list.iter_mut().for_each(scrub);
        return list;
    }
    scrub(&mut v);
    let list = match at {
        Items::Auto => match v {
            Value::Object(mut o) => o.remove("items").unwrap_or(Value::Null),
            other => other,
        },
        Items::At(pointer) => v.pointer_mut(pointer).map(Value::take).unwrap_or(Value::Null),
        Items::With(f) => return f(v),
        Items::Raw(_) => Value::Null,
    };
    match list {
        Value::Array(a) => a,
        _ => vec![],
    }
}

/// Automation workspaces: their ids and names, and the one chosen.
static WORKSPACES: Mutex<(Vec<(String, String)>, String)> = Mutex::new((Vec::new(), String::new()));

/// Whether a tab reads one Automation workspace (`{workspace}` in its path
/// or query).
fn scoped(t: &Tab) -> bool {
    t.path.contains(WS) || t.query.iter().any(|q| q.1 == WS)
}

const WS: &str = "{workspace}";

/// The chosen workspace, loading the list the first time: the one chosen
/// before, else the default one, else the first.
async fn workspace(client: &Client) -> wemanageit::Result<Option<(String, String)>> {
    let known = WORKSPACES.lock().map(|w| w.0.is_empty()).unwrap_or(true);
    if known {
        let list = items(client.call("GET", "/api/workspaces", &[], None).await?, &Items::Auto);
        let default = list.iter().find(|w| w["default"].as_bool() == Some(true)).map(|w| s(w, "id").into_owned());
        if let Ok(mut w) = WORKSPACES.lock() {
            w.0 = list.iter().map(|x| (s(x, "id").into_owned(), first(x, &["name", "id"]).into_owned())).collect();
            if w.1.is_empty() || !w.0.iter().any(|(id, _)| *id == w.1) {
                w.1 = default.or_else(|| w.0.first().map(|x| x.0.clone())).unwrap_or_default();
            }
        }
    }
    Ok(WORKSPACES.lock().ok().and_then(|w| w.0.iter().find(|(id, _)| *id == w.1).cloned()))
}

/// Whether the workspaces have been read since signing in.
pub(crate) fn workspaces_loaded() -> bool {
    WORKSPACES.lock().map(|w| !w.0.is_empty()).unwrap_or(false)
}

/// Reads the workspaces for the sidebar's picker, keeping the choice.
pub(crate) async fn load_workspaces(client: &Client) -> wemanageit::Result<()> {
    workspace(client).await.map(|_| ())
}

/// The chosen workspace's id, or "" before the list has loaded.
pub(crate) fn workspace_id() -> String {
    WORKSPACES.lock().map(|w| w.1.clone()).unwrap_or_default()
}

/// The sidebar's Automation workspace picker: the workspaces' names and
/// the chosen one, or nothing outside Automation.
pub fn picker(st: &AppState, on: bool) {
    // The Websites area has the Website picker in the same place.
    if !on && st.get_nav_area() == "Websites" {
        super::sitecommon::picker(st);
        return;
    }
    st.set_nav_picker_label("Automation workspace".into());
    let (names, at) = WORKSPACES
        .lock()
        .map(|w| {
            let names: Vec<slint::SharedString> = w.0.iter().map(|(_, n)| n.as_str().into()).collect();
            let at = w.0.iter().position(|(id, _)| *id == w.1).map_or(-1, |i| i as i32);
            (names, at)
        })
        .unwrap_or_default();
    let names = if on { names } else { vec![] };
    st.set_nav_workspaces(slint::ModelRc::new(slint::VecModel::from(names)));
    st.set_nav_workspace(if on { at } else { -1 });
}

/// Chooses the workspace at this place in the picker.
pub fn choose_workspace(i: usize) -> bool {
    let Ok(mut w) = WORKSPACES.lock() else { return false };
    let Some((id, _)) = w.0.get(i).cloned() else { return false };
    let changed = w.1 != id;
    w.1 = id;
    changed
}

/// Forgets the workspaces, when signing in elsewhere.
pub fn forget_workspaces() {
    if let Ok(mut w) = WORKSPACES.lock() {
        w.0.clear();
    }
    super::sitecommon::forget();
}

pub async fn fetch(client: &Client, tab: i32, admin: bool) -> wemanageit::Result<Page> {
    let spec = current();
    let t = tab_of(spec, tab);
    if t.admin && !admin {
        return Ok(Page { spec, tab, items: vec![], refused: true, workspace: String::new(), chart: None });
    }
    let (path, query, workspace) = if scoped(t) {
        let Some((id, name)) = workspace(client).await? else {
            return Ok(Page { spec, tab, items: vec![], refused: false, workspace: "none".into(), chart: None });
        };
        let query: Vec<(&str, String)> = t.query.iter().map(|(k, v)| (*k, if *v == WS { id.clone() } else { v.to_string() })).collect();
        (t.path.replace(WS, &urlencode(&id)), query, name)
    } else {
        let from = |v: &str| if v == "{from}" { super::chart::range().1.to_string() } else { v.to_string() };
        (t.path.to_string(), t.query.iter().map(|(k, v)| (*k, from(v))).collect(), String::new())
    };
    let mut query = query;
    if spec.slug == "activity" {
        query.extend(crate::forms::security::audit_query());
    }
    let query: Vec<(&str, &str)> = query.iter().map(|(k, v)| (*k, v.as_str())).collect();
    let v = match t.body {
        Some(body) => client.call("POST", &path, &query, Some(body())).await?,
        None => client.call("GET", &path, &query, None).await?,
    };
    // The page's chart: its answer, or Core's error as the chart's note.
    let chart = match t.chart.as_ref().filter(|c| !c.side).and_then(|c| (c.request)(&Value::Null)) {
        Some(r) => Some(client.call(r.method, &r.path, &[], r.body).await.unwrap_or_else(|e| serde_json::json!({ "chartError": e.to_string() }))),
        // A panel page's other answers.
        None if spec.slug == "incidents-overview" => Some(super::incoverview::extra(client, admin).await),
        None if spec.slug == "alerts" => Some(super::alertspage::extra(client, admin).await),
        None if spec.slug == "notify-overview" => Some(super::notifyboard::extra(client, admin).await),
        None if spec.slug == "my-notifications" => Some(super::mynotify::extra(client).await),
        None if spec.slug == "channels" => Some(super::channelspage::extra(client).await),
        None if spec.slug == "notify-events" => Some(super::eventspage::extra(client).await),
        None if spec.slug == "notify-sources" => Some(super::sourcespage::extra(client).await),
        None if spec.slug == "notify-routes" => Some(super::routespage::extra(client).await),
        None if spec.slug == "notify-add-ons" => Some(super::addonspage::extra(client, admin).await),
        None if spec.slug == "subscribers" => Some(super::subscriberspage::extra(client, admin).await),
        None if spec.slug == "fail2ban" => Some(super::fail2ban::extra(client, admin).await),
        None if spec.slug == "identity" => Some(super::identity::extra(client, admin, tab).await),
        None if spec.slug == "account" => Some(super::account::extra(client).await),
        None if spec.slug == "compliance" => Some(super::compliance::extra(client, tab).await),
        None if spec.slug == "checkouts" => Some(super::checkouts::extra(client).await),
        None if spec.slug == "builds" || spec.slug == "runners" => Some(super::builds::extra(client, spec.slug).await),
        None if spec.slug == "folders" => Some(super::wsfolders::extra(client).await),
        None if spec.slug == "workspace" => Some(super::wshome::extra(client).await),
        None if spec.slug == "workspace-settings" => Some(super::wssettings::extra(client).await),
        None if spec.slug == "storage" => Some(super::storage::extra(client).await),
        None if spec.slug == "connections" => Some(super::connections::extra(client).await),
        None if spec.slug == "datatables" => Some(super::datatables::extra(client).await),
        None if spec.slug == "pipelines" => Some(super::pipelines::extra(client).await),
        None if spec.slug == "traces" => Some(super::traces::extra(client).await),
        None if spec.slug == "metrics" => Some(super::metrics::extra(client).await),
        None if spec.slug == "logs" => Some(super::logs::extra(client).await),
        None if spec.slug == "profiles" => Some(super::profiles::extra(client, tab).await),
        None if spec.slug == "datasources" => Some(super::datasources::extra(client).await),
        None if spec.slug == "telemetry-storage" => Some(super::telemetry::extra(client).await),
        None if spec.slug == "shares" => Some(super::shares::extra(client).await),
        None if spec.slug == "share-users" => Some(super::shareusers::extra(client).await),
        None if spec.slug == "protocols" => Some(super::protocols::extra(client).await),
        None if spec.slug == "file-connections" => Some(super::fileconnections::extra(client).await),
        None if spec.slug == "web-apps" => Some(super::webapps::extra(client).await),
        None if spec.slug == "embed-policy" => Some(super::embedpolicy::extra(client).await),
        None if spec.slug == "site-assets" => Some(super::siteassets::extra(client).await),
        None if spec.slug == "site-changes" => Some(super::sitechanges::extra(client).await),
        None if spec.slug == "sites" => Some(super::websites::extra(client).await),
        None if spec.slug == "site-releases" => Some(super::sitereleases::extra(client).await),
        None if spec.slug == "site-report" => Some(super::sitereport::extra(client).await),
        None if spec.slug == "silences" => Some(super::silences::extra(client).await),
        None if spec.slug == "rules" => Some(super::rules::extra(client).await),
        None if spec.slug == "slos" => Some(super::slos::extra(client).await),
        None if spec.slug == "ingestion" => Some(super::ingestion::extra(client).await),
        None if spec.slug == "correlations" => Some(super::correlations::extra(client).await),
        None if spec.slug == "trash" => Some(super::wstrash::extra(client).await),
        None if spec.slug == "delivery" => Some(super::delivery::extra(client).await),
        None if spec.slug == "promotions" => Some(super::promotions::extra(client).await),
        None if spec.slug == "versions" => Some(super::versions::extra(client).await),
        None if spec.slug == "http-routes" => Some(super::httproutes::extra(client).await),
        None if spec.slug == "dependencies" => Some(super::dependencies::extra(client).await),
        None if spec.slug == "apps" => Some(super::apps::extra(client).await),
        None if spec.slug == "runbooks" => Some(super::runbooks::extra(client).await),
        None if spec.slug == "schedules" => Some(super::schedules::extra(client).await),
        None if spec.slug == "workers" => Some(super::workers::extra(client).await),
        None if spec.slug == "gitops" || spec.slug == "syncs" => Some(super::gitops::extra(client, spec.slug).await),
        None if spec.slug == "procedures" => Some(super::procedures::extra(client).await),
        None if spec.slug == "triggers" => Some(super::triggers::extra(client).await),
        None if spec.slug == "vulnerabilities" => {
            Some(super::vulnerabilities::extra(client, tab, &items(v.clone(), &t.items).first().cloned().unwrap_or_default()).await)
        }
        None => None,
    };
    Ok(Page { spec, tab, items: items(v, &t.items), refused: false, workspace, chart })
}

// ---- Field helpers ------------------------------------------------------------

/// A string field (numbers and booleans as text), or "".
pub fn s<'a>(v: &'a Value, key: &str) -> std::borrow::Cow<'a, str> {
    match v.get(key) {
        Some(Value::String(x)) => x.as_str().into(),
        Some(Value::Number(x)) => x.to_string().into(),
        Some(Value::Bool(x)) => x.to_string().into(),
        _ => "".into(),
    }
}

/// The first non-empty of several string fields.
pub fn first<'a>(v: &'a Value, keys: &[&str]) -> std::borrow::Cow<'a, str> {
    keys.iter().map(|k| s(v, k)).find(|x| !x.is_empty()).unwrap_or_default()
}

pub fn n(v: &Value, key: &str) -> i64 {
    v.get(key).and_then(|x| x.as_i64().or_else(|| x.as_f64().map(|f| f as i64))).unwrap_or(0)
}

/// A list field (empty when missing or null).
pub fn list<'a>(v: &'a Value, key: &str) -> &'a [Value] {
    v.get(key).and_then(Value::as_array).map(Vec::as_slice).unwrap_or(&[])
}

/// A list of strings joined with commas.
pub fn joined(v: &Value, key: &str) -> String {
    list(v, key).iter().filter_map(Value::as_str).collect::<Vec<_>>().join(", ")
}

/// A time field as `Today 03:00`, or `fallback` when it is empty.
pub fn time(v: &Value, key: &str, now: i64, fallback: &str) -> String {
    let t = s(v, key);
    if t.is_empty() || t.starts_with("0001-") {
        fallback.into()
    } else {
        super::when(&t, now)
    }
}

/// A state word as a Title Case tag and its tone (1 good, 2 warning, 3 bad,
/// 4 accent).
pub fn tag(state: &str) -> (String, i32) {
    let k = state.to_ascii_lowercase().replace(['_', '-'], " ");
    let tone = match k.as_str() {
        "" => 0,
        "ok" | "active" | "enabled" | "succeeded" | "success" | "healthy" | "compliant" | "pass" | "passed" | "online" | "approved" | "fixed" | "resolved"
        | "synced" | "in sync" | "idle" | "ready" | "connected" | "current" | "up" => 1,
        "pending" | "warning" | "warn" | "medium" | "degraded" | "expiring" | "paused" | "disabled" | "stale" | "waiting" | "requested" | "unknown"
        | "drifted" | "out of sync" | "outdated" | "skipped" => 2,
        "failed" | "failure" | "error" | "critical" | "high" | "down" | "banned" | "expired" | "denied" | "rejected" | "fail" | "non compliant"
        | "noncompliant" | "offline" | "revoked" | "firing" => 3,
        "running" | "queued" | "new" | "open" | "in progress" | "syncing" | "building" => 4,
        _ => 0,
    };
    (crate::rows::title_case(&k), tone)
}

pub fn tag_cell(state: &str, sub: impl Into<SharedString>) -> TableCell {
    let (t, tone) = tag(state);
    cell(if t.is_empty() { "—".to_string() } else { t }, sub, tone)
}

pub fn stat(label: &str, value: impl ToString, detail: &str, tone: i32) -> Stat {
    Stat { label: label.into(), value: value.to_string().into(), detail: detail.into(), tone }
}

/// `1 server` / `3 servers`.
pub fn plural(n: usize, word: &str) -> String {
    format!("{n} {word}{}", if n == 1 { "" } else { "s" })
}

/// A path with an item's field in place of `{}`.
pub fn with_id(template: &str, v: &Value, key: &str) -> Option<String> {
    let id = s(v, key);
    (!id.is_empty()).then(|| template.replace("{}", &urlencode(&id)))
}

/// A detail template's GET paths: one, or several named ones joined with
/// ` + ` (`grants=/api/x/{id}/grants + links=/api/x/{id}/links`).
fn detail_paths(template: &str, id: &str, ws: &str) -> Vec<(Option<String>, String)> {
    let fill = |p: &str| p.replace("{id}", &urlencode(id)).replace(WS, &urlencode(ws));
    template
        .split(" + ")
        .map(|p| match p.split_once('=') {
            Some((name, path)) if path.starts_with('/') && !name.contains('/') => (Some(name.to_string()), fill(path)),
            _ => (None, fill(p)),
        })
        .collect()
}

pub fn urlencode(x: &str) -> String {
    x.bytes()
        .map(|c| match c {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'_' | b'.' | b'~' => (c as char).to_string(),
            _ => format!("%{c:02X}"),
        })
        .collect()
}

/// An execution's state with when it started (and who ran it), or Never.
pub fn run_cell(r: &Value, now: i64, by: &str) -> TableCell {
    if !r.is_object() {
        return cell("Never", "", 0);
    }
    let at = time(r, if s(r, "startedAt").is_empty() { "createdAt" } else { "startedAt" }, now, "");
    tag_cell(&s(r, "state"), if by.is_empty() || at.is_empty() { at } else { format!("{at} · {by}") })
}

/// Whether an execution is still under way.
pub fn running(r: &Value) -> bool {
    matches!(s(r, "state").as_ref(), "pending" | "running" | "queued" | "waiting")
}

/// Rows of one list field, each drawn by `f`.
pub fn rows_of(v: &Value, key: &str, f: impl Fn(&Value) -> Vec<TableCell>) -> Vec<TableRow> {
    list(v, key).iter().enumerate().map(|(i, x)| row(&i.to_string(), f(x))).collect()
}

/// A side pane of label and value rows.
pub fn facts(title: &str, pairs: &[(&str, String)], text: String) -> Side {
    Side {
        title: title.into(),
        columns: vec![("", 140.0), ("", 260.0)],
        rows: pairs
            .iter()
            .filter(|(_, v)| !v.is_empty())
            .enumerate()
            .map(|(i, (k, v))| row(&i.to_string(), vec![cell(*k, "", 0), cell(v.as_str(), "", 0)]))
            .collect(),
        empty: String::new(),
        text,
        buttons: vec![],
    }
}

// ---- The page ------------------------------------------------------------------

pub fn columns_of(tab: i32) -> ModelRc<TableColumn> {
    columns(tab_of(current(), tab).columns)
}

pub fn empty(tab: i32) -> &'static str {
    tab_of(current(), tab).empty
}

pub fn setup(s: &AppState, tab: i32) {
    let t = tab_of(current(), tab);
    s.set_top_chart(Default::default());
    s.set_side_chart(Default::default());
    s.set_list_side_width(420.0);
    s.set_list_side_title("Choose a row".into());
    s.set_list_side_columns(columns(&[("", 140.0), ("", 260.0)]));
    s.set_list_side_empty("Choose a row to see more.".into());
    let bar: Vec<ActionItem> = t.toolbar.iter().filter_map(|id| t.acts.iter().find(|a| a.id == *id)).map(|a| row_button(a.id, a.label, a.primary)).collect();
    let in_cards = crate::forms::look(current().slug, tab).is_some_and(|l| l.buttons);
    super::toolbar(s, if in_cards { vec![] } else { bar });
    s.set_list_hint(current().hint.into());
    s.set_empty_title(SharedString::new());
    let look = crate::forms::look(current().slug, tab);
    s.set_list_cards(look.is_some_and(|l| l.cards));
    s.set_list_card_per_row(look.map_or(0, |l| l.per_row));
    s.set_list_card_width(look.map_or(0.0, |l| l.card_width));
    s.set_list_flat(look.is_some_and(|l| l.flat));
    s.set_list_side_off(look.is_some_and(|l| l.side_off));
    s.set_list_tabs_side(look.is_some_and(|l| l.tabs_side));
    // An open form that is the page (7, the Alert Rule editor) keeps its place.
    if !(s.get_form_open() && s.get_form_place() == 7) {
        s.set_form_place(look.map_or(0, |l| l.place));
    }
    // Pages that follow the web show a filter only where the web has one.
    s.set_list_filter_off(look.is_some_and(|l| l.filter.is_none()));
    if let Some(p) = look.and_then(|l| l.filter) {
        s.set_list_filter_placeholder(p.into());
    }
    s.set_list_card_buttons(ModelRc::default());
    let side = look.and_then(|l| l.side).unwrap_or_default();
    s.set_side_empty_title(side.0.into());
    s.set_side_empty_text(side.1.into());
    if crate::panels::is_catalog(current().slug) {
        crate::panels::frame(s);
    }
}

pub fn rows(s: &AppState, p: &Page, keep: &dyn Fn(String) -> bool, visible: &mut Vec<usize>, table: &mut Vec<TableRow>) {
    // The workspaces are known once a page has read them.
    picker(s, s.get_nav_area() == "Automation");
    // The Marketplace draws its own Discover and lists (market.rs).
    if p.spec.slug == "marketplace" && super::market::draw(s, p) {
        return;
    }
    // Pages that follow the web's own layout draw as panels.
    if crate::panels::catalog(s, p) {
        return;
    }
    let t = tab_of(p.spec, p.tab);
    let n = now();
    s.set_stats(model(t.stats.map(|f| f(&p.items)).unwrap_or_default()));
    if p.refused {
        s.set_list_empty("This tab is for administrators.".into());
    }
    let mut head = vec![];
    match p.workspace.as_str() {
        "" => {}
        "none" => s.set_list_empty("You are in no Automation workspace yet.".into()),
        // Chosen in the sidebar's Automation workspace picker, as the web's.
        _ => {}
    }
    if ranged(p.spec) {
        head.push(button("cat-range", &format!("Range: {} ›", super::chart::range().0), false));
    }
    // The web's add button, and its empty panel.
    let look = crate::forms::look(p.spec.slug, p.tab);
    if let Some((id, label)) = look.and_then(|l| l.add) {
        head.push(button(id, &format!("+  {label}"), true));
    }
    if p.spec.slug == "activity" {
        head.push(button("act-refresh", "Refresh Activity", false));
        head.push(button("act-verify", "Verify Chain", false));
    }
    match look.and_then(|l| l.empty.map(|e| (e, l.add))) {
        Some(((title, text), add)) if p.items.is_empty() && !p.refused => {
            s.set_empty_title(title.into());
            s.set_empty_text(text.into());
            s.set_empty_action(add.map(|(id, label)| button(id, label, true)).unwrap_or_default());
        }
        _ => s.set_empty_title(SharedString::new()),
    }
    if !head.is_empty() {
        super::header(s, head);
    }
    s.set_top_chart(match (p.chart.as_ref(), t.chart.as_ref()) {
        (Some(r), Some(c)) => chart_data(&drawn(c, r, &Value::Null), false),
        _ => Default::default(),
    });
    let mut cards = vec![];
    let mut labels: Option<Vec<&'static str>> = None;
    for (i, item) in p.items.iter().enumerate() {
        let cells = match look.and_then(|l| l.card) {
            Some(card) => {
                let lines = card(item, n);
                if labels.is_none() {
                    labels = Some(lines.iter().map(|(l, _)| *l).collect());
                }
                lines.into_iter().map(|(_, c)| c).collect()
            }
            None => (t.cells)(item, n),
        };
        let text = cells.iter().map(|c| format!("{} {}", c.text, c.sub)).collect::<Vec<_>>().join(" ");
        if !keep(text) {
            continue;
        }
        visible.push(i);
        if look.is_some_and(|l| l.buttons) {
            cards.push(card_buttons(t, item, n));
        }
        let id = first(item, &["id", "uid", "name"]).into_owned();
        table.push(row(if id.is_empty() { i.to_string() } else { id }.as_str(), cells));
    }
    if look.is_some_and(|l| l.buttons) {
        s.set_list_card_buttons(model(cards));
    }
    // A card's labels stand in for the table's column titles.
    if let Some(labels) = labels {
        let cols: Vec<(&str, f32)> = labels.iter().map(|l| (*l, 100.0)).collect();
        s.set_list_columns(columns(&cols));
    } else if look.is_some_and(|l| l.bare) {
        let cols: Vec<(&str, f32)> = t.columns.iter().map(|(_, w)| ("", *w)).collect();
        s.set_list_columns(columns(&cols));
    }
}

/// A card's own buttons: the row's side buttons, then the toolbar's.
fn card_buttons(t: &Tab, item: &Value, n: i64) -> crate::CardButtons {
    let side = (t.side)(item, n);
    let mut ids: Vec<&str> = side.buttons.clone();
    for id in t.toolbar {
        if !ids.contains(id) {
            ids.push(id);
        }
    }
    let items: Vec<ActionItem> = ids.iter().filter_map(|id| t.acts.iter().find(|a| a.id == *id)).map(|a| button(a.id, a.label, a.primary)).collect();
    crate::CardButtons { items: model(items), ..Default::default() }
}

/// Whether a page reads the chosen time range.
fn ranged(spec: &Spec) -> bool {
    spec.tabs.iter().any(|t| t.body.is_some() || t.chart.as_ref().is_some_and(|c| c.ranged))
}

/// A chart's answer drawn, or the error Core sent in its place.
fn chart_data(p: &Plot, side: bool) -> crate::ChartData {
    super::chart::data(p, if side { 0.3 } else { 0.08 })
}

/// The chart a row's answer draws: its error when the request failed.
fn drawn(c: &Chart, answer: &Value, item: &Value) -> Plot {
    match answer["chartError"].as_str() {
        Some(e) => Plot { title: String::new(), note: e.to_string(), ..Default::default() },
        None => (c.draw)(answer, item),
    }
}

/// The side chart while its answer is on the way.
fn loading() -> crate::ChartData {
    crate::ChartData { note: "Loading the chart…".into(), ..Default::default() }
}

/// A row with its fetched detail: the detail's fields over the row's, or a
/// list as `detail`.
pub fn merged(item: &Value, detail: Value) -> Value {
    let mut out = item.clone();
    match (out.as_object_mut(), detail) {
        (Some(o), Value::Object(d)) => o.extend(d),
        (Some(o), other) => {
            o.insert("detail".into(), other);
        }
        _ => {}
    }
    out
}

/// Draws a side pane.
pub fn show_side(s: &AppState, t: &Tab, side: Side) {
    s.set_list_side_title(side.title.into());
    s.set_list_side_columns(columns(&side.columns));
    // A side row with a button names the act it runs as its id.
    s.set_list_side_button_width(if side.rows.iter().any(|r| !r.button.is_empty()) { 96.0 } else { 0.0 });
    s.set_list_side_rows(crate::rows::model(side.rows));
    s.set_list_side_empty(if side.empty.is_empty() { "Nothing more to show.".into() } else { side.empty.into() });
    s.set_list_side_text(side.text.into());
    let buttons: Vec<ActionItem> = side.buttons.iter().filter_map(|id| t.acts.iter().find(|a| a.id == *id)).map(|a| button(a.id, a.label, a.primary)).collect();
    s.set_list_side_buttons(model(buttons));
}

/// The demo page for a slug (`vulnerabilities`, or `vulnerabilities:1`
/// for its second tab): sample items in place of Core's.
pub fn demo(s: &AppState, which: &str) -> Option<(i32, Ops)> {
    // marketplace~addons, marketplace~addon:<id> or marketplace~<plugin id>
    // open that view or page of the Marketplace.
    let (which, view) = which.split_once('~').unwrap_or((which, ""));
    if which == "marketplace" {
        super::market::demo(view);
    }
    let (slug, mut tab) = which.split_once(':').map_or((which, 0), |(a, b)| (a, b.parse().unwrap_or(0)));
    let index = index_of(slug)?;
    choose(index);
    // notify-events~<id> opens that event.
    if which.starts_with("notify-events") && !view.is_empty() {
        let (id, at) = view.split_once(':').unwrap_or((view, "0"));
        super::eventspage::demo_open(id);
        tab = at.parse().unwrap_or(0);
    }
    // identity~<id> opens that account; identity:<n> a tab.
    // identity~p:<id>:<n> opens a provider on tab n.
    if which.starts_with("identity") && !view.is_empty() {
        if let Some(rest) = view.strip_prefix("t:") {
            // identity~t:<n> opens tab n.
            tab = rest.parse().unwrap_or(0);
        } else if let Some(rest) = view.strip_prefix("r:") {
            // identity~r:<id> opens an access review.
            tab = 7;
            super::idreviews::demo_open(rest);
        } else if let Some(rest) = view.strip_prefix("w:") {
            // identity~w:<query>[/result] opens Who Can Access so.
            tab = 12;
            super::idinspect::demo_state(rest);
        } else if let Some(rest) = view.strip_prefix("m:") {
            // identity~m:<history|test|cond> opens Role Mappings so.
            tab = 5;
            super::idmappings::demo_state(rest);
        } else if let Some(rest) = view.strip_prefix("a:") {
            // identity~a:<n> opens Groups & Permissions on its tab n.
            tab = 2;
            super::idaccess::demo_tab(rest);
        } else if let Some(rest) = view.strip_prefix("p:") {
            let (id, at) = rest.split_once(":").unwrap_or((rest, "0"));
            tab = at.parse().unwrap_or(0);
            super::idprovider::demo_open(id, tab);
        } else {
            super::identity::demo_open(view);
        }
    }
    // compliance~t:<n> opens tab n; compliance~tick ticks two findings.
    if which.starts_with("compliance") && !view.is_empty() {
        if view == "tick" {
            tab = 1;
            super::compliance::demo_tick();
        } else if let Some(rest) = view.strip_prefix("t:") {
            tab = rest.parse().unwrap_or(0);
        }
    }
    // vulnerabilities~t:<n> opens tab n.
    if which.starts_with("vulnerabilities") {
        if let Some(rest) = view.strip_prefix("t:") {
            tab = rest.parse().unwrap_or(0);
        }
    }
    // software~<name> opens that package.
    if which == "software" && !view.is_empty() {
        super::software::demo_open(view);
    }
    // subscribers~<id> opens that subscriber.
    if which.starts_with("subscribers") && !view.is_empty() {
        let (id, at) = view.split_once(':').unwrap_or((view, "0"));
        super::subscriberspage::demo_open(id);
        tab = at.parse().unwrap_or(0);
    }
    // notify-sources~<id> opens that source.
    if which.starts_with("notify-sources") && !view.is_empty() {
        let (id, at) = view.split_once(':').unwrap_or((view, "0"));
        super::sourcespage::demo_open(id);
        tab = at.parse().unwrap_or(0);
    }
    s.set_catalog_page(index as i32);
    let spec = current();
    let mut sample = (tab_of(spec, tab).demo)();
    let answers: Vec<Value> =
        sample.as_array_mut().map(|a| a.iter_mut().map(|x| x.get_mut("chart").map(Value::take).unwrap_or(Value::Null)).collect()).unwrap_or_default();
    scrub(&mut sample);
    if let Some(a) = sample.as_array_mut() {
        for (x, answer) in a.iter_mut().zip(answers).filter(|(_, c)| !c.is_null()) {
            x["chart"] = answer;
        }
    }
    let items = match sample {
        Value::Array(a) => a,
        _ => vec![],
    };
    let workspace = if scoped(tab_of(spec, tab)) { "Platform".to_string() } else { String::new() };
    let chart = if spec.slug == "incidents-overview" {
        Some(super::incoverview::demo_extra())
    } else if spec.slug == "alerts" {
        Some(super::alertspage::demo_extra())
    } else if spec.slug == "notify-overview" {
        Some(super::notifyboard::demo_extra())
    } else if spec.slug == "my-notifications" {
        Some(super::mynotify::demo_extra())
    } else if spec.slug == "channels" {
        Some(super::channelspage::demo_extra())
    } else if spec.slug == "notify-events" {
        Some(super::eventspage::demo_extra())
    } else if spec.slug == "notify-sources" {
        Some(super::sourcespage::demo_extra())
    } else if spec.slug == "notify-routes" {
        Some(super::routespage::demo_extra())
    } else if spec.slug == "notify-add-ons" {
        Some(super::addonspage::demo_extra())
    } else if spec.slug == "subscribers" {
        Some(super::subscriberspage::demo_extra())
    } else if spec.slug == "fail2ban" {
        Some(super::fail2ban::demo_extra())
    } else if spec.slug == "identity" {
        Some(super::identity::demo_extra())
    } else if spec.slug == "account" {
        Some(super::account::demo_extra())
    } else if spec.slug == "compliance" {
        Some(super::compliance::demo_extra())
    } else if spec.slug == "vulnerabilities" {
        Some(super::vulnerabilities::demo_extra())
    } else if spec.slug == "checkouts" {
        Some(super::checkouts::demo_extra())
    } else if spec.slug == "builds" || spec.slug == "runners" {
        Some(super::builds::demo_extra(spec.slug))
    } else if spec.slug == "folders" {
        Some(super::wsfolders::demo_extra())
    } else if spec.slug == "workspace" {
        Some(super::wshome::demo_extra())
    } else if spec.slug == "workspace-settings" {
        Some(super::wssettings::demo_extra())
    } else if spec.slug == "storage" {
        Some(super::storage::demo_extra())
    } else if spec.slug == "connections" {
        Some(super::connections::demo_extra())
    } else if spec.slug == "datatables" {
        Some(super::datatables::demo_extra())
    } else if spec.slug == "pipelines" {
        Some(super::pipelines::demo_extra())
    } else if spec.slug == "traces" {
        Some(super::traces::demo_extra())
    } else if spec.slug == "metrics" {
        Some(super::metrics::demo_extra())
    } else if spec.slug == "logs" {
        Some(super::logs::demo_extra())
    } else if spec.slug == "profiles" {
        Some(super::profiles::demo_extra(tab))
    } else if spec.slug == "datasources" {
        Some(super::datasources::demo_extra())
    } else if spec.slug == "telemetry-storage" {
        Some(super::telemetry::demo_extra())
    } else if spec.slug == "shares" {
        Some(super::shares::demo_extra())
    } else if spec.slug == "share-users" {
        Some(super::shareusers::demo_extra())
    } else if spec.slug == "protocols" {
        Some(super::protocols::demo_extra())
    } else if spec.slug == "file-connections" {
        Some(super::fileconnections::demo_extra())
    } else if spec.slug == "web-apps" {
        Some(super::webapps::demo_extra())
    } else if spec.slug == "embed-policy" {
        Some(super::embedpolicy::demo_extra())
    } else if spec.slug == "site-assets" {
        Some(super::siteassets::demo_extra())
    } else if spec.slug == "site-changes" {
        Some(super::sitechanges::demo_extra())
    } else if spec.slug == "sites" {
        Some(super::websites::demo_extra())
    } else if spec.slug == "site-releases" {
        Some(super::sitereleases::demo_extra())
    } else if spec.slug == "site-report" {
        Some(super::sitereport::demo_extra())
    } else if spec.slug == "silences" {
        Some(super::silences::demo_extra())
    } else if spec.slug == "rules" {
        Some(super::rules::demo_extra())
    } else if spec.slug == "slos" {
        Some(super::slos::demo_extra())
    } else if spec.slug == "ingestion" {
        Some(super::ingestion::demo_extra())
    } else if spec.slug == "correlations" {
        Some(super::correlations::demo_extra())
    } else if spec.slug == "trash" {
        Some(super::wstrash::demo_extra())
    } else if spec.slug == "delivery" {
        Some(super::delivery::demo_extra())
    } else if spec.slug == "promotions" {
        Some(super::promotions::demo_extra())
    } else if spec.slug == "versions" {
        Some(super::versions::demo_extra())
    } else if spec.slug == "http-routes" {
        Some(super::httproutes::demo_extra())
    } else if spec.slug == "dependencies" {
        Some(super::dependencies::demo_extra())
    } else if spec.slug == "apps" {
        Some(super::apps::demo_extra())
    } else if spec.slug == "runbooks" {
        Some(super::runbooks::demo_extra())
    } else if spec.slug == "schedules" {
        Some(super::schedules::demo_extra())
    } else if spec.slug == "workers" {
        Some(super::workers::demo_extra())
    } else if spec.slug == "gitops" || spec.slug == "syncs" {
        Some(super::gitops::demo_extra(spec.slug))
    } else if spec.slug == "procedures" {
        Some(super::procedures::demo_extra())
    } else if spec.slug == "triggers" {
        Some(super::triggers::demo_extra())
    } else {
        tab_of(spec, tab).chart.as_ref().filter(|c| !c.side).map(|c| (c.demo)())
    };
    // The sample workspaces fill the sidebar's picker, the first chosen.
    if let Ok(mut w) = WORKSPACES.lock() {
        if w.0.is_empty() {
            let list = super::checkouts::arr(&super::checkouts::demo_data()["/workspaces"]);
            w.0 = list.iter().map(|x| (x["id"].as_str().unwrap_or_default().to_string(), x["name"].as_str().unwrap_or_default().to_string())).collect();
            w.1 = w.0.first().map(|x| x.0.clone()).unwrap_or_default();
        }
    }
    Some((tab, Ops::Catalog(Page { spec, tab, items, refused: false, workspace, chart })))
}

/// The demo's side pane: the first item's.
pub fn demo_side(s: &AppState, ops: &Ops) {
    if let Ops::Catalog(p) = ops {
        let t = tab_of(p.spec, p.tab);
        if let Some(v) = p.items.first() {
            show_side(s, t, (t.side)(v, now()));
            if let Some(c) = t.chart.as_ref().filter(|c| c.side) {
                s.set_side_chart(chart_data(&(c.draw)(&v["chart"], v), true));
            }
        }
    }
}

impl App {
    fn catalog_page<R>(&self, f: impl FnOnce(&Page) -> R) -> Option<R> {
        self.with_ops(|o| match o {
            Ops::Catalog(p) => Some(f(p)),
            _ => None,
        })
        .flatten()
    }

    /// A row was chosen: its side pane, fetching its detail when the tab
    /// has one.
    pub(super) fn catalog_selected(&self, i: usize) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let Some(Some((t, item, edit))) =
            self.catalog_page(|p| p.items.get(i).map(|v| (tab_of(p.spec, p.tab), v.clone(), crate::forms::look(p.spec.slug, p.tab).and_then(|l| l.edit))))
        else {
            return;
        };
        // The web's list and editor: the row opens in its form.
        if let Some(form) = edit {
            crate::forms::open(self, form, Some(&item));
            return;
        }
        let id = first(&item, &["id", "uid", "name"]).into_owned();
        self.ops.borrow_mut().chosen = id.clone();
        let (detail, answer) = {
            let ops = self.ops.borrow();
            (ops.detail.as_ref().filter(|(d, _)| *d == id).map(|(_, v)| v.clone()), ops.chart.as_ref().filter(|(d, _)| *d == id).map(|(_, v)| v.clone()))
        };
        let mut full = match &detail {
            Some(d) => merged(&item, d.clone()),
            None => item.clone(),
        };
        if let (Some(a), Some(o)) = (&answer, full.as_object_mut()) {
            o.insert("chart".into(), a.clone());
        }
        show_side(&s, t, (t.side)(&full, now()));
        let Some(client) = self.client() else { return };
        // Its detail first, when the tab has one; the chart may need it.
        if let (Some(template), None) = (t.detail, &detail) {
            if t.chart.as_ref().is_some_and(|c| c.side) {
                s.set_side_chart(loading());
            }
            let ws = WORKSPACES.lock().map(|w| w.1.clone()).unwrap_or_default();
            let parts = detail_paths(template, &id, &ws);
            self.rt.spawn(async move {
                let got = if let [(None, p)] = parts.as_slice() {
                    client.call("GET", p, &[], None).await
                } else {
                    // Named parts (`grants=/a + links=/b`): each under its name.
                    let mut out = serde_json::Map::new();
                    for (name, p) in &parts {
                        if let Ok(v) = client.call("GET", p, &[], None).await {
                            out.insert(name.clone().unwrap_or_else(|| "detail".into()), v);
                        }
                    }
                    Ok(Value::Object(out))
                };
                crate::on_ui(move |app, _| {
                    if let Ok(mut v) = got {
                        scrub(&mut v);
                        app.ops.borrow_mut().detail = Some((id, v));
                        app.catalog_selected(i);
                    }
                });
            });
            return;
        }
        let Some(c) = t.chart.as_ref().filter(|c| c.side) else { return };
        if let Some(a) = answer {
            s.set_side_chart(chart_data(&drawn(c, &a, &full), true));
            return;
        }
        let Some(r) = (c.request)(&full) else {
            s.set_side_chart(chart_data(&(c.draw)(&Value::Null, &full), true));
            return;
        };
        s.set_side_chart(loading());
        self.rt.spawn(async move {
            let got = client.call(r.method, &r.path, &[], r.body).await;
            crate::on_ui(move |app, _| {
                let v = got.unwrap_or_else(|e| serde_json::json!({ "chartError": e.to_string() }));
                // Only when that row is still the chosen one.
                let still = app.ops.borrow().chosen == id;
                app.ops.borrow_mut().chart = Some((id, v));
                if still {
                    app.catalog_selected(i);
                }
            });
        });
    }

    /// A side row's button: the act its id names, for that row.
    pub(super) fn catalog_side(&self, row: i32) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let Some(r) = usize::try_from(row).ok().and_then(|r| s.get_list_side_rows().row_data(r).map(|x| (r, x))) else { return };
        if r.1.button.is_empty() {
            return;
        }
        let i = usize::try_from(s.get_list_selected()).ok();
        self.ops.borrow_mut().side_row = Some(r.0);
        self.catalog_action(&r.1.id, i);
        self.ops.borrow_mut().side_row = None;
    }

    pub(crate) fn catalog_action(&self, id: &str, i: Option<usize>) -> bool {
        if crate::panels::header(self, current().slug, id) {
            return true;
        }
        if id == "cat-pick" || id == "cat-range" {
            // A workspace is chosen in the sidebar already.
            if id == "cat-range" {
                super::chart::next_range();
            }
            let mut ops = self.ops.borrow_mut();
            ops.detail = None;
            ops.chart = None;
            drop(ops);
            self.load();
            return true;
        }
        let chosen = self.catalog_page(|p| i.and_then(|i| p.items.get(i)).cloned()).flatten();
        if crate::forms::open(self, id, chosen.as_ref()) {
            return true;
        }
        let Some(Some((t, item))) = self.catalog_page(|p| {
            let t = tab_of(p.spec, p.tab);
            t.acts.iter().any(|a| a.id == id).then(|| (t, i.and_then(|i| p.items.get(i)).cloned()))
        }) else {
            return false;
        };
        let Some(act) = t.acts.iter().find(|a| a.id == id) else { return false };
        let Some(mut item) = item else {
            self.summary("Choose a row first.");
            return true;
        };
        // With its detail, when loaded (such as its last run).
        let id_of = first(&item, &["id", "uid", "name"]).into_owned();
        let detail = self.ops.borrow().detail.as_ref().filter(|(d, _)| *d == id_of).map(|(_, v)| v.clone());
        if let Some(d) = detail {
            item = merged(&item, d);
        }
        // Pressed on a side row: which one.
        if let (Some(r), Some(o)) = (self.ops.borrow_mut().side_row.take(), item.as_object_mut()) {
            o.insert("sideRow".into(), r.into());
        }
        let Some(p) = (act.path)(&item) else {
            self.summary("That does not apply to this row.");
            return true;
        };
        if let Some(ask) = act.confirm {
            let key = format!("{id} {p}");
            let mut ops = self.ops.borrow_mut();
            if ops.armed != key {
                ops.armed = key;
                drop(ops);
                self.summary(format!("{ask} Press {} again to confirm.", act.label));
                return true;
            }
            ops.armed.clear();
        }
        if crate::forms::act(self, id, &p) {
            return true;
        }
        self.request(act.method, p, (act.body)(&item), act.done);
        true
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_detail_paths() {
        assert_eq!(detail_paths("/api/a/{id}/runs", "x y", ""), vec![(None, "/api/a/x%20y/runs".to_string())]);
        assert_eq!(
            detail_paths("grants=/api/s/{id}/grants + links=/api/s/{id}/links", "7", ""),
            vec![(Some("grants".into()), "/api/s/7/grants".into()), (Some("links".into()), "/api/s/7/links".into())]
        );
        assert_eq!(detail_paths("/api/jobs?kind=p&resource=procedure:{id}", "1", "")[0].0, None);
    }

    #[test]
    fn scrubs_secrets_at_any_depth() {
        let mut v = serde_json::json!({
            "name": "ci", "password": "hunter2", "tokenPrefix": "wmi_ab", "apiToken": "s3cret", "keyId": "k1",
            "nested": [{"clientSecret": "x", "env": {"A": "b"}, "variables": {"K": "v"}, "secretSet": true, "value": "v"}]
        });
        scrub(&mut v);
        let text = v.to_string();
        for bad in ["hunter2", "s3cret", "\"x\"", "\"b\"", "\"v\""] {
            assert!(!text.contains(bad), "{bad} in {text}");
        }
        assert_eq!((s(&v, "tokenPrefix"), s(&v, "keyId")), ("wmi_ab".into(), "k1".into()));
        assert_eq!(v["nested"][0]["secretSet"].as_bool(), Some(true));
    }

    #[test]
    fn reads_lists_and_tags() {
        assert_eq!(items(serde_json::json!({"items": [1, 2]}), &Items::Auto).len(), 2);
        assert_eq!(items(serde_json::json!({"sessions": [1]}), &Items::At("/sessions")).len(), 1);
        assert_eq!(items(serde_json::json!(null), &Items::Auto).len(), 0);
        assert_eq!(tag("non_compliant"), ("Non Compliant".into(), 3));
        assert_eq!(tag("succeeded"), ("Succeeded".into(), 1));
        assert_eq!(with_id("/api/x/{}/run", &serde_json::json!({"id": "a b"}), "id"), Some("/api/x/a%20b/run".into()));
    }

    #[test]
    fn every_page_has_tabs_and_names() {
        for p in PAGES {
            // Incident Reports picks its unnamed tabs with Group by in the
            // heading, Alerts and Deliveries with their choice of state.
            let hidden = matches!(p.slug, "incident-reports" | "alerts" | "deliveries");
            assert!(p.tabs.len() == p.tab_names.len() || (p.tab_names.is_empty() && (p.tabs.len() == 1 || hidden)), "{}", p.slug);
            for t in p.tabs {
                for id in t.toolbar {
                    assert!(t.acts.iter().any(|a| a.id == *id), "{} {id}", p.slug);
                }
            }
        }
    }

    #[test]
    fn the_sidebar_points_at_the_pages() {
        // Resources left the web's sidebar for the Inventory; search still
        // opens it.
        for p in PAGES.iter().filter(|p| p.slug != "resources") {
            let listed = crate::nav::ITEMS.iter().any(|it| matches!(it.go, crate::nav::Go::Catalog(slug, _) if slug == p.slug));
            assert!(listed, "{} is in no sidebar area", p.title);
        }
    }
}
