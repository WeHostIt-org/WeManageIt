//! The one place the app's own pages turn times into text, as the web's
//! `web/src/lib/datetime.ts`. Every date and time a native page shows goes
//! through here and follows the person's date and time settings
//! (docs/DATE-TIME.md): their own choice, else the instance default, else
//! this computer ("auto" at both levels). API values stay RFC 3339 in UTC;
//! this is display only.

use std::sync::RwLock;

use serde_json::{json, Value};

pub const DATE_FORMATS: [&str; 5] = ["auto", "ymd", "dmy", "mdy", "dmony"];
pub const CLOCKS: [&str; 3] = ["auto", "12", "24"];
pub const WEEK_STARTS: [&str; 4] = ["auto", "monday", "sunday", "saturday"];

const DAY: i64 = 86_400;
const MONTHS: [&str; 12] = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/// One set of choices: the person's own, the instance default, or the
/// two merged. Each field is "auto" or one of the API's values.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Prefs {
    /// "auto" or an IANA zone such as Europe/Berlin.
    pub time_zone: String,
    pub date_format: String,
    pub clock: String,
    pub week_start: String,
}

impl Default for Prefs {
    fn default() -> Self {
        Prefs { time_zone: "auto".into(), date_format: "auto".into(), clock: "auto".into(), week_start: "auto".into() }
    }
}

/// Whether the time zone database knows a zone name.
pub fn valid_zone(zone: &str) -> bool {
    !zone.is_empty() && zone != "auto" && jiff::tz::TimeZone::get(zone).is_ok()
}

/// Reads received preferences, keeping only known values; anything else
/// is "auto" (the web's parsePrefs).
pub fn parse(v: &Value) -> Prefs {
    let pick = |key: &str, allowed: &[&str]| -> String {
        let x = v.get(key).and_then(Value::as_str).unwrap_or("");
        if allowed.contains(&x) {
            x.to_string()
        } else {
            "auto".into()
        }
    };
    let zone = v.get("timeZone").and_then(Value::as_str).unwrap_or("auto");
    Prefs {
        time_zone: if valid_zone(zone) { zone.to_string() } else { "auto".into() },
        date_format: pick("dateFormat", &DATE_FORMATS),
        clock: pick("clock", &CLOCKS),
        week_start: pick("weekStart", &WEEK_STARTS),
    }
}

/// The body PUT /api/me/datetime takes.
pub fn to_json(p: &Prefs) -> Value {
    json!({ "timeZone": p.time_zone, "dateFormat": p.date_format, "clock": p.clock, "weekStart": p.week_start })
}

/// The person's own choice over the instance default, field by field;
/// "auto" in the person's choice means "use the default" (mergePrefs).
pub fn merge(own: &Prefs, instance: &Prefs) -> Prefs {
    let one = |a: &String, b: &String| if a != "auto" { a.clone() } else { b.clone() };
    Prefs {
        time_zone: one(&own.time_zone, &instance.time_zone),
        date_format: one(&own.date_format, &instance.date_format),
        clock: one(&own.clock, &instance.clock),
        week_start: one(&own.week_start, &instance.week_start),
    }
}

/// What "auto" means on this computer, from its language and region.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Locale {
    /// "mdy" (as the United States writes 12/8/2026), "dmy" or "ymd".
    pub order: &'static str,
    pub h12: bool,
    /// 0 Sunday to 6 Saturday.
    pub first_day: u8,
}

/// The United States' layout, which the app used before these settings
/// and keeps where the computer does not say.
pub const US: Locale = Locale { order: "mdy", h12: true, first_day: 0 };

/// A locale tag such as en-GB, de_DE.UTF-8 or ja-JP as the layout it uses.
pub fn locale_of(tag: &str) -> Locale {
    let tag = tag.split(['.', '@']).next().unwrap_or("");
    let mut parts = tag.split(['-', '_']);
    let lang = parts.next().unwrap_or("").to_ascii_lowercase();
    let region = parts.find(|p| p.len() == 2 && p.chars().all(|c| c.is_ascii_alphabetic())).map(|p| p.to_ascii_uppercase()).unwrap_or_default();
    if lang.is_empty() || lang == "c" || lang == "posix" || (lang == "en" && (region.is_empty() || region == "US")) {
        return US;
    }
    // The web's regions whose week starts on Sunday or Saturday.
    const SUNDAY: &str = "US CA MX BR JP KR TW HK IL PH SA ZA IN ID TH KE GT HN NI PA PE PR VE CO DO SV PY BZ JM ZW BS AG";
    const SATURDAY: &str = "AE AF BH DJ DZ EG IQ IR JO KW LY OM QA SD SY";
    const H12: &str = "US CA AU NZ IN PH PK BD EG SA";
    let has = |list: &str| !region.is_empty() && list.split(' ').any(|r| r == region);
    let ymd =
        matches!(lang.as_str(), "zh" | "ja" | "ko" | "hu" | "lt" | "sv" | "mn") || matches!(region.as_str(), "CN" | "JP" | "KR" | "TW" | "HU" | "LT" | "SE");
    Locale {
        order: if ymd {
            "ymd"
        } else if region == "US" || region == "PH" || region == "FM" {
            "mdy"
        } else {
            "dmy"
        },
        h12: has(H12),
        first_day: if has(SUNDAY) {
            0
        } else if has(SATURDAY) {
            6
        } else {
            1
        },
    }
}

struct State {
    own: Prefs,
    instance: Prefs,
    locale: Locale,
}

static STATE: RwLock<State> = RwLock::new(State {
    own: Prefs { time_zone: String::new(), date_format: String::new(), clock: String::new(), week_start: String::new() },
    instance: Prefs { time_zone: String::new(), date_format: String::new(), clock: String::new(), week_start: String::new() },
    locale: US,
});

fn auto_if_empty(p: &Prefs) -> Prefs {
    let f = |x: &String| if x.is_empty() { "auto".to_string() } else { x.clone() };
    Prefs { time_zone: f(&p.time_zone), date_format: f(&p.date_format), clock: f(&p.clock), week_start: f(&p.week_start) }
}

/// Reads this computer's language and region for "auto"; the app calls it
/// once at start. Until then (and in tests) auto is the United States'.
pub fn init_locale() {
    if let Some(tag) = sys_locale::get_locale() {
        if let Ok(mut s) = STATE.write() {
            s.locale = locale_of(&tag);
        }
    }
}

/// Replaces the saved preferences (from GET or PUT /api/me/datetime);
/// None keeps that level as it is.
pub fn set(own: Option<Prefs>, instance: Option<Prefs>) {
    if let Ok(mut s) = STATE.write() {
        if let Some(o) = own {
            s.own = o;
        }
        if let Some(i) = instance {
            s.instance = i;
        }
    }
}

/// Back to Automatic everywhere, as after signing out.
pub fn forget() {
    set(Some(Prefs::default()), Some(Prefs::default()));
}

/// The person's own choice and the instance default, as saved.
pub fn saved() -> (Prefs, Prefs) {
    STATE.read().map(|s| (auto_if_empty(&s.own), auto_if_empty(&s.instance))).unwrap_or_default()
}

/// The preferences in effect and what auto means here.
pub fn effective() -> (Prefs, Locale) {
    STATE.read().map(|s| (merge(&auto_if_empty(&s.own), &auto_if_empty(&s.instance)), s.locale)).unwrap_or((Prefs::default(), US))
}

/// This computer's offset from UTC now, in minutes. Tests use UTC so their
/// expectations do not depend on where they run.
fn system_offset() -> i64 {
    if cfg!(test) {
        0
    } else {
        wmi_desktop_platform::utc_offset_minutes() as i64
    }
}

/// The offset from UTC, in minutes, of the zone times are shown in at a
/// moment: the chosen zone's, or this computer's.
pub fn offset_at(p: &Prefs, secs: i64) -> i64 {
    if p.time_zone != "auto" {
        if let (Ok(tz), Ok(ts)) = (jiff::tz::TimeZone::get(&p.time_zone), jiff::Timestamp::from_second(secs)) {
            return tz.to_offset(ts).seconds() as i64 / 60;
        }
    }
    system_offset()
}

/// The offset of the shown zone now, in minutes: where pages turn typed
/// local times into UTC and lay out days.
pub fn offset_minutes() -> i32 {
    offset_at(&effective().0, crate::operations::now()) as i32
}

/// The shown zone, for code that works with jiff (schedules' runs).
pub fn zone() -> jiff::tz::TimeZone {
    let (p, _) = effective();
    if p.time_zone != "auto" {
        if let Ok(tz) = jiff::tz::TimeZone::get(&p.time_zone) {
            return tz;
        }
    }
    if cfg!(test) {
        jiff::tz::TimeZone::UTC
    } else {
        jiff::tz::TimeZone::system()
    }
}

/// The zone's name, never "auto": the chosen one, or this computer's.
pub fn zone_name(p: &Prefs) -> String {
    if p.time_zone != "auto" {
        return p.time_zone.clone();
    }
    if cfg!(test) {
        return "UTC".into();
    }
    jiff::tz::TimeZone::system().iana_name().map(str::to_string).unwrap_or_else(|| {
        let m = system_offset();
        format!("UTC{}{:02}:{:02}", if m < 0 { '-' } else { '+' }, m.abs() / 60, m.abs() % 60)
    })
}

/// The day weeks start on, 0 Sunday to 6 Saturday.
pub fn first_day_of(p: &Prefs, l: &Locale) -> i64 {
    match p.week_start.as_str() {
        "monday" => 1,
        "sunday" => 0,
        "saturday" => 6,
        _ => l.first_day as i64,
    }
}

pub fn first_day() -> i64 {
    let (p, l) = effective();
    first_day_of(&p, &l)
}

/// A moment's local fields: year, month, day, hour, minute, second.
fn fields(local: i64) -> (i64, i64, i64, i64, i64, i64) {
    let day = crate::rows::date(local.div_euclid(DAY));
    let n = |a: usize, b: usize| day.get(a..b).and_then(|x| x.parse::<i64>().ok()).unwrap_or(0);
    let s = local.rem_euclid(DAY);
    (n(0, 4), n(5, 7), n(8, 10), s / 3600, s / 60 % 60, s % 60)
}

fn custom(p: &Prefs) -> bool {
    p.date_format != "auto"
}

fn h12(p: &Prefs, l: &Locale) -> bool {
    match p.clock.as_str() {
        "12" => true,
        "24" => false,
        _ => l.h12,
    }
}

/// The date in the chosen layout, with or without the year.
fn date_text(p: &Prefs, l: &Locale, (y, m, d): (i64, i64, i64), year: bool) -> String {
    let format = if custom(p) { p.date_format.as_str() } else { l.order };
    let auto_us = !custom(p) && l.order == "mdy";
    match format {
        "ymd" if year => format!("{y}-{m:02}-{d:02}"),
        "ymd" => format!("{m:02}-{d:02}"),
        "mdy" if auto_us && year => format!("{m}/{d}/{y}"),
        "mdy" if auto_us => format!("{m}/{d}"),
        "mdy" if year => format!("{m:02}/{d:02}/{y}"),
        "mdy" => format!("{m:02}/{d:02}"),
        "dmony" => {
            let name = MONTHS[(m.clamp(1, 12) - 1) as usize];
            if year {
                format!("{d} {name} {y}")
            } else {
                format!("{d} {name}")
            }
        }
        _ if year => format!("{d:02}/{m:02}/{y}"),
        _ => format!("{d:02}/{m:02}"),
    }
}

fn time_text(p: &Prefs, l: &Locale, (h, mi, s): (i64, i64, i64), seconds: bool) -> String {
    let sec = if seconds { format!(":{s:02}") } else { String::new() };
    if h12(p, l) {
        format!("{}:{mi:02}{sec} {}", if h % 12 == 0 { 12 } else { h % 12 }, if h < 12 { "AM" } else { "PM" })
    } else {
        format!("{h:02}:{mi:02}{sec}")
    }
}

/// The date and the time of day (with seconds) of a moment, each in the
/// chosen layout, with an explicit offset from UTC (minutes) used only when
/// the zone is automatic. The web's toLocaleDateString and
/// toLocaleTimeString.
pub fn parts_with(p: &Prefs, l: &Locale, secs: i64, auto_offset: i64) -> (String, String) {
    let off = if p.time_zone == "auto" { auto_offset } else { offset_at(p, secs) };
    let (y, m, d, h, mi, s) = fields(secs + off * 60);
    (date_text(p, l, (y, m, d), true), time_text(p, l, (h, mi, s), true))
}

/// A date and time as the web's formatDateTime: "12/8/2026, 2:05:09 PM"
/// on Automatic in the United States, "2026-12-08 14:05:09" with
/// Year-Month-Day and a 24-hour clock.
pub fn datetime_with(p: &Prefs, l: &Locale, secs: i64, auto_offset: i64) -> String {
    let (d, t) = parts_with(p, l, secs, auto_offset);
    if custom(p) {
        format!("{d} {t}")
    } else {
        format!("{d}, {t}")
    }
}

/// The date and time of day of a moment, in the shown zone.
pub fn parts(secs: i64) -> (String, String) {
    let (p, l) = effective();
    parts_with(&p, &l, secs, offset_at(&p, secs))
}

/// The date and time of day at an offset the caller chose for automatic
/// (older callers pass this computer's).
pub fn parts_at(secs: i64, auto_offset: i64) -> (String, String) {
    let (p, l) = effective();
    parts_with(&p, &l, secs, auto_offset)
}

/// A date and time (formatDateTime).
pub fn datetime(secs: i64) -> String {
    let (p, l) = effective();
    datetime_with(&p, &l, secs, offset_at(&p, secs))
}

/// A date and time from RFC 3339, or "" when it does not parse.
pub fn datetime_iso(iso: &str) -> String {
    crate::operations::secs(iso).map(datetime).unwrap_or_default()
}

/// A date (formatDate).
pub fn date(secs: i64) -> String {
    parts(secs).0
}

/// The time of day without seconds: 2:05 PM or 14:05.
pub fn clock(secs: i64) -> String {
    let (p, l) = effective();
    clock_with(&p, &l, secs)
}

pub fn clock_with(p: &Prefs, l: &Locale, secs: i64) -> String {
    let (_, _, _, h, mi, s) = fields(secs + offset_at(p, secs) * 60);
    time_text(p, l, (h, mi, s), false)
}

/// The words the settings show for each choice.
pub fn date_format_label(f: &str, today: i64) -> String {
    let p = Prefs { date_format: f.to_string(), time_zone: "UTC".into(), ..Prefs::default() };
    let sample = date_text(
        &p,
        &US,
        {
            let (y, m, d, ..) = fields(today);
            (y, m, d)
        },
        true,
    );
    match f {
        "ymd" => format!("Year-Month-Day ({sample})"),
        "dmy" => format!("Day/Month/Year ({sample})"),
        "mdy" => format!("Month/Day/Year ({sample})"),
        "dmony" => format!("Day Month Year ({sample})"),
        _ => "Automatic".into(),
    }
}

/// The zones the time zone database knows, UTC first.
pub fn zones() -> Vec<String> {
    let mut out: Vec<String> = jiff::tz::db().available().map(|n| n.to_string()).filter(|n| n.contains('/') || n == "UTC").collect();
    out.sort();
    out.dedup();
    if let Some(i) = out.iter().position(|z| z == "UTC") {
        out.remove(i);
    }
    out.insert(0, "UTC".into());
    out
}

/// The zones whose name holds every word typed, at most `max`.
pub fn zone_matches(all: &[String], typed: &str, max: usize) -> Vec<String> {
    let words: Vec<String> = typed.split_whitespace().map(|w| w.to_lowercase().replace(' ', "_")).collect();
    if words.is_empty() {
        return vec![];
    }
    let mut hits: Vec<&String> = all
        .iter()
        .filter(|z| {
            let l = z.to_lowercase();
            words.iter().all(|w| l.contains(w.as_str()))
        })
        .collect();
    // A name that starts with what was typed comes first.
    hits.sort_by_key(|z| !z.to_lowercase().split('/').any(|part| part.starts_with(words[0].as_str())));
    hits.into_iter().take(max).cloned().collect()
}

/// The Preview line: now in the chosen layout, the zone and the first day.
pub fn preview(now: i64) -> String {
    let (p, l) = effective();
    const DAYS: [&str; 7] = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
    format!("{} · {} · Weeks start on {}", datetime_with(&p, &l, now, offset_at(&p, now)), zone_name(&p), DAYS[first_day_of(&p, &l) as usize])
}

/// The local midnight (as UTC seconds) that starts the week holding `now`,
/// `weeks` weeks on, with weeks starting on `first` (0 Sunday) and the day
/// laid out at `off` seconds from UTC (the web's weekStartBefore).
pub fn week_start(now: i64, weeks: i64, first: i64, off: i64) -> i64 {
    let d = (now + off).div_euclid(DAY);
    let weekday = (d + 4).rem_euclid(7);
    let back = (weekday - first).rem_euclid(7);
    (d - back + weeks * 7) * DAY - off
}

// ---- The Date And Time settings on the Appearance page -------------------

use std::cell::RefCell;
use std::rc::Rc;

use slint::{ComponentHandle, ModelRc, SharedString, VecModel};

use crate::{on_ui, App, AppState, AppWindow};

thread_local! {
    /// The zones the time zone box searches, read once.
    static ZONES: RefCell<Vec<String>> = const { RefCell::new(Vec::new()) };
}

fn zone_list() -> Vec<String> {
    ZONES.with(|z| {
        if z.borrow().is_empty() {
            *z.borrow_mut() = zones();
        }
        z.borrow().clone()
    })
}

fn index_of(list: &[&str], value: &str) -> i32 {
    list.iter().position(|x| *x == value).unwrap_or(0) as i32
}

/// Shows the person's own choices, the preview and a save's outcome.
pub fn show(s: &AppState, status: &str) {
    let (own, _) = saved();
    let now = crate::operations::now();
    s.set_dt_zone_text(if own.time_zone == "auto" { SharedString::new() } else { own.time_zone.as_str().into() });
    s.set_dt_zone_matches(ModelRc::default());
    let options: Vec<SharedString> = DATE_FORMATS.iter().map(|f| date_format_label(f, now).into()).collect();
    s.set_dt_format_options(ModelRc::new(VecModel::from(options)));
    s.set_dt_format_index(index_of(&DATE_FORMATS, &own.date_format));
    s.set_dt_clock_index(index_of(&CLOCKS, &own.clock));
    s.set_dt_week_index(index_of(&WEEK_STARTS, &own.week_start));
    s.set_dt_preview(preview(now).into());
    s.set_dt_status(status.into());
}

/// Reads the person's settings and the instance default after sign-in.
pub fn load(app: &Rc<App>) {
    let Some(client) = app.client() else { return };
    app.rt.background(async move {
        let v = client.call("GET", "/api/me/datetime", &[], None).await;
        on_ui(move |_, ui| {
            if let Ok(v) = v {
                set(Some(parse(&v["own"])), Some(parse(&v["instance"])));
            }
            show(&ui.global::<AppState>(), "");
        });
    });
}

/// Applies the person's new choice at once and saves it to the account.
fn save(app: &Rc<App>, own: Prefs) {
    set(Some(own.clone()), None);
    let Some(ui) = app.ui.upgrade() else { return };
    let s = ui.global::<AppState>();
    let Some(client) = app.client() else {
        // The sample pages have no server: the choice lasts for this window.
        show(&s, "");
        return;
    };
    show(&s, "Saving…");
    app.rt.spawn(async move {
        let v = client.call("PUT", "/api/me/datetime", &[], Some(to_json(&own))).await;
        on_ui(move |_, ui| {
            let s = ui.global::<AppState>();
            match v {
                Ok(v) => {
                    set(Some(parse(&v["own"])), v.get("instance").map(parse));
                    show(&s, "Saved to your account.");
                }
                Err(e) => show(&s, &format!("Not saved: {e}")),
            }
        });
    });
}

pub fn wire(app: &Rc<App>, ui: &AppWindow) {
    init_locale();
    let s = ui.global::<AppState>();
    show(&s, "");
    s.on_dt_zone_edited({
        let weak = ui.as_weak();
        move |typed| {
            if let Some(ui) = weak.upgrade() {
                let hits: Vec<SharedString> = zone_matches(&zone_list(), &typed, 6).into_iter().map(SharedString::from).collect();
                ui.global::<AppState>().set_dt_zone_matches(ModelRc::new(VecModel::from(hits)));
            }
        }
    });
    let a = app.clone();
    s.on_dt_zone_chosen(move |typed| {
        let typed = typed.trim().to_string();
        let zone = if typed.is_empty() {
            "auto".to_string()
        } else if valid_zone(&typed) {
            typed
        } else if let Some(first) = zone_matches(&zone_list(), &typed, 1).into_iter().next() {
            first
        } else {
            if let Some(ui) = a.ui.upgrade() {
                ui.global::<AppState>().set_dt_status("Choose a time zone from the list.".into());
            }
            return;
        };
        let (mut own, _) = saved();
        own.time_zone = zone;
        save(&a, own);
    });
    let a = app.clone();
    s.on_dt_choose(move |field, i| {
        let (mut own, _) = saved();
        let i = i.max(0) as usize;
        match field.as_str() {
            "dateFormat" => own.date_format = DATE_FORMATS.get(i).unwrap_or(&"auto").to_string(),
            "clock" => own.clock = CLOCKS.get(i).unwrap_or(&"auto").to_string(),
            _ => own.week_start = WEEK_STARTS.get(i).unwrap_or(&"auto").to_string(),
        }
        save(&a, own);
    });
    let a = app.clone();
    s.on_dt_reset(move || save(&a, Prefs::default()));
}

/// `--demo`: the controls work on this window alone.
pub fn wire_demo(ui: &AppWindow) {
    init_locale();
    let s = ui.global::<AppState>();
    show(&s, "");
    let pick = |ui: &AppWindow, own: Prefs| {
        set(Some(own), None);
        show(&ui.global::<AppState>(), "");
    };
    let w = ui.as_weak();
    s.on_dt_zone_edited(move |typed| {
        if let Some(ui) = w.upgrade() {
            let hits: Vec<SharedString> = zone_matches(&zone_list(), &typed, 6).into_iter().map(SharedString::from).collect();
            ui.global::<AppState>().set_dt_zone_matches(ModelRc::new(VecModel::from(hits)));
        }
    });
    let w = ui.as_weak();
    s.on_dt_zone_chosen(move |typed| {
        let Some(ui) = w.upgrade() else { return };
        let (mut own, _) = saved();
        own.time_zone = zone_matches(&zone_list(), &typed, 1).into_iter().next().unwrap_or_else(|| "auto".into());
        pick(&ui, own);
    });
    let w = ui.as_weak();
    s.on_dt_choose(move |field, i| {
        let Some(ui) = w.upgrade() else { return };
        let (mut own, _) = saved();
        let i = i.max(0) as usize;
        match field.as_str() {
            "dateFormat" => own.date_format = DATE_FORMATS.get(i).unwrap_or(&"auto").to_string(),
            "clock" => own.clock = CLOCKS.get(i).unwrap_or(&"auto").to_string(),
            _ => own.week_start = WEEK_STARTS.get(i).unwrap_or(&"auto").to_string(),
        }
        pick(&ui, own);
    });
    let w = ui.as_weak();
    s.on_dt_reset(move || {
        if let Some(ui) = w.upgrade() {
            pick(&ui, Prefs::default());
        }
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    const AT: i64 = 1_796_738_709; // 2026-12-08T14:05:09Z

    fn utc(f: &str, clock: &str) -> Prefs {
        Prefs { time_zone: "UTC".into(), date_format: f.into(), clock: clock.into(), week_start: "auto".into() }
    }

    #[test]
    fn at_is_the_web_tests_moment() {
        assert_eq!(crate::operations::oncall::stamp(AT), "2026-12-08T14:05:09Z");
    }

    #[test]
    fn each_date_format_lays_out_the_date() {
        let d = |f: &str| parts_with(&utc(f, "auto"), &US, AT, 0).0;
        assert_eq!(d("ymd"), "2026-12-08");
        assert_eq!(d("dmy"), "08/12/2026");
        assert_eq!(d("mdy"), "12/08/2026");
        assert_eq!(d("dmony"), "8 Dec 2026");
        // Automatic in the United States is the browser's 12/8/2026.
        assert_eq!(d("auto"), "12/8/2026");
        assert_eq!(parts_with(&utc("auto", "auto"), &locale_of("en-GB"), AT, 0).0, "08/12/2026");
        assert_eq!(parts_with(&utc("auto", "auto"), &locale_of("ja_JP.UTF-8"), AT, 0).0, "2026-12-08");
    }

    #[test]
    fn the_clock_is_12_or_24_hours() {
        assert_eq!(datetime_with(&utc("ymd", "24"), &US, AT, 0), "2026-12-08 14:05:09");
        assert_eq!(datetime_with(&utc("ymd", "12"), &US, AT, 0), "2026-12-08 2:05:09 PM");
        assert_eq!(datetime_with(&utc("auto", "auto"), &US, AT, 0), "12/8/2026, 2:05:09 PM");
        assert_eq!(clock_with(&utc("auto", "24"), &US, AT), "14:05");
        assert_eq!(clock_with(&utc("auto", "auto"), &locale_of("de-DE"), AT), "14:05");
    }

    #[test]
    fn a_chosen_zone_wins_over_the_computer() {
        let berlin = Prefs { time_zone: "Europe/Berlin".into(), ..utc("ymd", "24") };
        // The offset passed for automatic is ignored once a zone is chosen.
        assert_eq!(datetime_with(&berlin, &US, AT, -300), "2026-12-08 15:05:09");
        // Automatic uses the computer's (here the offset passed).
        let auto = Prefs { time_zone: "auto".into(), ..utc("ymd", "24") };
        assert_eq!(datetime_with(&auto, &US, AT, -300), "2026-12-08 09:05:09");
    }

    #[test]
    fn own_choice_over_the_default_field_by_field() {
        let own = parse(&json!({"timeZone": "auto", "dateFormat": "dmy", "clock": "nonsense", "weekStart": "auto"}));
        let instance = parse(&json!({"timeZone": "Europe/Berlin", "dateFormat": "ymd", "clock": "24", "weekStart": "sunday"}));
        assert_eq!(own.clock, "auto");
        let m = merge(&own, &instance);
        assert_eq!((m.time_zone.as_str(), m.date_format.as_str(), m.clock.as_str(), m.week_start.as_str()), ("Europe/Berlin", "dmy", "24", "sunday"));
        assert_eq!(parse(&json!({"timeZone": "Mars/Olympus"})).time_zone, "auto");
        assert_eq!(to_json(&m)["weekStart"], "sunday");
    }

    #[test]
    fn weeks_start_on_the_chosen_day() {
        let now = 1_795_003_200; // Wednesday 2026-11-18T12:00:00Z
        let stamp = crate::operations::oncall::stamp;
        assert_eq!(stamp(week_start(now, 0, 1, 0)), "2026-11-16T00:00:00Z");
        assert_eq!(stamp(week_start(now, 0, 0, 0)), "2026-11-15T00:00:00Z");
        assert_eq!(stamp(week_start(now, 0, 6, 0)), "2026-11-14T00:00:00Z");
        assert_eq!(stamp(week_start(now, 1, 1, 0)), "2026-11-23T00:00:00Z");
        // A week laid out in UTC+1 starts at 23:00 UTC the day before.
        assert_eq!(stamp(week_start(now, 0, 1, 3600)), "2026-11-15T23:00:00Z");
        let p = |w: &str| Prefs { week_start: w.into(), ..Prefs::default() };
        assert_eq!(first_day_of(&p("auto"), &US), 0);
        assert_eq!(first_day_of(&p("auto"), &locale_of("en-GB")), 1);
        assert_eq!(first_day_of(&p("auto"), &locale_of("ar-EG")), 6);
        assert_eq!(first_day_of(&p("saturday"), &US), 6);
    }

    #[test]
    fn zones_are_found_by_their_words() {
        let all: Vec<String> = ["UTC", "Europe/Berlin", "America/New_York", "Asia/Tokyo"].iter().map(|s| s.to_string()).collect();
        assert_eq!(zone_matches(&all, "berl", 5), vec!["Europe/Berlin".to_string()]);
        assert_eq!(zone_matches(&all, "new york", 5), vec!["America/New_York".to_string()]);
        assert!(zone_matches(&all, "", 5).is_empty());
        assert!(valid_zone("Europe/Berlin") && !valid_zone("auto"));
    }
}
