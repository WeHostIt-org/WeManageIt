//! Events (Notifications) as the web's: every event from every source,
//! filtered by type, source and level, with what the routes did with it.
//! An event's title opens its page: Trace (each route's steps and the
//! deliveries they queued, with Cancel Run on a waiting run), Payload and
//! Deliveries, beside its Facts.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s, Items, Side, Spec, Tab};
use crate::TableCell;

/// What the page shows: its filters, how many older pages are loaded, and
/// the event open (its id), if any.
#[derive(Clone, Default)]
struct State {
    typed: String,
    source: String,
    level: usize,
    older: usize,
    open: String,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
}

fn state() -> State {
    STATE.with(|x| x.borrow().clone())
}

/// The Level choice: (the severity asked for, its label).
const LEVELS: [(&str, &str); 4] = [("", "All"), ("info", "Info"), ("warning", "Warning"), ("critical", "Critical")];
const MONTHS: [&str; 12] = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/// The web's `when`: the time today, else the day and the time.
pub fn when(at: &str, now: i64) -> String {
    let Some(x) = super::secs(at) else { return String::new() };
    let off = wmi_desktop_platform::utc_offset_minutes() as i64 * 60;
    let (st, today) = (super::oncall::stamp(x + off), super::oncall::stamp(now + off));
    let h = st[11..13].parse::<u32>().unwrap_or(0);
    let time = format!("{:02}:{} {}", if h % 12 == 0 { 12 } else { h % 12 }, &st[14..16], if h < 12 { "AM" } else { "PM" });
    if st[..10] == today[..10] {
        return time;
    }
    let m = st[5..7].parse::<usize>().unwrap_or(1).clamp(1, 12);
    format!("{} {}, {time}", MONTHS[m - 1], st[8..10].trim_start_matches('0'))
}

/// The web's long receive time: "Nov 23, 05:32:30 AM".
fn long_when(at: &str) -> String {
    let Some(x) = super::secs(at) else { return String::new() };
    let st = super::oncall::stamp(x + wmi_desktop_platform::utc_offset_minutes() as i64 * 60);
    let h = st[11..13].parse::<u32>().unwrap_or(0);
    let m = st[5..7].parse::<usize>().unwrap_or(1).clamp(1, 12);
    format!(
        "{} {}, {:02}:{}:{} {}",
        MONTHS[m - 1],
        st[8..10].trim_start_matches('0'),
        if h % 12 == 0 { 12 } else { h % 12 },
        &st[14..16],
        &st[17..19],
        if h < 12 { "AM" } else { "PM" }
    )
}

/// An event's level as the web's eventStatus: (words, cell tone).
fn level(e: &Value) -> (String, i32) {
    if s(e, "action") == "resolve" {
        return ("Resolved".into(), 1);
    }
    let sev = s(e, "severity");
    let tone = match sev.as_ref() {
        "critical" => 3,
        "warning" => 2,
        _ => 4,
    };
    (crate::rows::title_case(&sev), tone)
}

/// A cell tone as the header meta's Status level.
fn meta_level(tone: i32) -> i32 {
    match tone {
        1 => 3,
        2 => 1,
        3 => 2,
        _ => 4,
    }
}

/// The web's eventState: an event's route state while a digest or an
/// incident waits, else None.
fn route_state(c: &Value, now: i64) -> Option<(String, i32)> {
    match s(c, "state").as_ref() {
        "digest" => {
            let until = s(c, "until");
            Some((if until.is_empty() { "In Digest".into() } else { format!("In Digest Until {}", when(&until, now)) }, 4))
        }
        "waiting-ack" => Some(("Waiting For Acknowledgement".into(), 2)),
        "acknowledged" => Some(("Acknowledged".into(), 1)),
        _ => None,
    }
}

/// The web's deliveryState: (tone, words).
fn delivery_state(d: &Value, now: i64) -> (i32, String) {
    match s(d, "state").as_ref() {
        "sent" => (1, "Sent".into()),
        "failed" => {
            let next = s(d, "nextAttempt");
            (3, if next.is_empty() { "Retrying".into() } else { format!("Retrying, next at {}", when(&next, now)) })
        }
        "exhausted" => (3, "Given Up".into()),
        _ => (4, "Waiting".into()),
    }
}

/// The web's kindLabel: a Channel kind's short name.
fn kind_label(k: &str) -> String {
    match k {
        "webhook" => "Webhook".into(),
        "email" => "Email".into(),
        "sms" => "SMS".into(),
        "ntfy" => "ntfy".into(),
        "teams" => "Microsoft Teams".into(),
        "googlechat" => "Google Chat".into(),
        "pagerduty" => "PagerDuty".into(),
        _ => cap(k),
    }
}

/// How many tries a delivery took, of how many it gets.
fn attempts(d: &Value) -> String {
    if s(d, "state") == "sent" {
        n(d, "attempts").max(1).to_string()
    } else {
        format!("{} of {}", n(d, "attempts"), n(d, "maxAttempts"))
    }
}

/// The web's decisionTone, as a cell tone.
fn decision_tone(d: &str) -> i32 {
    match d {
        "matched" | "passed" | "sent" | "would-send" | "escalated" | "acknowledged" | "would-escalate" | "ran-flow" | "would-run-flow" => 1,
        "failed" => 3,
        "template-failed" => 2,
        _ => 4,
    }
}

/// The web's stepLabel.
fn step_label(k: &str) -> String {
    match k {
        "run" => "Run".into(),
        "quiet_hours" => "Quiet Hours".into(),
        "run_flow" => "Run Flow".into(),
        _ => crate::rows::title_case(&k.replace('_', " ")),
    }
}

fn run_state(r: &Value, now: i64) -> String {
    match s(r, "state").as_ref() {
        "waiting" => {
            let at = s(r, "resumeAt");
            if at.is_empty() {
                "Waiting".into()
            } else {
                format!("Waiting until {}", when(&at, now))
            }
        }
        "done" => "Done".into(),
        "cancelled" => "Cancelled".into(),
        "failed" => "Failed".into(),
        x => x.to_string(),
    }
}

fn cap(x: &str) -> String {
    let mut c = x.chars();
    c.next().map(|f| f.to_uppercase().collect::<String>() + c.as_str()).unwrap_or_default()
}

fn id_of(v: &Value) -> String {
    v["id"].as_i64().map(|i| i.to_string()).unwrap_or_else(|| s(v, "id").into_owned())
}

// ---- Loading -------------------------------------------------------------------

fn filtered(st: &State) -> bool {
    !st.typed.trim().is_empty() || !st.source.is_empty() || st.level > 0
}

/// The source names, the filtered list (or older pages) and the open
/// event, beside the page's own answer.
pub async fn extra(client: &wemanageit::Client) -> Value {
    let st = state();
    let sources: Vec<Value> = client
        .call("GET", "/api/notify/sources", &[], None)
        .await
        .ok()
        .and_then(|v| v.as_array().cloned())
        .unwrap_or_default()
        .iter()
        .map(|x| json!({"id": s(x, "id"), "name": s(x, "name")}))
        .collect();
    let mut out = json!({ "sources": sources });
    if !st.open.is_empty() {
        let p = wemanageit::path("/api/notify/events/{id}", &[("id", &st.open)]);
        out["event"] = client.call("GET", &p, &[], None).await.unwrap_or_else(|e| json!({ "error": e.to_string() }));
    } else if filtered(&st) || st.older > 0 {
        let typed = st.typed.trim().to_string();
        let level = LEVELS[st.level.min(3)].0;
        let mut page = Value::Null;
        let mut before = 0;
        for _ in 0..=st.older {
            let b = before.to_string();
            let mut q: Vec<(&str, &str)> = vec![];
            if !typed.is_empty() {
                q.push(("type", &typed));
            }
            if !st.source.is_empty() {
                q.push(("source", &st.source));
            }
            if !level.is_empty() {
                q.push(("severity", level));
            }
            if before > 0 {
                q.push(("before", &b));
            }
            let Ok(p) = client.call("GET", "/api/notify/events", &q, None).await else { break };
            before = n(&p, "nextBefore");
            page = merge(page, p);
            if before == 0 {
                break;
            }
        }
        out["page"] = page;
    }
    out
}

/// An older page after the ones loaded.
fn merge(a: Value, b: Value) -> Value {
    if a.is_null() {
        return b;
    }
    let mut events = list(&a, "events").to_vec();
    events.extend(list(&b, "events").iter().cloned());
    let mut counts = a["counts"].clone();
    if let (Some(c), Some(more)) = (counts.as_object_mut(), b["counts"].as_object()) {
        c.extend(more.clone());
    }
    json!({ "events": events, "nextBefore": b["nextBefore"].clone(), "counts": counts })
}

/// The page's events as loaded: the filtered list, else the page's own.
fn page_of(p: &super::catalog::Page) -> Value {
    let extra = p.chart.clone().unwrap_or(Value::Null);
    if extra["page"].is_object() {
        return extra["page"].clone();
    }
    p.items.first().cloned().unwrap_or(Value::Null)
}

// ---- Drawing -------------------------------------------------------------------

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let extra = p.chart.clone().unwrap_or(Value::Null);
    if !state().open.is_empty() {
        return draw_event(st, p, &extra);
    }
    use crate::kube::tabs::{choose, input};
    use crate::kube::{one, row, sec, t, table, Cx};
    let now = super::now();
    let f = state();
    let sources = list(&extra, "sources");
    let mut names = vec!["All".to_string()];
    names.extend(sources.iter().map(|x| s(x, "name").into_owned()));
    let at = sources.iter().position(|x| s(x, "id") == f.source.as_str()).map_or(0, |i| i + 1);
    let bar = crate::panels::filters(
        "ne-filter",
        vec![
            input("", &f.typed, "Event type, such as gitlab.*", ""),
            choose("Source", &names, at, ""),
            choose("Level", &LEVELS.map(|x| x.1.to_string()), f.level, ""),
        ],
        &[255.0, 140.0, 140.0],
    );
    let page = page_of(p);
    let events = list(&page, "events");
    let body = if events.is_empty() {
        let mut k = sec("ne-list", 2, "Events");
        let words = if !page.is_object() {
            "Loading…"
        } else if filtered(&f) {
            "No events match the filters."
        } else {
            "No events yet. Alerts and webhook sources record events here; they are kept 30 days."
        };
        let mut r = row(vec![t(words)]);
        r.kind = 36;
        k.rows = super::model(vec![r]);
        k
    } else {
        let counts = &page["counts"];
        let rows = events
            .iter()
            .map(|e| {
                let c = &counts[id_of(e).as_str()];
                let (lv, tone) = level(e);
                let title = s(e, "title");
                let routes = match route_state(c, now) {
                    Some((w, tone)) => t(w).tone(tone),
                    None => t(n(c, "routes").to_string()).tone(21),
                };
                let sent = n(c, "sent");
                row(vec![
                    t(when(&s(e, "receivedAt"), now)).tone(23),
                    t(lv).tone(tone),
                    t(if title.is_empty() { s(e, "type").into_owned() } else { title.into_owned() }).link(),
                    t(s(e, "type").into_owned()).mono(),
                    t(s(e, "source").into_owned()),
                    routes,
                    t(sent.to_string()).tone(if sent > 0 { 21 } else { 22 }),
                ])
            })
            .collect();
        let mut k = table(
            sec("ne-list", 0, "Events"),
            &["When", "Level", "Title", "Type", "Source", "Routes", "Sent"],
            &[0.1, 0.12, 0.33, 0.17, 0.1, 0.09, 0.09],
            rows,
        );
        if n(&page, "nextBefore") > 0 {
            k.buttons = super::model(vec![crate::kube::act("ne-older", "Load Older", false)]);
            k.foot = true;
        }
        k
    };
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(EVENTS.title.into());
    crate::panels::show(st, "notify-events", EVENTS.description, vec![], vec![one(bar), one(body)]);
}

/// An event's page, as the web's EventView.
fn draw_event(st: &crate::AppState, p: &super::catalog::Page, extra: &Value) {
    use crate::kube::{one, row, sec, t, table, two, Cx};
    let now = super::now();
    let id = state().open;
    let e = &extra["event"];
    st.set_list_crumbs(crate::kube::strings(&["Notifications".into(), "Events".into(), format!("#{id}")]));
    if !e.is_object() || e.get("error").is_some() {
        st.set_list_tabs(slint::ModelRc::default());
        st.set_list_title("Event".into());
        let mut k = sec("ne-error", 14, "Event");
        k.note = if e.is_object() { s(e, "error").into_owned().into() } else { "Loading…".into() };
        k.foot = true;
        crate::panels::show(st, "notify-events", "", vec![], vec![one(k)]);
        return;
    }
    let runs = list(e, "runs");
    let deliveries = list(e, "deliveries");
    let tab = p.tab.clamp(0, 2);
    st.set_list_tabs(crate::kube::strings(&["Trace".into(), "Payload".into(), format!("Deliveries ({})", deliveries.len())]));
    st.set_list_tab(tab);
    let title = s(e, "title");
    st.set_list_title(if title.is_empty() { s(e, "type").into_owned() } else { title.into_owned() }.into());

    let main = match tab {
        1 => {
            let subject = &e["subject"];
            let about = if s(subject, "name").is_empty() && s(subject, "id").is_empty() {
                String::new()
            } else {
                let kind = s(subject, "kind");
                let mut x = format!("{}{}", if kind.is_empty() { String::new() } else { cap(&kind) + " · " }, s(subject, "name"));
                if !s(subject, "id").is_empty() {
                    x.push_str(&format!(" ({})", s(subject, "id")));
                }
                x
            };
            let fields = serde_json::to_string_pretty(e.get("fields").filter(|f| f.is_object()).unwrap_or(&json!({}))).unwrap_or_default();
            // Four facts across, the time received, then the fields in a
            // code block, as the web's.
            let fact = |label: &str, v: String| t(label).sub(if v.is_empty() { "—".to_string() } else { v });
            let mut k = sec("ne-payload", 1, "Event");
            k.rows = super::model(vec![
                row(vec![
                    fact("Title", s(e, "title").into_owned()),
                    fact("Body", s(e, "body").into_owned()),
                    fact("Action", cap(&s(e, "action"))),
                    fact("Subject", about),
                ]),
                row(vec![fact("Received", long_when(&s(e, "receivedAt")))]),
                row(vec![t("Fields").sub(fields).submono()]),
            ]);
            k.widths = super::model(vec![150.0]);
            k
        }
        2 => {
            if deliveries.is_empty() {
                let mut k = sec("ne-deliveries", 2, "Deliveries");
                let mut r = row(vec![t("Nothing was sent for this event through routes.")]);
                r.kind = 36;
                k.rows = super::model(vec![r]);
                k
            } else {
                let rows = deliveries
                    .iter()
                    .map(|d| {
                        let (tone, words) = delivery_state(d, now);
                        let route = runs.iter().find(|r| n(r, "id") == n(d, "runId")).map(|r| s(r, "route").into_owned()).unwrap_or_default();
                        let channel = s(d, "channel");
                        let kind = s(d, "kind");
                        let mut state = t(words).tone(tone);
                        if !s(d, "lastError").is_empty() && s(d, "state") != "sent" {
                            state = state.sub(s(d, "lastError").into_owned());
                        }
                        let last = if !s(d, "sentAt").is_empty() {
                            when(&s(d, "sentAt"), now)
                        } else if n(d, "attempts") > 0 {
                            "Tried".into()
                        } else {
                            "Not yet".into()
                        };
                        row(vec![
                            {
                                // The name, then its kind as a chip.
                                let mut c = t(if channel.is_empty() { "Deleted Channel".into() } else { channel.into_owned() }).tone(18);
                                if !kind.is_empty() {
                                    c.lines = super::model(vec![crate::KLine { text: kind_label(&kind).into(), ..Default::default() }]);
                                }
                                c
                            },
                            t(route),
                            state,
                            t(attempts(d)).tone(21),
                            t(last).tone(23),
                        ])
                    })
                    .collect();
                table(sec("ne-deliveries", 0, "Deliveries"), &["Channel", "Route", "State", "Attempts", "Last Try"], &[0.26, 0.2, 0.26, 0.12, 0.16], rows)
            }
        }
        _ => {
            // One row a run (38): its line, its time and Cancel Run, its
            // steps, and the deliveries they queued; then the routes that
            // did not match.
            let mut rows = vec![];
            let line = |kind: i32, text: String, sub: String, tone: i32| crate::KLine { kind, text: text.into(), sub: sub.into(), tone, ..Default::default() };
            for r in runs {
                let tone = match s(r, "state").as_ref() {
                    "failed" => 3,
                    "cancelled" | "waiting" => 4,
                    _ => 1,
                };
                let mut words = format!("{} · matched · {}", s(r, "route"), run_state(r, now));
                if !s(r, "acknowledgedAt").is_empty() {
                    let by = s(r, "acknowledgedBy");
                    words.push_str(&format!(" · Acknowledged by {}, {}", if by.is_empty() { "someone" } else { &by }, when(&s(r, "acknowledgedAt"), now)));
                }
                if let Some(i) = incident_number(list(r, "trace")) {
                    words.push_str(&format!(" · Incident #{i}"));
                }
                let mut head = t(words).tone(tone).sub(when(&s(r, "createdAt"), now));
                head.lines = super::model(
                    list(r, "trace")
                        .iter()
                        .filter(|x| s(x, "kind") != "match")
                        .map(|x| line(2, format!("{}: {}", step_label(&s(x, "kind")), s(x, "detail")), String::new(), decision_tone(&s(x, "decision"))))
                        .collect(),
                );
                let mut sent = t("");
                sent.lines = super::model(
                    deliveries
                        .iter()
                        .filter(|d| n(d, "runId") == n(r, "id"))
                        .map(|d| {
                            let (tone, words) = delivery_state(d, now);
                            let words = if s(d, "state") == "failed" { format!("{words} ({})", attempts(d)) } else { words };
                            let ch = s(d, "channel");
                            line(2, if ch.is_empty() { "Deleted Channel".into() } else { ch.into_owned() }, words, tone)
                        })
                        .collect(),
                );
                let mut x = row(vec![head, sent]);
                x.kind = 38;
                if s(r, "state") == "waiting" {
                    x.options = crate::kube::strings(&["Cancel Run".into()]);
                }
                rows.push(x);
            }
            for u in list(e, "unmatched") {
                let reason = s(u, "reason");
                let mut x = row(vec![t(format!("{} · not matched: {}", s(u, "route"), if reason.is_empty() { "no reason given" } else { &reason })).tone(4)]);
                x.kind = 38;
                rows.push(x);
            }
            if rows.is_empty() {
                let mut x = row(vec![t("No enabled routes. Channels' direct rules still deliver alerts as before.")]);
                x.kind = 36;
                rows.push(x);
            }
            let mut k = sec("ne-trace", 2, "Trace");
            k.rows = super::model(rows);
            k
        }
    };
    let subject = &e["subject"];
    let about = if s(subject, "name").is_empty() {
        String::new()
    } else {
        let kind = s(subject, "kind");
        format!("{}{}", if kind.is_empty() { String::new() } else { cap(&kind) + " " }, s(subject, "name"))
    };
    // Facts as the web's: the type and key monospaced, the source, the
    // alert and the link as links.
    let value = |label: &str, v: String, mono: bool, link: bool| {
        let c = t(label).sub(if v.is_empty() { "—".to_string() } else { v.clone() });
        let c = if mono && !v.is_empty() { c.mono() } else { c };
        row(vec![if link && !v.is_empty() { c.link() } else { c }])
    };
    let mut side = sec("ne-facts", 1, "Facts");
    side.rows = super::model(vec![
        value("Event Type", s(e, "type").into_owned(), true, false),
        value("Source", s(e, "source").into_owned(), false, true),
        value("Subject", about, false, false),
        value("Dedup Key", s(e, "dedupKey").into_owned(), true, false),
        value("Alert", if n(e, "alertId") > 0 { format!("Alert {}", n(e, "alertId")) } else { String::new() }, false, true),
        value("Link", if s(e, "link").is_empty() { String::new() } else { "Open".into() }, false, true),
    ]);
    side.widths = super::model(vec![300.0]);
    let (lv, tone) = level(e);
    crate::panels::show(st, "notify-events", "", vec![], vec![two(main, side, 0.64)]);
    st.set_list_meta(slint::ModelRc::new(slint::VecModel::from(vec![
        crate::MetaPart { text: lv.into(), tone: meta_level(tone) },
        crate::MetaPart { text: format!("· {} · {}", s(e, "source"), when(&s(e, "receivedAt"), now)).into(), tone: -1 },
    ])));
}

/// The incident an Escalate step opened or joined.
fn incident_number(trace: &[Value]) -> Option<i64> {
    trace.iter().filter(|x| s(x, "kind") == "escalate" && s(x, "decision") == "escalated").find_map(|x| {
        let d = s(x, "detail");
        let at = d.find("incident #")? + "incident #".len();
        d[at..].chars().take_while(char::is_ascii_digit).collect::<String>().parse().ok()
    })
}

// ---- Clicks ----------------------------------------------------------------------

fn data(app: &crate::App) -> Option<(Value, Value)> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some((page_of(p), p.chart.clone().unwrap_or(Value::Null))) } else { None }).flatten()
}

/// Opens an event, or goes back to the list ("").
fn open(app: &crate::App, id: &str) {
    STATE.with(|x| x.borrow_mut().open = id.to_string());
    if let Some(ui) = app.ui.upgrade() {
        slint::ComponentHandle::global::<crate::AppState>(&ui).set_list_tab(0);
    }
    app.ops_tab(0);
}

/// A title opens its event; Load Older; Cancel Run.
pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((page, extra)) = data(app) else { return };
    match (sid, id) {
        ("ne-list", "link") => {
            if let Some(e) = list(&page, "events").get(row.max(0) as usize) {
                open(app, &id_of(e));
            }
        }
        // Source opens its page (in the browser until Sources is native),
        // Alert opens Alerts, Link the event's own address.
        ("ne-facts", "link") => {
            let e = &extra["event"];
            match row {
                1 => app.open_browser(&format!("/#Sources?source={}", s(e, "sourceId"))),
                4 => {
                    if let Some(i) = super::catalog::index_of("alerts") {
                        app.choose_catalog(i as i32);
                    }
                }
                5 => {
                    let link = s(e, "link");
                    if link.starts_with("https://") || link.starts_with("http://") {
                        let _ = wmi_desktop_platform::open_url(&link);
                    }
                }
                _ => {}
            }
        }
        (_, "ne-older") => {
            STATE.with(|x| x.borrow_mut().older += 1);
            app.load();
        }
        ("ne-trace", "button") => {
            // The run whose Cancel Run was pressed.
            if let Some(r) = list(&extra["event"], "runs").get(row.max(0) as usize) {
                let words = format!("The {} run is cancelled.", s(r, "route"));
                app.request("POST", wemanageit::path("/api/notify/runs/{id}/cancel", &[("id", &id_of(r))]), None, &words);
            }
        }
        _ => {}
    }
}

/// The Source and Level choices.
pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    if sid != "ne-filter" {
        return;
    }
    let sources = data(app).map(|(_, x)| list(&x, "sources").to_vec()).unwrap_or_default();
    STATE.with(|x| {
        let mut x = x.borrow_mut();
        match id {
            "row-1" => x.source = if i <= 0 { String::new() } else { sources.get(i as usize - 1).map(|v| s(v, "id").into_owned()).unwrap_or_default() },
            "row-2" => x.level = i.clamp(0, 3) as usize,
            _ => return,
        }
        x.older = 0;
    });
    app.load();
}

/// The type filter: the list reads again as the words change.
pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    if sid == "ne-filter" && row == 0 {
        STATE.with(|x| {
            let mut x = x.borrow_mut();
            x.typed = text.to_string();
            x.older = 0;
        });
        app.load();
    }
}

/// The Events crumb on an event's page goes back to the list.
pub fn crumb(app: &crate::App, i: i32) -> bool {
    let owner = app.ui.upgrade().map(|ui| slint::ComponentHandle::global::<crate::AppState>(&ui).get_kube_owner().to_string()).unwrap_or_default();
    if owner != "notify-events" || state().open.is_empty() || i != 1 {
        return false;
    }
    open(app, "");
    true
}

/// Leaving the page closes any event and clears the filters.
pub fn reset() {
    STATE.with(|x| *x.borrow_mut() = State::default());
}

// ---- The page -------------------------------------------------------------------

fn cells(_v: &Value, _now: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _now: i64) -> Side {
    Side::default()
}

/// An event: its type, source id, source, severity, action and title.
fn nev(id: i64, w: [&str; 6], ago: i64, subject: Value, alert: Option<i64>) -> Value {
    let [kind, source_id, source, sev, action, title] = w;
    json!({"id": id, "type": kind, "sourceId": source_id, "source": source, "alertId": alert, "severity": sev, "action": action, "title": title, "body": "", "link": "", "subject": subject, "fields": {}, "dedupKey": "", "receivedAt": super::oncall::stamp(super::now() - ago)})
}

/// The web harness's events.
fn demo_events() -> Vec<Value> {
    vec![
        nev(
            5108,
            ["server_unreachable", "core", "Alerts", "critical", "open", "media-02 is offline"],
            1260,
            json!({"kind": "server", "id": "e2", "name": "media-02"}),
            Some(301),
        ),
        nev(
            5107,
            ["server_usage", "core", "Alerts", "warning", "open", "CPU 83% on nas-01"],
            600,
            json!({"kind": "server", "id": "e1", "name": "nas-01"}),
            Some(300),
        ),
        nev(
            5106,
            ["push", "src1", "GitHub", "info", "event", "kyle pushed 3 commits to media-stack/main"],
            2400,
            json!({"kind": "repository", "id": "g1", "name": "media-stack"}),
            None,
        ),
        nev(
            5105,
            ["container_state", "core", "Alerts", "critical", "resolve", "jellyfin stopped"],
            6600,
            json!({"kind": "container", "id": "e1/jellyfin", "name": "jellyfin"}),
            Some(297),
        ),
        nev(
            5104,
            ["container_state", "core", "Alerts", "critical", "open", "jellyfin stopped"],
            7200,
            json!({"kind": "container", "id": "e1/jellyfin", "name": "jellyfin"}),
            Some(297),
        ),
        nev(
            5103,
            ["alert.firing", "src2", "Grafana", "warning", "open", "High request latency on proxy"],
            9000,
            json!({"kind": "service", "id": "proxy", "name": "proxy"}),
            None,
        ),
        nev(
            5102,
            ["image_update", "core", "Alerts", "info", "event", "Image update for jellyfin/jellyfin:10.9"],
            10800,
            json!({"kind": "stack", "id": "s1", "name": "media"}),
            Some(295),
        ),
    ]
}

fn demo() -> Value {
    let events = demo_events();
    let mut counts = serde_json::Map::new();
    for e in &events {
        let sev = s(e, "severity");
        counts.insert(id_of(e), json!({"routes": if sev == "info" { 1 } else { 2 }, "sent": match sev.as_ref() { "critical" => 3, "warning" => 1, _ => 0 }}));
    }
    json!([{ "events": events, "nextBefore": 0, "counts": counts }])
}

/// The web harness's answers: the sources and, when one is open, its
/// event (the harness's /notify/events/{id}).
pub fn demo_extra() -> Value {
    let sources = json!([{"id": "core", "name": "Alerts"}, {"id": "src1", "name": "GitHub"}, {"id": "src2", "name": "Grafana"}]);
    let open = state().open;
    if open.is_empty() {
        return json!({ "sources": sources });
    }
    let e = demo_events().into_iter().find(|e| id_of(e) == open).unwrap_or_else(|| demo_events()[0].clone());
    json!({ "sources": sources, "event": demo_detail(e) })
}

fn demo_detail(mut e: Value) -> Value {
    let at = s(&e, "receivedAt").into_owned();
    let ago = |x: i64| super::oncall::stamp(super::now() - x);
    e["body"] = json!("media-02 stopped reporting 21 minutes ago.");
    e["fields"] = json!({"environment": "media-02", "since": at});
    e["dedupKey"] = json!("server_unreachable:e2");
    e["runs"] = json!([{"id": 77, "eventId": 5108, "routeId": "rt1", "route": "Critical to on-call", "routeVersion": 4, "state": "waiting", "step": 2, "resumeAt": null, "createdAt": at,
        "trace": [{"at": at, "kind": "match", "decision": "matched", "detail": "critical is at least critical"}, {"at": at, "kind": "send", "decision": "sent", "detail": "Ops email, Phone push"}, {"at": at, "kind": "escalate", "decision": "waiting-ack", "detail": "Waiting for On call: Infrastructure to acknowledge"}]}]);
    e["deliveries"] = json!([
        {"id": 910, "runId": 77, "stepId": "st1", "channelId": "al1", "channel": "Ops email", "kind": "email", "state": "sent", "attempts": 1, "maxAttempts": 8, "lastError": "", "nextAttempt": null, "sentAt": ago(1250)},
        {"id": 912, "runId": 77, "stepId": "st1", "channelId": "al2", "channel": "Phone push", "kind": "ntfy", "state": "pending", "attempts": 0, "maxAttempts": 8, "lastError": "", "nextAttempt": ago(-20), "sentAt": null}
    ]);
    e["unmatched"] = json!([{"routeId": "rt2", "route": "GitHub digest", "matched": false, "reason": "source is not GitHub", "trace": []}]);
    e
}

/// The demo opens an event (`notify-events~<id>`).
pub fn demo_open(id: &str) {
    STATE.with(|x| x.borrow_mut().open = id.to_string());
}

pub static EVENTS: Spec = Spec {
    slug: "notify-events",
    crumb: "Notifications › Events",
    title: "Events",
    description: "Every event from every source, with what the routes did with it.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/notify/events",
        query: &[],
        // The whole answer (events, counts, the next page), drawn as panels.
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("When", 130.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No events yet.",
        body: None,
        chart: None,
        demo,
    }],
    web: "/#Notification%20events",
    live: "api:/notify/events",
    hint: "A title opens its event · Cancel Run stops a waiting route run",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn says_states_as_the_web() {
        assert_eq!(route_state(&json!({"state": "waiting-ack"}), 0).map(|x| x.0).as_deref(), Some("Waiting For Acknowledgement"));
        assert_eq!(route_state(&json!({"routes": 2}), 0), None);
        assert_eq!(attempts(&json!({"state": "sent", "attempts": 0})), "1");
        assert_eq!(attempts(&json!({"state": "failed", "attempts": 3, "maxAttempts": 8})), "3 of 8");
        assert_eq!(level(&json!({"action": "resolve", "severity": "critical"})), ("Resolved".to_string(), 1));
        assert_eq!(incident_number(&[json!({"kind": "escalate", "decision": "escalated", "detail": "Opened incident #42 (SEV2)"})]), Some(42));
        let m = merge(json!({"events": [{"id": 1}], "counts": {"1": {}}}), json!({"events": [{"id": 2}], "nextBefore": 0, "counts": {"2": {}}}));
        assert_eq!(list(&m, "events").len(), 2);
    }
}
