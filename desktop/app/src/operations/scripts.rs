//! Scripts (mockup 47): the workspace's scripts, where each runs (the web's
//! Where It Runs) and their recent runs. Run (with default arguments) and
//! Cancel. A script on Server hosts lists its host runs instead, each with
//! Show Servers: its result on every Server, with the output, as the web's
//! Server Results. Code, arguments and the editor stay in the browser.

use serde_json::{json, Value};

use super::catalog::{cancel_job, list, n, rows_of, run_cell, s, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, row, title_case};
use crate::TableCell;

fn last(v: &Value) -> &Value {
    &v["lastRun"]
}

/// A runtime's name as the web's: "sh" is Shell, not Sh.
fn runtime_name(id: &str) -> String {
    match id {
        "sh" => "Shell".into(),
        "powershell" => "PowerShell".into(),
        _ => title_case(id),
    }
}

/// Where a script runs, as the web's placementOf: only container runtimes
/// choose; settings from before placements with a Server mean a container
/// on it, anything else runs from WeManageIt.
fn placement(v: &Value) -> &'static str {
    if matches!(s(v, "runtime").as_ref(), "deno" | "sql" | "ssh") {
        return "core";
    }
    let st = &v["settings"];
    match s(st, "placement").as_ref() {
        "core" => "core",
        "container" => "container",
        "host" => "host",
        _ if !s(st, "environmentId").is_empty() => "container",
        _ => "core",
    }
}

/// The web's names for the three places.
fn where_name(p: &str) -> &'static str {
    match p {
        "host" => "Server Hosts",
        "container" => "Container on a Server",
        _ => "WeManageIt",
    }
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    let r = last(v);
    vec![
        cell(s(v, "name").into_owned(), s(v, "description").into_owned(), 0),
        cell(runtime_name(&s(v, "runtime")), "", 0),
        cell(where_name(placement(v)), "", 0),
        cell(format!("v{}", n(v, "version")), "", 0),
        run_cell(r, now, &s(r, "actor")),
        cell(time(v, "updatedAt", now, "—"), s(v, "updatedBy").into_owned(), 0),
    ]
}

/// A host run's or a Server's status tone, as the web's statusTone.
fn host_tone(state: &str) -> i32 {
    match state {
        "succeeded" => 1,
        "failed" | "interrupted" | "rejected" => 3,
        "offline" | "skipped" | "cancelled" => 2,
        _ => 0,
    }
}

/// A host run still under way, as the web's hostRunDone.
fn host_running(r: &Value) -> bool {
    matches!(s(r, "state").as_ref(), "waiting" | "queued" | "running")
}

/// What a host run ran: Draft Test or its version.
fn of(r: &Value) -> String {
    if r["test"].as_bool() == Some(true) {
        "Draft Test".into()
    } else {
        format!("Version {}", n(r, "version"))
    }
}

/// Recent runs, once loaded; on Server hosts, its host runs.
fn side(v: &Value, now: i64) -> Side {
    if placement(v) == "host" {
        return host_side(v, now);
    }
    let rows = rows_of(v, "detail", |r| {
        let kind = if r["test"].as_bool() == Some(true) { "Test" } else { "Run" };
        vec![cell(time(r, "createdAt", now, "—"), format!("{kind} · v{}", n(r, "version")), 0), tag_cell(&s(r, "state"), s(r, "actor").into_owned())]
    });
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Started", 200.0), ("State", 180.0)],
        rows: rows.into_iter().take(20).collect(),
        empty: if v.get("detail").is_some() { "No runs yet.".into() } else { "Loading its runs…".into() },
        text: "Run uses the default arguments and asks once more. Code, arguments and results are not shown here.".into(),
        buttons: if cancel_job(last(v)).is_some() { vec!["sc-cancel", "sc-run"] } else { vec!["sc-run"] },
    }
}

/// A script on Server hosts: its host runs (when, what, its state and the
/// Servers' summary, who), each with Show Servers.
fn host_side(v: &Value, now: i64) -> Side {
    let runs = list(v, "hostRuns");
    let rows = runs
        .iter()
        .take(20)
        .map(|r| {
            let state = s(r, "state");
            let mut x = row(
                "sc-servers",
                vec![
                    cell(time(r, "createdAt", now, "—"), format!("{} · {}", of(r), s(r, "actor")), 0),
                    cell(title_case(&state), s(r, "summaryText").into_owned(), host_tone(&state)),
                ],
            );
            x.button = "Show Servers".into();
            x
        })
        .collect();
    let loaded = v.get("hostRuns").is_some() || v.get("detail").is_some();
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Started", 200.0), ("State", 180.0)],
        rows,
        empty: if loaded { "No host runs yet.".into() } else { "Loading its runs…".into() },
        text: "Runs on each Server itself, through the agent; a run may wait for an Approval first. Run uses the default arguments and asks once more.".into(),
        buttons: if runs.first().is_some_and(host_running) { vec!["sc-host-cancel", "sc-run-host"] } else { vec!["sc-run-host"] },
    }
}

/// The web's duration: 840 ms, 1.20 s, 12.5 s, 2 min 5 s.
fn duration(ms: Option<i64>) -> String {
    match ms {
        None => "—".into(),
        Some(n) if n < 1000 => format!("{n} ms"),
        Some(n) if n < 10_000 => format!("{:.2} s", n as f64 / 1000.0),
        Some(n) if n < 60_000 => format!("{:.1} s", n as f64 / 1000.0),
        Some(n) => format!("{} min {} s", n / 60_000, ((n % 60_000) as f64 / 1000.0).round() as i64),
    }
}

/// A host run as the web's Server Results: the line under the title, then
/// its facts and each Server's status, reason, exit code, duration and
/// output.
fn results(r: &Value) -> (String, String) {
    let state = s(r, "state");
    let head = format!("{} · {} · {}", of(r), title_case(&state), s(r, "summaryText"));
    let approval = if r["waived"].as_bool() == Some(true) {
        "Ran Without Approval".to_string()
    } else if !s(r, "approvedBy").is_empty() {
        format!("{} by {}", if state == "rejected" { "Rejected" } else { "Approved" }, s(r, "approvedBy"))
    } else if state == "waiting" {
        "Waiting".into()
    } else {
        "—".into()
    };
    let mut out = vec![];
    if !s(r, "error").is_empty() {
        out.push(s(r, "error").into_owned());
        out.push(String::new());
    }
    if state == "waiting" {
        out.push("Waiting for an Approval under Approvals. Nothing runs on any Server until it is approved.".into());
        out.push(String::new());
    }
    for (k, key) in [("Runs As", "runAs"), ("Interpreter", "interpreter"), ("Script SHA-256", "scriptSha256"), ("Started By", "actor")] {
        out.push(format!("{k}: {}", s(r, key)));
    }
    out.push(format!("Approval: {approval}"));
    for t in list(r, "targets") {
        let status = s(t, "status");
        let exit = t["exitCode"].as_i64().map_or("—".to_string(), |c| c.to_string());
        out.push(String::new());
        out.push(format!("{} · {} · Exit Code {exit} · {}", s(t, "server"), title_case(&status), duration(t["durationMs"].as_i64())));
        if !s(t, "reason").is_empty() {
            out.push(s(t, "reason").into_owned());
        }
        let output = s(t, "output");
        if n(t, "bytes") > 0 || !output.is_empty() {
            let cut = if t["truncated"].as_bool() == Some(true) { " (last 1 MiB)" } else { "" };
            out.push(format!("Output from {}{cut}:", s(t, "server")));
            out.push(if output.is_empty() { "No output.".into() } else { output.trim_end().to_string() });
        }
    }
    (head, out.join("\n"))
}

/// Show Servers: the host run's Server Results in the split pane.
pub(crate) fn act(app: &crate::App, id: &str, path: &str) -> bool {
    if id != "sc-servers" {
        return false;
    }
    let Some(client) = app.client() else { return true };
    app.show_text("Server Results", "", "Loading…");
    let p = path.to_string();
    app.rt.spawn(async move {
        let got = client.call("GET", &p, &[], None).await;
        crate::on_ui(move |app, _| match got {
            Ok(r) => {
                let (head, text) = results(&r);
                app.show_text("Server Results", &head, &text);
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
    true
}

/// The host run a side row's Show Servers names.
fn chosen_run(v: &Value) -> Option<String> {
    let i = usize::try_from(n(v, "sideRow")).ok()?;
    with_id("/api/host-runs/{}", list(v, "hostRuns").get(i)?, "id")
}

const ACTS: &[Act] = &[
    Act {
        id: "sc-cancel",
        label: "Cancel",
        primary: false,
        method: "POST",
        path: |v| cancel_job(last(v)),
        body: |_| None,
        confirm: None,
        done: "Canceling the run.",
    },
    Act {
        id: "sc-run",
        label: "Run…",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/actions/{}/run", v, "id"),
        body: |v| Some(json!({"version": n(v, "version"), "arguments": {}})),
        confirm: Some("Run this script now, with its default arguments?"),
        done: "Script started; it shows on Executions.",
    },
    Act {
        id: "sc-run-host",
        label: "Run…",
        primary: true,
        method: "POST",
        path: |v| with_id("/api/actions/{}/run", v, "id"),
        body: |v| Some(json!({"version": n(v, "version"), "arguments": {}})),
        confirm: Some("Run this script on its Servers now, with its default arguments?"),
        done: "Host run started; Show Servers has each Server's result.",
    },
    Act {
        id: "sc-host-cancel",
        label: "Cancel",
        primary: false,
        method: "POST",
        path: |v| list(v, "hostRuns").first().filter(|r| host_running(r)).and_then(|r| with_id("/api/host-runs/{}/cancel", r, "id")),
        body: |_| None,
        confirm: None,
        done: "Canceling the host run.",
    },
    Act { id: "sc-servers", label: "Show Servers", primary: false, method: "GET", path: chosen_run, body: |_| None, confirm: None, done: "" },
];

pub static SCRIPTS: Spec = Spec {
    slug: "scripts",
    crumb: "Automation › Scripts",
    title: "Scripts",
    description: "Scripts in the workspace, run by hand, from flows or on a schedule.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/actions",
        query: &[("workspace", "{workspace}")],
        items: Items::Auto,
        admin: true,
        columns: &[("Script", 200.0), ("Runtime", 90.0), ("Where It Runs", 210.0), ("Version", 80.0), ("Last Run", 140.0), ("Updated", 130.0)],
        cells,
        side,
        // Host runs answer only for a script on Server hosts; a part that
        // fails is left out.
        detail: Some("detail=/api/actions/{id}/runs + hostRuns=/api/actions/{id}/host-runs"),
        stats: None,
        toolbar: &["sc-cancel", "sc-run"],
        acts: ACTS,
        empty: "No scripts in this workspace.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"id": "a1", "name": "export-orders", "description": "Orders to Parquet", "runtime": "python", "version": 6, "updatedBy": "alex", "updatedAt": "2026-11-11T10:00:00Z",
                 "settings": {"placement": "core"},
                 "lastRun": {"id": "j7", "state": "succeeded", "actor": "schedule", "createdAt": "2026-11-18T03:00:00Z"},
                 "detail": [{"id": "j7", "state": "succeeded", "actor": "schedule", "version": 6, "createdAt": "2026-11-18T03:00:00Z"}, {"id": "j6", "state": "failed", "actor": "kyle", "test": true, "version": 6, "createdAt": "2026-11-17T15:00:00Z"}]},
                {"id": "a2", "name": "rotate-logs", "runtime": "bash", "version": 2, "updatedBy": "kyle", "updatedAt": "2026-09-20T10:00:00Z", "settings": {"environmentId": "e1"}},
                {"id": "a3", "name": "patch-hosts", "description": "Security updates on every web Server", "runtime": "sh", "version": 3, "updatedBy": "kyle", "updatedAt": "2026-11-20T09:00:00Z",
                 "settings": {"placement": "host", "host": {"runAs": "root", "timeoutSeconds": 600, "targets": {"tags": ["web"]}}},
                 "hostRuns": [
                    {"id": "h2", "state": "waiting", "version": 3, "actor": "kyle", "createdAt": "2026-11-20T10:00:00Z", "summaryText": "Waiting for Approval"},
                    {"id": "h1", "state": "succeeded", "version": 2, "actor": "schedule", "createdAt": "2026-11-19T03:00:00Z", "summaryText": "2 Succeeded"}
                 ]}
            ])
        },
    }],
    web: "/#Actions",
    live: "api:/actions",
    hint: "Run… uses the default arguments (asks once more) · Cancel stops a run · Show Servers has a host run's result on each Server · code and arguments stay in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn where_it_runs_as_the_webs() {
        assert_eq!(placement(&json!({"runtime": "python", "settings": {"placement": "host"}})), "host");
        assert_eq!(placement(&json!({"runtime": "bash", "settings": {"environmentId": "e1"}})), "container");
        assert_eq!(placement(&json!({"runtime": "bash", "settings": {}})), "core");
        assert_eq!(placement(&json!({"runtime": "deno", "settings": {"placement": "host"}})), "core");
        assert_eq!(where_name("container"), "Container on a Server");
        assert_eq!(runtime_name("sh"), "Shell");
        assert_eq!(runtime_name("perl"), "Perl");
    }

    #[test]
    fn server_results_name_each_server() {
        let r = json!({"state": "succeeded", "version": 3, "summaryText": "1 Succeeded, 1 Offline", "runAs": "root", "interpreter": "/bin/sh", "scriptSha256": "ab", "actor": "kyle", "waived": true,
            "targets": [{"server": "web-01", "status": "succeeded", "exitCode": 0, "durationMs": 1200, "output": "ok\n", "bytes": 3},
                        {"server": "web-02", "status": "offline", "reason": "Server Offline", "durationMs": null}]});
        let (head, text) = results(&r);
        assert_eq!(head, "Version 3 · Succeeded · 1 Succeeded, 1 Offline");
        assert!(text.contains("Approval: Ran Without Approval"));
        assert!(text.contains("web-01 · Succeeded · Exit Code 0 · 1.20 s\nOutput from web-01:\nok"));
        assert!(text.contains("web-02 · Offline · Exit Code — · —\nServer Offline"));
        assert_eq!(duration(Some(125_000)), "2 min 5 s");
    }
}
