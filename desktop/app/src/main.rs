//! WeManageIt Desktop.
//!
//! ```text
//! wemanageit-desktop                     the app
//! wemanageit-desktop --version
//! wemanageit-desktop --demo shell        sample data, no server (connect, password, wait, shell, terminal, executions, stepup, server, inbox, alerts, about, search, appearance, light)
//!     [--screenshot out.png] [--exit-after 5]
//! ```
//!
//! The UI runs on the main thread; network work runs on a Tokio runtime and
//! comes back with `slint::invoke_from_event_loop`. Secrets go to the OS
//! keychain only and are never printed.

#![cfg_attr(all(windows, not(debug_assertions)), windows_subsystem = "windows")]

mod agentopts;
mod datetime;
mod demo;
mod detail;
mod docker;
mod engine;
mod environments;
mod forms;
mod help;
mod hosts;
mod imageupdates;
mod impact;
mod infra;
mod inventory;
mod kube;
mod linechart;
mod loading;
mod menus;
mod monitoring;
mod nav;
mod operations;
mod overview;
mod pagecache;
mod pages;
mod panels;
mod password;
mod platforms;
mod record;
mod recover;
mod repomove;
mod reports;
mod rows;
mod search;
mod searchdetail;
mod sections;
mod servers;
mod servicemap;
mod stacks;
mod stepup;
mod templates;
mod term;
mod terminals;
mod update;
mod webpage;
mod webview;

use std::cell::{Cell, RefCell};
use std::path::PathBuf;
use std::rc::Rc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::time::{Duration, Instant};

use slint::{ComponentHandle, ModelRc, SharedString, VecModel};
use tokio::sync::watch;
use wemanageit::{Auth, Client};
use wmi_desktop_core::live::{LiveState, Router};
use wmi_desktop_core::server::{self, Compatibility};
use wmi_desktop_core::settings::{settings_path, Density, Motion, SavedServer, Settings, Theme};
use wmi_desktop_core::signin::{self, BrowserSignIn, Callback};
use wmi_desktop_platform::keychain::{Keychain, Secret};
use wmi_desktop_platform::loopback::Loopback;

// The Slint UI, compiled in its own crate (crates/ui).
pub use wmi_desktop_ui::*;

/// How long the browser has to come back.
const BROWSER_WAIT: Duration = Duration::from_secs(300);

/// A signed-in server.
struct Connection {
    address: String,
    client: Client,
    router: Router,
    stop: watch::Sender<bool>,
}

/// A browser sign-in in progress.
struct Pending {
    url: String,
    cancel: Arc<AtomicBool>,
    deadline: Instant,
}

struct App {
    ui: slint::Weak<AppWindow>,
    // Foreground tasks spawned here show the top bar (src/loading.rs).
    rt: loading::Rt,
    settings: RefCell<Settings>,
    settings_file: Option<PathBuf>,
    keychain: Keychain,
    conn: RefCell<Option<Connection>>,
    pending: RefCell<Option<Pending>>,
    ticker: slint::Timer,
    // The list pages (pages.rs).
    data: RefCell<pages::Data>,
    visible: RefCell<Vec<usize>>,
    generation: Cell<u64>,
    pane: RefCell<Option<pages::Pane>>,
    pane_stop: RefCell<Option<watch::Sender<bool>>>,
    // The open terminals, one per tab, and the chosen tab.
    terms: RefCell<Vec<term::Session>>,
    term_current: Cell<usize>,
    reload: slint::Timer,
    poll: slint::Timer,
    // Inbox items already seen, so only new ones raise an OS notification.
    // None until the first fetch after connecting.
    seen: RefCell<Option<std::collections::HashSet<i64>>>,
    // Confirm It's You (stepup.rs).
    step_up: RefCell<Option<stepup::StepUp>>,
    // A password sign-in waiting for its authenticator code.
    code_challenge: RefCell<Option<wmi_desktop_core::signin::CodeChallenge>>,
    // A downloaded, verified update, and the daily check.
    update_file: RefCell<Option<std::path::PathBuf>>,
    update_timer: slint::Timer,
    // Search: the latest query's number (older answers are dropped), the
    // pause before asking, and the hits shown.
    search_generation: Cell<u64>,
    search_timer: slint::Timer,
    search_hits: RefCell<Vec<search::Hit>>,
    // The server page (mockup 04) and its tab.
    server: RefCell<Option<wmi_desktop_core::models::Environment>>,
    server_tab: Cell<i32>,
    // The stack page (mockup 05), its tab, and the environment variables
    // whose values the person chose to show.
    stack: RefCell<Option<pages::StackPage>>,
    stack_tab: Cell<i32>,
    // The image updates ticked on the Images page, by server and reference.
    checked: RefCell<std::collections::HashSet<String>>,
    // The notifications popover's items, by row.
    preview_ids: RefCell<Vec<i64>>,
    // The service chosen on the Service Map (mockup 16), or -1.
    // The open Deploy dialog (mockup 15); dropped when it closes.
    // A platform cluster's page (mockup 14) and its tab.
    platform: RefCell<Option<platforms::Cluster>>,
    platform_tab: Cell<i32>,
    // The logs pane: paused, and its lines before the filter.
    paused: Cell<bool>,
    log_raw: RefCell<String>,
    // The Operations pages (mockups 17–23).
    ops: RefCell<operations::OpsState>,
    // Web pages in the window (webpage.rs): the web view once made, whether
    // this computer cannot make one, where the page area is, and the check
    // that hides it under menus.
    web: RefCell<Option<webview::Pane>>,
    web_failed: std::cell::Cell<bool>,
    // The sidebar by workspace area (nav.rs).
    nav: RefCell<nav::Nav>,
    // The open form (forms/mod.rs) and a secret shown once.
    form: RefCell<Option<forms::Form>>,
    /// A page's own form (the Stack settings) kept while a dialog shows
    /// over it, with the page it belongs to.
    form_under: RefCell<Option<(Section, forms::Form)>>,
    secret: RefCell<Option<String>>,
    web_bounds: std::cell::Cell<(f32, f32, f32, f32)>,
    web_timer: slint::Timer,
    #[cfg(target_os = "linux")]
    gtk_timer: slint::Timer,
}

thread_local! {
    static APP: RefCell<Option<Rc<App>>> = const { RefCell::new(None) };
}

/// Runs `f` with the app on the UI thread, from any thread.
fn on_ui(f: impl FnOnce(&Rc<App>, &AppWindow) + Send + 'static) {
    let _ = slint::invoke_from_event_loop(move || {
        let app = APP.with(|a| a.borrow().clone());
        if let Some(app) = app {
            if let Some(ui) = app.ui.upgrade() {
                f(&app, &ui);
            }
        }
    });
}

fn arg(args: &[String], name: &str) -> Option<String> {
    args.iter().position(|a| a == name).and_then(|i| args.get(i + 1).cloned())
}

fn main() {
    let args: Vec<String> = std::env::args().collect();
    if args.iter().any(|a| a == "--version") {
        println!("WeManageIt Desktop {}", wmi_desktop_core::APP_VERSION);
        return;
    }
    // Panics go to the signed-in server too (src/reports.rs).
    reports::install();
    let ui = AppWindow::new().expect("create the window");
    let state = ui.global::<AppState>();
    state.set_app_version(wmi_desktop_core::APP_VERSION.into());
    state.set_keychain_name(wmi_desktop_platform::keychain_name().into());
    state.set_platform_mac(cfg!(target_os = "macos"));

    let _quit = exit_after(&ui, &args);
    if let Some(which) = arg(&args, "--demo") {
        // --edition status|observe|vulnerabilities|backup previews a
        // standalone edition's shell on any demo page.
        let edition = arg(&args, "--edition").unwrap_or_default();
        // --hidden-sections (and --demo sections) shows a person who hid
        // some sections; --collapsed shows the sidebar collapsed.
        let hidden = which == "sections" || args.iter().any(|a| a == "--hidden-sections");
        let mut view = if hidden { sections::demo_view() } else { sections::View::default() };
        view.collapsed = args.iter().any(|a| a == "--collapsed");
        nav::wire_demo(&ui, &edition, view);
        datetime::wire_demo(&ui);
        // --search-detail minimal|basic|standard|detailed|full shows search
        // results at that level of detail.
        searchdetail::wire_demo(&ui, &arg(&args, "--search-detail").unwrap_or_else(|| "minimal".into()));
        demo::show(&ui, &which);
        demo::edition(&ui, &which, &edition);
        // --as-of shows a page whose Server state is five minutes old, with
        // the Server's problem; --waiting shows Waiting For The Server.
        if args.iter().any(|a| a == "--as-of") {
            let note = pagecache::Note { at: Some(operations::now() - 300), problem: "The agent did not answer: connection refused".into(), waiting: None };
            if let Some((text, problem)) = pagecache::age_note(&note, operations::now()) {
                state.set_as_of(text.into());
                state.set_as_of_problem(problem.into());
            }
        }
        if args.iter().any(|a| a == "--waiting") {
            state.set_as_of("Waiting For The Server…".into());
        }
        let _keys = demo_keys(&ui, &args);
        // --light shows any demo page in the light theme.
        if args.iter().any(|a| a == "--light") {
            state.set_theme_choice(1);
        }
        // --text-size large|largest and --show-help show any demo page at
        // that text size, or with the explanations on.
        match arg(&args, "--text-size").as_deref() {
            Some("large") => state.set_text_size_choice(1),
            Some("largest") => state.set_text_size_choice(2),
            _ => {}
        }
        if args.iter().any(|a| a == "--show-help") {
            state.set_help_choice(true);
        }
        if args.iter().any(|a| a == "--easy-font") {
            state.set_easy_font_choice(true);
        }
        // --help-open <item> opens that item's help pop-up once the page
        // is drawn (help.rs).
        let help_open = slint::Timer::default();
        if let Some(item) = arg(&args, "--help-open") {
            let w = ui.as_weak();
            help_open.start(slint::TimerMode::SingleShot, Duration::from_millis(1500), move || {
                if let Some(ui) = w.upgrade() {
                    ui.global::<AppState>().set_help_demo(item.as_str().into());
                }
            });
        }
        // --area-open shows the Workspace Area menu open.
        if args.iter().any(|a| a == "--area-open") {
            state.set_area_open(true);
        }
        ui.run().expect("run the window");
        return;
    }

    // --test-core <address> (debug builds only) uses no settings file.
    let test_core = if cfg!(debug_assertions) { arg(&args, "--test-core") } else { None };
    let settings_file = if test_core.is_some() { None } else { wmi_desktop_platform::config_dir().map(|d| settings_path(&d)) };
    let settings = settings_file.as_deref().map(Settings::load).unwrap_or_default();
    state.set_settings_location(
        settings_file.as_deref().map(|p| p.display().to_string()).unwrap_or_else(|| "Not saved: no config folder was found.".into()).into(),
    );
    let app = Rc::new(App {
        ui: ui.as_weak(),
        rt: loading::Rt::new(tokio::runtime::Builder::new_multi_thread().worker_threads(2).enable_all().build().expect("start the runtime")),
        settings: RefCell::new(settings),
        settings_file,
        keychain: Keychain,
        conn: RefCell::new(None),
        pending: RefCell::new(None),
        ticker: slint::Timer::default(),
        data: RefCell::default(),
        visible: RefCell::default(),
        generation: Cell::new(0),
        pane: RefCell::new(None),
        pane_stop: RefCell::new(None),
        terms: RefCell::new(Vec::new()),
        term_current: Cell::new(0),
        reload: slint::Timer::default(),
        poll: slint::Timer::default(),
        seen: RefCell::new(None),
        step_up: RefCell::new(None),
        code_challenge: RefCell::new(None),
        update_file: RefCell::new(None),
        update_timer: slint::Timer::default(),
        search_generation: Cell::new(0),
        search_timer: slint::Timer::default(),
        search_hits: RefCell::default(),
        server: RefCell::new(None),
        server_tab: Cell::new(0),
        stack: RefCell::new(None),
        stack_tab: Cell::new(0),
        checked: RefCell::default(),
        preview_ids: RefCell::default(),
        platform: RefCell::new(None),
        platform_tab: Cell::new(0),
        paused: Cell::new(false),
        log_raw: RefCell::default(),
        ops: RefCell::default(),
        web: RefCell::new(None),
        web_failed: Cell::new(false),
        nav: RefCell::new(nav::Nav::default()),
        form: RefCell::new(None),
        form_under: RefCell::new(None),
        secret: RefCell::new(None),
        web_bounds: Cell::new((0.0, 0.0, 0.0, 0.0)),
        web_timer: slint::Timer::default(),
        #[cfg(target_os = "linux")]
        gtk_timer: slint::Timer::default(),
    });
    APP.with(|a| *a.borrow_mut() = Some(app.clone()));
    wire(&app, &ui);
    {
        let weak = ui.as_weak();
        loading::wire(move |on| {
            if let Some(ui) = weak.upgrade() {
                ui.global::<AppState>().set_top_progress(on);
            }
        });
    }
    pages::wire(&app, &ui);
    stepup::wire(&app, &ui);
    password::wire(&app, &ui);
    menus::wire(&app, &ui);
    update::wire(&app, &ui);
    search::wire(&app, &ui);
    searchdetail::wire(&app, &ui);
    webpage::wire(&app, &ui);
    nav::wire(&app, &ui);
    forms::wire(&app, &ui);
    datetime::wire(&app, &ui);
    sections::wire(&app, &ui);
    help::wire(&app, &ui);
    app.show_saved(&ui);

    if let Some(address) = test_core {
        if args.iter().any(|a| a == "--light") {
            ui.global::<AppState>().set_theme_choice(1);
        }
        test_connect(&app, &ui, &address, &arg(&args, "--web-page").unwrap_or_default());
    }
    // Reconnect to the server used last, when its sign-in is in the keychain.
    let last = app.settings.borrow().last_server.clone();
    if let Some(i) = app.settings.borrow().servers.iter().position(|s| s.address == last) {
        app.open_saved(&ui, i);
    }
    ui.run().expect("run the window");
    // Closing the web view lets its browser processes end with the app.
    app.web_close();
    let conn = app.conn.borrow_mut().take();
    if let Some(conn) = conn {
        let _ = conn.stop.send(true);
    }
    app.install_on_quit();
    // The app (and its runtime) ends here, while the runtime's threads still
    // run, not as the thread-local's destructor once the process is exiting:
    // see loading::Rt's Drop.
    APP.with(|a| a.borrow_mut().take());
}

/// `--test-core <address> [--web-page /#Page]`, debug builds only: signs in
/// to a local test server (a Core, or a stand-in that serves the web app) with the test
/// session `desktop-test-session` and opens a web page in the window, to try
/// the web view without a real sign-in.
fn test_connect(app: &Rc<App>, ui: &AppWindow, address: &str, page: &str) {
    let Ok(http) = wmi_desktop_core::http_client() else { return };
    let auth = Auth::Session { cookie: "wmi_session".into(), token: "desktop-test-session".into() };
    let Ok(client) = Client::with_auth(address, auth, http) else { return };
    ui.global::<AppState>().set_page(Page::Shell);
    app.connect(ui, address, client);
    if !page.is_empty() {
        // After the first page the connection opens has loaded.
        let page = page.to_string();
        slint::Timer::single_shot(Duration::from_secs(6), move || on_ui(move |app, _| app.open_web(&page)));
    }
}

/// `--exit-after N [--screenshot file]`, for smoke runs in CI.
fn exit_after(ui: &AppWindow, args: &[String]) -> slint::Timer {
    let timer = slint::Timer::default();
    if let Some(secs) = arg(args, "--exit-after") {
        let secs: u64 = secs.parse().unwrap_or(5);
        let shot = arg(args, "--screenshot");
        // `--height N`: a taller window, to see a whole page in a shot;
        // `--width N` a narrower or wider one (1280 checks that tables do
        // not scroll sideways).
        let height = arg(args, "--height").and_then(|h| h.parse::<f32>().ok());
        let width = arg(args, "--width").and_then(|w| w.parse::<f32>().ok());
        if height.is_some() || width.is_some() {
            ui.window().set_size(slint::LogicalSize::new(width.unwrap_or(1400.0), height.unwrap_or(860.0)));
        }
        let weak = ui.as_weak();
        timer.start(slint::TimerMode::SingleShot, Duration::from_secs(secs), move || {
            if let (Some(path), Some(ui)) = (shot.as_ref(), weak.upgrade()) {
                match ui.window().take_snapshot() {
                    Ok(img) => match save_png(path, img.width(), img.height(), img.as_bytes()) {
                        Ok(()) => println!("screenshot saved: {path}"),
                        Err(e) => eprintln!("screenshot failed: {e}"),
                    },
                    Err(e) => eprintln!("screenshot failed: {e}"),
                }
            }
            let _ = slint::quit_event_loop();
        });
    }
    timer
}

/// `--keys tab,enter,esc` (demo only): presses those keys in the window, one
/// every half second from `--keys-after` seconds (default 20), so a keyboard
/// check needs nothing outside the app.
fn demo_keys(ui: &AppWindow, args: &[String]) -> slint::Timer {
    use slint::platform::{Key, WindowEvent};
    let timer = slint::Timer::default();
    let Some(list) = arg(args, "--keys") else { return timer };
    let after: u64 = arg(args, "--keys-after").and_then(|s| s.parse().ok()).unwrap_or(20);
    let keys: Vec<slint::SharedString> = list
        .split(',')
        .filter_map(|k| {
            Some(match k.trim() {
                "tab" => Key::Tab.into(),
                "backtab" => Key::Backtab.into(),
                "enter" => Key::Return.into(),
                "esc" => Key::Escape.into(),
                "space" => " ".into(),
                "left" => Key::LeftArrow.into(),
                "right" => Key::RightArrow.into(),
                "up" => Key::UpArrow.into(),
                "down" => Key::DownArrow.into(),
                _ => return None,
            })
        })
        .collect();
    let weak = ui.as_weak();
    let next = Cell::new(0usize);
    // The pacing timer lives in the first timer's callback.
    let p = Rc::new(slint::Timer::default());
    timer.start(slint::TimerMode::SingleShot, Duration::from_secs(after), move || {
        let weak = weak.clone();
        let keys = keys.clone();
        let next = next.clone();
        let p2 = p.clone();
        p.start(slint::TimerMode::Repeated, Duration::from_millis(500), move || {
            let (Some(ui), Some(text)) = (weak.upgrade(), keys.get(next.get()).cloned()) else {
                p2.stop();
                return;
            };
            next.set(next.get() + 1);
            println!("key: {text:?}");
            ui.window().dispatch_event(WindowEvent::KeyPressed { text: text.clone() });
            ui.window().dispatch_event(WindowEvent::KeyReleased { text });
        });
    });
    timer
}

fn save_png(path: &str, w: u32, h: u32, rgba: &[u8]) -> Result<(), Box<dyn std::error::Error>> {
    let file = std::fs::File::create(path)?;
    let mut enc = png::Encoder::new(std::io::BufWriter::new(file), w, h);
    enc.set_color(png::ColorType::Rgba);
    enc.set_depth(png::BitDepth::Eight);
    enc.write_header()?.write_image_data(rgba)?;
    Ok(())
}

fn host_of(address: &str) -> String {
    address.split("://").nth(1).unwrap_or(address).split('/').next().unwrap_or(address).to_string()
}

fn role_label(role: &str) -> &'static str {
    match role {
        "admin" => "Administrator",
        "operator" => "Operator",
        _ => "Viewer",
    }
}

fn initials(name: &str) -> String {
    name.chars().filter(|c| c.is_alphanumeric()).take(2).collect::<String>().to_uppercase()
}

fn chip(text: &str, tone: i32) -> Chip {
    Chip { text: text.into(), tone }
}

fn wire(app: &Rc<App>, ui: &AppWindow) {
    let state = ui.global::<AppState>();
    {
        let settings = app.settings.borrow();
        state.set_theme_choice(match settings.theme {
            Theme::System => 0,
            Theme::Light => 1,
            Theme::Dark => 2,
        });
        state.set_more_contrast_choice(settings.more_contrast);
        state.set_density_choice(match settings.density() {
            Density::Compact => 0,
            Density::Comfortable => 1,
            Density::Roomy => 2,
        });
        state.set_motion_choice(match settings.motion() {
            None => 0,
            Some(Motion::Minimal) => 1,
            Some(Motion::Balanced) => 2,
            Some(Motion::Full) => 3,
        });
        state.set_colour_vision_choice(settings.colour_vision() as i32);
        state.set_bolder_text_choice(settings.bolder_text);
        state.set_text_size_choice(settings.text_size_step() as i32);
        state.set_easy_font_choice(settings.easy_font);
        state.set_help_choice(settings.help);
    }
    state.set_reduce_motion(wmi_desktop_platform::reduce_motion());
    let a = app.clone();
    state.on_appearance_changed(move || {
        let Some(ui) = a.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        {
            let mut settings = a.settings.borrow_mut();
            settings.theme = match s.get_theme_choice() {
                0 => Theme::System,
                1 => Theme::Light,
                _ => Theme::Dark,
            };
            settings.more_contrast = s.get_more_contrast_choice();
            settings.set_density(match s.get_density_choice() {
                0 => Density::Compact,
                2 => Density::Roomy,
                _ => Density::Comfortable,
            });
            settings.set_motion(match s.get_motion_choice() {
                1 => Some(Motion::Minimal),
                2 => Some(Motion::Balanced),
                3 => Some(Motion::Full),
                _ => None,
            });
            settings.set_colour_vision(s.get_colour_vision_choice().max(0) as usize);
            settings.bolder_text = s.get_bolder_text_choice();
            settings.set_text_size_step(s.get_text_size_choice().max(0) as usize);
            settings.easy_font = s.get_easy_font_choice();
            settings.help = s.get_help_choice();
        }
        a.save_settings();
        a.web_theme();
    });
    let a = app.clone();
    state.on_check(move |address| a.check(&address));
    let a = app.clone();
    state.on_continue_in_browser(move || a.continue_in_browser());
    let a = app.clone();
    state.on_connect_api_key(move || a.connect_api_key());
    let a = app.clone();
    state.on_open_saved(move |i| {
        if let Some(ui) = a.ui.upgrade() {
            a.open_saved(&ui, i as usize);
        }
    });
    let a = app.clone();
    state.on_add_server(move || {
        if let Some(ui) = a.ui.upgrade() {
            let s = ui.global::<AppState>();
            s.set_address(SharedString::new());
            s.set_server_name(SharedString::new());
            s.set_chips(ModelRc::default());
            s.set_checked_product(SharedString::new());
            s.set_checked_middle("Manage".into());
            s.set_checked_ok(false);
            s.set_error_text(SharedString::new());
            s.set_check_text("Enter the address and choose Check.".into());
            s.set_saved_current(-1);
            s.set_page(Page::Connect);
        }
    });
    let a = app.clone();
    state.on_copy_link(move || {
        if let Some(p) = a.pending.borrow().as_ref() {
            if let Ok(mut clip) = arboard::Clipboard::new() {
                let _ = clip.set_text(p.url.clone());
            }
        }
    });
    state.on_copy_text(|text| {
        if let Ok(mut clip) = arboard::Clipboard::new() {
            let _ = clip.set_text(text.to_string());
        }
    });
    let a = app.clone();
    state.on_open_browser_again(move || {
        if let Some(p) = a.pending.borrow().as_ref() {
            let _ = wmi_desktop_platform::open_url(&p.url);
        }
    });
    let a = app.clone();
    state.on_cancel_waiting(move || a.cancel_waiting());
    let a = app.clone();
    state.on_open_in_browser(move || a.open_external(&a.web_page()));
    let a = app.clone();
    state.on_open_docs(move || a.open_web("/#wiki"));
    let a = app.clone();
    state.on_sign_out(move || a.sign_out());
}

impl App {
    /// Remembers a page or resource opened on this server, for the
    /// Overview's Continue Working.
    pub fn remember_visit(&self, mut visit: wmi_desktop_core::settings::Visit) {
        let Some(address) = self.conn.borrow().as_ref().map(|c| c.address.clone()) else { return };
        visit.at = crate::operations::now();
        let changed = {
            let mut settings = self.settings.borrow_mut();
            match settings.servers.iter_mut().find(|s| s.address == address) {
                Some(saved) => {
                    saved.visit(visit);
                    true
                }
                None => false,
            }
        };
        if changed {
            self.save_settings();
        }
    }

    /// This server's visits, newest first.
    pub fn recent(&self) -> Vec<wmi_desktop_core::settings::Visit> {
        let Some(address) = self.conn.borrow().as_ref().map(|c| c.address.clone()) else { return vec![] };
        self.settings.borrow().servers.iter().find(|s| s.address == address).map(|s| s.recent.clone()).unwrap_or_default()
    }

    fn save_settings(&self) {
        if let Some(path) = &self.settings_file {
            if let Err(e) = self.settings.borrow().save(path) {
                eprintln!("settings could not be saved: {e}");
            }
        }
    }

    fn show_saved(&self, ui: &AppWindow) {
        let settings = self.settings.borrow();
        let connected = self.conn.borrow().as_ref().map(|c| c.address.clone());
        let items: Vec<SavedServerItem> = settings
            .servers
            .iter()
            .map(|s| {
                let on = connected.as_deref() == Some(s.address.as_str());
                let who = if s.username.is_empty() { String::new() } else { format!(" · {}", s.username) };
                SavedServerItem {
                    name: s.name.as_str().into(),
                    detail: format!("{}{}", host_of(&s.address), if on { who } else { " · signed out".into() }).into(),
                    tone: if on { 1 } else { 0 },
                }
            })
            .collect();
        ui.global::<AppState>().set_saved(ModelRc::new(VecModel::from(items)));
    }

    fn check(&self, address: &str) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        s.set_busy(true);
        s.set_error_text(SharedString::new());
        s.set_check_text("Checking…".into());
        let address = address.to_string();
        self.rt.spawn(async move {
            let result = server::check(&address).await;
            on_ui(move |_, ui| {
                let s = ui.global::<AppState>();
                s.set_busy(false);
                match result {
                    Ok(check) => {
                        // The server's edition names it here once known.
                        let edition = wmi_desktop_core::edition::Edition::from_status(&check.status);
                        s.set_checked_product(if edition.is_full() { SharedString::new() } else { edition.product.as_str().into() });
                        s.set_checked_middle(edition.wordmark_middle().into());
                        let mut chips = vec![
                            if check.address.starts_with("https://") { chip("HTTPS", 1) } else { chip("This Computer", 2) },
                            chip(&format!("{} Server", edition.product), 1),
                        ];
                        let text = match &check.compatibility {
                            Compatibility::Compatible => {
                                chips.push(chip("API Compatible", 1));
                                "Ready to sign in.".to_string()
                            }
                            Compatibility::AppTooOld { min_version } => {
                                chips.push(chip("Update Needed", 3));
                                format!("This server needs WeManageIt Desktop {min_version} or later.")
                            }
                            Compatibility::ApiUnsupported { level } => {
                                chips.push(chip("Not Compatible", 3));
                                format!("This server uses API level {level}, which this version of the app does not support. Update the app.")
                            }
                        };
                        s.set_address(check.address.as_str().into());
                        if s.get_server_name().is_empty() {
                            s.set_server_name(host_of(&check.address).into());
                        }
                        s.set_chips(ModelRc::new(VecModel::from(chips)));
                        s.set_check_text(text.into());
                        s.set_checked_ok(check.compatibility.is_compatible());
                    }
                    Err(e) => {
                        s.set_chips(ModelRc::default());
                        s.set_checked_product(SharedString::new());
                        s.set_checked_middle("Manage".into());
                        s.set_checked_ok(false);
                        s.set_check_text(e.to_string().into());
                    }
                }
            });
        });
    }

    fn continue_in_browser(self: &Rc<Self>) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let address = s.get_address().to_string();
        let name = s.get_server_name().to_string();
        let lb = match Loopback::bind() {
            Ok(lb) => lb,
            Err(e) => {
                s.set_error_text(format!("Could not start the sign-in listener: {e}").into());
                return;
            }
        };
        let redirect = lb.redirect_uri();
        let attempt = BrowserSignIn::new();
        let url = attempt.authorize_url(&address, &redirect, &wmi_desktop_platform::device_name());
        let cancel = Arc::new(AtomicBool::new(false));
        *self.pending.borrow_mut() = Some(Pending { url: url.clone(), cancel: cancel.clone(), deadline: Instant::now() + BROWSER_WAIT });
        s.set_user_code(attempt.user_code.as_str().into());
        s.set_waiting_host(host_of(&address).into());
        s.set_error_text(SharedString::new());
        s.set_page(Page::Waiting);
        self.tick();
        let weak = Rc::downgrade(self);
        self.ticker.start(slint::TimerMode::Repeated, Duration::from_secs(1), move || {
            if let Some(app) = weak.upgrade() {
                app.tick();
            }
        });
        if let Err(e) = wmi_desktop_platform::open_url(&url) {
            s.set_waiting_text(format!("Could not open the browser ({e}). Use Copy Link and open it yourself.").into());
        }

        let handle = self.rt.handle().clone();
        std::thread::spawn(move || {
            let query = lb.wait_unless(BROWSER_WAIT, &cancel);
            let result = match query {
                Ok(q) => handle.block_on(attempt.finish(&address, &redirect, &Callback::from_query(&q))).map_err(|e| e.to_string()),
                Err(e) if e.kind() == std::io::ErrorKind::Interrupted => return,
                Err(_) => Err("The browser did not come back in time. Try again.".to_string()),
            };
            match result {
                Ok(signed) => {
                    let secret = match signed.client.auth() {
                        Auth::Session { cookie, token } => Some(Secret::Session { cookie, token }),
                        _ => None,
                    };
                    let username = signed.username.clone();
                    let client = signed.client;
                    on_ui(move |app, ui| {
                        app.finish_pending(ui);
                        app.signed_in(ui, &address, &name, &username, client, secret);
                    })
                }
                Err(message) => on_ui(move |app, ui| {
                    app.finish_pending(ui);
                    let s = ui.global::<AppState>();
                    s.set_page(Page::Connect);
                    s.set_error_text(message.into());
                }),
            }
        });
    }

    fn tick(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        if let Some(p) = self.pending.borrow().as_ref() {
            let left = p.deadline.saturating_duration_since(Instant::now()).as_secs();
            ui.global::<AppState>().set_waiting_text(format!("Waiting for the browser… (expires in {}:{:02})", left / 60, left % 60).into());
        }
    }

    fn finish_pending(&self, _ui: &AppWindow) {
        self.ticker.stop();
        self.pending.borrow_mut().take();
    }

    fn cancel_waiting(&self) {
        if let Some(p) = self.pending.borrow_mut().take() {
            p.cancel.store(true, Ordering::Relaxed);
        }
        self.ticker.stop();
        if let Some(ui) = self.ui.upgrade() {
            ui.global::<AppState>().set_page(Page::Connect);
        }
    }

    fn connect_api_key(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let address = s.get_address().to_string();
        let name = s.get_server_name().to_string();
        let key = s.get_api_key().to_string();
        s.set_busy(true);
        s.set_error_text(SharedString::new());
        self.rt.spawn(async move {
            let result = signin::api_key(&address, &key).await;
            let me = match &result {
                Ok(client) => client.call("GET", "/api/me", &[], None).await.ok(),
                Err(_) => None,
            };
            on_ui(move |app, ui| {
                let s = ui.global::<AppState>();
                s.set_busy(false);
                s.set_api_key(SharedString::new());
                match result {
                    Ok(client) => {
                        let username = me.as_ref().and_then(|m| m.get("username")).and_then(|v| v.as_str()).unwrap_or("API key").to_string();
                        app.signed_in(ui, &address, &name, &username, client, Some(Secret::ApiKey(key)));
                    }
                    Err(e) => s.set_error_text(e.to_string().into()),
                }
            });
        });
    }

    /// Opens a saved server with the sign-in from the keychain, or asks to
    /// sign in again.
    fn open_saved(&self, ui: &AppWindow, index: usize) {
        let Some(saved) = self.settings.borrow().servers.get(index).cloned() else { return };
        let s = ui.global::<AppState>();
        s.set_saved_current(index as i32);
        s.set_address(saved.address.as_str().into());
        s.set_server_name(saved.name.as_str().into());
        let secret = match self.keychain.load(&saved.address) {
            Ok(Some(secret)) => secret,
            _ => {
                s.set_error_text("Sign in to this server again.".into());
                self.check(&saved.address);
                return;
            }
        };
        let auth = match &secret {
            Secret::Session { cookie, token } => Auth::Session { cookie: cookie.clone(), token: token.clone() },
            Secret::ApiKey(k) => Auth::ApiKey(k.clone()),
        };
        let client = match wmi_desktop_core::http_client().and_then(|http| Client::with_auth(&saved.address, auth, http)) {
            Ok(c) => c,
            Err(e) => {
                s.set_error_text(e.to_string().into());
                return;
            }
        };
        s.set_busy(true);
        self.rt.spawn(async move {
            let me = client.call("GET", "/api/me", &[], None).await;
            on_ui(move |app, ui| {
                let s = ui.global::<AppState>();
                s.set_busy(false);
                match me {
                    Ok(me) => {
                        let username = me.get("username").and_then(|v| v.as_str()).unwrap_or(&saved.username).to_string();
                        app.signed_in(ui, &saved.address, &saved.name, &username, client, Some(secret));
                    }
                    Err(e) => {
                        s.set_page(Page::Connect);
                        s.set_error_text(
                            if e.status() == Some(401) { "Your sign-in has ended. Sign in again.".to_string() } else { format!("Could not connect: {e}") }
                                .into(),
                        );
                        app.check(&saved.address);
                    }
                }
            });
        });
    }

    /// Stores the sign-in, remembers the server and opens the shell.
    fn signed_in(&self, ui: &AppWindow, address: &str, name: &str, username: &str, client: Client, secret: Option<Secret>) {
        let keychain = self.keychain;
        let stored = match &secret {
            Some(secret) => self.keychain.save(address, secret).is_ok(),
            None => false,
        };
        if !stored {
            eprintln!("No keychain is available; the sign-in is kept only until the app closes.");
        }
        // Keep the keychain in step when Core rotates the session token.
        let owner = address.to_string();
        let client = client.on_session_rotated(move |auth| {
            if let Auth::Session { cookie, token } = auth {
                let _ = keychain.save(&owner, &Secret::Session { cookie: cookie.clone(), token: token.clone() });
            }
        });
        {
            let mut settings = self.settings.borrow_mut();
            settings.remember(SavedServer {
                address: address.to_string(),
                name: if name.is_empty() { host_of(address) } else { name.to_string() },
                sign_in: match secret {
                    Some(Secret::ApiKey(_)) => "apiKey".into(),
                    _ => "session".into(),
                },
                username: username.to_string(),
                ..Default::default()
            });
        }
        self.save_settings();
        self.connect(ui, address, client);
        self.check_updates();
    }

    fn connect(&self, ui: &AppWindow, address: &str, client: Client) {
        if let Some(old) = self.conn.borrow_mut().take() {
            let _ = old.stop.send(true);
        }
        reports::signed_in(&client, self.rt.handle());
        self.web_forget();
        let (stop, stop_rx) = watch::channel(false);
        let (state_tx, mut state_rx) = watch::channel(LiveState::Connecting);
        let router = Router::new();
        // Every change reaches the page cache, which forgets what it covers.
        router.set_tap(std::sync::Arc::new(|changes: Option<&[wemanageit::LiveChange]>| match changes {
            Some(c) => {
                pagecache::apply(c);
            }
            None => pagecache::resync(),
        }));
        // The live connection and its watchers last as long as the sign-in:
        // never the top bar's work.
        loading::in_background(|| {
            {
                let router = router.clone();
                let client = client.clone();
                self.rt.spawn(async move { router.run(client, state_tx, stop_rx).await });
            }
            {
                let mut stop_rx = stop.subscribe();
                self.rt.spawn(async move {
                    loop {
                        tokio::select! {
                            _ = stop_rx.changed() => return,
                            changed = state_rx.changed() => {
                                if changed.is_err() { return; }
                                let live = match *state_rx.borrow() {
                                    LiveState::Connecting => 0,
                                    LiveState::Live => 1,
                                    LiveState::Reconnecting => 2,
                                };
                                on_ui(move |_, ui| ui.global::<AppState>().set_live_state(live));
                            }
                        }
                    }
                });
            }
            // Approvals waiting: checked every minute until Core sends an
            // "approval requested" event (docs/DESKTOP.md, known limits).
            {
                let mut stop_rx = stop.subscribe();
                self.rt.spawn(async move {
                    let mut every = tokio::time::interval(std::time::Duration::from_secs(60));
                    loop {
                        tokio::select! {
                            _ = stop_rx.changed() => return,
                            _ = every.tick() => on_ui(|app, _| loading::in_background(|| app.poll_approvals())),
                        }
                    }
                });
            }
            operations::catalog::forget_workspaces();
            // Each list refreshes when what it shows changes.
            for key in pages::LIVE_KEYS.into_iter().chain(operations::catalog::live_keys()) {
                let mut changed = router.subscribe(key);
                let mut stop_rx = stop.subscribe();
                self.rt.spawn(async move {
                    loop {
                        tokio::select! {
                            _ = stop_rx.changed() => return,
                            c = changed.changed() => {
                                if c.is_err() { return; }
                                on_ui(move |app, _| loading::in_background(|| app.on_live(key)));
                            }
                        }
                    }
                });
            }
        });
        let settings = self.settings.borrow();
        let saved = settings.servers.iter().find(|s| s.address == address).cloned().unwrap_or_default();
        drop(settings);
        let s = ui.global::<AppState>();
        s.set_server_label(saved.name.as_str().into());
        s.set_server_host(host_of(address).into());
        s.set_username(saved.username.as_str().into());
        s.set_initials(initials(&saved.username).into());
        s.set_live_state(0);
        s.set_server_count(0);
        s.set_open_alerts(0);
        s.set_unread_count(0);
        *self.seen.borrow_mut() = None;
        self.ops.borrow_mut().seen_approvals = None;
        s.set_approvals_count(0);
        s.set_incidents_count(0);
        s.set_term_open(false);
        s.set_page(Page::Shell);
        *self.conn.borrow_mut() = Some(Connection { address: address.to_string(), client: client.clone(), router, stop });
        self.show_saved(ui);
        // The server's edition decides the sidebar's pages and the first
        // one; a server that cannot say runs everything.
        let area = saved.area.clone();
        let status_client = client.clone();
        self.rt.spawn(async move {
            let status: Option<wmi_desktop_core::models::AuthStatus> = status_client.call_as("GET", "/api/auth/status", &[], None).await.ok();
            let edition = status.as_ref().map(wmi_desktop_core::edition::Edition::from_status).unwrap_or_default();
            on_ui(move |app, _| {
                app.nav_edition(edition);
                app.nav_start(&area);
            });
        });
        // The sidebar's Automation workspace and Website pickers, whichever
        // page opens first.
        self.load_pickers(|_| {});
        self.refresh_counts();

        // Who is signed in, the server's version and its compatibility.
        let client_base = client.base_url().to_string();
        self.rt.spawn(async move {
            let me = client.call("GET", "/api/me", &[], None).await.ok();
            on_ui(move |app, ui| {
                let s = ui.global::<AppState>();
                if let Some(me) = me {
                    let role = me.get("role").and_then(|v| v.as_str()).unwrap_or("");
                    s.set_role_label(role_label(role).into());
                    app.nav_role(role);
                    // The page cache is kept for this person with this role on
                    // this server; anyone else starts afresh.
                    let who = me.get("id").or_else(|| me.get("username")).and_then(|v| v.as_str()).unwrap_or("");
                    pagecache::set_scope(&format!("{}|{who}|{role}", client_base));
                    // The person's date and time settings, for every time
                    // the app's own pages show.
                    datetime::load(app);
                    searchdetail::load(app);
                    // Hidden sections and the collapsed sidebar.
                    sections::apply(app, me.get("sections").map(sections::parse).unwrap_or_default(), "");
                    let version = me.get("serverVersion").and_then(|v| v.as_str()).unwrap_or("");
                    s.set_server_version_text(if version.is_empty() { "API compatible".into() } else { format!("Server {version} · API compatible").into() });
                }
            });
        });
    }

    fn sign_out(&self) {
        reports::signed_out();
        let Some(ui) = self.ui.upgrade() else { return };
        self.web_forget();
        self.nav_forget();
        self.close_pane();
        self.drop_step_up();
        self.close_step_up();
        self.poll.stop();
        operations::catalog::forget_workspaces();
        self.detach_all_terminals();
        self.close_search();
        // Nothing of the last server stays in memory, shown values included.
        *self.data.borrow_mut() = pages::Data::None;
        *self.stack.borrow_mut() = None;
        self.checked.borrow_mut().clear();
        templates::keep(templates::View::default());
        templates::reset();
        datetime::forget();
        pagecache::clear();
        searchdetail::forget();
        searchdetail::show(&ui.global::<AppState>(), "");
        datetime::show(&ui.global::<AppState>(), "");
        let conn = self.conn.borrow_mut().take();
        if let Some(conn) = conn {
            let _ = conn.stop.send(true);
            let client = conn.client.clone();
            // Ends the session on the server too; the keychain entry goes
            // either way.
            self.rt.spawn(async move {
                let _ = client.call("POST", "/api/auth/logout", &[], None).await;
            });
            if let Err(e) = self.keychain.forget(&conn.address) {
                eprintln!("{e}");
            }
        }
        let s = ui.global::<AppState>();
        s.set_term_open(false);
        s.set_page(Page::Connect);
        s.set_checked_ok(false);
        s.set_chips(ModelRc::default());
        s.set_checked_product(SharedString::new());
        s.set_checked_middle("Manage".into());
        self.show_saved(&ui);
    }
}
