//! Secrets in the OS keychain: Windows Credential Manager, the macOS
//! Keychain, or the Secret Service (GNOME Keyring, KWallet) on Linux.
//!
//! One entry per server address holds that server's session token or API
//! key. Nothing secret is ever written to a file or a log. Without a
//! keychain (a bare Linux session), [`Keychain::available`] is false and the
//! app asks to sign in on each start instead of storing anything.

use std::fmt;

const SERVICE: &str = "WeManageIt Desktop";

/// What is stored for a server.
#[derive(Clone, PartialEq, Eq)]
pub enum Secret {
    /// A session: the cookie name and its token.
    Session {
        cookie: String,
        token: String,
    },
    ApiKey(String),
}

impl fmt::Debug for Secret {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Secret::Session { cookie, .. } => write!(f, "Secret::Session {{ cookie: {cookie:?}, token: <redacted> }}"),
            Secret::ApiKey(_) => f.write_str("Secret::ApiKey(<redacted>)"),
        }
    }
}

impl Secret {
    /// The stored form: `session <cookie> <token>` or `apikey <key>`.
    fn encode(&self) -> String {
        match self {
            Secret::Session { cookie, token } => format!("session {cookie} {token}"),
            Secret::ApiKey(key) => format!("apikey {key}"),
        }
    }

    fn decode(s: &str) -> Option<Secret> {
        let mut parts = s.splitn(3, ' ');
        match (parts.next()?, parts.next(), parts.next()) {
            ("session", Some(cookie), Some(token)) if !cookie.is_empty() && !token.is_empty() => {
                Some(Secret::Session { cookie: cookie.into(), token: token.into() })
            }
            ("apikey", Some(key), None) if !key.is_empty() => Some(Secret::ApiKey(key.into())),
            _ => None,
        }
    }
}

/// Why the keychain could not be used.
#[derive(Debug)]
pub struct KeychainError(String);

impl fmt::Display for KeychainError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "the system keychain is not available: {}", self.0)
    }
}

impl std::error::Error for KeychainError {}

impl From<keyring::Error> for KeychainError {
    fn from(e: keyring::Error) -> Self {
        // keyring's errors name the entry but never its secret.
        KeychainError(e.to_string())
    }
}

/// The app's keychain entries.
#[derive(Debug, Default, Clone, Copy)]
pub struct Keychain;

impl Keychain {
    fn entry(address: &str) -> Result<keyring::Entry, KeychainError> {
        Ok(keyring::Entry::new(SERVICE, address)?)
    }

    /// Whether a keychain is there to use.
    pub fn available(&self) -> bool {
        // "No entry" means the store answered.
        match keyring::Entry::new(SERVICE, "wemanageit-desktop-probe") {
            Ok(e) => matches!(e.get_password(), Ok(_) | Err(keyring::Error::NoEntry)),
            Err(_) => false,
        }
    }

    /// Stores the secret for a server, replacing any earlier one.
    pub fn save(&self, address: &str, secret: &Secret) -> Result<(), KeychainError> {
        Ok(Self::entry(address)?.set_password(&secret.encode())?)
    }

    /// The secret stored for a server, if any.
    pub fn load(&self, address: &str) -> Result<Option<Secret>, KeychainError> {
        match Self::entry(address)?.get_password() {
            Ok(s) => Ok(Secret::decode(&s)),
            Err(keyring::Error::NoEntry) => Ok(None),
            Err(e) => Err(e.into()),
        }
    }

    /// Forgets a server's secret, on sign-out or when the server is removed.
    pub fn forget(&self, address: &str) -> Result<(), KeychainError> {
        match Self::entry(address)?.delete_credential() {
            Ok(()) | Err(keyring::Error::NoEntry) => Ok(()),
            Err(e) => Err(e.into()),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn encodes_secrets() {
        for s in [Secret::Session { cookie: "__Host-wmi_session".into(), token: "abc".into() }, Secret::ApiKey("wmi_x".into())] {
            assert_eq!(Secret::decode(&s.encode()), Some(s));
        }
        assert_eq!(Secret::decode("session onlycookie"), None);
        assert_eq!(Secret::decode("other x"), None);
    }

    #[test]
    fn never_shows_secrets() {
        let s = Secret::Session { cookie: "c".into(), token: "secret-token".into() };
        assert!(!format!("{s:?}").contains("secret-token"));
        assert!(!format!("{:?}", Secret::ApiKey("wmi_secret".into())).contains("wmi_secret"));
    }
}
