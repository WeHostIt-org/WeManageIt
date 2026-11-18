//! Silences (mockup 55): alerts muted for a while, and why. Expire ends one
//! now (Core keeps it, marked expired); creating and editing silences stay
//! in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, list, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash};
use crate::TableCell;

fn matchers(v: &Value) -> String {
    list(v, "matchers").iter().map(|m| format!("{}{}{}", s(m, "name"), s(m, "op"), s(m, "value"))).collect::<Vec<_>>().join(", ")
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(matchers(v), "", 0),
        tag_cell(&s(v, "state"), ""),
        cell(time(v, if s(v, "state") == "expired" && !s(v, "expiredAt").is_empty() { "expiredAt" } else { "endsAt" }, now, "—"), "", 0),
        cell(or_dash(&s(v, "comment")).to_string(), "", 0),
        cell(time(v, "createdAt", now, "—"), s(v, "createdBy").into_owned(), 0),
    ]
}

fn side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &matchers(v),
        &[
            ("State", crate::rows::title_case(&s(v, "state"))),
            ("Starts", time(v, "startsAt", now, "")),
            ("Ends", time(v, "endsAt", now, "")),
            ("Expired", time(v, "expiredAt", now, "")),
            ("Comment", s(v, "comment").into_owned()),
            ("By", s(v, "createdBy").into_owned()),
        ],
        "Expire ends it now, so its alerts notify again. It is kept, not deleted.".into(),
    );
    if s(v, "state") != "expired" {
        side.buttons = vec!["si-expire"];
    }
    side
}

const ACTS: &[Act] = &[Act {
    id: "si-expire",
    label: "Expire…",
    primary: true,
    method: "DELETE",
    path: |v| if s(v, "state") == "expired" { None } else { with_id("/api/observe/silences/{}", v, "id") },
    body: |_| None,
    confirm: Some("End this silence now? Its alerts notify again; the silence is kept as expired."),
    done: "Silence expired.",
}];

pub static SILENCES: Spec = Spec {
    slug: "silences",
    crumb: "Observe › Silences",
    title: "Silences",
    description: "Alerts muted for a while, and why.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/silences",
        query: &[],
        items: Items::Auto,
        admin: false,
        columns: &[("Matches", 320.0), ("State", 110.0), ("Ends", 140.0), ("Comment", 180.0), ("Created", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &["si-expire"],
        acts: ACTS,
        empty: "No silences.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "s1", "matchers": [{"name": "alertname", "op": "=", "value": "High CPU"}, {"name": "server", "op": "=", "value": "web-01"}], "state": "active", "startsAt": "2026-11-18T08:00:00Z", "endsAt": "2026-11-18T11:30:00Z", "comment": "Kernel update", "createdBy": "kyle", "createdAt": "2026-11-18T08:00:00Z"},
                {"id": "s2", "matchers": [{"name": "service", "op": "=~", "value": "payments.*"}], "state": "pending", "startsAt": "2026-11-21T02:00:00Z", "endsAt": "2026-11-21T06:00:00Z", "comment": "Maintenance window", "createdBy": "sam", "createdAt": "2026-11-18T09:10:00Z"},
                {"id": "s3", "matchers": [{"name": "alertname", "op": "=", "value": "Disk filling"}], "state": "expired", "endsAt": "2026-11-17T10:00:00Z", "expiredAt": "2026-11-17T09:00:00Z", "createdBy": "alex", "createdAt": "2026-11-16T10:00:00Z"}
            ])
        },
    }],
    web: "/#observe/silences",
    live: "api:/observe/silences",
    hint: "Expired silences of the last 7 days are listed too · Expire… asks once more · creating and editing silences stay in the browser",
};
