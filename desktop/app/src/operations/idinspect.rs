//! Identity & Access › Who Can Access, as the web's: look up an
//! operation (searched by what it does or its API path) or an automation
//! workspace, and see who can, why, and who is blocked.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s};
use crate::kube::tabs::{choose, input};
use crate::kube::{one, row, sec, t, table, Cx};

#[derive(Default, Clone)]
struct State {
    /// 0 an operation, 1 an automation workspace.
    mode: usize,
    query: String,
    /// The workspace chosen (0: Choose…).
    chosen: usize,
    result: Value,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
}

fn state() -> State {
    STATE.with(|x| x.borrow().clone())
}

fn edit(f: impl FnOnce(&mut State)) {
    STATE.with(|x| f(&mut x.borrow_mut()));
}

pub async fn extra(client: &wemanageit::Client, out: &mut Value) {
    let get = |p: &'static str| async move { client.call("GET", p, &[], None).await.unwrap_or(Value::Null) };
    out["accessOps"] = get("/api/authentication/access").await;
    // Workspaces are optional context; a standalone app has none.
    if crate::nav::serves_module("workspaces") {
        out["workspaces"] = get("/api/workspaces").await;
    }
}

/// The operations matching what is typed, at most 12, as the web's.
fn matches(extra: &Value, query: &str) -> Vec<Value> {
    let q = query.trim().to_lowercase();
    if q.is_empty() {
        return vec![];
    }
    list(extra, "accessOps")
        .iter()
        .filter(|o| format!("{} {} {}", s(o, "title"), s(o, "method"), s(o, "path")).to_lowercase().contains(&q))
        .take(12)
        .cloned()
        .collect()
}

pub fn bands(extra: &Value) -> Vec<crate::KBand> {
    let st = state();
    let mut k = sec("idwho", 2, "Who Can…");
    let look = choose("Look up", &["An operation".to_string(), "An automation workspace".to_string()], st.mode, "");
    let second = if st.mode == 0 {
        input("Operation", &st.query, "restart a container", "Search by what it does or its API path.")
    } else {
        let mut names = vec!["Choose…".to_string()];
        names.extend(list(extra, "workspaces").iter().map(|w| s(w, "name").into_owned()));
        choose("Workspace", &names, st.chosen, "")
    };
    k.bar = super::model(vec![look, second]);
    if st.mode == 0 {
        k.rows = super::model(
            matches(extra, &st.query)
                .iter()
                .map(|o| {
                    let mut c = t(s(o, "title").into_owned()).link();
                    c.sub = format!("{} {} · needs {}", s(o, "method"), s(o, "path"), s(o, "access")).into();
                    row(vec![c])
                })
                .collect(),
        );
    }
    let mut bands = vec![one(k)];
    let r = &st.result;
    if r.is_object() {
        let holders = list(r, "holders");
        let blocked = list(r, "blocked");
        let workspace = s(r, "access") == "workspace";
        let rows = holders
            .iter()
            .map(|h| (h, false))
            .chain(blocked.iter().map(|h| (h, true)))
            .map(|(h, is_blocked)| {
                let mut who = t(s(h, "username").into_owned()).link();
                if is_blocked {
                    who.sub = format!("Blocked: {}", s(h, "status")).into();
                }
                let mut why = t(s(h, "via").into_owned());
                if !s(h, "expires").is_empty() {
                    why.sub = format!("Account expires {}", crate::infra::ago(&s(h, "expires"), super::now())).into();
                }
                row(vec![who, why, t(if workspace { "—".to_string() } else { n(h, "keys").to_string() })])
            })
            .collect();
        let mut res = table(sec("idwho-result", 0, &s(r, "resource")), &["Person", "Why", "API keys"], &[0.25, 0.6, 0.15], rows);
        res.meta = format!("{} can · {} blocked", holders.len(), blocked.len()).into();
        let notes: Vec<String> = list(r, "notes").iter().filter_map(|x| x.as_str().map(|x| format!("• {x}"))).collect();
        res.note = notes.join("\n").into();
        bands.push(one(res));
    }
    bands
}

fn data(app: &crate::App) -> Option<Value> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(p.chart.clone().unwrap_or(Value::Null)) } else { None }).flatten()
}

fn inspect(app: &crate::App, query: Vec<(&'static str, String)>) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let q: Vec<(&str, &str)> = query.iter().map(|(k, v)| (*k, v.as_str())).collect();
        let r = client.call("GET", "/api/authentication/access", &q, None).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => {
                edit(|st| st.result = v);
                app.render();
            }
            Err(e) => {
                edit(|st| st.result = Value::Null);
                app.summary(crate::pages::explain(&e));
            }
        });
    });
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32) -> bool {
    if !sid.starts_with("idwho") {
        return false;
    }
    let Some(extra) = data(app) else { return true };
    let i = row.max(0) as usize;
    match (sid, id) {
        ("idwho", "link") => {
            if let Some(o) = matches(&extra, &state().query).get(i) {
                let q = vec![("method", s(o, "method").into_owned()), ("path", s(o, "path").into_owned())];
                edit(|st| st.query.clear());
                inspect(app, q);
                app.render();
            }
        }
        ("idwho-result", "link") => {
            let r = state().result;
            let all: Vec<Value> = list(&r, "holders").iter().chain(list(&r, "blocked").iter()).cloned().collect();
            if let Some(h) = all.get(i) {
                super::identity::open(app, &s(h, "userId"));
            }
        }
        _ => {}
    }
    true
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) -> bool {
    if sid != "idwho" {
        return false;
    }
    let i = i.max(0) as usize;
    match id {
        "row-0" => edit(|st| {
            st.mode = i.min(1);
            st.result = Value::Null;
        }),
        "row-1" => {
            edit(|st| st.chosen = i);
            if i > 0 {
                if let Some(w) = data(app).and_then(|e| list(&e, "workspaces").get(i - 1).cloned()) {
                    inspect(app, vec![("workspace", s(&w, "id").into_owned())]);
                }
            }
        }
        _ => {}
    }
    app.render();
    true
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) -> bool {
    if sid != "idwho" || row != 1 {
        return sid == "idwho";
    }
    edit(|st| st.query = text.to_string());
    app.render();
    true
}

pub fn demo_extra(out: &mut Value) {
    out["accessOps"] = json!([
        {"method": "POST", "path": "/api/containers/{id}/restart", "title": "Restart a container", "access": "operator"},
        {"method": "POST", "path": "/api/stacks/{name}/restart", "title": "Restart a stack", "access": "operator"},
        {"method": "DELETE", "path": "/api/backups/{name}", "title": "Delete a backup", "access": "admin"}
    ]);
    if out["workspaces"].is_null() {
        out["workspaces"] = json!([{"id": "w1", "name": "Production"}]);
    }
}

/// identity~w:<query>[/result] opens Who Can Access so (demo shots).
pub fn demo_state(view: &str) {
    let (q, shown) = view.split_once('/').map_or((view, false), |(a, _)| (a, true));
    edit(|st| {
        st.query = q.replace('+', " ");
        if shown {
            st.result = json!({
                "resource": "POST /api/containers/{id}/restart", "access": "operator",
                "holders": [
                    {"userId": "u1", "username": "kim", "role": "admin", "source": "manual", "via": "Administrator: can do everything", "expires": null, "status": "active", "keys": 1},
                    {"userId": "u2", "username": "kyle", "role": "operator", "source": "provider:p1", "via": "Operator, from the Example SSO mapping (group ops)", "expires": "2026-12-20T10:00:00Z", "status": "active", "keys": 0}
                ],
                "blocked": [{"userId": "u7", "username": "ola", "role": "operator", "source": "manual", "via": "Operator", "expires": null, "status": "suspended", "keys": 0}],
                "notes": ["Servers can narrow this with their own agent options."]
            });
        }
    });
}
