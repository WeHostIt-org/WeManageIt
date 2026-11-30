//! Contact methods, as the web's AddContact and Verify: yours (My
//! On-Call) or an external subscriber's (Notifications).

use serde_json::{json, Value};

use crate::forms::{Field as F, Form, Kind};
use crate::App;

/// The kinds and the fields each sends, as the web's contactKinds.
const KINDS: [(&str, &str, &[&str]); 10] = [
    ("email", "Email", &["address"]),
    ("sms", "SMS", &["number"]),
    ("ntfy", "ntfy", &["url", "token"]),
    ("pushover", "Pushover", &["userKey", "appToken"]),
    ("slack", "Slack webhook", &["url"]),
    ("discord", "Discord webhook", &["url"]),
    ("teams", "Teams workflow", &["webhookUrl"]),
    ("telegram", "Telegram", &["token", "chatId"]),
    ("apprise", "Apprise", &["url", "targets", "tag"]),
    ("webhook", "Webhook", &["url", "secret"]),
];

/// A field's label, hint, placeholder, and whether it is optional, secret
/// or several lines (the web's fieldInfo).
fn info(kind: &str, key: &str) -> (&'static str, &'static str, &'static str, bool, bool, bool) {
    if kind == "apprise" {
        match key {
            "url" => return ("Apprise API address", "The Apprise Core add-on or your own Apprise API: /notify/<key> for a saved configuration, or /notify with your Apprise URLs below. Put credentials in the address.", "http://wmi:password@apprise:8000/notify/oncall", false, false, false),
            "targets" => return ("Apprise URLs", "Only with /notify: one per line, such as matrix://…, signal://…, msteams://… or gotify://…", "", true, false, true),
            "tag" => return ("Tag", "Only with a saved configuration: which of its URLs to notify.", "", true, false, false),
            _ => {}
        }
    }
    match key {
        "address" => ("Email address", "", "", false, false, false),
        "number" => ("Phone number", "International form, such as +447700900123", "", false, false, false),
        "url" => ("URL", "", "", false, false, false),
        "token" => ("Token", "", "", true, true, false),
        "secret" => ("Signing secret", "", "", true, true, false),
        "chatId" => ("Chat ID", "", "", false, false, false),
        "userKey" => ("User key", "", "", false, true, false),
        "appToken" => ("App token", "", "", false, true, false),
        "webhookUrl" => ("Webhook URL", "", "", false, false, false),
        _ => ("", "", "", false, false, false),
    }
}

/// The web's Add a Contact Method: a kind, a label, and the kind's fields.
pub fn add_form(base: &str) -> Form {
    let mut kind = F::new("kind", "Kind", Kind::Select(KINDS.iter().map(|k| (k.0.to_string(), k.1.to_string())).collect()));
    kind.choose("email");
    let mut fields = vec![kind, F::text("label", "Label").required()];
    // Every kind's fields; the ones of the kind chosen are shown.
    for (k, _, keys) in KINDS {
        for key in keys {
            let (label, hint, placeholder, optional, secret, lines) = info(k, key);
            let kind = if secret {
                Kind::Secret
            } else if lines {
                Kind::Multi
            } else {
                Kind::Text
            };
            let mut f = F::new(field_key(key), &if optional { format!("{label} (optional)") } else { label.to_string() }, kind);
            f.hint = hint.into();
            f.placeholder = placeholder.into();
            f.required = !optional;
            f.setting = k.into();
            if lines {
                f.rows = 3;
            }
            fields.push(f);
        }
    }
    let mut f = Form::new("contact-add", "Add a Contact Method", "POST", base, fields);
    f.editing = false;
    f.submit = "Add".into();
    f.adjust = adjust;
    f.shape = |_, b| {
        // Only the fields with something in them, as the web.
        if let Some(o) = b["fields"].as_object_mut() {
            o.retain(|_, v| v.as_str().is_some_and(|s| !s.is_empty()));
        }
        if b.get("fields").is_none() {
            b["fields"] = json!({});
        }
    };
    f.done = "Contact method added. Send a test to verify it.".into();
    adjust(&mut f);
    f
}

fn field_key(key: &str) -> &'static str {
    match key {
        "address" => "fields.address",
        "number" => "fields.number",
        "url" => "fields.url",
        "token" => "fields.token",
        "secret" => "fields.secret",
        "chatId" => "fields.chatId",
        "userKey" => "fields.userKey",
        "appToken" => "fields.appToken",
        "webhookUrl" => "fields.webhookUrl",
        "targets" => "fields.targets",
        _ => "fields.tag",
    }
}

/// Shows the fields of the kind chosen.
fn adjust(f: &mut Form) {
    let kind = f.get("kind").map(|x| x.choice().to_string()).unwrap_or_default();
    for x in f.fields.iter_mut().filter(|x| !x.setting.is_empty()) {
        x.hidden = x.setting != kind;
    }
}

/// The web's Verify: the code a test sent.
pub fn verify_form(base: &str, method: &Value) -> Form {
    let id = method["id"].as_str().unwrap_or("");
    let code = F::text("code", "Code").required();
    let mut f = Form::new("contact-verify", &format!("Verify {}", method["label"].as_str().unwrap_or("")), "POST", format!("{base}/{id}/verify"), vec![code]);
    f.editing = false;
    f.submit = "Verify".into();
    f.cancel = String::new();
    f.done = "Verified.".into();
    f
}

/// Sends a test, says how it went, and asks for the code when one was sent.
pub fn test(app: &App, base: &str, method: &Value) {
    let Some(client) = app.client() else { return };
    let base = base.to_string();
    let id = method["id"].as_str().unwrap_or("").to_string();
    let method = method.clone();
    app.summary("Working…");
    app.rt.spawn(async move {
        let result = client.call("POST", &format!("{base}/{id}/test"), &[], Some(json!({}))).await;
        crate::on_ui(move |app, _| {
            match result {
                Ok(r) if r["codeSent"].as_bool() == Some(true) => {
                    app.summary("A code was sent; enter it to verify.");
                    app.open_form(verify_form(&base, &method));
                }
                Ok(r) if r["ok"].as_bool() == Some(true) => app.summary("Test sent."),
                Ok(r) => app.summary(format!("Test failed: {}", r["message"].as_str().unwrap_or(""))),
                Err(e) => app.summary(format!("Not done: {}", crate::pages::explain(&e))),
            }
            app.load();
        });
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn adds_only_the_kinds_fields_with_something_in_them() {
        let mut f = add_form("/api/me/contact-methods");
        f.field("kind").unwrap().choose("ntfy");
        adjust(&mut f);
        f.field("label").unwrap().value = "Phone".into();
        f.fields.iter_mut().find(|x| x.key == "fields.url" && x.setting == "ntfy").unwrap().value = "https://ntfy.lan/kim".into();
        assert!(f.check());
        let b = f.body();
        assert_eq!(b, json!({"kind": "ntfy", "label": "Phone", "fields": {"url": "https://ntfy.lan/kim"}}));
    }
}
