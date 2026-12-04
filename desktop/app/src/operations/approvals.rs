//! Approvals (mockup 23): runs, changes and template deploys waiting for
//! someone to approve them, each with its own form, and the recent answers.
//! The app looks for new ones every minute and raises a notification.

use std::collections::HashSet;

use serde_json::{json, Map, Value};
use slint::{ComponentHandle, ModelRc, SharedString};
use wemanageit::{path, Client};
use wmi_desktop_core::models::TemplateDeployment;
use wmi_desktop_core::ops::Approval;

use super::{ago, button, now, secs, span, when, Field, Ops};
use crate::rows::{cell, columns, detail_row, or_dash, row, title_case};
use crate::{App, AppState, Section, TableColumn, TableRow};

pub const TABS: [&str; 2] = ["Waiting", "Recent"];

/// An approval, or a template deploy waiting for an administrator.
#[derive(Debug, Clone, PartialEq)]
pub enum Ask {
    Approval(Box<Approval>),
    Deploy(Box<TemplateDeployment>),
}

impl Ask {
    fn id(&self) -> String {
        match self {
            Ask::Approval(a) => format!("a:{}", a.id),
            Ask::Deploy(d) => format!("d:{}", d.id),
        }
    }

    fn title(&self) -> String {
        match self {
            Ask::Approval(a) => a.title.clone(),
            Ask::Deploy(d) => format!("Deploy {} to {}", or_dash(&d.template_title), or_dash(&d.environment)),
        }
    }
}

pub struct Page {
    pub tab: i32,
    pub items: Vec<Ask>,
}

impl Page {
    pub fn len(&self) -> usize {
        self.items.len()
    }
}

pub fn hint(_tab: i32) -> &'static str {
    "Each approval's own form is shown and filled here · template deploys waiting for approval are listed for administrators · the sidebar count and a notification tell you when a new approval is waiting"
}

pub fn empty(tab: i32) -> &'static str {
    if tab == 1 {
        "No approvals answered recently."
    } else {
        "Nothing is waiting for approval."
    }
}

pub fn table(tab: i32) -> ModelRc<TableColumn> {
    if tab == 1 {
        columns(&[("Approval", 340.0), ("Kind", 130.0), ("Answer", 120.0), ("By", 120.0), ("When", 150.0)])
    } else {
        columns(&[("Approval", 340.0), ("Kind", 140.0), ("Asked By", 120.0), ("Waiting", 90.0), ("Expires", 90.0)])
    }
}

pub fn setup(s: &AppState, tab: i32) {
    if tab == 0 {
        s.set_list_side_title("Choose an approval".into());
        s.set_list_side_columns(columns(&[("Detail", 130.0), ("Value", 260.0)]));
        s.set_list_side_width(420.0);
        s.set_list_side_empty("Choose an approval to see what it asks.".into());
    }
}

/// What is waiting: approvals, then template deploys (for administrators;
/// others get a refusal, which leaves them out).
pub async fn waiting(client: &Client) -> wemanageit::Result<Vec<Ask>> {
    let list: Vec<Approval> = super::list(client, "/api/approvals", &[]).await?;
    let mut out: Vec<Ask> = list.into_iter().map(|a| Ask::Approval(Box::new(a))).collect();
    // Templates are a part of their own, which standalone apps leave out.
    let deploys: Vec<TemplateDeployment> =
        if crate::nav::serves_module("templates") { super::list(client, "/api/templates/deployments", &[]).await.unwrap_or_default() } else { vec![] };
    out.extend(deploys.into_iter().filter(|d| d.state == "pending").map(|d| Ask::Deploy(Box::new(d))));
    Ok(out)
}

pub async fn fetch(client: &Client, tab: i32) -> wemanageit::Result<Page> {
    let items = if tab == 1 {
        let list: Vec<Approval> = super::list(client, "/api/approvals", &[("state", "all")]).await?;
        list.into_iter().filter(|a| a.state != "waiting").map(|a| Ask::Approval(Box::new(a))).collect()
    } else {
        waiting(client).await?
    };
    Ok(Page { tab, items })
}

fn kind(k: &str) -> (String, i32) {
    match k {
        "change" => ("Change".into(), 2),
        "deploy" => ("Template Deploy".into(), 4),
        "" => ("—".into(), 0),
        other => (title_case(other), 0),
    }
}

/// `in 4 h`, or `—` when it does not expire.
fn expires(t: &str, n: i64) -> String {
    match secs(t) {
        Some(x) if x > n => format!("in {}", span(x - n)),
        Some(_) => "Expired".into(),
        None => "—".into(),
    }
}

pub fn rows(s: &AppState, p: &Page, keep: &dyn Fn(String) -> bool, visible: &mut Vec<usize>, table: &mut Vec<TableRow>) {
    let n = now();
    if p.tab == 0 {
        s.set_list_tab_counts(super::model(vec![SharedString::from(p.items.len().to_string()), SharedString::new()]));
        s.set_approvals_count(p.items.len() as i32);
    }
    for (i, x) in p.items.iter().enumerate() {
        let (title, sub, k, by, created) = match x {
            Ask::Approval(a) => (a.title.clone(), a.source_name.clone(), kind(&a.kind), a.started_by.clone(), a.created_at.clone()),
            Ask::Deploy(d) => (x.title(), "App template".to_string(), kind("deploy"), d.requested_by.clone(), d.created_at.clone()),
        };
        if !keep(format!("{title} {sub} {} {by}", k.0)) {
            continue;
        }
        visible.push(i);
        let cells = match (p.tab, x) {
            (1, Ask::Approval(a)) => {
                let tone = if a.state == "approved" { 1 } else { 3 };
                vec![
                    cell(title, sub, 0),
                    cell(k.0, "", k.1),
                    cell(title_case(&a.state), a.message.as_str(), tone),
                    cell(or_dash(&a.responder), "", 0),
                    cell(a.resolved_at.as_deref().map(|t| when(t, n)).unwrap_or_else(|| "—".into()), "", 0),
                ]
            }
            (_, Ask::Approval(a)) => {
                vec![cell(title, sub, 0), cell(k.0, "", k.1), cell(or_dash(&by), "", 0), cell(ago(&created, n), "", 0), cell(expires(&a.expires_at, n), "", 0)]
            }
            (_, Ask::Deploy(_)) => vec![cell(title, sub, 0), cell(k.0, "", k.1), cell(or_dash(&by), "", 0), cell(ago(&created, n), "", 0), cell("—", "", 0)],
        };
        table.push(row(&x.id(), cells));
    }
}

/// The approval's own form, read from its JSON schema: a list for an
/// `enum`, a box for anything else, in `x-wmi-order`.
pub fn form_fields(form: &Value) -> Vec<Field> {
    let Some(props) = form.get("properties").and_then(Value::as_object) else { return vec![] };
    let mut keys: Vec<String> =
        form.get("x-wmi-order").and_then(Value::as_array).map(|o| o.iter().filter_map(|k| k.as_str().map(str::to_string)).collect()).unwrap_or_default();
    for k in props.keys() {
        if !keys.contains(k) {
            keys.push(k.clone());
        }
    }
    keys.iter()
        .filter_map(|k| props.get(k).map(|p| (k, p)))
        .filter(|(_, p)| p.get("readOnly").and_then(Value::as_bool) != Some(true))
        .map(|(k, p)| {
            let label = p.get("title").and_then(Value::as_str).map(str::to_string).unwrap_or_else(|| title_case(k));
            let text = |v: &Value| v.as_str().map(str::to_string).unwrap_or_else(|| if v.is_null() { String::new() } else { v.to_string() });
            let default = p.get("default").map(text).unwrap_or_default();
            match p.get("enum").and_then(Value::as_array) {
                Some(values) => {
                    let names = p.get("x-wmi-labels").or_else(|| p.get("enumNames")).and_then(Value::as_array);
                    let options: Vec<(String, String)> = values
                        .iter()
                        .enumerate()
                        .map(|(i, v)| (text(v), names.and_then(|n| n.get(i)).and_then(Value::as_str).map(str::to_string).unwrap_or_else(|| text(v))))
                        .collect();
                    let refs: Vec<(&str, &str)> = options.iter().map(|(v, l)| (v.as_str(), l.as_str())).collect();
                    let value = if default.is_empty() { options.first().map(|o| o.0.clone()).unwrap_or_default() } else { default };
                    Field::choice(k, &label, &refs, &value)
                }
                None => Field::text(k, &label, p.get("description").and_then(Value::as_str).unwrap_or(""), &default),
            }
        })
        .collect()
}

/// What was filled in, typed as the schema says.
pub fn payload(form: &Value, fields: &[Field]) -> Value {
    let props = form.get("properties").and_then(Value::as_object);
    let mut out = Map::new();
    for f in fields.iter().filter(|f| f.key != "message") {
        let ty = props.and_then(|p| p.get(&f.key)).and_then(|p| p.get("type")).and_then(Value::as_str).unwrap_or("string");
        let v = match ty {
            "integer" => f.value.trim().parse::<i64>().map(Value::from).unwrap_or(Value::Null),
            "number" => f.value.trim().parse::<f64>().map(Value::from).unwrap_or(Value::Null),
            "boolean" => Value::Bool(f.value == "true"),
            _ => Value::String(f.value.clone()),
        };
        if !v.is_null() {
            out.insert(f.key.clone(), v);
        }
    }
    Value::Object(out)
}

/// `Key: value` lines of a description as detail rows; the rest as text.
fn described(text: &str) -> (Vec<TableRow>, String) {
    let mut rows = vec![];
    let mut rest = vec![];
    for line in text.lines().map(str::trim).filter(|l| !l.is_empty()) {
        match line.split_once(": ") {
            Some((k, v)) if k.len() <= 24 && k.split(' ').count() <= 3 => rows.push(detail_row(k.trim_start_matches(['-', '*', ' ']), v, 0)),
            _ => rest.push(line),
        }
    }
    (rows, rest.join(" "))
}

/// The side pane for an approval: what it asks, and its form (returned,
/// with Message last) when you may answer it.
pub fn side(s: &AppState, x: &Ask) -> Vec<Field> {
    let n = now();
    s.set_list_side_title(x.title().into());
    let (rows, text, mut fields, can) = match x {
        Ask::Approval(a) => {
            let (mut rows, mut text) = described(&a.description);
            rows.insert(0, detail_row("Asked", &format!("by {} {} ago", or_dash(&a.started_by), ago(&a.created_at, n)), 0));
            if !a.source_name.is_empty() {
                rows.insert(0, detail_row("From", &a.source_name, 0));
            }
            if a.needs_step_up() {
                text = format!("{text} Approving asks you to Confirm It's You.").trim().to_string();
            }
            if a.disallow_self {
                text = format!("{text} You can't approve your own request.").trim().to_string();
            }
            if !a.can_respond && !a.why.is_empty() {
                text = format!("{text} {}", a.why).trim().to_string();
            }
            (rows, text, if a.can_respond { form_fields(&a.form) } else { vec![] }, a.can_respond)
        }
        Ask::Deploy(d) => (
            vec![
                detail_row("Template", &d.template_title, 0),
                detail_row("Server", &d.environment, 0),
                detail_row("Name", &d.name, 0),
                detail_row("Asked", &format!("by {} {} ago", or_dash(&d.requested_by), ago(&d.created_at, n)), 0),
            ],
            "Approving starts the deploy; its output shows on Executions.".to_string(),
            vec![],
            true,
        ),
    };
    if can {
        let who = match x {
            Ask::Approval(a) => a.started_by.clone(),
            Ask::Deploy(d) => d.requested_by.clone(),
        };
        fields.push(Field::text("message", "Message", &format!("Optional, shown to {}", or_dash(&who)), ""));
    }
    s.set_list_side_rows(crate::rows::model(rows));
    s.set_list_side_text(text.into());
    s.set_list_side_buttons(super::model(if can { vec![button("appr-reject", "Reject", false), button("appr-approve", "Approve", true)] } else { vec![] }));
    fields
}

impl App {
    fn approvals_page<R>(&self, f: impl FnOnce(&Page) -> R) -> Option<R> {
        self.with_ops(|o| match o {
            Ops::Approvals(p) => Some(f(p)),
            _ => None,
        })
        .flatten()
    }

    fn chosen_ask(&self, i: usize) -> Option<Ask> {
        self.approvals_page(|p| if p.tab == 0 { p.items.get(i).cloned() } else { None }).flatten()
    }

    /// An approval was chosen: what it asks, its form and the answers.
    pub(super) fn approvals_selected(&self, i: usize) {
        let Some(x) = self.chosen_ask(i) else { return };
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let fields = side(&s, &x);
        self.set_owned_form(&s, &x.id(), fields);
    }

    pub(super) fn approvals_action(&self, id: &str, i: Option<usize>) -> bool {
        if id != "appr-approve" && id != "appr-reject" {
            return false;
        }
        let Some(x) = i.and_then(|i| self.chosen_ask(i)) else {
            self.summary("Choose an approval first.");
            return true;
        };
        let message = self.form_value("message");
        let fields = self.ops.borrow().form.clone();
        if let Some(ui) = self.ui.upgrade() {
            let s = ui.global::<AppState>();
            s.set_list_side_buttons(ModelRc::default());
            s.set_list_side_form(ModelRc::default());
        }
        self.ops.borrow_mut().form_owner.clear();
        match (x, id) {
            (Ask::Approval(a), "appr-approve") => {
                let mut body = json!({"payload": payload(&a.form, &fields)});
                if !message.trim().is_empty() {
                    body["message"] = Value::from(message.trim());
                }
                self.request("POST", path("/api/approvals/{id}/approve", &[("id", &a.id)]), Some(body), "Approved.");
            }
            (Ask::Approval(a), _) => {
                self.request("POST", path("/api/approvals/{id}/reject", &[("id", &a.id)]), Some(json!({"message": message.trim()})), "Rejected.")
            }
            (Ask::Deploy(d), "appr-approve") => {
                self.request("POST", path("/api/templates/deployments/{id}/approve", &[("id", &d.id)]), None, "Approved; the deploy is starting.")
            }
            (Ask::Deploy(d), _) => {
                self.request("POST", path("/api/templates/deployments/{id}/reject", &[("id", &d.id)]), Some(json!({"note": message.trim()})), "Rejected.")
            }
        }
        true
    }

    /// Looks for approvals waiting (every minute): updates the sidebar's
    /// count and raises a notification for each new one. The first look
    /// after connecting only remembers what is there.
    pub fn poll_approvals(&self) {
        let Some(client) = self.client() else { return };
        // Workspace Home's count: invitations waiting, as the web's sidebar.
        // Invitations belong to workspaces, and approvals to their own part:
        // standalone apps without them make neither call.
        if crate::nav::serves_module("workspaces") {
            let c = client.clone();
            self.rt.spawn(async move {
                let Ok(v) = c.call("GET", "/api/invitations", &[], None).await else { return };
                let n = v.as_array().map_or(0, |a| a.len()) as i32;
                crate::on_ui(move |_, ui| ui.global::<AppState>().set_invitations_count(n));
            });
        }
        if !crate::nav::serves_module("approvals") {
            return;
        }
        self.rt.spawn(async move {
            let Ok(list) = waiting(&client).await else { return };
            crate::on_ui(move |app, ui| {
                ui.global::<AppState>().set_approvals_count(list.len() as i32);
                let fresh: Vec<Ask> = {
                    let mut ops = app.ops.borrow_mut();
                    let first = ops.seen_approvals.is_none();
                    let seen = ops.seen_approvals.get_or_insert_with(HashSet::new);
                    let fresh: Vec<Ask> = list.into_iter().filter(|x| seen.insert(x.id())).collect();
                    if first {
                        vec![]
                    } else {
                        fresh
                    }
                };
                for x in fresh.iter().take(3) {
                    let body = match x {
                        Ask::Approval(a) => format!("{} · asked by {}", title_case(&a.kind), or_dash(&a.started_by)),
                        Ask::Deploy(d) => format!("Template deploy · asked by {}", or_dash(&d.requested_by)),
                    };
                    let open = || {
                        crate::on_ui(|app, ui| {
                            let _ = ui.show();
                            app.choose_section(Section::Approvals);
                        })
                    };
                    wmi_desktop_platform::notify::show(&format!("Approval Waiting: {}", x.title()), &body, Some(Box::new(open)));
                }
            });
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn builds_the_form_from_its_schema() {
        let form = json!({"type": "object", "x-wmi-order": ["pass", "note"], "properties": {
            "note": {"type": "string", "title": "Note"},
            "pass": {"type": "integer", "title": "Pass valid for", "enum": [60, 120], "x-wmi-labels": ["1 hour", "2 hours"], "default": 120}
        }});
        let mut f = form_fields(&form);
        assert_eq!((f[0].label.as_str(), f[0].labels[1].as_str(), f[0].value.as_str()), ("Pass valid for", "2 hours", "120"));
        assert_eq!(f[1].key, "note");
        f[1].value = "ok".into();
        f.push(Field::text("message", "Message", "", "hi"));
        assert_eq!(payload(&form, &f), json!({"pass": 120, "note": "ok"}));
        let (rows, rest) = described("Resource: docker-01\nFreeze: Weekend freeze (block)\nDisk is full.");
        assert_eq!((rows.len(), rest.as_str()), (2, "Disk is full."));
        assert_eq!(expires("", 0), "—");
    }
}
