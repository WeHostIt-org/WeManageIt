//! Versions (Delivery, administrators), as the web's page: every
//! deployment of the workspace's items with its message, filtered by kind
//! and item name, and Compare or Redeploy, native: the version against
//! the one before it or what is deployed now, as a line diff, then
//! Redeploy with a message. A variable's value is never shown.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::{choose, input};
use crate::kube::{row, sec, t, Cx};
use crate::TableCell;

const KINDS: [(&str, &str); 7] = [
    ("action", "Action"),
    ("flow", "Flow"),
    ("app", "App"),
    ("route", "HTTP route"),
    ("schedule", "Schedule"),
    ("trigger", "Trigger"),
    ("variable", "Variable"),
];

thread_local! {
    /// The kind and the item name filtered by.
    static FILTER: RefCell<(String, String)> = const { RefCell::new((String::new(), String::new())) };
    /// The version being compared.
    static ASKED: RefCell<Value> = const { RefCell::new(Value::Null) };
}

fn kind_label(k: &str) -> String {
    KINDS.iter().find(|(a, _)| *a == k).map(|(_, b)| b.to_string()).unwrap_or_else(|| k.to_string())
}

/// The list, filtered as the web asks Core (a variable for every
/// workspace).
pub async fn extra(client: &wemanageit::Client) -> Value {
    let (kind, name) = FILTER.with(|f| f.borrow().clone());
    if kind.is_empty() && name.is_empty() {
        return Value::Null;
    }
    let ws = super::catalog::workspace_id();
    let mut q: Vec<(&str, &str)> = vec![("kind", kind.as_str()), ("name", name.as_str())];
    if kind != "variable" {
        q.push(("workspace", ws.as_str()));
    }
    json!({ "list": client.call("GET", "/api/item-versions", &q, None).await.unwrap_or_else(|_| json!([])) })
}

pub fn demo_extra() -> Value {
    let (kind, name) = FILTER.with(|f| f.borrow().clone());
    if kind.is_empty() && name.is_empty() {
        return Value::Null;
    }
    let all = arr(&demo_data()["/item-versions"]);
    let list: Vec<Value> =
        all.into_iter().filter(|v| (kind.is_empty() || s(v, "kind") == kind) && s(v, "name").to_lowercase().contains(&name.to_lowercase())).collect();
    json!({ "list": list })
}

fn listed(items: Vec<Value>, x: &Value) -> Vec<Value> {
    if x["list"].is_array() {
        arr(&x["list"])
    } else {
        items
    }
}

/// The web's toLocaleString: "11/24/2026, 5:19:45 PM".
fn when(iso: &str) -> String {
    super::schedules::local(iso, "%-m/%-d/%Y, %-I:%M:%S %p")
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (items, x) = data(p);
    let list = listed(items, &x);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(VERSIONS.title.into());
    let (kind, name) = FILTER.with(|f| f.borrow().clone());
    let mut options = vec!["All kinds".to_string()];
    options.extend(KINDS.iter().map(|(_, l)| if *l == "Variable" { "Variables (all workspaces)".to_string() } else { format!("{l}s") }));
    let at = KINDS.iter().position(|(k, _)| *k == kind).map_or(0, |i| i + 1);
    let mut bar = crate::panels::filters("vr-filter", vec![choose("", &options, at, ""), input("", &name, "Item name", "")], &[203.0, 812.0]);
    // The web's history icon before the filters.
    bar.lead = "M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8 M3 3v5h5 M12 7v5l4 2".into();
    let mut bands = vec![crate::kube::one(bar)];
    if list.is_empty() {
        let mut k = sec("vr-empty", 14, "No Versions Yet");
        k.note = "Deploying an item keeps a version of it here.".into();
        bands.push(crate::kube::one(k));
    } else {
        let rows = list
            .iter()
            .map(|v| {
                let mut item = t(s(v, "name").into_owned());
                item.bold = true;
                item.sub = kind_label(&s(v, "kind")).into();
                let message = if s(v, "message").is_empty() { t("No message").tone(23) } else { t(s(v, "message").into_owned()) };
                let mut open = t("");
                open.button = "Compare or Redeploy".into();
                row(vec![item, t(format!("v{}", v["number"])).tone(14), message, t(s(v, "author").into_owned()), t(when(&s(v, "createdAt"))), open])
            })
            .collect();
        bands.push(crate::kube::one(crate::kube::table(
            sec("vr-list", 0, ""),
            &["ITEM", "VERSION", "MESSAGE", "BY", "DEPLOYED", ""],
            &[0.2, 0.105, 0.21, 0.08, 0.195, 0.21],
            rows,
        )));
    }
    let head = vec![crate::ActionItem { id: "vr-refresh".into(), label: "Refresh".into(), primary: false, needs_row: false, danger: false }];
    crate::panels::show(st, "versions", VERSIONS.description, head, bands);
}

/// The diff's lines and their kinds (1 added, 2 removed, 3 skipped).
pub(crate) fn lines(diff: &str) -> (Vec<String>, Vec<i32>) {
    let lines: Vec<String> = diff.trim_end_matches('\n').split('\n').filter(|_| !diff.is_empty()).map(str::to_string).collect();
    let tones = lines
        .iter()
        .map(|l| {
            if l.starts_with("+ ") {
                1
            } else if l.starts_with("- ") {
                2
            } else if l.starts_with("@@") {
                3
            } else {
                0
            }
        })
        .collect();
    (lines, tones)
}

/// Compare or Redeploy, as the web's dialog: who deployed it and why, the
/// diff against the version before it or what is deployed now, then a
/// message and Redeploy. `diffs` holds both diffs.
fn version_form(v: &Value, diffs: &Value) -> Form {
    let number = v["number"].as_i64().unwrap_or(0);
    let mut by = F::new("", "", FK::Note).hint(&format!(
        "Deployed by {} on {}{}",
        s(v, "author"),
        when(&s(v, "createdAt")),
        if s(v, "message").is_empty() { String::new() } else { format!(" · {}", s(v, "message")) }
    ));
    by.item = 6;
    let against = F::new(
        "_against",
        "Compare with",
        FK::Select(vec![("previous".into(), "the version before it".into()), ("current".into(), "what is deployed now".into())]),
    );
    let mut diff = F::new("", "", FK::Note).hint("No differences.");
    diff.item = 20;
    diff.group = "diff";
    let note = F::text("message", "Deploy message")
        .placeholder(&format!("Redeploy version {number}"))
        .hint("Redeploying makes this version current again, as a new version.");
    let mut f = Form::new(
        "vr-form",
        &format!("{} {} · Version {number}", kind_label(&s(v, "kind")), s(v, "name")),
        "POST",
        format!("/api/item-versions/{}/redeploy", crate::search::encode(&s(v, "id"))),
        vec![by, against, diff, note],
    );
    f.wide = true;
    f.submit = format!("Redeploy Version {number}");
    // The web's dialog closes from its corner only.
    f.cancel = String::new();
    f.base = json!({ "_diffs": diffs });
    f.adjust = |f| {
        let which = f.get("_against").map(|x| x.choice().to_string()).unwrap_or_default();
        let text = f.base["_diffs"][which.as_str()].as_str().unwrap_or("").to_string();
        let (l, tones) = lines(&text);
        if let Some(d) = f.fields.iter_mut().find(|x| x.group == "diff") {
            d.notes = l;
            d.table_tones = tones;
        }
    };
    f.shape = |f, body| {
        *body = json!({ "message": f.get("message").map(|x| x.value.trim().to_string()).unwrap_or_default() });
    };
    f.done = "Redeployed.".into();
    f.saved = Some(again);
    (f.adjust)(&mut f);
    f
}

/// Fetches both diffs, then opens the dialog.
fn open(app: &crate::App, v: &Value) {
    ASKED.with(|a| *a.borrow_mut() = v.clone());
    let Some(client) = app.client() else { return };
    let id = s(v, "id").into_owned();
    app.rt.spawn(async move {
        let path = format!("/api/item-versions/{}/diff", crate::search::encode(&id));
        let prev = client.call("GET", &path, &[("against", "previous")], None).await;
        let now = client.call("GET", &path, &[("against", "current")], None).await;
        crate::on_ui(move |app, _| match (prev, now) {
            (Ok(p), Ok(c)) => {
                let v = ASKED.with(|a| a.borrow().clone());
                app.open_form(version_form(&v, &json!({ "previous": p["diff"], "current": c["diff"] })));
            }
            (Err(e), _) | (_, Err(e)) => app.summary(crate::pages::explain(&e)),
        });
    });
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "vr-refresh" {
        return false;
    }
    again(app);
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((items, x)) = page_data(app) else { return };
    if (sid, id) == ("vr-list", "cell-button") {
        if let Some(v) = listed(items, &x).get(row.max(0) as usize) {
            open(app, v);
        }
    }
}

pub fn pick(app: &crate::App, sid: &str, _id: &str, i: i32) {
    if sid != "vr-filter" {
        return;
    }
    let kind = if i <= 0 { String::new() } else { KINDS.get(i as usize - 1).map(|(k, _)| k.to_string()).unwrap_or_default() };
    FILTER.with(|f| f.borrow_mut().0 = kind);
    again(app);
}

pub fn edit(app: &crate::App, sid: &str, _row: i32, text: &str) {
    if sid != "vr-filter" {
        return;
    }
    FILTER.with(|f| f.borrow_mut().1 = text.to_string());
    again(app);
}

pub fn demo_form(id: &str) -> Option<Form> {
    let d = demo_data();
    let v = &d["/item-versions"][0];
    let diff = &d["/item-versions/iv6/diff"]["diff"];
    (id == "compare").then(|| version_form(v, &json!({ "previous": diff, "current": diff })))
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static VERSIONS: Spec = Spec {
    slug: "versions",
    crumb: "Automation › Versions",
    title: "Versions",
    description: "Every deployment of this workspace's items, with its message: compare versions and redeploy an earlier one.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/item-versions",
        query: &[("workspace", "{workspace}")],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Item", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No versions in this workspace.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/item-versions"]]),
    }],
    web: "/#Versions",
    live: "api:/item-versions",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn diffs_and_redeploys_read_as_the_web() {
        let (l, tones) = lines("@@ -1 +1 @@\n- a\n+ b\n c\n");
        assert_eq!(l.len(), 4);
        assert_eq!(tones, vec![3, 2, 1, 0]);
        assert!(lines("").0.is_empty());
        let f = demo_form("compare").expect("form");
        assert_eq!(f.submit, "Redeploy Version 7");
        assert_eq!(f.body(), json!({ "message": "" }));
        assert!(f.fields.iter().any(|x| x.group == "diff" && x.notes.len() == 6));
    }
}
