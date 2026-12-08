//! Sections, as the web's `web/src/lib/sections.ts` (docs/SECTIONS.md): the
//! workspaces and pages a person hides, the locks an administrator sets
//! (Always Shown or Always Hidden), and the collapsed sidebar. Core keeps
//! them (`/api/me/sections`, and `sections` in `/api/me`); hiding is a
//! preference, not a permission. The sidebar lists only visible pages
//! (nav.rs), the Sections page switches them, and a page an administrator
//! hid shows Hidden By Your Administrator in its place.

use std::collections::HashMap;
use std::rc::Rc;

use serde_json::{json, Value};
use slint::{ComponentHandle, ModelRc, VecModel};

use crate::nav::{Item, AREAS, AREA_IDS, ITEMS};
use crate::{on_ui, App, AppState, AppWindow, SecRow};

/// A lock an administrator set: Always Shown or Always Hidden, and where.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Lock {
    /// "shown" or "hidden".
    pub mode: String,
    /// user, group, instance, workspace (its workspace is Always Hidden) or
    /// page (a page in it is Always Shown).
    pub source: String,
    pub name: String,
    pub conflict: bool,
}

/// The view in effect: what the person hid, the collapsed sidebar and the
/// locks that apply to them.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct View {
    pub hidden: Vec<String>,
    pub collapsed: bool,
    pub locks: HashMap<String, Lock>,
}

/// Reads Core's SectionView.
pub fn parse(v: &Value) -> View {
    let text = |x: &Value, k: &str| x.get(k).and_then(Value::as_str).unwrap_or("").to_string();
    View {
        hidden: v.get("hidden").and_then(Value::as_array).map(|a| a.iter().filter_map(|x| x.as_str().map(str::to_string)).collect()).unwrap_or_default(),
        collapsed: v.get("sidebarCollapsed").and_then(Value::as_bool).unwrap_or(false),
        locks: v
            .get("locks")
            .and_then(Value::as_object)
            .map(|o| {
                o.iter()
                    .map(|(k, l)| {
                        (
                            k.clone(),
                            Lock {
                                mode: text(l, "mode"),
                                source: text(l, "source"),
                                name: text(l, "name"),
                                conflict: l.get("conflict").and_then(Value::as_bool).unwrap_or(false),
                            },
                        )
                    })
                    .collect()
            })
            .unwrap_or_default(),
    }
}

/// A page's part of its section name: "Alert rules" is alert-rules.
pub fn slug(page: &str) -> String {
    let mut out = String::new();
    for c in page.to_lowercase().chars() {
        if c.is_ascii_alphanumeric() {
            out.push(c);
        } else if !out.ends_with('-') {
            out.push('-');
        }
    }
    out.trim_matches('-').to_string()
}

/// The section a sidebar page is: workspace/page, such as
/// observe/alert-rules. Settings is in no section.
pub fn key(it: &Item) -> String {
    if it.page == "Settings" {
        return String::new();
    }
    format!("{}/{}", AREA_IDS[it.area()], slug(it.page))
}

/// Whether a section shows: a page hides with its workspace, and a lock
/// beats the person's own choice (Core's Effective.Visible).
pub fn visible(v: &View, key: &str) -> bool {
    if key.is_empty() {
        return true;
    }
    let (ws, page) = match key.split_once('/') {
        Some((w, _)) => (w, true),
        None => (key, false),
    };
    if page && !visible(v, ws) {
        return false;
    }
    if let Some(l) = v.locks.get(key) {
        return l.mode == "shown";
    }
    if page && v.locks.get(ws).is_some_and(|l| l.mode == "hidden") {
        return false;
    }
    !v.hidden.iter().any(|h| h == key)
}

/// The lock that decides a section, its own or its workspace's.
pub fn lock_of<'a>(v: &'a View, key: &str) -> Option<&'a Lock> {
    let ws = key.split('/').next().unwrap_or("");
    v.locks.get(key).or_else(|| v.locks.get(ws).filter(|l| l.mode == "hidden"))
}

/// Whether an administrator hid the page (or its workspace).
pub fn admin_hidden(v: &View, key: &str) -> bool {
    !key.is_empty() && lock_of(v, key).is_some_and(|l| l.mode == "hidden")
}

/// Words for a lock, as the Sections page shows it.
pub fn lock_reason(l: &Lock) -> String {
    let what = if l.mode == "shown" { "Always shown" } else { "Hidden by your administrator" };
    match l.source.as_str() {
        "user" => format!("{what} for you"),
        "group" => format!(
            "{what} for {}{}{}",
            if l.name.contains(',') { "your groups " } else { "your group " },
            l.name,
            if l.conflict { " (your groups disagree; shown wins)" } else { "" }
        ),
        "instance" => format!("{what} for everyone"),
        "workspace" => "Hidden by your administrator with its workspace".into(),
        "page" => "Always shown, since a page in it is always shown".into(),
        _ => what.into(),
    }
}

/// Whether anything the person can see in the list is hidden now.
pub fn anything_hidden(v: &View, offered: &[usize]) -> bool {
    offered.iter().any(|i| !visible(v, &key(&ITEMS[*i])) || !visible(v, AREA_IDS[ITEMS[*i].area()]))
}

/// The rows of the Sections page: each workspace with the pages offered to
/// the person, a workspace's pages only while it shows.
pub fn rows(v: &View, offered: &[usize]) -> Vec<SecRow> {
    let mut out = vec![];
    for (a, area) in AREAS.iter().enumerate() {
        let pages: Vec<&Item> = offered.iter().map(|i| &ITEMS[*i]).filter(|it| it.area() == a).collect();
        if pages.is_empty() {
            continue;
        }
        let ws = AREA_IDS[a];
        let shown = visible(v, ws);
        let reason = |k: &str| lock_of(v, k).map(lock_reason).unwrap_or_default();
        out.push(SecRow { key: ws.into(), label: area.name.into(), page: false, shown, lock: reason(ws).into() });
        if shown {
            for it in pages {
                let k = key(it);
                out.push(SecRow { key: k.as_str().into(), label: it.label.into(), page: true, shown: visible(v, &k), lock: reason(&k).into() });
            }
        }
    }
    out
}

/// The hidden list after switching one section, as the web's toggle.
pub fn switched(hidden: &[String], key: &str, show: bool) -> Vec<String> {
    let mut out: Vec<String> = hidden.iter().filter(|k| *k != key).cloned().collect();
    if !show {
        out.push(key.to_string());
    }
    out
}

/// The hidden list without a page and its workspace, as Show It does.
pub fn shown_again(hidden: &[String], key: &str) -> Vec<String> {
    let ws = key.split('/').next().unwrap_or("");
    hidden.iter().filter(|k| *k != key && *k != ws).cloned().collect()
}

// ---- The page and the sidebar --------------------------------------------

thread_local! {
    /// The list before the last change, for Undo.
    static UNDO: std::cell::RefCell<Option<Vec<String>>> = const { std::cell::RefCell::new(None) };
}

/// Draws the Sections page and the sidebar's Show Hidden Sections.
pub fn show(app: &App, s: &AppState, status: &str) {
    let nav = app.nav.borrow();
    draw(s, &nav.sections, &nav.offered(), status);
}

pub fn draw(s: &AppState, v: &View, offered: &[usize], status: &str) {
    s.set_sec_rows(ModelRc::new(VecModel::from(rows(v, offered))));
    s.set_sec_any_hidden(anything_hidden(v, offered));
    s.set_sec_own_hidden(!v.hidden.is_empty());
    s.set_sec_status(status.into());
    s.set_sec_can_undo(UNDO.with(|u| u.borrow().is_some()));
    s.set_sidebar_collapsed(v.collapsed);
}

/// `--demo sections` (and `--hidden-sections` on any sample page): a person
/// who hid Websites and Observe's Traces, with Status Always Shown for their
/// group and Backup & Recovery hidden for everyone.
pub fn demo_view() -> View {
    parse(&json!({
        "hidden": ["websites", "observe/traces", "infrastructure/hardware"],
        "sidebarCollapsed": false,
        "locks": {
            "status": {"mode": "shown", "source": "group", "name": "Ops"},
            "backup-recovery": {"mode": "hidden", "source": "instance"}
        }
    }))
}

/// Applies a view from Core (sign-in or a save): the sidebar and the page.
pub fn apply(app: &Rc<App>, v: View, status: &str) {
    let Some(ui) = app.ui.upgrade() else { return };
    app.nav_sections(v);
    show(app, &ui.global::<AppState>(), status);
}

/// Saves the person's hidden sections, keeping the sidebar as it is.
fn save(app: &Rc<App>, hidden: Vec<String>, note: &str, undo: Option<Vec<String>>) {
    let collapsed = app.nav.borrow().sections.collapsed;
    let note = note.to_string();
    UNDO.with(|u| *u.borrow_mut() = undo);
    let Some(client) = app.client() else {
        // The sample pages: the change lasts for this window.
        let mut v = app.nav.borrow().sections.clone();
        v.hidden = hidden;
        apply(app, v, &note);
        return;
    };
    app.rt.spawn(async move {
        let r = client.call("PUT", "/api/me/sections", &[], Some(json!({ "hidden": hidden, "sidebarCollapsed": collapsed }))).await;
        on_ui(move |app, ui| match r {
            Ok(v) => apply(app, parse(&v), &note),
            Err(e) => {
                UNDO.with(|u| *u.borrow_mut() = None);
                show(app, &ui.global::<AppState>(), &format!("Not saved: {e}"));
            }
        });
    });
}

/// Collapses or expands the sidebar now and saves it to the account; a
/// failed save keeps it for this window.
fn collapse(app: &Rc<App>, collapsed: bool) {
    let mut v = app.nav.borrow().sections.clone();
    v.collapsed = collapsed;
    app.nav.borrow_mut().sections.collapsed = collapsed;
    if let Some(ui) = app.ui.upgrade() {
        ui.global::<AppState>().set_sidebar_collapsed(collapsed);
    }
    let Some(client) = app.client() else { return };
    app.rt.background(async move {
        let _ = client.call("PUT", "/api/me/sections", &[], Some(json!({ "hidden": v.hidden, "sidebarCollapsed": collapsed }))).await;
    });
}

/// The label of a section's row, for the status line.
fn label_of(key: &str) -> String {
    if let Some(a) = AREA_IDS.iter().position(|x| *x == key) {
        return AREAS[a].name.into();
    }
    ITEMS.iter().find(|it| self::key(it) == key).map(|it| it.label.to_string()).unwrap_or_else(|| key.to_string())
}

pub fn wire(app: &Rc<App>, ui: &AppWindow) {
    let s = ui.global::<AppState>();
    let a = app.clone();
    s.on_sec_switch(move |key, show| {
        let before = a.nav.borrow().sections.hidden.clone();
        let name = label_of(&key);
        let note = if show { format!("Showing {name}.") } else { format!("Hidden: {name}.") };
        save(&a, switched(&before, &key, show), &note, Some(before));
    });
    let a = app.clone();
    s.on_sec_undo(move || {
        if let Some(before) = UNDO.with(|u| u.borrow_mut().take()) {
            save(&a, before, "Undone.", None);
        }
    });
    let a = app.clone();
    s.on_sec_show_all(move || {
        let before = a.nav.borrow().sections.hidden.clone();
        save(&a, vec![], "Every section you hid is shown again.", Some(before));
    });
    let a = app.clone();
    s.on_toggle_sidebar(move || {
        let collapsed = !a.nav.borrow().sections.collapsed;
        collapse(&a, collapsed);
    });
    let a = app.clone();
    s.on_sec_show_it(move || {
        let Some(ui) = a.ui.upgrade() else { return };
        let Some(i) = crate::nav::current(&ui.global::<AppState>()) else { return };
        let before = a.nav.borrow().sections.hidden.clone();
        save(&a, shown_again(&before, &key(&ITEMS[i])), &format!("Showing {}.", ITEMS[i].label), Some(before));
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    fn lock(mode: &str, source: &str) -> Lock {
        Lock { mode: mode.into(), source: source.into(), ..Default::default() }
    }

    // internal/sections TestVisible and web/src/lib/sections.test.ts: the
    // instance locks status Always Shown, backup-recovery Always Hidden and
    // automation/runbooks Always Shown (which keeps its workspace shown).
    fn view() -> View {
        let mut locks = HashMap::new();
        locks.insert("status".to_string(), lock("shown", "instance"));
        locks.insert("backup-recovery".to_string(), lock("hidden", "instance"));
        locks.insert("automation/runbooks".to_string(), lock("shown", "instance"));
        locks.insert("automation".to_string(), lock("shown", "page"));
        View { hidden: ["websites", "observe/traces", "status", "automation"].iter().map(|s| s.to_string()).collect(), collapsed: false, locks }
    }

    #[test]
    fn locks_beat_the_persons_choice_and_pages_hide_with_their_workspace() {
        let v = view();
        let cases = [
            ("", true),
            ("overview", true),
            ("websites", false),
            ("websites/sites", false),
            ("observe", true),
            ("observe/traces", false),
            ("observe/explore", true),
            ("status", true),
            ("backup-recovery", false),
            ("backup-recovery/backups", false),
            ("automation/runbooks", true),
            ("automation/flows", true),
        ];
        for (k, want) in cases {
            assert_eq!(visible(&v, k), want, "visible({k:?})");
        }
        assert!(admin_hidden(&v, "backup-recovery/backups"));
        assert!(!admin_hidden(&v, "websites"));
    }

    #[test]
    fn reads_cores_view_and_names_locks() {
        let v = parse(&json!({
            "hidden": ["observe/traces"],
            "sidebarCollapsed": true,
            "locks": {"status": {"mode": "shown", "source": "group", "name": "Ops, Dev", "conflict": true}}
        }));
        assert!(v.collapsed);
        assert_eq!(v.hidden, vec!["observe/traces".to_string()]);
        assert_eq!(lock_reason(&v.locks["status"]), "Always shown for your groups Ops, Dev (your groups disagree; shown wins)");
        assert_eq!(lock_reason(&lock("hidden", "instance")), "Hidden by your administrator for everyone");
        assert_eq!(lock_reason(&lock("hidden", "workspace")), "Hidden by your administrator with its workspace");
    }

    #[test]
    fn section_names_match_the_web() {
        assert_eq!(slug("Alert rules"), "alert-rules");
        assert_eq!(slug("Identity & Access"), "identity-access");
        let it = ITEMS.iter().find(|it| it.page == "Alert rules").expect("Alert rules");
        assert_eq!(key(it), "observe/alert-rules");
        let it = ITEMS.iter().find(|it| it.page == "Environments").expect("Environments");
        assert_eq!(key(it), "infrastructure/environments");
        // The sections Core files notifications under (docs/SECTIONS.md) are
        // pages the sidebar lists.
        for k in ["infrastructure/containers", "infrastructure/compose-stacks", "backup-recovery/backups", "automation/executions", "status/monitors"] {
            assert!(ITEMS.iter().any(|it| key(it) == k), "{k}");
        }
    }

    #[test]
    fn switching_and_showing_again() {
        let h = vec!["observe".to_string(), "observe/traces".to_string()];
        assert_eq!(switched(&h, "status", false), vec!["observe", "observe/traces", "status"]);
        assert_eq!(switched(&h, "observe", true), vec!["observe/traces"]);
        assert_eq!(shown_again(&h, "observe/traces"), Vec::<String>::new());
    }
}
