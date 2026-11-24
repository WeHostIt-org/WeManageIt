//! Checkouts (Automation, administrators), as the web's page: a card for
//! each repository kept on a Server or a Build Runner, with its details,
//! commit, last pull and scripts, and Pull (or Clone), Run…, Edit, Remove
//! From Server and Delete. New Checkout, Edit, Run… and Edit Details are
//! dialogs in the app; Remove From Server and Delete remove files or the
//! checkout for good, so they open the page in the browser. Core sends a
//! checkout's variables decrypted: they are never shown, only their names,
//! and an edit that leaves them empty sends them back unchanged.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::{row, sec, t, two, Cx};
use crate::TableCell;

/// Lucide's folder-git-2, the web's card icon.
pub(crate) const FOLDER_GIT: &str = "M18 19a5 5 0 0 1-5-5v8 M9 20H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H20a2 2 0 0 1 2 2v5 M11 12a2 2 0 1 0 4 0a2 2 0 1 0-4 0 M18 19a2 2 0 1 0 4 0a2 2 0 1 0-4 0";
/// Lucide's pencil, before Edit Details.
pub(crate) const PENCIL: &str =
    "M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z M15 5l4 4";

thread_local! {
    /// The variables of the checkout being edited, sent back unchanged when
    /// the Variables box is left empty (they are never shown).
    static ENV: RefCell<Value> = const { RefCell::new(Value::Null) };
}

pub(crate) fn short(commit: &str, n: usize) -> String {
    commit.chars().take(n).collect()
}

/// The checkouts, and the other answers the page reads.
pub(crate) fn data(p: &super::catalog::Page) -> (Vec<Value>, Value) {
    let all = p.items.first().and_then(Value::as_array).cloned().unwrap_or_default();
    (all, p.chart.clone().unwrap_or(Value::Null))
}

pub(crate) fn page_data(app: &crate::App) -> Option<(Vec<Value>, Value)> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(data(p)) } else { None }).flatten()
}

pub(crate) fn arr(v: &Value) -> Vec<Value> {
    v.as_array().cloned().unwrap_or_default()
}

/// Servers a checkout can be kept on: enrolled, not revoked, not a cluster.
fn servers(x: &Value) -> Vec<Value> {
    arr(&x["agents"]).into_iter().filter(|a| s(a, "kind") != "kubernetes" && a["revoked"].as_bool() != Some(true)).collect()
}

/// The resource's details (description, tags, links), when it has them.
pub(crate) fn details<'a>(x: &'a Value, id: &str) -> Option<&'a Value> {
    x["details"]["items"].as_array().and_then(|a| a.iter().find(|r| s(r, "id") == id))
}

pub async fn extra(client: &wemanageit::Client) -> Value {
    let get = |p: &'static str, q: &'static [(&'static str, &'static str)]| async move { client.call("GET", p, q, None).await.unwrap_or(Value::Null) };
    json!({
        "repositories": get("/api/git/repositories", &[]).await,
        "agents": get("/api/agents", &[]).await,
        "builders": get("/api/builders", &[]).await,
        "details": get("/api/resources", &[("kind", "checkout"), ("limit", "500"), ("offset", "0")]).await,
    })
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let agents: Value = serde_json::from_str(include_str!("../servers-demo.json")).unwrap_or_default();
    json!({
        "repositories": d["/git/repositories"],
        "agents": agents["agents"],
        "builders": d["/builders"],
        "details": d["/resources?kind=checkout&limit=500&offset=0"],
    })
}

pub(crate) fn demo_data() -> Value {
    let raw: Value = serde_json::from_str(include_str!("../automation-demo.json")).unwrap_or_default();
    crate::templates::ago(raw, super::now())
}

// ---- The page -----------------------------------------------------------------------

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let (all, x) = data(p);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(CHECKOUTS.title.into());
    let ready = !arr(&x["repositories"]).is_empty() && (!servers(&x).is_empty() || !arr(&x["builders"]).is_empty());
    let mut bands = vec![];
    if all.is_empty() {
        let mut k = sec("co-empty", 14, "Nothing checked out yet");
        k.note = if ready {
            "Choose a Git repository and a Server. Core fetches each commit with the repository's credentials and sends it to the Server, so the Server needs neither Git nor the credentials."
        } else {
            "Add a Git repository and enroll a Server first. Start the Server's agent with -checkouts to let it hold checkouts and run their scripts."
        }
        .into();
        bands.push(crate::kube::one(k));
    }
    let cards: Vec<crate::KSec> = all.iter().enumerate().map(|(i, c)| card(i, c, &x)).collect();
    for pair in cards.chunks(2) {
        let b = pair.get(1).cloned().unwrap_or_else(|| sec("", 11, ""));
        bands.push(two(pair[0].clone(), b, 0.5));
    }
    let head = vec![crate::ActionItem { id: "co-new".into(), label: "New Checkout".into(), primary: true, needs_row: false, danger: false }];
    crate::panels::show(st, "checkouts", CHECKOUTS.description, head, bands);
    if !ready {
        st.set_list_header_off("co-new".into());
    }
}

/// One checkout's card, as the web's git-card.
fn card(i: usize, c: &Value, x: &Value) -> crate::KSec {
    let builder = !s(c, "builderId").is_empty();
    let commit = s(c, "lastCommit");
    let mut k = sec(&format!("co-card-{i}"), 24, "");
    let mut name = t(s(c, "name").into_owned());
    let place = if builder { format!("Build Runner {}", s(c, "builderName")) } else { s(c, "server").into_owned() };
    name.sub = format!("{} → {}", s(c, "repository"), place).into();
    name.lead = FOLDER_GIT.into();
    let badge = match (builder, commit.is_empty()) {
        (true, true) => "Not run".to_string(),
        (true, false) => format!("Last run {}", short(&commit, 7)),
        (false, true) => "Not pulled".to_string(),
        (false, false) => "Checked out".to_string(),
    };
    let mut rows = vec![row(vec![name, t(badge).tone(if commit.is_empty() { 4 } else { 1 })])];
    if let Some(d) = details(x, &s(c, "id")) {
        let tags: Vec<String> = arr(&d["tags"]).iter().filter_map(Value::as_str).map(String::from).collect();
        let empty = s(d, "description").is_empty() && tags.is_empty() && arr(&d["links"]).is_empty();
        let mut cells = vec![t(s(d, "description").into_owned())];
        cells.extend(tags.into_iter().map(t));
        let mut edit = t("");
        edit.button = if empty { "Add Details" } else { "Edit Details" }.into();
        edit.lead = PENCIL.into();
        cells.push(edit);
        let mut r = row(cells);
        r.kind = 1;
        rows.push(r);
    }
    let synced = s(c, "syncedAt");
    let scripts: Vec<&str> = [("onClone", "on clone"), ("onPull", "on pull"), ("command", "saved command")]
        .iter()
        .filter(|(key, _)| !s(c, key).is_empty())
        .map(|(_, w)| *w)
        .collect();
    for (label, value, mono) in [
        ("Commit", if commit.is_empty() { "—".to_string() } else { short(&commit, 12) }, true),
        ("Pulled", if synced.is_empty() { "—".to_string() } else { super::vulnerabilities::date(&synced) }, false),
        ("Scripts", if scripts.is_empty() { "None".to_string() } else { scripts.join(" · ") }, false),
    ] {
        let mut v = t(value);
        v.mono = mono;
        let mut r = row(vec![t(label), v]);
        r.kind = 2;
        rows.push(r);
    }
    k.rows = super::model(rows);
    let pull = if builder || commit.is_empty() { "Clone" } else { "Pull" };
    let mut buttons = vec![crate::kube::act("co-pull", pull, true), crate::kube::act("co-run", "Run…", false), crate::kube::act("co-edit", "Edit", false)];
    if !builder {
        buttons.push(crate::kube::act("co-remove", "Remove From Server", false));
    }
    buttons.push(crate::kube::act("co-delete", "Delete", false));
    k.buttons = super::model(buttons);
    k
}

// ---- Dialogs ------------------------------------------------------------------------

/// "NAME=value" lines as the variables, or what is wrong with a line.
pub(crate) fn variables(text: &str) -> Result<serde_json::Map<String, Value>, String> {
    let mut env = serde_json::Map::new();
    for line in text.lines().filter(|l| !l.trim().is_empty()) {
        match line.find('=') {
            Some(at) if at >= 1 => {
                env.insert(line[..at].trim().to_string(), json!(line[at + 1..]));
            }
            _ => return Err(format!("Write variables as NAME=value: {line}")),
        }
    }
    Ok(env)
}

fn name_ok(v: &str) -> bool {
    let b = v.as_bytes();
    !b.is_empty()
        && b.len() <= 63
        && (b[0].is_ascii_lowercase() || b[0].is_ascii_digit())
        && b.iter().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || *c == b'_' || *c == b'-')
}

/// New Checkout, or Edit Checkout for `c`.
pub fn checkout_form(c: Option<&Value>, x: &Value) -> Form {
    let blank = json!({});
    let c = c.unwrap_or(&blank);
    let editing = !s(c, "id").is_empty();
    let repos: Vec<(String, String)> = arr(&x["repositories"])
        .iter()
        .map(|r| {
            let at = if s(r, "commit").is_empty() { s(r, "branch").into_owned() } else { format!("pinned {}", short(&s(r, "commit"), 12)) };
            (s(r, "id").into_owned(), format!("{} · {}", s(r, "name"), at))
        })
        .collect();
    let mut runs: Vec<(String, String)> = servers(x).iter().map(|e| (s(e, "id").into_owned(), s(e, "name").into_owned())).collect();
    runs.extend(
        arr(&x["builders"]).iter().map(|b| {
            (format!("builder:{}", s(b, "id")), format!("{} · {}", s(b, "name"), if s(b, "kind") == "aws" { "AWS instances" } else { "Server pool" }))
        }),
    );
    let builder = !s(c, "builderId").is_empty();
    let mut repo = F::new("repositoryId", "Git repository", FK::Select(repos)).half();
    repo.choose(&s(c, "repositoryId"));
    let mut on = F::new("_runs", "Runs on", FK::Select(runs)).half().hint(if builder {
        "Each pull or run takes a Server from the Build Runner, clones afresh and removes the directory afterwards."
    } else {
        "A Server running the agent with -checkouts enabled, or a Build Runner."
    });
    on.choose(&if builder { format!("builder:{}", s(c, "builderId")) } else { s(c, "environmentId").into_owned() });
    let area = |key: &'static str, label: &str, hint: &str, value: &str, placeholder: &str, rows: u32| {
        let mut f = F::new(key, label, FK::Multi).hint(hint).value(value).placeholder(placeholder);
        f.mono = true;
        f.rows = rows;
        f
    };
    // The variables' names only: their values are secrets.
    let names: Vec<String> = c["env"].as_object().map(|o| o.keys().map(|k| format!("{k}=••••••")).collect()).unwrap_or_default();
    ENV.with(|e| *e.borrow_mut() = c["env"].clone());
    let mut vars = area(
        "_vars",
        "Variables",
        "NAME=value, one per line. Stored encrypted; scripts also get WMI_CHECKOUT, WMI_COMMIT and WMI_REPOSITORY.",
        "",
        &names.join("\n"),
        3,
    );
    vars = vars.valid(|v| variables(v).is_ok(), "Write variables as NAME=value, one per line.");
    let fields = vec![
        F::text("name", "Name")
            .required()
            .half()
            .hint("Lowercase letters, digits, - and _. Also the directory name on the Server.")
            .value(&s(c, "name"))
            .valid(name_ok, "Use lowercase letters, digits, - and _ (up to 63)."),
        repo,
        on,
        area("onClone", "On-clone script", "Runs with sh in the checkout after the first pull.", &s(c, "onClone"), "./scripts/install.sh", 3),
        area("onPull", "On-pull script", "Runs after every later pull. Files you build are kept.", &s(c, "onPull"), "make build", 3),
        area(
            "command",
            "Saved command",
            "Run on demand and by Procedures, such as a build or a maintenance script.",
            &s(c, "command"),
            "./scripts/backup.sh --verify",
            2,
        ),
        vars,
    ];
    let (method, path) =
        if editing { ("PUT", format!("/api/checkouts/{}", crate::search::encode(&s(c, "id")))) } else { ("POST", "/api/checkouts".to_string()) };
    let mut f = Form::new("co-form", if editing { "Edit Checkout" } else { "New Checkout" }, method, path, fields);
    f.wide = true;
    f.submit = "Save Checkout".into();
    f.done = "Checkout saved.".into();
    if editing {
        let mut base = c.clone();
        if let Some(o) = base.as_object_mut() {
            o.remove("env");
        }
        f.base = base;
    }
    f.shape = |f, b| {
        let runs = f.fields.iter().find(|x| x.key == "_runs").map(|x| x.choice().to_string()).unwrap_or_default();
        let text = f.fields.iter().find(|x| x.key == "_vars").map(|x| x.value.clone()).unwrap_or_default();
        if let Some(o) = b.as_object_mut() {
            o.remove("_runs");
            o.remove("_vars");
        }
        match runs.strip_prefix("builder:") {
            Some(id) => {
                b["builderId"] = json!(id);
                b["environmentId"] = json!("");
            }
            None => {
                b["environmentId"] = json!(runs);
                b["builderId"] = json!("");
            }
        }
        b["env"] = if text.trim().is_empty() {
            ENV.with(|e| e.borrow().clone()).as_object().map(|o| Value::Object(o.clone())).unwrap_or(json!({}))
        } else {
            Value::Object(variables(&text).unwrap_or_default())
        };
    };
    f.saved = Some(again);
    f
}

/// Run in {name}: a command run with sh in the checkout.
pub fn run_form(c: &Value) -> Form {
    let hint = if s(c, "builderId").is_empty() {
        format!("Runs with sh in the checkout on {}, as the agent's user.", s(c, "server"))
    } else {
        format!("Clones afresh on a Server from Build Runner {}, then runs with sh in the checkout.", s(c, "builderName"))
    };
    let mut cmd = F::new("command", "Command", FK::Multi).required().hint(&hint).value(&s(c, "command"));
    cmd.mono = true;
    cmd.rows = 4;
    let path = format!("/api/checkouts/{}/run", crate::search::encode(&s(c, "id")));
    let mut f = Form::new("co-run", &format!("Run in {}", s(c, "name")), "POST", path.clone(), vec![cmd]);
    f.submit = "Run Command".into();
    f.base = json!({ "_path": path });
    f.local = Some(|app, mut body| {
        let path = s(&body, "_path").into_owned();
        if let Some(o) = body.as_object_mut() {
            o.remove("_path");
        }
        app.close_form();
        super::vulnerabilities::job(app, path, body);
    });
    f
}

// ---- Clicks -------------------------------------------------------------------------

pub(crate) fn again(app: &crate::App) {
    app.ops_tab(0);
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "co-new" {
        return false;
    }
    if let Some((_, x)) = page_data(app) {
        app.open_form(checkout_form(None, &x));
    }
    true
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, _row: i32, _item: i32) {
    let Some((all, x)) = page_data(app) else { return };
    let Some(c) = sid.strip_prefix("co-card-").and_then(|i| i.parse::<usize>().ok()).and_then(|i| all.get(i)) else { return };
    let path = |what: &str| format!("/api/checkouts/{}/{what}", crate::search::encode(&s(c, "id")));
    match id {
        "co-pull" => super::vulnerabilities::job(app, path("pull"), json!({})),
        "co-run" => app.open_form(run_form(c)),
        "co-edit" => app.open_form(checkout_form(Some(c), &x)),
        // Removing a checkout's files or the checkout itself is for good.
        "co-remove" | "co-delete" => app.open_browser("/#Checkouts"),
        "cell-button" => {
            let mut f = crate::stacks::dialogs::resource_details_form("checkout", c, details(&x, &s(c, "id")));
            f.saved = Some(again);
            app.open_form(f);
        }
        _ => {}
    }
}

/// The demo's dialogs: new, edit, run and details.
pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    let all = demo_data()["/checkouts"].clone();
    let first = &all[0];
    match id {
        "new" => Some(checkout_form(None, &x)),
        "edit" => Some(checkout_form(Some(first), &x)),
        "run" => Some(run_form(first)),
        "details" => Some(crate::stacks::dialogs::resource_details_form("checkout", first, details(&x, "co1"))),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static CHECKOUTS: Spec = Spec {
    slug: "checkouts",
    crumb: "Automation › Checkouts",
    title: "Checkouts",
    description: "Keep a repository's scripts and tools on a Server, run them after every pull and whenever you need them.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/checkouts",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("Checkout", 240.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "Nothing checked out yet.",
        body: None,
        chart: None,
        demo: || serde_json::json!([demo_data()["/checkouts"]]),
    }],
    web: "/#Checkouts",
    live: "api:/checkouts",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn variables_read_as_name_value_lines() {
        let env = variables("A=1\n\nB=x=y\n").unwrap();
        assert_eq!(env["A"], "1");
        assert_eq!(env["B"], "x=y");
        assert!(variables("=nope").is_err());
        assert!(variables("nothing").is_err());
    }

    #[test]
    fn names_are_directory_names() {
        assert!(name_ok("ops-scripts"));
        assert!(name_ok("a_1"));
        assert!(!name_ok("Ops"));
        assert!(!name_ok("-x"));
    }

    #[test]
    fn a_card_never_shows_variables() {
        let c = json!({"id": "c1", "name": "x", "repository": "r", "server": "nas-01", "env": {"KEY": "s3cret"}, "lastCommit": ""});
        use slint::Model;
        let k = card(0, &c, &Value::Null);
        let words: String = k.rows.iter().flat_map(|r| r.cells.iter().map(|c| format!("{} {}", c.text, c.sub)).collect::<Vec<_>>()).collect();
        assert!(!words.contains("s3cret"));
        let f = checkout_form(Some(&c), &Value::Null);
        assert!(!format!("{:?}", f.fields.iter().map(|x| (&x.value, &x.placeholder)).collect::<Vec<_>>()).contains("s3cret"));
    }
}
