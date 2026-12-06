//! Acting on several saved Stacks at once, as the web's BulkStacks: which
//! of the ticked Stacks an action applies to and why the others are
//! skipped, one confirmation for the batch (with the impact check and
//! change windows), then each Stack's outcome. Every Stack's action is its
//! own execution through the endpoint the single action uses, at most
//! three at a time, so each shows in Executions and the audit trail as
//! before. Failed Stacks stay ticked for a retry.

use std::sync::atomic::{AtomicU64, Ordering};

use futures_util::StreamExt;
use serde_json::{json, Value};

use super::{env_name, set_choice, stack, view, View};
use crate::forms::{Field, Form, Kind};
use crate::App;

#[cfg(test)]
pub const ACTIONS: [&str; 6] = ["update", "deploy", "pull", "start", "stop", "restart"];

/// How many executions run at once.
pub const LIMIT: usize = 3;

pub fn label(action: &str) -> &'static str {
    match action {
        "update" => "Update",
        "deploy" => "Deploy",
        "pull" => "Pull Images",
        "start" => "Start",
        "stop" => "Stop",
        "restart" => "Restart",
        _ => "",
    }
}

fn s(v: &Value, k: &str) -> String {
    v[k].as_str().unwrap_or_default().to_string()
}

fn plural(n: usize) -> String {
    format!("{n} Stack{}", if n == 1 { "" } else { "s" })
}

/// Why an action does not apply to a Stack (its status from
/// /api/stacks/status), or "".
pub fn skip_reason(action: &str, status: Option<&Value>) -> &'static str {
    let Some(st) = status else { return "" };
    let none = st["containers"].as_i64() == Some(0);
    let state = st["state"].as_str().unwrap_or_default();
    match action {
        "start" if none => "No containers yet; deploy it first",
        "start" if state == "running" => "Already running",
        "stop" if none || state == "stopped" => "Not running",
        "restart" if none => "No containers yet; deploy it first",
        _ => "",
    }
}

/// The ticked Stacks the action runs on, and those it skips with the reason.
pub fn plan(action: &str, v: &View, ids: &[String]) -> (Vec<Value>, Vec<(Value, String)>) {
    let mut run = vec![];
    let mut skipped = vec![];
    for x in v.stacks.iter().filter(|x| ids.iter().any(|i| x["id"] == i.as_str())) {
        let reason = skip_reason(action, super::status(v, &s(x, "id")));
        if reason.is_empty() {
            run.push(x.clone());
        } else {
            skipped.push((x.clone(), reason.to_string()));
        }
    }
    (run, skipped)
}

/// The executions an action runs for one Stack, in order: Update pulls
/// every image again and deploys; Restart stops, then starts once the stop
/// has finished.
pub fn steps(action: &str, version: &Value) -> Vec<(&'static str, Value)> {
    let body = json!({"version": version, "services": []});
    match action {
        "update" => {
            let mut b = body;
            b["pull"] = json!(true);
            vec![("deploy", b)]
        }
        "restart" => vec![("stop", body.clone()), ("start", body)],
        "deploy" => vec![("deploy", body)],
        "pull" => vec![("pull", body)],
        "start" => vec![("start", body)],
        "stop" => vec![("stop", body)],
        _ => vec![],
    }
}

/// The Compose operations an action runs, for change windows.
pub fn gate_kinds(action: &str) -> Vec<String> {
    let mut out: Vec<String> = vec![];
    for (step, _) in steps(action, &Value::Null) {
        let k = format!("compose.{step}");
        if !out.contains(&k) {
            out.push(k);
        }
    }
    out
}

/// The impact operation of an action (the inventory's registry).
pub fn impact_operation(action: &str) -> &'static str {
    match action {
        "stop" => "stop",
        "restart" => "restart",
        "start" => "",
        _ => "upgrade",
    }
}

/// What each action does, in the line the confirmation always shows.
pub fn consequence(action: &str) -> &'static str {
    match action {
        "update" => "Pulls every image again, then deploys. Services whose image changed are recreated.",
        "deploy" => "Applies each saved definition. Services may be recreated and orphan containers removed.",
        "pull" => "Pulls every image again on each Server. Nothing is recreated until the next deploy.",
        "start" => "Starts the existing services of each Stack.",
        "stop" => "Services in these Stacks go down until they are started again.",
        "restart" => "Services in these Stacks go down, then start again once each has stopped.",
        _ => "",
    }
}

/// Whether an error refuses the Stack rather than failing it: no
/// permission, or a lock another owner holds.
pub fn refused(status: Option<u16>) -> bool {
    matches!(status, Some(403 | 409 | 423))
}

/// The last non-empty line of an execution's output: the error a failed
/// execution ended with.
pub fn last_line(output: &str) -> String {
    output.lines().map(str::trim).filter(|l| !l.is_empty()).last().unwrap_or_default().to_string()
}

/// The shown Stacks with image updates.
pub fn with_updates(v: &View, ids: &[String]) -> Vec<String> {
    ids.iter().filter(|i| super::has_update(v, i)).cloned().collect()
}

/// The shown Stacks drifted from Git.
pub fn drifted(v: &View, ids: &[String]) -> Vec<String> {
    ids.iter().filter(|i| super::drift_count(v, i) > 0).cloned().collect()
}

/// The action the bar leads with: Update when a ticked Stack has image
/// updates, otherwise Deploy.
pub fn suggested(v: &View, ids: &[String]) -> &'static str {
    if ids.iter().any(|i| super::has_update(v, i)) {
        "update"
    } else {
        "deploy"
    }
}

fn outcome_label(state: &str) -> &'static str {
    match state {
        "waiting" => "Waiting",
        "running" => "Running",
        "done" => "Done",
        "failed" => "Failed",
        _ => "Skipped",
    }
}

fn outcome_tone(state: &str) -> i32 {
    match state {
        "done" => 1,
        "running" | "waiting" => 2,
        "failed" => 3,
        _ => 0,
    }
}

fn note(key: &'static str, label: &str, hint: &str) -> Field {
    let mut f = Field::new(key, label, Kind::Note);
    f.hint = hint.into();
    f
}

/// {Label} {n} Stacks?: what the action does, the Stacks it runs on, the
/// skipped ones with the reason, and the impact.
pub fn confirm_form(action: &str, v: &View, run: &[Value], skipped: &[(Value, String)]) -> Form {
    let lbl = label(action);
    let mut warn = note("", "", consequence(action));
    if matches!(action, "stop" | "restart") {
        warn.item = 15;
    }
    let mut fields = vec![warn];
    if !run.is_empty() {
        let mut t = note("_bulk_run", "", "");
        t.table_head = vec!["Stack".into(), "Server".into()];
        t.table = run.iter().map(|x| vec![s(x, "name"), env_name(v, &s(x, "environmentId"))]).collect();
        fields.push(t);
    }
    if !skipped.is_empty() {
        let mut t = note("_bulk_skip", &format!("Skipped ({})", skipped.len()), "");
        t.table_head = vec!["Stack".into(), "Reason".into()];
        t.table = skipped.iter().map(|(x, why)| vec![s(x, "name"), why.clone()]).collect();
        fields.push(t);
    }
    if !impact_operation(action).is_empty() && !run.is_empty() {
        fields.extend(crate::impact::fields());
    }
    let mut f = Form::new("stk-bulk", &format!("{lbl} {}?", plural(run.len())), "POST", "", fields);
    f.medium = true;
    f.submit = format!("{lbl} {}", plural(run.len()));
    f.danger = matches!(action, "stop" | "restart");
    f.data = json!({
        "action": action,
        "run": run.iter().map(|x| json!({"id": x["id"], "name": x["name"], "version": x["version"]})).collect::<Vec<_>>(),
        "skipped": skipped.iter().map(|(x, why)| json!({"id": x["id"], "name": x["name"], "reason": why})).collect::<Vec<_>>(),
    });
    f.ready = |f| f.data["run"].as_array().is_some_and(|a| !a.is_empty()) && crate::impact::ready(f);
    f.local = Some(|app, _| app.stk_bulk_start());
    f.act = Some(|app, i, j| app.stk_bulk_press(i, j));
    f
}

/// The outcomes as the dialog shows them once the batch runs.
pub fn results(f: &mut Form, busy: bool) {
    let list = f.data["outcomes"].as_array().cloned().unwrap_or_default();
    let n = f.data["run"].as_array().map_or(0, Vec::len);
    let status = if busy {
        format!("Working on {}…", plural(n))
    } else {
        ["done", "failed", "skipped"]
            .iter()
            .map(|st| (st, list.iter().filter(|o| o["state"] == **st).count()))
            .filter(|(_, c)| *c > 0)
            .map(|(st, c)| format!("{c} {}", outcome_label(st).to_lowercase()))
            .collect::<Vec<_>>()
            .join(", ")
    };
    let mut t = note("_bulk_out", "", "");
    t.table_head = vec!["Stack".into(), "Outcome".into(), "".into(), "".into()];
    t.table = list.iter().map(|o| vec![s(o, "name"), outcome_label(&s(o, "state")).to_string(), s(o, "message"), String::new()]).collect();
    t.table_tones = list.iter().map(|o| outcome_tone(&s(o, "state"))).collect();
    t.badge_col = 1;
    t.table_button = "Execution".into();
    t.table_marks = list.iter().map(|o| if s(o, "job").is_empty() { 2 } else { 0 }).collect();
    f.fields = vec![note("_bulk_status", "", &status), t];
    let lbl = label(&s(&f.data, "action"));
    f.title = format!("{lbl}: {}", plural(n));
    f.submit.clear();
    f.danger = false;
    f.cancel = "Close".into();
    f.buttons = if busy { vec![("stk-bulk-stop", "Stop Queueing".into())] } else { vec![] };
    f.buttons_right = true;
    f.ready = |_| true;
}

/// The run whose dialog is open, and the run told to stop queueing.
static RUN: AtomicU64 = AtomicU64::new(0);
static STOP: AtomicU64 = AtomicU64::new(0);

fn active(job: &Value) -> bool {
    matches!(job["state"].as_str(), Some("pending" | "running"))
}

impl App {
    /// Opens the confirmation for the ticked Stacks.
    pub(crate) fn stk_bulk_open(&self, action: &str) {
        let v = view();
        let ids = super::choice().picked;
        let (run, skipped) = plan(action, &v, &ids);
        let f = confirm_form(action, &v, &run, &skipped);
        let title = f.title.clone();
        self.open_form(f);
        let op = impact_operation(action);
        if !op.is_empty() && !run.is_empty() {
            let ids: Vec<String> = run.iter().map(|x| s(x, "id")).collect();
            let body = json!({"targets": ids.iter().map(|i| format!("stack:{i}")).collect::<Vec<_>>(), "operation": op});
            self.impact_read(title, body, run.len().to_string(), gate_kinds(action), ids);
        }
    }

    /// Runs the batch: three executions at a time, each Stack's outcome in
    /// the dialog as it ends.
    fn stk_bulk_start(&self) {
        let token = RUN.fetch_add(1, Ordering::SeqCst) + 1;
        let (action, run) = {
            let mut slot = self.form.borrow_mut();
            let Some(f) = slot.as_mut() else { return };
            let action = s(&f.data, "action");
            let run = f.data["run"].as_array().cloned().unwrap_or_default();
            let mut outcomes: Vec<Value> = run.iter().map(|x| json!({"id": x["id"], "name": x["name"], "state": "waiting", "message": ""})).collect();
            for x in f.data["skipped"].as_array().into_iter().flatten() {
                outcomes.push(json!({"id": x["id"], "name": x["name"], "state": "skipped", "message": x["reason"]}));
            }
            f.data["outcomes"] = json!(outcomes);
            f.data["token"] = json!(token);
            results(f, true);
            (action, run)
        };
        self.form_paint(true);
        let Some(client) = self.client() else {
            self.stk_bulk_finish(token, run.iter().map(|x| s(x, "id")).collect());
            return;
        };
        self.rt.spawn(async move {
            let started = std::sync::Arc::new(std::sync::Mutex::new(Vec::<String>::new()));
            let seen = started.clone();
            futures_util::stream::iter(run.clone())
                .for_each_concurrent(LIMIT, |x| {
                    let client = client.clone();
                    let action = action.clone();
                    let started = started.clone();
                    async move {
                        if STOP.load(Ordering::SeqCst) == token {
                            return;
                        }
                        let id = s(&x, "id");
                        if let Ok(mut st) = started.lock() {
                            st.push(id.clone());
                        }
                        mark(token, &id, "running", String::new(), None);
                        for (step, body) in steps(&action, &x["version"]) {
                            let p = format!("/api/stacks/{}/{step}", crate::search::encode(&id));
                            let job = match client.call("POST", &p, &[], Some(body)).await {
                                Ok(j) => s(&j, "id"),
                                Err(e) => {
                                    let state = if refused(e.status()) { "skipped" } else { "failed" };
                                    let id = id.clone();
                                    crate::on_ui(move |app, _| app.stk_bulk_mark(token, &id, state, crate::pages::explain(&e), None));
                                    return;
                                }
                            };
                            mark(token, &id, "running", String::new(), Some(job.clone()));
                            let done = loop {
                                match client.call("GET", &format!("/api/jobs/{}", crate::search::encode(&job)), &[], None).await {
                                    Ok(j) if !active(&j) => break j,
                                    _ => tokio::time::sleep(std::time::Duration::from_secs(2)).await,
                                }
                            };
                            if done["state"] != "succeeded" {
                                let why = last_line(done["output"].as_str().unwrap_or_default());
                                let why = if !why.is_empty() {
                                    why
                                } else if done["state"] == "cancelled" {
                                    "Cancelled".into()
                                } else {
                                    "Failed".into()
                                };
                                mark(token, &id, "failed", why, None);
                                return;
                            }
                        }
                        mark(token, &id, "done", String::new(), None);
                    }
                })
                .await;
            let started = seen.lock().map(|x| x.clone()).unwrap_or_default();
            crate::on_ui(move |app, _| {
                let unstarted: Vec<String> = run.iter().map(|x| s(x, "id")).filter(|i| !started.contains(i)).collect();
                app.stk_bulk_finish(token, unstarted);
            });
        });
    }

    /// One Stack's outcome changed.
    fn stk_bulk_mark(&self, token: u64, id: &str, state: &str, message: String, job: Option<String>) {
        let mut done = false;
        if let Some(f) = self.form.borrow_mut().as_mut().filter(|f| f.data["token"] == json!(token)) {
            if let Some(o) = f.data["outcomes"].as_array_mut().and_then(|a| a.iter_mut().find(|o| o["id"] == id)) {
                o["state"] = json!(state);
                o["message"] = json!(message);
                if let Some(j) = job {
                    o["job"] = json!(j);
                }
            }
            results(f, true);
            done = true;
        }
        if done {
            self.form_paint(true);
        }
    }

    /// The batch ended: the failed and never-started Stacks stay ticked.
    fn stk_bulk_finish(&self, token: u64, unstarted: Vec<String>) {
        let mut failed: Vec<String> = vec![];
        let mut open = false;
        if let Some(f) = self.form.borrow_mut().as_mut().filter(|f| f.data["token"] == json!(token)) {
            for o in f.data["outcomes"].as_array_mut().into_iter().flatten() {
                if unstarted.iter().any(|i| o["id"] == i.as_str()) {
                    o["state"] = json!("skipped");
                    o["message"] = json!("Not started");
                }
                if o["state"] == "failed" {
                    failed.push(s(o, "id"));
                }
            }
            results(f, false);
            open = true;
        }
        failed.extend(unstarted);
        set_choice(|c| c.picked = failed);
        if open {
            self.form_paint(true);
        }
        self.load();
    }

    /// Execution in a row opens that execution.
    fn stk_bulk_press(&self, _field: usize, j: usize) {
        if j < 100 {
            return;
        }
        let job = self.form.borrow().as_ref().map(|f| s(&f.data["outcomes"][j - 100], "job")).unwrap_or_default();
        if !job.is_empty() {
            self.show_job_id(job);
        }
    }

    /// Stop Queueing: running executions finish; no more start.
    pub(crate) fn stk_bulk_stop(&self) {
        let token = self.form.borrow().as_ref().and_then(|f| f.data["token"].as_u64()).unwrap_or(0);
        STOP.store(token, Ordering::SeqCst);
        if let Some(f) = self.form.borrow_mut().as_mut() {
            f.buttons.clear();
        }
        self.form_paint(true);
    }
}

/// Tells the dialog from the runtime.
fn mark(token: u64, id: &str, state: &'static str, message: String, job: Option<String>) {
    let id = id.to_string();
    crate::on_ui(move |app, _| app.stk_bulk_mark(token, &id, state, message, job));
}

/// The ticked Stacks that deploy from Git (Change Repository moves them).
pub fn git_ids(v: &View, ids: &[String]) -> Vec<String> {
    ids.iter().filter(|i| stack(v, i).is_some_and(|x| super::source(x) == "git")).cloned().collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn plans_and_steps_as_the_web() {
        let v = super::super::demo(crate::operations::now());
        let all: Vec<String> = vec!["s1".into(), "s2".into(), "s3".into()];
        // s1 partly running, s2 stopped, s3 running.
        let (run, skipped) = plan("start", &v, &all);
        assert_eq!(run.iter().map(|x| s(x, "name")).collect::<Vec<_>>(), vec!["media", "downloads"]);
        assert_eq!(skipped[0].1, "Already running");
        let (run, skipped) = plan("stop", &v, &all);
        assert_eq!(run.len(), 2);
        assert_eq!((s(&skipped[0].0, "name"), skipped[0].1.as_str()), ("downloads".into(), "Not running"));
        assert_eq!(plan("deploy", &v, &all).0.len(), 3);
        let st = steps("restart", &json!(4));
        assert_eq!(st.iter().map(|x| x.0).collect::<Vec<_>>(), vec!["stop", "start"]);
        assert_eq!(steps("update", &json!(4))[0].1, json!({"version": 4, "services": [], "pull": true}));
        assert_eq!(gate_kinds("restart"), vec!["compose.stop", "compose.start"]);
        assert_eq!(impact_operation("start"), "");
        assert_eq!(suggested(&v, &all), "update");
        assert_eq!(suggested(&v, &["s1".into()]), "deploy");
        assert_eq!(with_updates(&v, &all), vec!["s3"]);
        assert_eq!(drifted(&v, &all), vec!["s1"]);
        assert_eq!(git_ids(&v, &all), vec!["s1"]);
        assert!(ACTIONS.iter().all(|a| !label(a).is_empty() && !consequence(a).is_empty() && !steps(a, &json!(1)).is_empty()));
        assert!(refused(Some(423)) && !refused(Some(500)) && !refused(None));
        assert_eq!(last_line("pulling\nerror: no space left\n\n"), "error: no space left");
    }

    #[test]
    fn shows_each_outcome() {
        let v = super::super::demo(crate::operations::now());
        let (run, skipped) = plan("stop", &v, &["s1".into(), "s2".into()]);
        let mut f = confirm_form("stop", &v, &run, &skipped);
        assert_eq!(f.title, "Stop 1 Stack?");
        assert!(f.danger);
        assert_eq!(f.fields[0].item, 15, "the consequence of stopping is a warning");
        f.data["outcomes"] = json!([
            {"id": "s1", "name": "media", "state": "failed", "message": "boom", "job": "j1"},
            {"id": "s2", "name": "downloads", "state": "skipped", "message": "Not running"}
        ]);
        results(&mut f, false);
        assert_eq!(f.title, "Stop: 1 Stack");
        assert_eq!(f.fields[0].hint, "1 failed, 1 skipped");
        assert_eq!(f.fields[1].table[0], vec!["media", "Failed", "boom", ""]);
        assert_eq!(f.fields[1].table_marks, vec![0, 2]);
    }
}
