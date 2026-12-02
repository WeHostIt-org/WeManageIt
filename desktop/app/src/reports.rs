//! Client error reports, as the web's: a panic or an unexpected failure (a
//! server error, or an answer the app could not read) goes to the signed-in
//! server's `POST /api/client-errors`, so an administrator can see what
//! broke. Reporting never blocks or crashes the app:
//!
//! - only while signed in with a session (an API key sign-in sends none);
//! - identical errors go once, and at most [`MAX_PER_RUN`] go per run;
//! - a 404 (a server without the endpoint) turns reporting off for the run,
//!   silently; any other failure to send is ignored;
//! - no personal data: addresses, e-mail addresses, home folders and long
//!   tokens are stripped ([`strip`]), the area is a page name, and the user
//!   agent is the app's name, version and operating system.

use std::collections::HashSet;
use std::sync::{Mutex, MutexGuard};
use std::time::Duration;

use serde_json::{Map, Value};
use wemanageit::{Auth, Client, Error};

/// The most reports one run sends.
pub const MAX_PER_RUN: usize = 5;
const MESSAGE_MAX: usize = 1_000;
const STACK_MAX: usize = 8_000;

/// Which reports may still go: not turned off, under the cap, not sent
/// already.
#[derive(Default)]
pub struct Gate {
    seen: HashSet<String>,
    sent: usize,
    off: bool,
}

impl Gate {
    /// Whether the report with this key may go; counts it when it may.
    pub fn admit(&mut self, key: &str) -> bool {
        if self.off || self.sent >= MAX_PER_RUN || self.seen.contains(key) {
            return false;
        }
        self.seen.insert(key.to_string());
        self.sent += 1;
        true
    }

    /// The server has no endpoint: nothing more goes this run.
    pub fn turn_off(&mut self) {
        self.off = true;
    }
}

/// One report; empty fields are left out of the body.
#[derive(Default, Clone, PartialEq, Debug)]
pub struct Report {
    pub message: String,
    pub stack: String,
    pub url: String,
}

impl Report {
    /// Identical errors share a key.
    pub fn key(&self) -> String {
        format!("{}\u{1f}{}\u{1f}{}", self.message, self.url, self.stack.lines().next().unwrap_or(""))
    }

    /// The request body, stripped of personal data.
    pub fn body(&self) -> Value {
        let mut o = Map::new();
        let mut put = |k: &str, v: String| {
            if !v.is_empty() {
                o.insert(k.into(), Value::String(v));
            }
        };
        put("message", strip(&self.message, MESSAGE_MAX));
        put("stack", strip(&self.stack, STACK_MAX));
        put("url", strip(&self.url, 200));
        put("user_agent", user_agent());
        put("app_version", wmi_desktop_core::APP_VERSION.to_string());
        Value::Object(o)
    }
}

/// The app's name, version and operating system: nothing of the computer
/// or its user.
pub fn user_agent() -> String {
    format!("WeManageIt Desktop/{} ({}; {})", wmi_desktop_core::APP_VERSION, std::env::consts::OS, std::env::consts::ARCH)
}

/// Removes personal data from a message or stack and caps its length:
/// web addresses, e-mail addresses, IP addresses, the user's folder in a
/// path, and long tokens (keys, sessions, hashes) become placeholders.
pub fn strip(text: &str, max: usize) -> String {
    let mut out = String::with_capacity(text.len().min(max));
    let mut word = String::new();
    let flush = |word: &mut String, out: &mut String| {
        if !word.is_empty() {
            out.push_str(&scrub_word(word));
            word.clear();
        }
    };
    for c in text.chars() {
        if c.is_whitespace() || matches!(c, '"' | '\'' | '(' | ')' | '<' | '>' | ',' | ';' | '[' | ']' | '{' | '}' | '`') {
            flush(&mut word, &mut out);
            out.push(c);
        } else {
            word.push(c);
        }
    }
    flush(&mut word, &mut out);
    if out.chars().count() > max {
        out = out.chars().take(max.saturating_sub(1)).collect();
        out.push('…');
    }
    out
}

fn scrub_word(word: &str) -> String {
    let lower = word.to_ascii_lowercase();
    if lower.contains("://") {
        return "[url]".into();
    }
    if let Some(at) = word.find('@') {
        if at > 0 && word[at + 1..].contains('.') {
            return "[email]".into();
        }
    }
    let bare = word.trim_end_matches([':', '.']);
    if is_ipv4(bare.split(':').next().unwrap_or("")) {
        return "[address]".into();
    }
    if word.len() >= 32 && word.chars().all(|c| c.is_ascii_alphanumeric() || matches!(c, '-' | '_' | '+' | '/' | '=' | '.')) && !word.contains('/') {
        return "[redacted]".into();
    }
    home_folder(word)
}

fn is_ipv4(s: &str) -> bool {
    let parts: Vec<&str> = s.split('.').collect();
    parts.len() == 4 && parts.iter().all(|p| !p.is_empty() && p.len() <= 3 && p.chars().all(|c| c.is_ascii_digit()))
}

/// `C:\Users\name\…`, `/home/name/…` and `/Users/name/…` lose the name.
fn home_folder(word: &str) -> String {
    let lower = word.to_ascii_lowercase();
    for marker in ["users\\", "users/", "home/"] {
        if let Some(i) = lower.find(marker) {
            let start = i + marker.len();
            let rest = &word[start..];
            let end = rest.find(['\\', '/']).unwrap_or(rest.len());
            if end == 0 {
                continue;
            }
            return format!("{}[user]{}", &word[..start], home_folder(&rest[end..]));
        }
    }
    word.to_string()
}

struct Target {
    client: Client,
    rt: tokio::runtime::Handle,
}

static GATE: Mutex<Option<Gate>> = Mutex::new(None);
static TARGET: Mutex<Option<Target>> = Mutex::new(None);
static AREA: Mutex<String> = Mutex::new(String::new());

/// A lock that a panic elsewhere cannot poison for good.
fn lock<T>(m: &Mutex<T>) -> MutexGuard<'_, T> {
    m.lock().unwrap_or_else(|e| e.into_inner())
}

/// Signed in: reports go to this server, if its sign-in is a session.
pub fn signed_in(client: &Client, rt: &tokio::runtime::Handle) {
    *lock(&TARGET) = Some(Target { client: client.clone(), rt: rt.clone() });
}

/// Signed out: nothing goes until the next sign-in.
pub fn signed_out() {
    *lock(&TARGET) = None;
}

/// The page or area on screen, for the report's url.
pub fn set_area(name: &str) {
    *lock(&AREA) = name.to_string();
}

/// Reports an unexpected failure of a call: a server error (5xx) or an
/// answer the app could not read. Expected refusals and network failures
/// are not reported.
pub fn unexpected(e: &Error) {
    let unexpected = match e {
        Error::Json(_) => true,
        Error::Api { status, .. } => *status >= 500,
        _ => false,
    };
    if !unexpected {
        return;
    }
    let mut message = e.to_string();
    if let Some(id) = e.request_id() {
        message.push_str(&format!(" (Request ID: {id})"));
    }
    send(Report { message, stack: String::new(), url: lock(&AREA).clone() }, false);
}

/// Reports panics, after the default message; the report waits up to two
/// seconds so it can leave before the app ends.
pub fn install() {
    let previous = std::panic::take_hook();
    std::panic::set_hook(Box::new(move |info| {
        previous(info);
        let message = match (info.payload().downcast_ref::<&str>(), info.payload().downcast_ref::<String>()) {
            (Some(s), _) => s.to_string(),
            (_, Some(s)) => s.clone(),
            _ => "panic".to_string(),
        };
        let place = info.location().map(|l| format!("at {}:{}", l.file(), l.line())).unwrap_or_default();
        let stack = format!("{place}\n{}", std::backtrace::Backtrace::force_capture());
        // A panic while a lock is held elsewhere: skip rather than wait.
        let url = AREA.try_lock().map(|a| a.clone()).unwrap_or_default();
        send(Report { message: format!("panic: {message}"), stack, url }, true);
    }));
}

fn send(report: Report, wait: bool) {
    let Ok(target) = TARGET.try_lock() else { return };
    let Some((client, rt)) = target.as_ref().map(|t| (t.client.clone(), t.rt.clone())) else { return };
    drop(target);
    if !matches!(client.auth(), Auth::Session { .. }) {
        return;
    }
    {
        let Ok(mut gate) = GATE.try_lock() else { return };
        if !gate.get_or_insert_with(Gate::default).admit(&report.key()) {
            return;
        }
    }
    let body = report.body();
    let (done, finished) = std::sync::mpsc::channel::<()>();
    rt.spawn(async move {
        let answer = client.call("POST", "/api/client-errors", &[], Some(body)).await;
        if matches!(answer, Err(Error::Api { status: 404, .. })) {
            lock(&GATE).get_or_insert_with(Gate::default).turn_off();
        }
        let _ = done.send(());
    });
    if wait {
        let _ = finished.recv_timeout(Duration::from_secs(2));
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn identical_errors_go_once_and_five_at_most() {
        let mut g = Gate::default();
        assert!(g.admit("a"));
        assert!(!g.admit("a"), "a repeat is dropped");
        for k in ["b", "c", "d", "e"] {
            assert!(g.admit(k));
        }
        assert!(!g.admit("f"), "the sixth is over the cap");
    }

    #[test]
    fn a_missing_endpoint_turns_reporting_off() {
        let mut g = Gate::default();
        assert!(g.admit("a"));
        g.turn_off();
        assert!(!g.admit("b"));
    }

    #[test]
    fn personal_data_is_stripped() {
        let s = strip("POST https://core.example.com/api/x failed for ada@example.com from 10.0.0.12:8080", 500);
        assert_eq!(s, "POST [url] failed for [email] from [address]");
        assert_eq!(strip(r"at C:\Users\ada\src\main.rs:3", 500), r"at C:\Users\[user]\src\main.rs:3");
        assert_eq!(strip("/home/ada/.cargo/x.rs and /Users/bob/y.rs", 500), "/home/[user]/.cargo/x.rs and /Users/[user]/y.rs");
        assert_eq!(strip("token ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789abcd here", 500), "token [redacted] here");
        // Ordinary words, versions and short ids stay.
        assert_eq!(strip("index out of bounds: the len is 3 (v4.2.0)", 500), "index out of bounds: the len is 3 (v4.2.0)");
    }

    #[test]
    fn long_text_is_capped() {
        let s = strip(&"word ".repeat(1000), 20);
        assert_eq!(s.chars().count(), 20);
        assert!(s.ends_with('…'));
    }

    #[test]
    fn the_body_leaves_out_empty_fields_and_names_only_the_app() {
        let b = Report { message: "boom".into(), stack: String::new(), url: "Servers".into() }.body();
        assert_eq!(b["message"], "boom");
        assert_eq!(b["url"], "Servers");
        assert!(b.get("stack").is_none());
        assert!(b.get("component_stack").is_none());
        let ua = b["user_agent"].as_str().unwrap();
        assert!(ua.starts_with("WeManageIt Desktop/"), "{ua}");
        assert_eq!(b["app_version"], wmi_desktop_core::APP_VERSION);
    }
}
