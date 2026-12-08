//! How much each search result shows (docs/SEARCH.md, "Levels of detail"),
//! as the web's lib/search-detail.ts: five levels, each adding to the one
//! before, or Custom, where the person ticks each item. The choice is saved
//! to the account (`GET`/`PUT /api/me/search`), so the app and the browser
//! follow one choice. The pure parts come first, then the wiring.

use std::cell::RefCell;
use std::collections::BTreeSet;
use std::rc::Rc;

use serde_json::{json, Value};
use slint::{ComponentHandle, ModelRc, VecModel};

use crate::{App, AppState, AppWindow, SdItem, SearchRow};

pub const TIERS: [&str; 5] = ["minimal", "basic", "standard", "detailed", "full"];
/// The level control's choices, in order: the five tiers, then Custom.
pub const LEVELS: [&str; 6] = ["minimal", "basic", "standard", "detailed", "full", "custom"];

/// The items every result has, in the order a row shows them; Core names
/// them the same (internal/modules/search/prefs.go).
pub const COMMON: [(&str, &str); 9] = [
    ("name", "Name"),
    ("type", "Type"),
    ("location", "Location"),
    ("status", "Status"),
    ("snippet", "Matched Text"),
    ("tags", "Tags"),
    ("description", "Description"),
    ("id", "ID"),
    ("changed", "Last Changed"),
];

/// What each tier adds; "keys" stands for every key field of every type.
fn adds(t: &str) -> &'static [&'static str] {
    match t {
        "minimal" => &["name", "type"],
        "basic" => &["location"],
        "standard" => &["status"],
        "detailed" => &["snippet", "tags"],
        "full" => &["keys", "description", "id", "changed"],
        _ => &[],
    }
}

#[derive(Debug, Clone, PartialEq)]
pub struct Prefs {
    pub level: String,
    pub items: Vec<String>,
}

impl Default for Prefs {
    fn default() -> Self {
        Self { level: "minimal".into(), items: vec!["name".into()] }
    }
}

/// A type's key fields (as Core marks them), for the Custom choice.
#[derive(Debug, Clone, PartialEq, Default)]
pub struct KeyGroup {
    pub kind: String,
    pub label: String,
    pub fields: Vec<(String, String)>,
}

/// What a tier shows, with the tiers before it.
pub fn tier_items(t: &str) -> BTreeSet<String> {
    let mut out = BTreeSet::new();
    for x in TIERS {
        out.extend(adds(x).iter().map(|s| s.to_string()));
        if x == t {
            break;
        }
    }
    out
}

pub fn key_item(kind: &str, field: &str) -> String {
    format!("key:{kind}/{field}")
}

/// Reads a saved choice, falling back to Minimal; Name always shows.
pub fn parse(v: &Value) -> Prefs {
    let level = v.get("level").and_then(Value::as_str).filter(|l| LEVELS.contains(l)).unwrap_or("minimal").to_string();
    let mut items = vec!["name".to_string()];
    items.extend(v.get("items").and_then(Value::as_array).into_iter().flatten().filter_map(Value::as_str).filter(|i| *i != "name").map(str::to_string));
    Prefs { level, items }
}

/// What a choice shows: the tier's items, or the ticked ones.
pub fn shown(p: &Prefs) -> BTreeSet<String> {
    if p.level != "custom" {
        return tier_items(&p.level);
    }
    let mut s: BTreeSet<String> = p.items.iter().cloned().collect();
    s.insert("name".into());
    s
}

/// Whether a row shows an item; a key field is named by its type too.
pub fn shows(set: &BTreeSet<String>, item: &str, kind: Option<&str>) -> bool {
    if item == "name" {
        return true;
    }
    match kind {
        Some(k) => set.contains("keys") || set.contains(&key_item(k, item)),
        None => set.contains(item),
    }
}

/// Writes a tier's items out in full, every key field included, so ticking
/// one item from a tier keeps the rest.
pub fn expand(set: &BTreeSet<String>, groups: &[KeyGroup]) -> Vec<String> {
    let mut out: Vec<String> = COMMON.iter().map(|c| c.0.to_string()).filter(|i| set.contains(i)).collect();
    for g in groups {
        for (f, _) in &g.fields {
            let k = key_item(&g.kind, f);
            if set.contains("keys") || set.contains(&k) {
                out.push(k);
            }
        }
    }
    out
}

/// Ticks or unticks an item; a tier becomes Custom with its items as the
/// starting point. Name stays.
pub fn toggle(p: &Prefs, item: &str, groups: &[KeyGroup]) -> Prefs {
    if item == "name" {
        return p.clone();
    }
    let mut items: BTreeSet<String> = expand(&shown(p), groups).into_iter().collect();
    if !items.remove(item) {
        items.insert(item.to_string());
    }
    items.insert("name".into());
    Prefs { level: "custom".into(), items: expand(&items, groups) }
}

/// Picks a level; Custom keeps the items ticked before.
pub fn choose(p: &Prefs, level: &str) -> Prefs {
    Prefs { level: level.to_string(), items: p.items.clone() }
}

/// What the search asks Core for: a tier, or Custom with only the items a
/// row will show, so smaller levels get smaller answers.
pub fn query(p: &Prefs) -> Vec<(&'static str, String)> {
    if p.level != "custom" {
        return vec![("detail", p.level.clone())];
    }
    let set = shown(p);
    let mut fields: Vec<&str> = ["location", "status", "snippet", "tags", "description", "changed"].into_iter().filter(|i| set.contains(*i)).collect();
    if p.items.iter().any(|i| i.starts_with("key:")) {
        fields.push("keys");
    }
    let mut q = vec![("detail", "custom".to_string())];
    if !fields.is_empty() {
        q.push(("fields", fields.join(",")));
    }
    q
}

/// How many lines a row of this choice takes, for one row height a level.
pub fn row_lines(set: &BTreeSet<String>) -> i32 {
    let any = |i: &[&str]| i.iter().any(|x| set.contains(*x));
    let mut n = 1;
    if any(&["location", "status"]) {
        n += 1;
    }
    if any(&["snippet"]) {
        n += 1;
    }
    if any(&["tags"]) {
        n += 1;
    }
    if any(&["description", "id", "changed", "keys"]) || set.iter().any(|i| i.starts_with("key:")) {
        n += 1;
    }
    n
}

/// A status for people: running to Running.
pub fn status_label(s: &str) -> String {
    let mut c = s.chars();
    match c.next() {
        Some(f) => f.to_uppercase().chain(c.map(|x| if x == '-' || x == '_' { ' ' } else { x })).collect(),
        None => String::new(),
    }
}

/// Names one result of a type: Compose stacks to Compose stack.
pub fn singular(label: &str) -> String {
    if label == "People" {
        return "Person".into();
    }
    if let Some(s) = label.strip_suffix("ies") {
        return format!("{s}y");
    }
    if label.ends_with("ss") || label.ends_with("us") {
        return label.into();
    }
    label.strip_suffix('s').unwrap_or(label).to_string()
}

/// Title Case for a type's or field's label, as the web's titleCase.
pub fn title_case(s: &str) -> String {
    s.split(' ')
        .map(|w| {
            let mut c = w.chars();
            match c.next() {
                Some(f) => f.to_uppercase().chain(c).collect(),
                None => String::new(),
            }
        })
        .collect::<Vec<_>>()
        .join(" ")
}

/// Each type's key fields from `/api/search/types`, types without any left
/// out, sorted by label.
pub fn key_groups(types: &Value) -> Vec<KeyGroup> {
    let text = |v: &Value, k: &str| v.get(k).and_then(Value::as_str).unwrap_or_default().to_string();
    let mut out: Vec<KeyGroup> = types
        .get("types")
        .and_then(Value::as_array)
        .into_iter()
        .flatten()
        .map(|t| KeyGroup {
            kind: text(t, "name"),
            label: text(t, "label"),
            fields: t
                .get("fields")
                .and_then(Value::as_array)
                .into_iter()
                .flatten()
                .filter(|f| f.get("key").and_then(Value::as_bool).unwrap_or(false))
                .map(|f| {
                    let name = text(f, "name");
                    let label = text(f, "label");
                    let label = if label.is_empty() { title_case(&name) } else { label };
                    (name, label)
                })
                .collect(),
        })
        .filter(|g| !g.fields.is_empty())
        .collect();
    out.sort_by(|a, b| a.label.to_lowercase().cmp(&b.label.to_lowercase()));
    out
}

/// Cuts a string at UTF-16 offsets (as Core counts its spans) into the text
/// before the first match, the match and the rest.
pub fn split_utf16(text: &str, span: Option<(usize, usize)>) -> (String, String, String) {
    let Some((a, b)) = span else { return (text.to_string(), String::new(), String::new()) };
    let (mut before, mut mid, mut after) = (String::new(), String::new(), String::new());
    let mut at = 0usize;
    for c in text.chars() {
        let into = if at < a {
            &mut before
        } else if at < b {
            &mut mid
        } else {
            &mut after
        };
        into.push(c);
        at += c.len_utf16();
    }
    (before, mid, after)
}

/// Keeps the end of the text before a match short, so the match shows.
fn tail(s: &str, max: usize) -> String {
    let n = s.chars().count();
    if n <= max {
        return s.to_string();
    }
    format!("…{}", s.chars().skip(n - max + 1).collect::<String>())
}

/// A hit's row for the level: its name and type, then the lines the level
/// shows (where and status, the matched text, tags, then the facts).
/// `types` names types and fields as Core lists them.
pub fn hit_row(h: &Value, set: &BTreeSet<String>, types: &Value, index: i32, here: bool) -> SearchRow {
    let text = |v: &Value, k: &str| v.get(k).and_then(Value::as_str).unwrap_or_default().to_string();
    let kind = text(h, "type");
    let type_info = types.get("types").and_then(Value::as_array).and_then(|l| l.iter().find(|t| text(t, "name") == kind)).cloned();
    let field_label = |f: &str| {
        let l = type_info
            .as_ref()
            .and_then(|t| t.get("fields").and_then(Value::as_array).and_then(|l| l.iter().find(|x| text(x, "name") == f).cloned()))
            .map(|x| text(&x, "label"))
            .unwrap_or_default();
        title_case(if l.is_empty() { f } else { &l })
    };
    let type_label = title_case(&singular(&type_info.as_ref().map(|t| text(t, "label")).unwrap_or_else(|| kind.clone())));
    let where_text = if shows(set, "location", None) {
        h.get("context").and_then(Value::as_array).into_iter().flatten().map(|c| text(c, "name")).filter(|n| !n.is_empty()).collect::<Vec<_>>().join(" › ")
    } else {
        String::new()
    };
    let status = if shows(set, "status", None) { status_label(&text(h, "status")) } else { String::new() };
    let snippet = h.get("snippet").filter(|_| shows(set, "snippet", None));
    let snippet_field = snippet.map(|s| text(s, "field")).unwrap_or_default();
    let (snippet_key, snip) = match snippet {
        Some(s) => {
            let key = match snippet_field.as_str() {
                "keyword" => "Matched".to_string(),
                "description" => "Description".to_string(),
                f => field_label(f),
            };
            let span = s
                .get("matches")
                .and_then(Value::as_array)
                .and_then(|m| m.first())
                .and_then(Value::as_array)
                .and_then(|p| Some((p.first()?.as_u64()? as usize, p.get(1)?.as_u64()? as usize)));
            let (b, m, a) = split_utf16(&text(s, "text"), span);
            (key, (tail(&b, 28), m, a))
        }
        None => (String::new(), Default::default()),
    };
    let tags: Vec<String> = if shows(set, "tags", None) {
        h.get("tags").and_then(Value::as_array).into_iter().flatten().filter_map(Value::as_str).map(str::to_string).collect()
    } else {
        Vec::new()
    };
    let mut facts: Vec<String> = Vec::new();
    // The matched text already shows a matching description.
    let detail = text(h, "detail");
    if shows(set, "description", None) && !detail.is_empty() && snippet_field != "description" {
        facts.push(detail);
    }
    for f in h.get("fields").and_then(Value::as_array).into_iter().flatten() {
        let name = text(f, "name");
        if shows(set, &name, Some(&kind)) {
            facts.push(format!("{}: {}", field_label(&name), text(f, "value")));
        }
    }
    if shows(set, "id", None) {
        facts.push(format!("ID: {}", text(h, "id")));
    }
    let changed = text(h, "changed");
    if shows(set, "changed", None) && !changed.is_empty() {
        facts.push(format!("Changed {}", crate::datetime::datetime_iso(&changed)));
    }
    // What a screen reader hears after the name and type.
    let mut said: Vec<String> = Vec::new();
    if !where_text.is_empty() {
        said.push(where_text.clone());
    }
    if !status.is_empty() {
        said.push(format!("Status {status}"));
    }
    if snippet.is_some() {
        said.push(format!("{snippet_key}: {}{}{}", snip.0, snip.1, snip.2));
    }
    if !tags.is_empty() {
        said.push(format!("Tags {}", tags.join(", ")));
    }
    if !facts.is_empty() {
        said.push(facts.join(", "));
    }
    SearchRow {
        header: false,
        title: text(h, "name").into(),
        detail: said.join(". ").into(),
        index,
        here,
        type_label: if shows(set, "type", None) { type_label.into() } else { Default::default() },
        where_text: where_text.into(),
        status: status.into(),
        snippet_key: snippet_key.into(),
        snippet_before: snip.0.into(),
        snippet_match: snip.1.into(),
        snippet_after: snip.2.into(),
        tags: tags.join("  ·  ").into(),
        facts: facts.join(" · ").into(),
        lines: row_lines(set),
    }
}

// ---- wiring ----

thread_local! {
    /// The person's choice and the searchable types (labels and key
    /// fields), kept for the session.
    static STATE: RefCell<(Prefs, Value)> = RefCell::new((Prefs::default(), Value::Null));
}

pub fn prefs() -> Prefs {
    STATE.with(|s| s.borrow().0.clone())
}

pub fn types() -> Value {
    STATE.with(|s| s.borrow().1.clone())
}

/// The searchable types, for `--demo search`.
pub fn set_types(t: Value) {
    STATE.with(|s| s.borrow_mut().1 = t);
}

fn set_prefs(p: Prefs) {
    STATE.with(|s| s.borrow_mut().0 = p);
}

/// A sample container, as the web's preview in Your Account.
pub fn sample() -> Value {
    json!({
        "type": "container", "id": "4f2c9a1e7b30", "name": "shop-web",
        "context": [{"type": "server", "id": "", "name": "web-01"}, {"type": "stack", "id": "", "name": "shop"}],
        "detail": "Serves the shop front end", "nav": {}, "source": "core", "status": "running",
        "tags": ["prod", "eu-west"],
        "snippet": {"field": "image", "text": "nginx:1.27-alpine", "matches": [[0, 5]]},
        "fields": [{"name": "image", "value": "nginx:1.27-alpine"}],
        "changed": "2026-12-08T09:30:00Z"
    })
}

fn sample_types(types: &Value) -> Value {
    let mut t = types.clone();
    let has = t.get("types").and_then(Value::as_array).is_some_and(|l| l.iter().any(|x| x.get("name").and_then(Value::as_str) == Some("container")));
    if !has {
        let c = json!({"name": "container", "label": "Containers", "icon": "container", "source": "core", "fields": [{"name": "image", "kind": "keyword", "label": "Image", "key": true}]});
        match t.get_mut("types").and_then(Value::as_array_mut) {
            Some(l) => l.push(c),
            None => t = json!({"types": [c]}),
        }
    }
    t
}

/// Draws the level control, the checklist and the preview.
pub fn show(s: &AppState, status: &str) {
    let p = prefs();
    let t = sample_types(&types());
    let set = shown(&p);
    s.set_sd_level(LEVELS.iter().position(|l| *l == p.level).unwrap_or(0) as i32);
    let mut items: Vec<SdItem> = vec![SdItem { key: "".into(), label: "Every Result".into(), heading: true, checked: false, locked: false }];
    for (id, label) in COMMON {
        items.push(SdItem { key: id.into(), label: label.into(), heading: false, checked: shows(&set, id, None), locked: id == "name" });
    }
    for g in key_groups(&t) {
        items.push(SdItem { key: "".into(), label: title_case(&g.label).into(), heading: true, checked: false, locked: false });
        for (f, label) in &g.fields {
            items.push(SdItem {
                key: key_item(&g.kind, f).into(),
                label: label.as_str().into(),
                heading: false,
                checked: shows(&set, f, Some(&g.kind)),
                locked: false,
            });
        }
    }
    s.set_sd_items(ModelRc::new(VecModel::from(items)));
    s.set_sd_preview(hit_row(&sample(), &set, &t, 0, true));
    s.set_sd_status(status.into());
}

/// Reads the account's choice and the searchable types at sign-in.
pub fn load(app: &Rc<App>) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let p = client.call("GET", "/api/me/search", &[], None).await;
        let t = client.call("GET", "/api/search/types", &[], None).await;
        crate::on_ui(move |_, ui| {
            if let Ok(p) = p {
                set_prefs(parse(&p));
            }
            if let Ok(t) = t {
                STATE.with(|s| s.borrow_mut().1 = t);
            }
            show(&ui.global::<AppState>(), "");
        });
    });
}

/// Back to Minimal on signing out.
pub fn forget() {
    STATE.with(|s| *s.borrow_mut() = (Prefs::default(), Value::Null));
}

fn save(app: &Rc<App>, p: Prefs) {
    let before = prefs();
    set_prefs(p.clone());
    let Some(ui) = app.ui.upgrade() else { return };
    show(&ui.global::<AppState>(), "");
    app.search_again();
    let Some(client) = app.client() else { return };
    let body = json!({"level": p.level, "items": p.items});
    app.rt.spawn(async move {
        let answer = client.call("PUT", "/api/me/search", &[], Some(body)).await;
        crate::on_ui(move |_, ui| {
            let s = ui.global::<AppState>();
            match answer {
                Ok(v) => {
                    set_prefs(parse(&v));
                    show(&s, "Saved to your account.");
                }
                Err(e) => {
                    set_prefs(before);
                    show(&s, &format!("Not saved: {}", crate::pages::explain(&e)));
                }
            }
        });
    });
}

pub fn wire(app: &Rc<App>, ui: &AppWindow) {
    let s = ui.global::<AppState>();
    let a = app.clone();
    s.on_sd_choose(move |i| {
        let level = LEVELS.get(i as usize).copied().unwrap_or("minimal");
        save(&a, choose(&prefs(), level));
    });
    let a = app.clone();
    s.on_sd_toggle(move |item| {
        let groups = key_groups(&sample_types(&types()));
        save(&a, toggle(&prefs(), &item, &groups));
    });
    show(&s, "");
}

/// Sample choice for `--demo search` and `--search-detail <level>`.
pub fn wire_demo(ui: &AppWindow, level: &str) {
    set_prefs(choose(&Prefs::default(), level));
    let s = ui.global::<AppState>();
    s.on_sd_choose(|_| {});
    s.on_sd_toggle(|_| {});
    show(&s, "");
}

#[cfg(test)]
mod tests {
    use super::*;

    fn set(items: &[&str]) -> BTreeSet<String> {
        items.iter().map(|s| s.to_string()).collect()
    }

    #[test]
    fn tiers_add_to_the_one_before() {
        assert_eq!(tier_items("minimal"), set(&["name", "type"]));
        assert_eq!(tier_items("basic"), set(&["name", "type", "location"]));
        assert_eq!(tier_items("standard"), set(&["name", "type", "location", "status"]));
        assert_eq!(tier_items("detailed"), set(&["name", "type", "location", "status", "snippet", "tags"]));
        assert_eq!(tier_items("full").len(), 10);
        assert!(tier_items("full").contains("keys"));
    }

    #[test]
    fn reads_and_asks_as_the_web() {
        assert_eq!(parse(&json!({})), Prefs::default());
        assert_eq!(
            parse(&json!({"level": "bogus", "items": ["tags", "name", 3]})),
            Prefs { level: "minimal".into(), items: vec!["name".into(), "tags".into()] }
        );
        let q = |p: &Prefs| query(p).iter().map(|(k, v)| format!("{k}={v}")).collect::<Vec<_>>().join("&");
        assert_eq!(q(&Prefs::default()), "detail=minimal");
        assert_eq!(q(&choose(&Prefs::default(), "full")), "detail=full");
        let custom = Prefs { level: "custom".into(), items: vec!["name".into(), "id".into()] };
        assert_eq!(q(&custom), "detail=custom");
        let custom = Prefs { level: "custom".into(), items: vec!["name".into(), "tags".into(), "status".into(), "key:container/image".into()] };
        assert_eq!(q(&custom), "detail=custom&fields=status,tags,keys");
    }

    #[test]
    fn ticking_turns_a_tier_into_custom() {
        let groups = vec![KeyGroup { kind: "container".into(), label: "Containers".into(), fields: vec![("image".into(), "Image".into())] }];
        let full = choose(&Prefs::default(), "full");
        let t = toggle(&full, "id", &groups);
        assert_eq!(t.level, "custom");
        assert_eq!(t.items, ["name", "type", "location", "status", "snippet", "tags", "description", "changed", "key:container/image"]);
        assert_eq!(toggle(&full, "name", &groups), full, "name always shows");
        let back = toggle(&t, "id", &groups);
        assert!(back.items.contains(&"id".to_string()));
        assert_eq!(choose(&t, "custom").items, t.items, "Custom keeps the ticks");
    }

    #[test]
    fn lines_and_labels() {
        assert_eq!(row_lines(&tier_items("minimal")), 1);
        assert_eq!(row_lines(&tier_items("standard")), 2);
        assert_eq!(row_lines(&tier_items("full")), 5);
        assert_eq!(row_lines(&set(&["name", "key:container/image"])), 2);
        assert_eq!(status_label("exited_cleanly"), "Exited cleanly");
        assert_eq!(singular("Compose stacks"), "Compose stack");
        assert_eq!(singular("Policies"), "Policy");
        assert_eq!(singular("Status"), "Status");
        assert_eq!(singular("People"), "Person");
    }

    #[test]
    fn rows_show_what_the_level_shows() {
        let types = sample_types(&Value::Null);
        let min = hit_row(&sample(), &tier_items("minimal"), &types, 0, true);
        assert_eq!(min.title.as_str(), "shop-web");
        assert_eq!(min.type_label.as_str(), "Container");
        assert!(min.where_text.is_empty() && min.status.is_empty() && min.facts.is_empty() && min.snippet_key.is_empty());
        let full = hit_row(&sample(), &tier_items("full"), &types, 0, true);
        assert_eq!(full.where_text.as_str(), "web-01 › shop");
        assert_eq!(full.status.as_str(), "Running");
        assert_eq!(
            (full.snippet_key.as_str(), full.snippet_before.as_str(), full.snippet_match.as_str(), full.snippet_after.as_str()),
            ("Image", "", "nginx", ":1.27-alpine")
        );
        assert_eq!(full.tags.as_str(), "prod  ·  eu-west");
        assert!(full.facts.starts_with("Serves the shop front end · Image: nginx:1.27-alpine · ID: 4f2c9a1e7b30 · Changed "), "{}", full.facts);
        assert_eq!(full.lines, 5);
        assert!(full.detail.contains("Status Running"));
    }

    #[test]
    fn spans_count_utf16() {
        // "é" is one UTF-16 unit, "𝒳" two.
        assert_eq!(split_utf16("café 𝒳 bar", Some((8, 11))), ("café 𝒳 ".into(), "bar".into(), "".into()));
        assert_eq!(split_utf16("abc", None), ("abc".into(), "".into(), "".into()));
        assert_eq!(tail("a very long piece of text before it", 10), "…before it");
    }
}
