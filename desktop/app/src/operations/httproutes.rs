//! HTTP Routes (Automation), as the web's page: each route as a card with
//! its address, what it runs, its response, authentication and arguments,
//! an example call to copy, and Edit, Rotate Secret and Delete; then the
//! webhook tokens. New Route, Edit, New Token and creating or rotating a
//! signing secret are native, the secret and the token shown once in the
//! reveal dialog. Deleting a route and revoking a token are permanent, so
//! they open the browser, as does uploading a static route's files.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{act, row, sec, t, Cx};
use crate::TableCell;

/// The web's Route icon (lucide route).
const ROUTE: &str = "M6 19a3 3 0 1 0 0-6a3 3 0 1 0 0 6 M9 19h8.5a3.5 3.5 0 0 0 0-7h-11a3.5 3.5 0 0 1 0-7H15 M18 5a3 3 0 1 0 0 6a3 3 0 1 0 0-6";

thread_local! {
    /// The route whose secret was asked for.
    static ASKED: RefCell<String> = const { RefCell::new(String::new()) };
}

const MODES: [(&str, &str); 3] =
    [("async", "Start and return the run"), ("sync", "Wait and return the result"), ("stream", "Stream output and result (server-sent events)")];
const AUTHS: [(&str, &str); 4] =
    [("none", "No authentication"), ("token", "Webhook token"), ("signature", "HMAC signature"), ("user", "Signed-in user or API key")];

fn words(list: &[(&str, &str)], k: &str) -> String {
    list.iter().find(|(a, _)| *a == k).map(|(_, b)| b.to_string()).unwrap_or_default()
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let ws = super::catalog::workspace_id();
    let q: Vec<(&str, &str)> = if ws.is_empty() { vec![] } else { vec![("workspace", ws.as_str())] };
    let get = |p: &'static str| {
        let q = q.clone();
        async move { client.call("GET", p, &q, None).await.unwrap_or_else(|_| json!([])) }
    };
    json!({
        "actions": get("/api/actions").await,
        "flows": get("/api/flows").await,
        "tokens": get("/api/webhook-tokens").await,
        "workspace": ws,
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    json!({ "actions": d["/actions"], "flows": d["/flows"], "tokens": d["/webhook-tokens"], "workspace": "w1" })
}

fn origin() -> String {
    crate::APP
        .with(|a| a.borrow().as_ref().and_then(|app| app.conn.borrow().as_ref().map(|c| c.address.trim_end_matches('/').to_string())))
        .unwrap_or_else(|| "http://127.0.0.1:5179".into())
}

/// A curl command that calls the route, as the web's example.
fn example(r: &Value, origin: &str) -> String {
    let mut path = String::new();
    let raw = s(r, "path");
    // Segments like :id become <id>.
    for (i, seg) in raw.split('/').enumerate() {
        if i > 0 {
            path.push('/');
        }
        match seg.strip_prefix(':') {
            Some(name) if !name.is_empty() => path.push_str(&format!("<{name}>")),
            _ => path.push_str(seg),
        }
    }
    let url = format!("{origin}{}{path}", if s(r, "surface") == "form" { "/form" } else { "/r" });
    let method = if s(r, "method") == "ANY" { "POST".to_string() } else { s(r, "method").into_owned() };
    let auth = match s(r, "auth").as_ref() {
        "token" => r#" -H "Authorization: Bearer <webhook token>""#,
        "signature" => {
            r#" -H "X-WMI-Timestamp: <unix seconds>" -H "X-WMI-Delivery: <unique ID>" -H "X-WMI-Signature: sha256=<hex HMAC-SHA256 of timestamp.delivery.METHOD.path?query.body>""#
        }
        "user" => r#" -H "Authorization: Bearer <API key>""#,
        _ => "",
    };
    let body = if method == "GET" || s(r, "kind") == "static" { "" } else { r#" -H "Content-Type: application/json" -d '{}'"# };
    format!("curl{} -X {method}{auth}{body} {url}", if s(r, "mode") == "stream" { " -N" } else { "" })
}

fn name_of(list: &Value, id: &str) -> String {
    arr(list).iter().find(|x| s(x, "id") == id).map(|x| s(x, "name").into_owned()).unwrap_or_default()
}

fn target(r: &Value, x: &Value) -> String {
    if s(r, "kind") == "static" {
        format!("{} files", r["files"].as_i64().unwrap_or(0))
    } else if !s(r, "flowId").is_empty() {
        format!("Flow {}", name_of(&x["flows"], &s(r, "flowId")))
    } else {
        format!("Action {}", name_of(&x["actions"], &s(r, "actionId")))
    }
}

fn card(i: usize, r: &Value, x: &Value, origin: &str) -> crate::KSec {
    let fixed = s(r, "kind") == "static";
    let mut name = t(s(r, "name").into_owned());
    name.lead = ROUTE.into();
    name.sub = format!(
        "{} /{}{}{} · {} · Owned by {}",
        if fixed { "GET".into() } else { s(r, "method") },
        if s(r, "surface") == "form" { "form" } else { "r" },
        s(r, "path"),
        if fixed { "/…" } else { "" },
        target(r, x),
        s(r, "owner")
    )
    .into();
    let enabled = r["enabled"].as_bool() != Some(false);
    let heading = vec![name, t(if enabled { "Enabled" } else { "Disabled" }).tone(if enabled { 1 } else { 4 })];
    let fact = |label: &str, words: String| {
        let mut c = t(label.to_string());
        c.sub = words.into();
        c
    };
    let auth = s(r, "auth");
    let args = if fixed {
        "—".to_string()
    } else if !s(r, "preprocessorId").is_empty() {
        "Preprocessor".into()
    } else if !s(r, "requestArg").is_empty() {
        format!("request as {}", s(r, "requestArg"))
    } else {
        "Query, parameters and body".into()
    };
    let mut summary = row(vec![
        fact("RESPONSE", if fixed { "Files".into() } else { words(&MODES, &s(r, "mode")) }),
        fact(
            "AUTHENTICATION",
            format!("{}{}", words(&AUTHS, &auth), if auth == "signature" && r["hasSecret"].as_bool() != Some(true) { " · no secret yet" } else { "" }),
        ),
        fact("ARGUMENTS", args),
    ]);
    summary.kind = 7;
    let mut rows = vec![row(heading), summary];
    let warn = if auth == "signature" && r["legacySignature"].as_bool() == Some(true) {
        "Legacy signature (insecure)"
    } else if auth == "none" && !fixed && s(r, "mode") != "async" {
        "Public, returns results"
    } else {
        ""
    };
    if !warn.is_empty() {
        let mut w = row(vec![t(warn).tone(2)]);
        w.kind = 4;
        rows.push(w);
    }
    let mut ex = row(vec![t("Example"), t(example(r, origin))]);
    ex.kind = 8;
    rows.push(ex);
    let managed = !s(r, "nodeId").is_empty();
    if managed {
        let mut m = row(vec![t(format!(
            "Managed by its Flow: change or remove it in the Flow's {} node.",
            if s(r, "surface") == "form" { "Form" } else { "Webhook" }
        ))]);
        m.kind = 4;
        rows.push(m);
    }
    let mut k = sec(&format!("rt-card-{i}"), 24, "");
    k.foot = true;
    k.rows = super::model(rows);
    let mut buttons = vec![];
    if !managed {
        buttons.push(act("rt-edit", "Edit", false));
    }
    if fixed {
        buttons.push(act("rt-files", "Files", false));
    }
    if auth == "signature" {
        buttons.push(act("rt-secret", if r["hasSecret"].as_bool() == Some(true) { "Rotate Secret" } else { "Create Secret" }, false));
    }
    if !managed {
        let mut d = act("rt-delete", "Delete", false);
        d.danger = true;
        buttons.push(d);
    }
    k.buttons = super::model(buttons);
    k
}

/// The scopes a token can have, as the web's choices.
fn scopes(routes: &[Value], x: &Value) -> Vec<(String, String)> {
    let mut out = vec![("*".to_string(), "Every route and endpoint of the workspace".to_string())];
    out.extend(
        routes
            .iter()
            .filter(|r| s(r, "kind") == "run" || s(r, "auth") == "token")
            .map(|r| (format!("route:{}", s(r, "id")), format!("Route {} {}", s(r, "method"), s(r, "path")))),
    );
    out.extend(arr(&x["actions"]).iter().map(|a| (format!("action:{}", s(a, "id")), format!("Action {} endpoint", s(a, "name")))));
    out.extend(arr(&x["flows"]).iter().map(|f| (format!("flow:{}", s(f, "id")), format!("Flow {} endpoint", s(f, "name")))));
    out
}

fn tokens_panel(routes: &[Value], x: &Value) -> crate::KSec {
    let choices = scopes(routes, x);
    let label = |sc: &str| choices.iter().find(|(k, _)| k == sc).map(|(_, w)| w.clone()).unwrap_or_else(|| sc.to_string());
    let now = super::now();
    let tokens = arr(&x["tokens"]);
    let mut k = if tokens.is_empty() {
        let mut k = sec("rt-tokens", 7, "Webhook Tokens");
        k.rows = super::model(vec![crate::kube::tabs::muted("No tokens yet.")]);
        k.widths = super::model(vec![0.0, -2.0]);
        k.cols = 2;
        k
    } else {
        let rows = tokens
            .iter()
            .map(|tk| {
                let mut name = t(s(tk, "name").into_owned());
                name.bold = true;
                let used =
                    if s(tk, "lastUsed").is_empty() { "never used".to_string() } else { format!("last used {}", crate::infra::ago(&s(tk, "lastUsed"), now)) };
                let mut revoke = t("");
                revoke.button = "Revoke".into();
                row(vec![
                    name,
                    t(arr(&tk["scopes"]).iter().map(|x| label(x.as_str().unwrap_or(""))).collect::<Vec<_>>().join(" · ")).tone(23),
                    t(format!("by {} · {used}", s(tk, "createdBy"))).tone(23),
                    revoke,
                ])
            })
            .collect();
        crate::kube::table(sec("rt-tokens", 0, "Webhook Tokens"), &[], &[0.2, 0.4, 0.28, 0.12], rows)
    };
    k.note = "Send a token as Authorization: Bearer or ?token=. Action and Flow endpoints: POST /hooks/actions/<id> or /hooks/flows/<id> (add /wait for the result); they run as the token's creator.".into();
    k.actions = super::model(vec![crate::kube::plus(act("rt-token-new", "New Token", false))]);
    k
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (routes, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_title(HTTP_ROUTES.title.into());
    let origin = origin();
    let mut bands = vec![];
    if routes.is_empty() {
        let mut k = sec("rt-empty", 14, "No Routes Yet");
        k.note = "Give an Action or Flow its own URL, with a method, path parameters and its own authentication.".into();
        bands.push(crate::kube::one(k));
    }
    for (i, r) in routes.iter().enumerate() {
        bands.push(crate::kube::one(card(i, r, &x, &origin)));
    }
    bands.push(crate::kube::one(tokens_panel(&routes, &x)));
    let can = !arr(&x["actions"]).is_empty() || !arr(&x["flows"]).is_empty();
    let head = vec![crate::ActionItem {
        id: if can { "rt-new" } else { "rt-new-off" }.into(),
        label: "New Route".into(),
        primary: true,
        needs_row: false,
        danger: false,
    }];
    crate::panels::show(st, "http-routes", HTTP_ROUTES.description, head, bands);
}

// ---- The route editor ---------------------------------------------------------------

fn route_form(r: Option<&Value>, x: &Value) -> Form {
    let v = r.cloned().unwrap_or(Value::Null);
    let editing = r.is_some();
    let actions = arr(&x["actions"]);
    let flows = arr(&x["flows"]);
    let mut fields = vec![
        F::text("name", "Route name")
            .value(&s(&v, "name"))
            .placeholder("Order webhook")
            .valid(|t| !t.trim().is_empty() && t.chars().count() <= 80, "Enter a name of up to 80 characters."),
        F::text("description", "Description").value(&s(&v, "description")).valid(|t| t.chars().count() <= 500, "Up to 500 characters."),
    ];
    let mut kind = F::new("kind", "", FK::Radio(vec![("run".into(), "Runs an Action or Flow".into()), ("static".into(), "Serves Static Files".into())]));
    kind.item = 19;
    kind.choose(if s(&v, "kind") == "static" { "static" } else { "run" });
    fields.push(kind);
    let mut method =
        F::new("method", "Method", FK::Select(["GET", "POST", "PUT", "PATCH", "DELETE", "ANY"].iter().map(|m| (m.to_string(), m.to_string())).collect()))
            .half();
    method.choose(&if editing { s(&v, "method").into_owned() } else { "POST".into() });
    fields.push(method);
    let path = if editing { s(&v, "path").into_owned() } else { "/".into() };
    fields.push(F::text("path", "Path").half().value(&path).valid(|t| t.starts_with('/') && t.chars().count() <= 200, "Start the path with /."));
    let mut targets: Vec<(String, String)> = actions.iter().map(|a| (format!("action:{}", s(a, "id")), s(a, "name").into_owned())).collect();
    targets.extend(flows.iter().map(|f| (format!("flow:{}", s(f, "id")), s(f, "name").into_owned())));
    let mut runs = F::new("_target", "Runs", FK::Select(targets));
    if !s(&v, "flowId").is_empty() {
        runs.choose(&format!("flow:{}", s(&v, "flowId")));
    } else if !s(&v, "actionId").is_empty() {
        runs.choose(&format!("action:{}", s(&v, "actionId")));
    }
    fields.push(runs);
    let mut mode = F::new("mode", "Response", FK::Select(MODES.iter().map(|(a, b)| (a.to_string(), b.to_string())).collect()));
    mode.choose(&if editing { s(&v, "mode").into_owned() } else { "sync".into() });
    fields.push(mode);
    let mut input = F::new(
        "_input",
        "Arguments",
        FK::Select(vec![
            ("merge".into(), "Query, path parameters and body".into()),
            ("request".into(), "The whole request, as one argument".into()),
            ("preprocessor".into(), "From a preprocessor Action".into()),
        ]),
    )
    .hint("Merging passes the query, path parameters and a JSON body as arguments, checked against the inputs. A preprocessor Action receives the request and returns the arguments.");
    input.choose(if !s(&v, "preprocessorId").is_empty() {
        "preprocessor"
    } else if !s(&v, "requestArg").is_empty() {
        "request"
    } else {
        "merge"
    });
    fields.push(input);
    let arg = if s(&v, "requestArg").is_empty() { "request".to_string() } else { s(&v, "requestArg").into_owned() };
    fields.push(F::text("_requestArg", "Argument name").value(&arg));
    let mut pre = vec![(String::new(), "Choose an Action".to_string())];
    pre.extend(actions.iter().map(|a| (s(a, "id").into_owned(), s(a, "name").into_owned())));
    let mut prep = F::new("_preprocessorId", "Preprocessor", FK::Select(pre))
        .hint("Receives request: {method, path, params, query, headers, body}; returns an object of arguments.");
    prep.choose(&s(&v, "preprocessorId"));
    fields.push(prep);
    fields.push(
        F::new("timeoutSeconds", "Wait for the result (seconds)", FK::Number)
            .value(&v["timeoutSeconds"].as_i64().unwrap_or(60).to_string())
            .hint("Longer runs answer 202 with the execution.")
            .valid(|t| t.parse::<u32>().is_ok_and(|n| (1..=300).contains(&n)), "Enter 1 to 300."),
    );
    let mut raw = F::new("rawResponse", "The result sets the response: {status, headers, body}", FK::Check);
    raw.value = if v["rawResponse"].as_bool() == Some(true) { "true".into() } else { String::new() };
    fields.push(raw);
    let mut auth = F::new("auth", "Authentication", FK::Select(AUTHS.iter().map(|(a, b)| (a.to_string(), b.to_string())).collect()));
    auth.choose(&if editing { s(&v, "auth").into_owned() } else { "token".into() });
    fields.push(auth);
    let mut public = F::new("", "", FK::Note);
    public.item = 15;
    public.group = "public";
    fields.push(public);
    let mut legacy = F::new(
        "legacySignature",
        "Legacy body signature (insecure): also accept an HMAC of the body alone, which can be replayed and leaves the query and path unsigned",
        FK::Check,
    );
    legacy.value = if v["legacySignature"].as_bool() == Some(true) { "true".into() } else { String::new() };
    fields.push(legacy);
    let mut replay =
        F::new("", "", FK::Note).hint("Captured requests to this route can be replayed. Move senders to timestamped signatures, then turn this off.");
    replay.item = 15;
    replay.group = "replay";
    fields.push(replay);
    fields.push(
        F::new("rateLimit", "Requests a minute", FK::Number)
            .half()
            .value(&v["rateLimit"].as_i64().unwrap_or(120).to_string())
            .hint("Per Core replica; 0 is no limit.")
            .valid(|t| t.parse::<u32>().is_ok_and(|n| n <= 100_000), "Enter 0 to 100000."),
    );
    fields.push(
        F::new("maxConcurrent", "Requests at once", FK::Number)
            .half()
            .value(&v["maxConcurrent"].as_i64().unwrap_or(10).to_string())
            .hint("Per Core replica; 0 is no limit.")
            .valid(|t| t.parse::<u32>().is_ok_and(|n| n <= 1000), "Enter 0 to 1000."),
    );
    let mut enabled = F::new("enabled", "Enabled", FK::Check);
    enabled.value = if v["enabled"].as_bool() == Some(false) { String::new() } else { "true".into() };
    fields.push(enabled);
    let mut owner = F::new("", "", FK::Note);
    owner.item = 6;
    owner.group = "owner";
    fields.push(owner);
    let (method, path) =
        if editing { ("PUT", format!("/api/http-routes/{}", crate::search::encode(&s(&v, "id")))) } else { ("POST", "/api/http-routes".to_string()) };
    let mut f = Form::new("rt-form", if editing { "Edit Route" } else { "New Route" }, method, path, fields);
    f.wide = true;
    f.submit = "Save Route".into();
    f.base = json!({ "version": v["version"].as_i64().unwrap_or(0), "workspaceId": if editing { v["workspaceId"].clone() } else { x["workspace"].clone() } });
    f.adjust = adjust;
    f.shape = shape;
    f.done = "Route saved.".into();
    f.saved = Some(again);
    adjust(&mut f);
    f
}

fn choice(f: &Form, k: &str) -> String {
    f.get(k).map(|x| x.choice().to_string()).unwrap_or_default()
}

fn on(f: &Form, k: &str) -> bool {
    f.get(k).is_some_and(|x| x.value == "true")
}

fn adjust(f: &mut Form) {
    let run = choice(f, "kind") != "static";
    let mode = choice(f, "mode");
    let input = choice(f, "_input");
    let auth = choice(f, "auth");
    let legacy = on(f, "legacySignature");
    let target = choice(f, "_target");
    for (key, shown) in [
        ("method", run),
        ("_target", run),
        ("mode", run),
        ("_input", run),
        ("_requestArg", run && input == "request"),
        ("_preprocessorId", run && input == "preprocessor"),
        ("timeoutSeconds", run && mode == "sync"),
        ("rawResponse", run && mode == "sync"),
        ("legacySignature", auth == "signature"),
    ] {
        if let Some(x) = f.field(key) {
            x.hidden = !shown;
        }
    }
    // Static files: the path takes the whole line, with its own hint.
    if let Some(x) = f.field("path") {
        x.hint = if run { "Below /r. Segments like :id are parameters." } else { "Files are served below /r and this path." }.into();
    }
    let what = if target.starts_with("flow:") { "Flow" } else { "Action" };
    for x in f.fields.iter_mut() {
        match x.group {
            "public" => {
                x.hidden = !(auth == "none" && run && mode != "async");
                x.hint = format!(
                    "Anyone on the internet can call this route, run its {what} as you and {}. Use it only for runs that are safe to expose, and keep the rate and concurrency limits low.",
                    if mode == "stream" { "read its whole output as it streams" } else { "read its result" }
                );
            }
            "replay" => x.hidden = !(auth == "signature" && legacy),
            "owner" => {
                x.hint = if auth == "user" {
                    "Runs go as the signed-in caller, who needs run access to the Action or Flow."
                } else {
                    "Runs go as you, the route's owner, while you are an administrator."
                }
                .into();
            }
            _ => {}
        }
    }
}

/// The body the web sends.
fn shape(f: &Form, body: &mut Value) {
    let run = choice(f, "kind") != "static";
    let target = choice(f, "_target");
    let input = choice(f, "_input");
    let auth = choice(f, "auth");
    let num = |k: &str| f.get(k).and_then(|x| x.value.trim().parse::<i64>().ok()).unwrap_or(0);
    let text = |k: &str| f.get(k).map(|x| x.value.trim().to_string()).unwrap_or_default();
    *body = json!({
        "workspaceId": f.base["workspaceId"],
        "name": text("name"),
        "description": text("description"),
        "method": if run { choice(f, "method") } else { "GET".into() },
        "path": text("path"),
        "kind": if run { "run" } else { "static" },
        "actionId": if run { target.strip_prefix("action:").unwrap_or("") } else { "" },
        "flowId": if run { target.strip_prefix("flow:").unwrap_or("") } else { "" },
        "mode": choice(f, "mode"),
        "auth": auth,
        "preprocessorId": if run && input == "preprocessor" { choice(f, "_preprocessorId") } else { String::new() },
        "requestArg": if run && input == "request" { text("_requestArg") } else { String::new() },
        "rawResponse": on(f, "rawResponse"),
        "timeoutSeconds": num("timeoutSeconds"),
        "legacySignature": auth == "signature" && on(f, "legacySignature"),
        "rateLimit": num("rateLimit"),
        "maxConcurrent": num("maxConcurrent"),
        "enabled": on(f, "enabled"),
        "version": f.base["version"],
    });
}

/// New Webhook Token, as the web's: a name and its scopes.
fn token_form(routes: &[Value], x: &Value) -> Form {
    let name = F::text("name", "Token name").valid(|t| !t.trim().is_empty() && t.chars().count() <= 80, "Enter a name of up to 80 characters.");
    let sc = F::new("scopes", "Scopes", FK::Checks(scopes(routes, x)));
    let mut f = Form::new("rt-token", "New Webhook Token", "POST", "/api/webhook-tokens", vec![name, sc]);
    f.submit = "Create Token".into();
    f.base = json!({ "workspaceId": x["workspace"] });
    f.ready = |f| f.get("scopes").is_some_and(|x| x.picked.iter().any(|p| *p)) && f.get("name").is_some_and(|x| !x.value.trim().is_empty());
    // The token is shown once.
    f.local = Some(|app, body| {
        app.close_form();
        let Some(client) = app.client() else { return };
        app.rt.spawn(async move {
            let r = client.call("POST", "/api/webhook-tokens", &[], Some(body)).await;
            crate::on_ui(move |app, _| match r {
                Ok(v) => {
                    again(app);
                    app.reveal_secret(
                        &format!("Token {}", s(&v, "name")),
                        "Shown once. Send it as Authorization: Bearer or ?token=.",
                        s(&v, "token").into_owned(),
                    );
                }
                Err(e) => app.summary(crate::pages::explain(&e)),
            });
        });
    });
    f
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    match id {
        "rt-new" => {
            if let Some((_, x)) = page_data(app) {
                app.open_form(route_form(None, &x));
            }
            true
        }
        "rt-new-off" => {
            app.summary("Create an Action or Flow first: a route runs one.");
            true
        }
        _ => false,
    }
}

const SECRET_NOTE: &str = "Shown once. Send X-WMI-Timestamp (unix seconds, within 5 minutes), X-WMI-Delivery (an ID unique to each delivery) and X-WMI-Signature: sha256= and the hex HMAC-SHA256 of timestamp.delivery.METHOD.path?query.body, where path?query is the request URI, such as /r/orders/7?page=2. Each delivery is accepted once.";

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((routes, x)) = page_data(app) else { return };
    match (sid, id) {
        (_, "rt-token-new") => app.open_form(token_form(&routes, &x)),
        // Revoking a token removes a credential: the browser does it.
        ("rt-tokens", "cell-button") => app.open_browser("/#HTTP%20routes"),
        _ => {
            let Some(r) = sid.strip_prefix("rt-card-").and_then(|i| i.parse::<usize>().ok()).and_then(|i| routes.get(i)) else { return };
            match id {
                "rt-edit" => app.open_form(route_form(Some(r), &x)),
                "copy" if row >= 0 => {
                    let ok = arboard::Clipboard::new().and_then(|mut c| c.set_text(example(r, &origin()))).is_ok();
                    app.summary(if ok { "Example copied." } else { "Could not copy the example." });
                }
                "rt-secret" => {
                    ASKED.with(|a| *a.borrow_mut() = s(r, "name").into_owned());
                    super::vulnerabilities::call(app, "POST", format!("/api/http-routes/{}/secret", crate::search::encode(&s(r, "id"))), None, |app, v| {
                        let name = ASKED.with(|a| a.borrow().clone());
                        again(app);
                        app.reveal_secret(&format!("{name} · Signing Secret"), SECRET_NOTE, s(v, "secret").into_owned());
                    });
                }
                // Uploading files needs the browser's file picker; deleting
                // a route is permanent.
                "rt-files" | "rt-delete" => app.open_browser("/#HTTP%20routes"),
                _ => {}
            }
        }
    }
}

pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    let routes = arr(&demo_data()["/http-routes"]);
    match id {
        "new" => Some(route_form(None, &x)),
        "edit" => Some(route_form(routes.get(2), &x)),
        "token" => Some(token_form(&routes, &x)),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static HTTP_ROUTES: Spec = Spec {
    slug: "http-routes",
    crumb: "Automation › HTTP Routes",
    title: "HTTP Routes",
    description: "Your own HTTP endpoints: run Actions and Flows from requests, stream their output, or serve static files.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/http-routes",
        query: &[("workspace", "{workspace}")],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Route", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No routes in this workspace.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/http-routes"]]),
    }],
    web: "/#HTTP%20routes",
    live: "api:/http-routes",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn routes_read_and_save_as_the_web() {
        let routes = arr(&demo_data()["/http-routes"]);
        let x = demo_extra();
        assert_eq!(example(&routes[1], "http://h"), "curl -N -X GET http://h/r/stock/<sku>");
        assert_eq!(target(&routes[0], &x), "Action Import order");
        assert_eq!(target(&routes[3], &x), "12 files");
        let f = route_form(Some(&routes[2]), &x);
        let b = f.body();
        assert_eq!(b["flowId"], "f1");
        assert_eq!(b["requestArg"], "request");
        assert_eq!(b["legacySignature"], true);
        assert_eq!(b["version"], 2);
        assert!(f.get("_preprocessorId").is_some_and(|p| p.hidden));
        let n = route_form(None, &x);
        assert_eq!(n.body()["actionId"], "a1");
        assert_eq!(n.body()["method"], "POST");
        assert_eq!(scopes(&routes, &x).len(), 1 + 4 + 2 + 1);
    }
}
