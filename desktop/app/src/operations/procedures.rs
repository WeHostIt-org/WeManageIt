//! Procedures (Automation, administrators), as the web's page: a card for
//! each procedure with its stages in order, Run Procedure, Edit, the
//! webhook secret and Delete (which moves it to its workspace's trash).
//! Create Procedure and Edit open the stage editor: stages in order, each
//! with its parallel actions and their targets.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, details, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{row, sec, t, Cx};
use crate::TableCell;

/// Lucide's workflow, before the intro.
const WORKFLOW: &str = "M5 3h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z M7 11v4a2 2 0 0 0 2 2h4 M15 13h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2z";
/// Lucide's play, before Run Procedure.
const PLAY: &str = "M6 3l14 9-14 9V3z";
const PLUS: &str = "M5 12h14 M12 5v14";

/// The actions a step can take: (action, label, the kind of target).
const ACTIONS: [(&str, &str, &str); 19] = [
    ("git.sync", "Sync Git repository", "git"),
    ("git.deploy", "Deploy from Git", "git"),
    ("compose.validate", "Validate Compose Stack", "stack"),
    ("compose.deploy", "Deploy Compose Stack", "stack"),
    ("compose.start", "Start Compose Stack", "stack"),
    ("compose.stop", "Stop Compose Stack", "stack"),
    ("compose.down", "Take down Compose Stack", "stack"),
    ("image.pull", "Pull public image", "environment"),
    ("image.updates", "Check image updates and apply automatic updates", "environment"),
    ("checkout.pull", "Pull checkout on its Server", "checkout"),
    ("checkout.run", "Run a checkout's saved command", "checkout"),
    ("build.run", "Build an image", "build"),
    ("database.backup", "Back up the Core database", "database"),
    ("backup.run", "Run a backup policy", "backup-policy"),
    ("backup.restoretest", "Test restoring a backup policy's latest snapshot", "backup-policy"),
    ("backup.verify", "Check a backup repository's integrity", "backup-repository"),
    ("backup.replicate", "Copy snapshots into a backup repository", "backup-repository"),
    ("vulnerability.scan", "Scan for vulnerabilities", "environment"),
    ("action.run", "Run an Action", "action"),
];

thread_local! {
    /// What the editor chooses targets from.
    static TARGETS: RefCell<Vec<Value>> = const { RefCell::new(Vec::new()) };
    /// The procedure a confirmation is about.
    static ASKED: RefCell<Value> = const { RefCell::new(Value::Null) };
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let get = |p: &'static str, q: &'static [(&'static str, &'static str)]| async move { client.call("GET", p, q, None).await.unwrap_or(Value::Null) };
    json!({
        "targets": get("/api/procedures/targets", &[]).await,
        "details": get("/api/resources", &[("kind", "procedure"), ("limit", "500"), ("offset", "0")]).await,
        "workspace": super::catalog::workspace_id(),
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    json!({
        "targets": d["/procedures/targets"],
        "details": d["/resources?kind=procedure&limit=500&offset=0"],
        "workspace": "",
    })
}

// ---- The page -----------------------------------------------------------------------

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (all, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(PROCEDURES.title.into());
    let mut intro = sec("pr-intro", 25, "");
    let mut line = t("A clear order of operations");
    line.sub = "Parallel work within each stage. A checkpoint before the next. Every operation recorded in Executions.".into();
    line.lead = WORKFLOW.into();
    let mut r = row(vec![line]);
    r.kind = 5;
    intro.rows = super::model(vec![r]);
    let mut bands = vec![crate::kube::one(intro)];
    if all.is_empty() {
        let mut k = sec("pr-empty", 14, "Give Repeatable Work a Routine");
        k.note = "Start with a Git sync, validate your Stacks, then deploy. Add stages to define what happens next.".into();
        bands.push(crate::kube::one(k));
    }
    for (i, p) in all.iter().enumerate() {
        bands.push(crate::kube::one(card(i, p, &x)));
    }
    let head = vec![crate::ActionItem { id: "pr-new".into(), label: "Create Procedure".into(), primary: true, needs_row: false, danger: false }];
    crate::panels::show(st, "procedures", PROCEDURES.description, head, bands);
}

fn card(i: usize, p: &Value, x: &Value) -> crate::KSec {
    let mut name = t(s(p, "name").into_owned());
    let words = s(p, "description");
    name.sub = if words.is_empty() { "A repeatable workflow for your infrastructure.".into() } else { words.as_ref().into() };
    let webhook = p["webhook"].as_bool() == Some(true);
    let mut rows = vec![row(vec![name, t(if webhook { "Webhook enabled" } else { "Manual / API" }).tone(4)])];
    // The details without the description, which the heading shows.
    if let Some(d) = details(x, &s(p, "id")) {
        let tags: Vec<String> = arr(&d["tags"]).iter().filter_map(Value::as_str).map(String::from).collect();
        let empty = tags.is_empty() && arr(&d["links"]).is_empty() && s(d, "description").is_empty();
        let mut cells = vec![t("")];
        cells.extend(tags.into_iter().map(t));
        let mut edit = t("");
        edit.button = if empty { "Add Details" } else { "Edit Details" }.into();
        edit.lead = super::checkouts::PENCIL.into();
        cells.push(edit);
        let mut r = row(cells);
        r.kind = 1;
        rows.push(r);
    }
    let stages: Vec<crate::KCell> = arr(&p["stages"])
        .iter()
        .enumerate()
        .map(|(n, st)| {
            let steps = arr(&st["steps"]);
            let mut c = t(s(st, "name").into_owned());
            c.sub2 = format!("{:02}", n + 1).into();
            c.sub = format!(
                "{} {} · {}",
                steps.len(),
                if steps.len() == 1 { "action" } else { "parallel actions" },
                if steps.iter().any(|a| !arr(&a["tags"]).is_empty()) { "includes tag targets" } else { "selected resources" }
            )
            .into();
            c
        })
        .collect();
    let mut outline = row(stages);
    outline.kind = 6;
    rows.push(outline);
    let mut k = sec(&format!("pr-card-{i}"), 24, "");
    k.rows = super::model(rows);
    let mut run = crate::kube::act("pr-run", "Run Procedure", true);
    run.lead = PLAY.into();
    let mut buttons = vec![run, crate::kube::act("pr-edit", "Edit", false)];
    if webhook {
        buttons.push(crate::kube::act(
            "pr-secret",
            if p["hasSecret"].as_bool() == Some(true) { "Rotate Webhook Secret" } else { "Generate Webhook Secret" },
            false,
        ));
    }
    buttons.push(crate::kube::act("pr-delete", "Delete", false));
    k.buttons = super::model(buttons);
    k
}

// ---- The stage editor ---------------------------------------------------------------

fn kind_of(action: &str) -> &'static str {
    ACTIONS.iter().find(|a| a.0 == action).map(|a| a.2).unwrap_or("")
}

fn first_of(kind: &str) -> &'static str {
    match kind {
        "git" => "repository",
        "stack" => "Compose Stack",
        "checkout" => "checkout",
        "build" => "build",
        "backup-policy" => "backup policy",
        "action" => "Action",
        _ => "Docker environment",
    }
}

/// Whether the shown edition serves a step's action (the web's
/// procedureStepServed).
fn served(action: &str) -> bool {
    let module = match action {
        a if a.starts_with("git.") => "git",
        a if a.starts_with("compose.") => "stacks",
        "image.pull" => "containers",
        "image.updates" => "updates",
        "vulnerability.scan" => "vulnerabilities",
        a if a.starts_with("checkout.") => "checkouts",
        "build.run" => "builds",
        "database.backup" => "backups",
        a if a.starts_with("backup.") => "backuppolicies",
        "action.run" => "actions",
        a if a.starts_with("plugin:") => "plugins",
        _ => return true,
    };
    crate::nav::serves_module(module)
}

/// The actions a step may choose, with the one it has kept when the
/// edition no longer serves it, marked Not Included.
fn action_choices(current: &str) -> Vec<(String, String)> {
    ACTIONS
        .iter()
        .filter(|x| x.0 == current || served(x.0))
        .map(|x| (x.0.to_string(), if served(x.0) { x.1.to_string() } else { format!("{} (Not Included)", x.1) }))
        .collect()
}

fn new_step() -> Value {
    let action = ACTIONS.iter().map(|x| x.0).find(|a| served(a)).unwrap_or("git.sync");
    json!({"action": action, "targets": [], "tags": []})
}

fn new_stage(n: usize) -> Value {
    json!({"name": format!("Stage {}", n + 1), "steps": [new_step()]})
}

fn strings(v: &Value) -> Vec<String> {
    arr(v).iter().filter_map(Value::as_str).map(String::from).collect()
}

/// The editor's rows for these stages: each stage a gray group, its
/// actions white cards in it.
fn stage_fields(stages: &[Value]) -> Vec<F> {
    let targets = TARGETS.with(|t| t.borrow().clone());
    let mut out = vec![];
    for (i, st) in stages.iter().enumerate() {
        let mut head = F::text("", &format!("Stage {} name", i + 1)).required().value(&s(st, "name"));
        head.group = "stage";
        head.item = 16;
        head.tag = format!("{:02}", i + 1);
        head.button = "Remove Stage".into();
        head.button_off = if stages.len() == 1 {
            4
        } else if i == 0 {
            1
        } else if i + 1 == stages.len() {
            2
        } else {
            0
        };
        head.shade = 1;
        out.push(head);
        let steps = arr(&st["steps"]);
        for (j, step) in steps.iter().enumerate() {
            let action = s(step, "action").into_owned();
            let kind = kind_of(&action);
            let mut a = F::new("", &format!("Action {}.{}", i + 1, j + 1), FK::Select(action_choices(&action))).half();
            a.choose(&action);
            a.group = "action";
            a.about = action.clone();
            a.frame = 1;
            let tags = strings(&step["tags"]);
            let by_tags = !tags.is_empty();
            let mut mode = F::new(
                "",
                "Target selection",
                FK::Select(vec![("explicit".into(), "Select resources".into()), ("tags".into(), "Match environment tags".into())]),
            )
            .half();
            mode.choose(if by_tags { "tags" } else { "explicit" });
            mode.group = "mode";
            mode.about = if by_tags { "tags" } else { "explicit" }.into();
            mode.frame = 2;
            out.extend([a, mode]);
            if by_tags {
                let mut f = F::text("", "Environment tags")
                    .required()
                    .hint("Comma-separated. Targets must match every tag; resolved when you submit the run.")
                    .value(&tags.join(","));
                f.group = "tags";
                f.frame = 2;
                out.push(f);
            } else {
                let mut legend = F::new("", "Resources · select one or more", FK::Note);
                legend.item = 6;
                legend.group = "legend";
                legend.frame = 2;
                out.push(legend);
                let chosen = strings(&step["targets"]);
                let candidates: Vec<&Value> = targets.iter().filter(|t| s(t, "kind") == kind).collect();
                if candidates.is_empty() {
                    let mut none = F::new("", "", FK::Note).hint(&format!("Create a {} first.", first_of(kind)));
                    none.item = 6;
                    none.group = "none";
                    none.frame = 2;
                    out.push(none);
                }
                let mut options: Vec<(String, String)> = chosen
                    .iter()
                    .filter(|id| !candidates.iter().any(|t| s(t, "id") == id.as_str()))
                    .map(|id| (id.clone(), format!("Unavailable resource ({id}) — deselect to replace")))
                    .collect();
                let mut notes = vec![String::new(); options.len()];
                options.extend(candidates.iter().map(|t| (s(t, "id").into_owned(), s(t, "name").into_owned())));
                notes.extend(candidates.iter().map(|t| strings(&t["tags"]).join(" · ")));
                if !options.is_empty() {
                    let mut pick = F::new("", "", FK::Checks(options.clone()));
                    pick.picked = options.iter().map(|o| chosen.contains(&o.0)).collect();
                    pick.notes = notes;
                    pick.group = "targets";
                    pick.frame = 2;
                    out.push(pick);
                }
            }
            if action == "action.run" {
                let mut f = F::new("", "Action inputs (JSON)", FK::Multi)
                    .hint("Checked against each Action's inputs when the Procedure runs.")
                    .value(&serde_json::to_string_pretty(step.get("arguments").unwrap_or(&json!({}))).unwrap_or_default())
                    .valid(|v| serde_json::from_str::<Value>(v).is_ok_and(|x| x.is_object()), "Inputs must be a JSON object");
                f.mono = true;
                f.rows = 3;
                f.group = "args";
                f.frame = 2;
                out.push(f);
            }
            if action == "image.pull" {
                let mut f = F::text("", "Public image reference").required().placeholder("nginx:stable").value(&s(step, "image"));
                f.group = "image";
                f.frame = 2;
                out.push(f);
            }
            let mut rm = F::new("", "", FK::Note);
            rm.button = "Remove Action".into();
            rm.button_off = if steps.len() == 1 { 1 } else { 0 };
            rm.group = "rm-action";
            rm.frame = 3;
            out.push(rm);
        }
        let mut add = F::new("", "", FK::Note);
        add.button = "Add Parallel Action".into();
        add.lead = PLUS;
        add.button_off = if steps.len() >= 16 { 1 } else { 0 };
        add.group = "add-action";
        out.push(add);
    }
    // Every row of a stage is in its gray group; the last closes it.
    let mut open = false;
    for f in out.iter_mut() {
        if f.group == "stage" {
            open = true;
            continue;
        }
        if open {
            f.shade = if f.group == "add-action" { 3 } else { 2 };
            if f.group == "add-action" {
                open = false;
            }
        }
    }
    let mut next = F::new("", "", FK::Note);
    next.button = "Add Next Stage".into();
    next.lead = PLUS;
    next.button_off = if stages.len() >= 16 { 1 } else { 0 };
    next.group = "add-stage";
    out.push(next);
    out
}

/// The stages as the editor holds them now. A step whose action or
/// target selection changed starts again with no targets, as the web's.
fn stages_of(f: &Form) -> Vec<Value> {
    let mut stages: Vec<Value> = vec![];
    for x in &f.fields {
        match x.group {
            "stage" => stages.push(json!({"name": x.value.trim(), "steps": []})),
            "action" => {
                let action = x.choice().to_string();
                let mut step = json!({"action": action, "targets": [], "tags": []});
                if action != x.about {
                    step["_reset"] = json!(true);
                }
                if let Some(st) = stages.last_mut() {
                    if let Some(a) = st["steps"].as_array_mut() {
                        a.push(step);
                    }
                }
            }
            _ => {
                let Some(step) = stages.last_mut().and_then(|st| st["steps"].as_array_mut()).and_then(|a| a.last_mut()) else { continue };
                let reset = step["_reset"].as_bool() == Some(true);
                match x.group {
                    "mode" => {
                        if x.choice() != x.about {
                            step["_reset"] = json!(true);
                            if x.choice() == "tags" {
                                step["tags"] = json!([""]);
                            }
                        } else if x.choice() == "tags" && !reset {
                            step["tags"] = json!([""]);
                        }
                    }
                    "tags" if !reset => step["tags"] = json!(x.value.split(',').map(str::trim).collect::<Vec<_>>()),
                    "targets" if !reset => {
                        if let FK::Checks(o) = &x.kind {
                            step["targets"] = json!(o.iter().zip(&x.picked).filter(|(_, p)| **p).map(|(o, _)| o.0.clone()).collect::<Vec<_>>());
                        }
                    }
                    "args" => {
                        if let Ok(v) = serde_json::from_str::<Value>(x.value.trim()) {
                            if v.as_object().is_some_and(|o| !o.is_empty()) {
                                step["arguments"] = v;
                            }
                        }
                    }
                    "image" => step["image"] = json!(x.value.trim()),
                    _ => {}
                }
            }
        }
    }
    stages
}

fn clean(stages: &mut [Value]) {
    for st in stages.iter_mut() {
        if let Some(steps) = st["steps"].as_array_mut() {
            for step in steps {
                if let Some(o) = step.as_object_mut() {
                    o.remove("_reset");
                }
            }
        }
    }
}

/// Puts the stages back in the form, between the description and the
/// webhook box.
fn put_stages(f: &mut Form, mut stages: Vec<Value>) {
    clean(&mut stages);
    let at = f.fields.iter().position(|x| !x.group.is_empty()).unwrap_or(3);
    let end = f.fields.iter().rposition(|x| !x.group.is_empty()).map_or(at, |e| e + 1);
    f.fields.splice(at..end, stage_fields(&stages));
}

/// Which stage, and which step in it, a row belongs to.
fn place(f: &Form, i: usize) -> (usize, usize) {
    let (mut st, mut step) = (0usize, 0usize);
    let mut seen_stage = false;
    for x in &f.fields[..=i] {
        match x.group {
            "stage" => {
                if seen_stage {
                    st += 1;
                }
                seen_stage = true;
                step = 0;
            }
            "action" => step += 1,
            _ => {}
        }
    }
    (st, step.saturating_sub(1))
}

/// Create Procedure, or Edit Procedure for `p`.
pub fn procedure_form(p: Option<&Value>, x: &Value) -> Form {
    TARGETS.with(|t| *t.borrow_mut() = arr(&x["targets"]));
    let blank = json!({});
    let p = p.unwrap_or(&blank);
    let editing = !s(p, "id").is_empty();
    let mut notice = F::new("", "", FK::Note).hint("Stages run in order. Actions inside a stage share the worker pool and may run in parallel. A failed or cancelled action prevents later stages from starting.");
    notice.item = 15;
    let mut webhook = F::new("webhook", "Enable signed webhook runs", FK::Check);
    webhook.on = p["webhook"].as_bool() == Some(true);
    let mut after =
        F::new("", "", FK::Note).hint("Save first, then generate a webhook secret. Builds, backups, scripts and Schedules require their own modules.");
    after.item = 6;
    let stages = if arr(&p["stages"]).is_empty() { vec![new_stage(0)] } else { arr(&p["stages"]) };
    let mut fields = vec![
        F::text("name", "Procedure name").required().half().value(&s(p, "name")).valid(|v| v.chars().count() <= 80, "Up to 80 characters."),
        F::text("description", "Description").half().value(&s(p, "description")).valid(|v| v.chars().count() <= 1000, "Up to 1000 characters."),
        notice,
    ];
    fields.extend(stage_fields(&stages));
    fields.extend([webhook, after]);
    let (method, path) =
        if editing { ("PUT", format!("/api/procedures/{}", crate::search::encode(&s(p, "id")))) } else { ("POST", "/api/procedures".to_string()) };
    let mut f = Form::new("pr-form", if editing { "Edit Procedure" } else { "Create Procedure" }, method, path, fields);
    f.wide = true;
    f.submit = "Save Procedure".into();
    f.done = "Procedure saved.".into();
    let ws = s(x, "workspace").into_owned();
    f.base = json!({"version": p["version"].as_i64().unwrap_or(0), "workspaceId": if ws.is_empty() { Value::Null } else { json!(ws) }});
    f.adjust = |f| {
        // A changed action or target selection redraws that action.
        let changed = f.fields.iter().any(|x| matches!(x.group, "action" | "mode") && x.choice() != x.about);
        if changed {
            let stages = stages_of(f);
            put_stages(f, stages);
        }
    };
    f.press = |f, i, b| {
        let mut stages = stages_of(f);
        let (st, step) = place(f, i);
        match (f.fields[i].group, b) {
            ("stage", 0) if st > 0 => stages.swap(st, st - 1),
            ("stage", 1) if st + 1 < stages.len() => stages.swap(st, st + 1),
            ("stage", 2) if stages.len() > 1 => {
                stages.remove(st);
            }
            ("rm-action", _) => {
                if let Some(a) = stages.get_mut(st).and_then(|x| x["steps"].as_array_mut()) {
                    if a.len() > 1 {
                        a.remove(step);
                    }
                }
            }
            ("add-action", _) => {
                if let Some(a) = stages.get_mut(st).and_then(|x| x["steps"].as_array_mut()) {
                    a.push(new_step());
                }
            }
            ("add-stage", _) => {
                let n = stages.len();
                stages.push(new_stage(n));
            }
            _ => return,
        }
        put_stages(f, stages);
    };
    f.shape = |f, b| {
        let mut stages = stages_of(f);
        clean(&mut stages);
        b["stages"] = json!(stages);
    };
    f.saved = Some(again);
    f
}

// ---- Confirmations ------------------------------------------------------------------

/// Run, Delete or the webhook secret, asked once more as the web's.
fn confirm_form(kind: &str, p: &Value) -> Form {
    ASKED.with(|a| *a.borrow_mut() = p.clone());
    let (title, words) = match kind {
        "run" => (
            "Run This Procedure?",
            "This runs every configured stage against the selected resources. Deployments may replace services or remove orphans; stop and down actions interrupt workloads. Tag filters are resolved now. Applied changes are not rolled back.",
        ),
        "delete" => (
            "Delete This Procedure?",
            "It moves to its workspace's trash, where an administrator can restore it. Queued runs will fail; runs already started keep their accepted snapshot. Execution history is retained.",
        ),
        _ => (
            "Generate a Webhook Secret?",
            "The secret is shown once. Rotating it immediately invalidates the previous secret. Anyone with this secret can trigger this workflow while its webhook is enabled.",
        ),
    };
    let mut name = F::new("", &s(p, "name"), FK::Note);
    name.item = 2;
    let mut text = F::new("", "", FK::Note).hint(words);
    text.item = 13;
    let mut f = Form::new("pr-confirm", title, "POST", String::new(), vec![name, text]);
    // Named after the action, as the web's confirm dialog; Delete in red.
    f.submit = match kind {
        "run" => "Run Procedure",
        "delete" => "Delete Procedure",
        _ => "Generate Secret",
    }
    .into();
    f.danger = kind == "delete";
    f.base = json!({ "_kind": kind });
    f.local = Some(|app, body| {
        let p = ASKED.with(|a| a.borrow().clone());
        let id = crate::search::encode(&s(&p, "id"));
        let version = json!({"version": p["version"].as_i64().unwrap_or(0)});
        app.close_form();
        match s(&body, "_kind").as_ref() {
            "run" => super::vulnerabilities::job(app, format!("/api/procedures/{id}/run"), version),
            "delete" => super::vulnerabilities::call(app, "DELETE", format!("/api/procedures/{id}"), Some(version), |app, _| {
                app.summary("Procedure moved to the trash.");
                again(app);
            }),
            _ => super::vulnerabilities::call(app, "POST", format!("/api/procedures/{id}/webhook-secret"), None, |app, v| {
                let url = format!("{}{}", app.client().map(|c| c.base_url().trim_end_matches('/').to_string()).unwrap_or_default(), s(v, "path"));
                let note = format!(
                    "Webhook URL: {url}\n\nCopy the secret now. It cannot be retrieved later. Send a POST with X-WMI-Timestamp (Unix seconds), X-WMI-Delivery (a unique UUID), and X-WMI-Signature. Sign timestamp.delivery.body with HMAC-SHA256 and prefix the hex digest with sha256=. Timestamps expire after five minutes; retry with the same delivery ID and body."
                );
                app.reveal_secret("Webhook Setup", &note, s(v, "secret").into_owned());
                again(app);
            }),
        }
    });
    f
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "pr-new" {
        return false;
    }
    if let Some((_, x)) = page_data(app) {
        app.open_form(procedure_form(None, &x));
    }
    true
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, _row: i32, _item: i32) {
    let Some((all, x)) = page_data(app) else { return };
    let Some(p) = sid.strip_prefix("pr-card-").and_then(|i| i.parse::<usize>().ok()).and_then(|i| all.get(i)) else { return };
    match id {
        "pr-run" => app.open_form(confirm_form("run", p)),
        "pr-edit" => app.open_form(procedure_form(Some(p), &x)),
        "pr-secret" => app.open_form(confirm_form("secret", p)),
        "pr-delete" => app.open_form(confirm_form("delete", p)),
        "cell-button" => {
            let mut f = crate::stacks::dialogs::resource_details_form("procedure", p, details(&x, &s(p, "id")));
            f.saved = Some(again);
            app.open_form(f);
        }
        _ => {}
    }
}

/// The demo's dialogs: new, edit, run, delete and details.
pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    let all = demo_data()["/procedures"].clone();
    let first = &all[0];
    match id {
        "new" => Some(procedure_form(None, &x)),
        "edit" => Some(procedure_form(Some(first), &x)),
        "run" => Some(confirm_form("run", first)),
        "delete" => Some(confirm_form("delete", first)),
        "details" => Some(crate::stacks::dialogs::resource_details_form("procedure", first, details(&x, "pr1"))),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static PROCEDURES: Spec = Spec {
    slug: "procedures",
    crumb: "Automation › Procedures",
    title: "Procedures",
    description: "Turn repeatable operations into an ordered workflow across your fleet.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/procedures",
        query: &[("workspace", "{workspace}")],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Procedure", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No procedures in this workspace.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/procedures"]]),
    }],
    web: "/#Procedures",
    live: "api:/procedures",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    fn form() -> Form {
        let x = json!({"targets": [{"id": "g1", "name": "repo", "kind": "git", "tags": []}, {"id": "s1", "name": "web", "kind": "stack", "tags": []}]});
        let p = json!({"id": "p1", "name": "P", "version": 3, "stages": [
            {"name": "One", "steps": [{"action": "git.sync", "targets": ["g1"], "tags": []}]},
            {"name": "Two", "steps": [{"action": "compose.deploy", "targets": [], "tags": ["media"]}]}
        ]});
        procedure_form(Some(&p), &x)
    }

    #[test]
    fn the_editor_sends_the_stages_back_as_they_were() {
        let f = form();
        let b = f.body();
        assert_eq!(b["version"], 3);
        assert_eq!(b["stages"][0]["name"], "One");
        assert_eq!(b["stages"][0]["steps"][0]["targets"], json!(["g1"]));
        assert_eq!(b["stages"][1]["steps"][0]["tags"], json!(["media"]));
    }

    #[test]
    fn stages_move_and_actions_add() {
        let mut f = form();
        let i = f.fields.iter().position(|x| x.group == "stage").unwrap();
        (f.press)(&mut f, i, 1);
        assert_eq!(f.body()["stages"][0]["name"], "Two");
        let add = f.fields.iter().position(|x| x.group == "add-action").unwrap();
        (f.press)(&mut f, add, 0);
        assert_eq!(f.body()["stages"][0]["steps"].as_array().unwrap().len(), 2);
        let next = f.fields.iter().position(|x| x.group == "add-stage").unwrap();
        (f.press)(&mut f, next, 0);
        assert_eq!(f.body()["stages"][2]["name"], "Stage 3");
    }

    #[test]
    fn a_new_action_starts_with_no_targets() {
        let mut f = form();
        let a = f.fields.iter().position(|x| x.group == "action").unwrap();
        f.fields[a].choose("compose.validate");
        (f.adjust)(&mut f);
        assert_eq!(f.body()["stages"][0]["steps"][0]["targets"], json!([]));
        assert_eq!(f.body()["stages"][0]["steps"][0]["action"], "compose.validate");
    }
}
