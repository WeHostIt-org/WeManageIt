//! The Web Page section: pages the app does not draw itself, shown from the
//! web app inside the window (webview.rs). When this computer cannot show a
//! web view (none installed, or a Linux Wayland session), they open in the
//! browser as before.

use std::rc::Rc;
use std::time::Duration;

use slint::ComponentHandle;

use crate::webview::{Ask, Look, Pane};
use crate::{on_ui, App, AppState, AppWindow, Graphite, Page, Section};

pub fn wire(app: &Rc<App>, ui: &AppWindow) {
    let s = ui.global::<AppState>();
    let a = app.clone();
    s.on_web_slot(move |x, y, w, h| a.web_place(x, y, w, h));
    let a = app.clone();
    s.on_web_reload(move || {
        if let Some(p) = a.web.borrow().as_ref() {
            p.reload();
        }
    });
    let a = app.clone();
    s.on_web_back(move || {
        if let Some(p) = a.web.borrow().as_ref() {
            p.back();
        }
    });
    let a = app.clone();
    s.on_web_here(move || {
        let page = a.web_page();
        a.open_web(&page);
    });
    let a = app.clone();
    s.on_web_outside(move || {
        let page = a.web.borrow().as_ref().map(|p| p.page.borrow().clone()).unwrap_or_default();
        a.open_external(&page);
    });
}

/// The page's name for the heading, from a web page path such as
/// `/#Image%20updates` or `/search?q=x`.
pub fn title_of(page: &str) -> String {
    let hash = page.split_once('#').map(|(_, h)| h).unwrap_or("");
    // Without a page: the app's own name (a standalone app's where it runs
    // alone).
    let name = if hash.is_empty() {
        if page.starts_with("/search") {
            "Search"
        } else {
            return crate::nav::product();
        }
    } else {
        hash
    };
    let decoded = decode(name.split('?').next().unwrap_or(""));
    let first = decoded.split('/').next().unwrap_or("").to_string();
    if first.is_empty() {
        return crate::nav::product();
    }
    // A sidebar page has the sidebar's name (Actions is Scripts).
    if let Some(it) = crate::nav::ITEMS.iter().find(|it| it.page == first) {
        return it.label.to_string();
    }
    crate::rows::title_case(&first)
}

/// Undoes percent-encoding; anything malformed stays as it is.
fn decode(s: &str) -> String {
    let b = s.as_bytes();
    let mut out = Vec::with_capacity(b.len());
    let mut i = 0;
    while i < b.len() {
        if b[i] == b'%' && i + 2 < b.len() {
            if let Some(v) = std::str::from_utf8(&b[i + 1..i + 3]).ok().and_then(|h| u8::from_str_radix(h, 16).ok()) {
                out.push(v);
                i += 3;
                continue;
            }
        }
        out.push(b[i]);
        i += 1;
    }
    String::from_utf8_lossy(&out).into_owned()
}

impl App {
    /// Shows `page` (a path under the server, such as `/#Boards`) from the
    /// web app inside the window, or in the browser when the window cannot.
    pub fn open_web(self: &Rc<Self>, page: &str) {
        if self.not_included(crate::nav::item_for_web(page)) {
            return;
        }
        let Some(client) = self.client() else { return };
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        s.set_web_title(title_of(page).into());
        s.set_web_page(page.into());
        // Without a web view the page opens in the browser, and the section
        // says why.
        if self.web_failed.get() {
            s.set_section(Section::Web);
            self.open_external(page);
            return;
        }
        if self.web.borrow().is_none() {
            match self.make_web(&ui, page) {
                Ok(p) => *self.web.borrow_mut() = Some(p),
                Err(why) => {
                    self.web_failed.set(true);
                    s.set_web_note(why.into());
                    s.set_section(Section::Web);
                    self.open_external(page);
                    return;
                }
            }
            if let Some(p) = self.web.borrow().as_ref() {
                if let Ok(mut c) = p.client.write() {
                    *c = Some(client);
                }
            }
        } else if let Some(p) = self.web.borrow().as_ref() {
            if let Ok(mut c) = p.client.write() {
                *c = Some(client);
            }
            p.show(page);
        }
        s.set_section(Section::Web);
        self.poll.stop();
        let weak = Rc::downgrade(self);
        self.web_timer.start(slint::TimerMode::Repeated, Duration::from_millis(150), move || {
            if let Some(app) = weak.upgrade() {
                app.web_visibility();
            }
        });
        self.web_visibility();
    }

    fn make_web(self: &Rc<Self>, ui: &AppWindow, page: &str) -> Result<Pane, String> {
        let handle = ui.window().window_handle();
        #[cfg(target_os = "linux")]
        {
            use wry::raw_window_handle::{HasWindowHandle, RawWindowHandle};
            if matches!(handle.window_handle().map(|h| h.as_raw()), Ok(RawWindowHandle::Wayland(_))) {
                return Err("Web pages open in your browser on Wayland.".into());
            }
            gtk::init().map_err(|e| format!("Web pages open in your browser: GTK did not start ({e})."))?;
        }
        let look = look(ui);
        // Beside the settings file; with none (test runs), WebView2's default.
        let data = self.settings_file.as_ref().and_then(|_| wmi_desktop_platform::config_dir()).map(|d| d.join("webview"));
        let rt = self.rt.handle().clone();
        let pane = Pane::new(&handle, data, rt, &look, page, |ask| on_ui(move |app, _| app.web_ask(ask)))
            .map_err(|e| format!("Web pages open in your browser: this computer has no web view ({e})."))?;
        #[cfg(target_os = "linux")]
        {
            // WebKitGTK runs on GTK's loop, which winit does not drive.
            self.gtk_timer.start(slint::TimerMode::Repeated, Duration::from_millis(16), || {
                while gtk::events_pending() {
                    gtk::main_iteration_do(false);
                }
            });
        }
        Ok(pane)
    }

    /// The page area moved or changed size.
    fn web_place(&self, x: f32, y: f32, w: f32, h: f32) {
        self.web_bounds.set((x, y, w, h));
        if let Some(p) = self.web.borrow().as_ref() {
            p.place(x, y, w, h);
        }
        self.web_visibility();
    }

    /// The web view sits over the window, so it hides while a menu, the
    /// search results or a dialog is open over the page, and when another
    /// section is shown.
    fn web_visibility(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let on = s.get_page() == Page::Shell && s.get_section() == Section::Web;
        if !on {
            self.web_timer.stop();
        }
        let covered = s.get_search_open() || s.get_inbox_open() || s.get_account_open() || s.get_switcher_open() || s.get_step_up_open();
        let placed = self.web_bounds.get().2 > 1.0;
        if let Some(p) = self.web.borrow().as_ref() {
            p.set_visible(on && placed && !covered);
        }
    }

    /// Leaving the Web Page section.
    pub fn web_leave(&self) {
        if let Some(p) = self.web.borrow().as_ref() {
            p.set_visible(false);
            p.stop_streams();
        }
        self.web_timer.stop();
    }

    /// Signed out or switched server.
    pub fn web_forget(&self) {
        if let Some(p) = self.web.borrow().as_ref() {
            p.forget();
        }
        self.web_timer.stop();
    }

    /// The window closed: the web view goes, and with it its processes.
    pub fn web_close(&self) {
        self.web_timer.stop();
        let Some(p) = self.web.borrow_mut().take() else { return };
        p.stop_streams();
        drop(p);
        // Closing finishes on the window's message loop; without a moment of
        // it, WebView2's browser process outlives the app.
        let stop = slint::Timer::default();
        stop.start(slint::TimerMode::SingleShot, Duration::from_millis(400), || {
            let _ = slint::quit_event_loop();
        });
        let _ = slint::run_event_loop_until_quit();
    }

    /// Appearance changed: the page follows at once.
    pub fn web_theme(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        if let Some(p) = self.web.borrow().as_ref() {
            p.set_look(&look(&ui));
        }
    }

    fn web_ask(&self, ask: Ask) {
        let web = self.web.borrow();
        let Some(pane) = web.as_ref() else { return };
        match ask {
            // A page loaded (a link, Back, Reload): its start-up script has the
            // appearance from when the view was made, so it gets today's.
            Ask::Reset => {
                pane.stop_streams();
                if let Some(ui) = self.ui.upgrade() {
                    pane.set_look(&look(&ui));
                }
            }
            Ask::Close(id) => {
                if let Some(h) = pane.streams.borrow_mut().remove(&id) {
                    h.abort();
                }
            }
            Ask::Events(id, path) => {
                let Some(client) = self.client() else {
                    pane.ended(id);
                    return;
                };
                let task = self.rt.spawn(async move {
                    if let Ok(mut stream) = client.events(&path, &[]).await {
                        on_ui(move |app, _| app.web_deliver(id, "open", ""));
                        while let Some(Ok(ev)) = stream.next().await {
                            let kind = if ev.event.is_empty() { "message".to_string() } else { ev.event };
                            let data = ev.data;
                            on_ui(move |app, _| app.web_deliver(id, &kind, &data));
                        }
                    }
                    on_ui(move |app, _| {
                        if let Some(p) = app.web.borrow().as_ref() {
                            p.ended(id);
                        }
                    });
                });
                pane.streams.borrow_mut().insert(id, task.abort_handle());
            }
        }
    }

    fn web_deliver(&self, id: u64, kind: &str, data: &str) {
        if let Some(p) = self.web.borrow().as_ref() {
            if p.streams.borrow().contains_key(&id) {
                p.deliver(id, kind, data);
            }
        }
    }
}

/// The app's appearance as a web page takes it. Read from the choices
/// themselves, not from Graphite and Tokens, which follow them only once
/// the window has updated.
fn look(ui: &AppWindow) -> Look {
    let s = ui.global::<AppState>();
    let dark = match s.get_theme_choice() {
        1 => false,
        2 => true,
        _ => ui.global::<Graphite>().get_dark_mode(),
    };
    Look {
        dark,
        contrast: s.get_more_contrast_choice(),
        help: s.get_help_choice(),
        motion: ["auto", "minimal", "balanced", "full"].get(s.get_motion_choice().max(0) as usize).copied().unwrap_or("auto"),
        density: ["compact", "comfortable", "roomy"].get(s.get_density_choice().max(0) as usize).copied().unwrap_or("comfortable"),
        colour_vision: wmi_desktop_core::settings::COLOUR_VISIONS.get(s.get_colour_vision_choice().max(0) as usize).copied().unwrap_or("standard"),
        bolder_text: s.get_bolder_text_choice(),
        text_size: wmi_desktop_core::settings::TEXT_SIZES.get(s.get_text_size_choice().max(0) as usize).copied().unwrap_or(16),
        easy_font: s.get_easy_font_choice(),
    }
}

#[cfg(test)]
mod tests {
    use super::title_of;

    #[test]
    fn names_pages() {
        assert_eq!(title_of("/#Boards"), "Boards");
        assert_eq!(title_of("/#Image%20updates"), "Image Updates");
        assert_eq!(title_of("/#inventory/asset/a1"), "Inventory");
        assert_eq!(title_of("/search?q=x"), "Search");
        assert_eq!(title_of("/#Actions?workspace=w1&script=a1"), "Scripts");
        assert_eq!(crate::nav::scripts_link("w 1", "a1"), "/#Actions?workspace=w%201&script=a1");
        assert_eq!(title_of(""), "WeManageIt");
    }
}
