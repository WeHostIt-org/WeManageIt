//! Trash (Automation workspace), as the web's page: deleted items until
//! the workspace's retention removes them, with Restore for
//! administrators. Deleting for good is permanent, so its trash button
//! opens the browser.

use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, data, demo_data, page_data};
use super::wscommon::{can_edit, kind, role_header, when};
use crate::kube::{row, sec, t};
use crate::TableCell;

/// Lucide's rotate-ccw and trash-2.
const RESTORE: &str = "M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8 M3 3v5h5";
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2 M10 11v6 M14 11v6";

pub async fn extra(client: &wemanageit::Client) -> Value {
    json!({ "workspace": super::wscommon::workspace(client).await })
}

pub fn demo_extra() -> Value {
    json!({ "workspace": super::wscommon::demo_workspace() })
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (entries, x) = data(p);
    let w = &x["workspace"];
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(TRASH_PAGE.title.into());
    let days = w["trashDays"].as_i64().unwrap_or(30);
    let mut bands = vec![];
    if entries.is_empty() {
        let mut k = sec("tr-empty", 14, "The Trash Is Empty");
        k.note = "Deleted Actions, Procedures and Schedules appear here.".into();
        bands.push(crate::kube::one(k));
    } else {
        let edit = can_edit(w);
        let rows = entries
            .iter()
            .map(|e| {
                let mut name = t(s(e, "name").into_owned());
                name.bold = true;
                let mut deleted = t(when(&s(e, "deletedAt")));
                deleted.sub = format!("by {}", s(e, "deletedBy")).into();
                let folder = if s(e, "folder").is_empty() { "—".to_string() } else { s(e, "folder").into_owned() };
                let mut cells = vec![t(kind(&s(e, "kind"))), name, t(folder), deleted, t(when(&s(e, "purgeAt")))];
                if edit {
                    let mut restore = t("");
                    restore.button = "Restore".into();
                    restore.lead = RESTORE.into();
                    restore.icons = super::model(vec![crate::KIcon { d: TRASH.into(), label: format!("Delete {} for good", s(e, "name")).into(), off: false }]);
                    cells.push(restore);
                }
                row(cells)
            })
            .collect();
        let (heads, widths): (Vec<&str>, Vec<f32>) = if edit {
            (vec!["Type", "Name", "Folder", "Deleted", "Removed For Good", ""], vec![0.1, 0.17, 0.13, 0.2, 0.2, 0.2])
        } else {
            (vec!["Type", "Name", "Folder", "Deleted", "Removed For Good"], vec![0.12, 0.22, 0.16, 0.25, 0.25])
        };
        bands.push(crate::kube::one(crate::kube::table(sec("tr-list", 0, ""), &heads, &widths, rows)));
    }
    crate::panels::show(st, "trash", &format!("Deleted items are kept for {days} days, then removed for good."), vec![], bands);
    role_header(st, w);
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((entries, x)) = page_data(app) else { return };
    if sid != "tr-list" {
        return;
    }
    let Some(e) = entries.get(row.max(0) as usize) else { return };
    match id {
        "cell-button" => {
            let path = format!("/api/workspaces/{}/trash/{}/restore", crate::search::encode(&s(&x["workspace"], "id")), crate::search::encode(&s(e, "id")));
            let note = if s(e, "kind") == "schedule" { "; it is disabled until you enable it." } else { "." };
            NOTE.with(|n| *n.borrow_mut() = format!("Restored {}{note}", s(e, "name")));
            super::vulnerabilities::call(app, "POST", path, None, |app, _| {
                app.summary(NOTE.with(|n| n.borrow().clone()));
                super::catalog::forget_workspaces();
                again(app);
            });
        }
        // Deleting for good is permanent: the browser asks and does it.
        "cell-icon" => app.open_browser(TRASH_PAGE.web),
        _ => {}
    }
}

thread_local! {
    static NOTE: std::cell::RefCell<String> = const { std::cell::RefCell::new(String::new()) };
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static TRASH_PAGE: Spec = Spec {
    slug: "trash",
    crumb: "Automation › Trash",
    title: "Trash",
    description: "Deleted items in the chosen workspace, until they are removed for good.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/workspaces/{workspace}/trash",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Item", 280.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "The trash is empty.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/workspaces/w1/trash"]]),
    }],
    web: "/#Trash",
    live: "",
    hint: "",
};
