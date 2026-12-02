//! Official Rust client for the WeManageIt API.
//!
//! ```no_run
//! # async fn run() -> wemanageit::Result<()> {
//! let wmi = wemanageit::Client::new("https://manage.example.org", "wmi_…")?;
//! let environments = wmi.list_environments(&[]).await?;
//! let job: wemanageit::Job = wmi.call_as("POST", "/api/stacks/ID/deploy", &[], None).await?;
//! let finished = wmi.wait_for_job(&job.id, std::time::Duration::from_secs(600)).await?;
//! println!("{} environments, deploy {}", environments.as_array().map_or(0, Vec::len), finished.state);
//! # Ok(()) }
//! ```
//!
//! Every API operation is a method named as in `wmi call`, in snake case
//! (`listEnvironments` is [`Client::list_environments`]). Responses are
//! [`serde_json::Value`]; use [`Client::call_as`] with your own type, or one
//! from `models` (the `models` feature), to deserialize them. The OpenAPI contract describes every body and
//! response.
//!
//! A client signs in with an API key ([`Client::new`]) or, for apps that a
//! person signs in to such as WeManageIt Desktop, with a session
//! ([`Auth::Session`]). [`Client::events`] reads Server-Sent Events and
//! [`Client::follow_changes`] follows live updates; with the `websocket`
//! feature, [`Client::websocket`] opens the WebSocket API and terminals.

use std::fmt;
use std::sync::{Arc, RwLock};
use std::time::Duration;

use reqwest::header::{HeaderMap, HeaderValue, SET_COOKIE};
use serde::de::DeserializeOwned;
use serde::Deserialize;
use serde_json::Value;

mod events;
#[cfg(feature = "models")]
pub mod models;
mod operations;
#[cfg(feature = "websocket")]
mod ws;

pub use events::{EventParser, EventStream, LiveChange, LiveStream, LiveUpdate, ServerEvent};
#[cfg(feature = "websocket")]
pub use ws::{tokio_tungstenite, WebSocket, PROTOCOL, TERMINAL_PROTOCOL};

/// A WeManageIt execution, as returned by queued operations.
#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Job {
    pub id: String,
    /// pending, running, succeeded, failed or cancelled.
    pub state: String,
    #[serde(default)]
    pub kind: String,
    #[serde(default)]
    pub label: String,
    #[serde(default)]
    pub output: String,
}

/// Errors from the client.
#[derive(Debug)]
pub enum Error {
    /// The request could not be sent or the response read.
    Http(reqwest::Error),
    /// WeManageIt rejected the request.
    Api {
        status: u16,
        message: String,
        body: Value,
        /// The server's ID for the request, for support: the body's
        /// `request_id`, else the `X-Request-ID` header; `None` when it
        /// sent neither.
        request_id: Option<String>,
    },
    /// A body could not be encoded or a response decoded.
    Json(serde_json::Error),
    /// The client was configured with an invalid address or key.
    Config(String),
    /// [`Client::wait_for_job`] gave up.
    Timeout(String),
    /// A WebSocket could not be opened or used.
    #[cfg(feature = "websocket")]
    WebSocket(Box<tokio_tungstenite::tungstenite::Error>),
}

impl Error {
    /// The HTTP status of an API error.
    pub fn status(&self) -> Option<u16> {
        match self {
            Error::Api { status, .. } => Some(*status),
            _ => None,
        }
    }

    /// Whether WeManageIt asked for a fresh confirmation (step-up) before
    /// this operation: a 403 whose body has `stepUp`.
    pub fn needs_step_up(&self) -> bool {
        matches!(self, Error::Api { status: 403, body, .. } if body.get("stepUp").is_some())
    }

    /// The server's ID for a rejected request, when it sent one.
    pub fn request_id(&self) -> Option<&str> {
        match self {
            Error::Api { request_id, .. } => request_id.as_deref(),
            _ => None,
        }
    }
}

/// A rejected request's ID: the body's `request_id`, else the
/// `X-Request-ID` header, else `None`. Blank values count as absent.
pub fn request_id_of(body: &Value, header: Option<&str>) -> Option<String> {
    body.get("request_id")
        .and_then(Value::as_str)
        .map(str::trim)
        .filter(|x| !x.is_empty())
        .or_else(|| header.map(str::trim).filter(|x| !x.is_empty()))
        .map(str::to_string)
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Error::Http(e) => write!(f, "request failed: {e}"),
            Error::Api { status, message, .. } => write!(f, "WeManageIt returned {status}: {message}"),
            Error::Json(e) => write!(f, "invalid JSON: {e}"),
            Error::Config(m) | Error::Timeout(m) => f.write_str(m),
            #[cfg(feature = "websocket")]
            Error::WebSocket(e) => write!(f, "WebSocket failed: {e}"),
        }
    }
}

impl std::error::Error for Error {}

impl From<reqwest::Error> for Error {
    fn from(e: reqwest::Error) -> Self {
        Error::Http(e)
    }
}

impl From<serde_json::Error> for Error {
    fn from(e: serde_json::Error) -> Self {
        Error::Json(e)
    }
}

pub type Result<T> = std::result::Result<T, Error>;

/// How a client proves who it is.
///
/// Its `Debug` output never shows the secret.
#[derive(Clone, PartialEq, Eq)]
pub enum Auth {
    /// No credentials, for public operations such as `GET /api/auth/status`
    /// and `POST /api/auth/desktop/token`.
    None,
    /// An API key from Security → API keys, sent as a bearer token.
    ApiKey(String),
    /// A sign-in session, sent as the cookie `cookie` (such as
    /// `__Host-wmi_session`). Every session rule applies as in the browser:
    /// step-up, role checks and session policy lifetimes. WeManageIt rotates
    /// the token after a step-up or a role change; the client follows and
    /// reports it to [`Client::on_session_rotated`].
    Session { cookie: String, token: String },
}

impl fmt::Debug for Auth {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Auth::None => f.write_str("Auth::None"),
            Auth::ApiKey(_) => f.write_str("Auth::ApiKey(<redacted>)"),
            Auth::Session { cookie, .. } => write!(f, "Auth::Session {{ cookie: {cookie:?}, token: <redacted> }}"),
        }
    }
}

type Rotated = Arc<dyn Fn(&Auth) + Send + Sync>;

/// A WeManageIt API client.
///
/// Clones share their credentials, so a rotated session token reaches every
/// clone.
#[derive(Clone)]
pub struct Client {
    http: reqwest::Client,
    base: String,
    auth: Arc<RwLock<Auth>>,
    rotated: Option<Rotated>,
}

impl fmt::Debug for Client {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Client").field("base", &self.base).field("auth", &self.auth()).finish()
    }
}

/// The reqwest client [`Client::new`] uses: a 60-second timeout per request
/// (streams extend it) and the client's user agent.
pub fn default_http_client() -> Result<reqwest::Client> {
    Ok(reqwest::Client::builder()
        .timeout(Duration::from_secs(60))
        .user_agent(concat!("wemanageit-rust/", env!("CARGO_PKG_VERSION")))
        .build()?)
}

impl Client {
    /// Creates a client for Core at `url` (such as https://manage.example.org)
    /// with an API key from Security → API keys.
    pub fn new(url: &str, api_key: &str) -> Result<Self> {
        Self::with_http_client(url, api_key, default_http_client()?)
    }

    /// Creates a client using your own reqwest client, for proxies or a
    /// private CA.
    pub fn with_http_client(url: &str, api_key: &str, http: reqwest::Client) -> Result<Self> {
        if api_key.is_empty() {
            return Err(Error::Config("an API key is required".into()));
        }
        Self::with_auth(url, Auth::ApiKey(api_key.to_string()), http)
    }

    /// Creates a client with no credentials, for public operations.
    pub fn public(url: &str) -> Result<Self> {
        Self::with_auth(url, Auth::None, default_http_client()?)
    }

    /// Creates a client with any kind of credentials and your own reqwest
    /// client.
    pub fn with_auth(url: &str, auth: Auth, http: reqwest::Client) -> Result<Self> {
        let parsed = reqwest::Url::parse(url).map_err(|e| Error::Config(format!("invalid url: {e}")))?;
        if parsed.scheme() != "https" && parsed.scheme() != "http" {
            return Err(Error::Config("url must be an http or https address".into()));
        }
        match &auth {
            Auth::ApiKey(key) if key.is_empty() => return Err(Error::Config("an API key is required".into())),
            Auth::Session { cookie, token } => {
                if cookie.is_empty() || !cookie.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-') {
                    return Err(Error::Config("invalid session cookie name".into()));
                }
                if token.is_empty() || HeaderValue::from_str(token).is_err() || token.contains([';', ' ']) {
                    return Err(Error::Config("invalid session token".into()));
                }
            }
            _ => {}
        }
        Ok(Client { http, base: url.trim_end_matches('/').to_string(), auth: Arc::new(RwLock::new(auth)), rotated: None })
    }

    /// Calls `f` with the new credentials whenever WeManageIt rotates the
    /// session token, so the caller can store it (in the OS keychain, never
    /// in a file).
    pub fn on_session_rotated(mut self, f: impl Fn(&Auth) + Send + Sync + 'static) -> Self {
        self.rotated = Some(Arc::new(f));
        self
    }

    /// The server address, without a trailing slash.
    pub fn base_url(&self) -> &str {
        &self.base
    }

    /// The current credentials.
    pub fn auth(&self) -> Auth {
        self.auth.read().map(|a| a.clone()).unwrap_or(Auth::None)
    }

    /// Replaces the credentials, such as after signing in.
    pub fn set_auth(&self, auth: Auth) {
        if let Ok(mut current) = self.auth.write() {
            *current = auth;
        }
    }

    /// The headers that authenticate a request: `Authorization` for an API
    /// key, `Cookie` and `Origin` for a session (cookie clients must send a
    /// matching Origin on WebSockets).
    pub fn auth_headers(&self) -> HeaderMap {
        let mut headers = HeaderMap::new();
        match self.auth() {
            Auth::None => {}
            Auth::ApiKey(key) => {
                if let Ok(mut v) = HeaderValue::from_str(&format!("Bearer {key}")) {
                    v.set_sensitive(true);
                    headers.insert(reqwest::header::AUTHORIZATION, v);
                }
            }
            Auth::Session { cookie, token } => {
                if let Ok(mut v) = HeaderValue::from_str(&format!("{cookie}={token}")) {
                    v.set_sensitive(true);
                    headers.insert(reqwest::header::COOKIE, v);
                }
                if let Ok(v) = HeaderValue::from_str(&self.base) {
                    headers.insert(reqwest::header::ORIGIN, v);
                }
            }
        }
        headers
    }

    /// Sends a request and returns the response once its status is a
    /// success; other statuses become [`Error::Api`].
    async fn send(
        &self,
        method: &str,
        path: &str,
        query: &[(&str, &str)],
        body: Option<Value>,
        headers: &[(&str, &str)],
        stream: bool,
    ) -> Result<reqwest::Response> {
        let method = reqwest::Method::from_bytes(method.as_bytes()).map_err(|_| Error::Config(format!("invalid method {method}")))?;
        let mut request = self
            .http
            .request(method.clone(), format!("{}{}", self.base, path))
            .headers(self.auth_headers())
            .header("Accept", if stream { "text/event-stream" } else { "application/json" });
        if stream {
            // Streams stay open far longer than an ordinary request.
            request = request.timeout(Duration::from_secs(24 * 60 * 60));
        }
        if !query.is_empty() {
            request = request.query(query);
        }
        if method != reqwest::Method::GET {
            request = request.header("X-WMI-Request", "1");
        }
        for (name, value) in headers {
            request = request.header(*name, *value);
        }
        if let Some(body) = body {
            request = request.json(&body);
        }
        let response = request.send().await?;
        self.follow_rotation(response.headers());
        let status = response.status();
        if status.is_success() {
            return Ok(response);
        }
        let header = response.headers().get("x-request-id").and_then(|v| v.to_str().ok()).map(str::to_string);
        let text = response.text().await?;
        let data: Value = if text.is_empty() { Value::Null } else { serde_json::from_str(&text).unwrap_or(Value::String(text)) };
        let message = data
            .get("error")
            .and_then(Value::as_str)
            .map(str::to_string)
            .unwrap_or_else(|| status.canonical_reason().unwrap_or("request failed").to_string());
        let request_id = request_id_of(&data, header.as_deref());
        Err(Error::Api { status: status.as_u16(), message, body: data, request_id })
    }

    /// Takes a rotated session token from Set-Cookie.
    fn follow_rotation(&self, headers: &HeaderMap) {
        let Auth::Session { cookie, token } = self.auth() else { return };
        for value in headers.get_all(SET_COOKIE) {
            let Ok(value) = value.to_str() else { continue };
            let Some((name, rest)) = value.split_once('=') else { continue };
            if name.trim() != cookie {
                continue;
            }
            let next = rest.split(';').next().unwrap_or("").trim();
            if next.is_empty() || next == token {
                continue;
            }
            let auth = Auth::Session { cookie: cookie.clone(), token: next.to_string() };
            self.set_auth(auth.clone());
            if let Some(f) = &self.rotated {
                f(&auth);
            }
        }
    }

    /// Passes a request through as it is and returns the response whatever
    /// its status, following session rotation like any call. `path` starts
    /// with / and may carry a query. The session is added here; Cookie,
    /// Authorization, Origin and Host in `headers` are ignored, so a caller
    /// cannot replace it. WeManageIt Desktop shows the web app through this.
    pub async fn passthrough(&self, method: &str, path: &str, headers: &[(String, String)], body: Vec<u8>) -> Result<Passthrough> {
        if !path.starts_with('/') || path.starts_with("//") {
            return Err(Error::Config("the path must start with a single /".into()));
        }
        let method = reqwest::Method::from_bytes(method.as_bytes()).map_err(|_| Error::Config(format!("invalid method {method}")))?;
        let mut request = self.http.request(method, format!("{}{}", self.base, path)).headers(self.auth_headers());
        for (name, value) in headers {
            if matches!(name.to_ascii_lowercase().as_str(), "cookie" | "authorization" | "origin" | "host") {
                continue;
            }
            request = request.header(name.as_str(), value.as_str());
        }
        if !body.is_empty() {
            request = request.body(body);
        }
        let response = request.send().await?;
        self.follow_rotation(response.headers());
        let status = response.status().as_u16();
        let headers = response.headers().clone();
        let body = response.bytes().await?.to_vec();
        Ok(Passthrough { status, headers, body })
    }

    /// Sends any request to the API. Paths start with /api/.
    pub async fn call(&self, method: &str, path: &str, query: &[(&str, &str)], body: Option<Value>) -> Result<Value> {
        self.call_with_headers(method, path, query, body, &[]).await
    }

    /// Like [`Client::call`], with extra headers, such as `X-WMI-Step-Up`
    /// carrying a step-up proof.
    pub async fn call_with_headers(
        &self,
        method: &str,
        path: &str,
        query: &[(&str, &str)],
        body: Option<Value>,
        headers: &[(&str, &str)],
    ) -> Result<Value> {
        let response = self.send(method, path, query, body, headers, false).await?;
        let text = response.text().await?;
        Ok(if text.is_empty() { Value::Null } else { serde_json::from_str(&text).unwrap_or(Value::String(text)) })
    }

    /// Like [`Client::call`], deserializing the response into `T`, such as a
    /// type from `models` (the `models` feature).
    pub async fn call_as<T: DeserializeOwned>(&self, method: &str, path: &str, query: &[(&str, &str)], body: Option<Value>) -> Result<T> {
        Ok(serde_json::from_value(self.call(method, path, query, body).await?)?)
    }

    /// Downloads a file with a GET, such as `/api/desktop/release/file`,
    /// following session rotation like any call. It takes the long timeout
    /// streams have, since files can be large.
    pub async fn download(&self, path: &str, query: &[(&str, &str)]) -> Result<Vec<u8>> {
        let response = self.send("GET", path, query, None, &[], true).await?;
        Ok(response.bytes().await?.to_vec())
    }

    /// Opens a Server-Sent Events stream, such as `/api/jobs/{id}/events`.
    pub async fn events(&self, path: &str, query: &[(&str, &str)]) -> Result<EventStream> {
        Ok(EventStream::new(self.send("GET", path, query, None, &[], true).await?))
    }

    /// Follows `/api/events`: what changed, so open views can refetch. The
    /// server ends the stream now and then; reconnect after
    /// [`LiveStream::retry`] and refetch everything, as after
    /// [`LiveUpdate::Resync`].
    pub async fn follow_changes(&self) -> Result<LiveStream> {
        Ok(LiveStream::new(self.events("/api/events", &[]).await?))
    }

    /// Waits for a queued execution to finish and returns its final state.
    pub async fn wait_for_job(&self, id: &str, timeout: Duration) -> Result<Job> {
        let deadline = tokio::time::Instant::now() + timeout;
        loop {
            let job: Job = self.call_as("GET", &path("/api/jobs/{id}", &[("id", id)]), &[], None).await?;
            if job.state != "pending" && job.state != "running" {
                return Ok(job);
            }
            if tokio::time::Instant::now() >= deadline {
                return Err(Error::Timeout(format!("timed out waiting for execution {id}")));
            }
            tokio::time::sleep(Duration::from_secs(1)).await;
        }
    }
}

/// A response from [`Client::passthrough`]: any status, its headers and body.
pub struct Passthrough {
    pub status: u16,
    pub headers: HeaderMap,
    pub body: Vec<u8>,
}

/// Fills `{name}` path parameters, percent-encoding each value.
pub fn path(template: &str, params: &[(&str, &str)]) -> String {
    let mut out = template.to_string();
    for (name, value) in params {
        let encoded: String = value
            .bytes()
            .map(|b| match b {
                b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'_' | b'.' | b'~' => (b as char).to_string(),
                _ => format!("%{b:02X}"),
            })
            .collect();
        out = out.replace(&format!("{{{name}}}"), &encoded);
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn encodes_path_parameters() {
        assert_eq!(path("/api/stacks/{id}/{action}", &[("id", "a b/c"), ("action", "deploy")]), "/api/stacks/a%20b%2Fc/deploy");
    }

    #[test]
    fn never_shows_secrets() {
        let session = Auth::Session { cookie: "__Host-wmi_session".into(), token: "secret-token".into() };
        assert!(!format!("{session:?}").contains("secret-token"));
        assert!(!format!("{:?}", Auth::ApiKey("wmi_secret".into())).contains("wmi_secret"));
        let client = Client::with_auth("https://manage.example.org", session, default_http_client().unwrap()).unwrap();
        assert!(!format!("{client:?}").contains("secret-token"));
    }

    #[test]
    fn rejects_bad_sessions() {
        let http = default_http_client().unwrap();
        for (cookie, token) in [("", "t"), ("a b", "t"), ("wmi_session", ""), ("wmi_session", "a;b")] {
            let auth = Auth::Session { cookie: cookie.into(), token: token.into() };
            assert!(matches!(Client::with_auth("https://x.example", auth, http.clone()), Err(Error::Config(_))), "{cookie} {token}");
        }
    }

    #[test]
    fn follows_rotated_sessions() {
        let seen = Arc::new(RwLock::new(Vec::new()));
        let log = seen.clone();
        let auth = Auth::Session { cookie: "wmi_session".into(), token: "old".into() };
        let client = Client::with_auth("https://x.example", auth, default_http_client().unwrap())
            .unwrap()
            .on_session_rotated(move |a| log.write().unwrap().push(a.clone()));
        let mut headers = HeaderMap::new();
        headers.append(SET_COOKIE, HeaderValue::from_static("other=1; Path=/"));
        headers.append(SET_COOKIE, HeaderValue::from_static("wmi_session=new; Path=/; HttpOnly; Secure"));
        client.follow_rotation(&headers);
        let want = Auth::Session { cookie: "wmi_session".into(), token: "new".into() };
        assert_eq!(client.auth(), want);
        assert_eq!(seen.read().unwrap().as_slice(), &[want]);
        // A cleared cookie (sign-out) is not a new token.
        let mut cleared = HeaderMap::new();
        cleared.append(SET_COOKIE, HeaderValue::from_static("wmi_session=; Max-Age=0"));
        client.follow_rotation(&cleared);
        assert_eq!(seen.read().unwrap().len(), 1);
    }

    #[test]
    fn spots_step_up() {
        let e = Error::Api {
            status: 403,
            message: "Confirm it's you".into(),
            body: serde_json::json!({"error": "x", "stepUp": {"methods": ["totp"]}}),
            request_id: None,
        };
        assert!(e.needs_step_up());
        assert!(!Error::Api { status: 403, message: "no".into(), body: Value::Null, request_id: None }.needs_step_up());
    }

    #[test]
    fn request_id_prefers_the_body_then_the_header() {
        let body = serde_json::json!({"error": "x", "request_id": "body-1"});
        assert_eq!(request_id_of(&body, Some("head-1")).as_deref(), Some("body-1"));
        assert_eq!(request_id_of(&serde_json::json!({"error": "x"}), Some("head-1")).as_deref(), Some("head-1"));
        assert_eq!(request_id_of(&serde_json::json!({"request_id": "  "}), Some(" head-2 ")).as_deref(), Some("head-2"));
        assert_eq!(request_id_of(&Value::Null, None), None);
        assert_eq!(request_id_of(&Value::String("not json".into()), Some("")), None);
        let e = Error::Api { status: 500, message: "x".into(), body: Value::Null, request_id: Some("r1".into()) };
        assert_eq!(e.request_id(), Some("r1"));
        assert_eq!(Error::Config("x".into()).request_id(), None);
    }
}
