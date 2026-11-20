//! Software (mockup 26): every package found in images and hosts, and where
//! it runs. Read-only; exports stay in the browser.

use serde_json::{json, Value};

use super::catalog::{joined, list, n, s, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, row, title_case};
use crate::TableCell;

fn cells(v: &Value, _: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), "", 0),
        cell(s(v, "version").into_owned(), "", 0),
        cell(title_case(&s(v, "ecosystem")), "", 0),
        cell(or_dash(&joined(v, "licenses")).to_string(), "", 0),
        cell(n(v, "servers").to_string(), "", 0),
        cell(n(v, "stacks").to_string(), "", 0),
    ]
}

fn side(v: &Value, _: i64) -> Side {
    let rows = list(v, "uses")
        .iter()
        .enumerate()
        .map(|(i, u)| {
            row(
                &i.to_string(),
                vec![
                    cell(s(u, "serverName").into_owned(), "", 0),
                    cell(s(u, "resource").into_owned(), title_case(&s(u, "kind")), 0),
                    cell(or_dash(&s(u, "stack")).to_string(), "", 0),
                ],
            )
        })
        .collect();
    Side {
        title: format!("{} {}", s(v, "name"), s(v, "version")),
        columns: vec![("Server", 120.0), ("Where", 170.0), ("Stack", 110.0)],
        rows,
        empty: "Not found in use.".into(),
        text: format!(
            "{} · licenses {}. Up to 25 places are listed. Exports (CycloneDX, SPDX) are on the server's page in the browser.",
            s(v, "purl"),
            or_dash(&joined(v, "licenses"))
        ),
        buttons: vec![],
    }
}

pub static SOFTWARE: Spec = Spec {
    slug: "software",
    crumb: "Security & Access › Software",
    title: "Software",
    description: "Every package on your Servers and in the images they run, from the SBOMs vulnerability scans keep. Find which Servers and Stacks run a package or version.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/vulnerabilities/software",
        query: &[("limit", "1000")],
        items: Items::Auto,
        admin: false,
        columns: &[("Package", 280.0), ("Version", 150.0), ("Ecosystem", 120.0), ("Licenses", 180.0), ("Servers", 90.0), ("Stacks", 90.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No software indexed yet. Packages are indexed when images and hosts are scanned.",
        body: None,
        chart: None,
        demo,
    }],
    web: "/#Software",
    live: "api:/vulnerabilities/software",
    hint: "Read-only · the filter matches name, version, ecosystem and license · choose a package to see where it runs",
};

fn demo() -> Value {
    let pkg = |name: &str, version: &str, eco: &str, license: &str, servers: i64, stacks: i64| {
        json!({"name": name, "version": version, "ecosystem": eco, "licenses": [license], "servers": servers, "stacks": stacks,
               "purl": format!("pkg:{}/{name}@{version}", eco.to_lowercase())})
    };
    let mut items = vec![
        pkg("openssl", "3.0.13", "debian", "Apache-2.0", 9, 14),
        pkg("curl", "8.5.0", "alpine", "curl", 4, 6),
        pkg("golang.org/x/net", "0.21.0", "go", "BSD-3-Clause", 3, 3),
        pkg("express", "4.19.2", "npm", "MIT", 2, 2),
        pkg("zlib", "1.3", "debian", "Zlib", 12, 20),
        pkg("log4j-core", "2.24.1", "maven", "Apache-2.0", 1, 1),
    ];
    items[0]["uses"] = json!([
        {"serverName": "web-01", "kind": "image", "resource": "nginx:1.27", "stack": "web"},
        {"serverName": "web-02", "kind": "image", "resource": "nginx:1.27", "stack": "web"},
        {"serverName": "docker-03", "kind": "host", "resource": "host packages"},
        {"serverName": "edge-ber-1", "kind": "image", "resource": "traefik:3.1", "stack": "edge-proxy"}
    ]);
    Value::Array(items)
}
