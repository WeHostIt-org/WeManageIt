//! Data Tables (Automation workspace), as the web's Database Studio: the
//! PostgreSQL resource a workspace admin chose with its search path, its
//! schemas and tables in a tree beside the Data, Structure, SQL and
//! History tabs, each table's rows (edited by primary key), its columns, a
//! SQL console and how often each table was read and written. Choosing the
//! database, New Table and Add Column (their SQL previewed before it
//! runs), adding and editing rows, paging and the console are native; the
//! console's statement is a several-line text box, as the web's textarea.
//! Dropping a table or a column and deleting a row are permanent, so they
//! open the browser. The database's credentials stay on Core.

use std::cell::{Cell, RefCell};
use std::rc::Rc;
use std::sync::Mutex;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{arr, demo_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::{area, input, muted};
use crate::kube::{act, row, sec, t, Cx};
use crate::TableCell;

/// Lucide's plus, pencil, trash-2 and play.
const PLUS: &str = "M5 12h14 M12 5v14";
const PENCIL: &str =
    "M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z M15 5l4 4";
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2 M10 11v6 M14 11v6";
const PLAY: &str = "M6 3L20 12L6 21Z";

/// The web's types and defaults for a new column.
const TYPES: [&str; 23] = [
    "text",
    "varchar(255)",
    "integer",
    "bigint",
    "smallint",
    "numeric",
    "real",
    "double precision",
    "boolean",
    "date",
    "timestamp",
    "timestamptz",
    "time",
    "interval",
    "uuid",
    "jsonb",
    "json",
    "bytea",
    "inet",
    "serial",
    "bigserial",
    "text[]",
    "integer[]",
];
const DEFAULTS: [&str; 8] = ["", "now()", "gen_random_uuid()", "true", "false", "0", "''", "'{}'::jsonb"];

/// The studio's tabs, as the page's tabs.
const TABS: [&str; 4] = ["Data", "Structure", "SQL", "History"];
/// Rows a page of Data shows.
const PAGE: i64 = 100;
/// The console's statement before anything is typed.
const START: &str = "SELECT * FROM ";

/// The table chosen (schema, table) and the first row shown, for the
/// workspace they were chosen in. A Mutex: the page's data is read off the
/// UI thread.
static VIEW: Mutex<(String, String, String, i64)> = Mutex::new((String::new(), String::new(), String::new(), 0));

thread_local! {
    /// The tab shown, and the demo's tab (-1: the one chosen).
    static TAB: Cell<i32> = const { Cell::new(0) };
    static DEMO_TAB: Cell<i32> = const { Cell::new(-1) };
    /// The console: its workspace, statement, parameters and last result.
    static CONSOLE: RefCell<(String, String, String, Value)> = const { RefCell::new((String::new(), String::new(), String::new(), Value::Null)) };
    /// The table New Table makes, chosen once it is made.
    static CREATED: RefCell<(String, String)> = const { RefCell::new((String::new(), String::new())) };
}

/// The table chosen in this workspace (None: any workspace, for the demo).
fn view(ws: Option<&str>) -> Option<(String, String, i64)> {
    VIEW.lock().ok().and_then(|v| (ws.is_none_or(|w| v.0 == w) && !v.2.is_empty()).then(|| (v.1.clone(), v.2.clone(), v.3)))
}

fn set_view(schema: &str, table: &str, offset: i64) {
    let ws = super::catalog::workspace_id();
    if let Ok(mut v) = VIEW.lock() {
        *v = (ws, schema.to_string(), table.to_string(), offset.max(0));
    }
}

/// The demo's view: `datatables+rows`, `+structure`, `+sql`, `+history`,
/// and the dialogs over the table they are about.
pub fn demo_view(form: &str) {
    let (table, tab) = match form {
        "" => (false, -1),
        "rows" | "add-row" | "edit-row" => (true, 0),
        "structure" | "add-column" => (true, 1),
        "sql" => (false, 2),
        "history" => (false, 3),
        _ => (false, 0),
    };
    if let Ok(mut v) = VIEW.lock() {
        *v = if table { (String::new(), "public".into(), "orders".into(), 0) } else { Default::default() };
    }
    DEMO_TAB.with(|t| t.set(tab));
    CONSOLE.with(|c| {
        *c.borrow_mut() = if form == "sql" {
            ("w1".into(), SQL_DEMO.into(), String::new(), demo_data()["/workspaces/w1/datatables/query"].clone())
        } else {
            Default::default()
        };
    });
}

const SQL_DEMO: &str = "SELECT status, count(*) AS orders, sum(total) AS total FROM orders GROUP BY status ORDER BY orders DESC";

/// The console of this workspace: its statement, parameters and result.
fn console(ws: &str) -> (String, String, Value) {
    CONSOLE.with(|c| {
        let c = c.borrow();
        if c.0 == ws {
            (c.1.clone(), c.2.clone(), c.3.clone())
        } else {
            (START.to_string(), String::new(), Value::Null)
        }
    })
}

fn set_console(ws: &str, f: impl FnOnce(&mut (String, String, String, Value))) {
    let (sql, params, result) = console(ws);
    CONSOLE.with(|c| {
        let mut c = c.borrow_mut();
        *c = (ws.to_string(), sql, params, result);
        f(&mut c);
    });
}

fn find(schemas: &Value, schema: &str, table: &str) -> Option<Value> {
    arr(schemas).iter().find(|x| s(x, "name") == schema).and_then(|x| arr(&x["tables"]).into_iter().find(|t| s(t, "name") == table))
}

/// The column rows are ordered by: the table's first key column.
fn order_of(table: &Value) -> String {
    arr(&table["key"]).first().and_then(Value::as_str).unwrap_or("").to_string()
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let ws = super::catalog::workspace_id();
    let w = super::wscommon::workspace(client).await;
    let base = format!("/api/workspaces/{}/datatables", crate::search::encode(&ws));
    let mut error = String::new();
    // Developers browse the tables; the others see the history only.
    let schemas = if rank(&s(&w, "role")) >= 3 {
        match client.call("GET", &format!("{base}/schema"), &[], None).await {
            Ok(v) => v,
            Err(e) => {
                error = crate::pages::explain(&e);
                json!([])
            }
        }
    } else {
        json!([])
    };
    let assets = client.call("GET", &format!("{base}/assets"), &[], None).await.unwrap_or_else(|_| json!([]));
    let chosen = view(Some(&ws));
    let mut data = Value::Null;
    if let Some((schema, table, offset)) = &chosen {
        if let Some(ti) = find(&schemas, schema, table) {
            let order = order_of(&ti);
            let at = offset.to_string();
            let mut q: Vec<(&str, &str)> = vec![("schema", schema.as_str()), ("table", table.as_str()), ("offset", at.as_str()), ("limit", "100")];
            if !order.is_empty() {
                q.push(("order", order.as_str()));
            }
            match client.call("GET", &format!("{base}/rows"), &q, None).await {
                Ok(v) => data = v,
                Err(e) => error = crate::pages::explain(&e),
            }
        }
    }
    json!({
        "workspace": w,
        "schemas": schemas,
        "assets": assets,
        "data": data,
        "selected": chosen.map(|(a, b, o)| json!({ "schema": a, "table": b, "offset": o })).unwrap_or(Value::Null),
        "error": error,
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let schemas = d["/workspaces/w1/datatables/schema"].clone();
    let chosen = view(None);
    let data = match &chosen {
        Some((schema, table, offset)) => {
            let order = find(&schemas, schema, table).map(|t| order_of(&t)).unwrap_or_default();
            let tail = if order.is_empty() { String::new() } else { format!("&order={}", crate::search::encode(&order)) };
            let key = format!(
                "/workspaces/w1/datatables/rows?schema={}&table={}&offset={offset}&limit=100{tail}",
                crate::search::encode(schema),
                crate::search::encode(table)
            );
            d[key.as_str()].clone()
        }
        None => Value::Null,
    };
    json!({
        "workspace": super::wscommon::demo_workspace(),
        "schemas": schemas,
        "assets": d["/workspaces/w1/datatables/assets"],
        "data": data,
        "selected": chosen.map(|(a, b, o)| json!({ "schema": a, "table": b, "offset": o })).unwrap_or(Value::Null),
        "error": "",
    })
}

/// The page's data with the database's configuration (the tab's answer) as "config".
fn whole(p: &super::catalog::Page) -> Value {
    let mut x = p.chart.clone().filter(Value::is_object).unwrap_or_else(|| json!({}));
    x["config"] = p.items.first().cloned().unwrap_or(Value::Null);
    x
}

fn page_x(app: &crate::App) -> Option<Value> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(whole(p)) } else { None }).flatten()
}

fn base(x: &Value) -> String {
    format!("/api/workspaces/{}/datatables", crate::search::encode(&s(&x["workspace"], "id")))
}

/// Reads the page again on the tab shown.
fn again(app: &crate::App) {
    app.ops_tab(TAB.with(Cell::get));
}

/// The web's rank of roles.
fn rank(role: &str) -> i32 {
    match role {
        "viewer" => 1,
        "operator" => 2,
        "developer" => 3,
        "admin" => 4,
        "owner" => 5,
        _ => 0,
    }
}

fn ago(iso: &str) -> String {
    crate::infra::ago(iso, super::now())
}

fn configured(c: &Value) -> bool {
    c["configured"].as_bool() == Some(true)
}

fn usable(c: &Value) -> bool {
    configured(c) && s(c, "error").is_empty()
}

/// The web's times: once, or n times.
fn times(n: i64) -> String {
    if n == 1 {
        "once".into()
    } else {
        format!("{n} times")
    }
}

fn plural(n: i64) -> &'static str {
    if n == 1 {
        ""
    } else {
        "s"
    }
}

/// The web's cell: NULL, JSON for objects and lists, else the value as text.
pub(crate) fn cell_text(v: &Value) -> String {
    match v {
        Value::Null => "NULL".into(),
        Value::String(x) => x.clone(),
        // JavaScript writes 2.0 as 2.
        Value::Number(n) => match n.as_f64() {
            Some(f) if n.is_f64() && f.fract() == 0.0 && f.abs() < 1e21 => format!("{f:.0}"),
            _ => n.to_string(),
        },
        Value::Bool(b) => b.to_string(),
        other => other.to_string(),
    }
}

fn value_cell(v: &Value) -> crate::KCell {
    // Monospace, as the web's cn-grid cells.
    if v.is_null() {
        t("NULL").tone(23).mono()
    } else {
        t(cell_text(v)).mono()
    }
}

/// Each column's width in pixels, from its name and the first rows' values.
fn grid_widths(heads: &[String], rows: &[Value]) -> Vec<f32> {
    heads
        .iter()
        .enumerate()
        .map(|(j, h)| {
            let longest = rows.iter().take(100).map(|r| cell_text(&r[j]).chars().count()).max().unwrap_or(0).max(h.chars().count());
            longest.clamp(6, 40) as f32 * 8.0 + 40.0
        })
        .collect()
}

fn words(id: &str, title: &str, rows: Vec<crate::KRow>) -> crate::KSec {
    let mut k = sec(id, 7, title);
    let n = rows.len();
    k.rows = super::model(rows);
    k.widths = super::model((0..n).flat_map(|i| [i as f32, -2.0]).collect::<Vec<_>>());
    k.cols = 2;
    k
}

/// The web's ResultTable: a query's rows under its columns, then how many
/// and how long; a statement without columns says how many rows it
/// changed. For Pipelines too.
pub(crate) fn result_table(id: &str, title: &str, r: &Value) -> crate::KSec {
    let columns = arr(&r["columns"]);
    let ms = r["milliseconds"].as_i64().unwrap_or(0);
    if columns.is_empty() {
        let n = r["affected"].as_i64().unwrap_or(0);
        return words(id, title, vec![muted(&format!("{n} row{} affected · {ms} ms", plural(n)))]);
    }
    let heads: Vec<String> = columns.iter().map(|c| s(c, "name").into_owned()).collect();
    let values = arr(&r["rows"]);
    let rows = values
        .iter()
        .map(|x| {
            let mut cells: Vec<crate::KCell> = arr(x).iter().map(value_cell).collect();
            cells.resize_with(heads.len(), || t(""));
            row(cells)
        })
        .collect();
    let widths = grid_widths(&heads, &values);
    let names: Vec<&str> = heads.iter().map(String::as_str).collect();
    let mut k = crate::kube::wide_table(sec(id, 0, title), &names, &widths, rows);
    let n = values.len() as i64;
    let first = if r["truncated"].as_bool() == Some(true) { " (the first 1000)" } else { "" };
    k.footer = format!("{n} row{}{first} · {ms} ms", plural(n)).into();
    k
}

// ---- The page --------------------------------------------------------------------------

fn selected(x: &Value) -> Option<(String, String, i64)> {
    let v = &x["selected"];
    v.is_object().then(|| (s(v, "schema").into_owned(), s(v, "table").into_owned(), v["offset"].as_i64().unwrap_or(0)))
}

fn chosen_table(x: &Value) -> Option<Value> {
    selected(x).and_then(|(a, b, _)| find(&x["schemas"], &a, &b))
}

// Lucide's database and table, before the tree's schemas and tables.
const DATABASE: &str = "M12 2C7 2 3 3.3 3 5s4 3 9 3 9-1.3 9-3-4-3-9-3z M3 5v14c0 1.7 4 3 9 3s9-1.3 9-3V5 M3 12c0 1.7 4 3 9 3s9-1.3 9-3";
const TABLE: &str = "M12 3v18 M3 9h18 M3 15h18 M5 3h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z";

fn database_band(c: &Value, role: i32) -> crate::KBand {
    let mut parts = vec![];
    let mut k = if configured(c) {
        let path: Vec<String> = arr(&c["searchPath"]).iter().filter_map(Value::as_str).map(String::from).collect();
        let mut by = s(c, "configuredBy").into_owned();
        if !s(c, "configuredAt").is_empty() {
            by.push_str(&format!(" · {}", ago(&s(c, "configuredAt"))));
        }
        // The web's Facts: a column each.
        let fact = |label: &str, value: String| {
            let mut c = t(label);
            c.sub = value.into();
            c
        };
        let mut r = row(vec![fact("Resource", s(c, "resource").into_owned()), fact("Schemas", path.join(", ")), fact("Chosen by", by)]);
        r.kind = 7;
        let mut f = sec("dt-db", 24, "Database");
        f.rows = super::model(vec![r]);
        f
    } else {
        words(
            "dt-db",
            "Database",
            vec![muted(if role >= 4 {
                "Choose a PostgreSQL resource of this workspace for its data tables."
            } else {
                "A workspace admin chooses this workspace's database."
            })],
        )
    };
    if role >= 4 {
        k.actions = super::model(vec![act("dt-configure", if configured(c) { "Change" } else { "Choose a Database" }, false)]);
    }
    parts.push(k);
    if configured(c) && !s(c, "error").is_empty() {
        let mut e = sec("dt-db-error", 15, "");
        e.note = s(c, "error").as_ref().into();
        e.note_tone = 3;
        parts.push(e);
    }
    crate::kube::joined(parts)
}

/// The schemas and their tables, each table a link (bold when chosen).
fn tree_rows(x: &Value) -> (Vec<crate::KRow>, Vec<Option<(String, String)>>) {
    let chosen = selected(x).map(|(a, b, _)| (a, b));
    let (mut rows, mut at) = (vec![], vec![]);
    for sc in arr(&x["schemas"]) {
        let schema = s(&sc, "name").into_owned();
        let mut name = t(schema.clone());
        name.lead = DATABASE.into();
        let mut h = row(vec![name]);
        h.kind = 24;
        h.on = true;
        // The web's cn-schema-name: muted, over its tables.
        h.pick = 4;
        rows.push(h);
        at.push(None);
        let tables = arr(&sc["tables"]);
        if tables.is_empty() {
            let mut r = row(vec![t("No tables").tone(23)]);
            r.kind = 24;
            r.on = true;
            r.pick = 1;
            rows.push(r);
            at.push(None);
        }
        for tb in tables {
            let name = s(&tb, "name").into_owned();
            // A break after each underscore, as the web's wraps daily_ totals.
            let mut link = t(name.replace('_', "_\u{200B}")).link();
            link.lead = TABLE.into();
            let here = chosen.as_ref().is_some_and(|(a, b)| *a == schema && *b == name);
            let mut cells = vec![link];
            if s(&tb, "kind") != "table" {
                cells.push(t(s(&tb, "kind").into_owned()).tone(5));
            }
            let mut r = row(cells);
            r.kind = 24;
            r.on = true;
            r.pick = if here { 3 } else { 2 };
            rows.push(r);
            at.push(Some((schema.clone(), name)));
        }
    }
    (rows, at)
}

fn tree_sec(x: &Value) -> crate::KSec {
    let mut k = sec("dt-tree", 2, "Tables");
    k.rows = super::model(tree_rows(x).0);
    k
}

fn data_sec(x: &Value) -> crate::KSec {
    let Some((schema, table, offset)) = selected(x) else {
        // In a card headed Rows, as the web's.
        let mut k = super::vulnerabilities::empty("dt-rows", "Choose a Table", "Pick a table on the left to browse its rows.");
        k.legend = "Rows".into();
        return k;
    };
    let title = format!("{schema}.{table}");
    let Some(ti) = chosen_table(x) else { return words("dt-rows", &title, vec![]) };
    let is_table = s(&ti, "kind") == "table";
    let keyed = is_table && !arr(&ti["key"]).is_empty();
    let data = &x["data"];
    let mut k = if data.is_object() {
        let mut heads: Vec<String> = arr(&data["columns"]).iter().map(|c| s(c, "name").into_owned()).collect();
        let values = arr(&data["rows"]);
        let mut widths = grid_widths(&heads, &values);
        let rows = values
            .iter()
            .enumerate()
            .map(|(i, r)| {
                let mut cells: Vec<crate::KCell> = arr(r).iter().map(value_cell).collect();
                cells.resize_with(heads.len(), || t(""));
                let mut acts = t("");
                if keyed {
                    acts.icons = super::model(vec![
                        crate::KIcon { d: PENCIL.into(), label: format!("Edit row {}", i + 1).into(), off: false },
                        crate::KIcon { d: TRASH.into(), label: format!("Delete row {}", i + 1).into(), off: false },
                    ]);
                }
                cells.push(acts);
                row(cells)
            })
            .collect();
        heads.push(String::new());
        widths.push(96.0);
        let names: Vec<&str> = heads.iter().map(String::as_str).collect();
        let mut k = crate::kube::wide_table(sec("dt-rows", 0, &title), &names, &widths, rows);
        if is_table && !keyed {
            k.note = "This table has no primary key, so rows are edited in the SQL console.".into();
        }
        let shown = values.len() as i64;
        k.footer = format!("Rows {}–{}", if shown > 0 { offset + 1 } else { 0 }, offset + shown).into();
        let mut prev = act("dt-prev", "Previous", false);
        prev.off = offset == 0;
        let mut next = act("dt-next", "Next", false);
        next.off = shown < PAGE;
        k.buttons = super::model(vec![prev, next]);
        k
    } else {
        words("dt-rows", &title, vec![])
    };
    let rows = ti["rows"].as_i64().unwrap_or(-1);
    k.meta = if rows >= 0 { format!("about {rows} rows") } else { "rows not counted yet".to_string() }.into();
    if is_table {
        k.actions = super::model(vec![crate::kube::plus(act("dt-add-row", "Add Row", false))]);
    }
    k
}

fn structure_sec(x: &Value) -> crate::KSec {
    let title = selected(x).map(|(a, b, _)| format!("{a}.{b}")).unwrap_or_else(|| "Structure".into());
    let Some(ti) = chosen_table(x) else {
        return super::vulnerabilities::empty("dt-columns", "Choose a Table", "Pick a table on the left to see its columns.");
    };
    let is_table = s(&ti, "kind") == "table";
    let key: Vec<String> = arr(&ti["key"]).iter().filter_map(Value::as_str).map(String::from).collect();
    let rows = arr(&ti["columns"])
        .iter()
        .map(|c| {
            let name = s(c, "name").into_owned();
            let keyed = key.contains(&name);
            let mut n = t(name.clone()).bold();
            if keyed {
                n.sub = "key".into();
            }
            let default = if s(c, "default").is_empty() { t("—") } else { t(s(c, "default").into_owned()).mono() };
            let mut acts = t("");
            if is_table && !keyed {
                acts.icons = super::model(vec![crate::KIcon { d: TRASH.into(), label: format!("Drop column {name}").into(), off: false }]);
            }
            row(vec![n, t(s(c, "type").into_owned()).mono(), t(if c["nullable"].as_bool() == Some(true) { "Yes" } else { "No" }), default, acts])
        })
        .collect();
    let mut k = crate::kube::table(sec("dt-columns", 0, &title), &["Column", "Type", "Nullable", "Default", ""], &[0.28, 0.22, 0.12, 0.28, 0.1], rows);
    if is_table {
        let mut drop = act("dt-drop", "Drop Table", false);
        drop.danger = true;
        drop.lead = TRASH.into();
        k.actions = super::model(vec![crate::kube::plus(act("dt-add-column", "Add Column", false)), drop]);
    }
    k
}

fn console_sec(x: &Value) -> crate::KSec {
    let (sql, params, _) = console(&s(&x["workspace"], "id"));
    let mut k =
        words("dt-console", "SQL Console", vec![area("Statement", &sql, ""), input("Parameters ($1, $2 …) as a JSON list", &params, "[42, \"open\"]", "")]);
    let mut run = act("dt-run", "Run Statement", true);
    run.lead = PLAY.into();
    k.buttons = super::model(vec![run]);
    k.foot = true;
    k
}

/// The web's AssetTable: each table's reads and writes and the last of each.
fn history_sec(x: &Value, id: &str, title: &str, empty: &str, note: &str) -> crate::KSec {
    let assets = arr(&x["assets"]);
    if assets.is_empty() {
        return super::vulnerabilities::empty(id, empty, note);
    }
    let last = |a: &Value, at: &str, by: &str, job: &str| {
        if s(a, at).is_empty() {
            "—".to_string()
        } else {
            format!("{} · {}{}", ago(&s(a, at)), if s(a, job).is_empty() { "" } else { "a run by " }, s(a, by))
        }
    };
    let rows = assets
        .iter()
        .map(|a| {
            row(vec![
                t(s(a, "name").into_owned()).mono(),
                t(a["reads"].as_i64().unwrap_or(0).to_string()),
                t(last(a, "lastReadAt", "lastReadBy", "lastReadJob")),
                t(a["writes"].as_i64().unwrap_or(0).to_string()),
                t(last(a, "lastWriteAt", "lastWriteBy", "lastWriteJob")),
            ])
        })
        .collect();
    crate::kube::table(sec(id, 0, title), &["Table", "Reads", "Last read", "Writes", "Last written"], &[0.2, 0.1, 0.32, 0.1, 0.28], rows)
}

/// How often the chosen table was read and written through WeManageIt.
fn usage_note(x: &Value) -> Option<String> {
    let (schema, table, _) = selected(x)?;
    chosen_table(x)?;
    let name = format!("{schema}.{table}");
    Some(match arr(&x["assets"]).into_iter().find(|a| s(a, "name") == name) {
        Some(a) => format!("Read {} and written {} through WeManageIt.", times(a["reads"].as_i64().unwrap_or(0)), times(a["writes"].as_i64().unwrap_or(0))),
        None => "Not read or written through WeManageIt yet.".into(),
    })
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let x = whole(p);
    let c = &x["config"];
    let role = rank(&s(&x["workspace"], "role"));
    let studio = usable(c) && role >= 3;
    let demo = DEMO_TAB.with(Cell::get);
    let tab = if demo >= 0 { demo } else { p.tab }.clamp(0, 3);
    TAB.with(|t| t.set(tab));
    st.set_list_crumbs(slint::ModelRc::default());
    if studio {
        let n = arr(&x["assets"]).len();
        let _ = n;
    }
    // The studio's tabs sit over its panel, beside the tree, as the web's.
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_tab_counts(slint::ModelRc::default());
    st.set_list_title(DATATABLES.title.into());
    let mut bands = vec![];
    if usable(c) && !s(&x, "error").is_empty() {
        bands.push(crate::kube::one(crate::kube::notice(&s(&x, "error"), 3)));
    }
    if c.is_object() {
        bands.push(database_band(c, role));
    }
    if usable(c) && role < 3 {
        bands.push(crate::kube::one(history_sec(
            &x,
            "dt-assets",
            "Tables",
            "No Table History Yet",
            "Developers browse the tables; runs' reads and writes appear here.",
        )));
    }
    if studio {
        let main = match tab {
            0 => data_sec(&x),
            1 => structure_sec(&x),
            2 => console_sec(&x),
            _ => history_sec(&x, "dt-history", "Table History", "No Reads or Writes Yet", "Tables read and written through WeManageIt appear here."),
        };
        let n = arr(&x["assets"]).len();
        let mut tabs = sec("dt-tabs", 23, "");
        let mut r = row(TABS
            .iter()
            .enumerate()
            .map(|(i, l)| {
                let mut c = t(*l);
                if i == 3 && n > 0 {
                    c.sub = n.to_string().into();
                }
                c
            })
            .collect());
        r.pick = tab;
        tabs.rows = super::model(vec![r]);
        let mut band = crate::kube::two_own(tree_sec(&x), main, 0.24);
        band.parts = super::model(vec![tabs]);
        bands.push(band);
        if tab == 2 {
            let (_, _, result) = console(&s(&x["workspace"], "id"));
            if result.is_object() {
                bands.push(crate::kube::one(result_table("dt-result", "", &result)));
            }
        }
        if let Some(note) = usage_note(&x) {
            let mut k = sec("dt-usage", 11, "");
            k.note = note.into();
            bands.push(crate::kube::one(k));
        }
    }
    let head = if studio {
        vec![crate::ActionItem { id: "dt-new".into(), label: "New Table".into(), primary: false, needs_row: false, danger: false }]
    } else {
        vec![]
    };
    crate::panels::show(st, "datatables", DATATABLES.description, head, bands);
    // The web's title shows New Table, or nothing, in place of the role
    // once the configuration is read: no role_header here.
}

// ---- Choosing the database -------------------------------------------------------------

/// Data Tables Database: one of the workspace's PostgreSQL resources it
/// may use, and the search path.
fn configure_form(x: &Value, resources: &[Value]) -> Form {
    let c = &x["config"];
    let mut intro = F::new("", "", FK::Note).hint("The workspace's tables live in one of its PostgreSQL resources. Queries use it as you, checked each time.");
    intro.item = 6;
    let mut opts = vec![(String::new(), "Choose a database".to_string())];
    opts.extend(resources.iter().filter(|r| s(r, "access") != "read").map(|r| (s(r, "id").into_owned(), s(r, "name").into_owned())));
    let mut resource = F::new("resourceId", "PostgreSQL resource", FK::Select(opts));
    resource.choose(&s(c, "resourceId"));
    let path: Vec<&str> = c["searchPath"].as_array().map(|a| a.iter().filter_map(Value::as_str).collect()).unwrap_or_default();
    let joined = path.join(", ");
    let schemas = F::text("", "Schemas")
        .value(if joined.is_empty() { "public" } else { joined.as_str() })
        .hint("The search path, first first: unqualified table names resolve in these schemas.");
    let mut f = Form::new("dt-configure", "Data Tables Database", "PUT", base(x), vec![intro, resource, schemas]);
    f.submit = "Use This Database".into();
    f.ready = |f| f.get("resourceId").is_some_and(|x| !x.choice().is_empty());
    f.shape = |f, body| {
        let path = f.get("Schemas").map(|x| x.value.clone()).unwrap_or_default();
        body["searchPath"] = json!(path.split(',').map(str::trim).filter(|p| !p.is_empty()).collect::<Vec<_>>());
    };
    f.done = "Database chosen.".into();
    f.saved = Some(again);
    f
}

/// Reads the workspace's PostgreSQL resources, then opens the dialog.
fn configure(app: &crate::App, x: &Value) {
    let path = format!("/api/connection-resources?workspaceId={}&type=postgresql", crate::search::encode(&s(&x["workspace"], "id")));
    super::vulnerabilities::call(app, "GET", path, None, |app, v| {
        if let Some(x) = page_x(app) {
            app.open_form(configure_form(&x, &arr(v)));
        }
    });
}

// ---- New Table and Add Column ------------------------------------------------------------

/// The web's identifier pattern, [A-Za-z_][A-Za-z0-9_$]*.
fn ident(t: &str) -> bool {
    let mut c = t.chars();
    c.next().is_some_and(|f| f.is_ascii_alphabetic() || f == '_') && c.all(|x| x.is_ascii_alphanumeric() || x == '_' || x == '$')
}

/// A column's boxes (name, type and default on a line, with Remove when
/// it can be removed), then Nullable and, for a new table, Key.
fn column_fields(c: &Value, with_key: bool, removable: bool, frame: u8) -> Vec<F> {
    let mut name = F::text("", "Column name").value(&s(c, "name")).required().valid(ident, "Start with a letter or _, then letters, digits, _ or $.");
    name.inline = true;
    name.weight = 2.0;
    if removable {
        name.button = "Remove".into();
    }
    let mut ty = F::new("", "Column type", FK::Select(TYPES.iter().map(|t| (t.to_string(), t.to_string())).collect()));
    ty.choose(&s(c, "type"));
    ty.inline = true;
    ty.weight = 1.5;
    let mut default = F::new(
        "",
        "Column default",
        FK::Select(DEFAULTS.iter().map(|d| (d.to_string(), if d.is_empty() { "no default".to_string() } else { format!("default {d}") })).collect()),
    );
    default.choose(&s(c, "default"));
    default.inline = true;
    default.weight = 1.5;
    let mut opts = vec![("nullable".to_string(), "Nullable".to_string())];
    if with_key {
        opts.push(("key".into(), "Key".into()));
    }
    let mut ticks = F::new("", "", FK::Checks(opts));
    ticks.picked = [c["nullable"].as_bool() == Some(true), c["key"].as_bool() == Some(true)].into_iter().take(if with_key { 2 } else { 1 }).collect();
    ticks.across = true;
    let mut out = vec![name, ty, default, ticks];
    for f in &mut out {
        f.group = "col";
        f.frame = frame;
    }
    out
}

fn blank() -> Value {
    json!({ "name": "", "type": "text", "nullable": true, "default": "", "key": false })
}

/// The columns as Core takes them.
fn columns_of(f: &Form) -> Vec<Value> {
    let col: Vec<&F> = f.fields.iter().filter(|x| x.group == "col").collect();
    col.chunks(4)
        .filter(|c| c.len() == 4)
        .map(|c| {
            let p = &c[3].picked;
            json!({
                "name": c[0].value,
                "type": c[1].choice(),
                "nullable": p.first() == Some(&true),
                "default": c[2].choice(),
                "key": p.get(1) == Some(&true),
            })
        })
        .collect()
}

/// Preview SQL, then the statement Core would run (shown once previewed).
fn preview_fields() -> Vec<F> {
    let mut b = F::new("", "", FK::Note);
    b.button = "Preview SQL".into();
    let mut sql = F::new("", "Statement", FK::Multi);
    sql.mono = true;
    sql.tag = "SQL".into();
    sql.disabled = true;
    sql.hidden = true;
    sql.rows = 6;
    vec![b, sql]
}

/// The change's body, as the web's Change sends it (with preview added
/// when previewing).
fn change_shape(f: &Form, body: &mut Value) {
    let action = s(&f.data, "action").into_owned();
    let mut b = json!({ "action": action });
    if action == "create_table" {
        let schema = f.get("Schema").map(|x| x.choice().to_string()).unwrap_or_default();
        let table = f.get("Table name").map(|x| x.value.clone()).unwrap_or_default();
        CREATED.with(|c| *c.borrow_mut() = (schema.clone(), table.clone()));
        b["schema"] = json!(schema);
        b["table"] = json!(table);
    } else {
        b["schema"] = f.data["schema"].clone();
        b["table"] = f.data["table"].clone();
    }
    b["columns"] = json!(columns_of(f));
    *body = b;
}

/// A change's dialog: its fields, Preview SQL, and Run It once previewed.
fn change_form(x: &Value, title: &str, data: Value, fields: Vec<F>) -> Form {
    let mut fields = fields;
    fields.extend(preview_fields());
    let mut f = Form::new("dt-change", title, "POST", format!("{}/change", base(x)), fields);
    f.wide = true;
    f.submit = "Run It".into();
    f.data = data;
    f.ready = |f| !s(&f.data, "sql").is_empty();
    f.shape = change_shape;
    f.act = Some(change_act);
    f
}

/// New Table: its schema and name, and its columns (an id key to start).
fn new_table_form(x: &Value) -> Form {
    let names: Vec<(String, String)> = arr(&x["schemas"]).iter().map(|sc| (s(sc, "name").into_owned(), s(sc, "name").into_owned())).collect();
    let mut schema = F::new("", "Schema", FK::Select(names)).half();
    let first = x["config"]["searchPath"][0].as_str().unwrap_or("public").to_string();
    schema.choose(&first);
    let name = F::text("", "Table name").half().required().valid(ident, "Start with a letter or _, then letters, digits, _ or $.");
    let mut legend = F::new("", "Columns", FK::Note);
    legend.item = 6;
    legend.frame = 1;
    let mut fields = vec![schema, name, legend];
    fields.extend(column_fields(&json!({ "name": "id", "type": "bigserial", "nullable": false, "default": "", "key": true }), true, true, 2));
    let mut add = F::new("", "", FK::Note);
    add.button = "Add a Column".into();
    add.lead = PLUS;
    add.frame = 3;
    fields.push(add);
    let mut f = change_form(x, "New Table", json!({ "action": "create_table", "sql": "" }), fields);
    f.done = "Table created.".into();
    // Made: the new table is chosen.
    f.saved = Some(|app| {
        let (schema, table) = CREATED.with(|c| c.borrow().clone());
        set_view(&schema, &table, 0);
        again(app);
    });
    f
}

fn add_column_form(x: &Value, schema: &str, table: &str) -> Form {
    let fields = column_fields(&blank(), false, false, 0);
    let mut f = change_form(x, &format!("Add a Column to {table}"), json!({ "action": "add_column", "schema": schema, "table": table, "sql": "" }), fields);
    f.done = "Column added.".into();
    f.saved = Some(again);
    f
}

/// The change dialog's buttons: Remove and Add a Column change the
/// columns; Preview SQL asks Core for the statement.
fn change_act(app: &crate::App, i: usize, _: usize) {
    let button = app.form.borrow().as_ref().and_then(|f| f.fields.get(i).map(|x| x.button.clone())).unwrap_or_default();
    match button.as_str() {
        "Remove" => {
            if let Some(f) = app.form.borrow_mut().as_mut() {
                let end = (i + 4).min(f.fields.len());
                f.fields.drain(i..end);
            }
            app.form_paint(true);
        }
        "Add a Column" => {
            if let Some(f) = app.form.borrow_mut().as_mut() {
                let with_key = s(&f.data, "action") == "create_table";
                for (k, x) in column_fields(&blank(), with_key, true, 2).into_iter().enumerate() {
                    f.fields.insert(i + k, x);
                }
            }
            app.form_paint(true);
        }
        "Preview SQL" => preview(app),
        _ => {}
    }
}

fn preview(app: &crate::App) {
    let request = {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        if f.check() {
            f.error.clear();
            let mut b = f.body();
            b["preview"] = json!(true);
            Some((f.path.clone(), b))
        } else {
            f.error = "Check the fields marked above.".into();
            None
        }
    };
    let Some((path, body)) = request else { return app.form_paint(true) };
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("POST", &path, &[], Some(body)).await;
        crate::on_ui(move |app, _| {
            if let Some(f) = app.form.borrow_mut().as_mut() {
                match r {
                    Ok(v) => {
                        let sql = s(&v, "sql").into_owned();
                        f.data["sql"] = json!(sql);
                        if let Some(x) = f.field("Statement") {
                            x.value = sql;
                            x.hidden = false;
                        }
                        f.error.clear();
                    }
                    Err(e) => f.error = crate::pages::explain(&e),
                }
            }
            app.form_paint(true);
        });
    });
}

// ---- Rows -----------------------------------------------------------------------------

/// A row of Data as {column: value}.
fn row_object(x: &Value, i: usize) -> Option<Value> {
    let data = &x["data"];
    let r = arr(&data["rows"]).get(i).cloned()?;
    let vals = arr(&r);
    Some(Value::Object(
        arr(&data["columns"]).iter().enumerate().map(|(j, c)| (s(c, "name").into_owned(), vals.get(j).cloned().unwrap_or(Value::Null))).collect(),
    ))
}

/// Add a Row and Edit Row: a box a column, NULL beside each nullable one.
fn row_form(x: &Value, table: &Value, row: Option<&Value>) -> Form {
    let cols = arr(&table["columns"]);
    let key: Vec<String> = arr(&table["key"]).iter().filter_map(Value::as_str).map(String::from).collect();
    let mut fields = vec![];
    for c in &cols {
        let name = s(c, "name").into_owned();
        let v = row.and_then(|r| r.get(&name));
        let value = v.filter(|v| !v.is_null()).map(cell_text).unwrap_or_default();
        let hint = format!("{}{}", s(c, "type"), if key.contains(&name) { " · key" } else { "" });
        let mut f = F::text("", &name).value(&value).hint(&hint);
        if !s(c, "default").is_empty() {
            f.placeholder = format!("default {}", s(c, "default"));
        }
        fields.push(f);
        if c["nullable"].as_bool() == Some(true) {
            let mut n = F::new("", "NULL", FK::Check);
            n.on = v == Some(&Value::Null);
            fields.push(n);
        }
    }
    let mut note =
        F::new("", "", FK::Note).hint("Values are sent as text; PostgreSQL converts them to each column's type. Empty fields use the column's default.");
    note.item = 6;
    fields.push(note);
    let editing = row.is_some();
    let mut f = Form::new("dt-row", if editing { "Edit Row" } else { "Add a Row" }, if editing { "PUT" } else { "POST" }, format!("{}/rows", base(x)), fields);
    f.submit = if editing { "Save Row" } else { "Add Row" }.into();
    f.data = json!({
        "schema": selected(x).map(|v| v.0).unwrap_or_default(),
        "table": selected(x).map(|v| v.1).unwrap_or_default(),
        "columns": cols,
        "key": key,
        "row": row.cloned().unwrap_or(Value::Null),
    });
    // A column set to NULL takes no text.
    f.adjust = |f| {
        let row = f.data["row"].clone();
        let mut at = 0;
        for c in arr(&f.data["columns"]) {
            let text = at;
            at += 1;
            let null = if c["nullable"].as_bool() == Some(true) {
                let on = f.fields.get(at).is_some_and(|x| x.on);
                at += 1;
                on
            } else {
                let name = s(&c, "name").into_owned();
                row.get(&name) == Some(&Value::Null)
            };
            if let Some(x) = f.fields.get_mut(text) {
                x.disabled = null;
            }
        }
    };
    f.shape = row_shape;
    f.done = if editing { "Row saved." } else { "Row added." }.into();
    f.saved = Some(again);
    f
}

/// The web's saveRow: the columns changed (every one given when adding),
/// NULL where ticked, and the row's key when editing.
fn row_shape(f: &Form, body: &mut Value) {
    let d = &f.data;
    let row = &d["row"];
    let editing = row.is_object();
    let mut values = serde_json::Map::new();
    let mut at = 0;
    for c in arr(&d["columns"]) {
        let name = s(&c, "name").into_owned();
        let text = f.fields.get(at).map(|x| x.value.clone()).unwrap_or_default();
        at += 1;
        let was = row.get(&name);
        let null = if c["nullable"].as_bool() == Some(true) {
            let on = f.fields.get(at).is_some_and(|x| x.on);
            at += 1;
            on
        } else {
            was == Some(&Value::Null)
        };
        let changed = !editing || cell_text(was.unwrap_or(&Value::Null)) != text || null != (was == Some(&Value::Null));
        if !changed {
            continue;
        }
        if null {
            values.insert(name, Value::Null);
        } else if !text.is_empty() || editing {
            values.insert(name, json!(text));
        }
    }
    let mut b = json!({ "schema": d["schema"], "table": d["table"], "values": values });
    if editing {
        let key: serde_json::Map<String, Value> =
            arr(&d["key"]).iter().filter_map(Value::as_str).filter_map(|k| row.get(k).map(|v| (k.to_string(), v.clone()))).collect();
        b["key"] = Value::Object(key);
    }
    *body = b;
}

// ---- The console ----------------------------------------------------------------------

/// The web's runConsole body: the statement and its parameters (a JSON
/// list; one value becomes a list of one).
fn query_body(sql: &str, params: &str) -> Result<Value, String> {
    let p =
        if params.trim().is_empty() { json!([]) } else { serde_json::from_str::<Value>(params).map_err(|e| format!("The parameters are not JSON: {e}"))? };
    Ok(json!({ "sql": sql, "params": if p.is_array() { p } else { json!([p]) } }))
}

fn run(app: &crate::App, x: &Value) {
    let (sql, params, _) = console(&s(&x["workspace"], "id"));
    let body = match query_body(&sql, &params) {
        Ok(b) => b,
        Err(e) => return app.summary(e),
    };
    super::vulnerabilities::call(app, "POST", format!("{}/query", base(x)), Some(body), |app, v| {
        let Some(x) = page_x(app) else { return };
        set_console(&s(&x["workspace"], "id"), |c| c.3 = v.clone());
        again(app);
    });
}

// ---- Clicks -----------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "dt-new" {
        return false;
    }
    if let Some(x) = page_x(app) {
        app.open_form(new_table_form(&x));
    }
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some(x) = page_x(app) else { return };
    let r = row.max(0) as usize;
    match (sid, id) {
        (_, "dt-configure") => configure(app, &x),
        ("dt-tabs", "tab") => app.ops_tab(row),
        ("dt-tree", "link") => {
            if let Some(Some((schema, table))) = tree_rows(&x).1.get(r).cloned() {
                set_view(&schema, &table, 0);
                again(app);
            }
        }
        (_, "dt-add-row") => {
            if let Some(ti) = chosen_table(&x) {
                app.open_form(row_form(&x, &ti, None));
            }
        }
        ("dt-rows", "cell-icon") => {
            if item % 100 != 0 {
                // Deleting a row is permanent: the browser does it.
                return app.open_browser(DATATABLES.web);
            }
            if let (Some(ti), Some(obj)) = (chosen_table(&x), row_object(&x, r)) {
                app.open_form(row_form(&x, &ti, Some(&obj)));
            }
        }
        (_, "dt-prev" | "dt-next") => {
            let Some((schema, table, offset)) = selected(&x) else { return };
            let shown = arr(&x["data"]["rows"]).len() as i64;
            let at = if id == "dt-prev" { (offset - PAGE).max(0) } else { offset + PAGE };
            if (id == "dt-prev" && offset == 0) || (id == "dt-next" && shown < PAGE) {
                return;
            }
            set_view(&schema, &table, at);
            again(app);
        }
        (_, "dt-add-column") => {
            if let Some((schema, table, _)) = selected(&x) {
                app.open_form(add_column_form(&x, &schema, &table));
            }
        }
        // Dropping a table or a column is permanent: the browser asks and does it.
        (_, "dt-drop") | ("dt-columns", "cell-icon") => app.open_browser(DATATABLES.web),
        (_, "dt-run") => run(app, &x),
        _ => {}
    }
}

/// Typing in the console: its statement (row 0) or parameters (row 1).
pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    if sid != "dt-console" {
        return;
    }
    let Some(x) = page_x(app) else { return };
    let text = text.to_string();
    set_console(&s(&x["workspace"], "id"), move |c| match row {
        0 => c.1 = text,
        1 => c.2 = text,
        _ => {}
    });
}

pub fn demo_form(id: &str) -> Option<Form> {
    let d = demo_data();
    let mut x = demo_extra();
    x["config"] = d["/workspaces/w1/datatables"].clone();
    let orders = find(&x["schemas"], "public", "orders").unwrap_or_default();
    match id {
        "configure" => Some(configure_form(&x, &arr(&d["/connection-resources?workspaceId=w1&type=postgresql"]))),
        "choose" => {
            x["config"] = json!({ "configured": false, "resourceId": "", "searchPath": [] });
            Some(configure_form(&x, &[]))
        }
        "new-table" => Some(new_table_form(&x)),
        "new-table-preview" => {
            let mut f = new_table_form(&x);
            if let Some(n) = f.field("Table name") {
                n.value = "shipments".into();
            }
            let sql = s(&d["/workspaces/w1/datatables/change"], "sql").into_owned();
            f.data["sql"] = json!(sql);
            if let Some(st) = f.field("Statement") {
                st.value = sql;
                st.hidden = false;
            }
            Some(f)
        }
        "add-column" => Some(add_column_form(&x, "public", "orders")),
        "add-row" => Some(row_form(&x, &orders, None)),
        "edit-row" => row_object(&x, 0).map(|r| row_form(&x, &orders, Some(&r))),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static DATATABLES: Spec = Spec {
    slug: "datatables",
    crumb: "Automation › Data Tables",
    title: "Data Tables",
    description: "The workspace's PostgreSQL tables: browse, edit and change them, and query them from runs with wmi.datatable.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/workspaces/{workspace}/datatables",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Table", 280.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No database is set up for this workspace.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/workspaces/w1/datatables"]]),
    }],
    web: "/#Data%20tables",
    live: "api:/workspaces",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    fn page() -> Value {
        json!({
            "workspace": { "id": "w1", "role": "owner" },
            "config": { "configured": true, "resourceId": "cr5", "resource": "automation-db", "searchPath": ["public", "audit"] },
            "schemas": [{ "name": "public", "tables": [{ "name": "orders", "kind": "table", "rows": 3, "key": ["id"], "columns": [
                { "name": "id", "type": "bigint", "nullable": false, "default": "nextval('orders_id_seq'::regclass)" },
                { "name": "customer", "type": "text", "nullable": false, "default": null },
                { "name": "total", "type": "numeric", "nullable": true, "default": null },
            ] }] }, { "name": "audit", "tables": [] }],
            "selected": { "schema": "public", "table": "orders", "offset": 0 },
            "data": { "columns": [{ "name": "id" }, { "name": "customer" }, { "name": "total" }], "rows": [[1042, "Ada", null]] },
        })
    }

    #[test]
    fn choosing_the_database_sends_what_the_web_sends() {
        let x = page();
        let resources = vec![
            json!({ "id": "cr5", "name": "automation-db", "type": "postgresql", "access": "edit", "secrets": ["password"] }),
            json!({ "id": "cr7", "name": "warehouse-replica", "type": "postgresql", "access": "read" }),
        ];
        let mut f = configure_form(&x, &resources);
        assert_eq!((f.method, f.path.as_str()), ("PUT", "/api/workspaces/w1/datatables"));
        assert_eq!(f.body(), json!({ "resourceId": "cr5", "searchPath": ["public", "audit"] }));
        match &f.get("resourceId").expect("resource").kind {
            FK::Select(o) => assert_eq!(o.iter().map(|x| x.1.as_str()).collect::<Vec<_>>(), vec!["Choose a database", "automation-db"]),
            _ => panic!("a choice"),
        }
        f.field("Schemas").expect("schemas").value = " public , ,staging".into();
        assert_eq!(f.body()["searchPath"], json!(["public", "staging"]));
    }

    #[test]
    fn new_table_and_add_column_send_what_the_web_sends() {
        let x = page();
        let mut f = new_table_form(&x);
        f.field("Table name").expect("name").value = "shipments".into();
        assert_eq!(f.path, "/api/workspaces/w1/datatables/change");
        assert_eq!(
            f.body(),
            json!({ "action": "create_table", "schema": "public", "table": "shipments", "columns": [{ "name": "id", "type": "bigserial", "nullable": false, "default": "", "key": true }] })
        );
        // Run It waits for the preview.
        assert!(!(f.ready)(&f));
        let a = add_column_form(&x, "public", "orders");
        assert_eq!(
            a.body(),
            json!({ "action": "add_column", "schema": "public", "table": "orders", "columns": [{ "name": "", "type": "text", "nullable": true, "default": "", "key": false }] })
        );
    }

    #[test]
    fn rows_send_only_what_changed_with_the_key() {
        let x = page();
        let ti = find(&x["schemas"], "public", "orders").expect("orders");
        let r = row_object(&x, 0).expect("row");
        let mut f = row_form(&x, &ti, Some(&r));
        (f.adjust)(&mut f);
        assert_eq!((f.method, f.path.as_str()), ("PUT", "/api/workspaces/w1/datatables/rows"));
        // total is NULL: its box is off, and the web sends it as NULL again.
        assert!(f.fields[2].disabled);
        f.fields[1].value = "Ada L".into();
        assert_eq!(f.body(), json!({ "schema": "public", "table": "orders", "values": { "customer": "Ada L", "total": null }, "key": { "id": 1042 } }));
        let mut add = row_form(&x, &ti, None);
        add.fields[1].value = "Grace".into();
        assert_eq!((add.method, add.body()), ("POST", json!({ "schema": "public", "table": "orders", "values": { "customer": "Grace" } })));
    }

    #[test]
    fn the_console_sends_what_the_web_sends() {
        assert_eq!(query_body("SELECT $1", "[42, \"open\"]").expect("ok"), json!({ "sql": "SELECT $1", "params": [42, "open"] }));
        assert_eq!(query_body("SELECT 1", " ").expect("ok"), json!({ "sql": "SELECT 1", "params": [] }));
        assert_eq!(query_body("SELECT $1", "42").expect("ok")["params"], json!([42]));
        assert!(query_body("SELECT $1", "[42").is_err());
        assert_eq!(
            (cell_text(&json!(null)), cell_text(&json!({"a": 1})), cell_text(&json!(2.0)), cell_text(&json!(2.5))),
            ("NULL".into(), "{\"a\":1}".into(), "2".into(), "2.5".into())
        );
    }

    #[test]
    fn the_tree_finds_the_table_clicked() {
        let (rows, at) = tree_rows(&page());
        assert_eq!(rows.len(), 4);
        assert_eq!(at[1], Some(("public".to_string(), "orders".to_string())));
        assert_eq!(at[3], None);
    }
}
