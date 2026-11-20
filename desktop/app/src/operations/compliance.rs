//! Compliance (mockup 27): open findings, waivers, drift and scans.
//! Frameworks, benchmarks, policies, plans and settings stay in the browser.
//! Drift's desired and actual values and raw scan reports are never fetched
//! into the list.

use serde_json::{json, Value};

use super::catalog::{facts, first, list, s, severity, stat, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, title_case};
use crate::{Stat, TableCell};

fn finding_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let (sev, tone) = severity(&s(v, "severity"));
    vec![
        cell(s(v, "title").into_owned(), s(v, "checkId").into_owned(), 0),
        cell(first(v, &["assetName", "asset"]).into_owned(), "", 0),
        cell(sev, "", tone),
        cell(title_case(&s(v, "source")), "", 0),
        tag_cell(&s(v, "state"), ""),
        cell(time(v, "firstSeen", now, "—"), "", 0),
    ]
}

/// A finding, from its detail (with the fix) once it has loaded.
fn finding_side(v: &Value, now: i64) -> Side {
    let controls = list(v, "controls")
        .iter()
        .map(|c| c.as_str().map(String::from).unwrap_or_else(|| first(c, &["name", "id"]).into_owned()))
        .collect::<Vec<_>>()
        .join(", ");
    let mut side = facts(
        &s(v, "title"),
        &[
            ("Asset", first(v, &["assetName", "asset"]).into_owned()),
            ("Check", s(v, "checkId").into_owned()),
            ("Severity", title_case(&s(v, "severity"))),
            ("Controls", controls),
            ("Why", s(v, "rationale").into_owned()),
            ("Fix", s(&v["fix"], "text").into_owned()),
            ("First Seen", time(v, "firstSeen", now, "")),
            ("Last Seen", time(v, "lastSeen", now, "")),
        ],
        "Scan Asset scans the server again to check a fix. Waivers are requested in the browser.".into(),
    );
    side.buttons = vec!["co-scan"];
    side
}

fn finding_stats(items: &[Value]) -> Vec<Stat> {
    let count = |level: &str| items.iter().filter(|v| s(v, "severity").eq_ignore_ascii_case(level)).count();
    vec![
        stat("Critical", count("critical"), "open", 3),
        stat("High", count("high"), "open", 2),
        stat("Medium", count("medium"), "open", 0),
        stat("Low", count("low"), "open", 0),
    ]
}

const FINDING_ACTS: &[Act] = &[Act {
    id: "co-scan",
    label: "Scan Asset",
    primary: true,
    method: "POST",
    path: |v| (!s(v, "asset").is_empty()).then(|| "/api/compliance/scans".to_string()),
    body: |v| Some(json!({"asset": s(v, "asset")})),
    confirm: None,
    done: "Scanning; the result shows on Executions.",
}];

fn waiver_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let owner = if v["ownerActive"].as_bool() == Some(false) { format!("{} (inactive)", s(v, "ownerName")) } else { s(v, "ownerName").into_owned() };
    vec![
        cell(s(v, "reason").into_owned(), title_case(&s(v, "kind")), 0),
        cell(title_case(&s(v, "severity")), "", 0),
        cell(owner, "", 0),
        cell(s(v, "covered").into_owned(), "", 0),
        tag_cell(&s(v, "status"), ""),
        cell(time(v, "expiresAt", now, "Never"), "", 0),
    ]
}

fn waiver_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "reason"),
        &[
            ("Kind", title_case(&s(v, "kind"))),
            ("Owner", s(v, "ownerName").into_owned()),
            ("Source", s(v, "source").into_owned()),
            ("Covers", s(v, "covered").into_owned()),
            ("Expires", time(v, "expiresAt", now, "Never")),
        ],
        "Nobody decides their own request.".into(),
    );
    if s(v, "status") == "pending" {
        side.buttons = vec!["co-reject", "co-approve"];
    }
    side
}

const WAIVER_ACTS: &[Act] = &[
    Act {
        id: "co-approve",
        label: "Approve",
        primary: true,
        method: "POST",
        path: |v| (s(v, "status") == "pending").then(|| with_id("/api/compliance/waivers/{}/decision", v, "id")).flatten(),
        body: |_| Some(json!({"approve": true})),
        confirm: None,
        done: "Waiver approved.",
    },
    Act {
        id: "co-reject",
        label: "Reject",
        primary: false,
        method: "POST",
        path: |v| (s(v, "status") == "pending").then(|| with_id("/api/compliance/waivers/{}/decision", v, "id")).flatten(),
        body: |_| Some(json!({"approve": false})),
        confirm: Some("Reject this waiver?"),
        done: "Waiver rejected.",
    },
];

fn drift_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "key").into_owned(), title_case(&s(v, "detector")), 0),
        cell(first(v, &["assetName", "asset"]).into_owned(), "", 0),
        tag_cell(&format!("{}", if s(v, "kind").is_empty() { "drifted".into() } else { s(v, "kind") }), ""),
        cell(time(v, "firstSeen", now, "—"), "", 0),
    ]
}

/// Drift names what changed; what it was and is stay in the browser, as
/// they can hold configuration values.
fn drift_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &s(v, "key"),
        &[
            ("Asset", first(v, &["assetName", "asset"]).into_owned()),
            ("Detector", title_case(&s(v, "detector"))),
            ("Change", title_case(&s(v, "kind"))),
            ("First Seen", time(v, "firstSeen", now, "")),
        ],
        "What it should be and what it is now show in the browser. Check Now looks for drift on this asset again.".into(),
    );
    side.buttons = vec!["co-drift"];
    side
}

const DRIFT_ACTS: &[Act] = &[Act {
    id: "co-drift",
    label: "Check Now",
    primary: true,
    method: "POST",
    path: |_| Some("/api/compliance/drift/check".into()),
    body: |v| Some(json!({"asset": s(v, "asset")})),
    confirm: None,
    done: "Checking for drift; the result shows on Executions.",
}];

fn scan_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "benchmarkId").into_owned(), "", 0),
        cell(s(v, "asset").into_owned(), "", 0),
        tag_cell(&s(v, "status"), s(v, "error").into_owned()),
        cell(s(v, "passed").into_owned(), "", 0),
        cell(time(v, "startedAt", now, "—"), super::took(&s(v, "startedAt"), v["finishedAt"].as_str()), 0),
    ]
}

fn scan_side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "benchmarkId"),
        &[
            ("Asset", s(v, "asset").into_owned()),
            ("Status", title_case(&s(v, "status"))),
            ("Error", s(v, "error").into_owned()),
            ("Started", time(v, "startedAt", now, "")),
            ("Passed", s(v, "passed").into_owned()),
        ],
        "The raw report opens in the browser, for administrators.".into(),
    )
}

pub static COMPLIANCE: Spec = Spec {
    slug: "compliance",
    crumb: "Security & Access › Compliance",
    title: "Compliance",
    description: "Hardening benchmarks, policies as code, configuration drift, waivers and auditor reports for the Servers, Stacks, clusters and endpoints you may see.",
    tab_names: &["Findings", "Waivers", "Drift", "Scans"],
    tabs: &[
        Tab {
            path: "/api/compliance/findings",
            query: &[("state", "open"), ("limit", "500")],
            items: Items::Auto,
            admin: false,
            columns: &[("Finding", 300.0), ("Asset", 160.0), ("Severity", 100.0), ("Source", 110.0), ("State", 100.0), ("First Seen", 140.0)],
            cells: finding_cells,
            side: finding_side,
            detail: Some("/api/compliance/findings/{id}"),
            stats: Some(finding_stats),
            toolbar: &["co-scan"],
            acts: FINDING_ACTS,
            empty: "No open findings.",
            body: None,
            chart: None,
            demo: demo_findings,
        },
        Tab {
            path: "/api/compliance/waivers",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Waiver", 280.0), ("Severity", 100.0), ("Owner", 130.0), ("Covers", 150.0), ("Status", 110.0), ("Expires", 130.0)],
            cells: waiver_cells,
            side: waiver_side,
            detail: None,
            stats: None,
            toolbar: &["co-reject", "co-approve"],
            acts: WAIVER_ACTS,
            empty: "No waivers. They are requested in the browser.",
            body: None,
            chart: None,
            demo: || json!([{"id": "w1", "reason": "Auditd replaced by Wazuh on docker-03", "kind": "finding", "severity": "low", "ownerName": "alex", "ownerActive": true, "status": "pending", "covered": "1 finding", "expiresAt": "2026-12-01T00:00:00Z"}]),
        },
        Tab {
            path: "/api/compliance/drift",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("What Changed", 320.0), ("Asset", 180.0), ("Change", 130.0), ("First Seen", 150.0)],
            cells: drift_cells,
            side: drift_side,
            detail: None,
            stats: None,
            toolbar: &["co-drift"],
            acts: DRIFT_ACTS,
            empty: "No drift.",
            body: None,
            chart: None,
            demo: || json!([{"id": "d1", "detector": "files", "asset": "web-01", "assetName": "web-01", "key": "/etc/ssh/sshd_config", "kind": "changed", "desired": "x", "actual": "y", "firstSeen": "2026-11-18T05:00:00Z"}]),
        },
        Tab {
            path: "/api/compliance/scans",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Benchmark", 240.0), ("Asset", 180.0), ("Status", 130.0), ("Passed", 90.0), ("Started", 160.0)],
            cells: scan_cells,
            side: scan_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No scans yet.",
            body: None,
            chart: None,
            demo: || json!([{"id": "s1", "benchmarkId": "cis-ubuntu-24", "asset": "web-01", "status": "succeeded", "passed": 212, "startedAt": "2026-11-18T06:00:00Z", "finishedAt": "2026-11-18T06:02:41Z"}]),
        },
    ],
    web: "/#Compliance",
    live: "api:/compliance",
    hint: "Findings: open first · Scan Asset scans the finding's server again · Waivers: Approve, Reject · Drift: Check Now · frameworks, benchmarks, policies, plans and settings stay in the browser",
};

fn demo_findings() -> Value {
    let at = |d: i64, clock: &str| format!("{}T{clock}:00Z", crate::rows::date(super::now() / 86_400 - d));
    json!([
        {"id": "c1", "checkId": "cis-ubuntu-24 · 5.2.8", "asset": "web-01", "assetName": "web-01", "source": "benchmark", "severity": "high", "state": "open",
         "title": "SSH allows password sign-in", "firstSeen": at(0, "06:12"), "controls": ["CIS 5.2.8", "ISO A.8.5"],
         "fix": {"text": "Set PasswordAuthentication no in sshd_config, then reload sshd."}},
        {"id": "c2", "checkId": "no-root", "asset": "gitlab", "assetName": "gitlab", "source": "policy", "severity": "medium", "state": "open", "title": "Container runs as root", "firstSeen": at(1, "22:40")},
        {"id": "c3", "checkId": "tls-expiry", "asset": "status.wehostit.org", "source": "endpoint", "severity": "medium", "state": "open", "title": "TLS certificate expires in 9 days", "firstSeen": at(2, "08:00")},
        {"id": "c4", "checkId": "cis-ubuntu-24 · 4.1.1", "asset": "docker-03", "source": "benchmark", "severity": "low", "state": "waived", "title": "Auditd not running", "firstSeen": at(19, "10:00")}
    ])
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn drift_never_keeps_values() {
        let mut v = (COMPLIANCE.tabs[2].demo)();
        super::super::catalog::scrub(&mut v);
        let side = drift_side(&v[0], super::super::now());
        let text: String = side.rows.iter().map(|r| format!("{r:?}")).collect();
        assert!(!text.contains("\"x\"") && side.text.contains("browser"));
        assert_eq!(finding_stats(demo_findings().as_array().unwrap())[2].value.as_str(), "2");
    }
}
