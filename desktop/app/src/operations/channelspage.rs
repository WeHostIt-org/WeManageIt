//! Channels as the web's: the shared destinations with their state, direct
//! rules and last delivery, Send Test and Edit on each, and Add Channel,
//! all in the app; Delete stays in the browser. Saved secrets are never
//! shown: their boxes stay empty, and empty keeps them.

use serde_json::{json, Value};

use super::catalog::{list, s, Items, Side, Spec, Tab};
use crate::forms::{Field as F, Form, Kind};
use crate::TableCell;

const SEND: &str = "M14.536 21.686a.5.5 0 0 0 .937-.024l6.5-19a.496.496 0 0 0-.635-.635l-19 6.5a.5.5 0 0 0-.024.937l7.93 3.18a2 2 0 0 1 1.112 1.11z M21.854 2.147l-10.94 10.939";
const PENCIL: &str = "M17 3a2.85 2.83 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5Z M15 5l4 4";
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2";

/// The eight built-in kinds, as the web's.
const KINDS: [(&str, &str); 8] = [
    ("slack", "Slack or Mattermost"),
    ("discord", "Discord"),
    ("telegram", "Telegram"),
    ("ntfy", "ntfy"),
    ("gotify", "Gotify"),
    ("apprise", "Apprise"),
    ("email", "Email (SMTP)"),
    ("webhook", "Custom webhook"),
];

/// Core's alert types, as the web's alertTypes.
pub const ALERT_TYPES: [(&str, &str); 28] = [
    ("server_usage_cpu", "Server CPU usage"),
    ("server_usage_memory", "Server memory usage"),
    ("server_usage_disk", "Server disk usage"),
    ("server_unreachable", "Server offline or unreachable"),
    ("container_state", "Container stopped or unhealthy"),
    ("stack_state", "Stack unhealthy or down"),
    ("image_update", "Image update found"),
    ("vulnerability_report", "Vulnerability report"),
    ("backup_run", "Backup run"),
    ("backup_maintenance", "Repository maintenance"),
    ("identity", "Account security"),
    ("swarm_health", "Swarm degraded or down"),
    ("proxmox_health", "Proxmox cluster, node or storage problem"),
    ("uptime_monitor", "Uptime monitor down"),
    ("uptime_certificate", "Certificate or domain expiring"),
    ("instance_health", "Core or worker failure"),
    ("compliance", "Critical compliance findings"),
    ("incident_unrouted", "Incident nobody could be paged for"),
    ("observability_rule", "Observe alert rule"),
    ("observability_datasource", "Observe data source failing"),
    ("observability_report", "Scheduled dashboard report"),
    ("secret_backend", "Secrets backend needs attention"),
    ("fail2ban", "Fail2ban ban spike or stopped"),
    ("change_freeze", "Change freeze started or overridden"),
    ("cost_budget", "Cost budget or cost source"),
    ("ai_usage", "AI usage limit"),
    ("run_blocked", "Unreviewed run blocked"),
    ("notify_source", "Notification source rejecting requests"),
];

/// The resources a Channel can be limited to, as the web's refKinds.
const REF_KINDS: [(&str, &str); 5] =
    [("environment", "Environment"), ("stack", "Stack"), ("container", "Container"), ("monitor", "Uptime monitor"), ("monitor-tag", "Monitor tag")];

fn types() -> impl Iterator<Item = &'static (&'static str, &'static str)> {
    ALERT_TYPES.iter()
}

/// A list answered on its own.
fn arr(v: &Value) -> &[Value] {
    v.as_array().map(Vec::as_slice).unwrap_or(&[])
}

pub(crate) fn kind_label(kinds: &Value, k: &str) -> String {
    arr(kinds)
        .iter()
        .find(|x| s(x, "name") == k)
        .map(|x| s(x, "label").into_owned())
        .or_else(|| KINDS.iter().find(|x| x.0 == k).map(|x| x.1.to_string()))
        .unwrap_or_else(|| k.to_string())
}

/// The web's Direct Rules line: the types, the level, and the allow and
/// block lists.
fn rules_text(a: &Value) -> String {
    let t: Vec<String> = list(a, "types")
        .iter()
        .filter_map(|x| x.as_str())
        .map(|x| types().find(|t| t.0 == x).map(|t| t.1.to_string()).unwrap_or_else(|| x.to_string()))
        .collect();
    let mut out = if t.is_empty() { "All alert types".to_string() } else { t.join(", ") };
    out.push_str(&format!(" · {} and above", s(a, "minLevel")));
    let names = |k: &str| list(a, k).iter().map(|r| s(r, "name").into_owned()).collect::<Vec<_>>().join(", ");
    if !list(a, "allow").is_empty() {
        out.push_str(&format!(" · only {}", names("allow")));
    }
    if !list(a, "block").is_empty() {
        out.push_str(&format!(" · except {}", names("block")));
    }
    out
}

/// The page's other answers: the deliveries not sent (which Channels are
/// failing), the registered kinds, and what the allow and block lists
/// choose from.
pub async fn extra(client: &wemanageit::Client) -> Value {
    let get = |p: &'static str| async move { client.call("GET", p, &[], None).await.unwrap_or(Value::Null) };
    let unsent = client.call("GET", "/api/alert-deliveries", &[("state", "unsent")], None).await.unwrap_or(Value::Null);
    json!({
        "unsent": unsent,
        "kinds": get("/api/alerters/kinds").await,
        "environments": get("/api/environments").await,
        // Stacks are a part of their own, which standalone apps leave out.
        "stacks": if crate::nav::serves_module("stacks") { get("/api/stacks").await } else { Value::Null },
        "monitors": get("/api/uptime/monitors").await,
        "tags": get("/api/uptime/tags").await,
    })
}

/// The web harness's answers, for the demo.
pub fn demo_extra() -> Value {
    json!({
        "unsent": {"deliveries": [{"alerter": "Team webhook", "alerterId": "al3", "state": "failed"}, {"alerter": "Team webhook", "alerterId": "al3", "state": "exhausted"}, {"alerter": "Phone push", "alerterId": "al2", "state": "pending"}]},
        "kinds": [],
        "environments": [{"id": "e1", "name": "nas-01", "kind": "docker"}, {"id": "e2", "name": "media-02", "kind": "docker"}],
        "stacks": [{"id": "s1", "name": "media", "environmentId": "e1"}],
        "monitors": [{"id": "m1", "name": "Jellyfin"}, {"id": "m2", "name": "Sonarr"}],
        "tags": [{"id": "t1", "name": "public"}]
    })
}

fn demo() -> Value {
    let at = |secs: i64| super::oncall::stamp(super::now() - secs);
    let dest = |extra: Value| {
        let mut d = json!({"url": "", "token": "", "chatId": "", "secret": "", "headers": null, "targets": "", "host": "", "port": 587, "security": "starttls", "username": "", "password": "", "from": "", "to": []});
        if let (Some(o), Some(e)) = (d.as_object_mut(), extra.as_object()) {
            o.extend(e.clone());
        }
        d
    };
    json!([
        {"id": "al1", "name": "Ops email", "kind": "email", "enabled": true, "destination": dest(json!({"host": "smtp.lan", "port": 587, "from": "wmi@example.com", "to": ["ops@example.com"]})), "configured": [], "types": [], "minLevel": "warning", "allow": [], "block": [], "sendResolved": true, "uptimeDefault": true, "version": 3, "lastSent": at(1250), "lastError": ""},
        {"id": "al2", "name": "Phone push", "kind": "ntfy", "enabled": true, "destination": dest(json!({"url": "https://ntfy.lan/wmi-alerts"})), "configured": [], "types": ["server_unreachable", "container_state", "uptime_monitor"], "minLevel": "critical", "allow": [], "block": [], "sendResolved": false, "uptimeDefault": false, "version": 2, "lastSent": at(1250), "lastError": ""},
        {"id": "al3", "name": "Team webhook", "kind": "webhook", "enabled": true, "destination": dest(json!({"url": "https://hooks.lan/wmi"})), "configured": [], "types": [], "minLevel": "warning", "allow": [{"kind": "environment", "id": "e1", "name": "nas-01"}], "block": [], "sendResolved": true, "uptimeDefault": false, "version": 1, "lastSent": at(86400), "lastError": "503 Service Unavailable"}
    ])
}

/// The page as the web's table.
pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{one, row, sec, t, table, Cx};
    let extra = p.chart.clone().unwrap_or(Value::Null);
    let failing: Vec<String> = list(&extra["unsent"], "deliveries")
        .iter()
        .filter(|d| matches!(s(d, "state").as_ref(), "failed" | "exhausted"))
        .map(|d| s(d, "alerterId").into_owned())
        .collect();
    let actions = vec![crate::ActionItem { id: "ch-add".into(), label: "Add Channel".into(), primary: true, needs_row: false, danger: false }];
    let band = if p.items.is_empty() {
        let mut e = sec("ch-empty", 14, "No Channels Yet");
        e.note = "Add a Channel to send alerts to Slack, Discord, Telegram, ntfy, Gotify, Apprise, email, your own webhook and many more services.".into();
        e
    } else {
        let rows = p
            .items
            .iter()
            .map(|a| {
                let name = s(a, "name").into_owned();
                let state = if a["enabled"].as_bool() != Some(true) {
                    t("Paused").tone(4)
                } else if failing.iter().any(|f| f == s(a, "id").as_ref()) {
                    t("Failing").tone(3)
                } else {
                    t("Healthy").tone(1)
                };
                let last = s(a, "lastSent");
                let mut when = t(if last.is_empty() { String::new() } else { super::incoverview::us_long(&last) });
                if last.is_empty() {
                    when = t("").sub("Never");
                }
                let err = s(a, "lastError");
                if !err.is_empty() {
                    // The last error in red, as the web's.
                    when.lines = super::model(vec![crate::KLine { kind: 3, tone: 3, text: err.as_ref().into(), ..Default::default() }]);
                }
                let mut icons = t("");
                let icon = |d: &str, label: String| crate::KIcon { d: d.into(), label: label.into(), off: false };
                icons.icons = super::model(vec![
                    icon(SEND, format!("Send a test through {name}")),
                    icon(PENCIL, format!("Edit {name}")),
                    icon(TRASH, format!("Delete {name}")),
                ]);
                row(vec![t(name.clone()).bold().sub(kind_label(&extra["kinds"], &s(a, "kind"))), state, t("").sub(rules_text(a)), when, icons])
            })
            .collect();
        table(sec("ch-list", 0, ""), &["CHANNEL", "STATE", "DIRECT RULES", "LAST DELIVERY", "ACTIONS"], &[0.17, 0.13, 0.4, 0.18, 0.12], rows)
    };
    crate::panels::show(st, "channels", CHANNELS.description, actions, vec![one(band)]);
}

fn page_data(app: &crate::App) -> Option<(Vec<Value>, Value)> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some((p.items.clone(), p.chart.clone().unwrap_or(Value::Null))) } else { None }).flatten()
}

/// Send Test, Edit, or Delete (in the browser).
pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, item: i32) {
    if sid != "ch-list" || id != "cell-icon" {
        return;
    }
    let Some((items, extra)) = page_data(app) else { return };
    let Some(a) = items.get(row.max(0) as usize) else { return };
    let cid = s(a, "id").into_owned();
    match item % 100 {
        0 => app.request(
            "POST",
            wemanageit::path("/api/alerters/{id}/test", &[("id", &cid)]),
            None,
            &format!("Test notification sent through {}.", s(a, "name")),
        ),
        1 => app.open_form(channel_form(Some(a), &extra)),
        // Deleting is permanent: the browser does it.
        _ => app.open_browser("/#Channels"),
    }
}

/// Add Channel in the header.
pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "ch-add" {
        return false;
    }
    let extra = page_data(app).map(|x| x.1).unwrap_or(Value::Null);
    app.open_form(channel_form(None, &extra));
    true
}

/// A destination box of one kind.
fn dest(kind: &str, key: &'static str, label: &str, field: Kind) -> F {
    let mut f = F::new(key, label, field);
    f.setting = kind.into();
    f
}

/// The boxes of the built-in kinds, as the web's editor: (kind, key in the
/// destination, label, hint, placeholder, secret).
const BOXES: [(&str, &str, &str, &str, &str, bool); 22] = [
    ("slack", "url", "Incoming webhook URL", "", "https://hooks.slack.com/services/…", false),
    ("discord", "url", "Webhook URL", "", "https://discord.com/api/webhooks/…", false),
    ("ntfy", "url", "Topic URL", "", "https://ntfy.sh/my-alerts", false),
    ("gotify", "url", "Server URL", "", "https://gotify.example.org", false),
    ("apprise", "url", "Apprise API notify URL", "", "http://apprise:8000/notify/apprise", false),
    (
        "webhook",
        "url",
        "URL",
        "Receives the alert as JSON. With a signing secret, X-WMI-Signature carries sha256=<HMAC of the body>.",
        "https://example.org/hooks/wemanageit",
        false,
    ),
    ("telegram", "url", "Bot API URL (optional)", "", "https://api.telegram.org", false),
    ("telegram", "token", "Bot token", "", "", true),
    ("telegram", "chatId", "Chat ID", "A number such as -1001234567890, or @channel", "", false),
    ("ntfy", "token", "Access token", "Optional", "", true),
    ("ntfy", "username", "User name", "Optional, instead of a token", "", false),
    ("ntfy", "password", "Password", "", "", true),
    ("gotify", "token", "Application token", "", "", true),
    (
        "apprise",
        "targets",
        "Apprise URLs",
        "For the stateless /notify endpoint: services such as matrix://… or signal://…, separated by spaces or commas.",
        "",
        false,
    ),
    ("apprise", "tag", "Tag", "Optional, with /notify/<key>: send to the saved URLs with this tag. Commas mean any, spaces all.", "", false),
    ("webhook", "secret", "Signing secret", "Optional", "", true),
    ("email", "host", "SMTP host", "", "smtp.example.org", false),
    ("email", "port", "Port", "", "", false),
    ("email", "username", "User name", "Optional", "", false),
    ("email", "password", "Password", "", "", true),
    // {product}: the app's name, filled in where the field is made.
    ("email", "from", "From", "", "{product} <alerts@example.org>", false),
    ("email", "to", "To", "Addresses separated by commas", "", false),
];

fn dest_key(key: &str) -> &'static str {
    match key {
        "url" => "destination.url",
        "token" => "destination.token",
        "chatId" => "destination.chatId",
        "username" => "destination.username",
        "password" => "destination.password",
        "targets" => "destination.targets",
        "tag" => "destination.tag",
        "secret" => "destination.secret",
        "host" => "destination.host",
        "port" => "destination.port",
        "from" => "destination.from",
        _ => "destination.to",
    }
}

fn headers_ok(t: &str) -> bool {
    t.lines().filter(|l| !l.trim().is_empty()).all(|l| l.find(':').is_some_and(|i| i >= 1))
}

/// A resource in an allow or block list, as a line with Remove.
fn ref_field(group: &'static str, r: &Value) -> F {
    let kind = s(r, "kind");
    let label = REF_KINDS.iter().find(|k| k.0 == kind).map(|k| k.1).unwrap_or(&kind);
    let mut f = F::new("", &format!("{label}: {}", s(r, "name")), Kind::Note);
    f.group = group;
    f.value = r.to_string();
    f.button = "Remove".into();
    f.frame = 2;
    f
}

/// An allow or block list: its resources, then the web's picker.
fn ref_fields(legend: &str, list_group: &'static str, pick: &'static str, refs: &[Value]) -> Vec<F> {
    let mut head = F::new("", legend, Kind::Note);
    head.frame = 1;
    head.group = list_group;
    head.hint = if refs.is_empty() { "None".into() } else { String::new() };
    let mut out = vec![head];
    out.extend(refs.iter().map(|r| ref_field(list_group, r)));
    let mut kind = F::new("", "Kind", Kind::Select(REF_KINDS.iter().map(|k| (k.0.to_string(), k.1.to_string())).collect())).half();
    kind.group = pick;
    kind.frame = 2;
    kind.choose("environment");
    let mut what = F::new("", "Resource", Kind::Select(vec![(String::new(), "Choose…".into())])).half();
    what.group = pick;
    what.frame = 2;
    let mut container = F::text("", "Container name").placeholder("Container name");
    container.group = pick;
    container.frame = 2;
    let mut add = F::new("", "", Kind::Note);
    add.group = pick;
    add.button = "Add".into();
    add.frame = 3;
    out.extend([kind, what, container, add]);
    out
}

/// The web's Add Channel and Edit Channel.
pub fn channel_form(a: Option<&Value>, extra: &Value) -> Form {
    let editing = a.is_some();
    let rec = a.cloned().unwrap_or_else(|| json!({"kind": "slack", "enabled": true, "types": [], "minLevel": "warning", "allow": [], "block": [], "sendResolved": true, "uptimeDefault": false, "configured": [], "destination": {}}));
    let kind_now = s(&rec, "kind").into_owned();
    let d = &rec["destination"];
    let configured: Vec<String> = list(&rec, "configured").iter().filter_map(|x| x.as_str().map(String::from)).collect();
    // Registered kinds come from Core; the built-in ones keep their boxes.
    let registered: Vec<Value> = arr(&extra["kinds"]).iter().filter(|k| k["builtin"].as_bool() != Some(true)).cloned().collect();
    let mut options: Vec<(String, String)> = KINDS.iter().map(|k| (k.0.to_string(), k.1.to_string())).collect();
    for k in &registered {
        let plugin = if s(k, "plugin").is_empty() { "" } else { " · Plugin" };
        options.push((s(k, "name").into_owned(), format!("{}{plugin}", s(k, "label"))));
    }
    if !options.iter().any(|o| o.0 == kind_now) {
        options.push((kind_now.clone(), kind_now.clone()));
    }
    let mut kind = F::new("kind", "Destination", Kind::Select(options)).half();
    kind.choose(&kind_now);
    let mut fields = vec![F::text("name", "Name").value(&s(&rec, "name")).required().half(), kind];
    for (k, key, label, hint, placeholder, secret) in BOXES {
        let mut f = dest(
            k,
            dest_key(key),
            label,
            if secret {
                Kind::Secret
            } else if key == "port" {
                Kind::Number
            } else {
                Kind::Text
            },
        );
        f.hint = hint.into();
        f.placeholder = placeholder.replace("{product}", &crate::nav::product());
        f.half = !matches!(key, "url" | "to");
        if !secret && k == kind_now && !configured.iter().any(|c| c == key) {
            f.value = match key {
                "to" => list(d, "to").iter().filter_map(|x| x.as_str()).collect::<Vec<_>>().join(", "),
                "port" => d["port"].as_i64().unwrap_or(587).to_string(),
                _ => s(d, key).into_owned(),
            };
        }
        if k == "email" && key == "port" && f.value.is_empty() {
            f.value = "587".into();
        }
        fields.push(f);
        if (k, key) == ("email", "port") {
            let mut sec = dest(
                "email",
                "destination.security",
                "Security",
                Kind::Select(vec![
                    ("starttls".into(), "STARTTLS (usually 587)".into()),
                    ("tls".into(), "TLS (usually 465)".into()),
                    ("none".into(), "None (local relays only)".into()),
                ]),
            );
            sec.half = true;
            let chosen = s(d, "security");
            sec.choose(if kind_now == "email" && !chosen.is_empty() { &chosen } else { "starttls" });
            fields.push(sec);
        }
        if (k, key) == ("webhook", "secret") {
            let mut h = dest("webhook", "", "Headers", Kind::Multi).half().valid(headers_ok, "Headers use Name: value, one per line.");
            h.hint = "Optional; Name: value, one per line".into();
            h.rows = 2;
            h.about = "headers".into();
            fields.push(h);
        }
    }
    // A registered kind's settings, into destination.fields.
    for k in &registered {
        let name = s(k, "name").into_owned();
        for x in list(k, "fields") {
            let ty = s(x, "type");
            let secret = ty == "secret";
            let mut f = F::new(
                "",
                &s(x, "label"),
                if secret {
                    Kind::Secret
                } else if ty == "textarea" || x["multiline"].as_bool() == Some(true) {
                    Kind::Multi
                } else if ty == "select" {
                    Kind::Select(list(x, "options").iter().filter_map(|o| o.as_str()).map(|o| (o.to_string(), o.to_string())).collect())
                } else if ty == "bool" {
                    Kind::Check
                } else {
                    Kind::Text
                },
            );
            f.setting = name.clone();
            f.about = s(x, "key").into_owned();
            f.required = x["required"].as_bool() == Some(true) && !secret;
            f.hint = s(x, "hint").into_owned();
            f.placeholder = s(x, "placeholder").into_owned();
            if name == kind_now {
                let v = s(&d["fields"], &s(x, "key")).into_owned();
                match &f.kind {
                    Kind::Select(_) => f.choose(&v),
                    Kind::Check => f.on = v == "true",
                    Kind::Secret => {}
                    _ => f.value = v,
                }
            } else if !s(x, "default").is_empty() {
                f.value = s(x, "default").into_owned();
            }
            fields.push(f);
        }
    }
    // Direct Rules.
    let mut legend = F::new("", "Direct Rules", Kind::Note);
    legend.frame = 1;
    fields.push(legend);
    let chosen: Vec<String> = list(&rec, "types").iter().filter_map(|x| x.as_str().map(String::from)).collect();
    let mut tys = F::new("types", "", Kind::Checks(types().map(|t| (t.0.to_string(), t.1.to_string())).collect()));
    tys.picked = types().map(|t| chosen.is_empty() || chosen.iter().any(|c| c == t.0)).collect();
    tys.frame = 2;
    fields.push(tys);
    let mut level = F::new(
        "minLevel",
        "Minimum level",
        Kind::Select(vec![
            ("info".into(), "Info and above".into()),
            ("warning".into(), "Warning and above".into()),
            ("critical".into(), "Critical only".into()),
        ]),
    )
    .half();
    level.choose(&s(&rec, "minLevel"));
    level.frame = 2;
    fields.push(level);
    for (key, label) in [("sendResolved", "Also send when an alert resolves"), ("uptimeDefault", "Tick on new uptime monitors"), ("enabled", "Enabled")] {
        let mut c = F::new(key, label, Kind::Check);
        c.on = rec[key].as_bool() == Some(true);
        c.frame = if key == "enabled" { 3 } else { 2 };
        fields.push(c);
    }
    fields.extend(ref_fields("Only for these resources (allowlist)", "allow", "allow-pick", list(&rec, "allow")));
    fields.extend(ref_fields("Never for these resources (blocklist)", "block", "block-pick", list(&rec, "block")));
    let (method, path) = match a {
        Some(x) => ("PUT", wemanageit::path("/api/alerters/{id}", &[("id", &s(x, "id"))])),
        None => ("POST", "/api/alerters".to_string()),
    };
    let mut f = Form::new("channel", if editing { "Edit Channel" } else { "Add Channel" }, method, path, fields);
    f.wide = true;
    f.editing = editing;
    f.submit = "Save Channel".into();
    f.data = json!({"extra": extra, "kind": kind_now, "configured": configured});
    // Core takes the whole Channel back: what the form does not show
    // (its id and version) stays as read.
    if let Some(x) = a {
        let mut base = x.clone();
        if let Some(o) = base.as_object_mut() {
            for k in ["configured", "lastSent", "lastError"] {
                o.remove(k);
            }
        }
        f.base = base;
    }
    f.adjust = adjust;
    f.press = press;
    f.shape = shape;
    f.done = "Channel saved.".into();
    adjust(&mut f);
    f
}

/// Shows the chosen kind's boxes, says which saved secrets are kept, and
/// fills each picker's resources for its kind.
fn adjust(f: &mut Form) {
    let kind = f.get("kind").map(|x| x.choice().to_string()).unwrap_or_default();
    let saved_kind = s(&f.data, "kind").into_owned();
    let configured: Vec<String> = list(&f.data, "configured").iter().filter_map(|x| x.as_str().map(String::from)).collect();
    let editing = f.editing;
    for x in f.fields.iter_mut().filter(|x| !x.setting.is_empty()) {
        x.hidden = x.setting != kind;
        if x.kind == Kind::Secret {
            let key = if x.about.is_empty() { x.key.trim_start_matches("destination.").to_string() } else { format!("fields.{}", x.about) };
            let kept = editing && kind == saved_kind && configured.contains(&key);
            if kept {
                x.placeholder = "Saved; leave blank to keep".into();
            } else if x.placeholder == "Saved; leave blank to keep" {
                x.placeholder.clear();
            }
        }
    }
    let extra = f.data["extra"].clone();
    for pick in ["allow-pick", "block-pick"] {
        let idx: Vec<usize> = f.fields.iter().enumerate().filter(|(_, x)| x.group == pick).map(|(i, _)| i).collect();
        let [k, what, container, _] = idx[..] else { continue };
        let rk = f.fields[k].choice().to_string();
        let mut options = vec![(String::new(), "Choose…".to_string())];
        let named = |v: &Value| arr(v).iter().map(|x| (s(x, "id").into_owned(), s(x, "name").into_owned())).collect::<Vec<_>>();
        let docker: Vec<(String, String)> =
            arr(&extra["environments"]).iter().filter(|e| s(e, "kind") != "kubernetes").map(|x| (s(x, "id").into_owned(), s(x, "name").into_owned())).collect();
        options.extend(match rk.as_str() {
            "stack" => named(&extra["stacks"]),
            "monitor" => named(&extra["monitors"]),
            "monitor-tag" => named(&extra["tags"]),
            _ => docker,
        });
        let was = f.fields[what].choice().to_string();
        f.fields[what].kind = Kind::Select(options);
        f.fields[what].choose(&was);
        f.fields[container].hidden = rk != "container";
    }
}

/// Add puts the picked resource in its list; Remove takes one out.
fn press(f: &mut Form, i: usize, _: usize) {
    let group = f.fields[i].group;
    if f.fields[i].button == "Remove" {
        f.fields.remove(i);
    } else if f.fields[i].button == "Add" {
        let list_group = if group == "allow-pick" { "allow" } else { "block" };
        let idx: Vec<usize> = f.fields.iter().enumerate().filter(|(_, x)| x.group == group).map(|(j, _)| j).collect();
        let [k, what, container, _] = idx[..] else { return };
        let rk = f.fields[k].choice().to_string();
        let id = f.fields[what].choice().to_string();
        if id.is_empty() {
            return;
        }
        let extra = &f.data["extra"];
        let find = |v: &Value| arr(v).iter().find(|x| s(x, "id") == id.as_str()).cloned();
        let r = match rk.as_str() {
            "stack" => find(&extra["stacks"]).map(|st| {
                let env = arr(&extra["environments"])
                    .iter()
                    .find(|e| s(e, "id") == s(&st, "environmentId"))
                    .map(|e| s(e, "name").into_owned())
                    .unwrap_or_else(|| "?".into());
                json!({"kind": "stack", "id": id, "name": format!("{} ({env})", s(&st, "name"))})
            }),
            "monitor" => find(&extra["monitors"]).map(|x| json!({"kind": "monitor", "id": id, "name": s(&x, "name")})),
            "monitor-tag" => find(&extra["tags"]).map(|x| json!({"kind": "monitor-tag", "id": id, "name": s(&x, "name")})),
            "container" => {
                let c = f.fields[container].value.trim().to_string();
                find(&extra["environments"])
                    .filter(|_| !c.is_empty())
                    .map(|e| json!({"kind": "container", "id": format!("{id}/{c}"), "name": format!("{c} ({})", s(&e, "name"))}))
            }
            _ => find(&extra["environments"]).map(|e| json!({"kind": "environment", "id": id, "name": s(&e, "name")})),
        };
        let Some(r) = r else { return };
        let taken = f.fields.iter().any(|x| {
            x.group == list_group && x.button == "Remove" && serde_json::from_str::<Value>(&x.value).is_ok_and(|v| v["kind"] == r["kind"] && v["id"] == r["id"])
        });
        if !taken {
            f.fields[container].value.clear();
            f.fields.insert(k, ref_field(list_group, &r));
        }
    }
    for g in ["allow", "block"] {
        let any = f.fields.iter().any(|x| x.group == g && x.button == "Remove");
        if let Some(h) = f.fields.iter_mut().find(|x| x.group == g && x.button.is_empty()) {
            h.hint = if any { String::new() } else { "None".into() };
        }
    }
    adjust(f);
}

/// The body as the web sends it: all types as none, the headers and
/// addresses parsed, a registered kind's settings, and the lists.
fn shape(f: &Form, b: &mut Value) {
    let all = types().count();
    if list(b, "types").len() == all {
        b["types"] = json!([]);
    }
    let kind = s(b, "kind").into_owned();
    let headers = f.fields.iter().find(|x| x.about == "headers" && x.setting == "webhook").map(|x| x.value.clone()).unwrap_or_default();
    let mut parsed = serde_json::Map::new();
    for line in headers.lines().filter(|l| !l.trim().is_empty()) {
        if let Some((k, v)) = line.split_once(':') {
            parsed.insert(k.trim().into(), json!(v.trim()));
        }
    }
    b["destination"]["headers"] = if kind == "webhook" && !parsed.is_empty() { Value::Object(parsed) } else { Value::Null };
    let to: Vec<String> = s(&b["destination"], "to").split([',', '\n']).map(str::trim).filter(|x| !x.is_empty()).map(String::from).collect();
    b["destination"]["to"] = json!(to);
    if let Ok(p) = s(&b["destination"], "port").parse::<i64>() {
        b["destination"]["port"] = json!(p);
    }
    let mut fields = serde_json::Map::new();
    for x in f.fields.iter().filter(|x| x.setting == kind && !x.about.is_empty() && x.about != "headers") {
        let v = match x.kind {
            Kind::Check => x.on.to_string(),
            Kind::Select(_) => x.choice().to_string(),
            _ => x.value.clone(),
        };
        if !v.is_empty() {
            fields.insert(x.about.clone(), json!(v));
        }
    }
    b["destination"]["fields"] = if KINDS.iter().any(|k| k.0 == kind) { Value::Null } else { Value::Object(fields) };
    for g in ["allow", "block"] {
        let refs: Vec<Value> = f.fields.iter().filter(|x| x.group == g && x.button == "Remove").filter_map(|x| serde_json::from_str(&x.value).ok()).collect();
        b[g] = json!(refs);
    }
}

fn cells(_v: &Value, _now: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _now: i64) -> Side {
    Side::default()
}

pub static CHANNELS: Spec = Spec {
    slug: "channels",
    crumb: "Notifications › Channels",
    title: "Channels",
    description: "Shared destinations, such as chat, push, email and webhooks. Direct rules choose which alerts each one receives.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/alerters",
        query: &[],
        items: Items::Auto,
        admin: true,
        columns: &[("Channel", 220.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No Channels yet.",
        body: None,
        chart: None,
        demo,
    }],
    web: "/#Channels",
    live: "api:/alerters",
    hint: "Administrators only · saved secrets are never shown · Delete is in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn says_direct_rules_as_the_web() {
        let a = json!({"types": [], "minLevel": "warning", "allow": [{"name": "nas-01"}], "block": []});
        assert_eq!(rules_text(&a), "All alert types · warning and above · only nas-01");
        let b = json!({"types": ["server_unreachable", "x.y"], "minLevel": "critical", "allow": [], "block": [{"name": "media"}]});
        assert_eq!(rules_text(&b), "Server offline or unreachable, x.y · critical and above · except media");
    }

    #[test]
    fn a_new_webhook_posts_as_the_web() {
        let mut f = channel_form(None, &demo_extra());
        f.field("kind").unwrap().choose("webhook");
        adjust(&mut f);
        f.field("name").unwrap().value = "Hook".into();
        f.fields.iter_mut().find(|x| x.setting == "webhook" && x.key == "destination.url").unwrap().value = "https://x.lan/h".into();
        f.fields.iter_mut().find(|x| x.about == "headers").unwrap().value = "X-A: 1\n".into();
        // Allow nas-01.
        let k = f.fields.iter().position(|x| x.group == "allow-pick").unwrap();
        f.fields[k + 1].choose("e1");
        let add = f.fields.iter().position(|x| x.group == "allow-pick" && x.button == "Add").unwrap();
        press(&mut f, add, 0);
        assert!(f.check());
        let b = f.body();
        assert_eq!(b["kind"], "webhook");
        assert_eq!(b["types"], json!([]));
        assert_eq!(b["destination"]["url"], "https://x.lan/h");
        assert_eq!(b["destination"]["headers"], json!({"X-A": "1"}));
        assert_eq!(b["destination"]["fields"], Value::Null);
        assert_eq!(b["allow"], json!([{"kind": "environment", "id": "e1", "name": "nas-01"}]));
        assert_eq!(b["block"], json!([]));
        assert!(b["destination"].get("token").is_none());
    }

    #[test]
    fn editing_keeps_secrets_and_the_record() {
        let a = &demo()[2];
        let mut with_secret = a.clone();
        with_secret["configured"] = json!(["secret"]);
        let f = channel_form(Some(&with_secret), &demo_extra());
        let secret = f.fields.iter().find(|x| x.setting == "webhook" && x.key == "destination.secret").unwrap();
        assert_eq!(secret.placeholder, "Saved; leave blank to keep");
        assert!(secret.value.is_empty());
        let b = f.body();
        assert_eq!(b["version"], 1);
        assert_eq!(b["allow"][0]["name"], "nas-01");
        assert!(b.get("configured").is_none());
    }
}
