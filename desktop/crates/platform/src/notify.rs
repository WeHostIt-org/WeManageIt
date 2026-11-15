//! OS notifications: the notification centre on Windows and macOS, and the
//! freedesktop notification service on Linux.

/// Shows a notification. On Linux, clicking it runs `on_click`; Windows and
/// macOS show it without a click action for now. Failures (no notification
/// service, notifications turned off) are ignored: the inbox still has it.
pub fn show(title: &str, body: &str, on_click: Option<Box<dyn FnOnce() + Send>>) {
    let title: String = title.chars().filter(|c| !c.is_control()).take(120).collect();
    let body: String = body.chars().filter(|c| *c == '\n' || !c.is_control()).take(400).collect();
    std::thread::spawn(move || {
        let mut n = notify_rust::Notification::new();
        n.summary(&title).body(&body).appname("WeManageIt");
        #[cfg(all(unix, not(target_os = "macos")))]
        {
            n.action("default", "Open").icon("wemanageit-desktop").timeout(notify_rust::Timeout::Default);
            if let Ok(handle) = n.show() {
                handle.wait_for_action(|action| {
                    if action == "default" {
                        if let Some(f) = on_click {
                            f();
                        }
                    }
                });
            }
        }
        #[cfg(not(all(unix, not(target_os = "macos"))))]
        {
            drop(on_click);
            let _ = n.show();
        }
    });
}
