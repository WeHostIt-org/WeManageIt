//! Notifications pages laid out as the web's, and their native forms.

use serde_json::Value;

use super::{Field, Form, Kind, Look, BASE};
use crate::App;

pub static LOOKS: &[Look] = &[
    Look { slug: "notify-sources", tab: 0, add: Some(("nt-web", "Add Source")), filter: Some("Filter Sources"), ..BASE },
    Look { slug: "notify-routes", tab: 0, add: Some(("nt-web", "Add Route")), ..BASE },
    Look { slug: "notify-templates", tab: 0, add: Some(("nt-web", "Add Template")), ..BASE },
    Look { slug: "channels", tab: 0, add: Some(("nt-web", "Add Channel")), ..BASE },
    Look { slug: "subscribers", tab: 0, add: Some(("nt-web", "Add External Subscriber")), filter: Some("Search by name or reference"), ..BASE },
    Look { slug: "notify-events", tab: 0, filter: Some("Event type, such as gitlab.*"), ..BASE },
    // The web's settings page is the form itself.
    Look { slug: "notify-settings", tab: 0, side_off: true, place: 3, start: Some("nt-settings"), ..BASE },
];

/// What Core takes back on PUT /api/notify/settings.
const SETTINGS_INPUT: [&str; 8] = ["eventDays", "messageDays", "deliveryDays", "digestSeconds", "dailyDigestAt", "sourceRatePerMin", "senderName", "version"];

/// Notification Settings, as the web's page: retention, digests, the
/// inbound limit and the sender name.
pub fn settings_form() -> Form {
    let windows =
        [(300, "5 Minutes"), (900, "15 Minutes"), (1800, "30 Minutes"), (3600, "1 Hour"), (14400, "4 Hours"), (43200, "12 Hours"), (86400, "24 Hours")]
            .iter()
            .map(|(s, l)| (s.to_string(), l.to_string()))
            .collect();
    let days = |key: &'static str, label: &str| Field::new(key, label, Kind::Number);
    let mut f = Form::new(
        "nt-settings",
        "Notification Settings",
        "PUT",
        "/api/notify/settings",
        vec![
            days("eventDays", "Keep Events And Their Traces (Days)").hint("7 to 90 days. Alerts are kept separately, as before."),
            days("messageDays", "Keep Sent Messages (Days)").hint("The rendered text of each delivery, for its expandable row. 1 to 30 days."),
            days("deliveryDays", "Keep Delivery Records (Days)").hint("Who was sent what, when, and whether it arrived. 30 to 365 days."),
            Field::new("digestSeconds", "New Digest Steps Start At", Kind::Select(windows))
                .hint("The window a newly added Digest step has. Existing steps keep theirs."),
            Field::text("dailyDigestAt", "Daily Digests Go Out At").placeholder("08:00").hint("In each subscriber's own time zone."),
            Field::new("sourceRatePerMin", "New Sources Accept Up To (Requests a Minute)", Kind::Number)
                .hint("For a newly added source. Each source can change its own. 1 to 6000."),
            Field::text("senderName", "Public Sender Name")
                .placeholder("WeManageIt")
                .hint("Shown to external subscribers: the email From name and the Unsubscribe page's title. Default WeManageIt."),
        ],
    );
    f.load = Some(("/api/notify/settings".into(), SETTINGS_INPUT.to_vec()));
    f.inline = true;
    f.stay = true;
    f.submit = "Save".into();
    f.shape = |_, b| {
        if let Some(n) = b["digestSeconds"].as_str().and_then(|s| s.parse::<i64>().ok()) {
            b["digestSeconds"] = Value::from(n);
        }
    };
    f.done = "Changes saved.".into();
    f
}

/// Opens a Notifications form or button; false when the id is not one.
pub fn open(app: &App, id: &str) -> bool {
    match id {
        "nt-web" => app.open_browser(crate::operations::catalog::current().web),
        "nt-settings" => app.open_form(settings_form()),
        _ => return false,
    }
    true
}

/// A form with sample values for `--demo`.
pub fn demo(id: &str) -> Option<Form> {
    (id == "nt-settings").then(|| {
        let mut f = settings_form();
        f.fill(
            &serde_json::json!({"eventDays": 30, "messageDays": 7, "deliveryDays": 90, "digestSeconds": 3600, "dailyDigestAt": "08:00", "sourceRatePerMin": 60, "senderName": "WeManageIt", "version": 1}),
            &SETTINGS_INPUT,
        );
        f.load = None;
        f
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn settings_body_matches_the_web() {
        let mut f = settings_form();
        f.editing = true;
        f.base = json!({"version": 3});
        f.fill(&json!({"eventDays": 30, "messageDays": 7, "deliveryDays": 90, "digestSeconds": 3600, "dailyDigestAt": "08:00", "sourceRatePerMin": 60, "senderName": "WeManageIt", "version": 3}), &SETTINGS_INPUT);
        f.field("messageDays").unwrap().value = "14".into();
        assert!(f.check());
        let b = f.body();
        assert_eq!(b["messageDays"], json!(14));
        assert_eq!(b["digestSeconds"], json!(3600));
        assert_eq!(b["dailyDigestAt"], "08:00");
        assert_eq!(b["version"], json!(3));
    }
}
