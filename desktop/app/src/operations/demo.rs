//! Sample Operations pages for `--demo` (no server): the same headings,
//! side panes and rows the pages draw from live data.

use slint::{ModelRc, SharedString, VecModel};
use wmi_desktop_core::ops::{BackupAttention, BackupDashboard, BackupRecentRun, BackupTrendDay, LastTest, RestorePlan, Snapshot, SnapshotHold, SnapshotPage};

use super::{backups, columns, heading, restore, Ops};
use crate::{AppState, Section, TableRow};

/// The demo pages this module draws.
pub const PAGES: [&str; 2] = ["backups", "restore"];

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
        _ => {}
    }
}

/// The clock `mins` minutes after `at`, as `HH:MM:SS`.
fn clock_after(at: &str, mins: i64) -> String {
    let x = super::secs(at).unwrap_or(0) + mins * 60;
    let d = x.rem_euclid(86_400);
    format!("{:02}:{:02}:{:02}", d / 3600, d / 60 % 60, d % 60)
}
