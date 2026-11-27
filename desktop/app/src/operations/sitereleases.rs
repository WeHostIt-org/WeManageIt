//! Releases (Websites), as the web's page: what was published to the
//! chosen site, newest first, with its commit, who published it, when and
//! its state. Opening a release shows its image, the changes it carried
//! and what publishing and deploying did; publishers deploy one again (Go
//! Back to This Release for one that was replaced), natively.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use super::sitecommon;
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{row, sec, t, Cx};
use crate::{KCell, KRow, TableCell};

const RIGHT: &str = "M9 18l6-6-6-6";
const DOWN: &str = "M6 9l6 6 6-6";
const ROTATE: &str = "M3 12a9 9 0 1 0 9-9a9.75 9.75 0 0 0-6.74 2.74L3 8 M3 3v5h5";

#[derive(Default)]
struct Open {
    /// The release opened (the web's expanded row), and whether its log is.
    id: String,
    log: bool,
}

thread_local! {
    static OPEN: RefCell<Open> = RefCell::new(Open::default());
}

fn enc(x: &str) -> String {
    crate::search::encode(x)
}

// ---- Data ------------------------------------------------------------------------------

/// The chosen site, its releases and its content (to name the changes).
pub async fn extra(client: &wemanageit::Client) -> Value {
    let get = |p: String| async move { client.call("GET", &p, &[], None).await };
    let error = match sitecommon::load(client).await {
        Ok(_) => String::new(),
        Err(e) => crate::pages::explain(&e),
    };
    let site = sitecommon::site();
    let id = enc(&s(&site, "id"));
    let mut x = json!({ "site": site, "error": error });
    if !id.is_empty() {
        x["releases"] = match get(format!("/api/websites/sites/{id}/releases")).await {
            Ok(v) => v,
            Err(e) => json!({ "error": crate::pages::explain(&e) }),
        };
        x["content"] = get(format!("/api/websites/sites/{id}/content")).await.unwrap_or(Value::Null);
    }
    x
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let site = sitecommon::demo_load();
    let id = s(&site, "id").into_owned();
    json!({
        "site": site,
        "error": "",
        "releases": d[format!("/websites/sites/{id}/releases").as_str()],
        "content": d[format!("/websites/sites/{id}/content").as_str()],
    })
}

/// `site-releases+open` opens the live release, `+back` a replaced one,
/// `+failed` the failed one (its log open); `+s2` and `+s3` choose that
/// site.
pub fn demo_view(which: &str) {
    sitecommon::choose_id(match which {
        "s2" | "s3" => which,
        _ => "s1",
    });
    let (id, log) = match which {
        "open" | "again" => ("r4", false),
        "back" => ("r2", false),
        "failed" => ("r3", true),
        _ => ("", false),
    };
    OPEN.with(|o| *o.borrow_mut() = Open { id: id.into(), log });
}

fn page(app: &crate::App) -> Option<Value> {
    page_data(app).map(|(_, x)| x)
}

// ---- Words, as the web's -------------------------------------------------------------

/// The web's releaseStates: the words and a Badge tone (11 good, 12
/// warning, 13 bad, 14 neutral).
pub(crate) fn state_badge(st: &str) -> (&'static str, i32) {
    match st {
        "publishing" => ("Publishing", 12),
        "committed" => ("Committed", 14),
        "waiting" => ("Waiting for Image", 12),
        "deploying" => ("Deploying", 12),
        "live" => ("Live", 11),
        "replaced" => ("Replaced", 14),
        _ => ("Failed", 13),
    }
}

pub(crate) fn in_progress(r: &Value) -> bool {
    matches!(s(r, "state").as_ref(), "publishing" | "waiting" | "deploying")
}

fn deployable(site: &Value) -> bool {
    !s(site, "environmentId").is_empty() && !s(site, "container").is_empty() && !s(site, "image").is_empty()
}

/// The web's toLocaleString.
pub(crate) fn when(at: &str) -> String {
    super::schedules::local(at, "%-m/%-d/%Y, %-I:%M:%S %p")
}

fn short(commit: &str) -> String {
    commit.chars().take(7).collect()
}

/// The web's describe: a change named by its field labels and record
/// titles, such as Posts › Spring in the garden › Title.
pub(crate) fn describe(schema: &Value, value: &Value, pointer: &str) -> String {
    let mut out = vec![];
    let mut field = schema.clone();
    let mut path = String::new();
    for raw in pointer.split('/').skip(1) {
        let t = raw.replace("~1", "/").replace("~0", "~");
        path.push('/');
        path.push_str(&t.replace('~', "~0").replace('/', "~1"));
        if s(&field, "type") == "list" {
            let item = field["item"].clone();
            let label = s(&item, "label").into_owned();
            let title = field["title"].as_str().and_then(|k| value.pointer(&path).and_then(|r| r[k].as_str())).filter(|x| !x.is_empty()).map(str::to_string);
            out.push(match title {
                Some(x) => x,
                None if t == "-" => format!("New {}", if label.is_empty() { "item".into() } else { label.to_lowercase() }),
                None => format!("{} {}", if label.is_empty() { "Item" } else { &label }, t.parse::<i64>().map_or(0, |n| n + 1)),
            });
            field = item;
        } else {
            let next = arr(&field["fields"]).into_iter().find(|f| s(f, "key") == t);
            out.push(next.as_ref().map(|n| s(n, "label").into_owned()).filter(|l| !l.is_empty()).unwrap_or_else(|| t.clone()));
            field = next.unwrap_or(Value::Null);
        }
    }
    if out.is_empty() {
        "Whole file".into()
    } else {
        out.join(" › ")
    }
}

/// The web's show: a value as words.
pub(crate) fn show(v: &Value) -> String {
    match v {
        Value::Null => "empty".into(),
        Value::String(x) if x.is_empty() => "empty".into(),
        Value::String(x) => x.clone(),
        other => {
            let mut out = Vec::new();
            let mut ser = serde_json::Serializer::with_formatter(&mut out, serde_json::ser::PrettyFormatter::with_indent(b" "));
            if serde::Serialize::serialize(other, &mut ser).is_ok() {
                String::from_utf8(out).unwrap_or_default()
            } else {
                other.to_string()
            }
        }
    }
}

fn op_label(op: &str) -> &'static str {
    match op {
        "insert" => "Added",
        "remove" => "Removed",
        "image" => "Image",
        "code" => "File",
        _ => "Changed",
    }
}

// ---- The page --------------------------------------------------------------------------

fn blk(kind: i32, cells: Vec<KCell>) -> KRow {
    let mut r = row(cells);
    r.kind = kind;
    r
}

fn space(px: i32) -> KRow {
    let mut r = blk(99, vec![t("")]);
    r.pick = px;
    r
}

fn release_row(r: &Value, open: bool) -> KRow {
    let n = arr(&r["changes"]).len();
    let mut what = t(s(r, "message").into_owned()).link().sub(format!("{n} change{}", if n == 1 { "" } else { "s" }));
    what.lead = if open { DOWN } else { RIGHT }.into();
    let commit = s(r, "commit");
    let author = s(r, "author").into_owned();
    let approved = s(r, "approvedBy");
    let by = if !approved.is_empty() && approved != author { t(author).sub(format!("approved by {approved}")) } else { t(author) };
    let (word, tone) = state_badge(&s(r, "state"));
    let mut out = row(vec![what, if commit.is_empty() { t("—") } else { t(short(&commit)).mono() }, by, t(when(&s(r, "createdAt"))), t(word).tone(tone)]);
    if s(r, "state") == "live" {
        out.kind = 40;
    }
    out
}

/// The changes a release carried, as the web's ChangeList: images, then
/// files, then each content file's changes field by field.
pub(crate) fn change_blocks(changes: &[Value], content: &Value) -> Vec<KRow> {
    let mut out = vec![];
    let edge = |r: &mut KRow, i: usize, n: usize, last_part: bool| {
        r.on = i == 0;
        r.off = i + 1 == n && last_part;
        r.pick = i32::from(i > 0) + if last_part { 2 } else { 0 };
    };
    for (op, title) in [("image", "Images"), ("code", "Files")] {
        let list: Vec<&Value> = changes.iter().filter(|c| s(c, "op") == op).collect();
        if list.is_empty() {
            continue;
        }
        if !out.is_empty() {
            out.push(space(16));
        }
        out.push(blk(1, vec![t(title)]));
        out.push(space(10));
        for (i, c) in list.iter().enumerate() {
            let tag = if c["before"].is_null() {
                "Added"
            } else if op == "image" {
                "Replaced"
            } else {
                "Changed"
            };
            let mut what = t(s(c, "path").into_owned());
            what.mono = true;
            let mut r = blk(2, vec![what, t(tag)]);
            edge(&mut r, i, list.len(), true);
            out.push(r);
        }
    }
    let mut files: Vec<String> = vec![];
    for c in changes.iter().filter(|c| !matches!(s(c, "op").as_ref(), "image" | "code")) {
        let p = s(c, "path").into_owned();
        if !files.contains(&p) {
            files.push(p);
        }
    }
    for path in files {
        let file = arr(&content["files"]).into_iter().find(|f| s(f, "path") == path).unwrap_or(Value::Null);
        if !out.is_empty() {
            out.push(space(16));
        }
        let label = if file.is_null() { path.clone() } else { s(&file, "label").into_owned() };
        out.push(blk(1, vec![t(label), t(path.clone())]));
        out.push(space(10));
        let list: Vec<&Value> = changes.iter().filter(|c| s(c, "path") == path).collect();
        for (i, c) in list.iter().enumerate() {
            let op = s(c, "op");
            let mut head = blk(2, vec![t(describe(&file["schema"], &file["value"], &s(c, "pointer"))), t(op_label(&op))]);
            edge(&mut head, i, list.len(), false);
            head.pick = i32::from(i > 0);
            out.push(head);
            let mut values = vec![];
            if op != "insert" {
                values.push(t(show(&c["before"])).tone(51));
            }
            if op != "remove" {
                values.push(t(show(&c["after"])).tone(52));
            }
            let mut v = blk(18, values);
            v.off = i + 1 == list.len();
            v.pick = 2;
            out.push(v);
        }
    }
    out
}

fn detail_sec(x: &Value, r: &Value, busy: bool) -> crate::KSec {
    let site = &x["site"];
    let mut rows = vec![];
    // Why it failed, in the web's red notice over the details.
    if !s(r, "error").is_empty() {
        rows.push(blk(4, vec![t(s(r, "error").into_owned()).tone(3)]));
        rows.push(space(16));
    }
    if !s(r, "image").is_empty() {
        let fact = |label: &str, value: String, mono: bool| {
            let mut v = t(value);
            v.mono = mono;
            let mut f = blk(10, vec![t(label), v]);
            f.pick = 84;
            f
        };
        rows.push(fact("Image", s(r, "image").into_owned(), true));
        rows.push(space(8));
        rows.push(fact("Digest", s(r, "digest").into_owned(), true));
        if !s(r, "deployedAt").is_empty() {
            rows.push(space(8));
            rows.push(fact("Went Live", when(&s(r, "deployedAt")), false));
        }
        rows.push(space(16));
    }
    rows.extend(change_blocks(&arr(&r["changes"]), &x["content"]));
    if !s(r, "log").is_empty() {
        let open = OPEN.with(|o| o.borrow().log) || in_progress(r);
        rows.push(space(16));
        let mut d = blk(14, vec![t("What Publishing and Deploying Did")]);
        d.on = open;
        rows.push(d);
        if open {
            rows.push(space(8));
            rows.push(blk(15, vec![t(s(r, "log").into_owned())]));
        }
    }
    if s(site, "role") != "editor" && deployable(site) && !s(r, "commit").is_empty() && !in_progress(r) {
        rows.push(space(16));
        let mut b = t(if s(r, "state") == "replaced" { "Go Back to This Release" } else { "Deploy Again" });
        b.lead = ROTATE.into();
        b.on = busy;
        rows.push(blk(7, vec![b]));
        if busy {
            rows.push(space(6));
            rows.push(blk(8, vec![t("Another release is in progress.")]));
        }
    }
    let mut k = sec("re-detail", 61, "");
    k.rows = super::model(rows);
    k
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{notice, one};
    let (_, x) = data(p);
    sitecommon::picker(st);
    // The web shows no trail over the Websites pages.
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(SITE_RELEASES.title.into());
    let site = &x["site"];
    let mut bands = vec![];
    let error = s(&x, "error");
    if !error.is_empty() {
        bands.push(one(notice(&error, 3)));
    }
    if !site.is_object() {
        if error.is_empty() {
            bands.push(one(notice(sitecommon::NO_SITE, 0)));
        }
        return crate::panels::show(st, "site-releases", SITE_RELEASES.description, vec![], bands);
    }
    let releases = arr(&x["releases"]);
    let live = releases.iter().find(|r| s(r, "state") == "live");
    let description = match live {
        Some(r) => format!("{} runs {}, released {}.", s(site, "container"), s(r, "image").rsplit('/').next().unwrap_or_default(), when(&s(r, "updatedAt"))),
        None => SITE_RELEASES.description.to_string(),
    };
    if x["releases"]["error"].is_string() {
        bands.push(one(notice(&s(&x["releases"], "error"), 3)));
    }
    if !deployable(site) {
        let mut words = "Releases are committed only: the site has no server, container and image to deploy to.".to_string();
        if s(site, "role") == "admin" {
            words.push_str(" Set them in the site's connection.");
        }
        bands.push(one(notice(&words, 0)));
    }
    if x["releases"].is_array() && releases.is_empty() {
        let mut e = sec("re-empty", 14, "Nothing Published Yet");
        e.note = "Changes published from the Changes page appear here with their commit and deployment.".into();
        bands.push(one(e));
    } else if !releases.is_empty() {
        let open = OPEN.with(|o| o.borrow().id.clone());
        let busy = releases.iter().any(in_progress);
        let at = releases.iter().position(|r| s(r, "id") == open);
        let columns = ["Change", "Commit", "Published By", "When", "State"];
        let widths = [0.37, 0.105, 0.16, 0.21, 0.155];
        let upto = at.map_or(releases.len(), |i| i + 1);
        let head = crate::kube::table(
            sec("re-list", 0, ""),
            &columns,
            &widths,
            releases[..upto].iter().map(|r| release_row(r, at.is_some_and(|i| s(r, "id") == s(&releases[i], "id")))).collect(),
        );
        match at {
            Some(i) => {
                let mut parts = vec![head, detail_sec(&x, &releases[i], busy)];
                if i + 1 < releases.len() {
                    let mut rest =
                        crate::kube::table(sec("re-rest", 0, ""), &columns, &widths, releases[i + 1..].iter().map(|r| release_row(r, false)).collect());
                    rest.columns = slint::ModelRc::default();
                    parts.push(rest);
                }
                bands.push(crate::kube::joined(parts));
            }
            None => bands.push(one(head)),
        }
    }
    crate::panels::show(st, "site-releases", &description, vec![], bands);
}

// ---- Clicks ----------------------------------------------------------------------------

pub fn header(_app: &crate::App, _id: &str) -> bool {
    false
}

fn opened(x: &Value) -> Option<Value> {
    let id = OPEN.with(|o| o.borrow().id.clone());
    arr(&x["releases"]).into_iter().find(|r| s(r, "id") == id)
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some(x) = page(app) else { return };
    let releases = arr(&x["releases"]);
    let r = row.max(0) as usize;
    match (sid, id) {
        ("re-list" | "re-rest", "link") => {
            let at = releases.iter().position(|v| Some(s(v, "id")) == opened(&x).as_ref().map(|o| s(o, "id")));
            let i = if sid == "re-rest" { at.map_or(r, |a| a + 1 + r) } else { r };
            let Some(v) = releases.get(i) else { return };
            OPEN.with(|o| {
                let mut o = o.borrow_mut();
                o.id = if o.id == s(v, "id") { String::new() } else { s(v, "id").into_owned() };
                o.log = false;
            });
            app.render();
        }
        ("re-detail", "toggle") => {
            OPEN.with(|o| {
                let mut o = o.borrow_mut();
                o.log = !o.log;
            });
            app.render();
        }
        ("re-detail", "button") if item == 0 => {
            if let Some(v) = opened(&x) {
                app.open_form(deploy_form(&x["site"], &v));
            }
        }
        _ => {}
    }
}

pub fn pick(_app: &crate::App, _sid: &str, _id: &str, _i: i32) {}

pub fn edit(_app: &crate::App, _sid: &str, _row: i32, _text: &str) {}

/// Deploy Again, or Go Back to a replaced release: the web's confirm.
fn deploy_form(site: &Value, r: &Value) -> Form {
    let commit = short(&s(r, "commit"));
    let back = s(r, "state") == "replaced";
    let mut words = F::new("", "", FK::Note);
    words.item = 6;
    words.hint = format!(
        "{} is replaced with the image built from {commit}, keeping its settings and volumes. If the new container does not run, the image running now comes back.",
        s(site, "container")
    );
    let mut fields = vec![words];
    if back {
        let mut n = F::new("", "", FK::Note);
        n.item = 15;
        n.hint = "The site's content files on the branch stay as they are now; only the running image changes.".into();
        fields.push(n);
    }
    let title = if back { format!("Go Back to {commit}?") } else { format!("Deploy {commit} Again?") };
    let mut f = Form::new("re-deploy", &title, "POST", format!("/api/websites/sites/{}/releases/{}/deploy", enc(&s(site, "id")), enc(&s(r, "id"))), fields);
    f.submit = "Deploy".into();
    f.done = "Deploying the release.".into();
    f.saved = Some(again);
    f
}

pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    let find = |rid: &str| arr(&x["releases"]).into_iter().find(|r| s(r, "id") == rid);
    match id {
        "again" => find("r4").map(|r| deploy_form(&x["site"], &r)),
        "back" => find("r2").map(|r| deploy_form(&x["site"], &r)),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static SITE_RELEASES: Spec = Spec {
    slug: "site-releases",
    crumb: "Websites › Releases",
    title: "Releases",
    description: "Every published change is one commit to the site's branch, then the image built from it.",
    tab_names: &[],
    // The tab's list goes unused: the page reads its own (extra).
    tabs: &[Tab {
        path: "/api/websites/sites",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Release", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No releases.",
        body: None,
        chart: None,
        demo: || json!([[]]),
    }],
    web: "/#Releases",
    live: "",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn names_changes_as_the_web() {
        let schema = json!({"type": "object", "fields": [{"key": "posts", "label": "Posts", "type": "list", "title": "title",
            "item": {"label": "Post", "type": "object", "fields": [{"key": "title", "label": "Title", "type": "text"}]}}]});
        let value = json!({"posts": [{"title": "Spring in the garden"}, {"title": ""}]});
        assert_eq!(describe(&schema, &value, "/posts/0/title"), "Posts › Spring in the garden › Title");
        assert_eq!(describe(&schema, &value, "/posts/1"), "Posts › Post 2");
        assert_eq!(describe(&schema, &value, "/posts/-"), "Posts › New post");
        assert_eq!(describe(&schema, &value, ""), "Whole file");
        assert_eq!(describe(&Value::Null, &Value::Null, "/intro"), "intro");
        assert_eq!(show(&json!(null)), "empty");
        assert_eq!(show(&json!(4.8)), "4.8");
        assert_eq!(show(&json!({"a": 1})), "{\n \"a\": 1\n}");
        assert_eq!(state_badge("waiting"), ("Waiting for Image", 12));
    }

    #[test]
    fn confirms_as_the_web() {
        let site = json!({"id": "s1", "container": "blog"});
        let f = deploy_form(&site, &json!({"id": "r2", "state": "replaced", "commit": "41aa0e2b9d"}));
        assert_eq!(f.title, "Go Back to 41aa0e2?");
        assert_eq!(f.path, "/api/websites/sites/s1/releases/r2/deploy");
        assert_eq!(f.fields.len(), 2);
        let f = deploy_form(&site, &json!({"id": "r4", "state": "live", "commit": "9c1e4b27f0"}));
        assert_eq!(f.title, "Deploy 9c1e4b2 Again?");
    }
}
