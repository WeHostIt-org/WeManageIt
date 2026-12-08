//! Moving what uses a repository to another saved repository, as the web's
//! RepositoryMove: the ticked Git Stacks (Change Repository on Compose
//! Stacks), or everything that uses one repository (Move Everything To
//! Another Repository and Merge Into on Git Repositories). A preview
//! (POST /api/git/repository-moves) checks each Git Stack's files in the
//! target and lets its branch and run directory be changed; applying
//! redeploys nothing. Deleting a repository nothing uses any more stays in
//! the browser, as other repository deletes do.

use serde_json::{json, Value};

use crate::forms::{Field, Form, Kind};
use crate::App;

fn s(v: &Value, k: &str) -> String {
    v[k].as_str().unwrap_or_default().to_string()
}

fn note(key: &'static str, label: &str, hint: &str) -> Field {
    let mut f = Field::new(key, label, Kind::Note);
    f.hint = hint.into();
    f
}

pub fn kind_label(kind: &str) -> String {
    match kind {
        "stack" => "Stack",
        "checkout" => "Checkout",
        "build" => "Build",
        "fleet-deployment" => "Fleet Deployment",
        "resource-sync" => "Resource Sync",
        "webhook" => "Git Webhook",
        "website" => "Website",
        k => k,
    }
    .to_string()
}

/// A row's state in words and its tone: matching, needing changes or
/// unable to move, and after applying moved or failed.
pub fn state_words(it: &Value) -> (&'static str, i32) {
    match it["state"].as_str() {
        Some("ready") => ("Matches", 1),
        Some("adjust") => ("Needs Changes", 2),
        Some("moved") => ("Moved", 1),
        Some("failed") => ("Failed", 3),
        _ => ("Cannot Move", 0),
    }
}

/// What happens to a Stack's deployed commit.
pub fn commit_words(it: &Value) -> &'static str {
    if it["kind"] != "stack" || it["state"] == "blocked" {
        return "";
    }
    if it["keepsCommit"] == true {
        "Keeps its deployed commit"
    } else if it["needsDeploy"] == true {
        "Will show as needing a deploy"
    } else {
        ""
    }
}

/// Whether a row's branch and run directory can be changed before moving.
fn editable(it: &Value) -> bool {
    it["kind"] == "stack" && it["sameRemote"] != true && matches!(it["state"].as_str(), Some("adjust" | "ready"))
}

fn warning(target: &str) -> String {
    format!(
        "Nothing is redeployed: everything keeps running as it is. A Stack keeps its deployed commit when {} has it; otherwise it shows as needing a deploy. Credentials are not copied: moved items use the new repository's own account.",
        if target.is_empty() { "the new repository" } else { target }
    )
}

/// The dialog before a preview. `from` is the repository everything moves
/// from (id, name), or `stacks` the Git Stacks that move.
pub fn form(from: Option<(String, String)>, stacks: &[(String, String)], target: &str, repos: &[Value]) -> Form {
    let from_id = from.as_ref().map(|f| f.0.clone()).unwrap_or_default();
    let from_remote = repos.iter().find(|r| r["id"] == from_id.as_str()).map(|r| s(r, "remote")).unwrap_or_default();
    let mut opts = vec![(String::new(), "Choose a repository".to_string())];
    for r in repos.iter().filter(|r| r["id"] != from_id.as_str()) {
        let same = !from_remote.is_empty() && s(r, "remote") == from_remote;
        opts.push((s(r, "id"), format!("{}{}", s(r, "name"), if same { " (same remote)" } else { "" })));
    }
    let mut to = Field::new("target", "Move To", Kind::Select(opts));
    to.choose(target);
    let target_name = repos.iter().find(|r| r["id"] == target).map(|r| s(r, "name")).unwrap_or_default();
    let mut warn = note("_warn", "", &warning(&target_name));
    warn.item = 15;
    let title = match &from {
        Some((_, name)) => format!("Move Everything From {name}"),
        None if stacks.len() == 1 => format!("Change Repository for {}", stacks[0].1),
        None => format!("Change Repository for {} Stacks", stacks.len()),
    };
    let mut f = Form::new("repo-move", &title, "POST", "/api/git/repository-moves", vec![to, warn]);
    f.wide = true;
    f.submit = "Preview".into();
    f.data = json!({
        "from": from_id,
        "stacks": stacks.iter().map(|x| x.0.clone()).collect::<Vec<_>>(),
        "repos": repos.iter().map(|r| json!({"id": r["id"], "name": r["name"]})).collect::<Vec<_>>(),
        "plan": null,
        "for": "",
    });
    f.ready = |f| {
        let target = f.get("target").map(|x| x.choice().to_string()).unwrap_or_default();
        if target.is_empty() || f.busy || f.data["plan"]["applied"] == true {
            return false;
        }
        // With a preview for this target, moving needs a row that matches.
        if f.data["for"] == target.as_str() && f.data["plan"].is_object() {
            return f.data["plan"]["items"].as_array().into_iter().flatten().any(|i| i["state"] == "ready");
        }
        true
    };
    f.watch = Some(|app| app.repo_move_watch());
    f.local = Some(|app, _| {
        let apply = app.form.borrow().as_ref().is_some_and(|f| {
            let target = f.get("target").map(|x| x.choice().to_string()).unwrap_or_default();
            f.data["plan"].is_object() && f.data["for"] == target.as_str()
        });
        app.repo_move_send(apply);
    });
    f
}

/// Puts a preview (or what applying did) under Move To.
pub fn show(f: &mut Form, plan: &Value) {
    let target_name = s(plan, "targetName");
    let applied = plan["applied"] == true;
    // Keep what was typed into a row's boxes when checking again.
    let typed = overrides(f);
    f.fields.truncate(2);
    if let Some(w) = f.fields.get_mut(1) {
        w.hint = warning(&target_name);
    }
    if let Some(t) = f.fields.get_mut(0) {
        t.disabled = applied;
    }
    let items = plan["items"].as_array().cloned().unwrap_or_default();
    if items.is_empty() {
        f.fields.push(note("_plan", "", "Nothing uses this repository."));
    } else {
        let mut t = note("_plan", "", "");
        t.table_head = ["Item", "State", "Branch and Path", "What Happens"].map(String::from).to_vec();
        t.table = items
            .iter()
            .map(|it| {
                let path = if it["kind"] == "stack" {
                    format!(
                        "{} · {}",
                        if s(it, "branch").is_empty() { "default branch".into() } else { s(it, "branch") },
                        if s(it, "runDirectory").is_empty() { "/".into() } else { s(it, "runDirectory") }
                    )
                } else {
                    s(it, "detail")
                };
                let mut what: Vec<String> = vec![];
                let missing: Vec<String> = it["missing"].as_array().into_iter().flatten().filter_map(|x| x.as_str().map(String::from)).collect();
                if !missing.is_empty() {
                    what.push(format!("Missing in {target_name}: {}", missing.join(", ")));
                }
                if !s(it, "reason").is_empty() {
                    what.push(s(it, "reason"));
                }
                if !commit_words(it).is_empty() {
                    what.push(commit_words(it).into());
                }
                vec![s(it, "name"), state_words(it).0.to_string(), path, what.join("\n")]
            })
            .collect();
        t.table_tones = items.iter().map(|it| state_words(it).1).collect();
        t.badge_col = 1;
        t.table_details = items
            .iter()
            .map(|it| {
                let from = if s(it, "fromName").is_empty() { String::new() } else { format!(" · from {}", s(it, "fromName")) };
                vec![
                    format!("{}{from}", kind_label(&s(it, "kind"))),
                    if it["sameRemote"] == true { "Same remote".into() } else { String::new() },
                    String::new(),
                    String::new(),
                ]
            })
            .collect();
        // Branch and path in mono.
        t.rows = 0b100;
        f.fields.push(t);
    }
    let mut ids = vec![];
    if !applied {
        for it in items.iter().filter(|it| editable(it)) {
            let id = s(it, "id");
            let (branch, dir) = typed.iter().find(|o| o.0 == id).map(|o| (o.1.clone(), o.2.clone())).unwrap_or((s(it, "branch"), s(it, "runDirectory")));
            let b = Field::text("_ov_branch", &format!("Branch for {}", s(it, "name"))).value(&branch).half();
            let d = Field::text("_ov_dir", &format!("Run Directory for {}", s(it, "name"))).value(&dir).placeholder("Repository root").half();
            f.fields.push(b);
            f.fields.push(d);
            ids.push(json!({"id": id, "branch": s(it, "branch"), "runDirectory": s(it, "runDirectory")}));
        }
    }
    let hidden = plan["hidden"].as_i64().unwrap_or(0);
    if hidden > 0 {
        f.fields.push(note("_plan", "", &format!("{hidden} more you may not change will stay where they are.")));
    }
    if applied {
        for u in plan["unused"].as_array().into_iter().flatten() {
            let mut n = note("_plan", "", &format!("Nothing uses {} now. It stays until you delete it.", s(u, "name")));
            n.item = 15;
            f.fields.push(n);
        }
    }
    f.data["editable"] = json!(ids);
    f.data["plan"] = plan.clone();
    let ready = items.iter().filter(|i| i["state"] == "ready").count();
    if applied {
        f.submit.clear();
        f.buttons.clear();
        f.cancel = "Close".into();
    } else {
        f.submit = format!("Move {ready} {}", if ready == 1 { "Item" } else { "Items" });
        f.buttons = vec![("rm-check", "Check Again".into())];
        f.buttons_right = true;
    }
}

/// `git+move` in the demo: Move Everything From media-stack, previewed.
pub fn demo_form(which: &str) -> Option<Form> {
    if which != "move" {
        return None;
    }
    let repos = [
        json!({"id": "g1", "name": "media-stack", "remote": "https://git.example.org/ops/media.git"}),
        json!({"id": "g2", "name": "lab-tools", "remote": "https://git.example.org/ops/lab.git"}),
        json!({"id": "g3", "name": "media-mirror", "remote": "https://mirror.example.org/ops/media.git"}),
    ];
    let mut f = form(Some(("g1".into(), "media-stack".into())), &[], "g3", &repos);
    let plan = json!({"targetName": "media-mirror", "items": [
        {"id": "s1", "kind": "stack", "name": "media", "state": "ready", "branch": "main", "runDirectory": "deploy", "keepsCommit": true},
        {"id": "s4", "kind": "stack", "name": "dashboards", "state": "adjust", "branch": "main", "runDirectory": "grafana", "missing": ["grafana/compose.yaml"], "needsDeploy": true},
        {"id": "b1", "kind": "build", "name": "media-api", "state": "ready", "detail": "main · Dockerfile"},
        {"id": "c1", "kind": "checkout", "name": "lab-notes", "state": "blocked", "detail": "main", "reason": "Runs on a Server you cannot change"}
    ], "hidden": 1});
    show(&mut f, &plan);
    f.data["for"] = json!("g3");
    Some(f)
}

/// The rows' boxes as (id, branch, run directory), in the preview's order.
fn overrides(f: &Form) -> Vec<(String, String, String)> {
    let branches: Vec<&Field> = f.fields.iter().filter(|x| x.key == "_ov_branch").collect();
    let dirs: Vec<&Field> = f.fields.iter().filter(|x| x.key == "_ov_dir").collect();
    f.data["editable"]
        .as_array()
        .into_iter()
        .flatten()
        .enumerate()
        .filter_map(|(i, it)| Some((s(it, "id"), branches.get(i)?.value.trim().to_string(), dirs.get(i)?.value.trim().to_string())))
        .collect()
}

/// The request: the target, what moves, the rows whose boxes changed.
pub fn body(f: &Form, apply: bool) -> Value {
    let target = f.get("target").map(|x| x.choice().to_string()).unwrap_or_default();
    let orig = f.data["editable"].as_array().cloned().unwrap_or_default();
    let changed: Vec<Value> = overrides(f)
        .into_iter()
        .filter(|(id, b, d)| orig.iter().find(|o| o["id"] == id.as_str()).is_none_or(|o| s(o, "branch") != *b || s(o, "runDirectory") != *d))
        .map(|(id, b, d)| json!({"id": id, "branch": b, "runDirectory": d}))
        .collect();
    let mut out = json!({"target": target, "overrides": changed, "apply": apply});
    if s(&f.data, "from").is_empty() {
        out["stacks"] = f.data["stacks"].clone();
    } else {
        out["from"] = f.data["from"].clone();
    }
    out
}

impl App {
    /// Reads the saved repositories, then opens the dialog.
    pub(crate) fn repo_move_open(&self, from: Option<(String, String)>, stacks: Vec<(String, String)>, target: String) {
        let Some(client) = self.client() else {
            self.open_form(form(from, &stacks, &target, &[]));
            return;
        };
        self.rt.spawn(async move {
            let r = client.call("GET", "/api/git/repositories", &[], None).await;
            crate::on_ui(move |app, _| match r {
                Ok(v) => {
                    let repos = v.as_array().cloned().unwrap_or_default();
                    app.open_form(form(from, &stacks, &target, &repos));
                }
                Err(e) => app.summary(crate::pages::explain(&e)),
            });
        });
    }

    /// Choosing another target drops the preview.
    fn repo_move_watch(&self) {
        let changed = {
            let mut slot = self.form.borrow_mut();
            let Some(f) = slot.as_mut() else { return };
            let target = f.get("target").map(|x| x.choice().to_string()).unwrap_or_default();
            if f.data["for"] == target.as_str() || f.data["plan"]["applied"] == true {
                false
            } else {
                f.data["for"] = json!(target);
                f.data["plan"] = Value::Null;
                f.data["editable"] = json!([]);
                f.fields.truncate(2);
                let name = f.data["repos"].as_array().into_iter().flatten().find(|r| r["id"] == target.as_str()).map(|r| s(r, "name")).unwrap_or_default();
                if let Some(w) = f.fields.get_mut(1) {
                    w.hint = warning(&name);
                }
                f.submit = "Preview".into();
                f.buttons.clear();
                true
            }
        };
        if changed {
            self.form_paint(true);
        }
    }

    /// Preview (or apply) the move.
    pub(crate) fn repo_move_send(&self, apply: bool) {
        let Some(client) = self.client() else { return };
        let req = {
            let mut slot = self.form.borrow_mut();
            let Some(f) = slot.as_mut() else { return };
            if f.busy {
                return;
            }
            f.busy = true;
            f.error.clear();
            let target = f.get("target").map(|x| x.choice().to_string()).unwrap_or_default();
            f.data["for"] = json!(target);
            body(f, apply)
        };
        self.form_paint(true);
        self.rt.spawn(async move {
            let r = client.call("POST", "/api/git/repository-moves", &[], Some(req)).await;
            crate::on_ui(move |app, _| {
                {
                    let mut slot = app.form.borrow_mut();
                    let Some(f) = slot.as_mut().filter(|f| f.path == "/api/git/repository-moves") else { return };
                    f.busy = false;
                    match &r {
                        Ok(plan) => show(f, plan),
                        Err(e) => f.error = crate::pages::explain(e),
                    }
                }
                app.form_paint(true);
                if apply && r.is_ok() {
                    app.load();
                }
            });
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn previews_and_moves_as_the_web() {
        let repos = vec![
            json!({"id": "g1", "name": "media-stack", "remote": "github.com/acme/media"}),
            json!({"id": "g2", "name": "media-copy", "remote": "github.com/acme/media"}),
            json!({"id": "g3", "name": "lab-tools", "remote": "gitlab.lan/ops/lab"}),
        ];
        let mut f = form(Some(("g1".into(), "media-stack".into())), &[], "g2", &repos);
        assert_eq!(f.title, "Move Everything From media-stack");
        match &f.fields[0].kind {
            Kind::Select(o) => {
                assert_eq!(o.iter().map(|x| x.1.as_str()).collect::<Vec<_>>(), vec!["Choose a repository", "media-copy (same remote)", "lab-tools"])
            }
            _ => panic!("Move To is a select"),
        }
        assert_eq!(f.fields[0].choice(), "g2");
        assert_eq!(f.fields[1].item, 15, "nothing is redeployed always shows");
        let plan = json!({"target": "g2", "targetName": "media-copy", "hidden": 1, "unused": [], "applied": false, "items": [
            {"kind": "stack", "id": "s1", "name": "media", "state": "adjust", "branch": "main", "runDirectory": "deploy", "missing": ["deploy/compose.yaml"], "sameRemote": false, "keepsCommit": false, "needsDeploy": true},
            {"kind": "checkout", "id": "c1", "name": "docs", "state": "ready", "runDirectory": "", "detail": "main", "sameRemote": true, "keepsCommit": false, "needsDeploy": false}
        ]});
        show(&mut f, &plan);
        assert_eq!(f.submit, "Move 1 Item");
        let t = &f.fields[2];
        assert_eq!(t.table[0][1], "Needs Changes");
        assert_eq!(t.table[0][2], "main · deploy");
        assert_eq!(t.table[0][3], "Missing in media-copy: deploy/compose.yaml\nWill show as needing a deploy");
        assert_eq!(t.table_details[1][1], "Same remote");
        assert_eq!(f.fields[3].label, "Branch for media");
        f.fields[4].value = "stacks/media".into();
        let b = body(&f, false);
        assert_eq!(b["from"], "g1");
        assert_eq!(b["overrides"], json!([{"id": "s1", "branch": "main", "runDirectory": "stacks/media"}]));
        assert!((f.ready)(&f));
        let mut done = plan.clone();
        done["applied"] = json!(true);
        done["unused"] = json!([{"id": "g1", "name": "media-stack"}]);
        show(&mut f, &done);
        assert!(f.submit.is_empty());
        assert!(f.fields.last().is_some_and(|x| x.hint == "Nothing uses media-stack now. It stays until you delete it."));
        let g = form(None, &[("s1".into(), "media".into())], "", &repos);
        assert_eq!(g.title, "Change Repository for media");
        assert!(!(g.ready)(&g), "a target comes first");
    }
}
