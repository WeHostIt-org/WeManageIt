//! Saved servers and preferences, as JSON in the app's config folder.
//!
//! Never secrets: session tokens and API keys live in the OS keychain.
//! Writes go to a temporary file that replaces the old one, so a crash
//! never leaves half a file; an unreadable file is kept aside and the app
//! starts with defaults.

use std::fs;
use std::io::{self, Write};
use std::path::{Path, PathBuf};

use serde::{Deserialize, Serialize};

/// A server the person added.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct SavedServer {
    /// The checked address, such as https://manage.example.org.
    pub address: String,
    /// A name to show; the host name until renamed.
    pub name: String,
    /// How the app signs in: "session" or "apiKey". The secret itself is in
    /// the keychain under the address.
    pub sign_in: String,
    /// The account last signed in, to show while connecting.
    pub username: String,
    /// The workspace area shown last, such as "Infrastructure".
    pub area: String,
    /// Pages and resources opened on this server, newest first, for the
    /// Overview's Continue Working (the web keeps its own per browser).
    pub recent: Vec<Visit>,
}

/// A page or resource opened, as the web's recent visits.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Visit {
    /// Where to return to: a sidebar page ("Monitoring"), "server/<id>" or
    /// "stack/<id>".
    pub hash: String,
    pub title: String,
    /// The page's area, or Server or Stack.
    pub kind: String,
    /// A stack's server.
    pub context: String,
    /// Unix seconds.
    pub at: i64,
}

impl SavedServer {
    /// Puts a visit first, keeping eight.
    pub fn visit(&mut self, visit: Visit) {
        if visit.hash.is_empty() || visit.hash == "Overview" {
            return;
        }
        self.recent.retain(|v| v.hash != visit.hash);
        self.recent.insert(0, visit);
        self.recent.truncate(8);
    }
}

/// Light, dark or the system's choice. Dark by default, as in the web app.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum Theme {
    System,
    Light,
    #[default]
    Dark,
}

#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Settings {
    pub servers: Vec<SavedServer>,
    /// The address of the server shown last.
    pub last_server: String,
    pub theme: Theme,
    pub more_contrast: bool,
    pub compact: bool,
    /// True is Motion: Reduced; false follows the computer's setting.
    pub reduce_motion: bool,
    /// A public latest-release API to read updates from; empty asks the
    /// signed-in server, which passes on its own release feed.
    pub update_feed: String,
    /// True turns off the update check on start and once a day.
    pub no_update_check: bool,
}

impl Settings {
    /// Reads settings from `path`. A missing file gives defaults; an
    /// unreadable one is renamed to `<name>.unreadable` (kept, not deleted)
    /// and gives defaults.
    pub fn load(path: &Path) -> Settings {
        match fs::read(path) {
            Ok(bytes) => match serde_json::from_slice(&bytes) {
                Ok(s) => s,
                Err(_) => {
                    let _ = fs::rename(path, path.with_extension("unreadable"));
                    Settings::default()
                }
            },
            Err(_) => Settings::default(),
        }
    }

    /// Writes settings to `path` through a temporary file in the same
    /// folder.
    pub fn save(&self, path: &Path) -> io::Result<()> {
        if let Some(dir) = path.parent() {
            fs::create_dir_all(dir)?;
        }
        let tmp = path.with_extension("tmp");
        {
            let mut f = fs::File::create(&tmp)?;
            f.write_all(&serde_json::to_vec_pretty(self).map_err(io::Error::other)?)?;
            f.sync_all()?;
        }
        fs::rename(&tmp, path)
    }

    /// Adds a server or updates the saved one with the same address.
    pub fn remember(&mut self, server: SavedServer) {
        self.last_server = server.address.clone();
        match self.servers.iter_mut().find(|s| s.address == server.address) {
            // A sign-in keeps the area the server showed last.
            Some(existing) => {
                let area = if server.area.is_empty() { std::mem::take(&mut existing.area) } else { server.area.clone() };
                // Visits belong to the account that made them.
                let recent = if existing.username == server.username { std::mem::take(&mut existing.recent) } else { vec![] };
                *existing = SavedServer { area, recent, ..server };
            }
            None => self.servers.push(server),
        }
    }
}

/// The settings file inside a config folder.
pub fn settings_path(config_dir: &Path) -> PathBuf {
    config_dir.join("settings.json")
}

#[cfg(test)]
mod tests {
    use super::*;

    fn temp_dir(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("wmi-desktop-test-{name}-{}", std::process::id()));
        fs::create_dir_all(&dir).unwrap();
        dir
    }

    #[test]
    fn saves_and_loads() {
        let path = settings_path(&temp_dir("roundtrip"));
        let mut s = Settings::default();
        s.remember(SavedServer {
            address: "https://a.example".into(),
            name: "a".into(),
            sign_in: "session".into(),
            username: "kyle".into(),
            ..Default::default()
        });
        s.remember(SavedServer { address: "https://a.example".into(), name: "A".into(), ..Default::default() });
        s.theme = Theme::Dark;
        s.save(&path).unwrap();
        let loaded = Settings::load(&path);
        assert_eq!(loaded, s);
        assert_eq!(loaded.servers.len(), 1);
        assert_eq!(loaded.servers[0].name, "A");
        assert_eq!(loaded.last_server, "https://a.example");
    }

    #[test]
    fn a_sign_in_keeps_the_last_area() {
        let mut s = Settings::default();
        s.remember(SavedServer { address: "https://a.example".into(), area: "Observe".into(), ..Default::default() });
        s.remember(SavedServer { address: "https://a.example".into(), username: "kim".into(), ..Default::default() });
        assert_eq!(s.servers[0].area, "Observe");
        assert_eq!(s.servers[0].username, "kim");
    }

    #[test]
    fn keeps_unreadable_files_aside() {
        let dir = temp_dir("unreadable");
        let path = settings_path(&dir);
        fs::write(&path, b"{not json").unwrap();
        assert_eq!(Settings::load(&path), Settings::default());
        assert!(dir.join("settings.unreadable").exists());
    }

    #[test]
    fn ignores_unknown_fields() {
        let s: Settings = serde_json::from_str(r#"{"servers":[{"address":"https://x"}],"fromTheFuture":1}"#).unwrap();
        assert_eq!(s.servers[0].address, "https://x");
    }

    #[test]
    fn motion_follows_the_computer_unless_reduced() {
        // An older file without the choice follows the computer (System).
        let s: Settings = serde_json::from_str(r#"{"compact":true}"#).unwrap();
        assert!(!s.reduce_motion);
        let s: Settings = serde_json::from_str(r#"{"reduceMotion":true}"#).unwrap();
        assert!(s.reduce_motion);
    }
}
