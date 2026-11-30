//! API shapes for Fleets (mockup 24): groups, fleet deployments and their
//! plans, Edge jobs and governance policies.
//!
//! Variables never reach the app: the models have no field for a group's,
//! a deployment's or a device's variables, nor for a deployment's Compose
//! definition or an Edge job's script, so they are dropped while reading. A
//! plan's diff compares definitions after variables are filled in, so it is
//! read as counts of added and removed lines, never kept as text.

use serde::{Deserialize, Deserializer};

/// Reads a JSON `null` (a Go nil slice) as an empty list.
fn list<'de, D: Deserializer<'de>, T: Deserialize<'de>>(d: D) -> Result<Vec<T>, D::Error> {
    Ok(Option::<Vec<T>>::deserialize(d)?.unwrap_or_default())
}

/// Reads an object of variables as its names only: values never reach the app.
fn names<'de, D: Deserializer<'de>>(d: D) -> Result<Vec<String>, D::Error> {
    let map = Option::<std::collections::BTreeMap<String, serde::de::IgnoredAny>>::deserialize(d)?.unwrap_or_default();
    Ok(map.into_keys().collect())
}

/// Someone given access to a group.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct GroupAccess {
    pub username: String,
    pub role: String,
}

/// `GET /api/fleets/groups`: a set of servers, chosen or matched by tag.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct FleetGroup {
    pub id: String,
    pub name: String,
    /// `environment` or `edge`.
    pub kind: String,
    /// stage, customer, site, business-unit or other.
    pub purpose: String,
    pub description: String,
    #[serde(deserialize_with = "list")]
    pub match_tags: Vec<String>,
    /// `any` or `all` of the tags.
    pub match_mode: String,
    /// Environments chosen by name.
    #[serde(deserialize_with = "list")]
    pub environment_ids: Vec<String>,
    /// The names of the group's variables (administrators only); never
    /// their values.
    #[serde(rename = "variables", deserialize_with = "names")]
    pub variable_names: Vec<String>,
    #[serde(deserialize_with = "list")]
    pub access: Vec<GroupAccess>,
    #[serde(deserialize_with = "list")]
    pub members: Vec<FleetMember>,
    pub updated_at: String,
    pub updated_by: String,
    /// Your role on the group: admin, operator or viewer.
    pub role: String,
    pub version: i64,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct FleetMember {
    pub id: String,
    pub name: String,
    pub kind: String,
    pub edge: bool,
    /// Chosen by name rather than matched by tag.
    pub explicit: bool,
}

/// `GET /api/fleets/deployments`: one Compose definition on every server a
/// group targets.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct FleetDeployment {
    pub id: String,
    pub name: String,
    pub description: String,
    pub project: String,
    #[serde(deserialize_with = "list")]
    pub group_ids: Vec<String>,
    #[serde(deserialize_with = "list")]
    pub environment_ids: Vec<String>,
    /// `inline` or `git`.
    pub source: String,
    pub file: String,
    pub auto_reconcile: bool,
    /// The commit last deployed from Git.
    pub commit: String,
    pub reconciled_at: Option<String>,
    pub updated_at: String,
    pub updated_by: String,
    #[serde(deserialize_with = "list")]
    pub targets: Vec<FleetTarget>,
}

/// A deployment's last deploy on one server.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct FleetTarget {
    pub environment_id: String,
    pub environment: String,
    pub job_id: String,
    /// The last deploy job's state: pending, running, succeeded, failed…
    pub state: String,
    pub commit: String,
    pub deployed_at: Option<String>,
    pub deployed_by: String,
}

/// `GET /api/fleets/deployments/{id}/plan`.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct FleetPlan {
    pub commit: String,
    #[serde(deserialize_with = "list")]
    pub targets: Vec<PlanTarget>,
}

/// What deploying would do on one server.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct PlanTarget {
    pub environment_id: String,
    pub environment: String,
    /// create, update, unchanged or blocked.
    pub action: String,
    /// The names of variables nothing sets (names only, never values).
    #[serde(deserialize_with = "list")]
    pub missing: Vec<String>,
    #[serde(deserialize_with = "list")]
    pub findings: Vec<Finding>,
    pub problem: String,
    /// Lines the deploy adds and removes; the diff itself is not kept.
    #[serde(deserialize_with = "diff_counts")]
    pub diff: (usize, usize),
}

/// Counts a diff's added and removed lines and drops its text, which shows
/// the definition with variables filled in.
fn diff_counts<'de, D: Deserializer<'de>>(d: D) -> Result<(usize, usize), D::Error> {
    let text = Option::<String>::deserialize(d)?.unwrap_or_default();
    let added = text.lines().filter(|l| l.starts_with("+ ")).count();
    let removed = text.lines().filter(|l| l.starts_with("- ")).count();
    Ok((added, removed))
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Finding {
    pub rule: String,
    pub resource: String,
    pub message: String,
}

/// `POST /api/fleets/deployments/{id}/deploy`: what was queued and skipped.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Started {
    #[serde(deserialize_with = "list")]
    pub jobs: Vec<FleetTarget>,
    #[serde(deserialize_with = "list")]
    pub skipped: Vec<PlanTarget>,
}

/// `GET /api/fleets/edge-jobs`: a script run across servers.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct EdgeJob {
    pub id: String,
    pub name: String,
    pub description: String,
    pub image: String,
    /// Runs on the host (privileged, host namespaces) rather than in a
    /// container of `image`.
    pub host_access: bool,
    pub timeout_seconds: i64,
    pub updated_at: String,
    pub updated_by: String,
    #[serde(deserialize_with = "list")]
    pub group_ids: Vec<String>,
    #[serde(deserialize_with = "list")]
    pub environment_ids: Vec<String>,
    /// A cron expression; empty runs on demand only.
    pub schedule: String,
    pub timezone: String,
    pub enabled: bool,
    pub next_run: Option<String>,
    pub last_run: Option<EdgeRun>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct EdgeRun {
    pub id: String,
    /// `manual` or `schedule`.
    pub trigger: String,
    pub actor: String,
    pub started_at: String,
    #[serde(deserialize_with = "list")]
    pub targets: Vec<EdgeRunTarget>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct EdgeRunTarget {
    pub environment_id: String,
    pub environment: String,
    pub execution_id: String,
    pub state: String,
    pub problem: String,
}

/// `GET /api/fleets/policies` (administrators only).
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct FleetPolicy {
    pub id: String,
    pub name: String,
    pub description: String,
    #[serde(deserialize_with = "list")]
    pub group_ids: Vec<String>,
    /// Enforced policies block deploys that break them.
    pub enforce: bool,
    pub auto_remediate: bool,
    pub report: Option<PolicyReport>,
    pub checked_at: Option<String>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct PolicyReport {
    pub environments: i64,
    pub compliant: i64,
    #[serde(deserialize_with = "list")]
    pub findings: Vec<EnvFinding>,
    #[serde(deserialize_with = "list")]
    pub drift: Vec<Drift>,
    #[serde(deserialize_with = "list")]
    pub problems: Vec<String>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct EnvFinding {
    pub environment_id: String,
    pub environment: String,
    pub source: String,
    pub rule: String,
    pub resource: String,
    pub message: String,
}

/// A deployment target that no longer matches its definition.
#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Drift {
    pub deployment_id: String,
    pub deployment: String,
    pub environment_id: String,
    pub environment: String,
    /// changed, missing or pending.
    pub state: String,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn drops_variables_and_keeps_only_diff_counts() {
        let d: Vec<FleetDeployment> = serde_json::from_str(
            r#"[{"id":"d1","name":"node-exporter","project":"node-exporter","groupIds":["g1"],"environmentIds":null,"source":"git",
            "compose":"services: {}","variables":{"TOKEN":"s3cret"},"autoReconcile":true,"reconciledAt":null,
            "targets":[{"environmentId":"e1","environment":"edge-ber-1","state":"failed","deployedAt":"t","deployedBy":"kyle"}]}]"#,
        )
        .unwrap();
        assert_eq!((d[0].targets[0].state.as_str(), d[0].environment_ids.len()), ("failed", 0));
        assert!(!format!("{d:?}").contains("s3cret"));
        let p: FleetPlan = serde_json::from_str(
            r#"{"commit":"4f2a91c","targets":[{"environmentId":"e1","environment":"edge-ber-1","action":"update","missing":null,"findings":[],
            "diff":"  services:\n- image: a:1\n+ image: a:2\n+ PASSWORD: hunter2\n"},{"environment":"edge-muc-1","action":"blocked","missing":["SITE_ID"]}],"summary":{"update":1}}"#,
        )
        .unwrap();
        assert_eq!(p.targets[0].diff, (2, 1));
        assert_eq!(p.targets[1].missing, vec!["SITE_ID".to_string()]);
        assert!(!format!("{p:?}").contains("hunter2"));
    }

    #[test]
    fn reads_groups_edge_jobs_and_policies() {
        let g: Vec<FleetGroup> = serde_json::from_str(
            r#"[{"id":"g1","name":"Edge sites","kind":"edge","matchTags":["edge"],"variables":{"K":"v"},"members":[{"id":"e1","name":"edge-ber-1","edge":true}],"role":"admin"}]"#,
        )
        .unwrap();
        assert_eq!((g[0].members.len(), g[0].kind.as_str()), (1, "edge"));
        let j: Vec<EdgeJob> = serde_json::from_str(
            r#"[{"id":"j1","name":"Rotate logs","script":"echo hi","schedule":"0 3 * * *","enabled":true,"nextRun":"t",
            "lastRun":{"id":"r1","trigger":"schedule","actor":"Schedule","startedAt":"t","targets":[{"environment":"a","state":"running"}],"summary":{}}}]"#,
        )
        .unwrap();
        assert_eq!(j[0].last_run.as_ref().map(|r| r.targets.len()), Some(1));
        let p: Vec<FleetPolicy> = serde_json::from_str(
            r#"[{"id":"p1","name":"Approved registries","enforce":true,"rules":{},"report":{"environments":9,"compliant":8,"findings":null,
            "drift":[{"deployment":"node-exporter","environment":"edge-ber-1","state":"changed"}],"problems":[]},"checkedAt":"t"}]"#,
        )
        .unwrap();
        assert_eq!(p[0].report.as_ref().map(|r| r.drift.len()), Some(1));
    }
}
