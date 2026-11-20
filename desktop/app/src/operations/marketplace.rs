//! Marketplace (Integrations, administrators): plugins on offer and
//! installed, the catalogs they come from (with Refresh) and Core's own
//! add-ons. Installing and updating go through a review of what a plugin
//! may do (forms/integrations.rs); Uninstall… asks once more.

use serde_json::{json, Value};

use super::catalog::{facts, joined, list, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn yes(v: &Value, key: &str) -> bool {
    v[key].as_bool() == Some(true)
}

/// Offers keyed by their plugin's id, and whether that plugin is installed.
fn offers(v: Value) -> Vec<Value> {
    let installed: Vec<(String, String)> = list(&v, "installed").iter().map(|i| (s(i, "id").into_owned(), s(i, "version").into_owned())).collect();
    list(&v, "offers")
        .iter()
        .cloned()
        .map(|mut o| {
            let id = s(&o["manifest"], "id").into_owned();
            if let Some((_, ver)) = installed.iter().find(|(i, _)| *i == id) {
                o["installedVersion"] = ver.clone().into();
            }
            o["id"] = id.into();
            o
        })
        .collect()
}

fn offer_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let m = &v["manifest"];
    let state = match s(v, "installedVersion").as_ref() {
        "" => cell("", "", 0),
        x if x == s(m, "version") => tag_cell("Installed", ""),
        x => {
            let mut c = tag_cell("Update", format!("from {x}"));
            c.tone = 2;
            c
        }
    };
    vec![
        cell(s(m, "name").into_owned(), s(m, "publisher").into_owned(), 0),
        cell(or_dash(&s(m, "summary")).to_string(), title_case(&s(m, "category")), 0),
        cell(title_case(&s(v, "tier")), s(v, "sourceName").into_owned(), 0),
        cell(s(m, "version").into_owned(), "", 0),
        state,
    ]
}

fn offer_side(v: &Value, _now: i64) -> Side {
    let m = &v["manifest"];
    let mut side = facts(
        &s(m, "name"),
        &[
            ("Publisher", s(m, "publisher").into_owned()),
            ("Version", s(m, "version").into_owned()),
            ("Trust", title_case(&s(v, "tier"))),
            ("Catalog", s(v, "sourceName").into_owned()),
            ("Category", title_case(&s(m, "category"))),
            ("What It Does", s(m, "description").into_owned()),
            ("Operations", joined(v, "operations")),
            ("Digest", s(v, "digest").into_owned()),
        ],
        "Review and Install shows what the plugin may do; installing grants it.".into(),
    );
    side.buttons = vec!["mk-install"];
    side
}

/// The web's plugin card: name, trust and publisher, summary, state.
pub fn card(v: &Value, now: i64) -> Vec<(&'static str, TableCell)> {
    let m = &v["manifest"];
    let name = if m.is_object() { s(m, "name") } else { s(v, "name") };
    let line =
        if m.is_object() { format!("{} · {} · v{}", title_case(&s(v, "tier")), s(m, "publisher"), s(m, "version")) } else { s(v, "summary").into_owned() };
    let summary = if m.is_object() { s(m, "summary").into_owned() } else { s(v, "description").into_owned() };
    let mut out = vec![("", cell(name.into_owned(), line, 0)), ("", cell(summary, "", 0))];
    if m.is_object() {
        let c = offer_cells(v, now);
        if let Some(state) = c.get(4) {
            out.push(("", state.clone()));
        }
    }
    out
}

fn installed_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let m = &v["manifest"];
    let mut test = tag_cell(
        if s(v, "testedAt").is_empty() {
            "Not Tested"
        } else if yes(v, "testOk") {
            "OK"
        } else {
            "Failing"
        },
        time(v, "testedAt", now, ""),
    );
    test.tone = if s(v, "testedAt").is_empty() {
        0
    } else if yes(v, "testOk") {
        1
    } else {
        3
    };
    vec![
        cell(or_dash(&s(m, "name")).to_string(), s(v, "id").into_owned(), 0),
        cell(s(v, "version").into_owned(), "", 0),
        cell(title_case(&s(v, "tier")), s(v, "sourceName").into_owned(), 0),
        cell(time(v, "installedAt", now, ""), "", 0),
        test,
    ]
}

fn installed_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(&v["manifest"], "name"),
        &[
            ("Id", s(v, "id").into_owned()),
            ("Version", s(v, "version").into_owned()),
            ("Trust", title_case(&s(v, "tier"))),
            ("Installed", time(v, "installedAt", now, "")),
            ("Updated", time(v, "updatedAt", now, "")),
            ("Set Up", if yes(v, "configured") { "Yes".into() } else { "No".into() }),
        ],
        "Updates are under Discover. Uninstall removes its page and deletes its saved connection, including secrets; nothing it changed elsewhere is undone. Connection values are never shown.".into(),
    );
    side.buttons = vec!["mk-uninstall"];
    side
}

fn catalog_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let mut st = tag_cell(if s(v, "error").is_empty() { "OK" } else { "Error" }, s(v, "error").into_owned());
    st.tone = if s(v, "error").is_empty() { 1 } else { 3 };
    vec![
        cell(s(v, "name").into_owned(), if yes(v, "official") { "Official" } else { "" }, 0),
        cell(s(v, "url").into_owned(), "", 0),
        cell(title_case(&s(v, "tier")), "", 0),
        cell(n(v, "plugins").to_string(), "", 0),
        cell(time(v, "fetchedAt", now, "Never"), "", 0),
        st,
    ]
}

fn catalog_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Address", s(v, "url").into_owned()),
            ("Trust", title_case(&s(v, "tier"))),
            ("Plugins", n(v, "plugins").to_string()),
            ("Signing Key", s(v, "publicKey").into_owned()),
            ("Fetched", time(v, "fetchedAt", now, "Never")),
            ("Last Error", s(v, "error").into_owned()),
        ],
        "Refresh fetches and verifies its index again; on failure the last verified one is kept.".into(),
    );
    side.buttons = vec!["mk-token", "mk-refresh"];
    side
}

fn addon_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let st = s(v, "status");
    let mut c = tag_cell(&st.replace('-', " "), s(&v["integration"], "summary").into_owned());
    c.tone = match st.as_ref() {
        "running" | "installed" => 1,
        "unhealthy" | "failed" => 3,
        "installing" | "pending" => 2,
        _ => 0,
    };
    vec![
        cell(s(v, "name").into_owned(), title_case(&s(v, "category")), 0),
        cell(s(v, "summary").into_owned(), "", 0),
        cell(list(v, "installations").len().to_string(), "", 0),
        c,
    ]
}

fn addon_side(v: &Value, _now: i64) -> Side {
    let f = &v["footprint"];
    let on: Vec<String> = list(v, "installations").iter().map(|i| format!("{} on {} ({})", s(i, "name"), s(i, "environment"), s(i, "status"))).collect();
    let mut side = facts(
        &s(v, "name"),
        &[
            ("What It Does", s(v, "summary").into_owned()),
            ("Version", s(v, "version").into_owned()),
            ("Needs", format!("{} CPU · {} memory · {} disk", s(f, "cpu"), s(f, "memory"), s(f, "disk"))),
            ("Installed", on.join(", ")),
            ("Integration", s(&v["integration"], "summary").into_owned()),
        ],
        "Install deploys it as a Stack on a Docker server. Removing an installation stays in the browser.".into(),
    );
    side.buttons = vec!["mk-addon-install"];
    side
}

/// Opens a form (forms/integrations.rs).
const fn form(id: &'static str, label: &'static str, primary: bool) -> Act {
    Act { id, label, primary, method: "FORM", path: |_| Some(String::new()), body: |_| None, confirm: None, done: "" }
}

const ADDON_ACTS: &[Act] = &[form("mk-addon-install", "Install", true)];

const ACTS: &[Act] = &[
    form("mk-install", "Review and Install", true),
    form("mk-token", "Access Token", false),
    Act {
        id: "mk-uninstall",
        label: "Uninstall…",
        primary: false,
        method: "DELETE",
        path: |v| with_id("/api/plugins/{}", v, "id"),
        body: |_| None,
        confirm: Some("Uninstall this plugin? Its page goes and its saved connection, including secrets, is deleted; nothing it changed elsewhere is undone."),
        done: "Plugin uninstalled.",
    },
    Act {
        id: "mk-refresh",
        label: "Refresh",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/marketplace/catalogs/{}/refresh", v, "id"),
        body: |_| None,
        confirm: None,
        done: "Catalog refreshed.",
    },
];

fn demo() -> Value {
    json!({
        "offers": [
            {"manifest": {"id": "home-assistant", "name": "Home Assistant", "version": "1.3.0", "publisher": "WeManageIt", "summary": "Devices and automations from Home Assistant.", "category": "home"}, "tier": "official", "sourceName": "WeManageIt", "operations": ["read"], "digest": "sha256:9f1c…"},
            {"manifest": {"id": "unifi", "name": "UniFi Network", "version": "0.9.2", "publisher": "community-labs", "summary": "Clients, devices and alerts from a UniFi controller.", "category": "network"}, "tier": "community", "sourceName": "Community"}
        ],
        "installed": [{"id": "home-assistant", "version": "1.2.0", "tier": "official", "sourceName": "WeManageIt", "installedAt": "2026-10-01T10:00:00Z", "configured": true, "testOk": true, "testedAt": "2026-11-18T06:00:00Z", "manifest": {"name": "Home Assistant"}}],
        "catalogs": [{"id": "official", "name": "WeManageIt", "url": "https://plugins.wemanageit.dev/index.json", "tier": "official", "official": true, "plugins": 24, "fetchedAt": "2026-11-18T06:00:00Z", "error": ""}]
    })
}

pub static MARKETPLACE: Spec = Spec {
    slug: "marketplace",
    crumb: "Integrations › Marketplace",
    title: "Marketplace",
    description: "Plugins that add integrations to WeManageIt, and Core add-ons that extend it.",
    tab_names: &["Discover", "Installed", "Catalogs", "Core Add-Ons"],
    tabs: &[
        Tab {
            path: "/api/marketplace",
            query: &[],
            items: Items::With(offers),
            admin: true,
            columns: &[("Plugin", 200.0), ("What It Does", 330.0), ("Trust", 120.0), ("Version", 80.0), ("", 120.0)],
            cells: offer_cells,
            side: offer_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: ACTS,
            empty: "No plugins on offer. Add a catalog in the browser.",
            body: None,
            chart: None,
            demo: || Value::Array(offers(demo())),
        },
        Tab {
            path: "/api/marketplace",
            query: &[],
            items: Items::At("/installed"),
            admin: true,
            columns: &[("Plugin", 220.0), ("Version", 90.0), ("Trust", 140.0), ("Installed", 140.0), ("Test", 140.0)],
            cells: installed_cells,
            side: installed_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: ACTS,
            empty: "No plugins installed.",
            body: None,
            chart: None,
            demo: || demo()["installed"].clone(),
        },
        Tab {
            path: "/api/marketplace",
            query: &[],
            items: Items::At("/catalogs"),
            admin: true,
            columns: &[("Catalog", 160.0), ("Address", 260.0), ("Trust", 100.0), ("Plugins", 70.0), ("Fetched", 130.0), ("State", 100.0)],
            cells: catalog_cells,
            side: catalog_side,
            detail: None,
            stats: None,
            toolbar: &["mk-refresh"],
            acts: ACTS,
            empty: "No catalogs.",
            body: None,
            chart: None,
            demo: || demo()["catalogs"].clone(),
        },
        Tab {
            path: "/api/addons",
            query: &[],
            items: Items::At("/addons"),
            admin: true,
            columns: &[("Add-On", 180.0), ("What It Does", 360.0), ("Installed", 90.0), ("State", 140.0)],
            cells: addon_cells,
            side: addon_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: ADDON_ACTS,
            empty: "No add-ons.",
            body: None,
            chart: None,
            demo: || json!([{"id": "openbao", "name": "OpenBao", "category": "secrets", "summary": "A secrets store for Shared Configuration.", "version": "2.1", "status": "running", "footprint": {"cpu": "0.1", "memory": "128 MB", "disk": "1 GB"}, "installations": [{"name": "openbao", "environment": "nas-01", "status": "running"}]}, {"id": "valkey", "name": "Valkey", "category": "core", "summary": "Shares live updates between several Cores.", "status": "not-installed", "installations": []}]),
        },
    ],
    web: "/#Marketplace",
    live: "api:/marketplace",
    hint: "Administrators only · installing and updating go through a review of what a plugin may do · Uninstall… asks once more",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn marks_updates() {
        let o = offers(demo());
        assert_eq!((s(&o[0], "id"), s(&o[0], "installedVersion")), ("home-assistant".into(), "1.2.0".into()));
        assert_eq!(offer_cells(&o[0], 0)[4].text, "Update");
        assert_eq!(offer_cells(&o[1], 0)[4].text, "");
    }
}
