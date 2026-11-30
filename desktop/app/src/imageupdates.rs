//! Image Updates as the web's page (modules/updates/ImageUpdates.tsx):
//! which images have newer registry digests, automatic updates per
//! container or Stack with Update Now, the scheduled check and its
//! notifications (the shared form), data decisions after rollbacks, and
//! recent activity. Drawn by ui/components/updates.slint.

use std::sync::Mutex;

use serde::Deserialize;
use serde_json::{json, Value};
use slint::{ModelRc, SharedString, VecModel};
use wmi_desktop_core::models::ImageUpdate;

use crate::forms::{Field, Form, Kind};
use crate::{AppState, Chip, Stat, UpdDecision, UpdEvent, UpdPolicy, UpdRow, UpdTarget};

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Settings {
    pub enabled: bool,
    pub interval_minutes: i64,
    pub notify: bool,
    pub next_run: String,
    pub last_run: Option<String>,
    pub version: i64,
    pub health_seconds: i64,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Policy {
    pub id: String,
    pub kind: String,
    pub environment_id: String,
    pub environment: String,
    pub target: String,
    pub target_name: String,
    pub excluded: Vec<String>,
    pub owner: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Event {
    pub at: String,
    pub environment: String,
    pub outcome: String,
    pub message: String,
    pub job_id: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Rolled {
    pub name: String,
    pub image_id: String,
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Decision {
    pub id: String,
    pub at: String,
    pub environment: String,
    pub kind: String,
    pub name: String,
    pub job_id: String,
    pub reason: String,
    pub containers: Vec<Rolled>,
    pub decision: String,
    pub note: String,
    pub decided_by: String,
}

/// `GET /api/image-updates`.
#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default)]
pub struct Overview {
    pub settings: Settings,
    pub images: Vec<ImageUpdate>,
    pub risky: i64,
    pub policies: Vec<Policy>,
    pub events: Vec<Event>,
    pub decisions: Vec<Decision>,
}

static VIEW: Mutex<Option<Overview>> = Mutex::new(None);

pub fn view() -> Overview {
    VIEW.lock().ok().and_then(|v| v.clone()).unwrap_or_default()
}

pub fn keep(v: Overview) {
    if let Ok(mut s) = VIEW.lock() {
        *s = Some(v);
    }
}

/// The web's check frequencies.
pub const INTERVALS: [(i64, &str); 6] =
    [(15, "Every 15 minutes"), (60, "Every hour"), (360, "Every 6 hours"), (720, "Every 12 hours"), (1440, "Every day"), (10080, "Every week")];

/// (tone, label) of an image's state, as the web's badge.
fn state(s: &str) -> (i32, &'static str) {
    match s {
        "available" => (2, "Update available"),
        "current" => (1, "Current"),
        "error" => (3, "Check failed"),
        _ => (0, "Built locally"),
    }
}

/// The Tag tone of an activity outcome.
fn outcome_tone(o: &str) -> i32 {
    match o {
        "found" | "rolled-back" => 2,
        "queued" | "notified" | "updated" => 1,
        "failed" | "notify-failed" | "blocked" | "rollback-failed" => 3,
        _ => 0,
    }
}

/// A time as the browser's en-US toLocaleString parts: ("11/20/2026",
/// "7:28:33 PM"), in local time.
pub fn local(t: &str, offset_minutes: i64) -> (String, String) {
    let Some(secs) = crate::operations::secs(t) else { return (String::new(), String::new()) };
    let at = secs + offset_minutes * 60;
    let day = crate::rows::date(at.div_euclid(86_400));
    let (y, rest) = day.split_once('-').unwrap_or(("", ""));
    let (m, d) = rest.split_once('-').unwrap_or(("", ""));
    let date = format!("{}/{}/{y}", m.trim_start_matches('0'), d.trim_start_matches('0'));
    let s = at.rem_euclid(86_400);
    let h = s / 3600;
    let (h12, half) = (if h % 12 == 0 { 12 } else { h % 12 }, if h < 12 { "AM" } else { "PM" });
    (date, format!("{h12}:{:02}:{:02} {half}", s / 60 % 60, s % 60))
}

fn both(t: &str, offset: i64) -> String {
    let (d, h) = local(t, offset);
    if d.is_empty() {
        String::new()
    } else {
        format!("{d}, {h}")
    }
}

/// The policy that turns automatic updates on for a target, if any.
pub fn policy_for<'a>(v: &'a Overview, kind: &str, target: &str, environment_id: &str) -> Option<&'a Policy> {
    v.policies.iter().find(|p| p.kind == kind && p.target == target && (kind == "stack" || p.environment_id == environment_id))
}

fn model<T: Clone + 'static>(v: Vec<T>) -> ModelRc<T> {
    ModelRc::new(VecModel::from(v))
}

/// Draws the page.
pub fn draw(s: &AppState, v: &Overview, admin: bool, offset: i64) {
    s.set_updates_on(true);
    // The form sits in the page's own panel, not the list page's places.
    s.set_form_place(4);
    s.set_upd_admin(admin);
    let available: Vec<&ImageUpdate> = v.images.iter().filter(|i| i.state == "available").collect();
    let old: usize = available.iter().map(|i| i.outdated.len()).sum();
    let stat = |label: &str, value: String, detail: String| Stat { label: label.into(), value: value.into(), detail: detail.into(), tone: 0 };
    let (last_day, last_time) = v.settings.last_run.as_deref().map(|t| local(t, offset)).unwrap_or_default();
    s.set_upd_stats(model(vec![
        stat("Images with updates", available.len().to_string(), format!("{old} container(s) run an older image")),
        stat(
            "Scheduled check",
            if v.settings.enabled { "On" } else { "Off" }.into(),
            if v.settings.enabled { format!("Next {}", both(&v.settings.next_run, offset)) } else { "Only manual checks run".into() },
        ),
        stat("Last check", if last_day.is_empty() { "—".into() } else { last_day }, if last_time.is_empty() { "Not checked yet".into() } else { last_time }),
    ]));
    s.set_upd_notice(
        if v.risky > 0 {
            format!(
                "{} {} referenced by a tag that moves, or by no tag. A redeploy can then run a different release than the one checked here. Pin them to a version, or to the digest shown.",
                v.risky,
                if v.risky == 1 { "image is" } else { "images are" }
            )
        } else {
            String::new()
        }
        .into(),
    );
    s.set_upd_empty(v.images.is_empty());
    let rows: Vec<UpdRow> = v
        .images
        .iter()
        .map(|i| {
            let (tone, label) = state(&i.state);
            let risky = !i.pinning.risk.is_empty();
            UpdRow {
                image: i.image.as_str().into(),
                chip: if risky {
                    if i.pinning.kind == "untagged" {
                        "No tag"
                    } else {
                        "Floating tag"
                    }
                } else {
                    ""
                }
                .into(),
                line: format!("{} · checked {}", i.environment, both(&i.checked_at, offset)).into(),
                risk: if risky { format!("{}.", i.pinning.risk) } else { String::new() }.into(),
                pin: if risky && !i.pinning.pinned.is_empty() { format!("Pin: {}", i.pinning.pinned) } else { String::new() }.into(),
                state: label.into(),
                tone,
                since: match (&i.state[..], &i.available_since) {
                    ("available", Some(t)) => format!("since {}", local(t, offset).0),
                    _ => String::new(),
                }
                .into(),
                error: if i.state == "error" { i.message.as_str() } else { "" }.into(),
                used: model(i.containers.iter().map(|c| Chip { text: c.as_str().into(), tone: i.outdated.contains(c) as i32 }).collect()),
                targets: model(
                    i.targets
                        .iter()
                        .map(|t| UpdTarget {
                            label: if t.kind == "stack" { format!("Stack {}", t.name) } else { t.name.clone() }.into(),
                            on: policy_for(v, &t.kind, &t.id, &i.environment_id).is_some(),
                            can_update: admin && i.state == "available",
                        })
                        .collect(),
                ),
                none: if i.targets.is_empty() { "Save the Compose project as a Stack to update it" } else { "" }.into(),
            }
        })
        .collect();
    s.set_upd_rows(model(rows));
    s.set_upd_policies(model(
        v.policies
            .iter()
            .map(|p| UpdPolicy {
                title: if p.kind == "stack" { format!("Stack {}", p.target_name) } else { p.target_name.clone() }.into(),
                line: format!("{} · turned on by {}", p.environment, p.owner).into(),
                field: format!("Services excluded from {}", p.target_name).into(),
                excluded: p.excluded.join(", ").into(),
                stack: p.kind == "stack",
            })
            .collect(),
    ));
    s.set_upd_events(model(
        v.events
            .iter()
            .map(|e| UpdEvent {
                outcome: e.outcome.as_str().into(),
                tone: outcome_tone(&e.outcome),
                text: e.message.as_str().into(),
                place: e.environment.as_str().into(),
                at: both(&e.at, offset).into(),
                job: !e.job_id.is_empty(),
            })
            .collect(),
    ));
    s.set_upd_decisions(model(
        v.decisions
            .iter()
            .map(|d| {
                let rolled = d.containers.iter().map(|c| format!("{} {}", c.name, c.image_id.get(7..19).unwrap_or_default())).collect::<Vec<_>>().join(", ");
                UpdDecision {
                    badge: if d.decision.is_empty() { "pending" } else { d.decision.as_str() }.into(),
                    tone: if d.decision.is_empty() { 2 } else { 0 },
                    title: if d.kind == "stack" { format!("Stack {}", d.name) } else { d.name.clone() }.into(),
                    text: format!("{}. Rolled back to {rolled}.", d.reason).into(),
                    sub: if d.decision.is_empty() {
                        format!(
                            "{}. Updates of {} wait for this decision. To restore, use a snapshot from before {} under Backups → Snapshots.",
                            d.environment,
                            d.name,
                            both(&d.at, offset)
                        )
                    } else {
                        format!(
                            "{} by {}{}",
                            if d.decision == "keep" { "Kept" } else { "Restore chosen" },
                            d.decided_by,
                            if d.note.is_empty() { String::new() } else { format!(": {}", d.note) }
                        )
                    }
                    .into(),
                    at: both(&d.at, offset).into(),
                    job: !d.job_id.is_empty(),
                    pending: d.decision.is_empty(),
                }
            })
            .collect(),
    ));
}

/// Leaves the page's own body.
pub fn clear(s: &AppState) {
    s.set_updates_on(false);
    s.set_upd_message(SharedString::new());
}

/// Schedule and Notifications, always open beside Automatic Updates; for
/// those who are not administrators every field is read-only.
pub fn settings_form(v: &Overview, admin: bool) -> Form {
    let mut enabled = Field::new("enabled", "Check every Docker environment on a schedule", Kind::Check);
    enabled.on = v.settings.enabled;
    let mut interval = Field::new("intervalMinutes", "Frequency", Kind::Select(INTERVALS.iter().map(|(n, l)| (n.to_string(), l.to_string())).collect()));
    interval.choose(&v.settings.interval_minutes.to_string());
    let notify = Field::text("notifyUrl", "Notification webhook").placeholder("https://hooks.example.com/…").hint(if v.settings.notify {
        "A webhook is configured. Enter a new address to replace it."
    } else {
        "Optional. New updates are posted as JSON with a text summary, which Slack, Mattermost and Discord webhooks accept."
    });
    let mut clear = Field::new("clearNotify", "Stop sending notifications", Kind::Check);
    clear.hidden = !v.settings.notify;
    let health = Field::new("healthSeconds", "Health window (seconds)", Kind::Number)
        .value(&v.settings.health_seconds.to_string())
        .hint("Updated containers must keep running and stay healthy this long, or the update is rolled back to the previous images. 0 checks once.")
        .valid(|t| t.parse::<i64>().map(|n| (0..=1800).contains(&n)).unwrap_or(false), "Enter 0 to 1800 seconds.");
    let note = Field::new("", "", Kind::Note)
        .hint("Scheduled checks also run automatic updates. Each update runs as the administrator who turned it on, once per new image.");
    let mut fields = vec![enabled, interval, notify, clear, health, note];
    for f in &mut fields {
        f.disabled = !admin;
    }
    let mut f = Form::new("image-update-settings", "Schedule and Notifications", "PUT", "/api/image-updates/settings", fields);
    f.inline = true;
    f.stay = true;
    f.submit = if admin { "Save Settings".into() } else { String::new() };
    f.done = "Image update settings saved.".into();
    f.base = json!({ "version": v.settings.version });
    f.shape = |_, body: &mut Value| {
        // The select sends text; Core takes a number.
        if let Some(n) = body["intervalMinutes"].as_str().and_then(|t| t.parse::<i64>().ok()) {
            body["intervalMinutes"] = json!(n);
        }
    };
    f
}

/// `--demo`: the records the web harness serves too (imageupdates-demo.json).
pub fn demo(now: i64) -> Overview {
    let mut v: Value = serde_json::from_str(include_str!("imageupdates-demo.json")).unwrap_or_default();
    crate::infra::times(&mut v, now);
    // "ahead:N" is N seconds after now (the next scheduled check).
    if let Some(t) = v["settings"]["nextRun"].as_str().and_then(|t| t.strip_prefix("ahead:")).and_then(|n| n.parse::<i64>().ok()) {
        v["settings"]["nextRun"] = json!(crate::infra::iso(now + t));
    }
    serde_json::from_value(v).unwrap_or_default()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_as_the_web() {
        let v = demo(1_800_000_000);
        assert_eq!(v.images.len(), 7);
        assert_eq!(v.images.iter().filter(|i| i.state == "available").count(), 3);
        assert!(policy_for(&v, "stack", "s1", "e1").is_some());
        assert!(policy_for(&v, "container", "e2/proxy", "e2").is_none());
        assert_eq!(state("local").1, "Built locally");
        assert_eq!(local("2026-11-20T19:28:33Z", 0), ("11/20/2026".to_string(), "7:28:33 PM".to_string()));
        assert_eq!(local("2026-01-05T00:05:09Z", 0).1, "12:05:09 AM");
        let f = settings_form(&v, true);
        assert_eq!(f.get("intervalMinutes").map(|x| x.choice()), Some("360"));
        assert!(f.get("clearNotify").map(|x| !x.hidden).unwrap_or(false));
    }
}
