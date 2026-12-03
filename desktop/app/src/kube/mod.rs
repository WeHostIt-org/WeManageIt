//! A Kubernetes cluster's page as the web's (web/src/modules/kubernetes):
//! the heading with the API's state, the cluster summary, the fourteen tabs
//! and the namespace scope. Each tab is a column of panels built in
//! tabs.rs and drawn by kube.slint; the forms are in dialogs.rs. The YAML
//! editor, the application and chart forms, kubectl and pod logs and
//! consoles stay the web's; permanent deletes open the browser.

mod dialogs;
pub(crate) mod tabs;

use std::collections::HashMap;
use std::sync::Mutex;

use serde_json::{json, Value};
use slint::{ModelRc, SharedString, VecModel};
use wemanageit::Client;

use crate::{App, AppState, KAct, KBand, KCell, KLine, KMenu, KRow, KSec, MetaPart, Stat};

/// The web's tabs, in order: id and title.
pub const TABS: [(&str, &str); 14] = [
    ("overview", "Cluster"),
    ("metrics", "Metrics"),
    ("namespaces", "Namespaces"),
    ("applications", "Applications"),
    ("helm", "Helm"),
    ("gitops", "GitOps"),
    ("workloads", "Workloads"),
    ("networking", "Networking"),
    ("config", "Configuration"),
    ("storage", "Storage"),
    ("policies", "Policies"),
    ("kubectl", "kubectl"),
    ("access", "Access"),
    ("protection", "Volume Protection"),
];

/// Lucide's refresh-cw, before Refresh and Reconcile Now.
pub(crate) const REFRESH: &str = "M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8 M21 3v5h-5 M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16 M8 16H3v5";

/// Tabs with the namespace scope over them.
const SCOPED: [&str; 7] = ["applications", "helm", "gitops", "workloads", "networking", "config", "storage"];

/// What the page read: the cluster's answers by path under its base
/// ("" is the overview, "@" paths are the instance's own).
#[derive(Clone, Default)]
pub struct View {
    pub clusters: Vec<Value>,
    pub env: Value,
    pub data: HashMap<String, Value>,
    pub errors: HashMap<String, String>,
    pub read_at: i64,
    pub error: String,
}

impl View {
    pub fn get(&self, path: &str) -> &Value {
        self.data.get(path).unwrap_or(&Value::Null)
    }
    pub fn id(&self) -> String {
        s(&self.env, "id")
    }
    pub fn agent(&self) -> bool {
        s(&self.env, "endpoint").starts_with("agent://")
    }
    pub fn me(&self) -> &Value {
        &self.get("/access")["me"]
    }
    pub fn settings(&self) -> &Value {
        &self.get("/access")["settings"]
    }
    /// can(me, verb, ns) as the web's: the namespace's verbs, or the
    /// cluster's when ns is empty.
    pub fn can(&self, verb: &str, ns: &str) -> bool {
        let me = self.me();
        let verbs = if ns.is_empty() { &me["cluster"] } else { &me["namespaces"][ns] };
        verbs.as_array().is_some_and(|a| a.iter().any(|v| v == verb))
    }
    pub fn admin(&self) -> bool {
        self.me()["admin"].as_bool().unwrap_or(false)
    }
    /// Namespaces where the person may deploy.
    pub fn writable(&self) -> Vec<String> {
        self.namespaces().into_iter().filter(|n| self.can("deploy", n)).collect()
    }
    pub fn namespaces(&self) -> Vec<String> {
        strs(&self.get("")["namespaces"])
    }
}

/// What the person chose on the page.
#[derive(Clone, Default)]
pub struct Choice {
    pub cluster: String,
    pub tab: usize,
    pub ns: String,
    pub state: String,
    pub scope: (String, String),
    pub range: usize,
    /// Settings being changed, by panel, before Save.
    pub drafts: HashMap<String, Value>,
    pub restore: String,
    pub notice: String,
    pub problem: String,
    pub run: String,
    pub plan: Value,
    /// The kubectl console: each run (command, input, result or error),
    /// the command and input being typed, whether input is sent, whether
    /// a run is waiting, the history entry recalled and a count that tells
    /// the command field to show `cmd` again.
    pub shell: Vec<Value>,
    pub cmd: String,
    pub stdin: String,
    pub with_input: bool,
    pub busy: bool,
    pub recall: Option<usize>,
    pub cmd_gen: i32,
}

static VIEW: Mutex<Option<View>> = Mutex::new(None);
static CHOICE: Mutex<Option<Choice>> = Mutex::new(None);
/// What each row of a panel stands for, as drawn last.
static ROWS: Mutex<Option<HashMap<String, Vec<Value>>>> = Mutex::new(None);

pub fn view() -> View {
    VIEW.lock().ok().and_then(|v| v.clone()).unwrap_or_default()
}

pub fn keep(v: View) {
    set_choice(|c| {
        if !v.namespaces().contains(&c.ns) {
            c.ns.clear();
        }
        c.cluster = v.id();
    });
    if let Ok(mut slot) = VIEW.lock() {
        *slot = Some(v);
    }
}

pub fn choice() -> Choice {
    CHOICE.lock().ok().and_then(|c| c.clone()).unwrap_or_default()
}

pub(crate) fn set_choice(f: impl FnOnce(&mut Choice)) {
    let mut c = choice();
    f(&mut c);
    if let Ok(mut slot) = CHOICE.lock() {
        *slot = Some(c);
    }
}

/// A fresh page on the first tab; the cluster stays chosen.
pub fn reset() {
    let cluster = choice().cluster;
    if let Ok(mut slot) = CHOICE.lock() {
        *slot = Some(Choice { cluster, ..Choice::default() });
    }
}

/// Opens the page on this cluster (Environments' View Cluster).
pub fn choose_cluster(id: &str) {
    reset();
    set_choice(|c| c.cluster = id.to_string());
}

pub(crate) fn keep_rows(id: &str, rows: Vec<Value>) {
    if let Ok(mut slot) = ROWS.lock() {
        slot.get_or_insert_with(HashMap::new).insert(id.to_string(), rows);
    }
}

pub(crate) fn row_of(id: &str, i: i32) -> Value {
    ROWS.lock().ok().and_then(|r| r.as_ref().and_then(|m| m.get(id)).and_then(|v| v.get(i.max(0) as usize).cloned())).unwrap_or(Value::Null)
}

pub(crate) fn s(v: &Value, k: &str) -> String {
    match &v[k] {
        Value::String(t) => t.clone(),
        Value::Number(n) => n.to_string(),
        _ => String::new(),
    }
}

pub(crate) fn strs(v: &Value) -> Vec<String> {
    v.as_array().into_iter().flatten().filter_map(|x| x.as_str().map(String::from)).collect()
}

pub(crate) fn tab_id(c: &Choice) -> &'static str {
    TABS.get(c.tab).map_or("overview", |t| t.0)
}

/// What a tab reads, by path under the cluster's base. The scoped lists
/// read with ?namespace=.
fn paths(tab: &str, ns: &str) -> Vec<&'static str> {
    let mut p = vec!["/access", "/workloads"];
    p.extend(match tab {
        "overview" => vec!["/lifecycle"],
        "workloads" if !ns.is_empty() => vec!["/namespaces/{ns}"],
        "metrics" => vec!["/resources", "/metrics"],
        "namespaces" => vec!["/namespaces", "@/iam/groups", "@/users"],
        "applications" => vec!["/applications", "/helm/releases"],
        "helm" => vec!["/helm/releases", "@/kubernetes/helm/repositories"],
        "gitops" => vec!["/gitops"],
        "networking" => vec!["/services", "/ingresses", "/ingressclasses"],
        "config" => vec!["/configmaps", "/secrets"],
        "storage" => vec!["/storage", "/storageclasses"],
        "policies" => vec!["/podsecurity", "/policies", "/gatekeeper"],
        "protection" => vec!["/protection"],
        "access" => vec!["@/iam/groups", "@/users"],
        _ => vec![],
    });
    p
}

fn scoped(path: &str) -> bool {
    matches!(path, "/workloads" | "/applications" | "/helm/releases" | "/services" | "/ingresses" | "/configmaps" | "/secrets" | "/storage")
}

pub fn range_word(i: usize) -> (&'static str, &'static str) {
    [("1h", "Last hour"), ("6h", "Last 6 hours"), ("24h", "Last 24 hours"), ("7d", "Last 7 days")][i.min(3)]
}

/// Reads the chosen cluster and what its tab shows.
pub async fn fetch(client: &Client, c: &Choice) -> View {
    let mut v = View::default();
    let envs: Value = client.call_as("GET", "/api/environments", &[], None).await.unwrap_or(Value::Null);
    v.clusters = envs.as_array().into_iter().flatten().filter(|e| e["kind"] == "kubernetes").cloned().collect();
    let Some(env) = v.clusters.iter().find(|e| s(e, "id") == c.cluster).or(v.clusters.first()).cloned() else {
        return v;
    };
    v.env = env;
    let base = format!("/api/environments/{}/kubernetes", crate::search::encode(&v.id()));
    match client.call_as::<Value>("GET", &base, &[], None).await {
        Ok(o) => {
            v.data.insert(String::new(), o);
            v.read_at = crate::operations::now();
        }
        Err(e) => {
            v.error = e.to_string();
            return v;
        }
    }
    let tab = tab_id(c);
    for p in paths(tab, &c.ns) {
        let (url, query): (String, Vec<(&str, String)>) = if let Some(abs) = p.strip_prefix('@') {
            (format!("/api{abs}"), vec![])
        } else if p == "/namespaces/{ns}" {
            (format!("{base}/namespaces/{}", crate::search::encode(&c.ns)), vec![])
        } else if p == "/metrics" {
            let mut q =
                vec![("scope", if c.scope.0.is_empty() { "cluster".to_string() } else { c.scope.0.clone() }), ("range", range_word(c.range).0.to_string())];
            if !c.scope.1.is_empty() {
                q.push(("name", c.scope.1.clone()));
            }
            (format!("{base}{p}"), q)
        } else {
            (format!("{base}{p}"), if scoped(p) && !c.ns.is_empty() { vec![("namespace", c.ns.clone())] } else { vec![] })
        };
        let q: Vec<(&str, &str)> = query.iter().map(|(k, x)| (*k, x.as_str())).collect();
        match client.call_as::<Value>("GET", &url, &q, None).await {
            Ok(x) => {
                v.data.insert(p.to_string(), x);
            }
            Err(e) => {
                v.errors.insert(p.to_string(), e.to_string());
            }
        }
    }
    v
}

pub use dialogs::set_origin;

pub(crate) fn model<T: Clone + 'static>(v: Vec<T>) -> ModelRc<T> {
    ModelRc::new(VecModel::from(v))
}

pub(crate) fn strings(v: &[String]) -> ModelRc<SharedString> {
    model(v.iter().map(|x| SharedString::from(x.as_str())).collect())
}

/// The heading, the summary, the tabs and the chosen tab's panels.
pub fn draw(st: &AppState, v: &View, c: &Choice, now: i64) {
    st.set_kube_on(true);
    st.set_kube_owner(SharedString::new());
    let name = s(&v.env, "name");
    st.set_list_area("Infrastructure".into());
    st.set_list_crumbs(strings(&["Infrastructure".into(), "Kubernetes".into(), name.clone()]));
    st.set_list_title(name.as_str().into());
    st.set_list_description(SharedString::new());
    st.set_list_tag(if v.agent() { "Kubernetes · agent" } else { "Kubernetes" }.into());
    st.set_list_tag_tone(5);
    st.set_list_header_actions(model(vec![crate::pages::action("kube-refresh", "Refresh", false, false)]));
    st.set_kube_clusters(strings(&v.clusters.iter().map(|e| s(e, "name")).collect::<Vec<_>>()));
    st.set_kube_cluster_at(v.clusters.iter().position(|e| s(e, "id") == v.id()).unwrap_or(0) as i32);
    let overview = v.get("");
    let mut meta = vec![];
    let tags = strs(&v.env["tags"]);
    if !tags.is_empty() {
        meta.push(MetaPart { text: format!("{} ·", tags.join(" · ")).into(), tone: -1 });
    }
    if !v.error.is_empty() {
        meta.push(MetaPart { text: "API unreachable".into(), tone: 2 });
    } else if overview.is_object() {
        meta.push(MetaPart { text: "API reachable".into(), tone: 3 });
    } else {
        meta.push(MetaPart { text: "Checking".into(), tone: 0 });
    }
    if v.read_at > 0 {
        meta.push(MetaPart { text: format!("· read {}", crate::infra::ago(&crate::infra::iso(v.read_at), now)).into(), tone: -1 });
    }
    st.set_list_meta(model(meta));
    st.set_kube_error(v.error.as_str().into());
    if v.clusters.is_empty() && v.error.is_empty() {
        st.set_kube_on(false);
        st.set_stats(ModelRc::default());
        st.set_list_tabs(ModelRc::default());
        // A header like a cluster's page, as the web's.
        st.set_list_crumbs(strings(&["Infrastructure".to_string(), "Kubernetes".to_string()]));
        st.set_list_title("Kubernetes".into());
        st.set_list_tag(SharedString::new());
        st.set_list_meta(model(vec![MetaPart { text: "Clusters reached through their API or the WeManageIt agent".into(), tone: -1 }]));
        st.set_list_header_actions(ModelRc::default());
        st.set_empty_title("No Clusters Connected".into());
        st.set_empty_text("Connect a cluster from Environments with its API address and a token, by importing a kubeconfig, or by running the WeManageIt agent inside the cluster.".into());
        // Administrators alone may add one; the header has no primary.
        st.set_empty_action(if crate::operations::is_admin(st) {
            crate::pages::action("kube-connect", "+  Connect Cluster", true, false)
        } else {
            Default::default()
        });
        return;
    }
    st.set_empty_title(SharedString::new());
    st.set_stats(model(summary(v)));
    st.set_stats_compact(false);
    let failing = v.get("/workloads")["health"]["failing"].as_i64().unwrap_or(0);
    st.set_list_tabs(strings(&TABS.iter().map(|t| t.1.to_string()).collect::<Vec<_>>()));
    st.set_list_tab_counts(strings(
        &TABS.iter().map(|t| if t.0 == "workloads" && failing > 0 { format!("{failing} failing") } else { String::new() }).collect::<Vec<_>>(),
    ));
    st.set_list_tab(c.tab as i32);
    let tab = tab_id(c);
    if SCOPED.contains(&tab) && overview.is_object() {
        let mut opts = vec!["All namespaces".to_string()];
        opts.extend(v.namespaces());
        st.set_kube_scope_at(opts.iter().skip(1).position(|n| *n == c.ns).map_or(0, |i| i as i32 + 1));
        st.set_kube_scope(strings(&opts));
    } else {
        st.set_kube_scope(ModelRc::default());
    }
    let mut bands = vec![];
    if !s(overview, "snapshotAt").is_empty() {
        bands.push(one(notice(
            &format!("This cluster's agent is asleep. Showing its snapshot from {}.", crate::rows::short_time(&s(overview, "snapshotAt"))),
            0,
        )));
    }
    if !c.notice.is_empty() {
        bands.push(one(notice(&c.notice, 0)));
    }
    if !c.problem.is_empty() {
        bands.push(one(notice(&c.problem, 3)));
    }
    if overview.is_object() {
        bands.extend(tabs::build(tab, v, c, now));
    }
    crate::panels::mark_loading(&mut bands);
    st.set_kube_bands(model(bands));
}

/// The four tiles under the heading ("Cluster summary").
fn summary(v: &View) -> Vec<Stat> {
    let o = v.get("");
    if !o.is_object() {
        return vec![];
    }
    let nodes = o["nodes"].as_array().cloned().unwrap_or_default();
    let ready = nodes.iter().filter(|n| n["ready"] == true).count();
    let not = nodes.len() - ready;
    let w = v.get("/workloads");
    let h = &w["health"];
    let n = |k: &str| h[k].as_i64().unwrap_or(0);
    let (wv, wd) = if h.is_object() {
        let total = n("healthy") + n("progressing") + n("failing") + n("idle");
        let d = if n("failing") > 0 {
            format!("{} failing · {} progressing", n("failing"), n("progressing"))
        } else if n("progressing") > 0 {
            format!("{} progressing", n("progressing"))
        } else {
            "None failing".into()
        };
        (total.to_string(), d)
    } else {
        ("Unknown".into(), v.errors.get("/workloads").cloned().unwrap_or_else(|| "Reading".into()))
    };
    let mut phases: Vec<(String, i64)> = o["pods"].as_object().into_iter().flatten().map(|(k, x)| (k.clone(), x.as_i64().unwrap_or(0))).collect();
    phases.sort_by_key(|p| std::cmp::Reverse(p.1));
    let pd =
        if phases.is_empty() { "None".to_string() } else { phases.iter().map(|(k, x)| format!("{x} {}", k.to_lowercase())).collect::<Vec<_>>().join(" · ") };
    vec![
        Stat { label: "Version".into(), value: s(o, "version").into(), detail: s(o, "platform").into(), tone: 0 },
        Stat {
            label: "Nodes ready".into(),
            value: format!("{ready} / {}", nodes.len()).into(),
            detail: if not > 0 { format!("{not} not ready") } else { "All schedulable nodes ready".into() }.into(),
            tone: 0,
        },
        Stat { label: "Workloads".into(), value: wv.into(), detail: wd.into(), tone: 0 },
        Stat {
            label: "Pods".into(),
            value: format!("{}{}", o["podTotal"].as_i64().unwrap_or(0), if o["truncated"] == true { "+" } else { "" }).into(),
            detail: pd.into(),
            tone: 0,
        },
    ]
}

pub fn clear(st: &AppState) {
    st.set_kube_on(false);
    st.set_kube_owner(SharedString::new());
    st.set_kube_bands(ModelRc::default());
    st.set_kube_scope(ModelRc::default());
    st.set_kube_clusters(ModelRc::default());
    st.set_kube_error(SharedString::new());
}

// Builders for the panels.

pub(crate) fn t(text: impl Into<String>) -> KCell {
    KCell { text: text.into().into(), ..Default::default() }
}

pub(crate) trait Cx {
    fn sub(self, x: impl Into<String>) -> Self;
    fn sub2(self, x: impl Into<String>) -> Self;
    fn tone(self, x: i32) -> Self;
    fn mono(self) -> Self;
    fn link(self) -> Self;
    fn bold(self) -> Self;
    fn submono(self) -> Self;
    /// An error under the words; a refusal because an agent option is off
    /// becomes the web's explanation with Change Agent Options as a link.
    fn refusal(self, error: &str, server: &str, name: &str) -> Self;
}

impl Cx for KCell {
    fn sub(mut self, x: impl Into<String>) -> Self {
        self.sub = x.into().into();
        self
    }
    fn sub2(mut self, x: impl Into<String>) -> Self {
        self.sub2 = x.into().into();
        self
    }
    fn tone(mut self, x: i32) -> Self {
        self.tone = x;
        self
    }
    fn mono(mut self) -> Self {
        self.mono = true;
        self
    }
    fn link(mut self) -> Self {
        self.link = true;
        self
    }
    fn bold(mut self) -> Self {
        self.bold = true;
        self
    }
    fn submono(mut self) -> Self {
        self.submono = true;
        self
    }
    fn refusal(mut self, error: &str, server: &str, name: &str) -> Self {
        let (text, key) = crate::agentopts::shown(error, server, name);
        if key.is_empty() {
            self.sub = text.into();
        } else {
            self.lines = ModelRc::new(VecModel::from(vec![KLine { kind: 7, text: text.into(), sub: key.into(), ..Default::default() }]));
        }
        self
    }
}

/// The web's Dash: "—" for an empty value.
pub(crate) fn dash(x: &str) -> String {
    if x.is_empty() {
        "—".into()
    } else {
        x.to_string()
    }
}

pub(crate) fn row(cells: Vec<KCell>) -> KRow {
    KRow { cells: model(cells), ..Default::default() }
}

/// A row with its menu: (label, danger, disabled).
pub(crate) fn menu_row(cells: Vec<KCell>, items: &[(&str, bool, bool)]) -> KRow {
    let mut r = row(cells);
    r.menu = model(items.iter().map(|(l, d, o)| KMenu { label: (*l).into(), danger: *d, off: *o }).collect());
    r
}

pub(crate) fn sec(id: &str, kind: i32, title: &str) -> KSec {
    KSec { id: id.into(), kind, title: title.into(), ..Default::default() }
}

pub(crate) fn act(id: &str, label: &str, primary: bool) -> KAct {
    KAct { id: id.into(), label: label.into(), primary, ..Default::default() }
}

pub(crate) fn plus(mut a: KAct) -> KAct {
    a.lead = "M5 12h14 M12 5v14".into();
    a
}

pub(crate) fn pick(id: &str, options: &[String], chosen: usize) -> KAct {
    KAct { id: id.into(), options: strings(options), chosen: chosen as i32, ..Default::default() }
}

pub(crate) fn table(mut k: KSec, columns: &[&str], widths: &[f32], rows: Vec<KRow>) -> KSec {
    k.menu = rows.iter().any(|r| r.menu.row_count() > 0);
    k.columns = model(columns.iter().map(|c| SharedString::from(*c)).collect());
    let total: f32 = widths.iter().sum();
    k.widths = model(widths.iter().map(|w| w / total).collect());
    k.rows = model(rows);
    k
}

/// A table wider than its panel, scrolled sideways as the web's: widths in
/// pixels, then their total.
pub(crate) fn wide_table(k: KSec, columns: &[&str], widths: &[f32], rows: Vec<KRow>) -> KSec {
    let mut k = table(k, columns, widths, rows);
    let mut px = widths.to_vec();
    px.push(widths.iter().sum());
    k.widths = model(px);
    k
}

pub(crate) fn notice(text: &str, tone: i32) -> KSec {
    notice_on(text, tone, "", "")
}

/// A notice about one server: a refusal because an agent option is off
/// there becomes the web's explanation, as an error, with Change Agent
/// Options at its end.
pub(crate) fn notice_on(text: &str, tone: i32, server: &str, name: &str) -> KSec {
    let mut k = sec("", 4, "");
    let (shown, key) = crate::agentopts::shown(text, server, name);
    k.note = shown.as_str().into();
    k.note_tone = if key.is_empty() { tone } else { 3 };
    if !key.is_empty() {
        k.buttons = slint::ModelRc::new(slint::VecModel::from(vec![KAct { id: key.into(), label: "Change Agent Options".into(), ..Default::default() }]));
    }
    k
}

/// Panels in one frame, one under another.
pub(crate) fn joined(parts: Vec<KSec>) -> KBand {
    KBand { parts: crate::operations::model(parts), ..Default::default() }
}

pub(crate) fn one(a: KSec) -> KBand {
    KBand { a, pair: false, ..Default::default() }
}

pub(crate) fn two(a: KSec, b: KSec, wa: f32) -> KBand {
    KBand { a, b, pair: true, wa, ..Default::default() }
}

/// Two cards side by side, each at its own height (the web's top-aligned
/// grid of cards).
/// The place of an inline form drawn as a card beside a section (the
/// web's inspector): kube.slint draws the open form there (form-place 5),
/// and nothing while none is open.
pub(crate) fn inspector_slot(id: &str) -> KSec {
    KSec { id: id.into(), kind: 99, ..Default::default() }
}

pub(crate) fn two_own(a: KSec, b: KSec, wa: f32) -> KBand {
    KBand { a, b, pair: true, wa, own: true, ..Default::default() }
}

/// A table as the web's .table-scroll (Fail2ban, Web Apps): the raised
/// heading band in capitals, lighter rules, cells at the top of their rows.
pub(crate) fn scroll(k: KSec) -> KSec {
    let mut k = caps(k);
    k.top = true;
    k
}

/// A table whose web page writes its headings in capitals (the web's
/// tables are mixed: each page writes its own).
pub(crate) fn caps(mut k: KSec) -> KSec {
    let heads: Vec<slint::SharedString> = k.columns.iter().map(|h| h.to_uppercase().into()).collect();
    k.columns = crate::operations::model(heads);
    k
}

/// Two column stacks of cards, each at its own height, 24px apart (the
/// web's security-column pair).
pub(crate) fn columns(mut left: Vec<KSec>, mut right: Vec<KSec>) -> KBand {
    let a = left.pop().unwrap_or_default();
    let b = right.pop().unwrap_or_default();
    KBand { a, b, pair: true, wa: 0.5, own: true, left: crate::operations::model(left), parts: crate::operations::model(right) }
}

use slint::Model as _;

/// "{n} · read {ago}", the web's Section meta.
pub(crate) fn count_meta(n: usize, at: &str, now: i64) -> String {
    let ago = crate::infra::ago(at, now);
    if ago.is_empty() {
        n.to_string()
    } else {
        format!("{n} · read {ago}")
    }
}

impl App {
    pub(crate) fn redraw_kube(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let st = slint::ComponentHandle::global::<AppState>(&ui);
        draw(&st, &view(), &choice(), crate::operations::now());
    }

    /// A button beside a Kubernetes dialog's Save: Preview YAML asks Core
    /// what the policy would apply and shows it in the dialog.
    pub(crate) fn kube_form_button(&self, id: &str) -> bool {
        if dialogs::form_button(self, id) {
            return true;
        }
        if id != "kube-policy-preview" {
            return false;
        }
        let Some((method, path, mut body)) = self.form.borrow().as_ref().map(|f| (f.method, f.path.clone(), f.body())) else { return true };
        body["dryRun"] = json!(true);
        let Some(client) = self.client() else {
            if let Some(f) = self.form.borrow_mut().as_mut() {
                f.error = "Not connected to a server.".into();
            }
            self.form_paint(true);
            return true;
        };
        if let Some(f) = self.form.borrow_mut().as_mut() {
            f.busy = true;
            f.error.clear();
        }
        self.form_paint(false);
        self.rt.spawn(async move {
            let answer = client.call(method, &path, &[], Some(body)).await;
            crate::on_ui(move |app, _| {
                if let Some(f) = app.form.borrow_mut().as_mut() {
                    f.busy = false;
                    match answer {
                        Ok(v) => {
                            if let Some(x) = f.fields.iter_mut().find(|x| x.label == "Preview") {
                                x.value = s(&v, "yaml");
                                x.hidden = false;
                            }
                        }
                        Err(e) => f.error = crate::pages::explain(&e),
                    }
                }
                app.form_paint(true);
            });
        });
        true
    }

    /// Reads the page again, keeping what was chosen.
    pub(crate) fn kube_reload(&self) {
        if self.client().is_none() {
            self.redraw_kube();
            return;
        }
        self.load();
    }

    pub(crate) fn kube_tab(&self, tab: i32) {
        set_choice(|c| {
            c.tab = tab.max(0) as usize;
            c.notice.clear();
            c.problem.clear();
            c.drafts.clear();
        });
        self.kube_reload();
    }

    fn kube_pick(&self, sid: &str, id: &str, i: i32) {
        match (sid, id) {
            ("", "scope") => {
                let v = view();
                let ns = if i <= 0 { String::new() } else { v.namespaces().get(i as usize - 1).cloned().unwrap_or_default() };
                set_choice(|c| c.ns = ns);
                self.kube_reload();
            }
            ("", "cluster") => {
                let id = view().clusters.get(i.max(0) as usize).map(|e| s(e, "id")).unwrap_or_default();
                choose_cluster(&id);
                self.kube_reload();
            }
            _ => tabs::on_pick(self, sid, id, i),
        }
    }

    /// A PUT, POST or DELETE under the cluster's base, then the page read
    /// again with what it answered as the notice (or its problem).
    pub(crate) fn kube_call(&self, method: &'static str, path: String, body: Option<Value>, done: Option<String>) {
        let Some(client) = self.client() else {
            set_choice(|c| c.notice = done.clone().unwrap_or_default());
            self.redraw_kube();
            return;
        };
        let url = if path.starts_with("/api/") || path.starts_with("/kubernetes") {
            if path.starts_with("/api/") {
                path
            } else {
                format!("/api{path}")
            }
        } else {
            format!("/api/environments/{}/kubernetes{path}", crate::search::encode(&view().id()))
        };
        self.rt.spawn(async move {
            let answer = client.call(method, &url, &[], body).await;
            crate::on_ui(move |app, _| {
                match answer {
                    Ok(a) => {
                        let problem = s(&a, "problem");
                        set_choice(|c| {
                            c.problem = problem.clone();
                            c.notice = if problem.is_empty() { done.clone().unwrap_or_default() } else { String::new() };
                            c.drafts.clear();
                        });
                    }
                    Err(e) => set_choice(|c| c.problem = e.to_string()),
                }
                app.kube_reload();
            });
        });
    }
}

impl App {
    /// Runs the typed kubectl command, as the web's console.
    pub(crate) fn kube_shell_run(&self) {
        let c = choice();
        let text = c.cmd.trim().to_string();
        if text.is_empty() || c.busy {
            return;
        }
        let sent = if c.with_input { c.stdin.clone() } else { String::new() };
        let at = c.shell.len();
        set_choice(|c| {
            c.shell.push(json!({"command": text, "input": !sent.is_empty()}));
            c.busy = true;
            c.recall = None;
            c.cmd.clear();
            c.cmd_gen += 1;
        });
        self.redraw_kube();
        let Some(client) = self.client() else {
            set_choice(|c| {
                c.busy = false;
                if let Some(r) = c.shell.get_mut(at) {
                    r["error"] = json!("Not connected to a server.");
                }
            });
            self.redraw_kube();
            return;
        };
        let url = format!("/api/environments/{}/kubernetes/kubectl", crate::search::encode(&view().id()));
        self.rt.spawn(async move {
            let answer = client.call("POST", &url, &[], Some(json!({"command": text, "input": sent}))).await;
            crate::on_ui(move |app, _| {
                set_choice(|c| {
                    c.busy = false;
                    if let Some(r) = c.shell.get_mut(at) {
                        match answer {
                            Ok(v) => r["result"] = v,
                            Err(e) => r["error"] = json!(e.to_string()),
                        }
                    }
                });
                app.redraw_kube();
            });
        });
    }

    /// Up and Down in the command field step through earlier commands.
    pub(crate) fn kube_shell_recall(&self, dir: i32) {
        set_choice(|c| {
            let n = c.shell.len();
            if n == 0 {
                return;
            }
            let next: i64 = match c.recall {
                None if dir < 0 => n as i64 - 1,
                None => -1,
                Some(i) => (i as i64 + dir as i64).clamp(0, n as i64),
            };
            if next < 0 || next >= n as i64 {
                c.recall = None;
                c.cmd.clear();
            } else {
                c.recall = Some(next as usize);
                c.cmd = s(&c.shell[next as usize], "command");
            }
            c.cmd_gen += 1;
        });
        self.redraw_kube();
    }
}

pub fn wire(app: &std::rc::Rc<App>, s: &AppState) {
    let a = app.clone();
    s.on_kube_act(move |sid, id, row, item| {
        // A refusal's Change Agent Options, on any panel.
        if crate::agentopts::open_key(&a, &id) {
            return;
        }
        if !crate::panels::act(&a, &sid, &id, row, item) {
            tabs::on_act(&a, &sid, &id, row, item)
        }
    });
    let a = app.clone();
    s.on_kube_pick(move |sid, id, i| {
        if !crate::panels::pick(&a, &sid, &id, i) {
            a.kube_pick(&sid, &id, i)
        }
    });
    let a = app.clone();
    s.on_kube_edit(move |sid, row, text| {
        if !crate::panels::edit(&a, &sid, row, &text) {
            tabs::on_edit(&a, &sid, row, &text)
        }
    });
}

/// `--demo`: the web harness's demo cluster (kube-demo.json).
pub fn demo(tab: &str, ns: &str) -> View {
    let f: Value = serde_json::from_str(include_str!("../kube-demo.json")).unwrap_or_default();
    let mut v = View {
        env: json!({"id": "env-k8s-demo", "name": "demo-cluster", "endpoint": "https://10.0.0.10:6443", "tags": ["production", "eu-west"], "kind": "kubernetes"}),
        ..View::default()
    };
    v.clusters = vec![v.env.clone()];
    v.read_at = crate::operations::now() - 3;
    for p in paths(tab, ns).into_iter().chain(["", "/namespaces/{ns}"]) {
        if p.starts_with("@/iam") || p.starts_with("@/users") {
            v.data.insert(p.to_string(), json!([{"id": "grp-dev", "name": "developers", "username": "alice"}]));
            continue;
        }
        let key = match p {
            "/metrics" => "/metrics?scope=cluster&range=1h".to_string(),
            "/namespaces/{ns}" => format!("/namespaces/{ns}"),
            _ => p.to_string(),
        };
        if let Some(x) = f.get(&key) {
            let mut x = x.clone();
            restamp(&mut x, &crate::infra::iso(v.read_at));
            if scoped(p) && !ns.is_empty() {
                filter_ns(&mut x, ns);
            }
            v.data.insert(p.to_string(), x);
        }
    }
    set_choice(|c| {
        c.cluster = v.id();
        c.tab = TABS.iter().position(|t| t.0 == tab).unwrap_or(0);
        c.ns = ns.to_string();
    });
    v
}

/// The demo's lists narrowed to one namespace, as the API does.
fn filter_ns(x: &mut Value, ns: &str) {
    let keep = |a: &mut Vec<Value>| a.retain(|i| i["namespace"].as_str().is_none_or(|n| n == ns));
    if let Some(a) = x.as_array_mut() {
        keep(a);
    }
    for k in ["workloads", "claims", "apps"] {
        if let Some(a) = x[k].as_array_mut() {
            keep(a);
        }
    }
}

/// A demo dialog over the page, by name.
/// The demo's reads as just made, as the web harness's.
fn restamp(x: &mut Value, at: &str) {
    match x {
        Value::Object(m) => {
            for (k, v) in m.iter_mut() {
                if k == "readAt" {
                    *v = json!(at);
                } else {
                    restamp(v, at);
                }
            }
        }
        Value::Array(a) => a.iter_mut().for_each(|v| restamp(v, at)),
        _ => {}
    }
}

pub fn demo_dialog(which: &str) -> Option<crate::forms::Form> {
    dialogs::demo(which)
}
