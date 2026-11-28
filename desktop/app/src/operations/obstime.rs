//! The Observe pages' time range, as the web's TimePicker: a header button
//! naming the range ("Last 6 hours") opens a dialog with the presets and
//! From / To (relative times such as now-6h, milliseconds or RFC 3339).
//! The Logs, Metrics and Traces browsers each keep their own, as the
//! web's (Logs starts on the last 6 hours, the others on the last hour).

use std::sync::Mutex;

use serde_json::{json, Value};

use crate::forms::{Field as F, Form, Kind as FK};

/// Each page's range: (page, from, to).
static RANGE: Mutex<Vec<(String, String, String)>> = Mutex::new(Vec::new());
/// The page whose dialog is open.
static OPEN: Mutex<String> = Mutex::new(String::new());

/// The web's presets: (label, from).
pub const PRESETS: [(&str, &str); 11] = [
    ("Last 5 minutes", "now-5m"),
    ("Last 15 minutes", "now-15m"),
    ("Last 30 minutes", "now-30m"),
    ("Last 1 hour", "now-1h"),
    ("Last 3 hours", "now-3h"),
    ("Last 6 hours", "now-6h"),
    ("Last 12 hours", "now-12h"),
    ("Last 24 hours", "now-24h"),
    ("Last 2 days", "now-2d"),
    ("Last 7 days", "now-7d"),
    ("Last 30 days", "now-30d"),
];

/// A page's range as Core takes it: (from, to), by default the web's.
pub fn get(page: &str) -> (String, String) {
    let found = RANGE.lock().ok().and_then(|r| r.iter().find(|x| x.0 == page).map(|x| (x.1.clone(), x.2.clone())));
    found.unwrap_or_else(|| (if page == "logs" { "now-6h" } else { "now-1h" }.into(), "now".into()))
}

pub fn set(page: &str, from: &str, to: &str) {
    if let Ok(mut r) = RANGE.lock() {
        r.retain(|x| x.0 != page);
        r.push((page.to_string(), from.to_string(), to.to_string()));
    }
}

/// The range's words, as the web's describeRange.
pub fn label(page: &str) -> String {
    let (from, to) = get(page);
    if to == "now" {
        if let Some(p) = PRESETS.iter().find(|p| p.1 == from) {
            return p.0.to_string();
        }
    }
    format!("{from} to {to}")
}

/// Seconds before now of a time: "now-6h", "now", epoch milliseconds or
/// RFC 3339.
fn ago_secs(t: &str, now: i64) -> i64 {
    let t = t.trim();
    if t == "now" {
        return 0;
    }
    if let Some(rel) = t.strip_prefix("now-") {
        let (n, unit) = rel.split_at(rel.len().saturating_sub(1));
        let k = match unit {
            "s" => 1,
            "m" => 60,
            "h" => 3600,
            "d" => 86_400,
            "w" => 604_800,
            _ => 0,
        };
        return n.parse::<i64>().unwrap_or(0) * k;
    }
    if let Ok(ms) = t.parse::<i64>() {
        return now - ms / 1000;
    }
    t.parse::<jiff::Timestamp>().map(|ts| now - ts.as_second()).unwrap_or(0)
}

/// The range's length in seconds (at least one).
pub fn span(page: &str) -> i64 {
    let (from, to) = get(page);
    let now = super::now();
    (ago_secs(&from, now) - ago_secs(&to, now)).max(1)
}

/// The header button.
pub fn action(page: &str) -> crate::ActionItem {
    crate::ActionItem { id: "ox-time".into(), label: label(page).into(), primary: false, needs_row: false, danger: false }
}

/// The chart's start and end words.
pub fn ends(page: &str) -> (String, String) {
    let (from, to) = get(page);
    let words = |t: &str| {
        if t == "now" {
            "Now".to_string()
        } else if let Some(rel) = t.strip_prefix("now-") {
            format!("{rel} ago")
        } else {
            t.to_string()
        }
    };
    (words(&from), words(&to))
}

/// The Time Range dialog: a preset, or From and To.
pub fn form(page: &str) -> Form {
    if let Ok(mut o) = OPEN.lock() {
        *o = page.to_string();
    }
    let (from, to) = get(page);
    dialog("ox-time", &from, &to, apply)
}

/// The dialog on any range: `id` names it and `apply` takes its body
/// (read with chosen).
pub fn dialog(id: &str, from: &str, to: &str, apply: fn(&crate::App, Value)) -> Form {
    let mut preset = F::new("_preset", "", FK::Radio(PRESETS.iter().map(|p| (p.1.to_string(), p.0.to_string())).collect()));
    preset.choose(if to == "now" { from } else { "" });
    // The presets as the popover's list at the left (form.slint).
    preset.item = 28;
    let mut note = F::new("", "", FK::Note);
    note.item = 6;
    note.hint = "Relative times such as now-6h, milliseconds or RFC 3339.".into();
    let now = super::now();
    let fields = vec![
        preset,
        F::text("_from", "From").placeholder("now-6h").value(from),
        F::text("_to", "To").placeholder("now").value(to),
        F::text("_start", "Or pick the start").placeholder(PICK).value(&local(now - ago_secs(from, now))),
        F::text("_end", "And the end").placeholder(PICK).value(&local(now - ago_secs(to, now))),
        note,
    ];
    let mut f = Form::new(id, "Time Range", "POST", String::new(), fields);
    f.submit = "Apply Time Range".into();
    // A popover under the range button, as the web's: no Cancel, a click
    // beside it closes it.
    f.place = 6;
    f.left = true;
    f.cancel = String::new();
    f.base = json!({ "from": from, "to": to });
    // A preset sets From and To; a day and time picked sets its end; typing
    // in From and To is kept.
    f.adjust = |f| {
        let value = |f: &Form, k: &str| f.fields.iter().find(|x| x.key == k).map(|x| x.value.clone()).unwrap_or_default();
        let put = |f: &mut Form, k: &str, v: String| {
            if let Some(x) = f.fields.iter_mut().find(|x| x.key == k) {
                x.value = v;
            }
        };
        let now = super::now();
        let chosen = f.get("_preset").map(|x| x.choice().to_string()).unwrap_or_default();
        let last = f.base["preset"].as_str().unwrap_or_default().to_string();
        if !chosen.is_empty() && chosen != last {
            f.base["preset"] = json!(chosen);
            put(f, "_from", chosen.clone());
            put(f, "_to", "now".into());
            put(f, "_start", local(now - ago_secs(&chosen, now)));
            put(f, "_end", local(now));
        }
        for (pick, end) in [("_start", "_from"), ("_end", "_to")] {
            let v = value(f, pick);
            if f.base[pick].as_str() != Some(v.as_str()) {
                f.base[pick] = json!(v);
                if let Some(at) = picked(&v) {
                    put(f, end, at);
                    if let Some(p) = f.fields.iter_mut().find(|x| x.key == "_preset") {
                        p.choose("");
                    }
                    f.base["preset"] = json!("");
                }
            }
        }
    };
    f.local = Some(apply);
    let initial = f.get("_preset").map(|x| x.choice().to_string()).unwrap_or_default();
    f.base["preset"] = json!(initial);
    for k in ["_start", "_end"] {
        let v = f.fields.iter().find(|x| x.key == k).map(|x| x.value.clone()).unwrap_or_default();
        f.base[k] = json!(v);
    }
    f
}

/// The picked day and time's form, as the web's datetime-local box.
const PICK: &str = "yyyy-mm-dd hh:mm";

/// Epoch seconds as a local day and time: 2026-11-25 02:24.
fn local(secs: i64) -> String {
    jiff::Timestamp::from_second(secs).map(|t| t.to_zoned(jiff::tz::TimeZone::system()).strftime("%Y-%m-%d %H:%M").to_string()).unwrap_or_default()
}

/// A local day and time typed or picked, as RFC 3339 for Core.
fn picked(v: &str) -> Option<String> {
    let dt = jiff::civil::DateTime::strptime("%Y-%m-%d %H:%M", v.trim()).ok()?;
    dt.to_zoned(jiff::tz::TimeZone::system()).ok().map(|z| z.timestamp().to_string())
}
/// The dialog's From and To (blank: the last hour, to now).
pub fn chosen(body: &Value) -> (String, String) {
    let from = body["_from"].as_str().map(str::trim).filter(|x| !x.is_empty()).unwrap_or("now-1h").to_string();
    let to = body["_to"].as_str().map(str::trim).filter(|x| !x.is_empty()).unwrap_or("now").to_string();
    (from, to)
}

fn apply(app: &crate::App, body: Value) {
    let (from, to) = chosen(&body);
    let page = OPEN.lock().map(|o| o.clone()).unwrap_or_default();
    set(&page, &from, &to);
    app.close_form();
    super::checkouts::again(app);
}

/// The header's Time Range button, on any page that has it.
pub fn header(app: &crate::App, page: &str, id: &str) -> bool {
    if id != "ox-time" {
        return false;
    }
    app.open_form(form(page));
    true
}

/// Explore with these queries over the range, in the embedded web view (its
/// query editors are rich), as the web's openExplore.
pub fn open_explore(page: &str, uid: &str, queries: Value) {
    let (from, to) = get(page);
    let hash = format!(
        "/#observe/explore?ds={}&queries={}&from={}&to={}",
        crate::search::encode(uid),
        crate::search::encode(&queries.to_string()),
        crate::search::encode(&from),
        crate::search::encode(&to)
    );
    if let Some(rc) = crate::APP.with(|a| a.borrow().clone()) {
        rc.open_web(&hash);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_range_reads_as_the_web() {
        assert_eq!(ago_secs("now-6h", 0), 21_600);
        assert_eq!(ago_secs("now", 0), 0);
        assert_eq!(ago_secs("2000", 10), 8);
        assert_eq!(label("logs"), "Last 6 hours");
        assert_eq!(label("traces"), "Last 1 hour");
        set("traces", "now-3h", "now");
        assert_eq!(label("traces"), "Last 3 hours");
        assert_eq!(label("metrics"), "Last 1 hour");
    }
}
