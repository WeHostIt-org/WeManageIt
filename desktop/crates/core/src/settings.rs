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

/// Light, dark or the system's choice. The system's by default, as in the web app.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum Theme {
    #[default]
    System,
    Light,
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
    /// Kept for older versions: `motion` replaces it.
    pub reduce_motion: bool,
    /// Spacing: "compact", "comfortable" or "roomy"; empty reads `compact`
    /// (files from before Roomy). See [`Settings::density`].
    pub density: String,
    /// Motion: "minimal", "balanced" or "full"; empty is Auto (Balanced, or
    /// Minimal when the computer asks for less motion). See
    /// [`Settings::motion`].
    pub motion: String,
    /// Colour vision: one of [`COLOUR_VISIONS`].
    pub colour_vision: String,
    /// Bolder Text lifts the regular weight.
    pub bolder_text: bool,
    /// Text Size as the web's root size in pixels: 16 Standard, 18 Large or
    /// 20 Largest. Anything else (0 in an older file) reads as Standard.
    /// See [`Settings::text_size_step`].
    pub text_size: u32,
    /// The Easier-To-Read Font: Lexend Exa instead of Lexend.
    pub easy_font: bool,
    /// Help shows the explanations on each page; off hides them.
    pub help: bool,
    /// A public latest-release API to read updates from; empty asks the
    /// signed-in server, which passes on its own release feed.
    pub update_feed: String,
    /// True turns off the update check on start and once a day.
    pub no_update_check: bool,
}

/// Spacing, as the web's: Compact fits more on screen, Roomy adds space.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub enum Density {
    Compact,
    #[default]
    Comfortable,
    Roomy,
}

/// A Motion choice made in the app; no choice is Auto.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Motion {
    Minimal,
    Balanced,
    Full,
}

/// The colour vision types the status colours can be set for, as the web's.
pub const COLOUR_VISIONS: [&str; 5] = ["standard", "protan", "deutan", "tritan", "mono"];

/// The Text Size steps, as the web's Accessibility panel: the root size in
/// pixels for Standard, Large and Largest.
pub const TEXT_SIZES: [u32; 3] = [16, 18, 20];

impl Settings {
    /// The Spacing choice. A file from before Roomy has only `compact`.
    pub fn density(&self) -> Density {
        match self.density.as_str() {
            "compact" => Density::Compact,
            "comfortable" => Density::Comfortable,
            "roomy" => Density::Roomy,
            _ if self.compact => Density::Compact,
            _ => Density::Comfortable,
        }
    }

    /// Sets Spacing, keeping `compact` for older versions.
    pub fn set_density(&mut self, d: Density) {
        self.density = match d {
            Density::Compact => "compact",
            Density::Comfortable => "comfortable",
            Density::Roomy => "roomy",
        }
        .into();
        self.compact = d == Density::Compact;
    }

    /// The Motion choice; None is Auto. A file from before has only
    /// `reduce_motion`, where true is Minimal.
    pub fn motion(&self) -> Option<Motion> {
        match self.motion.as_str() {
            "minimal" => Some(Motion::Minimal),
            "balanced" => Some(Motion::Balanced),
            "full" => Some(Motion::Full),
            _ if self.reduce_motion => Some(Motion::Minimal),
            _ => None,
        }
    }

    /// Sets Motion (None is Auto), keeping `reduce_motion` for older
    /// versions.
    pub fn set_motion(&mut self, m: Option<Motion>) {
        self.motion = match m {
            Some(Motion::Minimal) => "minimal",
            Some(Motion::Balanced) => "balanced",
            Some(Motion::Full) => "full",
            None => "",
        }
        .into();
        self.reduce_motion = m == Some(Motion::Minimal);
    }

    /// The colour vision type's place in [`COLOUR_VISIONS`]; anything
    /// unknown is Standard.
    pub fn colour_vision(&self) -> usize {
        COLOUR_VISIONS.iter().position(|v| *v == self.colour_vision).unwrap_or(0)
    }

    pub fn set_colour_vision(&mut self, i: usize) {
        self.colour_vision = COLOUR_VISIONS.get(i).copied().unwrap_or("standard").into();
    }

    /// The Text Size step: 0 Standard, 1 Large, 2 Largest.
    pub fn text_size_step(&self) -> usize {
        TEXT_SIZES.iter().position(|s| *s == self.text_size).unwrap_or(0)
    }

    pub fn set_text_size_step(&mut self, i: usize) {
        self.text_size = TEXT_SIZES.get(i).copied().unwrap_or(16);
    }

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
    fn a_new_settings_file_follows_the_system_and_a_saved_choice_stays() {
        assert_eq!(Settings::default().theme, Theme::System);
        let dark: Settings = serde_json::from_str(r#"{"theme":"dark"}"#).unwrap();
        assert_eq!(dark.theme, Theme::Dark);
        let light: Settings = serde_json::from_str(r#"{"theme":"light"}"#).unwrap();
        assert_eq!(light.theme, Theme::Light);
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
    fn older_files_keep_their_spacing_and_motion() {
        let s: Settings = serde_json::from_str(r#"{"compact":true,"reduceMotion":true}"#).unwrap();
        assert_eq!(s.density(), Density::Compact);
        assert_eq!(s.motion(), Some(Motion::Minimal));
        let s = Settings::default();
        assert_eq!(s.density(), Density::Comfortable);
        assert_eq!(s.motion(), None);
        assert_eq!(s.colour_vision(), 0);
        assert!(!s.help && !s.bolder_text);
        assert!(!s.easy_font);
    }

    #[test]
    fn spacing_motion_and_colour_vision_round_trip() {
        let mut s = Settings::default();
        s.set_density(Density::Roomy);
        s.set_motion(Some(Motion::Full));
        s.set_colour_vision(3);
        assert!(!s.compact && !s.reduce_motion);
        let back: Settings = serde_json::from_str(&serde_json::to_string(&s).unwrap()).unwrap();
        assert_eq!(back.density(), Density::Roomy);
        assert_eq!(back.motion(), Some(Motion::Full));
        assert_eq!(back.colour_vision, "tritan");
        assert_eq!(back.text_size_step(), 0);
        s.set_density(Density::Compact);
        s.set_motion(Some(Motion::Minimal));
        assert!(s.compact && s.reduce_motion);
        s.set_motion(None);
        assert_eq!(s.motion(), None);
        // A value from a later version reads as the default, not an error.
        let s: Settings = serde_json::from_str(r#"{"density":"huge","motion":"wild","colourVision":"x"}"#).unwrap();
        assert_eq!((s.density(), s.motion(), s.colour_vision()), (Density::Comfortable, None, 0));
    }

    #[test]
    fn text_size_round_trips_as_the_web_size() {
        let mut s = Settings::default();
        assert_eq!(s.text_size_step(), 0);
        s.set_text_size_step(2);
        let text = serde_json::to_string(&s).unwrap();
        assert!(text.contains("\"textSize\":20"), "{text}");
        let back: Settings = serde_json::from_str(&text).unwrap();
        assert_eq!(back.text_size_step(), 2);
        // A size the desktop has no step for reads as Standard.
        let s: Settings = serde_json::from_str(r#"{"textSize":28}"#).unwrap();
        assert_eq!(s.text_size_step(), 0);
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
