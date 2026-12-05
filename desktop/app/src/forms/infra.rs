//! Infrastructure forms: what the web's Infrastructure pages add and edit.

use serde_json::Value;

use super::{Field, Form, Kind, Reveal};
use crate::operations::catalog::urlencode;

/// Create Onboarding Key (Servers): the key is shown once, then never again.
/// `backups`: WeRecoverIt's Core address. Its Servers are no uptime vantage
/// points, and the key's note says how to start the agent for backups.
pub fn onboarding_key_form(backups: Option<&str>) -> Form {
    let mut f = Form::new(
        "srv-key",
        "Create Onboarding Key",
        "POST",
        "/api/agent-keys",
        vec![
            Field::text("name", "Key name").required().placeholder("Production hosts"),
            Field::new("tags", "Default tags", Kind::Lines).hint("One tag per line; copied to every new Server."),
            Field { required: true, ..Field::new("days", "Expires in days", Kind::Number) }.value("7"),
            Field { required: true, ..Field::new("maxUses", "Maximum enrolments", Kind::Number) }
                .value("1")
                .hint("Use 0 for unlimited enrolments until expiry or revocation."),
            Field::text("serverName", "Server name").placeholder("web-01").hint("Optional: the key then enrols only a Server with this name, once."),
            Field::new("autoApprove", "Give new Servers work and tags at once, without approval", Kind::Check),
            Field::new("uptime", "Make new Servers uptime vantage points (they also need the agent started with -uptime)", Kind::Check),
        ],
    );
    f.editing = false;
    f.submit = "Create Key".into();
    f.reveal = Some(Reveal {
        pointer: "/key",
        title: "Save Your Onboarding Key",
        note: "This key is shown once. Store it securely and place it in /etc/wemanageit/enrollment.key on each host, readable only by the agent service user.",
    });
    if let Some(origin) = backups {
        f.fields.retain(|x| x.key != "uptime");
        if let Some(r) = f.reveal.as_mut() {
            r.note = key_note(origin);
        }
    }
    f.done = "Onboarding key created.".into();
    f
}

thread_local! {
    /// WeRecoverIt's key notes, one for each Core address seen: a reveal's
    /// note lives as long as the app.
    static KEY_NOTES: std::cell::RefCell<std::collections::HashMap<String, &'static str>> = Default::default();
}

fn key_note(origin: &str) -> &'static str {
    KEY_NOTES.with(|m| *m.borrow_mut().entry(origin.to_string()).or_insert_with(|| Box::leak(crate::recover::key_note(origin).into_boxed_str())))
}

/// The fields Core takes for a Server (agent).
const SERVER_INPUT: &[&str] = &["name", "tags", "requireMtls"];

/// Edit Server: its name, tags and whether it must use mutual TLS. The
/// agent record is read first so the mTLS setting is kept as it is.
pub fn server_form(id: &str, name: &str) -> Form {
    let mut f = Form::new(
        "srv-edit",
        &format!("Edit Server {name}"),
        "PUT",
        format!("/api/agents/{}", urlencode(id)),
        vec![
            Field::text("name", "Server name").required(),
            Field::new("tags", "Tags", Kind::Lines).hint("One tag per line."),
            Field::new("requireMtls", "Require mutual TLS once the Server has used it", Kind::Check),
        ],
    );
    f.load = Some(("/api/agents".into(), SERVER_INPUT.to_vec()));
    f.done = "Server saved.".into();
    f
}

/// The Docker servers to choose from: (id, name).
fn servers(envs: &Value) -> Vec<(String, String)> {
    envs.as_array()
        .or_else(|| envs["items"].as_array())
        .into_iter()
        .flatten()
        .filter(|e| e["kind"] != "kubernetes")
        .map(|e| (e["id"].as_str().unwrap_or_default().to_string(), e["name"].as_str().unwrap_or_default().to_string()))
        .collect()
}

/// A Server choice that is not sent: it picks the request's path.
fn server_field(envs: &Value) -> Field {
    let mut f = Field::new("", "Server", Kind::Select(servers(envs)));
    f.required = true;
    if let Some((id, _)) = servers(envs).first() {
        f.choose(id);
    }
    f
}

/// key=value lines as an object, as the web's driver options and labels.
pub fn pairs(text: &str) -> Value {
    let mut m = serde_json::Map::new();
    for line in text.lines().map(str::trim).filter(|l| !l.is_empty()) {
        let (k, v) = line.split_once('=').unwrap_or((line, ""));
        m.insert(k.trim().to_string(), Value::String(v.trim().to_string()));
    }
    Value::Object(m)
}

fn server_path(f: &mut Form, tail: &str) {
    let id = f.get("Server").map(|x| x.choice().to_string()).unwrap_or_default();
    f.path = format!("/api/environments/{}/{tail}", urlencode(&id));
}

/// Pull an Image: Core queues the pull as a job.
pub fn pull_form(envs: &Value) -> Form {
    let mut f = Form::new(
        "img-pull",
        "Pull an Image",
        "POST",
        "",
        vec![
            server_field(envs),
            Field::text("image", "Image reference")
                .required()
                .placeholder("nginx:alpine")
                .hint("Private images use the credentials of a matching registry. Containers keep their current image until they are redeployed."),
        ],
    );
    f.editing = false;
    f.submit = "Pull".into();
    f.adjust = |f| server_path(f, "images/pull");
    f.done = "Pull queued. Its progress is in Executions.".into();
    f
}

/// Create Network, with the web's fields.
pub fn network_form(envs: &Value) -> Form {
    let drivers = ["bridge", "overlay", "macvlan", "ipvlan"].iter().map(|d| (d.to_string(), d.to_string())).collect();
    let mut f = Form::new(
        "net-add",
        "Create Network",
        "POST",
        "",
        vec![
            server_field(envs),
            Field::text("name", "Network name").required(),
            Field::new("driver", "Driver", Kind::Select(drivers)),
            Field::new("internal", "Internal (no outside access)", Kind::Check),
            Field::new("attachable", "Attachable", Kind::Check),
            Field::new("ipv6", "IPv6", Kind::Check),
            Field::text("subnet", "Subnet").placeholder("172.30.0.0/16"),
            Field::text("gateway", "Gateway").placeholder("172.30.0.1"),
            Field::text("ipRange", "IP range"),
            Field::new("options", "Driver options", Kind::Multi).hint("One key=value per line."),
            Field::new("labels", "Labels", Kind::Multi).hint("One key=value per line."),
        ],
    );
    f.editing = false;
    f.submit = "Create Network".into();
    f.adjust = |f| server_path(f, "networks");
    f.shape = |_, b| {
        let subnet = b["subnet"].as_str().unwrap_or_default().to_string();
        let one = serde_json::json!({"subnet": subnet, "gateway": b["gateway"], "ipRange": b["ipRange"]});
        let o = b.as_object_mut().expect("a form body is an object");
        for k in ["subnet", "gateway", "ipRange"] {
            o.remove(k);
        }
        o.insert("subnets".into(), if subnet.is_empty() { serde_json::json!([]) } else { serde_json::json!([one]) });
        let options = pairs(o.get("options").and_then(Value::as_str).unwrap_or_default());
        let labels = pairs(o.get("labels").and_then(Value::as_str).unwrap_or_default());
        o.insert("options".into(), options);
        o.insert("labels".into(), labels);
    };
    f.done = "Network created.".into();
    f
}

/// Create Volume, with the web's fields.
pub fn volume_form(envs: &Value) -> Form {
    let mut f = Form::new(
        "vol-add",
        "Create Volume",
        "POST",
        "",
        vec![
            server_field(envs),
            Field::text("name", "Volume name").required(),
            Field::text("driver", "Driver").value("local"),
            Field::new("options", "Driver options", Kind::Multi).hint("One key=value per line."),
            Field::new("labels", "Labels", Kind::Multi).hint("One key=value per line."),
        ],
    );
    f.editing = false;
    f.submit = "Create Volume".into();
    f.adjust = |f| server_path(f, "volumes");
    f.shape = |_, b| {
        let o = b.as_object_mut().expect("a form body is an object");
        let options = pairs(o.get("options").and_then(Value::as_str).unwrap_or_default());
        let labels = pairs(o.get("labels").and_then(Value::as_str).unwrap_or_default());
        o.insert("options".into(), options);
        o.insert("labels".into(), labels);
    };
    f.done = "Volume created.".into();
    f
}

/// Online, offline and revoked Servers, as the web's fleet summary.
pub fn fleet_counts(agents: &Value) -> (usize, usize, usize) {
    let list = agents.as_array().cloned().unwrap_or_default();
    let yes = |a: &Value, k: &str| a[k].as_bool() == Some(true);
    let online = list.iter().filter(|a| yes(a, "online")).count();
    let revoked = list.iter().filter(|a| yes(a, "revoked")).count();
    let offline = list.iter().filter(|a| !yes(a, "online") && !yes(a, "revoked")).count();
    (online, offline, revoked)
}

/// Connect a Swarm, as the web's: its name, an optional description and the
/// Docker Servers on its manager nodes, tried in the order shown.
pub fn swarm_form(envs: &Value) -> Form {
    let docker: Vec<(String, String, String)> = envs
        .as_array()
        .or_else(|| envs["items"].as_array())
        .into_iter()
        .flatten()
        .filter(|e| e["kind"] != "kubernetes")
        .map(|e| {
            let s = |k: &str| e[k].as_str().unwrap_or_default().to_string();
            (s("id"), s("name"), s("endpoint"))
        })
        .collect();
    let mut fields = vec![Field::text("name", "Name").required().half(), Field::text("description", "Description").hint("Optional.").half()];
    // The web's fieldset: what it is for, a box per Docker Server with its
    // address, then the order they are tried in.
    let mut legend = Field::new("", "Manager Servers", Kind::Note).hint(
        "Docker Servers on the Swarm's manager nodes. WeManageIt tries them in this order and uses the first that answers. Each must be a manager of the same Swarm.",
    );
    legend.frame = 1;
    fields.push(legend);
    if docker.is_empty() {
        let mut none = Field::new("", "", Kind::Note).hint("Add the manager nodes as Docker Servers under Environments first.");
        none.frame = 3;
        fields.push(none);
    }
    for (_, name, endpoint) in &docker {
        let mut c = Field::new("", name, Kind::Check).hint(endpoint).half();
        c.frame = 2;
        fields.push(c);
    }
    let mut f = Form::new("swarm-connect", "Connect a Swarm", "POST", "/api/swarms", fields);
    f.editing = false;
    f.wide = true;
    f.submit = "Connect".into();
    f.data = serde_json::json!({
        "ids": docker.iter().map(|d| d.0.clone()).collect::<Vec<_>>(),
        "order": [],
    });
    f.adjust = swarm_order;
    f.ready = |f| f.data["order"].as_array().is_some_and(|o| !o.is_empty());
    f.press = |f, i, which| {
        let Some(k) = order_row(f, i) else { return };
        let mut order: Vec<String> = serde_json::from_value(f.data["order"].clone()).unwrap_or_default();
        let to = if which == 0 { k.checked_sub(1) } else { (k + 1 < order.len()).then_some(k + 1) };
        if let Some(to) = to {
            order.swap(k, to);
            f.data["order"] = serde_json::json!(order);
        }
    };
    f.shape = |f, body| {
        body["managers"] = f.data["order"].clone();
    };
    f.answer = Some(|v| {
        let warnings: Vec<String> = v["warnings"].as_array().into_iter().flatten().filter_map(|w| w.as_str().map(String::from)).collect();
        Ok(if warnings.is_empty() { "Swarm connected.".into() } else { format!("Swarm saved with warnings: {}", warnings.join(" ")) })
    });
    swarm_order(&mut f);
    f
}

/// Which place in the order an order line holds.
fn order_row(f: &Form, i: usize) -> Option<usize> {
    let first = f.fields.iter().position(|x| x.button == "Earlier")?;
    i.checked_sub(first)
}

/// Keeps the order to the ticked Servers (newly ticked ones last), draws an
/// order line for each when there are two or more, and closes the frame.
fn swarm_order(f: &mut Form) {
    let ids: Vec<String> = serde_json::from_value(f.data["ids"].clone()).unwrap_or_default();
    let first = f.fields.iter().position(|x| x.kind == Kind::Check).unwrap_or(f.fields.len());
    let ticked: Vec<String> = ids.iter().enumerate().filter(|(k, _)| f.fields.get(first + k).is_some_and(|x| x.on)).map(|(_, id)| id.clone()).collect();
    let mut order: Vec<String> = serde_json::from_value(f.data["order"].clone()).unwrap_or_default();
    order.retain(|id| ticked.contains(id));
    for id in &ticked {
        if !order.contains(id) {
            order.push(id.clone());
        }
    }
    f.data["order"] = serde_json::json!(order);
    f.fields.retain(|x| x.button != "Earlier");
    if order.len() > 1 {
        for (k, id) in order.iter().enumerate() {
            let name = ids.iter().position(|x| x == id).and_then(|p| f.fields.get(first + p)).map(|x| x.label.clone()).unwrap_or_default();
            let mut line = Field::new("", &format!("{}. {name}", k + 1), Kind::Note);
            line.button = "Earlier".into();
            line.button2 = "Later".into();
            line.button_off = u8::from(k == 0) | if k + 1 == order.len() { 2 } else { 0 };
            line.frame = 2;
            f.fields.push(line);
        }
    }
    let n = f.fields.len();
    if let Some(last) = f.fields.last_mut() {
        if n > 3 {
            last.frame = 3;
        }
    }
    for x in f.fields.iter_mut().take(n.saturating_sub(1)).skip(3) {
        x.frame = 2;
    }
}

/// Add a Proxmox Cluster, as the web's: a read-only API token.
pub fn proxmox_form() -> Form {
    let mut f = Form::new(
        "proxmox-add",
        "Add a Proxmox Cluster",
        "POST",
        "/api/proxmox",
        vec![
            Field::text("name", "Name").required(),
            Field::text("url", "Address").required().hint("Such as https://pve.example.org:8006."),
            Field::text("tokenId", "Token ID").required().hint("user@realm!name, such as wemanageit@pve!discovery."),
            Field::new("tokenSecret", "Token secret", Kind::Secret).required(),
            Field::text("fingerprint", "Certificate fingerprint")
                .hint("SHA-256, for a self-signed cluster certificate (Datacenter → nodes → Certificates). Empty: trust public certificates."),
        ],
    );
    f.intro = "Create an API token for a user with the PVEAuditor role on /, with privilege separation off or the same role on the token. It can read the cluster's inventory and change nothing.".into();
    f.editing = false;
    f.submit = "Save".into();
    f.base = serde_json::json!({"version": 0});
    f.done = "Proxmox cluster added.".into();
    f
}

/// Connect Azure, as the web's: a service principal for Container Instances.
pub fn azure_form() -> Form {
    let mut f = Form::new(
        "aci-connect",
        "Connect Azure",
        "POST",
        "/api/aci/connections",
        vec![
            Field::text("name", "Name").required().half(),
            Field::text("subscriptionId", "Subscription ID").required().half(),
            Field::text("tenantId", "Tenant ID").required().half(),
            Field::text("clientId", "Client (application) ID").required().half(),
            Field::new("clientSecret", "Client secret", Kind::Secret).required().hint("Stored encrypted and never shown again.").half(),
            Field::text("resourceGroup", "Default resource group").hint("For new container groups.").half(),
            Field::text("location", "Default region").hint("Such as eastus or westeurope.").half(),
        ],
    );
    f.intro = "Use a service principal (app registration) with the Contributor role, or a custom role allowing Microsoft.ContainerInstance, on the resource groups you deploy to.".into();
    f.editing = false;
    f.wide = true;
    f.submit = "Save Connection".into();
    f.done = "Azure connected.".into();
    f
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn onboarding_key_body_matches_the_web() {
        let mut f = onboarding_key_form(None);
        f.field("name").unwrap().value = "Prod".into();
        f.field("tags").unwrap().value = "production\ntoronto".into();
        assert!(f.check());
        assert_eq!(
            f.body(),
            json!({"name": "Prod", "tags": ["production", "toronto"], "days": 7, "maxUses": 1, "serverName": "", "autoApprove": false, "uptime": false})
        );
        // WeRecoverIt: no uptime vantage points, and the note starts the
        // agent with -backups against this Core.
        let r = onboarding_key_form(Some("https://wmi.example.com"));
        assert!(!r.fields.iter().any(|x| x.key == "uptime"));
        assert!(r.reveal.as_ref().unwrap().note.contains("wemanageit-agent -core https://wmi.example.com -backups"));
    }

    #[test]
    fn network_body_matches_the_web() {
        let envs = json!([{"id": "e1", "name": "nas", "kind": "docker"}]);
        let mut f = network_form(&envs);
        (f.adjust)(&mut f);
        assert_eq!(f.path, "/api/environments/e1/networks");
        f.field("name").unwrap().value = "web".into();
        f.field("subnet").unwrap().value = "10.9.0.0/16".into();
        f.field("labels").unwrap().value = "team=ops\n".into();
        assert!(f.check());
        let b = f.body();
        assert_eq!(b["subnets"], json!([{"subnet": "10.9.0.0/16", "gateway": "", "ipRange": ""}]));
        assert_eq!(b["labels"], json!({"team": "ops"}));
        assert_eq!(b["driver"], "bridge");
        assert!(b.get("subnet").is_none());
    }

    #[test]
    fn pull_and_volume_go_to_the_chosen_server() {
        let envs = json!([{"id": "e2", "name": "nas", "kind": "docker"}]);
        let mut p = pull_form(&envs);
        (p.adjust)(&mut p);
        assert_eq!(p.path, "/api/environments/e2/images/pull");
        p.field("image").unwrap().value = "nginx:alpine".into();
        assert_eq!(p.body(), json!({"image": "nginx:alpine"}));
        let mut v = volume_form(&envs);
        (v.adjust)(&mut v);
        v.field("name").unwrap().value = "data".into();
        assert_eq!(v.body(), json!({"name": "data", "driver": "local", "options": {}, "labels": {}}));
    }

    #[test]
    fn connect_forms_send_the_web_bodies() {
        let envs = json!([{"id": "e1", "name": "m1", "kind": "docker"}, {"id": "e2", "name": "m2", "kind": "docker"}]);
        let mut s = swarm_form(&envs);
        s.field("name").unwrap().value = "prod".into();
        assert_eq!(s.body()["managers"], json!([]), "none ticked yet");
        assert!(!(s.ready)(&s), "Connect waits for a manager");
        // Each tick is adjusted as it happens, as in the app.
        s.field("m2").unwrap().on = true;
        (s.adjust)(&mut s);
        assert!((s.ready)(&s));
        s.field("m1").unwrap().on = true;
        (s.adjust)(&mut s);
        assert_eq!(s.body(), json!({"name": "prod", "description": "", "managers": ["e2", "e1"]}), "tried in the order ticked");
        let later = s.fields.iter().position(|x| x.button == "Earlier").unwrap();
        (s.press)(&mut s, later, 1);
        (s.adjust)(&mut s);
        assert_eq!(s.body()["managers"], json!(["e1", "e2"]), "Later moves it down");
        assert_eq!(s.fields.last().unwrap().frame, 3);
        let mut p = proxmox_form();
        for (k, v) in [("name", "pve"), ("url", "https://pve:8006"), ("tokenId", "w@pve!d"), ("tokenSecret", "x")] {
            p.field(k).unwrap().value = v.into();
        }
        assert!(p.check());
        assert_eq!(p.body(), json!({"version": 0, "name": "pve", "url": "https://pve:8006", "tokenId": "w@pve!d", "tokenSecret": "x", "fingerprint": ""}));
        let mut a = azure_form();
        assert!(!a.check());
        assert_eq!(a.path, "/api/aci/connections");
    }

    #[test]
    fn counts_the_fleet() {
        let a = json!([{"online": true}, {"online": false}, {"online": false, "revoked": true}]);
        assert_eq!(fleet_counts(&a), (1, 1, 1));
    }
}
