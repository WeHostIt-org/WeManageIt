//! Sources (Notifications) as the web's: inbound webhooks, polled services
//! and WeManageIt's own events, filtered by name, kind and state, with
//! Trash. A name opens its page: Setup (endpoint, verification, secret,
//! setup guide and limits), Mapping (in the browser: it is a rich editor),
//! Event Types, Events and Rejected. Add Source, Edit, Rotate Secret
//! (shown once), Send Test, Pause, Resume, Move to Trash and Restore are
//! native.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s, Items, Side, Spec, Tab};
use crate::forms::{Field as F, Form, Kind, Reveal};
use crate::TableCell;

#[derive(Clone, Default)]
struct State {
    filter: String,
    kind: String,
    state: usize,
    open: String,
    /// Limits being changed in place: the addresses (one a line) and the
    /// rate, until Save Changes.
    cidrs: Option<String>,
    rate: Option<String>,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
}

fn state() -> State {
    STATE.with(|x| x.borrow().clone())
}

/// The State choice, as the web's.
const STATES: [&str; 8] = ["All", "Receiving", "Idle", "Rejecting", "Failing", "Plugin Not Installed", "Paused", "Trash"];

/// The verification methods: (key, label).
const METHODS: [(&str, &str); 5] =
    [("hmac", "Signature (HMAC SHA-256)"), ("token", "Token Header"), ("bearer", "Bearer Token"), ("basic", "Basic Auth"), ("path", "Secret in Address")];

fn yes(v: &Value, k: &str) -> bool {
    v[k].as_bool() == Some(true)
}

/// The web's sourceState: (words, cell tone).
fn source_state(v: &Value, now: i64) -> (&'static str, i32) {
    let err = s(v, "lastError");
    if !s(v, "deletedAt").is_empty() {
        ("In Trash", 4)
    } else if !yes(v, "enabled") {
        ("Paused", 4)
    } else if yes(v, "pluginMissing") {
        ("Plugin Not Installed", 2)
    } else if err.starts_with("Rejected") {
        ("Rejecting", 2)
    } else if s(v, "mode") == "poll" && !err.is_empty() {
        ("Failing", 3)
    } else if super::secs(&s(v, "lastEventAt")).is_some_and(|t| now - t < 86_400) {
        ("Receiving", 1)
    } else {
        ("Idle", 4)
    }
}

fn mode_name(v: &Value) -> &'static str {
    match s(v, "mode").as_ref() {
        "internal" => "Internal",
        "poll" => "Poll",
        _ => "Webhook",
    }
}

/// The web's kindName: Built In, the preset's (or plugin's) name, else
/// the plugin or the kind.
fn kind_name(v: &Value, presets: &[Value]) -> String {
    if s(v, "mode") == "internal" {
        return "Built In".into();
    }
    let kind = s(v, "kind");
    if let Some(p) = presets.iter().find(|p| s(p, "key") == kind.as_ref()) {
        let plugin = s(p, "pluginName");
        return if plugin.is_empty() { s(p, "name").into_owned() } else { plugin.into_owned() };
    }
    if let Some(rest) = kind.strip_prefix("plugin:") {
        return rest.split(':').next().unwrap_or(rest).to_string();
    }
    kind.into_owned()
}

/// The kind as chips, with Plugin when a plugin provides it.
fn kind_chips(v: &Value, presets: &[Value]) -> Vec<crate::KLine> {
    let chip = |x: String| crate::KLine { text: x.into(), ..Default::default() };
    let mut out = vec![chip(kind_name(v, presets))];
    if s(v, "kind").starts_with("plugin:") {
        out.push(chip("Plugin".into()));
    }
    out
}

/// The web's describeVerification.
fn describe(v: &Value) -> String {
    let or = |k: &str, d: &str| {
        let x = s(v, k);
        if x.is_empty() {
            d.to_string()
        } else {
            x.into_owned()
        }
    };
    match s(v, "method").as_ref() {
        "hmac" => {
            let ts = s(v, "timestampHeader");
            format!("Signature (HMAC SHA-256) in {}{}", or("header", "X-Signature"), if ts.is_empty() { String::new() } else { format!(", timestamp in {ts}") })
        }
        "token" => format!("Token in {}", or("header", "X-Webhook-Token")),
        "bearer" => "Bearer token in Authorization".into(),
        "basic" => format!("Basic Auth as {}", s(v, "username")),
        "path" => "Secret in the address".into(),
        x => x.to_string(),
    }
}

/// The web's replayGuard.
fn replay_guard(v: &Value) -> String {
    let mut parts = vec![];
    if !s(v, "timestampHeader").is_empty() {
        let tol = n(v, "toleranceSeconds");
        parts.push(format!("refuse timestamps more than {} seconds off", if tol > 0 { tol } else { 300 }));
    }
    let d = s(v, "deliveryHeader");
    if !d.is_empty() {
        parts.push(format!("refuse a repeated {d} for 24 h"));
    }
    if parts.is_empty() {
        return "None".into();
    }
    let x = parts.join(", and ");
    let mut c = x.chars();
    c.next().map(|f| f.to_uppercase().collect::<String>() + c.as_str()).unwrap_or_default()
}

fn cap(x: &str) -> String {
    let mut c = x.chars();
    c.next().map(|f| f.to_uppercase().collect::<String>() + c.as_str()).unwrap_or_default()
}

/// The web's slugFrom: lowercase letters, digits and hyphens.
fn slug_from(name: &str) -> String {
    let mut out = String::new();
    for ch in name.to_lowercase().chars() {
        if ch.is_ascii_alphanumeric() {
            out.push(ch);
        } else if !out.ends_with('-') && !out.is_empty() {
            out.push('-');
        }
    }
    out.trim_end_matches('-').chars().take(63).collect()
}

fn valid_slug(x: &str) -> bool {
    let b = x.as_bytes();
    (2..=63).contains(&b.len())
        && b[0].is_ascii_lowercase() | b[0].is_ascii_digit()
        && b.iter().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || *c == b'-')
}

// ---- Loading -------------------------------------------------------------------

/// The presets, the Trash and, with a source open, the source with its
/// samples, event types, latest events and refused requests.
pub async fn extra(client: &wemanageit::Client) -> Value {
    let st = state();
    let get = |p: String, q: Vec<(&'static str, String)>| async move {
        let q: Vec<(&str, &str)> = q.iter().map(|(k, v)| (*k, v.as_str())).collect();
        client.call("GET", &p, &q, None).await.unwrap_or(Value::Null)
    };
    let mut out = json!({
        "presets": get("/api/notify/source-presets".into(), vec![]).await,
        "trash": get("/api/notify/sources".into(), vec![("trash", "true".into())]).await,
    });
    if !st.open.is_empty() {
        let base = wemanageit::path("/api/notify/sources/{id}", &[("id", &st.open)]);
        let src = client.call("GET", &base, &[], None).await.unwrap_or_else(|e| json!({ "error": e.to_string() }));
        let webhook = s(&src, "mode") == "webhook";
        out["source"] = src;
        if webhook {
            out["samples"] = get(format!("{base}/samples"), vec![]).await;
            out["rejects"] = get(format!("{base}/rejects"), vec![]).await;
        }
        out["types"] = get("/api/notify/event-types".into(), vec![]).await;
        out["events"] = get("/api/notify/events".into(), vec![("source", st.open.clone()), ("limit", "50".into())]).await;
    }
    out
}

// ---- Drawing -------------------------------------------------------------------

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let extra = p.chart.clone().unwrap_or(Value::Null);
    if !state().open.is_empty() {
        return draw_source(st, p, &extra);
    }
    use crate::kube::tabs::{choose, input};
    use crate::kube::{one, row, sec, t, table, Cx};
    let now = super::now();
    let f = state();
    let presets = list(&extra, "presets");
    let trash = f.state == 7;
    let all: Vec<Value> = if trash { list(&extra, "trash").to_vec() } else { p.items.first().and_then(Value::as_array).cloned().unwrap_or_default() };
    let mut kinds: Vec<String> = all.iter().map(|x| kind_name(x, presets)).collect();
    kinds.sort();
    kinds.dedup();
    let shown: Vec<&Value> = all
        .iter()
        .filter(|x| f.kind.is_empty() || kind_name(x, presets) == f.kind)
        .filter(|x| f.state == 0 || trash || source_state(x, now).0 == STATES[f.state])
        .filter(|x| {
            f.filter.is_empty() || format!("{} {} {}", s(x, "name"), s(x, "slug"), s(x, "description")).to_lowercase().contains(&f.filter.to_lowercase())
        })
        .collect();
    let mut kind_options = vec!["All".to_string()];
    kind_options.extend(kinds.iter().cloned());
    let kind_at = kinds.iter().position(|k| *k == f.kind).map_or(0, |i| i + 1);
    let mut count = row(vec![t(format!("{} {}", shown.len(), if shown.len() == 1 { "source" } else { "sources" }))]);
    count.kind = 6;
    let bar = crate::panels::filters(
        "src-filter",
        vec![
            input("", &f.filter, "Filter Sources", ""),
            choose("Kind", &kind_options, kind_at, ""),
            choose("State", &STATES.map(String::from), f.state, ""),
            count,
        ],
        &[255.0, 140.0, 170.0, 120.0],
    );
    let title = if trash { "Trash" } else { "Sources" };
    let body = if shown.is_empty() {
        let mut k = sec("src-list", 2, title);
        let words = if trash {
            "Trash is empty."
        } else if all.is_empty() {
            "No sources yet."
        } else {
            "No sources match the filters."
        };
        let mut r = row(vec![t(words)]);
        r.kind = 36;
        k.rows = super::model(vec![r]);
        k
    } else {
        let rows = shown
            .iter()
            .map(|x| {
                let (words, tone) = source_state(x, now);
                let mut kind = t("").tone(18);
                kind.lines = super::model(kind_chips(x, presets));
                let last = s(x, "lastEventAt");
                let mut cells = vec![
                    t(s(x, "name").into_owned()).link(),
                    kind,
                    t(mode_name(x)),
                    t(words).tone(tone),
                    t(n(x, "events24h").to_string()).tone(21),
                    t(if last.is_empty() { "Never".to_string() } else { crate::infra::ago(&last, now) }).tone(23),
                ];
                if trash {
                    let mut c = t("");
                    c.button = "Restore".into();
                    cells.push(c);
                }
                row(cells)
            })
            .collect();
        if trash {
            table(
                sec("src-list", 0, title),
                &["Name", "Kind", "Mode", "State", "Events, 24 h", "Last Event", ""],
                &[0.2, 0.16, 0.12, 0.14, 0.13, 0.13, 0.12],
                rows,
            )
        } else {
            table(sec("src-list", 0, title), &["Name", "Kind", "Mode", "State", "Events, 24 h", "Last Event"], &[0.24, 0.18, 0.13, 0.16, 0.13, 0.16], rows)
        }
    };
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(SOURCES.title.into());
    let add = crate::ActionItem { id: "src-add".into(), label: "Add Source".into(), primary: true, needs_row: false, danger: false };
    // The app's own events: the standalone app's name where it runs alone.
    let meta = SOURCES.description.replace("WeManageIt", &crate::nav::product());
    crate::panels::show(st, "notify-sources", &meta, vec![add], vec![one(bar), one(body)]);
}

/// A source's tabs: (id, label).
fn tabs_of(src: &Value) -> Vec<(&'static str, String)> {
    match s(src, "mode").as_ref() {
        "internal" => vec![("types", "Event Types".into()), ("events", "Events".into())],
        "poll" => vec![("setup", "Setup".into()), ("types", "Event Types".into()), ("events", "Events".into())],
        _ => vec![
            ("setup", "Setup".into()),
            ("mapping", "Mapping".into()),
            ("types", "Event Types".into()),
            ("events", "Events".into()),
            ("rejected", format!("Rejected ({})", n(src, "rejectedCount"))),
        ],
    }
}

/// The preset a source was made from.
fn preset_of<'a>(src: &Value, extra: &'a Value) -> Option<&'a Value> {
    list(extra, "presets").iter().find(|p| s(p, "key") == s(src, "kind"))
}

fn draw_source(st: &crate::AppState, p: &super::catalog::Page, extra: &Value) {
    use crate::kube::{one, row, sec, t, table, two, Cx};
    let now = super::now();
    let src = &extra["source"];
    let name = s(src, "name").into_owned();
    st.set_list_crumbs(crate::kube::strings(&["Notifications".into(), "Sources".into(), if name.is_empty() { "Source".into() } else { name.clone() }]));
    if !src.is_object() || src.get("error").is_some() {
        st.set_list_tabs(slint::ModelRc::default());
        st.set_list_title("Source".into());
        let mut k = sec("src-error", 14, "Source");
        k.note = if src.is_object() { s(src, "error").into_owned().into() } else { "Loading…".into() };
        k.foot = true;
        crate::panels::show(st, "notify-sources", "", vec![], vec![one(k)]);
        return;
    }
    let tabs = tabs_of(src);
    let at = (p.tab.max(0) as usize).min(tabs.len() - 1);
    st.set_list_tabs(crate::kube::strings(&tabs.iter().map(|x| x.1.clone()).collect::<Vec<_>>()));
    st.set_list_tab(at as i32);
    st.set_list_title(name.clone().into());
    let presets = list(extra, "presets");
    let preset = preset_of(src, extra);
    let trashed = !s(src, "deletedAt").is_empty();
    let internal = s(src, "mode") == "internal";
    let polled = s(src, "mode") == "poll";
    let samples = list(extra, "samples");
    // The header's buttons, as the web's.
    let button = |id: &str, label: &str, primary: bool| crate::ActionItem { id: id.into(), label: label.into(), primary, needs_row: false, danger: false };
    let actions = if internal {
        vec![]
    } else if trashed {
        vec![button("src-restore", "Restore", true)]
    } else {
        let mut a = vec![];
        if !polled {
            a.push(button("src-test", "Send Test", false));
        }
        a.push(button("src-pause", if yes(src, "enabled") { "Pause" } else { "Resume" }, false));
        a.push(button("src-trash", "Move to Trash", false));
        // Save Changes belongs to the Setup tab, where the limits are.
        if !polled && tabs_of(src).get((p.tab.max(0) as usize).min(tabs_of(src).len() - 1)).is_some_and(|x| x.0 == "setup") {
            a.push(button("src-save", "Save Changes", true));
        }
        a
    };
    let bands = match tabs[at].0 {
        "setup" if polled => {
            let mut k = sec("src-poll", 1, "Setup");
            let settings = &src["settings"];
            let mut rows = vec![row(vec![t("Checks").sub(format!("Every {} seconds", preset.map(|p| n(p, "intervalSec")).filter(|x| *x > 0).unwrap_or(60)))])];
            for x in preset.map(|p| list(p, "settings").to_vec()).unwrap_or_default() {
                let v = s(settings, &s(&x, "key")).into_owned();
                let shown = if yes(&x, "secret") {
                    if v.is_empty() {
                        "Not set".into()
                    } else {
                        "Set".to_string()
                    }
                } else {
                    v
                };
                rows.push(row(vec![t(s(&x, "label").into_owned()).sub(if shown.is_empty() { "—".into() } else { shown })]));
            }
            k.rows = super::model(rows);
            k.widths = super::model(vec![300.0]);
            if !trashed {
                k.buttons = super::model(vec![crate::kube::act("src-poll-edit", "Edit", false)]);
            }
            vec![one(k)]
        }
        "setup" => {
            let v = &src["verification"];
            let mut ep = sec("src-endpoint", 1, "Endpoint and Verification");
            let mut rows = vec![
                row(vec![t("Endpoint").sub(s(src, "endpoint").into_owned()).mono()]),
                row(vec![t("Verification").sub(describe(v))]),
                row(vec![t("Replay Guard").sub(replay_guard(v))]),
            ];
            let until = s(src, "previousSecretUntil");
            let secret = if yes(src, "hasSecret") { "Set" } else { "Not set" };
            rows.push(row(vec![t("Secret").sub(if until.is_empty() {
                secret.to_string()
            } else {
                format!("{secret} · the previous secret is accepted until {}", super::incoverview::us_long(&until))
            })]));
            if s(src, "kind") != "generic" {
                if let Some(p) = preset {
                    let mut r = row(vec![t(format!("Set by the {} preset.", s(p, "name")))]);
                    r.kind = 36;
                    rows.push(r);
                }
            }
            ep.rows = super::model(rows);
            ep.widths = super::model(vec![320.0]);
            if !trashed {
                let mut b = vec![crate::kube::act("src-rotate", "Rotate Secret", false)];
                if s(src, "kind") == "generic" {
                    b.push(crate::kube::act("src-verify", "Edit", false));
                }
                ep.buttons = super::model(b);
            }
            let mut guide = sec("src-guide", 2, "Setup Guide");
            let steps: Vec<String> = preset.map(|p| list(p, "guide").iter().filter_map(Value::as_str).map(String::from).collect()).unwrap_or_default();
            let setup = preset.map(|p| s(p, "setup").into_owned()).unwrap_or_default();
            let mut rows: Vec<crate::KRow> = if !setup.is_empty() {
                setup.lines().filter(|l| !l.trim().is_empty()).map(|l| row(vec![t(l.trim_start_matches(['#', ' ']).to_string())])).collect()
            } else if !steps.is_empty() {
                steps.iter().enumerate().map(|(i, g)| row(vec![t(format!("{}. {g}", i + 1))])).collect()
            } else {
                vec![row(vec![t("Point the sender at the endpoint, with the verification above.")])]
            };
            for r in &mut rows {
                r.kind = 36;
            }
            let payload = preset.map(|p| s(p, "payload").into_owned()).unwrap_or_default();
            if !payload.is_empty() {
                let mut r = row(vec![t(payload)]);
                r.kind = 29;
                rows.push(r);
            }
            guide.rows = super::model(rows);
            // The limits are changed in place, as the web's, and saved
            // with Save Changes.
            let (cidrs, rate) = limits_now(src);
            let mut limits = sec("src-limits", 7, "Limits");
            let mut rows = vec![
                crate::kube::tabs::area("Allowed Addresses", &cidrs, "Addresses or CIDR ranges, one per line. Empty allows any."),
                crate::kube::tabs::input("Rate Limit", &rate, "", "Requests a minute. Requests over it are refused with 429 and listed on Rejected."),
            ];
            if trashed {
                for r in &mut rows {
                    r.off = true;
                }
            }
            limits.rows = super::model(rows);
            limits.widths = super::model(vec![0.0, 1.0]);
            vec![two(ep, guide, 0.5), one(limits)]
        }
        "mapping" => {
            // The mapping editor previews samples as it is typed: it stays
            // in the browser.
            let mut k = sec("src-mapping", 14, "Mapping");
            k.note = "The mapping turns each request into an event, previewed against the samples the source received. It is edited in the browser.".into();
            k.buttons = super::model(vec![crate::kube::act("src-mapping-open", "Open Mapping", true)]);
            vec![one(k)]
        }
        "types" => {
            let mine: Vec<&Value> = list(extra, "types").iter().filter(|x| s(x, "sourceId") == s(src, "id")).collect();
            let k = if mine.is_empty() {
                empty("src-types", "Event Types", "No event types yet. They are learned from the events the source sends.")
            } else {
                let rows = mine
                    .iter()
                    .map(|x| {
                        let state = if yes(x, "confirmed") { t("Confirmed").tone(1) } else { t("New").tone(4) };
                        row(vec![t(s(x, "key").into_owned()).mono(), t(cap(&s(x, "defaultSeverity"))), state])
                    })
                    .collect();
                table(sec("src-types", 0, "Event Types"), &["Type", "Default Level", "State"], &[0.5, 0.25, 0.25], rows)
            };
            vec![one(k)]
        }
        "events" => {
            let events = list(&extra["events"], "events");
            let k = if events.is_empty() {
                empty("src-events", "Latest Events", "No events from this source yet.")
            } else {
                let rows = events
                    .iter()
                    .map(|e| {
                        let (lv, tone) = if s(e, "action") == "resolve" {
                            ("Resolved".to_string(), 1)
                        } else {
                            let sev = s(e, "severity");
                            (
                                cap(&sev),
                                match sev.as_ref() {
                                    "critical" => 3,
                                    "warning" => 2,
                                    _ => 4,
                                },
                            )
                        };
                        row(vec![
                            t(crate::infra::ago(&s(e, "receivedAt"), now)).tone(23),
                            t(lv).tone(tone),
                            t(s(e, "title").into_owned()),
                            t(s(e, "type").into_owned()).mono(),
                        ])
                    })
                    .collect();
                table(sec("src-events", 0, "Latest Events"), &["When", "Level", "Title", "Type"], &[0.18, 0.14, 0.43, 0.25], rows)
            };
            vec![one(k)]
        }
        _ => {
            let rejects = list(extra, "rejects");
            let k = if rejects.is_empty() {
                let mut k = sec("src-rejected", 14, "Nothing Refused");
                k.note = "No requests have been refused.".into();
                k
            } else {
                let rows = rejects
                    .iter()
                    .map(|r| {
                        row(vec![t(super::incoverview::us_long(&s(r, "at"))).tone(23), t(cap(&s(r, "reason"))).tone(2), t(s(r, "address").into_owned()).mono()])
                    })
                    .collect();
                let mut k = table(sec("src-rejected", 0, "Rejected Requests"), &["When", "Reason", "From"], &[0.3, 0.4, 0.3], rows);
                k.meta = "Last 50 kept".into();
                k
            };
            vec![one(k)]
        }
    };
    let mut bands = bands;
    if trashed {
        let mut note = sec("src-trashed", 15, "");
        note.note = "In Trash. Its endpoint refuses requests; its events are kept.".into();
        note.note_tone = 4;
        bands.insert(0, one(note));
    }
    crate::panels::show(st, "notify-sources", "", actions, bands);
    // The header's line: the kind for a plugin, the state and the count.
    let (words, tone) = source_state(src, now);
    let mut meta = vec![];
    if s(src, "kind").starts_with("plugin:") {
        let how = if polled { format!("Poll, every {} s", preset.map(|p| n(p, "intervalSec")).unwrap_or(0)) } else { "Webhook".into() };
        meta.push(crate::MetaPart { text: format!("{} · {how} ·", kind_name(src, presets)).into(), tone: -1 });
    }
    meta.push(crate::MetaPart { text: words.into(), tone: meta_level(tone) });
    let count = n(src, "events24h");
    meta.push(crate::MetaPart { text: format!("· {count} {} in 24 h", if count == 1 { "event" } else { "events" }).into(), tone: -1 });
    st.set_list_meta(slint::ModelRc::new(slint::VecModel::from(meta)));
    // Send Test needs a sample to send.
    if samples.is_empty() {
        st.set_list_header_off("src-test".into());
    }
    // Save Changes waits for a change.
    if !dirty(src) {
        st.set_list_header_off2("src-save".into());
    }
}

/// The limits as shown: the change in progress, else the source's.
fn limits_now(src: &Value) -> (String, String) {
    let f = state();
    let cidrs: Vec<&str> = list(src, "allowCidrs").iter().filter_map(Value::as_str).collect();
    (f.cidrs.unwrap_or_else(|| cidrs.join("\n")), f.rate.unwrap_or_else(|| n(src, "ratePerMin").to_string()))
}

fn dirty(src: &Value) -> bool {
    let f = state();
    let cidrs: Vec<&str> = list(src, "allowCidrs").iter().filter_map(Value::as_str).collect();
    f.cidrs.is_some_and(|c| c.split_whitespace().collect::<Vec<_>>() != cidrs) || f.rate.is_some_and(|r| r.trim() != n(src, "ratePerMin").to_string())
}

fn empty(id: &str, title: &str, words: &str) -> crate::KSec {
    use crate::kube::{row, sec, t};
    let mut k = sec(id, 2, title);
    let mut r = row(vec![t(words)]);
    r.kind = 36;
    k.rows = super::model(vec![r]);
    k
}

/// A cell tone as a header Status level.
fn meta_level(tone: i32) -> i32 {
    match tone {
        1 => 3,
        2 => 1,
        3 => 2,
        _ => 4,
    }
}

// ---- Forms ---------------------------------------------------------------------

/// What Core takes back on PUT: the source as it is, with `enabled` and
/// its version.
fn draft(src: &Value) -> Value {
    json!({
        "name": src["name"], "slug": src["slug"], "description": src["description"],
        "verification": src["verification"], "mapping": src["mapping"],
        "allowCidrs": src["allowCidrs"], "ratePerMin": src["ratePerMin"],
        "enabled": src["enabled"], "version": src["version"],
    })
}

fn source_path(src: &Value) -> String {
    wemanageit::path("/api/notify/sources/{id}", &[("id", &s(src, "id"))])
}

/// Add Source, as the web's: a preset, its name and address, how the
/// sender proves itself, and the secret (generated, or the sender's own).
/// The new secret is shown once.
pub fn add_form(extra: &Value) -> Form {
    let presets: Vec<Value> = list(extra, "presets").iter().filter(|p| s(p, "problem").is_empty()).cloned().collect();
    let taken: Vec<String> = list(extra, "trash").iter().filter_map(|x| x["slug"].as_str().map(String::from)).collect();
    let mut options: Vec<(String, String)> = presets
        .iter()
        .map(|p| {
            let plugin = if yes(p, "plugin") { " · Plugin" } else { "" };
            (s(p, "key").into_owned(), format!("{}{plugin} — {}", s(p, "name"), s(p, "description")))
        })
        .collect();
    if options.is_empty() {
        options.push(("generic".into(), "Generic webhook".into()));
    }
    let mut pick = F::new("preset", "Preset", Kind::Select(options));
    pick.hint = "What sends to it. A preset sets the verification and mapping.".into();
    let mut method = F::new("verification.method", "Verification", Kind::Select(METHODS.iter().map(|(k, l)| (k.to_string(), l.to_string())).collect()));
    method.setting = "generic".into();
    method.hint = "How the sender proves each request comes from it.".into();
    let generic = |key: &'static str, label: &str, about: &str| {
        let mut x = F::text(key, label);
        x.setting = "generic".into();
        x.about = about.into();
        x
    };
    let mut secret_choice = F::new(
        "secretChoice",
        "Secret",
        Kind::Radio(vec![("generate".into(), "Generate a secret".into()), ("own".into(), "Use one the sender already has".into())]),
    );
    secret_choice.setting = "webhook".into();
    let mut own = F::new("secret", "Secret", Kind::Secret);
    own.setting = "own".into();
    own.hint = "At least 16 characters.".into();
    let mut slug = F::text("slug", "Address");
    slug.setting = "webhook".into();
    slug.hint = "Lowercase letters, digits and hyphens. Senders post to /hooks/notify/<address>.".into();
    let slug = slug.valid(|x| x.is_empty() || valid_slug(x), "Use 2 to 63 lowercase letters, digits and hyphens.");
    let mut limits = F::new("limits", "", Kind::Note);
    limits.value = "Any address may send, up to 60 requests a minute. Change the limits later on the Setup tab.".into();
    limits.setting = "webhook".into();
    let mut fields = vec![
        pick,
        F::text("name", "Name").required(),
        slug,
        F::text("description", "Description").placeholder("Optional"),
        method,
        generic("verification.header", "Signature Header", "hmac").placeholder("X-Signature").half(),
        generic("verification.timestampHeader", "Timestamp Header", "hmac").hint("Optional, recommended. Requests more than 5 minutes off are refused.").half(),
        generic("verification.header", "Token Header", "token").placeholder("X-Webhook-Token"),
        generic("verification.username", "Username", "basic").hint("The secret is the password."),
        generic("verification.deliveryHeader", "Delivery ID Header", "").hint("Optional. A request repeating an ID seen in the last 24 hours is refused."),
        secret_choice,
        own,
        limits,
    ];
    // A preset's own settings (a plugin's): text, or secret when marked so.
    for p in &presets {
        for x in list(p, "settings") {
            let key: &'static str = Box::leak(format!("settings.{}", s(x, "key")).into_boxed_str());
            let mut fl = if yes(x, "secret") { F::new(key, &s(x, "label"), Kind::Secret) } else { F::text(key, &s(x, "label")) };
            fl.setting = format!("preset:{}", s(p, "key"));
            fl.hint = s(x, "hint").into_owned();
            fields.push(fl);
        }
    }
    let mut f = Form::new("src-add", "Add Source", "POST", "/api/notify/sources", fields);
    f.wide = true;
    f.submit = "Add Source".into();
    f.data = json!({ "presets": presets, "taken": taken });
    f.reveal = Some(Reveal {
        pointer: "/secret",
        title: "Source Is Ready — Copy the Secret Now",
        note: "Senders post to the endpoint on the source's Setup tab, with this secret. It will not be shown again.",
    });
    f.done = "Source added.".into();
    f.adjust = adjust_add;
    f.shape = shape_add;
    adjust_add(&mut f);
    f
}

fn adjust_add(f: &mut Form) {
    let key = f.get("preset").map(|x| x.choice().to_string()).unwrap_or_default();
    let presets = list(&f.data, "presets").to_vec();
    let poll = presets.iter().any(|p| s(p, "key") == key && s(p, "mode") == "poll");
    let generic = key == "generic";
    let method = f.get("verification.method").map(|x| x.choice().to_string()).unwrap_or_default();
    let own = f.get("secretChoice").map(|x| x.choice() == "own").unwrap_or(false);
    // The address follows the name until it is changed.
    let name = f.get("name").map(|x| x.value.clone()).unwrap_or_default();
    let taken: Vec<String> = list(&f.data, "taken").iter().filter_map(|x| x.as_str().map(String::from)).collect();
    for x in f.fields.iter_mut() {
        x.hidden = match x.setting.as_str() {
            "generic" => !generic || (!x.about.is_empty() && x.about != method),
            "webhook" => poll,
            "own" => poll || !own,
            "" => false,
            other => other != format!("preset:{key}"),
        };
        if x.key == "slug" {
            let derived = f.data["slugFrom"].as_str().map(slug_from).unwrap_or_default();
            if x.value.is_empty() || x.value == derived {
                x.value = slug_from(&name);
            }
            x.hint = if taken.contains(&x.value) {
                "Another source (perhaps in Trash) uses this address.".into()
            } else {
                format!("Lowercase letters, digits and hyphens. Senders post to /hooks/notify/{}.", if x.value.is_empty() { "…" } else { &x.value })
            };
        }
    }
    f.data["slugFrom"] = json!(name);
}

fn shape_add(f: &Form, b: &mut Value) {
    let key = s(b, "preset").into_owned();
    let presets = list(&f.data, "presets");
    let poll = presets.iter().any(|p| s(p, "key") == key && s(p, "mode") == "poll");
    if poll {
        b["slug"] = Value::Null;
    }
    if key != "generic" {
        b["verification"] = Value::Null;
    }
    if poll || s(b, "secretChoice") != "own" {
        b["secret"] = Value::Null;
    }
    if let Some(o) = b.as_object_mut() {
        o.remove("secretChoice");
        o.remove("limits");
    }
}

/// Limits (and, for a generic source, its verification), as the web's
/// Setup tab edits them.
fn limits_form(src: &Value, with_verification: bool) -> Form {
    let cidrs: Vec<&str> = list(src, "allowCidrs").iter().filter_map(Value::as_str).collect();
    let mut fields = vec![];
    if with_verification {
        let v = &src["verification"];
        let mut method = F::new("verification.method", "Verification", Kind::Select(METHODS.iter().map(|(k, l)| (k.to_string(), l.to_string())).collect()));
        method.choose(&s(v, "method"));
        method.hint = "How the sender proves each request comes from it.".into();
        let field = |key: &'static str, label: &str, about: &str, value: String| {
            let mut x = F::text(key, label).value(&value);
            x.about = about.into();
            x.setting = "verify".into();
            x
        };
        fields.push(method);
        fields.push(field("verification.header", "Signature Header", "hmac", s(v, "header").into_owned()).placeholder("X-Signature").half());
        fields.push(field("verification.timestampHeader", "Timestamp Header", "hmac", s(v, "timestampHeader").into_owned()).half());
        fields.push(field("verification.header", "Token Header", "token", s(v, "header").into_owned()).placeholder("X-Webhook-Token"));
        fields.push(field("verification.username", "Username", "basic", s(v, "username").into_owned()).hint("The secret is the password."));
        fields.push(
            field("verification.deliveryHeader", "Delivery ID Header", "", s(v, "deliveryHeader").into_owned())
                .hint("Optional. A request repeating an ID seen in the last 24 hours is refused."),
        );
    }
    let mut addresses = F::new("allowCidrs", "Allowed Addresses", Kind::Lines);
    addresses.value = cidrs.join("\n");
    addresses.hint = "Addresses or CIDR ranges, one per line. Empty allows any.".into();
    let mut rate = F::new("ratePerMin", "Rate Limit", Kind::Number);
    rate.value = n(src, "ratePerMin").to_string();
    rate.hint = "Requests a minute. Requests over it are refused with 429 and listed on Rejected.".into();
    fields.push(addresses);
    fields.push(rate);
    let title = if with_verification { "Endpoint and Limits" } else { "Limits" };
    let mut f = Form::new("src-limits", title, "PUT", source_path(src), fields);
    f.base = draft(src);
    f.submit = "Save Changes".into();
    f.done = "Changes saved.".into();
    f.adjust = |f| {
        let method = f.get("verification.method").map(|x| x.choice().to_string()).unwrap_or_default();
        for x in f.fields.iter_mut().filter(|x| x.setting == "verify") {
            x.hidden = !x.about.is_empty() && x.about != method;
        }
    };
    f.shape = |_, b| {
        b["ratePerMin"] = json!(s(b, "ratePerMin").trim().parse::<i64>().unwrap_or(60));
    };
    (f.adjust)(&mut f);
    f
}

/// A question with one button: Rotate Secret or Move to Trash.
fn confirm(id: &str, title: &str, intro: String, submit: &str, method: &'static str, path: String) -> Form {
    let mut f = Form::new(id, title, method, path, vec![]);
    f.intro = intro;
    f.submit = submit.into();
    f
}

// ---- Clicks ----------------------------------------------------------------------

fn data(app: &crate::App) -> Option<(Vec<Value>, Value)> {
    app.with_ops(|o| {
        if let super::Ops::Catalog(p) = o {
            Some((p.items.first().and_then(Value::as_array).cloned().unwrap_or_default(), p.chart.clone().unwrap_or(Value::Null)))
        } else {
            None
        }
    })
    .flatten()
}

/// Opens a source, or goes back to the list ("").
fn open(app: &crate::App, id: &str) {
    STATE.with(|x| {
        let mut x = x.borrow_mut();
        x.open = id.to_string();
        x.cidrs = None;
        x.rate = None;
    });
    if let Some(ui) = app.ui.upgrade() {
        slint::ComponentHandle::global::<crate::AppState>(&ui).set_list_tab(0);
    }
    app.ops_tab(0);
}

/// The rows the list shows, in order, for a click on one.
fn shown(items: &[Value], extra: &Value) -> Vec<Value> {
    let f = state();
    let now = super::now();
    let presets = list(extra, "presets");
    let trash = f.state == 7;
    let all: Vec<Value> = if trash { list(extra, "trash").to_vec() } else { items.to_vec() };
    all.into_iter()
        .filter(|x| f.kind.is_empty() || kind_name(x, presets) == f.kind)
        .filter(|x| f.state == 0 || trash || source_state(x, now).0 == STATES[f.state])
        .filter(|x| {
            f.filter.is_empty() || format!("{} {} {}", s(x, "name"), s(x, "slug"), s(x, "description")).to_lowercase().contains(&f.filter.to_lowercase())
        })
        .collect()
}

/// A header button.
pub fn header(app: &crate::App, id: &str) -> bool {
    let Some((_, extra)) = data(app) else { return false };
    let src = &extra["source"];
    match id {
        "src-add" => app.open_form(add_form(&extra)),
        "src-restore" => app.request("POST", format!("{}/restore", source_path(src)), None, &format!("{} is restored.", s(src, "name"))),
        "src-save" => {
            let (cidrs, rate) = limits_now(src);
            let Ok(rate) = rate.trim().parse::<i64>() else {
                app.summary("Rate Limit must be a number from 1 to 6000.");
                return true;
            };
            if !(1..=6000).contains(&rate) {
                app.summary("Rate Limit must be a number from 1 to 6000.");
                return true;
            }
            let mut body = draft(src);
            body["allowCidrs"] = json!(cidrs.split_whitespace().collect::<Vec<_>>());
            body["ratePerMin"] = json!(rate);
            STATE.with(|x| {
                let mut x = x.borrow_mut();
                x.cidrs = None;
                x.rate = None;
            });
            app.request("PUT", source_path(src), Some(body), "Changes saved.");
        }
        "src-test" => {
            let sample = list(&extra, "samples").first().map(|x| n(x, "id")).unwrap_or(0);
            app.request("POST", format!("{}/test", source_path(src)), Some(json!({ "sampleId": sample })), "Test sent.");
        }
        "src-pause" => {
            let mut body = draft(src);
            let on = !yes(src, "enabled");
            body["enabled"] = json!(on);
            let words = if on { format!("{} is receiving again.", s(src, "name")) } else { format!("{} is paused.", s(src, "name")) };
            app.request("PUT", source_path(src), Some(body), &words);
        }
        "src-trash" => {
            let mut f = confirm(
                "src-trash",
                "Move to Trash?",
                format!("{} stops accepting requests. Its events are kept, and Restore in the Sources list's Trash brings it back.", s(src, "name")),
                "Move to Trash",
                "DELETE",
                source_path(src),
            );
            f.danger = true;
            f.done = format!("{} is in Trash.", s(src, "name"));
            f.saved = Some(|app| open(app, ""));
            app.open_form(f);
        }
        _ => return false,
    }
    true
}

/// A click on the panels: a name, Restore, Rotate Secret, Edit, Mapping.
pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((items, extra)) = data(app) else { return };
    let src = &extra["source"];
    match (sid, id) {
        ("src-list", "link") => {
            if let Some(x) = shown(&items, &extra).get(row.max(0) as usize) {
                open(app, &s(x, "id"));
            }
        }
        ("src-list", "cell-button") => {
            if let Some(x) = shown(&items, &extra).get(row.max(0) as usize) {
                app.request("POST", format!("{}/restore", source_path(x)), None, &format!("{} is restored.", s(x, "name")));
            }
        }
        (_, "src-rotate") => {
            let mut f = confirm(
                "src-rotate",
                "Rotate Secret?",
                "A new secret is made and shown once. The current one keeps working for 24 hours, so the sender can be updated without losing events. Rotating again within those 24 hours ends the old secret at once.".into(),
                "Rotate Secret",
                "POST",
                format!("{}/rotate-secret", source_path(src)),
            );
            f.reveal = Some(Reveal {
                pointer: "/secret",
                title: "New Secret — Copy It Now",
                note: "The previous secret keeps working for 24 hours. This one will not be shown again.",
            });
            f.done = "Secret rotated.".into();
            app.open_form(f);
        }
        (_, "src-verify") => app.open_form(limits_form(src, true)),
        (_, "src-poll-edit") | (_, "src-mapping-open") => {
            let tab = if id == "src-poll-edit" { "setup" } else { "mapping" };
            app.open_browser(&format!("/#Sources?source={}&tab={tab}", s(src, "id")));
        }
        _ => {}
    }
}

/// The Kind and State choices.
pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    if sid != "src-filter" {
        return;
    }
    let (items, extra) = data(app).unwrap_or_default();
    let presets = list(&extra, "presets");
    let mut kinds: Vec<String> = items.iter().chain(list(&extra, "trash")).map(|x| kind_name(x, presets)).collect();
    kinds.sort();
    kinds.dedup();
    STATE.with(|x| {
        let mut x = x.borrow_mut();
        match id {
            "row-1" => x.kind = if i <= 0 { String::new() } else { kinds.get(i as usize - 1).cloned().unwrap_or_default() },
            "row-2" => x.state = i.clamp(0, 7) as usize,
            _ => {}
        }
    });
    app.render();
}

/// Filter Sources: the list narrows as the words change.
pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    match (sid, row) {
        ("src-filter", 0) => STATE.with(|x| x.borrow_mut().filter = text.to_string()),
        ("src-limits", 0) => STATE.with(|x| x.borrow_mut().cidrs = Some(text.to_string())),
        ("src-limits", 1) => STATE.with(|x| x.borrow_mut().rate = Some(text.to_string())),
        _ => return,
    }
    app.render();
}

/// The Sources crumb on a source's page goes back to the list.
pub fn crumb(app: &crate::App, i: i32) -> bool {
    let owner = app.ui.upgrade().map(|ui| slint::ComponentHandle::global::<crate::AppState>(&ui).get_kube_owner().to_string()).unwrap_or_default();
    if owner != "notify-sources" || state().open.is_empty() || i != 1 {
        return false;
    }
    open(app, "");
    true
}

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

/// The web harness's sources.
fn demo_sources() -> Vec<Value> {
    let ago = |x: i64| super::oncall::stamp(super::now() - x);
    let src = |id: &str, slug: &str, name: &str, kind: &str, description: &str, extra: Value| {
        let mut v = json!({"id": id, "slug": slug, "name": name, "description": description, "kind": kind, "mode": "webhook", "enabled": true,
            "verification": {"method": "hmac", "header": "X-Hub-Signature-256", "prefix": "sha256="}, "mapping": {"type": "{{event}}"}, "allowCidrs": [], "ratePerMin": 120,
            "endpoint": format!("/hooks/notify/{slug}"), "hasSecret": true, "previousSecretUntil": null, "lastEventAt": ago(2400), "lastError": "", "rejectedCount": 0,
            "events24h": 14, "version": 2, "createdAt": ago(86400 * 30), "updatedAt": ago(86400 * 2), "deletedAt": null});
        if let (Some(o), Some(e)) = (v.as_object_mut(), extra.as_object()) {
            o.extend(e.clone());
        }
        v
    };
    vec![
        src(
            "core",
            "core",
            "Alerts",
            "core",
            "Alerts raised by WeManageIt itself",
            json!({"mode": "internal", "endpoint": "", "hasSecret": false, "verification": {"method": "token"}, "events24h": 31, "lastEventAt": ago(600)}),
        ),
        src("src1", "github", "GitHub", "github", "Pushes and releases from the acme organisation", json!({"events24h": 12})),
        src(
            "src2",
            "grafana",
            "Grafana",
            "grafana",
            "Alert rules from Grafana",
            json!({"verification": {"method": "bearer"}, "events24h": 4, "lastEventAt": ago(9000), "rejectedCount": 2}),
        ),
    ]
}

fn demo_presets() -> Value {
    json!([
        {"key": "github", "name": "GitHub", "description": "Pushes, releases and workflow runs", "verification": {"method": "hmac", "header": "X-Hub-Signature-256", "prefix": "sha256="}, "mapping": {"type": "{{event}}"}, "guide": []},
        {"key": "grafana", "name": "Grafana", "description": "Grafana alerting contact point", "verification": {"method": "bearer"}, "mapping": {"type": "alert.{{status}}"}, "guide": []}
    ])
}

/// The web harness's answers.
pub fn demo_extra() -> Value {
    let open = state().open;
    let mut out = json!({ "presets": demo_presets(), "trash": [] });
    if open.is_empty() {
        return out;
    }
    let src = demo_sources().into_iter().find(|x| s(x, "id") == open).unwrap_or_else(|| demo_sources()[1].clone());
    let ago = |x: i64| super::oncall::stamp(super::now() - x);
    if s(&src, "mode") == "webhook" {
        out["samples"] = json!([{"id": 41}]);
        out["rejects"] = if open == "src2" {
            json!([{"at": ago(9000), "reason": "signature did not match", "address": "203.0.113.9"}, {"at": ago(12000), "reason": "rate limited", "address": "203.0.113.9"}])
        } else {
            json!([])
        };
    }
    out["types"] = json!([
        {"key": "server_unreachable", "label": "Server offline", "sourceId": "core", "defaultSeverity": "critical", "confirmed": true},
        {"key": "server_usage", "label": "Server resource usage", "sourceId": "core", "defaultSeverity": "warning", "confirmed": true},
        {"key": "container_state", "label": "Container stopped", "sourceId": "core", "defaultSeverity": "critical", "confirmed": true},
        {"key": "push", "label": "Push", "sourceId": "src1", "defaultSeverity": "info", "confirmed": true},
        {"key": "alert.firing", "label": "Alert firing", "sourceId": "src2", "defaultSeverity": "warning", "confirmed": false}
    ]);
    out["events"] = json!({"events": []});
    out["source"] = src;
    out
}

/// The demo opens a source (`notify-sources~<id>:<tab>`).
pub fn demo_open(id: &str) {
    STATE.with(|x| x.borrow_mut().open = id.to_string());
}

pub static SOURCES: Spec = Spec {
    slug: "notify-sources",
    crumb: "Notifications › Sources",
    title: "Sources",
    description: "Inbound webhooks, polled services and WeManageIt's own events.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/notify/sources",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Name", 200.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No sources yet.",
        body: None,
        chart: None,
        demo: || json!([demo_sources()]),
    }],
    web: "/#Sources",
    live: "api:/notify/sources",
    hint: "A name opens its source · the mapping editor is in the browser · secrets are shown once",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn says_sources_as_the_web() {
        let now = super::super::now();
        let src = &demo_sources()[1];
        assert_eq!(source_state(src, now).0, "Receiving");
        assert_eq!(source_state(&json!({"enabled": false}), now).0, "Paused");
        assert_eq!(source_state(&json!({"enabled": true, "lastError": "Rejected: bad signature"}), now).0, "Rejecting");
        assert_eq!(kind_name(&demo_sources()[0], &[]), "Built In");
        assert_eq!(kind_name(&json!({"kind": "plugin:acme:hook"}), &[]), "acme");
        assert_eq!(describe(&json!({"method": "hmac", "timestampHeader": "X-Ts"})), "Signature (HMAC SHA-256) in X-Signature, timestamp in X-Ts");
        assert_eq!(replay_guard(&json!({"deliveryHeader": "X-Id"})), "Refuse a repeated X-Id for 24 h");
        assert_eq!(slug_from("My Grafana!  Alerts"), "my-grafana-alerts");
        assert!(valid_slug("grafana-2") && !valid_slug("Bad Slug"));
    }

    #[test]
    fn adds_a_generic_source_without_its_hidden_fields() {
        let mut f = add_form(&json!({"presets": [{"key": "generic", "name": "Generic", "mode": "webhook"}], "trash": []}));
        let mut b = json!({"preset": "generic", "name": "Synology", "secretChoice": "generate", "secret": "x", "limits": ""});
        (f.shape)(&f, &mut b);
        assert!(b["secret"].is_null() && b.get("secretChoice").is_none());
        f.fields.iter_mut().find(|x| x.key == "name").unwrap().value = "My Synology".into();
        (f.adjust)(&mut f);
        assert_eq!(f.get("slug").unwrap().value, "my-synology");
    }
}
