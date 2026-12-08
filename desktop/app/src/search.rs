//! Ctrl/⌘K search (the top bar's box in mockup 03): results from
//! `/api/search`, grouped by type, under the box. Servers, containers and
//! Compose stacks open here; everything else opens in the browser, as the
//! desktop app has no page for it yet.

use std::rc::Rc;
use std::time::Duration;

use slint::{ComponentHandle, ModelRc, VecModel};

use wmi_desktop_core::models::Environment;

use crate::{on_ui, App, AppState, AppWindow, SearchRow, Section};

/// Typing settles for this long before the app asks the server.
const PAUSE: Duration = Duration::from_millis(180);

/// One result the panel can open.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Hit {
    pub kind: String,
    pub id: String,
    pub name: String,
    pub environment_id: String,
    pub container: String,
}

pub fn wire(app: &Rc<App>, ui: &AppWindow) {
    let s = ui.global::<AppState>();
    let a = app.clone();
    s.on_search_edited(move |text| a.search_edited(text.to_string()));
    let a = app.clone();
    s.on_search_open_row(move |i, browser| a.search_open(i, browser));
}

/// The panel's rows for an `/api/search` answer: each group's label, then
/// its hits, with what the level of detail shows (searchdetail.rs). Hits
/// are numbered in order for the selection.
pub fn rows(answer: &serde_json::Value) -> (Vec<SearchRow>, Vec<Hit>) {
    let set = crate::searchdetail::shown(&crate::searchdetail::prefs());
    rows_with(answer, &set, &crate::searchdetail::types())
}

pub fn rows_with(answer: &serde_json::Value, set: &std::collections::BTreeSet<String>, types: &serde_json::Value) -> (Vec<SearchRow>, Vec<Hit>) {
    let text = |v: &serde_json::Value, k: &str| v.get(k).and_then(serde_json::Value::as_str).unwrap_or_default().to_string();
    let mut rows = Vec::new();
    let mut hits = Vec::new();
    for group in answer.get("groups").and_then(serde_json::Value::as_array).into_iter().flatten() {
        let list = group.get("hits").and_then(serde_json::Value::as_array).cloned().unwrap_or_default();
        if list.is_empty() {
            continue;
        }
        let more = group.get("more").and_then(serde_json::Value::as_bool).unwrap_or(false);
        let label = text(group, "label");
        rows.push(SearchRow {
            header: true,
            title: label.into(),
            detail: if more { "More in the browser".into() } else { Default::default() },
            index: -1,
            ..Default::default()
        });
        for h in list {
            let nav = h.get("nav").cloned().unwrap_or_default();
            let hit = Hit {
                kind: text(&h, "type"),
                id: text(&h, "id"),
                name: text(&h, "name"),
                environment_id: text(&nav, "environmentId"),
                container: text(&nav, "container"),
            };
            rows.push(crate::searchdetail::hit_row(&h, set, types, hits.len() as i32, opens_here(&hit)));
            hits.push(hit);
        }
    }
    (rows, hits)
}

/// Whether the app has a page for a hit; the rest open in the browser.
pub fn opens_here(h: &Hit) -> bool {
    match h.kind.as_str() {
        "server" | "stack" => true,
        "container" => !h.environment_id.is_empty(),
        _ => false,
    }
}

impl App {
    fn search_edited(&self, text: String) {
        let generation = self.search_generation.get() + 1;
        self.search_generation.set(generation);
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let q = text.trim().to_string();
        if q.is_empty() {
            s.set_search_open(false);
            s.set_search_rows(ModelRc::default());
            self.search_hits.borrow_mut().clear();
            return;
        }
        s.set_search_open(true);
        s.set_search_status("Searching…".into());
        self.search_timer.start(slint::TimerMode::SingleShot, PAUSE, move || {
            if let Some(app) = crate::APP.with(|a| a.borrow().clone()) {
                app.search_now(generation, q.clone());
            }
        });
    }

    fn search_now(&self, generation: u64, q: String) {
        let Some(client) = self.client() else { return };
        let detail = crate::searchdetail::query(&crate::searchdetail::prefs());
        self.rt.spawn(async move {
            let mut params: Vec<(&str, &str)> = vec![("q", &q)];
            params.extend(detail.iter().map(|(k, v)| (*k, v.as_str())));
            let answer = client.call("GET", "/api/search", &params, None).await;
            on_ui(move |app, ui| {
                // A newer query has been typed since.
                if app.search_generation.get() != generation {
                    return;
                }
                let s = ui.global::<AppState>();
                match answer {
                    Ok(answer) => {
                        let (rows, hits) = rows(&answer);
                        let rebuilding = answer.get("rebuilding").and_then(serde_json::Value::as_bool).unwrap_or(false);
                        s.set_search_status(
                            match (hits.is_empty(), rebuilding) {
                                (true, true) => "No matches yet: the search index is being rebuilt.",
                                (true, false) => "No matches.",
                                _ => "",
                            }
                            .into(),
                        );
                        s.set_search_hit_count(hits.len() as i32);
                        *app.search_hits.borrow_mut() = hits;
                        s.set_search_rows(ModelRc::new(VecModel::from(rows)));
                        s.set_search_selected(0);
                    }
                    Err(e) => {
                        app.search_hits.borrow_mut().clear();
                        s.set_search_rows(ModelRc::default());
                        s.set_search_status(crate::pages::explain(&e).into());
                    }
                }
            });
        });
    }

    /// Asks again with the same words, after the level of detail changed.
    pub(crate) fn search_again(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let q = ui.global::<AppState>().get_search_text().trim().to_string();
        if q.is_empty() {
            return;
        }
        let generation = self.search_generation.get() + 1;
        self.search_generation.set(generation);
        self.search_now(generation, q);
    }

    /// Enter or a click opens a hit; Ctrl+Enter (browser) opens the full
    /// search page in the browser. -1 is no hit: the search page.
    fn search_open(&self, index: i32, browser: bool) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        let q = s.get_search_text().to_string();
        let hit = usize::try_from(index).ok().and_then(|i| self.search_hits.borrow().get(i).cloned());
        s.set_search_open(false);
        let Some(hit) = hit else {
            if !q.trim().is_empty() {
                self.open_browser(&format!("/search?q={}", encode(q.trim())));
            }
            return;
        };
        // Ranks the person's own results, as the web app does.
        if let Some(client) = self.client() {
            let body = serde_json::json!({"type": hit.kind, "id": hit.id});
            self.rt.spawn(async move {
                let _ = client.call("POST", "/api/search/recent", &[], Some(body)).await;
            });
        }
        if browser {
            self.open_browser(&format!("/search?q={}", encode(q.trim())));
            return;
        }
        if !opens_here(&hit) {
            self.open_browser(&format!("/search?q={}", encode(&hit.name)));
            return;
        }
        s.set_search_text(Default::default());
        match hit.kind.as_str() {
            "stack" => {
                self.choose_section(Section::Stacks);
                s.set_list_filter(hit.name.as_str().into());
                self.render();
            }
            _ => {
                let env_id = if hit.kind == "server" { hit.id.clone() } else { hit.environment_id.clone() };
                let container = if hit.kind == "container" {
                    if hit.container.is_empty() {
                        hit.name.clone()
                    } else {
                        hit.container.clone()
                    }
                } else {
                    String::new()
                };
                self.open_server_by_id(env_id, container);
            }
        }
    }

    /// Clears the box and results, on signing out or switching servers.
    pub(crate) fn close_search(&self) {
        self.search_generation.set(self.search_generation.get() + 1);
        self.search_timer.stop();
        self.search_hits.borrow_mut().clear();
        if let Some(ui) = self.ui.upgrade() {
            let s = ui.global::<AppState>();
            s.set_search_open(false);
            s.set_search_text(Default::default());
            s.set_search_rows(ModelRc::default());
        }
    }

    /// Opens a server's page, filtered to a container when one is named.
    pub(crate) fn open_server_by_id(&self, env_id: String, container: String) {
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let envs: wemanageit::Result<Vec<Environment>> = client.call_as("GET", "/api/environments", &[], None).await;
            on_ui(move |app, ui| {
                let Some(env) = envs.ok().and_then(|l| l.into_iter().find(|e| e.id == env_id)) else {
                    app.summary("That server is no longer there, or you cannot open it.");
                    return;
                };
                app.open_server(env);
                if !container.is_empty() {
                    ui.global::<AppState>().set_list_filter(container.trim_start_matches('/').into());
                    app.render();
                }
            });
        });
    }
}

/// Percent-encodes a query for a URL.
pub(crate) fn encode(s: &str) -> String {
    s.bytes()
        .map(|b| match b {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'_' | b'.' | b'~' => (b as char).to_string(),
            _ => format!("%{b:02X}"),
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn groups_hits_and_encodes() {
        let answer = serde_json::json!({"groups": [
            {"type": "server", "label": "Servers", "hits": [{"type": "server", "id": "e1", "name": "docker-01", "context": [], "detail": "10.0.10.21"}], "more": false},
            {"type": "container", "label": "Containers", "hits": [{"type": "container", "id": "c1", "name": "gitlab", "context": [{"type": "server", "id": "e1", "name": "docker-01"}], "nav": {"environmentId": "e1", "container": "gitlab"}}], "more": true},
            {"type": "monitor", "label": "Monitors", "hits": [{"type": "monitor", "id": "m1", "name": "gitlab https"}]},
            {"type": "user", "label": "Users", "hits": []}
        ], "commands": []});
        let set = crate::searchdetail::tier_items("basic");
        let (rows, hits) = rows_with(&answer, &set, &serde_json::Value::Null);
        let titles: Vec<_> = rows.iter().map(|r| (r.header, r.title.to_string(), r.index)).collect();
        assert_eq!(
            titles,
            vec![
                (true, "Servers".into(), -1),
                (false, "docker-01".into(), 0),
                (true, "Containers".into(), -1),
                (false, "gitlab".into(), 1),
                (true, "Monitors".into(), -1),
                (false, "gitlab https".into(), 2),
            ]
        );
        assert_eq!(rows[1].type_label.as_str(), "Server");
        assert_eq!(rows[1].lines, 2);
        assert_eq!(rows[2].detail.as_str(), "More in the browser");
        assert_eq!(rows[3].where_text.as_str(), "docker-01");
        assert_eq!(rows[3].detail.as_str(), "docker-01");
        assert!(rows[1].here && rows[3].here && !rows[5].here);
        assert_eq!(hits[1].environment_id, "e1");
        assert_eq!(encode("gitlab https/1"), "gitlab%20https%2F1");
    }
}
