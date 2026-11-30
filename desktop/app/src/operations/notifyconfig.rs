//! Notification Settings (Notifications) as the web's page: Retention,
//! Digests And Inbound, and Sender, changed in place and saved with Save
//! in the header.

use std::cell::RefCell;
use std::collections::BTreeMap;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use crate::TableCell;

thread_local! {
    /// The fields changed since the settings were read, until Save.
    static DRAFT: RefCell<BTreeMap<&'static str, String>> = const { RefCell::new(BTreeMap::new()) };
}

/// The digest windows, as the web's choice: (seconds, label).
const WINDOWS: [(i64, &str); 7] =
    [(300, "5 Minutes"), (900, "15 Minutes"), (1800, "30 Minutes"), (3600, "1 Hour"), (14400, "4 Hours"), (43200, "12 Hours"), (86400, "24 Hours")];

/// The text fields by panel row: (panel, row, key).
const FIELDS: [(&str, i32, &str); 6] = [
    ("ns-retention", 0, "eventDays"),
    ("ns-retention", 1, "messageDays"),
    ("ns-retention", 2, "deliveryDays"),
    ("ns-digests", 1, "dailyDigestAt"),
    ("ns-digests", 2, "sourceRatePerMin"),
    ("ns-sender", 0, "senderName"),
];

fn saved_text(v: &Value, key: &str) -> String {
    match &v[key] {
        Value::String(x) => x.clone(),
        Value::Number(x) => x.to_string(),
        _ => String::new(),
    }
}

/// A field as shown: the change in progress, else the saved value.
fn now(v: &Value, key: &'static str) -> String {
    DRAFT.with(|d| d.borrow().get(key).cloned()).unwrap_or_else(|| saved_text(v, key))
}

fn dirty(v: &Value) -> bool {
    DRAFT.with(|d| d.borrow().iter().any(|(k, x)| saved_text(v, k) != *x))
}

pub fn reset() {
    DRAFT.with(|d| d.borrow_mut().clear());
}

/// The web's checks, before anything is sent.
fn problem(b: &Value) -> Option<&'static str> {
    let within = |k: &str, lo: i64, hi: i64| b[k].as_i64().is_some_and(|x| (lo..=hi).contains(&x));
    if !within("eventDays", 7, 90) {
        return Some("Keep Events must be 7 to 90 days.");
    }
    if !within("messageDays", 1, 30) {
        return Some("Keep Sent Messages must be 1 to 30 days.");
    }
    if !within("deliveryDays", 30, 365) {
        return Some("Keep Delivery Records must be 30 to 365 days.");
    }
    if !within("sourceRatePerMin", 1, 6000) {
        return Some("New Sources Accept Up To must be 1 to 6000.");
    }
    let at = s(b, "dailyDigestAt");
    let ok = at.len() == 5 && at.as_bytes()[2] == b':' && at[..2].parse::<u32>().is_ok_and(|h| h < 24) && at[3..].parse::<u32>().is_ok_and(|m| m < 60);
    (!ok).then_some("Daily Digests Go Out At must be a time such as 08:00.")
}

/// What Core takes back on PUT /api/notify/settings.
fn body(v: &Value) -> Value {
    let num = |k: &'static str| now(v, k).trim().parse::<i64>().map_or(Value::Null, Value::from);
    json!({
        "eventDays": num("eventDays"),
        "messageDays": num("messageDays"),
        "deliveryDays": num("deliveryDays"),
        "digestSeconds": num("digestSeconds"),
        "dailyDigestAt": now(v, "dailyDigestAt").trim(),
        "sourceRatePerMin": num("sourceRatePerMin"),
        "senderName": now(v, "senderName").trim(),
        "version": v["version"],
    })
}

fn settings(p: &super::catalog::Page) -> Value {
    p.items.first().cloned().unwrap_or(Value::Null)
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::tabs::{choose, input};
    use crate::kube::{one, sec};
    let v = settings(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(NOTIFY_SETTINGS.title.into());
    // Each field sits on the left half, as the web's narrow inputs.
    let half = |k: &mut crate::KSec, rows: usize| k.widths = super::model((0..rows).flat_map(|i| [i as f32, -1.0]).collect());
    let mut retention = sec("ns-retention", 7, "Retention");
    retention.rows = super::model(vec![
        input("Keep Events And Their Traces (Days)", &now(&v, "eventDays"), "", "7 to 90 days. Alerts are kept separately, as before."),
        input("Keep Sent Messages (Days)", &now(&v, "messageDays"), "", "The rendered text of each delivery, for its expandable row. 1 to 30 days."),
        input("Keep Delivery Records (Days)", &now(&v, "deliveryDays"), "", "Who was sent what, when, and whether it arrived. 30 to 365 days."),
    ]);
    half(&mut retention, 3);
    let window = now(&v, "digestSeconds").parse::<i64>().unwrap_or(3600);
    let at = WINDOWS.iter().position(|w| w.0 == window).unwrap_or(3);
    let mut digests = sec("ns-digests", 7, "Digests And Inbound");
    digests.rows = super::model(vec![
        choose("New Digest Steps Start At", &WINDOWS.map(|w| w.1.to_string()), at, "The window a newly added Digest step has. Existing steps keep theirs."),
        input("Daily Digests Go Out At", &now(&v, "dailyDigestAt"), "08:00", "In each subscriber's own time zone."),
        input(
            "New Sources Accept Up To (Requests a Minute)",
            &now(&v, "sourceRatePerMin"),
            "",
            "For a newly added source. Each source can change its own. 1 to 6000.",
        ),
    ]);
    half(&mut digests, 3);
    let mut sender = sec("ns-sender", 7, "Sender");
    sender.rows = super::model(vec![input(
        "Public Sender Name",
        &now(&v, "senderName"),
        "WeManageIt",
        "Shown to external subscribers: the email From name and the Unsubscribe page's title. Default WeManageIt.",
    )]);
    half(&mut sender, 1);
    sender.footer = "Email and SMS to subscribers go out through the instance's Mail Server and the SMS provider in Incident Settings.".into();
    let save = crate::ActionItem { id: "ns-save".into(), label: "Save".into(), primary: true, needs_row: false, danger: false };
    crate::panels::show(st, "notify-settings", NOTIFY_SETTINGS.description, vec![save], vec![one(retention), one(digests), one(sender)]);
    if !dirty(&v) {
        st.set_list_header_off("ns-save".into());
    }
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    if let Some((_, _, key)) = FIELDS.iter().find(|(s, r, _)| *s == sid && *r == row) {
        DRAFT.with(|d| d.borrow_mut().insert(key, text.to_string()));
        app.render();
    }
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    if sid == "ns-digests" && id == "row-0" {
        if let Some(w) = WINDOWS.get(i.max(0) as usize) {
            DRAFT.with(|d| d.borrow_mut().insert("digestSeconds", w.0.to_string()));
            app.render();
        }
    }
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "ns-save" {
        return false;
    }
    let v = app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(settings(p)) } else { None }).flatten().unwrap_or(Value::Null);
    let b = body(&v);
    if let Some(p) = problem(&b) {
        app.summary(p);
        return true;
    }
    reset();
    app.request("PUT", "/api/notify/settings".to_string(), Some(b), "Changes saved.");
    true
}

fn whole(v: Value) -> Vec<Value> {
    vec![v]
}

fn cells(_v: &Value, _now: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _now: i64) -> Side {
    Side::default()
}

pub static NOTIFY_SETTINGS: Spec = Spec {
    slug: "notify-settings",
    crumb: "Notifications › Settings",
    title: "Notification Settings",
    description: "Retention, digest windows, inbound limits and the sender name.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/notify/settings",
        query: &[],
        items: Items::With(whole),
        admin: false,
        columns: &[("Setting", 200.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No settings.",
        body: None,
        chart: None,
        demo: || json!([{"eventDays": 30, "messageDays": 7, "deliveryDays": 90, "digestSeconds": 3600, "dailyDigestAt": "08:00", "sourceRatePerMin": 120, "senderName": "WeManageIt", "version": 3}]),
    }],
    web: "/#Notification%20settings",
    live: "api:/notify/settings",
    hint: "Saved with Save",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn settings_body_matches_the_web() {
        reset();
        let v = (NOTIFY_SETTINGS.tabs[0].demo)()[0].clone();
        DRAFT.with(|d| d.borrow_mut().insert("messageDays", "14".into()));
        assert!(dirty(&v));
        let b = body(&v);
        assert_eq!(b["messageDays"], json!(14));
        assert_eq!(b["digestSeconds"], json!(3600));
        assert_eq!(b["dailyDigestAt"], "08:00");
        assert_eq!(b["version"], json!(3));
        assert_eq!(problem(&b), None);
        DRAFT.with(|d| d.borrow_mut().insert("dailyDigestAt", "8am".into()));
        assert!(problem(&body(&v)).is_some());
        reset();
        assert_eq!(super::super::catalog::n(&v, "eventDays"), 30);
    }
}
