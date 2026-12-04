//! Backups' Core Database tab as the web's (CoreDatabase in
//! web/src/modules/backups/Backups.tsx): the snapshots of Core's own
//! database kept on Core, Back Up Now, Retention and how to restore.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};
use wemanageit::Client;

use crate::kube::{one, row, sec, t, two, Cx};
use crate::{App, AppState};

/// What the tab reads (GET /api/backups).
#[derive(Clone, Default)]
pub struct Data {
    pub d: Value,
}

thread_local! {
    /// Snapshots to keep, as being typed.
    static RETENTION: RefCell<String> = const { RefCell::new(String::new()) };
}

fn s<'a>(v: &'a Value, k: &str) -> &'a str {
    v[k].as_str().unwrap_or("")
}

pub async fn fetch(client: &Client) -> wemanageit::Result<Data> {
    let mut d = client.call("GET", "/api/backups", &[], None).await?;
    super::catalog::scrub(&mut d);
    RETENTION.with(|r| *r.borrow_mut() = d["settings"]["retention"].as_i64().unwrap_or(14).to_string());
    Ok(Data { d })
}

/// The web's toLocaleDateString and toLocaleTimeString (en-US).
fn date_and_time(at: &str) -> (String, String) {
    let long = super::incoverview::us_long(at);
    match long.split_once(", ") {
        Some((d, t)) => (d.to_string(), t.to_string()),
        None => (long, String::new()),
    }
}

const DOWNLOAD: &str = "M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4 M7 10l5 5 5-5 M12 15V3";
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2";

fn trigger(t: &str) -> &'static str {
    match t {
        "manual" => "Back up now",
        "procedure" => "Procedure",
        "cli" => "CLI",
        _ => "Copied in",
    }
}

pub fn draw(st: &AppState, data: &Data, meta: &str) {
    let d = &data.d;
    let mut bands = vec![];
    if !super::backups::policies() {
        bands.push(one(crate::kube::notice(&super::backups::not_included(), 0)));
    }
    let mut bar = sec("core-bar", 11, "");
    bar.note = "Compressed snapshots of Core's database: every resource, setting, credential and history entry.".into();
    let mut now_button = crate::kube::act("core-now", "Back Up Now", true);
    now_button.lead = "M3 5a9 3 0 1 0 18 0a9 3 0 1 0 -18 0 M3 5v14a9 3 0 0 0 18 0V5 M3 12a9 3 0 0 0 18 0".into();
    bar.buttons = super::model(vec![now_button]);
    bands.push(one(bar));
    let snaps: Vec<Value> = d["snapshots"].as_array().cloned().unwrap_or_default();
    let schedules: Vec<&Value> = d["schedules"].as_array().into_iter().flatten().filter(|x| x["enabled"].as_bool() == Some(true)).collect();
    let card = |label: &str, value: String, detail: String| crate::Stat { label: label.into(), value: value.into(), detail: detail.into(), tone: 0 };
    let latest = snaps.first();
    let (day, time) = latest.map(|l| date_and_time(s(l, "created"))).unwrap_or_default();
    let mut summary = sec("core-summary", 18, "");
    summary.stats = super::model(vec![
        card(
            "Latest snapshot",
            latest.map_or("—".into(), |_| day),
            latest.map_or("No snapshot yet".into(), |l| format!("{time} · {}", super::bkoverview::size(l["size"].as_i64().unwrap_or(0)))),
        ),
        card("Kept on Core", snaps.len().to_string(), format!("Newest {} kept in {}", d["settings"]["retention"].as_i64().unwrap_or(0), s(d, "directory"))),
        card(
            "Schedule",
            if schedules.is_empty() { "Off".into() } else { "On".into() },
            match schedules.first() {
                Some(x) => format!("{}: next {}", s(x, "name"), super::incoverview::us_long(s(x, "nextRun"))),
                None => "Add the backup step to a scheduled Procedure".into(),
            },
        ),
    ]);
    bands.push(one(summary));
    if snaps.is_empty() {
        let mut e = sec("core-empty", 14, "No Snapshots Yet");
        e.note = "Back up now, or wait for the daily backup Procedure to run.".into();
        bands.push(one(e));
    } else {
        let rows = snaps
            .iter()
            .enumerate()
            .map(|(i, x)| {
                let version = s(x, "version");
                let created = super::incoverview::us_long(s(x, "created"));
                let tables = x["tables"].as_i64().unwrap_or(0);
                let contents =
                    if tables > 0 { t("").sub(format!("{tables} tables · {} rows", thousands(x["rows"].as_i64().unwrap_or(0)))) } else { t("Unknown") };
                let mut actions = t("");
                let name = s(x, "name");
                actions.icons = super::model(vec![
                    crate::KIcon { d: DOWNLOAD.into(), label: format!("Download {name}").into(), off: false },
                    crate::KIcon { d: TRASH.into(), label: format!("Delete {name}").into(), off: false },
                ]);
                row(vec![
                    t(s(x, "name")).mono().bold().sub(if version.is_empty() { created } else { format!("{created} · version {version}") }),
                    t(super::bkoverview::size(x["size"].as_i64().unwrap_or(0))),
                    contents,
                    t(trigger(s(x, "trigger"))).tone(if i == 0 { 11 } else { 14 }).sub(s(x, "actor")),
                    actions,
                ])
            })
            .collect();
        bands.push(one(crate::kube::table(
            sec("core-snapshots", 0, ""),
            &["SNAPSHOT", "SIZE", "CONTENTS", "TAKEN BY", "ACTIONS"],
            &[0.33, 0.12, 0.25, 0.16, 0.14],
            rows,
        )));
    }
    let mut keep = row(vec![
        t("Snapshots to keep").sub2(RETENTION.with(|r| r.borrow().clone())),
        t("After each backup, older snapshots beyond this number are deleted from Core."),
    ]);
    keep.kind = 1;
    let mut retention = sec("core-retention", 7, "Retention");
    retention.rows = super::model(vec![keep]);
    retention.buttons = super::model(vec![crate::kube::act("core-save", "Save Retention", true)]);
    let mut restore = sec("core-restore", 9, "Restore");
    restore.rows =
        super::model(vec![row(vec![t("Restoring replaces every table, so it runs from the command line while Core is stopped. With Docker Compose:")])]);
    restore.note =
        "docker compose stop app\ndocker compose run --rm --entrypoint wmi app \\\n  admin database restore --latest\ndocker compose start app".into();
    restore.footer = "Name a snapshot instead of --latest to restore an older one. On another installation, copy the snapshot into its backups directory and also bring master.key from this data directory: saved credentials cannot be read without it. Snapshots are plain SQL, so gunzip -c snapshot.sql.gz | psql also loads them.".into();
    bands.push(two(retention, restore, 0.5));
    crate::panels::show(st, "backup-core", meta, vec![], bands);
}

/// 1284310 as 1,284,310 (the web's toLocaleString).
fn thousands(n: i64) -> String {
    let digits = n.abs().to_string();
    let mut out = String::new();
    for (i, c) in digits.chars().enumerate() {
        if i > 0 && (digits.len() - i) % 3 == 0 {
            out.push(',');
        }
        out.push(c);
    }
    if n < 0 {
        format!("-{out}")
    } else {
        out
    }
}

/// A click: Back Up Now, Save Retention, Download, or Delete (in the
/// browser, as every permanent delete).
pub fn act(app: &Rc<App>, data: &Data, sid: &str, id: &str, row: i32, item: i32) {
    let snap = data.d["snapshots"].get(row.max(0) as usize).cloned().unwrap_or(Value::Null);
    match (sid, id) {
        (_, "core-now") => {
            let Some(client) = app.client() else { return };
            app.summary("Backing up Core's database…");
            app.rt.spawn(async move {
                let job = client.call("POST", "/api/backups", &[], Some(json!({}))).await;
                crate::on_ui(move |app, _| match job {
                    Ok(j) => {
                        let id = s(&j, "id").to_string();
                        if !id.is_empty() {
                            app.show_job(&super::backups::job(&id, "Back Up Core"));
                        }
                    }
                    Err(e) => app.summary(crate::pages::explain(&e)),
                });
            });
        }
        (_, "core-save") => {
            let n = RETENTION.with(|r| r.borrow().trim().parse::<i64>().ok());
            let Some(n) = n.filter(|n| (1..=365).contains(n)) else {
                app.summary("Snapshots to keep must be from 1 to 365.");
                return;
            };
            let version = data.d["settings"]["version"].clone();
            app.request(
                "PUT",
                "/api/backups/settings".into(),
                Some(json!({"retention": n, "version": version})),
                "Backup retention saved. It applies after the next backup.",
            );
        }
        ("core-snapshots", "cell-icon") if item % 100 == 0 => {
            let name = s(&snap, "name").to_string();
            let Some(client) = app.client() else { return };
            app.summary(format!("Downloading {name}…"));
            app.rt.spawn(async move {
                let result = client.download(&wemanageit::path("/api/backups/{name}/download", &[("name", &name)]), &[]).await;
                crate::on_ui(move |app, _| match result {
                    Ok(bytes) => match wmi_desktop_platform::save_download(&name, &bytes) {
                        Ok(saved) => app.summary(format!("Saved {saved} to Downloads.")),
                        Err(e) => app.summary(format!("Not saved: {e}")),
                    },
                    Err(e) => app.summary(format!("Not saved: {}", crate::pages::explain(&e))),
                });
            });
        }
        ("core-snapshots", "cell-icon") => app.open_browser("/#Backups"),
        _ => {}
    }
}

pub fn edit(sid: &str, row: i32, text: &str) {
    if sid == "core-retention" && row == 0 {
        RETENTION.with(|r| *r.borrow_mut() = text.to_string());
    }
}

/// The web harness's snapshots, for screenshots.
pub fn demo() -> Data {
    let now = super::now();
    let off = wmi_desktop_platform::utc_offset_minutes() as i64 * 60;
    const DAY: i64 = 86_400;
    let midnight = (now + off).div_euclid(DAY) * DAY - off;
    let snap = |days: i64, hour: i64, size: i64, rows: i64, trigger: &str, actor: &str| {
        let at = midnight - days * DAY + hour * 3600;
        let local = super::oncall::stamp(at + off);
        let name = format!("wmi-{}{}{}-{hour:02}0000.sql.gz", &local[0..4], &local[5..7], &local[8..10]);
        json!({"name": name, "size": size, "created": super::oncall::stamp(at), "version": "4.2.0", "tables": 186, "rows": rows, "trigger": trigger, "actor": actor})
    };
    let mut old = snap(9, 11, 31_457_280, 0, "", "");
    old["version"] = json!("");
    old["tables"] = json!(0);
    let d = json!({"settings": {"retention": 14, "version": 3}, "directory": "/var/lib/wemanageit/backups",
        "snapshots": [snap(0, 2, 48_234_496, 1_284_310, "procedure", ""), snap(1, 14, 48_017_408, 1_281_977, "manual", "kim"), snap(1, 2, 47_906_816, 1_279_542, "procedure", ""), snap(2, 2, 47_710_208, 1_276_011, "procedure", ""), old],
        "schedules": [{"id": "sc1", "name": "Daily Core backup", "expression": "0 2 * * *", "timezone": "Europe/London", "enabled": true, "nextRun": super::oncall::stamp(midnight + DAY + 2 * 3600)}]});
    RETENTION.with(|r| *r.borrow_mut() = "14".into());
    Data { d }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_as_the_web() {
        assert_eq!(thousands(1_284_310), "1,284,310");
        assert_eq!(thousands(977), "977");
        assert_eq!((trigger("manual"), trigger("")), ("Back up now", "Copied in"));
    }
}
