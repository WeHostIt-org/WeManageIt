//! Sample Operations pages for `--demo` (no server): the same headings,
//! side panes and rows the pages draw from live data.

use slint::{ModelRc, SharedString, VecModel};
use wmi_desktop_core::ops::{
    BackupAttention, BackupDashboard, BackupRecentRun, BackupTrendDay, LastTest, RestorePlan, Snapshot, SnapshotHold, SnapshotPage, StatusIncident, StatusPage,
    StatusUpdate,
};

use super::{approvals, backups, changes, columns, fleets, heading, incidents, oncall, restore, status, Ops};
use crate::{AppState, Section, TableRow};

/// The demo pages this module draws.
pub const PAGES: [&str; 12] =
    ["backups", "restore", "status", "incident", "oncall", "changes", "approvals", "fleets", "status-pages", "maintenance", "oncall-schedules", "incidents"];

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
    if let Some((tab, ops)) = super::catalog::demo(s, which) {
        show(s, Section::Catalog, tab, &ops);
        let Ops::Catalog(p) = &ops else { return };
        let look = crate::forms::look(p.spec.slug, tab);
        if look.is_some_and(|l| l.edit.is_some()) {
            s.set_list_selected(-1);
        } else {
            super::catalog::demo_side(s, &ops);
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
            let pages = from_value(json!([
                {"id": "p1", "name": "Home Services", "slug": "home", "published": true, "monitorCount": 6, "updatedAt": "2026-11-18T09:12:00Z"},
                {"id": "p2", "name": "Lab Status", "slug": "lab", "published": false, "monitorCount": 2, "updatedAt": "2026-11-12T16:40:00Z"}
            ]))
            .unwrap_or_default();
            show(s, Section::Status, 0, &Ops::Status(status::Page::Pages(pages)));
        }
        "maintenance" => {
            let list = from_value(json!([
                {"id": "w1", "title": "NAS firmware update", "strategy": "single", "active": true, "starts": "2026-11-20T08:00:00Z", "ends": "2026-11-20T12:00:00Z"},
                {"id": "w2", "title": "Weekly media restart", "strategy": "recurring-weekday", "active": true, "startTime": "02:00", "endTime": "04:00", "weekdays": [0]}
            ]))
            .unwrap_or_default();
            show(s, Section::Status, 2, &Ops::Status(status::Page::Maintenance(list)));
        }
        "incidents" => {
            let list = from_value(json!([
                {"id": "i42", "number": 42, "title": "Disk 94% on backup-03", "severity": 1, "state": "triggered", "source": "alert", "triggeredAt": "2026-11-20T07:12:00Z"},
                {"id": "i41", "number": 41, "title": "media-02 is offline", "severity": 2, "state": "acknowledged", "source": "agent", "triggeredAt": "2026-11-20T06:30:00Z"},
                {"id": "i40", "number": 40, "title": "Deploying media failed", "severity": 3, "state": "investigating", "source": "manual", "triggeredAt": "2026-11-19T22:05:00Z"}
            ]))
            .unwrap_or_default();
            show(s, Section::Incidents, 0, &Ops::Incidents(incidents::Page::List(list)));
        }
        "oncall-schedules" => {
            let list = from_value(json!([
                {"id": "s1", "name": "Infrastructure", "timezone": "Europe/London", "team": "Ops", "onCall": {"name": "kim"}},
                {"id": "s2", "name": "Homelab backup", "timezone": "Europe/Berlin", "team": "Home"}
            ]))
            .unwrap_or_default();
            show(s, Section::Oncall, 1, &Ops::OnCall(oncall::Page::Schedules(list)));
        }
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
            show(s, Section::Oncall, 0, &Ops::OnCall(oncall::Page::Mine(Box::new(oncall::Mine { my, week, start }))));
            s.set_list_selected(-1);
        }
        "changes" => {
            let start = changes::monday(super::now(), 0);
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
        "fleets" => {
            let ago = |mins: i64| oncall::stamp(super::now() - mins * 60);
            let ids =
                |prefix: &str, n: usize| (1..=n).map(|i| serde_json::json!({"id": format!("{prefix}{i}"), "name": format!("{prefix}{i}")})).collect::<Vec<_>>();
            let edge = vec![
                serde_json::json!({"id": "eb1", "name": "edge-ber-1", "edge": true}),
                serde_json::json!({"id": "eb2", "name": "edge-ber-2", "edge": true}),
                serde_json::json!({"id": "em1", "name": "edge-muc-1", "edge": true}),
                serde_json::json!({"id": "em2", "name": "edge-muc-2", "edge": true}),
            ];
            let page: fleets::Page = fleets::Page {
                tab: 1,
                groups: serde_json::from_value(serde_json::json!([
                    {"id": "g1", "name": "Edge sites", "kind": "edge", "purpose": "site", "matchTags": ["edge"], "members": edge, "updatedAt": ago(3000), "updatedBy": "kyle"},
                    {"id": "g2", "name": "Lab", "purpose": "stage", "members": ids("lab-", 5), "updatedAt": ago(9000), "updatedBy": "alex"},
                    {"id": "g3", "name": "Production", "purpose": "stage", "matchTags": ["prod"], "members": ids("docker-0", 6), "updatedAt": ago(20000)},
                    {"id": "g4", "name": "Customer Acme", "purpose": "customer", "members": ids("acme-", 2), "updatedAt": ago(40000)}
                ]))
                .unwrap_or_default(),
                deployments: serde_json::from_value(serde_json::json!([
                    {"id": "d1", "name": "node-exporter", "project": "node-exporter", "groupIds": ["g1"], "source": "git", "file": "main", "commit": "4f2a91c0",
                     "autoReconcile": true, "targets": [{"environmentId": "eb1", "environment": "edge-ber-1", "state": "succeeded", "deployedAt": ago(200), "deployedBy": "kyle"}]},
                    {"id": "d2", "name": "promtail", "project": "promtail", "groupIds": ["g1", "g2"], "source": "inline",
                     "targets": [{"environmentId": "eb1", "environment": "edge-ber-1", "state": "succeeded", "deployedAt": ago(800), "deployedBy": "GitOps"}]},
                    {"id": "d3", "name": "watchtower", "project": "watchtower", "groupIds": ["g2"], "environmentIds": [], "source": "inline",
                     "targets": [{"environmentId": "lab-1", "environment": "lab-1", "state": "failed", "deployedAt": ago(4000), "deployedBy": "alex"}]}
                ]))
                .unwrap_or_default(),
                jobs: serde_json::from_value(serde_json::json!([
                    {"id": "j1", "name": "Rotate logs", "description": "Trim /var/log on every Edge server", "schedule": "0 3 * * *", "timezone": "UTC", "enabled": true,
                     "nextRun": ago(-600), "groupIds": ["g1"], "lastRun": {"id": "r1", "trigger": "schedule", "actor": "Schedule", "startedAt": ago(840), "targets": []}},
                    {"id": "j2", "name": "Collect diagnostics", "groupIds": ["g2"], "enabled": true}
                ]))
                .unwrap_or_default(),
                policies: serde_json::from_value(serde_json::json!([
                    {"id": "p1", "name": "Approved registries", "enforce": true, "groupIds": ["g1"], "checkedAt": ago(30),
                     "report": {"environments": 4, "compliant": 4, "drift": [{"deploymentId": "d1", "deployment": "node-exporter", "environmentId": "eb1", "environment": "edge-ber-1", "state": "changed"}]}},
                    {"id": "p2", "name": "Required labels", "groupIds": ["g2"]}
                ]))
                .ok(),
            };
            let plan: wmi_desktop_core::fleets::FleetPlan = serde_json::from_value(serde_json::json!({"commit": "4f2a91c0", "targets": [
                {"environmentId": "eb1", "environment": "edge-ber-1", "action": "update", "diff": "- image: prom/node-exporter:v1.8.1\n+ image: prom/node-exporter:v1.8.2\n"},
                {"environmentId": "eb2", "environment": "edge-ber-2", "action": "unchanged"},
                {"environmentId": "em1", "environment": "edge-muc-1", "action": "blocked", "missing": ["SITE_ID"]},
                {"environmentId": "em2", "environment": "edge-muc-2", "action": "unchanged"}
            ]}))
            .unwrap_or_default();
            let first = page.deployments.first().cloned().unwrap_or_default();
            let _ = (first, plan);
            show(s, Section::Fleets, 0, &Ops::Fleets(page));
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
