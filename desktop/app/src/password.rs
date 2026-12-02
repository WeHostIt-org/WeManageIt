//! Sign In With Password (mockup 01's button): the user name and password,
//! then an authenticator or recovery code when the account has a second
//! factor. The password and code are cleared from the form as soon as they
//! are sent.

use std::rc::Rc;

use slint::{ComponentHandle, SharedString};
use wemanageit::Auth;
use wmi_desktop_core::signin::{self, PasswordStep, SignInError, SignedIn};
use wmi_desktop_platform::keychain::Secret;

use crate::{on_ui, App, AppState, AppWindow};

/// The form's steps.
pub const FORM: i32 = 0;
pub const CODE: i32 = 1;

pub fn wire(app: &Rc<App>, ui: &AppWindow) {
    let s = ui.global::<AppState>();
    let a = app.clone();
    s.on_connect_password(move || a.connect_password());
    let a = app.clone();
    s.on_connect_code(move || a.connect_code());
    let a = app.clone();
    s.on_password_back(move || a.password_back());
}

impl App {
    fn connect_password(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let address = s.get_address().to_string();
        let username = s.get_password_user().to_string();
        let password = s.get_password_text().to_string();
        s.set_password_text(SharedString::new());
        if username.trim().is_empty() || password.is_empty() {
            s.set_error_text("Enter your user name and password.".into());
            return;
        }
        s.set_busy(true);
        s.set_error_text(SharedString::new());
        self.rt.spawn(async move {
            let result = signin::password(&address, &username, &password).await;
            drop(password);
            on_ui(move |app, ui| {
                let s = ui.global::<AppState>();
                s.set_busy(false);
                match result {
                    Ok(PasswordStep::SignedIn(signed)) => app.password_signed_in(ui, &address, signed),
                    Ok(PasswordStep::NeedsCode(challenge)) if challenge.totp => {
                        *app.code_challenge.borrow_mut() = Some(challenge);
                        s.set_password_step(CODE);
                    }
                    Ok(PasswordStep::NeedsCode(_)) => {
                        s.set_error_text("This account signs in with a passkey. Use Continue in Browser.".into());
                    }
                    Err(e) => s.set_error_text(password_error(&e).into()),
                }
            });
        });
    }

    fn connect_code(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let code = s.get_password_code().to_string();
        s.set_password_code(SharedString::new());
        let Some(challenge) = self.code_challenge.borrow().clone() else {
            self.password_back();
            return;
        };
        if code.trim().is_empty() {
            s.set_error_text("Enter the code from your authenticator app, or a recovery code.".into());
            return;
        }
        let address = s.get_address().to_string();
        s.set_busy(true);
        s.set_error_text(SharedString::new());
        self.rt.spawn(async move {
            let result = challenge.finish(&code).await;
            on_ui(move |app, ui| {
                let s = ui.global::<AppState>();
                s.set_busy(false);
                match result {
                    Ok(signed) => app.password_signed_in(ui, &address, signed),
                    Err(e) => {
                        // The challenge is used up: the password again.
                        if matches!(&e, SignInError::Api(err) if err.status() == Some(401)) {
                            app.password_back();
                        }
                        s.set_error_text(code_error(&e).into());
                    }
                }
            });
        });
    }

    /// Back to the user name and password.
    pub(crate) fn password_back(&self) {
        *self.code_challenge.borrow_mut() = None;
        if let Some(ui) = self.ui.upgrade() {
            let s = ui.global::<AppState>();
            s.set_password_code(SharedString::new());
            s.set_password_step(FORM);
        }
    }

    fn password_signed_in(&self, ui: &AppWindow, address: &str, signed: SignedIn) {
        *self.code_challenge.borrow_mut() = None;
        let s = ui.global::<AppState>();
        s.set_password_step(FORM);
        s.set_password_mode(false);
        let secret = match signed.client.auth() {
            Auth::Session { cookie, token } => Some(Secret::Session { cookie, token }),
            _ => None,
        };
        let name = s.get_server_name().to_string();
        self.signed_in(ui, address, &name, &signed.username, signed.client, secret);
    }
}

/// Sign-in errors in the form's words; the server's own message for a
/// locked account (429) or SSO enforcement (403).
fn password_error(e: &SignInError) -> String {
    match e {
        SignInError::Api(wemanageit::Error::Api { status: 401, .. }) => "The user name or password is not right.".into(),
        SignInError::Api(wemanageit::Error::Api { status: 403 | 429, message, .. }) if !message.is_empty() => message.clone(),
        other => other.to_string(),
    }
}

/// The server uses up the challenge on every code it checks, so after a
/// wrong code the password is needed again.
fn code_error(e: &SignInError) -> String {
    match e {
        SignInError::Api(wemanageit::Error::Api { status: 401, .. }) => {
            "That code did not work, or the sign-in expired. Enter your password and a fresh code.".into()
        }
        SignInError::Api(wemanageit::Error::Api { status: 429, message, .. }) if !message.is_empty() => message.clone(),
        other => other.to_string(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn api(status: u16, message: &str) -> SignInError {
        SignInError::Api(wemanageit::Error::Api { status, message: message.into(), body: serde_json::Value::Null, request_id: None })
    }

    #[test]
    fn explains_failures() {
        assert_eq!(password_error(&api(401, "Invalid username or password")), "The user name or password is not right.");
        assert_eq!(password_error(&api(403, "Use single sign-on")), "Use single sign-on");
        assert!(code_error(&api(401, "Invalid or already-used code; sign in again")).starts_with("That code did not work"));
        assert_eq!(code_error(&api(429, "Too many failed attempts")), "Too many failed attempts");
    }
}
