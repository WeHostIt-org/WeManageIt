//! Each tab's panels, as the web's tab components, and what their buttons,
//! menus and links do.

use serde_json::{json, Value};

use super::{
    act, choice, count_meta, dash, menu_row, model, notice, one, pick, plus, row, row_of, s, sec, set_choice, strings, strs, t, table, two, view, Choice, Cx,
    View,
};
use crate::{App, KBand, KCell, KRow, KSec, Stat};

fn items(n: usize) -> String {
    format!("{n} item{}", if n == 1 { "" } else { "s" })
}

/// The web's Section: "{n} items · read {ago}", or its empty words.
fn section(id: &str, title: &str, n: usize, at: &str, now: i64, empty: &str) -> KSec {
    let mut k = sec(id, 0, title);
    let ago = crate::infra::ago(at, now);
    k.meta = if ago.is_empty() { items(n) } else { format!("{} · read {ago}", items(n)) }.into();
    if n == 0 {
        k.note = empty.into();
    }
    k
}

fn list(v: &Value) -> Vec<Value> {
    v.as_array().cloned().unwrap_or_default()
}

pub fn state_tone(state: &str) -> i32 {
    match state {
        "healthy" => 1,
        "progressing" => 2,
        "failing" => 3,
        "idle" => 4,
        _ => 5,
    }
}

/// The web's workloadStatus.
pub fn workload_status(w: &Value) -> String {
    let n = |k: &str| w[k].as_i64().unwrap_or(0);
    let state = s(w, "state");
    match s(w, "kind").as_str() {
        "CronJob" => {
            if w["suspended"] == true {
                "Suspended".into()
            } else if w["problems"].as_array().is_some_and(|p| !p.is_empty()) {
                "Last run failed".into()
            } else if n("active") > 0 {
                format!("Running · {} active", n("active"))
            } else {
                "Scheduled".into()
            }
        }
        "Job" => {
            if state == "failing" {
                format!("Failed · {} attempt{}", n("failed"), if n("failed") == 1 { "" } else { "s" })
            } else if n("active") > 0 {
                format!("Running · {}/{}", n("succeeded"), n("desired"))
            } else {
                format!("Complete · {}/{}", n("succeeded"), n("desired"))
            }
        }
        _ => {
            if state == "failing" {
                "Rollout failing".into()
            } else if state == "idle" {
                "Scaled to zero".into()
            } else if n("updated") < n("desired") {
                format!("Rolling out · {}/{} updated", n("updated"), n("desired"))
            } else {
                format!("{}/{} ready", n("ready"), n("desired"))
            }
        }
    }
}

pub fn pod_tone(p: &Value) -> i32 {
    let phase = s(p, "phase");
    if !s(p, "reason").is_empty() {
        3
    } else if phase == "Running" && s(p, "ready").starts_with("0/") {
        2
    } else if phase == "Running" {
        1
    } else if phase == "Succeeded" {
        4
    } else {
        2
    }
}

/// The tone the web gives a provider's state words.
fn provider_tone(x: &str) -> i32 {
    let l = x.to_lowercase();
    if x.is_empty() {
        5
    } else if ["active", "running", "succeeded"].contains(&l.as_str()) {
        1
    } else if ["fail", "error", "degraded", "stopped"].iter().any(|w| l.contains(w)) {
        3
    } else {
        2
    }
}

fn provider_name(p: &str) -> &str {
    match p {
        "eks" => "Amazon EKS",
        "aks" => "Azure AKS",
        "gke" => "Google GKE",
        x => x,
    }
}

fn role_label(r: &str) -> &'static str {
    match r {
        "helpdesk" => "Helpdesk",
        "operator" => "Operator",
        "user" => "User",
        "admin" => "Cluster administrator",
        _ => "",
    }
}

fn role_about(r: &str) -> &'static str {
    match r {
        "helpdesk" => "Reads everything in its namespaces, with logs. Changes nothing.",
        "operator" => "Helpdesk, plus commands in containers and day-2 operations: restart and scale.",
        "user" => "Operator, plus deploying and changing applications, configuration, Services, claims and Ingresses.",
        "admin" => "Everything in the cluster: namespaces, quotas, access, settings and Secret values.",
        _ => "",
    }
}

pub fn build(tab: &str, v: &View, c: &Choice, now: i64) -> Vec<KBand> {
    match tab {
        "overview" => cluster(v, now),
        "workloads" => workloads(v, c, now),
        "metrics" => metrics(v, c, now),
        "namespaces" => namespaces(v, c, now),
        "applications" => applications(v, c, now),
        "helm" => helm(v, c, now),
        "gitops" => gitops(v, c, now),
        "networking" => networking(v, c, now),
        "config" => config(v, c, now),
        "storage" => storage(v, c, now),
        "policies" => policies(v, c, now),
        "kubectl" => kubectl(v, c),
        "access" => access(v, c, now),
        "protection" => protection(v, c, now),
        _ => vec![],
    }
}

fn facts(id: &str, title: &str, pairs: Vec<KCell>, per_line: usize, width: f32) -> KSec {
    let mut k = sec(id, 1, title);
    k.rows = model(pairs.chunks(per_line.max(1)).map(|ch| row(ch.to_vec())).collect());
    k.widths = model(vec![width]);
    k
}

fn fact(label: &str, value: impl Into<String>) -> KCell {
    t(label).sub(value)
}

// Cluster

fn cluster(v: &View, now: i64) -> Vec<KBand> {
    let _ = now;
    let o = v.get("");
    let lc = v.get("/lifecycle");
    let admin = v.admin() && !v.agent();
    let managed = lc["managed"] == true;
    let provider = s(lc, "provider");
    let mut pairs = vec![fact("Platform", s(lc, "platform"))];
    let run: Vec<String> = [s(lc, "os"), s(lc, "kubelet")].into_iter().filter(|x| !x.is_empty()).collect();
    pairs.push(fact("Nodes run", run.join(" · ")));
    if managed {
        let st = s(lc, "status");
        pairs.push(fact("At the provider", if st.is_empty() { "Unknown".into() } else { st.clone() }).tone(provider_tone(&st)));
        pairs.push(fact("Control plane", s(lc, "version")));
        let up = strs(&lc["upgrades"]);
        pairs.push(fact("Upgrades offered", if up.is_empty() { "None".into() } else { up.join(", ") }));
    } else {
        pairs.push(fact(
            "Lifecycle",
            if provider.is_empty() {
                "Managed outside WeManageIt".to_string()
            } else {
                format!("Connect it with {} credentials to see node pools and upgrade it", provider_name(&provider))
            },
        ));
    }
    let mut platform = facts("platform", "Platform", pairs, 5, 160.0);
    platform.meta =
        if managed && !provider.is_empty() { format!("{} · {}", provider_name(&provider), s(lc, "location")) } else { "Detected from the nodes".into() }.into();
    let upgrades = strs(&lc["upgrades"]);
    if admin && managed && !upgrades.is_empty() {
        platform.actions = model(vec![act("upgrade", &format!("Upgrade to {}", upgrades.last().cloned().unwrap_or_default()), false)]);
    }
    platform.error = s(lc, "problem").into();
    let mut bands = vec![one(platform)];
    let pools = list(&lc["nodePools"]);
    if !pools.is_empty() {
        let rows = pools
            .iter()
            .map(|p| {
                let st = s(p, "status");
                let a = &p["autoscaling"];
                let cells = vec![
                    t(s(p, "name")).sub(s(p, "machine")),
                    t(if st.is_empty() { "Unknown".into() } else { st.clone() }).tone(provider_tone(&st)),
                    t(s(p, "version")).mono(),
                    t(s(p, "count")).sub(if a.is_object() { format!("autoscaling {}–{}", s(a, "min"), s(a, "max")) } else { String::new() }),
                ];
                if admin {
                    menu_row(cells, &[("Upgrade", false, false)])
                } else {
                    row(cells)
                }
            })
            .collect();
        super::keep_rows("pools", pools);
        bands.push(one(table(sec("pools", 0, ""), &["Node pool", "State", "Version", "Nodes"], &[3.0, 2.0, 2.0, 2.0], rows)));
    }
    let nodes = list(&o["nodes"]);
    let rows = nodes
        .iter()
        .map(|n| {
            let cordoned = n["unschedulable"] == true;
            let roles = strs(&n["roles"]);
            let cells = vec![
                t(s(n, "name"))
                    .sub([s(n, "osImage"), s(n, "architecture"), s(n, "runtime")].into_iter().filter(|x| !x.is_empty()).collect::<Vec<_>>().join(" · ")),
                t(if n["ready"] == true { "Ready" } else { "Not ready" }).tone(if n["ready"] == true { 1 } else { 3 }).sub(if cordoned {
                    "Cordoned: no new pods"
                } else {
                    ""
                }),
                t(if roles.is_empty() { "—".into() } else { roles.join(", ") }),
                t(s(n, "kubeletVersion")).mono(),
                t(format!("{} CPU · {}", s(n, "cpus"), crate::detail::bytes(n["memory"].as_i64().unwrap_or(-1)))),
            ];
            if admin {
                menu_row(cells, &[(if cordoned { "Uncordon" } else { "Cordon" }, false, false), ("Drain", true, false)])
            } else {
                row(cells)
            }
        })
        .collect();
    super::keep_rows("nodes", nodes.clone());
    let mut nk = table(sec("nodes", 0, "Nodes"), &["Node", "Status", "Roles", "Kubelet", "Capacity"], &[335.0, 187.0, 129.0, 224.0, 120.0], rows);
    nk.meta = format!("{} total", nodes.len()).into();
    bands.push(one(nk));
    let w = v.get("/workloads");
    let apps = list(&w["apps"]);
    let mut ak = sec("apps", 2, "Applications");
    if w.is_object() {
        ak.meta = apps.len().to_string().into();
        if apps.is_empty() {
            ak.note = "No workloads carry app.kubernetes.io labels, so none are grouped into applications.".into();
        }
    } else {
        ak.note = "Reading workloads…".into();
    }
    ak.rows = model(
        apps.iter()
            .map(|a| {
                let n = a["workloads"].as_array().map_or(0, Vec::len);
                let st = s(a, "state");
                row(vec![
                    t(s(a, "name")).link().sub(format!("{} · {n} workload{}", s(a, "namespace"), if n == 1 { "" } else { "s" })),
                    t(crate::rows::title_case(&st)).tone(state_tone(&st)),
                ])
            })
            .collect(),
    );
    super::keep_rows("apps", apps);
    let mut nsk = sec("nschips", 3, "Namespaces");
    nsk.meta = "Open one to see its workloads".into();
    nsk.rows = model(v.namespaces().iter().map(|n| row(vec![t(n.clone())])).collect());
    bands.push(two(ak, nsk, 0.67));
    bands
}

// Workloads

fn workload_rows(list: &[Value], all: bool) -> Vec<KRow> {
    list.iter()
        .map(|w| {
            let mut small = s(w, "kind");
            if all {
                small = format!("{small} · {}", s(w, "namespace"));
            }
            if !s(w, "schedule").is_empty() {
                small = format!("{small} · {}", s(w, "schedule"));
            }
            let first = w["problems"].as_array().and_then(|p| p.first()).and_then(Value::as_str).unwrap_or_default().to_string();
            row(vec![
                t(s(w, "name")).link().sub(small),
                t(workload_status(w)).tone(state_tone(&s(w, "state"))).sub(first),
                t(strs(&w["images"]).join(", ")).mono(),
                t(dash(&s(w, "app"))),
                t(if s(w, "manager").is_empty() { "Applied directly".into() } else { s(w, "manager") }),
            ])
        })
        .collect()
}

fn pod_table(id: &str, pods: &[Value]) -> KSec {
    let rows = pods
        .iter()
        .map(|p| {
            let st = if s(p, "reason").is_empty() { s(p, "phase") } else { s(p, "reason") };
            row(vec![
                t(s(p, "name")).link().sub(s(p, "owner")),
                t(st).tone(pod_tone(p)),
                t(s(p, "ready")),
                t(s(p, "restarts")),
                t(if s(p, "node").is_empty() { "Unscheduled".into() } else { s(p, "node") }),
            ])
        })
        .collect();
    super::keep_rows(id, pods.to_vec());
    let mut k = table(sec(id, 0, "Pods"), &["Pod", "State", "Ready", "Restarts", "Node"], &[3.0, 2.0, 1.0, 1.0, 1.5], rows);
    k.meta = pods.len().to_string().into();
    if pods.is_empty() {
        k.note = "No pods.".into();
    }
    k
}

fn workloads(v: &View, c: &Choice, now: i64) -> Vec<KBand> {
    let w = v.get("/workloads");
    let mut bands = vec![];
    let missing = strs(&w["missing"]);
    if !missing.is_empty() {
        bands.push(one(notice(&format!("This connection cannot list {}; they are left out.", missing.join(", ")), 0)));
    }
    let all = list(&w["workloads"]);
    let rows: Vec<Value> = all.iter().filter(|x| c.state.is_empty() || s(x, "state") == c.state).cloned().collect();
    let h = &w["health"];
    let n = |k: &str| h[k].as_i64().unwrap_or(0);
    let empty = if !c.state.is_empty() {
        format!("No {} workloads{}.", c.state, if c.ns.is_empty() { String::new() } else { format!(" in {}", c.ns) })
    } else if c.ns.is_empty() {
        "No workloads in this cluster.".into()
    } else {
        format!("No workloads in {}.", c.ns)
    };
    let mut k = section("workloads", "Workloads", rows.len(), &s(w, "readAt"), now, &empty);
    let states = ["", "failing", "progressing", "healthy", "idle"];
    k.actions = model(vec![pick(
        "state",
        &[
            "Every state".into(),
            format!("Failing ({})", n("failing")),
            format!("Progressing ({})", n("progressing")),
            format!("Healthy ({})", n("healthy")),
            format!("Idle ({})", n("idle")),
        ],
        states.iter().position(|x| *x == c.state).unwrap_or(0),
    )]);
    let k = table(k, &["Workload", "State", "Images", "Application", "Managed by"], &[2.4, 2.2, 2.6, 1.4, 1.6], workload_rows(&rows, c.ns.is_empty()));
    super::keep_rows("workloads", rows);
    bands.push(one(k));
    if !c.ns.is_empty() {
        let pods = &v.get("/namespaces/{ns}")["pods"];
        if pods.is_array() {
            bands.push(one(pod_table("pods", &list(pods))));
        } else {
            let mut k = sec("pods", 5, "Pods");
            k.note = "Reading pods…".into();
            bands.push(one(k));
        }
    }
    bands
}

// Metrics

fn pct(part: f64, whole: f64) -> String {
    if whole > 0.0 && part.is_finite() {
        format!("{}%", (part / whole * 100.0).round())
    } else {
        "Unknown".into()
    }
}

fn round2(x: f64) -> String {
    let r = (x * 100.0).round() / 100.0;
    if r.fract() == 0.0 {
        format!("{}", r as i64)
    } else {
        format!("{r}")
    }
}

fn metrics(v: &View, c: &Choice, now: i64) -> Vec<KBand> {
    let r = v.get("/resources");
    let wide = v.can("read", "");
    let mut bands = vec![];
    if r.is_object() && r["metrics"].as_str().is_none_or(str::is_empty) {
        bands.push(one(notice(
            "The Kubernetes Metrics API does not answer, so current usage is unknown. Install metrics-server in the cluster, or connect Prometheus.",
            0,
        )));
    }
    let nodes = list(&r["nodes"]);
    let sum = |k: &str| nodes.iter().filter_map(|n| n[k].as_f64()).sum::<f64>();
    let any = |k: &str| nodes.iter().any(|n| n[k].is_number());
    if wide && r.is_object() {
        let (cpu, mem) = (sum("cpu"), sum("memory"));
        let (use_c, use_m) = (sum("usageCpu"), sum("usageMemory"));
        let mut k = sec("strip", 6, "");
        k.stats = model(vec![
            Stat {
                label: "CPU used".into(),
                value: if any("usageCpu") { pct(use_c, cpu) } else { "Unknown".into() }.into(),
                detail: format!("{} of {} cores", if any("usageCpu") { round2(use_c) } else { "Unknown".into() }, round2(cpu)).into(),
                tone: 0,
            },
            Stat {
                label: "CPU requested".into(),
                value: pct(sum("requestCpu"), cpu).into(),
                detail: format!("{} cores by running pods", round2(sum("requestCpu"))).into(),
                tone: 0,
            },
            Stat {
                label: "Memory used".into(),
                value: if any("usageMemory") { pct(use_m, mem) } else { "Unknown".into() }.into(),
                detail: format!(
                    "{} of {}",
                    if any("usageMemory") { crate::detail::bytes(use_m as i64) } else { "Unknown".into() },
                    crate::detail::bytes(mem as i64)
                )
                .into(),
                tone: 0,
            },
            Stat {
                label: "Memory requested".into(),
                value: pct(sum("requestMemory"), mem).into(),
                detail: crate::detail::bytes(sum("requestMemory") as i64).into(),
                tone: 0,
            },
        ]);
        bands.push(one(k));
    }
    let (scope, name) = (if c.scope.0.is_empty() { "cluster" } else { c.scope.0.as_str() }, c.scope.1.as_str());
    let title = match scope {
        "node" => format!("Node {name}"),
        "namespace" => format!("Namespace {name}"),
        _ => "Cluster Usage".into(),
    };
    let mut ch = sec("usage", 10, &title);
    let mut acts = vec![];
    if scope != "cluster" && wide {
        acts.push(act("whole", "Whole Cluster", false));
    }
    acts.push(pick("range", &(0..4).map(|i| super::range_word(i).1.to_string()).collect::<Vec<_>>(), c.range));
    ch.actions = model(acts);
    let m = v.get("/metrics");
    if m.is_object() {
        ch.chart = super::dialogs::usage_chart(m, c.range, now);
        if ch.chart.empty {
            ch.kind = 5;
            ch.note = "Not enough data yet.".into();
        }
        let src = s(m, "source");
        let mut foot = match src.as_str() {
            "prometheus" => "From Prometheus.".to_string(),
            "" => "No source of usage figures.".to_string(),
            _ => "From WeManageIt's minute samples of the Kubernetes Metrics API, kept for 7 days.".to_string(),
        };
        let (cm, mm) = (m["cpuMax"].as_f64().unwrap_or(0.0), m["memoryMax"].as_i64().unwrap_or(0));
        if cm > 0.0 && mm > 0 {
            foot = format!("{foot} 100% is {} CPUs and {}.", round2(cm), crate::detail::bytes(mm));
        }
        ch.footer = foot.into();
        let probs = strs(&m["problems"]);
        if !probs.is_empty() {
            ch.note = probs.join(" ").into();
        }
    } else {
        ch.kind = 5;
        ch.note = format!("Reading {}…", title.to_lowercase()).into();
    }
    bands.push(one(ch));
    let rows = nodes
        .iter()
        .map(|n| {
            let mut tags = strs(&n["roles"]);
            tags.extend(strs(&n["taints"]));
            let conds = strs(&n["conditions"]);
            let (st, tone) = if n["ready"] != true {
                ("Not ready".to_string(), 3)
            } else if n["unschedulable"] == true {
                ("Cordoned".into(), 2)
            } else if !conds.is_empty() {
                (conds.join(", "), 2)
            } else {
                ("Ready".into(), 1)
            };
            let f = |k: &str| n[k].as_f64();
            let mut name = t(s(n, "name")).sub(if tags.is_empty() { "No roles or taints".into() } else { tags.join(" · ") });
            if wide {
                name = name.link();
            }
            row(vec![
                name,
                t(st).tone(tone),
                t(f("usageCpu").map_or("Usage unknown".into(), |u| format!("{} used", pct(u, f("cpu").unwrap_or(0.0))))).sub(format!(
                    "{} requested, {} limit, of {}",
                    round2(f("requestCpu").unwrap_or(0.0)),
                    round2(f("limitCpu").unwrap_or(0.0)),
                    round2(f("cpu").unwrap_or(0.0))
                )),
                t(f("usageMemory").map_or("Usage unknown".into(), |u| format!("{} used", pct(u, f("memory").unwrap_or(0.0))))).sub(format!(
                    "{} requested of {}",
                    crate::detail::bytes(f("requestMemory").unwrap_or(0.0) as i64),
                    crate::detail::bytes(f("memory").unwrap_or(0.0) as i64)
                )),
                t(s(n, "pods")).sub(if n["podLimit"].as_i64().unwrap_or(0) > 0 { format!("of {}", s(n, "podLimit")) } else { String::new() }),
            ])
        })
        .collect();
    super::keep_rows("mnodes", nodes.clone());
    let mut nk = table(sec("mnodes", 0, "Nodes"), &["Node", "State", "CPU", "Memory", "Pods"], &[2.0, 1.4, 2.4, 2.2, 0.8], rows);
    nk.meta = format!("read {}", crate::infra::ago(&s(r, "readAt"), now)).into();
    bands.push(one(nk));
    let nss = list(&r["namespaces"]);
    let rows = nss
        .iter()
        .map(|n| {
            let f = |k: &str| n[k].as_f64();
            row(vec![
                t(s(n, "name")).link(),
                t(s(n, "pods")),
                t(f("usageCpu").map_or("Unknown".into(), |u| format!("{} cores used", round2(u))))
                    .sub(format!("{} requested", round2(f("requestCpu").unwrap_or(0.0)))),
                t(f("usageMemory").map_or("Unknown".into(), |u| format!("{} used", crate::detail::bytes(u as i64))))
                    .sub(format!("{} requested", crate::detail::bytes(f("requestMemory").unwrap_or(0.0) as i64))),
            ])
        })
        .collect();
    super::keep_rows("mns", nss);
    bands.push(one(table(sec("mns", 0, "Namespaces"), &["Namespace", "Pods", "CPU", "Memory"], &[2.0, 1.0, 2.0, 2.0], rows)));
    if v.can("manage", "") {
        let p = &r["prometheus"];
        let d = c.drafts.get("prom").cloned().unwrap_or_else(|| json!({"url": s(p, "url"), "token": "", "ca": s(p, "ca")}));
        let mut k = sec("prom", 7, "Prometheus");
        k.meta = if p.is_object() && !s(p, "url").is_empty() { "Connected" } else { "Not connected" }.into();
        k.note = "With Prometheus, charts come from its cAdvisor metrics (container_cpu_usage_seconds_total, container_memory_working_set_bytes), including pods and longer history. Without it, WeManageIt samples the Kubernetes Metrics API every minute.".into();
        k.rows = model(vec![
            input("Address", &s(&d, "url"), "", "Such as http://prometheus.monitoring:9090. Empty disconnects it."),
            input("Bearer token", "", "", if p["hasToken"] == true { "Empty keeps the stored token." } else { "Optional." }),
            area("CA certificate", &s(&d, "ca"), "Optional PEM, for a private certificate authority."),
        ]);
        k.widths = pairs(&k, &[2]);
        k.buttons = model(vec![act("save", if s(&d, "url").is_empty() { "Disconnect" } else { "Check and Save" }, false)]);
        bands.push(one(k));
    }
    bands
}

// Settings rows.

pub(crate) fn switch(label: &str, hint: &str, on: bool) -> KRow {
    KRow { cells: model(vec![t(label).sub(hint)]), kind: 0, on, ..Default::default() }
}

pub(crate) fn check(label: &str, hint: &str, on: bool) -> KRow {
    KRow { cells: model(vec![t(label).sub(hint)]), kind: 5, on, ..Default::default() }
}

pub(crate) fn input(label: &str, value: &str, placeholder: &str, hint: &str) -> KRow {
    let mut cells = vec![t(label).sub(placeholder).sub2(value)];
    if !hint.is_empty() {
        cells.push(t(hint));
    }
    KRow { cells: model(cells), kind: 1, ..Default::default() }
}

pub(crate) fn area(label: &str, value: &str, hint: &str) -> KRow {
    let mut r = input(label, value, "", hint);
    r.kind = 3;
    r
}

pub(crate) fn choose(label: &str, options: &[String], at: usize, hint: &str) -> KRow {
    let mut cells = vec![t(label)];
    if !hint.is_empty() {
        cells.push(t(hint));
    }
    KRow { cells: model(cells), options: strings(options), pick: at as i32, kind: 2, ..Default::default() }
}

/// Two columns of settings rows, as the web's fieldsets: rows in pairs,
/// the rows in `full` across the whole width.
fn pairs(k: &KSec, full: &[usize]) -> slint::ModelRc<f32> {
    use slint::Model;
    let n = k.rows.row_count();
    let mut out = vec![];
    let mut i = 0;
    while i < n {
        if full.contains(&i) {
            out.extend([i as f32, -2.0]);
            i += 1;
        } else if i + 1 < n && !full.contains(&(i + 1)) {
            out.extend([i as f32, (i + 1) as f32]);
            i += 2;
        } else {
            out.extend([i as f32, -1.0]);
            i += 1;
        }
    }
    model(out)
}

pub(crate) fn legend(label: &str, note: &str) -> KRow {
    KRow { cells: model(vec![t(label).sub(note)]), kind: 4, ..Default::default() }
}

pub(crate) fn muted(text: &str) -> KRow {
    KRow { cells: model(vec![t(text)]), kind: 6, ..Default::default() }
}

// Namespaces

fn quota_words(n: &Value) -> (String, i32) {
    let qs = list(&n["quotas"]);
    let Some(q) = qs.iter().find(|q| q["name"] == "wemanageit-quota").or(qs.first()) else { return ("No quota".into(), 4) };
    let mut parts = vec![];
    for (keys, word) in [
        (["requests.cpu", "cpu"], "CPU"),
        (["requests.memory", "memory"], "memory"),
        (["pods", "pods"], "pods"),
        (["requests.storage", "requests.storage"], "storage"),
    ] {
        if let Some(k) = keys.iter().find(|k| q["hard"][**k].is_string()) {
            parts.push(format!("{word} {} of {}", q["used"][*k].as_str().unwrap_or("0"), s(&q["hard"], k)));
        }
    }
    if parts.is_empty() {
        ("No quota".into(), 4)
    } else {
        (parts.join(" · "), 0)
    }
}

fn defaults_words(d: &Value) -> (String, i32) {
    if !d.is_object() {
        return ("None".into(), 4);
    }
    let (rc, rm, lc, lm) = (s(d, "requestCpu"), s(d, "requestMemory"), s(d, "limitCpu"), s(d, "limitMemory"));
    if rc.is_empty() && rm.is_empty() && lc.is_empty() && lm.is_empty() {
        return ("Set".into(), 0);
    }
    (format!("request {rc} CPU · {rm} · limit {lc} CPU · {lm}"), 0)
}

fn namespaces(v: &View, c: &Choice, now: i64) -> Vec<KBand> {
    let d = v.get("/namespaces");
    let admin = v.can("manage", "");
    let mut bands = vec![];
    let cap = &d["capacity"];
    if cap.is_object() {
        let f = |k: &str| cap[k].as_f64().unwrap_or(0.0);
        let limit = f("limit");
        let tone = |q: f64, of: f64| {
            if limit > 0.0 && q > of * limit {
                3
            } else if q > of {
                2
            } else {
                1
            }
        };
        let mut k = sec("capacity", 6, "Capacity and Quotas");
        k.stats = model(vec![
            Stat {
                label: "CPU promised".into(),
                value: format!("{} of {}", round2(f("quotaCpu")), round2(f("cpu"))).into(),
                detail: format!("{} of allocatable", pct(f("quotaCpu"), f("cpu"))).into(),
                tone: tone(f("quotaCpu"), f("cpu")),
            },
            Stat {
                label: "Memory promised".into(),
                value: format!("{} of {}", crate::detail::bytes(f("quotaMemory") as i64), crate::detail::bytes(f("memory") as i64)).into(),
                detail: format!("{} of allocatable", pct(f("quotaMemory"), f("memory"))).into(),
                tone: tone(f("quotaMemory"), f("memory")),
            },
            Stat {
                label: "Without a quota".into(),
                value: s(cap, "unbounded").into(),
                detail: if f("unbounded") > 0.0 { "Namespaces that may use any amount" } else { "Every namespace is bounded" }.into(),
                tone: 0,
            },
            Stat {
                label: "Overcommit limit".into(),
                value: if limit > 0.0 { format!("{}%", (limit * 100.0).round()) } else { "None".into() }.into(),
                detail: if limit > 0.0 { "Quotas past it are refused" } else { "Quotas may promise any amount" }.into(),
                tone: 0,
            },
        ]);
        if admin {
            let typed = c.drafts.get("capacity").map(|x| s(x, "limit")).unwrap_or_else(|| {
                if limit > 0.0 {
                    format!("{}", (limit * 100.0).round())
                } else {
                    String::new()
                }
            });
            k.rows = model(vec![input(
                "Overcommit limit (%)",
                &typed,
                "",
                "How much CPU and memory all namespace quotas together may promise, as a share of what the nodes offer. 100 means no overcommit; empty means no limit.",
            )]);
            k.buttons = model(vec![act("save", "Save Limit", false)]);
        }
        bands.push(one(k));
    }
    if v.settings()["defaultNamespaceAdminOnly"] == true {
        bands.push(one(notice("The default namespace is kept to cluster administrators.", 0)));
    }
    let nss = list(&d["namespaces"]);
    let rows = nss
        .iter()
        .map(|n| {
            let labels: Vec<String> = n["labels"]
                .as_object()
                .into_iter()
                .flatten()
                .filter(|(k, _)| !k.starts_with("kubernetes.io/"))
                .map(|(k, x)| format!("{k}={}", x.as_str().unwrap_or("")))
                .collect();
            let created = crate::infra::ago(&s(n, "created"), now);
            let mut name = t(s(n, "name")).link();
            name = if s(n, "phase") == "Terminating" {
                name.sub("Deleting")
            } else {
                name.sub(format!("{}created {created}", if n["system"] == true { "System · " } else { "" }))
            };
            if !labels.is_empty() {
                name = name.sub2(labels.join(", ")).submono();
            }
            let (q, qt) = quota_words(n);
            let (dw, dt) = defaults_words(&n["defaults"]);
            let who: Vec<String> = list(&n["access"]).iter().map(|a| format!("{} ({})", s(a, "name"), role_label(&s(a, "role")))).collect();
            let cells = vec![name, t(q).tone(qt), t(dw).tone(dt), t(if who.is_empty() { "Cluster-wide roles only".into() } else { who.join(", ") })];
            let mut items = vec![("Open Workloads", false, false)];
            if admin {
                items.extend([("Quota and defaults", false, false), ("Who may use it", false, false), ("Delete Namespace", true, n["system"] == true)]);
            }
            menu_row(cells, &items)
        })
        .collect();
    super::keep_rows("ns", nss.clone());
    let mut k = table(sec("ns", 0, "Namespaces"), &["Namespace", "Quota", "Container defaults", "Who may use it"], &[2.5, 5.0, 3.6, 2.4], rows);
    k.meta = count_meta(nss.len(), &s(d, "readAt"), now).into();
    if admin {
        k.actions = model(vec![plus(act("create", "Create Namespace", true))]);
    }
    bands.push(one(k));
    bands
}

// Applications

fn applications(v: &View, c: &Choice, now: i64) -> Vec<KBand> {
    let apps = list(v.get("/applications"));
    let all = c.ns.is_empty();
    let writable = v.writable();
    let code = &v.settings()["codeOnly"];
    let git_only = |ns: &str, what: &str| {
        code["enabled"] == true
            && (code["admins"] == true || !v.admin())
            && (code["namespaces"].as_array().is_none_or(Vec::is_empty) || strs(&code["namespaces"]).iter().any(|n| n == ns))
            && !(what == "editor" && code["editor"] == true)
    };
    let mut k = section(
        "applications",
        "Applications",
        apps.len(),
        &crate::infra::iso(v.read_at),
        now,
        &if all { "No applications in this cluster.".to_string() } else { format!("No applications in {}.", c.ns) },
    );
    if !writable.is_empty() {
        let formable: Vec<&String> = writable.iter().filter(|n| !git_only(n, "form")).collect();
        let editable: Vec<&String> = writable.iter().filter(|n| !git_only(n, "editor")).collect();
        let mut acts = vec![];
        if !editable.is_empty() {
            acts.push(act("yaml", "Deploy YAML", formable.is_empty()));
        }
        if !formable.is_empty() {
            acts.push(plus(act("create", "Create Application", true)));
        }
        if acts.is_empty() {
            k.meta = format!("{} · Deploys from Git: use GitOps or Helm", k.meta).into();
        }
        k.actions = model(acts);
    }
    let mut rows = vec![];
    let mut keep = vec![];
    let mut last: Option<(String, String)> = None;
    for a in &apps {
        let key = (s(a, "namespace"), s(a, "stack"));
        if last.as_ref() != Some(&key) {
            last = Some(key.clone());
            if !key.1.is_empty() || all {
                let head = vec![t(if key.1.is_empty() { "Not in a stack".to_string() } else { format!("Stack {}", key.1) }).bold().sub(if all {
                    key.0.clone()
                } else {
                    String::new()
                })];
                let mut r = if !key.1.is_empty()
                    && v.can("deploy", &key.0)
                    && apps.iter().any(|x| s(x, "namespace") == key.0 && s(x, "stack") == key.1 && x["editable"] == true)
                {
                    menu_row(head, &[("Remove Stack", true, false)])
                } else {
                    row(head)
                };
                r.kind = 1;
                rows.push(r);
                keep.push(json!({"stack": key.1, "namespace": key.0}));
            }
        }
        let ns = s(a, "namespace");
        let small = if !s(a, "manager").is_empty() {
            format!("{} · {}", s(a, "kind"), s(a, "manager"))
        } else if a["editable"] == true {
            format!("{} · application form", s(a, "kind"))
        } else {
            s(a, "kind")
        };
        let urls = strs(&a["urls"]);
        let svc = strs(&a["services"]);
        let reach = if !urls.is_empty() {
            t(urls.join("\n")).link()
        } else if !svc.is_empty() {
            t(format!("Service {}", svc.join(", ")))
        } else {
            t("Not exposed")
        };
        let mut items = vec![("Open", false, false)];
        if v.can("operate", &ns) {
            items.push(("Restart", false, false));
            if s(a, "kind") != "DaemonSet" {
                items.push(("Scale", false, false));
            }
        }
        if v.can("deploy", &ns) {
            if a["editable"] == true {
                items.push(("Change", false, git_only(&ns, "form")));
            }
            items.push(("Edit YAML", false, git_only(&ns, "editor")));
            items.push(("Remove", true, false));
        }
        rows.push(menu_row(
            vec![t(s(a, "name")).link().sub(small), t(s(a, "status")).tone(state_tone(&s(a, "state"))), t(strs(&a["images"]).join(", ")).mono(), reach],
            &items,
        ));
        keep.push(a.clone());
    }
    super::keep_rows("applications", keep);
    let k = table(k, &["Application", "State", "Image", "Reachable at"], &[254.0, 259.0, 250.0, 223.0], rows);
    vec![one(k), one(releases_section("releases", v, c, now, all))]
}

fn release_tone(st: &str) -> i32 {
    match st {
        "deployed" => 1,
        "failed" => 3,
        x if x.starts_with("pending") => 2,
        _ => 4,
    }
}

fn releases_section(id: &str, v: &View, c: &Choice, now: i64, show_ns: bool) -> KSec {
    let rels = list(v.get("/helm/releases"));
    let helm = id == "helmReleases";
    let k = section(id, "Helm Releases", rels.len(), &crate::infra::iso(v.read_at), now, "No Helm releases, or this connection cannot read their Secrets.");
    let rows = rels
        .iter()
        .map(|r| {
            let ns = s(r, "namespace");
            let cells = vec![
                t(s(r, "name")).link().sub(if show_ns || helm { ns.clone() } else { String::new() }),
                t(s(r, "status")).tone(release_tone(&s(r, "status"))),
                t(format!("{} {}", s(r, "chart"), s(r, "chartVersion"))).sub(format!("app {}", s(r, "appVersion"))),
                t(s(r, "revision")).sub(crate::infra::ago(&s(r, "updated"), now)),
            ];
            if !helm {
                return row(cells);
            }
            let mut items = vec![("Open", false, false)];
            if v.can("deploy", &ns) {
                items.extend([
                    ("Upgrade", false, false),
                    ("Check Against Its Source", false, false),
                    ("Follow and Keep in Step", false, false),
                    ("Webhook", false, false),
                    ("Uninstall", true, false),
                ]);
            }
            menu_row(cells, &items)
        })
        .collect();
    let _ = c;
    super::keep_rows(id, rels);
    table(k, &["Release", "Status", "Chart", "Revision"], &[219.0, 313.0, 286.0, 226.0], rows)
}

// Helm

fn helm(v: &View, c: &Choice, now: i64) -> Vec<KBand> {
    let repos = list(v.get("@/kubernetes/helm/repositories"));
    let admin = v.admin();
    let mut rk = releases_section("helmReleases", v, c, now, true);
    if !v.writable().is_empty() && (!repos.is_empty() || admin) {
        rk.actions = model(vec![plus(act("install", "Install a Chart", true))]);
    }
    let mut k = sec("repos", 0, "Chart Repositories");
    k.meta = items(repos.len()).into();
    if repos.is_empty() {
        k.note = if admin { "No repositories yet. Add one to install charts from it." } else { "No repositories. An administrator adds them." }.into();
    }
    if admin {
        k.actions = model(vec![plus(act("add", "Add Repository", false))]);
    }
    let rows = repos
        .iter()
        .map(|r| {
            let cells = vec![
                t(s(r, "name")).sub(if r["oci"] == true { "OCI registry" } else { "Chart repository" }),
                t(s(r, "url")).mono(),
                t(if s(r, "username").is_empty() {
                    "Anonymous".into()
                } else {
                    format!("{}{}", s(r, "username"), if r["hasPassword"] == true { " with a password" } else { "" })
                }),
            ];
            if admin {
                menu_row(cells, &[("Change", false, false), ("Remove", true, false)])
            } else {
                row(cells)
            }
        })
        .collect();
    super::keep_rows("repos", repos);
    vec![one(rk), one(table(k, &["Repository", "Address", "Sign-in"], &[2.0, 3.4, 2.0], rows))]
}

// GitOps

fn short(x: &str) -> String {
    x.chars().take(12).collect()
}

fn gitops(v: &View, c: &Choice, now: i64) -> Vec<KBand> {
    let g = v.get("/gitops");
    let keep_ns = |x: &Value| c.ns.is_empty() || s(x, "namespace") == c.ns;
    let deps: Vec<Value> = list(&g["deployments"]).into_iter().filter(keep_ns).collect();
    let mut k = section(
        "gitops",
        "Deployments From Git",
        deps.len(),
        &crate::infra::iso(v.read_at),
        now,
        "No GitOps deployments. Deploy a folder of manifests from a Git repository and keep it in step with its branch.",
    );
    if !v.writable().is_empty() {
        k.actions = model(vec![plus(act("deploy", "Deploy From Git", true))]);
    }
    let rows = deps
        .iter()
        .map(|d| {
            let ns = s(d, "namespace");
            let n = d["objects"].as_array().map_or(0, Vec::len);
            let res = s(d, "lastResult");
            let last = if s(d, "lastCheck").is_empty() {
                t("Not synced").tone(5)
            } else {
                t(if res.is_empty() { "Not synced".into() } else { res.clone() })
                    .tone(if res.starts_with("Applied") { 1 } else { 3 })
                    .sub(crate::infra::ago(&s(d, "lastCheck"), now))
            };
            let keeps: Vec<&str> = [(d["auto"] == true, "follows the branch"), (d["heal"] == true, "re-applies"), (d["prune"] == true, "prunes")]
                .into_iter()
                .filter(|x| x.0)
                .map(|x| x.1)
                .collect();
            let mut items = vec![("Last Sync", false, false)];
            if v.can("operate", &ns) {
                items.push(("Sync Now", false, false));
            }
            if v.can("deploy", &ns) {
                items.extend([("Change", false, false), ("Webhook", false, false), ("Remove", true, false)]);
            }
            menu_row(
                vec![
                    t(s(d, "name")).sub(format!("{ns} · {n} objects · {}", if s(d, "owner").is_empty() { "no owner".into() } else { s(d, "owner") })),
                    last,
                    t(format!("{}:{}", s(d, "repository"), if s(d, "path").is_empty() { "/".into() } else { s(d, "path") }))
                        .mono()
                        .sub(if s(d, "commit").is_empty() {
                            format!("at {}", if s(d, "lastCommit").is_empty() { "—".into() } else { short(&s(d, "lastCommit")) })
                        } else {
                            format!("pinned {}", short(&s(d, "commit")))
                        })
                        .submono(),
                    t(if keeps.is_empty() { "Manual syncs only".into() } else { keeps.join(", ") }),
                ],
                &items,
            )
        })
        .collect();
    super::keep_rows("gitops", deps);
    let k = table(k, &["Deployment", "Last sync", "Source", "Keeps in step"], &[2.4, 2.4, 2.6, 2.0], rows);
    let rels: Vec<Value> = list(&g["releases"]).into_iter().filter(keep_ns).collect();
    let mut rk = sec("gitReleases", 0, "Helm Releases with a Source");
    rk.meta = rels.len().to_string().into();
    if rels.is_empty() {
        rk.note = "Releases installed from the Helm tab appear here with their repository or Git source.".into();
    }
    let rows = rels
        .iter()
        .map(|r| {
            let src = &r["source"];
            let git = &src["git"];
            let keeps: Vec<&str> =
                [(src["follow"] == true, "follows"), (src["enforce"] == true, "kept in step")].into_iter().filter(|x| x.0).map(|x| x.1).collect();
            row(vec![
                t(s(r, "release")).sub(s(r, "namespace")),
                t(if git.is_object() {
                    format!("Git {}:{}", s(git, "repository"), s(git, "path"))
                } else {
                    format!("{}/{}", s(src, "repository"), s(src, "chart"))
                })
                .mono(),
                t(if s(src, "commit").is_empty() { s(src, "deployedVersion") } else { short(&s(src, "commit")) }).sub(s(src, "lastResult")),
                t(if keeps.is_empty() { "Manual upgrades".into() } else { keeps.join(", ") }),
            ])
        })
        .collect();
    vec![one(k), one(table(rk, &["Release", "Source", "Deployed", "Keeps in step"], &[2.0, 2.6, 2.0, 2.0], rows))]
}

// Networking

fn networking(v: &View, c: &Choice, now: i64) -> Vec<KBand> {
    let all = c.ns.is_empty();
    let writable = !v.writable().is_empty();
    let st = v.settings();
    let ingress_ok = st["ingressAdminOnly"] != true || v.can("manage", "");
    let svcs = list(v.get("/services"));
    let mut k = section("services", "Services", svcs.len(), &crate::infra::iso(v.read_at), now, "No Services.");
    if writable {
        k.actions = model(vec![plus(act("create", "Create Service", false))]);
    }
    let rows = svcs
        .iter()
        .map(|x| {
            let ns = s(x, "namespace");
            let ports = strs(&x["ports"]);
            let sel = x["selector"].as_object().is_some_and(|o| !o.is_empty());
            let ep = match x["endpoints"].as_i64() {
                None => t("Unknown").tone(5),
                Some(_) if s(x, "type") == "ExternalName" => t("External name").tone(4),
                Some(0) if sel => t("No ready endpoints").tone(2),
                Some(0) => t("No selector").tone(4),
                Some(n) => t(format!("{n} ready")).tone(1),
            };
            let mut at = vec![];
            if !s(x, "clusterIP").is_empty() {
                at.push(s(x, "clusterIP"));
            }
            at.extend(strs(&x["external"]));
            let cells = vec![
                t(s(x, "name")).sub(if all { ns.clone() } else { String::new() }),
                t(s(x, "type")),
                t(if ports.is_empty() { "—".into() } else { ports.join(", ") }).mono(),
                ep,
                t(if at.is_empty() { "—".into() } else { at.join(", ") }).mono(),
            ];
            if v.can("deploy", &ns) && s(x, "name") != "kubernetes" {
                menu_row(cells, &[("Change", false, false), ("Edit YAML", false, false), ("Delete", true, false)])
            } else {
                row(cells)
            }
        })
        .collect();
    super::keep_rows("services", svcs);
    let mut bands = vec![one(table(k, &["Service", "Type", "Ports", "Endpoints", "Reachable at"], &[2.0, 1.3, 1.3, 1.8, 2.0], rows))];
    let ings = list(v.get("/ingresses"));
    let mut k = section("ingresses", "Ingresses", ings.len(), &crate::infra::iso(v.read_at), now, "No Ingresses.");
    if writable && ingress_ok {
        k.actions = model(vec![plus(act("create", "Create Ingress", false))]);
    }
    let rows = ings
        .iter()
        .map(|x| {
            let ns = s(x, "namespace");
            let routes: Vec<String> = list(&x["paths"])
                .iter()
                .map(|p| format!("{}{} → {}:{}", if s(p, "host").is_empty() { "*".into() } else { s(p, "host") }, s(p, "path"), s(p, "service"), s(p, "port")))
                .collect();
            let tls = strs(&x["tls"]);
            let addr = strs(&x["addresses"]);
            let cells = vec![
                t(s(x, "name")).sub(if all { ns.clone() } else { String::new() }),
                t(if s(x, "class").is_empty() { "Cluster default".into() } else { s(x, "class") }),
                t(if routes.is_empty() { "—".into() } else { routes.join("\n") }).mono(),
                if tls.is_empty() { t("None").tone(4) } else { t(tls.join(", ")).tone(1) },
                if addr.is_empty() { t("Not assigned").tone(2) } else { t(addr.join(", ")).mono() },
            ];
            if v.can("deploy", &ns) && ingress_ok {
                menu_row(cells, &[("Change", false, false), ("Edit YAML", false, false), ("Delete", true, false)])
            } else {
                row(cells)
            }
        })
        .collect();
    super::keep_rows("ingresses", ings);
    bands.push(one(table(k, &["Ingress", "Class", "Routes", "TLS", "Address"], &[1.6, 1.4, 3.0, 1.6, 1.6], rows)));
    if v.can("manage", "") {
        let d = c.drafts.get("netRules").cloned().unwrap_or_else(|| st.clone());
        let classes = list(v.get("/ingressclasses"));
        let chosen = strs(&d["ingressClasses"]);
        let mut rows = vec![
            switch("Refuse external load balancers", "LoadBalancer Services are refused.", d["blockLoadBalancers"] == true),
            switch("Refuse node ports", "NodePort Services are refused.", d["blockNodePorts"] == true),
            switch("Keep Ingress to cluster administrators", "Nobody else creates or changes Ingresses.", d["ingressAdminOnly"] == true),
            legend(
                "Allowed ingress classes",
                &format!("None chosen allows every class.{}", if classes.is_empty() { " The cluster has no IngressClasses." } else { "" }),
            ),
        ];
        for cl in &classes {
            rows.push(check(
                &s(cl, "name"),
                &format!("{}{}", s(cl, "controller"), if cl["default"] == true { " · default" } else { "" }),
                chosen.contains(&s(cl, "name")),
            ));
        }
        rows.push(legend("Ingress by namespace", ""));
        let opts = ["As the cluster allows".to_string(), "Not available".into(), "Only chosen classes".into()];
        for ns in v.namespaces() {
            let at = match d["ingressNamespaces"].get(&ns) {
                None | Some(Value::Null) => 0,
                Some(x) if x.as_array().is_some_and(Vec::is_empty) => 1,
                _ => 2,
            };
            rows.push(choose(&ns, &opts, at, ""));
        }
        let mut k = sec("netRules", 7, "Networking Rules");
        k.meta = "For people below cluster administrator".into();
        k.rows = model(rows);
        k.buttons = model(vec![act("save", "Save Rules", false)]);
        bands.push(one(k));
    }
    bands
}

// Configuration

fn size_words(n: i64) -> String {
    if n < 1024 {
        format!("{n} B")
    } else if n < 1024 * 1024 {
        format!("{:.1} KiB", n as f64 / 1024.0)
    } else {
        format!("{:.1} MiB", n as f64 / 1024.0 / 1024.0)
    }
}

fn config(v: &View, c: &Choice, now: i64) -> Vec<KBand> {
    let all = c.ns.is_empty();
    let writable = !v.writable().is_empty();
    let mut bands = vec![];
    for (id, kind, path) in [("configmaps", "ConfigMap", "/configmaps"), ("secrets", "Secret", "/secrets")] {
        let rows_v = list(v.get(path));
        let mut k = section(id, &format!("{kind}s"), rows_v.len(), &crate::infra::iso(v.read_at), now, &format!("No {kind}s."));
        if writable {
            k.actions = model(vec![act("yaml", "From YAML", false), plus(act("create", &format!("Create {kind}"), false))]);
        }
        if id == "secrets" && !rows_v.is_empty() {
            k.note = "Lists show key names and sizes only, never values.".into();
        }
        let rows = rows_v
            .iter()
            .map(|x| {
                let ns = s(x, "namespace");
                let mut small = if all { ns.clone() } else { String::new() };
                if x["immutable"] == true {
                    small = if small.is_empty() { "Immutable".into() } else { format!("{small} · Immutable") };
                }
                let keys = strs(&x["keys"]);
                let mut cells = vec![t(s(x, "name")).link().sub(small)];
                if id == "secrets" {
                    cells.push(t(s(x, "type")).mono());
                }
                cells.extend([
                    t(if keys.is_empty() { "—".into() } else { keys.join(", ") }).mono(),
                    t(size_words(x["size"].as_i64().unwrap_or(0))),
                    t(if s(x, "manager").is_empty() { "Applied directly".into() } else { s(x, "manager") }),
                ]);
                let mut items = vec![("Open", false, false)];
                if v.can("deploy", &ns) {
                    items.push(("Delete", true, false));
                }
                menu_row(cells, &items)
            })
            .collect();
        super::keep_rows(id, rows_v);
        let k = if id == "secrets" {
            table(k, &[kind, "Type", "Keys", "Size", "Managed by"], &[2.2, 2.2, 2.0, 1.0, 1.6], rows)
        } else {
            table(k, &[kind, "Keys", "Size", "Managed by"], &[2.4, 2.6, 1.2, 1.8], rows)
        };
        bands.push(one(k));
    }
    bands
}

// Storage

fn storage(v: &View, c: &Choice, now: i64) -> Vec<KBand> {
    let all = c.ns.is_empty();
    let admin = v.can("manage", "");
    let st = v.get("/storage");
    let classes = list(v.get("/storageclasses"));
    let mut k = sec("classes", 0, "Storage Classes");
    k.meta = classes.len().to_string().into();
    if classes.is_empty() {
        k.note = if admin { "No storage classes in this cluster." } else { "No storage classes are offered to you." }.into();
    }
    let rows = classes
        .iter()
        .map(|x| {
            let mut small = s(x, "provisioner");
            if x["default"] == true {
                small += " · default";
            }
            small += if s(x, "reclaimPolicy") == "Retain" { " · keeps volumes with their claim" } else { " · deletes volumes with their claim" };
            let mut claimed = t(crate::detail::bytes(x["claimed"].as_i64().unwrap_or(0)));
            if !s(x, "capacity").is_empty() {
                claimed = claimed.sub(format!("of {}", s(x, "capacity")));
            }
            if !s(x, "maxSize").is_empty() {
                claimed = if claimed.sub.is_empty() {
                    claimed.sub(format!("at most {} per claim", s(x, "maxSize")))
                } else {
                    claimed.sub2(format!("at most {} per claim", s(x, "maxSize")))
                };
            }
            let mut cells = vec![
                t(s(x, "name")).sub(small),
                t(strs(&x["accessModes"]).join(", ")).sub(if x["modesKnown"] == true { "" } else { "Assumed; set the class rules" }),
                if x["expansion"] == true { t("Yes").tone(1) } else { t("No").tone(4) },
                claimed,
            ];
            if admin {
                cells.push(if x["enabled"] == false { t("Administrators only").tone(4) } else { t("Offered").tone(1) });
                menu_row(cells, &[("Rules", false, false)])
            } else {
                row(cells)
            }
        })
        .collect();
    super::keep_rows("classes", classes.clone());
    let k = if admin {
        table(k, &["Class", "Access modes", "Can grow", "Claimed", "Offered"], &[3.0, 2.2, 1.2, 1.6, 1.6], rows)
    } else {
        table(k, &["Class", "Access modes", "Can grow", "Claimed"], &[3.0, 2.2, 1.2, 1.6], rows)
    };
    let mut bands = vec![one(k)];
    let claims = list(&st["claims"]);
    let mut k = section("claims", "Volume Claims", claims.len(), &s(st, "readAt"), now, "No persistent volume claims.");
    if !v.writable().is_empty() {
        k.actions = model(vec![plus(act("create", "Create Claim", false))]);
    }
    let rows = claims
        .iter()
        .map(|x| {
            let ns = s(x, "namespace");
            let phase = s(x, "phase");
            let size = [s(x, "capacity"), s(x, "requested")].into_iter().find(|y| !y.is_empty()).unwrap_or_else(|| "Unknown".into());
            let used = strs(&x["usedBy"]);
            let class = s(x, "storageClass");
            let grows = classes.iter().find(|y| s(y, "name") == class).is_some_and(|y| y["expansion"] == true);
            let cells = vec![
                t(s(x, "name")).sub(if all { ns.clone() } else { String::new() }),
                t(if phase.is_empty() { "Unknown".into() } else { phase.clone() }).tone(match phase.as_str() {
                    "Bound" => 1,
                    "Lost" => 3,
                    _ => 2,
                }),
                t(size.clone()).sub(if !s(x, "requested").is_empty() && s(x, "requested") != size {
                    format!("{} requested", s(x, "requested"))
                } else {
                    String::new()
                }),
                t(if class.is_empty() { "Default class".into() } else { class.clone() }).sub(strs(&x["accessModes"]).join(", ")),
                t(if used.is_empty() { "Not mounted".into() } else { used.join(", ") }).mono(),
            ];
            if v.can("deploy", &ns) {
                menu_row(
                    cells,
                    &[("Resize", false, !grows), ("Attach to a Workload", false, false), ("Detach From a Workload", false, false), ("Delete", true, false)],
                )
            } else {
                row(cells)
            }
        })
        .collect();
    super::keep_rows("claims", claims);
    bands.push(one(table(k, &["Claim", "Status", "Size", "Class and access", "Mounted by"], &[2.2, 1.3, 1.4, 2.2, 2.0], rows)));
    if st["volumesHidden"] == true {
        bands.push(one(notice("PersistentVolumes belong to the whole cluster; your role or this connection cannot list them.", 0)));
    } else {
        let vols = list(&st["volumes"]);
        let mut k = sec("volumes", 0, "Persistent Volumes");
        k.meta = items(vols.len()).into();
        if vols.is_empty() {
            k.note = if all { "No persistent volumes.".into() } else { format!("No volumes are bound to claims in {}.", c.ns) }.into();
        }
        let rows = vols
            .iter()
            .map(|x| {
                let phase = s(x, "phase");
                row(vec![
                    t(s(x, "name")).sub(format!("{} · {}", s(x, "storageClass"), strs(&x["accessModes"]).join(", "))),
                    t(phase.clone()).tone(match phase.as_str() {
                        "Bound" => 1,
                        "Available" => 4,
                        "Failed" => 3,
                        _ => 2,
                    }),
                    t(if s(x, "capacity").is_empty() { "Unknown".into() } else { s(x, "capacity") }),
                    t(if s(x, "claim").is_empty() { "Unclaimed".into() } else { s(x, "claim") }).mono(),
                    t(dash(&s(x, "reclaimPolicy"))),
                ])
            })
            .collect();
        bands.push(one(table(k, &["Volume", "Status", "Capacity", "Bound to", "Reclaim"], &[3.0, 1.2, 1.2, 2.0, 1.2], rows)));
    }
    bands
}

// Policies

fn level_word(l: &str) -> &'static str {
    match l {
        "privileged" => "Privileged",
        "baseline" => "Baseline",
        "restricted" => "Restricted",
        _ => "None",
    }
}

pub(crate) const LEVELS: [&str; 4] = ["", "privileged", "baseline", "restricted"];

fn policies(v: &View, c: &Choice, now: i64) -> Vec<KBand> {
    let admin = v.admin() || v.can("manage", "");
    let direct = !v.agent();
    let ps = v.get("/podsecurity");
    let mut k = sec("podsec", 0, "Pod Security");
    k.meta = if s(ps, "default").is_empty() {
        "Kubernetes Pod Security Standards".into()
    } else {
        format!("New namespaces enforce {}", level_word(&s(ps, "default")))
    }
    .into();
    let nss = list(&ps["namespaces"]);
    let rows = nss
        .iter()
        .map(|n| {
            let (b, r) = (n["baseline"].as_i64().unwrap_or(0), n["restricted"].as_i64().unwrap_or(0));
            let would = if r == 0 {
                t("Meets restricted").tone(1)
            } else if b == 0 {
                t(format!("{r} under restricted")).tone(2)
            } else {
                t(format!("{b} under baseline, {r} under restricted")).tone(3)
            };
            let (w, a) = (s(n, "warn"), s(n, "audit"));
            let off = n["manage"] != true || !direct;
            menu_row(
                vec![
                    t(s(n, "name")),
                    if s(n, "enforce").is_empty() { t("Not set") } else { t(level_word(&s(n, "enforce"))).tone(1) },
                    t(if w.is_empty() && a.is_empty() {
                        "—".into()
                    } else {
                        format!("{} / {}", if w.is_empty() { "—" } else { level_word(&w) }, if a.is_empty() { "—" } else { level_word(&a) })
                    }),
                    t(s(n, "pods")),
                    would,
                ],
                &[("Set Levels", false, off)],
            )
        })
        .collect();
    super::keep_rows("podsec", nss);
    let mut bands = vec![one(table(k, &["Namespace", "Enforced", "Warns / records", "Running pods", "Would refuse"], &[1.6, 1.4, 1.8, 1.2, 2.6], rows))];
    let st = v.settings();
    if admin && st.is_object() {
        let d = c.drafts.get("admission").cloned().unwrap_or_else(|| st.clone());
        let opts: Vec<String> = LEVELS.iter().map(|l| level_word(l).to_string()).collect();
        let mut k = sec("admission", 7, "Admission Rules");
        k.meta = "Checked before WeManageIt applies anything: forms, manifests, Helm, GitOps and kubectl".into();
        k.rows = model(vec![
            choose(
                "Pod Security for new namespaces",
                &opts,
                LEVELS.iter().position(|l| *l == s(&d, "podSecurity")).unwrap_or(0),
                "Enforced in namespaces created from WeManageIt.",
            ),
            check("Containers set CPU and memory limits", "Workloads without limits are refused.", d["requireLimits"] == true),
            check("Images are pinned", "Images need a version tag other than latest, or a digest.", d["blockLatest"] == true),
            area(
                "Allowed registries",
                &strs(&d["registries"]).join("\n"),
                "One per line, such as registry.example.com or ghcr.io/team. Empty allows any; Docker Hub is docker.io.",
            ),
            muted("These rules cover what goes through WeManageIt. To enforce them for every client of the cluster, add a policy below."),
        ]);
        let mut save = act("save", "Save Rules", false);
        save.off = !c.drafts.contains_key("admission");
        k.buttons = model(vec![save]);
        bands.push(one(k));
        if direct {
            let d = c.drafts.get("codeonly").cloned().unwrap_or_else(|| st["codeOnly"].clone());
            let on = d["enabled"] == true;
            let chosen = strs(&d["namespaces"]);
            let mut k = sec("codeonly", 7, "Code-Only Deployment");
            k.meta = if st["codeOnly"]["enabled"] == true {
                let n = st["codeOnly"]["namespaces"].as_array().map_or(0, Vec::len);
                if n > 0 {
                    format!("Git only in {n} namespace{}", if n == 1 { "" } else { "s" })
                } else {
                    "Git only in the whole cluster".into()
                }
            } else {
                "Every way of deploying is open".into()
            }
            .into();
            let mut rows = vec![check(
                "Deploy from Git only",
                "GitOps deployments and Helm releases from Git folders keep working. The application, Service, Ingress and claim forms, Helm charts from repositories and kubectl writes are refused, and the forms are hidden. ConfigMaps and Secrets stay editable; restarting, scaling and removing stay possible.",
                on,
            )];
            if on {
                rows.push(legend("Namespaces", "None chosen covers the whole cluster, including namespaces created later."));
                for ns in v.namespaces() {
                    rows.push(check(&ns, "", chosen.contains(&ns)));
                }
                rows.extend([
                    check("Keep the YAML editor", "Manifests can still be pasted and applied, with a preview.", d["editor"] == true),
                    check(
                        "Allow manifests from URLs",
                        "Pinned release manifests, such as an operator's install.yaml, can be applied by address.",
                        d["urls"] == true,
                    ),
                    check(
                        "Allow the organisation's own templates",
                        "Custom templates from the catalog can deploy; built-in and community ones cannot.",
                        d["templates"] == true,
                    ),
                    check(
                        "Hold cluster administrators to it too",
                        "Otherwise administrators can still deploy every way, for emergencies.",
                        d["admins"] == true,
                    ),
                ]);
            }
            k.rows = model(rows);
            let mut save = act("save", "Save", false);
            save.off = !c.drafts.contains_key("codeonly");
            k.buttons = model(vec![save]);
            bands.push(one(k));
        }
    }
    let p = v.get("/policies");
    let manage = p["manage"] == true && direct;
    let mut k = sec("policies", 0, "Admission Policies");
    k.meta = if s(p, "checkedAt").is_empty() {
        "Kept in the cluster by WeManageIt".into()
    } else {
        format!("checked {}", crate::infra::ago(&s(p, "checkedAt"), now))
    }
    .into();
    if manage {
        let mut r = act("reconcile", "Reconcile Now", false);
        r.lead = super::REFRESH.into();
        k.actions = model(vec![r, plus(act("add", "Add Policy", true))]);
    }
    let pols = list(&p["policies"]);
    if pols.is_empty() {
        k.note = "No policies yet. Policies are enforced by the cluster itself, for every client, as Kubernetes admission policies or with Gatekeeper. WeManageIt applies them again when they are changed in the cluster.".into();
    }
    let templates = list(&p["templates"]);
    let rows = pols
        .iter()
        .map(|x| {
            let nss = strs(&x["namespaces"]);
            let tpl = templates.iter().find(|t| t["id"] == x["template"]).map(|t| s(t, "name")).unwrap_or_else(|| s(x, "template"));
            let params: Vec<String> = x["params"].as_object().into_iter().flatten().map(|(k, v)| format!("{k}: {}", strs(v).join(", "))).collect();
            let (st, tone) = if x["enabled"] == false {
                ("Switched off", 4)
            } else {
                match s(x, "state").as_str() {
                    "applied" => ("Applied", 1),
                    "waiting" => ("Waiting", 2),
                    "error" => ("Not applied", 3),
                    _ => ("Pending", 5),
                }
            };
            let vap = s(x, "engine") == "vap";
            let cells = vec![
                t(s(x, "name")).sub(if nss.is_empty() { "All namespaces but kube-system".into() } else { nss.join(", ") }),
                t(tpl).sub(params.join(" · ")),
                t(if vap { "Kubernetes admission" } else { "Gatekeeper" }),
                t(match s(x, "action").as_str() {
                    "deny" => "Refuse",
                    "warn" => "Warn",
                    _ => "Record only",
                }),
                t(st).tone(tone).sub(s(x, "message")),
                t(x["violations"].as_i64().map_or(if vap { "Not counted".into() } else { "—".into() }, |n| n.to_string())),
            ];
            if manage {
                menu_row(
                    cells,
                    &[("Edit", false, false), (if x["enabled"] == false { "Switch On" } else { "Switch Off" }, false, false), ("Delete", true, false)],
                )
            } else {
                row(cells)
            }
        })
        .collect();
    super::keep_rows("policies", pols);
    bands.push(one(table(k, &["Policy", "Rule", "Engine", "On breach", "State", "Violations"], &[2.0, 2.4, 1.8, 1.2, 1.4, 1.2], rows)));
    let g = v.get("/gatekeeper");
    let mut k = sec("gatekeeper", 1, "Gatekeeper");
    k.meta = "Open Policy Agent admission controller".into();
    if v.admin() && direct && g.is_object() {
        let mut acts = vec![];
        if g["installed"] != true {
            acts.push(act("install", &format!("Install {}", s(g, "available")), false));
        } else if g["managed"] == true && s(g, "version") != s(g, "available") {
            acts.push(act("install", &format!("Upgrade to {}", s(g, "available")), false));
        }
        if g["managed"] == true {
            let mut r = act("remove", "Remove", false);
            r.danger = true;
            acts.push(r);
        }
        k.actions = model(acts);
    }
    if g["installed"] != true {
        k.kind = 5;
        k.note = "Not installed. Gatekeeper enforces policies written in Rego and counts the running objects that break them. Installing applies its release manifest, checked against its published checksum.".into();
    } else {
        let pairs = [
            fact("State", if g["ready"] == true { "Running" } else { "Starting or degraded" }).tone(if g["ready"] == true { 1 } else { 2 }),
            fact("Version", if s(g, "version").is_empty() { "Unknown".into() } else { s(g, "version") }),
            fact("Controller", if s(g, "controller").is_empty() { "Not found".into() } else { s(g, "controller") }),
            fact("Audit", if s(g, "audit").is_empty() { "Not found".into() } else { s(g, "audit") }),
            fact("Constraint templates", s(g, "templates")),
            fact(
                "Installed",
                if s(g, "installedBy").is_empty() {
                    "Outside WeManageIt".into()
                } else {
                    format!("by {}, {}", s(g, "installedBy"), crate::infra::ago(&s(g, "installedAt"), now))
                },
            ),
        ];
        k.rows = model(pairs.chunks(6).map(|ch| row(ch.to_vec())).collect());
        k.widths = model(vec![150.0]);
    }
    bands.push(one(k));
    bands
}

// kubectl: the console is the web's; this tab shows how to reach it and
// the kubeconfig for a computer.

pub(crate) fn context_name(name: &str) -> String {
    let mut out = String::new();
    let mut dash = false;
    for ch in name.to_lowercase().chars() {
        if ch.is_ascii_lowercase() || ch.is_ascii_digit() || ch == '-' {
            out.push(ch);
            dash = false;
        } else if !dash {
            out.push('-');
            dash = true;
        }
    }
    out
}

pub(crate) fn kubeconfig(origin: &str, env: &str, name: &str) -> String {
    let cx = context_name(name);
    format!(
        "apiVersion: v1\nkind: Config\nclusters:\n- name: {cx}\n  cluster:\n    server: {origin}/api/environments/{env}/kubernetes/proxy\nusers:\n- name: {cx}-wemanageit\n  user:\n    token: PASTE_YOUR_WEMANAGEIT_API_KEY\ncontexts:\n- name: {cx}\n  context:\n    cluster: {cx}\n    user: {cx}-wemanageit\ncurrent-context: {cx}\n"
    )
}

fn kubectl(v: &View, c: &Choice) -> Vec<KBand> {
    let name = s(&v.env, "name");
    if v.agent() {
        let mut k = sec("kubectl", 5, "kubectl");
        k.note = "Clusters connected through an agent are read-only. Connect this cluster with credentials to use kubectl through WeManageIt.".into();
        return vec![one(k)];
    }
    let st = v.settings();
    if st.is_object() && st["bindings"] != true {
        let mut k = sec("kubectl", 5, "kubectl");
        k.note = format!("kubectl reaches the cluster as you, so the cluster must know your role: WeManageIt keeps ClusterRoles and role bindings in the cluster for that. They are switched off for {name}.").into();
        if v.admin() {
            k.buttons = model(vec![act("bindings", "Set Up Role Bindings in Access", true)]);
        } else {
            k.footer = "Ask a cluster administrator to switch on role bindings in Access.".into();
        }
        return vec![one(k)];
    }
    // The console, as the web's: a dark pane of runs, then the command.
    let mut k = sec("shell", 12, "kubectl");
    k.meta = "Runs as you in the cluster · 2 minute limit".into();
    k.note = "Try get pods -n default, describe deployment web or auth can-i --list. Commands cannot be interactive or follow output, and there are no files: pass a manifest as input and use -f -.".into();
    if !c.shell.is_empty() {
        let mut clear = act("clear", "Clear", false);
        clear.lead = TRASH.into();
        clear.off = c.busy;
        k.actions = model(vec![clear]);
    }
    k.rows = model(
        c.shell
            .iter()
            .map(|r| {
                let res = &r["result"];
                let (status, tone) = if res.is_object() {
                    let code = res["exitCode"].as_i64().unwrap_or(0);
                    (
                        match code {
                            0 => "Done".to_string(),
                            -1 => "Stopped".to_string(),
                            n => format!("Exit code {n}"),
                        },
                        if code == 0 { 1 } else { 3 },
                    )
                } else if r["error"].is_string() {
                    (String::new(), 3)
                } else {
                    ("Running…".to_string(), 4)
                };
                row(vec![
                    t(format!("kubectl {}", s(r, "command"))).sub(if r["input"] == true { " · with input" } else { "" }),
                    t(s(res, "output")),
                    t(status).tone(tone),
                    t(if r["error"].is_string() {
                        s(r, "error")
                    } else if res["truncated"] == true {
                        "Output cut at 1 MiB".into()
                    } else {
                        String::new()
                    })
                    .tone(if r["error"].is_string() { 3 } else { 4 }),
                ])
            })
            .collect(),
    );
    k.columns = model(vec![
        c.cmd.clone().into(),
        c.stdin.clone().into(),
        if c.with_input { "1" } else { "" }.into(),
        if c.busy { "1" } else { "" }.into(),
        c.cmd_gen.to_string().into(),
    ]);
    let cx = context_name(&name);
    let mut home = sec("kubeconfig", 9, "kubectl on Your Computer");
    let mut copy = act("copy", "Copy", false);
    copy.lead = COPY.into();
    let mut down = act("download", "Download", false);
    down.lead = DOWNLOAD.into();
    home.actions = model(vec![copy, down]);
    home.rows = model(vec![
        row(vec![t("1. Create an API key under Security, with the role you want kubectl to have. Requests run with your role in this cluster, never more.")]),
        row(vec![t("2. Save this kubeconfig and replace PASTE_YOUR_WEMANAGEIT_API_KEY with the key.")]),
        row(vec![t(format!("3. Run kubectl --kubeconfig {cx}.kubeconfig get pods. Writes are checked against this cluster's rules and policies and recorded in the audit trail."))]),
    ]);
    home.note = super::dialogs::origin_kubeconfig(&v.id(), &name).into();
    vec![one(k), one(home)]
}

// Access

fn access(v: &View, c: &Choice, now: i64) -> Vec<KBand> {
    let a = v.get("/access");
    let me = &a["me"];
    let admin = v.can("manage", "");
    let grants: Vec<String> = list(&me["grants"])
        .iter()
        .map(|g| {
            let nss = strs(&g["namespaces"]);
            format!(
                "{} {} ({})",
                role_label(&s(g, "role")),
                if nss.is_empty() { "everywhere".into() } else { format!("in {}", nss.join(", ")) },
                s(g, "source")
            )
        })
        .collect();
    let cluster = strs(&me["cluster"]);
    let per: Vec<(String, Vec<String>)> = me["namespaces"].as_object().into_iter().flatten().map(|(k, x)| (k.clone(), strs(x))).collect();
    let can = if !cluster.is_empty() && per.iter().all(|(_, x)| *x == cluster) {
        format!("{} in every namespace", cluster.join(", "))
    } else if per.is_empty() {
        "Nothing".into()
    } else {
        per.iter().map(|(n, x)| format!("{n}: {}", x.join(", "))).collect::<Vec<_>>().join(" · ")
    };
    let you = facts(
        "you",
        "Your Access",
        vec![
            fact(
                "Role",
                if me["admin"] == true {
                    "Cluster administrator (instance administrator)".into()
                } else if !s(me, "role").is_empty() {
                    format!("{} across the cluster", role_label(&s(me, "role")))
                } else {
                    "By namespace".into()
                },
            ),
            fact("From", if me["admin"] == true { "Your instance role".into() } else { grants.join("; ") }),
            fact("What you can do", can),
        ],
        3,
        300.0,
    );
    let mut bands = vec![one(you)];
    if admin {
        let st = &a["settings"];
        let d = c.drafts.get("accessSettings").cloned().unwrap_or_else(|| st.clone());
        let mut k = sec("accessSettings", 7, "Access Settings");
        k.meta = format!("changed {}", crate::infra::ago(&s(st, "updatedAt"), now)).into();
        let mut bind = switch(
            "Keep role bindings in the cluster in step",
            if v.agent() {
                "Clusters connected through an agent are read-only."
            } else {
                "Applies the wemanageit ClusterRoles and bindings whenever access changes, so requests made for people (the API proxy and kubectl shell) are limited by the cluster too."
            },
            d["bindings"] == true,
        );
        bind.off = v.agent();
        k.rows = model(vec![
            switch(
                "Restricted cluster",
                "Only cluster administrators, access entries and Server permissions reach the cluster. Off: operators act as operators and viewers as helpdesk across the cluster.",
                d["restricted"] == true,
            ),
            switch("Keep the default namespace to administrators", "Nobody below cluster administrator can see or use the default namespace.", d["defaultNamespaceAdminOnly"] == true),
            switch("Let users and operators read Secret values", "Off: only cluster administrators see values; everyone else sees key names.", d["showSecrets"] == true),
            bind,
        ]);
        let mut save = act("save", "Save Settings", false);
        save.off = !c.drafts.contains_key("accessSettings");
        k.buttons = model(vec![save]);
        bands.push(one(k));
        let entries = list(&a["entries"]);
        let mut k = sec("entries", 0, "Access Entries");
        k.meta = entries.len().to_string().into();
        k.actions = model(vec![plus(act("give", "Give Access", false))]);
        if entries.is_empty() {
            k.note = format!(
                "No entries. {}",
                if st["restricted"] == true {
                    "Only administrators and people with Server permissions reach this cluster."
                } else {
                    "People reach this cluster through their instance role."
                }
            )
            .into();
        }
        let rows = entries
            .iter()
            .map(|e| {
                let nss = strs(&e["namespaces"]);
                menu_row(
                    vec![
                        t(s(e, "name")).sub(format!(
                            "{} · added by {}",
                            if s(e, "principal").starts_with("group:") { "Group" } else { "Person" },
                            if s(e, "createdBy").is_empty() { "unknown".into() } else { s(e, "createdBy") }
                        )),
                        t(role_label(&s(e, "role"))),
                        t(if nss.is_empty() { "Whole cluster".into() } else { nss.join(", ") }),
                        t(if s(e, "expiresAt").is_empty() { "Never".into() } else { crate::infra::ago(&s(e, "expiresAt"), now) }),
                    ],
                    &[("Remove Access", true, false)],
                )
            })
            .collect();
        super::keep_rows("entries", entries);
        bands.push(one(table(k, &["Person or group", "Role", "Namespaces", "Expires"], &[2.6, 1.8, 2.0, 1.4], rows)));
        let mut k = sec("bindings", 5, "Cluster Role Bindings");
        let plan = &c.plan;
        k.actions = model(vec![act("preview", if plan.is_object() { "Preview Again" } else { "Preview" }, false)]);
        k.note = "Each role is a ClusterRole, wemanageit:<role>. Requests made for a person impersonate wemanageit:<username> with groups that these bindings grant, so the cluster enforces the same roles and namespaces.".into();
        if plan.is_object() {
            let binds = list(&plan["bindings"]);
            let rows = binds
                .iter()
                .map(|b| {
                    row(vec![
                        t(s(b, "name")).mono().sub(s(b, "kind")),
                        t(if s(b, "namespace").is_empty() { "Whole cluster".into() } else { s(b, "namespace") }),
                        t(list(&b["subjects"]).first().map(|x| s(x, "name")).unwrap_or_default()).mono(),
                    ])
                })
                .collect();
            k = table(k, &["Binding", "Where", "Group"], &[3.0, 2.0, 2.0], rows);
            let stale = strs(&plan["stale"]);
            k.footer = format!(
                "{} ClusterRoles, {} bindings. {}{}",
                plan["clusterRoles"].as_array().map_or(0, Vec::len),
                binds.len(),
                if stale.is_empty() {
                    "Nothing stale to remove.".to_string()
                } else {
                    format!("Applying removes {} stale: {}.", stale.len(), stale.join(", "))
                },
                if c.run.is_empty() { String::new() } else { format!(" {}", c.run) }
            )
            .into();
            let mut apply = act("apply", "Apply to the Cluster", false);
            apply.off = v.agent();
            k.buttons = model(vec![apply]);
        }
        bands.push(one(k));
    }
    let mut k = sec("roles", 5, "Roles");
    k.rows = model(list(&a["roles"]).iter().map(|r| row(vec![t(role_label(&s(r, "name"))).bold().sub(role_about(&s(r, "name")))])).collect());
    bands.push(one(k));
    bands
}

// Volume Protection

fn protection(v: &View, c: &Choice, now: i64) -> Vec<KBand> {
    let _ = now;
    let plans = list(v.get("/protection"));
    let mut head = sec("protectHead", 11, "Volume Protection");
    head.note = "CSI volume snapshots of a namespace's claims. Quiesce stops the deployments or stateful sets that write to them while the snapshots are taken, so the copies are consistent; crash takes them while running, which is not a verified application backup until a restore drill passes. Drills restore into an isolated namespace and run your check, such as starting the database on the restored files. Snapshots stay in this cluster.".into();
    let mut bands = vec![one(head)];
    if v.agent() {
        bands.push(one(notice("This cluster is connected through an agent, which is read-only. Connect it with credentials that may manage snapshots, claims, jobs and namespaces to protect its volumes.", 0)));
    }
    let mut rows = vec![];
    let mut keep = vec![];
    for p in &plans {
        let mut line = format!("{}: {} · {}", s(p, "namespace"), strs(&p["pvcs"]).join(", "), s(p, "mode"));
        let w = strs(&p["workloads"]);
        if !w.is_empty() {
            line += &format!(" (stops {})", w.join(", "));
        }
        line += &format!(" · keeps {}", s(p, "keep"));
        if p["verify"].is_object() {
            let cmd = strs(&p["verify"]["command"]);
            line += &format!(" · check: {} {}", s(&p["verify"], "image"), cmd.join(" "));
        }
        let verified = p["verified"] == true;
        let mut r = menu_row(
            vec![t(s(p, "name")).sub(if verified { "verified by a drill" } else { "not verified" }).tone(if verified { 1 } else { 2 }), t(line)],
            &[
                ("Snapshot Now", false, false),
                ("Run Restore Drill", false, false),
                ("Restore", false, c.restore.trim().is_empty()),
                ("Remove Plan", true, false),
            ],
        );
        r.on = true;
        rows.push(r);
        keep.push(p.clone());
        for run in list(&p["runs"]) {
            let st = s(&run, "status");
            let mut text = s(&run, "consistency");
            if s(&run, "kind") == "snapshot" {
                let snaps: Vec<String> = list(&run["snapshots"]).iter().map(|x| format!("{} {}", s(x, "pvc"), s(x, "restoreSize"))).collect();
                if !snaps.is_empty() {
                    text += &format!(" · {}", snaps.join(", "));
                }
            }
            let mut rr = row(vec![
                t(format!("{} {st}", s(&run, "kind"))).tone(match st.as_str() {
                    "succeeded" => 1,
                    "failed" => 3,
                    "running" => 2,
                    _ => 4,
                }),
                t(format!("{text} · {}", s(&run, "requestedBy"))),
                t(crate::rows::short_time(&s(&run, "createdAt"))),
            ]);
            if !s(&run, "jobId").is_empty() {
                rr.menu = model(vec![crate::KMenu { label: "Execution".into(), danger: false, off: false }]);
            }
            rr.kind = 1;
            rows.push(rr);
            keep.push(run.clone());
        }
    }
    super::keep_rows("plans", keep);
    let mut cards = sec("plans", 8, "");
    cards.rows = model(rows);
    bands.push(one(cards));
    if !v.agent() {
        let d = c.drafts.get("newPlan").cloned().unwrap_or_else(|| json!({"mode": "quiesce", "keep": "7"}));
        let nss = v.namespaces();
        let mut k = sec("newPlan", 7, "New Protection Plan");
        let quiesce = s(&d, "mode") != "crash";
        let mut rows = vec![
            input("Plan name", &s(&d, "name"), "", ""),
            choose("Namespace", &nss, nss.iter().position(|n| *n == s(&d, "namespace")).unwrap_or(0), ""),
            input("Claims", &s(&d, "pvcs"), "", "Persistent volume claim names."),
            choose("Consistency", &["Quiesce: stop the writers".into(), "Crash: while running".into()], usize::from(!quiesce), ""),
        ];
        if quiesce {
            rows.push(input("Writers to stop", &s(&d, "workloads"), "", "deployment/NAME or statefulset/NAME; scaled to 0 and back."));
        }
        rows.extend([
            input("Snapshot class", &s(&d, "snapshotClass"), "", "Optional; the default class otherwise."),
            input("Keep snapshot sets", &s(&d, "keep"), "", ""),
            input("Drill check image", &s(&d, "image"), "", "Optional, such as postgres:16. Claims are mounted at /restore/<claim>."),
            input("Drill check command", &s(&d, "command"), "", "Run with sh -c."),
        ]);
        k.rows = model(rows);
        k.widths = pairs(&k, &[]);
        k.buttons = model(vec![act("save", "Save Plan", false)]);
        bands.push(one(k));
    }
    bands
}

// What the page's controls do.

/// A row's or a heading's button, a link or a menu entry.
pub fn on_act(app: &App, sid: &str, id: &str, r: i32, item: i32) {
    let v = view();
    let x = row_of(sid, r);
    let label = |r: i32, item: i32| -> String {
        use slint::Model;
        let Some(ui) = app.ui.upgrade() else { return String::new() };
        let st = slint::ComponentHandle::global::<crate::AppState>(&ui);
        st.get_kube_bands()
            .iter()
            .flat_map(|b| [b.a, b.b])
            .find(|k| k.id == sid)
            .and_then(|k| k.rows.row_data(r.max(0) as usize))
            .and_then(|row| row.menu.row_data(item.max(0) as usize))
            .map(|m| m.label.to_string())
            .unwrap_or_default()
    };
    match (sid, id) {
        ("shell", "run") => app.kube_shell_run(),
        ("shell", "recall") => app.kube_shell_recall(item),
        ("shell", "clear") => {
            set_choice(|c| {
                c.shell.clear();
                c.recall = None;
            });
            app.redraw_kube();
        }
        ("shell", "toggle") => {
            set_choice(|c| c.with_input = !c.with_input);
            app.redraw_kube();
        }
        (_, "toggle") => super::dialogs::toggle(app, &v, sid, r),
        ("nschips", "link") => {
            let ns = v.namespaces().get(r.max(0) as usize).cloned().unwrap_or_default();
            open_tab(app, "workloads", &ns, "");
        }
        ("apps", "link") => {
            let st = s(&x, "state");
            open_tab(app, "workloads", &s(&x, "namespace"), if st == "healthy" { "" } else { &st });
        }
        ("ns", "link") => open_tab(app, "workloads", &s(&x, "name"), ""),
        ("mnodes", "link") => {
            set_choice(|c| c.scope = ("node".into(), s(&x, "name")));
            app.kube_reload();
        }
        ("mns", "link") => {
            set_choice(|c| c.scope = ("namespace".into(), s(&x, "name")));
            app.kube_reload();
        }
        ("usage", "whole") => {
            set_choice(|c| c.scope = (String::new(), String::new()));
            app.kube_reload();
        }
        ("workloads", "link") => super::dialogs::open_workload(app, &v, &x),
        ("pods", "link") => super::dialogs::open_pod(app, &v, &s(&x, "name"), &choice().ns),
        ("kubectl", "bindings") => open_tab(app, "access", "", ""),
        _ => {
            let what = if id == "menu" { label(r, item) } else { id.to_string() };
            super::dialogs::act(app, &v, sid, &what, &x);
        }
    }
}

fn open_tab(app: &App, tab: &str, ns: &str, state: &str) {
    set_choice(|c| {
        c.tab = super::TABS.iter().position(|t| t.0 == tab).unwrap_or(0);
        c.ns = ns.to_string();
        c.state = state.to_string();
        c.notice.clear();
        c.problem.clear();
    });
    app.kube_reload();
}

/// A choice in a heading or a settings row.
pub fn on_pick(app: &App, sid: &str, id: &str, i: i32) {
    match (sid, id) {
        ("workloads", "state") => {
            let st = ["", "failing", "progressing", "healthy", "idle"].get(i.max(0) as usize).copied().unwrap_or("");
            set_choice(|c| c.state = st.into());
            app.redraw_kube();
        }
        ("usage", "range") => {
            set_choice(|c| c.range = i.max(0) as usize);
            app.kube_reload();
        }
        _ => {
            let r = id.strip_prefix("row-").and_then(|x| x.parse::<i32>().ok()).unwrap_or(-1);
            super::dialogs::choose(app, &view(), sid, r, i);
        }
    }
}

/// Typing in a settings row.
/// Lucide's trash-2, copy and download, before Clear, Copy and Download.
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2 M10 11v6 M14 11v6";
const COPY: &str = "M10 8h10a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H10a2 2 0 0 1-2-2V10a2 2 0 0 1 2-2z M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2";
const DOWNLOAD: &str = "M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4 M7 10l5 5 5-5 M12 15V3";

pub fn on_edit(app: &App, sid: &str, r: i32, text: &str) {
    if sid == "shell" {
        // Typing does not redraw; the field keeps its own text.
        set_choice(|c| if r == 0 { c.cmd = text.to_string() } else { c.stdin = text.to_string() });
        return;
    }
    super::dialogs::typed(app, &view(), sid, r, text);
}
