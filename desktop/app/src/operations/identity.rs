//! Identity & Access (mockup 30), for administrators: users, sign-in
//! providers, access reviews, role elevations and everyone's sessions.
//! Creating, suspending and editing accounts, providers, mappings and
//! reviews stay in the browser; provider secrets never reach the app (Core
//! sends only whether one is set).

use serde_json::{json, Value};

use super::catalog::{facts, first, list, n, role, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn user_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let mfa = v["mfa"].as_bool() == Some(true);
    vec![
        cell(s(v, "username").into_owned(), s(v, "email").into_owned(), 0),
        cell(role(&s(v, "role")), s(v, "roleSource").into_owned(), 0),
        tag_cell(&s(v, "status"), s(v, "statusReason").into_owned()),
        cell(if mfa { "Yes" } else { "No" }, "", if mfa { 0 } else { 2 }),
        cell(title_case(&first(v, &["kind"])), s(v, "owner").into_owned(), 0),
        cell(time(v, "lastSeen", now, "Never"), "", 0),
    ]
}

fn user_side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "username"),
        &[
            ("Email", s(v, "email").into_owned()),
            ("Role", role(&s(v, "role"))),
            ("Role From", s(v, "roleSource").into_owned()),
            ("Status", title_case(&s(v, "status"))),
            ("Second Factor", if v["mfa"].as_bool() == Some(true) { "Yes".into() } else { "No".into() }),
            ("Owner", s(v, "owner").into_owned()),
            ("Last Seen", time(v, "lastSeen", now, "Never")),
            ("Expires", time(v, "expiresAt", now, "")),
        ],
        "Suspending, changing the role and resetting factors happen in the browser.".into(),
    )
}

fn provider_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let error = s(v, "syncError");
    vec![
        cell(s(v, "name").into_owned(), s(v, "issuer").into_owned(), 0),
        cell(s(v, "kind").to_uppercase(), "", 0),
        tag_cell(if v["enabled"].as_bool() == Some(true) { "enabled" } else { "disabled" }, ""),
        if error.is_empty() { cell(time(v, "lastSync", now, "Never"), "", 0) } else { cell("Sync Failed", error.into_owned(), 3) },
        cell(list(v, "warnings").len().to_string(), "", if list(v, "warnings").is_empty() { 0 } else { 2 }),
    ]
}

fn provider_side(v: &Value, now: i64) -> Side {
    let warnings = list(v, "warnings")
        .iter()
        .map(|w| w.as_str().map(String::from).unwrap_or_else(|| first(w, &["message", "text"]).into_owned()))
        .collect::<Vec<_>>()
        .join(" ");
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Kind", s(v, "kind").to_uppercase()),
            ("Issuer", s(v, "issuer").into_owned()),
            ("Client", s(v, "clientId").into_owned()),
            ("Secret", if v["hasSecret"].as_bool() == Some(true) { "Set".into() } else { String::new() }),
            ("Last Sync", time(v, "lastSync", now, "Never")),
            ("Sync Error", s(v, "syncError").into_owned()),
        ],
        if warnings.is_empty() { "Check Connection signs nothing in; it checks that WeManageIt can reach the provider.".into() } else { warnings },
    );
    side.buttons = vec!["ia-check"];
    side
}

const PROVIDER_ACTS: &[Act] = &[Act {
    id: "ia-check",
    label: "Check Connection",
    primary: true,
    method: "POST",
    path: |v| with_id("/api/authentication/providers/{}/check", v, "id"),
    body: |_| None,
    confirm: None,
    done: "Connection checked.",
}];

fn review_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let total = n(v, "total");
    let decided = n(v, "decided");
    let closed = !s(v, "closedAt").is_empty();
    vec![
        cell(s(v, "name").into_owned(), s(v, "scope").into_owned(), 0),
        cell(format!("{decided} of {total}"), if n(v, "revoked") > 0 { format!("{} to revoke", n(v, "revoked")) } else { String::new() }, 0),
        tag_cell(
            if closed {
                "closed"
            } else if decided < total {
                "open"
            } else {
                "ready"
            },
            "",
        ),
        cell(time(v, "dueAt", now, "—"), "", 0),
        cell(time(v, "createdAt", now, "—"), format!("by {}", s(v, "createdBy")), 0),
    ]
}

fn review_side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "name"),
        &[
            ("Scope", s(v, "scope").into_owned()),
            ("Decided", format!("{} of {}", n(v, "decided"), n(v, "total"))),
            ("To Revoke", n(v, "revoked").to_string()),
            ("Due", time(v, "dueAt", now, "")),
            ("Closed", time(v, "closedAt", now, "")),
        ],
        "Deciding each person and closing the review happen in the browser; closing suspends everyone marked revoke.".into(),
    )
}

fn elevation_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let approvals = list(v, "approvals").len();
    let state = s(v, "state");
    let sub = match state.as_ref() {
        "requested" | "pending" => format!("{approvals} of {} approvals", n(v, "requiredApprovals").max(1)),
        "active" => format!("until {}", time(v, "expiresAt", now, "—")),
        _ => String::new(),
    };
    vec![
        cell(s(v, "username").into_owned(), format!("from {}", role(&s(v, "baseRole"))), 0),
        cell(role(&s(v, "role")), "", 0),
        cell(s(v, "justification").into_owned(), "", 0),
        cell(format!("{} min", n(v, "minutes")), "", 0),
        tag_cell(if state == "pending" { "requested" } else { &state }, sub),
        cell(time(v, "requestedAt", now, "—"), "", 0),
    ]
}

fn waiting(v: &Value) -> bool {
    matches!(s(v, "state").as_ref(), "requested" | "pending")
}

fn elevation_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &format!("{} → {}", s(v, "username"), role(&s(v, "role"))),
        &[
            ("Base Role", role(&s(v, "baseRole"))),
            ("Why", s(v, "justification").into_owned()),
            ("For", format!("{} min", n(v, "minutes"))),
            ("Approvals", format!("{} of {}", list(v, "approvals").len(), n(v, "requiredApprovals").max(1))),
            ("Requested", time(v, "requestedAt", now, "")),
            ("Active Since", time(v, "activatedAt", now, "")),
            ("Ends", time(v, "expiresAt", now, "")),
        ],
        "Deciding asks you to confirm it's you. Nobody decides their own request.".into(),
    );
    if waiting(v) {
        side.buttons = vec!["ia-deny", "ia-approve"];
    }
    side
}

const ELEVATION_ACTS: &[Act] = &[
    Act {
        id: "ia-approve",
        label: "Approve",
        primary: true,
        method: "POST",
        path: |v| waiting(v).then(|| with_id("/api/authentication/elevations/{}/decision", v, "id")).flatten(),
        body: |_| Some(json!({"approve": true, "note": ""})),
        confirm: None,
        done: "Elevation approved.",
    },
    Act {
        id: "ia-deny",
        label: "Deny",
        primary: false,
        method: "POST",
        path: |v| waiting(v).then(|| with_id("/api/authentication/elevations/{}/decision", v, "id")).flatten(),
        body: |_| Some(json!({"approve": false, "note": ""})),
        confirm: Some("Deny this elevation?"),
        done: "Elevation denied.",
    },
];

fn session_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "username").into_owned(), if v["current"].as_bool() == Some(true) { "This session" } else { "" }, 0),
        cell(super::account::device(v), "", 0),
        cell(or_dash(&s(v, "address")).to_string(), "", 0),
        cell(title_case(&s(v, "method")), "", 0),
        cell(time(v, "lastSeen", now, "—"), "", 0),
    ]
}

fn session_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &format!("{} · {}", s(v, "username"), super::account::device(v)),
        &[
            ("Address", s(v, "address").into_owned()),
            ("Signed In", time(v, "createdAt", now, "")),
            ("Last Seen", time(v, "lastSeen", now, "")),
            ("Expires", time(v, "expiresAt", now, "")),
        ],
        "Ending a session signs that person out on that device; it asks you to confirm it's you.".into(),
    );
    if v["current"].as_bool() != Some(true) {
        side.buttons = vec!["ia-end"];
    }
    side
}

const SESSION_ACTS: &[Act] = &[Act {
    id: "ia-end",
    label: "End Session…",
    primary: true,
    method: "DELETE",
    path: |v| (v["current"].as_bool() != Some(true)).then(|| with_id("/api/authentication/sessions/{}", v, "id")).flatten(),
    body: |_| None,
    confirm: Some("End this session?"),
    done: "Session ended.",
}];

pub static IDENTITY: Spec = Spec {
    slug: "identity",
    crumb: "Security & Access › Identity & Access",
    title: "Identity & Access",
    description: "Who can sign in and how, what each person can do and why, and how provider groups map to access.",
    tab_names: &["Users", "Providers", "Access Reviews", "Elevations", "Sessions"],
    tabs: &[
        Tab {
            path: "/api/authentication/users",
            query: &[],
            items: Items::Auto,
            admin: true,
            columns: &[("Person", 240.0), ("Role", 150.0), ("Status", 120.0), ("MFA", 70.0), ("Kind", 130.0), ("Last Seen", 140.0)],
            cells: user_cells,
            side: user_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No users.",
            body: None,
            chart: None,
            demo: || json!([{"id": "u1", "username": "kyle", "email": "kyle@example.com", "role": "admin", "status": "active", "mfa": true, "kind": "person", "lastSeen": "2026-11-18T09:00:00Z"}]),
        },
        Tab {
            path: "/api/authentication/providers",
            query: &[],
            items: Items::Auto,
            admin: true,
            columns: &[("Provider", 300.0), ("Kind", 90.0), ("State", 110.0), ("Last Sync", 160.0), ("Warnings", 100.0)],
            cells: provider_cells,
            side: provider_side,
            detail: None,
            stats: None,
            toolbar: &["ia-check"],
            acts: PROVIDER_ACTS,
            empty: "No sign-in providers. Add one in the browser.",
            body: None,
            chart: None,
            demo: || json!([{"id": "p1", "name": "Authentik", "kind": "oidc", "issuer": "https://auth.example.com/application/o/wmi/", "clientId": "wmi", "clientSecret": "s3cret", "hasSecret": true, "enabled": true, "lastSync": "2026-11-18T06:00:00Z"}]),
        },
        Tab {
            path: "/api/authentication/reviews",
            query: &[],
            items: Items::Auto,
            admin: true,
            columns: &[("Review", 280.0), ("Decided", 140.0), ("State", 110.0), ("Due", 140.0), ("Created", 160.0)],
            cells: review_cells,
            side: review_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No access reviews. Start one in the browser.",
            body: None,
            chart: None,
            demo: || json!([{"id": "r1", "name": "Q4 administrators", "scope": "Administrators", "createdBy": "kyle", "createdAt": "2026-11-01T09:00:00Z", "dueAt": "2026-11-30T00:00:00Z", "total": 4, "decided": 3, "revoked": 1}]),
        },
        Tab {
            path: "/api/authentication/elevations",
            query: &[],
            items: Items::Auto,
            admin: true,
            columns: &[("Person", 160.0), ("Role", 130.0), ("Why", 260.0), ("For", 80.0), ("State", 150.0), ("Requested", 140.0)],
            cells: elevation_cells,
            side: elevation_side,
            detail: None,
            stats: None,
            toolbar: &["ia-deny", "ia-approve"],
            acts: ELEVATION_ACTS,
            empty: "No elevation requests.",
            body: None,
            chart: None,
            demo: demo_elevations,
        },
        Tab {
            path: "/api/authentication/sessions",
            query: &[],
            items: Items::Auto,
            admin: true,
            columns: &[("Person", 180.0), ("Device", 240.0), ("Address", 140.0), ("Method", 120.0), ("Last Seen", 140.0)],
            cells: session_cells,
            side: session_side,
            detail: None,
            stats: None,
            toolbar: &["ia-end"],
            acts: SESSION_ACTS,
            empty: "No sessions.",
            body: None,
            chart: None,
            demo: || json!([{"id": "s9", "username": "alex", "userAgent": "Mozilla/5.0 (X11; Linux x86_64) Chrome/131.0", "address": "10.0.0.31", "method": "oidc", "lastSeen": "2026-11-18T09:30:00Z"}]),
        },
    ],
    web: "/#Identity%20%26%20access",
    live: "",
    hint: "Users · Providers: Check Connection · Access Reviews · Elevations: Approve, Deny · Sessions: End Session… · creating, suspending and editing accounts, providers and mappings stay in the browser",
};

fn demo_elevations() -> Value {
    let ago = |mins: i64| super::oncall::stamp(super::now() - mins * 60);
    json!([
        {"id": "e1", "username": "alex", "baseRole": "operator", "role": "admin", "justification": "Rotate the GitLab runner token", "minutes": 60, "state": "requested",
         "requiredApprovals": 1, "approvals": [], "requestedAt": ago(20)},
        {"id": "e2", "username": "sam", "baseRole": "viewer", "role": "operator", "justification": "Incident 412 follow-up", "minutes": 120, "state": "active",
         "requiredApprovals": 1, "approvals": [{"by": "kyle"}], "requestedAt": ago(90), "activatedAt": ago(80), "expiresAt": ago(-40)},
        {"id": "e3", "username": "kim", "baseRole": "operator", "role": "admin", "justification": "Provider migration", "minutes": 30, "state": "ended", "requestedAt": ago(1100)}
    ])
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn elevations_and_providers() {
        let e = demo_elevations();
        assert!((ELEVATION_ACTS[0].path)(&e[0]).is_some());
        assert!((ELEVATION_ACTS[0].path)(&e[1]).is_none());
        assert_eq!(elevation_cells(&e[0], super::super::now())[4].sub.as_str(), "0 of 1 approvals");
        let mut p = (IDENTITY.tabs[1].demo)();
        super::super::catalog::scrub(&mut p);
        assert!(!p.to_string().contains("s3cret"));
        assert_eq!(provider_side(&p[0], 0).rows.len(), 5);
    }
}
