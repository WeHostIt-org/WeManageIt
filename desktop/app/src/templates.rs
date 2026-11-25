//! App Templates as the web's page: Deploy (the applications to deploy,
//! with a search and a category), Deployed (self-service deployments with
//! Approve, Reject, Withdraw and Remove), and for administrators Templates
//! and Catalogs. ui/components/templates.slint draws it.
//!
//! The Deploy, Reject, Import and catalog dialogs are the shared form
//! layer's. The template editor (a Compose file or manifests with a grid
//! of parameters) is a rich editor and opens the web's in the app's web
//! view; deleting a template or a catalog is permanent and stays there too.
//! Values typed into the Deploy dialog, secrets included, are sent once and
//! dropped with the dialog.

use std::sync::Mutex;

use serde_json::{json, Value};
use slint::{ModelRc, SharedString, VecModel};
use wemanageit::Client;

use crate::forms::{Field, Form, Kind};
use crate::{App, AppState, TplApp, TplDeployed, TplRow};

/// What the page read.
#[derive(Clone, Default)]
pub struct View {
    pub templates: Vec<Value>,
    pub catalogs: Vec<Value>,
    pub deployments: Vec<Value>,
    pub groups: Vec<Value>,
    pub envs: Vec<Value>,
    pub error: String,
}

/// What the person chose on the page.
#[derive(Clone, Default)]
pub struct Choice {
    pub search: String,
    pub category: String,
    pub source: String,
    /// The deployment whose Remove or Withdraw asks again.
    pub confirm: String,
    pub notice: String,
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

fn set_choice(f: impl FnOnce(&mut Choice)) {
    let mut c = choice();
    f(&mut c);
    if let Ok(mut slot) = CHOICE.lock() {
        *slot = Some(c);
    }
}

/// A fresh page: no search, no notice.
pub fn reset() {
    if let Ok(mut slot) = CHOICE.lock() {
        *slot = None;
    }
}

pub fn set_notice(text: &str) {
    set_choice(|c| c.notice = text.into());
}

fn list(v: wemanageit::Result<Value>) -> Result<Vec<Value>, String> {
    v.map(|x| x.as_array().cloned().unwrap_or_default()).map_err(|e| crate::pages::explain(&e))
}

/// Reads the catalogs, groups and deployments, the environments, and for
/// administrators every template (others get 403 there and see none).
pub async fn fetch(client: &Client) -> View {
    let (catalogs, groups, deployments) = futures_util::future::join3(
        client.call("GET", "/api/templates/catalogs", &[], None),
        client.call("GET", "/api/fleets/groups", &[], None),
        client.call("GET", "/api/templates/deployments", &[], None),
    )
    .await;
    let templates = client.call("GET", "/api/templates", &[], None).await.ok().and_then(|v| v.as_array().cloned()).unwrap_or_default();
    let envs = client.call("GET", "/api/environments", &[], None).await.ok().and_then(|v| v.as_array().cloned()).unwrap_or_default();
    let mut error = String::new();
    let mut take = |r: wemanageit::Result<Value>| match list(r) {
        Ok(v) => v,
        Err(e) => {
            if error.is_empty() {
                error = e;
            }
            vec![]
        }
    };
    let catalogs = take(catalogs);
    let groups = take(groups);
    let deployments = take(deployments);
    View { templates, catalogs, deployments, groups, envs, error }
}

/// The records the web harness serves too (templates-demo.json), with
/// "ago:N" N seconds before `now`.
pub fn demo(now: i64) -> View {
    let raw: Value = serde_json::from_str(include_str!("templates-demo.json")).unwrap_or_default();
    let v = ago(raw, now);
    let envs = json!([
        {"id": "e1", "name": "nas-01", "kind": "docker"},
        {"id": "e2", "name": "media-02", "kind": "docker"}
    ]);
    View {
        templates: v["templates"].as_array().cloned().unwrap_or_default(),
        catalogs: v["catalogs"].as_array().cloned().unwrap_or_default(),
        deployments: v["deployments"].as_array().cloned().unwrap_or_default(),
        groups: serde_json::from_str::<Value>(include_str!("operations/fleets-demo.json"))
            .ok()
            .and_then(|f| f["groups"].as_array().cloned())
            .unwrap_or_default(),
        envs: envs.as_array().cloned().unwrap_or_default(),
        error: String::new(),
    }
}

pub(crate) fn ago(v: Value, now: i64) -> Value {
    match v {
        Value::String(s) if s.starts_with("ago:") => Value::String(crate::infra::iso(now - s[4..].parse::<i64>().unwrap_or(0))),
        // Epoch milliseconds that long ago (a chart frame's time values).
        Value::String(s) if s.starts_with("agoms:") => Value::from((now - s[6..].parse::<i64>().unwrap_or(0)) * 1000),
        Value::Array(a) => Value::Array(a.into_iter().map(|x| ago(x, now)).collect()),
        Value::Object(o) => Value::Object(o.into_iter().map(|(k, x)| (k, ago(x, now))).collect()),
        other => other,
    }
}

fn s<'a>(v: &'a Value, key: &str) -> &'a str {
    v[key].as_str().unwrap_or_default()
}

fn kind_label(kind: &str) -> &'static str {
    if kind == "kubernetes" {
        "Kubernetes"
    } else {
        "Compose"
    }
}

fn source_label(source: &str) -> &'static str {
    match source {
        "builtin" => "Built-in",
        "community" => "Community",
        _ => "Custom",
    }
}

// Lucide's rocket, download and save, before the submit buttons' words.
const ROCKET: &str = "M4.5 16.5c-1.5 1.26-2 5-2 5s3.74-.5 5-2c.71-.84.7-2.13-.09-2.91a2.18 2.18 0 0 0-2.91-.09z M12 15l-3-3a22 22 0 0 1 2-3.95A12.88 12.88 0 0 1 22 2c0 2.72-.78 7.5-6 11a22.35 22.35 0 0 1-4 2z M9 12H4s.55-3.03 2-4c1.62-1.08 5 0 5 0 M12 15v5s3.03-.55 4-2c1.08-1.62 0-5 0-5";
const DOWNLOAD: &str = "M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4 M7 10l5 5 5-5 M12 15V3";
const SAVE: &str = "M15.2 3a2 2 0 0 1 1.4.6l3.8 3.8a2 2 0 0 1 .6 1.4V19a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z M17 21v-7a1 1 0 0 0-1-1H8a1 1 0 0 0-1 1v7 M7 3v4a1 1 0 0 0 1 1h7";

pub const SOURCES: [(&str, &str); 4] = [("", "All sources"), ("builtin", "Built-in"), ("community", "Community"), ("custom", "Custom")];

/// The tabs: administrators see Templates and Catalogs too.
pub fn tabs(admin: bool) -> Vec<&'static str> {
    if admin {
        vec!["Deploy", "Deployed", "Templates", "Catalogs"]
    } else {
        vec!["Deploy", "My Applications"]
    }
}

/// What can be deployed: for administrators every template; for others
/// each template of each catalog they were given.
pub fn offers(v: &View, admin: bool) -> Vec<(Value, Option<Value>)> {
    if admin {
        return v.templates.iter().map(|t| (t.clone(), None)).collect();
    }
    let mut out = vec![];
    for c in &v.catalogs {
        for t in c["templates"].as_array().into_iter().flatten() {
            out.push((t.clone(), Some(c.clone())));
        }
    }
    out
}

/// The offers the search and category leave, with their place in offers().
pub fn shown(v: &View, c: &Choice, admin: bool) -> Vec<(usize, Value, Option<Value>)> {
    let q = c.search.trim().to_lowercase();
    offers(v, admin)
        .into_iter()
        .enumerate()
        .filter(|(_, (t, _))| q.is_empty() || format!("{} {}", s(t, "title"), s(t, "description")).to_lowercase().contains(&q))
        .filter(|(_, (t, _))| c.category.is_empty() || t["categories"].as_array().is_some_and(|a| a.iter().any(|x| x.as_str() == Some(c.category.as_str()))))
        .map(|(i, (t, cat))| (i, t, cat))
        .collect()
}

fn categories(v: &View, admin: bool) -> Vec<String> {
    let mut all: Vec<String> = offers(v, admin)
        .iter()
        .flat_map(|(t, _)| t["categories"].as_array().cloned().unwrap_or_default())
        .filter_map(|x| x.as_str().map(String::from))
        .collect();
    all.sort();
    all.dedup();
    all
}

pub fn shown_templates(v: &View, c: &Choice) -> Vec<Value> {
    v.templates.iter().filter(|t| c.source.is_empty() || s(t, "source") == c.source).cloned().collect()
}

/// The web's state of a deployment: its words and tone (1 good, 2 warning,
/// 3 bad, 0 neutral).
pub fn status(d: &Value) -> (&'static str, i32) {
    let ex = execution(d);
    let running = ex == "pending" || ex == "running";
    match s(d, "state") {
        "pending" => ("Waiting for approval", 2),
        "rejected" => ("Rejected", 3),
        "removed" if running => ("Removing", 2),
        "removed" if ex == "failed" => ("Removal failed", 3),
        "removed" => ("Removed", 0),
        _ if running => ("Deploying", 2),
        _ if ex == "failed" => ("Deployment failed", 3),
        _ if ex == "cancelled" => ("Deployment cancelled", 0),
        _ => ("Deployed", 1),
    }
}

fn execution(d: &Value) -> &str {
    d["execution"].as_str().or_else(|| d["execution"]["state"].as_str()).unwrap_or_default()
}

fn execution_label(state: &str) -> (&'static str, i32) {
    match state {
        "succeeded" => ("Succeeded", 1),
        "failed" => ("Failed", 3),
        "cancelled" => ("Cancelled", 0),
        "running" => ("Running", 2),
        "pending" => ("Queued", 0),
        "skipped" => ("Skipped", 0),
        "" => ("Not deployed", 0),
        _ => ("Unknown", 0),
    }
}

/// Deployments still waiting for an administrator.
pub fn pending(v: &View) -> usize {
    v.deployments.iter().filter(|d| s(d, "state") == "pending").count()
}

fn model<T: Clone + 'static>(v: Vec<T>) -> ModelRc<T> {
    ModelRc::new(VecModel::from(v))
}

fn strings(v: &[String]) -> ModelRc<SharedString> {
    model(v.iter().map(|x| SharedString::from(x.as_str())).collect())
}

/// Fills the page from what was read.
pub fn draw(st: &AppState, v: &View, c: &Choice, admin: bool, offset: i64) {
    st.set_tpl_on(true);
    let tab = st.get_list_tab().max(0);
    let names = tabs(admin);
    let tab = if (tab as usize) < names.len() { tab } else { 0 };
    let live = v.deployments.iter().filter(|d| s(d, "state") != "removed").count();
    let counts = [offers(v, admin).len(), live, v.templates.len(), v.catalogs.len()];
    st.set_list_tabs(ModelRc::default());
    st.set_tpl_tabs(strings(&names.iter().map(|x| x.to_string()).collect::<Vec<_>>()));
    st.set_tpl_counts(strings(&counts[..names.len()].iter().map(|n| n.to_string()).collect::<Vec<_>>()));
    st.set_tpl_tab(tab);
    st.set_tpl_admin(admin);
    st.set_tpl_error(v.error.as_str().into());
    st.set_tpl_notice(c.notice.as_str().into());
    let waiting = pending(v);
    st.set_tpl_pending(if admin && waiting > 0 && tab != 1 {
        if waiting == 1 {
            "1 self-service deployment is waiting for approval.".into()
        } else {
            format!("{waiting} self-service deployments are waiting for approval.").into()
        }
    } else {
        SharedString::new()
    });
    // Deploy.
    let cats = categories(v, admin);
    let mut cat_labels = vec!["All categories".to_string()];
    cat_labels.extend(cats.iter().cloned());
    st.set_tpl_categories(strings(&cat_labels));
    st.set_tpl_category(cats.iter().position(|x| *x == c.category).map(|i| i as i32 + 1).unwrap_or(0));
    st.set_tpl_search(c.search.as_str().into());
    st.set_tpl_no_offers(offers(v, admin).is_empty());
    st.set_tpl_apps(model(
        shown(v, c, admin)
            .iter()
            .map(|(_, t, cat)| {
                let title = s(t, "title");
                let from = cat.as_ref().map(|x| s(x, "name").to_string()).unwrap_or_else(|| source_label(s(t, "source")).to_string());
                let mut meta = format!("{} · {from}", kind_label(s(t, "kind")));
                let tags: Vec<&str> = t["categories"].as_array().into_iter().flatten().filter_map(Value::as_str).collect();
                if !tags.is_empty() {
                    meta = format!("{meta} · {}", tags.join(", "));
                }
                TplApp {
                    initial: title.chars().next().map(|x| x.to_string()).unwrap_or_default().into(),
                    title: title.into(),
                    text: s(t, "description").into(),
                    meta: meta.into(),
                }
            })
            .collect(),
    ));
    // Deployed.
    st.set_tpl_deployed_title(if admin { "Deployed Applications" } else { "My Applications" }.into());
    st.set_tpl_deployed_meta(if waiting > 0 { format!("{waiting} waiting for approval").into() } else { SharedString::new() });
    st.set_tpl_confirming(!c.confirm.is_empty());
    st.set_tpl_deployed(model(
        v.deployments
            .iter()
            .map(|d| {
                let (label, tone) = status(d);
                let ex = execution(d);
                let (exec, exec_tone) = execution_label(ex);
                let state = s(d, "state");
                let open = state == "pending" || state == "active";
                let confirming = open && c.confirm == s(d, "id");
                let remove = match (state, confirming) {
                    ("pending", false) => "Withdraw".to_string(),
                    ("pending", true) => "Withdraw Request".to_string(),
                    ("active", false) => "Remove".to_string(),
                    ("active", true) => format!("Take down {}", s(d, "name")),
                    _ => String::new(),
                };
                let ns = s(d, "namespace");
                TplDeployed {
                    name: s(d, "name").into(),
                    sub: format!("{} · {}", s(d, "templateTitle"), kind_label(s(d, "kind"))).into(),
                    place: s(d, "environment").into(),
                    place_sub: if ns.is_empty() { SharedString::new() } else { format!("namespace {ns}").into() },
                    state: label.into(),
                    tone,
                    exec: if admin && !s(d, "jobId").is_empty() && !ex.is_empty() { exec.into() } else { SharedString::new() },
                    exec_tone,
                    note: s(d, "note").into(),
                    who: s(d, "requestedBy").into(),
                    when: crate::rows::local_time(s(d, "createdAt"), offset).into(),
                    approve: admin && state == "pending",
                    remove: remove.into(),
                    confirming,
                }
            })
            .collect(),
    ));
    // Templates.
    st.set_tpl_sources(strings(&SOURCES.iter().map(|(_, l)| l.to_string()).collect::<Vec<_>>()));
    st.set_tpl_source(SOURCES.iter().position(|(x, _)| *x == c.source).unwrap_or(0) as i32);
    st.set_tpl_templates(model(
        shown_templates(v, c)
            .iter()
            .map(|t| {
                let by = s(t, "updatedBy");
                TplRow {
                    title: s(t, "title").into(),
                    sub: s(t, "description").into(),
                    b: kind_label(s(t, "kind")).into(),
                    c: source_label(s(t, "source")).into(),
                    c_sub: if by.is_empty() { SharedString::new() } else { format!("{by} · {}", crate::rows::local_time(s(t, "updatedAt"), offset)).into() },
                    d: t["parameters"].as_array().map_or(0, Vec::len).to_string().into(),
                    tone: 0,
                }
            })
            .collect(),
    ));
    // Catalogs.
    st.set_tpl_catalogs(model(
        v.catalogs
            .iter()
            .map(|cat| {
                let titles: Vec<String> = cat["entries"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .map(|e| {
                        v.templates.iter().find(|t| t["id"] == e["templateId"]).map(|t| s(t, "title").to_string()).unwrap_or_else(|| "missing template".into())
                    })
                    .collect();
                let groups: Vec<String> = cat["groupIds"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .map(|g| v.groups.iter().find(|x| x["id"] == *g).map(|x| s(x, "name").to_string()).unwrap_or_else(|| "unknown group".into()))
                    .collect();
                let published = cat["published"].as_bool() == Some(true);
                TplRow {
                    title: s(cat, "name").into(),
                    sub: s(cat, "description").into(),
                    b: if titles.is_empty() { "—".into() } else { titles.join(", ").into() },
                    c: if groups.is_empty() { "Any group the person operates".into() } else { groups.join(", ").into() },
                    c_sub: SharedString::new(),
                    d: if published { "Published" } else { "Draft" }.into(),
                    tone: if published { 1 } else { 0 },
                }
            })
            .collect(),
    ));
}

pub fn clear(st: &AppState) {
    st.set_tpl_on(false);
}

/// The environments a template can go to: for administrators all of
/// them, for others those of the groups they operate (and of the
/// catalog's groups, when it names some); then only clusters for a
/// Kubernetes template and only Docker for a Compose one.
pub fn targets(v: &View, t: &Value, catalog: Option<&Value>, admin: bool) -> Vec<Value> {
    let kube = s(t, "kind") == "kubernetes";
    let allowed = |e: &Value| -> bool {
        if admin {
            return true;
        }
        let only: Vec<&Value> = catalog.and_then(|c| c["groupIds"].as_array()).map(|a| a.iter().collect()).unwrap_or_default();
        v.groups.iter().any(|g| {
            let role = s(g, "role");
            (role == "admin" || role == "operator")
                && (only.is_empty() || only.contains(&&g["id"]))
                && g["members"].as_array().is_some_and(|m| m.iter().any(|x| x["id"] == e["id"] || *x == e["id"]))
        })
    };
    v.envs.iter().filter(|e| allowed(e) && (s(e, "kind") == "kubernetes") == kube).cloned().collect()
}

/// The name the web suggests: the template's, without "community-", with
/// anything but lowercase letters, digits and dashes made a dash.
pub fn default_name(name: &str) -> String {
    let base = name.strip_prefix("community-").unwrap_or(name);
    base.chars().map(|c| if c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-' { c } else { '-' }).take(40).collect()
}

fn valid_name(x: &str) -> bool {
    !x.is_empty() && x.chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-')
}

/// Deploy a template, as the web's dialog: where, the name, a namespace
/// for Kubernetes, then its Settings. Predefined values show (a secret as
/// dots) and are not sent.
pub fn deploy_form(t: &Value, catalog: Option<&Value>, envs: &[Value], admin: bool) -> Form {
    let kube = s(t, "kind") == "kubernetes";
    let mut fields = vec![];
    let note = s(t, "note");
    if envs.is_empty() {
        fields.push(Field::new("", "", Kind::Note).hint(if kube {
            "No Kubernetes cluster is available to you for this catalog."
        } else {
            "No Docker environment is available to you for this catalog."
        }));
    } else {
        fields.push(
            Field::new("environmentId", "Environment", Kind::Select(envs.iter().map(|e| (s(e, "id").to_string(), s(e, "name").to_string())).collect())).half(),
        );
        let mut name =
            Field::text("name", if kube { "Application name" } else { "Stack name" }).required().hint("Lowercase letters, digits and dashes.").half();
        name.value = default_name(s(t, "name"));
        name.valid = Some((valid_name, "Use lowercase letters, digits and dashes."));
        fields.push(name);
        if kube {
            let mut ns = Field::text("namespace", "Namespace").hint("Created when missing. Defaults to the application name.").half();
            ns.placeholder = default_name(s(t, "name"));
            fields.push(ns);
        }
    }
    let params: Vec<Value> = t["parameters"].as_array().cloned().unwrap_or_default();
    let first = fields.len() + 1;
    if !params.is_empty() && !envs.is_empty() {
        fields.push(Field::new("", "Settings", Kind::Note));
        for p in &params {
            let label = if s(p, "label").is_empty() { s(p, "name") } else { s(p, "label") };
            let default = s(p, "default");
            let required = p["required"].as_bool() == Some(true);
            let mut f = if p["preset"].as_bool() == Some(true) {
                let mut f = Field::text("", label).hint("Set by your administrator.");
                f.value = if default.is_empty() { "••••••".into() } else { default.into() };
                f.disabled = true;
                f
            } else {
                match s(p, "type") {
                    "select" => {
                        let mut opts: Vec<(String, String)> = if required { vec![] } else { vec![(String::new(), "—".into())] };
                        opts.extend(p["options"].as_array().into_iter().flatten().map(|o| {
                            let v = s(o, "value");
                            (v.to_string(), if s(o, "label").is_empty() { v.to_string() } else { s(o, "label").to_string() })
                        }));
                        let mut f = Field::new("", label, Kind::Select(opts)).hint(s(p, "description"));
                        f.choose(default);
                        f
                    }
                    "boolean" => {
                        let mut f = Field::new("", label, Kind::Check);
                        f.on = default == "true";
                        f
                    }
                    kind => {
                        let mut f = Field::new("", label, if kind == "password" { Kind::Secret } else { Kind::Text }).hint(s(p, "description"));
                        f.value = default.into();
                        f
                    }
                }
            };
            f.required = required && !f.disabled;
            fields.push(f);
        }
    }
    let title = s(t, "title");
    let mut f = Form::new("tpl-deploy", &format!("Deploy {title}"), "POST", "/api/templates/deploy", fields);
    f.intro = note.into();
    f.editing = false;
    f.wide = true;
    f.submit = "Deploy".into();
    f.lead = ROCKET;
    f.base = json!({
        "templateId": s(t, "id"),
        "catalogId": catalog.map(|c| s(c, "id")).unwrap_or_default(),
        "namespace": "",
    });
    f.data = json!({"params": params, "first": first, "blocked": envs.is_empty()});
    f.shape = deploy_values;
    f.answer = Some(if admin { deployed_admin } else { deployed_other });
    f
}

/// Puts each Setting under values, by its parameter's name; predefined
/// ones are left to Core.
fn deploy_values(f: &Form, body: &mut Value) {
    let first = f.data["first"].as_u64().unwrap_or(0) as usize;
    let mut values = serde_json::Map::new();
    for (i, p) in f.data["params"].as_array().into_iter().flatten().enumerate() {
        if p["preset"].as_bool() == Some(true) {
            continue;
        }
        let Some(x) = f.fields.get(first + i) else { continue };
        let value = match &x.kind {
            Kind::Check => (if x.on { "true" } else { "false" }).to_string(),
            Kind::Select(_) => x.choice().to_string(),
            _ => x.value.clone(),
        };
        values.insert(s(p, "name").to_string(), Value::String(value));
    }
    body["values"] = Value::Object(values);
}

fn deployed(d: &Value, under: &str) -> Result<String, String> {
    let name = s(d, "name");
    let text = if s(d, "state") == "pending" {
        format!("{name} is waiting for an administrator's approval.")
    } else {
        format!("Deploying {name} to {}. Follow it under {under}.", s(d, "environment"))
    };
    set_notice(&text);
    Ok(text)
}

fn deployed_admin(d: &Value) -> Result<String, String> {
    deployed(d, "Deployed")
}

fn deployed_other(d: &Value) -> Result<String, String> {
    deployed(d, "My Applications")
}

/// Reject a request, with an optional reason shown with it.
pub fn reject_form(d: &Value) -> Form {
    let path = format!("/api/templates/deployments/{}/reject", crate::operations::catalog::urlencode(s(d, "id")));
    let mut note = Field::new("note", &format!("Tell {} why", s(d, "requestedBy")), Kind::Multi).hint("Optional. Shown with the request.");
    note.valid = Some((|x| x.chars().count() <= 500, "Keep it to 500 characters."));
    note.rows = 3;
    let mut f = Form::new("tpl-reject", &format!("Reject {}", s(d, "name")), "POST", &path, vec![note]);
    f.editing = false;
    f.submit = "Reject Request".into();
    f.done = "Request rejected.".into();
    f
}

/// Import Community Templates, as the web's dialog: a list's address or
/// its JSON pasted.
pub fn import_form() -> Form {
    let mut source = Field::new("", "Source", Kind::Radio(vec![("url".into(), "https URL".into()), ("json".into(), "Paste JSON".into())]));
    source.across = true;
    source.frame = 4;
    let url = Field::text("url", "Template list URL").required().placeholder("https://…/templates.json");
    let mut list = Field::new("json", "Template list", Kind::Multi).required();
    list.hidden = true;
    list.rows = 8;
    let mut f = Form::new("tpl-import", "Import Community Templates", "POST", "/api/templates/import", vec![source, url, list]);
    f.intro = "Reads a template list in the Portainer App Templates format (versions 2 and 3). Container templates become Compose templates; importing again updates them. Stack templates that keep their Compose file in Git are skipped: add the repository and create a custom template.".into();
    f.editing = false;
    f.submit = "Import".into();
    f.lead = DOWNLOAD;
    f.cancel = "Close".into();
    f.stay = true;
    f.adjust = |f| {
        let json = f.fields.first().is_some_and(|x| x.choice() == "json");
        if let Some(x) = f.fields.get_mut(1) {
            x.hidden = json;
        }
        if let Some(x) = f.fields.get_mut(2) {
            x.hidden = !json;
        }
    };
    f.answer = Some(|v| {
        let n = v["imported"].as_u64().unwrap_or(0);
        let skipped: Vec<String> = v["skipped"].as_array().into_iter().flatten().map(|x| format!("{}: {}", s(x, "title"), s(x, "reason"))).collect();
        let mut text = format!("Imported {n} templates.");
        if !skipped.is_empty() {
            text = format!("{text} {} Skipped: {}", skipped.len(), skipped.join("; "));
        }
        Ok(text)
    });
    f
}

/// Parses "NAME=value" lines; blank lines and # comments are skipped.
pub fn presets(text: &str) -> Result<serde_json::Map<String, Value>, String> {
    let mut out = serde_json::Map::new();
    for (n, line) in text.lines().enumerate() {
        let line = line.trim();
        if line.is_empty() || line.starts_with('#') {
            continue;
        }
        let Some((k, v)) = line.split_once('=') else { return Err(format!("Line {}: use NAME=value", n + 1)) };
        let k = k.trim();
        let ok = k.chars().next().is_some_and(|c| c.is_ascii_alphabetic() || c == '_') && k.chars().all(|c| c.is_ascii_alphanumeric() || c == '_');
        if !ok {
            return Err(format!("Line {}: use NAME=value", n + 1));
        }
        out.insert(k.to_string(), Value::String(v.to_string()));
    }
    Ok(out)
}

fn presets_ok(text: &str) -> bool {
    presets(text).is_ok()
}

/// A catalog, as the web's editor: its name, whether it is published, the
/// groups it deploys to, and its templates with their predefined values.
pub fn catalog_form(cat: Option<&Value>, v: &View) -> Form {
    let mut name = Field::text("name", "Name").required().half();
    name.valid = Some((|x| x.chars().count() <= 80, "Keep it to 80 characters."));
    let mut description = Field::text("description", "Description").half();
    let mut published = Field::new(
        "published",
        "Published: visible to everyone, deployable by operators of the groups below. Deployments run with your authority as the administrator who saves the catalog.",
        Kind::Check,
    );
    let mut groups =
        Field::new("groupIds", "Deploys to groups", Kind::Checks(v.groups.iter().map(|g| (s(g, "id").to_string(), s(g, "name").to_string())).collect()))
            .hint("None chosen: any environment the person operates through a group.");
    if let Some(c) = cat {
        name.value = s(c, "name").into();
        description.value = s(c, "description").into();
        published.on = c["published"].as_bool() == Some(true);
        let ids: Vec<&Value> = c["groupIds"].as_array().map(|a| a.iter().collect()).unwrap_or_default();
        groups.picked = v.groups.iter().map(|g| ids.contains(&&g["id"])).collect();
    }
    let mut fields = vec![name, description, published, groups, Field::new("", "Templates", Kind::Note)];
    let first = fields.len();
    for t in &v.templates {
        let entry = cat.and_then(|c| c["entries"].as_array().and_then(|a| a.iter().find(|e| e["templateId"] == t["id"])).cloned());
        let mut pick = Field::new("", s(t, "title"), Kind::Check).hint(&format!("{} · {}", kind_label(s(t, "kind")), source_label(s(t, "source"))));
        pick.on = entry.is_some();
        fields.push(pick);
        let names: Vec<&str> = t["parameters"].as_array().into_iter().flatten().map(|p| s(p, "name")).collect();
        let mut values = Field::new("", &format!("Predefined values for {}", s(t, "title")), Kind::Multi)
            .placeholder("REGION=eu-west\nREPLICAS=2")
            .hint(&format!("Parameters: {}. People deploying cannot see or change these.", names.join(", ")));
        let mut lines: Vec<String> = entry
            .as_ref()
            .and_then(|e| e["presets"].as_object())
            .map(|m| m.iter().map(|(k, x)| format!("{k}={}", x.as_str().unwrap_or_default())).collect())
            .unwrap_or_default();
        lines.sort();
        values.value = lines.join("\n");
        values.valid = Some((presets_ok, "Use NAME=value on each line."));
        values.hidden = entry.is_none() || names.is_empty();
        values.rows = 4;
        fields.push(values);
    }
    let (title, method, path) = match cat {
        Some(c) => ("Edit Catalog", "PUT", format!("/api/templates/catalogs/{}", crate::operations::catalog::urlencode(s(c, "id")))),
        None => ("New Catalog", "POST", "/api/templates/catalogs".to_string()),
    };
    let mut f = Form::new("tpl-catalog", title, method, &path, fields);
    f.editing = cat.is_some();
    f.wide = true;
    f.submit = "Save Catalog".into();
    f.lead = SAVE;
    f.done = "Catalog saved.".into();
    f.base = json!({"version": cat.map(|c| c["version"].clone()).unwrap_or(json!(0))});
    f.data = json!({"first": first, "templates": v.templates.iter().map(|t| (t["id"].clone(), t["parameters"].as_array().map_or(0, Vec::len))).map(|(id, n)| json!({"id": id, "params": n})).collect::<Vec<_>>()});
    if cat.is_some() {
        f.buttons = vec![("tpl-catalog-delete", "Delete".into())];
    }
    f.adjust = |f| {
        let first = f.data["first"].as_u64().unwrap_or(0) as usize;
        let n = f.data["templates"].as_array().map_or(0, Vec::len);
        for i in 0..n {
            let on = f.fields.get(first + 2 * i).is_some_and(|x| x.on);
            let params = f.data["templates"][i]["params"].as_u64().unwrap_or(0) > 0;
            if let Some(x) = f.fields.get_mut(first + 2 * i + 1) {
                x.hidden = !on || !params;
            }
        }
    };
    f.shape = |f, body| {
        let first = f.data["first"].as_u64().unwrap_or(0) as usize;
        let mut entries = vec![];
        for (i, t) in f.data["templates"].as_array().into_iter().flatten().enumerate() {
            if f.fields.get(first + 2 * i).is_some_and(|x| x.on) {
                let text = f.fields.get(first + 2 * i + 1).map(|x| x.value.as_str()).unwrap_or_default();
                entries.push(json!({"templateId": t["id"], "presets": presets(text).unwrap_or_default()}));
            }
        }
        body["entries"] = Value::Array(entries);
    };
    f
}

impl App {
    pub(crate) fn redraw_templates(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let st = slint::ComponentHandle::global::<AppState>(&ui);
        let admin = crate::operations::is_admin(&st);
        draw(&st, &view(), &choice(), admin, wmi_desktop_platform::utc_offset_minutes() as i64);
    }

    fn admin(&self) -> bool {
        self.ui.upgrade().is_some_and(|ui| crate::operations::is_admin(&slint::ComponentHandle::global::<AppState>(&ui)))
    }

    pub(crate) fn tpl_deploy(&self, i: i32) {
        let admin = self.admin();
        let v = view();
        let Some((_, t, cat)) = shown(&v, &choice(), admin).into_iter().nth(i.max(0) as usize) else { return };
        let envs = targets(&v, &t, cat.as_ref(), admin);
        self.open_form(deploy_form(&t, cat.as_ref(), &envs, admin));
    }

    pub(crate) fn tpl_search(&self, text: SharedString) {
        set_choice(|c| c.search = text.to_string());
        self.redraw_templates();
    }

    pub(crate) fn tpl_category(&self, i: i32) {
        let cats = categories(&view(), self.admin());
        set_choice(|c| c.category = if i <= 0 { String::new() } else { cats.get(i as usize - 1).cloned().unwrap_or_default() });
        self.redraw_templates();
    }

    pub(crate) fn tpl_source(&self, i: i32) {
        set_choice(|c| c.source = SOURCES.get(i.max(0) as usize).map(|x| x.0.to_string()).unwrap_or_default());
        self.redraw_templates();
    }

    pub(crate) fn tpl_review(&self) {
        if let Some(ui) = self.ui.upgrade() {
            slint::ComponentHandle::global::<AppState>(&ui).set_list_tab(1);
        }
        self.redraw_templates();
    }

    fn deployment(&self, i: i32) -> Option<Value> {
        view().deployments.get(i.max(0) as usize).cloned()
    }

    pub(crate) fn tpl_approve(&self, i: i32) {
        let Some(d) = self.deployment(i) else { return };
        self.tpl_call(
            "POST",
            format!("/api/templates/deployments/{}/approve", crate::operations::catalog::urlencode(s(&d, "id"))),
            format!("{} approved.", s(&d, "name")),
        );
    }

    pub(crate) fn tpl_reject(&self, i: i32) {
        if let Some(d) = self.deployment(i) {
            self.open_form(reject_form(&d));
        }
    }

    /// Remove or Withdraw: the first click asks again in place; the second
    /// takes the application down (its record stays, as Removed).
    pub(crate) fn tpl_remove(&self, i: i32) {
        let Some(d) = self.deployment(i) else { return };
        let id = s(&d, "id").to_string();
        if choice().confirm != id {
            set_choice(|c| c.confirm = id);
            return self.redraw_templates();
        }
        set_choice(|c| c.confirm.clear());
        let said = if s(&d, "state") == "pending" { "Request withdrawn." } else { "Taking it down." };
        self.tpl_call("DELETE", format!("/api/templates/deployments/{}", crate::operations::catalog::urlencode(&id)), format!("{}: {said}", s(&d, "name")));
    }

    fn tpl_call(&self, method: &'static str, path: String, done: String) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let r = client.call(method, &path, &[], None).await;
            crate::on_ui(move |app, ui| {
                match r {
                    Ok(_) => app.summary(done),
                    Err(e) => {
                        let mut v = view();
                        v.error = crate::pages::explain(&e);
                        keep(v);
                    }
                }
                let _ = ui;
                app.load();
            });
        });
    }

    /// A template opens the web's editor in the app's web view.
    pub(crate) fn tpl_open_template(&self, _i: i32) {
        self.open_browser("/#App%20templates");
    }

    pub(crate) fn tpl_open_catalog(&self, i: i32) {
        let v = view();
        if let Some(c) = v.catalogs.get(i.max(0) as usize) {
            self.open_form(catalog_form(Some(c), &v));
        }
    }

    pub(crate) fn tpl_new_catalog(&self) {
        self.open_form(catalog_form(None, &view()));
    }

    pub(crate) fn tpl_import(&self) {
        self.open_form(import_form());
    }
}

pub fn wire(app: &std::rc::Rc<App>, s: &AppState) {
    let a = app.clone();
    s.on_tpl_deploy(move |i| a.tpl_deploy(i));
    let a = app.clone();
    s.on_tpl_search_edited(move |t| a.tpl_search(t));
    let a = app.clone();
    s.on_tpl_category_picked(move |i| a.tpl_category(i));
    let a = app.clone();
    s.on_tpl_source_picked(move |i| a.tpl_source(i));
    let a = app.clone();
    s.on_tpl_review(move || a.tpl_review());
    let a = app.clone();
    s.on_tpl_approve(move |i| a.tpl_approve(i));
    let a = app.clone();
    s.on_tpl_reject(move |i| a.tpl_reject(i));
    let a = app.clone();
    s.on_tpl_remove(move |i| a.tpl_remove(i));
    let a = app.clone();
    s.on_tpl_open_template(move |i| a.tpl_open_template(i));
    let a = app.clone();
    s.on_tpl_open_catalog(move |i| a.tpl_open_catalog(i));
    let a = app.clone();
    s.on_tpl_new_catalog(move || a.tpl_new_catalog());
    let a = app.clone();
    s.on_tpl_new_template(move || a.tpl_open_template(-1));
    let a = app.clone();
    s.on_tpl_import(move || a.tpl_import());
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_as_the_web() {
        let v = demo(1_800_000_000);
        assert_eq!(offers(&v, true).len(), 4);
        assert_eq!(pending(&v), 1);
        assert_eq!(status(&v.deployments[0]), ("Waiting for approval", 2));
        assert_eq!(status(&v.deployments[1]), ("Deployed", 1));
        assert_eq!(status(&v.deployments[2]), ("Removed", 0));
        let c = Choice { search: "pass".into(), ..Default::default() };
        let found = shown(&v, &c, true);
        assert_eq!(found.len(), 1);
        assert_eq!(found[0].1["title"], "Vaultwarden");
        assert_eq!(categories(&v, true), ["files", "monitoring", "productivity", "security", "web"]);
        assert_eq!(default_name("community-whoami"), "whoami");
        assert_eq!(default_name("My App"), "-y--pp");
    }

    #[test]
    fn deploy_sends_the_web_body() {
        let v = demo(1_800_000_000);
        let t = &v.templates[2];
        let envs = targets(&v, t, None, true);
        assert_eq!(envs.len(), 2);
        let mut f = deploy_form(t, None, &envs, true);
        let token = f.fields.iter().position(|x| x.label == "Admin token").unwrap();
        f.fields[token].value = "s3cret".into();
        let mut body = f.body();
        (f.shape)(&f, &mut body);
        assert_eq!(body["templateId"], "t-vault");
        assert_eq!(body["name"], "vaultwarden");
        assert_eq!(body["environmentId"], "e1");
        assert_eq!(body["values"], json!({"ADMIN_TOKEN": "s3cret", "SIGNUPS": "false"}));
    }

    #[test]
    fn catalogs_send_entries_with_presets() {
        let v = demo(1_800_000_000);
        let f = catalog_form(Some(&v.catalogs[0]), &v);
        let mut body = f.body();
        (f.shape)(&f, &mut body);
        assert_eq!(body["name"], "Homelab");
        assert_eq!(body["groupIds"], json!(["g2"]));
        assert_eq!(body["entries"], json!([{"templateId": "t-uptime", "presets": {}}, {"templateId": "t-vault", "presets": {"TAG": "1.32.0"}}]));
        assert_eq!(presets("A=1\n# x\n\nB_2=two").unwrap().len(), 2);
        assert_eq!(presets("1A=x").unwrap_err(), "Line 1: use NAME=value");
    }
}
