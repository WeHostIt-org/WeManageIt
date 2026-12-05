//! WeManageIt Desktop's core: everything the app does that is not drawing.
//!
//! - [`server`] checks an address: HTTPS, server version and API
//!   compatibility.
//! - [`signin`] signs in through the system browser (a loopback redirect
//!   with PKCE), with a password, or with an API key.
//! - [`models`] holds the API shapes the app reads; [`ops`] those of the
//!   Operations pages (Backups, Status, Incidents, Change Calendar, Approvals).
//! - [`fleets`] has the Fleets page's shapes, without variables.
//! - [`live`] routes `/api/events` updates to the views that show them.
//! - [`settings`] keeps saved servers and preferences; never secrets.
//! - [`edition`] says which of WeManageIt's modules a server serves.

pub mod edition;
pub mod fleets;
pub mod live;
pub mod models;
pub mod ops;
pub mod server;
pub mod settings;
pub mod signin;

pub use wemanageit;

/// This app's version; WeManageIt Core and the app share a release train.
pub const APP_VERSION: &str = env!("CARGO_PKG_VERSION");

/// The User-Agent the app sends, which the sessions list shows:
/// `WeManageIt-Desktop/0.1.0 (windows)`.
pub fn user_agent() -> String {
    format!("WeManageIt-Desktop/{APP_VERSION} ({})", os_name())
}

/// The operating system as the authorize page names it.
pub fn os_name() -> &'static str {
    if cfg!(target_os = "windows") {
        "windows"
    } else if cfg!(target_os = "macos") {
        "macos"
    } else {
        "linux"
    }
}

/// The reqwest client the app uses for one server: its user agent, the
/// system trust store and a 60-second timeout (streams extend it).
pub fn http_client() -> wemanageit::Result<reqwest::Client> {
    Ok(reqwest::Client::builder()
        .user_agent(user_agent())
        .timeout(std::time::Duration::from_secs(60))
        .connect_timeout(std::time::Duration::from_secs(15))
        .https_only(false)
        .build()?)
}
