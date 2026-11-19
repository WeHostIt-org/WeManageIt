//! Share Users (File Sharing): accounts that reach only the shares granted
//! to them, signing in with a local password, a directory account or
//! single sign-on. Suspend, Resume and Send Invitation act on one; a Share
//! User's side pane lists their file access password and SSH keys (names
//! and fingerprints, never a value), each with Revoke. Adding and editing
//! Share Users, passwords and keys stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, list, n, s, side_pick, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use super::shares::protocol;
use crate::rows::{cell, or_dash, row, title_case};
use crate::{TableCell, TableRow};

fn signs_in(v: &Value) -> String {
    match s(v, "source").as_ref() {
        "ldap" => format!("Directory · {}", s(v, "provider")),
        "sso" => format!("Single Sign-On · {}", s(v, "provider")),
        _ => "Local Password".into(),
    }
}

fn shares(v: &Value) -> String {
    list(v, "shares").iter().filter_map(Value::as_str).collect::<Vec<_>>().join(", ")
}

fn last_used(v: &Value, now: i64) -> String {
    time(v, "lastUsed", now, "Never")
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    let name = s(v, "displayName");
    vec![
        cell(if name.is_empty() { s(v, "username").into_owned() } else { name.into_owned() }, s(v, "username").into_owned(), 0),
        cell(signs_in(v), s(v, "email").into_owned(), 0),
        cell(or_dash(&shares(v)).to_string(), "", 0),
        cell(last_used(v, now), protocol(&s(v, "lastProtocol")), 0),
        cell(time(v, "expiresAt", now, "Never"), "", 0),
        tag_cell(&s(v, "state"), s(v, "statusReason").into_owned()),
    ]
}

fn secret_row(x: &Value, now: i64) -> TableRow {
    let key = s(x, "kind") == "ssh-key";
    let (what, sub) = if key { ("SSH Key", s(x, "keyType").into_owned()) } else { ("Password", String::new()) };
    let active = s(x, "state").is_empty() || s(x, "state") == "active";
    TableRow {
        button: if active { "Revoke…".into() } else { "".into() },
        ..row(
            "su-revoke",
            vec![
                cell(or_dash(&s(x, "name")).to_string(), s(x, "fingerprint").into_owned(), 0),
                cell(what, sub, 0),
                cell(time(x, "lastUsed", now, "Never"), s(x, "lastVia").into_owned(), 0),
                cell(if active { time(x, "expiresAt", now, "Never") } else { title_case(&s(x, "state")) }, "", 0),
            ],
        )
    }
}

fn side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "username"),
        &[
            ("Name", s(v, "displayName").into_owned()),
            ("Email", s(v, "email").into_owned()),
            ("Signs In With", signs_in(v)),
            ("Shares", shares(v)),
            ("Two-Factor", if v["twoFactor"].as_bool() == Some(true) { "On".into() } else { "Off".into() }),
            ("SSH Keys", n(v, "sshKeys").to_string()),
            ("Sponsor", s(v, "sponsor").into_owned()),
            ("Expires", time(v, "expiresAt", now, "Never")),
            ("Last Used", last_used(v, now)),
            ("Note", s(v, "note").into_owned()),
        ],
        String::new(),
    );
    // Once loaded, their file access password and SSH keys.
    if let Some(secrets) = v.get("detail").and_then(Value::as_array) {
        side.columns = vec![("Name", 150.0), ("Kind", 110.0), ("Last Used", 100.0), ("Expires", 90.0)];
        side.rows = secrets.iter().map(|x| secret_row(x, now)).collect();
        side.empty = "No file access password or SSH keys.".into();
        side.text = format!("{} · {} · Shares: {}", signs_in(v), title_case(&s(v, "state")), or_dash(&shares(v)));
    }
    side.buttons = match s(v, "state").as_ref() {
        "suspended" | "expired" => vec!["su-resume"],
        _ if s(v, "source") == "local" && !s(v, "email").is_empty() => vec!["su-invite", "su-suspend"],
        _ => vec!["su-suspend"],
    };
    side
}

fn revoke(v: &Value) -> Option<String> {
    let x = side_pick(v, list(v, "detail").to_vec())?;
    Some(format!("/api/share-users/{}/secrets/{}/revoke", s(v, "id"), s(&x, "id")))
}

const ACTS: &[Act] = &[
    Act {
        id: "su-suspend",
        label: "Suspend…",
        primary: false,
        method: "POST",
        path: |v| if matches!(s(v, "state").as_ref(), "suspended" | "expired") { None } else { with_id("/api/share-users/{}/suspend", v, "id") },
        body: |_| None,
        confirm: Some("Suspend this Share User? Their sessions end at once and file sessions within a minute; nothing is removed."),
        done: "Share User suspended.",
    },
    Act {
        id: "su-resume",
        label: "Resume",
        primary: true,
        method: "POST",
        path: |v| if s(v, "state") == "suspended" { with_id("/api/share-users/{}/resume", v, "id") } else { None },
        body: |_| None,
        confirm: None,
        done: "Share User resumed.",
    },
    Act {
        id: "su-invite",
        label: "Send Invitation",
        primary: true,
        method: "POST",
        path: |v| if s(v, "source") == "local" && !s(v, "email").is_empty() { with_id("/api/share-users/{}/invite", v, "id") } else { None },
        body: |_| None,
        confirm: None,
        done: "Invitation sent: a set-up link valid for 72 hours.",
    },
    Act {
        id: "su-revoke",
        label: "Revoke…",
        primary: false,
        method: "POST",
        path: revoke,
        body: |_| None,
        confirm: Some("Revoke this password or key? Open file sessions using it end within a minute."),
        done: "Revoked.",
    },
];

pub static SHARE_USERS: Spec = Spec {
    slug: "share-users",
    crumb: "File Sharing › Share Users",
    title: "Share Users",
    description: "Accounts that reach only the shares granted to them.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/share-users",
        query: &[],
        items: Items::Auto,
        admin: false,
        columns: &[("Share User", 170.0), ("Signs In With", 190.0), ("Shares", 150.0), ("Last Used", 130.0), ("Expires", 130.0), ("State", 110.0)],
        cells,
        side,
        detail: Some("/api/share-users/{id}/secrets"),
        stats: None,
        toolbar: &["su-suspend", "su-resume"],
        acts: ACTS,
        empty: "No Share Users yet. Add one in the browser.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "u1", "username": "sam", "displayName": "Sam Rivera", "email": "sam@example.com", "source": "local", "state": "active", "shares": ["Media", "Scans"], "twoFactor": true, "sshKeys": 1, "sponsor": "kyle", "lastUsed": "2026-11-18T09:12:00Z", "lastProtocol": "sftp", "expiresAt": "2027-03-01T00:00:00Z",
                 "detail": [
                    {"id": "k1", "kind": "ssh-key", "name": "Laptop", "keyType": "ed25519", "fingerprint": "SHA256:3vQ…Zk", "lastUsed": "2026-11-18T09:12:00Z", "lastVia": "sftp", "state": "active"},
                    {"id": "k2", "kind": "password", "name": "File Access", "lastUsed": "2026-11-02T18:00:00Z", "lastVia": "webdav", "state": "active", "expiresAt": "2027-01-01T00:00:00Z"}
                 ]},
                {"id": "u2", "username": "accounts", "displayName": "Accounts Team", "email": "", "source": "ldap", "provider": "Office AD", "state": "active", "shares": ["Scans"], "lastUsed": "2026-11-17T15:40:00Z", "lastProtocol": "smb"},
                {"id": "u3", "username": "photographer", "displayName": "Jo Park", "email": "jo@example.com", "source": "sso", "provider": "Authentik", "state": "pending", "shares": ["Media"]},
                {"id": "u4", "username": "contractor", "displayName": "", "email": "dev@example.org", "source": "local", "state": "suspended", "statusReason": "Contract ended", "shares": []}
            ])
        },
    }],
    web: "/#Share%20Users",
    live: "api:/share-users",
    hint: "Choose a Share User for their file access password and SSH keys · Suspend… and Revoke… ask once more · adding and editing Share Users, passwords and keys stay in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn revokes_the_key_pressed() {
        let mut v = (SHARE_USERS.tabs[0].demo)()[0].clone();
        v["sideRow"] = json!(1);
        assert_eq!(revoke(&v).as_deref(), Some("/api/share-users/u1/secrets/k2/revoke"));
        assert_eq!(side(&v, 0).buttons, ["su-invite", "su-suspend"]);
        assert_eq!(signs_in(&(SHARE_USERS.tabs[0].demo)()[1]), "Directory · Office AD");
    }
}
