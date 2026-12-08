//! Images, Networks and Volumes as the web's: one Server at a time (the
//! same Server the Containers page shows), the web's columns and each row's
//! buttons.
//!
//! Images: the filter (All, In Use, Unused, Dangling and, once checked,
//! Updates Available), the summary line, Check for Updates with each tag's
//! answer, Layers, Inspect and Pull Update. Networks: Details (with
//! Disconnect) and Connect. Volumes: Details, Attach and Measure Sizes.
//! Removing an image, a network or a volume, and pruning, are permanent
//! deletes: the browser's.

use std::collections::{BTreeMap, BTreeSet};
use std::sync::Mutex;

use serde_json::{json, Value};
use slint::{ModelRc, SharedString, VecModel};
use wmi_desktop_core::models::{DockerNetwork, DockerVolume, LocalImage};

use crate::forms::{Field, Form, Kind};
use crate::operations::catalog::urlencode;
use crate::pages::Fleet;
use crate::rows::{cell, columns, row};
use crate::{AppState, Picker, RowButtons, TableMenuItem, TableRow};

/// One tag's answer from Check for Updates.
#[derive(Clone, Default, Debug, PartialEq)]
pub struct Update {
    pub status: String,
    pub message: String,
}

/// The Images filter, as the web's select.
static FILTER: Mutex<String> = Mutex::new(String::new());
/// Check for Updates' answers by Server, then tag.
static UPDATES: Mutex<BTreeMap<String, BTreeMap<String, Update>>> = Mutex::new(BTreeMap::new());
/// The Servers whose volume sizes were measured.
static MEASURED: Mutex<BTreeSet<String>> = Mutex::new(BTreeSet::new());

const FILTERS: [(&str, &str); 5] =
    [("all", "All Images"), ("used", "In Use"), ("unused", "Unused"), ("dangling", "Dangling"), ("updates", "Updates Available")];

fn filter() -> String {
    FILTER.lock().map(|f| f.clone()).unwrap_or_default()
}

pub fn updates(server: &str) -> BTreeMap<String, Update> {
    UPDATES.lock().ok().and_then(|m| m.get(server).cloned()).unwrap_or_default()
}

/// Keeps what Check for Updates answered for a Server.
pub fn set_updates(server: &str, list: &Value) {
    let mut m = BTreeMap::new();
    for u in list.as_array().into_iter().flatten() {
        let tag = u["tag"].as_str().unwrap_or_default().to_string();
        m.insert(tag, Update { status: u["status"].as_str().unwrap_or_default().into(), message: u["message"].as_str().unwrap_or_default().into() });
    }
    if let Ok(mut x) = UPDATES.lock() {
        x.insert(server.to_string(), m);
    }
}

pub fn measured(server: &str) -> bool {
    MEASURED.lock().map(|m| m.contains(server)).unwrap_or(false)
}

pub fn measure(server: &str) {
    if let Ok(mut m) = MEASURED.lock() {
        m.insert(server.to_string());
    }
}

/// The network whose details are open, for Disconnect.
static NETWORK: Mutex<Option<(String, DockerNetwork)>> = Mutex::new(None);

pub fn keep_network(server: &str, n: &DockerNetwork) {
    if let Ok(mut x) = NETWORK.lock() {
        *x = Some((server.to_string(), n.clone()));
    }
}

pub fn kept_network() -> Option<(String, DockerNetwork)> {
    NETWORK.lock().ok().and_then(|x| x.clone())
}

/// The Images filter's choice, by its index among the options shown.
pub fn choose_filter(index: i32, checked: bool) {
    let shown = if checked { 5 } else { 4 };
    let i = usize::try_from(index).unwrap_or(0).min(shown - 1);
    if let Ok(mut f) = FILTER.lock() {
        *f = FILTERS[i].0.to_string();
    }
}

/// Sizes in binary units, as the web's (`812.0 MiB`).
pub fn kib(n: i64) -> String {
    if n <= 0 {
        return "0 B".into();
    }
    let units = ["B", "KiB", "MiB", "GiB", "TiB"];
    let mut v = n as f64;
    let mut u = 0;
    while v >= 1024.0 && u < units.len() - 1 {
        v /= 1024.0;
        u += 1;
    }
    if u == 0 {
        format!("{n} B")
    } else {
        format!("{v:.1} {}", units[u])
    }
}

fn short(id: &str) -> String {
    id.trim_start_matches("sha256:").chars().take(12).collect()
}

/// An RFC 3339 time's day as `YYYY-MM-DD`, or a dash.
fn day(t: &str) -> String {
    if t.len() >= 10 {
        t[..10].to_string()
    } else {
        "—".into()
    }
}

fn item(id: &str, label: &str) -> TableMenuItem {
    TableMenuItem { id: id.into(), label: label.into() }
}

fn buttons(items: Vec<TableMenuItem>) -> RowButtons {
    RowButtons { items: ModelRc::new(VecModel::from(items)) }
}

fn picker(id: &str, options: Vec<String>, chosen: usize) -> Picker {
    Picker { id: id.into(), options: ModelRc::new(VecModel::from(options.into_iter().map(SharedString::from).collect::<Vec<_>>())), chosen: chosen as i32 }
}

/// The toolbar's Server select, shared with Containers; returns the
/// chosen Server's id and its index into the Fleet's servers.
fn server(s: &AppState, fl: &Fleet) -> (String, Option<usize>) {
    crate::docker::set_servers(&fl.envs);
    let servers = crate::docker::servers();
    let sid = crate::docker::server_id(&servers);
    let at = servers.iter().position(|e| e.id == sid).unwrap_or(0);
    s.set_list_pickers(ModelRc::new(VecModel::from(vec![picker("server", servers.iter().map(|e| e.name.clone()).collect(), at)])));
    (sid.clone(), fl.envs.iter().position(|e| e.id == sid))
}

/// What every one of these pages sets the same way.
fn look(s: &AppState, cols: &[(&str, f32)], acts: Vec<RowButtons>, width: f32) {
    s.set_list_columns(columns(cols));
    s.set_list_row_actions(ModelRc::new(VecModel::from(acts)));
    s.set_list_row_menus(ModelRc::default());
    s.set_list_actions_title("Actions".into());
    s.set_list_actions_width(width);
    s.set_list_row_height(72.0);
    s.set_list_summary(SharedString::new());
    s.set_list_tabs(ModelRc::default());
    s.set_list_actions(ModelRc::new(VecModel::from(vec![crate::pages::action("eng-refresh", "@refresh", false, false)])));
}

/// The header's buttons for a page and role (removing and pruning are the
/// browser's).
fn header(s: &AppState, page: &str, role: &str) {
    let mut h = vec![];
    match page {
        "images" => {
            if role != "viewer" {
                h.push(crate::pages::action("eng-check", "Check for Updates", false, false));
            }
            if role == "admin" {
                h.push(crate::pages::action("eng-pull", "Pull Image", true, false));
            }
        }
        "networks" if role == "admin" => h.push(crate::pages::action("net-add", "+  Create Network", true, false)),
        "volumes" if role == "admin" => h.push(crate::pages::action("vol-add", "+  Create Volume", true, false)),
        _ => {}
    }
    s.set_list_header_actions(ModelRc::new(VecModel::from(h)));
}

/// An image's row as the web's: its tags (or Untagged) over the short id,
/// the size, the day it was made, and what uses it.
pub fn image_row(im: &LocalImage, updates: &BTreeMap<String, Update>) -> TableRow {
    let tags = im.tags.clone().unwrap_or_default();
    let name = if tags.is_empty() { "Untagged".to_string() } else { tags.join("\n") };
    let answer = tags.iter().find_map(|t| updates.get(t)).map(|u| match u.status.as_str() {
        "current" => "Up to date",
        "available" => "Update available",
        "local" => "Local only",
        _ => "Check failed",
    });
    let sub = match answer {
        Some(a) => format!("{} · {a}", short(&im.id)),
        None => short(&im.id),
    };
    let used = if im.containers > 0 {
        cell(format!("{} container{}", im.containers, if im.containers > 1 { "s" } else { "" }), "", 61)
    } else {
        cell(if im.dangling { "Dangling" } else { "Unused" }, "", 60)
    };
    row(&im.id, vec![crate::rows::stacked(name, sub, "ID", 46), cell(kib(im.size), "", 0), cell(day(&im.created), "", 0), used])
}

fn available(im: &LocalImage, updates: &BTreeMap<String, Update>) -> Option<String> {
    im.tags.iter().flatten().find(|t| updates.get(*t).is_some_and(|u| u.status == "available")).cloned()
}

/// The Images page; returns the shown rows as indexes into the Fleet's
/// images with their table rows.
pub fn images(s: &AppState, fl: &Fleet, find: &str, role: &str) -> (Vec<usize>, Vec<TableRow>) {
    let (sid, at) = server(s, fl);
    let ups = updates(&sid);
    let checked = !ups.is_empty();
    let mut chosen = filter();
    if chosen.is_empty() || (chosen == "updates" && !checked) {
        chosen = "all".into();
    }
    let mine: Vec<(usize, &LocalImage)> = fl.images.iter().enumerate().filter(|(_, (e, _))| Some(*e) == at).map(|(i, (_, im))| (i, im)).collect();
    let (mut visible, mut table, mut acts) = (vec![], vec![], vec![]);
    for (i, im) in &mine {
        let hay = format!("{} {}", im.tags.clone().unwrap_or_default().join(" "), im.id).to_lowercase();
        let keep = match chosen.as_str() {
            "used" => im.containers > 0,
            "unused" => im.containers == 0,
            "dangling" => im.dangling,
            "updates" => available(im, &ups).is_some(),
            _ => true,
        };
        if !keep || !hay.contains(find) {
            continue;
        }
        visible.push(*i);
        table.push(image_row(im, &ups));
        let mut b = vec![];
        if role == "admin" {
            if available(im, &ups).is_some() {
                b.push(item("eng-pull-update", "Pull Update"));
            }
            b.push(item("eng-layers", "@layers"));
            b.push(item("eng-inspect", "@inspect"));
        }
        acts.push(buttons(b));
    }
    let shown = if checked { 5 } else { 4 };
    let labels: Vec<String> = FILTERS[..shown].iter().map(|f| f.1.to_string()).collect();
    let pos = FILTERS.iter().position(|f| f.0 == chosen).unwrap_or(0);
    s.set_list_pickers_after(ModelRc::new(VecModel::from(vec![picker("images", labels, pos)])));
    look(s, &[("Image", 340.0), ("Size", 120.0), ("Created", 130.0), ("Used By", 150.0)], acts, 130.0);
    header(s, "images", role);
    let total: i64 = mine.iter().map(|(_, im)| im.size).sum();
    let unused: i64 = mine.iter().filter(|(_, im)| im.containers == 0).map(|(_, im)| im.size).sum();
    let mut note = format!("{} images · {} · {} not used by any container", mine.len(), kib(total), kib(unused));
    if checked {
        let n = ups.values().filter(|u| u.status == "available").count();
        note.push_str(&format!(" · {n} update{} available", if n == 1 { "" } else { "s" }));
    }
    s.set_list_note(note.into());
    (visible, table)
}

/// A network's row as the web's.
pub fn network_row(n: &DockerNetwork) -> TableRow {
    let traits: Vec<&str> = [
        Some(n.scope.as_str()).filter(|x| !x.is_empty()),
        n.predefined.then_some("predefined"),
        n.internal.then_some("internal"),
        n.attachable.then_some("attachable"),
        n.ipv6.then_some("IPv6"),
    ]
    .into_iter()
    .flatten()
    .collect();
    let subnets: Vec<&str> = n.subnets.iter().flatten().map(|x| x.subnet.as_str()).collect();
    let attached = n.containers.as_ref().map_or(0, Vec::len);
    row(
        &n.id,
        vec![
            crate::rows::stacked(n.name.as_str(), n.id.chars().take(12).collect::<String>(), "ID", 46),
            crate::rows::stacked2(n.driver.as_str(), traits.join(" · "), "Options", (subnets.join(", "), "Subnet", true), 0),
            if attached > 0 { cell(format!("{attached} attached"), "", 61) } else { cell("Unused", "", 60) },
        ],
    )
}

pub fn networks(s: &AppState, fl: &Fleet, role: &str) -> (Vec<usize>, Vec<TableRow>) {
    let (_, at) = server(s, fl);
    let (mut visible, mut table, mut acts) = (vec![], vec![], vec![]);
    for (i, (e, n)) in fl.networks.iter().enumerate() {
        if Some(*e) != at {
            continue;
        }
        visible.push(i);
        table.push(network_row(n));
        let mut b = vec![item("eng-net-details", "Details")];
        if role == "admin" && n.name != "host" && n.name != "none" {
            b.push(item("eng-connect", "Connect"));
        }
        acts.push(buttons(b));
    }
    s.set_list_pickers_after(ModelRc::default());
    s.set_list_filter_off(true);
    // Stacked as the web's (DESIGN.md): the driver with its options and
    // subnets under it.
    look(s, &[("Network", 260.0), ("Driver", 300.0), ("Containers", 140.0)], acts, 200.0);
    header(s, "networks", role);
    s.set_list_note(SharedString::new());
    (visible, table)
}

fn volume_name(v: &DockerVolume) -> String {
    if v.anonymous {
        format!("{}…", v.name.chars().take(12).collect::<String>())
    } else {
        v.name.clone()
    }
}

/// A volume's row as the web's.
pub fn volume_row(v: &DockerVolume) -> TableRow {
    let traits: Vec<&str> =
        [Some(v.driver.as_str()), Some(v.scope.as_str()), v.anonymous.then_some("anonymous")].into_iter().flatten().filter(|x| !x.is_empty()).collect();
    let users: Vec<&str> = v.containers.iter().flatten().map(|c| c.name.as_str()).collect();
    row(
        &v.name,
        vec![
            crate::rows::stacked2(volume_name(v), traits.join(" · "), "Driver", (v.mountpoint.clone(), "Mountpoint", true), 0),
            if users.is_empty() { cell("Unused", "", 60) } else { cell(users.join(", "), "", 61) },
            cell(if v.size >= 0 { kib(v.size) } else { "—".into() }, "", 0),
        ],
    )
}

pub fn volumes(s: &AppState, fl: &Fleet, role: &str) -> (Vec<usize>, Vec<TableRow>) {
    let (sid, at) = server(s, fl);
    let (mut visible, mut table, mut acts) = (vec![], vec![], vec![]);
    for (i, (e, v)) in fl.volumes.iter().enumerate() {
        if Some(*e) != at {
            continue;
        }
        visible.push(i);
        table.push(volume_row(v));
        let mut b = vec![item("eng-vol-details", "Details")];
        if role == "admin" {
            b.push(item("eng-attach", "Attach"));
        }
        acts.push(buttons(b));
    }
    s.set_list_pickers_after(ModelRc::default());
    s.set_list_filter_off(true);
    // Stacked as the web's (DESIGN.md): the name with its driver and its
    // mount point under it.
    look(s, &[("Volume", 460.0), ("Used By", 180.0), ("Size", 110.0)], acts, 170.0);
    header(s, "volumes", role);
    s.set_list_note(SharedString::new());
    let mut tools = vec![crate::pages::action("eng-refresh", "@refresh", false, false)];
    if !measured(&sid) {
        tools.push(crate::pages::action("eng-measure", "Measure Sizes", false, false));
    }
    s.set_list_actions(ModelRc::new(VecModel::from(tools)));
    (visible, table)
}

fn pairs(m: &Option<BTreeMap<String, String>>) -> String {
    let list: Vec<String> = m.iter().flatten().map(|(k, v)| format!("{k}={v}")).collect();
    if list.is_empty() {
        "—".into()
    } else {
        list.join(", ")
    }
}

/// A network's details, as the web's dialog.
pub fn network_text(n: &DockerNetwork) -> String {
    let subnets: Vec<String> = n
        .subnets
        .iter()
        .flatten()
        .map(|x| {
            let mut t = x.subnet.clone();
            if !x.gateway.is_empty() {
                t.push_str(&format!(" via {}", x.gateway));
            }
            if !x.ip_range.is_empty() {
                t.push_str(&format!(" (range {})", x.ip_range));
            }
            t
        })
        .collect();
    let mut out = format!(
        "Driver    {} · {}\nSubnets   {}\nOptions   {}\nLabels    {}\n\nAttached Containers\n",
        n.driver,
        n.scope,
        if subnets.is_empty() { "—".into() } else { subnets.join(", ") },
        pairs(&n.options),
        pairs(&n.labels)
    );
    let list = n.containers.clone().unwrap_or_default();
    if list.is_empty() {
        out.push_str("No containers are attached.\n");
    }
    for c in list {
        let addr: Vec<&str> = [c.ipv4.as_str(), c.ipv6.as_str()].into_iter().filter(|x| !x.is_empty()).collect();
        out.push_str(&format!("  {:<24} {}\n", c.name, addr.join(", ")));
    }
    out
}

/// A volume's details, as the web's dialog.
pub fn volume_text(v: &DockerVolume) -> String {
    let mut out = format!(
        "Name        {}\nDriver      {} · {}\nMountpoint  {}\nCreated     {}\nOptions     {}\nLabels      {}\n\nContainers Using This Volume\n",
        v.name,
        v.driver,
        v.scope,
        if v.mountpoint.is_empty() { "—" } else { v.mountpoint.as_str() },
        if v.created.is_empty() { "—".to_string() } else { v.created.replace('T', " ").trim_end_matches('Z').chars().take(19).collect() },
        pairs(&v.options),
        pairs(&v.labels)
    );
    let list = v.containers.clone().unwrap_or_default();
    if list.is_empty() {
        out.push_str("No containers use this volume.\n");
    }
    for c in list {
        out.push_str(&format!("  {:<24} {:<28} {}\n", c.name, format!("{}{}", c.target, if c.read_only { " (read-only)" } else { "" }), c.state));
    }
    out
}

/// An image's layers, as the web's table: the command, its size and when.
pub fn layers_text(list: &Value) -> String {
    let mut out = String::new();
    for l in list.as_array().into_iter().flatten() {
        let by = l["createdBy"].as_str().filter(|x| !x.is_empty()).unwrap_or("—");
        let when = l["created"].as_str().unwrap_or_default().replace('T', " ");
        out.push_str(&format!("{:>10}  {}  {}\n", kib(l["size"].as_i64().unwrap_or(0)), when.chars().take(16).collect::<String>(), by));
        if let Some(c) = l["comment"].as_str().filter(|x| !x.is_empty()) {
            out.push_str(&format!("            {c}\n"));
        }
    }
    if out.is_empty() {
        "No layers.".into()
    } else {
        format!("{:>10}  {:<16}  Created By\n{out}", "Size", "Created")
    }
}

/// The containers of a Server as Select options (their names).
fn names(containers: &Value) -> Vec<(String, String)> {
    containers
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|c| c["Names"][0].as_str().map(|n| n.trim_start_matches('/').to_string()))
        .map(|n| (n.clone(), n))
        .collect()
}

fn env_base(server: &str, what: &str) -> String {
    format!("/api/environments/{}/{what}", urlencode(server))
}

/// Connect a container to a network.
pub fn connect_form(server: &str, n: &DockerNetwork, containers: &Value) -> Form {
    let fields = vec![
        Field::new("container", "Container", Kind::Select(names(containers))).required(),
        Field::text("aliases", "Aliases").hint("Other names the container answers to on this network."),
        Field::text("ipv4", "IPv4 address").hint("Optional; must be inside the network's subnet."),
    ];
    let mut f =
        Form::new("eng-connect", &format!("Connect to {}", n.name), "POST", format!("{}/{}/connect", env_base(server, "networks"), urlencode(&n.id)), fields);
    f.editing = false;
    f.submit = "Connect".into();
    f.shape = |_, b| {
        let aliases: Vec<Value> =
            b["aliases"].as_str().unwrap_or_default().split(|c: char| c == ',' || c.is_whitespace()).filter(|x| !x.is_empty()).map(|x| json!(x)).collect();
        b["aliases"] = Value::Array(aliases);
    };
    f.done = format!("Connected to {}.", n.name);
    f
}

/// Disconnect an attached container from a network.
pub fn disconnect_form(server: &str, n: &DockerNetwork) -> Form {
    let list: Vec<(String, String)> = n.containers.iter().flatten().map(|c| (c.name.clone(), c.name.clone())).collect();
    let fields = vec![Field::new("container", "Container", Kind::Select(list)).required()];
    let mut f = Form::new(
        "eng-disconnect",
        &format!("Disconnect from {}", n.name),
        "POST",
        format!("{}/{}/disconnect", env_base(server, "networks"), urlencode(&n.id)),
        fields,
    );
    f.editing = false;
    f.intro = "The container keeps running; it can no longer reach this network.".into();
    f.base = json!({"force": true});
    f.submit = "Disconnect".into();
    f.done = format!("Disconnected from {}.", n.name);
    f
}

/// Attach a volume to a container, which Docker does by replacing it.
pub fn attach_form(server: &str, v: &DockerVolume, containers: &Value) -> Form {
    let fields = vec![
        Field::new("container", "Container", Kind::Select(names(containers))).required(),
        Field::text("target", "Path in the container").required().hint("Such as /data."),
        Field::new("readOnly", "Read-only", Kind::Check),
    ];
    let mut f = Form::new(
        "eng-attach",
        &format!("Attach {}", volume_name(v)),
        "POST",
        format!("{}/{}/attach", env_base(server, "volumes"), urlencode(&v.name)),
        fields,
    );
    f.editing = false;
    f.intro =
        "Docker cannot add a mount to an existing container, so it is replaced with the same settings plus this mount. It restarts if it was running.".into();
    f.submit = "Attach and Replace".into();
    f.done = "Replacing the container with the new mount. Follow it in Executions.".into();
    f
}

/// Pull an Image onto the chosen Server, its reference filled in.
pub fn pull_form(server: &str, image: &str) -> Form {
    let fields = vec![Field::text("image", "Image reference")
        .required()
        .value(image)
        .placeholder("nginx:alpine")
        .hint("Private images use the credentials of a matching registry. Containers keep their current image until they are redeployed.")];
    let mut f = Form::new("img-pull", "Pull an Image", "POST", format!("{}/pull", env_base(server, "images")), fields);
    f.editing = false;
    f.submit = "Pull Image".into();
    f.done = "Pull queued. Its progress is in Executions.".into();
    f
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn rows_read_as_the_web() {
        let im: LocalImage = serde_json::from_value(
            json!({"id": "sha256:8c2f61d0e3a4ff", "tags": ["jellyfin/jellyfin:10.9"], "size": 812_000_000, "created": "2026-11-12T08:14:00Z", "containers": 1}),
        )
        .unwrap();
        let r = image_row(&im, &BTreeMap::new());
        let cells: Vec<_> = slint::Model::iter(&r.cells).map(|c| (c.text.to_string(), c.sub.to_string())).collect();
        assert_eq!(cells[0], ("jellyfin/jellyfin:10.9".into(), "8c2f61d0e3a4".into()));
        assert_eq!(cells[1].0, "774.4 MiB");
        assert_eq!(cells[2].0, "2026-11-12");
        assert_eq!(cells[3].0, "1 container");
        let mut ups = BTreeMap::new();
        ups.insert("jellyfin/jellyfin:10.9".to_string(), Update { status: "available".into(), message: String::new() });
        assert_eq!(available(&im, &ups).as_deref(), Some("jellyfin/jellyfin:10.9"));
        let r = image_row(&im, &ups);
        assert_eq!(slint::Model::row_data(&r.cells, 0).unwrap().sub, "8c2f61d0e3a4 · Update available");

        let n: DockerNetwork = serde_json::from_value(json!({"id": "n1aaaaaaaaaaaaaa", "name": "media_default", "driver": "bridge", "scope": "local", "attachable": true, "subnets": [{"subnet": "172.20.0.0/16", "gateway": "172.20.0.1", "ipRange": ""}], "containers": [{"id": "c1", "name": "jellyfin", "ipv4": "172.20.0.2"}], "options": null})).unwrap();
        let r = network_row(&n);
        let cells: Vec<_> = slint::Model::iter(&r.cells).map(|c| (c.text.to_string(), c.sub.to_string())).collect();
        assert_eq!(cells[1], ("bridge".into(), "local · attachable".into()));
        let driver = slint::Model::row_data(&r.cells, 1).unwrap();
        assert_eq!((driver.label.as_str(), driver.sub2.as_str(), driver.label2.as_str(), driver.mono2), ("Options", "172.20.0.0/16", "Subnet", true));
        assert_eq!(cells[2].0, "1 attached");
        assert_eq!(slint::Model::row_count(&r.cells), 3, "stacked into three columns");
        assert!(network_text(&n).contains("172.20.0.0/16 via 172.20.0.1"));

        let v: DockerVolume = serde_json::from_value(json!({"name": "media_config", "driver": "local", "scope": "local", "mountpoint": "/var/lib/docker/volumes/media_config/_data", "size": -1, "containers": [{"id": "c1", "name": "jellyfin", "target": "/config", "readOnly": true, "state": "running"}]})).unwrap();
        let r = volume_row(&v);
        let name = slint::Model::row_data(&r.cells, 0).unwrap();
        assert_eq!(
            (name.sub.as_str(), name.sub2.as_str(), name.label2.as_str()),
            ("local · local", "/var/lib/docker/volumes/media_config/_data", "Mountpoint")
        );
        assert_eq!(slint::Model::row_data(&r.cells, 1).unwrap().text, "jellyfin");
        assert_eq!(slint::Model::row_data(&r.cells, 2).unwrap().text, "—");
        assert!(volume_text(&v).contains("/config (read-only)"));
    }

    #[test]
    fn forms_send_what_the_web_sends() {
        let n = DockerNetwork { id: "n1".into(), name: "media_default".into(), ..Default::default() };
        let ctrs = json!([{"Id": "c1", "Names": ["/jellyfin"]}, {"Id": "c2", "Names": ["/sonarr"]}]);
        let f = connect_form("e1", &n, &ctrs);
        assert_eq!(f.path, "/api/environments/e1/networks/n1/connect");
        let mut b = json!({"container": "jellyfin", "aliases": "media, jf", "ipv4": ""});
        (f.shape)(&f, &mut b);
        assert_eq!(b["aliases"], json!(["media", "jf"]));
        let d = disconnect_form("e1", &n);
        assert_eq!(d.path, "/api/environments/e1/networks/n1/disconnect");
        assert_eq!(d.base["force"], json!(true));
        let v = DockerVolume { name: "media_config".into(), ..Default::default() };
        assert_eq!(attach_form("e1", &v, &ctrs).path, "/api/environments/e1/volumes/media_config/attach");
        let p = pull_form("e1", "jellyfin/jellyfin:10.9");
        assert_eq!(p.path, "/api/environments/e1/images/pull");
        assert_eq!(p.fields[0].value, "jellyfin/jellyfin:10.9");
        assert!(layers_text(&json!([{"createdBy": "RUN apt-get", "size": 2048, "created": "2026-11-01T10:00:00Z"}])).contains("2.0 KiB"));
    }
}
