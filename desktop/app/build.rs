//! Puts the app's icon in the Windows program, where Explorer, the taskbar
//! and the Start menu read it. The resource compiler is MinGW's windres,
//! part of the toolchain the Windows build already links with.
use std::path::Path;
use std::process::Command;
use std::{env, fs};

const ICON: &str = "../packaging/icons/wemanageit-desktop.ico";

fn main() {
    println!("cargo:rerun-if-changed=build.rs");
    println!("cargo:rerun-if-changed={ICON}");
    let target = env::var("TARGET").unwrap_or_default();
    if !target.contains("windows-gnu") {
        return;
    }
    let out = env::var("OUT_DIR").expect("OUT_DIR");
    let icon = fs::canonicalize(ICON).expect("the app's icon");
    let script = Path::new(&out).join("icon.rc");
    let object = Path::new(&out).join("icon.o");
    // canonicalize answers \\?\C:\… on Windows, which windres cannot open.
    let icon = icon.to_string_lossy().replace('\\', "/");
    let icon = icon.trim_start_matches("//?/");
    fs::write(&script, format!("1 ICON \"{icon}\"\n")).expect("write the resource script");
    // Cross builds have the prefixed name, MSYS2 on Windows often both.
    let made = ["x86_64-w64-mingw32-windres", "windres"].iter().any(|tool| {
        Command::new(tool)
            .args(["-O", "coff", "-i"])
            .arg(&script)
            .arg("-o")
            .arg(&object)
            .status()
            .is_ok_and(|status| status.success())
    });
    if made {
        println!("cargo:rustc-link-arg-bins={}", object.display());
    } else if env::var("PROFILE").as_deref() == Ok("release") {
        panic!("windres is needed to put the icon in the Windows program");
    } else {
        println!("cargo:warning=windres was not found: this build has no program icon");
    }
}
