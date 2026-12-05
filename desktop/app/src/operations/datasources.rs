//! Data Sources (Observe), as the web's page: the built-in WeManageIt
//! sources and external ones with their health. Explore opens Explore (a
//! rich editor) in the embedded web view; Test, Add a Data Source (by kind)
//! and Edit are native, with the kind's settings, its credentials (sealed:
//! a stored one shows "Stored" and is never read back), private network
//! and agent access, a plugin connection, and who may query it. Deleting a
//! source, and removing a stored credential, open the browser.

use std::cell::RefCell;
use std::collections::HashMap;
use std::rc::Rc;

use serde_json::{json, Map, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{row, sec, t, Cx};
use crate::TableCell;

/// Lucide's telescope.
const TELESCOPE: &str = "m10.065 12.493-6.18 1.318a.934.934 0 0 1-1.108-.702l-.537-2.15a1.07 1.07 0 0 1 .691-1.265l13.504-4.44 M13.56 11.747l4.332-.924 M16 21l-3.105-6.21 M16.485 5.94a2 2 0 0 1 1.455-2.425l1.09-.272a1 1 0 0 1 1.212.727l1.515 6.06a1 1 0 0 1-.727 1.213l-1.09.272a2 2 0 0 1-2.425-1.455z M6.158 8.633l1.114 4.456 M8 21l3.105-6.21 M10 13a2 2 0 1 0 4 0a2 2 0 1 0 -4 0";

thread_local! {
    /// What Test said, by source uid (the web's tested).
    static TESTED: RefCell<HashMap<String, String>> = RefCell::new(HashMap::new());
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let get = |p: &'static str| async move { client.call("GET", p, &[], None).await.ok() };
    // Plugins only where the edition runs them.
    let plugins = if crate::nav::serves_module("plugins") { get("/api/plugins").await.unwrap_or(json!([])) } else { json!([]) };
    // The secret field names and the stored flags are kept: the page reads
    // them whole, not through the catalog's scrubbed list.
    json!({
        "sources": get("/api/observe/datasources").await.unwrap_or(Value::Null),
        "kinds": get("/api/observe/datasource-kinds").await.unwrap_or(Value::Null),
        "environments": get("/api/environments").await.unwrap_or(json!([])),
        "groups": get("/api/iam/groups").await.unwrap_or(json!([])),
        "users": get("/api/users").await.unwrap_or(json!([])),
        "plugins": plugins,
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let envs: Value = serde_json::from_str(include_str!("../environments-demo.json")).unwrap_or_default();
    // Groups, people and plugins as the web harness serves them.
    json!({
        "sources": d["/observe/datasources"],
        "kinds": d["/observe/datasource-kinds"],
        "environments": envs["environments"],
        "groups": [
            { "id": "everyone", "name": "Everyone" },
            { "id": "grp1", "name": "Platform" },
            { "id": "grp2", "name": "Media team" },
        ],
        "users": [{ "id": "u1", "username": "kyle" }, { "id": "u2", "username": "kim" }],
        "plugins": [
            { "id": "proxmox-ve", "manifest": { "name": "Proxmox VE" } },
            { "id": "restic-rest", "manifest": { "name": "Restic REST Server" } },
            { "id": "mailcow", "manifest": { "name": "Mailcow" } },
        ],
    })
}

/// The sources: the page's own read (with the stored flags), else the list.
fn sources(list: Vec<Value>, x: &Value) -> Vec<Value> {
    if x["sources"].is_array() {
        arr(&x["sources"])
    } else {
        list
    }
}

fn ago(iso: &str) -> String {
    crate::infra::ago(iso, super::now())
}

/// The web's healthStatus: the unframed Status tone and its words.
fn health(h: &Value, builtin: bool) -> (i32, String) {
    if builtin {
        return (26, "Built in".into());
    }
    match h["ok"].as_bool() {
        None => (29, "Not tested yet".into()),
        Some(true) => (26, "Working".into()),
        Some(false) => {
            let n = h["failures"].as_i64().unwrap_or(0);
            (28, if n > 1 { format!("Failing ({n} checks)") } else { "Failing".into() })
        }
    }
}

fn kind_name(x: &Value, id: &str) -> String {
    arr(&x["kinds"]).iter().find(|k| s(k, "id") == id).map(|k| s(k, "name").into_owned()).unwrap_or_else(|| id.to_string())
}

/// The kinds a source can be added as (the built-in ones are not).
fn kinds(x: &Value) -> Vec<Value> {
    arr(&x["kinds"]).into_iter().filter(|k| k["builtin"].as_bool() != Some(true)).collect()
}

fn line(text: impl Into<String>) -> crate::KLine {
    let text: String = text.into();
    crate::KLine { kind: 3, text: text.into(), ..Default::default() }
}

// ---- The page -----------------------------------------------------------------------

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (list, x) = data(p);
    let all = sources(list, &x);
    let admin = super::is_admin(st);
    st.set_list_crumbs(crate::kube::strings(&["Observe".into(), "Data Sources".into()]));
    st.set_list_title(DATASOURCES.title.into());
    let loaded = x["sources"].is_array() || p.items.first().is_some_and(Value::is_array);
    let mut bands = vec![];
    if loaded && all.is_empty() {
        let mut e = sec("ds-empty", 14, "No Data Sources You May Query");
        e.note = "An administrator can grant your groups access.".into();
        bands.push(crate::kube::one(e));
    } else if !all.is_empty() {
        let tested = TESTED.with(|t| t.borrow().clone());
        let rows = all
            .iter()
            .map(|d| {
                let builtin = d["builtin"].as_bool() == Some(true);
                let mut detail = s(d, "uid").into_owned();
                if !s(d, "provisionedFrom").is_empty() {
                    detail.push_str(&format!(" · provisioned from {}", s(d, "provisionedFrom")));
                }
                if !s(d, "url").is_empty() {
                    detail.push_str(&format!(" · {}", s(d, "url")));
                }
                let (tone, word) = health(&d["health"], builtin);
                let mut lines = vec![];
                if !s(&d["health"], "error").is_empty() {
                    lines.push(line(s(&d["health"], "error").into_owned()));
                }
                if !s(&d["health"], "at").is_empty() {
                    lines.push(line(format!("Checked {}", ago(&s(&d["health"], "at")))));
                }
                if let Some(said) = tested.get(s(d, "uid").as_ref()) {
                    lines.push(line(said.clone()));
                }
                let mut h = t(word).tone(tone);
                h.lines = super::model(lines);
                let default = if d["isDefault"].as_bool() == Some(true) { t("Default").tone(29) } else { t("") };
                // Explore, and Test for an administrator.
                let mut first = t("");
                first.button = "Explore".into();
                first.lead = TELESCOPE.into();
                if !builtin && admin {
                    first.button2 = "Test".into();
                    first.plain2 = true;
                }
                // Edit and Delete where the administrator may change it.
                let mut second = t("");
                if !builtin && admin && d["canEdit"].as_bool() == Some(true) {
                    second.button = "Edit".into();
                    second.button2 = "Delete".into();
                    second.plain2 = true;
                }
                let kind = if builtin { crate::nav::product() } else { kind_name(&x, &s(d, "kind")) };
                row(vec![t(s(d, "name").into_owned()).bold().sub(detail), t(kind), h, default, first, second])
            })
            .collect();
        let mut k =
            crate::kube::table(sec("ds-list", 0, "Sources"), &["Name", "Kind", "Health", "Default", "", ""], &[0.24, 0.1, 0.18, 0.09, 0.18, 0.21], rows);
        k.meta = all.len().to_string().into();
        bands.push(crate::kube::one(k));
    }
    let head = if admin {
        vec![crate::ActionItem { id: "ds-new".into(), label: "Add a Data Source".into(), primary: true, needs_row: false, danger: false }]
    } else {
        vec![]
    };
    crate::panels::show(st, "datasources", DATASOURCES.description, head, bands);
}

/// The query Explore starts with for a source (the web's newTarget).
fn new_target(d: &Value) -> Value {
    let lang = s(d, "queryLanguage").into_owned();
    let mut t = json!({ "refId": "A", "datasource": { "uid": d["uid"], "type": d["kind"] } });
    if lang == "promql" || lang == "logql" {
        t["expr"] = json!("");
    }
    if lang == "traceql" {
        t["limit"] = json!(20);
    }
    if s(d, "uid") == "wmi-profiles" || s(d, "kind") == "pyroscope" || lang == "pyroscope" {
        t["profileTypeId"] = json!("");
        t["labelSelector"] = json!("{}");
        t["queryType"] = json!("both");
    }
    if lang == "sql" {
        t["rawSql"] = json!("");
        t["format"] = json!("table");
    }
    t
}

fn explore_hash(d: &Value) -> String {
    format!("/#observe/explore?ds={}&queries={}", crate::search::encode(&s(d, "uid")), crate::search::encode(&json!([new_target(d)]).to_string()))
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "ds-new" {
        return false;
    }
    let Some((_, x)) = page_data(app) else { return true };
    // The web waits for the kinds before it opens the dialog.
    if x["kinds"].is_array() {
        app.open_form(kinds_form(&x));
    }
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    if sid != "ds-list" {
        return;
    }
    let Some((list, x)) = page_data(app) else { return };
    let Some(d) = sources(list, &x).get(row.max(0) as usize).cloned() else { return };
    match (id, item) {
        ("cell-button", 4) => app.open_web(&explore_hash(&d)),
        ("cell-button2", 4) => test(app, &d),
        ("cell-button", 5) => {
            if let Some(k) = kinds(&x).into_iter().find(|k| s(k, "id") == s(&d, "kind")) {
                app.open_form(source_form(Some(&d), &k, &x));
            }
        }
        // Deleting is permanent: in the browser.
        ("cell-button2", 5) => app.open_browser(DATASOURCES.web),
        _ => {}
    }
}

/// Test: Core checks the source; the row says how it went, and the list is
/// read again for its health.
fn test(app: &crate::App, d: &Value) {
    let Some(client) = app.client() else { return };
    let uid = s(d, "uid").into_owned();
    TESTED.with(|t| t.borrow_mut().insert(uid.clone(), "Testing…".into()));
    app.render();
    let path = format!("/api/observe/datasources/{}/test", crate::search::encode(&uid));
    app.rt.spawn(async move {
        let r = client.call("POST", &path, &[], None).await;
        crate::on_ui(move |app, _| {
            let (said, read) = match r {
                Ok(h) if h["ok"].as_bool() == Some(true) => ("Test passed".to_string(), true),
                Ok(h) => (format!("Test failed: {}", s(&h, "error")), true),
                Err(e) => (format!("Test failed: {}", crate::pages::explain(&e)), false),
            };
            TESTED.with(|t| t.borrow_mut().insert(uid, said));
            if read {
                again(app);
            } else {
                app.render();
            }
        });
    });
}

// ---- Add a Data Source: the kinds ------------------------------------------------------

/// What a kind can do, as the web lists it: the capabilities that are on.
fn capabilities(k: &Value) -> String {
    k["capabilities"]
        .as_object()
        .map(|o| o.iter().filter(|(_, v)| v.as_bool() == Some(true)).map(|(c, _)| c.clone()).collect::<Vec<_>>().join(", "))
        .unwrap_or_default()
}

fn kinds_form(x: &Value) -> Form {
    let mut intro = F::new("", "", FK::Note).hint("Choose the kind of source.");
    intro.item = 13;
    let mut fields = vec![intro];
    for k in kinds(x) {
        let caps = capabilities(&k);
        let about = if caps.is_empty() { s(&k, "description").into_owned() } else { format!("{}\n{caps}", s(&k, "description")) };
        let mut c = F::new("", &s(&k, "name"), FK::Note).hint(&about);
        c.button = "Choose".into();
        c.group = "kind";
        fields.push(c);
    }
    let mut f = Form::new("ds-kinds", "Add a Data Source", "GET", String::new(), fields);
    f.wide = true;
    f.submit = String::new();
    f.cancel = "Cancel".into();
    f.data = json!({ "x": x });
    f.act = Some(kinds_act);
    f
}

fn kinds_act(app: &crate::App, i: usize, _which: usize) {
    let chosen = {
        let slot = app.form.borrow();
        let Some(f) = slot.as_ref() else { return };
        let name = f.fields.get(i).map(|x| x.label.clone()).unwrap_or_default();
        let x = f.data["x"].clone();
        kinds(&x).into_iter().find(|k| s(k, "name") == name).map(|k| (k, x))
    };
    if let Some((k, x)) = chosen {
        app.open_form(source_form(None, &k, &x));
    }
}

// ---- Add and Edit: the source ----------------------------------------------------------

/// String(v), as the web shows a setting.
fn shown(v: &Value) -> String {
    match v {
        Value::String(x) => x.clone(),
        Value::Null => String::new(),
        other => other.to_string(),
    }
}

fn words(text: &str) -> F {
    let mut n = F::new("", "", FK::Note).hint(text);
    n.item = 6;
    n
}

fn ids(v: &Value) -> Vec<String> {
    arr(v).iter().filter_map(Value::as_str).map(str::to_string).collect()
}

/// A choice of (value, label) that keeps the current value even when it is
/// not offered, as the web's select state does.
fn keeping(mut options: Vec<(String, String)>, now: &str) -> Vec<(String, String)> {
    if !now.is_empty() && !options.iter().any(|o| o.0 == now) {
        options.push((now.to_string(), now.to_string()));
    }
    options
}

fn source_form(src: Option<&Value>, kind: &Value, x: &Value) -> Form {
    let get = |k: &str| src.map(|d| s(d, k).into_owned()).unwrap_or_default();
    // The web's Tabs: Connection and Access.
    let mut tab = F::new("", "", FK::Radio(vec![("connection".into(), "Connection".into()), ("access".into(), "Access".into())]));
    tab.item = 19;
    let mut note =
        F::new("", "", FK::Note).hint("Changing credentials, private network access, the agent or a plugin connection asks you to confirm your sign-in.");
    note.item = 15;
    let mut fields = vec![tab, note];
    fields.push(F::text("name", "Name").required().value(&get("name")).valid(|t| t.chars().count() <= 120, "Up to 120 characters.").half());
    let url_required = kind["urlRequired"].as_bool() == Some(true);
    if url_required || !get("url").is_empty() {
        let mut u = F::text("url", "Address (URL)").value(&get("url")).placeholder("https://prometheus.example.com").half();
        u.required = url_required;
        fields.push(u);
    }
    // The kind's settings, each where the web's grid puts it.
    let settings = src.map(|d| d["settings"].clone()).filter(Value::is_object).unwrap_or_else(|| json!({}));
    let mut entries = vec![];
    for sf in arr(&kind["settingFields"]) {
        let name = s(&sf, "name").into_owned();
        let label = s(&sf, "label").into_owned();
        let help = s(&sf, "help").into_owned();
        let now = &settings[name.as_str()];
        let ty = s(&sf, "type").into_owned();
        let fl = match ty.as_str() {
            "boolean" => {
                let mut c = F::new("", &label, FK::Check).hint(&help);
                c.on = now.as_bool() == Some(true);
                c
            }
            "select" => {
                let mut o = vec![(String::new(), "Default".to_string())];
                o.extend(arr(&sf["options"]).iter().filter_map(Value::as_str).map(|v| (v.to_string(), v.to_string())));
                let mut c = F::new("", &label, FK::Select(keeping(o, &shown(now)))).hint(&help);
                c.choose(&shown(now));
                c
            }
            "number" => F::new("", &label, FK::Number).hint(&help).value(&shown(now)),
            _ => F::text("", &label).hint(&help).value(&shown(now)),
        };
        entries.push(json!({ "at": fields.len(), "name": name, "type": ty }));
        fields.push(fl.half());
    }
    // Credentials: a stored one shows Stored, with Replace and Remove; the
    // rest are boxes to type a new value in.
    let mut secrets = vec![];
    let names = ids(&kind["secretFields"]);
    if !names.is_empty() {
        let mut l = words("Credentials are sealed when saved and never shown again.");
        l.label = "Credentials".into();
        l.frame = 1;
        l.group = "legend-secrets";
        fields.push(l);
        for n in &names {
            let mut r = F::new("", n, FK::Note);
            r.item = 1;
            r.chips = vec![("Stored".into(), 1)];
            r.button = "Replace".into();
            r.button2 = "Remove".into();
            r.on = src.is_some_and(|d| d["secrets"][n.as_str()].as_bool() == Some(true));
            r.group = "secret-row";
            fields.push(r);
            let mut i = F::new("", n, FK::Secret);
            i.group = "secret";
            secrets.push(json!({ "at": fields.len(), "name": n }));
            fields.push(i);
        }
    }
    let mut private = F::new("allowPrivate", "Allow private network addresses", FK::Check);
    private.on = src.is_some_and(|d| d["allowPrivate"].as_bool() == Some(true));
    fields.push(private);
    let product = crate::nav::product();
    fields.push(words(&format!(
        "{product} refuses loopback, link-local and private addresses by default so a data source cannot be used to reach internal services. Allow it only for a source you run on your own network."
    )));
    let mut via_options = vec![(String::new(), format!("{product} directly"))];
    via_options.extend(
        arr(&x["environments"]).iter().filter(|e| s(e, "kind") != "kubernetes").map(|e| (s(e, "id").into_owned(), format!("The agent on {}", s(e, "name")))),
    );
    let mut via = F::new("viaAgent", "Connect through", FK::Select(keeping(via_options, &get("viaAgent"))))
        .hint("An agent on that Server makes the requests, for sources only it can reach. The agent must run with -plugin-relay.");
    via.choose(&get("viaAgent"));
    fields.push(via);
    let mut default = F::new("isDefault", "Default data source for Explore and new panels", FK::Check);
    default.on = src.is_some_and(|d| d["isDefault"].as_bool() == Some(true));
    fields.push(default);
    // A plugin's connection only where the edition runs plugins.
    if kind["pluginCredentials"].as_bool() == Some(true) && crate::nav::serves_module("plugins") {
        let mut l = words("Instead of entering credentials, reuse a connection an installed plugin already holds. Every use is audited.");
        l.label = "Use a plugin connection".into();
        l.frame = 1;
        l.group = "legend-plugin";
        fields.push(l);
        let mut options = vec![(String::new(), "None".to_string())];
        options.extend(arr(&x["plugins"]).iter().map(|p| {
            let name = s(&p["manifest"], "name");
            (s(p, "id").into_owned(), if name.is_empty() { s(p, "id").into_owned() } else { name.into_owned() })
        }));
        let mut plugin = F::new("pluginId", "Plugin", FK::Select(keeping(options, &get("pluginId")))).half();
        plugin.choose(&get("pluginId"));
        plugin.group = "plugin";
        fields.push(plugin);
        let mut choice = F::new("", "Connection", FK::Select(vec![(String::new(), "The plugin's connection".into())])).half();
        choice.group = "pconn-sel";
        fields.push(choice);
        let mut typed = F::text("", "Connection").placeholder("Connection name").value(&get("pluginConnection")).half();
        typed.group = "pconn-text";
        fields.push(typed);
    }
    // The Access tab.
    let access_at = fields.len();
    fields.push(words("Administrators can always query. Choose the groups and people who may query this source; with none chosen, only administrators can."));
    let groups: Vec<(String, String)> = arr(&x["groups"]).iter().map(|g| (s(g, "id").into_owned(), s(g, "name").into_owned())).collect();
    let chosen_groups = src.map(|d| ids(&d["groups"])).unwrap_or_default();
    if x["groups"].is_array() && groups.is_empty() {
        let mut none = words("No groups are available to you.");
        none.label = "Groups".into();
        fields.push(none);
    } else {
        let mut g = F::new("groups", "Groups", FK::Checks(groups.clone()));
        g.picked = groups.iter().map(|(id, _)| chosen_groups.contains(id)).collect();
        fields.push(g);
    }
    let people: Vec<(String, String)> = arr(&x["users"])
        .iter()
        .map(|u| {
            let shown = if s(u, "displayName").is_empty() { s(u, "username") } else { s(u, "displayName") };
            (s(u, "id").into_owned(), shown.into_owned())
        })
        .collect();
    let chosen_people = src.map(|d| ids(&d["users"])).unwrap_or_default();
    let mut u = F::new("users", "People", FK::Checks(people.clone()));
    u.picked = people.iter().map(|(id, _)| chosen_people.contains(id)).collect();
    fields.push(u);
    if src.is_none() {
        let mut b = F::new("", "", FK::Note);
        b.button = "Choose Another Kind".into();
        b.group = "another";
        fields.push(b);
    }
    let (method, path, title) = match src {
        Some(d) => ("PUT", format!("/api/observe/datasources/{}", crate::search::encode(&s(d, "uid"))), format!("Edit {}", s(d, "name"))),
        None => ("POST", "/api/observe/datasources".to_string(), format!("Add {}", s(kind, "name"))),
    };
    let mut f = Form::new("ds-edit", &title, method, path, fields);
    // The web's Observe dialog: its buttons at the left.
    f.left = true;
    f.wide = true;
    f.submit = if src.is_some() { "Save" } else { "Add the Data Source" }.into();
    f.cancel = "Cancel".into();
    f.data = json!({
        "source": true,
        "x": x,
        "kind": s(kind, "id"),
        "url": get("url"),
        "settings": settings,
        "entries": entries,
        "secrets": secrets,
        "access": access_at,
        "editing": src.is_some(),
        "version": src.map(|d| d["version"].clone()).unwrap_or(Value::Null),
        "workspaceId": get("workspaceId"),
        "groups": chosen_groups,
        "users": chosen_people,
        "pluginId": get("pluginId"),
        "pluginWas": get("pluginId"),
        "pconn": get("pluginConnection"),
        "pmode": "",
        "connsFor": get("pluginId"),
        "conns": Value::Null,
    });
    f.adjust = adjust;
    f.shape = shape;
    f.act = Some(form_act);
    f.watch = Some(watch);
    f.saved = Some(again);
    f.done = "Saved.".into();
    (f.adjust)(&mut f);
    f
}

fn group_at(f: &Form, group: &str) -> Option<usize> {
    f.fields.iter().position(|x| x.group == group)
}

/// The ids chosen in a list of check boxes: those the source had that are
/// not offered (the web keeps them), then the ticked ones.
fn picks(x: Option<&F>, before: &[String]) -> Vec<String> {
    let Some(F { kind: FK::Checks(o), picked, .. }) = x else { return before.to_vec() };
    let on: Vec<&String> = o.iter().zip(picked).filter(|(_, p)| **p).map(|(v, _)| &v.0).collect();
    let mut out: Vec<String> = before.iter().filter(|id| !o.iter().any(|v| &v.0 == *id) || on.contains(id)).cloned().collect();
    for id in on {
        if !out.contains(id) {
            out.push(id.clone());
        }
    }
    out
}

/// The tab shown, Access's count, the plugin's connection (a choice once
/// its connections are read, else a box), and the credentials' frame.
fn adjust(f: &mut Form) {
    let access = f.fields.first().is_some_and(|x| x.choice() == "access");
    let at = f.data["access"].as_u64().unwrap_or(0) as usize;
    let n = picks(f.get("groups"), &ids(&f.data["groups"])).len() + picks(f.get("users"), &ids(&f.data["users"])).len();
    if let Some(FK::Radio(o)) = f.fields.first_mut().map(|x| &mut x.kind) {
        if let Some(a) = o.get_mut(1) {
            a.1 = if n > 0 { format!("Access {n}") } else { "Access".into() };
        }
    }
    // The plugin's connection.
    let mut mode = String::from("none");
    if let (Some(p), Some(sel), Some(txt)) = (group_at(f, "plugin"), group_at(f, "pconn-sel"), group_at(f, "pconn-text")) {
        let plugin = f.fields[p].choice().to_string();
        let mut truth = match s(&f.data, "pmode").as_ref() {
            "sel" => f.fields[sel].choice().to_string(),
            "text" => f.fields[txt].value.clone(),
            _ => s(&f.data, "pconn").into_owned(),
        };
        if plugin != s(&f.data, "pluginWas") {
            truth.clear();
            f.data["pluginWas"] = json!(plugin);
        }
        let read = s(&f.data, "connsFor") == plugin;
        let conns = f.data["conns"].clone();
        mode = if plugin.is_empty() {
            "none"
        } else if read && conns.is_array() {
            "sel"
        } else {
            "text"
        }
        .into();
        let mut options = vec![(String::new(), "The plugin's connection".to_string())];
        options.extend(arr(&conns).iter().map(|c| (s(c, "name").into_owned(), s(c, "name").into_owned())));
        f.fields[sel].kind = FK::Select(keeping(options, &truth));
        f.fields[sel].chosen = 0;
        f.fields[sel].choose(&truth);
        f.fields[txt].value = truth.clone();
        f.fields[txt].error = if read && conns.is_string() { shown(&conns) } else { String::new() };
        f.data["pconn"] = json!(truth);
        f.data["pmode"] = json!(mode);
    }
    // What shows: the tab's fields, a stored credential's line or its box.
    let shown_now: Vec<bool> = (0..f.fields.len())
        .map(|i| {
            if i == 0 {
                return true;
            }
            let x = &f.fields[i];
            let on_tab = x.group == "another" || (i >= at) == access;
            let own = match x.group {
                "secret-row" => x.on && x.value != "replace",
                "secret" => f.fields.get(i - 1).is_none_or(|r| !(r.on && r.value != "replace")),
                "pconn-sel" => mode == "sel",
                "pconn-text" => mode == "text",
                _ => true,
            };
            on_tab && own
        })
        .collect();
    for (x, on) in f.fields.iter_mut().zip(&shown_now) {
        x.hidden = !on;
    }
    // The fieldsets' frames round what shows of them.
    for (legend, members) in [("legend-secrets", &["secret-row", "secret"][..]), ("legend-plugin", &["plugin", "pconn-sel", "pconn-text"][..])] {
        let Some(l) = group_at(f, legend) else { continue };
        let inside: Vec<usize> = (0..f.fields.len()).filter(|i| members.contains(&f.fields[*i].group) && !f.fields[*i].hidden).collect();
        f.fields[l].frame = if inside.is_empty() { 4 } else { 1 };
        for (k, i) in inside.iter().enumerate() {
            f.fields[*i].frame = if k + 1 == inside.len() { 3 } else { 2 };
        }
    }
}

/// The web's body, whichever tab shows: the kind's settings (a number left
/// empty is left out), each credential ("" keeps a stored one), access and
/// the plugin connection.
fn shape(f: &Form, body: &mut Value) {
    let d = &f.data;
    let on = |k: &str| f.get(k).is_some_and(|x| x.on);
    let mut settings: Map<String, Value> = d["settings"].as_object().cloned().unwrap_or_default();
    for e in arr(&d["entries"]) {
        let Some(x) = f.fields.get(e["at"].as_u64().unwrap_or(0) as usize) else { continue };
        let n = s(&e, "name").into_owned();
        let had = settings.contains_key(&n);
        let v = match s(&e, "type").as_ref() {
            "boolean" => (x.on || had).then(|| json!(x.on)),
            "select" => (had || !x.choice().is_empty()).then(|| json!(x.choice())),
            "number" => {
                let t = x.value.trim();
                if t.is_empty() {
                    None
                } else {
                    Some(t.parse::<i64>().map(Value::from).or_else(|_| t.parse::<f64>().map(Value::from)).unwrap_or(Value::Null))
                }
            }
            _ => (had || !x.value.is_empty()).then(|| json!(x.value)),
        };
        match v {
            Some(v) => {
                settings.insert(n, v);
            }
            None => {
                settings.remove(&n);
            }
        }
    }
    let mut secrets = Map::new();
    for e in arr(&d["secrets"]) {
        let typed = f.fields.get(e["at"].as_u64().unwrap_or(0) as usize).map(|x| x.value.clone()).unwrap_or_default();
        secrets.insert(s(&e, "name").into_owned(), json!(typed));
    }
    let url = f.get("url").map(|x| x.value.clone()).unwrap_or_else(|| s(d, "url").into_owned());
    let plugin = f.get("pluginId").map(|x| x.choice().to_string()).unwrap_or_else(|| s(d, "pluginId").into_owned());
    let mut b = json!({
        "name": f.get("name").map(|x| x.value.clone()).unwrap_or_default(),
        "kind": d["kind"],
        "url": url,
        "settings": settings,
        "secrets": secrets,
        "allowPrivate": on("allowPrivate"),
        "viaAgent": f.get("viaAgent").map(|x| x.choice().to_string()).unwrap_or_default(),
        "isDefault": on("isDefault"),
        "workspaceId": d["workspaceId"],
        "pluginId": plugin,
        "pluginConnection": d["pconn"],
        "groups": picks(f.get("groups"), &ids(&d["groups"])),
        "users": picks(f.get("users"), &ids(&d["users"])),
    });
    if d["editing"].as_bool() == Some(true) {
        b["version"] = d["version"].clone();
    }
    *body = b;
}

/// Replace and Remove on a stored credential, and Choose Another Kind.
fn form_act(app: &crate::App, i: usize, which: usize) {
    let mut browser = false;
    let mut kinds_again = None;
    {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        match f.fields.get(i).map(|x| x.group) {
            Some("secret-row") if which == 0 => f.fields[i].value = "replace".into(),
            // Removing a stored credential takes it away: in the browser.
            Some("secret-row") => browser = true,
            Some("another") => kinds_again = Some(f.data["x"].clone()),
            _ => {}
        }
        (f.adjust)(f);
    }
    if browser {
        app.close_form();
        app.open_browser(DATASOURCES.web);
    } else if let Some(x) = kinds_again {
        app.open_form(kinds_form(&x));
    } else {
        app.form_paint(true);
    }
}

/// A plugin chosen: its connections are read, as the web's loadConnections.
fn watch(app: &crate::App) {
    let plugin = {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        if f.data["source"].as_bool() != Some(true) {
            return;
        }
        let Some(p) = f.get("pluginId").map(|x| x.choice().to_string()) else { return };
        if p == s(&f.data, "connsFor") {
            return;
        }
        f.data["connsFor"] = json!(p);
        f.data["conns"] = Value::Null;
        (f.adjust)(f);
        p
    };
    app.form_paint(true);
    if plugin.is_empty() {
        return;
    }
    let Some(client) = app.client() else { return };
    let path = format!("/api/plugins/{}/connections", crate::search::encode(&plugin));
    app.rt.spawn(async move {
        let r = client.call("GET", &path, &[], None).await;
        crate::on_ui(move |app, _| {
            {
                let mut slot = app.form.borrow_mut();
                let Some(f) = slot.as_mut() else { return };
                if f.data["source"].as_bool() != Some(true) || s(&f.data, "connsFor") != plugin {
                    return;
                }
                f.data["conns"] = match r {
                    Ok(v) if v.is_array() => v,
                    Ok(_) => json!([]),
                    Err(e) => json!(crate::pages::explain(&e)),
                };
                (f.adjust)(f);
            }
            app.form_paint(true);
        });
    });
}

pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    let kind = |k: &str| kinds(&x).into_iter().find(|v| s(v, "id") == k);
    let source = |u: &str| arr(&x["sources"]).into_iter().find(|d| s(d, "uid") == u);
    let edit = |u: &str| {
        let d = source(u)?;
        let k = kind(&s(&d, "kind"))?;
        Some(source_form(Some(&d), &k, &x))
    };
    match id {
        "new" => Some(kinds_form(&x)),
        "new-prometheus" => kind("prometheus").map(|k| source_form(None, &k, &x)),
        "new-zabbix" => {
            let mut f = source_form(None, &kind("zabbix")?, &x);
            f.field("pluginId")?.choose("proxmox-ve");
            (f.adjust)(&mut f);
            f.data["connsFor"] = json!("proxmox-ve");
            f.data["conns"] = demo_data()["/plugins/proxmox-ve/connections"].clone();
            (f.adjust)(&mut f);
            Some(f)
        }
        "edit" => edit("prom-edge"),
        "edit-replace" => {
            let mut f = edit("prom-edge")?;
            let at = f.fields.iter().position(|x| x.group == "secret-row" && x.on)?;
            f.fields[at].value = "replace".into();
            (f.adjust)(&mut f);
            Some(f)
        }
        "edit-access" => {
            let mut f = edit("prom-edge")?;
            f.fields[0].choose("access");
            (f.adjust)(&mut f);
            Some(f)
        }
        "edit-postgres" => edit("pg-orders"),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static DATASOURCES: Spec = Spec {
    slug: "datasources",
    crumb: "Observe › Data Sources",
    title: "Data Sources",
    description: "Where Explore, dashboards and rules read metrics, logs, traces and tables",
    tab_names: &[],
    // The list comes whole with the page (extra), its stored-credential
    // flags and the kinds' secret field names kept.
    tabs: &[Tab {
        path: "/api/observe/datasources",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Name", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No data sources.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/observe/datasources"]]),
    }],
    web: "/#observe/datasources",
    live: "api:/observe/datasources",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    fn prometheus() -> Value {
        json!({
            "id": "prometheus", "name": "Prometheus", "builtin": false, "urlRequired": true, "pluginCredentials": false,
            "secretFields": ["basicAuthPassword", "token"],
            "settingFields": [
                { "name": "timeInterval", "label": "Scrape interval", "type": "string" },
                { "name": "httpMethod", "label": "HTTP method", "type": "select", "options": ["POST", "GET"] },
                { "name": "timeout", "label": "Timeout (seconds)", "type": "number" },
            ],
        })
    }

    fn page() -> Value {
        json!({
            "kinds": [prometheus()],
            "environments": [{ "id": "e1", "name": "nas-01", "kind": "docker" }, { "id": "k1", "name": "lab", "kind": "kubernetes" }],
            "groups": [{ "id": "grp1", "name": "Platform" }, { "id": "grp2", "name": "Media team" }],
            "users": [{ "id": "u1", "username": "kyle" }],
            "plugins": [],
        })
    }

    #[test]
    fn editing_a_source_sends_what_the_web_sends() {
        let d = json!({
            "uid": "prom-edge", "name": "Edge Prometheus", "kind": "prometheus", "url": "https://prom.edge.internal:9090",
            "settings": { "timeInterval": "15s" }, "secrets": { "basicAuthPassword": true }, "allowPrivate": false, "viaAgent": "e1",
            "isDefault": false, "workspaceId": "", "pluginId": "", "pluginConnection": "", "groups": ["grp1", "gone"], "users": null, "version": 3,
        });
        let mut f = source_form(Some(&d), &prometheus(), &page());
        assert_eq!((f.method, f.path.as_str()), ("PUT", "/api/observe/datasources/prom-edge"));
        // The stored password shows Stored, with no box; the token has one.
        let stored = f.fields.iter().position(|x| x.group == "secret-row" && x.label == "basicAuthPassword").unwrap();
        assert!(!f.fields[stored].hidden && f.fields[stored + 1].hidden);
        let token = f.fields.iter().position(|x| x.group == "secret" && x.label == "token").unwrap();
        assert!(!f.fields[token].hidden);
        f.fields[token].value = "t0ken".into();
        // Ticking Media team adds it after what the source had.
        let g = f.fields.iter().position(|x| x.key == "groups").unwrap();
        f.fields[g].picked[1] = true;
        (f.adjust)(&mut f);
        let b = f.body();
        assert_eq!(
            b,
            json!({
                "name": "Edge Prometheus", "kind": "prometheus", "url": "https://prom.edge.internal:9090",
                "settings": { "timeInterval": "15s" }, "secrets": { "basicAuthPassword": "", "token": "t0ken" },
                "allowPrivate": false, "viaAgent": "e1", "isDefault": false, "workspaceId": "", "pluginId": "", "pluginConnection": "",
                "groups": ["grp1", "gone", "grp2"], "users": [], "version": 3,
            })
        );
        assert_eq!(f.fields[0].kind, FK::Radio(vec![("connection".into(), "Connection".into()), ("access".into(), "Access 3".into())]));
    }

    #[test]
    fn adding_a_source_sends_what_the_web_sends() {
        let mut f = source_form(None, &prometheus(), &page());
        assert_eq!((f.method, f.path.as_str(), f.title.as_str()), ("POST", "/api/observe/datasources", "Add Prometheus"));
        f.field("name").unwrap().value = "Lab".into();
        f.field("url").unwrap().value = "http://10.0.0.5:9090".into();
        let timeout = f.fields.iter().position(|x| x.label == "Timeout (seconds)").unwrap();
        f.fields[timeout].value = "20".into();
        let b = f.body();
        assert!(b.get("version").is_none());
        assert_eq!(b["settings"], json!({ "timeout": 20 }));
        assert_eq!(b["secrets"], json!({ "basicAuthPassword": "", "token": "" }));
        assert_eq!(b["viaAgent"], "");
        assert_eq!(b["groups"], json!([]));
        // Kubernetes clusters are not offered as agents.
        let via = f.get("viaAgent").unwrap();
        assert!(matches!(&via.kind, FK::Select(o) if o.len() == 2));
        assert_eq!(explore_hash(&json!({ "uid": "u", "kind": "prometheus", "queryLanguage": "promql" })).split('?').next(), Some("/#observe/explore"));
    }
}
