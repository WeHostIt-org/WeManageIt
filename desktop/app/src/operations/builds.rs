//! Image Builds and Build Runners (Automation, administrators), as the
//! web's pages: a card for each build or runner, with its details and
//! what it last did. Build, Check, New, Edit and Edit Details are native;
//! Delete forgets the build or runner for good, so it opens the page in
//! the browser. Build secrets and a runner's AWS secret key are never
//! shown: the forms take new ones, and keep the saved ones when left
//! empty.

use std::cell::RefCell;
use std::collections::HashMap;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, details, page_data, short, variables};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{row, sec, t, two, Cx};
use crate::TableCell;

/// Lucide's hammer, the build card's icon.
const HAMMER: &str = "M15 12l-9.373 9.373a1 1 0 0 1-3.001-3L12 9 M18 15l4-4 M21.5 11.5l-1.914-1.914A2 2 0 0 1 19 8.172v-.344a2 2 0 0 0-.586-1.414l-1.657-1.657A6 6 0 0 0 12.516 3H9l1.243 1.243A6 6 0 0 1 12 8.485V10l2 2h1.172a2 2 0 0 1 1.414.586L18.5 14.5";
/// Lucide's server, a pool of Servers.
const SERVER: &str = "M4 2h16a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2z M4 14h16a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2z M6 6h.01 M6 18h.01";
/// Lucide's cloud, temporary AWS instances.
const CLOUD: &str = "M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z";

thread_local! {
    /// Check's answers by runner id: (ok, message), as the web keeps them.
    static CHECKS: RefCell<HashMap<String, (bool, String)>> = RefCell::new(HashMap::new());
    /// The runner being checked.
    static CHECKING: RefCell<String> = const { RefCell::new(String::new()) };
}

/// Servers and engines a build can run on (not clusters).
fn environments(x: &Value) -> Vec<Value> {
    arr(&x["environments"]).into_iter().filter(|e| s(e, "kind") != "kubernetes").collect()
}

fn get_all(kind: &'static str) -> [(&'static str, &'static str); 3] {
    [("kind", kind), ("limit", "500"), ("offset", "0")]
}

pub async fn extra(client: &wemanageit::Client, slug: &str) -> Value {
    let get =
        |p: &'static str, q: [(&'static str, &'static str); 3], n: usize| async move { client.call("GET", p, &q[..n], None).await.unwrap_or(Value::Null) };
    let none = [("", ""); 3];
    if slug == "runners" {
        json!({
            "environments": get("/api/environments", none, 0).await,
            "details": get("/api/resources", get_all("builder"), 3).await,
        })
    } else {
        json!({
            "environments": get("/api/environments", none, 0).await,
            "repositories": get("/api/git/repositories", none, 0).await,
            "builders": get("/api/builders", none, 0).await,
            "details": get("/api/resources", get_all("build"), 3).await,
        })
    }
}

pub fn demo_extra(slug: &str) -> Value {
    let d = demo_data();
    let kind = if slug == "runners" { "builder" } else { "build" };
    json!({
        "environments": d["environments"],
        "repositories": d["/git/repositories"],
        "builders": d["/builders"],
        "details": d[format!("/resources?kind={kind}&limit=500&offset=0").as_str()],
    })
}

/// The card's details row: description, tags and Edit Details.
fn details_row(x: &Value, id: &str) -> Option<crate::KRow> {
    let d = details(x, id)?;
    let tags: Vec<String> = arr(&d["tags"]).iter().filter_map(Value::as_str).map(String::from).collect();
    let empty = s(d, "description").is_empty() && tags.is_empty() && arr(&d["links"]).is_empty();
    let mut cells = vec![t(s(d, "description").into_owned())];
    cells.extend(tags.into_iter().map(t));
    let mut edit = t("");
    edit.button = if empty { "Add Details" } else { "Edit Details" }.into();
    edit.lead = super::checkouts::PENCIL.into();
    cells.push(edit);
    let mut r = row(cells);
    r.kind = 1;
    Some(r)
}

pub(crate) fn fact(label: &str, value: String, mono: bool) -> crate::KRow {
    let mut v = t(value);
    v.mono = mono;
    let mut r = row(vec![t(label), v]);
    r.kind = 2;
    r
}

pub(crate) fn heading(icon: &'static str, name: &str, sub: String, badge: Option<(String, i32)>) -> crate::KRow {
    let mut n = t(name.to_string());
    n.sub = sub.into();
    n.lead = icon.into();
    let mut cells = vec![n];
    if let Some((b, tone)) = badge {
        cells.push(t(b).tone(tone));
    }
    row(cells)
}

/// Cards two to a row, or the empty state.
pub(crate) fn grid(cards: Vec<crate::KSec>, empty: (&str, &str)) -> Vec<crate::KBand> {
    let mut bands = vec![];
    if cards.is_empty() {
        let mut k = sec("empty", 14, empty.0);
        k.note = empty.1.into();
        bands.push(crate::kube::one(k));
    }
    for pair in cards.chunks(2) {
        let b = pair.get(1).cloned().unwrap_or_else(|| sec("", 11, ""));
        bands.push(two(pair[0].clone(), b, 0.5));
    }
    bands
}

fn index(sid: &str, prefix: &str) -> Option<usize> {
    sid.strip_prefix(prefix).and_then(|i| i.parse().ok())
}

/// Where a build or runner runs, as RunsOn's choices: Servers and
/// engines, then the Build Runners as "builder:<id>".
fn runs_on(x: &Value) -> Vec<(String, String)> {
    let mut runs: Vec<(String, String)> = environments(x).iter().map(|e| (s(e, "id").into_owned(), s(e, "name").into_owned())).collect();
    runs.extend(
        arr(&x["builders"]).iter().map(|b| {
            (format!("builder:{}", s(b, "id")), format!("{} · {}", s(b, "name"), if s(b, "kind") == "aws" { "AWS instances" } else { "Server pool" }))
        }),
    );
    runs
}

fn lines_of(m: &Value) -> String {
    m.as_object().map(|o| o.iter().map(|(k, v)| format!("{k}={}", v.as_str().unwrap_or_default())).collect::<Vec<_>>().join("\n")).unwrap_or_default()
}

fn strings(v: &Value) -> Vec<String> {
    arr(v).iter().filter_map(Value::as_str).map(String::from).collect()
}

// ---- Image Builds -------------------------------------------------------------------

fn source_text(b: &Value) -> String {
    match s(b, "source").as_ref() {
        "git" => {
            let at = if !s(b, "commit").is_empty() {
                format!(" @ {}", short(&s(b, "commit"), 12))
            } else if !s(b, "branch").is_empty() {
                format!(" · {}", s(b, "branch"))
            } else {
                String::new()
            };
            format!("{}{} · {}", s(b, "repository"), at, s(b, "context"))
        }
        "inline" => "Dockerfile written here".into(),
        _ => format!("{} on the Server", s(b, "context")),
    }
}

pub fn draw_builds(st: &crate::AppState, p: &super::catalog::Page) {
    let (all, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(BUILDS.title.into());
    let cards = all.iter().enumerate().map(|(i, b)| build_card(i, b, &x)).collect();
    let bands = grid(
        cards,
        (
            "No Builds Yet",
            "Build an image from a Git repository, a Dockerfile written here or a context on a Server. Builds run on a Docker engine or on a Server whose agent runs with -builds, and can push to your registries.",
        ),
    );
    let head = vec![crate::ActionItem { id: "ib-new".into(), label: "New Build".into(), primary: true, needs_row: false, danger: false }];
    crate::panels::show(st, "builds", BUILDS.description, head, bands);
    if environments(&x).is_empty() {
        st.set_list_header_off("ib-new".into());
    }
}

fn build_card(i: usize, b: &Value, x: &Value) -> crate::KSec {
    let built = !s(b, "lastBuiltAt").is_empty();
    let place = if s(b, "builderId").is_empty() { s(b, "environment").into_owned() } else { format!("Build Runner {}", s(b, "builderName")) };
    let badge = if built { (format!("Build #{}", b["number"].as_i64().unwrap_or(0)), 1) } else { ("Not built".to_string(), 4) };
    let mut rows = vec![heading(HAMMER, &s(b, "name"), format!("{} → {}", source_text(b), place), Some(badge))];
    rows.extend(details_row(x, &s(b, "id")));
    let commit = s(b, "lastCommit");
    rows.push(fact("Image", format!("{}:{}", s(b, "image"), strings(&b["tags"]).join(", ")), true));
    let builder = if s(b, "builder") == "buildx" { "Buildx" } else { "docker build" };
    let push = if b["push"].as_bool() == Some(true) { " · pushes" } else { " · keeps the image on the host" };
    rows.push(fact("Builder", format!("{builder}{push}"), false));
    let last = if built {
        let at = super::vulnerabilities::date(&s(b, "lastBuiltAt"));
        if commit.is_empty() {
            at
        } else {
            format!("{at} · {}", short(&commit, 12))
        }
    } else {
        "—".into()
    };
    rows.push(fact("Last build", last, false));
    let images = strings(&b["lastImages"]);
    if !images.is_empty() {
        rows.push(fact("Images", images.join(", "), true));
    }
    let mut k = sec(&format!("ib-card-{i}"), 24, "");
    k.rows = super::model(rows);
    k.buttons = super::model(vec![
        crate::kube::act("ib-build", "Build", true),
        crate::kube::act("ib-edit", "Edit", false),
        crate::kube::act("ib-delete", "Delete", false),
    ]);
    k
}

const SOURCES: [(&str, &str); 3] = [("git", "Git repository"), ("inline", "Dockerfile written here"), ("host", "Context on the Server")];

/// New Image Build, or Edit Image Build for `b`.
pub fn build_form(b: Option<&Value>, x: &Value) -> Form {
    let blank = json!({"source": "git", "context": ".", "dockerfile": "Dockerfile", "dockerfileContent": "FROM alpine:3\n", "builder": "buildx", "tags": ["latest", "{number}"], "push": false});
    let b = b.unwrap_or(&blank);
    let editing = !s(b, "id").is_empty();
    let mono = |mut f: F, rows: u32| {
        f.mono = true;
        f.rows = rows;
        f
    };
    let mut on = F::new("_runs", "Build on", FK::Select(runs_on(x))).half();
    let envs = environments(x);
    on.choose(&if s(b, "builderId").is_empty() {
        let e = s(b, "environmentId");
        if e.is_empty() {
            envs.first().map(|e| s(e, "id").into_owned()).unwrap_or_default()
        } else {
            e.into_owned()
        }
    } else {
        format!("builder:{}", s(b, "builderId"))
    });
    let mut source = F::new("source", "Source", FK::Radio(SOURCES.iter().map(|(a, b)| (a.to_string(), b.to_string())).collect()));
    source.item = 17;
    source.choose(&s(b, "source"));
    let repos: Vec<(String, String)> = arr(&x["repositories"])
        .iter()
        .map(|r| {
            let at = if s(r, "commit").is_empty() { s(r, "branch").into_owned() } else { format!("pinned {}", short(&s(r, "commit"), 12)) };
            (s(r, "id").into_owned(), format!("{} · {}", s(r, "name"), at))
        })
        .collect();
    let mut repo = F::new("repositoryId", "Git repository", FK::Select(repos)).half();
    repo.choose(&s(b, "repositoryId"));
    let mut builder =
        F::new("builder", "Builder", FK::Select(vec![("buildx".into(), "docker buildx build".into()), ("docker".into(), "docker build".into())])).half();
    builder.choose(&s(b, "builder"));
    let mut push = F::new("push", "Push to the registry after building, with matching registry credentials", FK::Check);
    push.on = b["push"].as_bool() == Some(true);
    let names = strings(&b["secretNames"]);
    let mut kept = F::new("_kept", "Saved secrets", FK::Checks(names.iter().map(|n| (n.clone(), format!("Keep {n}"))).collect()));
    kept.picked = vec![true; names.len()];
    kept.hidden = names.is_empty();
    let pairs = |v: &str| variables(v).is_ok();
    let fields = vec![
        F::text("name", "Name").required().half().value(&s(b, "name")),
        on,
        source,
        repo,
        F::text("branch", "Branch").half().hint("Empty uses the repository's branch.").value(&s(b, "branch")),
        {
            let mut c = mono(F::text("commit", "Pinned commit").half().hint("A full SHA; empty follows the branch.").value(&s(b, "commit")), 0);
            c.ends_row = true;
            c
        },
        mono(
            F::new("dockerfileContent", "Dockerfile", FK::Multi)
                .hint("The build context is empty; use remote sources such as images or ADD with a URL.")
                .value(&s(b, "dockerfileContent")),
            8,
        ),
        F::text("context", "Build context").required().half().value(&s(b, "context")),
        F::text("dockerfile", "Dockerfile path").required().half().hint("Relative to the context.").value(&s(b, "dockerfile")),
        F::text("image", "Image").required().half().hint("Without a tag, such as registry.example.org/team/app.").value(&s(b, "image")),
        F::text("_tags", "Tags").half().hint("Comma separated; may use {number}, {commit}, {branch} and {date}.").value(&strings(&b["tags"]).join(", ")),
        builder,
        push,
        mono(F::new("_args", "Build arguments", FK::Multi).half().hint("NAME=value, one per line.").value(&lines_of(&b["args"])), 3)
            .valid(pairs, "Write build arguments as NAME=value, one per line."),
        mono(F::new("_labels", "Labels", FK::Multi).half().hint("key=value, one per line.").value(&lines_of(&b["labels"])), 3)
            .valid(pairs, "Write labels as key=value, one per line."),
        mono(
            F::new("_secrets", "Build secrets", FK::Multi)
                .hint("id=value, one per line, used with RUN --mount=type=secret. Values are stored encrypted and never shown again.")
                .placeholder(if names.is_empty() { "" } else { "Add or replace secrets" }),
            2,
        )
        .valid(pairs, "Write secrets as id=value, one per line."),
        kept,
        mono(
            F::new("flags", "Extra flags", FK::Lines)
                .half()
                .hint("One per line, such as --platform=linux/amd64,linux/arm64.")
                .value(&strings(&b["flags"]).join("\n")),
            3,
        ),
        mono(
            F::new("preBuild", "Pre-build command", FK::Multi).half().hint("Runs with sh in the context on the build host first.").value(&s(b, "preBuild")),
            3,
        ),
    ];
    let (method, path) = if editing { ("PUT", format!("/api/builds/{}", crate::search::encode(&s(b, "id")))) } else { ("POST", "/api/builds".to_string()) };
    let mut f = Form::new("ib-form", if editing { "Edit Image Build" } else { "New Image Build" }, method, path, fields);
    f.wide = true;
    f.submit = "Save Build".into();
    f.done = "Build saved.".into();
    f.base = if editing { b.clone() } else { blank.clone() };
    f.adjust = adjust_build;
    f.shape = |f, b| {
        let get = |k: &str| f.get(k).map(|x| x.value.clone()).unwrap_or_default();
        let runs = f.get("_runs").map(|x| x.choice().to_string()).unwrap_or_default();
        let mut secrets = serde_json::Map::new();
        if let Some(k) = f.get("_kept") {
            if let FK::Checks(o) = &k.kind {
                for ((name, _), on) in o.iter().zip(&k.picked) {
                    if *on {
                        secrets.insert(name.clone(), json!(""));
                    }
                }
            }
        }
        secrets.extend(variables(&get("_secrets")).unwrap_or_default());
        match runs.strip_prefix("builder:") {
            Some(id) => {
                b["builderId"] = json!(id);
                b["environmentId"] = json!("");
                b["push"] = json!(true);
            }
            None => {
                b["environmentId"] = json!(runs);
                b["builderId"] = json!("");
            }
        }
        b["args"] = Value::Object(variables(&get("_args")).unwrap_or_default());
        b["labels"] = Value::Object(variables(&get("_labels")).unwrap_or_default());
        b["secrets"] = Value::Object(secrets);
        b["tags"] = json!(get("_tags").split(|c: char| c == ',' || c.is_whitespace()).filter(|x| !x.is_empty()).collect::<Vec<_>>());
        if let Some(o) = b.as_object_mut() {
            for k in ["_runs", "_tags", "_args", "_labels", "_secrets", "_kept", "secretNames"] {
                o.remove(k);
            }
        }
    };
    f.saved = Some(again);
    adjust_build(&mut f);
    f
}

/// Shows the fields for the chosen source, and what a Build Runner
/// requires (it pushes, and has no Server context).
fn adjust_build(f: &mut Form) {
    let runner = f.get("_runs").is_some_and(|x| x.choice().starts_with("builder:"));
    if runner && f.get("source").is_some_and(|x| x.choice() == "host") {
        if let Some(x) = f.field("source") {
            x.choose("git");
        }
    }
    let source = f.get("source").map(|x| x.choice().to_string()).unwrap_or_default();
    for (key, shown) in [
        ("repositoryId", source == "git"),
        ("branch", source == "git"),
        ("commit", source == "git"),
        ("dockerfileContent", source == "inline"),
        ("context", source != "inline"),
        ("dockerfile", source != "inline"),
    ] {
        if let Some(x) = f.field(key) {
            x.hidden = !shown;
        }
    }
    if let Some(x) = f.field("context") {
        x.hint = if source == "host" { "An absolute path on the build Server." } else { "A directory in the repository, such as . or app." }.into();
    }
    if let Some(x) = f.field("_runs") {
        x.hint = if runner {
            "The Build Runner picks a Server for each build. Builds on a Build Runner push their images."
        } else {
            "A Docker engine, a Server whose agent runs with -builds, or a Build Runner."
        }
        .into();
    }
    // A Build Runner has no Server of its own to hold the context.
    if let Some(x) = f.field("source") {
        x.offs = vec![false, false, runner];
    }
    if let Some(x) = f.field("push") {
        if runner {
            x.on = true;
        }
        x.disabled = runner;
    }
}

// ---- Build Runners ------------------------------------------------------------------

pub fn draw_runners(st: &crate::AppState, p: &super::catalog::Page) {
    let (all, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(RUNNERS.title.into());
    let cards = all.iter().enumerate().map(|(i, b)| runner_card(i, b, &x)).collect();
    let bands = grid(
        cards,
        (
            "No Build Runners Yet",
            "A Build Runner spreads builds and checkouts across several Servers, or launches a temporary AWS instance for each run. Choose it as the place to run in Image builds and Checkouts.",
        ),
    );
    let head = vec![crate::ActionItem { id: "br-new".into(), label: "New Build Runner".into(), primary: true, needs_row: false, danger: false }];
    crate::panels::show(st, "runners", RUNNERS.description, head, bands);
}

fn plural(n: i64, word: &str) -> String {
    format!("{n} {word}{}", if n == 1 { "" } else { "s" })
}

fn capital(x: &str) -> String {
    let mut c = x.chars();
    c.next().map(|f| f.to_uppercase().collect::<String>() + c.as_str()).unwrap_or_default()
}

fn runner_card(i: usize, b: &Value, x: &Value) -> crate::KSec {
    let aws = s(b, "kind") == "aws";
    let a = &b["aws"];
    let slots = b["slots"].as_i64().unwrap_or(1);
    let sub = if aws {
        format!(
            "{} {} in {} · up to {} at once",
            if a["spot"].as_bool() == Some(true) { "Spot" } else { "On-demand" },
            s(a, "instanceType"),
            s(a, "region"),
            a["maxInstances"].as_i64().unwrap_or(0)
        )
    } else {
        format!("{} · {} each", plural(arr(&b["environmentIds"]).len() as i64, "Server"), plural(slots, "run"))
    };
    let mut rows = vec![heading(if aws { CLOUD } else { SERVER }, &s(b, "name"), sub, None)];
    rows.extend(details_row(x, &s(b, "id")));
    let now = super::now();
    if aws {
        let instances = arr(&b["instances"]);
        if instances.is_empty() {
            let mut r = row(vec![t("No instances in the last 7 days.")]);
            r.kind = 4;
            rows.push(r);
        }
        for i in instances.iter().take(5) {
            let state = s(i, "state");
            let tone = match state.as_ref() {
                "ready" => 1,
                "terminating" => 2,
                "failed" => 3,
                "starting" | "launching" | "terminated" => 4,
                _ => 9,
            };
            let mut name = t(format!(
                "{}{}",
                if s(i, "instanceId").is_empty() { "Launching".into() } else { s(i, "instanceId").into_owned() },
                if i["spot"].as_bool() == Some(true) { " · Spot" } else { "" }
            ));
            name.mono = true;
            let mut r = row(vec![name, t(capital(&state)).tone(tone), t(crate::infra::ago(&s(i, "launchedAt"), now)), t(s(i, "detail").into_owned())]);
            r.kind = 3;
            rows.push(r);
        }
    } else {
        for v in arr(&b["servers"]) {
            let busy = v["busy"].as_i64().unwrap_or(0);
            let state = if v["online"].as_bool() == Some(false) {
                t("Offline").tone(3)
            } else if busy > 0 {
                t(format!("{busy} of {slots} busy")).tone(2)
            } else {
                t("Idle").tone(1)
            };
            let mut r = row(vec![t(s(&v, "name").into_owned()), state]);
            r.kind = 3;
            rows.push(r);
        }
    }
    if let Some((ok, message)) = CHECKS.with(|c| c.borrow().get(s(b, "id").as_ref()).cloned()) {
        let mut r = row(vec![t(message).tone(if ok { 1 } else { 3 })]);
        r.kind = 4;
        rows.push(r);
    }
    let mut k = sec(&format!("br-card-{i}"), 24, "");
    k.rows = super::model(rows);
    k.buttons = super::model(vec![
        crate::kube::act("br-check", if aws { "Check AWS Access" } else { "Check Servers" }, false),
        crate::kube::act("br-edit", "Edit", false),
        crate::kube::act("br-delete", "Delete", false),
    ]);
    k
}

const AWS_KEYS: [&str; 18] = [
    "_about",
    "aws.region",
    "aws.accessKeyId",
    "aws.secretAccessKey",
    "aws.imageId",
    "aws.instanceType",
    "aws.subnetId",
    "_groups",
    "aws.keyName",
    "aws.instanceProfile",
    "aws.spot",
    "aws.spotMaxPrice",
    "aws.onDemandFallback",
    "aws.maxInstances",
    "aws.bootMinutes",
    "aws.maxMinutes",
    "aws.coreUrl",
    "aws.agentImage",
];

/// New Build Runner, or Edit Build Runner for `b`.
pub fn runner_form(b: Option<&Value>, x: &Value) -> Form {
    let blank = json!({"kind": "servers", "environmentIds": [], "slots": 1});
    let b = b.unwrap_or(&blank);
    let editing = !s(b, "id").is_empty();
    let defaults = json!({"instanceType": "c7i.large", "spot": true, "onDemandFallback": true, "maxInstances": 2, "bootMinutes": 10, "maxMinutes": 360});
    let a = |k: &str| -> Value {
        let v = &b["aws"][k];
        if v.is_null() {
            defaults[k].clone()
        } else {
            v.clone()
        }
    };
    let txt = |k: &str| a(k).as_str().map(String::from).unwrap_or_else(|| if a(k).is_null() { String::new() } else { a(k).to_string() });
    let mono = |mut f: F| {
        f.mono = true;
        f
    };
    let area = |mut f: F| {
        f.mono = true;
        f.rows = 3;
        f
    };
    let check = |key: &'static str, label: &str, on: bool| {
        let mut f = F::new(key, label, FK::Check);
        f.on = on;
        f
    };
    let mut kind =
        F::new("kind", "Runs on", FK::Radio(vec![("servers".into(), "Servers you manage".into()), ("aws".into(), "Temporary AWS instances".into())]));
    kind.item = 17;
    kind.choose(&s(b, "kind"));
    let ids = strings(&b["environmentIds"]);
    let docker: Vec<Value> = arr(&x["environments"]).into_iter().filter(|e| s(e, "kind") == "docker").collect();
    let mut pool = F::new(
        "environmentIds",
        "",
        FK::Checks(
            docker
                .iter()
                .map(|e| {
                    (
                        s(e, "id").into_owned(),
                        format!("{}{}", s(e, "name"), if s(e, "endpoint").starts_with("agent://") { " · agent" } else { " · Docker engine" }),
                    )
                })
                .collect(),
        ),
    );
    pool.picked = docker.iter().map(|e| ids.contains(&s(e, "id").into_owned())).collect();
    pool.frame = 3;
    let mut legend = F::new("_pool", "Servers", FK::Note);
    legend.item = 6;
    legend.frame = 1;
    let mut about = F::new("_pool_about", "", FK::Note).hint(
        "Each build or checkout takes the least busy online Server with a free slot, and waits while all are busy. Checkouts need Servers that run the agent.",
    );
    about.frame = 2;
    let has_secret = b["aws"]["hasSecret"].as_bool() == Some(true);
    let mut secret = F::new("aws.secretAccessKey", "Secret access key", FK::Secret).half().hint(if has_secret {
        "Saved; leave empty to keep it."
    } else {
        "Stored encrypted and never shown again."
    });
    secret.required = !has_secret;
    // The web's muted paragraph before the AWS fields.
    let mut about_aws = F::new("_about", "", FK::Note).hint("Each run launches one instance with a one-time onboarding key. It installs Docker if the image lacks it, starts the agent with builds and checkouts, does the work, and is terminated and removed from Servers afterwards. Instances also shut themselves down after the time limit, in case Core cannot reach AWS.");
    about_aws.item = 6;
    let fields = vec![
        F::text("name", "Name").required().hint("Lowercase letters, digits, ., - and _.").value(&s(b, "name")),
        kind,
        legend,
        about,
        pool,
        F::new("slots", "Runs per Server at once", FK::Number)
            .hint("1–16. Builds are CPU and disk heavy; start with 1.")
            .value(&b["slots"].as_i64().unwrap_or(1).max(1).to_string()),
        about_aws,
        F::text("aws.region", "Region").required().half().placeholder("us-east-1").value(&txt("region")),
        F::text("aws.accessKeyId", "Access key ID").required().half().value(&txt("accessKeyId")),
        secret,
        mono(
            F::text("aws.imageId", "Image (AMI)")
                .required()
                .half()
                .hint("Amazon Linux, Ubuntu or Debian work; Docker is installed when missing.")
                .placeholder("ami-0abcdef1234567890")
                .value(&txt("imageId")),
        ),
        F::text("aws.instanceType", "Instance type").required().half().value(&txt("instanceType")),
        mono(F::text("aws.subnetId", "Subnet").half().hint("Empty uses the default VPC.").value(&txt("subnetId"))),
        mono(
            F::text("_groups", "Security groups")
                .half()
                .hint("Comma separated. Instances only need outbound HTTPS to Core and registries.")
                .value(&strings(&b["aws"]["securityGroupIds"]).join(", ")),
        ),
        F::text("aws.keyName", "Key pair").half().hint("Optional, for SSH while debugging.").value(&txt("keyName")),
        F::text("aws.instanceProfile", "Instance profile").half().hint("Optional IAM role, such as for pushing to ECR.").value(&txt("instanceProfile")),
        check("aws.spot", "Use Spot instances", a("spot").as_bool() == Some(true)),
        F::text("aws.spotMaxPrice", "Spot maximum price").half().hint("USD per hour; empty pays up to the on-demand price.").value(&txt("spotMaxPrice")),
        check("aws.onDemandFallback", "Launch on-demand when Spot capacity is refused", a("onDemandFallback").as_bool() == Some(true)).half(),
        F::new("aws.maxInstances", "Instances at once", FK::Number).half().hint("1–50. Later runs wait for one to finish.").value(&txt("maxInstances")),
        F::new("aws.bootMinutes", "Minutes to start", FK::Number).half().hint("2–60.").value(&txt("bootMinutes")),
        F::new("aws.maxMinutes", "Time limit (minutes)", FK::Number)
            .half()
            .hint("10–1440; the instance shuts itself down after this.")
            .value(&txt("maxMinutes")),
        F::text("aws.coreUrl", "Core address for instances").half().hint("An https origin. Empty uses the public URL in Settings.").value(&txt("coreUrl")),
        mono(F::text("aws.agentImage", "Agent image").half().hint("Empty uses WeManageIt's registry image.").value(&txt("agentImage"))),
        area(F::new("aws.coreCa", "Core CA (PEM)", FK::Multi).hint("For a private or generated certificate on Core.").value(&txt("coreCa"))),
        area(
            F::new("aws.setup", "Setup script", FK::Multi)
                .hint("Runs as root before the agent starts, such as docker login for a private agent image.")
                .value(&txt("setup")),
        ),
    ];
    let (method, path) = if editing { ("PUT", format!("/api/builders/{}", crate::search::encode(&s(b, "id")))) } else { ("POST", "/api/builders".to_string()) };
    let mut f = Form::new("br-form", if editing { "Edit Build Runner" } else { "New Build Runner" }, method, path, fields);
    f.wide = true;
    f.submit = "Save Build Runner".into();
    f.done = "Build Runner saved.".into();
    let mut base = b.clone();
    if let Some(o) = base.as_object_mut() {
        for k in ["servers", "instances"] {
            o.remove(k);
        }
    }
    f.base = base;
    f.adjust = adjust_runner;
    f.shape = |f, b| {
        let groups = f.get("_groups").map(|x| x.value.clone()).unwrap_or_default();
        if let Some(o) = b.as_object_mut() {
            o.remove("_groups");
        }
        if f.get("kind").is_some_and(|x| x.choice() == "aws") {
            b["environmentIds"] = json!([]);
            b["aws"]["securityGroupIds"] = json!(groups.split(|c: char| c == ',' || c.is_whitespace()).filter(|x| !x.is_empty()).collect::<Vec<_>>());
            if b["aws"]["secretAccessKey"].is_null() {
                b["aws"]["secretAccessKey"] = json!("");
            }
        } else if let Some(o) = b.as_object_mut() {
            o.remove("aws");
        }
    };
    f.saved = Some(again);
    adjust_runner(&mut f);
    f
}

/// Shows the pool's fields or the AWS fields, and the Spot ones only
/// with Spot.
fn adjust_runner(f: &mut Form) {
    let aws = f.get("kind").is_some_and(|x| x.choice() == "aws");
    let spot = f.get("aws.spot").is_some_and(|x| x.on);
    for key in ["_pool", "_pool_about", "environmentIds", "slots"] {
        if let Some(x) = f.field(key) {
            x.hidden = aws;
        }
    }
    for key in AWS_KEYS.iter().chain(["aws.coreCa", "aws.setup"].iter()) {
        if let Some(x) = f.field(key) {
            x.hidden = !aws || (!spot && matches!(*key, "aws.spotMaxPrice" | "aws.onDemandFallback"));
        }
    }
}

// ---- Clicks -------------------------------------------------------------------------

pub fn header(app: &crate::App, id: &str) -> bool {
    let Some((_, x)) = page_data(app) else { return false };
    match id {
        "ib-new" => app.open_form(build_form(None, &x)),
        "br-new" => app.open_form(runner_form(None, &x)),
        _ => return false,
    }
    true
}

fn details_form(app: &crate::App, kind: &str, v: &Value, x: &Value) {
    let mut f = crate::stacks::dialogs::resource_details_form(kind, v, details(x, &s(v, "id")));
    f.saved = Some(again);
    app.open_form(f);
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, _row: i32, _item: i32) {
    let Some((all, x)) = page_data(app) else { return };
    if let Some(b) = index(sid, "ib-card-").and_then(|i| all.get(i)) {
        match id {
            "ib-build" => super::vulnerabilities::job(app, format!("/api/builds/{}/run", crate::search::encode(&s(b, "id"))), json!({})),
            "ib-edit" => app.open_form(build_form(Some(b), &x)),
            "ib-delete" => app.open_browser("/#Image%20builds"),
            "cell-button" => details_form(app, "build", b, &x),
            _ => {}
        }
    } else if let Some(b) = index(sid, "br-card-").and_then(|i| all.get(i)) {
        match id {
            "br-check" => {
                let rid = s(b, "id").into_owned();
                CHECKING.with(|c| *c.borrow_mut() = rid.clone());
                super::vulnerabilities::call(app, "POST", format!("/api/builders/{}/check", crate::search::encode(&rid)), None, |app, v| {
                    let rid = CHECKING.with(|c| c.borrow().clone());
                    CHECKS.with(|c| c.borrow_mut().insert(rid, (v["ok"].as_bool() == Some(true), s(v, "message").into_owned())));
                    again(app);
                });
            }
            "br-edit" => app.open_form(runner_form(Some(b), &x)),
            "br-delete" => app.open_browser("/#Build%20runners"),
            "cell-button" => details_form(app, "builder", b, &x),
            _ => {}
        }
    }
}

/// The demo's dialogs: new, edit and details for each page.
pub fn demo_form(slug: &str, id: &str) -> Option<Form> {
    let x = demo_extra(slug);
    let d = demo_data();
    if slug == "runners" {
        let all = d["/builders"].clone();
        return match id {
            "new" => Some(runner_form(None, &x)),
            "edit" => Some(runner_form(Some(&all[0]), &x)),
            "aws" => Some(runner_form(Some(&all[1]), &x)),
            "details" => Some(crate::stacks::dialogs::resource_details_form("builder", &all[0], details(&x, "b1"))),
            _ => None,
        };
    }
    let all = d["/builds"].clone();
    match id {
        "new" => Some(build_form(None, &x)),
        "edit" => Some(build_form(Some(&all[0]), &x)),
        "inline" => Some(build_form(Some(&all[1]), &x)),
        "details" => Some(crate::stacks::dialogs::resource_details_form("build", &all[0], details(&x, "ib1"))),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static BUILDS: Spec = Spec {
    slug: "builds",
    crumb: "Automation › Image Builds",
    title: "Image Builds",
    description: "Build Docker images from Git, a Dockerfile or a folder on a Server, and push them to your registries.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/builds",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Build", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No Builds Yet.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/builds"]]),
    }],
    web: "/#Image%20builds",
    live: "api:/builds",
    hint: "",
};

pub static RUNNERS: Spec = Spec {
    slug: "runners",
    crumb: "Automation › Build Runners",
    title: "Build Runners",
    description: "Run image builds and checkouts on a pool of your Servers, or on temporary AWS instances that are removed afterwards.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/builders",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Runner", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No Build Runners Yet.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/builders"]]),
    }],
    web: "/#Build%20runners",
    live: "api:/builders",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn build_secrets_are_never_shown() {
        let b = json!({"id": "b1", "name": "x", "source": "git", "secretNames": ["npm_token"], "secrets": {"npm_token": "s3cret"}, "tags": []});
        let f = build_form(Some(&b), &Value::Null);
        assert!(!format!("{:?}", f.fields.iter().map(|x| (&x.value, &x.placeholder)).collect::<Vec<_>>()).contains("s3cret"));
        // A kept secret goes back empty, which keeps it.
        assert_eq!(f.body()["secrets"]["npm_token"], "");
    }

    #[test]
    fn a_runner_never_shows_its_secret_key() {
        let b = json!({"id": "r1", "name": "aws", "kind": "aws", "aws": {"region": "eu-central-1", "secretAccessKey": "s3cret", "hasSecret": true}});
        let f = runner_form(Some(&b), &Value::Null);
        let secret = f.get("aws.secretAccessKey").unwrap();
        assert!(secret.value.is_empty());
        assert!(!secret.required);
    }

    #[test]
    fn a_pool_sends_no_aws() {
        let b = json!({"id": "r1", "name": "pool", "kind": "servers", "environmentIds": ["e1"], "slots": 2});
        let f = runner_form(Some(&b), &json!({"environments": [{"id": "e1", "name": "nas-01", "kind": "docker", "endpoint": ""}]}));
        let body = f.body();
        assert!(body.get("aws").is_none());
        assert_eq!(body["environmentIds"], json!(["e1"]));
        assert_eq!(body["slots"], 2);
    }
}
