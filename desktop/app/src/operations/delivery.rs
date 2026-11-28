//! Delivery Settings (Delivery, administrators), as the web's page: where
//! this workspace promotes to and how it is protected, its Git sync (with
//! Preview a Pull, Pull Now and Commit Now), Save Delivery Settings, forks
//! and tests, all native. The Git webhook's address carries a secret: it
//! is shown masked and copied whole. Removing a test opens the browser.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use super::draft::{self, field, Kind as DK};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::muted;
use crate::kube::{act, row, sec, t, Cx};
use crate::TableCell;

thread_local! {
    /// The settings being changed (Null: as read), the fork's name and the
    /// test being added.
    static DRAFT: RefCell<(Value, String, Value)> = const { RefCell::new((Value::Null, String::new(), Value::Null)) };
}

const KINDS: [(&str, &str); 6] =
    [("action", "Action"), ("flow", "Flow"), ("app", "App"), ("route", "HTTP route"), ("schedule", "Schedule"), ("trigger", "Trigger")];

fn kind_label(k: &str) -> String {
    KINDS.iter().find(|(a, _)| *a == k).map(|(_, b)| b.to_string()).unwrap_or_else(|| if k == "variable" { "Variable".into() } else { k.to_string() })
}

/// The settings, the latest test results, the fork, the repositories, the
/// Actions and the workspaces, beside the tests (the list).
pub async fn extra(client: &wemanageit::Client) -> Value {
    let ws = super::catalog::workspace_id();
    let e = crate::search::encode(&ws);
    let q = [("workspace", ws.as_str())];
    let get = |p: String, scoped: bool| async move { client.call("GET", &p, if scoped { &q } else { &[] }, None).await.unwrap_or(Value::Null) };
    json!({
        "rules": get(format!("/api/workspaces/{e}/delivery"), false).await,
        "runs": get("/api/ci-results".into(), true).await,
        "fork": get(format!("/api/workspaces/{e}/fork"), false).await,
        "repos": get("/api/git/repositories".into(), false).await,
        "actions": get("/api/actions".into(), true).await,
        "workspaces": get("/api/workspaces".into(), false).await,
        "workspace": ws,
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let fork = if d["/workspaces/w1/fork"].is_object() { d["/workspaces/w1/fork"].clone() } else { Value::Null };
    json!({
        "rules": d["/workspaces/w1/delivery"],
        "runs": d["/ci-results"],
        "fork": fork,
        "repos": d["/git/repositories"],
        "actions": d["/actions"],
        "workspaces": [{ "id": "w1", "name": "Media" }, { "id": "w2", "name": "Payments" }],
        "workspace": "w1",
    })
}

/// The web's toLocaleString: "11/24/2026, 5:19:45 PM".
fn when(iso: &str) -> String {
    super::schedules::local(iso, "%-m/%-d/%Y, %-I:%M:%S %p")
}

fn joined(v: &Value) -> String {
    arr(v).iter().filter_map(|x| x.as_str()).collect::<Vec<_>>().join(", ")
}

fn list(text: &str) -> Vec<String> {
    text.split(',').map(|x| x.trim().to_string()).filter(|x| !x.is_empty()).collect()
}

/// The settings as changed so far, with the lists as the web's typed text.
fn rules(x: &Value) -> Value {
    let d = DRAFT.with(|d| d.borrow().0.clone());
    if d.is_object() {
        return d;
    }
    let mut r = x["rules"].clone();
    if !r.is_object() {
        return json!({});
    }
    r["_users"] = json!(joined(&r["bypassUsers"]));
    r["_groups"] = json!(joined(&r["bypassGroups"]));
    if r["promotesTo"].is_null() {
        r["promotesTo"] = json!("");
    }
    if r["git"]["repositoryId"].is_null() {
        r["git"]["repositoryId"] = json!("");
    }
    r
}

fn across(f: draft::Field) -> draft::Field {
    let mut f = f;
    f.half = false;
    f
}

fn protection_fields(x: &Value) -> Vec<draft::Field> {
    let ws = s(x, "workspace");
    let mut to = vec![(String::new(), "Not paired".to_string())];
    to.extend(arr(&x["workspaces"]).iter().filter(|w| s(w, "id") != ws).map(|w| (s(w, "id").into_owned(), s(w, "name").into_owned())));
    vec![
        field("/promotesTo", "Promotes to", DK::Select(to)).hint("Pairs this development workspace with its production one."),
        field("/pathPrefix", "Path prefix", DK::Text)
            .hint("Keeps this workspace's route paths, App paths and email addresses apart from other copies (/prefix/…)."),
        field("/requireApprovals", "Approvals for promotions here", DK::Number),
        field("/_users", "Bypass users", DK::Text).hint("Usernames, comma-separated: they may change it directly (audited) and skip approvals and tests."),
        field("/_groups", "Bypass groups", DK::Text).hint("Workspace groups, comma-separated."),
        across(field("/protected", "Protected (production): items change only by promotion or Git", DK::Check)),
        across(field("/requireCi", "Promotions here need the items' tests to pass", DK::Check)),
        across(field("/restrictForks", "No forks of this workspace", DK::Check)),
        across(field("/restrictPublicApps", "No apps open to anyone", DK::Check)),
        across(field("/restrictPublicLinks", "No public links to runs", DK::Check)),
    ]
}

fn git_fields(x: &Value) -> Vec<draft::Field> {
    let mut repos = vec![(String::new(), "None".to_string())];
    repos.extend(arr(&x["repos"]).iter().map(|r| (s(r, "id").into_owned(), format!("{} ({})", s(r, "name"), s(r, "branch")))));
    vec![
        field("/git/repositoryId", "Repository", DK::Select(repos)).hint("From Git repositories; its account needs write access to push."),
        field("/git/path", "Directory", DK::Text).hint("Where the definitions live in the repository; its root when empty."),
        field("/git/intervalSeconds", "Check for commits every (seconds)", DK::Number),
        across(field("/git/push", "Commit each deployment to Git", DK::Check)),
        across(field("/git/pull", "Deploy new commits (polling, or at once from the webhook)", DK::Check)),
        across(field("/git/prune", "Delete items removed from Git", DK::Check)),
    ]
}

fn fork_fields() -> Vec<draft::Field> {
    vec![across(
        field("/name", "Fork this workspace", DK::Text)
            .placeholder("Name of the fork")
            .hint("A copy for isolated work; its routes, Schedules and triggers start disabled."),
    )]
}

fn test_fields(x: &Value) -> Vec<draft::Field> {
    let mut actions = vec![(String::new(), "Test Action".to_string())];
    actions.extend(arr(&x["actions"]).iter().map(|a| (s(a, "id").into_owned(), s(a, "name").into_owned())));
    vec![
        across(field("/kind", "", DK::Select(KINDS.iter().map(|(k, l)| (k.to_string(), l.to_string())).collect()))),
        across(field("/name", "", DK::Text).placeholder("Item name")),
        across(field("/actionId", "", DK::Select(actions))),
    ]
}

fn test_draft() -> Value {
    let d = DRAFT.with(|d| d.borrow().2.clone());
    if d.is_object() {
        d
    } else {
        json!({ "kind": "flow", "name": "", "actionId": "" })
    }
}

/// A panel of draft rows: the rows before them, the fields, and the rows after them.
fn panel(id: &str, title: &str, head: Vec<crate::KRow>, fields: &[draft::Field], v: &Value, tail: Vec<crate::KRow>) -> crate::KSec {
    let at = head.len();
    let mut widths: Vec<f32> = (0..at).flat_map(|i| [i as f32, -2.0]).collect();
    let mut rows = head;
    let (rs, ws, _) = draft::rows_per(fields, v, 2);
    widths.extend(ws.iter().map(|w| if *w >= 0.0 { w + at as f32 } else { *w }));
    rows.extend(rs);
    let n = rows.len();
    widths.extend((0..tail.len()).flat_map(|i| [(n + i) as f32, -2.0]));
    rows.extend(tail);
    let mut k = sec(id, 7, title);
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 2;
    k
}

/// The webhook's address with its secret part hidden.
fn masked(url: &str) -> String {
    match url.rsplit_once('/') {
        Some((base, _)) => format!("{base}/••••"),
        None => "••••".into(),
    }
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (tests, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(DELIVERY.title.into());
    let r = rules(&x);
    let mut bands = vec![];
    // Promotion and Protection.
    let head = if s(&r, "promotesFrom").is_empty() { vec![] } else { vec![muted(&format!("Promoted to from {}.", s(&r, "promotesFrom")))] };
    let mut protect = panel("ds-protect", "Promotion and Protection", head, &protection_fields(&x), &r, vec![]);
    // The web's shield-check before the title, and no rule under it.
    protect.lead = "M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z M9 12l2 2 4-4".into();
    protect.unruled = true;
    bands.push(crate::kube::one(protect));
    // Git Sync, its state when a repository is chosen.
    let git = &r["git"];
    let chosen = !s(&x["rules"]["git"], "repositoryId").is_empty();
    let mut tail = vec![];
    if chosen {
        // The web's git line: a state badge, the commit in mono, then when.
        let status = s(git, "status");
        let badge = match status.as_ref() {
            "error" => 13,
            "partial" => 12,
            "" => 14,
            _ => 11,
        };
        let mut cells = vec![t(if status.is_empty() { "not synced yet".to_string() } else { status.to_string() }).tone(badge)];
        if !s(git, "commit").is_empty() {
            let mut c = t(s(git, "commit").chars().take(10).collect::<String>());
            c.mono = true;
            cells.push(c);
        }
        if !s(git, "syncedAt").is_empty() {
            cells.push(t(when(&s(git, "syncedAt"))));
        }
        let mut st = row(cells);
        st.kind = 27;
        tail.push(st);
        if !s(git, "error").is_empty() {
            let mut e = row(vec![t(s(git, "error").into_owned()).tone(3)]);
            e.kind = 4;
            tail.push(e);
        }
        if !s(git, "webhook").is_empty() {
            // A read-only box, as the web's; its secret part stays hidden.
            let hook = [field("/w", "Webhook URL", DK::Text).off(true).hint("Add it to the repository's push webhooks to deploy commits at once.")];
            tail.extend(draft::rows(&hook, &json!({ "w": masked(&s(git, "webhook")) })).0);
        }
    }
    let mut g = panel("ds-git", "Git Sync", vec![], &git_fields(&x), &r, tail);
    if chosen {
        g.buttons = super::model(vec![act("ds-plan", "Preview a Pull", false), act("ds-pull", "Pull Now", false), act("ds-push", "Commit Now", false)]);
        g.foot = true;
    }
    bands.push(crate::kube::one(g));
    let mut save = sec("ds-save", 34, "");
    save.buttons = super::model(vec![act("ds-save", "Save Delivery Settings", true)]);
    save.foot = true;
    bands.push(crate::kube::one(save));
    bands.push(forks_band(&x));
    bands.push(tests_band(&tests, &x));
    crate::panels::show(st, "delivery", DELIVERY.description, vec![], bands);
}

fn forks_band(x: &Value) -> crate::KBand {
    let fork = &x["fork"];
    if !fork.is_object() {
        let name = DRAFT.with(|d| d.borrow().1.clone());
        let mut k = panel("ds-fork", "Forks", vec![], &fork_fields(), &json!({ "name": name }), vec![]);
        k.buttons = super::model(vec![act("ds-fork-new", "Create Fork", true)]);
        k.foot = true;
        return crate::kube::one(k);
    }
    let parent = s(fork, "parentName").into_owned();
    let mut head = sec("ds-fork", 7, "Forks");
    let mut text =
        row(vec![t(format!("Forked from {parent} by {} on {}. Its changes go back by promotion.", s(fork, "createdBy"), when(&s(fork, "createdAt"))))]);
    text.kind = 6;
    head.rows = super::model(vec![text]);
    head.widths = super::model(vec![0.0, -2.0]);
    head.cols = 2;
    let changes = arr(&fork["changes"]);
    let mut parts = vec![head];
    if changes.is_empty() {
        let mut k = sec("ds-fork-none", 7, "");
        k.rows = super::model(vec![muted("Neither has changed since.")]);
        k.widths = super::model(vec![0.0, -2.0]);
        k.cols = 2;
        parts.push(k);
    } else {
        let rows = changes
            .iter()
            .map(|c| {
                let mut item = t(format!("{} {}", kind_label(&s(c, "kind")), s(c, "name")));
                item.bold = true;
                let conflict = if c["conflict"].as_bool() == Some(true) { t("conflict").tone(13) } else { t("") };
                let or = |k: &str| if s(c, k).is_empty() { "—".to_string() } else { s(c, k).into_owned() };
                row(vec![item, conflict, t(or("fork")), t(or("parent"))])
            })
            .collect();
        parts.push(crate::kube::table(
            sec("ds-fork-changes", 0, ""),
            &["ITEM", "", "HERE", &format!("IN {}", parent.to_uppercase())],
            &[0.35, 0.12, 0.26, 0.27],
            rows,
        ));
    }
    let mut b = sec("ds-fork-update", 34, "");
    b.buttons = super::model(vec![act("ds-fork-update", &format!("Update From {parent}"), false)]);
    b.foot = true;
    parts.push(b);
    crate::kube::joined(parts)
}

fn tests_band(tests: &[Value], x: &Value) -> crate::KBand {
    let mut head = sec("ds-tests-head", 7, "Tests");
    head.rows = super::model(vec![muted(
        "A test Action runs after each deployment of what it tests. Name items in it with a comment such as // wmi:test flow/nightly, or here.",
    )]);
    head.widths = super::model(vec![0.0, -2.0]);
    head.cols = 2;
    let runs = arr(&x["runs"]);
    let rows = tests
        .iter()
        .map(|te| {
            let mut item = t(format!("{} {}", kind_label(&s(te, "kind")), s(te, "name")));
            item.bold = true;
            let r = runs.iter().find(|r| s(r, "kind") == s(te, "kind") && s(r, "name") == s(te, "name") && s(r, "action") == s(te, "action"));
            let result = match r {
                Some(r) => {
                    let tone = match s(r, "state").as_ref() {
                        "succeeded" => 11,
                        "failed" => 13,
                        _ => 12,
                    };
                    t(format!("{} · v{}", s(r, "state"), r["number"])).tone(tone)
                }
                None => t("Not run yet").tone(23),
            };
            let mut remove = t("");
            remove.button = "Remove".into();
            row(vec![item, t(s(te, "action").into_owned()), result, remove])
        })
        .collect();
    let mut table = crate::kube::table(sec("ds-tests", 0, ""), &["TESTED ITEM", "TEST ACTION", "LATEST RESULT", ""], &[0.28, 0.27, 0.27, 0.18], rows);
    table.boxed = true;
    let mut add = panel("ds-test-add", "", vec![], &test_fields(x), &test_draft(), vec![]);
    add.buttons = super::model(vec![act("ds-test-new", "Add Test", false)]);
    crate::kube::joined(vec![head, table, add])
}

// ---- Clicks -------------------------------------------------------------------------

fn path(x: &Value, rest: &str) -> String {
    format!("/api/workspaces/{}{rest}", crate::search::encode(&s(x, "workspace")))
}

fn save(app: &crate::App, x: &Value) {
    let r = rules(x);
    let mut body = match draft::body(&protection_fields(x), &r).and_then(|b| draft::body(&git_fields(x), &b)) {
        Ok(b) => b,
        Err(e) => return app.summary(e),
    };
    let o = body.as_object_mut().expect("settings");
    o.remove("promotesFrom");
    let users = list(&s(&r, "_users"));
    let groups = list(&s(&r, "_groups"));
    o.remove("_users");
    o.remove("_groups");
    o.insert("bypassUsers".into(), json!(users));
    o.insert("bypassGroups".into(), json!(groups));
    if s(&body, "promotesTo").is_empty() {
        body["promotesTo"] = Value::Null;
    }
    if let Some(g) = body["git"].as_object_mut() {
        for k in ["commit", "status", "error", "syncedAt", "webhook"] {
            g.remove(k);
        }
        if g.get("repositoryId").and_then(Value::as_str) == Some("") {
            g.insert("repositoryId".into(), Value::Null);
        }
    }
    super::vulnerabilities::call(app, "PUT", path(x, "/delivery"), Some(body), |app, _| {
        DRAFT.with(|d| d.borrow_mut().0 = Value::Null);
        app.summary("Delivery settings saved.");
        again(app);
    });
}

/// What a pull would change, as the web's preview: each change with its diff.
fn plan_form(changes: &[Value]) -> Form {
    let shown: Vec<&Value> = changes.iter().filter(|c| s(c, "op") != "unchanged").collect();
    let mut fields = vec![];
    if shown.is_empty() {
        let mut n = F::new("", "", FK::Note).hint("Git has nothing new.");
        n.item = 6;
        fields.push(n);
    }
    for c in shown {
        let mut f = F::new("", &kind_label(&s(c, "kind")), FK::Note).hint(&s(c, "name"));
        f.item = 22;
        f.tag = s(c, "op").into_owned();
        f.about = s(c, "error").into_owned();
        let (lines, tones) = super::versions::lines(&s(c, "diff"));
        f.notes = lines;
        f.table_tones = tones;
        fields.push(f);
    }
    let mut f = Form::new("ds-plan", "Pull Preview", "GET", "", fields);
    f.wide = true;
    f.submit = String::new();
    f.cancel = "Close".into();
    f.press = |f, i, _| {
        if let Some(x) = f.fields.get_mut(i) {
            x.on = !x.on;
        }
    };
    f
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((tests, x)) = page_data(app) else { return };
    match (sid, id) {
        (_, "ds-save") => save(app, &x),
        (_, "ds-plan") => super::vulnerabilities::call(app, "GET", path(&x, "/git/plan"), None, |app, v| app.open_form(plan_form(&arr(&v["changes"])))),
        (_, "ds-pull") => super::vulnerabilities::call(app, "POST", path(&x, "/git/pull"), None, |app, _| {
            app.summary("Deployed the repository's definitions.");
            again(app);
        }),
        (_, "ds-push") => super::vulnerabilities::call(app, "POST", path(&x, "/git/push"), None, |app, v| {
            let c: String = s(v, "commit").chars().take(10).collect();
            app.summary(if v["changed"].as_bool() == Some(true) { format!("Committed {c}") } else { "Git already has these definitions.".into() });
            again(app);
        }),
        ("ds-git", "copy") => {
            let url = s(&x["rules"]["git"], "webhook").into_owned();
            let ok = arboard::Clipboard::new().and_then(|mut c| c.set_text(url)).is_ok();
            app.summary(if ok { "Webhook URL copied." } else { "Could not copy the webhook URL." });
        }
        (_, "ds-fork-new") => {
            let name = DRAFT.with(|d| d.borrow().1.trim().to_string());
            if name.is_empty() {
                return app.summary("Enter the fork's name.");
            }
            super::vulnerabilities::call(app, "POST", path(&x, "/fork"), Some(json!({ "name": name })), |app, _| {
                DRAFT.with(|d| d.borrow_mut().1.clear());
                super::catalog::forget_workspaces();
                app.summary("Fork created: choose it under Workspace.");
                again(app);
            });
        }
        (_, "ds-fork-update") => {
            let parent = s(&x["fork"], "parentName").into_owned();
            FORK_PARENT.with(|p| *p.borrow_mut() = parent);
            super::vulnerabilities::call(app, "POST", path(&x, "/fork/update"), None, |app, v| {
                let conflicts: Vec<String> = arr(&v["conflicts"]).iter().filter_map(|c| c.as_str().map(str::to_string)).collect();
                let parent = FORK_PARENT.with(|p| p.borrow().clone());
                app.summary(if conflicts.is_empty() {
                    format!("Updated from {parent}.")
                } else {
                    format!("Updated; resolve the conflicts: {}", conflicts.join(", "))
                });
                again(app);
            });
        }
        (_, "ds-test-new") => {
            let d = test_draft();
            if s(&d, "name").trim().is_empty() || s(&d, "actionId").is_empty() {
                return app.summary("Enter the tested item and choose its test Action.");
            }
            let body = json!({ "kind": d["kind"], "name": d["name"], "actionId": d["actionId"], "workspaceId": x["workspace"] });
            super::vulnerabilities::call(app, "PUT", "/api/ci-tests".into(), Some(body), |app, _| {
                DRAFT.with(|d| d.borrow_mut().2["name"] = json!(""));
                again(app);
            });
        }
        // Removing a test is permanent: the browser does it.
        ("ds-tests", "cell-button") if row >= 0 && (row as usize) < tests.len() => app.open_browser(DELIVERY.web),
        (_, "toggle") => change(app, sid, row, Change::Tick),
        _ => {}
    }
}

thread_local! {
    static FORK_PARENT: RefCell<String> = const { RefCell::new(String::new()) };
}

enum Change {
    Text(String),
    Tick,
    Pick(usize),
}

fn change(app: &crate::App, sid: &str, row: i32, how: Change) {
    let Some((_, x)) = page_data(app) else { return };
    let r = rules(&x);
    let (mut d, fields, at) = match sid {
        "ds-protect" => (r.clone(), protection_fields(&x), if s(&r, "promotesFrom").is_empty() { 0 } else { 1 }),
        "ds-git" => (r, git_fields(&x), 0),
        "ds-fork" => (json!({ "name": DRAFT.with(|d| d.borrow().1.clone()) }), fork_fields(), 0),
        "ds-test-add" => (test_draft(), test_fields(&x), 0),
        _ => return,
    };
    let Some(i) = (row.max(0) as usize).checked_sub(at) else { return };
    let changed = match how {
        Change::Text(t) => draft::typed(&fields, &mut d, i, &t),
        Change::Tick => draft::ticked(&fields, &mut d, i),
        Change::Pick(p) => draft::picked(&fields, &mut d, i, p),
    };
    if !changed {
        return;
    }
    DRAFT.with(|x| {
        let mut x = x.borrow_mut();
        match sid {
            "ds-fork" => x.1 = s(&d, "name").into_owned(),
            "ds-test-add" => x.2 = d,
            _ => x.0 = d,
        }
    });
    app.render();
}

pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    change(app, sid, id.trim_start_matches("row-").parse().unwrap_or(-1), Change::Pick(i.max(0) as usize));
}

pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    change(app, sid, row, Change::Text(text.to_string()));
}

pub fn demo_form(id: &str) -> Option<Form> {
    (id == "plan").then(|| plan_form(&arr(&demo_data()["/workspaces/w1/git/plan"]["changes"])))
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static DELIVERY: Spec = Spec {
    slug: "delivery",
    crumb: "Automation › Delivery Settings",
    title: "Delivery Settings",
    description: "Where this workspace promotes to, how it is protected, its Git repository, forks and tests.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/ci-tests",
        query: &[("workspace", "{workspace}")],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Setting", 260.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No delivery settings.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/ci-tests"]]),
    }],
    web: "/#Delivery%20settings",
    live: "api:/workspaces",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn settings_save_as_the_web_sends_them() {
        let x = demo_extra();
        let r = rules(&x);
        assert_eq!(s(&r, "_users"), "admin");
        assert_eq!(masked("https://h/api/hooks/git/abc123"), "https://h/api/hooks/git/••••");
        let b = draft::body(&protection_fields(&x), &r).and_then(|b| draft::body(&git_fields(&x), &b)).expect("body");
        assert_eq!(b["promotesTo"], "w2");
        assert_eq!(b["git"]["path"], "automation/media");
        assert_eq!(list(" a, ,b "), vec!["a".to_string(), "b".to_string()]);
        let f = demo_form("plan").expect("plan");
        assert_eq!(f.fields.iter().filter(|x| x.item == 22).count(), 1);
    }
}
