//! Fleets: the group editor and a group's access, as the web's dialogs.
//!
//! A group's variables never reach the app, so the desktop edits only
//! groups without variables (sending none keeps none); a group with
//! variables, and the deployment, Edge job and policy editors (a Compose
//! definition, a script, a rule set with its test pane), open in the web
//! view.

use serde_json::{json, Value};
use wmi_desktop_core::fleets::FleetGroup;

use super::{Field, Form, Kind};

/// An environment the group can include: (id, name, agent-managed).
pub type Env = (String, String, bool);

const PURPOSES: [(&str, &str); 5] = [
    ("stage", "Stage (dev, staging, production)"),
    ("customer", "Customer"),
    ("site", "Site or location"),
    ("business-unit", "Business unit"),
    ("other", "Other"),
];

fn pairs(list: &[(&str, &str)]) -> Vec<(String, String)> {
    list.iter().map(|(v, l)| (v.to_string(), l.to_string())).collect()
}

/// New Group, or Edit Group for `g` (which has no variables).
pub fn group_form(envs: &[Env], g: Option<&FleetGroup>) -> Form {
    let (method, path, title) = match g {
        Some(g) => ("PUT", format!("/api/fleets/groups/{}", g.id), "Edit Group"),
        None => ("POST", "/api/fleets/groups".to_string(), "New Group"),
    };
    let mut purpose = Field::new("purpose", "Segments by", Kind::Select(pairs(&PURPOSES)));
    let mut kind = Field::new("kind", "Kind", Kind::Choice(pairs(&[("environment", "Environment group"), ("edge", "Edge group (agent-managed servers)")])));
    let mut mode = Field::new("matchMode", "Match", Kind::Select(pairs(&[("any", "Any of the tags"), ("all", "All of the tags")])));
    let mut include = Field::new("environmentIds", "Also include", Kind::Checks(envs.iter().map(|(id, name, _)| (id.clone(), name.clone())).collect()));
    let mut name = Field::text("name", "Name").required();
    let mut description = Field::text("description", "Description");
    let mut tags = Field::text("matchTags", "Match tags")
        .placeholder("production, eu")
        .hint("Environments with these tags join automatically. Tags stay a separate feature.");
    if let Some(g) = g {
        name.value = g.name.clone();
        description.value = g.description.clone();
        tags.value = g.match_tags.join(", ");
        purpose.choose(&g.purpose);
        kind.choose(&g.kind);
        mode.choose(if g.match_mode.is_empty() { "any" } else { &g.match_mode });
        include.picked = envs.iter().map(|(id, _, _)| g.environment_ids.contains(id)).collect();
    }
    if envs.is_empty() {
        include.hint = "No environments to choose yet.".into();
    }
    let mut f = Form::new("fl-group", title, method, path, vec![name, purpose, kind, description, tags, mode, include]);
    f.data = json!(envs.iter().filter(|e| e.2).map(|e| e.0.clone()).collect::<Vec<_>>());
    f.base = json!({"variables": {}, "version": g.map_or(0, |g| g.version)});
    f.editing = g.is_some();
    f.submit = "Save Group".into();
    f.adjust = edge_only;
    f.shape = |_, b| {
        let tags: Vec<Value> = b["matchTags"].as_str().unwrap_or_default().split(',').map(str::trim).filter(|t| !t.is_empty()).map(|t| json!(t)).collect();
        b["matchTags"] = Value::Array(tags);
    };
    f.done = "Group saved.".into();
    f
}

/// An Edge group holds agent-managed servers only: the others go from
/// Also include.
fn edge_only(f: &mut Form) {
    let edge = f.fields.iter().find(|x| x.key == "kind").map(|x| x.choice() == "edge").unwrap_or(false);
    let agents: Vec<String> = f.data.as_array().into_iter().flatten().filter_map(Value::as_str).map(str::to_string).collect();
    if let Some(x) = f.fields.iter_mut().find(|x| x.key == "environmentIds") {
        if let Kind::Checks(o) = &x.kind {
            let o = o.clone();
            for (i, (id, _)) in o.iter().enumerate() {
                if edge && !agents.contains(id) {
                    x.picked[i] = false;
                }
            }
        }
    }
}

/// A person who can be given access: (user id, name, platform role).
pub type Person = (String, String, String);

/// Access to a group: Viewer or Operator for each person who is not an
/// administrator.
pub fn access_form(g: &FleetGroup, people: &[Person]) -> Form {
    let roles = pairs(&[("", "None"), ("viewer", "Viewer"), ("operator", "Operator")]);
    let others: Vec<&Person> = people.iter().filter(|p| p.2 != "admin").collect();
    let mut fields = vec![Field::new(
        "",
        "Access covers every environment in the group. Operators deploy fleet deployments, run Edge jobs and deploy catalog applications there; viewers see them. Platform viewers never operate, whatever is chosen here. Administrators always have full access.",
        Kind::Note,
    )];
    for p in &others {
        let mut x = Field::new("", &p.1, Kind::Select(roles.clone())).hint(&format!("Platform role: {}", p.2));
        if let Some(a) = g.access.iter().find(|a| a.username == p.1) {
            x.choose(&a.role);
        }
        fields.push(x);
    }
    let mut f = Form::new("fl-access", &format!("Access to {}", g.name), "PUT", format!("/api/fleets/groups/{}/access", g.id), fields);
    f.data = json!(others.iter().map(|p| p.0.clone()).collect::<Vec<_>>());
    f.editing = true;
    f.submit = "Save Access".into();
    f.shape = |f, b| {
        let ids: Vec<&str> = f.data.as_array().into_iter().flatten().filter_map(Value::as_str).collect();
        let grants: Vec<Value> = f
            .fields
            .iter()
            .filter(|x| matches!(x.kind, Kind::Select(_)))
            .zip(ids)
            .filter(|(x, _)| !x.choice().is_empty())
            .map(|(x, id)| json!({"userId": id, "role": x.choice()}))
            .collect();
        *b = json!({ "grants": grants });
    };
    f.done = "Access saved.".into();
    f
}

#[cfg(test)]
mod tests {
    use super::*;
    use wmi_desktop_core::fleets::GroupAccess;

    fn envs() -> Vec<Env> {
        vec![("e1".into(), "docker-01".into(), false), ("a1".into(), "edge-ber-1".into(), true)]
    }

    #[test]
    fn new_group_body_matches_the_web() {
        let mut f = group_form(&envs(), None);
        f.field("name").unwrap().value = "Edge sites".into();
        f.field("matchTags").unwrap().value = "edge, eu ,".into();
        f.field("environmentIds").unwrap().picked = vec![true, true];
        f.field("kind").unwrap().choose("edge");
        (f.adjust)(&mut f);
        assert!(f.check());
        let b = f.body();
        assert_eq!(b["matchTags"], json!(["edge", "eu"]));
        assert_eq!(b["environmentIds"], json!(["a1"]), "an Edge group keeps agent servers only");
        assert_eq!(b["variables"], json!({}));
        assert_eq!(b["purpose"], "stage");
        assert_eq!((f.method, f.path.as_str()), ("POST", "/api/fleets/groups"));
    }

    #[test]
    fn access_sends_grants_by_user_id() {
        let g = FleetGroup {
            id: "g1".into(),
            name: "Lab".into(),
            access: vec![GroupAccess { username: "alex".into(), role: "operator".into() }],
            ..Default::default()
        };
        let people =
            vec![("u0".into(), "kyle".into(), "admin".into()), ("u1".into(), "alex".into(), "operator".into()), ("u2".into(), "sam".into(), "viewer".into())];
        let f = access_form(&g, &people);
        assert_eq!(f.body(), json!({"grants": [{"userId": "u1", "role": "operator"}]}));
        assert_eq!(f.path, "/api/fleets/groups/g1/access");
    }
}
