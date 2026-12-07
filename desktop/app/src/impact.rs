//! The web's ImpactGate and ChangeGateNotice inside a native confirmation:
//! what else the operation affects (POST /api/inventory/impact), the
//! friction the impact policy asks for (typing the target's name, a
//! reason), and what a change freeze would do to it (POST
//! /api/changes/check). A missing impact never blocks the action.

use serde_json::{json, Value};

use crate::forms::{Field, Form, Kind};
use crate::App;

const TYPED: &str = "_impact_typed";
const REASON: &str = "_impact_reason";

fn note(key: &'static str, label: &str, hint: &str) -> Field {
    let mut f = Field::new(key, label, Kind::Note);
    f.hint = hint.into();
    f
}

/// The rows a confirmation starts with, while the impact is read.
pub fn fields() -> Vec<Field> {
    vec![note("_impact", "", "Checking what this affects…")]
}

/// Whether the confirmation may be pressed: the name typed and a reason
/// given when the policy asks for them.
pub fn ready(f: &Form) -> bool {
    let name = f.data["impactName"].as_str().unwrap_or_default();
    let typed = f.fields.iter().find(|x| x.label.starts_with("Type ") && x.label.ends_with(" to confirm"));
    let reason = f.fields.iter().find(|x| x.label == "Reason (recorded)");
    typed.is_none_or(|t| t.value == name) && reason.is_none_or(|r| !r.value.trim().is_empty())
}

fn names(list: &Value) -> String {
    let items: Vec<&Value> = list.as_array().map(|a| a.iter().collect()).unwrap_or_default();
    let out: Vec<String> = items
        .iter()
        .take(6)
        .map(|i| {
            let n = i["name"].as_str().unwrap_or_default().to_string();
            match i["criticality"].as_i64() {
                Some(c) if c > 0 => format!("{n} (C{c})"),
                _ => n,
            }
        })
        .collect();
    let mut s = out.join(", ");
    if items.len() > 6 {
        s.push_str(&format!(" and {} more", items.len() - 6));
    }
    s
}

/// The impact's rows, as the web's ImpactSummary (None: unavailable).
pub fn rows(impact: Option<&Value>, name: &str) -> Vec<Field> {
    let Some(i) = impact else {
        return vec![note("_impact", "", "Impact unavailable.")];
    };
    let groups = [
        ("Down", "down"),
        ("Interrupted", "interrupted"),
        ("Reduced capacity", "reduced"),
        ("At risk", "atRisk"),
        ("Unprotected", "unprotected"),
        ("Will alert", "willAlert"),
        ("Provisioned by", "provisionedBy"),
    ];
    let hidden = i["hidden"].as_i64().unwrap_or(0);
    let crit = i["highestCriticality"].as_i64().unwrap_or(0);
    let mut heading = "Impact".to_string();
    if (1..=4).contains(&crit) {
        heading.push_str(&format!("   ⚠ criticality {crit} · {} involved", crate::inventory::CRITICALITY[crit as usize]));
    }
    let empty = groups.iter().all(|(_, k)| i[*k].as_array().is_none_or(|a| a.is_empty())) && hidden == 0;
    let mut out = vec![note("_impact", &heading, if empty { "Nothing else in the inventory depends on this." } else { "" })];
    for (label, k) in groups {
        let n = i[k].as_array().map_or(0, |a| a.len());
        if n > 0 {
            out.push(note("_impact", &format!("{label} ({n})"), &names(&i[k])));
        }
    }
    let mut more = vec![];
    if hidden > 0 {
        more.push(format!("+ {hidden} more you cannot see"));
    }
    let strs = |v: &Value, k: &str| -> Vec<String> {
        v[k].as_array().into_iter().flatten().filter_map(|x| x.as_str().or(x["name"].as_str()).map(String::from)).collect()
    };
    let owners = strs(i, "owners");
    let incidents: Vec<String> = i["incidents"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|x| x["number"].as_i64().map(|n| n.to_string()).or(x["number"].as_str().map(String::from)))
        .collect();
    if !owners.is_empty() || !incidents.is_empty() {
        let mut l = String::new();
        if !owners.is_empty() {
            l.push_str(&format!("Owners: {}", owners.join(", ")));
            let on_call = strs(i, "onCall");
            if !on_call.is_empty() {
                l.push_str(&format!(" (on call: {})", on_call.join(", ")));
            }
        }
        if !incidents.is_empty() {
            l.push_str(&format!(" · Open incidents: {}", incidents.join(", ")));
        }
        more.push(l);
    }
    let maintenance = strs(i, "maintenance");
    if !maintenance.is_empty() {
        more.push(format!("Maintenance: {}", maintenance.join(", ")));
    }
    let changes: Vec<String> = i["recentChanges"]
        .as_array()
        .into_iter()
        .flatten()
        .take(3)
        .map(|c| {
            let at = crate::imageupdates::local(c["at"].as_str().unwrap_or_default(), wmi_desktop_platform::utc_offset_minutes() as i64).1;
            format!("{} {} {at}", c["assetName"].as_str().unwrap_or_default(), c["change"].as_str().unwrap_or_default()).trim().to_string()
        })
        .collect();
    if !changes.is_empty() {
        more.push(format!("Recent changes: {}", changes.join("; ")));
    }
    if i["incomplete"] == true {
        more.push("The analysis stopped at its depth or size limit; there may be more.".into());
    }
    if !more.is_empty() {
        out.push(note("_impact", "", &more.join("\n")));
    }
    // The web draws the impact in a box.
    let n = out.len();
    for (k, f) in out.iter_mut().enumerate() {
        f.frame = match (k == 0, k + 1 == n) {
            (true, true) => 4,
            (true, false) => 1,
            (false, true) => 3,
            _ => 2,
        };
    }
    if i["policy"]["typedConfirmation"].as_bool().unwrap_or(false) || i["policy"]["typedConfirmation"].as_i64().unwrap_or(0) > 0 {
        out.push(Field::text(TYPED, &format!("Type {name} to confirm")));
    }
    if i["policy"]["requireReason"].as_bool().unwrap_or(false) {
        out.push(Field::text(REASON, "Reason (recorded)"));
    }
    out
}

/// The change gate's words, as the web's ChangeGateNotice (None: allowed
/// or not known).
pub fn gate(d: &Value) -> Option<String> {
    let outcome = d["outcome"].as_str().unwrap_or("allow");
    if outcome == "allow" {
        return None;
    }
    let reason = d["reason"].as_str().unwrap_or_default();
    let tail = match outcome {
        "block" if d["canOverride"] == true => " You may override it with a reason when you confirm.",
        "block" => " It will be refused.",
        "approval" => " Confirming asks for an approval first; start it again once approved.",
        _ => "",
    };
    Some(format!("❄ {reason}.{tail}"))
}

impl App {
    /// Reads the impact of `route` (method, path) and the change gate of
    /// `kind` for `stacks`, then puts them into the open form titled
    /// `title` in place of its `_impact` rows.
    pub(crate) fn impact_load(&self, title: String, route: (&str, String), name: String, kind: String, stacks: Vec<String>) {
        let body = json!({"route": {"method": route.0, "path": route.1}});
        let kinds = if kind.is_empty() { vec![] } else { vec![kind] };
        self.impact_read(title, body, name, kinds, stacks);
    }

    /// [`App::impact_load`] for any impact request (a route, or targets
    /// with an operation as a batch asks) and the change gate of each of
    /// `kinds` (a restart is a stop and a start).
    pub(crate) fn impact_read(&self, title: String, body: Value, name: String, kinds: Vec<String>, stacks: Vec<String>) {
        let Some(client) = self.client() else {
            self.impact_put(&title, None, &[], &name);
            return;
        };
        self.rt.spawn(async move {
            let checks = futures_util::future::join_all(kinds.iter().map(|k| {
                let check = json!({"kind": k, "servers": [], "stacks": stacks});
                let client = client.clone();
                async move { client.call("POST", "/api/changes/check", &[], Some(check)).await.ok() }
            }));
            let (i, d) = futures_util::future::join(
                tokio::time::timeout(std::time::Duration::from_secs(2), client.call("POST", "/api/inventory/impact", &[], Some(body))),
                checks,
            )
            .await;
            let i = i.ok().and_then(|r| r.ok());
            let d: Vec<Value> = d.into_iter().flatten().collect();
            crate::on_ui(move |app, _| app.impact_put(&title, i.as_ref(), &d, &name));
        });
    }

    pub(crate) fn impact_put(&self, title: &str, impact: Option<&Value>, decisions: &[Value], name: &str) {
        {
            let mut slot = self.form.borrow_mut();
            let Some(f) = slot.as_mut() else { return };
            if f.title != title {
                return;
            }
            let at = f.fields.iter().position(|x| x.key == "_impact").unwrap_or(f.fields.len());
            f.fields.retain(|x| x.key != "_impact" && x.key != "_gate");
            let mut add = rows(impact, name);
            for g in decisions.iter().filter_map(gate) {
                add.push(note("_gate", "", &g));
            }
            f.fields.splice(at.min(f.fields.len())..at.min(f.fields.len()), add);
            f.data["impactName"] = json!(name);
        }
        self.form_paint(true);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_the_impact_as_the_web() {
        let i = json!({
            "down": [{"id": "a", "name": "web", "criticality": 2}], "interrupted": [], "reduced": [], "atRisk": [],
            "unprotected": [], "willAlert": [], "provisionedBy": [], "hidden": 1, "highestCriticality": 2,
            "owners": [{"name": "Ops"}], "onCall": ["sam"], "incidents": [], "maintenance": [], "recentChanges": [],
            "incomplete": false, "policy": {"typedConfirmation": true, "requireReason": false}
        });
        let r = rows(Some(&i), "media");
        assert_eq!(r[0].label, "Impact   ⚠ criticality 2 · High involved");
        assert_eq!(r[1].label, "Down (1)");
        assert_eq!(r[1].hint, "web (C2)");
        assert!(r[2].hint.contains("+ 1 more you cannot see"));
        assert!(r[2].hint.contains("Owners: Ops (on call: sam)"));
        assert_eq!(r.last().map(|x| x.label.as_str()), Some("Type media to confirm"));
        let empty = json!({"down": [], "hidden": 0, "policy": {}});
        assert_eq!(rows(Some(&empty), "x")[0].hint, "Nothing else in the inventory depends on this.");
        assert_eq!(rows(None, "x")[0].hint, "Impact unavailable.");
        assert_eq!(gate(&json!({"outcome": "allow"})), None);
        assert_eq!(gate(&json!({"outcome": "block", "reason": "Freeze", "canOverride": false})).as_deref(), Some("❄ Freeze. It will be refused."));
    }
}
