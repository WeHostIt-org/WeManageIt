//! Inventory as the web's page: Assets (what needs attention, nine filters,
//! the sortable table with its check boxes and pages), Projects, Matches
//! and, for administrators, Sources and Settings. New Asset, Import CSV,
//! Change N Selected, New and Edit Project are the shared form layer's
//! dialogs; the settings are its form inside the page. Exports save to the
//! Downloads folder, as a browser does. Deleting a project is permanent, so
//! it stays in the browser; an asset's own page is the browser's too.

use std::sync::Mutex;

use serde_json::{json, Value};
use slint::{ModelRc, SharedString, VecModel};
use wemanageit::Client;

use crate::forms::{Field, Form, Kind};
use crate::{AppState, InvAsset, InvBack, InvChip, InvChipRow, InvHardware, InvMatch, InvProject, InvSource, Picker};

/// Assets on a page, as the web's.
pub const LIMIT: usize = 50;
pub const STAGES: [&str; 4] = ["production", "staging", "development", "test"];
const LIFECYCLES: [&str; 7] = ["planned", "ordered", "in-stock", "deployed", "maintenance", "retired", "disposed"];
pub(crate) const CRITICALITY: [&str; 5] = ["", "Critical", "High", "Medium", "Low"];
const HEALTH: [(&str, &str); 5] = [("down", "Down"), ("degraded", "Degraded"), ("maintenance", "Maintenance"), ("ok", "OK"), ("unknown", "Unknown")];
const GROUP_BY: [(&str, &str); 8] = [
    ("", "No grouping"),
    ("kind", "Group by kind"),
    ("project", "Group by project"),
    ("owner", "Group by owner"),
    ("stage", "Group by stage"),
    ("server", "Group by Server"),
    ("workspace", "Group by workspace"),
    ("site", "Group by site"),
];
const STATES: [(&str, &str); 3] = [("present", "Present"), ("removed", "Removed"), ("any", "Any state")];
const MATCH_STATES: [(&str, &str); 4] = [("suggested", "To review"), ("accepted", "Accepted"), ("rejected", "Rejected"), ("all", "All")];

/// What the Assets tab asks for.
#[derive(Clone, PartialEq, Debug)]
pub struct Filters {
    pub query: String,
    pub kind: String,
    pub health: String,
    pub owner: String,
    pub project: String,
    pub stage: String,
    pub critical: String,
    pub group: String,
    pub state: String,
    pub sort: String,
    pub desc: bool,
    pub offset: usize,
    pub matches: String,
}

impl Default for Filters {
    fn default() -> Self {
        Filters {
            query: String::new(),
            kind: String::new(),
            health: String::new(),
            owner: String::new(),
            project: String::new(),
            stage: String::new(),
            critical: String::new(),
            group: String::new(),
            state: "present".into(),
            sort: "name".into(),
            desc: false,
            offset: 0,
            matches: "suggested".into(),
        }
    }
}

#[derive(Clone, Default)]
pub struct View {
    pub tab: usize,
    pub f: Filters,
    pub selected: Vec<String>,
    pub page: Value,
    pub kinds: Vec<Value>,
    pub groups: Vec<Value>,
    pub projects: Vec<Value>,
    pub matches: Vec<Value>,
    pub settings: Value,
    pub sources: Vec<Value>,
    pub backstage: Vec<Value>,
    pub repos: Vec<Value>,
    pub error: String,
    pub loaded: bool,
}

static VIEW: Mutex<Option<View>> = Mutex::new(None);

pub fn view() -> View {
    VIEW.lock().ok().and_then(|v| v.clone()).unwrap_or_default()
}

/// Keeps what was read for these filters; an answer for older filters is
/// dropped (a newer read is on its way).
pub fn keep(mut v: View) {
    if let Ok(mut slot) = VIEW.lock() {
        if let Some(old) = slot.as_ref() {
            if old.f != v.f || old.tab != v.tab {
                return;
            }
            v.selected = old.selected.clone();
        }
        *slot = Some(v);
    }
}

/// Changes what the page asks for or shows, as the user does.
pub fn change(f: impl FnOnce(&mut View)) {
    if let Ok(mut slot) = VIEW.lock() {
        let mut v = slot.take().unwrap_or_default();
        f(&mut v);
        *slot = Some(v);
    }
}

fn s(v: &Value, k: &str) -> String {
    v[k].as_str().unwrap_or_default().to_string()
}

fn n(v: &Value, k: &str) -> i64 {
    v[k].as_i64().unwrap_or_default()
}

/// The query of the Assets tab, as the web's.
pub fn params(f: &Filters) -> Vec<(&'static str, String)> {
    let mut p = vec![
        ("q", f.query.trim().to_string()),
        ("kind", f.kind.clone()),
        ("health", f.health.clone()),
        ("owner", f.owner.clone()),
        ("project", f.project.clone()),
        ("stage", f.stage.clone()),
        ("effectiveCriticality", f.critical.clone()),
        ("groupBy", f.group.clone()),
        ("state", f.state.clone()),
        ("sort", f.sort.clone()),
        ("order", if f.desc { "desc" } else { "asc" }.into()),
    ];
    p.retain(|(_, v)| !v.is_empty());
    p
}

async fn get(client: &Client, path: &str, query: &[(&str, &str)]) -> Result<Value, String> {
    client.call("GET", path, query, None).await.map_err(|e| crate::pages::explain(&e))
}

fn list(v: Result<Value, String>) -> Vec<Value> {
    v.ok().and_then(|v| v.as_array().cloned()).unwrap_or_default()
}

/// Reads what the shown tab needs, with the kinds, groups and projects the
/// filters and forms choose from.
pub async fn fetch(client: &Client, tab: usize, f: Filters) -> View {
    let mut v = View { tab, f: f.clone(), loaded: true, ..Default::default() };
    let (kinds, groups, projects) =
        tokio::join!(get(client, "/api/inventory/kinds", &[]), get(client, "/api/iam/groups", &[]), get(client, "/api/inventory/projects", &[]));
    v.kinds = kinds.ok().and_then(|k| k["kinds"].as_array().cloned()).unwrap_or_default();
    v.groups = list(groups);
    match projects {
        Ok(p) => v.projects = p.as_array().cloned().unwrap_or_default(),
        Err(e) if tab == 1 => v.error = e,
        Err(_) => {}
    }
    match tab {
        0 => {
            let mut q = params(&f);
            q.push(("limit", LIMIT.to_string()));
            q.push(("offset", f.offset.to_string()));
            let q: Vec<(&str, &str)> = q.iter().map(|(k, x)| (*k, x.as_str())).collect();
            match get(client, "/api/inventory/assets", &q).await {
                Ok(p) => v.page = p,
                Err(e) => v.error = e,
            }
        }
        2 => match get(client, "/api/inventory/matches", &[("state", f.matches.as_str())]).await {
            Ok(m) => v.matches = m.as_array().cloned().unwrap_or_default(),
            Err(e) => v.error = e,
        },
        3 => {
            let (settings, sources, backstage, repos) = tokio::join!(
                get(client, "/api/inventory/settings", &[]),
                get(client, "/api/inventory/sources", &[]),
                get(client, "/api/inventory/backstage", &[]),
                get(client, "/api/git/repositories", &[])
            );
            match settings {
                Ok(x) => v.settings = x,
                Err(e) => v.error = e,
            }
            v.sources = list(sources);
            v.backstage = backstage.ok().and_then(|b| b["repositories"].as_array().cloned()).unwrap_or_default();
            v.repos = list(repos);
        }
        _ => {}
    }
    v
}

fn kind_label(v: &View, k: &str) -> String {
    v.kinds.iter().find(|x| x["kind"] == k).map(|x| s(x, "label")).filter(|l| !l.is_empty()).unwrap_or_else(|| crate::rows::title_case(k))
}

/// The filters' choices: (id, [(value, label)], chosen value), in the web's
/// order; the first six are the first line.
/// A filter: its id, its options (value, label) and the chosen value.
pub type Choice = (&'static str, Vec<(String, String)>, String);

pub fn pickers(v: &View) -> Vec<Choice> {
    let o = |a: &[(&str, &str)]| a.iter().map(|(x, l)| (x.to_string(), l.to_string())).collect::<Vec<_>>();
    let mut kinds: Vec<(String, String)> = v.page["kinds"]
        .as_object()
        .map(|m| m.iter().map(|(k, c)| (k.clone(), format!("{} ({})", kind_label(v, k), c.as_i64().unwrap_or(0)))).collect())
        .unwrap_or_default();
    kinds.sort_by_key(|(k, _)| kind_label(v, k));
    kinds.insert(0, (String::new(), "All kinds".into()));
    let mut health = o(&[("", "Any health")]);
    health.extend(o(&HEALTH));
    let mut owner = o(&[("", "Any owner"), ("none", "No owner")]);
    owner.extend(v.groups.iter().map(|g| (s(g, "id"), s(g, "name"))));
    let mut project = o(&[("", "Any project"), ("none", "No project")]);
    project.extend(v.projects.iter().map(|p| (s(p, "id"), s(p, "name"))));
    let mut stage = o(&[("", "Any stage")]);
    stage.extend(STAGES.iter().map(|x| (x.to_string(), x.to_string())));
    let mut crit = o(&[("", "Any criticality")]);
    crit.extend((1..=4).map(|c| (c.to_string(), format!("{c} · {} or higher", CRITICALITY[c]))));
    let f = &v.f;
    vec![
        ("kind", kinds, f.kind.clone()),
        ("health", health, f.health.clone()),
        ("owner", owner, f.owner.clone()),
        ("project", project, f.project.clone()),
        ("stage", stage, f.stage.clone()),
        ("critical", crit, f.critical.clone()),
        ("group", o(&GROUP_BY), f.group.clone()),
        ("state", o(&STATES), f.state.clone()),
        ("matches", o(&MATCH_STATES), f.matches.clone()),
    ]
}

/// Chooses a filter's option; the page starts again at its first page with
/// nothing selected.
pub fn pick(id: &str, i: usize) {
    let v = view();
    let Some(value) = pickers(&v).into_iter().find(|p| p.0 == id).and_then(|p| p.1.get(i).map(|o| o.0.clone())) else { return };
    change(|v| {
        let f = &mut v.f;
        match id {
            "kind" => f.kind = value,
            "health" => f.health = value,
            "owner" => f.owner = value,
            "project" => f.project = value,
            "stage" => f.stage = value,
            "critical" => f.critical = value,
            "group" => f.group = value,
            "state" => f.state = value,
            "matches" => f.matches = value,
            _ => {}
        }
        f.offset = 0;
        v.selected.clear();
    });
}

/// A heading sorts by its field; again reverses it.
pub fn sort(field: &str) {
    change(|v| {
        if v.f.sort == field {
            v.f.desc = !v.f.desc;
        } else {
            v.f.sort = field.to_string();
            v.f.desc = false;
        }
        v.f.offset = 0;
        v.selected.clear();
    });
}

fn items(v: &View) -> Vec<Value> {
    v.page["items"].as_array().cloned().unwrap_or_default()
}

/// The asset in this row.
pub fn asset(i: i32) -> Option<Value> {
    items(&view()).get(i.max(0) as usize).cloned()
}

/// Ticks or clears a row; row -1 is every row on the page.
pub fn check(i: i32, on: bool) {
    change(|v| {
        let ids: Vec<String> =
            if i < 0 { items(v).iter().map(|a| s(a, "id")).collect() } else { items(v).get(i as usize).map(|a| vec![s(a, "id")]).unwrap_or_default() };
        if i < 0 && !on {
            v.selected.clear();
        }
        for id in ids {
            v.selected.retain(|x| *x != id);
            if on {
                v.selected.push(id);
            }
        }
    });
}

/// Characters a line of the attention panel holds before the next wraps.
const PER_LINE: usize = 170;

fn chip_rows(chips: Vec<InvChip>) -> Vec<InvChipRow> {
    let mut rows: Vec<Vec<InvChip>> = vec![];
    let mut used = 0;
    for c in chips {
        let len = c.lead.chars().count() + c.rest.chars().count() + c.bad.chars().count() + c.warn.chars().count() + 4;
        if rows.is_empty() || used + len > PER_LINE {
            rows.push(vec![]);
            used = 0;
        }
        used += len;
        if let Some(r) = rows.last_mut() {
            r.push(c);
        }
    }
    rows.into_iter().map(|r| InvChipRow { items: ModelRc::new(VecModel::from(r)) }).collect()
}

/// What needs attention: (count, words, what clicking it does).
pub fn attention(a: &Value) -> Vec<(i64, String, &'static str)> {
    let (m, c) = (n(a, "matches"), n(a, "conflicts"));
    [
        (n(a, "noOwner"), "critical assets without an owner".to_string(), "unowned"),
        (n(a, "unprotected"), "critical assets without working backups".into(), ""),
        (n(a, "unwatched"), "critical assets without monitors".into(), ""),
        (n(a, "warrantyEnding"), "warranties ending within 90 days".into(), "hardware"),
        (n(a, "suggestedEdges"), "suggested relationships to review".into(), ""),
        (m + c, if c > 0 { format!("identity matches ({c} conflicts)") } else { "identity matches to review".into() }, ""),
        (n(a, "staleEdges"), "manual relationships to removed assets".into(), ""),
    ]
    .into_iter()
    .filter(|x| x.0 > 0)
    .collect()
}

fn health_tone(h: &str) -> i32 {
    match h {
        "ok" => 0,
        "down" => 1,
        "degraded" => 2,
        _ => 3,
    }
}

pub fn row(v: &View, a: &Value) -> InvAsset {
    let h = s(a, "health");
    let label = HEALTH.iter().find(|x| x.0 == h).map(|x| x.1).unwrap_or("Unknown");
    let (own, eff) = (n(a, "criticality"), n(a, "effectiveCriticality"));
    let shown = if eff > 0 { eff } else { own };
    let tags: Vec<SharedString> = a["tags"].as_array().into_iter().flatten().filter_map(Value::as_str).map(SharedString::from).collect();
    let id = s(a, "id");
    let facets = n(a, "facets");
    let dash = |x: String| if x.is_empty() { "—".to_string() } else { x };
    InvAsset {
        health: label.into(),
        tone: health_tone(&h),
        risk: a["atRisk"] == true && h != "down",
        name: s(a, "name").into(),
        sources: if facets > 1 { format!("· {facets} sources") } else { String::new() }.into(),
        removed: s(a, "state") != "present" && !s(a, "state").is_empty(),
        kind: kind_label(v, &s(a, "kind")).into(),
        place: dash(s(a, "location")).into(),
        owner: dash(s(&a["owner"], "name")).into(),
        project: dash(s(&a["project"], "name")).into(),
        stage: dash(s(a, "stage")).into(),
        crit: if shown > 0 { format!("{shown} · {}", CRITICALITY[shown.clamp(1, 4) as usize]) } else { "—".into() }.into(),
        crit_tone: if shown == 0 { -1 } else { shown as i32 },
        crit_note: if own > 0 && own != eff { format!(" (set {own})") } else { String::new() }.into(),
        more: if tags.len() > 4 { format!("+{}", tags.len() - 4) } else { String::new() }.into(),
        tags: ModelRc::new(VecModel::from(tags.into_iter().take(4).collect::<Vec<_>>())),
        checked: v.selected.contains(&id),
    }
}

/// When a time was, as the web's toLocaleString (11/20/2026, 4:41:00 AM).
pub fn when(iso: &str, offset: i64) -> String {
    if iso.is_empty() {
        return "—".into();
    }
    crate::hosts::when(iso, offset)
}

/// The tab labels: Sources and Settings is the administrators'.
pub fn tabs(admin: bool) -> Vec<SharedString> {
    let mut t: Vec<SharedString> = vec!["Assets".into(), "Projects".into(), "Matches".into()];
    if admin {
        t.push("Sources and Settings".into());
    }
    t
}

pub fn draw(st: &AppState, v: &View, admin: bool, offset: i64) {
    st.set_inv_on(true);
    st.set_inv_loaded(v.loaded);
    st.set_inv_admin(admin);
    st.set_inv_tabs(ModelRc::new(VecModel::from(tabs(admin))));
    st.set_inv_tab(v.tab as i32);
    st.set_inv_error(v.error.as_str().into());
    let pick: Vec<Picker> = pickers(v)
        .into_iter()
        .map(|(id, o, chosen)| Picker {
            id: id.into(),
            chosen: o.iter().position(|x| x.0 == chosen).unwrap_or(0) as i32,
            options: ModelRc::new(VecModel::from(o.into_iter().map(|x| SharedString::from(x.1)).collect::<Vec<_>>())),
        })
        .collect();
    st.set_inv_pickers(ModelRc::new(VecModel::from(pick)));
    if st.get_inv_query().as_str() != v.f.query {
        st.set_inv_query(v.f.query.as_str().into());
    }
    // Assets.
    let att = attention(&v.page["attention"]);
    st.set_inv_attention(ModelRc::new(VecModel::from(chip_rows(
        att.into_iter()
            .map(|(c, words, act)| InvChip { lead: c.to_string().into(), rest: words.into(), link: act.into(), bad: "".into(), warn: "".into() })
            .collect(),
    ))));
    let groups: Vec<InvChip> = if v.f.group.is_empty() {
        vec![]
    } else {
        v.page["groups"]
            .as_array()
            .into_iter()
            .flatten()
            .map(|g| {
                let (d, w) = (n(&g["health"], "down"), n(&g["health"], "degraded"));
                InvChip {
                    lead: s(g, "label").into(),
                    rest: n(g, "count").to_string().into(),
                    link: "".into(),
                    bad: if d > 0 { format!(" · {d} down") } else { String::new() }.into(),
                    warn: if w > 0 { format!(" · {w} degraded") } else { String::new() }.into(),
                }
            })
            .collect()
    };
    st.set_inv_groups(ModelRc::new(VecModel::from(chip_rows(groups))));
    let list = items(v);
    let rows: Vec<InvAsset> = list.iter().map(|a| row(v, a)).collect();
    st.set_inv_all(!list.is_empty() && list.iter().all(|a| v.selected.contains(&s(a, "id"))));
    st.set_inv_rows(ModelRc::new(VecModel::from(rows)));
    st.set_inv_selected(v.selected.len() as i32);
    st.set_inv_sort(v.f.sort.as_str().into());
    st.set_inv_desc(v.f.desc);
    let total = n(&v.page, "total").max(0) as usize;
    let filtered = !(v.f.query.trim().is_empty()
        && v.f.kind.is_empty()
        && v.f.health.is_empty()
        && v.f.owner.is_empty()
        && v.f.project.is_empty()
        && v.f.stage.is_empty()
        && v.f.critical.is_empty());
    st.set_inv_empty(
        if v.page.is_object() && total == 0 {
            if filtered {
                "Try other filters."
            } else {
                "Assets appear as WeManageIt collects Servers, Stacks, containers, clusters and the rest; collection runs every few minutes."
            }
        } else {
            ""
        }
        .into(),
    );
    let o = v.f.offset;
    st.set_inv_pager(
        if total <= LIMIT && o == 0 { String::new() } else { format!("{}–{} of {total}", if total == 0 { 0 } else { o + 1 }, total.min(o + LIMIT)) }.into(),
    );
    st.set_inv_prev(o > 0);
    st.set_inv_next(o + LIMIT < total);
    // Projects.
    let group_name = |id: &str| v.groups.iter().find(|g| g["id"] == id).map(|g| s(g, "name")).filter(|x| !x.is_empty()).unwrap_or_else(|| "—".into());
    let projects: Vec<InvProject> = v
        .projects
        .iter()
        .map(|p| InvProject {
            name: s(p, "name").into(),
            description: Some(s(p, "description")).filter(|x| !x.is_empty()).unwrap_or_else(|| "—".into()).into(),
            owner: group_name(&s(p, "ownerGroup")).into(),
            assets: n(p, "assets").to_string().into(),
        })
        .collect();
    st.set_inv_projects(ModelRc::new(VecModel::from(projects)));
    // Matches.
    let matches: Vec<InvMatch> = v
        .matches
        .iter()
        .map(|m| {
            let ids: Vec<String> = m["identifiers"].as_array().into_iter().flatten().map(|i| format!("{}={}", s(i, "scheme"), s(i, "value"))).collect();
            InvMatch {
                a: s(&m["a"], "name").into(),
                a_kind: format!(" ({}) and ", s(m, "aKind")).into(),
                b: s(&m["b"], "name").into(),
                b_kind: format!(" ({})", s(m, "bKind")).into(),
                ids: if ids.is_empty() { "—".into() } else { ids.join(", ") }.into(),
                state: if m["conflict"] == true { "Conflict".into() } else { s(m, "state") }.into(),
                conflict: m["conflict"] == true,
                open: s(m, "state") == "suggested",
            }
        })
        .collect();
    st.set_inv_match_empty(v.loaded && v.tab == 2 && v.matches.is_empty() && v.error.is_empty());
    st.set_inv_matches(ModelRc::new(VecModel::from(matches)));
    // Sources and Settings.
    let sources: Vec<InvSource> = v
        .sources
        .iter()
        .map(|x| {
            let unreachable = x["unreachable"].as_array().map(Vec::len).unwrap_or(0);
            let error = s(x, "error");
            InvSource {
                name: s(x, "source").into(),
                last: when(&s(x, "lastFinished"), offset).into(),
                ms: if n(x, "durationMs") > 0 { format!("({} ms)", n(x, "durationMs")) } else { String::new() }.into(),
                assets: n(x, "assets").to_string().into(),
                edges: n(x, "edges").to_string().into(),
                error: error.as_str().into(),
                problem: if unreachable > 0 {
                    format!("{}{unreachable} unreachable", if error.is_empty() { "" } else { " " })
                } else if error.is_empty() {
                    "—".into()
                } else {
                    String::new()
                }
                .into(),
            }
        })
        .collect();
    st.set_inv_sources(ModelRc::new(VecModel::from(sources)));
    st.set_inv_repos(ModelRc::new(VecModel::from(v.repos.iter().map(|r| SharedString::from(s(r, "name"))).collect::<Vec<_>>())));
    let back: Vec<InvBack> = v
        .backstage
        .iter()
        .map(|r| {
            let errors: Vec<&str> = r["errors"].as_array().into_iter().flatten().filter_map(Value::as_str).collect();
            InvBack {
                repo: v.repos.iter().position(|x| x["id"] == r["repositoryId"]).map(|i| i as i32).unwrap_or(-1),
                paths: r["paths"].as_array().into_iter().flatten().filter_map(Value::as_str).collect::<Vec<_>>().join(", ").into(),
                note: format!("{} entities{}", n(r, "entities"), if errors.is_empty() { String::new() } else { format!(" · {}", errors.join("; ")) }).into(),
            }
        })
        .collect();
    st.set_inv_backstage(ModelRc::new(VecModel::from(back)));
}

pub fn clear(st: &AppState) {
    st.set_inv_on(false);
    st.set_hw_on(false);
    crate::monitoring::clear(st);
    crate::templates::clear(st);
    crate::servicemap::clear(st);
    crate::stacks::clear(st);
    crate::kube::clear(st);
}

/// Backstage Catalog Import's rows, edited in place until Save Import.
pub fn back_edit(i: i32, repo: Option<i32>, paths: Option<String>) {
    change(|v| {
        let repo_id = repo.and_then(|r| v.repos.get(r.max(0) as usize)).map(|r| r["id"].clone());
        if let Some(row) = v.backstage.get_mut(i.max(0) as usize) {
            if let Some(id) = repo_id {
                row["repositoryId"] = id;
            }
            if let Some(p) = paths {
                row["paths"] = json!(p.split(',').map(str::trim).filter(|x| !x.is_empty()).collect::<Vec<_>>());
            }
        }
    });
}

pub fn back_add() {
    change(|v| {
        let id = v.repos.first().map(|r| r["id"].clone()).unwrap_or(json!(""));
        v.backstage.push(json!({ "repositoryId": id, "paths": ["catalog-info.yaml"], "entities": 0, "errors": [] }));
    });
}

pub fn back_remove(i: i32) {
    change(|v| {
        if (i as usize) < v.backstage.len() {
            v.backstage.remove(i as usize);
        }
    });
}

fn opts(a: &[(&str, &str)]) -> Vec<(String, String)> {
    a.iter().map(|(x, l)| (x.to_string(), l.to_string())).collect()
}

fn crit_opts(first: &[(&str, &str)]) -> Vec<(String, String)> {
    let mut o = opts(first);
    o.extend((1..=4).map(|c| (c.to_string(), format!("{c} · {}", CRITICALITY[c]))));
    o
}

fn group_opts(first: &[(&str, &str)], groups: &[Value]) -> Vec<(String, String)> {
    let mut o = opts(first);
    o.extend(groups.iter().map(|g| (s(g, "id"), s(g, "name"))));
    o
}

fn number(v: &Value) -> Value {
    v.as_str().and_then(|x| x.parse::<i64>().ok()).map(Value::from).unwrap_or(json!(0))
}

fn tags_of(t: &str) -> Value {
    json!(t.split(',').map(str::trim).filter(|x| !x.is_empty()).collect::<Vec<_>>())
}

/// New Asset: a service, hardware or an external service.
pub fn new_asset_form(groups: &[Value]) -> Form {
    let mut life = opts(&[("", "Not set")]);
    life.extend(LIFECYCLES.iter().map(|l| (l.to_string(), l.to_string())));
    let mut f = Form::new(
        "inv-new",
        "New Asset",
        "POST",
        "/api/inventory/assets",
        vec![
            Field::new("kind", "Kind", Kind::Select(opts(&[("service", "Service"), ("hardware", "Hardware"), ("external", "External service")]))).hint(
                "Services group components; hardware is equipment WeManageIt does not discover; external assets are SaaS and third parties you depend on.",
            ),
            Field::text("name", "Name").required().valid(|t| t.chars().count() <= 120, "Keep it to 120 characters."),
            Field::new("ownerGroup", "Owner", Kind::Select(group_opts(&[("", "No owner")], groups))),
            Field::new("criticality", "Criticality", Kind::Select(crit_opts(&[("0", "None")]))),
            Field::new("lifecycle", "Lifecycle", Kind::Select(life)),
        ],
    );
    f.submit = "Create".into();
    f.done = "Asset created.".into();
    f.adjust = |f| {
        let hardware = f.get("kind").map(|k| k.chosen == 1).unwrap_or(false);
        if let Some(x) = f.field("lifecycle") {
            x.hidden = !hardware;
        }
    };
    f.shape = |_, body| {
        let o = body.as_object().cloned().unwrap_or_default();
        *body = json!({
            "kind": o.get("kind").cloned().unwrap_or(json!("service")),
            "name": o.get("name").cloned().unwrap_or(json!("")),
            "attributes": {
                "ownerGroup": o.get("ownerGroup").cloned().unwrap_or(json!("")),
                "criticality": number(o.get("criticality").unwrap_or(&json!("0"))),
                "lifecycle": o.get("lifecycle").cloned().unwrap_or(json!("")),
                "tags": [],
                "links": [],
            },
        });
    };
    // The web opens the new asset's page.
    f.answer = Some(|a| {
        let id = s(a, "id");
        if !id.is_empty() {
            crate::on_ui(move |app, _| app.open_browser(&format!("/#inventory/asset/{}", crate::search::encode(&id))));
        }
        Ok("Asset created.".into())
    });
    f
}

/// Change N Selected: what to change on every selected asset ("-" keeps).
pub fn bulk_form(ids: &[String], groups: &[Value], projects: &[Value]) -> Form {
    let mut stage = opts(&[("-", "Keep"), ("", "None")]);
    stage.extend(STAGES.iter().map(|x| (x.to_string(), x.to_string())));
    let mut project = opts(&[("-", "Keep"), ("", "No project")]);
    project.extend(projects.iter().map(|p| (s(p, "id"), s(p, "name"))));
    let mut f = Form::new(
        "inv-bulk",
        &format!("Change {} Assets", ids.len()),
        "PUT",
        "/api/inventory/bulk",
        vec![
            Field::new("ownerGroup", "Owner", Kind::Select(group_opts(&[("-", "Keep"), ("", "No owner")], groups))),
            Field::new("projectId", "Project", Kind::Select(project)),
            Field::new("criticality", "Criticality", Kind::Select(crit_opts(&[("-", "Keep"), ("0", "None")]))),
            Field::new("stage", "Stage", Kind::Select(stage)),
            Field::text("addTags", "Add tags").hint("Comma separated."),
            Field::text("removeTags", "Remove tags").hint("Comma separated."),
        ],
    );
    f.data = json!({ "ids": ids });
    f.submit = "Apply".into();
    f.shape = |f, body| {
        let mut b = json!({ "ids": f.data["ids"].clone() });
        for k in ["ownerGroup", "projectId", "stage"] {
            if body[k] != "-" {
                b[k] = body[k].clone();
            }
        }
        if body["criticality"] != "-" {
            b["criticality"] = number(&body["criticality"]);
        }
        b["addTags"] = tags_of(body["addTags"].as_str().unwrap_or_default());
        b["removeTags"] = tags_of(body["removeTags"].as_str().unwrap_or_default());
        *body = b;
    };
    f.answer = Some(|a| {
        crate::on_ui(|app, _| app.inv_changed());
        Ok(changed(a))
    });
    f
}

/// What Change N Selected did, as the web says it.
pub fn changed(a: &Value) -> String {
    let refused = a["refused"].as_object().cloned().unwrap_or_default();
    let mut why: Vec<String> = vec![];
    for r in refused.values().filter_map(Value::as_str) {
        if !why.iter().any(|x| x == r) {
            why.push(r.to_string());
        }
    }
    let mut t = format!("Changed {}.", n(a, "changed"));
    if !refused.is_empty() {
        t.push_str(&format!(" {} left unchanged: {}.", refused.len(), why.join(", ")));
    }
    t
}

const IMPORT: &str = "A header row names the columns: name (required), kind (hardware, service or external), manufacturer, model, serial, assetTag, supplier, orderRef, purchaseDate, cost, currency, warrantyEnd, supportEnd, endOfLife, site, location, rack, rackUnit, lifecycle, stage, criticality, notes, tags (separated by ;) and description. Rows with an existing asset tag or serial update that asset.";

/// Import Assets From CSV: Check tries it, Import does it.
pub fn import_form() -> Form {
    let mut f = Form::new("inv-import", "Import Assets From CSV", "POST", "/api/inventory/import", vec![Field::new("csv", "CSV", Kind::Multi).required()]);
    f.intro = IMPORT.into();
    f.submit = "Import".into();
    f.cancel = "Close".into();
    f.stay = true;
    f.wide = true;
    f.buttons = vec![("inv-import-file", "Choose File".into()), ("inv-import-check", "Check".into())];
    f.shape = |_, body| body["dryRun"] = json!(false);
    f.answer = Some(|a| {
        crate::on_ui(|app, _| app.inv_changed());
        Ok(imported(a))
    });
    f
}

/// What an import did or would do, with each refused row.
pub fn imported(a: &Value) -> String {
    let dry = a["dryRun"] == true;
    let mut t =
        format!("{} {}, {} {}.", if dry { "Would create" } else { "Created" }, n(a, "created"), if dry { "would update" } else { "updated" }, n(a, "updated"));
    for e in a["errors"].as_array().into_iter().flatten() {
        t.push_str(&format!("\nRow {}: {}", n(e, "row"), s(e, "message")));
    }
    t
}

/// New Project, or Edit Project.
pub fn project_form(p: Option<&Value>, groups: &[Value]) -> Form {
    let p = p.cloned().unwrap_or(Value::Null);
    let id = s(&p, "id");
    let mut owner = Field::new("ownerGroup", "Owner group", Kind::Select(group_opts(&[("", "None")], groups)));
    owner.choose(&s(&p, "ownerGroup"));
    let mut f = Form::new(
        "inv-project",
        if id.is_empty() { "New Project" } else { "Edit Project" },
        if id.is_empty() { "POST" } else { "PUT" },
        if id.is_empty() { "/api/inventory/projects".to_string() } else { format!("/api/inventory/projects/{}", crate::search::encode(&id)) },
        vec![
            Field::text("name", "Name").required().value(&s(&p, "name")).valid(|t| t.chars().count() <= 80, "Keep it to 80 characters."),
            Field::new("description", "Description", Kind::Multi)
                .value(&s(&p, "description"))
                .valid(|t| t.chars().count() <= 500, "Keep it to 500 characters."),
            owner,
        ],
    );
    f.submit = "Save".into();
    f.done = "Project saved.".into();
    f
}

/// The inventory settings, as a form inside the page.
pub fn settings_form(x: &Value) -> Form {
    let check = |key: &'static str, label: &str, on: bool| {
        let mut f = Field::new(key, label, Kind::Check);
        f.on = on;
        f
    };
    let mut seconds = Field::new("collectSeconds", "Collect every (seconds)", Kind::Number)
        .hint("60 to 3600. Modules also ask for collection after their own changes.")
        .value(&n(x, "collectSeconds").to_string())
        .valid(|t| t.trim().parse::<i64>().map(|n| (60..=3600).contains(&n)).unwrap_or(false), "Enter 60 to 3600 seconds.");
    seconds.required = false;
    let mut owner = opts(&[("0", "1 only (default)")]);
    owner.extend((1..=4).map(|c| (c.to_string(), format!("{c} or higher"))));
    let mut owner = Field::new("requireOwnerFor", "List unowned assets as needing attention at criticality", Kind::Select(owner));
    owner.choose(&n(x, "requireOwnerFor").to_string());
    let mut typed = opts(&[("0", "Off")]);
    typed.extend((1..=4).map(|c| (c.to_string(), format!("{c} or higher"))));
    let mut typed = Field::new("impactPolicy.typedConfirmation", "Typed confirmation when impact reaches criticality", Kind::Select(typed));
    typed.choose(&n(&x["impactPolicy"], "typedConfirmation").to_string());
    let days: Vec<String> = x["warrantyAlertDays"].as_array().into_iter().flatten().map(|d| d.to_string()).collect();
    let mut f = Form::new(
        "inv-settings",
        "Inventory Settings",
        "PUT",
        "/api/inventory/settings",
        vec![
            Field::new("", "Collection", Kind::Note),
            seconds,
            check(
                "inference",
                "Suggest relationships from address-like environment variables (only their host is read; values of secret-looking names never are)",
                x["inference"] == true,
            ),
            check("networkInference", "Suggest relationships from shared container networks (noisy; off by default)", x["networkInference"] == true),
            check(
                "dnsEnrichment",
                "Resolve domains to find the Servers they point to (lookups only, through the probe guard; nothing connects)",
                x["dnsEnrichment"] == true,
            ),
            Field::new("", "Warranty and Ownership", Kind::Note),
            Field::text("warrantyAlertDays", "Warranty alerts (days before the end)").hint("Up to four values, comma separated.").value(&days.join(", ")),
            owner,
            Field::new("", "Impact Policy", Kind::Note).hint(
                "Impact is shown before disruptive operations. These rules add friction; they never replace step-up or approvals. All are off by default.",
            ),
            typed,
            check("impactPolicy.requireReason", "Require a reason when anything of criticality 1 goes down", x["impactPolicy"]["requireReason"] == true),
            check(
                "impactPolicy.blockUnattended",
                "Block unattended plan runs whose impact got worse than when they were approved",
                x["impactPolicy"]["blockUnattended"] == true,
            ),
        ],
    );
    f.base = x.clone();
    f.submit = "Save Settings".into();
    f.done = "Saved".into();
    f.inline = true;
    f.stay = true;
    f.shape = |_, body| {
        body["collectSeconds"] = number(&body["collectSeconds"].as_i64().map(|n| json!(n.to_string())).unwrap_or_else(|| body["collectSeconds"].clone()));
        let days: Vec<i64> =
            body["warrantyAlertDays"].as_str().unwrap_or_default().split(',').filter_map(|d| d.trim().parse().ok()).filter(|d| *d > 0).collect();
        body["warrantyAlertDays"] = json!(days);
        body["requireOwnerFor"] = number(&body["requireOwnerFor"]);
        body["impactPolicy"]["typedConfirmation"] = number(&body["impactPolicy"]["typedConfirmation"]);
    };
    f
}

/// The demo: the web harness's own inventory.
pub fn demo(tab: usize, now: i64) -> View {
    let mut d: Value = serde_json::from_str(include_str!("inventory-demo.json")).unwrap_or_default();
    crate::infra::times(&mut d, now);
    let assets = d["assets"].as_array().cloned().unwrap_or_default();
    let mut kinds = serde_json::Map::new();
    for a in &assets {
        let k = s(a, "kind");
        let c = kinds.get(&k).and_then(Value::as_i64).unwrap_or(0) + 1;
        kinds.insert(k, json!(c));
    }
    let arr = |k: &str| d[k].as_array().cloned().unwrap_or_default();
    View {
        tab,
        f: Filters::default(),
        selected: vec![],
        page: json!({ "items": assets, "total": assets.len(), "offset": 0, "limit": LIMIT, "kinds": kinds, "groups": [], "attention": d["attention"] }),
        kinds: arr("kinds"),
        groups: arr("groups"),
        projects: arr("projects"),
        matches: arr("matches"),
        settings: d["settings"].clone(),
        sources: arr("sources"),
        backstage: d["backstage"]["repositories"].as_array().cloned().unwrap_or_default(),
        repos: arr("repositories"),
        error: String::new(),
        loaded: true,
    }
}

/// What the page's buttons, filters and rows do.
impl crate::App {
    /// Draws the page, and keeps the settings form in it on Sources and
    /// Settings.
    pub(crate) fn redraw_inv(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = slint::ComponentHandle::global::<AppState>(&ui);
        let v = view();
        let admin = crate::operations::is_admin(&s);
        draw(&s, &v, admin, wmi_desktop_platform::utc_offset_minutes() as i64);
        let settings = self.form.borrow().as_ref().is_some_and(|f| f.title == "Inventory Settings");
        if v.tab == 3 && admin && v.settings.is_object() && self.form.borrow().is_none() {
            *self.form.borrow_mut() = Some(settings_form(&v.settings));
            self.form_paint(true);
        }
        if v.tab != 3 && settings {
            self.close_form();
        }
    }

    pub(crate) fn inv_tab(&self, i: i32) {
        change(|v| {
            v.tab = i.max(0) as usize;
            v.loaded = false;
            v.error.clear();
        });
        self.redraw_inv();
        self.load();
    }

    pub(crate) fn inv_query(&self, text: &str) {
        change(|v| {
            v.f.query = text.to_string();
            v.f.offset = 0;
            v.selected.clear();
        });
        self.load();
    }

    pub(crate) fn inv_pick(&self, id: &str, i: i32) {
        pick(id, i.max(0) as usize);
        self.redraw_inv();
        self.load();
    }

    pub(crate) fn inv_sort(&self, field: &str) {
        sort(field);
        self.redraw_inv();
        self.load();
    }

    pub(crate) fn inv_check(&self, i: i32, on: bool) {
        check(i, on);
        self.redraw_inv();
    }

    pub(crate) fn inv_page(&self, step: i32) {
        change(|v| {
            let o = v.f.offset as i64 + step as i64 * LIMIT as i64;
            v.f.offset = o.max(0) as usize;
        });
        self.load();
    }

    /// An asset's own page is the browser's.
    pub(crate) fn inv_open(&self, i: i32) {
        if let Some(a) = asset(i) {
            self.open_browser(&format!("/#inventory/asset/{}", crate::search::encode(&s(&a, "id"))));
        }
    }

    /// What needs attention: unowned critical assets filter the list;
    /// warranties open Hardware.
    pub(crate) fn inv_attend(&self, what: &str) {
        match what {
            "unowned" => {
                change(|v| {
                    v.f.owner = "none".into();
                    v.f.critical = "1".into();
                    v.f.offset = 0;
                    v.selected.clear();
                });
                self.redraw_inv();
                self.load();
            }
            "hardware" => self.choose_section(crate::Section::Hardware),
            _ => {}
        }
    }

    pub(crate) fn inv_act(&self, what: &str) {
        let v = view();
        match what {
            "bulk" if !v.selected.is_empty() => self.open_form(bulk_form(&v.selected, &v.groups, &v.projects)),
            "export-csv" => self.inv_export("csv"),
            "export-json" => self.inv_export("json"),
            "import" => self.open_form(import_form()),
            "new" => self.open_form(new_asset_form(&v.groups)),
            "new-project" => self.open_form(project_form(None, &v.groups)),
            _ => {}
        }
    }

    /// Export CSV or JSON: what the filters show, saved to Downloads.
    fn inv_export(&self, format: &'static str) {
        let Some(client) = self.client() else { return };
        let mut q = params(&view().f);
        q.insert(0, ("format", format.to_string()));
        self.summary(format!("Exporting inventory.{format}…"));
        self.rt.spawn(async move {
            let q: Vec<(&str, &str)> = q.iter().map(|(k, x)| (*k, x.as_str())).collect();
            let result = client.download("/api/inventory/export", &q).await;
            crate::on_ui(move |app, _| match result {
                Ok(bytes) => match wmi_desktop_platform::save_download(&format!("inventory.{format}"), &bytes) {
                    Ok(name) => app.summary(format!("Saved {name} to Downloads.")),
                    Err(e) => app.summary(format!("Not saved: {e}")),
                },
                Err(e) => app.summary(format!("Not exported: {}", crate::pages::explain(&e))),
            });
        });
    }

    /// After Change N Selected or an import: nothing selected, read again.
    pub(crate) fn inv_changed(&self) {
        change(|v| v.selected.clear());
        self.load();
    }

    /// Choose File in Import Assets From CSV: the file's text fills CSV.
    pub(crate) fn inv_import_file(&self) {
        let Some(path) = wmi_desktop_platform::pick_file("Choose a CSV File", "CSV files", "*.csv") else { return };
        let text = match std::fs::metadata(&path) {
            Ok(m) if m.len() > 10 * 1024 * 1024 => Err("The file is over 10 MB.".to_string()),
            Ok(_) => std::fs::read(&path).map(|b| String::from_utf8_lossy(&b).into_owned()).map_err(|e| e.to_string()),
            Err(e) => Err(e.to_string()),
        };
        if let Some(f) = self.form.borrow_mut().as_mut() {
            match text {
                Ok(t) => {
                    if let Some(x) = f.field("csv") {
                        x.value = t;
                    }
                    f.error.clear();
                }
                Err(e) => f.error = format!("Not read: {e}"),
            }
        }
        self.form_paint(true);
    }

    /// Check in Import Assets From CSV: what the import would do.
    pub(crate) fn inv_import_check(&self) {
        let Some(client) = self.client() else { return };
        let csv = self.form.borrow().as_ref().and_then(|f| f.get("csv").map(|x| x.value.clone())).unwrap_or_default();
        if csv.trim().is_empty() {
            return;
        }
        if let Some(f) = self.form.borrow_mut().as_mut() {
            f.busy = true;
            f.error.clear();
        }
        self.form_paint(false);
        self.rt.spawn(async move {
            let result = client.call("POST", "/api/inventory/import", &[], Some(json!({ "csv": csv, "dryRun": true }))).await;
            crate::on_ui(move |app, _| {
                if let Some(f) = app.form.borrow_mut().as_mut() {
                    f.busy = false;
                    match result {
                        Ok(a) => f.notice = imported(&a),
                        Err(e) => f.error = crate::pages::explain(&e),
                    }
                }
                app.form_paint(true);
            });
        });
    }

    /// A project's name lists its assets; Edit is a dialog; Delete is
    /// permanent, so it is the browser's.
    pub(crate) fn inv_project(&self, i: i32, what: &str) {
        let v = view();
        let Some(p) = v.projects.get(i.max(0) as usize).cloned() else { return };
        match what {
            "open" => {
                change(|v| {
                    v.tab = 0;
                    v.f = Filters { project: s(&p, "id"), ..Default::default() };
                    v.selected.clear();
                    v.loaded = false;
                });
                self.redraw_inv();
                self.load();
            }
            "edit" => self.open_form(project_form(Some(&p), &v.groups)),
            "delete" => self.open_browser("/#Inventory?tab=projects"),
            _ => {}
        }
    }

    /// Merge, Keep Apart or Dismiss a match; its assets' names open them.
    pub(crate) fn inv_match(&self, i: i32, what: &str) {
        let Some(m) = view().matches.get(i.max(0) as usize).cloned() else { return };
        if what == "a" || what == "b" {
            return self.open_browser(&format!("/#inventory/asset/{}", crate::search::encode(&s(&m[what], "id"))));
        }
        let Some(client) = self.client() else { return };
        let path = format!("/api/inventory/matches/{}/decision", crate::search::encode(&s(&m, "id")));
        let decision = what.to_string();
        self.rt.spawn(async move {
            let result = client.call("POST", &path, &[], Some(json!({ "decision": decision }))).await;
            crate::on_ui(move |app, _| {
                if let Err(e) = result {
                    change(|v| v.error = crate::pages::explain(&e));
                    app.redraw_inv();
                }
                app.load();
            });
        });
    }

    /// Collect Now: one source collects at once.
    pub(crate) fn inv_collect(&self, i: i32) {
        let Some(x) = view().sources.get(i.max(0) as usize).cloned() else { return };
        let Some(client) = self.client() else { return };
        let path = format!("/api/inventory/sources/{}/collect", crate::search::encode(&s(&x, "source")));
        self.rt.spawn(async move {
            let result = client.call("POST", &path, &[], None).await;
            crate::on_ui(move |app, _| {
                if let Err(e) = result {
                    change(|v| v.error = crate::pages::explain(&e));
                    app.redraw_inv();
                }
                app.load();
            });
        });
    }

    /// Backstage Catalog Import's rows: add, remove, or edit one.
    pub(crate) fn inv_back(&self, what: &str, i: i32, repo: Option<i32>, paths: Option<String>) {
        match what {
            "add" => back_add(),
            "remove" => back_remove(i),
            _ => back_edit(i, repo, paths),
        }
        // Typing a path redraws nothing, so the field keeps its cursor.
        if what != "paths" {
            self.redraw_inv();
        }
    }

    /// Save Import: Backstage Catalog Import's repositories.
    pub(crate) fn inv_back_save(&self) {
        let Some(client) = self.client() else { return };
        let repositories = view().backstage;
        self.rt.spawn(async move {
            let result = client.call("PUT", "/api/inventory/backstage", &[], Some(json!({ "repositories": repositories }))).await;
            crate::on_ui(move |app, _| {
                match result {
                    Ok(b) => {
                        change(|v| {
                            v.backstage = b["repositories"].as_array().cloned().unwrap_or_default();
                            v.error.clear();
                        });
                        app.summary("Saved");
                    }
                    Err(e) => change(|v| v.error = crate::pages::explain(&e)),
                }
                app.redraw_inv();
            });
        });
    }
}

/// Hardware as the web's page: servers and equipment of the hardware kinds,
/// with lifecycle, warranty and location, soonest warranty end first.
#[derive(Clone, Default)]
pub struct Hardware {
    pub rows: Vec<Value>,
    pub kinds: Vec<Value>,
    pub lifecycle: String,
    pub error: String,
    pub loaded: bool,
}

static HW: Mutex<Option<Hardware>> = Mutex::new(None);

pub fn hardware() -> Hardware {
    HW.lock().ok().and_then(|v| v.clone()).unwrap_or_default()
}

/// Keeps what was read for this lifecycle; an older answer is dropped.
pub fn keep_hardware(h: Hardware) {
    if let Ok(mut slot) = HW.lock() {
        if slot.as_ref().is_some_and(|old| old.lifecycle != h.lifecycle) {
            return;
        }
        *slot = Some(h);
    }
}

/// Starts the page afresh, or with another lifecycle.
pub fn hardware_lifecycle(l: &str) {
    if let Ok(mut slot) = HW.lock() {
        let mut h = slot.take().unwrap_or_default();
        h.lifecycle = l.to_string();
        h.loaded = false;
        *slot = Some(h);
    }
}

/// The lifecycle filter's choices: (value, label).
pub fn lifecycles() -> Vec<(String, String)> {
    let mut o = vec![(String::new(), "Any lifecycle".to_string())];
    o.extend(LIFECYCLES.iter().map(|l| (l.to_string(), l.to_string())));
    o
}

fn sort_hardware(rows: &mut [Value]) {
    rows.sort_by(|a, b| {
        let w = |x: &Value| Some(s(&x["attributes"], "warrantyEnd")).filter(|w| !w.is_empty()).unwrap_or_else(|| "9999".into());
        w(a).cmp(&w(b))
    });
}

/// Reads the assets of the hardware kinds, each in detail.
pub async fn fetch_hardware(client: &Client, lifecycle: String) -> Hardware {
    let mut h = Hardware { lifecycle: lifecycle.clone(), loaded: true, ..Default::default() };
    h.kinds = get(client, "/api/inventory/kinds", &[]).await.ok().and_then(|k| k["kinds"].as_array().cloned()).unwrap_or_default();
    let hw: Vec<String> = h.kinds.iter().filter(|k| k["hardware"] == true).map(|k| s(k, "kind")).collect();
    let mut q: Vec<(&str, &str)> = vec![("limit", "500")];
    q.extend(hw.iter().map(|k| ("kind", k.as_str())));
    if !lifecycle.is_empty() {
        q.push(("lifecycle", lifecycle.as_str()));
    }
    let page = match get(client, "/api/inventory/assets", &q).await {
        Ok(p) => p,
        Err(e) => {
            h.error = e;
            return h;
        }
    };
    let ids: Vec<String> = page["items"].as_array().into_iter().flatten().map(|a| s(a, "id")).collect();
    let details = futures_util::future::join_all(ids.iter().map(|id| {
        let p = format!("/api/inventory/assets/{}", crate::search::encode(id));
        async move { client.call("GET", &p, &[], None).await.ok() }
    }))
    .await;
    h.rows = details.into_iter().flatten().collect();
    sort_hardware(&mut h.rows);
    h
}

pub fn draw_hardware(st: &AppState, h: &Hardware, today: &str) {
    st.set_hw_on(true);
    st.set_hw_error(h.error.as_str().into());
    let life = lifecycles();
    st.set_hw_lifecycles(ModelRc::new(VecModel::from(life.iter().map(|x| SharedString::from(x.1.as_str())).collect::<Vec<_>>())));
    st.set_hw_lifecycle(life.iter().position(|x| x.0 == h.lifecycle).unwrap_or(0) as i32);
    let dash = |x: String| if x.is_empty() { "—".to_string() } else { x };
    let rows: Vec<InvHardware> = h
        .rows
        .iter()
        .map(|r| {
            let a = &r["attributes"];
            let w = s(a, "warrantyEnd");
            // Ended (1) or within 90 days (2).
            let tone = match crate::rows::warranty_tone(&w, today) {
                3 => 1,
                2 => 2,
                _ => 0,
            };
            let unit = n(a, "rackUnit");
            let place = [s(a, "site"), s(a, "rack"), if unit > 0 { format!("U{unit}") } else { String::new() }]
                .into_iter()
                .filter(|x| !x.is_empty())
                .collect::<Vec<_>>()
                .join(" / ");
            let kind = h.kinds.iter().find(|k| k["kind"] == r["kind"]).map(|k| s(k, "label")).unwrap_or_default();
            InvHardware {
                name: s(r, "name").into(),
                kind: kind.into(),
                maker: dash(s(a, "manufacturer")).into(),
                model: dash(s(a, "model")).into(),
                serial: dash(s(a, "serial")).into(),
                tag: dash(s(a, "assetTag")).into(),
                place: dash(place).into(),
                life: dash(s(a, "lifecycle")).into(),
                warranty: if w.is_empty() {
                    "—".into()
                } else {
                    format!(
                        "{w}{}",
                        match tone {
                            1 => " · ended",
                            2 => " · within 90 days",
                            _ => "",
                        }
                    )
                }
                .into(),
                tone,
                end: dash(s(a, "endOfLife")).into(),
            }
        })
        .collect();
    st.set_hw_empty(h.loaded && rows.is_empty() && h.error.is_empty());
    st.set_hw_rows(ModelRc::new(VecModel::from(rows)));
}

/// The hardware asset in this row.
pub fn hardware_row(i: i32) -> Option<Value> {
    hardware().rows.get(i.max(0) as usize).cloned()
}

/// The demo: the web harness's hardware (days from today as day:N).
pub fn hardware_demo(now: i64) -> Hardware {
    let d: Value = serde_json::from_str(include_str!("inventory-demo.json")).unwrap_or_default();
    let today = now.div_euclid(86_400);
    let attrs = |id: &str| {
        let mut a = d["hardware"][id].clone();
        if let Some(o) = a.as_object_mut() {
            for v in o.values_mut() {
                if let Some(n) = v.as_str().and_then(|x| x.strip_prefix("day:")).and_then(|x| x.parse::<i64>().ok()) {
                    *v = json!(crate::rows::date(today + n));
                }
            }
        }
        a
    };
    let mut rows: Vec<Value> = d["assets"]
        .as_array()
        .into_iter()
        .flatten()
        .filter(|a| a["kind"] == "server" || a["kind"] == "hardware")
        .map(|a| {
            let mut r = a.clone();
            r["attributes"] = attrs(&s(a, "id"));
            r
        })
        .collect();
    sort_hardware(&mut rows);
    Hardware { rows, kinds: d["kinds"].as_array().cloned().unwrap_or_default(), lifecycle: String::new(), error: String::new(), loaded: true }
}

/// Import CSV and Export CSV on Hardware, and its lifecycle filter.
impl crate::App {
    pub(crate) fn redraw_hardware(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = slint::ComponentHandle::global::<AppState>(&ui);
        draw_hardware(&s, &hardware(), &crate::rows::today());
    }

    pub(crate) fn hw_pick(&self, i: i32) {
        let l = lifecycles().get(i.max(0) as usize).map(|x| x.0.clone()).unwrap_or_default();
        hardware_lifecycle(&l);
        self.load();
    }

    pub(crate) fn hw_open(&self, i: i32) {
        if let Some(a) = hardware_row(i) {
            self.open_browser(&format!("/#inventory/asset/{}", crate::search::encode(&s(&a, "id"))));
        }
    }

    /// Export CSV: the hardware and servers, saved to Downloads.
    pub(crate) fn hw_export(&self) {
        let Some(client) = self.client() else { return };
        self.summary("Exporting hardware.csv…");
        self.rt.spawn(async move {
            let result = client.download("/api/inventory/export", &[("format", "csv"), ("kind", "hardware"), ("kind", "server")]).await;
            crate::on_ui(move |app, _| match result {
                Ok(bytes) => match wmi_desktop_platform::save_download("hardware.csv", &bytes) {
                    Ok(name) => app.summary(format!("Saved {name} to Downloads.")),
                    Err(e) => app.summary(format!("Not saved: {e}")),
                },
                Err(e) => app.summary(format!("Not exported: {}", crate::pages::explain(&e))),
            });
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_as_the_web() {
        let v = demo(0, 1_800_000_000);
        let rows: Vec<InvAsset> = items(&v).iter().map(|a| row(&v, a)).collect();
        assert_eq!(rows.len(), 9);
        assert_eq!(rows[0].sources.as_str(), "· 3 sources");
        assert_eq!(rows[1].health.as_str(), "Down");
        assert!(!rows[1].risk, "down is never also at risk");
        assert_eq!(rows[3].crit.as_str(), "2 · High");
        assert_eq!(rows[4].owner.as_str(), "—");
        assert_eq!(rows[1].crit_note.as_str(), " (set 2)");
        let a = attention(&v.page["attention"]);
        assert_eq!(a.len(), 5);
        assert_eq!(a[0].2, "unowned");
        let p = pickers(&v);
        assert_eq!(p[0].1[1].1, "Compose stack (1)");
        assert_eq!(p[5].1[1].1, "1 · Critical or higher");
    }

    #[test]
    fn hardware_reads_as_the_web() {
        let now = 1_800_000_000;
        let h = hardware_demo(now);
        assert_eq!(h.rows.len(), 4);
        // Soonest warranty end first; none last.
        assert_eq!(h.rows[0]["name"], "ups-01");
        assert_eq!(h.rows[3]["name"], "sw-core");
        let today = crate::rows::date(now.div_euclid(86_400));
        let ended = &h.rows[0]["attributes"]["warrantyEnd"];
        assert!(ended.as_str().unwrap_or_default() < today.as_str());
    }

    #[test]
    fn filters_make_the_query() {
        let mut f = Filters { query: " nas ".into(), critical: "1".into(), ..Default::default() };
        f.desc = true;
        let p = params(&f);
        assert!(p.contains(&("q", "nas".into())));
        assert!(p.contains(&("effectiveCriticality", "1".into())));
        assert!(p.contains(&("order", "desc".into())));
        assert!(!p.iter().any(|x| x.0 == "health"));
    }

    #[test]
    fn bulk_sends_only_changes() {
        let v = demo(0, 1_800_000_000);
        let mut f = bulk_form(&["a1".into(), "a2".into()], &v.groups, &v.projects);
        if let Some(x) = f.field("criticality") {
            x.choose("2");
        }
        if let Some(x) = f.field("addTags") {
            x.value = "media, lab".into();
        }
        let b = f.body();
        assert_eq!(b["ids"][1], "a2");
        assert_eq!(b["criticality"], 2);
        assert!(b.get("ownerGroup").is_none());
        assert_eq!(b["addTags"][1], "lab");
        assert_eq!(changed(&json!({ "changed": 1, "refused": { "a2": "managed by agent" } })), "Changed 1. 1 left unchanged: managed by agent.");
    }

    #[test]
    fn settings_send_numbers() {
        let v = demo(3, 1_800_000_000);
        let f = settings_form(&v.settings);
        let b = f.body();
        assert_eq!(b["collectSeconds"], 300);
        assert_eq!(b["warrantyAlertDays"], json!([90, 30]));
        assert_eq!(b["impactPolicy"]["typedConfirmation"], 0);
        assert_eq!(b["inference"], true);
    }

    #[test]
    fn new_asset_nests_attributes() {
        let mut f = new_asset_form(&[]);
        if let Some(x) = f.field("name") {
            x.value = "router".into();
        }
        (f.adjust)(&mut f);
        assert!(f.get("lifecycle").is_some_and(|x| x.hidden));
        let b = f.body();
        assert_eq!(b["attributes"]["criticality"], 0);
        assert_eq!(b["kind"], "service");
    }
}
