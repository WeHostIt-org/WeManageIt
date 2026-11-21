//! The web's Filters panel (FilterBar) inside Saved Stacks: check groups
//! with their counts, selects, Show Only and Group by Server. Each change
//! applies at once.

use serde_json::Value;
use slint::{ModelRc, SharedString, VecModel};

use super::{env_name, Choice, Filters, View};
use crate::StkFilter;

fn s(v: &Value, k: &str) -> String {
    v[k].as_str().unwrap_or_default().to_string()
}

/// One group of the panel: what it sets, its options (value, label,
/// count), and whether it is checks (0), a select (1) or one check (2).
pub struct Group {
    pub key: &'static str,
    pub legend: &'static str,
    pub kind: i32,
    pub options: Vec<(String, String, Option<usize>)>,
}

/// Values with how many Stacks have each, sorted, those with none left out.
fn counted(values: Vec<String>) -> Vec<(String, String, Option<usize>)> {
    let mut out: Vec<(String, String, Option<usize>)> = vec![];
    for v in values.into_iter().filter(|v| !v.is_empty()) {
        match out.iter_mut().find(|o| o.0 == v) {
            Some(o) => o.2 = o.2.map(|n| n + 1),
            None => out.push((v.clone(), v, Some(1))),
        }
    }
    out.sort_by_key(|a| a.0.to_lowercase());
    out
}

fn fixed(list: &[(&str, &str)]) -> Vec<(String, String, Option<usize>)> {
    list.iter().map(|(a, b)| (a.to_string(), b.to_string(), None)).collect()
}

pub fn groups(v: &View) -> Vec<Group> {
    let mut out =
        vec![Group { key: "servers", legend: "Server", kind: 0, options: counted(v.stacks.iter().map(|x| env_name(v, &s(x, "environmentId"))).collect()) }];
    // Status and Source, in the web's order, with counts, none left out
    // that no Stack has.
    let state_of =
        |x: &Value| v.status.iter().find(|st| st["id"] == x["id"]).map(|st| s(st, "state")).filter(|st| !st.is_empty()).unwrap_or_else(|| "unknown".into());
    let ordered = |keys: &[(&str, &str)], of: &dyn Fn(&Value) -> String| -> Vec<(String, String, Option<usize>)> {
        keys.iter().map(|(k, l)| (k.to_string(), l.to_string(), Some(v.stacks.iter().filter(|x| of(x) == *k).count()))).filter(|o| o.2 > Some(0)).collect()
    };
    out.push(Group {
        key: "states",
        legend: "Status",
        kind: 0,
        options: ordered(&[("running", "Running"), ("partial", "Partly Running"), ("stopped", "Stopped"), ("unknown", "Unknown")], &state_of),
    });
    let source_of = |x: &Value| x["configuration"]["source"].as_str().unwrap_or("editor").to_string();
    out.push(Group {
        key: "sources",
        legend: "Source",
        kind: 0,
        options: ordered(&[("editor", "Editor"), ("host", "Host Files"), ("git", "Git")], &source_of),
    });
    let git: Vec<&Value> = v.stacks.iter().filter(|x| x["configuration"]["source"] == "git").collect();
    if !git.is_empty() {
        let repos = counted(
            git.iter()
                .map(|x| v.repos.iter().find(|r| r["id"] == x["configuration"]["git"]["repositoryId"]).map(|r| s(r, "name")).unwrap_or_default())
                .collect(),
        );
        let branches = counted(git.iter().map(|x| s(&x["configuration"]["git"], "branch")).collect());
        let any = |l: Vec<(String, String, Option<usize>)>| -> Vec<(String, String, Option<usize>)> {
            let mut o = vec![(String::new(), "Any".to_string(), None)];
            o.extend(l.into_iter().map(|(a, b, _)| (a, b, None)));
            o
        };
        out.push(Group { key: "repo", legend: "Git Repository", kind: 1, options: any(repos) });
        out.push(Group { key: "branch", legend: "Git Branch", kind: 1, options: any(branches) });
    }
    out.push(Group { key: "auto", legend: "Auto Update", kind: 1, options: fixed(&[("", "Any"), ("on", "On"), ("off", "Off")]) });
    let mut only = vec![];
    if !git.is_empty() {
        only.extend(fixed(&[("behind", "Git Behind"), ("drifted", "Drifted from Git")]));
    }
    only.extend(fixed(&[("updates", "Image Updates Available"), ("webhook", "Webhook On")]));
    out.push(Group { key: "only", legend: "Show Only", kind: 0, options: only });
    let tags =
        counted(v.resources.iter().flat_map(|r| r["tags"].as_array().cloned().unwrap_or_default()).filter_map(|t| t.as_str().map(str::to_string)).collect());
    if !tags.is_empty() {
        out.push(Group { key: "tags", legend: "Tag", kind: 0, options: tags });
    }
    out.push(Group {
        key: "deploy",
        legend: "Last Deploy",
        kind: 1,
        options: fixed(&[("", "Any"), ("succeeded", "Succeeded"), ("failed", "Failed"), ("never", "Never")]),
    });
    out.push(Group {
        key: "within",
        legend: "Deployed Within",
        kind: 1,
        options: fixed(&[("", "Any Time"), ("1", "1 Day"), ("7", "7 Days"), ("30", "30 Days")]),
    });
    out.push(Group { key: "group", legend: "Group by Server", kind: 2, options: fixed(&[("group", "Group by Server")]) });
    out
}

fn list(f: &Filters, key: &str) -> Vec<String> {
    match key {
        "servers" => f.servers.clone(),
        "states" => f.states.clone(),
        "sources" => f.sources.clone(),
        "tags" => f.tags.clone(),
        "only" => [("behind", f.behind), ("drifted", f.drifted), ("updates", f.updates), ("webhook", f.webhook)]
            .iter()
            .filter(|(_, b)| *b)
            .map(|(k, _)| k.to_string())
            .collect(),
        _ => vec![],
    }
}

fn value(f: &Filters, key: &str) -> String {
    match key {
        "repo" => f.repo.clone(),
        "branch" => f.branch.clone(),
        "auto" => f.auto.clone(),
        "deploy" => f.deploy.clone(),
        "within" => f.within.clone(),
        _ => String::new(),
    }
}

/// The panel's rows for the page.
pub fn model(v: &View, c: &Choice) -> ModelRc<StkFilter> {
    let rows: Vec<StkFilter> = groups(v)
        .iter()
        .map(|g| {
            let on = list(&c.filters, g.key);
            let chosen = value(&c.filters, g.key);
            StkFilter {
                legend: g.legend.into(),
                kind: g.kind,
                labels: ModelRc::new(VecModel::from(g.options.iter().map(|o| SharedString::from(o.1.as_str())).collect::<Vec<_>>())),
                counts: ModelRc::new(VecModel::from(
                    g.options.iter().map(|o| o.2.map(|n| n.to_string()).unwrap_or_default().into()).collect::<Vec<SharedString>>(),
                )),
                on: ModelRc::new(VecModel::from(g.options.iter().map(|o| if g.kind == 2 { c.group } else { on.contains(&o.0) }).collect::<Vec<_>>())),
                chosen: g.options.iter().position(|o| o.0 == chosen).unwrap_or(0) as i32,
            }
        })
        .collect();
    ModelRc::new(VecModel::from(rows))
}

/// A check of group `g`, option `i`, turned on or off.
pub fn check(v: &View, c: &mut Choice, g: usize, i: usize, on: bool) {
    let gs = groups(v);
    let Some(gr) = gs.get(g) else { return };
    let Some(o) = gr.options.get(i) else { return };
    let f = &mut c.filters;
    let set = |l: &mut Vec<String>| {
        l.retain(|x| *x != o.0);
        if on {
            l.push(o.0.clone());
        }
    };
    match gr.key {
        "servers" => set(&mut f.servers),
        "states" => set(&mut f.states),
        "sources" => set(&mut f.sources),
        "tags" => set(&mut f.tags),
        "only" => match o.0.as_str() {
            "behind" => f.behind = on,
            "drifted" => f.drifted = on,
            "updates" => f.updates = on,
            _ => f.webhook = on,
        },
        "group" => c.group = on,
        _ => {}
    }
}

/// A select of group `g` set to option `i`.
pub fn pick(v: &View, c: &mut Choice, g: usize, i: usize) {
    let gs = groups(v);
    let Some(gr) = gs.get(g) else { return };
    let x = gr.options.get(i).map(|o| o.0.clone()).unwrap_or_default();
    let f = &mut c.filters;
    match gr.key {
        "repo" => f.repo = x,
        "branch" => f.branch = x,
        "auto" => f.auto = x,
        "deploy" => f.deploy = x,
        "within" => f.within = x,
        _ => {}
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn counts_and_sets_as_the_web() {
        let v = super::super::demo(crate::operations::now());
        let gs = groups(&v);
        let server = &gs[0];
        assert_eq!(server.options.iter().map(|o| (o.0.as_str(), o.2)).collect::<Vec<_>>(), vec![("media-02", Some(1)), ("nas-01", Some(2))]);
        let source = gs.iter().find(|g| g.key == "sources").unwrap();
        assert_eq!(source.options.iter().map(|o| o.1.as_str()).collect::<Vec<_>>(), vec!["Editor", "Git"]);
        let mut c = Choice::default();
        check(&v, &mut c, 0, 1, true);
        assert_eq!(c.filters.servers, vec!["nas-01"]);
        let only = gs.iter().position(|g| g.key == "only").unwrap();
        check(&v, &mut c, only, 0, true);
        assert!(c.filters.behind);
        let auto = gs.iter().position(|g| g.key == "auto").unwrap();
        pick(&v, &mut c, auto, 1);
        assert_eq!(c.filters.auto, "on");
        check(&v, &mut c, gs.len() - 1, 0, true);
        assert!(c.group);
    }
}
