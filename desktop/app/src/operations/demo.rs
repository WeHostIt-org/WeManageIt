//! Sample Operations pages for `--demo` (no server): the same headings,
//! side panes and rows the pages draw from live data.

use slint::{ModelRc, SharedString, VecModel};
use wmi_desktop_core::ops::{StatusIncident, StatusPage, StatusUpdate};

use super::{approvals, backups, changes, columns, fleets, heading, incidents, oncall, status, Ops};
use crate::{AppState, Section, TableRow};

/// The demo pages this module draws.
pub const PAGES: [&str; 27] = [
    "backups",
    "restore",
    "status",
    "incident",
    "oncall",
    "changes",
    "approvals",
    "fleets",
    "status-pages",
    "maintenance",
    "oncall-schedules",
    "incidents",
    "fleets-deployments",
    "fleets-jobs",
    "fleets-policies",
    "status-incident",
    "status-new-incident",
    "maintenance-window",
    "maintenance-new",
    "oncall-new",
    "oncall-override",
    "oncall-policies",
    "oncall-policy",
    "oncall-new-policy",
    "my-oncall",
    "my-oncall-add",
    "my-oncall-verify",
];

/// Shows a page with its heading, tab, side pane and rows.
fn show(s: &AppState, section: Section, tab: i32, ops: &Ops) {
    // An edition without backup policies keeps Core Database alone
    // (`--edition status` and the like), so any Backups sample shows it.
    if section == Section::Backups && !backups::policies() && !matches!(ops, Ops::Backups(backups::Page::Core(_))) {
        return show(s, section, 0, &Ops::Backups(backups::Page::Core(Box::new(super::bkcore::demo()))));
    }
    let tab = if section == Section::Backups && !backups::policies() { 0 } else { tab };
    let (area, title, description, tabs, _, _) = heading(section);
    s.set_list_area(area.into());
    s.set_list_title(title.into());
    s.set_list_description(description.into());
    s.set_list_tag(SharedString::new());
    s.set_list_header_actions(ModelRc::default());
    s.set_list_tabs(ModelRc::new(VecModel::from(tabs.iter().map(|t| SharedString::from(*t)).collect::<Vec<_>>())));
    s.set_list_tab(tab);
    s.set_list_actions(ModelRc::default());
    s.set_list_filter_placeholder(format!("Filter {}", title.to_lowercase()).into());
    s.set_list_columns(columns(section, tab));
    super::setup(s, section, tab);
    let keep = |_: String| true;
    let mut visible = Vec::new();
    let mut table: Vec<TableRow> = Vec::new();
    match ops {
        Ops::Backups(p) => backups::rows(s, p, &keep, &mut visible, &mut table),
        Ops::Status(p) => status::rows(s, p, &keep, &mut visible, &mut table),
        Ops::Incidents(p) => incidents::rows(s, p, &keep, &mut visible, &mut table),
        Ops::OnCall(p) => oncall::rows(s, p, &keep, &mut visible, &mut table),
        Ops::Changes(p) => changes::rows(s, p, &keep, &mut visible, &mut table),
        Ops::Approvals(p) => approvals::rows(s, p, &keep, &mut visible, &mut table),
        Ops::Fleets(p) => fleets::rows(s, p, &keep, &mut visible, &mut table),
        Ops::Catalog(p) => super::catalog::rows(s, p, &keep, &mut visible, &mut table),
    }
    s.set_list_summary(SharedString::new());
    s.set_list_rows(crate::rows::model(table));
    s.set_list_selected(0);
    s.set_section(section);
}

/// A catalog page (Phases 4–6) with its sample items.
/// `name+edit` opens the first item's form and `name+add` a new one, on
/// pages where the web edits beside the list.
pub fn catalog(s: &AppState, which: &str) {
    let (which, form) = which.split_once('+').unwrap_or((which, ""));
    // Schedules' Timeline view, as `schedules+timeline`.
    super::schedules::demo_view(which == "schedules" && form == "timeline");
    // Dependencies with a set open in the page, as `dependencies+edit`.
    super::dependencies::demo_view(which == "dependencies" && form == "edit");
    // Changes & Promotion with its instances open, as `promotions+remotes`.
    super::promotions::demo_view(which == "promotions" && form == "remotes");
    // Workspace Home with a search shown, as `workspace+search`.
    super::wshome::demo_view(which == "workspace" && form == "search");
    super::pipelines::demo_view(if which == "pipelines" { form } else { "" });
    super::logs::demo_view(if which == "logs" { form } else { "" });
    super::metrics::demo_view(if which == "metrics" { form } else { "" });
    super::traces::demo_view(if which == "traces" { form } else { "" });
    super::rules::demo_view(if which == "rules" { form } else { "" });
    super::shares::demo_view(if which == "shares" { form } else { "" });
    super::shareusers::demo_view(if which == "share-users" { form } else { "" });
    super::protocols::demo_view(if which == "protocols" { form } else { "" });
    super::fileconnections::demo_view(if which == "file-connections" { form } else { "" });
    super::webapps::demo_view(if which == "web-apps" { form } else { "" });
    super::embedpolicy::demo_view(if which == "embed-policy" { form } else { "" });
    super::siteassets::demo_view(if which == "site-assets" { form } else { "" });
    super::sitechanges::demo_view(if which == "site-changes" { form } else { "" });
    super::websites::demo_view(if which == "sites" { form } else { "" });
    super::sitereleases::demo_view(if which == "site-releases" { form } else { "" });
    super::sitereport::demo_view(if which == "site-report" { form } else { "" });
    // Each Websites page chooses a site in its demo: the page shown chooses last.
    match which {
        "site-assets" => super::siteassets::demo_view(form),
        "site-changes" => super::sitechanges::demo_view(form),
        "sites" => super::websites::demo_view(form),
        "site-releases" => super::sitereleases::demo_view(form),
        "site-report" => super::sitereport::demo_view(form),
        _ => {}
    }
    super::silences::demo_view(if which == "silences" { form } else { "" });
    super::datatables::demo_view(if which == "datatables" { form } else { "" });
    super::storage::demo_view(if which == "storage" && form == "reports" { "reports/" } else { "" });
    if let Some((tab, ops)) = super::catalog::demo(s, which) {
        show(s, Section::Catalog, tab, &ops);
        let Ops::Catalog(p) = &ops else { return };
        let look = crate::forms::look(p.spec.slug, tab);
        if look.is_some_and(|l| l.edit.is_some()) {
            s.set_list_selected(-1);
        } else {
            super::catalog::demo_side(s, &ops);
        }
        let dialog = match p.spec.slug {
            "compliance" => super::compliance::demo_form(form),
            "vulnerabilities" => super::vulnerabilities::demo_form(form),
            "checkouts" => super::checkouts::demo_form(form),
            "builds" | "runners" => super::builds::demo_form(p.spec.slug, form),
            "gitops" | "syncs" => super::gitops::demo_form(p.spec.slug, form),
            "folders" => super::wsfolders::demo_form(form),
            "workspace" => super::wshome::demo_form(form),
            "workspace-settings" => super::wssettings::demo_form(form),
            "storage" => super::storage::demo_form(form),
            "connections" => super::connections::demo_form(form),
            "datatables" => super::datatables::demo_form(form),
            "pipelines" => super::pipelines::demo_form(form),
            "logs" => super::logs::demo_form(form),
            "profiles" => super::profiles::demo_form(form),
            "datasources" => super::datasources::demo_form(form),
            "telemetry-storage" => super::telemetry::demo_form(form),
            "shares" => super::shares::demo_form(form),
            "share-users" => super::shareusers::demo_form(form),
            "protocols" => super::protocols::demo_form(form),
            "file-connections" => super::fileconnections::demo_form(form),
            "web-apps" => super::webapps::demo_form(form),
            "embed-policy" => super::embedpolicy::demo_form(form),
            "site-assets" => super::siteassets::demo_form(form),
            "site-changes" => super::sitechanges::demo_form(form),
            "sites" => super::websites::demo_form(form),
            "site-releases" => super::sitereleases::demo_form(form),
            "site-report" => super::sitereport::demo_form(form),
            "silences" => super::silences::demo_form(form),
            "rules" => super::rules::demo_form(form),
            "slos" => super::slos::demo_form(form),
            "ingestion" => super::ingestion::demo_form(form),
            "correlations" => super::correlations::demo_form(form),
            "delivery" => super::delivery::demo_form(form),
            "promotions" => super::promotions::demo_form(form),
            "versions" => super::versions::demo_form(form),
            "http-routes" => super::httproutes::demo_form(form),
            "dependencies" => super::dependencies::demo_form(form),
            "apps" => super::apps::demo_form(form),
            "runbooks" => super::runbooks::demo_form(form),
            "schedules" => super::schedules::demo_form(form),
            "workers" => super::workers::demo_form(form),
            "procedures" => super::procedures::demo_form(form),
            "triggers" => super::triggers::demo_form(form),
            "git" if form == "move" => crate::repomove::demo_form(form),
            "git" if form == "error" => Some(crate::forms::integrations::demo_error()),
            _ => super::idaccess::demo_form(form),
        };
        if let Some(mut f) = dialog {
            (f.adjust)(&mut f);
            crate::forms::paint(s, &f, true);
            s.set_form_open(true);
            // A form that is the page draws the page again round it.
            if f.place == 7 {
                show(s, Section::Catalog, tab, &ops);
            }
            return;
        }
        let Some(look) = look else { return };
        match form {
            "edit" => crate::forms::demo(s, look.edit.unwrap_or(look.add.map(|a| a.0).unwrap_or_default()), p.items.first()),
            "add" => crate::forms::demo(s, look.add.map(|a| a.0).unwrap_or_default(), None),
            _ => {
                if let Some(id) = look.start {
                    crate::forms::demo(s, id, None);
                    s.set_form_inline(true);
                }
            }
        }
    }
}

fn today(clock: &str) -> String {
    format!("{}T{clock}:00Z", crate::rows::today())
}

pub fn page(s: &AppState, which: &str) {
    use serde_json::{from_value, json};
    match which {
        "status-pages" => {
            let pages = status_pages();
            show(s, Section::Status, 0, &Ops::Status(status::Page::Pages(pages)));
        }
        "maintenance" | "maintenance-window" | "maintenance-new" => {
            // The web harness's windows, their times from now.
            let at = |secs: i64| oncall::stamp(super::now() + secs);
            let win = |id: &str, title: &str, description: &str, strategy: &str, extra: serde_json::Value| {
                let mut w = json!({"id": id, "title": title, "description": description, "strategy": strategy, "active": true, "timezone": "Europe/London",
                    "starts": null, "ends": null, "startTime": "02:00", "endTime": "04:00", "weekdays": [], "daysOfMonth": [], "intervalDays": 7, "cron": "",
                    "durationMinutes": 120, "monitorIds": ["m1", "m2"], "version": 1, "on": false, "from": null, "to": null});
                for (k, v) in extra.as_object().cloned().unwrap_or_default() {
                    w[k] = v;
                }
                w
            };
            let list = vec![
                win(
                    "w1",
                    "NAS firmware update",
                    "Synology DSM 7.2.2 on nas-01",
                    "single",
                    json!({"starts": at(-1800), "ends": at(5400), "on": true, "from": at(-1800), "to": at(5400)}),
                ),
                win(
                    "w2",
                    "Weekly media restart",
                    "Restarts the media stack",
                    "recurring-weekday",
                    json!({"weekdays": [0], "from": at(86400 * 2), "to": at(86400 * 2 + 7200)}),
                ),
            ];
            let second = list[1].clone();
            show(s, Section::Status, 2, &Ops::Status(status::Page::Maintenance(list, status_monitors())));
            let form = match which {
                "maintenance-window" => Some(status::window_form(Some(&second), &status_monitors())),
                "maintenance-new" => Some(status::window_form(None, &status_monitors())),
                _ => None,
            };
            if let Some(f) = form {
                crate::forms::paint(s, &f, true);
                s.set_form_open(true);
            }
        }
        "incidents" => {
            // The web harness's incidents, opened minutes and hours ago.
            let ago = |mins: i64| oncall::stamp(super::now() - mins * 60);
            let list = from_value(json!([
                {"id": "i42", "number": 42, "title": "media-02 is offline", "severity": 1, "state": "triggered", "source": "alert", "signalCount": 3, "triggeredAt": ago(22)},
                {"id": "i41", "number": 41, "title": "Jellyfin answers 502 on the public address", "severity": 2, "state": "acknowledged", "source": "alert", "commander": "kim", "signalCount": 5, "triggeredAt": ago(60)},
                {"id": "i40", "number": 40, "title": "Disk on nas-01 above 90%", "severity": 3, "state": "investigating", "source": "alert", "commander": "kyle", "signalCount": 2, "triggeredAt": ago(240)}
            ]))
            .unwrap_or_default();
            show(s, Section::Incidents, 0, &Ops::Incidents(incidents::Page::List(list)));
        }
        "oncall-schedules" | "oncall-new" | "oncall-override" => {
            // The web harness's schedule, its shifts and override.
            let at = |secs: i64| oncall::stamp(super::now() + secs);
            let list: Vec<wmi_desktop_core::ops::OnCallSchedule> = from_value(json!([
                {"id": "s1", "name": "Infrastructure", "timezone": "Europe/London", "team": "Ops", "onCall": {"id": "u2", "name": "kim", "until": at(86400 * 3)}}
            ]))
            .unwrap_or_default();
            let shift = |user: &str, name: &str, a: i64, b: i64| oncall_shift(user, name, at(a * 86400), at(b * 86400));
            let chosen = oncall::Chosen {
                id: "s1".into(),
                shifts: vec![
                    shift("u2", "kim", -4, 3),
                    shift("u1", "kyle", 3, 5),
                    shift("u1", "kyle", 5, 6),
                    shift("u1", "kyle", 6, 10),
                    shift("u2", "kim", 10, 14),
                ],
                overrides: from_value(
                    json!([{"id": "o1", "userId": "u1", "username": "kyle", "starts": at(86400 * 5), "ends": at(86400 * 6), "reason": "Swap for holiday"}]),
                )
                .unwrap_or_default(),
            };
            let users = vec![json!({"id": "u1", "username": "kyle"}), json!({"id": "u2", "username": "kim"})];
            let form = match which {
                "oncall-new" => Some(oncall::schedule_form(&users)),
                "oncall-override" => list.first().map(|x| oncall::override_dialog(x, &users, true)),
                _ => None,
            };
            show(s, Section::Oncall, 1, &Ops::OnCall(oncall::Page::Schedules(list, Box::new(chosen), users)));
            if let Some(f) = form {
                crate::forms::paint(s, &f, true);
                s.set_form_open(true);
            }
        }
        "my-oncall" | "my-oncall-add" | "my-oncall-verify" => {
            let at = |secs: i64| oncall::stamp(super::now() + secs);
            let my: wmi_desktop_core::ops::MyOnCall = from_value(json!({
                "onCallNow": true,
                "shifts": [
                    {"layer": "Primary", "userId": "u2", "name": "kim", "starts": at(-86400 * 4), "ends": at(86400 * 3)},
                    {"layer": "Primary", "userId": "u2", "name": "kim", "starts": at(86400 * 10), "ends": at(86400 * 14)}
                ],
                "incidents": [
                    {"id": "i42", "number": 42, "title": "media-02 is offline", "severity": 1, "state": "triggered"},
                    {"id": "i41", "number": 41, "title": "Jellyfin answers 502 on the public address", "severity": 2, "state": "acknowledged"}
                ]
            }))
            .unwrap_or_default();
            let methods = vec![
                json!({"id": "cm1", "kind": "email", "label": "Work email", "hint": "k…@example.com", "verified": true}),
                json!({"id": "cm2", "kind": "ntfy", "label": "Phone", "hint": "ntfy.lan/kim-alerts", "verified": true}),
            ];
            let rules = json!({"high": [{"contactMethodId": "cm2", "delayMinutes": 0}, {"contactMethodId": "cm1", "delayMinutes": 5}], "low": [{"contactMethodId": "cm1", "delayMinutes": 15}]});
            let form = match which {
                "my-oncall-add" => Some(super::contacts::add_form("/api/me/contact-methods")),
                "my-oncall-verify" => Some(super::contacts::verify_form("/api/me/contact-methods", &methods[1])),
                _ => None,
            };
            show(s, Section::Oncall, 0, &Ops::OnCall(oncall::Page::Mine(Box::new(oncall::Mine { my, methods, rules, week: vec![], start: 0 }))));
            if let Some(f) = form {
                crate::forms::paint(s, &f, true);
                s.set_form_open(true);
            }
        }
        "oncall-policies" | "oncall-policy" | "oncall-new-policy" => {
            // The web harness's policy, as listed and as opened.
            let ep = json!({"id": "ep1", "name": "Infrastructure primary", "description": "Pages whoever is on call, then the team lead", "team": "Ops", "repeats": 2, "ackTimeoutMinutes": 30, "fallback": "admins",
                "steps": [{"position": 1, "delayMinutes": 10, "targets": [{"kind": "schedule", "id": "s1"}]}, {"position": 2, "delayMinutes": 15, "targets": [{"kind": "user", "id": "u1"}]}],
                "now": [{"position": 1, "delayMinutes": 10, "people": [{"id": "u2", "name": "kim", "schedule": "Infrastructure"}]}, {"position": 2, "delayMinutes": 15, "people": [{"id": "u1", "name": "kyle"}]}]});
            let list: Vec<wmi_desktop_core::ops::EscalationPolicy> = from_value(json!([ep])).unwrap_or_default();
            let schedules: Vec<wmi_desktop_core::ops::OnCallSchedule> =
                from_value(json!([{"id": "s1", "name": "Infrastructure", "timezone": "Europe/London", "team": "Ops"}])).unwrap_or_default();
            let open = if which == "oncall-policy" { list.first().cloned().map(Box::new) } else { None };
            let form = (which == "oncall-new-policy").then(|| oncall::policy_form(&schedules));
            show(s, Section::Oncall, 2, &Ops::OnCall(oncall::Page::Policies(list, schedules, open)));
            if let Some(f) = form {
                crate::forms::paint(s, &f, true);
                s.set_form_open(true);
            }
        }
        "backups" => show(s, Section::Backups, 0, &Ops::Backups(backups::Page::Overview(Box::new(super::bkoverview::demo())))),
        // The Policies and Repositories tabs, and a dialog or editor over
        // them (bk-policies:<which>, bk-repos:<which>).
        "bk-coverage" => show(s, Section::Backups, 5, &Ops::Backups(backups::Page::Coverage(Box::new(super::bkcoverage::demo())))),
        "bk-recovery" => show(s, Section::Backups, 3, &Ops::Backups(backups::Page::Recovery(Box::new(super::bkrecovery::demo())))),
        // The restore wizard over the Recovery tab (bk-wizard:<step>).
        w if w.starts_with("bk-wizard") => {
            show(s, Section::Backups, 3, &Ops::Backups(backups::Page::Recovery(Box::new(super::bkrecovery::demo()))));
            super::bkwizard::demo(s, w.split_once(':').map_or("", |x| x.1));
        }
        "bk-core" => show(s, Section::Backups, 6, &Ops::Backups(backups::Page::Core(Box::new(super::bkcore::demo())))),
        w if w.starts_with("bk-policies") => {
            let which = w.split_once(':').map_or("", |x| x.1);
            let d = super::bkpolicies::demo(s, which);
            show(s, Section::Backups, 1, &Ops::Backups(backups::Page::Policies(Box::new(d))));
            super::bkpolicies::demo_after(s, which);
        }
        w if w.starts_with("bk-repos") => {
            let which = w.split_once(':').map_or("", |x| x.1);
            let d = super::bkrepos::demo(s, which);
            show(s, Section::Backups, 4, &Ops::Backups(backups::Page::Repositories(Box::new(d))));
            super::bkrepos::demo_after(s, which);
        }
        // The Snapshots tab, and a dialog over it (bk-snapshots:<which>);
        // "restore" is the reviewed restore.
        w if w == "restore" || w.starts_with("bk-snapshots") => {
            let which = if w == "restore" { "review" } else { w.split_once(':').map_or("", |x| x.1) };
            let d = super::bksnapshots::demo(s, which);
            show(s, Section::Backups, 2, &Ops::Backups(backups::Page::Snapshots(Box::new(d))));
            super::bksnapshots::demo_after(s, which);
        }
        "status" | "status-incident" | "status-new-incident" => status_incidents(s, which),
        "incident" => {
            let incident: wmi_desktop_core::ops::Incident = serde_json::from_value(serde_json::json!({
                "id": "u142", "number": 142, "title": "GitLab is down", "severity": 2, "state": "triggered",
                "source": "alert \u{201c}gitlab-web down\u{201d}", "signalCount": 3, "triggeredAt": today("08:41"),
                "escalationPolicy": "Homelab default", "escalationPolicyId": "p", "escalationStep": 2,
                "nextEscalationAt": today("08:52"), "can": ["acknowledge", "resolve", "note"],
                "responders": [{"userId": "1", "username": "kyle"}, {"userId": "2", "username": "kim"}],
                "resources": [{"kind": "server", "id": "e1", "name": "docker-01"}, {"kind": "stack", "id": "s1", "name": "gitlab"}],
                "runbooks": [{"id": "r", "title": "GitLab recovery"}]
            }))
            .unwrap_or_default();
            let now: wmi_desktop_core::ops::OnCallNow = serde_json::from_value(serde_json::json!({"steps": [
                {"position": 1, "people": [{"id": "1", "name": "kyle"}]},
                {"position": 2, "people": [{"id": "2", "name": "kim"}]},
                {"position": 3, "people": [{"id": "t", "name": "Platform team"}]}
            ]}))
            .unwrap_or_default();
            let item =
                |at: &str, title: &str, outcome: &str| serde_json::json!({"at": today(at), "source": "", "kind": "event", "title": title, "outcome": outcome});
            let timeline: wmi_desktop_core::ops::Timeline = serde_json::from_value(serde_json::json!({"items": [
                item("08:47", "Paged kim by push and SMS", "escalation step 2"),
                item("08:46", "Signal: postgres-gitlab unhealthy", "merged in"),
                {"at": today("08:44"), "kind": "note", "title": "Note", "event": {"kind": "note", "actorName": "kyle", "body": "disk on docker-01 at 100%"}},
                item("08:42", "Paged kyle by push", "escalation step 1 · not acknowledged in 5 min"),
                item("08:41", "Triggered from alert gitlab-web down on docker-01", "")
            ]}))
            .unwrap_or_default();
            let d = incidents::Detail { incident, tab: incidents::DetailTab::Timeline(timeline), now, pages: vec![] };
            show(s, Section::Incident, 1, &Ops::Incidents(incidents::Page::Detail(Box::new(d))));
            s.set_list_selected(-1);
        }
        "oncall" => {
            use wmi_desktop_core::ops::{ActionItem, Incident, MyOnCall, OnCallSchedule, Shift};
            let start = super::now().div_euclid(86_400) * 86_400;
            let at = |d: i64, h: i64| oncall::stamp(start + d * 86_400 + h * 3600);
            let shift = |layer: &str, who: &str, id: &str, a: (i64, i64), b: (i64, i64)| Shift {
                layer: layer.into(),
                user_id: id.into(),
                name: who.into(),
                starts: at(a.0, a.1),
                ends: at(b.0, b.1),
            };
            let sched = |id: &str, name: &str| OnCallSchedule { id: id.into(), name: name.into(), ..Default::default() };
            let week = vec![
                (sched("s1", "Homelab primary"), vec![shift("l", "kyle", "me", (0, 0), (3, 9)), shift("l", "kim", "u2", (3, 9), (7, 0))]),
                (
                    sched("s2", "Homelab backup"),
                    vec![shift("l", "kim", "u2", (0, 0), (3, 9)), shift("l", "kyle", "me", (3, 9), (5, 9)), shift("override", "alex", "u3", (5, 9), (7, 0))],
                ),
                (sched("s3", "Business hours"), vec![shift("l", "alex", "u3", (0, 8), (4, 18)), shift("l", "alex", "u3", (6, 8), (7, 0))]),
            ];
            let my = MyOnCall {
                shifts: vec![
                    shift("s1", "Homelab primary", "me", (0, -1), (3, 9)),
                    shift("s2", "Homelab backup", "me", (3, 9), (5, 9)),
                    shift("s1", "Homelab primary", "me", (7, 9), (14, 9)),
                ],
                incidents: vec![Incident {
                    id: "u142".into(),
                    number: 142,
                    title: "GitLab is down".into(),
                    severity: 2,
                    state: "triggered".into(),
                    triggered_at: at(0, 0),
                    ..Default::default()
                }],
                action_items: vec![
                    ActionItem {
                        id: "a1".into(),
                        number: 139,
                        title: "Add disk alerts for docker-01".into(),
                        state: "open".into(),
                        created_at: at(-4, 0),
                        ..Default::default()
                    },
                    ActionItem {
                        id: "a2".into(),
                        number: 139,
                        title: "Document the GitLab restore".into(),
                        state: "open".into(),
                        created_at: at(-4, 0),
                        ..Default::default()
                    },
                ],
                on_call_now: true,
            };
            show(s, Section::Oncall, 0, &Ops::OnCall(oncall::Page::Mine(Box::new(oncall::Mine { my, methods: vec![], rules: json!({}), week, start }))));
            s.set_list_selected(-1);
        }
        "changes" => {
            let start = changes::week_of(super::now(), 0);
            let at = |d: i64, clock: &str| format!("{}T{clock}:00Z", crate::rows::date(start / 86_400 + d));
            let cal: wmi_desktop_core::ops::ChangeCalendar = serde_json::from_value(serde_json::json!({
                "events": [
                    {"id": "e1", "at": at(0, "09:12"), "label": "gitlab redeploy", "decision": "allow", "state": "succeeded"},
                    {"id": "e2", "at": at(0, "14:30"), "label": "image updates ×4", "decision": "allow", "state": "succeeded"},
                    {"id": "e3", "at": at(1, "08:44"), "label": "docker-01 restart", "decision": "block", "actor": "kim"},
                    {"id": "e4", "at": at(1, "22:00"), "label": "OS updates docker-02", "decision": "allow", "state": "succeeded"},
                    {"id": "e5", "at": at(2, "03:00"), "label": "backup restore test", "decision": "allow", "state": "succeeded"}
                ],
                "planned": [{"id": "p1", "source": "schedule", "class": "host-maintenance", "kind": "proxmox.update", "label": "Proxmox 9.1 upgrade",
                    "at": at(3, "20:00"), "until": at(3, "23:00"), "servers": ["pve-1", "pve-2", "pve-3"], "conflict": "block", "link": "#Proxmox"}],
                "freezes": [{"freezeId": "f", "title": "Weekend freeze", "mode": "block", "from": at(4, "18:00"), "to": at(7, "00:00")}]
            }))
            .unwrap_or_default();
            show(s, Section::Changes, 0, &Ops::Changes(changes::Page::Calendar(Box::new(changes::Week { cal, start }))));
            s.set_list_selected(-1);
        }
        "approvals" => {
            let ago = |mins: i64| oncall::stamp(super::now() - mins * 60);
            let ahead = |mins: i64| oncall::stamp(super::now() + mins * 60);
            let change: wmi_desktop_core::ops::Approval = serde_json::from_value(serde_json::json!({
                "id": "a12", "kind": "change", "title": "Restart docker-01 during the weekend freeze", "sourceName": "Change request #12",
                "description": "Resource: docker-01\nFreeze: Weekend freeze (block)\nReason: Disk is full; GitLab is down (#142)",
                "form": {"type": "object", "properties": {"passMinutes": {"type": "integer", "title": "Pass valid for", "enum": [60, 120, 240], "x-wmi-labels": ["1 hour", "2 hours", "4 hours"], "default": 120}}},
                "disallowSelf": true, "startedBy": "kim", "state": "waiting", "createdAt": ago(12), "expiresAt": ahead(240), "canRespond": true
            }))
            .unwrap_or_default();
            let runbook: wmi_desktop_core::ops::Approval = serde_json::from_value(serde_json::json!({
                "id": "a13", "kind": "runbook", "title": "Prune old images on all servers", "sourceName": "Runbook · Monthly cleanup, step 3",
                "startedBy": "Schedule", "state": "waiting", "createdAt": ago(120), "expiresAt": ahead(1320), "canRespond": true
            }))
            .unwrap_or_default();
            let deploy = wmi_desktop_core::models::TemplateDeployment {
                id: "d1".into(),
                state: "pending".into(),
                template_title: "Nextcloud".into(),
                environment: "docker-03".into(),
                name: "nextcloud".into(),
                requested_by: "alex".into(),
                created_at: ago(60),
                ..Default::default()
            };
            let first = approvals::Ask::Approval(Box::new(change.clone()));
            let page =
                approvals::Page { tab: 0, items: vec![first.clone(), approvals::Ask::Deploy(Box::new(deploy)), approvals::Ask::Approval(Box::new(runbook))] };
            show(s, Section::Approvals, 0, &Ops::Approvals(page));
            let fields = approvals::side(s, &first);
            s.set_list_side_form(super::model(fields.iter().map(super::Field::param).collect()));
        }
        // The same records the web harness serves (fleets-demo.json), with
        // the first row chosen, as the web shows it.
        "fleets" | "fleets-deployments" | "fleets-jobs" | "fleets-policies" => {
            let v: serde_json::Value = serde_json::from_str(include_str!("fleets-demo.json")).unwrap_or_default();
            let tab = match which {
                "fleets-deployments" => 1,
                "fleets-jobs" => 2,
                "fleets-policies" => 3,
                _ => 0,
            };
            let page = fleets::Page {
                tab,
                groups: from_value(v["groups"].clone()).unwrap_or_default(),
                deployments: from_value(v["deployments"].clone()).unwrap_or_default(),
                jobs: from_value(v["jobs"].clone()).unwrap_or_default(),
                policies: from_value(v["policies"].clone()).ok(),
                environments: v["environmentCount"].as_u64().unwrap_or(0) as usize,
            };
            show(s, Section::Fleets, tab, &Ops::Fleets(page.clone()));
            s.set_list_selected(0);
            fleets::side(s, &page, 0, None, None);
        }
        _ => {}
    }
}

/// The web harness's status page incidents, and a dialog over them.
fn status_incidents(s: &AppState, which: &str) {
    let at = |secs: i64| oncall::stamp(super::now() - secs);
    let upd = |id: i64, state: &str, body: &str, when: String, author: &str| StatusUpdate {
        id,
        state: state.into(),
        body: body.into(),
        at: when,
        author: author.into(),
    };
    let list = vec![
        StatusIncident {
            id: "si1".into(),
            title: "Jellyfin is slow to start streams".into(),
            style: "warning".into(),
            state: "identified".into(),
            pinned: true,
            page_ids: vec!["sp1".into()],
            monitor_ids: vec!["m1".into()],
            started_at: at(7200),
            version: 3,
            updates: vec![
                upd(2, "identified", "Transcoding is queued behind a library scan; we have paused the scan.", at(3600), "kyle"),
                upd(1, "investigating", "Streams take a minute to start. We are looking into it.", at(7200), "kyle"),
            ],
            ..Default::default()
        },
        StatusIncident {
            id: "si2".into(),
            title: "Mail delivery delayed".into(),
            style: "danger".into(),
            state: "resolved".into(),
            page_ids: vec!["sp1".into(), "sp2".into()],
            started_at: at(86400 * 3),
            resolved_at: Some(at(86400 * 3 - 5400)),
            version: 2,
            updates: vec![upd(4, "resolved", "Mail is flowing normally again.", at(86400 * 3 - 5400), "kim")],
            ..Default::default()
        },
    ];
    let pages = status_pages();
    let monitors = status_monitors();
    let first = list[0].clone();
    show(s, Section::Status, 1, &Ops::Status(status::Page::Incidents(list, pages.clone(), monitors.clone())));
    let form = match which {
        "status-incident" => Some(status::incident_form(&first, &pages, &monitors)),
        "status-new-incident" => Some(status::new_incident_form(&pages, &monitors)),
        _ => None,
    };
    if let Some(f) = form {
        crate::forms::paint(s, &f, true);
        s.set_form_open(true);
    }
}

/// The web harness's status pages.
fn status_pages() -> Vec<StatusPage> {
    let page = |id: &str, name: &str, title: &str, slug: &str, published: bool, n: i64| StatusPage {
        id: id.into(),
        name: name.into(),
        title: title.into(),
        slug: slug.into(),
        published,
        monitor_count: n,
        updated_at: oncall::stamp(super::now() - 86400 * 4),
        ..Default::default()
    };
    vec![page("sp1", "public", "Home Services", "home", true, 6), page("sp2", "internal", "Lab Status", "lab", false, 3)]
}

/// The web harness's monitors.
fn status_monitors() -> Vec<serde_json::Value> {
    ["Jellyfin", "Sonarr", "status.lan", "media-02 agent"]
        .iter()
        .enumerate()
        .map(|(i, n)| serde_json::json!({"id": format!("m{}", i + 1), "name": n}))
        .collect()
}

fn oncall_shift(user: &str, name: &str, starts: String, ends: String) -> wmi_desktop_core::ops::Shift {
    wmi_desktop_core::ops::Shift { layer: "Primary".into(), user_id: user.into(), name: name.into(), starts, ends }
}
