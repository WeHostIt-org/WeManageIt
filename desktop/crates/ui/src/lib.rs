//! The app's Slint UI (`app/ui/app.slint`), compiled here: the generated
//! code is far larger than the app's own Rust, and in a crate of its own it
//! is rebuilt only when a `.slint` file changes. The app re-exports it at
//! its root, so `crate::AppWindow`, `crate::KSec` and the rest are unchanged.

slint::include_modules!();
