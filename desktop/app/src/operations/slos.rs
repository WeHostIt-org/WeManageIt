//! SLOs (Observe), as the web's page: each objective with its target, what
//! it achieved, the error budget left and how fast it burns. New SLO and
//! Edit are the web's three-step wizard, native: the indicator, the target
//! and window, then the name and alerting. Deleting one (with its alert
//! rules) opens the browser.

use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{row, sec, t, Cx};
use crate::TableCell;

pub async fn extra(client: &wemanageit::Client) -> Value {
    let list = client.call("GET", "/api/observe/slos", &[], None).await.unwrap_or(Value::Null);
    let mut reports = serde_json::Map::new();
    for o in arr(&list).iter() {
        let id = s(o, "id").into_owned();
        let path = format!("/api/observe/slos/{}/report", crate::search::encode(&id));
        let r = match client.call("GET", &path, &[], None).await {
            Ok(v) => v,
            Err(e) => json!({ "_error": e.to_string() }),
        };
        reports.insert(id, r);
    }
    let folders = client.call("GET", "/api/dashboard-folders", &[], None).await.unwrap_or(json!([]));
    json!({ "reports": reports, "folders": folders })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let mut reports = serde_json::Map::new();
    for o in arr(&d["/observe/slos"]).iter() {
        let id = s(o, "id").into_owned();
        reports.insert(id.clone(), d[format!("/observe/slos/{id}/report").as_str()].clone());
    }
    json!({ "reports": reports, "folders": d["/dashboard-folders"] })
}

/// A share as the web's percent(): "Unknown" when there is none.
fn percent(v: &Value, digits: usize) -> String {
    match v.as_f64() {
        Some(f) if f.is_finite() => format!("{:.*}%", digits, f * 100.0),
        _ => "Unknown".into(),
    }
}

/// The error budget's Status: its tone (26 good, 27 warn, 28 bad, 29
/// unknown) and word, as the web's budgetTone.
fn budget(b: &Value) -> (i32, &'static str) {
    match b.as_f64() {
        None => (29, "Unknown"),
        Some(b) if b <= 0.0 => (28, "Exhausted"),
        Some(b) if b < 0.25 => (27, "Running low"),
        _ => (26, "Healthy"),
    }
}

fn number(v: &Value) -> String {
    match v.as_f64() {
        Some(f) => {
            let t = format!("{f}");
            t.strip_suffix(".0").map(str::to_string).unwrap_or(t)
        }
        None => s(v, "").into_owned(),
    }
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (items, x) = data(p);
    let write = super::is_operator(st);
    st.set_list_crumbs(crate::kube::strings(&["Observe".into(), "SLOs".into()]));
    st.set_list_title(SLOS.title.into());
    let mut bands = vec![];
    if p.items.first().is_some_and(Value::is_array) && items.is_empty() {
        let mut e = sec("slo-empty", 14, "No SLOs Yet");
        e.note = "An SLO measures an indicator, such as the share of successful requests, against a target over 7 to 30 days, and can alert when the budget burns too fast.".into();
        bands.push(crate::kube::one(e));
    } else if !items.is_empty() {
        let rows = items
            .iter()
            .map(|o| {
                let sli = &o["sli"];
                let kind =
                    if s(sli, "type") == "ratio" { "Good ÷ total".to_string() } else { format!("Threshold {} {}", s(sli, "op"), number(&sli["threshold"])) };
                let mut detail = format!("{kind} · {} days", number(&o["windowDays"]));
                if !s(o, "description").is_empty() {
                    detail = format!("{detail} · {}", s(o, "description"));
                }
                let r = &x["reports"][s(o, "id").as_ref()];
                let budget_cell = if !s(r, "_error").is_empty() {
                    t(format!("Not measured: {}", s(r, "_error"))).tone(29)
                } else {
                    let (tone, word) = budget(&r["budgetRemaining"]);
                    let mut c = t(format!("{} · {word}", percent(&r["budgetRemaining"], 1))).tone(tone);
                    let errors: Vec<String> = arr(&r["errors"]).iter().filter_map(|e| e.as_str().map(str::to_string)).collect();
                    if !errors.is_empty() {
                        c = c.sub(errors.join("\n"));
                    }
                    c
                };
                let burn = |k: &str| match r["burnRates"][k].as_f64() {
                    Some(v) => format!("{v:.2}×"),
                    None => "Unknown".into(),
                };
                let mut burns = t(format!("{} · {} · {} · {}", burn("1h"), burn("6h"), burn("1d"), burn("3d")));
                if r["burnRates"]["1h"].as_f64().unwrap_or(0.0) > 14.4 {
                    burns = burns.sub("Fast burn");
                }
                let al = &o["alerting"];
                let (fast, slow) = (al["fastBurn"].as_bool() == Some(true), al["slowBurn"].as_bool() == Some(true));
                let alerting = if fast || slow {
                    let which: Vec<&str> = [(fast, "Fast"), (slow, "Slow")].iter().filter(|w| w.0).map(|w| w.1).collect();
                    t(format!("{} burn", which.join(" and "))).tone(26)
                } else {
                    t("Off").tone(29)
                };
                let mut cells = vec![
                    t(s(o, "name").into_owned()).bold().sub(detail),
                    t(percent(&o["target"], 2)).tone(21),
                    t(percent(&r["achieved"], 3)).tone(21),
                    budget_cell,
                    burns,
                    alerting,
                ];
                if write {
                    let mut acts = t("");
                    acts.button = "Edit".into();
                    acts.button2 = "Delete".into();
                    acts.plain2 = true;
                    cells.push(acts);
                }
                row(cells)
            })
            .collect();
        let (head, widths): (Vec<&str>, Vec<f32>) = if write {
            (
                vec!["SLO", "Target", "Achieved", "Error budget left", "Burn rate (1 h · 6 h · 1 d · 3 d)", "Alerting", ""],
                vec![470.0, 80.0, 90.0, 185.0, 255.0, 165.0, 175.0],
            )
        } else {
            (
                vec!["SLO", "Target", "Achieved", "Error budget left", "Burn rate (1 h · 6 h · 1 d · 3 d)", "Alerting"],
                vec![470.0, 80.0, 90.0, 185.0, 255.0, 165.0],
            )
        };
        // In pixels, as the web's: the SLO keeps its room and the table
        // scrolls sideways rather than squeezing it.
        let mut k = crate::kube::wide_table(sec("slo-list", 0, "Objectives"), &head, &widths, rows);
        k.meta = items.len().to_string().into();
        bands.push(crate::kube::one(k));
    }
    let head =
        if write { vec![crate::ActionItem { id: "slo-new".into(), label: "New SLO".into(), primary: true, needs_row: false, danger: false }] } else { vec![] };
    crate::panels::show(st, "slos", "Targets for how often a service is good, and how fast the error budget burns", head, bands);
}

// ---- The wizard -----------------------------------------------------------------------

const STEPS: [&str; 3] = ["1. Indicator", "2. Target and window", "3. Name and alerting"];

fn val(f: &Form, key: &str) -> String {
    f.get(key).map(|x| x.value.clone()).unwrap_or_default()
}

fn choice(f: &Form, key: &str) -> String {
    f.get(key).map(|x| x.choice().to_string()).unwrap_or_default()
}

fn step(f: &Form) -> usize {
    f.get("_steps").map(|x| x.chosen + 1).unwrap_or(1)
}

fn code(key: &'static str, label: &str, value: &str) -> F {
    let mut c = F::new(key, label, FK::Multi).value(value);
    c.rows = 5;
    c.mono = true;
    c
}

fn slo_form(o: Option<&Value>, x: &Value) -> Form {
    let blank = json!({
        "name": "", "description": "", "folderId": "",
        "sli": { "type": "ratio", "good": "", "total": "" },
        "target": 0.995, "windowDays": 28,
        "alerting": { "fastBurn": true, "slowBurn": true, "labels": {}, "annotations": {} },
        "labels": {},
    });
    let v = o.cloned().unwrap_or(blank);
    let sli = &v["sli"];
    let mut steps = F::new("_steps", "", FK::Note);
    steps.item = 23;
    steps.notes = STEPS.iter().map(|x| x.to_string()).collect();
    let mut kind = F::new(
        "_sli",
        "The indicator (SLI)",
        FK::Radio(vec![("ratio".into(), "Ratio of good to total events".into()), ("threshold".into(), "Threshold on a measurement".into())]),
    );
    kind.item = 17;
    kind.choose(if s(sli, "type") == "threshold" { "threshold" } else { "ratio" });
    let mut note = F::new("", "", FK::Note);
    note.item = 6;
    note.hint = "Counters (wrapped in rate() for you) or PromQL that may use $__window.".into();
    let mut op = F::new(
        "_op",
        "A sample is good when it is",
        FK::Select(vec![("lt".into(), "below".into()), ("le".into(), "at most".into()), ("gt".into(), "above".into()), ("ge".into(), "at least".into())]),
    )
    .half();
    let chosen_op = s(sli, "op");
    op.choose(if chosen_op.is_empty() { "lt" } else { &chosen_op });
    let threshold = if sli["threshold"].is_number() { number(&sli["threshold"]) } else { "0.5".into() };
    let target = v["target"].as_f64().map(|t| {
        let p = format!("{:.4}", t * 100.0);
        p.trim_end_matches('0').trim_end_matches('.').to_string()
    });
    let mut window =
        F::new("_window", "Window", FK::Radio(vec![("7".into(), "7 days".into()), ("28".into(), "28 days".into()), ("30".into(), "30 days".into())])).half();
    window.item = 17;
    window.choose(&number(&v["windowDays"]));
    let mut folders = vec![(String::new(), "General".to_string())];
    folders.extend(arr(&x["folders"]).iter().map(|f| (s(f, "id").into_owned(), s(f, "title").into_owned())));
    let mut folder = F::new("_folder", "Folder", FK::Select(folders)).half();
    folder.choose(&s(&v, "folderId"));
    let mut description = F::new("_description", "Description", FK::Multi).value(&s(&v, "description"));
    description.rows = 2;
    let mut legend = F::new("", "Alerting", FK::Note);
    legend.item = 6;
    let check = |key: &'static str, label: &str, on: bool| {
        let mut c = F::new(key, label, FK::Check);
        c.on = on;
        c
    };
    let fields = vec![
        steps,
        // 1. Indicator
        kind,
        note,
        code("_good", "Good events", &s(sli, "good")),
        code("_total", "All events", &s(sli, "total")),
        code("_query", "Measurement (a gauge)", &s(sli, "query")),
        op,
        F::new("_threshold", "Threshold", FK::Number).value(&threshold).half(),
        // 2. Target and window
        F::new("_target", "Target (percent good)", FK::Number)
            .value(&target.unwrap_or_else(|| "99.5".into()))
            .hint("99.5 leaves an error budget of 0.5% of the window.")
            .half(),
        window,
        // 3. Name and alerting
        F::text("_name", "Name").value(&s(&v, "name")).half(),
        folder,
        description,
        legend,
        check("_fast", "Alert on a fast burn (2% of the budget in an hour)", v["alerting"]["fastBurn"].as_bool() == Some(true)),
        check("_slow", "Alert on a slow burn (10% of the budget in three days)", v["alerting"]["slowBurn"].as_bool() == Some(true)),
    ];
    let (method, path, title) = match o {
        Some(o) => ("PUT", format!("/api/observe/slos/{}", crate::search::encode(&s(o, "id"))), format!("Edit {}", s(o, "name"))),
        None => ("POST", "/api/observe/slos".to_string(), "New SLO".to_string()),
    };
    let mut f = Form::new("slo-edit", &title, method, path, fields);
    // The web's Observe dialog: its buttons at the left.
    f.left = true;
    f.wide = true;
    f.cancel = "Cancel".into();
    f.base = v;
    f.adjust = adjust;
    f.shape = |f, body| {
        let mut b = f.base.clone();
        let sli = if choice(f, "_sli") == "threshold" {
            json!({ "type": "threshold", "query": val(f, "_query"), "op": choice(f, "_op"), "threshold": val(f, "_threshold").trim().parse::<f64>().unwrap_or(0.0) })
        } else {
            json!({ "type": "ratio", "good": val(f, "_good"), "total": val(f, "_total") })
        };
        b["name"] = json!(val(f, "_name"));
        b["description"] = json!(val(f, "_description"));
        b["folderId"] = json!(choice(f, "_folder"));
        b["sli"] = sli;
        b["target"] = json!(val(f, "_target").trim().parse::<f64>().unwrap_or(0.0) / 100.0);
        b["windowDays"] = json!(choice(f, "_window").parse::<i64>().unwrap_or(28));
        let on = |k: &str| f.get(k).is_some_and(|x| x.on);
        b["alerting"]["fastBurn"] = json!(on("_fast"));
        b["alerting"]["slowBurn"] = json!(on("_slow"));
        *body = b;
    };
    f.saved = Some(again);
    adjust(&mut f);
    f
}

/// Shows the step's fields, and Next until the last step, which saves.
fn adjust(f: &mut Form) {
    let at = step(f);
    let threshold = choice(f, "_sli") == "threshold";
    let editing = f.method == "PUT";
    for x in f.fields.iter_mut() {
        let on = match x.key {
            "_steps" => true,
            "_sli" | "_good" | "_total" | "_query" | "_op" | "_threshold" => at == 1,
            "_target" | "_window" => at == 2,
            "_name" | "_folder" | "_description" | "_fast" | "_slow" => at == 3,
            // The ratio's note and the Alerting legend.
            _ => (at == 1 && x.label.is_empty()) || (at == 3 && x.label == "Alerting"),
        };
        x.hidden = !on
            || (threshold && (x.key == "_good" || x.key == "_total" || (x.key.is_empty() && x.label.is_empty())))
            || (!threshold && matches!(x.key, "_query" | "_op" | "_threshold"));
        if x.key == "_name" {
            x.required = at == 3;
        }
    }
    f.submit = if at < 3 {
        "Next".into()
    } else if editing {
        "Save the SLO".into()
    } else {
        "Create the SLO".into()
    };
    f.buttons = if at > 1 { vec![("slo-back", "Back".into())] } else { vec![] };
    // Next moves on here; the last step sends the SLO.
    f.local = if at < 3 { Some(next) } else { None };
}

fn move_to(app: &crate::App, by: i32) {
    if let Some(f) = app.form.borrow_mut().as_mut() {
        let at = step(f) as i32 + by;
        if let Some(x) = f.fields.iter_mut().find(|x| x.key == "_steps") {
            x.chosen = (at.clamp(1, 3) - 1) as usize;
        }
        f.error.clear();
        adjust(f);
    }
    app.form_paint(true);
}

fn next(app: &crate::App, _body: Value) {
    move_to(app, 1);
}

/// The wizard's Back.
pub fn form_button(app: &crate::App, id: &str) -> bool {
    if id != "slo-back" {
        return false;
    }
    move_to(app, -1);
    true
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "slo-new" {
        return false;
    }
    let x = page_data(app).map(|(_, x)| x).unwrap_or(Value::Null);
    app.open_form(slo_form(None, &x));
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((all, x)) = page_data(app) else { return };
    match (sid, id) {
        ("slo-list", "cell-button") => {
            if let Some(o) = all.get(row.max(0) as usize) {
                app.open_form(slo_form(Some(o), &x));
            }
        }
        // Deleting removes its alert rules too: in the browser.
        ("slo-list", "cell-button2") => app.open_browser(SLOS.web),
        _ => {}
    }
}

pub fn demo_form(id: &str) -> Option<Form> {
    let d = demo_data();
    let x = demo_extra();
    let at = |f: &mut Form, n: usize| {
        if let Some(s) = f.fields.iter_mut().find(|x| x.key == "_steps") {
            s.chosen = n;
        }
        adjust(f);
    };
    match id {
        "new" => Some(slo_form(None, &x)),
        "edit" | "edit-2" | "edit-3" => {
            let mut f = slo_form(arr(&d["/observe/slos"]).first(), &x);
            at(
                &mut f,
                if id == "edit-2" {
                    1
                } else if id == "edit-3" {
                    2
                } else {
                    0
                },
            );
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

pub static SLOS: Spec = Spec {
    slug: "slos",
    crumb: "Observe › SLOs",
    title: "Service Level Objectives",
    description: "Targets for how often a service is good, and how fast the error budget burns",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/observe/slos",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("SLO", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No SLOs.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/observe/slos"]]),
    }],
    web: "/#observe/slos",
    live: "api:/observe/slos",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn an_slo_sends_what_the_web_sends() {
        let x = json!({ "folders": [{ "id": "f1", "title": "Payments" }] });
        let mut f = slo_form(None, &x);
        assert_eq!(f.submit, "Next");
        assert!(f.local.is_some());
        f.field("_good").unwrap().value = "http_requests_total{code!~\"5..\"}".into();
        f.field("_total").unwrap().value = "http_requests_total".into();
        f.field("_name").unwrap().value = "Checkout availability".into();
        f.field("_folder").unwrap().choose("f1");
        for _ in 0..2 {
            let s = f.fields.iter_mut().find(|x| x.key == "_steps").unwrap();
            s.chosen += 1;
            adjust(&mut f);
        }
        assert_eq!(f.submit, "Create the SLO");
        assert!(f.local.is_none());
        let body = f.body();
        assert_eq!(body["sli"], json!({ "type": "ratio", "good": "http_requests_total{code!~\"5..\"}", "total": "http_requests_total" }));
        assert_eq!(body["target"].as_f64().map(|t| (t * 1000.0).round()), Some(995.0));
        assert_eq!(body["windowDays"], json!(28));
        assert_eq!(body["folderId"], json!("f1"));
        assert_eq!(body["alerting"], json!({ "fastBurn": true, "slowBurn": true, "labels": {}, "annotations": {} }));
        assert!(body.get("_name").is_none());
        assert_eq!(budget(&json!(0.1)), (27, "Running low"));
        assert_eq!(percent(&Value::Null, 2), "Unknown");
    }
}
