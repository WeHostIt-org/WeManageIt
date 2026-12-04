//! My Notifications as the web's: your contact methods with Test and Add,
//! quiet hours, and which formats and levels reach you by event type, as
//! a grid changed in place and kept with Save; Mute… and Unmute in the
//! header. Contact details that hold secrets are never shown.

use std::cell::RefCell;
use std::collections::HashMap;

use serde_json::{json, Value};

use super::catalog::{list, s, Items, Side, Spec, Tab};
use crate::forms::{Field as F, Form, Kind};
use crate::TableCell;

const BASE: &str = "/api/me/contact-methods";
const FORMATS: [(&str, &str); 5] = [("inbox", "Inbox"), ("email", "Email"), ("chat", "Chat"), ("push", "Push"), ("sms", "SMS")];
const LEVELS: [(&str, &str); 3] = [("info", "Info"), ("warning", "Warning"), ("critical", "Critical")];
const DIGESTS: [(&str, &str); 4] = [("off", "Off"), ("15m", "15 Minutes"), ("1h", "1 Hour"), ("daily", "Daily")];
const DAYS: [&str; 7] = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const MUTES: [&str; 4] = ["For 1 Hour", "For 8 Hours", "Until Tomorrow 08:00", "For 1 Week"];
const SEND: &str = "M14.536 21.686a.5.5 0 0 0 .937-.024l6.5-19a.496.496 0 0 0-.635-.635l-19 6.5a.5.5 0 0 0-.024.937l7.93 3.18a2 2 0 0 1 1.112 1.11z M21.854 2.147l-10.94 10.939";
const X: &str = "M18 6 6 18 M6 6l12 12";

thread_local! {
    /// The preferences as changed here, and as last read (to tell whether
    /// a reading may replace them), by whose they are: "me" for My
    /// Notifications, a subscriber's ID on their page (Subscribers).
    static DRAFTS: RefCell<HashMap<String, Value>> = RefCell::new(HashMap::new());
    static SAVEDS: RefCell<HashMap<String, Value>> = RefCell::new(HashMap::new());
    static WHO: RefCell<String> = RefCell::new("me".into());
}

/// Whose preferences the grid, its forms and its clicks change next.
pub(crate) fn set_who(who: &str) {
    WHO.with(|w| *w.borrow_mut() = who.to_string());
}

fn who() -> String {
    WHO.with(|w| w.borrow().clone())
}

/// The preferences as changed, of whoever is chosen.
pub(crate) fn draft() -> Option<Value> {
    DRAFTS.with(|d| d.borrow().get(&who()).cloned())
}

/// Forgets a change, as after Save.
pub(crate) fn forget(who: &str) {
    DRAFTS.with(|d| d.borrow_mut().remove(who));
    SAVEDS.with(|d| d.borrow_mut().remove(who));
}

/// What Save sends and what tells a change: the preferences without the
/// mute, which is set apart.
pub(crate) fn editable(p: &Value) -> Value {
    json!({"default": p["default"], "types": p["types"], "quietHours": p["quietHours"]})
}

/// The draft, after a new reading: replaced unless it holds changes.
pub(crate) fn sync(saved: &Value) -> Value {
    let now = editable(saved);
    let key = who();
    let old = SAVEDS.with(|s| s.borrow_mut().insert(key.clone(), now.clone()));
    DRAFTS.with(|d| {
        let mut d = d.borrow_mut();
        let cur = d.get(&key);
        if cur.is_none() || cur == old.as_ref() || cur == Some(&now) {
            d.insert(key.clone(), now);
        }
        d.get(&key).cloned().unwrap_or(Value::Null)
    })
}

fn change(f: impl FnOnce(&mut Value)) {
    DRAFTS.with(|d| {
        if let Some(v) = d.borrow_mut().get_mut(&who()) {
            f(v);
        }
    });
}

/// A row's formats, or the default's when the row has none.
fn formats_of(row: &Value, def: &Value) -> Vec<String> {
    let own: Vec<String> = list(row, "formats").iter().filter_map(|x| x.as_str().map(String::from)).collect();
    if own.is_empty() {
        list(def, "formats").iter().filter_map(|x| x.as_str().map(String::from)).collect()
    } else {
        own
    }
}

/// Ticks or unticks a format, starting from the default's formats.
fn toggle(row: &mut Value, def: &Value, f: &str) {
    let mut now = formats_of(row, def);
    if let Some(i) = now.iter().position(|x| x == f) {
        now.remove(i);
    } else {
        now.push(f.into());
    }
    let ordered: Vec<&str> = FORMATS.iter().map(|x| x.0).filter(|x| now.iter().any(|n| n == x)).collect();
    row["formats"] = json!(ordered);
}

/// The days briefly: every day, weekdays, weekends, or their names.
fn day_list(days: &[i64]) -> String {
    let mut set: Vec<i64> = days.to_vec();
    set.sort_unstable();
    set.dedup();
    match set.as_slice() {
        [] | [0, 1, 2, 3, 4, 5, 6] => "every day".into(),
        [1, 2, 3, 4, 5] => "weekdays".into(),
        [0, 6] => "weekends".into(),
        _ => set.iter().filter_map(|d| DAYS.get(*d as usize).copied()).collect::<Vec<_>>().join(", "),
    }
}

/// The Quiet Hours line, as "22:00 – 07:00, weekdays · Europe/London".
pub(crate) fn quiet_text(q: &Value) -> String {
    if !q.is_object() {
        return "Off".into();
    }
    let days: Vec<i64> = list(q, "days").iter().filter_map(Value::as_i64).collect();
    format!("{} – {}, {} · {}", s(q, "start"), s(q, "end"), day_list(&days), s(q, "timezone"))
}

/// When a mute choice ends, from now in local time.
fn mute_until(choice: usize, now: i64) -> i64 {
    let off = wmi_desktop_platform::utc_offset_minutes() as i64 * 60;
    match choice {
        0 => now + 3600,
        1 => now + 8 * 3600,
        2 => {
            let local = now + off;
            local - local.rem_euclid(86400) + 86400 + 8 * 3600 - off
        }
        _ => now + 7 * 86400,
    }
}

/// "Tue 08:00" in local time, as the web's muted status.
fn local_short(t: &str) -> String {
    let Some(x) = super::secs(t) else { return String::new() };
    let local = x + wmi_desktop_platform::utc_offset_minutes() as i64 * 60;
    let day = DAYS[((local.div_euclid(86400) + 4).rem_euclid(7)) as usize];
    let m = local.rem_euclid(86400) / 60;
    format!("{day} {:02}:{:02}", m / 60, m % 60)
}

fn muted_until(saved: &Value) -> Option<String> {
    let t = s(saved, "mutedUntil");
    super::secs(&t).filter(|x| *x > super::now()).map(|_| t.into_owned())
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

/// The page's other answer: your contact methods.
pub async fn extra(client: &wemanageit::Client) -> Value {
    // Contact methods belong to Incidents, which a standalone app may leave
    // out.
    if !crate::nav::serves_module("incidents") {
        return Value::Array(vec![]);
    }
    client.call("GET", BASE, &[], None).await.map(|v| Value::Array(methods(v))).unwrap_or(Value::Null)
}

/// The web harness's contact methods, for the demo.
pub fn demo_extra() -> Value {
    json!([
        {"id": "cm1", "kind": "email", "label": "Work email", "hint": "k…@example.com", "verified": true, "lastResult": "Delivered", "version": 1},
        {"id": "cm2", "kind": "ntfy", "label": "Phone", "hint": "ntfy.lan/kim-alerts", "verified": true, "lastResult": "Delivered", "version": 2}
    ])
}

fn demo() -> Value {
    json!([{
        "subscriberId": "sb1", "reachable": ["inbox", "email", "push"], "requiredRoutes": ["Critical to on-call"], "mutedUntil": null,
        "default": {"eventType": "", "minLevel": "warning", "formats": ["inbox", "email"], "digest": "off"},
        "types": [
            {"eventType": "server_unreachable", "minLevel": "critical", "formats": ["inbox", "email", "push"], "digest": ""},
            {"eventType": "image_update", "minLevel": "info", "formats": ["inbox"], "digest": "daily"}
        ],
        "quietHours": {"timezone": "Europe/London", "days": [1, 2, 3, 4, 5], "start": "22:00", "end": "07:00"}
    }])
}

fn label_of(all: &[(&str, &'static str)], id: &str, default: bool) -> String {
    if id.is_empty() && default {
        return "Default".into();
    }
    all.iter().find(|x| x.0 == id).map(|x| x.1.to_string()).unwrap_or_else(|| id.to_string())
}

fn options(all: &[(&str, &str)], default: bool) -> Vec<String> {
    let mut o: Vec<String> = if default { vec![] } else { vec!["Default".into()] };
    o.extend(all.iter().map(|x| x.1.to_string()));
    o
}

/// One line of the grid: the default (`is_default`) or an event type.
fn line(row: &Value, def: &Value, reachable: &[String], is_default: bool, inbox: bool) -> crate::KRow {
    use crate::kube::{row as krow, t, Cx};
    let name = if is_default { "Default".to_string() } else { s(row, "eventType").into_owned() };
    let first = if is_default { t("Default").bold().sub("Everything without a row") } else { t(name.clone()).mono().bold() };
    let mut level = t(label_of(&LEVELS, &s(row, "minLevel"), !is_default)).tone(10);
    level.options = super::model(options(&LEVELS, is_default).into_iter().map(Into::into).collect());
    let mut cells = vec![first, level];
    let on = formats_of(row, def);
    for (id, label) in FORMATS.iter().skip(if inbox { 0 } else { 1 }) {
        let mut c = t("").tone(if reachable.iter().any(|r| r == id) { 19 } else { 20 });
        c.on = on.iter().any(|x| x == *id);
        // Its name for screen readers only (tone 19 and 20 draw no words).
        c.text = format!("{label} for {name}").into();
        cells.push(c);
    }
    let mut digest = t(label_of(&DIGESTS, &s(row, "digest"), !is_default)).tone(10);
    digest.options = super::model(options(&DIGESTS, is_default).into_iter().map(Into::into).collect());
    cells.push(digest);
    let mut remove = t("");
    if !is_default {
        remove.icons = super::model(vec![crate::KIcon { d: X.into(), label: format!("Remove the row for {name}").into(), off: false }]);
    }
    cells.push(remove);
    krow(cells)
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{act, one, plus, row as krow, sec, t, Cx};
    let saved = p.items.first().cloned().unwrap_or(Value::Null);
    let meta = "What reaches you, where, and when.";
    if !saved.is_object() {
        let mut wait = sec("my-wait", 15, "");
        wait.note = "Loading…".into();
        crate::panels::show(st, "my-notifications", meta, vec![], vec![one(wait)]);
        return;
    }
    set_who("me");
    let draft = sync(&saved);
    let dirty = draft != editable(&saved);
    let muted = muted_until(&saved);
    let head = |id: &str, label: &str, primary: bool| crate::ActionItem { id: id.into(), label: label.into(), primary, needs_row: false, danger: false };
    let actions = vec![if muted.is_some() { head("my-unmute", "Unmute", false) } else { head("my-mute", "Mute…", false) }, head("my-save", "Save", true)];
    let mut bands = vec![];
    if dirty {
        let mut n = sec("my-dirty", 15, "");
        n.note = "Unsaved changes. Nothing applies until Save.".into();
        n.note_tone = 4;
        bands.push(one(n));
    }
    // Contact methods, then Quiet Hours.
    let mut left = sec("my-methods", 2, "Contact Methods");
    left.actions = super::model(vec![plus(act("my-add", "Add", false))]);
    let mut rows = vec![];
    let ms = p.chart.clone().unwrap_or(Value::Null);
    let ms = ms.as_array().cloned().unwrap_or_default();
    let words = |text: &str| {
        let mut r = krow(vec![t(text)]);
        r.kind = 36;
        r
    };
    if ms.is_empty() {
        rows.push(words("No contact methods yet. Your inbox works without one; add email, SMS, a push app or chat to be reached elsewhere."));
    }
    for m in &ms {
        let verified = m["verified"].as_bool() == Some(true);
        let mut test = t("");
        test.button = "Test".into();
        test.lead = SEND.into();
        let mut r = krow(vec![
            t(s(m, "kind").into_owned()),
            t(s(m, "label").into_owned()).sub(s(m, "hint").into_owned()),
            t(if verified { "Verified" } else { "Not Verified" }).tone(if verified { 1 } else { 2 }),
            test,
        ]);
        r.kind = 35;
        rows.push(r);
    }
    rows.push(words("The same contact methods page you about incidents; remove or set their paging on My On-Call."));
    let mut quiet = t("Quiet Hours").sub(quiet_text(&draft["quietHours"])).sub2("Critical notifications still arrive unless a route says otherwise.");
    quiet.button = "Edit".into();
    let mut q = krow(vec![quiet]);
    q.kind = 37;
    rows.push(q);
    left.rows = super::model(rows);
    // The grid: the default, then a row per event type.
    let reachable: Vec<String> = list(&saved, "reachable").iter().filter_map(|x| x.as_str().map(String::from)).collect();
    let mut right = grid("my-prefs", &draft, &reachable, true);
    let required: Vec<String> = list(&saved, "requiredRoutes").iter().filter_map(|x| x.as_str().map(String::from)).collect();
    right.footer = if required.is_empty() {
        "Critical events are never held for a digest or quiet hours.".into()
    } else {
        format!(
            "Critical events are never held for a digest or quiet hours. Routes marked Required (now: {}) reach you past your minimum level and mute, by the methods you tick.",
            required.join(", ")
        )
        .into()
    };
    bands.push(crate::KBand { a: left, b: right, pair: true, wa: 0.33, ..Default::default() });
    crate::panels::show(st, "my-notifications", meta, actions, bands);
    st.set_list_tag(muted.as_deref().map(|m| format!("Muted until {}", local_short(m))).unwrap_or_default().into());
    st.set_list_tag_tone(2);
    st.set_list_header_menu_id(if muted.is_some() { "" } else { "my-mute" }.into());
    st.set_list_header_menu(super::model(MUTES.iter().map(|m| (*m).into()).collect()));
    st.set_list_header_off(if dirty { "" } else { "my-save" }.into());
}

/// The Preferences grid: the default, then a row per event type, with
/// Add Row. A subscriber's page leaves out Inbox (`inbox` false).
pub(crate) fn grid(id: &str, draft: &Value, reachable: &[String], inbox: bool) -> crate::KSec {
    use crate::kube::{act, plus, sec};
    let def = &draft["default"];
    let mut rows = vec![line(def, def, reachable, true, inbox)];
    rows.extend(list(draft, "types").iter().map(|r| line(r, def, reachable, false, inbox)));
    let mut head_cols = vec!["Event Types", "Minimum Level"];
    head_cols.extend(FORMATS.iter().skip(if inbox { 0 } else { 1 }).map(|f| f.1));
    head_cols.extend(["Digest", ""]);
    // Without the inbox (a subscriber's page, beside Details) the grid is
    // narrower, so the Digest choice fits inside the panel.
    let mut widths = if inbox { vec![190.0, 150.0] } else { vec![170.0, 130.0] };
    widths.extend(std::iter::repeat_n(if inbox { 72.0 } else { 62.0 }, if inbox { 5 } else { 4 }));
    widths.extend(if inbox { [150.0, 56.0] } else { [124.0, 40.0] });
    let mut k = crate::kube::wide_table(sec(id, 0, "Preferences"), &head_cols, &widths, rows);
    let mut add_row = plus(act("my-add-row", "Add Row", false));
    add_row.off = list(draft, "types").len() >= 100;
    k.actions = super::model(vec![add_row]);
    k
}

/// A click on the grid; `inbox` as drawn. False when it is not one.
pub(crate) fn grid_act(app: &crate::App, id: &str, row: i32, item: i32, inbox: bool) -> bool {
    let r = row.max(0) as usize;
    match id {
        "my-add-row" => app.open_form(add_row_form()),
        "cell-choice" => {
            let (col, i) = (item / 100, (item % 100) as usize);
            change(|v| {
                let (all, key): (&[(&str, &str)], &str) = if col == 1 { (&LEVELS, "minLevel") } else { (&DIGESTS, "digest") };
                let target = if r == 0 { &mut v["default"] } else { &mut v["types"][r - 1] };
                // The default has no "Default" choice.
                let at = if r == 0 { Some(i) } else { i.checked_sub(1) };
                target[key] = json!(at.and_then(|a| all.get(a)).map(|x| x.0).unwrap_or(""));
            });
            app.render();
        }
        "cell-check" => {
            let skip = if inbox { 0 } else { 1 };
            let Some((f, _)) = FORMATS.get((item - 2).max(0) as usize + skip) else { return true };
            change(|v| {
                let def = v["default"].clone();
                let target = if r == 0 { &mut v["default"] } else { &mut v["types"][r - 1] };
                toggle(target, &def, f);
            });
            app.render();
        }
        "cell-icon" if r > 0 => {
            change(|v| {
                if let Some(a) = v["types"].as_array_mut() {
                    if r - 1 < a.len() {
                        a.remove(r - 1);
                    }
                }
            });
            app.render();
        }
        _ => return false,
    }
    true
}

fn method(app: &crate::App, i: usize) -> Option<Value> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { p.chart.as_ref().and_then(|c| c.get(i).cloned()) } else { None }).flatten()
}

/// A click on the page: Add, Test, Edit, a choice, a tick or a removal.
pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, item: i32) {
    let r = row.max(0) as usize;
    match (sid, id) {
        ("my-methods", "my-add") => app.open_form(crate::operations::contacts::add_form(BASE)),
        ("my-methods", "cell-button") if item == 3 => {
            // The methods start at the first row.
            if let Some(m) = method(app, r) {
                crate::operations::contacts::test(app, BASE, &m);
            }
        }
        ("my-methods", "cell-button") => {
            set_who("me");
            app.open_form(quiet_form());
        }
        ("my-prefs", _) => {
            set_who("me");
            grid_act(app, id, row, item, true);
        }
        _ => {}
    }
}

/// Save, Mute… (a choice) and Unmute.
pub fn header(app: &crate::App, id: &str) -> bool {
    let mute = |until: Value, done: &str| app.request("PUT", "/api/me/notify/mute".into(), Some(json!({ "until": until })), done);
    match id {
        "my-save" => {
            set_who("me");
            let Some(v) = draft() else { return true };
            app.request("PUT", "/api/me/notify/preferences".into(), Some(v), "Changes saved.");
        }
        "my-unmute" => mute(Value::Null, "Unmuted."),
        _ => {
            let Some(i) = id.strip_prefix("my-mute:").and_then(|x| x.parse::<usize>().ok()) else { return false };
            mute(json!(super::oncall::stamp(mute_until(i, super::now()))), "Muted.");
        }
    }
    true
}

fn valid_clock(t: &str) -> bool {
    let b = t.as_bytes();
    b.len() == 5 && b[2] == b':' && t[..2].parse::<u8>().is_ok_and(|h| h < 24) && t[3..].parse::<u8>().is_ok_and(|m| m < 60)
}

/// Quiet Hours: on or off, from and until, the days and the time zone.
pub(crate) fn quiet_form() -> Form {
    let q = draft().map(|v| v["quietHours"].clone()).unwrap_or(Value::Null);
    let on = q.is_object();
    let mut tick = F::new("on", "Quiet Hours", Kind::Check);
    tick.on = on;
    let clock = |key: &'static str, label: &str, v: &str| F::text(key, label).value(v).placeholder("HH:MM").valid(valid_clock, "Write it as HH:MM.").half();
    let mut days = F::new("days", "Days", Kind::Checks(DAYS.iter().enumerate().map(|(i, d)| (i.to_string(), d.to_string())).collect()));
    let chosen: Vec<i64> = if on { list(&q, "days").iter().filter_map(Value::as_i64).collect() } else { (0..7).collect() };
    days.picked = (0..7).map(|i| chosen.contains(&i)).collect();
    days.across = true;
    let zone = if on { s(&q, "timezone").into_owned() } else { "UTC".into() };
    let fields = vec![
        tick,
        clock("start", "From", if on { &q["start"] } else { &Value::Null }.as_str().unwrap_or("22:00")),
        clock("end", "Until", if on { &q["end"] } else { &Value::Null }.as_str().unwrap_or("07:00")),
        days,
        F::text("timezone", "Time Zone").value(&zone).hint("Messages are held until the quiet hours end, then sent. Critical notifications still arrive."),
    ];
    let mut f = Form::new("my-quiet", "Quiet Hours", "PUT", "", fields);
    f.submit = "Done".into();
    f.local = Some(|app, b| {
        let q = if b["on"].as_bool() == Some(true) {
            let days: Vec<i64> = list(&b, "days").iter().filter_map(|x| x.as_str().and_then(|d| d.parse().ok())).collect();
            json!({"timezone": s(&b, "timezone").trim(), "days": days, "start": s(&b, "start").trim(), "end": s(&b, "end").trim()})
        } else {
            Value::Null
        };
        change(|v| v["quietHours"] = q);
        app.close_form();
        app.render();
    });
    f
}

/// Why an event type or glob cannot have a new row.
fn valid_type(t: &str, taken: &[String]) -> Option<&'static str> {
    let v = t.trim().to_lowercase();
    if v.is_empty() {
        Some("Name an event type or a glob such as gitlab.*.")
    } else if v == "*" {
        Some("Every type is the Default row.")
    } else if v.contains(char::is_whitespace) || v.contains('/') || v.len() > 200 {
        Some("Event types have no spaces or slashes.")
    } else if taken.contains(&v) {
        Some("This event type already has a row.")
    } else {
        None
    }
}

/// Add Row: an event type or a glob, starting as a copy of the default.
fn add_row_form() -> Form {
    let field = F::text("eventType", "Event Types")
        .required()
        .hint("An event type such as gitlab.pipeline.failed, or a glob such as gitlab.*. Suggestions come from the event types Core knows.");
    let mut f = Form::new("my-add-row", "Add Row", "POST", "", vec![field]);
    f.intro = "The new row starts as a copy of Default, so nothing changes until a box is changed.".into();
    f.submit = "Add Row".into();
    f.local = Some(|app, b| {
        let v = s(&b, "eventType").trim().to_lowercase();
        let taken: Vec<String> = draft().map(|x| list(&x, "types").iter().map(|r| s(r, "eventType").into_owned()).collect()).unwrap_or_default();
        if let Some(why) = valid_type(&v, &taken) {
            if let Some(f) = app.form.borrow_mut().as_mut() {
                f.busy = false;
                f.error = why.into();
            }
            app.form_paint(true);
            return;
        }
        change(|d| {
            let formats = d["default"]["formats"].clone();
            if let Some(a) = d["types"].as_array_mut() {
                a.push(json!({"eventType": v, "minLevel": "", "formats": formats, "digest": ""}));
            } else {
                d["types"] = json!([{"eventType": v, "minLevel": "", "formats": formats, "digest": ""}]);
            }
        });
        app.close_form();
        app.render();
    });
    f
}

fn cells(_v: &Value, _now: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _now: i64) -> Side {
    Side::default()
}

pub static MY_NOTIFICATIONS: Spec = Spec {
    slug: "my-notifications",
    crumb: "Notifications › My Notifications",
    title: "My Notifications",
    description: "What reaches you, where, and when.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/me/notify/preferences",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Event Types", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No preferences.",
        body: None,
        chart: None,
        demo,
    }],
    web: "/#My%20notifications",
    live: "api:/me/notify/preferences",
    hint: "Contact methods are removed, and their paging set, on My On-Call",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn ticks_from_the_default_and_keeps_the_web_order() {
        let def = json!({"formats": ["inbox", "email"]});
        let mut row = json!({"eventType": "x", "formats": []});
        toggle(&mut row, &def, "push");
        assert_eq!(row["formats"], json!(["inbox", "email", "push"]));
        toggle(&mut row, &def, "inbox");
        assert_eq!(row["formats"], json!(["email", "push"]));
    }

    #[test]
    fn says_quiet_hours_and_checks_rows_as_the_web() {
        let q = json!({"timezone": "Europe/London", "days": [1, 2, 3, 4, 5], "start": "22:00", "end": "07:00"});
        assert_eq!(quiet_text(&q), "22:00 – 07:00, weekdays · Europe/London");
        assert_eq!(quiet_text(&Value::Null), "Off");
        assert_eq!(day_list(&[0, 6]), "weekends");
        assert_eq!(day_list(&[1, 3]), "Mon, Wed");
        let taken = vec!["backup.*".to_string()];
        assert!(valid_type("Backup.*", &taken).is_some());
        assert!(valid_type("*", &taken).is_some());
        assert!(valid_type("a b", &taken).is_some());
        assert!(valid_type("gitlab.*", &taken).is_none());
        assert!(valid_clock("22:00") && !valid_clock("24:00") && !valid_clock("7:00"));
    }

    #[test]
    fn mutes_until_the_right_time() {
        let now = 1_000_000;
        assert_eq!(mute_until(0, now), now + 3600);
        assert_eq!(mute_until(3, now), now + 7 * 86400);
        assert!(mute_until(2, now) > now);
    }
}
