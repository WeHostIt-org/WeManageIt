//! The cluster page's forms and actions, as the web's dialogs. Create and
//! change forms are native; the YAML editor, the application and chart
//! forms, Deploy From Git with its change preview, kubectl and webhook
//! secrets open the web page, and so does every permanent delete.

use std::sync::Mutex;

use serde_json::{json, Value};

use super::tabs::LEVELS;
use super::{choice, s, set_choice, strs, View};
use crate::forms::{Field, Form, Kind};
use crate::{App, MonChart, MonLine, MonText};

static ORIGIN: Mutex<String> = Mutex::new(String::new());

pub fn set_origin(o: &str) {
    if let Ok(mut x) = ORIGIN.lock() {
        *x = o.trim_end_matches('/').to_string();
    }
}

fn origin() -> String {
    ORIGIN.lock().map(|x| x.clone()).unwrap_or_default()
}

pub fn origin_kubeconfig(env: &str, name: &str) -> String {
    let o = origin();
    super::tabs::kubeconfig(if o.is_empty() { "https://wemanageit.example.com" } else { &o }, env, name)
}

fn base(v: &View) -> String {
    format!("/api/environments/{}/kubernetes", crate::search::encode(&v.id()))
}

fn enc(x: &str) -> String {
    crate::search::encode(x)
}

fn note(key: &'static str, label: &str, hint: &str) -> Field {
    let mut f = Field::new(key, label, Kind::Note);
    f.hint = hint.into();
    f
}

fn opts(list: &[&str]) -> Vec<(String, String)> {
    list.iter().map(|x| (x.to_string(), x.to_string())).collect()
}

fn pairs(list: &[(&str, &str)]) -> Vec<(String, String)> {
    list.iter().map(|(a, b)| (a.to_string(), b.to_string())).collect()
}

fn select(key: &'static str, label: &str, o: Vec<(String, String)>, value: &str) -> Field {
    let mut f = Field::new(key, label, Kind::Select(o));
    f.choose(value);
    f
}

fn check(key: &'static str, label: &str, hint: &str, on: bool) -> Field {
    let mut f = Field::new(key, label, Kind::Check);
    f.hint = hint.into();
    f.on = on;
    f
}

fn checks(key: &'static str, label: &str, o: Vec<(String, String)>, on: &[String]) -> Field {
    let mut f = Field::new(key, label, Kind::Checks(o.clone()));
    f.picked = o.iter().map(|(v, _)| on.contains(v)).collect();
    f
}

fn picked(f: &Form, label: &str) -> Vec<String> {
    match f.get(label) {
        Some(x) => match &x.kind {
            Kind::Checks(o) => o.iter().zip(&x.picked).filter(|(_, p)| **p).map(|(o, _)| o.0.clone()).collect(),
            _ => vec![],
        },
        None => vec![],
    }
}

fn val(f: &Form, label: &str) -> String {
    f.get(label).map(|x| x.value.trim().to_string()).unwrap_or_default()
}

fn chosen(f: &Form, label: &str) -> String {
    f.get(label).map(|x| x.choice().to_string()).unwrap_or_default()
}

fn on(f: &Form, label: &str) -> bool {
    f.get(label).is_some_and(|x| x.on)
}

/// key=value lines as a map.
fn labels(text: &str) -> Value {
    let mut m = serde_json::Map::new();
    for l in text.lines() {
        if let Some((k, x)) = l.split_once('=') {
            if !k.trim().is_empty() {
                m.insert(k.trim().into(), json!(x.trim()));
            }
        }
    }
    Value::Object(m)
}

fn reload(app: &App) {
    app.kube_reload();
}

/// A table field for a dialog.
fn table(key: &'static str, head: &[&str], rows: Vec<Vec<String>>, mono: u32) -> Field {
    let mut t = Field::new(key, "", Kind::Note);
    t.table_head = head.iter().map(|h| h.to_string()).collect();
    t.table = rows;
    t.rows = mono;
    t
}

fn fact_line(label: &str, value: &str) -> Field {
    Field::line("", &[(label, 4), (value, 0)])
}

/// The usage chart in the web's frame: CPU and Memory as a share of the
/// cluster, or cores and MiB when no maximum is known.
pub fn usage_chart(m: &Value, range: usize, now: i64) -> MonChart {
    const W: f64 = 862.0;
    const LEFT: f64 = 56.0;
    const RIGHT: f64 = 120.0;
    const TOP: f64 = 12.0;
    const PLOT: f64 = 176.0;
    let span = match super::range_word(range).0 {
        "6h" => 6 * 3600,
        "24h" => 86_400,
        "7d" => 7 * 86_400,
        _ => 3600,
    };
    let start = now - span;
    let cpu_max = m["cpuMax"].as_f64().unwrap_or(0.0);
    let mem_max = m["memoryMax"].as_f64().unwrap_or(0.0);
    let series = [("CPU", "cpu", cpu_max), ("Memory", "memory", mem_max)];
    let mut lines = vec![];
    let mut labels = vec![];
    let mut empty = true;
    for (slot, (name, key, max)) in series.iter().enumerate() {
        let pts: Vec<(f64, f64)> = m[*key]
            .as_array()
            .into_iter()
            .flatten()
            .filter_map(|p| {
                let at = crate::operations::secs(p["at"].as_str()?)?;
                // Only the chosen window, as the web's chart.
                if at < start || at > now {
                    return None;
                }
                let x = p["value"].as_f64()?;
                Some((at as f64, if *max > 0.0 { x / max * 100.0 } else { x }))
            })
            .collect();
        if pts.is_empty() {
            continue;
        }
        empty = false;
        let xy: Vec<(f64, f64)> = pts
            .iter()
            .map(|(at, p)| (LEFT + ((at - start as f64) / span as f64).clamp(0.0, 1.0) * (W - LEFT - RIGHT), TOP + (1.0 - p.clamp(0.0, 100.0) / 100.0) * PLOT))
            .collect();
        let d = xy.iter().enumerate().map(|(i, (x, y))| format!("{}{x:.1} {y:.1}", if i == 0 { "M" } else { " L" })).collect::<String>();
        lines.push(MonLine { commands: d.into(), slot: slot as i32 });
        if let Some((x, y)) = xy.last() {
            labels.push(MonText { x: ((x + 8.0) / W) as f32, y: (y + 4.0) as f32, text: (*name).into(), slot: slot as i32 });
        }
    }
    let ticks = (0..4)
        .map(|i| {
            let at = start + (span as f64 * (i as f64 + 0.5) / 4.0) as i64;
            let x = LEFT + (at - start) as f64 / span as f64 * (W - LEFT - RIGHT);
            let iso = crate::infra::iso(at);
            let text = if span > 86_400 { iso.get(5..10).unwrap_or("").to_string() } else { iso.get(11..16).unwrap_or("").to_string() };
            MonText { x: (x / W) as f32, y: 214.0, text: text.into(), slot: 0 }
        })
        .collect::<Vec<_>>();
    MonChart {
        title: "".into(),
        lines: super::model(lines),
        labels: super::model(labels),
        ticks: super::model(ticks),
        right: (RIGHT / W) as f32,
        empty,
        ..Default::default()
    }
}

// Settings panels edited in place.

/// The draft a settings panel shows, from what the cluster has.
fn draft(v: &View, sid: &str) -> Value {
    if let Some(d) = choice().drafts.get(sid) {
        return d.clone();
    }
    let st = v.settings().clone();
    match sid {
        "codeonly" => st["codeOnly"].clone(),
        "prom" => {
            let p = &v.get("/resources")["prometheus"];
            json!({"url": s(p, "url"), "token": "", "ca": s(p, "ca")})
        }
        "capacity" => {
            let l = v.get("/namespaces")["capacity"]["limit"].as_f64().unwrap_or(0.0);
            json!({"limit": if l > 0.0 { format!("{}", (l * 100.0).round()) } else { String::new() }})
        }
        "newPlan" => json!({"mode": "quiesce", "keep": "7", "namespace": v.namespaces().first().cloned().unwrap_or_default()}),
        _ => st,
    }
}

fn keep_draft(app: &App, sid: &str, d: Value) {
    set_choice(|c| {
        c.drafts.insert(sid.to_string(), d);
    });
    app.redraw_kube();
}

/// What each row of a settings panel stands for.
fn row_key(v: &View, sid: &str, r: i32) -> String {
    let d = draft(v, sid);
    let r = r.max(0) as usize;
    let keys: Vec<String> = match sid {
        "prom" => vec!["url".into(), "token".into(), "ca".into()],
        "capacity" => vec!["limit".into()],
        "accessSettings" => ["restricted", "defaultNamespaceAdminOnly", "showSecrets", "bindings"].map(String::from).to_vec(),
        "admission" => ["podSecurity", "requireLimits", "blockLatest", "registries"].map(String::from).to_vec(),
        "netRules" => {
            let mut k = ["blockLoadBalancers", "blockNodePorts", "ingressAdminOnly", "_"].map(String::from).to_vec();
            k.extend(v.get("/ingressclasses").as_array().into_iter().flatten().map(|c| format!("class:{}", s(c, "name"))));
            k.push("_".into());
            k.extend(v.namespaces().into_iter().map(|n| format!("ns:{n}")));
            k
        }
        "codeonly" => {
            let mut k = vec!["enabled".to_string()];
            if d["enabled"] == true {
                k.push("_".into());
                k.extend(v.namespaces().into_iter().map(|n| format!("ns:{n}")));
                k.extend(["editor", "urls", "templates", "admins"].map(String::from));
            }
            k
        }
        "newPlan" => {
            let mut k = ["name", "namespace", "pvcs", "mode"].map(String::from).to_vec();
            if s(&d, "mode") != "crash" {
                k.push("workloads".into());
            }
            k.extend(["snapshotClass", "keep", "image", "command"].map(String::from));
            k
        }
        _ => vec![],
    };
    keys.get(r).cloned().unwrap_or_default()
}

fn toggle_in(list: &Value, item: &str) -> Value {
    let mut l = strs(list);
    if let Some(i) = l.iter().position(|x| x == item) {
        l.remove(i);
    } else {
        l.push(item.to_string());
    }
    json!(l)
}

pub fn toggle(app: &App, v: &View, sid: &str, r: i32) {
    let key = row_key(v, sid, r);
    let mut d = draft(v, sid);
    if let Some(class) = key.strip_prefix("class:") {
        d["ingressClasses"] = toggle_in(&d["ingressClasses"], class);
    } else if let Some(ns) = key.strip_prefix("ns:") {
        d["namespaces"] = toggle_in(&d["namespaces"], ns);
    } else if !key.is_empty() && key != "_" {
        d[&key] = json!(d[&key] != true);
    }
    keep_draft(app, sid, d);
}

pub fn choose(app: &App, v: &View, sid: &str, r: i32, i: i32) {
    let key = row_key(v, sid, r);
    let mut d = draft(v, sid);
    let i = i.max(0) as usize;
    if let Some(ns) = key.strip_prefix("ns:") {
        // As the cluster allows, not available, or only chosen classes.
        let m = d["ingressNamespaces"].as_object_mut().map(std::mem::take).unwrap_or_default();
        let mut m = m;
        match i {
            0 => {
                m.remove(ns);
            }
            1 => {
                m.insert(ns.to_string(), json!([]));
            }
            _ => {
                m.insert(ns.to_string(), json!(strs(&d["ingressClasses"])));
            }
        }
        d["ingressNamespaces"] = Value::Object(m);
    } else {
        match key.as_str() {
            "podSecurity" => d[&key] = json!(LEVELS[i.min(3)]),
            "namespace" => d[&key] = json!(v.namespaces().get(i).cloned().unwrap_or_default()),
            "mode" => d[&key] = json!(if i == 1 { "crash" } else { "quiesce" }),
            _ => return,
        }
    }
    keep_draft(app, sid, d);
}

pub fn typed(app: &App, v: &View, sid: &str, r: i32, text: &str) {
    if sid == "plans" {
        set_choice(|c| c.restore = text.to_string());
        app.redraw_kube();
        return;
    }
    let key = row_key(v, sid, r);
    if key.is_empty() {
        return;
    }
    let mut d = draft(v, sid);
    d[&key] = if key == "registries" { json!(text.lines().map(str::trim).filter(|l| !l.is_empty()).collect::<Vec<_>>()) } else { json!(text) };
    // Typing does not redraw the box being typed in.
    set_choice(|c| {
        c.drafts.insert(sid.to_string(), d);
    });
    if matches!(sid, "admission" | "codeonly" | "accessSettings" | "prom") {
        app.redraw_kube();
    }
}

/// Save on a settings panel.
fn save(app: &App, v: &View, sid: &str) {
    let d = draft(v, sid);
    let b = base(v);
    let st = v.settings().clone();
    let merged = |extra: Value| {
        let mut x = st.clone();
        if let (Some(o), Some(e)) = (x.as_object_mut(), extra.as_object()) {
            for (k, val) in e {
                o.insert(k.clone(), val.clone());
            }
        }
        x
    };
    match sid {
        "prom" => app.kube_call(
            "PUT",
            format!("{b}/prometheus"),
            Some(json!({"url": s(&d, "url"), "token": s(&d, "token"), "ca": s(&d, "ca")})),
            Some("Saved.".into()),
        ),
        "capacity" => {
            let n = s(&d, "limit").trim().parse::<f64>().unwrap_or(0.0);
            app.kube_call("PUT", format!("{b}/settings"), Some(merged(json!({"overcommitLimit": n / 100.0}))), Some("Saved.".into()));
        }
        "accessSettings" | "netRules" | "admission" => app.kube_call("PUT", format!("{b}/settings"), Some(merged(d)), Some("Saved".into())),
        "codeonly" => app.kube_call("PUT", format!("{b}/settings"), Some(merged(json!({"codeOnly": d}))), Some("Saved.".into())),
        "newPlan" => {
            let split = |x: &str| -> Vec<String> { x.split(|c: char| c.is_whitespace() || c == ',').filter(|y| !y.is_empty()).map(String::from).collect() };
            let quiesce = s(&d, "mode") != "crash";
            let image = s(&d, "image");
            let body = json!({
                "name": s(&d, "name"), "namespace": s(&d, "namespace"), "pvcs": split(&s(&d, "pvcs")), "mode": if quiesce { "quiesce" } else { "crash" },
                "workloads": if quiesce { split(&s(&d, "workloads")) } else { vec![] }, "snapshotClass": s(&d, "snapshotClass"),
                "keep": s(&d, "keep").parse::<i64>().unwrap_or(7),
                "verify": if image.is_empty() { Value::Null } else { json!({"image": image, "command": ["sh", "-c", s(&d, "command")], "timeoutSeconds": 600}) },
            });
            app.kube_call("POST", format!("{b}/protection"), Some(body), Some("Plan saved.".into()));
        }
        _ => {}
    }
}

// Pages the web keeps.

fn web(app: &App, hash: &str) {
    app.open_browser(&format!("/#{hash}"));
}

fn cluster_page(app: &App) {
    web(app, "Kubernetes");
}

pub fn open_workload(app: &App, v: &View, x: &Value) {
    web(app, &format!("workload/{}/{}/{}/{}/overview", enc(&v.id()), enc(&s(x, "namespace")), enc(&s(x, "kind")), enc(&s(x, "name"))));
}

pub fn open_pod(app: &App, v: &View, name: &str, ns: &str) {
    web(app, &format!("pod/{}/{}/{}/overview", enc(&v.id()), enc(ns), enc(name)));
}

/// Reads a path, then opens what `then` makes of it.
fn read_then(app: &App, path: String, then: fn(&App, Value)) {
    let Some(client) = app.client() else {
        then(app, Value::Null);
        return;
    };
    app.rt.spawn(async move {
        let r = client.call("GET", &path, &[], None).await;
        crate::on_ui(move |app, _| match r {
            Ok(x) => then(app, x),
            Err(e) => {
                set_choice(|c| c.problem = e.to_string());
                app.redraw_kube();
            }
        });
    });
}

/// Every button, link and menu entry the page does not handle itself.
pub fn act(app: &App, v: &View, sid: &str, what: &str, x: &Value) {
    let b = base(v);
    let ns = s(x, "namespace");
    let name = s(x, "name");
    match (sid, what) {
        (_, "save") => save(app, v, sid),
        ("platform", _) => app.open_form(upgrade_form(v, "")),
        ("pools", "Upgrade") => app.open_form(upgrade_form(v, &name)),
        ("nodes", "Cordon") | ("nodes", "Uncordon") => app.kube_call("POST", format!("{b}/nodes/{}/{}", enc(&name), what.to_lowercase()), None, None),
        ("nodes", "Drain") => app.open_form(drain_form(v, &name)),
        ("ns", "Open Workloads") => {
            set_choice(|c| {
                c.tab = 6;
                c.ns = name.clone();
            });
            app.kube_reload();
        }
        ("ns", "create") => app.open_form(namespace_form(v, None)),
        ("ns", "Quota and defaults") => app.open_form(namespace_form(v, Some(x))),
        ("ns", "Who may use it") => app.open_form(who_form(v, x)),
        ("applications", "Open") | ("applications", "link") => {
            if x["stack"].is_string() && x["kind"].is_null() {
                return;
            }
            set_choice(|c| c.plan = x.clone());
            read_then(app, format!("{b}/namespaces/{}/applications/{}", enc(&ns), enc(&name)), |app, d| {
                let x = choice().plan;
                app.open_form(app_form(&super::view(), &x, &d));
            });
        }
        ("applications", "Restart") => app.kube_call(
            "POST",
            format!("{b}/namespaces/{}/workloads/{}/{}/restart", enc(&ns), enc(&s(x, "kind")), enc(&name)),
            None,
            Some(format!("Restarting {name}: new pods replace the old ones one by one.")),
        ),
        ("applications", "Scale") => app.open_form(scale_form(v, x)),
        ("applications", "yaml") | ("applications", "create") | ("applications", "Change") | ("applications", "Edit YAML") => cluster_page(app),
        ("releases", "link") | ("helmReleases", "link") | ("helmReleases", "Open") => {
            set_choice(|c| c.plan = x.clone());
            read_then(app, format!("{b}/namespaces/{}/helm/releases/{}", enc(&ns), enc(&name)), |app, d| {
                app.open_form(release_form(&choice().plan, &d, crate::operations::now()));
            });
        }
        ("helmReleases", "Check Against Its Source") => {
            set_choice(|c| c.plan = x.clone());
            read_then(app, format!("{b}/namespaces/{}/helm/releases/{}/drift", enc(&ns), enc(&name)), |app, d| {
                app.open_form(drift_form(&choice().plan, &d, crate::operations::now()));
            });
        }
        ("helmReleases", "Follow and Keep in Step") => {
            set_choice(|c| c.plan = x.clone());
            read_then(app, format!("{b}/namespaces/{}/helm/releases/{}", enc(&ns), enc(&name)), |app, d| {
                app.open_form(source_form(&super::view(), &choice().plan, &d));
            });
        }
        ("helmReleases", "install") | ("helmReleases", "Upgrade") | ("helmReleases", "Webhook") => cluster_page(app),
        ("repos", "add") => app.open_form(repo_form(None)),
        ("repos", "Change") => app.open_form(repo_form(Some(x))),
        ("gitops", "Last Sync") => app.open_form(last_sync_form(x)),
        ("gitops", "Sync Now") => {
            let id = s(x, "id");
            app.kube_call("POST", format!("{b}/gitops/{}/sync", enc(&id)), None, Some(format!("{name}: synced.")));
        }
        ("gitops", _) if what != "Remove" => cluster_page(app),
        ("services", "create") => app.open_form(service_form(v, None)),
        ("services", "Change") => {
            set_choice(|c| c.plan = x.clone());
            read_then(app, format!("{b}/namespaces/{}/services/{}", enc(&ns), enc(&name)), |app, d| {
                app.open_form(service_form(&super::view(), Some(&d)));
            });
        }
        ("ingresses", "create") => app.open_form(ingress_form(v, None)),
        ("ingresses", "Change") => {
            read_then(app, format!("{b}/namespaces/{}/ingresses/{}", enc(&ns), enc(&name)), |app, d| {
                app.open_form(ingress_form(&super::view(), Some(&d)));
            });
        }
        ("services", "Edit YAML") | ("ingresses", "Edit YAML") => cluster_page(app),
        ("configmaps", "link") | ("configmaps", "Open") | ("secrets", "link") | ("secrets", "Open") => {
            let kind = if sid == "secrets" { "secrets" } else { "configmaps" };
            set_choice(|c| c.plan = json!({"kind": kind}));
            read_then(app, format!("{b}/namespaces/{}/{kind}/{}", enc(&ns), enc(&name)), |app, d| {
                let kind = s(&choice().plan, "kind");
                app.open_form(config_form(&super::view(), &kind, &d, crate::operations::now()));
            });
        }
        ("configmaps", "create") => app.open_form(new_config_form(v, "ConfigMap")),
        ("secrets", "create") => app.open_form(new_config_form(v, "Secret")),
        ("configmaps", "yaml") | ("secrets", "yaml") => cluster_page(app),
        ("classes", "Rules") => app.open_form(class_form(v, x)),
        ("claims", "create") => app.open_form(claim_form(v)),
        ("claims", "Resize") => app.open_form(resize_form(v, x)),
        ("claims", "Attach to a Workload") => app.open_form(attach_form(v, x, true)),
        ("claims", "Detach From a Workload") => app.open_form(attach_form(v, x, false)),
        ("podsec", "Set Levels") => app.open_form(levels_form(v, x)),
        ("policies", "add") => app.open_form(policy_form(v, None)),
        ("policies", "Edit") => app.open_form(policy_form(v, Some(x))),
        ("policies", "Switch Off") | ("policies", "Switch On") => {
            let mut p = x.clone();
            p["enabled"] = json!(what == "Switch On");
            app.kube_call("PUT", format!("{b}/policies/{}", enc(&s(x, "id"))), Some(p), None);
        }
        ("policies", "reconcile") => app.kube_call("POST", format!("{b}/policies/reconcile"), None, None),
        ("gatekeeper", "install") => app.kube_call("POST", format!("{b}/gatekeeper"), None, None),
        ("kubectl", "console") => cluster_page(app),
        ("kubeconfig", "copy") => {
            let text = origin_kubeconfig(&v.id(), &s(&v.env, "name"));
            let ok = arboard::Clipboard::new().and_then(|mut c| c.set_text(text)).is_ok();
            set_choice(|c| c.notice = if ok { "Copied".into() } else { String::new() });
            app.redraw_kube();
        }
        ("kubeconfig", "download") => {
            let file = format!("{}.kubeconfig", super::tabs::context_name(&s(&v.env, "name")));
            let dir = std::env::var("USERPROFILE").map(|h| std::path::PathBuf::from(h).join("Downloads")).unwrap_or_default();
            let ok = std::fs::write(dir.join(&file), origin_kubeconfig(&v.id(), &s(&v.env, "name"))).is_ok();
            set_choice(|c| c.notice = if ok { format!("Saved {file} in Downloads.") } else { format!("Could not save {file}.") });
            app.redraw_kube();
        }
        ("entries", "give") => app.open_form(give_form(v)),
        ("bindings", "preview") => {
            read_then(app, format!("{b}/access/bindings"), |app, d| {
                set_choice(|c| {
                    c.plan = d;
                    c.run.clear();
                });
                app.redraw_kube();
            });
        }
        ("bindings", "apply") => {
            let Some(client) = app.client() else { return };
            let url = format!("{b}/access/sync");
            app.rt.spawn(async move {
                let r = client.call("POST", &url, &[], None).await;
                crate::on_ui(move |app, _| {
                    set_choice(|c| match r {
                        Ok(a) => c.run = format!("Applied {} objects, removed {}.", s(&a, "applied"), s(&a, "removed")),
                        Err(e) => c.problem = e.to_string(),
                    });
                    app.redraw_kube();
                });
            });
        }
        ("plans", "Snapshot Now") | ("plans", "Run Restore Drill") | ("plans", "Restore") => {
            let id = s(x, "id");
            let (path, body) = match what {
                "Snapshot Now" => ("snapshot", None),
                "Run Restore Drill" => ("drill", Some(json!({}))),
                _ => ("restore", Some(json!({"targetNamespace": choice().restore.trim()}))),
            };
            app.kube_call("POST", format!("/api/kubernetes-protection/{}/{path}", enc(&id)), body, Some("Started.".into()));
        }
        ("plans", "Execution") => app.open_browser(&format!("/#execution/{}", enc(&s(x, "jobId")))),
        // Permanent deletes stay the web's.
        _ => cluster_page(app),
    }
}

// Forms.

fn upgrade_form(v: &View, pool: &str) -> Form {
    let lc = v.get("/lifecycle");
    let mut versions = strs(&lc["upgrades"]);
    if !pool.is_empty() {
        versions.insert(0, s(lc, "version"));
    }
    let last = versions.last().cloned().unwrap_or_default();
    let field = select("version", "Version", versions.iter().map(|x| (x.clone(), x.clone())).collect(), &last).hint(if pool.is_empty() {
        "Upgrades go one minor version at a time. Upgrade node pools afterwards."
    } else {
        "Node pools can run up to the control plane's version. Nodes are replaced one by one."
    });
    let mut f = Form::new(
        "kube-upgrade",
        &if pool.is_empty() { "Upgrade the Control Plane".to_string() } else { format!("Upgrade Node Pool {pool}") },
        "POST",
        format!("{}/lifecycle/upgrade", base(v)),
        vec![field],
    );
    f.base = json!({"nodePool": pool});
    f.submit = "Start Upgrade".into();
    f.answer = Some(|a| Ok(s(a, "status")));
    f.saved = Some(reload);
    f
}

fn drain_form(v: &View, node: &str) -> Form {
    let mut f = Form::new("kube-drain", &format!("Drain {node}"), "POST", format!("{}/nodes/{}/drain", base(v), enc(node)), vec![]);
    f.intro = format!("New pods stop being scheduled on {node}, and its pods are evicted so they start elsewhere. PodDisruptionBudgets are respected; DaemonSet and static pods stay. Uncordon it when maintenance is done.");
    f.submit = "Drain Node".into();
    f.danger = true;
    f.data = json!({"node": node});
    f.stay = true;
    f.answer = Some(|a| {
        let n = |k: &str| a[k].as_array().map_or(0, Vec::len);
        Ok(format!("Evicted {} · Blocked {} · Stayed {}", n("evicted"), n("blocked"), n("skipped")))
    });
    f.saved = Some(|app| {
        let node = app.form.borrow().as_ref().map(|f| s(&f.data, "node")).unwrap_or_default();
        let notice = app.form.borrow().as_ref().map(|f| f.notice.clone()).unwrap_or_default();
        app.close_form();
        set_choice(|c| c.notice = format!("{node} Drained: {notice}"));
        app.kube_reload();
    });
    f
}

const QUOTA: [(&str, &str, &str); 8] = [
    ("cpu", "CPU requested", "4"),
    ("memory", "Memory requested", "8Gi"),
    ("limitsCpu", "CPU limits", "8"),
    ("limitsMemory", "Memory limits", "16Gi"),
    ("storage", "Storage claimed", "100Gi"),
    ("pods", "Pods", "50"),
    ("services", "Services", "20"),
    ("claims", "Volume claims", "10"),
];

const DEFAULTS: [(&str, &str, &str); 6] = [
    ("requestCpu", "Default CPU request", "100m"),
    ("requestMemory", "Default memory request", "128Mi"),
    ("limitCpu", "Default CPU limit", "500m"),
    ("limitMemory", "Default memory limit", "512Mi"),
    ("maxCpu", "Largest CPU per container", "2"),
    ("maxMemory", "Largest memory per container", "4Gi"),
];

fn quota_fields(n: Option<&Value>) -> Vec<Field> {
    let q = n.map(|x| x["quota"].clone()).unwrap_or(Value::Null);
    let d = n.map(|x| x["defaults"].clone()).unwrap_or(Value::Null);
    let mut out = vec![legend("Quota").hint("The most the namespace may use in total. Empty is unlimited.")];
    for (i, (k, l, p)) in QUOTA.iter().enumerate() {
        let mut x = Field::text("", l).placeholder(p).value(&match &q[*k] {
            Value::Number(n) if n.as_i64() == Some(0) => String::new(),
            other => s(&json!({"x": other}), "x"),
        });
        if i == 0 {
            x = x.hint("Cores, or millicores like 500m");
        }
        x.half = true;
        out.push(x);
    }
    out.push(legend("Container defaults").hint("What a container gets when its manifest names no requests or limits, and the most one container may ask for."));
    for (k, l, p) in DEFAULTS {
        let mut x = Field::text("", l).placeholder(p).value(&s(&d, k));
        x.half = true;
        out.push(x);
    }
    out
}

fn quota_body(f: &Form) -> (Value, Value) {
    let mut q = serde_json::Map::new();
    for (i, (k, l, _)) in QUOTA.iter().enumerate() {
        let x = val(f, l);
        q.insert(k.to_string(), if i >= 5 { json!(x.parse::<i64>().unwrap_or(0)) } else { json!(x) });
    }
    let mut d = serde_json::Map::new();
    for (k, l, _) in DEFAULTS {
        d.insert(k.into(), json!(val(f, l)));
    }
    (Value::Object(q), Value::Object(d))
}

/// People and groups: the select's choices, from the instance.
fn principals(v: &View) -> Vec<(String, String)> {
    let mut o = vec![(String::new(), "Choose…".to_string())];
    for g in v.get("@/iam/groups").as_array().into_iter().flatten() {
        o.push((format!("group:{}", s(g, "id")), format!("Groups · {}", s(g, "name"))));
    }
    for u in v.get("@/users").as_array().into_iter().flatten() {
        o.push((format!("user:{}", s(u, "id")), format!("People · {}", s(u, "username"))));
    }
    o
}

const ROLES: [(&str, &str); 3] = [("helpdesk", "Helpdesk"), ("operator", "Operator"), ("user", "User")];

fn access_row(v: &View, principal: &str, role: &str) -> Vec<Field> {
    line_of(
        vec![select("", "Person or group", principals(v), principal), select("", "Role", pairs(&ROLES), if role.is_empty() { "user" } else { role })],
        &[2.0, 1.0],
        "Remove this person or group",
    )
}

fn access_fields(v: &View, rows: &[(String, String)]) -> Vec<Field> {
    let mut out =
        vec![legend("Who may use it")
            .hint("People and groups with a role in this namespace only. Cluster administrators and cluster-wide roles reach it anyway.")];
    for (p, r) in rows {
        out.extend(access_row(v, p, r));
    }
    out.push(add_button("_add", "Add Person or Group"));
    out
}

fn access_body(f: &Form) -> Value {
    let mut out = vec![];
    for (i, x) in f.fields.iter().enumerate() {
        if x.label == "Person or group" && !x.choice().is_empty() {
            let role = f.fields.get(i + 1).map(|r| r.choice().to_string()).unwrap_or_default();
            out.push(json!({"principal": x.choice(), "role": role}));
        }
    }
    json!(out)
}

fn access_press(f: &mut Form, i: usize, _: usize) {
    if f.fields[i].key == "_add" {
        let v = super::view();
        f.fields.splice(i..i, access_row(&v, "", "user"));
    } else if f.fields[i].label == "Person or group" {
        f.fields.drain(i..(i + 2).min(f.fields.len()));
    }
}

fn namespace_form(v: &View, n: Option<&Value>) -> Form {
    let b = base(v);
    match n {
        None => {
            let mut fields = vec![
                Field::text("name", "Name").required().hint("Lower-case letters, digits and dashes, up to 63 characters.").valid(
                    |t| {
                        t.len() <= 63
                            && !t.is_empty()
                            && t.chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-')
                            && !t.starts_with('-')
                            && !t.ends_with('-')
                    },
                    "Use lower-case letters, digits and dashes.",
                ),
                Field::new("", "Labels", Kind::Multi).hint("One key=value per line. Optional."),
            ];
            fields[1].rows = 3;
            fields.extend(quota_fields(None));
            fields.extend(access_fields(v, &[]));
            let mut f = Form::new("kube-ns", "Create Namespace", "POST", format!("{b}/namespaces"), fields);
            f.wide = true;
            f.submit = "Create Namespace".into();
            f.press = access_press;
            f.shape = |f, body| {
                let (q, d) = quota_body(f);
                body["labels"] = labels(&val(f, "Labels"));
                body["quota"] = q;
                body["defaults"] = d;
                body["access"] = access_body(f);
            };
            f.answer = Some(|a| if s(a, "problem").is_empty() { Ok("Namespace created.".into()) } else { Err(s(a, "problem")) });
            f.saved = Some(reload);
            f
        }
        Some(n) => {
            let name = s(n, "name");
            let mut fields = vec![];
            let others: Vec<String> = n["quotas"].as_array().into_iter().flatten().map(|q| s(q, "name")).filter(|q| q != "wemanageit-quota").collect();
            if !others.is_empty() {
                fields.push(note("", "", &format!("Also limited by {}, set outside WeManageIt. The strictest quota wins.", others.join(", "))));
            }
            fields.extend(quota_fields(Some(n)));
            let mut f = Form::new("kube-quota", &format!("Quota and Defaults · {name}"), "PUT", format!("{b}/namespaces/{}/limits", enc(&name)), fields);
            f.wide = true;
            f.shape = |f, body| {
                let (q, d) = quota_body(f);
                body["quota"] = q;
                body["defaults"] = d;
            };
            f.saved = Some(reload);
            f
        }
    }
}

fn who_form(v: &View, n: &Value) -> Form {
    let name = s(n, "name");
    let entries = v.get("/access")["entries"].clone();
    let rows: Vec<(String, String)> = n["access"]
        .as_array()
        .into_iter()
        .flatten()
        .filter(|a| a["role"] != "admin")
        .filter_map(|a| entries.as_array()?.iter().find(|e| e["id"] == a["entry"]).map(|e| (s(e, "principal"), s(a, "role"))))
        .collect();
    let mut f = Form::new("kube-who", &format!("Who May Use {name}"), "PUT", format!("{}/namespaces/{}/access", base(v), enc(&name)), access_fields(v, &rows));
    f.submit = "Save Access".into();
    f.press = access_press;
    f.shape = |f, body| body["access"] = access_body(f);
    f.answer = Some(|a| if s(a, "problem").is_empty() { Ok("Saved.".into()) } else { Err(s(a, "problem")) });
    f.saved = Some(reload);
    f
}

fn give_form(v: &View) -> Form {
    let roles = [("helpdesk", "Helpdesk"), ("operator", "Operator"), ("user", "User"), ("admin", "Cluster administrator")];
    let mut fields = vec![
        select("principal", "Person or group", principals(v), "").required(),
        select("role", "Role", pairs(&roles), "user")
            .hint("Operator, plus deploying and changing applications, configuration, Services, claims and Ingresses."),
        Field::new("", "Where", Kind::Radio(pairs(&[("whole", "Whole cluster"), ("chosen", "Chosen namespaces")]))),
        {
            let mut x = checks("", "Namespaces", v.namespaces().iter().map(|n| (n.clone(), n.clone())).collect(), &[]);
            x.item = 7;
            x
        },
        Field::text("", "Expires").placeholder("YYYY-MM-DD HH:MM").hint("Optional. Access ends at this time."),
    ];
    fields[2].choose("chosen");
    let mut f = Form::new("kube-give", "Give Access to This Cluster", "POST", format!("{}/access", base(v)), fields);
    f.submit = "Give Access".into();
    f.adjust = |f| {
        let role = chosen(f, "Role");
        let about = match role.as_str() {
            "helpdesk" => "Reads everything in its namespaces, with logs. Changes nothing.",
            "operator" => "Helpdesk, plus commands in containers and day-2 operations: restart and scale.",
            "admin" => "Everything in the cluster: namespaces, quotas, access, settings and Secret values.",
            _ => "Operator, plus deploying and changing applications, configuration, Services, claims and Ingresses.",
        };
        let whole = chosen(f, "Where") == "whole";
        if let Some(x) = f.field("role") {
            x.hint = about.into();
        }
        if let Some(x) = f.field("Where") {
            x.hidden = role == "admin";
        }
        if let Some(x) = f.field("Namespaces") {
            x.hidden = role == "admin" || whole;
        }
    };
    f.ready =
        |f| !chosen(f, "Person or group").is_empty() && (chosen(f, "Role") == "admin" || chosen(f, "Where") == "whole" || !picked(f, "Namespaces").is_empty());
    f.shape = |f, body| {
        let wide = chosen(f, "Role") == "admin" || chosen(f, "Where") == "whole";
        body["namespaces"] = if wide { json!([]) } else { json!(picked(f, "Namespaces")) };
        let at = val(f, "Expires");
        body["expiresAt"] = if at.is_empty() { Value::Null } else { json!(format!("{}:00Z", at.replace(' ', "T"))) };
    };
    f.answer = Some(|a| if s(a, "problem").is_empty() { Ok("Access given.".into()) } else { Err(s(a, "problem")) });
    f.saved = Some(reload);
    f
}

fn scale_form(v: &View, x: &Value) -> Form {
    let name = s(x, "name");
    let mut intro = format!("{} of {} replicas are ready. 0 stops the application without removing it.", s(x, "ready"), s(x, "desired"));
    if !s(x, "manager").is_empty() {
        intro += &format!(" {} may set it back.", s(x, "manager"));
    }
    let mut f = Form::new(
        "kube-scale",
        &format!("Scale {name}"),
        "POST",
        format!("{}/namespaces/{}/workloads/{}/{}/scale", base(v), enc(&s(x, "namespace")), enc(&s(x, "kind")), enc(&name)),
        vec![Field::new("replicas", "Replicas", Kind::Number).value(&s(x, "desired"))],
    );
    f.intro = intro;
    f.submit = "Scale".into();
    f.saved = Some(reload);
    f
}

/// The application's dialog: what it is, its pods and recent events.
fn app_form(v: &View, x: &Value, d: &Value) -> Form {
    let now = crate::operations::now();
    let name = s(x, "name");
    let urls = strs(&x["urls"]);
    let svc = strs(&x["services"]);
    let objects: Vec<String> = d["objects"].as_array().into_iter().flatten().map(|o| format!("{} {}", s(o, "kind"), s(o, "name"))).collect();
    let mut fields = vec![
        Field::line("", &[("State", 4), (&s(x, "status"), 10 + super::tabs::state_tone(&s(x, "state")).clamp(0, 3))]),
        fact_line("Runs as", &format!("{} in {}", s(x, "kind"), s(x, "namespace"))),
        fact_line("Stack", &if s(x, "stack").is_empty() { "None".into() } else { s(x, "stack") }),
        Field::line("", &[("Image", 4), (&strs(&x["images"]).join(", "), 2)]),
        fact_line(
            "Reachable at",
            &if !urls.is_empty() {
                urls.join(", ")
            } else if !svc.is_empty() {
                format!("Service {} inside the cluster", svc.join(", "))
            } else {
                "Not exposed".into()
            },
        ),
        fact_line(
            "Made with",
            &if d["spec"].is_object() {
                "The application form".into()
            } else if !s(x, "manager").is_empty() {
                s(x, "manager")
            } else {
                "A manifest".into()
            },
        ),
        fact_line("Objects", &objects.join(", ")),
    ];
    if !s(x, "manager").is_empty() {
        fields.push(note("", "", &format!("Managed by {}. Change it there; edits made here are reverted or drift from its source.", s(x, "manager"))));
    }
    let pods = d["detail"]["pods"].as_array().cloned().unwrap_or_default();
    fields.push(Field::line("", &[("Pods", 5), (&format!("({})", pods.len()), 4)]));
    if pods.is_empty() {
        fields.push(note("", "", "No pods."));
    } else {
        fields.push(table(
            "",
            &["Pod", "State", "Ready", "Restarts", "Node"],
            pods.iter()
                .map(|p| {
                    vec![s(p, "name"), if s(p, "reason").is_empty() { s(p, "phase") } else { s(p, "reason") }, s(p, "ready"), s(p, "restarts"), s(p, "node")]
                })
                .collect(),
            0,
        ));
    }
    fields.push(Field::line("", &[("Recent Events", 5)]));
    let events = d["detail"]["events"].as_array().cloned().unwrap_or_default();
    for e in events.iter().take(8) {
        fields.push(Field::line(
            "",
            &[
                (&s(e, "reason"), 1),
                (&s(e, "message"), 0),
                (&s(e, "type"), if s(e, "type") == "Warning" { 12 } else { 10 }),
                (&crate::infra::ago(&s(e, "last"), now), 4),
            ],
        ));
    }
    if events.is_empty() {
        fields.push(note("", "", "No recent events. Kubernetes keeps events for about an hour."));
    }
    let mut f = Form::new("kube-app", &name, "GET", "", fields);
    f.wide = true;
    f.submit = String::new();
    f.cancel = "Close".into();
    f.buttons = vec![("kube-app-workload", "Open Workload".into())];
    f.data = json!({"x": x, "env": v.id()});
    f.act = Some(|app, _, _| {
        let d = app.form.borrow().as_ref().map(|f| f.data.clone()).unwrap_or_default();
        app.close_form();
        open_workload(app, &super::view(), &d["x"]);
    });
    f
}

fn release_form(x: &Value, d: &Value, now: i64) -> Form {
    let name = s(x, "name");
    let objects: Vec<String> = d["objects"].as_array().into_iter().flatten().map(|o| format!("{} {}", s(o, "kind"), s(o, "name"))).collect();
    // As the web's: the facts side by side, the history with its badges,
    // the notes in a box, and Values and Manifest behind pressed toggles.
    let status = s(x, "status");
    let mut facts = note("", "", "");
    facts.item = 10;
    facts.table_head = ["Status", "Chart", "App version", "Revision", "Deployed", "Objects"].map(String::from).to_vec();
    facts.table = vec![vec![
        status.clone(),
        format!("{} {}", s(x, "chart"), s(x, "chartVersion")),
        super::dash(&s(x, "appVersion")),
        s(x, "revision"),
        crate::infra::ago(&s(x, "updated"), now),
        objects.join(", "),
    ]];
    facts.table_tones = vec![10 + release_tone(&status)];
    let history: Vec<&Value> = d["history"].as_array().into_iter().flatten().collect();
    let mut hist = table(
        "",
        &["Revision", "Status", "Chart", "When"],
        history.iter().map(|h| vec![s(h, "revision"), s(h, "status"), s(h, "chartVersion"), crate::infra::ago(&s(h, "updated"), now)]).collect(),
        0,
    );
    hist.table_tones = history.iter().map(|h| release_tone(&s(h, "status"))).collect();
    hist.badge_col = 1;
    hist.table_details = history
        .iter()
        .map(|h| {
            let app = s(h, "appVersion");
            vec![s(h, "description"), String::new(), if app.is_empty() { String::new() } else { format!("app {app}") }, String::new()]
        })
        .collect();
    let mut fields = vec![facts, Field::line("", &[("History", 5)]), hist];
    if !s(d, "notes").is_empty() {
        fields.push(Field::line("", &[("Notes", 5)]));
        let mut n = note("", "", &s(d, "notes"));
        n.item = 9;
        fields.push(n);
    }
    let mut toggles = note("", "", "");
    toggles.button = "Values".into();
    toggles.button2 = "Manifest".into();
    fields.push(toggles);
    let mut values = if d["valuesHidden"] == true {
        note("", "", "Values often hold passwords, so only people who may read Secret values see them.")
    } else {
        let shown = if s(d, "values").trim().is_empty() { "No values were set; the chart's defaults apply.".to_string() } else { s(d, "values") };
        let mut v = note("", "", &shown);
        v.item = 9;
        v
    };
    values.hidden = true;
    fields.push(values);
    let mut manifest = note("", "", &s(d, "manifest"));
    manifest.item = 9;
    manifest.hidden = true;
    fields.push(manifest);
    let mut f = Form::new("kube-release", &format!("Helm Release {name}"), "GET", "", fields);
    f.wide = true;
    f.submit = String::new();
    // As the web's: closed with the corner X.
    f.cancel = String::new();
    // The toggles show one of Values or Manifest, or neither.
    f.press = |f, i, which| {
        let on = if f.fields[i].pressed == which as i32 { -1 } else { which as i32 };
        f.fields[i].pressed = on;
        f.fields[i + 1].hidden = on != 0;
        f.fields[i + 2].hidden = on != 1;
    };
    f
}

/// The web's releaseTone: 1 good, 3 bad, 2 warn, 0 neutral.
fn release_tone(status: &str) -> i32 {
    match status {
        "deployed" => 1,
        "failed" => 3,
        s if s.starts_with("pending") => 2,
        _ => 0,
    }
}

fn drift_form(x: &Value, d: &Value, now: i64) -> Form {
    let name = s(x, "name");
    let same = d["source"].as_array().is_none_or(Vec::is_empty) && d["cluster"].as_array().is_none_or(Vec::is_empty);
    let mut fields = vec![Field::line(
        "",
        &[
            (if same { "In step with its source and the cluster" } else { "Differs" }, if same { 11 } else { 12 }),
            (&format!("checked {}", crate::infra::ago(&s(d, "checkedAt"), now)), 4),
        ],
    )];
    if !s(d, "newer").is_empty() {
        fields.push(note("", "", &format!("{} is newer than what is deployed.", s(d, "newer"))));
    }
    for (k, title) in [("source", "Differs From the Source"), ("cluster", "Changed in the Cluster")] {
        let items = d[k].as_array().cloned().unwrap_or_default();
        if !items.is_empty() {
            fields.push(Field::line("", &[(title, 5)]));
            for i in items {
                fields.push(Field::line("", &[(&format!("{} {}", s(&i, "kind"), s(&i, "name")), 1), (&s(&i, "reason"), 0)]));
            }
        }
    }
    let mut f = Form::new("kube-drift", &format!("{name} Against Its Source"), "GET", "", fields);
    f.submit = String::new();
    f.cancel = "Close".into();
    f
}

fn source_form(v: &View, x: &Value, d: &Value) -> Form {
    let name = s(x, "name");
    let src = &d["source"];
    let git = &src["git"];
    let pinned = if git.is_object() { !s(git, "commit").is_empty() } else { !s(src, "version").is_empty() };
    let mut line =
        if git.is_object() { format!("Git {}:{}", s(git, "repository"), s(git, "path")) } else { format!("{}/{}", s(src, "repository"), s(src, "chart")) };
    let deployed = if s(src, "commit").is_empty() { s(src, "deployedVersion") } else { s(src, "commit").chars().take(12).collect() };
    if !deployed.is_empty() {
        line += &format!(" · deployed {deployed}");
    }
    if !s(src, "lastResult").is_empty() {
        line += &format!(" · last check: {}", s(src, "lastResult"));
    }
    let follow = if git.is_object() { "Follow new commits" } else { "Follow new chart versions" };
    let fields = vec![
        check(
            "follow",
            follow,
            if pinned { "The source is pinned, so nothing newer comes." } else { "Upgrades when something newer appears." },
            src["follow"] == true,
        ),
        check(
            "enforce",
            "Keep it in step with its source",
            "Re-applies the deployed version when objects change in the cluster or the source renders differently.",
            src["enforce"] == true,
        ),
        note("", "", "Checks act with your role from now on."),
    ];
    let mut f = Form::new(
        "kube-source",
        &format!("How {name} Follows Its Source"),
        "PUT",
        format!("{}/namespaces/{}/helm/releases/{}/source", base(v), enc(&s(x, "namespace")), enc(&name)),
        fields,
    );
    f.intro = line;
    f.saved = Some(reload);
    f
}

fn repo_form(x: Option<&Value>) -> Form {
    let r = x.cloned().unwrap_or(json!({}));
    let editing = x.is_some();
    let fields = vec![
        Field::text("name", "Name").required().value(&s(&r, "name")),
        Field::text("url", "Address")
            .required()
            .value(&s(&r, "url"))
            .hint("https://charts.example.com for a repository with an index.yaml, or oci://registry.example.com/charts for an OCI registry."),
        Field::text("username", "Username").value(&s(&r, "username")).hint("Optional.").half(),
        Field::new("password", "Password or token", Kind::Secret).hint(if editing { "Empty keeps the stored one." } else { "Optional." }).half(),
    ];
    let mut f = if editing {
        let mut f =
            Form::new("kube-repo", &format!("Change {}", s(&r, "name")), "PUT", format!("/api/kubernetes/helm/repositories/{}", enc(&s(&r, "id"))), fields);
        f.base = json!({"version": r["version"]});
        f
    } else {
        let mut f = Form::new("kube-repo", "Add Helm Repository", "POST", "/api/kubernetes/helm/repositories", fields);
        f.submit = "Add Repository".into();
        f
    };
    f.saved = Some(reload);
    f
}

fn last_sync_form(x: &Value) -> Form {
    let res = s(x, "lastResult");
    let mut log = note("", "", if s(x, "lastLog").is_empty() { "No changes." } else { x["lastLog"].as_str().unwrap_or_default() });
    log.item = 9;
    let fields = vec![
        Field::line(
            "",
            &[(
                if res.is_empty() { "Not synced yet" } else { &res },
                if res.is_empty() {
                    4
                } else if res.starts_with("Applied") {
                    26
                } else {
                    27
                },
            )],
        ),
        log,
    ];
    let mut f = Form::new("kube-last", &format!("{}: Last Sync", s(x, "name")), "GET", "", fields);
    // As the web's: the outcome and its output, closed with the corner X.
    f.submit = String::new();
    f.cancel = String::new();
    f
}

fn ns_choices(v: &View) -> Vec<(String, String)> {
    let w = v.writable();
    let list = if w.is_empty() { v.namespaces() } else { w };
    list.into_iter().map(|n| (n.clone(), n)).collect()
}

fn first_ns(v: &View) -> String {
    let c = choice();
    if !c.ns.is_empty() {
        c.ns
    } else {
        ns_choices(v).first().map(|x| x.0.clone()).unwrap_or_else(|| "default".into())
    }
}

/// A legend over a group of rows, as the web's fieldsets.
fn legend(label: &str) -> Field {
    let mut x = note("", label, "");
    x.item = 6;
    x
}

/// An Add button under a group of rows, with the web's plus.
fn add_button(key: &'static str, label: &str) -> Field {
    let mut x = note(key, "", "");
    x.button = label.into();
    x.lead = "M5 12h14 M12 5v14";
    x
}

/// One line of boxes: the first carries the line's remove button.
fn line_of(mut boxes: Vec<Field>, weights: &[f32], remove: &str) -> Vec<Field> {
    for (x, w) in boxes.iter_mut().zip(weights) {
        x.inline = true;
        x.weight = *w;
    }
    boxes[0].button = remove.into();
    boxes
}

fn port_row(name: &str, port: &str, target: &str, proto: &str, node: &str) -> Vec<Field> {
    line_of(
        vec![
            Field::text("", "Port name").placeholder("name").value(name),
            Field::text("", "Port").placeholder("80").value(port),
            Field::text("", "Target port").placeholder("target port").value(target),
            select("", "Protocol", opts(&["TCP", "UDP", "SCTP"]), if proto.is_empty() { "TCP" } else { proto }),
            Field::text("", "Node port").placeholder("node port").value(node),
        ],
        &[3.3, 1.0, 3.3, 1.0, 1.6],
        "Remove this port",
    )
}

fn service_form(v: &View, d: Option<&Value>) -> Form {
    let sv = d.map(|x| x["service"].clone()).unwrap_or(json!({}));
    let editing = d.is_some();
    let ns = if editing { s(&choice().plan, "namespace") } else { first_ns(v) };
    let types = pairs(&[("ClusterIP", "ClusterIP"), ("NodePort", "NodePort"), ("LoadBalancer", "LoadBalancer"), ("ExternalName", "ExternalName")]);
    let mut workloads = vec![(String::new(), "Use a workload's pods…".to_string())];
    for w in v.get("/workloads")["workloads"].as_array().into_iter().flatten() {
        if s(w, "namespace") == ns && !matches!(s(w, "kind").as_str(), "Job" | "CronJob") {
            workloads.push((s(w, "name"), format!("{} ({})", s(w, "name"), s(w, "kind"))));
        }
    }
    let sel: Vec<String> = sv["selector"].as_object().into_iter().flatten().map(|(k, x)| format!("{k}={}", x.as_str().unwrap_or(""))).collect();
    let mut fields = vec![
        select("", "Namespace", ns_choices(v), &ns).half(),
        Field::text("name", "Name").required().value(&s(&sv, "name")).half(),
        select("type", "Type", types, &if s(&sv, "type").is_empty() { "ClusterIP".into() } else { s(&sv, "type") }),
        Field::text("externalName", "External DNS name").value(&s(&sv, "externalName")),
        select("", "Send traffic to", workloads, "").hint("The pods whose labels match. Pick a workload or write key=value lines."),
        Field::new("", "Pod labels", Kind::Multi).value(&sel.join("\n")),
        legend("Ports"),
    ];
    fields[0].disabled = editing;
    fields[1].disabled = editing;
    fields[5].rows = 3;
    let ports = sv["ports"].as_array().cloned().unwrap_or_else(|| vec![json!({"port": 80, "protocol": "TCP"})]);
    for p in &ports {
        fields.extend(port_row(&s(p, "name"), &s(p, "port"), &s(p, "targetPort"), &s(p, "protocol"), &s(p, "nodePort")));
    }
    fields.push(add_button("_add", "Add Port"));
    if let Some(m) = d.map(|x| s(x, "manager")).filter(|m| !m.is_empty()) {
        fields.push(check("", &format!("Change it although {m} manages it"), "The controller may undo the change.", false));
    }
    let name = s(&sv, "name");
    let (method, path, title, submit) = if editing {
        ("PUT", format!("{}/namespaces/{}/services/{}", base(v), enc(&ns), enc(&name)), format!("Change Service {name}"), "Save Service")
    } else {
        ("POST", format!("{}/namespaces/{}/services", base(v), enc(&ns)), "Create Service".to_string(), "Create Service")
    };
    let mut f = Form::new("kube-service", &title, method, path, fields);
    f.wide = true;
    f.submit = submit.into();
    f.data = json!({"workloads": v.get("/workloads")["workloads"].clone(), "base": base(v), "editing": editing});
    f.adjust = |f| {
        let t = chosen(f, "Type");
        let hint = match t.as_str() {
            "NodePort" => "Also reachable on a port of every node (30000-32767).",
            "LoadBalancer" => "Also reachable through an external load balancer the cluster provides.",
            "ExternalName" => "A cluster DNS name for a host outside the cluster.",
            _ => "Reachable inside the cluster only.",
        };
        let ext = t == "ExternalName";
        if let Some(x) = f.field("type") {
            x.hint = hint.into();
        }
        for x in f.fields.iter_mut() {
            match x.label.as_str() {
                "External DNS name" => {
                    x.hidden = !ext;
                    x.required = ext;
                }
                "Send traffic to" | "Pod labels" | "Ports" | "Port name" | "Port" | "Target port" | "Protocol" => x.hidden = ext,
                "Node port" => x.hidden = ext || t == "ClusterIP",
                _ if x.key == "_add" => x.hidden = ext,
                _ => {}
            }
        }
        // A chosen workload fills the pod labels.
        let w = chosen(f, "Send traffic to");
        if !w.is_empty() {
            let sel = f.data["workloads"].as_array().and_then(|l| l.iter().find(|x| s(x, "name") == w)).map(|x| x["selector"].clone()).unwrap_or_default();
            let lines: Vec<String> = sel.as_object().into_iter().flatten().map(|(k, x)| format!("{k}={}", x.as_str().unwrap_or(""))).collect();
            if let Some(x) = f.field("Pod labels") {
                x.value = lines.join("\n");
            }
            if let Some(x) = f.field("Send traffic to") {
                x.choose("");
            }
        }
        // A new namespace moves where the Service is made.
        if f.data["editing"] != true {
            let ns = chosen(f, "Namespace");
            f.path = format!("{}/namespaces/{}/services", s(&f.data, "base"), enc(&ns));
        }
    };
    f.press = |f, i, _| {
        if f.fields[i].key == "_add" {
            f.fields.splice(i..i, port_row("", "", "", "TCP", ""));
        } else if f.fields[i].label == "Port name" {
            f.fields.drain(i..(i + 5).min(f.fields.len()));
        }
    };
    f.ready = |f| f.fields.iter().filter(|x| x.label.starts_with("Change it although")).all(|x| x.on);
    f.shape = |f, body| {
        let mut ports = vec![];
        for (i, x) in f.fields.iter().enumerate() {
            if x.label == "Port name" {
                let g = |k: usize| f.fields.get(i + k).map(|y| y.value.trim().to_string()).unwrap_or_default();
                let num = |t: String| t.parse::<i64>().map(|n| json!(n)).unwrap_or(json!(0));
                ports.push(json!({"name": x.value.trim(), "port": num(g(1)), "targetPort": g(2), "protocol": f.fields.get(i + 3).map(|y| y.choice().to_string()).unwrap_or_default(), "nodePort": num(g(4))}));
            }
        }
        body["selector"] = labels(&val(f, "Pod labels"));
        body["ports"] = json!(ports);
    };
    f.saved = Some(reload);
    f
}

fn route_row(v: &View, ns: &str, r: &Value) -> Vec<Field> {
    let svcs: Vec<(String, String)> = std::iter::once((String::new(), "Service…".to_string()))
        .chain(v.get("/services").as_array().into_iter().flatten().filter(|x| s(x, "namespace") == ns).map(|x| (s(x, "name"), s(x, "name"))))
        .collect();
    let svc = s(r, "service");
    line_of(
        vec![
            Field::text("", "Host").placeholder("shop.example.com").value(&s(r, "host")),
            Field::text("", "Path").value(&if s(r, "path").is_empty() { "/".into() } else { s(r, "path") }),
            select(
                "",
                "Path match",
                pairs(&[("Prefix", "Prefix"), ("Exact", "Exact"), ("ImplementationSpecific", "Controller decides")]),
                &if s(r, "pathType").is_empty() { "Prefix".into() } else { s(r, "pathType") },
            ),
            select("", "Service", svcs, &svc),
            select("", "Service port", service_ports(v, ns, &svc), &s(r, "port")),
        ],
        &[2.0, 1.0, 1.0, 1.5, 1.0],
        "Remove this route",
    )
}

/// A Service's ports to route to, as the web's Port… choice.
fn service_ports(v: &View, ns: &str, svc: &str) -> Vec<(String, String)> {
    std::iter::once((String::new(), "Port…".to_string()))
        .chain(
            v.get("/services")
                .as_array()
                .into_iter()
                .flatten()
                .filter(|x| s(x, "namespace") == ns && s(x, "name") == svc)
                .flat_map(|x| x["ports"].as_array().cloned().unwrap_or_default())
                .map(|p| (s(&p, "port"), if s(&p, "name").is_empty() { s(&p, "port") } else { format!("{} ({})", s(&p, "port"), s(&p, "name")) })),
        )
        .collect()
}

fn tls_row(v: &View, ns: &str, t: &Value) -> Vec<Field> {
    let secrets: Vec<(String, String)> = std::iter::once((String::new(), "Controller's certificate".to_string()))
        .chain(
            v.get("/secrets")
                .as_array()
                .into_iter()
                .flatten()
                .filter(|x| s(x, "namespace") == ns && s(x, "type") == "kubernetes.io/tls")
                .map(|x| (s(x, "name"), s(x, "name"))),
        )
        .collect();
    line_of(
        vec![
            Field::text("", "TLS hosts").placeholder("shop.example.com").value(&strs(&t["hosts"]).join(", ")),
            select("", "TLS Secret", secrets, &s(t, "secret")),
        ],
        &[3.0, 2.0],
        "Remove TLS",
    )
}

fn ingress_form(v: &View, d: Option<&Value>) -> Form {
    let ing = d.map(|x| x["ingress"].clone()).unwrap_or(json!({}));
    let editing = d.is_some();
    let ns = if editing { s(&ing, "namespace") } else { first_ns(v) };
    let ns = if ns.is_empty() { first_ns(v) } else { ns };
    let classes = v.get("/ingressclasses").as_array().cloned().unwrap_or_default();
    let default = classes.iter().find(|c| c["default"] == true).map(|c| s(c, "name")).unwrap_or_default();
    let mut class_opts = vec![(String::new(), format!("Cluster default ({default})"))];
    for c in &classes {
        class_opts.push((s(c, "name"), format!("{} · {}{}", s(c, "name"), s(c, "controller"), if c["allowed"] == false { " · not allowed" } else { "" })));
    }
    let mut fields = vec![
        select("", "Namespace", ns_choices(v), &ns).half(),
        Field::text("name", "Name").required().value(&s(&ing, "name")).half(),
        select("class", "Ingress class", class_opts, &s(&ing, "class")),
        legend("Routes"),
    ];
    fields[0].disabled = editing;
    fields[1].disabled = editing;
    let rules = ing["rules"].as_array().cloned().unwrap_or_else(|| vec![json!({"path": "/", "pathType": "Prefix"})]);
    for r in &rules {
        fields.extend(route_row(v, &ns, r));
    }
    fields.push(add_button("_route", "Add Route"));
    fields.push(legend("TLS"));
    for t in ing["tls"].as_array().into_iter().flatten() {
        fields.extend(tls_row(v, &ns, t));
    }
    fields.push(add_button("_tls", "Serve Hosts Over HTTPS"));
    if let Some(m) = d.map(|x| s(x, "manager")).filter(|m| !m.is_empty()) {
        fields.push(check("", &format!("Change it although {m} manages it"), "The controller may undo the change.", false));
    }
    let name = s(&ing, "name");
    let (method, path, title, submit) = if editing {
        ("PUT", format!("{}/namespaces/{}/ingresses/{}", base(v), enc(&ns), enc(&name)), format!("Change Ingress {name}"), "Save Ingress")
    } else {
        ("POST", format!("{}/namespaces/{}/ingresses", base(v), enc(&ns)), "Create Ingress".to_string(), "Create Ingress")
    };
    let mut f = Form::new("kube-ingress", &title, method, path, fields);
    f.wide = true;
    f.submit = submit.into();
    f.data = json!({"ns": ns});
    // A chosen Service offers its ports, as the web's.
    f.adjust = |f| {
        let v = super::view();
        let ns = s(&f.data, "ns");
        for i in 0..f.fields.len() {
            if f.fields[i].label == "Service" && f.fields.get(i + 1).is_some_and(|x| x.label == "Service port") {
                let svc = f.fields[i].choice().to_string();
                let keep = f.fields[i + 1].choice().to_string();
                f.fields[i + 1].kind = Kind::Select(service_ports(&v, &ns, &svc));
                f.fields[i + 1].choose(&keep);
            }
        }
    };
    f.press = |f, i, _| {
        let v = super::view();
        let ns = s(&f.data, "ns");
        match (f.fields[i].key, f.fields[i].label.as_str()) {
            ("_route", _) => {
                f.fields.splice(i..i, route_row(&v, &ns, &json!({"path": "/", "pathType": "Prefix"})));
            }
            ("_tls", _) => {
                f.fields.splice(i..i, tls_row(&v, &ns, &json!({})));
            }
            (_, "Host") => {
                f.fields.drain(i..(i + 5).min(f.fields.len()));
            }
            (_, "TLS hosts") => {
                f.fields.drain(i..(i + 2).min(f.fields.len()));
            }
            _ => {}
        }
    };
    f.ready = |f| f.fields.iter().filter(|x| x.label.starts_with("Change it although")).all(|x| x.on);
    f.shape = |f, body| {
        let mut rules = vec![];
        let mut tls = vec![];
        for (i, x) in f.fields.iter().enumerate() {
            let g = |k: usize| {
                f.fields
                    .get(i + k)
                    .map(|y| if matches!(y.kind, Kind::Select(_)) { y.choice().to_string() } else { y.value.trim().to_string() })
                    .unwrap_or_default()
            };
            if x.label == "Host" {
                rules.push(json!({"host": x.value.trim(), "path": g(1), "pathType": g(2), "service": g(3), "port": g(4).parse::<i64>().unwrap_or(0)}));
            } else if x.label == "TLS hosts" {
                tls.push(json!({"hosts": x.value.split(',').map(str::trim).filter(|h| !h.is_empty()).collect::<Vec<_>>(), "secret": g(1)}));
            }
        }
        body["rules"] = json!(rules);
        body["tls"] = json!(tls);
    };
    f.saved = Some(reload);
    f
}

/// A ConfigMap's or a Secret's dialog. Secret values are never shown.
fn config_form(v: &View, kind: &str, d: &Value, now: i64) -> Form {
    let secret = kind == "secrets";
    let k = if secret { "Secret" } else { "ConfigMap" };
    let name = s(d, "name");
    let used: Vec<String> = d["usedBy"]
        .as_array()
        .into_iter()
        .flatten()
        .map(|u| {
            let how = match s(u, "how").as_str() {
                "env" => "every key as variables",
                "key" => "chosen keys as variables",
                "files" => "as files",
                "pull" => "to pull images",
                x => x,
            }
            .to_string();
            format!("{} {} ({how})", s(u, "kind"), s(u, "name"))
        })
        .collect();
    // The facts side by side, then each key over its value, as the web's.
    let mut heads = vec!["Namespace".to_string()];
    let mut values = vec![s(d, "namespace")];
    if secret {
        heads.push("Type".into());
        values.push(s(d, "type"));
    }
    heads.extend(["Created", "Managed by", "Immutable", "Used by"].map(String::from));
    values.extend([
        crate::infra::ago(&s(d, "created"), now),
        if s(d, "manager").is_empty() { "Applied directly".into() } else { s(d, "manager") },
        (if d["immutable"] == true { "Yes" } else { "No" }).to_string(),
        if used.is_empty() { "No workload in this namespace".into() } else { used.join("; ") },
    ]);
    let mut facts = note("", "", "");
    facts.item = 10;
    facts.table_head = heads;
    facts.table = vec![values];
    let mut fields = vec![facts];
    let binary = strs(&d["binary"]);
    let mut keys: Vec<String> = d["data"].as_object().map(|o| o.keys().cloned().collect()).unwrap_or_default();
    keys.extend(binary.iter().cloned());
    keys.sort();
    for key in &keys {
        let shown = if binary.contains(key) {
            ("Binary data".to_string(), 4)
        } else if secret || d["hidden"] == true {
            ("Hidden".to_string(), 4)
        } else {
            (d["data"][key].as_str().unwrap_or_default().to_string(), 2)
        };
        let mut x = note("", key, &shown.0);
        x.item = 9;
        fields.push(x);
    }
    let mut f = Form::new("kube-config", &format!("{k} {name}"), "GET", "", fields);
    f.wide = true;
    f.submit = String::new();
    // As the web's: no Close (the corner X closes it); Delete and Edit
    // YAML open the web page (a permanent removal and the YAML editor).
    f.cancel = String::new();
    f.buttons_right = true;
    let ns = s(d, "namespace");
    if d["canEdit"] == true && v.can("deploy", &ns) {
        f.buttons = vec![
            ("kube-cfg-delete", "Delete".into()),
            ("kube-cfg-yaml", "Edit YAML".into()),
            ("kube-cfg-use", "Use in a Workload".into()),
            ("kube-cfg-change", "Change Values".into()),
        ];
        f.button_main = "kube-cfg-change";
    }
    f.button_leads = vec![""; f.buttons.len()];
    f.data = json!({"d": d, "kind": k});
    f
}

/// A Kubernetes dialog's own buttons: the ConfigMap or Secret view's
/// Use in a Workload and Change Values open their dialogs; Delete and
/// Edit YAML open the web page.
pub fn form_button(app: &App, id: &str) -> bool {
    if !id.starts_with("kube-cfg-") {
        return false;
    }
    let data = app.form.borrow().as_ref().map(|f| f.data.clone()).unwrap_or_default();
    let v = super::view();
    match id {
        "kube-cfg-use" => app.open_form(use_form(&v, &s(&data, "kind"), &data["d"])),
        "kube-cfg-change" => app.open_form(values_form(&v, &s(&data, "kind"), &data["d"])),
        _ => {
            app.close_form();
            cluster_page(app);
        }
    }
    true
}

/// A key and its value on one line with a trash button, as the web's
/// kube-kv-row (the value twice as wide).
fn key_row(key: &str, value: &str, hidden: bool) -> Vec<Field> {
    let a = Field::text("", "Key").placeholder("KEY").value(key);
    let b = Field::new("", "Value", if hidden { Kind::Secret } else { Kind::Text })
        .placeholder(if hidden { "Hidden; leave empty to keep" } else { "value" })
        .value(value);
    line_of(vec![a, b], &[1.0, 2.0], &format!("Remove {key}"))
}

fn keys_press(f: &mut Form, i: usize, _: usize) {
    if f.fields[i].key == "_add" {
        f.fields.splice(i..i, key_row("", "", f.data["secret"] == true));
    } else if f.fields[i].label == "Key" {
        f.fields.drain(i..(i + 2).min(f.fields.len()));
    }
}

fn keys_of(f: &Form) -> Vec<(String, String)> {
    f.fields
        .iter()
        .enumerate()
        .filter(|(_, x)| x.label == "Key")
        .filter_map(|(i, x)| {
            let k = x.value.trim().to_string();
            (!k.is_empty()).then(|| (k, f.fields.get(i + 1).map(|y| y.value.clone()).unwrap_or_default()))
        })
        .collect()
}

fn new_config_form(v: &View, kind: &str) -> Form {
    let secret = kind == "Secret";
    let mut fields = vec![
        select("", "Namespace", ns_choices(v), &first_ns(v)).half(),
        Field::text("name", "Name").required().hint("Lower-case letters, digits, dashes and dots.").half(),
    ];
    if secret {
        fields.push(select(
            "type",
            "Type",
            pairs(&[
                ("Opaque", "Keys and values (Opaque)"),
                ("kubernetes.io/dockerconfigjson", "Registry credentials (kubernetes.io/dockerconfigjson)"),
                ("kubernetes.io/tls", "TLS certificate and key (kubernetes.io/tls)"),
                ("kubernetes.io/basic-auth", "Username and password (kubernetes.io/basic-auth)"),
                ("kubernetes.io/ssh-auth", "SSH private key (kubernetes.io/ssh-auth)"),
            ]),
            "Opaque",
        ));
        fields.extend([
            Field::text("", "Registry").hint("For example ghcr.io or registry.example.com").half(),
            Field::text("", "Email").hint("Optional").half(),
            Field::text("", "Username").half(),
            Field::new("", "Password or token", Kind::Secret).half(),
            Field::new("", "Certificate (PEM)", Kind::Multi),
            Field::new("", "Private key (PEM)", Kind::Secret),
        ]);
    }
    let mut keys = legend("Keys");
    keys.key = "_keys";
    fields.push(keys);
    fields.extend(key_row("", "", false));
    fields.push(add_button("_add", "Add Key"));
    let mut l = Field::new("", "Labels", Kind::Multi).hint("One key=value per line. Optional.");
    l.rows = 2;
    fields.push(l);
    fields.push(check("immutable", "Immutable", "Its values can never change; replace it with a new one instead.", false));
    let path = if secret { "secrets" } else { "configmaps" };
    let mut f = Form::new("kube-cfg-new", &format!("Create {kind}"), "POST", format!("{}/namespaces/{}/{path}", base(v), enc(&first_ns(v))), fields);
    f.wide = true;
    f.submit = format!("Create {kind}");
    f.data = json!({"secret": false, "base": base(v), "path": path});
    f.press = keys_press;
    f.adjust = |f| {
        let t = chosen(f, "Type");
        for x in f.fields.iter_mut() {
            match x.label.as_str() {
                "Registry" | "Email" | "Username" | "Password or token" => {
                    x.hidden = t != "kubernetes.io/dockerconfigjson";
                    x.required = !x.hidden && x.label != "Email";
                }
                "Certificate (PEM)" | "Private key (PEM)" => {
                    x.hidden = t != "kubernetes.io/tls";
                    x.required = !x.hidden;
                }
                "Keys" | "Key" | "Value" => x.hidden = t == "kubernetes.io/dockerconfigjson" || t == "kubernetes.io/tls",
                _ if x.key == "_add" => x.hidden = t == "kubernetes.io/dockerconfigjson" || t == "kubernetes.io/tls",
                _ => {}
            }
        }
        let ns = chosen(f, "Namespace");
        f.path = format!("{}/namespaces/{}/{}", s(&f.data, "base"), enc(&ns), s(&f.data, "path"));
    };
    f.shape = |f, body| {
        let mut data = serde_json::Map::new();
        for (k, x) in keys_of(f) {
            data.insert(k, json!(x));
        }
        body["data"] = Value::Object(data);
        body["labels"] = labels(&val(f, "Labels"));
        if f.get("Type").is_some() {
            let t = chosen(f, "Type");
            body["registry"] = if t == "kubernetes.io/dockerconfigjson" {
                json!({"server": val(f, "Registry"), "username": val(f, "Username"), "password": f.get("Password or token").map(|x| x.value.clone()).unwrap_or_default(), "email": val(f, "Email")})
            } else {
                Value::Null
            };
            body["tls"] = if t == "kubernetes.io/tls" {
                json!({"certificate": val(f, "Certificate (PEM)"), "key": f.get("Private key (PEM)").map(|x| x.value.clone()).unwrap_or_default()})
            } else {
                Value::Null
            };
        }
    };
    f.saved = Some(reload);
    f
}

fn values_form(v: &View, kind: &str, d: &Value) -> Form {
    let secret = kind == "Secret";
    let hidden = secret || d["hidden"] == true;
    let name = s(d, "name");
    let mut fields = vec![];
    if hidden {
        fields.push(note("", "", "You may change this Secret but not read it. Leave a value empty to keep it; type a new one to replace it."));
    }
    let used: Vec<String> = d["usedBy"].as_array().into_iter().flatten().map(|u| format!("{} {}", s(u, "kind"), s(u, "name"))).collect();
    if !used.is_empty() {
        fields.push(note(
            "",
            "",
            &format!("Used by {}. Variables change when their pods restart; mounted files update on their own after a short delay.", used.join(", ")),
        ));
    }
    let mut keys: Vec<String> = d["data"].as_object().map(|o| o.keys().cloned().collect()).unwrap_or_default();
    keys.sort();
    let mut legend_keys = legend("Keys");
    legend_keys.key = "_keys";
    fields.push(legend_keys);
    for k in &keys {
        fields.extend(key_row(k, if hidden { "" } else { d["data"][k].as_str().unwrap_or_default() }, hidden));
    }
    fields.push(add_button("_add", "Add Key"));
    let lab: Vec<String> = d["labels"].as_object().into_iter().flatten().map(|(k, x)| format!("{k}={}", x.as_str().unwrap_or(""))).collect();
    let mut l = Field::new("", "Labels", Kind::Multi).hint("One key=value per line.").value(&lab.join("\n"));
    l.rows = 2;
    fields.push(l);
    if !s(d, "manager").is_empty() {
        fields.push(check(
            "",
            &format!("Change it although {} manages it", s(d, "manager")),
            "The controller may undo the change, and its source drifts.",
            false,
        ));
    }
    let path = if secret { "secrets" } else { "configmaps" };
    let mut f = Form::new(
        "kube-cfg-values",
        &format!("Change {name}"),
        "PATCH",
        format!("{}/namespaces/{}/{path}/{}{}", base(v), enc(&s(d, "namespace")), enc(&name), if s(d, "manager").is_empty() { "" } else { "?override=true" }),
        fields,
    );
    f.wide = true;
    f.submit = "Save Changes".into();
    f.data = json!({"secret": hidden, "keys": keys, "old": d["data"].clone(), "rv": d["resourceVersion"].clone()});
    f.press = keys_press;
    f.ready = |f| f.fields.iter().filter(|x| x.label.starts_with("Change it although")).all(|x| x.on);
    f.shape = |f, body| {
        let now = keys_of(f);
        let hidden = f.data["secret"] == true;
        let mut set = serde_json::Map::new();
        for (k, x) in &now {
            let was = f.data["old"][k].as_str();
            if (hidden && !x.is_empty()) || (!hidden && was != Some(x.as_str())) {
                set.insert(k.clone(), json!(x));
            }
        }
        let remove: Vec<String> = strs(&f.data["keys"]).into_iter().filter(|k| !now.iter().any(|(n, _)| n == k)).collect();
        body["set"] = Value::Object(set);
        body["remove"] = json!(remove);
        body["labels"] = labels(&val(f, "Labels"));
        body["resourceVersion"] = f.data["rv"].clone();
    };
    f.saved = Some(|app| {
        app.close_form();
        app.kube_reload();
    });
    f
}

fn workload_choices(v: &View, ns: &str) -> Vec<(String, String)> {
    let mut o = vec![(String::new(), "Choose…".to_string())];
    for w in v.get("/workloads")["workloads"].as_array().into_iter().flatten() {
        if s(w, "namespace") == ns && s(w, "kind") != "Job" {
            let m = s(w, "manager");
            o.push((
                format!("{}/{}", s(w, "kind"), s(w, "name")),
                format!("{} ({}){}", s(w, "name"), s(w, "kind"), if m.is_empty() { String::new() } else { format!(" · managed by {m}") }),
            ));
        }
    }
    o
}

fn use_form(v: &View, kind: &str, d: &Value) -> Form {
    let name = s(d, "name");
    let ns = s(d, "namespace");
    let mut keys: Vec<String> = d["data"].as_object().map(|o| o.keys().cloned().collect()).unwrap_or_default();
    keys.sort();
    let fields = vec![
        select("", "Workload", workload_choices(v, &ns), "").required().hint("The workload rolls out new pods with the change."),
        Field::new(
            "as",
            "How",
            Kind::Radio(pairs(&[
                ("env", "Every key as an environment variable"),
                ("keys", "Chosen keys as named variables"),
                ("files", "As files in a folder"),
            ])),
        ),
        Field::text("prefix", "Variable prefix").hint("Optional, such as APP_"),
        Field::text("mountPath", "Folder").value(&format!("/etc/{name}")).hint("An absolute path; each key becomes a file there."),
        checks("", "Keys", keys.iter().map(|k| (k.clone(), k.clone())).collect(), &[]),
        Field::text("container", "Container").hint("Empty changes every container."),
        check("override", "Change it although its manager manages it", "", false),
    ];
    let mut f = Form::new("kube-use", &format!("Use {name} in a Workload"), "POST", String::new(), fields);
    f.submit = "Use in Workload".into();
    f.base = json!({"source": kind, "name": name});
    f.data = json!({"base": base(v), "ns": ns});
    f.fields[1].choose("env");
    f.adjust = |f| {
        let how = chosen(f, "How");
        let w = chosen(f, "Workload");
        let managed = f.get("Workload").is_some_and(|x| match &x.kind {
            Kind::Select(o) => o.iter().find(|y| y.0 == w).is_some_and(|y| y.1.contains("managed by")),
            _ => false,
        });
        for x in f.fields.iter_mut() {
            match x.label.as_str() {
                "Variable prefix" => x.hidden = how != "env",
                "Folder" => {
                    x.hidden = how != "files";
                    x.required = how == "files";
                }
                "Keys" => x.hidden = how == "env",
                _ if x.key == "override" => x.hidden = !managed,
                _ => {}
            }
        }
        if let Some((k, n)) = w.split_once('/') {
            f.path = format!("{}/namespaces/{}/workloads/{}/{}/attach", s(&f.data, "base"), enc(&s(&f.data, "ns")), enc(k), enc(n));
        }
    };
    f.shape = |f, body| {
        let mut keys = serde_json::Map::new();
        for k in picked(f, "Keys") {
            let var: String = k.to_uppercase().chars().map(|c| if c.is_ascii_alphanumeric() || c == '_' { c } else { '_' }).collect();
            keys.insert(k, json!(var));
        }
        body["keys"] = Value::Object(keys);
    };
    f.saved = Some(|app| {
        app.close_form();
        app.kube_reload();
    });
    f
}

fn class_form(v: &View, x: &Value) -> Form {
    let name = s(x, "name");
    let rules = &v.settings()["storageClasses"][&name];
    let modes = ["ReadWriteOnce", "ReadOnlyMany", "ReadWriteMany", "ReadWriteOncePod"];
    let words = ["One node reads and writes", "Many nodes read", "Many nodes read and write", "One pod reads and writes"];
    let known = if x["modesKnown"] == true {
        format!("WeManageIt knows {}: {}.", s(x, "provisioner"), strs(&x["accessModes"]).join(", "))
    } else {
        "Choose them so claims asking for others are refused.".into()
    };
    // The modes under a legend, each with its words under it, as the web's.
    let mut supported = checks("", "Access modes it supports", modes.iter().map(|m| (m.to_string(), m.to_string())).collect(), &strs(&rules["accessModes"]))
        .hint(&format!("Kubernetes does not say which modes a class supports. {known} None chosen uses what WeManageIt knows."));
    supported.item = 6;
    supported.notes = words.iter().map(|w| w.to_string()).collect();
    let fields = vec![
        check("", "Offer this class", "Off: only cluster administrators can use it.", rules["disabled"] != true && x["enabled"] != false),
        supported,
        Field::text("", "Largest claim")
            .placeholder("50Gi")
            .value(&s(rules, "maxSize"))
            .hint("For people below cluster administrator. Empty: no limit.")
            .half(),
        Field::text("", "Capacity behind it")
            .placeholder("1Ti")
            .value(&s(rules, "capacity"))
            .hint("With the overcommit limit, claims past it are refused.")
            .half(),
    ];
    let mut f = Form::new("kube-class", &format!("Rules for {name}"), "PUT", format!("{}/settings", base(v)), fields);
    f.submit = "Save Rules".into();
    f.data = json!({"name": name, "settings": v.settings()});
    f.shape = |f, body| {
        let mut st = f.data["settings"].clone();
        let name = s(&f.data, "name");
        if !st["storageClasses"].is_object() {
            st["storageClasses"] = json!({});
        }
        st["storageClasses"][&name] = json!({"disabled": !on(f, "Offer this class"), "accessModes": picked(f, "Access modes it supports"), "maxSize": val(f, "Largest claim"), "capacity": val(f, "Capacity behind it")});
        *body = st;
    };
    f.saved = Some(reload);
    f
}

fn claim_form(v: &View) -> Form {
    let classes = v.get("/storageclasses").as_array().cloned().unwrap_or_default();
    let default = classes.iter().find(|c| c["default"] == true).map(|c| format!("Default ({})", s(c, "name"))).unwrap_or_else(|| "Default (none set)".into());
    let mut o = vec![(String::new(), default)];
    o.extend(classes.iter().map(|c| (s(c, "name"), format!("{} · {}", s(c, "name"), s(c, "provisioner")))));
    let modes = ["ReadWriteOnce", "ReadOnlyMany", "ReadWriteMany", "ReadWriteOncePod"];
    let words = ["One node reads and writes", "Many nodes read", "Many nodes read and write", "One pod reads and writes"];
    let mut access = checks("accessModes", "", modes.iter().map(|m| (m.to_string(), m.to_string())).collect(), &["ReadWriteOnce".into()]);
    access.notes = words.iter().map(|w| w.to_string()).collect();
    let fields = vec![
        select("", "Namespace", ns_choices(v), &first_ns(v)).half(),
        Field::text("name", "Name").required().half(),
        select("storageClass", "Storage class", o, "").half(),
        Field::text("size", "Size").required().value("10Gi").hint("Such as 10Gi or 500Mi.").half(),
        legend(""),
        legend("Access"),
        access,
        check("", "Raw block device", "For software that manages its own disk format.", false),
    ];
    let mut f = Form::new("kube-claim", "Create Volume Claim", "POST", format!("{}/namespaces/{}/claims", base(v), enc(&first_ns(v))), fields);
    f.submit = "Create Claim".into();
    f.data = json!({"base": base(v)});
    f.ready = |f| f.fields.iter().any(|x| x.key == "accessModes" && x.picked.contains(&true));
    f.data["classes"] = json!(classes);
    f.adjust = |f| {
        let ns = chosen(f, "Namespace");
        f.path = format!("{}/namespaces/{}/claims", s(&f.data, "base"), enc(&ns));
        // The class chosen (or the default) says what it can do, as the web's.
        let pick = chosen(f, "Storage class");
        let sc =
            f.data["classes"].as_array().and_then(|l| l.iter().find(|c| if pick.is_empty() { c["default"] == true } else { s(c, "name") == pick })).cloned();
        let words = ["One node reads and writes", "Many nodes read", "Many nodes read and write", "One pod reads and writes"];
        let about = sc.as_ref().map(|c| {
            format!(
                "{} {}{}",
                s(c, "name"),
                if c["expansion"] == true { "can grow claims later" } else { "cannot grow claims later; choose the size you need" },
                if s(c, "bindingMode") == "WaitForFirstConsumer" { ", and creates the volume when a pod first uses it." } else { "." }
            )
        });
        let max = sc.as_ref().map(|c| s(c, "maxSize")).unwrap_or_default();
        for x in f.fields.iter_mut() {
            if x.item == 6 && x.label.is_empty() {
                x.hint = about.clone().unwrap_or_default();
                x.hidden = about.is_none();
            }
            if x.key == "size" {
                x.hint = if max.is_empty() { "Such as 10Gi or 500Mi.".into() } else { format!("At most {max}.") };
            }
            if x.key == "accessModes" {
                if let Kind::Checks(o) = &x.kind {
                    let shut: Vec<bool> = o.iter().map(|m| sc.as_ref().is_some_and(|c| !strs(&c["accessModes"]).contains(&m.0))).collect();
                    for (i, off) in shut.iter().enumerate() {
                        if *off {
                            x.picked[i] = false;
                        }
                    }
                    x.notes =
                        words
                            .iter()
                            .zip(&shut)
                            .map(|(w, off)| {
                                if *off {
                                    format!("{w} · {} does not support it", sc.as_ref().map(|c| s(c, "name")).unwrap_or_default())
                                } else {
                                    w.to_string()
                                }
                            })
                            .collect();
                    x.offs = shut;
                }
            }
        }
    };
    f.shape = |f, body| body["volumeMode"] = json!(if on(f, "Raw block device") { "Block" } else { "Filesystem" });
    f.saved = Some(reload);
    f
}

fn resize_form(v: &View, x: &Value) -> Form {
    let name = s(x, "name");
    let class = s(x, "storageClass");
    let mut f = Form::new(
        "kube-resize",
        &format!("Resize {name}"),
        "PUT",
        format!("{}/namespaces/{}/claims/{}/size", base(v), enc(&s(x, "namespace")), enc(&name)),
        vec![Field::text("size", "New size").required().value(&if s(x, "capacity").is_empty() { s(x, "requested") } else { s(x, "capacity") })],
    );
    f.intro = format!(
        "Volumes only grow. {} allows it. Some drivers grow the filesystem only when a pod restarts.",
        if class.is_empty() { "The default class".into() } else { class }
    );
    f.submit = "Resize".into();
    f.saved = Some(reload);
    f
}

fn attach_form(v: &View, x: &Value, attach: bool) -> Form {
    let name = s(x, "name");
    let ns = s(x, "namespace");
    let mut fields = vec![select("", "Workload", workload_choices(v, &ns), "").required()];
    if attach {
        fields.extend([
            Field::text("mountPath", "Mount path").required().value("/data").half(),
            Field::text("subPath", "Sub-path").hint("Optional folder inside the volume.").half(),
            Field::text("container", "Container").hint("Empty mounts it in every container.").half(),
            check("readOnly", "Read only", "", false),
        ]);
    }
    let rwo = strs(&x["accessModes"]).iter().any(|m| m == "ReadWriteOnce");
    let mut f = Form::new(
        "kube-attach",
        &if attach { format!("Attach {name} to a Workload") } else { format!("Detach {name}") },
        if attach { "POST" } else { "DELETE" },
        String::new(),
        fields,
    );
    f.intro = if attach {
        format!("The workload rolls out new pods with the volume mounted.{}", if rwo { " This claim can be used by pods on one node only." } else { "" })
    } else {
        "Removes the volume and its mounts from the workload, which rolls out. The claim and its data stay.".into()
    };
    f.submit = if attach { "Attach".into() } else { "Detach".into() };
    f.danger = !attach;
    f.base = json!({"claim": name, "override": false});
    f.data = json!({"base": base(v), "ns": ns, "claim": name, "attach": attach});
    f.adjust = |f| {
        let w = chosen(f, "Workload");
        if let Some((k, n)) = w.split_once('/') {
            let mut p = format!("{}/namespaces/{}/workloads/{}/{}/claims", s(&f.data, "base"), enc(&s(&f.data, "ns")), enc(k), enc(n));
            if f.data["attach"] != true {
                p = format!("{p}/{}", enc(&s(&f.data, "claim")));
            }
            f.path = p;
        }
    };
    f.ready = |f| !chosen(f, "Workload").is_empty();
    f.saved = Some(reload);
    f
}

fn levels_form(v: &View, x: &Value) -> Form {
    let name = s(x, "name");
    let o: Vec<(String, String)> = LEVELS
        .iter()
        .map(|l| {
            (
                l.to_string(),
                match *l {
                    "privileged" => "Privileged",
                    "baseline" => "Baseline",
                    "restricted" => "Restricted",
                    _ => "None",
                }
                .to_string(),
            )
        })
        .collect();
    let mut fields = vec![
        select("enforce", "Enforce", o.clone(), &s(x, "enforce")),
        select("warn", "Warn", o.clone(), &s(x, "warn")).hint("People applying workloads see a warning."),
        select("audit", "Record", o, &s(x, "audit")).hint("Breaches go to the cluster's audit log."),
    ];
    let findings: Vec<String> =
        x["findings"].as_array().into_iter().flatten().take(8).map(|f| format!("{}: {}", s(f, "pod"), strs(&f["issues"]).join("; "))).collect();
    let mut impact = note("_impact", "", "");
    impact.hint = findings.join("\n");
    fields.push(impact);
    let mut f = Form::new("kube-levels", &format!("Pod Security for {name}"), "PUT", format!("{}/namespaces/{}/podsecurity", base(v), enc(&name)), fields);
    f.submit = "Save Levels".into();
    f.data = json!({"n": x["findings"].as_array().map_or(0, Vec::len)});
    f.adjust = |f| {
        let e = chosen(f, "Enforce");
        let n = f.data["n"].as_i64().unwrap_or(0);
        let about = match e.as_str() {
            "privileged" => "Anything runs.",
            "baseline" => "No privileged containers, host namespaces, host paths or ports, or added capabilities beyond the defaults.",
            "restricted" => "Baseline, plus non-root users, no privilege escalation, all capabilities dropped and the RuntimeDefault seccomp profile.",
            _ => "No label; the cluster's default applies.",
        };
        if let Some(x) = f.field("enforce") {
            x.hint = about.into();
        }
        let shown = (e == "baseline" || e == "restricted") && n > 0;
        if let Some(x) = f.field("_impact") {
            x.hidden = !shown;
            x.label = format!("{n} running pod{} break{} this level", if n == 1 { "" } else { "s" }, if n == 1 { "s" } else { "" });
        }
    };
    f.saved = Some(reload);
    f
}

fn policy_form(v: &View, x: Option<&Value>) -> Form {
    let p = v.get("/policies");
    let x = x.cloned().unwrap_or(json!({"template": "require-limits", "engine": "vap", "action": "deny", "enabled": true}));
    let editing = x["id"].is_string();
    let templates: Vec<(String, String)> = p["templates"].as_array().into_iter().flatten().map(|t| (s(t, "id"), s(t, "name"))).collect();
    let engines = &p["engines"];
    let mut fields = vec![];
    if !editing {
        fields.push(Field::text("name", "Name").required().hint("Lowercase letters, digits and dashes."));
    }
    fields.push(select("template", "Rule", templates, &s(&x, "template")));
    for t in p["templates"].as_array().into_iter().flatten() {
        for prm in t["params"].as_array().into_iter().flatten() {
            let mut f = Field::new("", &s(prm, "label"), Kind::Multi).hint(&s(prm, "help")).value(&strs(&x["params"][s(prm, "name")]).join("\n"));
            f.rows = 3;
            f.group = "param";
            f.setting = format!("{}:{}", s(t, "id"), s(prm, "name"));
            fields.push(f);
        }
    }
    let vap_hint = if engines["vap"]["available"] == true {
        "ValidatingAdmissionPolicy, built into Kubernetes 1.30 and later.".to_string()
    } else {
        s(&engines["vap"], "reason")
    };
    let mut engine = Field::new("engine", "Engine", Kind::Radio(pairs(&[("vap", "Kubernetes admission"), ("gatekeeper", "Gatekeeper")])));
    engine.notes = vec![
        vap_hint,
        if engines["gatekeeper"]["available"] == true {
            "OPA Gatekeeper constraints; violations of running objects are counted.".to_string()
        } else {
            s(&engines["gatekeeper"], "reason")
        },
    ];
    engine.offs = vec![engines["vap"]["available"] != true, engines["gatekeeper"]["available"] != true];
    fields.push(engine);
    let mut custom = Field::new("custom", "YAML", Kind::Multi).value(&s(&x, "custom"));
    custom.rows = 8;
    custom.mono = true;
    fields.push(custom);
    fields.push(select(
        "action",
        "On breach",
        pairs(&[("deny", "Refuse the request"), ("warn", "Allow it with a warning"), ("audit", "Allow it and record the breach")]),
        &s(&x, "action"),
    ));
    let mut spaces = checks("namespaces", "Namespaces", v.namespaces().iter().map(|n| (n.clone(), n.clone())).collect(), &strs(&x["namespaces"]))
        .hint("None chosen applies the policy everywhere but kube-system.");
    spaces.item = 8;
    fields.push(spaces);
    // What Preview YAML shows: what would be applied, read only.
    let mut preview = Field::new("", "Preview", Kind::Multi);
    preview.rows = 10;
    preview.mono = true;
    preview.disabled = true;
    preview.hidden = true;
    fields.push(preview);
    let mut f = if editing {
        Form::new("kube-policy", &format!("Edit {}", s(&x, "name")), "PUT", format!("{}/policies/{}", base(v), enc(&s(&x, "id"))), fields)
    } else {
        Form::new("kube-policy", "Add an Admission Policy", "POST", format!("{}/policies", base(v)), fields)
    };
    f.wide = true;
    f.submit = if editing { "Save and Apply".into() } else { "Add and Apply".into() };
    f.buttons = vec![("kube-policy-preview", "Preview YAML".into())];
    f.buttons_right = true;
    f.button_leads = vec![""];
    if let Some(e) = f.field("engine") {
        e.choose(&if s(&x, "engine").is_empty() { "vap".to_string() } else { s(&x, "engine") });
    }
    f.base = json!({"enabled": x["enabled"] != false, "dryRun": false, "name": s(&x, "name")});
    f.data = json!({"templates": p["templates"].clone(), "engines": engines.clone()});
    f.adjust = |f| {
        let t = chosen(f, "Rule");
        let about = f.data["templates"].as_array().and_then(|l| l.iter().find(|x| s(x, "id") == t)).map(|x| s(x, "description")).unwrap_or_default();
        if let Some(x) = f.field("template") {
            x.hint = about;
        }
        for x in f.fields.iter_mut() {
            if x.group == "param" {
                x.hidden = !x.setting.starts_with(&format!("{t}:"));
            }
            if x.key == "custom" {
                x.hidden = t != "custom";
            }
        }
    };
    f.ready = |f| {
        let e = chosen(f, "Engine");
        f.data["engines"][&e]["available"] == true
    };
    f.shape = |f, body| {
        let t = chosen(f, "Rule");
        let mut params = serde_json::Map::new();
        for x in &f.fields {
            if x.group == "param" {
                if let Some(k) = x.setting.strip_prefix(&format!("{t}:")) {
                    params.insert(k.to_string(), json!(x.value.split_whitespace().collect::<Vec<_>>()));
                }
            }
        }
        body["params"] = Value::Object(params);
    };
    f.saved = Some(reload);
    f
}

/// `--demo`: a dialog over the page, by name.
pub fn demo(which: &str) -> Option<Form> {
    let v = super::view();
    let row = |id: &str, i: i32| super::row_of(id, i);
    let f: Value = serde_json::from_str(include_str!("../kube-demo.json")).unwrap_or_default();
    Some(match which {
        "kube-drain" => drain_form(&v, "node-b"),
        "kube-ns-new" => namespace_form(&v, None),
        "kube-quota" => namespace_form(&v, Some(&row("ns", 0))),
        "kube-who" => who_form(&v, &row("ns", 0)),
        "kube-give" => give_form(&v),
        "kube-scale" => scale_form(&v, &row("applications", 1)),
        "kube-app" => app_form(&v, &row("applications", 1), &f["/namespaces/shop/applications/web"]),
        "kube-release" => release_form(&row("helmReleases", 0), &f["/namespaces/shop/helm/releases/redis"], crate::operations::now()),
        "kube-source" => source_form(&v, &row("helmReleases", 0), &f["/namespaces/shop/helm/releases/redis"]),
        "kube-repo" => repo_form(None),
        "kube-last" => last_sync_form(&row("gitops", 0)),
        "kube-service" => service_form(&v, None),
        "kube-ingress" => ingress_form(&v, None),
        "kube-config" => config_form(&v, "configmaps", &f["/namespaces/shop/configmaps/web-config"], crate::operations::now()),
        "kube-cfg-new" => new_config_form(&v, "Secret"),
        "kube-cfg-values" => values_form(&v, "ConfigMap", &f["/namespaces/shop/configmaps/web-config"]),
        "kube-use" => use_form(&v, "ConfigMap", &f["/namespaces/shop/configmaps/web-config"]),
        "kube-class" => class_form(&v, &row("classes", 1)),
        "kube-claim" => claim_form(&v),
        "kube-resize" => resize_form(&v, &row("claims", 0)),
        "kube-attach" => attach_form(&v, &row("claims", 0), true),
        "kube-levels" => levels_form(&v, &row("podsec", 0)),
        "kube-policy" => policy_form(&v, None),
        _ => return None,
    })
}
