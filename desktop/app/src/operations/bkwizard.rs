//! The Recovery tab's restore wizard as the web's (web/src/modules/backups/
//! recovery/RestoreWizard.tsx, ContainerRestore.tsx, MachineRestore.tsx):
//! a container or a whole machine restored in five steps. Choose the
//! recovery point (or a point in time), choose where, review the plan the
//! Server's agent made without changing anything, confirm, then follow the
//! restore. Nothing is written before the confirm step.
//!
//! It is drawn as panels in place of the Recovery list (owner
//! "backup-wizard"): the crumbs, the title with its kind tag, the steps,
//! then the step's panel on the left and the facts on the right.

use std::cell::RefCell;
use std::collections::BTreeMap;
use std::rc::Rc;
use std::sync::atomic::{AtomicU64, Ordering};

use serde_json::{json, Value};
use slint::{ComponentHandle, Model};

use crate::kube::{one, row, sec, t, two, Cx};
use crate::{App, AppState, KAct, KBand, KCell, KLine, KRow, KSec};

const STEPS: [&str; 5] = ["Recovery point", "Target", "Review", "Confirm", "Restore"];
const OWNER: &str = "backup-wizard";
const BACK: &str = "M19 12H5 M12 19l-7-7 7-7";
const RESTORE: &str = "M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8 M3 3v5h5";
const HISTORY: &str = "M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8 M3 3v5h5 M12 7v5l4 2";
const NEXT: &str = "M5 12h14 M12 5l7 7-7 7";
/// The left column's share of the width (the web's workspace-columns).
const MAIN: f32 = 0.67;

/// Where a container goes (the web's ContainerTarget).
#[derive(Clone, Debug, PartialEq)]
struct ContainerTarget {
    environment: String,
    replace: bool,
    name: String,
    bind_root: String,
    drop_ports: bool,
    start: bool,
}

/// Where a machine goes (the web's MachineTarget): each original disk
/// onto a disk of the recovery Server.
#[derive(Clone, Debug, Default, PartialEq)]
struct MachineTarget {
    environment: String,
    disks: BTreeMap<String, String>,
    new_identity: bool,
}

/// The wizard as being filled.
#[derive(Clone, Default)]
struct Wiz {
    item: Value,
    /// The Servers reached through an agent (the web's agentServers).
    servers: Vec<Value>,
    step: usize,
    points: Option<Vec<Value>>,
    point: String,
    at: String,
    at_note: String,
    manifest: Option<Value>,
    manifest_error: String,
    container: Option<ContainerTarget>,
    machine: MachineTarget,
    disks: Option<Vec<Value>>,
    disks_error: String,
    disks_loading: bool,
    plan: Option<Value>,
    confirm: String,
    job: String,
    run_state: String,
    run_output: String,
    outcome: Option<Value>,
    error: String,
    busy: bool,
}

impl Wiz {
    fn machine(&self) -> bool {
        s(&self.item, "kind") == "machine"
    }
    fn selected(&self) -> Option<&Value> {
        self.points.as_ref()?.iter().find(|p| s(p, "id") == self.point)
    }
    fn conflicts(&self) -> usize {
        let p = self.plan.as_ref().map_or(&Value::Null, |p| p);
        let c = if p["container"].is_object() { &p["container"]["conflicts"] } else { &p["machine"]["conflicts"] };
        c.as_array().map_or(0, Vec::len)
    }
    fn target_ready(&self) -> bool {
        if self.machine() {
            !self.machine.environment.is_empty() && !self.machine.disks.is_empty()
        } else {
            self.container.as_ref().is_some_and(|c| !c.environment.is_empty() && !c.name.is_empty())
        }
    }
    /// The plan's kind of restore: erasing disks, replacing the original,
    /// or a copy beside it.
    fn destructive(&self) -> bool {
        let p = self.plan.as_ref().map_or(&Value::Null, |p| p);
        s(p, "kind") == "machine" || s(&p["container"], "mode") == "replace"
    }
    /// Whether the confirm step's button may run the plan.
    fn can_run(&self) -> bool {
        let Some(p) = &self.plan else { return false };
        !self.busy && s(p, "snapshotId") == self.point && (s(p, "confirm").is_empty() || self.confirm == s(p, "confirm"))
    }
}

thread_local! {
    static WIZ: RefCell<Option<Wiz>> = const { RefCell::new(None) };
}

/// Bumped whenever the wizard opens or closes, so an answer for a wizard
/// that is gone is dropped.
static GEN: AtomicU64 = AtomicU64::new(0);

fn get() -> Option<Wiz> {
    WIZ.with(|w| w.borrow().clone())
}

fn with(f: impl FnOnce(&mut Wiz)) {
    WIZ.with(|w| {
        if let Some(w) = w.borrow_mut().as_mut() {
            f(w);
        }
    });
}

fn s<'a>(v: &'a Value, k: &str) -> &'a str {
    v[k].as_str().unwrap_or("")
}
fn n(v: &Value, k: &str) -> i64 {
    v[k].as_f64().unwrap_or(0.0) as i64
}
fn arr(v: &Value, k: &str) -> Vec<Value> {
    v[k].as_array().cloned().unwrap_or_default()
}
fn strs(v: &Value) -> Vec<String> {
    v.as_array().into_iter().flatten().filter_map(|x| x.as_str().map(String::from)).collect()
}
fn bytes(x: i64) -> String {
    super::bkrecovery::bytes(x)
}
fn short(id: &str) -> String {
    id.chars().take(8).collect()
}
fn long(t: &str) -> String {
    super::incoverview::us_long(t)
}
fn dash(x: &str) -> String {
    crate::kube::dash(x)
}
/// 3410 as 3,410 (the web's toLocaleString of a number).
fn grouped(x: i64) -> String {
    let digits = x.abs().to_string();
    let mut out = if x < 0 { "-".to_string() } else { String::new() };
    for (i, c) in digits.chars().enumerate() {
        if i > 0 && (digits.len() - i) % 3 == 0 {
            out.push(',');
        }
        out.push(c);
    }
    out
}

fn test_tone(st: &str) -> i32 {
    match st {
        "passed" => 1,
        "failed" => 3,
        "" => 9,
        _ => 2,
    }
}
fn test_words(st: &str) -> String {
    match st {
        "passed" => "Restore test passed".into(),
        "failed" => "Restore test failed".into(),
        "" => "Not restore-tested".into(),
        other => format!("Restore test {other}"),
    }
}

/// The web's localInput: now as a datetime-local value, in local time.
fn local_input(now: i64) -> String {
    let off = wmi_desktop_platform::utc_offset_minutes() as i64 * 60;
    super::oncall::stamp(now + off)[..16].replace('T', " ")
}

/// A typed local time ("2026-11-22 02:05", or with a T) as UTC RFC 3339,
/// `off` seconds east of UTC.
fn utc_of(local: &str, off: i64) -> Option<String> {
    let l = local.trim().replacen(' ', "T", 1);
    if l.len() != 16 || l.as_bytes().get(10) != Some(&b'T') {
        return None;
    }
    let x = super::secs(&format!("{l}:00Z"))?;
    Some(super::oncall::stamp(x - off))
}

/// The web's agentServers: Servers reached through an agent.
fn agent_servers(envs: &Value) -> Vec<Value> {
    let list = envs.as_array().or_else(|| envs["environments"].as_array()).cloned().unwrap_or_default();
    list.into_iter().filter(|e| s(e, "kind") == "docker" && s(e, "endpoint").starts_with("agent://")).collect()
}

fn tags(e: &Value) -> Vec<String> {
    strs(&e["tags"])
}

/// The web's containerTargetFor.
fn container_target(item: &Value, servers: &[Value]) -> ContainerTarget {
    let name = s(item, "name");
    ContainerTarget {
        environment: servers.iter().find(|e| s(e, "name") == s(item, "host")).map(|e| s(e, "id").to_string()).unwrap_or_default(),
        replace: false,
        name: format!("{name}-restored"),
        bind_root: format!("/srv/restored/{name}"),
        drop_ports: true,
        start: true,
    }
}

/// The web's recoveryServers: other Servers, those enrolled from recovery
/// media first; the machine's own agent cannot rebuild its own disks.
fn recovery_servers(servers: &[Value], item: &Value) -> Vec<Value> {
    let mut l: Vec<Value> = servers.iter().filter(|e| s(e, "name") != s(item, "host")).cloned().collect();
    l.sort_by(|a, b| {
        let ra = tags(a).iter().any(|x| x == "recovery");
        let rb = tags(b).iter().any(|x| x == "recovery");
        rb.cmp(&ra).then_with(|| s(a, "name").cmp(s(b, "name")))
    });
    l
}

/// The disks a manifest's disks go onto: each original disk with
/// partitions onto the first free disk here that is large enough and not
/// in use.
fn propose(manifest: &Value, disks: &[Value]) -> BTreeMap<String, String> {
    let mut used: Vec<String> = vec![];
    let mut next = BTreeMap::new();
    for d in arr(manifest, "disks").iter().filter(|d| !arr(d, "partitions").is_empty()) {
        if let Some(fit) = disks.iter().find(|t| !used.iter().any(|u| u == s(t, "path")) && arr(t, "mounted").is_empty() && n(t, "size") >= n(d, "size")) {
            next.insert(s(d, "path").to_string(), s(fit, "path").to_string());
            used.push(s(fit, "path").to_string());
        }
    }
    next
}

/// The body the review step plans with.
fn plan_body(w: &Wiz) -> (String, Value) {
    if w.machine() {
        let m = &w.machine;
        (
            "/api/backup-recovery/machine/plan".into(),
            json!({"snapshotId": w.point, "environmentId": m.environment, "disks": m.disks, "newIdentity": m.new_identity}),
        )
    } else {
        let c = w.container.clone().unwrap_or_else(|| container_target(&w.item, &w.servers));
        (
            "/api/backup-recovery/container/plan".into(),
            json!({"snapshotId": w.point, "environmentId": c.environment, "mode": if c.replace { "replace" } else { "alongside" },
                "name": if c.replace { "" } else { c.name.as_str() }, "bindRoot": c.bind_root, "dropPorts": c.drop_ports, "start": c.start}),
        )
    }
}

/// How the restore went (the web's RunProgress): the Status tone and its
/// words, from the execution's state and the plan's own outcome.
fn run_words(state: &str, outcome: Option<&Value>) -> (i32, String) {
    let status = outcome.map_or("", |o| s(o, "status"));
    let created = outcome.map_or(0, |o| o["result"]["created"].as_array().map_or(0, Vec::len));
    if state == "succeeded" || status == "restored" {
        (1, "Restored".into())
    } else if status == "changed" {
        (2, "Stopped before writing: the Server or the snapshot changed since the review".into())
    } else if state == "failed" || state == "cancelled" {
        if created > 0 {
            (2, "Partly restored".into())
        } else {
            (3, if state == "cancelled" { "Cancelled" } else { "Failed" }.into())
        }
    } else {
        (
            4,
            match state {
                "pending" => "Waiting to start".into(),
                "running" => "Restoring".into(),
                other => other.to_string(),
            },
        )
    }
}

// ---- Drawing ----

/// What a settings row of the step's panel stands for, so a click, choice
/// or typing finds it again.
#[derive(Clone, Debug, PartialEq)]
enum Role {
    None,
    Pit,
    Point(usize),
    Alongside,
    Replace,
    Server,
    Name,
    BindRoot,
    DropPorts,
    StartIt,
    RecoveryServer,
    Disk(String),
    NewIdentity,
    Confirm,
}

/// Settings rows with what each stands for, one column or two (widths as
/// the renderer's pairs: -1 an empty half, -2 the whole width).
#[derive(Default)]
struct Rows {
    rows: Vec<KRow>,
    roles: Vec<Role>,
    widths: Vec<f32>,
}

impl Rows {
    fn push(&mut self, r: KRow, role: Role) -> f32 {
        self.rows.push(r);
        self.roles.push(role);
        (self.rows.len() - 1) as f32
    }
    fn full(&mut self, r: KRow, role: Role) {
        let i = self.push(r, role);
        self.widths.extend([i, -2.0]);
    }
    fn left(&mut self, r: KRow, role: Role) {
        let i = self.push(r, role);
        self.widths.extend([i, -1.0]);
    }
    fn pair(&mut self, a: (KRow, Role), b: (KRow, Role)) {
        let i = self.push(a.0, a.1);
        let j = self.push(b.0, b.1);
        self.widths.extend([i, j]);
    }
    fn finish(self, mut k: KSec) -> (KSec, Vec<Role>) {
        k.rows = super::model(self.rows);
        k.widths = super::model(self.widths);
        (k, self.roles)
    }
}

fn kind(mut r: KRow, k: i32) -> KRow {
    r.kind = k;
    r
}
fn words(text: impl Into<String>) -> KRow {
    kind(row(vec![t(text)]), 6)
}
fn tick(label: &str, sub: &str, on: bool, bold: bool) -> KRow {
    let mut r = kind(row(vec![t(label).sub(sub)]), if bold { 0 } else { 5 });
    r.on = on;
    // The bold rows are one of several choices: radio buttons, as the web's.
    r.pick = i32::from(bold);
    r
}
fn text_box(label: &str, value: &str, placeholder: &str, hint: &str) -> KRow {
    let mut cells = vec![t(label).sub(placeholder).sub2(value)];
    if !hint.is_empty() {
        cells.push(t(hint));
    }
    kind(row(cells), 1)
}
fn choice(label: &str, options: Vec<String>, pick: usize, hint: &str) -> KRow {
    let mut cells = vec![t(label)];
    if !hint.is_empty() {
        cells.push(t(hint));
    }
    let mut r = kind(row(cells), 2);
    r.options = crate::kube::strings(&options);
    r.pick = pick as i32;
    r
}
fn pieces(cells: Vec<KCell>) -> KRow {
    kind(row(cells), 27)
}
fn status(tone: i32, text: impl Into<String>) -> KCell {
    KCell { lines: super::model(vec![KLine { kind: 2, tone, text: text.into().into(), ..Default::default() }]), ..Default::default() }
}
fn tag(text: &str) -> KCell {
    t(text).tone(5)
}
fn muted(text: impl Into<String>) -> KCell {
    KCell { sub: text.into().into(), ..Default::default() }
}
fn button(id: &str, label: &str, primary: bool, lead: &str, off: bool) -> KAct {
    let mut a = crate::kube::act(id, label, primary);
    a.lead = lead.into();
    a.off = off;
    a
}

/// The item's line under the title.
fn meta(item: &Value) -> String {
    let points = n(item, "points");
    let policies = strs(&item["policies"]);
    format!(
        "{}{} · {points} recovery {} · {}",
        if s(item, "kind") == "machine" { "Backed up from " } else { "On " },
        s(item, "host"),
        if points == 1 { "point" } else { "points" },
        if policies.is_empty() { "imported".to_string() } else { policies.join(", ") }
    )
}

/// The crumbs, the title, its kind tag and line, and the steps.
fn head(w: &Wiz) -> Vec<KSec> {
    let name = s(&w.item, "name");
    let mut crumbs = sec("wz-crumbs", 13, "");
    crumbs.rows = super::model(vec![pieces(vec![t("Recovery").link(), muted("/"), muted(name)])]);
    crumbs.widths = super::model(vec![640.0]);
    // The title with its kind tag beside it, the facts under it.
    let mut title = sec("wz-title", 11, &format!("Restore {name}"));
    title.meta = if w.machine() { "Machine" } else { "Container" }.into();
    title.note = meta(&w.item).into();
    let mut steps = sec("wz-steps", 13, "");
    let mut rows = vec![];
    let mut widths = vec![];
    for (i, label) in STEPS.iter().enumerate() {
        // Done steps: a muted circle with a check, as the web's.
        let cells = if i < w.step {
            vec![t("").tone(17), muted(*label)]
        } else if i == w.step {
            vec![t((i + 1).to_string()).tone(16), t(*label).bold()]
        } else {
            vec![t((i + 1).to_string()).tone(15), muted(*label)]
        };
        rows.push(pieces(cells));
        widths.push(label.len() as f32 * 8.5 + 48.0);
    }
    steps.rows = super::model(rows);
    steps.widths = super::model(widths);
    // The web's rule under the steps.
    vec![crumbs, title, steps, sec("wz-rule", 21, "")]
}

/// The step's panel, with what its settings rows stand for.
fn main_panel(w: &Wiz, now: i64) -> (KSec, Vec<Role>) {
    match w.step {
        0 => points_panel(w, now),
        1 if w.machine() => machine_target(w),
        1 => container_target_panel(w),
        2 => review_panel(w, now),
        3 => confirm_panel(w),
        _ => run_panel(w),
    }
}

fn points_panel(w: &Wiz, now: i64) -> (KSec, Vec<Role>) {
    let mut k = sec("wz-main", 7, "Choose the Recovery Point");
    k.meta = match &w.points {
        Some(p) => format!("{} {}, newest first", p.len(), if p.len() == 1 { "point" } else { "points" }).into(),
        None => "Loading…".into(),
    };
    let mut r = Rows::default();
    let mut pit = text_box("Restore to a point in time", &w.at, "YYYY-MM-DD HH:MM", "Picks the newest recovery point at or before it.");
    pit.options = crate::kube::strings(&["Pick That Point".to_string()]);
    if let Some(c) = pit.cells.row_data(0) {
        pit.cells.set_row_data(0, crate::KCell { lead: HISTORY.into(), ..c });
    }
    r.left(pit, Role::Pit);
    if !w.at_note.is_empty() {
        r.full(words(&w.at_note), Role::None);
    }
    for (i, p) in w.points.iter().flatten().enumerate() {
        let policy = if s(p, "policy").is_empty() { "imported" } else { s(p, "policy") };
        // The web's point row: when, what and its id, the size, then the
        // restore test and tags inside the same row.
        let mut cells = vec![
            t(long(s(p, "time"))).sub(crate::infra::ago(s(p, "time"), now)),
            t(format!("{} · {policy}", s(p, "repository"))).sub(short(s(p, "snapshot"))),
            t(bytes(n(p, "bytes"))),
            status(test_tone(s(p, "testStatus")), test_words(s(p, "testStatus"))),
        ];
        if p["image"].as_bool() == Some(true) {
            cells.push(tag("Image saved"));
        }
        if p["held"].as_bool() == Some(true) {
            cells.push(tag("Held"));
        }
        let mut point = kind(row(cells), 28);
        point.on = s(p, "id") == w.point;
        r.full(point, Role::Point(i));
    }
    let mut next = button("wz-next", "Choose Where", true, "", w.selected().is_none());
    next.trail = NEXT.into();
    k.buttons = super::model(vec![next, button("wz-close", "Cancel", false, "", false)]);
    r.finish(k)
}

fn container_target_panel(w: &Wiz) -> (KSec, Vec<Role>) {
    let item = &w.item;
    let (name, host) = (s(item, "name"), s(item, "host"));
    let c = w.container.clone().unwrap_or_else(|| container_target(item, &w.servers));
    let original = w.servers.iter().find(|e| s(e, "name") == host);
    let same = original.is_some_and(|o| s(o, "id") == c.environment);
    let mut k = sec("wz-main", 7, "Choose Where It Goes");
    let mut r = Rows::default();
    r.full(kind(row(vec![t("How")]), 4), Role::None);
    r.full(
        tick(
            "Alongside, as a copy",
            "A new container with new volumes. The original keeps running untouched. Use it to inspect, compare or move.",
            !c.replace,
            true,
        ),
        Role::Alongside,
    );
    let mut inplace = tick(
        &format!("In place of {name}"),
        &if original.is_some() {
            format!("Stops {name} on {host} and renames it, keeping it, then creates the restored container under its name with the recovered data.")
        } else {
            format!("{host} is no longer a Server here; restore alongside on another one.")
        },
        c.replace,
        true,
    );
    inplace.off = original.is_none();
    r.full(inplace, Role::Replace);
    let mut options = vec!["Choose a Server".to_string()];
    options.extend(w.servers.iter().map(|e| format!("{}{}", s(e, "name"), if s(e, "name") == host { " (original)" } else { "" })));
    let at = w.servers.iter().position(|e| s(e, "id") == c.environment).map_or(0, |i| i + 1);
    let hint = if c.replace {
        "Replacing happens on the Server it ran on.".to_string()
    } else if same {
        format!("{host} made this backup.")
    } else {
        format!("A different Server from {host}: the volumes and data are recreated there.")
    };
    let mut server = choice("Server", options, at, &hint);
    server.off = c.replace;
    let mut cname = text_box("Container name", &c.name, "", "");
    cname.off = c.replace;
    r.pair((server, Role::Server), (cname, Role::Name));
    r.left(
        text_box("Bind mounts' data into", &c.bind_root, "", "Empty or new directory on the Server. Original bind paths are never overwritten."),
        Role::BindRoot,
    );
    r.full(tick("Leave published ports out (a copy beside the original would collide)", "", c.drop_ports, false), Role::DropPorts);
    r.full(tick("Start it once restored", "", c.start, false), Role::StartIt);
    k.buttons = super::model(target_buttons(w));
    r.finish(k)
}

fn target_buttons(w: &Wiz) -> Vec<KAct> {
    let mut b = vec![button("wz-back", "Back", false, BACK, w.busy)];
    if w.machine() && !w.machine.environment.is_empty() {
        b.push(button("wz-disks", if w.disks_loading { "Reading disks…" } else { "Read Disks Again" }, false, crate::kube::REFRESH, w.disks_loading));
    }
    b.push(button("wz-review", if w.busy { "Planning on the Server…" } else { "Review Restore" }, true, "", !w.target_ready() || w.busy));
    b
}

/// A recovery disk as its choice reads, and whether it can take `size`.
fn disk_option(t: &Value, size: i64) -> (String, bool) {
    let mut o = format!("{} · {}", s(t, "path"), bytes(n(t, "size")));
    if !s(t, "model").is_empty() {
        o.push_str(&format!(" · {}", s(t, "model")));
    }
    let in_use = !arr(t, "mounted").is_empty();
    let small = n(t, "size") < size;
    if in_use {
        o.push_str(" · in use");
    } else if small {
        o.push_str(" · too small");
    }
    (o, !in_use && !small)
}

fn machine_target(w: &Wiz) -> (KSec, Vec<Role>) {
    let candidates = recovery_servers(&w.servers, &w.item);
    let mut k = sec("wz-main", 7, "Choose the Disks to Rebuild");
    let mut r = Rows::default();
    let mut options = vec!["Choose the recovery Server".to_string()];
    options.extend(candidates.iter().map(|e| format!("{}{}", s(e, "name"), if tags(e).iter().any(|x| x == "recovery") { " (recovery media)" } else { "" })));
    let at = candidates.iter().position(|e| s(e, "id") == w.machine.environment).map_or(0, |i| i + 1);
    r.left(
        choice(
            "Recovery Server",
            options,
            at,
            "The machine booted from recovery media, enrolled with a recovery command. Not the machine's own running agent.",
        ),
        Role::RecoveryServer,
    );
    if candidates.is_empty() {
        r.full(
            words("No other Server is connected. Create a recovery command under Recovery media, run it in a live system on the machine, and it appears here."),
            Role::None,
        );
    }
    if !w.disks_error.is_empty() {
        k.note = w.disks_error.as_str().into();
        k.note_tone = 3;
    }
    let manifest = w.manifest.as_ref().filter(|m| s(m, "kind") == "machine").map(|m| &m["manifest"]);
    if let (Some(m), false) = (manifest, w.machine.environment.is_empty()) {
        r.full(kind(row(vec![t(format!("Disks of {}", s(m, "hostname")))]), 4), Role::None);
        let disks = w.disks.clone().unwrap_or_default();
        for d in arr(m, "disks") {
            let path = s(&d, "path");
            let mut options = vec!["Do not restore this disk".to_string()];
            options.extend(disks.iter().map(|t| disk_option(t, n(&d, "size")).0));
            let chosen = w.machine.disks.get(path);
            let at = chosen.and_then(|c| disks.iter().position(|t| s(t, "path") == c)).map_or(0, |i| i + 1);
            let about = [s(&d, "model").to_string(), s(&d, "table").to_uppercase()].into_iter().filter(|x| !x.is_empty()).collect::<Vec<_>>().join(" · ");
            let parts = arr(&d, "partitions")
                .iter()
                .map(|p| {
                    if !s(p, "mountpoint").is_empty() {
                        s(p, "mountpoint").to_string()
                    } else if !s(p, "fstype").is_empty() {
                        s(p, "fstype").to_string()
                    } else {
                        format!("partition {}", n(p, "number"))
                    }
                })
                .collect::<Vec<_>>()
                .join(", ");
            let label = if about.is_empty() { format!("Restore {path} onto") } else { format!("Restore {path} ({about}) onto") };
            let was = format!("Was {}: {}", bytes(n(&d, "size")), if parts.is_empty() { "No partitions".into() } else { parts });
            r.full(choice(&label, options, at, &was), Role::Disk(path.to_string()));
        }
    }
    r.full(
        tick(
            "Enrol the restored machine as a new Server (when the original still runs, two machines must not share one identity)",
            "",
            w.machine.new_identity,
            false,
        ),
        Role::NewIdentity,
    );
    k.buttons = super::model(target_buttons(w));
    r.finish(k)
}

fn review_panel(w: &Wiz, now: i64) -> (KSec, Vec<Role>) {
    let plan = w.plan.clone().unwrap_or(Value::Null);
    let server = s(&plan, "server");
    let meta = format!("Planned on {server} without changing anything · expires {}", crate::infra::ago(s(&plan, "expiresAt"), now));
    let buttons = super::model(vec![
        button("wz-back", "Back", false, BACK, w.busy),
        KAct { trail: NEXT.into(), ..button("wz-continue", "Continue to Confirm", true, "", w.conflicts() > 0) },
    ]);
    let footer = if w.conflicts() > 0 { "Change the target and review again; a plan with conflicts cannot run." } else { "" };
    if plan["machine"].is_object() {
        let m = &plan["machine"];
        let mut k = sec("wz-main", 7, "Review the Plan");
        k.meta = meta.into();
        k.note = format!(
            "Rebuilds {} ({}, {} boot) on the disks of {server}.",
            s(m, "hostname"),
            if s(m, "mode") == "block" { "disk images" } else { "file systems" },
            s(m, "boot").to_uppercase()
        )
        .into();
        let mut r = Rows::default();
        for c in strs(&m["conflicts"]) {
            r.full(pieces(vec![status(3, c)]), Role::None);
        }
        for c in strs(&m["warnings"]) {
            r.full(pieces(vec![status(2, c)]), Role::None);
        }
        r.full(pieces(vec![status(3, "Everything on these disks is erased")]), Role::None);
        let mapping = arr(m, "mapping");
        for d in arr(m, "erase") {
            let mut about = bytes(n(&d, "size"));
            for x in ["model", "serial"] {
                if !s(&d, x).is_empty() {
                    about.push_str(&format!(" · {}", s(&d, x)));
                }
            }
            r.full(pieces(vec![t(s(&d, "path")).mono().bold(), t(about)]), Role::None);
            let parts = strs(&d["partitions"]);
            let mut now_holds = if parts.is_empty() { "No partitions now".to_string() } else { format!("Holds {} now", parts.join(", ")) };
            if let Some(from) = mapping.iter().find(|x| s(x, "target") == s(&d, "path")) {
                now_holds.push_str(&format!(" · becomes {}", s(from, "original")));
            }
            r.full(words(now_holds), Role::None);
        }
        for (i, step) in strs(&m["steps"]).iter().enumerate() {
            r.full(kind(row(vec![t(format!("{}.", i + 1)).sub(""), t(step.as_str())]), 7), Role::None);
        }
        if !footer.is_empty() {
            r.full(words(footer), Role::None);
        }
        k.buttons = buttons;
        return r.finish(k);
    }
    let c = &plan["container"];
    let image_words = |a: &str| match a {
        "present" => "Already on the Server",
        "load" => "Loaded from the image saved with the backup",
        "pull" => "Pulled",
        _ => "",
    };
    let heading = |tone: i32, text: String| {
        let mut r = row(vec![status(tone, text)]);
        r.kind = 1;
        r
    };
    let mut rows = vec![];
    for x in strs(&c["conflicts"]) {
        rows.push(heading(3, x));
    }
    for x in strs(&c["warnings"]) {
        rows.push(heading(2, x));
    }
    let image = &c["image"];
    let mut how = t(image_words(s(image, "action")));
    if !s(image, "pull").is_empty() {
        how = how.sub(s(image, "pull")).submono();
    }
    rows.push(row(vec![t("Image").bold(), t(s(image, "ref")).mono(), how, t("—")]));
    for v in arr(c, "volumes") {
        rows.push(row(vec![
            t("Volume").bold().sub(s(&v, "destination")).submono(),
            t(s(&v, "original")).mono(),
            t(format!("New volume {}", s(&v, "name"))),
            t(bytes(n(&v, "bytes"))).sub(format!("{} files", grouped(n(&v, "files")))),
        ]));
    }
    for b in arr(c, "binds") {
        let restore = s(&b, "action") == "restore";
        rows.push(row(vec![
            t("Bind mount").bold().sub(s(&b, "destination")).submono(),
            t(s(&b, "source")).mono(),
            t(if restore { format!("Into {}", s(&b, "target")) } else { "Mounted as it is (not data)".into() }),
            t(if restore { bytes(n(&b, "bytes")) } else { "—".into() }),
        ]));
    }
    for x in arr(c, "networks") {
        rows.push(row(vec![t("Network").bold(), t(s(&x, "name")).mono(), t(if s(&x, "action") == "join" { "Joined" } else { "Created (bridge)" }), t("—")]));
    }
    let ports = strs(&c["ports"]);
    if !ports.is_empty() {
        rows.push(row(vec![t("Ports").bold(), t(ports.join(", ")).mono(), t("Published"), t("—")]));
    }
    let on = format!("On {server}");
    let mut k = crate::kube::table(sec("wz-main", 0, "Review the Plan"), &["Part", "From the backup", on.as_str(), "Size"], &[1.1, 1.7, 1.8, 0.9], rows);
    k.meta = meta.into();
    let lede = if s(c, "mode") == "replace" {
        format!("Stops {} on {server}, renames it {} and keeps it, then creates {} from the backup.", s(c, "name"), s(c, "replaces"), s(c, "name"))
    } else {
        format!("Creates {} on {server} with new volumes; nothing that exists is changed.", s(c, "name"))
    };
    k.note = format!("{lede} It restores {} files, {}.", grouped(n(c, "files")), bytes(n(c, "bytes"))).into();
    k.footer = footer.into();
    k.buttons = buttons;
    (k, vec![])
}

fn confirm_panel(w: &Wiz) -> (KSec, Vec<Role>) {
    let plan = w.plan.clone().unwrap_or(Value::Null);
    let (server, when, snap) = (s(&plan, "server"), long(s(&plan, "time")), short(s(&plan, "snapshot")));
    let machine = s(&plan, "kind") == "machine";
    let c = &plan["container"];
    let mut k = sec("wz-main", 7, "Confirm the Restore");
    if machine {
        let erase: Vec<String> = arr(&plan["machine"], "erase").iter().map(|d| s(d, "path").to_string()).collect();
        k.note = format!(
            "This erases {} on {server} and rebuilds {} from the point of {when} ({snap}). It cannot be undone.",
            erase.join(", "),
            s(&plan["machine"], "hostname")
        )
        .into();
        k.note_tone = 3;
    } else if s(c, "mode") == "replace" {
        k.note = format!(
            "This stops {} on {server} and puts the backup of {when} ({snap}) in its place. The original is kept as {}.",
            s(c, "name"),
            s(c, "replaces")
        )
        .into();
        k.note_tone = 3;
    }
    let mut r = Rows::default();
    if !machine && s(c, "mode") != "replace" {
        // The web's sentence: the container bold, the snapshot monospaced.
        let said =
            vec![t("Creates "), t(s(c, "name")), t(format!(" on {server} from the point of {when} (")), t(snap), t("). Nothing that exists is changed.")];
        r.full(kind(row(said), 30), Role::None);
    }
    r.full(
        kind(
            row(vec![t(format!(
                "The Server plans again first and stops without writing anything if its {} or the snapshot changed since this review.",
                if machine { "disks" } else { "containers or volumes" }
            ))]),
            30,
        ),
        Role::None,
    );
    let confirm = s(&plan, "confirm");
    if !confirm.is_empty() {
        r.left(text_box(&format!("Type {confirm} to confirm"), &w.confirm, "", ""), Role::Confirm);
    }
    let label = if machine {
        "Erase Disks and Restore"
    } else if s(c, "mode") == "replace" {
        "Replace and Restore"
    } else {
        "Restore Container"
    };
    let mut run = button("wz-run", label, !w.destructive(), RESTORE, !w.can_run());
    run.danger = w.destructive();
    k.buttons = super::model(vec![button("wz-back", "Back", false, BACK, w.busy), run]);
    r.finish(k)
}

fn run_panel(w: &Wiz) -> (KSec, Vec<Role>) {
    let (tone, said) = run_words(&w.run_state, w.outcome.as_ref());
    let mut k = sec("wz-main", 7, "Restore");
    k.actions = super::model(vec![crate::kube::act("wz-open-job", "Open the Execution", false)]);
    // The state in the heading, as the web's.
    k.meta = said.into();
    k.note_tone = tone;
    let mut r = Rows::default();
    // The output inside the panel, newest 200 lines.
    let lines: Vec<&str> = w.run_output.split('\n').collect();
    let tail = lines[lines.len().saturating_sub(200)..].join("\n");
    r.full(kind(row(vec![t(if tail.trim().is_empty() { "Waiting for output…".to_string() } else { tail })]), 29), Role::None);
    let changed = w.outcome.as_ref().is_some_and(|o| s(o, "status") == "changed");
    if changed {
        r.full(words("Nothing was written. Plan the restore again and review it."), Role::None);
    }
    let created = w.outcome.as_ref().map(|o| strs(&o["result"]["created"])).unwrap_or_default();
    if tone != 1 && !created.is_empty() {
        r.full(words("Created before it stopped; remove them, or keep them to inspect:"), Role::None);
        for c in created {
            r.full(pieces(vec![t(c).mono()]), Role::None);
        }
    }
    if tone == 1 {
        r.full(words("Check the application, such as its health check or a query, before relying on it."), Role::None);
    }
    let mut b = vec![];
    if changed {
        b.push(button("wz-review-again", "Review Again", false, "", false));
    }
    b.push(button("wz-close", "Back to Recovery", false, "", false));
    k.buttons = super::model(b);
    r.finish(k)
}

fn fact(label: &str, value: impl Into<String>) -> KRow {
    let v: String = value.into();
    row(vec![t(label).sub(if v.is_empty() { "—".to_string() } else { v })])
}
fn facts(id: &str, title: &str, rows: Vec<KRow>) -> KSec {
    let mut k = sec(id, 1, title);
    k.rows = super::model(rows);
    k.widths = super::model(vec![300.0]);
    k
}

/// The right column: where it goes (once planned), the recovery point and
/// what it holds.
fn side(w: &Wiz) -> Vec<KSec> {
    let mut out = vec![];
    if let (Some(p), true) = (&w.plan, w.step >= 2) {
        let c = &p["container"];
        let rows = if c.is_object() {
            let how = if s(c, "mode") == "replace" {
                format!("In place; the original is kept as {}", s(c, "replaces"))
            } else {
                "Alongside; nothing existing changes".into()
            };
            let mut name = fact("Container", s(c, "name"));
            name.cells = super::model(vec![t("Container").sub(s(c, "name")).mono()]);
            vec![fact("Server", s(p, "server")), name, fact("How", how)]
        } else {
            let m = &p["machine"];
            vec![
                fact("Server", s(p, "server")),
                fact("Erases", arr(m, "erase").iter().map(|d| s(d, "path").to_string()).collect::<Vec<_>>().join(", ")),
                fact("Rebuilds", s(m, "hostname")),
            ]
        };
        out.push(facts("wz-where", "Where It Goes", rows));
    }
    match w.selected() {
        Some(p) => {
            let mut snap = fact("Snapshot", short(s(p, "snapshot")));
            snap.cells = super::model(vec![t("Snapshot").sub(short(s(p, "snapshot"))).mono()]);
            let mut test = fact("Restore test", test_words(s(p, "testStatus")));
            test.cells = super::model(vec![t("Restore test").sub(test_words(s(p, "testStatus"))).tone(test_tone(s(p, "testStatus")))]);
            out.push(facts(
                "wz-point",
                "This Recovery Point",
                vec![
                    fact("Taken", long(s(p, "time"))),
                    fact("Repository", s(p, "repository")),
                    fact("Policy", s(p, "policy")),
                    snap,
                    fact("Size", bytes(n(p, "bytes"))),
                    test,
                ],
            ));
        }
        None => {
            let mut k = facts("wz-point", "This Recovery Point", vec![]);
            k.note = "Loading…".into();
            out.push(k);
        }
    }
    out.push(holds(w));
    out
}

fn label_line(label: &str, value: &str, gap: bool) -> [KLine; 2] {
    [KLine { kind: 3, text: label.into(), gap, ..Default::default() }, KLine { kind: 0, text: dash(value).into(), ..Default::default() }]
}

/// What It Holds: the manifest's facts, then a container's mounts or a
/// machine's unsupported parts.
fn holds(w: &Wiz) -> KSec {
    let mut k = sec("wz-holds", 2, "What It Holds");
    if !w.manifest_error.is_empty() {
        k.note = format!("Could not read its manifest: {}", w.manifest_error).into();
        return k;
    }
    let Some(m) = &w.manifest else {
        k.note = "Reading the manifest through an agent…".into();
        return k;
    };
    let h = &m["manifest"];
    let mut lines: Vec<KLine> = vec![];
    let mut add = |label: &str, value: String| {
        let gap = !lines.is_empty();
        lines.extend(label_line(label, &value, gap));
    };
    if s(m, "kind") == "machine" {
        add("Host name", s(h, "hostname").into());
        add("System", s(h, "os").into());
        add("Kernel", s(h, "kernel").into());
        add("Boot", format!("{}, {}", s(h, "boot").to_uppercase(), s(h, "loader")));
        add("Image", if s(h, "mode") == "block" { "Whole disks" } else { "File systems" }.into());
        add("Disks", arr(h, "disks").iter().map(|d| format!("{} {}", s(d, "path"), bytes(n(d, "size")))).collect::<Vec<_>>().join(", "));
        for (i, u) in strs(&h["unsupported"]).into_iter().enumerate() {
            lines.push(KLine { kind: 2, tone: 2, text: u.into(), gap: i == 0, ..Default::default() });
        }
    } else {
        let consistency = match s(h, "consistency") {
            "none" => "Copied while running",
            "exec" => "Commands inside it",
            "pause" => "Paused for the copy",
            "stop" => "Stopped for the copy",
            other => other,
        };
        let compose = &h["compose"];
        add("Image", s(h, "image").into());
        add("Consistency", consistency.into());
        add("Compose", if compose.is_object() { format!("{} / {}", s(compose, "project"), s(compose, "service")) } else { String::new() });
        add("Networks", strs(&h["networks"]).join(", "));
        for (i, mt) in arr(h, "mounts").iter().enumerate() {
            let what = if mt["data"].as_bool() == Some(true) {
                if s(mt, "type") == "volume" {
                    format!("volume {}", s(mt, "name"))
                } else {
                    s(mt, "source").to_string()
                }
            } else {
                let reason = if s(mt, "reason").is_empty() { "not data" } else { s(mt, "reason") };
                reason.strip_prefix("Not data: ").map_or(reason.to_string(), |r| format!("kept as is: {r}"))
            };
            lines.push(KLine { kind: 6, text: s(mt, "destination").into(), sub: what.into(), gap: i == 0, ..Default::default() });
        }
    }
    k.rows = super::model(vec![row(vec![KCell { lines: super::model(lines), ..Default::default() }])]);
    k
}

/// Every band of the wizard: the head, then the step's panels on the left
/// beside the facts on the right.
fn bands(w: &Wiz, now: i64) -> Vec<KBand> {
    let mut out: Vec<KBand> = head(w).into_iter().map(one).collect();
    if !w.error.is_empty() {
        out.push(one(crate::kube::notice(&w.error, 3)));
    }
    // The step's buttons sit under its panel, at the right, as the web's.
    let mut panel = main_panel(w, now).0;
    let mut foot = sec("wz-foot", 22, "");
    foot.buttons = std::mem::take(&mut panel.buttons);
    let main = [panel, foot];
    let side = side(w);
    for i in 0..main.len().max(side.len()) {
        let a = main.get(i).cloned().unwrap_or_else(|| sec(&format!("wz-blank-{i}"), 19, ""));
        let b = side.get(i).cloned().unwrap_or_default();
        out.push(two(a, b, MAIN));
    }
    out
}

fn paint(st: &AppState, w: &Wiz) {
    crate::panels::show(st, OWNER, super::backups::META, vec![], bands(w, super::now()));
}

/// Draws the wizard in place of the Recovery list when it is open. The
/// Recovery tab's draw calls it first, so a reload keeps the wizard.
pub fn draw(st: &AppState) -> bool {
    match get() {
        Some(w) => {
            paint(st, &w);
            true
        }
        None => false,
    }
}

/// Whether the wizard is open.
pub fn is_open() -> bool {
    WIZ.with(|w| w.borrow().is_some())
}

/// Forgets the wizard (leaving the Recovery tab closes it, as the web's).
pub fn close() {
    GEN.fetch_add(1, Ordering::SeqCst);
    WIZ.with(|w| *w.borrow_mut() = None);
}

/// Draws the wizard again, if its page (or the Recovery list it opens
/// over) is still showing.
fn redraw(app: &App) {
    let Some(w) = get() else { return };
    let Some(ui) = app.ui.upgrade() else { return };
    let st = ui.global::<AppState>();
    let owner = st.get_kube_owner();
    if st.get_kube_on() && (owner == OWNER || owner == "backup-recovery") {
        paint(&st, &w);
    }
}

// ---- Requests ----

/// Sends a request and hands its answer back on the UI thread, unless the
/// wizard closed meanwhile.
fn call(
    app: &App,
    method: &'static str,
    path: String,
    query: Vec<(String, String)>,
    body: Option<Value>,
    done: impl FnOnce(&App, Result<Value, String>) + Send + 'static,
) {
    let Some(client) = app.client() else { return };
    let gen = GEN.load(Ordering::SeqCst);
    app.rt.spawn(async move {
        let q: Vec<(&str, &str)> = query.iter().map(|(a, b)| (a.as_str(), b.as_str())).collect();
        let r = client.call(method, &path, &q, body).await.map_err(|e| crate::pages::explain(&e));
        crate::on_ui(move |app, _| {
            if GEN.load(Ordering::SeqCst) == gen && is_open() {
                done(app, r);
            }
        });
    });
}

fn item_query(item: &Value) -> Vec<(String, String)> {
    ["kind", "name", "host"].iter().map(|k| (k.to_string(), s(item, k).to_string())).collect()
}

/// Opens the wizard for a recovery item (a container or a machine).
pub fn open(app: &Rc<App>, item: Value) {
    if !item.is_object() {
        return;
    }
    GEN.fetch_add(1, Ordering::SeqCst);
    let w = Wiz { point: s(&item, "latestId").to_string(), at: local_input(super::now()), item: item.clone(), ..Default::default() };
    WIZ.with(|x| *x.borrow_mut() = Some(w));
    redraw(app);
    call(app, "GET", "/api/environments".into(), vec![], None, |app, r| {
        with(|w| {
            w.servers = r.map(|v| agent_servers(&v)).unwrap_or_default();
            if w.container.is_none() {
                w.container = Some(container_target(&w.item, &w.servers));
            }
            if w.machine.environment.is_empty() {
                w.machine.environment = recovery_servers(&w.servers, &w.item)
                    .iter()
                    .find(|e| tags(e).iter().any(|x| x == "recovery"))
                    .map(|e| s(e, "id").to_string())
                    .unwrap_or_default();
            }
        });
        load_disks(app);
        redraw(app);
    });
    call(app, "GET", "/api/backup-recovery/timeline".into(), item_query(&item), None, |app, r| {
        with(|w| match r {
            Ok(v) => w.points = Some(arr(&v, "points")),
            Err(e) => w.error = e,
        });
        redraw(app);
    });
    load_manifest(app);
}

/// Reads the chosen point's manifest.
fn load_manifest(app: &App) {
    let Some(w) = get() else { return };
    let point = w.point.clone();
    with(|w| {
        w.manifest = None;
        w.manifest_error.clear();
    });
    if point.is_empty() {
        return;
    }
    let path = wemanageit::path("/api/backup-snapshots/{id}/manifest", &[("id", &point)]);
    call(app, "GET", path, vec![], None, move |app, r| {
        let mut reload = false;
        with(|w| {
            if w.point != point {
                return;
            }
            match r {
                Ok(mut v) => {
                    super::catalog::scrub(&mut v);
                    reload = w.machine() && s(&v, "kind") == "machine";
                    w.manifest = Some(v);
                }
                Err(e) => w.manifest_error = e,
            }
        });
        if reload {
            load_disks(app);
        }
        redraw(app);
    });
}

/// Reads the recovery Server's disks and proposes a mapping onto them.
fn load_disks(app: &App) {
    let Some(w) = get() else { return };
    let env = w.machine.environment.clone();
    if !w.machine() || env.is_empty() {
        return;
    }
    with(|w| w.disks_loading = true);
    call(app, "GET", "/api/backup-recovery/disks".into(), vec![("environmentId".into(), env.clone())], None, move |app, r| {
        with(|w| {
            if w.machine.environment != env {
                return;
            }
            w.disks_loading = false;
            match r {
                Ok(v) => {
                    let list = v.as_array().cloned().unwrap_or_default();
                    if let Some(m) = w.manifest.as_ref().filter(|m| s(m, "kind") == "machine") {
                        w.machine.disks = propose(&m["manifest"], &list);
                    }
                    w.disks = Some(list);
                    w.disks_error.clear();
                }
                Err(e) => {
                    w.disks = None;
                    w.disks_error = e;
                }
            }
        });
        redraw(app);
    });
}

/// Pick That Point: the newest point at or before the typed time.
fn pick_time(app: &App) {
    let Some(w) = get() else { return };
    let off = wmi_desktop_platform::utc_offset_minutes() as i64 * 60;
    let Some(at) = utc_of(&w.at, off) else {
        with(|w| w.error = "Type the time as YYYY-MM-DD HH:MM.".into());
        return redraw(app);
    };
    let mut q = item_query(&w.item);
    q.push(("at".into(), at));
    call(app, "GET", "/api/backup-recovery/timeline".into(), q, None, |app, r| {
        let mut changed = false;
        with(|w| match r {
            Ok(v) => match v["selected"].as_str() {
                Some(id) if !id.is_empty() => {
                    changed = w.point != id;
                    w.point = id.to_string();
                    w.error.clear();
                    w.at_note = w.selected().map(|p| format!("The newest point at or before then: {}.", long(s(p, "time")))).unwrap_or_default();
                }
                _ => w.at_note = "There is no recovery point at or before that time.".into(),
            },
            Err(e) => w.error = e,
        });
        if changed {
            load_manifest(app);
        }
        redraw(app);
    });
}

/// Review Restore: the Server's agent plans without changing anything.
fn review(app: &App) {
    let Some(w) = get() else { return };
    if !w.target_ready() || w.busy {
        return;
    }
    let (path, body) = plan_body(&w);
    with(|w| {
        w.busy = true;
        w.error.clear();
    });
    redraw(app);
    call(app, "POST", path, vec![], Some(body), |app, r| {
        with(|w| {
            w.busy = false;
            match r {
                Ok(mut v) => {
                    super::catalog::scrub(&mut v);
                    w.plan = Some(v);
                    w.confirm.clear();
                    w.step = 2;
                }
                Err(e) => w.error = e,
            }
        });
        redraw(app);
    });
}

/// Runs the confirmed plan and follows its execution.
fn run(app: &App) {
    let Some(w) = get() else { return };
    let Some(plan) = w.plan.clone() else { return };
    if !w.can_run() {
        return;
    }
    with(|w| w.busy = true);
    redraw(app);
    let path = format!("{}/run", wemanageit::path("/api/backup-recovery/plans/{id}", &[("id", s(&plan, "id"))]));
    let body = json!({"digest": s(&plan, "digest"), "confirm": w.confirm});
    call(app, "POST", path, vec![], Some(body), |app, r| {
        let mut job = String::new();
        with(|w| {
            w.busy = false;
            match r {
                Ok(v) => {
                    job = s(&v, "id").to_string();
                    w.job = job.clone();
                    w.run_state = "pending".into();
                    w.run_output.clear();
                    w.outcome = None;
                    w.step = 4;
                    w.error.clear();
                }
                Err(e) => w.error = e,
            }
        });
        if !job.is_empty() {
            follow(app, job);
        }
        redraw(app);
    });
}

/// Follows the execution while it runs, then reads the plan's outcome.
fn follow(app: &App, job: String) {
    let Some(client) = app.client() else { return };
    let plan = get().and_then(|w| w.plan).map(|p| s(&p, "id").to_string()).unwrap_or_default();
    let gen = GEN.load(Ordering::SeqCst);
    app.rt.background(async move {
        loop {
            if GEN.load(Ordering::SeqCst) != gen {
                return;
            }
            let path = wemanageit::path("/api/jobs/{id}", &[("id", &job)]);
            let (state, output) = match client.call("GET", &path, &[], None).await {
                Ok(j) => (s(&j, "state").to_string(), s(&j, "output").to_string()),
                Err(_) => {
                    tokio::time::sleep(std::time::Duration::from_secs(3)).await;
                    continue;
                }
            };
            let done = state != "pending" && state != "running";
            let outcome = if done && !plan.is_empty() {
                client.call("GET", &wemanageit::path("/api/backup-recovery/plans/{id}", &[("id", &plan)]), &[], None).await.ok()
            } else {
                None
            };
            let shown = job.clone();
            crate::on_ui(move |app, _| {
                if GEN.load(Ordering::SeqCst) != gen {
                    return;
                }
                with(|w| {
                    if w.job == shown {
                        w.run_state = state;
                        w.run_output = output;
                        if outcome.is_some() {
                            w.outcome = outcome;
                        }
                    }
                });
                redraw(app);
            });
            if done {
                return;
            }
            tokio::time::sleep(std::time::Duration::from_millis(1500)).await;
        }
    });
}

fn leave(app: &App) {
    close();
    app.render();
}

// ---- Clicks, choices and typing (owner "backup-wizard") ----

fn role_at(w: &Wiz, ri: i32) -> Role {
    usize::try_from(ri).ok().and_then(|i| main_panel(w, super::now()).1.get(i).cloned()).unwrap_or(Role::None)
}

pub fn act(app: &Rc<App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some(w) = get() else { return };
    match (sid, id) {
        ("wz-crumbs", "link") | (_, "wz-close") => return leave(app),
        (_, "wz-back") => with(|w| w.step = w.step.saturating_sub(1).min(2)),
        (_, "wz-next") => {
            if w.selected().is_some() {
                with(|w| w.step = 1);
            }
        }
        (_, "wz-review") => return review(app),
        (_, "wz-continue") => {
            if w.conflicts() == 0 && w.plan.is_some() {
                with(|w| w.step = 3);
            }
        }
        (_, "wz-run") => return run(app),
        (_, "wz-disks") => return load_disks(app),
        (_, "wz-open-job") => {
            if !w.job.is_empty() {
                app.show_job(&super::backups::job(&w.job, &format!("Restore {}", s(&w.item, "name"))));
            }
            return;
        }
        (_, "wz-review-again") => with(|w| {
            w.plan = None;
            w.job.clear();
            w.outcome = None;
            w.step = 1;
        }),
        ("wz-main", "row-button") => {
            if role_at(&w, row) == Role::Pit {
                return pick_time(app);
            }
            return;
        }
        ("wz-main", "toggle") => match role_at(&w, row) {
            Role::Point(i) => {
                let id = w.points.as_ref().and_then(|p| p.get(i)).map(|p| s(p, "id").to_string()).unwrap_or_default();
                if id.is_empty() || id == w.point {
                    return redraw(app);
                }
                with(|w| {
                    w.point = id;
                    w.at_note.clear();
                });
                load_manifest(app);
            }
            Role::Alongside => with(|w| {
                let name = format!("{}-restored", s(&w.item, "name"));
                let c = w.container.get_or_insert_with(|| container_target(&w.item, &w.servers));
                c.replace = false;
                c.name = name;
                c.drop_ports = true;
            }),
            Role::Replace => with(|w| {
                let Some(original) = w.servers.iter().find(|e| s(e, "name") == s(&w.item, "host")).map(|e| s(e, "id").to_string()) else { return };
                let name = s(&w.item, "name").to_string();
                let c = w.container.get_or_insert_with(|| container_target(&w.item, &w.servers));
                c.replace = true;
                c.name = name;
                c.environment = original;
                c.drop_ports = false;
            }),
            Role::DropPorts => with(|w| {
                let c = w.container.get_or_insert_with(|| container_target(&w.item, &w.servers));
                c.drop_ports = !c.drop_ports;
            }),
            Role::StartIt => with(|w| {
                let c = w.container.get_or_insert_with(|| container_target(&w.item, &w.servers));
                c.start = !c.start;
            }),
            Role::NewIdentity => with(|w| w.machine.new_identity = !w.machine.new_identity),
            _ => return,
        },
        _ => return,
    }
    redraw(app);
}

pub fn pick(app: &App, sid: &str, id: &str, i: i32) {
    let Some(w) = get() else { return };
    let Some(ri) = id.strip_prefix("row-").and_then(|x| x.parse::<i32>().ok()) else { return };
    if sid != "wz-main" {
        return;
    }
    let i = i.max(0) as usize;
    match role_at(&w, ri) {
        Role::Server => with(|w| {
            let env = i.checked_sub(1).and_then(|i| w.servers.get(i)).map(|e| s(e, "id").to_string()).unwrap_or_default();
            w.container.get_or_insert_with(|| container_target(&w.item, &w.servers)).environment = env;
        }),
        Role::RecoveryServer => {
            let env = i.checked_sub(1).and_then(|i| recovery_servers(&w.servers, &w.item).get(i).map(|e| s(e, "id").to_string())).unwrap_or_default();
            with(|w| {
                w.machine.environment = env;
                w.machine.disks.clear();
                w.disks = None;
                w.disks_error.clear();
            });
            load_disks(app);
        }
        Role::Disk(path) => {
            let size =
                w.manifest.as_ref().map(|m| arr(&m["manifest"], "disks")).unwrap_or_default().iter().find(|d| s(d, "path") == path).map_or(0, |d| n(d, "size"));
            let target = i.checked_sub(1).and_then(|i| w.disks.as_ref().and_then(|d| d.get(i)).cloned());
            with(|w| match target {
                None => {
                    w.machine.disks.remove(&path);
                }
                // A disk in use or too small cannot be chosen, as the
                // web's disabled options; the choice goes back.
                Some(t) if disk_option(&t, size).1 => {
                    w.machine.disks.insert(path, s(&t, "path").to_string());
                }
                Some(_) => {}
            });
        }
        _ => return,
    }
    redraw(app);
}

pub fn edit(app: &App, sid: &str, row: i32, text: &str) {
    let Some(w) = get() else { return };
    if sid != "wz-main" {
        return;
    }
    let text = text.to_string();
    // Only a change that turns a button on or off draws again, so the box
    // being typed in is left alone otherwise.
    let before = (w.target_ready(), w.can_run());
    match role_at(&w, row) {
        Role::Pit => with(|w| {
            w.at = text;
            w.at_note.clear();
        }),
        Role::Name => with(|w| w.container.get_or_insert_with(|| container_target(&w.item, &w.servers)).name = text),
        Role::BindRoot => with(|w| w.container.get_or_insert_with(|| container_target(&w.item, &w.servers)).bind_root = text),
        Role::Confirm => with(|w| w.confirm = text),
        _ => return,
    }
    if get().is_some_and(|w| (w.target_ready(), w.can_run()) != before) {
        redraw(app);
    }
}

// ---- The harness ----

const GIB: f64 = 1_073_741_824.0;

/// The web harness's hex: a short id padded to a full snapshot id.
fn hex(x: &str) -> String {
    format!("{x}4e7a1c90b2d35f68a0c1e2d3b4f5a6978877665544332211").chars().take(64).collect()
}

/// The web harness's timeline of an item.
fn demo_points(name: &str, now: i64) -> Vec<Value> {
    let ago = |x: i64| super::oncall::stamp(now - x);
    let rows: &[(&str, &str, &str, i64, &str)] = match name {
        "postgres" => &[("sp1", "d93e1a07", "br2", 72 * 3600, "failed"), ("sp2", "48c2f9b3", "br2", 96 * 3600, "passed")],
        "nas-01" => &[("sm1", "a7e30c58", "br1", 26 * 3600, ""), ("sm2", "6c1b9d42", "br1", 8 * 86400, "")],
        _ => &[("sn3", "5ad08e3f", "br1", 5 * 3600, "passed"), ("sn3b", "b29c4e71", "br1", 29 * 3600, ""), ("sn3c", "f04a8d26", "br2", 53 * 3600, "passed")],
    };
    let (host, policy, size, capture) = match name {
        "postgres" => ("media-02", "App databases", 1.4, "commands"),
        "nas-01" => ("nas-01", "Docker volumes", 18.6, "filesystem"),
        _ => ("nas-01", "Media library", 2.1, "paused"),
    };
    rows.iter()
        .enumerate()
        .map(|(i, (id, sha, repo, secs, test))| {
            json!({"id": id, "snapshot": hex(sha), "time": ago(*secs), "repository": if *repo == "br1" { "nas-local" } else { "B2 offsite" }, "repositoryId": repo,
                "policy": policy, "host": host, "bytes": (size * GIB) as i64, "files": if name == "nas-01" { 412000 } else { 3410 + i as i64 * 12 },
                "part": if name == "nas-01" { "system" } else { "data" }, "capture": capture, "image": name == "jellyfin", "held": false,
                "testStatus": test, "testedAt": if test.is_empty() { Value::Null } else { json!(ago(secs - 3600)) }})
        })
        .collect()
}

/// The web harness's manifests.
fn demo_manifest(point: &str, now: i64) -> Value {
    let ago = |x: i64| super::oncall::stamp(now - x);
    if point.starts_with("sm") {
        return json!({"kind": "machine", "server": "nas-01", "manifest": {"hostname": "nas-01", "capturedAt": ago(26 * 3600), "mode": "filesystem", "boot": "uefi", "loader": "systemd-boot",
            "kernel": "6.1.0-27-amd64", "os": "Debian GNU/Linux 12 (bookworm)",
            "disks": [{"path": "/dev/nvme0n1", "size": (512.0 * GIB) as i64, "model": "Samsung SSD 980", "serial": "S6XXNX0T000000", "table": "gpt", "partitions": [
                {"path": "/dev/nvme0n1p1", "number": 1, "size": (0.5 * GIB) as i64, "fstype": "vfat", "mountpoint": "/boot/efi"},
                {"path": "/dev/nvme0n1p2", "number": 2, "size": (480.0 * GIB) as i64, "fstype": "ext4", "mountpoint": "/"},
                {"path": "/dev/nvme0n1p3", "number": 3, "size": (31.0 * GIB) as i64, "fstype": "swap", "mountpoint": ""}]}],
            "mounts": [{"device": "/dev/nvme0n1p2", "mountpoint": "/", "fstype": "ext4"}, {"device": "/dev/nvme0n1p1", "mountpoint": "/boot/efi", "fstype": "vfat"}], "lvm": [],
            "unsupported": ["/srv/media is on a ZFS pool: back it up with a files source"]}});
    }
    if point.starts_with("sp") {
        return json!({"kind": "container", "server": "media-02", "manifest": {"name": "postgres", "host": "media-02", "capturedAt": ago(72 * 3600), "image": "postgres:16",
            "imageId": format!("sha256:{}", hex("3e9f")), "repoDigests": [format!("postgres@sha256:{}", hex("77ab"))], "architecture": "amd64", "consistency": "exec", "running": true,
            "mounts": [{"type": "volume", "name": "pg_data", "source": "/var/lib/containers/storage/volumes/pg_data/_data", "destination": "/var/lib/postgresql/data", "readOnly": false, "data": true}],
            "networks": ["apps_default"], "compose": {"project": "apps", "service": "postgres", "configFiles": ["/opt/stacks/apps/compose.yaml"]}}});
    }
    json!({"kind": "container", "server": "nas-01", "manifest": {"name": "jellyfin", "host": "nas-01", "capturedAt": ago(5 * 3600), "image": "jellyfin/jellyfin:10.9",
        "imageId": format!("sha256:{}", hex("5b1e")), "repoDigests": [format!("jellyfin/jellyfin@sha256:{}", hex("c40d"))], "architecture": "amd64", "consistency": "pause", "running": true,
        "mounts": [{"type": "volume", "name": "media_config", "source": "/var/lib/docker/volumes/media_config/_data", "destination": "/config", "readOnly": false, "data": true},
            {"type": "volume", "name": "media_cache", "source": "/var/lib/docker/volumes/media_cache/_data", "destination": "/cache", "readOnly": false, "data": false, "reason": "a cache: rebuilt on start"},
            {"type": "bind", "source": "/srv/media", "destination": "/media", "readOnly": true, "data": false, "reason": "backed up by the media source"}],
        "networks": ["media_default"], "compose": {"project": "media", "service": "jellyfin", "configFiles": ["/opt/stacks/media/compose.yaml"]}, "imageFile": "image.tar"}})
}

/// The harness's Servers: the web's nas-01 and media-02, and for a machine
/// a Server enrolled from recovery media.
fn demo_servers(machine: bool) -> Vec<Value> {
    let env = |id: &str, name: &str, tags: &[&str]| json!({"id": id, "name": name, "kind": "docker", "endpoint": format!("agent://{name}"), "tags": tags});
    let mut l = vec![env("e1", "nas-01", &["home"]), env("e2", "media-02", &["media"])];
    if machine {
        l.push(env("e3", "recovery-2611", &["recovery"]));
    }
    l
}

/// The recovery Server's disks.
fn demo_disks() -> Vec<Value> {
    vec![
        json!({"path": "/dev/sda", "size": 1_000_204_886_016i64, "model": "WD Blue SN580", "serial": "24215X800123", "partitions": [], "mounted": [], "removable": false}),
        json!({"path": "/dev/sdb", "size": (28.7 * GIB) as i64, "model": "SanDisk Ultra", "serial": "", "partitions": ["/dev/sdb1"], "mounted": ["/run/live/medium"], "removable": true}),
    ]
}

/// The plans the harness reviews: a copy of jellyfin beside the original,
/// and nas-01 rebuilt on the recovery Server's disk.
fn demo_plan(machine: bool, now: i64) -> Value {
    let at = |x: i64| super::oncall::stamp(now + x);
    if machine {
        return json!({"id": "rp2", "kind": "machine", "snapshotId": "sm1", "snapshot": hex("a7e30c58"), "time": at(-26 * 3600), "repository": "nas-local", "host": "nas-01",
            "server": "recovery-2611", "environmentId": "e3", "digest": format!("sha256:{}", hex("bb")), "confirm": "nas-01", "status": "planned", "jobId": "", "expiresAt": at(15 * 60),
            "machine": {"hostname": "nas-01", "mode": "filesystem", "boot": "uefi", "erase": [demo_disks()[0].clone()],
                "mapping": [{"original": "/dev/nvme0n1", "size": (512.0 * GIB) as i64, "target": "/dev/sda"}],
                "steps": ["Partition /dev/sda as /dev/nvme0n1 was (GPT, 3 partitions)", "Make the file systems: vfat on /dev/sda1, ext4 on /dev/sda2, swap on /dev/sda3",
                    "Restore / and /boot/efi from a7e30c58", "Write /etc/fstab for the new file systems", "Install systemd-boot and make the machine boot from /dev/sda"],
                "conflicts": [], "warnings": ["/srv/media is on a ZFS pool: back it up with a files source"]}});
    }
    json!({"id": "rp1", "kind": "container", "snapshotId": "sn3", "snapshot": hex("5ad08e3f"), "time": at(-5 * 3600), "repository": "nas-local", "host": "nas-01",
        "server": "nas-01", "environmentId": "e1", "digest": format!("sha256:{}", hex("aa")), "confirm": "", "status": "planned", "jobId": "", "expiresAt": at(15 * 60),
        "container": {"name": "jellyfin-restored", "mode": "alongside", "image": {"ref": "jellyfin/jellyfin:10.9", "action": "present"},
            "volumes": [{"original": "media_config", "name": "jellyfin-restored_config", "destination": "/config", "files": 3410, "bytes": (2.1 * GIB) as i64}],
            "binds": [{"source": "/srv/media", "destination": "/media", "target": "/srv/media", "action": "keep", "files": 0, "bytes": 0}],
            "networks": [{"name": "media_default", "action": "join"}], "ports": [], "conflicts": [],
            "warnings": ["Published ports are left out: 8096:8096/tcp would collide with jellyfin"], "files": 3410, "bytes": (2.1 * GIB) as i64}})
}

/// The wizard over the harness data, for screenshots: "" jellyfin at its
/// recovery point, "target" and "review" its next steps, "machine" nas-01
/// mapping its disk onto a recovery Server, "machine-review" and
/// "machine-confirm" its plan.
fn demo_wiz(which: &str, now: i64) -> Wiz {
    let machine = which.starts_with("machine");
    let recovery = super::bkrecovery::demo();
    let item = recovery.items.iter().find(|i| s(i, "kind") == if machine { "machine" } else { "container" }).cloned().unwrap_or(Value::Null);
    let name = s(&item, "name").to_string();
    let servers = demo_servers(machine);
    let mut w = Wiz {
        point: s(&item, "latestId").to_string(),
        at: local_input(now),
        points: Some(demo_points(&name, now)),
        manifest: Some(demo_manifest(s(&item, "latestId"), now)),
        container: Some(container_target(&item, &servers)),
        servers,
        item,
        ..Default::default()
    };
    if machine {
        w.machine.environment = "e3".into();
        w.disks = Some(demo_disks());
        w.machine.disks = propose(&w.manifest.as_ref().map_or(Value::Null, |m| m["manifest"].clone()), &demo_disks());
    }
    w.step = match which {
        "target" | "machine" => 1,
        "review" | "machine-review" => 2,
        "confirm" | "machine-confirm" => 3,
        "restore" | "machine-restore" => 4,
        _ => 0,
    };
    if w.step >= 2 {
        w.plan = Some(demo_plan(machine, now));
    }
    // A finished restore with its output, for the Restore step.
    if w.step == 4 {
        let name = s(&w.item, "name").to_string();
        w.job = "job-demo-restore".into();
        w.run_state = "succeeded".into();
        w.outcome = Some(json!({"status": "restored", "result": {"created": [format!("{name}-restored")]}}));
        w.run_output = [
            "Planning again before writing anything…".to_string(),
            "Plan unchanged since the review.".into(),
            format!("Restoring volume {name}-restored_config (3,410 files, 2.1 GiB)"),
            "Restored 3,410 files, 2.1 GiB in 1:42.".into(),
            format!("Created container {name}-restored and started it."),
        ]
        .join("\n");
    }
    w
}

/// Draws the wizard over the harness's Recovery tab (`which` as demo_wiz).
pub fn demo(st: &AppState, which: &str) {
    GEN.fetch_add(1, Ordering::SeqCst);
    let w = demo_wiz(which, super::now());
    paint(st, &w);
    WIZ.with(|x| *x.borrow_mut() = Some(w));
}

#[cfg(test)]
mod tests {
    use super::*;
    use slint::Model;

    fn titles(b: &[KBand]) -> Vec<String> {
        b.iter().flat_map(|x| [x.a.title.to_string(), x.b.title.to_string()]).filter(|x| !x.is_empty()).collect()
    }

    #[test]
    fn a_container_restores_beside_the_original_by_default() {
        let w = demo_wiz("target", 1_800_000_000);
        let (path, body) = plan_body(&w);
        assert_eq!(path, "/api/backup-recovery/container/plan");
        assert_eq!(
            body,
            json!({"snapshotId": "sn3", "environmentId": "e1", "mode": "alongside", "name": "jellyfin-restored", "bindRoot": "/srv/restored/jellyfin", "dropPorts": true, "start": true})
        );
        let mut w = w;
        w.container.as_mut().unwrap().replace = true;
        assert_eq!(plan_body(&w).1["name"], "", "replacing sends no name, as the web's");
        w.container.as_mut().unwrap().name.clear();
        w.container.as_mut().unwrap().replace = false;
        assert!(!w.target_ready());
    }

    #[test]
    fn a_machine_maps_its_disks_onto_free_large_enough_ones() {
        let now = 1_800_000_000;
        let m = demo_manifest("sm1", now);
        let map = propose(&m["manifest"], &demo_disks());
        assert_eq!(map.get("/dev/nvme0n1").map(String::as_str), Some("/dev/sda"));
        let w = demo_wiz("machine", now);
        assert!(w.target_ready());
        assert_eq!(plan_body(&w).1, json!({"snapshotId": "sm1", "environmentId": "e3", "disks": {"/dev/nvme0n1": "/dev/sda"}, "newIdentity": false}));
        assert_eq!(disk_option(&demo_disks()[1], 512 * 1_073_741_824).0, "/dev/sdb · 29 GiB · SanDisk Ultra · in use");
        let order: Vec<String> = recovery_servers(&demo_servers(true), &w.item).iter().map(|e| s(e, "name").to_string()).collect();
        assert_eq!(order, vec!["recovery-2611", "media-02"], "recovery media first, never the machine itself");
    }

    #[test]
    fn erasing_needs_the_typed_confirm() {
        let mut w = demo_wiz("machine-confirm", 1_800_000_000);
        assert!(w.destructive());
        assert!(!w.can_run());
        w.confirm = "nas-0".into();
        assert!(!w.can_run());
        w.confirm = "nas-01".into();
        assert!(w.can_run());
        w.point = "sm2".into();
        assert!(!w.can_run(), "a plan for another point does not run");
        let w = demo_wiz("review", 1_800_000_000);
        assert!(!w.destructive());
        assert!(w.can_run(), "a copy beside the original needs no typed confirm");
    }

    #[test]
    fn points_in_time_are_sent_in_utc() {
        assert_eq!(utc_of("2026-11-22 02:05", 3600).as_deref(), Some("2026-11-22T01:05:00Z"));
        assert_eq!(utc_of("2026-11-22T02:05", 0).as_deref(), Some("2026-11-22T02:05:00Z"));
        assert_eq!(utc_of("yesterday", 0), None);
        assert_eq!(local_input(0).len(), 16);
    }

    #[test]
    fn a_restore_says_how_it_went() {
        assert_eq!(run_words("running", None), (4, "Restoring".into()));
        assert_eq!(run_words("succeeded", None).1, "Restored");
        assert_eq!(run_words("failed", Some(&json!({"status": "changed"}))).0, 2);
        assert_eq!(run_words("failed", Some(&json!({"status": "failed", "result": {"created": ["jellyfin-restored"]}}))).1, "Partly restored");
        assert_eq!(run_words("cancelled", None), (3, "Cancelled".into()));
    }

    #[test]
    fn each_step_draws_the_webs_panels() {
        let now = 1_800_000_000;
        let b = bands(&demo_wiz("", now), now);
        let t = titles(&b);
        assert!(t.contains(&"Restore jellyfin".to_string()));
        assert!(t.contains(&"Choose the Recovery Point".to_string()));
        assert!(t.contains(&"This Recovery Point".to_string()) && t.contains(&"What It Holds".to_string()));
        let w = demo_wiz("", now);
        let (k, roles) = points_panel(&w, now);
        assert_eq!(k.rows.row_count(), roles.len());
        assert_eq!(roles.iter().filter(|r| matches!(r, Role::Point(_))).count(), 3);
        assert_eq!(k.meta.as_str(), "3 points, newest first");
        assert!(titles(&bands(&demo_wiz("review", now), now)).contains(&"Where It Goes".to_string()));
        assert!(titles(&bands(&demo_wiz("machine-review", now), now)).contains(&"Review the Plan".to_string()));
        let (k, roles) = machine_target(&demo_wiz("machine", now));
        assert_eq!(k.rows.row_count(), roles.len());
        assert!(roles.contains(&Role::Disk("/dev/nvme0n1".into())));
        let (k, roles) = container_target_panel(&demo_wiz("target", now));
        assert_eq!(k.rows.row_count(), roles.len());
        assert_eq!(k.widths.row_count() % 2, 0);
        assert_eq!(meta(&demo_wiz("", now).item), "On nas-01 · 42 recovery points · Media library");
    }
}
