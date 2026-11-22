//! Backups' Overview as the web's (web/src/modules/backups/Overview.tsx):
//! the verdict, the figures, Needs Attention, each policy's runs and
//! copies, the repositories' shares, the last 30 days, restore tests and
//! recent runs.

use serde_json::Value;
use wemanageit::Client;

use crate::infra::ago;
use crate::kube::{one, row, sec, t, two, Cx};
use crate::{AppState, KCell, KLine, KRow, KSec};

const DAY: i64 = 86_400;

/// The four answers the web reads; each fails on its own.
pub struct Overview {
    pub d: Value,
    pub points: Result<Vec<Value>, String>,
    pub tests: Result<Vec<Value>, String>,
    pub repos: Result<Vec<Value>, String>,
}

fn arr(v: &Value, k: &str) -> Vec<Value> {
    v[k].as_array().cloned().unwrap_or_default()
}
fn s<'a>(v: &'a Value, k: &str) -> &'a str {
    v[k].as_str().unwrap_or("")
}
fn n(v: &Value, k: &str) -> i64 {
    v[k].as_i64().or_else(|| v[k].as_f64().map(|f| f as i64)).unwrap_or(0)
}
fn plural(n: i64, one: &str, many: &str) -> String {
    format!("{n} {}", if n == 1 { one } else { many })
}

/// Sizes as the web's backups (1024-based, one decimal).
pub fn size(b: i64) -> String {
    let b = b as f64;
    let (k, m, g) = (1024.0, 1024.0 * 1024.0, 1024.0 * 1024.0 * 1024.0);
    if b >= g {
        format!("{:.1} GiB", b / g)
    } else if b >= m {
        format!("{:.1} MiB", b / m)
    } else if b >= k {
        format!("{:.1} KiB", b / k)
    } else {
        format!("{b} B")
    }
}

pub async fn fetch(client: &Client) -> wemanageit::Result<Overview> {
    let list = |r: wemanageit::Result<Value>, at: Option<&str>| -> Result<Vec<Value>, String> {
        match r {
            Ok(mut v) => {
                super::catalog::scrub(&mut v);
                let v = at.map(|k| v[k].take()).unwrap_or(v);
                Ok(v.as_array().cloned().unwrap_or_default())
            }
            Err(e) => Err(crate::pages::explain(&e)),
        }
    };
    let (d, points, tests, repos) = tokio::join!(
        client.call("GET", "/api/backup-dashboard", &[], None),
        client.call("GET", "/api/backup-recovery-points", &[], None),
        client.call("GET", "/api/backup-restore-tests", &[("limit", "5")], None),
        client.call("GET", "/api/backup-repositories", &[], None),
    );
    let mut d = d?;
    super::catalog::scrub(&mut d);
    Ok(Overview { d, points: list(points, Some("policies")), tests: list(tests, None), repos: list(repos, None) })
}

/// A copy is fresh when its newest snapshot is under two days old.
fn copy_state(c: &Value, now: i64) -> (i32, String) {
    match super::secs(s(c, "latest")) {
        None => (3, "No recovery point yet".into()),
        Some(t) if now - t < 2 * DAY => (1, "Fresh".into()),
        Some(_) => (2, "Older than 2 days".into()),
    }
}

fn verify_state(c: &Value) -> (i32, &'static str) {
    match s(c, "verifyStatus") {
        "" => (0, "Integrity never checked"),
        "ok" => (1, "Integrity checked"),
        "damaged" => (3, "Damaged"),
        _ => (3, "Check failed"),
    }
}

fn overdue(at: &str, now: i64) -> bool {
    super::secs(at).is_some_and(|t| t < now - 120)
}

fn line(kind: i32, text: impl Into<String>) -> KLine {
    KLine { kind, text: text.into().into(), ..Default::default() }
}
fn status_line(tone: i32, text: impl Into<String>) -> KLine {
    KLine { kind: 2, tone, text: text.into().into(), ..Default::default() }
}
fn lines(l: Vec<KLine>) -> KCell {
    KCell { lines: super::model(l), ..Default::default() }
}

/// The verdict, as the web's backupHealth.
fn health(failing: i64, attention: i64, stale: i64, missing: i64, copies: i64, unchecked: i64) -> (i32, String) {
    let cop = |n: i64, one: &str, many: &str| if n == 1 { one.to_string() } else { many.to_string() };
    if failing > 0 {
        (3, format!("{failing} polic{} failing", cop(failing, "y is", "ies are")))
    } else if missing > 0 {
        (3, format!("{missing} of {copies} cop{} no recovery point", cop(copies, "y has", "ies have")))
    } else if attention > 0 {
        (2, format!("{attention} polic{} attention", cop(attention, "y needs", "ies need")))
    } else if stale > 0 {
        (2, format!("{stale} of {copies} cop{} older than 2 days", cop(copies, "y is", "ies are")))
    } else if unchecked > 0 {
        (4, "Every copy is fresh; integrity is not checked everywhere".into())
    } else {
        (1, "Every copy is fresh and checked".into())
    }
}

/// A policy's last runs as marks (oldest first, 14 slots) and the words.
fn timeline(runs: &[Value]) -> Vec<KLine> {
    if runs.is_empty() {
        return vec![status_line(0, "Never ran")];
    }
    let shown = &runs[runs.len().saturating_sub(14)..];
    let mut marks = vec![0; 14 - shown.len()];
    let (mut ok, mut part, mut bad, mut running) = (0, 0, 0, 0);
    for r in shown {
        marks.push(match s(r, "status") {
            "succeeded" => {
                ok += 1;
                1
            }
            "partial" => {
                part += 1;
                2
            }
            "failed" | "interrupted" => {
                bad += 1;
                3
            }
            _ => {
                running += 1;
                4
            }
        });
    }
    let tone = if bad > 0 {
        3
    } else if part > 0 {
        2
    } else if running > 0 && ok == 0 {
        4
    } else {
        1
    };
    let words: Vec<String> =
        [(ok, "succeeded"), (part, "partial"), (bad, "failed"), (running, "running")].iter().filter(|(n, _)| *n > 0).map(|(n, w)| format!("{n} {w}")).collect();
    vec![KLine { kind: 4, marks: super::model(marks), ..Default::default() }, status_line(tone, words.join(" · "))]
}

fn run_tone(status: &str) -> i32 {
    match status {
        "succeeded" | "passed" => 1,
        "partial" => 2,
        "failed" | "interrupted" => 3,
        _ => 4,
    }
}

fn kinds(k: &str) -> &str {
    match k {
        "local" => "Local",
        "s3" => "S3",
        other => other,
    }
}

pub fn draw(st: &AppState, o: &Overview, meta: &str) {
    let now = super::now();
    let d = &o.d;
    let mut bands = vec![];
    if n(d, "policies") == 0 && n(d, "snapshots") == 0 {
        let mut e = sec("bk-empty", 14, "No Server Backups Yet");
        e.note = "Add a repository and a backup policy; their recovery points, runs and snapshots show here.".into();
        e.buttons = super::model(vec![crate::kube::act("bk-add-repo", "Add a Repository", true), crate::kube::act("bk-add-policy", "Add a Policy", false)]);
        crate::panels::show(st, "backups", meta, vec![], vec![one(e)]);
        return;
    }
    let attention = arr(d, "attention");
    let empty = vec![];
    let points = o.points.as_ref().unwrap_or(&empty);
    let copies: Vec<&Value> = points.iter().flat_map(|p| p["copies"].as_array().into_iter().flatten()).collect();
    let fresh = copies.iter().filter(|c| copy_state(c, now).0 == 1).count() as i64;
    let verified = copies.iter().filter(|c| s(c, "verifyStatus") == "ok").count() as i64;
    let tested = points.iter().filter(|p| s(p, "testStatus") == "passed" && super::secs(s(p, "tested")).is_some_and(|t| now - t < 30 * DAY)).count() as i64;
    let failing = attention.iter().filter(|a| s(a, "reason").starts_with("Last run failed")).count() as i64;
    let late: Vec<&Value> = points
        .iter()
        .filter(|p| p["enabled"].as_bool() == Some(true) && overdue(s(p, "nextRun"), now) && !attention.iter().any(|a| s(a, "policyId") == s(p, "id")))
        .collect();
    let need = attention.len() as i64 + late.len() as i64;
    let total = copies.len() as i64;
    if o.points.is_ok() {
        let with_latest = copies.iter().filter(|c| !s(c, "latest").is_empty()).count() as i64;
        let (tone, title) = health(failing, need, with_latest - fresh, total - with_latest, total, total - verified);
        let (pol, srv) = (n(d, "policies"), n(d, "servers"));
        let mut words = format!("{} of {} enabled on {}", n(d, "enabledPolicies"), plural(pol, "policy", "policies"), plural(srv, "Server", "Servers"));
        words += &format!(" · {tested} of {} passed a restore test in 30 days", points.len());
        if need > failing && failing > 0 {
            let more = need - failing;
            words += &format!(" · {more} more need{} attention", if more == 1 { "s" } else { "" });
        }
        let mut v = sec("bk-health", 15, "");
        v.note = title.into();
        v.note_tone = tone;
        v.meta = words.into();
        bands.push(one(v));
    }
    let of = |a: i64, b: i64| match &o.points {
        Ok(_) => format!("{a} of {b}"),
        Err(_) => "Unavailable".into(),
    };
    let stat = |label: &str, value: String, detail: String| crate::Stat { label: label.into(), value: value.into(), detail: detail.into(), tone: 0 };
    let (repos_n, measured) = (n(d, "repositories"), n(d, "measured"));
    let mut strip = sec("bk-strip", 6, "");
    strip.stats = super::model(vec![
        stat("Fresh copies", of(fresh, total), "Newest snapshot under 2 days old, per destination".into()),
        stat("Integrity checked", of(verified, total), "Repository checks; not proof an application restores".into()),
        stat("Restore tested", of(tested, points.len() as i64), "Policies whose latest restore test passed in 30 days".into()),
        stat(
            "Stored",
            if measured > 0 { size(n(d, "storedBytes")) } else { "Not measured".into() },
            if measured < repos_n {
                format!("{measured} of {repos_n} repositories measured")
            } else {
                format!("{} snapshots in {repos_n} repositories", n(d, "snapshots"))
            },
        ),
    ]);
    bands.push(one(strip));
    if need > 0 {
        let mut p = sec("bk-attention", 2, "Needs Attention");
        p.meta = need.to_string().into();
        let item = |name: &str, server: &str, tone: i32, text: &str, sub: String| {
            let mut r = row(vec![t(name), t(format!("on {server}")), t(text).tone(tone).sub(sub)]);
            r.kind = 29;
            r.options = super::model(vec!["Open Policies".into()]);
            r
        };
        let mut rows = vec![];
        for x in &late {
            rows.push(item(s(x, "name"), s(x, "server"), 2, "Scheduled run is overdue", format!("due {}", ago(s(x, "nextRun"), now))));
        }
        for a in &attention {
            let reason = s(a, "reason");
            let last = s(a, "lastRun");
            let sub = if last.is_empty() { String::new() } else { format!("last run {}", ago(last, now)) };
            rows.push(item(s(a, "policyName"), s(a, "server"), if reason.starts_with("Last run failed") { 3 } else { 2 }, reason, sub));
        }
        p.rows = super::model(rows);
        bands.push(one(p));
    }
    bands.push(one(policies(o, now)));
    bands.push(two(repositories(o, d, now), last_30_days(d), 0.5));
    bands.push(one(restore_tests(o, now)));
    bands.push(one(recent(d, now)));
    crate::panels::show(st, "backups", meta, vec![], bands);
}

fn note_rows(text: &str) -> Vec<KRow> {
    let mut r = row(vec![t(text).tone(9)]);
    r.kind = 23;
    vec![r]
}

fn policies(o: &Overview, now: i64) -> KSec {
    let mut p = crate::kube::table(
        sec("bk-policies", 0, "Policies"),
        &["Policy", "Runs", "Copies", "Next run", "Restore test"],
        &[0.15, 0.22, 0.29, 0.19, 0.15],
        vec![],
    );
    p.meta = "Run history, then each destination as a separate copy with its own freshness".into();
    p.actions = super::model(vec![crate::kube::act("bk-repos", "Repositories", false)]);
    let list = match &o.points {
        Err(e) => {
            p.kind = 2;
            p.rows = super::model(note_rows(&format!("Could not load policies: {e}")));
            return p;
        }
        Ok(l) => l,
    };
    let rows = list
        .iter()
        .map(|x| {
            let enabled = x["enabled"].as_bool() == Some(true);
            let name = t(s(x, "name")).link().sub(format!("{}{}", s(x, "server"), if enabled { "" } else { " · disabled" }));
            let mut runs = timeline(&arr(x, "runs"));
            let (last, at) = (s(x, "lastStatus"), s(x, "lastRunAt"));
            if !last.is_empty() && !at.is_empty() {
                runs.push(line(3, format!("Last {last} {}", ago(at, now))));
            }
            let mut copies = vec![];
            for (i, c) in arr(x, "copies").iter().enumerate() {
                let (tone, text) = copy_state(c, now);
                let latest = s(c, "latest");
                let mut name = line(1, s(c, "repository"));
                name.gap = i > 0;
                copies.push(name);
                copies.push(status_line(tone, if latest.is_empty() { text } else { format!("{text} · {}", ago(latest, now)) }));
                let (vt, vtext) = verify_state(c);
                let at = s(c, "verifiedAt");
                copies.push(status_line(vt, if at.is_empty() { vtext.to_string() } else { format!("{vtext} · {}", ago(at, now)) }));
                let lock = s(c, "immutability");
                if !lock.is_empty() {
                    copies.push(line(3, format!("{lock}: not pruned")));
                }
            }
            let next = s(x, "nextRun");
            let next_cell = if !next.is_empty() && overdue(next, now) {
                t(format!("Overdue · due {}", ago(next, now))).tone(2)
            } else if !enabled {
                t("Disabled")
            } else if !next.is_empty() {
                t(ago(next, now))
            } else if !s(x, "schedule").is_empty() {
                t("Schedule paused")
            } else {
                t("Manual and Procedures")
            };
            let tested = s(x, "tested");
            let test = if tested.is_empty() {
                t("Never tested").tone(4)
            } else {
                let st = s(x, "testStatus");
                t(if st.is_empty() { "Running" } else { st })
                    .tone(match st {
                        "passed" => 1,
                        "failed" => 3,
                        _ => 4,
                    })
                    .sub(ago(tested, now))
            };
            row(vec![name, lines(runs), lines(copies), next_cell, test])
        })
        .collect();
    p.rows = super::model(rows);
    p
}

fn repositories(o: &Overview, d: &Value, now: i64) -> KSec {
    let mut p = sec("bk-repositories", 2, "Repositories");
    let (stored, measured, repos_n) = (n(d, "storedBytes"), n(d, "measured"), n(d, "repositories"));
    p.meta = if measured > 0 {
        format!("{} stored{}", size(stored), if measured < repos_n { format!(", {measured} of {repos_n} measured") } else { String::new() })
    } else {
        "Not measured".into()
    }
    .into();
    p.actions = super::model(vec![crate::kube::act("bk-repos", "Manage", false)]);
    let list = match &o.repos {
        Err(e) => {
            p.rows = super::model(note_rows(&format!("Could not load repositories: {e}")));
            return p;
        }
        Ok(l) if l.is_empty() => {
            p.rows = super::model(note_rows("No repositories yet."));
            return p;
        }
        Ok(l) => l,
    };
    let bytes = |r: &Value| r["size"]["bytes"].as_i64();
    let total: i64 = list.iter().filter_map(bytes).sum();
    let mut sorted: Vec<&Value> = list.iter().collect();
    sorted.sort_by_key(|r| std::cmp::Reverse(bytes(r).unwrap_or(-1)));
    let rows = sorted
        .into_iter()
        .map(|r| {
            let b = bytes(r);
            let share = match b {
                Some(b) if total > 0 => b as f64 / total as f64,
                _ => 0.0,
            };
            let right = match b {
                Some(b) => format!("{} · {}% of stored", size(b), (share * 100.0).round()),
                None => "Not measured".into(),
            };
            let (tone, text) = match r["verify"]["status"].as_str().unwrap_or("") {
                "" => (0, "Integrity never checked"),
                "ok" => (1, "Integrity checked"),
                "damaged" => (3, "Damaged"),
                _ => (3, "Check failed"),
            };
            let mut detail = format!("{} · {}", plural(n(r, "snapshots"), "snapshot", "snapshots"), plural(n(r, "policies"), "policy", "policies"));
            let un = r["size"]["uncompressed"].as_f64().unwrap_or(0.0);
            if let Some(b) = b.filter(|b| *b > 0 && un > 0.0) {
                let ratio = un / b as f64;
                if ratio > 1.05 {
                    detail += &format!(" · {ratio:.1}× compressed");
                }
            }
            let lock = s(r, "immutability");
            if !lock.is_empty() {
                detail += &format!(" · {lock}");
            }
            if r["enabled"].as_bool() == Some(false) {
                detail += " · disabled";
            }
            let mut l = vec![KLine { kind: 2, tone, text: text.into(), sub: detail.into(), ..Default::default() }];
            let at = r["size"]["at"].as_str().unwrap_or("");
            if b.is_some() && !at.is_empty() {
                l.push(line(3, format!("measured {}", ago(at, now))));
            }
            if !s(r, "syncError").is_empty() {
                l.push(status_line(2, "Catalog out of date"));
            }
            let mut k = row(vec![t(s(r, "name")).link(), t(kinds(s(r, "kind"))).tone(5), t(right), lines(l)]);
            k.kind = 28;
            k.pick = if b.is_some() { (share * 1000.0).round() as i32 } else { -1 };
            k
        })
        .collect();
    p.rows = super::model(rows);
    p
}

fn last_30_days(d: &Value) -> KSec {
    let trend = arr(d, "trend");
    let get = |t: &Value, k: &str| n(t, k);
    let (mut ok, mut part, mut bad, mut added) = (0, 0, 0, 0);
    for x in &trend {
        ok += get(x, "succeeded");
        part += get(x, "partial");
        bad += get(x, "failed");
        added += get(x, "bytesAdded");
    }
    let most = trend.iter().map(|x| get(x, "succeeded") + get(x, "partial") + get(x, "failed")).max().unwrap_or(0).max(1);
    let mut p = sec("bk-trend", 17, "Last 30 Days");
    p.meta = format!("{} added", size(added)).into();
    p.note = format!("{ok} succeeded · {part} partial · {bad} failed").into();
    let frac = |v: i64| t(format!("{:.4}", v as f64 / most as f64));
    p.rows = super::model(trend.iter().map(|x| row(vec![frac(get(x, "succeeded")), frac(get(x, "partial")), frac(get(x, "failed"))])).collect::<Vec<_>>());
    let day = |i: usize| trend.get(i).map(|x| s(x, "day").to_string()).unwrap_or_default();
    p.columns = super::model(vec![day(0).into(), day(trend.len().saturating_sub(1)).into()]);
    let first = trend.iter().position(|x| get(x, "succeeded") + get(x, "partial") + get(x, "failed") > 0);
    let mut scale = format!("Top line: {most} run{} a day; middle line: {}.", if most == 1 { "" } else { "s" }, (most as f64 / 2.0).round());
    if let Some(i) = first.filter(|i| *i > 0) {
        scale += &format!(" No runs before {}.", day(i));
    }
    p.footer = scale.into();
    let key = |label: &str, tone: i32| crate::Stat { label: label.into(), tone, ..Default::default() };
    p.stats = super::model(vec![key("Succeeded (bottom)", 1), key("Partial", 2), key("Failed (top)", 3)]);
    p
}

fn restore_tests(o: &Overview, now: i64) -> KSec {
    let mut p = sec("bk-tests", 2, "Restore Tests");
    let list = match &o.tests {
        Err(e) => {
            p.rows = super::model(note_rows(&format!("Could not load restore tests: {e}")));
            return p;
        }
        Ok(l) if l.is_empty() => {
            p.rows = super::model(note_rows(
                "No restore tests yet. Test a snapshot from Snapshots, or add the step \"Test restoring a backup policy's latest snapshot\" to a scheduled Procedure.",
            ));
            return p;
        }
        Ok(l) => l,
    };
    let rows = list
        .iter()
        .map(|x| {
            let st = s(x, "status");
            let mut words = if st == "passed" {
                format!("{} files ({}) read back on {}", n(x, "verified"), size(n(x, "verifiedBytes")), s(x, "server"))
            } else if !s(x, "error").is_empty() {
                s(x, "error").to_string()
            } else {
                format!("on {}", s(x, "server"))
            };
            if x["evidence"].is_object() {
                words += &format!(" · recovered in {:.1}s", x["evidence"]["totalSeconds"].as_f64().unwrap_or(0.0));
                let checks = arr(x, "checks");
                if !checks.is_empty() {
                    let passed = checks.iter().filter(|c| s(c, "status") == "passed").count();
                    words += &format!(", {passed} of {} checks passed", checks.len());
                }
            }
            let name = if s(x, "policy").is_empty() { s(x, "repository") } else { s(x, "policy") };
            let mut r = row(vec![t(name), t(words), t(st).tone(run_tone(st)).sub(ago(s(x, "startedAt"), now))]);
            r.kind = 29;
            r.on = true;
            let mut options = vec!["Evidence".into()];
            if !s(x, "jobId").is_empty() {
                options.push("Output".into());
            }
            r.options = super::model(options);
            r
        })
        .collect();
    p.rows = super::model(rows);
    p
}

fn recent(d: &Value, now: i64) -> KSec {
    let list = arr(d, "recent");
    if list.is_empty() {
        let mut p = sec("bk-recent", 2, "Recent Runs");
        p.rows = super::model(note_rows("No runs yet."));
        return p;
    }
    let mut p =
        crate::kube::table(sec("bk-recent", 0, "Recent Runs"), &["Started", "Policy", "Status", "Added", "Output"], &[0.17, 0.2, 0.37, 0.14, 0.12], vec![]);
    let rows = list
        .iter()
        .map(|r| {
            let st = s(r, "status");
            let mut output = t("");
            if !s(r, "jobId").is_empty() {
                output.button = "Output".into();
            }
            row(vec![
                t(ago(s(r, "startedAt"), now)).sub(s(r, "trigger")),
                t(s(r, "policyName")).link().sub(s(r, "server")),
                t(st).tone(run_tone(st)).refusal(s(r, "error"), "", s(r, "server")),
                t(size(n(r, "bytesAdded"))),
                output,
            ])
        })
        .collect();
    p.rows = super::model(rows);
    p
}

/// A click on the Overview: policies and runs open Snapshots, the
/// Repositories buttons open Repositories, Open Policies opens Policies,
/// Output follows a run, and Evidence saves a restore test's evidence to
/// Downloads.
pub fn act(app: &std::rc::Rc<crate::App>, o: &Overview, sid: &str, id: &str, row: i32, item: i32) {
    let at = row.max(0) as usize;
    let recent = arr(&o.d, "recent");
    match (sid, id) {
        ("bk-policies", "link") => {
            if let Some(p) = o.points.as_ref().ok().and_then(|l| l.get(at)) {
                super::backups::snapshots_of(app, s(p, "id"));
            }
        }
        ("bk-recent", "link") => {
            if let Some(r) = recent.get(at) {
                super::backups::snapshots_of(app, s(r, "policyId"));
            }
        }
        ("bk-recent", "cell-button") => {
            if let Some(r) = recent.get(at) {
                app.show_job(&super::backups::job(s(r, "jobId"), &format!("Backup {}", s(r, "policyName"))));
            }
        }
        ("bk-attention", "button") | (_, "bk-add-policy") => app.ops_tab(1),
        ("bk-repositories", "link") | (_, "bk-repos") | (_, "bk-add-repo") => app.ops_tab(4),
        ("bk-tests", "button") => {
            let Some(x) = o.tests.as_ref().ok().and_then(|l| l.get(at)).cloned() else { return };
            if item == 1 {
                app.show_job(&super::backups::job(s(&x, "jobId"), &format!("Restore Test {}", s(&x, "policy"))));
                return;
            }
            let Some(client) = app.client() else { return };
            let id = s(&x, "id").to_string();
            app.summary("Saving the evidence…");
            app.rt.spawn(async move {
                let result = client.download(&wemanageit::path("/api/backup-restore-tests/{id}/evidence", &[("id", &id)]), &[]).await;
                crate::on_ui(move |app, _| match result {
                    Ok(bytes) => match wmi_desktop_platform::save_download(&format!("restore-test-{id}-evidence.json"), &bytes) {
                        Ok(name) => app.summary(format!("Saved {name} to Downloads.")),
                        Err(e) => app.summary(format!("Not saved: {e}")),
                    },
                    Err(e) => app.summary(format!("Not saved: {}", crate::pages::explain(&e))),
                });
            });
        }
        _ => {}
    }
}

/// The web harness's backups, for screenshots.
pub fn demo() -> Overview {
    use serde_json::json;
    let now = super::now();
    let ago = |x: i64| super::oncall::stamp(now - x);
    let ahead = |x: i64| super::oncall::stamp(now + x);
    const GIB: i64 = 1_073_741_824;
    let trend: Vec<Value> = (0..30)
        .map(|i: i64| {
            json!({"day": crate::rows::date(now.div_euclid(DAY) + i - 29), "succeeded": 3 + i64::from(i % 3 == 0), "partial": i64::from(i == 12),
                "failed": i64::from(i == 27), "bytesAdded": 380_000_000 + (i % 5) * 41_000_000})
        })
        .collect();
    let runs = |n: i64, fail: i64| -> Vec<Value> {
        (0..n).map(|i| json!({"status": if i == fail { "failed" } else { "succeeded" }, "startedAt": ago((n - i) * DAY)})).collect()
    };
    let d = json!({"policies": 3, "enabledPolicies": 3, "servers": 2, "repositories": 2, "snapshots": 214, "storedBytes": 412 * GIB, "measured": 2, "trend": trend,
        "recent": [
            {"id": "run1", "policyId": "bp1", "policyName": "Media library", "server": "nas-01", "trigger": "schedule", "status": "succeeded", "error": "", "startedAt": ago(5 * 3600), "jobId": "", "bytesAdded": 512_000_000},
            {"id": "run2", "policyId": "bp2", "policyName": "App databases", "server": "media-02", "trigger": "schedule", "status": "failed", "error": "repository is locked by another process", "startedAt": ago(9 * 3600), "jobId": "", "bytesAdded": 0},
            {"id": "run3", "policyId": "bp3", "policyName": "Docker volumes", "server": "nas-01", "trigger": "manual", "status": "succeeded", "error": "", "startedAt": ago(26 * 3600), "jobId": "", "bytesAdded": 88_000_000}],
        "attention": [{"policyId": "bp2", "policyName": "App databases", "server": "media-02", "reason": "Last run failed: repository is locked", "lastRun": ago(9 * 3600)}]});
    let points = vec![
        json!({"id": "bp1", "name": "Media library", "server": "nas-01", "enabled": true, "schedule": "0 2 * * *", "nextRun": ahead(14 * 3600), "lastStatus": "succeeded", "lastRunAt": ago(5 * 3600),
            "copies": [{"repositoryId": "br1", "repository": "nas-local", "kind": "local", "latest": ago(5 * 3600), "snapshots": 120, "verifyStatus": "ok", "verifiedAt": ago(DAY * 2)},
                {"repositoryId": "br2", "repository": "B2 offsite", "kind": "s3", "immutability": "Object lock 30 days", "latest": ago(5 * 3600), "snapshots": 60, "verifyStatus": "ok", "verifiedAt": ago(DAY * 6)}],
            "tested": ago(DAY * 8), "testStatus": "passed", "runs": runs(14, -1)}),
        json!({"id": "bp2", "name": "App databases", "server": "media-02", "enabled": true, "schedule": "0 */6 * * *", "nextRun": ahead(3 * 3600), "lastStatus": "failed", "lastRunAt": ago(9 * 3600), "lastError": "repository is locked",
            "copies": [{"repositoryId": "br2", "repository": "B2 offsite", "kind": "s3", "latest": ago(DAY * 3), "snapshots": 28}], "tested": ago(DAY * 40), "testStatus": "passed", "runs": runs(14, 13)}),
        json!({"id": "bp3", "name": "Docker volumes", "server": "nas-01", "enabled": true, "schedule": "",
            "copies": [{"repositoryId": "br1", "repository": "nas-local", "kind": "local", "latest": ago(26 * 3600), "snapshots": 6, "verifyStatus": "ok", "verifiedAt": ago(DAY)}], "runs": runs(6, -1)}),
    ];
    let tests = vec![
        json!({"id": "rt1", "snapshot": "9f2c41ab", "repository": "nas-local", "policy": "Media library", "server": "nas-01", "jobId": "", "status": "passed", "verified": 1842,
        "verifiedBytes": 3_435_973_837i64, "error": "", "startedAt": ago(DAY * 8), "checks": [{"name": "files", "status": "passed"}, {"name": "checksum", "status": "passed"}],
        "evidence": {"totalSeconds": 214.6, "manifestDigest": "sha256:4e"}}),
    ];
    let repos = vec![
        json!({"id": "br1", "name": "nas-local", "kind": "local", "enabled": true, "immutability": "", "snapshots": 126, "policies": 2, "size": {"bytes": 268 * GIB, "uncompressed": 341 * GIB, "at": ago(3600)}, "verify": {"status": "ok", "at": ago(DAY)}, "syncError": ""}),
        json!({"id": "br2", "name": "B2 offsite", "kind": "s3", "enabled": true, "immutability": "object-lock", "snapshots": 88, "policies": 2, "size": {"bytes": 144 * GIB, "uncompressed": 190 * GIB, "at": ago(7200)}, "verify": {"status": "ok", "at": ago(DAY * 6)}, "syncError": ""}),
    ];
    Overview { d, points: Ok(points), tests: Ok(tests), repos: Ok(repos) }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn verdict_and_marks_as_the_web() {
        assert_eq!(health(1, 1, 0, 0, 4, 1), (3, "1 policy is failing".to_string()));
        assert_eq!(health(0, 0, 1, 0, 4, 0), (2, "1 of 4 copies are older than 2 days".to_string()));
        assert_eq!(health(0, 0, 0, 0, 4, 0), (1, "Every copy is fresh and checked".to_string()));
        let runs: Vec<Value> = (0..3).map(|i| json!({"status": if i == 2 { "failed" } else { "succeeded" }})).collect();
        let l = timeline(&runs);
        assert_eq!(l[1].text.as_str(), "2 succeeded · 1 failed");
        assert_eq!(size(412 * 1024 * 1024 * 1024), "412.0 GiB");
    }
}
