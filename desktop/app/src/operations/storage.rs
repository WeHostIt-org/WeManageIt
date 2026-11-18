//! Storage (mockup 44): the workspace's stored files, with who wrote and
//! read them. Read-only: contents are never downloaded here, and uploads,
//! deletes and setup stay in the browser.

use serde_json::{json, Value};

use super::catalog::{facts, n, s, time, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash};
use crate::TableCell;

/// A size in bytes, as KB, MB or GB.
pub fn size(bytes: i64) -> String {
    let b = bytes as f64;
    match bytes {
        i64::MIN..=1023 => format!("{bytes} B"),
        1024..=1_048_575 => format!("{:.1} KB", b / 1024.0),
        1_048_576..=1_073_741_823 => format!("{:.1} MB", b / 1_048_576.0),
        _ => format!("{:.1} GB", b / 1_073_741_824.0),
    }
}

fn cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "path").into_owned(), or_dash(&s(v, "contentType")).to_string(), 0),
        cell(size(n(v, "size")), "", 0),
        cell(time(v, "modified", now, "—"), "", 0),
        cell(or_dash(&s(v, "writtenBy")).to_string(), "", 0),
        cell(n(v, "reads").to_string(), time(v, "readAt", now, ""), 0),
    ]
}

fn side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "path"),
        &[
            ("Size", size(n(v, "size"))),
            ("Type", s(v, "contentType").into_owned()),
            ("Modified", time(v, "modified", now, "")),
            ("Written By", s(v, "writtenBy").into_owned()),
            ("Written", time(v, "writtenAt", now, "")),
            ("Reads", n(v, "reads").to_string()),
            ("Last Read", time(v, "readAt", now, "")),
        ],
        "Contents are not downloaded here; open the file in the browser.".into(),
    )
}

pub static STORAGE: Spec = Spec {
    slug: "storage",
    crumb: "Automation › Storage",
    title: "Storage",
    description: "Files scripts and flows keep in the workspace's bucket.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/workspaces/{workspace}/storage/objects",
        query: &[("limit", "200")],
        items: Items::Files("/objects"),
        admin: false,
        columns: &[("File", 360.0), ("Size", 100.0), ("Modified", 150.0), ("Written By", 160.0), ("Reads", 120.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No files, or storage is not set up for this workspace.",
        body: None,
        chart: None,
        demo: || {
            json!([
                {"path": "reports/2026-11-17.csv", "size": 48210, "contentType": "text/csv", "modified": "2026-11-17T23:00:00Z", "writtenBy": "flow nightly-report", "reads": 3, "readAt": "2026-11-18T08:00:00Z"},
                {"path": "exports/orders.parquet", "size": 81264000, "contentType": "application/octet-stream", "modified": "2026-11-16T03:00:00Z", "writtenBy": "script export-orders", "reads": 0}
            ])
        },
    }],
    web: "/#Storage",
    live: "api:/workspaces",
    hint: "The first 200 files · contents, uploads, deletes and setup stay in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_stored_file_keeps_its_path() {
        let v = json!({"objects": [{"key": "a/b.csv", "size": 2048, "token": "x"}]});
        let list = super::super::catalog::items(v, &Items::Files("/objects"));
        assert_eq!(s(&list[0], "path"), "a/b.csv");
        assert!(list[0].get("token").is_none());
        assert_eq!(size(2048), "2.0 KB");
    }
}
