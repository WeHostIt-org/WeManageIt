//! Software (Security & Access) as the web's page: every package the SBOMs
//! of vulnerability scans list, grouped by name and version, searched and
//! filtered (Exact Name, Version, Ecosystem, License under Filters). A
//! package opens in place to the Servers and Stacks that run it; a Server
//! opens its page in the app. Open in Search takes the filter to Search.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s, Items, Side, Spec, Tab};
use crate::TableCell;

#[derive(Clone, Default)]
struct State {
    q: String,
    name: String,
    version: String,
    ecosystem: usize,
    license: String,
    filters: bool,
    open: String,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
}

fn state() -> State {
    STATE.with(|x| x.borrow().clone())
}

pub fn reset() {
    STATE.with(|x| *x.borrow_mut() = State::default());
}

/// The ecosystems the web offers, by package URL type.
const ECOSYSTEMS: [(&str, &str); 11] = [
    ("deb", "Debian"),
    ("apk", "Alpine"),
    ("rpm", "RPM"),
    ("npm", "npm"),
    ("pypi", "PyPI"),
    ("golang", "Go"),
    ("maven", "Maven"),
    ("gem", "RubyGems"),
    ("cargo", "Cargo"),
    ("nuget", "NuGet"),
    ("composer", "Composer"),
];

fn ecosystem_label(e: &str) -> String {
    match e {
        "conda" => "Conda".into(),
        "" => "Other".into(),
        _ => ECOSYSTEMS.iter().find(|x| x.0 == e).map_or(e.to_string(), |x| x.1.to_string()),
    }
}

/// The web's whereLabel: the host, an image, or a container.
fn where_label(u: &Value) -> String {
    match s(u, "kind").as_ref() {
        "host" => "Host packages".into(),
        "image" => format!("Image {}", s(u, "resource")),
        _ => s(u, "resource").into_owned(),
    }
}

fn key(g: &Value) -> String {
    format!("{}@{}/{}", s(g, "name"), s(g, "version"), s(g, "ecosystem"))
}

/// Whether a package is the one opened (the demo opens one by name).
fn is_open(g: &Value, f: &State) -> bool {
    !f.open.is_empty() && (key(g) == f.open || s(g, "name") == f.open)
}

/// The demo opens a package (`software~<name>`).
pub fn demo_open(name: &str) {
    STATE.with(|x| x.borrow_mut().open = name.to_string());
}

/// The version's numbers, for >= and the like.
fn numbers(v: &str) -> Vec<u64> {
    v.split(|c: char| !c.is_ascii_digit()).filter(|x| !x.is_empty()).filter_map(|x| x.parse().ok()).collect()
}

/// Whether a version matches the filter: "3.0" (and what starts with it),
/// "3.0.*", or a comparison such as ">=3.0.10".
fn version_matches(version: &str, filter: &str) -> bool {
    let f = filter.trim();
    if f.is_empty() {
        return true;
    }
    for (op, keep) in [(">=", [true, true, false]), ("<=", [false, true, true]), (">", [true, false, false]), ("<", [false, false, true])] {
        if let Some(rest) = f.strip_prefix(op) {
            let at = match numbers(version).cmp(&numbers(rest.trim())) {
                std::cmp::Ordering::Greater => 0,
                std::cmp::Ordering::Equal => 1,
                std::cmp::Ordering::Less => 2,
            };
            return keep[at];
        }
    }
    let f = f.trim_end_matches('*');
    version.starts_with(f)
}

fn matches(g: &Value, f: &State) -> bool {
    let q = f.q.trim().to_lowercase();
    let lic = f.license.trim().to_lowercase();
    (q.is_empty() || q.split_whitespace().all(|w| format!("{} {}", s(g, "name"), s(g, "purl")).to_lowercase().contains(w)))
        && (f.name.trim().is_empty() || s(g, "name") == f.name.trim())
        && version_matches(&s(g, "version"), &f.version)
        && (f.ecosystem == 0 || ECOSYSTEMS.get(f.ecosystem - 1).is_some_and(|e| s(g, "ecosystem") == e.0))
        && (lic.is_empty() || list(g, "licenses").iter().filter_map(Value::as_str).any(|l| l.to_lowercase().contains(&lic)))
}

/// The web's searchQuery: the Search query that finds what the filter does.
fn search_query(f: &State) -> String {
    let quote = |x: &str| if x.contains(|c: char| c.is_whitespace() || ":\"()".contains(c)) { format!("{x:?}") } else { x.to_string() };
    let mut parts = vec!["in:software".to_string()];
    if !f.name.trim().is_empty() {
        parts.push(format!("name:{}", quote(f.name.trim())));
    }
    if !f.version.trim().is_empty() {
        parts.push(format!("version:{}", quote(f.version.trim())));
    }
    if f.ecosystem > 0 {
        parts.push(format!("ecosystem:{}", ECOSYSTEMS[f.ecosystem - 1].0));
    }
    if !f.license.trim().is_empty() {
        parts.push(format!("license:{}", quote(f.license.trim())));
    }
    parts.extend(f.q.split_whitespace().map(quote));
    parts.join(" ")
}

fn page(p: &super::catalog::Page) -> Value {
    p.items.first().cloned().unwrap_or(Value::Null)
}

/// What each table row is: a package, or one place it runs.
enum Line {
    Group(Value),
    Use(Value),
}

fn lines(page: &Value, f: &State) -> Vec<Line> {
    let mut out = vec![];
    for g in list(page, "items").iter().filter(|g| matches(g, f)) {
        out.push(Line::Group(g.clone()));
        if is_open(g, f) {
            out.extend(list(g, "uses").iter().map(|u| Line::Use(u.clone())));
        }
    }
    out
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::tabs::{choose, input};
    use crate::kube::{act, one, row, sec, t, table, Cx};
    let now = super::now();
    let v = page(p);
    let f = state();
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(SOFTWARE.title.into());
    let mut bands = vec![];
    // "2 Servers with an inventory · last indexed 2 hours ago".
    let servers = n(&v, "servers");
    let mut line = format!("{servers} Server{} with an inventory", if servers == 1 { "" } else { "s" });
    if !s(&v, "indexed").is_empty() {
        line += &format!(" · last indexed {}", crate::infra::ago(&s(&v, "indexed"), now));
    }
    let all = lines(&v, &f);
    let shown = list(&v, "items").iter().filter(|g| matches(g, &f)).count();
    let mut count = row(vec![t(format!("{shown} Package{}", if shown == 1 { "" } else { "s" }))]);
    count.kind = 6;
    let mut bar = crate::panels::filters("sw-filter", vec![input("", &f.q, "Package, source package or purl", ""), count], &[420.0, 140.0]);
    bar.actions = super::model(vec![act("sw-filters", if f.filters { "Hide Filters" } else { "Filters" }, false)]);
    bands.push(one(bar));
    if f.filters {
        let mut ecos = vec!["Any".to_string()];
        ecos.extend(ECOSYSTEMS.iter().map(|e| e.1.to_string()));
        let mut more = crate::panels::filters(
            "sw-more",
            vec![
                input("Exact Name", &f.name, "openssl", ""),
                input("Version", &f.version, "3.0, 3.0.* or >=3.0.10", ""),
                choose("Ecosystem", &ecos, f.ecosystem, ""),
                input("License", &f.license, "", ""),
            ],
            &[200.0, 220.0, 160.0, 200.0],
        );
        more.actions = super::model(vec![act("sw-clear", "Clear Filters", false)]);
        bands.push(one(more));
    }
    let body = if v.is_object() && servers == 0 {
        let mut k = sec("sw-list", 14, "No Inventory Yet");
        k.note = "Software is listed after Servers are scanned for vulnerabilities. Scan a Server from Vulnerabilities to start.".into();
        k
    } else if shown == 0 {
        let mut k = sec("sw-list", 2, "");
        let mut r = row(vec![t("No packages match these filters.")]);
        r.kind = 36;
        k.rows = super::model(vec![r]);
        k
    } else {
        let rows = all
            .iter()
            .map(|l| match l {
                Line::Group(g) => {
                    let open = is_open(g, &f);
                    let mut name = t(format!("{} {}", if open { "▾" } else { "▸" }, s(g, "name"))).mono().link();
                    if !s(g, "purl").is_empty() {
                        name = name.sub(s(g, "purl").into_owned());
                        name.submono = true;
                    }
                    let lic: Vec<&str> = list(g, "licenses").iter().filter_map(Value::as_str).collect();
                    row(vec![
                        name,
                        t(s(g, "version").into_owned()).mono().tone(23),
                        t(ecosystem_label(&s(g, "ecosystem"))),
                        t(if lic.is_empty() { "—".to_string() } else { lic.join("; ") }),
                        t(n(g, "servers").to_string()),
                        t(n(g, "stacks").to_string()),
                    ])
                }
                Line::Use(u) => {
                    let server = if s(u, "serverName").is_empty() { s(u, "serverId") } else { s(u, "serverName") };
                    let stack = if s(u, "stack").is_empty() { t("") } else { t(format!("Stack {}", s(u, "stack"))).link() };
                    row(vec![t(format!("    {server}")).link(), t(where_label(u)).tone(23), t(""), t(""), t(""), stack])
                }
            })
            .collect();
        table(sec("sw-list", 0, ""), &["Package", "Version", "Ecosystem", "Licenses", "Servers", "Stacks"], &[0.42, 0.16, 0.11, 0.13, 0.08, 0.1], rows)
    };
    bands.push(one(body));
    let search = crate::ActionItem { id: "sw-search".into(), label: "Open In Search".into(), primary: false, needs_row: false, danger: false };
    crate::panels::show(st, "software", SOFTWARE.description, vec![search], bands);
    st.set_list_description(format!("{}\n{line}", SOFTWARE.description).into());
}

fn data(app: &crate::App) -> Value {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(page(p)) } else { None }).flatten().unwrap_or(Value::Null)
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "sw-search" {
        return false;
    }
    app.open_browser(&format!("/search?q={}", crate::search::encode(&search_query(&state()))));
    true
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, item: i32) {
    match (sid, id) {
        (_, "sw-filters") => STATE.with(|x| {
            let mut x = x.borrow_mut();
            x.filters = !x.filters;
        }),
        (_, "sw-clear") => STATE.with(|x| {
            let mut x = x.borrow_mut();
            *x = State { filters: true, open: x.open.clone(), ..State::default() };
        }),
        ("sw-list", "link") => {
            let v = data(app);
            let all = lines(&v, &state());
            match all.get(row.max(0) as usize) {
                Some(Line::Group(g)) => {
                    let k = key(g);
                    let open = is_open(g, &state());
                    STATE.with(|x| x.borrow_mut().open = if open { String::new() } else { k });
                }
                Some(Line::Use(u)) if item == 0 => return app.open_server_by_id(s(u, "serverId").into_owned(), String::new()),
                Some(Line::Use(u)) => {
                    let stack = s(u, "stack").into_owned();
                    app.choose_section(crate::Section::Stacks);
                    if let Some(ui) = app.ui.upgrade() {
                        slint::ComponentHandle::global::<crate::AppState>(&ui).set_list_filter(stack.into());
                    }
                }
                None => {}
            }
        }
        _ => return,
    }
    app.render();
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    if sid == "sw-more" && id == "row-2" {
        STATE.with(|x| x.borrow_mut().ecosystem = i.clamp(0, ECOSYSTEMS.len() as i32) as usize);
        app.render();
    }
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    STATE.with(|x| {
        let mut x = x.borrow_mut();
        let t = text.to_string();
        match (sid, row) {
            ("sw-filter", 0) => x.q = t,
            ("sw-more", 0) => x.name = t,
            ("sw-more", 1) => x.version = t,
            ("sw-more", 3) => x.license = t,
            _ => {}
        }
    });
    app.render();
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static SOFTWARE: Spec = Spec {
    slug: "software",
    crumb: "Security & Access › Software",
    title: "Software",
    description: "Every package on your Servers and in the images they run, from the SBOMs vulnerability scans keep. Find which Servers and Stacks run a package or version.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/vulnerabilities/software",
        query: &[("limit", "1000")],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Package", 280.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No software indexed yet.",
        body: None,
        chart: None,
        demo,
    }],
    web: "/#Software",
    live: "api:/vulnerabilities/software",
    hint: "A package opens to where it runs · a Server opens its page",
};

/// The web harness's inventory.
fn demo() -> Value {
    let place = |id: &str, server: &str, kind: &str, resource: &str, stack: &str| {
        let mut u = json!({"serverId": id, "serverName": server, "kind": kind, "resource": resource});
        if !stack.is_empty() {
            u["stackId"] = json!(format!("s-{stack}"));
            u["stack"] = json!(stack);
        }
        u
    };
    let group = |name: &str, version: &str, eco: &str, license: &str, uses: Vec<Value>| {
        let mut servers: Vec<String> = uses.iter().map(|u| s(u, "serverId").into_owned()).collect();
        servers.dedup();
        let mut stacks: Vec<String> = uses.iter().map(|u| s(u, "stack").into_owned()).filter(|x| !x.is_empty()).collect();
        stacks.dedup();
        json!({"name": name, "version": version, "ecosystem": eco, "purl": format!("pkg:{eco}/{name}@{version}"), "licenses": [license],
               "servers": servers.len(), "stacks": stacks.len(), "uses": uses})
    };
    let host1 = || place("e1", "nas-01", "host", "server packages", "");
    let items = vec![
        group("openssl", "3.0.13-1~deb12u1", "deb", "Apache-2.0", vec![host1(), place("e2", "media-02", "container", "jellyfin", "media")]),
        group("openssh-server", "1:9.2p1-2", "deb", "BSD-2-Clause", vec![host1()]),
        group("zlib1g", "1:1.2.13.dfsg-1", "deb", "Zlib", vec![host1(), place("e1", "nas-01", "container", "backup-job", "")]),
        group("golang.org/x/net", "0.15.0", "golang", "BSD-3-Clause", vec![place("e2", "media-02", "container", "jellyfin", "media")]),
        group("golang.org/x/crypto", "0.21.0", "golang", "BSD-3-Clause", vec![place("e2", "media-02", "container", "sonarr", "media")]),
        group("musl", "1.2.4_git20230717-r4", "apk", "MIT", vec![place("e2", "media-02", "container", "sonarr", "media")]),
        group("curl", "7.88.1-10+deb12u5", "deb", "curl", vec![host1(), place("e2", "media-02", "host", "server packages", "")]),
        group("express", "4.19.2", "npm", "MIT", vec![place("e2", "media-02", "container", "overseerr", "media")]),
    ];
    json!([{"items": items, "total": 8, "servers": 2, "indexed": super::oncall::stamp(super::now() - 5400)}])
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn filters_as_the_web() {
        assert!(version_matches("3.0.13", "3.0"));
        assert!(version_matches("3.0.13", "3.0.*"));
        assert!(version_matches("3.0.13", ">=3.0.10"));
        assert!(!version_matches("3.0.9", ">=3.0.10"));
        let f = State { q: "pkg:deb".into(), ecosystem: 1, ..State::default() };
        let items = demo()[0]["items"].clone();
        assert_eq!(list(&items, "").len(), 0);
        let shown = items.as_array().unwrap().iter().filter(|g| matches(g, &f)).count();
        assert_eq!(shown, 4);
        let q = search_query(&State { name: "openssl".into(), version: ">=3.0".into(), ..State::default() });
        assert_eq!(q, "in:software name:openssl version:>=3.0");
        assert_eq!(where_label(&json!({"kind": "image", "resource": "nginx:1.27"})), "Image nginx:1.27");
    }
}
