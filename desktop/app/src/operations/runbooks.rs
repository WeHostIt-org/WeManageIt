//! Runbooks (Automation), as the web's page: the Runbooks and Runs tabs,
//! the runbooks with what they apply to, their version and last run (with
//! Show deleted Runbooks), and the runs with their progress. New Runbook is
//! native. A runbook's step editor (its Markdown bodies, step kinds,
//! versions and Applies To) and working through a run are rich editors, so
//! they open in the embedded web view.

use std::cell::Cell;
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{row, sec, t, Cx};
use crate::TableCell;

const TABS: [&str; 2] = ["Runbooks", "Runs"];

thread_local! {
    /// Show deleted Runbooks.
    static DELETED: Cell<bool> = const { Cell::new(false) };
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let ws = super::catalog::workspace_id();
    let mut q: Vec<(&str, &str)> = if ws.is_empty() { vec![] } else { vec![("workspace", ws.as_str())] };
    let runs = client.call("GET", "/api/runbook-runs", &q, None).await.unwrap_or(Value::Null);
    let deleted = if DELETED.with(Cell::get) {
        q.push(("deleted", "true"));
        client.call("GET", "/api/runbooks", &q, None).await.unwrap_or_else(|_| json!([]))
    } else {
        Value::Null
    };
    json!({ "runs": runs["runs"], "deleted": deleted, "workspace": ws })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    json!({ "runs": d["/runbook-runs"]["runs"], "deleted": if DELETED.with(Cell::get) { json!([]) } else { Value::Null }, "workspace": "w1" })
}

fn run_words(state: &str) -> &'static str {
    match state {
        "running" => "In progress",
        "completed" => "Completed",
        "failed" => "Failed",
        _ => "Abandoned",
    }
}

/// The web's runTone, as a status cell's tone.
fn run_tone(state: &str) -> i32 {
    match state {
        "completed" => 1,
        "running" => 2,
        "failed" => 3,
        _ => 4,
    }
}

fn applies_to(b: &Value) -> String {
    let links = arr(&b["links"]);
    if links.is_empty() {
        return "Not linked".into();
    }
    let names: Vec<String> = links.iter().take(3).map(|l| if s(l, "name").is_empty() { s(l, "ref").into_owned() } else { s(l, "name").into_owned() }).collect();
    let more = if links.len() > 3 { format!(" and {} more", links.len() - 3) } else { String::new() };
    format!("{}{more}", names.join(", "))
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (all, x) = data(p);
    let now = super::now();
    let tab = p.tab.clamp(0, 1);
    let runs = arr(&x["runs"]);
    let running = runs.iter().filter(|r| s(r, "state") == "running").count();
    let deleted = DELETED.with(Cell::get);
    let items = if deleted { arr(&x["deleted"]) } else { all };
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(crate::kube::strings(&TABS.map(String::from)));
    st.set_list_tab_counts(crate::kube::strings(&[items.len().to_string(), if running > 0 { running.to_string() } else { String::new() }]));
    st.set_list_tab(tab);
    st.set_list_title(RUNBOOKS.title.into());
    let mut bands = vec![];
    if tab == 0 {
        let mut check = row(vec![t("Show deleted Runbooks")]);
        check.kind = 5;
        check.on = deleted;
        let mut bar = sec("rb-filter", 13, "");
        bar.rows = super::model(vec![check]);
        bar.widths = super::model(vec![260.0]);
        bands.push(crate::kube::one(bar));
        if items.is_empty() {
            let mut k = sec("rb-empty", 14, if deleted { "No Deleted Runbooks" } else { "Write Your First Runbook" });
            k.note = if deleted {
                "Deleted Runbooks are kept here with their runs, ready to restore."
            } else {
                "Start with what your team does when a Server stops answering: what to look at, what to check, and which Action fixes it."
            }
            .into();
            bands.push(crate::kube::one(k));
        } else {
            let rows = items
                .iter()
                .map(|b| {
                    let mut name = t(s(b, "name").into_owned());
                    name.link = true;
                    name.sub = s(b, "description").as_ref().into();
                    let version = if b["published"].as_i64().unwrap_or(0) > 0 { t(format!("Version {}", b["published"])) } else { t("Draft").tone(14) };
                    let last = &b["lastRun"];
                    let mut run = if last.is_object() {
                        let mut c = t(run_words(&s(last, "state"))).tone(run_tone(&s(last, "state")));
                        c.sub = crate::infra::ago(&s(last, "startedAt"), now).into();
                        c
                    } else {
                        t("Never run")
                    };
                    let open = b["openRuns"].as_i64().unwrap_or(0);
                    if open > 0 {
                        run.sub = format!("{} · {open} in progress", run.sub).trim_start_matches(" · ").to_string().into();
                    }
                    row(vec![name, t(applies_to(b)), version, run])
                })
                .collect();
            bands.push(crate::kube::one(crate::kube::table(
                sec("rb-list", 0, ""),
                &["Name", "Applies To", "Version", "Last Run"],
                &[0.42, 0.26, 0.08, 0.24],
                rows,
            )));
        }
    } else if runs.is_empty() {
        let mut k = sec("rb-runs-empty", 14, "No Runs Yet");
        k.note = "Start a run from a Runbook, an incident, a Server or a Stack.".into();
        bands.push(crate::kube::one(k));
    } else {
        let rows = runs
            .iter()
            .map(|r| {
                let mut name = t(format!("RUN-{} {}", r["number"], s(r, "title")));
                name.link = true;
                let p = &r["progress"];
                let (done, total) = (p["done"].as_i64().unwrap_or(0), p["total"].as_i64().unwrap_or(0));
                let current = if s(r, "state") == "running" && !s(p, "current").is_empty() { format!(" · {}", s(p, "current")) } else { String::new() };
                let mut bar = t(format!("{done}/{total}{current} · {}", crate::infra::ago(&s(r, "startedAt"), now)));
                bar.tone = 24;
                bar.sub2 = format!("{}", if total > 0 { done as f64 / total as f64 } else { 0.0 }).into();
                row(vec![name, t(run_words(&s(r, "state"))).tone(run_tone(&s(r, "state"))), bar])
            })
            .collect();
        bands.push(crate::kube::one(crate::kube::table(sec("rb-runs", 0, ""), &[], &[0.3, 0.14, 0.56], rows)));
    }
    let head = vec![crate::ActionItem { id: "rb-new".into(), label: "New Runbook".into(), primary: true, needs_row: false, danger: false }];
    crate::panels::show(st, "runbooks", RUNBOOKS.description, head, bands);
}

/// New Runbook, as the web's: a name and when to use it.
fn create_form(workspace: &str) -> Form {
    let name = F::text("name", "Name").valid(|t| !t.trim().is_empty() && t.chars().count() <= 80, "Enter a name of up to 80 characters.");
    let mut words = F::new("description", "Description", FK::Multi).hint("When to use it, in a sentence.");
    words.rows = 2;
    let mut f = Form::new("rb-new", "New Runbook", "POST", "/api/runbooks", vec![name, words]);
    f.submit = "Create Runbook".into();
    f.base = json!({ "workspaceId": workspace });
    f.ready = |f| f.get("name").is_some_and(|x| !x.value.trim().is_empty());
    // The new runbook opens in its editor, as the web goes to it.
    f.local = Some(|app, body| {
        app.close_form();
        let Some(client) = app.client() else { return };
        app.rt.spawn(async move {
            let r = client.call("POST", "/api/runbooks", &[], Some(body)).await;
            crate::on_ui(move |app, _| match r {
                Ok(v) => {
                    again(app);
                    app.open_web(&format!("/#runbook/{}/steps", crate::search::encode(&s(&v, "id"))));
                }
                Err(e) => app.summary(crate::pages::explain(&e)),
            });
        });
    });
    f
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "rb-new" {
        return false;
    }
    let ws = page_data(app).map(|(_, x)| s(&x, "workspace").into_owned()).unwrap_or_default();
    app.open_form(create_form(&ws));
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((all, x)) = page_data(app) else { return };
    match (sid, id) {
        ("rb-filter", "toggle") => {
            DELETED.with(|d| d.set(!d.get()));
            again(app);
        }
        // A runbook opens in its editor, a run where it is worked through.
        ("rb-list", "link") => {
            let items = if DELETED.with(Cell::get) { arr(&x["deleted"]) } else { all };
            if let Some(b) = items.get(row.max(0) as usize) {
                app.open_web(&format!("/#runbook/{}/steps", crate::search::encode(&s(b, "id"))));
            }
        }
        ("rb-runs", "link") => {
            if let Some(r) = arr(&x["runs"]).get(row.max(0) as usize) {
                app.open_web(&format!("/#runbook-run/{}", r["number"]));
            }
        }
        _ => {}
    }
}

pub fn demo_form(id: &str) -> Option<Form> {
    (id == "new").then(|| create_form("w1"))
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static RUNBOOKS: Spec = Spec {
    slug: "runbooks",
    crumb: "Automation › Runbooks",
    title: "Runbooks",
    description: "Write down how your team handles a situation, step by step, and keep a record of every run.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/runbooks",
        query: &[("workspace", "{workspace}")],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Runbook", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No runbooks in this workspace.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/runbooks"]]),
    }],
    web: "/#Runbooks",
    live: "api:/runbooks",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn applies_to_reads_as_the_web() {
        let all = arr(&demo_data()["/runbooks"]);
        assert_eq!(applies_to(&all[0]), "nas-01, media");
        assert_eq!(applies_to(&all[1]), "media, proxy, monitoring and 1 more");
        assert_eq!(applies_to(&all[2]), "Not linked");
        let f = create_form("w1");
        assert!(!(f.ready)(&f));
        assert_eq!(f.body()["workspaceId"], "w1");
    }
}
