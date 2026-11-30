//! Routes (Notifications) as the web's: which events reach whom, and how.
//! The list filters by state, has Trash with Restore, and Reorder moves
//! routes up and down before Save Order. A route's editor (its match and
//! steps, with the simulator) is a rich editor: a name and Add Route open
//! it in the embedded web view.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s, Items, Side, Spec, Tab};
use crate::TableCell;

#[derive(Clone, Default)]
struct State {
    state: usize,
    /// The routes in their new order while reordering.
    order: Option<Vec<Value>>,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
}

fn state() -> State {
    STATE.with(|x| x.borrow().clone())
}

const STATES: [&str; 4] = ["All", "On", "Off", "Trash"];

fn yes(v: &Value, k: &str) -> bool {
    v[k].as_bool() == Some(true)
}

/// The web's routeState and its tone.
fn route_state(r: &Value) -> (&'static str, i32) {
    if !s(r, "deletedAt").is_empty() {
        ("In Trash", 4)
    } else if yes(r, "enabled") {
        ("On", 1)
    } else {
        ("Off", 4)
    }
}

/// The web's duration: "45 s", "1 h 30 min".
fn duration(secs: i64) -> String {
    if secs < 60 {
        return format!("{secs} s");
    }
    let (h, m, s) = (secs / 3600, secs % 3600 / 60, secs % 60);
    let mut out = vec![];
    if h > 0 {
        out.push(format!("{h} h"));
    }
    if m > 0 {
        out.push(format!("{m} min"));
    }
    if s > 0 {
        out.push(format!("{s} s"));
    }
    out.join(" ")
}

fn per(secs: i64) -> String {
    match secs {
        3600 => "per hour".into(),
        86_400 => "per day".into(),
        60 => "per minute".into(),
        x => format!("per {}", duration(x)),
    }
}

fn step_label(k: &str) -> String {
    match k {
        "quiet_hours" => "Quiet Hours".into(),
        "run_flow" => "Run Flow".into(),
        _ => crate::rows::title_case(&k.replace('_', " ")),
    }
}

/// The web's stepChip: a step in a few words.
fn step_chip(st: &Value) -> String {
    match s(st, "kind").as_ref() {
        "delay" => format!("Delay {}", duration(n(st, "seconds"))),
        "throttle" => format!("Throttle {} {}", n(st, "limit"), per(n(st, "windowSeconds"))),
        "digest" => format!("Digest {}", duration(n(st, "windowSeconds"))),
        k => step_label(k),
    }
}

/// The web's matchTypes.
fn match_types(r: &Value) -> Vec<String> {
    let types: Vec<String> = list(&r["match"], "types").iter().filter_map(Value::as_str).map(String::from).collect();
    if types.is_empty() {
        vec!["Every type".into()]
    } else {
        types
    }
}

/// The web's matchExtras: the rest of a match in words.
fn match_extras(r: &Value, sources: &Value) -> String {
    let m = &r["match"];
    let mut out = vec![];
    let ids: Vec<String> = list(m, "sources").iter().filter_map(Value::as_str).map(|id| sources[id].as_str().unwrap_or(id).to_string()).collect();
    if !ids.is_empty() {
        out.push(ids.join(", "));
    }
    let min = s(m, "minLevel");
    if !min.is_empty() && min != "info" {
        out.push(format!("{min}+"));
    }
    let actions: Vec<&str> = list(m, "actions").iter().filter_map(Value::as_str).collect();
    if !actions.is_empty() && actions.len() < 4 {
        out.push(actions.join(", "));
    }
    if !s(m, "filter").is_empty() {
        out.push("filter".into());
    }
    let allow = list(m, "allow").len();
    if allow > 0 {
        out.push(format!("only {allow} subjects"));
    }
    let block = list(m, "block").len();
    if block > 0 {
        out.push(format!("except {block} subjects"));
    }
    out.join(" · ")
}

/// The web's recipientCount over recipients: "1 Channel · 3 audiences".
fn recipient_count(r: &Value) -> String {
    let mut seen = std::collections::HashSet::new();
    let (mut c, mut a) = (0, 0);
    for st in list(r, "steps") {
        for id in list(st, "channels").iter().filter_map(Value::as_str) {
            if seen.insert(id.to_string()) {
                c += 1;
            }
        }
        for id in list(st, "audiences").iter().filter_map(Value::as_str) {
            if seen.insert(id.to_string()) {
                a += 1;
            }
        }
    }
    let mut parts = vec![];
    if c > 0 {
        parts.push(format!("{c} Channel{}", if c == 1 { "" } else { "s" }));
    }
    if a > 0 {
        parts.push(format!("{a} audience{}", if a == 1 { "" } else { "s" }));
    }
    parts.join(" · ")
}

fn chips(words: Vec<String>) -> crate::KCell {
    use crate::kube::Cx;
    let mut c = crate::kube::t("").tone(18);
    c.lines = super::model(words.into_iter().map(|x| crate::KLine { text: x.into(), ..Default::default() }).collect());
    c
}

// ---- Loading ---------------------------------------------------------------------

/// The Trash and the sources' names (for a match's sources).
pub async fn extra(client: &wemanageit::Client) -> Value {
    let trash = client.call("GET", "/api/notify/routes", &[("trash", "true")], None).await.unwrap_or(Value::Null);
    let sources = client.call("GET", "/api/notify/sources", &[], None).await.unwrap_or(Value::Null);
    json!({ "trash": trash, "sources": names(&sources) })
}

fn names(sources: &Value) -> Value {
    let mut out = serde_json::Map::new();
    for x in sources.as_array().into_iter().flatten() {
        out.insert(s(x, "id").into_owned(), json!(s(x, "name")));
    }
    Value::Object(out)
}

// ---- Drawing ---------------------------------------------------------------------

fn routes(p: &super::catalog::Page) -> Vec<Value> {
    p.items.first().and_then(Value::as_array).cloned().unwrap_or_default()
}

fn shown(all: &[Value], extra: &Value) -> Vec<Value> {
    let f = state().state;
    if f == 3 {
        return list(extra, "trash").to_vec();
    }
    all.iter().filter(|r| f == 0 || route_state(r).0 == STATES[f]).cloned().collect()
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::tabs::choose;
    use crate::kube::{one, row, sec, t, table, Cx};
    let extra = p.chart.clone().unwrap_or(Value::Null);
    let all = routes(p);
    let f = state();
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(ROUTES.title.into());
    let button = |id: &str, label: &str, primary: bool| crate::ActionItem { id: id.into(), label: label.into(), primary, needs_row: false, danger: false };
    if let Some(order) = &f.order {
        // Reordering: Move Up and Move Down, then Save Order.
        let last = order.len().saturating_sub(1);
        let rows = order
            .iter()
            .enumerate()
            .map(|(i, r)| {
                let mut at = t((i + 1).to_string()).tone(23);
                if i > 0 {
                    at.button = "↑".into();
                }
                if i < last {
                    at.button2 = "↓".into();
                    at.plain2 = true;
                }
                row(vec![at, t(s(r, "name").into_owned()).bold(), t(match_types(r).join(", ")).mono().tone(0)])
            })
            .collect();
        let mut k = table(sec("rt-order", 0, "Reordering Routes"), &["#", "Route", "Matches"], &[0.16, 0.34, 0.5], rows);
        k.buttons = super::model(vec![crate::kube::act("rt-order-cancel", "Cancel", false), crate::kube::act("rt-order-save", "Save Order", true)]);
        crate::panels::show(st, "notify-routes", ROUTES.description, vec![], vec![one(k)]);
        return;
    }
    let trash = f.state == 3;
    let rows = shown(&all, &extra);
    let mut count = row(vec![t(format!("{} {}", rows.len(), if rows.len() == 1 { "route" } else { "routes" }))]);
    count.kind = 6;
    let bar = crate::panels::filters("rt-filter", vec![choose("State", &STATES.map(String::from), f.state, ""), count], &[140.0, -120.0]);
    let title = if trash { "Trash" } else { "Routes" };
    let body = if rows.is_empty() {
        let mut k = sec("rt-list", 2, title);
        let words = if trash {
            "Trash is empty."
        } else if all.is_empty() {
            "No routes yet. Until there are, Channels' direct rules deliver alerts as before."
        } else {
            "No routes match the filter."
        };
        let mut r = row(vec![t(words)]);
        r.kind = 36;
        k.rows = super::model(vec![r]);
        k
    } else {
        let sources = &extra["sources"];
        let cells: Vec<crate::KRow> = rows
            .iter()
            .map(|r| {
                let (words, tone) = route_state(r);
                // Bold and underlined, as the web's anchor (.notify-name).
                let mut name = crate::KCell { under: true, ..t(s(r, "name").into_owned()).link() };
                if yes(r, "stop") {
                    name = name.sub("Stop Here");
                }
                let mut matches = chips(match_types(r));
                matches.mono = !list(&r["match"], "types").is_empty();
                matches.sub = match_extras(r, sources).into();
                let steps = list(r, "steps");
                let steps = if steps.is_empty() { t("None").tone(23) } else { chips(steps.iter().map(step_chip).collect()) };
                let to = recipient_count(r);
                let mut cells = vec![];
                if !trash {
                    let at = all.iter().position(|x| s(x, "id") == s(r, "id")).map_or(0, |i| i + 1);
                    cells.push(t(at.to_string()).tone(23));
                }
                cells.extend([
                    name,
                    matches,
                    steps,
                    if to.is_empty() { t("None").tone(23) } else { t(to) },
                    t(n(r, "sent7d").to_string()).tone(21),
                    t(words).tone(tone),
                ]);
                if trash {
                    let mut c = t("");
                    c.button = "Restore".into();
                    cells.push(c);
                }
                row(cells)
            })
            .collect();
        if trash {
            table(
                sec("rt-list", 0, title),
                &["Route", "Matches", "Steps", "Recipients", "Sent, 7 d", "State", ""],
                &[0.18, 0.2, 0.2, 0.14, 0.09, 0.09, 0.1],
                cells,
            )
        } else {
            table(
                sec("rt-list", 0, title),
                &["#", "Route", "Matches", "Steps", "Recipients", "Sent, 7 d", "State"],
                &[0.04, 0.18, 0.2, 0.24, 0.17, 0.09, 0.08],
                cells,
            )
        }
    };
    let actions = vec![button("rt-reorder", "Reorder", false), button("rt-add", "Add Route", true)];
    crate::panels::show(st, "notify-routes", ROUTES.description, actions, vec![one(bar), one(body)]);
    if trash || all.len() < 2 {
        st.set_list_header_off("rt-reorder".into());
    }
}

// ---- Clicks ----------------------------------------------------------------------

fn data(app: &crate::App) -> Option<(Vec<Value>, Value)> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some((routes(p), p.chart.clone().unwrap_or(Value::Null))) } else { None }).flatten()
}

pub fn header(app: &crate::App, id: &str) -> bool {
    match id {
        "rt-add" => app.open_browser("/#Routes?route=new"),
        "rt-reorder" => {
            let Some((all, _)) = data(app) else { return true };
            STATE.with(|x| x.borrow_mut().order = Some(all));
            app.render();
        }
        _ => return false,
    }
    true
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((all, extra)) = data(app) else { return };
    let i = row.max(0) as usize;
    match (sid, id) {
        ("rt-list", "link") => {
            if let Some(r) = shown(&all, &extra).get(i) {
                app.open_browser(&format!("/#Routes?route={}", s(r, "id")));
            }
        }
        ("rt-list", "cell-button") => {
            if let Some(r) = shown(&all, &extra).get(i) {
                let path = wemanageit::path("/api/notify/routes/{id}/restore", &[("id", &s(r, "id"))]);
                app.request("POST", path, None, &format!("{} is restored, disabled. Enable it to take events.", s(r, "name")));
            }
        }
        ("rt-order", "cell-button" | "cell-button2") => {
            STATE.with(|x| {
                if let Some(o) = x.borrow_mut().order.as_mut() {
                    let to = if id == "cell-button" { i.checked_sub(1) } else { Some(i + 1) };
                    if let Some(to) = to.filter(|t| *t < o.len()) {
                        o.swap(i, to);
                    }
                }
            });
            app.render();
        }
        (_, "rt-order-cancel") => {
            STATE.with(|x| x.borrow_mut().order = None);
            app.render();
        }
        (_, "rt-order-save") => {
            let ids: Vec<String> = state().order.unwrap_or_default().iter().map(|r| s(r, "id").into_owned()).collect();
            STATE.with(|x| x.borrow_mut().order = None);
            app.request("POST", "/api/notify/routes/order".to_string(), Some(json!({ "ids": ids })), "The new order is saved.");
        }
        _ => {}
    }
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    if sid == "rt-filter" && id == "row-0" {
        STATE.with(|x| x.borrow_mut().state = i.clamp(0, 3) as usize);
        app.render();
    }
}

pub fn reset() {
    STATE.with(|x| *x.borrow_mut() = State::default());
}

// ---- The page --------------------------------------------------------------------

fn cells(_v: &Value, _now: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _now: i64) -> Side {
    Side::default()
}

/// The web harness's routes.
fn demo_routes() -> Vec<Value> {
    let ago = |x: i64| super::oncall::stamp(super::now() - x);
    let route = |id: &str, name: &str, description: &str, priority: i64, m: Value, steps: Value, sent: i64| {
        json!({"id": id, "name": name, "description": description, "enabled": true, "priority": priority, "stop": false,
            "match": m, "steps": steps, "version": 4, "createdAt": ago(86400 * 40), "updatedAt": ago(86400 * 2), "deletedAt": null, "sent7d": sent})
    };
    let m = |extra: Value| {
        let mut base = json!({"types": [], "sources": [], "minLevel": "", "actions": [], "filter": "", "allow": [], "block": []});
        if let (Some(o), Some(e)) = (base.as_object_mut(), extra.as_object()) {
            o.extend(e.clone());
        }
        base
    };
    vec![
        route(
            "rt1",
            "Critical to on-call",
            "Critical alerts page whoever is on call and email Ops",
            1,
            m(json!({"minLevel": "critical"})),
            json!([{"id": "st1", "kind": "send", "channels": ["al2", "al1"], "audiences": ["au1"]}, {"id": "st2", "kind": "escalate", "policyId": "ep1"}]),
            23,
        ),
        route(
            "rt2",
            "GitHub digest",
            "Pushes and releases, gathered into an hourly digest",
            2,
            m(json!({"sources": ["src1"]})),
            json!([{"id": "st3", "kind": "quiet_hours"}, {"id": "st4", "kind": "digest", "windowSeconds": 3600}, {"id": "st5", "kind": "send", "channels": ["al3"]}]),
            6,
        ),
    ]
    .into_iter()
    .enumerate()
    .map(|(i, mut r)| {
        r["stop"] = json!(i == 1);
        r
    })
    .collect()
}

pub fn demo_extra() -> Value {
    json!({ "trash": [], "sources": {"core": "Alerts", "src1": "GitHub", "src2": "Grafana"} })
}

pub static ROUTES: Spec = Spec {
    slug: "notify-routes",
    crumb: "Notifications › Routes",
    title: "Routes",
    description: "Which events reach whom, and how.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/notify/routes",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Route", 200.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No routes yet.",
        body: None,
        chart: None,
        demo: || json!([demo_routes()]),
    }],
    web: "/#Routes",
    live: "api:/notify/routes",
    hint: "Routes run in order · a route's editor and the simulator are in the web view",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn says_routes_as_the_web() {
        let r = &demo_routes()[0];
        assert_eq!(recipient_count(r), "2 Channels · 1 audience");
        assert_eq!(match_types(r), vec!["Every type".to_string()]);
        assert_eq!(match_extras(r, &json!({})), "critical+");
        assert_eq!(step_chip(&json!({"kind": "throttle", "limit": 5, "windowSeconds": 3600})), "Throttle 5 per hour");
        assert_eq!(step_chip(&json!({"kind": "digest", "windowSeconds": 5400})), "Digest 1 h 30 min");
        assert_eq!(route_state(&demo_routes()[1]).0, "On");
    }
}
