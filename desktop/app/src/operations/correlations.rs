//! Correlations (Observe, administrators), as the web's page: links from a
//! field in one data source's results to a query on another, such as from
//! a log line's trace ID to the trace. New Correlation and Edit are native,
//! with the transformations and the web's test of a sample value; Try It in
//! Explore opens Explore (a rich editor) in the embedded web view. Deleting
//! one opens the browser.

use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{row, sec, t, Cx};
use crate::TableCell;

pub async fn extra(client: &wemanageit::Client) -> Value {
    json!({ "sources": client.call("GET", "/api/observe/datasources", &[], None).await.unwrap_or(Value::Null) })
}

pub fn demo_extra() -> Value {
    json!({ "sources": demo_data()["/observe/datasources"] })
}

/// A data source's name from its uid, or the uid, as the web's.
fn name(x: &Value, uid: &str) -> String {
    arr(&x["sources"]).iter().find(|d| s(d, "uid") == uid).map(|d| s(d, "name").into_owned()).unwrap_or_else(|| uid.to_string())
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (items, x) = data(p);
    st.set_list_crumbs(crate::kube::strings(&["Observe".into(), "Correlations".into()]));
    st.set_list_title(CORRELATIONS.title.into());
    let mut bands = vec![];
    if p.items.first().is_some_and(Value::is_array) && items.is_empty() {
        let mut e = sec("co-empty", 14, "No Correlations");
        let product = crate::nav::product();
        e.note = format!("For example: from the traceId field of {product} logs to the trace in {product} traces.").into();
        bands.push(crate::kube::one(e));
    } else if !items.is_empty() {
        let rows = items
            .iter()
            .map(|c| {
                let mut label = t(s(c, "label").into_owned()).bold();
                if !s(c, "description").is_empty() {
                    label = label.sub(s(c, "description").into_owned());
                }
                let query = serde_json::to_string(&c["target"]["query"]).unwrap_or_default();
                let mut acts = t("");
                acts.button = "Edit".into();
                acts.button2 = "Delete".into();
                acts.plain2 = true;
                row(vec![
                    label,
                    t(name(&x, &s(c, "sourceUid"))),
                    t(s(c, "field").into_owned()).mono(),
                    t(name(&x, &s(&c["target"], "datasourceUid"))).sub(query).submono(),
                    acts,
                ])
            })
            .collect();
        let mut k = crate::kube::table(sec("co-list", 0, "Correlations"), &["Label", "From", "Field", "To", ""], &[0.26, 0.17, 0.13, 0.26, 0.18], rows);
        k.meta = items.len().to_string().into();
        bands.push(crate::kube::one(k));
    }
    let head = vec![crate::ActionItem { id: "co-new".into(), label: "New Correlation".into(), primary: true, needs_row: false, danger: false }];
    crate::panels::show(st, "correlations", "Links from a field in results to a query on another data source", head, bands);
}

// ---- New Correlation and Edit ---------------------------------------------------------

const PLUS: &str = "M5 12h14 M12 5v14";
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2";

fn legend(label: &str) -> F {
    let mut x = F::new("", label, FK::Note);
    x.item = 6;
    x
}

/// A transformation's line: its type, field, expression (regex only) and
/// variable, the first box carrying Remove.
fn transform_line(t: &Value, n: usize) -> Vec<F> {
    let mut kind =
        F::new("", &format!("Type of transformation {n}"), FK::Select(vec![("regex".into(), "Regular expression".into()), ("logfmt".into(), "logfmt".into())]));
    kind.choose(if s(t, "type") == "logfmt" { "logfmt" } else { "regex" });
    let mut boxes = vec![
        kind,
        F::text("", &format!("Field of transformation {n}")).placeholder("field").value(&s(t, "field")),
        F::text("", &format!("Expression of transformation {n}")).placeholder("expression").value(&s(t, "expression")),
        F::text("", &format!("Variable name of transformation {n}")).placeholder("variable").value(&s(t, "mapValue")),
    ];
    for (x, w) in boxes.iter_mut().zip([1.4, 1.0, 1.4, 1.0]) {
        x.inline = true;
        x.weight = w;
    }
    boxes[3].button = "Remove".into();
    boxes[3].lead = TRASH;
    boxes
}

/// The transformations as the web sends them.
fn transforms(f: &Form) -> Vec<Value> {
    let mut out = vec![];
    for (i, x) in f.fields.iter().enumerate() {
        if x.label.starts_with("Type of transformation") {
            let v = |k: usize| f.fields.get(i + k).map(|y| y.value.clone()).unwrap_or_default();
            let kind = x.choice().to_string();
            let mut t = json!({ "type": kind, "field": v(1) });
            if kind == "regex" {
                t["expression"] = json!(v(2));
            }
            t["mapValue"] = json!(v(3));
            out.push(t);
        }
    }
    out
}

fn val(f: &Form, key: &str) -> String {
    f.get(key).map(|x| x.value.clone()).unwrap_or_default()
}

/// The target query filled with the sample value, as the web's test.
fn filled(query: &str, field: &str, sample: &str) -> Option<Value> {
    let parsed: Value = serde_json::from_str(query).ok()?;
    if sample.is_empty() {
        return None;
    }
    let v: String = sample.chars().flat_map(|c| if matches!(c, '"' | '\\') { vec!['\\', c] } else { vec![c] }).collect();
    let text =
        serde_json::to_string(&parsed).ok()?.split(&format!("${{{field}}}")).collect::<Vec<_>>().join(&v).split("${__value.raw}").collect::<Vec<_>>().join(&v);
    serde_json::from_str(&text).ok()
}

fn correlation_form(c: Option<&Value>, x: &Value) -> Form {
    let sources: Vec<(String, String)> = arr(&x["sources"]).iter().map(|d| (s(d, "uid").into_owned(), s(d, "name").into_owned())).collect();
    let pick = |key: &'static str, label: &str, uid: &str| {
        let mut f = F::new(key, label, FK::Select(sources.clone())).third();
        f.choose(uid);
        f
    };
    let first = sources.first().map(|x| x.0.clone()).unwrap_or_default();
    let get = |k: &str, d: &str| c.map(|c| s(c, k).into_owned()).unwrap_or_else(|| d.to_string());
    let field = get("field", "traceId");
    let query =
        c.map(|c| serde_json::to_string_pretty(&c["target"]["query"]).unwrap_or_default()).unwrap_or_else(|| "{\n  \"query\": \"${traceId}\"\n}".into());
    let mut q = F::new("_query", "Target query (JSON; ${field} is the value)", FK::Multi)
        .value(&query)
        .hint("For example {\"expr\": \"{service=\\\"${service}\\\"}\"} for logs.");
    q.rows = 4;
    q.mono = true;
    q.valid = Some((|t: &str| serde_json::from_str::<Value>(t).is_ok(), "Not valid JSON."));
    let mut fields = vec![
        // Three to a row, as the web's ox-grid.
        F::text("label", "Label").placeholder("Open the trace").value(&get("label", "")).third(),
        pick("sourceUid", "From data source", &c.map(|c| s(c, "sourceUid").into_owned()).unwrap_or(first)),
        F::text("field", "On the field").value(&field).third(),
        pick("_target", "To data source", &c.map(|c| s(&c["target"], "datasourceUid").into_owned()).unwrap_or_else(|| "wmi-traces".into())),
        F::text("description", "Description").value(&get("description", "")),
        q,
        legend("Transformations (extract variables from the field)"),
    ];
    for (i, tr) in c.map(|c| arr(&c["transform"])).unwrap_or_default().iter().enumerate() {
        fields.extend(transform_line(tr, i + 1));
    }
    let mut add = F::new("_add", "", FK::Note);
    add.button = "Add a Transformation".into();
    add.lead = PLUS;
    fields.push(add);
    fields.push(legend("Test"));
    // A third wide, as the web's box.
    fields.push(F::text("_sample", &format!("A sample value of {field}")).third());
    let mut out = F::new("_filled", "", FK::Note);
    out.item = 9;
    out.hidden = true;
    out.button = "Try It in Explore".into();
    fields.push(out);
    let (method, path, title) = match c {
        Some(c) => ("PUT", format!("/api/observe/correlations/{}", s(c, "id")), format!("Edit {}", s(c, "label"))),
        None => ("POST", "/api/observe/correlations".to_string(), "New Correlation".to_string()),
    };
    let mut f = Form::new("co-edit", &title, method, path, fields);
    // The web's Observe dialog: its buttons at the left.
    f.left = true;
    f.wide = true;
    f.submit = if c.is_some() { "Save" } else { "Create the Correlation" }.into();
    f.cancel = "Cancel".into();
    if let Some(c) = c {
        f.base = json!({ "version": c["version"] });
    }
    f.adjust = |f| {
        let field = val(f, "field");
        let sample_label = format!("A sample value of {}", if field.is_empty() { "the field" } else { &field });
        if let Some(x) = f.fields.iter_mut().find(|x| x.key == "_sample") {
            x.label = sample_label;
        }
        // A logfmt transformation has no expression.
        let n = f.fields.len();
        for i in 0..n {
            if f.fields[i].label.starts_with("Type of transformation") && i + 2 < n {
                f.fields[i + 2].hidden = f.fields[i].choice() == "logfmt";
            }
        }
        let shown = filled(&val(f, "_query"), &field, &val(f, "_sample"));
        if let Some(x) = f.fields.iter_mut().find(|x| x.key == "_filled") {
            x.hidden = shown.is_none();
            x.hint = shown.map(|v| v.to_string()).unwrap_or_default();
        }
        // The web's fieldsets round the transformations and the test.
        let filled_shown = f.fields.iter().any(|x| x.key == "_filled" && !x.hidden);
        let mut inside = false;
        for x in f.fields.iter_mut() {
            if x.item == 6 && !x.label.is_empty() {
                x.frame = 1;
                inside = true;
            } else if x.key == "_add" || x.key == "_filled" || (x.key == "_sample" && !filled_shown) {
                x.frame = 3;
                inside = false;
            } else if inside {
                x.frame = 2;
            }
        }
    };
    f.shape = |f, body| {
        let query: Value = serde_json::from_str(&val(f, "_query")).unwrap_or(Value::Null);
        let target = f.get("_target").map(|x| x.choice().to_string()).unwrap_or_default();
        body["target"] = json!({ "datasourceUid": target, "query": query });
        body["transform"] = json!(transforms(f));
    };
    f.act = Some(form_act);
    f.saved = Some(again);
    f
}

/// Add a Transformation, Remove, and Try It in Explore.
fn form_act(app: &crate::App, i: usize, _which: usize) {
    let mut explore = None;
    {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        let key = f.fields[i].key;
        if key == "_add" {
            let n = f.fields.iter().filter(|x| x.label.starts_with("Type of transformation")).count() + 1;
            let field = val(f, "field");
            f.fields.splice(i..i, transform_line(&json!({ "type": "regex", "field": field }), n));
        } else if key == "_filled" {
            let target = f.get("_target").map(|x| x.choice().to_string()).unwrap_or_default();
            if let Some(q) = filled(&val(f, "_query"), &val(f, "field"), &val(f, "_sample")) {
                let mut query = json!({ "refId": "A", "datasource": { "uid": target } });
                if let (Some(o), Some(add)) = (query.as_object_mut(), q.as_object()) {
                    o.extend(add.clone());
                }
                explore =
                    Some(format!("/#observe/explore?ds={}&queries={}", crate::search::encode(&target), crate::search::encode(&json!([query]).to_string())));
            }
        } else if f.fields[i].label.starts_with("Variable name of transformation") && i >= 3 {
            f.fields.drain(i - 3..=i);
        }
        (f.adjust)(f);
    }
    match explore {
        Some(hash) => {
            if let Some(rc) = crate::APP.with(|a| a.borrow().clone()) {
                rc.open_web(&hash);
            }
        }
        None => app.form_paint(true),
    }
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "co-new" {
        return false;
    }
    let x = page_data(app).map(|(_, x)| x).unwrap_or(Value::Null);
    app.open_form(correlation_form(None, &x));
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((all, x)) = page_data(app) else { return };
    match (sid, id) {
        ("co-list", "cell-button") => {
            if let Some(c) = all.get(row.max(0) as usize) {
                app.open_form(correlation_form(Some(c), &x));
            }
        }
        // Deleting is permanent: in the browser.
        ("co-list", "cell-button2") => app.open_browser(CORRELATIONS.web),
        _ => {}
    }
}

pub fn demo_form(id: &str) -> Option<Form> {
    let d = demo_data();
    let x = demo_extra();
    match id {
        "new" => Some(correlation_form(None, &x)),
        "edit" => {
            let mut f = correlation_form(arr(&d["/observe/correlations"]).first(), &x);
            if let Some(s) = f.fields.iter_mut().find(|x| x.key == "_sample") {
                s.value = "4bf92f3577b34da6a3ce929d0e0e4736".into();
            }
            (f.adjust)(&mut f);
            Some(f)
        }
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static CORRELATIONS: Spec = Spec {
    slug: "correlations",
    crumb: "Observe › Correlations",
    title: "Correlations",
    description: "Links from a field in results to a query on another data source",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/correlations",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Label", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No correlations.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/observe/correlations"]]),
    }],
    web: "/#observe/correlations",
    live: "api:/observe/correlations",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_correlation_sends_what_the_web_sends() {
        let x = json!({ "sources": [{ "uid": "wmi-logs", "name": "WeManageIt logs" }, { "uid": "wmi-traces", "name": "WeManageIt traces" }] });
        let mut f = correlation_form(None, &x);
        f.field("label").unwrap().value = "Open the trace".into();
        let n = f.fields.iter().position(|x| x.key == "_add").unwrap();
        f.fields.splice(n..n, transform_line(&json!({ "type": "logfmt", "field": "message", "mapValue": "traceId" }), 1));
        let mut body = json!({ "label": "Open the trace", "field": "traceId" });
        (f.shape)(&f, &mut body);
        assert_eq!(body["target"], json!({ "datasourceUid": "wmi-traces", "query": { "query": "${traceId}" } }));
        assert_eq!(body["transform"], json!([{ "type": "logfmt", "field": "message", "mapValue": "traceId" }]));
        assert_eq!(filled("{\"query\":\"${traceId}\"}", "traceId", "a\"b"), Some(json!({ "query": "a\"b" })));
    }
}
