//! Identity & Access (Security & Access) as the web's page: the tabs from
//! Users to Who Can Access. Users has the accounts waiting for approval,
//! the accounts with Show and Find, and Offboard for those ticked; an
//! account opens its page (why it has its access, its account, linked
//! sign-ins, workspaces, sessions, credentials and history).

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s, Items, Side, Spec, Tab};
use crate::forms::{Field as F, Form, Kind};
use crate::TableCell;

pub const TABS: [&str; 13] = [
    "Users",
    "Providers",
    "Groups & Permissions",
    "Service Accounts",
    "Provisioning",
    "Role Mappings",
    "Invitations",
    "Access Reviews",
    "Lifecycle",
    "Elevation",
    "Sessions",
    "Security Policy",
    "Who Can Access",
];

const SHOW: [(&str, &str); 5] =
    [("current", "Active and pending"), ("all", "All accounts"), ("suspended", "Suspended"), ("disabled", "Disabled and offboarded"), ("deleted", "Deleted")];

const ROLES: [&str; 3] = ["viewer", "operator", "admin"];

#[derive(Clone, Default)]
pub(crate) struct State {
    pub tab: i32,
    show: usize,
    find: String,
    selected: Vec<String>,
    /// The account open, by id.
    open: String,
    /// The role chosen on an account's page, before Change Role.
    role: String,
    /// The sign-in settings as edited, before Save (Null: as read).
    draft: Value,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
}

pub(crate) fn state() -> State {
    STATE.with(|x| x.borrow().clone())
}

pub fn reset() {
    STATE.with(|x| *x.borrow_mut() = State::default());
    super::idprovider::reset();
    super::idaccess::reset();
}

/// The demo opens an account (`identity~<id>`).
pub fn demo_open(id: &str) {
    STATE.with(|x| x.borrow_mut().open = id.to_string());
}

fn user_path(id: &str, tail: &str) -> String {
    format!("{}{tail}", wemanageit::path("/api/authentication/users/{id}", &[("id", id)]))
}

// ---- Words, as the web's ------------------------------------------------------------

/// The web's statusTone, as a cell tone.
fn status_tone(status: &str) -> i32 {
    match status {
        "active" => 1,
        "pending" | "suspended" => 2,
        "disabled" | "deleted" => 4,
        _ => 9,
    }
}

fn status_words(u: &Value) -> String {
    if s(u, "status") == "disabled" && !s(u, "offboarded").is_empty() {
        "offboarded".into()
    } else {
        s(u, "status").into_owned()
    }
}

fn article(word: &str) -> &'static str {
    if word.chars().next().is_some_and(|c| "aeiouAEIOU".contains(c)) {
        "an"
    } else {
        "a"
    }
}

/// Where a role comes from, in words.
fn source(src: &str, providers: &[Value], group: &str) -> String {
    if src == "manual" {
        return "Set by an administrator".into();
    }
    if src.starts_with("group:") {
        return format!("From the group {}", if group.is_empty() { "(removed)" } else { group });
    }
    if src == "default" {
        return "Default for new accounts".into();
    }
    if let Some(id) = src.strip_prefix("provider:") {
        let name = providers.iter().find(|p| s(p, "id") == id).map(|p| s(p, "name").into_owned());
        return format!("Role mappings of {}", name.unwrap_or_else(|| "a removed provider".into()));
    }
    src.into()
}

/// A user agent as its browser and platform.
pub fn browser(agent: &str) -> String {
    let name = if agent.contains("Edg/") {
        "Edge"
    } else if agent.contains("Firefox/") {
        "Firefox"
    } else if agent.contains("Chrome/") {
        "Chrome"
    } else if agent.contains("Safari/") {
        "Safari"
    } else if agent.is_empty() {
        "Unknown browser"
    } else {
        "Browser"
    };
    let os = if agent.contains("Windows") {
        "Windows"
    } else if agent.contains("Mac OS") {
        "macOS"
    } else if agent.contains("Android") {
        "Android"
    } else if agent.contains("iPhone") || agent.contains("iPad") {
        "iOS"
    } else if agent.contains("Linux") {
        "Linux"
    } else {
        ""
    };
    if os.is_empty() {
        name.into()
    } else {
        format!("{name} on {os}")
    }
}

fn assurance(a: &str) -> String {
    match a {
        "single" => "one factor".into(),
        "mfa" => "second factor".into(),
        "phishing-resistant" => "passkey".into(),
        x => x.into(),
    }
}

fn shown_users(users: &[Value], f: &State) -> Vec<Value> {
    let q = f.find.trim().to_lowercase();
    users
        .iter()
        .filter(|u| q.is_empty() || format!("{} {}", s(u, "username"), s(u, "email")).to_lowercase().contains(&q))
        .filter(|u| match SHOW[f.show.min(4)].0 {
            "current" => matches!(s(u, "status").as_ref(), "active" | "pending"),
            "all" => true,
            x => s(u, "status") == x,
        })
        .cloned()
        .collect()
}

// ---- Data ---------------------------------------------------------------------------

fn users(p: &super::catalog::Page) -> Vec<Value> {
    p.items.first().and_then(Value::as_array).cloned().unwrap_or_default()
}

/// What the open tab, or the open account, needs beyond the accounts.
pub async fn extra(client: &wemanageit::Client, admin: bool, tab: i32) -> Value {
    let st = state();
    let get = |p: String| async move { client.call("GET", &p, &[], None).await.unwrap_or(Value::Null) };
    let mut out = json!({
        "admin": admin,
        "providers": get("/api/authentication/providers".into()).await,
    });
    if super::idprovider::is_open() {
        super::idprovider::extra(client, tab, &mut out).await;
        return out;
    }
    if !st.open.is_empty() {
        out["access"] = client.call("GET", &user_path(&st.open, "/access"), &[], None).await.unwrap_or_else(|e| json!({ "error": crate::pages::explain(&e) }));
        if admin {
            out["effective"] = get(wemanageit::path("/api/iam/users/{id}/effective", &[("id", &st.open)])).await;
        }
        return out;
    }
    if tab == 1 {
        out["settings"] = get("/api/authentication/settings".into()).await;
    }
    if tab == 2 {
        super::idaccess::extra(client, &mut out).await;
    }
    if tab == 3 {
        super::idservices::extra(client, &mut out).await;
    }
    if tab == 4 {
        super::idscim::extra(client, &mut out).await;
    }
    if tab == 5 {
        super::idmappings::extra(client, &mut out).await;
    }
    if tab == 6 {
        super::idinvites::extra(client, &mut out).await;
    }
    if tab == 7 {
        super::idreviews::extra(client, &mut out).await;
    }
    if tab == 8 {
        super::idlifecycle::extra(client, &mut out).await;
    }
    if tab == 9 || tab == 10 {
        super::idelevation::extra(client, tab, &mut out).await;
    }
    if tab == 11 {
        super::idpolicy::extra(client, &mut out).await;
    }
    if tab == 12 {
        super::idinspect::extra(client, &mut out).await;
    }
    out
}

fn data(app: &crate::App) -> Option<(Vec<Value>, Value)> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some((users(p), p.chart.clone().unwrap_or(Value::Null))) } else { None }).flatten()
}

fn reload(app: &crate::App) {
    app.ops_tab(state().tab);
}

// ---- Drawing ------------------------------------------------------------------------

fn muted(id: &str, title: &str, words: &str) -> crate::KSec {
    use crate::kube::{row, sec, t};
    let mut k = sec(id, 2, title);
    let mut r = row(vec![t(words)]);
    r.kind = 36;
    k.rows = super::model(vec![r]);
    k
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    let extra = p.chart.clone().unwrap_or(Value::Null);
    if super::idprovider::is_open() {
        return super::idprovider::draw(st, p, &extra);
    }
    if !state().open.is_empty() {
        return draw_user(st, p, &extra);
    }
    let tab = p.tab.clamp(0, TABS.len() as i32 - 1);
    STATE.with(|x| x.borrow_mut().tab = tab);
    st.set_list_crumbs(slint::ModelRc::default());
    let providers = list(&extra, "providers");
    let warnings: usize = providers.iter().map(|x| list(x, "warnings").len()).sum();
    // Providers carries the warnings in a count chip, as the web's.
    let counts: Vec<String> = TABS.iter().map(|x| if *x == "Providers" && warnings > 0 { warnings.to_string() } else { String::new() }).collect();
    st.set_list_tabs(crate::kube::strings(&TABS.map(String::from)));
    st.set_list_tab_counts(crate::kube::strings(&counts));
    st.set_list_tab(tab);
    st.set_list_title(IDENTITY.title.into());
    let bands = match tab {
        0 => users_tab(p),
        1 => providers_tab(&extra),
        2 => super::idaccess::bands(&extra, &users(p)),
        3 => super::idservices::bands(&extra),
        4 => super::idscim::bands(&extra),
        5 => super::idmappings::bands(&extra),
        6 => super::idinvites::bands(&extra),
        7 => super::idreviews::bands(&extra),
        8 => super::idlifecycle::bands(&extra),
        9 => super::idelevation::elevation_bands(&extra),
        10 => super::idelevation::session_bands(&extra),
        11 => super::idpolicy::bands(&extra),
        12 => super::idinspect::bands(&extra),
        _ => {
            let mut k = crate::kube::sec("id-later", 14, TABS[tab as usize]);
            k.note = "This tab opens in the browser for now.".into();
            k.buttons = super::model(vec![crate::kube::act("id-browser", "Open in Browser", false)]);
            vec![crate::kube::one(k)]
        }
    };
    crate::panels::show(st, "identity", IDENTITY.description, vec![], bands);
}

fn users_tab(p: &super::catalog::Page) -> Vec<crate::KBand> {
    use crate::kube::tabs::{choose, input};
    use crate::kube::{act, one, row, t, table, Cx};
    let now = super::now();
    let all = users(p);
    let f = state();
    let mut bands = vec![];
    let pending: Vec<&Value> = all.iter().filter(|u| s(u, "status") == "pending").collect();
    if !pending.is_empty() {
        let rows = pending
            .iter()
            .map(|u| {
                // The name in bold, its role and address after it on the line.
                let mut who = t(s(u, "username").into_owned());
                who.tone = 18;
                who.sub2 = if s(u, "email").is_empty() { s(u, "role").into_owned() } else { format!("{} · {}", s(u, "role"), s(u, "email")) }.into();
                let mut b = t("");
                b.button = "Approve".into();
                b.button2 = "Decline".into();
                b.plain2 = true;
                row(vec![who, b])
            })
            .collect();
        let mut k = table(crate::kube::sec("id-pending", 0, "Waiting for Approval"), &[], &[0.76, 0.24], rows);
        k.meta = pending.len().to_string().into();
        k.footer = "New accounts start as viewers. Declining disables the account; it can be approved later from its page.".into();
        bands.push(one(k));
    }
    let shown = shown_users(&all, &f);
    let mut k = if all.is_empty() {
        muted("id-users", "Users", "Loading…")
    } else if shown.is_empty() {
        muted("id-users", "Users", "No accounts match.")
    } else {
        let rows = shown
            .iter()
            .map(|u| {
                let status = s(u, "status");
                let mut check = t(format!("Select {}", s(u, "username"))).tone(if status == "deleted" { 0 } else { 19 });
                if status == "deleted" {
                    check.text = "".into();
                }
                check.on = f.selected.contains(&s(u, "id").into_owned());
                let mut who = t(s(u, "username").into_owned()).link();
                let mut tags = vec![];
                if u["emergency"].as_bool() == Some(true) {
                    tags.push("Emergency");
                }
                match s(u, "kind").as_ref() {
                    "guest" => tags.push("Guest"),
                    "share" => tags.push("Share User"),
                    "service" => tags.push("Service account"),
                    _ => {}
                }
                let mut under = vec![];
                if !tags.is_empty() {
                    under.push(tags.join(" · "));
                }
                if !s(u, "email").is_empty() {
                    under.push(s(u, "email").into_owned());
                }
                who.sub = under.join("\n").into();
                let mut role = t(s(u, "role").into_owned());
                if u["mfa"].as_bool() != Some(true) && status == "active" {
                    role.sub = "No second factor".into();
                }
                let mut st = t(status_words(u)).tone(status_tone(&status));
                let mut lines = vec![];
                if !s(u, "statusReason").is_empty() {
                    lines.push(s(u, "statusReason").into_owned());
                }
                if !s(u, "expiresAt").is_empty() && status == "active" {
                    lines.push(format!("Expires {}", crate::infra::ago(&s(u, "expiresAt"), now)));
                }
                st.sub = lines.join("\n").into();
                let seen = s(u, "lastSeen");
                row(vec![
                    check,
                    who,
                    role,
                    st,
                    t(if seen.is_empty() { "Never".into() } else { crate::infra::ago(&seen, now) }),
                    t(if s(u, "owner").is_empty() { "—".into() } else { s(u, "owner").into_owned() }),
                ])
            })
            .collect();
        table(crate::kube::sec("id-users", 0, "Users"), &["", "User", "Role", "Status", "Last active", "Owner"], &[0.08, 0.26, 0.13, 0.17, 0.2, 0.16], rows)
    };
    if !all.is_empty() {
        k.meta = format!("{} of {} accounts", shown.len(), all.len()).into();
    }
    let n = f.selected.len();
    let mut off = act("id-offboard", &if n > 0 { format!("Offboard {n}") } else { "Offboard".into() }, false);
    off.off = n == 0;
    k.actions = super::model(vec![off]);
    k.bar = super::model(vec![choose("Show", &SHOW.map(|x| x.1.to_string()), f.show, ""), input("Find", &f.find, "Username or email", "")]);
    bands.push(one(k));
    bands
}

fn draw_user(st: &crate::AppState, _p: &super::catalog::Page, extra: &Value) {
    use crate::kube::{one, row, sec, t, table, two, Cx};
    let now = super::now();
    let a = &extra["access"];
    let providers = list(extra, "providers");
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_tab_counts(slint::ModelRc::default());
    st.set_list_crumbs(crate::kube::strings(&[
        "Security & Access".into(),
        "Identity & Access".into(),
        if a.is_object() { s(a, "username").into_owned() } else { "User".into() },
    ]));
    if !a.is_object() || a.get("error").is_some() {
        st.set_list_title("User".into());
        let mut k = sec("id-error", 14, "User");
        k.note = if a.is_object() { s(a, "error").into_owned().into() } else { "Loading…".into() };
        crate::panels::show(st, "identity", "", vec![], vec![one(k)]);
        return;
    }
    let admin = s(a, "scope") == "admin";
    let status = s(a, "status").into_owned();
    st.set_list_title(s(a, "username").into_owned().into());
    let mut bands = vec![];
    // Why This Access, with the role for administrators.
    let mut why = sec("id-why", 2, "Why This Access");
    // The lines unruled, then the role under them.
    let lines: Vec<String> = list(a, "explanation").iter().map(|x| format!("• {}", x.as_str().unwrap_or(""))).collect();
    why.rows = super::model(vec![row(vec![t(lines.join("\n"))])]);
    why.bar_after = true;
    if admin {
        let chosen = {
            let r = state().role;
            if r.is_empty() {
                s(a, "role").into_owned()
            } else {
                r
            }
        };
        why.bar = super::model(vec![crate::kube::tabs::choose(
            "Role",
            &ROLES.map(String::from),
            ROLES.iter().position(|x| *x == chosen).unwrap_or(0),
            "Setting it by hand makes it manual: role mappings never lower it.",
        )]);
        let mut b = crate::kube::act("id-role", "Change Role", false);
        b.off = chosen == s(a, "role");
        why.bar_acts = super::model(vec![b]);
    }
    bands.push(one(why));
    // Groups, Permissions and Rights (administrators).
    let e = &extra["effective"];
    if admin && e.is_object() {
        let mut k = sec("id-privileges", 7, "Groups, Permissions and Rights");
        k.meta = format!("Permission mode: {}", s(&e["settings"], "mode")).into();
        let mut rows = vec![];
        let mut sw = row(vec![t("Super administrator (makes administrators and changes other administrators)")]);
        sw.kind = 5;
        sw.on = e["superAdmin"].as_bool() == Some(true);
        sw.off = s(e, "role") != "admin";
        rows.push(sw);
        let mut dv = row(vec![t("DevOps (instance settings, audit and service logs read-only; workers)")]);
        dv.kind = 5;
        dv.on = e["devops"].as_bool() == Some(true);
        rows.push(dv);
        let heading = |w: &str| {
            let mut r = row(vec![t(w)]);
            r.kind = 4;
            r
        };
        let line = |w: String| {
            let mut r = row(vec![t(w)]);
            r.kind = 6;
            r
        };
        rows.push(heading("Groups"));
        for g in list(e, "groups") {
            let role = if s(g, "role").is_empty() { String::new() } else { format!(" ({})", s(g, "role")) };
            rows.push(line(format!("{}{role} — {}", s(g, "name"), s(g, "via"))));
        }
        rows.push(heading("Permissions"));
        if list(e, "grants").is_empty() {
            rows.push(line("None beyond the role.".into()));
        }
        for g in list(e, "grants") {
            let until = if s(g, "expiresAt").is_empty() {
                String::new()
            } else {
                format!(", until {}", super::oncall::stamp(super::secs(&s(g, "expiresAt")).unwrap_or(0)))
            };
            rows.push(line(format!("{} — {}{until}", grant_words(g), s(g, "source"))));
        }
        rows.push(heading("Rights"));
        if list(e, "rights").is_empty() {
            rows.push(line("None.".into()));
        }
        for r in list(e, "rights") {
            let sources: Vec<&str> = list(r, "sources").iter().filter_map(Value::as_str).collect();
            rows.push(line(format!("{} — {}", s(r, "label"), sources.join(", "))));
        }
        k.rows = super::model(rows);
        bands.push(one(k));
    }
    // Account.
    let mut acct = sec("id-account", 1, "Account");
    let mut state_cell = t("State").sub(status_words(a));
    state_cell.tone = status_tone(&status);
    let mut facts = vec![
        row(vec![state_cell]),
        row(vec![t("Email").sub(if s(a, "email").is_empty() { "Not set".into() } else { s(a, "email").into_owned() })]),
        row(vec![t("Created").sub(crate::infra::ago(&s(a, "createdAt"), now))]),
        row(vec![t("Last active").sub(if s(a, "lastSeen").is_empty() { "Never".into() } else { crate::infra::ago(&s(a, "lastSeen"), now) })]),
        row(vec![t("Expires").sub(if s(a, "expiresAt").is_empty() { "Never".into() } else { crate::infra::ago(&s(a, "expiresAt"), now) })]),
    ];
    if !s(a, "statusReason").is_empty() {
        facts[0].cells = super::model(vec![t("State").sub(format!("{} · {}", status_words(a), s(a, "statusReason")))]);
    }
    let emergency = a["emergency"].as_bool() == Some(true);
    if admin && s(a, "role") == "admin" && status == "active" {
        facts.push(row(vec![t("Emergency access").sub(if emergency { "Yes: provider enforcement never blocks it" } else { "No" })]));
    } else if emergency {
        facts.push(row(vec![t("Emergency access").sub("Yes")]));
    }
    facts.push(row(vec![t("Owner").sub(if s(a, "owner").is_empty() { "Nobody".into() } else { s(a, "owner").into_owned() })]));
    let mut facts = per_line(facts, 6);
    for r in list(a, "reviews") {
        let words = if s(r, "decision").is_empty() {
            "not decided yet".to_string()
        } else {
            let mut w = format!("{} by {}", s(r, "decision"), s(r, "decidedBy"));
            if !s(r, "note").is_empty() {
                w += &format!(" · {}", s(r, "note"));
            }
            if !s(r, "appliedAt").is_empty() {
                w += " · applied";
            }
            w
        };
        facts.push(row(vec![t(s(r, "review").into_owned()).sub(words)]));
    }
    if !admin {
        facts.push(row(vec![t("").sub("You are this account's owner: you can see its access and review it, and an administrator makes changes.")]));
    }
    acct.rows = super::model(facts);
    acct.widths = super::model(vec![175.0]);
    if admin && status != "deleted" {
        let mut acts = vec![];
        if status == "active" {
            acts.push(crate::kube::act("id-suspend", "Suspend", false));
            acts.push(crate::kube::act("id-disable", "Disable", false));
        } else {
            acts.push(crate::kube::act("id-activate", if status == "pending" { "Approve" } else { "Reactivate" }, false));
        }
        acts.push(crate::kube::act("id-owner", "Change Owner", false));
        if s(a, "role") == "admin" && status == "active" {
            acts.push(crate::kube::act("id-emergency", if emergency { "End Emergency Access" } else { "Make Emergency Account" }, false));
        }
        acct.actions = super::model(acts);
    }
    bands.push(one(acct));
    // Linked Sign-Ins beside Automation Workspaces.
    let ids = list(a, "identities");
    let mut linked = sec("id-linked", 1, "Linked Sign-Ins");
    linked.meta = ids.len().to_string().into();
    if ids.is_empty() {
        linked = muted("id-linked", "Linked Sign-Ins", "Local account only: no provider identity is linked.");
        linked.meta = "0".into();
    } else {
        let mut rows = vec![];
        for i in ids {
            let matched: Vec<&str> = list(i, "matched").iter().filter_map(Value::as_str).collect();
            let groups: Vec<&str> = list(i, "groups").iter().filter_map(Value::as_str).collect();
            rows.push(row(vec![t("Provider").sub(format!("{} ({})", s(i, "provider"), s(i, "kind")))]));
            rows.push(row(vec![t("Last sign-in").sub(if s(i, "lastLogin").is_empty() {
                "Not recorded".into()
            } else {
                crate::infra::ago(&s(i, "lastLogin"), now)
            })]));
            rows.push(row(vec![t("Groups reported").sub(if s(i, "groupsAt").is_empty() {
                "Not read yet".into()
            } else {
                crate::infra::ago(&s(i, "groupsAt"), now)
            })]));
            rows.push(row(vec![t("Mapped").sub(if matched.is_empty() { "No rule matches".into() } else { matched.join("; ") })]));
            if !s(i, "subject").is_empty() {
                rows.push(row(vec![t("Subject").sub(s(i, "subject").into_owned())]));
            }
            if !groups.is_empty() {
                let mut c = t("Groups").sub(groups.join(", "));
                c.submono = true;
                rows.push(row(vec![c]));
            }
        }
        linked.rows = super::model(per_line(rows, 2));
        linked.widths = super::model(vec![250.0]);
    }
    // Automation Workspaces only where the edition runs them.
    if crate::nav::serves_module("workspaces") {
        let ws = list(a, "workspaces");
        let mut wk = if ws.is_empty() {
            muted("id-workspaces", "Automation Workspaces", "No workspace memberships.")
        } else {
            let mut k = sec("id-workspaces", 2, "Automation Workspaces");
            k.rows = super::model(ws.iter().map(|w| row(vec![t(format!("{} {}", s(w, "name"), s(w, "role"))).sub(s(w, "via").into_owned())])).collect());
            k
        };
        wk.meta = ws.len().to_string().into();
        bands.push(two(linked, wk, 0.5));
    } else {
        bands.push(one(linked));
    }
    // Sessions.
    let sessions = list(a, "sessions");
    let mut sk = sessions_table("id-sessions", sessions, false, now);
    sk.meta = format!("{} signed in", sessions.len()).into();
    if !sessions.is_empty() && admin {
        sk.actions = super::model(vec![crate::kube::act("id-signout", "Sign Out Everywhere", false)]);
    }
    bands.push(one(sk));
    // Credentials beside What the Role Cannot Do.
    let keys = list(a, "apiKeys");
    let mut cred = sec("id-credentials", 1, "Credentials");
    let mut rows = vec![
        row(vec![t("Authenticator app").sub(if a["totp"].as_bool() == Some(true) { "Enrolled" } else { "Not enrolled" })]),
        row(vec![t("Passkeys").sub(n(a, "passkeys").to_string())]),
        row(vec![t("Active API keys").sub(keys.len().to_string())]),
    ];
    for k in keys {
        rows.push(row(vec![t(s(k, "name").into_owned()).sub(format!("{} · expires {}", s(k, "role"), crate::infra::ago(&s(k, "expiresAt"), now)))]));
    }
    cred.rows = super::model(rows);
    cred.widths = super::model(vec![300.0]);
    let denied = list(a, "denied");
    let mut cannot = if denied.is_empty() {
        muted("id-denied", "What the Role Cannot Do", "Every API operation is allowed.")
    } else {
        let mut k = sec("id-denied", 2, "What the Role Cannot Do");
        let mut rows = vec![{
            let mut r = row(vec![t(format!("{} operations need a higher role", denied.len()))]);
            r.kind = 36;
            r
        }];
        rows.extend(
            denied.iter().take(200).map(|o| row(vec![t(s(o, "title").into_owned()).sub(format!("{} {} · {}", s(o, "method"), s(o, "path"), s(o, "access")))])),
        );
        k.rows = super::model(rows);
        k
    };
    cannot.meta = format!("{} operations allowed, {} not", n(a, "allowed"), denied.len()).into();
    bands.push(two(cred, cannot, 0.5));
    // History.
    let history = list(a, "history");
    let mut hk = if history.is_empty() {
        muted("id-history", "History", "Nothing recorded yet.")
    } else {
        let rows = history
            .iter()
            .map(|h| {
                row(vec![
                    t(crate::infra::ago(&s(h, "at"), now)),
                    t(s(h, "action").into_owned()).mono(),
                    t(s(h, "actor").into_owned()),
                    t(s(h, "outcome").into_owned()),
                ])
            })
            .collect();
        table(sec("id-history", 0, "History"), &["When", "Event", "By", "Outcome"], &[0.2, 0.36, 0.2, 0.24], rows)
    };
    hk.meta = format!("{} recent events", history.len()).into();
    bands.push(one(hk));
    // Release Linked Sign-In for accounts that allow it.
    if admin {
        for (ix, i) in ids.iter().enumerate().filter(|(_, i)| i["releasable"].as_bool() == Some(true)) {
            let mut k = sec(&format!("id-release-{ix}"), 14, &format!("Release the {} Sign-In", s(i, "provider")));
            k.note = format!(
                "This account is {}, so its {} sign-in can be released and linked to the account the person uses now.",
                status_words(a).to_lowercase(),
                s(i, "provider")
            )
            .into();
            k.buttons = super::model(vec![crate::kube::act("id-release", "Release Linked Sign-In", false)]);
            bands.push(one(k));
        }
    }
    crate::panels::show(st, "identity", "", vec![], bands);
    let mut meta = vec![crate::MetaPart { text: s(a, "role").into_owned().into(), tone: -1 }];
    meta.push(crate::MetaPart {
        text: status_words(a).into(),
        tone: match status_tone(&status) {
            1 => 3,
            2 => 1,
            4 => 4,
            _ => 5,
        },
    });
    meta.push(crate::MetaPart { text: format!("· {}", source(&s(a, "roleSource"), providers, &s(a, "roleSourceName"))).into(), tone: -1 });
    st.set_list_meta(super::model(meta));
}

/// Facts side by side, n to a line, as the web's Facts grid.
pub(super) fn per_line(rows: Vec<crate::KRow>, n: usize) -> Vec<crate::KRow> {
    use slint::Model;
    let cells: Vec<crate::KCell> = rows.iter().filter_map(|r| r.cells.row_data(0)).collect();
    cells.chunks(n.max(1)).map(|c| crate::kube::row(c.to_vec())).collect()
}

/// The web's SessionList: browser, signed in, last active, address.
pub fn sessions_table(id: &str, sessions: &[Value], revoke: bool, now: i64) -> crate::KSec {
    use crate::kube::{row, sec, t, table, Cx};
    if sessions.is_empty() {
        return muted(id, "Sessions", "No sessions.");
    }
    let rows = sessions
        .iter()
        .map(|x| {
            let mut b = t(browser(&s(x, "userAgent")));
            if x["current"].as_bool() == Some(true) {
                b.sub = "This browser".into();
            }
            let mut how = if s(x, "method").is_empty() { "Unknown".to_string() } else { s(x, "method").into_owned() };
            if !s(x, "assurance").is_empty() {
                how += &format!(" · {}", assurance(&s(x, "assurance")));
            }
            let mut cells = vec![
                b,
                t(crate::infra::ago(&s(x, "createdAt"), now)).sub(how),
                t(crate::infra::ago(&s(x, "lastSeen"), now)),
                t(if s(x, "address").is_empty() { "Unknown".into() } else { s(x, "address").into_owned() }),
            ];
            if revoke {
                let mut c = t("");
                if x["current"].as_bool() != Some(true) {
                    c.button = "Sign Out".into();
                }
                cells.push(c);
            }
            row(cells)
        })
        .collect();
    if revoke {
        table(sec(id, 0, "Sessions"), &["Browser", "Signed in", "Last active", "Address", ""], &[0.26, 0.26, 0.18, 0.16, 0.14], rows)
    } else {
        table(sec(id, 0, "Sessions"), &["Browser", "Signed in", "Last active", "Address"], &[0.3, 0.3, 0.2, 0.2], rows)
    }
}

/// The web's grantWords, without the catalog's kind names.
fn grant_words(g: &Value) -> String {
    let kind = s(g, "kind").to_lowercase();
    let target = s(g, "target");
    let target = if target == "*" {
        format!("all {kind}")
    } else if let Some(re) = target.strip_prefix("re:") {
        format!("{kind} matching {re}")
    } else if !s(g, "targetName").is_empty() {
        s(g, "targetName").into_owned()
    } else {
        target.into_owned()
    };
    let specific: Vec<&str> = list(g, "specific").iter().filter_map(Value::as_str).collect();
    let extra = if specific.is_empty() { String::new() } else { format!(" + {}", specific.join(", ")) };
    format!("{} on {target}{extra}", s(g, "level"))
}

// ---- Providers ----------------------------------------------------------------------

const SIGNUP_MODES: [(&str, &str, &str); 4] = [
    ("sso", "Through identity providers only", "Each provider decides whether it allows self-signup."),
    ("direct", "Direct sign-up only", "The sign-in page offers a form to create an account with a password."),
    ("both", "Both", "The form, and providers that allow self-signup."),
    ("none", "Invitations only", "Nobody can create an account without an invitation."),
];

pub(super) fn kind_name(kind: &str) -> String {
    match kind {
        "oidc" => "OIDC".into(),
        "google" => "Google".into(),
        "github" => "GitHub".into(),
        "ldap" => "LDAP".into(),
        "ad" => "Active Directory".into(),
        "saml" => "SAML".into(),
        x => x.into(),
    }
}

fn is_directory(kind: &str) -> bool {
    kind == "ldap" || kind == "ad"
}

/// How a provider admits people it does not know.
pub(super) fn provisioning_words(p: &Value) -> String {
    let policy = &p["policy"];
    if is_directory(&s(p, "kind")) {
        return if p["directory"]["provision"].as_bool() == Some(true) { "Directory provisioning" } else { "Linked accounts only" }.into();
    }
    if policy["guests"].as_bool() == Some(true) {
        return "Guests".into();
    }
    if p["signup"].is_object() {
        return if p["signup"]["open"].as_bool() == Some(true) {
            "Self-signup"
        } else if s(policy, "provisioning") == "off" {
            "Existing accounts only"
        } else {
            "Invitation only"
        }
        .into();
    }
    match s(policy, "provisioning").as_ref() {
        "off" => "Existing accounts only",
        "invite" => "Invitation only",
        "jit" => "On first sign-in",
        _ => "Follows direct sign-up",
    }
    .into()
}

/// A provider's health in one status: (words, cell tone).
pub(super) fn provider_state(p: &Value) -> (&'static str, i32) {
    let h = &p["health"];
    if p["enabled"].as_bool() != Some(true) {
        return ("Disabled", 4);
    }
    let fail = super::secs(&s(h, "lastFailure"));
    let ok = super::secs(&s(h, "lastSuccess"));
    if fail.is_some() && (ok.is_none() || fail > ok) {
        return ("Failing", 3);
    }
    if !s(p, "syncError").is_empty() {
        return ("Sync failing", 3);
    }
    if ok.is_none() && h["test"]["ok"].as_bool() != Some(true) {
        return ("Untested", 2);
    }
    ("Working", 1)
}

/// The providers as the web sorts them: the default first, then by order
/// and name.
fn sorted_providers(providers: &[Value]) -> Vec<Value> {
    let mut v = providers.to_vec();
    v.sort_by(|a, b| {
        let d = |x: &Value| x["policy"]["default"].as_bool() == Some(true);
        d(b).cmp(&d(a)).then(n(&a["policy"], "order").cmp(&n(&b["policy"], "order"))).then(s(a, "name").cmp(&s(b, "name")))
    });
    v
}

/// The sign-in settings as edited, or as read.
fn signin_draft(extra: &Value) -> Value {
    let d = state().draft;
    if d.is_object() {
        d
    } else {
        extra["settings"].clone()
    }
}

fn providers_tab(extra: &Value) -> Vec<crate::KBand> {
    use crate::kube::tabs::{area, check, input, muted as quiet};
    use crate::kube::{act, one, row, sec, t, table, Cx};
    let providers = list(extra, "providers");
    let mut bands = vec![];
    let add = crate::kube::plus(act("id-provider-add", "Add Identity Provider", true));
    let mut k = if providers.is_empty() {
        muted(
            "id-providers",
            "Identity Providers",
            "No providers yet. Add OpenID Connect, Google, GitHub, LDAP or Active Directory sign-in; local passwords keep working alongside them.",
        )
    } else {
        let rows = sorted_providers(providers)
            .iter()
            .map(|p| {
                let mut name = t(s(p, "name").into_owned()).bold();
                name.sub =
                    if p["policy"]["default"].as_bool() == Some(true) { format!("Default · {}", s(p, "issuer")) } else { s(p, "issuer").into_owned() }.into();
                let (words, tone) = provider_state(p);
                let mut st = t(words).tone(tone);
                let w = list(p, "warnings").len();
                if w > 0 {
                    st.sub = format!("{w} to review").into();
                }
                let mut b = t("");
                b.button = "Configure".into();
                row(vec![name, t(kind_name(&s(p, "kind"))), st, t(provisioning_words(p)), b])
            })
            .collect();
        let mut k =
            table(sec("id-providers", 0, "Identity Providers"), &["Provider", "Protocol", "State", "Provisioning", ""], &[0.33, 0.12, 0.15, 0.24, 0.16], rows);
        k.meta = format!("{} of {} enabled", providers.iter().filter(|p| p["enabled"].as_bool() == Some(true)).count(), providers.len()).into();
        k
    };
    k.actions = super::model(vec![add]);
    bands.push(one(k));
    // Sign-In Settings, edited in place as the web's form.
    let form = signin_draft(extra);
    if form.is_object() {
        let mut k = sec("id-signin", 7, "Sign-In Settings");
        let public = !s(&form, "publicURL").is_empty();
        k.meta = if public { "Public address set" } else { "No public address" }.into();
        k.note_tone = if public { 1 } else { 2 };
        k.error = s(&form, "proxyWarning").into_owned().into();
        let mode = s(&form, "signupMode").into_owned();
        let proxies: Vec<&str> = list(&form, "trustedProxies").iter().filter_map(Value::as_str).collect();
        let env: Vec<&str> = list(&form, "environmentProxies").iter().filter_map(Value::as_str).collect();
        let mut hint = format!("Reverse proxies in front of {} (Traefik, nginx), one per line: addresses or CIDRs, private for local and Docker networks, cloudflare for Cloudflare's edge. Sign-in limits and the audit log then see each client.", crate::nav::product());
        if !env.is_empty() {
            hint += &format!(" TRUSTED_PROXIES also trusts: {}.", env.join(", "));
        }
        let mut rows = vec![
            input(
                "Public workspace URL",
                &s(&form, "publicURL"),
                "https://manage.example.org",
                "The exact HTTPS origin people use, for provider callbacks and passkeys. HTTP localhost is allowed for development.",
            ),
            quiet("Who can create an account without an invitation"),
        ];
        for (id, label, about) in SIGNUP_MODES {
            let mut r = check(label, about, mode == id);
            r.pick = 1;
            rows.push(r);
        }
        let mut proxies_row = area("Trusted proxies", &proxies.join("\n"), &hint);
        proxies_row.cells = super::model({
            use slint::Model;
            let mut c: Vec<crate::KCell> = proxies_row.cells.iter().collect();
            c[0].sub = "172.18.0.0/16\ncloudflare".into();
            c
        });
        rows.push(proxies_row);
        rows.push(quiet("Approval"));
        rows.push(check("Require administrator approval for new accounts", "", form["approval"].as_bool() == Some(true)));
        let saved = &extra["settings"];
        let signups: Vec<&Value> = list(extra, "providers").iter().filter(|p| p["signup"].is_object() && !is_directory(&s(p, "kind"))).collect();
        if !signups.is_empty() {
            let mut h = row(vec![t("With the Saved Settings")]);
            h.kind = 4;
            rows.push(h);
            rows.push(quiet(if saved["registration"].as_bool() == Some(true) {
                "The sign-in page offers direct sign-up."
            } else {
                "The sign-in page offers no direct sign-up."
            }));
            for p in signups {
                rows.push(quiet(&format!("{}: {}.", s(p, "name"), s(&p["signup"], "reason"))));
            }
        }
        rows.push(quiet("New accounts start as viewers. Invitations work in every mode. Directories provision through their own setting."));
        // The boxes take the left half, as the web's two-column form;
        // the rest runs across.
        k.widths = super::model(rows.iter().enumerate().flat_map(|(i, r)| [i as f32, if r.kind == 1 || r.kind == 3 { -1.0 } else { -2.0 }]).collect());
        k.rows = super::model(rows);
        k.buttons = super::model(vec![act("id-signin-save", "Save Sign-In Settings", false)]);
        k.foot = true;
        bands.push(one(k));
    }
    bands
}

/// A change to the sign-in settings form: its row and the new text, or a
/// tick (None).
fn signin_change(app: &crate::App, row: i32, text: Option<&str>) {
    let Some((_, extra)) = data(app) else { return };
    let mut d = signin_draft(&extra);
    if !d.is_object() {
        return;
    }
    match (row, text) {
        (0, Some(x)) => d["publicURL"] = json!(x),
        (2..=5, None) => d["signupMode"] = json!(SIGNUP_MODES[(row - 2) as usize].0),
        (6, Some(x)) => d["trustedProxies"] = json!(x.split(['\n', ',']).collect::<Vec<_>>()),
        (8, None) => d["approval"] = json!(d["approval"].as_bool() != Some(true)),
        _ => return,
    }
    STATE.with(|x| x.borrow_mut().draft = d);
    app.render();
}

fn signin_save(app: &crate::App) {
    let Some((_, extra)) = data(app) else { return };
    let mut d = signin_draft(&extra);
    if let Some(list) = d["trustedProxies"].as_array().cloned() {
        d["trustedProxies"] = json!(list.iter().filter_map(Value::as_str).map(str::trim).filter(|x| !x.is_empty()).collect::<Vec<_>>());
    }
    STATE.with(|x| x.borrow_mut().draft = Value::Null);
    app.request("PUT", "/api/authentication/settings".into(), Some(d), "Sign-in settings saved.");
}

// ---- Dialogs ------------------------------------------------------------------------

/// Approve or Decline someone waiting.
fn decide_form(u: &Value, approve: bool) -> Form {
    let name = s(u, "username");
    let mut f = Form::new("id-decide", &format!("{} {name}?", if approve { "Approve" } else { "Decline" }), "PUT", user_path(&s(u, "id"), ""), vec![]);
    f.intro = if approve {
        format!("They can sign in with the {} role. Confirm this person should have access.", s(u, "role"))
    } else {
        "The account is disabled and cannot sign in.".into()
    };
    f.submit = if approve { "Approve" } else { "Decline" }.into();
    f.danger = !approve;
    f.editing = false;
    f.base = if approve { json!({"status": "active", "reason": ""}) } else { json!({"status": "disabled", "reason": "Sign-up declined"}) };
    f.done = format!("{name} was {}.", if approve { "approved" } else { "declined" });
    f
}

/// Suspend, Disable, Approve or Reactivate the open account.
fn change_form(a: &Value, change: &str) -> Form {
    let name = s(a, "username").into_owned();
    let pending = s(a, "status") == "pending";
    let title = match change {
        "active" if pending => format!("Approve {name}?"),
        "active" => format!("Reactivate {name}?"),
        "suspended" => format!("Suspend {name}?"),
        _ => format!("Disable {name}?"),
    };
    let fields = if change == "active" { vec![] } else { vec![F::text("reason", "Reason (Optional)")] };
    let mut f = Form::new("id-change", &title, "PUT", user_path(&s(a, "id"), ""), fields);
    f.intro = match change {
        "suspended" => "A reversible hold: sessions and pending sign-ins end and live terminals close. The role, memberships and API keys stay, but nothing works until the account is reactivated.".into(),
        "disabled" => "Sessions, pending sign-ins, live terminals and API keys end. The role and memberships stay.".into(),
        _ if !s(a, "offboarded").is_empty() || s(a, "status") == "deleted" => "This account was offboarded. Reactivating it restores sign-in deliberately; memberships and keys removed at offboarding do not come back.".into(),
        _ if pending => format!("They can sign in with the {} role. Confirm this person should have access.", s(a, "role")),
        _ => "They can sign in again with their existing role.".into(),
    };
    f.submit = match change {
        "active" if pending => "Approve",
        "active" => "Reactivate",
        "suspended" => "Suspend",
        _ => "Disable",
    }
    .into();
    f.danger = change != "active";
    f.editing = false;
    f.base = json!({"status": change, "reason": "", "reactivate": change == "active"});
    f.done = match change {
        "active" if pending => format!("{name} is approved."),
        "active" => format!("{name} is active again."),
        x => format!("{name} is {x}."),
    };
    f
}

/// Change Role, confirmed as the web's.
fn role_form(a: &Value, role: &str) -> Form {
    let name = s(a, "username");
    let mut f = Form::new("id-role", &format!("Make {name} {} {role}?", article(role)), "PUT", user_path(&s(a, "id"), "/role"), vec![]);
    f.intro = format!("The role takes effect on their next request and becomes manual. API keys above {role} are lowered to it.");
    f.submit = "Change Role".into();
    f.editing = false;
    f.base = json!({"role": role});
    f.done = format!("{name} is now {} {role}.", article(role));
    f
}

fn signout_form(a: &Value) -> Form {
    let mut f = Form::new("id-signout", &format!("Sign {} Out Everywhere?", s(a, "username")), "DELETE", user_path(&s(a, "id"), "/sessions"), vec![]);
    f.intro = "Every browser session ends now, except your own. API keys keep working; remove them separately.".into();
    f.submit = "Sign Out Everywhere".into();
    f.editing = false;
    f.answer = Some(|r| {
        let n = n(r, "revoked");
        Ok(format!("Signed out {n} session{}.", if n == 1 { "" } else { "s" }))
    });
    f
}

fn owner_form(a: &Value, users: &[Value]) -> Form {
    let mut options = vec![(String::new(), "Nobody".to_string())];
    options.extend(
        users.iter().filter(|u| s(u, "status") == "active" && s(u, "id") != s(a, "id")).map(|u| (s(u, "id").into_owned(), s(u, "username").into_owned())),
    );
    let mut owner = F::new("ownerId", "Owner", Kind::Select(options));
    owner.choose(&s(a, "ownerId"));
    owner.hint = "Who is accountable for this account: they can see its access and review it.".into();
    let mut f = Form::new("id-owner", "Change Owner", "PUT", user_path(&s(a, "id"), "/owner"), vec![owner]);
    f.submit = "Save".into();
    f.editing = false;
    f.done = "Owner changed.".into();
    f
}

fn emergency_form(a: &Value) -> Form {
    let on = a["emergency"].as_bool() != Some(true);
    let name = s(a, "username");
    let mut f = Form::new(
        "id-emergency",
        &if on { format!("Make {name} an Emergency Account?") } else { format!("End Emergency Access for {name}?") },
        "PUT",
        user_path(&s(a, "id"), "/emergency"),
        vec![],
    );
    f.intro = if on {
        "Provider enforcement never blocks it, and every sign-in alerts administrators.".into()
    } else {
        "Provider enforcement applies to it again.".into()
    };
    f.submit = if on { "Make Emergency Account" } else { "End Emergency Access" }.into();
    f.editing = false;
    f.base = json!({"emergency": on});
    f.done =
        if on { format!("{name} is an emergency account. Every sign-in alerts administrators.") } else { format!("{name} is no longer an emergency account.") };
    f
}

/// Release a linked sign-in, confirmed by typing the provider and subject.
fn release_form(a: &Value, i: &Value) -> Form {
    let provider = s(i, "provider").into_owned();
    let fields = vec![
        F::text("provider", "Type the Provider's Name").placeholder(&provider).required(),
        F::text("subject", "Type the Subject").placeholder(&s(i, "subject")).required(),
        F::text("reason", "Reason").hint("Kept with the record.").required(),
    ];
    let path = format!("{}{}", user_path(&s(a, "id"), "/identities/"), wemanageit::path("{id}", &[("id", &s(i, "providerId"))]));
    let mut f = Form::new("id-release", &format!("Release the {provider} Sign-In?"), "POST", format!("{path}/release"), fields);
    f.intro = format!("The {provider} sign-in of {} stops belonging to this account, so the person can link it to the account they use now. Their history stays with this account.", s(a, "username"));
    f.submit = "Release Linked Sign-In".into();
    f.danger = true;
    f.editing = false;
    f.done = format!("The {provider} sign-in of {} was released. The person can now link it under Account & security.", s(a, "username"));
    f
}

/// Reviewed bulk offboarding: the preview of what changes follows the choices.
fn offboard_form(ids: &[String], users: &[Value], providers: &[Value]) -> Form {
    let mut scope = vec![(String::new(), "The whole account".to_string())];
    scope.extend(providers.iter().map(|p| (s(p, "id").into_owned(), format!("Only the {} sign-in", s(p, "name")))));
    let mut heirs = vec![(String::new(), "Nobody".to_string())];
    heirs.extend(
        users
            .iter()
            .filter(|u| s(u, "status") == "active" && !ids.contains(&s(u, "id").into_owned()))
            .map(|u| (s(u, "id").into_owned(), s(u, "username").into_owned())),
    );
    let mut transfer = F::new("transferTo", "Transfer What They Own To", Kind::Select(heirs));
    transfer.hint = "Schedules, repositories, automations and other configuration.".into();
    transfer.half = true;
    let mut jobs =
        F::new("jobs", "Their Queued and Running Jobs", Kind::Select(vec![("cancel".into(), "Cancel them".into()), ("keep".into(), "Let them finish".into())]));
    jobs.half = true;
    let mut sc = F::new("providerId", "Scope", Kind::Select(scope));
    sc.half = true;
    let reason = F::text("reason", "Reason").hint("Kept with the record.").required();
    let n = ids.len();
    let mut f = Form::new(
        "id-offboard",
        &format!("Offboard {n} {}", if n == 1 { "account" } else { "accounts" }),
        "POST",
        "/api/authentication/offboarding",
        vec![sc, transfer, jobs, reason],
    );
    f.wide = true;
    f.submit = "Offboard".into();
    f.danger = true;
    f.editing = false;
    f.base = json!({"userIds": ids});
    f.data = json!({"ids": ids, "key": ""});
    f.notice = "Checking what changes…".into();
    f.done = format!("{n} {} offboarded.", if n == 1 { "account was" } else { "accounts were" });
    f.adjust = |f| {
        let whole = f.get("providerId").is_some_and(|x| x.choice().is_empty());
        for x in f.fields.iter_mut().filter(|x| x.key == "transferTo" || x.key == "jobs") {
            x.hidden = !whole;
        }
    };
    f.watch = Some(preview);
    (f.adjust)(&mut f);
    f
}

/// Reads the offboarding preview for the choices in the open dialog.
fn preview(app: &crate::App) {
    let body = {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        let mut b = f.body();
        b["userIds"] = f.data["ids"].clone();
        let key = format!("{}|{}|{}", s(&b, "providerId"), s(&b, "transferTo"), s(&b, "jobs"));
        if key == s(&f.data, "key") {
            return;
        }
        f.data["key"] = json!(key);
        b
    };
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("POST", "/api/authentication/offboarding/preview", &[], Some(body.clone())).await.map_err(|e| crate::pages::explain(&e));
        crate::on_ui(move |app, _| {
            if let Some(f) = app.form.borrow_mut().as_mut() {
                match r {
                    Ok(v) => {
                        let jobs = s(&body, "jobs").into_owned();
                        let scoped = !s(&body, "providerId").is_empty();
                        f.notice = impact_text(list(&json!({"x": v}), "x"), &jobs, scoped);
                        f.error = if list(&json!({"x": v}), "x").iter().any(|i| !s(i, "blocked").is_empty()) {
                            "An account cannot be offboarded; see why above.".into()
                        } else {
                            String::new()
                        };
                    }
                    Err(e) => f.error = e,
                }
            }
            app.form_paint(false);
        });
    });
}

/// What offboarding changes, account by account, as the web's list.
fn impact_text(impacts: &[Value], jobs: &str, scoped: bool) -> String {
    let mut out = vec![];
    for i in impacts {
        if !s(i, "blocked").is_empty() {
            out.push(format!("{}: {}", s(i, "username"), s(i, "blocked")));
            continue;
        }
        out.push(s(i, "username").into_owned());
        if scoped {
            out.push("  Removes this sign-in and what it granted, and ends their sessions. The account stays.".into());
            continue;
        }
        for l in impact_lines(i, jobs) {
            out.push(format!("  {l}"));
        }
    }
    out.push(String::new());
    out.push(if scoped {
        "The provider cannot bring this sign-in back on its own: it would arrive as a new account.".into()
    } else {
        "Accounts are disabled and marked offboarded. Their linked sign-ins stay attached, so no provider can recreate or reactivate them; bringing one back is a deliberate step.".into()
    });
    out.join("\n")
}

fn impact_lines(i: &Value, jobs: &str) -> Vec<String> {
    let mut parts = vec![];
    let mut add = |count: i64, one: &str, many: &str| {
        if count > 0 {
            parts.push(format!("{count} {}", if count == 1 { one } else { many }));
        }
    };
    add(n(i, "sessions"), "session", "sessions");
    add(n(i, "apiKeys"), "API key", "API keys");
    add(n(i, "challenges"), "pending sign-in", "pending sign-ins");
    add(n(i, "terminals"), "live terminal", "live terminals");
    add(n(i, "workspaces"), "workspace membership", "workspace memberships");
    add(n(i, "invitations"), "open invitation", "open invitations");
    add(n(i, "elevations"), "temporary elevation", "temporary elevations");
    let mut out = vec![];
    if !parts.is_empty() {
        out.push(format!("Ends {}", parts.join(", ")));
    }
    for o in list(i, "owned") {
        out.push(format!("Transfers {} {}", n(o, "count"), s(o, "label")));
    }
    let j = n(i, "jobs");
    if j > 0 {
        out.push(format!("{j} queued or running job{} {}", if j == 1 { "" } else { "s" }, if jobs == "cancel" { "cancelled" } else { "left to finish" }));
    }
    out
}

// ---- Events -------------------------------------------------------------------------

/// Opens an account, or goes back to the tabs ("").
pub(crate) fn open(app: &crate::App, id: &str) {
    STATE.with(|x| {
        let mut x = x.borrow_mut();
        x.open = id.to_string();
        x.role.clear();
    });
    let tab = state().tab;
    if let Some(ui) = app.ui.upgrade() {
        slint::ComponentHandle::global::<crate::AppState>(&ui).set_list_tab(tab);
    }
    reload(app);
}

/// The crumbs go back to the tabs.
pub fn crumb(app: &crate::App, _i: i32) -> bool {
    let owner = app.ui.upgrade().map(|ui| slint::ComponentHandle::global::<crate::AppState>(&ui).get_kube_owner().to_string()).unwrap_or_default();
    if owner != "identity" {
        return false;
    }
    if super::idprovider::crumb(app) {
        return true;
    }
    if state().open.is_empty() {
        return false;
    }
    open(app, "");
    true
}

pub fn header(_app: &crate::App, _id: &str) -> bool {
    false
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, item: i32) {
    if super::idprovider::panel_act(app, sid, id, row) {
        return;
    }
    let Some((all, extra)) = data(app) else { return };
    if super::idaccess::panel_act(app, sid, id, row, item, &all) {
        return;
    }
    if super::idservices::panel_act(app, &extra, sid, id, row, &all) {
        return;
    }
    if super::idscim::panel_act(app, &extra, sid, id, row, item) {
        return;
    }
    if super::idmappings::panel_act(app, sid, id, row, item) || super::idinvites::panel_act(app, sid, id, row) {
        return;
    }
    if super::idreviews::panel_act(app, sid, id, row)
        || super::idlifecycle::panel_act(app, sid, id, row)
        || super::idelevation::panel_act(app, sid, id, row, item)
    {
        return;
    }
    if super::idpolicy::panel_act(app, sid, id, row) || super::idinspect::panel_act(app, sid, id, row) {
        return;
    }
    let i = row.max(0) as usize;
    let a = &extra["access"];
    let pending: Vec<&Value> = all.iter().filter(|u| s(u, "status") == "pending").collect();
    let shown = shown_users(&all, &state());
    match (sid, id) {
        ("id-pending", "cell-button") => {
            if let Some(u) = pending.get(i) {
                app.open_form(decide_form(u, true));
            }
        }
        ("id-pending", "cell-button2") => {
            if let Some(u) = pending.get(i) {
                app.open_form(decide_form(u, false));
            }
        }
        ("id-users", "link") => {
            if let Some(u) = shown.get(i) {
                open(app, &s(u, "id"));
            }
        }
        ("id-users", "cell-check") => {
            if let Some(u) = shown.get(i) {
                let uid = s(u, "id").into_owned();
                STATE.with(|x| {
                    let sel = &mut x.borrow_mut().selected;
                    if let Some(at) = sel.iter().position(|y| *y == uid) {
                        sel.remove(at);
                    } else {
                        sel.push(uid);
                    }
                });
                app.render();
            }
        }
        (_, "id-offboard") => {
            let ids = state().selected;
            if !ids.is_empty() {
                app.open_form(offboard_form(&ids, &all, list(&extra, "providers")));
                preview(app);
            }
        }
        (_, "id-browser") => app.open_browser(&format!(
            "/#Identity%20%26%20access?tab={}",
            [
                "users",
                "providers",
                "access",
                "services",
                "scim",
                "mappings",
                "invitations",
                "reviews",
                "lifecycle",
                "elevation",
                "sessions",
                "policy",
                "inspector"
            ][state().tab.clamp(0, 12) as usize]
        )),
        (_, "id-role") => {
            let role = state().role;
            if !role.is_empty() && role != s(a, "role") {
                app.open_form(role_form(a, &role));
            }
        }
        (_, "id-suspend") => app.open_form(change_form(a, "suspended")),
        (_, "id-disable") => app.open_form(change_form(a, "disabled")),
        (_, "id-activate") => app.open_form(change_form(a, "active")),
        (_, "id-owner") => app.open_form(owner_form(a, &all)),
        (_, "id-emergency") => app.open_form(emergency_form(a)),
        (_, "id-signout") => app.open_form(signout_form(a)),
        ("id-privileges", "toggle") => {
            let e = &extra["effective"];
            let uid = state().open;
            let (path, body, done) = match row {
                0 => {
                    let on = e["superAdmin"].as_bool() != Some(true);
                    ("super-admin", json!({"superAdmin": on}), if on { "Now a super administrator." } else { "No longer a super administrator." })
                }
                1 => {
                    let on = e["devops"].as_bool() != Some(true);
                    ("devops", json!({"devops": on}), if on { "DevOps given." } else { "DevOps removed." })
                }
                _ => return,
            };
            app.request("PUT", format!("{}/{path}", wemanageit::path("/api/iam/users/{id}", &[("id", &uid)])), Some(body), done);
        }
        ("id-providers", "cell-button") => {
            if let Some(x) = sorted_providers(list(&extra, "providers")).get(i) {
                super::idprovider::open(app, &s(x, "id"));
            }
        }
        (_, "id-provider-add") => super::idprovider::open(app, "new"),
        ("id-signin", "toggle") => signin_change(app, row, None),
        (_, "id-signin-save") => signin_save(app),
        (s2, "id-release") => {
            let ix: usize = s2.trim_start_matches("id-release-").parse().unwrap_or(0);
            if let Some(x) = list(a, "identities").get(ix) {
                app.open_form(release_form(a, x));
            }
        }
        _ => {}
    }
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) {
    if super::idprovider::panel_pick(app, sid, id, i)
        || super::idmappings::panel_pick(app, sid, id, i)
        || super::idinvites::panel_pick(app, sid, id, i)
        || super::idreviews::panel_pick(app, sid, id, i)
        || super::idlifecycle::panel_pick(app, sid, i)
        || super::idpolicy::panel_pick(app, sid, id, i)
        || super::idinspect::panel_pick(app, sid, id, i)
    {
        return;
    }
    let Some((all, _)) = data(app) else { return };
    if super::idaccess::panel_pick(app, sid, id, i, &all) {
        return;
    }
    let ix = i.max(0) as usize;
    match (sid, id) {
        ("id-users", "row-0") => {
            STATE.with(|x| x.borrow_mut().show = ix.min(SHOW.len() - 1));
            app.render();
        }
        ("id-why", "row-0") => {
            STATE.with(|x| x.borrow_mut().role = ROLES.get(ix).unwrap_or(&"viewer").to_string());
            app.render();
        }
        _ => {}
    }
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    if super::idprovider::panel_edit(app, sid, row, text)
        || super::idmappings::panel_edit(app, sid, row, text)
        || super::idinvites::panel_edit(app, sid, row, text)
        || super::idreviews::panel_edit(app, sid, row, text)
        || super::idpolicy::panel_edit(app, sid, row, text)
        || super::idinspect::panel_edit(app, sid, row, text)
    {
        return;
    }
    if let Some((all, _)) = data(app) {
        if super::idaccess::panel_edit(app, sid, row, text, &all) {
            return;
        }
    }
    if sid == "id-signin" {
        return signin_change(app, row, Some(text));
    }
    if sid == "id-users" && row == 1 {
        STATE.with(|x| x.borrow_mut().find = text.to_string());
        app.render();
    }
}

// ---- The page -----------------------------------------------------------------------

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static IDENTITY: Spec = Spec {
    slug: "identity",
    crumb: "Security & Access › Identity & Access",
    title: "Identity & Access",
    description: "Who can sign in and how, what each person can do and why, and how provider groups map to access.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/authentication/users",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: true,
        columns: &[("User", 200.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No accounts yet.",
        body: None,
        chart: None,
        demo: || json!([demo_users()]),
    }],
    web: "/#Identity%20%26%20access",
    live: "api:/authentication",
    hint: "A user opens their access · deleting an account is in the browser",
};

fn ago(x: i64) -> String {
    super::oncall::stamp(super::now() - x)
}

/// The web harness's accounts.
fn demo_users() -> Value {
    let user = |id: &str, name: &str, role: &str, extra: Value| {
        let mut u = json!({"id": id, "username": name, "role": role, "roleSource": "local", "kind": "person", "status": "active", "statusReason": "", "email": format!("{name}@example.com"), "owner": "", "ownerId": "", "lastSeen": ago(3600), "expiresAt": null, "offboarded": null, "mfa": true, "emergency": false});
        if let (Some(u), Some(x)) = (u.as_object_mut(), extra.as_object()) {
            for (k, v) in x {
                u.insert(k.clone(), v.clone());
            }
        }
        u
    };
    json!([
        user("u1", "kim", "admin", json!({})),
        user("u2", "kyle", "operator", json!({"roleSource": "mapping", "lastSeen": ago(86400)})),
        user("u3", "sam", "viewer", json!({"status": "pending", "mfa": false, "lastSeen": null})),
    ])
}

pub fn demo_extra() -> Value {
    let provider = |id: &str, name: &str, kind: &str, issuer: &str| {
        let ldap = kind == "ldap";
        json!({"id": id, "name": name, "kind": kind, "issuer": issuer, "enabled": true, "warnings": null, "syncError": "",
            "directory": if ldap { json!({"provision": true}) } else { json!({}) },
            "policy": {"default": false, "order": 0, "provisioning": "invite"},
            "health": {"lastSuccess": ago(2400), "lastFailure": null, "test": null}})
    };
    // The first provider carries a warning, as the web harness's.
    let warned = |mut p: Value| {
        p["warnings"] = json!(["The client secret expires in 12 days."]);
        p
    };
    let mut out = json!({
        "admin": true,
        "providers": [(warned(provider("p1", "Example SSO", "oidc", "https://sso.example.com/realms/ops"))), provider("p2", "Office directory", "ldap", "ldaps://ldap.example.com:636")],
        "settings": {"publicURL": "https://wmi.example.com", "signupMode": "sso", "registration": false, "approval": true, "trustedProxies": ["10.0.0.1"], "environmentProxies": []}
    });
    if super::idprovider::is_open() {
        super::idprovider::demo_extra(&mut out);
    }
    super::idaccess::demo_extra(&mut out);
    super::idservices::demo_extra(&mut out);
    super::idscim::demo_extra(&mut out);
    super::idmappings::demo_extra(&mut out);
    super::idinvites::demo_extra(&mut out);
    super::idreviews::demo_extra(&mut out);
    super::idlifecycle::demo_extra(&mut out);
    super::idelevation::demo_extra(&mut out);
    super::idpolicy::demo_extra(&mut out);
    super::idinspect::demo_extra(&mut out);
    if state().open == "u2" {
        out["access"] = json!({
            "id": "u2", "username": "kyle", "role": "operator", "roleSource": "provider:p1", "status": "active", "scope": "admin",
            "explanation": ["Signed in with Example SSO, which reports the groups ops and media.", "The rule ops → operator gives the operator role.", "Member of the workspace Media through the group media."],
            "identities": [{"providerId": "p1", "provider": "Example SSO", "kind": "oidc", "groups": ["ops", "media"], "groupsAt": ago(86400), "lastLogin": ago(86400), "matched": ["ops → operator"], "subject": "4f1c9a2e", "releasable": false}],
            "workspaces": [{"id": "w1", "name": "Media", "role": "operator", "via": "group media"}],
            "sessions": [{"id": "s1", "userAgent": "Mozilla/5.0 (Windows NT 10.0) Chrome/130.0", "createdAt": ago(90000), "lastSeen": ago(86400), "address": "10.0.0.31", "method": "Example SSO", "assurance": "mfa", "current": false}],
            "apiKeys": [{"name": "ci", "role": "operator", "expiresAt": ago(-86400 * 30), "lastUsed": ago(7200)}],
            "totp": true, "passkeys": 1, "allowed": 412, "denied": [{"title": "Change the sign-in settings", "method": "PUT", "path": "/api/authentication/settings", "access": "admin"}],
            "statusReason": "", "email": "kyle@example.com", "owner": "", "ownerId": "", "createdAt": ago(86400 * 120), "lastSeen": ago(86400), "expiresAt": null, "offboarded": null, "emergency": false,
            "history": [{"at": ago(86400), "actor": "kyle", "action": "auth.login", "resource": "user:u2", "outcome": "success"}, {"at": ago(86400 * 3), "actor": "kim", "action": "user.role", "resource": "user:u2", "outcome": "success"}],
            "reviews": []
        });
        out["effective"] = json!({"role": "operator", "roleSource": "provider:p1", "superAdmin": false, "devops": false, "groups": [{"id": "g1", "name": "ops", "role": "operator", "via": "Example SSO"}], "grants": [], "rights": [], "settings": {"mode": "role"}});
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn says_users_as_the_web() {
        let users = demo_users();
        let all = users.as_array().unwrap();
        let mut f = State::default();
        assert_eq!(shown_users(all, &f).len(), 3);
        f.show = 2;
        assert!(shown_users(all, &f).is_empty());
        f.show = 0;
        f.find = "SAM@".into();
        assert_eq!(shown_users(all, &f).len(), 1);
        assert_eq!(status_words(&json!({"status": "disabled", "offboarded": "2026-01-01T00:00:00Z"})), "offboarded");
        assert_eq!(source("provider:p9", &[], ""), "Role mappings of a removed provider");
        assert_eq!(browser("Mozilla/5.0 (Macintosh; Intel Mac OS X) Firefox/130.0"), "Firefox on macOS");
        assert_eq!(article("admin"), "an");
        let i = json!({"sessions": 2, "apiKeys": 1, "jobs": 1, "owned": [{"label": "schedules", "count": 3}]});
        assert_eq!(impact_lines(&i, "keep"), vec!["Ends 2 sessions, 1 API key", "Transfers 3 schedules", "1 queued or running job left to finish"]);
        assert_eq!(decide_form(&all[2], false).base["reason"], "Sign-up declined");
        assert_eq!(role_form(&json!({"id": "u2", "username": "kyle"}), "admin").title, "Make kyle an admin?");
    }
}
