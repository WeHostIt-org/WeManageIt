//! Operations forms: declaring an incident.

use serde_json::Value;

use super::{Field, Form, Kind};

/// Declare Incident, as the web's dialog: a title, a severity and a
/// Markdown summary.
pub fn declare_form() -> Form {
    let severities = (1..=4).map(|n| (n.to_string(), format!("SEV{n}"))).collect();
    let mut severity = Field::new("severity", "Severity", Kind::Select(severities));
    severity.choose("3");
    let mut f = Form::new(
        "inc-declare",
        "Declare Incident",
        "POST",
        "/api/incidents",
        vec![Field::text("title", "Title").required(), severity, Field::new("summary", "Summary (Markdown)", Kind::Multi)],
    );
    f.editing = false;
    f.submit = "Declare".into();
    f.shape = |_, b| {
        let n = b["severity"].as_str().and_then(|s| s.parse::<i64>().ok()).unwrap_or(3);
        b["severity"] = Value::from(n);
    };
    f.done = "Incident declared.".into();
    f
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn declare_body_matches_the_web() {
        let mut f = declare_form();
        f.field("title").unwrap().value = "Disk full on nas-01".into();
        f.field("severity").unwrap().choose("2");
        assert!(f.check());
        assert_eq!(f.body(), json!({"title": "Disk full on nas-01", "severity": 2, "summary": ""}));
        assert_eq!((f.method, f.path.as_str()), ("POST", "/api/incidents"));
    }
}
