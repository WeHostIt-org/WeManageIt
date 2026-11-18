//! Sample Operations pages for `--demo` (no server): the same headings,
//! side panes and rows the pages draw from live data.

use slint::{ModelRc, SharedString, VecModel};
use wmi_desktop_core::ops::{
    BackupAttention, BackupDashboard, BackupRecentRun, BackupTrendDay, LastTest, RestorePlan, Snapshot, SnapshotHold, SnapshotPage, StatusIncident, StatusPage,
    StatusUpdate,
};

use super::{backups, columns, heading, incidents, restore, status, Ops};
use crate::{AppState, Section, TableRow};

/// The demo pages this module draws.
pub const PAGES: [&str; 4] = ["backups", "restore", "status", "incident"];

/// Shows a page with its heading, tab, side pane and rows.
fn show(s: &AppState, section: Section, tab: i32, ops: &Ops) {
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
        Ops::Status(p) => status::rows(p, &keep, &mut visible, &mut table),
        Ops::Incidents(p) => incidents::rows(s, p, &keep, &mut visible, &mut table),
    }
    s.set_list_summary(format!("{} shown · updated live", table.len()).into());
    s.set_list_rows(crate::rows::model(table));
    s.set_list_selected(0);
    s.set_section(section);
}

fn today(clock: &str) -> String {
    format!("{}T{clock}:00Z", crate::rows::today())
}

pub fn page(s: &AppState, which: &str) {
    match which {
        "backups" => {
            let run = |id: &str, policy: &str, server: &str, trigger: &str, status: &str, at: String, mins: i64, added: i64| BackupRecentRun {
                id: id.into(),
                policy_id: id.into(),
                policy_name: policy.into(),
                server: server.into(),
                trigger: trigger.into(),
                status: status.into(),
                finished_at: if status == "running" {
                    None
                } else {
                    super::secs(&at).map(|x| crate::rows::date((x + mins * 60) / 86_400) + &format!("T{}Z", clock_after(&at, mins)))
                },
                started_at: at,
                job_id: format!("j-{id}"),
                bytes_added: added,
                ..Default::default()
            };
            let trend = [9, 7, 8, 6, 8, 9, 7]
                .iter()
                .enumerate()
                .map(|(i, n)| BackupTrendDay { day: format!("d{i}"), succeeded: *n, failed: i64::from(i == 6), ..Default::default() })
                .collect();
            let d = BackupDashboard {
                policies: 9,
                enabled_policies: 8,
                servers: 5,
                repositories: 2,
                snapshots: 412,
                stored_bytes: 1_840_000_000_000,
                trend,
                recent: vec![
                    run("r1", "nextcloud-data", "docker-02", "schedule", "failed", today("03:00"), 1, 0),
                    run("r2", "gitlab", "docker-01", "schedule", "succeeded", today("02:30"), 6, 1_800_000_000),
                    run("r3", "vaultwarden", "docker-02", "manual", "succeeded", today("01:14"), 0, 4_100_000),
                    run("r4", "authentik-db", "docker-01", "schedule", "succeeded", today("01:00"), 0, 22_000_000),
                    run("r5", "proxmox-configs", "pve-1", "schedule", "running", today("01:52"), 2, 0),
                ],
                attention: vec![
                    BackupAttention {
                        policy_id: "p1".into(),
                        policy_name: "nextcloud-data".into(),
                        reason: "Last run failed: repository locked".into(),
                        ..Default::default()
                    },
                    BackupAttention {
                        policy_id: "p2".into(),
                        policy_name: "media-archive".into(),
                        reason: "Overdue: no successful run in 3 days".into(),
                        ..Default::default()
                    },
                    BackupAttention { policy_id: "p3".into(), policy_name: "gitlab".into(), reason: "No restore test in 30 days".into(), ..Default::default() },
                ],
            };
            show(s, Section::Backups, 0, &Ops::Backups(backups::Page::Overview(Box::new(d))));
        }
        "restore" => {
            let snap = |id: &str, short: &str, at: String, bytes: i64, files: i64, tested: bool, held: bool| Snapshot {
                id: id.into(),
                snapshot: format!("{short}5e7d0c1b"),
                repository_name: "b2-homelab".into(),
                time: at.clone(),
                host: "docker-02".into(),
                paths: vec!["/srv/vaultwarden/data".into()],
                bytes,
                files,
                policy_name: "vaultwarden".into(),
                last_test: tested.then(|| LastTest { status: "passed".into(), at: at.clone() }),
                hold: held.then(|| SnapshotHold { reason: "audit".into(), by: "kyle".into(), expires_at: None }),
                ..Default::default()
            };
            let page = SnapshotPage {
                items: vec![
                    snap("s1", "a41f9c02", today("01:14"), 212_000_000, 1482, true, false),
                    snap("s2", "77be01d4", today("00:00"), 208_000_000, 1479, false, true),
                ],
                ..Default::default()
            };
            show(s, Section::Backups, 2, &Ops::Backups(backups::Page::Snapshots(Box::new(page))));
            let plan: RestorePlan = serde_json::from_value(serde_json::json!({
                "id": "p", "server": "docker-02", "destination": "original", "origin": true, "confirm": "a41f9c02",
                "plan": {"restored": 1451, "updated": 31, "unchanged": 0, "bytes": 212_000_000i64},
                "sources": [{"path": "/srv/vaultwarden/data", "status": "planned", "files": 1482, "bytes": 212_000_000i64}]
            }))
            .unwrap_or_default();
            s.set_restore_title("Restore Snapshot a41f9c02".into());
            s.set_restore_servers(super::model(vec!["docker-02 (where it was made)".into(), "docker-03".into()]));
            s.set_restore_destinations(super::model(vec!["Original location".into(), "Another folder".into()]));
            s.set_restore_overwrites(super::model(vec!["Replace changed files".into(), "Keep newer files".into()]));
            s.set_restore_overwrite(1);
            s.set_restore_paths("/srv/vaultwarden/data".into());
            s.set_restore_plan(restore::plan_text(&plan).into());
            s.set_restore_word("a41f9c02".into());
            s.set_restore_step(1);
            s.set_restore_open(true);
        }
        "status" => {
            let page = |id: &str, name: &str| StatusPage { id: id.into(), name: name.into(), slug: id.into(), published: true, ..Default::default() };
            let pages = vec![page("public", "Public Status"), page("internal", "Internal Services")];
            let upd = |id: i64, state: &str, body: &str, at: String| StatusUpdate { id, state: state.into(), body: body.into(), at, author: "kyle".into() };
            let inc = |id: &str, title: &str, state: &str, at: String, updates: Vec<StatusUpdate>| StatusIncident {
                id: id.into(),
                title: title.into(),
                style: "warning".into(),
                state: state.into(),
                page_ids: vec!["public".into()],
                started_at: at,
                updates,
                ..Default::default()
            };
            let list = vec![
                inc(
                    "i1",
                    "Nextcloud uploads failing",
                    "identified",
                    today("08:12"),
                    vec![
                        upd(2, "identified", "The storage volume on docker-02 is full; we are moving old previews off it.", today("08:40")),
                        upd(1, "investigating", "Uploads to Nextcloud are failing for some people. We are looking into it.", today("08:12")),
                    ],
                ),
                inc(
                    "i2",
                    "Slow Git pushes",
                    "monitoring",
                    today("06:05"),
                    vec![upd(3, "monitoring", "A fix is in; we are watching push times.", today("07:00"))],
                ),
                inc("i3", "Mail delivery delayed", "resolved", today("01:30"), vec![upd(4, "resolved", "Mail is flowing normally again.", today("02:10"))]),
            ];
            let first = list[0].clone();
            show(s, Section::Status, 1, &Ops::Status(status::Page::Incidents(list, pages)));
            let fields = status::incident_side(s, &first);
            s.set_list_side_form(super::model(fields.iter().map(super::Field::param).collect()));
        }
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
        _ => {}
    }
}

/// The clock `mins` minutes after `at`, as `HH:MM:SS`.
fn clock_after(at: &str, mins: i64) -> String {
    let x = super::secs(at).unwrap_or(0) + mins * 60;
    let d = x.rem_euclid(86_400);
    format!("{:02}:{:02}:{:02}", d / 3600, d / 60 % 60, d % 60)
}
