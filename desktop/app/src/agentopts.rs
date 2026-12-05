//! Change Agent Options as the web's (web/src/modules/agents/
//! AgentOptionsDialog.tsx, agentOptions.ts): tick what a Server should
//! allow, and Core writes the command that changes it, to run on the
//! Server. WeManageIt cannot switch these on itself, so a compromised
//! account cannot give itself more access. The dialog then waits for the
//! agent to reconnect reporting the options asked for.

use std::cell::RefCell;
use std::collections::BTreeSet;

use serde_json::{json, Value};

use crate::forms::{Field, Form, Kind};
use crate::App;

/// An option the agent runs with: its flag, name, what it allows, its
/// risk (risk_off only while unticked), whether it needs the system
/// service, and what ticking it also needs.
pub struct Opt {
    pub id: &'static str,
    pub name: &'static str,
    pub about: &'static str,
    pub risk: &'static str,
    pub risk_off: &'static str,
    pub systemd_only: bool,
    pub implies: &'static [&'static str],
    // A plural name takes "are" ("Backups are not enabled").
    pub plural: bool,
}

const fn opt(id: &'static str, name: &'static str, about: &'static str, risk: &'static str, plural: bool, systemd_only: bool) -> Opt {
    Opt { id, name, about, risk, risk_off: "", systemd_only, implies: &[], plural }
}

/// The agent's opt-in options, in the web's order.
pub const OPTIONS: [Opt; 16] = [
    opt("host-root", "Host Management", "Browse the Server's files, disks and installed packages, read-only.", "Reads Every File", false, false),
    opt("backups", "Backups", "Back up folders and Docker volumes with restic, to repositories set in WeManageIt.", "", true, false),
    Opt {
        implies: &["backups"],
        ..opt(
            "backup-commands",
            "Backup Commands",
            "Run backup hooks, database dumps and recovery checks as the agent's user. Includes Backups.",
            "Runs Commands",
            true,
            false,
        )
    },
    Opt {
        implies: &["backups"],
        ..opt(
            "machine-backups",
            "Machine Images",
            "Image every file system or whole disk, with the disk layout for bare-metal restores. Includes Backups.",
            "Reads Every File",
            true,
            true,
        )
    },
    opt(
        "builds",
        "Image Builds",
        "Build Docker images here, including their pre-build commands. Refused while Docker is restricted.",
        "Runs Commands",
        true,
        false,
    ),
    opt("projects", "Git Stack Files", "Deploy Git Stacks and Compose projects with their repository's files, so relative paths work.", "", true, true),
    opt("terminal", "Host Terminal", "Administrators open root shells on this Server from Terminals.", "Root Access", false, true),
    Opt {
        implies: &["host-root"],
        ..opt(
            "os-updates",
            "OS Updates",
            "Upgrade packages and restart services or the Server from reviewed plans. Includes Host Management.",
            "Root Access",
            true,
            true,
        )
    },
    opt(
        "host-scripts",
        "Host Scripts",
        "Administrators run scripts on this Server, outside the agent's sandbox, as root or the users set on the Server.",
        "Root Access",
        true,
        true,
    ),
    Opt {
        implies: &["host-root"],
        ..opt(
            "compliance-tools",
            "Compliance Tools",
            "Run Lynis, OpenSCAP and kube-bench as root when they are installed. Includes Host Management.",
            "Root Access",
            true,
            true,
        )
    },
    opt("uptime", "Uptime Checks", "Check Status monitors from this Server too, so outages are confirmed from more than one place.", "", true, false),
    opt("tunnel", "SSH Logins", "sshd trusts WeManageIt's short-lived SSH certificates, reached through the agent.", "", true, true),
    opt("file-connector", "LAN File Sharing", "Present File Sharing shares to this Server's own network over NFS, read-only.", "", false, true),
    opt("plugin-relay", "Plugin Relay", "Let installed plugins reach the hosts they declare through this Server.", "", false, false),
    opt(
        "system-roots",
        "Trust System Authorities",
        "Also trust the system's certificate authorities for WeManageIt's HTTPS, as while it moves to a public certificate.",
        "",
        true,
        false,
    ),
    Opt {
        risk_off: "Root Access",
        ..opt(
            "docker-restricted",
            "Restrict Docker",
            "Refuse privileged containers, host paths, host namespaces, devices, Docker plugins and image builds from WeManageIt.",
            "",
            false,
            false,
        )
    },
];

pub fn by_id(id: &str) -> Option<&'static Opt> {
    OPTIONS.iter().find(|o| o.id == id)
}

/// The options given and those they need (Machine Images needs Backups).
pub fn with_implied<'a>(ids: impl IntoIterator<Item = &'a str>) -> BTreeSet<String> {
    fn add(out: &mut BTreeSet<String>, id: &str) {
        if out.insert(id.to_string()) {
            for i in by_id(id).map(|o| o.implies).unwrap_or(&[]) {
                add(out, i);
            }
        }
    }
    let mut out = BTreeSet::new();
    for id in ids {
        add(&mut out, id);
    }
    out
}

/// The ticked options that need `id`, so it cannot be unticked.
fn implied_by(id: &str, ticked: &BTreeSet<String>) -> Vec<&'static Opt> {
    OPTIONS.iter().filter(|o| ticked.contains(o.id) && o.implies.contains(&id)).collect()
}

/// Whether the option can be set for an install method: in a container
/// only the options compose.yaml can carry.
pub fn available(o: &Opt, method: &str) -> bool {
    !(o.systemd_only && (method == "docker" || method == "kubernetes"))
}

/// A row's badges: its state against what the agent reports (None when it
/// does not), then its risk. Tones as Tag's: 0 neutral, 1 good, 2
/// warning, 3 bad.
pub fn tags(o: &Opt, ticked: bool, current: Option<&BTreeSet<String>>, method: &str) -> Vec<(String, i32)> {
    if !available(o, method) {
        return vec![("Needs the System Service".into(), 0)];
    }
    let mut out = vec![];
    match current {
        None => out.push(("Unknown".into(), 0)),
        Some(c) if c.contains(o.id) => out.push(if ticked { ("On Now".into(), 1) } else { ("Will Turn Off".into(), 2) }),
        Some(_) if ticked => out.push(("Will Turn On".into(), 2)),
        _ => {}
    }
    let risk = if !o.risk.is_empty() {
        o.risk
    } else if !ticked {
        o.risk_off
    } else {
        ""
    };
    if !risk.is_empty() {
        out.push((risk.into(), 3));
    }
    out
}

/// The field of POST /api/agents/install that sets an option on a new
/// Server; empty for options not offered there.
pub fn install_key(id: &str) -> &'static str {
    match id {
        "host-root" => "hostManagement",
        "backups" => "backups",
        "backup-commands" => "backupCommands",
        "machine-backups" => "machineBackups",
        "builds" => "builds",
        "projects" => "projects",
        "terminal" => "terminal",
        "os-updates" => "osUpdates",
        "host-scripts" => "hostScripts",
        "compliance-tools" => "complianceTools",
        "uptime" => "uptime",
        "tunnel" => "sshCertificates",
        "file-connector" => "fileConnector",
        "plugin-relay" => "pluginRelay",
        "docker-restricted" => "dockerRestricted",
        _ => "",
    }
}

/// A row's badges in the New Server dialog: Suggested, then its risk.
pub fn onboarding_tags(o: &Opt, ticked: bool, method: &str) -> Vec<(String, i32)> {
    if !available(o, method) {
        return vec![("Needs the System Service".into(), 0)];
    }
    let mut out = vec![];
    if matches!(o.id, "backups" | "docker-restricted") {
        out.push(("Suggested".into(), 1));
    }
    let risk = if !o.risk.is_empty() {
        o.risk
    } else if !ticked {
        o.risk_off
    } else {
        ""
    };
    if !risk.is_empty() {
        out.push((risk.into(), 3));
    }
    out
}

/// Ticks a list of option rows (item 12, labelled by the option's name) as
/// the web's list does: ticking one ticks what it needs, a needed one
/// cannot be unticked, and options the method cannot carry are off.
/// before is what was ticked; returns what is now.
pub fn tick_rows(rows: &mut [&mut Field], before: &BTreeSet<String>, method: &str) -> BTreeSet<String> {
    let mut now = before.clone();
    for f in rows.iter() {
        let Some(o) = OPTIONS.iter().find(|o| o.name == f.label) else { continue };
        let was = available(o, method) && before.contains(o.id);
        if f.on && !was {
            now.extend(with_implied([o.id]));
        } else if !f.on && was {
            now.remove(o.id);
        }
    }
    for f in rows.iter_mut() {
        let Some(o) = OPTIONS.iter().find(|o| o.name == f.label) else { continue };
        let can = available(o, method);
        let on = can && now.contains(o.id);
        let needed: Vec<&Opt> = if on { implied_by(o.id, &now).into_iter().filter(|n| available(n, method)).collect() } else { vec![] };
        f.on = on;
        f.disabled = !can || !needed.is_empty();
        f.across = !can;
        f.hint = o.about.to_string();
        if !needed.is_empty() {
            f.hint.push_str(&format!(" Needed by {}.", needed.iter().map(|n| n.name).collect::<Vec<_>>().join(" and ")));
        }
        f.chips = onboarding_tags(o, on, method);
    }
    now
}

fn s<'a>(v: &'a Value, k: &str) -> &'a str {
    v[k].as_str().unwrap_or("")
}

/// The dialog's state.
#[derive(Clone, Default)]
struct State {
    /// Servers it can be for (not revoked, not recovery), as /api/agents.
    servers: Vec<Value>,
    chosen: String,
    ticked: BTreeSet<String>,
    result: Option<Value>,
    error: String,
    copied: bool,
    /// The Server as last read while waiting for it to reconnect.
    reported: Option<Value>,
    /// Core's address, which the command connects back to.
    core: String,
    /// Which request is the latest.
    asked: u64,
    polling: bool,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
}

impl State {
    fn host(&self) -> Option<&Value> {
        self.servers.iter().find(|x| s(x, "id") == self.chosen)
    }
    fn method(&self) -> String {
        self.host().map(|h| s(h, "method")).filter(|m| !m.is_empty()).unwrap_or("unknown").to_string()
    }
    fn name(&self) -> String {
        self.host().map(|h| s(h, "name").to_string()).unwrap_or_else(|| "this Server".into())
    }
    /// What the agent reports it runs with; None from older agents.
    fn current(&self) -> Option<BTreeSet<String>> {
        let list = self.host()?["options"].as_array()?;
        Some(list.iter().filter_map(|x| x.as_str()).filter(|x| by_id(x).is_some()).map(str::to_string).collect())
    }
    fn wanted(&self) -> Vec<String> {
        let m = self.method();
        OPTIONS.iter().filter(|o| self.ticked.contains(o.id) && available(o, &m)).map(|o| o.id.to_string()).collect()
    }
    fn unchanged(&self) -> bool {
        let m = self.method();
        self.current().is_some_and(|c| OPTIONS.iter().all(|o| !available(o, &m) || c.contains(o.id) == self.ticked.contains(o.id)))
    }
    /// The agent came back reporting the options asked for.
    fn done(&self) -> bool {
        let m = self.method();
        let Some(r) = &self.reported else { return false };
        let Some(list) = r["options"].as_array() else { return false };
        let has = |id: &str| list.iter().any(|x| x.as_str() == Some(id));
        r["online"].as_bool() == Some(true) && OPTIONS.iter().all(|o| !available(o, &m) || has(o.id) == self.ticked.contains(o.id))
    }
    /// The ticks to start from: what the agent runs with, plus what was
    /// asked for.
    fn start(&mut self, need: &[String]) {
        let mut start: Vec<String> = self.current().map(|c| c.into_iter().collect()).unwrap_or_default();
        start.extend(need.iter().cloned());
        if self.current().is_none() && self.host().is_some_and(|h| h["dockerRestricted"].as_bool() == Some(true)) {
            start.push("docker-restricted".into());
        }
        self.ticked = with_implied(start.iter().map(String::as_str));
        self.reported = None;
        self.result = None;
    }
    /// The text to copy: the command, or for Docker the compose lines.
    fn text(&self) -> String {
        let Some(r) = &self.result else { return String::new() };
        if self.method() == "docker" {
            r["flags"]
                .as_array()
                .map(|f| f.iter().filter_map(|x| x.as_str()).map(|x| format!("      - {x}")).collect::<Vec<_>>().join("\n"))
                .unwrap_or_default()
        } else {
            s(r, "command").to_string()
        }
    }
    fn flags(&self) -> String {
        self.result.as_ref().and_then(|r| r["flags"].as_array()).map(|f| f.iter().filter_map(|x| x.as_str()).collect::<Vec<_>>().join(" ")).unwrap_or_default()
    }
}

fn note(text: impl Into<String>) -> Field {
    Field::new("", "", Kind::Note).hint(&text.into())
}

/// A paragraph at body size (the web's plain p).
fn para(text: impl Into<String>) -> Field {
    let mut f = note(text);
    f.item = 13;
    f
}

fn fields(st: &State) -> Vec<Field> {
    let product = crate::nav::product();
    let mut out = vec![para(format!(
        "Tick what this Server should allow, then run the command on it. {product} cannot switch these on itself, so a compromised account cannot give itself more access."
    ))];
    let Some(_) = st.host() else {
        let mut list = vec![(String::new(), "Choose a Server…".to_string())];
        list.extend(st.servers.iter().map(|x| (s(x, "id").to_string(), s(x, "name").to_string())));
        let mut f = Field::new("", "Server", Kind::Select(list));
        f.group = "server";
        out.push(f);
        return out;
    };
    let name = st.name();
    let method = st.method();
    let current = st.current();
    if current.is_none() {
        let mut n = note(format!(
            "{name}'s agent does not say which options it runs with (it is older than this version of {product}). Tick everything it should keep: options left unticked are turned off."
        ));
        n.frame = 4;
        out.push(n);
    }
    let last = OPTIONS.len() - 1;
    for (i, o) in OPTIONS.iter().enumerate() {
        let can = available(o, &method);
        let on = can && st.ticked.contains(o.id);
        let needed: Vec<&Opt> = if on { implied_by(o.id, &st.ticked).into_iter().filter(|n| available(n, &method)).collect() } else { vec![] };
        let mut about = o.about.to_string();
        if !needed.is_empty() {
            about.push_str(&format!(" Needed by {}.", needed.iter().map(|n| n.name).collect::<Vec<_>>().join(" and ")));
        }
        let mut f = Field::new("", o.name, Kind::Check).hint(&about);
        f.item = 12;
        f.on = on;
        f.disabled = !can || !needed.is_empty();
        f.across = !can;
        f.chips = tags(o, on, current.as_ref(), &method);
        f.frame = if i == 0 {
            1
        } else if i == last {
            3
        } else {
            2
        };
        f.group = "opt";
        out.push(f);
    }
    out.push(note("Other settings, such as stack directories, checkouts and Core's certificate authority, are kept as they are."));
    let wanted = st.wanted();
    match method.as_str() {
        "docker" => {
            out.push(para(format!(
                "{name}'s agent runs in a Docker container, so the install command's option change does not apply. As root on {name}, edit /opt/wemanageit-agent/compose.yaml: under command, keep the -core, -name and -ca lines and replace the others with these, then run docker compose -f /opt/wemanageit-agent/compose.yaml up -d."
            )));
            if wanted.iter().any(|w| w == "host-root") {
                out.push(note("Host Management also needs - /:/host:ro under volumes."));
            }
            if wanted.iter().any(|w| w == "backups") {
                out.push(note("Backups also need - /var/lib/docker/volumes:/var/lib/docker/volumes:ro under volumes."));
            }
        }
        "kubernetes" => {
            let flags = st.flags();
            out.push(para(format!(
                "{name}'s agent runs in Kubernetes. Set these flags in the agent Deployment's args: {}.",
                if flags.is_empty() { "none" } else { flags.as_str() }
            )));
        }
        m => {
            let mut said = format!("Run on {name} as root.");
            if m == "unknown" {
                let flags = st.flags();
                said.push_str(&format!(
                    " {product} cannot tell how this agent was installed: this is for the system service from the install command. Otherwise, start the agent with {}.",
                    if flags.is_empty() { "no options" } else { flags.as_str() }
                ));
            }
            out.push(para(said));
        }
    }
    if method != "kubernetes" {
        let docker = method == "docker";
        let mut c = Field::new("", if docker { "Command Flags" } else { "Command" }, Kind::Multi);
        c.value = st.text();
        c.mono = true;
        c.disabled = true;
        c.rows = if docker { 6 } else { 4 };
        c.group = "command";
        let pinned = !docker && st.result.as_ref().is_some_and(|r| r["pinnedAuthority"].as_bool() == Some(true));
        let empty = c.value.is_empty();
        out.push(c);
        if pinned {
            out.push(note("Core uses its own certificate authority, so the command first fetches it and checks its fingerprint."));
        }
        // Copy under the box and its hint, as the web's button row.
        let mut c = note("");
        c.button = if st.copied {
            "Copied".into()
        } else if docker {
            "Copy Flags".into()
        } else {
            "Copy Command".into()
        };
        c.lead = if st.copied { CHECK } else { COPY };
        c.button_off = if empty { 1 } else { 0 };
        c.group = "copy";
        out.push(c);
    }
    let left: Vec<String> = st
        .result
        .as_ref()
        .and_then(|r| r["unavailable"].as_array())
        .map(|l| l.iter().filter_map(|x| x.as_str()).map(|id| by_id(id).map(|o| o.name.to_string()).unwrap_or_else(|| id.to_string())).collect())
        .unwrap_or_default();
    if !left.is_empty() {
        out.push(note(format!("Left out, as they need the system service: {}.", left.join(", "))));
    }
    let status = if current.is_none() {
        format!("{product} cannot confirm the change, as this agent does not report its options; the command says whether the agent restarted.")
    } else if st.unchanged() {
        format!("These are the options {name} runs with now.")
    } else if st.done() {
        format!("{name} reconnected with the new options.")
    } else {
        format!("Waiting for {name} to reconnect with the new options…")
    };
    // Muted at body size, as the web's status line.
    let mut n = note(status);
    n.item = 6;
    out.push(n);
    out
}

const COPY: &str = "M8 8h12a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H10a2 2 0 0 1-2-2V10a2 2 0 0 1 2-2z M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2";
const CHECK: &str = "M20 6 9 17l-5-5";

fn form(st: &State) -> Form {
    let mut f = Form::new("agent-options", &format!("Change Agent Options · {}", st.name()), "POST", "", fields(st));
    f.medium = true;
    f.submit = String::new();
    f.cancel = "Close".into();
    if st.done() {
        // Done, as the web's primary button once the agent is back.
        f.submit = "Done".into();
        f.cancel = String::new();
        f.local = Some(|app, _| app.close_form());
    }
    f.error = st.error.clone();
    f.act = Some(act);
    f.watch = Some(watch);
    f
}

fn is_ours(f: &Form) -> bool {
    f.title.starts_with("Change Agent Options")
}

/// Shows the state in the open dialog.
fn paint(app: &App) {
    let st = STATE.with(|x| x.borrow().clone());
    {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut().filter(|f| is_ours(f)) else { return };
        let next = form(&st);
        f.title = next.title;
        f.fields = next.fields;
        f.error = next.error;
        f.submit = next.submit;
        f.cancel = next.cancel;
        f.local = next.local;
    }
    app.form_paint(true);
}

/// Opens the dialog for a Server (by id, else name), with options to tick
/// from the start (those a refusal asked for).
pub fn open(app: &App, server: &str, name: &str, need: Vec<String>) {
    let core = app.client().map(|c| c.base_url().trim_end_matches('/').to_string()).unwrap_or_default();
    STATE.with(|x| *x.borrow_mut() = State { core, ..Default::default() });
    app.open_form(form(&STATE.with(|x| x.borrow().clone())));
    let Some(client) = app.client() else { return };
    let (server, name) = (server.to_string(), name.to_string());
    app.rt.spawn(async move {
        let r = client.call("GET", "/api/agents", &[], None).await;
        crate::on_ui(move |app, _| {
            STATE.with(|x| {
                let mut st = x.borrow_mut();
                match r {
                    Ok(v) => {
                        st.servers = v
                            .as_array()
                            .cloned()
                            .unwrap_or_default()
                            .into_iter()
                            .filter(|x| x["revoked"].as_bool() != Some(true) && x["recovery"].as_bool() != Some(true))
                            .collect();
                        let hit = st
                            .servers
                            .iter()
                            .find(|x| s(x, "id") == server)
                            .or_else(|| st.servers.iter().find(|x| s(x, "name") == if name.is_empty() { &server } else { &name }));
                        st.chosen = hit.map(|h| s(h, "id").to_string()).unwrap_or_default();
                        st.start(&need);
                    }
                    Err(e) => st.error = crate::pages::explain(&e),
                }
            });
            paint(app);
            ask(app);
        });
    });
}

/// Asks Core for the command (it changes nothing), 400ms after the last
/// change, as the web's.
fn ask(app: &App) {
    let (id, body, n) = STATE.with(|x| {
        let mut st = x.borrow_mut();
        st.asked += 1;
        (st.chosen.clone(), json!({"options": st.wanted(), "core": st.core}), st.asked)
    });
    if id.is_empty() {
        return;
    }
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        tokio::time::sleep(std::time::Duration::from_millis(400)).await;
        let r = client.call("POST", &wemanageit::path("/api/agents/{id}/options-command", &[("id", &id)]), &[], Some(body)).await;
        crate::on_ui(move |app, _| {
            let latest = STATE.with(|x| {
                let mut st = x.borrow_mut();
                if st.asked != n {
                    return false;
                }
                match r {
                    Ok(v) => {
                        st.result = Some(v);
                        st.error.clear();
                    }
                    Err(e) => st.error = crate::pages::explain(&e),
                }
                true
            });
            if latest {
                paint(app);
                poll(app);
            }
        });
    });
}

/// Reads the Server every 3 seconds until it reconnects with the options
/// asked for, while the dialog is open.
fn poll(app: &App) {
    let go = STATE.with(|x| {
        let mut st = x.borrow_mut();
        let wait = st.host().is_some() && st.current().is_some() && !st.unchanged() && !st.done() && !st.polling;
        if wait {
            st.polling = true;
        }
        wait
    });
    if !go {
        return;
    }
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        tokio::time::sleep(std::time::Duration::from_secs(3)).await;
        let r = client.call("GET", "/api/agents", &[], None).await;
        crate::on_ui(move |app, _| {
            STATE.with(|x| {
                let mut st = x.borrow_mut();
                st.polling = false;
                if let Ok(v) = r {
                    let id = st.chosen.clone();
                    st.reported = v.as_array().and_then(|l| l.iter().find(|x| s(x, "id") == id).cloned());
                }
            });
            if app.form.borrow().as_ref().is_some_and(is_ours) {
                paint(app);
                poll(app);
            }
        });
    });
}

/// A Server chosen or a box ticked.
fn watch(app: &App) {
    let read = app.form.borrow().as_ref().filter(|f| is_ours(f)).map(|f| {
        let server = f.fields.iter().find(|x| x.group == "server").map(|x| x.choice().to_string());
        let ticks: Vec<bool> = f.fields.iter().filter(|x| x.group == "opt").map(|x| x.on).collect();
        (server, ticks)
    });
    let Some((server, ticks)) = read else { return };
    let changed = STATE.with(|x| {
        let mut st = x.borrow_mut();
        if let Some(sv) = server.filter(|sv| !sv.is_empty() && *sv != st.chosen) {
            st.chosen = sv;
            st.start(&[]);
            return true;
        }
        if ticks.len() != OPTIONS.len() {
            return false;
        }
        let method = st.method();
        let mut next = st.ticked.clone();
        for (o, on) in OPTIONS.iter().zip(ticks) {
            let was = available(o, &method) && st.ticked.contains(o.id);
            if on && !was {
                next.extend(with_implied([o.id]));
            } else if !on && was {
                next.remove(o.id);
            }
        }
        if next == st.ticked {
            return false;
        }
        st.ticked = next;
        st.reported = None;
        true
    });
    if changed {
        paint(app);
        ask(app);
    }
}

/// Copy Command (or Copy Flags).
fn act(app: &App, _i: usize, _which: usize) {
    let text = STATE.with(|x| x.borrow().text());
    if text.is_empty() {
        return;
    }
    let ok = arboard::Clipboard::new().and_then(|mut c| c.set_text(text)).is_ok();
    STATE.with(|x| {
        let mut st = x.borrow_mut();
        if ok {
            st.copied = true;
        } else {
            st.error = "Copy failed; select the command and copy it yourself.".into();
        }
    });
    paint(app);
    if ok {
        app.rt.spawn(async move {
            tokio::time::sleep(std::time::Duration::from_secs(2)).await;
            crate::on_ui(|app, _| {
                STATE.with(|x| x.borrow_mut().copied = false);
                paint(app);
            });
        });
    }
}

/// The dialog with set records, for screenshots: `servers` as /api/agents,
/// the first chosen, `result` as Core's answer.
/// A refusal because agent options are off on a server: the options it
/// asks for and the words for them ("Backups are").
#[derive(Clone, Debug, PartialEq)]
pub struct Block {
    pub options: Vec<String>,
    pub title: String,
}

/// Which agent options a refusal asks for, or None when it is not one
/// (the web's parseBlock): "Restart the agent with -backups", "an agent
/// started with -host-root and -os-updates". Options another named one
/// includes are left out of the title.
pub fn parse_block(text: &str) -> Option<Block> {
    let low = text.to_ascii_lowercase();
    const LEAD: [&str; 8] = ["restarts the agent", "restart the agent", "restarts it", "restart it", "start it", "started", "agents", "agent"];
    let mut from = 0;
    while let Some(i) = low[from..].find(" with -") {
        let at = from + i;
        let before = &low[..at];
        let led = LEAD
            .iter()
            .any(|l| before.ends_with(l) && before[..before.len() - l.len()].chars().next_back().is_none_or(|c| !c.is_ascii_alphanumeric() && c != '_'));
        if led {
            if let Some(b) = block_of(&low[at + 6..]) {
                return Some(b);
            }
        }
        from = at + 1;
    }
    None
}

/// Reads "-a, -b and -c" from the start of s.
fn block_of(s: &str) -> Option<Block> {
    let b = s.as_bytes();
    let mut i = 0;
    let mut ids: Vec<String> = vec![];
    loop {
        if b.get(i) != Some(&b'-') || !b.get(i + 1).is_some_and(|c| c.is_ascii_lowercase()) {
            break;
        }
        let mut e = i + 1;
        while e < b.len() && (b[e].is_ascii_lowercase() || b[e] == b'-') {
            e += 1;
        }
        ids.push(s[i + 1..e].to_string());
        let rest = &s[e..];
        match [", and -", ", -", " and -", " or -"].iter().find(|sep| rest.starts_with(**sep)) {
            Some(sep) => i = e + sep.len() - 1,
            None => break,
        }
    }
    let mut known: Vec<String> = vec![];
    for id in ids {
        if by_id(&id).is_some() && !known.contains(&id) {
            known.push(id);
        }
    }
    if known.is_empty() {
        return None;
    }
    let named: Vec<&Opt> =
        known.iter().filter(|id| !known.iter().any(|o| by_id(o).is_some_and(|o| o.implies.contains(&id.as_str())))).filter_map(|id| by_id(id)).collect();
    let are = named.len() > 1 || named.first().is_some_and(|o| o.plural);
    let title = format!("{} {}", named.iter().map(|o| o.name).collect::<Vec<_>>().join(" and "), if are { "are" } else { "is" });
    Some(Block { options: known, title })
}

/// The plain explanation of a block on a server (the web's blockText).
pub fn block_text(b: &Block, server: &str) -> String {
    format!("{} not enabled on {}. This is switched on from the server, not from WeManageIt.", b.title, if server.is_empty() { "this Server" } else { server })
}

/// What to show for an error: the explanation and the key of its Change
/// Agent Options button when it is a block, or the error as it is and no
/// key.
pub fn shown(error: &str, server: &str, name: &str) -> (String, String) {
    match parse_block(error) {
        Some(b) => (block_text(&b, name), block_key(&b, server, name)),
        None => (error.to_string(), String::new()),
    }
}

/// The key a Change Agent Options button carries: server id, its name and
/// the options, so a click opens the dialog with them ticked.
pub fn block_key(b: &Block, server: &str, name: &str) -> String {
    format!("agent-block|{}|{}|{}", server.replace('|', ""), name.replace('|', ""), b.options.join(","))
}

/// Opens Change Agent Options from a block's key; false when it is not one.
pub fn open_key(app: &App, key: &str) -> bool {
    let mut p = key.splitn(4, '|');
    if p.next() != Some("agent-block") {
        return false;
    }
    let (server, name) = (p.next().unwrap_or(""), p.next().unwrap_or(""));
    let need = p.next().unwrap_or("").split(',').filter(|x| !x.is_empty()).map(str::to_string).collect();
    open(app, server, name, need);
    true
}

pub fn demo_form(servers: &Value, chosen: &str, result: Value, need: &[&str]) -> Form {
    let mut st = State { servers: servers.as_array().cloned().unwrap_or_default(), chosen: chosen.into(), ..Default::default() };
    st.start(&need.iter().map(|x| x.to_string()).collect::<Vec<_>>());
    st.result = Some(result);
    form(&st)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn blocks_read_as_the_web() {
        let b = parse_block("Backups are off on this Server: restart the agent with -backups.").unwrap();
        assert_eq!(b.options, vec!["backups"]);
        assert_eq!(block_text(&b, "web-1"), "Backups are not enabled on web-1. This is switched on from the server, not from WeManageIt.");
        let b = parse_block("Restart it with -host-root and -os-updates").unwrap();
        assert_eq!(b.options, vec!["host-root", "os-updates"]);
        assert_eq!(b.title, "OS Updates are");
        let b = parse_block("needs an agent with -host-root").unwrap();
        assert_eq!(b.title, "Host Management is");
        let b = parse_block("Start it with -terminal, -tunnel or -uptime").unwrap();
        assert_eq!(b.options, vec!["terminal", "tunnel", "uptime"]);
        assert!(parse_block("reagent with -backups").is_none());
        assert!(parse_block("restart the agent with -nonsense").is_none());
        assert!(parse_block("connection refused").is_none());
        let (text, key) = shown("Restart the agent with -backups", "e1", "web-1");
        assert!(text.starts_with("Backups are not enabled on web-1."));
        assert_eq!(key, "agent-block|e1|web-1|backups");
    }

    #[test]
    fn implied_and_tags_follow_the_web() {
        let t = with_implied(["os-updates", "machine-backups"]);
        assert!(t.contains("host-root") && t.contains("backups"));
        assert_eq!(implied_by("backups", &t).len(), 1);
        let current: BTreeSet<String> = ["backups".to_string()].into();
        let b = by_id("backups").unwrap();
        assert_eq!(tags(b, true, Some(&current), "systemd"), vec![("On Now".to_string(), 1)]);
        assert_eq!(tags(b, false, Some(&current), "systemd"), vec![("Will Turn Off".to_string(), 2)]);
        let d = by_id("docker-restricted").unwrap();
        assert_eq!(tags(d, false, None, "systemd"), vec![("Unknown".to_string(), 0), ("Root Access".to_string(), 3)]);
        assert_eq!(tags(by_id("terminal").unwrap(), false, None, "docker"), vec![("Needs the System Service".to_string(), 0)]);
    }

    #[test]
    fn docker_copies_the_compose_lines() {
        let servers = json!([{"id": "e1", "name": "nas-01", "online": true, "method": "docker", "options": ["backups"]}]);
        let f = demo_form(&servers, "e1", json!({"method": "docker", "command": "", "flags": ["-backups"], "unavailable": [], "pinnedAuthority": false}), &[]);
        let c = f.fields.iter().find(|x| x.group == "command").unwrap();
        assert_eq!(c.label, "Command Flags");
        assert_eq!(c.value, "      - -backups");
        assert_eq!(f.fields.iter().find(|x| x.group == "copy").unwrap().button, "Copy Flags");
    }
}
