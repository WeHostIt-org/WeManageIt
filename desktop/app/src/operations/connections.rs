//! Connections (Automation workspace), as the web's page: the typed
//! connection resources (databases, buckets, APIs) that Actions, Flows and
//! apps use by name, the Credentials that Flow nodes pick, and the resource
//! types that describe both, on three tabs. Secret fields are sealed on
//! Core: the page never receives them, shows "Stored" and leaves them blank
//! to keep.
//!
//! Native: the lists and their filters, New Resource and New Credential,
//! opening one (its facts, Test Connection, a Credential's connection and
//! usage, and its typed fields from its type's schema), saving it, copying
//! the OAuth2 redirect URL, moving a resource to the trash, and viewing a
//! built-in type. In the browser: deleting a Credential (it takes access
//! away), OAuth2 Connect, Reconnect and Disconnect (the provider's sign-in
//! flow), and New Type, editing and deleting a workspace's own type (the
//! web's rich SchemaEditor).

use std::cell::{Cell, RefCell};
use std::rc::Rc;

use serde_json::{json, Map, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{arr, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::{choose, input};
use crate::kube::{dash, row, sec, t, Cx};
use crate::TableCell;

/// Lucide's key-round, cable, log-in, unplug, copy and trash-2.
const KEY: &str = "M2.586 17.414A2 2 0 0 0 2 18.828V21a1 1 0 0 0 1 1h3a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h1a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h.172a2 2 0 0 0 1.414-.586l.814-.814a6.5 6.5 0 1 0-4-4z M16.5 7.5h.01";
const CABLE: &str = "M17 21v-2 M19 14V6.5a1 1 0 0 0-7 0v11a1 1 0 0 1-7 0V10 M21 21v-2 M3 5V3 M7 5V3 M17 5a2 2 0 0 1 2 2v1a2 2 0 0 1-2 2h-2a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2z M7 10a2 2 0 0 1 2 2v1a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-1a2 2 0 0 1 2-2z";
const LOG_IN: &str = "m10 17 5-5-5-5 M15 12H3 M15 3h4a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-4";
const UNPLUG: &str = "m19 5 3-3 m2 22 3-3 M6.3 20.3a2.4 2.4 0 0 0 3.4 0L12 18l-6-6-2.3 2.3a2.4 2.4 0 0 0 0 3.4Z M7.5 13.5 10 11 M10.5 16.5 13 14 m12 6 6 6 2.3-2.3a2.4 2.4 0 0 0 0-3.4l-2.6-2.6a2.4 2.4 0 0 0-3.4 0Z";
const COPY: &str = "M10 8h12a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H10a2 2 0 0 1-2-2V10a2 2 0 0 1 2-2z M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2";
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2 M10 11v6 M14 11v6";

const TABS: [&str; 3] = ["Resources", "Credentials", "Types"];

#[derive(Default)]
struct Filter {
    /// Resources: the search and the type ("" every type).
    query: String,
    kind: String,
    /// Credentials: the search.
    creds: String,
}

thread_local! {
    static TAB: Cell<i32> = const { Cell::new(0) };
    static FILTER: RefCell<Filter> = RefCell::new(Filter::default());
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let ws = super::catalog::workspace_id();
    let q = [("workspaceId", ws.as_str())];
    let get = |p: &'static str| async move { client.call("GET", p, &q, None).await.unwrap_or(Value::Null) };
    json!({
        "workspace": super::wscommon::workspace(client).await,
        "resources": get("/api/connection-resources").await,
        "types": get("/api/resource-types").await,
        "credentials": get("/api/credentials").await,
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    json!({
        "workspace": super::wscommon::demo_workspace(),
        "resources": d["/connection-resources"],
        "types": d["/resource-types"],
        "credentials": d["/credentials"],
        "folders": d["/workspaces/w1/folders"],
    })
}

/// The page's answers with its folders (the tab's own list).
fn page(app: &crate::App) -> Option<Value> {
    let (folders, mut x) = page_data(app)?;
    x["folders"] = json!(folders);
    Some(x)
}

/// Reads the page again on the tab it shows.
fn reload(app: &crate::App) {
    app.ops_tab(TAB.with(Cell::get));
}

fn ago(iso: &str) -> String {
    crate::infra::ago(iso, super::now())
}

/// The web's canDevelop.
fn can_develop(w: &Value) -> bool {
    matches!(s(w, "role").as_ref(), "owner" | "admin" | "developer")
}

/// toLocaleString of a count: 1,482.
fn thousands(n: i64) -> String {
    let digits = n.abs().to_string();
    let mut out = String::new();
    for (i, c) in digits.chars().enumerate() {
        if i > 0 && (digits.len() - i) % 3 == 0 {
            out.push(',');
        }
        out.push(c);
    }
    if n < 0 {
        format!("-{out}")
    } else {
        out
    }
}

// ---- Types and fields ------------------------------------------------------------------

fn types(x: &Value) -> Vec<Value> {
    arr(&x["types"])
}

fn type_of(x: &Value, name: &str) -> Option<Value> {
    types(x).into_iter().find(|t| s(t, "name") == name)
}

fn is_credential(x: &Value, name: &str) -> bool {
    type_of(x, name).is_some_and(|t| t["credential"].as_bool() == Some(true))
}

fn type_title(x: &Value, name: &str) -> String {
    type_of(x, name).map(|t| s(&t, "title").into_owned()).filter(|t| !t.is_empty()).unwrap_or_else(|| name.to_string())
}

/// The web's names: x-wmi-order first, then the rest sorted.
fn names(schema: &Value) -> Vec<String> {
    let props: Vec<String> = schema["properties"].as_object().map(|o| o.keys().cloned().collect()).unwrap_or_default();
    let order: Vec<String> =
        arr(&schema["x-wmi-order"]).iter().filter_map(Value::as_str).filter(|n| props.iter().any(|p| p == n)).map(str::to_string).collect();
    let mut rest: Vec<String> = props.into_iter().filter(|p| !order.contains(p)).collect();
    rest.sort();
    order.into_iter().chain(rest).collect()
}

fn secret_fields(schema: &Value) -> Vec<String> {
    names(schema).into_iter().filter(|n| s(&schema["properties"][n.as_str()], "format") == "password").collect()
}

/// How a typed field takes its value: secret, enum, bool, number, json or text.
fn field_kind(p: &Value) -> &'static str {
    if s(p, "format") == "password" {
        "secret"
    } else if !arr(&p["enum"]).is_empty() {
        "enum"
    } else {
        match s(p, "type").as_ref() {
            "boolean" => "bool",
            "number" | "integer" => "number",
            "object" | "array" => "json",
            _ => "text",
        }
    }
}

/// String(o), as the web shows an enum's option.
fn shown(v: &Value) -> String {
    match v {
        Value::String(x) => x.clone(),
        Value::Null => String::new(),
        other => other.to_string(),
    }
}

// ---- Lists -----------------------------------------------------------------------------

/// The resources that are not Credentials (those have their own tab).
fn plain(x: &Value) -> Vec<Value> {
    arr(&x["resources"]).into_iter().filter(|r| !is_credential(x, &s(r, "type"))).collect()
}

/// The resource types the type filter offers: those in use.
fn used_types(x: &Value) -> Vec<Value> {
    let all = arr(&x["resources"]);
    types(x).into_iter().filter(|t| t["credential"].as_bool() != Some(true) && all.iter().any(|r| s(r, "type") == s(t, "name"))).collect()
}

fn shown_resources(x: &Value) -> Vec<Value> {
    FILTER.with(|f| {
        let f = f.borrow();
        let q = f.query.to_lowercase();
        plain(x)
            .into_iter()
            .filter(|r| {
                (f.kind.is_empty() || s(r, "type") == f.kind)
                    && (q.is_empty() || format!("{} {}", s(r, "name"), s(r, "description")).to_lowercase().contains(&q))
            })
            .collect()
    })
}

fn credentials(x: &Value) -> Vec<Value> {
    arr(&x["credentials"]["credentials"])
}

fn hosts(c: &Value) -> Vec<String> {
    arr(&c["allowedHosts"]).iter().filter_map(Value::as_str).map(str::to_string).collect()
}

fn shown_credentials(x: &Value) -> Vec<Value> {
    let q = FILTER.with(|f| f.borrow().creds.to_lowercase());
    credentials(x)
        .into_iter()
        .filter(|c| q.is_empty() || format!("{} {} {}", s(c, "name"), s(c, "description"), hosts(c).join(" ")).to_lowercase().contains(&q))
        .collect()
}

/// The web's statusLabel: words, and the unframed Status tone.
fn status(st: &str) -> (String, i32) {
    match st {
        "ready" => ("Ready".into(), 26),
        "connected" => ("Connected".into(), 26),
        "not_connected" => ("Not Connected".into(), 29),
        "reconnect" => ("Reconnect Needed".into(), 27),
        other => (other.to_string(), 29),
    }
}

/// A name that opens the item, its description under it.
fn name_cell(v: &Value) -> crate::KCell {
    t(s(v, "name").into_owned()).link().sub(s(v, "description").into_owned())
}

fn resources_band(x: &Value, develop: bool) -> crate::KBand {
    let f = FILTER.with(|f| (f.borrow().query.clone(), f.borrow().kind.clone()));
    let used = used_types(x);
    let mut opts = vec!["Every type".to_string()];
    opts.extend(used.iter().map(|t| s(t, "title").into_owned()));
    let at = used.iter().position(|t| s(t, "name") == f.1).map_or(0, |i| i + 1);
    let all = plain(x);
    let rows: Vec<crate::KRow> = shown_resources(x)
        .iter()
        .map(|r| {
            let n = arr(&r["secrets"]).len();
            let secrets = if n > 0 {
                let mut c = t(format!("{n} stored"));
                c.lead = KEY.into();
                c
            } else {
                t("None")
            };
            row(vec![name_cell(r), t(type_title(x, &s(r, "type"))).tone(5), t(dash(&s(r, "folder"))), secrets, t(ago(&s(r, "updatedAt")))])
        })
        .collect();
    let none = rows.is_empty();
    let mut k =
        crate::kube::table(sec("cn-resources", 0, "Resources"), &["Name", "Type", "Folder", "Secrets", "Changed"], &[0.32, 0.18, 0.16, 0.14, 0.2], rows);
    k.bar = super::model(vec![search(&f.0, "Search names and descriptions"), choose("", &opts, at, "")]);
    let loaded = x["resources"].is_array();
    if loaded && all.is_empty() {
        let mut e = sec("cn-empty", 14, "No Resources Yet");
        e.note = if develop {
            "Add a database, bucket or API once, then name it in Actions, Flows and apps instead of copying its credentials."
        } else {
            "Developers and workspace admins add resources here."
        }
        .into();
        crate::kube::joined(vec![k, e])
    } else if loaded && none {
        let mut m = sec("cn-none", 5, "");
        m.rows = super::model(vec![row(vec![t("No resources match.").tone(23)])]);
        crate::kube::joined(vec![k, m])
    } else {
        // A record opens as a card beside the table, as the web's inspector.
        crate::kube::two_own(k, crate::kube::inspector_slot("cn-inspector"), 0.6)
    }
}

/// A search box with the web's magnifier before it.
fn search(q: &str, hint: &str) -> crate::KRow {
    use slint::Model as _;
    let r = input("", q, hint, "");
    if let Some(mut c) = r.cells.row_data(0) {
        c.lead = "M11 3a8 8 0 1 0 0 16a8 8 0 1 0 0-16z M21 21l-4.3-4.3".into();
        r.cells.set_row_data(0, c);
    }
    r
}

fn credentials_band(x: &Value, develop: bool) -> crate::KBand {
    let q = FILTER.with(|f| f.borrow().creds.clone());
    let all = credentials(x);
    let rows: Vec<crate::KRow> = shown_credentials(x)
        .iter()
        .map(|c| {
            // Plain monospace, as the web's host list.
            let h = t(hosts(c).join(" ")).mono();
            let (words, tone) = status(&s(c, "status"));
            let last = if s(c, "lastUsedAt").is_empty() { "Never".to_string() } else { ago(&s(c, "lastUsedAt")) };
            row(vec![
                name_cell(c),
                t(type_title(x, &s(c, "type"))).tone(5),
                h,
                t(words).tone(tone),
                t(last),
                t(thousands(c["uses"].as_i64().unwrap_or(0))).tone(21),
            ])
        })
        .collect();
    let none = rows.is_empty();
    let mut k = crate::kube::table(
        sec("cn-credentials", 0, "Credentials"),
        &["Name", "Type", "Allowed Hosts", "Status", "Last Used", "Uses"],
        &[0.24, 0.13, 0.22, 0.16, 0.15, 0.1],
        rows,
    );
    k.bar = super::model(vec![search(&q, "Search names, descriptions and hosts")]);
    let loaded = x["credentials"]["credentials"].is_array();
    if loaded && all.is_empty() {
        let mut e = sec("cn-cr-empty", 14, "No Credentials Yet");
        e.note = if develop {
            "Add an API key, token or OAuth2 sign-in once; Flow nodes pick it, and Core adds it to their requests without showing it to them."
        } else {
            "Developers and workspace admins add credentials here."
        }
        .into();
        crate::kube::joined(vec![k, e])
    } else if loaded && none {
        let mut m = sec("cn-cr-none", 5, "");
        m.rows = super::model(vec![row(vec![t("No credentials match.").tone(23)])]);
        crate::kube::joined(vec![k, m])
    } else {
        // A record opens as a card beside the table, as the web's inspector.
        crate::kube::two_own(k, crate::kube::inspector_slot("cn-inspector"), 0.6)
    }
}

fn types_band(x: &Value) -> crate::KBand {
    let all = arr(&x["resources"]);
    let rows = types(x)
        .iter()
        .map(|ty| {
            let schema = &ty["schema"];
            let n = all.iter().filter(|r| s(r, "type") == s(ty, "name")).count();
            row(vec![
                t(s(ty, "title").into_owned()).link().sub(s(ty, "name").into_owned()).submono(),
                t(format!("{} · {} secret", names(schema).len(), secret_fields(schema).len())),
                t(n.to_string()),
                t(if ty["builtin"].as_bool() == Some(true) { "Built in" } else { "This workspace" }),
            ])
        })
        .collect();
    crate::kube::one(crate::kube::table(sec("cn-types", 0, "Resource Types"), &["Type", "Fields", "Resources", "Source"], &[0.4, 0.2, 0.15, 0.25], rows))
}

// ---- The page --------------------------------------------------------------------------

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (folders, mut x) = data(p);
    x["folders"] = json!(folders);
    let tab = p.tab.clamp(0, TABS.len() as i32 - 1);
    TAB.with(|t| t.set(tab));
    let develop = can_develop(&x["workspace"]);
    st.set_list_crumbs(slint::ModelRc::default());
    // Resources and Types carry their counts, as the web's tab badges.
    let n = types(&x).len();
    let counts = vec![
        if x["resources"].is_array() { plain(&x).len().to_string() } else { String::new() },
        String::new(),
        if n > 0 { n.to_string() } else { String::new() },
    ];
    st.set_list_tabs(crate::kube::strings(&TABS.map(String::from)));
    st.set_list_tab_counts(crate::kube::strings(&counts));
    st.set_list_tab(tab);
    st.set_list_title(CONNECTIONS.title.into());
    let band = match tab {
        0 => resources_band(&x, develop),
        1 => credentials_band(&x, develop),
        _ => types_band(&x),
    };
    let label = ["New Resource", "New Credential", "New Type"][tab as usize];
    let head =
        if develop { vec![crate::ActionItem { id: "cn-new".into(), label: label.into(), primary: false, needs_row: false, danger: false }] } else { vec![] };
    crate::panels::show(st, "connections", CONNECTIONS.description, head, vec![band]);
    // The web shows New … in place of the role, and nothing for those who
    // may not develop: no role_header here.
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "cn-new" {
        return false;
    }
    let Some(x) = page(app) else { return true };
    match TAB.with(Cell::get) {
        0 => app.open_form(resource_form(None, &x, false)),
        1 => app.open_form(resource_form(None, &x, true)),
        // New Type is the web's SchemaEditor.
        _ => app.open_browser(CONNECTIONS.web),
    }
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some(x) = page(app) else { return };
    if id != "link" {
        return;
    }
    let r = row.max(0) as usize;
    match sid {
        "cn-resources" => {
            if let Some(v) = shown_resources(&x).get(r) {
                app.open_form(resource_form(Some(v), &x, false));
            }
        }
        "cn-credentials" => {
            if let Some(v) = shown_credentials(&x).get(r) {
                app.open_form(resource_form(Some(v), &x, true));
            }
        }
        "cn-types" => {
            if let Some(ty) = types(&x).get(r) {
                // A built-in type, or any for those who may not develop, is
                // read only; the web edits the rest in its SchemaEditor.
                if ty["builtin"].as_bool() == Some(true) || !can_develop(&x["workspace"]) {
                    app.open_form(type_form(ty));
                } else {
                    app.open_browser(CONNECTIONS.web);
                }
            }
        }
        _ => {}
    }
}

pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    if (sid, id) != ("cn-resources", "row-1") {
        return;
    }
    let Some(x) = page(app) else { return };
    let used = used_types(&x);
    let kind = if i <= 0 { String::new() } else { used.get(i as usize - 1).map(|t| s(t, "name").into_owned()).unwrap_or_default() };
    FILTER.with(|f| f.borrow_mut().kind = kind);
    app.render();
}

pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    FILTER.with(|f| {
        let mut f = f.borrow_mut();
        match (sid, row) {
            ("cn-resources", 0) => f.query = text.to_string(),
            ("cn-credentials", 0) => f.creds = text.to_string(),
            _ => {}
        }
    });
    app.render();
}

// ---- The inspector (the web's Inspector, beside the list) ---------------------------------

/// A fact: its name muted, then its value.
fn fact(label: &str, value: &str) -> F {
    F::line("", &[(label, 4), (if value.is_empty() { "—" } else { value }, 0)])
}

/// Facts `per` a line, each its name over its value, as the web's
/// Inspector: the tone 2 for a mono value, 10 to 13 for a badge.
pub(crate) fn fact_grid(list: Vec<(String, String, i32)>, per: usize) -> Vec<F> {
    list.chunks(per)
        .map(|line| {
            let mut g = F::new("", "", FK::Note);
            g.item = 10;
            g.on = true;
            let mut line = line.to_vec();
            while line.len() < per {
                line.push((String::new(), String::new(), 0));
            }
            g.table_head = line.iter().map(|p| p.0.clone()).collect();
            g.table = vec![line.iter().map(|p| if p.1.is_empty() && !p.0.is_empty() { "—".to_string() } else { p.1.clone() }).collect()];
            g.table_tones = line.iter().map(|p| p.2).collect();
            g
        })
        .collect()
}

fn heading(text: &str) -> F {
    F::line("", &[(text, 5)])
}

/// Muted words in the form.
fn words(text: &str) -> F {
    let mut n = F::new("", "", FK::Note).hint(text);
    n.item = 6;
    n
}

fn name_ok(t: &str) -> bool {
    let mut c = t.chars();
    c.next().is_some_and(|f| f.is_ascii_alphanumeric()) && c.all(|x| x.is_ascii_alphanumeric() || matches!(x, '_' | '.' | '-')) && t.chars().count() <= 80
}

const REFERENCES: &str = "A text field can hold $res:name (another resource) or, for administrators, $var:NAME (Shared configuration).";

/// A Credential's connection (OAuth2) and usage, under its facts.
fn credential_extra(c: &Value, x: &Value, fields: &mut Vec<F>) {
    let ty = type_of(x, &s(c, "type"));
    let oauth = s(c, "type") == "oauth2" || ty.as_ref().is_some_and(|t| s(t, "kind") == "oauth2");
    let st = s(c, "status").into_owned();
    if oauth {
        let code = s(&c["value"], "grant") != "client_credentials";
        let edit = s(c, "access") == "edit";
        let redirect = s(&x["credentials"], "redirectUrl").into_owned();
        fields.push(heading("Connection"));
        let (label, tone) = status(&st);
        fields.push(F::line(
            "",
            &[(
                label.as_str(),
                match tone {
                    26 => 11,
                    27 => 12,
                    28 => 13,
                    _ => 10,
                },
            )],
        ));
        if st == "reconnect" && !s(c, "error").is_empty() {
            fields.push(F::line("", &[(&*s(c, "error"), 4)]));
        }
        if !code {
            fields.push(F::line(
                "",
                &[("Client Credentials needs no sign-in: Core gets a token when the credential is used, and a new one before it expires.", 4)],
            ));
        }
        if code && st != "not_connected" {
            let at = |k: &str| if s(c, k).is_empty() { None } else { Some(ago(&s(c, k))) };
            let token = if s(c, "expiresAt").is_empty() {
                None
            } else if super::secs(&s(c, "expiresAt")).is_some_and(|e| e > super::now()) {
                Some(format!("Expires {}", super::wscommon::when(&s(c, "expiresAt"))))
            } else {
                Some("Expired; refreshed on next use".to_string())
            };
            let by = s(c, "connectedBy").into_owned();
            let scope = s(c, "scope").into_owned();
            let facts = [
                ("Connected by", (!by.is_empty()).then_some(by)),
                ("Connected", at("connectedAt")),
                ("Access token", token),
                ("Refreshed", at("refreshedAt")),
                ("Granted scopes", (!scope.is_empty()).then_some(scope)),
            ];
            for (k, v) in facts {
                if let Some(v) = v {
                    fields.push(fact(k, &v));
                }
            }
        }
        if code {
            if redirect.is_empty() {
                fields.push(F::line("", &[("Redirect URL", 1)]));
                fields.push(F::line("", &[("Set Core's public URL under Settings → Authentication first; providers return to it.", 4)]));
                fields.push(F::line("", &[("Register this at the provider.", 4)]));
            } else {
                let mut r = F::text("", "Redirect URL").value(&redirect).hint("Register this at the provider.");
                r.button = "Copy".into();
                r.lead = COPY;
                r.group = "copy";
                fields.push(r);
            }
        }
        if code && edit {
            let mut b = F::new("", "", FK::Note);
            b.button = if st == "not_connected" { "Connect" } else { "Reconnect" }.into();
            b.lead = LOG_IN;
            if st != "not_connected" {
                b.button2 = "Disconnect".into();
                b.lead2 = UNPLUG;
            }
            // Connect waits for the redirect URL, as the web's.
            b.button_off = if redirect.is_empty() { 1 } else { 0 };
            b.pressed = if st == "connected" { -1 } else { -2 };
            b.group = "oauth";
            fields.push(b);
        }
    }
    fields.push(heading("Usage"));
    fields.push(fact("Allowed hosts", &hosts(c).join("  ")));
    let last = if s(c, "lastUsedAt").is_empty() {
        "Never".to_string()
    } else {
        let mut w = ago(&s(c, "lastUsedAt"));
        if !s(c, "lastUsedIn").is_empty() {
            w.push_str(&format!(" in {}", s(c, "lastUsedIn")));
        }
        w
    };
    fields.push(fact("Last used", &last));
    fields.push(fact("Uses", &thousands(c["uses"].as_i64().unwrap_or(0))));
}

/// New Resource, New Credential, or one opened: its facts, Test
/// Connection, a Credential's connection and usage, then (for those who may
/// edit it) its name, type, description, folder and the type's fields.
fn resource_form(r: Option<&Value>, x: &Value, credential: bool) -> Form {
    let noun = if credential { "Credential" } else { "Resource" };
    let list: Vec<Value> = types(x).into_iter().filter(|t| (t["credential"].as_bool() == Some(true)) == credential).collect();
    let editable = !r.is_some_and(|r| s(r, "access") != "edit");
    let kind = r.map(|r| s(r, "type").into_owned()).unwrap_or_else(|| list.first().map(|t| s(t, "name").into_owned()).unwrap_or_default());
    let ty = list.iter().find(|t| s(t, "name") == kind).cloned();
    let stored: Vec<String> = r.map(|r| arr(&r["secrets"]).iter().filter_map(Value::as_str).map(str::to_string).collect()).unwrap_or_default();
    let mut fields = vec![];
    // The type beside the title, as the web's badge.
    let tag = if r.is_some() { ty.as_ref().map(|t| s(t, "title").into_owned()).unwrap_or_else(|| kind.clone()) } else { String::new() };
    if let Some(r) = r {
        let access = match s(r, "access").as_ref() {
            "read" => "Read",
            "use" => "Use",
            "edit" => "Edit",
            other => other,
        }
        .to_string();
        fields.extend(fact_grid(
            vec![
                ("Folder".into(), s(r, "folder").into_owned(), 0),
                ("Your access".into(), access, 0),
                ("Changed by".into(), s(r, "updatedBy").into_owned(), 0),
                ("Changed".into(), ago(&s(r, "updatedAt")), 0),
                ("Secrets".into(), if stored.is_empty() { "None stored".to_string() } else { format!("{} stored", stored.join(", ")) }, 0),
            ],
            2,
        ));
        if s(r, "access") != "read" && ty.as_ref().is_some_and(|t| t["testable"].as_bool() == Some(true)) {
            let mut b = F::new("", "", FK::Note);
            b.button = "Test Connection".into();
            b.lead = CABLE;
            b.group = "test";
            fields.push(b);
            let mut res = F::line("", &[("", 11)]);
            res.hidden = true;
            res.group = "result";
            fields.push(res);
        }
        if credential {
            credential_extra(r, x, &mut fields);
        }
    }
    let title = r.map(|r| s(r, "name").into_owned()).unwrap_or_else(|| format!("New {noun}"));
    if !editable {
        // Read only: the values, secrets as Stored.
        if let (Some(r), Some(ty)) = (r, ty.as_ref()) {
            let schema = &ty["schema"];
            let mut values = vec![];
            for n in names(schema) {
                let p = &schema["properties"][n.as_str()];
                let label = if s(p, "title").is_empty() { n.clone() } else { s(p, "title").into_owned() };
                let v = &r["value"][n.as_str()];
                if stored.contains(&n) {
                    // The web's key before the word.
                    values.push((label, "Stored".to_string(), 18));
                } else if v.is_null() {
                    values.push((label, "—".to_string(), 0));
                } else {
                    values.push((label, shown(v), 2));
                }
            }
            fields.extend(fact_grid(values, 2));
        }
        let mut f = Form::new("cn-resource", &title, "GET", String::new(), fields);
        f.tag = tag;
        f.place = 5;
        f.submit = String::new();
        f.cancel = "Close".into();
        f.data = json!({ "id": r.map(|r| s(r, "id").into_owned()).unwrap_or_default() });
        f.act = Some(inspector_act);
        f.inline = true;
        return f;
    }
    let name = F::text("name", "Name")
        .value(&r.map(|r| s(r, "name").into_owned()).unwrap_or_default())
        .required()
        .valid(name_ok, "Letters, digits, dots, dashes and underscores")
        .half();
    let mut kind_field = F::new("type", "Type", FK::Select(list.iter().map(|t| (s(t, "name").into_owned(), s(t, "title").into_owned())).collect())).half();
    kind_field.choose(&kind);
    kind_field.disabled = r.is_some();
    let about = F::text("description", "Description").value(&r.map(|r| s(r, "description").into_owned()).unwrap_or_default());
    let mut folders = vec![(String::new(), "No folder".to_string())];
    folders.extend(arr(&x["folders"]).iter().map(|f| (s(f, "id").into_owned(), s(f, "name").into_owned())));
    let mut folder = F::new("folderId", "Folder", FK::Select(folders));
    folder.choose(&r.map(|r| s(r, "folderId").into_owned()).unwrap_or_default());
    fields.extend([name, kind_field, about, folder]);
    let mut legend = F::new("", "", FK::Note);
    legend.item = 6;
    legend.frame = 1;
    let legend_at = fields.len();
    fields.push(legend);
    // Every type's fields, those of the chosen type shown (adjust): a
    // field's place, type, name and kind in data.
    let value = r.map(|r| r["value"].clone()).unwrap_or_else(|| json!({}));
    let mut entries = vec![];
    let offered: Vec<Value> = if r.is_some() { ty.iter().cloned().collect() } else { list.clone() };
    for ty in &offered {
        let tname = s(ty, "name").into_owned();
        let schema = &ty["schema"];
        let required: Vec<String> = arr(&schema["required"]).iter().filter_map(Value::as_str).map(str::to_string).collect();
        let mine = tname == kind && r.is_some();
        for n in names(schema) {
            let p = &schema["properties"][n.as_str()];
            let title = if s(p, "title").is_empty() { n.clone() } else { s(p, "title").into_owned() };
            let label = title.clone();
            let now = if mine { value[n.as_str()].clone() } else { Value::Null };
            let k = field_kind(p);
            let mut fl = match k {
                "secret" => {
                    let has = mine && stored.contains(&n);
                    F::new("", &label, FK::Secret).placeholder(if has { "Stored · leave empty to keep" } else { "Not set" })
                }
                "enum" => {
                    let options = arr(&p["enum"]);
                    let mut o = vec![(String::new(), "Choose…".to_string())];
                    o.extend(options.iter().enumerate().map(|(i, v)| (i.to_string(), shown(v))));
                    let mut fl = F::new("", &label, FK::Select(o));
                    fl.chosen = options.iter().position(|v| *v == now).map_or(0, |i| i + 1);
                    fl
                }
                "bool" => {
                    let mut fl = F::new("", &title, FK::Check);
                    fl.on = now.as_bool() == Some(true);
                    fl
                }
                "number" => F::new("", &label, FK::Number).value(&if now.is_number() { now.to_string() } else { String::new() }),
                "json" => {
                    let mut fl = F::new("", &label, FK::Multi)
                        .value(&if now.is_null() { String::new() } else { serde_json::to_string_pretty(&now).unwrap_or_default() })
                        .valid(|t| serde_json::from_str::<Value>(t).is_ok(), "Enter JSON.");
                    fl.mono = true;
                    fl
                }
                _ => {
                    let multi = matches!(s(p, "format").as_ref(), "textarea" | "code");
                    F::new("", &label, if multi { FK::Multi } else { FK::Text }).value(&shown(&now))
                }
            };
            fl.hint = s(p, "description").into_owned();
            fl.marked = required.contains(&n);
            entries.push(json!({ "at": fields.len(), "type": tname, "name": n, "kind": k, "enum": p["enum"] }));
            fields.push(fl);
            if k == "secret" && mine && stored.contains(&n) {
                entries.push(json!({ "at": fields.len(), "type": tname, "name": n, "kind": "clear" }));
                fields.push(F::new("", "Remove the stored value", FK::Check));
            }
        }
    }
    let refs_at = fields.len();
    fields.push(words(REFERENCES));
    if r.is_some() {
        let mut d = F::new("", "", FK::Note);
        d.button = "Delete".into();
        d.lead = TRASH;
        d.group = "delete";
        fields.push(d);
    }
    let (method, path) = match r {
        Some(r) => ("PUT", format!("/api/connection-resources/{}", crate::search::encode(&s(r, "id")))),
        None => ("POST", "/api/connection-resources".to_string()),
    };
    let mut f = Form::new("cn-resource", &title, method, path, fields);
    f.tag = tag;
    f.submit = if r.is_some() { format!("Save {noun}") } else { format!("Create {noun}") };
    f.cancel = if r.is_some() { "Close" } else { "Cancel" }.into();
    f.base = json!({ "workspaceId": s(&x["workspace"], "id"), "version": r.map(|r| r["version"].clone()).unwrap_or(json!(0)) });
    f.data = json!({
        "id": r.map(|r| s(r, "id").into_owned()).unwrap_or_default(),
        "name": r.map(|r| s(r, "name").into_owned()).unwrap_or_default(),
        "credential": credential,
        "kind": kind,
        "value": value,
        "fields": entries,
        "legend": legend_at,
        "refs": refs_at,
        "types": offered.iter().map(|t| json!({ "name": t["name"], "title": t["title"], "description": t["description"] })).collect::<Vec<_>>(),
    });
    f.ready = |f| f.get("type").is_some_and(|x| !x.choice().is_empty());
    f.adjust = adjust;
    f.shape = shape;
    f.act = Some(inspector_act);
    // One opened sits beside the list, as the web's Inspector.
    f.inline = r.is_some();
    f.done = format!("{noun} saved.");
    f.saved = Some(reload);
    (f.adjust)(&mut f);
    f
}

/// Shows the chosen type's fields in their frame, its legend, and the
/// references the text fields hold.
fn adjust(f: &mut Form) {
    let chosen = f.get("type").map(|x| x.choice().to_string()).unwrap_or_default();
    let entries = arr(&f.data["fields"]);
    let mut shown_at = vec![];
    let mut refs = vec![];
    for e in &entries {
        let at = e["at"].as_u64().unwrap_or(0) as usize;
        let on = s(e, "type") == chosen;
        if let Some(x) = f.fields.get_mut(at) {
            x.hidden = !on;
            x.frame = 0;
            if on {
                shown_at.push(at);
                let v = x.value.trim();
                if s(e, "kind") == "text" && (v.starts_with("$res:") || v.starts_with("$var:") || v.starts_with("$secret:")) {
                    refs.push(s(e, "name").into_owned());
                }
            }
        }
    }
    for (i, at) in shown_at.iter().enumerate() {
        f.fields[*at].frame = if i + 1 == shown_at.len() { 3 } else { 2 };
    }
    let ty = arr(&f.data["types"]).into_iter().find(|t| s(t, "name") == chosen);
    let legend = f.data["legend"].as_u64().unwrap_or(0) as usize;
    if let Some(l) = f.fields.get_mut(legend) {
        l.hidden = ty.is_none();
        l.label = ty.as_ref().map(|t| format!("{} fields", s(t, "title"))).unwrap_or_default();
        l.hint = ty.as_ref().map(|t| s(t, "description").into_owned()).unwrap_or_default();
        l.frame = if shown_at.is_empty() { 4 } else { 1 };
    }
    let at = f.data["refs"].as_u64().unwrap_or(0) as usize;
    if let Some(n) = f.fields.get_mut(at) {
        n.hint = if refs.is_empty() { REFERENCES.to_string() } else { format!("{REFERENCES} References: {}.", refs.join(", ")) };
    }
}

/// The web's body: the value from the chosen type's fields (empty ones
/// left out, secrets only when typed), the stored secrets to remove, and
/// no folder as null.
fn shape(f: &Form, body: &mut Value) {
    let chosen = s(body, "type").into_owned();
    let mut value: Map<String, Value> = if chosen == s(&f.data, "kind") { f.data["value"].as_object().cloned().unwrap_or_default() } else { Map::new() };
    let mut clear = vec![];
    for e in arr(&f.data["fields"]) {
        if s(&e, "type") != chosen {
            continue;
        }
        let Some(x) = f.fields.get(e["at"].as_u64().unwrap_or(0) as usize) else { continue };
        let n = s(&e, "name").into_owned();
        match s(&e, "kind").as_ref() {
            "clear" => {
                if x.on {
                    clear.push(n);
                }
            }
            "bool" => {
                if x.on || value.contains_key(&n) {
                    value.insert(n, json!(x.on));
                }
            }
            "number" => {
                let t = x.value.trim();
                match t.parse::<i64>().map(Value::from).or_else(|_| t.parse::<f64>().map(Value::from)) {
                    Ok(v) if !t.is_empty() => {
                        value.insert(n, v);
                    }
                    _ => {
                        value.remove(&n);
                    }
                }
            }
            "enum" => match x.chosen {
                0 => {
                    value.remove(&n);
                }
                i => {
                    value.insert(n, e["enum"][i - 1].clone());
                }
            },
            "json" => match serde_json::from_str::<Value>(x.value.trim()) {
                Ok(v) if !x.value.trim().is_empty() => {
                    value.insert(n, v);
                }
                _ => {
                    value.remove(&n);
                }
            },
            // Text and secrets: what was typed; empty leaves it out (a
            // secret then keeps the stored one).
            _ => {
                if x.value.is_empty() {
                    value.remove(&n);
                } else {
                    value.insert(n, json!(x.value));
                }
            }
        }
    }
    body["value"] = Value::Object(value);
    body["clear"] = json!(clear);
    if s(body, "folderId").is_empty() {
        body["folderId"] = Value::Null;
    }
}

/// The inspector's buttons: Test Connection, Copy, Connect and Disconnect,
/// and Delete.
fn inspector_act(app: &crate::App, i: usize, which: usize) {
    let (group, d) = {
        let slot = app.form.borrow();
        let Some(f) = slot.as_ref() else { return };
        (f.fields.get(i).map(|x| x.group).unwrap_or(""), f.data.clone())
    };
    match group {
        "test" => test(app, s(&d, "id").into_owned()),
        "copy" => {
            let url = page(app).map(|x| s(&x["credentials"], "redirectUrl").into_owned()).unwrap_or_default();
            if arboard::Clipboard::new().and_then(|mut c| c.set_text(url)).is_ok() {
                if let Some(f) = app.form.borrow_mut().as_mut() {
                    if let Some(x) = f.fields.get_mut(i) {
                        x.button = "Copied".into();
                    }
                }
                app.form_paint(true);
            } else {
                app.summary("Could not copy; select the Redirect URL instead.");
            }
        }
        // Connecting is the provider's sign-in, and disconnecting takes the
        // tokens away: the browser does both.
        "oauth" => {
            let _ = which;
            app.close_form();
            app.open_browser(CONNECTIONS.web);
        }
        "delete" => {
            if d["credential"].as_bool() == Some(true) {
                // Removing a Credential takes access away: the browser asks and does it.
                app.close_form();
                app.open_browser(CONNECTIONS.web);
            } else {
                app.open_form(delete_form(&s(&d, "id"), &s(&d, "name")));
            }
        }
        _ => {}
    }
}

/// Test Connection: Core contacts the system, and the dialog shows how it went.
fn test(app: &crate::App, id: String) {
    let Some(client) = app.client() else { return };
    if let Some(f) = app.form.borrow_mut().as_mut() {
        for x in f.fields.iter_mut() {
            if x.group == "test" {
                x.button = "Testing…".into();
                x.button_off = 1;
            }
        }
    }
    app.form_paint(true);
    let path = format!("/api/connection-resources/{}/test", crate::search::encode(&id));
    app.rt.spawn(async move {
        let r = client.call("POST", &path, &[], None).await;
        crate::on_ui(move |app, _| {
            let (ok, said) = match r {
                Ok(v) if v["ok"].as_bool() == Some(true) => (true, format!("Connected in {} ms", v["milliseconds"].as_i64().unwrap_or(0))),
                Ok(v) => (false, format!("Failed: {}", s(&v, "message"))),
                Err(e) => (false, format!("Failed: {}", crate::pages::explain(&e))),
            };
            if let Some(f) = app.form.borrow_mut().as_mut().filter(|f| s(&f.data, "id") == id) {
                for x in f.fields.iter_mut() {
                    if x.group == "test" {
                        x.button = "Test Connection".into();
                        x.button_off = 0;
                    }
                    if x.group == "result" {
                        x.hidden = false;
                        x.table = vec![vec![said.clone()]];
                        x.table_tones = vec![if ok { 11 } else { 13 }];
                    }
                }
            }
            app.form_paint(true);
        });
    });
}

/// Delete: the resource moves to the workspace's trash, as the web's.
fn delete_form(id: &str, name: &str) -> Form {
    let mut w = F::new("", "", FK::Note)
        .hint("Runs that name it will fail. It moves to the workspace's trash, with its secrets still encrypted, until the trash is emptied.");
    w.item = 13;
    let path = format!("/api/connection-resources/{}", crate::search::encode(id));
    let mut f = Form::new("cn-delete", &format!("Delete {name}?"), "DELETE", path.clone(), vec![w]);
    f.submit = "Move to Trash".into();
    f.danger = true;
    f.base = json!({ "_path": path });
    f.local = Some(|app, body| {
        super::vulnerabilities::call(app, "DELETE", s(&body, "_path").into_owned(), None, |app, _| {
            app.close_form();
            app.summary("Moved to the workspace's trash.");
            reload(app);
        });
    });
    f
}

/// A type the person may only read: its name, title, description and
/// schema, as the web's read-only TypeEditor.
fn type_form(ty: &Value) -> Form {
    let mut fields = vec![];
    if ty["builtin"].as_bool() == Some(true) {
        fields.push(F::line("", &[("Built in", 10)]));
    }
    let mut name = F::text("", "Name").value(&s(ty, "name")).hint("Lower case; resources refer to it.").half();
    name.disabled = true;
    let mut title = F::text("", "Title").value(&s(ty, "title")).half();
    title.disabled = true;
    let mut about = F::text("", "Description").value(&s(ty, "description"));
    about.disabled = true;
    let mut schema = F::new("", "Schema", FK::Multi).value(&serde_json::to_string_pretty(&ty["schema"]).unwrap_or_default());
    schema.disabled = true;
    schema.mono = true;
    schema.tag = "JSON".into();
    schema.rows = 14;
    fields.extend([name, title, about, schema]);
    let mut f = Form::new("cn-type", &s(ty, "title"), "GET", String::new(), fields);
    f.wide = true;
    f.submit = String::new();
    f.cancel = "Close".into();
    f
}

pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    let res = arr(&x["resources"]);
    let by = |n: &str| res.iter().find(|r| s(r, "name") == n).cloned();
    let cred = |n: &str| credentials(&x).into_iter().find(|r| s(r, "name") == n);
    match id {
        "new" => Some(resource_form(None, &x, false)),
        "edit" => by("orders-db").map(|r| resource_form(Some(&r), &x, false)),
        "read" => by("alerts-mail").map(|r| resource_form(Some(&r), &x, false)),
        "delete" => Some(delete_form("cr1", "orders-db")),
        "new-credential" => Some(resource_form(None, &x, true)),
        "credential" => cred("github-ops").map(|c| resource_form(Some(&c), &x, true)),
        "type" => type_of(&x, "postgresql").map(|t| type_form(&t)),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static CONNECTIONS: Spec = Spec {
    slug: "connections",
    crumb: "Automation › Connections",
    title: "Connections",
    description: "Databases, buckets, APIs and credentials that Actions, Flows and apps use by name, with their secrets kept on Core.",
    tab_names: &[],
    // The tab reads the folders; the resources, types and Credentials come
    // whole with the page (extra), since secret field names are kept.
    tabs: &[Tab {
        path: "/api/workspaces/{workspace}/folders",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Resource", 280.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No resources yet.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/workspaces/w1/folders"]]),
    }],
    web: "/#Connections",
    live: "api:/connection-resources",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn saving_a_resource_sends_what_the_web_sends() {
        let f = demo_form("edit").expect("edit");
        assert_eq!(f.method, "PUT");
        assert_eq!(f.path, "/api/connection-resources/cr1");
        let b = f.body();
        assert_eq!(b["workspaceId"], "w1");
        assert_eq!(b["name"], "orders-db");
        assert_eq!(b["type"], "postgresql");
        assert_eq!(b["folderId"], "f1");
        assert_eq!(b["version"], 4);
        // The fields as read; the stored password is not sent, nor removed.
        assert_eq!(b["value"], json!({ "host": "db.shop.internal", "port": 5432, "user": "importer", "dbname": "orders", "sslmode": "require" }));
        assert_eq!(b["clear"], json!([]));
        let n = demo_form("new").expect("new");
        assert_eq!(n.method, "POST");
        let b = n.body();
        assert_eq!(b["type"], "postgresql");
        assert_eq!(b["folderId"], Value::Null);
        assert_eq!(b["value"], json!({}));
        assert_eq!(b["version"], 0);
    }

    #[test]
    fn only_the_chosen_types_fields_show() {
        let mut n = demo_form("new").expect("new");
        n.field("type").expect("type").choose("s3");
        (n.adjust)(&mut n);
        let shown: Vec<&str> = n.fields.iter().filter(|f| !f.hidden && f.key.is_empty() && f.kind != FK::Note).map(|f| f.label.as_str()).collect();
        assert!(shown.contains(&"Bucket"));
        assert!(!shown.contains(&"Database"));
        assert!(n.fields.iter().any(|f| f.label == "Bucket" && f.marked && !f.required));
        assert_eq!(n.body()["type"], "s3");
    }
}
