//! Incidents (mockup 20): the list, filtered by state and Mine, and an
//! incident's own page with its timeline, the pages sent, the review, who
//! is escalated to next and a box for notes.

use serde_json::json;
use slint::{ComponentHandle, Model, ModelRc, SharedString};
use wemanageit::{path, Client};
use wmi_desktop_core::ops::{Incident, OnCallNow, PageDelivery, Review, StatusPage, Timeline};

use super::{ago, button, now, when, Field, Ops};
use crate::rows::{cell, columns, detail_row, or_dash, row, title_case};
use crate::{App, AppState, Section, TableColumn, TableRow};

pub const TABS: [&str; 4] = ["Open", "Mine", "Resolved", "All"];
pub const DETAIL_TABS: [&str; 4] = ["Overview", "Timeline", "Pages", "Review"];

/// An incident's page: the incident, the tab's rows and who is escalated to.
pub struct Detail {
    pub incident: Incident,
    pub tab: DetailTab,
    pub now: OnCallNow,
    pub pages: Vec<StatusPage>,
}

pub enum DetailTab {
    Overview,
    Timeline(Timeline),
    Pages(Vec<PageDelivery>),
    Review(Review),
}

pub enum Page {
    List(Vec<Incident>),
    Detail(Box<Detail>),
}

impl Page {
    pub fn len(&self) -> usize {
        match self {
            Page::List(l) => l.len(),
            Page::Detail(d) => match &d.tab {
                DetailTab::Overview => overview(&d.incident).len(),
                DetailTab::Timeline(t) => t.items.len(),
                DetailTab::Pages(p) => p.len(),
                DetailTab::Review(r) => review_rows(r).len(),
            },
        }
    }
}

pub fn hint(section: Section) -> &'static str {
    if section == Section::Incident {
        "Buttons show only what you may do · notes post to the timeline · merging, proposals and the review editor stay in the browser"
    } else {
        "Enter opens an incident · Acknowledge and Resolve act on the chosen one · new incidents for you arrive as notifications"
    }
}

pub fn empty(section: Section, tab: i32) -> &'static str {
    match (section, tab) {
        (Section::Incident, 1) => "Nothing on the timeline yet.",
        (Section::Incident, 2) => "Nobody has been paged for this incident.",
        (Section::Incident, 3) => "No review has been started. Start one in the browser.",
        (Section::Incident, _) => "Nothing to show.",
        (_, 0) => "No open incidents. All quiet.",
        (_, 1) => "No incidents you are a responder on.",
        _ => "No incidents match.",
    }
}

pub fn web(section: Section, focus: &str) -> String {
    if section == Section::Incident && !focus.is_empty() {
        format!("/#incident/{focus}")
    } else {
        "/#Incidents".into()
    }
}

pub fn table(section: Section, tab: i32) -> ModelRc<TableColumn> {
    match (section, tab) {
        (Section::Incident, 1) => columns(&[("Time", 120.0), ("Event", 640.0)]),
        (Section::Incident, 2) => columns(&[("Paged", 200.0), ("By", 160.0), ("Step", 90.0), ("State", 120.0), ("Sent", 150.0)]),
        (Section::Incident, _) => crate::rows::detail_columns(),
        _ => columns(&[("Incident", 360.0), ("Severity", 90.0), ("State", 130.0), ("Triggered", 150.0), ("Responders", 200.0)]),
    }
}

/// The list's filters, as the web's: state, severity, words and Mine.
#[derive(Clone)]
struct Filter {
    state: usize,
    severity: usize,
    q: String,
    mine: bool,
}

thread_local! {
    static FILTER: std::cell::RefCell<Filter> = const { std::cell::RefCell::new(Filter { state: 0, severity: 0, q: String::new(), mine: false }) };
}

const STATES: [(&str, &str); 3] = [("open", "Open"), ("resolved", "Resolved"), ("all", "All")];

fn filter() -> Filter {
    FILTER.with(|f| f.borrow().clone())
}

/// The list page's header buttons, as the web's.
fn list_actions() -> Vec<crate::ActionItem> {
    vec![super::button("inc-refresh", "Refresh", false), super::button("inc-declare", "+  Declare Incident", true)]
}

pub fn setup(s: &AppState, section: Section, tab: i32) {
    if section == Section::Incidents {
        crate::panels::frame(s);
        super::header(s, list_actions());
        return;
    }
    s.set_list_side_title("Escalation".into());
    s.set_list_side_columns(columns(&[("Who", 190.0), ("State", 150.0)]));
    s.set_list_side_width(380.0);
    s.set_list_side_empty("No escalation policy.".into());
    if tab == 1 {
        s.set_compose_placeholder("Add a note…".into());
        s.set_compose_button("Add Note".into());
    }
}

pub async fn fetch(client: &Client, section: Section, tab: i32, focus: &str) -> wemanageit::Result<Page> {
    if section == Section::Incidents {
        let _ = tab;
        let f = filter();
        let severity = f.severity.to_string();
        let mut query = vec![("state", STATES[f.state.min(2)].0), ("limit", "100")];
        if f.severity > 0 {
            query.push(("severity", severity.as_str()));
        }
        if !f.q.trim().is_empty() {
            query.push(("q", f.q.trim()));
        }
        if f.mine {
            query.push(("mine", "true"));
        }
        return Ok(Page::List(super::list(client, "/api/incidents", &query).await?));
    }
    // An incident opens by its id or, as the web's links, its number.
    let incident: Incident = client.call_as("GET", &path("/api/incidents/{id}", &[("id", focus)]), &[], None).await?;
    let base = path("/api/incidents/{id}", &[("id", &incident.id)]);
    let tab = match tab {
        1 => DetailTab::Timeline(client.call_as("GET", &format!("{base}/timeline"), &[("limit", "200")], None).await?),
        2 => DetailTab::Pages(super::list(client, &format!("{base}/pages"), &[]).await?),
        3 => DetailTab::Review(client.call_as("GET", &format!("{base}/review"), &[], None).await.unwrap_or_default()),
        _ => DetailTab::Overview,
    };
    let now = if incident.escalation_policy_id.is_empty() {
        OnCallNow::default()
    } else {
        client.call_as("GET", "/api/oncall/now", &[("policy", incident.escalation_policy_id.as_str())], None).await.unwrap_or_default()
    };
    let pages = super::list(client, "/api/uptime/pages", &[]).await.unwrap_or_default();
    Ok(Page::Detail(Box::new(Detail { incident, tab, now, pages })))
}

/// The open incidents, for the sidebar's count.
pub async fn open_count(client: &Client) -> Option<i32> {
    let list: Vec<Incident> = super::list(client, "/api/incidents", &[("state", "open"), ("limit", "200")]).await.ok()?;
    Some(list.len() as i32)
}

/// An incident's state as a tag.
pub fn state(st: &str) -> (String, i32) {
    let tone = match st {
        "triggered" => 3,
        "acknowledged" | "investigating" => 2,
        "mitigated" => 4,
        "resolved" => 1,
        _ => 0,
    };
    (title_case(or_dash(st)), tone)
}

/// The list as the web's: the filters, then the Incidents panel (or the
/// empty panel).
pub(crate) fn sev_words(n: i64) -> String {
    SEVERITY.get(n as usize).copied().map(String::from).unwrap_or_else(|| format!("SEV{n}"))
}

fn draw_list(s: &AppState, list: &[Incident], n: i64) {
    use crate::kube::tabs::{check, choose, input};
    use crate::kube::{one, sec};
    let f = filter();
    let words = |l: &[&str]| l.iter().map(|x| x.to_string()).collect::<Vec<_>>();
    let bar = crate::panels::filters(
        "inc-filter",
        vec![
            choose("State", &words(&STATES.map(|x| x.1)), f.state, ""),
            choose("Severity", &words(&["Any", "SEV1", "SEV2", "SEV3", "SEV4"]), f.severity, ""),
            input("Search", &f.q, "Title or INC-number", ""),
            check("Mine", "", f.mine),
        ],
        &[135.0, 130.0, 235.0, 90.0],
    );
    let body = if list.is_empty() {
        let mut e = sec("inc-empty", 14, "No Incidents");
        e.note = "Incidents open from alerts by your incident rules, from inbound integrations, or by hand.".into();
        e.buttons = super::model(vec![crate::kube::act("inc-declare", "Declare Incident", true)]);
        e
    } else {
        incident_table("incidents", "Incidents", list, n)
    };
    crate::panels::show(s, "incidents", &format!("{} shown", list.len()), list_actions(), vec![one(bar), one(body)]);
}

/// The web's IncidentRows: incident, severity, state, commander, opened
/// and signals; a click on an incident opens it.
pub(crate) fn incident_table(id: &str, title: &str, list: &[Incident], n: i64) -> crate::KSec {
    use crate::kube::{row as krow, sec, t, table as ktable, Cx};
    {
        let rows = list
            .iter()
            .map(|x| {
                let (st, tone) = state(&x.state);
                let st = if !x.suppressed.is_empty() && x.state != "resolved" { format!("{st} · not paged ({})", x.suppressed) } else { st };
                krow(vec![
                    t(format!("INC-{}: {}", x.number, x.title)).link(),
                    t(SEVERITY.get(x.severity as usize).copied().map(String::from).unwrap_or_else(|| format!("SEV{}", x.severity))).tone(5),
                    t(st).tone(match tone {
                        3 => 3,
                        2 => 2,
                        1 => 1,
                        _ => 4,
                    }),
                    t(or_dash(&x.commander)),
                    t(ago_words(&x.triggered_at, n)),
                    t(x.signal_count.to_string()),
                ])
            })
            .collect();
        ktable(sec(id, 0, title), &["Incident", "Severity", "State", "Commander", "Opened", "Signals"], &[4.0, 1.5, 1.8, 1.2, 1.4, 0.8], rows)
    }
}

/// The web's Ago: "22 minutes ago".
fn ago_words(at: &str, n: i64) -> String {
    let a = crate::infra::ago(at, n);
    if a.is_empty() {
        "—".into()
    } else {
        a
    }
}

const SEVERITY: [&str; 5] = ["", "SEV1 · critical", "SEV2 · major", "SEV3 · minor", "SEV4 · low"];

/// A click on the list's panels: Mine, an incident's link, Declare.
pub fn panel_act(app: &App, sid: &str, id: &str, row: i32, _item: i32) {
    match (sid, id) {
        ("inc-filter", "toggle") => {
            FILTER.with(|f| {
                let mut f = f.borrow_mut();
                f.mine = !f.mine;
            });
            app.load();
        }
        ("incidents", "link") => {
            let id = app.incidents_page(|p| if let Page::List(l) = p { l.get(row.max(0) as usize).map(|x| x.id.clone()) } else { None }).flatten();
            if let Some(id) = id {
                app.open_incident(&id);
            }
        }
        (_, "inc-declare") => app.open_form(crate::forms::ops::declare_form()),
        _ => {}
    }
}

/// The State and Severity choices.
pub fn panel_pick(app: &App, sid: &str, id: &str, i: i32) {
    if sid != "inc-filter" {
        return;
    }
    FILTER.with(|f| {
        let mut f = f.borrow_mut();
        match id {
            "row-0" => f.state = i.max(0) as usize,
            "row-1" => f.severity = i.max(0) as usize,
            _ => {}
        }
    });
    app.load();
}

/// Search: the list reads again as the words change, as the web's.
pub fn panel_edit(app: &App, sid: &str, row: i32, text: &str) {
    if sid == "inc-filter" && row == 2 {
        FILTER.with(|f| f.borrow_mut().q = text.to_string());
        app.load();
    }
}

fn sev(n: i64) -> (String, i32) {
    (
        format!("SEV{n}"),
        if n <= 1 {
            3
        } else if n == 2 {
            2
        } else {
            0
        },
    )
}

fn names(x: &Incident) -> String {
    x.responders.iter().map(|r| r.username.as_str()).collect::<Vec<_>>().join(", ")
}

fn resources(x: &Incident) -> String {
    x.resources.iter().map(|r| if r.name.is_empty() { r.id.as_str() } else { r.name.as_str() }).collect::<Vec<_>>().join(" · ")
}

/// The Overview tab's rows: label, value and tone.
fn overview(x: &Incident) -> Vec<(&'static str, String, i32)> {
    let n = now();
    let at = |t: &Option<String>| t.as_deref().map(|t| when(t, n)).unwrap_or_default();
    let (st, tone) = state(&x.state);
    let mut out = vec![
        ("Summary", x.summary.clone(), 0),
        ("State", st, tone),
        ("Severity", sev(x.severity).0, 0),
        ("Urgency", title_case(&x.urgency), 0),
        ("Source", x.source.clone(), 0),
        ("Signals", x.signal_count.to_string(), 0),
        ("Triggered", when(&x.triggered_at, n), 0),
        ("Acknowledged", [at(&x.acknowledged_at), x.acknowledged_by.clone()].iter().filter(|p| !p.is_empty()).cloned().collect::<Vec<_>>().join(" by "), 0),
        ("Mitigated", at(&x.mitigated_at), 0),
        ("Resolved", [at(&x.resolved_at), x.resolved_by.clone()].iter().filter(|p| !p.is_empty()).cloned().collect::<Vec<_>>().join(" by "), 0),
        ("Escalation Policy", x.escalation_policy.clone(), 0),
    ];
    if !x.suppressed.is_empty() {
        out.push(("Paging", format!("Nobody is paged: {}", x.suppressed), 2));
    }
    if let Some(p) = &x.pages {
        out.push(("Pages", format!("{} sent · {} waiting · {} failed", p.sent, p.pending, p.failed), if p.failed > 0 { 3 } else { 0 }));
    }
    out
}

const SECTIONS: [(&str, &str); 8] = [
    ("summary", "Summary"),
    ("impact", "Impact"),
    ("rootCause", "Root Cause"),
    ("trigger", "Trigger"),
    ("resolution", "Resolution"),
    ("wentWell", "What Went Well"),
    ("wentBadly", "What Went Badly"),
    ("lucky", "Where We Got Lucky"),
];

fn review_rows(r: &Review) -> Vec<(&'static str, String)> {
    if r.state.is_empty() {
        return vec![];
    }
    let mut out = vec![("State", title_case(&r.state)), ("Owner", r.owner.clone())];
    out.extend(SECTIONS.iter().map(|(k, label)| (*label, r.sections.get(*k).map(|t| t.trim().replace('\n', " ")).unwrap_or_default())));
    out
}

/// A timeline entry in words.
fn event_text(t: &wmi_desktop_core::ops::TimelineItem) -> (String, String) {
    let body = t.event.as_ref().map(|e| e.body.trim().to_string()).unwrap_or_default();
    let who = t.event.as_ref().map(|e| e.actor_name.clone()).filter(|a| !a.is_empty()).unwrap_or_else(|| t.actor.clone());
    let text = match (t.title.is_empty(), body.is_empty()) {
        (false, false) if t.kind == "note" || t.event.as_ref().is_some_and(|e| e.kind == "note") => format!("{who} added a note: {body}"),
        (false, _) => t.title.clone(),
        (true, false) => body,
        _ => title_case(&t.kind),
    };
    let sub = [t.source.as_str(), t.outcome.as_str()].iter().filter(|p| !p.is_empty()).copied().collect::<Vec<_>>().join(" · ");
    (text, sub)
}

pub fn rows(s: &AppState, p: &Page, keep: &dyn Fn(String) -> bool, visible: &mut Vec<usize>, table: &mut Vec<TableRow>) {
    let n = now();
    match p {
        Page::List(list) => {
            draw_list(s, list, n);
            if s.get_kube_on() {
                return;
            }
            for (i, x) in list.iter().enumerate() {
                if keep(format!("{} {} {} {}", x.number, x.title, x.state, names(x))) {
                    visible.push(i);
                    let (st, tone) = state(&x.state);
                    let (sv, sv_tone) = sev(x.severity);
                    table.push(row(
                        &x.id,
                        vec![
                            cell(
                                format!("#{} {}", x.number, x.title),
                                [x.source.as_str(), &resources(x)].iter().filter(|p| !p.is_empty()).copied().collect::<Vec<_>>().join(" · "),
                                0,
                            ),
                            cell(sv, "", sv_tone),
                            cell(st, "", tone),
                            cell(when(&x.triggered_at, n), format!("{} ago", ago(&x.triggered_at, n)), 0),
                            cell(or_dash(&names(x)), "", 0),
                        ],
                    ));
                }
            }
        }
        Page::Detail(d) => {
            heading(s, &d.incident);
            side(s, d);
            match &d.tab {
                DetailTab::Overview => {
                    for (i, (label, value, tone)) in overview(&d.incident).into_iter().enumerate() {
                        if keep(format!("{label} {value}")) {
                            visible.push(i);
                            table.push(detail_row(label, &value, tone));
                        }
                    }
                }
                DetailTab::Timeline(t) => {
                    for (i, x) in t.items.iter().enumerate() {
                        let (text, sub) = event_text(x);
                        if keep(format!("{text} {sub}")) {
                            visible.push(i);
                            table.push(row(&format!("{i}"), vec![cell(when(&x.at, n), "", 0), cell(text, sub, 0)]));
                        }
                    }
                }
                DetailTab::Pages(list) => {
                    for (i, x) in list.iter().enumerate() {
                        let who = if x.username.is_empty() { &x.alerter } else { &x.username };
                        if keep(format!("{who} {} {}", x.kind, x.state)) {
                            visible.push(i);
                            let tone = match x.state.as_str() {
                                "sent" | "delivered" => 1,
                                "failed" => 3,
                                "pending" | "retrying" => 2,
                                _ => 0,
                            };
                            table.push(row(
                                &x.id.to_string(),
                                vec![
                                    cell(or_dash(who), title_case(&x.event), 0),
                                    cell(title_case(or_dash(if x.provider.is_empty() { &x.kind } else { &x.provider })), "", 0),
                                    cell(format!("Step {}", x.step), if x.round > 1 { format!("round {}", x.round) } else { String::new() }, 0),
                                    cell(title_case(or_dash(&x.state)), x.error.as_str(), tone),
                                    cell(x.sent_at.as_deref().map(|t| when(t, n)).unwrap_or_else(|| "—".into()), "", 0),
                                ],
                            ));
                        }
                    }
                }
                DetailTab::Review(r) => {
                    for (i, (label, value)) in review_rows(r).into_iter().enumerate() {
                        if keep(format!("{label} {value}")) {
                            visible.push(i);
                            table.push(detail_row(label, &value, 0));
                        }
                    }
                }
            }
        }
    }
}

/// The incident's heading: number, title, state, severity and where it came from.
fn heading(s: &AppState, x: &Incident) {
    let n = now();
    s.set_list_area(format!("Operations › Incidents › #{}", x.number).into());
    s.set_list_title(format!("#{} {}", x.number, x.title).into());
    s.set_list_filter_placeholder("Filter this incident".into());
    let (st, tone) = state(&x.state);
    s.set_list_tag(st.into());
    s.set_list_tag_tone(tone);
    let mut about = vec![sev(x.severity).0];
    if !x.source.is_empty() {
        about.push(format!("From {}", x.source));
    }
    about.push(format!("{} signal{}", x.signal_count, if x.signal_count == 1 { "" } else { "s" }));
    about.push(format!("triggered {}, {} ago", when(&x.triggered_at, n), ago(&x.triggered_at, n)));
    s.set_list_description(about.join(" · ").into());
    let open = x.state != "resolved";
    let mut buttons = vec![];
    if x.may("acknowledge") && x.state == "triggered" {
        buttons.push(button("inc-acknowledge", "Acknowledge", true));
    }
    if x.may("acknowledge") && open && x.state != "mitigated" {
        buttons.push(button("inc-mitigate", "Mitigated", false));
    }
    if x.may("resolve") && open {
        buttons.push(button("inc-resolve", "Resolve", x.state == "mitigated"));
    }
    if x.may("resolve") && !open {
        buttons.push(button("inc-reopen", "Reopen", false));
    }
    super::header(s, buttons);
}

/// The side pane: each escalation step, then the responders.
fn side(s: &AppState, d: &Detail) {
    let x = &d.incident;
    let n = now();
    let mut rows = vec![];
    for step in &d.now.steps {
        let who = step.people.iter().map(|p| p.name.as_str()).collect::<Vec<_>>().join(", ");
        let (text, tone) = if step.position < x.escalation_step {
            ("Paged".to_string(), 0)
        } else if step.position == x.escalation_step && x.state == "triggered" {
            ("Paging now".to_string(), 4)
        } else if step.position == x.escalation_step + 1 && x.state == "triggered" {
            (
                x.next_escalation_at
                    .as_deref()
                    .and_then(super::secs)
                    .filter(|t| *t > n)
                    .map(|t| format!("in {}", super::span(t - n)))
                    .unwrap_or_else(|| "Next".into()),
                0,
            )
        } else {
            (String::new(), 0)
        };
        let problem = step.problems.first().cloned().unwrap_or_default();
        rows.push(row(&format!("step-{}", step.position), vec![cell(format!("{} · {}", step.position, or_dash(&who)), problem, 0), cell(text, "", tone)]));
    }
    let runbook = x.runbooks.first().map(|r| r.title.clone()).unwrap_or_default();
    for (label, value) in [("Commander", x.commander.clone()), ("Responders", names(x)), ("Resources", resources(x)), ("Runbook", runbook)] {
        rows.push(crate::rows::detail_row(label, &value, 0));
    }
    s.set_list_side_title(if x.escalation_policy.is_empty() { "Escalation".to_string() } else { format!("Escalation · {}", x.escalation_policy) }.into());
    s.set_list_side_rows(crate::rows::model(rows));
    if s.get_list_side_form().row_count() == 0 {
        s.set_list_side_buttons(super::model(side_buttons()));
    }
}

/// The side form that posts an incident to a status page.
fn status_form(d: &Detail) -> Vec<Field> {
    let pages: Vec<(&str, &str)> = d.pages.iter().map(|p| (p.id.as_str(), if p.title.is_empty() { p.name.as_str() } else { p.title.as_str() })).collect();
    let first = pages.first().map(|p| p.0).unwrap_or("");
    vec![
        Field::choice("page", "Status Page", &pages, first),
        Field::text("title", "Public Title", "What visitors see", &d.incident.title),
        Field::text("body", "First Update", "We are looking into it…", ""),
    ]
}

/// The body that posts a new status page incident for this incident.
pub fn status_body(page: &str, title: &str, body: &str) -> serde_json::Value {
    json!({"title": title.trim(), "body": body.trim(), "state": "investigating", "pageIds": if page.is_empty() { vec![] } else { vec![page] }})
}

impl App {
    pub(crate) fn incidents_page<R>(&self, f: impl FnOnce(&Page) -> R) -> Option<R> {
        self.with_ops(|o| match o {
            Ops::Incidents(p) => Some(f(p)),
            _ => None,
        })
        .flatten()
    }

    /// The incident a button acts on: the open page's, or the chosen row's.
    fn acted_on(&self, i: Option<usize>) -> Option<Incident> {
        self.incidents_page(|p| match p {
            Page::Detail(d) => Some(d.incident.clone()),
            Page::List(l) => i.and_then(|i| l.get(i).cloned()),
        })
        .flatten()
    }

    /// Opens an incident's page.
    pub(crate) fn open_incident(&self, id: &str) {
        self.ops.borrow_mut().focus = id.to_string();
        self.choose_section(Section::Incident);
    }

    pub(super) fn incidents_activated(&self, i: usize) {
        let id = self.incidents_page(|p| if let Page::List(l) = p { l.get(i).map(|x| x.id.clone()) } else { None }).flatten();
        if let Some(id) = id {
            self.open_incident(&id);
        }
    }

    pub(super) fn incidents_action(&self, id: &str, i: Option<usize>) -> bool {
        if id == "inc-refresh" {
            self.load();
            return true;
        }
        if id == "inc-declare" {
            self.open_form(crate::forms::ops::declare_form());
            return true;
        }
        let step = match id {
            "inc-acknowledge" => "acknowledge",
            "inc-mitigate" => "mitigate",
            "inc-resolve" => "resolve",
            "inc-reopen" => "reopen",
            "inc-status" => {
                let fields = self.incidents_page(|p| if let Page::Detail(d) = p { Some(status_form(d)) } else { None }).flatten();
                if let (Some(fields), Some(ui)) = (fields, self.ui.upgrade()) {
                    let s = ui.global::<AppState>();
                    self.set_form(&s, fields);
                    s.set_list_side_buttons(super::model(vec![button("inc-status-cancel", "Cancel", false), button("inc-status-post", "Post", true)]));
                }
                return true;
            }
            "inc-status-cancel" => {
                if let Some(ui) = self.ui.upgrade() {
                    let s = ui.global::<AppState>();
                    self.set_form(&s, vec![]);
                    s.set_list_side_buttons(super::model(side_buttons()));
                }
                return true;
            }
            "inc-status-post" => {
                let Some(x) = self.acted_on(None) else { return true };
                let (title, body) = (self.form_value("title"), self.form_value("body"));
                if title.trim().is_empty() || body.trim().is_empty() {
                    self.summary("Write a public title and a first update.");
                    return true;
                }
                let payload = status_body(&self.form_value("page"), &title, &body);
                if let Some(ui) = self.ui.upgrade() {
                    let s = ui.global::<AppState>();
                    self.set_form(&s, vec![]);
                    s.set_list_side_buttons(super::model(side_buttons()));
                }
                self.request("POST", path("/api/incidents/{id}/status-page", &[("id", &x.id)]), Some(payload), "Posted to the status page.");
                return true;
            }
            "inc-responder" => {
                let target = self.acted_on(None).map(|x| format!("/#incident/{}", x.number)).unwrap_or_else(|| "/#Incidents".into());
                self.open_browser(&target);
                return true;
            }
            _ => return false,
        };
        let Some(x) = self.acted_on(i) else {
            self.summary("Choose an incident first.");
            return true;
        };
        let done = match step {
            "acknowledge" => "Acknowledged.",
            "mitigate" => "Marked mitigated.",
            "resolve" => "Resolved.",
            _ => "Reopened.",
        };
        self.request("POST", format!("{}/{step}", path("/api/incidents/{id}", &[("id", &x.id)])), Some(json!({})), done);
        true
    }

    /// Posts the note box's text to the incident's timeline.
    pub(super) fn incident_note(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let text = s.get_compose_text().to_string();
        let Some(x) = self.acted_on(None) else { return };
        if text.trim().is_empty() {
            return;
        }
        s.set_compose_text(SharedString::new());
        self.request("POST", path("/api/incidents/{id}/notes", &[("id", &x.id)]), Some(json!({"body": text.trim(), "pinned": false})), "Note added.");
    }
}

/// The incident page's side buttons.
fn side_buttons() -> Vec<crate::ActionItem> {
    vec![button("inc-responder", "Add Responder", false), button("inc-status", "Post to Status Page", false)]
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_an_incident() {
        let x: Incident = serde_json::from_str(
            r#"{"id":"u","number":142,"title":"GitLab is down","severity":2,"state":"triggered","can":["acknowledge","note"],
                "responders":[{"userId":"1","username":"kyle"},{"userId":"2","username":"kim"}],"resources":[{"kind":"server","id":"e","name":"docker-01"}]}"#,
        )
        .unwrap();
        assert!(x.may("acknowledge") && !x.may("resolve"));
        assert_eq!(names(&x), "kyle, kim");
        assert_eq!(sev(x.severity).0, "SEV2");
        assert_eq!(state("mitigated"), ("Mitigated".to_string(), 4));
        let b = status_body("p1", " GitLab ", "Looking into it");
        assert_eq!((b["title"].as_str(), b["pageIds"][0].as_str()), (Some("GitLab"), Some("p1")));
    }
}
