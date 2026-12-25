//! The Marketplace's Discover and lists as the web's (Marketplace.tsx):
//! the rail of sections, categories under Core's headings and trust; the
//! spotlight, Browse by Category and shelves of plugin cards; a list's
//! sort and its Has a Page / Flow Nodes filters; Core add-ons below.
//! Catalogs and Core Add-Ons keep the catalog page's cards
//! (marketplace.rs), under the same rail.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::Value;
use slint::{ComponentHandle, Image, Model, ModelRc, SharedString, VecModel};

use super::catalog::{list, s};
use crate::nav::{area_by_id, icon, AREAS, AREA_IDS};
use crate::{on_ui, App, AppState, MetaPart, MkAccess, MkCard, MkFact, MkGroup, MkRail, MkRow, MkShelf};

/// What the rail has chosen.
#[derive(Clone, Debug, PartialEq, Default)]
pub enum View {
    #[default]
    Discover,
    Installed,
    Updates,
    Catalogs,
    Addons,
    Category(String),
    Tier(String),
}

#[derive(Default)]
struct State {
    view: View,
    /// 0 Category, 1 Name, 2 Trust (the web's default is Name).
    sort: i32,
    /// Has a Page, Flow Nodes.
    kinds: [bool; 2],
    market: Value,
    addons: Value,
    /// The cards shown, by id, for clicks.
    shown: Vec<Entry>,
    /// The shelves' categories, for See All.
    shelves: Vec<String>,
    /// The plugin whose page is open, by id.
    detail: Option<String>,
    /// Appears In's choices on that page, by area id.
    areas: Vec<String>,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State { sort: 1, ..Default::default() });
    /// A plugin's or Core add-on's page ("addon:<id>") to open once the
    /// Marketplace has read its list: another page's Open In Marketplace.
    static PENDING: RefCell<Option<String>> = const { RefCell::new(None) };
}

/// Opens a plugin's (or "addon:<id>") page the next time the Marketplace
/// draws.
pub fn open_later(id: &str) {
    PENDING.with(|p| *p.borrow_mut() = Some(id.to_string()));
}

/// A plugin on offer, installed, or both.
#[derive(Clone, Debug, Default)]
pub struct Entry {
    pub offer: Value,
    pub installed: Value,
    pub manifest: Value,
    pub update: bool,
}

fn yes(v: &Value, key: &str) -> bool {
    v[key].as_bool() == Some(true)
}

/// Joins offers with installed plugins, as the web's entries.
pub fn entries(market: &Value) -> Vec<Entry> {
    let mut out: Vec<Entry> =
        list(market, "offers").iter().map(|o| Entry { offer: o.clone(), installed: Value::Null, manifest: o["manifest"].clone(), update: false }).collect();
    for i in list(market, "installed") {
        let id = s(i, "id");
        match out.iter_mut().find(|e| s(&e.manifest, "id") == id) {
            Some(e) => {
                e.update = compare_versions(&s(&e.manifest, "version"), &s(i, "version")) > 0;
                e.installed = i.clone();
            }
            None => out.push(Entry { offer: Value::Null, installed: i.clone(), manifest: i["manifest"].clone(), update: false }),
        }
    }
    out
}

/// -1, 0 or 1 as a is older than, the same as or newer than b.
pub fn compare_versions(a: &str, b: &str) -> i32 {
    let p = |x: &str| x.split('.').map(|n| n.parse::<i64>().unwrap_or(0)).collect::<Vec<_>>();
    let (pa, pb) = (p(a), p(b));
    for i in 0..3 {
        let (x, y) = (pa.get(i).copied().unwrap_or(0), pb.get(i).copied().unwrap_or(0));
        if x != y {
            return if x < y { -1 } else { 1 };
        }
    }
    0
}

const TIERS: [(&str, &str, &str, &str); 4] = [
    ("official", "Official", "badge-check", "Published and signed by the WeManageIt project in its official catalog."),
    ("private", "Private catalog", "lock", "From a signed catalog your organization runs."),
    ("community", "Community", "users", "From a signed catalog you added; not reviewed by the WeManageIt project."),
    ("local", "Uploaded", "file-up", "Installed from a bundle file an administrator uploaded."),
];

fn tier_of(e: &Entry) -> String {
    let t = if e.installed.is_object() { s(&e.installed, "tier") } else { s(&e.offer, "tier") };
    if t.is_empty() {
        "community".into()
    } else {
        t.into_owned()
    }
}

fn tier_label(t: &str) -> String {
    TIERS.iter().find(|x| x.0 == t).map_or(t.to_string(), |x| x.1.to_string())
}

fn tier_order(t: &str) -> usize {
    ["official", "private", "community", "local"].iter().position(|x| *x == t).unwrap_or(4)
}

/// The category a plugin is listed under (the web's shelfOf).
pub fn shelf_of(category: &str, cats: &[Value]) -> String {
    match cats.iter().find(|c| s(c, "id") == category) {
        None => "other".into(),
        Some(c) if yes(c, "deprecated") && !s(c, "replacement").is_empty() => s(c, "replacement").into_owned(),
        Some(c) => s(c, "id").into_owned(),
    }
}

fn category_label(id: &str, cats: &[Value]) -> String {
    let shelf = shelf_of(id, cats);
    cats.iter().find(|c| s(c, "id") == shelf).map_or("Other".into(), |c| s(c, "label").into_owned())
}

/// Categories with plugins under their headings, Other last under none
/// (the web's railGroups): (heading, [(category, count)]).
pub fn rail_groups(entries: &[Entry], cats: &[Value]) -> Vec<(String, Vec<(Value, usize)>)> {
    let count = |id: &str| entries.iter().filter(|e| shelf_of(&s(&e.manifest, "category"), cats) == id).count();
    let mut out: Vec<(String, Vec<(Value, usize)>)> = vec![];
    for c in cats {
        let n = count(&s(c, "id"));
        if yes(c, "deprecated") || n == 0 || s(c, "id") == "other" {
            continue;
        }
        let heading = s(c, "group").into_owned();
        match out.iter_mut().find(|g| g.0 == heading) {
            Some(g) => g.1.push((c.clone(), n)),
            None => out.push((heading, vec![(c.clone(), n)])),
        }
    }
    if let Some(other) = cats.iter().find(|c| s(c, "id") == "other") {
        let n = count("other");
        if n > 0 {
            out.push((String::new(), vec![(other.clone(), n)]));
        }
    }
    out
}

/// What a plugin adds where people look (the web's kindOf).
fn kind_of(m: &Value) -> usize {
    if m["page"].is_object() {
        0
    } else if list(m, "nodes").is_empty() {
        2
    } else {
        1
    }
}

/// Every word of the query is in what a plugin is called, says or adds.
fn matches(e: &Entry, q: &str, cats: &[Value]) -> bool {
    let m = &e.manifest;
    let mut text = vec![s(m, "name").into_owned(), s(m, "publisher").into_owned(), s(m, "summary").into_owned(), s(m, "description").into_owned()];
    text.extend(list(m, "keywords").iter().filter_map(|k| k.as_str()).map(String::from));
    text.push(category_label(&s(m, "category"), cats));
    text.extend(list(m, "nodes").iter().map(|n| s(n, "title").into_owned()));
    if let Some(h) = m["handlers"].as_object() {
        text.extend(h.values().map(|x| s(x, "label").into_owned()));
    }
    text.extend(
        m.pointer("/page/tabs").and_then(|t| t.as_array()).map(|t| t.iter().map(|x| s(x, "label").into_owned()).collect::<Vec<_>>()).unwrap_or_default(),
    );
    let all = text.join(" ").to_lowercase();
    q.to_lowercase().split_whitespace().all(|w| all.contains(w))
}

fn writes(m: &Value) -> usize {
    m["handlers"].as_object().map_or(0, |h| h.values().filter(|x| s(x, "mode") != "read").count())
}

fn plural(n: usize, one: &str) -> String {
    format!("{n} {one}{}", if n == 1 { "" } else { "s" })
}

/// What a plugin contributes, as the web's adds (tabs, actions).
fn adds(m: &Value) -> Vec<String> {
    let mut out = vec![];
    if m["page"].is_object() {
        out.push(plural(m.pointer("/page/tabs").and_then(|t| t.as_array()).map_or(0, |t| t.len()), "tab"));
    }
    let w = writes(m);
    if w > 0 {
        out.push(plural(w, "action"));
    }
    out
}

/// Where a plugin lands: its area, else its page under Integrations.
fn lands(e: &Entry) -> String {
    let area = if e.installed.is_object() { s(&e.installed, "area") } else { s(&e.manifest, "area") };
    if !area.is_empty() && area != "integrations" {
        return format!("Appears in {}", AREAS[area_by_id(&area)].name);
    }
    match e.manifest.pointer("/page/title").and_then(|t| t.as_str()) {
        Some(t) => format!("Integrations › {t}"),
        None => "Flow Nodes Only".into(),
    }
}

/// A plugin's tile until catalogs carry icons (the web's monogram).
pub fn monogram(name: &str) -> String {
    let words: Vec<&str> = name.split_whitespace().collect();
    let m: String = if words.len() > 1 { words[0].chars().take(1).chain(words[1].chars().take(1)).collect() } else { name.chars().take(2).collect() };
    m.to_uppercase()
}

/// A Lucide icon the plugin names (lucide:<name>) that the app has.
fn plugin_icon(m: &Value) -> Image {
    let name = s(m, "icon");
    match name.strip_prefix("lucide:").and_then(|n| crate::nav::ICON_NAMES.iter().find(|x| **x == n)) {
        Some(n) => icon(n),
        None => Image::default(),
    }
}

/// Each category's icon on Browse by Category (categoryIcons.ts).
fn category_icon(id: &str) -> &'static str {
    match id {
        "cloud" => "cloud",
        "storage" => "hard-drive",
        "dns" => "network",
        "monitoring" => "activity",
        "devops" => "git-branch",
        "security" => "shield",
        "identity" => "key-round",
        "notifications" => "message-square",
        "mail" => "mail",
        "support" => "life-buoy",
        "events" => "calendar-days",
        "billing" => "credit-card",
        "crm" => "briefcase",
        "marketing" => "megaphone",
        "commerce" => "shopping-cart",
        "forms" => "clipboard-list",
        "productivity" => "list-checks",
        "content" => "file-text",
        "data" => "database",
        "utilities" => "wrench",
        _ => "puzzle",
    }
}

/// Why the catalog retired a plugin (no longer offered, such as "Built into
/// Core"), or None while it is offered. Core lists a retired plugin only
/// while it is installed; it can be updated, not installed anew.
pub(crate) fn retired_plugin(e: &Entry) -> Option<String> {
    let r = s(&e.offer, "retired");
    (!r.is_empty()).then(|| r.into_owned())
}

/// The warning on a retired plugin's page, worded as the web's.
fn retired_text(reason: &str, installed: bool, note: &str) -> String {
    let mut out = format!("Retired: {reason}. It can no longer be installed.");
    if installed {
        out.push_str(" This installation keeps working until you uninstall it.");
    }
    if !note.is_empty() {
        out.push(' ');
        out.push_str(note);
    }
    out
}

/// Whether a plugin can be installed or updated from its offer (the web's
/// canInstall): a retired one only when it is installed.
fn can_install(e: &Entry) -> bool {
    e.offer.is_object() && (retired_plugin(e).is_none() || e.installed.is_object())
}

fn card(e: &Entry) -> MkCard {
    let m = &e.manifest;
    let tier = tier_of(e);
    let tier_icon = TIERS.iter().find(|x| x.0 == tier).map_or("users", |x| x.2);
    let (state, tone) = if e.update {
        (format!("Update to {}", s(m, "version")), 2)
    } else if let Some(r) = retired_plugin(e) {
        // Warning tone, as an update's.
        (format!("Retired: {r}"), 2)
    } else if e.installed.is_object() {
        ("Installed".into(), 1)
    } else {
        (String::new(), 0)
    };
    MkCard {
        id: s(m, "id").as_ref().into(),
        mono: monogram(&s(m, "name")).into(),
        icon: plugin_icon(m),
        name: s(m, "name").as_ref().into(),
        trust: tier_label(&tier).into(),
        trust_icon: icon(tier_icon),
        trust_tone: if tier == "official" { 1 } else { 0 },
        publisher: s(m, "publisher").as_ref().into(),
        version: s(m, "version").as_ref().into(),
        summary: s(m, "summary").as_ref().into(),
        lands: lands(e).into(),
        adds: adds(m).join(" · ").into(),
        state: state.into(),
        state_tone: tone,
        update: if e.update { format!("Update to {}", s(m, "version")).into() } else { SharedString::new() },
        ..Default::default()
    }
}

/// A Core add-on's card, as the web's AddonCard.
fn addon_card(a: &Value) -> MkCard {
    let (state, tone) = match s(a, "status").as_ref() {
        "not-installed" => ("Not installed", 0),
        "pending" => ("Waiting for approval", 2),
        "installing" => ("Installing", 2),
        "running" => ("Running", 1),
        "unhealthy" => ("Unhealthy", 3),
        _ => ("Installed", 0),
    };
    let integration = match s(&a["integration"], "state").as_ref() {
        "available" => "Used by Core today",
        "partial" => "Partly used by Core · more planned",
        "planned" => "Core integration planned",
        _ => "Not used by Core",
    };
    // A retired add-on (no longer offered) says so instead, with its reason.
    let adds = match retired(a) {
        Some(r) => format!("Retired: {r}"),
        None => integration.to_string(),
    };
    let f = &a["footprint"];
    MkCard {
        id: format!("addon:{}", s(a, "id")).into(),
        icon: icon("boxes"),
        name: s(a, "name").as_ref().into(),
        trust: "Core add-on".into(),
        trust_icon: icon("boxes"),
        trust_tone: if matches!(s(&a["integration"], "state").as_ref(), "available" | "partial") { 1 } else { 0 },
        publisher: if yes(a, "heavy") { "Heavy · opt-in".into() } else { SharedString::new() },
        summary: if s(a, "improves").is_empty() { s(a, "summary") } else { s(a, "improves") }.as_ref().into(),
        lands: format!("RAM {} · {}", s(f, "memory"), s(f, "cpu")).into(),
        adds: adds.into(),
        state: state.into(),
        state_tone: tone,
        addon: true,
        ..Default::default()
    }
}

/// Why an add-on is retired (no longer offered, such as "Built into Core"),
/// or None while it is offered. Core lists a retired one only while it has
/// installations; it cannot be installed again.
pub(crate) fn retired(a: &Value) -> Option<String> {
    let r = s(a, "retired");
    (!r.is_empty()).then(|| r.into_owned())
}

/// The add-ons a search matches (the web's matchesAddon, by its words).
fn addon_matches(a: &Value, q: &str) -> bool {
    let all = [s(a, "name"), s(a, "summary"), s(a, "improves"), s(a, "category")].join(" ").to_lowercase();
    q.to_lowercase().split_whitespace().all(|w| all.contains(w))
}

fn category_card(c: &Value, n: usize) -> MkCard {
    MkCard {
        id: format!("category:{}", s(c, "id")).into(),
        icon: icon(category_icon(&s(c, "id"))),
        name: s(c, "label").as_ref().into(),
        publisher: plural(n, "plugin").into(),
        summary: s(c, "definition").as_ref().into(),
        category: true,
        ..Default::default()
    }
}

/// Cards three to a row.
fn rows(cards: Vec<MkCard>) -> ModelRc<MkRow> {
    let rows: Vec<MkRow> = cards
        .chunks(3)
        .map(|c| MkRow {
            n: c.len() as i32,
            a: c[0].clone(),
            b: c.get(1).cloned().unwrap_or_default(),
            c: c.get(2).cloned().unwrap_or_default(),
            // Category rows share one height, as the web's grid.
            min_height: if c[0].category { 156.0 } else { 158.0 },
        })
        .collect();
    ModelRc::new(VecModel::from(rows))
}

fn shelf(title: &str, more: &str, cards: Vec<MkCard>) -> MkShelf {
    MkShelf { title: title.into(), more: more.into(), rows: rows(cards) }
}

/// Discover's shelves: a shelf per category with two or more, one for the
/// rest; with no larger category, one shelf (the web's shelves).
fn shelves(entries: &[Entry], cats: &[Value]) -> Vec<(Option<String>, String, Vec<Entry>)> {
    let groups: Vec<(String, String, Vec<Entry>)> = cats
        .iter()
        .map(|c| {
            let id = s(c, "id").into_owned();
            let es: Vec<Entry> = entries.iter().filter(|e| shelf_of(&s(&e.manifest, "category"), cats) == id).cloned().collect();
            (id, s(c, "label").into_owned(), es)
        })
        .filter(|g| !g.2.is_empty())
        .collect();
    let big: Vec<_> = groups.iter().filter(|g| g.2.len() > 1).cloned().collect();
    let rest: Vec<Entry> = groups.iter().filter(|g| g.2.len() == 1).flat_map(|g| g.2.clone()).collect();
    if big.is_empty() {
        return vec![(None, "All plugins".into(), entries.to_vec())];
    }
    let mut out: Vec<_> = big.into_iter().map(|(id, label, es)| (Some(id), label, es)).collect();
    if !rest.is_empty() {
        out.push((None, "More Plugins".into(), rest));
    }
    out
}

fn rail(st: &State, entries: &[Entry], cats: &[Value]) -> Vec<MkRail> {
    let item = |v: View, label: &str, icon_name: &'static str, n: usize| MkRail {
        label: label.into(),
        count: if n > 0 { n.to_string().into() } else { SharedString::new() },
        icon: if icon_name.is_empty() { Image::default() } else { icon(icon_name) },
        heading: false,
        current: st.view == v,
    };
    let heading = |label: &str| MkRail { label: label.into(), heading: true, ..Default::default() };
    let mut out = vec![
        item(View::Discover, "Discover", "compass", 0),
        item(View::Installed, "Installed", "package-check", entries.iter().filter(|e| e.installed.is_object()).count()),
        item(View::Updates, "Updates", "refresh-cw", entries.iter().filter(|e| e.update).count()),
        item(View::Catalogs, "Catalogs", "book-marked", list(&st.market, "catalogs").len()),
        heading("WeManageIt Core"),
        item(View::Addons, "Core Add-Ons", "boxes", list(&st.addons, "addons").len()),
    ];
    for (h, items) in rail_groups(entries, cats) {
        if !h.is_empty() {
            out.push(heading(&h));
        } else {
            // Other, alone, under a gap as the web's.
            out.push(heading(""));
        }
        for (c, n) in items {
            out.push(item(View::Category(s(&c, "id").into_owned()), &s(&c, "label"), "", n));
        }
    }
    let present: Vec<_> = TIERS.iter().filter(|t| entries.iter().any(|e| tier_of(e) == t.0)).collect();
    if !present.is_empty() {
        out.push(heading("Trust"));
        for t in present {
            out.push(item(View::Tier(t.0.into()), t.1, t.2, entries.iter().filter(|e| tier_of(e) == t.0).count()));
        }
    }
    out
}

/// The rail's views in its order, for clicks.
fn rail_views(st: &State, entries: &[Entry], cats: &[Value]) -> Vec<Option<View>> {
    let mut out = vec![Some(View::Discover), Some(View::Installed), Some(View::Updates), Some(View::Catalogs), None, Some(View::Addons)];
    for (_, items) in rail_groups(entries, cats) {
        out.push(None);
        out.extend(items.into_iter().map(|(c, _)| Some(View::Category(s(&c, "id").into_owned()))));
    }
    let present: Vec<_> = TIERS.iter().filter(|t| entries.iter().any(|e| tier_of(e) == t.0)).collect();
    if !present.is_empty() {
        out.push(None);
        out.extend(present.into_iter().map(|t| Some(View::Tier(t.0.into()))));
    }
    let _ = st;
    out
}

/// Draws the Marketplace from what was read: the rail always, and the body
/// for every view but Catalogs and Core Add-Ons.
fn paint(st: &AppState, state: &mut State) {
    let cats = list(&state.market, "categories").to_vec();
    let all = entries(&state.market);
    st.set_mk_rail(ModelRc::new(VecModel::from(rail(state, &all, &cats))));
    st.set_mk_addons_icon(icon("boxes"));
    let body = state.view != View::Catalogs;
    st.set_mk_on(body);
    st.set_mk_spot_on(false);
    st.set_mk_title(SharedString::new());
    st.set_mk_empty_title(SharedString::new());
    st.set_mk_chips(false);
    st.set_mk_addons_note(false);
    st.set_mk_shelves(ModelRc::default());
    st.set_mk_addons(ModelRc::default());
    state.shown.clear();
    state.shelves.clear();
    if !body {
        return;
    }
    let query = st.get_list_filter().trim().to_string();
    // Core add-ons apart from plugins: on Discover below the shelves, on
    // their own view, and in search results when they match.
    let addons: Vec<MkCard> = list(&state.addons, "addons").iter().filter(|a| query.is_empty() || addon_matches(a, &query)).map(addon_card).collect();
    let addon_shelf = |cards: Vec<MkCard>| ModelRc::new(VecModel::from(if cards.is_empty() { vec![] } else { vec![shelf("", "", cards)] }));
    if state.view == View::Addons {
        st.set_mk_addons_note(true);
        st.set_mk_addons(addon_shelf(addons));
        return;
    }
    // Discover: the spotlight, Browse by Category and the shelves.
    if state.view == View::Discover && query.is_empty() {
        // A retired plugin is never the spotlight.
        let offered: Vec<&Entry> = all.iter().filter(|e| retired_plugin(e).is_none()).collect();
        let lead = offered
            .iter()
            .find(|e| s(&e.manifest, "id") == "wemanageit.mailcow")
            .or_else(|| offered.iter().find(|e| e.manifest["page"].is_object() && tier_of(e) == "official"))
            .or(offered.first())
            .map(|e| (*e).clone());
        let Some(lead) = lead else {
            st.set_mk_empty_title("No Plugins Yet".into());
            st.set_mk_empty_text("Official plugins appear once the WeManageIt catalog has been read. Open catalogs to refresh it or see why it failed, add other catalogs, or upload a plugin bundle.".into());
            return;
        };
        let mut spot = card(&lead);
        spot.summary =
            if s(&lead.manifest, "description").is_empty() { s(&lead.manifest, "summary") } else { s(&lead.manifest, "description") }.as_ref().into();
        let page = lead.manifest.pointer("/page/title").and_then(|t| t.as_str()).map(String::from);
        // The primary button: Open the page, or review an install or update.
        spot.lands = match (&page, lead.installed.is_object() && !lead.update) {
            (Some(t), true) => format!("Open {t}"),
            (None, true) => "Details".into(),
            _ if lead.update => "Review Update".into(),
            _ => "Review & Install".into(),
        }
        .into();
        st.set_mk_spot(spot);
        st.set_mk_spot_lands(
            match (&page, lead.manifest.pointer("/page/tabs").and_then(|t| t.as_array()).map_or(0, |t| t.len())) {
                (Some(t), n) if n > 0 => format!("Lands in Integrations › {t}, with {}.", plural(n, "tab")),
                _ => "No page of its own; its handlers run where WeManageIt calls them.".into(),
            }
            .into(),
        );
        st.set_mk_spot_on(true);
        state.shown.push(lead);
        let mut shelves_out = vec![];
        let browse: Vec<MkCard> = rail_groups(&all, &cats).into_iter().flat_map(|g| g.1).map(|(c, n)| category_card(&c, n)).collect();
        if browse.len() >= 2 {
            shelves_out.push(shelf("Browse by Category", "", browse));
            state.shelves.push(String::new());
        }
        for (id, label, es) in shelves(&all, &cats) {
            let more = match &id {
                Some(_) if es.len() > 3 => format!("See All {}", es.len()),
                _ => String::new(),
            };
            let shown: Vec<Entry> = if id.is_some() { es.iter().take(3).cloned().collect() } else { es.clone() };
            shelves_out.push(shelf(&label, &more, shown.iter().map(card).collect()));
            state.shelves.push(id.unwrap_or_default());
            state.shown.extend(shown);
        }
        st.set_mk_shelves(ModelRc::new(VecModel::from(shelves_out)));
        st.set_mk_addons_note(true);
        st.set_mk_addons(addon_shelf(addons));
        return;
    }
    // A list: the view's plugins, searched, filtered and sorted.
    let base: Vec<Entry> = match &state.view {
        View::Category(id) => all.iter().filter(|e| shelf_of(&s(&e.manifest, "category"), &cats) == *id).cloned().collect(),
        View::Tier(t) => all.iter().filter(|e| tier_of(e) == *t).cloned().collect(),
        View::Installed => all.iter().filter(|e| e.installed.is_object()).cloned().collect(),
        View::Updates => all.iter().filter(|e| e.update).cloned().collect(),
        _ => all.clone(),
    };
    let found: Vec<Entry> = if query.is_empty() { base } else { base.into_iter().filter(|e| matches(e, &query, &cats)).collect() };
    let category = matches!(state.view, View::Category(_));
    let mut shown: Vec<Entry> = if category && (state.kinds[0] || state.kinds[1]) {
        found.into_iter().filter(|e| matches!(kind_of(&e.manifest), k if k < 2 && state.kinds[k])).collect()
    } else {
        found
    };
    let order = |e: &Entry| cats.iter().position(|c| s(c, "id") == shelf_of(&s(&e.manifest, "category"), &cats)).unwrap_or(cats.len());
    shown.sort_by(|a, b| {
        let first = match state.sort {
            2 => tier_order(&tier_of(a)).cmp(&tier_order(&tier_of(b))),
            0 => order(a).cmp(&order(b)),
            _ => std::cmp::Ordering::Equal,
        };
        first.then_with(|| s(&a.manifest, "name").to_lowercase().cmp(&s(&b.manifest, "name").to_lowercase()))
    });
    if query.is_empty() && shown.is_empty() && matches!(state.view, View::Installed | View::Updates) {
        let (t, x) = if state.view == View::Installed {
            ("No Plugins Installed", "Plugins you install appear here and as their own pages in Integrations.")
        } else {
            ("Everything is up to date", "Newer versions of installed plugins appear here. Each update is reviewed again before it installs.")
        };
        st.set_mk_empty_title(t.into());
        st.set_mk_empty_text(x.into());
        return;
    }
    let title = match &state.view {
        View::Category(id) => category_label(id, &cats),
        View::Tier(t) => tier_label(t),
        View::Installed => "Installed".into(),
        View::Updates => "Updates".into(),
        _ if !query.is_empty() => "Search results".into(),
        _ => "All plugins".into(),
    };
    let detail = match &state.view {
        View::Tier(t) => TIERS.iter().find(|x| x.0 == t).map(|x| x.3.to_string()),
        View::Category(id) if query.is_empty() => cats.iter().find(|c| s(c, "id") == *id).map(|c| s(c, "definition").into_owned()),
        _ => None,
    };
    let n = shown.len();
    let mut sub = if query.is_empty() { plural(n, "plugin") } else { format!("{n} {} “{query}”", if n == 1 { "plugin matches" } else { "plugins match" }) };
    if let Some(d) = detail.filter(|d| !d.is_empty()) {
        sub = format!("{sub} · {d}");
    }
    st.set_mk_title(title.into());
    st.set_mk_sub(sub.into());
    st.set_mk_sorting(true);
    st.set_mk_sort(state.sort);
    st.set_mk_chips(category);
    st.set_mk_kind_page(state.kinds[0]);
    st.set_mk_kind_nodes(state.kinds[1]);
    if shown.is_empty() {
        st.set_mk_empty_title("No Plugins Match".into());
        st.set_mk_empty_text("Try a product name, a category such as “DNS”, or something a plugin does, such as “mailbox”.".into());
    } else {
        st.set_mk_shelves(ModelRc::new(VecModel::from(vec![shelf("", "", shown.iter().map(card).collect())])));
        state.shelves.push(String::new());
    }
    // Core add-ons that match a search show below, as the web's.
    if !query.is_empty() && !addons.is_empty() {
        st.set_mk_addons_note(true);
        st.set_mk_addons(addon_shelf(addons));
    }
    state.shown = shown;
}

/// The catalog page's marketplace tabs: keeps what was read and draws.
/// False for Catalogs and Core Add-Ons, which keep the catalog page's
/// cards under the rail.
pub fn draw(st: &AppState, p: &super::catalog::Page) -> bool {
    STATE.with(|cell| {
        let mut state = cell.borrow_mut();
        match p.tab {
            0 => {
                if let Some(v) = p.items.first() {
                    state.market = v.clone();
                }
                if state.view == View::Catalogs {
                    state.view = View::Discover;
                }
            }
            2 => state.view = View::Catalogs,
            3 => {
                state.view = View::Addons;
                state.addons = serde_json::json!({ "addons": p.items.clone() });
            }
            _ => {}
        }
        // Core add-ons are read once beside the plugins.
        if p.tab == 0 {
            ask_addons();
            if let Some(id) = PENDING.with(|x| x.borrow_mut().take()) {
                state.detail = Some(id);
                st.set_mk_detail_tab(0);
            }
        }
        // A plugin's page stays open while the Marketplace reads again.
        if p.tab == 0 && state.detail.is_some() {
            paint_detail(st, &mut state);
            return true;
        }
        paint(st, &mut state);
        p.tab == 0
    })
}

/// Reads Core's add-ons (GET /api/addons; in `--demo` the sample ones)
/// and draws again.
fn ask_addons() {
    on_ui(|app, _| {
        let store = |v: Value| {
            on_ui(move |_, ui| {
                STATE.with(|cell| cell.borrow_mut().addons = v);
                redraw(&ui.global::<AppState>());
            })
        };
        match app.client() {
            Some(client) => {
                app.rt.spawn(async move {
                    store(client.call("GET", "/api/addons", &[], None).await.unwrap_or(Value::Null));
                });
            }
            None => store(serde_json::json!({ "addons": (super::marketplace::MARKETPLACE.tabs[3].demo)() })),
        }
    });
}

/// Facts about a plugin, as the web's Facts panel.
fn facts(e: &Entry, cats: &[Value]) -> Vec<MkFact> {
    let m = &e.manifest;
    let i = &e.installed;
    let fact = |label: &str, value: String| MkFact { label: label.into(), value: if value.is_empty() { "—".into() } else { value.into() } };
    let from = if e.offer.is_object() { s(&e.offer, "sourceName") } else { s(i, "sourceName") };
    let version = if e.update {
        format!("{} installed · {} available", s(i, "version"), s(m, "version"))
    } else if i.is_object() {
        s(i, "version").into_owned()
    } else {
        s(m, "version").into_owned()
    };
    let installed = if i.is_object() {
        let by = s(i, "installedBy");
        let when = super::catalog::time(i, "installedAt", super::now(), "");
        if by.is_empty() {
            when
        } else {
            format!("by {by}, {when}")
        }
    } else {
        "No".into()
    };
    let digest = if e.offer.is_object() { s(&e.offer, "digest") } else { s(i, "digest") };
    vec![
        fact("Publisher", s(m, "publisher").into_owned()),
        fact("Trust", tier_label(&tier_of(e))),
        fact("From", from.into_owned()),
        fact("Category", category_label(&s(m, "category"), cats)),
        fact("Version", version),
        fact("Installed", installed),
        fact("License", s(m, "license").into_owned()),
        fact("Homepage", s(m, "homepage").into_owned()),
        fact("Manifest digest", format!("{}…", digest.chars().take(16).collect::<String>())),
    ]
}

/// What It Can Reach, as the web's AccessList.
fn access(e: &Entry) -> Vec<MkAccess> {
    let m = &e.manifest;
    let row = |title: &str, text: String, status: &str, tone: i32, items: Vec<String>| MkAccess {
        title: title.into(),
        text: text.into(),
        status: status.into(),
        tone,
        items: ModelRc::new(VecModel::from(items.into_iter().map(SharedString::from).collect::<Vec<_>>())),
    };
    let egress: Vec<String> = list(m, "egress").iter().filter_map(|x| x.as_str()).map(String::from).collect();
    let relays = egress.iter().any(|x| x.contains(" via "));
    let hosts: Vec<String> = egress.iter().map(|x| x.split(" via ").next().unwrap_or(x).split(" pin ").next().unwrap_or(x).to_string()).collect();
    let secrets: Vec<String> = m
        .pointer("/connection/fields")
        .and_then(|f| f.as_array())
        .into_iter()
        .flatten()
        .filter(|f| s(f, "type") == "secret")
        .map(|f| s(f, "label").into_owned())
        .collect();
    let w = writes(m);
    let ops: Vec<Value> = if e.offer.is_object() { list(&e.offer, "operations").to_vec() } else { list(&e.installed, "operations").to_vec() };
    let unavailable = ops.iter().any(|o| s(o, "access") == "unavailable");
    let mut out = vec![
        row(
            "Network",
            if hosts.is_empty() { "No network access".into() } else { format!("Only {}", hosts.join(", ")) },
            if relays {
                "Through a Server"
            } else if hosts.is_empty() {
                "None"
            } else {
                "Declared hosts"
            },
            if relays { 2 } else { 0 },
            vec![],
        ),
        row(
            "Secrets",
            if secrets.is_empty() {
                "It stores no secrets.".into()
            } else {
                format!("{}: encrypted in the vault, passed only to its own handlers, never shown in the browser.", secrets.join(", "))
            },
            if secrets.is_empty() { "None" } else { "Its own" },
            0,
            vec![],
        ),
        row(
            "Changes",
            if w > 0 {
                format!("{} can change things in the systems it reaches. Each is recorded in Activity.", plural(w, "action"))
            } else {
                "It only reads.".into()
            },
            if w > 0 { "Can change things" } else { "Read only" },
            if w > 0 { 2 } else { 1 },
            vec![],
        ),
    ];
    if ops.is_empty() {
        out.push(row("WeManageIt", "No access to WeManageIt's API, Servers, containers or other plugins.".into(), "None", 1, vec![]));
    } else {
        let items = ops
            .iter()
            .map(|o| {
                if s(o, "access") == "unavailable" {
                    format!("{} · Not offered by this WeManageIt", s(o, "name"))
                } else {
                    format!("{} · {} {}", s(o, "title"), s(o, "method"), s(o, "path"))
                }
            })
            .collect();
        out.push(row(
            "WeManageIt",
            format!(
                "It can call {} as the administrator using it, with that administrator's role. Nothing else in WeManageIt.",
                plural(ops.len(), "WeManageIt operation")
            ),
            if unavailable { "Cannot install" } else { "Acts as you" },
            if unavailable { 3 } else { 2 },
            items,
        ));
    }
    out.push(row("Sandbox", "Handlers run in Deno with no environment variables and read access to the plugin's own files only.".into(), "Always", 1, vec![]));
    out
}

/// What It Adds, as the web's AddsPanel: the page, actions and setup.
fn adds_groups(m: &Value) -> Vec<MkGroup> {
    let group = |title: String, meta: String, items: Vec<String>| MkGroup {
        title: title.into(),
        meta: meta.into(),
        items: ModelRc::new(VecModel::from(items.into_iter().map(SharedString::from).collect::<Vec<_>>())),
        marks: ModelRc::default(),
    };
    let mut out = vec![];
    if let Some(title) = m.pointer("/page/title").and_then(|t| t.as_str()) {
        let tabs: Vec<String> = m.pointer("/page/tabs").and_then(|t| t.as_array()).into_iter().flatten().map(|t| s(t, "label").into_owned()).collect();
        out.push(group(format!("Integrations › {title}"), format!("{} tabs", tabs.len()), tabs));
    }
    let mut actions: Vec<String> = m["handlers"]
        .as_object()
        .map(|h| {
            h.values()
                .filter(|x| s(x, "mode") != "read")
                .map(|x| if s(x, "label").is_empty() { s(x, "export").into_owned() } else { s(x, "label").into_owned() })
                .collect()
        })
        .unwrap_or_default();
    actions.sort();
    if !actions.is_empty() {
        out.push(group("Actions".into(), actions.len().to_string(), actions));
    }
    let fields: Vec<String> = m
        .pointer("/connection/fields")
        .and_then(|f| f.as_array())
        .into_iter()
        .flatten()
        .map(|f| format!("{}{}", s(f, "label"), if s(f, "type") == "secret" { " (secret)" } else { "" }))
        .collect();
    if !fields.is_empty() {
        let title = if m.pointer("/connection/multiple").and_then(|x| x.as_bool()) == Some(true) { "Each Connection Asks For" } else { "Setup Asks For" };
        out.push(group(title.into(), String::new(), fields));
    }
    out
}

/// A plugin's page in place of the list, as the web's PluginDetail.
fn paint_detail(st: &AppState, state: &mut State) {
    if state.detail.as_deref().is_some_and(|d| d.starts_with("addon:")) {
        return paint_addon(st, state);
    }
    st.set_mk_detail_addon(false);
    st.set_mk_facts_title("Facts".into());
    let cats = list(&state.market, "categories").to_vec();
    let Some(e) = state.detail.as_ref().and_then(|id| entries(&state.market).into_iter().find(|e| s(&e.manifest, "id") == *id)) else {
        state.detail = None;
        paint(st, state);
        return;
    };
    let m = &e.manifest;
    let name = s(m, "name").into_owned();
    st.set_mk_on(false);
    st.set_mk_rail(ModelRc::default());
    st.set_mk_detail_on(true);
    st.set_list_filter_off(true);
    st.set_list_crumbs(ModelRc::new(VecModel::from(vec![
        SharedString::from("Integrations"),
        SharedString::from("Marketplace"),
        SharedString::from(name.as_str()),
    ])));
    st.set_list_title(name.as_str().into());
    st.set_list_tag("Plugin".into());
    // The web's plain kind chip, no dot.
    st.set_list_tag_tone(5);
    let part = |text: String, tone: i32| MetaPart { text: text.into(), tone };
    // Official carries its icon, as the web's (Status level 6).
    let tier = tier_of(&e);
    let mut meta = if tier == "official" {
        vec![part(tier_label(&tier), 6), part(format!("· {} · v{}", s(m, "publisher"), s(m, "version")), -1)]
    } else {
        vec![part(format!("{} · {} · v{}", tier_label(&tier), s(m, "publisher"), s(m, "version")), -1)]
    };
    if e.update {
        meta.push(part(format!("· Update to {}", s(m, "version")), 1));
    } else if e.installed.is_object() {
        meta.push(part("·".into(), -1));
        meta.push(part("Installed".into(), 3));
    }
    let retired = retired_plugin(&e);
    if let Some(r) = &retired {
        meta.push(part("·".into(), -1));
        // Warning tone (1 is warn, 2 bad, 3 good).
        meta.push(part(format!("Retired: {r}"), 1));
    }
    st.set_list_meta(ModelRc::new(VecModel::from(meta)));
    // A retired plugin says so above its description, with what to do
    // instead (the web's warning).
    st.set_mk_detail_warn(retired.as_ref().map_or(String::new(), |r| retired_text(r, e.installed.is_object(), &s(&e.offer, "retiredNote"))).into());
    let page = m.pointer("/page/title").and_then(|t| t.as_str());
    let mut actions = vec![];
    if let (true, Some(t)) = (e.installed.is_object(), page) {
        actions.push(crate::pages::action("mkd-open", &format!("Open {t}"), !e.update, false));
    }
    if (!e.installed.is_object() || e.update) && can_install(&e) {
        actions.push(crate::pages::action("mkd-review", if e.update { "Review Update" } else { "Review & Install" }, true, false));
    }
    if e.installed.is_object() {
        actions.push(crate::pages::action("mkd-uninstall", "Uninstall", false, false));
    }
    st.set_list_header_actions(ModelRc::new(VecModel::from(actions)));
    st.set_mk_detail_text(if s(m, "description").is_empty() { s(m, "summary") } else { s(m, "description") }.as_ref().into());
    st.set_mk_detail_lands(
        match (page, m.pointer("/page/tabs").and_then(|t| t.as_array()).map_or(0, |t| t.len())) {
            (Some(t), n) if n > 0 => format!("Lands in Integrations › {t}, with {}.", plural(n, "tab")),
            _ => "No page of its own; its handlers run where WeManageIt calls them.".into(),
        }
        .into(),
    );
    st.set_mk_facts(ModelRc::new(VecModel::from(facts(&e, &cats))));
    st.set_mk_access(ModelRc::new(VecModel::from(access(&e))));
    st.set_mk_adds(ModelRc::new(VecModel::from(adds_groups(m))));
    // Appears In, for an installed plugin with a page (the web's AppearsIn).
    let i = &e.installed;
    let area_on = i.is_object() && i["manifest"]["page"].is_object();
    st.set_mk_area_on(area_on);
    if area_on {
        let integrations = "integrations";
        let suggested = if s(i, "suggestedArea").is_empty() { integrations.to_string() } else { s(i, "suggestedArea").into_owned() };
        let current = if s(i, "area").is_empty() { integrations.to_string() } else { s(i, "area").into_owned() };
        let mark = |id: &str| if id == suggested { " (Suggested by Plugin)" } else { "" };
        let mut ids = vec![];
        let mut labels = vec![];
        for (a, id) in AREAS.iter().zip(AREA_IDS.iter()) {
            if *id != integrations {
                ids.push(id.to_string());
                labels.push(SharedString::from(format!("{}{}", a.name, mark(id))));
            }
        }
        ids.push(integrations.into());
        labels.push(format!("Integrations Only{}", mark(integrations)).into());
        let at = ids.iter().position(|x| *x == current).unwrap_or(ids.len() - 1) as i32;
        let title = page.unwrap_or(&name);
        st.set_mk_area_intro(format!("Integrations lists every plugin. Choose another workspace area whose sidebar also lists {title} under Plugins.").into());
        st.set_mk_area_options(ModelRc::new(VecModel::from(labels)));
        // A choice being made stays while the page is read again.
        if st.get_mk_area_saved_index() != at || st.get_mk_area_options().row_count() != ids.len() {
            st.set_mk_area_index(at);
        }
        st.set_mk_area_saved_index(at);
        st.set_mk_area_hint(
            if s(i, "areaChosen").is_empty() {
                "Following the plugin's suggestion, also after it updates.".to_string()
            } else {
                format!(
                    "An administrator chose this. The plugin suggests {}.",
                    if suggested == integrations { "Integrations only".to_string() } else { AREAS[area_by_id(&suggested)].name.to_string() }
                )
            }
            .into(),
        );
        state.areas = ids;
    }
}

/// Opens a plugin's page.
/// The Core add-on open as a page.
fn addon_of(state: &State) -> Option<Value> {
    let id = state.detail.as_deref()?.strip_prefix("addon:")?;
    list(&state.addons, "addons").iter().find(|a| s(a, "id") == id).cloned()
}

/// A Core add-on's page, as the web's AddonDetail.
fn paint_addon(st: &AppState, state: &mut State) {
    let Some(a) = addon_of(state) else {
        // Not read yet: the page fills once the add-ons arrive.
        if state.addons.is_null() {
            return;
        }
        state.detail = None;
        paint(st, state);
        return;
    };
    let name = s(&a, "name").into_owned();
    let card = addon_card(&a);
    st.set_mk_on(false);
    st.set_mk_rail(ModelRc::default());
    st.set_mk_detail_on(true);
    st.set_mk_detail_addon(true);
    st.set_mk_area_on(false);
    st.set_list_filter_off(true);
    let crumbs = ["Integrations", "Marketplace", "Core Add-Ons", name.as_str()];
    st.set_list_crumbs(ModelRc::new(VecModel::from(crumbs.iter().map(|c| SharedString::from(*c)).collect::<Vec<_>>())));
    st.set_list_title(name.as_str().into());
    st.set_list_tag("Core add-on".into());
    st.set_list_tag_tone(0);
    let level = match card.state_tone {
        1 => 3,
        2 => 1,
        3 => 2,
        _ => 4,
    };
    let retired = retired(&a);
    let mut meta =
        vec![MetaPart { text: format!("v{} · {} ·", s(&a, "version"), s(&a, "license")).into(), tone: -1 }, MetaPart { text: card.state.clone(), tone: level }];
    if let Some(r) = &retired {
        meta.push(MetaPart { text: "·".into(), tone: -1 });
        // Warning tone, as the state's (1 is warn, 2 bad, 3 good).
        meta.push(MetaPart { text: format!("Retired: {r}").into(), tone: 1 });
    }
    st.set_list_meta(ModelRc::new(VecModel::from(meta)));
    let installs = list(&a, "installations");
    let mut actions = vec![];
    if retired.is_none() {
        actions.push(crate::pages::action("mkd-addon-install", if installs.is_empty() { "Install" } else { "Install on Another Server" }, true, false));
    }
    if !s(&a, "upstream").is_empty() {
        actions.push(crate::pages::action("mkd-upstream", "Upstream Project", false, false));
    }
    // Uninstalling (a retired add-on's way out) stays in the web view.
    if (retired.is_some() || matches!(s(&a, "id").as_ref(), "step-ca" | "openbao")) && !installs.is_empty() {
        actions.push(crate::pages::action("mkd-web", "Open in Web View", false, false));
    }
    st.set_list_header_actions(ModelRc::new(VecModel::from(actions)));
    st.set_mk_detail_text(s(&a, "summary").as_ref().into());
    st.set_mk_detail_improves(s(&a, "improves").as_ref().into());
    let f = &a["footprint"];
    st.set_mk_detail_warn(
        if let Some(r) = &retired {
            format!("Retired: {r}. It can no longer be installed. An installation keeps running until you uninstall it, and its data volume is kept.")
        } else if yes(&a, "heavy") {
            format!("Heavy and opt-in: {} of memory{}", s(f, "memory"), if s(f, "note").is_empty() { String::new() } else { format!(". {}", s(f, "note")) })
        } else {
            String::new()
        }
        .into(),
    );
    st.set_mk_detail_def(s(&a, "definition").as_ref().into());
    st.set_mk_detail_images(ModelRc::new(VecModel::from(list(&a, "images").iter().filter_map(|i| i.as_str()).map(SharedString::from).collect::<Vec<_>>())));
    st.set_mk_facts_title("Footprint".into());
    let fact = |label: &str, value: String| MkFact { label: label.into(), value: if value.is_empty() { "—".into() } else { value.into() } };
    let mut facts = vec![fact("CPU", s(f, "cpu").into_owned()), fact("Memory", s(f, "memory").into_owned()), fact("Disk", s(f, "disk").into_owned())];
    if !s(f, "note").is_empty() {
        facts.push(fact("Note", s(f, "note").into_owned()));
    }
    for (label, key) in [("Version", "version"), ("License", "license"), ("Upstream", "upstream"), ("Source", "source")] {
        facts.push(fact(label, s(&a, key).into_owned()));
    }
    st.set_mk_facts(ModelRc::new(VecModel::from(facts)));
    st.set_mk_adds(ModelRc::new(VecModel::from(addon_groups(&a))));
}

/// A Core add-on's panels: Used By, Installations and Connect It.
fn addon_groups(a: &Value) -> Vec<MkGroup> {
    let group = |title: &str, meta: &str, items: Vec<String>| MkGroup {
        title: title.into(),
        meta: meta.into(),
        items: ModelRc::new(VecModel::from(items.into_iter().map(SharedString::from).collect::<Vec<_>>())),
        marks: ModelRc::default(),
    };
    let i = &a["integration"];
    let mut used = vec![s(i, "summary").into_owned()];
    let uses: Vec<String> = list(i, "usedBy").iter().map(|u| s(u, "feature").into_owned()).collect();
    let mut marks = vec![0];
    marks.extend(list(i, "usedBy").iter().map(|u| if s(u, "state") == "available" { 1 } else { 2 }));
    if uses.is_empty() {
        used.push("No Core feature uses it.".into());
    }
    used.extend(uses);
    if !s(i, "design").is_empty() {
        used.push(format!("Design: {}", s(i, "design")));
    }
    let mut first = group("Used By", &addon_card(a).adds, used);
    first.marks = ModelRc::new(VecModel::from(marks));
    let mut out = vec![first];
    let installs: Vec<String> = list(a, "installations")
        .iter()
        .map(|x| {
            let mut t = format!("{} · Stack {} · by {}", s(x, "environment"), s(x, "name"), s(x, "requestedBy"));
            let n = x["containers"].as_i64().unwrap_or(0);
            if n > 0 {
                t.push_str(&format!(" · {} of {n} containers running", x["running"].as_i64().unwrap_or(0)));
            }
            t.push_str(&format!(" · {}", addon_card(&serde_json::json!({ "status": s(x, "status") })).state));
            if !s(x, "detail").is_empty() {
                t.push_str(&format!("\n{}", s(x, "detail")));
            }
            t
        })
        .collect();
    out.push(group(
        "Installations",
        "",
        if installs.is_empty() {
            vec!["Not Installed. Installing deploys it as a Stack on a Server you choose. It appears in Stacks and its deployment in Executions.".into()]
        } else {
            installs
        },
    ));
    let connect: Vec<String> = list(a, "connect").iter().enumerate().filter_map(|(n, c)| c.as_str().map(|c| format!("{}. {c}", n + 1))).collect();
    if !connect.is_empty() {
        let mut items = connect;
        if !s(a, "note").is_empty() {
            items.push(s(a, "note").into_owned());
        }
        out.push(group(if retired(a).is_some() { "Before You Uninstall" } else { "Connect It" }, "", items));
    }
    out
}

pub fn open_detail(st: &AppState, id: &str) {
    STATE.with(|cell| {
        let mut state = cell.borrow_mut();
        state.detail = Some(id.to_string());
        st.set_mk_detail_tab(0);
        st.set_mk_area_status(SharedString::new());
        st.set_mk_area_error(SharedString::new());
        st.set_mk_area_saved_index(-1);
        st.set_mk_detail_def_shown(false);
        paint_detail(st, &mut state);
    });
}

/// Leaves a plugin's page for the list it was opened from.
pub fn close_detail(st: &AppState) -> bool {
    let open = STATE.with(|cell| cell.borrow_mut().detail.take().is_some());
    if open {
        st.set_mk_detail_on(false);
        st.set_list_crumbs(ModelRc::default());
        st.set_list_tag(SharedString::new());
        st.set_list_meta(ModelRc::default());
        st.set_list_header_actions(ModelRc::default());
        st.set_list_title("Marketplace".into());
        st.set_list_filter_off(false);
        redraw(st);
    }
    open
}

/// The entry whose page is open.
fn detail_entry() -> Option<Entry> {
    STATE.with(|cell| {
        let state = cell.borrow();
        let id = state.detail.clone()?;
        entries(&state.market).into_iter().find(|e| s(&e.manifest, "id") == id)
    })
}

/// Reviews an install or update, as the web's Review (forms/integrations.rs).
fn review(app: &App, e: &Entry) {
    if !e.offer.is_object() {
        return;
    }
    crate::forms::open(app, "mk-install", Some(&e.offer));
}

/// Opens an installed plugin's page in the web view.
fn launch(app: &Rc<App>, id: &str) {
    app.open_web(&crate::nav::plugin_link(id));
    app.nav_sync();
}

/// Uninstall, as the web's dialog: what goes, and nothing it changed is
/// undone.
fn uninstall_form(e: &Entry) -> crate::forms::Form {
    let m = &e.manifest;
    let hosts: Vec<String> = list(m, "egress").iter().filter_map(|x| x.as_str()).map(|x| x.split(" via ").next().unwrap_or(x).to_string()).collect();
    let mut f = crate::forms::Form::new(
        "mkd-uninstall",
        &format!("Uninstall {}?", s(m, "name")),
        "DELETE",
        format!("/api/plugins/{}", super::catalog::urlencode(&s(&e.installed, "id"))),
        vec![],
    );
    f.intro = format!(
        "This removes its page from Integrations and deletes its saved connection, including secrets. Nothing it changed in {} is undone.",
        if hosts.is_empty() { "other systems".to_string() } else { hosts.join(", ") }
    );
    f.submit = "Uninstall".into();
    f.danger = true;
    f.editing = false;
    f.done = "Plugin uninstalled.".into();
    f.saved = Some(|_| {
        on_ui(|app, ui| {
            close_detail(&ui.global::<AppState>());
            app.load_nav_plugins();
            app.load();
        })
    });
    f
}

/// Saves Appears In (PUT /api/plugins/{id}/area).
fn save_area(app: &Rc<App>, at: i32) {
    let Some(ui) = app.ui.upgrade() else { return };
    let st = ui.global::<AppState>();
    let (id, area) = STATE.with(|cell| {
        let state = cell.borrow();
        (state.detail.clone().unwrap_or_default(), state.areas.get(at.max(0) as usize).cloned().unwrap_or_default())
    });
    let Some(e) = detail_entry() else { return };
    let plugin = s(&e.installed, "id").into_owned();
    if area.is_empty() || plugin.is_empty() {
        return;
    }
    let Some(client) = app.client() else { return };
    st.set_mk_area_busy(true);
    st.set_mk_area_status(SharedString::new());
    st.set_mk_area_error(SharedString::new());
    let path = format!("/api/plugins/{}/area", super::catalog::urlencode(&plugin));
    app.rt.spawn(async move {
        let r = client.call("PUT", &path, &[], Some(serde_json::json!({ "area": area }))).await;
        on_ui(move |app, ui| {
            let st = ui.global::<AppState>();
            st.set_mk_area_busy(false);
            match r {
                Ok(saved) => {
                    STATE.with(|cell| {
                        let mut state = cell.borrow_mut();
                        if let Some(list) = state.market["installed"].as_array_mut() {
                            if let Some(i) = list.iter_mut().find(|x| s(x, "id") == plugin) {
                                *i = saved;
                            }
                        }
                        if state.detail.as_deref() == Some(id.as_str()) {
                            paint_detail(&st, &mut state);
                        }
                    });
                    st.set_mk_area_status("Saved.".into());
                    app.load_nav_plugins();
                }
                Err(e) => st.set_mk_area_error(e.to_string().into()),
            }
        });
    });
}

/// The page's own clicks.
pub fn wire(app: &Rc<App>, st: &AppState) {
    let a = app.clone();
    st.on_mk_rail_chosen(move |row| {
        let Some(ui) = a.ui.upgrade() else { return };
        let st = ui.global::<AppState>();
        if let Some(tab) = choose_rail(row.max(0) as usize) {
            if st.get_list_tab() != tab {
                st.set_list_tab(tab);
                st.invoke_list_tab_chosen(tab);
            } else {
                redraw(&st);
            }
        }
    });
    let a = app.clone();
    st.on_mk_open(move |id| {
        let Some(ui) = a.ui.upgrade() else { return };
        let st = ui.global::<AppState>();
        // A Core add-on's card opens its page.
        if id.starts_with("addon:") {
            open_detail(&st, &id);
            return;
        }
        match open_card(&id) {
            Ok(_) => redraw(&st),
            Err(Some(_)) => open_detail(&st, &id),
            Err(None) => {}
        }
    });
    let a = app.clone();
    st.on_mk_review(move |id| {
        let e = STATE.with(|cell| entries(&cell.borrow().market).into_iter().find(|e| s(&e.manifest, "id") == id.as_str()));
        if let Some(e) = e {
            review(&a, &e);
        }
    });
    let a = app.clone();
    st.on_mk_spot_primary(move || {
        let Some(e) = spotlight() else { return };
        let Some(ui) = a.ui.upgrade() else { return };
        if e.installed.is_object() && !e.update {
            if e.manifest["page"].is_object() {
                launch(&a, &s(&e.manifest, "id"));
            } else {
                open_detail(&ui.global::<AppState>(), &s(&e.manifest, "id"));
            }
        } else {
            review(&a, &e);
        }
    });
    let a = app.clone();
    st.on_mk_see_all(move |i| {
        see_all(i.max(0) as usize);
        if let Some(ui) = a.ui.upgrade() {
            redraw(&ui.global::<AppState>());
        }
    });
    let a = app.clone();
    st.on_mk_sort_chosen(move |i| {
        set_sort(i);
        if let Some(ui) = a.ui.upgrade() {
            redraw(&ui.global::<AppState>());
        }
    });
    let a = app.clone();
    st.on_mk_kind(move |k| {
        toggle_kind(k.max(0) as usize);
        if let Some(ui) = a.ui.upgrade() {
            redraw(&ui.global::<AppState>());
        }
    });
    let a = app.clone();
    st.on_mk_area_save(move |at| save_area(&a, at));
}

/// The plugin page's header buttons and its Marketplace crumb. False when
/// no plugin page is open.
pub fn header(app: &Rc<App>, id: &str) -> bool {
    if let Some(a) = STATE.with(|cell| addon_of(&cell.borrow())) {
        match id {
            "mkd-addon-install" => {
                crate::forms::open(app, "mk-addon-install", Some(&a));
            }
            "mkd-upstream" => {
                let _ = wmi_desktop_platform::open_url(&s(&a, "upstream"));
            }
            // Recovery kits and uninstalling stay in the web view.
            "mkd-web" => app.open_web("/#Marketplace"),
            _ => return false,
        }
        return true;
    }
    let Some(e) = detail_entry() else { return false };
    match id {
        "mkd-open" => launch(app, &s(&e.manifest, "id")),
        "mkd-review" => review(app, &e),
        "mkd-uninstall" => app.open_form(uninstall_form(&e)),
        _ => return false,
    }
    true
}

/// The Marketplace crumb on a plugin's page goes back to the list.
pub fn crumb(st: &AppState, i: i32) -> bool {
    // Core Add-Ons, on an add-on's page, opens their list.
    if i == 2 && STATE.with(|cell| cell.borrow().detail.as_deref().is_some_and(|d| d.starts_with("addon:"))) {
        STATE.with(|cell| cell.borrow_mut().view = View::Addons);
        return close_detail(st);
    }
    i == 1 && close_detail(st)
}

/// Leaves the Marketplace: its own body and any plugin page go.
pub fn hide(st: &AppState) {
    st.set_mk_on(false);
    st.set_mk_rail(ModelRc::default());
    st.set_mk_detail_on(false);
    STATE.with(|cell| cell.borrow_mut().detail = None);
}

/// Redraws after a choice on the page itself.
pub fn redraw(st: &AppState) {
    STATE.with(|cell| paint(st, &mut cell.borrow_mut()));
}

/// What a rail row chooses: the catalog page's tab to show (0 the plugins,
/// 2 Catalogs, 3 Core Add-Ons), after setting the view.
pub fn choose_rail(row: usize) -> Option<i32> {
    STATE.with(|cell| {
        let mut state = cell.borrow_mut();
        let cats = list(&state.market, "categories").to_vec();
        let all = entries(&state.market);
        let view = rail_views(&state, &all, &cats).get(row).cloned().flatten()?;
        let tab = if view == View::Catalogs { 2 } else { 0 };
        if state.view != view {
            state.kinds = [false, false];
        }
        state.view = view;
        Some(tab)
    })
}

pub fn set_sort(sort: i32) {
    STATE.with(|cell| cell.borrow_mut().sort = sort);
}

pub fn toggle_kind(k: usize) {
    STATE.with(|cell| {
        let mut state = cell.borrow_mut();
        if k < 2 {
            state.kinds[k] = !state.kinds[k];
        }
    });
}

/// See All on a shelf opens its category.
pub fn see_all(shelf: usize) {
    STATE.with(|cell| {
        let mut state = cell.borrow_mut();
        if let Some(id) = state.shelves.get(shelf).filter(|x| !x.is_empty()).cloned() {
            state.view = View::Category(id);
            state.kinds = [false, false];
        }
    });
}

/// A card's click: a category card opens its category (true); a plugin's
/// gives its entry.
pub fn open_card(id: &str) -> Result<bool, Option<Entry>> {
    STATE.with(|cell| {
        let mut state = cell.borrow_mut();
        if id.starts_with("addon:") {
            return Err(None);
        }
        if let Some(c) = id.strip_prefix("category:") {
            state.view = View::Category(c.to_string());
            state.kinds = [false, false];
            return Ok(true);
        }
        Err(entries(&state.market).into_iter().find(|e| s(&e.manifest, "id") == id))
    })
}

/// `--demo marketplace~…`: the sample add-ons, and the view or page to
/// show.
pub fn demo(view: &str) {
    STATE.with(|cell| {
        let mut state = cell.borrow_mut();
        state.addons = serde_json::json!({ "addons": (super::marketplace::MARKETPLACE.tabs[3].demo)() });
        match view {
            "" => {}
            "addons" => state.view = View::Addons,
            id => state.detail = Some(id.to_string()),
        }
    });
}

/// The spotlight's plugin.
pub fn spotlight() -> Option<Entry> {
    STATE.with(|cell| cell.borrow().shown.first().cloned())
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn cats() -> Vec<Value> {
        vec![
            json!({"id": "cloud", "label": "Cloud", "group": "Infrastructure"}),
            json!({"id": "dns", "label": "DNS & Networking", "group": "Infrastructure"}),
            json!({"id": "identity", "label": "Identity", "group": "Security"}),
            json!({"id": "access", "label": "Identity", "group": "Security", "deprecated": true, "replacement": "identity"}),
            json!({"id": "other", "label": "Other", "group": ""}),
        ]
    }

    fn entry(id: &str, category: &str) -> Entry {
        Entry { manifest: json!({"id": id, "name": id, "category": category}), ..Default::default() }
    }

    #[test]
    fn retired_plugins_say_so() {
        let offer = json!({"manifest": {"id": "wemanageit.crowdsec", "name": "CrowdSec", "version": "1.2.0"}, "retired": "Built into Core", "retiredNote": "Use the built-in page."});
        let mut e = Entry { offer: offer.clone(), manifest: offer["manifest"].clone(), ..Default::default() };
        assert_eq!(retired_plugin(&e).as_deref(), Some("Built into Core"));
        assert!(!can_install(&e), "a retired plugin is not installed anew");
        assert_eq!(card(&e).state.as_str(), "Retired: Built into Core");
        e.installed = json!({"id": "wemanageit.crowdsec", "version": "1.2.0"});
        assert!(can_install(&e), "an installation can still update it");
        assert_eq!(
            retired_text("Built into Core", true, "Use the built-in page."),
            "Retired: Built into Core. It can no longer be installed. This installation keeps working until you uninstall it. Use the built-in page."
        );
        let other = entry("x", "cloud");
        assert_eq!(retired_plugin(&other), None);
        assert!(!can_install(&other), "nothing to install without an offer");
    }

    #[test]
    fn retired_addons_say_so() {
        let valkey = json!({"id": "valkey", "name": "Valkey", "retired": "Built into Core", "status": "running",
            "integration": {"state": "none", "summary": "Not used.", "usedBy": []}, "connect": ["Move Core first"], "installations": [{"name": "wmi-valkey"}]});
        assert_eq!(retired(&valkey).as_deref(), Some("Built into Core"));
        assert_eq!(addon_card(&valkey).adds.as_str(), "Retired: Built into Core");
        let groups = addon_groups(&valkey);
        assert_eq!(groups.last().map(|g| g.title.as_str()), Some("Before You Uninstall"));
        let garage = json!({"id": "garage", "integration": {"state": "available"}, "connect": ["Endpoint"]});
        assert_eq!(retired(&garage), None);
        assert_eq!(addon_card(&garage).adds.as_str(), "Used by Core today");
        assert_eq!(addon_groups(&garage).last().map(|g| g.title.as_str()), Some("Connect It"));
    }

    #[test]
    fn rail_groups_as_the_web() {
        let es = vec![entry("a", "cloud"), entry("b", "access"), entry("c", "home"), entry("d", "cloud")];
        let g = rail_groups(&es, &cats());
        let names: Vec<(String, Vec<(String, usize)>)> =
            g.into_iter().map(|(h, i)| (h, i.into_iter().map(|(c, n)| (s(&c, "label").into_owned(), n)).collect())).collect();
        assert_eq!(
            names,
            vec![
                ("Infrastructure".into(), vec![("Cloud".into(), 2)]),
                ("Security".into(), vec![("Identity".into(), 1)]),
                ("".into(), vec![("Other".into(), 1)]),
            ]
        );
    }

    #[test]
    fn shelves_group_larger_categories() {
        let es = vec![entry("a", "cloud"), entry("b", "dns"), entry("c", "cloud")];
        let sh = shelves(&es, &cats());
        assert_eq!(sh.len(), 2);
        assert_eq!(sh[0].1, "Cloud");
        assert_eq!(sh[1].1, "More Plugins");
        let one = shelves(&[entry("a", "cloud"), entry("b", "dns")], &cats());
        assert_eq!(one[0].1, "All plugins");
    }

    #[test]
    fn entries_mark_updates_and_search_keywords() {
        let market = json!({
            "offers": [{"manifest": {"id": "x", "name": "Pi-hole", "version": "1.2.0", "keywords": ["adblock"], "category": "dns"}, "tier": "official"}],
            "installed": [{"id": "x", "version": "1.1.9", "manifest": {"id": "x"}, "tier": "official"}]
        });
        let e = entries(&market);
        assert!(e[0].update);
        assert!(matches(&e[0], "adblock pi", &cats()));
        assert!(!matches(&e[0], "mailbox", &cats()));
        assert_eq!(monogram("Pi-hole"), "PI");
        assert_eq!(monogram("Uptime Kuma"), "UK");
        assert_eq!(compare_versions("1.10.0", "1.9.9"), 1);
    }
}
