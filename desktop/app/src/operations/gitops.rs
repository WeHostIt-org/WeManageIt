//! GitOps Automation and Resource Syncs (Automation, administrators), as
//! the web's pages. GitOps Automation: a row for each repository and
//! resource sync with how it is automated, Automate or Edit (polling,
//! reconciling, applying by itself, Git-only and change windows) and Run
//! Now. Resource Syncs: a card for each sync, Refresh Plan, Review Plan
//! (each step with its diff, then Apply once reviewed), Edit, Add Sync and
//! Export TOML. Forgetting a sync and removing an automation are for good,
//! so they open the page in the browser.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data, short};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{row, sec, t, Cx};
use crate::TableCell;

/// Lucide's workflow, the sync card's icon.
const WORKFLOW: &str = "M5 3h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z M7 11v4a2 2 0 0 0 2 2h4 M15 13h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2z";
/// Lucide's play, the Run Now button.
const PLAY: &str = "M6 3l14 9-14 9V3z";
const PLUS: &str = "M5 12h14 M12 5v14";
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2";

thread_local! {
    /// The sync or automation a dialog is about.
    static ASKED: RefCell<Value> = const { RefCell::new(Value::Null) };
    /// The exported TOML, for Copy.
    static EXPORTED: RefCell<String> = const { RefCell::new(String::new()) };
}

pub async fn extra(client: &wemanageit::Client, slug: &str) -> Value {
    let get = |p: &'static str| async move { client.call("GET", p, &[], None).await.unwrap_or(Value::Null) };
    let base = client.base_url().trim_end_matches('/').to_string();
    if slug == "syncs" {
        json!({ "repositories": get("/api/git/repositories").await, "schema": format!("{base}/schemas/resource-sync.json") })
    } else {
        json!({ "repositories": get("/api/git/repositories").await, "syncs": get("/api/gitops/syncs").await })
    }
}

pub fn demo_extra(_slug: &str) -> Value {
    let d = demo_data();
    json!({
        "repositories": d["/git/repositories"],
        "syncs": d["/gitops/syncs"],
        "schema": "http://127.0.0.1:5179/schemas/resource-sync.json",
    })
}

// ---- Resource Syncs -----------------------------------------------------------------

const CHANGING: [&str; 4] = ["create", "update", "delete", "release"];

fn pending(summary: &Value) -> i64 {
    CHANGING.iter().map(|a| summary[*a].as_i64().unwrap_or(0)).sum()
}

/// The badge: (words, tone).
fn status(v: &Value) -> (&'static str, i32) {
    if s(v, "planDigest").is_empty() {
        ("Not planned", 4)
    } else if s(v, "appliedDigest") == s(v, "planDigest") {
        ("Applied", 1)
    } else if pending(&v["summary"]) > 0 {
        ("Changes to review", 2)
    } else {
        ("In sync", 1)
    }
}

/// "1 create · 1 update · 4 unchanged", as the web counts.
fn counts(summary: &Value) -> String {
    let parts: Vec<String> = ["create", "update", "delete", "release", "retain", "unchanged"]
        .iter()
        .filter_map(|a| summary[*a].as_i64().filter(|n| *n > 0).map(|n| format!("{n} {a}")))
        .collect();
    if parts.is_empty() {
        "—".into()
    } else {
        parts.join(" · ")
    }
}

fn when(v: &Value, commit: &str, at: &str, none: &str) -> String {
    let c = s(v, commit);
    if c.is_empty() {
        none.into()
    } else {
        format!("{} · {}", short(&c, 12), crate::rows::short_time(&s(v, at)))
    }
}

fn repo_name(x: &Value, id: &str) -> String {
    arr(&x["repositories"]).iter().find(|r| s(r, "id") == id).map(|r| s(r, "name").into_owned()).unwrap_or_else(|| "Unavailable repository".into())
}

pub fn draw_syncs(st: &crate::AppState, p: &super::catalog::Page) {
    let (all, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(SYNCS.title.into());
    // The web's toolbar: where editors find the schema.
    let mut bar = sec("rs-schema", 25, "");
    let mut hint = t(format!("Editor schema: {}", s(&x, "schema")));
    hint.mono = true;
    let mut r = row(vec![hint]);
    r.kind = 4;
    bar.rows = super::model(vec![r]);
    let mut bands = vec![crate::kube::one(bar)];
    let cards = all.iter().enumerate().map(|(i, v)| sync_card(i, v, &x)).collect();
    bands.extend(super::builds::grid(
        cards,
        (
            "Manage Infrastructure From Git",
            "Declare repositories, Compose Stacks and container deployments in TOML files, commit them, then add a resource sync. Every change is planned and reviewed before it is applied. Export TOML to start from your current configuration.",
        ),
    ));
    let head = vec![
        crate::ActionItem { id: "rs-refresh-all".into(), label: "Refresh".into(), primary: false, needs_row: false, danger: false },
        crate::ActionItem { id: "rs-export".into(), label: "Export TOML".into(), primary: false, needs_row: false, danger: false },
        crate::ActionItem { id: "rs-new".into(), label: "Add Sync".into(), primary: true, needs_row: false, danger: false },
    ];
    crate::panels::show(st, "syncs", SYNCS.description, head, bands);
}

fn sync_card(i: usize, v: &Value, x: &Value) -> crate::KSec {
    let (label, tone) = status(v);
    let rows = vec![
        super::builds::heading(WORKFLOW, &s(v, "name"), format!("{} · {}", repo_name(x, &s(v, "repositoryId")), s(v, "path")), Some((label.into(), tone))),
        super::builds::fact("Last plan", when(v, "planCommit", "plannedAt", "Not planned"), false),
        super::builds::fact("Plan", counts(&v["summary"]), false),
        super::builds::fact("Last applied", when(v, "appliedCommit", "appliedAt", "Never"), false),
        super::builds::fact("Removed in Git", if v["prune"].as_bool() == Some(true) { "Pruned" } else { "Kept" }.into(), false),
    ];
    let mut k = sec(&format!("rs-card-{i}"), 24, "");
    k.rows = super::model(rows);
    let mut buttons = vec![crate::kube::act("rs-refresh", "Refresh Plan", false)];
    if !s(v, "planDigest").is_empty() {
        buttons.push(crate::kube::act("rs-review", "Review Plan", true));
    }
    buttons.push(crate::kube::act("rs-edit", "Edit", false));
    buttons.push(crate::kube::act("rs-forget", "Forget", false));
    k.buttons = super::model(buttons);
    k
}

fn sync_form(v: Option<&Value>, x: &Value) -> Form {
    let mut repos = vec![(String::new(), "Choose a repository".to_string())];
    repos.extend(arr(&x["repositories"]).iter().map(|r| (s(r, "id").into_owned(), s(r, "name").into_owned())));
    let mut repo = F::new("repositoryId", "Git repository", FK::Select(repos))
        .required()
        .hint("The repository holding your TOML resource files. Add it under Git repositories first.");
    let mut prune = F::new(
        "prune",
        "Prune resources removed from Git. Repository configurations and saved Stack definitions this sync created are forgotten; running services and containers are never torn down.",
        FK::Check,
    );
    let mut notice = F::new("", "", FK::Note).hint("Saving discards the current plan. Refresh to compare Git with your configuration again.");
    notice.item = 15;
    let mut name = F::text("name", "Sync name").required().placeholder("Production");
    let mut path = F::text("path", "Resource path")
        .required()
        .value("resources")
        .hint("A .toml file, or a directory whose .toml files (including subdirectories) are merged in path order. Use . for the repository root.");
    if let Some(v) = v {
        name.value = s(v, "name").into_owned();
        repo.choose(&s(v, "repositoryId"));
        path.value = s(v, "path").into_owned();
        prune.on = v["prune"].as_bool() == Some(true);
    }
    let (method, url) = match v {
        Some(v) => ("PUT", format!("/api/gitops/syncs/{}", crate::search::encode(&s(v, "id")))),
        None => ("POST", "/api/gitops/syncs".to_string()),
    };
    let mut f = Form::new("rs-form", if v.is_some() { "Edit Resource Sync" } else { "Add Resource Sync" }, method, url, vec![name, repo, path, prune, notice]);
    f.submit = "Save Sync".into();
    f.base = json!({ "version": v.and_then(|v| v["version"].as_i64()).unwrap_or(0) });
    f.done = "Sync saved.".into();
    f.saved = Some(again);
    f
}

/// The plan, step by step: what each would do and its diff, then the
/// review box and Apply, as the web's dialog.
fn plan_form(v: &Value, plan: &Value) -> Form {
    ASKED.with(|a| *a.borrow_mut() = json!({ "id": s(v, "id"), "digest": s(plan, "digest") }));
    let mut fields = vec![
        F::line("", &[("Commit", 4), (&short(&s(plan, "commit"), 12), 2)]),
        F::line("", &[("Files", 4), (&arr(&plan["files"]).iter().filter_map(Value::as_str).collect::<Vec<_>>().join(", "), 2)]),
    ];
    let sources: Vec<String> = arr(&plan["sources"]).iter().map(|x| format!("{} @ {}", s(x, "repository"), short(&s(x, "commit"), 12))).collect();
    if !sources.is_empty() {
        fields.push(F::line("", &[("Sources", 4), (&sources.join(", "), 2)]));
    }
    fields.push(F::line("", &[("Changes", 4), (&counts(&plan["summary"]), 0)]));
    for st in arr(&plan["steps"]) {
        let start = fields.len();
        let action = s(&st, "action");
        let tone = match action.as_ref() {
            "unchanged" | "retain" => 10,
            "delete" => 13,
            _ => 12,
        };
        let head = format!("{} · {}", s(&st, "kind"), s(&st, "name"));
        let on = format!("on {}", s(&st, "environment"));
        let mut pieces: Vec<(&str, i32)> = vec![(&action, tone), (&head, 1)];
        if !s(&st, "environment").is_empty() {
            pieces.push((&on, 4));
        }
        if st["deploy"].as_bool() == Some(true) {
            pieces.push(("deploys", 11));
        }
        let mut h = F::line("", &pieces);
        h.group = "step";
        fields.push(h);
        let after: Vec<String> = arr(&st["after"]).iter().filter_map(Value::as_str).map(String::from).collect();
        if !after.is_empty() {
            fields.push(F::line("", &[(&format!("After {}", after.join(", ")), 4)]));
        }
        for n in arr(&st["notes"]) {
            fields.push(F::line("", &[(n.as_str().unwrap_or(""), 0)]));
        }
        let diff = s(&st, "diff");
        if !diff.is_empty() {
            // Shown at once, except for what is new (the web's closed details).
            let open = action != "create";
            let mut toggle = F::line("", &[("Changes", if open { 25 } else { 24 })]);
            toggle.group = "toggle";
            fields.push(toggle);
            let mut d = F::new("", "", FK::Multi);
            d.value = diff.into_owned();
            d.mono = true;
            d.disabled = true;
            d.rows = d.value.lines().count().clamp(2, 16) as u32;
            d.hidden = !open;
            fields.push(d);
        }
        // Each step in its own box, as the web's list.
        let n = fields.len() - start;
        for (k, x) in fields[start..].iter_mut().enumerate() {
            x.frame = if n == 1 {
                4
            } else if k == 0 {
                1
            } else if k + 1 == n {
                3
            } else {
                2
            };
        }
        // A closed diff: its toggle closes the box.
        if n > 2 && fields.last().is_some_and(|d| d.hidden) {
            fields[start + n - 2].frame = 3;
        }
    }
    let changes = pending(&plan["summary"]);
    let mut f = Form::new("rs-plan", &format!("{} · plan", s(v, "name")), "POST", String::new(), vec![]);
    if changes > 0 {
        fields.push(F::new(
            "_reviewed",
            "I reviewed these changes. Apply runs them in order and stops at the first failure. It re-fetches exactly this commit and refuses to run if Git or the current configuration changed since this plan.",
            FK::Check,
        ));
        f.submit = format!("Apply {changes} Change(s)");
        f.ready = |f| f.get("_reviewed").is_some_and(|x| x.on);
    } else {
        let mut none = F::new("", "", FK::Note).hint("Git and the current configuration match. Nothing to apply.");
        none.item = 6;
        fields.push(none);
        f.submit = String::new();
    }
    f.fields = fields;
    f.cancel = "Close".into();
    f.wide = true;
    f.press = |f, i, _| {
        if f.fields[i].group == "toggle" {
            if let Some(d) = f.fields.get_mut(i + 1) {
                d.hidden = !d.hidden;
            }
            let open = f.fields.get(i + 1).is_some_and(|d| !d.hidden);
            if let Some(tone) = f.fields[i].table_tones.first_mut() {
                *tone = if open { 25 } else { 24 };
            }
            // The box closes under the diff when it shows, else under the toggle.
            f.fields[i].frame = if open { 2 } else { 3 };
        }
    };
    f.local = Some(|app, _| {
        let a = ASKED.with(|a| a.borrow().clone());
        app.close_form();
        super::vulnerabilities::job(app, format!("/api/gitops/syncs/{}/apply", crate::search::encode(&s(&a, "id"))), json!({ "digest": s(&a, "digest") }));
    });
    f
}

fn export_form(toml: &str, schema: &str) -> Form {
    EXPORTED.with(|e| *e.borrow_mut() = toml.to_string());
    let mut about = F::new("", "", FK::Note).hint(&format!(
        "Repositories, saved Compose Stacks and sync-managed deployments. Credentials and webhook secrets are never included; Compose files may contain secrets, so review before committing. Add #:schema {schema} as the first line for editor autocomplete."
    ));
    about.item = 6;
    let mut x = F::new("", "", FK::Multi);
    x.value = if toml.is_empty() { "# Nothing to export yet".into() } else { toml.into() };
    x.mono = true;
    x.disabled = true;
    x.rows = x.value.lines().count().clamp(3, 20) as u32;
    let mut f = Form::new("rs-export", "Current Configuration as TOML", "GET", String::new(), vec![about, x]);
    f.wide = true;
    f.cancel = String::new();
    f.buttons = vec![("rs-copy", "Copy".into())];
    f.buttons_right = true;
    f.submit = "Done".into();
    f.local = Some(|app, _| app.close_form());
    f
}

// ---- GitOps Automation --------------------------------------------------------------

const DAYS: [(&str, &str); 7] = [("mon", "Mon"), ("tue", "Tue"), ("wed", "Wed"), ("thu", "Thu"), ("fri", "Fri"), ("sat", "Sat"), ("sun", "Sun")];

/// The repositories and syncs automation can keep in step: (kind, id,
/// name, detail).
fn targets(x: &Value) -> Vec<(String, String, String, String)> {
    let mut out: Vec<_> = arr(&x["repositories"])
        .iter()
        .map(|r| {
            let commit = s(r, "commit");
            let at = if commit.is_empty() { s(r, "branch").into_owned() } else { format!("pinned {}", short(&commit, 12)) };
            let deploys = !s(r, "composePath").is_empty() && !s(r, "environmentId").is_empty();
            (
                "repository".to_string(),
                s(r, "id").into_owned(),
                s(r, "name").into_owned(),
                format!("{at}{}", if deploys { " · deploys" } else { " · fetch only" }),
            )
        })
        .collect();
    out.extend(
        arr(&x["syncs"]).iter().map(|v| ("sync".to_string(), s(v, "id").into_owned(), s(v, "name").into_owned(), format!("Resource sync · {}", s(v, "path")))),
    );
    out
}

fn find<'a>(all: &'a [Value], kind: &str, id: &str) -> Option<&'a Value> {
    all.iter().find(|a| s(a, "targetKind") == kind && s(a, "targetId") == id)
}

fn every(n: i64) -> String {
    if n == 0 {
        "off".into()
    } else if n % 1440 == 0 {
        format!("every {} day{}", n / 1440, if n == 1440 { "" } else { "s" })
    } else if n % 60 == 0 {
        format!("every {} h", n / 60)
    } else {
        format!("every {n} min")
    }
}

fn auto_status(a: &Value) -> (String, i32) {
    if a["enabled"].as_bool() != Some(true) {
        return ("Paused".into(), 14);
    }
    match s(a, "status").as_ref() {
        "current" => ("Up to date".into(), 11),
        "waiting" => ("Waiting for window".into(), 12),
        "queued" => ("Run queued".into(), 14),
        "error" => ("Needs attention".into(), 13),
        _ => ("Not run yet".into(), 14),
    }
}

fn summary(a: &Value) -> String {
    let mut parts =
        vec![format!("Poll {}", every(a["pollMinutes"].as_i64().unwrap_or(0))), format!("Reconcile {}", every(a["reconcileMinutes"].as_i64().unwrap_or(0)))];
    if a["autoApply"].as_bool() == Some(true) {
        parts.push("Applies automatically".into());
    }
    let n = arr(&a["windows"]).len();
    if n > 0 {
        parts.push(format!("{n} change window{} ({})", if n > 1 { "s" } else { "" }, s(a, "timezone")));
    }
    if a["gitOnly"].as_bool() == Some(true) {
        parts.push("Git-only".into());
    }
    // The web wraps the parts in its narrow column once there are several.
    parts.join(if parts.len() > 2 {
        "
"
    } else {
        "    "
    })
}

pub fn draw_gitops(st: &crate::AppState, p: &super::catalog::Page) {
    let (all, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(GITOPS.title.into());
    let list = targets(&x);
    let mut rows: Vec<crate::KRow> = list
        .iter()
        .map(|(kind, id, name, detail)| {
            let mut source = t(name.clone()).bold();
            source.sub = detail.as_str().into();
            let a = find(&all, kind, id);
            let auto = match a {
                Some(a) => t(summary(a)),
                None => {
                    let mut m = t("");
                    m.sub = "Manual and webhooks only".into();
                    m
                }
            };
            let state = match a {
                Some(a) => {
                    let (label, tone) = auto_status(a);
                    let mut c = t(label).tone(tone);
                    let job = s(a, "lastJobState");
                    c.sub = format!("{}{}", s(a, "message"), if job.is_empty() { String::new() } else { format!(" · last run {job}") }).into();
                    c
                }
                None => t(""),
            };
            let mut acts = t("");
            acts.button = if a.is_some() { "Edit" } else { "Automate" }.into();
            if a.is_none() {
                acts.lead = PLUS.into();
            } else {
                acts.button2 = "Run Now".into();
                acts.lead2 = PLAY.into();
                acts.plain2 = true;
            }
            row(vec![source, auto, state, acts])
        })
        .collect();
    if rows.is_empty() {
        let mut m = t("");
        m.sub = "Add a Git repository or resource sync first.".into();
        rows.push(row(vec![m]));
    }
    let k = crate::kube::table(sec("go-list", 0, ""), &["SOURCE", "AUTOMATION", "STATUS", "ACTIONS"], &[0.27, 0.3, 0.28, 0.15], rows);
    crate::panels::show(st, "gitops", GITOPS.description, vec![], vec![crate::kube::one(k)]);
}

/// One change window's fields: its days across, then start and end on a
/// line with Remove.
fn window_fields(w: &Value, n: usize) -> Vec<F> {
    let mut days = F::new("", "", FK::Checks(DAYS.iter().map(|(v, l)| (v.to_string(), l.to_string())).collect()));
    let on: Vec<String> = arr(&w["days"]).iter().filter_map(Value::as_str).map(String::from).collect();
    days.picked = DAYS.iter().map(|(d, _)| on.iter().any(|x| x == d)).collect();
    days.across = true;
    days.group = "win";
    let mut start = F::text("", &format!("Window {n} start")).value(&s(w, "start")).valid(hhmm, "Enter a time such as 20:00.");
    start.inline = true;
    start.button = "Remove".into();
    start.group = "win";
    let mut end = F::text("", &format!("Window {n} end")).value(&s(w, "end")).valid(hhmm, "Enter a time such as 23:00.");
    end.inline = true;
    end.group = "win";
    vec![days, start, end]
}

pub(crate) fn hhmm(t: &str) -> bool {
    let Some((h, m)) = t.trim().split_once(':') else { return false };
    h.len() == 2 && m.len() == 2 && h.parse::<u8>().is_ok_and(|h| h < 24) && m.parse::<u8>().is_ok_and(|m| m < 60)
}

fn windows_of(f: &Form) -> Vec<Value> {
    let win: Vec<&F> = f.fields.iter().filter(|x| x.group == "win").collect();
    win.chunks(3)
        .filter(|c| c.len() == 3)
        .map(|c| {
            let days: Vec<&str> = DAYS.iter().zip(&c[0].picked).filter(|(_, on)| **on).map(|((d, _), _)| *d).collect();
            json!({ "days": days, "start": c[1].value.trim(), "end": c[2].value.trim() })
        })
        .collect()
}

fn automation_form(kind: &str, id: &str, name: &str, a: Option<&Value>) -> Form {
    let sync = kind == "sync";
    let mut enabled = F::new("enabled", "Enabled", FK::Check);
    enabled.on = a.map(|a| a["enabled"].as_bool() == Some(true)).unwrap_or(true);
    let num = |v: Option<i64>, d: i64| v.unwrap_or(d).to_string();
    let poll = F::new("pollMinutes", "Poll for new commits (minutes)", FK::Number)
        .half()
        .value(&num(a.and_then(|a| a["pollMinutes"].as_i64()), 5))
        .hint("0 turns polling off. Webhooks still work alongside polling.")
        .valid(|t| t.trim().parse::<i64>().is_ok_and(|n| (0..=1440).contains(&n)), "Enter 0 to 1440 minutes.");
    let reconcile = F::new("reconcileMinutes", "Reconcile (minutes)", FK::Number)
        .half()
        .value(&num(a.and_then(|a| a["reconcileMinutes"].as_i64()), 0))
        .hint(if sync {
            "Re-plans on a schedule even without new commits, correcting configuration drift. 0 turns it off."
        } else {
            "Redeploys on a schedule even without new commits, restoring stopped or changed services. 0 turns it off."
        })
        .valid(|t| t.trim().parse::<i64>().is_ok_and(|n| (0..=10080).contains(&n)), "Enter 0 to 10080 minutes.");
    let mut fields = vec![enabled, poll, reconcile];
    let mut auto =
        F::new("autoApply", "Apply changes automatically, without review. Otherwise automatic runs only refresh the plan for you to review.", FK::Check);
    auto.on = a.is_some_and(|a| a["autoApply"].as_bool() == Some(true));
    auto.hidden = !sync;
    fields.push(auto);
    let mut git_only = F::new("gitOnly", "Git-only: refuse manual edits, redeploys and removals of the resources this source manages", FK::Check);
    git_only.on = a.is_some_and(|a| a["gitOnly"].as_bool() == Some(true));
    fields.push(git_only);
    let mut legend = F::new("", "Change windows", FK::Note);
    legend.item = 6;
    legend.frame = 1;
    fields.push(legend);
    let mut about = F::new("", "", FK::Note)
        .hint("Automatic runs and webhook deployments wait for a window. Leave empty to allow changes at any time. Manual runs are not limited.");
    about.frame = 2;
    fields.push(about);
    let mut tz = F::text("timezone", "Time zone").value(&a.map(|a| s(a, "timezone").into_owned()).unwrap_or_else(|| "UTC".to_string()));
    tz.frame = 2;
    fields.push(tz);
    for (i, w) in a.map(|a| arr(&a["windows"])).unwrap_or_default().iter().enumerate() {
        for mut x in window_fields(w, i + 1) {
            x.frame = 2;
            fields.push(x);
        }
    }
    let mut add = F::new("", "", FK::Note);
    add.button = "Add Change Window".into();
    add.lead = PLUS;
    add.group = "add";
    add.frame = 3;
    fields.push(add);
    if let Some(a) = a {
        let mut owner = F::new("", "", FK::Note).hint(&format!("Automatic runs act as {}; saving makes you their actor.", s(a, "owner")));
        owner.item = 6;
        fields.push(owner);
    }
    let path = format!("/api/gitops/automations/{}/{}", crate::search::encode(kind), crate::search::encode(id));
    let mut f = Form::new("go-form", &format!("Automate {name}"), "PUT", path, fields);
    f.wide = true;
    f.submit = "Save Automation".into();
    f.base = json!({ "version": a.and_then(|a| a["version"].as_i64()).unwrap_or(0) });
    if a.is_some() {
        f.buttons = vec![("go-delete", "Remove Automation".into())];
        f.button_leads = vec![TRASH];
    }
    f.press = |f, i, _| {
        if f.fields[i].group == "add" {
            let n = f.fields.iter().filter(|x| x.group == "win").count() / 3 + 1;
            let w = json!({ "days": ["mon", "tue", "wed", "thu"], "start": "20:00", "end": "23:00" });
            for (k, mut x) in window_fields(&w, n).into_iter().enumerate() {
                x.frame = 2;
                f.fields.insert(i + k, x);
            }
        } else if f.fields[i].button == "Remove" && i >= 1 {
            f.fields.drain(i - 1..=i + 1);
        }
    };
    f.shape = |f, body| {
        body["windows"] = json!(windows_of(f));
        for k in ["pollMinutes", "reconcileMinutes"] {
            if let Some(n) = body[k].as_str().and_then(|t| t.trim().parse::<i64>().ok()) {
                body[k] = json!(n);
            }
        }
    };
    f.done = "Automation saved.".into();
    f.saved = Some(again);
    f
}

// ---- Clicks -------------------------------------------------------------------------

/// Copy (the export) and Remove Automation (for good: the browser).
pub fn form_button(app: &crate::App, id: &str) -> bool {
    match id {
        "rs-copy" => {
            let text = EXPORTED.with(|e| e.borrow().clone());
            let ok = arboard::Clipboard::new().and_then(|mut c| c.set_text(text)).is_ok();
            app.summary(if ok { "Copied." } else { "Could not copy." });
        }
        "go-delete" => {
            app.close_form();
            app.open_browser(GITOPS.web);
        }
        _ => return false,
    }
    true
}

pub fn header(app: &crate::App, id: &str) -> bool {
    match id {
        "rs-refresh-all" => again(app),
        "rs-new" => {
            if let Some((_, x)) = page_data(app) {
                app.open_form(sync_form(None, &x));
            }
        }
        "rs-export" => super::vulnerabilities::call(app, "GET", "/api/gitops/export".into(), None, |app, v| {
            let schema = page_data(app).map(|(_, x)| s(&x, "schema").into_owned()).unwrap_or_default();
            app.open_form(export_form(&s(v, "toml"), &schema));
        }),
        _ => return false,
    }
    true
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, item: i32) {
    let Some((all, x)) = page_data(app) else { return };
    if sid == "go-list" {
        let Some((kind, tid, name, _)) = targets(&x).get(row.max(0) as usize).cloned() else { return };
        let a = find(&all, &kind, &tid).cloned();
        match (id, a) {
            ("cell-button", a) if item == 3 => app.open_form(automation_form(&kind, &tid, &name, a.as_ref())),
            ("cell-button2", Some(_)) => super::vulnerabilities::job(
                app,
                format!("/api/gitops/automations/{}/{}/run", crate::search::encode(&kind), crate::search::encode(&tid)),
                json!({}),
            ),
            _ => {}
        }
        return;
    }
    let Some(v) = sid.strip_prefix("rs-card-").and_then(|i| i.parse::<usize>().ok()).and_then(|i| all.get(i)) else { return };
    let path = |what: &str| format!("/api/gitops/syncs/{}{what}", crate::search::encode(&s(v, "id")));
    match id {
        "rs-refresh" => super::vulnerabilities::job(app, path("/refresh"), json!({})),
        "rs-review" => {
            ASKED.with(|a| *a.borrow_mut() = v.clone());
            super::vulnerabilities::call(app, "GET", path("/plan"), None, |app, plan| {
                let v = ASKED.with(|a| a.borrow().clone());
                app.open_form(plan_form(&v, plan));
            });
        }
        "rs-edit" => app.open_form(sync_form(Some(v), &x)),
        // Forgetting removes the sync for good: in the browser.
        "rs-forget" => app.open_browser(SYNCS.web),
        _ => {}
    }
}

/// The demo's dialogs.
pub fn demo_form(slug: &str, id: &str) -> Option<Form> {
    let d = demo_data();
    let x = demo_extra(slug);
    let first = &d["/gitops/syncs"][0];
    match (slug, id) {
        ("syncs", "new") => Some(sync_form(None, &x)),
        ("syncs", "edit") => Some(sync_form(Some(first), &x)),
        ("syncs", "plan") => Some(plan_form(first, &d["/gitops/syncs/s1/plan"])),
        ("syncs", "export") => Some(export_form(&s(&d["/gitops/export"], "toml"), &s(&x, "schema"))),
        ("gitops", "edit") => Some(automation_form("repository", "g1", "homelab-stacks", d["/gitops/automations"].get(0))),
        ("gitops", "new") => Some(automation_form("repository", "g2", "website", None)),
        ("gitops", "sync") => Some(automation_form("sync", "s1", "Production", d["/gitops/automations"].get(1))),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static GITOPS: Spec = Spec {
    slug: "gitops",
    crumb: "Automation › GitOps Automation",
    title: "GitOps Automation",
    description: "Deploy from Git without clicking: poll for new commits, reconcile drift on a schedule, apply only inside change windows, and make managed resources Git-only.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/gitops/automations",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Source", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "Add a Git repository or resource sync first.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/gitops/automations"]]),
    }],
    web: "/#GitOps%20automation",
    live: "api:/gitops",
    hint: "",
};

pub static SYNCS: Spec = Spec {
    slug: "syncs",
    crumb: "Automation › Resource Syncs",
    title: "Resource Syncs",
    description: "Your infrastructure as code — declared in Git, reviewed here, applied in order.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/gitops/syncs",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Sync", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No resource syncs.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/gitops/syncs"]]),
    }],
    web: "/#Resource%20syncs",
    live: "api:/gitops",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn sync_states_read_as_the_web() {
        let d = demo_data();
        let s = arr(&d["/gitops/syncs"]);
        assert_eq!(status(&s[0]), ("Changes to review", 2));
        assert_eq!(status(&s[1]), ("Applied", 1));
        assert_eq!(status(&s[2]), ("Not planned", 4));
        assert_eq!(counts(&s[0]["summary"]), "1 create · 1 update · 4 unchanged");
        assert_eq!(every(1440), "every 1 day");
        assert_eq!(every(120), "every 2 h");
    }

    #[test]
    fn the_editor_sends_windows_and_numbers() {
        let d = demo_data();
        let mut f = automation_form("repository", "g1", "homelab-stacks", d["/gitops/automations"].get(0));
        let add = f.fields.iter().position(|x| x.group == "add").unwrap();
        (f.press)(&mut f, add, 0);
        let body = f.body();
        let mut body = body;
        (f.shape)(&f, &mut body);
        assert_eq!(body["windows"].as_array().unwrap().len(), 2);
        assert_eq!(body["windows"][0]["days"], json!(["mon", "tue", "wed", "thu"]));
        assert_eq!(body["pollMinutes"], 5);
        let remove = f.fields.iter().position(|x| x.button == "Remove").unwrap();
        (f.press)(&mut f, remove, 0);
        assert_eq!(windows_of(&f).len(), 1);
    }

    #[test]
    fn a_plan_needs_review_before_apply() {
        let d = demo_data();
        let mut f = plan_form(&d["/gitops/syncs"][0], &d["/gitops/syncs/s1/plan"]);
        assert_eq!(f.submit, "Apply 2 Change(s)");
        assert!(!(f.ready)(&f));
        f.field("_reviewed").unwrap().on = true;
        assert!((f.ready)(&f));
    }
}
