//! Identity & Access › Role Mappings, as the web's: a provider's rules
//! (Approve, History with Restore This Version), Add a Rule in the page
//! with claim conditions, and Test and Apply. Removing a rule stays in the
//! browser.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s};
use super::draft::{self, field, Field, Kind};
use crate::forms::Form;
use crate::kube::{act, one, row, sec, t, table, Cx};

const INSTANCE_ROLES: [&str; 3] = ["viewer", "operator", "admin"];
const WORKSPACE_ROLES: [&str; 4] = ["viewer", "operator", "developer", "admin"];
const OPS: [(&str, &str); 3] = [("equals", "equals one of"), ("contains", "list contains one of"), ("present", "is present")];
const TRASH: &str = super::idservices::TRASH;
const HISTORY: &str = "M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8 M3 3v5h5 M12 7v5l4 2";

#[derive(Clone, Default)]
struct State {
    /// The provider chosen; empty takes the first.
    provider: String,
    /// Add a Rule as typed (Null: blank).
    rule: Value,
    /// Test and Apply: {user, groups, claims}, and its result.
    test: Value,
    sim: Value,
    applied: Value,
    error: String,
    /// The history once asked for.
    versions: Value,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
}

fn state() -> State {
    STATE.with(|x| x.borrow().clone())
}

fn edit(f: impl FnOnce(&mut State)) {
    STATE.with(|x| f(&mut x.borrow_mut()));
}

fn blank_rule() -> Value {
    json!({"effect": "allow", "group": "", "target": "instance", "role": "operator", "allowAdmin": false, "note": "", "conditions": []})
}

fn reports_claims(kind: &str) -> bool {
    matches!(kind, "oidc" | "google" | "saml")
}

/// The providers rules apply to: not GitHub; the default first.
fn ready(providers: &[Value]) -> Vec<Value> {
    let mut out: Vec<Value> = providers.iter().filter(|p| s(p, "kind") != "github").cloned().collect();
    out.sort_by(|a, b| {
        (b["policy"]["default"].as_bool() == Some(true))
            .cmp(&(a["policy"]["default"].as_bool() == Some(true)))
            .then(n(&a["policy"], "order").cmp(&n(&b["policy"], "order")))
            .then(s(a, "name").cmp(&s(b, "name")))
    });
    out
}

fn chosen(providers: &[Value]) -> Option<Value> {
    let r = ready(providers);
    let id = state().provider;
    r.iter().find(|p| s(p, "id") == id).cloned().or_else(|| r.first().cloned())
}

pub async fn extra(client: &wemanageit::Client, out: &mut Value) {
    let get = |p: String| async move { client.call("GET", &p, &[], None).await.unwrap_or(Value::Null) };
    let Some(p) = chosen(list(out, "providers")) else { return };
    let id = s(&p, "id").into_owned();
    out["mappings"] = client.call("GET", "/api/authentication/mappings", &[("provider", id.as_str())], None).await.unwrap_or(Value::Null);
    out["linked"] = get("/api/authentication/users".into()).await;
    out["teams"] = get("/api/iam/groups".into()).await;
    // Workspaces are optional context; a standalone app has none.
    if crate::nav::serves_module("workspaces") {
        out["workspaces"] = get("/api/workspaces".into()).await;
    }
    out["me"] = json!(s(&get("/api/me".into()).await, "username"));
}

/// What a rule does, in words (the web's grantWords).
fn grant_words(r: &Value) -> String {
    if s(r, "effect") == "deny" {
        return "Deny all access from this provider".into();
    }
    if s(r, "target").starts_with("group:") {
        return format!("Member of {}", s(r, "targetName"));
    }
    let name = s(r, "targetName");
    format!("{} {}", if name == "Instance role" || name.is_empty() { "Instance".into() } else { name.into_owned() }, s(r, "role"))
}

fn condition_words(c: &Value) -> String {
    let claim = s(c, "claim");
    if s(c, "op") == "present" {
        return format!("{claim} is present");
    }
    let values: Vec<&str> = list(c, "values").iter().filter_map(Value::as_str).collect();
    format!("{claim} {} {}", if s(c, "op") == "contains" { "contains" } else { "=" }, values.join(" or "))
}

fn teams(extra: &Value) -> Vec<Value> {
    list(extra, "teams").iter().filter(|g| g["everyone"].as_bool() != Some(true)).cloned().collect()
}

fn grants_admin(extra: &Value, d: &Value) -> bool {
    if s(d, "effect") != "allow" {
        return false;
    }
    let target = s(d, "target");
    if target == "instance" && s(d, "role") == "admin" {
        return true;
    }
    teams(extra).iter().any(|g| format!("group:{}", s(g, "id")) == target.as_ref() && s(g, "role") == "admin")
}

fn rule_draft() -> Value {
    let r = state().rule;
    if r.is_object() {
        r
    } else {
        blank_rule()
    }
}

fn rule_fields(p: &Value, extra: &Value, d: &Value) -> Vec<Field> {
    let claims = reports_claims(&s(p, "kind"));
    let mut f = vec![
        field("/effect", "Effect", Kind::Select(vec![("allow".into(), "Grant access".into()), ("deny".into(), "Deny access".into())])),
        field("/group", "Group identifier", Kind::Text).hint(if claims {
            "The exact value reported, such as a group ID or DN. Optional with a claim condition."
        } else {
            "The exact value the provider reports, such as a group ID or DN."
        }),
    ];
    let target = s(d, "target").into_owned();
    let group_target = target.starts_with("group:");
    if s(d, "effect") == "allow" {
        let mut targets = vec![("instance".to_string(), "The instance role".to_string())];
        targets.extend(list(extra, "workspaces").iter().map(|w| (format!("workspace:{}", s(w, "id")), format!("Workspace {}", s(w, "name")))));
        targets.extend(teams(extra).iter().map(|g| {
            let role = if s(g, "role").is_empty() { String::new() } else { format!(" ({})", s(g, "role")) };
            (format!("group:{}", s(g, "id")), format!("Membership of group {}{role}", s(g, "name")))
        }));
        f.push(field("/target", "Grants", Kind::Select(targets)));
        if !group_target {
            let roles: Vec<&str> = if target.starts_with("workspace:") { WORKSPACE_ROLES.to_vec() } else { INSTANCE_ROLES.to_vec() };
            f.push(field("/role", "Role", Kind::Select(roles.iter().map(|r| (r.to_string(), r.to_string())).collect())));
        }
    }
    f.push(field("/note", "Note (optional)", Kind::Text));
    if claims {
        f.push(field("", "Also require claims (optional)", Kind::Note));
        for (i, c) in list(d, "conditions").iter().enumerate() {
            f.push(field(format!("/conditions/{i}/claim"), "Claim", Kind::Text).hint("Dots reach nested fields."));
            f.push(field(format!("/conditions/{i}/op"), "Test", Kind::Select(OPS.iter().map(|(v, l)| (v.to_string(), l.to_string())).collect())));
            if s(c, "op") != "present" {
                f.push(field(format!("/conditions/{i}/values"), "Values", Kind::Text).hint("Separate with commas."));
            }
        }
    }
    if grants_admin(extra, d) {
        let mut x = field(
            "/allowAdmin",
            "Members become administrators, with full control of every server and secret. Another administrator must approve this rule.",
            Kind::Check,
        );
        x.half = false;
        f.push(x);
    }
    f
}

fn form_sec(id: &str, title: &str, fields: &[Field], v: &Value) -> crate::KSec {
    let (rows, widths, _) = draft::rows(fields, v);
    let mut k = sec(id, 7, title);
    k.rows = super::model(rows);
    k.widths = super::model(widths);
    k.cols = 3;
    k
}

fn test_draft() -> Value {
    let d = state().test;
    if d.is_object() {
        d
    } else {
        json!({"user": "", "groups": [], "claims": []})
    }
}

fn test_fields(p: &Value, extra: &Value, d: &Value) -> Vec<Field> {
    let mut users = vec![(String::new(), "Groups and claims I enter".to_string())];
    users.extend(list(extra, "linked").iter().map(|u| (s(u, "id").into_owned(), format!("{}'s last sign-in", s(u, "username")))));
    let mut f =
        vec![field("/user", "Test with", Kind::Select(users))
            .hint("A person's last sign-in uses what the provider really reported; their claims stay redacted.")];
    if s(d, "user").is_empty() {
        f.push(field("/groups", "Test groups", Kind::Lines).hint("One group per line, as the provider would report them."));
        if reports_claims(&s(p, "kind")) {
            f.push(field("/claims", "Test claims (optional)", Kind::Lines).hint("A JSON object, such as {\"department\": \"sre\"}."));
        }
    }
    // One to a line, as the web's.
    for x in &mut f {
        x.half = false;
    }
    f
}

pub fn bands(extra: &Value) -> Vec<crate::KBand> {
    let providers = list(extra, "providers");
    let Some(p) = chosen(providers) else {
        let mut k = sec("idmap-none", 2, "Role Mappings");
        k.rows = super::model(vec![crate::kube::tabs::muted(
            "Add an OIDC, Google, LDAP or Active Directory provider in Security first. GitHub sign-in does not report groups.",
        )]);
        return vec![one(k)];
    };
    let st = state();
    let mut bands = vec![];
    // The provider, and how its groups are read.
    let r = ready(providers);
    let at = r.iter().position(|x| s(x, "id") == s(&p, "id")).unwrap_or(0);
    let mut k = sec("idmap-provider", 7, "");
    let groups = s(&p["directory"], "groups").into_owned();
    let claims = reports_claims(&s(&p, "kind"));
    let words = if groups.is_empty() {
        format!(
            "{} does not report groups yet. Set its groups claim (OIDC) or group attribute (directory) in Security{}.",
            s(&p, "name"),
            if claims { ", or write rules on other claims below" } else { ", then add rules here" }
        )
    } else {
        let max = s(&p["policy"], "maxRole");
        format!(
            "Groups come from the {groups} {}. Rules match exact values, so use stable identifiers rather than display names. Deny rules win over every allow rule; each target gets the highest role its matching rules grant{}. Rules change only what they granted and never lower a grant made by hand.",
            if matches!(s(&p, "kind").as_ref(), "ldap" | "ad") { "attribute" } else { "claim" },
            if max.is_empty() { String::new() } else { format!(", never above {max}") }
        )
    };
    k.rows = super::model(vec![crate::kube::tabs::choose("Provider", &r.iter().map(|x| s(x, "name").into_owned()).collect::<Vec<_>>(), at, ""), {
        let mut m = crate::kube::tabs::muted(&words);
        if groups.is_empty() {
            m.kind = 6;
        }
        m
    }]);
    k.widths = super::model(draft::flow(&[true, false]));
    k.cols = 3;
    bands.push(one(k));
    // The rules.
    let rules = list(extra, "mappings");
    let me = s(extra, "me").into_owned();
    let pending = rules.iter().filter(|r| s(r, "status") == "pending").count();
    let rows = rules
        .iter()
        .map(|r| {
            let mut when = if s(r, "group").is_empty() { t("Any group") } else { t(s(r, "group").into_owned()).mono() };
            let mut sub: Vec<String> = list(r, "conditions").iter().map(|c| format!("and {}", condition_words(c))).collect();
            if !s(r, "note").is_empty() {
                sub.push(s(r, "note").into_owned());
            }
            when.sub = sub.join("\n").into();
            let mut grants = if s(r, "effect") == "deny" { t(grant_words(r)).tone(3) } else { t(grant_words(r)) };
            if s(r, "targetName") == "Missing workspace" {
                grants.sub = "The workspace was deleted".into();
            }
            let is_pending = s(r, "status") == "pending";
            let mut state = t(if is_pending { "Awaiting approval" } else { "Active" }).tone(if is_pending { 2 } else { 1 });
            let mut by = format!("{}, {}", s(r, "createdBy"), crate::infra::ago(&s(r, "createdAt"), super::now()));
            if !s(r, "approvedBy").is_empty() {
                by += &format!(" · approved by {}", s(r, "approvedBy"));
            }
            state.sub = by.into();
            let mut b = t("");
            if is_pending && s(r, "createdBy") != me.as_str() {
                b.button = "Approve".into();
            }
            let mut remove = t("");
            remove.button = "Remove".into();
            remove.lead = TRASH.into();
            row(vec![when, grants, state, b, remove])
        })
        .collect();
    let mut k = if rules.is_empty() {
        let mut k = sec("idmap-rules", 2, "Rules");
        k.rows = super::model(vec![crate::kube::tabs::muted(&format!("No rules: {} grants nothing.", s(&p, "name")))]);
        k
    } else {
        table(sec("idmap-rules", 0, "Rules"), &["When", "Grants", "State", "", ""], &[0.26, 0.24, 0.24, 0.12, 0.14], rows)
    };
    k.meta = if pending > 0 { format!("{} · {pending} awaiting approval", rules.len()).into() } else { rules.len().to_string().into() };
    let mut h = act("idmap-history", "History", false);
    h.lead = HISTORY.into();
    k.actions = super::model(vec![h]);
    if rules.iter().any(|r| s(r, "status") == "pending" && s(r, "createdBy") == me.as_str()) {
        k.note = "Rules you wrote that grant administrator need another administrator's approval.".into();
    }
    bands.push(one(k));
    // The history, once asked for.
    if let Some(v) = st.versions.as_array() {
        let rows: Vec<crate::KRow> = v
            .iter()
            .enumerate()
            .map(|(i, x)| {
                let mut c = t(s(x, "reason").into_owned()).bold();
                c.sub = format!("{}, {} · {} rules", s(x, "actor"), crate::infra::ago(&s(x, "createdAt"), super::now()), list(x, "rules").len()).into();
                let mut b = t("");
                if i > 0 {
                    b.button = "Restore This Version".into();
                }
                row(vec![c, b])
            })
            .collect();
        let mut k = if rows.is_empty() {
            let mut k = sec("idmap-history", 2, "Rule History");
            k.rows = super::model(vec![crate::kube::tabs::muted("No changes recorded yet.")]);
            k
        } else {
            table(sec("idmap-history", 0, "Rule History"), &["Change", ""], &[0.75, 0.25], rows)
        };
        k.meta = format!("{} versions", v.len()).into();
        bands.push(one(k));
    }
    // Add a Rule.
    let d = rule_draft();
    let fields = rule_fields(&p, extra, &d);
    let mut k = form_sec("idmap-rule", "Add a Rule", &fields, &d);
    // Remove Condition N, then Add a Claim Condition, under the legend.
    let conds = list(&d, "conditions").len();
    if claims {
        let mut cells: Vec<crate::KCell> = (0..conds).map(|i| t(format!("Remove Condition {}", i + 1))).collect();
        if conds < 5 {
            cells.push(t("+ Add a Claim Condition"));
        }
        let mut b = row(cells);
        b.kind = 31;
        draft::push_across(&mut k, b);
    }
    let mut add = crate::kube::plus(act("idmap-rule-add", "Add Rule", false));
    add.off = grants_admin(extra, &d) && d["allowAdmin"].as_bool() != Some(true);
    k.buttons = super::model(vec![add]);
    k.foot = true;
    bands.push(one(k));
    // Test and Apply.
    let d = test_draft();
    let mut k = form_sec("idmap-test", "Test and Apply", &test_fields(&p, extra, &d), &d);
    let mut buttons = vec![act("idmap-test-run", "Test the Rules", false)];
    let affected = list(&st.sim, "affected").len();
    if affected > 0 {
        buttons.push(act("idmap-apply", &format!("Apply to {affected} {}", if affected == 1 { "Person" } else { "People" }), true));
    }
    k.buttons = super::model(buttons);
    k.foot = true;
    k.error = st.error.clone().into();
    if st.sim.is_object() {
        for r in sim_rows(&st.sim) {
            draft::push_across(&mut k, r);
        }
    }
    if let Some(a) = st.applied.as_array() {
        let words = if a.is_empty() {
            "Nothing changed.".to_string()
        } else {
            format!("Changed {}.", a.iter().map(|x| s(x, "username").into_owned()).collect::<Vec<_>>().join(", "))
        };
        k.note = words.into();
        k.note_tone = 1;
    }
    bands.push(one(k));
    bands
}

fn toned(words: &str, lines: &str, tone: i32) -> crate::KRow {
    let mut r = crate::kube::tabs::legend(words, lines);
    r.cells = super::model({
        use slint::Model;
        let mut c: Vec<crate::KCell> = r.cells.iter().collect();
        c[0].tone = tone;
        c
    });
    r
}

/// The test's result, as the web's SimulationResult.
fn sim_rows(sim: &Value) -> Vec<crate::KRow> {
    let ev = &sim["subject"];
    let matched = || {
        list(ev, "matched")
            .iter()
            .map(|m| if s(m, "group").is_empty() { "claim conditions".into() } else { s(m, "group").into_owned() })
            .collect::<Vec<_>>()
            .join(", ")
    };
    let mut grants: Vec<String> = vec![];
    if !s(ev, "role").is_empty() {
        grants.push(format!("instance {}", s(ev, "role")));
    }
    grants.extend(ev["workspaces"].as_object().into_iter().flat_map(|m| m.values()).map(|r| format!("workspace {}", r.as_str().unwrap_or(""))));
    let mut out = vec![if ev["denied"].as_bool() == Some(true) {
        toned(&format!("Denied by {}", matched()), "", 3)
    } else if !grants.is_empty() {
        toned(
            &format!(
                "Grants {} through {}{}",
                grants.join(", "),
                matched(),
                if ev["capped"].as_bool() == Some(true) { " (capped at the ceiling)" } else { "" }
            ),
            "",
            1,
        )
    } else {
        toned("No rule matches", "", 4)
    }];
    for p in list(ev, "problems").iter().filter_map(Value::as_str) {
        out.push(toned(p, "", 2));
    }
    let missing: Vec<&str> = list(sim, "missing").iter().filter_map(Value::as_str).collect();
    if !missing.is_empty() {
        out.push(toned(
            &format!("{} {} deleted workspace: {}", missing.len(), if missing.len() == 1 { "rule targets a" } else { "rules target" }, missing.join(", ")),
            "",
            2,
        ));
    }
    let claims = list(sim, "subjectClaims");
    if !claims.is_empty() {
        let lines: Vec<String> = claims.iter().map(|c| format!("{} — {} · {}", s(c, "name"), s(c, "type"), s(c, "value"))).collect();
        out.push(crate::kube::tabs::legend("Claims From That Sign-In, Redacted", &lines.join("\n")));
    }
    let affected = list(sim, "affected");
    let mut words = if affected.is_empty() {
        "Applying the rules now changes no one's access.".to_string()
    } else {
        format!("Applying the rules now changes {} {}:", affected.len(), if affected.len() == 1 { "person" } else { "people" })
    };
    let unread = n(sim, "unread");
    if unread > 0 {
        words += &format!(
            " {unread} linked {} no recorded groups and will be evaluated at their next sign-in.",
            if unread == 1 { "person has" } else { "people have" }
        );
    }
    let incomplete = n(sim, "incomplete");
    if incomplete > 0 {
        words += &format!(" {incomplete} last reported an incomplete group list, which is never treated as no groups.");
    }
    let lines: Vec<String> = affected
        .iter()
        .map(|x| {
            let d = &x["decision"];
            let mut l = s(x, "username").into_owned();
            if s(x, "before") != s(d, "role") {
                l += &format!(" {} → {}", s(x, "before"), s(d, "role"));
            }
            for a in list(d, "added").iter().filter_map(Value::as_str) {
                l += &format!("  + {a}");
            }
            for a in list(d, "removed").iter().filter_map(Value::as_str) {
                l += &format!("  − {a}");
            }
            if !s(d, "reason").is_empty() {
                l += &format!(" · {}", s(d, "reason"));
            }
            l
        })
        .collect();
    out.push(crate::kube::tabs::legend(&words, &lines.join("\n")));
    out
}

// ---- Actions --------------------------------------------------------------------------

fn data(app: &crate::App) -> Option<Value> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some(p.chart.clone().unwrap_or(Value::Null)) } else { None }).flatten()
}

fn reload(app: &crate::App) {
    app.ops_tab(5);
}

fn rule_add(app: &crate::App, p: &Value, extra: &Value) {
    let d = rule_draft();
    let conditions: Vec<Value> = list(&d, "conditions")
        .iter()
        .map(|c| {
            let values: Vec<String> =
                if s(c, "op") == "present" { vec![] } else { s(c, "values").split(',').map(|v| v.trim().to_string()).filter(|v| !v.is_empty()).collect() };
            json!({"claim": s(c, "claim"), "op": s(c, "op"), "values": values})
        })
        .collect();
    if s(&d, "group").trim().is_empty() && (conditions.is_empty() || !reports_claims(&s(p, "kind"))) {
        app.summary("Enter the group identifier.");
        return;
    }
    let body = json!({
        "providerId": p["id"], "effect": d["effect"], "group": s(&d, "group").trim(), "target": d["target"], "role": d["role"], "note": d["note"],
        "allowAdmin": s(&d, "target") == "instance" && s(&d, "role") == "admin" && d["allowAdmin"].as_bool() == Some(true),
        "conditions": conditions,
    });
    let _ = extra;
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("POST", "/api/authentication/mappings", &[], Some(body)).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => {
                edit(|st| {
                    st.rule = Value::Null;
                    st.sim = Value::Null;
                    st.versions = Value::Null;
                });
                app.summary(if s(&v, "status") == "pending" {
                    "Rule saved. It grants administrator, so it does nothing until another administrator approves it."
                } else {
                    "Rule saved. It applies at each person's next sign-in or sync, or when you apply the rules."
                });
                reload(app);
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

fn test_run(app: &crate::App, p: &Value) {
    let d = test_draft();
    let mut body = json!({"providerId": p["id"]});
    if !s(&d, "user").is_empty() {
        body["userId"] = d["user"].clone();
    } else {
        body["groups"] = json!(list(&d, "groups").iter().filter_map(Value::as_str).map(str::trim).filter(|x| !x.is_empty()).collect::<Vec<_>>());
        let text = list(&d, "claims").iter().filter_map(Value::as_str).collect::<Vec<_>>().join("\n");
        if !text.trim().is_empty() {
            match serde_json::from_str::<Value>(&text) {
                Ok(v) if v.is_object() => body["claims"] = v,
                Ok(_) => return fail(app, "Test claims must be a JSON object"),
                Err(_) => return fail(app, "Test claims are not valid JSON"),
            }
        }
    }
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("POST", "/api/authentication/mappings/simulate", &[], Some(body)).await;
        crate::on_ui(move |app, _| {
            edit(|st| {
                st.applied = Value::Null;
                match r {
                    Ok(v) => {
                        st.sim = v;
                        st.error.clear();
                    }
                    Err(e) => st.error = crate::pages::explain(&e),
                }
            });
            app.render();
        });
    });
}

fn fail(app: &crate::App, words: &str) {
    edit(|st| st.error = words.into());
    app.render();
}

fn apply(app: &crate::App, p: &Value) {
    let path = format!("{}/reconcile", wemanageit::path("/api/authentication/providers/{id}", &[("id", &s(p, "id"))]));
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("POST", &path, &[], None).await;
        crate::on_ui(move |app, _| {
            edit(|st| match r {
                Ok(v) => {
                    st.applied = if v.is_array() { v } else { json!([]) };
                    st.sim = Value::Null;
                    st.error.clear();
                }
                Err(e) => st.error = crate::pages::explain(&e),
            });
            reload(app);
        });
    });
}

fn load_versions(app: &crate::App, p: &Value) {
    let id = s(p, "id").into_owned();
    let Some(client) = app.client() else { return };
    app.rt.spawn(async move {
        let r = client.call("GET", "/api/authentication/mappings/versions", &[("provider", id.as_str())], None).await;
        crate::on_ui(move |app, _| match r {
            Ok(v) => {
                edit(|st| st.versions = if v.is_array() { v } else { json!([]) });
                app.render();
            }
            Err(e) => app.summary(crate::pages::explain(&e)),
        });
    });
}

/// Restore These Rules? asks first, as the web's.
pub fn restore_form(p: &Value, v: &Value) -> Form {
    let mut f = Form::new("idmap-restore", "Restore These Rules?", "POST", format!("/api/authentication/mappings/versions/{}/restore", n(v, "id")), vec![]);
    f.intro = format!(
        "{}'s rules are replaced with the {} rules saved after “{}”. Rules that grant administrator need approval again. Nothing is applied until the next sign-in, sync or apply.",
        s(p, "name"),
        list(v, "rules").len(),
        s(v, "reason")
    );
    f.submit = "Restore".into();
    f.done = "Restored.".into();
    f.saved = Some(|app| {
        edit(|st| st.versions = Value::Null);
        reload(app);
    });
    f
}

enum Change {
    Text(String),
    Tick,
    Pick(usize),
}

fn change(app: &crate::App, sid: &str, row: i32, how: Change) {
    let Some(extra) = data(app) else { return };
    let Some(p) = chosen(list(&extra, "providers")) else { return };
    let r = row.max(0) as usize;
    let (mut d, fields) = if sid == "idmap-rule" {
        let d = rule_draft();
        let f = rule_fields(&p, &extra, &d);
        (d, f)
    } else {
        let d = test_draft();
        let f = test_fields(&p, &extra, &d);
        (d, f)
    };
    let before = d.clone();
    let changed = match how {
        Change::Text(x) => draft::typed(&fields, &mut d, r, &x),
        Change::Tick => draft::ticked(&fields, &mut d, r),
        Change::Pick(i) => draft::picked(&fields, &mut d, r, i),
    };
    if !changed {
        return;
    }
    if sid == "idmap-rule" {
        // A new target starts at its usual role, as the web's.
        if d["target"] != before["target"] {
            d["role"] = json!(if s(&d, "target") == "instance" { "operator" } else { "viewer" });
            d["allowAdmin"] = json!(false);
        }
        edit(|st| st.rule = d);
    } else {
        edit(|st| st.test = d);
    }
    app.render();
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, item: i32) -> bool {
    if !sid.starts_with("idmap") && !id.starts_with("idmap") {
        return false;
    }
    let Some(extra) = data(app) else { return true };
    let Some(p) = chosen(list(&extra, "providers")) else { return true };
    let i = row.max(0) as usize;
    match (sid, id) {
        (_, "toggle") => change(app, sid, row, Change::Tick),
        (_, "idmap-history") => load_versions(app, &p),
        ("idmap-rules", "cell-button") if item == 3 => {
            if let Some(r) = list(&extra, "mappings").get(i) {
                let path = format!("/api/authentication/mappings/{}/approve", crate::search::encode(&s(r, "id")));
                app.request("POST", path, None, &format!("Approved: members of {} can now be granted administrator.", s(r, "group")));
            }
        }
        // Removing a rule stays in the browser.
        ("idmap-rules", "cell-button") => app.open_browser("/#Identity%20%26%20access?tab=mappings"),
        ("idmap-history", "cell-button") => {
            if let Some(v) = state().versions.as_array().and_then(|v| v.get(i)) {
                app.open_form(restore_form(&p, v));
            }
        }
        ("idmap-rule", "cell-button") => {
            // Remove Condition N by its column; the last adds one.
            let mut d = rule_draft();
            if let Some(c) = d["conditions"].as_array_mut() {
                let at = item.max(0) as usize;
                if at < c.len() {
                    c.remove(at);
                } else if c.len() < 5 {
                    c.push(json!({"claim": "", "op": "equals", "values": ""}));
                }
            }
            edit(|st| st.rule = d);
            app.render();
        }
        (_, "idmap-rule-add") => rule_add(app, &p, &extra),
        (_, "idmap-test-run") => test_run(app, &p),
        (_, "idmap-apply") => apply(app, &p),
        _ => {}
    }
    true
}

pub fn panel_pick(app: &crate::App, sid: &str, id: &str, i: i32) -> bool {
    if !sid.starts_with("idmap") {
        return false;
    }
    let row: i32 = id.trim_start_matches("row-").parse().unwrap_or(-1);
    if sid == "idmap-provider" {
        let Some(extra) = data(app) else { return true };
        if let Some(p) = ready(list(&extra, "providers")).get(i.max(0) as usize) {
            let id = s(p, "id").into_owned();
            edit(|st| *st = State { provider: id, ..State::default() });
            reload(app);
        }
        return true;
    }
    change(app, sid, row, Change::Pick(i.max(0) as usize));
    true
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) -> bool {
    if !sid.starts_with("idmap") {
        return false;
    }
    change(app, sid, row, Change::Text(text.to_string()));
    true
}

// ---- Demo -----------------------------------------------------------------------------

pub fn demo_extra(out: &mut Value) {
    out["me"] = json!("kim");
    out["mappings"] = json!([
        {"id": "m1", "effect": "allow", "group": "wemanageit_admin", "target": "instance", "targetName": "Instance role", "role": "admin", "status": "active",
         "createdBy": "kim", "createdAt": "2026-10-02T10:00:00Z", "approvedBy": "kyle", "conditions": [], "note": ""},
        {"id": "m2", "effect": "allow", "group": "platform", "target": "workspace:w1", "targetName": "Media", "role": "operator", "status": "active",
         "createdBy": "kyle", "createdAt": "2026-11-01T10:00:00Z", "conditions": [{"claim": "department", "op": "equals", "values": ["sre", "ops"]}], "note": "Platform team"},
        {"id": "m3", "effect": "allow", "group": "", "target": "instance", "targetName": "Instance role", "role": "admin", "status": "pending",
         "createdBy": "kyle", "createdAt": "2026-11-20T10:00:00Z", "conditions": [{"claim": "roles", "op": "contains", "values": ["breakglass"]}], "note": ""},
        {"id": "m4", "effect": "deny", "group": "contractors", "target": "instance", "targetName": "Instance role", "role": "viewer", "status": "active",
         "createdBy": "kyle", "createdAt": "2026-09-12T10:00:00Z", "conditions": [], "note": ""}
    ]);
    out["linked"] = json!([{"id": "u1", "username": "kim"}, {"id": "u2", "username": "kyle"}]);
    if let Some(p) = out["providers"].get_mut(0) {
        if p["directory"]["groups"].is_null() {
            p["directory"]["groups"] = json!("groups");
        }
    }
    if out["workspaces"].is_null() {
        out["workspaces"] = json!([{"id": "w1", "name": "Media"}, {"id": "w2", "name": "Payments"}]);
    }
    if out["teams"].is_null() {
        out["teams"] = json!([{"id": "grp1", "name": "Platform", "role": "operator"}, {"id": "grp2", "name": "Media team", "role": ""}]);
    }
}

/// The demo's history and test result (`identity~t:5+idmap-history`).
pub fn demo_state(which: &str) {
    match which {
        "history" => edit(|st| {
            st.versions = json!([
                {"id": 3, "reason": "Added a rule", "actor": "kim", "createdAt": "2026-11-20T10:00:00Z", "rules": [{}, {}, {}, {}]},
                {"id": 2, "reason": "Added a rule", "actor": "kyle", "createdAt": "2026-11-01T10:00:00Z", "rules": [{}, {}, {}]}
            ])
        }),
        "test" => edit(|st| {
            st.test = json!({"user": "", "groups": ["platform"], "claims": ["{\"department\": \"sre\"}"]});
            st.sim = json!({"subject": {"role": "", "workspaces": {"w1": "operator"}, "matched": [{"group": "platform"}], "denied": false, "capped": false, "problems": []},
                "affected": [{"userId": "u2", "username": "kyle", "before": "viewer", "decision": {"role": "viewer", "added": ["Media operator"], "removed": [], "reason": "platform"}}],
                "unread": 2, "incomplete": 0, "missing": [], "subjectClaims": null});
        }),
        "cond" => edit(|st| {
            let mut d = blank_rule();
            d["conditions"] = json!([{"claim": "department", "op": "equals", "values": "sre"}, {"claim": "email_verified", "op": "present", "values": ""}]);
            st.rule = d;
        }),
        _ => {}
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn says_rules_as_the_web() {
        assert_eq!(grant_words(&json!({"effect": "deny"})), "Deny all access from this provider");
        assert_eq!(grant_words(&json!({"effect": "allow", "target": "group:g1", "targetName": "Platform"})), "Member of Platform");
        assert_eq!(grant_words(&json!({"effect": "allow", "target": "instance", "targetName": "Instance role", "role": "admin"})), "Instance admin");
        assert_eq!(condition_words(&json!({"claim": "dept", "op": "equals", "values": ["a", "b"]})), "dept = a or b");
        assert_eq!(condition_words(&json!({"claim": "x", "op": "present"})), "x is present");
    }
}
