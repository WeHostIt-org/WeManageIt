//! Confirm It's You (mockup 09). When the security policy asks for a fresh
//! check before an operation, the server answers 403 with `stepUp` and the
//! operation. The app asks for an authenticator code (or the password, for
//! people with no second factor), or hands over to the browser for passkeys
//! and single sign-on, then runs the operation again with the proof.
//!
//! Finishing a step-up rotates the session token through Set-Cookie; the
//! client follows it and main.rs keeps the keychain in step.

use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::time::Duration;

use serde_json::{json, Value};
use slint::{ComponentHandle, SharedString};
use wemanageit::Error;
use wmi_desktop_core::models::{DesktopHandoff, StepUpOptions, StepUpResult};
use wmi_desktop_core::signin::{random_token, Callback};
use wmi_desktop_platform::loopback::Loopback;

use crate::pages::explain;
use crate::{on_ui, App, AppState, AppWindow};

/// The dialog's modes, as `AppState.step-up-mode` has them.
pub const CODE: i32 = 0;
pub const PASSWORD: i32 = 1;
pub const BROWSER: i32 = 2;
pub const WAITING: i32 = 3;

const BROWSER_WAIT: Duration = Duration::from_secs(300);

/// What to run again once the person has confirmed it's them.
#[derive(Debug, Clone)]
pub enum Retry {
    Request {
        method: &'static str,
        path: String,
        body: Option<Value>,
        done: String,
    },
    Stack {
        path: String,
        name: String,
        body: Value,
        label: String,
    },
    /// The open form (forms/mod.rs), sent again.
    Form,
}

impl Retry {
    /// The dialog's sentence.
    fn sentence(&self) -> String {
        match self {
            Retry::Request { .. } | Retry::Form => "Your security policy asks for a fresh check before this action.".into(),
            Retry::Stack { name, label, .. } => format!("Your security policy asks for a fresh check before you {} {name}.", label.to_lowercase()),
        }
    }
}

pub struct StepUp {
    retry: Retry,
    operation: String,
    challenge: String,
    /// The mode to go back to when the browser hand-off fails.
    mode: i32,
    cancel: Option<Arc<AtomicBool>>,
}

pub fn wire(app: &std::rc::Rc<App>, ui: &AppWindow) {
    let s = ui.global::<AppState>();
    let a = app.clone();
    s.on_step_up_confirm(move || a.confirm_step_up());
    let a = app.clone();
    s.on_step_up_browser(move || a.step_up_in_browser());
    let a = app.clone();
    s.on_step_up_cancel(move || a.cancel_step_up());
}

/// The operation a step-up 403 names (METHOD /api/path).
fn operation_of(e: &Error) -> String {
    match e {
        Error::Api { body, .. } => body.get("operation").and_then(Value::as_str).unwrap_or("").to_string(),
        _ => String::new(),
    }
}

impl App {
    /// Opens the dialog for an operation that needs a fresh check, and runs
    /// `retry` once it is done.
    pub fn ask_step_up(&self, e: &Error, retry: Retry) {
        self.drop_step_up();
        let sentence = retry.sentence();
        *self.step_up.borrow_mut() = Some(StepUp { retry, operation: operation_of(e), challenge: String::new(), mode: CODE, cancel: None });
        if let Some(ui) = self.ui.upgrade() {
            let s = ui.global::<AppState>();
            s.set_step_up_text(sentence.into());
            s.set_step_up_input(SharedString::new());
            s.set_step_up_error(SharedString::new());
            s.set_step_up_mode(CODE);
            s.set_step_up_busy(true);
            s.set_step_up_open(true);
        }
        self.begin_step_up();
    }

    /// Asks the server how the person can confirm, and for a challenge. A
    /// challenge is single-use, so a failed attempt begins again.
    fn begin_step_up(&self) {
        let Some(client) = self.client() else { return };
        let Some(operation) = self.step_up.borrow().as_ref().map(|s| s.operation.clone()) else { return };
        self.rt.spawn(async move {
            let options: wemanageit::Result<StepUpOptions> = client.call_as("POST", "/api/me/step-up", &[], Some(json!({ "operation": operation }))).await;
            on_ui(move |app, ui| {
                let s = ui.global::<AppState>();
                let mut current = app.step_up.borrow_mut();
                let Some(step) = current.as_mut() else { return };
                s.set_step_up_busy(false);
                let mode = match options {
                    Ok(o) => {
                        step.challenge = o.challenge;
                        if o.totp {
                            CODE
                        } else if o.password {
                            PASSWORD
                        } else {
                            BROWSER
                        }
                    }
                    // No password or second factor: only the browser can do it.
                    Err(e) if e.status() == Some(409) => BROWSER,
                    Err(e) if e.status() == Some(403) => {
                        drop(current);
                        app.drop_step_up();
                        app.close_step_up();
                        app.summary("Not done: only a browser sign-in can confirm it's you. Sign in through the browser to do this.");
                        return;
                    }
                    Err(e) => {
                        s.set_step_up_error(explain(&e).into());
                        BROWSER
                    }
                };
                step.mode = mode;
                s.set_step_up_mode(mode);
            });
        });
    }

    fn confirm_step_up(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let Some(client) = self.client() else { return };
        let s = ui.global::<AppState>();
        let Some((challenge, mode)) = self.step_up.borrow().as_ref().map(|st| (st.challenge.clone(), st.mode)) else { return };
        let input = s.get_step_up_input().to_string();
        // The field is cleared at once, so a password never stays on screen.
        s.set_step_up_input(SharedString::new());
        let body = if mode == CODE {
            json!({ "challenge": challenge, "code": input.chars().filter(char::is_ascii_digit).collect::<String>() })
        } else {
            json!({ "challenge": challenge, "password": input })
        };
        s.set_step_up_busy(true);
        s.set_step_up_error(SharedString::new());
        self.rt.spawn(async move {
            let result: wemanageit::Result<StepUpResult> = client.call_as("POST", "/api/me/step-up/finish", &[], Some(body)).await;
            on_ui(move |app, ui| {
                if app.step_up.borrow().is_none() {
                    return;
                }
                match result {
                    Ok(r) => app.stepped_up(r.proof),
                    Err(e) => {
                        let s = ui.global::<AppState>();
                        let message = match e.status() {
                            Some(429) => "Too many attempts. Wait a few minutes and try again.".to_string(),
                            Some(401) if mode == CODE => "That code did not work. Enter the current code from your authenticator.".to_string(),
                            Some(401) => "That password did not work. Try again.".to_string(),
                            _ => explain(&e),
                        };
                        s.set_step_up_error(message.into());
                        s.set_step_up_busy(true);
                        app.begin_step_up();
                    }
                }
            });
        });
    }

    /// Confirm in Browser: the same hand-off as signing in, for passkeys and
    /// single sign-on.
    fn step_up_in_browser(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let Some(client) = self.client() else { return };
        let Some(address) = self.conn.borrow().as_ref().map(|c| c.address.clone()) else { return };
        let s = ui.global::<AppState>();
        let lb = match Loopback::bind() {
            Ok(lb) => lb,
            Err(e) => {
                s.set_step_up_error(format!("Could not start the listener for the browser: {e}").into());
                return;
            }
        };
        let cancel = Arc::new(AtomicBool::new(false));
        let operation = {
            let mut current = self.step_up.borrow_mut();
            let Some(step) = current.as_mut() else { return };
            if let Some(old) = step.cancel.replace(cancel.clone()) {
                old.store(true, Ordering::Relaxed);
            }
            step.operation.clone()
        };
        s.set_step_up_error(SharedString::new());
        s.set_step_up_mode(WAITING);
        let redirect = lb.redirect_uri();
        let state = random_token(16);
        let handle = self.rt.handle().clone();
        std::thread::spawn(move || {
            let fail = |message: String| on_ui(move |app, _| app.step_up_failed(message));
            let begun: wemanageit::Result<DesktopHandoff> = handle.block_on(client.call_as(
                "POST",
                "/api/auth/desktop/step-up",
                &[],
                Some(json!({ "operation": operation, "redirectUri": redirect, "state": state })),
            ));
            let handoff = match begun {
                Ok(h) => h,
                Err(e) => return fail(explain(&e)),
            };
            if let Err(e) = wmi_desktop_platform::open_url(&format!("{address}{}", handoff.path)) {
                return fail(format!("Could not open the browser: {e}"));
            }
            let callback = match lb.wait_unless(BROWSER_WAIT, &cancel) {
                Ok(q) => Callback::from_query(&q),
                Err(e) if e.kind() == std::io::ErrorKind::Interrupted => return,
                Err(_) => return fail("The browser did not come back in time. Try again.".into()),
            };
            if callback.state != state || callback.code.is_empty() {
                return fail(callback.error.unwrap_or_else(|| "The browser did not confirm it. Try again.".into()));
            }
            let result: wemanageit::Result<StepUpResult> =
                handle.block_on(client.call_as("POST", "/api/auth/desktop/step-up/finish", &[], Some(json!({ "code": callback.code }))));
            match result {
                Ok(r) => on_ui(move |app, _| app.stepped_up(r.proof)),
                Err(e) => fail(explain(&e)),
            }
        });
    }

    fn step_up_failed(&self, message: String) {
        let Some(mode) = self.step_up.borrow().as_ref().map(|s| s.mode) else { return };
        if let Some(ui) = self.ui.upgrade() {
            let s = ui.global::<AppState>();
            s.set_step_up_error(message.into());
            s.set_step_up_mode(mode);
        }
    }

    /// Confirmed: close the dialog and run the operation with the proof.
    fn stepped_up(&self, proof: String) {
        let Some(step) = self.step_up.borrow_mut().take() else { return };
        self.close_step_up();
        let proof = (!proof.is_empty()).then_some(proof);
        match step.retry {
            Retry::Request { method, path, body, done } => self.send_request(method, path, body, done, proof),
            Retry::Stack { path, name, body, label } => self.send_stack(path, name, body, label, proof),
            Retry::Form => self.form_send(proof),
        }
    }

    fn cancel_step_up(&self) {
        self.drop_step_up();
        self.close_step_up();
        self.summary("Not done: it needs a fresh check that you are you.");
    }

    /// Forgets the pending step-up and stops waiting for the browser.
    pub fn drop_step_up(&self) {
        if let Some(step) = self.step_up.borrow_mut().take() {
            if let Some(cancel) = step.cancel {
                cancel.store(true, Ordering::Relaxed);
            }
        }
    }

    pub fn close_step_up(&self) {
        if let Some(ui) = self.ui.upgrade() {
            let s = ui.global::<AppState>();
            s.set_step_up_open(false);
            s.set_step_up_busy(false);
            s.set_step_up_input(SharedString::new());
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_the_operation_and_says_what_it_is_for() {
        let e = Error::Api {
            status: 403,
            message: "Confirm it's you".into(),
            body: json!({"stepUp": true, "operation": "POST /api/stacks/s1/deploy"}),
            request_id: None,
        };
        assert!(e.needs_step_up());
        assert_eq!(operation_of(&e), "POST /api/stacks/s1/deploy");
        let retry = Retry::Stack { path: "/api/stacks/s1/deploy".into(), name: "authentik".into(), body: json!({}), label: "Pull and Redeploy".into() };
        assert_eq!(retry.sentence(), "Your security policy asks for a fresh check before you pull and redeploy authentik.");
    }
}
