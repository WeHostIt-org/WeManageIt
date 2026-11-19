//! Automation workspaces: Workspace Home (the workspace's items and your
//! pending invitations, with Accept and Decline), Folders (with each
//! folder's permissions), Trash (with Restore) and Workspace Settings
//! (members, invitations, groups, the error handler and the encryption
//! key's status). Each reads the workspace chosen in the page header.
//! Moving and deleting items, permanent deletes, editing folders, groups,
//! roles and the error handler, and rotating or importing the key stay in
//! the browser.

use serde_json::{json, Value};

use super::catalog::{chosen_workspace, facts, joined, list, n, plural, s, tag_cell, time, urlencode, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, row, title_case};
use crate::{TableCell, TableRow};

/// A path in the chosen workspace for an item.
fn in_ws(template: &str, v: &Value) -> Option<String> {
    let ws = chosen_workspace();
    let id = s(v, "id");
    (!ws.is_empty() && !id.is_empty()).then(|| template.replace("{workspace}", &urlencode(&ws)).replace("{}", &urlencode(&id)))
}

fn names(v: &Value, key: &str) -> String {
    list(v, key).iter().map(|x| s(x, "username").into_owned()).collect::<Vec<_>>().join(", ")
}

// ---- Workspace Home ----------------------------------------------------------------

/// Items keyed by kind and id, so kinds sharing an id stay apart.
fn keyed(v: Value) -> Vec<Value> {
    let Value::Array(a) = v else { return vec![] };
    a.into_iter()
        .map(|mut x| {
            x["itemId"] = x["id"].clone();
            x["id"] = format!("{}/{}", s(&x, "kind"), s(&x, "id")).into();
            x
        })
        .collect()
}

fn item_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let last = &v["lastRun"];
    let run = if s(last, "state").is_empty() { cell("", "", 0) } else { tag_cell(&s(last, "state"), time(last, "at", now, "")) };
    vec![
        cell(s(v, "name").into_owned(), or_dash(&s(v, "description")).to_string(), 0),
        cell(title_case(&s(v, "kind")), "", 0),
        cell(or_dash(&s(v, "folder")).to_string(), joined(v, "tags"), 0),
        cell(time(v, "updatedAt", now, ""), s(v, "updatedBy").into_owned(), 0),
        run,
    ]
}

fn item_side(v: &Value, now: i64) -> Side {
    let last = &v["lastRun"];
    facts(
        &s(v, "name"),
        &[
            ("Kind", title_case(&s(v, "kind"))),
            ("About", s(v, "description").into_owned()),
            ("Detail", s(v, "detail").into_owned()),
            ("Folder", s(v, "folder").into_owned()),
            ("Tags", joined(v, "tags")),
            ("Updated", format!("{} by {}", time(v, "updatedAt", now, ""), or_dash(&s(v, "updatedBy")))),
            (
                "Last Run",
                if s(last, "state").is_empty() {
                    String::new()
                } else {
                    format!("{} {} by {}", title_case(&s(last, "state")), time(last, "at", now, ""), or_dash(&s(last, "actor")))
                },
            ),
        ],
        "Open it on its own page to run or edit it. Moving and deleting are in the browser.".into(),
    )
}

fn invite_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "workspace").into_owned(), "", 0),
        cell(title_case(&s(v, "role")), "", 0),
        cell(or_dash(&s(v, "invitedBy")).to_string(), time(v, "createdAt", now, ""), 0),
        cell(time(v, "expiresAt", now, ""), "", 0),
    ]
}

fn invite_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "workspace"),
        &[
            ("Role", title_case(&s(v, "role"))),
            ("Invited By", s(v, "invitedBy").into_owned()),
            ("Invited", time(v, "createdAt", now, "")),
            ("Expires", time(v, "expiresAt", now, "")),
        ],
        "Accept to join the workspace with this role.".into(),
    );
    side.buttons = vec!["iv-accept", "iv-decline"];
    side
}

const HOME_ACTS: &[Act] = &[
    Act {
        id: "iv-accept",
        label: "Accept",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/invitations/{}/accept", v, "id"),
        body: |_| None,
        confirm: None,
        done: "Invitation accepted.",
    },
    Act {
        id: "iv-decline",
        label: "Decline",
        primary: false,
        method: "POST",
        path: |v| with_id("/api/invitations/{}/decline", v, "id"),
        body: |_| None,
        confirm: Some("Press Decline again to turn the invitation down."),
        done: "Invitation declined.",
    },
];

pub static WORKSPACE_HOME: Spec = Spec {
    slug: "workspace",
    crumb: "Automation › Workspace",
    title: "Workspace Home",
    description: "Everything in the chosen Automation workspace, and invitations waiting for you.",
    tab_names: &["All Items", "Invitations"],
    tabs: &[
        Tab {
            path: "/api/workspaces/{workspace}/items",
            query: &[],
            items: Items::With(keyed),
            admin: false,
            columns: &[("Item", 280.0), ("Kind", 110.0), ("Folder", 140.0), ("Updated", 140.0), ("Last Run", 130.0)],
            cells: item_cells,
            side: item_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "This workspace has nothing in it yet.",
            body: None,
            chart: None,
            demo: || {
                Value::Array(keyed(
                    json!([{"kind": "procedure", "id": "p1", "name": "Nightly backup", "description": "Dumps databases to S3", "folder": "Backups", "tags": ["nightly"], "updatedAt": "2026-11-18T10:00:00Z", "updatedBy": "kyle", "lastRun": {"state": "succeeded", "actor": "schedule", "at": "2026-11-19T02:00:00Z"}}, {"kind": "flow", "id": "f1", "name": "Triage alerts", "folder": "", "updatedAt": "2026-11-12T10:00:00Z", "updatedBy": "kim"}]),
                ))
            },
        },
        Tab {
            path: "/api/invitations",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Workspace", 220.0), ("Role", 110.0), ("Invited By", 170.0), ("Expires", 140.0)],
            cells: invite_cells,
            side: invite_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: HOME_ACTS,
            empty: "No invitations waiting for you.",
            body: None,
            chart: None,
            demo: || json!([{"id": "inv1", "workspace": "Media", "role": "editor", "invitedBy": "kim", "createdAt": "2026-11-18T10:00:00Z", "expiresAt": "2026-11-25T10:00:00Z"}]),
        },
    ],
    web: "/#Workspace%20home",
    live: "",
    hint: "Choose the workspace in the page header · moving and deleting items are in the browser",
};

// ---- Folders ----------------------------------------------------------------------

fn folder_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let mut access = tag_cell(if v["restricted"].as_bool() == Some(true) { "Restricted" } else { "Open" }, "");
    access.tone = if v["restricted"].as_bool() == Some(true) { 2 } else { 0 };
    vec![
        cell(s(v, "name").into_owned(), or_dash(&s(v, "description")).to_string(), 0),
        cell(n(v, "items").to_string(), "", 0),
        cell(or_dash(&names(v, "owners")).to_string(), "", 0),
        access,
        cell(time(v, "createdAt", now, ""), s(v, "createdBy").into_owned(), 0),
    ]
}

fn grant_row(g: &Value) -> TableRow {
    row("", vec![cell(or_dash(&s(g, "principalName")).to_string(), s(g, "createdBy").into_owned(), 0), cell(title_case(&s(g, "level")), "", 0)])
}

fn folder_side(v: &Value, _now: i64) -> Side {
    let loaded = v.get("grants").is_some();
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Who", 220.0), ("Role", 140.0)],
        rows: list(v, "grants").iter().map(grant_row).collect(),
        empty: if loaded { "No extra permissions; workspace roles apply.".into() } else { "Loading permissions…".into() },
        text: format!(
            "{} · Owners: {}. Editing folders and permissions is in the browser.",
            plural(n(v, "items") as usize, "item"),
            or_dash(&names(v, "owners"))
        ),
        buttons: vec![],
    }
}

pub static FOLDERS: Spec = Spec {
    slug: "folders",
    crumb: "Automation › Folders",
    title: "Folders",
    description: "Folders in the chosen workspace, their owners and who else may use them.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/workspaces/{workspace}/folders",
        query: &[],
        items: Items::Auto,
        admin: false,
        columns: &[("Folder", 260.0), ("Items", 70.0), ("Owners", 180.0), ("Access", 110.0), ("Created", 140.0)],
        cells: folder_cells,
        side: folder_side,
        detail: Some("grants=/api/workspaces/{workspace}/permissions?target={id}"),
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No folders in this workspace.",
        body: None,
        chart: None,
        demo: || json!([{"id": "fo1", "name": "Backups", "description": "Backup jobs", "owners": [{"username": "kyle"}], "restricted": true, "items": 4, "createdAt": "2026-09-01T10:00:00Z", "createdBy": "kyle", "grants": [{"principalName": "kim", "level": "run", "createdBy": "kyle"}]}]),
    }],
    web: "/#Folders",
    live: "",
    hint: "Choose the workspace in the page header · creating, editing and deleting folders and permissions are in the browser",
};

// ---- Trash ------------------------------------------------------------------------

fn trash_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), title_case(&s(v, "kind")), 0),
        cell(or_dash(&s(v, "folder")).to_string(), "", 0),
        cell(time(v, "deletedAt", now, ""), s(v, "deletedBy").into_owned(), 0),
        cell(time(v, "purgeAt", now, ""), "", 0),
    ]
}

fn trash_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Kind", title_case(&s(v, "kind"))),
            ("Folder", s(v, "folder").into_owned()),
            ("Deleted", format!("{} by {}", time(v, "deletedAt", now, ""), or_dash(&s(v, "deletedBy")))),
            ("Removed For Good", time(v, "purgeAt", now, "")),
        ],
        "Restore puts it back where it was.".into(),
    );
    side.buttons = vec!["tr-restore"];
    side
}

const TRASH_ACTS: &[Act] = &[Act {
    id: "tr-restore",
    label: "Restore",
    primary: true,
    method: "POST",
    path: |v| in_ws("/api/workspaces/{workspace}/trash/{}/restore", v),
    body: |_| None,
    confirm: None,
    done: "Restored.",
}];

pub static TRASH: Spec = Spec {
    slug: "trash",
    crumb: "Automation › Trash",
    title: "Trash",
    description: "Deleted items in the chosen workspace, until they are removed for good.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/workspaces/{workspace}/trash",
        query: &[],
        items: Items::Auto,
        admin: false,
        columns: &[("Item", 280.0), ("Folder", 150.0), ("Deleted", 170.0), ("Removed For Good", 150.0)],
        cells: trash_cells,
        side: trash_side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: TRASH_ACTS,
        empty: "The trash is empty.",
        body: None,
        chart: None,
        demo: || json!([{"id": "t1", "kind": "script", "itemId": "s9", "name": "old-cleanup.sh", "folder": "Maintenance", "deletedBy": "kim", "deletedAt": "2026-11-15T10:00:00Z", "purgeAt": "2026-12-15T10:00:00Z"}]),
    }],
    web: "/#Trash",
    live: "",
    hint: "Choose the workspace in the page header · the desktop app only restores; removing for good is in the browser",
};

// ---- Workspace Settings -------------------------------------------------------------

fn member_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "username").into_owned(), "", 0),
        cell(title_case(&s(v, "role")), "", 0),
        cell(or_dash(&s(v, "addedBy")).to_string(), time(v, "addedAt", now, ""), 0),
    ]
}

fn member_side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "username"),
        &[("Role", title_case(&s(v, "role"))), ("Added By", s(v, "addedBy").into_owned()), ("Added", time(v, "addedAt", now, ""))],
        "Roles are changed and members removed in the browser.".into(),
    )
}

/// Pending invitations, marked so they get their own act.
fn invitations(v: Value) -> Vec<Value> {
    list(&v, "invitations").to_vec()
}

fn pending_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![cell(s(v, "username").into_owned(), "", 0), cell(title_case(&s(v, "role")), "", 0), cell(time(v, "expiresAt", now, ""), "", 0)]
}

fn pending_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "username"),
        &[("Role", title_case(&s(v, "role"))), ("Expires", time(v, "expiresAt", now, ""))],
        "Revoke withdraws the invitation before it is accepted.".into(),
    );
    side.buttons = vec!["ws-revoke"];
    side
}

fn group_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), or_dash(&s(v, "description")).to_string(), 0),
        cell(plural(list(v, "members").len(), "member"), or_dash(&names(v, "members")).to_string(), 0),
    ]
}

fn group_side(v: &Value, _now: i64) -> Side {
    facts(&s(v, "name"), &[("About", s(v, "description").into_owned()), ("Members", names(v, "members"))], "Groups are edited in the browser.".into())
}

/// The error handler's recent catches, with the handler itself on top.
fn caught(v: Value) -> Vec<Value> {
    list(&v, "recent")
        .iter()
        .enumerate()
        .map(|(i, r)| {
            let mut r = r.clone();
            r["id"] = format!("{i}-{}", s(&r, "jobId")).into();
            r
        })
        .collect()
}

fn caught_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(time(v, "at", now, ""), "", 0),
        cell(s(v, "item").into_owned(), title_case(&s(v, "kind")), 0),
        cell(or_dash(&s(v, "problem")).to_string(), "", 0),
        tag_cell(&s(v, "state"), ""),
    ]
}

fn caught_side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "item"),
        &[
            ("Kind", title_case(&s(v, "kind"))),
            ("Problem", s(v, "problem").into_owned()),
            ("Handler Run", title_case(&s(v, "state"))),
            ("When", time(v, "at", now, "")),
        ],
        "Setting the error handler is in the browser.".into(),
    )
}

const SETTINGS_ACTS: &[Act] = &[Act {
    id: "ws-revoke",
    label: "Revoke",
    primary: false,
    method: "DELETE",
    path: |v| in_ws("/api/workspaces/{workspace}/invitations/{}", v),
    body: |_| None,
    confirm: Some("Press Revoke again to withdraw this invitation."),
    done: "Invitation revoked.",
}];

pub static WORKSPACE_SETTINGS: Spec = Spec {
    slug: "workspace-settings",
    crumb: "Automation › Workspace Settings",
    title: "Workspace Settings",
    description: "Who is in the chosen workspace, its groups and invitations, and what its error handler caught.",
    tab_names: &["Members", "Invitations", "Groups", "Error Handler"],
    tabs: &[
        Tab {
            path: "/api/workspaces/{workspace}/members",
            query: &[],
            items: Items::At("/members"),
            admin: false,
            columns: &[("Member", 240.0), ("Role", 140.0), ("Added", 200.0)],
            cells: member_cells,
            side: member_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No members.",
            body: None,
            chart: None,
            demo: || json!([{"id": "u1", "userId": "u1", "username": "kyle", "role": "owner", "addedBy": "", "addedAt": "2026-08-01T10:00:00Z"}, {"id": "u2", "userId": "u2", "username": "kim", "role": "editor", "addedBy": "kyle", "addedAt": "2026-09-01T10:00:00Z"}]),
        },
        Tab {
            path: "/api/workspaces/{workspace}/members",
            query: &[],
            items: Items::With(invitations),
            admin: false,
            columns: &[("Invited", 240.0), ("Role", 140.0), ("Expires", 160.0)],
            cells: pending_cells,
            side: pending_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: SETTINGS_ACTS,
            empty: "No pending invitations.",
            body: None,
            chart: None,
            demo: || json!([{"id": "iv2", "username": "sam", "role": "viewer", "expiresAt": "2026-11-26T10:00:00Z"}]),
        },
        Tab {
            path: "/api/workspaces/{workspace}/groups",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Group", 260.0), ("Members", 300.0)],
            cells: group_cells,
            side: group_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No groups.",
            body: None,
            chart: None,
            demo: || json!([{"id": "g1", "name": "On-call", "description": "Night shift", "members": [{"username": "kim"}, {"username": "sam"}]}]),
        },
        Tab {
            path: "/api/workspaces/{workspace}/error-handler",
            query: &[],
            items: Items::With(caught),
            admin: false,
            columns: &[("When", 140.0), ("Failed Item", 220.0), ("Problem", 280.0), ("Handler Run", 120.0)],
            cells: caught_cells,
            side: caught_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "Nothing caught recently, or no error handler is set.",
            body: None,
            chart: None,
            demo: || {
                Value::Array(caught(
                    json!({"recent": [{"jobId": "j1", "kind": "procedure", "item": "Nightly backup", "state": "succeeded", "problem": "exit status 2", "at": "2026-11-19T02:05:00Z"}]}),
                ))
            },
        },
    ],
    web: "/#Workspace%20settings",
    live: "",
    hint: "Choose the workspace in the page header · roles, groups, the error handler and the encryption key are changed in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn keys_items_by_kind() {
        let k = keyed(json!([{"kind": "flow", "id": "1"}, {"kind": "script", "id": "1"}]));
        assert_eq!((s(&k[0], "id"), s(&k[1], "id")), ("flow/1".into(), "script/1".into()));
    }
}
