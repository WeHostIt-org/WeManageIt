//! What the Automation workspace pages share, as the web's
//! workspaces/shared.ts: the chosen workspace's record, its role beside
//! the page title with the workspace's color, item kinds and times.

use serde_json::{json, Value};

use super::catalog::s;
use super::checkouts::{arr, demo_data};

/// The chosen workspace, as /api/workspaces lists it (its role, color,
/// description and trash days).
pub async fn workspace(client: &wemanageit::Client) -> Value {
    let ws = super::catalog::workspace_id();
    let all = client.call("GET", "/api/workspaces", &[], None).await.unwrap_or(Value::Null);
    arr(&all).into_iter().find(|w| s(w, "id") == ws).unwrap_or(Value::Null)
}

pub fn demo_workspace() -> Value {
    arr(&demo_data()["/workspaces"]).into_iter().next().unwrap_or_else(|| json!({}))
}

/// The web's roles: what the signed-in account is in the workspace.
pub fn role(r: &str) -> &'static str {
    match r {
        "owner" => "Administrator",
        "admin" => "Workspace admin",
        "developer" => "Developer",
        "operator" => "Operator",
        "viewer" => "Viewer",
        _ => "",
    }
}

const COLORS: [&str; 9] = ["", "cyan", "magenta", "green", "amber", "blue", "violet", "red", "gray"];

/// The role and the workspace's color dot beside the page title, as the
/// web's WorkspaceTitle.
pub fn role_header(st: &crate::AppState, w: &Value) {
    st.set_list_role(role(&s(w, "role")).into());
    st.set_list_role_color(COLORS.iter().position(|c| *c == s(w, "color")).unwrap_or(0) as i32);
}

/// Administrators move, tag and restore items.
pub fn can_edit(w: &Value) -> bool {
    s(w, "role") == "owner"
}

/// Workspace admins manage members, invitations, settings and folders.
pub fn can_manage(w: &Value) -> bool {
    matches!(s(w, "role").as_ref(), "owner" | "admin")
}

/// The web's kinds.
pub fn kind(k: &str) -> String {
    match k {
        "action" => "Action",
        "flow" => "Flow",
        "app" => "App",
        "procedure" => "Procedure",
        "schedule" => "Schedule",
        "resource" => "Resource",
        "pipeline" => "Pipeline",
        other => other,
    }
    .to_string()
}

/// The web's when: toLocaleString.
pub fn when(iso: &str) -> String {
    super::schedules::local(iso, "%-m/%-d/%Y, %-I:%M:%S %p")
}

/// The web's stateTone, as a badge cell tone (11 good, 12 warning, 13 bad, 14 neutral).
pub fn state_badge(state: &str) -> i32 {
    match state {
        "succeeded" => 11,
        "failed" => 13,
        "running" | "pending" => 12,
        _ => 14,
    }
}
