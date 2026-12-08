//! Live updates: one `/api/events` stream per server, routed to the views
//! that show what changed, as `useLive` does in the web app.
//!
//! A view subscribes to keys: `api:/stacks/ID` (that path and everything
//! under it) or `job:ID`. Each change marks the matching subscriptions
//! dirty; the view refetches through the API, with its usual permission
//! checks. A resync, or a reconnect after the stream dropped, marks every
//! subscription dirty.

use std::collections::HashMap;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use tokio::sync::watch;
use wemanageit::{Client, LiveChange, LiveUpdate};

/// The state of a server's live stream, for the status bar.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum LiveState {
    Connecting,
    Live,
    /// The stream dropped; it reconnects on its own.
    Reconnecting,
}

/// A subscription: its version goes up whenever what it watches changed.
pub type Subscription = watch::Receiver<u64>;

/// Hears every batch of changes (None after a resync or reconnect), such as
/// the app's page cache.
pub type Tap = Arc<dyn Fn(Option<&[LiveChange]>) + Send + Sync>;

#[derive(Default)]
struct Inner {
    subs: HashMap<String, watch::Sender<u64>>,
    tap: Option<Tap>,
}

/// Routes changes to subscriptions. Cheap to clone.
#[derive(Clone, Default)]
pub struct Router {
    inner: Arc<Mutex<Inner>>,
}

impl Router {
    pub fn new() -> Self {
        Self::default()
    }

    /// Subscribes to `key` (`api:/stacks/ID` or `job:ID`). Subscribing to a
    /// key twice shares one channel.
    pub fn subscribe(&self, key: &str) -> Subscription {
        let mut inner = self.inner.lock().expect("live router");
        inner.subs.entry(key.to_string()).or_insert_with(|| watch::channel(0).0).subscribe()
    }

    /// Hands every batch of changes to `tap` before the subscriptions
    /// hear of them.
    pub fn set_tap(&self, tap: Tap) {
        self.inner.lock().expect("live router").tap = Some(tap);
    }

    /// Marks the subscriptions a change touches. An `api` change to
    /// `/stacks/ID/services` touches `api:/stacks/ID/services`,
    /// `api:/stacks/ID` and `api:/stacks`; lists refetch when an item
    /// changes.
    pub fn apply(&self, changes: &[LiveChange]) -> usize {
        let mut touched = 0;
        let mut inner = self.inner.lock().expect("live router");
        if let Some(tap) = &inner.tap {
            tap(Some(changes));
        }
        inner.subs.retain(|_, tx| tx.receiver_count() > 0);
        for (key, tx) in inner.subs.iter() {
            if changes.iter().any(|c| matches(key, c)) {
                tx.send_modify(|v| *v += 1);
                touched += 1;
            }
        }
        touched
    }

    /// Marks every subscription, after a resync or a reconnect.
    pub fn resync(&self) {
        let mut inner = self.inner.lock().expect("live router");
        if let Some(tap) = &inner.tap {
            tap(None);
        }
        inner.subs.retain(|_, tx| tx.receiver_count() > 0);
        for tx in inner.subs.values() {
            tx.send_modify(|v| *v += 1);
        }
    }

    /// Follows the server's stream until `stop` is set, reconnecting after
    /// the delay the server asks for (3 seconds) and resyncing after each
    /// reconnect. `state` reports the stream's state.
    pub async fn run(&self, client: Client, state: watch::Sender<LiveState>, mut stop: watch::Receiver<bool>) {
        let mut first = true;
        loop {
            if *stop.borrow() {
                return;
            }
            let _ = state.send(if first { LiveState::Connecting } else { LiveState::Reconnecting });
            let mut delay = Duration::from_secs(3);
            match client.follow_changes().await {
                Ok(mut stream) => {
                    delay = stream.retry();
                    loop {
                        tokio::select! {
                            _ = stop.changed() => return,
                            update = stream.next() => match update {
                                Some(Ok(LiveUpdate::Open)) => {
                                    let _ = state.send(LiveState::Live);
                                    if !first {
                                        self.resync();
                                    }
                                    first = false;
                                }
                                Some(Ok(LiveUpdate::Change(changes))) => {
                                    self.apply(&changes);
                                }
                                Some(Ok(LiveUpdate::Resync)) => self.resync(),
                                Some(Err(_)) | None => break,
                            },
                        }
                    }
                }
                Err(e) if matches!(e.status(), Some(401)) => {
                    // Signed out elsewhere: stop; the app asks to sign in.
                    let _ = state.send(LiveState::Reconnecting);
                    return;
                }
                Err(_) => {}
            }
            let _ = state.send(LiveState::Reconnecting);
            tokio::select! {
                _ = stop.changed() => return,
                _ = tokio::time::sleep(delay) => {}
            }
        }
    }
}

fn matches(key: &str, change: &LiveChange) -> bool {
    match change.kind.as_str() {
        "job" => key.strip_prefix("job:") == Some(change.id.as_str()),
        // A Server's state changed (docs/LIVE-UPDATES.md, "Server state"):
        // the pages that show it read again, as after a write.
        "api" | "state" => {
            let Some(path) = key.strip_prefix("api:") else { return false };
            let path = path.trim_end_matches('/');
            // The changed path, or something under the subscribed path, or
            // its parent list.
            change.id == path || change.id.starts_with(&format!("{path}/")) || path.starts_with(&format!("{}/", change.id))
        }
        _ => false,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn api(id: &str) -> LiveChange {
        LiveChange { kind: "api".into(), id: id.into(), resource: String::new() }
    }

    #[test]
    fn routes_changes_to_subscriptions() {
        let router = Router::new();
        let stack = router.subscribe("api:/stacks/s1");
        let stacks = router.subscribe("api:/stacks");
        let other = router.subscribe("api:/stacks/s2");
        let job = router.subscribe("job:j1");

        assert_eq!(router.apply(&[api("/stacks/s1/services")]), 2);
        assert_eq!(*stack.borrow(), 1);
        assert_eq!(*stacks.borrow(), 1);
        assert_eq!(*other.borrow(), 0);

        router.apply(&[LiveChange { kind: "job".into(), id: "j1".into(), resource: String::new() }]);
        assert_eq!(*job.borrow(), 1);
        assert_eq!(*stack.borrow(), 1);

        router.resync();
        assert_eq!((*stack.borrow(), *other.borrow(), *job.borrow()), (2, 1, 2));
    }

    #[test]
    fn forgets_dropped_subscriptions() {
        let router = Router::new();
        drop(router.subscribe("api:/x"));
        assert_eq!(router.apply(&[api("/x")]), 0);
        assert!(router.inner.lock().unwrap().subs.is_empty());
    }

    #[test]
    fn does_not_match_prefixes_of_other_names() {
        assert!(!matches("api:/stacks/s1", &api("/stacks/s10")));
        assert!(matches("api:/stacks/s1", &api("/stacks/s1")));
        assert!(!matches("job:j1", &api("/jobs/j1")));
    }

    #[test]
    fn state_events_reach_server_pages_and_the_tap() {
        let state = LiveChange { kind: "state".into(), id: "/environments/e1/containers".into(), resource: "containers".into() };
        assert!(matches("api:/environments", &state));
        assert!(!matches("api:/stacks", &state));
        let router = Router::new();
        let heard = Arc::new(Mutex::new(Vec::new()));
        let h = heard.clone();
        router.set_tap(Arc::new(move |c: Option<&[LiveChange]>| h.lock().unwrap().push(c.map_or(0, |c| c.len()))));
        router.apply(&[state.clone(), api("/stacks")]);
        router.resync();
        assert_eq!(*heard.lock().unwrap(), [2, 0]);
    }
}
