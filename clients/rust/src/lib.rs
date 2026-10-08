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
//! [`serde_json::Value`]; use [`Client::call_as`] to deserialize into your own
//! types. The OpenAPI contract describes every body and response.

use std::fmt;
use std::time::Duration;

use serde::de::DeserializeOwned;
use serde::Deserialize;
use serde_json::Value;

mod operations;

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
    },
    /// A body could not be encoded or a response decoded.
    Json(serde_json::Error),
    /// The client was configured with an invalid address or key.
    Config(String),
    /// [`Client::wait_for_job`] gave up.
    Timeout(String),
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Error::Http(e) => write!(f, "request failed: {e}"),
            Error::Api { status, message, .. } => write!(f, "WeManageIt returned {status}: {message}"),
            Error::Json(e) => write!(f, "invalid JSON: {e}"),
            Error::Config(m) | Error::Timeout(m) => f.write_str(m),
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

/// A WeManageIt API client authenticated with an API key.
#[derive(Clone)]
pub struct Client {
    http: reqwest::Client,
    base: String,
    key: String,
}

impl Client {
    /// Creates a client for Core at `url` (such as https://manage.example.org)
    /// with an API key from Security → API keys.
    pub fn new(url: &str, api_key: &str) -> Result<Self> {
        let http = reqwest::Client::builder()
            .timeout(Duration::from_secs(60))
            .user_agent(concat!("wemanageit-rust/", env!("CARGO_PKG_VERSION")))
            .build()?;
        Self::with_http_client(url, api_key, http)
    }

    /// Creates a client using your own reqwest client, for proxies or a
    /// private CA.
    pub fn with_http_client(url: &str, api_key: &str, http: reqwest::Client) -> Result<Self> {
        let parsed = reqwest::Url::parse(url).map_err(|e| Error::Config(format!("invalid url: {e}")))?;
        if parsed.scheme() != "https" && parsed.scheme() != "http" {
            return Err(Error::Config("url must be an http or https address".into()));
        }
        if api_key.is_empty() {
            return Err(Error::Config("an API key is required".into()));
        }
        Ok(Client { http, base: url.trim_end_matches('/').to_string(), key: api_key.to_string() })
    }

    /// Sends any request to the API. Paths start with /api/.
    pub async fn call(&self, method: &str, path: &str, query: &[(&str, &str)], body: Option<Value>) -> Result<Value> {
        let method = reqwest::Method::from_bytes(method.as_bytes()).map_err(|_| Error::Config(format!("invalid method {method}")))?;
        let mut request = self
            .http
            .request(method.clone(), format!("{}{}", self.base, path))
            .bearer_auth(&self.key)
            .header("Accept", "application/json");
        if !query.is_empty() {
            request = request.query(query);
        }
        if method != reqwest::Method::GET {
            request = request.header("X-WMI-Request", "1");
        }
        if let Some(body) = body {
            request = request.json(&body);
        }
        let response = request.send().await?;
        let status = response.status();
        let text = response.text().await?;
        let data: Value = if text.is_empty() {
            Value::Null
        } else {
            serde_json::from_str(&text).unwrap_or(Value::String(text))
        };
        if !status.is_success() {
            let message = data
                .get("error")
                .and_then(Value::as_str)
                .map(str::to_string)
                .unwrap_or_else(|| status.canonical_reason().unwrap_or("request failed").to_string());
            return Err(Error::Api { status: status.as_u16(), message, body: data });
        }
        Ok(data)
    }

    /// Like [`Client::call`], deserializing the response into `T`.
    pub async fn call_as<T: DeserializeOwned>(&self, method: &str, path: &str, query: &[(&str, &str)], body: Option<Value>) -> Result<T> {
        Ok(serde_json::from_value(self.call(method, path, query, body).await?)?)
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

/// Fills `{name}` path parameters, percent-encoding each value.
fn path(template: &str, params: &[(&str, &str)]) -> String {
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
    #[test]
    fn encodes_path_parameters() {
        assert_eq!(super::path("/api/stacks/{id}/{action}", &[("id", "a b/c"), ("action", "deploy")]), "/api/stacks/a%20b%2Fc/deploy");
    }
}
