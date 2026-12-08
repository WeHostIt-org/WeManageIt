//! The Servers page as the web's: one card per agent-managed Server (an
//! icon tile and its state, the name and tags, label and value rows, then
//! its buttons), the SSH Servers and the Onboarding Keys under them, and
//! Approve, Wake and Revoke.

use std::sync::Mutex;

use serde_json::{json, Value};
use slint::{Model, ModelRc, VecModel};
use wemanageit::Client;
use wmi_desktop_core::models::{Agent, AgentKey, Environment, EnvironmentConnection, SshServer};

use crate::forms::{Field, Form, Kind};
use crate::operations::{now, when};
use crate::rows::{cell, columns, row};
use crate::{ActionItem, CardButtons, ListSection, TableRow};

/// What the Servers page read besides its rows.
#[derive(Default, Clone)]
pub struct Fleet {
    pub agents: Vec<Agent>,
    /// None when you may not see them (not an administrator).
    pub keys: Option<Vec<AgentKey>>,
    pub ssh: Option<Vec<SshServer>>,
}

static FLEET: Mutex<Option<Fleet>> = Mutex::new(None);

pub fn fleet() -> Fleet {
    FLEET.lock().ok().and_then(|f| f.clone()).unwrap_or_default()
}

/// Reads the agents, keys and SSH Servers; the rows are the agents, as
/// environments so the page's other actions work on them.
/// `backups`: WeRecoverIt's administrators also read each Server's backups
/// (recover.rs). `files`: whether the edition runs SSH Servers (Files).
pub async fn fetch(client: &Client, backups: bool, files: bool) -> wemanageit::Result<Vec<Environment>> {
    let (agents, keys, ssh, list) = tokio::join!(
        client.call_as::<Option<Vec<Agent>>>("GET", "/api/agents", &[], None),
        client.call_as::<Option<Vec<AgentKey>>>("GET", "/api/agent-keys", &[], None),
        async {
            if files {
                client.call_as::<Option<Vec<SshServer>>>("GET", "/api/ssh-servers", &[], None).await.ok()
            } else {
                None
            }
        },
        async {
            if backups {
                crate::recover::fetch_list(client).await
            } else {
                None
            }
        },
    );
    crate::recover::keep_list(list);
    let agents = agents?.unwrap_or_default();
    let envs = agents.iter().map(env).collect();
    store(Fleet { agents, keys: keys.ok().map(Option::unwrap_or_default), ssh: ssh.map(Option::unwrap_or_default) });
    Ok(envs)
}

pub fn store(f: Fleet) {
    if let Ok(mut slot) = FLEET.lock() {
        *slot = Some(f);
    }
}

pub fn env(a: &Agent) -> Environment {
    Environment {
        id: a.id.clone(),
        name: a.name.clone(),
        // An agent-managed Server's endpoint, as Core keeps it.
        endpoint: format!("agent://{}", a.id),
        kind: a.kind.clone(),
        tags: a.tags.clone(),
        connection: Some(EnvironmentConnection { asleep: a.asleep, last_seen: a.last_seen.clone(), mode: a.mode.clone(), ..Default::default() }),
        has_tls: false,
    }
}

/// The web's badge: Revoked, Waiting for approval, Offline (or Can't verify
/// Core), Asleep or Online.
pub fn state(a: &Agent) -> (&'static str, i32) {
    if a.revoked {
        ("Revoked", 3)
    } else if !a.approved {
        ("Waiting for approval", 0)
    } else if !a.online {
        if a.trust_problem.is_some() {
            ("Can't verify Core", 3)
        } else {
            ("Offline", 0)
        }
    } else if a.mode == "async" && a.asleep {
        ("Asleep", 1)
    } else {
        ("Online", 1)
    }
}

/// `5m`, `1h` or `90s`, as the web's.
pub(crate) fn every(s: i64) -> String {
    if s > 0 && s % 3600 == 0 {
        format!("{}h", s / 3600)
    } else if s > 0 && s % 60 == 0 {
        format!("{}m", s / 60)
    } else {
        format!("{s}s")
    }
}

pub(crate) fn transport(t: &str) -> &str {
    match t {
        "mtls" => "Mutual TLS",
        "tls" => "TLS (update the agent for mutual TLS)",
        "proxy" => "HTTPS to a reverse proxy",
        "local" => "This machine",
        "plain" => "Plain HTTP (not encrypted)",
        x => x,
    }
}

/// What the agent trusts for Core's certificate, in words.
pub(crate) fn trust_mode(m: &str) -> Option<&'static str> {
    match m {
        "pinned" => Some("Core's own authority only"),
        "both" => Some("Core's own authority and the system's"),
        "public" => Some("The system's authorities"),
        _ => None,
    }
}

/// A date as the browser shows it (11/20/2026), in this computer's time zone.
pub(crate) fn day(t: &str) -> String {
    let d = crate::imageupdates::local(t, crate::datetime::offset_minutes() as i64).0;
    if d.is_empty() {
        t.get(..10).unwrap_or(t).to_string()
    } else {
        d
    }
}

/// A moment as the browser shows it (11/20/2026, 4:41:00 AM).
pub(crate) fn stamp(t: &str) -> String {
    crate::rows::local_time(t, crate::datetime::offset_minutes() as i64)
}

/// The label and value rows of a card, as the web's.
pub(crate) fn details(a: &Agent) -> Vec<(&'static str, String)> {
    let mut d = vec![
        ("Runs", if a.kind == "kubernetes" { "In a Kubernetes cluster" } else { "Docker host" }.to_string()),
        ("Connection", if a.mode == "async" { format!("Async, checks in every {}", every(a.checkin_seconds)) } else { "Standard, always connected".into() }),
    ];
    if a.mode == "async" {
        d.push(("Last snapshot", a.snapshot_at.as_deref().map(stamp).unwrap_or_else(|| "None yet".into())));
    }
    d.push(("Last connected", stamp(&a.last_seen)));
    d.push(("Certificate expires", day(&a.certificate_expires)));
    if !a.transport.is_empty() {
        d.push(("Reaches Core over", format!("{}{}", transport(&a.transport), if a.require_mtls { " · mutual TLS required" } else { "" })));
    }
    if let Some(m) = trust_mode(&a.trust_mode) {
        d.push(("Trusts for Core", m.into()));
    }
    if let Some(p) = &a.trust_problem {
        d.push(("Can't verify Core", format!("Issued by {}; see Settings → Security → Agent Trust", p.issuer)));
    }
    if !a.approved {
        let tags = a.pending_tags.as_deref().unwrap_or_default();
        d.push((
            "Waiting for approval",
            format!(
                "Only read requests reach it until an administrator approves it{}.",
                if tags.is_empty() { String::new() } else { format!("; then it gets the tags {}", tags.join(", ")) }
            ),
        ));
    }
    d
}

/// Characters on a line of 13px text in a card's value column (1.2 of 2.2
/// of a third of a 1400px window) and across a whole card.
pub(crate) const VALUE: usize = 25;
pub(crate) const LINE: usize = 42;

/// Breaks text into lines of at most `width` characters at spaces, as the
/// web's wrap does; Slint's wrapped text can't size a card's row.
pub(crate) fn fold(s: &str, width: usize) -> String {
    let mut out = String::new();
    let mut line = 0;
    for w in s.split(' ') {
        let n = w.chars().count();
        if line > 0 && line + 1 + n > width {
            out.push('\n');
            line = 0;
        } else if line > 0 {
            out.push(' ');
            line += 1;
        }
        out.push_str(w);
        line += n;
    }
    out
}

/// A Server's card: the icon tile (sub "server"), its badge, its tags as
/// chips and its label and value rows.
pub fn card(a: &Agent) -> TableRow {
    let (badge, tone) = state(a);
    let mut cells = vec![cell(a.name.as_str(), "server", 0), cell(badge, "", tone)];
    cells.extend(a.tags.iter().flatten().map(|t| cell(t.as_str(), "", 50)));
    cells.extend(details(a).into_iter().map(|(l, v)| cell(fold(&v, VALUE), l, 51)));
    row(&a.id, cells)
}

/// Cards in rows of three, as `card`, each with room (a tone 53 cell, its
/// height in px) after its rows so every footer in a grid row starts at
/// the same line, as the web's card bodies share their row's height.
pub fn cards(agents: &[&Agent]) -> Vec<TableRow> {
    even(agents.iter().map(|a| card(a)).collect())
}

/// Gives each card in a row of three the room it lacks next to the
/// tallest, so their footers line up.
pub(crate) fn even(mut out: Vec<TableRow>) -> Vec<TableRow> {
    let heights: Vec<f32> = out.iter().map(body_height).collect();
    for (k, r) in out.iter_mut().enumerate() {
        let start = k / 3 * 3;
        let tallest = heights[start..(start + 3).min(heights.len())].iter().cloned().fold(0.0, f32::max);
        let room = tallest - heights[k];
        if room > 0.0 {
            let mut cells: Vec<crate::TableCell> = r.cells.iter().collect();
            cells.push(cell(format!("{room}"), "", 53));
            *r = row(&r.id, cells);
        }
    }
    out
}

/// What a card's tags and rows take in the desktop's card (layout.slint's
/// RichCard): the chips' 26px, and per row its 17px lines and 10px gap.
fn body_height(r: &TableRow) -> f32 {
    let mut h = 0.0;
    let mut tags = false;
    for c in r.cells.iter() {
        match c.tone {
            50 => tags = true,
            51 => h += 17.0 * (c.text.matches('\n').count() + 1) as f32 + 10.0,
            // WeRecoverIt's Backups block (recover.rs): its heading, rows,
            // sentence and foot.
            54 => h += 37.0,
            55 | 56 => h += 17.0 * (c.text.matches('\n').count() + 1) as f32 + 8.0,
            57 => h += 4.0,
            _ => {}
        }
    }
    h + if tags { 26.0 } else { 0.0 }
}

/// Any height above zero draws the web's rich cards, each grid row as tall
/// as its tallest card.
pub const RICH: f32 = 1.0;

pub(crate) fn act(id: &str, label: &str, primary: bool) -> ActionItem {
    ActionItem { id: id.into(), label: label.into(), primary, needs_row: true, danger: false }
}

/// A card's buttons, as the web's one left-aligned row that wraps: Approve
/// first while it waits (administrators), View Containers (or View
/// Cluster), then for administrators Edit, Change Agent Options, SSH
/// Certificates, Wake and Revoke.
pub fn buttons(a: &Agent, admin: bool) -> CardButtons {
    let mut items = vec![];
    if admin && !a.approved && !a.revoked {
        items.push(act("srv-approve", "Approve", true));
    }
    items.push(act("open", if a.kind == "kubernetes" { "View Cluster" } else { "View Containers" }, false));
    if admin {
        items.push(act("srv-edit", "@edit", false));
        if !a.revoked && !a.recovery {
            items.push(act("srv-opts", "Change Agent Options", false));
        }
        // SSH certificates are the step-ca module's.
        if !a.revoked && a.kind != "kubernetes" && crate::nav::serves_module("stepca") {
            items.push(act("srv-ssh", "SSH Certificates", false));
        }
        if a.mode == "async" && a.asleep && !a.revoked {
            items.push(act("srv-wake", "Wake", false));
        }
        if !a.revoked {
            items.push(act("srv-revoke", "Revoke", false));
        }
    }
    let starts = wrap(&items);
    CardButtons { items: ModelRc::new(VecModel::from(items)), starts: ModelRc::new(VecModel::from(starts)) }
}

/// A button's width in a card: 13px text and its padding, or an icon.
fn button_width(label: &str) -> f32 {
    if label.starts_with('@') {
        36.0
    } else {
        30.0 + label.chars().count() as f32 * 7.6
    }
}

/// The web wraps the buttons to fit the card (a third of a 1400px window,
/// less its padding): where each line starts. The first line starts at 0,
/// which tells RichCard to lay every line out from the left.
pub(crate) fn wrap(items: &[ActionItem]) -> Vec<i32> {
    const ROOM: f32 = 300.0;
    let mut starts = vec![];
    let mut used = ROOM + 1.0;
    for (i, b) in items.iter().enumerate() {
        let w = button_width(&b.label);
        if used + 8.0 + w > ROOM {
            starts.push(i as i32);
            used = w;
        } else {
            used += 8.0 + w;
        }
    }
    starts
}

fn address(s: &SshServer) -> String {
    if s.host.contains(':') {
        format!("[{}]:{}", s.host, s.port)
    } else if s.port == 22 || s.port == 0 {
        s.host.clone()
    } else {
        format!("{}:{}", s.host, s.port)
    }
}

// How many enrolments a key has had, as the web's Servers page words it:
// "1 of 1 enrolment used", "2 of 5 enrolments used", "3 enrolments · unlimited
// uses".
fn enrolments(uses: i64, max: i64) -> String {
    let noun = |n: i64| if n == 1 { "enrolment" } else { "enrolments" };
    if max > 0 {
        format!("{uses} of {max} {} used", noun(max))
    } else {
        format!("{uses} {} · unlimited uses", noun(uses))
    }
}

fn key_state(k: &AgentKey, today: &str) -> &'static str {
    if k.revoked {
        "Revoked"
    } else if !k.expires_at.is_empty() && k.expires_at.as_str() <= today {
        "Expired"
    } else if k.max_uses > 0 && k.uses >= k.max_uses {
        "Exhausted"
    } else {
        "Active"
    }
}

/// SSH Servers and Onboarding Keys, for administrators.
pub fn sections(f: &Fleet) -> ModelRc<ListSection> {
    let mut out = vec![];
    if let Some(ssh) = &f.ssh {
        let link = |id: &str| f.agents.iter().find(|a| a.id == id).map_or("Unknown Server".to_string(), |a| a.name.clone());
        let rows = ssh
            .iter()
            .map(|s| {
                let mut r = row(
                    &s.id,
                    vec![
                        cell(s.name.as_str(), "", 40),
                        cell(address(s), "", 44),
                        if s.credential_name.is_empty() { cell("Credential Deleted", "", 3) } else { cell(s.credential_name.as_str(), "", 0) },
                        cell(s.start_path.as_str(), "", 44),
                        cell(if s.environment.is_empty() { "—".to_string() } else { link(&s.environment) }, "", 0),
                    ],
                );
                // Edit; Remove is a permanent delete, the web view's.
                r.button = "@edit".into();
                r
            })
            .collect();
        out.push(ListSection {
            title: "SSH Servers".into(),
            text: "Servers reached over SFTP with an SSH Credential, without an agent. Each opens a Files page; linked to an agent-managed Server, it is also offered on that Server's Files tab.".into(),
            actions: ModelRc::new(VecModel::from(vec![ActionItem { id: "ssh-add".into(), label: "+  Add SSH Server".into(), primary: true, needs_row: false, danger: false }])),
            columns: columns(&[("Name", 200.0), ("Address", 200.0), ("Credential", 180.0), ("Start Folder", 160.0), ("Linked Server", 160.0)]),
            rows: crate::rows::model(rows),
            cards: false,
            buttons: ModelRc::default(),
            empty: "No SSH Servers yet.".into(),
            card_height: 0.0,
        });
    }
    if let Some(keys) = &f.keys {
        let today = crate::rows::date(now() / 86_400);
        let rows: Vec<TableRow> = keys
            .iter()
            .map(|k| {
                let mut cells = vec![cell(k.name.as_str(), "", 0), cell(key_state(k, &today), "", 0)];
                cells.push(cell(enrolments(k.uses, k.max_uses), "", 52));
                cells.push(cell(format!("Expires {}", when(&k.expires_at, now())), "", 52));
                let only = if k.server_name.is_empty() { String::new() } else { format!("Only for {}. ", k.server_name) };
                let approve = if k.auto_approve { "Servers get work at once." } else { "Servers wait for approval." };
                cells.push(cell(fold(&format!("{only}{approve}{}", if k.uptime { " Uptime vantage points." } else { "" }), LINE), "", 52));
                cells.extend(k.tags.iter().flatten().map(|t| cell(t.as_str(), "", 50)));
                row(&k.id, cells)
            })
            .collect();
        let buttons = keys
            .iter()
            .map(|k| CardButtons {
                items: ModelRc::new(VecModel::from(if k.revoked { vec![] } else { vec![act("key-revoke", "Revoke Key", false)] })),
                ..Default::default()
            })
            .collect::<Vec<_>>();
        out.push(ListSection {
            title: "Onboarding Keys".into(),
            text: "Reusable keys enrol new hosts with default tags. Revoking a key leaves existing Servers connected.".into(),
            actions: ModelRc::default(),
            columns: ModelRc::default(),
            rows: crate::rows::model(rows),
            cards: true,
            buttons: ModelRc::new(VecModel::from(buttons)),
            empty: "No onboarding keys yet.".into(),
            card_height: RICH,
        });
    }
    ModelRc::new(VecModel::from(out))
}

/// A workspace and its SSH Credentials: (id, name, [(id, name)]).
pub type Logins = Vec<(String, String, Vec<(String, String)>)>;

/// Add SSH Server, or Edit SSH Server for `s`, as the web's dialog: the
/// workspace chooses which SSH Credentials are offered.
pub fn ssh_form(s: Option<&SshServer>, logins: &Logins, agents: &[Agent]) -> Form {
    let (method, path, title) = match s {
        Some(s) => ("PUT", format!("/api/ssh-servers/{}", crate::operations::catalog::urlencode(&s.id)), "Edit SSH Server"),
        None => ("POST", "/api/ssh-servers".to_string(), "Add SSH Server"),
    };
    let mut name = Field::text("name", "Name").required().placeholder("web-01");
    let mut host = Field::text("host", "Host").required().placeholder("web-01.example.org").hint("A host name or address, without a port.");
    let mut port = Field::new("port", "Port", Kind::Number).required().value("22");
    let mut workspace = Field::new("workspace", "Workspace", Kind::Select(logins.iter().map(|(id, n, _)| (id.clone(), n.clone())).collect()))
        .required()
        .hint("The workspace whose SSH Credential logs in.");
    let credential = Field::new("credential", "SSH Credential", Kind::Select(vec![])).required();
    let mut start = Field::text("startPath", "Start Folder").value("/").hint("The folder the Files page opens.");
    let mut link = Field::new(
        "environment",
        "Linked Server",
        Kind::Select(
            std::iter::once((String::new(), "None".to_string()))
                .chain(agents.iter().filter(|a| a.kind != "kubernetes" && !a.revoked).map(|a| (a.id.clone(), a.name.clone())))
                .collect(),
        ),
    )
    .hint("Optional: an agent-managed Server whose Files tab also offers this SFTP route.");
    if let Some(s) = s {
        name.value = s.name.clone();
        host.value = s.host.clone();
        port.value = s.port.to_string();
        workspace.choose(&s.workspace);
        start.value = s.start_path.clone();
        link.choose(&s.environment);
    }
    let mut f = Form::new("ssh-server", title, method, path, vec![name, host, port, workspace, credential, start, link]);
    f.data = json!({
        "logins": logins.iter().map(|(id, _, c)| (id.clone(), Value::Array(c.iter().map(|(i, n)| json!([i, n])).collect()))).collect::<serde_json::Map<String, Value>>(),
        "credential": s.map(|s| s.credential.clone()).unwrap_or_default(),
    });
    f.editing = s.is_some();
    f.submit = if s.is_some() { "Save SSH Server" } else { "Add SSH Server" }.into();
    f.adjust = credentials;
    f.shape = |_, b| {
        b["port"] = json!(b["port"].as_str().and_then(|p| p.parse::<i64>().ok()).or_else(|| b["port"].as_i64()).unwrap_or(22));
        if b["startPath"].as_str().is_none_or(|p| p.trim().is_empty()) {
            b["startPath"] = json!("/");
        }
    };
    f.done = "SSH Server saved.".into();
    credentials(&mut f);
    f
}

/// The SSH Credentials of the chosen workspace, keeping the one chosen
/// while it is still offered.
fn credentials(f: &mut Form) {
    let ws = f.fields.iter().find(|x| x.key == "workspace").map(|x| x.choice().to_string()).unwrap_or_default();
    let list: Vec<(String, String)> = f.data["logins"][&ws]
        .as_array()
        .into_iter()
        .flatten()
        .map(|p| (p[0].as_str().unwrap_or_default().to_string(), p[1].as_str().unwrap_or_default().to_string()))
        .collect();
    let keep = f.fields.iter().find(|x| x.key == "credential").map(|x| x.choice().to_string()).filter(|c| !c.is_empty());
    let keep = keep.unwrap_or_else(|| f.data["credential"].as_str().unwrap_or_default().to_string());
    if let Some(x) = f.fields.iter_mut().find(|x| x.key == "credential") {
        x.hint = if list.is_empty() {
            "No SSH Credentials in this workspace yet. Add one under Connections → Credentials.".into()
        } else {
            "Logs in as its user, with its key or password. Its pinned host keys and allowed hosts apply.".into()
        };
        x.disabled = list.is_empty();
        x.kind = Kind::Select(list);
        x.chosen = 0;
        x.choose(&keep);
    }
}

/// Approve a Server: the fingerprint it shows, checked against Core's.
pub fn approve_form(a: &Agent) -> Form {
    let short: String = a.fingerprint.chars().take(8).collect();
    let mut intro = format!(
        "Check that this is the machine you installed: the agent printed its identity fingerprint when it enrolled (in its log, or on the console of a recovery system). Core has {short}… on record."
    );
    if a.recovery {
        intro.push_str(" Recovery Servers are sent restore secrets, so the fingerprint is required.");
    }
    let mut fp = Field::text("fingerprint", "Fingerprint the Server shows").hint("At least the first 8 characters.");
    fp.required = a.recovery;
    fp = fp.valid(|v| v.chars().count() >= 8, "Enter at least the first 8 characters.");
    let mut f = Form::new(
        "srv-approve",
        &format!("Approve {}?", a.name),
        "POST",
        format!("/api/agents/{}/approve", crate::operations::catalog::urlencode(&a.id)),
        vec![fp],
    );
    f.intro = intro;
    f.editing = false;
    f.submit = "Approve Server".into();
    f.done = format!("{} approved.", a.name);
    f
}

/// Revoke a Server or an onboarding key, after saying what it does.
pub fn revoke_form(kind: &str, id: &str, name: &str) -> Form {
    let server = kind == "server";
    let (path, method) = if server {
        (format!("/api/agents/{}/revoke", crate::operations::catalog::urlencode(id)), "POST")
    } else {
        (format!("/api/agent-keys/{}", crate::operations::catalog::urlencode(id)), "DELETE")
    };
    let mut f = Form::new(if server { "srv-revoke" } else { "key-revoke" }, &format!("Revoke {name}?"), method, path, vec![]);
    f.intro = if server {
        "This disconnects the Server and cancels its active agent requests. Existing workloads keep running. Reconnecting requires a new onboarding key."
    } else {
        "This key will no longer enrol new Servers. Servers already enrolled keep their own identities and stay connected."
    }
    .into();
    f.editing = false;
    f.submit = if server { "Revoke Server" } else { "Revoke Key" }.into();
    f.shape = |_, b| *b = json!({});
    f.done = format!("{name} revoked.");
    f
}

/// The Wake answer as the web's notice.
pub fn woke(name: &str, answer: &serde_json::Value) -> String {
    let next = answer["next"].as_str().unwrap_or_default();
    let clock = next.get(11..16).unwrap_or(next);
    format!("{name} will stay connected after its next check-in, expected by {clock}.")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn key_counts_read_as_the_web() {
        assert_eq!(enrolments(1, 1), "1 of 1 enrolment used");
        assert_eq!(enrolments(2, 5), "2 of 5 enrolments used");
        assert_eq!(enrolments(1, 0), "1 enrolment · unlimited uses");
        assert_eq!(enrolments(3, 0), "3 enrolments · unlimited uses");
    }

    #[test]
    fn cards_read_as_the_web() {
        let a: Agent = serde_json::from_value(json!({"id": "e1", "name": "nas-01", "tags": ["home"], "online": true, "kind": "docker", "mode": "standard", "transport": "mtls", "certificateExpires": "2027-02-01T12:00:00Z"})).unwrap();
        assert!(a.approved, "approved unless Core says otherwise");
        assert_eq!(state(&a), ("Online", 1));
        let r = card(&a);
        let texts: Vec<String> = r.cells.iter().map(|c| c.text.to_string()).collect();
        assert!(texts.contains(&"home".to_string()));
        assert!(texts.contains(&"Mutual TLS".to_string()));
        assert!(texts.contains(&"2/1/2027".to_string()), "the browser's date: {texts:?}");
        let b = buttons(&a, true);
        let ids: Vec<String> = b.items.iter().map(|x| x.id.to_string()).collect();
        assert_eq!(ids, ["open", "srv-edit", "srv-opts", "srv-ssh", "srv-revoke"]);
        // One row from the left, wrapping as the web's: View Containers
        // and Edit, Change Agent Options, then SSH Certificates and Revoke.
        let starts: Vec<i32> = b.starts.iter().collect();
        assert_eq!(starts, [0, 2, 3]);
        let waiting = Agent { approved: false, ..a.clone() };
        assert_eq!(state(&waiting).0, "Waiting for approval");
        assert_eq!(buttons(&waiting, true).items.row_data(0).unwrap().id, "srv-approve", "Approve comes first");
        // Footers line up: the shorter card gets the difference as room.
        let tall = Agent { approved: false, pending_tags: Some(vec!["lab".into()]), ..a.clone() };
        let rows = cards(&[&a, &tall]);
        let room: Vec<f32> = rows[0].cells.iter().filter(|c| c.tone == 53).map(|c| c.text.parse().unwrap()).collect();
        assert_eq!(room.len(), 1);
        assert!(room[0] > 0.0);
        assert!(!rows[1].cells.iter().any(|c| c.tone == 53));
        assert_eq!(every(300), "5m");
    }

    #[test]
    fn approve_and_revoke_bodies() {
        let a = Agent { id: "e1".into(), name: "nas-01".into(), fingerprint: "ab12cd34ef".into(), ..Default::default() };
        let mut f = approve_form(&a);
        f.field("fingerprint").unwrap().value = "ab12cd34".into();
        assert!(f.check());
        assert_eq!(f.body(), json!({"fingerprint": "ab12cd34"}));
        assert!(f.intro.contains("ab12cd34…"));
        let r = revoke_form("key", "k1", "Lab hosts");
        assert_eq!((r.method, r.path.as_str()), ("DELETE", "/api/agent-keys/k1"));
        assert_eq!(woke("nas-01", &json!({"next": "2026-11-20T10:15:00Z"})), "nas-01 will stay connected after its next check-in, expected by 10:15.");
    }

    #[test]
    fn ssh_server_form_follows_the_workspace() {
        let logins: Logins = vec![("w1".into(), "Home".into(), vec![("c1".into(), "Backup key".into())]), ("w2".into(), "Lab".into(), vec![])];
        let agents = vec![Agent { id: "e1".into(), name: "nas-01".into(), kind: "docker".into(), ..Default::default() }];
        let s = SshServer {
            id: "s1".into(),
            name: "backup-nas".into(),
            host: "10.0.0.20".into(),
            port: 2222,
            workspace: "w1".into(),
            credential: "c1".into(),
            start_path: "/srv".into(),
            environment: "e1".into(),
            ..Default::default()
        };
        let mut f = ssh_form(Some(&s), &logins, &agents);
        assert_eq!((f.method, f.path.as_str()), ("PUT", "/api/ssh-servers/s1"));
        assert!(f.check());
        assert_eq!(
            f.body(),
            json!({"name": "backup-nas", "host": "10.0.0.20", "port": 2222, "workspace": "w1", "credential": "c1", "startPath": "/srv", "environment": "e1"})
        );
        // A workspace without SSH Credentials offers none.
        f.field("workspace").unwrap().choose("w2");
        (f.adjust)(&mut f);
        assert!(f.field("credential").unwrap().disabled);
        assert!(f.field("credential").unwrap().hint.starts_with("No SSH Credentials"));
        let n = ssh_form(None, &logins, &agents);
        assert_eq!((n.method, n.submit.as_str()), ("POST", "Add SSH Server"));
    }
}
