//! Web app pages inside the window (docs/DESKTOP.md, "Web pages in the
//! app"). Pages the app does not draw itself show the web app in a system
//! web view (WebView2, WKWebView or WebKitGTK) placed over the page area.
//!
//! The web view never sees the session. It loads the web app from the
//! `wmi` scheme, which this module answers by passing each request to Core
//! through the signed-in client: the client adds the session cookie and
//! keeps any rotated token. Session cookies Core sets are dropped on the
//! way back, and the page may not call the sign-in and sign-out endpoints,
//! so it can neither read the session nor end it. Any other address the
//! page navigates to opens in the system browser.
//!
//! Live updates: Core's event streams cannot pass through the scheme (a
//! scheme answer is one whole response), so the page's `EventSource` is
//! replaced by one that asks the app, over the web view's IPC channel, to
//! follow the stream; the app holds the stream to Core and hands each event
//! to the page. WebSockets (terminals, shared editing) do not reach Core
//! from the web view.

use std::cell::RefCell;
use std::collections::HashMap;
use std::sync::{Arc, RwLock};

use serde_json::{json, Value};
use wemanageit::Client;
use wry::dpi::{LogicalPosition, LogicalSize};
use wry::http::{self, HeaderMap, Response};
use wry::{Rect, WebContext, WebView, WebViewBuilder};

/// The web app's address inside the web view. Windows and Android serve
/// custom schemes as `https://<scheme>.localhost`.
#[cfg(any(windows, target_os = "android"))]
pub const ORIGIN: &str = "https://wmi.localhost";
#[cfg(not(any(windows, target_os = "android")))]
pub const ORIGIN: &str = "wmi://localhost";

/// The client the scheme answers with; empty when signed out.
pub type Shared = Arc<RwLock<Option<Client>>>;

/// Whether `url` is the web app served through the scheme.
pub fn is_own(url: &str) -> bool {
    url == ORIGIN
        || url.starts_with(&format!("{ORIGIN}/"))
        || url.starts_with(&format!("{ORIGIN}?"))
        || url.starts_with(&format!("{ORIGIN}#"))
        || url == "about:blank"
}

/// The web app's address in the web view for a page such as `/#Boards`.
pub fn own_url(page: &str) -> String {
    if page.is_empty() {
        format!("{ORIGIN}/")
    } else if page.starts_with('/') {
        format!("{ORIGIN}{page}")
    } else {
        format!("{ORIGIN}/{page}")
    }
}

/// Requests the page may not make: signing in, signing out and the other
/// session endpoints belong to the desktop app.
pub fn blocked(method: &str, path: &str) -> bool {
    path.starts_with("/api/auth/") && method != "GET" && method != "HEAD"
}

/// The request headers passed on to Core. Anything that could carry
/// credentials or change where the request goes is left out; the client
/// adds the session itself.
pub fn request_headers(headers: &HeaderMap) -> Vec<(String, String)> {
    const PASS: [&str; 8] = ["accept", "accept-language", "content-type", "if-none-match", "if-modified-since", "range", "x-wmi-request", "x-wmi-step-up"];
    headers
        .iter()
        .filter(|(name, _)| PASS.contains(&name.as_str()) || (name.as_str().starts_with("x-wmi-") && name.as_str() != "x-wmi-session"))
        .filter_map(|(name, value)| value.to_str().ok().map(|v| (name.as_str().to_string(), v.to_string())))
        .collect()
}

/// The response headers passed back to the page. Set-Cookie never is, so
/// no session reaches the web view, and a redirect to Core's own address
/// stays inside the app.
pub fn response_headers(headers: &HeaderMap, base: &str) -> Vec<(String, String)> {
    const PASS: [&str; 9] = [
        "content-type",
        "cache-control",
        "etag",
        "last-modified",
        "content-disposition",
        "content-security-policy",
        "x-content-type-options",
        "content-range",
        "accept-ranges",
    ];
    let mut out = Vec::new();
    for (name, value) in headers.iter() {
        let Ok(value) = value.to_str() else { continue };
        let name = name.as_str();
        if PASS.contains(&name) {
            out.push((name.to_string(), value.to_string()));
        } else if name == "location" {
            let local = value.strip_prefix(base).map(|rest| if rest.is_empty() { "/" } else { rest }).unwrap_or(value);
            out.push((name.to_string(), local.to_string()));
        }
    }
    out
}

fn answer(status: u16, kind: &str, body: Vec<u8>) -> Response<Vec<u8>> {
    Response::builder().status(status).header("content-type", kind).body(body).unwrap_or_else(|_| Response::new(Vec::new()))
}

fn error(status: u16, message: &str) -> Response<Vec<u8>> {
    answer(status, "application/json", json!({ "error": message }).to_string().into_bytes())
}

/// Answers one request from the web view by passing it to Core.
pub async fn proxy(client: Option<Client>, request: http::Request<Vec<u8>>) -> Response<Vec<u8>> {
    let Some(client) = client else { return error(503, "WeManageIt Desktop is not signed in.") };
    let method = request.method().as_str().to_string();
    let path = request.uri().path_and_query().map(|p| p.as_str().to_string()).unwrap_or_else(|| "/".into());
    if blocked(&method, &path) {
        return error(403, "Signing in and out is done by WeManageIt Desktop.");
    }
    // A stream would never finish as one answer; streams go through the
    // bridge instead.
    let accept = request.headers().get("accept").and_then(|v| v.to_str().ok()).unwrap_or("");
    if accept.contains("text/event-stream") {
        return error(501, "Event streams reach the page through WeManageIt Desktop.");
    }
    let headers = request_headers(request.headers());
    match client.passthrough(&method, &path, &headers, request.into_body()).await {
        Ok(r) => {
            let mut b = Response::builder().status(r.status);
            for (name, value) in response_headers(&r.headers, client.base_url()) {
                b = b.header(name, value);
            }
            b.body(r.body).unwrap_or_else(|_| error(502, "The server's answer could not be read."))
        }
        Err(_) => error(502, "Could not reach the server."),
    }
}

/// The desktop's appearance and accessibility settings as the web page
/// takes them (web/src/lib/embed.ts, `EmbedHost`), so a page shown in the
/// app matches the app.
#[derive(Debug, Clone, PartialEq)]
pub struct Look {
    pub dark: bool,
    pub contrast: bool,
    pub help: bool,
    /// "auto", "minimal", "balanced" or "full".
    pub motion: &'static str,
    /// "compact", "comfortable" or "roomy".
    pub density: &'static str,
    /// One of wmi_desktop_core::settings::COLOUR_VISIONS.
    pub colour_vision: &'static str,
    pub bolder_text: bool,
    /// The web's root text size in pixels: 16, 18 or 20.
    pub text_size: u32,
    /// The Easier-To-Read Font (Lexend Exa).
    pub easy_font: bool,
}

impl Default for Look {
    fn default() -> Look {
        Look {
            dark: true,
            contrast: false,
            help: false,
            motion: "auto",
            density: "comfortable",
            colour_vision: "standard",
            bolder_text: false,
            text_size: 16,
            easy_font: false,
        }
    }
}

impl Look {
    fn json(&self) -> Value {
        json!({
            "theme": if self.dark { "dark" } else { "light" },
            "contrast": if self.contrast { "more" } else { "standard" },
            "help": self.help,
            "motion": self.motion,
            "density": self.density,
            "colourVision": self.colour_vision,
            "bolderText": self.bolder_text,
            "textSize": self.text_size,
            "easyFont": self.easy_font,
        })
    }
}

/// The script run before the web app on every page: it tells the web app
/// it is embedded (page, appearance), and replaces `EventSource` with one
/// the app feeds.
pub fn init_script(page: &str, look: &Look) -> String {
    let mut host = look.json();
    host["page"] = json!(page);
    format!("(function(){{var host={host};{BRIDGE}}})();")
}

/// The call that updates an open page's appearance (the bridge's setLook).
fn set_look_script(look: &Look) -> String {
    format!("window.__WMI_EMBED__&&window.__WMI_EMBED__.setLook({})", look.json())
}

const BRIDGE: &str = r#"
if (window.top !== window) return;
var post = function (m) { try { window.ipc.postMessage(JSON.stringify(m)); } catch (e) {} };
var streams = new Map(), next = 1;
function Bridged(url) {
  var u = new URL(url, location.href);
  this.url = u.href; this.readyState = 0; this.withCredentials = true;
  this.onopen = null; this.onmessage = null; this.onerror = null;
  this._l = {}; this._id = next++;
  streams.set(this._id, this);
  if (u.origin !== location.origin) { var self = this; setTimeout(function () { self.readyState = 2; streams.delete(self._id); self._emit("error", ""); }, 0); return; }
  post({ op: "events", id: this._id, path: u.pathname + u.search });
}
Bridged.CONNECTING = 0; Bridged.OPEN = 1; Bridged.CLOSED = 2;
Bridged.prototype.addEventListener = function (t, f) { (this._l[t] = this._l[t] || []).push(f); };
Bridged.prototype.removeEventListener = function (t, f) { var l = this._l[t]; if (l) this._l[t] = l.filter(function (x) { return x !== f; }); };
Bridged.prototype.close = function () { if (this.readyState === 2) return; this.readyState = 2; streams.delete(this._id); post({ op: "close", id: this._id }); };
Bridged.prototype._emit = function (t, data) {
  var e = new MessageEvent(t, { data: data });
  if (t === "open") { this.readyState = 1; if (this.onopen) this.onopen(e); }
  if (t === "error" && this.onerror) this.onerror(e);
  if (t === "message" && this.onmessage) this.onmessage(e);
  (this._l[t] || []).slice().forEach(function (f) { f(e); });
};
window.EventSource = Bridged;
host.desktop = true;
host.deliver = function (id, t, data) { var s = streams.get(id); if (s) s._emit(t, data); };
host.ended = function (id) { var s = streams.get(id); if (!s) return; s.readyState = 2; streams.delete(id); s._emit("error", ""); };
host.setLook = function (look) { for (var k in look) host[k] = look[k]; window.dispatchEvent(new CustomEvent("wmi-embed-theme")); };
window.__WMI_EMBED__ = host;
post({ op: "reset" });
"#;

/// What the page asked for over IPC.
#[derive(Debug, PartialEq)]
pub enum Ask {
    /// A new page loaded: its streams from before are gone.
    Reset,
    /// Follow the event stream at a path under /api/.
    Events(u64, String),
    Close(u64),
}

pub fn parse_ask(body: &str) -> Option<Ask> {
    let v: Value = serde_json::from_str(body).ok()?;
    let id = v["id"].as_u64();
    match v["op"].as_str()? {
        "reset" => Some(Ask::Reset),
        "events" => {
            let path = v["path"].as_str()?;
            (path.starts_with("/api/") && !path.starts_with("//")).then_some(()).and(id).map(|id| Ask::Events(id, path.to_string()))
        }
        "close" => Some(Ask::Close(id?)),
        _ => None,
    }
}

/// The web view and what it holds.
pub struct Pane {
    view: WebView,
    // Kept for the web view's lifetime (its data folder).
    _context: WebContext,
    pub client: Shared,
    pub streams: RefCell<HashMap<u64, tokio::task::AbortHandle>>,
    /// The page shown, as given to [`own_url`].
    pub page: RefCell<String>,
}

impl Pane {
    /// Makes the web view as a child of `window`, hidden until placed.
    /// `on_ask` gets each IPC message, on the UI thread.
    pub fn new(
        window: &impl wry::raw_window_handle::HasWindowHandle,
        data_dir: Option<std::path::PathBuf>,
        rt: tokio::runtime::Handle,
        look: &Look,
        page: &str,
        on_ask: impl Fn(Ask) + 'static,
    ) -> wry::Result<Pane> {
        let client: Shared = Arc::default();
        let mut context = WebContext::new(data_dir);
        let shared = client.clone();
        let builder = WebViewBuilder::new_with_web_context(&mut context)
            .with_visible(false)
            .with_background_color(if look.dark { (15, 18, 21, 255) } else { (243, 245, 247, 255) })
            .with_initialization_script(init_script(page, look))
            .with_asynchronous_custom_protocol("wmi".into(), move |_id, request, responder| {
                let client = shared.read().ok().and_then(|c| c.clone());
                rt.spawn(async move { responder.respond(proxy(client, request).await) });
            })
            .with_navigation_handler(|url| {
                if is_own(&url) {
                    return true;
                }
                let _ = wmi_desktop_platform::open_url(&url);
                false
            })
            .with_new_window_req_handler(|url, _| {
                if !is_own(&url) {
                    let _ = wmi_desktop_platform::open_url(&url);
                }
                wry::NewWindowResponse::Deny
            })
            .with_ipc_handler(move |request| {
                if let Some(ask) = parse_ask(request.body()) {
                    on_ask(ask);
                }
            })
            .with_devtools(cfg!(debug_assertions))
            .with_url(own_url(page));
        #[cfg(windows)]
        let builder = {
            use wry::WebViewBuilderExtWindows;
            builder.with_https_scheme(true)
        };
        let view = builder.build_as_child(window)?;
        Ok(Pane { view, _context: context, client, streams: RefCell::default(), page: RefCell::new(page.to_string()) })
    }

    pub fn show(&self, page: &str) {
        *self.page.borrow_mut() = page.to_string();
        let _ = self.view.load_url(&own_url(page));
    }

    pub fn reload(&self) {
        let _ = self.view.reload();
    }

    pub fn back(&self) {
        let _ = self.view.evaluate_script("history.back()");
    }

    pub fn place(&self, x: f32, y: f32, w: f32, h: f32) {
        let _ = self.view.set_bounds(Rect {
            position: LogicalPosition::new(x as f64, y as f64).into(),
            size: LogicalSize::new(w.max(1.0) as f64, h.max(1.0) as f64).into(),
        });
    }

    pub fn set_visible(&self, visible: bool) {
        let _ = self.view.set_visible(visible);
    }

    /// Hands the page the app's appearance; it applies it at once.
    pub fn set_look(&self, look: &Look) {
        let _ = self.view.evaluate_script(&set_look_script(look));
    }

    /// Hands one event of stream `id` to the page.
    pub fn deliver(&self, id: u64, kind: &str, data: &str) {
        let _ = self.view.evaluate_script(&format!("window.__WMI_EMBED__&&window.__WMI_EMBED__.deliver({id},{},{})", json!(kind), json!(data)));
    }

    /// Tells the page stream `id` ended; it reconnects as after any drop.
    pub fn ended(&self, id: u64) {
        self.streams.borrow_mut().remove(&id);
        let _ = self.view.evaluate_script(&format!("window.__WMI_EMBED__&&window.__WMI_EMBED__.ended({id})"));
    }

    pub fn stop_streams(&self) {
        for (_, h) in self.streams.borrow_mut().drain() {
            h.abort();
        }
    }

    /// Signed out or switched server: the page and its streams go.
    pub fn forget(&self) {
        self.stop_streams();
        if let Ok(mut c) = self.client.write() {
            *c = None;
        }
        self.set_visible(false);
        let _ = self.view.load_url("about:blank");
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_the_app_itself_is_own() {
        assert!(is_own(&format!("{ORIGIN}/#Boards")));
        assert!(is_own(&format!("{ORIGIN}/")));
        assert!(!is_own(&format!("{ORIGIN}.evil.example/")));
        assert!(!is_own("https://grafana.lan/"));
        assert_eq!(own_url("/#Boards"), format!("{ORIGIN}/#Boards"));
        assert_eq!(own_url(""), format!("{ORIGIN}/"));
    }

    #[test]
    fn the_page_cannot_sign_in_or_out() {
        assert!(blocked("POST", "/api/auth/logout"));
        assert!(blocked("POST", "/api/auth/login"));
        assert!(!blocked("GET", "/api/auth/status"));
        assert!(!blocked("POST", "/api/stacks/s1/deploy"));
    }

    #[test]
    fn no_credentials_pass_either_way() {
        let mut h = HeaderMap::new();
        h.insert("cookie", "wmi_session=abc".parse().unwrap());
        h.insert("authorization", "Bearer abc".parse().unwrap());
        h.insert("origin", "https://wmi.localhost".parse().unwrap());
        h.insert("content-type", "application/json".parse().unwrap());
        h.insert("x-wmi-request", "1".parse().unwrap());
        let names: Vec<String> = request_headers(&h).into_iter().map(|(n, _)| n).collect();
        assert_eq!(names.len(), 2);
        assert!(names.contains(&"content-type".to_string()) && names.contains(&"x-wmi-request".to_string()));

        let mut r = HeaderMap::new();
        r.insert("set-cookie", "__Host-wmi_session=next; Path=/".parse().unwrap());
        r.insert("content-type", "text/html".parse().unwrap());
        r.insert("location", "https://core.example/#Boards".parse().unwrap());
        let out = response_headers(&r, "https://core.example");
        assert!(out.iter().all(|(n, _)| n != "set-cookie"));
        assert!(out.contains(&("location".to_string(), "/#Boards".to_string())));
    }

    #[test]
    fn reads_what_the_page_asks() {
        assert_eq!(parse_ask(r#"{"op":"events","id":3,"path":"/api/events"}"#), Some(Ask::Events(3, "/api/events".into())));
        assert_eq!(parse_ask(r#"{"op":"events","id":3,"path":"https://evil.example/x"}"#), None);
        assert_eq!(parse_ask(r#"{"op":"close","id":3}"#), Some(Ask::Close(3)));
        assert_eq!(parse_ask(r#"{"op":"reset"}"#), Some(Ask::Reset));
        assert_eq!(parse_ask("nonsense"), None);
    }

    #[test]
    fn the_script_carries_no_secrets() {
        let s = init_script("/#Boards", &Look::default());
        assert!(s.contains("\"theme\":\"dark\"") && s.contains("EventSource"));
        assert!(!s.to_lowercase().contains("cookie"));
    }

    #[test]
    fn the_page_gets_every_setting() {
        let look = Look {
            dark: false,
            contrast: true,
            help: true,
            motion: "minimal",
            density: "roomy",
            colour_vision: "tritan",
            bolder_text: true,
            text_size: 20,
            easy_font: true,
        };
        let s = init_script("/#Boards", &look);
        for part in [
            "\"page\":\"/#Boards\"",
            "\"theme\":\"light\"",
            "\"contrast\":\"more\"",
            "\"help\":true",
            "\"motion\":\"minimal\"",
            "\"density\":\"roomy\"",
            "\"colourVision\":\"tritan\"",
            "\"bolderText\":true",
            "\"textSize\":20",
            "\"easyFont\":true",
        ] {
            assert!(s.contains(part), "{part}");
        }
        let live = set_look_script(&look);
        assert!(live.starts_with("window.__WMI_EMBED__&&window.__WMI_EMBED__.setLook({") && live.contains("\"density\":\"roomy\""));
        assert!(!live.contains("page"));
    }
}
