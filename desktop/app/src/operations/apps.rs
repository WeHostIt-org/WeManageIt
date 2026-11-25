//! Apps (Automation, administrators), as the web's page: the setting that
//! lets apps be published to anyone, then each app as a button with its
//! framework, address and deployed version. New App is native. An app's
//! editor (its files in a code editor, settings, backends, tables, builds
//! and previews) is a rich editor, so it opens in the embedded web view.

use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{row, sec, t, Cx};
use crate::TableCell;

/// The page's width for laying out the app buttons, as the window opens.
const LINE: f32 = 1086.0;

pub async fn extra(client: &wemanageit::Client) -> Value {
    let settings = client.call("GET", "/api/apps/settings", &[], None).await.unwrap_or(Value::Null);
    json!({ "anonymous": settings["anonymous"].as_bool().unwrap_or(false), "workspace": super::catalog::workspace_id() })
}

pub fn demo_extra() -> Value {
    json!({ "anonymous": demo_data()["/apps/settings"]["anonymous"], "workspace": "w1" })
}

/// Each app's line, its buttons laid out as the web wraps them: an
/// estimate of each button's width from its words.
fn lines(items: &[Value]) -> Vec<f32> {
    let mut out = vec![];
    let (mut line, mut used) = (0.0_f32, 0.0_f32);
    for a in items {
        let (name, sub, badge) = words(a);
        let w = name.chars().count() as f32 * 7.6 + sub.chars().count() as f32 * 6.8 + badge.chars().count() as f32 * 6.8 + 28.0 + 46.0;
        if used > 0.0 && used + w > LINE {
            line += 1.0;
            used = 0.0;
        }
        used += w;
        out.push(line);
    }
    out
}

fn words(a: &Value) -> (String, String, String) {
    let d = &a["deployed"];
    let badge = if d.is_object() { format!("deployed v{}", d["version"]) } else { "not deployed".into() };
    (s(a, "name").into_owned(), format!("{} · /apps/{}", s(a, "framework"), s(a, "path")), badge)
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (items, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(APPS.title.into());
    let mut bands = vec![];
    let mut check = row(vec![t("Allow apps to be published to anyone, without signing in")]);
    check.kind = 5;
    check.on = x["anonymous"].as_bool().unwrap_or(false);
    let mut bar = sec("ap-anon", 13, "");
    bar.rows = super::model(vec![check]);
    bar.widths = super::model(vec![420.0]);
    bands.push(crate::kube::one(bar));
    if items.is_empty() {
        let mut k = sec("ap-empty", 14, "No Apps Yet");
        k.note = "Create one with New App from a React, Svelte or TypeScript template, or push one with wmi apps push. Apps are served at /apps/<path> in a sandbox.".into();
        bands.push(crate::kube::one(k));
    } else {
        let rows = items
            .iter()
            .map(|a| {
                let (name, sub, badge) = words(a);
                row(vec![t(name), t(sub), t(badge).tone(if a["deployed"].is_object() { 11 } else { 14 })])
            })
            .collect();
        let mut list = sec("ap-list", 29, "");
        list.rows = super::model(rows);
        list.widths = super::model(lines(&items));
        bands.push(crate::kube::one(list));
        let mut k = sec("ap-choose", 14, "Choose or Create an App");
        k.foot = true;
        k.note = "Apps are served at /apps/<path> in a sandbox; their frontends call backends and tables through the wmi module.".into();
        bands.push(crate::kube::one(k));
    }
    let head = vec![crate::ActionItem { id: "ap-new".into(), label: "New App".into(), primary: true, needs_row: false, danger: false }];
    crate::panels::show(st, "apps", APPS.description, head, bands);
}

/// A path from the name, as the web's: lowercase letters, digits and dashes.
fn slug(name: &str) -> String {
    let mut out = String::new();
    for c in name.to_lowercase().chars() {
        if c.is_ascii_lowercase() || c.is_ascii_digit() {
            out.push(c);
        } else if !out.ends_with('-') {
            out.push('-');
        }
    }
    out.trim_matches('-').to_string()
}

/// New App, as the web's: a name, a path and a framework template.
fn create_form(workspace: &str) -> Form {
    let name = F::text("name", "App name").valid(|t| !t.trim().is_empty() && t.chars().count() <= 80, "Enter a name of up to 80 characters.");
    let path = F::text("path", "Path").placeholder("from the name").hint("The app is served at /apps/<path>. Lowercase letters, digits and dashes.");
    let framework = F::new(
        "framework",
        "Framework",
        FK::Select(vec![("react".into(), "React".into()), ("svelte".into(), "Svelte".into()), ("vanilla".into(), "TypeScript, no framework".into())]),
    );
    let mut note = F::new("", "", FK::Note).hint("Starts from a template with a frontend, a stylesheet and a backend in backend/hello.ts.");
    note.item = 6;
    let mut f = Form::new("ap-new", "New App", "POST", "/api/apps".to_string(), vec![name, path, framework, note]);
    f.submit = "Create App".into();
    f.base = json!({ "workspaceId": workspace });
    f.ready = |f| f.get("name").is_some_and(|x| !x.value.trim().is_empty());
    f.shape = |f, body| {
        let given = f.get("path").map(|x| x.value.trim().to_string()).unwrap_or_default();
        let name = f.get("name").map(|x| x.value.clone()).unwrap_or_default();
        body["path"] = json!(if given.is_empty() { slug(&name) } else { given });
    };
    // The new app opens in its editor, as the web opens it.
    f.local = Some(|app, body| {
        app.close_form();
        let Some(client) = app.client() else { return };
        app.rt.spawn(async move {
            let r = client.call("POST", "/api/apps", &[], Some(body)).await;
            crate::on_ui(move |app, _| match r {
                Ok(v) => {
                    again(app);
                    app.open_web(&format!("/#Apps?app={}", crate::search::encode(&s(&v, "id"))));
                }
                Err(e) => app.summary(crate::pages::explain(&e)),
            });
        });
    });
    f
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "ap-new" {
        return false;
    }
    let ws = page_data(app).map(|(_, x)| s(&x, "workspace").into_owned()).unwrap_or_default();
    app.open_form(create_form(&ws));
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((all, x)) = page_data(app) else { return };
    match (sid, id) {
        ("ap-anon", "toggle") => {
            let on = !x["anonymous"].as_bool().unwrap_or(false);
            super::vulnerabilities::call(app, "PUT", "/api/apps/settings".into(), Some(json!({ "anonymous": on })), |app, _| again(app));
        }
        // An app opens in its editor.
        ("ap-list", "link") => {
            if let Some(a) = all.get(row.max(0) as usize) {
                app.open_web(&format!("/#Apps?app={}", crate::search::encode(&s(a, "id"))));
            }
        }
        _ => {}
    }
}

pub fn demo_form(id: &str) -> Option<Form> {
    (id == "new").then(|| create_form("w1"))
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static APPS: Spec = Spec {
    slug: "apps",
    crumb: "Automation › Apps",
    title: "Apps",
    description: "Internal apps with React, Svelte or plain TypeScript frontends, backends that run on your workers, and permitted data tables.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/apps",
        query: &[("workspace", "{workspace}")],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("App", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No apps in this workspace.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/apps"]]),
    }],
    web: "/#Apps",
    live: "api:/apps",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::super::checkouts::arr;
    use super::*;

    #[test]
    fn apps_wrap_and_paths_read_as_the_web() {
        let all = arr(&demo_data()["/apps"]);
        assert_eq!(lines(&all), vec![0.0, 0.0, 1.0]);
        assert_eq!(slug("Stock  Counter!"), "stock-counter");
        let mut f = create_form("w1");
        assert!(!(f.ready)(&f));
        f.fields[0].value = "Shelf Labels".into();
        let b = f.body();
        assert_eq!(b["path"], "shelf-labels");
        assert_eq!(b["framework"], "react");
        assert_eq!(b["workspaceId"], "w1");
    }
}
