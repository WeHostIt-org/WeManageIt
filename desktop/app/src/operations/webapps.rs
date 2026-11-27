//! Web Apps (Web Views), as the web's WebApps.tsx: every web interface
//! found in containers on the Docker Servers you can read, a panel per
//! Server with its address, **Change Address** / **Set Address**
//! (administrators), each app's state and addresses (opened in your
//! browser), and **Add to** a board from the row's menu. **Search Again**
//! looks again. Boards themselves are web pages showing web pages, so the
//! Boards page stays in the app's web view.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{arr, data, demo_data, page_data};
use crate::kube::tabs::input;
use crate::kube::{act, menu_row, row, sec, t, Cx};
use crate::{KLine, TableCell};

const LEDE: [&str; 5] = [
    "Found from published ports, Traefik, Caddy and Homepage labels, a ",
    "wemanageit.web.url",
    " label and Pangolin routes. Add a ",
    "wemanageit.web.url",
    " label to a container to name its address yourself.",
];

/// A board holds up to this many pages, as Core's.
const BOARD_MAX: usize = 48;

thread_local! {
    /// The Server whose address is being changed, and the words typed.
    static EDITING: RefCell<(String, String)> = const { RefCell::new((String::new(), String::new())) };
    /// The last action's error, and its notice ("Jellyfin added to Home Lab").
    static NOTE: RefCell<(String, String)> = const { RefCell::new((String::new(), String::new())) };
}

fn enc(x: &str) -> String {
    crate::search::encode(x)
}

fn set_note(error: &str, notice: &str) {
    NOTE.with(|n| *n.borrow_mut() = (error.to_string(), notice.to_string()));
}

// ---- Data ------------------------------------------------------------------------------

/// The Docker Servers with what each one's discovery found, the boards and
/// the embed policy, read together as the web's page.
pub async fn extra(client: &wemanageit::Client) -> Value {
    let envs = client.call("GET", "/api/environments", &[], None).await;
    let boards = client.call("GET", "/api/web-views/boards", &[], None).await.unwrap_or(json!([]));
    let policy = client.call("GET", "/api/web-views/settings", &[], None).await.unwrap_or(Value::Null);
    let envs = match envs {
        Ok(v) => arr(&v),
        Err(e) => return json!({ "error": crate::pages::explain(&e), "scans": [], "boards": boards, "policy": policy }),
    };
    let mut scans = vec![];
    for e in envs.into_iter().filter(|e| s(e, "kind") != "kubernetes") {
        let path = format!("/api/environments/{}/web-apps", enc(&s(&e, "id")));
        scans.push(match client.call("GET", &path, &[], None).await {
            Ok(d) => json!({ "environment": e, "discovery": d }),
            Err(err) => json!({ "environment": e, "error": crate::pages::explain(&err) }),
        });
    }
    json!({ "error": "", "scans": scans, "boards": boards, "policy": policy })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let envs: Value = serde_json::from_str(include_str!("../environments-demo.json")).unwrap_or_default();
    let scans: Vec<Value> = arr(&envs["environments"])
        .into_iter()
        .filter(|e| s(e, "kind") != "kubernetes")
        .map(|e| {
            let key = format!("/environments/{}/web-apps", s(&e, "id"));
            json!({ "environment": e, "discovery": d[key.as_str()] })
        })
        .collect();
    json!({ "error": "", "scans": scans, "boards": d["/web-views/boards"], "policy": d["/web-views/settings"] })
}

/// `web-apps+address`: nas-01's address being changed, as the web shot.
pub fn demo_view(which: &str) {
    set_note("", "");
    EDITING.with(|e| *e.borrow_mut() = if which == "address" { ("e1".into(), "192.168.1.20".into()) } else { Default::default() });
}

fn page(app: &crate::App) -> Option<Value> {
    page_data(app).map(|(_, x)| x)
}

// ---- Words, as the web's model.ts ------------------------------------------------------

fn source_label(src: &str) -> &'static str {
    match src {
        "port" => "Port",
        "traefik" => "Traefik",
        "caddy" => "Caddy",
        "homepage" => "Homepage",
        "pangolin" => "Pangolin",
        _ => "Label",
    }
}

fn address_words(src: &str) -> &'static str {
    match src {
        "saved" => "saved address",
        "endpoint" => "from the Server's endpoint",
        "core" => "WeManageIt's own host, since the Server is its local engine",
        _ => "",
    }
}

/// The host of an address, as the web's hostOf: the address itself when it
/// is not one.
pub(crate) fn host_of(url: &str) -> String {
    let Some((scheme, rest)) = url.split_once("://") else { return url.to_string() };
    if scheme.is_empty() {
        return url.to_string();
    }
    let end = rest.find(['/', '?', '#']).unwrap_or(rest.len());
    let host = &rest[..end];
    let host = host.rsplit_once('@').map_or(host, |(_, h)| h);
    // The web's URL drops a scheme's default port.
    let host = match (scheme, host.rsplit_once(':')) {
        ("http", Some((h, "80"))) | ("https", Some((h, "443"))) => h,
        _ => host,
    };
    host.to_string()
}

/// The web's containerState: a tone (1 good, 2 warning, 3 bad) and words.
pub(crate) fn container_state(app: &Value) -> (i32, &'static str) {
    match (&*s(app, "state"), &*s(app, "health")) {
        ("running", "unhealthy") => (3, "Unhealthy"),
        ("running", "starting") => (2, "Starting"),
        ("running", "healthy") => (1, "Healthy"),
        ("running", _) => (1, "Running"),
        ("paused", _) => (2, "Paused"),
        ("restarting", _) => (2, "Restarting"),
        ("created", _) => (3, "Created"),
        _ => (3, "Stopped"),
    }
}

fn allowed(l: &Value) -> bool {
    l["allowed"].as_bool() != Some(false)
}

/// The address a board gets: the first allowed one not a bare port, else
/// the first allowed.
fn best(app: &Value) -> Option<Value> {
    let urls = arr(&app["urls"]);
    urls.iter().find(|l| allowed(l) && s(l, "source") != "port").or_else(|| urls.iter().find(|l| allowed(l))).cloned()
}

fn plural(n: usize, one: &str) -> String {
    format!("{n} {one}{}", if n == 1 { "" } else { "s" })
}

// ---- The page --------------------------------------------------------------------------

/// The addresses cell's lines and, for each line, the address it opens.
fn address_lines(app: &Value) -> (Vec<KLine>, Vec<String>) {
    let mut lines = vec![];
    let mut opens = vec![];
    for l in arr(&app["urls"]) {
        let tag = if s(&l, "source") == "port" { s(&l, "detail").into_owned() } else { source_label(&s(&l, "source")).to_string() };
        lines.push(KLine { kind: 18, text: host_of(&s(&l, "url")).into(), sub: tag.into(), ..Default::default() });
        opens.push(s(&l, "url").into_owned());
        if !allowed(&l) {
            lines.push(KLine { kind: 19, tone: 2, text: s(&l, "blocked").as_ref().into(), gap: true, ..Default::default() });
            opens.push(String::new());
        }
    }
    let ports: Vec<String> = arr(&app["unaddressed"]).iter().map(|p| p.to_string()).collect();
    if !ports.is_empty() {
        let text = format!(
            "Port{} {}: set the Server's address to link {}",
            if ports.len() == 1 { "" } else { "s" },
            ports.join(", "),
            if ports.len() == 1 { "it" } else { "them" }
        );
        lines.push(KLine { kind: 12, text: text.into(), gap: true, ..Default::default() });
        opens.push(String::new());
    }
    (lines, opens)
}

fn app_row(app: &Value, boards: &[Value]) -> crate::KRow {
    let (tone, words) = container_state(app);
    let mut name = t(s(app, "name").into_owned()).link().bold();
    name = name.sub(format!("{} · {}", s(app, "container"), s(app, "image")));
    let mut addr = t("");
    addr.lines = super::model(address_lines(app).0);
    let cells = vec![name, t(words).tone(tone), addr];
    if best(app).is_none() {
        return row(cells);
    }
    let items: Vec<(String, bool)> = if boards.is_empty() {
        vec![("Add to a New Board".into(), false)]
    } else {
        boards.iter().map(|b| (format!("Add to {}", s(b, "name")), arr(&b["items"]).len() >= BOARD_MAX)).collect()
    };
    let refs: Vec<(&str, bool, bool)> = items.iter().map(|(l, off)| (l.as_str(), false, *off)).collect();
    menu_row(cells, &refs)
}

/// The columns' shares, as the web's table sizes itself to what it holds:
/// when an app's container and image run longer than any address line,
/// the App column widens so they stay on one line (media-02's Homepage).
fn column_widths(apps: &[Value]) -> [f32; 3] {
    let app = apps.iter().map(|a| s(a, "container").chars().count() + 3 + s(a, "image").chars().count()).max().unwrap_or(0);
    let addr = apps
        .iter()
        .flat_map(|a| address_lines(a).0)
        .map(|l| l.text.chars().count() + if l.kind == 18 { l.sub.chars().count() + 2 } else { 0 })
        .max()
        .unwrap_or(0);
    if app > addr {
        [0.44, 0.15, 0.41]
    } else {
        [0.31, 0.12, 0.57]
    }
}

fn scan_sec(i: usize, scan: &Value, boards: &[Value], admin: bool) -> crate::KSec {
    let env = &scan["environment"];
    let d = &scan["discovery"];
    let apps = arr(&d["apps"]);
    let rows: Vec<crate::KRow> = apps.iter().map(|a| app_row(a, boards)).collect();
    let mut k = if apps.is_empty() {
        sec(&format!("wa-{i}"), 0, &s(env, "name"))
    } else {
        crate::kube::table(sec(&format!("wa-{i}"), 0, &s(env, "name")), &["App", "State", "Addresses"], &column_widths(&apps), rows)
    };
    // Cells at the top of their rows, as the web's.
    k.top = true;
    let found = d.is_object();
    if !s(d, "address").is_empty() {
        k.meta = format!("Ports at {} ({})", s(d, "address"), address_words(&s(d, "addressSource"))).into();
    } else if found {
        k.meta = "Address unknown".into();
    }
    if admin && found {
        let label = if s(d, "addressSource") == "saved" { "Change Address" } else { "Set Address" };
        k.actions = super::model(vec![act(&format!("wa-addr-{i}"), label, false)]);
    }
    let (editing, typed) = EDITING.with(|e| e.borrow().clone());
    if editing == s(env, "id") {
        k.bar = super::model(vec![input(&format!("Address browsers reach {} at", s(env, "name")), &typed, "nas.home.arpa or 192.168.1.20", "")]);
        k.bar_acts = super::model(vec![act(&format!("wa-save-{i}"), "Save Address", false)]);
    }
    let mut notes: Vec<String> = arr(&d["notes"]).iter().filter_map(|n| n.as_str().map(str::to_string)).collect();
    if !s(scan, "error").is_empty() {
        notes.insert(0, format!("Not checked: {}", s(scan, "error")));
        k.note_tone = 5;
    }
    if editing == s(env, "id") {
        notes.insert(0, "Leave it empty to go back to the endpoint's host.".into());
    }
    if found && apps.is_empty() {
        notes.push("No containers here publish a web interface.".into());
    }
    k.note = notes.join("\n").into();
    k
}

fn count(x: &Value) -> usize {
    arr(&x["scans"]).iter().map(|sc| arr(&sc["discovery"]["apps"]).len()).sum()
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{notice, one};
    let (_, x) = data(p);
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(WEB_APPS.title.into());
    let scans = arr(&x["scans"]);
    let loaded = x["scans"].is_array();
    let meta =
        if loaded { format!("{} on {}", plural(count(&x), "web interface"), plural(scans.len(), "Server")) } else { "Looking for web interfaces…".into() };
    let mut lede = sec("wa-lede", 38, "");
    lede.rows = super::model(vec![row(LEDE.iter().map(|w| t(*w)).collect())]);
    let mut bands = vec![one(lede)];
    let (mut error, notice_text) = NOTE.with(|n| n.borrow().clone());
    if error.is_empty() {
        error = s(&x, "error").into_owned();
    }
    if !error.is_empty() {
        bands.push(one(notice(&error, 3)));
    }
    if !notice_text.is_empty() {
        bands.push(one(notice(&notice_text, 1)));
    }
    if loaded && scans.is_empty() && error.is_empty() {
        let mut k = sec("wa-none", 11, "");
        k.note = "There are no Docker Servers to search.".into();
        bands.push(one(k));
    }
    let boards = arr(&x["boards"]);
    let admin = super::is_admin(st);
    for (i, scan) in scans.iter().enumerate() {
        bands.push(one(scan_sec(i, scan, &boards, admin)));
    }
    let head = vec![crate::ActionItem { id: "wa-again".into(), label: "Search Again".into(), primary: false, needs_row: false, danger: false }];
    crate::panels::show(st, "web-apps", &meta, head, bands);
}

// ---- Clicks ----------------------------------------------------------------------------

/// Reads the page again; a notice or error stays.
fn again(app: &crate::App) {
    super::checkouts::again(app);
}

fn send(app: &crate::App, method: &'static str, path: String, body: Option<Value>, done: impl FnOnce(&crate::App, Result<Value, String>) + Send + 'static) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call(method, &path, &[], body).await.map_err(|e| crate::pages::explain(&e));
        crate::on_ui(move |app, _| done(app, r));
    });
}

fn scan_at(x: &Value, i: usize) -> Option<Value> {
    arr(&x["scans"]).get(i).cloned()
}

fn index(id: &str, prefix: &str) -> Option<usize> {
    id.strip_prefix(prefix)?.parse().ok()
}

/// A new page's id, as the web's newId: short and unlikely to repeat.
fn new_id() -> String {
    let n = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map(|d| d.as_nanos()).unwrap_or(0);
    format!("{:x}", n & 0xffff_ffff_ffff)
}

/// The page a board gets for an app's address, as the web's pageFor: its
/// title and icon from the page itself when the policy lets WeManageIt
/// look.
fn page_for(url: &str, title: &str, checked: &Value, environment: &str, container: &str, via: &str) -> Value {
    let found = s(checked, "title");
    let title: String = if !found.is_empty() {
        found.into_owned()
    } else if !title.is_empty() {
        title.to_string()
    } else {
        host_of(url)
    };
    json!({
        "id": new_id(),
        "url": url,
        "title": title.chars().take(120).collect::<String>(),
        "icon": s(checked, "icon"),
        "source": { "environmentId": environment, "container": container, "via": via },
        "w": 6,
        "h": 8,
        "sandbox": "standard",
        "zoom": 100,
        "refresh": 0,
    })
}

/// The board as saved again with one more page; pages' blocked words are
/// Core's, not the board's.
fn board_with(board: &Value, item: Value) -> Value {
    let mut items: Vec<Value> = arr(&board["items"])
        .into_iter()
        .map(|mut i| {
            if let Some(o) = i.as_object_mut() {
                o.remove("blocked");
            }
            i
        })
        .collect();
    items.push(item);
    json!({ "name": board["name"], "layout": board["layout"], "items": items, "version": board["version"] })
}

fn add_to(app: &crate::App, board: Option<Value>, a: &Value, scan: &Value, x: &Value) {
    let Some(link) = best(a) else { return };
    let Some(client) = app.client() else { return };
    let probe = x["policy"]["probe"].as_bool() != Some(false) && x["policy"].is_object();
    let url = s(&link, "url").into_owned();
    let (name, container, via) = (s(a, "name").into_owned(), s(a, "container").into_owned(), s(&link, "source").into_owned());
    let environment = s(&scan["environment"], "id").into_owned();
    let board_name = board.as_ref().map_or("My board".to_string(), |b| s(b, "name").into_owned());
    set_note("", "");
    app.rt.spawn(async move {
        let checked = if probe {
            client.call("POST", "/api/web-views/probe", &[], Some(json!({ "url": url, "origin": "" }))).await.unwrap_or(Value::Null)
        } else {
            Value::Null
        };
        let item = page_for(&url, &name, &checked, &environment, &container, &via);
        let r = match &board {
            Some(b) => client.call("PUT", &format!("/api/web-views/boards/{}", enc(&s(b, "id"))), &[], Some(board_with(b, item))).await,
            None => client.call("POST", "/api/web-views/boards", &[], Some(json!({ "name": "My board", "items": [item] }))).await,
        }
        .map_err(|e| crate::pages::explain(&e));
        crate::on_ui(move |app, _| {
            match r {
                Ok(_) => set_note("", &format!("{name} added to {board_name}")),
                Err(e) => set_note(&e, ""),
            }
            again(app);
        });
    });
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "wa-again" {
        return false;
    }
    set_note("", "");
    again(app);
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some(x) = page(app) else { return };
    if let Some(i) = index(id, "wa-addr-") {
        let Some(scan) = scan_at(&x, i) else { return };
        let env = s(&scan["environment"], "id").into_owned();
        let d = &scan["discovery"];
        let initial = if s(d, "addressSource") == "saved" { s(d, "address").into_owned() } else { String::new() };
        EDITING.with(|e| {
            let mut e = e.borrow_mut();
            *e = if e.0 == env { Default::default() } else { (env, initial) };
        });
        app.render();
        return;
    }
    if let Some(i) = index(id, "wa-save-") {
        let Some(scan) = scan_at(&x, i) else { return };
        let env = s(&scan["environment"], "id").into_owned();
        let typed = EDITING.with(|e| e.borrow().1.clone());
        let initial = s(&scan["discovery"], "addressSource") == "saved";
        if typed.trim().is_empty() && !initial {
            return app.summary("Type the address browsers reach this Server at.");
        }
        set_note("", "");
        send(app, "PUT", format!("/api/environments/{}/web-address", enc(&env)), Some(json!({ "address": typed })), |app, r| {
            match r {
                Ok(_) => EDITING.with(|e| *e.borrow_mut() = Default::default()),
                Err(e) => set_note(&e, ""),
            }
            again(app);
        });
        return;
    }
    let Some(i) = index(sid, "wa-") else { return };
    let Some(scan) = scan_at(&x, i) else { return };
    let apps = arr(&scan["discovery"]["apps"]);
    let Some(a) = apps.get(row.max(0) as usize) else { return };
    match id {
        // The app's name opens its container.
        "link" | "open" => app.open_server_by_id(s(&scan["environment"], "id").into_owned(), s(a, "container").into_owned()),
        // An address line opens the address in the browser.
        "cell-icon" => {
            let (_, opens) = address_lines(a);
            if let Some(url) = opens.get((item % 100).max(0) as usize).filter(|u| !u.is_empty()) {
                let _ = wmi_desktop_platform::open_url(url);
            }
        }
        "menu" => {
            let boards = arr(&x["boards"]);
            let board = if boards.is_empty() { None } else { boards.get(item.max(0) as usize).cloned() };
            if board.is_none() && !boards.is_empty() {
                return;
            }
            if board.as_ref().is_some_and(|b| arr(&b["items"]).len() >= BOARD_MAX) {
                return app.summary("A board holds up to 48 pages");
            }
            add_to(app, board, a, &scan, &x);
        }
        _ => {}
    }
}

/// No dialogs in the demo.
pub fn demo_form(_id: &str) -> Option<crate::forms::Form> {
    None
}

/// No choices on the page.
pub fn pick(_app: &crate::App, _sid: &str, _id: &str, _i: i32) {}

/// Typing the Server's address.
pub fn edit(app: &crate::App, sid: &str, _row: i32, text: &str) {
    if sid.starts_with("wa-") {
        EDITING.with(|e| e.borrow_mut().1 = text.to_string());
        app.render();
    }
}

fn cells(_v: &Value, _now: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _now: i64) -> Side {
    Side::default()
}

pub static WEB_APPS: Spec = Spec {
    slug: "web-apps",
    crumb: "Web Views › Web Apps",
    title: "Web Apps",
    description: "",
    tab_names: &[],
    // The tab's list goes unused: the page reads its own (extra).
    tabs: &[Tab {
        path: "/api/web-views/boards",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("App", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "",
        body: None,
        chart: None,
        demo: || json!([[]]),
    }],
    web: "/#Web%20apps",
    live: "",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn hosts_and_states() {
        assert_eq!(host_of("https://jellyfin.home.arpa/web/"), "jellyfin.home.arpa");
        assert_eq!(host_of("http://192.168.1.20:8096"), "192.168.1.20:8096");
        assert_eq!(host_of("https://grafana.lan:443"), "grafana.lan");
        assert_eq!(host_of("not a url"), "not a url");
        assert_eq!(container_state(&json!({"state": "running", "health": "starting"})), (2, "Starting"));
        assert_eq!(container_state(&json!({"state": "exited"})), (3, "Stopped"));
    }

    #[test]
    fn best_address_and_lines() {
        let d = demo_extra();
        let apps = arr(&d["scans"][0]["discovery"]["apps"]);
        assert_eq!(s(&best(&apps[0]).unwrap(), "source"), "traefik");
        assert!(best(&apps[2]).is_none());
        let (lines, opens) = address_lines(&apps[2]);
        assert_eq!(lines.len(), 3);
        assert_eq!(opens[0], "http://paperless.example.org");
        assert!(opens[1].is_empty() && opens[2].is_empty());
    }

    #[test]
    fn adding_keeps_the_board_and_drops_blocked() {
        let board = json!({"id": "b1", "name": "Home Lab", "layout": "grid", "version": 3, "items": [{"id": "i2", "url": "http://x", "blocked": "no"}]});
        let item = page_for("https://grafana.lan", "Grafana", &Value::Null, "e1", "grafana", "label");
        let body = board_with(&board, item);
        assert_eq!(body["items"].as_array().unwrap().len(), 2);
        assert!(body["items"][0].get("blocked").is_none());
        assert_eq!(body["items"][1]["title"], "Grafana");
        assert_eq!(body["version"], 3);
    }
}
