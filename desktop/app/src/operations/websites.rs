//! Sites (Websites), as the web's page: the sites you are in, with their
//! source, where they run and your role; the chosen one (the sidebar's
//! Website) below with its Connection and its People. Administrators also
//! set where previews are served and turn on Content Extraction. Connect a
//! Website, Edit, adding a person, changing a role and removing one are
//! native, as are the Previews and Content Extraction settings.
//! Disconnect forgets the site for good, so it opens in the browser.

use std::cell::RefCell;
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use super::draft::{self, field, note, Kind as DK};
use super::sitecommon;
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::choose;
use crate::kube::{row, sec, t, Cx};
use crate::TableCell;

pub(crate) const GLOBE: &str = "M2 12a10 10 0 1 0 20 0a10 10 0 1 0-20 0 M12 2a14.5 14.5 0 0 0 0 20a14.5 14.5 0 0 0 0-20 M2 12h20";
const TRASH: &str = "M3 6h18 M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6 M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2";
const USER_PLUS: &str = "M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2 M9 3a4 4 0 1 0 0 8a4 4 0 1 0 0-8z M19 8v6 M22 11h-6";
const ROLES: [(&str, &str); 2] = [("editor", "Editor"), ("publisher", "Publisher")];

#[derive(Default)]
struct Local {
    /// Add a Person: the candidate chosen (0 none) and the role.
    who: usize,
    role: usize,
    /// The Previews and Content Extraction forms as typed, and whether
    /// each was saved since.
    previews: Value,
    ai: Value,
    saved: (bool, bool),
}

thread_local! {
    static LOCAL: RefCell<Local> = RefCell::new(Local::default());
}

fn enc(x: &str) -> String {
    crate::search::encode(x)
}

/// The web's roleLabels.
pub(crate) fn role_label(r: &str) -> &'static str {
    match r {
        "admin" => "Administrator",
        "publisher" => "Publisher",
        _ => "Editor",
    }
}

// ---- Data ------------------------------------------------------------------------------

/// The sites and the chosen one, its members, and what an administrator
/// adds people from, connects a site to and sets.
pub async fn extra(client: &wemanageit::Client) -> Value {
    let get = |p: String| async move { client.call("GET", &p, &[], None).await };
    let error = match sitecommon::load(client).await {
        Ok(_) => String::new(),
        Err(e) => crate::pages::explain(&e),
    };
    let site = sitecommon::site();
    let id = s(&site, "id").into_owned();
    let mut x = json!({
        "sites": sitecommon::sites(),
        "site": site,
        "error": error,
        "users": get("/api/users".into()).await.unwrap_or_else(|_| json!([])),
        "previews": get("/api/websites/preview-settings".into()).await.unwrap_or(Value::Null),
        "ai": get("/api/websites/settings".into()).await.unwrap_or(Value::Null),
        "repositories": get("/api/git/repositories".into()).await.unwrap_or_else(|_| json!([])),
        "environments": get("/api/environments".into()).await.unwrap_or_else(|_| json!([])),
    });
    if !id.is_empty() {
        x["members"] = match get(format!("/api/websites/sites/{}/members", enc(&id))).await {
            Ok(v) => v,
            Err(e) => json!({ "error": crate::pages::explain(&e) }),
        };
    }
    x
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let site = sitecommon::demo_load();
    let id = s(&site, "id").into_owned();
    json!({
        "sites": sitecommon::sites(),
        "site": site,
        "error": "",
        "members": d[format!("/websites/sites/{id}/members").as_str()],
        "users": d["/users"],
        "previews": d["/websites/preview-settings"],
        "ai": d["/websites/settings"],
        "repositories": d["/git/repositories"],
        "environments": d["environments"],
    })
}

/// `sites+s2` and `sites+s3` choose that site; anything else the first.
pub fn demo_view(which: &str) {
    sitecommon::choose_id(match which {
        "s2" | "s3" => which,
        _ => "s1",
    });
    LOCAL.with(|l| *l.borrow_mut() = Local::default());
}

fn page(app: &crate::App) -> Option<Value> {
    page_data(app).map(|(_, x)| x)
}

// ---- The list --------------------------------------------------------------------------

fn site_row(v: &Value, chosen: &str) -> crate::KRow {
    let domains: Vec<String> = arr(&v["domains"]).iter().filter_map(Value::as_str).map(str::to_string).collect();
    let mut name = t(s(v, "name").into_owned()).link().sub(if domains.is_empty() { "No domain".to_string() } else { domains.join(", ") });
    name.lead = GLOBE.into();
    let branch = s(v, "branch");
    let source =
        t(s(v, "repository").into_owned()).mono().sub(format!("{} · {}", if branch.is_empty() { "repository branch" } else { &branch }, s(v, "contentDir")));
    let runs = if s(v, "environment").is_empty() {
        t("Not set").tone(23)
    } else {
        let c = s(v, "container");
        t(s(v, "environment").into_owned()).sub(if c.is_empty() { "Container not set".to_string() } else { c.into_owned() })
    };
    let mut r = row(vec![name, source, runs, t(role_label(&s(v, "role"))).tone(14)]);
    if s(v, "id") == chosen {
        r.kind = 40;
    }
    r
}

// ---- The chosen site -------------------------------------------------------------------

fn fact(label: &str, value: impl Into<String>, mono: bool) -> crate::KRow {
    let mut v = t(value.into());
    v.mono = mono;
    let mut r = row(vec![t(label), v]);
    r.kind = 2;
    r
}

fn or_not_set(x: &str) -> String {
    if x.is_empty() {
        "Not set".into()
    } else {
        x.to_string()
    }
}

fn connection_sec(v: &Value, is_admin: bool) -> crate::KSec {
    let dirs: Vec<String> = arr(&v["assetDirs"]).iter().filter_map(Value::as_str).map(str::to_string).collect();
    let first = arr(&v["domains"]).first().and_then(Value::as_str).map(str::to_string).unwrap_or_default();
    let check = if !s(v, "checkUrl").is_empty() {
        s(v, "checkUrl").into_owned()
    } else if !first.is_empty() {
        format!("https://{first}/")
    } else {
        "Not checked over HTTP".into()
    };
    let branch = s(v, "branch");
    let image = s(v, "image");
    let mut k = sec("si-connection", 24, "Connection");
    k.rows = super::model(vec![
        fact("Repository", s(v, "repository").into_owned(), true),
        fact("Branch", if branch.is_empty() { "The repository's branch".to_string() } else { branch.into_owned() }, false),
        fact("Content", s(v, "contentDir").into_owned(), true),
        fact("Assets", if dirs.is_empty() { "None".to_string() } else { dirs.join(", ") }, true),
        fact("Server", or_not_set(&s(v, "environment")), false),
        fact("Container", or_not_set(&s(v, "container")), true),
        fact("Image", if image.is_empty() { "Not set".to_string() } else { format!("{image}:<commit>") }, true),
        fact("Check", check, true),
    ]);
    if is_admin {
        let mut off = crate::kube::act("si-disconnect", "Disconnect", false);
        off.danger = true;
        k.actions = super::model(vec![crate::kube::act("si-edit", "Edit", false), off]);
    }
    k
}

/// People who may add or be added: not disabled, not in the site yet.
fn candidates(x: &Value) -> Vec<Value> {
    let members = arr(&x["members"]);
    arr(&x["users"]).into_iter().filter(|p| s(p, "status") != "disabled" && !members.iter().any(|m| s(m, "userId") == s(p, "id"))).collect()
}

/// People: who works on the site and in which role, with Add a Person
/// for administrators (the web's Members).
fn people_sec(x: &Value, is_admin: bool) -> crate::KSec {
    let roles = "Editors change content and assets and request review. Publishers also approve and publish. Administrators can do everything on every site.";
    let members = arr(&x["members"]);
    let rows: Vec<crate::KRow> = members
        .iter()
        .map(|m| {
            let name = s(m, "username").into_owned();
            let role = s(m, "role");
            if is_admin {
                let mut pick = t(role_label(&role));
                pick.tone = 10;
                pick.options = crate::kube::strings(&ROLES.map(|r| r.1.to_string()));
                let mut bin = t("");
                bin.icons = super::model(vec![crate::KIcon { d: TRASH.into(), label: format!("Remove {name}").into(), off: false }]);
                row(vec![t(name), pick, bin])
            } else {
                row(vec![t(name), t(role_label(&role))])
            }
        })
        .collect();
    let (cols, widths): (&[&str], &[f32]) = if is_admin { (&["Person", "Role", ""], &[0.36, 0.5, 0.14]) } else { (&["Person", "Role"], &[0.5, 0.5]) };
    let mut k = crate::kube::table(sec("si-members", 0, "People"), cols, widths, rows);
    k.boxed = true;
    k.note = if members.is_empty() {
        format!(
            "{roles}

Only administrators can open this site."
        )
    } else {
        roles.to_string()
    }
    .into();
    if x["members"]["error"].is_string() {
        k.error = s(&x["members"], "error").into_owned().into();
    }
    if is_admin {
        let (who, role) = LOCAL.with(|l| (l.borrow().who, l.borrow().role));
        let mut people = vec!["Choose Someone".to_string()];
        people.extend(candidates(x).iter().map(|p| s(p, "username").into_owned()));
        k.bar = super::model(vec![choose("Add a Person", &people, who.min(people.len() - 1), ""), choose("Role", &ROLES.map(|r| r.1.to_string()), role, "")]);
        let mut add = crate::kube::act("si-add", "Add", false);
        add.lead = USER_PLUS.into();
        add.off = who == 0;
        k.bar_acts = super::model(vec![add]);
        k.bar_after = true;
        // Add on a line of its own under the two choices, as the web's.
        k.cols = 2;
    }
    k
}

fn preview_fields() -> Vec<draft::Field> {
    vec![
        note("Each preview gets its own address, such as p-….preview.example.com, apart from WeManageIt's, so a site's scripts can never act as someone signed in here. Point a wildcard DNS record for the domain, and a certificate that covers it, at WeManageIt. Leave the domain empty to turn previews off."),
        field("/domain", "Preview Domain", DK::Text).placeholder("preview.example.com").mono(),
        field("/minutes", "Minutes a Preview Runs", DK::Number).hint("From 10 to 1440, counted from when it is ready."),
    ]
}

fn ai_fields(has_key: bool) -> Vec<draft::Field> {
    let mut on = field("/enabled", "Turn On Content Extraction", DK::Check);
    on.half = false;
    let mut f = vec![
        note("Administrators can ask Claude to propose content files for a site from its Onboarding Report. The site's source is sent to the Claude API; images, dependencies and build output are not."),
        on,
        field("/model", "Model", DK::Text),
        field("/baseUrl", "API Address", DK::Text),
        field("/apiKey", "Claude API Key", DK::Secret).placeholder(if has_key { "Saved · leave empty to keep" } else { "" }),
    ];
    if has_key {
        let mut clear = field("/clearKey", "Remove the Saved Key", DK::Check);
        clear.half = false;
        f.push(clear);
    }
    f
}

/// The forms as typed, or as Core has them before any typing.
fn drafts(x: &Value) -> (Value, Value, (bool, bool)) {
    LOCAL.with(|l| {
        let mut l = l.borrow_mut();
        if l.previews.is_null() && x["previews"].is_object() {
            l.previews = x["previews"].clone();
        }
        if l.ai.is_null() && x["ai"].is_object() {
            let mut a = x["ai"].clone();
            a["apiKey"] = json!("");
            l.ai = a;
        }
        (l.previews.clone(), l.ai.clone(), l.saved)
    })
}

fn settings_secs(x: &Value) -> Vec<crate::KSec> {
    let (pv, ai, saved) = drafts(x);
    let mut out = vec![];
    if pv.is_object() {
        let (rows, widths, _) = draft::rows_per(&preview_fields(), &pv, 2);
        let mut k = sec("si-previews", 7, "Previews");
        k.rows = super::model(rows);
        k.widths = super::model(widths);
        if saved.0 {
            k.meta = "Saved".into();
        }
        k.buttons = super::model(vec![crate::kube::act("si-save-previews", "Save", true)]);
        k.foot = true;
        out.push(k);
    }
    if ai.is_object() {
        let has_key = x["ai"]["hasKey"].as_bool() == Some(true);
        let (rows, widths, _) = draft::rows_per(&ai_fields(has_key), &ai, 2);
        let mut k = sec("si-ai", 7, "Content Extraction");
        k.rows = super::model(rows);
        k.widths = super::model(widths);
        if saved.1 {
            k.meta = "Saved".into();
        }
        k.buttons = super::model(vec![crate::kube::act("si-save-ai", "Save", true)]);
        k.foot = true;
        out.push(k);
    }
    out
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{notice, one};
    let (_, x) = data(p);
    let is_admin = super::is_admin(st);
    sitecommon::picker(st);
    // The web shows no trail over the Websites pages.
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(WEBSITES.title.into());
    let mut bands = vec![];
    let error = s(&x, "error");
    if !error.is_empty() {
        bands.push(one(notice(&error, 3)));
    }
    let sites = arr(&x["sites"]);
    let site = &x["site"];
    let chosen = s(site, "id").into_owned();
    if sites.is_empty() {
        let mut e = sec("si-empty", 14, "No Websites Yet");
        e.note = if is_admin {
            "Connect a site from its Git repository. Editors then change its content in forms, preview it and publish reviewed changes."
        } else {
            "An administrator adds you to a site when there is one for you to work on."
        }
        .into();
        bands.push(one(e));
    } else {
        let rows = sites.iter().map(|v| site_row(v, &chosen)).collect();
        let k = crate::kube::table(sec("si-list", 0, ""), &["Site", "Source", "Runs On", "Your Role"], &[0.465, 0.2, 0.137, 0.198], rows);
        bands.push(one(k));
    }
    if site.is_object() {
        bands.push(crate::kube::two_own(connection_sec(site, is_admin), people_sec(&x, is_admin), 0.5));
    }
    if is_admin {
        bands.extend(settings_secs(&x).into_iter().map(one));
    }
    let head = if is_admin {
        vec![crate::ActionItem { id: "si-new".into(), label: "Connect a Website".into(), primary: true, needs_row: false, danger: false }]
    } else {
        vec![]
    };
    crate::panels::show(st, "sites", WEBSITES.description, head, bands);
}

// ---- Clicks ----------------------------------------------------------------------------

fn put_members(app: &crate::App, site: &Value, members: Vec<(String, String)>) {
    let body = json!({ "members": members.iter().map(|(u, r)| json!({ "userId": u, "role": r })).collect::<Vec<_>>() });
    super::vulnerabilities::call(app, "PUT", format!("/api/websites/sites/{}/members", enc(&s(site, "id"))), Some(body), |app, _| again(app));
}

fn members_of(x: &Value) -> Vec<(String, String)> {
    arr(&x["members"]).iter().map(|m| (s(m, "userId").into_owned(), s(m, "role").into_owned())).collect()
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "si-new" {
        return false;
    }
    if let Some(x) = page(app) {
        app.open_form(site_form(None, &x));
    }
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, item: i32) {
    let Some(x) = page(app) else { return };
    let site = x["site"].clone();
    let r = row.max(0) as usize;
    match (sid, id) {
        (_, "si-new") => app.open_form(site_form(None, &x)),
        ("si-list", "link") => {
            if let Some(v) = arr(&x["sites"]).get(r) {
                sitecommon::choose_id(&s(v, "id"));
                LOCAL.with(|l| l.borrow_mut().who = 0);
                again(app);
            }
        }
        (_, "si-edit") if site.is_object() => app.open_form(site_form(Some(&site), &x)),
        // Disconnecting forgets the site, its members and drafts for good.
        (_, "si-disconnect") => app.open_browser("/#Sites"),
        ("si-members", "cell-choice") if site.is_object() => {
            let Some((_, role)) = ROLES.get((item % 100).max(0) as usize) else { return };
            let mut m = members_of(&x);
            let Some(one) = m.get_mut(r) else { return };
            if one.1 == *role {
                return;
            }
            one.1 = role.to_string();
            put_members(app, &site, m);
        }
        ("si-members", "cell-icon") if site.is_object() => {
            let mut m = members_of(&x);
            if r < m.len() {
                m.remove(r);
                put_members(app, &site, m);
            }
        }
        (_, "si-add") if site.is_object() => {
            let (who, role) = LOCAL.with(|l| (l.borrow().who, l.borrow().role));
            let Some(p) = who.checked_sub(1).and_then(|i| candidates(&x).get(i).cloned()) else { return };
            let mut m = members_of(&x);
            m.push((s(&p, "id").into_owned(), ROLES[role.min(1)].0.to_string()));
            LOCAL.with(|l| {
                let mut l = l.borrow_mut();
                l.who = 0;
                l.role = 0;
            });
            put_members(app, &site, m);
        }
        ("si-ai", "toggle") => {
            let has_key = x["ai"]["hasKey"].as_bool() == Some(true);
            LOCAL.with(|l| {
                let mut l = l.borrow_mut();
                if draft::ticked(&ai_fields(has_key), &mut l.ai, r) {
                    l.saved.1 = false;
                }
            });
            app.render();
        }
        (_, "si-save-previews") => {
            let pv = LOCAL.with(|l| l.borrow().previews.clone());
            match draft::body(&preview_fields(), &pv) {
                Ok(body) => super::vulnerabilities::call(app, "PUT", "/api/websites/preview-settings".into(), Some(body), |app, v| {
                    LOCAL.with(|l| {
                        let mut l = l.borrow_mut();
                        l.previews = v.clone();
                        l.saved.0 = true;
                    });
                    app.render();
                }),
                Err(e) => app.summary(e),
            }
        }
        (_, "si-save-ai") => {
            let mut body = LOCAL.with(|l| l.borrow().ai.clone());
            if s(&body, "apiKey").is_empty() {
                if let Some(o) = body.as_object_mut() {
                    o.remove("apiKey");
                }
            }
            super::vulnerabilities::call(app, "PUT", "/api/websites/settings".into(), Some(body), |app, v| {
                LOCAL.with(|l| {
                    let mut l = l.borrow_mut();
                    let mut a = v.clone();
                    a["apiKey"] = json!("");
                    l.ai = a;
                    l.saved.1 = true;
                });
                // Read again: whether a key is kept may have changed.
                again(app);
            });
        }
        _ => {}
    }
}

pub fn pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    let i = i.max(0) as usize;
    match (sid, id) {
        ("si-members", "row-0") => LOCAL.with(|l| l.borrow_mut().who = i),
        ("si-members", "row-1") => LOCAL.with(|l| l.borrow_mut().role = i.min(1)),
        _ => return,
    }
    app.render();
}

pub fn edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    let r = row.max(0) as usize;
    let Some(x) = page(app) else { return };
    LOCAL.with(|l| {
        let mut l = l.borrow_mut();
        match sid {
            "si-previews" if draft::typed(&preview_fields(), &mut l.previews, r, text) => l.saved.0 = false,
            "si-ai" if draft::typed(&ai_fields(x["ai"]["hasKey"].as_bool() == Some(true)), &mut l.ai, r, text) => l.saved.1 = false,
            _ => {}
        }
    });
}

// ---- Connect a Website and Edit Connection ---------------------------------------------

fn field_of<'a>(f: &'a Form, label: &str) -> Option<&'a F> {
    f.fields.iter().find(|x| x.label == label)
}

fn val(f: &Form, label: &str) -> String {
    field_of(f, label).map(|x| x.value.clone()).unwrap_or_default()
}

fn chosen(f: &Form, label: &str) -> String {
    field_of(f, label).map(|x| x.choice().to_string()).unwrap_or_default()
}

fn heading(label: &str) -> F {
    let mut h = F::new("", label, FK::Note);
    h.item = 2;
    h
}

/// The web's lines: split on new lines and commas, trimmed, no empties.
fn lines(x: &str) -> Vec<String> {
    x.split(['\n', ',']).map(str::trim).filter(|l| !l.is_empty()).map(str::to_string).collect()
}

fn environments(x: &Value) -> Vec<(String, String)> {
    arr(&x["environments"]).iter().filter(|e| s(e, "kind") != "kubernetes").map(|e| (s(e, "id").into_owned(), s(e, "name").into_owned())).collect()
}

/// Connect a Website, or Edit Connection: the web's SiteForm.
fn site_form(v: Option<&Value>, x: &Value) -> Form {
    let g = |k: &str| v.map(|v| s(v, k).into_owned()).unwrap_or_default();
    let list = |k: &str, or: &str| match v {
        Some(v) => arr(&v[k]).iter().filter_map(Value::as_str).collect::<Vec<_>>().join("\n"),
        None => or.to_string(),
    };
    let repos: Vec<(String, String)> = arr(&x["repositories"]).iter().map(|r| (s(r, "id").into_owned(), s(r, "name").into_owned())).collect();
    let envs = environments(x);
    let mut servers = vec![(String::new(), "Not set".to_string())];
    servers.extend(envs.iter().cloned());
    let mut preview = vec![(String::new(), "Same as the site's Server".to_string())];
    preview.extend(envs.iter().cloned());
    let mut fields = vec![];
    // Paths, images and addresses in monospace, as the web's input.mono.
    let mono = |mut f: F| {
        f.mono = true;
        f
    };
    if v.is_none() {
        let mut n = F::new("", "", FK::Note);
        n.item = 15;
        n.hint =
            "Connecting reads the site's repository. Nothing in the repository or the running site changes until someone publishes a reviewed change.".into();
        fields.push(n);
    }
    fields.push(F::text("", "Name").value(&g("name")).half().placeholder("Example Site"));
    let mut domains = F::new("", "Domains", FK::Multi).value(&list("domains", "")).half().hint("One per line, such as example.com.");
    domains.rows = 2;
    fields.push(domains);
    fields.push(heading("Source"));
    let mut repo = F::new("", "Git Repository", FK::Select(repos.clone())).half();
    let at = if g("repositoryId").is_empty() { repos.first().map(|r| r.0.clone()).unwrap_or_default() } else { g("repositoryId") };
    repo.choose(&at);
    fields.push(repo);
    fields.push(F::text("", "Branch").value(&g("branch")).half());
    fields.push(mono(
        F::text("", "Content Directory")
            .value(&if v.is_some() { g("contentDir") } else { "src/content".into() })
            .half()
            .hint("Where the site keeps its content files."),
    ));
    let mut assets = F::new("", "Asset Directories", FK::Multi).value(&list("assetDirs", "public")).half().hint("One per line, such as public.");
    assets.rows = 2;
    assets.mono = true;
    fields.push(assets);
    fields.push(heading("Where It Runs"));
    let mut server = F::new("", "Server", FK::Select(servers)).half().hint("Optional until you publish. The environment running the site.");
    server.choose(&g("environmentId"));
    fields.push(server);
    fields.push(
        F::text("", "Container or Compose Service")
            .value(&g("container"))
            .half()
            .placeholder("public_website")
            .hint("The container that serves the site. For a Compose service, its container, such as site-web-1; the project must be saved under Stacks."),
    );
    fields.push(mono(
        F::text("", "Image Repository")
            .value(&g("image"))
            .half()
            .placeholder("registry.example.com/team/site")
            .hint("The image CI pushes, without a tag. Releases deploy the tag of the published commit."),
    ));
    fields.push(mono(
        F::text("", "Check Address")
            .value(&g("checkUrl"))
            .half()
            .hint("Fetched after each release starts; it must answer below 400 or the release goes back. Empty uses the first domain over HTTPS."),
    ));
    fields.push(heading("Previews"));
    let mut ps = F::new("", "Preview Server", FK::Select(preview))
        .half()
        .hint("Previews are built and run here, with the agent started with -builds. Empty uses the site's Server.");
    ps.choose(&g("previewEnvironmentId"));
    fields.push(ps);
    let dockerfile = if v.is_some() { g("previewDockerfile") } else { "Dockerfile".into() };
    fields.push(mono(
        F::text("", "Dockerfile")
            .value(&dockerfile)
            .half()
            .placeholder("Dockerfile")
            .hint("Its path in the repository. The build gets no secrets or production settings."),
    ));
    let port = v.and_then(|v| v["previewPort"].as_i64()).unwrap_or(80);
    let mut pf = F::new("", "Port", FK::Number).value(&port.to_string()).half().hint("The port the built image serves the site on.");
    pf.ends_row = true;
    fields.push(pf);
    let (method, path) = match v {
        Some(v) => ("PUT", format!("/api/websites/sites/{}", enc(&s(v, "id")))),
        None => ("POST", "/api/websites/sites".to_string()),
    };
    let mut f = Form::new("si-site", if v.is_some() { "Edit Connection" } else { "Connect a Website" }, method, path, fields);
    f.wide = true;
    f.submit = if v.is_some() { "Save Connection" } else { "Connect Website" }.into();
    f.record = v.cloned().unwrap_or(Value::Null);
    f.data = json!({ "repositories": x["repositories"] });
    f.adjust = adjust;
    // Name and Content Directory are needed, as the web's required boxes,
    // without the stars the web does not show.
    f.ready = |f| {
        f.data["repositories"].as_array().is_some_and(|r| !r.is_empty())
            && f.fields.iter().filter(|x| x.label == "Name" || x.label == "Content Directory").all(|x| !x.value.trim().is_empty())
    };
    f.shape = shape;
    f.done = if v.is_some() { "Connection saved." } else { "Website connected." }.into();
    // The web chooses the site it just saved.
    f.answer = Some(|a| {
        let id = s(a, "id");
        if !id.is_empty() {
            sitecommon::choose_id(&id);
        }
        Ok(String::new())
    });
    f.saved = Some(again);
    adjust(&mut f);
    f
}

fn adjust(f: &mut Form) {
    let repo = chosen(f, "Git Repository");
    let branch =
        arr(&f.data["repositories"]).iter().find(|r| s(r, "id") == repo).map(|r| s(r, "branch").into_owned()).filter(|b| !b.is_empty()).unwrap_or_default();
    let has_repos = f.data["repositories"].as_array().is_some_and(|r| !r.is_empty());
    let server = !chosen(f, "Server").is_empty();
    let first = lines(&val(f, "Domains")).into_iter().next();
    for x in f.fields.iter_mut() {
        match x.label.as_str() {
            "Git Repository" => {
                x.hint = if has_repos {
                    "A repository saved in Integrations › Git repositories."
                } else {
                    "Add the site's repository in Integrations › Git repositories first."
                }
                .into();
            }
            "Branch" => {
                x.hint = format!("Published changes are committed here. Empty uses {}.", if branch.is_empty() { "the repository's branch" } else { &branch });
                x.placeholder = if branch.is_empty() { "main".into() } else { branch.clone() };
            }
            "Container or Compose Service" | "Image Repository" => x.disabled = !server,
            "Check Address" => {
                x.placeholder = first.as_ref().map_or("https://example.com/health".to_string(), |d| format!("https://{d}/"));
            }
            _ => {}
        }
    }
}

fn shape(f: &Form, body: &mut Value) {
    let server = chosen(f, "Server");
    let on = !server.is_empty();
    *body = json!({
        "name": val(f, "Name"),
        "domains": lines(&val(f, "Domains")),
        "repositoryId": chosen(f, "Git Repository"),
        "branch": val(f, "Branch"),
        "contentDir": val(f, "Content Directory"),
        "assetDirs": lines(&val(f, "Asset Directories")),
        "environmentId": server,
        "container": if on { val(f, "Container or Compose Service") } else { String::new() },
        "image": if on { val(f, "Image Repository") } else { String::new() },
        "checkUrl": val(f, "Check Address"),
        "previewEnvironmentId": chosen(f, "Preview Server"),
        "previewDockerfile": val(f, "Dockerfile"),
        "previewPort": val(f, "Port").trim().parse::<i64>().ok().filter(|p| *p > 0).unwrap_or(80),
        "version": f.record["version"].as_i64().unwrap_or(0),
    });
}

pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    match id {
        "new" => Some(site_form(None, &x)),
        "edit" => x["site"].is_object().then(|| site_form(Some(&x["site"]), &x)),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static WEBSITES: Spec = Spec {
    slug: "sites",
    crumb: "Websites › Sites",
    title: "Sites",
    description: "Websites you run with WeManageIt. Git keeps the source; the container runs the image built from it.",
    tab_names: &[],
    // The tab's list goes unused: the page reads its own (extra).
    tabs: &[Tab {
        path: "/api/websites/sites",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Site", 160.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No sites.",
        body: None,
        chart: None,
        demo: || json!([[]]),
    }],
    web: "/#Sites",
    live: "",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn site_form_as_the_web() {
        let x = json!({
            "repositories": [{"id": "g3", "name": "family-blog", "branch": "main"}],
            "environments": [{"id": "e1", "name": "nas-01", "kind": "docker"}, {"id": "k1", "name": "talos", "kind": "kubernetes"}],
        });
        assert_eq!(environments(&x).len(), 1);
        let mut f = site_form(None, &x);
        assert_eq!(chosen(&f, "Git Repository"), "g3");
        assert!(field_of(&f, "Image Repository").is_some_and(|x| x.disabled));
        assert!(field_of(&f, "Branch").is_some_and(|x| x.hint.ends_with("Empty uses main.")));
        for x in f.fields.iter_mut() {
            match x.label.as_str() {
                "Name" => x.value = "Blog".into(),
                "Domains" => x.value = "blog.example.com, www.blog.example.com\n".into(),
                "Container or Compose Service" => x.value = "blog".into(),
                _ => {}
            }
        }
        let mut body = json!({});
        shape(&f, &mut body);
        assert_eq!(body["domains"], json!(["blog.example.com", "www.blog.example.com"]));
        assert_eq!(body["container"], "");
        assert_eq!(body["contentDir"], "src/content");
        assert_eq!(body["assetDirs"], json!(["public"]));
        assert_eq!(body["previewPort"], 80);
        assert_eq!(role_label("publisher"), "Publisher");
    }

    #[test]
    fn candidates_leave_out_members_and_disabled() {
        let x = json!({
            "members": [{"userId": "u2", "role": "editor"}],
            "users": [{"id": "u1", "username": "kyle"}, {"id": "u2", "username": "kim"}, {"id": "u5", "username": "sam", "status": "disabled"}],
        });
        let c = candidates(&x);
        assert_eq!(c.len(), 1);
        assert_eq!(s(&c[0], "username"), "kyle");
    }
}
