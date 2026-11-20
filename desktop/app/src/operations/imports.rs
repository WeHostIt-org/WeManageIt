//! Import (Integrations, administrators): past imports from Komodo and
//! Portainer, with each plan's servers and items and what became of them.
//! Reading a source, mapping servers and importing chosen items are native
//! forms (forms/integrations.rs); uploading Komodo TOML stays in the browser.

use serde_json::{json, Value};

use super::catalog::{list, plural, s, tag_cell, time, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, row, title_case};
use crate::{TableCell, TableRow};

/// The list has a count; the loaded plan has the items themselves.
fn count(v: &Value) -> usize {
    v["items"].as_u64().map(|n| n as usize).unwrap_or_else(|| list(v, "items").len())
}

fn source(x: &str) -> String {
    match x {
        "komodo" => "Komodo".into(),
        "portainer" => "Portainer".into(),
        other => title_case(other),
    }
}

fn import_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let applied = !s(v, "appliedAt").is_empty();
    let mut st = tag_cell(if applied { "Applied" } else { "Not Applied" }, time(v, "appliedAt", now, ""));
    st.tone = if applied { 1 } else { 2 };
    vec![
        cell(source(&s(v, "source")), s(v, "address").into_owned(), 0),
        cell(plural(count(v), "item"), "", 0),
        cell(time(v, "createdAt", now, ""), s(v, "createdBy").into_owned(), 0),
        st,
    ]
}

fn status(item: &Value) -> TableCell {
    let (text, tone) = match s(&item["result"], "status").as_ref() {
        "created" => ("Imported", 1),
        "skipped" => ("Skipped", 0),
        "failed" => ("Failed", 3),
        _ => match s(item, "status").as_ref() {
            "new" => ("New", 1),
            "exists" => ("Already Here", 0),
            "unmapped" => ("Map Its Server", 2),
            _ => ("Not Supported", 0),
        },
    };
    let mut c = tag_cell(text, s(&item["result"], "message").into_owned());
    c.tone = tone;
    c
}

fn item_row(i: &Value) -> TableRow {
    row("", vec![cell(s(i, "name").into_owned(), title_case(&s(i, "kind")), 0), cell(or_dash(&s(i, "server")).to_string(), "", 0), status(i)])
}

fn import_side(v: &Value, _now: i64) -> Side {
    let loaded = v["items"].is_array();
    let servers: Vec<String> = list(v, "servers").iter().map(|x| format!("{} → {}", s(x, "name"), or_dash(&s(x, "environment")))).collect();
    let mut text = vec![format!("{} at {}", source(&s(v, "source")), s(v, "address"))];
    if !servers.is_empty() {
        text.push(format!("Servers: {}", servers.join(", ")));
    }
    text.push("Map Servers chooses where each source server goes; Import Items creates the chosen items.".into());
    Side {
        title: or_dash(&s(v, "title")).to_string(),
        columns: vec![("Item", 170.0), ("Server", 110.0), ("State", 120.0)],
        rows: list(v, "items").iter().map(item_row).collect(),
        empty: if loaded { "This plan has no items.".into() } else { "Loading the plan…".into() },
        text: text.join(" · "),
        buttons: vec!["im-map", "im-apply"],
    }
}

/// Opens a form (forms/integrations.rs).
const fn form(id: &'static str, label: &'static str, primary: bool) -> Act {
    Act { id, label, primary, method: "FORM", path: |_| Some(String::new()), body: |_| None, confirm: None, done: "" }
}

pub static IMPORT: Spec = Spec {
    slug: "import",
    crumb: "Integrations › Import",
    title: "Import",
    description: "Bring servers, stacks, containers, repositories and settings over from Komodo or Portainer. Nothing changes until you review the plan.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/imports",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("From", 300.0), ("Items", 100.0), ("Planned", 160.0), ("State", 140.0)],
        cells: import_cells,
        side: import_side,
        detail: Some("/api/imports/{id}"),
        stats: None,
        toolbar: &[],
        acts: &[form("im-map", "Map Servers", false), form("im-apply", "Import Items", true)],
        empty: "No imports yet. Start one in the browser.",
        body: None,
        chart: None,
        demo: || {
            json!([{"id": "i1", "source": "portainer", "address": "https://portainer.lan:9443", "title": "Portainer import", "createdAt": "2026-11-10T09:00:00Z", "createdBy": "kyle", "appliedAt": "2026-11-10T09:20:00Z",
                "servers": [{"name": "local", "environment": "nas-01"}],
                "items": [{"kind": "stack", "name": "media", "server": "local", "status": "new", "result": {"status": "created", "message": ""}}, {"kind": "stack", "name": "old-wiki", "server": "local", "status": "exists"}]}])
        },
    }],
    web: "/#Import",
    live: "",
    hint: "Administrators only · source credentials are used for one read and not saved; uploading TOML and removing imports stay in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn counts_both_shapes() {
        assert_eq!(count(&json!({"items": 4})), 4);
        assert_eq!(count(&json!({"items": [{}, {}]})), 2);
    }
}
