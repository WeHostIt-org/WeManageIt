//! Backups' Coverage tab as the web's (web/src/modules/backups/Coverage.tsx):
//! the limits, the Backup Gate Before Updates, the totals, then each
//! Server's resources and how well backups protect them.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};
use wemanageit::Client;

use crate::kube::{one, row, sec, t, Cx};
use crate::{App, AppState};

/// What the tab reads: the coverage at the chosen limits and the gate.
#[derive(Clone)]
pub struct Data {
    pub coverage: Value,
    pub gate: Result<Value, String>,
}

impl Default for Limits {
    fn default() -> Self {
        Limits { stale: 48, verify: 30, problems: false }
    }
}

#[derive(Clone, Copy)]
struct Limits {
    stale: i64,
    verify: i64,
    problems: bool,
}

thread_local! {
    static LIMITS: RefCell<Limits> = RefCell::new(Limits::default());
    /// The gate as being edited.
    static GATE: RefCell<Value> = const { RefCell::new(Value::Null) };
}

const STATUSES: [(&str, i32, &str); 5] = [
    ("unprotected", 13, "Unprotected"),
    ("stale", 13, "Stale"),
    ("unverified", 12, "Unverified"),
    ("protected", 11, "Protected"),
    ("stateless", 14, "No data"),
];
const MODES: [(&str, &str); 3] = [("off", "Off"), ("warn", "Warn: update, noting what is missing"), ("block", "Block: wait until it is backed up")];
const GATE_NUMBERS: [(&str, &str); 3] =
    [("maxAgeHours", "Copy within (hours)"), ("copies", "Repositories with a copy"), ("verifyDays", "Restore-tested within (days)")];

fn s<'a>(v: &'a Value, k: &str) -> &'a str {
    v[k].as_str().unwrap_or("")
}

pub async fn fetch(client: &Client) -> wemanageit::Result<Data> {
    let l = LIMITS.with(|l| *l.borrow());
    let (stale, verify) = (l.stale.to_string(), l.verify.to_string());
    let query = [("staleHours", stale.as_str()), ("verifyDays", verify.as_str())];
    let gate = async {
        if gate_served() {
            client.call("GET", "/api/backup-gate", &[], None).await
        } else {
            Ok(Value::Null)
        }
    };
    let (coverage, gate) = tokio::join!(client.call("GET", "/api/backup-coverage", &query, None), gate);
    let mut coverage = coverage?;
    super::catalog::scrub(&mut coverage);
    let gate = gate.map_err(|e| crate::pages::explain(&e));
    if let Ok(g) = &gate {
        GATE.with(|x| *x.borrow_mut() = g.clone());
    }
    Ok(Data { coverage, gate })
}

/// The backup gate holds updates, scan fixes and host changes back until
/// what they touch is backed up, so it shows only where one of those is
/// served (the web's backupGateServed).
fn gate_served() -> bool {
    ["updates", "vulnerabilities", "hosts", "proxmox"].iter().any(|m| crate::nav::serves_module(m))
}

fn kind(k: &str) -> &str {
    match k {
        "host" => "Server",
        "volume" => "Volume",
        "container" => "Container",
        other => other,
    }
}

pub fn draw(st: &AppState, d: &Data, meta: &str) {
    let l = LIMITS.with(|l| *l.borrow());
    let mut bands = vec![];
    let mut intro = sec("cv-intro", 11, "");
    intro.note =
        "What backups protect on each Server: the Server's files, its Docker volumes, and its containers through the volumes and directories they mount."
            .into();
    bands.push(one(intro));
    let number = |label: &str, value: i64, hint: &str| {
        let mut r = row(vec![t(label).sub2(value.to_string()), t(hint)]);
        r.kind = 1;
        r
    };
    let mut tick = row(vec![t("Only what needs attention")]);
    tick.kind = 5;
    tick.on = l.problems;
    let mut limits = sec("cv-limits", 16, "");
    limits.rows = super::model(vec![
        number("Stale after (hours)", l.stale, "Without a successful copy for this long."),
        number("Verified within (days)", l.verify, "A passed restore test of its data in this time."),
        tick,
    ]);
    limits.widths = super::model(vec![0.0, 1.0, 2.0, -2.0]);
    bands.push(one(limits));
    match &d.gate {
        _ if !gate_served() => {}
        Err(e) => bands.push(one(crate::kube::notice(e, 3))),
        Ok(_) => bands.push(one(gate_panel())),
    }
    let totals = &d.coverage["totals"];
    let mut figures = sec("cv-totals", 18, "");
    figures.stats = super::model(
        STATUSES
            .iter()
            .map(|(k, _, label)| crate::Stat { label: (*label).into(), value: totals[*k].as_i64().unwrap_or(0).to_string().into(), ..Default::default() })
            .collect::<Vec<_>>(),
    );
    if d.coverage.is_object() {
        bands.push(one(figures));
    }
    for server in d.coverage["servers"].as_array().into_iter().flatten() {
        bands.push(one(sec("", 19, s(server, "name"))));
        if !s(server, "error").is_empty() {
            bands.push(one(crate::kube::notice_on(s(server, "error"), 2, s(server, "id"), s(server, "name"))));
        }
        let shown: Vec<&Value> =
            server["resources"].as_array().into_iter().flatten().filter(|r| !l.problems || !matches!(s(r, "status"), "protected" | "stateless")).collect();
        if shown.is_empty() {
            let mut n = sec("", 11, "");
            n.note = "Everything here is protected.".into();
            bands.push(one(n));
            continue;
        }
        let rows = shown
            .iter()
            .map(|r| {
                let st = s(r, "status");
                let (tone, label) = STATUSES.iter().find(|x| x.0 == st).map_or((14, st), |x| (x.1, x.2));
                let detail = s(r, "detail");
                let policies: Vec<&str> = r["policies"].as_array().into_iter().flatten().filter_map(Value::as_str).collect();
                let when = |k: &str| {
                    if st == "stateless" {
                        "—".to_string()
                    } else {
                        let at = s(r, k);
                        if at.is_empty() {
                            "Never".into()
                        } else {
                            super::incoverview::us_long(at)
                        }
                    }
                };
                row(vec![
                    t(s(r, "name")).bold().sub(format!("{}{}", kind(s(r, "kind")), if detail.is_empty() { String::new() } else { format!(" · {detail}") })),
                    t(label).tone(tone).sub(s(r, "reason")),
                    if policies.is_empty() { t("—").tone(0) } else { t(policies.join(", ")) },
                    t(when("lastCopy")),
                    t(when("lastVerified")),
                ])
            })
            .collect();
        let table = crate::kube::table(
            sec(&format!("cv-{}", s(server, "id")), 0, ""),
            &["RESOURCE", "STATUS", "POLICIES", "LAST COPY", "LAST VERIFIED"],
            &[0.27, 0.24, 0.17, 0.16, 0.16],
            rows,
        );
        bands.push(one(table));
    }
    crate::panels::show(st, "backup-coverage", meta, vec![], bands);
}

fn gate_panel() -> crate::KSec {
    let g = GATE.with(|x| x.borrow().clone());
    let mut p = sec("cv-gate", 7, "Backup Gate Before Updates");
    p.note = "Image updates and vulnerability fixes check that the data they affect (each container's volumes and mounts, or the Server's files) has a recent copy in enough repositories and a passed restore test. An unverified or unknown backup does not count.".into();
    let mut mode = row(vec![t("Gate")]);
    mode.kind = 2;
    mode.options = super::model(MODES.iter().map(|m| m.1.into()).collect::<Vec<slint::SharedString>>());
    mode.pick = MODES.iter().position(|m| m.0 == s(&g, "mode")).unwrap_or(0) as i32;
    let mut rows = vec![mode];
    for (k, label) in GATE_NUMBERS {
        let mut r = row(vec![t(label).sub2(g[k].as_i64().unwrap_or(0).to_string())]);
        r.kind = 1;
        rows.push(r);
    }
    p.rows = super::model(rows);
    p.widths = super::model(vec![0.0, 1.0, 2.0, 3.0]);
    p.buttons = super::model(vec![crate::kube::act("cv-save-gate", "Save Gate", false)]);
    p.menu = true;
    p
}

/// A click: the attention tick, or Save Gate.
pub fn act(app: &Rc<App>, sid: &str, id: &str, _row: i32, _item: i32) {
    match (sid, id) {
        ("cv-limits", "toggle") => {
            LIMITS.with(|l| {
                let mut l = l.borrow_mut();
                l.problems = !l.problems;
            });
            app.ops_tab(5);
        }
        (_, "cv-save-gate") => {
            let g = GATE.with(|x| x.borrow().clone());
            if g.is_object() {
                app.request("PUT", "/api/backup-gate".into(), Some(g), "Saved.");
            }
        }
        _ => {}
    }
}

/// The gate's choice.
pub fn pick(_app: &App, sid: &str, id: &str, i: i32) {
    if sid == "cv-gate" && id == "row-0" {
        if let Some(m) = MODES.get(i.max(0) as usize) {
            GATE.with(|x| x.borrow_mut()["mode"] = json!(m.0));
        }
    }
}

/// Typing in the limits (read again at once, as the web's) or the gate.
pub fn edit(app: &App, sid: &str, row: i32, text: &str) {
    let n = text.trim().parse::<i64>().ok();
    match (sid, row) {
        ("cv-limits", 0 | 1) => {
            let Some(n) = n.filter(|n| (1..=8760).contains(n)) else { return };
            LIMITS.with(|l| {
                let mut l = l.borrow_mut();
                if row == 0 {
                    l.stale = n;
                } else {
                    l.verify = n;
                }
            });
            app.ops_tab(5);
        }
        ("cv-gate", 1..=3) => {
            let k = GATE_NUMBERS[row as usize - 1].0;
            GATE.with(|x| x.borrow_mut()[k] = n.map_or(json!(text.trim()), Value::from));
        }
        _ => {}
    }
}

/// The web harness's coverage, for screenshots.
pub fn demo() -> Data {
    let now = super::now();
    let ago = |x: i64| super::oncall::stamp(now - x);
    let res = |kind: &str, name: &str, detail: &str, status: &str, reason: &str, policies: &[&str], copy: Option<i64>, verified: Option<i64>| {
        json!({"kind": kind, "name": name, "detail": detail, "status": status, "reason": reason, "policies": policies,
            "lastCopy": copy.map(ago), "lastVerified": verified.map(ago)})
    };
    let coverage = json!({
        "servers": [
            {"id": "e1", "name": "nas-01", "resources": [
                res("host", "nas-01", "/srv/media/library, /srv/media/photos", "protected", "", &["Media library"], Some(5 * 3600), Some(8 * 86400)),
                res("volume", "media_config", "used by jellyfin", "protected", "", &["Media library", "Docker volumes"], Some(5 * 3600), Some(2 * 86400)),
                res("volume", "old_cache", "no containers", "unprotected", "Skipped by Docker volumes", &[], None, None),
                res("container", "jellyfin", "jellyfin/jellyfin:10.9", "protected", "", &["Media library"], Some(5 * 3600), Some(2 * 86400)),
                res("container", "backup-job", "restic/restic:0.17", "stateless", "Mounts no volumes or directories", &[], None, None)]},
            {"id": "e2", "name": "media-02", "resources": [
                res("host", "media-02", "Server files", "unprotected", "No policy backs up this Server's files", &[], None, None),
                res("volume", "redis_data", "used by redis", "stale", "Last copy 3 days ago: App databases is failing", &["App databases"], Some(3 * 86400), None),
                res("container", "postgres", "postgres:16", "unverified", "Copied but never restore-tested", &["App databases"], Some(3 * 86400), None)]},
            // A Server whose agent runs without -backups: the web's refusal.
            {"id": "e3", "name": "build-03", "error": "Backups are off on this Server: restart the agent with -backups.", "resources": []}],
        "totals": {"unprotected": 2, "stale": 1, "unverified": 1, "protected": 3, "stateless": 1},
        "staleHours": 48, "verifyDays": 30});
    let gate = json!({"mode": "warn", "maxAgeHours": 24, "copies": 1, "verifyDays": 30, "version": 1});
    GATE.with(|x| *x.borrow_mut() = gate.clone());
    Data { coverage, gate: Ok(gate) }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn statuses_as_the_web() {
        assert_eq!(STATUSES.iter().map(|x| x.2).collect::<Vec<_>>(), ["Unprotected", "Stale", "Unverified", "Protected", "No data"]);
        assert_eq!(kind("host"), "Server");
    }
}
