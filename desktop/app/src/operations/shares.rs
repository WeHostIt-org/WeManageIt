//! Shares (File Sharing): folders, mounts, volumes and remote folders
//! shared over SMB, NFS, SFTP, WebDAV, FTPS and the File Share page. A
//! share's side pane lists who has access and its public links, each with
//! Revoke. Archive stops all access at once (grants are kept for a
//! restore, files are untouched). Creating and editing shares, grants and
//! links, browsing files and the activity log stay in the browser.

use serde_json::{json, Value};

use super::catalog::{list, n, s, side_pick, stat, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{bytes, cell, or_dash, row, title_case};
use crate::{Stat, TableCell, TableRow};

fn source(v: &Value) -> String {
    match s(v, "source").as_ref() {
        "volume" => format!("Volume {}", s(v, "volume")),
        "remote" => format!("{} {}", s(v, "connection"), s(v, "path")),
        _ => s(v, "path").into_owned(),
    }
}

fn place(v: &Value) -> String {
    match s(v, "source").as_ref() {
        "remote" => "Remote location".into(),
        "mount" => format!("Disk or mount on {}", s(v, "server")),
        "volume" => format!("Docker volume on {}", s(v, "server")),
        _ => format!("Folder on {}", s(v, "server")),
    }
}

fn usage(v: &Value) -> String {
    let (used, quota) = (n(v, "usedBytes"), n(v, "quotaBytes"));
    if quota > 0 {
        format!("{} of {}", bytes(used), bytes(quota))
    } else {
        bytes(used)
    }
}

fn protocols(v: &Value) -> String {
    list(v, "protocols").iter().filter_map(Value::as_str).map(protocol).collect::<Vec<_>>().join(", ")
}

/// A protocol's name as the web app writes it.
pub fn protocol(p: &str) -> String {
    match p {
        "smb" | "nfs" | "sftp" | "scp" | "ftps" | "ftp" => p.to_uppercase(),
        "webdav" => "WebDAV".into(),
        "web" => "Web".into(),
        other => title_case(other),
    }
}

fn state(v: &Value) -> TableCell {
    if v["mountChanged"].as_bool() == Some(true) {
        let mut c = tag_cell("Mount Changed", "");
        c.tone = 2;
        return c;
    }
    let mut c = tag_cell(&s(v, "state"), if v["readOnly"].as_bool() == Some(true) { "Read-only" } else { "" });
    if s(v, "state") == "archived" {
        c.tone = 0;
    }
    c
}

/// A count, or the length once the list itself is loaded.
fn count(v: &Value, key: &str) -> i64 {
    v[key].as_array().map_or_else(|| n(v, key), |a| a.len() as i64)
}

fn cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), s(v, "slug").into_owned(), 0),
        cell(source(v), place(v), 0),
        cell(or_dash(&protocols(v)).to_string(), "", 0),
        cell(usage(v), "", 0),
        cell(count(v, "grants").to_string(), "", 0),
        cell(count(v, "links").to_string(), "", 0),
        state(v),
    ]
}

/// Grants, then links: the side pane's rows, in the order its buttons use.
fn entries(v: &Value) -> Vec<(&'static str, Value)> {
    let grants = list(v, "grants").iter().map(|g| ("fs-revoke-grant", g.clone()));
    let links = list(v, "links").iter().map(|l| ("fs-revoke-link", l.clone()));
    grants.chain(links).collect()
}

fn level(l: &str) -> String {
    match l {
        "upload" => "Upload Only".into(),
        "write" => "Read And Write".into(),
        other => title_case(other),
    }
}

fn entry_row(act: &str, e: &Value, now: i64) -> TableRow {
    let grant = act == "fs-revoke-grant";
    let (who, sub, what) = if grant {
        (s(e, "name").into_owned(), s(e, "detail").into_owned(), level(&s(e, "level")))
    } else {
        let label = s(e, "label");
        let name = if label.is_empty() { format!("Link …{}", s(e, "hint")) } else { label.into_owned() };
        let kind = if s(e, "kind") == "dropbox" { "Drop Box" } else { "Files" };
        (name, format!("{kind} {}", s(e, "path")), title_case(&s(e, "state")))
    };
    let live = grant || s(e, "state") == "active";
    TableRow {
        button: if live { "Revoke…".into() } else { "".into() },
        ..row(
            act,
            vec![cell(if grant { "Grant" } else { "Link" }, "", 0), cell(who, sub, 0), cell(what, "", 0), cell(time(e, "expiresAt", now, "Never"), "", 0)],
        )
    }
}

fn side(v: &Value, now: i64) -> Side {
    let loaded = v.get("grants").is_some_and(Value::is_array) || v.get("links").is_some_and(Value::is_array);
    let rows = if loaded { entries(v).iter().map(|(a, e)| entry_row(a, e, now)).collect() } else { vec![] };
    let archived = s(v, "state") == "archived";
    let mut text = vec![place(v), source(v)];
    if !protocols(v).is_empty() {
        text.push(format!("Over {}", protocols(v)));
    }
    text.push(format!("Used {}", usage(v)));
    if let Some(why) = v["writesUnavailable"].as_str().filter(|w| !w.is_empty()) {
        text.push(format!("Every grant is capped at Read: {why}"));
    }
    if v["mountChanged"].as_bool() == Some(true) {
        text.push("The disk at its path changed, so access is stopped until you confirm the mount.".into());
    }
    let mut buttons = vec!["fs-usage"];
    if v["mountChanged"].as_bool() == Some(true) {
        buttons.push("fs-mount");
    }
    buttons.push(if archived { "fs-restore" } else { "fs-archive" });
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("", 50.0), ("Who or What", 160.0), ("Level", 120.0), ("Expires", 100.0)],
        rows,
        empty: if loaded { "Nobody has access and there are no links.".into() } else { "Loading grants and links…".into() },
        text: text.join(" · "),
        buttons,
    }
}

fn share_id(v: &Value) -> String {
    s(v, "id").into_owned()
}

fn revoke_grant(v: &Value) -> Option<String> {
    let (act, g) = side_pick(v, entries(v))?;
    (act == "fs-revoke-grant").then(|| format!("/api/file-shares/{}/grants/{}", share_id(v), s(&g, "id")))
}

fn revoke_link(v: &Value) -> Option<String> {
    let (act, l) = side_pick(v, entries(v))?;
    (act == "fs-revoke-link" && s(&l, "state") == "active").then(|| format!("/api/file-shares/{}/links/{}/revoke", share_id(v), s(&l, "id")))
}

const ACTS: &[Act] = &[
    Act {
        id: "fs-archive",
        label: "Archive…",
        primary: false,
        method: "POST",
        path: |v| if s(v, "state") == "archived" { None } else { with_id("/api/file-shares/{}/archive", v, "id") },
        body: |_| None,
        confirm: Some(
            "Archive this share? Every kind of access stops at once and its links are revoked; grants are kept for a restore and files are left untouched.",
        ),
        done: "Share archived.",
    },
    Act {
        id: "fs-restore",
        label: "Restore",
        primary: true,
        method: "POST",
        path: |v| if s(v, "state") == "archived" { with_id("/api/file-shares/{}/restore", v, "id") } else { None },
        body: |_| None,
        confirm: None,
        done: "Share restored with its grants.",
    },
    Act {
        id: "fs-mount",
        label: "Confirm Mount…",
        primary: true,
        method: "POST",
        path: |v| if v["mountChanged"].as_bool() == Some(true) { with_id("/api/file-shares/{}/confirm-mount", v, "id") } else { None },
        body: |_| None,
        confirm: Some("Accept the disk now mounted at this share's path, so access resumes?"),
        done: "Mount confirmed; access resumes.",
    },
    Act {
        id: "fs-usage",
        label: "Measure Usage",
        primary: false,
        method: "POST",
        path: |v| with_id("/api/file-shares/{}/usage", v, "id"),
        body: |_| None,
        confirm: None,
        done: "Usage measured.",
    },
    Act {
        id: "fs-revoke-grant",
        label: "Revoke…",
        primary: false,
        method: "DELETE",
        path: revoke_grant,
        body: |_| None,
        confirm: Some("Revoke this grant? It applies to open sessions at once."),
        done: "Grant revoked.",
    },
    Act {
        id: "fs-revoke-link",
        label: "Revoke…",
        primary: false,
        method: "POST",
        path: revoke_link,
        body: |_| None,
        confirm: Some("Revoke this link? It stops working at once."),
        done: "Link revoked.",
    },
];

fn totals(items: &[Value]) -> Vec<Stat> {
    let sum = |k: &str| items.iter().map(|v| count(v, k)).sum::<i64>();
    let changed = items.iter().filter(|v| v["mountChanged"].as_bool() == Some(true)).count();
    vec![
        stat("Shares", items.len(), "", 0),
        stat("Grants", sum("grants"), "", 0),
        stat("Links", sum("links"), "", 0),
        stat("Mount Changed", changed, if changed > 0 { "Access stopped until confirmed" } else { "" }, if changed > 0 { 2 } else { 0 }),
    ]
}

const COLUMNS: &[(&str, f32)] =
    &[("Share", 160.0), ("Source", 200.0), ("Protocols", 140.0), ("Usage", 160.0), ("Grants", 70.0), ("Links", 60.0), ("State", 130.0)];
const DETAIL: &str = "grants=/api/file-shares/{id}/grants + links=/api/file-shares/{id}/links";

fn demo() -> Value {
    json!([
        {"id": "f1", "name": "Media", "slug": "media", "source": "folder", "server": "nas-01", "path": "/srv/media", "protocols": ["smb", "nfs", "web"], "usedBytes": 812_000_000_000i64, "quotaBytes": 2_000_000_000_000i64, "grants": 3, "links": 1, "state": "active", "writable": true},
        {"id": "f2", "name": "Scans", "slug": "scans", "source": "mount", "server": "office-01", "path": "/mnt/scans", "protocols": ["smb", "sftp"], "usedBytes": 41_000_000_000i64, "quotaBytes": 0, "grants": 2, "links": 0, "state": "active", "mountChanged": true},
        {"id": "f3", "name": "Site Backups", "slug": "site-backups", "source": "remote", "connection": "Offsite SFTP", "path": "/backups", "protocols": ["web"], "usedBytes": 0, "quotaBytes": 0, "grants": 1, "links": 2, "state": "active", "readOnly": true, "writesUnavailable": "The share is read-only"},
        {"id": "f4", "name": "Grafana Data", "slug": "grafana-data", "source": "volume", "volume": "grafana_data", "server": "web-01", "protocols": ["sftp"], "usedBytes": 120_000_000, "quotaBytes": 0, "grants": 1, "links": 0, "state": "active", "readOnly": true}
    ])
}

fn demo_side() -> Value {
    let mut d = demo();
    d[0]["grants"] = json!([
        {"id": "g1", "name": "Kyle Handy", "detail": "kyle", "kind": "person", "level": "manage", "expiresAt": null},
        {"id": "g2", "name": "Family", "detail": "4 members", "kind": "group", "level": "write", "expiresAt": null},
        {"id": "g3", "name": "Sam (Share User)", "detail": "sam", "kind": "share", "level": "read", "expiresAt": "2026-12-31T00:00:00Z"}
    ]);
    d[0]["links"] = json!([
        {"id": "l1", "label": "Holiday Photos", "kind": "files", "path": "/photos/2026", "hint": "k3Qz", "state": "active", "expiresAt": "2026-12-01T00:00:00Z"},
        {"id": "l2", "label": "", "kind": "dropbox", "path": "/inbox", "hint": "9xTb", "state": "revoked", "expiresAt": "2026-11-30T00:00:00Z"}
    ]);
    d
}

pub static SHARES: Spec = Spec {
    slug: "shares",
    crumb: "File Sharing › Shares",
    title: "Shares",
    description: "Folders, disks, volumes and remote folders shared with people, Share Users and links.",
    tab_names: &["Active", "Archived"],
    tabs: &[
        Tab {
            path: "/api/file-shares",
            query: &[("state", "active")],
            items: Items::Auto,
            admin: false,
            columns: COLUMNS,
            cells,
            side,
            detail: Some(DETAIL),
            stats: Some(totals),
            toolbar: &["fs-usage", "fs-archive"],
            acts: ACTS,
            empty: "No shares yet. Add one in the browser.",
            body: None,
            chart: None,
            demo: demo_side,
        },
        Tab {
            path: "/api/file-shares",
            query: &[("state", "archived")],
            items: Items::Auto,
            admin: false,
            columns: COLUMNS,
            cells,
            side,
            detail: Some(DETAIL),
            stats: None,
            toolbar: &["fs-restore"],
            acts: ACTS,
            empty: "No archived shares.",
            body: None,
            chart: None,
            demo: || json!([{"id": "f9", "name": "Old Projects", "slug": "old-projects", "source": "folder", "server": "nas-01", "path": "/srv/old", "protocols": ["smb"], "usedBytes": 3_400_000_000i64, "quotaBytes": 0, "grants": 2, "links": 0, "state": "archived"}]),
        },
    ],
    web: "/#Shares",
    live: "api:/file-shares",
    hint: "Choose a share for who has access and its links · Revoke… and Archive… ask once more · adding and editing shares, grants and links, browsing files and activity stay in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn revokes_the_row_pressed() {
        let mut v = demo_side()[0].clone();
        v["sideRow"] = json!(1);
        assert_eq!(revoke_grant(&v).as_deref(), Some("/api/file-shares/f1/grants/g2"));
        assert_eq!(revoke_link(&v), None);
        v["sideRow"] = json!(3);
        assert_eq!(revoke_link(&v).as_deref(), Some("/api/file-shares/f1/links/l1/revoke"));
        // A revoked link has no button and no path.
        v["sideRow"] = json!(4);
        assert_eq!(revoke_link(&v), None);
        let rows = side(&demo_side()[0], 0).rows;
        assert_eq!(rows.iter().map(|r| r.button.to_string()).collect::<Vec<_>>(), ["Revoke…", "Revoke…", "Revoke…", "Revoke…", ""]);
        assert_eq!(protocols(&v), "SMB, NFS, Web");
    }
}
