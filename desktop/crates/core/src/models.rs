//! The few API shapes the app reads, with only the fields it uses.
//!
//! The Rust client's generated models (its `models` feature, over 3,000
//! structs) need more memory to compile than the CI runners have, so the
//! app keeps these by hand. Unknown fields are ignored and missing ones take
//! their defaults, so newer servers keep working.

use serde::Deserialize;

/// `GET /api/auth/status`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct AuthStatus {
    pub api_level: i64,
    pub setup_required: bool,
    pub desktop: serde_json::Map<String, serde_json::Value>,
}

/// `POST /api/auth/desktop/token`.
#[derive(Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct DesktopSession {
    pub token: String,
    pub cookie: String,
    pub expires_at: String,
    pub user: SessionUser,
}

/// Keeps the token out of logs.
impl std::fmt::Debug for DesktopSession {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("DesktopSession").field("expires_at", &self.expires_at).field("user", &self.user).finish_non_exhaustive()
    }
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct SessionUser {
    pub id: String,
    pub role: String,
    pub username: String,
}

/// An item of `GET /api/environments`: a server WeManageIt manages.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Environment {
    pub id: String,
    pub name: String,
    pub endpoint: String,
    pub kind: String,
    pub tags: Option<Vec<String>>,
    pub connection: Option<EnvironmentConnection>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct EnvironmentConnection {
    pub asleep: bool,
    pub last_seen: String,
    pub mode: String,
}

/// An execution: `GET /api/jobs` (as a [`JobPage`]) and `GET /api/jobs/{id}`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Job {
    pub id: String,
    pub kind: String,
    pub label: String,
    pub resource: String,
    pub actor: String,
    pub state: String,
    pub created_at: String,
    pub started_at: Option<String>,
    pub finished_at: Option<String>,
    pub cancel_requested: bool,
    /// Bounded; may contain workload secrets, so it is shown, never logged.
    pub output: String,
}

impl Job {
    /// Whether the job can still change.
    pub fn is_active(&self) -> bool {
        matches!(self.state.as_str(), "pending" | "running" | "standby")
    }
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct JobPage {
    pub items: Vec<Job>,
    pub next_cursor: i64,
}

/// An item of `GET /api/alerts`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Alert {
    pub id: i64,
    pub level: String,
    pub title: String,
    pub message: String,
    pub environment: String,
    pub environment_id: String,
    pub resource_kind: String,
    pub resource_id: String,
    pub resource_name: String,
    pub started_at: String,
    pub resolved_at: Option<String>,
}

/// `GET /api/notifications`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Inbox {
    pub items: Option<Vec<InboxItem>>,
    pub unread: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct InboxItem {
    pub id: i64,
    pub alert_id: i64,
    pub event: String,
    pub level: String,
    pub title: String,
    pub message: String,
    pub environment: String,
    pub created_at: String,
    pub read_at: Option<String>,
}

/// A terminal: `GET /api/terminals` and `POST /api/terminals`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct TerminalSession {
    pub id: String,
    pub name: String,
    pub target: String,
    pub container: String,
    pub environment: String,
    pub environment_id: String,
    pub owner: String,
    pub shell: String,
    pub state: String,
    pub created_at: String,
    pub last_activity: String,
    pub attached: i64,
    pub exit_code: Option<i64>,
}

/// `POST /api/me/step-up`: how this person can confirm it is them.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct StepUpOptions {
    pub challenge: String,
    pub totp: bool,
    pub passkey: bool,
    pub password: bool,
}

/// `POST /api/me/step-up/finish` and `/api/auth/desktop/step-up/finish`:
/// the proof for the operation (send it as `X-WMI-Step-Up`). The session
/// token rotates through Set-Cookie, which the client follows.
#[derive(Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct StepUpResult {
    pub proof: String,
}

impl std::fmt::Debug for StepUpResult {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("StepUpResult").field("proof", &"…").finish()
    }
}

/// `POST /api/auth/desktop/step-up`: the page to open in the browser.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct DesktopHandoff {
    pub path: String,
}

/// `GET /api/environments/{id}/containers/{container}/logs`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Logs {
    pub logs: String,
    pub lines: i64,
    pub limited: bool,
}

/// A container from `GET /api/environments/{id}/containers/page`, which
/// passes the engine's list entry through.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct ContainerPage {
    pub items: Vec<ContainerItem>,
    pub total: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "PascalCase")]
pub struct ContainerItem {
    pub id: String,
    pub names: Vec<String>,
    pub image: String,
    pub state: String,
    pub status: String,
    pub labels: std::collections::BTreeMap<String, String>,
}

impl ContainerItem {
    /// The name without Docker's leading slash.
    pub fn name(&self) -> String {
        self.names.first().map(|n| n.trim_start_matches('/').to_string()).unwrap_or_else(|| self.id.chars().take(12).collect())
    }

    /// Its Compose project, when it has one.
    pub fn stack(&self) -> &str {
        self.labels.get("com.docker.compose.project").map(String::as_str).unwrap_or("")
    }
}

/// An item of `GET /api/environments/{id}/images`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct LocalImage {
    pub id: String,
    pub tags: Option<Vec<String>>,
    pub size: i64,
    pub created: String,
    /// Containers using it.
    pub containers: i64,
    pub dangling: bool,
}

/// An item of `GET /api/environments/{id}/networks`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct DockerNetwork {
    pub id: String,
    pub name: String,
    pub driver: String,
    pub scope: String,
    pub internal: bool,
    /// bridge, host and none, which Docker makes itself.
    pub predefined: bool,
    pub created: String,
    pub subnets: Option<Vec<NetworkSubnet>>,
    pub containers: Option<Vec<Attached>>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct NetworkSubnet {
    pub subnet: String,
    pub gateway: String,
}

/// A container on a network or using a volume.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Attached {
    pub id: String,
    pub name: String,
}

/// An item of `GET /api/environments/{id}/volumes`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct DockerVolume {
    pub name: String,
    pub driver: String,
    pub scope: String,
    pub mountpoint: String,
    pub created: String,
    /// Bytes, or -1 when the engine does not know.
    pub size: i64,
    pub anonymous: bool,
    pub containers: Option<Vec<Attached>>,
}

/// An item of `GET /api/stacks`: a saved Compose stack.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Stack {
    pub id: String,
    pub name: String,
    pub environment_id: String,
    pub updated: String,
    /// The Compose file. Administrators see it on the web too.
    pub definition: String,
}

/// An item of `GET /api/stacks/status`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct StackStatus {
    pub id: String,
    /// running, partial, stopped or unknown.
    pub state: String,
    pub health: String,
    pub running: i64,
    pub containers: i64,
    pub last_deploy: Option<StackDeploy>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct StackDeploy {
    pub state: String,
    pub finished: String,
}

/// `GET /api/summary`: the dashboard's counts. Administrators also get
/// executions and backups.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Summary {
    pub alerts: SummaryAlerts,
    pub servers: SummaryServers,
    pub environments: SummaryEnvironments,
    pub executions: Option<SummaryExecutions>,
    pub image_updates: SummaryImageUpdates,
    pub backups: Option<SummaryBackups>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct SummaryAlerts {
    pub open: i64,
    pub critical: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct SummaryServers {
    pub total: i64,
    pub online: i64,
    pub offline: i64,
    pub asleep: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct SummaryEnvironments {
    pub total: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct SummaryExecutions {
    pub running: i64,
    pub queued: i64,
    pub failed: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct SummaryImageUpdates {
    pub containers: i64,
    pub images: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct SummaryBackups {
    pub policies: i64,
    pub attention: i64,
    pub failing: i64,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_what_the_server_sends() {
        let status: AuthStatus = serde_json::from_str(r#"{"apiLevel":1,"desktop":{"minVersion":"0.1.0"},"providers":[]}"#).unwrap();
        assert_eq!(status.api_level, 1);
        assert_eq!(status.desktop["minVersion"], "0.1.0");

        let env: Environment = serde_json::from_str(
            r#"{"id":"e1","name":"web-01","endpoint":"tcp://x","kind":"docker","hasTLS":true,"connection":{"mode":"agent","lastSeen":"t","asleep":false}}"#,
        )
        .unwrap();
        assert_eq!(env.connection.unwrap().last_seen, "t");
        assert_eq!(env.tags, None);

        let s: DesktopSession =
            serde_json::from_str(r#"{"token":"secret-token","cookie":"wmi_session","user":{"id":"u1","username":"kim","role":"admin"}}"#).unwrap();
        assert_eq!(s.user.username, "kim");
        assert!(!format!("{s:?}").contains("secret-token"));
    }
}

#[cfg(test)]
mod phase1_tests {
    use super::*;

    #[test]
    fn reads_containers_jobs_and_the_inbox() {
        let page: ContainerPage = serde_json::from_str(
            r#"{"items":[{"Id":"a3f91c2e7b10ffff","Names":["/authentik-server"],"Image":"ghcr.io/goauthentik/server","State":"running","Status":"Up 6 days","Labels":{"com.docker.compose.project":"authentik"}}],"total":1,"offset":0,"limit":50,"states":{"running":1}}"#,
        )
        .unwrap();
        let c = &page.items[0];
        assert_eq!((c.name().as_str(), c.stack(), c.state.as_str()), ("authentik-server", "authentik", "running"));

        let jobs: JobPage =
            serde_json::from_str(r#"{"items":[{"id":"j1","kind":"stack.deploy","label":"Redeploy","state":"running","createdAt":"t"}],"nextCursor":0}"#)
                .unwrap();
        assert!(jobs.items[0].is_active());

        let inbox: Inbox = serde_json::from_str(r#"{"items":[{"id":3,"alertId":9,"title":"x","readAt":null}],"unread":1}"#).unwrap();
        assert_eq!(inbox.items.unwrap()[0].alert_id, 9);
    }
}
