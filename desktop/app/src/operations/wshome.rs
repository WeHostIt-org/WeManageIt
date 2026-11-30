//! Workspace Home (Automation workspace), as the web's page: your pending
//! invitations with Accept and Decline, content search (here or in all
//! your workspaces), recent failures, and every item filtered by type,
//! folder, tag and words, each opening the web's inspector natively: its
//! definition, runs and their output, its folder, Open in its editor,
//! Edit Tags, Move and Move to Trash (the trash keeps it, restorable).

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use super::wscommon::{can_edit, can_manage, kind, role_header, state_badge, when};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::{check, choose, input};
use crate::kube::{act, row, sec, t, Cx};
use crate::TableCell;

/// Lucide's search, check and x.
const SEARCH: &str = "M11 3a8 8 0 1 0 0 16a8 8 0 1 0 0-16z M21 21l-4.3-4.3";
const CHECK: &str = "M20 6 9 17l-5-5";
const X: &str = "M18 6 6 18 M6 6l12 12";

#[derive(Default, Clone)]
struct Filter {
    kind: String,
    folder: String,
    tag: String,
    text: String,
    query: String,
    everywhere: bool,
    results: Option<Vec<Value>>,
}

thread_local! {
    static FILTER: RefCell<Filter> = RefCell::new(Filter::default());
    /// The item open in the inspector, and the page's workspace data.
    static OPEN: RefCell<(Value, Value)> = const { RefCell::new((Value::Null, Value::Null)) };
}

const TYPES: [(&str, &str); 6] =
    [("", "All types"), ("action", "Actions"), ("flow", "Flows"), ("app", "Apps"), ("procedure", "Procedures"), ("schedule", "Schedules")];

/// Shows the folder's items, as the web's Folders "n Items".
pub fn show_folder(id: &str) {
    FILTER.with(|f| *f.borrow_mut() = Filter { folder: id.to_string(), ..Filter::default() });
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let ws = super::catalog::workspace_id();
    let e = crate::search::encode(&ws);
    let get = |p: String| async move { client.call("GET", &p, &[], None).await.unwrap_or(Value::Null) };
    json!({
        "workspace": super::wscommon::workspace(client).await,
        "workspaces": get("/api/workspaces".into()).await,
        "folders": get(format!("/api/workspaces/{e}/folders")).await,
        "invitations": get("/api/invitations".into()).await,
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    json!({
        "workspace": super::wscommon::demo_workspace(),
        "workspaces": d["/workspaces"],
        "folders": d["/workspaces/w1/folders"],
        "invitations": d["/invitations"],
    })
}

fn role_word(r: &str) -> String {
    super::wscommon::role(r).to_lowercase()
}

fn shown(items: &[Value], f: &Filter) -> Vec<Value> {
    items
        .iter()
        .filter(|i| {
            (f.kind.is_empty() || s(i, "kind") == f.kind)
                && (f.folder.is_empty()
                    || if f.folder == "none" { i["folderId"].is_null() || s(i, "folderId").is_empty() } else { s(i, "folderId") == f.folder })
                && (f.tag.is_empty() || arr(&i["tags"]).iter().any(|x| x.as_str() == Some(f.tag.as_str())))
                && (f.text.is_empty() || format!("{}\n{}", s(i, "name"), s(i, "description")).to_lowercase().contains(&f.text.to_lowercase()))
        })
        .cloned()
        .collect()
}

fn tags(items: &[Value]) -> Vec<String> {
    let mut all: Vec<String> = items.iter().flat_map(|i| arr(&i["tags"])).filter_map(|x| x.as_str().map(str::to_string)).collect();
    all.sort();
    all.dedup();
    all
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (items, x) = data(p);
    let w = &x["workspace"];
    let f = FILTER.with(|f| f.borrow().clone());
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(s(w, "name").as_ref().into());
    let mut bands = vec![];
    // Invitations.
    let invitations = arr(&x["invitations"]);
    st.set_invitations_count(invitations.len() as i32);
    if !invitations.is_empty() {
        let rows = invitations
            .iter()
            .map(|i| {
                // The workspace's name in bold, then the rest (tone 54).
                let mut words = t(format!(" as {}, from {}. Expires {}.", role_word(&s(i, "role")), s(i, "invitedBy"), when(&s(i, "expiresAt"))));
                words.sub = s(i, "workspace").into_owned().into();
                words.tone = 54;
                words.bold = false;
                let mut b = t("");
                b.button = "Accept".into();
                b.lead = CHECK.into();
                // Filled, as the web's primary Accept.
                b.bold = true;
                b.button2 = "Decline".into();
                b.lead2 = X.into();
                b.plain2 = true;
                // Words, then the buttons at the right edge, as the web's line.
                let mut r = row(vec![words, b]);
                r.kind = 27;
                r
            })
            .collect::<Vec<_>>();
        let mut k = sec("wh-invites", 7, "Invitations");
        k.card = true;
        let n = rows.len();
        k.rows = super::model(rows);
        k.widths = super::model((0..n).flat_map(|i| [i as f32, -2.0]).collect::<Vec<_>>());
        k.cols = 2;
        bands.push(crate::kube::one(k));
    }
    // Search content.
    let many = arr(&x["workspaces"]).len() > 1;
    let mut controls = vec![input("Search content", &f.query, "Names, scripts, definitions, tags…", "")];
    let mut widths = vec![if many { 785.0 } else { 945.0 }];
    if many {
        controls.push(check("All my workspaces", "", f.everywhere));
        widths.push(150.0);
    }
    let mut search = crate::panels::filters("wh-search", controls, &widths);
    let mut go = act("wh-search-go", "Search", false);
    go.lead = SEARCH.into();
    go.off = f.query.trim().chars().count() < 2;
    search.actions = super::model(vec![go]);
    bands.push(crate::kube::one(search));
    if let Some(results) = &f.results {
        let n = results.len();
        let title = if n == 0 { "No Content Matches".to_string() } else { format!("{n} Item{} Match", if n == 1 { "" } else { "s" }) };
        let mut rows = vec![];
        for r in results {
            let elsewhere = s(r, "workspaceId") != s(w, "id");
            let mut hit = row(vec![
                t(format!("{}: {}", kind(&s(r, "kind")), s(r, "name"))),
                t(if elsewhere { format!("in {}", s(r, "workspace")) } else { String::new() }),
            ]);
            hit.kind = 32;
            hit.on = true;
            rows.push(hit);
            for m in arr(&r["matches"]) {
                let line = m["line"].as_i64().map(|l| format!(" line {l}")).unwrap_or_default();
                rows.push(crate::kube::tabs::muted(&format!("{}{line} · {}", s(&m, "field"), s(&m, "snippet"))));
            }
        }
        let mut k = sec("wh-results", 7, &title);
        let n = rows.len();
        k.rows = super::model(rows);
        k.widths = super::model((0..n).flat_map(|i| [i as f32, -2.0]).collect::<Vec<_>>());
        k.cols = 2;
        bands.push(crate::kube::one(k));
    }
    // Recent failures.
    let failures: Vec<&Value> = items.iter().filter(|i| s(&i["lastRun"], "state") == "failed").collect();
    if !failures.is_empty() {
        let rows: Vec<crate::KRow> = failures
            .iter()
            .map(|i| {
                let mut r = row(vec![
                    t(format!("{}: {}", kind(&s(i, "kind")), s(i, "name"))),
                    t(""),
                    t(""),
                    t(format!("failed {} · {}", when(&s(&i["lastRun"], "at")), s(&i["lastRun"], "actor"))),
                ]);
                r.kind = 32;
                r.on = true;
                r
            })
            .collect();
        let n = rows.len();
        let mut k = sec("wh-failures", 7, "Recent Failures");
        k.card = true;
        k.rows = super::model(rows);
        k.widths = super::model((0..n).flat_map(|i| [i as f32, -2.0]).collect::<Vec<_>>());
        k.cols = 2;
        bands.push(crate::kube::one(k));
    }
    // Filters.
    let folders = arr(&x["folders"]);
    let mut fo = vec!["All folders".to_string(), "No folder".to_string()];
    fo.extend(folders.iter().map(|x| s(x, "name").into_owned()));
    let fat = if f.folder.is_empty() {
        0
    } else if f.folder == "none" {
        1
    } else {
        folders.iter().position(|x| s(x, "id") == f.folder).map_or(0, |i| i + 2)
    };
    let all_tags = tags(&items);
    let mut to = vec!["All tags".to_string()];
    to.extend(all_tags.iter().cloned());
    let tat = all_tags.iter().position(|x| *x == f.tag).map_or(0, |i| i + 1);
    let kat = TYPES.iter().position(|(k, _)| *k == f.kind).unwrap_or(0);
    bands.push(crate::kube::one(crate::panels::filters(
        "wh-filter",
        vec![
            choose("Type", &TYPES.iter().map(|(_, l)| l.to_string()).collect::<Vec<_>>(), kat, ""),
            choose("Folder", &fo, fat, ""),
            choose("Tag", &to, tat, ""),
            input("Filter", &f.text, "Name or description", ""),
        ],
        &[253.0, 253.0, 253.0, 253.0],
    )));
    // The items.
    let list = shown(&items, &f);
    if items.is_empty() {
        let mut k = sec("wh-empty", 14, "This Workspace Is Empty");
        k.note = if s(w, "role") == "owner" {
            "Create Actions, Procedures and Schedules while this workspace is selected, or move items here."
        } else {
            "Administrators add Actions, Procedures and Schedules to it."
        }
        .into();
        bands.push(crate::kube::one(k));
    } else if list.is_empty() {
        let mut k = sec("wh-none", 7, "");
        k.rows = super::model(vec![crate::kube::tabs::muted("No items match these filters.")]);
        k.widths = super::model(vec![0.0, -2.0]);
        k.cols = 2;
        bands.push(crate::kube::one(k));
    } else {
        let rows = list
            .iter()
            .map(|i| {
                let mut name = t(s(i, "name").into_owned());
                name.link = true;
                name.bold = true;
                name.sub = if s(i, "description").is_empty() { s(i, "detail") } else { s(i, "description") }.as_ref().into();
                let mut tg = t("");
                tg.tone = 25;
                tg.lines = super::model(
                    arr(&i["tags"])
                        .iter()
                        .map(|x| crate::KLine { text: format!("#{}", x.as_str().unwrap_or("")).into(), ..Default::default() })
                        .collect::<Vec<_>>(),
                );
                let last = &i["lastRun"];
                let run = if last.is_object() { t(s(last, "state").into_owned()).tone(state_badge(&s(last, "state"))) } else { t("never").tone(23) };
                let folder = if s(i, "folder").is_empty() { "—".to_string() } else { s(i, "folder").into_owned() };
                row(vec![t(kind(&s(i, "kind"))), name, t(folder), tg, t(when(&s(i, "updatedAt"))), run])
            })
            .collect();
        // Headed in capitals, as the web's table.
        bands.push(crate::kube::one(crate::kube::caps(crate::kube::table(
            sec("wh-items", 0, ""),
            &["Type", "Name", "Folder", "Tags", "Modified", "Last Run"],
            &[0.1, 0.27, 0.12, 0.18, 0.2, 0.13],
            rows,
        ))));
    }
    let description =
        if s(w, "description").is_empty() { "Actions, Procedures and Schedules organized together.".to_string() } else { s(w, "description").into_owned() };
    crate::panels::show(st, "workspace", &description, vec![], bands);
    role_header(st, w);
}

// ---- The inspector --------------------------------------------------------------------

const EDITORS: [(&str, &str); 7] = [
    ("action", "Actions"),
    ("flow", "Flows"),
    ("app", "Apps"),
    ("procedure", "Procedures"),
    ("schedule", "Schedules"),
    ("resource", "Connections"),
    ("pipeline", "Pipelines"),
];

fn editor(k: &str) -> &'static str {
    EDITORS.iter().find(|(a, _)| *a == k).map(|(_, b)| *b).unwrap_or("Actions")
}

fn heading(label: &str) -> F {
    let mut h = F::new("", label, FK::Note);
    h.item = 2;
    h
}

fn code(text: &str) -> F {
    let mut c = F::new("", "", FK::Note).hint(text);
    c.item = 9;
    c
}

fn para(text: &str) -> F {
    let mut p = F::new("", "", FK::Note).hint(text);
    p.item = 13;
    p
}

/// The item as members see it: its definition and runs; its folder for
/// workspace admins; Open, Edit Tags, Move and Move to Trash for
/// administrators. `run` is the run whose output is shown.
fn inspector(item: &Value, d: &Value, x: &Value, run: &Value) -> Form {
    let w = &x["workspace"];
    let mut fields = vec![];
    let mut meta = vec![kind(&s(item, "kind"))];
    if !s(item, "folder").is_empty() {
        meta.push(format!("Folder: {}", s(item, "folder")));
    }
    meta.extend(arr(&item["tags"]).iter().map(|t| format!("#{}", t.as_str().unwrap_or(""))));
    let mut chips = F::new("", "", FK::Note).hint(&format!(
        "Modified {}{}",
        when(&s(item, "updatedAt")),
        if s(item, "updatedBy").is_empty() { String::new() } else { format!(" by {}", s(item, "updatedBy")) }
    ));
    chips.item = 1;
    chips.chips = meta.into_iter().map(|m| (m, 0)).collect();
    fields.push(chips);
    if !s(item, "description").is_empty() {
        fields.push(para(&s(item, "description")));
    }
    if d["script"].is_string() {
        fields.push(heading("Script"));
        fields.push(code(&s(d, "script")));
        if d["arguments"].as_object().is_some_and(|o| !o.is_empty()) {
            fields.push(heading("Default Arguments"));
            fields.push(code(&serde_json::to_string_pretty(&d["arguments"]).unwrap_or_default()));
        }
    }
    if d["stages"].is_array() {
        fields.push(heading("Stages"));
        let lines: Vec<String> = arr(&d["stages"])
            .iter()
            .enumerate()
            .flat_map(|(i, st)| {
                let mut out = vec![format!("{}. {}", i + 1, s(st, "name"))];
                out.extend(arr(&st["steps"]).iter().map(|step| {
                    let tags = arr(&step["tags"]).iter().filter_map(|x| x.as_str().map(str::to_string)).collect::<Vec<_>>();
                    let on = if tags.is_empty() {
                        let n = arr(&step["targets"]).len();
                        format!("on {n} target{}", if n == 1 { "" } else { "s" })
                    } else {
                        format!("on Servers tagged {}", tags.join(", "))
                    };
                    let image = if s(step, "image").is_empty() { String::new() } else { format!(" · {}", s(step, "image")) };
                    format!("    • {} {on}{image}", s(step, "action"))
                }));
                out
            })
            .collect();
        fields.push(para(&lines.join("\n")));
        if d["webhook"].as_bool() == Some(true) {
            let mut n = F::new("", "", FK::Note).hint("Can also be started by webhook.");
            n.item = 6;
            fields.push(n);
        }
    }
    if d["flow"].is_object() {
        fields.push(heading("Steps"));
        let mut n = F::new("", "", FK::Note).hint(&format!("The Flow's steps are drawn in its editor: Open in {}.", editor(&s(item, "kind"))));
        n.item = 15;
        fields.push(n);
    }
    if d["graph"].is_object() {
        fields.push(heading("Nodes"));
        let lines: Vec<String> = arr(&d["graph"]["nodes"]).iter().enumerate().map(|(i, n)| format!("{}. {}  {}", i + 1, s(n, "name"), s(n, "type"))).collect();
        fields.push(para(&lines.join("\n")));
    }
    let sc = &d["schedule"];
    if sc.is_object() {
        let mut tbl = F::new("", "", FK::Note);
        tbl.item = 10;
        tbl.table_head = vec!["Runs".into(), "When".into(), "Missed runs".into(), "Status".into(), "Runs as".into()];
        tbl.table = vec![vec![
            if s(sc, "flow").is_empty() { s(sc, "procedure").into_owned() } else { format!("Flow {}", s(sc, "flow")) },
            format!("{} ({})", s(sc, "expression"), s(sc, "timezone")),
            if s(sc, "missedPolicy") == "once" { "Run once" } else { "Skip" }.into(),
            if sc["enabled"].as_bool() == Some(true) { format!("Enabled · next {}", when(&s(sc, "nextRun"))) } else { "Disabled".into() },
            s(sc, "owner").into_owned(),
        ]];
        fields.push(tbl);
    }
    fields.push(heading("Runs"));
    let runs = arr(&d["runs"]);
    if runs.is_empty() {
        let mut n = F::new("", "", FK::Note).hint("No runs yet.");
        n.item = 6;
        fields.push(n);
    } else {
        let mut tbl = F::new("", "", FK::Note);
        tbl.group = "runs";
        tbl.table_head = vec!["When".into(), "State".into(), "By".into()];
        tbl.table = runs.iter().map(|r| vec![when(&s(r, "at")), s(r, "state").into_owned(), s(r, "actor").into_owned()]).collect();
        tbl.table_tones = runs
            .iter()
            .map(|r| match state_badge(&s(r, "state")) {
                11 => 1,
                12 => 2,
                13 => 3,
                _ => 0,
            })
            .collect();
        tbl.badge_col = 1;
        tbl.table_button = "View Output".into();
        fields.push(tbl);
    }
    if run.is_object() {
        let mut h = F::new("", &format!("{} · {}", s(run, "label"), s(run, "state")), FK::Note);
        h.item = 2;
        fields.push(h);
        let out = s(run, "output");
        fields.push(code(if out.is_empty() { "No output." } else { &out }));
    }
    if can_manage(w) {
        let mut o = vec![(String::new(), "No folder".to_string())];
        o.extend(arr(&x["folders"]).iter().map(|f| (s(f, "id").into_owned(), s(f, "name").into_owned())));
        let mut fo = F::new("_folder", "Folder", FK::Select(o));
        fo.choose(&s(item, "folderId"));
        fields.push(fo);
    }
    let mut f = Form::new("wh-inspect", &format!("{}: {}", kind(&s(item, "kind")), s(item, "name")), "GET", "", fields);
    f.wide = true;
    f.submit = String::new();
    f.cancel = String::new();
    f.data = json!({ "folder": s(item, "folderId") });
    let develop = matches!(s(w, "role").as_ref(), "owner" | "admin" | "developer");
    let mut mid = vec![];
    if develop {
        mid.push((
            "wh-open",
            format!("Open in {}", editor(&s(item, "kind"))),
            "M15 3h6v6 M10 14L21 3 M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6",
        ));
    }
    if can_edit(w) {
        mid.push(("wh-tags", "Edit Tags".into(), "M12.586 2.586A2 2 0 0 0 11.172 2H4a2 2 0 0 0-2 2v7.172a2 2 0 0 0 .586 1.414l8.704 8.704a2.426 2.426 0 0 0 3.42 0l6.58-6.58a2.426 2.426 0 0 0 0-3.42z M7.5 7.5h.01"));
        if arr(&x["workspaces"]).len() > 1 && s(item, "kind") != "schedule" {
            mid.push(("wh-move", "Move".into(), "M18 8L22 12L18 16 M2 12H22"));
        }
        f.buttons = vec![("wh-trash", "Delete".into())];
        f.button_leads = vec!["M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"];
    }
    f.buttons_mid = mid;
    f.act = Some(|app, i, b| {
        if b >= 100 {
            view_run(app, b - 100);
        } else {
            let _ = i;
        }
    });
    f.watch = Some(folder_watch);
    f
}

/// Files the item in the folder chosen, as the web's select does at once.
fn folder_watch(app: &crate::App) {
    let chosen = {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        let Some(c) = f.get("_folder").map(|x| x.choice().to_string()) else { return };
        if c == s(&f.data, "folder") {
            return;
        }
        f.data["folder"] = json!(c);
        c
    };
    let (item, x) = OPEN.with(|o| o.borrow().clone());
    let path = format!(
        "/api/workspaces/{}/items/{}/{}/folder",
        crate::search::encode(&s(&x["workspace"], "id")),
        s(&item, "kind"),
        crate::search::encode(&s(&item, "id"))
    );
    super::vulnerabilities::call(app, "PUT", path, Some(json!({ "folderId": if chosen.is_empty() { Value::Null } else { json!(chosen) } })), |app, _| {
        app.summary("Filed.");
        again(app);
    });
}

fn base(x: &Value) -> String {
    format!("/api/workspaces/{}", crate::search::encode(&s(&x["workspace"], "id")))
}

fn open(app: &crate::App, item: &Value, x: &Value) {
    OPEN.with(|o| *o.borrow_mut() = (item.clone(), x.clone()));
    let path = format!("{}/items/{}/{}", base(x), s(item, "kind"), crate::search::encode(&s(item, "id")));
    super::vulnerabilities::call(app, "GET", path, None, |app, d| {
        let (item, x) = OPEN.with(|o| o.borrow().clone());
        DETAIL.with(|x| *x.borrow_mut() = d.clone());
        app.open_form(inspector(&item, d, &x, &Value::Null));
    });
}

thread_local! {
    static DETAIL: RefCell<Value> = const { RefCell::new(Value::Null) };
}

fn view_run(app: &crate::App, i: usize) {
    let d = DETAIL.with(|d| d.borrow().clone());
    let Some(r) = arr(&d["runs"]).get(i).cloned() else { return };
    let (_, x) = OPEN.with(|o| o.borrow().clone());
    super::vulnerabilities::call(app, "GET", format!("{}/runs/{}", base(&x), crate::search::encode(&s(&r, "id"))), None, |app, run| {
        let (item, x) = OPEN.with(|o| o.borrow().clone());
        let d = DETAIL.with(|d| d.borrow().clone());
        app.open_form(inspector(&item, &d, &x, run));
    });
}

/// Move: the workspace to move it to.
fn move_form(item: &Value, x: &Value) -> Form {
    let mut o = vec![(String::new(), "Choose a workspace".to_string())];
    o.extend(arr(&x["workspaces"]).iter().filter(|w| s(w, "id") != s(&x["workspace"], "id")).map(|w| (s(w, "id").into_owned(), s(w, "name").into_owned())));
    let hint =
        if matches!(s(item, "kind").as_ref(), "procedure" | "flow") { "Its Schedules move with it. Folders stay behind." } else { "Folders stay behind." };
    let to = F::new("workspaceId", "Move to workspace", FK::Select(o)).hint(hint);
    let mut f = Form::new(
        "wh-move",
        &format!("Move {}", s(item, "name")),
        "POST",
        format!("{}/items/{}/{}/move", base(x), s(item, "kind"), crate::search::encode(&s(item, "id"))),
        vec![to],
    );
    f.submit = "Move".into();
    f.lead = "M2 9V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H20a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2v-1 M2 13h10 M9 16l3-3-3-3";
    f.ready = |f| f.get("workspaceId").is_some_and(|x| !x.choice().is_empty());
    f.done = "Moved.".into();
    f.saved = Some(again);
    f
}

/// Move to Trash: the trash keeps it, and an administrator can restore it.
fn trash_form(item: &Value, x: &Value, version: i64) -> Form {
    let days = x["workspace"]["trashDays"].as_i64().unwrap_or(30);
    let extra = if s(item, "kind") == "schedule" { " Its occurrence history is deleted." } else { "" };
    let n = F::new("", "", FK::Note).hint(&format!("Move {} to the trash? An administrator can restore it for {days} days.{extra}", s(item, "name")));
    let mut f = Form::new(
        "wh-trash",
        &format!("Delete {}?", s(item, "name")),
        "DELETE",
        format!("/api/{}s/{}", s(item, "kind"), crate::search::encode(&s(item, "id"))),
        vec![n],
    );
    f.base = json!({ "version": version });
    f.submit = "Move to Trash".into();
    f.danger = true;
    f.done = "Moved to the trash.".into();
    f.saved = Some(again);
    f
}

/// The inspector's buttons.
pub fn form_button(app: &crate::App, id: &str) -> bool {
    let (item, x) = OPEN.with(|o| o.borrow().clone());
    match id {
        "wh-open" => {
            app.close_form();
            let page = editor(&s(&item, "kind"));
            let rc = crate::APP.with(|a| a.borrow().clone());
            // An Action opens in the Scripts studio, at the Action.
            if let (Some(rc), "action") = (&rc, s(&item, "kind").as_ref()) {
                rc.open_script(&s(&x["workspace"], "id"), &s(&item, "id"));
                return true;
            }
            if let (Some(i), Some(rc)) = (crate::nav::ITEMS.iter().position(|it| it.page == page), rc) {
                rc.open_item(i);
            }
        }
        "wh-tags" => {
            let q = format!("/api/resources?kind={}&q={}&limit=50", s(&item, "kind"), crate::search::encode(&s(&item, "name")));
            super::vulnerabilities::call(app, "GET", q, None, |app, page| {
                let (item, _) = OPEN.with(|o| o.borrow().clone());
                match arr(&page["items"]).into_iter().find(|r| s(r, "id") == s(&item, "id")) {
                    Some(r) => {
                        let mut f = crate::stacks::dialogs::resource_details_form(&s(&item, "kind"), &json!({}), Some(&r));
                        f.saved = Some(again);
                        app.open_form(f);
                    }
                    None => app.summary("This item's details are unavailable."),
                }
            });
        }
        "wh-move" => app.open_form(move_form(&item, &x)),
        "wh-trash" => {
            let v = DETAIL.with(|d| d.borrow()["version"].as_i64().unwrap_or(0));
            app.open_form(trash_form(&item, &x, v));
        }
        _ => return false,
    }
    true
}

// ---- Clicks -------------------------------------------------------------------------

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((items, x)) = page_data(app) else { return };
    let f = FILTER.with(|f| f.borrow().clone());
    let r = row.max(0) as usize;
    match (sid, id) {
        ("wh-invites", "cell-button" | "cell-button2") => {
            let Some(i) = arr(&x["invitations"]).get(r).cloned() else { return };
            let answer = if id == "cell-button" { "accept" } else { "decline" };
            super::vulnerabilities::call(app, "POST", format!("/api/invitations/{}/{answer}", crate::search::encode(&s(&i, "id"))), None, |app, _| {
                super::catalog::forget_workspaces();
                again(app);
            });
        }
        (_, "wh-search-go") => search(app, &x),
        ("wh-search", "toggle") => {
            FILTER.with(|f| {
                let mut f = f.borrow_mut();
                f.everywhere = !f.everywhere;
            });
            app.render();
        }
        ("wh-items", "link" | "row") => {
            if let Some(i) = shown(&items, &f).get(r) {
                open(app, i, &x);
            }
        }
        ("wh-failures", "link") => {
            let failures: Vec<Value> = items.iter().filter(|i| s(&i["lastRun"], "state") == "failed").cloned().collect();
            if let Some(i) = failures.get(r) {
                open(app, i, &x);
            }
        }
        ("wh-results", "link") => {
            // The row is a hit's link: count hits before it.
            let results = f.results.unwrap_or_default();
            let mut at = 0;
            for res in &results {
                if at == r {
                    if s(res, "workspaceId") == s(&x["workspace"], "id") {
                        if let Some(i) = items.iter().find(|i| s(i, "id") == s(res, "id") && s(i, "kind") == s(res, "kind")) {
                            open(app, i, &x);
                        }
                    }
                    return;
                }
                at += 1 + arr(&res["matches"]).len();
            }
        }
        _ => {}
    }
}

fn search(app: &crate::App, x: &Value) {
    let f = FILTER.with(|f| f.borrow().clone());
    let q = f.query.trim().to_string();
    if q.chars().count() < 2 {
        return;
    }
    let mut path = format!("/api/workspaces/search?q={}", crate::search::encode(&q));
    if !f.everywhere {
        path.push_str(&format!("&workspace={}", crate::search::encode(&s(&x["workspace"], "id"))));
    }
    super::vulnerabilities::call(app, "GET", path, None, |app, v| {
        FILTER.with(|f| f.borrow_mut().results = Some(arr(v)));
        app.render();
    });
}

pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    if sid != "wh-filter" {
        return;
    }
    let Some((items, x)) = page_data(app) else { return };
    let i = i.max(0) as usize;
    FILTER.with(|f| {
        let mut f = f.borrow_mut();
        match id {
            "row-0" => f.kind = TYPES.get(i).map(|(k, _)| k.to_string()).unwrap_or_default(),
            "row-1" => {
                f.folder = match i {
                    0 => String::new(),
                    1 => "none".into(),
                    n => arr(&x["folders"]).get(n - 2).map(|x| s(x, "id").into_owned()).unwrap_or_default(),
                }
            }
            "row-2" => f.tag = if i == 0 { String::new() } else { tags(&items).get(i - 1).cloned().unwrap_or_default() },
            _ => {}
        }
    });
    app.render();
}

pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    FILTER.with(|f| {
        let mut f = f.borrow_mut();
        match (sid, row) {
            ("wh-filter", 3) => f.text = text.to_string(),
            ("wh-search", 0) => {
                f.query = text.to_string();
                if text.is_empty() {
                    f.results = None;
                }
            }
            _ => {}
        }
    });
    app.render();
}

pub fn demo_form(id: &str) -> Option<Form> {
    let d = demo_data();
    let x = demo_extra();
    let item = &d["/workspaces/w1/items"][0];
    OPEN.with(|o| *o.borrow_mut() = (item.clone(), x.clone()));
    let detail = &d["/workspaces/w1/items/action/a1"];
    match id {
        "inspect" => Some(inspector(item, detail, &x, &Value::Null)),
        "output" => Some(inspector(item, detail, &x, &d["/workspaces/w1/runs/r1800"])),
        "move" => Some(move_form(item, &x)),
        _ => None,
    }
}

/// The demo with a search shown (`workspace+search`).
pub fn demo_view(searched: bool) {
    let results = searched.then(|| arr(&demo_data()["/workspaces/search"]));
    FILTER.with(|f| *f.borrow_mut() = Filter { query: if searched { "import".into() } else { String::new() }, results, ..Filter::default() });
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static WORKSPACE_HOME: Spec = Spec {
    slug: "workspace",
    crumb: "Automation › Workspace Home",
    title: "Workspace Home",
    description: "The chosen workspace's items, with your pending invitations.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/workspaces/{workspace}/items",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Item", 280.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "This workspace is empty.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/workspaces/w1/items"]]),
    }],
    web: "/#Workspace%20home",
    live: "",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn filters_and_the_inspector_read_as_the_web() {
        let items = arr(&demo_data()["/workspaces/w1/items"]);
        assert_eq!(shown(&items, &Filter { folder: "f1".into(), ..Filter::default() }).len(), 2);
        assert_eq!(shown(&items, &Filter { folder: "none".into(), ..Filter::default() }).len(), 2);
        assert_eq!(shown(&items, &Filter { tag: "nightly".into(), ..Filter::default() }).len(), 3);
        assert_eq!(tags(&items), vec!["alerts", "nightly", "shop"]);
        let f = demo_form("inspect").expect("inspector");
        assert_eq!(f.title, "Action: Import order");
        assert!(f.buttons_mid.iter().any(|b| b.1 == "Open in Actions"));
        assert!(f.get("_folder").is_some());
        assert_eq!(demo_form("move").expect("move").submit, "Move");
    }
}
