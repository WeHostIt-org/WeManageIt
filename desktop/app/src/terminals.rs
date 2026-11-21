//! Terminals as the web's page (modules/terminals/Terminals.tsx): the
//! sessions down the left and the chosen one's terminal beside them, with
//! New Terminal, Terminal Settings and SSH Logins as the shared form layer's
//! dialogs. Drawn by ui/components/terminals.slint; the terminal itself is
//! term.rs.

use std::cell::RefCell;

use serde::Deserialize;
use serde_json::{json, Value};
use wemanageit::{path, Client};
use wmi_desktop_core::models::{Environment, TerminalSession};

use crate::forms::{Field, Form, Kind};
use crate::TermItem;

/// `GET /api/terminals/settings`.
#[derive(Debug, Clone, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Settings {
    pub server_enabled: bool,
    pub container_enabled: bool,
    pub default_shell: String,
    pub idle_minutes: i64,
}

impl Default for Settings {
    fn default() -> Self {
        Settings { server_enabled: true, container_enabled: true, default_shell: String::new(), idle_minutes: 0 }
    }
}

thread_local! {
    static SETTINGS: RefCell<Option<Settings>> = const { RefCell::new(None) };
    /// The SSH Login rules the SSH Logins dialog lists, for Edit Rule.
    static RULES: RefCell<Value> = const { RefCell::new(Value::Null) };
    /// The groups and users a rule can name.
    static PEOPLE: RefCell<Value> = const { RefCell::new(Value::Null) };
}

pub fn settings() -> Option<Settings> {
    SETTINGS.with(|s| s.borrow().clone())
}

pub fn keep_settings(s: Option<Settings>) {
    if s.is_some() {
        SETTINGS.with(|x| *x.borrow_mut() = s);
    }
}

/// What a session runs in, as the web's list line: "Container db",
/// "SSH Login as deploy", "Teleport ops" or "Server", then the server.
pub fn line(t: &TerminalSession) -> String {
    let what = if t.target != "server" {
        format!("Container {}", t.container)
    } else if t.via == "teleport" {
        format!("Teleport {}", t.login)
    } else if !t.login.is_empty() {
        format!("SSH Login as {}", t.login)
    } else {
        "Server".into()
    };
    format!("{what} · {}", t.environment)
}

/// The line under the chosen terminal's name, as the web's toolbar.
pub fn sub(t: &TerminalSession) -> String {
    let what = if t.target != "server" {
        format!("Container {}", t.container)
    } else if t.via == "teleport" {
        format!("Teleport · {}{}", t.login, if t.as_identity == "wemanageit" { " as WeManageIt" } else { "" })
    } else if !t.login.is_empty() {
        format!("SSH Login as {}", t.login)
    } else {
        "Host shell".into()
    };
    let shell = if t.login.is_empty() && !t.shell.is_empty() { format!(" · {}", t.shell) } else { String::new() };
    format!("{what} · {}{shell}", t.environment)
}

/// The hint under the terminal.
pub fn hint() -> String {
    let idle = settings().filter(|s| s.idle_minutes > 0).map(|s| s.idle_minutes.to_string()).unwrap_or_else(|| "the configured".into());
    format!("Closing this page detaches; the session keeps running until it is closed, exits or stays idle for {idle} minutes with nobody attached. Core restarts end all sessions.")
}

/// The sessions list; `current` is the session shown beside it.
pub fn items(list: &[TerminalSession], current: &str) -> Vec<TermItem> {
    list.iter()
        .map(|t| TermItem {
            name: if t.name.is_empty() { t.id.chars().take(8).collect::<String>() } else { t.name.clone() }.into(),
            line: line(t).into(),
            owner: format!("{} · {} attached", t.owner, t.attached).into(),
            state: if t.state == "exited" {
                format!("exited {}", t.exit_code.map(|c| c.to_string()).unwrap_or_default()).trim_end().to_string()
            } else {
                t.state.clone()
            }
            .into(),
            tone: match t.state.as_str() {
                "running" => 1,
                "exited" => 0,
                _ => 2,
            },
            active: t.id == current,
        })
        .collect()
}

/// Terminal Settings, as the web's dialog.
pub fn settings_form(s: &Settings) -> Form {
    let mut server = Field::new("serverEnabled", "Allow Server terminals", Kind::Check);
    server.on = s.server_enabled;
    let mut container = Field::new("containerEnabled", "Allow container terminals", Kind::Check);
    container.on = s.container_enabled;
    let note =
        Field::new("", "", Kind::Note).hint("Turning a kind of terminal off closes the open ones. Server shells also need the agent's -terminal switch.");
    let shell =
        Field::text("defaultShell", "Default shell").value(&s.default_shell).hint("Path without arguments. Empty uses bash when available, otherwise sh.");
    let idle = Field::new("idleMinutes", "Idle timeout (minutes)", Kind::Number)
        .value(&s.idle_minutes.to_string())
        .hint("Sessions with nobody attached and no activity are closed after this long.")
        .valid(|t| t.parse::<i64>().map(|n| (5..=10080).contains(&n)).unwrap_or(false), "Enter 5 to 10080 minutes.");
    let mut f = Form::new("terminal-settings", "Terminal Settings", "PUT", "/api/terminals/settings", vec![server, container, note, shell, idle]);
    f.submit = "Save Settings".into();
    f.done = "Terminal settings saved.".into();
    f.answer = Some(|v| {
        keep_settings(serde_json::from_value(v.clone()).ok());
        Ok("Terminal settings saved.".into())
    });
    f
}

/// What New Terminal chooses from, read when it opens: the servers, each
/// one's running containers, its SSH Logins for this person and its
/// Teleport terminals with the logins Teleport allows.
pub async fn new_context(client: &Client) -> wemanageit::Result<Value> {
    let envs: Vec<Environment> = client.call_as("GET", "/api/environments", &[], None).await?;
    let envs: Vec<Environment> = envs.into_iter().filter(|e| e.kind != "kubernetes").collect();
    let reads = envs.iter().map(|e| {
        let id = e.id.clone();
        let agent = e.endpoint.starts_with("agent://");
        async move {
            let containers = client.call("GET", &path("/api/environments/{id}/containers", &[("id", &id)]), &[], None).await.unwrap_or(Value::Null);
            let running: Vec<Value> = containers
                .as_array()
                .map(|a| {
                    a.iter()
                        .filter(|c| c["State"] == "running")
                        .map(|c| {
                            let name = c["Names"][0]
                                .as_str()
                                .map(|n| n.trim_start_matches('/').to_string())
                                .unwrap_or_else(|| c["Id"].as_str().unwrap_or_default().chars().take(12).collect());
                            json!({"name": name, "image": c["Image"]})
                        })
                        .collect()
                })
                .unwrap_or_default();
            let ssh =
                if agent { client.call("GET", "/api/ssh-logins/mine", &[("server", id.as_str())], None).await.unwrap_or(Value::Null) } else { Value::Null };
            let teleport = client.call("GET", &path("/api/servers/{id}/teleport", &[("id", &id)]), &[], None).await.unwrap_or(Value::Null);
            let mut logins = json!({});
            if teleport["terminals"].as_array().map(|a| !a.is_empty()).unwrap_or(false) {
                for who in ["user", "wemanageit"] {
                    let l = client.call("GET", &path("/api/servers/{id}/teleport/logins", &[("id", &id)]), &[("as", who)], None).await;
                    logins[who] = l.unwrap_or(Value::Null);
                }
            }
            (id, running, ssh, teleport["terminals"][0].clone(), logins)
        }
    });
    let mut out = json!({"envs": [], "containers": {}, "ssh": {}, "teleport": {}, "logins": {}});
    out["envs"] = Value::Array(envs.iter().map(|e| json!({"id": e.id, "name": e.name, "agent": e.endpoint.starts_with("agent://")})).collect());
    for (id, running, ssh, teleport, logins) in futures_util::future::join_all(reads).await {
        out["containers"][&id] = Value::Array(running);
        out["ssh"][&id] = ssh;
        out["teleport"][&id] = teleport;
        out["logins"][&id] = logins;
    }
    Ok(out)
}

fn options(v: &[(String, String)]) -> Kind {
    Kind::Select(v.to_vec())
}

/// New Terminal, as the web's dialog: the server, where the shell runs
/// (inside a container, on the server, or through Teleport), then what
/// that needs.
pub fn new_form(data: Value) -> Form {
    let envs: Vec<(String, String)> = data["envs"]
        .as_array()
        .map(|a| a.iter().map(|e| (e["id"].as_str().unwrap_or_default().to_string(), e["name"].as_str().unwrap_or_default().to_string())).collect())
        .unwrap_or_default();
    let fields = vec![
        Field::new("environmentId", "Environment", options(&envs)),
        Field::new("target", "Open a Shell", Kind::Choice(vec![])),
        Field::new("", "", Kind::Note).hint("Server shells need an agent-managed Server started with -terminal."),
        Field::new("login", "Log In As", Kind::Select(vec![])),
        Field::new("container", "Container", Kind::Select(vec![])).required(),
        Field::new("as", "Connect as", Kind::Select(vec![("user".into(), "As the Signed-In User".into()), ("wemanageit".into(), "As WeManageIt".into())]))
            .hint("As yourself, Teleport's roles and recordings name you."),
        Field::new("tlogin", "Login", Kind::Select(vec![])).required(),
        Field::text("name", "Name").hint("Optional; defaults to the Server or container."),
        Field::text("shell", "Shell"),
    ];
    let mut f = Form::new("new-terminal", "New Terminal", "POST", "/api/terminals", fields);
    f.submit = "Open Terminal".into();
    f.data = data;
    f.adjust = adjust_new;
    f.shape = shape_new;
    f.local = Some(|app, body| app.open_terminal_form(body));
    f
}

fn adjust_new(f: &mut Form) {
    let env = f.get("environmentId").map(|x| x.choice().to_string()).unwrap_or_default();
    let data = f.data.clone();
    let agent = data["envs"].as_array().and_then(|a| a.iter().find(|e| e["id"] == env.as_str())).map(|e| e["agent"] == true).unwrap_or(false);
    let s = settings().unwrap_or_default();
    let teleport = &data["teleport"][&env];
    let has_teleport = teleport.is_object();
    let mut targets: Vec<(String, String)> = vec![];
    if s.container_enabled {
        targets.push(("container".into(), "Inside a Container".into()));
    }
    if agent && s.server_enabled {
        targets.push(("server".into(), "On the Server".into()));
    }
    if has_teleport {
        targets.push(("teleport".into(), "On the Server, Through Teleport".into()));
    }
    let was = f.get("target").map(|x| x.choice().to_string()).unwrap_or_default();
    if let Some(t) = f.field("target") {
        t.kind = Kind::Choice(targets.clone());
        t.chosen = targets.iter().position(|x| x.0 == was).unwrap_or(0);
    }
    let target = f.get("target").map(|x| x.choice().to_string()).unwrap_or_default();
    // SSH Logins this person may use on the server.
    let ssh = &data["ssh"][&env];
    let ssh_logins: Vec<String> = if ssh["enabled"] == true && ssh["ready"] == true {
        ssh["logins"].as_array().map(|a| a.iter().filter_map(|l| l["login"].as_str().map(str::to_string)).collect()).unwrap_or_default()
    } else {
        vec![]
    };
    let ssh_only = ssh["requireSsh"] == true;
    let was_login = f.get("login").map(|x| x.choice().to_string()).unwrap_or_default();
    if let Some(l) = f.field("login") {
        let mut o = vec![(String::new(), if ssh_only { "Choose a login" } else { "Host shell (agent)" }.to_string())];
        o.extend(ssh_logins.iter().map(|x| (x.clone(), format!("SSH Login as {x}"))));
        l.kind = Kind::Select(o);
        l.chosen = 0;
        l.choose(&was_login);
        l.hidden = !(target == "server" && (!ssh_logins.is_empty() || ssh_only));
        l.required = ssh_only;
        l.hint = if ssh_only {
            "This Server allows only SSH Logins: Core logs in to its sshd with a certificate that lasts 5 minutes."
        } else {
            "An SSH Login logs in to the Server's sshd as this user with a certificate that lasts 5 minutes. A host shell runs as the agent's user."
        }
        .into();
    }
    let chosen_login = if target == "server" { f.get("login").map(|x| x.choice().to_string()).unwrap_or_default() } else { String::new() };
    if let Some(n) = f.fields.iter_mut().find(|x| x.kind == Kind::Note) {
        n.hidden = agent || target == "teleport";
    }
    let was_container = f.get("container").map(|x| x.choice().to_string()).unwrap_or_default();
    if let Some(c) = f.field("container") {
        let mut o = vec![(String::new(), "Choose a running container".to_string())];
        if let Some(a) = data["containers"][&env].as_array() {
            o.extend(a.iter().map(|x| {
                let n = x["name"].as_str().unwrap_or_default().to_string();
                (n.clone(), format!("{n} ({})", x["image"].as_str().unwrap_or_default()))
            }));
        }
        c.kind = Kind::Select(o);
        c.chosen = 0;
        c.choose(&was_container);
        c.hidden = target != "container";
    }
    // Teleport: who to connect as, and the logins Teleport allows them.
    let connect_as = teleport["connectAs"].as_str().unwrap_or("user").to_string();
    if let Some(a) = f.field("as") {
        a.hidden = target != "teleport" || connect_as != "both";
        if connect_as != "both" {
            a.choose(if connect_as == "wemanageit" { "wemanageit" } else { "user" });
        }
    }
    let who = f.get("as").map(|x| x.choice().to_string()).unwrap_or_else(|| "user".into());
    let allowed = &data["logins"][&env][&who];
    let was_tlogin = f.get("tlogin").map(|x| x.choice().to_string()).unwrap_or_default();
    if let Some(t) = f.field("tlogin") {
        let list: Vec<String> = allowed["logins"].as_array().map(|a| a.iter().filter_map(|x| x.as_str().map(str::to_string)).collect()).unwrap_or_default();
        t.kind = Kind::Select(if list.is_empty() {
            vec![(String::new(), "No logins allowed".into())]
        } else {
            list.iter().map(|x| (x.clone(), x.clone())).collect()
        });
        t.chosen = 0;
        t.choose(&was_tlogin);
        t.disabled = list.is_empty();
        t.hidden = target != "teleport";
        t.hint = if allowed.is_object() {
            format!(
                "Logins Teleport {} allows {} on {}.",
                teleport["name"].as_str().unwrap_or_default(),
                allowed["user"].as_str().unwrap_or_default(),
                allowed["node"].as_str().unwrap_or_default()
            )
        } else {
            "Teleport did not answer.".into()
        };
    }
    let default_shell = if s.default_shell.is_empty() { "bash when available, otherwise sh".to_string() } else { s.default_shell.clone() };
    if let Some(sh) = f.field("shell") {
        sh.hidden = !chosen_login.is_empty();
        sh.disabled = target == "teleport";
        sh.hint = format!("Optional path such as /bin/bash. Default: {default_shell}");
    }
}

/// The request as the web sends it.
fn shape_new(f: &Form, body: &mut Value) {
    let target = f.get("target").map(|x| x.choice().to_string()).unwrap_or_default();
    let env = body["environmentId"].clone();
    let name = body["name"].clone();
    *body = if target == "teleport" {
        json!({"environmentId": env, "target": "server", "via": "teleport", "login": f.get("tlogin").map(|x| x.choice()).unwrap_or_default(), "as": f.get("as").map(|x| x.choice()).unwrap_or("user"), "name": name})
    } else {
        let login = if target == "server" { f.get("login").map(|x| x.choice().to_string()).unwrap_or_default() } else { String::new() };
        let mut b = json!({"environmentId": env, "target": target, "container": if target == "container" { body["container"].clone() } else { json!("") }, "name": name, "shell": body["shell"].clone()});
        if !login.is_empty() {
            b["login"] = json!(login);
        }
        b
    };
}

const KINDS: [(&str, &str); 3] = [("role", "Role"), ("group", "Group"), ("user", "User")];

fn kind_label(k: &str) -> &'static str {
    KINDS.iter().find(|x| x.0 == k).map(|x| x.1).unwrap_or("User")
}

/// SSH Logins, as the web's dialog: what the rules allow, then Add Rule,
/// or a rule chosen to edit. Removing a rule is the browser's.
pub fn logins_form(rules: Value, people: Value) -> Form {
    RULES.with(|r| *r.borrow_mut() = rules.clone());
    PEOPLE.with(|p| *p.borrow_mut() = people);
    let list = rules.as_array().cloned().unwrap_or_default();
    let mut fields = vec![];
    if list.is_empty() {
        fields.push(Field::new("", "No SSH Logins", Kind::Note).hint("Add a rule to let a user, a group or a role log in to Servers."));
    }
    let mut choices = vec![];
    for r in &list {
        let who = format!("{} {}", kind_label(r["subjectKind"].as_str().unwrap_or_default()), r["subjectName"].as_str().unwrap_or_default());
        let logins = r["logins"].as_array().map(|a| a.iter().filter_map(Value::as_str).collect::<Vec<_>>().join(", ")).unwrap_or_default();
        let tags = r["serverTags"].as_array().map(|a| a.iter().filter_map(Value::as_str).collect::<Vec<_>>().join(", ")).unwrap_or_default();
        let servers = if tags.is_empty() { "Every Server".to_string() } else { format!("Tagged {tags}") };
        let step = if r["stepUp"] == true { " · Sign in again" } else { "" };
        fields.push(Field::new("", &who, Kind::Note).hint(&format!("Logins: {logins} · {servers}{step}")));
        choices.push((r["id"].as_str().unwrap_or_default().to_string(), who));
    }
    let mut pick = Field::new("", "Rule", Kind::Select(choices.clone()));
    pick.hidden = choices.is_empty();
    fields.push(pick);
    let mut f = Form::new("ssh-logins", "SSH Logins", "GET", "/api/ssh-logins", fields);
    f.intro = "SSH Login terminals log in to a Server's sshd as a Unix user with a certificate that lasts 5 minutes (step-ca add-on). These rules say who may log in as whom; Servers follow changes within a minute. root is allowed only where a rule names it.".into();
    f.submit = "Add Rule".into();
    if !choices.is_empty() {
        f.buttons = vec![("ssh-edit", "Edit Rule".into()), ("ssh-remove", "Remove in Browser".into())];
    }
    f.local = Some(|app, _| app.open_form(rule_form(None)));
    f
}

/// The rule chosen in SSH Logins.
pub fn chosen_rule(f: &Form) -> Option<Value> {
    let id = f.get("Rule").map(|x| x.choice().to_string())?;
    RULES.with(|r| r.borrow().as_array().and_then(|a| a.iter().find(|x| x["id"] == id.as_str()).cloned()))
}

/// Add or Edit SSH Login Rule.
pub fn rule_form(rule: Option<&Value>) -> Form {
    let kind = rule.and_then(|r| r["subjectKind"].as_str()).unwrap_or("role").to_string();
    let mut applies = Field::new(
        "subjectKind",
        "Applies To",
        Kind::Select(vec![("role".into(), "A role".into()), ("group".into(), "A group".into()), ("user".into(), "A user".into())]),
    );
    applies.choose(&kind);
    let mut subject = Field::new("subject", "Role", Kind::Select(vec![])).required();
    subject.value = rule.and_then(|r| r["subject"].as_str()).unwrap_or("admin").to_string();
    let join = |key: &str| rule.and_then(|r| r[key].as_array()).map(|a| a.iter().filter_map(Value::as_str).collect::<Vec<_>>().join(", ")).unwrap_or_default();
    let logins = Field::text("logins", "Logins").required().value(&join("logins")).hint("Unix user names, separated by commas, such as deploy, www-data.");
    let tags = Field::text("serverTags", "Server Tags")
        .value(&join("serverTags"))
        .hint("Only on Servers with any of these tags. Empty: every Server set up for SSH certificates.");
    let mut step = Field::new("stepUp", "Ask to sign in again before these logins", Kind::Check);
    step.on = rule.map(|r| r["stepUp"] == true).unwrap_or(false);
    let (method, p, title) = match rule.and_then(|r| r["id"].as_str()) {
        Some(id) => ("PUT", path("/api/ssh-logins/{id}", &[("id", id)]), "Edit SSH Login Rule"),
        None => ("POST", "/api/ssh-logins".to_string(), "Add SSH Login Rule"),
    };
    let mut f = Form::new("ssh-rule", title, method, p, vec![applies, subject, logins, tags, step]);
    f.submit = "Save Rule".into();
    f.done = "SSH Login rule saved.".into();
    f.data = PEOPLE.with(|p| p.borrow().clone());
    f.adjust = |f| {
        let kind = f.get("subjectKind").map(|x| x.choice().to_string()).unwrap_or_default();
        let list: Vec<(String, String)> = if kind == "role" {
            ["admin", "operator", "viewer"].iter().map(|r| (r.to_string(), format!("{}{}", r[..1].to_uppercase(), &r[1..]))).collect()
        } else {
            let key = if kind == "group" { "groups" } else { "users" };
            let mut o = vec![(String::new(), "Choose…".to_string())];
            if let Some(a) = f.data[key].as_array() {
                o.extend(a.iter().map(|x| {
                    let name = x["name"].as_str().or_else(|| x["username"].as_str()).unwrap_or_default();
                    (x["id"].as_str().unwrap_or_default().to_string(), name.to_string())
                }));
            }
            o
        };
        if let Some(s) = f.field("subject") {
            let keep = if s.value.is_empty() { s.choice().to_string() } else { std::mem::take(&mut s.value) };
            s.label = kind_label(&kind).into();
            s.kind = Kind::Select(list);
            s.chosen = 0;
            s.choose(&keep);
        }
    };
    f.shape = |_, body| {
        for key in ["logins", "serverTags"] {
            let list: Vec<String> = body[key].as_str().unwrap_or_default().split(',').map(|x| x.trim().to_string()).filter(|x| !x.is_empty()).collect();
            body[key] = json!(list);
        }
    };
    f
}

/// `--demo`: the records the web harness serves too (terminals-demo.json).
pub fn demo(now: i64) -> (Vec<TerminalSession>, Settings) {
    let mut v: Value = serde_json::from_str(include_str!("terminals-demo.json")).unwrap_or_default();
    crate::infra::times(&mut v, now);
    (serde_json::from_value(v["sessions"].clone()).unwrap_or_default(), serde_json::from_value(v["settings"].clone()).unwrap_or_default())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_as_the_web() {
        let (list, s) = demo(1_800_000_000);
        assert_eq!(list.len(), 3);
        assert_eq!(line(&list[0]), "Server · nas-01");
        assert_eq!(sub(&list[0]), "Host shell · nas-01 · /bin/bash");
        assert_eq!(line(&list[1]), "Container jellyfin · nas-01");
        assert_eq!(line(&list[2]), "SSH Login as deploy · media-02");
        let it = items(&list, &list[1].id);
        assert!(it[1].active && !it[0].active);
        assert_eq!(it[0].tone, 1);
        assert_eq!(s.idle_minutes, 60);
    }

    #[test]
    fn new_terminal_follows_the_choice() {
        let data = json!({
            "envs": [{"id": "e1", "name": "nas-01", "agent": true}, {"id": "e2", "name": "media-02", "agent": false}],
            "containers": {"e1": [{"name": "db", "image": "postgres:16"}], "e2": []},
            "ssh": {"e1": {"enabled": true, "ready": true, "logins": [{"login": "deploy"}]}},
            "teleport": {"e1": null, "e2": null},
            "logins": {}
        });
        let mut f = new_form(data);
        (f.adjust)(&mut f);
        assert_eq!(f.get("target").map(|x| x.choice()), Some("container"));
        assert!(!f.get("container").unwrap().hidden);
        f.field("target").unwrap().chosen = 1;
        (f.adjust)(&mut f);
        assert_eq!(f.get("target").map(|x| x.choice()), Some("server"));
        assert!(!f.get("login").unwrap().hidden);
        f.field("login").unwrap().choose("deploy");
        (f.adjust)(&mut f);
        assert!(f.get("shell").unwrap().hidden);
        let body = f.body();
        assert_eq!(body["login"], "deploy");
        assert_eq!(body["target"], "server");
    }
}
