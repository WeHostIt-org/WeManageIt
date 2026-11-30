//! The Service Map, as the web's (web/src/modules/inventory/ServiceMap.tsx):
//! the inventory's graph laid out left to right in layers, with the
//! toolbar's grouping and filters, the overlay check boxes, saved views,
//! a focus with depth and direction, the map as a table, and the chosen
//! asset's panel beside it. Asset pages stay the browser's.

use std::collections::HashMap;
use std::sync::Mutex;

use serde_json::{json, Value};
use slint::{ModelRc, SharedString, VecModel};
use wemanageit::Client;

use crate::forms::{Field, Form};
use crate::{App, AppState, SmLabel, SmNode, SmRow};

/// A node's box, as the web's GraphView.
const W: f32 = 190.0;
const H: f32 = 54.0;
/// Between layers and between boxes in a layer (the web's layered layout).
const LAYER_GAP: f32 = 60.0;
const NODE_GAP: f32 = 24.0;
const MARGIN: f32 = 20.0;

pub const STAGES: [&str; 4] = ["production", "staging", "development", "test"];
const GROUP_BY: [(&str, &str); 7] = [
    ("kind", "Group by kind"),
    ("project", "Group by project"),
    ("owner", "Group by owner"),
    ("stage", "Group by stage"),
    ("server", "Group by Server"),
    ("workspace", "Group by workspace"),
    ("site", "Group by site"),
];
const DIRECTIONS: [(&str, &str); 3] = [("both", "Both ways"), ("out", "What it relies on"), ("in", "What relies on it")];

/// What the page read.
#[derive(Clone, Default)]
pub struct View {
    pub graph: Value,
    pub kinds: Vec<(String, String)>,
    pub owners: Vec<(String, String)>,
    pub projects: Vec<(String, String)>,
    pub views: Vec<Value>,
    pub error: String,
}

/// What the person chose on the page.
#[derive(Clone)]
pub struct Choice {
    pub focus: String,
    pub depth: u8,
    pub direction: String,
    pub group_by: String,
    pub expanded: Vec<String>,
    pub owner: String,
    pub project: String,
    pub stage: String,
    pub health: String,
    pub layers: Vec<String>,
    pub automation: bool,
    pub suggested: bool,
    pub protection: bool,
    pub table: bool,
    pub selected: String,
    pub zoom: f32,
}

impl Default for Choice {
    fn default() -> Self {
        Choice {
            focus: String::new(),
            depth: 2,
            direction: "both".into(),
            group_by: "kind".into(),
            expanded: vec![],
            owner: String::new(),
            project: String::new(),
            stage: String::new(),
            health: String::new(),
            layers: vec!["incidents".into(), "changes".into()],
            automation: false,
            suggested: false,
            protection: false,
            table: false,
            selected: String::new(),
            zoom: 1.0,
        }
    }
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

/// A fresh page: the whole estate grouped by kind, nothing chosen.
pub fn reset() {
    if let Ok(mut slot) = CHOICE.lock() {
        *slot = None;
    }
}

fn s(v: &Value, k: &str) -> String {
    v[k].as_str().unwrap_or_default().to_string()
}

/// The graph's query, as the web builds it.
pub fn query(c: &Choice) -> Vec<(String, String)> {
    let mut q: Vec<(String, String)> = vec![];
    if c.focus.is_empty() {
        q.push(("groupBy".into(), c.group_by.clone()));
        for g in &c.expanded {
            q.push(("expand".into(), g.clone()));
        }
    } else {
        q.push(("focus".into(), c.focus.clone()));
        q.push(("depth".into(), c.depth.to_string()));
        q.push(("direction".into(), c.direction.clone()));
    }
    for (k, v) in [("owner", &c.owner), ("project", &c.project), ("stage", &c.stage), ("health", &c.health)] {
        if !v.is_empty() {
            q.push((k.into(), v.clone()));
        }
    }
    q.push(("layers".into(), c.layers.join(",")));
    if c.automation {
        q.push(("automation".into(), "show".into()));
    }
    if c.suggested {
        q.push(("suggested".into(), "1".into()));
    }
    if !c.protection {
        q.push(("types".into(), "runs-on,part-of,depends-on,routes-to,stores-on,provisions".into()));
    }
    q
}

fn pairs(v: &Value, list: &str, id: &str, name: &str) -> Vec<(String, String)> {
    let a = if list.is_empty() { v.as_array() } else { v[list].as_array() };
    a.into_iter().flatten().map(|x| (s(x, id), s(x, name))).collect()
}

/// Reads the graph for what is chosen, with the kinds, owners, projects
/// and saved map views the toolbar offers.
pub async fn fetch(client: &Client) -> View {
    let c = choice();
    let q = query(&c);
    let qr: Vec<(&str, &str)> = q.iter().map(|(a, b)| (a.as_str(), b.as_str())).collect();
    let ((graph, kinds), (groups, projects, views)) = futures_util::future::join(
        futures_util::future::join(client.call("GET", "/api/inventory/graph", &qr, None), client.call("GET", "/api/inventory/kinds", &[], None)),
        futures_util::future::join3(
            client.call("GET", "/api/iam/groups", &[], None),
            client.call("GET", "/api/inventory/projects", &[], None),
            client.call("GET", "/api/inventory/views", &[], None),
        ),
    )
    .await;
    let mut v = View::default();
    match graph {
        Ok(g) => v.graph = g,
        Err(e) => v.error = crate::pages::explain(&e),
    }
    let kinds = kinds.unwrap_or_default();
    v.kinds = pairs(&kinds, "kinds", "kind", "label");
    v.owners = pairs(&groups.unwrap_or_default(), "", "id", "name");
    v.projects = pairs(&projects.unwrap_or_default(), "", "id", "name");
    v.views = views.ok().and_then(|x| x.as_array().cloned()).unwrap_or_default().into_iter().filter(|x| x["kind"] == "map").collect();
    v
}

fn kind_label(v: &View, kind: &str) -> String {
    v.kinds.iter().find(|(k, _)| k == kind).map(|x| x.1.clone()).unwrap_or_else(|| kind.to_string())
}

fn edge_label(t: &str) -> &str {
    match t {
        "runs-on" => "runs on",
        "part-of" => "part of",
        "depends-on" => "depends on",
        "routes-to" => "routes to",
        "backed-up-by" => "backed up by",
        "monitored-by" => "monitored by",
        "stores-on" => "stores on",
        x => x,
    }
}

fn health_mark(h: &str) -> &str {
    match h {
        "down" => "× Down",
        "degraded" => "! Degraded",
        "maintenance" => "⚒ Maintenance",
        "ok" => "✓ OK",
        "unknown" => "? Unknown",
        x => x,
    }
}

/// 0 secondary, 1 good, 2 warning, 3 bad.
fn health_tone(h: &str) -> i32 {
    match h {
        "ok" => 1,
        "degraded" => 2,
        "down" => 3,
        _ => 0,
    }
}

/// A box the map draws: an asset, or a group not yet expanded.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Item {
    pub id: String,
    pub label: String,
    pub kind: String,
    pub health: String,
    pub outlined: bool,
    pub badge: String,
}

/// An edge the map draws.
#[derive(Clone, Debug, Default)]
pub struct Link {
    pub from: String,
    pub to: String,
    pub label: String,
    pub dashed: bool,
    pub faint: bool,
}

/// The boxes and edges, as the web hands them to its GraphView: groups
/// first, then assets.
pub fn items(v: &View, c: &Choice) -> (Vec<Item>, Vec<Link>) {
    let g = &v.graph;
    let arr = |k: &str| g[k].as_array().cloned().unwrap_or_default();
    let mut out: Vec<Item> = arr("groups")
        .iter()
        .filter(|x| !x["expanded"].as_bool().unwrap_or(false))
        .map(|x| {
            let h = &x["health"];
            let n = |k: &str| h[k].as_i64().unwrap_or(0);
            let label = if c.group_by == "kind" { kind_label(v, &s(x, "label")) } else { s(x, "label") };
            Item {
                id: format!("group:{}", s(x, "id")),
                label: format!("{label} ({})", x["count"].as_i64().unwrap_or(0)),
                kind: "Group · select to expand".into(),
                health: if n("down") > 0 {
                    "down"
                } else if n("degraded") > 0 {
                    "degraded"
                } else if n("ok") > 0 {
                    "ok"
                } else {
                    "unknown"
                }
                .into(),
                outlined: false,
                badge: if n("down") > 0 { format!("{} down", n("down")) } else { String::new() },
            }
        })
        .collect();
    for n in arr("nodes") {
        let incidents = n["incidents"].as_i64().unwrap_or(0);
        let findings = n["findings"].as_i64().unwrap_or(0);
        let crit = n["effectiveCriticality"].as_i64().unwrap_or(0);
        let badge: Vec<String> = [
            if incidents > 0 { format!("{incidents} incident{}", if incidents > 1 { "s" } else { "" }) } else { String::new() },
            if findings > 0 { format!("{findings} findings") } else { String::new() },
            if crit > 0 { format!("C{crit}") } else { String::new() },
        ]
        .into_iter()
        .filter(|x| !x.is_empty())
        .collect();
        out.push(Item {
            id: s(&n, "id"),
            label: s(&n, "name"),
            kind: kind_label(v, &s(&n, "kind")),
            health: s(&n, "health"),
            outlined: n["atRisk"].as_bool().unwrap_or(false),
            badge: badge.join(" · "),
        });
    }
    let mut links: Vec<Link> = arr("groupEdges")
        .iter()
        .filter(|e| !c.expanded.contains(&s(e, "from")) || !c.expanded.contains(&s(e, "to")))
        .map(|e| Link {
            from: format!("group:{}", s(e, "from")),
            to: format!("group:{}", s(e, "to")),
            label: e["count"].as_i64().unwrap_or(0).to_string(),
            dashed: false,
            faint: false,
        })
        .collect();
    for e in arr("edges") {
        let t = s(&e, "type");
        let label = if s(&e, "label").is_empty() { edge_label(&t).to_string() } else { s(&e, "label") };
        links.push(Link {
            from: s(&e, "from"),
            to: s(&e, "to"),
            label,
            dashed: t == "depends-on" || s(&e, "state") == "suggested",
            faint: t == "monitored-by" || t == "backed-up-by",
        });
    }
    (out, links)
}

/// Where each box sits: layers left to right (the longest path from the
/// boxes nothing points at), then pulled right to sit just before what
/// they point at, as the web's layered layout keeps edges short; boxes in
/// a layer stack from the top in the order of what points at them.
pub fn layout(items: &[Item], links: &[Link]) -> (Vec<(f32, f32)>, f32, f32) {
    let index: HashMap<&str, usize> = items.iter().enumerate().map(|(i, x)| (x.id.as_str(), i)).collect();
    let n = items.len();
    let mut out: Vec<Vec<usize>> = vec![vec![]; n];
    let mut ins: Vec<Vec<usize>> = vec![vec![]; n];
    for l in links {
        if let (Some(&a), Some(&b)) = (index.get(l.from.as_str()), index.get(l.to.as_str())) {
            if a != b {
                out[a].push(b);
                ins[b].push(a);
            }
        }
    }
    // Longest path from the sources (Kahn's order); cycles keep layer 0.
    let mut layer = vec![0usize; n];
    let mut indeg: Vec<usize> = ins.iter().map(Vec::len).collect();
    let mut queue: Vec<usize> = (0..n).filter(|i| indeg[*i] == 0).collect();
    let mut order = vec![];
    while let Some(x) = queue.first().copied() {
        queue.remove(0);
        order.push(x);
        for &y in &out[x] {
            layer[y] = layer[y].max(layer[x] + 1);
            indeg[y] -= 1;
            if indeg[y] == 0 {
                queue.push(y);
            }
        }
    }
    // Pull boxes right, next to what they point at.
    for &x in order.iter().rev() {
        if let Some(min) = out[x].iter().map(|y| layer[*y]).min() {
            if min > layer[x] + 1 {
                layer[x] = min - 1;
            }
        }
    }
    let layers = layer.iter().copied().max().map_or(0, |m| m + 1);
    let mut columns: Vec<Vec<usize>> = vec![vec![]; layers];
    for (i, l) in layer.iter().enumerate() {
        columns[*l].push(i);
    }
    // Order each column as ELK does, roughly: sweep left by the average
    // place of what a box points at, then right by what points at it.
    let mut place = vec![0f32; n];
    for col in &columns {
        for (k, x) in col.iter().enumerate() {
            place[*x] = k as f32;
        }
    }
    let avg = |of: &Vec<usize>, place: &Vec<f32>, own: f32| {
        if of.is_empty() {
            own
        } else {
            of.iter().map(|y| place[*y]).sum::<f32>() / of.len() as f32
        }
    };
    for sweep in 0..4 {
        let right = sweep % 2 == 1;
        let idx: Vec<usize> = if right { (0..layers).collect() } else { (0..layers).rev().collect() };
        for l in idx {
            let col = &mut columns[l];
            let key: HashMap<usize, f32> = col.iter().map(|x| (*x, avg(if right { &ins[*x] } else { &out[*x] }, &place, place[*x]))).collect();
            col.sort_by(|a, b| key[a].partial_cmp(&key[b]).unwrap_or(std::cmp::Ordering::Equal));
            for (k, x) in col.iter().enumerate() {
                place[*x] = k as f32;
            }
        }
    }
    // Rows: start stacked, then pull each box level with the middle of its
    // neighbours while keeping the column's order and gaps.
    let step = H + NODE_GAP;
    let mut y = vec![0f32; n];
    for col in &columns {
        for (k, x) in col.iter().enumerate() {
            y[*x] = k as f32 * step;
        }
    }
    for _ in 0..6 {
        for col in &columns {
            let want: Vec<f32> = col
                .iter()
                .map(|x| {
                    let mut v: Vec<f32> = ins[*x].iter().chain(out[*x].iter()).map(|o| y[*o]).collect();
                    if v.is_empty() {
                        return y[*x];
                    }
                    v.sort_by(|a, b| a.partial_cmp(b).unwrap_or(std::cmp::Ordering::Equal));
                    let m = v.len() / 2;
                    if v.len() % 2 == 1 {
                        v[m]
                    } else {
                        (v[m - 1] + v[m]) / 2.0
                    }
                })
                .collect();
            let mut last = f32::MIN;
            for (k, x) in col.iter().enumerate() {
                let v = want[k].max(last + step).max(0.0);
                y[*x] = v;
                last = v;
            }
        }
    }
    let top = y.iter().copied().fold(f32::MAX, f32::min);
    let top = if top == f32::MAX { 0.0 } else { top };
    let mut at = vec![(0f32, 0f32); n];
    let mut max_y = 0f32;
    for (l, col) in columns.iter().enumerate() {
        for i in col {
            at[*i] = (MARGIN + l as f32 * (W + LAYER_GAP), MARGIN + (y[*i] - top).round());
            max_y = max_y.max(at[*i].1 + H);
        }
    }
    (at, 2.0 * MARGIN + layers as f32 * (W + LAYER_GAP) - LAYER_GAP, max_y + MARGIN)
}

/// An edge's route: out of the right side, across at the gap between the
/// layers, into the left side, as the web's orthogonal routes.
fn route(a: (f32, f32), b: (f32, f32)) -> Vec<(f32, f32)> {
    let start = (a.0 + W, a.1 + H / 2.0);
    let end = (b.0, b.1 + H / 2.0);
    if (start.1 - end.1).abs() < 0.5 {
        return vec![start, end];
    }
    let mx = start.0 + LAYER_GAP / 2.0;
    vec![start, (mx, start.1), (mx, end.1), end]
}

fn line(pts: &[(f32, f32)]) -> String {
    pts.iter().enumerate().map(|(i, (x, y))| format!("{} {x:.1} {y:.1}", if i == 0 { "M" } else { "L" })).collect::<Vec<_>>().join(" ")
}

/// A dashed line as short strokes (6 on, 4 off), since a path cannot dash.
fn dashes(pts: &[(f32, f32)]) -> String {
    let mut out = vec![];
    for w in pts.windows(2) {
        let ((x0, y0), (x1, y1)) = (w[0], w[1]);
        let len = ((x1 - x0).powi(2) + (y1 - y0).powi(2)).sqrt();
        let mut d = 0f32;
        while d < len {
            let e = (d + 6.0).min(len);
            let p = |t: f32| (x0 + (x1 - x0) * t / len, y0 + (y1 - y0) * t / len);
            let (a, b) = (p(d), p(e));
            out.push(format!("M {:.1} {:.1} L {:.1} {:.1}", a.0, a.1, b.0, b.1));
            d += 10.0;
        }
    }
    out.join(" ")
}

/// The arrowhead at a route's end, pointing along its last stretch.
fn arrow(pts: &[(f32, f32)]) -> String {
    let (Some(&(ex, ey)), Some(&(px, _))) = (pts.last(), pts.get(pts.len().saturating_sub(2))) else { return String::new() };
    let d = if px <= ex { 1.0 } else { -1.0 };
    format!("M {:.1} {:.1} L {ex:.1} {ey:.1} L {:.1} {:.1} Z", ex - 7.0 * d, ey - 3.5, ex - 7.0 * d, ey + 3.5)
}

/// The map drawn: boxes, edge paths (solid, dashed, faint, arrowheads),
/// labels, and its size.
#[derive(Default)]
pub struct Drawn {
    pub nodes: Vec<SmNode>,
    pub solid: String,
    pub dashed: String,
    pub faint: String,
    pub arrows: String,
    pub labels: Vec<SmLabel>,
    pub width: f32,
    pub height: f32,
}

pub fn drawn(items: &[Item], links: &[Link], selected: &str) -> Drawn {
    let (at, width, height) = layout(items, links);
    let index: HashMap<&str, usize> = items.iter().enumerate().map(|(i, x)| (x.id.as_str(), i)).collect();
    let mut d = Drawn { width: width.max(400.0), height: height.max(200.0), ..Default::default() };
    let (mut solid, mut dashed, mut faint, mut arrows) = (vec![], vec![], vec![], vec![]);
    for l in links {
        let (Some(&a), Some(&b)) = (index.get(l.from.as_str()), index.get(l.to.as_str())) else { continue };
        if a == b {
            continue;
        }
        let pts = route(at[a], at[b]);
        match (l.faint, l.dashed) {
            (true, _) => faint.push(line(&pts)),
            (false, true) => dashed.push(dashes(&pts)),
            _ => solid.push(line(&pts)),
        }
        arrows.push(arrow(&pts));
        if !l.label.is_empty() {
            let mid = pts[pts.len() / 2];
            d.labels.push(SmLabel { x: mid.0 + 4.0, y: mid.1 - 4.0, text: l.label.as_str().into() });
        }
    }
    d.solid = solid.join(" ");
    d.dashed = dashed.join(" ");
    d.faint = faint.join(" ");
    d.arrows = arrows.join(" ");
    d.nodes = items
        .iter()
        .zip(&at)
        .map(|(x, (px, py))| SmNode {
            x: *px,
            y: *py,
            title: if x.label.chars().count() > 26 { format!("{}…", x.label.chars().take(25).collect::<String>()) } else { x.label.clone() }.into(),
            kind: x.kind.as_str().into(),
            health: health_mark(&x.health).into(),
            tone: health_tone(&x.health),
            badge: x.badge.as_str().into(),
            selected: x.id == selected,
            down: x.health == "down",
            outlined: x.outlined,
            dash: if x.outlined { dashes(&[(0.0, 0.0), (W, 0.0), (W, H), (0.0, H), (0.0, 0.0)]).into() } else { SharedString::new() },
        })
        .collect();
    d
}

fn criticality(n: i64) -> &'static str {
    match n {
        1 => "Critical",
        2 => "High",
        3 => "Medium",
        4 => "Low",
        _ => "",
    }
}

fn model<T: Clone + 'static>(v: Vec<T>) -> ModelRc<T> {
    ModelRc::new(VecModel::from(v))
}

fn strings(v: Vec<String>) -> ModelRc<SharedString> {
    model(v.into_iter().map(SharedString::from).collect())
}

/// The asset's panel beside the map: what it is, its health and
/// criticality, owner, project, incidents, last change and the
/// relationships here.
fn side(st: &AppState, v: &View, node: Option<&Value>, offset: i64) {
    let Some(n) = node else {
        st.set_sm_side_on(false);
        return;
    };
    let g = &v.graph;
    let name_of = |id: &str| g["nodes"].as_array().into_iter().flatten().find(|x| x["id"] == id).map(|x| s(x, "name")).unwrap_or_default();
    let id = s(n, "id");
    st.set_sm_side_on(true);
    st.set_sm_side_title(s(n, "name").into());
    let loc = s(n, "location");
    st.set_sm_side_kind(format!("{}{}", kind_label(v, &s(n, "kind")), if loc.is_empty() { String::new() } else { format!(" · {loc}") }).into());
    let h = s(n, "health");
    let word = health_mark(match h.as_str() {
        "down" | "degraded" | "maintenance" | "ok" => h.as_str(),
        _ => "unknown",
    });
    let risk = n["atRisk"].as_bool().unwrap_or(false) && h != "down";
    st.set_sm_side_health(format!("{word}{}", if risk { " · at risk" } else { "" }).into());
    st.set_sm_side_health_tone(health_tone(&h));
    let own = n["criticality"].as_i64().unwrap_or(0);
    let eff = n["effectiveCriticality"].as_i64().unwrap_or(0);
    let shown = if eff > 0 { eff } else { own };
    st.set_sm_side_crit(
        if shown == 0 {
            "—".to_string()
        } else {
            format!("{shown} · {}{}", criticality(shown), if own != eff && own > 0 { format!(" (set {own})") } else { String::new() })
        }
        .into(),
    );
    st.set_sm_side_crit_tone(match shown {
        1 => 3,
        2 => 2,
        _ => 0,
    });
    let mut lines = vec![];
    if let Some(o) = n["owner"]["name"].as_str() {
        lines.push(format!("Owner: {o}"));
    }
    if let Some(p) = n["project"]["name"].as_str() {
        lines.push(format!("Project: {p}"));
    }
    let incidents = n["incidents"].as_i64().unwrap_or(0);
    if incidents > 0 {
        lines.push(format!("{incidents} open incidents"));
    }
    st.set_sm_side_lines(strings(lines));
    st.set_sm_side_changed(n["changed"].as_str().map(|t| format!("Changed {}", crate::rows::local_time(t, offset))).unwrap_or_default().into());
    let rels: Vec<String> = g["edges"]
        .as_array()
        .into_iter()
        .flatten()
        .filter(|e| e["from"] == id.as_str() || e["to"] == id.as_str())
        .take(12)
        .map(|e| {
            let label = if s(e, "label").is_empty() { edge_label(&s(e, "type")).to_string() } else { s(e, "label") };
            let state = s(e, "state");
            let how = format!(" ({}{})", s(e, "origin"), if state != "active" && !state.is_empty() { format!(", {state}") } else { String::new() });
            if e["from"] == id.as_str() {
                format!("{label} {}{how}", name_of(&s(e, "to")))
            } else {
                format!("{} {label} this{how}", name_of(&s(e, "from")))
            }
        })
        .collect();
    st.set_sm_side_rels(strings(rels));
}

/// Draws the page from what was read and what is chosen.
pub fn draw(st: &AppState, v: &View, c: &Choice, offset: i64) {
    st.set_sm_on(true);
    st.set_sm_error(v.error.as_str().into());
    let g = &v.graph;
    st.set_sm_truncated(g["truncated"].as_bool().unwrap_or(false));
    let (items, links) = items(v, c);
    st.set_sm_empty(g.is_object() && g["nodes"].as_array().is_none_or(Vec::is_empty) && items.is_empty());
    let focus = s(g, "focus");
    let selected = if c.selected.is_empty() { focus.clone() } else { c.selected.clone() };
    let d = drawn(&items, &links, &selected);
    st.set_sm_nodes(model(d.nodes));
    st.set_sm_solid(d.solid.into());
    st.set_sm_dashed(d.dashed.into());
    st.set_sm_faint(d.faint.into());
    st.set_sm_arrows(d.arrows.into());
    st.set_sm_labels(model(d.labels));
    st.set_sm_width(d.width);
    st.set_sm_height(d.height);
    st.set_sm_zoom(c.zoom);
    // The toolbar.
    let focus_name = if c.focus.is_empty() {
        String::new()
    } else {
        g["nodes"].as_array().into_iter().flatten().find(|n| n["id"] == focus.as_str()).map(|n| s(n, "name")).unwrap_or_else(|| c.focus.clone())
    };
    st.set_sm_focus_name(focus_name.into());
    st.set_sm_depth(i32::from(c.depth.clamp(1, 4)) - 1);
    st.set_sm_direction(DIRECTIONS.iter().position(|d| d.0 == c.direction).unwrap_or(0) as i32);
    st.set_sm_group_by(GROUP_BY.iter().position(|d| d.0 == c.group_by).unwrap_or(0) as i32);
    let pick = |list: &[(String, String)], any: &str, chosen: &str| -> (ModelRc<SharedString>, i32) {
        let mut names = vec![any.to_string()];
        names.extend(list.iter().map(|x| x.1.clone()));
        (strings(names), list.iter().position(|x| x.0 == chosen).map_or(0, |i| i as i32 + 1))
    };
    let (owners, owner) = pick(&v.owners, "Any owner", &c.owner);
    st.set_sm_owners(owners);
    st.set_sm_owner(owner);
    let (projects, project) = pick(&v.projects, "Any project", &c.project);
    st.set_sm_projects(projects);
    st.set_sm_project(project);
    st.set_sm_stage(STAGES.iter().position(|x| *x == c.stage).map_or(0, |i| i as i32 + 1));
    st.set_sm_health(match c.health.as_str() {
        "down" => 1,
        "degraded" => 2,
        _ => 0,
    });
    let mut views = vec!["Saved views…".to_string()];
    views.extend(v.views.iter().map(|x| s(x, "name")));
    st.set_sm_views(strings(views));
    st.set_sm_incidents(c.layers.iter().any(|l| l == "incidents"));
    st.set_sm_findings(c.layers.iter().any(|l| l == "findings"));
    st.set_sm_changes(c.layers.iter().any(|l| l == "changes"));
    st.set_sm_protection(c.protection);
    st.set_sm_suggested(c.suggested);
    st.set_sm_automation(c.automation);
    st.set_sm_table(c.table);
    // The table: each asset, its kind, health and where it points.
    let nodes = g["nodes"].as_array().cloned().unwrap_or_default();
    let name_of = |id: &str| nodes.iter().find(|n| n["id"] == id).map(|n| s(n, "name")).unwrap_or_else(|| id.to_string());
    let rows: Vec<SmRow> = nodes
        .iter()
        .map(|n| {
            let id = s(n, "id");
            let rels: Vec<String> = g["edges"]
                .as_array()
                .into_iter()
                .flatten()
                .filter(|e| e["from"] == id.as_str())
                .map(|e| format!("{} {}", if s(e, "label").is_empty() { edge_label(&s(e, "type")).to_string() } else { s(e, "label") }, name_of(&s(e, "to"))))
                .collect();
            let h = s(n, "health");
            SmRow {
                name: s(n, "name").into(),
                kind: kind_label(v, &s(n, "kind")).into(),
                health: format!("{}{}", health_mark(&h), if n["atRisk"].as_bool().unwrap_or(false) && h != "down" { " · at risk" } else { "" }).into(),
                tone: health_tone(&h),
                rels: if rels.is_empty() { "—".into() } else { rels.join("; ").into() },
            }
        })
        .collect();
    st.set_sm_rows(model(rows));
    side(st, v, nodes.iter().find(|n| n["id"] == c.selected.as_str()), offset);
}

pub fn clear(st: &AppState) {
    st.set_sm_on(false);
}

/// Name This View: the web asks with a prompt; here a one-field form.
fn save_view_form(c: &Choice) -> Form {
    let q: serde_json::Map<String, Value> = query(c).into_iter().map(|(k, v)| (k, Value::String(v))).collect();
    let mut f = Form::new("sm-view", "Save View", "POST", "/api/inventory/views", vec![Field::text("name", "Name this view").required()]);
    f.editing = false;
    f.submit = "Save View".into();
    f.base = json!({ "kind": "map", "query": q });
    f.done = "View saved.".into();
    f
}

impl App {
    pub(crate) fn redraw_map(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let st = slint::ComponentHandle::global::<AppState>(&ui);
        draw(&st, &view(), &choice(), wmi_desktop_platform::utc_offset_minutes() as i64);
    }

    /// A choice that changes what the server sends reads the graph again.
    fn sm_refetch(&self, f: impl FnOnce(&mut Choice)) {
        set_choice(f);
        self.redraw_map();
        self.load();
    }

    pub(crate) fn sm_pick(&self, what: &str, i: i32) {
        let i = i.max(0) as usize;
        let v = view();
        let id = |list: &[(String, String)]| if i == 0 { String::new() } else { list.get(i - 1).map(|x| x.0.clone()).unwrap_or_default() };
        match what {
            "group" => self.sm_refetch(|c| {
                c.group_by = GROUP_BY.get(i).map_or("kind", |x| x.0).into();
                c.expanded.clear();
            }),
            "owner" => self.sm_refetch(|c| c.owner = id(&v.owners)),
            "project" => self.sm_refetch(|c| c.project = id(&v.projects)),
            "stage" => self.sm_refetch(|c| c.stage = if i == 0 { String::new() } else { STAGES.get(i - 1).copied().unwrap_or_default().into() }),
            "health" => self.sm_refetch(|c| c.health = ["", "down", "degraded"].get(i).copied().unwrap_or_default().into()),
            "depth" => self.sm_refetch(|c| c.depth = (i + 1).min(4) as u8),
            "direction" => self.sm_refetch(|c| c.direction = DIRECTIONS.get(i).map_or("both", |x| x.0).into()),
            "view" if i > 0 => {
                let Some(q) = v.views.get(i - 1).map(|x| x["query"].clone()) else { return };
                let get = |k: &str| q[k].as_str().unwrap_or_default().to_string();
                self.sm_refetch(|c| {
                    c.focus = get("focus");
                    c.depth = get("depth").parse().unwrap_or(2);
                    c.direction = if get("direction").is_empty() { "both".into() } else { get("direction") };
                    c.group_by = if get("groupBy").is_empty() { "kind".into() } else { get("groupBy") };
                    c.owner = get("owner");
                    c.project = get("project");
                    c.stage = get("stage");
                    c.health = get("health");
                    c.layers = get("layers").split(',').filter(|x| !x.is_empty()).map(String::from).collect();
                    c.automation = get("automation") == "show";
                });
            }
            _ => self.redraw_map(),
        }
    }

    pub(crate) fn sm_toggle(&self, what: &str, on: bool) {
        match what {
            "incidents" | "findings" | "changes" => self.sm_refetch(|c| {
                c.layers.retain(|l| l != what);
                if on {
                    c.layers.push(what.into());
                }
            }),
            "protection" => self.sm_refetch(|c| c.protection = on),
            "suggested" => self.sm_refetch(|c| c.suggested = on),
            "automation" => self.sm_refetch(|c| c.automation = on),
            "table" => {
                set_choice(|c| c.table = on);
                self.redraw_map();
            }
            _ => {}
        }
    }

    /// A group box expands it; an asset box shows its panel.
    pub(crate) fn sm_select(&self, i: i32) {
        let v = view();
        let c = choice();
        let (items, _) = items(&v, &c);
        let Some(x) = items.get(i.max(0) as usize) else { return };
        if let Some(g) = x.id.strip_prefix("group:") {
            let g = g.to_string();
            return self.sm_refetch(|c| c.expanded.push(g));
        }
        let id = x.id.clone();
        set_choice(|c| c.selected = id);
        self.redraw_map();
    }

    pub(crate) fn sm_zoom(&self, step: i32) {
        set_choice(|c| c.zoom = if step == 0 { 1.0 } else { (c.zoom * if step > 0 { 1.1 } else { 0.9 }).clamp(0.2, 3.0) });
        self.redraw_map();
    }

    pub(crate) fn sm_act(&self, what: &str) {
        match what {
            "save-view" => self.open_form(save_view_form(&choice())),
            "focus" => {
                let id = choice().selected;
                self.sm_refetch(|c| c.focus = id);
            }
            "whole" => self.sm_refetch(|c| c.focus.clear()),
            "open" => {
                let id = choice().selected;
                if !id.is_empty() {
                    self.open_browser(&format!("/#inventory/asset/{}", crate::search::encode(&id)));
                }
            }
            "inventory" => self.choose_section(crate::Section::Inventory),
            _ => {}
        }
    }
}

pub fn wire(app: &std::rc::Rc<App>, s: &AppState) {
    let a = app.clone();
    s.on_sm_pick(move |what, i| a.sm_pick(&what, i));
    let a = app.clone();
    s.on_sm_toggle(move |what, on| a.sm_toggle(&what, on));
    let a = app.clone();
    s.on_sm_select(move |i| a.sm_select(i));
    let a = app.clone();
    s.on_sm_zoom_by(move |d| a.sm_zoom(d));
    let a = app.clone();
    s.on_sm_act(move |what| a.sm_act(&what));
}

/// `--demo`: the inventory demo's assets and the edges the web harness
/// serves too (servicemap-demo.json).
pub fn demo() -> View {
    let inv: Value = serde_json::from_str(include_str!("inventory-demo.json")).unwrap_or_default();
    let sm: Value = serde_json::from_str(include_str!("servicemap-demo.json")).unwrap_or_default();
    let extra = &sm["nodes"];
    let nodes: Vec<Value> = inv["assets"]
        .as_array()
        .into_iter()
        .flatten()
        .map(|a| {
            let mut n = json!({
                "id": a["id"], "kind": a["kind"], "name": a["name"], "health": a["health"], "atRisk": a["atRisk"],
                "criticality": a["criticality"], "effectiveCriticality": a["effectiveCriticality"], "owner": a["owner"],
                "project": a["project"], "stage": a["stage"], "location": a["location"], "incidents": 0, "findings": 0, "changed": null,
            });
            if let Some(x) = extra[s(a, "id")].as_object() {
                for (k, val) in x {
                    n[k] = val.clone();
                }
            }
            if let Some(ago) = n["changed"].as_str().and_then(|t| t.strip_prefix("ago:")).and_then(|t| t.parse::<i64>().ok()) {
                n["changed"] = json!(crate::infra::iso(crate::operations::now() - ago));
            }
            n
        })
        .collect();
    let edges: Vec<Value> = sm["edges"]
        .as_array()
        .into_iter()
        .flatten()
        .map(|e| json!({"id": e[0], "from": e[1], "to": e[2], "type": e[3], "label": "", "origin": "collected", "state": "active"}))
        .collect();
    View {
        graph: json!({"nodes": nodes, "edges": edges, "groups": [], "groupEdges": [], "grouped": false, "truncated": false, "focus": ""}),
        kinds: pairs(&inv["kinds"], "", "kind", "label"),
        owners: pairs(&inv["groups"], "", "id", "name"),
        projects: pairs(&inv["projects"], "", "id", "name"),
        views: sm["views"].as_array().cloned().unwrap_or_default(),
        error: String::new(),
    }
}

/// `--demo`: what a demo shows chosen (jellyfin's panel, or the table).
pub fn demo_choose(selected: &str, table: bool) {
    set_choice(|c| {
        c.selected = selected.into();
        c.table = table;
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn lays_out_left_to_right_as_the_web() {
        let v = demo();
        let c = Choice::default();
        let (items, links) = items(&v, &c);
        let (at, _, _) = layout(&items, &links);
        let x = |name: &str| at[items.iter().position(|i| i.label == name).unwrap()].0;
        // media.lan routes to jellyfin, part of media, which runs on nas-01.
        assert!(x("media.lan") < x("jellyfin") && x("jellyfin") < x("media") && x("media") < x("nas-01"));
        // sonarr sits next to media, not at the far left.
        assert_eq!(x("sonarr"), x("jellyfin"));
        let jelly = items.iter().find(|i| i.label == "jellyfin").unwrap();
        assert_eq!(jelly.badge, "3 findings · C2");
        let d = drawn(&items, &links, "a4");
        assert!(d.nodes.iter().any(|n| n.selected && n.title == "jellyfin"));
        assert!(!d.dashed.is_empty() && !d.arrows.is_empty());
        assert!(d.labels.iter().any(|l| l.text == "part of"));
    }

    #[test]
    fn query_follows_the_choice() {
        let mut c = Choice::default();
        let q = query(&c);
        assert!(q.contains(&("groupBy".into(), "kind".into())));
        assert!(q.contains(&("layers".into(), "incidents,changes".into())));
        assert!(q.iter().any(|(k, _)| k == "types"));
        c.focus = "a4".into();
        c.protection = true;
        let q = query(&c);
        assert!(q.contains(&("focus".into(), "a4".into())) && q.contains(&("depth".into(), "2".into())));
        assert!(!q.iter().any(|(k, _)| k == "types" || k == "groupBy"));
    }
}
