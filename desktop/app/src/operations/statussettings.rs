//! Status Settings, Docker Sockets and Uptime Import (Status). Settings
//! shows retention, certificate warnings, concurrency, the dead man's
//! switch (whether one is set, never its address), tags, proxies and the
//! Channels monitors can alert, with Add to Every Monitor. Docker Sockets
//! lists the Docker daemons container monitors reach, with Test and its
//! steps. Uptime Import lists earlier Uptime Kuma imports and what each
//! one found; reading and applying an import stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, joined, list, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, row, title_case};
use crate::TableCell;

fn yes(v: &Value, key: &str) -> bool {
    v[key].as_bool() == Some(true)
}

// ---- Settings ---------------------------------------------------------------------

fn settings_row(mut v: Value) -> Vec<Value> {
    v["id"] = "settings".into();
    vec![v]
}

fn days(v: &Value) -> String {
    list(v, "certDays").iter().filter_map(Value::as_i64).map(|d| d.to_string()).collect::<Vec<_>>().join(", ")
}

fn settings_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        cell(format!("{} days", n(v, "retentionDays")), "", 0),
        cell(days(v), "days before expiry", 0),
        cell(n(v, "concurrency").to_string(), "", 0),
        cell(if yes(v, "hasDeadman") { "Set" } else { "Not set" }, s(v, "deadmanError").into_owned(), if s(v, "deadmanError").is_empty() { 0 } else { 3 }),
        cell(or_dash(&s(v, "baseDomain")).to_string(), "", 0),
    ]
}

fn settings_side(v: &Value, now: i64) -> Side {
    facts(
        "Status Settings",
        &[
            ("Keep Results", format!("{} days", n(v, "retentionDays"))),
            ("Certificate Warnings", format!("{} days before expiry", days(v))),
            ("Checks At Once", n(v, "concurrency").to_string()),
            ("Browser Checks", if yes(v, "chromium") { "Available".into() } else { "Not available".into() }),
            ("Canaries", joined(v, "canaries")),
            ("Dead Man's Switch", if yes(v, "hasDeadman") { format!("Every {} s", n(v, "deadmanSeconds")) } else { "Not set".into() }),
            ("Last Heartbeat", time(v, "deadmanAt", now, "")),
            ("Heartbeat Error", s(v, "deadmanError").into_owned()),
            ("Status Page Domain", s(v, "baseDomain").into_owned()),
            ("Certificates", title_case(&s(v, "baseTls"))),
            ("Changed", time(v, "updatedAt", now, "")),
        ],
        "The heartbeat address is never shown. Settings are changed in the browser.".into(),
    )
}

fn tag_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![cell(s(v, "name").into_owned(), "", 0), cell(s(v, "color").into_owned(), "", 0), cell(n(v, "monitors").to_string(), "", 0)]
}

fn tag_side(v: &Value, _now: i64) -> Side {
    facts(&s(v, "name"), &[("Colour", s(v, "color").into_owned()), ("Monitors", n(v, "monitors").to_string())], "Tags are edited in the browser.".into())
}

fn proxy_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), if yes(v, "default") { "Default" } else { "" }, 0),
        cell(format!("{}://{}:{}", s(v, "protocol"), s(v, "host"), n(v, "port")), "", 0),
        cell(or_dash(&s(v, "username")).to_string(), if yes(v, "hasPassword") { "with password" } else { "" }, 0),
        cell(n(v, "monitors").to_string(), "", 0),
    ]
}

fn proxy_side(v: &Value, _now: i64) -> Side {
    facts(
        &s(v, "name"),
        &[
            ("Address", format!("{}://{}:{}", s(v, "protocol"), s(v, "host"), n(v, "port"))),
            ("Username", s(v, "username").into_owned()),
            ("Password", if yes(v, "hasPassword") { "Set".into() } else { String::new() }),
            ("Monitors", n(v, "monitors").to_string()),
        ],
        "Proxies are edited in the browser; the password is never shown.".into(),
    )
}

fn alerter_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![cell(s(v, "name").into_owned(), "", 0), cell(title_case(&s(v, "kind")), "", 0), cell(if yes(v, "uptimeDefault") { "Yes" } else { "No" }, "", 0)]
}

fn alerter_side(v: &Value, _now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[("Kind", title_case(&s(v, "kind"))), ("On New Monitors", if yes(v, "uptimeDefault") { "Yes".into() } else { "No".into() })],
        "Add to Every Monitor ticks this Channel on every monitor.".into(),
    );
    side.buttons = vec!["ss-apply"];
    side
}

// ---- Docker sockets -----------------------------------------------------------------

fn socket_check(v: &Value, now: i64) -> TableCell {
    let c = &v["check"];
    if !c.is_object() {
        let mut t = tag_cell("Not Tested", "");
        t.tone = 0;
        return t;
    }
    let mut t = tag_cell(if yes(c, "ok") { "OK" } else { "Failed" }, time(v, "checkedAt", now, ""));
    t.tone = if yes(c, "ok") { 1 } else { 3 };
    t
}

fn socket_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let c = &v["check"];
    let mut url = cell(s(v, "url").into_owned(), if yes(v, "plain") { "Not encrypted to a public address" } else { "" }, 0);
    if yes(v, "plain") {
        url.tone = 2;
    }
    vec![
        cell(s(v, "name").into_owned(), "", 0),
        url,
        cell(if yes(v, "hasCertificate") { "Client certificate" } else { "None" }, "", 0),
        cell(
            if c.is_object() { format!("Docker {}", s(c, "version")) } else { "—".into() },
            if c.is_object() { format!("{} containers", n(c, "containers")) } else { String::new() },
            0,
        ),
        cell(n(v, "monitors").to_string(), "", 0),
        socket_check(v, now),
    ]
}

fn socket_side(v: &Value, now: i64) -> Side {
    let steps = list(&v["check"], "steps");
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Step", 170.0), ("Result", 90.0), ("", 200.0)],
        rows: steps
            .iter()
            .enumerate()
            .map(|(i, x)| {
                let st = s(x, "state");
                let tone = match st.as_ref() {
                    "good" => 1,
                    "warning" => 2,
                    "bad" => 3,
                    _ => 0,
                };
                let mut t = tag_cell(&st, "");
                t.tone = tone;
                row(&i.to_string(), vec![cell(s(x, "name").into_owned(), "", 0), t, cell(s(x, "message").into_owned(), "", 0)])
            })
            .collect(),
        empty: "Not tested yet. Test checks the address, TLS and the Docker API.".into(),
        text: format!("{} · last tested {} · certificates and keys are never shown", s(v, "url"), time(v, "checkedAt", now, "never")),
        buttons: vec!["ds-test"],
    }
}

// ---- Uptime import -------------------------------------------------------------------

fn import_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(time(v, "createdAt", now, ""), s(v, "createdBy").into_owned(), 0),
        cell(title_case(&s(v, "source")), or_dash(&s(v, "address")).to_string(), 0),
        if s(v, "appliedAt").is_empty() { tag_cell("Not Applied", "") } else { tag_cell("Applied", time(v, "appliedAt", now, "")) },
        cell(n(v, "applied").to_string(), "", 0),
    ]
}

fn import_side(v: &Value, _now: i64) -> Side {
    let items = list(v, "items");
    let count = |st: &str| items.iter().filter(|x| s(x, "status") == st).count();
    let mut pairs = vec![
        ("Uptime Kuma", s(v, "kumaVersion").into_owned()),
        ("Items Found", items.len().to_string()),
        ("New", count("new").to_string()),
        ("Already Here", count("exists").to_string()),
        ("Docker Hosts", list(v, "dockerHosts").len().to_string()),
        ("History", if n(v, "historyBeats") > 0 { format!("{} results over {} days", n(v, "historyBeats"), n(v, "historyDays")) } else { String::new() }),
    ];
    for note in list(v, "notes").iter().filter_map(Value::as_str).take(4) {
        pairs.push(("Note", note.to_string()));
    }
    facts(&format!("Import from {}", title_case(&s(v, "source"))), &pairs, "Reading a new import, mapping and applying it are in the browser.".into())
}

const ACTS: &[Act] = &[
    Act {
        id: "ss-apply",
        label: "Add to Every Monitor…",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/uptime/alerters/{}/apply", v, "id"),
        body: |_| None,
        confirm: Some("Tick this Channel on every monitor?"),
        done: "Added to every monitor.",
    },
    Act {
        id: "ds-test",
        label: "Test",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/uptime/docker-hosts/{}/test", v, "id"),
        body: |_| None,
        confirm: None,
        done: "Docker socket tested.",
    },
];

pub static STATUS_SETTINGS: Spec = Spec {
    slug: "status-settings",
    crumb: "Status › Status Settings",
    title: "Status Settings",
    description: "How monitors are kept and checked, and the tags, proxies and Channels they use.",
    tab_names: &["Settings", "Tags", "Proxies", "Channels"],
    tabs: &[
        Tab {
            path: "/api/uptime/settings",
            query: &[],
            items: Items::With(settings_row),
            admin: false,
            columns: &[
                ("Keep Results", 120.0),
                ("Certificate Warnings", 170.0),
                ("Checks At Once", 130.0),
                ("Dead Man's Switch", 170.0),
                ("Status Page Domain", 200.0),
            ],
            cells: settings_cells,
            side: settings_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: ACTS,
            empty: "No settings.",
            body: None,
            chart: None,
            demo: || json!([{"id": "settings", "retentionDays": 90, "certDays": [21, 7], "concurrency": 32, "chromium": true, "canaries": ["1.1.1.1", "https://www.google.com"], "hasDeadman": true, "deadmanSeconds": 60, "deadmanAt": "2026-11-18T09:59:00Z", "baseDomain": "status.example.com", "baseTls": "acme", "updatedAt": "2026-11-01T12:00:00Z"}]),
        },
        Tab {
            path: "/api/uptime/tags",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Tag", 220.0), ("Colour", 120.0), ("Monitors", 100.0)],
            cells: tag_cells,
            side: tag_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: ACTS,
            empty: "No tags.",
            body: None,
            chart: None,
            demo: || json!([{"id": "t1", "name": "Production", "color": "#e5484d", "monitors": 14}, {"id": "t2", "name": "Home", "color": "#30a46c", "monitors": 9}]),
        },
        Tab {
            path: "/api/uptime/proxies",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Proxy", 180.0), ("Address", 260.0), ("Username", 160.0), ("Monitors", 100.0)],
            cells: proxy_cells,
            side: proxy_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: ACTS,
            empty: "No proxies.",
            body: None,
            chart: None,
            demo: || json!([{"id": "p1", "name": "Office Squid", "protocol": "http", "host": "10.0.4.2", "port": 3128, "username": "monitor", "hasPassword": true, "default": true, "monitors": 6}]),
        },
        Tab {
            path: "/api/alerters",
            query: &[],
            items: Items::Auto,
            admin: true,
            columns: &[("Channel", 220.0), ("Kind", 140.0), ("On New Monitors", 140.0)],
            cells: alerter_cells,
            side: alerter_side,
            detail: None,
            stats: None,
            toolbar: &["ss-apply"],
            acts: ACTS,
            empty: "No Channels.",
            body: None,
            chart: None,
            demo: || json!([{"id": "c1", "name": "Ops Discord", "kind": "discord", "uptimeDefault": true}, {"id": "c2", "name": "Kyle's Phone", "kind": "ntfy", "uptimeDefault": false}]),
        },
    ],
    web: "/#Status%20settings",
    live: "api:/uptime/settings",
    hint: "Add to Every Monitor… asks once more · settings, tags and proxies are edited in the browser",
};

pub static DOCKER_SOCKETS: Spec = Spec {
    slug: "docker-sockets",
    crumb: "Status › Docker Sockets",
    title: "Docker Sockets",
    description: "Docker daemons that container monitors reach over TCP or TLS.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/uptime/docker-hosts",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("Socket", 160.0), ("Address", 240.0), ("TLS", 140.0), ("Daemon", 140.0), ("Monitors", 80.0), ("Last Test", 130.0)],
        cells: socket_cells,
        side: socket_side,
        detail: None,
        stats: None,
        toolbar: &["ds-test"],
        acts: ACTS,
        empty: "No Docker sockets. Servers with an agent need none.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "d1", "name": "Synology", "url": "https://192.168.1.30:2376", "hasCertificate": true, "hasKey": true, "hasCa": true, "monitors": 4, "checkedAt": "2026-11-18T08:00:00Z",
                 "check": {"ok": true, "version": "24.0.2", "apiVersion": "1.43", "containers": 11, "steps": [
                    {"id": "dns", "name": "Address", "state": "good", "message": "192.168.1.30"},
                    {"id": "tls", "name": "TLS", "state": "good", "message": "Client certificate accepted"},
                    {"id": "api", "name": "Docker API", "state": "good", "message": "Docker 24.0.2, API 1.43"}
                 ]}},
                {"id": "d2", "name": "Old VPS", "url": "tcp://203.0.113.7:2375", "plain": true, "monitors": 1, "checkedAt": "2026-11-17T20:00:00Z",
                 "check": {"ok": false, "steps": [{"id": "dns", "name": "Address", "state": "warning", "message": "A public address without TLS"}, {"id": "api", "name": "Docker API", "state": "bad", "message": "Connection refused"}]}}
            ])
        },
    }],
    web: "/#Docker%20sockets",
    live: "api:/uptime/docker-hosts",
    hint: "Administrators only · Test checks the address, TLS and the Docker API · adding and editing sockets stay in the browser",
};

pub static UPTIME_IMPORT: Spec = Spec {
    slug: "uptime-import",
    crumb: "Status › Uptime Import",
    title: "Uptime Import",
    description: "Earlier imports from Uptime Kuma and what each one found.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/uptime/imports",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("Read", 170.0), ("From", 260.0), ("State", 160.0), ("Applied", 90.0)],
        cells: import_cells,
        side: import_side,
        detail: Some("/api/uptime/imports/{id}"),
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No imports yet. Import from Uptime Kuma in the browser.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "k1", "source": "backup", "address": "", "createdAt": "2026-11-10T19:00:00Z", "createdBy": "kyle", "appliedAt": "2026-11-10T19:12:00Z", "applied": 31,
                 "kumaVersion": "1.23.13", "items": [{"status": "new"}, {"status": "new"}, {"status": "exists"}], "dockerHosts": [{"id": "h1"}], "historyDays": 30, "historyBeats": 86_400, "notes": ["2 push monitors need their new address"]},
                {"id": "k2", "source": "live", "address": "https://kuma.lan", "createdAt": "2026-11-18T08:30:00Z", "createdBy": "sam"}
            ])
        },
    }],
    web: "/#Uptime%20import",
    live: "api:/uptime/imports",
    hint: "Administrators only · reading, mapping and applying an import are in the browser",
};
