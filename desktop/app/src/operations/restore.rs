//! Restore a snapshot (mockup 18). The server plans the restore first and
//! answers with what it would do and a word to type back; nothing changes
//! until the person types it and chooses Restore. The restore then runs as
//! an execution whose output follows live.

use serde_json::{json, Value};
use slint::{ComponentHandle, SharedString};
use wemanageit::path;
use wmi_desktop_core::models::Environment;
use wmi_desktop_core::ops::{RestorePlan, Snapshot};

use super::model;
use crate::pages::explain;
use crate::rows::bytes;
use crate::{on_ui, App, AppState};

const OVERWRITE: [(&str, &str); 4] =
    [("if-changed", "Replace changed files"), ("if-newer", "Keep newer files"), ("never", "Never replace files"), ("always", "Always replace files")];

pub struct RestoreForm {
    snapshot: Snapshot,
    /// Other servers it can go to, by id and name.
    servers: Vec<(String, String)>,
    plan: Option<RestorePlan>,
}

/// What the dialog shows of the server's plan.
pub fn plan_text(p: &RestorePlan) -> String {
    let c = &p.plan;
    let place = if p.destination == "directory" { p.target.clone() } else { "the original location".into() };
    let mut out = vec![
        format!("Restore to {} · {place}", p.server),
        format!("{} files to restore, {} to update, {} unchanged · {}", c.restored, c.updated, c.unchanged, bytes(c.bytes)),
    ];
    for s in &p.sources {
        if s.status == "skipped" {
            out.push(format!("Skipped {}: {}", s.path, s.reason));
        } else {
            out.push(format!("{} · {} files · {}", s.path, s.files, bytes(s.bytes)));
        }
    }
    if c.truncated {
        out.push("The plan's file list is shortened; the restore covers every file.".into());
    }
    out.join("\n")
}

/// The plan request from the dialog's choices.
pub fn plan_body(snapshot: &str, server: Option<&(String, String)>, directory: bool, target: &str, paths: &str, overwrite: usize) -> Value {
    let paths: Vec<String> = paths.split(',').map(|p| p.trim().to_string()).filter(|p| !p.is_empty()).collect();
    let mut body = json!({
        "snapshotId": snapshot,
        "paths": paths,
        "destination": if directory { "directory" } else { "original" },
    });
    if directory {
        body["target"] = json!(target.trim());
    } else {
        body["overwrite"] = json!(OVERWRITE.get(overwrite).map(|o| o.0).unwrap_or("if-changed"));
    }
    if let Some((id, name)) = server {
        body["environmentId"] = json!(id);
        body["confirmServer"] = json!(name);
    }
    body
}

impl App {
    pub(crate) fn open_restore(&self, snapshot: Snapshot) {
        let Some(ui) = self.ui.upgrade() else { return };
        let Some(client) = self.client() else { return };
        let s = ui.global::<AppState>();
        let short: String = snapshot.snapshot.chars().take(8).collect();
        s.set_restore_title(format!("Restore Snapshot {short}").into());
        s.set_restore_step(0);
        s.set_restore_servers(model(vec![SharedString::from(format!("{} (where it was made)", crate::rows::or_dash(&snapshot.host)))]));
        s.set_restore_server(0);
        s.set_restore_destinations(model(vec!["Original location".into(), "Another folder".into()]));
        s.set_restore_destination(0);
        s.set_restore_target(SharedString::new());
        s.set_restore_paths(snapshot.paths.join(", ").into());
        s.set_restore_overwrites(model(OVERWRITE.iter().map(|o| SharedString::from(o.1)).collect()));
        s.set_restore_overwrite(0);
        s.set_restore_plan(SharedString::new());
        s.set_restore_word(SharedString::new());
        s.set_restore_confirm(SharedString::new());
        s.set_restore_error(SharedString::new());
        s.set_restore_busy(false);
        s.set_restore_open(true);
        let host = snapshot.host.clone();
        self.ops.borrow_mut().restore = Some(RestoreForm { snapshot, servers: vec![], plan: None });
        // Other servers it could go to.
        self.rt.spawn(async move {
            let envs: wemanageit::Result<Vec<Environment>> = client.call_as("GET", "/api/environments", &[], None).await;
            on_ui(move |app, ui| {
                let Ok(envs) = envs else { return };
                let others: Vec<(String, String)> = envs.into_iter().filter(|e| e.name != host).map(|e| (e.id, e.name)).collect();
                let s = ui.global::<AppState>();
                let mut names = vec![SharedString::from(format!("{} (where it was made)", crate::rows::or_dash(&host)))];
                names.extend(others.iter().map(|(_, n)| SharedString::from(n.as_str())));
                s.set_restore_servers(model(names));
                if let Some(f) = app.ops.borrow_mut().restore.as_mut() {
                    f.servers = others;
                }
            });
        });
    }

    pub(crate) fn close_restore(&self) {
        self.ops.borrow_mut().restore = None;
        if let Some(ui) = self.ui.upgrade() {
            ui.global::<AppState>().set_restore_open(false);
        }
    }

    pub(super) fn restore_review(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let Some(client) = self.client() else { return };
        let s = ui.global::<AppState>();
        let body = {
            let ops = self.ops.borrow();
            let Some(f) = ops.restore.as_ref() else { return };
            let server = usize::try_from(s.get_restore_server() - 1).ok().and_then(|i| f.servers.get(i));
            let directory = s.get_restore_destination() == 1;
            if directory && !s.get_restore_target().starts_with('/') {
                s.set_restore_error("Enter the folder to restore into, starting with /.".into());
                return;
            }
            plan_body(&f.snapshot.id, server, directory, &s.get_restore_target(), &s.get_restore_paths(), s.get_restore_overwrite().max(0) as usize)
        };
        s.set_restore_busy(true);
        s.set_restore_error(SharedString::new());
        self.rt.spawn(async move {
            let plan: wemanageit::Result<RestorePlan> = client.call_as("POST", "/api/backup-restores/plan", &[], Some(body)).await;
            on_ui(move |app, ui| {
                let s = ui.global::<AppState>();
                s.set_restore_busy(false);
                match plan {
                    Ok(p) => {
                        s.set_restore_plan(plan_text(&p).into());
                        s.set_restore_word(p.confirm.as_str().into());
                        s.set_restore_confirm(SharedString::new());
                        s.set_restore_step(1);
                        if let Some(f) = app.ops.borrow_mut().restore.as_mut() {
                            f.plan = Some(p);
                        }
                    }
                    Err(e) => s.set_restore_error(explain(&e).into()),
                }
            });
        });
    }

    pub(super) fn restore_back(&self) {
        if let Some(ui) = self.ui.upgrade() {
            ui.global::<AppState>().set_restore_step(0);
        }
        if let Some(f) = self.ops.borrow_mut().restore.as_mut() {
            f.plan = None;
        }
    }

    /// Runs the reviewed plan; a step-up check opens Confirm It's You.
    pub(super) fn restore_run(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let confirm = ui.global::<AppState>().get_restore_confirm().to_string();
        let run = {
            let ops = self.ops.borrow();
            ops.restore
                .as_ref()
                .and_then(|f| f.plan.as_ref().map(|p| (p.id.clone(), p.digest.clone(), f.snapshot.snapshot.chars().take(8).collect::<String>())))
        };
        let Some((id, digest, short)) = run else { return };
        self.close_restore();
        self.run_stack(
            path("/api/backup-restores/{id}/run", &[("id", &id)]),
            &format!("snapshot {short}"),
            json!({"digest": digest, "confirm": confirm}),
            "Restore",
        );
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn asks_for_the_right_plan() {
        let b = plan_body("s1", None, false, "", "/srv/a, /srv/b ,", 1);
        assert_eq!(b, json!({"snapshotId": "s1", "paths": ["/srv/a", "/srv/b"], "destination": "original", "overwrite": "if-newer"}));
        let other = ("e2".to_string(), "docker-03".to_string());
        let b = plan_body("s1", Some(&other), true, " /srv/restore ", "", 0);
        assert_eq!(b["target"], "/srv/restore");
        assert_eq!(b["confirmServer"], "docker-03");
        assert!(b.get("overwrite").is_none());
    }

    #[test]
    fn describes_the_plan() {
        let p: RestorePlan = serde_json::from_str(
            r#"{"id":"p","server":"docker-02","destination":"original","plan":{"restored":1482,"updated":31,"unchanged":0,"bytes":212000000},
            "sources":[{"path":"/srv/vw","status":"skipped","reason":"vaultwarden is running"}],"digest":"d","confirm":"a41f9c02"}"#,
        )
        .unwrap();
        let t = plan_text(&p);
        assert!(t.contains("1482 files to restore, 31 to update") && t.contains("Skipped /srv/vw: vaultwarden is running"));
    }
}
