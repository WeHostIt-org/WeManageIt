//! Vulnerabilities (mockup 25): open findings with their workflow,
//! exceptions waiting for a decision, the deploy gate's decisions and the
//! SBOMs scanned. Remediation plans, policy and uploads stay in the browser.

use serde_json::{json, Value};

use super::catalog::{due, facts, first, joined, list, n, plural, s, severity, stat, tag_cell, time, with_id, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, row};
use crate::{Stat, TableCell};

fn workflow(state: &str) -> (&'static str, i32) {
    match state {
        "investigating" => ("Investigating", 4),
        "fix_pending" => ("Fix Pending", 2),
        "mitigated" => ("Mitigated", 1),
        "verified" => ("Verified", 1),
        "accepted" => ("Accepted", 0),
        _ => ("New", 0),
    }
}

fn finding_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let resources = list(v, "resources");
    let names: Vec<String> = resources.iter().map(|r| s(r, "environment").into_owned()).fold(vec![], |mut acc, x| {
        if !acc.contains(&x) {
            acc.push(x);
        }
        acc
    });
    let place = match names.len() {
        0 => s(&v["artifact"], "name").into_owned(),
        1 | 2 => names.join(", "),
        k => format!("{}, {} +{}", names[0], names[1], k - 2),
    };
    let fixed = s(v, "fixed");
    let mut prio = format!("P{}", n(v, "priority").clamp(1, 4));
    if v["kev"].as_bool() == Some(true) {
        prio.push_str(" · known exploited");
    }
    let (sev, tone) = severity(&s(v, "severity"));
    let (wf, wf_tone) = workflow(&s(v, "workflow"));
    let owner = s(&v["owner"], "username");
    let due = if v["overdue"].as_bool() == Some(true) { cell("Overdue", time(v, "dueAt", now, ""), 2) } else { cell(due(v, "dueAt", now), "", 0) };
    vec![
        cell(first(v, &["advisory", "id"]).into_owned(), s(v, "title").into_owned(), 0),
        cell(format!("{} {}", s(v, "package"), s(v, "installed")), if fixed.is_empty() { "no fix yet".to_string() } else { format!("fixed in {fixed}") }, 0),
        cell(sev, prio, tone),
        cell(plural(resources.len(), "resource"), place, 0),
        cell(wf, owner.into_owned(), wf_tone),
        due,
    ]
}

fn finding_side(v: &Value, now: i64) -> Side {
    let rows = list(v, "resources")
        .iter()
        .enumerate()
        .map(|(i, r)| {
            row(
                &i.to_string(),
                vec![
                    cell(s(r, "environment").into_owned(), "", 0),
                    cell(first(r, &["name", "reference"]).into_owned(), "", 0),
                    cell(crate::rows::title_case(&s(r, "kind")), "", 0),
                ],
            )
        })
        .collect();
    let mut text = vec![];
    if !s(v, "score").is_empty() {
        text.push(format!("Score {}", s(v, "score")));
    }
    if !s(v, "epss").is_empty() {
        text.push(format!("EPSS {}", s(v, "epss")));
    }
    text.push(format!("first seen {}", time(v, "firstSeen", now, "—")));
    let fixed = s(v, "fixed");
    let after = if fixed.is_empty() {
        "No fixed version yet.".to_string()
    } else {
        format!("Fixed in {fixed}: redeploy with a newer image or update the host packages.")
    };
    Side {
        title: first(v, &["advisory", "id"]).into_owned(),
        columns: vec![("Server", 130.0), ("Resource", 170.0), ("Kind", 80.0)],
        rows,
        empty: "No resources recorded.".into(),
        text: format!("{} · {}. {after}", s(v, "title"), text.join(" · ")),
        buttons: vec!["vu-investigating", "vu-fix"],
    }
}

fn findings_stats(items: &[Value]) -> Vec<Stat> {
    let count = |f: &dyn Fn(&Value) -> bool| items.iter().filter(|v| f(v)).count();
    vec![
        stat("Critical", count(&|v| s(v, "severity").eq_ignore_ascii_case("critical")), "open", 3),
        stat("High", count(&|v| s(v, "severity").eq_ignore_ascii_case("high")), "open", 2),
        stat("Known Exploited", count(&|v| v["kev"].as_bool() == Some(true)), "", 3),
        stat("Overdue", count(&|v| v["overdue"].as_bool() == Some(true)), "", 2),
    ]
}

const FINDING_ACTS: &[Act] = &[
    Act {
        id: "vu-investigating",
        label: "Investigating",
        primary: false,
        method: "PUT",
        path: |v| with_id("/api/vulnerabilities/findings/{}/workflow", v, "id"),
        body: |_| Some(json!({"state": "investigating"})),
        confirm: None,
        done: "Marked as being investigated.",
    },
    Act {
        id: "vu-fix",
        label: "Fix Pending",
        primary: true,
        method: "PUT",
        path: |v| with_id("/api/vulnerabilities/findings/{}/workflow", v, "id"),
        body: |_| Some(json!({"state": "fix_pending"})),
        confirm: None,
        done: "Marked as waiting for a fix.",
    },
];

fn exception_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let scope = match s(v, "scope").as_ref() {
        "all" => "Everywhere".to_string(),
        _ => first(v, &["scopeName", "scope"]).into_owned(),
    };
    vec![
        cell(s(v, "advisory").into_owned(), s(v, "package").into_owned(), 0),
        cell(crate::rows::title_case(&s(v, "kind")), "", 0),
        cell(scope, plural(n(v, "findings") as usize, "finding"), 0),
        cell(time(v, "requestedAt", now, "—"), format!("by {}", s(v, "requester")), 0),
        tag_cell(&s(v, "status"), s(v, "decidedBy").into_owned()),
        cell(time(v, "expiresAt", now, "Never"), "", 0),
    ]
}

fn exception_side(v: &Value, now: i64) -> Side {
    let mut side = facts(
        &format!("{} · {}", s(v, "advisory"), crate::rows::title_case(&s(v, "kind"))),
        &[
            ("Package", s(v, "package").into_owned()),
            ("Why", s(v, "justification").into_owned()),
            ("Requested", format!("{} by {}", time(v, "requestedAt", now, "—"), s(v, "requester"))),
            ("Expires", time(v, "expiresAt", now, "Never")),
            ("Decided", s(v, "decidedBy").into_owned()),
        ],
        "Approving records the findings it covers as they are now; findings that change later are no longer covered.".into(),
    );
    if s(v, "status") == "pending" {
        side.buttons = vec!["vu-reject", "vu-approve"];
    }
    side
}

const EXCEPTION_ACTS: &[Act] = &[
    Act {
        id: "vu-approve",
        label: "Approve",
        primary: true,
        method: "PUT",
        path: |v| (s(v, "status") == "pending").then(|| with_id("/api/vulnerabilities/exceptions/{}/decision", v, "id")).flatten(),
        body: |_| Some(json!({"approve": true, "note": ""})),
        confirm: None,
        done: "Exception approved.",
    },
    Act {
        id: "vu-reject",
        label: "Reject",
        primary: false,
        method: "PUT",
        path: |v| (s(v, "status") == "pending").then(|| with_id("/api/vulnerabilities/exceptions/{}/decision", v, "id")).flatten(),
        body: |_| Some(json!({"approve": false, "note": ""})),
        confirm: Some("Reject this exception?"),
        done: "Exception rejected.",
    },
];

fn gate_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let reasons = list(v, "reasons");
    vec![
        cell(s(v, "subject").into_owned(), reasons.first().and_then(Value::as_str).unwrap_or("").to_string(), 0),
        cell(crate::rows::title_case(&s(v, "kind")), "", 0),
        cell(crate::rows::or_dash(&s(v, "environment")).to_string(), "", 0),
        tag_cell(&s(v, "outcome").replace("warned", "warning").replace("blocked", "failed"), ""),
        cell(time(v, "at", now, "—"), "", 0),
    ]
}

fn gate_side(v: &Value, now: i64) -> Side {
    let rows = list(v, "reasons").iter().enumerate().map(|(i, r)| row(&i.to_string(), vec![cell(r.as_str().unwrap_or(""), "", 0)])).collect();
    Side {
        title: s(v, "subject").into_owned(),
        columns: vec![("Reason", 380.0)],
        rows,
        empty: "No reasons recorded.".into(),
        text: format!(
            "{} {} {}.{}",
            crate::rows::title_case(&s(v, "kind")),
            s(v, "outcome"),
            time(v, "at", now, ""),
            if list(v, "exceptions").is_empty() { String::new() } else { format!(" Exceptions applied: {}.", joined(v, "exceptions")) }
        ),
        buttons: vec![],
    }
}

fn open_total(v: &Value) -> i64 {
    v["open"].as_object().map(|o| o.values().filter_map(Value::as_i64).sum()).unwrap_or(0)
}

fn sbom_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let open = open_total(v);
    let crit = n(&v["open"], "critical");
    let scan = &v["lastScan"];
    vec![
        cell(first(v, &["name", "identity"]).into_owned(), s(v, "os").into_owned(), 0),
        cell(crate::rows::title_case(&s(v, "kind")), s(v, "platform").into_owned(), 0),
        cell(n(v, "components").to_string(), joined(v, "ecosystems"), 0),
        cell(
            open.to_string(),
            if crit > 0 { format!("{crit} critical") } else { String::new() },
            if crit > 0 {
                3
            } else if open > 0 {
                2
            } else {
                0
            },
        ),
        if scan.is_object() { tag_cell(&s(scan, "status"), time(scan, "at", now, "")) } else { cell("Never", "", 0) },
    ]
}

fn sbom_side(v: &Value, _: i64) -> Side {
    let rows = list(v, "resources")
        .iter()
        .enumerate()
        .map(|(i, r)| {
            row(
                &i.to_string(),
                vec![
                    cell(s(r, "environment").into_owned(), "", 0),
                    cell(first(r, &["name", "reference"]).into_owned(), crate::rows::title_case(&s(r, "kind")), 0),
                ],
            )
        })
        .collect();
    Side {
        title: first(v, &["name", "identity"]).into_owned(),
        columns: vec![("Server", 150.0), ("Used By", 230.0)],
        rows,
        empty: "Not in use on any server now.".into(),
        text: format!(
            "{} components ({}). Check Now looks for new vulnerabilities in it. The SBOM itself downloads in the browser.",
            n(v, "components"),
            crate::rows::or_dash(&s(v, "format"))
        ),
        buttons: vec!["vu-check"],
    }
}

const SBOM_ACTS: &[Act] = &[Act {
    id: "vu-check",
    label: "Check Now",
    primary: true,
    method: "POST",
    path: |_| Some("/api/vulnerabilities/candidates/check".into()),
    body: |v| Some(json!({"artifactId": s(v, "id")})),
    confirm: None,
    done: "Checking; the result shows on Executions.",
}];

pub static VULNERABILITIES: Spec = Spec {
    slug: "vulnerabilities",
    crumb: "Security & Access › Vulnerabilities",
    title: "Vulnerabilities",
    description: "Known vulnerabilities in the images your Servers run and in their packages, prioritized by exploitation, exposure and criticality.",
    tab_names: &["Findings", "Exceptions", "Gate", "SBOMs"],
    tabs: &[
        Tab {
            path: "/api/vulnerabilities/findings",
            query: &[("state", "open"), ("limit", "500")],
            items: Items::Auto,
            admin: false,
            columns: &[("Advisory", 280.0), ("Package", 190.0), ("Severity", 140.0), ("Where", 170.0), ("Workflow", 120.0), ("Due", 100.0)],
            cells: finding_cells,
            side: finding_side,
            detail: None,
            stats: Some(findings_stats),
            toolbar: &["vu-investigating", "vu-fix"],
            acts: FINDING_ACTS,
            empty: "No open vulnerabilities on the servers you can see.",
            body: None,
            chart: None,
            demo: demo_findings,
        },
        Tab {
            path: "/api/vulnerabilities/exceptions",
            query: &[],
            items: Items::Auto,
            admin: false,
            columns: &[("Advisory", 220.0), ("Kind", 100.0), ("Scope", 160.0), ("Requested", 160.0), ("Status", 120.0), ("Expires", 120.0)],
            cells: exception_cells,
            side: exception_side,
            detail: None,
            stats: None,
            toolbar: &["vu-reject", "vu-approve"],
            acts: EXCEPTION_ACTS,
            empty: "No exceptions. They are requested in the browser.",
            body: None,
            chart: None,
            demo: || json!([{"id": "x1", "kind": "accept", "advisory": "CVE-2026-1102", "package": "zlib", "scope": "all", "justification": "Not reachable: zlib is only used for logs", "requester": "alex", "requestedAt": "2026-11-17T10:00:00Z", "status": "pending", "findings": 6}]),
        },
        Tab {
            path: "/api/vulnerabilities/gate",
            query: &[("limit", "100")],
            items: Items::Auto,
            admin: false,
            columns: &[("Subject", 300.0), ("Kind", 110.0), ("Server", 150.0), ("Outcome", 120.0), ("When", 150.0)],
            cells: gate_cells,
            side: gate_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No build or deploy has met the gate yet.",
            body: None,
            chart: None,
            demo: || json!([{"id": "g1", "at": "2026-11-18T08:00:00Z", "kind": "deployment", "environment": "web-01", "subject": "web (nginx:1.27)", "outcome": "blocked", "reasons": ["CVE-2026-31337 is critical and known exploited"]}]),
        },
        Tab {
            path: "/api/vulnerabilities",
            query: &[],
            items: Items::At("/artifacts"),
            admin: false,
            columns: &[("Name", 280.0), ("Kind", 120.0), ("Components", 150.0), ("Open", 110.0), ("Last Scan", 160.0)],
            cells: sbom_cells,
            side: sbom_side,
            detail: None,
            stats: None,
            toolbar: &["vu-check"],
            acts: SBOM_ACTS,
            empty: "Nothing scanned yet.",
            body: None,
            chart: None,
            demo: || json!([{"id": "a1", "kind": "image", "name": "nginx:1.27", "os": "debian 12", "components": 142, "format": "cyclonedx", "ecosystems": ["deb"], "open": {"critical": 1, "high": 2}, "lastScan": {"status": "succeeded", "at": "2026-11-18T06:00:00Z"}, "resources": [{"environment": "web-01", "name": "web-nginx-1", "kind": "container"}]}]),
        },
    ],
    web: "/#Vulnerabilities",
    live: "api:/vulnerabilities",
    hint: "Findings: open, by priority · Investigating and Fix Pending set the workflow · Exceptions: Approve, Reject · Gate: recent build and deploy decisions · SBOMs: Check Now · remediation plans, policy and uploads stay in the browser",
};

fn demo_findings() -> Value {
    let ago = |d: i64| super::oncall::stamp(super::now() - d * 86_400);
    let res = |env: &str, name: &str, kind: &str| json!({"environment": env, "name": name, "kind": kind});
    json!([
        {"id": "f1", "advisory": "CVE-2026-31337", "title": "openssl: heap overflow in TLS 1.3 handshake", "package": "openssl", "installed": "3.0.13", "fixed": "3.0.15",
         "severity": "critical", "score": 9.8, "epss": 0.94, "priority": 1, "kev": true, "workflow": "new", "dueAt": ago(2), "overdue": true, "firstSeen": ago(6),
         "resources": [res("web-01", "nginx:1.27", "image"), res("web-02", "nginx:1.27", "image"), res("docker-03", "host packages", "host"), res("edge-ber-1", "traefik:3.1", "image")]},
        {"id": "f2", "advisory": "CVE-2026-28811", "title": "curl: auth header leak on redirect", "package": "curl", "installed": "8.5.0", "fixed": "8.9.1",
         "severity": "critical", "priority": 1, "workflow": "investigating", "owner": {"username": "alex"}, "dueAt": ago(-3), "firstSeen": ago(4), "resources": [res("gitlab", "gitlab-ce:18.5", "image")]},
        {"id": "f3", "advisory": "GHSA-x4q2-77mv", "title": "golang.org/x/net: HTTP/2 rapid reset", "package": "golang.org/x/net", "installed": "0.21.0", "fixed": "0.23.0",
         "severity": "high", "priority": 2, "workflow": "fix_pending", "owner": {"username": "kyle"}, "dueAt": ago(-9), "firstSeen": ago(3),
         "resources": [res("authentik", "authentik-server", "image"), res("authentik", "authentik-worker", "image")]},
        {"id": "f4", "advisory": "CVE-2026-1102", "title": "zlib: out-of-bounds read", "package": "zlib", "installed": "1.3", "severity": "high", "priority": 3,
         "workflow": "mitigated", "firstSeen": ago(20), "resources": [res("web-01", "host packages", "host"), res("web-02", "host packages", "host")]}
    ])
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn findings_say_where_and_when() {
        let items = demo_findings();
        let first = &items[0];
        let cells = finding_cells(first, super::super::now());
        assert_eq!(cells[1].sub.as_str(), "fixed in 3.0.15");
        assert_eq!(cells[2].sub.as_str(), "P1 · known exploited");
        assert_eq!(cells[3].text.as_str(), "4 resources");
        assert_eq!(cells[3].sub.as_str(), "web-01, web-02 +2");
        assert_eq!(cells[5].text.as_str(), "Overdue");
        let stats = findings_stats(items.as_array().unwrap());
        assert_eq!(stats.iter().map(|s| s.value.to_string()).collect::<Vec<_>>(), ["2", "2", "1", "1"]);
    }
}
