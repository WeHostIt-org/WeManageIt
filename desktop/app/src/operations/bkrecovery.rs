//! Backups' Recovery tab as the web's (web/src/modules/backups/recovery/
//! RecoveryPage.tsx and RecoveryMedia.tsx): the containers and machines
//! that come back whole, Recovery Media for bare-metal restores, and the
//! Virtual Machines note. The restore wizard opens over it.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};
use wemanageit::Client;

use crate::kube::{one, row, sec, t, two, Cx};
use crate::{App, AppState, KLine};

/// What the tab reads (GET /api/backup-recovery/items), and how many
/// Servers have an agent to test or restore on.
#[derive(Clone, Default)]
pub struct Data {
    pub items: Vec<Value>,
    pub servers: usize,
}

/// The Recovery Media form as being filled.
#[derive(Clone)]
struct Media {
    name: String,
    hours: usize,
    netboot: bool,
    kernel: String,
    initrd: String,
}

impl Default for Media {
    fn default() -> Self {
        Media { name: String::new(), hours: 1, netboot: false, kernel: String::new(), initrd: String::new() }
    }
}

thread_local! {
    static MEDIA: RefCell<Media> = RefCell::new(Media::default());
}

const HOURS: [(&str, i64); 3] = [("1 hour", 1), ("4 hours", 4), ("24 hours", 24)];
const SERVER: &str = "M2 2h20v8H2z M2 14h20v8H2z M6 6h.01 M6 18h.01";
const BOXES: &str = "M2.97 12.92A2 2 0 0 0 2 14.63v3.24a2 2 0 0 0 .97 1.71l3 1.8a2 2 0 0 0 2.06 0L12 19v-5.5l-5-3-4.03 2.42Z M7 16.5l-4.74-2.85 M7 16.5l5-3 M7 16.5v5.17 M12 13.5V19l3.97 2.38a2 2 0 0 0 2.06 0l3-1.8a2 2 0 0 0 .97-1.71v-3.24a2 2 0 0 0-.97-1.71L17 10.5l-5 3Z M17 16.5l-5-3 M17 16.5l4.74-2.85 M17 16.5v5.17 M7.97 4.42A2 2 0 0 0 7 6.13v4.37l5 3 5-3V6.13a2 2 0 0 0-.97-1.71l-3-1.8a2 2 0 0 0-2.06 0l-3 1.8Z M12 8L7.26 5.15 M12 8l4.74-2.85 M12 13.5V8";

fn s<'a>(v: &'a Value, k: &str) -> &'a str {
    v[k].as_str().unwrap_or("")
}

pub async fn fetch(client: &Client) -> wemanageit::Result<Data> {
    let (items, envs) = tokio::join!(client.call("GET", "/api/backup-recovery/items", &[], None), client.call("GET", "/api/environments", &[], None));
    let mut items = items?;
    super::catalog::scrub(&mut items);
    Ok(Data { items: items["items"].as_array().cloned().unwrap_or_default(), servers: envs.map(|e| agent_servers(&e)).unwrap_or(0) })
}

/// The web's agentServers: Servers reached through an agent.
fn agent_servers(envs: &Value) -> usize {
    envs.as_array().into_iter().flatten().filter(|e| s(e, "kind") == "agent" || s(e, "connection") == "agent").count()
}

/// The web workspace's bytes(): whole numbers from 10 up.
pub fn bytes(n: i64) -> String {
    let units = ["B", "KiB", "MiB", "GiB", "TiB"];
    let mut v = n.max(0) as f64;
    let mut i = 0;
    while v >= 1024.0 && i < units.len() - 1 {
        v /= 1024.0;
        i += 1;
    }
    if v >= 10.0 || i == 0 {
        format!("{} {}", v.round(), units[i])
    } else {
        format!("{v:.1} {}", units[i])
    }
}

fn test_words(st: &str) -> (i32, String) {
    match st {
        "passed" => (1, "Passed".into()),
        "failed" => (3, "Failed".into()),
        "" => (9, "Never tested".into()),
        other => (2, crate::rows::title_case(other)),
    }
}

/// Why an item cannot be tested here, if it cannot.
fn untestable(it: &Value, servers: usize) -> &'static str {
    if s(it, "mode") == "block" {
        "Tested by restoring onto a virtual machine"
    } else if servers == 0 {
        "No Server connected to test on"
    } else {
        ""
    }
}

fn line(kind: i32, text: impl Into<String>) -> KLine {
    KLine { kind, text: text.into().into(), ..Default::default() }
}

pub fn draw(st: &AppState, d: &Data, meta: &str) {
    let now = super::now();
    let items = &d.items;
    let count = |k: &str| items.iter().filter(|i| s(i, "kind") == k).count();
    let tested = items.iter().filter(|i| s(i, "testStatus") == "passed").count();
    let stat = |label: &str, value: String, detail: &str| crate::Stat { label: label.into(), value: value.into(), detail: detail.into(), tone: 0 };
    let mut bands = vec![];
    let mut strip = sec("rc-strip", 6, "");
    strip.stats = super::model(vec![
        stat("Containers", count("container").to_string(), "captured whole"),
        stat("Machines", count("machine").to_string(), "imaged for bare metal"),
        stat("Restore-tested", format!("{tested} of {}", items.len()), "last test passed"),
        stat("Recovery points", items.iter().map(|i| i["points"].as_i64().unwrap_or(0)).sum::<i64>().to_string(), ""),
    ]);
    bands.push(one(strip));
    if items.is_empty() {
        let mut e = sec("rc-empty", 14, "Nothing to restore whole yet");
        e.note = "Add a container or whole machine source to a backup policy under Policies. Files and volumes restore from Snapshots.".into();
        let mut p = sec("rc-items", 2, "Containers and Machines");
        p.meta = "Restore to the same or another Server, or to new hardware".into();
        bands.push(one(p));
        bands.push(one(e));
    } else {
        let rows = items
            .iter()
            .map(|it| {
                let machine = s(it, "kind") == "machine";
                let tag = if !machine {
                    "Container"
                } else if s(it, "mode") == "block" {
                    "Disk images"
                } else {
                    "Machine"
                };
                let policies: Vec<&str> = it["policies"].as_array().into_iter().flatten().filter_map(Value::as_str).collect();
                let mut name = t("");
                name.lines = super::model(vec![
                    KLine { kind: 5, text: s(it, "name").into(), sub: tag.into(), icon: if machine { SERVER } else { BOXES }.into(), ..Default::default() },
                    line(
                        3,
                        format!(
                            "{}{} · {}",
                            if machine { "Machine " } else { "On " },
                            s(it, "host"),
                            if policies.is_empty() { "imported".into() } else { policies.join(", ") }
                        ),
                    ),
                ]);
                let (tone, words) = test_words(s(it, "testStatus"));
                let mut test = t("");
                let mut lines = vec![KLine { kind: 2, tone, text: words.into(), ..Default::default() }];
                if !s(it, "testedAt").is_empty() {
                    lines.push(line(3, crate::infra::ago(s(it, "testedAt"), now)));
                }
                let why = untestable(it, d.servers);
                if !why.is_empty() {
                    lines.push(line(3, why));
                }
                test.lines = super::model(lines);
                let mut actions = t("");
                actions.button = "Restore…".into();
                actions.button2 = "Test Restore".into();
                actions.plain2 = true;
                actions.lead = "M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8 M3 3v5h5".into();
                actions.lead2 = "M10 2v7.31 M14 9.3V1.99 M8.5 2h7 M14 9.3a6.5 6.5 0 1 1-4 0 M5.52 16h12.96".into();
                row(vec![
                    name,
                    t(crate::infra::ago(s(it, "latest"), now)).sub(bytes(it["bytes"].as_i64().unwrap_or(0))),
                    t(it["points"].as_i64().unwrap_or(0).to_string()),
                    test,
                    actions,
                ])
            })
            .collect();
        let mut p = crate::kube::table(
            sec("rc-items", 0, "Containers and Machines"),
            &["Name", "Newest point", "Points", "Restore test", ""],
            &[0.34, 0.14, 0.1, 0.18, 0.24],
            rows,
        );
        p.meta = "Restore to the same or another Server, or to new hardware".into();
        bands.push(one(p));
    }
    bands.push(two(media_panel(), vms_panel(), 0.62));
    crate::panels::show(st, "backup-recovery", meta, vec![], bands);
}

fn media_panel() -> crate::KSec {
    let m = MEDIA.with(|m| m.borrow().clone());
    let step = |n: &str, lead: &str, rest: &str| {
        let mut r = row(vec![t(n).sub(lead), t(rest)]);
        r.kind = 7;
        r
    };
    let mut name = row(vec![t("Recovery Server name").sub("recovery-web-01").sub2(m.name.clone()), t("Default: recovery- and the time.")]);
    name.kind = 1;
    let mut hours = row(vec![t("Valid for")]);
    hours.kind = 2;
    hours.options = super::model(HOURS.iter().map(|h| h.0.into()).collect::<Vec<slint::SharedString>>());
    hours.pick = m.hours as i32;
    let mut netboot = row(vec![t("Netboot Addresses (Optional)")]);
    netboot.kind = 5;
    netboot.on = m.netboot;
    let mut rows = vec![
        step(
            "1.",
            "Boot the machine to rebuild",
            "from any live Linux: Debian Live, an Ubuntu live session or SystemRescue, from USB, an ISO in the hypervisor, or the network.",
        ),
        step(
            "2.",
            "Run the command below in it.",
            "It downloads the agent from this Core and starts it in recovery mode, in memory. Nothing is installed on the disks.",
        ),
        step(
            "3.",
            "Restore a machine",
            "from the list above and choose the recovery Server it enrols as. Its disks are mapped, reviewed and only then erased.",
        ),
        name,
        hours,
        netboot,
    ];
    let mut widths = vec![0.0, -2.0, 1.0, -2.0, 2.0, -2.0, 3.0, 4.0, 5.0, -2.0];
    if m.netboot {
        let mut k = row(vec![t("Live kernel URL").sub("https://boot.example.org/live/vmlinuz").sub2(m.kernel.clone())]);
        k.kind = 1;
        let mut i = row(vec![t("Live initrd URL").sub("https://boot.example.org/live/initrd.img").sub2(m.initrd.clone())]);
        i.kind = 1;
        rows.push(k);
        rows.push(i);
        widths.extend([6.0, 7.0]);
    }
    let mut p = sec("rc-media", 7, "Recovery Media");
    p.meta = "For bare-metal restores".into();
    p.rows = super::model(rows);
    p.widths = super::model(widths);
    let mut create = crate::kube::act("rc-create", "Create Recovery Command", false);
    create.lead = "M12 2a10 10 0 1 0 0 20a10 10 0 1 0 0-20z M6 12c0-1.7.7-3.2 1.8-4.2 M12 10a2 2 0 1 0 0 4a2 2 0 1 0 0-4z M18 12c0 1.7-.7 3.2-1.8 4.2".into();
    p.buttons = super::model(vec![create]);
    p.menu = true;
    p
}

fn vms_panel() -> crate::KSec {
    let mut p = sec("rc-vms", 7, "Virtual Machines");
    // The menu path in bold, as the web's.
    let mut words = row(vec![
        t("A Server that is a Proxmox VE guest can also be imaged by its hypervisor: a vzdump snapshot backup, application-consistent with the QEMU guest agent, restored as a new guest or over the stopped original. Use "),
        t("Infrastructure → Proxmox → Backups"),
        t("; Verify restores it into a temporary guest, which is a real boot test."),
    ]);
    words.kind = 30;
    p.rows = super::model(vec![words]);
    p.widths = super::model(vec![0.0, -2.0]);
    p
}

/// A click: Restore… or the name opens the wizard, Test Restore queues a
/// test, Create Recovery Command shows the one-time command.
pub fn act(app: &Rc<App>, d: &Data, sid: &str, id: &str, row: i32) {
    let it = d.items.get(row.max(0) as usize).cloned().unwrap_or(Value::Null);
    match (sid, id) {
        ("rc-items", "link" | "cell-button") => super::bkwizard::open(app, it),
        ("rc-items", "cell-button2") => {
            if !untestable(&it, d.servers).is_empty() {
                app.summary(untestable(&it, d.servers));
                return;
            }
            let kind = s(&it, "kind").to_string();
            let path = wemanageit::path(&format!("/api/backup-snapshots/{{id}}/{kind}-test"), &[("id", s(&it, "latestId"))]);
            let body = if kind == "container" { json!({"window": 30}) } else { json!({}) };
            let Some(client) = app.client() else { return };
            app.rt.spawn(async move {
                let job = client.call("POST", &path, &[], Some(body)).await;
                crate::on_ui(move |app, _| match job {
                    Ok(j) => app.show_job(&super::backups::job(s(&j, "id"), "Test Restore")),
                    Err(e) => app.summary(crate::pages::explain(&e)),
                });
            });
        }
        ("rc-media", "toggle") => {
            MEDIA.with(|m| {
                let mut m = m.borrow_mut();
                m.netboot = !m.netboot;
            });
            app.render();
        }
        (_, "rc-create") => create_media(app),
        _ => {}
    }
}

fn create_media(app: &Rc<App>) {
    let m = MEDIA.with(|m| m.borrow().clone());
    let Some(client) = app.client() else { return };
    let body = json!({"method": "recovery", "core": client.base_url(), "name": m.name.trim(), "hours": HOURS[m.hours.min(2)].1,
        "kernel": m.kernel.trim(), "initrd": m.initrd.trim(), "tags": []});
    app.summary("Creating the recovery command…");
    app.rt.spawn(async move {
        let made = client.call("POST", "/api/agents/install", &[], Some(body)).await;
        crate::on_ui(move |app, _| match made {
            Ok(v) => {
                let until = super::incoverview::us_long(s(&v, "expiresAt"));
                let note = format!(
                    "The recovery Server enrols as {}. The key works once, until {until}. Run the command in the live system; for netboot with iPXE, chain this script after it from your boot server.",
                    s(&v, "name")
                );
                let mut text = s(&v, "command").to_string();
                if !s(&v, "ipxe").is_empty() {
                    text = format!("{text}\n\n# iPXE script\n{}", s(&v, "ipxe"));
                }
                app.summary("");
                app.reveal_secret("Recovery Command", &note, text);
            }
            Err(e) => app.summary(format!("Not created: {}", crate::pages::explain(&e))),
        });
    });
}

/// The Valid for choice.
pub fn pick(sid: &str, id: &str, i: i32) {
    if sid == "rc-media" && id == "row-4" {
        MEDIA.with(|m| m.borrow_mut().hours = i.clamp(0, 2) as usize);
    }
}

/// Typing in the Recovery Media form.
pub fn edit(sid: &str, row: i32, text: &str) {
    if sid != "rc-media" {
        return;
    }
    MEDIA.with(|m| {
        let mut m = m.borrow_mut();
        match row {
            3 => m.name = text.into(),
            6 => m.kernel = text.into(),
            7 => m.initrd = text.into(),
            _ => {}
        }
    });
}

/// The web harness's items, for screenshots.
pub fn demo() -> Data {
    let now = super::now();
    let ago = |x: i64| super::oncall::stamp(now - x);
    const GIB: f64 = 1024.0 * 1024.0 * 1024.0;
    let items = vec![
        json!({"kind": "container", "name": "jellyfin", "host": "nas-01", "policies": ["Media library"], "points": 42, "latest": ago(5 * 3600), "latestId": "sn3", "bytes": (2.1 * GIB) as i64, "testStatus": "passed", "testedAt": ago(2 * 86400)}),
        json!({"kind": "container", "name": "postgres", "host": "media-02", "policies": ["App databases"], "points": 28, "latest": ago(72 * 3600), "latestId": "sp1", "bytes": (1.4 * GIB) as i64, "testStatus": "failed", "testedAt": ago(3 * 86400)}),
        json!({"kind": "machine", "name": "nas-01", "host": "nas-01", "policies": ["Docker volumes"], "points": 6, "latest": ago(26 * 3600), "latestId": "sm1", "bytes": (18.6 * GIB) as i64, "mode": "filesystem", "testStatus": "", "testedAt": null}),
    ];
    MEDIA.with(|m| *m.borrow_mut() = Media::default());
    Data { items, servers: 2 }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn sizes_and_tests_as_the_web() {
        assert_eq!(bytes((18.6 * 1024.0 * 1024.0 * 1024.0) as i64), "19 GiB");
        assert_eq!(bytes((2.1 * 1024.0 * 1024.0 * 1024.0) as i64), "2.1 GiB");
        assert_eq!(bytes(512), "512 B");
        assert_eq!(test_words(""), (9, "Never tested".into()));
        assert_eq!(untestable(&json!({"mode": "block"}), 3), "Tested by restoring onto a virtual machine");
    }
}
