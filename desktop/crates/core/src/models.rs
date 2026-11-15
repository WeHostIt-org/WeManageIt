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

        let s: DesktopSession = serde_json::from_str(r#"{"token":"secret-token","cookie":"wmi_session","user":{"id":"u1","username":"kim","role":"admin"}}"#).unwrap();
        assert_eq!(s.user.username, "kim");
        assert!(!format!("{s:?}").contains("secret-token"));
    }
}
