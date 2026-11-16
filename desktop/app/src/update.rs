//! App updates: on start and once a day the app reads the release feed,
//! checks the signed manifest with the release key, downloads this
//! platform's file when the release is newer, and checks its SHA-256. A
//! verified MSI or AppImage installs when the app quits; a .dmg, .deb or
//! .rpm is opened for the person to install. Nothing that fails a check is
//! kept or run.

use std::path::{Path, PathBuf};
use std::rc::Rc;
use std::time::Duration;

use slint::ComponentHandle;
use wmi_desktop_platform::updater::{self, InstallKind};

use crate::{on_ui, App, AppState, AppWindow};

const DAY: Duration = Duration::from_secs(24 * 60 * 60);

pub fn wire(app: &Rc<App>, ui: &AppWindow) {
    let s = ui.global::<AppState>();
    let a = app.clone();
    s.on_update_act(move || a.update_act());
    if app.settings.borrow().no_update_check {
        s.set_update_text("Update checks are off in the settings file.".into());
        return;
    }
    app.check_updates();
    let weak = Rc::downgrade(app);
    app.update_timer.start(slint::TimerMode::Repeated, DAY, move || {
        if let Some(app) = weak.upgrade() {
            app.check_updates();
        }
    });
}

/// What the check found.
enum Found {
    Current,
    Ready { version: String, path: PathBuf },
}

impl App {
    fn check_updates(&self) {
        if self.update_file.borrow().is_some() {
            return;
        }
        let Some(dir) = wmi_desktop_platform::config_dir().map(|d| d.join("updates")) else { return };
        let feed = Some(self.settings.borrow().update_feed.clone()).filter(|f| !f.is_empty()).unwrap_or_else(|| updater::FEED.to_string());
        if let Some(ui) = self.ui.upgrade() {
            ui.global::<AppState>().set_update_text("Checking for updates…".into());
        }
        self.rt.spawn(async move {
            let result = check(&feed, &dir).await;
            on_ui(move |app, ui| {
                let s = ui.global::<AppState>();
                match result {
                    Ok(Found::Current) => s.set_update_text("Up to date.".into()),
                    Ok(Found::Ready { version, path }) => {
                        let (text, action) = match updater::install_kind() {
                            InstallKind::Open => (format!("Version {version} is downloaded and verified. Open it to install."), "Open Installer"),
                            _ => (format!("Version {version} is downloaded and verified. It installs when you quit."), "Restart to Update"),
                        };
                        *app.update_file.borrow_mut() = Some(path);
                        s.set_update_text(text.into());
                        s.set_update_action(action.into());
                        s.set_update_version(version.into());
                    }
                    Err(e) => s.set_update_text(format!("Could not check for updates: {e}").into()),
                }
            });
        });
    }

    /// Restart to Update (quits; the update installs after) or Open
    /// Installer.
    fn update_act(&self) {
        let Some(path) = self.update_file.borrow().clone() else { return };
        match updater::install_kind() {
            InstallKind::Open => {
                if let Err(e) = updater::install(&path) {
                    self.summary(format!("Could not open the installer: {e}"));
                }
            }
            _ => {
                let _ = slint::quit_event_loop();
            }
        }
    }

    /// After the window closes: installs a verified MSI or AppImage.
    pub fn install_on_quit(&self) {
        if updater::install_kind() == InstallKind::Open {
            return;
        }
        if let Some(path) = self.update_file.borrow_mut().take() {
            if let Err(e) = updater::install(&path) {
                eprintln!("Could not install the update: {e}");
            }
        }
    }
}

async fn check(feed: &str, dir: &Path) -> Result<Found, String> {
    let http = wmi_desktop_core::http_client().map_err(|e| e.to_string())?;
    let response = http.get(feed).send().await.map_err(|e| e.to_string())?;
    if matches!(response.status().as_u16(), 401 | 403 | 404) {
        return Err("the release feed is not public. Set updateFeed in the settings file to a release feed this computer can read.".into());
    }
    let release: serde_json::Value = response.error_for_status().map_err(|e| e.to_string())?.json().await.map_err(|e| e.to_string())?;
    let description = release.get("description").and_then(serde_json::Value::as_str).unwrap_or_default();
    let Some((manifest, signature)) = updater::extract_release(description) else {
        return Err("the latest release is not signed".into());
    };
    let manifest = updater::verify_release(&manifest, &signature, updater::RELEASE_KEY).map_err(|e| e.to_string())?;
    let Some(asset) = manifest.update_for(env!("CARGO_PKG_VERSION")) else { return Ok(Found::Current) };
    let name = updater::safe_file_name(asset).ok_or("the release names no file")?;
    if !asset.url.starts_with("https://") {
        return Err("the release's download is not https".into());
    }
    let path = dir.join(&name);
    // Downloaded before: use it only if it still matches.
    if let Ok(bytes) = std::fs::read(&path) {
        if updater::verify_file(&bytes, asset).is_ok() {
            return Ok(Found::Ready { version: manifest.version.clone(), path });
        }
    }
    let bytes = http.get(&asset.url).send().await.and_then(|r| r.error_for_status()).map_err(|e| e.to_string())?.bytes().await.map_err(|e| e.to_string())?;
    updater::verify_file(&bytes, asset).map_err(|e| e.to_string())?;
    std::fs::create_dir_all(dir).map_err(|e| e.to_string())?;
    let part = dir.join(format!("{name}.part"));
    std::fs::write(&part, &bytes).map_err(|e| e.to_string())?;
    std::fs::rename(&part, &path).map_err(|e| e.to_string())?;
    Ok(Found::Ready { version: manifest.version.clone(), path })
}
