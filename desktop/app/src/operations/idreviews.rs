//! Identity & Access › Access Reviews, as the web's: the reviews, Start a
//! Review in the page, and a review's accounts with Retain and Revoke and
//! Close and Apply, which asks first.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s};
use super::draft::{self, field, note, Field, Kind};
use crate::forms::Form;
use crate::kube::{act, one, row, sec, t, table, Cx};

#[derive(Clone, Default)]
struct State {
    /// The review open, by id.
    open: String,
    /// Start a Review as typed (Null: blank).
    draft: Value,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
}

fn state() -> State {
    STATE.with(|x| x.borrow().clone())
}

fn edit(f: impl FnOnce(&mut State)) {
    STATE.with(|x| f(&mut x.borrow_mut()));
}

fn draft_now() -> Value {
    let d = state().draft;
    if d.is_object() {
        d
    } else {
        json!({"name": "", "role": "", "workspace": "", "providerId": "", "dueDays": 14, "repeatDays": 90})
    }
}

pub async fn extra(client: &wemanageit::Client, out: &mut Value) {
    let get = |p: String| async move { client.call("GET", &p, &[], None).await.unwrap_or(Value::Null) };
    let open = state().open;
    if open.is_empty() {
        out["reviews"] = get("/api/authentication/reviews".into()).await;
        // Workspaces are optional context; a standalone app has none.
        if crate::nav::serves_module("workspaces") {
            out["workspaces"] = get("/api/workspaces".into()).await;
        }
    } else {
        out["review"] = get(wemanageit::path("/api/authentication/reviews/{id}", &[("id", &open)])).await;
    }
    out["me"] = json!(s(&get("/api/me".into()).await, "username"));
}

fn fields(extra: &Value) -> Vec<Field> {
    let mut f = vec![
        field("/name", "Name", Kind::Text).placeholder("Quarterly operator review"),
        field(
            "/role",
            "Accounts with role",
            Kind::Select(vec![
                (String::new(), "Any role".into()),
                ("viewer".into(), "viewer".into()),
                ("operator".into(), "operator".into()),
                ("admin".into(), "admin".into()),
            ]),
        ),
    ];
    let ws = list(extra, "workspaces");
    if !ws.is_empty() {
        let mut o = vec![(String::new(), "Any workspace".to_string())];
        o.extend(ws.iter().map(|w| (s(w, "id").into_owned(), s(w, "name").into_owned())));
        f.push(field("/workspace", "Members of", Kind::Select(o)));
    }
    let mut p = vec![(String::new(), "Any provider".to_string())];
    p.extend(list(extra, "providers").iter().map(|x| (s(x, "id").into_owned(), s(x, "name").into_owned())));
    f.push(field("/providerId", "Signing in with", Kind::Select(p)));
    f.push(field("/dueDays", "Due in (days)", Kind::Number));
    f.push(field("/repeatDays", "Repeat every (days)", Kind::Number).hint("0 for a one-off review."));
    f.push(note("Each account is reviewed by its owner, or by you when it has none. Nobody reviews their own access."));
    f
}

fn ago(x: &str) -> String {
    crate::infra::ago(x, super::now())
}

/// What the account had at the start (the web's snapshotWords).
pub(crate) fn snapshot_words(x: &Value) -> String {
    let mut parts = vec![if s(x, "role").is_empty() { "unknown role".to_string() } else { s(x, "role").into_owned() }];
    let src = s(x, "roleSource");
    if src.starts_with("provider:") {
        parts.push("from role mappings".into());
    } else if src == "manual" {
        parts.push("set by hand".into());
    }
    parts.push(if x["mfa"].as_bool() == Some(true) { "second factor set".into() } else { "no second factor".into() });
    parts.join(" · ")
}

pub fn bands(extra: &Value) -> Vec<crate::KBand> {
    if !state().open.is_empty() {
        return detail(extra);
    }
    let all = list(extra, "reviews");
    let now = super::now();
    let rows = all
        .iter()
        .map(|r| {
            let mut name = t(s(r, "name").into_owned());
            name.link = true;
            let mut by = format!("{}, {}", s(r, "createdBy"), ago(&s(r, "createdAt")));
            if n(r, "repeatDays") > 0 {
                by += &format!(" · every {} days", n(r, "repeatDays"));
            }
            name.sub = by.into();
            let mut progress = t(format!("{} of {} decided", n(r, "decided"), n(r, "total")));
            if n(r, "revoked") > 0 {
                progress.sub = format!("{} to revoke", n(r, "revoked")).into();
            }
            let state = if !s(r, "closedAt").is_empty() {
                t(format!("Closed by {}", s(r, "closedBy"))).tone(4)
            } else if super::secs(&s(r, "dueAt")).unwrap_or(0) < now {
                t("Overdue").tone(2)
            } else {
                t(format!("Open · due {}", ago(&s(r, "dueAt")))).tone(1)
            };
            row(vec![name, progress, state])
        })
        .collect();
    let mut k = if all.is_empty() {
        let mut k = sec("idrev-list", 2, "Reviews");
        k.rows = super::model(vec![crate::kube::tabs::muted("No reviews yet.")]);
        k
    } else {
        table(sec("idrev-list", 0, "Reviews"), &["Review", "Progress", "State"], &[0.42, 0.28, 0.3], rows)
    };
    k.meta = format!("{} open", all.iter().filter(|r| s(r, "closedAt").is_empty()).count()).into();
    let d = draft_now();
    let (rows, widths, _) = draft::rows(&fields(extra), &d);
    let mut f = sec("idrev-new", 7, "Start a Review");
    f.rows = super::model(rows);
    f.widths = super::model(widths);
    f.cols = 3;
    let mut b = act("idrev-start", "Start Review", true);
    b.lead = "M9 5H7a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V7a2 2 0 0 0-2-2h-2 M9 3h6v4H9z M9 14l2 2 4-4".into();
    f.buttons = super::model(vec![b]);
    f.foot = true;
    vec![one(k), one(f)]
}

fn detail(extra: &Value) -> Vec<crate::KBand> {
    let r = &extra["review"];
    let me = s(extra, "me").into_owned();
    let closed = !s(r, "closedAt").is_empty();
    let rows = list(r, "items")
        .iter()
        .map(|i| {
            let mut at = t(snapshot_words(&i["snapshot"]));
            let seen = s(&i["snapshot"], "lastSeen");
            at.sub = if seen.is_empty() { "never seen".into() } else { format!("last seen {}", ago(&seen)).into() };
            let dec = s(i, "decision").into_owned();
            let mut d = match dec.as_str() {
                "retain" => t("Retain").tone(1),
                "revoke" => t(if s(i, "appliedAt").is_empty() { "Revoke" } else { "Revoked" }).tone(2),
                _ => t("Not decided").tone(4),
            };
            if !s(i, "decidedBy").is_empty() {
                d.sub = format!("{}{}", s(i, "decidedBy"), if s(i, "note").is_empty() { String::new() } else { format!(" · {}", s(i, "note")) }).into();
            }
            let mut b = t("");
            if !closed && s(i, "username") != me.as_str() {
                b.button = if dec == "retain" { "✓ Retain".into() } else { "Retain".into() };
                b.button2 = if dec == "revoke" { "✓ Revoke".into() } else { "Revoke".into() };
                b.plain2 = true;
            }
            row(vec![
                t(s(i, "username").into_owned()).bold(),
                at,
                t(if s(i, "reviewer").is_empty() { "Unassigned".into() } else { s(i, "reviewer").into_owned() }),
                d,
                b,
            ])
        })
        .collect();
    let mut k = table(sec("idrev-items", 0, &s(r, "name")), &["Account", "At the start", "Reviewer", "Decision", ""], &[0.16, 0.3, 0.14, 0.18, 0.22], rows);
    k.meta = format!("{} of {} decided", n(r, "decided"), n(r, "total")).into();
    let mut acts = vec![act("idrev-back", "All Reviews", false)];
    if !closed {
        acts.push(act("idrev-close", "Close and Apply", true));
    }
    k.actions = super::model(acts);
    vec![one(k)]
}

/// Close “name”? Revoked accounts are suspended; the next round starts.
pub fn close_form(r: &Value) -> Form {
    let undecided = list(r, "items").iter().filter(|i| s(i, "decision").is_empty()).count();
    let revoked = n(r, "revoked");
    let mut words = format!("{revoked} {} suspended now", if revoked == 1 { "account is" } else { "accounts are" });
    if undecided > 0 {
        words += &format!("; {undecided} undecided {} their access", if undecided == 1 { "account keeps" } else { "accounts keep" });
    }
    words += ".";
    if n(r, "repeatDays") > 0 {
        words += &format!(" The next round starts and is due in {} days.", n(r, "repeatDays"));
    }
    let mut f = Form::new(
        "idrev-close",
        &format!("Close “{}”?", s(r, "name")),
        "POST",
        format!("{}/close", wemanageit::path("/api/authentication/reviews/{id}", &[("id", &s(r, "id"))])),
        vec![],
    );
    f.intro = words;
    f.submit = "Close and Apply".into();
    f.answer = Some(|v| {
        let who: Vec<&str> = list(v, "suspended").iter().filter_map(Value::as_str).collect();
        Ok(if who.is_empty() { "Closed. Nobody was suspended.".into() } else { format!("Closed. Suspended {}.", who.join(", ")) })
    });
    f.saved = Some(|app| app.ops_tab(7));
    f
}

fn data(app: &crate::App) -> Option<Value> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(p.chart.clone().unwrap_or(Value::Null)) } else { None }).flatten()
}

fn start(app: &crate::App) {
    let d = draft_now();
    if s(&d, "name").trim().is_empty() {
        app.summary("Give the review a name.");
        return;
    }
    let num = |k: &str| d[k].as_i64().or_else(|| d[k].as_str().and_then(|x| x.trim().parse().ok())).unwrap_or(0);
    let body = json!({"name": s(&d, "name").trim(), "role": d["role"], "workspace": d["workspace"], "providerId": d["providerId"],
        "dueDays": num("dueDays"), "repeatDays": num("repeatDays")});
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("POST", "/api/authentication/reviews", &[], Some(body)).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => {
                edit(|st| {
                    st.draft["name"] = json!("");
                    st.open = s(&v, "id").into_owned();
                });
                app.summary(format!("Review started for {} accounts. Owners see their part under Account & security.", n(&v, "accounts")));
                app.ops_tab(7);
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

fn decide(app: &crate::App, r: &Value, i: &Value, decision: &str) {
    let path = format!("{}/items/{}", wemanageit::path("/api/authentication/reviews/{id}", &[("id", &s(r, "id"))]), crate::search::encode(&s(i, "userId")));
    app.request("PUT", path, Some(json!({"decision": decision, "note": ""})), "");
}

enum Change {
    Text(String),
    Pick(usize),
}

fn change(app: &crate::App, row: i32, how: Change) {
    let Some(extra) = data(app) else { return };
    let f = fields(&extra);
    let mut d = draft_now();
    let r = row.max(0) as usize;
    let changed = match how {
        Change::Text(x) => draft::typed(&f, &mut d, r, &x),
        Change::Pick(i) => draft::picked(&f, &mut d, r, i),
    };
    if changed {
        edit(|st| st.draft = d);
        app.render();
    }
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32) -> bool {
    if !sid.starts_with("idrev") && !id.starts_with("idrev") {
        return false;
    }
    let Some(extra) = data(app) else { return true };
    let i = row.max(0) as usize;
    match (sid, id) {
        (_, "idrev-start") => start(app),
        (_, "idrev-back") => {
            edit(|st| st.open.clear());
            app.ops_tab(7);
        }
        (_, "idrev-close") => app.open_form(close_form(&extra["review"])),
        ("idrev-list", "link") => {
            if let Some(r) = list(&extra, "reviews").get(i) {
                let id = s(r, "id").into_owned();
                edit(|st| st.open = id);
                app.ops_tab(7);
            }
        }
        ("idrev-items", "cell-button") | ("idrev-items", "cell-button2") => {
            let r = &extra["review"];
            if let Some(item) = list(r, "items").get(i) {
                decide(app, r, item, if id == "cell-button" { "retain" } else { "revoke" });
            }
        }
        _ => {}
    }
    true
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) -> bool {
    if sid != "idrev-new" {
        return false;
    }
    change(app, id.trim_start_matches("row-").parse().unwrap_or(-1), Change::Pick(i.max(0) as usize));
    true
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) -> bool {
    if sid != "idrev-new" {
        return false;
    }
    change(app, row, Change::Text(text.to_string()));
    true
}

pub fn demo_extra(out: &mut Value) {
    out["reviews"] = json!([
        {"id": "r1", "name": "Quarterly operator review", "createdBy": "kim", "createdAt": "2026-11-10T10:00:00Z", "dueAt": "2026-12-01T10:00:00Z",
         "repeatDays": 90, "closedAt": null, "closedBy": "", "total": 6, "decided": 4, "revoked": 1},
        {"id": "r2", "name": "Contractors", "createdBy": "kyle", "createdAt": "2026-10-01T10:00:00Z", "dueAt": "2026-10-15T10:00:00Z",
         "repeatDays": 0, "closedAt": null, "closedBy": "", "total": 2, "decided": 0, "revoked": 0},
        {"id": "r3", "name": "Summer review", "createdBy": "kim", "createdAt": "2026-07-01T10:00:00Z", "dueAt": "2026-07-15T10:00:00Z",
         "repeatDays": 0, "closedAt": "2026-07-14T10:00:00Z", "closedBy": "kim", "total": 5, "decided": 5, "revoked": 2}
    ]);
    out["review"] = json!({"id": "r1", "name": "Quarterly operator review", "total": 3, "decided": 2, "revoked": 1, "repeatDays": 90, "closedAt": null,
    "items": [
        {"userId": "u2", "username": "kyle", "reviewer": "kim", "snapshot": {"role": "operator", "roleSource": "manual", "lastSeen": "2026-11-22T10:00:00Z", "mfa": true}, "decision": "retain", "note": "", "decidedBy": "kim", "appliedAt": null},
        {"userId": "u3", "username": "sam", "reviewer": "kim", "snapshot": {"role": "operator", "roleSource": "provider:p1", "lastSeen": "2026-06-01T10:00:00Z", "mfa": false}, "decision": "revoke", "note": "Left the team", "decidedBy": "kim", "appliedAt": null},
        {"userId": "u5", "username": "lee", "reviewer": "", "snapshot": {"role": "operator", "lastSeen": null, "mfa": false}, "decision": "", "note": "", "decidedBy": "", "appliedAt": null}
    ]});
    if out["me"].is_null() {
        out["me"] = json!("kim");
    }
}

/// The demo opens a review (`identity~r:r1`).
pub fn demo_open(id: &str) {
    edit(|st| st.open = id.to_string());
}
