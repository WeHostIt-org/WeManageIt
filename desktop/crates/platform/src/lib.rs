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

/// How many minutes local time is ahead of UTC now (0 where unknown), for
/// times of day the web shows in the viewer's time zone.
pub fn utc_offset_minutes() -> i32 {
    #[cfg(target_os = "windows")]
    {
        #[repr(C)]
        struct SystemTime([u16; 8]);
        #[repr(C)]
        struct ZoneInfo {
            bias: i32,
            standard_name: [u16; 32],
            standard_date: SystemTime,
            standard_bias: i32,
            daylight_name: [u16; 32],
            daylight_date: SystemTime,
            daylight_bias: i32,
        }
        #[link(name = "kernel32")]
        extern "system" {
            fn GetTimeZoneInformation(info: *mut ZoneInfo) -> u32;
        }
        let mut z = ZoneInfo {
            bias: 0,
            standard_name: [0; 32],
            standard_date: SystemTime([0; 8]),
            standard_bias: 0,
            daylight_name: [0; 32],
            daylight_date: SystemTime([0; 8]),
            daylight_bias: 0,
        };
        // SAFETY: z is a TIME_ZONE_INFORMATION the call fills in.
        let r = unsafe { GetTimeZoneInformation(&mut z) };
        -match r {
            1 => z.bias + z.standard_bias,
            2 => z.bias + z.daylight_bias,
            0 => z.bias,
            _ => 0,
        }
    }
    #[cfg(not(target_os = "windows"))]
    {
        // date prints ±HHMM.
        let out = std::process::Command::new("date").arg("+%z").output().ok();
        let s = out.map(|o| String::from_utf8_lossy(&o.stdout).trim().to_string()).unwrap_or_default();
        let (sign, digits) = match s.as_bytes().first() {
            Some(b'-') => (-1, &s[1..]),
            Some(b'+') => (1, &s[1..]),
            _ => return 0,
        };
        match (digits.get(0..2).and_then(|h| h.parse::<i32>().ok()), digits.get(2..4).and_then(|m| m.parse::<i32>().ok())) {
            (Some(h), Some(m)) => sign * (h * 60 + m),
            _ => 0,
        }
    }
}
