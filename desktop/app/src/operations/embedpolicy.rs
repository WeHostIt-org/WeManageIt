//! Embed Policy (Web Views, administrators), as the web's EmbedPolicy.tsx:
//! who may embed any address, the allowed hosts, whether plain http://
//! addresses are allowed and whether WeManageIt checks pages, saved with
//! **Save Policy**. All native.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{arr, data, demo_data, page_data};
use crate::kube::tabs::{area, choose, muted, switch};
use crate::kube::{act, row, sec, t, Cx};
use crate::TableCell;

/// The roles that may embed any address, as the web's select.
const ROLES: [(&str, &str); 3] = [("viewer", "Everyone"), ("operator", "Operators and administrators"), ("admin", "Administrators only")];

thread_local! {
    /// What is being changed (role, hosts, http, probe); absent is as saved.
    static DRAFT: RefCell<Value> = const { RefCell::new(Value::Null) };
    /// The last save's error, and whether it saved.
    static STATE: RefCell<(String, bool)> = const { RefCell::new((String::new(), false)) };
}

// ---- Data ------------------------------------------------------------------------------

pub async fn extra(client: &wemanageit::Client) -> Value {
    match client.call("GET", "/api/web-views/settings", &[], None).await {
        Ok(v) => json!({ "error": "", "policy": v }),
        Err(e) => json!({ "error": crate::pages::explain(&e), "policy": null }),
    }
}

pub fn demo_extra() -> Value {
    json!({ "error": "", "policy": demo_data()["/web-views/settings"] })
}

pub fn demo_view(_which: &str) {
    DRAFT.with(|d| *d.borrow_mut() = Value::Null);
    STATE.with(|x| *x.borrow_mut() = Default::default());
}

fn page(app: &crate::App) -> Option<Value> {
    page_data(app).map(|(_, x)| x)
}

/// The policy as the web's readPolicy fills it in.
#[derive(Clone, PartialEq, Debug)]
struct Policy {
    role: String,
    hosts: String,
    http: bool,
    probe: bool,
}

impl Policy {
    fn saved(p: &Value) -> Policy {
        let role = s(p, "anyUrlRole");
        Policy {
            role: if role == "operator" || role == "admin" { role.into_owned() } else { "viewer".into() },
            hosts: arr(&p["allowedHosts"]).iter().filter_map(Value::as_str).collect::<Vec<_>>().join("\n"),
            http: p["allowHttp"].as_bool() != Some(false),
            probe: p["probe"].as_bool() != Some(false),
        }
    }
    fn now(p: &Value) -> Policy {
        let v = Policy::saved(p);
        DRAFT.with(|d| {
            let d = d.borrow();
            Policy {
                role: d["role"].as_str().map_or(v.role, str::to_string),
                hosts: d["hosts"].as_str().map_or(v.hosts, str::to_string),
                http: d["http"].as_bool().unwrap_or(v.http),
                probe: d["probe"].as_bool().unwrap_or(v.probe),
            }
        })
    }
    /// The body to save, as the web's: hosts split at spaces, commas and lines.
    fn body(&self, p: &Value) -> Value {
        let hosts: Vec<&str> = self.hosts.split(|c: char| c.is_whitespace() || c == ',').filter(|h| !h.is_empty()).collect();
        json!({
            "anyUrlRole": self.role,
            "allowedHosts": hosts,
            "allowHttp": self.http,
            "probe": self.probe,
            "version": p["version"].as_i64().unwrap_or(1),
            "updatedAt": p["updatedAt"],
        })
    }
}

fn set_draft(key: &str, v: Value) {
    DRAFT.with(|d| d.borrow_mut()[key] = v);
    STATE.with(|x| x.borrow_mut().1 = false);
}

// ---- The page --------------------------------------------------------------------------

fn policy_sec(p: &Value) -> crate::KSec {
    let now = Policy::now(p);
    let at = ROLES.iter().position(|r| r.0 == now.role).unwrap_or(0);
    let mut rows = vec![
        choose(
            "Who May Embed Any Address",
            &ROLES.iter().map(|r| r.1.to_string()).collect::<Vec<_>>(),
            at,
            "Everyone else may embed the allowed hosts below, your Servers' own addresses and WeManageIt's. Container pages found on Servers follow each person's access to that Server.",
        ),
        area(
            "Allowed Hosts",
            &now.hosts,
            "One per line: a host such as status.example.com, or *.example.com for every host under it. Add your reverse proxy's domains here.",
        ),
        switch(
            "Allow Plain http:// Addresses",
            "Many self-hosted apps have no certificate. When WeManageIt itself is served over https://, browsers open http:// pages in their own tab instead.",
            now.http,
        ),
        switch(
            "Let WeManageIt Check Pages",
            "WeManageIt fetches a page when it is added to read its title and icon, and to see whether it refuses to be framed, so the board can say so instead of showing a blank tile. It never connects to loopback, link-local or cloud metadata addresses.",
            now.probe,
        ),
        muted("Pages already on boards stay when the policy tightens; they show as blocked until the policy allows them again."),
    ];
    // The hosts box is five lines tall, as the web's.
    rows[1].pick = 126;
    // The form keeps two thirds of the panel, as the web's.
    let widths: Vec<f32> = (0..rows.len()).flat_map(|i| [i as f32, -3.0, -1.0]).collect();
    let mut k = sec("ep-policy", 7, "What People May Embed");
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 3;
    let (_, saved) = STATE.with(|x| x.borrow().clone());
    if saved {
        k.meta = "Saved".into();
    }
    k.buttons = super::model(vec![act("ep-save", "Save Policy", true)]);
    k.foot = true;
    k
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{notice, one};
    let (_, x) = data(p);
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(EMBED_POLICY.title.into());
    let mut bands = vec![];
    let mut error = STATE.with(|e| e.borrow().0.clone());
    if error.is_empty() {
        error = s(&x, "error").into_owned();
    }
    if !error.is_empty() {
        bands.push(one(notice(&error, 3)));
    }
    let policy = &x["policy"];
    let meta = if policy.is_object() {
        let at = s(policy, "updatedAt");
        if at.is_empty() {
            String::new()
        } else {
            format!("Changed {}", crate::infra::ago(&at, super::now()))
        }
    } else {
        String::new()
    };
    if policy.is_object() {
        bands.push(one(policy_sec(policy)));
    } else if error.is_empty() {
        let mut k = sec("ep-loading", 5, "");
        k.rows = super::model(vec![row(vec![t("Loading the policy…").tone(23)])]);
        bands.push(one(k));
    }
    crate::panels::show(st, "embed-policy", &meta, vec![], bands);
}

// ---- Clicks ----------------------------------------------------------------------------

fn save(app: &crate::App, p: &Value) {
    let Some(client) = app.client() else { return };
    let body = Policy::now(p).body(p);
    STATE.with(|x| *x.borrow_mut() = Default::default());
    app.rt.spawn(async move {
        let r = client.call("PUT", "/api/web-views/settings", &[], Some(body)).await.map_err(|e| crate::pages::explain(&e));
        crate::on_ui(move |app, _| {
            match r {
                Ok(_) => {
                    DRAFT.with(|d| *d.borrow_mut() = Value::Null);
                    STATE.with(|x| *x.borrow_mut() = (String::new(), true));
                }
                Err(e) => STATE.with(|x| *x.borrow_mut() = (e, false)),
            }
            super::checkouts::again(app);
        });
    });
}

pub fn header(_app: &crate::App, _id: &str) -> bool {
    false
}

pub fn panel_act(app: &Rc<crate::App>, _sid: &str, id: &str, row: i32, _item: i32) {
    let Some(x) = page(app) else { return };
    let p = &x["policy"];
    if !p.is_object() {
        return;
    }
    match (id, row) {
        ("ep-save", _) => save(app, p),
        ("toggle", 2) => {
            set_draft("http", json!(!Policy::now(p).http));
            app.render();
        }
        ("toggle", 3) => {
            set_draft("probe", json!(!Policy::now(p).probe));
            app.render();
        }
        _ => {}
    }
}

/// No dialogs in the demo.
pub fn demo_form(_id: &str) -> Option<crate::forms::Form> {
    None
}

/// Choosing who may embed any address.
pub fn pick(app: &crate::App, _sid: &str, _id: &str, i: i32) {
    if let Some(r) = ROLES.get(i.max(0) as usize) {
        set_draft("role", json!(r.0));
        app.render();
    }
}

/// Typing the allowed hosts.
pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    if sid == "ep-policy" && row == 1 {
        set_draft("hosts", json!(text));
        app.render();
    }
}

fn cells(_v: &Value, _now: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _now: i64) -> Side {
    Side::default()
}

pub static EMBED_POLICY: Spec = Spec {
    slug: "embed-policy",
    crumb: "Web Views › Embed Policy",
    title: "Embed Policy",
    description: "",
    tab_names: &[],
    // The tab's list goes unused: the page reads its own (extra).
    tabs: &[Tab {
        path: "/api/web-views/settings",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Policy", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "",
        body: None,
        chart: None,
        demo: || json!([[]]),
    }],
    web: "/#Embed%20policy",
    live: "",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_and_saves_as_the_web() {
        let p = json!({"anyUrlRole": "operator", "allowedHosts": ["grafana.lan", "*.home.arpa"], "allowHttp": false, "version": 3});
        let v = Policy::saved(&p);
        assert_eq!(v, Policy { role: "operator".into(), hosts: "grafana.lan\n*.home.arpa".into(), http: false, probe: true });
        let typed = Policy { hosts: "a.example.com, b.example.com\n\n c.lan ".into(), ..v };
        let body = typed.body(&p);
        assert_eq!(body["allowedHosts"], json!(["a.example.com", "b.example.com", "c.lan"]));
        assert_eq!(body["version"], 3);
        assert_eq!(Policy::saved(&json!({})).role, "viewer");
    }
}
