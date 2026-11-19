//! Protocols (File Sharing, administrators): SFTP and SCP, WebDAV and FTPS
//! as Core serves them, the SMB and NFS LAN connectors on servers, the
//! File Share page with its hostname, and anonymous access limits. Turn On
//! and Turn Off switch a protocol or connector; Rotate Host Key and Verify
//! Hostname act as on the web. Listen addresses, options, connectors' shares
//! and the page's title and text are edited in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, joined, list, n, plural, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use super::shares::protocol;
use crate::rows::{cell, or_dash};
use crate::TableCell;

fn yes(v: &Value, key: &str) -> bool {
    v[key].as_bool() == Some(true)
}

fn on_off(on: bool) -> &'static str {
    if on {
        "On"
    } else {
        "Off"
    }
}

// ---- Protocols ------------------------------------------------------------------

fn name(p: &str) -> String {
    match p {
        "sftp" => "SFTP And SCP".into(),
        "ftps" => "FTPS".into(),
        other => protocol(other),
    }
}

/// Protocols keyed by name, so a row has an id.
fn with_names(v: Value) -> Vec<Value> {
    let Value::Array(a) = v else { return vec![] };
    a.into_iter()
        .map(|mut p| {
            p["id"] = p["protocol"].clone();
            p
        })
        .collect()
}

fn listener(v: &Value) -> TableCell {
    let st = &v["state"];
    if !yes(v, "available") {
        return tag_cell("Not served yet", "");
    }
    if !yes(v, "enabled") {
        let mut c = tag_cell("Off", "");
        c.tone = 0;
        return c;
    }
    if !s(st, "error").is_empty() {
        let mut c = tag_cell("Error", s(st, "error").into_owned());
        c.tone = 3;
        return c;
    }
    if yes(st, "listening") {
        return tag_cell("Listening", plural(n(st, "sessions") as usize, "session"));
    }
    tag_cell(if s(st, "role") == "standby" { "Standby" } else { "Starting" }, "")
}

fn protocol_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let key = &v["hostKey"];
    vec![
        cell(name(&s(v, "protocol")), "", 0),
        cell(on_off(yes(v, "enabled")), "", 0),
        cell(or_dash(&s(v, "listen")).to_string(), s(&v["state"], "address").into_owned(), 0),
        listener(v),
        cell(or_dash(&s(key, "fingerprint")).to_string(), s(key, "algorithm").into_owned(), 0),
    ]
}

fn protocol_side(v: &Value, now: i64) -> Side {
    let o = &v["options"];
    let key = &v["hostKey"];
    let mut pairs = vec![
        ("Turned On", on_off(yes(v, "enabled")).to_string()),
        ("Listen Address", s(v, "listen").into_owned()),
        ("Max Connections", n(o, "maxConnections").to_string()),
        ("Per Address", n(o, "maxPerAddress").to_string()),
        ("Idle Timeout", format!("{} min", n(o, "idleMinutes"))),
    ];
    match s(v, "protocol").as_ref() {
        "sftp" => {
            pairs.push(("SCP", on_off(yes(o, "scp")).to_string()));
            pairs.push(("Host Key", s(key, "fingerprint").into_owned()));
            pairs.push(("Known Hosts", s(key, "knownHosts").into_owned()));
            if !s(&v["oldHostKey"], "fingerprint").is_empty() {
                pairs.push(("Old Key Until", time(&v["oldHostKey"], "until", now, "")));
            }
            if yes(o, "rsaKey") {
                pairs.push(("RSA Key", s(&v["rsaHostKey"], "fingerprint").into_owned()));
            }
        }
        "ftps" => {
            pairs.push(("Implicit TLS Port", s(o, "implicitListen").into_owned()));
            pairs.push(("Passive Ports", format!("{}–{}", n(o, "passiveStart"), n(o, "passiveEnd"))));
            pairs.push(("Passive Address", s(o, "passiveHost").into_owned()));
            pairs.push(("Plain FTP", if yes(o, "allowPlain") { "Allowed (not encrypted)".into() } else { "Refused".to_string() }));
        }
        _ => {}
    }
    pairs.push(("Changed", time(v, "updatedAt", now, "")));
    let mut side =
        facts(&name(&s(v, "protocol")), &pairs, "Changes apply within 5 seconds on every Core. Listen address and options are edited in the browser.".into());
    if yes(v, "available") {
        side.buttons = if yes(v, "enabled") { vec!["pr-off"] } else { vec!["pr-on"] };
        if s(v, "protocol") == "sftp" {
            side.buttons.insert(0, "pr-rotate");
        }
    }
    side
}

fn switch_protocol(v: &Value, on: bool) -> Option<Value> {
    Some(json!({"enabled": on, "listen": v["listen"], "options": v["options"], "version": v["version"]}))
}

// ---- LAN connectors -------------------------------------------------------------

fn shares_of(v: &Value) -> String {
    list(v, "shares").iter().map(|x| format!("{}{}", s(x, "name"), if yes(x, "elsewhere") { " (elsewhere)" } else { "" })).collect::<Vec<_>>().join(", ")
}

fn connector_state(v: &Value) -> TableCell {
    let st = s(v, "state");
    let mut c = tag_cell(&st, s(v, "stateDetail").into_owned());
    c.tone = match st.as_ref() {
        "listening" => 1,
        "off" => 0,
        "starting" => 2,
        _ => 3,
    };
    c
}

fn connector_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "server").into_owned(), "", 0),
        cell(protocol(&s(v, "protocol")), "", 0),
        cell(or_dash(&joined(v, "listen")).to_string(), "", 0),
        cell(or_dash(&joined(v, "allowCidrs")).to_string(), "", 0),
        cell(or_dash(&shares_of(v)).to_string(), "", 0),
        cell(or_dash(&s(v, "identity")).to_string(), "", 0),
        connector_state(v),
    ]
}

fn connector_side(v: &Value, now: i64) -> Side {
    let o = &v["options"];
    let mut side = facts(
        &format!("{} on {}", protocol(&s(v, "protocol")), s(v, "server")),
        &[
            ("Turned On", on_off(yes(v, "enabled")).to_string()),
            ("Listens On", joined(v, "listen")),
            ("Clients Allowed", joined(v, "allowCidrs")),
            ("Shares Presented", shares_of(v)),
            ("Identity", s(v, "identity").into_owned()),
            ("UID And GID", format!("{} / {}", n(o, "uid"), n(o, "gid"))),
            ("State", s(v, "stateDetail").into_owned()),
            ("Seen", time(v, "seenAt", now, "")),
        ],
        "Read-only whatever the identity's grants. Addresses, networks and shares are edited in the browser.".into(),
    );
    side.buttons = if yes(v, "enabled") { vec!["cn-off"] } else { vec!["cn-on"] };
    side
}

fn switch_connector(v: &Value, on: bool) -> Option<Value> {
    let shares: Vec<Value> = list(v, "shares").iter().map(|x| x["id"].clone()).collect();
    Some(json!({
        "environmentId": v["environmentId"], "protocol": v["protocol"], "listen": v["listen"], "allowCidrs": v["allowCidrs"],
        "shares": shares, "identityId": v["identityId"], "enabled": on, "options": v["options"], "version": v["version"]
    }))
}

// ---- The File Share page and anonymous access ----------------------------------

/// The page's settings as one row. Its TXT record's token is public (it
/// proves the hostname), so it is kept under a name the scrub leaves.
fn page_row(mut v: Value) -> Vec<Value> {
    if let Some(o) = v.as_object_mut() {
        if let Some(t) = o.remove("token") {
            o.insert("proof".into(), t);
        }
        o.insert("id".into(), "file-page".into());
    }
    vec![v]
}

fn page_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let host = s(v, "hostname");
    vec![
        cell(or_dash(&s(v, "title")).to_string(), "", 0),
        cell(s(v, "path").into_owned(), "Path on Core", 0),
        cell(if host.is_empty() { "None".into() } else { host.into_owned() }, "", 0),
        tag_cell(&s(v, "state"), ""),
        cell(or_dash(&crate::rows::title_case(&s(&v["certificate"], "state"))).to_string(), "", 0),
    ]
}

fn page_side(v: &Value, now: i64) -> Side {
    let check = &v["check"];
    let checked = if check.is_object() {
        let mut parts = vec![
            format!("TXT {}", if yes(check, "txt") { "found" } else { "missing" }),
            format!("routing {}", if yes(check, "routing") { "works" } else { "fails" }),
        ];
        if !s(check, "error").is_empty() {
            parts.push(s(check, "error").into_owned());
        }
        format!("{} · {}", time(check, "at", now, ""), parts.join(", "))
    } else {
        String::new()
    };
    let cert = &v["certificate"];
    let mut side = facts(
        "File Share Page",
        &[
            ("Title", s(v, "title").into_owned()),
            ("Help Text", s(v, "helpText").into_owned()),
            ("Path On Core", s(v, "path").into_owned()),
            ("Hostname", s(v, "hostname").into_owned()),
            ("State", crate::rows::title_case(&s(v, "state"))),
            ("TXT Record", s(v, "record").into_owned()),
            ("Record Holds", s(v, "proof").into_owned()),
            ("Same Site As Core", if yes(v, "sameSite") { "Yes".into() } else { String::new() }),
            ("Last Check", checked),
            ("Verified", time(v, "verifiedAt", now, "")),
            (
                "Certificate",
                [s(cert, "state").into_owned(), time(cert, "notAfter", now, ""), s(cert, "error").into_owned()]
                    .into_iter()
                    .filter(|x| !x.is_empty())
                    .collect::<Vec<_>>()
                    .join(" · "),
            ),
        ],
        "Add the TXT record, point the hostname at Core, then Verify Hostname. Title, help text and hostname are changed in the browser.".into(),
    );
    if !s(v, "hostname").is_empty() {
        side.buttons = vec!["fp-verify"];
    }
    side
}

fn limit(v: &Value, key: &str, unit: &str) -> String {
    match n(v, key) {
        0 => "No limit".into(),
        x => format!("{x}{unit}"),
    }
}

fn anon_row(mut v: Value) -> Vec<Value> {
    if let Some(o) = v.as_object_mut() {
        o.insert("id".into(), "anonymous".into());
    }
    vec![v]
}

fn anon_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        cell(limit(v, "anonConnMbps", " Mbit/s"), "", 0),
        cell(limit(v, "anonShareMbps", " Mbit/s"), "", 0),
        cell(limit(v, "anonSessions", ""), "", 0),
        cell(n(v, "anonActive").to_string(), "", 0),
    ]
}

fn anon_side(v: &Value, _now: i64) -> Side {
    facts(
        "Anonymous Access",
        &[
            ("Per Connection", limit(v, "anonConnMbps", " Mbit/s")),
            ("Per Share", limit(v, "anonShareMbps", " Mbit/s")),
            ("Connections", limit(v, "anonSessions", "")),
            ("Connected Now", n(v, "anonActive").to_string()),
        ],
        "Limits for anonymous connections to shares that allow them. Changed in the browser.".into(),
    )
}

// ---- Acts -------------------------------------------------------------------------

const ACTS: &[Act] = &[
    Act {
        id: "pr-on",
        label: "Turn On",
        primary: true,
        method: "PUT",
        path: |v| if yes(v, "enabled") || !yes(v, "available") { None } else { with_id("/api/file-protocols/{}", v, "protocol") },
        body: |v| switch_protocol(v, true),
        confirm: None,
        done: "Turned on; it listens within 5 seconds.",
    },
    Act {
        id: "pr-off",
        label: "Turn Off…",
        primary: false,
        method: "PUT",
        path: |v| if yes(v, "enabled") { with_id("/api/file-protocols/{}", v, "protocol") } else { None },
        body: |v| switch_protocol(v, false),
        confirm: Some("Turn this protocol off? Open sessions over it end."),
        done: "Turned off.",
    },
    Act {
        id: "pr-rotate",
        label: "Rotate Host Key…",
        primary: false,
        method: "POST",
        path: |v| (s(v, "protocol") == "sftp").then(|| "/api/file-protocols/sftp/rotate-key".to_string()),
        body: |_| None,
        confirm: Some("Make a new SSH host key? The current key keeps answering for 7 days while clients learn the new one."),
        done: "Host key rotation started.",
    },
    Act {
        id: "cn-on",
        label: "Turn On",
        primary: true,
        method: "PUT",
        path: |v| if yes(v, "enabled") { None } else { with_id("/api/file-connectors/{}", v, "id") },
        body: |v| switch_connector(v, true),
        confirm: None,
        done: "Connector turned on.",
    },
    Act {
        id: "cn-off",
        label: "Turn Off…",
        primary: false,
        method: "PUT",
        path: |v| if yes(v, "enabled") { with_id("/api/file-connectors/{}", v, "id") } else { None },
        body: |v| switch_connector(v, false),
        confirm: Some("Turn this connector off? Clients on the network lose its shares."),
        done: "Connector turned off.",
    },
    Act {
        id: "fp-verify",
        label: "Verify Hostname",
        primary: true,
        method: "POST",
        path: |v| (!s(v, "hostname").is_empty()).then(|| "/api/file-page/domain/verify".to_string()),
        body: |_| None,
        confirm: None,
        done: "Hostname checked.",
    },
];

pub static PROTOCOLS: Spec = Spec {
    slug: "protocols",
    crumb: "File Sharing › Protocols",
    title: "Protocols",
    description: "How people reach shares: SFTP, WebDAV and FTPS on Core, SMB and NFS on your network, and the File Share page.",
    tab_names: &["Protocols", "LAN Connectors", "File Share Page", "Anonymous Access"],
    tabs: &[
        Tab {
            path: "/api/file-protocols",
            query: &[],
            items: Items::With(with_names),
            admin: true,
            columns: &[("Protocol", 150.0), ("On", 60.0), ("Listen", 150.0), ("State", 150.0), ("Host Key", 320.0)],
            cells: protocol_cells,
            side: protocol_side,
            detail: None,
            stats: None,
            toolbar: &["pr-on", "pr-off"],
            acts: ACTS,
            empty: "No protocols.",
            body: None,
            chart: None,
            demo: || {
                json!([
                    {"protocol": "sftp", "enabled": true, "available": true, "listen": ":2222", "options": {"scp": true, "rsaKey": false, "maxConnections": 200, "maxPerAddress": 20, "idleMinutes": 30}, "hostKey": {"algorithm": "ssh-ed25519", "fingerprint": "SHA256:Qm8v3H0n2pX7yYc1kN4tW9sLrA5eZbF6dG0uJ2iO1aE", "knownHosts": "[files.example.com]:2222 ssh-ed25519 AAAAC3Nza…"}, "state": {"listening": true, "address": "[::]:2222", "sessions": 3, "role": "active"}, "version": 4},
                    {"protocol": "webdav", "enabled": true, "available": true, "listen": "/dav", "options": {"maxConnections": 200, "maxPerAddress": 20, "idleMinutes": 30}, "state": {"listening": true, "address": "/dav", "sessions": 1, "role": "active"}, "version": 2},
                    {"protocol": "ftps", "enabled": false, "available": true, "listen": ":2121", "options": {"implicitListen": ":990", "passiveStart": 50000, "passiveEnd": 50100, "maxConnections": 100, "maxPerAddress": 10, "idleMinutes": 15}, "state": {"listening": false}, "version": 1}
                ])
            },
        },
        Tab {
            path: "/api/file-connectors",
            query: &[],
            items: Items::Auto,
            admin: true,
            columns: &[("Server", 130.0), ("Protocol", 80.0), ("Listens On", 140.0), ("Clients Allowed", 150.0), ("Shares", 160.0), ("Identity", 110.0), ("State", 120.0)],
            cells: connector_cells,
            side: connector_side,
            detail: None,
            stats: None,
            toolbar: &["cn-on", "cn-off"],
            acts: ACTS,
            empty: "No LAN connectors. Add one in the browser to present shares over NFS on a server.",
            body: None,
            chart: None,
            demo: || {
                json!([
                    {"id": "c1", "environmentId": "e1", "server": "nas-01", "protocol": "nfs", "listen": ["192.168.1.20"], "allowCidrs": ["192.168.1.0/24"], "shares": [{"id": "f1", "name": "Media", "slug": "media", "server": "nas-01"}], "identityId": "u1", "identity": "Media Players", "enabled": true, "options": {"uid": 65534, "gid": 65534}, "state": "listening", "stateDetail": "2 clients", "seenAt": "2026-11-18T09:58:00Z", "version": 3},
                    {"id": "c2", "environmentId": "e2", "server": "office-01", "protocol": "nfs", "listen": ["10.0.4.5:2049"], "allowCidrs": ["10.0.4.0/24"], "shares": [{"id": "f2", "name": "Scans", "slug": "scans", "server": "office-01"}, {"id": "f1", "name": "Media", "slug": "media", "server": "nas-01", "elsewhere": true}], "identityId": "u2", "identity": "accounts", "enabled": true, "options": {"uid": 1000, "gid": 1000}, "state": "agent-too-old", "stateDetail": "Update the agent to 4.2", "version": 1}
                ])
            },
        },
        Tab {
            path: "/api/file-page",
            query: &[],
            items: Items::Raw(page_row),
            admin: true,
            columns: &[("Title", 180.0), ("Path", 160.0), ("Hostname", 200.0), ("State", 110.0), ("Certificate", 120.0)],
            cells: page_cells,
            side: page_side,
            detail: None,
            stats: None,
            toolbar: &["fp-verify"],
            acts: ACTS,
            empty: "The File Share page is not set up.",
            body: None,
            chart: None,
            demo: || {
                json!([{"id": "file-page", "path": "/files", "hostname": "files.example.com", "state": "verified", "record": "_wemanageit-files.files.example.com", "proof": "wmi-files-7f3a91c2", "sameSite": false, "check": {"txt": true, "routing": true, "at": "2026-11-18T06:00:00Z"}, "verifiedAt": "2026-11-02T10:00:00Z", "certificate": {"mode": "acme", "state": "issued", "notAfter": "2027-01-31T00:00:00Z"}, "title": "Example Files", "helpText": "Sign in with your Share User account."}])
            },
        },
        Tab {
            path: "/api/file-sharing/settings",
            query: &[],
            items: Items::With(anon_row),
            admin: true,
            columns: &[("Per Connection", 160.0), ("Per Share", 160.0), ("Connections", 140.0), ("Connected Now", 140.0)],
            cells: anon_cells,
            side: anon_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No settings.",
            body: None,
            chart: None,
            demo: || json!([{"id": "anonymous", "anonConnMbps": 10, "anonShareMbps": 50, "anonSessions": 32, "anonActive": 2}]),
        },
    ],
    web: "/#Protocols",
    live: "api:/file-protocols",
    hint: "Administrators only · Turn Off… and Rotate Host Key… ask once more · turning a protocol or connector on may ask you to confirm it's you · listen addresses, options, connectors and the page's text are edited in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn switches_keep_the_rest() {
        let p = &with_names((PROTOCOLS.tabs[0].demo)())[2];
        assert_eq!(s(p, "id"), "ftps");
        let b = switch_protocol(p, true).unwrap();
        assert_eq!((b["enabled"].as_bool(), b["listen"].as_str(), b["version"].as_i64()), (Some(true), Some(":2121"), Some(1)));
        let c = &(PROTOCOLS.tabs[1].demo)()[1];
        assert_eq!(switch_connector(c, false).unwrap()["shares"], json!(["f2", "f1"]));
        // The page's proof token survives the scrub under its new name.
        let mut rows = page_row(json!({"hostname": "files.example.com", "token": "abc"}));
        super::super::catalog::scrub(&mut rows[0]);
        assert_eq!(s(&rows[0], "proof"), "abc");
    }
}
