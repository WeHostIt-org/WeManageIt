//! The page cache for the app's own pages (docs/LIVE-UPDATES.md, "Page
//! cache"), as the web's lib/pagecache.ts: the reads of Containers, Images,
//! Volumes, Networks, Stacks and a Server's page stay in memory for the
//! person signed in, so coming back to a page shows it at once. A read is
//! used again only while nothing said it changed: a `state` event for that
//! Server's containers, images, volumes, networks or host, or an `api`
//! write (`affects`, the web's mapping), marks it stale, and so does age
//! (2 minutes for a Server's state, 30 seconds for the rest). The live
//! events still read the open page again at once; the cache serves only
//! moving between pages.
//!
//! Each read also notes what Core said about the Server's state (the
//! `X-WMI-State-*` headers, docs/CACHE.md), so the page can say "As Of
//! <time>" quietly when the state is over a minute old or the Server's
//! last read failed, and a 503 with `Retry-After` (Core has not read the
//! Server yet) as Waiting For The Server, trying again by itself.
//!
//! Nothing is written to disk. Signing out, another person, or a change to
//! roles and permissions drops it all; it holds at most 200 reads.

use std::cell::{Cell, RefCell};
use std::collections::HashMap;
use std::sync::Mutex;

use serde::de::DeserializeOwned;
use serde_json::Value;
use wemanageit::{Client, Error, LiveChange};

/// How long data a signal covers stays fresh, in seconds.
pub const SIGNALLED_MAX_AGE: i64 = 120;
/// How long the rest stays fresh.
pub const DEFAULT_MAX_AGE: i64 = 30;
/// From this age the page says how old its Server's state is.
pub const STALE_AFTER: i64 = 60;
const MAX_ENTRIES: usize = 200;

const STATE_KINDS: [&str; 6] = ["containers", "images", "volumes", "networks", "host", "health"];
// Writes that can change what the reader may see.
const PERMISSION_PATHS: [&str; 5] = ["/iam", "/users", "/me/elevations", "/authentication/users", "/authentication/elevations"];

/// What Core said about a Server's state for one read.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct StateInfo {
    /// cache, live or direct.
    pub source: String,
    /// When the state was read from the Server, in this computer's clock
    /// (Unix seconds).
    pub at: i64,
    /// Why the last refresh failed: the data is last known.
    pub error: String,
}

/// What a page's reads said, for its As Of line.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Note {
    /// The oldest state time among the page's reads, when Core sent one.
    pub at: Option<i64>,
    /// The Server's problem, or the read's own error when it showed the
    /// last data it had.
    pub problem: String,
    /// Core has not read a Server yet (503 with Retry-After): seconds to
    /// wait before trying again.
    pub waiting: Option<u64>,
}

impl Note {
    fn add_state(&mut self, s: &StateInfo) {
        self.at = Some(self.at.map_or(s.at, |a| a.min(s.at)));
        if self.problem.is_empty() && !s.error.is_empty() {
            self.problem = s.error.clone();
        }
    }
}

#[derive(Clone)]
struct Entry {
    data: Value,
    fetched: i64,
    stale: bool,
    state: Option<StateInfo>,
    used: u64,
}

#[derive(Default)]
struct Cache {
    scope: String,
    entries: HashMap<String, Entry>,
    clock: u64,
}

static CACHE: Mutex<Option<Cache>> = Mutex::new(None);

fn with<R>(f: impl FnOnce(&mut Cache) -> R) -> R {
    let mut g = CACHE.lock().unwrap_or_else(|e| e.into_inner());
    f(g.get_or_insert_with(Cache::default))
}

fn now() -> i64 {
    crate::operations::now()
}

fn under(a: &str, b: &str) -> bool {
    a == b || a.starts_with(&format!("{b}/"))
}

fn path_of(p: &str) -> &str {
    p.split('?').next().unwrap_or(p)
}

fn server_of(p: &str) -> Option<&str> {
    let rest = p.strip_prefix("/environments/")?;
    let id = rest.split('/').next()?;
    // Only a Server's own reads: "/environments/ID/..." (with a slash after).
    (rest.len() > id.len() && !id.is_empty()).then_some(id)
}

fn sized(p: &str) -> bool {
    p.contains("?sizes=true") || p.contains("&sizes=true")
}

/// Whether a `state` signal covers a path (a read under `/api`, without
/// the prefix, with its query).
pub fn signalled(path: &str) -> bool {
    let p = path_of(path);
    let Some(rest) = p.strip_prefix("/environments/") else { return false };
    let parts: Vec<&str> = rest.split('/').collect();
    let ok = match parts.as_slice() {
        [_, kind] => STATE_KINDS.contains(kind),
        [_, "containers", "page"] => true,
        _ => false,
    };
    // A Server's state, but not a volume's measured sizes.
    ok && !sized(path)
}

/// Whether a change on the live stream covers a cached read of `path` (a
/// path under `/api`, without the prefix, with its query), as the web's
/// affects().
pub fn affects(c: &LiveChange, path: &str) -> bool {
    let p = path_of(path);
    match c.kind.as_str() {
        "api" => {
            // Core forgets a Server's whole state after a write to it;
            // measured volume sizes only after a write to volumes.
            if let Some(server) = server_of(&c.id) {
                if c.id != format!("/environments/{server}") && server_of(p) == Some(server) && !sized(path) {
                    return true;
                }
            }
            under(p, &c.id) || under(&c.id, p)
        }
        "state" => {
            // Measuring volume sizes is slow and asked for: only writes redo it.
            if sized(path) {
                return false;
            }
            if under(p, &c.id) {
                return true;
            }
            let Some(server) = server_of(&c.id) else { return false };
            // The Images and Volumes pages count containers, and a Server's
            // health counts them too.
            let related: &[&str] = match c.resource.as_str() {
                "containers" => &["images", "volumes", "health"],
                "host" => &["health"],
                _ => &[],
            };
            related.iter().any(|kind| under(p, &format!("/environments/{server}/{kind}")))
        }
        _ => false,
    }
}

/// A change after which cached reads may show what the reader may no
/// longer see.
pub fn permission_change(c: &LiveChange) -> bool {
    c.kind == "api" && PERMISSION_PATHS.iter().any(|p| under(&c.id, p))
}

/// Reads the `X-WMI-State-*` headers of a response read at `now`.
pub fn state_info(header: impl Fn(&str) -> Option<String>, now: i64) -> Option<StateInfo> {
    let source = header("X-WMI-State-Source").filter(|s| !s.is_empty())?;
    // The age is relative, so a clock that is off does not matter.
    let age = header("X-WMI-State-Age").and_then(|a| a.trim().parse::<f64>().ok()).filter(|a| a.is_finite() && *a >= 0.0);
    let at = match age {
        Some(a) => now - a.round() as i64,
        None => header("X-WMI-State-At").and_then(|t| crate::operations::secs(&t)).unwrap_or(now),
    };
    Some(StateInfo { source, at, error: header("X-WMI-State-Error").unwrap_or_default() })
}

/// What to show about a page's data now: nothing while it is recent and
/// the Server answered, else "As Of <time>" with the Server's problem.
pub fn age_note(note: &Note, now: i64) -> Option<(String, String)> {
    let at = note.at?;
    if note.problem.is_empty() && now - at < STALE_AFTER {
        return None;
    }
    Some((format!("As Of {}", as_of(at, now)), note.problem.clone()))
}

/// The time alone today (in the shown time zone), else the date and time,
/// through the shared formatter.
pub fn as_of(at: i64, now: i64) -> String {
    if crate::datetime::date(at) == crate::datetime::date(now) {
        crate::datetime::clock(at)
    } else {
        format!("{} {}", crate::datetime::date(at), crate::datetime::clock(at))
    }
}

/// Names who is signed in (with their role, so a changed role starts
/// afresh); someone else, or nobody, drops everything.
pub fn set_scope(who: &str) {
    with(|c| {
        if c.scope != who {
            c.entries.clear();
            c.scope = who.to_string();
        }
    });
}

/// Drops everything, on signing out.
pub fn clear() {
    with(|c| {
        c.entries.clear();
        c.scope.clear();
    });
}

/// Marks what a batch of changes covers as stale; a change to roles or
/// permissions drops everything. Returns how many reads it marked.
pub fn apply(changes: &[LiveChange]) -> usize {
    with(|c| {
        if changes.iter().any(permission_change) {
            let n = c.entries.len();
            c.entries.clear();
            return n;
        }
        let mut n = 0;
        for (path, e) in c.entries.iter_mut() {
            if !e.stale && changes.iter().any(|ch| affects(ch, path)) {
                e.stale = true;
                n += 1;
            }
        }
        n
    })
}

/// Marks everything stale, after the stream missed changes.
pub fn resync() {
    with(|c| c.entries.values_mut().for_each(|e| e.stale = true));
}

fn key(path: &str, query: &[(&str, &str)]) -> String {
    let p = path.strip_prefix("/api").unwrap_or(path);
    if query.is_empty() {
        return p.to_string();
    }
    let q: Vec<String> = query.iter().map(|(k, v)| format!("{}={}", crate::search::encode(k), crate::search::encode(v))).collect();
    format!("{p}?{}", q.join("&"))
}

fn fresh(path: &str, e: &Entry, now: i64) -> bool {
    let max = if signalled(path) { SIGNALLED_MAX_AGE } else { DEFAULT_MAX_AGE };
    !e.stale && now - e.fetched < max
}

thread_local! {
    /// Set by moving to a page, so its next load may use the cache.
    static PREFER: Cell<bool> = const { Cell::new(false) };
}

/// The next load comes from moving to a page: fresh reads come from the
/// cache.
pub fn prefer_next() {
    PREFER.with(|p| p.set(true));
}

/// Whether this load may use the cache (and resets it).
pub fn take_prefer() -> bool {
    PREFER.with(|p| p.replace(false))
}

tokio::task_local! {
    /// The note of the load this read belongs to, and whether it may use
    /// the cache.
    static LOAD: (RefCell<Note>, bool);
}

/// Runs a page's load, collecting its reads' note.
pub async fn scope<F: std::future::Future>(prefer: bool, f: F) -> (F::Output, Note) {
    LOAD.scope((RefCell::new(Note::default()), prefer), async move {
        let out = f.await;
        let note = LOAD.try_with(|l| l.0.borrow().clone()).unwrap_or_default();
        (out, note)
    })
    .await
}

fn note(f: impl FnOnce(&mut Note)) {
    let _ = LOAD.try_with(|l| f(&mut l.0.borrow_mut()));
}

fn may_use_cache() -> bool {
    LOAD.try_with(|l| l.1).unwrap_or(false)
}

fn api_error(status: u16, header_id: Option<String>, body: &[u8]) -> Error {
    let body: Value = serde_json::from_slice(body).unwrap_or(Value::Null);
    let message = body.get("error").and_then(Value::as_str).map(str::to_string).unwrap_or_else(|| format!("HTTP {status}"));
    let request_id = body.get("request_id").and_then(Value::as_str).map(str::to_string).or(header_id);
    Error::Api { status, message, body, request_id }
}

/// A GET through the cache: a fresh read comes back as it was when the
/// load comes from moving to a page; otherwise the app asks Core and keeps
/// the answer. A failed read with data kept shows the data, noting the
/// error; a 503 with Retry-After notes Waiting For The Server.
pub async fn get(client: &Client, path: &str, query: &[(&str, &str)]) -> wemanageit::Result<Value> {
    let k = key(path, query);
    let t = now();
    if may_use_cache() {
        let hit = with(|c| {
            c.clock += 1;
            let clock = c.clock;
            c.entries.get_mut(&k).filter(|e| fresh(&k, e, t)).map(|e| {
                e.used = clock;
                (e.data.clone(), e.state.clone())
            })
        });
        if let Some((data, state)) = hit {
            if let Some(s) = state {
                note(|n| n.add_state(&s));
            }
            return Ok(data);
        }
    }
    let full = format!("/api{k}");
    let answer = client.passthrough("GET", &full, &[], Vec::new()).await;
    let t = now();
    let answer = match answer {
        Ok(a) => a,
        Err(e) => return kept_or(&k, e),
    };
    let header = |name: &str| answer.headers.get(name).and_then(|v| v.to_str().ok()).map(str::to_string);
    if answer.status == 503 {
        if let Some(retry) = header("Retry-After").and_then(|r| r.trim().parse::<u64>().ok()) {
            note(|n| n.waiting = Some(retry.clamp(1, 60)));
        }
    }
    if !(200..300).contains(&answer.status) {
        let e = api_error(answer.status, header("x-request-id"), &answer.body);
        return kept_or(&k, e);
    }
    let data: Value = if answer.body.is_empty() { Value::Null } else { serde_json::from_slice(&answer.body)? };
    let state = state_info(header, t);
    if let Some(s) = &state {
        note(|n| n.add_state(s));
    }
    with(|c| {
        c.clock += 1;
        let used = c.clock;
        c.entries.insert(k, Entry { data: data.clone(), fetched: t, stale: false, state, used });
        while c.entries.len() > MAX_ENTRIES {
            let Some(oldest) = c.entries.iter().min_by_key(|(_, e)| e.used).map(|(k, _)| k.clone()) else { break };
            c.entries.remove(&oldest);
        }
    });
    Ok(data)
}

/// After a failed read: the last data kept, noting the error and when it
/// was read, or the error.
fn kept_or(k: &str, e: Error) -> wemanageit::Result<Value> {
    let kept = with(|c| c.entries.get(k).map(|e| (e.data.clone(), e.fetched, e.state.clone())));
    match kept {
        // Waiting for the Server is not an error, and has nothing to show.
        Some((data, fetched, state)) if e.status() != Some(503) => {
            let at = state.map_or(fetched, |s| s.at);
            let problem = crate::pages::explain(&e);
            note(|n| {
                n.at = Some(n.at.map_or(at, |a| a.min(at)));
                if n.problem.is_empty() {
                    n.problem = crate::pages::split_request_id(&problem).0.to_string();
                }
            });
            Ok(data)
        }
        _ => Err(e),
    }
}

/// [`get`], decoded into `T`.
pub async fn get_as<T: DeserializeOwned>(client: &Client, path: &str, query: &[(&str, &str)]) -> wemanageit::Result<T> {
    Ok(serde_json::from_value(get(client, path, query).await?)?)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn change(kind: &str, id: &str, resource: &str) -> LiveChange {
        LiveChange { kind: kind.into(), id: id.into(), resource: resource.into() }
    }

    #[test]
    fn events_cover_what_the_web_says() {
        let api = |id| change("api", id, "");
        let state = |id, r| change("state", id, r);
        // A write to a Server covers all of its pages, but not measured sizes.
        assert!(affects(&api("/environments/e1/containers/c1/restart"), "/environments/e1/images"));
        assert!(affects(&api("/environments/e1/volumes"), "/environments/e1/volumes?sizes=true"));
        assert!(!affects(&api("/environments/e1/containers/c1/restart"), "/environments/e1/volumes?sizes=true"));
        assert!(!affects(&api("/environments/e1/containers/c1/restart"), "/environments/e2/images"));
        // The Server record itself: the list, and (as any path) what is under it.
        assert!(affects(&api("/environments/e1"), "/environments"));
        assert!(affects(&api("/environments/e1"), "/environments/e1/images"));
        assert!(!affects(&api("/environments/e1"), "/environments/e2/images"));
        assert!(affects(&api("/stacks/s1"), "/stacks"));
        assert!(affects(&api("/stacks"), "/stacks/status"));
        assert!(!affects(&api("/jobs"), "/stacks"));
        // State: the kind itself, and what counts containers.
        assert!(affects(&state("/environments/e1/containers", "containers"), "/environments/e1/containers/page?limit=200&sort=name"));
        assert!(affects(&state("/environments/e1/containers", "containers"), "/environments/e1/images"));
        assert!(affects(&state("/environments/e1/containers", "containers"), "/environments/e1/health"));
        assert!(!affects(&state("/environments/e1/containers", "containers"), "/environments/e1/networks"));
        assert!(affects(&state("/environments/e1/host", "host"), "/environments/e1/health"));
        assert!(!affects(&state("/environments/e1/volumes", "volumes"), "/environments/e1/volumes?sizes=true"));
        assert!(!affects(&change("job", "j1", ""), "/jobs"));
        assert!(permission_change(&api("/iam/roles/r1")));
        assert!(!permission_change(&api("/stacks")));
    }

    #[test]
    fn signals_and_ages() {
        assert!(signalled("/environments/e1/containers"));
        assert!(signalled("/environments/e1/containers/page?limit=200"));
        assert!(!signalled("/environments/e1/volumes?sizes=true"));
        assert!(!signalled("/environments/e1/stacks"));
        assert!(!signalled("/stacks"));
        let e = Entry { data: Value::Null, fetched: 1000, stale: false, state: None, used: 0 };
        assert!(fresh("/environments/e1/images", &e, 1100));
        assert!(!fresh("/environments/e1/images", &e, 1120));
        assert!(fresh("/stacks", &e, 1029));
        assert!(!fresh("/stacks", &e, 1030));
        assert!(!fresh("/stacks", &Entry { stale: true, ..e }, 1001));
        assert_eq!(key("/api/environments/e1/containers/page", &[("limit", "200"), ("sort", "name")]), "/environments/e1/containers/page?limit=200&sort=name");
    }

    #[test]
    fn reads_state_headers_and_says_as_of() {
        let h = |pairs: Vec<(&'static str, &'static str)>| move |n: &str| pairs.iter().find(|(k, _)| *k == n).map(|(_, v)| v.to_string());
        assert_eq!(state_info(h(vec![]), 1000), None);
        let s = state_info(h(vec![("X-WMI-State-Source", "cache"), ("X-WMI-State-Age", "90"), ("X-WMI-State-Error", "agent offline")]), 1000).unwrap();
        assert_eq!(s, StateInfo { source: "cache".into(), at: 910, error: "agent offline".into() });
        // Recent and answered: nothing to say.
        let mut n = Note::default();
        n.add_state(&StateInfo { source: "cache".into(), at: 1_796_738_700, error: String::new() });
        assert_eq!(age_note(&n, 1_796_738_709), None);
        // Over a minute old: As Of, the time alone today.
        let (text, problem) = age_note(&n, 1_796_738_709 + 120).unwrap();
        assert_eq!(text, "As Of 2:05 PM");
        assert!(problem.is_empty());
        // A problem says so at once; another day shows the date.
        n.add_state(&StateInfo { source: "cache".into(), at: 1_796_738_700 - 86_400, error: "agent offline".into() });
        let (text, problem) = age_note(&n, 1_796_738_709).unwrap();
        assert_eq!(text, "As Of 12/7/2026 2:05 PM");
        assert_eq!(problem, "agent offline");
    }

    #[test]
    fn marks_and_drops() {
        set_scope("kyle:admin@test");
        with(|c| {
            for p in ["/environments/e1/images", "/stacks", "/environments/e2/images"] {
                c.entries.insert(p.into(), Entry { data: Value::Null, fetched: 0, stale: false, state: None, used: 0 });
            }
        });
        assert_eq!(apply(&[change("state", "/environments/e1/containers", "containers")]), 1);
        assert!(with(|c| c.entries["/environments/e1/images"].stale && !c.entries["/stacks"].stale));
        set_scope("kyle:admin@test");
        assert_eq!(with(|c| c.entries.len()), 3, "the same person keeps it");
        apply(&[change("api", "/iam/roles/r1", "")]);
        assert_eq!(with(|c| c.entries.len()), 0, "a permission change drops it");
        set_scope("someone-else");
        clear();
    }
}
