//! Security & Access: the Activity page's filter form and Verify Chain.

use std::cell::RefCell;

use serde_json::Value;

use super::{Field, Form, Kind, Look, BASE};
use crate::{on_ui, App};

pub static LOOKS: &[Look] = &[Look { slug: "activity", tab: 0, place: 2, side_off: true, start: Some("act-filter"), ..BASE }];

/// The web's filter names, in its order (Audit.tsx filterNames).
const FILTERS: [&str; 8] = ["category", "actor", "action", "outcome", "resource", "q", "from", "to"];

thread_local! {
    /// The filters applied to Activity, sent with its request.
    static APPLIED: RefCell<Vec<(&'static str, String)>> = const { RefCell::new(Vec::new()) };
    /// The categories Core has logged, for the Category choice.
    static CATEGORIES: RefCell<Vec<String>> = const { RefCell::new(Vec::new()) };
}

/// The applied filters as the request's query.
pub fn audit_query() -> Vec<(&'static str, String)> {
    APPLIED.with(|a| a.borrow().clone())
}

/// Activity's filter form, as the web's: it filters the list below rather
/// than sending anything.
pub fn filter_form(categories: &[String]) -> Form {
    let mut cats = vec![(String::new(), "All".to_string())];
    cats.extend(categories.iter().map(|c| (c.clone(), c.clone())));
    let outcomes =
        [("", "Any"), ("success", "Success"), ("failure", "Anything but success"), ("denied", "Denied"), ("failed", "Failed"), ("interrupted", "Interrupted")]
            .iter()
            .map(|(v, l)| (v.to_string(), l.to_string()))
            .collect();
    let mut f = Form::new(
        "act-filter",
        "Filter Activity",
        "GET",
        "/api/audit",
        vec![
            Field::new("category", "Category", Kind::Select(cats)),
            Field::text("actor", "Person"),
            Field::text("action", "Event").hint("Exact, or a prefix ending in . (auth.)"),
            Field::new("outcome", "Result", Kind::Select(outcomes)),
            Field::text("resource", "Resource contains"),
            Field::text("q", "Text anywhere"),
            Field::text("from", "From").placeholder("2026-11-01"),
            Field::text("to", "To").placeholder("2026-11-20"),
        ],
    );
    let applied = audit_query();
    for x in &mut f.fields {
        if let Some((_, v)) = applied.iter().find(|(k, _)| *k == x.key) {
            match x.kind {
                Kind::Select(_) => x.choose(v),
                _ => x.value = v.clone(),
            }
        }
    }
    f.submit = "Apply Filters".into();
    f.buttons = vec![("act-clear", "Clear".into())];
    f.local = Some(apply);
    f
}

fn apply(app: &App, body: Value) {
    let chosen: Vec<(&'static str, String)> =
        FILTERS.iter().filter_map(|k| body.get(*k).and_then(Value::as_str).map(str::trim).filter(|v| !v.is_empty()).map(|v| (*k, v.to_string()))).collect();
    let none = chosen.is_empty();
    APPLIED.with(|a| *a.borrow_mut() = chosen);
    app.load();
    app.summary(if none { "Showing all activity." } else { "Filters applied." });
}

/// Opens the filter form now, and fills the Category choice once Core says
/// which categories it has logged.
fn open_filter(app: &App) {
    let cached = CATEGORIES.with(|c| c.borrow().clone());
    app.open_form(filter_form(&cached));
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let Ok(facets) = client.call("GET", "/api/audit/facets", &[], None).await else { return };
        let cats: Vec<String> = facets["categories"].as_array().into_iter().flatten().filter_map(Value::as_str).map(str::to_string).collect();
        on_ui(move |app, _| {
            CATEGORIES.with(|c| *c.borrow_mut() = cats.clone());
            {
                let mut slot = app.form.borrow_mut();
                let Some(f) = slot.as_mut().filter(|f| f.title == "Filter Activity") else { return };
                let fresh = filter_form(&cats);
                if let (Some(old), Some(new)) = (f.fields.first_mut(), fresh.fields.into_iter().next()) {
                    let keep = old.choice().to_string();
                    *old = new;
                    old.choose(&keep);
                }
            }
            app.form_paint(true);
        });
    });
}

/// Verify Chain: Core checks the audit log's hash chain.
fn verify(app: &App) {
    let Some(client) = app.client() else { return };
    app.summary("Verifying the chain…");
    app.rt.spawn(async move {
        let answer = client.call("GET", "/api/audit/verify", &[], None).await;
        on_ui(move |app, _| match answer {
            Ok(v) => app.summary(chain_text(&v)),
            Err(e) => app.summary(format!("Not done: {}", crate::pages::explain(&e))),
        });
    });
}

/// The web's chain status as one line.
pub fn chain_text(v: &Value) -> String {
    let n = |k: &str| v[k].as_i64().unwrap_or(0);
    let head: String = v["head"].as_str().unwrap_or_default().chars().take(16).collect();
    let anchor = if n("anchor") > 0 { format!(" after entry {} (retention)", n("anchor")) } else { String::new() };
    let mut text = format!(
        "{}: {} sealed entries verified{anchor}; {} waiting to be sealed. Head {}: {head}.",
        if v["ok"].as_bool() == Some(true) { "The chain is intact" } else { "The chain is broken" },
        n("verified"),
        n("unsealed"),
        n("headSeq"),
    );
    for p in v["problems"].as_array().into_iter().flatten() {
        text.push_str(&format!(" Sequence {} (entry #{}): {}.", p["seq"], p["id"], p["reason"].as_str().unwrap_or_default()));
    }
    text
}

/// Opens a Security form or runs its button; false when the id is not one.
pub fn open(app: &App, id: &str) -> bool {
    match id {
        "act-filter" => open_filter(app),
        "act-refresh" => app.load(),
        "act-verify" => verify(app),
        _ => return false,
    }
    true
}

/// A button beside Apply Filters.
pub fn button(app: &App, id: &str) -> bool {
    if id != "act-clear" {
        return false;
    }
    APPLIED.with(|a| a.borrow_mut().clear());
    let cached = CATEGORIES.with(|c| c.borrow().clone());
    app.open_form(filter_form(&cached));
    if let Some(f) = app.form.borrow_mut().as_mut() {
        f.inline = true;
    }
    app.form_paint(true);
    app.load();
    true
}

/// A form with sample choices for `--demo`.
pub fn demo(id: &str) -> Option<Form> {
    (id == "act-filter").then(|| filter_form(&["auth".into(), "change".into(), "operation".into(), "read".into()]))
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn chain_reads_as_the_web() {
        let v = json!({"ok": true, "verified": 9920, "headSeq": 9921, "head": "1f2e3d4c5b6a79881f2e", "unsealed": 1, "anchor": 0, "problems": []});
        assert_eq!(chain_text(&v), "The chain is intact: 9920 sealed entries verified; 1 waiting to be sealed. Head 9921: 1f2e3d4c5b6a7988.");
        let bad = json!({"ok": false, "verified": 10, "headSeq": 12, "head": "ab", "unsealed": 0, "anchor": 5, "problems": [{"seq": 11, "id": 40, "reason": "digest does not match"}]});
        assert!(chain_text(&bad).starts_with("The chain is broken: 10 sealed entries verified after entry 5 (retention)"));
        assert!(chain_text(&bad).ends_with("Sequence 11 (entry #40): digest does not match."));
    }

    #[test]
    fn filters_come_from_the_form() {
        let mut f = filter_form(&["auth".into()]);
        f.field("category").unwrap().choose("auth");
        f.field("actor").unwrap().value = "kyle".into();
        let b = f.body();
        assert_eq!(b["category"], "auth");
        assert_eq!(b["actor"], "kyle");
    }
}
