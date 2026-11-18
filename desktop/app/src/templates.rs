//! App Templates (mockup 15): ready-made stacks from the person's template
//! catalogs, shown as cards, and the Deploy dialog that creates a stack
//! from one and follows its output.
//!
//! Values typed into the dialog, secrets included, are sent once with the
//! deploy and dropped when the dialog closes; the app never stores them.

use std::rc::Rc;

use slint::{ComponentHandle, ModelRc, SharedString, VecModel};
use wemanageit::Client;
use wmi_desktop_core::models::{AppTemplate, Environment, Job, TemplateCatalog, TemplateDeployment, TemplateParameter};

use crate::pages::{explain, Data};
use crate::{on_ui, App, AppState, DeployParam, TableCell, TableRow};

/// What the App Templates page lists: each template with its catalog, and
/// the servers it can go to.
#[derive(Default)]
pub struct TemplateList {
    pub items: Vec<(AppTemplate, String)>,
    pub envs: Vec<Environment>,
}

/// The open Deploy dialog: the template, where it can go, and the values
/// asked for (one per parameter that is not preset).
pub struct DeployForm {
    template: AppTemplate,
    catalog: String,
    envs: Vec<Environment>,
    params: Vec<TemplateParameter>,
    values: Vec<String>,
}

/// Templates from every catalog the person can see; administrators also
/// get the templates in no catalog.
pub async fn fetch(client: &Client) -> wemanageit::Result<(Data, Option<String>)> {
    let catalogs: Vec<TemplateCatalog> = client.call_as("GET", "/api/templates/catalogs", &[], None).await?;
    let mut items: Vec<(AppTemplate, String)> = Vec::new();
    for c in catalogs.into_iter().filter(|c| c.published || !c.templates.is_empty()) {
        for t in c.templates {
            if !items.iter().any(|(x, _)| x.id == t.id) {
                items.push((t, c.id.clone()));
            }
        }
    }
    // Only administrators may list every template; others get 403 here.
    if let Ok(all) = client.call_as::<Vec<AppTemplate>>("GET", "/api/templates", &[], None).await {
        for t in all {
            match items.iter_mut().find(|(x, _)| x.id == t.id) {
                // The full template carries its definition for View Compose File.
                Some((x, _)) => *x = t,
                None => items.push((t, String::new())),
            }
        }
    }
    items.sort_by_key(|(t, _)| t.title.to_lowercase());
    let envs: Vec<Environment> = client.call_as("GET", "/api/environments", &[], None).await.unwrap_or_default();
    Ok((Data::Templates(Box::new(TemplateList { items, envs })), None))
}

/// `Vaultwarden` as `Vw`, `Uptime Kuma` as `UK`.
pub fn initials(title: &str) -> String {
    let words: Vec<&str> = title.split_whitespace().collect();
    match words.as_slice() {
        [] => "?".into(),
        [one] => one.chars().take(2).collect(),
        [a, b, ..] => a.chars().take(1).chain(b.chars().take(1)).collect::<String>().to_uppercase(),
    }
}

fn kind_label(kind: &str) -> &'static str {
    if kind == "kubernetes" {
        "Kubernetes"
    } else {
        "Compose"
    }
}

/// A template card: its title, what it is, and its initials.
pub fn card(t: &AppTemplate) -> TableRow {
    let what = t.categories.first().cloned().unwrap_or_else(|| t.description.chars().take(40).collect());
    let sub = if what.is_empty() { kind_label(&t.kind).to_string() } else { format!("{what} · {}", kind_label(&t.kind)) };
    let title = if t.title.is_empty() { t.name.clone() } else { t.title.clone() };
    let cells = vec![
        TableCell { text: title.as_str().into(), sub: sub.into(), tone: 0 },
        TableCell { text: initials(&title).into(), sub: SharedString::new(), tone: 0 },
    ];
    TableRow { id: t.id.as_str().into(), cells: ModelRc::new(VecModel::from(cells)), button: Default::default() }
}

/// A stack name from a template's: lowercase letters, digits and dashes.
pub fn stack_name(name: &str) -> String {
    let s: String = name.to_lowercase().chars().map(|c| if c.is_ascii_alphanumeric() { c } else { '-' }).collect();
    s.trim_matches('-').chars().take(63).collect()
}

fn valid_name(name: &str) -> bool {
    !name.is_empty()
        && name.len() <= 63
        && name.chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-')
        && !name.starts_with('-')
        && !name.ends_with('-')
}

/// 32 characters for a generated secret. RandomState's keys come from the
/// operating system's random source, and SipHash keyed with them is a
/// pseudorandom function, so the output can't be guessed.
pub fn generate_secret() -> String {
    use std::hash::{BuildHasher, Hasher};
    const ABC: &[u8] = b"ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789";
    let state = std::collections::hash_map::RandomState::new();
    let nanos = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map(|d| d.as_nanos()).unwrap_or(0);
    (0..32u64)
        .map(|i| {
            let mut h = state.build_hasher();
            h.write_u128(nanos);
            h.write_u64(i);
            ABC[(h.finish() % ABC.len() as u64) as usize] as char
        })
        .collect()
}

/// The value a select or yes/no parameter sends for each choice.
fn choices(p: &TemplateParameter) -> Vec<(String, String)> {
    if p.kind == "boolean" {
        return vec![("Yes".into(), "true".into()), ("No".into(), "false".into())];
    }
    p.options.iter().map(|o| (if o.label.is_empty() { o.value.clone() } else { o.label.clone() }, o.value.clone())).collect()
}

fn param_rows(params: &[TemplateParameter], values: &[String]) -> ModelRc<DeployParam> {
    let rows: Vec<DeployParam> = params
        .iter()
        .zip(values)
        .map(|(p, v)| {
            let list = choices(p);
            let kind = match p.kind.as_str() {
                "password" => 1,
                "select" | "boolean" => 2,
                _ => 0,
            };
            DeployParam {
                label: if p.label.is_empty() { p.name.as_str().into() } else { p.label.as_str().into() },
                hint: p.description.as_str().into(),
                kind,
                value: v.as_str().into(),
                options: ModelRc::new(VecModel::from(list.iter().map(|(l, _)| SharedString::from(l.as_str())).collect::<Vec<_>>())),
                chosen: list.iter().position(|(_, x)| x == v).map(|i| i as i32).unwrap_or(0),
                required: p.required,
            }
        })
        .collect();
    ModelRc::new(VecModel::from(rows))
}

pub fn wire(app: &Rc<App>, s: &AppState) {
    let a = app.clone();
    s.on_deploy_param_edited(move |i, text| {
        if let Some(f) = a.deploy.borrow_mut().as_mut() {
            if let Some(v) = f.values.get_mut(i as usize) {
                *v = text.to_string();
            }
        }
    });
    let a = app.clone();
    s.on_deploy_param_chosen(move |i, choice| {
        if let Some(f) = a.deploy.borrow_mut().as_mut() {
            let value = f.params.get(i as usize).and_then(|p| choices(p).get(choice as usize).map(|(_, v)| v.clone()));
            if let (Some(v), Some(value)) = (f.values.get_mut(i as usize), value) {
                *v = value;
            }
        }
    });
    let a = app.clone();
    s.on_deploy_generate(move |i| a.generate_value(i));
    let a = app.clone();
    s.on_deploy_submit(move || a.submit_deploy());
    let a = app.clone();
    s.on_deploy_cancel(move || a.close_deploy());
    let a = app.clone();
    s.on_deploy_view_file(move || a.view_template_file());
}

impl App {
    /// Opens the Deploy dialog for a template on the page.
    pub(crate) fn open_deploy(&self, index: usize) {
        let Some(ui) = self.ui.upgrade() else { return };
        let form = match &*self.data.borrow() {
            Data::Templates(list) => list.items.get(index).map(|(t, catalog)| {
                let kube = t.kind == "kubernetes";
                let envs: Vec<Environment> = list.envs.iter().filter(|e| (e.kind == "kubernetes") == kube).cloned().collect();
                let params: Vec<TemplateParameter> = t.parameters.iter().filter(|p| !p.preset).cloned().collect();
                let values = params
                    .iter()
                    .map(|p| match (p.kind.as_str(), p.default.is_empty()) {
                        ("select", true) => p.options.first().map(|o| o.value.clone()).unwrap_or_default(),
                        ("boolean", true) => "false".into(),
                        _ => p.default.clone(),
                    })
                    .collect();
                DeployForm { template: t.clone(), catalog: catalog.clone(), envs, params, values }
            }),
            _ => None,
        };
        let Some(form) = form else { return };
        let s = ui.global::<AppState>();
        let title = if form.template.title.is_empty() { form.template.name.clone() } else { form.template.title.clone() };
        s.set_deploy_title(format!("Deploy {title}").into());
        s.set_deploy_text(
            if form.template.kind == "kubernetes" {
                "Creates the application on a Kubernetes cluster and deploys it. Its output follows live."
            } else {
                "Creates a Compose stack from the template and deploys it. Its output follows live."
            }
            .into(),
        );
        s.set_deploy_name(stack_name(if form.template.name.is_empty() { &title } else { &form.template.name }).into());
        s.set_deploy_servers(ModelRc::new(VecModel::from(form.envs.iter().map(|e| SharedString::from(e.name.as_str())).collect::<Vec<_>>())));
        s.set_deploy_server(0);
        s.set_deploy_params(param_rows(&form.params, &form.values));
        s.set_deploy_error(if form.envs.is_empty() { "No server can run this template.".into() } else { SharedString::new() });
        s.set_deploy_busy(false);
        s.set_deploy_note(form.template.note.as_str().into());
        *self.deploy.borrow_mut() = Some(form);
        s.set_deploy_open(true);
    }

    /// Closes the dialog and forgets every value typed into it.
    pub(crate) fn close_deploy(&self) {
        *self.deploy.borrow_mut() = None;
        if let Some(ui) = self.ui.upgrade() {
            let s = ui.global::<AppState>();
            s.set_deploy_open(false);
            s.set_deploy_params(ModelRc::default());
            s.set_deploy_error(SharedString::new());
        }
    }

    fn generate_value(&self, i: i32) {
        let rows = {
            let mut form = self.deploy.borrow_mut();
            let Some(f) = form.as_mut() else { return };
            let Some(v) = f.values.get_mut(i as usize) else { return };
            *v = generate_secret();
            param_rows(&f.params, &f.values)
        };
        if let Some(ui) = self.ui.upgrade() {
            ui.global::<AppState>().set_deploy_params(rows);
        }
    }

    fn view_template_file(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let file = self.deploy.borrow().as_ref().map(|f| (f.template.title.clone(), f.template.definition.clone()));
        match file {
            Some((_, def)) if def.is_empty() => s.set_deploy_error("Only administrators can see a template's Compose file.".into()),
            Some((title, def)) => {
                self.close_deploy();
                self.show_text(&format!("{title} · template"), "Before your values are filled in · choose the template again to deploy it", &def);
            }
            None => {}
        }
    }

    fn submit_deploy(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let Some(client) = self.client() else { return };
        let s = ui.global::<AppState>();
        let name = s.get_deploy_name().trim().to_string();
        let body = {
            let form = self.deploy.borrow();
            let Some(f) = form.as_ref() else { return };
            if !valid_name(&name) {
                s.set_deploy_error("The name takes lowercase letters, digits and dashes, up to 63.".into());
                return;
            }
            let Some(env) = f.envs.get(s.get_deploy_server().max(0) as usize) else {
                s.set_deploy_error("Choose a server.".into());
                return;
            };
            if let Some(p) = f.params.iter().zip(&f.values).find(|(p, v)| p.required && v.trim().is_empty()).map(|(p, _)| p) {
                s.set_deploy_error(format!("{} is required.", if p.label.is_empty() { &p.name } else { &p.label }).into());
                return;
            }
            let values: serde_json::Map<String, serde_json::Value> =
                f.params.iter().zip(&f.values).filter(|(_, v)| !v.is_empty()).map(|(p, v)| (p.name.clone(), serde_json::Value::String(v.clone()))).collect();
            serde_json::json!({"templateId": f.template.id, "catalogId": f.catalog, "environmentId": env.id, "name": name, "values": values})
        };
        let title = self.deploy.borrow().as_ref().map(|f| f.template.title.clone()).unwrap_or_default();
        s.set_deploy_busy(true);
        s.set_deploy_error(SharedString::new());
        self.rt.spawn(async move {
            let result: wemanageit::Result<TemplateDeployment> = client.call_as("POST", "/api/templates/deploy", &[], Some(body)).await;
            on_ui(move |app, ui| {
                let s = ui.global::<AppState>();
                s.set_deploy_busy(false);
                match result {
                    Ok(d) => {
                        app.close_deploy();
                        if d.job_id.is_empty() {
                            app.summary(if d.state == "pending" {
                                format!("Deploy {name}: waiting for an administrator to approve it.")
                            } else {
                                format!("Deploy {name}: {}.", d.state)
                            });
                        } else {
                            app.summary(format!("Deploy {name}: queued."));
                            let job = Job {
                                id: d.job_id,
                                label: format!("Deploy {title} as {name}"),
                                kind: "template.deploy".into(),
                                state: "queued".into(),
                                ..Default::default()
                            };
                            app.show_job(&job);
                        }
                    }
                    Err(e) => s.set_deploy_error(explain(&e).into()),
                }
            });
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn names_and_secrets() {
        assert_eq!(initials("Vaultwarden"), "Va");
        assert_eq!(initials("Uptime Kuma"), "UK");
        assert_eq!(stack_name("Uptime Kuma!"), "uptime-kuma");
        assert!(valid_name("vaultwarden-2"));
        assert!(!valid_name("Vault"));
        let a = generate_secret();
        assert_eq!(a.len(), 32);
        assert_ne!(a, generate_secret());
    }
}
