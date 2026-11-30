//! Loading signals, as the web's (lib/loading.ts and TopProgress): one
//! place decides when the app shows that it is working.
//!
//! Every task the app starts through [`Rt::spawn`] counts as foreground work
//! for the 3px bar under the top bar, until it ends or [`MAX_HOLD`] passes.
//! Work started inside [`in_background`] (live updates, polling, terminals
//! and other long-lived streams) never counts. The bar waits [`SHOW_DELAY`]
//! before it shows, so fast loads do not flash it, and once shown stays at
//! least [`MIN_VISIBLE`], so it does not flicker.

use std::cell::{Cell, RefCell};
use std::future::Future;
use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};
use std::sync::{Arc, OnceLock};
use std::time::{Duration, Instant};

/// The bar waits this long before showing…
pub const SHOW_DELAY: Duration = Duration::from_millis(150);
/// …and once shown stays at least this long.
pub const MIN_VISIBLE: Duration = Duration::from_millis(300);
/// The longest one task keeps the bar up.
pub const MAX_HOLD: Duration = Duration::from_secs(30);

static PENDING: AtomicUsize = AtomicUsize::new(0);

thread_local! {
    static BACKGROUND: Cell<u32> = const { Cell::new(0) };
}

/// The number of foreground tasks in flight.
pub fn pending() -> usize {
    PENDING.load(Ordering::SeqCst)
}

/// Runs `f` so that tasks it spawns never show the bar.
pub fn in_background<T>(f: impl FnOnce() -> T) -> T {
    BACKGROUND.with(|b| b.set(b.get() + 1));
    struct Out;
    impl Drop for Out {
        fn drop(&mut self) {
            BACKGROUND.with(|b| b.set(b.get().saturating_sub(1)));
        }
    }
    let _out = Out;
    f()
}

fn background() -> bool {
    BACKGROUND.with(|b| b.get() > 0)
}

/// One foreground task's hold on the bar; it lets go once, when dropped
/// or when its time is up, whichever is first.
struct Job(Arc<AtomicBool>);

impl Job {
    fn begin() -> (Job, Job) {
        PENDING.fetch_add(1, Ordering::SeqCst);
        changed();
        let done = Arc::new(AtomicBool::new(false));
        (Job(done.clone()), Job(done))
    }
}

impl Drop for Job {
    fn drop(&mut self) {
        if !self.0.swap(true, Ordering::SeqCst) {
            PENDING.fetch_sub(1, Ordering::SeqCst);
            changed();
        }
    }
}

/// The app's runtime: spawning counts the task for the bar unless it was
/// started in the background.
pub struct Rt(Option<tokio::runtime::Runtime>);

impl Rt {
    pub fn new(rt: tokio::runtime::Runtime) -> Self {
        Rt(Some(rt))
    }

    fn rt(&self) -> &tokio::runtime::Runtime {
        self.0.as_ref().expect("the runtime runs until the app is dropped")
    }

    pub fn spawn<F>(&self, f: F) -> tokio::task::JoinHandle<F::Output>
    where
        F: Future + Send + 'static,
        F::Output: Send + 'static,
    {
        if background() {
            return self.rt().spawn(f);
        }
        let (job, cap) = Job::begin();
        self.rt().spawn(async move {
            tokio::time::sleep(MAX_HOLD).await;
            drop(cap);
        });
        self.rt().spawn(async move {
            let _job = job;
            f.await
        })
    }

    /// Spawns long-lived work (following a run, a stream) that never shows
    /// the bar.
    pub fn background<F>(&self, f: F) -> tokio::task::JoinHandle<F::Output>
    where
        F: Future + Send + 'static,
        F::Output: Send + 'static,
    {
        self.rt().spawn(f)
    }

    pub fn handle(&self) -> &tokio::runtime::Handle {
        self.rt().handle()
    }
}

// Dropping a Runtime waits for its blocking threads (DNS lookups run there)
// to stop. When the drop happens as the process exits (a thread-local's
// destructor), Windows has already ended those threads, so the wait never
// returns and the process can no longer be ended (it is mid-exit). Shutting
// down in the background never waits.
impl Drop for Rt {
    fn drop(&mut self) {
        if let Some(rt) = self.0.take() {
            rt.shutdown_background();
        }
    }
}

/// Whether the bar shows now, and in how long to ask again, given whether
/// work is pending, whether the bar shows, and for how long each has been
/// so (the web's nextVisibility).
pub fn next_visibility(busy: bool, shown: bool, busy_for: Duration, shown_for: Duration) -> (bool, Option<Duration>) {
    if busy {
        if shown || busy_for >= SHOW_DELAY {
            return (true, None);
        }
        return (false, Some(SHOW_DELAY - busy_for));
    }
    if shown && shown_for < MIN_VISIBLE {
        return (true, Some(MIN_VISIBLE - shown_for));
    }
    (false, None)
}

// ---- The bar, on the UI thread ------------------------------------------------------

type Show = Box<dyn Fn(bool)>;

#[derive(Default)]
struct Bar {
    shown: bool,
    busy_since: Option<Instant>,
    shown_since: Option<Instant>,
    timer: Option<slint::Timer>,
    show: Option<Show>,
}

thread_local! {
    static BAR: RefCell<Bar> = RefCell::new(Bar::default());
}

static WIRED: OnceLock<()> = OnceLock::new();

/// Connects the bar: `show` sets it in the window. Call once, on the UI
/// thread.
pub fn wire(show: impl Fn(bool) + 'static) {
    BAR.with(|b| {
        let mut b = b.borrow_mut();
        b.show = Some(Box::new(show));
        b.timer = Some(slint::Timer::default());
    });
    let _ = WIRED.set(());
    decide();
}

fn changed() {
    if WIRED.get().is_some() {
        let _ = slint::invoke_from_event_loop(decide);
    }
}

fn decide() {
    let now = Instant::now();
    let busy = pending() > 0;
    let (show, recheck, changed) = BAR.with(|b| {
        let mut b = b.borrow_mut();
        if busy && b.busy_since.is_none() {
            b.busy_since = Some(now);
        }
        if !busy {
            b.busy_since = None;
        }
        let busy_for = b.busy_since.map_or(Duration::ZERO, |t| now - t);
        let shown_for = b.shown_since.map_or(Duration::ZERO, |t| now - t);
        let (show, recheck) = next_visibility(busy, b.shown, busy_for, shown_for);
        let changed = show != b.shown;
        if changed {
            b.shown = show;
            b.shown_since = if show { Some(now) } else { None };
        }
        (show, recheck, changed)
    });
    if changed {
        BAR.with(|b| {
            if let Some(f) = &b.borrow().show {
                f(show);
            }
        });
    }
    if let Some(d) = recheck {
        BAR.with(|b| {
            if let Some(t) = &b.borrow().timer {
                t.start(slint::TimerMode::SingleShot, d, decide);
            }
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const MS: fn(u64) -> Duration = Duration::from_millis;

    #[test]
    fn the_bar_waits_then_stays() {
        // Fast work never shows it.
        assert_eq!(next_visibility(true, false, MS(40), Duration::ZERO), (false, Some(MS(110))));
        // Work past the delay shows it.
        assert_eq!(next_visibility(true, false, MS(150), Duration::ZERO), (true, None));
        // Once shown it stays its minimum, then goes.
        assert_eq!(next_visibility(false, true, Duration::ZERO, MS(100)), (true, Some(MS(200))));
        assert_eq!(next_visibility(false, true, Duration::ZERO, MS(300)), (false, None));
        assert_eq!(next_visibility(false, false, Duration::ZERO, Duration::ZERO), (false, None));
    }

    #[test]
    fn background_work_is_not_counted() {
        let rt = Rt::new(tokio::runtime::Builder::new_current_thread().enable_all().build().unwrap());
        let before = pending();
        let h = in_background(|| rt.spawn(async {}));
        assert_eq!(pending(), before);
        rt.rt().block_on(h).unwrap();
        let h = rt.spawn(async { 2 });
        assert_eq!(pending(), before + 1);
        assert_eq!(rt.rt().block_on(h).unwrap(), 2);
        assert_eq!(pending(), before, "the task's end lets go of the bar");
    }

    #[test]
    fn dropping_the_runtime_never_waits_for_blocking_threads() {
        // A DNS lookup runs on a blocking thread; at exit Windows has ended
        // it, so a drop that waited for it would never return.
        let rt = Rt::new(tokio::runtime::Builder::new_multi_thread().worker_threads(1).enable_all().build().unwrap());
        let (started, ready) = std::sync::mpsc::channel();
        rt.rt().spawn_blocking(move || {
            let _ = started.send(());
            std::thread::sleep(Duration::from_secs(30));
        });
        ready.recv().unwrap();
        let t = std::time::Instant::now();
        drop(rt);
        assert!(t.elapsed() < Duration::from_secs(2), "the drop waited {:?}", t.elapsed());
    }
}
