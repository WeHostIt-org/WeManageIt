//! Status (mockup 19): status pages, the incidents posted on them and
//! maintenance windows. Choosing an incident shows its updates beside the
//! list with a box to post the next one.

use serde_json::json;
use slint::{ComponentHandle, ModelRc, SharedString};
use wemanageit::{path, Client};
use wmi_desktop_core::ops::{MaintenanceWindow, StatusIncident, StatusPage};

use super::{button, now, when, Field, Ops};
use crate::rows::{cell, or_dash, row, title_case};
use crate::{App, AppState, TableColumn, TableRow};

pub const TABS: [&str; 3] = ["Status Pages", "Incidents", "Maintenance"];

const STATES: [(&str, &str); 4] = [("investigating", "Investigating"), ("identified", "Identified"), ("monitoring", "Monitoring"), ("resolved", "Resolved")];

pub enum Page {
    Pages(Vec<StatusPage>),
    Incidents(Vec<StatusIncident>, Vec<StatusPage>),
    Maintenance(Vec<MaintenanceWindow>),
}

impl Page {
    pub fn len(&self) -> usize {
        match self {
            Page::Pages(l) => l.len(),
            Page::Incidents(l, _) => l.len(),
            Page::Maintenance(l) => l.len(),
        }
    }
}

pub fn hint(tab: i32) -> &'static str {
    match tab {
        1 => "Choose an incident to see its updates and post the next one · creating incidents, page design, domains and CSS stay in the browser",
        2 => "Enter opens maintenance in the browser, where windows are added and edited",
        _ => "Enter opens a status page as visitors see it · page design, domains and CSS stay in the browser",
    }
}

pub fn empty(tab: i32) -> &'static str {
    match tab {
        1 => "No status page incidents in the last 90 days.",
        2 => "No maintenance windows.",
        _ => "No status pages yet. Create one in the browser.",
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

pub fn table(tab: i32) -> ModelRc<TableColumn> {
    use crate::rows::columns;
    match tab {
        1 => columns(&[("Incident", 300.0), ("State", 130.0), ("Pages", 180.0), ("Started", 150.0), ("Resolved", 150.0)]),
        2 => columns(&[("Window", 280.0), ("Schedule", 320.0), ("Now", 110.0), ("Monitors", 110.0)]),
        _ => columns(&[("Status Page", 320.0), ("State", 130.0), ("Monitors", 120.0), ("Updated", 170.0)]),
    }
}

pub fn setup(s: &AppState, tab: i32) {
    super::header(
        s,
        vec![match tab {
            1 => button("status-new", "+  New Incident", true),
            2 => button("status-new-2", "New Window", true),
            _ => button("status-new-0", "+  New Status Page", true),
        }],
    );
    if tab == 1 {
        s.set_list_side_title("Choose an incident".into());
        s.set_list_side_columns(crate::rows::columns(&[("Update", 380.0)]));
        s.set_list_side_width(420.0);
        s.set_list_side_empty("Choose an incident to see its updates.".into());
    }
}

pub async fn fetch(client: &Client, tab: i32) -> wemanageit::Result<Page> {
    Ok(match tab {
        1 => Page::Incidents(super::list(client, "/api/uptime/incidents", &[]).await?, super::list(client, "/api/uptime/pages", &[]).await.unwrap_or_default()),
        2 => Page::Maintenance(super::list(client, "/api/uptime/maintenance", &[]).await?),
        _ => Page::Pages(super::list(client, "/api/uptime/pages", &[]).await?),
    })
}

/// A status page incident's state as a tag.
pub fn state(st: &str) -> (String, i32) {
    let tone = match st {
        "investigating" => 3,
        "identified" => 2,
        "monitoring" => 4,
        "resolved" => 1,
        _ => 0,
    };
    (title_case(or_dash(st)), tone)
}

/// How a maintenance window repeats, in words.
pub fn schedule(w: &MaintenanceWindow) -> String {
    const DAYS: [&str; 7] = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
    let hours = if w.start_time.is_empty() { String::new() } else { format!(" {}–{}", w.start_time, w.end_time) };
    match w.strategy.as_str() {
        "manual" => if w.active { "Manual · turned on" } else { "Manual" }.to_string(),
        "single" => format!(
            "{} – {}",
            w.starts.as_deref().map(crate::rows::short_time).unwrap_or_default(),
            w.ends.as_deref().map(crate::rows::short_time).unwrap_or_default()
        ),
        "recurring-weekday" => {
            let days: Vec<&str> = w.weekdays.iter().filter_map(|d| DAYS.get(*d as usize).copied()).collect();
            format!("Weekly on {}{hours}", days.join(", "))
        }
        "recurring-day-of-month" => format!("Monthly on day {}{hours}", w.weekdays.iter().map(|d| d.to_string()).collect::<Vec<_>>().join(", ")),
        "recurring-interval" => format!("Repeats{hours}"),
        "cron" => format!("Cron {} · {} min", w.cron, w.duration_minutes),
        other => title_case(or_dash(other)),
    }
}

pub fn rows(p: &Page, keep: &dyn Fn(String) -> bool, visible: &mut Vec<usize>, table: &mut Vec<TableRow>) {
    let now = now();
    match p {
        Page::Pages(list) => {
            for (i, x) in list.iter().enumerate() {
                if keep(format!("{} {} {}", x.title, x.name, x.slug)) {
                    visible.push(i);
                    let title = if x.title.is_empty() { &x.name } else { &x.title };
                    table.push(row(
                        &x.id,
                        vec![
                            cell(title.as_str(), format!("/status/{}", x.slug), 0),
                            if x.published { cell("Published", "", 1) } else { cell("Draft", "", 0) },
                            cell(x.monitor_count.to_string(), "", 0),
                            cell(when(&x.updated_at, now), "", 0),
                        ],
                    ));
                }
            }
        }
        Page::Incidents(list, pages) => {
            let page_names = |ids: &[String]| {
                let names: Vec<&str> = ids
                    .iter()
                    .filter_map(|id| pages.iter().find(|p| &p.id == id))
                    .map(|p| if p.title.is_empty() { p.name.as_str() } else { p.title.as_str() })
                    .collect();
                if names.is_empty() {
                    format!("{} pages", ids.len())
                } else {
                    names.join(", ")
                }
            };
            for (i, x) in list.iter().enumerate() {
                if keep(format!("{} {}", x.title, x.state)) {
                    visible.push(i);
                    let (tag, tone) = state(&x.state);
                    let style = match x.style.as_str() {
                        "danger" => "Major outage",
                        "warning" => "Degraded",
                        "info" | "primary" => "Notice",
                        _ => "",
                    };
                    let sub = [style, if x.pinned { "pinned" } else { "" }].iter().filter(|t| !t.is_empty()).copied().collect::<Vec<_>>().join(" · ");
                    table.push(row(
                        &x.id,
                        vec![
                            cell(x.title.as_str(), sub, 0),
                            cell(tag, "", tone),
                            cell(page_names(&x.page_ids), "", 0),
                            cell(when(&x.started_at, now), "", 0),
                            cell(x.resolved_at.as_deref().map(|t| when(t, now)).unwrap_or_else(|| "—".into()), "", 0),
                        ],
                    ));
                }
            }
        }
        Page::Maintenance(list) => {
            for (i, x) in list.iter().enumerate() {
                if keep(format!("{} {}", x.title, x.description)) {
                    visible.push(i);
                    table.push(row(
                        &x.id,
                        vec![
                            cell(x.title.as_str(), x.description.as_str(), 0),
                            cell(schedule(x), x.timezone.as_str(), 0),
                            if x.on { cell("On now", "", 2) } else { cell("—", "", 0) },
                            cell(x.monitor_ids.len().to_string(), "", 0),
                        ],
                    ));
                }
            }
        }
    }
}

/// The side pane for a chosen incident: its updates, newest first, and the
/// form for the next one.
pub fn incident_side(s: &AppState, x: &StatusIncident) -> Vec<Field> {
    let now = now();
    s.set_list_side_title(x.title.as_str().into());
    let rows = x
        .updates
        .iter()
        .map(|u| row(&u.id.to_string(), vec![cell(u.body.as_str(), format!("{} · {} · {}", state(&u.state).0, when(&u.at, now), or_dash(&u.author)), 0)]))
        .collect();
    s.set_list_side_rows(crate::rows::model(rows));
    s.set_list_side_empty("No updates yet.".into());
    s.set_list_side_buttons(super::model(vec![
        button("status-edit", "Edit", false),
        button("status-resolve", "Resolve", false),
        button("status-post", "Post Update", true),
    ]));
    let next = match x.state.as_str() {
        "investigating" => "identified",
        "identified" => "monitoring",
        other => other,
    };
    vec![Field::choice("state", "State", &STATES, next), Field::text("body", "Update", "Write an update for the status page…", "")]
}

/// The PUT that posts an update (or resolves) without changing anything
/// else about the incident.
pub fn update_body(x: &StatusIncident, state: &str, body: &str) -> serde_json::Value {
    json!({
        "title": x.title,
        "style": x.style,
        "state": state,
        "pinned": x.pinned,
        "pageIds": x.page_ids,
        "monitorIds": x.monitor_ids,
        "body": body,
        "version": x.version,
    })
}

impl App {
    fn status_page<R>(&self, f: impl FnOnce(&Page) -> R) -> Option<R> {
        self.with_ops(|o| match o {
            Ops::Status(p) => Some(f(p)),
            _ => None,
        })
        .flatten()
    }

    fn chosen_incident(&self, i: usize) -> Option<StatusIncident> {
        self.status_page(|p| if let Page::Incidents(l, _) = p { l.get(i).cloned() } else { None }).flatten()
    }

    pub(super) fn status_selected(&self, i: usize) {
        let Some(ui) = self.ui.upgrade() else { return };
        if let Some(x) = self.chosen_incident(i) {
            let s = ui.global::<AppState>();
            let fields = incident_side(&s, &x);
            self.set_owned_form(&s, &x.id, fields);
        }
    }

    pub(super) fn status_activated(&self, i: usize) {
        enum Go {
            Public(String),
            Web(&'static str),
            Incident,
        }
        let go = self.status_page(|p| match p {
            Page::Pages(l) => l.get(i).map(|x| Go::Public(x.slug.clone())),
            Page::Incidents(..) => Some(Go::Incident),
            Page::Maintenance(_) => Some(Go::Web(web(2))),
        });
        match go.flatten() {
            Some(Go::Public(slug)) => self.open_browser(&path("/status/{slug}", &[("slug", &slug)])),
            Some(Go::Web(page)) => self.open_browser(page),
            Some(Go::Incident) => self.status_selected(i),
            None => {}
        }
    }

    pub(super) fn status_action(&self, id: &str, i: Option<usize>) -> bool {
        match id {
            "status-new" => self.open_browser(web(1)),
            "status-new-0" => self.open_browser(web(0)),
            "status-new-2" => self.open_browser(web(2)),
            "status-edit" => self.open_browser(web(1)),
            "status-post" | "status-resolve" => {
                let Some(x) = i.and_then(|i| self.chosen_incident(i)) else { return true };
                let body = self.form_value("body");
                let (st, done) = if id == "status-resolve" {
                    ("resolved".to_string(), "Incident resolved.")
                } else {
                    if body.trim().is_empty() {
                        self.summary("Write the update first.");
                        return true;
                    }
                    (self.form_value("state"), "Update posted.")
                };
                if let Some(ui) = self.ui.upgrade() {
                    let s = ui.global::<AppState>();
                    s.set_list_side_form(ModelRc::default());
                    s.set_list_side_title(SharedString::from(x.title.as_str()));
                }
                self.request("PUT", path("/api/uptime/incidents/{id}", &[("id", &x.id)]), Some(update_body(&x, &st, body.trim())), done);
            }
            _ => return false,
        }
        true
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn posts_an_update_without_changing_the_rest() {
        let x: StatusIncident =
            serde_json::from_str(r#"{"id":"i","title":"GitLab","style":"danger","state":"identified","pinned":true,"pageIds":["p1"],"version":4}"#).unwrap();
        let b = update_body(&x, "monitoring", "Moved to a larger volume.");
        assert_eq!((b["state"].as_str(), b["version"].as_i64(), b["pageIds"][0].as_str()), (Some("monitoring"), Some(4), Some("p1")));
        let w = MaintenanceWindow {
            strategy: "recurring-weekday".into(),
            weekdays: vec![1, 3],
            start_time: "02:00".into(),
            end_time: "03:00".into(),
            ..Default::default()
        };
        assert_eq!(schedule(&w), "Weekly on Mon, Wed 02:00–03:00");
    }
}
