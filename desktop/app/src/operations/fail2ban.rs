//! Fail2ban (mockup 28): each server's fail2ban, the addresses banned now
//! and ban and unban requests. Banning and the settings stay in the
//! browser, since a ban can lock people out.

use serde_json::{json, Value};

use super::catalog::{facts, first, list, n, plural, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, row, title_case};
use crate::TableCell;

fn server_state(state: &str) -> &str {
    match state {
        "ok" => "running",
        "not_installed" => "not installed",
        "not_running" => "stopped",
        other => other,
    }
}

fn server_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let spiking = v["spiking"].as_bool() == Some(true);
    vec![
        cell(s(v, "name").into_owned(), s(v, "version").into_owned(), 0),
        tag_cell(server_state(&s(v, "state")), s(v, "message").into_owned()),
        cell(n(v, "jails").to_string(), "", 0),
        cell(n(v, "banned").to_string(), "", 0),
        cell(n(v, "bans24h").to_string(), if spiking { "spiking" } else { "" }, if spiking { 2 } else { 0 }),
        cell(time(v, "checkedAt", now, "Never"), "", 0),
    ]
}

fn server_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("State", title_case(server_state(&s(v, "state")))),
            ("Version", s(v, "version").into_owned()),
            ("Mode", s(v, "mode").into_owned()),
            ("Message", s(v, "message").into_owned()),
            ("Banned Now", n(v, "banned").to_string()),
            ("Bans in 24 h", n(v, "bans24h").to_string()),
            ("Checked", time(v, "checkedAt", now, "")),
        ],
        "Refresh reads fail2ban on this server again; it needs host management on the server's agent.".into(),
    );
    side.buttons = vec!["f2b-refresh"];
    side
}

const SERVER_ACTS: &[Act] = &[Act {
    id: "f2b-refresh",
    label: "Refresh",
    primary: true,
    method: "POST",
    path: |v| with_id("/api/environments/{}/fail2ban/refresh", v, "environmentId"),
    body: |_| None,
    confirm: None,
    done: "Reading fail2ban again.",
}];

/// The latest of a list of times.
fn latest(places: &[Value], key: &str) -> String {
    places.iter().filter_map(|p| p.get(key).and_then(Value::as_str)).max().unwrap_or("").to_string()
}

fn address_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let places = list(v, "places");
    let mut jails: Vec<String> = places.iter().map(|p| s(p, "jail").into_owned()).collect();
    jails.sort();
    jails.dedup();
    let ends = latest(places, "endsAt");
    vec![
        cell(s(v, "address").into_owned(), "", 0),
        cell(n(v, "servers").to_string(), "", 0),
        cell(jails.join(", "), "", 0),
        cell(time(v, "lastSeen", now, "—"), "", 0),
        cell(if ends.is_empty() { "Never".into() } else { super::when(&ends, now) }, "", 0),
    ]
}

fn address_side(v: &Value, now: i64) -> Side {
    let rows = list(v, "places")
        .iter()
        .enumerate()
        .map(|(i, p)| {
            row(
                &i.to_string(),
                vec![cell(s(p, "server").into_owned(), "", 0), cell(s(p, "jail").into_owned(), "", 0), cell(time(p, "endsAt", now, "Never"), "", 0)],
            )
        })
        .collect();
    Side {
        title: s(v, "address").into_owned(),
        columns: vec![("Server", 140.0), ("Jail", 140.0), ("Ends", 120.0)],
        rows,
        empty: "Not banned anywhere now.".into(),
        text: format!(
            "First seen {} · last seen {}. Unban Everywhere removes it from every jail on these servers. On more than one server it may ask you to confirm it's you, or wait for approval.",
            time(v, "firstSeen", now, "—"),
            time(v, "lastSeen", now, "—")
        ),
        buttons: vec!["f2b-unban"],
    }
}

const ADDRESS_ACTS: &[Act] = &[Act {
    id: "f2b-unban",
    label: "Unban Everywhere…",
    primary: true,
    method: "POST",
    path: |v| (!s(v, "address").is_empty()).then(|| "/api/fail2ban/unban".to_string()),
    body: |v| {
        let mut servers: Vec<String> = list(v, "places").iter().map(|p| s(p, "environmentId").into_owned()).filter(|x| !x.is_empty()).collect();
        servers.sort();
        servers.dedup();
        Some(json!({"address": s(v, "address"), "servers": servers}))
    },
    confirm: Some("Unban this address on every server and jail it is banned in?"),
    done: "Unban requested; Requests shows its progress.",
}];

fn request_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let steps = list(v, "steps");
    vec![
        cell(s(v, "address").into_owned(), or_dash(&s(v, "jail")).to_string(), 0),
        cell(title_case(&s(v, "op")), "", 0),
        cell(plural(steps.len(), "server"), "", 0),
        tag_cell(&s(v, "state").replace("approval", "waiting").replace("done", "succeeded"), s(v, "message").into_owned()),
        cell(time(v, "createdAt", now, "—"), format!("by {}", s(v, "requestedBy")), 0),
    ]
}

fn request_side(v: &Value, _: i64) -> Side {
    let rows = list(v, "steps")
        .iter()
        .enumerate()
        .map(|(i, p)| {
            row(
                &i.to_string(),
                vec![cell(s(p, "server").into_owned(), s(p, "jail").into_owned(), 0), tag_cell(&s(p, "state"), ""), cell(s(p, "message").into_owned(), "", 0)],
            )
        })
        .collect();
    Side {
        title: format!("{} {}", title_case(&s(v, "op")), s(v, "address")),
        columns: vec![("Server", 130.0), ("State", 100.0), ("Message", 170.0)],
        rows,
        empty: "No servers yet.".into(),
        text: if s(v, "state") == "approval" { "Waiting for approval on Approvals.".into() } else { first(v, &["message"]).into_owned() },
        buttons: vec![],
    }
}

pub static FAIL2BAN: Spec = Spec {
    slug: "fail2ban",
    crumb: "Security & Access › Fail2ban",
    title: "Fail2ban",
    description: "Jails and banned addresses on your Servers, read through their agents every 5 minutes.",
    tab_names: &["Servers", "Banned Addresses", "Requests"],
    tabs: &[
        Tab {
            path: "/api/fail2ban",
            query: &[],
            items: Items::At("/servers"),
            admin: false,
            columns: &[("Server", 240.0), ("State", 160.0), ("Jails", 80.0), ("Banned", 90.0), ("Bans in 24 h", 120.0), ("Checked", 150.0)],
            cells: server_cells,
            side: server_side,
            detail: None,
            stats: None,
            toolbar: &["f2b-refresh"],
            acts: SERVER_ACTS,
            empty: "No servers report fail2ban.",
            body: None,
            chart: None,
            demo: || {
                json!({"servers": [
                    {"environmentId": "e1", "name": "edge-ber-1", "state": "ok", "version": "1.1.0", "jails": 3, "banned": 22, "bans24h": 96, "spiking": true, "checkedAt": "2026-11-18T09:40:00Z"},
                    {"environmentId": "e2", "name": "web-01", "state": "ok", "version": "1.0.2", "jails": 2, "banned": 12, "bans24h": 25, "checkedAt": "2026-11-18T09:40:00Z"},
                    {"environmentId": "e3", "name": "docker-03", "state": "not_installed"}
                ]})["servers"]
                    .take()
            },
        },
        Tab {
            path: "/api/fail2ban/addresses",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Address", 220.0), ("Servers", 90.0), ("Jails", 260.0), ("Last Seen", 150.0), ("Ends", 150.0)],
            cells: address_cells,
            side: address_side,
            detail: None,
            stats: None,
            toolbar: &["f2b-unban"],
            acts: ADDRESS_ACTS,
            empty: "No address is banned now.",
            body: None,
            chart: None,
            demo: demo_addresses,
        },
        Tab {
            path: "/api/fail2ban/requests",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Address", 220.0), ("Request", 100.0), ("Servers", 100.0), ("State", 150.0), ("Requested", 170.0)],
            cells: request_cells,
            side: request_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No ban or unban requests.",
            body: None,
            chart: None,
            demo: || json!([{"id": "r1", "op": "unban", "address": "198.51.100.9", "state": "done", "requestedBy": "kyle", "createdAt": "2026-11-18T08:00:00Z", "steps": [{"server": "web-01", "state": "succeeded"}]}]),
        },
    ],
    web: "/#Fail2ban",
    live: "api:/fail2ban",
    hint: "Servers: Refresh reads a server again · Banned Addresses: Unban Everywhere… asks once more · Requests: their progress · banning and settings stay in the browser",
};

fn demo_addresses() -> Value {
    let at = |mins: i64| super::oncall::stamp(super::now() + mins * 60);
    let place = |env: &str, server: &str, jail: &str, ends: i64| json!({"environmentId": env, "server": server, "jail": jail, "bannedAt": at(ends - 60), "endsAt": at(ends)});
    json!([
        {"address": "203.0.113.45", "servers": 2, "firstSeen": at(-4000), "lastSeen": at(-28),
         "places": [place("e1", "edge-ber-1", "sshd", 32), place("e1", "edge-ber-1", "nginx-botsearch", 32), place("e2", "web-01", "sshd", 25)]},
        {"address": "198.51.100.7", "servers": 1, "lastSeen": at(-45), "places": [place("e1", "edge-ber-1", "sshd", 15)]},
        {"address": "192.0.2.200", "servers": 2, "lastSeen": at(-1200), "places": [place("e1", "edge-ber-1", "recidive", 8640), place("e2", "web-01", "recidive", 8640)]},
        {"address": "2001:db8::42", "servers": 1, "lastSeen": at(-130), "places": [place("e2", "web-01", "nginx-http-auth", 10)]}
    ])
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn unban_names_each_server_once() {
        let a = &demo_addresses()[0];
        let body = (ADDRESS_ACTS[0].body)(a).unwrap();
        assert_eq!(body["servers"], json!(["e1", "e2"]));
        assert_eq!(address_cells(a, super::super::now())[2].text.as_str(), "nginx-botsearch, sshd");
    }
}
