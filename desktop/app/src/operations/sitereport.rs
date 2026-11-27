//! Onboarding Report (Websites), as the web's page: how the chosen site is
//! built and released and what needs attention, for the head of its
//! branch, with Check Again to read the repository afresh. A finding in a
//! content file opens Content (an editor, in the web view). Administrators
//! also see Content Extraction: proposing content files and adding a
//! proposal to the draft are native, then Changes opens; a proposed
//! file's changes (a diff editor) show in the web view.

use std::cell::RefCell;
use std::collections::HashSet;
use std::rc::Rc;
use std::sync::Mutex;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use super::sitecommon;
use super::sitereleases::{describe, when};
use crate::kube::{row, sec, t, Cx};
use crate::{KCell, KRow, TableCell};

const WARN: &str = "M21.73 18l-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3 M12 9v4 M12 17h.01";
const INFO: &str = "M2 12a10 10 0 1 0 20 0a10 10 0 1 0-20 0 M12 16v-4 M12 8h.01";
const SPARKLES: &str = "M9.94 15.5A2 2 0 0 0 8.5 14.06l-6.13-1.58a.5.5 0 0 1 0-.96L8.5 9.94A2 2 0 0 0 9.94 8.5l1.58-6.13a.5.5 0 0 1 .96 0L14.06 8.5A2 2 0 0 0 15.5 9.94l6.13 1.58a.5.5 0 0 1 0 .96L15.5 14.06a2 2 0 0 0-1.44 1.44l-1.58 6.13a.5.5 0 0 1-.96 0z M20 3v4 M22 5h-4 M4 17v2 M5 18H3";

/// Check Again: the next read asks Core to read the repository afresh.
static REFRESH: Mutex<bool> = Mutex::new(false);

#[derive(Default)]
struct Shown {
    /// Findings listed together whose list is open, by title.
    groups: HashSet<String>,
    /// Content Extraction's lists: left out, and read.
    rejected: bool,
    read: bool,
}

thread_local! {
    static SHOWN: RefCell<Shown> = RefCell::new(Shown::default());
}

fn enc(x: &str) -> String {
    crate::search::encode(x)
}

// ---- Data ------------------------------------------------------------------------------

/// The chosen site, its report (read afresh after Check Again), its
/// content (to name findings) and, for administrators, its proposals.
pub async fn extra(client: &wemanageit::Client) -> Value {
    let get = |p: String| async move { client.call("GET", &p, &[], None).await };
    let error = match sitecommon::load(client).await {
        Ok(_) => String::new(),
        Err(e) => crate::pages::explain(&e),
    };
    let site = sitecommon::site();
    let id = enc(&s(&site, "id"));
    let mut x = json!({ "site": site, "error": error });
    if id.is_empty() {
        return x;
    }
    let fresh = REFRESH.lock().map(|mut r| std::mem::take(&mut *r)).unwrap_or(false);
    x["report"] = match get(format!("/api/websites/sites/{id}/report{}", if fresh { "?refresh=1" } else { "" })).await {
        Ok(v) => v,
        Err(e) => json!({ "error": crate::pages::explain(&e) }),
    };
    x["content"] = get(format!("/api/websites/sites/{id}/content")).await.unwrap_or(Value::Null);
    if s(&x["site"], "role") == "admin" {
        x["extractions"] = match get(format!("/api/websites/sites/{id}/extractions")).await {
            Ok(v) => v,
            Err(e) => json!({ "error": crate::pages::explain(&e) }),
        };
    }
    x
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let site = sitecommon::demo_load();
    let id = s(&site, "id").into_owned();
    let mut x = json!({
        "site": site,
        "error": "",
        "report": d[format!("/websites/sites/{id}/report").as_str()],
        "content": d[format!("/websites/sites/{id}/content").as_str()],
    });
    if s(&x["site"], "role") == "admin" {
        x["extractions"] = d[format!("/websites/sites/{id}/extractions").as_str()].clone();
    }
    x
}

/// `site-report+s2` (nothing to fix) and `+s3` choose that site; `+open`
/// opens the findings listed together and Content Extraction's lists.
pub fn demo_view(which: &str) {
    sitecommon::choose_id(match which {
        "s2" | "s3" => which,
        _ => "s1",
    });
    SHOWN.with(|x| {
        let mut x = x.borrow_mut();
        *x = Shown::default();
        if which == "open" {
            x.groups.insert("Images Without Alt Text".into());
            x.rejected = true;
            x.read = true;
        }
    });
}

fn page(app: &crate::App) -> Option<Value> {
    page_data(app).map(|(_, x)| x)
}

// ---- Findings --------------------------------------------------------------------------

/// The findings, warnings first, those with the same title together.
fn groups(report: &Value) -> Vec<(String, Vec<Value>)> {
    let all = arr(&report["findings"]);
    let mut out: Vec<(String, Vec<Value>)> = vec![];
    for f in all.iter().filter(|f| s(f, "severity") == "warn").chain(all.iter().filter(|f| s(f, "severity") != "warn")) {
        let title = s(f, "title").into_owned();
        match out.iter_mut().find(|g| g.0 == title) {
            Some(g) => g.1.push(f.clone()),
            None => out.push((title, vec![f.clone()])),
        }
    }
    out
}

/// Where a finding is: its field by label in its content file, or its
/// file and pointer.
fn whereabouts(f: &Value, content: &Value) -> String {
    let file = s(f, "file");
    if file.is_empty() {
        return String::new();
    }
    match arr(&content["files"]).into_iter().find(|c| s(c, "path") == file) {
        Some(c) => describe(&c["schema"], &c["value"], &s(f, "pointer")),
        None => format!("{file}{}", s(f, "pointer")),
    }
}

fn findings_sec(x: &Value) -> crate::KSec {
    let report = &x["report"];
    let all = arr(&report["findings"]);
    let warnings = all.iter().filter(|f| s(f, "severity") == "warn").count();
    let title = if warnings == 0 { "Nothing to Fix".to_string() } else { format!("{warnings} Warning{}", if warnings == 1 { "" } else { "s" }) };
    let mut k = sec("rp-findings", 2, &title);
    k.meta = format!("Checked {}", when(&s(report, "generatedAt"))).into();
    if all.is_empty() {
        k.note = "The build, release and content checks found nothing to act on.".into();
        return k;
    }
    k.rows = super::model(finding_rows(x).into_iter().map(|(r, _)| r).collect::<Vec<_>>());
    k
}

/// The findings' rows, each with the group it opens: a group's own row, then
/// its items when Show All is open, each a row of its own as the web's list
/// (the path in bold, the reason under it).
fn finding_rows(x: &Value) -> Vec<(KRow, Option<usize>)> {
    let report = &x["report"];
    let content = &x["content"];
    let open = SHOWN.with(|x| x.borrow().groups.clone());
    let mut out = vec![];
    for (gi, (title, list)) in groups(report).iter().enumerate() {
        let (r, items) = finding_row(title, list, content, open.contains(title));
        out.push((r, Some(gi)));
        out.extend(items.into_iter().map(|r| (r, None)));
    }
    out
}

fn finding_row(title: &str, list: &[Value], content: &Value, shown: bool) -> (KRow, Vec<KRow>) {
    let mut items = vec![];
    let f = &list[0];
    let warn = s(f, "severity") == "warn";
    let mut head = t(if list.len() > 1 { format!("{title} · {}", list.len()) } else { title.to_string() });
    head.lead = if warn { WARN } else { INFO }.into();
    head.bold = true;
    let mut under = t("");
    if list.len() == 1 {
        under.text = whereabouts(f, content).into();
        under.sub = s(f, "detail").into_owned().into();
    } else {
        // Clicking the title opens the list, as the web's Show All.
        head.link = true;
        head.plain2 = true;
        under.text = format!("{} Show All {}", if shown { "▼" } else { "▶" }, list.len()).into();
        if shown {
            for x in list {
                let w = whereabouts(x, content);
                let mut path = t(if w.is_empty() { s(x, "detail").into_owned() } else { w.clone() });
                path.bold = !w.is_empty();
                let mut why = t("");
                if !w.is_empty() {
                    why.text = s(x, "detail").into_owned().into();
                }
                items.push(row(vec![path, t(""), t(""), why]));
            }
        }
    }
    let mut r = row(vec![head, t(""), t(""), under]);
    if !s(f, "file").is_empty() {
        r.options = crate::kube::strings(&["Open in Content".to_string()]);
    }
    (r, items)
}

fn build_sec(report: &Value) -> crate::KSec {
    let fact = |label: &str, value: String, mono: bool| {
        let mut v = t(value);
        v.mono = mono;
        let mut r = row(vec![t(label), v]);
        r.kind = 2;
        r
    };
    let n = report["contentFiles"].as_i64().unwrap_or(0);
    let bases: Vec<String> = arr(&report["baseImages"]).iter().filter_map(Value::as_str).map(str::to_string).collect();
    let mut rows = vec![fact("Framework", s(report, "framework").into_owned(), false)];
    if !s(report, "build").is_empty() {
        rows.push(fact("Build", format!("{} · {}", s(report, "packageManager"), s(report, "build")), true));
    }
    rows.extend([
        fact(
            "Image",
            if report["dockerfile"].as_bool() == Some(true) {
                format!("Dockerfile from {}", if bases.is_empty() { "an unknown base".to_string() } else { bases.join(", ") })
            } else {
                "No Dockerfile".into()
            },
            false,
        ),
        fact(
            "CI",
            if s(report, "ci").is_empty() {
                "None found".into()
            } else {
                format!("{} · {}", s(report, "ci"), if report["commitTags"].as_bool() == Some(true) { "tags images by commit" } else { "no commit tags" })
            },
            false,
        ),
        fact(
            "Content",
            format!("{n} file{}{}", if n == 1 { "" } else { "s" }, if report["schema"].as_bool() == Some(true) { " with a schema" } else { "" }),
            false,
        ),
        fact("Images", report["images"].as_i64().unwrap_or(0).to_string(), false),
        fact("Deploys To", s(report, "deployment").into_owned(), true),
    ]);
    let mut k = sec("rp-build", 24, "Build and Release");
    k.rows = super::model(rows);
    k
}

// ---- Content Extraction ----------------------------------------------------------------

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

/// Which disclosure a row of Content Extraction is.
#[derive(PartialEq)]
enum Line {
    Other,
    Rejected,
    Read,
    File(String),
    Apply,
}

fn extraction_rows(x: &Value) -> Vec<(KRow, Line)> {
    let site = &x["site"];
    let mut out = vec![(
        blk(
            8,
            vec![t(format!(
                "Claude reads the site's pages and components and proposes content files in {}, changing the components to read them so the site looks the same. Nothing changes until you add the proposal to the draft.",
                s(site, "contentDir")
            ))],
        ),
        Line::Other,
    )];
    let list = arr(&x["extractions"]);
    let Some(latest) = list.first() else {
        if x["extractions"].is_array() {
            out.push((space(14), Line::Other));
            out.push((blk(12, vec![t("No proposals yet. Proposals use the Claude API, which an administrator turns on under Sites.")]), Line::Other));
        }
        return out;
    };
    let state = s(latest, "state");
    let sent = arr(&latest["sent"]);
    let omitted = arr(&latest["omitted"]);
    let rejected = arr(&latest["rejected"]);
    out.push((space(14), Line::Other));
    match state.as_ref() {
        "running" => {
            let what = if sent.is_empty() { "the source".to_string() } else { format!("{} files", sent.len()) };
            out.push((blk(12, vec![t(format!("{} is reading {what}. This usually takes a few minutes.", s(latest, "model")))]), Line::Other));
        }
        "failed" => {}
        _ => {
            let applied = state == "applied";
            let badge = if applied { t(format!("Added by {}", s(latest, "appliedBy"))).tone(1) } else { t("Ready to Review") };
            out.push((
                blk(
                    5,
                    vec![
                        badge,
                        t(format!(
                            "{} · {} · asked by {} {}",
                            s(latest, "model"),
                            s(latest, "commit").chars().take(7).collect::<String>(),
                            s(latest, "createdBy"),
                            when(&s(latest, "createdAt"))
                        )),
                    ],
                ),
                Line::Other,
            ));
            for p in s(latest, "summary").split("\n\n").filter(|p| !p.trim().is_empty()) {
                out.push((space(10), Line::Other));
                out.push((blk(12, vec![t(p.trim().to_string())]), Line::Other));
            }
            out.push((space(10), Line::Other));
            out.push((blk(8, vec![t("Check that the site still looks the same once it is built: the proposal has not been rendered.")]), Line::Other));
            out.push((space(14), Line::Other));
            let files = arr(&latest["files"]);
            for (i, f) in files.iter().enumerate() {
                let mut path = t(s(f, "path").into_owned());
                path.mono = true;
                // The path with New right after it and Show Changes at the
                // right, as the web's proposed file.
                let mut show = t("");
                show.button = "Show Changes".into();
                let mut head = blk(2, vec![path, t(if f["new"].as_bool() == Some(true) { "New" } else { "" }).tone(1), show]);
                head.on = i == 0;
                head.pick = i32::from(i > 0);
                out.push((head, Line::File(s(f, "path").into_owned())));
                let mut r = blk(19, vec![t(s(f, "reason").into_owned())]);
                r.off = i + 1 == files.len();
                r.pick = 2;
                out.push((r, Line::Other));
            }
            let (open_rejected, open_read) = SHOWN.with(|x| (x.borrow().rejected, x.borrow().read));
            if !rejected.is_empty() {
                out.push((space(14), Line::Other));
                let n = rejected.len();
                let mut d = blk(14, vec![t(format!("{n} proposed file{} left out", if n == 1 { " was" } else { "s were" }))]);
                d.on = open_rejected;
                out.push((d, Line::Rejected));
                if open_rejected {
                    for r in &rejected {
                        let mut x = t(s(r, "path").into_owned()).sub(s(r, "reason").into_owned());
                        x.mono = true;
                        out.push((blk(11, vec![x]), Line::Other));
                    }
                }
            }
            out.push((space(14), Line::Other));
            let mut read = format!("Read {} file{}", sent.len(), if sent.len() == 1 { "" } else { "s" });
            if !omitted.is_empty() {
                read.push_str(&format!("; {} left out to keep the request small", omitted.len()));
            }
            let mut d = blk(14, vec![t(read)]);
            d.on = open_read;
            out.push((d, Line::Read));
            if open_read {
                // Paths in mono, as the web's code list.
                for p in &sent {
                    let mut x = t(p.as_str().unwrap_or_default());
                    x.mono = true;
                    out.push((blk(11, vec![x]), Line::Other));
                }
                for p in &omitted {
                    let mut x = t(format!("{} (not read)", p.as_str().unwrap_or_default()));
                    x.mono = true;
                    out.push((blk(11, vec![x]), Line::Other));
                }
            }
            if state == "ready" && !files.is_empty() {
                out.push((space(20), Line::Other));
                // At the right, as the web's form actions.
                let mut add = blk(7, vec![t("Add to Draft").tone(1)]);
                add.pick = 1;
                out.push((add, Line::Apply));
            }
        }
    }
    out
}

fn extraction_sec(x: &Value) -> crate::KSec {
    let latest = arr(&x["extractions"]).first().cloned();
    let mut k = sec("rp-extract", 61, "Content Extraction");
    let mut propose = crate::kube::act("rp-propose", if latest.is_some() { "Propose Again" } else { "Propose Content Files" }, false);
    propose.lead = SPARKLES.into();
    propose.off = latest.as_ref().is_some_and(|l| s(l, "state") == "running");
    k.actions = super::model(vec![propose]);
    if x["extractions"]["error"].is_string() {
        k.error = s(&x["extractions"], "error").into_owned().into();
    } else if let Some(l) = latest.filter(|l| s(l, "state") == "failed") {
        k.error = s(&l, "error").into_owned().into();
    }
    k.rows = super::model(extraction_rows(x).into_iter().map(|(r, _)| r).collect());
    k
}

// ---- The page --------------------------------------------------------------------------

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{notice, one};
    let (_, x) = data(p);
    sitecommon::picker(st);
    // The web shows no trail over the Websites pages.
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(SITE_REPORT.title.into());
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
        return crate::panels::show(st, "site-report", SITE_REPORT.description, vec![], bands);
    }
    let report = &x["report"];
    let ready = report["commit"].is_string();
    let branch = s(site, "branch");
    let description = if ready {
        format!(
            "How {} is built and released, and what needs attention, for {} on {}.",
            s(site, "name"),
            s(report, "commit").chars().take(7).collect::<String>(),
            if branch.is_empty() { "its branch" } else { &branch }
        )
    } else {
        format!("How {} is built and released, and what needs attention.", s(site, "name"))
    };
    if report["error"].is_string() {
        bands.push(one(notice(&s(report, "error"), 3)));
    } else if !ready {
        bands.push(one(notice("Reading the site's repository…", 0)));
    } else {
        bands.push(crate::kube::two_own(findings_sec(&x), build_sec(report), 0.64));
    }
    if s(site, "role") == "admin" {
        bands.push(one(extraction_sec(&x)));
    }
    let head = vec![crate::ActionItem { id: "rp-check".into(), label: "Check Again".into(), primary: false, needs_row: false, danger: false }];
    crate::panels::show(st, "site-report", &description, head, bands);
}

// ---- Clicks ----------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "rp-check" {
        return false;
    }
    if let Ok(mut r) = REFRESH.lock() {
        *r = true;
    }
    again(app);
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some(x) = page(app) else { return };
    let r = row.max(0) as usize;
    let site = s(&x["site"], "id").into_owned();
    match (sid, id) {
        ("rp-findings", "link") => {
            let Some(Some(g)) = finding_rows(&x).get(r).map(|(_, g)| *g) else { return };
            let Some((title, _)) = groups(&x["report"]).into_iter().nth(g) else { return };
            SHOWN.with(|x| {
                let mut x = x.borrow_mut();
                if !x.groups.remove(&title) {
                    x.groups.insert(title);
                }
            });
            app.render();
        }
        // Content is an editor: it opens in the web view.
        ("rp-findings", "button") => app.open_hash("Content"),
        (_, "rp-propose") => {
            super::vulnerabilities::call(app, "POST", format!("/api/websites/sites/{}/extractions", enc(&site)), None, |app, _| again(app));
        }
        ("rp-extract", "toggle" | "link" | "button") => {
            let rows = extraction_rows(&x);
            match rows.get(r).map(|(_, l)| l) {
                Some(Line::Rejected) => SHOWN.with(|x| {
                    let mut x = x.borrow_mut();
                    x.rejected = !x.rejected;
                }),
                Some(Line::Read) => SHOWN.with(|x| {
                    let mut x = x.borrow_mut();
                    x.read = !x.read;
                }),
                // A proposed file's changes are a diff editor: the web view.
                Some(Line::File(_)) => return app.open_web("/#Onboarding%20report"),
                Some(Line::Apply) if item == 0 => {
                    let Some(latest) = arr(&x["extractions"]).first().cloned() else { return };
                    let path = format!("/api/websites/sites/{}/extractions/{}/apply", enc(&site), enc(&s(&latest, "id")));
                    let Some(client) = app.client() else { return };
                    app.rt.spawn(async move {
                        let res = client.call("POST", &path, &[], None).await;
                        crate::on_ui(move |app, _| match res {
                            // The web goes on to Changes to review it.
                            Ok(_) => app.open_hash("Changes"),
                            Err(e) => {
                                app.summary(crate::pages::explain(&e));
                                again(app);
                            }
                        });
                    });
                    return;
                }
                _ => return,
            }
            app.render();
        }
        _ => {}
    }
}

pub fn pick(_app: &crate::App, _sid: &str, _id: &str, _i: i32) {}

pub fn edit(_app: &crate::App, _sid: &str, _row: i32, _text: &str) {}

pub fn demo_form(_id: &str) -> Option<crate::forms::Form> {
    None
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static SITE_REPORT: Spec = Spec {
    slug: "site-report",
    crumb: "Websites › Onboarding Report",
    title: "Onboarding Report",
    description: "How the site is built and released, and what needs attention.",
    tab_names: &[],
    // The tab's list goes unused: the page reads its own (extra).
    tabs: &[Tab {
        path: "/api/websites/sites",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Finding", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No report.",
        body: None,
        chart: None,
        demo: || json!([[]]),
    }],
    web: "/#Onboarding%20report",
    live: "",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn findings_grouped_as_the_web() {
        let report = json!({"findings": [
            {"severity": "info", "title": "No health check", "detail": "d"},
            {"severity": "warn", "title": "Alt text", "detail": "a", "file": "f.json", "pointer": "/0/image"},
            {"severity": "warn", "title": "Alt text", "detail": "b", "file": "f.json", "pointer": "/1/image"},
        ]});
        let g = groups(&report);
        assert_eq!(g.len(), 2);
        assert_eq!(g[0].0, "Alt text");
        assert_eq!(g[0].1.len(), 2);
        assert_eq!(whereabouts(&g[0].1[0], &Value::Null), "f.json/0/image");
        assert_eq!(whereabouts(&g[1].1[0], &Value::Null), "");
    }
}
