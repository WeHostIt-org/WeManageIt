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

/// The user's Downloads folder, where exports are saved as a browser
/// would: `%USERPROFILE%\Downloads` on Windows, `~/Downloads` elsewhere.
pub fn downloads_dir() -> Option<std::path::PathBuf> {
    use std::path::PathBuf;
    let env = |k: &str| std::env::var_os(k).filter(|v| !v.is_empty()).map(PathBuf::from);
    let home = if cfg!(target_os = "windows") { env("USERPROFILE") } else { env("HOME") };
    home.map(|h| h.join("Downloads"))
}

/// Saves bytes in the Downloads folder under the name, or "name (1).ext"
/// and so on when that is taken; never overwrites. Returns the file name.
pub fn save_download(name: &str, bytes: &[u8]) -> std::io::Result<String> {
    let dir = downloads_dir().ok_or_else(|| std::io::Error::new(std::io::ErrorKind::NotFound, "no Downloads folder"))?;
    std::fs::create_dir_all(&dir)?;
    let (stem, ext) = name.rsplit_once('.').map(|(s, e)| (s.to_string(), format!(".{e}"))).unwrap_or((name.to_string(), String::new()));
    for n in 0..1000 {
        let file = if n == 0 { name.to_string() } else { format!("{stem} ({n}){ext}") };
        match std::fs::OpenOptions::new().write(true).create_new(true).open(dir.join(&file)) {
            Ok(mut f) => {
                std::io::Write::write_all(&mut f, bytes)?;
                return Ok(file);
            }
            Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => continue,
            Err(e) => return Err(e),
        }
    }
    Err(std::io::Error::new(std::io::ErrorKind::AlreadyExists, "too many files with that name"))
}

/// Asks for a file to open with the system's Open dialog (Windows), as a
/// browser's file input does: `kind` names the filter, `pattern` such as
/// "*.csv". None when cancelled, or where there is no dialog.
pub fn pick_file(title: &str, kind: &str, pattern: &str) -> Option<std::path::PathBuf> {
    #[cfg(target_os = "windows")]
    {
        use std::ffi::c_void;
        use std::os::windows::ffi::OsStringExt;
        #[repr(C)]
        struct OpenFileName {
            size: u32,
            owner: *mut c_void,
            instance: *mut c_void,
            filter: *const u16,
            custom_filter: *mut u16,
            max_custom_filter: u32,
            filter_index: u32,
            file: *mut u16,
            max_file: u32,
            file_title: *mut u16,
            max_file_title: u32,
            initial_dir: *const u16,
            title: *const u16,
            flags: u32,
            file_offset: u16,
            file_extension: u16,
            default_ext: *const u16,
            cust_data: isize,
            hook: *mut c_void,
            template_name: *const u16,
            reserved_ptr: *mut c_void,
            reserved: u32,
            flags_ex: u32,
        }
        #[link(name = "comdlg32")]
        extern "system" {
            fn GetOpenFileNameW(ofn: *mut OpenFileName) -> i32;
        }
        let wide = |s: &str| s.encode_utf16().chain(std::iter::once(0)).collect::<Vec<u16>>();
        // "CSV files (*.csv)\0*.csv\0All files\0*.*\0\0"
        let filter: Vec<u16> = format!("{kind} ({pattern})\0{pattern}\0All files\0*.*\0\0").encode_utf16().collect();
        let title = wide(title);
        let mut file = vec![0u16; 1024];
        let mut ofn = OpenFileName {
            size: std::mem::size_of::<OpenFileName>() as u32,
            owner: std::ptr::null_mut(),
            instance: std::ptr::null_mut(),
            filter: filter.as_ptr(),
            custom_filter: std::ptr::null_mut(),
            max_custom_filter: 0,
            filter_index: 1,
            file: file.as_mut_ptr(),
            max_file: file.len() as u32,
            file_title: std::ptr::null_mut(),
            max_file_title: 0,
            initial_dir: std::ptr::null(),
            title: title.as_ptr(),
            // Explorer style; the file and its folder must exist; the
            // current directory is left alone.
            flags: 0x0008_0000 | 0x1000 | 0x800 | 0x8,
            file_offset: 0,
            file_extension: 0,
            default_ext: std::ptr::null(),
            cust_data: 0,
            hook: std::ptr::null_mut(),
            template_name: std::ptr::null(),
            reserved_ptr: std::ptr::null_mut(),
            reserved: 0,
            flags_ex: 0,
        };
        // SAFETY: every pointer in ofn points into buffers that outlive the
        // call, and the file buffer's length is max_file.
        if unsafe { GetOpenFileNameW(&mut ofn) } == 0 {
            return None;
        }
        let end = file.iter().position(|c| *c == 0).unwrap_or(file.len());
        Some(std::path::PathBuf::from(std::ffi::OsString::from_wide(&file[..end])))
    }
    #[cfg(not(target_os = "windows"))]
    {
        let _ = (title, kind, pattern);
        None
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

/// Whether the computer asks apps to reduce motion (the web's
/// prefers-reduced-motion): Windows' Animation Effects off, macOS' Reduce
/// Motion on, or GNOME's animations off. False where it cannot be read.
pub fn reduce_motion() -> bool {
    #[cfg(target_os = "windows")]
    {
        const SPI_GETCLIENTAREAANIMATION: u32 = 0x1042;
        #[link(name = "user32")]
        extern "system" {
            fn SystemParametersInfoW(action: u32, param: u32, value: *mut std::ffi::c_void, ini: u32) -> i32;
        }
        let mut on: i32 = 1;
        // SAFETY: the action writes one BOOL to `on`.
        let ok = unsafe { SystemParametersInfoW(SPI_GETCLIENTAREAANIMATION, 0, (&mut on as *mut i32).cast(), 0) };
        ok != 0 && on == 0
    }
    #[cfg(target_os = "macos")]
    {
        let out = std::process::Command::new("defaults").args(["read", "com.apple.universalaccess", "reduceMotion"]).output().ok();
        out.is_some_and(|o| String::from_utf8_lossy(&o.stdout).trim() == "1")
    }
    #[cfg(all(unix, not(target_os = "macos")))]
    {
        let out = std::process::Command::new("gsettings").args(["get", "org.gnome.desktop.interface", "enable-animations"]).output().ok();
        out.is_some_and(|o| String::from_utf8_lossy(&o.stdout).trim() == "false")
    }
}

#[cfg(test)]
mod tests {
    #[test]
    fn reads_the_motion_setting() {
        // Whatever this computer says; it must answer without failing.
        let _ = super::reduce_motion();
    }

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
