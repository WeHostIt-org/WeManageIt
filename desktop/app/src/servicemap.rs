//! The Service Map (mockup 16): the inventory's graph drawn natively.
//! Services sit in frames for the stack they are part of (or their kind),
//! edges are curves between them, and the chosen service's edges show in
//! cyan. The Table tab lists the same services for keyboard and screen
//! reader users.

use std::collections::HashMap;

use slint::{ModelRc, SharedString, VecModel};
use wemanageit::Client;
use wmi_desktop_core::models::{Graph, GraphEdge, GraphNode};

use crate::pages::Data;
use crate::{rows, MapFrame, MapNode, TableRow};

pub const TABS: [&str; 2] = ["Map", "Table"];

const BOX_W: f32 = 200.0;
const BOX_H: f32 = 54.0;
const GAP: f32 = 16.0;
const PAD: f32 = 16.0;
const LABEL: f32 = 30.0;
const MAX_W: f32 = 740.0;
/// The most services drawn; the rest are left to the browser's map.
pub const CAP: usize = 150;

/// What the map shows: the services (the graph's nodes, or its groups
/// when the server grouped a large map), the edges between them by index,
/// and where each one is drawn.
#[derive(Default)]
pub struct ServiceMap {
    pub nodes: Vec<GraphNode>,
    pub edges: Vec<(usize, usize, String)>,
    pub frames: Vec<(String, f32, f32, f32, f32)>,
    pub boxes: Vec<(f32, f32)>,
    pub width: f32,
    pub height: f32,
    pub grouped: bool,
    pub truncated: bool,
}

/// Lays the graph out: frames by stack, two services across, frames
/// wrapping at the canvas width.
pub fn layout(g: Graph) -> ServiceMap {
    let grouped = g.grouped && g.nodes.is_empty();
    let (mut nodes, raw_edges): (Vec<GraphNode>, Vec<GraphEdge>) = if grouped {
        let nodes = g
            .groups
            .iter()
            .map(|x| GraphNode { id: x.id.clone(), name: x.label.clone(), kind: format!("{} assets", x.count), group: "Groups".into(), ..Default::default() })
            .collect();
        let edges = g
            .group_edges
            .iter()
            .map(|e| GraphEdge { from: e.from.clone(), to: e.to.clone(), kind: format!("{} links", e.count), ..Default::default() })
            .collect();
        (nodes, edges)
    } else {
        (g.nodes, g.edges)
    };
    // Stacks and servers that others are part of become frames, not boxes.
    let names: HashMap<String, String> = nodes.iter().map(|n| (n.id.clone(), n.name.clone())).collect();
    let mut parent: HashMap<String, String> = HashMap::new();
    for e in raw_edges.iter().filter(|e| e.kind == "part-of") {
        if let Some(p) = names.get(&e.to) {
            parent.insert(e.from.clone(), p.clone());
        }
    }
    let frames_of: std::collections::HashSet<String> = raw_edges.iter().filter(|e| e.kind == "part-of").map(|e| e.to.clone()).collect();
    nodes.retain(|n| !frames_of.contains(&n.id) || parent.contains_key(&n.id));
    let truncated = g.truncated || nodes.len() > CAP;
    nodes.truncate(CAP);
    let group_of = |n: &GraphNode| -> String {
        parent.get(&n.id).cloned().unwrap_or_else(|| {
            if n.group.is_empty() {
                format!("{}s", rows::title_case(if n.kind.is_empty() { "asset" } else { &n.kind }))
            } else {
                n.group.clone()
            }
        })
    };
    let mut groups: Vec<(String, Vec<usize>)> = Vec::new();
    for (i, n) in nodes.iter().enumerate() {
        let key = group_of(n);
        match groups.iter_mut().find(|(k, _)| *k == key) {
            Some((_, list)) => list.push(i),
            None => groups.push((key, vec![i])),
        }
    }
    groups.sort_by(|a, b| b.1.len().cmp(&a.1.len()).then_with(|| a.0.to_lowercase().cmp(&b.0.to_lowercase())));
    let mut boxes = vec![(0.0, 0.0); nodes.len()];
    let mut frames = Vec::new();
    let (mut x, mut y, mut row_h, mut width) = (0.0f32, 0.0f32, 0.0f32, 0.0f32);
    for (label, members) in &groups {
        let cols = members.len().min(2) as f32;
        let rows_n = members.len().div_ceil(2) as f32;
        let w = cols * BOX_W + (cols - 1.0) * GAP + 2.0 * PAD;
        let h = LABEL + rows_n * BOX_H + (rows_n - 1.0) * GAP + PAD;
        if x > 0.0 && x + w > MAX_W {
            x = 0.0;
            y += row_h + 24.0;
            row_h = 0.0;
        }
        for (k, &i) in members.iter().enumerate() {
            boxes[i] = (x + PAD + (k % 2) as f32 * (BOX_W + GAP), y + LABEL + (k / 2) as f32 * (BOX_H + GAP));
        }
        frames.push((label.to_uppercase(), x, y, w, h));
        x += w + 24.0;
        width = width.max(x - 24.0);
        row_h = row_h.max(h);
    }
    let index: HashMap<&str, usize> = nodes.iter().enumerate().map(|(i, n)| (n.id.as_str(), i)).collect();
    let edges = raw_edges
        .iter()
        .filter(|e| e.kind != "part-of")
        .filter_map(|e| Some((*index.get(e.from.as_str())?, *index.get(e.to.as_str())?, if e.label.is_empty() { e.kind.clone() } else { e.label.clone() })))
        .filter(|(a, b, _)| a != b)
        .collect();
    ServiceMap { nodes, edges, frames, boxes, width: width.max(400.0), height: (y + row_h).max(200.0), grouped, truncated }
}

/// A curve from one box to another, leaving and arriving at their nearest
/// edges.
fn curve(a: (f32, f32), b: (f32, f32)) -> String {
    let (ax, bx) = (a.0 + BOX_W / 2.0, b.0 + BOX_W / 2.0);
    let (ay, by) = if b.1 > a.1 + BOX_H {
        (a.1 + BOX_H, b.1)
    } else if a.1 > b.1 + BOX_H {
        (a.1, b.1 + BOX_H)
    } else {
        (a.1 + BOX_H / 2.0, b.1 + BOX_H / 2.0)
    };
    if (ay - by).abs() < 1.0 {
        let (sx, ex) = if bx > ax { (a.0 + BOX_W, b.0) } else { (a.0, b.0 + BOX_W) };
        return format!("M {sx:.0} {ay:.0} L {ex:.0} {by:.0}");
    }
    let mid = (ay + by) / 2.0;
    format!("M {ax:.0} {ay:.0} C {ax:.0} {mid:.0} {bx:.0} {mid:.0} {bx:.0} {by:.0}")
}

/// The edges as path commands: those of the chosen service, then the rest.
pub fn edge_paths(m: &ServiceMap, selected: Option<usize>) -> (String, String) {
    let (mut hot, mut cold) = (Vec::new(), Vec::new());
    for (a, b, _) in &m.edges {
        let path = curve(m.boxes[*a], m.boxes[*b]);
        if selected == Some(*a) || selected == Some(*b) {
            hot.push(path);
        } else {
            cold.push(path);
        }
    }
    (hot.join(" "), cold.join(" "))
}

fn health_tone(h: &str) -> i32 {
    match h {
        "down" => 3,
        "degraded" => 2,
        _ => 0,
    }
}

fn subline(n: &GraphNode) -> String {
    let kind = rows::title_case(&n.kind);
    match n.health.as_str() {
        "" | "ok" | "unknown" => kind,
        h => format!("{kind} · {}", rows::title_case(h)),
    }
}

pub fn map_nodes(m: &ServiceMap, selected: Option<usize>) -> ModelRc<MapNode> {
    let list: Vec<MapNode> = m
        .nodes
        .iter()
        .zip(&m.boxes)
        .enumerate()
        .map(|(i, (n, (x, y)))| MapNode {
            x: *x,
            y: *y,
            title: n.name.as_str().into(),
            sub: subline(n).into(),
            tone: health_tone(&n.health),
            selected: selected == Some(i),
        })
        .collect();
    ModelRc::new(VecModel::from(list))
}

pub fn map_frames(m: &ServiceMap) -> ModelRc<MapFrame> {
    let list: Vec<MapFrame> = m.frames.iter().map(|(l, x, y, w, h)| MapFrame { label: l.as_str().into(), x: *x, y: *y, w: *w, h: *h }).collect();
    ModelRc::new(VecModel::from(list))
}

fn linked(m: &ServiceMap, i: usize, outgoing: bool) -> String {
    m.edges
        .iter()
        .filter_map(|(a, b, _)| match outgoing {
            true if *a == i => Some(m.nodes[*b].name.clone()),
            false if *b == i => Some(m.nodes[*a].name.clone()),
            _ => None,
        })
        .collect::<Vec<_>>()
        .join(", ")
}

/// The detail pane for a service.
pub fn details(m: &ServiceMap, i: usize) -> Vec<(String, String, i32)> {
    let Some(n) = m.nodes.get(i) else { return vec![] };
    let mut out = vec![("Kind".to_string(), rows::title_case(&n.kind), 0)];
    if !n.health.is_empty() {
        let (h, tone) = rows::health(&n.health);
        out.push(("Health".into(), h, tone));
    }
    if let Some(f) = m.frames.iter().find(|(_, x, y, w, h)| {
        let (bx, by) = m.boxes[i];
        bx >= *x && bx <= x + w && by >= *y && by <= y + h
    }) {
        out.push(("Group".into(), rows::title_case(&f.0.to_lowercase()), 0));
    }
    out.push(("Reached By".into(), linked(m, i, false), 0));
    out.push(("Reaches".into(), linked(m, i, true), 0));
    for (label, v) in [("Owner", n.owner.as_ref().map(|o| o.name.clone())), ("Project", n.project.as_ref().map(|o| o.name.clone()))] {
        if let Some(v) = v {
            out.push((label.into(), v, 0));
        }
    }
    if !n.location.is_empty() {
        out.push(("Location".into(), n.location.clone(), 0));
    }
    out.retain(|(_, v, _)| !v.is_empty());
    out
}

pub fn table_columns() -> ModelRc<crate::TableColumn> {
    let cols = [("Service", 260.0), ("Health", 120.0), ("Group", 200.0), ("Reaches", 300.0)];
    ModelRc::new(VecModel::from(cols.iter().map(|(t, w)| crate::TableColumn { title: (*t).into(), width: *w }).collect::<Vec<_>>()))
}

pub fn table_row(m: &ServiceMap, i: usize) -> TableRow {
    let n = &m.nodes[i];
    let (h, tone) = if n.health.is_empty() { ("—".to_string(), 0) } else { rows::health(&n.health) };
    let group = details(m, i).into_iter().find(|(l, _, _)| l == "Group").map(|x| x.1).unwrap_or_default();
    let cells = vec![
        crate::TableCell { text: n.name.as_str().into(), sub: rows::title_case(&n.kind).into(), tone: 0 },
        crate::TableCell { text: h.into(), sub: SharedString::new(), tone },
        crate::TableCell { text: group.into(), sub: SharedString::new(), tone: 0 },
        crate::TableCell { text: linked(m, i, true).into(), sub: SharedString::new(), tone: 0 },
    ];
    TableRow { id: n.id.as_str().into(), cells: ModelRc::new(VecModel::from(cells)), button: Default::default() }
}

/// The services and how they connect, without the automation layer.
pub async fn fetch(client: &Client) -> wemanageit::Result<(Data, Option<String>)> {
    let query = [("types", "runs-on,part-of,depends-on,routes-to,stores-on"), ("layers", "")];
    let g: Graph = client.call_as("GET", "/api/inventory/graph", &query, None).await?;
    let m = layout(g);
    let note = if m.grouped {
        Some("grouped by kind; open the browser to expand a group".to_string())
    } else if m.truncated {
        Some(format!("the first {CAP}; the browser draws the rest"))
    } else {
        None
    };
    Ok((Data::Map(Box::new(m)), note))
}

#[cfg(test)]
mod tests {
    use super::*;
    use wmi_desktop_core::models::GraphEdge;

    fn node(id: &str, kind: &str) -> GraphNode {
        GraphNode { id: id.into(), name: id.into(), kind: kind.into(), ..Default::default() }
    }
    fn edge(from: &str, to: &str, kind: &str) -> GraphEdge {
        GraphEdge { from: from.into(), to: to.into(), kind: kind.into(), ..Default::default() }
    }

    #[test]
    fn frames_by_stack_and_draws_edges() {
        let g = Graph {
            nodes: vec![node("authentik", "stack"), node("server", "container"), node("db", "container"), node("traefik", "container")],
            edges: vec![
                edge("server", "authentik", "part-of"),
                edge("db", "authentik", "part-of"),
                edge("server", "db", "depends-on"),
                edge("traefik", "server", "routes-to"),
            ],
            ..Default::default()
        };
        let m = layout(g);
        assert_eq!(m.nodes.iter().map(|n| n.id.as_str()).collect::<Vec<_>>(), ["server", "db", "traefik"]);
        assert_eq!(m.frames[0].0, "AUTHENTIK");
        assert_eq!(m.frames[1].0, "CONTAINERS");
        assert_eq!(m.edges.len(), 2);
        let (hot, cold) = edge_paths(&m, Some(2));
        assert!(hot.starts_with('M') && cold.starts_with('M'));
        let d = details(&m, 0);
        assert!(d.iter().any(|(l, v, _)| l == "Reached By" && v == "traefik"));
        assert!(d.iter().any(|(l, v, _)| l == "Reaches" && v == "db"));
    }
}
