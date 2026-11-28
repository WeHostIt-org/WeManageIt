//! Folders (Automation workspace), as the web's page: the workspace's
//! folders with their owners and items, New Folder, Edit, and Share (the
//! people and groups that may read, run or write its items), all native.
//! "n Items" shows the folder's items on Workspace Home. Deleting a
//! folder and taking a permission away open the browser.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use super::wscommon::{can_manage, role_header};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{row, sec, t};
use crate::TableCell;

/// Lucide's lock, share-2, pencil and trash-2.
const LOCK: &str = "M5 11h14a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-7a2 2 0 0 1 2-2z M7 11V7a5 5 0 0 1 10 0v4";
const SHARE: &str =
    "M18 2a3 3 0 1 0 0 6a3 3 0 1 0 0-6z M6 9a3 3 0 1 0 0 6a3 3 0 1 0 0-6z M18 16a3 3 0 1 0 0 6a3 3 0 1 0 0-6z M8.59 13.51l6.83 3.98 M15.41 6.51l-6.82 3.98";
const PENCIL: &str =
    "M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z M15 5l4 4";
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2 M10 11v6 M14 11v6";

thread_local! {
    /// The folder being shared, with the page's data.
    static SHARING: RefCell<(Value, Value)> = const { RefCell::new((Value::Null, Value::Null)) };
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let e = crate::search::encode(&super::catalog::workspace_id());
    let members = client.call("GET", &format!("/api/workspaces/{e}/members"), &[], None).await.unwrap_or(Value::Null);
    json!({ "workspace": super::wscommon::workspace(client).await, "members": members["members"] })
}

pub fn demo_extra() -> Value {
    json!({ "workspace": super::wscommon::demo_workspace(), "members": demo_data()["/workspaces/w1/members"]["members"] })
}

fn base(x: &Value) -> String {
    format!("/api/workspaces/{}", crate::search::encode(&s(&x["workspace"], "id")))
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (folders, x) = data(p);
    let w = &x["workspace"];
    let manage = can_manage(w);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(FOLDERS.title.into());
    let mut bands = vec![];
    if folders.is_empty() {
        let mut k = sec("fo-empty", 14, "No Folders Yet");
        k.note = if manage { "Create a folder, then file items in it from their details." } else { "Workspace admins create folders." }.into();
        bands.push(crate::kube::one(k));
    } else {
        let rows = folders
            .iter()
            .map(|f| {
                let mut name = t(s(f, "name").into_owned());
                name.bold = true;
                name.sub = s(f, "description").as_ref().into();
                if f["restricted"].as_bool() == Some(true) {
                    name.lead = LOCK.into();
                }
                let owners = arr(&f["owners"]).iter().map(|o| s(o, "username").into_owned()).collect::<Vec<_>>().join(", ");
                let n = f["items"].as_i64().unwrap_or(0);
                let mut items = t(format!("{n} Item{}", if n == 1 { "" } else { "s" }));
                items.link = true;
                let mut acts = t("");
                if f["canManage"].as_bool() == Some(true) {
                    let name = s(f, "name");
                    acts.icons = super::model(vec![
                        crate::KIcon { d: SHARE.into(), label: format!("Share {name}").into(), off: false },
                        crate::KIcon { d: PENCIL.into(), label: format!("Edit {name}").into(), off: false },
                        crate::KIcon { d: TRASH.into(), label: format!("Delete {name}").into(), off: n > 0 },
                    ]);
                }
                row(vec![name, t(if owners.is_empty() { "—".to_string() } else { owners }), items, acts])
            })
            .collect();
        bands.push(crate::kube::one(crate::kube::table(sec("fo-list", 0, ""), &["FOLDER", "OWNERS", "ITEMS", ""], &[0.45, 0.25, 0.15, 0.15], rows)));
    }
    let head = if manage {
        vec![crate::ActionItem { id: "fo-new".into(), label: "New Folder".into(), primary: true, needs_row: false, danger: false }]
    } else {
        vec![]
    };
    crate::panels::show(st, "folders", "Group items, and share responsibility for them with owners.", head, bands);
    // The web shows New Folder in place of the role for workspace admins.
    if !manage {
        role_header(st, w);
    }
}

/// New Folder and Edit Folder: name, description, owners from the members,
/// and whether it is restricted.
fn folder_form(f: Option<&Value>, x: &Value) -> Form {
    let members = arr(&x["members"]);
    let name = F::text("name", "Folder name")
        .value(&f.map(|f| s(f, "name").into_owned()).unwrap_or_default())
        .valid(|t| !t.trim().is_empty() && t.chars().count() <= 80, "Enter a name of up to 80 characters.");
    let about = F::text("description", "Description").value(&f.map(|f| s(f, "description").into_owned()).unwrap_or_default());
    let mut legend = F::new("", "Owners", FK::Note).hint("Owners manage this folder together with the workspace admins.");
    legend.item = 6;
    legend.frame = 1;
    let owners_now: Vec<String> = f.map(|f| arr(&f["owners"]).iter().map(|o| s(o, "id").into_owned()).collect()).unwrap_or_default();
    let mut fields = vec![name, about, legend];
    if members.is_empty() {
        let mut n = F::new("", "", FK::Note).hint("Invite members to make them owners.");
        n.item = 6;
        n.frame = 3;
        fields.push(n);
    } else {
        let mut o = F::new("_owners", "", FK::Checks(members.iter().map(|m| (s(m, "userId").into_owned(), s(m, "username").into_owned())).collect()));
        o.picked = members.iter().map(|m| owners_now.contains(&s(m, "userId").into_owned())).collect();
        o.frame = 3;
        fields.push(o);
    }
    let mut r = F::new("restricted", "Restricted: only workspace admins, owners and people it is shared with see its items", FK::Check);
    r.on = f.is_some_and(|f| f["restricted"].as_bool() == Some(true));
    fields.push(r);
    let (method, path) = match f {
        Some(f) => ("PUT", format!("{}/folders/{}", base(x), crate::search::encode(&s(f, "id")))),
        None => ("POST", format!("{}/folders", base(x))),
    };
    let mut form = Form::new("fo-form", if f.is_some() { "Edit Folder" } else { "New Folder" }, method, path, fields);
    form.submit = "Save Folder".into();
    form.base = json!({ "version": f.map(|f| f["version"].clone()).unwrap_or(json!(0)) });
    form.data = json!({ "members": members.iter().map(|m| s(m, "userId").into_owned()).collect::<Vec<_>>() });
    form.shape = |f, body| {
        let ids = arr(&f.data["members"]);
        let picked = f.get("_owners").map(|x| x.picked.clone()).unwrap_or_default();
        body["owners"] = json!(ids.iter().zip(picked).filter(|(_, p)| *p).map(|(i, _)| i.clone()).collect::<Vec<_>>());
        if let Some(o) = body.as_object_mut() {
            o.remove("_owners");
        }
    };
    form.done = "Folder saved.".into();
    form.saved = Some(again);
    form
}

/// Share: who may read, run or write the folder's items beyond their role.
fn share_form(folder: &Value, x: &Value, perms: &[Value], groups: &[Value]) -> Form {
    let note = if folder["restricted"].as_bool() == Some(true) {
        "The folder is restricted: other members who are not workspace admins or owners do not see its items."
    } else {
        "Every member also keeps what their workspace role allows."
    };
    let mut intro =
        F::new("", "", FK::Note).hint(&format!("Permissions raise what people may do with this folder's items: read, run, or write (edit). {note}"));
    intro.item = 6;
    let mut who = vec![(String::new(), "Choose…".to_string())];
    who.extend(groups.iter().map(|g| (format!("group:{}", s(g, "id")), format!("Group {}", s(g, "name")))));
    who.extend(arr(&x["members"]).iter().map(|m| (format!("user:{}", s(m, "userId")), s(m, "username").into_owned())));
    let principal = F::new("principal", "Share with", FK::Select(who)).half();
    let level = F::new("level", "May", FK::Select(vec![("read".into(), "Read".into()), ("run".into(), "Run".into()), ("write".into(), "Write".into())])).half();
    let mut tbl = F::new("", "", FK::Note);
    tbl.table_head = vec!["Who".into(), "May".into(), "By".into()];
    tbl.table = perms
        .iter()
        .map(|p| {
            vec![
                format!("{}{}", if s(p, "principal").starts_with("group:") { "Group " } else { "" }, s(p, "principalName")),
                s(p, "level").into_owned(),
                s(p, "createdBy").into_owned(),
            ]
        })
        .collect();
    tbl.table_button = "Stop Sharing".into();
    tbl.table_icon = TRASH.into();
    let mut f = Form::new("fo-share", &format!("Share {}", s(folder, "name")), "POST", format!("{}/permissions", base(x)), vec![intro, principal, level, tbl]);
    f.wide = true;
    f.submit = "Share".into();
    f.lead = SHARE;
    f.cancel = String::new();
    f.base = json!({ "targetKind": "folder", "targetId": folder["id"] });
    f.ready = |f| f.get("principal").is_some_and(|x| !x.choice().is_empty());
    // Shared: the list again, in the dialog.
    f.local = Some(|app, body| {
        let (_, x) = SHARING.with(|s| s.borrow().clone());
        super::vulnerabilities::call(app, "POST", format!("{}/permissions", base(&x)), Some(body), |app, _| {
            let (folder, x) = SHARING.with(|s| s.borrow().clone());
            share(app, &folder, &x);
        });
    });
    // Taking a permission away: the browser does it.
    f.act = Some(|app, _, b| {
        if b >= 100 {
            app.close_form();
            app.open_browser(FOLDERS.web);
        }
    });
    f
}

/// Reads the folder's permissions and the workspace's groups, then opens Share.
fn share(app: &crate::App, folder: &Value, x: &Value) {
    SHARING.with(|s| *s.borrow_mut() = (folder.clone(), x.clone()));
    let Some(client) = app.client() else { return };
    let (b, id) = (base(x), s(folder, "id").into_owned());
    app.rt.spawn(async move {
        let perms = client.call("GET", &format!("{b}/permissions"), &[("target", id.as_str())], None).await;
        let groups = client.call("GET", &format!("{b}/groups"), &[], None).await;
        crate::on_ui(move |app, _| match (perms, groups) {
            (Ok(p), Ok(g)) => {
                let (folder, x) = SHARING.with(|s| s.borrow().clone());
                app.open_form(share_form(&folder, &x, &arr(&p), &arr(&g)));
            }
            (Err(e), _) | (_, Err(e)) => app.summary(crate::pages::explain(&e)),
        });
    });
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "fo-new" {
        return false;
    }
    if let Some((_, x)) = page_data(app) {
        app.open_form(folder_form(None, &x));
    }
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some((folders, x)) = page_data(app) else { return };
    if sid != "fo-list" {
        return;
    }
    let Some(f) = folders.get(row.max(0) as usize) else { return };
    match id {
        "link" => {
            super::wshome::show_folder(&s(f, "id"));
            if let Some(i) = crate::nav::ITEMS.iter().position(|it| it.page == "Workspace home") {
                app.open_item(i);
            }
        }
        "cell-icon" => match item % 100 {
            0 => share(app, f, &x),
            1 => app.open_form(folder_form(Some(f), &x)),
            // Deleting a folder is permanent: the browser asks and does it.
            _ => app.open_browser(FOLDERS.web),
        },
        _ => {}
    }
}

pub fn demo_form(id: &str) -> Option<Form> {
    let d = demo_data();
    let x = demo_extra();
    let f = &d["/workspaces/w1/folders"][0];
    match id {
        "new" => Some(folder_form(None, &x)),
        "edit" => Some(folder_form(Some(f), &x)),
        "share" => Some(share_form(f, &x, &arr(&d["/workspaces/w1/permissions"]), &arr(&d["/workspaces/w1/groups"]))),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static FOLDERS: Spec = Spec {
    slug: "folders",
    crumb: "Automation › Folders",
    title: "Folders",
    description: "Group items, and share responsibility for them with owners.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/workspaces/{workspace}/folders",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Folder", 280.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No folders yet.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/workspaces/w1/folders"]]),
    }],
    web: "/#Folders",
    live: "",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn folders_save_owners_as_the_web() {
        let f = demo_form("edit").expect("edit");
        assert_eq!(f.method, "PUT");
        let b = f.body();
        assert_eq!(b["owners"], json!(["u2"]));
        assert_eq!(b["name"], "Imports");
        assert_eq!(b["version"], 2);
        assert!(b.get("_owners").is_none());
        let sh = demo_form("share").expect("share");
        assert_eq!(sh.base["targetId"], "f1");
    }
}
