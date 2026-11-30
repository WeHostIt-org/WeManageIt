//! Snapshots (Observe), as the web's page: dashboards frozen with the data
//! their panels showed, readable by any signed-in person with the link.
//! Opening a link is native up to the snapshot itself: its panels are the
//! web's dashboard charts, a rich viewer, so the snapshot opens in the
//! embedded web view. Deleting one (its link stops working for everyone)
//! opens the browser.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{data, demo_data};
use crate::kube::tabs::input;
use crate::kube::{act, row, sec, t, Cx};
use crate::TableCell;

thread_local! {
    /// What is typed in Open a snapshot link.
    static LINK: RefCell<String> = const { RefCell::new(String::new()) };
}

fn ago(iso: &str) -> String {
    crate::infra::ago(iso, super::now())
}

/// The snapshot's key from a pasted link (…/snapshot/<key>), or the words
/// themselves, as the web's.
pub(crate) fn key_of(link: &str) -> String {
    if let Some(at) = link.find("snapshot/") {
        let rest = &link[at + "snapshot/".len()..];
        let end = rest.find(|c: char| matches!(c, '?' | '/' | '#') || c.is_whitespace()).unwrap_or(rest.len());
        if end > 0 {
            return rest[..end].to_string();
        }
    }
    link.trim().to_string()
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (items, _) = data(p);
    let admin = super::is_admin(st);
    st.set_list_crumbs(crate::kube::strings(&["Observe".into(), "Snapshots".into()]));
    st.set_list_title(SNAPSHOTS.title.into());
    let mut bands = vec![];
    let link = LINK.with(|l| l.borrow().clone());
    let mut open = crate::panels::filters("sn-open", vec![input("Open a snapshot link", &link, "Paste the link or key", "")], &[1000.0]);
    let mut go = act("sn-go", "Open", false);
    go.off = key_of(&link).is_empty();
    open.actions = super::model(vec![go]);
    bands.push(crate::kube::one(open));
    let mut note = sec("sn-note", 11, "");
    note.note =
        "Snapshot keys are stored only as a digest, so a snapshot opens from the link it was shared with. Share a dashboard's snapshot from its Share menu."
            .into();
    bands.push(crate::kube::one(note));
    if p.items.first().is_some_and(Value::is_array) && items.is_empty() {
        let mut e = sec("sn-empty", 14, "No Snapshots");
        e.note = "A snapshot freezes a dashboard with its data for every signed-in person with the link, for up to 30 days.".into();
        bands.push(crate::kube::one(e));
    } else if !items.is_empty() {
        let rows = items
            .iter()
            .map(|v| {
                let mut del = t("");
                del.button = "Delete".into();
                row(vec![
                    t(s(v, "name").into_owned()).bold().sub(format!("by {}", s(v, "createdBy"))),
                    t(ago(&s(v, "createdAt"))),
                    t(ago(&s(v, "expiresAt"))),
                    del,
                ])
            })
            .collect();
        let mut k = crate::kube::table(sec("sn-list", 0, "Snapshots"), &["Name", "Created", "Expires", ""], &[0.46, 0.19, 0.19, 0.16], rows);
        k.meta = items.len().to_string().into();
        bands.push(crate::kube::one(k));
    }
    let meta = if admin { "Every snapshot that has not expired" } else { "Snapshots you made that have not expired" };
    crate::panels::show(st, "snapshots", meta, vec![], bands);
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, _row: i32, _item: i32) {
    match (sid, id) {
        (_, "sn-go") => {
            let key = LINK.with(|l| key_of(&l.borrow()));
            if !key.is_empty() {
                app.open_web(&format!("/#observe/snapshot/{}", crate::search::encode(&key)));
            }
        }
        // Deleting stops the link working for everyone: in the browser.
        ("sn-list", "cell-button") => app.open_browser(SNAPSHOTS.web),
        _ => {}
    }
}

pub fn edit(app: &crate::App, sid: &str, _row: i32, text: &str) {
    if sid == "sn-open" {
        LINK.with(|l| *l.borrow_mut() = text.to_string());
        app.render();
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static SNAPSHOTS: Spec = Spec {
    slug: "snapshots",
    crumb: "Observe › Snapshots",
    title: "Snapshots",
    description: "Dashboards frozen at a moment and shared by link.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/snapshots",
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
        empty: "No snapshots.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/observe/snapshots"]]),
    }],
    web: "/#observe/snapshots",
    live: "api:/observe/snapshots",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_link_opens_its_key_as_the_web() {
        assert_eq!(key_of("https://wmi.example/#observe/snapshot/abc123?csv=p1"), "abc123");
        assert_eq!(key_of("  abc123 "), "abc123");
        assert_eq!(key_of("/#observe/snapshot/k-9#x"), "k-9");
        assert_eq!(json!(key_of("")), json!(""));
    }
}
