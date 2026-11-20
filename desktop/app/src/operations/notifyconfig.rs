//! Sources, Routes, Templates, Notification Add-Ons and Notification
//! Settings (Notifications). Sources send events in; routes decide who
//! hears about them and how; templates say what a message looks like. Each
//! has a Trash tab with Restore. Setting up sources, the route and
//! template editors, the simulator and every change stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, joined, list, n, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, title_case};
use crate::TableCell;

fn yes(v: &Value, key: &str) -> bool {
    v[key].as_bool() == Some(true)
}

fn trashed(v: &Value, now: i64) -> TableCell {
    let mut c = tag_cell("In Trash", time(v, "deletedAt", now, ""));
    c.tone = 0;
    c
}

// ---- Sources ---------------------------------------------------------------------------

fn source_state(v: &Value, now: i64) -> TableCell {
    let err = s(v, "lastError");
    let (label, tone) = if !s(v, "deletedAt").is_empty() {
        return trashed(v, now);
    } else if !yes(v, "enabled") {
        ("Paused", 0)
    } else if yes(v, "pluginMissing") {
        ("Plugin Not Installed", 3)
    } else if err.starts_with("Rejected") {
        ("Rejecting", 3)
    } else if s(v, "mode") == "poll" && !err.is_empty() {
        ("Failing", 3)
    } else if super::secs(&s(v, "lastEventAt")).is_some_and(|t| now - t < 86_400) {
        ("Receiving", 1)
    } else {
        ("Idle", 0)
    };
    let mut c = tag_cell(label, "");
    c.tone = tone;
    c
}

fn source_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), s(v, "slug").into_owned(), 0),
        cell(title_case(&s(v, "kind")), title_case(&s(v, "mode")), 0),
        cell(n(v, "events24h").to_string(), "", 0),
        cell(time(v, "lastEventAt", now, "Never"), "", 0),
        source_state(v, now),
    ]
}

fn source_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Kind", title_case(&s(v, "kind"))),
            ("Mode", title_case(&s(v, "mode"))),
            ("Description", s(v, "description").into_owned()),
            ("Endpoint", s(v, "endpoint").into_owned()),
            ("Allowed Addresses", joined(v, "allowCidrs")),
            ("Rate Limit", if n(v, "ratePerMin") > 0 { format!("{} a minute", n(v, "ratePerMin")) } else { String::new() }),
            ("Secret", if yes(v, "hasSecret") { "Set (never shown)".into() } else { String::new() }),
            ("Events, 24 Hours", n(v, "events24h").to_string()),
            ("Last Event", time(v, "lastEventAt", now, "Never")),
            ("Rejected", n(v, "rejectedCount").to_string()),
            ("Last Error", s(v, "lastError").into_owned()),
        ],
        "Setup, mapping, test events and rotating the secret are in the browser.".into(),
    );
    side.buttons = if !s(v, "deletedAt").is_empty() {
        vec!["nc-source-restore"]
    } else if yes(v, "enabled") {
        vec!["nc-source-pause"]
    } else {
        vec!["nc-source-resume"]
    };
    side
}

// ---- Routes ------------------------------------------------------------------------------

fn steps(v: &Value) -> String {
    list(v, "steps").iter().map(|x| title_case(&s(x, "kind").replace('_', " "))).collect::<Vec<_>>().join(" → ")
}

fn recipients(v: &Value) -> String {
    let mut out = vec![];
    for st in list(v, "steps") {
        for c in list(st, "channels").iter().filter_map(Value::as_str) {
            out.push(s(&v["channels"][c], "name").into_owned());
        }
        for a in list(st, "audiences").iter().filter_map(Value::as_str) {
            out.push(s(&v["audiences"][a], "name").into_owned());
        }
    }
    out.retain(|x| !x.is_empty());
    out.dedup();
    out.join(", ")
}

fn matches(v: &Value) -> String {
    let m = &v["match"];
    let mut parts = vec![];
    if !joined(m, "types").is_empty() {
        parts.push(joined(m, "types"));
    }
    if !s(m, "minLevel").is_empty() {
        parts.push(format!("at least {}", s(m, "minLevel")));
    }
    if parts.is_empty() {
        "Every event".into()
    } else {
        parts.join(" · ")
    }
}

fn route_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let state = if !s(v, "deletedAt").is_empty() {
        trashed(v, now)
    } else {
        let mut c = tag_cell(if yes(v, "enabled") { "On" } else { "Off" }, "");
        c.tone = if yes(v, "enabled") { 1 } else { 0 };
        c
    };
    vec![
        cell(n(v, "priority").to_string(), "", 0),
        cell(s(v, "name").into_owned(), if yes(v, "stop") { "Stop Here" } else { "" }, 0),
        cell(matches(v), "", 0),
        cell(or_dash(&steps(v)).to_string(), "", 0),
        cell(or_dash(&recipients(v)).to_string(), "", 0),
        cell(n(v, "sent7d").to_string(), "", 0),
        state,
    ]
}

fn route_side(v: &Value, _now: i64) -> Side {
    let mut side = facts(
        &s(v, "name"),
        &[
            ("Description", s(v, "description").into_owned()),
            ("Matches", matches(v)),
            ("Steps", steps(v)),
            ("Sends To", recipients(v)),
            ("Sent, 7 Days", n(v, "sent7d").to_string()),
            ("Stops Later Routes", if yes(v, "stop") { "Yes".into() } else { "No".into() }),
        ],
        "Routes run in order. Editing, reordering and the simulator are in the browser.".into(),
    );
    if !s(v, "deletedAt").is_empty() {
        side.text = "Restore brings it back turned off.".into();
        side.buttons = vec!["nc-route-restore"];
    } else {
        side.buttons = vec![if yes(v, "enabled") { "nc-route-off" } else { "nc-route-on" }];
    }
    side
}

// ---- Templates -------------------------------------------------------------------------------

fn template_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "eventType").into_owned(), "", 0),
        cell(title_case(&s(v, "format")), "", 0),
        cell(or_dash(&s(v, "subject")).to_string(), "", 0),
        if s(v, "deletedAt").is_empty() { cell(time(v, "updatedAt", now, ""), "", 0) } else { trashed(v, now) },
    ]
}

fn template_side(v: &Value, _now: i64) -> Side {
    let mut side = facts(
        &format!("{} · {}", s(v, "eventType"), title_case(&s(v, "format"))),
        &[("Subject", s(v, "subject").into_owned()), ("Body", s(v, "body").into_owned())],
        "Templates are edited with a live preview in the browser.".into(),
    );
    if !s(v, "deletedAt").is_empty() {
        side.buttons = vec!["nc-template-restore"];
    }
    side
}

// ---- Add-ons and settings -------------------------------------------------------------------------

fn plugin_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), s(v, "publisher").into_owned(), 0),
        cell(
            format!("{} sources · {} event types", n(v, "sources"), n(v, "eventTypes")),
            format!("{} providers · {} templates", n(v, "providers"), n(v, "templates")),
            0,
        ),
        cell(format!("{} sources · {} Channels", n(v, "sourcesInUse"), n(v, "channelsInUse")), "", 0),
        cell(s(v, "version").into_owned(), "", 0),
    ]
}

fn plugin_side(v: &Value, _now: i64) -> Side {
    facts(
        &s(v, "name"),
        &[
            ("Publisher", s(v, "publisher").into_owned()),
            ("Version", s(v, "version").into_owned()),
            ("Sources In Use", n(v, "sourcesInUse").to_string()),
            ("Channels In Use", n(v, "channelsInUse").to_string()),
        ],
        "Plugins are installed and updated from the Marketplace in the browser.".into(),
    )
}

fn core_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let st = s(v, "state");
    let mut c = tag_cell(&st.replace('-', " "), "");
    c.tone = match st.as_ref() {
        "running" | "installed" => 1,
        "unhealthy" => 3,
        "pending" | "installing" => 2,
        _ => 0,
    };
    vec![cell(s(v, "name").into_owned(), "", 0), cell(s(v, "description").into_owned(), "", 0), c]
}

fn core_side(v: &Value, _now: i64) -> Side {
    facts(
        &s(v, "name"),
        &[("What It Does", s(v, "description").into_owned()), ("State", title_case(&s(v, "state").replace('-', " ")))],
        "Core add-ons are installed from the Marketplace in the browser.".into(),
    )
}

fn settings_row(mut v: Value) -> Vec<Value> {
    v["id"] = "settings".into();
    vec![v]
}

fn settings_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    vec![
        cell(format!("{} days", n(v, "eventDays")), "", 0),
        cell(format!("{} days", n(v, "messageDays")), "", 0),
        cell(format!("{} days", n(v, "deliveryDays")), "", 0),
        cell(format!("{} min", n(v, "digestSeconds") / 60), format!("daily at {}", s(v, "dailyDigestAt")), 0),
        cell(or_dash(&s(v, "senderName")).to_string(), "", 0),
    ]
}

fn settings_side(v: &Value, now: i64) -> Side {
    facts(
        "Notification Settings",
        &[
            ("Keep Events", format!("{} days", n(v, "eventDays"))),
            ("Keep Inbox Messages", format!("{} days", n(v, "messageDays"))),
            ("Keep Deliveries", format!("{} days", n(v, "deliveryDays"))),
            ("Digest Window", format!("{} min", n(v, "digestSeconds") / 60)),
            ("Daily Digest At", s(v, "dailyDigestAt").into_owned()),
            ("Inbound Rate Limit", format!("{} a minute per source", n(v, "sourceRatePerMin"))),
            ("Sender Name", s(v, "senderName").into_owned()),
            ("Changed", format!("{} {}", time(v, "updatedAt", now, ""), s(v, "updatedBy")).trim().to_string()),
        ],
        "Changed in the browser.".into(),
    )
}

const ACTS: &[Act] = &[
    Act {
        id: "nc-source-pause",
        label: "Pause…",
        primary: false,
        method: "MERGE /api/notify/sources/{id} name,slug,description,preset,enabled,verification,mapping,allowCidrs,ratePerMin,settings,version",
        path: |v| if s(v, "deletedAt").is_empty() && yes(v, "enabled") { with_id("/api/notify/sources/{}", v, "id") } else { None },
        body: |_| Some(json!({"enabled": false})),
        confirm: Some("Pause this source? Events sent to it are refused until you resume it."),
        done: "Source paused.",
    },
    Act {
        id: "nc-source-resume",
        label: "Resume",
        primary: true,
        method: "MERGE /api/notify/sources/{id} name,slug,description,preset,enabled,verification,mapping,allowCidrs,ratePerMin,settings,version",
        path: |v| if s(v, "deletedAt").is_empty() && !yes(v, "enabled") { with_id("/api/notify/sources/{}", v, "id") } else { None },
        body: |_| Some(json!({"enabled": true})),
        confirm: None,
        done: "Source resumed.",
    },
    Act {
        id: "nc-route-off",
        label: "Turn Off…",
        primary: false,
        method: "MERGE /api/notify/routes/{id} name,description,enabled,priority,stop,match,steps,version",
        path: |v| if s(v, "deletedAt").is_empty() && yes(v, "enabled") { with_id("/api/notify/routes/{}", v, "id") } else { None },
        body: |_| Some(json!({"enabled": false})),
        confirm: Some("Turn this route off? Events it matched go on to the next route."),
        done: "Route turned off.",
    },
    Act {
        id: "nc-route-on",
        label: "Turn On",
        primary: true,
        method: "MERGE /api/notify/routes/{id} name,description,enabled,priority,stop,match,steps,version",
        path: |v| if s(v, "deletedAt").is_empty() && !yes(v, "enabled") { with_id("/api/notify/routes/{}", v, "id") } else { None },
        body: |_| Some(json!({"enabled": true})),
        confirm: None,
        done: "Route turned on.",
    },
    Act {
        id: "nc-source-restore",
        label: "Restore",
        primary: true,
        method: "POST",
        path: |v| if s(v, "deletedAt").is_empty() { None } else { with_id("/api/notify/sources/{}/restore", v, "id") },
        body: |_| None,
        confirm: None,
        done: "Source restored.",
    },
    Act {
        id: "nc-route-restore",
        label: "Restore",
        primary: true,
        method: "POST",
        path: |v| if s(v, "deletedAt").is_empty() { None } else { with_id("/api/notify/routes/{}/restore", v, "id") },
        body: |_| None,
        confirm: None,
        done: "Route restored, turned off.",
    },
    Act {
        id: "nc-template-restore",
        label: "Restore",
        primary: true,
        method: "POST",
        path: |v| if s(v, "deletedAt").is_empty() { None } else { with_id("/api/notify/templates/{}/restore", v, "id") },
        body: |_| None,
        confirm: None,
        done: "Template restored.",
    },
];

const SOURCE_COLUMNS: &[(&str, f32)] = &[("Source", 220.0), ("Kind", 140.0), ("Events, 24 Hours", 130.0), ("Last Event", 140.0), ("State", 160.0)];
const ROUTE_COLUMNS: &[(&str, f32)] =
    &[("#", 40.0), ("Route", 180.0), ("Matches", 200.0), ("Steps", 180.0), ("Sends To", 170.0), ("Sent, 7 Days", 100.0), ("State", 100.0)];
const TEMPLATE_COLUMNS: &[(&str, f32)] = &[("Event Type", 220.0), ("Format", 110.0), ("Subject", 300.0), ("Changed", 140.0)];

#[allow(clippy::too_many_arguments)]
const fn tab(
    path: &'static str,
    query: &'static [(&'static str, &'static str)],
    columns: &'static [(&'static str, f32)],
    cells: fn(&Value, i64) -> Vec<TableCell>,
    side: fn(&Value, i64) -> Side,
    toolbar: &'static [&'static str],
    empty: &'static str,
    demo: fn() -> Value,
) -> Tab {
    Tab {
        path,
        query,
        items: Items::Auto,
        admin: false,
        columns,
        cells,
        side,
        detail: None,
        stats: None,
        toolbar,
        acts: ACTS,
        empty,
        body: None,
        chart: None,
        demo,
    }
}

pub static SOURCES: Spec = Spec {
    slug: "notify-sources",
    crumb: "Notifications › Sources",
    title: "Sources",
    description: "Where events come from: Core itself, webhooks other tools call, and services Core polls.",
    tab_names: &["Sources", "Trash"],
    tabs: &[
        tab("/api/notify/sources", &[], SOURCE_COLUMNS, source_cells, source_side, &[], "No sources.", || {
            json!([
                {"id": "s1", "name": "WeManageIt", "slug": "core", "kind": "core", "mode": "internal", "enabled": true, "events24h": 96, "lastEventAt": "2026-11-18T09:41:00Z"},
                {"id": "s2", "name": "GitHub", "slug": "github", "kind": "github", "mode": "webhook", "enabled": true, "hasSecret": true, "endpoint": "https://wmi.example.com/hooks/notify/github", "events24h": 31, "lastEventAt": "2026-11-18T09:02:00Z", "rejectedCount": 2},
                {"id": "s3", "name": "Synology", "slug": "synology", "kind": "generic", "mode": "webhook", "enabled": true, "events24h": 0, "lastError": "Rejected: signature did not match", "rejectedCount": 14},
                {"id": "s4", "name": "Weather", "slug": "weather", "kind": "rss", "mode": "poll", "enabled": false, "events24h": 0}
            ])
        }),
        tab(
            "/api/notify/sources",
            &[("trash", "true")],
            SOURCE_COLUMNS,
            source_cells,
            source_side,
            &["nc-source-restore"],
            "The trash is empty.",
            || json!([{"id": "s9", "name": "Old Jenkins", "slug": "jenkins", "kind": "generic", "mode": "webhook", "enabled": false, "deletedAt": "2026-11-12T10:00:00Z"}]),
        ),
    ],
    web: "/#Sources",
    live: "api:/notify/sources",
    hint: "Secrets are never shown · Pause… asks once more · setting up sources, mapping, test events and rotating secrets are in the browser",
};

pub static ROUTES: Spec = Spec {
    slug: "notify-routes",
    crumb: "Notifications › Routes",
    title: "Routes",
    description: "Which events reach whom, and how: filters, delays, quiet hours, digests, escalation and sends.",
    tab_names: &["Routes", "Trash"],
    tabs: &[
        tab("/api/notify/routes", &[], ROUTE_COLUMNS, route_cells, route_side, &[], "No routes.", || {
            json!([
                {"id": "r1", "priority": 1, "name": "Critical To On-Call", "stop": true, "enabled": true, "match": {"minLevel": "critical"}, "steps": [{"kind": "escalate"}, {"kind": "send", "channels": ["c1"]}], "channels": {"c1": {"name": "Ops Discord", "kind": "discord"}}, "sent7d": 12},
                {"id": "r2", "priority": 2, "name": "Daily Digest", "enabled": true, "match": {"types": ["backup.*", "monitor.*"]}, "steps": [{"kind": "quiet_hours"}, {"kind": "digest"}, {"kind": "send", "audiences": ["a1"]}], "audiences": {"a1": {"name": "Admins", "kind": "group"}}, "sent7d": 7},
                {"id": "r3", "priority": 3, "name": "Pushes To Chat", "enabled": false, "match": {"types": ["github.push"]}, "steps": [{"kind": "throttle"}, {"kind": "send", "channels": ["c2"]}], "channels": {"c2": {"name": "Dev Slack", "kind": "slack"}}, "sent7d": 0}
            ])
        }),
        tab(
            "/api/notify/routes",
            &[("trash", "true")],
            ROUTE_COLUMNS,
            route_cells,
            route_side,
            &["nc-route-restore"],
            "The trash is empty.",
            || json!([{"id": "r9", "priority": 9, "name": "Old Email Blast", "enabled": false, "match": {}, "steps": [{"kind": "send"}], "deletedAt": "2026-11-10T08:00:00Z"}]),
        ),
    ],
    web: "/#Routes",
    live: "api:/notify/routes",
    hint: "Routes run in order · Turn Off… asks once more · editing, reordering and the simulator are in the browser",
};

pub static TEMPLATES: Spec = Spec {
    slug: "notify-templates",
    crumb: "Notifications › Templates",
    title: "Templates",
    description: "What a message looks like for each event type and format.",
    tab_names: &["Templates", "Trash"],
    tabs: &[
        tab("/api/notify/templates", &[], TEMPLATE_COLUMNS, template_cells, template_side, &[], "No templates: messages use the built-in look.", || {
            json!([
                {"id": "t1", "eventType": "backup.failed", "format": "discord", "subject": "Backup failed: {{subject.name}}", "body": "**{{title}}**\n{{body}}", "updatedAt": "2026-11-02T10:00:00Z"},
                {"id": "t2", "eventType": "monitor.down", "format": "text", "subject": "{{subject.name}} is down", "body": "{{body}}", "updatedAt": "2026-10-28T10:00:00Z"}
            ])
        }),
        tab(
            "/api/notify/templates",
            &[("trash", "true")],
            TEMPLATE_COLUMNS,
            template_cells,
            template_side,
            &["nc-template-restore"],
            "The trash is empty.",
            || json!([{"id": "t9", "eventType": "github.push", "format": "slack", "subject": "", "body": "", "deletedAt": "2026-11-01T10:00:00Z"}]),
        ),
    ],
    web: "/#Templates",
    live: "api:/notify/templates",
    hint: "Templates are edited with a live preview in the browser",
};

pub static ADD_ONS: Spec = Spec {
    slug: "notify-add-ons",
    crumb: "Notifications › Add-Ons",
    title: "Notification Add-Ons",
    description: "Plugins that add sources, Channels, event types and templates, and Core's own add-ons.",
    tab_names: &["Plugins", "Core Add-Ons"],
    tabs: &[
        Tab {
            path: "/api/notify/add-ons",
            query: &[],
            items: Items::At("/plugins"),
            admin: false,
            columns: &[("Plugin", 200.0), ("Adds", 260.0), ("In Use", 200.0), ("Version", 90.0)],
            cells: plugin_cells,
            side: plugin_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No notification plugins. Find them in the Marketplace.",
            body: None,
            chart: None,
            demo: || json!([{"id": "p1", "name": "Home Assistant Events", "publisher": "WeManageIt", "sources": 1, "providers": 0, "eventTypes": 12, "templates": 4, "sourcesInUse": 1, "channelsInUse": 0, "version": "1.2.0"}]),
        },
        Tab {
            path: "/api/notify/add-ons",
            query: &[],
            items: Items::At("/core"),
            admin: false,
            columns: &[("Add-On", 160.0), ("What It Does", 420.0), ("State", 140.0)],
            cells: core_cells,
            side: core_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No Core add-ons.",
            body: None,
            chart: None,
            demo: || json!([{"id": "apprise", "name": "Apprise", "description": "Sends to over 100 services through one URL each.", "state": "running"}, {"id": "ntfy", "name": "ntfy", "description": "Push notifications to phones without an account.", "state": "not-installed"}]),
        },
    ],
    web: "/#Notification%20add-ons",
    live: "api:/notify/add-ons",
    hint: "Plugins and add-ons are installed from the Marketplace in the browser",
};

pub static NOTIFY_SETTINGS: Spec = Spec {
    slug: "notify-settings",
    crumb: "Notifications › Settings",
    title: "Notification Settings",
    description: "How long events, messages and deliveries are kept, digests, inbound limits and the sender's name.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/notify/settings",
        query: &[],
        items: Items::With(settings_row),
        admin: false,
        columns: &[("Keep Events", 110.0), ("Keep Messages", 120.0), ("Keep Deliveries", 130.0), ("Digests", 170.0), ("Sender", 180.0)],
        cells: settings_cells,
        side: settings_side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No settings.",
        body: None,
        chart: None,
        demo: || json!([{"id": "settings", "eventDays": 30, "messageDays": 14, "deliveryDays": 90, "digestSeconds": 3600, "dailyDigestAt": "08:00", "sourceRatePerMin": 120, "senderName": "WeManageIt", "updatedAt": "2026-11-01T09:00:00Z", "updatedBy": "kyle"}]),
    }],
    web: "/#Notification%20settings",
    live: "api:/notify/settings",
    hint: "Changed in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn describes_routes() {
        let r = &(ROUTES.tabs[0].demo)()[1];
        assert_eq!(steps(r), "Quiet Hours → Digest → Send");
        assert_eq!(recipients(r), "Admins");
        assert_eq!(matches(r), "backup.*, monitor.*");
        assert_eq!(source_state(&(SOURCES.tabs[0].demo)()[2], 0).text, "Rejecting");
    }
}
