//! Vulnerabilities › Remediation, as the web's Plans: a plan generated from
//! open findings, plans filtered, ticked and archived or restored, and a
//! plan's dialog with its summary, steps, exclusions, review, dry run,
//! amendment and runs. Deleting a plan stays in the browser.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s};
use super::vulnerabilities::{again, badges, bucket_tone, call, date, day, empty, form_tone, job, line, lines, servers, short, words};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::{check, choose, input};
use crate::kube::{act, one, row, sec, t, table, Cx};

pub const PLAN_STATUS: [(&str, &str); 5] =
    [("draft", "Draft"), ("pending", "Waiting for approval"), ("reviewed", "Approved"), ("rejected", "Rejected"), ("stale", "Out of date")];
pub const RUN_LABELS: [(&str, &str); 11] = [
    ("succeeded", "Done"),
    ("needs-you", "Needs You"),
    ("waiting-upstream", "Waiting on Upstream"),
    ("no-fix", "No Fix Yet"),
    ("partial", "Partial"),
    ("no-change", "No Change"),
    ("failed", "Failed"),
    ("cancelled", "Cancelled"),
    ("scheduled", "Scheduled"),
    ("queued", "Queued"),
    ("running", "Running"),
];
const ACTIONS: [(&str, &str); 12] = [
    ("upgrade-packages", "Upgrade packages"),
    ("kernel-upgrade", "Upgrade the kernel"),
    ("update-image", "Update the image"),
    ("manual-update", "Update by hand"),
    ("install-packages", "Install packages"),
    ("no-candidate", "No package with the fix"),
    ("use-fixed-image", "Deploy the fixed image"),
    ("rebuild", "Run the build again"),
    ("rebuild-image", "Rebuild the image"),
    ("waiting-upstream", "Waiting on upstream"),
    ("mitigated", "Mitigated"),
    ("no-fix", "No fix available"),
];
const RUNS: [&str; 7] = ["upgrade-packages", "install-packages", "kernel-upgrade", "update-image", "use-fixed-image", "rebuild", "rebuild-image"];
const CHANGES: [(&str, &str); 7] = [
    ("container", "Container"),
    ("stack-pull", "Stack"),
    ("stack", "Compose file"),
    ("git", "Merge request"),
    ("app", "App update"),
    ("plugin", "Plugin update"),
    ("manual", "By hand"),
];
const IDLE: [i64; 5] = [0, 30, 90, 180, 365];
const LIST_CHECKS: &str = "M13 5h8 M13 12h8 M13 19h8 M3 17l2 2 4-4 M3 7l2 2 4-4";

#[derive(Clone, Default)]
struct State {
    /// The generate form: name (empty: the default), Server, buckets.
    name: Option<String>,
    server: usize,
    buckets: Option<[bool; 4]>,
    /// Filters (an index into each list) and the archived view.
    archived: bool,
    status: usize,
    run: usize,
    idle: usize,
    env: usize,
    selected: Vec<String>,
    notice: String,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
}

fn state() -> State {
    STATE.with(|x| x.borrow().clone())
}

fn edit(f: impl FnOnce(&mut State)) {
    STATE.with(|x| f(&mut x.borrow_mut()));
}

pub fn reset() {
    STATE.with(|x| *x.borrow_mut() = State::default());
}

fn label(list: &[(&str, &str)], k: &str) -> String {
    list.iter().find(|x| x.0 == k).map(|x| x.1.to_string()).unwrap_or_else(|| k.to_string())
}

pub fn run_tone(x: &str) -> i32 {
    match x {
        "succeeded" => 1,
        "partial" | "needs-you" | "running" => 2,
        "failed" => 3,
        _ => 4,
    }
}

/// Step statuses, named for people (as the browser's runSummary.ts).
const STEP_LABELS: [(&str, &str); 18] = [
    ("succeeded", "Verified"),
    ("skipped", "Skipped"),
    ("excluded", "Excluded"),
    ("unchanged", "Unchanged"),
    ("manual", "By Hand"),
    ("stale", "Out of Date"),
    ("proposed", "Merge Request"),
    ("stopped", "Not Run"),
    ("failed", "Failed"),
    ("rolled-back", "Rolled Back"),
    ("rollback-failed", "Rollback Failed"),
    ("pending", "Not Started"),
    ("running", "Running"),
    ("interrupted", "Check This Step"),
    ("unverified", "Could Not Verify"),
    ("restart-needed", "Restart Needed"),
    ("waiting-upstream", "Waiting on Upstream"),
    ("no-fix", "No Fix Yet"),
];

/// What a run left waiting, apart from the verified findings: for a
/// restart, on upstream, with no fix yet (as the browser's waitingCounts).
pub fn waiting_counts(sm: &Value) -> Vec<String> {
    [("waitingRestart", "Waiting for Restart"), ("waitingUpstream", "Waiting on Upstream"), ("noFix", "No Fix Available")]
        .iter()
        .filter(|x| n(sm, x.0) > 0)
        .map(|x| format!("{} {}", n(sm, x.0), x.1))
        .collect()
}

/// The no-fix targets of a run's summary shown under step `index`, or, with
/// -1, in their own No Fix Available Yet section.
fn no_fix_targets(sm: &Value, index: i64) -> Vec<Value> {
    list(sm, "noFixTargets").iter().filter(|x| x["step"].as_i64().unwrap_or(-1) == index).cloned().collect()
}

fn findings_count(k: i64) -> String {
    format!("{k} {}", if k == 1 { "finding" } else { "findings" })
}

/// What a run achieved, from Core's summary: "X Of Y Findings Verified",
/// why a No Change run changed nothing, and what waits on a person (as the
/// browser's runSummary.ts).
pub fn run_summary(r: &Value) -> (String, String, String) {
    let sm = &r["summary"];
    let verified = format!("{} Of {} Findings Verified", n(sm, "verified"), n(sm, "targeted"));
    let plural = |k: usize, one: &str, many: &str| format!("{k} {}", if k == 1 { one } else { many });
    let mut why = String::new();
    if s(r, "status") == "no-change" {
        let steps = list(r, "steps");
        let count = |f: &dyn Fn(&Value) -> bool| steps.iter().filter(|x| f(x)).count();
        let host = |x: &Value| ["upgrade-packages", "install-packages", "kernel-upgrade"].contains(&&*s(x, "action"));
        let mut parts = vec![];
        let manual = count(&|x| s(x, "status") == "manual");
        if manual > 0 {
            parts.push(format!("{} left to you", plural(manual, "step was", "steps were")));
        }
        let proposed = count(&|x| s(x, "status") == "proposed");
        if proposed > 0 {
            parts.push(format!("{} waiting to be merged", plural(proposed, "merge request is", "merge requests are")));
        }
        let images = count(&|x| s(x, "status") == "unchanged" && !host(x));
        if images > 0 {
            parts.push(format!("{} already up to date", plural(images, "image was", "images were")));
        }
        let hosts = count(&|x| s(x, "status") == "unchanged" && host(x));
        if hosts > 0 {
            parts.push(format!("{} the newest packages", plural(hosts, "Server already had", "Servers already had")));
        }
        let skipped = count(&|x| s(x, "status") == "skipped");
        if skipped > 0 {
            parts.push(format!("{} nothing to run", plural(skipped, "step had", "steps had")));
        }
        let excluded = count(&|x| s(x, "status") == "excluded");
        if excluded > 0 {
            parts.push(format!("{} excluded from the plan", plural(excluded, "step was", "steps were")));
        }
        why = if parts.is_empty() { "Nothing changed.".into() } else { format!("Nothing changed: {}.", parts.join(", ")) };
    }
    let mut needs = vec![];
    let (manual, proposed) = (n(sm, "manual") as usize, n(sm, "proposed") as usize);
    if manual > 0 {
        needs.push(plural(manual, "step to do by hand", "steps to do by hand"));
    }
    if proposed > 0 {
        needs.push(plural(proposed, "merge request to merge", "merge requests to merge"));
    }
    let (restart, interrupted) = (n(sm, "restart") as usize, n(sm, "interrupted") as usize);
    if restart > 0 {
        needs.push(plural(restart, "step waits for a Server restart", "steps wait for a Server restart"));
    }
    if interrupted > 0 {
        needs.push(plural(interrupted, "step to check (stopped before it finished)", "steps to check (stopped before they finished)"));
    }
    let unverified = n(sm, "unverified") as usize;
    if unverified > 0 {
        needs.push(plural(unverified, "step whose findings could not be verified", "steps whose findings could not be verified"));
    }
    (verified, why, needs.join(", "))
}

fn step_tone(x: &str) -> i32 {
    match x {
        "succeeded" | "proposed" => 1,
        "manual" | "rolled-back" | "running" | "interrupted" | "unverified" | "restart-needed" => 2,
        "stale" | "failed" | "rollback-failed" => 3,
        _ => 4,
    }
}

fn plan_tone(x: &str) -> i32 {
    match x {
        "reviewed" => 1,
        "rejected" | "stale" => 3,
        _ => 2,
    }
}

fn risk_tone(x: &str) -> i32 {
    match x {
        "low" => 1,
        "medium" => 2,
        "high" => 3,
        _ => 4,
    }
}

fn busy(p: &Value) -> bool {
    s(p, "status") == "pending" || matches!(s(&p["lastRun"], "status").as_ref(), "scheduled" | "queued" | "running")
}

/// The latest of created, reviewed and the last run, as seconds.
fn last_activity(p: &Value) -> i64 {
    let at = |x: &str| super::secs(x).unwrap_or(0);
    let run = &p["lastRun"];
    let r = if s(run, "finishedAt").is_empty() { s(run, "createdAt") } else { s(run, "finishedAt") };
    at(&s(p, "createdAt")).max(at(&s(p, "reviewedAt"))).max(at(&r))
}

fn default_name() -> String {
    format!("Remediation {}", day(&format!("{}T12:00:00Z", crate::rows::today())))
}

pub async fn extra(client: &wemanageit::Client, out: &mut Value) {
    let q: &[(&str, &str)] = if state().archived { &[("archived", "true")] } else { &[] };
    out["plans"] = client.call("GET", "/api/vulnerabilities/plans", q, None).await.unwrap_or(Value::Null);
}

/// The plans the filters leave.
fn shown(e: &Value) -> Vec<Value> {
    let st = state();
    let envs = servers(e);
    let now = super::now();
    super::vulngov::items(&e["plans"])
        .into_iter()
        .filter(|p| st.status == 0 || s(p, "status") == PLAN_STATUS[st.status - 1].0)
        .filter(|p| match st.run {
            0 => true,
            1 => !p["lastRun"].is_object(),
            k => s(&p["lastRun"], "status") == RUN_LABELS[k - 2].0,
        })
        .filter(|p| st.idle == 0 || now - last_activity(p) > IDLE[st.idle] * 86_400)
        .filter(|p| st.env == 0 || envs.get(st.env - 1).is_some_and(|x| s(&p["filter"], "environment") == x.0))
        .collect()
}

pub fn bands(e: &Value, _o: &Value, admin: bool, operator: bool) -> Vec<crate::KBand> {
    let st = state();
    let envs = servers(e);
    let mut out = vec![];
    if operator {
        let mut names = vec!["Every Server".to_string()];
        names.extend(envs.iter().map(|x| x.1.clone()));
        let b = st.buckets.unwrap_or([true, true, false, false]);
        let mut bar = crate::panels::filters(
            "vu-gen",
            vec![
                input("", &st.name.clone().unwrap_or_else(default_name), "Plan name", ""),
                choose("", &names, st.server, ""),
                check("P1", "", b[0]),
                check("P2", "", b[1]),
                check("P3", "", b[2]),
                check("P4", "", b[3]),
            ],
            &[480.0, 140.0, 40.0, 40.0, 40.0, 40.0],
        );
        let mut go = act("vu-gen-go", "Generate Plan", true);
        go.lead = LIST_CHECKS.into();
        bar.actions = super::model(vec![go]);
        out.push(one(bar));
    }
    if !st.notice.is_empty() {
        out.push(one(words("vu-plan-notice", &st.notice)));
    }
    let mut statuses = vec!["Any Status".to_string()];
    statuses.extend(PLAN_STATUS.iter().map(|x| x.1.to_string()));
    let mut runs = vec!["Any Last Run".to_string(), "Never Run".into()];
    runs.extend(RUN_LABELS.iter().map(|x| x.1.to_string()));
    let idle: Vec<String> = IDLE.iter().map(|d| if *d == 0 { "Any Age".to_string() } else { format!("Idle {d}+ Days") }).collect();
    let mut srv = vec!["Every Server".to_string()];
    srv.extend(envs.iter().map(|x| x.1.clone()));
    out.push(one(crate::panels::filters(
        "vu-plan-bar",
        vec![
            choose("", &["Active Plans".to_string(), "Archived Plans".to_string()], st.archived as usize, ""),
            choose("", &statuses, st.status, ""),
            choose("", &runs, st.run, ""),
            choose("", &idle, st.idle, ""),
            choose("", &srv, st.env, ""),
        ],
        &[170.0, 190.0, 190.0, 160.0, 170.0],
    )));
    let plans = shown(e);
    let picked: Vec<&Value> = plans.iter().filter(|p| st.selected.contains(&s(p, "id").into_owned())).collect();
    if admin && !picked.is_empty() {
        let k = picked.len();
        let mut b = words("vu-plan-sel", &format!("{k} plan{} selected", if k == 1 { "" } else { "s" }));
        b.buttons = super::model(vec![
            act("vu-plan-batch", if st.archived { "Restore Selected" } else { "Archive Selected" }, true),
            act("vu-plan-clear", "Clear Selection", false),
        ]);
        out.push(one(b));
    }
    let all = super::vulngov::items(&e["plans"]);
    if all.is_empty() {
        out.push(one(if st.archived {
            empty("vu-plans", "No Archived Plans", "Archived plans keep their runs and audit history, and can be restored.")
        } else {
            empty(
                "vu-plans",
                "No Remediation Plans",
                "A plan turns open findings into steps: package upgrades, fixed images, rebuilds, mitigations and documented no-fix conditions.",
            )
        }));
        return out;
    }
    if plans.is_empty() {
        out.push(one(words("vu-plans-none", "No plans match these filters.")));
        return out;
    }
    let rows = plans
        .iter()
        .map(|p| {
            let mut name = t(s(p, "name").into_owned()).link();
            name.lines = super::model(vec![line(12, format!("{}, {}", s(p, "createdBy"), day(&s(p, "createdAt"))), 0)]);
            let found: usize = list(p, "items").iter().map(|i| list(i, "findings").len()).sum();
            let steps = t(format!("{} steps, {found} findings", list(p, "items").len()));
            let status = s(p, "status").into_owned();
            let sl_label = label(&PLAN_STATUS, &status);
            let mut b: Vec<(&str, i32)> = vec![(sl_label.as_str(), plan_tone(&status))];
            if !s(p, "auto").is_empty() {
                b.push(("Automatic", 4));
            }
            let mut sl = vec![badges(&b)];
            if !s(p, "reviewedBy").is_empty() {
                sl.push(line(12, format!("{}, {}", s(p, "reviewedBy"), day(&s(p, "reviewedAt"))), 0));
            }
            if !s(p, "archivedAt").is_empty() {
                sl.push(line(12, format!("Archived by {}, {}", s(p, "archivedBy"), day(&s(p, "archivedAt"))), 0));
            }
            let run = &p["lastRun"];
            let last = if run.is_object() {
                let rs = s(run, "status").into_owned();
                let rl = label(&RUN_LABELS, &rs);
                let at = if s(run, "finishedAt").is_empty() { s(run, "createdAt") } else { s(run, "finishedAt") };
                lines(vec![badges(&[(rl.as_str(), run_tone(&rs))]), line(12, day(&at), 0)])
            } else {
                lines(vec![line(3, "Never run", 0)])
            };
            let mut cells = vec![name, steps, lines(sl), last];
            if admin {
                let mut tick = t(format!("Select {}", s(p, "name"))).tone(if st.archived || !busy(p) { 19 } else { 20 });
                tick.on = st.selected.contains(&s(p, "id").into_owned());
                cells.insert(0, tick);
            }
            row(cells)
        })
        .collect();
    let selectable: Vec<String> = plans.iter().filter(|p| st.archived || !busy(p)).map(|p| s(p, "id").into_owned()).collect();
    let all_on = !selectable.is_empty() && selectable.iter().all(|x| st.selected.contains(x));
    let head = if all_on { "[x]" } else { "[ ]" };
    let k = if admin {
        table(sec("vu-plans", 0, ""), &[head, "Plan", "Steps", "Status", "Last run"], &[0.05, 0.35, 0.2, 0.22, 0.18], rows)
    } else {
        table(sec("vu-plans", 0, ""), &["PLAN", "STEPS", "STATUS", "LAST RUN"], &[0.38, 0.2, 0.24, 0.18], rows)
    };
    out.push(one(k));
    out
}

// ---- The plan -----------------------------------------------------------------------

fn minutes(x: i64) -> String {
    if x < 60 {
        format!("{x} s")
    } else {
        format!("{} min", (x as f64 / 60.0).round() as i64)
    }
}

fn button_row(key: &'static str, labels: &[&str], last_primary: bool) -> F {
    let mut b = F::new(key, "", FK::Note);
    b.button = labels.first().map(|x| x.to_string()).unwrap_or_default();
    b.button2 = labels.get(1).map(|x| x.to_string()).unwrap_or_default();
    b.button3 = labels.get(2).map(|x| x.to_string()).unwrap_or_default();
    if last_primary {
        b.pressed = -5;
    } else {
        b.pressed = -1;
    }
    b
}

/// Whether a step's own exclusions leave nothing of it to run.
fn whole_step(p: &Value, i: usize) -> bool {
    let item = &p["items"][i];
    let sub = !p["procedures"][i.to_string()].is_null();
    let mine: Vec<Value> =
        list(p, "exclusions").iter().filter(|x| n(x, "step") as usize == i && !(sub && x["auto"].as_bool() == Some(true))).cloned().collect();
    if mine.iter().any(|x| s(x, "environmentId").is_empty()) {
        return true;
    }
    let places = list(item, "places");
    !places.is_empty()
        && places.iter().all(|pl| {
            mine.iter().any(|x| {
                s(x, "environmentId") == s(pl, "environmentId") && {
                    let cs: Vec<String> = list(x, "containers").iter().filter_map(|c| c.as_str().map(String::from)).collect();
                    cs.is_empty() || list(pl, "containers").iter().all(|c| cs.iter().any(|y| Some(y.as_str()) == c.as_str()))
                }
            })
        })
}

fn where_of(x: &Value) -> String {
    if s(x, "environmentId").is_empty() {
        return "The whole step".into();
    }
    let cs: Vec<String> = list(x, "containers").iter().filter_map(|c| c.as_str().map(String::from)).collect();
    if cs.is_empty() {
        s(x, "environment").into_owned()
    } else {
        format!("{} on {}", cs.join(", "), s(x, "environment"))
    }
}

/// The web's plan dialog.
pub fn plan_form(p: &Value, runs: &Value, ctx: &Value) -> Form {
    let admin = ctx["admin"].as_bool() == Some(true);
    let operator = ctx["operator"].as_bool() == Some(true);
    let policy = &ctx["policy"];
    let archived = !s(p, "archivedAt").is_empty();
    let status = s(p, "status").into_owned();
    let auto = !s(p, "auto").is_empty();
    let mut fields = vec![];
    if archived {
        fields.push(boxed(&format!("Archived by {} on {}. It is not changed or run until it is restored.", s(p, "archivedBy"), day(&s(p, "archivedAt")))));
    }
    if admin {
        if archived {
            fields.push(button_row("vu-p-arch", &["Restore Plan"], false));
        } else if !busy(p) {
            fields.push(button_row("vu-p-arch", &["Archive Plan"], false));
        }
    }
    // Summary.
    let sm = &p["summary"];
    if sm.is_object() && n(p, "version") >= 2 {
        let dt = &sm["downtime"];
        let mut m = F::new("", "", FK::Note);
        m.table_head = vec!["CLEARS".into(), "PROBABLY CLEARS".into(), "REMAIN".into(), "RISK".into(), "DOWNTIME".into()];
        m.table = vec![vec![
            list(sm, "clears").len().to_string(),
            list(sm, "likely").len().to_string(),
            list(sm, "remains").len().to_string(),
            s(sm, "risk").into_owned(),
            minutes(n(dt, "seconds")),
        ]];
        m.table_details =
            vec![vec!["checked updates".into(), "not checked".into(), String::new(), String::new(), format!("longest {}", minutes(n(dt, "longest")))]];
        fields.push(m);
        fields.push(F::line("", &[(&format!("{}.", s(dt, "basis")), 4)]));
        let remains = list(sm, "remains");
        if !remains.is_empty() {
            fields.push(F::line("", &[(&format!("{} findings remain, and why", remains.len()), 1)]));
            for r in remains {
                let b = s(r, "bucket").into_owned();
                fields.push(F::line(
                    "",
                    &[
                        (&b, form_tone(bucket_tone(&b))),
                        (&s(r, "advisory"), 2),
                        (&format!("{} in {}", s(r, "package"), s(r, "target")), 0),
                        (&s(r, "reason"), 4),
                    ],
                ));
            }
        }
    }
    // Steps.
    let exclusions = list(p, "exclusions");
    let editable = admin && !auto && status != "stale";
    for (i, item) in list(p, "items").iter().enumerate() {
        let action = s(item, "action").into_owned();
        let tone = match action.as_str() {
            "no-fix" | "waiting-upstream" => 12,
            "mitigated" => 10,
            _ => 11,
        };
        let al = label(&ACTIONS, &action);
        let mut head: Vec<(String, i32)> = vec![(format!("{}.", i + 1), 4), (al, tone), (s(item, "target").into_owned(), 1)];
        if !s(item, "risk").is_empty() {
            head.push((format!("{} risk", s(item, "risk")), form_tone(risk_tone(&s(item, "risk")))));
        }
        if whole_step(p, i) {
            head.push(("Excluded".into(), 10));
        }
        let pieces: Vec<(&str, i32)> = head.iter().map(|x| (x.0.as_str(), x.1)).collect();
        fields.push(F::line("", &pieces));
        if !s(item, "detail").is_empty() {
            fields.push(F::line("", &[(&s(item, "detail"), 0)]));
        }
        for c in list(item, "changes") {
            let k = s(c, "kind");
            fields.push(F::line("", &[(&label(&CHANGES, &k), if k == "manual" { 12 } else { 10 }), (&s(c, "detail"), 0)]));
        }
        let pkgs = list(item, "packages");
        if !pkgs.is_empty() {
            let mut tb = F::new("", "", FK::Note);
            tb.table_head = vec!["PACKAGE".into(), "FROM".into(), "TO".into()];
            for x in pkgs {
                tb.table.push(vec![s(x, "name").into_owned(), s(x, "from").into_owned(), s(x, "to").into_owned()]);
                tb.table_details.push(vec![s(x, "repository").into_owned(), String::new(), String::new()]);
            }
            fields.push(tb);
        }
        if RUNS.contains(&action.as_str()) {
            if item["places"].is_null() {
                fields.push(F::line("", &[("Planned before plans recorded their Servers: make the plan again to run it.", 4)]));
            } else {
                let places: Vec<String> = list(item, "places")
                    .iter()
                    .map(|pl| {
                        let cs: Vec<String> = list(pl, "containers").iter().filter_map(|c| c.as_str().map(String::from)).collect();
                        if cs.is_empty() {
                            s(pl, "environment").into_owned()
                        } else {
                            format!("{} ({})", s(pl, "environment"), cs.join(", "))
                        }
                    })
                    .collect();
                let w = if places.is_empty() { "not in use on any Server".to_string() } else { places.join("; ") };
                fields.push(F::line("", &[(&format!("Changes only: {w}"), 4)]));
            }
        }
        // Exclusions.
        let sub = !p["procedures"][i.to_string()].is_null();
        for (ix, x) in exclusions.iter().enumerate().filter(|(_, x)| n(x, "step") as usize == i) {
            let manual = x["auto"].as_bool() == Some(true);
            let tail = if manual && sub { "; the substituted Procedure runs it instead." } else { "." };
            let mut l = F::line(
                "",
                &[(if manual { "Manual" } else { "Excluded" }, if manual { 12 } else { 10 }), (&format!("{}: {}{tail}", where_of(x), s(x, "reason")), 0)],
            );
            if editable && !manual {
                l.button = "Include Again".into();
                l.group = "include";
                l.weight = ix as f32;
            }
            fields.push(l);
            let small = if manual && !s(x, "project").is_empty() && !crate::nav::serves_module("stacks") {
                // Without Stacks (WeSecureIt) a Compose project is updated
                // where it is managed.
                format!("Update {} on {} in the tool that manages it, then scan again.", s(x, "project"), s(x, "environment"))
            } else if manual && !s(x, "project").is_empty() {
                format!("Save {} as a Stack on {} and make the plan again, or update it in the tool that manages it.", s(x, "project"), s(x, "environment"))
            } else if !manual {
                format!("By {}.", s(x, "by"))
            } else {
                String::new()
            };
            if !small.is_empty() {
                fields.push(F::line("", &[(&small, 4)]));
            }
        }
        if editable && RUNS.contains(&action.as_str()) && !whole_step(p, i) {
            let mut b = button_row("vu-p-excl", &["Exclude Step"], false);
            b.weight = i as f32;
            fields.push(b);
        }
        if let Some(proc) = p["procedures"][i.to_string()].as_str() {
            fields.push(F::line("", &[("Procedure", 12), ("Runs the Procedure", 0), (proc, 2), ("instead of this action.", 0)]));
        }
        if !s(item, "command").is_empty() {
            let mut c = F::new("", "", FK::Multi);
            c.value = s(item, "command").into_owned();
            c.mono = true;
            c.disabled = true;
            c.rows = c.value.lines().count().clamp(1, 8) as u32;
            fields.push(c);
        }
        let fs: Vec<String> = list(item, "findings").iter().map(|f| format!("{} ({})", s(f, "advisory"), s(f, "bucket"))).collect();
        if !fs.is_empty() {
            fields.push(F::line("", &[(&fs.join(", "), 3)]));
        }
    }
    // AI drafts.
    if operator && policy["ai"]["enabled"].as_bool() == Some(true) {
        fields.push(button_row("vu-p-ai", &["Explain the Update Risk", "Draft a Runbook"], false));
    }
    // Review.
    let approvals = s(&policy["patching"]["approval"], "mode") == "approvals";
    if auto {
        fields.push(boxed(&format!("Approved by the automatic rule {} in the policy, and scheduled for the next maintenance window.", s(p, "auto"))));
    }
    match status.as_str() {
        "pending" => fields.push(boxed("Waiting for an administrator in Approvals.")),
        "rejected" => {
            let note = if s(p, "reviewNote").is_empty() { String::new() } else { format!(": {}", s(p, "reviewNote")) };
            fields.push(boxed(&format!("Rejected by {}{note}.", s(p, "reviewedBy"))));
        }
        "stale" => fields.push(boxed("Out of date: make the plan again.")),
        _ => {}
    }
    if operator && !archived {
        let mut labels = vec!["Dry Run"];
        if approvals && (status == "draft" || status == "rejected") {
            labels.push("Request Approval");
        }
        fields.push(button_row("vu-p-review", &labels, false));
    }
    let dry = &p["dryRun"];
    if dry.is_object() {
        let ok = dry["ok"].as_bool() == Some(true);
        fields.push(F::line("", &[(if ok { "Dry run passed" } else { "The dry run found problems" }, if ok { 11 } else { 12 }), (&day(&s(dry, "at")), 4)]));
        for st in list(dry, "steps") {
            let env = if s(st, "environment").is_empty() { String::new() } else { format!(" on {}", s(st, "environment")) };
            let would = st["ok"].as_bool() == Some(true);
            fields.push(F::line(
                "",
                &[
                    (&format!("Step {}{env}", n(st, "index") + 1), 1),
                    (if would { "Would run" } else { "Would not run as planned" }, if would { 11 } else { 12 }),
                ],
            ));
            for c in list(st, "checks") {
                let detail = s(c, "detail");
                let tone = if c["ok"].as_bool() != Some(true) {
                    13
                } else if detail.starts_with("Warns:") {
                    12
                } else if s(c, "name") == "Excluded" {
                    10
                } else {
                    11
                };
                fields.push(F::line("", &[(&s(c, "name"), tone), (&detail, 4)]));
            }
            let changes: Vec<String> = list(st, "changes").iter().filter_map(|c| c.as_str().map(String::from)).collect();
            if !changes.is_empty() {
                fields.push(F::line("", &[(&changes.join("\n"), 2)]));
            }
            let restarts: Vec<String> = list(st, "restarts").iter().filter_map(|c| c.as_str().map(String::from)).collect();
            if !restarts.is_empty() {
                fields.push(F::line("", &[(&format!("Would restart {}.", restarts.join(", ")), 4)]));
            }
            if st["reboot"].as_bool() == Some(true) {
                fields.push(F::line("", &[("Needs a Server restart.", 4)]));
            }
            if !s(st, "simulation").is_empty() {
                fields.push(F::line("", &[("Package Manager Simulation", 1)]));
                fields.push(F::line("", &[(&s(st, "simulation"), 2)]));
            }
        }
    } else {
        fields.push(F::line("", &[("No dry run yet. It checks every step and changes nothing.", 4)]));
    }
    // Amendment.
    if admin && !auto && !archived && status != "stale" {
        // Standalone apps (WeSecureIt) fix findings by replacing images and
        // installing host packages only: substitutions a plan of the full
        // WeManageIt has can be cleared there, and none added.
        let full = crate::nav::is_full();
        let substitutions = full || p["procedures"].as_object().is_some_and(|m| !m.is_empty());
        fields.push(F::line("", &[(if substitutions { "Override and Procedure Substitutions" } else { "Override" }, 5)]));
        let by = if s(p, "amendedBy").is_empty() { String::new() } else { format!(" (last set by {})", s(p, "amendedBy")) };
        fields.push(F::line("", &[(&format!("Part of what is approved: saving returns the plan to draft, to be reviewed or approved again{by}."), 4)]));
        let mut ov = F::text("override", "Reason to run outside the maintenance windows");
        ov.value = s(p, "override").into_owned();
        let mut pr = F::text("procedures", "Procedures instead of steps (step=Procedure ID, comma-separated)");
        pr.mono = true;
        if !full {
            pr.hint = format!("Procedure substitutions are not included in {}: clear them to run the plan here.", crate::nav::product());
        }
        if let Some(m) = p["procedures"].as_object() {
            let mut v: Vec<(usize, String)> = m.iter().map(|(k, v)| (k.parse::<usize>().unwrap_or(0) + 1, v.as_str().unwrap_or("").to_string())).collect();
            v.sort();
            pr.value = v.iter().map(|(k, id)| format!("{k}={id}")).collect::<Vec<_>>().join(", ");
        }
        fields.push(ov);
        if substitutions {
            fields.push(pr);
        }
        fields.push(button_row("vu-p-amend", &["Save and Ask for Approval Again"], false));
    }
    // Runs.
    fields.push(F::line("", &[("Runs", 5)]));
    if admin && !archived && status == "reviewed" {
        let ov = s(p, "override");
        let words = if ov.is_empty() {
            "Runs only in the maintenance windows when they are required; set a reason on the plan to run outside them.".to_string()
        } else {
            format!("May run outside the maintenance windows: {ov}")
        };
        fields.push(F::line("", &[(&words, 4)]));
        fields.push(button_row("vu-p-run", &["Run in the Next Window", "Run Now"], true));
    }
    if status != "reviewed" {
        fields.push(F::line("", &[("Plans run once an administrator has reviewed them.", 4)]));
    }
    let all = super::vulngov::items(runs);
    if all.is_empty() {
        fields.push(F::line("", &[("Not run yet.", 4)]));
    }
    for r in &all {
        let rs = s(r, "status").into_owned();
        let at = [s(r, "startedAt"), s(r, "scheduledFor"), s(r, "createdAt")].into_iter().find(|x| !x.is_empty()).unwrap_or_default();
        let mut head: Vec<(String, i32)> = vec![(label(&RUN_LABELS, &rs), form_tone(run_tone(&rs)))];
        let (verified, why, needs) = run_summary(r);
        if !list(r, "steps").is_empty() {
            head.push((verified, 1));
        }
        head.push((format!("{}, {}", s(r, "requestedBy"), date(&at)), 4));
        if !s(r, "override").is_empty() {
            head.push((format!(" · outside the windows: {}", s(r, "override")), 4));
        }
        let pieces: Vec<(&str, i32)> = head.iter().map(|x| (x.0.as_str(), x.1)).collect();
        fields.push(F::line("", &pieces));
        let sm = &r["summary"];
        let waiting = waiting_counts(sm);
        if !waiting.is_empty() {
            fields.push(F::line("", &[(&waiting.join(" · "), 0)]));
        }
        if !why.is_empty() {
            fields.push(F::line("", &[(&why, 0)]));
        }
        if !needs.is_empty() {
            fields.push(F::line("", &[("Needs You", form_tone(2)), (&needs, 0)]));
        }
        // Steps with no fix are shown together below, each target once.
        for st in list(r, "steps").iter().filter(|x| s(x, "status") != "no-fix") {
            let ss = s(st, "status").into_owned();
            fields.push(F::line(
                "",
                &[(&label(&STEP_LABELS, &ss), form_tone(step_tone(&ss))), (&s(st, "target"), 1), (&format!("on {}", s(st, "environment")), 4)],
            ));
            if !s(st, "detail").is_empty() {
                fields.push(F::line("", &[(&s(st, "detail"), 0)]));
            }
            if ss == "succeeded" || ss == "restart-needed" {
                for m in list(st, "manual") {
                    fields.push(F::line("", &[(&format!("By hand: {}", m.as_str().unwrap_or("")), 4)]));
                }
            }
            let b = &st["backup"];
            if b.is_object() {
                let id: String = s(b, "runId").chars().take(8).collect();
                let ran = if b["ran"].as_bool() == Some(true) { " (run first)" } else { "" };
                fields.push(F::line("", &[(&format!("Backup: {} run {id} of {}{ran}", s(b, "policy"), date(&s(b, "finishedAt"))), 4)]));
            }
            let after = list(st, "after");
            for (k, x) in list(st, "before").iter().enumerate() {
                let a = after.get(k);
                let to = a.map(|a| short(&s(a, "imageId"))).filter(|x| !x.is_empty()).unwrap_or_else(|| "—".into());
                let health = a.map(|a| s(a, "health").into_owned()).filter(|x| !x.is_empty()).map(|h| format!(" ({h})")).unwrap_or_default();
                fields.push(F::line("", &[(&format!("{}: {} → {to}{health}", s(x, "name"), short(&s(x, "imageId"))), 3)]));
            }
            if !s(st, "workloads").is_empty() {
                fields.push(F::line("", &[(&s(st, "workloads"), 4)]));
            }
            let rb = &st["rollback"];
            if !s(rb, "condition").is_empty() {
                let res = if rb["attempted"].as_bool() == Some(true) { format!(" — {}", s(rb, "result")) } else { String::new() };
                fields.push(F::line("", &[(&format!("Rollback: {}{res}", s(rb, "condition")), 4)]));
            }
            // Always shown, zeros included; a step that never verified still
            // has all its findings reported.
            let (res, rem) = (list(st, "resolved").len(), list(st, "remaining").len());
            let still = if res + rem > 0 { rem } else { list(st, "findings").len().saturating_sub(res) };
            fields.push(F::line("", &[(&format!("{res} verified, {still} still reported"), 0)]));
            for x in no_fix_targets(sm, n(st, "index")) {
                fields.push(F::line("", &[(&format!("Also no fix available yet: {}", findings_count(n(&x, "findings"))), 4)]));
            }
        }
        let group = no_fix_targets(sm, -1);
        if !group.is_empty() {
            fields.push(F::line("", &[("No Fix Available Yet", 1)]));
            fields.push(F::line(
                "",
                &[("No fixed version is published for these findings, so there was nothing to run. A later scan picks up a fix once one exists.", 4)],
            ));
            for x in &group {
                let on = if s(x, "environment").is_empty() { String::new() } else { format!(" on {}", s(x, "environment")) };
                fields.push(F::line("", &[(&s(x, "target"), 1), (&format!("{on}: {}", findings_count(n(x, "findings"))), 4)]));
            }
        }
    }
    // Review footer.
    let footer = !(archived || status == "pending" || status == "stale" || (approvals && status != "reviewed"));
    if footer {
        if status == "reviewed" {
            let note = if s(p, "reviewNote").is_empty() { String::new() } else { format!(": {}", s(p, "reviewNote")) };
            fields.push(F::line("", &[(&format!("Reviewed by {} on {}{note}", s(p, "reviewedBy"), day(&s(p, "reviewedAt"))), 4)]));
        } else if admin {
            let mut nt = F::text("note", "");
            nt.placeholder = "Review note".into();
            nt.button = "Mark Reviewed".into();
            nt.pressed = -2;
            fields.push(nt);
        }
    }
    let mut f = Form::new("vu-plan", &s(p, "name"), "GET", "", fields);
    f.wide = true;
    f.submit = String::new();
    f.cancel = String::new();
    f.data = json!({"plan": p, "ctx": ctx});
    f.act = Some(plan_button);
    f
}

fn boxed(words: &str) -> F {
    let mut x = F::new("", "", FK::Note);
    x.hint = words.into();
    x.frame = 4;
    x
}

fn plan_button(app: &crate::App, at: usize, which: usize) {
    let picked = app.form.borrow().as_ref().and_then(|f| {
        let x = f.fields.get(at)?;
        let label = [&x.button, &x.button2, &x.button3].get(which).map(|l| l.to_string()).unwrap_or_default();
        let get = |k: &str| f.get(k).map(|d| d.value.clone()).unwrap_or_default();
        Some((label, x.weight as usize, f.data.clone(), get("note"), get("override"), get("procedures")))
    });
    let Some((label, weight, data, note, over, procs)) = picked else { return };
    let p = &data["plan"];
    let id = s(p, "id").into_owned();
    let path = |tail: &str| format!("{}{tail}", wemanageit::path("/api/vulnerabilities/plans/{id}", &[("id", &id)]));
    match label.as_str() {
        "Archive Plan" | "Restore Plan" => {
            let verb = if label == "Archive Plan" { "archive" } else { "restore" };
            app.close_form();
            batch(app, verb, vec![id]);
        }
        "Exclude Step" => {
            let mut f = exclude_form(p, weight);
            f.data = json!({"plan": p, "ctx": data["ctx"]});
            app.open_form(f);
        }
        "Include Again" => {
            call(app, "DELETE", path(&format!("/exclusions/{weight}")), None, reopen);
        }
        "Explain the Update Risk" | "Draft a Runbook" => {
            let kind = if label == "Draft a Runbook" { "runbook" } else { "update-risk" };
            app.close_form();
            job(app, "/api/vulnerabilities/drafts".into(), json!({"kind": kind, "subject": id}));
        }
        "Dry Run" => {
            app.close_form();
            job(app, path("/dry-run"), json!({}));
        }
        "Request Approval" => call(app, "POST", path("/approval"), Some(json!({})), |app, _| reload_plan(app)),
        "Save and Ask for Approval Again" => {
            let mut map = serde_json::Map::new();
            for pair in procs.split(',').map(str::trim).filter(|x| !x.is_empty()) {
                let (k, v) = pair.split_once('=').unwrap_or(("", ""));
                match k.trim().parse::<usize>() {
                    Ok(k) if k >= 1 && !v.trim().is_empty() => {
                        map.insert((k - 1).to_string(), json!(v.trim()));
                    }
                    _ => return app.summary("Write substitutions as step=Procedure ID, such as 2=…"),
                }
            }
            call(app, "PUT", path("/amendment"), Some(json!({"override": over, "procedures": map})), reopen);
        }
        "Run in the Next Window" => call(app, "POST", path("/runs"), Some(json!({"when": "window"})), |app, v| {
            app.summary(format!("Scheduled for {}.", date(&s(v, "scheduledFor"))));
            reload_plan(app);
        }),
        "Run Now" => {
            app.close_form();
            job(app, path("/runs"), json!({"when": "now"}));
        }
        "Mark Reviewed" => call(app, "PUT", path("/review"), Some(json!({"note": note})), |app, _| {
            app.close_form();
            again(app);
        }),
        _ => {}
    }
}

/// Shows the plan Core answered with, and reads the list again.
fn reopen(app: &crate::App, p: &Value) {
    let ctx = app.form.borrow().as_ref().map(|f| f.data["ctx"].clone()).unwrap_or(Value::Null);
    open_plan_with(app, p.clone(), ctx);
    again(app);
}

fn reload_plan(app: &crate::App) {
    let (id, ctx) = app.form.borrow().as_ref().map(|f| (s(&f.data["plan"], "id").into_owned(), f.data["ctx"].clone())).unwrap_or_default();
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("GET", &wemanageit::path("/api/vulnerabilities/plans/{id}", &[("id", &id)]), &[], None).await;
        crate::on_ui(move |app, _| {
            if let Ok(p) = r {
                open_plan_with(app, p, ctx);
            }
            again(app);
        });
    });
}

fn open_plan_with(app: &crate::App, p: Value, ctx: Value) {
    let Some(client) = app.client() else {
        // The demo: its runs beside the plan.
        if let Some((_, e)) = super::vulnerabilities::data(app) {
            app.open_form(plan_form(&p, &e["runs"], &ctx));
        }
        return;
    };
    let id = s(&p, "id").into_owned();
    app.rt.spawn(async move {
        let runs = client.call("GET", "/api/vulnerabilities/runs", &[("plan", id.as_str())], None).await.unwrap_or(Value::Null);
        crate::on_ui(move |app, _| app.open_form(plan_form(&p, &runs, &ctx)));
    });
}

fn open_plan(app: &crate::App, o: &Value, e: &Value, id: &str) {
    let (admin, operator) =
        app.ui.upgrade().map(|ui| super::vulnerabilities::role(&slint::ComponentHandle::global::<crate::AppState>(&ui), e)).unwrap_or((false, false));
    let ctx = json!({"admin": admin, "operator": operator, "policy": o["policy"]});
    if let Some(p) = e.get("plan").filter(|p| s(p, "id") == id) {
        return app.open_form(plan_form(p, &e["runs"], &ctx));
    }
    let Some(client) = app.client() else { return };
    let id = id.to_string();
    app.rt.spawn(async move {
        let r = client.call("GET", &wemanageit::path("/api/vulnerabilities/plans/{id}", &[("id", &id)]), &[], None).await;
        let runs = client.call("GET", "/api/vulnerabilities/runs", &[("plan", id.as_str())], None).await.unwrap_or(Value::Null);
        crate::on_ui(move |app, _| match r {
            Ok(p) => app.open_form(plan_form(&p, &runs, &ctx)),
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

/// The web's inline Exclude form for step i.
fn exclude_form(p: &Value, i: usize) -> Form {
    let mut opts = vec![("step".to_string(), "The Whole Step".to_string())];
    for pl in list(&p["items"][i], "places") {
        let env = s(pl, "environmentId").into_owned();
        opts.push((format!("env:{env}"), format!("Server {}", s(pl, "environment"))));
        for c in list(pl, "containers") {
            let c = c.as_str().unwrap_or("");
            opts.push((format!("ctr:{env}:{c}"), format!("Container {c} on {}", s(pl, "environment"))));
        }
    }
    let what = F::new("what", "What to exclude", FK::Select(opts));
    let mut every = F::new("every", "In every step", FK::Check);
    every.hidden = true;
    let mut reason = F::text("reason", "Reason").required();
    reason.placeholder = "Reason, such as managed in Komodo".into();
    let path = wemanageit::path("/api/vulnerabilities/plans/{id}/exclusions", &[("id", &s(p, "id"))]);
    let mut f = Form::new("vu-exclude", &format!("Exclude Step {}", i + 1), "PUT", &path, vec![what, every, reason]);
    f.submit = "Exclude".into();
    f.base = json!({"step": i});
    f.adjust = |f| {
        let step = f.get("what").map(|x| x.chosen == 0).unwrap_or(true);
        if let Some(x) = f.fields.iter_mut().find(|x| x.key == "every") {
            x.hidden = step;
        }
    };
    f.ready = |f| f.get("reason").is_some_and(|x| !x.value.trim().is_empty());
    f.shape = |_, body| {
        let what = body["what"].as_str().unwrap_or("step").to_string();
        let every = body["every"].as_bool() == Some(true);
        let mut out = json!({"reason": body["reason"]});
        let parts: Vec<&str> = what.splitn(3, ':').collect();
        if parts.len() >= 2 {
            out["environmentId"] = json!(parts[1]);
        }
        if parts.len() == 3 && parts[0] == "ctr" {
            out["container"] = json!(parts[2]);
        }
        if !(every && what != "step") {
            out["steps"] = json!([body["step"]]);
        }
        *body = out;
    };
    f.answer = None;
    f.done = "Excluded.".into();
    f.saved = Some(again);
    f
}

fn batch(app: &crate::App, verb: &'static str, ids: Vec<String>) {
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("POST", &format!("/api/vulnerabilities/plans/{verb}"), &[], Some(json!({"ids": ids}))).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => {
                let done = list(&v, "done").len();
                let mut words = format!("{} {done} plan{}.", if verb == "archive" { "Archived" } else { "Restored" }, if done == 1 { "" } else { "s" });
                for x in list(&v, "skipped") {
                    let name = if s(x, "name").is_empty() { s(x, "id") } else { s(x, "name") };
                    words.push_str(&format!(" Skipped {name}: {}.", s(x, "reason")));
                }
                edit(|x| {
                    x.notice = words;
                    x.selected.clear();
                });
                again(app);
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

fn generate(app: &crate::App, e: &Value) {
    let st = state();
    let envs = servers(e);
    let env = if st.server == 0 { String::new() } else { envs.get(st.server - 1).map(|x| x.0.clone()).unwrap_or_default() };
    let b = st.buckets.unwrap_or([true, true, false, false]);
    let prio: Vec<&str> = ["P1", "P2", "P3", "P4"].iter().zip(b).filter(|x| x.1).map(|x| *x.0).collect();
    let name = st.name.clone().unwrap_or_else(default_name);
    let body = json!({"name": name, "filter": {"environment": env, "priority": prio}});
    let Some(client) = app.client() else { return };
    let o = super::vulnerabilities::data(app).map(|x| x.0).unwrap_or(Value::Null);
    let e = e.clone();
    app.rt.spawn(async move {
        let r = client.call("POST", "/api/vulnerabilities/plans", &[], Some(body)).await;
        crate::on_ui(move |app, _| match r {
            Ok(p) => {
                open_plan(app, &o, &e, &s(&p, "id"));
                again(app);
            }
            Err(err) => app.summary(crate::pages::explain(&err)),
        });
    });
}

// ---- Clicks -------------------------------------------------------------------------

pub fn panel_act(app: &crate::App, o: &Value, e: &Value, sid: &str, id: &str, row: i32, _item: i32) -> bool {
    let i = row.max(0) as usize;
    match (sid, id) {
        (_, "vu-gen-go") => generate(app, e),
        ("vu-gen", "toggle") => {
            let k = (row - 2).clamp(0, 3) as usize;
            edit(|x| {
                let mut b = x.buckets.unwrap_or([true, true, false, false]);
                b[k] = !b[k];
                x.buckets = Some(b);
            });
            app.render();
        }
        ("vu-plans", "link") => {
            if let Some(p) = shown(e).get(i) {
                open_plan(app, o, e, &s(p, "id"));
            }
        }
        ("vu-plans", "head-check") => {
            let st = state();
            let ids: Vec<String> = shown(e).iter().filter(|p| st.archived || !busy(p)).map(|p| s(p, "id").into_owned()).collect();
            let all_on = !ids.is_empty() && ids.iter().all(|x| st.selected.contains(x));
            edit(|x| if all_on { x.selected.clear() } else { x.selected = ids });
            app.render();
        }
        ("vu-plans", "cell-check") => {
            if let Some(p) = shown(e).get(i) {
                if !state().archived && busy(p) {
                    return true;
                }
                let pid = s(p, "id").into_owned();
                edit(|x| {
                    if let Some(at) = x.selected.iter().position(|y| *y == pid) {
                        x.selected.remove(at);
                    } else {
                        x.selected.push(pid);
                    }
                });
                app.render();
            }
        }
        (_, "vu-plan-batch") => {
            let st = state();
            let ids: Vec<String> = shown(e).iter().map(|p| s(p, "id").into_owned()).filter(|x| st.selected.contains(x)).collect();
            batch(app, if st.archived { "restore" } else { "archive" }, ids);
        }
        (_, "vu-plan-clear") => {
            edit(|x| x.selected.clear());
            app.render();
        }
        _ => return false,
    }
    true
}

pub fn panel_pick(app: &crate::App, _o: &Value, _e: &Value, sid: &str, id: &str, i: i32) -> bool {
    let ix = i.max(0) as usize;
    match (sid, id) {
        ("vu-gen", "row-1") => edit(|x| x.server = ix),
        ("vu-plan-bar", "row-0") => {
            edit(|x| {
                x.archived = ix == 1;
                x.notice.clear();
                x.selected.clear();
            });
            again(app);
            return true;
        }
        ("vu-plan-bar", "row-1") => edit(|x| x.status = ix),
        ("vu-plan-bar", "row-2") => edit(|x| x.run = ix),
        ("vu-plan-bar", "row-3") => edit(|x| x.idle = ix),
        ("vu-plan-bar", "row-4") => edit(|x| x.env = ix),
        _ => return false,
    }
    app.render();
    true
}

pub fn panel_edit(_app: &crate::App, sid: &str, row: i32, text: &str) -> bool {
    if sid == "vu-gen" && row == 0 {
        edit(|x| x.name = Some(text.to_string()));
        return true;
    }
    false
}

pub fn demo_form(id: &str, o: &Value, e: &Value, _ctx: &Value) -> Option<Form> {
    let ctx = json!({"admin": true, "operator": true, "policy": o["policy"]});
    match id {
        "plan" => Some(plan_form(&e["plan"], &e["runs"], &ctx)),
        "exclude" => Some(exclude_form(&e["plan"], 0)),
        _ => super::vulnpolicy::demo_form(id, o),
    }
}
