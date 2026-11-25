//! Workspace Settings (Automation workspace), as the web's page: the
//! workspace's details, its members with their roles and invitations, its
//! groups, its error handler, its encryption key and, for
//! administrators, creating workspaces — all native. Removing a member,
//! leaving, revoking an invitation, deleting a group and deleting the
//! workspace take access or data away, so they open the browser.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use super::draft::{self, field, Kind as DK};
use super::wscommon::{can_manage, role, role_header, when};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::muted;
use crate::kube::{act, row, sec, t, Cx};
use crate::TableCell;

/// Lucide's save, user-plus, plus, trash-2 and refresh-cw.
const SAVE: &str = "M15.2 3a2 2 0 0 1 1.4.6l3.8 3.8a2 2 0 0 1 .6 1.4V19a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z M17 21v-7a1 1 0 0 0-1-1H8a1 1 0 0 0-1 1v7 M7 3v4a1 1 0 0 0 1 1h7";
const USER_PLUS: &str = "M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2 M9 3a4 4 0 1 0 0 8a4 4 0 1 0 0-8z M19 8v6 M22 11h-6";
const PLUS: &str = "M5 12h14 M12 5v14";
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2 M10 11v6 M14 11v6";
const REFRESH: &str = "M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8 M21 3v5h-5 M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16 M8 16H3v5";

/// The web's memberRoles.
const ROLES: [(&str, &str); 4] = [("admin", "Workspace admin"), ("developer", "Developer"), ("operator", "Operator"), ("viewer", "Viewer")];
const COLORS: [&str; 9] = ["", "cyan", "magenta", "green", "amber", "blue", "violet", "red", "gray"];

thread_local! {
    /// What is being changed: the details, the invitation, the error
    /// handler (Null: as read) and the new workspace's name.
    static DRAFT: RefCell<(Value, Value, Value, String)> = const { RefCell::new((Value::Null, Value::Null, Value::Null, String::new())) };
    static NOTE: RefCell<String> = const { RefCell::new(String::new()) };
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let e = crate::search::encode(&super::catalog::workspace_id());
    let get = |p: String| async move { client.call("GET", &p, &[], None).await.unwrap_or(Value::Null) };
    json!({
        "workspace": super::wscommon::workspace(client).await,
        "members": get(format!("/api/workspaces/{e}/members")).await,
        "handler": get(format!("/api/workspaces/{e}/error-handler")).await,
        "items": get(format!("/api/workspaces/{e}/items")).await,
        "key": get(format!("/api/workspaces/{e}/encryption-key")).await,
        "me": get("/api/me".into()).await,
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    json!({
        "workspace": super::wscommon::demo_workspace(),
        "members": d["/workspaces/w1/members"],
        "handler": d["/workspaces/w1/error-handler"],
        "items": d["/workspaces/w1/items"],
        "key": d["/workspaces/w1/encryption-key"],
        "me": { "id": "u1", "username": "kim" },
    })
}

fn ago(iso: &str) -> String {
    crate::infra::ago(iso, super::now())
}

fn base(x: &Value) -> String {
    format!("/api/workspaces/{}", crate::search::encode(&s(&x["workspace"], "id")))
}

fn role_label(r: &str) -> String {
    ROLES.iter().find(|(k, _)| *k == r).map(|(_, l)| l.to_string()).unwrap_or_else(|| if role(r).is_empty() { r.to_string() } else { role(r).to_string() })
}

fn across(f: draft::Field) -> draft::Field {
    let mut f = f;
    f.half = false;
    f
}

/// A panel of draft rows: the rows before them, the fields, the rows after.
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

fn words(id: &str, title: &str, rows: Vec<crate::KRow>) -> crate::KSec {
    panel(id, title, rows, &[], &json!({}), vec![])
}

/// A heading without a rule, as the web's h4.
fn heading(text: &str) -> crate::KRow {
    let mut r = row(vec![t(text).tone(1)]);
    r.kind = 4;
    r
}

/// Words with a button at the right edge, as the web's plain-list rows.
fn line(text: String, button: &str, button2: &str, red: bool) -> crate::KRow {
    let mut b = t("");
    b.button = button.into();
    b.button2 = button2.into();
    b.plain2 = true;
    b.red = red;
    let cells = if button.is_empty() { vec![t(text)] } else { vec![t(text), b] };
    let mut r = row(cells);
    r.kind = 27;
    r
}

// ---- Details ---------------------------------------------------------------------------

fn details_fields(manage: bool) -> Vec<draft::Field> {
    let colors =
        COLORS.iter().map(|c| (c.to_string(), if c.is_empty() { "None".to_string() } else { format!("{}{}", c[..1].to_uppercase(), &c[1..]) })).collect();
    vec![
        field("/name", "Workspace name", DK::Text).off(!manage),
        field("/color", "Colour", DK::Select(colors)).off(!manage),
        field("/description", "Description", DK::Text).off(!manage),
        field("/trashDays", "Keep deleted items (days)", DK::Number).hint("Items in the trash are removed for good afterwards.").off(!manage),
    ]
}

fn details(x: &Value) -> Value {
    let d = DRAFT.with(|d| d.borrow().0.clone());
    if d.is_object() {
        return d;
    }
    let w = &x["workspace"];
    json!({ "name": w["name"], "color": s(w, "color"), "description": s(w, "description"), "trashDays": w["trashDays"] })
}

// ---- Members ---------------------------------------------------------------------------

fn invite_fields() -> Vec<draft::Field> {
    vec![
        field("/username", "Invite by user name", DK::Text),
        field("/role", "Invited role", DK::Select(ROLES.iter().map(|(k, l)| (k.to_string(), l.to_string())).collect())),
    ]
}

fn invite(_x: &Value) -> Value {
    let d = DRAFT.with(|d| d.borrow().1.clone());
    if d.is_object() {
        d
    } else {
        json!({ "username": "", "role": "viewer" })
    }
}

fn members_band(x: &Value, manage: bool) -> crate::KBand {
    let me = s(&x["me"], "id").into_owned();
    let members = arr(&x["members"]["members"]);
    let mut parts = vec![words(
        "ws-members-head",
        "Members",
        vec![muted("Administrators have every workspace. Members read its items, folders, runs and trash; workspace admins also manage members, invitations, settings and folders. Only administrators create, edit, run, move or restore items.")],
    )];
    if members.is_empty() {
        parts.push(words("ws-members-none", "", vec![muted("No members yet.")]));
    } else {
        let labels: Vec<slint::SharedString> = ROLES.iter().map(|(_, l)| (*l).into()).collect();
        let rows = members
            .iter()
            .map(|m| {
                let mut r = if manage {
                    let mut c = t(role_label(&s(m, "role"))).tone(10);
                    c.options = super::model(labels.clone());
                    c
                } else {
                    t(role_label(&s(m, "role")))
                };
                r.sub = "".into();
                let mut added = t(when(&s(m, "addedAt")));
                added.sub = format!("by {}", s(m, "addedBy")).into();
                let mut b = t("");
                let mine = !me.is_empty() && s(m, "userId") == me;
                if manage || mine {
                    b.button = if mine { "Leave" } else { "Remove" }.into();
                }
                let mut line = row(vec![t(s(m, "username").into_owned()), r, added, b]);
                line.options = super::model(labels.clone());
                line
            })
            .collect();
        let mut table = crate::kube::table(sec("ws-members", 0, ""), &["User", "Role", "Added", ""], &[0.3, 0.25, 0.3, 0.15], rows);
        table.boxed = true;
        parts.push(table);
    }
    if manage {
        let mut add = panel(
            "ws-invite",
            "",
            vec![],
            &invite_fields(),
            &invite(x),
            vec![muted("Use an existing account's exact user name. They accept the invitation under Automation.")],
        );
        let mut b = act("ws-invite", "Invite", true);
        b.lead = USER_PLUS.into();
        add.buttons = super::model(vec![b]);
        parts.push(add);
        let pending = arr(&x["members"]["invitations"]);
        if !pending.is_empty() {
            let mut rows = vec![heading("Pending Invitations")];
            rows.extend(pending.iter().map(|i| {
                line(
                    format!("{} as {} · expires {}", s(i, "username"), role_label(&s(i, "role")).to_lowercase(), when(&s(i, "expiresAt"))),
                    "Revoke",
                    "",
                    false,
                )
            }));
            parts.push(words("ws-pending", "", rows));
        }
    }
    crate::kube::joined(parts)
}

// ---- Groups ----------------------------------------------------------------------------

fn groups_band(groups: &[Value], manage: bool) -> crate::KBand {
    let mut rows = vec![muted("Approvals in workflows and Flows can be limited to a group's members.")];
    if groups.is_empty() {
        rows.push(muted("No groups yet."));
    }
    for g in groups {
        let who = arr(&g["members"]).iter().map(|m| s(m, "username").into_owned()).collect::<Vec<_>>().join(", ");
        let mut text = format!("{} · {}", s(g, "name"), if who.is_empty() { "no members".to_string() } else { who });
        if !s(g, "description").is_empty() {
            text.push_str(&format!(" · {}", s(g, "description")));
        }
        rows.push(if manage { line(text, "Edit", "Delete", false) } else { line(text, "", "", false) });
    }
    let mut k = words("ws-groups", "Groups", rows);
    if manage {
        k.actions = super::model(vec![crate::kube::plus(act("ws-group-new", "New Group", false))]);
    }
    crate::kube::one(k)
}

/// New Group and Edit Group: name, description and members.
fn group_form(g: Option<&Value>, x: &Value) -> Form {
    let members = arr(&x["members"]["members"]);
    let name = F::text("name", "Group name")
        .value(&g.map(|g| s(g, "name").into_owned()).unwrap_or_default())
        .valid(|t| !t.trim().is_empty() && t.chars().count() <= 80, "Enter a name of up to 80 characters.");
    let about = F::text("description", "Description").value(&g.map(|g| s(g, "description").into_owned()).unwrap_or_default());
    let mut legend = F::new("", "Members", FK::Note);
    legend.item = 6;
    legend.frame = 1;
    let now: Vec<String> = g.map(|g| arr(&g["members"]).iter().map(|m| s(m, "id").into_owned()).collect()).unwrap_or_default();
    let mut fields = vec![name, about, legend];
    if members.is_empty() {
        let mut n = F::new("", "", FK::Note).hint("Invite members to the workspace first.");
        n.item = 6;
        n.frame = 3;
        fields.push(n);
    } else {
        let mut o = F::new("_members", "", FK::Checks(members.iter().map(|m| (s(m, "userId").into_owned(), s(m, "username").into_owned())).collect()));
        o.picked = members.iter().map(|m| now.contains(&s(m, "userId").into_owned())).collect();
        o.frame = 3;
        fields.push(o);
    }
    let (method, path) = match g {
        Some(g) => ("PUT", format!("{}/groups/{}", base(x), crate::search::encode(&s(g, "id")))),
        None => ("POST", format!("{}/groups", base(x))),
    };
    let mut form = Form::new("ws-group", if g.is_some() { "Edit Group" } else { "New Group" }, method, path, fields);
    form.submit = "Save Group".into();
    form.base = json!({ "version": g.map(|g| g["version"].clone()).unwrap_or(json!(0)) });
    form.data = json!({ "members": members.iter().map(|m| s(m, "userId").into_owned()).collect::<Vec<_>>() });
    form.shape = |f, body| {
        let ids = arr(&f.data["members"]);
        let picked = f.get("_members").map(|x| x.picked.clone()).unwrap_or_default();
        body["members"] = json!(ids.iter().zip(picked).filter(|(_, p)| *p).map(|(i, _)| i.clone()).collect::<Vec<_>>());
        if let Some(o) = body.as_object_mut() {
            o.remove("_members");
        }
    };
    form.done = "Group saved.".into();
    form.saved = Some(again);
    form
}

// ---- Error handler ---------------------------------------------------------------------

fn candidates(x: &Value, chosen: &str) -> Vec<Value> {
    arr(&x["items"]).into_iter().filter(|i| matches!(s(i, "kind").as_ref(), "action" | "flow") && s(i, "id") != chosen).collect()
}

fn handler(x: &Value) -> Value {
    let d = DRAFT.with(|d| d.borrow().2.clone());
    if d.is_object() {
        return d;
    }
    let h = &x["handler"];
    let skip = arr(&h["skip"]);
    let marks: serde_json::Map<String, Value> = arr(&x["items"])
        .iter()
        .map(|i| format!("{}:{}", s(i, "kind"), s(i, "id")))
        .map(|k| (k.clone(), json!(skip.iter().any(|x| x.as_str() == Some(&k)))))
        .collect();
    json!({ "actionId": s(h, "actionId"), "includeTests": h["includeTests"].as_bool().unwrap_or(false), "_skip": marks })
}

fn handler_fields(x: &Value, d: &Value) -> Vec<draft::Field> {
    let mut actions = vec![(String::new(), "None".to_string())];
    actions.extend(arr(&x["items"]).iter().filter(|i| s(i, "kind") == "action").map(|a| (s(a, "id").into_owned(), s(a, "name").into_owned())));
    let mut f = vec![
        field("/actionId", "Handler Action", DK::Select(actions)),
        across(field("/includeTests", "Also handle failed test runs from the editors", DK::Check)),
    ];
    for i in candidates(x, &s(d, "actionId")) {
        let key = format!("{}:{}", s(&i, "kind"), s(&i, "id"));
        f.push(across(field(format!("/_skip/{key}"), format!("{} ({})", s(&i, "name"), if s(&i, "kind") == "flow" { "Flow" } else { "Action" }), DK::Check)));
    }
    f
}

fn handler_band(x: &Value, owner: bool) -> crate::KBand {
    let h = &x["handler"];
    let mut head = vec![muted(
        "An Action of this workspace that runs whenever one of its Actions or Flows fails, with the item, the run, who started it and the end of its output (workspace, kind, item, itemId, job, startedBy, startedAt, finishedAt, error). Flow steps are handled through their Flow; the handler's own failures never start it again. It runs as the administrator who set it.",
    )];
    let status = if s(h, "actionId").is_empty() {
        t("No error handler").tone(29)
    } else {
        let since = if s(h, "since").is_empty() { String::new() } else { format!(" {}", ago(&s(h, "since"))) };
        t(format!("{} handles failures, set by {}{since}", s(h, "action"), s(h, "owner"))).tone(26)
    };
    let mut st = row(vec![status]);
    st.kind = 27;
    head.push(st);
    let mut parts = vec![];
    if owner {
        let d = handler(x);
        let fields = handler_fields(x, &d);
        let skip_at = 2;
        let (rows, ws, _) = draft::rows_per(&fields[..skip_at], &d, 2);
        let mut k = sec("ws-handler", 7, "Error Handler");
        k.cols = 2;
        let at = head.len();
        let mut widths: Vec<f32> = (0..at).flat_map(|i| [i as f32, -2.0]).collect();
        let mut all = head;
        widths.extend(ws.iter().map(|w| if *w >= 0.0 { w + at as f32 } else { *w }));
        all.extend(rows);
        if fields.len() > skip_at {
            let mut legend = row(vec![t("Leave out")]);
            legend.kind = 4;
            let n = all.len();
            all.push(legend);
            all.push(muted("Failures of these items do not start the handler."));
            widths.extend([n as f32, -2.0, (n + 1) as f32, -2.0]);
            let (rows, ws, _) = draft::rows_per(&fields[skip_at..], &d, 2);
            let at = all.len();
            widths.extend(ws.iter().map(|w| if *w >= 0.0 { w + at as f32 } else { *w }));
            all.extend(rows);
        }
        k.rows = super::model(all);
        k.widths = super::model(widths);
        let mut buttons = vec![];
        if !s(h, "actionId").is_empty() {
            buttons.push(act("ws-handler-off", "Turn Off", false));
        }
        let mut save = act("ws-handler-save", "Save Error Handler", true);
        save.off = s(&d, "actionId").is_empty();
        buttons.push(save);
        k.buttons = super::model(buttons);
        k.foot = true;
        parts.push(k);
    } else {
        head.push(muted("Only administrators set the error handler."));
        parts.push(words("ws-handler", "Error Handler", head));
    }
    let recent = arr(&h["recent"]);
    if recent.is_empty() {
        parts.push(words("ws-handled-none", "", vec![heading("Recently Handled"), muted("No failures handled yet.")]));
    } else {
        parts.push(words("ws-handled-head", "", vec![heading("Recently Handled")]));
        let rows = recent
            .iter()
            .map(|f| {
                let mut item = t(s(f, "item").into_owned());
                item.bold = true;
                item.sub =
                    format!("{} · execution {}", if s(f, "kind") == "flow" { "Flow" } else { "Action" }, s(f, "jobId").chars().take(8).collect::<String>())
                        .into();
                let run = if s(f, "handlerJob").is_empty() {
                    t(if s(f, "problem").is_empty() { "Not started".to_string() } else { s(f, "problem").into_owned() }).tone(28)
                } else {
                    let state = s(f, "state");
                    let word = if state.is_empty() { "Unknown".to_string() } else { format!("{}{}", state[..1].to_uppercase(), &state[1..]) };
                    let tone = match state.as_ref() {
                        "succeeded" => 26,
                        "failed" | "cancelled" => 28,
                        _ => 29,
                    };
                    t(format!("{word} · {}", s(f, "handlerJob").chars().take(8).collect::<String>())).tone(tone)
                };
                row(vec![item, t(ago(&s(f, "at"))), run])
            })
            .collect();
        let mut table = crate::kube::table(sec("ws-handled", 0, ""), &["Failed", "When", "Handler Run"], &[0.4, 0.25, 0.35], rows);
        table.boxed = true;
        parts.push(table);
    }
    crate::kube::joined(parts)
}

// ---- Encryption key --------------------------------------------------------------------

fn key_band(x: &Value) -> crate::KBand {
    let k = &x["key"];
    let mut parts = vec![words(
        "ws-key-head",
        "Encryption Key",
        vec![muted("The secrets of this workspace's connection resources are sealed with a key of its own, which Core keeps encrypted. Rotating it re-encrypts every sealed value, in the trash too, and discards the old key.")],
    )];
    if k.is_object() {
        let n = |v: &Value, one: &str| {
            let c = v.as_i64().unwrap_or(0);
            format!("{c} {one}{}", if c == 1 { "" } else { "s" })
        };
        // The web's Facts: four columns, the fingerprint in mono.
        let fact = |label: &str, value: String, mono: bool| {
            let mut c = t(label);
            if mono {
                c.sub2 = value.into();
            } else {
                c.sub = value.into();
            }
            c
        };
        let rotated = if s(k, "rotatedAt").is_empty() { "Never".to_string() } else { format!("{} by {}", ago(&s(k, "rotatedAt")), s(k, "rotatedBy")) };
        let mut r = row(vec![
            fact("Fingerprint", s(k, "fingerprint").into_owned(), true),
            fact("Created", ago(&s(k, "createdAt")), false),
            fact("Last rotated", rotated, false),
            fact("Protects", format!("{} in {}", n(&k["values"], "sealed value"), n(&k["resources"], "resource")), false),
        ]);
        r.kind = 7;
        let mut facts = sec("ws-key", 24, "");
        facts.rows = super::model(vec![r]);
        parts.push(facts);
        if k["canRotate"].as_bool() == Some(true) {
            let mut b = act("ws-key-rotate", "Rotate Key", false);
            b.lead = REFRESH.into();
            let mut foot = words("ws-key-foot", "", vec![]);
            foot.buttons = super::model(vec![b]);
            foot.foot = true;
            parts.push(foot);
        }
    }
    crate::kube::joined(parts)
}

/// Rotate (or import) the workspace key, as the web's confirmation.
fn rotate_form(x: &Value) -> Form {
    let k = &x["key"];
    let mut words = F::new("", "", FK::Note).hint(&format!(
        "Every sealed value of this workspace is re-encrypted with a new key in one step, and the old key ({}) is discarded. Runs already started keep working; saves made at the same moment are asked to save again.",
        s(k, "fingerprint")
    ));
    words.item = 13;
    let mut fields = vec![words];
    if k["canImport"].as_bool() == Some(true) {
        fields.push(
            F::new("key", "Import a key instead (optional)", FK::Secret)
                .hint("64 hexadecimal characters, to match another installation. Leave empty to generate one.")
                .valid(
                    |t| t.trim().is_empty() || (t.trim().len() == 64 && t.trim().chars().all(|c| c.is_ascii_hexdigit())),
                    "Enter 64 hexadecimal characters, or leave it empty.",
                ),
        );
    }
    let mut f = Form::new("ws-key", "Rotate the Workspace Key?", "POST", format!("{}/encryption-key", base(x)), fields);
    f.submit = "Rotate Key".into();
    f.base = json!({ "fingerprint": k["fingerprint"] });
    f.shape = |_, body| {
        if body.get("key").and_then(Value::as_str).is_some_and(|k| k.trim().is_empty()) {
            if let Some(o) = body.as_object_mut() {
                o.remove("key");
            }
        }
    };
    f.local = Some(|app, body| {
        let Some((_, x)) = page_data(app) else { return };
        let imported = body.get("key").is_some();
        NOTE.with(|n| *n.borrow_mut() = if imported { "imported".into() } else { "rotated".into() });
        super::vulnerabilities::call(app, "POST", format!("{}/encryption-key", base(&x)), Some(body), |app, v| {
            app.close_form();
            let n = v["reencrypted"].as_i64().unwrap_or(0);
            app.summary(format!("Key {}; {n} sealed value{} re-encrypted.", NOTE.with(|n| n.borrow().clone()), if n == 1 { "" } else { "s" }));
            again(app);
        });
    });
    f
}

// ---- Workspaces ------------------------------------------------------------------------

fn workspaces_band(x: &Value) -> crate::KBand {
    let w = &x["workspace"];
    let name = DRAFT.with(|d| d.borrow().3.clone());
    let mut k = panel("ws-create", "Workspaces", vec![], &[across(field("/name", "New workspace name", DK::Text))], &json!({ "name": name }), vec![]);
    let mut create = act("ws-create", "Create Workspace", false);
    create.lead = PLUS.into();
    let mut buttons = vec![create];
    if w["default"].as_bool() != Some(true) {
        let mut del = act("ws-delete", &format!("Delete {}", s(w, "name")), false);
        del.danger = true;
        del.lead = TRASH.into();
        del.off = w["items"].as_i64().unwrap_or(0) > 0;
        buttons.push(del);
    }
    k.buttons = super::model(buttons);
    crate::kube::one(k)
}

// ---- The page --------------------------------------------------------------------------

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (groups, x) = data(p);
    let w = &x["workspace"];
    let manage = can_manage(w);
    let owner = s(w, "role") == "owner";
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(WORKSPACE_SETTINGS.title.into());
    let mut d = panel("ws-details", "", vec![], &details_fields(manage), &details(&x), vec![]);
    if manage {
        let mut b = act("ws-save", "Save Workspace", true);
        b.lead = SAVE.into();
        d.buttons = super::model(vec![b]);
        d.foot = true;
    }
    let mut bands = vec![crate::kube::one(d), members_band(&x, manage), groups_band(&groups, manage)];
    if manage {
        bands.push(handler_band(&x, owner));
    }
    bands.push(key_band(&x));
    if owner {
        bands.push(workspaces_band(&x));
    }
    crate::panels::show(st, "workspace-settings", "Settings, members and invitations of this workspace.", vec![], bands);
    role_header(st, w);
}

fn save_handler(app: &crate::App, x: &Value, clear: bool) {
    let d = handler(x);
    let skip: Vec<String> =
        d["_skip"].as_object().map(|m| m.iter().filter(|(_, v)| v.as_bool() == Some(true)).map(|(k, _)| k.clone()).collect()).unwrap_or_default();
    let body = json!({
        "actionId": if clear { String::new() } else { s(&d, "actionId").into_owned() },
        "includeTests": d["includeTests"].as_bool().unwrap_or(false),
        "skip": skip,
        "version": x["handler"]["version"],
    });
    NOTE.with(|n| *n.borrow_mut() = if clear { String::new() } else { "x".into() });
    super::vulnerabilities::call(app, "PUT", format!("{}/error-handler", base(x)), Some(body), |app, v| {
        DRAFT.with(|d| d.borrow_mut().2 = Value::Null);
        let on = NOTE.with(|n| !n.borrow().is_empty());
        app.summary(if on { format!("{} now runs when an Action or Flow here fails.", s(v, "action")) } else { "The error handler is off.".into() });
        again(app);
    });
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some((groups, x)) = page_data(app) else { return };
    let members = arr(&x["members"]["members"]);
    match (sid, id) {
        (_, "ws-save") => {
            let d = details(&x);
            let body = match draft::body(&details_fields(true), &d) {
                Ok(mut b) => {
                    b["version"] = x["workspace"]["version"].clone();
                    b
                }
                Err(e) => return app.summary(e),
            };
            if s(&body, "name").trim().is_empty() {
                return app.summary("Enter the workspace's name.");
            }
            super::vulnerabilities::call(app, "PUT", base(&x), Some(body), |app, _| {
                DRAFT.with(|d| d.borrow_mut().0 = Value::Null);
                super::catalog::forget_workspaces();
                app.summary("Workspace saved.");
                again(app);
            });
        }
        ("ws-members", "cell-choice") => {
            let Some(m) = members.get(row.max(0) as usize) else { return };
            let Some((r, label)) = ROLES.get((item % 100) as usize) else { return };
            NOTE.with(|n| *n.borrow_mut() = format!("{} is now {}.", s(m, "username"), label.to_lowercase()));
            super::vulnerabilities::call(
                app,
                "PUT",
                format!("{}/members/{}", base(&x), crate::search::encode(&s(m, "userId"))),
                Some(json!({ "role": r })),
                |app, _| {
                    app.summary(NOTE.with(|n| n.borrow().clone()));
                    again(app);
                },
            );
        }
        // Removing a member, leaving and revoking take access away: the browser does them.
        ("ws-members", "cell-button") | ("ws-pending", "cell-button") => app.open_browser(WORKSPACE_SETTINGS.web),
        (_, "ws-invite") => {
            let d = invite(&x);
            let name = s(&d, "username").trim().to_string();
            if name.is_empty() {
                return app.summary("Enter the user name to invite.");
            }
            NOTE.with(|n| *n.borrow_mut() = format!("Invited {name}."));
            super::vulnerabilities::call(app, "POST", format!("{}/invitations", base(&x)), Some(json!({ "username": name, "role": d["role"] })), |app, _| {
                DRAFT.with(|d| {
                    let mut d = d.borrow_mut();
                    if d.1.is_object() {
                        d.1["username"] = json!("");
                    }
                });
                app.summary(NOTE.with(|n| n.borrow().clone()));
                again(app);
            });
        }
        (_, "ws-group-new") => app.open_form(group_form(None, &x)),
        ("ws-groups", "cell-button") => {
            // The rows after the note (and "No groups yet").
            if let Some(g) = groups.get((row - 1).max(0) as usize) {
                app.open_form(group_form(Some(g), &x));
            }
        }
        // Deleting a group is permanent: the browser does it.
        ("ws-groups", "cell-button2") => app.open_browser(WORKSPACE_SETTINGS.web),
        (_, "ws-handler-save") => save_handler(app, &x, false),
        (_, "ws-handler-off") => save_handler(app, &x, true),
        (_, "ws-key-rotate") => app.open_form(rotate_form(&x)),
        (_, "ws-create") => {
            let name = DRAFT.with(|d| d.borrow().3.trim().to_string());
            if name.is_empty() {
                return app.summary("Enter the new workspace's name.");
            }
            super::vulnerabilities::call(app, "POST", "/api/workspaces".into(), Some(json!({ "name": name })), |app, v| {
                DRAFT.with(|d| d.borrow_mut().3.clear());
                super::catalog::forget_workspaces();
                app.summary(format!("Workspace {} created: choose it under Workspace.", s(v, "name")));
                again(app);
            });
        }
        // Deleting the workspace is permanent: the browser asks and does it.
        (_, "ws-delete") => app.open_browser(WORKSPACE_SETTINGS.web),
        (_, "toggle") => change(app, sid, row, Change::Tick),
        _ => {}
    }
}

enum Change {
    Text(String),
    Tick,
    Pick(usize),
}

fn change(app: &crate::App, sid: &str, row: i32, how: Change) {
    let Some((_, x)) = page_data(app) else { return };
    let manage = can_manage(&x["workspace"]);
    let (mut d, fields, at) = match sid {
        "ws-details" => (details(&x), details_fields(manage), 0),
        "ws-invite" => (invite(&x), invite_fields(), 0),
        "ws-create" => (json!({ "name": DRAFT.with(|d| d.borrow().3.clone()) }), vec![across(field("/name", "New workspace name", DK::Text))], 0),
        "ws-handler" => {
            let d = handler(&x);
            let f = handler_fields(&x, &d);
            // The note and status line come first; the legend and its note sit between the two parts.
            let r = row.max(0) as usize;
            let head = 2;
            let first = draft::rows_per(&f[..2], &d, 2).0.len();
            let i = if r < head + first { r.checked_sub(head) } else { r.checked_sub(head + 2) };
            let Some(i) = i else { return };
            let mut d2 = d.clone();
            let changed = match how {
                // The handler has no text boxes.
                Change::Text(_) => false,
                Change::Tick => draft::ticked(&f, &mut d2, i),
                Change::Pick(p) => draft::picked(&f, &mut d2, i, p),
            };
            if changed {
                DRAFT.with(|x| x.borrow_mut().2 = d2);
                app.render();
            }
            return;
        }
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
            "ws-details" => x.0 = d,
            "ws-invite" => x.1 = d,
            _ => x.3 = s(&d, "name").into_owned(),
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
    let d = demo_data();
    let x = demo_extra();
    match id {
        "group" => Some(group_form(Some(&d["/workspaces/w1/groups"][0]), &x)),
        "new-group" => Some(group_form(None, &x)),
        "rotate" => Some(rotate_form(&x)),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static WORKSPACE_SETTINGS: Spec = Spec {
    slug: "workspace-settings",
    crumb: "Automation › Workspace Settings",
    title: "Workspace Settings",
    description: "Settings, members and invitations of this workspace.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/workspaces/{workspace}/groups",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Setting", 260.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No settings.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/workspaces/w1/groups"]]),
    }],
    web: "/#Workspace%20settings",
    live: "api:/workspaces",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn groups_and_the_key_send_what_the_web_sends() {
        let g = demo_form("group").expect("group");
        assert_eq!(g.method, "PUT");
        let b = g.body();
        assert_eq!(b["members"], json!(["u2", "u3"]));
        assert_eq!(b["version"], 2);
        assert!(b.get("_members").is_none());
        let r = demo_form("rotate").expect("rotate");
        let b = r.body();
        assert_eq!(b["fingerprint"], "sha256:3f9a 21c7 88d0 b4e2");
        assert!(b.get("key").is_none());
    }

    #[test]
    fn the_handler_draft_reads_skips_as_the_web() {
        let x = demo_extra();
        let d = handler(&x);
        assert_eq!(d["actionId"], "a2");
        assert_eq!(d["_skip"]["flow:fl1"], true);
        assert_eq!(d["_skip"]["action:a1"], false);
        // The handler itself is not a candidate to leave out.
        assert!(candidates(&x, "a2").iter().all(|i| s(i, "id") != "a2"));
    }
}
