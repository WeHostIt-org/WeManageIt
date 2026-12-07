//! The Compose Stacks page's dialogs, on the shared form layer:
//! Details, the action confirmations, Pull Images, Move, Shared Values,
//! Adopt Running Directories, Import Project and the OpenBao picker.

use serde_json::{json, Value};

use super::{env_name, set_choice, view, View};
use crate::forms::{Field, Form, Kind};
use crate::App;

fn s(v: &Value, k: &str) -> String {
    v[k].as_str().unwrap_or_default().to_string()
}

fn note(key: &'static str, label: &str, hint: &str) -> Field {
    let mut f = Field::new(key, label, Kind::Note);
    f.hint = hint.into();
    f
}

fn fields_after(f: &mut Form, more: Vec<Field>) {
    f.fields.extend(more);
}

fn opts(list: &[(&str, &str)]) -> Vec<(String, String)> {
    list.iter().map(|(a, b)| (a.to_string(), b.to_string())).collect()
}

fn checks(key: &'static str, label: &str, o: Vec<(String, String)>, on: &[String]) -> Field {
    let mut f = Field::new(key, label, Kind::Checks(o.clone()));
    f.picked = o.iter().map(|(v, _)| on.contains(v)).collect();
    f
}

fn picked(f: &Form, label: &str) -> Vec<String> {
    match f.get(label) {
        Some(x) => match &x.kind {
            Kind::Checks(o) => o.iter().zip(&x.picked).filter(|(_, p)| **p).map(|(o, _)| o.0.clone()).collect(),
            _ => vec![],
        },
        None => vec![],
    }
}

/// Details · {name}: the description, tags and quick links.
pub fn details_form(x: &Value, r: Option<&Value>) -> Form {
    resource_details_form("stack", x, r)
}

/// A resource's details (the web's DetailsEditor) for any kind of
/// resource: a Stack, a checkout, an image build.
pub fn resource_details_form(kind: &str, x: &Value, r: Option<&Value>) -> Form {
    let r = r.cloned().unwrap_or(json!({}));
    let mut fields = vec![
        Field::new("description", "Description", Kind::Multi).hint("Up to 500 characters.").value(&s(&r, "description")),
        Field::text("", "Tags")
            .hint("Comma separated, up to 20.")
            .value(&r["tags"].as_array().into_iter().flatten().filter_map(Value::as_str).collect::<Vec<_>>().join(", ")),
        note("", "Quick links", ""),
    ];
    fields[0].rows = 3;
    for l in r["links"].as_array().into_iter().flatten() {
        fields.extend(link_row(&s(l, "title"), &s(l, "url")));
    }
    let mut add = note("_add", "", "");
    add.button = "+  Add Link".into();
    add.across = true;
    fields.push(add);
    let mut f = Form::new(
        "stk-details",
        &format!("Details · {}", s(x, "name")),
        "PUT",
        format!("/api/resources/{kind}/{}", crate::search::encode(&s(x, "id"))),
        fields,
    );
    f.done = "Details saved.".into();
    f.submit = "Save Details".into();
    f.valid_len();
    f.shape = |f, b| {
        let tags: Vec<Value> =
            f.get("Tags").map(|x| x.value.split(',').map(str::trim).filter(|t| !t.is_empty()).take(20).map(|t| json!(t)).collect()).unwrap_or_default();
        let mut links = vec![];
        for (i, x) in f.fields.iter().enumerate() {
            if x.label == "Link title" {
                let url = f.fields.get(i + 1).map(|y| y.value.trim().to_string()).unwrap_or_default();
                if !url.is_empty() {
                    links.push(json!({"title": x.value.trim(), "url": url}));
                }
            }
        }
        b["tags"] = json!(tags);
        b["links"] = json!(links);
    };
    f.press = |f, i, _| {
        if f.fields[i].key == "_add" {
            f.fields.splice(i..i, link_row("", ""));
        } else if f.fields[i].label == "Link address" {
            f.fields.drain(i - 1..i + 1);
        }
    };
    f
}

fn link_row(title: &str, url: &str) -> [Field; 2] {
    let mut t = Field::text("", "Link title").value(title).placeholder("Runbook").half();
    t.across = true;
    let mut a = Field::text("", "Link address").value(url).placeholder("https://").half();
    a.button = "Remove Link".into();
    a.across = true;
    [t, a]
}

impl Form {
    /// Keeps a description to the web's 500 characters.
    fn valid_len(&mut self) {
        if let Some(d) = self.field("description") {
            d.valid = Some((|t| t.chars().count() <= 500, "Use at most 500 characters."));
        }
    }
}

/// The script a Stack runs for an action instead of Compose (deploy,
/// update, pull, stop, down), as Core picks it.
pub fn script_of(x: &Value, action: &str) -> Option<String> {
    let c: wmi_desktop_core::models::StackConfiguration = serde_json::from_value(x["configuration"].clone()).ok()?;
    c.script(action).map(|sc| sc.command.clone())
}

/// The notice that names the script an action runs.
fn script_notice(before: &str, command: &str) -> Field {
    let mut n = note("_script", "", &format!("{before} the Stack's script instead of Compose: {command}"));
    n.item = 15;
    n
}

/// Run Compose {action}? as the web asks it.
pub fn confirm_form(x: &Value, action: &str, service: Option<&str>) -> Form {
    let title = match service {
        Some(sv) => format!("Run Compose {action} for {sv}?"),
        None => format!("Run Compose {action}?"),
    };
    let text = match (action, service) {
        (_, Some(sv)) => format!("This {action} targets only {sv}. Service deployment does not start dependencies or remove project orphans."),
        ("down", _) => "This removes this project’s containers and networks. Named volumes are preserved.".to_string(),
        ("deploy", _) => "This applies the saved definition and may recreate services or remove orphan containers in this project.".to_string(),
        _ => "This changes the state of the existing services in this project.".to_string(),
    };
    let mut fields = vec![];
    // The web's second paragraph, under the first.
    let mut text = text;
    if action == "deploy" {
        text.push_str("\n\n");
        text.push_str(
            "Core first asks each image's registry for its latest version and pulls the images that have a newer one. Images that are already the latest, pinned by digest or whose registry cannot be reached are used as they are on the Server.",
        );
    }
    // A whole-Stack Deploy, Stop or Down that runs a script names it.
    if service.is_none() && matches!(action, "deploy" | "stop" | "down") {
        if let Some(cmd) = script_of(x, action) {
            fields.push(script_notice("Runs", &cmd));
        }
    }
    // The web asks what else is affected, except to start or for one service.
    if action != "start" && service.is_none() {
        fields.extend(crate::impact::fields());
    }
    let mut f = Form::new("stk-confirm", &title, "POST", "", fields);
    f.intro = text;
    f.submit = format!("Confirm {action}");
    f.ready = crate::impact::ready;
    f.data = json!({"id": s(x, "id"), "action": action, "service": service.unwrap_or_default()});
    f.local = Some(|app, _| {
        let data = app.form.borrow().as_ref().map(|f| f.data.clone()).unwrap_or(Value::Null);
        app.close_form();
        let v = view();
        let Some(x) = super::stack(&v, &s(&data, "id")).cloned() else { return };
        let action = s(&data, "action");
        let sv = s(&data, "service");
        let services = if sv.is_empty() { json!([]) } else { json!([sv]) };
        let label = match action.as_str() {
            "down" => "Tear Down".to_string(),
            a => format!("{}{}", a[..1].to_uppercase(), &a[1..]),
        };
        app.stk_run(&x, &action, json!({"services": services}), &label);
    });
    f
}

/// Pull Images for {name}.
pub fn pull_form(x: &Value, v: &View, service: Option<&str>) -> Form {
    let server = env_name(v, &s(x, "environmentId"));
    let mut names: Vec<String> = x["services"].as_array().into_iter().flatten().map(|sv| s(sv, "name")).collect();
    names.sort();
    let mut fields = vec![];
    if names.len() > 1 {
        let on: Vec<String> = match service {
            Some(sv) => vec![sv.to_string()],
            None => names.clone(),
        };
        fields.push(checks("", "Services", names.iter().map(|n| (n.clone(), n.clone())).collect(), &on));
    }
    let mut f = Form::new("stk-pull", &format!("Pull Images for {}", s(x, "name")), "POST", "", fields);
    f.intro = format!(
        "Pulls the images of {} on {server} again, including tags such as latest that already have an image there. Running containers keep their image until they are recreated.",
        if service.is_some() || names.len() <= 1 { "the chosen services" } else { "every service" }
    );
    if service.is_none() && names.len() <= 1 {
        f.intro = f.intro.replace("the chosen services", "every service");
    }
    // With every service chosen, a Stack whose Update or Pull is a script
    // names it (the web's PullImages).
    if let Some(cmd) = script_of(x, "update") {
        f.fields.push(script_notice("Pull and Redeploy runs", &cmd));
    }
    if let Some(cmd) = script_of(x, "pull") {
        f.fields.push(script_notice("Pull Images runs", &cmd));
    }
    f.adjust = |f| {
        let all = f.get("Services").is_none_or(|x| !x.picked.contains(&false));
        for x in f.fields.iter_mut().filter(|x| x.key == "_script") {
            x.hidden = !all;
        }
    };
    // The web asks what a redeploy of every service affects.
    if service.is_none() {
        fields_after(&mut f, crate::impact::fields());
    }
    f.submit = "Pull Images".into();
    f.lead = super::pull::DOWNLOAD;
    f.buttons = vec![("stk-pull-redeploy", "Pull and Redeploy".into())];
    f.button_leads = vec![super::pull::UPLOAD];
    f.buttons_right = true;
    f.data = json!({"id": s(x, "id"), "all": names});
    f.press = super::pull::toggle;
    f.local = Some(|app, _| {
        let recreate = app.form.borrow().as_ref().is_some_and(|f| f.data["recreate"].as_array().is_some_and(|a| !a.is_empty()));
        if recreate {
            app.stk_recreate();
        } else {
            app.stk_pull(false);
        }
    });
    (f.adjust)(&mut f);
    f
}

/// Move {name}: where to, and what the move will do.
pub fn move_form(x: &Value, v: &View) -> Form {
    let choices: Vec<(String, String)> = v.envs.iter().filter(|e| e["id"] != x["environmentId"]).map(|e| (s(e, "id"), s(e, "name"))).collect();
    let fields = if choices.is_empty() {
        vec![note("", "", "Connect another Docker environment to move this to.")]
    } else {
        vec![
            Field::new("destination", "Move to", Kind::Select(choices)).hint(
                "It is stopped here, created there with the same configuration, its data is copied, and it starts there. Expect downtime while data is copied.",
            ),
            note("_plan", "", "Checking both Servers…"),
        ]
    };
    let mut f = Form::new("stk-move", &format!("Move {}", s(x, "name")), "POST", "/api/moves", fields);
    f.wide = true;
    f.submit = "Move".into();
    // Lucide's arrow-left-right, as the web's Move.
    f.lead = "M8 3 4 7l4 4 M4 7h16 M16 21l4-4-4-4 M20 17H4";
    f.base = json!({"kind": "stack", "id": s(x, "id")});
    f.data = json!({"plan": null, "for": ""});
    f.ready = |f| f.data["plan"].is_object() && f.data["plan"]["blockers"].as_array().is_none_or(Vec::is_empty) && !f.busy;
    f.watch = Some(|app| app.stk_move_plan());
    f.shape = |f, b| {
        b["removeSource"] = json!(f.get("_remove").is_some_and(|x| x.on));
    };
    f.answer = Some(|v| {
        set_choice(|c| c.output = "Execution queued. Progress is available in Executions.".into());
        Ok(format!("Move queued{}.", v["id"].as_str().map(|i| format!(" (execution {i})")).unwrap_or_default()))
    });
    f
}

/// The plan's parts as rows under Move to.
fn plan_fields(p: &Value) -> Vec<Field> {
    let mut out = vec![];
    let src = s(&p["source"], "name");
    let dst = s(&p["destination"], "name");
    let blockers: Vec<String> = p["blockers"].as_array().into_iter().flatten().filter_map(|x| x.as_str().map(str::to_string)).collect();
    if !blockers.is_empty() {
        out.push(note("_plan", "This move cannot run yet:", &blockers.iter().map(|b| format!("•  {b}")).collect::<Vec<_>>().join("\n")));
    }
    let ctrs = p["containers"].as_array().cloned().unwrap_or_default();
    let n = format!("({})", ctrs.len());
    out.push(Field::line("_plan", &[(&format!("Containers on {src}"), 5), (&n, 4)]));
    if ctrs.is_empty() {
        out.push(Field::line("_plan", &[(&format!("Nothing runs on {src}; only the definition moves."), 4)]));
    }
    for c in &ctrs {
        let state = s(c, "state");
        out.push(Field::line("_plan", &[(&s(c, "name"), 1), (&s(c, "image"), 3), (&state, if state == "running" { 11 } else { 10 })]));
    }
    let mut data: Vec<(String, bool, String)> = vec![];
    for x in p["volumes"].as_array().into_iter().flatten() {
        let name = s(x, "name");
        let label = if name.len() == 64 { format!("anonymous volume at {}", s(x, "target")) } else { name };
        data.push((
            label,
            x["copy"] == true,
            format!("→ {}{}", s(x, "target"), if s(x, "reason").is_empty() { String::new() } else { format!(" · {}", s(x, "reason")) }),
        ));
    }
    for x in p["binds"].as_array().into_iter().flatten() {
        data.push((
            s(x, "source"),
            x["copy"] == true,
            format!("→ {}{}", s(x, "target"), if s(x, "reason").is_empty() { String::new() } else { format!(" · {}", s(x, "reason")) }),
        ));
    }
    if !data.is_empty() {
        out.push(Field::line("_plan", &[("Data", 5)]));
        for (label, copy, detail) in &data {
            out.push(Field::line("_plan", &[(if *copy { "Copied" } else { "Not copied" }, if *copy { 11 } else { 12 }), (label, 2), (detail, 4)]));
        }
    }
    let nets = p["networks"].as_array().cloned().unwrap_or_default();
    if !nets.is_empty() {
        out.push(Field::line("_plan", &[("Networks", 5)]));
        for n in &nets {
            let what = match n["action"].as_str() {
                Some("create") => "Created on the destination",
                Some("exists") => "Already there",
                _ => "Created by Compose",
            };
            out.push(Field::line("_plan", &[(&s(n, "name"), 2), (what, 4)]));
        }
    }
    let ports: Vec<String> = p["ports"].as_array().into_iter().flatten().filter_map(|x| x.as_str().map(str::to_string)).collect();
    if !ports.is_empty() {
        out.push(Field::line("_plan", &[(&format!("Published ports on {dst}:"), 0), (&ports.join(", "), 2)]));
    }
    let warns: Vec<String> = p["warnings"].as_array().into_iter().flatten().filter_map(|x| x.as_str().map(str::to_string)).collect();
    if !warns.is_empty() {
        out.push(note("_plan", "", &warns.iter().map(|w| format!("•  {w}")).collect::<Vec<_>>().join("\n")));
    }
    let mut rm = Field::new(
        "_remove",
        &format!("Remove the containers from {src} once it runs on {dst}. Otherwise they are kept stopped. Volumes on {src} are always kept."),
        Kind::Check,
    );
    rm.on = true;
    out.push(rm);
    out
}

/// Shared Variables and Secrets, as the web's: the values (secrets never
/// shown) with Edit and Delete, then New Shared Value (or Update Value for
/// the one being edited) under them. Saving keeps the dialog open with the
/// list read again. Deleting a value is permanent: the browser does it.
pub fn shared_form(values: &[Value], x: Option<&Value>) -> Form {
    let mut fields: Vec<Field> = vec![];
    if values.is_empty() {
        fields.push(note("", "", "No shared values yet."));
    }
    for v in values {
        let mut n = note("_value", &s(v, "name"), "");
        if v["reference"] == true {
            n.hint = "OpenBao reference · ".into();
            n.tag = s(v, "value");
        } else if v["secret"] == true {
            n.hint = "Secret · value hidden".into();
        } else {
            n.hint = s(v, "value");
        }
        n.button = "Edit".into();
        n.button2 = "Delete".into();
        n.item = 1;
        fields.push(n);
    }
    let editing = x.is_some();
    let x = x.cloned().unwrap_or(json!({}));
    let kind = if x["reference"] == true {
        "reference"
    } else if x["secret"] == false {
        "variable"
    } else {
        "secret"
    };
    let mut head = note("_head", if editing { "Update Value" } else { "New Shared Value" }, "");
    head.item = 2;
    fields.push(head);
    // Unmarked as the web's; Save waits until it has a name.
    let mut name = Field::text("", "Shared value name")
        .value(&s(&x, "name"))
        .valid(valid_name, "Use letters, digits and underscores, starting with a letter or underscore (up to 128).");
    name.disabled = editing;
    let mut t = Field::new(
        "",
        "Value type",
        Kind::Select(opts(&[
            ("secret", "Secret (hidden after saving)"),
            ("variable", "Variable (visible to administrators)"),
            ("reference", "OpenBao reference (read from OpenBao when used)"),
        ])),
    );
    t.choose(kind);
    let mut reference = Field::text("", "Reference")
        .placeholder("bao://secret/web/db#password")
        .hint("bao://<mount>/<path>#<key>, read from the default OpenBao or Vault backend each time the value is used.")
        .value(if kind == "reference" { x["value"].as_str().unwrap_or_default() } else { "" })
        .valid(|t| t.trim().starts_with("bao://"), "Use a bao:// reference.");
    // The web's picker and test under the box.
    reference.button = "Choose OpenBao Secret".into();
    reference.button2 = "Test Reference".into();
    let mut value = Field::new("", "Shared value", Kind::Multi).value(if kind == "variable" { x["value"].as_str().unwrap_or_default() } else { "" });
    value.rows = 4;
    if editing && kind == "secret" {
        value.hint = "Leave blank to retain the stored secret.".into();
    }
    fields.extend([name, t, reference, value]);
    let mut f = Form::new("stk-shared", "Shared Variables and Secrets", "PUT", format!("/api/shared-values/{}", crate::search::encode(&s(&x, "name"))), fields);
    f.intro = "Workspace values for container environments, Compose interpolation, and build configuration. Changes affect future submissions; accepted jobs keep their snapshots. Stored secret values are never returned here.".into();
    f.wide = true;
    f.submit = "Save Shared Value".into();
    f.cancel = String::new();
    f.done = "Shared value saved.".into();
    f.stay = true;
    if editing {
        f.buttons = vec![("stk-shared-new", "New Value".into())];
    }
    f.base = json!({"version": x["version"].as_i64().unwrap_or(0)});
    f.data = json!({"values": values, "editing": editing});
    let shown = |f: &mut Form| {
        let kind = f.get("Value type").map(|x| x.choice().to_string()).unwrap_or_default();
        if let Some(r) = f.field("Reference") {
            r.hidden = kind != "reference";
        }
        if let Some(v) = f.field("Shared value") {
            v.hidden = kind == "reference";
        }
    };
    shown(&mut f);
    // Unmarked as the web's: Save waits for a name, and a reference when it is one.
    f.ready = |f| {
        let named = f.get("Shared value name").is_some_and(|x| !x.value.trim().is_empty());
        let reference = f.get("Value type").is_some_and(|x| x.choice() == "reference");
        named && (!reference || f.get("Reference").is_some_and(|x| !x.value.trim().is_empty()))
    };
    f.saved = Some(|app| app.stk_shared());
    f.keep = true;
    f.act = Some(|app, i, which| {
        let is_row = app.form.borrow().as_ref().is_some_and(|f| f.fields[i].key == "_value");
        if !is_row {
            // The Reference box's Choose OpenBao Secret and Test Reference.
            return if which == 0 { app.open_form(reference_form()) } else { app.stk_bao_test() };
        }
        let (row, values) = {
            let slot = app.form.borrow();
            let Some(f) = slot.as_ref() else { return };
            let name = f.fields[i].label.clone();
            let values = f.data["values"].as_array().cloned().unwrap_or_default();
            (values.iter().find(|x| x["name"] == name.as_str()).cloned(), values)
        };
        let Some(row) = row else { return };
        app.close_form();
        if which == 1 {
            return app.open_browser("/#Compose%20stacks");
        }
        app.open_form(shared_form(&values, Some(&row)));
    });
    f.adjust = |f| {
        let kind = f.get("Value type").map(|x| x.choice().to_string()).unwrap_or_default();
        if let Some(r) = f.field("Reference") {
            r.hidden = kind != "reference";
        }
        if let Some(v) = f.field("Shared value") {
            v.hidden = kind == "reference";
        }
        // The path follows the name of a new value.
        if f.data["editing"] != true {
            let n = f.get("Shared value name").map(|x| x.value.trim().to_string()).unwrap_or_default();
            f.path = format!("/api/shared-values/{}", crate::search::encode(&n));
        }
    };
    f.shape = |f, b| {
        let kind = f.get("Value type").map(|x| x.choice().to_string()).unwrap_or_default();
        b["secret"] = json!(kind != "variable");
        b["reference"] = json!(kind == "reference");
        let v = if kind == "reference" { f.get("Reference").map(|x| x.value.trim().to_string()) } else { f.get("Shared value").map(|x| x.value.clone()) }
            .unwrap_or_default();
        // An empty secret keeps the stored one.
        if !(kind == "secret" && v.is_empty() && f.data["editing"] == true) {
            b["value"] = json!(v);
        }
    };
    f
}

fn valid_name(t: &str) -> bool {
    let mut c = t.chars();
    t.len() <= 128 && c.next().is_some_and(|x| x.is_ascii_alphabetic() || x == '_') && c.all(|x| x.is_ascii_alphanumeric() || x == '_')
}

/// Adopt Running Directories: what reading the Stacks' containers found.
pub fn adopt_form(rows: Option<&[Value]>, applied: bool) -> Form {
    let mut fields = vec![];
    let mut n = 0;
    match rows {
        None => fields.push(note("", "", "Reading the Stacks' containers…")),
        Some([]) => fields.push(note("", "", "No Git Stacks.")),
        Some(list) => {
            let mut t = Field::new("_adopt", "", Kind::Note);
            t.table_head = ["Stack", "Working directory", "Outcome"].map(String::from).to_vec();
            // The directory in mono.
            t.rows = 0b10;
            for x in list {
                // Core's outcomes (found only before applying).
                let outcome = match x["outcome"].as_str().unwrap_or_default() {
                    "found" => {
                        n += 1;
                        "Will be recorded"
                    }
                    "set" => "Recorded",
                    "unchanged" => "Already set",
                    "none" => "No containers",
                    _ => "Not recorded",
                };
                let dir = s(x, "workingDirectory");
                let msg = s(x, "message");
                t.table.push(vec![
                    s(x, "name"),
                    if dir.is_empty() { "—".into() } else { dir },
                    if msg.is_empty() { outcome.to_string() } else { format!("{outcome}\n{msg}") },
                ]);
            }
            fields.push(t);
        }
    }
    let mut f = Form::new("stk-adopt", "Adopt Running Directories", "POST", "/api/stacks/working-directories", fields);
    f.intro = "Git Stacks adopted from another tool keep running Compose in the directory their containers already run from, so relative bind mounts such as ./data keep their data. Each Server's agent must allow those directories with WMI_STACK_DIRS before they deploy: Komodo runs Stacks in /etc/komodo/stacks, and Stacks from linked repositories in /etc/komodo/repos. Allow the directories listed below, with install.sh --update-options --stack-dirs.".into();
    f.wide = true;
    f.base = json!({"apply": true});
    f.submit = if applied || n == 0 { String::new() } else { format!("Record {n} {}", if n == 1 { "Directory" } else { "Directories" }) };
    f.cancel = if applied { "Close".into() } else { "Cancel".into() };
    f.loading = rows.is_none();
    f.stay = true;
    f.answer = Some(|v| {
        let n = v.as_array().map_or(0, |a| a.iter().filter(|x| x["outcome"] == "set").count());
        Ok(format!("{n} {} recorded.", if n == 1 { "directory" } else { "directories" }))
    });
    f
}

/// The title of the projects a Server runs that are not Stacks yet.
pub const IMPORT_TITLE: &str = "Compose Projects Not Managed Yet";

/// Compose Projects Not Managed Yet: the projects on the Server, each with
/// Take Over (adopt it where it runs) and Supply Definition (import it with
/// a Compose definition given here).
pub fn import_form(env: &str, server: &str, projects: Option<&[Value]>, taken: &[String]) -> Form {
    let mut fields = vec![];
    match projects {
        None => fields.push(note("", "", "Loading…")),
        Some([]) => fields.push(note("", "", "No projects found.")),
        Some(list) => {
            for p in list {
                let name = s(p, "name");
                let sv = p["services"].as_i64().unwrap_or(0);
                let ct = p["containers"].as_i64().unwrap_or(0);
                let tool = s(p, "tool");
                let from = if tool.is_empty() { String::new() } else { format!(" · from {tool}") };
                let mut n = note(
                    "_project",
                    &name,
                    &format!("{sv} service{} · {ct} container{}{from}", if sv == 1 { "" } else { "s" }, if ct == 1 { "" } else { "s" }),
                );
                // The web rules the list off from its words above.
                n.item = if fields.is_empty() { 4 } else { 1 };
                if taken.contains(&name) {
                    n.button = "Already a Stack".into();
                    n.button_off = 1;
                    fields.push(n);
                    continue;
                }
                n.button = "Take Over".into();
                fields.push(n);
                let mut d = note("_define", "", "Or import it with a Compose definition you give.").placeholder(&name);
                d.button = "Supply Definition".into();
                fields.push(d);
            }
        }
    }
    let mut f = Form::new("stk-import", IMPORT_TITLE, "POST", "", fields);
    f.intro = format!("Compose projects running on {server}.");
    f.data = json!({"env": env});
    f.submit = String::new();
    f.cancel = String::new();
    f.act = Some(|app, i, _| {
        let (key, name, env) = app
            .form
            .borrow()
            .as_ref()
            .map(|f| {
                let x = &f.fields[i];
                (x.key, if x.key == "_define" { x.placeholder.clone() } else { x.label.clone() }, s(&f.data, "env"))
            })
            .unwrap_or_default();
        if key == "_project" {
            return app.open_form(take_over_form(&env, &name));
        }
        app.close_form();
        set_choice(|c| {
            c.selected.clear();
            c.import = name;
            c.form_for = None;
        });
        app.drop_forms();
        app.redraw_stacks();
    });
    f
}

/// Take Over: saves a running Compose project as a Stack where it runs,
/// with its files, env files and directory, as the web's dialog does.
pub fn take_over_form(env: &str, project: &str) -> Form {
    let path = format!("/api/environments/{}/compose-projects/{}/take-over", crate::search::encode(env), crate::search::encode(project));
    let mut f = Form::new("stk-takeover", &format!("Take Over {project}?"), "POST", path, vec![]);
    f.intro = format!("Saves {project} as a Stack where it runs, with its Compose files, env files and directory. No file is moved or rewritten and no container is recreated until you deploy it. The Server must allow the project's directory with WMI_STACK_DIRS before the Stack runs Compose there. If another tool such as Komodo or Portainer still manages it, stop managing it there, or it can recreate the containers.");
    f.submit = "Take Over".into();
    f.base = json!({});
    f.done = format!("{project} is now a Stack.");
    f.answer = Some(taken_over);
    f.saved = Some(|app| app.stk_scripts_after_take_over());
    f
}

/// The Stack the last Take Over saved, for the scripts it may find.
static TAKEN: std::sync::Mutex<String> = std::sync::Mutex::new(String::new());

/// Core's answer to Take Over: the new Stack's id is kept for the scripts
/// found in its directory.
pub fn taken_over(v: &Value) -> Result<String, String> {
    if let Ok(mut t) = TAKEN.lock() {
        *t = s(v, "id");
    }
    Ok(format!("{} is now a Stack.", v["plan"]["project"].as_str().filter(|p| !p.is_empty()).unwrap_or("The project")))
}

/// After Take Over: the scripts found in the project's directory, as the
/// web's dialog lists them. None is turned on; None when none was found.
pub fn scripts_found_form(v: &Value) -> Option<Form> {
    let list: Vec<&Value> = v["suggestions"].as_array().into_iter().flatten().collect();
    if list.is_empty() {
        return None;
    }
    let mut fields = vec![];
    for x in list {
        let action = s(x, "action");
        let label = super::settings::COMMAND_ACTIONS.iter().find(|(k, _)| *k == action).map_or(action.as_str(), |(_, l)| l);
        let mut n = note("", label, "");
        n.item = 1;
        n.tag = s(x, "command");
        fields.push(n);
    }
    fields.push(note("", "", "To use one, open the Stack's Settings and choose Script under Commands. Until then every action uses Compose."));
    let project = s(v, "project");
    let mut f = Form::new("stk-scripts", "Scripts Found", "GET", "", fields);
    f.intro = if project.is_empty() { "Found scripts:".into() } else { format!("Found {project}'s scripts:") };
    f.submit = String::new();
    f.cancel = "Close".into();
    Some(f)
}

/// Choose an OpenBao Secret: browse the default backend's folders and
/// secrets, pick a key, or type a reference; Use Reference adds a
/// KEY=bao://… line to the Stack's .env.
/// Lucide's key-round, as the web's New Secret.
const KEY_ICON: &str = "M2.586 17.414A2 2 0 0 0 2 18.828V21a1 1 0 0 0 1 1h3a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h1a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h.172a2 2 0 0 0 1.414-.586l.814-.814a6.5 6.5 0 1 0-4-4z M16.5 7.5a.5.5 0 1 0 0-1 .5.5 0 0 0 0 1";

pub fn reference_form() -> Form {
    let mut f = Form::new("stk-bao", "Choose an OpenBao Secret", "POST", "", vec![note("_backend", "", "Looking for the default backend…")]);
    f.wide = true;
    f.submit = "Use Reference".into();
    f.data = json!({"backend": null, "folder": null, "secret": "", "keys": null, "mode": "browse"});
    f.ready = |f| reference_of(f).starts_with("bao://");
    f.buttons = vec![("stk-bao-test", "Test Reference".into())];
    f.buttons_mid = vec![("stk-bao-new", "New Secret".into(), KEY_ICON)];
    f.local = Some(|app, _| {
        let r = app.form.borrow().as_ref().map(reference_of).unwrap_or_default();
        app.close_form();
        if let Some(f) = app.form.borrow_mut().as_mut() {
            if let Some(env) = f.field("configuration.envFile") {
                env.value = append_reference(&env.value, &r);
            } else if f.title == "Shared Variables and Secrets" {
                // A shared value's reference is the one chosen.
                if let Some(x) = f.field("Reference") {
                    x.value = r.clone();
                }
            }
        }
        app.form_paint(true);
        app.stk_watch();
    });
    f.watch = Some(|app| app.stk_bao_watch());
    // A folder's path, a folder or a secret pressed: open it.
    f.act = Some(|app, i, which| {
        if let Some(f) = app.form.borrow_mut().as_mut() {
            let x = &f.fields[i];
            let path = s(&f.data["folder"], "path");
            let go = match x.key {
                "_crumbs" => {
                    let crumbs: Vec<&str> = path.split('/').filter(|c| !c.is_empty()).collect();
                    let upto = which / 2;
                    (upto < crumbs.len()).then(|| json!({"what": "browse", "path": crumbs[..=upto].join("/")}))
                }
                "_item" => match x.value.split_once(':') {
                    Some(("f", n)) => Some(json!({"what": "browse", "path": format!("{path}/{n}")})),
                    Some(("s", n)) => {
                        f.data["typed"] = json!("");
                        Some(json!({"what": "keys", "path": format!("{path}/{n}")}))
                    }
                    _ => None,
                },
                _ => None,
            };
            if let Some(g) = go {
                f.data["go"] = g;
            }
        }
        app.stk_bao_watch();
    });
    f
}

fn reference_of(f: &Form) -> String {
    f.get("Reference").map(|x| x.value.trim().to_string()).unwrap_or_default()
}

/// The web's appendReference: KEY=<reference>, named after the secret's
/// last folder and key.
pub fn append_reference(env: &str, r: &str) -> String {
    let t = r.trim().trim_start_matches("bao://");
    let (path, key) = t.split_once('#').unwrap_or((t, "value"));
    let key = if key.is_empty() { "value" } else { key };
    let last = path.trim_end_matches('/').rsplit('/').next().filter(|x| !x.is_empty()).unwrap_or("SECRET");
    let mut name: String = (if key == "value" { last.to_string() } else { format!("{last}_{key}") })
        .to_uppercase()
        .chars()
        .map(|c| if c.is_ascii_alphanumeric() || c == '_' { c } else { '_' })
        .collect();
    if name.starts_with(|c: char| c.is_ascii_digit()) {
        name.insert(0, '_');
    }
    let sep = if env.is_empty() || env.ends_with('\n') { "" } else { "\n" };
    format!("{env}{sep}{name}={}\n", r.trim())
}

/// The reference the picker shows: the one typed, or the chosen secret's.
fn shown_reference(d: &Value) -> String {
    let typed = s(d, "typed");
    if !typed.is_empty() {
        return typed;
    }
    let secret = s(d, "secret");
    if secret.is_empty() {
        return String::new();
    }
    let key = s(d, "key");
    format!("bao://{secret}#{}", if key.is_empty() { "value" } else { key.as_str() })
}

/// The picker's rows from what it has read.
fn reference_fields(d: &Value) -> Vec<Field> {
    let mut out = vec![];
    let b = &d["backend"];
    if b.is_null() {
        out.push(note("_backend", "", "Looking for the default backend…"));
    } else if b["available"] != true {
        let m = s(b, "message");
        out.push(note(
            "_backend",
            "",
            &format!(
                "{} An administrator sets one in Integrations › Shared configuration › Secret Backends, or installs the OpenBao add-on.",
                if m.is_empty() { "There is no default OpenBao or Vault backend.".to_string() } else { m }
            ),
        ));
    } else {
        let mut said = format!(
            "{}{}",
            if b["managed"] == true { "(the OpenBao add-on)" } else { "" },
            if s(b, "prefix").is_empty() { String::new() } else { format!("; this workspace may use secrets under {}/", s(b, "prefix")) }
        );
        if said.is_empty() {
            said = " ".into();
        }
        out.push(Field::line("_backend", &[("", 23), ("Reads from", 4), (&s(b, "name"), 1), (&said, 4)]));
        // The web's browser: the folder's path to step back up, then its
        // folders and secrets, then the chosen secret's key, in one box.
        let folder = &d["folder"];
        let path = s(folder, "path");
        let mut rows: Vec<Field> = vec![];
        let crumbs: Vec<String> = path.split('/').filter(|x| !x.is_empty()).map(str::to_string).collect();
        if !crumbs.is_empty() {
            let mut pieces: Vec<(&str, i32)> = vec![];
            for (i, c) in crumbs.iter().enumerate() {
                if i > 0 {
                    pieces.push(("›", 4));
                }
                pieces.push((c.as_str(), 20));
            }
            rows.push(Field::line("_crumbs", &pieces));
        }
        if folder.is_object() {
            for x in folder["folders"].as_array().into_iter().flatten().filter_map(Value::as_str) {
                let mut l = Field::line("_item", &[(&format!("{x}/"), 21)]);
                l.value = format!("f:{x}");
                rows.push(l);
            }
            for x in folder["secrets"].as_array().into_iter().flatten().filter_map(Value::as_str) {
                let mut l = Field::line("_item", &[(x, 22)]);
                l.value = format!("s:{x}");
                rows.push(l);
            }
            if folder["folders"].as_array().map_or(0, Vec::len) + folder["secrets"].as_array().map_or(0, Vec::len) == 0 {
                rows.push(Field::line("_item", &[("This folder is empty.", 4)]));
            }
        }
        if d["keys"].is_object() && s(d, "typed").is_empty() {
            let keys: Vec<(String, String)> =
                d["keys"]["keys"].as_array().into_iter().flatten().filter_map(Value::as_str).map(|k| (k.to_string(), k.to_string())).collect();
            let mut k = Field::new("Key", "Key", Kind::Select(keys)).hint(&format!("Version {} of {}", d["keys"]["version"], s(&d["keys"], "path")));
            k.choose(&s(d, "key"));
            rows.push(k);
        }
        let n = rows.len();
        for (i, r) in rows.iter_mut().enumerate() {
            r.frame = match (i == 0, i + 1 == n) {
                (true, true) => 4,
                (true, false) => 1,
                (false, true) => 3,
                _ => 2,
            };
        }
        out.extend(rows);
    }
    // The reference typed, or the one chosen above, as the web's.
    out.push(
        Field::text("", "Reference")
            .value(&shown_reference(d))
            .placeholder("bao://secret/web/db#password")
            .hint("Choose a secret above, or type a reference: bao://<mount>/<path>#<key>"),
    );
    if !s(d, "test").is_empty() {
        out.push(note("_test", "", &s(d, "test")));
    }
    out
}

/// New Secret, inside the picker.
fn new_secret_fields(folder: &str) -> Vec<Field> {
    let mut out = vec![
        note("", "", "Writes a new secret to OpenBao. It never replaces one that exists, and the values are not shown again here."),
        Field::text("", "Path")
            .required()
            .value(&if folder.is_empty() { "secret/".to_string() } else { format!("{folder}/") })
            .hint("<mount>/<path>, such as secret/web/db"),
    ];
    out.extend(key_row(1, "value"));
    let mut add = note("_addkey", "", "");
    add.button = "+  Add Key".into();
    out.push(add);
    out
}

fn key_row(i: usize, key: &str) -> [Field; 2] {
    let k = Field::text("", &format!("Key {i}"))
        .required()
        .value(key)
        .placeholder("Key")
        .valid(|t| t.chars().all(|c| c.is_ascii_alphanumeric() || "_.-".contains(c)), "Use letters, digits, _ . and -.")
        .half();
    let mut v = Field::new("", &format!("Value {i}"), Kind::Secret).required().placeholder("Value").half();
    v.button = "Remove".into();
    [k, v]
}

/// A button beside Save on one of these dialogs.
pub fn button(app: &App, id: &str) -> bool {
    match id {
        "stk-pull-redeploy" => app.stk_pull(true),
        "stk-pull-again" => app.stk_pull_again(),
        "stk-bulk-stop" => app.stk_bulk_stop(),
        "rm-check" => app.repo_move_send(false),
        "stk-shared-new" => {
            let values = app.form.borrow().as_ref().and_then(|f| f.data["values"].as_array().cloned()).unwrap_or_default();
            app.close_form();
            app.open_form(shared_form(&values, None));
        }
        "stk-bao-test" => app.stk_bao_test(),
        "stk-bao-new" => app.stk_bao_mode("new"),
        "stk-bao-cancel" => app.stk_bao_mode("browse"),
        _ => return false,
    }
    true
}

impl App {
    /// After Take Over: asks the new Stack's directory for scripts and
    /// lists any found. Nothing is said when they cannot be read (an older
    /// agent, no permission).
    pub(crate) fn stk_scripts_after_take_over(&self) {
        let id = TAKEN.lock().map(|mut t| std::mem::take(&mut *t)).unwrap_or_default();
        let Some(client) = self.client().filter(|_| !id.is_empty()) else { return };
        self.rt.spawn(async move {
            let r = client.call("GET", &format!("/api/stacks/{}/commands", crate::search::encode(&id)), &[], None).await;
            crate::on_ui(move |app, _| {
                // Not over a dialog the person has opened since.
                if app.form.borrow().as_ref().is_some_and(|f| !f.inline) {
                    return;
                }
                if let Some(f) = r.ok().as_ref().and_then(scripts_found_form) {
                    app.open_form(f);
                }
            });
        });
    }

    fn stk_pull(&self, redeploy: bool) {
        let (id, services, ready) = {
            let slot = self.form.borrow();
            let Some(f) = slot.as_ref() else { return };
            let all: Vec<String> = f.data["all"].as_array().into_iter().flatten().filter_map(|x| x.as_str().map(str::to_string)).collect();
            let chosen = picked(f, "Services");
            // Every service is the empty list, as the web sends it.
            let services = if f.get("Services").is_none() || chosen.len() == all.len() { vec![] } else { chosen };
            (s(&f.data, "id"), services, crate::impact::ready(f))
        };
        if !redeploy && self.client().is_some() {
            return self.stk_pull_start(id, services);
        }
        // Pull and Redeploy waits for what the impact policy asks.
        if redeploy && !ready {
            return;
        }
        self.close_form();
        let v = view();
        let Some(x) = super::stack(&v, &id).cloned() else { return };
        if redeploy {
            self.stk_run(&x, "deploy", json!({"services": services, "pull": true}), "Pull and Redeploy");
        } else {
            self.stk_run(&x, "pull", json!({"services": services}), "Pull Images");
        }
    }

    pub(crate) fn stk_move(&self, x: &Value) {
        self.open_form(move_form(x, &view()));
        self.stk_move_plan();
    }

    /// Reads the move's plan for the chosen destination.
    fn stk_move_plan(&self) {
        let Some(client) = self.client() else { return };
        let (dest, id, asked) = {
            let slot = self.form.borrow();
            let Some(f) = slot.as_ref() else { return };
            (f.get("destination").map(|x| x.choice().to_string()).unwrap_or_default(), s(&f.base, "id"), s(&f.data, "for"))
        };
        if dest.is_empty() || dest == asked {
            return;
        }
        if let Some(f) = self.form.borrow_mut().as_mut() {
            f.data["for"] = json!(dest);
            f.data["plan"] = Value::Null;
            f.fields.retain(|x| x.key != "_plan" && x.key != "_remove");
            f.fields.push(note("_plan", "", "Checking both Servers…"));
        }
        self.form_paint(true);
        self.rt.spawn(async move {
            let r = client.call("POST", "/api/moves/plan", &[], Some(json!({"kind": "stack", "id": id, "destination": dest}))).await;
            crate::on_ui(move |app, _| {
                if let Some(f) = app.form.borrow_mut().as_mut() {
                    if f.data["for"] != dest.as_str() {
                        return;
                    }
                    f.fields.retain(|x| x.key != "_plan" && x.key != "_remove");
                    match r {
                        Ok(p) => {
                            f.fields.extend(plan_fields(&p));
                            f.data["plan"] = p;
                        }
                        Err(e) => f.error = crate::pages::explain(&e),
                    }
                }
                app.form_paint(true);
            });
        });
    }

    pub(crate) fn stk_shared(&self) {
        let Some(client) = self.client() else {
            return self.open_form(shared_form(&[], None));
        };
        self.rt.spawn(async move {
            let r = client.call("GET", "/api/shared-values", &[], None).await;
            crate::on_ui(move |app, _| match r {
                Ok(v) => {
                    // After a save the dialog is read again, its notice kept.
                    let notice = app.form.borrow().as_ref().filter(|f| f.title == "Shared Variables and Secrets").map(|f| f.notice.clone()).unwrap_or_default();
                    app.close_form();
                    let mut f = shared_form(v.as_array().map(Vec::as_slice).unwrap_or(&[]), None);
                    f.notice = notice;
                    app.open_form(f);
                }
                Err(e) => app.summary(crate::pages::explain(&e)),
            });
        });
    }

    pub(crate) fn stk_adopt(&self) {
        self.open_form(adopt_form(None, false));
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let r = client.call("POST", "/api/stacks/working-directories", &[], Some(json!({"apply": false}))).await;
            crate::on_ui(move |app, _| {
                let still = app.form.borrow().as_ref().is_some_and(|f| f.title == "Adopt Running Directories");
                if !still {
                    return;
                }
                match r {
                    Ok(v) => app.open_form(adopt_form(Some(v.as_array().map(Vec::as_slice).unwrap_or(&[])), false)),
                    Err(e) => {
                        if let Some(f) = app.form.borrow_mut().as_mut() {
                            f.loading = false;
                            f.error = crate::pages::explain(&e);
                        }
                        app.form_paint(true);
                    }
                }
            });
        });
    }

    pub(crate) fn stk_import(&self) {
        let v = view();
        let env = self
            .form
            .borrow()
            .as_ref()
            .and_then(|f| f.get("environmentId").map(|x| x.choice().to_string()))
            .filter(|e| !e.is_empty())
            .or_else(|| v.envs.first().map(|e| s(e, "id")));
        let Some(env) = env else { return };
        let server = env_name(&v, &env);
        let taken: Vec<String> = v.stacks.iter().filter(|x| x["environmentId"] == env.as_str()).map(|x| s(x, "name")).collect();
        self.open_form(import_form(&env, &server, None, &taken));
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let r = client.call("GET", &format!("/api/environments/{}/compose-projects", crate::search::encode(&env)), &[], None).await;
            crate::on_ui(move |app, _| {
                let still = app.form.borrow().as_ref().is_some_and(|f| f.title == IMPORT_TITLE);
                if !still {
                    return;
                }
                match r {
                    Ok(p) => app.open_form(import_form(&env, &server, Some(p.as_array().map(Vec::as_slice).unwrap_or(&[])), &taken)),
                    Err(e) => {
                        if let Some(f) = app.form.borrow_mut().as_mut() {
                            f.error = crate::pages::explain(&e);
                        }
                        app.form_paint(true);
                    }
                }
            });
        });
    }

    /// The picker: read the backend first, then follow what is chosen.
    pub(crate) fn stk_bao_watch(&self) {
        let Some(client) = self.client() else { return };
        let (d, key, typed) = {
            let mut slot = self.form.borrow_mut();
            let Some(f) = slot.as_mut() else { return };
            let go = f.data["go"].take();
            let d = f.data.clone();
            f.data["go"] = Value::Null;
            (json!({"d": d, "go": go}), f.get("Key").map(|x| x.choice().to_string()), f.get("Reference").map(|x| x.value.trim().to_string()))
        };
        let go = d["go"].clone();
        let d = d["d"].clone();
        if d["mode"] != "browse" {
            return;
        }
        // A key chosen, or a reference typed, shows in the Reference box.
        let mut rebuild = false;
        if let Some(f) = self.form.borrow_mut().as_mut() {
            if let Some(k) = key.filter(|k| !k.is_empty() && *k != s(&d, "key")) {
                f.data["key"] = json!(k);
                rebuild = true;
            }
            if let Some(t) = typed.filter(|t| *t != shown_reference(&f.data)) {
                f.data["typed"] = json!(t);
                rebuild = !s(&d, "typed").is_empty() != !t.is_empty();
            }
            if rebuild {
                f.fields = reference_fields(&f.data);
            }
        }
        let target = if d["backend"].is_null() {
            Some(("backend".to_string(), String::new()))
        } else if go.is_object() {
            Some((s(&go, "what"), s(&go, "path")))
        } else {
            None
        };
        let Some((what, p)) = target else {
            return self.form_paint(rebuild);
        };
        self.rt.spawn(async move {
            let r = match what.as_str() {
                "backend" => client.call("GET", "/api/secret-references/backend", &[], None).await,
                "browse" => client.call("GET", "/api/secret-references/browse", &[("path", p.as_str())], None).await,
                _ => client.call("GET", "/api/secret-references/keys", &[("path", p.as_str())], None).await,
            };
            crate::on_ui(move |app, _| {
                let mut next = None;
                if let Some(f) = app.form.borrow_mut().as_mut() {
                    if f.title != "Choose an OpenBao Secret" {
                        return;
                    }
                    f.error.clear();
                    match (what.as_str(), r) {
                        ("backend", Ok(b)) => {
                            let avail = b["available"] == true;
                            f.data["backend"] = b;
                            if avail {
                                next = Some(());
                            }
                        }
                        ("backend", Err(e)) => f.data["backend"] = json!({"available": false, "managed": false, "message": crate::pages::explain(&e)}),
                        ("browse", Ok(folder)) => {
                            f.data["folder"] = folder;
                        }
                        ("keys", Ok(k)) => {
                            let current = s(&f.data, "key");
                            let keys: Vec<String> = k["keys"].as_array().into_iter().flatten().filter_map(|x| x.as_str().map(str::to_string)).collect();
                            f.data["key"] = json!(if keys.contains(&current) { current } else { keys.first().cloned().unwrap_or_else(|| "value".into()) });
                            f.data["secret"] = json!(p);
                            f.data["keys"] = k;
                        }
                        (_, Err(e)) => f.error = crate::pages::explain(&e),
                        _ => {}
                    }
                    f.fields = reference_fields(&f.data);
                }
                app.form_paint(true);
                // The backend is there: open its top folder.
                if next.is_some() {
                    if let Some(client) = app.client() {
                        app.rt.spawn(async move {
                            let r = client.call("GET", "/api/secret-references/browse", &[("path", "")], None).await;
                            crate::on_ui(move |app, _| {
                                if let Some(f) = app.form.borrow_mut().as_mut() {
                                    match r {
                                        Ok(folder) => f.data["folder"] = folder,
                                        Err(e) => f.error = crate::pages::explain(&e),
                                    }
                                    f.fields = reference_fields(&f.data);
                                }
                                app.form_paint(true);
                            });
                        });
                    }
                }
            });
        });
    }

    fn stk_bao_test(&self) {
        let r = self.form.borrow().as_ref().map(reference_of).unwrap_or_default();
        if !r.starts_with("bao://") {
            return;
        }
        self.form_call("POST", "/api/secret-references/test".into(), Some(json!({"reference": r, "workspaceId": ""})), |v| {
            if v["ok"] == true {
                format!("Resolves · version {} · {} ms", v["version"].as_i64().map_or("?".into(), |x| x.to_string()), v["milliseconds"].as_i64().unwrap_or(0))
            } else {
                s(v, "message")
            }
        });
    }

    /// New Secret inside the picker, or back to browsing.
    fn stk_bao_mode(&self, mode: &str) {
        if let Some(f) = self.form.borrow_mut().as_mut() {
            f.data["mode"] = json!(mode);
            f.error.clear();
            f.notice.clear();
            if mode == "new" {
                f.fields = new_secret_fields(&s(&f.data["folder"], "path"));
                f.submit = "Create Secret".into();
                f.buttons = vec![("stk-bao-cancel", "Cancel".into())];
                f.buttons_mid.clear();
                f.local = Some(|app, _| app.stk_bao_create());
                f.ready = |_| true;
                f.press = |f, i, _| {
                    if f.fields[i].key == "_addkey" {
                        if f.fields.iter().filter(|x| x.label.starts_with("Key ")).count() < 32 {
                            f.fields.splice(i..i, key_row(99, ""));
                        }
                    } else if f.fields[i].label.starts_with("Value ") && f.fields.iter().filter(|x| x.label.starts_with("Key ")).count() > 1 {
                        f.fields.drain(i - 1..i + 1);
                    }
                    let mut n = 0;
                    for x in &mut f.fields {
                        if x.label.starts_with("Key ") {
                            n += 1;
                            x.label = format!("Key {n}");
                        } else if x.label.starts_with("Value ") {
                            x.label = format!("Value {n}");
                        }
                    }
                };
                f.act = None;
            } else {
                f.fields = reference_fields(&f.data);
                f.act = reference_form().act;
                f.buttons_mid = reference_form().buttons_mid;
                f.submit = "Use Reference".into();
                f.buttons = vec![("stk-bao-test", "Test Reference".into())];
                f.buttons_mid = vec![("stk-bao-new", "New Secret".into(), KEY_ICON)];
                f.local = Some(|app, _| {
                    let r = app.form.borrow().as_ref().map(reference_of).unwrap_or_default();
                    app.close_form();
                    if let Some(f) = app.form.borrow_mut().as_mut() {
                        if let Some(env) = f.field("configuration.envFile") {
                            env.value = append_reference(&env.value, &r);
                        }
                    }
                    app.form_paint(true);
                    app.stk_watch();
                });
                f.ready = |f| reference_of(f).starts_with("bao://");
            }
        }
        self.form_paint(true);
    }

    /// Create Secret: writes it to OpenBao, then picks it.
    fn stk_bao_create(&self) {
        let Some(client) = self.client() else { return };
        let (path, data, first) = {
            let slot = self.form.borrow();
            let Some(f) = slot.as_ref() else { return };
            let path = f.get("Path").map(|x| x.value.trim().trim_end_matches('/').to_string()).unwrap_or_default();
            let mut data = serde_json::Map::new();
            let mut first = String::new();
            for (i, x) in f.fields.iter().enumerate() {
                if x.label.starts_with("Key ") {
                    let k = x.value.trim().to_string();
                    if first.is_empty() {
                        first = k.clone();
                    }
                    data.insert(k, json!(f.fields.get(i + 1).map(|y| y.value.clone()).unwrap_or_default()));
                }
            }
            (path, data, first)
        };
        if let Some(f) = self.form.borrow_mut().as_mut() {
            f.busy = true;
        }
        self.form_paint(false);
        self.rt.spawn(async move {
            let r = client.call("POST", "/api/secret-references", &[], Some(json!({"path": path, "data": data, "workspaceId": ""}))).await;
            crate::on_ui(move |app, _| {
                match r {
                    Ok(v) => {
                        let reference = s(&v, "reference");
                        let p = reference.trim_start_matches("bao://").split('#').next().unwrap_or_default().to_string();
                        app.stk_bao_mode("browse");
                        if let Some(f) = app.form.borrow_mut().as_mut() {
                            f.busy = false;
                            f.data["key"] = json!(first);
                            if let Some(x) = f.field("Reference") {
                                x.value = format!("bao://{p}#{first}");
                            }
                            f.notice = "Secret created.".into();
                        }
                    }
                    Err(e) => {
                        if let Some(f) = app.form.borrow_mut().as_mut() {
                            f.busy = false;
                            f.error = crate::pages::explain(&e);
                        }
                    }
                }
                app.form_paint(true);
            });
        });
    }
}

/// A move's plan, for the demo.
pub fn demo_plan(f: &mut Form) {
    let p = json!({
        "name": "media", "source": {"id": "e1", "name": "nas-01"}, "destination": {"id": "e2", "name": "media-02"}, "deployed": true,
        "containers": [{"name": "media-jellyfin-1", "service": "jellyfin", "image": "jellyfin/jellyfin:10.9", "state": "running"}, {"name": "media-sonarr-1", "service": "sonarr", "image": "linuxserver/sonarr:4", "state": "exited"}],
        "volumes": [{"name": "media_config", "driver": "local", "target": "/config", "copy": true}],
        "binds": [{"source": "/srv/media", "target": "/media", "copy": false, "reason": "a bind mount outside the project directory"}],
        "networks": [{"name": "media_default", "action": "compose"}],
        "ports": ["8096:8096"], "warnings": [], "blockers": []
    });
    f.fields.retain(|x| x.key != "_plan");
    f.fields.extend(plan_fields(&p));
    f.data["for"] = json!("e2");
    f.data["plan"] = p;
}

/// The picker over a folder, for the demo.
pub fn demo_bao(f: &mut Form) {
    f.data["backend"] = json!({"available": true, "managed": true, "name": "OpenBao", "prefix": ""});
    f.data["folder"] = json!({"path": "secret/web", "folders": ["mail"], "secrets": ["db", "smtp"]});
    f.data["secret"] = json!("secret/web/db");
    f.data["key"] = json!("password");
    f.data["keys"] = json!({"path": "secret/web/db", "version": 3, "keys": ["password", "username"]});
    f.fields = reference_fields(&f.data);
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_reference_line_is_named_as_the_web_names_it() {
        assert_eq!(append_reference("", "bao://secret/web/db#password"), "DB_PASSWORD=bao://secret/web/db#password\n");
        assert_eq!(append_reference("A=1", "bao://secret/9app#value"), "A=1\n_9APP=bao://secret/9app#value\n");
    }

    #[test]
    fn shared_values_keep_a_stored_secret() {
        let x = json!({"name": "DB_PASS", "secret": true, "version": 2});
        let f = shared_form(std::slice::from_ref(&x), Some(&x));
        let b = f.body();
        assert_eq!(b, json!({"version": 2, "secret": true, "reference": false}));
        assert_eq!(f.buttons.len(), 1);
        assert_eq!(f.fields[0].item, 1);
        assert_eq!(f.fields[1].label, "Update Value");
        assert_eq!(f.path, "/api/shared-values/DB_PASS");
    }

    #[test]
    fn a_confirmation_says_what_the_web_says() {
        let x = json!({"id": "s1", "name": "authentik", "version": 3});
        let f = confirm_form(&x, "down", None);
        assert_eq!(f.title, "Run Compose down?");
        assert_eq!(f.submit, "Confirm down");
        assert!(f.intro.contains("Named volumes are preserved"));
        let f = confirm_form(&x, "stop", Some("redis"));
        assert_eq!(f.title, "Run Compose stop for redis?");
    }

    #[test]
    fn a_confirmation_names_the_script_an_action_runs() {
        let x = json!({"id": "s9", "name": "mailcow", "services": [{"name": "a"}, {"name": "b"}], "configuration": {"source": "host", "commands": {
            "down": {"mode": "script", "command": "./down.sh"}, "update": {"mode": "script", "command": "./update.sh --force"}, "deploy": {"mode": "compose", "command": "./deploy.sh"}}}});
        let said = |f: &Form| f.fields.iter().filter(|x| x.key == "_script" && !x.hidden).map(|x| x.hint.clone()).collect::<Vec<_>>();
        assert_eq!(said(&confirm_form(&x, "down", None)), vec!["Runs the Stack's script instead of Compose: ./down.sh"]);
        assert!(said(&confirm_form(&x, "down", Some("a"))).is_empty(), "chosen services use Compose");
        assert!(said(&confirm_form(&x, "deploy", None)).is_empty(), "Compose keeps a command without running it");
        let v = View::default();
        let mut f = pull_form(&x, &v, None);
        assert_eq!(said(&f), vec!["Pull and Redeploy runs the Stack's script instead of Compose: ./update.sh --force"]);
        f.field("Services").unwrap().picked[1] = false;
        (f.adjust)(&mut f);
        assert!(said(&f).is_empty(), "not every service chosen");
        let found = json!({"project": "mailcow", "suggestions": [{"action": "update", "command": "./update.sh --force"}]});
        let d = scripts_found_form(&found).unwrap();
        assert_eq!((d.intro.as_str(), d.fields[0].label.as_str(), d.fields[0].tag.as_str()), ("Found mailcow's scripts:", "Update", "./update.sh --force"));
        assert!(scripts_found_form(&json!({"suggestions": []})).is_none());
    }
}
