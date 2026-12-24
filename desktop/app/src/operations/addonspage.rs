//! Add-Ons (Notifications) as the web's: the installed plugins that add to
//! Notifications, with what each adds and how much is in use, and the Core
//! add-ons that run a notification service. Open In Marketplace opens the
//! plugin's or add-on's page on the app's own Marketplace.

use serde_json::{json, Value};

use super::catalog::{list, n, s, Items, Side, Spec, Tab};
use crate::TableCell;

/// The web's coreStates: (cell tone, words).
fn core_state(state: &str) -> (i32, String) {
    match state {
        "not-installed" => (4, "Not Installed".into()),
        "pending" => (2, "Awaiting Approval".into()),
        "installing" => (2, "Installing".into()),
        "installed" => (1, "Installed".into()),
        "running" => (1, "Running".into()),
        "unhealthy" => (3, "Unhealthy".into()),
        x => (4, x.to_string()),
    }
}

fn count(n: i64, one: &str, many: &str) -> String {
    format!("{n} {}", if n == 1 { one } else { many })
}

/// What a plugin adds, as the web's tags.
fn adds(p: &Value) -> Vec<String> {
    let mut out = vec![];
    for (k, one, many) in [
        ("sources", "Source Kind", "Source Kinds"),
        ("providers", "Channel Kind", "Channel Kinds"),
        ("eventTypes", "Event Type", "Event Types"),
        ("templates", "Template", "Templates"),
    ] {
        if n(p, k) > 0 {
            out.push(count(n(p, k), one, many));
        }
    }
    out
}

fn in_use(p: &Value) -> String {
    let mut out = vec![];
    if n(p, "sourcesInUse") > 0 {
        out.push(count(n(p, "sourcesInUse"), "source", "sources"));
    }
    if n(p, "channelsInUse") > 0 {
        out.push(count(n(p, "channelsInUse"), "Channel", "Channels"));
    }
    if out.is_empty() {
        "None".into()
    } else {
        out.join(", ")
    }
}

/// The Marketplace's versions, for administrators: newer ones show as an
/// update.
pub async fn extra(client: &wemanageit::Client, admin: bool) -> Value {
    if !admin {
        return json!({});
    }
    // The Marketplace belongs to plugins, which standalone apps leave out.
    let market =
        if crate::nav::serves_module("plugins") { client.call("GET", "/api/marketplace", &[], None).await.unwrap_or(Value::Null) } else { Value::Null };
    json!({ "versions": versions(&market), "admin": true })
}

fn versions(market: &Value) -> Value {
    let mut out = serde_json::Map::new();
    for o in list(market, "offers") {
        out.insert(s(&o["manifest"], "id").into_owned(), json!(s(&o["manifest"], "version")));
    }
    Value::Object(out)
}

fn whole(v: Value) -> Vec<Value> {
    vec![v]
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{one, row, sec, t, table, Cx};
    let extra = p.chart.clone().unwrap_or(Value::Null);
    let admin = extra["admin"].as_bool() == Some(true);
    let data = p.items.first().cloned().unwrap_or(Value::Null);
    let plugins = list(&data, "plugins");
    let core = list(&data, "core");
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(ADD_ONS.title.into());
    let mut first = if plugins.is_empty() {
        let mut k = sec("ao-plugins", 2, "Notification Plugins");
        let mut r = row(vec![t("No notification plugins are installed.")]);
        r.kind = 36;
        k.rows = super::model(vec![r]);
        k
    } else {
        let rows = plugins
            .iter()
            .map(|x| {
                let mut name = t(s(x, "name").into_owned()).bold();
                if !s(x, "publisher").is_empty() {
                    name = name.sub(s(x, "publisher").into_owned());
                }
                let mut tags = t("").tone(18);
                tags.lines = super::model(adds(x).into_iter().map(|a| crate::KLine { text: a.into(), ..Default::default() }).collect());
                let newer = s(&extra["versions"], &s(x, "id")).into_owned();
                let version = if !newer.is_empty() && super::market::compare_versions(&newer, &s(x, "version")) > 0 {
                    t(s(x, "version").into_owned()).sub(format!("Update {newer}"))
                } else {
                    t(s(x, "version").into_owned())
                };
                let open = if admin { t("Open In Marketplace").link() } else { t("") };
                row(vec![name, tags, t(in_use(x)), version, open])
            })
            .collect();
        table(sec("ao-plugins", 0, "Notification Plugins"), &["Plugin", "Adds", "In Use", "Version", ""], &[0.2, 0.32, 0.18, 0.12, 0.18], rows)
    };
    first.meta = format!("{} installed", plugins.len()).into();
    let rows = core
        .iter()
        .map(|a| {
            let (tone, words) = core_state(&s(a, "state"));
            let open = if !admin {
                t("")
            } else if s(a, "state") == "not-installed" {
                t("Install In Marketplace").link()
            } else {
                t("Open").link()
            };
            row(vec![t(s(a, "name").into_owned()).bold(), t(s(a, "description").into_owned()).tone(23), t(words).tone(tone), open])
        })
        .collect();
    let mut second = table(sec("ao-core", 0, "Core Add-Ons"), &["Add-On", "What It Does", "State", ""], &[0.2, 0.44, 0.16, 0.2], rows);
    second.footer = "Find more under Marketplace › Notifications. Plugins written for plugin API 8 appear here once installed.".into();
    let actions = if admin {
        vec![crate::ActionItem { id: "ao-market".into(), label: "Open Marketplace".into(), primary: false, needs_row: false, danger: false }]
    } else {
        vec![]
    };
    crate::panels::show(st, "notify-add-ons", ADD_ONS.description, actions, vec![one(first), one(second)]);
}

fn data(app: &crate::App) -> Value {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { p.items.first().cloned() } else { None }).flatten().unwrap_or(Value::Null)
}

fn marketplace(app: &crate::App, page: Option<String>) {
    if let Some(id) = page {
        super::market::open_later(&id);
    }
    if let Some(i) = super::catalog::index_of("marketplace") {
        app.choose_catalog(i as i32);
    }
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "ao-market" {
        return false;
    }
    marketplace(app, None);
    true
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32) {
    if id != "link" {
        return;
    }
    let d = data(app);
    let i = row.max(0) as usize;
    match sid {
        "ao-plugins" => {
            if let Some(p) = list(&d, "plugins").get(i) {
                marketplace(app, Some(s(p, "id").into_owned()));
            }
        }
        "ao-core" => {
            if let Some(a) = list(&d, "core").get(i) {
                marketplace(app, Some(format!("addon:{}", s(a, "id"))));
            }
        }
        _ => {}
    }
}

fn cells(_v: &Value, _now: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _now: i64) -> Side {
    Side::default()
}

pub fn demo_extra() -> Value {
    json!({ "admin": true, "versions": {} })
}

pub static ADD_ONS: Spec = Spec {
    slug: "notify-add-ons",
    crumb: "Notifications › Add-Ons",
    title: "Add-Ons",
    description: "Plugins and Core add-ons that bring more sources and providers.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/notify/add-ons",
        query: &[],
        items: Items::With(whole),
        admin: false,
        columns: &[("Plugin", 200.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No notification plugins are installed.",
        body: None,
        chart: None,
        demo: || {
            json!([{
                "plugins": [
                    {"id": "uptime-kuma", "name": "Uptime Kuma", "publisher": "WeManageIt", "version": "1.3.0", "sources": 1, "providers": 0, "eventTypes": 4, "templates": 2, "sourcesInUse": 1, "channelsInUse": 0},
                    {"id": "matrix-notify", "name": "Matrix", "publisher": "WeManageIt", "version": "0.9.2", "sources": 0, "providers": 1, "eventTypes": 0, "templates": 1, "sourcesInUse": 0, "channelsInUse": 1}
                ],
                "core": [
                    {"id": "ntfy", "name": "ntfy server", "description": "Runs an ntfy server for push to phones", "state": "running"},
                    {"id": "apprise", "name": "Apprise API", "description": "Sends to 90+ services through Apprise", "state": "not-installed"}
                ]
            }])
        },
    }],
    web: "/#Notification%20add-ons",
    live: "api:/notify/add-ons",
    hint: "Installing, updating and removing are on the Marketplace",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn says_add_ons_as_the_web() {
        let d = &(ADD_ONS.tabs[0].demo)()[0];
        let p = &list(d, "plugins")[0];
        assert_eq!(adds(p), vec!["1 Source Kind", "4 Event Types", "2 Templates"]);
        assert_eq!(in_use(p), "1 source");
        assert_eq!(core_state("pending").1, "Awaiting Approval");
        assert_eq!(versions(&json!({"offers": [{"manifest": {"id": "x", "version": "2.0.0"}}]}))["x"], "2.0.0");
    }
}
