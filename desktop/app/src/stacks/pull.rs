//! Pull Images, after the pull is queued: the dialog follows the
//! execution, shows each service's image arriving, then what changed (the
//! image the reference named before and after, and the services still
//! running an older one, which Recreate moves to what was pulled), as the
//! web's PullImages.

use serde_json::{json, Value};

use super::{set_choice, view};
use crate::forms::{Field, Form, Kind};
use crate::App;

/// Lucide download, upload and refresh-cw.
pub const DOWNLOAD: &str = "M12 15V3 M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4 M7 10l5 5 5-5";
pub const UPLOAD: &str = "M12 3v12 M17 8l-5-5-5 5 M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4";
const REFRESH: &str = "M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8 M21 3v5h-5 M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16 M8 16H3v5";

fn s(v: &Value, k: &str) -> String {
    v[k].as_str().unwrap_or_default().to_string()
}

fn note(key: &'static str, hint: &str) -> Field {
    let mut f = Field::new(key, "", Kind::Note);
    f.hint = hint.into();
    f
}

fn live_label(state: &str) -> &str {
    match state {
        "waiting" => "Waiting",
        "pulling" => "Pulling",
        "pulled" => "Pulled",
        "skipped" => "Skipped",
        "failed" => "Failed",
        "updated" => "Newer image",
        "current" => "Already latest",
        x => x,
    }
}

fn result_label(state: &str) -> &str {
    match state {
        "updated" => "Newer image pulled",
        "current" => "Already latest",
        "built" => "Built on the Server",
        "pinned" => "Pinned by digest",
        "missing" => "Not on the Server",
        "skipped" => "Skipped by Compose",
        _ => "Image unknown",
    }
}

/// The web's tone: 0 neutral, 1 good, 2 warn, 3 bad.
fn tone(state: &str) -> i32 {
    match state {
        "failed" | "missing" => 3,
        "updated" | "pulled" => 1,
        "pulling" | "waiting" => 2,
        _ => 0,
    }
}

/// A digest, or an image ID without one, by its first 12 characters.
fn short(v: &Value) -> String {
    let d = v["digest"].as_str().filter(|x| !x.is_empty()).or(v["id"].as_str()).unwrap_or_default();
    let d = d.trim_start_matches("sha256:");
    if d.is_empty() {
        "—".into()
    } else {
        d.chars().take(12).collect()
    }
}

/// The services whose containers run an older image than the one their
/// reference now names.
pub fn recreatable(r: &Value) -> Vec<String> {
    r["services"].as_array().into_iter().flatten().filter(|x| x["recreate"] == true).map(|x| s(x, "service")).collect()
}

/// What a pull found, in a sentence.
pub fn summary(r: &Value) -> String {
    let list = r["services"].as_array().cloned().unwrap_or_default();
    let updated = list.iter().filter(|x| x["state"] == "updated").count();
    let recreate = recreatable(r).len();
    let skipped = list.iter().filter(|x| x["state"] == "skipped").count();
    if r["failed"].as_str().is_some_and(|f| !f.is_empty()) && updated == 0 {
        return "The pull failed before any newer image arrived.".into();
    }
    if updated == 0 && recreate == 0 {
        return if skipped > 0 {
            format!(
                "Compose skipped {}, so {} not checked for a newer one.",
                if skipped == 1 { "1 image".to_string() } else { format!("{skipped} images") },
                if skipped == 1 { "it was" } else { "they were" }
            )
        } else {
            "Every image is already the latest.".into()
        };
    }
    let pulled = if updated == 1 { "1 newer image was pulled".to_string() } else { format!("{updated} newer images were pulled") };
    if recreate == 0 {
        return format!("{pulled}. Every service already runs it.");
    }
    format!("{pulled}. {} an older image until recreated.", if recreate == 1 { "1 service runs".to_string() } else { format!("{recreate} services run") })
}

fn active(job: &Value) -> bool {
    matches!(job["state"].as_str(), Some("pending" | "running"))
}

/// The output without its progress lines.
fn output(job: &Value) -> String {
    job["output"].as_str().unwrap_or_default().lines().filter(|l| !l.starts_with("WMI_PROGRESS ")).collect::<Vec<_>>().join("\n")
}

/// The Compose Output: a button that shows or hides it.
fn output_fields(job: &Value, shown: bool, running: bool) -> Vec<Field> {
    // The web's disclosure.
    let mut b = Field::line("_pull_toggle", &[("Compose Output", if shown { 25 } else { 24 })]);
    b.button = "Compose Output".into();
    let text = output(job);
    let mut o = Field::new("", "", Kind::Multi);
    o.mono = true;
    o.rows = 10;
    o.disabled = true;
    o.hidden = !shown;
    o.value = if text.is_empty() { if running { "No output yet." } else { "" }.into() } else { text };
    vec![b, o]
}

/// The dialog while the pull runs.
pub fn running(f: &mut Form, job: &Value) {
    let shown = f.data["outputShown"] == true;
    let status = match job["state"].as_str() {
        Some("pending") => "Waiting for the pull to start.".to_string(),
        Some("running") => job["progress"]["message"].as_str().unwrap_or("Pulling images.").to_string(),
        Some("failed") => "The pull failed; reading what reached the Server.".into(),
        _ => "Reading the result.".into(),
    };
    let mut fields = vec![note("_pull", &status)];
    let images: Vec<Value> = job["progress"]["data"]["images"].as_array().cloned().unwrap_or_default();
    let images: Vec<&Value> = images.iter().filter(|i| i["service"].is_string()).collect();
    if !images.is_empty() {
        let mut t = Field::new("_pull", "", Kind::Note);
        t.table = images
            .iter()
            .map(|i| vec![s(i, "service"), if s(i, "image").is_empty() { "built image".into() } else { s(i, "image") }, live_label(&s(i, "state")).to_string()])
            .collect();
        t.table_tones = images.iter().map(|i| tone(&s(i, "state"))).collect();
        // The image in mono.
        t.rows = 0b10;
        fields.push(t);
    }
    fields.extend(output_fields(job, shown, true));
    f.fields = fields;
    f.intro.clear();
    f.submit.clear();
    f.cancel = "Close".into();
    f.buttons.clear();
    f.button_leads.clear();
    f.ready = |_| true;
}

/// The dialog once the pull is done: what it found.
pub fn done(f: &mut Form, r: &Value, job: &Value) {
    let shown = f.data["outputShown"] == true;
    let list = r["services"].as_array().cloned().unwrap_or_default();
    let mut t = Field::new("_pull", "", Kind::Note);
    t.table_head = ["Service", "Image", "Running", "Before → After", "Status"].map(String::from).to_vec();
    t.table = list
        .iter()
        .map(|x| {
            let running = short(&x["running"]);
            vec![
                s(x, "service"),
                if s(x, "image").is_empty() { "—".into() } else { s(x, "image") },
                running,
                format!("{} → {}", short(&x["before"]), short(&x["after"])),
                result_label(&s(x, "state")).to_string(),
            ]
        })
        .collect();
    t.table_tones = list.iter().map(|x| tone(&s(x, "state"))).collect();
    t.table_notes = list.iter().map(|x| if x["recreate"] == true { "Runs an older image".into() } else { String::new() }).collect();
    // Image, running and before → after in mono.
    t.rows = 0b1110;
    let mut fields = vec![note("_pull", &summary(r)), t];
    fields.extend(output_fields(job, shown, false));
    f.fields = fields;
    f.error = s(r, "failed");
    f.intro.clear();
    f.wide = true;
    f.cancel = "Close".into();
    f.buttons = vec![("stk-pull-again", "Pull Again".into())];
    f.button_leads = vec![REFRESH];
    f.buttons_right = true;
    let recreate = recreatable(r);
    f.submit = match recreate.len() {
        0 => String::new(),
        1 => format!("Recreate {}", recreate[0]),
        n => format!("Recreate {n} Services"),
    };
    f.lead = "";
    f.data["recreate"] = json!(recreate);
}

/// Show or Hide on the Compose Output.
pub fn toggle(f: &mut Form, i: usize, _: usize) {
    if f.fields.get(i).is_some_and(|x| x.key == "_pull_toggle") {
        let shown = f.data["outputShown"] != true;
        f.data["outputShown"] = json!(shown);
        f.fields[i].table_tones = vec![if shown { 25 } else { 24 }];
        if let Some(o) = f.fields.get_mut(i + 1) {
            o.hidden = !shown;
        }
    }
}

impl App {
    /// Queues the pull and follows it in the dialog.
    pub(crate) fn stk_pull_start(&self, id: String, services: Vec<String>) {
        let v = view();
        let Some(x) = super::stack(&v, &id).cloned() else { return };
        let Some(client) = self.client() else { return };
        if let Some(f) = self.form.borrow_mut().as_mut() {
            f.busy = true;
            f.error.clear();
        }
        self.form_paint(false);
        let body = json!({"version": x["version"], "services": services});
        let p = format!("/api/stacks/{}/pull", crate::search::encode(&id));
        self.rt.spawn(async move {
            let r = client.call("POST", &p, &[], Some(body.clone())).await;
            crate::on_ui(move |app, _| match r {
                Ok(job) => {
                    let jid = s(&job, "id");
                    if let Some(f) = app.form.borrow_mut().as_mut() {
                        f.busy = false;
                        f.data["job"] = json!(jid);
                        f.data["services"] = json!(services);
                        running(f, &json!({"state": "pending"}));
                    }
                    app.form_paint(true);
                    set_choice(|c| c.output = "Execution queued. Progress is available in Executions.".into());
                    app.stk_pull_poll(id, jid, false);
                }
                // Confirm It's You first: the split pane's run asks for it.
                Err(e) if e.needs_step_up() => {
                    app.close_form();
                    app.run_stack(p, &s(&x, "name"), body, "Pull Images");
                }
                Err(e) => {
                    if let Some(f) = app.form.borrow_mut().as_mut() {
                        f.busy = false;
                        f.error = crate::pages::explain(&e);
                    }
                    app.form_paint(true);
                }
            });
        });
    }

    /// Reads the execution, then the pull's result once it is done.
    fn stk_pull_poll(&self, id: String, job: String, wait: bool) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            if wait {
                tokio::time::sleep(std::time::Duration::from_millis(1500)).await;
            }
            let j = client.call("GET", &format!("/api/jobs/{}", crate::search::encode(&job)), &[], None).await;
            let r = match &j {
                Ok(v) if !active(v) => {
                    Some(client.call("GET", &format!("/api/stacks/{}/pull", crate::search::encode(&id)), &[("job", job.as_str())], None).await)
                }
                _ => None,
            };
            crate::on_ui(move |app, _| {
                let still = app.form.borrow().as_ref().is_some_and(|f| f.data["job"] == json!(job));
                if !still {
                    return;
                }
                match (j, r) {
                    (Ok(v), Some(Ok(res))) => {
                        if let Some(f) = app.form.borrow_mut().as_mut() {
                            done(f, &res, &v);
                        }
                        app.form_paint(true);
                        app.redraw_stacks();
                    }
                    (Ok(v), Some(Err(e))) => {
                        if let Some(f) = app.form.borrow_mut().as_mut() {
                            running(f, &v);
                            f.error = crate::pages::explain(&e);
                        }
                        app.form_paint(true);
                    }
                    (Ok(v), None) => {
                        if let Some(f) = app.form.borrow_mut().as_mut() {
                            running(f, &v);
                        }
                        app.form_paint(true);
                        app.stk_pull_poll(id, job, true);
                    }
                    (Err(e), _) => {
                        if let Some(f) = app.form.borrow_mut().as_mut() {
                            f.error = crate::pages::explain(&e);
                        }
                        app.form_paint(true);
                        app.stk_pull_poll(id, job, true);
                    }
                }
            });
        });
    }

    /// Pull Again, with the same services.
    pub(crate) fn stk_pull_again(&self) {
        let (id, services) = {
            let slot = self.form.borrow();
            let Some(f) = slot.as_ref() else { return };
            let services: Vec<String> = f.data["services"].as_array().into_iter().flatten().filter_map(|x| x.as_str().map(String::from)).collect();
            (s(&f.data, "id"), services)
        };
        self.stk_pull_start(id, services);
    }

    /// Recreate: deploys these services from the images now on the Server,
    /// without pulling.
    pub(crate) fn stk_recreate(&self) {
        let (id, services) = {
            let slot = self.form.borrow();
            let Some(f) = slot.as_ref() else { return };
            (s(&f.data, "id"), f.data["recreate"].clone())
        };
        self.close_form();
        let v = view();
        let Some(x) = super::stack(&v, &id).cloned() else { return };
        self.stk_run(&x, "deploy", json!({"services": services, "local": true}), "Recreate");
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_a_pull_as_the_web() {
        let r = json!({"services": [
            {"service": "server", "image": "ghcr.io/goauthentik/server:2024.10", "running": {"digest": "sha256:aaaaaaaaaaaaaaaa"}, "before": {"digest": "sha256:aaaaaaaaaaaaaaaa"}, "after": {"digest": "sha256:bbbbbbbbbbbbbbbb"}, "state": "updated", "recreate": true},
            {"service": "redis", "image": "redis:7-alpine", "running": {"id": "sha256:cccccccccccccccc"}, "before": {}, "after": {}, "state": "current", "recreate": false}
        ]});
        assert_eq!(summary(&r), "1 newer image was pulled. 1 service runs an older image until recreated.");
        assert_eq!(recreatable(&r), vec!["server"]);
        let mut f = Form::new("", "Pull Images for authentik", "POST", "", vec![]);
        done(&mut f, &r, &json!({"state": "succeeded", "output": "WMI_PROGRESS {}\nPulled"}));
        assert_eq!(f.submit, "Recreate server");
        assert_eq!(f.fields[1].table[0][3], "aaaaaaaaaaaa → bbbbbbbbbbbb");
        assert_eq!(f.fields[1].table[1][2], "cccccccccccc");
        assert_eq!(f.fields[1].table_tones, vec![1, 0]);
        assert_eq!(f.fields[3].value, "Pulled");
        assert_eq!(summary(&json!({"services": [{"state": "skipped"}]})), "Compose skipped 1 image, so it was not checked for a newer one.");
        assert_eq!(summary(&json!({"services": [], "failed": "x"})), "The pull failed before any newer image arrived.");
    }
}
