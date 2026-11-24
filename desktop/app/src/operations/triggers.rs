//! Triggers (Automation, administrators), as the web's page: a table of
//! the workspace's triggers with their source, what they run, their status
//! and events, and Edit, Disable (or Enable) and Delete. New Trigger and
//! Edit open the trigger form, whose settings follow the source. Delete
//! removes a trigger for good, so it opens the browser. An email address or
//! Event Grid endpoint carries the trigger's token: the form shows it only
//! when asked, in the dialog that shows a secret once.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{row, sec, t, Cx};
use crate::TableCell;

/// Lucide's radio, before each trigger's name.
const RADIO: &str = "M4.9 19.1C1 15.2 1 8.8 4.9 4.9 M7.8 16.2c-2.3-2.3-2.3-6.1 0-8.5 M11 12a1 1 0 1 0 2 0a1 1 0 1 0-2 0 M16.2 7.8c2.3 2.3 2.3 6.1 0 8.5 M19.1 4.9C23 8.8 23 15.1 19.1 19";

/// A source's setting: its key in config, label, hint, type, choices and
/// whether it is required.
struct Setting {
    key: &'static str,
    label: &'static str,
    hint: &'static str,
    kind: &'static str,
    options: &'static [&'static str],
    required: bool,
}

const fn set(key: &'static str, label: &'static str, hint: &'static str, kind: &'static str, options: &'static [&'static str], required: bool) -> Setting {
    Setting { key, label, hint, kind, options, required }
}

/// A source: its id, label, settings, what its credentials are and whether
/// they are required. docs/TRIGGERS.md has the details.
struct Source {
    id: &'static str,
    label: &'static str,
    settings: &'static [Setting],
    secret: &'static str,
    secret_required: bool,
}

const POLL: Setting = set("config.intervalSeconds", "Poll every (seconds)", "", "number", &[], false);

const SOURCES: &[Source] = &[
    Source {
        id: "email",
        label: "Email",
        settings: &[
            set(
                "config.mode",
                "Receive",
                "smtp: Core receives mail at its own address (WMI_SMTP_ADDR). imap: Core polls a mailbox.",
                "select",
                &["smtp", "imap"],
                true,
            ),
            set("config.address", "Address (smtp)", "The local part, such as orders; the full address with its token appears once saved.", "", &[], false),
            set("config.host", "IMAP server (imap)", "host:port, such as imap.example.com:993", "", &[], false),
            set("config.security", "IMAP security", "", "select", &["tls", "starttls", "none"], false),
            set("config.mailbox", "Mailbox", "INBOX by default.", "", &[], false),
            set("config.markSeen", "Mark messages read", "", "bool", &[], false),
            POLL,
        ],
        secret: "IMAP user:password",
        secret_required: false,
    },
    Source {
        id: "websocket",
        label: "WebSocket",
        settings: &[
            set("config.url", "URL", "ws:// or wss://", "", &[], true),
            set("config.initialMessages", "Messages to send on connect", "One per line, such as a subscription.", "list", &[], false),
        ],
        secret: "Authorization header value",
        secret_required: false,
    },
    Source {
        id: "postgres",
        label: "PostgreSQL changes",
        settings: &[
            set("config.publication", "Publication", "Created for the tables below when missing.", "", &[], true),
            set("config.tables", "Tables", "schema.table, one per line.", "list", &[], false),
            set("config.slot", "Replication slot", "Named after the trigger by default; dropped when it is deleted.", "", &[], false),
        ],
        secret: "Connection string (postgres://…), with wal_level=logical",
        secret_required: true,
    },
    Source {
        id: "mqtt",
        label: "MQTT",
        settings: &[
            set("config.broker", "Broker", "tcp://host:1883 or ssl://host:8883", "", &[], true),
            set("config.topics", "Topics", "Wildcards + and # allowed.", "list", &[], true),
            set("config.qos", "QoS", "", "select", &["1", "0", "2"], false),
        ],
        secret: "user:password",
        secret_required: false,
    },
    Source {
        id: "kafka",
        label: "Kafka",
        settings: &[
            set("config.brokers", "Brokers", "", "list", &[], true),
            set("config.topics", "Topics", "", "list", &[], true),
            set("config.group", "Consumer group", "", "", &[], true),
            set("config.fromBeginning", "Start from the oldest records", "", "bool", &[], false),
            set("config.tls", "TLS", "", "bool", &[], false),
        ],
        secret: "SASL user:password",
        secret_required: false,
    },
    Source {
        id: "nats",
        label: "NATS",
        settings: &[
            set("config.url", "URL", "nats://host:4222", "", &[], true),
            set("config.subject", "Subject", "Wildcards * and > allowed.", "", &[], true),
            set("config.queue", "Queue group", "Shares messages between several Cores.", "", &[], false),
        ],
        secret: "user:password or a token",
        secret_required: false,
    },
    Source {
        id: "amqp",
        label: "AMQP / RabbitMQ",
        settings: &[set("config.url", "URL", "amqp://host:5672/vhost or amqps://…", "", &[], true), set("config.queue", "Queue", "", "", &[], true)],
        secret: "user:password",
        secret_required: false,
    },
    Source {
        id: "sqs",
        label: "AWS SQS",
        settings: &[
            set("config.queueUrl", "Queue URL", "", "", &[], true),
            set("config.region", "Region", "", "", &[], true),
            set("config.endpoint", "Endpoint", "For SQS-compatible services.", "", &[], false),
        ],
        secret: "access key ID:secret key",
        secret_required: true,
    },
    Source {
        id: "pubsub",
        label: "Google Pub/Sub",
        settings: &[set("config.project", "Project", "", "", &[], true), set("config.subscription", "Subscription", "", "", &[], true)],
        secret: "Service account key JSON",
        secret_required: true,
    },
    Source { id: "eventgrid", label: "Azure Event Grid", settings: &[], secret: "", secret_required: false },
    Source { id: "plugin", label: "Plugin event", settings: &[], secret: "", secret_required: false },
    Source {
        id: "nextcloud",
        label: "Nextcloud",
        settings: &[
            set("config.url", "Server", "https://cloud.example.com", "", &[], true),
            set("config.types", "Activity types", "Such as file_created, file_changed; all when empty.", "list", &[], false),
            POLL,
        ],
        secret: "user:app password",
        secret_required: true,
    },
    Source {
        id: "gdrive",
        label: "Google Drive",
        settings: &[set("config.driveId", "Shared drive ID", "Your drive when empty.", "", &[], false), POLL],
        secret: "Service account key or authorized user JSON",
        secret_required: true,
    },
    Source {
        id: "gcalendar",
        label: "Google Calendar",
        settings: &[set("config.calendar", "Calendar ID", "Such as team@example.com or primary.", "", &[], true), POLL],
        secret: "Service account key or authorized user JSON",
        secret_required: true,
    },
];

fn source(id: &str) -> Option<&'static Source> {
    SOURCES.iter().find(|x| x.id == id)
}

thread_local! {
    /// What the form chooses from: actions, flows, shared values, plugin
    /// events.
    static CHOICES: RefCell<Value> = const { RefCell::new(Value::Null) };
    /// The address or endpoint of the trigger being edited (a token).
    static ADDRESS: RefCell<(String, String)> = const { RefCell::new((String::new(), String::new())) };
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let ws = super::catalog::workspace_id();
    let q = [("workspace", ws.as_str())];
    let get = |p: &'static str, scoped: bool| async move { client.call("GET", p, if scoped { &q[..] } else { &[] }, None).await.unwrap_or(Value::Null) };
    json!({
        "actions": get("/api/actions", true).await,
        "flows": get("/api/flows", true).await,
        "values": get("/api/stack-values", false).await,
        "events": get("/api/plugins/contributions", false).await,
        "workspace": ws,
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    json!({"actions": d["/actions"], "flows": d["/flows"], "values": d["/stack-values"], "events": [], "workspace": "w1"})
}

fn name_of(list: &Value, id: &str) -> Option<String> {
    arr(list).iter().find(|x| s(x, "id") == id).map(|x| s(x, "name").into_owned())
}

/// The plugin events that can start a trigger.
fn events(x: &Value) -> Vec<Value> {
    arr(&x["events"]).into_iter().filter(|c| s(c, "kind") == "event").collect()
}

// ---- The page -----------------------------------------------------------------------

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (all, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(TRIGGERS.title.into());
    let rows: Vec<crate::KRow> = all
        .iter()
        .map(|tr| {
            let mut name = t(s(tr, "name").into_owned()).bold();
            name.sub = s(tr, "description").as_ref().into();
            name.lead = RADIO.into();
            let kind = s(tr, "kind");
            let runs = name_of(&x["actions"], &s(tr, "actionId")).or_else(|| name_of(&x["flows"], &s(tr, "flowId"))).unwrap_or_else(|| "—".into());
            let enabled = tr["enabled"].as_bool() == Some(true);
            let status = s(tr, "status");
            let tone = if !enabled {
                14
            } else if status == "listening" {
                11
            } else if status == "error" {
                13
            } else {
                12
            };
            let mut state = t(if enabled { status.into_owned() } else { "disabled".into() }).tone(tone);
            let err = s(tr, "lastError");
            if enabled && !err.is_empty() {
                state.sub = err.as_ref().into();
                state.red = true;
            }
            let mut events = t(tr["events"].as_i64().unwrap_or(0).to_string());
            let last = s(tr, "lastEventAt");
            if !last.is_empty() {
                events.sub = format!("last {}", super::vulnerabilities::date(&last)).into();
            }
            let mut acts = t("");
            acts.button = "Edit".into();
            acts.button2 = if enabled { "Disable" } else { "Enable" }.into();
            acts.plain2 = true;
            let mut delete = t("");
            delete.button = "Delete".into();
            delete.red = true;
            row(vec![name, t(source(&kind).map(|k| k.label.to_string()).unwrap_or_else(|| kind.into_owned())), t(runs), state, events, acts, delete])
        })
        .collect();
    let mut k = crate::kube::wide_table(
        sec("tr-list", 0, ""),
        &["TRIGGER", "SOURCE", "RUNS", "STATUS", "EVENTS", "", ""],
        &[271.0, 175.0, 137.0, 294.0, 235.0, 165.0, 95.0],
        rows,
    );
    if all.is_empty() {
        k = sec("tr-empty", 14, "No Triggers in This Workspace");
        k.note = "A trigger listens to a source and starts its Action or Flow with each event.".into();
    }
    let mut head = vec![];
    if !p.workspace.is_empty() && p.workspace != "none" {
        head.push(crate::ActionItem {
            id: "cat-ws".into(),
            label: format!("Workspace: {} ›", p.workspace).into(),
            primary: false,
            needs_row: false,
            danger: false,
        });
    }
    head.push(crate::ActionItem { id: "tr-refresh".into(), label: "Refresh".into(), primary: false, needs_row: false, danger: false });
    head.push(crate::ActionItem { id: "tr-new".into(), label: "New Trigger".into(), primary: true, needs_row: false, danger: false });
    crate::panels::show(st, "triggers", TRIGGERS.description, head, vec![crate::kube::one(k)]);
}

// ---- The form -----------------------------------------------------------------------

/// What the API takes back: no id or read-only fields.
fn input_of(tr: &Value) -> Value {
    let mut b = tr.clone();
    if let Some(o) = b.as_object_mut() {
        for k in ["id", "owner", "status", "lastError", "lastEventAt", "events", "address", "endpoint"] {
            o.remove(k);
        }
    }
    b
}

fn setting_field(st: &Setting, config: &Value) -> F {
    let key = st.key.trim_start_matches("config.");
    let v = &config[key];
    let mut f = match st.kind {
        "bool" => {
            let mut f = F::new(st.key, st.label, FK::Check);
            f.on = v.as_bool() == Some(true);
            f
        }
        "select" => {
            let mut options: Vec<(String, String)> = if st.required { vec![] } else { vec![(String::new(), "Default".into())] };
            options.extend(st.options.iter().map(|o| (o.to_string(), o.to_string())));
            let mut f = F::new(st.key, st.label, FK::Select(options));
            f.choose(&v.as_str().map(String::from).unwrap_or_else(|| if v.is_null() { String::new() } else { v.to_string() }));
            f
        }
        "list" => {
            let mut f = F::new(st.key, st.label, FK::Lines).value(&arr(v).iter().filter_map(Value::as_str).collect::<Vec<_>>().join("\n"));
            f.rows = 3;
            f
        }
        "number" => F::new(st.key, st.label, FK::Number).value(&if v.is_null() { String::new() } else { v.to_string() }),
        _ => F::text(st.key, st.label).value(v.as_str().unwrap_or_default()),
    };
    f = f.half().hint(st.hint);
    f.required = st.required;
    f.group = "setting";
    f
}

/// The fields for a source, between Pass the event as and Description.
fn source_fields(kind: &str, tr: &Value) -> Vec<F> {
    let x = CHOICES.with(|c| c.borrow().clone());
    let Some(src) = source(kind) else { return vec![] };
    let mut out = vec![];
    if !src.secret.is_empty() {
        let mut options = vec![(String::new(), if src.secret_required { "Choose a shared secret" } else { "None" }.to_string())];
        options.extend(
            arr(&x["values"])
                .iter()
                .map(|v| (s(v, "name").into_owned(), format!("{}{}", s(v, "name"), if v["secret"].as_bool() == Some(true) { "" } else { " (visible)" }))),
        );
        let mut f = F::new("secret", &format!("Credentials: {}", src.secret), FK::Select(options)).half().hint(if src.secret_required {
            "A shared secret (Shared configuration)."
        } else {
            "Optional shared secret."
        });
        f.choose(&s(tr, "secret"));
        f.required = src.secret_required;
        f.group = "setting";
        out.push(f);
    }
    if kind == "plugin" {
        let evs = events(&x);
        let mut options = vec![(String::new(), "Choose an event".to_string())];
        options.extend(evs.iter().map(|e| (format!("{}|{}", s(e, "plugin"), s(e, "id")), format!("{}: {}", s(e, "name"), s(e, "label")))));
        let chosen = format!("{}|{}", s(&tr["config"], "plugin"), s(&tr["config"], "event"));
        let mut f = F::new("_event", "Event", FK::Select(options)).half().hint("Events installed plugins report, such as a new ticket.");
        f.choose(&chosen);
        f.required = true;
        f.group = "setting";
        out.push(f);
        if let Some(e) = evs.iter().find(|e| format!("{}|{}", s(e, "plugin"), s(e, "id")) == chosen) {
            let conns = arr(&e["connections"]);
            if conns.iter().any(|c| !s(c, "id").is_empty()) {
                let mut options = vec![(String::new(), "Any connection".to_string())];
                options.extend(conns.iter().map(|c| (s(c, "id").into_owned(), s(c, "name").into_owned())));
                let mut c = F::new("_connection", "Connection", FK::Select(options)).half();
                c.choose(&s(&tr["config"], "connection"));
                c.group = "setting";
                out.push(c);
            }
        }
    }
    out.extend(src.settings.iter().map(|st| setting_field(st, &tr["config"])));
    out
}

/// New Trigger, or Edit for `tr`.
pub fn trigger_form(tr: Option<&Value>, x: &Value) -> Form {
    CHOICES.with(|c| *c.borrow_mut() = x.clone());
    let actions = arr(&x["actions"]);
    let blank = json!({"workspaceId": s(x, "workspace"), "name": "", "description": "", "kind": "eventgrid", "config": {}, "secret": "",
        "actionId": actions.first().map(|a| s(a, "id").into_owned()).unwrap_or_default(), "flowId": "", "argument": "event", "enabled": true, "version": 0});
    let tr = tr.unwrap_or(&blank);
    let editing = !s(tr, "id").is_empty();
    ADDRESS.with(|a| *a.borrow_mut() = (s(tr, "address").into_owned(), s(tr, "endpoint").into_owned()));
    let mut kind = F::new("kind", "Source", FK::Select(SOURCES.iter().map(|k| (k.id.to_string(), k.label.to_string())).collect())).half();
    kind.choose(&s(tr, "kind"));
    kind.about = s(tr, "kind").into_owned();
    let mut runs_options = vec![(String::new(), "Choose an Action or Flow".to_string())];
    runs_options.extend(actions.iter().map(|a| (format!("action:{}", s(a, "id")), s(a, "name").into_owned())));
    runs_options.extend(arr(&x["flows"]).iter().map(|f| (format!("flow:{}", s(f, "id")), s(f, "name").into_owned())));
    let mut runs = F::new("_runs", "Runs", FK::Select(runs_options)).half();
    runs.choose(&if !s(tr, "actionId").is_empty() {
        format!("action:{}", s(tr, "actionId"))
    } else if !s(tr, "flowId").is_empty() {
        format!("flow:{}", s(tr, "flowId"))
    } else {
        String::new()
    });
    let mut enabled = F::new("enabled", "Enabled", FK::Check);
    enabled.on = tr["enabled"].as_bool() != Some(false);
    let mut fields = vec![
        F::text("name", "Name").required().half().value(&s(tr, "name")),
        kind,
        runs,
        F::text("argument", "Pass the event as").half().hint("An argument name; empty passes the event's fields as the arguments.").value(&s(tr, "argument")),
    ];
    fields.extend(source_fields(&s(tr, "kind"), tr));
    fields.push(F::text("description", "Description").half().value(&s(tr, "description")));
    fields.push(enabled);
    let (address, endpoint) = ADDRESS.with(|a| a.borrow().clone());
    if !address.is_empty() {
        let mut n = F::new("", "", FK::Note)
            .hint("Send email to the trigger's address (Show Address). The part after + is the trigger's token; keep the address private.");
        n.item = 15;
        fields.push(n);
    }
    if !endpoint.is_empty() {
        let mut n = F::new("", "", FK::Note).hint("Event Grid subscription endpoint (webhook): Show Endpoint. It carries the trigger's token.");
        n.item = 15;
        fields.push(n);
    }
    let err = s(tr, "lastError");
    if !err.is_empty() {
        let mut n = F::new("", "", FK::Note).hint(&format!("Last error: {err}"));
        n.item = 15;
        fields.push(n);
    }
    let (method, path) =
        if editing { ("PUT", format!("/api/triggers/{}", crate::search::encode(&s(tr, "id")))) } else { ("POST", "/api/triggers".to_string()) };
    let mut f = Form::new("tr-form", &if editing { format!("Edit {}", s(tr, "name")) } else { "New Trigger".into() }, method, path, fields);
    f.wide = true;
    f.submit = "Save Trigger".into();
    f.cancel = "Close".into();
    f.done = "Trigger saved.".into();
    f.base = input_of(tr);
    if !address.is_empty() {
        f.buttons.push(("tr-address", "Show Address".into()));
    }
    if !endpoint.is_empty() {
        f.buttons.push(("tr-endpoint", "Show Endpoint".into()));
    }
    f.adjust = |f| {
        // Another source: its own settings, from none.
        let Some(k) = f.get("kind") else { return };
        let (now, was) = (k.choice().to_string(), k.about.clone());
        if now == was {
            return;
        }
        f.base["config"] = json!({});
        f.base["secret"] = json!("");
        if let Some(k) = f.field("kind") {
            k.about = now.clone();
        }
        let at = f.fields.iter().position(|x| x.key == "argument").map_or(4, |i| i + 1);
        let end = f.fields.iter().position(|x| x.key == "description").unwrap_or(at);
        let fresh = source_fields(&now, &json!({"config": {}}));
        f.fields.splice(at..end, fresh);
    };
    f.shape = |f, b| {
        let runs = f.get("_runs").map(|x| x.choice().to_string()).unwrap_or_default();
        let (k, id) = runs.split_once(':').unwrap_or(("", ""));
        b["actionId"] = json!(if k == "action" { id } else { "" });
        b["flowId"] = json!(if k == "flow" { id } else { "" });
        if let Some(ev) = f.get("_event") {
            let (plugin, event) = ev.choice().split_once('|').unwrap_or(("", ""));
            b["config"] = if plugin.is_empty() { json!({}) } else { json!({"plugin": plugin, "event": event}) };
            if let Some(c) = f.get("_connection").filter(|c| !c.choice().is_empty()) {
                b["config"]["connection"] = json!(c.choice());
            }
        }
        if let Some(o) = b["config"].as_object_mut() {
            // Empty numbers are left out, and QoS is a number, as the web's.
            o.retain(|_, v| !v.is_null());
            if let Some(q) = o.get("qos").and_then(Value::as_str).and_then(|q| q.parse::<i64>().ok()) {
                o.insert("qos".into(), json!(q));
            }
        }
        if let Some(o) = b.as_object_mut() {
            for k in ["_runs", "_event", "_connection"] {
                o.remove(k);
            }
        }
    };
    f.saved = Some(again);
    f
}

/// Show Address and Show Endpoint, beside Save: the trigger's token, once.
pub fn form_button(app: &crate::App, id: &str) -> bool {
    let (address, endpoint) = ADDRESS.with(|a| a.borrow().clone());
    match id {
        "tr-address" => {
            app.reveal_secret("Trigger Address", "Send email to this address. The part after + is the trigger's token; keep the address private.", address)
        }
        "tr-endpoint" => app.reveal_secret("Event Grid Endpoint", "Subscribe Event Grid to this webhook endpoint. It carries the trigger's token.", endpoint),
        _ => return false,
    }
    true
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    match id {
        "tr-refresh" => app.ops_tab(0),
        "tr-new" => {
            if let Some((_, x)) = page_data(app) {
                app.open_form(trigger_form(None, &x));
            }
        }
        _ => return false,
    }
    true
}

pub fn panel_act(app: &crate::App, _sid: &str, id: &str, row: i32, item: i32) {
    let Some((all, x)) = page_data(app) else { return };
    let Some(tr) = all.get(row.max(0) as usize) else { return };
    match (id, item) {
        ("cell-button", 5) => app.open_form(trigger_form(Some(tr), &x)),
        ("cell-button2", 5) => {
            let mut body = input_of(tr);
            body["enabled"] = json!(tr["enabled"].as_bool() != Some(true));
            super::vulnerabilities::call(app, "PUT", format!("/api/triggers/{}", crate::search::encode(&s(tr, "id"))), Some(body), |app, _| again(app));
        }
        // Deleting a trigger is for good.
        ("cell-button", 6) => app.open_browser("/#Triggers"),
        _ => {}
    }
}

/// The demo's dialogs: new, edit (email) and mqtt.
pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    let all = demo_data()["/triggers"].clone();
    match id {
        "new" => Some(trigger_form(None, &x)),
        "edit" => Some(trigger_form(Some(&all[0]), &x)),
        "mqtt" => Some(trigger_form(Some(&all[1]), &x)),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static TRIGGERS: Spec = Spec {
    slug: "triggers",
    crumb: "Automation › Triggers",
    title: "Triggers",
    description: "Start Actions and Flows from email, message queues, database changes, WebSockets and cloud events.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/triggers",
        query: &[("workspace", "{workspace}")],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Trigger", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No triggers in this workspace.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/triggers"]]),
    }],
    web: "/#Triggers",
    live: "api:/triggers",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_new_source_starts_from_no_settings() {
        let tr = json!({"id": "t1", "name": "m", "kind": "mqtt", "config": {"broker": "tcp://b:1883", "topics": ["a"], "qos": 1}, "secret": "x", "enabled": true, "version": 2, "address": "a+tok@x", "status": "listening"});
        let mut f = trigger_form(Some(&tr), &json!({}));
        let b = f.body();
        assert_eq!(b["config"]["qos"], 1);
        assert_eq!(b["config"]["topics"], json!(["a"]));
        assert!(b.get("address").is_none() && b.get("status").is_none());
        f.field("kind").unwrap().choose("nats");
        (f.adjust)(&mut f);
        let b = f.body();
        assert!(b["config"].get("broker").is_none());
        assert!(f.get("config.subject").is_some());
    }

    #[test]
    fn the_address_is_never_in_the_form() {
        let tr = json!({"id": "t1", "name": "m", "kind": "email", "config": {}, "address": "orders+s3cret@in.example.com"});
        let f = trigger_form(Some(&tr), &json!({}));
        let words = format!("{:?}", f.fields.iter().map(|x| (&x.value, &x.hint, &x.label)).collect::<Vec<_>>());
        assert!(!words.contains("s3cret"));
    }
}
