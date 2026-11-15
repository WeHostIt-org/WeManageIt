//! WeManageIt Desktop's ties to the operating system.

pub mod keychain;
pub mod loopback;
pub mod notify;
pub mod updater;

/// This computer's name, as the sessions list and the authorize page show
/// it.
pub fn device_name() -> String {
    let name = gethostname::gethostname().to_string_lossy().trim().to_string();
    let name: String = name.chars().filter(|c| !c.is_control()).take(80).collect();
    if name.is_empty() {
        "This computer".into()
    } else {
        name
    }
}

/// The app's config folder: `%APPDATA%\WeManageIt Desktop` on Windows,
/// `~/Library/Application Support/WeManageIt Desktop` on macOS and
/// `$XDG_CONFIG_HOME/wemanageit-desktop` (or `~/.config/…`) on Linux.
pub fn config_dir() -> Option<std::path::PathBuf> {
    use std::path::PathBuf;
    let env = |k: &str| std::env::var_os(k).filter(|v| !v.is_empty()).map(PathBuf::from);
    if cfg!(target_os = "windows") {
        env("APPDATA").map(|p| p.join("WeManageIt Desktop"))
    } else if cfg!(target_os = "macos") {
        env("HOME").map(|p| p.join("Library/Application Support/WeManageIt Desktop"))
    } else {
        env("XDG_CONFIG_HOME").or_else(|| env("HOME").map(|h| h.join(".config"))).map(|p| p.join("wemanageit-desktop"))
    }
}

/// What the keychain is called on this system, for the connect page.
pub fn keychain_name() -> &'static str {
    if cfg!(target_os = "windows") {
        "Windows Credential Manager"
    } else if cfg!(target_os = "macos") {
        "the macOS Keychain"
    } else {
        "the system keyring"
    }
}

/// Opens a web address in the system browser.
pub fn open_url(url: &str) -> std::io::Result<()> {
    if !(url.starts_with("https://") || url.starts_with("http://")) {
        return Err(std::io::Error::new(std::io::ErrorKind::InvalidInput, "only web addresses are opened"));
    }
    open::that_detached(url)
}

#[cfg(test)]
mod tests {
    #[test]
    fn refuses_non_web_addresses() {
        assert!(super::open_url("file:///etc/passwd").is_err());
        assert!(super::open_url("javascript:alert(1)").is_err());
    }

    #[test]
    fn names_the_device() {
        let name = super::device_name();
        assert!(!name.is_empty() && name.chars().count() <= 80);
    }
}
