//! Identity & Access › Groups & Permissions, as the web's: its own tabs
//! Groups (with a group's members), Permissions, Role Templates and Mode.
//! New and changed groups use the app's forms; granting, templates and the
//! mode are edited in the page (draft.rs). Removing a group, a member, a
//! permission, an assignment or a template stays in the browser.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s};
use super::draft::{self, field, Field, Kind};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{act, one, row, sec, t, table, Cx};

/// The rows each template takes on Role Templates.
const PER_TEMPLATE: usize = 6;

const TABS: [&str; 4] = ["Groups", "Permissions", "Role Templates", "Mode"];

#[derive(Clone, Default)]
struct State {
    tab: i32,
    /// The grant being made (Null: the web's defaults).
    grant: Value,
    /// Whom each template is about to be assigned to, by template id.
    assign: Value,
    /// The mode as edited (Null: as read).
    mode: Value,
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

pub fn reset() {
    STATE.with(|x| *x.borrow_mut() = State::default());
}

/// The demo opens one of the inner tabs.
pub fn demo_tab(at: &str) {
    let tab = at.trim_end_matches(|c: char| c.is_ascii_alphabetic()).parse().unwrap_or(0);
    edit(|x| {
        x.tab = tab;
    });
}

pub async fn extra(client: &wemanageit::Client, out: &mut Value) {
    let st = state();
    let get = |p: String| async move { client.call("GET", &p, &[], None).await.unwrap_or(Value::Null) };
    out["catalog"] = get("/api/iam/catalog".into()).await;
    out["groups"] = get("/api/iam/groups".into()).await;
    match st.tab {
        1 => out["permissions"] = get("/api/iam/permissions".into()).await,
        2 => out["roles"] = get("/api/iam/roles".into()).await,
        3 => out["iamSettings"] = get("/api/iam/settings".into()).await,
        _ => {}
    }
}

fn kind_label(catalog: &Value, kind: &str) -> String {
    list(catalog, "kinds").iter().find(|k| s(k, "name") == kind).map(|k| s(k, "label").into_owned()).unwrap_or_else(|| kind.to_string())
}

/// A grant in words, as the web's grantWords.
pub fn grant_words(g: &Value, catalog: &Value) -> String {
    let kinds = kind_label(catalog, &s(g, "kind")).to_lowercase();
    let target = s(g, "target").into_owned();
    let target = if target == "*" {
        format!("all {kinds}")
    } else if let Some(re) = target.strip_prefix("re:") {
        format!("{kinds} matching {re}")
    } else if !s(g, "targetName").is_empty() {
        s(g, "targetName").into_owned()
    } else {
        target
    };
    let specific: Vec<&str> = list(g, "specific").iter().filter_map(Value::as_str).collect();
    let extra = if specific.is_empty() { String::new() } else { format!(" + {}", specific.join(", ")) };
    format!("{} on {target}{extra}", s(g, "level"))
}

/// People and groups to grant to: (principal, words).
fn principals(people: &[Value], groups: &[Value]) -> Vec<(String, String)> {
    let mut out = vec![(String::new(), "Choose…".to_string())];
    out.extend(groups.iter().map(|g| (format!("group:{}", s(g, "id")), format!("Group {}", s(g, "name")))));
    out.extend(people.iter().map(|p| (format!("user:{}", s(p, "id")), s(p, "username").into_owned())));
    out
}

/// The grant fields at `at` (a pointer prefix, "" or /permissions/<i>).
fn grant_fields(at: &str, g: &Value, catalog: &Value) -> Vec<Field> {
    let kinds: Vec<(String, String)> = list(catalog, "kinds").iter().map(|k| (s(k, "name").into_owned(), s(k, "label").into_owned())).collect();
    let levels: Vec<(String, String)> = list(catalog, "levels").iter().filter_map(Value::as_str).map(|l| (l.to_string(), l.to_string())).collect();
    let mut f = vec![
        field(format!("{at}/kind"), "Resource kind", Kind::Select(kinds)),
        field(format!("{at}/target"), "Which", Kind::Text).hint("* for all, a resource ID, or re:<regular expression> on names"),
        field(format!("{at}/level"), "Level", Kind::Select(levels)),
    ];
    let kind = list(catalog, "kinds").iter().find(|k| s(k, "name") == s(g, "kind")).cloned().unwrap_or(Value::Null);
    let specific: Vec<(String, String)> =
        list(&kind, "specific").iter().filter_map(Value::as_str).map(|x| (x.to_string(), catalog["specifics"][x].as_str().unwrap_or(x).to_string())).collect();
    if !specific.is_empty() {
        f.push(field(format!("{at}/specific"), "Also", Kind::Checks(specific)));
    }
    f
}

/// Everyone with an account, as the web passes them.
fn people(users: &[Value]) -> Vec<Value> {
    users.to_vec()
}

// ---- Drawing ------------------------------------------------------------------------

pub fn bands(extra: &Value, users: &[Value]) -> Vec<crate::KBand> {
    let st = state();
    let mut tabs = sec("ida-tabs", 23, "");
    let mut r = row(TABS.iter().map(|x| t(*x)).collect());
    r.pick = st.tab;
    tabs.rows = super::model(vec![r]);
    let mut out = vec![one(tabs)];
    out.extend(match st.tab {
        0 => groups_tab(extra),
        1 => permissions_tab(extra, users),
        2 => templates_tab(extra, users),
        _ => mode_tab(extra),
    });
    out
}

fn groups_tab(extra: &Value) -> Vec<crate::KBand> {
    let groups = list(extra, "groups");
    let rows = groups
        .iter()
        .map(|g| {
            let mut name = t(s(g, "name").into_owned()).bold();
            name.sub = s(g, "description").into_owned().into();
            let mut b = t("");
            b.button = "Members".into();
            // Lucide users, as the web.
            b.lead = "M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2 M9 3a4 4 0 1 0 0 8a4 4 0 1 0 0-8z M22 21v-2a4 4 0 0 0-3-3.87 M16 3.13a4 4 0 0 1 0 7.75".into();
            if g["everyone"].as_bool() != Some(true) {
                b.button2 = "Edit".into();
                b.plain2 = true;
            }
            row(vec![
                name,
                t(if s(g, "role").is_empty() { "—".into() } else { s(g, "role").into_owned() }),
                t(n(g, "members").to_string()),
                t(if g["everyone"].as_bool() == Some(true) { "Every account".into() } else { s(g, "source").into_owned() }),
                b,
            ])
        })
        .collect();
    let mut k = table(sec("ida-groups", 0, "Groups"), &["GROUP", "ROLE", "MEMBERS", "SOURCE", ""], &[0.36, 0.14, 0.12, 0.16, 0.22], rows);
    k.meta = "Teams of people. A group's role raises its members; its permissions and role templates apply to them.".into();
    k.actions = super::model(vec![crate::kube::plus(act("ida-group-new", "New Group", false))]);
    vec![one(k)]
}

/// Members of a group, as the web's dialog: Add a person (for those who
/// manage it), then the members. Removing one stays in the browser.
pub fn members_form(g: &Value, members: &[Value], users: &[Value]) -> Form {
    let manage = g["canManage"].as_bool() == Some(true);
    let mut fields = vec![];
    if manage {
        let mut options = vec![(String::new(), "Choose…".to_string())];
        options.extend(
            people(users)
                .iter()
                .filter(|p| !members.iter().any(|m| s(m, "userId") == s(p, "id")))
                .map(|p| (s(p, "id").into_owned(), s(p, "username").into_owned())),
        );
        fields.push(F::new("user", "Add a person", FK::Select(options)));
    }
    let mut table = F::new("", "", FK::Note);
    table.table_head = vec!["Person".into(), "From".into(), "Added".into()];
    table.table = members
        .iter()
        .map(|m| {
            let who = if s(m, "status") == "active" { s(m, "username").into_owned() } else { format!("{} ({})", s(m, "username"), s(m, "status")) };
            vec![who, s(m, "via").into_owned(), crate::imageupdates::local(&s(m, "addedAt"), wmi_desktop_platform::utc_offset_minutes() as i64).0]
        })
        .collect();
    fields.push(table);
    let mut f = Form::new("ida-members", &format!("Members of {}", s(g, "name")), "PUT", String::new(), fields);
    f.wide = true;
    f.cancel = "Close".into();
    f.submit = if manage { "Add".into() } else { String::new() };
    f.data = json!({"group": g, "users": users});
    f.ready = |f| f.fields.first().is_some_and(|x| x.key == "user") && !f.body()["user"].as_str().unwrap_or("").is_empty();
    f.local = Some(|app, body| {
        let data = app.form.borrow().as_ref().map(|f| f.data.clone()).unwrap_or_default();
        let user = s(&body, "user").into_owned();
        if user.is_empty() {
            return;
        }
        let id = s(&data["group"], "id").into_owned();
        let path = format!("{}/members/{}", wemanageit::path("/api/iam/groups/{id}", &[("id", &id)]), crate::search::encode(&user));
        let Some(client) = app.client() else { return };
        app.rt.spawn(async move {
            let r = client.call("PUT", &path, &[], None).await;
            crate::on_ui(move |app, _| match r {
                Ok(_) => {
                    app.summary("Member added.");
                    open_members(app, data["group"].clone(), data["users"].as_array().cloned().unwrap_or_default());
                }
                Err(e) => app.summary(crate::pages::explain(&e)),
            });
        });
    });
    f
}

/// Reads a group's members, then shows them.
fn open_members(app: &crate::App, g: Value, users: Vec<Value>) {
    let Some(client) = app.client() else { return };
    let path = wemanageit::path("/api/iam/groups/{id}/members", &[("id", &s(&g, "id"))]);
    app.rt.spawn(async move {
        let r = client.call("GET", &path, &[], None).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => app.open_form(members_form(&g, v.as_array().map(Vec::as_slice).unwrap_or(&[]), &users)),
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

fn group_form(g: Option<&Value>, users: &[Value]) -> Form {
    let g = g.cloned().unwrap_or(Value::Null);
    let id = s(&g, "id").into_owned();
    let mut name = F::text("name", "Name").required();
    name.value = s(&g, "name").into_owned();
    let mut about = F::text("description", "Description");
    about.value = s(&g, "description").into_owned();
    let mut role = F::new(
        "role",
        "Instance role",
        FK::Select(vec![
            (String::new(), "None (permissions only)".into()),
            ("viewer".into(), "viewer".into()),
            ("operator".into(), "operator".into()),
            ("admin".into(), "admin".into()),
        ]),
    );
    role.choose(&s(&g, "role"));
    role.hint = "Members get at least this role while they belong. Administrator needs a super administrator.".into();
    let everyone = people(users);
    let managers: Vec<String> = list(&g, "managers").iter().map(|m| s(m, "id").into_owned()).collect();
    let mut m = F::new(
        "managers",
        "Managers (may add and remove members without being administrators)",
        FK::Checks(everyone.iter().map(|p| (s(p, "id").into_owned(), s(p, "username").into_owned())).collect()),
    );
    m.picked = everyone.iter().map(|p| managers.contains(&s(p, "id").into_owned())).collect();
    let (method, path) =
        if id.is_empty() { ("POST", "/api/iam/groups".to_string()) } else { ("PUT", wemanageit::path("/api/iam/groups/{id}", &[("id", &id)])) };
    let mut f = Form::new("ida-group", if id.is_empty() { "New Group" } else { "Edit Group" }, method, path, vec![name, about, role, m]);
    f.base = json!({"version": n(&g, "version")});
    f.editing = false;
    f.submit = "Save Group".into();
    if !id.is_empty() {
        // Removing a group stays in the browser.
        f.buttons = vec![("ida-group-delete", "Remove Group".into())];
    }
    f.done = "Group saved.".into();
    f
}

fn grant_draft() -> Value {
    let d = state().grant;
    if d.is_object() {
        d
    } else {
        json!({"principal": "", "kind": "server", "target": "*", "level": "read", "specific": [], "expires": "", "note": ""})
    }
}

fn permission_fields(extra: &Value, users: &[Value], d: &Value) -> Vec<Field> {
    let catalog = &extra["catalog"];
    let mut f = vec![field("/principal", "Grant to", Kind::Select(principals(&people(users), list(extra, "groups"))))];
    f.extend(grant_fields("", d, catalog));
    f.push(field("/expires", "Expires (optional)", Kind::Text).placeholder("YYYY-MM-DD HH:MM"));
    f.push(field("/note", "Note (optional)", Kind::Text));
    f
}

fn permissions_tab(extra: &Value, users: &[Value]) -> Vec<crate::KBand> {
    let catalog = &extra["catalog"];
    let d = grant_draft();
    let mut out = vec![];
    if catalog.is_object() {
        let fields = permission_fields(extra, users, &d);
        let (rows, widths, _) = draft::rows_per(&fields, &d, 2);
        let mut k = sec("ida-grant", 7, "Resource Permissions");
        k.rows = super::model(rows);
        k.widths = super::model(widths);
        k.meta = "Read, execute or write on Servers, Stacks, builds and more, for people and groups.".into();
        let mut b = act("ida-grant-run", "Grant", true);
        b.off = s(&d, "principal").is_empty();
        k.buttons = super::model(vec![b]);
        out.push(one(k));
    }
    let perms = list(extra, "permissions");
    let rows = perms
        .iter()
        .map(|p| {
            let who = format!("{}{}", if s(p, "principal").starts_with("group:") { "Group " } else { "" }, s(p, "principalName"));
            let mut what = t(grant_words(p, catalog));
            what.sub = s(p, "note").into_owned().into();
            let mut b = t("");
            b.icons = super::model(vec![crate::KIcon { d: super::idservices::TRASH.into(), label: "Revoke".into(), off: false }]);
            row(vec![
                t(who),
                what,
                t(if s(p, "expiresAt").is_empty() { "—".into() } else { super::oncall::stamp(super::secs(&s(p, "expiresAt")).unwrap_or(0)) }),
                t(s(p, "createdBy").into_owned()),
                b,
            ])
        })
        .collect();
    let k = table(sec("ida-permissions", 0, ""), &["WHO", "PERMISSION", "EXPIRES", "BY", ""], &[0.24, 0.42, 0.16, 0.12, 0.06], rows);
    out.push(one(k));
    out
}

/// "2026-12-01 09:30" in local time, as RFC 3339 with the offset.
fn local_stamp(x: &str, offset: i64) -> Option<String> {
    let b = x.as_bytes();
    let digits = |r: std::ops::Range<usize>| b.get(r.clone()).is_some_and(|d| d.iter().all(u8::is_ascii_digit));
    let ok = b.len() == 16
        && digits(0..4)
        && b[4] == b'-'
        && digits(5..7)
        && b[7] == b'-'
        && digits(8..10)
        && b[10] == b' '
        && digits(11..13)
        && b[13] == b':'
        && digits(14..16);
    if !ok {
        return None;
    }
    let sign = if offset < 0 { '-' } else { '+' };
    Some(format!("{}T{}:00{sign}{:02}:{:02}", &x[..10], &x[11..], offset.abs() / 60, offset.abs() % 60))
}

fn grant_run(app: &crate::App) {
    let d = grant_draft();
    let expires = s(&d, "expires").trim().to_string();
    let at = if expires.is_empty() {
        Value::Null
    } else {
        match local_stamp(&expires, wmi_desktop_platform::utc_offset_minutes() as i64) {
            Some(t) => json!(t),
            None => return app.summary("Expires must be a date and time, YYYY-MM-DD HH:MM."),
        }
    };
    let body = json!({
        "principal": d["principal"], "kind": d["kind"], "target": d["target"], "level": d["level"],
        "specific": d["specific"], "note": d["note"], "expiresAt": at,
    });
    edit(|st| {
        let mut g = grant_draft();
        g["note"] = json!("");
        st.grant = g;
    });
    app.request("POST", "/api/iam/permissions".into(), Some(body), "Permission granted.");
}

fn templates_tab(extra: &Value, users: &[Value]) -> Vec<crate::KBand> {
    let catalog = &extra["catalog"];
    let roles = list(extra, "roles");
    let right_label = |n: &str| list(catalog, "rights").iter().find(|r| s(r, "name") == n).map(|r| s(r, "label").into_owned()).unwrap_or_else(|| n.to_string());
    let choices = principals(&people(users), list(extra, "groups"));
    let assign = state().assign;
    let mut k = sec("ida-templates", 7, "Role Templates");
    k.meta = "Reusable bundles of rights and permissions, assigned to people and groups.".into();
    k.actions = super::model(vec![crate::kube::plus(act("ida-template-new", "New Template", false))]);
    let mut rows = vec![];
    for tpl in roles {
        let tid = s(tpl, "id").into_owned();
        rows.push(crate::kube::tabs::legend(
            &format!("{}{}", s(tpl, "name"), if tpl["builtin"].as_bool() == Some(true) { " · built-in" } else { "" }),
            &s(tpl, "description"),
        ));
        let rights: Vec<String> = list(tpl, "rights").iter().filter_map(Value::as_str).map(right_label).collect();
        let perms: Vec<String> = list(tpl, "permissions").iter().map(|g| grant_words(g, catalog)).collect();
        let assigned: Vec<String> = list(tpl, "assignments")
            .iter()
            .map(|a| {
                let until = if s(a, "expiresAt").is_empty() {
                    String::new()
                } else {
                    format!(" until {}", super::oncall::stamp(super::secs(&s(a, "expiresAt")).unwrap_or(0)))
                };
                format!("{}{until}", s(a, "principalName"))
            })
            .collect();
        // Bold lead, then the words (kind 7), as the web.
        let line = |lead: &str, words: String| {
            let mut c = t("");
            c.sub = format!("{lead}:").into();
            let mut r = row(vec![c, t(words)]);
            r.kind = 7;
            r
        };
        rows.push(line("Rights", if rights.is_empty() { "none".into() } else { rights.join(", ") }));
        rows.push(line("Permissions", if perms.is_empty() { "none".into() } else { perms.join("; ") }));
        rows.push(line("Assigned to", if assigned.is_empty() { "nobody".into() } else { assigned.join(", ") }));
        let at = choices.iter().position(|c| c.0 == s(&assign, &tid)).unwrap_or(0);
        rows.push(crate::kube::tabs::choose("", &choices.iter().map(|c| c.1.clone()).collect::<Vec<_>>(), at, ""));
        // Assign (once someone is chosen), then Edit.
        let mut assign_b = t("Assign");
        assign_b.tone = if at == 0 { 1 } else { 0 };
        let mut cells = vec![assign_b];
        if tpl["builtin"].as_bool() != Some(true) {
            cells.push(t("Edit"));
        }
        let mut b = row(cells);
        b.kind = 31;
        rows.push(b);
    }
    if roles.is_empty() {
        rows.push(crate::kube::tabs::muted("No role templates yet."));
    }
    k.rows = super::model(rows);
    vec![one(k)]
}

/// Fields a permission takes in the template dialog: kind, which and
/// level, its extras (hidden when the kind has none), then Remove.
const PER_GRANT: usize = 5;

/// The extras a kind of resource offers: (name, words).
fn specifics(catalog: &Value, kind: &str) -> Vec<(String, String)> {
    let k = list(catalog, "kinds").iter().find(|k| s(k, "name") == kind).cloned().unwrap_or(Value::Null);
    list(&k, "specific").iter().filter_map(Value::as_str).map(|x| (x.to_string(), catalog["specifics"][x].as_str().unwrap_or(x).to_string())).collect()
}

/// One permission's fields, as the web's GrantFields with Remove Permission.
fn grant_dialog_fields(g: &Value, catalog: &Value) -> Vec<F> {
    let kinds: Vec<(String, String)> = list(catalog, "kinds").iter().map(|k| (s(k, "name").into_owned(), s(k, "label").into_owned())).collect();
    let levels: Vec<(String, String)> = list(catalog, "levels").iter().filter_map(Value::as_str).map(|l| (l.to_string(), l.to_string())).collect();
    let mut kind = F::new("", "Resource kind", FK::Select(kinds));
    kind.choose(&s(g, "kind"));
    kind.half = true;
    kind.frame = 2;
    let mut which = F::text("", "Which").value(&s(g, "target")).half();
    which.hint = "* for all, a resource ID, or re:<regular expression> on names".into();
    which.frame = 2;
    let mut level = F::new("", "Level", FK::Select(levels));
    level.choose(&s(g, "level"));
    level.half = true;
    level.frame = 2;
    let extras = specifics(catalog, &s(g, "kind"));
    let on: Vec<String> = list(g, "specific").iter().filter_map(Value::as_str).map(String::from).collect();
    let mut also = F::new("", "Also", FK::Checks(extras.clone()));
    also.picked = extras.iter().map(|(x, _)| on.contains(x)).collect();
    also.hidden = extras.is_empty();
    also.frame = 2;
    let mut remove = F::new("", "", FK::Note);
    remove.button = "Remove Permission".into();
    remove.frame = 2;
    vec![kind, which, level, also, remove]
}

/// The permissions the dialog holds, in order.
fn grants_of(f: &Form) -> Vec<Value> {
    let catalog = &f.data["catalog"];
    let start = f.fields.iter().position(|x| x.label == "Permissions").map(|i| i + 1).unwrap_or(0);
    let end = f.fields.iter().position(|x| x.button == "Add a Permission").unwrap_or(start);
    f.fields[start..end]
        .chunks(PER_GRANT)
        .filter(|c| c.len() == PER_GRANT)
        .map(|c| {
            let pick = |x: &F| match &x.kind {
                FK::Select(o) => o.get(x.chosen).map(|v| v.0.clone()).unwrap_or_default(),
                _ => String::new(),
            };
            let kind = pick(&c[0]);
            let extras = specifics(catalog, &kind);
            let specific: Vec<String> = extras.iter().zip(c[3].picked.iter()).filter(|(_, on)| **on).map(|((x, _), _)| x.clone()).collect();
            json!({"kind": kind, "target": c[1].value.trim(), "level": pick(&c[2]), "specific": specific})
        })
        .collect()
}

/// New Template and Edit Template, as the web's dialog: name, description,
/// rights, then each permission with Add a Permission.
pub fn template_form(tpl: Option<&Value>, catalog: &Value) -> Form {
    let tpl = tpl.cloned().unwrap_or_else(|| json!({"id": "", "name": "", "description": "", "rights": [], "permissions": [], "version": 0}));
    let id = s(&tpl, "id").into_owned();
    let name = F::text("name", "Name").value(&s(&tpl, "name")).required();
    let about = F::text("description", "Description").value(&s(&tpl, "description"));
    let rights: Vec<(String, String)> = list(catalog, "rights")
        .iter()
        .map(|r| {
            (
                s(r, "name").into_owned(),
                format!("{}{}", s(r, "label"), if r["separated"].as_bool() == Some(true) { " (separated from administration)" } else { "" }),
            )
        })
        .collect();
    let has: Vec<String> = list(&tpl, "rights").iter().filter_map(Value::as_str).map(String::from).collect();
    let mut r = F::new("rights", "Rights", FK::Checks(rights.clone()));
    r.picked = rights.iter().map(|(x, _)| has.contains(x)).collect();
    r.frame = 4;
    let mut head = F::new("", "Permissions", FK::Note);
    head.frame = 1;
    let mut fields = vec![name, about, r, head];
    for g in list(&tpl, "permissions") {
        fields.extend(grant_dialog_fields(g, catalog));
    }
    let mut add = F::new("", "", FK::Note);
    add.button = "Add a Permission".into();
    add.frame = 3;
    fields.push(add);
    let (method, path) = if id.is_empty() { ("POST", "/api/iam/roles".to_string()) } else { ("PUT", wemanageit::path("/api/iam/roles/{id}", &[("id", &id)])) };
    let mut f = Form::new("ida-template", if id.is_empty() { "New Template" } else { "Edit Template" }, method, path, fields);
    f.wide = true;
    f.submit = "Save Template".into();
    f.done = "Template saved.".into();
    f.base = json!({"version": n(&tpl, "version")});
    f.data = json!({"catalog": catalog});
    f.press = |f, i, _| {
        let catalog = f.data["catalog"].clone();
        if f.fields[i].button == "Add a Permission" {
            for (k, x) in grant_dialog_fields(&json!({"kind": "server", "target": "*", "level": "read", "specific": []}), &catalog).into_iter().enumerate() {
                f.fields.insert(i + k, x);
            }
        } else if f.fields[i].button == "Remove Permission" && i + 1 >= PER_GRANT {
            f.fields.drain(i + 1 - PER_GRANT..=i);
        }
    };
    // Another kind has other extras: the web clears them.
    f.adjust = |f| {
        let catalog = f.data["catalog"].clone();
        let grants = grants_of(f);
        let start = f.fields.iter().position(|x| x.label == "Permissions").map(|i| i + 1).unwrap_or(0);
        for (gi, g) in grants.iter().enumerate() {
            let at = start + gi * PER_GRANT + 3;
            let extras = specifics(&catalog, &s(g, "kind"));
            let same = matches!(&f.fields[at].kind, FK::Checks(o) if *o == extras);
            if !same {
                f.fields[at].kind = FK::Checks(extras.clone());
                f.fields[at].picked = vec![false; extras.len()];
                f.fields[at].hidden = extras.is_empty();
            }
        }
    };
    f.shape = |f, body: &mut Value| {
        body["permissions"] = json!(grants_of(f));
        if body["rights"].is_null() {
            body["rights"] = json!([]);
        }
    };
    f
}

fn mode_fields(d: &Value) -> Vec<Field> {
    let mut transparent = field("/transparent", "Transparent: everyone can read every resource (running and changing still need permissions)", Kind::Check);
    transparent.off = s(d, "mode") != "resources";
    transparent.half = false;
    let mut separate = field(
        "/separateDuties",
        "Separate duties: destructive restores, backup deletion, recovery-material export, remediation approval and authentication policy need their right, even for administrators (super administrators keep them)",
        Kind::Check,
    );
    separate.half = false;
    let mut mode = field(
        "/mode",
        "Mode",
        Kind::Radio(vec![
            ("roles".into(), "Roles".into(), "Viewers and operators reach every resource as their role allows; permissions add to that.".into()),
            (
                "resources".into(),
                "Resources".into(),
                "People who are not administrators reach only the Servers, Stacks and other resources permitted to them, their groups or Everyone.".into(),
            ),
        ]),
    );
    mode.half = false;
    vec![mode, transparent, separate]
}

fn mode_tab(extra: &Value) -> Vec<crate::KBand> {
    let d = state().mode;
    let d = if d.is_object() { d } else { extra["iamSettings"].clone() };
    if !d.is_object() {
        let mut k = sec("ida-mode", 2, "How Permissions Apply");
        let mut r = row(vec![t("Loading…")]);
        r.kind = 36;
        k.rows = super::model(vec![r]);
        return vec![one(k)];
    }
    let (rows, widths, _) = draft::rows(&mode_fields(&d), &d);
    let mut k = sec("ida-mode", 7, "How Permissions Apply");
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 3;
    k.buttons = super::model(vec![act("ida-mode-save", "Save", true)]);
    vec![one(k)]
}

// ---- Events -------------------------------------------------------------------------

fn data(app: &crate::App) -> Option<Value> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(p.chart.clone().unwrap_or(Value::Null)) } else { None }).flatten()
}

fn reload(app: &crate::App) {
    app.ops_tab(2);
}

fn browser(app: &crate::App) {
    app.open_browser("/#Identity%20%26%20access?tab=access");
}

enum Change {
    Text(String),
    Tick,
    Pick(usize),
}

fn change(app: &crate::App, sid: &str, row: i32, how: Change, users: &[Value]) {
    let Some(extra) = data(app) else { return };
    let r = row.max(0) as usize;
    let (mut d, fields) = match sid {
        "ida-grant" => {
            let d = grant_draft();
            let f = permission_fields(&extra, users, &d);
            (d, f)
        }
        "ida-mode" => {
            let d = state().mode;
            let d = if d.is_object() { d } else { extra["iamSettings"].clone() };
            (d.clone(), mode_fields(&d))
        }
        _ => return,
    };
    let before_kind = s(&d, "kind").into_owned();
    let changed = match how {
        Change::Text(x) => draft::typed(&fields, &mut d, r, &x),
        Change::Tick => draft::ticked(&fields, &mut d, r),
        Change::Pick(i) => draft::picked(&fields, &mut d, r, i),
    };
    if !changed {
        return;
    }
    // Another kind has other extras.
    if sid == "ida-grant" && s(&d, "kind") != before_kind {
        d["specific"] = json!([]);
    }
    edit(|st| match sid {
        "ida-grant" => st.grant = d,
        _ => st.mode = d,
    });
    app.render();
}

/// Handles the tab's events; false when they are not its own.
pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, item: i32, users: &[Value]) -> bool {
    if !sid.starts_with("ida-") && !id.starts_with("ida-") {
        return false;
    }
    let Some(extra) = data(app) else { return true };
    let i = row.max(0) as usize;
    let groups = list(&extra, "groups");
    match (sid, id) {
        ("ida-tabs", "tab") => {
            edit(|st| st.tab = row.clamp(0, TABS.len() as i32 - 1));
            reload(app);
        }
        (_, "toggle") => change(app, sid, row, Change::Tick, users),
        (_, "ida-group-new") => app.open_form(group_form(None, users)),
        ("ida-groups", "cell-button") => {
            if let Some(g) = groups.get(i) {
                open_members(app, g.clone(), users.to_vec());
            }
        }
        ("ida-groups", "cell-button2") => {
            if let Some(g) = groups.get(i) {
                app.open_form(group_form(Some(g), users));
            }
        }
        (_, "ida-grant-run") => grant_run(app),
        // Revoking and removing stay in the browser.
        ("ida-permissions", "cell-icon") => browser(app),
        (_, "ida-template-new") => app.open_form(template_form(None, &extra["catalog"])),
        ("ida-templates", "cell-button") => {
            // Rows: per template its heading, words, choice and buttons.
            let ix = i / PER_TEMPLATE;
            let Some(tpl) = list(&extra, "roles").get(ix).cloned() else { return true };
            let tid = s(&tpl, "id").into_owned();
            if item == 0 {
                let who = s(&state().assign, &tid).into_owned();
                if who.is_empty() {
                    return true;
                }
                let path = format!("{}/assignments", wemanageit::path("/api/iam/roles/{id}", &[("id", &tid)]));
                app.request("POST", path, Some(json!({"principal": who})), &format!("{} assigned.", s(&tpl, "name")));
            } else {
                app.open_form(template_form(Some(&tpl), &extra["catalog"]));
            }
        }
        (_, "ida-mode-save") => {
            let d = state().mode;
            let d = if d.is_object() { d } else { extra["iamSettings"].clone() };
            edit(|st| st.mode = Value::Null);
            app.request("PUT", "/api/iam/settings".into(), Some(d), "Saved. It applies to the next request.");
        }
        _ => {}
    }
    true
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32, users: &[Value]) -> bool {
    if !sid.starts_with("ida-") {
        return false;
    }
    let ix = i.max(0) as usize;
    let row: i32 = id.trim_start_matches("row-").parse().unwrap_or(-1);
    match sid {
        "ida-templates" => {
            let Some(extra) = data(app) else { return true };
            let choices = principals(&people(users), list(&extra, "groups"));
            let Some(tpl) = list(&extra, "roles").get(row.max(0) as usize / PER_TEMPLATE).cloned() else { return true };
            let who = choices.get(ix).map(|c| c.0.clone()).unwrap_or_default();
            edit(|st| {
                if !st.assign.is_object() {
                    st.assign = json!({});
                }
                st.assign[s(&tpl, "id").as_ref()] = json!(who);
            });
            app.render();
        }
        _ => change(app, sid, row, Change::Pick(ix), users),
    }
    true
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str, users: &[Value]) -> bool {
    if !sid.starts_with("ida-") {
        return false;
    }
    change(app, sid, row, Change::Text(text.to_string()), users);
    true
}

// ---- Demo ---------------------------------------------------------------------------

/// The demo's dialogs (identity~a:0+ida-members and the like).
pub fn demo_form(which: &str) -> Option<Form> {
    let mut d = json!({});
    demo_extra(&mut d);
    super::idservices::demo_extra(&mut d);
    super::idscim::demo_extra(&mut d);
    super::idinvites::demo_extra(&mut d);
    super::idreviews::demo_extra(&mut d);
    super::idelevation::demo_extra(&mut d);
    d["providers"] = json!([{"id": "p1", "name": "Example SSO"}, {"id": "p2", "name": "Office directory"}]);
    let users: Vec<Value> = json!([{"id": "u1", "username": "kim", "status": "active"}, {"id": "u2", "username": "kyle", "status": "active"}, {"id": "u3", "username": "sam", "status": "pending"}]).as_array().cloned().unwrap_or_default();
    let groups = list(&d, "groups");
    match which {
        "ida-members" => Some(members_form(&groups[0], list(&d, "members"), &users)),
        "ida-members2" => Some(members_form(&groups[1], list(&d, "members"), &users)),
        "ida-group" => Some(group_form(groups.get(1), &users)),
        "ida-group-new" => Some(group_form(None, &users)),
        "ids-account" => Some(super::idservices::account_form(list(&d, "services").first(), &users)),
        "ids-account-new" => Some(super::idservices::account_form(None, &users)),
        "ids-keys" => Some(super::idservices::keys_form(&d["services"][0], &super::idservices::demo_keys())),
        "ids-issuer" => Some(super::idservices::issuer_form(list(&d, "issuers").first(), list(&d, "services"))),
        "ids-issuer-generic" => {
            let mut i = d["issuers"][0].clone();
            i["kind"] = json!("generic");
            Some(super::idservices::issuer_form(Some(&i), list(&d, "services")))
        }
        "ids-test" => Some(super::idservices::tester_form(&d["issuers"][0])),
        "idrev-close" => Some(super::idreviews::close_form(&d["review"])),
        "idses-end" => Some(super::idelevation::end_form(&d["sessions"][1])),
        "idinv-revoke" => Some(super::idinvites::revoke_form(&d["invitations"][0])),
        "idscim-new" => Some(super::idscim::connector_form(None, list(&d, "providers"))),
        "idscim-edit" => Some(super::idscim::connector_form(list(&d, "scim").first(), list(&d, "providers"))),
        "idscim-token" => Some(super::idscim::token_form(&d["scim"][0])),
        "idscim-report" => Some(super::idscim::report_form(&d["scim"][0], &super::idscim::demo_report())),
        "ida-template" => Some(template_form(None, &d["catalog"])),
        "ida-template-grant" => {
            let mut f = template_form(None, &d["catalog"]);
            let at = f.fields.iter().position(|x| x.button == "Add a Permission").unwrap_or(0);
            (f.press)(&mut f, at, 0);
            Some(f)
        }
        _ => None,
    }
}

pub fn demo_extra(out: &mut Value) {
    out["catalog"] = json!({
        "kinds": [{"name": "server", "label": "Servers", "specific": ["console"]}, {"name": "stack", "label": "Stacks", "specific": []}],
        "levels": ["read", "execute", "write"],
        "specifics": {"console": "Open a console"},
        "rights": [{"name": "audit.read", "label": "Read the audit log", "description": "", "separated": false}, {"name": "backup.restore", "label": "Destructive restores", "description": "", "separated": true}]
    });
    out["groups"] = json!([
        {"id": "everyone", "name": "Everyone", "description": "Every account", "role": "", "everyone": true, "source": "manual", "managers": [], "members": 3, "version": 1, "canManage": false},
        {"id": "grp1", "name": "Platform", "description": "Runs the servers", "role": "operator", "everyone": false, "source": "manual", "managers": [{"id": "u2", "username": "kyle"}], "members": 2, "version": 3, "canManage": true},
        {"id": "grp2", "name": "Media team", "description": "", "role": "", "everyone": false, "source": "manual", "managers": [], "members": 1, "version": 1, "canManage": true}
    ]);
    out["members"] = json!([{"userId": "u2", "username": "kyle", "status": "active", "source": "manual", "via": "Added by hand", "addedBy": "kim", "addedAt": "2026-09-01T10:00:00Z"}]);
    out["permissions"] = json!([{"id": "pm1", "principal": "group:grp1", "principalName": "Platform", "kind": "stack", "target": "*", "level": "write", "specific": [], "targetName": "", "note": "Deploys", "expiresAt": null, "createdBy": "kim"}]);
    out["roles"] = json!([{"id": "r1", "name": "Auditor", "description": "Reads the audit log", "builtin": true, "rights": ["audit.read"], "permissions": [], "assignments": [], "version": 1}]);
    out["iamSettings"] = json!({"mode": "roles", "transparent": false, "separateDuties": false, "version": 1});
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn says_grants_as_the_web() {
        let catalog = json!({"kinds": [{"name": "server", "label": "Servers", "specific": []}]});
        assert_eq!(grant_words(&json!({"kind": "server", "target": "*", "level": "read", "specific": []}), &catalog), "read on all servers");
        assert_eq!(
            grant_words(&json!({"kind": "server", "target": "re:^web", "level": "write", "specific": ["console"]}), &catalog),
            "write on servers matching ^web + console"
        );
        assert_eq!(local_stamp("2026-12-01 09:30", -300).as_deref(), Some("2026-12-01T09:30:00-05:00"));
        assert_eq!(local_stamp("2026-12-01", 0), None);
        assert_eq!(
            grant_words(&json!({"kind": "server", "target": "e1", "targetName": "nas-01", "level": "execute", "specific": []}), &catalog),
            "execute on nas-01"
        );
    }
}
