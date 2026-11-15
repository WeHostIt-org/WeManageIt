//! Checking a server address before signing in.

use std::fmt;
use std::ops::RangeInclusive;

use crate::models::AuthStatus;
use wemanageit::Client;

/// The API levels this app understands. Core bumps its level when it removes
/// or renames something; additions keep it.
pub const API_LEVELS: RangeInclusive<i64> = 1..=1;

/// Why an address was refused.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum AddressError {
    Empty,
    Invalid(String),
    /// Plain http:// to anything but this computer.
    NotHttps,
    /// User names, query strings and fragments are never part of a server
    /// address.
    Extra,
}

impl fmt::Display for AddressError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            AddressError::Empty => f.write_str("Enter the address you use for WeManageIt in a browser."),
            AddressError::Invalid(e) => write!(f, "That is not a valid address: {e}."),
            AddressError::NotHttps => f.write_str("Use an https:// address. Plain http:// works only for this computer."),
            AddressError::Extra => f.write_str("Enter only the server address, without a user name, query or #fragment."),
        }
    }
}

impl std::error::Error for AddressError {}

/// Normalizes what a person typed into a server address: https:// is
/// assumed, a trailing slash dropped, and a sub-path kept for servers behind
/// a path prefix. Plain http:// is accepted only for this computer.
pub fn normalize_address(input: &str) -> Result<String, AddressError> {
    let input = input.trim();
    if input.is_empty() {
        return Err(AddressError::Empty);
    }
    let with_scheme = if input.contains("://") { input.to_string() } else { format!("https://{input}") };
    let url = reqwest::Url::parse(&with_scheme).map_err(|e| AddressError::Invalid(e.to_string()))?;
    if !url.username().is_empty() || url.password().is_some() || url.query().is_some() || url.fragment().is_some() {
        return Err(AddressError::Extra);
    }
    let host = url.host_str().unwrap_or("");
    match url.scheme() {
        "https" => {}
        "http" if is_loopback(host) => {}
        "http" => return Err(AddressError::NotHttps),
        other => return Err(AddressError::Invalid(format!("{other}:// is not a web address"))),
    }
    if host.is_empty() {
        return Err(AddressError::Invalid("no host name".into()));
    }
    Ok(url.as_str().trim_end_matches('/').to_string())
}

fn is_loopback(host: &str) -> bool {
    host == "localhost" || host == "[::1]" || host == "::1" || host.starts_with("127.")
}

/// Whether this app can work with a server.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Compatibility {
    Compatible,
    /// The server needs a newer app (its `desktop.minVersion`).
    AppTooOld {
        min_version: String,
    },
    /// The server's API level is outside [`API_LEVELS`].
    ApiUnsupported {
        level: i64,
    },
}

impl Compatibility {
    pub fn is_compatible(&self) -> bool {
        matches!(self, Compatibility::Compatible)
    }
}

/// What checking an address found.
#[derive(Debug, Clone)]
pub struct ServerCheck {
    pub address: String,
    pub status: AuthStatus,
    pub compatibility: Compatibility,
}

/// Contacts the server (`GET /api/auth/status`, public) and compares its API
/// level and minimum app version with this app.
pub async fn check(address: &str) -> Result<ServerCheck, CheckError> {
    let address = normalize_address(address).map_err(CheckError::Address)?;
    let client = Client::with_auth(&address, wemanageit::Auth::None, crate::http_client().map_err(CheckError::Api)?).map_err(CheckError::Api)?;
    let status: AuthStatus = client.call_as("GET", "/api/auth/status", &[], None).await.map_err(CheckError::Api)?;
    let compatibility = compatibility(&status, crate::APP_VERSION);
    Ok(ServerCheck { address, status, compatibility })
}

/// Why checking failed.
#[derive(Debug)]
pub enum CheckError {
    Address(AddressError),
    Api(wemanageit::Error),
}

impl fmt::Display for CheckError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            CheckError::Address(e) => e.fmt(f),
            CheckError::Api(wemanageit::Error::Api { status: 404, .. }) => f.write_str("No WeManageIt server answered at that address."),
            CheckError::Api(wemanageit::Error::Http(e)) if e.is_connect() || e.is_timeout() => {
                f.write_str("Could not reach the server. Check the address and your connection.")
            }
            CheckError::Api(e) => write!(f, "The server could not be checked: {e}"),
        }
    }
}

impl std::error::Error for CheckError {}

/// Compares a server's status with an app version.
pub fn compatibility(status: &AuthStatus, app_version: &str) -> Compatibility {
    // A server without apiLevel predates it: level 1.
    let level = if status.api_level == 0 { 1 } else { status.api_level };
    if !API_LEVELS.contains(&level) {
        return Compatibility::ApiUnsupported { level };
    }
    let min = status.desktop.get("minVersion").and_then(|v| v.as_str()).unwrap_or("");
    if !min.is_empty() && version_less(app_version, min) {
        return Compatibility::AppTooOld { min_version: min.to_string() };
    }
    Compatibility::Compatible
}

/// Compares dotted versions numerically (1.10.0 > 1.9.2), ignoring any
/// pre-release or build suffix.
pub fn version_less(a: &str, b: &str) -> bool {
    fn parts(v: &str) -> Vec<u64> {
        let core = v.trim_start_matches('v').split(['-', '+']).next().unwrap_or("");
        core.split('.').map(|p| p.parse().unwrap_or(0)).collect()
    }
    let (mut a, mut b) = (parts(a), parts(b));
    let n = a.len().max(b.len());
    a.resize(n, 0);
    b.resize(n, 0);
    a < b
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn normalizes_addresses() {
        assert_eq!(normalize_address(" manage.example.org/ ").unwrap(), "https://manage.example.org");
        assert_eq!(normalize_address("https://example.org/wmi/").unwrap(), "https://example.org/wmi");
        assert_eq!(normalize_address("http://127.0.0.1:8080").unwrap(), "http://127.0.0.1:8080");
        assert_eq!(normalize_address("http://localhost:3000").unwrap(), "http://localhost:3000");
        assert_eq!(normalize_address("http://manage.example.org"), Err(AddressError::NotHttps));
        assert_eq!(normalize_address("https://a@example.org"), Err(AddressError::Extra));
        assert_eq!(normalize_address("https://example.org/?x=1"), Err(AddressError::Extra));
        assert_eq!(normalize_address(""), Err(AddressError::Empty));
        assert!(matches!(normalize_address("ftp://example.org"), Err(AddressError::Invalid(_))));
    }

    #[test]
    fn compares_versions() {
        assert!(version_less("1.9.2", "1.10.0"));
        assert!(!version_less("1.10.0", "1.10"));
        assert!(version_less("0.1.0", "v0.2.0-rc.1"));
        assert!(!version_less("2.0.0", "1.99.99"));
    }

    #[test]
    fn decides_compatibility() {
        let mut status = AuthStatus { api_level: 1, ..Default::default() };
        assert_eq!(compatibility(&status, "0.1.0"), Compatibility::Compatible);
        status.desktop.insert("minVersion".into(), "0.2.0".into());
        assert_eq!(compatibility(&status, "0.1.0"), Compatibility::AppTooOld { min_version: "0.2.0".into() });
        assert_eq!(compatibility(&status, "0.2.0"), Compatibility::Compatible);
        status.api_level = 2;
        assert_eq!(compatibility(&status, "0.2.0"), Compatibility::ApiUnsupported { level: 2 });
        // Servers from before the handshake report no level.
        assert_eq!(compatibility(&AuthStatus::default(), "0.1.0"), Compatibility::Compatible);
    }
}
