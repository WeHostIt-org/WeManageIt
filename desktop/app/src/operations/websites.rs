//! Websites: the sites WeManageIt publishes from Git, with their domains,
//! repository and where they run. The side panel lists each site's releases
//! newest first; Deploy Again (or Go Back To This Release) deploys one
//! again, for publishers. Editing content and assets, previews, drafts and
//! changes, the onboarding report and site settings stay in the browser.

use serde_json::{json, Value};

use super::catalog::{joined, list, s, side_pick, tag_cell, time, urlencode, Act, Items, Side, Spec, Tab};
use crate::rows::{cell, or_dash, row, title_case};
use crate::{TableCell, TableRow};

fn in_progress(r: &Value) -> bool {
    matches!(s(r, "state").as_ref(), "publishing" | "waiting" | "deploying")
}

/// Whether this site can deploy a release, and you may.
fn deployable(site: &Value) -> bool {
    s(site, "role") != "editor" && !s(site, "environmentId").is_empty() && !s(site, "container").is_empty() && !s(site, "image").is_empty()
}

fn site_cells(v: &Value, now: i64) -> Vec<TableCell> {
    vec![
        cell(s(v, "name").into_owned(), joined(v, "domains"), 0),
        cell(or_dash(&s(v, "repository")).to_string(), s(v, "branch").into_owned(), 0),
        cell(or_dash(&s(v, "environment")).to_string(), s(v, "container").into_owned(), 0),
        cell(title_case(&s(v, "role")), "", 0),
        cell(time(v, "updatedAt", now, ""), "", 0),
    ]
}

fn release_row(r: &Value, site: &Value, busy: bool, now: i64) -> TableRow {
    let st = s(r, "state");
    let mut c = tag_cell(&st, s(r, "error").into_owned());
    c.tone = match st.as_ref() {
        "live" => 1,
        "failed" => 3,
        "publishing" | "waiting" | "deploying" => 2,
        _ => 0,
    };
    let can = deployable(site) && !s(r, "commit").is_empty() && !in_progress(r) && !busy && st != "live";
    TableRow {
        button: if !can {
            "".into()
        } else if st == "replaced" {
            "Go Back".into()
        } else {
            "Deploy Again".into()
        },
        ..row(
            "ws-deploy",
            vec![
                cell(
                    or_dash(&s(r, "message")).to_string(),
                    format!("{} · {}", s(r, "commit").chars().take(8).collect::<String>(), or_dash(&s(r, "author"))),
                    0,
                ),
                c,
                cell(time(r, "createdAt", now, ""), "", 0),
            ],
        )
    }
}

fn site_side(v: &Value, now: i64) -> Side {
    let loaded = v.get("releases").is_some();
    let releases = list(v, "releases");
    let busy = releases.iter().any(in_progress);
    let live = releases.iter().find(|r| s(r, "state") == "live");
    let mut text = match live {
        Some(r) => {
            format!("{} runs {}, released {}.", or_dash(&s(v, "container")), s(r, "image").rsplit('/').next().unwrap_or(""), time(r, "updatedAt", now, ""))
        }
        None => "Every published change is one commit to the site's branch, then the image built from it.".to_string(),
    };
    if !deployable(v) {
        text.push_str(" Releases can be deployed again by publishers once the site has a server, container and image.");
    }
    Side {
        title: s(v, "name").into_owned(),
        columns: vec![("Release", 200.0), ("State", 100.0), ("Published", 110.0)],
        rows: releases.iter().map(|r| release_row(r, v, busy, now)).collect(),
        empty: if loaded { "Nothing published yet.".into() } else { "Loading releases…".into() },
        text,
        buttons: vec![],
    }
}

fn deploy(v: &Value) -> Option<String> {
    let r = side_pick(v, list(v, "releases").to_vec())?;
    (deployable(v) && !in_progress(&r)).then(|| format!("/api/websites/sites/{}/releases/{}/deploy", urlencode(&s(v, "id")), urlencode(&s(&r, "id"))))
}

const ACTS: &[Act] = &[Act {
    id: "ws-deploy",
    label: "Deploy Again",
    primary: false,
    method: "POST",
    path: deploy,
    body: |_| None,
    confirm: Some("Deploy this release to the site again?"),
    done: "Deploying the release.",
}];

pub static WEBSITES: Spec = Spec {
    slug: "sites",
    crumb: "Websites › Sites",
    title: "Sites",
    description: "Sites published from Git: their domains, repository, where they run and their releases.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/websites/sites",
        query: &[],
        items: Items::Auto,
        admin: false,
        columns: &[("Site", 240.0), ("Repository", 220.0), ("Runs On", 180.0), ("Your Role", 110.0), ("Updated", 130.0)],
        cells: site_cells,
        side: site_side,
        detail: Some("releases=/api/websites/sites/{id}/releases"),
        stats: None,
        toolbar: &[],
        acts: ACTS,
        empty: "No sites yet, or none shared with you.",
        body: None,
        chart: None,
        demo: || {
            json!([{"id": "s1", "name": "Family blog", "domains": ["blog.example.com"], "repository": "acme/blog", "branch": "main", "environmentId": "e1", "environment": "nas-01", "container": "blog", "image": "registry.lan/blog", "role": "publisher", "updatedAt": "2026-11-18T10:00:00Z",
                "releases": [{"id": "r3", "state": "live", "commit": "9c1e2a77f0", "message": "New post: winter garden", "author": "kyle", "image": "registry.lan/blog:9c1e2a7", "createdAt": "2026-11-18T10:00:00Z", "updatedAt": "2026-11-18T10:02:00Z"}, {"id": "r2", "state": "replaced", "commit": "41aa0e2b9d", "message": "Fix the menu", "author": "kim", "createdAt": "2026-11-12T10:00:00Z"}]}])
        },
    }],
    web: "/#Sites",
    live: "",
    hint: "Content, assets, previews, changes, the onboarding report and site settings are in the browser",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn deploys_the_picked_release() {
        let mut site = (WEBSITES.tabs[0].demo)()[0].clone();
        site["sideRow"] = 1.into();
        assert_eq!(deploy(&site).as_deref(), Some("/api/websites/sites/s1/releases/r2/deploy"));
        site["role"] = "editor".into();
        assert_eq!(deploy(&site), None);
    }
}
