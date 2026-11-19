//! File Connections (File Sharing): saved SFTP, FTPS and WebDAV
//! connections to other servers, which remote shares and Transfer Jobs
//! use, with Test; and Transfer Jobs, which copy or move files between
//! shares and connections on a schedule, with Run Now and their recent
//! runs. Adding and editing connections and jobs, browsing a connection's
//! files and dry runs stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, joined, list, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use super::shares::protocol;
use crate::rows::{bytes, cell, or_dash, row, title_case};
use crate::TableCell;

fn yes(v: &Value, key: &str) -> bool {
    v[key].as_bool() == Some(true)
}

// ---- Connections ------------------------------------------------------------------

fn address(v: &Value) -> String {
    let port = n(v, "port");
    let host = if port > 0 { format!("{}:{port}", s(v, "host")) } else { s(v, "host").into_owned() };
    format!("{host}{}", s(v, "basePath"))
}

fn check(v: &Value, now: i64) -> TableCell {
    if s(v, "lastCheck").is_empty() {
        let mut c = tag_cell("Not Checked", "");
        c.tone = 0;
        return c;
    }
    let mut c = tag_cell(if yes(v, "lastOk") { "OK" } else { "Failed" }, time(v, "lastCheck", now, ""));
    c.tone = if yes(v, "lastOk") { 1 } else { 3 };
    c
}

fn read_through(v: &Value) -> bool {
    s(v, "source") == "ssh-server"
}

fn connection_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), if read_through(v) { "SSH Server".into() } else { s(v, "savedBy").into_owned() }, 0),
        cell(protocol(&s(v, "protocol")), "", 0),
        cell(address(v), "", 0),
        cell(or_dash(&s(v, "credentialName")).to_string(), "", 0),
        cell(or_dash(&joined(v, "usedBy")).to_string(), "", 0),
        check(v, now),
    ]
}

fn connection_side(v: &Value, now: i64) -> Side {
    let o = &v["options"];
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Protocol", protocol(&s(v, "protocol"))),
            ("Address", address(v)),
            ("TLS", title_case(&s(o, "tls"))),
            ("Certificate", if yes(o, "pinCertificate") { "Pinned".into() } else { String::new() }),
            ("Credential", s(v, "credentialName").into_owned()),
            ("Used By", joined(v, "usedBy")),
            ("Saved By", s(v, "savedBy").into_owned()),
            ("Last Check", time(v, "lastCheck", now, "Never")),
            ("Result", s(v, "lastResult").into_owned()),
        ],
        if read_through(v) {
            "An SSH Server, read through as a connection. It is managed with SSH Servers in the browser.".into()
        } else {
            "Test connects as you and lists the base folder. Browsing files and editing are in the browser.".into()
        },
    );
    if !read_through(v) {
        side.buttons = vec!["fc-test"];
    }
    side
}

// ---- Transfer Jobs ------------------------------------------------------------------

fn end(e: &Value) -> String {
    let what = s(e, "name");
    let what = if what.is_empty() { title_case(&s(e, "kind")) } else { what.into_owned() };
    format!("{what} {}", s(e, "path")).trim().to_string()
}

fn schedule(v: &Value) -> String {
    let sc = &v["schedule"];
    let at = |t: &str| if s(sc, "timezone").is_empty() { t.to_string() } else { format!("{t} {}", s(sc, "timezone")) };
    match s(sc, "kind").as_ref() {
        "minutes" => format!("Every {} Minutes", n(sc, "every")),
        "hours" => format!("Every {} Hours", n(sc, "every")),
        "daily" => format!("Daily At {}", at(&s(sc, "time"))),
        "weekly" => format!(
            "Weekly On {} At {}",
            list(sc, "weekdays").iter().filter_map(Value::as_str).map(title_case).collect::<Vec<_>>().join(", "),
            at(&s(sc, "time"))
        ),
        "cron" => format!("Cron {}", s(sc, "expression")),
        _ => "Only When Run".into(),
    }
}

fn run_state(r: &Value, now: i64) -> TableCell {
    let st = s(r, "state");
    let mut c = tag_cell(&st, time(r, "startedAt", now, ""));
    if n(r, "failed") > 0 && st == "succeeded" {
        c.tone = 2;
    }
    c
}

fn job_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let last = list(v, "runs").first();
    let note = if yes(v, "flowMissing") {
        "Flow Missing"
    } else if yes(v, "editedInFlowBuilder") {
        "Edited In Flow Builder"
    } else {
        ""
    };
    vec![
        cell(s(v, "name").into_owned(), note, 0),
        cell(title_case(&s(v, "mode")), "", 0),
        cell(end(&v["source"]), format!("to {}", end(&v["target"])), 0),
        cell(schedule(v), "", 0),
        last.map_or_else(|| cell("Never", "", 0), |r| run_state(r, now)),
        cell(time(v, "nextRun", now, "—"), "", 0),
    ]
}

fn job_side(v: &Value, now: i64) -> Side {
    let runs = list(v, "runs");
    let rows = runs
        .iter()
        .enumerate()
        .map(|(i, r)| {
            row(
                &i.to_string(),
                vec![
                    cell(time(r, "startedAt", now, ""), s(r, "actor").into_owned(), 0),
                    run_state(r, now),
                    cell(format!("{} files", n(r, "copied") + n(r, "moved")), format!("{} · {} skipped", bytes(n(r, "bytes")), n(r, "skipped")), 0),
                    cell(n(r, "failed").to_string(), s(r, "firstFailure").into_owned(), if n(r, "failed") > 0 { 3 } else { 0 }),
                ],
            )
        })
        .collect();
    let o = &v["options"];
    let mut text = vec![format!("{} from {} to {}", title_case(&s(v, "mode")), end(&v["source"]), end(&v["target"])), schedule(v)];
    if !joined(o, "include").is_empty() {
        text.push(format!("Include {}", joined(o, "include")));
    }
    if !joined(o, "exclude").is_empty() {
        text.push(format!("Exclude {}", joined(o, "exclude")));
    }
    text.push(format!("Runs as {}", or_dash(&s(v, "owner"))));
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Started", 110.0), ("State", 100.0), ("Transferred", 140.0), ("Failed", 80.0)],
        rows,
        empty: "No runs yet.".into(),
        text: text.join(" · "),
        buttons: if yes(v, "flowMissing") { vec![] } else { vec!["tj-run"] },
    }
}

const ACTS: &[Act] = &[
    Act {
        id: "fc-test",
        label: "Test",
        primary: true,
        method: "POST",
        path: |v| if read_through(v) { None } else { with_id("/api/file-connections/{}/test", v, "id") },
        body: |_| None,
        confirm: None,
        done: "Connection tested; the result is its last check.",
    },
    Act {
        id: "tj-run",
        label: "Run Now",
        primary: true,
        method: "POST",
        path: |v| if yes(v, "flowMissing") { None } else { with_id("/api/transfer-jobs/{}/run", v, "id") },
        body: |_| Some(json!({"dryRun": false})),
        confirm: None,
        done: "Transfer queued; follow it in Executions.",
    },
];

pub static FILE_CONNECTIONS: Spec = Spec {
    slug: "file-connections",
    crumb: "File Sharing › File Connections",
    title: "File Connections",
    description: "Connections to other servers' files, and the Transfer Jobs that copy and move files on a schedule.",
    tab_names: &["File Connections", "Transfer Jobs"],
    tabs: &[
        Tab {
            path: "/api/file-connections",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Connection", 170.0), ("Protocol", 90.0), ("Address", 220.0), ("Credential", 140.0), ("Used By", 140.0), ("Last Check", 130.0)],
            cells: connection_cells,
            side: connection_side,
            detail: None,
            stats: None,
            toolbar: &["fc-test"],
            acts: ACTS,
            empty: "No File Connections yet. Add one in the browser.",
            body: None,
            chart: None,
            demo: || {
                json!([
                    {"id": "fc1", "name": "Offsite SFTP", "protocol": "sftp", "host": "backup.example.net", "port": 22, "basePath": "/srv/wmi", "credentialName": "Offsite Key", "usedBy": ["Site Backups", "Nightly Offsite"], "savedBy": "kyle", "lastCheck": "2026-11-18T06:00:00Z", "lastOk": true, "lastResult": "Listed 14 entries in 0.4 s", "options": {}},
                    {"id": "fc2", "name": "Accountant Drop", "protocol": "ftps", "host": "ftp.accounts.example", "port": 21, "basePath": "/in", "credentialName": "Accounts FTPS", "usedBy": ["Monthly Invoices"], "savedBy": "sam", "lastCheck": "2026-11-17T22:00:00Z", "lastOk": false, "lastResult": "TLS handshake failed: certificate changed", "options": {"tls": "explicit", "pinCertificate": true}},
                    {"id": "fc3", "name": "Nextcloud", "protocol": "webdav", "host": "cloud.example.com", "port": 443, "basePath": "/remote.php/dav/files/kyle", "credentialName": "Nextcloud App", "usedBy": [], "savedBy": "kyle", "options": {}},
                    {"id": "ssh:1", "name": "nas-01", "source": "ssh-server", "protocol": "sftp", "host": "192.168.1.20", "port": 22, "basePath": "/", "usedBy": []}
                ])
            },
        },
        Tab {
            path: "/api/transfer-jobs",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Job", 170.0), ("Mode", 70.0), ("From And To", 250.0), ("Schedule", 160.0), ("Last Run", 130.0), ("Next Run", 110.0)],
            cells: job_cells,
            side: job_side,
            detail: Some("/api/transfer-jobs/{id}"),
            stats: None,
            toolbar: &["tj-run"],
            acts: ACTS,
            empty: "No Transfer Jobs yet. Add one in the browser.",
            body: None,
            chart: None,
            demo: || {
                json!([
                    {"id": "t1", "name": "Nightly Offsite", "mode": "copy", "source": {"kind": "share", "name": "Media", "path": "/photos"}, "target": {"kind": "connection", "name": "Offsite SFTP", "path": "/photos"}, "options": {"include": ["*.jpg", "*.raw"], "exclude": []}, "schedule": {"kind": "daily", "time": "02:30", "timezone": "Europe/London"}, "owner": "kyle", "nextRun": "2026-11-19T02:30:00Z",
                     "runs": [
                        {"runId": "r3", "state": "succeeded", "startedAt": "2026-11-18T02:30:00Z", "finishedAt": "2026-11-18T02:41:00Z", "copied": 212, "bytes": 1_840_000_000i64, "skipped": 18_204, "failed": 0},
                        {"runId": "r2", "state": "succeeded", "startedAt": "2026-11-17T02:30:00Z", "copied": 40, "bytes": 310_000_000, "skipped": 18_160, "failed": 2, "firstFailure": "IMG_2231.raw: permission denied"},
                        {"runId": "r1", "state": "failed", "startedAt": "2026-11-16T02:30:00Z", "copied": 0, "bytes": 0, "skipped": 0, "failed": 1, "firstFailure": "Connection refused"}
                     ]},
                    {"id": "t2", "name": "Monthly Invoices", "mode": "move", "source": {"kind": "share", "name": "Scans", "path": "/invoices"}, "target": {"kind": "connection", "name": "Accountant Drop", "path": "/"}, "options": {}, "schedule": {"kind": "cron", "expression": "0 6 1 * *"}, "owner": "sam", "nextRun": "2026-12-01T06:00:00Z", "runs": [], "editedInFlowBuilder": true},
                    {"id": "t3", "name": "Pull Camera Uploads", "mode": "copy", "source": {"kind": "connection", "name": "Nextcloud", "path": "/Camera"}, "target": {"kind": "share", "name": "Media", "path": "/inbox"}, "options": {}, "schedule": {"kind": "manual"}, "owner": "kyle", "runs": []}
                ])
            },
        },
    ],
    web: "/#File%20Connections",
    live: "api:/file-connections",
    hint: "Test connects as you · Run Now queues a Transfer Job as you; follow it in Executions · adding and editing connections and jobs, browsing files and dry runs stay in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn describes_jobs() {
        let jobs = (FILE_CONNECTIONS.tabs[1].demo)();
        assert_eq!(schedule(&jobs[0]), "Daily At 02:30 Europe/London");
        assert_eq!(schedule(&jobs[1]), "Cron 0 6 1 * *");
        assert_eq!(schedule(&jobs[2]), "Only When Run");
        assert_eq!(end(&jobs[0]["target"]), "Offsite SFTP /photos");
        assert_eq!(address(&(FILE_CONNECTIONS.tabs[0].demo)()[0]), "backup.example.net:22/srv/wmi");
    }
}
