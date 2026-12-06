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
    /// The edition Core runs (docs/EDITIONS.md): its ID, product name,
    /// family and the modules it serves. Empty from servers that predate
    /// editions, which run everything.
    pub edition: String,
    pub product: String,
    pub family: String,
    pub modules: Vec<String>,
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
    #[serde(rename = "hasTLS")]
    pub has_tls: bool,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct EnvironmentConnection {
    pub asleep: bool,
    pub last_seen: String,
    pub mode: String,
    pub checkin_seconds: i64,
}

/// `GET /api/environments/{id}/health`: the engine's answer.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct EngineHealth {
    pub name: String,
    pub version: String,
    pub engine: String,
    pub api_version: String,
    pub os: String,
    pub cpus: i64,
    pub memory: i64,
    pub containers: i64,
    pub running: i64,
}

/// `GET /api/monitoring/history`: usage in buckets, per Server.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct MetricHistory {
    pub range: String,
    pub bucket_seconds: i64,
    pub series: Vec<MetricSeries>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct MetricSeries {
    pub environment_id: String,
    pub points: Vec<MetricPoint>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct MetricPoint {
    pub at: String,
    pub cpu: f64,
    pub memory: f64,
    pub disk: Option<f64>,
}

/// `POST /api/changes/check`: whether a freeze window holds a change.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct ChangeDecision {
    /// allow, warn, approval or block.
    pub outcome: String,
    pub reason: String,
    pub until: Option<String>,
}

/// `GET /api/inventory/assets/{id}/relationships`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Relationships {
    pub asset: String,
    pub nodes: Vec<GraphNode>,
    pub edges: Vec<GraphEdge>,
    pub truncated: bool,
}

/// `GET /api/stacks/{id}/source`: where a Stack's Compose files come from.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct StackSource {
    /// editor, host or git.
    pub mode: String,
    pub version: i64,
    pub updated: String,
    pub files: Vec<String>,
    pub host_files: Vec<String>,
    pub owner: Option<SourceOwner>,
    pub git: Option<SourceGit>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct SourceOwner {
    /// sync or repository.
    pub kind: String,
    pub id: String,
    pub name: String,
    pub repository: String,
    pub branch: String,
    pub path: String,
    pub applied_commit: String,
    pub applied_at: String,
    pub git_only: bool,
    pub drift: bool,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct SourceGit {
    pub repository: String,
    pub branch: String,
    pub pinned: String,
    pub run_directory: String,
    pub deployed: String,
    pub latest: String,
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
    /// "teleport" for a Teleport terminal, where login is its login.
    pub via: String,
    /// An SSH Login's (or Teleport's) Unix user.
    pub login: String,
    /// A Teleport terminal's identity: user or wemanageit.
    #[serde(rename = "as")]
    pub as_identity: String,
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
    // Azure Containers sends its logs as content.
    #[serde(alias = "content")]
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
    /// How many containers are in each state (running, exited and so on).
    pub states: std::collections::BTreeMap<String, i64>,
}

/// `GET /api/infrastructure/overview`: servers with their latest usage,
/// what needs attention, and counts.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct InfraOverview {
    /// When Core made it, and how often it samples usage while someone looks.
    pub generated_at: String,
    pub live_seconds: i64,
    pub counts: InfraCounts,
    pub servers: Vec<InfraServer>,
    pub items: Vec<InfraItem>,
    /// Sources that could not be read.
    pub unavailable: Vec<String>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct InfraCounts {
    pub servers: i64,
    pub online: i64,
    pub offline: i64,
    pub image_updates: i64,
    pub firing: i64,
    pub critical: i64,
    pub warnings: i64,
    pub failed_deployments: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct InfraServer {
    pub environment_id: String,
    pub name: String,
    pub tags: Vec<String>,
    pub kind: String,
    /// Whether it reports host metrics (an agent-managed Server).
    pub supported: bool,
    pub latest: Option<UsageSample>,
    pub last_error: String,
    pub thresholds: Thresholds,
    /// Its threshold alerts that are firing.
    pub alerts: Vec<UsageAlert>,
    pub agent: Option<AgentState>,
}

/// A firing threshold alert of a Server.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct UsageAlert {
    pub resource: String,
    /// warning or critical.
    pub level: String,
}

/// How a Server's agent is reporting.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct AgentState {
    pub online: bool,
    pub last_seen: String,
    pub mode: String,
    pub approved: bool,
    pub revoked: bool,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct UsageSample {
    /// When it was taken.
    pub at: String,
    /// Percent of all cores.
    pub cpu: f64,
    pub memory_used: i64,
    pub memory_total: i64,
    pub disk_used: i64,
    pub disk_total: i64,
    pub disks: Vec<DiskUsage>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct DiskUsage {
    pub mount: String,
    pub fs_type: String,
    pub total: i64,
    pub used: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Thresholds {
    pub cpu_warning: f64,
    pub cpu_critical: f64,
    pub memory_warning: f64,
    pub memory_critical: f64,
    pub disk_warning: f64,
    pub disk_critical: f64,
}

/// Something that needs attention: an alert, a threshold breach, an
/// offline agent, waiting image updates or a failed deployment.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct InfraItem {
    pub id: String,
    /// alert, threshold, agent, image-updates or deployment.
    pub source: String,
    pub category: String,
    /// critical, warning or info.
    pub level: String,
    pub title: String,
    pub detail: String,
    pub environment_id: String,
    pub environment: String,
    pub resource_kind: String,
    pub resource_id: String,
    pub resource_name: String,
    /// The web app's page that handles it.
    pub page: String,
    pub job_id: Option<String>,
    /// The incident it opened, if any.
    pub incident: Option<InfraIncident>,
    pub at: String,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct InfraIncident {
    pub number: i64,
    pub title: String,
    pub state: String,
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
    /// When it was created (Unix seconds).
    pub created: i64,
    pub ports: Vec<ContainerPort>,
    /// What manages it (a Stack, a policy…): such a container is not
    /// picked for bulk removal, as the web's.
    pub managed_by: Option<ContainerManager>,
    /// Another tool (Komodo, Portainer, Coolify) whose labels it carries;
    /// it is managed here, with a warning.
    pub origin: Option<ContainerOrigin>,
}

/// The other tool a container came from, as Core reports it.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct ContainerOrigin {
    pub tool: String,
    /// Its Compose project when that is not a Stack yet.
    pub project: String,
    pub warning: String,
}

/// What manages a container, as Core reports it.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct ContainerManager {
    pub kind: String,
    pub name: String,
    pub reason: String,
}

/// A port of a container; published when `public_port` is set.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "PascalCase")]
pub struct ContainerPort {
    pub public_port: i64,
    pub private_port: i64,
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
    pub attachable: bool,
    pub ipv6: bool,
    /// bridge, host and none, which Docker makes itself.
    pub predefined: bool,
    pub created: String,
    pub subnets: Option<Vec<NetworkSubnet>>,
    pub containers: Option<Vec<Attached>>,
    pub options: Option<std::collections::BTreeMap<String, String>>,
    pub labels: Option<std::collections::BTreeMap<String, String>>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct NetworkSubnet {
    pub subnet: String,
    pub gateway: String,
    #[serde(rename = "ipRange")]
    pub ip_range: String,
}

/// A container on a network or using a volume.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Attached {
    pub id: String,
    pub name: String,
    /// On a network: its addresses there.
    pub ipv4: String,
    pub ipv6: String,
    /// Using a volume: where it is mounted, how, and the container's state.
    pub target: String,
    #[serde(rename = "readOnly")]
    pub read_only: bool,
    pub state: String,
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
    pub options: Option<std::collections::BTreeMap<String, String>>,
    pub labels: Option<std::collections::BTreeMap<String, String>>,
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
    pub configuration: StackConfiguration,
    pub version: i64,
    /// The services the Compose file declares.
    pub services: Option<Vec<DeclaredService>>,
    /// The commit a Git Stack was last deployed at, and the latest fetched.
    pub git_commit: String,
    pub git_latest: String,
}

/// A stack's settings: where its Compose file comes from and its
/// environment. The environment holds secrets, so it is shown masked.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct StackConfiguration {
    /// editor (or empty), host or git.
    pub source: String,
    pub env_file: String,
    /// Variable name to Shared Value name.
    pub bindings: Option<std::collections::BTreeMap<String, String>>,
    pub ignored_services: Option<Vec<String>>,
    pub git: Option<StackGit>,
    /// A Stack of host files: the directory Compose and its commands run in.
    pub working_directory: String,
    /// Per action (deploy, update, pull, stop, down): Compose, or the
    /// Stack's own script (docs/STACKS.md#commands). Saves send them back.
    pub commands: Option<std::collections::BTreeMap<String, StackCommand>>,
}

impl StackConfiguration {
    /// The script an action runs instead of Compose, as Core picks it: a
    /// Script with a command line.
    pub fn script(&self, action: &str) -> Option<&StackCommand> {
        self.commands.as_ref()?.get(action).filter(|c| c.mode == "script" && !c.command.trim().is_empty())
    }
}

/// How one action of a Stack of host files runs: `compose` (or empty) or
/// `script`, a command run in the working directory without a shell.
#[derive(Debug, Clone, Default, PartialEq, Deserialize, serde::Serialize)]
#[serde(default, rename_all = "camelCase")]
pub struct StackCommand {
    pub mode: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub command: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub env: Option<std::collections::BTreeMap<String, String>>,
    #[serde(skip_serializing_if = "is_zero")]
    pub timeout_seconds: i64,
}

fn is_zero(n: &i64) -> bool {
    *n == 0
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct StackGit {
    pub branch: String,
    pub run_directory: String,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct DeclaredService {
    pub name: String,
    pub image: String,
    pub build: bool,
}

/// `GET /api/stacks/{id}/services`: the stack's running services.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct StackServices {
    pub services: Vec<StackService>,
    pub health: String,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct StackService {
    pub name: String,
    /// healthy, starting or unhealthy.
    pub state: String,
    pub ignored: bool,
    pub containers: Vec<ServiceContainer>,
}

/// A container as the Docker engine lists it.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct ServiceContainer {
    #[serde(rename = "Id")]
    pub id: String,
    #[serde(rename = "Names")]
    pub names: Vec<String>,
    #[serde(rename = "Image")]
    pub image: String,
    #[serde(rename = "State")]
    pub state: String,
    #[serde(rename = "Status")]
    pub status: String,
}

/// `GET /api/stacks/{id}/git`: only its deploy records are used here.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct StackGitInfo {
    pub deployments: Vec<DeployRecord>,
}

/// One deploy of a Git Stack. Its rendered configuration has every value
/// masked by the server.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct DeployRecord {
    pub id: i64,
    pub commit: String,
    pub branch: String,
    pub actor: String,
    pub deployed_at: String,
    pub config: String,
    pub rendered: bool,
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

/// `GET /api/attention`: what needs action, critical first, then newest.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Attention {
    pub items: Vec<AttentionItem>,
    /// Sources that could not be read.
    pub unavailable: Vec<String>,
    pub generated_at: String,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct AttentionItem {
    /// alert, approval, vulnerabilities, executions or certificates.
    pub source: String,
    pub id: String,
    /// critical or warning.
    pub level: String,
    pub title: String,
    pub detail: String,
    pub reason: String,
    /// The web app's page that handles it.
    pub page: String,
    pub environment_id: String,
    pub resource_kind: String,
    pub resource_id: String,
    pub resource_name: String,
    pub at: String,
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

#[cfg(test)]
mod stack_tests {
    use super::*;

    #[test]
    fn reads_a_stack_its_services_and_deploys() {
        let s: Stack = serde_json::from_str(
            r#"{"id":"s1","name":"authentik","environmentId":"e1","definition":"services: {}","version":18,"gitCommit":"4c1e9a2",
            "configuration":{"source":"git","envFile":"A=1","bindings":{"DB":"db_password"},"git":{"repositoryId":"r","branch":"main"}},
            "services":[{"name":"server","image":"ghcr.io/goauthentik/server"}]}"#,
        )
        .unwrap();
        assert_eq!((s.version, s.configuration.git.unwrap().branch.as_str()), (18, "main"));
        assert_eq!(s.configuration.bindings.unwrap()["DB"], "db_password");

        let sv: StackServices = serde_json::from_str(
            r#"{"services":[{"name":"server","state":"healthy","ignored":false,"containers":[{"Id":"c1","Names":["/x"],"Image":"img","State":"running","Status":"Up"}]}],"health":"healthy"}"#,
        )
        .unwrap();
        assert_eq!(sv.services[0].containers[0].state, "running");

        let g: StackGitInfo =
            serde_json::from_str(r#"{"deployments":[{"id":2,"commit":"4c1e9a2","branch":"main","actor":"kim","deployedAt":"t","rendered":true}]}"#).unwrap();
        assert_eq!(g.deployments[0].actor, "kim");
    }

    #[test]
    fn reads_a_stack_s_commands() {
        let s: Stack = serde_json::from_str(
            r#"{"id":"s2","configuration":{"source":"host","workingDirectory":"/opt/mailcow","commands":{
            "update":{"mode":"script","command":"./update.sh --force","env":{"A":"b"},"timeoutSeconds":900},
            "deploy":{"mode":"compose","command":"./deploy.sh"},"pull":{"mode":"script","command":"  "}}}}"#,
        )
        .unwrap();
        let c = &s.configuration;
        assert_eq!(c.working_directory, "/opt/mailcow");
        assert_eq!(c.script("update").map(|x| (x.command.as_str(), x.timeout_seconds)), Some(("./update.sh --force", 900)));
        assert!(c.script("deploy").is_none(), "Compose keeps its command for later but runs Compose");
        assert!(c.script("pull").is_none(), "a Script without a command is not run");
        let back = serde_json::to_value(&c.commands.as_ref().unwrap()["deploy"]).unwrap();
        assert_eq!(back, serde_json::json!({"mode": "compose", "command": "./deploy.sh"}));
    }
}

#[cfg(test)]
mod infra_tests {
    use super::*;

    #[test]
    fn reads_the_infrastructure_overview() {
        let o: InfraOverview = serde_json::from_str(
            r#"{"generatedAt":"t","liveSeconds":10,"counts":{"servers":12,"online":11,"offline":1,"critical":0,"warnings":2,"firing":0,"imageUpdates":7,"failedDeployments":0},
            "servers":[{"environmentId":"e1","name":"docker-01","tags":["production"],"supported":true,"kind":"docker","agent":null,
              "latest":{"at":"t","cpu":31.5,"memoryUsed":18200000000,"memoryTotal":32000000000,"diskUsed":1,"diskTotal":2,"disks":[]},
              "thresholds":{"cpuWarning":70,"cpuCritical":90,"memoryWarning":80,"memoryCritical":95,"diskWarning":80,"diskCritical":90},"alerts":[]}],
            "items":[{"id":"a1","source":"agent","category":"Server","level":"critical","title":"backup-01","detail":"Offline","environmentId":"e2",
              "environment":"backup-01","resourceKind":"server","resourceId":"e2","resourceName":"backup-01","page":"Servers","incident":null,"at":"t"}],"unavailable":[]}"#,
        )
        .unwrap();
        assert_eq!((o.counts.offline, o.counts.image_updates), (1, 7));
        assert_eq!(o.servers[0].latest.as_ref().unwrap().cpu, 31.5);
        assert_eq!(o.servers[0].thresholds.cpu_warning, 70.0);
        assert_eq!(o.items[0].resource_kind, "server");
        let page: ContainerPage = serde_json::from_str(r#"{"items":[],"total":9,"states":{"running":7,"exited":2}}"#).unwrap();
        assert_eq!(page.states["running"], 7);
    }
}

/// `GET /api/image-updates`: the latest check of every image containers
/// use. Only what the Images page shows is read.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct ImageUpdates {
    pub images: Vec<ImageUpdate>,
    pub settings: ImageUpdateSettings,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct ImageUpdateSettings {
    pub last_run: Option<String>,
}

/// One image reference on one server.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct ImageUpdate {
    pub environment_id: String,
    pub environment: String,
    pub image: String,
    /// current, available, local (built here) or error.
    pub state: String,
    pub remote_digest: String,
    pub message: String,
    pub containers: Vec<String>,
    /// Containers still running the old image.
    pub outdated: Vec<String>,
    /// What an update redeploys: containers (by name) and saved stacks.
    pub targets: Vec<UpdateTarget>,
    pub checked_at: String,
    pub available_since: Option<String>,
    pub pinning: Pinning,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct UpdateTarget {
    /// container or stack.
    pub kind: String,
    pub id: String,
    pub name: String,
}

/// How firmly a reference names what runs: digest, version, floating or
/// untagged, and why it is risky.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Pinning {
    pub kind: String,
    pub risk: String,
    /// The digest last seen, to pin a floating reference to.
    pub pinned: String,
}

#[cfg(test)]
mod update_tests {
    use super::*;

    #[test]
    fn reads_image_updates() {
        let u: ImageUpdates = serde_json::from_str(
            r#"{"settings":{"enabled":true,"intervalMinutes":360,"lastRun":"2026-11-17T10:00:00Z"},"risky":1,"policies":[],"events":[],"decisions":[],
            "images":[{"environmentId":"e1","environment":"docker-01","image":"postgres:17-alpine","state":"available","remoteDigest":"sha256:ab",
            "containers":["pg"],"outdated":["pg"],"targets":[{"kind":"stack","id":"s1","name":"gitlab"}],"checkedAt":"t","availableSince":null,
            "pinning":{"kind":"floating","risk":"moves with minor releases"}}]}"#,
        )
        .unwrap();
        assert_eq!(u.images[0].targets[0].name, "gitlab");
        assert_eq!(u.images[0].pinning.kind, "floating");
        assert_eq!(u.settings.last_run.as_deref(), Some("2026-11-17T10:00:00Z"));
    }
}

/// `GET /api/environments/{id}/host`: the engine host's details.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct HostDetails {
    pub hostname: String,
    pub operating_system: String,
    pub os_type: String,
    pub kernel: String,
    pub architecture: String,
    pub cpus: i64,
    pub memory: i64,
    pub engine: String,
    pub engine_version: String,
    pub api_version: String,
    pub storage_driver: String,
    pub logging_driver: String,
    pub cgroup_driver: String,
    pub cgroup_version: String,
    pub root_dir: String,
    pub default_runtime: String,
    pub runtimes: Vec<String>,
    pub security_options: Vec<String>,
    pub containers: i64,
    pub images: i64,
    pub management: HostManagement,
    pub status: Option<HostStatus>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct HostManagement {
    pub enabled: bool,
    pub available: bool,
    pub reason: String,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct HostStatus {
    pub uptime_seconds: i64,
    pub boot_time: String,
    pub running_kernel: String,
    pub reboot_required: bool,
    pub reboot_reasons: Vec<String>,
}

/// `GET /api/environments/{id}/host/disks`: a physical disk.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Disk {
    pub name: String,
    pub path: String,
    pub size_bytes: i64,
    pub model: String,
    pub vendor: String,
    pub serial: String,
    pub transport: String,
    pub rotational: bool,
    pub removable: bool,
}

/// `GET /api/inventory/assets`: one page of assets.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct AssetPage {
    pub items: Vec<AssetSummary>,
    pub total: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct NamedRef {
    pub id: String,
    pub name: String,
}

/// An inventory asset in a list.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct AssetSummary {
    pub id: String,
    pub key: String,
    pub kind: String,
    pub name: String,
    pub source: String,
    /// down, degraded, maintenance, ok or unknown.
    pub health: String,
    pub at_risk: bool,
    pub location: String,
    pub owner: Option<NamedRef>,
    pub project: Option<NamedRef>,
    pub effective_criticality: i64,
    pub stage: String,
    pub tags: Option<Vec<String>>,
}

/// `GET /api/inventory/assets/{id}`: only what the desktop shows.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct AssetDetail {
    #[serde(flatten)]
    pub summary: AssetSummary,
    pub attributes: AssetAttributes,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct AssetAttributes {
    pub lifecycle: String,
    pub manufacturer: String,
    pub model: String,
    pub serial: String,
    pub asset_tag: String,
    pub warranty_end: String,
    pub end_of_life: String,
    pub site: String,
    pub location: String,
    pub rack: String,
}

/// `GET /api/inventory/kinds`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct AssetKinds {
    pub kinds: Vec<AssetKind>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct AssetKind {
    pub kind: String,
    pub label: String,
    pub hardware: bool,
}

/// An item of an asset's timeline: a change, an alert or an incident.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct TimelineEntry {
    pub at: String,
    pub kind: String,
    pub title: String,
    pub level: String,
}

#[cfg(test)]
mod host_tests {
    use super::*;

    #[test]
    fn reads_hosts_and_the_inventory() {
        let h: HostDetails = serde_json::from_str(
            r#"{"hostname":"docker-01","operatingSystem":"Debian GNU/Linux 13 (trixie)","kernel":"6.12.48","cpus":16,"memory":34359738368,
            "engine":"Docker","engineVersion":"28.3.2","runtimes":["runc"],"management":{"enabled":true,"available":true,"reason":""},
            "status":{"uptimeSeconds":3542400,"bootTime":"t","runningKernel":"6.12.48","rebootRequired":false,"rebootReasons":[],"rebootPackages":[]}}"#,
        )
        .unwrap();
        assert_eq!((h.cpus, h.status.unwrap().uptime_seconds), (16, 3542400));
        let a: AssetDetail = serde_json::from_str(
            r#"{"id":"a1","key":"server:e1","kind":"server","name":"docker-01","health":"ok","owner":{"id":"g","name":"Ops"},"project":null,
            "attributes":{"manufacturer":"Dell","model":"R650xs","serial":"7GK2XR3","warrantyEnd":"2027-03-01","cost":null},"facts":{}}"#,
        )
        .unwrap();
        assert_eq!((a.summary.name.as_str(), a.attributes.model.as_str()), ("docker-01", "R650xs"));
        let t: Vec<TimelineEntry> = serde_json::from_str(r#"[{"at":"t","kind":"change","title":"Package openssl","level":"","detail":{}}]"#).unwrap();
        assert_eq!(t[0].kind, "change");
    }
}

/// `GET /api/uptime/monitors?recent=1`: a health check and its latest
/// results.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Monitor {
    pub id: String,
    pub name: String,
    #[serde(rename = "type")]
    pub kind: String,
    pub spec: serde_json::Value,
    pub active: bool,
    pub resource: Option<MonitorResource>,
    pub state: MonitorState,
}

/// What a check watches: a container, stack, server, workload or service.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct MonitorResource {
    pub kind: String,
    pub environment_id: String,
    pub id: String,
    pub name: String,
    pub label: String,
}

/// A check's state: up, down, pending, maintenance, paused or unknown.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct MonitorState {
    pub status: String,
    pub last_check: Option<String>,
    pub last_change: Option<String>,
    pub latency_ms: Option<i64>,
    pub message: String,
    pub uptime24h: Option<f64>,
    pub avg_latency24h: Option<f64>,
    /// The latest results, oldest first.
    pub recent: Vec<UptimeBeat>,
}

/// One check result: status 0 down, 1 up, 2 pending, 3 maintenance.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct UptimeBeat {
    pub at: String,
    pub status: i64,
    pub latency_ms: Option<i64>,
    pub message: String,
}

#[cfg(test)]
mod monitor_tests {
    use super::*;

    #[test]
    fn reads_checks() {
        let list: Vec<Monitor> = serde_json::from_str(
            r#"[{"id":"m1","name":"gitlab","type":"http","spec":{"url":"http://gitlab/-/health"},"active":true,
            "resource":{"kind":"stack","environmentId":"e1","id":"s1"},
            "state":{"status":"down","latencyMs":null,"message":"HTTP 502","uptime24h":0.98,"recent":[{"at":"t","status":1,"latencyMs":42}]}}]"#,
        )
        .unwrap();
        assert_eq!((list[0].kind.as_str(), list[0].state.status.as_str()), ("http", "down"));
        assert_eq!(list[0].resource.as_ref().unwrap().kind, "stack");
        assert_eq!(list[0].state.recent[0].latency_ms, Some(42));
    }
}

/// `GET /api/templates/catalogs`: a catalog of app templates. People who
/// are not administrators see published catalogs with redacted templates.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct TemplateCatalog {
    pub id: String,
    pub name: String,
    pub published: bool,
    pub templates: Vec<AppTemplate>,
}

/// An app template: a Compose file or Kubernetes manifests with parameters.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct AppTemplate {
    pub id: String,
    pub name: String,
    pub title: String,
    pub description: String,
    pub categories: Vec<String>,
    /// compose or kubernetes.
    pub kind: String,
    pub source: String,
    /// Empty unless the person is an administrator.
    pub definition: String,
    pub parameters: Vec<TemplateParameter>,
    pub note: String,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct TemplateParameter {
    pub name: String,
    pub label: String,
    pub description: String,
    /// text, number, boolean, select or password.
    #[serde(rename = "type")]
    pub kind: String,
    pub default: String,
    pub required: bool,
    pub options: Vec<TemplateOption>,
    /// Fixed by an administrator: not asked for.
    pub preset: bool,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct TemplateOption {
    pub label: String,
    pub value: String,
}

/// `POST /api/templates/deploy`: queued, or pending an approval.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct TemplateDeployment {
    pub id: String,
    pub state: String,
    pub job_id: String,
    pub note: String,
    pub template_title: String,
    pub kind: String,
    pub environment: String,
    pub name: String,
    pub requested_by: String,
    pub created_at: String,
}

#[cfg(test)]
mod template_tests {
    use super::*;

    #[test]
    fn reads_catalogs() {
        let list: Vec<TemplateCatalog> = serde_json::from_str(
            r#"[{"id":"c1","name":"Homelab","published":true,"templates":[{"id":"t1","name":"vaultwarden","title":"Vaultwarden",
            "categories":["Password manager"],"kind":"compose","definition":"","parameters":[{"name":"ADMIN_TOKEN","label":"Admin token",
            "type":"password","required":true},{"name":"MODE","type":"select","default":"b","options":[{"label":"A","value":"a"},{"label":"B","value":"b"}]}]}]}]"#,
        )
        .unwrap();
        let t = &list[0].templates[0];
        assert_eq!((t.title.as_str(), t.parameters[0].kind.as_str(), t.parameters[1].options[1].value.as_str()), ("Vaultwarden", "password", "b"));
    }
}

/// `GET /api/inventory/graph`: assets and how they connect. Large maps
/// come back grouped, as groups and the edges between them.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Graph {
    pub nodes: Vec<GraphNode>,
    pub edges: Vec<GraphEdge>,
    pub groups: Vec<GraphGroup>,
    pub group_edges: Vec<GroupEdge>,
    pub grouped: bool,
    pub truncated: bool,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct GraphNode {
    pub id: String,
    pub key: String,
    pub kind: String,
    pub name: String,
    pub health: String,
    pub owner: Option<NamedRef>,
    pub project: Option<NamedRef>,
    pub stage: String,
    pub location: String,
    pub group: String,
}

/// An edge: runs-on, part-of, depends-on, routes-to, stores-on…
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct GraphEdge {
    pub id: String,
    pub from: String,
    pub to: String,
    #[serde(rename = "type")]
    pub kind: String,
    pub via: String,
    pub label: String,
    pub state: String,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct GraphGroup {
    pub id: String,
    pub label: String,
    pub count: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct GroupEdge {
    pub from: String,
    pub to: String,
    pub count: i64,
}

#[cfg(test)]
mod graph_tests {
    use super::*;

    #[test]
    fn reads_the_graph() {
        let g: Graph = serde_json::from_str(
            r#"{"nodes":[{"id":"n1","kind":"container","name":"gitlab","health":"down","owner":null,"group":""}],
            "edges":[{"id":"e1","from":"n1","to":"n2","type":"part-of","state":"active","evidence":{}}],
            "groups":[],"groupEdges":[],"grouped":false,"truncated":false,"focus":""}"#,
        )
        .unwrap();
        assert_eq!((g.nodes[0].health.as_str(), g.edges[0].kind.as_str()), ("down", "part-of"));
    }
}

fn yes() -> bool {
    true
}

/// An item of `GET /api/agents`: a Server connected through the agent.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Agent {
    pub id: String,
    pub name: String,
    pub tags: Option<Vec<String>>,
    pub online: bool,
    pub revoked: bool,
    pub last_seen: String,
    pub certificate_expires: String,
    /// docker or kubernetes.
    pub kind: String,
    /// standard or async.
    pub mode: String,
    pub checkin_seconds: i64,
    pub snapshot_at: Option<String>,
    pub asleep: bool,
    /// How its last request reached Core: mtls, tls, proxy, local or plain.
    pub transport: String,
    /// False while it waits for an administrator.
    #[serde(default = "yes")]
    pub approved: bool,
    pub pending_tags: Option<Vec<String>>,
    /// The agent's identity fingerprint (not a secret).
    pub fingerprint: String,
    pub recovery: bool,
    pub require_mtls: bool,
    /// What the agent trusts for Core's certificate: pinned, both or public.
    pub trust_mode: String,
    pub trust_problem: Option<TrustProblem>,
    /// The options its agent runs with (backups, machine-backups, …);
    /// None from an agent that does not report them.
    pub options: Option<Vec<String>>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct TrustProblem {
    pub issuer: String,
    pub at: String,
}

/// An item of `GET /api/backup-servers` (WeRecoverIt and full
/// WeManageIt): an agent Server's backups, rolled up over the enabled
/// policies that name it.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct ServerBackup {
    pub environment_id: String,
    pub server: String,
    /// unprotected, never, failed, partial, running, overdue or protected.
    pub status: String,
    pub last_run: Option<ServerRun>,
    pub last_success: Option<String>,
    pub next_run: Option<String>,
    /// Every policy that names it, enabled or not.
    pub policies: Vec<ServerPolicy>,
    pub recovery_points: i64,
    pub newest_point: Option<String>,
    pub stale_hours: i64,
    /// `GET /api/backup-servers/{id}` only: the 20 newest recovery points.
    pub points: Vec<ServerPoint>,
}

/// A backup policy's run for a Server.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct ServerRun {
    pub policy_id: String,
    pub policy: String,
    pub status: String,
    pub error: String,
    pub job_id: String,
    pub started_at: String,
    pub finished_at: Option<String>,
}

/// A backup policy that names a Server.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct ServerPolicy {
    pub id: String,
    pub name: String,
    pub enabled: bool,
    pub sources: Vec<ServerSource>,
    /// A cron schedule; empty for manual only.
    pub schedule: String,
    pub timezone: String,
    pub next_run: Option<String>,
    pub retention: Option<BackupRetention>,
    pub destinations: Vec<ServerDestination>,
    pub last_run: Option<ServerRun>,
    pub last_success: Option<String>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct ServerSource {
    pub name: String,
    /// path, volume, volumes, command, container or machine.
    pub kind: String,
    pub paths: Option<Vec<String>>,
    pub volume: String,
    pub container: String,
    pub mode: String,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct BackupRetention {
    pub last: i64,
    pub hourly: i64,
    pub daily: i64,
    pub weekly: i64,
    pub monthly: i64,
    pub yearly: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct ServerDestination {
    pub repository_id: String,
    pub name: String,
}

/// A recovery point of a Server.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct ServerPoint {
    pub id: String,
    pub snapshot: String,
    pub time: String,
    pub policy_id: String,
    pub policy: String,
    pub repository_id: String,
    pub repository: String,
    pub host: String,
    pub paths: Vec<String>,
    pub bytes: i64,
}

/// An item of `GET /api/agent-keys`: an onboarding key, never the key itself.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct AgentKey {
    pub id: String,
    pub name: String,
    pub tags: Option<Vec<String>>,
    pub expires_at: String,
    pub max_uses: i64,
    pub uses: i64,
    pub revoked: bool,
    pub auto_approve: bool,
    pub server_name: String,
    pub uptime: bool,
}

/// An item of `GET /api/ssh-servers`: a server reached over SFTP.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct SshServer {
    pub id: String,
    pub name: String,
    pub host: String,
    pub port: i64,
    pub workspace: String,
    /// The workspace's SSH Credential (a connection resource) it logs in
    /// with: its id and name, never its secret.
    pub credential: String,
    pub credential_name: String,
    pub start_path: String,
    /// The agent-managed Server it is linked to, if any.
    pub environment: String,
}
