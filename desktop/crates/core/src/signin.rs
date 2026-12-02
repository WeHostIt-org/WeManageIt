//! Signing in.
//!
//! **Continue in Browser** (RFC 8252): the app listens on
//! `127.0.0.1:<port>/callback`, opens `/desktop/authorize` in the system
//! browser with a PKCE challenge, a state and a short user code, and the
//! person signs in there the usual way (SSO, passkey, password and MFA).
//! When they allow it, the browser comes back to the loopback address with a
//! one-time code, which [`BrowserSignIn::finish`] exchanges for a session.
//!
//! **Sign In With Password** is a native form for local and directory
//! accounts: the password, then an authenticator or recovery code when the
//! account has one. **Use an API Key** is the fallback for service accounts.

use std::fmt;

use crate::models::DesktopSession;
use base64::engine::general_purpose::URL_SAFE_NO_PAD;
use base64::Engine;
use rand::{Rng, RngCore};
use serde_json::json;
use sha2::{Digest, Sha256};
use wemanageit::{Auth, Client};

/// Letters and digits that cannot be mistaken for one another (no 0/O, 1/I/L).
const CODE_ALPHABET: &[u8] = b"ABCDEFGHJKMNPQRSTUVWXYZ23456789";

pub fn random_token(bytes: usize) -> String {
    let mut buf = vec![0u8; bytes];
    rand::thread_rng().fill_bytes(&mut buf);
    URL_SAFE_NO_PAD.encode(buf)
}

/// One browser sign-in attempt.
#[derive(Clone)]
pub struct BrowserSignIn {
    verifier: String,
    /// The PKCE challenge: base64url(SHA-256(verifier)).
    pub challenge: String,
    /// Sent to the browser and checked when it comes back.
    pub state: String,
    /// Shown in the app and on the authorize page, so the person can tell
    /// the request is theirs: `K7P-9QX`.
    pub user_code: String,
}

impl fmt::Debug for BrowserSignIn {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("BrowserSignIn").field("user_code", &self.user_code).finish_non_exhaustive()
    }
}

impl Default for BrowserSignIn {
    fn default() -> Self {
        Self::new()
    }
}

impl BrowserSignIn {
    pub fn new() -> Self {
        // 32 random bytes are 43 base64url characters, the shortest
        // verifier RFC 7636 allows.
        let verifier = random_token(32);
        let challenge = pkce_challenge(&verifier);
        let mut rng = rand::thread_rng();
        let code: String = (0..6).map(|_| CODE_ALPHABET[rng.gen_range(0..CODE_ALPHABET.len())] as char).collect();
        BrowserSignIn { verifier, challenge, state: random_token(16), user_code: format!("{}-{}", &code[..3], &code[3..]) }
    }

    /// The address to open in the system browser.
    pub fn authorize_url(&self, address: &str, redirect_uri: &str, device: &str) -> String {
        let mut url = reqwest::Url::parse(&format!("{address}/desktop/authorize")).expect("a checked server address");
        url.query_pairs_mut()
            .append_pair("redirect_uri", redirect_uri)
            .append_pair("code_challenge", &self.challenge)
            .append_pair("code_challenge_method", "S256")
            .append_pair("state", &self.state)
            .append_pair("user_code", &self.user_code)
            .append_pair("device", device)
            .append_pair("os", crate::os_name());
        url.into()
    }

    /// Checks what the browser brought back to the loopback address and
    /// exchanges the code for a session.
    pub async fn finish(&self, address: &str, redirect_uri: &str, callback: &Callback) -> Result<SignedIn, SignInError> {
        if let Some(error) = &callback.error {
            return Err(if error == "access_denied" { SignInError::Denied } else { SignInError::Browser(error.clone()) });
        }
        // A different state means the redirect did not come from this
        // attempt; never use its code.
        if callback.state != self.state || callback.code.is_empty() {
            return Err(SignInError::Mismatch);
        }
        let http = crate::http_client()?;
        let public = Client::with_auth(address, Auth::None, http.clone())?;
        let session: DesktopSession = public
            .call_as("POST", "/api/auth/desktop/token", &[], Some(json!({"code": callback.code, "codeVerifier": self.verifier, "redirectUri": redirect_uri})))
            .await?;
        let client = Client::with_auth(address, Auth::Session { cookie: session.cookie.clone(), token: session.token.clone() }, http)?;
        Ok(SignedIn { client, user_id: session.user.id, username: session.user.username, role: session.user.role, expires_at: session.expires_at })
    }
}

/// base64url(SHA-256(verifier)), the S256 PKCE challenge.
pub fn pkce_challenge(verifier: &str) -> String {
    URL_SAFE_NO_PAD.encode(Sha256::digest(verifier.as_bytes()))
}

/// The query the browser brought back to `/callback`.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Callback {
    pub code: String,
    pub state: String,
    pub error: Option<String>,
}

impl Callback {
    /// Reads `code`, `state` and `error` from a query string.
    pub fn from_query(query: &str) -> Self {
        let mut out = Callback::default();
        let url = reqwest::Url::parse(&format!("http://127.0.0.1/callback?{query}"));
        if let Ok(url) = url {
            for (k, v) in url.query_pairs() {
                match &*k {
                    "code" => out.code = v.into_owned(),
                    "state" => out.state = v.into_owned(),
                    "error" => out.error = Some(v.into_owned()),
                    _ => {}
                }
            }
        }
        out
    }
}

/// A signed-in connection.
#[derive(Debug, Clone)]
pub struct SignedIn {
    /// Authenticated with the session; it follows token rotation.
    pub client: Client,
    pub user_id: String,
    pub username: String,
    pub role: String,
    pub expires_at: String,
}

/// Connects with an API key and checks it (`GET /api/me`).
pub async fn api_key(address: &str, key: &str) -> Result<Client, SignInError> {
    let client = Client::with_auth(address, Auth::ApiKey(key.trim().to_string()), crate::http_client()?)?;
    client.call("GET", "/api/me", &[], None).await?;
    Ok(client)
}

/// **Sign In With Password**: local and directory accounts. The server
/// answers a right password with a session, or (with a second factor set
/// up) 202 and a short-lived challenge cookie that the authenticator code
/// is sent with. The Rust client keeps no cookie jar, so this reads
/// `Set-Cookie` itself.
pub async fn password(address: &str, username: &str, password: &str) -> Result<PasswordStep, SignInError> {
    let http = crate::http_client()?;
    let response = post_auth(&http, address, "/api/auth/login", None, json!({"username": username.trim(), "password": password})).await?;
    let status = response.status().as_u16();
    let cookies = set_cookies(response.headers());
    if status == 202 {
        let flags: serde_json::Value = response.json().await.map_err(wemanageit::Error::Http)?;
        let Some(challenge) = find_cookie(&cookies, "wmi_challenge") else {
            return Err(SignInError::Browser("The server asked for a second factor without a challenge.".into()));
        };
        let totp = flags.get("totp").and_then(serde_json::Value::as_bool).unwrap_or(false);
        return Ok(PasswordStep::NeedsCode(CodeChallenge { address: address.to_string(), cookie: challenge, totp }));
    }
    finish_session(http, address, &cookies).await.map(PasswordStep::SignedIn)
}

/// What a right password led to.
#[derive(Debug)]
pub enum PasswordStep {
    SignedIn(SignedIn),
    /// The account has a second factor; ask for the code.
    NeedsCode(CodeChallenge),
}

/// A pending second-factor challenge (five minutes, one use).
#[derive(Clone)]
pub struct CodeChallenge {
    address: String,
    cookie: (String, String),
    /// False when the account has only passkeys, which need the browser.
    pub totp: bool,
}

impl fmt::Debug for CodeChallenge {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("CodeChallenge").field("totp", &self.totp).finish_non_exhaustive()
    }
}

impl CodeChallenge {
    /// Sends an authenticator or recovery code.
    pub async fn finish(&self, code: &str) -> Result<SignedIn, SignInError> {
        let http = crate::http_client()?;
        let code: String = code.chars().filter(|c| !c.is_whitespace()).collect();
        let response = post_auth(&http, &self.address, "/api/auth/factor/totp", Some(&self.cookie), json!({"code": code})).await?;
        let cookies = set_cookies(response.headers());
        finish_session(http, &self.address, &cookies).await
    }
}

/// POSTs to a sign-in endpoint as the Rust client would (same Origin and
/// `X-WMI-Request`), turning failures into [`wemanageit::Error::Api`].
async fn post_auth(
    http: &reqwest::Client,
    address: &str,
    path: &str,
    cookie: Option<&(String, String)>,
    body: serde_json::Value,
) -> Result<reqwest::Response, SignInError> {
    let url = reqwest::Url::parse(&format!("{}{path}", address.trim_end_matches('/'))).map_err(|e| wemanageit::Error::Config(e.to_string()))?;
    let mut request = http.post(url.clone()).header("X-WMI-Request", "1").header(reqwest::header::ORIGIN, url.origin().ascii_serialization()).json(&body);
    if let Some((name, value)) = cookie {
        let mut v = reqwest::header::HeaderValue::from_str(&format!("{name}={value}")).map_err(|e| wemanageit::Error::Config(e.to_string()))?;
        v.set_sensitive(true);
        request = request.header(reqwest::header::COOKIE, v);
    }
    let response = request.send().await.map_err(wemanageit::Error::Http)?;
    let status = response.status();
    if status.is_success() {
        return Ok(response);
    }
    let header = response.headers().get("x-request-id").and_then(|v| v.to_str().ok()).map(str::to_string);
    let text = response.text().await.unwrap_or_default();
    let data: serde_json::Value = serde_json::from_str(&text).unwrap_or(serde_json::Value::Null);
    let message = data
        .get("error")
        .and_then(serde_json::Value::as_str)
        .map(str::to_string)
        .unwrap_or_else(|| status.canonical_reason().unwrap_or("request failed").to_string());
    let request_id = wemanageit::request_id_of(&data, header.as_deref());
    Err(SignInError::Api(wemanageit::Error::Api { status: status.as_u16(), message, body: data, request_id }))
}

/// The session cookie a sign-in set becomes the client's session; `/api/me`
/// says who it is.
async fn finish_session(http: reqwest::Client, address: &str, cookies: &[(String, String)]) -> Result<SignedIn, SignInError> {
    let Some((cookie, token)) = find_cookie(cookies, "wmi_session") else {
        return Err(SignInError::Browser("The server did not start a session.".into()));
    };
    let client = Client::with_auth(address, Auth::Session { cookie, token }, http)?;
    let me = client.call("GET", "/api/me", &[], None).await?;
    let text = |k: &str| me.get(k).and_then(serde_json::Value::as_str).unwrap_or_default().to_string();
    Ok(SignedIn { user_id: text("id"), username: text("username"), role: text("role"), expires_at: String::new(), client })
}

/// The name and value of each `Set-Cookie`.
fn set_cookies(headers: &reqwest::header::HeaderMap) -> Vec<(String, String)> {
    headers
        .get_all(reqwest::header::SET_COOKIE)
        .iter()
        .filter_map(|v| v.to_str().ok())
        .filter_map(|v| v.split(';').next())
        .filter_map(|pair| pair.split_once('='))
        .map(|(n, v)| (n.trim().to_string(), v.trim().to_string()))
        .collect()
}

/// A cookie by name, under its `__Host-` name or the plain one; an emptied
/// cookie (a sign-out of the other name) does not count.
fn find_cookie(cookies: &[(String, String)], name: &str) -> Option<(String, String)> {
    let host = format!("__Host-{name}");
    cookies.iter().find(|(n, v)| (*n == host || n == name) && !v.is_empty()).cloned()
}

/// Why signing in failed.
#[derive(Debug)]
pub enum SignInError {
    /// The person chose Deny in the browser.
    Denied,
    /// The browser came back with someone else's request.
    Mismatch,
    Browser(String),
    Api(wemanageit::Error),
}

impl fmt::Display for SignInError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            SignInError::Denied => f.write_str("Sign-in was denied in the browser."),
            SignInError::Mismatch => f.write_str("The browser returned a different sign-in request. Try again."),
            SignInError::Browser(e) => f.write_str(e),
            SignInError::Api(wemanageit::Error::Api { status: 400, .. }) => f.write_str("The sign-in code expired or was already used. Try again."),
            SignInError::Api(wemanageit::Error::Api { status: 401, .. }) => f.write_str("The user name, password or key is not right."),
            SignInError::Api(wemanageit::Error::Api { status: 429, .. }) => f.write_str("Too many attempts. Wait a minute and try again."),
            SignInError::Api(e) => write!(f, "Sign-in failed: {e}"),
        }
    }
}

impl std::error::Error for SignInError {}

impl From<wemanageit::Error> for SignInError {
    fn from(e: wemanageit::Error) -> Self {
        SignInError::Api(e)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn makes_pkce_values() {
        let s = BrowserSignIn::new();
        assert_eq!(s.verifier.len(), 43);
        assert_eq!(s.challenge, pkce_challenge(&s.verifier));
        assert_ne!(s.state, BrowserSignIn::new().state);
        // RFC 7636 appendix B.
        assert_eq!(pkce_challenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"), "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM");
        let code = s.user_code.as_bytes();
        assert_eq!(code.len(), 7);
        assert_eq!(code[3], b'-');
        assert!(code.iter().enumerate().all(|(i, c)| i == 3 || CODE_ALPHABET.contains(c)));
        assert!(!format!("{s:?}").contains(&s.verifier));
    }

    #[test]
    fn builds_the_authorize_url() {
        let s = BrowserSignIn::new();
        let url = s.authorize_url("https://example.org/wmi", "http://127.0.0.1:49152/callback", "KYLE-PC");
        let parsed = reqwest::Url::parse(&url).unwrap();
        assert_eq!(parsed.path(), "/wmi/desktop/authorize");
        let q: std::collections::HashMap<_, _> = parsed.query_pairs().into_owned().collect();
        assert_eq!(q["redirect_uri"], "http://127.0.0.1:49152/callback");
        assert_eq!(q["code_challenge"], s.challenge);
        assert_eq!(q["code_challenge_method"], "S256");
        assert_eq!(q["state"], s.state);
        assert_eq!(q["user_code"], s.user_code);
        assert_eq!(q["device"], "KYLE-PC");
        assert!(!url.contains(&s.verifier));
    }

    #[test]
    fn reads_sign_in_cookies() {
        let mut h = reqwest::header::HeaderMap::new();
        h.append(reqwest::header::SET_COOKIE, "wmi_challenge=; Path=/; Max-Age=0".parse().unwrap());
        h.append(reqwest::header::SET_COOKIE, "__Host-wmi_challenge=abc; Path=/; HttpOnly; Secure".parse().unwrap());
        h.append(reqwest::header::SET_COOKIE, "__Host-wmi_session=tok=en; Path=/".parse().unwrap());
        let c = set_cookies(&h);
        assert_eq!(find_cookie(&c, "wmi_challenge"), Some(("__Host-wmi_challenge".into(), "abc".into())));
        assert_eq!(find_cookie(&c, "wmi_session"), Some(("__Host-wmi_session".into(), "tok=en".into())));
        assert_eq!(find_cookie(&c, "other"), None);
        let ch = CodeChallenge { address: "x".into(), cookie: ("n".into(), "secret".into()), totp: true };
        assert!(!format!("{ch:?}").contains("secret"));
    }

    #[test]
    fn reads_callbacks() {
        assert_eq!(Callback::from_query("code=abc&state=s%2B1"), Callback { code: "abc".into(), state: "s+1".into(), error: None });
        assert_eq!(Callback::from_query("error=access_denied&state=x").error.as_deref(), Some("access_denied"));
    }

    #[tokio::test]
    async fn refuses_mismatched_or_denied_callbacks() {
        let s = BrowserSignIn::new();
        let wrong = Callback { code: "c".into(), state: "other".into(), error: None };
        assert!(matches!(s.finish("https://example.invalid", "http://127.0.0.1:1/callback", &wrong).await, Err(SignInError::Mismatch)));
        let denied = Callback { error: Some("access_denied".into()), ..Default::default() };
        assert!(matches!(s.finish("https://example.invalid", "http://127.0.0.1:1/callback", &denied).await, Err(SignInError::Denied)));
    }
}
