//! API shapes for the Operations pages: Backups, Status, Incidents and
//! On-Call, the Change Calendar and Approvals. Times stay as the server's
//! RFC 3339 strings; lists the server may send as `null` read as empty.

use serde::{Deserialize, Deserializer};

/// Reads a JSON `null` (a Go nil slice) as an empty list.
fn list<'de, D: Deserializer<'de>, T: Deserialize<'de>>(d: D) -> Result<Vec<T>, D::Error> {
    Ok(Option::<Vec<T>>::deserialize(d)?.unwrap_or_default())
}

// ---- Backups (administrators only) ----

/// `GET /api/backup-dashboard`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct BackupDashboard {
    pub policies: i64,
    pub enabled_policies: i64,
    pub servers: i64,
    pub repositories: i64,
    pub snapshots: i64,
    pub stored_bytes: i64,
    #[serde(deserialize_with = "list")]
    pub trend: Vec<BackupTrendDay>,
    #[serde(deserialize_with = "list")]
    pub recent: Vec<BackupRecentRun>,
    #[serde(deserialize_with = "list")]
    pub attention: Vec<BackupAttention>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct BackupTrendDay {
    pub day: String,
    pub succeeded: i64,
    pub partial: i64,
    pub failed: i64,
    pub bytes_added: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct BackupRecentRun {
    pub id: String,
    pub policy_id: String,
    pub policy_name: String,
    pub server: String,
    pub trigger: String,
    pub status: String,
    pub error: String,
    pub started_at: String,
    pub finished_at: Option<String>,
    pub job_id: String,
    pub bytes_added: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct BackupAttention {
    pub policy_id: String,
    pub policy_name: String,
    pub server: String,
    pub reason: String,
    pub last_run: Option<String>,
}

/// `GET /api/backup-policies` items; `GET /api/backup-policies/{id}` adds
/// its last 50 runs. Sources, retention and destinations are edited in the
/// browser, so they are kept as raw JSON.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct BackupPolicy {
    pub id: String,
    pub name: String,
    pub environment_id: String,
    pub server: String,
    pub enabled: bool,
    pub schedule: String,
    pub timezone: String,
    pub next_run: Option<String>,
    pub last_run: Option<serde_json::Value>,
    pub sources: serde_json::Value,
    pub retention: serde_json::Value,
    #[serde(deserialize_with = "list")]
    pub runs: Vec<BackupRun>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct BackupRun {
    pub id: String,
    pub job_id: String,
    pub trigger: String,
    pub status: String,
    pub error: String,
    pub started_at: String,
    pub finished_at: Option<String>,
}

/// `GET /api/backup-snapshots`: one page, with a cursor for the next.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct SnapshotPage {
    #[serde(deserialize_with = "list")]
    pub items: Vec<Snapshot>,
    pub next_cursor: String,
    #[serde(deserialize_with = "list")]
    pub hosts: Vec<String>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Snapshot {
    pub id: String,
    pub snapshot: String,
    pub repository_id: String,
    pub repository_name: String,
    pub time: String,
    pub host: String,
    #[serde(deserialize_with = "list")]
    pub paths: Vec<String>,
    #[serde(deserialize_with = "list")]
    pub tags: Vec<String>,
    pub bytes: i64,
    pub files: i64,
    pub added: i64,
    pub policy_id: String,
    pub policy_name: String,
    pub job_id: String,
    pub provenance: String,
    pub last_test: Option<LastTest>,
    pub hold: Option<SnapshotHold>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct LastTest {
    pub status: String,
    pub at: String,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct SnapshotHold {
    pub reason: String,
    pub by: String,
    pub expires_at: Option<String>,
}

/// `POST /api/backup-restores/plan`: the server's plan. Running it sends
/// back `digest` and `confirm`, so nothing changes that was not reviewed.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct RestorePlan {
    pub id: String,
    pub snapshot_id: String,
    pub snapshot: String,
    pub server: String,
    /// False when restoring onto a different server than made the snapshot.
    pub origin: bool,
    pub destination: String,
    pub target: String,
    #[serde(deserialize_with = "list")]
    pub paths: Vec<String>,
    pub overwrite: String,
    pub plan: PlanCounts,
    #[serde(deserialize_with = "list")]
    pub sources: Vec<PlanSource>,
    pub digest: String,
    /// What the person types back to run it; empty when nothing is asked.
    pub confirm: String,
    pub status: String,
    pub job_id: String,
    pub expires_at: Option<String>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct PlanCounts {
    pub restored: i64,
    pub updated: i64,
    pub unchanged: i64,
    pub bytes: i64,
    pub truncated: bool,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct PlanSource {
    pub path: String,
    /// planned, or skipped with a reason (a running container uses it).
    pub status: String,
    pub reason: String,
    pub files: i64,
    pub bytes: i64,
}

/// `GET /api/backup-restore-tests` (a bare array).
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct RestoreTest {
    pub id: String,
    pub snapshot: String,
    pub policy: String,
    pub server: String,
    pub job_id: String,
    pub trigger: String,
    pub status: String,
    pub files: i64,
    pub verified: i64,
    pub verified_bytes: i64,
    pub problem_count: i64,
    pub error: String,
    pub seconds: f64,
    pub started_at: String,
    pub finished_at: Option<String>,
}

// ---- Status: status pages, their incidents and maintenance ----

/// `GET /api/uptime/pages`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct StatusPage {
    pub id: String,
    pub name: String,
    pub slug: String,
    pub title: String,
    pub description: String,
    pub published: bool,
    pub monitor_count: i64,
    pub updated_at: String,
}

/// `GET /api/uptime/incidents`: an incident posted on status pages.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct StatusIncident {
    pub id: String,
    pub title: String,
    pub style: String,
    /// investigating, identified, monitoring or resolved.
    pub state: String,
    pub pinned: bool,
    #[serde(deserialize_with = "list")]
    pub page_ids: Vec<String>,
    #[serde(deserialize_with = "list")]
    pub monitor_ids: Vec<String>,
    pub started_at: String,
    pub resolved_at: Option<String>,
    #[serde(deserialize_with = "list")]
    pub updates: Vec<StatusUpdate>,
    /// Sent back on PUT, which is how an update is posted.
    pub version: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct StatusUpdate {
    pub id: i64,
    pub state: String,
    pub body: String,
    pub at: String,
    pub author: String,
}

/// `GET /api/uptime/maintenance`: a window, with whether it is on now.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct MaintenanceWindow {
    pub id: String,
    pub title: String,
    pub description: String,
    pub strategy: String,
    pub active: bool,
    pub timezone: String,
    pub starts: Option<String>,
    pub ends: Option<String>,
    pub start_time: String,
    pub end_time: String,
    #[serde(deserialize_with = "list")]
    pub weekdays: Vec<i64>,
    pub cron: String,
    pub duration_minutes: i64,
    #[serde(deserialize_with = "list")]
    pub monitor_ids: Vec<String>,
    pub on: bool,
    pub from: Option<String>,
    pub to: Option<String>,
}

// ---- Incidents and on-call ----

/// `GET /api/incidents`: a page of incidents; `next` is the cursor.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct IncidentPage {
    #[serde(deserialize_with = "list")]
    pub items: Vec<Incident>,
    pub next: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Incident {
    pub id: String,
    pub number: i64,
    pub title: String,
    pub summary: String,
    /// 1 is the most severe (SEV1).
    pub severity: i64,
    pub urgency: String,
    pub state: String,
    pub source: String,
    pub escalation_policy_id: String,
    pub escalation_policy: String,
    /// maintenance or rule when nobody is paged for it.
    pub suppressed: String,
    pub resolve_reason: String,
    #[serde(deserialize_with = "list")]
    pub runbooks: Vec<Runbook>,
    pub escalation_step: i64,
    pub next_escalation_at: Option<String>,
    pub signal_count: i64,
    pub triggered_at: String,
    pub acknowledged_at: Option<String>,
    pub mitigated_at: Option<String>,
    pub resolved_at: Option<String>,
    pub acknowledged_by: String,
    pub resolved_by: String,
    pub commander: String,
    pub version: i64,
    #[serde(deserialize_with = "list")]
    pub resources: Vec<IncidentResource>,
    #[serde(deserialize_with = "list")]
    pub responders: Vec<Responder>,
    /// What the signed-in person may do: acknowledge, resolve, edit, note…
    #[serde(deserialize_with = "list")]
    pub can: Vec<String>,
    pub pages: Option<PagesSummary>,
}

impl Incident {
    pub fn may(&self, action: &str) -> bool {
        self.can.iter().any(|c| c == action)
    }
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct IncidentResource {
    pub kind: String,
    pub id: String,
    pub name: String,
    pub environment_id: String,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Responder {
    pub user_id: String,
    pub username: String,
    pub role: String,
    pub acknowledged_at: Option<String>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct PagesSummary {
    pub sent: i64,
    pub pending: i64,
    pub failed: i64,
}

/// A runbook linked to an incident's resources.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Runbook {
    pub id: String,
    pub title: String,
    pub kind: String,
    pub url: String,
}

/// `GET /api/incidents/{id}/pages`: each page sent, or still to send.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct PageDelivery {
    pub id: i64,
    pub username: String,
    pub alerter: String,
    pub kind: String,
    pub provider: String,
    pub event: String,
    pub step: i64,
    pub round: i64,
    pub state: String,
    pub attempts: i64,
    pub error: String,
    pub due: String,
    pub sent_at: Option<String>,
}

/// `GET /api/incidents/{id}/review`: the post-incident review, in Markdown
/// sections.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Review {
    pub state: String,
    pub owner: String,
    pub due_at: Option<String>,
    pub sections: std::collections::BTreeMap<String, String>,
    pub published_at: Option<String>,
}

/// `GET /api/incidents/{id}/timeline`: newest first; `before` pages on.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Timeline {
    #[serde(deserialize_with = "list")]
    pub items: Vec<TimelineItem>,
    pub before: String,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct TimelineItem {
    pub at: String,
    pub source: String,
    pub kind: String,
    pub title: String,
    pub actor: String,
    pub outcome: String,
    pub event: Option<TimelineEvent>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct TimelineEvent {
    pub kind: String,
    pub actor_name: String,
    pub body: String,
}

/// `GET /api/oncall/now?policy=`: who each escalation step pages now.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct OnCallNow {
    #[serde(deserialize_with = "list")]
    pub steps: Vec<NowStep>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct NowStep {
    pub position: i64,
    pub delay_minutes: i64,
    #[serde(deserialize_with = "list")]
    pub people: Vec<OnCallPerson>,
    #[serde(deserialize_with = "list")]
    pub problems: Vec<String>,
}

/// `GET /api/oncall/schedules/{id}/shifts`: `final` is who is on call.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct ShiftPage {
    #[serde(rename = "final", deserialize_with = "list")]
    pub shifts: Vec<Shift>,
}

/// `GET /api/me/oncall`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct MyOnCall {
    #[serde(deserialize_with = "list")]
    pub shifts: Vec<Shift>,
    #[serde(deserialize_with = "list")]
    pub incidents: Vec<Incident>,
    #[serde(deserialize_with = "list")]
    pub action_items: Vec<ActionItem>,
    pub on_call_now: bool,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Shift {
    pub layer: String,
    pub user_id: String,
    pub name: String,
    pub starts: String,
    pub ends: String,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct ActionItem {
    pub id: String,
    pub incident_id: String,
    pub number: i64,
    pub title: String,
    pub owner: String,
    pub due_on: String,
    pub state: String,
    pub priority: String,
    pub created_at: String,
}

/// `GET /api/oncall/schedules`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct OnCallSchedule {
    pub id: String,
    pub name: String,
    pub description: String,
    pub timezone: String,
    pub team: String,
    pub on_call: Option<OnCallPerson>,
    pub next: Option<Shift>,
    #[serde(deserialize_with = "list")]
    pub warnings: Vec<String>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct OnCallPerson {
    pub id: String,
    pub name: String,
    pub until: Option<String>,
}

/// `GET /api/oncall/schedules/{id}/overrides`: someone covering a shift.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct ScheduleOverride {
    pub id: String,
    pub user_id: String,
    pub username: String,
    pub starts: String,
    pub ends: String,
    pub replaces: String,
    pub reason: String,
}

/// `GET /api/escalation-policies`. Targets are shown as names only.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct EscalationPolicy {
    pub id: String,
    pub name: String,
    pub description: String,
    pub team: String,
    pub repeats: i64,
    pub ack_timeout_minutes: i64,
    #[serde(deserialize_with = "list")]
    pub steps: Vec<EscalationStep>,
    #[serde(deserialize_with = "list")]
    pub warnings: Vec<String>,
    /// "admins" or "none": what happens when nobody acknowledges.
    pub fallback: String,
    /// Who each step pages right now (on the single read):
    /// `[{position, delayMinutes, people: [{id, name, schedule}]}]`.
    pub now: serde_json::Value,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct EscalationStep {
    pub position: i64,
    pub delay_minutes: i64,
    pub targets: serde_json::Value,
}

// ---- Change Calendar ----

/// `GET /api/changes/calendar` (at most 92 days at a time).
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct ChangeCalendar {
    pub from: String,
    pub to: String,
    #[serde(deserialize_with = "list")]
    pub events: Vec<ChangeEvent>,
    #[serde(deserialize_with = "list")]
    pub planned: Vec<PlannedChange>,
    #[serde(deserialize_with = "list")]
    pub freezes: Vec<FreezeBand>,
    #[serde(deserialize_with = "list")]
    pub requests: Vec<ChangeRequest>,
    pub truncated: bool,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct ChangeEvent {
    pub id: String,
    pub at: String,
    pub kind: String,
    pub class: String,
    pub label: String,
    #[serde(deserialize_with = "list")]
    pub servers: Vec<String>,
    #[serde(deserialize_with = "list")]
    pub stacks: Vec<String>,
    pub actor: String,
    pub origin: String,
    pub decision: String,
    pub job_id: String,
    pub state: String,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct PlannedChange {
    pub id: String,
    pub source: String,
    pub class: String,
    pub kind: String,
    pub label: String,
    pub at: String,
    pub until: Option<String>,
    #[serde(deserialize_with = "list")]
    pub servers: Vec<String>,
    #[serde(deserialize_with = "list")]
    pub stacks: Vec<String>,
    pub automatic: bool,
    pub link: String,
    pub conflict: String,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct FreezeBand {
    pub freeze_id: String,
    pub title: String,
    /// block, approval or warn.
    pub mode: String,
    pub from: String,
    pub to: String,
}

/// `GET /api/changes/freezes`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Freeze {
    pub id: String,
    pub title: String,
    pub description: String,
    pub mode: String,
    pub enabled: bool,
    pub on: bool,
    pub archived_at: Option<String>,
    pub scope: serde_json::Value,
    pub schedule: serde_json::Value,
}

/// `GET /api/changes/requests`. Approved or rejected on Approvals.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct ChangeRequest {
    pub id: String,
    pub number: i64,
    #[serde(deserialize_with = "list")]
    pub freezes: Vec<String>,
    pub approval_id: String,
    pub kind: String,
    pub resource: String,
    pub label: String,
    pub class: String,
    pub requested_by: String,
    pub reason: String,
    pub state: String,
    pub responder: String,
    pub pass_until: Option<String>,
    pub created_at: String,
    pub resolved_at: Option<String>,
}

/// `GET /api/changes/overrides`: break-glass overrides.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct ChangeOverride {
    pub id: String,
    pub number: i64,
    #[serde(deserialize_with = "list")]
    pub freezes: Vec<String>,
    pub reason: String,
    pub actor: String,
    pub starts_at: String,
    pub ends_at: String,
    pub revoked_at: Option<String>,
    pub active: bool,
    pub changes: i64,
}

// ---- Approvals ----

/// `GET /api/approvals`. Template deploys awaiting approval are separate:
/// `GET /api/templates/deployments?state=pending` (administrators).
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Approval {
    pub id: String,
    pub kind: String,
    pub run_id: String,
    pub source_name: String,
    pub title: String,
    pub description: String,
    /// The approver's form, as the web app renders it.
    pub form: serde_json::Value,
    pub require_auth: bool,
    pub disallow_self: bool,
    pub started_by: String,
    pub state: String,
    pub message: String,
    pub responder: String,
    pub created_at: String,
    pub expires_at: String,
    pub resolved_at: Option<String>,
    pub can_respond: bool,
    pub why: String,
}

impl Approval {
    /// Change and plugin approvals ask for Confirm It's You.
    pub fn needs_step_up(&self) -> bool {
        self.require_auth || matches!(self.kind.as_str(), "change" | "plugin")
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_the_backup_dashboard_with_null_lists() {
        let d: BackupDashboard = serde_json::from_str(
            r#"{"policies":9,"enabledPolicies":8,"trend":null,"recent":[{"id":"r1","policyName":"gitlab","status":"failed",
            "startedAt":"t","finishedAt":null,"bytesAdded":12}],"attention":[{"policyName":"media","reason":"overdue","lastRun":null}]}"#,
        )
        .unwrap();
        assert_eq!((d.policies, d.trend.len(), d.recent[0].bytes_added), (9, 0, 12));
        assert_eq!(d.attention[0].reason, "overdue");
    }

    #[test]
    fn reads_snapshots_and_holds() {
        let p: SnapshotPage = serde_json::from_str(
            r#"{"items":[{"id":"s1","snapshot":"a41f9c02","time":"t","paths":null,"bytes":212,"lastTest":{"status":"passed","at":"t"},
            "hold":{"reason":"audit","by":"kyle"}}],"nextCursor":"c2","hosts":["docker-02"],"detached":0}"#,
        )
        .unwrap();
        let s = &p.items[0];
        assert_eq!((s.last_test.as_ref().unwrap().status.as_str(), s.hold.as_ref().unwrap().by.as_str()), ("passed", "kyle"));
        assert_eq!(p.next_cursor, "c2");
    }

    #[test]
    fn reads_an_incident_and_what_i_may_do() {
        let p: IncidentPage = serde_json::from_str(
            r#"{"items":[{"id":"i1","number":142,"title":"GitLab is down","severity":2,"state":"triggered","nextEscalationAt":"t",
            "acknowledgedAt":null,"resources":[{"kind":"server","id":"e1","name":"docker-01"}],"responders":null,
            "can":["acknowledge","note"],"pages":{"sent":2,"pending":0,"failed":0}}],"next":0}"#,
        )
        .unwrap();
        let i = &p.items[0];
        assert!(i.may("acknowledge") && !i.may("resolve"));
        assert_eq!((i.severity, i.responders.len(), i.pages.as_ref().unwrap().sent), (2, 0, 2));
    }

    #[test]
    fn reads_my_on_call_and_status_incidents() {
        let m: MyOnCall = serde_json::from_str(
            r#"{"shifts":[{"layer":"Weekly","userId":"u1","name":"kyle","starts":"a","ends":"b"}],"incidents":[],"actionItems":null,"onCallNow":true}"#,
        )
        .unwrap();
        assert!(m.on_call_now && m.shifts.len() == 1 && m.action_items.is_empty());
        let s: Vec<StatusIncident> = serde_json::from_str(
            r#"[{"id":"x","title":"GitLab","state":"identified","updates":[{"id":2,"state":"identified","body":"disk","at":"t","author":"kyle"}],"version":3}]"#,
        )
        .unwrap();
        assert_eq!((s[0].updates[0].id, s[0].version), (2, 3));
    }

    #[test]
    fn reads_the_change_calendar_and_approvals() {
        let c: ChangeCalendar = serde_json::from_str(
            r#"{"from":"a","to":"b","events":null,"planned":[{"id":"p","label":"Proxmox 9.1","at":"t","until":null,"conflict":"freeze"}],
            "freezes":[{"freezeId":"f","title":"Weekend","mode":"block","from":"a","to":"b"}],"bands":[],"requests":[],"overrides":[],"truncated":false}"#,
        )
        .unwrap();
        assert_eq!((c.planned[0].conflict.as_str(), c.freezes[0].mode.as_str()), ("freeze", "block"));
        let a: Vec<Approval> = serde_json::from_str(
            r#"[{"id":"a1","kind":"change","title":"Restart docker-01","form":[{"name":"hours"}],"requireAuth":false,
            "canRespond":true,"createdAt":"t","expiresAt":"t","resolvedAt":null,"urls":{"page":"/approve/x"}}]"#,
        )
        .unwrap();
        assert!(a[0].needs_step_up() && a[0].can_respond);
    }
}
