//! Changes (Websites), as the web's page: the chosen site's draft field by
//! field (images live and draft side by side, files changed in Code, and
//! each content value before and after), with Review and Publish beside
//! it: Request Review, Approve, Send Back, Withdraw and Publish are
//! native, as is following a release until it is live. Edit in Content
//! and Compare in Code open those pages (rich editors, in the embedded web
//! view); Follow in Releases and See Releases open Releases.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};
use slint::Model as _;

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use super::siteassets::{gap, heading, key, picture, size_label};
use super::sitecommon;
use crate::kube::{sec, t, Cx};
use crate::{KCell, KRow, TableCell};

thread_local! {
    /// The note for the reviewer or the editor, as typed.
    static NOTE: RefCell<String> = const { RefCell::new(String::new()) };
    /// The commit message, as typed.
    static MESSAGE: RefCell<String> = const { RefCell::new(String::new()) };
    /// The last action's error, as the web's ErrorBox.
    static ERROR: RefCell<String> = const { RefCell::new(String::new()) };
    /// A review or publish is under way.
    static BUSY: RefCell<bool> = const { RefCell::new(false) };
    /// The release being followed after publishing, as the web's.
    static RELEASE: RefCell<Value> = const { RefCell::new(Value::Null) };
    /// The release whose progress is being read.
    static WATCHING: RefCell<String> = const { RefCell::new(String::new()) };
    /// What Publishing and Deploying Did is open.
    static LOG_OPEN: RefCell<bool> = const { RefCell::new(false) };
    /// The demo's draft: "" as read, or "approved".
    static DEMO: RefCell<String> = const { RefCell::new(String::new()) };
}

fn enc(x: &str) -> String {
    crate::search::encode(x)
}

fn set_error(e: &str) {
    ERROR.with(|x| *x.borrow_mut() = e.to_string());
}

fn busy() -> bool {
    BUSY.with(|b| *b.borrow())
}

fn set_busy(on: bool) {
    BUSY.with(|b| *b.borrow_mut() = on);
}

fn release() -> Value {
    RELEASE.with(|r| r.borrow().clone())
}

// ---- Words, as the web's Changes.tsx ---------------------------------------------------

/// The value at a JSON pointer, as the web's getAt.
fn get_at<'a>(doc: &'a Value, pointer: &str) -> Option<&'a Value> {
    let mut cur = doc;
    for t in pointer.split('/').skip(1) {
        let t = t.replace("~1", "/").replace("~0", "~");
        cur = match cur {
            Value::Array(a) => a.get(t.parse::<usize>().ok()?)?,
            Value::Object(o) => o.get(&t)?,
            _ => return None,
        };
    }
    Some(cur)
}

/// The web's describe: a change named by its field labels and record
/// titles, such as Posts › Sunday roast › Summary.
pub(crate) fn describe(schema: &Value, value: &Value, pointer: &str) -> String {
    let mut out: Vec<String> = vec![];
    let mut field = schema.clone();
    let mut path = String::new();
    for raw in pointer.split('/').skip(1) {
        let t = raw.replace("~1", "/").replace("~0", "~");
        path.push('/');
        path.push_str(&t.replace('~', "~0").replace('/', "~1"));
        if s(&field, "type") == "list" {
            let title_key = s(&field, "title").into_owned();
            let title = get_at(value, &path).and_then(|r| (!title_key.is_empty()).then(|| r[title_key.as_str()].as_str()).flatten()).unwrap_or("");
            let item = s(&field["item"], "label");
            out.push(if !title.is_empty() {
                title.to_string()
            } else if t == "-" {
                format!("New {}", if item.is_empty() { "item".to_string() } else { item.to_lowercase() })
            } else {
                let n = t.parse::<i64>().map(|n| (n + 1).to_string()).unwrap_or_else(|_| "NaN".into());
                format!("{} {n}", if item.is_empty() { "Item" } else { &item })
            });
            field = field["item"].clone();
        } else {
            let next = arr(&field["fields"]).into_iter().find(|f| s(f, "key") == t).unwrap_or(Value::Null);
            let label = s(&next, "label").into_owned();
            out.push(if next.is_null() { t.clone() } else { label });
            field = next;
        }
    }
    if out.is_empty() {
        "Whole file".into()
    } else {
        out.join(" › ")
    }
}

/// The schema field a JSON pointer lands on, as describe walks it.
pub(crate) fn field_at(schema: &Value, pointer: &str) -> Value {
    let mut field = schema.clone();
    for raw in pointer.split('/').skip(1) {
        let t = raw.replace("~1", "/").replace("~0", "~");
        field = if s(&field, "type") == "list" {
            field["item"].clone()
        } else {
            arr(&field["fields"]).into_iter().find(|f| s(f, "key") == t).unwrap_or(Value::Null)
        };
    }
    field
}

/// JSON with one space of indent, an object's keys in the schema's field
/// order (the source order the web keeps), any others after them.
fn ordered(field: &Value, v: &Value, depth: usize) -> String {
    let pad = |d: usize| " ".repeat(d);
    match v {
        Value::Object(o) if !o.is_empty() => {
            let mut keys: Vec<String> = arr(&field["fields"]).iter().map(|f| s(f, "key").into_owned()).filter(|k| o.contains_key(k)).collect();
            keys.extend(o.keys().filter(|k| !keys.contains(k)).cloned().collect::<Vec<_>>());
            let lines: Vec<String> = keys
                .iter()
                .map(|k| {
                    let sub = arr(&field["fields"]).into_iter().find(|f| s(f, "key") == k.as_str()).unwrap_or(Value::Null);
                    format!("{}{}: {}", pad(depth + 1), Value::String(k.clone()), ordered(&sub, &o[k], depth + 1))
                })
                .collect();
            format!("{{\n{}\n{}}}", lines.join(",\n"), pad(depth))
        }
        Value::Array(a) if !a.is_empty() => {
            let item = if s(field, "type") == "list" { field["item"].clone() } else { Value::Null };
            let lines: Vec<String> = a.iter().map(|x| format!("{}{}", pad(depth + 1), ordered(&item, x, depth + 1))).collect();
            format!("[\n{}\n{}]", lines.join(",\n"), pad(depth))
        }
        other => other.to_string(),
    }
}

/// The web's show: a value as words (JSON with one space of indent).
#[cfg(test)]
fn show(v: &Value) -> String {
    show_in(&Value::Null, v)
}

/// show, with the schema field the value sits at for key order.
pub(crate) fn show_in(field: &Value, v: &Value) -> String {
    match v {
        Value::Null => "empty".into(),
        Value::String(x) if x.is_empty() => "empty".into(),
        Value::String(x) => x.clone(),
        other => ordered(field, other, 0),
    }
}

fn op_label(op: &str) -> &'static str {
    match op {
        "set" => "Changed",
        "insert" => "Added",
        "remove" => "Removed",
        "image" => "Image",
        _ => "File",
    }
}

/// The draft's values by file, as the web's values.
fn values(draft: &Value) -> Value {
    let mut out = json!({});
    for f in arr(&draft["files"]) {
        out[s(&f, "path").as_ref()] = f["value"].clone();
    }
    out
}

fn content_file(content: &Value, path: &str) -> Option<Value> {
    arr(&content["files"]).into_iter().find(|f| s(f, "path") == path)
}

/// How a content change is named: by the draft's values where it has the
/// file, else the content's.
fn change_name(content: &Value, values: &Value, c: &Value) -> String {
    let path = s(c, "path");
    let file = content_file(content, &path).unwrap_or(Value::Null);
    let value = if values[path.as_ref()].is_null() { &file["value"] } else { &values[path.as_ref()] };
    describe(&file["schema"], value, &s(c, "pointer"))
}

/// The web's suggested commit message.
fn suggested(content: &Value, draft: &Value) -> String {
    let changes = arr(&draft["changes"]);
    if !content.is_object() || changes.is_empty() {
        return String::new();
    }
    let values = values(draft);
    let mut names: Vec<String> = vec![];
    for c in &changes {
        let n = change_name(content, &values, c).split(" › ").take(2).collect::<Vec<_>>().join(" › ");
        if !names.contains(&n) {
            names.push(n);
        }
    }
    if names.len() <= 3 {
        format!("Update {}", names.join(", "))
    } else {
        format!("Update {} items of website content", names.len())
    }
}

fn short(commit: &str) -> &str {
    &commit[..commit.len().min(7)]
}

fn image_name(r: &Value) -> String {
    s(r, "image").rsplit('/').next().unwrap_or_default().to_string()
}

/// A release on its way: the web's progress line, or None once it ended.
fn progress(r: &Value) -> Option<String> {
    let message = s(r, "message");
    match &*s(r, "state") {
        "publishing" => Some(format!("Publishing “{message}”: applying the changes to the latest version and committing them…")),
        "waiting" => Some(format!("Committed {}. Waiting for the site's CI to build the image of this commit…", short(&s(r, "commit")))),
        "deploying" => Some(format!("Deploying {} to the site's container…", image_name(r))),
        _ => None,
    }
}

/// The web's ReleaseResult: whether it went well, its title and words.
fn result_words(r: &Value) -> (bool, String, String) {
    let state = s(r, "state");
    let commit = s(r, "commit");
    let short = short(&commit);
    let message = s(r, "message");
    let ok = state == "committed" || state == "live";
    let title = if state == "live" {
        format!("Live: {short} runs on the site")
    } else if ok {
        format!("Committed {short}")
    } else if !commit.is_empty() {
        format!("Committed {short}, but not deployed")
    } else {
        "Nothing was published".into()
    };
    let detail = if state == "live" {
        format!("“{message}” is committed and its image {} is running.", image_name(r))
    } else if ok {
        format!("“{message}” is on the site's branch. The site has no container to deploy to, so it updates when its image is deployed.")
    } else {
        s(r, "error").into_owned()
    };
    (ok, title, detail)
}

fn plural(n: usize, one: &str) -> String {
    format!("{n} {one}{}", if n == 1 { "" } else { "s" })
}

// ---- Data ------------------------------------------------------------------------------

/// The chosen site, its content, its draft and a release being published,
/// with the pictures of the images the draft changes.
pub async fn extra(client: &wemanageit::Client) -> Value {
    let site = match sitecommon::load(client).await {
        Ok(v) => v,
        Err(e) => return json!({ "error": crate::pages::explain(&e), "site": null }),
    };
    if site.is_null() {
        return json!({ "error": "", "site": null });
    }
    let id = s(&site, "id").into_owned();
    let base = format!("/api/websites/sites/{}", enc(&id));
    let mut x = json!({ "error": "", "site": site });
    for (k, p) in [("content", "content"), ("draft", "draft"), ("releases", "releases")] {
        match client.call("GET", &format!("{base}/{p}"), &[], None).await {
            Ok(v) => x[k] = v,
            Err(e) => {
                if s(&x, "error").is_empty() {
                    x["error"] = json!(crate::pages::explain(&e));
                }
            }
        }
    }
    super::siteassets::read_pictures(client, &id, wanted(&x["draft"])).await;
    x
}

/// The pictures the draft's images need: the live one (unless new) and
/// the draft's.
fn wanted(draft: &Value) -> Vec<(String, bool)> {
    let mut out = vec![];
    for a in arr(&draft["assets"]) {
        let p = s(&a, "path").into_owned();
        if a["new"].as_bool() != Some(true) {
            out.push((p.clone(), false));
        }
        out.push((p, true));
    }
    out
}

pub fn demo_extra() -> Value {
    let site = sitecommon::demo_load();
    let id = s(&site, "id").into_owned();
    let d = demo_data();
    let at = |p: &str| d[format!("/websites/sites/{id}/{p}").as_str()].clone();
    let draft = if DEMO.with(|x| x.borrow().clone()) == "approved" { at("draft/review") } else { at("draft") };
    super::siteassets::demo_pictures(&id, wanted(&draft));
    json!({ "error": "", "site": site, "content": at("content"), "draft": draft, "releases": at("releases") })
}

/// `site-changes` is the Family Blog's draft waiting for review; `+approved`
/// after Approve; `+s2` the Bakery Shop's draft (the site changed since
/// it started); `+s3` the Club Newsletter with no changes; `+published`
/// the Bakery Shop after Publish (its release live) and `+published-log`
/// with what publishing did open.
pub fn demo_view(which: &str) {
    let site = match which {
        "s2" | "published" | "published-log" => "s2",
        "s3" => "s3",
        _ => "s1",
    };
    sitecommon::choose_id(site);
    DEMO.with(|x| *x.borrow_mut() = if which == "approved" { "approved".into() } else { String::new() });
    NOTE.with(|n| n.borrow_mut().clear());
    MESSAGE.with(|n| n.borrow_mut().clear());
    set_error("");
    set_busy(false);
    WATCHING.with(|w| w.borrow_mut().clear());
    LOG_OPEN.with(|l| *l.borrow_mut() = which == "published-log");
    let r = if which.starts_with("published") {
        arr(&demo_data()["/websites/sites/s2/releases"]).into_iter().find(|r| s(r, "id") == "r6").unwrap_or(Value::Null)
    } else {
        Value::Null
    };
    RELEASE.with(|x| *x.borrow_mut() = r);
}

fn page(app: &crate::App) -> Option<Value> {
    page_data(app).map(|(_, x)| x)
}

// ---- The panels ------------------------------------------------------------------------

fn krow(kind: i32, cells: Vec<KCell>) -> KRow {
    KRow { cells: super::model(cells), kind, ..Default::default() }
}

/// A part of a change in a ruled list: top and bottom of the list, a
/// rule above it, the item's last part.
fn part(kind: i32, cells: Vec<KCell>, top: bool, bottom: bool, rule: bool, end: bool) -> KRow {
    KRow { cells: super::model(cells), kind, on: top, off: bottom, pick: i32::from(rule) + 2 * i32::from(end), ..Default::default() }
}

fn tag(text: &str) -> KCell {
    t(text)
}

/// One item of a ruled list, as its parts.
fn item(rows: &mut Vec<KRow>, head: KCell, tag_text: &str, parts: Vec<(i32, Vec<KCell>)>, first: bool, last: bool) {
    let n = parts.len();
    rows.push(part(2, vec![head, tag(tag_text)], first, last && n == 0, !first, n == 0));
    for (i, (kind, cells)) in parts.into_iter().enumerate() {
        let end = i + 1 == n;
        rows.push(part(kind, cells, false, last && end, false, end));
    }
}

fn figure(caption: String, k: &str) -> KCell {
    let (img, missing) = picture(k);
    let mut c = t(caption);
    c.img = img;
    c.sub2 = missing.into();
    c
}

fn changes_sec(x: &Value, admin: bool) -> crate::KSec {
    let id = s(&x["site"], "id").into_owned();
    let draft = &x["draft"];
    let content = &x["content"];
    let changes = arr(&draft["changes"]);
    let images = arr(&draft["assets"]);
    let code = arr(&draft["code"]);
    let total = changes.len() + images.len() + code.len();
    let mut head = t(plural(total, "Change"));
    head.button = "Edit in Content".into();
    let mut rows = vec![krow(20, vec![head])];
    let mut first_block = true;
    let mut block = |rows: &mut Vec<KRow>| {
        rows.push(gap(if first_block { 13 } else { 20 }));
        first_block = false;
    };
    if !images.is_empty() {
        block(&mut rows);
        rows.push(heading("Images", 16));
        rows.push(gap(10));
        let n = images.len();
        for (i, a) in images.iter().enumerate() {
            let path = s(a, "path").into_owned();
            let new = a["new"].as_bool() == Some(true);
            let mut figs = vec![];
            if !new {
                figs.push(figure("Live".into(), &key(&id, &path, false)));
            }
            figs.push(figure(format!("Draft · {}", size_label(a["size"].as_i64().unwrap_or(0))), &key(&id, &path, true)));
            item(&mut rows, t(path).mono(), if new { "Added" } else { "Replaced" }, vec![(17, figs)], i == 0, i + 1 == n);
        }
    }
    if !code.is_empty() {
        block(&mut rows);
        rows.push(heading("Files", 16));
        rows.push(gap(10));
        let n = code.len();
        for (i, a) in code.iter().enumerate() {
            let new = a["new"].as_bool() == Some(true);
            let mut line = t(format!("Changed in Code · {}{}", size_label(a["size"].as_i64().unwrap_or(0)), if admin { " · " } else { "" }));
            if admin {
                line.button = "Compare in Code".into();
            }
            item(&mut rows, t(s(a, "path").into_owned()).mono(), if new { "Added" } else { "Changed" }, vec![(19, vec![line])], i == 0, i + 1 == n);
        }
    }
    // The content's changes, file by file, as the web's ChangeList.
    let values = values(draft);
    let mut files: Vec<String> = vec![];
    for c in &changes {
        let p = s(c, "path").into_owned();
        let op = s(c, "op");
        if op != "image" && op != "code" && !files.contains(&p) {
            files.push(p);
        }
    }
    for path in &files {
        block(&mut rows);
        let label = content_file(content, path).map(|f| s(&f, "label").into_owned()).filter(|l| !l.is_empty()).unwrap_or_else(|| path.clone());
        rows.push(krow(1, vec![t(label), t(path.clone())]));
        rows.push(gap(10));
        let mine: Vec<&Value> = changes.iter().filter(|c| s(c, "path") == path.as_str()).collect();
        let n = mine.len();
        let schema = content_file(content, path).map(|f| f["schema"].clone()).unwrap_or(Value::Null);
        for (i, c) in mine.iter().enumerate() {
            let op = s(c, "op");
            let field = field_at(&schema, &s(c, "pointer"));
            let mut diff = vec![];
            if op != "insert" {
                diff.push(t(show_in(&field, &c["before"])).tone(51));
            }
            if op != "remove" {
                diff.push(t(show_in(&field, &c["after"])).tone(52));
            }
            item(&mut rows, t(change_name(content, &values, c)), op_label(&op), vec![(18, diff)], i == 0, i + 1 == n);
        }
    }
    let mut k = sec("ch-list", 61, "");
    k.rows = super::model(rows);
    k
}

/// The buttons Review and Publish offers: (label, primary, icon, off).
fn buttons(state: &str, publisher: bool, note: &str) -> Vec<(&'static str, bool, &'static str, bool)> {
    let off = busy();
    let mut out = vec![];
    if state == "editing" {
        out.push(("Request Review", !publisher, "", off));
    }
    if state == "review" && publisher {
        out.push(("Approve", true, "M2 12a10 10 0 1 0 20 0a10 10 0 1 0-20 0 M9 12l2 2 4-4", off));
        out.push(("Send Back", false, "", off || note.trim().is_empty()));
    }
    if state == "review" {
        out.push(("Withdraw Request", false, "", off));
    }
    if state == "approved" {
        out.push(("Withdraw Approval", false, "", off));
    }
    if publisher && (state == "editing" || state == "approved") {
        out.push(("Publish", true, "M9 12a3 3 0 1 0 6 0a3 3 0 1 0-6 0 M3 12h6 M15 12h6", off));
    }
    out
}

/// Buttons in lines as the web's wrapping row in its 326-pixel column.
fn button_lines(list: Vec<(&'static str, bool, &'static str, bool)>) -> Vec<Vec<KCell>> {
    let mut lines: Vec<Vec<KCell>> = vec![];
    let mut used = 0.0f32;
    for (label, primary, icon, off) in list {
        let w = label.chars().count() as f32 * 8.3 + 34.0 + if icon.is_empty() { 0.0 } else { 26.0 };
        if lines.is_empty() || used + 10.0 + w > 326.0 {
            lines.push(vec![]);
            used = w;
        } else {
            used += 10.0 + w;
        }
        let mut c = t(label).tone(i32::from(primary));
        c.lead = icon.into();
        c.on = off;
        if let Some(l) = lines.last_mut() {
            l.push(c);
        }
    }
    lines
}

fn publish_sec(x: &Value) -> crate::KSec {
    let draft = &x["draft"];
    let publisher = s(&x["site"], "role") != "editor";
    let state = s(draft, "reviewState").into_owned();
    let note = NOTE.with(|n| n.borrow().clone());
    let (label, tone) = match state.as_str() {
        "review" => ("Waiting for review", 2),
        "approved" => ("Approved", 1),
        "publishing" => ("Publishing", 0),
        _ => ("Draft", 0),
    };
    let by = match state.as_str() {
        "review" => format!("Requested by {}", s(draft, "requestedBy")),
        "approved" => format!("Approved by {}", s(draft, "approvedBy")),
        "editing" if !s(draft, "updatedBy").is_empty() => format!("Last edit by {}", s(draft, "updatedBy")),
        _ => String::new(),
    };
    let mut rows = vec![heading("Review and Publish", 18), gap(14), krow(5, vec![t(label).tone(tone), t(by)]), gap(16)];
    let review_note = s(draft, "reviewNote");
    if !review_note.is_empty() {
        rows.push(krow(3, vec![t(review_note.into_owned())]));
        rows.push(gap(20));
    }
    if s(draft, "headCommit") != s(draft, "baseCommit") {
        rows.push(krow(
            4,
            vec![t("The site changed since this draft started. Publishing applies these changes to the latest version and stops if someone else changed the same values.")],
        ));
        rows.push(gap(20));
    }
    if state == "editing" || state == "review" {
        let back = state == "review" && publisher;
        let mut field = KRow { kind: 6, pick: 1, ..Default::default() };
        field.cells = super::model(vec![
            t(if back { "Note to the editor" } else { "Note for the reviewer" }).sub2(note.clone()),
            t(if back { "Required when sending changes back." } else { "Optional." }),
        ]);
        rows.push(field);
        rows.push(gap(20));
    }
    if publisher && state != "publishing" {
        let message = MESSAGE.with(|m| m.borrow().clone());
        rows.push(krow(6, vec![t("Commit message").sub(suggested(&x["content"], draft)).sub2(message), t("Describes the change in the site's history.")]));
        rows.push(gap(20));
    }
    for (i, line) in button_lines(buttons(&state, publisher, &note)).into_iter().enumerate() {
        if i > 0 {
            rows.push(gap(10));
        }
        rows.push(krow(7, line));
    }
    rows.push(gap(12));
    let approved = state == "approved";
    let help = match (publisher, approved) {
        (true, true) => "Publishing commits these changes with the approval recorded.",
        (true, false) => "Publishing changes nobody approved records you as the approver.",
        (false, true) => "A publisher can now publish these changes.",
        (false, false) => "A publisher approves and publishes your changes.",
    };
    rows.push(krow(8, vec![t(help)]));
    let mut k = sec("ch-publish", 61, "");
    k.rows = super::model(rows);
    k
}

fn result_sec(r: &Value) -> crate::KSec {
    let (ok, title, detail) = result_words(r);
    let mut head = t(title).sub(detail).tone(if ok { 1 } else { 3 });
    head.button = "See Releases".into();
    let mut rows = vec![krow(13, vec![head])];
    let log = s(r, "log");
    if !log.is_empty() {
        let open = LOG_OPEN.with(|l| *l.borrow());
        rows.push(gap(36));
        let mut d = krow(14, vec![t("What Publishing and Deploying Did")]);
        d.on = open;
        rows.push(d);
        if open {
            rows.push(gap(26));
            rows.push(krow(15, log.lines().map(t).collect()));
        }
    }
    let mut k = sec("ch-result", 61, "");
    k.rows = super::model(rows);
    k
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{notice, one, two_own};
    let (_, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(CHANGES.title.into());
    let site = &x["site"];
    let mut bands = vec![];
    let mut error = ERROR.with(|e| e.borrow().clone());
    if error.is_empty() {
        error = s(&x, "error").into_owned();
    }
    let branch =
        [s(&x["content"], "branch"), s(site, "branch")].into_iter().find(|b| !b.is_empty()).map_or("the site's branch".to_string(), |b| b.into_owned());
    let meta = format!("Review the draft field by field. Publishing makes one commit to {branch}.");
    if !error.is_empty() {
        bands.push(one(notice(&error, 3)));
    }
    if site.is_null() {
        if error.is_empty() && x.is_object() {
            bands.push(one(notice(sitecommon::NO_SITE, 0)));
        }
    } else if !x["draft"].is_object() || !x["content"].is_object() {
        if error.is_empty() {
            let mut k = sec("ch-loading", 5, "");
            k.rows = super::model(vec![crate::kube::row(vec![t("Reading the draft…").tone(23)])]);
            bands.push(one(k));
        }
    } else {
        // A release being published when the page was read is followed,
        // as the web's.
        let mut r = release();
        if r.is_null() {
            if let Some(running) = arr(&x["releases"]).into_iter().find(|r| s(r, "state") == "publishing") {
                follow(&s(site, "id"), &s(&running, "id"));
                r = running;
            }
        }
        if !r.is_null() {
            if let Some(words) = progress(&r) {
                let mut k = notice(&words, 0);
                k.id = "ch-progress".into();
                k.buttons = super::model(vec![crate::kube::act("ch-releases", "Follow in Releases", false)]);
                bands.push(one(k));
            } else {
                bands.push(one(result_sec(&r)));
            }
        }
        let draft = &x["draft"];
        let total = arr(&draft["changes"]).len() + arr(&draft["assets"]).len() + arr(&draft["code"]).len();
        if total == 0 {
            if r.is_null() {
                let mut e = sec("ch-empty", 14, "No Changes in the Draft");
                e.foot = true;
                e.note = "Changes made in Content collect here for review before they are published.".into();
                e.buttons = super::model(vec![crate::kube::act("ch-edit", "Edit Content", false)]);
                bands.push(one(e));
            }
        } else {
            bands.push(two_own(changes_sec(&x, super::is_admin(st)), publish_sec(&x), 0.655));
        }
    }
    crate::panels::show(st, "site-changes", &meta, vec![], bands);
    // The branch in code, as the web's.
    let part = |text: &str, tone: i32| crate::MetaPart { text: text.into(), tone };
    if branch != "the site's branch" {
        st.set_list_meta(super::model(vec![part("Review the draft field by field. Publishing makes one commit to", -1), part(&branch, -2), part(".", -1)]));
    }
}

// ---- Clicks ----------------------------------------------------------------------------

/// Opens a page of the Websites area by its name.
fn open(app: &Rc<crate::App>, name: &str) {
    if let Some(i) = crate::nav::ITEMS.iter().position(|it| it.page == name) {
        app.open_item(i);
    }
}

fn done(app: &crate::App, r: Result<Value, String>) {
    set_busy(false);
    match r {
        Ok(v) => {
            NOTE.with(|n| n.borrow_mut().clear());
            set_error("");
            if let Some(id) = v["release"].as_str() {
                let site = sitecommon::site_id();
                follow(&site, id);
            }
            again(app);
        }
        Err(e) => {
            set_error(&e);
            app.render();
        }
    }
}

fn send(app: &crate::App, path: String, body: Value) {
    let Some(client) = app.client() else { return };
    set_busy(true);
    set_error("");
    app.render();
    app.rt.spawn(async move {
        let r = client.call("POST", &path, &[], Some(body)).await.map_err(|e| crate::pages::explain(&e));
        crate::on_ui(move |app, _| done(app, r));
    });
}

fn review(app: &crate::App, x: &Value, action: &str) {
    let note = NOTE.with(|n| n.borrow().clone());
    let path = format!("/api/websites/sites/{}/draft/review", enc(&s(&x["site"], "id")));
    send(app, path, json!({ "version": x["draft"]["version"], "action": action, "note": note }));
}

fn publish(app: &crate::App, x: &Value) {
    let typed = MESSAGE.with(|m| m.borrow().trim().to_string());
    let message = if typed.is_empty() { suggested(&x["content"], &x["draft"]) } else { typed };
    let path = format!("/api/websites/sites/{}/publish", enc(&s(&x["site"], "id")));
    MESSAGE.with(|m| m.borrow_mut().clear());
    send(app, path, json!({ "version": x["draft"]["version"], "message": message }));
}

/// Follows a release, reading the site's releases each second while it is
/// on its way, then the draft again, as the web's watch.
fn follow(site: &str, id: &str) {
    if WATCHING.with(|w| *w.borrow() == id) {
        return;
    }
    WATCHING.with(|w| *w.borrow_mut() = id.to_string());
    tick(site.to_string(), id.to_string(), false);
}

fn tick(site: String, id: String, wait: bool) {
    let Some(app) = crate::APP.with(|a| a.borrow().clone()) else { return };
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        if wait {
            tokio::time::sleep(std::time::Duration::from_secs(1)).await;
        }
        let path = format!("/api/websites/sites/{}/releases", enc(&site));
        let r = client.call("GET", &path, &[], None).await.map_err(|e| crate::pages::explain(&e));
        crate::on_ui(move |app, _| {
            // A newer release, or another site, is followed now.
            if WATCHING.with(|w| *w.borrow() != id) {
                return;
            }
            match r {
                Ok(list) => {
                    let found = arr(&list).into_iter().find(|x| s(x, "id") == id).unwrap_or(Value::Null);
                    let going = matches!(&*s(&found, "state"), "publishing" | "waiting" | "deploying");
                    RELEASE.with(|x| *x.borrow_mut() = found);
                    if going {
                        app.render();
                        tick(site, id, true);
                    } else {
                        WATCHING.with(|w| w.borrow_mut().clear());
                        again(app);
                    }
                }
                Err(e) => {
                    WATCHING.with(|w| w.borrow_mut().clear());
                    set_error(&e);
                    app.render();
                }
            }
        });
    });
}

pub fn header(_app: &crate::App, _id: &str) -> bool {
    false
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some(x) = page(app) else { return };
    match (sid, id) {
        ("ch-empty", "ch-edit") => open(app, "Content"),
        ("ch-progress", "ch-releases") | ("ch-result", "button") => open(app, "Releases"),
        ("ch-result", "toggle") => {
            LOG_OPEN.with(|l| {
                let now = !*l.borrow();
                *l.borrow_mut() = now;
            });
            app.render();
        }
        ("ch-list", "button") => open(app, "Content"),
        ("ch-list", "link") => open(app, "Code"),
        ("ch-publish", "button") if !busy() => {
            let k = publish_sec(&x);
            let label =
                k.rows.row_data(row.max(0) as usize).and_then(|r| r.cells.row_data(item.max(0) as usize)).map(|c| c.text.to_string()).unwrap_or_default();
            match label.as_str() {
                "Request Review" => review(app, &x, "request"),
                "Approve" => review(app, &x, "approve"),
                "Send Back" => {
                    if !NOTE.with(|n| n.borrow().trim().is_empty()) {
                        review(app, &x, "reject");
                    }
                }
                "Withdraw Request" | "Withdraw Approval" => review(app, &x, "withdraw"),
                "Publish" => {
                    // A new publish follows its own release.
                    RELEASE.with(|r| *r.borrow_mut() = Value::Null);
                    LOG_OPEN.with(|l| *l.borrow_mut() = false);
                    publish(app, &x);
                }
                _ => {}
            }
        }
        _ => {}
    }
}

/// No choices in the panels.
pub fn pick(_app: &crate::App, _sid: &str, _id: &str, _i: i32) {}

/// Typing the note or the commit message.
pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    if sid != "ch-publish" {
        return;
    }
    let Some(x) = page(app) else { return };
    let k = publish_sec(&x);
    let label = k.rows.row_data(row.max(0) as usize).and_then(|r| r.cells.row_data(0)).map(|c| c.text.to_string()).unwrap_or_default();
    if label == "Commit message" {
        MESSAGE.with(|m| *m.borrow_mut() = text.to_string());
    } else {
        let was_empty = NOTE.with(|n| n.borrow().trim().is_empty());
        NOTE.with(|n| *n.borrow_mut() = text.to_string());
        // Send Back turns on and off with the note.
        if was_empty == text.trim().is_empty() {
            return;
        }
    }
    if label != "Commit message" {
        app.render();
    }
}

/// No dialogs: everything happens in the page.
pub fn demo_form(_id: &str) -> Option<crate::forms::Form> {
    None
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static CHANGES: Spec = Spec {
    slug: "site-changes",
    crumb: "Websites › Changes",
    title: "Changes",
    description: "Review the draft field by field. Publishing makes one commit to the site's branch.",
    tab_names: &[],
    // The tab's list goes unused: the page reads its own (extra).
    tabs: &[Tab {
        path: "/api/websites/sites",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Change", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No changes.",
        body: None,
        chart: None,
        demo: || json!([[]]),
    }],
    web: "/#Changes",
    live: "",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    fn posts() -> (Value, Value) {
        let schema = json!({"type": "object", "fields": [{"key": "posts", "label": "Posts", "type": "list", "title": "title", "item": {"label": "Post", "type": "object", "fields": [{"key": "summary", "label": "Summary", "type": "text"}]}}]});
        let value = json!({"posts": [{"title": "Spring"}, {"title": ""}]});
        (schema, value)
    }

    #[test]
    fn names_changes_as_the_web() {
        let (schema, value) = posts();
        assert_eq!(describe(&schema, &value, "/posts/0/summary"), "Posts › Spring › Summary");
        assert_eq!(describe(&schema, &value, "/posts/1/summary"), "Posts › Post 2 › Summary");
        assert_eq!(describe(&schema, &value, "/posts/-"), "Posts › New post");
        assert_eq!(describe(&schema, &value, ""), "Whole file");
        assert_eq!(describe(&Value::Null, &Value::Null, "/a~1b/c"), "a/b › c");
        assert_eq!(show(&Value::Null), "empty");
        assert_eq!(show(&json!("")), "empty");
        assert_eq!(show(&json!(5.2)), "5.2");
        assert_eq!(show(&json!({"a": 1})), "{\n \"a\": 1\n}");
        let post = field_at(&schema, "/posts/-");
        assert_eq!(s(&post, "label"), "Post");
        let entry = json!({"summary": "S", "title": "T", "extra": [1]});
        assert_eq!(
            show_in(&json!({"fields": [{"key": "title"}, {"key": "summary"}]}), &entry),
            "{\n \"title\": \"T\",\n \"summary\": \"S\",\n \"extra\": [\n  1\n ]\n}"
        );
        assert_eq!(op_label("insert"), "Added");
    }

    #[test]
    fn suggests_a_message() {
        let (schema, value) = posts();
        let content = json!({"files": [{"path": "p.json", "schema": schema, "value": value}]});
        let one = json!({"changes": [{"path": "p.json", "pointer": "/posts/0/summary"}], "files": []});
        assert_eq!(suggested(&content, &one), "Update Posts › Spring");
        let none = json!({"changes": []});
        assert_eq!(suggested(&content, &none), "");
    }

    #[test]
    fn release_words() {
        let live = json!({"state": "live", "commit": "4be7a90c12d5", "message": "Spring Prices", "image": "registry.lan/shop:4be7a90"});
        assert_eq!(result_words(&live).1, "Live: 4be7a90 runs on the site");
        assert_eq!(result_words(&live).2, "“Spring Prices” is committed and its image shop:4be7a90 is running.");
        let failed = json!({"state": "failed", "commit": "", "error": "The draft changed"});
        assert_eq!(result_words(&failed), (false, "Nothing was published".to_string(), "The draft changed".to_string()));
        assert!(progress(&live).is_none());
        assert_eq!(
            progress(&json!({"state": "waiting", "commit": "abcdef123"})).unwrap(),
            "Committed abcdef1. Waiting for the site's CI to build the image of this commit…"
        );
    }

    #[test]
    fn buttons_wrap_as_the_web() {
        let lines = button_lines(buttons("review", true, ""));
        assert_eq!(lines.len(), 2);
        assert_eq!(lines[0].len(), 2);
        let lines = button_lines(buttons("editing", true, ""));
        assert_eq!(lines.len(), 1);
        assert_eq!(buttons("editing", false, "")[0], ("Request Review", true, "", false));
    }
}
