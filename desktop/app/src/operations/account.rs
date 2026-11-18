//! Security & Sign-In (mockup 29): where you are signed in, your API keys
//! and how you sign in. Creating keys, passkeys, the authenticator app,
//! recovery codes and passwords stay in the browser; key values and
//! recovery codes never reach this page.

use serde_json::{json, Value};

use super::catalog::{facts, first, joined, list, role, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

/// `Firefox 133 on Windows` from a user agent, or the device's name.
pub fn device(v: &Value) -> String {
    if s(v, "client") == "desktop" {
        return "WeManageIt Desktop".into();
    }
    let named = s(v, "device");
    if !named.is_empty() {
        return named.into_owned();
    }
    let ua = s(v, "userAgent");
    let browser = ["Edg/", "Firefox/", "Chrome/", "Safari/", "curl/"]
        .iter()
        .find_map(|b| {
            ua.find(b).map(|at| {
                let version: String = ua[at + b.len()..].chars().take_while(|c| c.is_ascii_digit()).collect();
                let name = match *b {
                    "Edg/" => "Edge",
                    "Firefox/" => "Firefox",
                    "Chrome/" => "Chrome",
                    "Safari/" => "Safari",
                    _ => "curl",
                };
                if *b == "Safari/" || version.is_empty() {
                    name.to_string()
                } else {
                    format!("{name} {version}")
                }
            })
        })
        .unwrap_or_else(|| if ua.is_empty() { "Unknown".into() } else { ua.chars().take(40).collect() });
    let os = [("Windows", "Windows"), ("iPhone", "iPhone"), ("Android", "Android"), ("Mac OS", "macOS"), ("Linux", "Linux")]
        .iter()
        .find(|(k, _)| ua.contains(k))
        .map(|(_, v)| *v);
    match os {
        Some(os) => format!("{browser} on {os}"),
        None => browser,
    }
}

fn assurance(level: &str) -> (&'static str, i32) {
    match level {
        "phishing-resistant" => ("Phishing Resistant", 1),
        "mfa" => ("MFA", 1),
        "single" => ("Single Factor", 2),
        _ => ("—", 0),
    }
}

fn method(v: &Value) -> String {
    match s(v, "method").as_ref() {
        "" => "—".into(),
        "desktop" => "Desktop".into(),
        m => title_case(m),
    }
}

fn session_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let (a, tone) = assurance(&s(v, "assurance"));
    let current = v["current"].as_bool() == Some(true);
    vec![
        cell(device(v), if current { "This session" } else { "" }, 0),
        cell(or_dash(&s(v, "address")).to_string(), "", 0),
        cell(method(v), "", 0),
        cell(a, "", tone),
        cell(if current { "Just now".into() } else { time(v, "lastSeen", now, "—") }, "", 0),
    ]
}

fn session_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &device(v),
        &[
            ("Address", s(v, "address").into_owned()),
            ("Signed In", time(v, "createdAt", now, "")),
            ("Last Seen", time(v, "lastSeen", now, "")),
            ("Expires", time(v, "expiresAt", now, "")),
            ("Method", method(v)),
            ("Factors", joined(v, "amr")),
        ],
        if v["current"].as_bool() == Some(true) {
            "This is the session you are using; sign out from the account menu.".into()
        } else {
            "Signing a session out ends it on that device at once.".into()
        },
    );
    if v["current"].as_bool() != Some(true) {
        side.buttons = vec!["acc-signout"];
    }
    side
}

const SESSION_ACTS: &[Act] = &[Act {
    id: "acc-signout",
    label: "Sign Out Session…",
    primary: true,
    method: "DELETE",
    path: |v| (v["current"].as_bool() != Some(true)).then(|| with_id("/api/me/sessions/{}", v, "id")).flatten(),
    body: |_| None,
    confirm: Some("Sign this session out on its device?"),
    done: "Session signed out.",
}];

fn key_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let scopes = joined(v, "scopes");
    vec![
        cell(s(v, "name").into_owned(), "", 0),
        cell(role(&s(v, "role")), "", 0),
        cell(if scopes.is_empty() { "Everything the role allows".into() } else { scopes }, "", 0),
        cell(time(v, "lastUsed", now, "Never"), "", 0),
        cell(time(v, "expiresAt", now, "Never"), "", 0),
    ]
}

fn key_side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "name"),
        &[
            ("Role", role(&s(v, "role"))),
            ("Scopes", joined(v, "scopes")),
            ("Last Used", time(v, "lastUsed", now, "Never")),
            ("Expires", time(v, "expiresAt", now, "Never")),
        ],
        "The key itself is shown once, when it is made in the browser. Making and revoking keys happen there.".into(),
    )
}

/// The sign-in methods from `/api/me/security`: password, authenticator
/// app, passkeys and linked logins, as rows.
fn methods(v: Value) -> Vec<Value> {
    let on = |b: bool| if b { "enabled" } else { "disabled" };
    let mut rows = vec![
        json!({"id": "password", "name": "Password", "kind": "Password", "state": on(v["localPassword"].as_bool() == Some(true))}),
        json!({"id": "totp", "name": "Authenticator App", "kind": "Second factor", "state": on(v["totp"].as_bool() == Some(true))}),
        json!({"id": "recovery", "name": "Recovery Codes", "kind": "Second factor", "state": if v["recoveryRemaining"].as_i64().unwrap_or(0) > 0 { "enabled" } else { "disabled" },
               "detail": format!("{} left", v["recoveryRemaining"].as_i64().unwrap_or(0))}),
    ];
    for p in list(&v, "passkeys") {
        rows.push(json!({"id": format!("pk-{}", s(p, "id")), "name": first(p, &["name"]), "kind": "Passkey", "state": "enabled"}));
    }
    for i in list(&v, "identities") {
        rows.push(json!({"id": format!("id-{}", s(i, "id")), "name": s(i, "name"), "kind": format!("Linked login · {}", s(i, "kind")), "state": "enabled"}));
    }
    rows
}

fn method_cells(v: &Value, _: i64) -> Vec<TableCell> {
    vec![cell(s(v, "name").into_owned(), s(v, "detail").into_owned(), 0), cell(s(v, "kind").into_owned(), "", 0), tag_cell(&s(v, "state"), "")]
}

fn method_side(v: &Value, _: i64) -> Side {
    facts(
        &s(v, "name"),
        &[("Kind", s(v, "kind").into_owned()), ("State", title_case(&s(v, "state")))],
        "Adding and removing sign-in methods happens in the browser.".into(),
    )
}

pub static ACCOUNT: Spec = Spec {
    slug: "account",
    crumb: "Security & Access › Security & Sign-In",
    title: "Security & Sign-In",
    description: "Where you are signed in, your API keys and how you sign in.",
    tab_names: &["Sessions", "API Keys", "Sign-In Methods"],
    tabs: &[
        Tab {
            path: "/api/me/sessions",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Device", 280.0), ("Address", 150.0), ("Method", 150.0), ("Assurance", 160.0), ("Last Seen", 150.0)],
            cells: session_cells,
            side: session_side,
            detail: None,
            stats: None,
            toolbar: &["acc-signout"],
            acts: SESSION_ACTS,
            empty: "No sessions. An API key sign-in cannot list sessions; sign in with the browser or a password.",
            body: None,
            chart: None,
            demo: demo_sessions,
        },
        Tab {
            path: "/api/me/api-keys",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Key", 260.0), ("Role", 120.0), ("Scopes", 240.0), ("Last Used", 150.0), ("Expires", 150.0)],
            cells: key_cells,
            side: key_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No API keys. Make one in the browser.",
            body: None,
            chart: None,
            demo: || json!([{"id": "k1", "name": "ci-deploy", "role": "operator", "scopes": ["stacks:deploy"], "lastUsed": "2026-11-18T07:00:00Z", "expiresAt": "2027-02-01T00:00:00Z", "key": "wmi_secret"}]),
        },
        Tab {
            path: "/api/me/security",
            query: &[],
            items: Items::With(methods),
            admin: false,
            columns: &[("Method", 280.0), ("Kind", 220.0), ("State", 140.0)],
            cells: method_cells,
            side: method_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No sign-in methods to show.",
            body: None,
            chart: None,
            demo: || {
                Value::Array(methods(json!({"localPassword": true, "totp": true, "recoveryRemaining": 8, "passkeys": [{"id": "p1", "name": "YubiKey 5C"}], "identities": [{"id": "i1", "name": "Authentik", "kind": "oidc"}]})))
            },
        },
    ],
    web: "/#Security",
    live: "",
    hint: "Sessions: Sign Out Session… asks once more · API Keys: names, role, scopes and last use, never the key · creating keys, passkeys, the authenticator app and recovery codes stay in the browser",
};

fn demo_sessions() -> Value {
    let ago = |mins: i64| super::oncall::stamp(super::now() - mins * 60);
    json!([
        {"id": "s1", "client": "desktop", "current": true, "address": "10.0.0.24", "method": "desktop", "assurance": "mfa", "createdAt": ago(90), "lastSeen": ago(0), "expiresAt": ago(-10000)},
        {"id": "s2", "userAgent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0", "address": "10.0.0.24", "method": "password", "amr": ["pwd", "otp"],
         "assurance": "mfa", "createdAt": ago(70), "lastSeen": ago(12), "expiresAt": ago(-8640)},
        {"id": "s3", "userAgent": "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 Version/18.1 Mobile/15E148 Safari/604.1", "address": "172.20.1.9",
         "method": "passkey", "assurance": "phishing-resistant", "lastSeen": ago(760)},
        {"id": "s4", "userAgent": "curl/8.9.1", "address": "203.0.113.5", "method": "password", "assurance": "single", "lastSeen": ago(3000)}
    ])
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn names_devices_and_never_keys() {
        let s = demo_sessions();
        assert_eq!(device(&s[0]), "WeManageIt Desktop");
        assert_eq!(device(&s[1]), "Firefox 133 on Windows");
        assert_eq!(device(&s[2]), "Safari on iPhone");
        assert!((SESSION_ACTS[0].path)(&s[0]).is_none());
        let mut keys = (ACCOUNT.tabs[1].demo)();
        super::super::catalog::scrub(&mut keys);
        assert!(!keys.to_string().contains("wmi_secret"));
        assert_eq!(methods(json!({"passkeys": [{"id": "a"}]})).len(), 4);
    }
}
