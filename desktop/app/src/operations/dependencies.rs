//! Dependencies (Automation, administrators), as the web's page: the
//! workspace's dependency sets (New Set and editing one in the page),
//! the private registries (each edited in a dialog) and the dependency
//! cache (edited in the page, saved with Save Settings), then the caches
//! on Servers. Deleting a set and removing a cache are permanent, so they
//! open the browser.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use super::draft::{self, field, Field, Kind};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::{legend, muted};
use crate::kube::{act, row, sec, t, Cx};
use crate::{KRow, TableCell};

thread_local! {
    /// The set being edited (Null: none).
    static EDITING: RefCell<Value> = const { RefCell::new(Value::Null) };
    /// The cache settings as typed (Null: as saved).
    static CACHE: RefCell<Value> = const { RefCell::new(Value::Null) };
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let get = |p: &'static str| async move { client.call("GET", p, &[], None).await.unwrap_or(Value::Null) };
    json!({
        "settings": get("/api/action-dependencies/settings").await,
        "caches": get("/api/action-dependencies/caches").await,
        "values": get("/api/stack-values").await,
        "workspace": super::catalog::workspace_id(),
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    json!({
        "settings": d["/action-dependencies/settings"],
        "caches": d["/action-dependencies/caches"],
        "values": d["/stack-values"],
        "workspace": "w1",
    })
}

fn ecosystems(x: &Value) -> Vec<Value> {
    arr(&x["settings"]["ecosystems"])
}

fn label(x: &Value, id: &str) -> String {
    ecosystems(x).iter().find(|e| s(e, "id") == id).map(|e| s(e, "label").into_owned()).unwrap_or_else(|| id.to_string())
}

fn secrets(x: &Value, none: &str) -> Vec<(String, String)> {
    let mut out = vec![(String::new(), none.to_string())];
    out.extend(arr(&x["values"]).iter().map(|v| (s(v, "name").into_owned(), s(v, "name").into_owned())));
    out
}

// ---- Dependency sets ----------------------------------------------------------------

/// A set as the draft keeps it: its packages as lines.
fn set_draft(v: &Value) -> Value {
    let lines: Vec<&str> = v["content"].as_str().unwrap_or("").split('\n').collect();
    json!({ "id": v["id"], "name": v["name"], "ecosystem": v["ecosystem"], "content": lines, "default": v["default"].as_bool().unwrap_or(false) })
}

fn set_fields(x: &Value, d: &Value) -> Vec<Field> {
    let syntax = ecosystems(x).iter().find(|e| e["id"] == d["ecosystem"]).map(|e| s(e, "syntax").into_owned()).unwrap_or_else(|| "name@version".into());
    let mut packages = field("/content", "Packages", Kind::Lines).hint(format!("One per line, such as {syntax}; # starts a comment."));
    packages.half = false;
    let mut default = field("/default", "Default for this ecosystem in the workspace", Kind::Check);
    default.half = false;
    vec![
        field("/name", "Set name", Kind::Text),
        field("/ecosystem", "Ecosystem", Kind::Select(ecosystems(x).iter().map(|e| (s(e, "id").into_owned(), s(e, "label").into_owned())).collect())),
        packages,
        default,
    ]
}

/// Rows before the set form: the words and the sets.
fn sets_rows(sets: &[Value], x: &Value) -> Vec<KRow> {
    let mut rows = vec![coded("A default set applies to every Action of its language in this workspace without a requirements block: its packages are installed and its versions pin the packages scripts import. Other sets are named from a requirements block with ", "@name", ".")];
    if sets.is_empty() {
        rows.push(muted("No dependency sets in this workspace."));
    }
    for v in sets {
        let lines = v["content"].as_str().unwrap_or("").lines().filter(|l| !l.trim().is_empty()).count();
        let badge = if v["default"].as_bool() == Some(true) { t("default").tone(11) } else { t("") };
        rows.push(KRow {
            cells: super::model(vec![
                t(s(v, "name").into_owned()),
                t(label(x, &s(v, "ecosystem"))),
                badge,
                t(format!("· {lines} lines, {}", s(v, "updatedBy"))),
            ]),
            kind: 32,
            ..Default::default()
        });
    }
    rows
}

fn sets_panel(sets: &[Value], x: &Value) -> crate::KSec {
    let mut rows = sets_rows(sets, x);
    let at = rows.len();
    let mut widths: Vec<f32> = (0..at).flat_map(|i| [i as f32, -2.0]).collect();
    let editing = EDITING.with(|e| e.borrow().clone());
    let mut k = sec("dp-sets", 7, "Dependency Sets");
    k.unruled = true;
    if editing.is_object() {
        let (rs, ws, _) = draft::rows_per(&set_fields(x, &editing), &editing, 2);
        widths.extend(ws.iter().map(|w| if *w >= 0.0 { w + at as f32 } else { *w }));
        rows.extend(rs);
        let mut buttons = vec![];
        if !s(&editing, "id").is_empty() {
            let mut del = act("dp-set-delete", "Delete Set", false);
            del.danger = true;
            buttons.push(del);
        }
        buttons.push(act("dp-set-cancel", "Cancel", false));
        buttons.push(act("dp-set-save", "Save Set", true));
        k.buttons = super::model(buttons);
    } else {
        k.buttons = super::model(vec![crate::kube::plus(act("dp-set-new", "New Set", false))]);
    }
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 2;
    k.foot = true;
    k
}

// ---- Registries and the cache -------------------------------------------------------

fn registry_table(x: &Value) -> crate::KSec {
    let regs = &x["settings"]["registries"];
    let rows = ecosystems(x)
        .iter()
        .map(|e| {
            let r = &regs[s(e, "id").as_ref()];
            let id = s(e, "id");
            let url = if s(r, "url").is_empty() { t("Not set").tone(23) } else { t(s(r, "url").into_owned()) };
            let cred = if s(r, "credential").is_empty() { t("None").tone(23) } else { t(s(r, "credential").into_owned()) };
            let scope = if id == "npm" || id == "go" {
                if s(r, "scope").is_empty() {
                    t("Any").tone(23)
                } else {
                    t(s(r, "scope").into_owned())
                }
            } else {
                t("—").tone(23)
            };
            let mut edit = t("");
            edit.button = "Edit".into();
            row(vec![t(s(e, "label").into_owned()), url, cred, scope, t(if r["exclusive"].as_bool() == Some(true) { "Yes" } else { "No" }), edit])
        })
        .collect();
    let mut k = crate::kube::table(
        sec("dp-regs", 0, ""),
        &["ECOSYSTEM", "REGISTRY URL", "CREDENTIAL", "SCOPE", "REPLACES PUBLIC", ""],
        &[0.22, 0.25, 0.15, 0.13, 0.17, 0.08],
        rows,
    );
    k.boxed = true;
    k
}

fn cache_now(x: &Value) -> Value {
    let c = CACHE.with(|c| c.borrow().clone());
    if c.is_object() {
        return c;
    }
    let saved = &x["settings"]["cache"];
    let s3 = if saved["s3"].is_object() {
        saved["s3"].clone()
    } else {
        json!({ "endpoint": "", "bucket": "", "accessKey": "", "secretKey": "", "pathStyle": true })
    };
    json!({ "retentionDays": saved["retentionDays"].as_i64().unwrap_or(30), "s3": s3 })
}

fn cache_fields(x: &Value) -> Vec<Field> {
    let mut path = field("/s3/pathStyle", "Path-style addressing (MinIO and most self-hosted services)", Kind::Check);
    path.half = false;
    vec![
        field("/retentionDays", "Remove caches unused for (days)", Kind::Number).hint("Checked whenever a Server installs packages."),
        field("/s3/endpoint", "S3 endpoint", Kind::Text).placeholder("https://s3.eu-west-1.amazonaws.com"),
        field("/s3/bucket", "Bucket", Kind::Text),
        field("/s3/region", "Region", Kind::Text).placeholder("us-east-1"),
        field("/s3/prefix", "Key prefix", Kind::Text),
        field("/s3/accessKey", "Access key (shared secret)", Kind::Select(secrets(x, "Choose…"))),
        field("/s3/secretKey", "Secret key (shared secret)", Kind::Select(secrets(x, "Choose…"))),
        path,
    ]
}

/// The rows before the cache form.
const CACHE_HEAD: usize = 2;

fn cache_panel(x: &Value) -> crate::KSec {
    let c = cache_now(x);
    let mut rows = vec![
        legend("Dependency Cache", ""),
        muted("Each Server keeps installed packages in a cache volume per lock. With an S3 bucket, a Server copies a cache there after installing, and other Servers start from that copy."),
    ];
    let mut widths: Vec<f32> = (0..CACHE_HEAD).flat_map(|i| [i as f32, -2.0]).collect();
    let (rs, ws, _) = draft::rows_per(&cache_fields(x), &c, 2);
    widths.extend(ws.iter().map(|w| if *w >= 0.0 { w + CACHE_HEAD as f32 } else { *w }));
    rows.extend(rs);
    let mut k = sec("dp-cache", 7, "");
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 2;
    k.buttons = super::model(vec![act("dp-save", "Save Settings", true)]);
    k.foot = true;
    k
}

fn caches_panel(x: &Value) -> crate::KSec {
    let all = arr(&x["caches"]);
    if all.is_empty() {
        let mut k = sec("dp-caches", 7, "Caches on Servers");
        k.unruled = true;
        k.rows = super::model(vec![muted("No Server has installed packages yet.")]);
        k.widths = super::model(vec![0.0, -2.0]);
        k.cols = 2;
        return k;
    }
    let now = super::now();
    let rows = all
        .iter()
        .map(|c| {
            let server = if s(c, "environment").is_empty() { s(c, "environmentId") } else { s(c, "environment") };
            let mut inst = t(s(c, "installer").into_owned());
            inst.sub = s(c, "image").as_ref().into();
            let mut remove = t("");
            remove.button = "Remove".into();
            let mut used = t(crate::infra::ago(&s(c, "usedAt"), now));
            if c["fromS3"].as_bool() == Some(true) {
                inst.sub = format!("{} · from S3", s(c, "image")).into();
            }
            used.tone = 23;
            row(vec![t(server.into_owned()), inst, t(c["packages"].to_string()), used, remove])
        })
        .collect();
    let mut k = crate::kube::table(
        sec("dp-caches", 0, "Caches on Servers"),
        &["SERVER", "INSTALLER", "PACKAGES", "LAST USED", ""],
        &[0.24, 0.36, 0.12, 0.16, 0.12],
        rows,
    );
    k.unruled = true;
    k
}

/// Muted words with one code name in monospace, as the web's <code>.
fn coded(before: &str, code: &str, after: &str) -> KRow {
    let mut r = muted(before);
    let mut c = t(before);
    c.sub = code.into();
    c.sub2 = after.into();
    c.mono = true;
    r.cells = super::model(vec![c]);
    r
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (sets, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(DEPENDENCIES.title.into());
    let mut regs_head = sec("dp-regs-head", 7, "Private Registries");
    regs_head.unruled = true;
    regs_head.rows = super::model(vec![coded(
        "For every workspace. Credentials come from a shared secret holding ",
        "user:password",
        " or a token; they reach only the containers that resolve and install packages, never the Action.",
    )]);
    regs_head.widths = super::model(vec![0.0, -2.0]);
    regs_head.cols = 2;
    let bands = vec![
        crate::kube::one(sets_panel(&sets, &x)),
        crate::kube::joined(vec![regs_head, registry_table(&x), cache_panel(&x)]),
        crate::kube::one(caches_panel(&x)),
    ];
    crate::panels::show(st, "dependencies", DEPENDENCIES.description, vec![], bands);
}

/// A registry, as its row in the web's table: its address, the shared
/// secret holding its credential, its scope (npm and Go) and whether it
/// replaces the public one.
fn registry_form(x: &Value, eco: &Value) -> Form {
    let id = s(eco, "id").into_owned();
    let r = &x["settings"]["registries"][id.as_str()];
    let mut fields = vec![F::text("url", "Registry URL").value(&s(r, "url")).placeholder("https://…"), {
        let mut c = F::new("credential", "Credential", FK::Select(secrets(x, "None")));
        c.choose(&s(r, "credential"));
        c
    }];
    if id == "npm" || id == "go" {
        fields.push(F::text("scope", "Scope").value(&s(r, "scope")).placeholder(if id == "npm" { "@acme" } else { "git.example.com/*" }));
    }
    let mut ex = F::new("exclusive", "Replaces the public registry", FK::Check);
    ex.value = if r["exclusive"].as_bool() == Some(true) { "true".into() } else { String::new() };
    fields.push(ex);
    let mut f = Form::new("dp-reg", &format!("{} Registry", s(eco, "label")), "PUT", "/api/action-dependencies/settings", fields);
    f.submit = "Save Registry".into();
    f.base = json!({ "ecosystem": id, "settings": x["settings"] });
    f.shape = |f, body| {
        let id = s(&f.base, "ecosystem").into_owned();
        let mut regs = f.base["settings"]["registries"].clone();
        if !regs.is_object() {
            regs = json!({});
        }
        let mut r = json!({ "url": body["url"], "credential": body["credential"], "exclusive": body["exclusive"].as_bool().unwrap_or(false) });
        if body.get("scope").is_some() {
            r["scope"] = body["scope"].clone();
        }
        regs[id.as_str()] = r;
        *body = json!({ "registries": regs, "cache": f.base["settings"]["cache"] });
    };
    f
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(_app: &crate::App, _id: &str) -> bool {
    false
}

fn save_set(app: &crate::App, x: &Value) {
    let d = EDITING.with(|e| e.borrow().clone());
    let content: Vec<String> = d["content"].as_array().map(|a| a.iter().map(|l| l.as_str().unwrap_or("").to_string()).collect()).unwrap_or_default();
    if s(&d, "name").trim().is_empty() {
        app.summary("Enter the set's name.");
        return;
    }
    let body = json!({ "name": d["name"], "ecosystem": d["ecosystem"], "content": content.join("\n"), "default": d["default"], "workspaceId": x["workspace"] });
    let (method, path) = if s(&d, "id").is_empty() {
        ("POST", "/api/action-dependency-sets".to_string())
    } else {
        ("PUT", format!("/api/action-dependency-sets/{}", crate::search::encode(&s(&d, "id"))))
    };
    super::vulnerabilities::call(app, method, path, Some(body), |app, _| {
        EDITING.with(|e| *e.borrow_mut() = Value::Null);
        again(app);
    });
}

fn save_settings(app: &crate::App, x: &Value) {
    let c = cache_now(x);
    let body = match draft::body(&cache_fields(x), &c) {
        Ok(b) => b,
        Err(e) => {
            app.summary(e);
            return;
        }
    };
    let s3 = &body["s3"];
    let keep = !s(s3, "endpoint").is_empty() || !s(s3, "bucket").is_empty();
    let out = json!({ "registries": x["settings"]["registries"], "cache": { "retentionDays": body["retentionDays"], "s3": if keep { s3.clone() } else { Value::Null } } });
    super::vulnerabilities::call(app, "PUT", "/api/action-dependencies/settings".into(), Some(out), |app, _| {
        CACHE.with(|c| *c.borrow_mut() = Value::Null);
        again(app);
    });
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((sets, x)) = page_data(app) else { return };
    let r = row.max(0) as usize;
    match (sid, id) {
        ("dp-sets", "link") => {
            if let Some(v) = sets.get(r.saturating_sub(1)) {
                EDITING.with(|e| *e.borrow_mut() = set_draft(v));
                app.render();
            }
        }
        (_, "dp-set-new") => {
            let eco = ecosystems(&x).first().map(|e| s(e, "id").into_owned()).unwrap_or_else(|| "python".into());
            EDITING.with(|e| *e.borrow_mut() = json!({ "name": "", "ecosystem": eco, "content": [""], "default": false }));
            app.render();
        }
        (_, "dp-set-cancel") => {
            EDITING.with(|e| *e.borrow_mut() = Value::Null);
            app.render();
        }
        (_, "dp-set-save") => save_set(app, &x),
        // Deleting a set is permanent: the browser asks and does it.
        (_, "dp-set-delete") => app.open_browser("/#Dependencies"),
        (_, "dp-save") => save_settings(app, &x),
        ("dp-regs", "cell-button") => {
            if let Some(e) = ecosystems(&x).get(r) {
                app.open_form(registry_form(&x, e));
            }
        }
        // Removing a cache is permanent: the browser does it.
        ("dp-caches", "cell-button") => app.open_browser("/#Dependencies"),
        ("dp-sets", "toggle") => change(app, sid, row, Change::Tick),
        ("dp-cache", "toggle") => change(app, sid, row, Change::Tick),
        _ => {}
    }
}

enum Change {
    Text(String),
    Tick,
    Pick(usize),
}

fn change(app: &crate::App, sid: &str, row: i32, how: Change) {
    let Some((sets, x)) = page_data(app) else { return };
    let (mut d, fields, at) = match sid {
        "dp-sets" => {
            let d = EDITING.with(|e| e.borrow().clone());
            if !d.is_object() {
                return;
            }
            let f = set_fields(&x, &d);
            (d, f, sets_rows(&sets, &x).len())
        }
        "dp-cache" => (cache_now(&x), cache_fields(&x), CACHE_HEAD),
        _ => return,
    };
    let Some(r) = (row.max(0) as usize).checked_sub(at) else { return };
    let changed = match how {
        Change::Text(t) => draft::typed(&fields, &mut d, r, &t),
        Change::Tick => draft::ticked(&fields, &mut d, r),
        Change::Pick(i) => draft::picked(&fields, &mut d, r, i),
    };
    if !changed {
        return;
    }
    match sid {
        "dp-sets" => EDITING.with(|e| *e.borrow_mut() = d),
        _ => CACHE.with(|c| *c.borrow_mut() = d),
    }
    app.render();
}

pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    change(app, sid, id.trim_start_matches("row-").parse().unwrap_or(-1), Change::Pick(i.max(0) as usize));
}

pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    change(app, sid, row, Change::Text(text.to_string()));
}

pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    match id {
        "registry" => Some(registry_form(&x, &ecosystems(&x)[1])),
        _ => None,
    }
}

/// The demo with a set open in the page (`dependencies+edit`).
pub fn demo_view(edit: bool) {
    let d = demo_data();
    EDITING.with(|e| *e.borrow_mut() = if edit { set_draft(&d["/action-dependency-sets"][0]) } else { Value::Null });
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static DEPENDENCIES: Spec = Spec {
    slug: "dependencies",
    crumb: "Automation › Dependencies",
    title: "Dependencies",
    description: "Packages Actions install: shared sets for this workspace, private registries and the dependency cache.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/action-dependency-sets",
        query: &[("workspace", "{workspace}")],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Set", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No dependency sets in this workspace.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/action-dependency-sets"]]),
    }],
    web: "/#Dependencies",
    live: "api:/action-dependency-sets",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn registries_and_the_cache_save_as_the_web() {
        let x = demo_extra();
        let f = registry_form(&x, &ecosystems(&x)[1]);
        let b = f.body();
        assert_eq!(b["registries"]["npm"]["scope"], "@acme");
        assert_eq!(b["registries"]["python"]["credential"], "inventory-db");
        assert_eq!(b["cache"]["retentionDays"], 30);
        let c = cache_now(&x);
        let mut d = c.clone();
        let fields = cache_fields(&x);
        assert!(draft::typed(&fields, &mut d, 0, "45"));
        assert_eq!(d["retentionDays"], 45);
        let sets = arr(&demo_data()["/action-dependency-sets"]);
        let v = set_draft(&sets[0]);
        assert_eq!(v["content"].as_array().map(Vec::len), Some(4));
        assert_eq!(sets_rows(&sets, &x).len(), 3);
    }
}
