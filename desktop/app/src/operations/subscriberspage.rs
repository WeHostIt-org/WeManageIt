//! Subscribers (Notifications) as the web's: People and Audiences, each
//! searched and filtered by kind and state, with Trash and Restore. Add
//! External Subscriber and Add Audience (and editing an audience, or
//! moving it to Trash) are native. A name opens the subscriber: Contact
//! Methods (Add, Send Test, Verify, Resubscribe), Preferences (the grid
//! My Notifications has, without the Inbox) and Deliveries, with Details
//! beside them; Edit, Move to Trash and Restore in the header. Removing a
//! contact method is a delete, so it stays in the browser.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s, Items, Side, Spec, Tab};
use crate::forms::{Field as F, Form, Kind};
use crate::TableCell;

#[derive(Clone, Default)]
struct State {
    /// People (0) or Audiences (1), kept while a subscriber is open.
    tab: i32,
    text: String,
    kind: usize,
    trash: bool,
    a_text: String,
    a_kind: usize,
    a_trash: bool,
    open: String,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
    /// Add External Subscriber: the lists to add the new subscriber to, and
    /// the subscriber Core made.
    static LISTS: RefCell<Vec<Value>> = const { RefCell::new(vec![]) };
    static ADDED: RefCell<String> = const { RefCell::new(String::new()) };
}

fn state() -> State {
    STATE.with(|x| x.borrow().clone())
}

const AUDIENCE_KINDS: [(&str, &str); 4] = [("list", "List"), ("group", "Group"), ("oncall", "On Call"), ("resource", "Resource")];
const PEOPLE_KINDS: [&str; 3] = ["All Kinds", "People", "External"];
const STATES: [&str; 2] = ["Active", "In Trash"];

fn yes(v: &Value, k: &str) -> bool {
    v[k].as_bool() == Some(true)
}

/// The web's kindLabel: a contact or Channel kind's name.
fn kind_label(k: &str) -> String {
    match k {
        "sms" => "SMS".into(),
        "ntfy" => "ntfy".into(),
        "teams" => "Microsoft Teams".into(),
        "googlechat" => "Google Chat".into(),
        "pagerduty" => "PagerDuty".into(),
        "" => String::new(),
        x => {
            let mut c = x.chars();
            c.next().map(|f| f.to_uppercase().collect::<String>() + c.as_str()).unwrap_or_default()
        }
    }
}

fn subscriber_kind(v: &Value) -> &'static str {
    if s(v, "kind") == "user" {
        "Person"
    } else {
        "External"
    }
}

/// The web's subscriberState: (words, cell tone).
fn subscriber_state(v: &Value, sum: &Value, now: i64) -> (String, i32) {
    if !s(v, "deletedAt").is_empty() {
        return ("In Trash".into(), 4);
    }
    let muted = s(sum, "mutedUntil");
    if super::secs(&muted).is_some_and(|t| t > now) {
        return (format!("Muted Until {}", super::incoverview::us_long(&muted)), 4);
    }
    if sum.is_object() && sum["reachable"].as_bool() == Some(false) {
        return ("Unreachable".into(), 2);
    }
    ("Receiving".into(), 1)
}

/// The web's contactsText.
fn contacts_text(v: &Value, sum: &Value) -> String {
    if !sum.is_object() {
        return String::new();
    }
    let mut kinds: Vec<String> = vec![];
    for k in list(sum, "contacts").iter().filter_map(Value::as_str) {
        let l = kind_label(k);
        if !kinds.contains(&l) {
            kinds.push(l);
        }
    }
    let mut text = if !kinds.is_empty() {
        kinds.join(" · ")
    } else if s(v, "kind") == "user" {
        "Inbox only".into()
    } else {
        "None verified".into()
    };
    if n(sum, "unsubscribed") > 0 {
        text += &format!(" ({} unsubscribed)", n(sum, "unsubscribed"));
    }
    text
}

fn follows_text(a: &Value) -> String {
    let f = s(a, "follows");
    match s(a, "kind").as_ref() {
        "list" => "Hand-made".into(),
        "group" => format!("Group {f}").trim().to_string(),
        "oncall" => format!("Schedule {f}").trim().to_string(),
        _ => f.into_owned(),
    }
}

fn reaches_text(a: &Value) -> String {
    let Some(x) = a["reaches"].as_i64() else { return String::new() };
    match s(a, "kind").as_ref() {
        "oncall" => format!("{x} now"),
        "list" => format!("{x} subscriber{}", if x == 1 { "" } else { "s" }),
        _ => format!("{x} {}", if x == 1 { "person" } else { "people" }),
    }
}

fn audience_kind_name(k: &str) -> String {
    AUDIENCE_KINDS.iter().find(|x| x.0 == k).map_or(k.to_string(), |x| x.1.to_string())
}

/// The routes (not in Trash) whose Send steps name an audience.
fn used_by<'a>(id: &str, routes: &'a [Value]) -> Vec<&'a Value> {
    routes
        .iter()
        .filter(|r| s(r, "deletedAt").is_empty() && list(r, "steps").iter().any(|st| list(st, "audiences").iter().any(|x| x.as_str() == Some(id))))
        .collect()
}

fn delivery_state(state: &str) -> (&'static str, i32) {
    match state {
        "pending" => ("Waiting", 4),
        "failed" => ("Retrying", 3),
        "exhausted" => ("Given Up", 3),
        "sent" => ("Sent", 1),
        "suppressed" => ("Suppressed", 4),
        "cancelled" => ("Cancelled", 4),
        _ => ("Unknown", 4),
    }
}

/// "Nov 22" and "Nov 22, 2026", as the web's dates.
fn short_date(at: &str, year: bool) -> String {
    const MONTHS: [&str; 12] = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
    let Some(x) = super::secs(at) else { return "—".into() };
    let local = super::oncall::stamp(x + wmi_desktop_platform::utc_offset_minutes() as i64 * 60);
    let y = &local[0..4];
    let m = MONTHS[local[5..7].parse::<usize>().unwrap_or(1).clamp(1, 12) - 1];
    let d = local[8..10].parse::<u32>().unwrap_or(1);
    if year {
        format!("{m} {d}, {y}")
    } else {
        format!("{m} {d}")
    }
}

fn sub_path(id: &str) -> String {
    wemanageit::path("/api/notify/subscribers/{id}", &[("id", id)])
}

// ---- Loading -----------------------------------------------------------------------

/// The summaries, the Trash, the audiences and the routes; with a
/// subscriber open, theirs: methods, unsubscribes, preferences and
/// deliveries. Adding an audience needs the groups, schedules and
/// resource kinds.
pub async fn extra(client: &wemanageit::Client, admin: bool) -> Value {
    let st = state();
    let get = |p: String, q: Vec<(&'static str, &'static str)>| async move { client.call("GET", &p, &q, None).await.unwrap_or(Value::Null) };
    let mut out = json!({
        "admin": admin,
        "summaries": get("/api/notify/subscriber-summaries".into(), vec![]).await,
        "audiences": get("/api/notify/audiences".into(), vec![]).await,
        "routes": get("/api/notify/routes".into(), vec![]).await,
    });
    if st.open.is_empty() {
        if st.tab == 0 && st.trash {
            out["trash"] = get("/api/notify/subscribers".into(), vec![("trash", "1")]).await;
        }
        if st.tab == 1 && st.a_trash {
            out["audienceTrash"] = get("/api/notify/audiences".into(), vec![("trash", "1")]).await;
        }
        if admin && st.tab == 1 {
            out["groups"] = get("/api/iam/groups".into(), vec![]).await;
            // On-call schedules belong to Incidents.
            if crate::nav::serves_module("incidents") {
                out["schedules"] = get("/api/oncall/schedules".into(), vec![]).await;
            }
            out["catalog"] = get("/api/iam/catalog".into(), vec![]).await;
        }
        return out;
    }
    let base = sub_path(&st.open);
    let sub = client.call("GET", &base, &[], None).await.unwrap_or_else(|e| json!({ "error": e.to_string() }));
    if s(&sub, "kind") == "external" {
        out["methods"] = get(format!("{base}/contact-methods"), vec![]).await;
        out["unsubscribes"] = get(format!("{base}/unsubscribes"), vec![]).await;
    } else if admin && !s(&sub, "userId").is_empty() && crate::nav::serves_module("incidents") {
        let p = wemanageit::path("/api/users/{id}/contact-summary", &[("id", &s(&sub, "userId"))]);
        out["methods"] = get(p, vec![]).await["methods"].clone();
    }
    out["preferences"] = get(format!("{base}/preferences"), vec![]).await;
    out["deliveries"] = get(format!("{base}/deliveries"), vec![]).await;
    out["subscriber"] = sub;
    out
}

// ---- Drawing -----------------------------------------------------------------------

fn people(p: &super::catalog::Page) -> Vec<Value> {
    p.items.first().and_then(Value::as_array).cloned().unwrap_or_default()
}

fn shown_people(all: &[Value], extra: &Value) -> Vec<Value> {
    let f = state();
    let src: Vec<Value> = if f.trash { list(extra, "trash").to_vec() } else { all.to_vec() };
    let q = f.text.trim().to_lowercase();
    src.into_iter()
        .filter(|x| match f.kind {
            1 => s(x, "kind") == "user",
            2 => s(x, "kind") == "external",
            _ => true,
        })
        .filter(|x| q.is_empty() || format!("{} {}", s(x, "name"), s(x, "reference")).to_lowercase().contains(&q))
        .collect()
}

fn shown_audiences(extra: &Value) -> Vec<Value> {
    let f = state();
    let src = if f.a_trash { list(extra, "audienceTrash") } else { list(extra, "audiences") };
    let q = f.a_text.trim().to_lowercase();
    src.iter()
        .filter(|a| f.a_kind == 0 || AUDIENCE_KINDS.get(f.a_kind - 1).is_some_and(|k| s(a, "kind") == k.0))
        .filter(|a| q.is_empty() || s(a, "name").to_lowercase().contains(&q))
        .cloned()
        .collect()
}

fn empty(id: &str, title: &str, words: &str) -> crate::KSec {
    use crate::kube::{row, sec, t};
    let mut k = sec(id, 2, title);
    let mut r = row(vec![t(words)]);
    r.kind = 36;
    k.rows = super::model(vec![r]);
    k
}

fn chip(words: &str) -> crate::KCell {
    use crate::kube::{t, Cx};
    let mut c = t("").tone(18);
    c.lines = super::model(vec![crate::KLine { text: words.into(), ..Default::default() }]);
    c
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let extra = p.chart.clone().unwrap_or(Value::Null);
    if !state().open.is_empty() {
        return draw_subscriber(st, p, &extra);
    }
    use crate::kube::tabs::{choose, input};
    use crate::kube::{one, row, sec, t, table, Cx};
    let now = super::now();
    let admin = yes(&extra, "admin");
    let tab = p.tab.clamp(0, 1);
    STATE.with(|x| x.borrow_mut().tab = tab);
    let f = state();
    let all = people(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(crate::kube::strings(&[format!("People ({})", all.len()), format!("Audiences ({})", list(&extra, "audiences").len())]));
    st.set_list_tab(tab);
    st.set_list_title(SUBSCRIBERS.title.into());
    let button = |id: &str, label: &str| crate::ActionItem { id: id.into(), label: label.into(), primary: true, needs_row: false, danger: false };
    let actions = match (admin, tab) {
        (false, _) => vec![],
        (true, 0) => vec![button("sb-add", "Add External Subscriber")],
        _ => vec![button("au-add", "Add Audience")],
    };
    let bands = if tab == 0 {
        let shown = shown_people(&all, &extra);
        let mut count = row(vec![t(format!("{} {}", shown.len(), if shown.len() == 1 { "subscriber" } else { "subscribers" }))]);
        count.kind = 6;
        let bar = crate::panels::filters(
            "sb-filter",
            vec![
                input("", &f.text, "Search by name or reference", ""),
                choose("Kind", &PEOPLE_KINDS.map(String::from), f.kind, ""),
                choose("State", &STATES.map(String::from), usize::from(f.trash), ""),
                count,
            ],
            &[255.0, 140.0, 140.0, 140.0],
        );
        let title = if f.trash { "Trash" } else { "People" };
        let body = if shown.is_empty() {
            empty(
                "sb-list",
                title,
                if f.trash {
                    "Trash is empty."
                } else if all.is_empty() {
                    "No subscribers yet."
                } else {
                    "No subscribers match the filters."
                },
            )
        } else {
            let sums = &extra["summaries"];
            let rows = shown
                .iter()
                .map(|x| {
                    let sum = &sums[s(x, "id").as_ref()];
                    let name = if s(x, "name").is_empty() { "Unnamed".to_string() } else { s(x, "name").into_owned() };
                    let mut first = t(name).link();
                    if !s(x, "reference").is_empty() {
                        first = first.sub(s(x, "reference").into_owned());
                    }
                    let quiet = s(sum, "quietHours");
                    let auds: Vec<&str> = list(sum, "audiences").iter().filter_map(Value::as_str).collect();
                    let (words, tone) = subscriber_state(x, sum, now);
                    let mut cells = vec![
                        first,
                        chip(subscriber_kind(x)),
                        t(contacts_text(x, sum)),
                        if quiet.is_empty() { t("None").tone(23) } else { t(quiet.into_owned()) },
                        t(if auds.is_empty() { "—".to_string() } else { auds.join(", ") }).tone(23),
                        t(words).tone(tone),
                    ];
                    if f.trash && admin {
                        let mut c = t("");
                        c.button = "Restore".into();
                        cells.push(c);
                    }
                    row(cells)
                })
                .collect();
            if f.trash && admin {
                table(
                    sec("sb-list", 0, title),
                    &["Name", "Kind", "Contact Methods", "Quiet Hours", "Audiences", "State", ""],
                    &[0.18, 0.1, 0.18, 0.14, 0.16, 0.12, 0.12],
                    rows,
                )
            } else {
                table(
                    sec("sb-list", 0, title),
                    &["Name", "Kind", "Contact Methods", "Quiet Hours", "Audiences", "State"],
                    &[0.2, 0.1, 0.2, 0.16, 0.2, 0.14],
                    rows,
                )
            }
        };
        vec![one(bar), one(body)]
    } else {
        let shown = shown_audiences(&extra);
        let mut kinds = vec!["All Kinds".to_string()];
        kinds.extend(AUDIENCE_KINDS.iter().map(|k| k.1.to_string()));
        let bar = crate::panels::filters(
            "au-filter",
            vec![
                input("", &f.a_text, "Search audiences", ""),
                choose("Kind", &kinds, f.a_kind, ""),
                choose("State", &STATES.map(String::from), usize::from(f.a_trash), ""),
            ],
            &[255.0, 140.0, 140.0],
        );
        let title = if f.a_trash { "Trash" } else { "Audiences" };
        let body = if shown.is_empty() {
            empty(
                "au-list",
                title,
                if f.a_trash {
                    "Trash is empty."
                } else if list(&extra, "audiences").is_empty() {
                    "No audiences yet. An audience names a set of people for Send steps."
                } else {
                    "No audiences match the filters."
                },
            )
        } else {
            let routes = list(&extra, "routes");
            let rows = shown
                .iter()
                .map(|a| {
                    let mut name = if admin && !f.a_trash { t(s(a, "name").into_owned()).link() } else { t(s(a, "name").into_owned()).bold() };
                    if !s(a, "description").is_empty() {
                        name = name.sub(s(a, "description").into_owned());
                    }
                    let users = used_by(&s(a, "id"), routes);
                    let used = if users.is_empty() {
                        t("Not used").tone(23)
                    } else {
                        t(users.iter().map(|r| s(r, "name").into_owned()).collect::<Vec<_>>().join(", ")).link()
                    };
                    let follows = if s(a, "kind") == "list" { t(follows_text(a)).tone(23) } else { t(follows_text(a)) };
                    let mut cells =
                        vec![name, chip(&audience_kind_name(&s(a, "kind"))), follows, t(if f.a_trash { "—".into() } else { reaches_text(a) }), used];
                    if f.a_trash && admin {
                        let mut c = t("");
                        c.button = "Restore".into();
                        cells.push(c);
                    }
                    row(cells)
                })
                .collect();
            if f.a_trash && admin {
                table(sec("au-list", 0, title), &["Audience", "Kind", "Follows", "Reaches Now", "Used By", ""], &[0.26, 0.1, 0.18, 0.12, 0.22, 0.12], rows)
            } else {
                table(sec("au-list", 0, title), &["Audience", "Kind", "Follows", "Reaches Now", "Used By"], &[0.3, 0.1, 0.2, 0.14, 0.26], rows)
            }
        };
        vec![one(bar), one(body)]
    };
    crate::panels::show(st, "subscribers", SUBSCRIBERS.description, actions, bands);
}

const SUB_TABS: [&str; 3] = ["Contact Methods", "Preferences", "Deliveries"];

fn draw_subscriber(st: &crate::AppState, p: &super::catalog::Page, extra: &Value) {
    use crate::kube::{one, row, sec, t, table, Cx};
    let now = super::now();
    let admin = yes(extra, "admin");
    let sub = &extra["subscriber"];
    let external = s(sub, "kind") == "external";
    let trashed = !s(sub, "deletedAt").is_empty();
    let editable = admin && external && !trashed;
    let name = s(sub, "name").into_owned();
    st.set_list_crumbs(crate::kube::strings(&["Subscribers".into(), if external { "External Subscriber".into() } else { "Person".into() }]));
    if !sub.is_object() || sub.get("error").is_some() {
        st.set_list_tabs(slint::ModelRc::default());
        st.set_list_title("Subscriber".into());
        let mut k = sec("sb-error", 14, "Subscriber");
        k.note = if sub.is_object() { s(sub, "error").into_owned().into() } else { "Loading…".into() };
        crate::panels::show(st, "subscribers", "", vec![], vec![one(k)]);
        return;
    }
    let at = p.tab.clamp(0, 2);
    st.set_list_tabs(crate::kube::strings(&SUB_TABS.map(String::from)));
    st.set_list_tab(at);
    st.set_list_title(name.clone().into());
    let sum = &extra["summaries"][s(sub, "id").as_ref()];
    let button = |id: &str, label: &str| crate::ActionItem { id: id.into(), label: label.into(), primary: false, needs_row: false, danger: false };
    let actions = match (admin, external, trashed) {
        (true, true, true) => vec![button("sb-restore", "Restore")],
        (true, true, false) => vec![button("sb-edit", "Edit"), button("sb-trash", "Move to Trash")],
        (true, false, _) if !s(sub, "userId").is_empty() => vec![button("sb-user", "Open User")],
        _ => vec![],
    };
    let main = match at {
        0 => {
            let methods = list(extra, "methods");
            if external {
                let unsubs = list(extra, "unsubscribes");
                let mut k = if methods.is_empty() {
                    empty(
                        "sb-methods",
                        "Contact Methods",
                        &format!("No contact methods yet. Add an email address, a phone number for SMS, or a chat or push destination to reach {name}."),
                    )
                } else {
                    let rows = methods
                        .iter()
                        .map(|c| {
                            let off = unsubs.iter().find(|u| s(u, "contactMethodId") == s(c, "id")).map(|u| s(u, "at").into_owned());
                            let state = match &off {
                                Some(at) => t(format!("Unsubscribed {}", short_date(at, false))).tone(4),
                                None if yes(c, "verified") => t("Verified").tone(1),
                                None => t("Not Verified").tone(2),
                            };
                            let last = s(c, "lastSentAt");
                            let mut cells = vec![
                                t(s(c, "label").into_owned()).bold().sub(kind_label(&s(c, "kind"))),
                                t(if s(c, "hint").is_empty() { "—".to_string() } else { s(c, "hint").into_owned() }).mono(),
                                state,
                                t(if last.is_empty() { "—".to_string() } else { crate::infra::ago(&last, now) }).tone(23),
                            ];
                            if editable {
                                let mut b = t("");
                                b.button = if off.is_some() {
                                    "Resubscribe"
                                } else if yes(c, "verified") {
                                    "Send Test"
                                } else {
                                    "Verify"
                                }
                                .into();
                                b.button2 = "Remove".into();
                                b.plain2 = true;
                                cells.push(b);
                            }
                            row(cells)
                        })
                        .collect();
                    if editable {
                        table(sec("sb-methods", 0, "Contact Methods"), &["Method", "Sends To", "State", "Last Sent", ""], &[0.16, 0.25, 0.16, 0.14, 0.29], rows)
                    } else {
                        table(sec("sb-methods", 0, "Contact Methods"), &["Method", "Sends To", "State", "Last Sent"], &[0.28, 0.28, 0.24, 0.2], rows)
                    }
                };
                k.footer =
                    format!("Only a masked hint of each address is shown. Messages to {name} end with an Unsubscribe link for the method they went to.").into();
                if editable {
                    k.actions = super::model(vec![crate::kube::plus(crate::kube::act("sb-method-add", "Add Contact Method", false))]);
                }
                k
            } else {
                let mut k = if !admin {
                    empty("sb-methods", "Contact Methods", &format!("Administrators can see which contact methods {name} has."))
                } else if methods.is_empty() {
                    empty("sb-methods", "Contact Methods", &format!("{name} has no contact methods. They are reached by the Inbox."))
                } else {
                    let rows = methods
                        .iter()
                        .map(|c| {
                            let v = yes(c, "verified");
                            row(vec![
                                t(s(c, "label").into_owned()).bold(),
                                t(kind_label(&s(c, "kind"))),
                                t(if v { "Verified" } else { "Not Verified" }).tone(if v { 1 } else { 2 }),
                            ])
                        })
                        .collect();
                    table(sec("sb-methods", 0, "Contact Methods"), &["Method", "Kind", "State"], &[0.4, 0.3, 0.3], rows)
                };
                k.footer = format!("{name} sets these on My Notifications and My On-Call.").into();
                k
            }
        }
        1 => {
            let saved = &extra["preferences"];
            if !saved.is_object() {
                empty("sb-prefs", "Preferences", "Loading…")
            } else if editable {
                super::mynotify::set_who(&s(sub, "id"));
                let draft = super::mynotify::sync(saved);
                let dirty = draft != super::mynotify::editable(saved);
                let reachable: Vec<String> = ["email", "chat", "push", "sms"].map(String::from).to_vec();
                let mut k = super::mynotify::grid("sb-prefs", &draft, &reachable, false);
                let mut save = crate::kube::act("sb-prefs-save", "Save", true);
                save.off = !dirty;
                let mut acts: Vec<crate::KAct> = slint::Model::iter(&k.actions).collect();
                acts.push(save);
                k.actions = super::model(acts);
                // Quiet Hours as its own block under the grid, with Edit at
                // the right, as the web's.
                let q = super::mynotify::quiet_text(&draft["quietHours"]);
                k.aside = super::model(vec![slint::SharedString::from("Quiet Hours"), q.into(), "Edit".into()]);
                let tail = "Critical notifications still arrive unless a route says otherwise.";
                k.footer = if dirty { format!("Unsaved changes. Nothing applies until Save. {tail}") } else { tail.to_string() }.into();
                k
            } else {
                let def = &saved["default"];
                let fmts = [("inbox", "Inbox"), ("email", "Email"), ("chat", "Chat"), ("push", "Push"), ("sms", "SMS")];
                let level = |r: &Value| match s(r, "minLevel").as_ref() {
                    "" => "Default".to_string(),
                    x => {
                        let mut c = x.chars();
                        c.next().map(|f| f.to_uppercase().collect::<String>() + c.as_str()).unwrap_or_default()
                    }
                };
                let digest = |r: &Value| match s(r, "digest").as_ref() {
                    "" => "Default",
                    "off" => "Off",
                    "15m" => "15 Minutes",
                    "1h" => "1 Hour",
                    "daily" => "Daily",
                    _ => "Default",
                };
                let line = |r: &Value, is_default: bool| {
                    let own: Vec<&str> = list(r, "formats").iter().filter_map(Value::as_str).collect();
                    let on: Vec<&str> = if own.is_empty() { list(def, "formats").iter().filter_map(Value::as_str).collect() } else { own };
                    let mut cells = vec![if is_default { t("Default").bold() } else { t(s(r, "eventType").into_owned()).mono() }, t(level(r))];
                    cells.extend(fmts.iter().map(|(id, _)| if on.contains(id) { t("✓") } else { t("—").tone(23) }));
                    cells.push(t(digest(r)));
                    row(cells)
                };
                let mut rows = vec![line(def, true)];
                rows.extend(list(saved, "types").iter().map(|r| line(r, false)));
                let mut k = table(
                    sec("sb-prefs", 0, "Preferences"),
                    &["Event Types", "Minimum Level", "Inbox", "Email", "Chat", "Push", "SMS", "Digest"],
                    &[0.22, 0.16, 0.09, 0.09, 0.09, 0.09, 0.09, 0.17],
                    rows,
                );
                let q = &saved["quietHours"];
                let quiet = if q.is_object() { format!("{}–{}", s(q, "start"), s(q, "end")) } else { "none".into() };
                let muted = s(saved, "mutedUntil");
                let muted =
                    if super::secs(&muted).is_some_and(|x| x > now) { format!(" Muted until {}.", super::incoverview::us_long(&muted)) } else { String::new() };
                let who = if external {
                    "Only administrators change an external subscriber's preferences.".to_string()
                } else {
                    format!("{name} sets these on My Notifications.")
                };
                k.footer = format!("{who} Quiet Hours: {quiet}.{muted}").into();
                k
            }
        }
        _ => {
            let ds = list(extra, "deliveries");
            if ds.is_empty() {
                empty("sb-deliveries", "Deliveries", &format!("Nothing has been sent to {name} yet."))
            } else {
                let rows = ds
                    .iter()
                    .map(|d| {
                        let title = if s(d, "title").is_empty() { format!("Event {}", n(d, "eventId")) } else { s(d, "title").into_owned() };
                        let event = if n(d, "eventId") > 0 { t(title).link() } else { t(title) };
                        let to = if s(d, "targetKind").is_empty() {
                            s(d, "target").into_owned()
                        } else {
                            format!("{} · {}", s(d, "target"), kind_label(&s(d, "targetKind")))
                        };
                        let (words, tone) = delivery_state(&s(d, "state"));
                        let mut state = t(words).tone(tone);
                        if !s(d, "lastError").is_empty() && s(d, "state") != "sent" {
                            state = state.sub(s(d, "lastError").into_owned());
                        }
                        row(vec![t(super::eventspage::when(&s(d, "createdAt"), now)), event, t(to), state])
                    })
                    .collect();
                let mut k = table(sec("sb-deliveries", 0, "Deliveries"), &["When", "Event", "Sent To", "State"], &[0.2, 0.36, 0.26, 0.18], rows);
                k.footer = format!("The last 200 messages to {name}'s contact methods. Inbox messages are on their bell.").into();
                k
            }
        }
    };
    // Details beside the tab.
    let mut facts = sec("sb-details", 1, "Details");
    let auds: Vec<&str> = list(sum, "audiences").iter().filter_map(Value::as_str).collect();
    let quiet = s(sum, "quietHours");
    let mut rows = vec![];
    if external {
        rows.push(row(vec![t("Reference").sub(if s(sub, "reference").is_empty() { "—".into() } else { s(sub, "reference").into_owned() })]));
        rows.push(row(vec![t("Language").sub(if s(sub, "locale").is_empty() { "—".into() } else { s(sub, "locale").into_owned() })]));
    }
    rows.push(row(vec![t("Time Zone").sub(if s(sub, "timezone").is_empty() { "UTC".into() } else { s(sub, "timezone").into_owned() })]));
    rows.push(row(vec![t("Quiet Hours").sub(if quiet.is_empty() { "None".into() } else { quiet.into_owned() })]));
    rows.push(row(vec![t("Audiences").sub(if auds.is_empty() { "None".into() } else { auds.join(", ") })]));
    rows.push(row(vec![t("Added").sub(short_date(&s(sub, "createdAt"), true))]));
    facts.rows = super::model(rows);
    facts.widths = super::model(vec![300.0]);
    crate::panels::show(st, "subscribers", "", actions, vec![crate::kube::two_own(main, facts, 0.68)]);
    // The header's line: the kind, the reference, the state.
    let (words, tone) = subscriber_state(sub, sum, now);
    // The kind as the web's framed chip.
    let mut meta = vec![crate::MetaPart { text: subscriber_kind(sub).into(), tone: -3 }];
    if !s(sub, "reference").is_empty() {
        meta.push(crate::MetaPart { text: format!("· {}", s(sub, "reference")).into(), tone: -1 });
    }
    meta.push(crate::MetaPart { text: "·".into(), tone: -1 });
    meta.push(crate::MetaPart {
        text: words.into(),
        tone: match tone {
            1 => 3,
            2 => 1,
            3 => 2,
            _ => 4,
        },
    });
    st.set_list_meta(slint::ModelRc::new(slint::VecModel::from(meta)));
}

// ---- Forms ---------------------------------------------------------------------------

/// Add External Subscriber, or Edit one's details.
fn subscriber_form(current: Option<&Value>, extra: &Value) -> Form {
    let v = current.cloned().unwrap_or(Value::Null);
    let mut fields = vec![
        F::text("name", "Name").value(&s(&v, "name")).required(),
        F::text("reference", "Reference").value(&s(&v, "reference")).hint("Optional. Your own ID for them, such as a customer number. Search finds it."),
        F::text("locale", "Language").value(&s(&v, "locale")).hint("Optional. A language tag such as en-GB, kept with the subscriber."),
        F::text("timezone", "Time Zone")
            .value(&s(&v, "timezone"))
            .placeholder("Europe/Amsterdam")
            .hint("For their quiet hours and daily digests. Default UTC."),
    ];
    let lists: Vec<Value> = list(extra, "audiences").iter().filter(|a| s(a, "kind") == "list").cloned().collect();
    if current.is_none() && !lists.is_empty() {
        let mut l = F::new("lists", "Audiences", Kind::Checks(lists.iter().map(|a| (s(a, "id").into_owned(), format!("List · {}", s(a, "name")))).collect()));
        l.hint = "Lists to add them to.".into();
        fields.push(l);
    }
    let (method, path) = match current {
        Some(c) => ("PUT", sub_path(&s(c, "id"))),
        None => ("POST", "/api/notify/subscribers".to_string()),
    };
    let mut f = Form::new("sb-form", if current.is_some() { "Edit External Subscriber" } else { "Add External Subscriber" }, method, path, fields);
    f.submit = if current.is_some() { "Save".into() } else { "Add Subscriber".into() };
    f.data = json!({ "lists": lists, "version": v["version"].as_i64().unwrap_or(0) });
    f.shape = |f, b| {
        let chosen: Vec<String> = list(b, "lists").iter().filter_map(|x| x.as_str().map(String::from)).collect();
        let picked: Vec<Value> = list(&f.data, "lists").iter().filter(|a| chosen.contains(&s(a, "id").into_owned())).cloned().collect();
        LISTS.with(|l| *l.borrow_mut() = picked);
        if let Some(o) = b.as_object_mut() {
            o.remove("lists");
        }
        b["version"] = f.data["version"].clone();
    };
    if current.is_none() {
        f.answer = Some(|v| {
            ADDED.with(|a| *a.borrow_mut() = s(v, "id").into_owned());
            Ok("Subscriber added.".into())
        });
        f.saved = Some(|app| {
            let id = ADDED.with(|a| a.borrow().clone());
            for a in LISTS.with(|l| l.borrow_mut().drain(..).collect::<Vec<_>>()) {
                let mut members: Vec<Value> = list(&a, "members").to_vec();
                members.push(json!(id));
                let body = json!({"name": a["name"], "description": a["description"], "kind": a["kind"], "ref": a["ref"], "members": members, "version": a["version"]});
                app.request("PUT", wemanageit::path("/api/notify/audiences/{id}", &[("id", &s(&a, "id"))]), Some(body), "Added to the lists.");
            }
            if !id.is_empty() {
                open(app, &id);
            }
        });
    } else {
        f.done = "Changes saved.".into();
    }
    f
}

/// Add Audience, or edit one (with Move to Trash).
fn audience_form(current: Option<&Value>, extra: &Value) -> Form {
    let v = current.cloned().unwrap_or(Value::Null);
    let r = &v["ref"];
    let named = |k: &str| -> Vec<(String, String)> { list(extra, k).iter().map(|x| (s(x, "id").into_owned(), s(x, "name").into_owned())).collect() };
    let mut kind = F::new("kind", "Kind", Kind::Radio(AUDIENCE_KINDS.iter().map(|(k, l)| (k.to_string(), l.to_string())).collect()));
    let k = s(&v, "kind");
    kind.choose(if k.is_empty() { "list" } else { &k });
    let people: Vec<(String, String)> = list(extra, "people")
        .iter()
        .filter(|p| s(p, "deletedAt").is_empty())
        .map(|p| (s(p, "id").into_owned(), format!("{}{}", s(p, "name"), if s(p, "kind") == "external" { " (External)" } else { "" })))
        .collect();
    let mut members = F::new("members", "Members", Kind::Checks(people));
    let chosen: Vec<String> = list(&v, "members").iter().filter_map(|x| x.as_str().map(String::from)).collect();
    if let Kind::Checks(o) = &members.kind {
        members.picked = o.iter().map(|x| chosen.contains(&x.0)).collect();
    }
    members.hint = "People and external subscribers. Up to 1000.".into();
    members.setting = "list".into();
    let mut groups = vec![(String::new(), "Choose a group".to_string())];
    groups.extend(named("groups"));
    let mut group = F::new("ref.groupId", "Group", Kind::Select(groups));
    group.choose(&s(r, "groupId"));
    group.hint = format!("Everyone in the {} group.", crate::nav::product());
    group.setting = "group".into();
    group.required = true;
    let mut schedules = vec![(String::new(), "Choose a schedule".to_string())];
    schedules.extend(named("schedules"));
    let mut schedule = F::new("ref.scheduleId", "Schedule", Kind::Select(schedules));
    schedule.choose(&s(r, "scheduleId"));
    schedule.hint = "Whoever is on call when an event arrives.".into();
    schedule.setting = "oncall".into();
    schedule.required = true;
    let mut kinds = vec![(String::new(), "Choose a kind".to_string())];
    kinds.extend(list(&extra["catalog"], "kinds").iter().map(|k| (s(k, "name").into_owned(), s(k, "label").into_owned())));
    let mut rkind = F::new("ref.resourceKind", "Resource Kind", Kind::Select(kinds));
    rkind.choose(&s(r, "resourceKind"));
    rkind.setting = "resource".into();
    rkind.required = true;
    let mut rid = F::text("ref.resourceId", "Resource").value(&s(r, "resourceId"));
    rid.hint = "The resource's ID, as on the Access page. Reaches everyone granted on it, directly or through a group.".into();
    rid.setting = "resource".into();
    rid.required = true;
    let fields = vec![
        F::text("name", "Name").value(&s(&v, "name")).required(),
        kind,
        members,
        group,
        schedule,
        rkind,
        rid,
        F::text("description", "Description").value(&s(&v, "description")).hint("Optional."),
    ];
    let (method, path) = match current {
        Some(c) => ("PUT", wemanageit::path("/api/notify/audiences/{id}", &[("id", &s(c, "id"))])),
        None => ("POST", "/api/notify/audiences".to_string()),
    };
    let mut f = Form::new("au-form", if current.is_some() { "Edit Audience" } else { "Add Audience" }, method, path, fields);
    f.submit = "Save".into();
    f.done = if current.is_some() { format!("{} is saved.", s(&v, "name")) } else { "Audience added.".into() };
    f.data = json!({ "version": v["version"].as_i64().unwrap_or(0) });
    f.adjust = |f| {
        let k = f.get("kind").map(|x| x.choice().to_string()).unwrap_or_default();
        for x in f.fields.iter_mut().filter(|x| !x.setting.is_empty()) {
            x.hidden = x.setting != k;
        }
    };
    f.shape = |f, b| {
        let k = s(b, "kind").into_owned();
        let r = b["ref"].clone();
        b["ref"] = match k.as_str() {
            "group" => json!({"groupId": r["groupId"]}),
            "oncall" => json!({"scheduleId": r["scheduleId"]}),
            "resource" => json!({"resourceKind": r["resourceKind"], "resourceId": s(&r, "resourceId").trim()}),
            _ => json!({}),
        };
        if k != "list" {
            b["members"] = json!([]);
        }
        b["version"] = f.data["version"].clone();
    };
    (f.adjust)(&mut f);
    f
}

// ---- Clicks ---------------------------------------------------------------------------

fn data(app: &crate::App) -> Option<(Vec<Value>, Value)> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some((people(p), p.chart.clone().unwrap_or(Value::Null))) } else { None }).flatten()
}

/// Opens a subscriber, or goes back to the list ("").
fn open(app: &crate::App, id: &str) {
    let back = STATE.with(|x| {
        let mut x = x.borrow_mut();
        x.open = id.to_string();
        x.tab
    });
    let tab = if id.is_empty() { back } else { 0 };
    if let Some(ui) = app.ui.upgrade() {
        slint::ComponentHandle::global::<crate::AppState>(&ui).set_list_tab(tab);
    }
    app.ops_tab(tab);
}

pub fn header(app: &crate::App, id: &str) -> bool {
    let Some((all, mut extra)) = data(app) else { return false };
    extra["people"] = json!(all);
    let sub = extra["subscriber"].clone();
    let name = s(&sub, "name").into_owned();
    match id {
        "sb-add" => app.open_form(subscriber_form(None, &extra)),
        "au-add" => app.open_form(audience_form(None, &extra)),
        "sb-edit" => app.open_form(subscriber_form(Some(&sub), &extra)),
        "sb-restore" => app.request("POST", format!("{}/restore", sub_path(&s(&sub, "id"))), None, &format!("{name} is restored.")),
        "sb-user" => app.open_browser("/#Users"),
        "sb-trash" => {
            let mut f = Form::new("sb-trash", "Move to Trash?", "DELETE", sub_path(&s(&sub, "id")), vec![]);
            f.intro = format!("{name} gets no notifications while in Trash. Restore brings them back with their contact methods and preferences.");
            f.submit = "Move to Trash".into();
            f.danger = true;
            f.done = format!("{name} is in Trash. They get nothing until restored.");
            app.open_form(f);
        }
        _ => return false,
    }
    true
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, item: i32) {
    let Some((all, mut extra)) = data(app) else { return };
    extra["people"] = json!(all.clone());
    let i = row.max(0) as usize;
    let sub = extra["subscriber"].clone();
    let base = format!("{}/contact-methods", sub_path(&s(&sub, "id")));
    match (sid, id) {
        ("sb-list", "link") => {
            if let Some(x) = shown_people(&all, &extra).get(i) {
                open(app, &s(x, "id"));
            }
        }
        ("sb-list", "cell-button") => {
            if let Some(x) = shown_people(&all, &extra).get(i) {
                app.request("POST", format!("{}/restore", sub_path(&s(x, "id"))), None, &format!("{} is restored.", s(x, "name")));
            }
        }
        ("au-list", "link") => {
            let Some(a) = shown_audiences(&extra).get(i).cloned() else { return };
            if item == 0 {
                let mut f = audience_form(Some(&a), &extra);
                // Move to Trash beside Save, as the web's dialog.
                f.buttons = vec![("au-trash", "Move to Trash".into())];
                app.open_form(f);
            } else if let Some(r) = used_by(&s(&a, "id"), list(&extra, "routes")).first() {
                app.open_browser(&format!("/#Routes?route={}", s(r, "id")));
            }
        }
        ("au-list", "cell-button") => {
            if let Some(a) = shown_audiences(&extra).get(i) {
                let path = wemanageit::path("/api/notify/audiences/{id}/restore", &[("id", &s(a, "id"))]);
                app.request("POST", path, None, &format!("{} is restored.", s(a, "name")));
            }
        }
        ("sb-methods", "sb-method-add") => app.open_form(super::contacts::add_form(&base)),
        ("sb-methods", "cell-button") => {
            let Some(c) = list(&extra, "methods").get(i).cloned() else { return };
            let off = list(&extra, "unsubscribes").iter().find(|u| s(u, "contactMethodId") == s(&c, "id")).map(|u| s(u, "at").into_owned());
            if let Some(at) = off {
                let path = wemanageit::path("/api/notify/subscribers/{id}/unsubscribes/{m}/undo", &[("id", &s(&sub, "id")), ("m", &s(&c, "id"))]);
                let mut f = Form::new("sb-resub", "Resubscribe?", "POST", path, vec![]);
                f.intro = format!("{} unsubscribed {} themselves on {}. Send to it again?", s(&sub, "name"), s(&c, "label"), short_date(&at, false));
                f.submit = "Resubscribe".into();
                f.done = format!("{} gets notifications again.", s(&c, "label"));
                app.open_form(f);
            } else {
                super::contacts::test(app, &base, &c);
            }
        }
        // Removing a contact method is a delete: in the browser.
        ("sb-methods", "cell-button2") => app.open_browser(&format!("/#Subscribers?subscriber={}", s(&sub, "id"))),
        ("sb-prefs", "sb-prefs-save") => {
            super::mynotify::set_who(&s(&sub, "id"));
            let Some(v) = super::mynotify::draft() else { return };
            super::mynotify::forget(&s(&sub, "id"));
            app.request("PUT", format!("{}/preferences", sub_path(&s(&sub, "id"))), Some(v), "Changes saved.");
        }
        ("sb-prefs", "aside") => {
            super::mynotify::set_who(&s(&sub, "id"));
            app.open_form(super::mynotify::quiet_form());
        }
        ("sb-prefs", _) => {
            super::mynotify::set_who(&s(&sub, "id"));
            super::mynotify::grid_act(app, id, row, item, false);
        }
        ("sb-deliveries", "link") => {
            let Some(d) = list(&extra, "deliveries").get(i) else { return };
            let event = n(d, "eventId").to_string();
            if let Some(idx) = super::catalog::index_of("notify-events") {
                app.choose_catalog(idx as i32);
                super::eventspage::demo_open(&event);
                app.ops_tab(2);
            }
        }
        _ => {}
    }
}

/// The form's second button: Move to Trash on an audience.
pub fn form_extra(app: &crate::App, id: &str) -> bool {
    if id != "au-trash" {
        return false;
    }
    let path = app.form.borrow().as_ref().map(|f| f.path.clone()).unwrap_or_default();
    app.close_form();
    app.request("DELETE", path, None, "The audience is in Trash.");
    true
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    STATE.with(|x| {
        let mut x = x.borrow_mut();
        match (sid, id) {
            ("sb-filter", "row-1") => x.kind = i.clamp(0, 2) as usize,
            ("sb-filter", "row-2") => x.trash = i == 1,
            ("au-filter", "row-1") => x.a_kind = i.clamp(0, 4) as usize,
            ("au-filter", "row-2") => x.a_trash = i == 1,
            _ => {}
        }
    });
    // The Trash is read when it is chosen.
    if id == "row-2" {
        app.ops_tab(state().tab);
    } else {
        app.render();
    }
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    match (sid, row) {
        ("sb-filter", 0) => STATE.with(|x| x.borrow_mut().text = text.to_string()),
        ("au-filter", 0) => STATE.with(|x| x.borrow_mut().a_text = text.to_string()),
        _ => return,
    }
    app.render();
}

/// The Subscribers crumb on a subscriber's page goes back to the list.
pub fn crumb(app: &crate::App, i: i32) -> bool {
    let owner = app.ui.upgrade().map(|ui| slint::ComponentHandle::global::<crate::AppState>(&ui).get_kube_owner().to_string()).unwrap_or_default();
    if owner != "subscribers" || state().open.is_empty() || i != 0 {
        return false;
    }
    open(app, "");
    true
}

pub fn reset() {
    STATE.with(|x| *x.borrow_mut() = State::default());
}

// ---- The page -------------------------------------------------------------------------

fn cells(_v: &Value, _now: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _now: i64) -> Side {
    Side::default()
}

/// The web harness's subscribers.
fn demo_people() -> Vec<Value> {
    let ago = |x: i64| super::oncall::stamp(super::now() - x);
    vec![
        json!({"id": "sb1", "kind": "user", "userId": "u2", "name": "kim", "reference": "kim@example.com", "locale": "en-GB", "timezone": "Europe/London", "version": 2, "createdAt": ago(86400 * 60), "updatedAt": ago(86400 * 4), "deletedAt": null}),
        json!({"id": "sb2", "kind": "external", "name": "Facilities desk", "reference": "facilities@example.com", "locale": "en-GB", "timezone": "Europe/London", "version": 1, "createdAt": ago(86400 * 20), "updatedAt": ago(86400 * 20), "deletedAt": null}),
    ]
}

pub fn demo_extra() -> Value {
    let ago = |x: i64| super::oncall::stamp(super::now() - x);
    let mut out = json!({
        "admin": true,
        "summaries": {
            "sb1": {"contacts": ["email", "push"], "unsubscribed": 0, "quietHours": "22:00–07:00 weekdays", "mutedUntil": null, "audiences": ["On call: Infrastructure", "Platform team"], "reachable": true},
            "sb2": {"contacts": ["email"], "unsubscribed": 1, "quietHours": "", "mutedUntil": null, "audiences": [], "reachable": true}
        },
        "audiences": [
            {"id": "au1", "name": "On call: Infrastructure", "description": "Whoever holds the Infrastructure rotation", "kind": "oncall", "ref": {"scheduleId": "s1"}, "members": [], "reaches": 1, "follows": "Infrastructure", "version": 1, "deletedAt": null},
            {"id": "au2", "name": "Platform team", "description": "Everyone in the Platform group", "kind": "group", "ref": {"groupId": "grp1"}, "members": [], "reaches": 2, "follows": "Platform", "version": 1, "deletedAt": null}
        ],
        "routes": [{"id": "rt1", "name": "Critical to on-call", "deletedAt": null, "steps": [{"kind": "send", "audiences": ["au1"]}]}]
    });
    let open = state().open;
    if open.is_empty() {
        return out;
    }
    out["subscriber"] = demo_people().into_iter().find(|x| s(x, "id") == open).unwrap_or_else(|| demo_people()[1].clone());
    out["methods"] = if open == "sb1" {
        json!([{"label": "Work email", "kind": "email", "verified": true}, {"label": "Phone", "kind": "ntfy", "verified": true}])
    } else {
        json!([
        {"id": "cm1", "kind": "email", "label": "Desk email", "hint": "f•••••••s@example.com", "verified": true, "lastSentAt": ago(7200)},
        {"id": "cm2", "kind": "sms", "label": "Desk phone", "hint": "+44 •••• ••12", "verified": false, "lastSentAt": null}
        ])
    };
    out["unsubscribes"] = json!([]);
    out["preferences"] = json!({
        "default": {"eventType": "", "minLevel": "warning", "formats": ["email"], "digest": "off"},
        "types": [{"eventType": "server_unreachable", "minLevel": "critical", "formats": ["email", "sms"], "digest": ""}],
        "quietHours": null, "mutedUntil": null
    });
    out["deliveries"] = json!([
        {"id": 910, "createdAt": ago(1300), "eventId": 5108, "title": "media-02 is offline", "target": "Desk email", "targetKind": "email", "state": "sent", "lastError": ""}
    ]);
    out
}

/// The demo opens a subscriber (`subscribers~<id>:<tab>`).
pub fn demo_open(id: &str) {
    STATE.with(|x| x.borrow_mut().open = id.to_string());
}

pub static SUBSCRIBERS: Spec = Spec {
    slug: "subscribers",
    crumb: "Notifications › Subscribers",
    title: "Subscribers",
    description: "People and outside contacts who receive notifications, with their audiences.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/notify/subscribers",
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
        empty: "No subscribers yet.",
        body: None,
        chart: None,
        demo: || json!([demo_people()]),
    }],
    web: "/#Subscribers",
    live: "api:/notify/subscribers",
    hint: "A name opens the subscriber · removing a contact method is in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn says_subscribers_as_the_web() {
        let now = super::super::now();
        let p = &demo_people()[1];
        let x = demo_extra();
        let sum = &x["summaries"]["sb2"];
        assert_eq!(contacts_text(p, sum), "Email (1 unsubscribed)");
        assert_eq!(subscriber_state(p, sum, now).0, "Receiving");
        assert_eq!(subscriber_kind(p), "External");
        assert_eq!(follows_text(&json!({"kind": "list"})), "Hand-made");
        assert_eq!(reaches_text(&json!({"kind": "oncall", "reaches": 1})), "1 now");
        assert_eq!(used_by("au1", list(&x, "routes")).len(), 1);
        assert_eq!(delivery_state("exhausted").0, "Given Up");
    }

    #[test]
    fn audience_ref_keeps_only_its_kind() {
        let f = audience_form(None, &json!({}));
        let mut b = json!({"name": "Ops", "kind": "group", "ref": {"groupId": "g1", "scheduleId": "s1"}, "members": ["x"]});
        (f.shape)(&f, &mut b);
        assert_eq!(b["ref"], json!({"groupId": "g1"}));
        assert_eq!(b["members"], json!([]));
    }
}
