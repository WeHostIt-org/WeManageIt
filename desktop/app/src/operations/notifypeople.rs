//! My Notifications, Channels, Subscribers and Deliveries (Notifications):
//! your own preferences and contact methods with Mute and Test; the
//! Channels Core sends through, with Send Test; the people and audiences
//! routes send to, with Restore from the trash; and every delivery with
//! Retry Now. Destinations and contact details that hold secrets are never
//! shown. Editors stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, joined, list, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use super::oncall::stamp;
use crate::rows::{cell, or_dash, row, title_case};
use crate::TableCell;

fn yes(v: &Value, key: &str) -> bool {
    v[key].as_bool() == Some(true)
}

// ---- My notifications ----------------------------------------------------------------

/// The default row, then one per event type, each knowing whether you are muted.
fn preferences(v: Value) -> Vec<Value> {
    let muted = v["mutedUntil"].clone();
    let mut out = vec![];
    if v["default"].is_object() {
        let mut d = v["default"].clone();
        d["eventType"] = "Everything Else".into();
        out.push(d);
    }
    out.extend(list(&v, "types").iter().cloned());
    for (i, p) in out.iter_mut().enumerate() {
        p["id"] = i.to_string().into();
        p["mutedUntil"] = muted.clone();
    }
    out
}

fn pref_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "eventType").into_owned(), "", 0),
        cell(title_case(&s(v, "minLevel")), "", 0),
        cell(or_dash(&joined(v, "formats")).to_string(), "", 0),
        cell(
            match s(v, "digest").as_ref() {
                "" | "off" => "Off".to_string(),
                "daily" => "Daily".into(),
                d => format!("Every {d}"),
            },
            "",
            0,
        ),
    ]
}

fn muted(v: &Value, now: i64) -> bool {
    super::secs(&s(v, "mutedUntil")).is_some_and(|t| t > now)
}

fn pref_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "eventType"),
        &[
            ("At Least", title_case(&s(v, "minLevel"))),
            ("Sent As", joined(v, "formats")),
            ("Digest", s(v, "digest").into_owned()),
            ("Muted Until", if muted(v, now) { time(v, "mutedUntil", now, "") } else { String::new() }),
        ],
        "Preferences and quiet hours are changed in the browser. Mute holds everything back except routes you must receive.".into(),
    );
    side.buttons = if muted(v, now) { vec!["my-unmute"] } else { vec!["my-mute", "my-mute8"] };
    side
}

/// Contact methods without their fields (which may hold secrets).
fn methods(v: Value) -> Vec<Value> {
    let Value::Array(a) = v else { return vec![] };
    a.into_iter()
        .map(|mut m| {
            if let Some(o) = m.as_object_mut() {
                o.remove("fields");
            }
            m
        })
        .collect()
}

fn method_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let mut st = tag_cell(if yes(v, "verified") { "Verified" } else { "Not Verified" }, "");
    st.tone = if yes(v, "verified") { 1 } else { 2 };
    vec![
        cell(or_dash(&s(v, "label")).to_string(), title_case(&s(v, "kind")), 0),
        cell(s(v, "hint").into_owned(), "", 0),
        st,
        cell(time(v, "lastSentAt", now, "Never"), s(v, "lastResult").into_owned(), 0),
    ]
}

fn method_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "label"),
        &[
            ("Kind", title_case(&s(v, "kind"))),
            ("Sends To", s(v, "hint").into_owned()),
            ("Verified", time(v, "verifiedAt", now, "No")),
            ("Last Sent", time(v, "lastSentAt", now, "Never")),
            ("Last Result", s(v, "lastResult").into_owned()),
        ],
        "Send Test sends a test message; an unverified method gets a code, entered in the browser.".into(),
    );
    side.buttons = vec!["my-test"];
    side
}

pub static MY_NOTIFICATIONS: Spec = Spec {
    slug: "my-notifications",
    crumb: "Notifications › My Notifications",
    title: "My Notifications",
    description: "What reaches you, where, and when.",
    tab_names: &["Preferences", "Contact Methods"],
    tabs: &[
        Tab {
            path: "/api/me/notify/preferences",
            query: &[],
            items: Items::With(preferences),
            admin: false,
            columns: &[("Event Types", 240.0), ("At Least", 110.0), ("Sent As", 220.0), ("Digest", 120.0)],
            cells: pref_cells,
            side: pref_side,
            detail: None,
            stats: None,
            toolbar: &["my-mute", "my-unmute"],
            acts: ACTS,
            empty: "No preferences.",
            body: None,
            chart: None,
            demo: || {
                Value::Array(preferences(json!({
                    "default": {"minLevel": "warning", "formats": ["inbox", "push"], "digest": "off"},
                    "types": [{"eventType": "backup.*", "minLevel": "critical", "formats": ["inbox", "email"], "digest": "daily"}, {"eventType": "monitor.down", "minLevel": "warning", "formats": ["push", "sms"], "digest": "off"}],
                    "mutedUntil": null
                })))
            },
        },
        Tab {
            path: "/api/me/contact-methods",
            query: &[],
            items: Items::With(methods),
            admin: false,
            columns: &[("Method", 180.0), ("Sends To", 220.0), ("State", 120.0), ("Last Sent", 160.0)],
            cells: method_cells,
            side: method_side,
            detail: None,
            stats: None,
            toolbar: &["my-test"],
            acts: ACTS,
            empty: "No contact methods. Add one in the browser.",
            body: None,
            chart: None,
            demo: || json!([{"id": "m1", "kind": "email", "label": "Work Email", "hint": "k…@example.com", "verified": true, "verifiedAt": "2026-10-01T10:00:00Z", "lastSentAt": "2026-11-18T08:00:00Z", "lastResult": "Delivered"}, {"id": "m2", "kind": "sms", "label": "Phone", "hint": "+44 •••• ••12", "verified": false}]),
        },
    ],
    web: "/#My%20notifications",
    live: "api:/me/notify/preferences",
    hint: "Mute holds back everything except routes you must receive · preferences, quiet hours and contact methods are edited in the browser",
};

// ---- Channels -------------------------------------------------------------------------

fn channel_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let mut st = tag_cell(
        if !yes(v, "enabled") {
            "Paused"
        } else if s(v, "lastError").is_empty() {
            "Healthy"
        } else {
            "Failing"
        },
        "",
    );
    st.tone = if !yes(v, "enabled") {
        0
    } else if s(v, "lastError").is_empty() {
        1
    } else {
        3
    };
    let types = joined(v, "types");
    vec![
        cell(s(v, "name").into_owned(), title_case(&s(v, "kind")), 0),
        st,
        cell(
            if types.is_empty() { "All types".into() } else { types },
            if s(v, "minLevel").is_empty() { String::new() } else { format!("at least {}", s(v, "minLevel")) },
            0,
        ),
        cell(time(v, "lastSent", now, "Never"), s(v, "lastError").into_owned(), 0),
    ]
}

fn channel_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Kind", title_case(&s(v, "kind"))),
            ("Turned On", if yes(v, "enabled") { "Yes".into() } else { "No".into() }),
            ("Event Types", joined(v, "types")),
            ("At Least", title_case(&s(v, "minLevel"))),
            ("Sends Resolved", if yes(v, "sendResolved") { "Yes".into() } else { "No".into() }),
            ("Secrets Set", joined(v, "configured")),
            ("Last Sent", time(v, "lastSent", now, "Never")),
            ("Last Error", s(v, "lastError").into_owned()),
        ],
        "Where it sends and its secrets are never shown. Editing is in the browser.".into(),
    );
    side.buttons = vec!["ch-test"];
    side
}

pub static CHANNELS: Spec = Spec {
    slug: "channels",
    crumb: "Notifications › Channels",
    title: "Channels",
    description: "Shared destinations, such as chat, push, email and webhooks. Direct rules choose which alerts each one receives.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/alerters",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("Channel", 220.0), ("State", 110.0), ("Direct Rules", 220.0), ("Last Delivery", 220.0)],
        cells: channel_cells,
        side: channel_side,
        detail: None,
        stats: None,
        toolbar: &["ch-test"],
        acts: ACTS,
        empty: "No Channels yet. Add one in the browser.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "c1", "name": "Ops Discord", "kind": "discord", "enabled": true, "types": [], "minLevel": "warning", "sendResolved": true, "configured": ["url"], "lastSent": "2026-11-18T09:41:00Z"},
                {"id": "c2", "name": "Dev Slack", "kind": "slack", "enabled": true, "types": ["github.push"], "configured": ["token"], "lastSent": "2026-11-17T18:00:00Z", "lastError": "channel_not_found"},
                {"id": "c3", "name": "Old Email", "kind": "email", "enabled": false, "types": []}
            ])
        },
    }],
    web: "/#Channels",
    live: "api:/alerters",
    hint: "Administrators only · destinations and secrets are never shown · adding and editing Channels are in the browser",
};

// ---- Subscribers ---------------------------------------------------------------------------

fn person_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), s(v, "reference").into_owned(), 0),
        cell(title_case(&s(v, "kind")), "", 0),
        cell(or_dash(&s(v, "timezone")).to_string(), "", 0),
        if s(v, "deletedAt").is_empty() { cell(time(v, "updatedAt", now, ""), "", 0) } else { tag_cell("In Trash", time(v, "deletedAt", now, "")) },
    ]
}

fn person_side(v: &Value, now: i64) -> Side {
    let rows = list(v, "detail")
        .iter()
        .enumerate()
        .map(|(i, m)| {
            let mut st = tag_cell(if yes(m, "verified") { "Verified" } else { "Not Verified" }, "");
            st.tone = if yes(m, "verified") { 1 } else { 2 };
            row(
                &i.to_string(),
                vec![
                    cell(or_dash(&s(m, "label")).to_string(), title_case(&s(m, "kind")), 0),
                    cell(s(m, "hint").into_owned(), "", 0),
                    st,
                    cell(time(m, "lastSentAt", now, "Never"), "", 0),
                ],
            )
        })
        .collect();
    let gone = !s(v, "deletedAt").is_empty();
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Method", 120.0), ("Sends To", 140.0), ("State", 100.0), ("Last Sent", 90.0)],
        rows,
        empty: if v.get("detail").is_some() { "No contact methods.".into() } else { "Loading contact methods…".into() },
        text: if gone {
            "Restore brings them back with their contact methods.".into()
        } else {
            format!("{} · {} · editing and preferences are in the browser", title_case(&s(v, "kind")), or_dash(&s(v, "locale")))
        },
        buttons: if gone { vec!["sb-restore"] } else { vec![] },
    }
}

fn audience_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), s(v, "description").into_owned(), 0),
        cell(title_case(&s(v, "kind")), "", 0),
        cell(or_dash(&s(v, "follows")).to_string(), "", 0),
        cell(n(v, "reaches").to_string(), "", 0),
        if s(v, "deletedAt").is_empty() { cell("", "", 0) } else { tag_cell("In Trash", time(v, "deletedAt", now, "")) },
    ]
}

fn audience_side(v: &Value, _now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Kind", title_case(&s(v, "kind"))),
            ("Follows", s(v, "follows").into_owned()),
            ("Reaches Now", n(v, "reaches").to_string()),
            ("Members", list(v, "members").len().to_string()),
        ],
        "Audiences are edited in the browser.".into(),
    );
    if !s(v, "deletedAt").is_empty() {
        side.buttons = vec!["au-restore"];
    }
    side
}

const PEOPLE: &[(&str, f32)] = &[("Name", 240.0), ("Kind", 110.0), ("Time Zone", 160.0), ("Changed", 150.0)];
const AUDIENCES: &[(&str, f32)] = &[("Audience", 240.0), ("Kind", 100.0), ("Follows", 180.0), ("Reaches Now", 110.0), ("", 130.0)];

fn people_demo() -> Value {
    json!([
        {"id": "p1", "name": "Kyle Handy", "reference": "kyle", "kind": "user", "timezone": "Europe/London", "locale": "en-GB", "updatedAt": "2026-11-01T10:00:00Z",
         "detail": [{"id": "m1", "kind": "email", "label": "Work Email", "hint": "k…@example.com", "verified": true}, {"id": "m2", "kind": "push", "label": "Phone", "hint": "Pixel 8", "verified": true}]},
        {"id": "p2", "name": "Building Manager", "reference": "external", "kind": "external", "timezone": "Europe/London", "updatedAt": "2026-10-20T10:00:00Z"}
    ])
}

pub static SUBSCRIBERS: Spec = Spec {
    slug: "subscribers",
    crumb: "Notifications › Subscribers",
    title: "Subscribers",
    description: "People and outside contacts who receive notifications, with their audiences.",
    tab_names: &["People", "Audiences", "People In Trash", "Audiences In Trash"],
    tabs: &[
        Tab {
            path: "/api/notify/subscribers",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: PEOPLE,
            cells: person_cells,
            side: person_side,
            detail: Some("/api/notify/subscribers/{id}/contact-methods"),
            stats: None,
            toolbar: &[],
            acts: ACTS,
            empty: "No subscribers.",
            body: None,
            chart: None,
            demo: people_demo,
        },
        Tab {
            path: "/api/notify/audiences",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: AUDIENCES,
            cells: audience_cells,
            side: audience_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: ACTS,
            empty: "No audiences.",
            body: None,
            chart: None,
            demo: || json!([{"id": "a1", "name": "Admins", "description": "Everyone with the administrator role", "kind": "group", "follows": "Administrators", "reaches": 3, "members": []}, {"id": "a2", "name": "On Call Now", "kind": "oncall", "follows": "Homelab Primary", "reaches": 1}]),
        },
        Tab {
            path: "/api/notify/subscribers",
            query: &[("trash", "1")],
            items: Items::Auto,
            admin: false,
            columns: PEOPLE,
            cells: person_cells,
            side: person_side,
            detail: Some("/api/notify/subscribers/{id}/contact-methods"),
            stats: None,
            toolbar: &["sb-restore"],
            acts: ACTS,
            empty: "The trash is empty.",
            body: None,
            chart: None,
            demo: || json!([{"id": "p9", "name": "Former Contractor", "kind": "external", "deletedAt": "2026-11-05T10:00:00Z"}]),
        },
        Tab {
            path: "/api/notify/audiences",
            query: &[("trash", "1")],
            items: Items::Auto,
            admin: false,
            columns: AUDIENCES,
            cells: audience_cells,
            side: audience_side,
            detail: None,
            stats: None,
            toolbar: &["au-restore"],
            acts: ACTS,
            empty: "The trash is empty.",
            body: None,
            chart: None,
            demo: || json!([{"id": "a9", "name": "Night Shift", "kind": "list", "reaches": 0, "deletedAt": "2026-11-03T10:00:00Z"}]),
        },
    ],
    web: "/#Subscribers",
    live: "api:/notify/subscribers",
    hint: "Adding and editing people, audiences, contact methods and preferences are in the browser",
};

// ---- Deliveries ------------------------------------------------------------------------------

fn delivery_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let title = if s(v, "event") == "resolve" { format!("Resolved: {}", s(v, "alertTitle")) } else { s(v, "alertTitle").into_owned() };
    let st = s(v, "state");
    let mut c = tag_cell(&st, if st == "sent" { time(v, "sentAt", now, "") } else { time(v, "nextAttempt", now, "") });
    c.tone = match st.as_ref() {
        "sent" => 1,
        "failed" => 2,
        "exhausted" => 3,
        _ => 0,
    };
    vec![
        cell(title, s(v, "lastError").into_owned(), 0),
        cell(s(v, "alerter").into_owned(), "", 0),
        c,
        cell(format!("{} of {}", n(v, "attempts"), n(v, "maxAttempts")), "", 0),
        cell(time(v, "createdAt", now, ""), "", 0),
    ]
}

fn delivery_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "alertTitle"),
        &[
            ("Channel", s(v, "alerter").into_owned()),
            ("State", title_case(&s(v, "state"))),
            ("Attempts", format!("{} of {}", n(v, "attempts"), n(v, "maxAttempts"))),
            ("Next Attempt", time(v, "nextAttempt", now, "")),
            ("Sent", time(v, "sentAt", now, "")),
            ("Last Error", s(v, "lastError").into_owned()),
        ],
        String::new(),
    );
    if matches!(s(v, "state").as_ref(), "failed" | "exhausted") {
        side.buttons = vec!["dl-retry"];
    }
    side
}

const fn deliveries(state: &'static [(&'static str, &'static str)], empty: &'static str) -> Tab {
    Tab {
        path: "/api/alert-deliveries",
        query: state,
        items: Items::At("/deliveries"),
        admin: true,
        columns: &[("Message", 320.0), ("Channel", 150.0), ("State", 140.0), ("Attempts", 90.0), ("Created", 130.0)],
        cells: delivery_cells,
        side: delivery_side,
        detail: None,
        stats: None,
        toolbar: &["dl-retry"],
        acts: ACTS,
        empty,
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": 501, "alertTitle": "Backup failed: Photos", "alerter": "Dev Slack", "state": "failed", "attempts": 2, "maxAttempts": 5, "nextAttempt": "2026-11-18T10:05:00Z", "lastError": "channel_not_found", "createdAt": "2026-11-18T09:41:00Z"},
                {"id": 500, "alertTitle": "GitLab is down", "event": "open", "alerter": "Old Webhook", "state": "exhausted", "attempts": 5, "maxAttempts": 5, "lastError": "HTTP 410", "createdAt": "2026-11-18T07:00:00Z"},
                {"id": 499, "alertTitle": "GitLab is down", "event": "resolve", "alerter": "Ops Discord", "state": "sent", "attempts": 1, "maxAttempts": 5, "sentAt": "2026-11-18T09:20:00Z", "createdAt": "2026-11-18T09:20:00Z"}
            ])
        },
    }
}

pub static DELIVERIES: Spec = Spec {
    slug: "deliveries",
    crumb: "Notifications › Deliveries",
    title: "Deliveries",
    description: "Every message sent through a Channel, waiting, retrying or given up on, with its attempts.",
    tab_names: &["Not Sent Yet", "Retrying", "Given Up", "Sent"],
    tabs: &[
        deliveries(&[("state", "unsent")], "Everything has been sent."),
        deliveries(&[("state", "failed")], "Nothing is retrying."),
        deliveries(&[("state", "exhausted")], "Nothing was given up."),
        deliveries(&[("state", "sent")], "Nothing sent yet."),
    ],
    web: "/#Deliveries",
    live: "api:/alert-deliveries",
    hint: "Administrators only · the latest 200 · Retry Now sends a retrying or given-up message again",
};

// ---- Acts ------------------------------------------------------------------------------------

fn mute_for(secs: i64) -> Option<Value> {
    Some(json!({"until": stamp(super::now() + secs)}))
}

const ACTS: &[Act] = &[
    Act {
        id: "my-mute",
        label: "Mute For 1 Hour",
        primary: false,
        method: "PUT",
        path: |_| Some("/api/me/notify/mute".into()),
        body: |_| mute_for(3600),
        confirm: None,
        done: "Muted for an hour.",
    },
    Act {
        id: "my-mute8",
        label: "Mute For 8 Hours",
        primary: false,
        method: "PUT",
        path: |_| Some("/api/me/notify/mute".into()),
        body: |_| mute_for(8 * 3600),
        confirm: None,
        done: "Muted for 8 hours.",
    },
    Act {
        id: "my-unmute",
        label: "Unmute",
        primary: true,
        method: "PUT",
        path: |_| Some("/api/me/notify/mute".into()),
        body: |_| Some(json!({"until": null})),
        confirm: None,
        done: "Unmuted.",
    },
    Act {
        id: "my-test",
        label: "Send Test",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/me/contact-methods/{}/test", v, "id"),
        body: |_| Some(json!({})),
        confirm: None,
        done: "Test sent. A verification code is entered in the browser.",
    },
    Act {
        id: "ch-test",
        label: "Send Test",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/alerters/{}/test", v, "id"),
        body: |_| None,
        confirm: None,
        done: "Test sent.",
    },
    Act {
        id: "sb-restore",
        label: "Restore",
        primary: true,
        method: "POST",
        path: |v| if s(v, "deletedAt").is_empty() { None } else { with_id("/api/notify/subscribers/{}/restore", v, "id") },
        body: |_| None,
        confirm: None,
        done: "Subscriber restored.",
    },
    Act {
        id: "au-restore",
        label: "Restore",
        primary: true,
        method: "POST",
        path: |v| if s(v, "deletedAt").is_empty() { None } else { with_id("/api/notify/audiences/{}/restore", v, "id") },
        body: |_| None,
        confirm: None,
        done: "Audience restored.",
    },
    Act {
        id: "dl-retry",
        label: "Retry Now",
        primary: true,
        method: "POST",
        path: |v| if matches!(s(v, "state").as_ref(), "failed" | "exhausted") { with_id("/api/alert-deliveries/{}/retry", v, "id") } else { None },
        body: |_| None,
        confirm: None,
        done: "Retrying now.",
    },
];

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_preferences_and_mutes() {
        let p = preferences(json!({"default": {"minLevel": "info"}, "types": [{"eventType": "x"}], "mutedUntil": "2026-11-18T12:00:00Z"}));
        assert_eq!((s(&p[0], "eventType"), s(&p[1], "id")), ("Everything Else".into(), "1".into()));
        assert!(muted(&p[1], super::super::secs("2026-11-18T11:00:00Z").unwrap()));
        assert!(methods(json!([{"id": "m", "fields": {"x": 1}}]))[0].get("fields").is_none());
        assert!(s(&mute_for(60).unwrap(), "until").ends_with('Z'));
    }
}
