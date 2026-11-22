//! Status: status pages, the incidents posted on them and maintenance
//! windows, each drawn as the web's page (panels). New Incident, an
//! incident's view (Post an Update, Edit Details) and the maintenance
//! window editor are native; page design and deleting stay in the browser.

use serde_json::{json, Value};
use wemanageit::{path, Client};
use wmi_desktop_core::ops::{StatusIncident, StatusPage};

use super::{button, now, Ops};
use crate::forms::{Field, Form, Kind};
use crate::kube::{one, row as krow, sec, t, table as ktable, Cx};
use crate::{App, AppState, TableColumn, TableRow};

pub const TABS: [&str; 3] = ["Status Pages", "Incidents", "Maintenance"];

const STATES: [(&str, &str); 4] = [("investigating", "Investigating"), ("identified", "Identified"), ("monitoring", "Monitoring"), ("resolved", "Resolved")];

/// The web's incident styles: (style, label, tone).
const STYLES: [(&str, &str, i32); 6] =
    [("warning", "Warning", 2), ("danger", "Danger", 3), ("info", "Information", 4), ("primary", "Primary", 4), ("light", "Light", 4), ("dark", "Dark", 4)];

const MARKDOWN: &str = "Markdown: **bold**, *italic*, `code`, links and lists. Visitors of the chosen pages see it.";

pub enum Page {
    Pages(Vec<StatusPage>),
    /// Incidents, the pages and the monitors (id and name).
    Incidents(Vec<StatusIncident>, Vec<StatusPage>, Vec<Value>),
    /// Windows as Core sends them (the editor keeps every field), and the
    /// monitors.
    Maintenance(Vec<Value>, Vec<Value>),
}

impl Page {
    pub fn len(&self) -> usize {
        match self {
            Page::Pages(l) => l.len(),
            Page::Incidents(l, ..) => l.len(),
            Page::Maintenance(l, _) => l.len(),
        }
    }
}

pub fn hint(_tab: i32) -> &'static str {
    ""
}

pub fn empty(tab: i32) -> &'static str {
    match tab {
        1 => "No Incidents",
        2 => "No Maintenance Windows",
        _ => "No Status Pages Yet",
    }
}

/// The web app's page for a tab.
pub fn web(tab: i32) -> &'static str {
    match tab {
        1 => "/#Status%20page%20incidents",
        2 => "/#Maintenance",
        _ => "/#Status%20pages",
    }
}

pub fn table(_tab: i32) -> slint::ModelRc<TableColumn> {
    slint::ModelRc::default()
}

/// The header button, as the web's.
fn actions(s: &AppState, tab: i32) -> Vec<crate::ActionItem> {
    let operator = super::is_operator(s);
    match tab {
        1 if operator => vec![button("status-new", "+  New Incident", true)],
        2 if operator => vec![button("status-new-2", "New Window", true)],
        0 if super::is_admin(s) => vec![button("status-new-0", "+  New Status Page", true)],
        _ => vec![],
    }
}

pub fn setup(s: &AppState, tab: i32) {
    crate::panels::frame(s);
    super::header(s, actions(s, tab));
}

pub async fn fetch(client: &Client, tab: i32) -> wemanageit::Result<Page> {
    let monitors = || async { super::list::<Value>(client, "/api/uptime/monitors", &[]).await.unwrap_or_default() };
    Ok(match tab {
        1 => Page::Incidents(
            super::list(client, "/api/uptime/incidents", &[("days", "90")]).await?,
            super::list(client, "/api/uptime/pages", &[]).await.unwrap_or_default(),
            monitors().await,
        ),
        2 => Page::Maintenance(super::list(client, "/api/uptime/maintenance", &[]).await?, monitors().await),
        _ => Page::Pages(super::list(client, "/api/uptime/pages", &[]).await?),
    })
}

/// A status page incident's state: its word and the web's tone.
pub fn state(st: &str) -> (String, i32) {
    let word = STATES.iter().find(|x| x.0 == st).map(|x| x.1.to_string()).unwrap_or_else(|| crate::rows::title_case(crate::rows::or_dash(st)));
    (word, if st == "resolved" { 1 } else { 2 })
}

fn style(st: &str) -> (&'static str, i32) {
    STYLES.iter().find(|x| x.0 == st).map(|x| (x.1, x.2)).unwrap_or((STYLES[0].1, STYLES[0].2))
}

fn s<'a>(v: &'a Value, k: &str) -> &'a str {
    v[k].as_str().unwrap_or("")
}

fn ints(v: &Value, k: &str) -> Vec<i64> {
    v[k].as_array().map(|a| a.iter().filter_map(Value::as_i64).collect()).unwrap_or_default()
}

/// When a window is on, in words: the web's describeSchedule.
pub fn describe(w: &Value) -> String {
    const DAYS: [&str; 7] = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
    let time = format!("{}–{}", s(w, "startTime"), s(w, "endTime"));
    match s(w, "strategy") {
        "manual" => if w["active"].as_bool() == Some(true) { "On until turned off" } else { "Off" }.into(),
        "single" => {
            if s(w, "starts").is_empty() || s(w, "ends").is_empty() {
                "—".into()
            } else {
                format!("{} to {}", crate::rows::short_time(s(w, "starts")), crate::rows::short_time(s(w, "ends")))
            }
        }
        "recurring-weekday" => {
            let days: Vec<&str> = ints(w, "weekdays").iter().filter_map(|d| DAYS.get(*d as usize).copied()).collect();
            format!("{}, {time}", days.join(", "))
        }
        "recurring-day-of-month" => {
            let days: Vec<String> = ints(w, "daysOfMonth").iter().map(|d| if *d == -1 { "last".into() } else { d.to_string() }).collect();
            format!("Day {} of each month, {time}", days.join(", "))
        }
        "recurring-interval" => format!("Every {} days, {time}", w["intervalDays"].as_i64().unwrap_or(0)),
        "cron" => format!("{}, for {} minutes", s(w, "cron"), w["durationMinutes"].as_i64().unwrap_or(0)),
        other => other.to_string(),
    }
}

/// Names for ids ("Deleted" for one that is gone), joined.
fn names(ids: &[String], all: &[(String, String)]) -> String {
    ids.iter().map(|id| all.iter().find(|x| &x.0 == id).map(|x| x.1.as_str()).unwrap_or("Deleted")).collect::<Vec<_>>().join(", ")
}

fn page_names(pages: &[StatusPage]) -> Vec<(String, String)> {
    pages.iter().map(|p| (p.id.clone(), p.title.clone())).collect()
}

fn monitor_names(monitors: &[Value]) -> Vec<(String, String)> {
    monitors.iter().map(|m| (s(m, "id").to_string(), s(m, "name").to_string())).collect()
}

/// "On Home Services · Affects Jellyfin", as the web's incident scope.
fn scope(x: &StatusIncident, pages: &[StatusPage], monitors: &[Value]) -> String {
    let mut out = if x.page_ids.is_empty() { "On no status page".to_string() } else { format!("On {}", names(&x.page_ids, &page_names(pages))) };
    if !x.monitor_ids.is_empty() {
        out += &format!(" · Affects {}", names(&x.monitor_ids, &monitor_names(monitors)));
    }
    out
}

fn ago(at: &str, n: i64) -> String {
    crate::infra::ago(at, n)
}

/// The panels for the loaded page.
pub fn rows(s_: &AppState, p: &Page, _keep: &dyn Fn(String) -> bool, _visible: &mut Vec<usize>, _table: &mut Vec<TableRow>) {
    let n = now();
    match p {
        Page::Pages(list) => draw_pages(s_, list, n),
        Page::Incidents(list, pages, monitors) => draw_incidents(s_, list, pages, monitors, n),
        Page::Maintenance(list, _) => draw_windows(s_, list, n),
    }
}

fn empty_panel(id: &str, title: &str, note: &str, button: Option<crate::KAct>) -> crate::KSec {
    let mut e = sec(id, 14, title);
    e.note = note.into();
    if let Some(b) = button {
        e.buttons = super::model(vec![b]);
    }
    e
}

fn draw_pages(st: &AppState, list: &[StatusPage], n: i64) {
    let meta = format!("{} pages · {} published", list.len(), list.iter().filter(|p| p.published).count());
    let body = if list.is_empty() {
        empty_panel(
            "sp-empty",
            "No Status Pages Yet",
            "Tell your users how your services are doing: a public page of monitors in groups, with incidents, your logo and your own styles.",
            super::is_admin(st).then(|| crate::kube::plus(crate::kube::act("status-new-0", "New Status Page", true))),
        )
    } else {
        let rows = list
            .iter()
            .map(|p| {
                let title = if p.title.is_empty() { &p.name } else { &p.title };
                let name = if p.name != *title { p.name.clone() } else { String::new() };
                let mut address = t(format!("/status/{}", p.slug)).mono();
                if p.published {
                    address.button = "Open ↗".into();
                }
                krow(vec![
                    t(title.as_str()).link().sub(name),
                    address,
                    if p.published { t("Published").tone(1) } else { t("Draft").tone(4) },
                    t(p.monitor_count.to_string()),
                    t(ago(&p.updated_at, n)),
                ])
            })
            .collect();
        ktable(sec("sp-pages", 0, "All Status Pages"), &["Page", "Address", "State", "Monitors", "Updated"], &[2.4, 3.2, 2.2, 0.9, 1.4], rows)
    };
    crate::panels::show(st, "status-pages", &meta, actions(st, 0), vec![one(body)]);
}

fn incident_row(x: &StatusIncident, pages: &[StatusPage], monitors: &[Value], n: i64) -> crate::KRow {
    let (word, tone) = state(&x.state);
    let mut since = format!("started {}", ago(&x.started_at, n));
    if let Some(r) = x.resolved_at.as_deref().filter(|r| !r.is_empty()) {
        since += &format!(" · resolved {}", ago(r, n));
    }
    let latest = x
        .updates
        .first()
        .map(|u| format!("{} — {}{}", u.body, ago(&u.at, n), if u.author.is_empty() { String::new() } else { format!(" by {}", u.author) }))
        .unwrap_or_default();
    let (label, stone) = style(&x.style);
    let tag = match stone {
        2 => 6,
        3 => 7,
        _ => 5,
    };
    let mut cells = vec![t(x.title.as_str()).link(), t(word).tone(tone).sub(since), t(""), t(scope(x, pages, monitors)).sub(latest), t(label).tone(tag)];
    if x.pinned && x.state != "resolved" {
        cells.push(t("Pinned").tone(5));
    }
    krow(cells)
}

fn draw_incidents(st: &AppState, list: &[StatusIncident], pages: &[StatusPage], monitors: &[Value], n: i64) {
    let open: Vec<&StatusIncident> = list.iter().filter(|x| x.state != "resolved").collect();
    let resolved: Vec<&StatusIncident> = list.iter().filter(|x| x.state == "resolved").collect();
    let meta = format!("{} open · {} resolved in the last 90 days", open.len(), resolved.len());
    let new = super::is_operator(st).then(|| crate::kube::plus(crate::kube::act("status-new", "New Incident", true)));
    if list.is_empty() {
        let e = empty_panel(
            "si-empty",
            "No Incidents",
            "When something goes wrong, tell the visitors of your status pages what is happening and keep them updated until it is resolved.",
            new,
        );
        crate::panels::show(st, "status-incidents", &meta, actions(st, 1), vec![one(e)]);
        return;
    }
    let mut a = sec("si-open", 2, "Open");
    a.meta = open.len().to_string().into();
    if open.is_empty() {
        a.note = "No open incidents".into();
        a.note_tone = 1;
    }
    a.rows = super::model(open.iter().map(|x| incident_row(x, pages, monitors, n)).collect());
    let mut bands = vec![one(a)];
    if !resolved.is_empty() {
        let mut b = sec("si-resolved", 2, "Resolved");
        b.meta = "Last 90 days".into();
        b.rows = super::model(resolved.iter().map(|x| incident_row(x, pages, monitors, n)).collect());
        bands.push(one(b));
    }
    crate::panels::show(st, "status-incidents", &meta, actions(st, 1), bands);
}

fn draw_windows(st: &AppState, list: &[Value], n: i64) {
    let meta = "Monitors in a window record maintenance instead of checking, and notify nobody";
    let operator = super::is_operator(st);
    let body = if list.is_empty() {
        empty_panel(
            "mw-empty",
            "No Maintenance Windows",
            "Plan upgrades so they do not count as outages: once, every week, every month, every few days, on a cron schedule, or until you turn it off.",
            operator.then(|| crate::kube::act("status-new-2", "New Window", true)),
        )
    } else {
        let rows = list
            .iter()
            .map(|w| {
                let on = w["on"].as_bool() == Some(true);
                let active = w["active"].as_bool() == Some(true);
                let state = if on {
                    t("On now").tone(4)
                } else if s(w, "strategy") != "manual" && !active {
                    t("Turned off").tone(4)
                } else if !s(w, "from").is_empty() {
                    t(format!("next {}", ago(s(w, "from"), n)))
                } else {
                    t("No upcoming time").sub("")
                };
                let mut title = t(s(w, "title"));
                if operator {
                    title = title.link();
                }
                let cells = vec![
                    title.sub(s(w, "description")),
                    t(describe(w)).sub(s(w, "timezone")),
                    state,
                    t(w["monitorIds"].as_array().map(|a| a.len()).unwrap_or(0).to_string()),
                ];
                if operator {
                    crate::kube::menu_row(
                        cells,
                        &[("Edit", false, false), (if active { "Turn Off" } else { "Turn On" }, false, false), ("Delete", true, false)],
                    )
                } else {
                    krow(cells)
                }
            })
            .collect();
        ktable(sec("mw-windows", 0, "Windows"), &["Window", "When", "State", "Monitors"], &[2.6, 4.4, 1.8, 0.8], rows)
    };
    crate::panels::show(st, "status-maint", meta, actions(st, 2), vec![one(body)]);
}

// ---- Forms ----

/// The monitor picker: a filter box over the monitors' check boxes. The
/// chosen ids live in the form's data, so filtering keeps them.
fn monitor_fields(label: &str, monitors: &[Value], chosen: &[String]) -> (Vec<Field>, Value) {
    // The legend over the filter box, the boxes under it, as the web's.
    let mut q = Field::text("", label).placeholder("Filter monitors");
    q.group = "mon-filter";
    let mut pick = Field::new("monitorIds", "", Kind::Checks(vec![]));
    pick.item = 11;
    pick.group = "monitors";
    let data = json!({
        "monitors": monitors.iter().map(|m| json!({"id": s(m, "id"), "name": s(m, "name"), "target": m["target"].clone()})).collect::<Vec<_>>(),
        "chosen": chosen,
        "label": label,
    });
    (vec![q, pick], data)
}

/// Rebuilds the monitor check boxes for the filter, keeping what is chosen.
fn monitors_adjust(f: &mut Form) {
    let chosen = chosen_monitors(f);
    f.data["chosen"] = json!(chosen);
    let q = f.fields.iter().find(|x| x.group == "mon-filter").map(|x| x.value.trim().to_lowercase()).unwrap_or_default();
    let all = f.data["monitors"].as_array().cloned().unwrap_or_default();
    let shown: Vec<(String, String)> = all
        .iter()
        .filter(|m| q.is_empty() || s(m, "name").to_lowercase().contains(&q) || m["target"].to_string().to_lowercase().contains(&q))
        .map(|m| (s(m, "id").to_string(), s(m, "name").to_string()))
        .collect();
    let label = s(&f.data, "label").to_string();
    if let Some(p) = f.fields.iter_mut().find(|x| x.group == "monitors") {
        p.picked = shown.iter().map(|x| chosen.contains(&x.0)).collect();
        p.kind = Kind::Checks(shown.clone());
        p.hint = if shown.is_empty() { "No monitor matches.".into() } else { String::new() };
    }
    if let Some(q) = f.fields.iter_mut().find(|x| x.group == "mon-filter") {
        q.label = format!("{label} ({} chosen{})", chosen.len(), if label == "Monitors" { "; a group includes its members" } else { "" });
    }
}

/// The ids chosen: those kept in data, with the shown boxes' state on top.
fn chosen_monitors(f: &Form) -> Vec<String> {
    let mut chosen: Vec<String> = f.data["chosen"].as_array().map(|a| a.iter().filter_map(|x| x.as_str().map(String::from)).collect()).unwrap_or_default();
    if let Some(p) = f.fields.iter().find(|x| x.group == "monitors") {
        if let Kind::Checks(o) = &p.kind {
            for ((id, _), on) in o.iter().zip(&p.picked) {
                let has = chosen.contains(id);
                if *on && !has {
                    chosen.push(id.clone());
                } else if !*on && has {
                    chosen.retain(|x| x != id);
                }
            }
        }
    }
    chosen
}

fn style_field(chosen: &str) -> Field {
    let mut f = Field::new("style", "Style", Kind::Select(STYLES.iter().map(|x| (x.0.to_string(), x.1.to_string())).collect()))
        .hint("How the banner looks on the status page.")
        .half();
    f.choose(chosen);
    f
}

fn state_field(chosen: &str) -> Field {
    let mut f = Field::new("state", "State", Kind::Select(STATES.iter().map(|x| (x.0.to_string(), x.1.to_string())).collect())).half();
    f.choose(chosen);
    f
}

fn pin_field(on: bool) -> Field {
    let mut f = Field::new("pinned", "Pin to the top of its pages while open", Kind::Check);
    f.on = on;
    f
}

fn pages_field(pages: &[StatusPage], chosen: &[String]) -> Field {
    if pages.is_empty() {
        let mut f = Field::new("", "Status pages", Kind::Note);
        f.hint = "No status pages yet; the incident is kept here until one shows it.".into();
        return f;
    }
    let options: Vec<(String, String)> =
        pages.iter().map(|p| (p.id.clone(), if p.published { p.title.clone() } else { format!("{} (draft)", p.title) })).collect();
    let mut f = Field::new("pageIds", &format!("Status pages ({} chosen)", chosen.len()), Kind::Checks(options.clone()));
    f.picked = options.iter().map(|o| chosen.contains(&o.0)).collect();
    f.group = "pages";
    f.item = 11;
    f
}

/// Counts the chosen pages in their legend as the boxes change.
fn pages_adjust(f: &mut Form) {
    if let Some(p) = f.fields.iter_mut().find(|x| x.group == "pages") {
        p.label = format!("Status pages ({} chosen)", p.picked.iter().filter(|x| **x).count());
    }
}

fn new_incident_adjust(f: &mut Form) {
    pages_adjust(f);
    monitors_adjust(f);
}

fn new_incident_shape(f: &Form, b: &mut Value) {
    b["monitorIds"] = json!(chosen_monitors(f));
    if b.get("pageIds").is_none() {
        b["pageIds"] = json!([]);
    }
    b["version"] = json!(0);
}

/// The web's New Incident.
pub fn new_incident_form(pages: &[StatusPage], monitors: &[Value]) -> Form {
    let (mon, data) = monitor_fields("Affected monitors", monitors, &[]);
    let mut body = Field::new("body", "What is happening", Kind::Multi).hint(MARKDOWN).placeholder("We are looking into failed payments.").required();
    body.rows = 4;
    let mut fields = vec![
        Field::text("title", "Title").placeholder("Checkout is failing for some customers").required().half(),
        style_field("warning"),
        state_field("investigating"),
        body,
        pin_field(true),
        pages_field(pages, &[]),
    ];
    fields.extend(mon);
    let mut f = Form::new("status-new", "New Incident", "POST", "/api/uptime/incidents", fields);
    f.editing = false;
    f.wide = true;
    f.submit = "Post Incident".into();
    f.data = data;
    f.adjust = new_incident_adjust;
    f.shape = new_incident_shape;
    f.done = "Incident posted.".into();
    (f.adjust)(&mut f);
    f
}

/// An incident's view, as the web's: its state, scope and Post an Update,
/// the timeline, then Edit Details. Delete Incident is in the browser.
pub fn incident_form(x: &StatusIncident, pages: &[StatusPage], monitors: &[Value]) -> Form {
    let n = now();
    let (word, tone) = state(&x.state);
    let (label, _) = style(&x.style);
    let mut since = format!("Started {}", ago(&x.started_at, n));
    if let Some(r) = x.resolved_at.as_deref().filter(|r| !r.is_empty()) {
        since += &format!(" · resolved {}", ago(r, n));
    }
    let badge = |t: i32| match t {
        1 => 11,
        2 => 12,
        3 => 13,
        _ => 10,
    };
    let mut fields = vec![Field::line("", &[(&word, badge(tone)), (label, 10), (&since, 4)]), Field::line("", &[(&scope(x, pages, monitors), 4)])];
    let heading = |text: &str| {
        let mut h = Field::new("", text, Kind::Note);
        h.item = 2;
        h
    };
    fields.push(heading("Post an Update"));
    fields.push(state_field(&x.state));
    let mut body = Field::new("body", "Update", Kind::Multi).hint(MARKDOWN).placeholder("What changed since the last update?");
    body.rows = 3;
    fields.push(body);
    let mut post = Field::new("", "", Kind::Note);
    post.button = "Post Update".into();
    post.group = "post";
    post.pressed = -2;
    fields.push(post);
    fields.push(heading("Timeline"));
    if x.updates.is_empty() {
        fields.push(Field::line("", &[("No updates.", 4)]));
    }
    for u in &x.updates {
        let (w, t) = state(&u.state);
        let when = format!("{}{}", ago(&u.at, n), if u.author.is_empty() { String::new() } else { format!(" · {}", u.author) });
        fields.push(Field::line("", &[(&w, badge(t)), (&when, 4)]));
        fields.push(Field::line("", &[(&u.body, 0)]));
    }
    let mut details = Field::line("", &[("Edit Details", 24)]);
    details.group = "details-toggle";
    details.button = "toggle".into();
    fields.push(details);
    let mut title = Field::text("title", "Title").required().half();
    title.value = x.title.clone();
    title.group = "details";
    fields.push(title);
    let mut st = style_field(&x.style);
    st.group = "details";
    fields.push(st);
    let mut pin = pin_field(x.pinned);
    pin.group = "details";
    fields.push(pin);
    let mut pg = pages_field(pages, &x.page_ids);
    pg.group = if pg.group == "pages" { "pages" } else { "details" };
    fields.push(pg);
    let (mon, data) = monitor_fields("Affected monitors", monitors, &x.monitor_ids);
    fields.extend(mon);
    let mut end = Field::new("", "", Kind::Note);
    end.button = "Delete Incident".into();
    end.button2 = "Save Details".into();
    end.group = "details-end";
    fields.push(end);
    let mut f = Form::new("status-incident", &x.title, "PUT", path("/api/uptime/incidents/{id}", &[("id", &x.id)]), fields);
    f.wide = true;
    f.submit = String::new();
    f.cancel = String::new();
    f.base = json!({
        "title": x.title, "style": x.style, "state": x.state, "pinned": x.pinned,
        "pageIds": x.page_ids, "monitorIds": x.monitor_ids, "body": "", "version": x.version,
    });
    f.data = data;
    f.data["open"] = json!(false);
    f.adjust = incident_adjust;
    f.act = Some(incident_act);
    (f.adjust)(&mut f);
    f
}

/// Edit Details opens and closes, as the web's disclosure.
fn incident_adjust(f: &mut Form) {
    pages_adjust(f);
    monitors_adjust(f);
    let open = f.data["open"].as_bool() == Some(true);
    for x in f.fields.iter_mut() {
        match x.group {
            "details" | "pages" | "monitors" | "mon-filter" | "details-end" => x.hidden = !open,
            "details-toggle" => x.table_tones = vec![if open { 25 } else { 24 }],
            _ => {}
        }
    }
    // The update is needed unless the state changes, as the web's.
    let saved = s(&f.base, "state").to_string();
    let chosen = f.get("state").map(|x| x.choice().to_string()).unwrap_or_default();
    if let Some(b) = f.field("body") {
        b.required = chosen == saved;
        b.placeholder =
            if chosen == "resolved" { "Payments work again; we are watching closely.".into() } else { "What changed since the last update?".into() };
    }
}

fn incident_act(app: &App, i: usize, which: usize) {
    let group = app.form.borrow().as_ref().and_then(|f| f.fields.get(i).map(|x| x.group)).unwrap_or("");
    match (group, which) {
        ("details-toggle", _) => {
            if let Some(f) = app.form.borrow_mut().as_mut() {
                let open = f.data["open"].as_bool() == Some(true);
                f.data["open"] = json!(!open);
                (f.adjust)(f);
            }
            app.form_paint(true);
        }
        ("post", _) => incident_put(app, false),
        ("details-end", 1) => incident_put(app, true),
        ("details-end", _) => {
            // Deleting an incident and its timeline is permanent: the browser does it.
            app.close_form();
            app.open_browser(web(1));
        }
        _ => {}
    }
}

/// Posts an update (the state and words) or saves the details, each on
/// the incident as read, as the web's.
fn incident_put(app: &App, details: bool) {
    let request = {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        let mut b = f.base.clone();
        if details {
            let title = f.get("title").map(|x| x.value.trim().to_string()).unwrap_or_default();
            if title.is_empty() {
                f.error = "Title is required.".into();
                None
            } else {
                b["title"] = json!(title);
                b["style"] = json!(f.get("style").map(|x| x.choice().to_string()).unwrap_or_default());
                b["pinned"] = json!(f.get("pinned").map(|x| x.on).unwrap_or(false));
                if let Some(p) = f.fields.iter().find(|x| x.group == "pages") {
                    if let Kind::Checks(o) = &p.kind {
                        b["pageIds"] = json!(o.iter().zip(&p.picked).filter(|(_, on)| **on).map(|(x, _)| x.0.clone()).collect::<Vec<_>>());
                    }
                }
                b["monitorIds"] = json!(chosen_monitors(f));
                Some((f.path.clone(), b, "Details saved."))
            }
        } else {
            let state = f.get("state").map(|x| x.choice().to_string()).unwrap_or_default();
            let body = f.get("body").map(|x| x.value.trim().to_string()).unwrap_or_default();
            if body.is_empty() && state == s(&f.base, "state") {
                f.error = "Write the update first.".into();
                None
            } else {
                b["state"] = json!(state);
                b["body"] = json!(body);
                Some((f.path.clone(), b, "Update posted."))
            }
        }
    };
    let Some((p, body, done)) = request else {
        app.form_paint(true);
        return;
    };
    app.close_form();
    app.request("PUT", p, Some(body), done);
}

// The maintenance window editor.

const STRATEGIES: [(&str, &str); 6] = [
    ("manual", "On until turned off"),
    ("single", "Once, between two times"),
    ("recurring-weekday", "Every week, on chosen days"),
    ("recurring-day-of-month", "Every month, on chosen days"),
    ("recurring-interval", "Every few days"),
    ("cron", "On a cron schedule"),
];

const ZONES: [&str; 12] = [
    "UTC",
    "Europe/London",
    "Europe/Dublin",
    "Europe/Paris",
    "Europe/Berlin",
    "America/New_York",
    "America/Chicago",
    "America/Denver",
    "America/Los_Angeles",
    "Asia/Tokyo",
    "Asia/Singapore",
    "Australia/Sydney",
];

/// A new window, as the web's blankSchedule.
fn blank_window() -> Value {
    json!({
        "title": "", "description": "", "strategy": "single", "active": true, "timezone": "UTC",
        "starts": null, "ends": null, "startTime": "02:00", "endTime": "04:00", "weekdays": [], "daysOfMonth": [],
        "intervalDays": 7, "cron": "0 3 * * 0", "durationMinutes": 60, "monitorIds": [],
    })
}

/// An ISO time as the box shows it: local `2026-11-21 21:14`.
fn local_box(iso: &str) -> String {
    let Some(x) = super::secs(iso) else { return String::new() };
    let x = x + wmi_desktop_platform::utc_offset_minutes() as i64 * 60;
    let stamp = super::oncall::stamp(x);
    format!("{} {}", &stamp[..10], &stamp[11..16])
}

/// A local `2026-11-21 21:14` as ISO, or None.
fn from_box(text: &str) -> Option<String> {
    let t = text.trim().replace('T', " ");
    let (d, h) = t.split_once(' ')?;
    let iso = format!("{d}T{h}:00Z");
    let x = super::secs(&iso)? - wmi_desktop_platform::utc_offset_minutes() as i64 * 60;
    Some(super::oncall::stamp(x))
}

fn is_time(t: &str) -> bool {
    let b = t.as_bytes();
    t.len() == 5 && b[2] == b':' && t[..2].parse::<u8>().map(|h| h < 24).unwrap_or(false) && t[3..].parse::<u8>().map(|m| m < 60).unwrap_or(false)
}

fn is_box_time(t: &str) -> bool {
    t.trim().is_empty() || from_box(t).is_some()
}

pub fn window_form(w: Option<&Value>, monitors: &[Value]) -> Form {
    let record = w.cloned().unwrap_or_else(blank_window);
    let editing = w.is_some();
    let zone = s(&record, "timezone").to_string();
    let mut zones: Vec<(String, String)> = ZONES.iter().map(|z| (z.to_string(), z.to_string())).collect();
    if !zone.is_empty() && !ZONES.contains(&zone.as_str()) {
        zones.insert(0, (zone.clone(), zone.clone()));
    }
    let day = |key: &'static str, label: &str| {
        let mut f = Field::text(key, label).placeholder("YYYY-MM-DD HH:MM").valid(is_box_time, "Write it as YYYY-MM-DD HH:MM.").half();
        f.value = local_box(s(&record, key));
        f
    };
    let time = |key: &'static str, label: &str, hint: &str| {
        Field::text(key, label).hint(hint).placeholder("HH:MM").valid(is_time, "Write it as HH:MM.").required().half()
    };
    let mut weekdays = Field::new(
        "weekdays",
        "Days",
        Kind::Checks(["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"].iter().enumerate().map(|(i, d)| (i.to_string(), d.to_string())).collect()),
    );
    weekdays.across = true;
    let mut month: Vec<(String, String)> = (1..=31).map(|d| (d.to_string(), d.to_string())).collect();
    month.push(("-1".into(), "Last day".into()));
    let mut dom = Field::new("daysOfMonth", "Days of the month", Kind::Checks(month));
    dom.item = 8;
    let mut active = Field::new("active", "Turned on", Kind::Check);
    active.on = record["active"].as_bool() != Some(false);
    let mut fields = vec![
        Field::text("title", "Title").placeholder("Database upgrade").required().half(),
        Field::text("description", "Description").half(),
        Field::new("strategy", "When", Kind::Select(STRATEGIES.iter().map(|x| (x.0.to_string(), x.1.to_string())).collect())).half(),
        Field::new("timezone", "Time zone", Kind::Select(zones)).half(),
        day("starts", "Starts"),
        day("ends", "Ends"),
        time("startTime", "From", "In the window's time zone."),
        time("endTime", "Until", "An earlier time ends the next day."),
        Field::new("intervalDays", "Every (days)", Kind::Number).half(),
        weekdays,
        dom,
        Field::text("cron", "Cron expression").hint("Minute, hour, day of month, month, weekday.").half(),
        Field::new("durationMinutes", "Lasting (minutes)", Kind::Number).half(),
        active,
    ];
    if let Some(c) = fields.iter_mut().find(|x| x.key == "cron") {
        c.mono = false;
    }
    let chosen: Vec<String> = record["monitorIds"].as_array().map(|a| a.iter().filter_map(|x| x.as_str().map(String::from)).collect()).unwrap_or_default();
    let (mon, data) = monitor_fields("Monitors", monitors, &chosen);
    fields.extend(mon);
    let (method, p) =
        if editing { ("PUT", path("/api/uptime/maintenance/{id}", &[("id", s(&record, "id"))])) } else { ("POST", "/api/uptime/maintenance".to_string()) };
    let mut f = Form::new("status-window", if editing { "Edit Maintenance Window" } else { "New Maintenance Window" }, method, p, fields);
    f.data = data;
    f.fill(&record, &[]);
    for key in ["starts", "ends"] {
        if let Some(x) = f.field(key) {
            x.value = local_box(s(&record, key));
        }
    }
    // Weekdays and month days are numbers in the record.
    for key in ["weekdays", "daysOfMonth"] {
        let on: Vec<String> = ints(&record, key).iter().map(|d| d.to_string()).collect();
        if let Some(x) = f.field(key) {
            if let Kind::Checks(o) = &x.kind {
                x.picked = o.iter().map(|(v, _)| on.contains(v)).collect();
            }
        }
    }
    let mut base = record.clone();
    if let Some(o) = base.as_object_mut() {
        for k in ["on", "from", "to"] {
            o.remove(k);
        }
    }
    f.base = base;
    f.editing = editing;
    f.wide = true;
    f.submit = "Save Window".into();
    f.adjust = window_adjust;
    f.shape = window_shape;
    f.done = "Window saved.".into();
    (f.adjust)(&mut f);
    f
}

/// Shows the schedule's fields for the chosen strategy, as the web's.
fn window_adjust(f: &mut Form) {
    monitors_adjust(f);
    let st = f.get("strategy").map(|x| x.choice().to_string()).unwrap_or_default();
    let recurring = matches!(st.as_str(), "recurring-weekday" | "recurring-day-of-month" | "recurring-interval");
    let single = st == "single";
    for x in f.fields.iter_mut() {
        match x.key {
            "starts" | "ends" => {
                x.hidden = !(single || recurring);
                let first = x.key == "starts";
                x.label = match (single, first) {
                    (true, true) => "Starts",
                    (true, false) => "Ends",
                    (false, true) => "First date",
                    (false, false) => "Last date",
                }
                .into();
                x.hint = if single {
                    String::new()
                } else if first && st == "recurring-interval" {
                    "Counting starts on this day.".into()
                } else {
                    "Optional.".into()
                };
                x.required = single || (first && st == "recurring-interval");
            }
            "startTime" | "endTime" => {
                x.hidden = !recurring;
                x.required = recurring;
            }
            "intervalDays" => x.hidden = st != "recurring-interval",
            "weekdays" => x.hidden = st != "recurring-weekday",
            "daysOfMonth" => x.hidden = st != "recurring-day-of-month",
            "cron" => {
                x.hidden = st != "cron";
                x.required = st == "cron";
            }
            "durationMinutes" => x.hidden = st != "cron",
            "active" => x.label = if st == "manual" { "On now" } else { "Turned on" }.into(),
            _ => {}
        }
    }
}

fn window_shape(f: &Form, b: &mut Value) {
    b["monitorIds"] = json!(chosen_monitors(f));
    for key in ["starts", "ends"] {
        let v = f.get(key).map(|x| x.value.clone()).unwrap_or_default();
        b[key] = from_box(&v).map(Value::from).unwrap_or(Value::Null);
    }
    for key in ["weekdays", "daysOfMonth"] {
        let days: Vec<i64> = b[key].as_array().map(|a| a.iter().filter_map(|x| x.as_str().and_then(|t| t.parse().ok())).collect()).unwrap_or_default();
        b[key] = json!(days);
    }
    for key in ["intervalDays", "durationMinutes"] {
        if b[key].is_null() {
            b[key] = blank_window()[key].clone();
        }
    }
}

impl App {
    fn status_page<R>(&self, f: impl FnOnce(&Page) -> R) -> Option<R> {
        self.with_ops(|o| match o {
            Ops::Status(p) => Some(f(p)),
            _ => None,
        })
        .flatten()
    }

    pub(super) fn status_selected(&self, _i: usize) {}

    pub(super) fn status_activated(&self, _i: usize) {}

    /// Opens an incident's view by its place in the list.
    fn open_status_incident(&self, id: &str) {
        let form = self
            .status_page(|p| match p {
                Page::Incidents(l, pages, monitors) => l.iter().find(|x| x.id == id).map(|x| incident_form(x, pages, monitors)),
                _ => None,
            })
            .flatten();
        if let Some(f) = form {
            self.open_form(f);
        }
    }

    /// The header's buttons.
    pub(super) fn status_action(&self, id: &str, _i: Option<usize>) -> bool {
        match id {
            "status-new" => {
                let form = self.status_page(|p| match p {
                    Page::Incidents(_, pages, monitors) => Some(new_incident_form(pages, monitors)),
                    _ => None,
                });
                if let Some(f) = form.flatten() {
                    self.open_form(f);
                }
            }
            // The page editor (groups, design, domains, CSS) is the web's.
            "status-new-0" => self.open_browser("/#page/new"),
            "status-new-2" => {
                let form = self.status_page(|p| match p {
                    Page::Maintenance(_, monitors) => Some(window_form(None, monitors)),
                    _ => None,
                });
                if let Some(f) = form.flatten() {
                    self.open_form(f);
                }
            }
            _ => return false,
        }
        true
    }
}

/// Clicks on the Status pages' panels.
pub fn panel_act(app: &App, sid: &str, id: &str, row: i32, item: i32) {
    let r = row.max(0) as usize;
    match (sid, id) {
        (_, "status-new") | (_, "status-new-0") | (_, "status-new-2") => {
            app.status_action(id, None);
        }
        ("sp-pages", "link") | ("sp-pages", "cell-button") => {
            let page = app.status_page(|p| if let Page::Pages(l) = p { l.get(r).map(|x| (x.id.clone(), x.slug.clone())) } else { None }).flatten();
            if let Some((pid, slug)) = page {
                if id == "cell-button" {
                    app.open_browser(&path("/status/{slug}", &[("slug", &slug)]));
                } else if item == 0 {
                    app.open_browser(&format!("/#page/{}", pid));
                }
            }
        }
        ("si-open", "link") | ("si-resolved", "link") => {
            let id = app
                .status_page(|p| {
                    if let Page::Incidents(l, ..) = p {
                        let mut it: Vec<&StatusIncident> = l.iter().filter(|x| (x.state == "resolved") == (sid == "si-resolved")).collect();
                        (r < it.len()).then(|| it.swap_remove(r).id.clone())
                    } else {
                        None
                    }
                })
                .flatten();
            if let Some(id) = id {
                app.open_status_incident(&id);
            }
        }
        ("mw-windows", "link") | ("mw-windows", "menu") => {
            let found = app.status_page(|p| if let Page::Maintenance(l, m) = p { l.get(r).cloned().map(|w| (w, m.clone())) } else { None }).flatten();
            let Some((w, monitors)) = found else { return };
            let wid = s(&w, "id").to_string();
            match if id == "link" { 0 } else { item } {
                0 => app.open_form(window_form(Some(&w), &monitors)),
                1 => {
                    let mut b = w.clone();
                    if let Some(o) = b.as_object_mut() {
                        for k in ["on", "from", "to"] {
                            o.remove(k);
                        }
                    }
                    b["active"] = json!(w["active"].as_bool() != Some(true));
                    let done = if w["active"].as_bool() == Some(true) { "Window turned off." } else { "Window turned on." };
                    app.request("PUT", path("/api/uptime/maintenance/{id}", &[("id", &wid)]), Some(b), done);
                }
                // Deleting a window is permanent: the browser does it.
                _ => app.open_browser(web(2)),
            }
        }
        _ => {}
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn describes_a_schedule_as_the_web() {
        let w = json!({"strategy": "recurring-weekday", "weekdays": [1, 3], "startTime": "02:00", "endTime": "03:00"});
        assert_eq!(describe(&w), "Mon, Wed, 02:00–03:00");
        let m = json!({"strategy": "recurring-day-of-month", "daysOfMonth": [1, -1], "startTime": "02:00", "endTime": "04:00"});
        assert_eq!(describe(&m), "Day 1, last of each month, 02:00–04:00");
        assert_eq!(describe(&json!({"strategy": "manual", "active": true})), "On until turned off");
        assert_eq!(describe(&json!({"strategy": "cron", "cron": "0 3 * * 0", "durationMinutes": 60})), "0 3 * * 0, for 60 minutes");
    }

    #[test]
    fn a_window_body_keeps_the_record_and_sends_numbers() {
        let w = json!({"id": "w2", "title": "Weekly", "description": "", "strategy": "recurring-weekday", "active": true, "timezone": "UTC",
            "startTime": "02:00", "endTime": "04:00", "weekdays": [0], "daysOfMonth": [], "intervalDays": 7, "cron": "", "durationMinutes": 120,
            "monitorIds": ["m1"], "version": 4, "on": false, "from": "x", "to": "y"});
        let mut f = window_form(Some(&w), &[json!({"id": "m1", "name": "Jellyfin"}), json!({"id": "m2", "name": "Sonarr"})]);
        f.field("weekdays").unwrap().picked[2] = true;
        assert!(f.check());
        let b = f.body();
        assert_eq!(b["weekdays"], json!([0, 2]));
        assert_eq!(b["monitorIds"], json!(["m1"]));
        assert_eq!((b["version"].as_i64(), b.get("on").is_none()), (Some(4), true));
        assert_eq!((f.method, f.path.as_str()), ("PUT", "/api/uptime/maintenance/w2"));
    }

    #[test]
    fn a_new_incident_posts_as_the_web() {
        let pages = vec![StatusPage { id: "sp1".into(), title: "Home Services".into(), published: true, ..Default::default() }];
        let mut f = new_incident_form(&pages, &[json!({"id": "m1", "name": "Jellyfin"})]);
        f.field("title").unwrap().value = "Checkout is failing".into();
        f.field("body").unwrap().value = "Looking into it.".into();
        f.field("pageIds").unwrap().picked[0] = true;
        assert!(f.check());
        let b = f.body();
        assert_eq!(
            (b["title"].as_str(), b["style"].as_str(), b["state"].as_str(), b["pinned"].as_bool(), b["version"].as_i64()),
            (Some("Checkout is failing"), Some("warning"), Some("investigating"), Some(true), Some(0))
        );
        assert_eq!((b["pageIds"].clone(), b["monitorIds"].clone()), (json!(["sp1"]), json!([])));
    }
}
