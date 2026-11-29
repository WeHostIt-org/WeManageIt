//! What the Websites pages share, as the web's App.tsx: the sites you are
//! in (GET /api/websites/sites) and the one chosen in the sidebar's
//! **Website** picker, which Content, Assets, Code, Preview, Changes,
//! Releases and the Onboarding Report work on. The choice is kept until
//! another is made, and falls back to the first site when the chosen one
//! is gone.

use std::sync::Mutex;

use serde_json::Value;

use super::catalog::s;
use super::checkouts::{arr, demo_data};
use crate::AppState;

/// The sites as Core lists them, and the chosen site's id.
static SITES: Mutex<(Vec<Value>, String)> = Mutex::new((Vec::new(), String::new()));

fn keep(list: Vec<Value>) {
    if let Ok(mut w) = SITES.lock() {
        if w.1.is_empty() || !list.iter().any(|x| s(x, "id") == w.1) {
            w.1 = list.first().map(|x| s(x, "id").into_owned()).unwrap_or_default();
        }
        w.0 = list;
    }
}

/// Reads the sites again and returns the chosen one (Null when you are in
/// none), as the web's loadSites.
pub async fn load(client: &wemanageit::Client) -> wemanageit::Result<Value> {
    let v = client.call("GET", "/api/websites/sites", &[], None).await?;
    keep(arr(&v));
    Ok(site())
}

/// The demo's sites, the first chosen unless another was.
pub fn demo_load() -> Value {
    keep(arr(&demo_data()["/websites/sites"]));
    site()
}

/// Whether the sites have been read since signing in (and you are in one).
pub fn loaded() -> bool {
    SITES.lock().map(|w| !w.0.is_empty()).unwrap_or(false)
}

/// The sites read last.
pub fn sites() -> Vec<Value> {
    SITES.lock().map(|w| w.0.clone()).unwrap_or_default()
}

/// The chosen site's id, or "" before the sites have loaded.
pub fn site_id() -> String {
    SITES.lock().map(|w| w.1.clone()).unwrap_or_default()
}

/// The chosen site's record, or Null.
pub fn site() -> Value {
    SITES.lock().ok().and_then(|w| w.0.iter().find(|x| s(x, "id") == w.1).cloned()).unwrap_or(Value::Null)
}

/// Chooses the site with this id (after creating one, say).
pub fn choose_id(id: &str) {
    if let Ok(mut w) = SITES.lock() {
        w.1 = id.to_string();
    }
}

/// Chooses the site at this place in the picker; true when it changed.
pub fn choose(i: usize) -> bool {
    let Ok(mut w) = SITES.lock() else { return false };
    let Some(id) = w.0.get(i).map(|x| s(x, "id").into_owned()) else { return false };
    let changed = w.1 != id;
    w.1 = id;
    changed
}

/// Forgets the sites, when signing in elsewhere.
pub fn forget() {
    if let Ok(mut w) = SITES.lock() {
        w.0.clear();
        w.1.clear();
    }
}

/// The sidebar's Website picker: the sites' names and the chosen one, as
/// the web shows it in the Websites area once you are in a site.
pub fn picker(st: &AppState) {
    let (names, at) = SITES
        .lock()
        .map(|w| {
            let names: Vec<slint::SharedString> = w.0.iter().map(|x| s(x, "name").as_ref().into()).collect();
            let at = w.0.iter().position(|x| s(x, "id") == w.1).map_or(-1, |i| i as i32);
            (names, at)
        })
        .unwrap_or_default();
    st.set_nav_picker_label("Website".into());
    st.set_nav_workspaces(slint::ModelRc::new(slint::VecModel::from(names)));
    st.set_nav_workspace(at);
}

/// The note a site page shows when you are in no site, as the web's empty
/// Websites area.
pub const NO_SITE: &str = "You are not in any site yet. An administrator adds sites on the Sites page.";

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn keeps_the_choice_and_falls_back() {
        let site = demo_load();
        assert_eq!(s(&site, "id"), "s1");
        assert!(choose(1));
        assert_eq!(site_id(), "s2");
        demo_load();
        assert_eq!(site_id(), "s2");
        choose_id("gone");
        demo_load();
        assert_eq!(site_id(), "s1");
    }
}
