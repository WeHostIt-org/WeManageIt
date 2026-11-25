//! Changes & Promotion (Delivery, administrators), as the web's page:
//! promotions from and to this workspace, with Refresh and Promote Changes,
//! the production notice, and the instances to promote to. Review,
//! approving and rejecting with a comment, closing, refreshing from the
//! source and applying are native, in the web's dialog with its stages,
//! gates, changes (each a line diff) and reviews; so is Promote Changes,
//! which previews what differs in the target and requests the items
//! picked, and adding an instance. Removing an instance removes a
//! credential, so it opens the browser. Its API key is never shown.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use super::draft::{self, field, Kind as DK};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::{legend, muted};
use crate::kube::{act, row, sec, t, Cx};
use crate::TableCell;

thread_local! {
    /// The promotion open in the dialog, and who is signed in.
    static OPEN: RefCell<(String, String)> = const { RefCell::new((String::new(), String::new())) };
    /// Whether the instances panel is open, and the instance being added.
    static REMOTES: RefCell<(bool, Value)> = const { RefCell::new((false, Value::Null)) };
}

const KINDS: [(&str, &str); 7] = [
    ("action", "Action"),
    ("flow", "Flow"),
    ("app", "App"),
    ("route", "HTTP route"),
    ("schedule", "Schedule"),
    ("trigger", "Trigger"),
    ("variable", "Variable"),
];

fn kind_label(k: &str) -> String {
    KINDS.iter().find(|(a, _)| *a == k).map(|(_, b)| b.to_string()).unwrap_or_else(|| k.to_string())
}

/// What the page reads beside the list: the workspace's delivery
/// settings, the other instances, the workspaces, the administrators and
/// who is signed in.
pub async fn extra(client: &wemanageit::Client) -> Value {
    let ws = super::catalog::workspace_id();
    let get = |p: String| async move { client.call("GET", &p, &[], None).await.unwrap_or(Value::Null) };
    json!({
        "delivery": get(format!("/api/workspaces/{}/delivery", crate::search::encode(&ws))).await,
        "remotes": get("/api/remote-instances".into()).await,
        "workspaces": get("/api/workspaces".into()).await,
        "users": get("/api/authentication/users".into()).await,
        "me": s(&get("/api/me".into()).await, "username"),
        "workspace": ws,
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    json!({
        "delivery": d["/workspaces/w1/delivery"],
        "remotes": d["/remote-instances"],
        "workspaces": [{ "id": "w1", "name": "Media" }, { "id": "w2", "name": "Payments" }],
        "users": [{ "id": "u1", "username": "admin", "role": "admin", "status": "active" }],
        "me": "kim",
        "workspace": "w1",
    })
}

/// The web's toLocaleString: "11/24/2026, 5:19:45 PM".
fn when(iso: &str) -> String {
    super::schedules::local(iso, "%-m/%-d/%Y, %-I:%M:%S %p")
}

/// The web's statusTone, as a cell tone (1 good, 2 warning, 3 bad, 4 neutral).
fn tone(status: &str) -> i32 {
    match status {
        "applied" => 1,
        "open" | "partial" | "applying" => 2,
        "failed" => 3,
        _ => 4,
    }
}

/// A cell tone as a Status level (3 good, 1 warning, 2 bad, 4 neutral).
fn level(tone: i32) -> i32 {
    match tone {
        1 => 3,
        2 => 1,
        3 => 2,
        _ => 4,
    }
}

fn ws_name(x: &Value, id: &str) -> String {
    arr(&x["workspaces"]).iter().find(|w| s(w, "id") == id).map(|w| s(w, "name").into_owned()).unwrap_or_else(|| id.to_string())
}

// ---- The page -----------------------------------------------------------------------

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (list, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(PROMOTIONS.title.into());
    let mut bands = vec![];
    if x["delivery"]["protected"].as_bool() == Some(true) {
        bands.push(crate::kube::one(crate::kube::notice("Production · this workspace is protected: its items change by promotion.", 2)));
    }
    if list.is_empty() {
        let mut k = sec("pm-empty", 14, "No Promotions Yet");
        k.note = "Promote changes to send this workspace's items to another workspace or instance.".into();
        bands.push(crate::kube::one(k));
    } else {
        let rows = list
            .iter()
            .map(|v| {
                let mut what = t(format!("{} → {}", s(v, "sourceName"), s(v, "targetName")));
                what.bold = true;
                what.sub = s(v, "message").as_ref().into();
                let items = arr(&v["items"]).iter().map(|i| s(i, "name").into_owned()).collect::<Vec<_>>().join(", ");
                let mut by = t(s(v, "createdBy").into_owned());
                by.sub = when(&s(v, "createdAt")).into();
                let mut review = t("");
                review.button = "Review".into();
                row(vec![what, t(items), t(s(v, "status").into_owned()).tone(tone(&s(v, "status"))), by, review])
            })
            .collect();
        bands.push(crate::kube::one(crate::kube::table(
            sec("pm-list", 0, ""),
            &["Promotion", "Items", "Status", "Requested", ""],
            &[0.26, 0.2, 0.095, 0.17, 0.1],
            rows,
        )));
    }
    bands.push(remotes_band(&x));
    let head = vec![
        crate::ActionItem { id: "pm-refresh".into(), label: "Refresh".into(), primary: false, needs_row: false, danger: false },
        crate::ActionItem { id: "pm-new".into(), label: "Promote Changes".into(), primary: true, needs_row: false, danger: false },
    ];
    crate::panels::show(st, "promotions", PROMOTIONS.description, head, bands);
}

fn remote_fields() -> Vec<draft::Field> {
    vec![
        field("/name", "Name", DK::Text),
        field("/url", "Address", DK::Text).placeholder("https://wmi.example.org"),
        field("/token", "API key there", DK::Secret).hint("An administrator's key; it must bypass the target's protection."),
        field("/requireApprovals", "Approvals needed here", DK::Number),
        field("/requireCi", "Require passing tests", DK::Check),
    ]
}

fn remote_draft() -> Value {
    let d = REMOTES.with(|r| r.borrow().1.clone());
    if d.is_object() {
        d
    } else {
        json!({ "name": "", "url": "", "token": "", "requireApprovals": 1, "requireCi": false })
    }
}

/// "Other Instances to Promote to (n)", as the web's details panel: shut,
/// its summary; open, the instances with Remove, then the form to add one.
fn remotes_band(x: &Value) -> crate::KBand {
    let all = arr(&x["remotes"]);
    let open = REMOTES.with(|r| r.borrow().0);
    let mut head = sec("pm-remotes", 33, &format!("Other Instances to Promote to ({})", all.len()));
    head.boxed = open;
    if !open {
        return crate::kube::one(head);
    }
    let mut parts = vec![head];
    if !all.is_empty() {
        let rows = all
            .iter()
            .map(|r| {
                let mut name = t(s(r, "name").into_owned());
                name.bold = true;
                let mut needs = format!("{} · {} approval(s)", s(r, "url"), r["requireApprovals"].as_i64().unwrap_or(0));
                if r["requireCi"].as_bool() == Some(true) {
                    needs.push_str(" · passing tests");
                }
                name.sub = needs.into();
                let mut remove = t("");
                remove.button = "Remove".into();
                row(vec![name, remove])
            })
            .collect();
        let mut k = crate::kube::table(sec("pm-remote-list", 0, ""), &["Instance", ""], &[0.85, 0.15], rows);
        k.boxed = false;
        parts.push(k);
    }
    let d = remote_draft();
    let mut rows = vec![legend("Add a Remote Instance", ""), muted("Promotions to it apply there with the key below, after the approvals and tests set here.")];
    let (rs, ws, _) = draft::rows_per(&remote_fields(), &d, 2);
    let mut widths: Vec<f32> = vec![0.0, -2.0, 1.0, -2.0];
    widths.extend(ws.iter().map(|w| if *w >= 0.0 { w + 2.0 } else { *w }));
    rows.extend(rs);
    let mut k = sec("pm-remote-add", 7, "");
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 2;
    k.buttons = super::model(vec![act("pm-remote-save", "Add Instance", true)]);
    k.foot = true;
    parts.push(k);
    crate::kube::joined(parts)
}

fn add_remote(app: &crate::App) {
    let d = remote_draft();
    let body = match draft::body(&remote_fields(), &d) {
        Ok(b) => b,
        Err(e) => return app.summary(e),
    };
    if s(&body, "name").trim().is_empty() || s(&body, "url").trim().is_empty() || s(&body, "token").is_empty() {
        return app.summary("Enter the name, the address and the API key.");
    }
    let body = json!({ "name": body["name"], "url": body["url"], "token": body["token"], "ca": "", "requireApprovals": body["requireApprovals"].as_i64().unwrap_or(1), "requireCi": body["requireCi"].as_bool() == Some(true) });
    super::vulnerabilities::call(app, "POST", "/api/remote-instances".into(), Some(body), |app, _| {
        REMOTES.with(|r| r.borrow_mut().1 = Value::Null);
        again(app);
    });
}

// ---- Review ---------------------------------------------------------------------------

/// The diff's lines and their kinds, as Versions'.
fn diff_field(c: &Value, tests: &[Value]) -> F {
    let mut f = F::new("", &kind_label(&s(c, "kind")), FK::Note).hint(&s(c, "name"));
    f.item = 22;
    f.tag = s(c, "op").into_owned();
    let test = tests.iter().find(|x| s(x, "kind") == s(c, "kind") && s(x, "name") == s(c, "name"));
    let mut about: Vec<String> = arr(&c["notes"]).iter().map(|n| n.as_str().unwrap_or("").to_string()).collect();
    if let Some(t) = test {
        let state = s(t, "state");
        if state != "none" {
            let tn = match state.as_ref() {
                "passed" => 1,
                "failed" => 3,
                _ => 2,
            };
            f.chips = vec![(format!("Tests {state}"), level(tn))];
        }
        about.extend(arr(&t["runs"]).iter().map(|r| format!("Test {}: {}", s(r, "action"), s(r, "state"))));
    }
    if !s(c, "error").is_empty() {
        about.push(s(c, "error").into_owned());
    }
    f.about = about.join("\n");
    let (lines, tones) = super::versions::lines(&s(c, "diff"));
    f.notes = lines;
    f.table_tones = tones;
    f
}

/// The web's Stages: requested, reviewed, applied (and no rollback).
fn stages(p: &Value, now: i64) -> F {
    let reviews = arr(&p["reviews"]);
    let names = |ok: bool| reviews.iter().filter(|r| (r["approve"].as_bool() == Some(true)) == ok).map(|r| s(r, "reviewer").into_owned()).collect::<Vec<_>>();
    let (approved, rejected) = (names(true), names(false));
    let status = s(p, "status");
    let gates = arr(&p["gates"]).len();
    let mut rows = vec![vec!["Requested".to_string(), format!("by {}, {}", s(p, "createdBy"), crate::infra::ago(&s(p, "createdAt"), now))]];
    let mut tones = vec![3];
    let blocks = if status == "open" && gates > 0 {
        format!("{gates} thing{} still block{} it", if gates == 1 { "" } else { "s" }, if gates == 1 { "s" } else { "" })
    } else {
        String::new()
    };
    if !rejected.is_empty() {
        rows.push(vec![format!("Rejected by {}", rejected.join(", ")), blocks]);
        tones.push(2);
    } else if !approved.is_empty() {
        rows.push(vec![format!("Approved by {}", approved.join(", ")), blocks]);
        tones.push(3);
    } else {
        rows.push(vec!["No reviews yet".into(), blocks]);
        tones.push(4);
    }
    let (tn, words) = match status.as_ref() {
        "open" => (4, "Not applied: approving does not apply it".to_string()),
        "applying" => (4, "Applying now".into()),
        "applied" => (1, "Applied".into()),
        "partial" => (2, "Partly applied: some items failed, so the target mixes old and new versions".into()),
        "failed" => (3, "Failed: nothing was applied".into()),
        "closed" => (4, "Closed without applying".into()),
        other => (4, other.to_string()),
    };
    rows.push(vec![words, if s(p, "appliedAt").is_empty() { String::new() } else { crate::infra::ago(&s(p, "appliedAt"), now) }]);
    tones.push(level(tn));
    if matches!(status.as_ref(), "applied" | "partial" | "failed") {
        rows.push(vec!["No automatic rollback".into(), format!("Redeploy earlier versions from Versions in {}, or promote them again.", s(p, "targetName"))]);
        tones.push(4);
    }
    let mut f = F::new("", "", FK::Note);
    f.item = 21;
    f.table = rows;
    f.table_tones = tones;
    f
}

/// A promotion, as the web's dialog.
fn review_form(p: &Value, me: &str) -> Form {
    let now = super::now();
    let status = s(p, "status");
    let open = status == "open";
    let mut fields = vec![];
    let mut by = F::new("", "", FK::Note).hint(&format!(
        "Requested by {} on {}{} · {status}",
        s(p, "createdBy"),
        when(&s(p, "createdAt")),
        if s(p, "message").is_empty() { String::new() } else { format!(" · {}", s(p, "message")) }
    ));
    by.item = 6;
    fields.push(by);
    fields.push(stages(p, now));
    let gates = arr(&p["gates"]);
    if open && !gates.is_empty() {
        let mut g = F::new("", "", FK::Note)
            .hint(&format!("Before it can apply:\n{}", gates.iter().map(|g| format!("  •  {}", g.as_str().unwrap_or(""))).collect::<Vec<_>>().join("\n")));
        g.item = 15;
        fields.push(g);
    }
    let tests = arr(&p["tests"]);
    let changes = arr(if open { &p["changes"] } else { &p["result"] });
    fields.extend(changes.iter().map(|c| diff_field(c, &tests)));
    let reviews = arr(&p["reviews"]);
    if !reviews.is_empty() {
        let mut h = F::new("", "Reviews", FK::Note);
        h.item = 2;
        fields.push(h);
        let mut r = F::new("", "", FK::Note);
        r.item = 21;
        r.across = true;
        r.table = reviews
            .iter()
            .map(|v| {
                let words = if s(v, "comment").is_empty() { s(v, "reviewer").into_owned() } else { format!("{}: {}", s(v, "reviewer"), s(v, "comment")) };
                vec![if v["approve"].as_bool() == Some(true) { "approved" } else { "rejected" }.to_string(), words, when(&s(v, "at"))]
            })
            .collect();
        r.table_tones = reviews.iter().map(|v| if v["approve"].as_bool() == Some(true) { 3 } else { 2 }).collect();
        fields.push(r);
    }
    if open && s(p, "createdBy") != me {
        fields.push(F::text("_comment", "").placeholder("Comment"));
        let mut b = F::new("", "", FK::Note);
        b.button = "Approve".into();
        b.button2 = "Reject".into();
        fields.push(b);
    }
    if open {
        let mut n = F::new("", "", FK::Note).hint("Bypass users of the target may apply before approvals and tests; a changed target always needs a refresh.");
        n.item = 6;
        fields.push(n);
    }
    let mut f = Form::new(
        "pm-review",
        &format!("{} → {}", s(p, "sourceName"), s(p, "targetName")),
        "POST",
        format!("/api/promotions/{}/apply", crate::search::encode(&s(p, "id"))),
        fields,
    );
    f.wide = true;
    f.cancel = String::new();
    f.data = p.clone();
    if open {
        f.submit = format!("Apply to {}", s(p, "targetName"));
        f.buttons_mid = vec![("pm-close", "Close Without Applying".into(), ""), ("pm-source", "Refresh From the Source".into(), "")];
        f.ready = |f| arr(&f.data["drift"]).is_empty();
        f.local = Some(|app, _| step(app, "apply", json!({})));
    } else {
        f.submit = String::new();
    }
    f.act = Some(review_press);
    f
}

/// Sends one of the dialog's steps, then shows the promotion as it is now.
fn step(app: &crate::App, what: &str, body: Value) {
    let id = OPEN.with(|o| o.borrow().0.clone());
    super::vulnerabilities::call(app, "POST", format!("/api/promotions/{}/{what}", crate::search::encode(&id)), Some(body), |app, v| {
        let me = OPEN.with(|o| o.borrow().1.clone());
        app.open_form(review_form(v, &me));
        again(app);
    });
}

/// A change opens or shuts; Approve and Reject send the review.
fn review_press(app: &crate::App, i: usize, b: usize) {
    let (item, comment) = {
        let slot = app.form.borrow();
        let Some(f) = slot.as_ref() else { return };
        (f.fields.get(i).map_or(0, |x| x.item), f.get("_comment").map(|x| x.value.trim().to_string()).unwrap_or_default())
    };
    if item == 22 {
        toggle(app, i);
        return;
    }
    step(app, "review", json!({ "approve": b == 0, "comment": comment }));
}

fn toggle(app: &crate::App, i: usize) {
    if let Some(f) = app.form.borrow_mut().as_mut().and_then(|f| f.fields.get_mut(i)) {
        f.on = !f.on;
    }
    app.form_paint(true);
}

fn open_review(app: &crate::App, id: &str, me: &str) {
    OPEN.with(|o| *o.borrow_mut() = (id.to_string(), me.to_string()));
    super::vulnerabilities::call(app, "GET", format!("/api/promotions/{}", crate::search::encode(id)), None, |app, v| {
        let me = OPEN.with(|o| o.borrow().1.clone());
        app.open_form(review_form(v, &me));
    });
}

/// The dialog's Close Without Applying and Refresh From the Source.
pub fn form_button(app: &crate::App, id: &str) -> bool {
    match id {
        "pm-close" => step(app, "close", json!({})),
        "pm-source" => step(app, "refresh", json!({})),
        _ => return false,
    }
    true
}

// ---- Promote Changes ------------------------------------------------------------------

/// The fields before the preview: From, To, Workspace there, Run as, Message.
const HEAD: usize = 5;

fn promote_form(x: &Value, preview: Option<&Value>) -> Form {
    let source = s(x, "workspace").into_owned();
    let from = F::text("_from", "From").value(&ws_name(x, &source)).half();
    let mut targets = vec![(String::new(), "Choose the target".to_string())];
    targets.extend(arr(&x["workspaces"]).iter().filter(|w| s(w, "id") != source).map(|w| (s(w, "id").into_owned(), s(w, "name").into_owned())));
    targets.extend(arr(&x["remotes"]).iter().map(|r| (format!("remote:{}", s(r, "id")), s(r, "name").into_owned())));
    let mut to = F::new("_to", "To", FK::Select(targets)).half().hint("A workspace paired as this one's production is chosen for you.");
    to.choose(&s(&x["delivery"], "promotesTo"));
    let there = F::new("_there", "Workspace there", FK::Select(vec![(String::new(), "Choose".into())])).half();
    let mut admins = vec![(String::new(), "Whoever applies it".to_string())];
    admins.extend(
        arr(&x["users"])
            .iter()
            .filter(|u| s(u, "role") == "admin" && s(u, "status") == "active")
            .map(|u| (s(u, "id").into_owned(), s(u, "username").into_owned())),
    );
    let run_as = F::new("_runAs", "Run as", FK::Select(admins)).half().hint("Promoted routes, Schedules and triggers run as this administrator in the target.");
    let note = F::text("_message", "Message").placeholder("What this release does").half();
    let mut fields = vec![from, to, there, run_as, note];
    fields[0].disabled = true;
    let mut f = Form::new("pm-new", "Promote Changes", "POST", "/api/promotions", fields);
    f.wide = true;
    f.submit = "Request Promotion".into();
    f.data = json!({ "source": source, "key": "" });
    if let Some(p) = preview {
        f.data["key"] = json!(key(&f));
        shown_preview(&mut f, p);
    }
    f.adjust = |f| {
        let remote = f.get("_to").is_some_and(|x| x.choice().starts_with("remote:"));
        if let Some(x) = f.field("_there") {
            x.hidden = !remote;
        }
        if let Some(x) = f.field("_runAs") {
            x.hidden = remote;
        }
        let picked: Vec<bool> = f.get("_items").map(|x| x.picked.clone()).unwrap_or_default();
        for (i, c) in f.fields.iter_mut().filter(|x| x.item == 22).enumerate() {
            c.hidden = !picked.get(i).copied().unwrap_or(false);
        }
    };
    f.press = |f, i, _| {
        if let Some(x) = f.fields.get_mut(i).filter(|x| x.item == 22) {
            x.on = !x.on;
        }
    };
    f.ready = |f| f.get("_items").is_some_and(|x| x.picked.iter().any(|p| *p));
    f.watch = Some(preview_watch);
    f.local = Some(|app, _| {
        let body = {
            let slot = app.form.borrow();
            let Some(f) = slot.as_ref() else { return };
            input(f, true)
        };
        super::vulnerabilities::call(app, "POST", "/api/promotions".into(), Some(body), |app, v| {
            let me = OPEN.with(|o| o.borrow().1.clone());
            OPEN.with(|o| o.borrow_mut().0 = s(v, "id").into_owned());
            app.open_form(review_form(v, &me));
            again(app);
        });
    });
    (f.adjust)(&mut f);
    f
}

/// What the preview and the request send: the target, the items picked
/// (none for the preview), the message and who it runs as.
fn input(f: &Form, items: bool) -> Value {
    let to = f.get("_to").map(|x| x.choice().to_string()).unwrap_or_default();
    let remote = to.strip_prefix("remote:").unwrap_or("").to_string();
    let picked: Vec<Value> = if items {
        let all = arr(&f.data["preview"]["changes"]);
        let on = f.get("_items").map(|x| x.picked.clone()).unwrap_or_default();
        all.iter().zip(on).filter(|(_, on)| *on).map(|(c, _)| json!({ "kind": c["kind"], "name": c["name"] })).collect()
    } else {
        vec![]
    };
    json!({
        "sourceId": f.data["source"],
        "targetId": if remote.is_empty() { to.clone() } else { String::new() },
        "remoteId": remote,
        "remoteWorkspace": if remote.is_empty() { String::new() } else { f.get("_there").map(|x| x.choice().to_string()).unwrap_or_default() },
        "items": picked,
        "message": f.get("_message").map(|x| x.value.trim().to_string()).unwrap_or_default(),
        "runAs": if remote.is_empty() { f.get("_runAs").map(|x| x.choice().to_string()).unwrap_or_default() } else { String::new() },
    })
}

fn key(f: &Form) -> String {
    format!("{}|{}", f.get("_to").map(|x| x.choice()).unwrap_or(""), f.get("_there").map(|x| x.choice()).unwrap_or(""))
}

/// The items that differ, under the head fields: a tick each (all ticked),
/// then each picked change with its diff.
fn shown_preview(f: &mut Form, p: &Value) {
    f.fields.truncate(HEAD);
    f.data["preview"] = p.clone();
    let changes = arr(&p["changes"]);
    if changes.is_empty() {
        let mut e = F::new("", "", FK::Note).hint("Nothing to promote: the target already has what this workspace has.");
        e.item = 15;
        f.fields.push(e);
        return;
    }
    let mut h = F::new("", "Items That Differ", FK::Note);
    h.item = 2;
    let mut n = F::new("", "", FK::Note).hint("What they need (the Actions a Flow runs, what a route starts) comes with them.");
    n.item = 6;
    let options =
        changes.iter().map(|c| (format!("{}/{}", s(c, "kind"), s(c, "name")), format!("{} {}", kind_label(&s(c, "kind")), s(c, "name")))).collect::<Vec<_>>();
    let mut items = F::new("_items", "", FK::Checks(options));
    items.picked = vec![true; changes.len()];
    items.chips = changes.iter().map(|c| (s(c, "op").into_owned(), if s(c, "op") == "create" { 1 } else { 2 })).collect();
    f.fields.extend([h, n, items]);
    let tests = arr(&p["tests"]);
    f.fields.extend(changes.iter().map(|c| diff_field(c, &tests)));
}

/// Reads the preview when the target changes; an instance's workspaces
/// first, when the target is another instance.
fn preview_watch(app: &crate::App) {
    let (to, there, body, k) = {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        let k = key(f);
        if k == s(&f.data, "key") {
            return;
        }
        f.data["key"] = json!(k);
        let to = f.get("_to").map(|x| x.choice().to_string()).unwrap_or_default();
        let there = f.get("_there").map(|x| x.choice().to_string()).unwrap_or_default();
        (to, there, input(f, false), k)
    };
    let Some(client) = app.client() else { return };
    let remote = to.strip_prefix("remote:").map(str::to_string);
    app.rt.spawn(async move {
        // An instance: its workspaces to choose from, then the preview once one is chosen.
        let spaces = match &remote {
            Some(r) => Some(client.call("GET", &format!("/api/remote-instances/{}/workspaces", crate::search::encode(r)), &[], None).await),
            None => None,
        };
        let ready = !to.is_empty() && (remote.is_none() || !there.is_empty());
        let r = if ready { Some(client.call("POST", "/api/promotions/preview", &[], Some(body)).await) } else { None };
        crate::on_ui(move |app, _| {
            if let Some(f) = app.form.borrow_mut().as_mut() {
                if s(&f.data, "key") != k {
                    return;
                }
                if let Some(Ok(list)) = &spaces {
                    if let Some(x) = f.field("_there") {
                        let mut o = vec![(String::new(), "Choose".to_string())];
                        o.extend(arr(list).iter().map(|w| (s(w, "id").into_owned(), s(w, "name").into_owned())));
                        x.kind = FK::Select(o);
                        x.choose(&there);
                    }
                }
                match r {
                    Some(Ok(p)) => {
                        shown_preview(f, &p);
                        f.error = String::new();
                    }
                    Some(Err(e)) => f.error = crate::pages::explain(&e),
                    None => {
                        f.fields.truncate(HEAD);
                    }
                }
                if let Some(Err(e)) = spaces {
                    f.error = crate::pages::explain(&e);
                }
                (f.adjust)(f);
            }
            app.form_paint(true);
        });
    });
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    match id {
        "pm-refresh" => again(app),
        "pm-new" => {
            if let Some((_, x)) = page_data(app) {
                OPEN.with(|o| o.borrow_mut().1 = s(&x, "me").into_owned());
                app.open_form(promote_form(&x, None));
                // The paired target is chosen: preview it now.
                preview_watch(app);
            }
        }
        _ => return false,
    }
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((list, x)) = page_data(app) else { return };
    match (sid, id) {
        ("pm-list", "cell-button") => {
            if let Some(p) = list.get(row.max(0) as usize) {
                open_review(app, &s(p, "id"), &s(&x, "me"));
            }
        }
        ("pm-remotes", "toggle-open") => {
            REMOTES.with(|r| r.borrow_mut().0 ^= true);
            app.render();
        }
        // Removing an instance removes its stored key: the browser does it.
        ("pm-remote-list", "cell-button") => app.open_browser(PROMOTIONS.web),
        (_, "pm-remote-save") => add_remote(app),
        ("pm-remote-add", "toggle") => change(app, row, None, None),
        _ => {}
    }
}

/// A change to the instance being added (rows after its two head rows).
fn change(app: &crate::App, row: i32, text: Option<&str>, pick: Option<usize>) {
    let Some(r) = (row.max(0) as usize).checked_sub(2) else { return };
    let fields = remote_fields();
    let mut d = remote_draft();
    let changed = match (text, pick) {
        (Some(t), _) => draft::typed(&fields, &mut d, r, t),
        (_, Some(i)) => draft::picked(&fields, &mut d, r, i),
        _ => draft::ticked(&fields, &mut d, r),
    };
    if changed {
        REMOTES.with(|x| x.borrow_mut().1 = d);
        app.render();
    }
}

pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    if sid == "pm-remote-add" {
        change(app, row, Some(text), None);
    }
}

pub fn demo_form(id: &str) -> Option<Form> {
    let d = demo_data();
    let x = demo_extra();
    match id {
        "review" => Some(review_form(&d["/promotions/pm1"], "kim")),
        "new" => Some(promote_form(&x, Some(&d["/promotions/preview"]))),
        _ => None,
    }
}

/// The demo with the instances panel open (`promotions+remotes`).
pub fn demo_view(open: bool) {
    REMOTES.with(|r| *r.borrow_mut() = (open, Value::Null));
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static PROMOTIONS: Spec = Spec {
    slug: "promotions",
    crumb: "Automation › Changes & Promotion",
    title: "Changes & Promotion",
    description: "Promote reviewed, tested items from development to production, here or on another instance.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/promotions",
        query: &[("workspace", "{workspace}")],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Promotion", 340.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No promotions in this workspace.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/promotions"]]),
    }],
    web: "/#Changes%20%26%20promotion",
    live: "api:/promotions",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reviews_and_requests_read_as_the_web() {
        let f = demo_form("review").expect("review");
        assert_eq!(f.title, "Media → Payments");
        assert_eq!(f.submit, "Apply to Payments");
        assert!(f.fields.iter().any(|x| x.item == 15 && x.hint.contains("1 more approval")));
        assert_eq!(f.fields.iter().filter(|x| x.item == 22).count(), 2);
        assert!(f.get("_comment").is_some(), "kim did not request it, so may review it");
        let n = demo_form("new").expect("new");
        assert_eq!(n.get("_to").map(|x| x.choice()), Some("w2"));
        let body = input(&n, true);
        assert_eq!(body["targetId"], "w2");
        assert_eq!(body["items"].as_array().map(Vec::len), Some(2));
        assert_eq!(body["remoteId"], "");
        assert!((n.ready)(&n));
        assert_eq!(tone("partial"), 2);
    }
}
