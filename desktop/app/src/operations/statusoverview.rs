//! Status Overview (Status): monitors by state, what needs attention and
//! maintenance windows, from one summary.

use serde_json::{json, Value};

use super::catalog::{facts, list, n, s, tag_cell, time, Items, Side, Spec, Tab};
use crate::rows::cell;
use crate::TableCell;

fn summary(v: Value) -> Vec<Value> {
    let mut row = v["counts"].clone();
    if !row.is_object() {
        return vec![];
    }
    row["id"] = "summary".into();
    // The page draws as the web's panels from the whole answer.
    for k in ["uptime24h", "checks", "overran", "scheduler", "attention"] {
        row[k] = v[k].clone();
    }
    // The windows under their own key: "maintenance" is the count.
    row["windows"] = v["maintenance"].clone();
    vec![row]
}

fn uptime(v: &Value) -> String {
    v["uptime24h"].as_f64().map(|f| format!("{:.2}%", f * 100.0)).unwrap_or_else(|| "—".into())
}

fn summary_cells(v: &Value, _now: i64) -> Vec<TableCell> {
    let tone = |k: &str, t: i32| if n(v, k) > 0 { t } else { 0 };
    vec![
        cell(n(v, "total").to_string(), "", 0),
        cell(n(v, "up").to_string(), "", tone("up", 1)),
        cell(n(v, "down").to_string(), "", tone("down", 3)),
        cell(n(v, "pending").to_string(), "", tone("pending", 2)),
        cell(n(v, "maintenance").to_string(), "", 0),
        cell(n(v, "paused").to_string(), "", 0),
        cell(uptime(v), "", 0),
    ]
}

fn summary_side(v: &Value, _now: i64) -> Side {
    facts(
        "Monitors",
        &[
            ("Total", n(v, "total").to_string()),
            ("Up", n(v, "up").to_string()),
            ("Down", n(v, "down").to_string()),
            ("Pending", n(v, "pending").to_string()),
            ("Maintenance", n(v, "maintenance").to_string()),
            ("Paused", n(v, "paused").to_string()),
            ("Unknown", n(v, "unknown").to_string()),
            ("Uptime, 24 Hours", uptime(v)),
            ("Checks Since Start", n(v, "checks").to_string()),
            ("Skipped (Still Running)", n(v, "overran").to_string()),
            ("Scheduler", if v["scheduler"].as_bool() == Some(true) { "Running".into() } else { "Not running on this Core".into() }),
        ],
        "Monitors themselves are on the Status page.".into(),
    )
}

fn attention_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let cert = s(v, "kind") == "certificate";
    let status = s(v, "status");
    vec![
        cell(s(v, "name").into_owned(), "", 0),
        tag_cell(if cert { "Certificate" } else { &status }, ""),
        cell(s(v, "message").into_owned(), "", 0),
        cell(time(v, "since", now, ""), if cert { "expires" } else { "since" }, 0),
    ]
}

fn attention_side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "name"),
        &[("Problem", s(v, "message").into_owned()), ("Since", time(v, "since", now, ""))],
        "Open the Status page for the monitor's checks.".into(),
    )
}

fn window_cells(v: &Value, now: i64) -> Vec<TableCell> {
    let mut on = tag_cell(if v["on"].as_bool() == Some(true) { "On Now" } else { "Scheduled" }, "");
    if v["on"].as_bool() != Some(true) {
        on.tone = 0;
    }
    vec![
        cell(s(v, "title").into_owned(), "", 0),
        on,
        cell(time(v, "from", now, ""), "", 0),
        cell(time(v, "to", now, ""), "", 0),
        cell(list(v, "monitorIds").len().to_string(), "", 0),
    ]
}

fn window_side(v: &Value, now: i64) -> Side {
    facts(
        &s(v, "title"),
        &[("From", time(v, "from", now, "")), ("To", time(v, "to", now, "")), ("Monitors", list(v, "monitorIds").len().to_string())],
        "Windows are scheduled on the Status page's Maintenance tab.".into(),
    )
}

/// The web harness's overview, its times from now.
fn demo() -> Value {
    let at = |mins: i64| super::oncall::stamp(super::now() + mins * 60);
    json!({
        "counts": {"total": 8, "up": 6, "down": 1, "pending": 0, "maintenance": 1, "paused": 0, "unknown": 0},
        "uptime24h": 0.9962, "checks": 184_213, "overran": 0, "scheduler": true,
        "attention": [
            {"monitorId": "m1", "name": "media-02 agent", "status": "down", "message": "connect: connection refused", "since": at(-21), "kind": "status"},
            {"monitorId": "m3", "name": "status.lan", "message": "Certificate expires in 9 days", "since": at(9 * 1440), "kind": "certificate"}
        ],
        "maintenance": [
            {"id": "w1", "title": "NAS firmware update", "on": true, "from": at(-60), "to": at(120), "monitorIds": ["a", "b"]},
            {"id": "w2", "title": "Weekly media restart", "on": false, "from": at(2 * 1440), "to": at(2 * 1440 + 30), "monitorIds": ["c", "d"]}
        ]
    })
}

/// The web's verdict: one line on how the monitors are.
fn verdict(v: &Value) -> Option<(String, i32)> {
    let c = |k: &str| n(v, k);
    let are = |x: i64| if x == 1 { "monitor is" } else { "monitors are" };
    if c("total") == 0 {
        return None;
    }
    Some(if c("down") > 0 {
        (format!("{} {} down", c("down"), are(c("down"))), 3)
    } else if c("pending") > 0 {
        (format!("{} {} failing and retrying", c("pending"), are(c("pending"))), 2)
    } else if list(v, "attention").iter().any(|a| s(a, "kind") == "certificate") {
        ("Everything answers; certificates need renewing soon".into(), 2)
    } else if c("unknown") > 0 {
        (format!("Everything checked is up; {} not checked yet", c("unknown")), 4)
    } else {
        let (up, total) = (c("up"), c("total"));
        let words = if up < total {
            format!("{up} of {total} monitors {} up; the rest are paused or in maintenance", if up == 1 { "is" } else { "are" })
        } else if total == 1 {
            "1 monitor is up".into()
        } else {
            format!("All {total} monitors are up")
        };
        (words, 1)
    })
}

/// "184,213": a count with thousands commas, as toLocaleString.
fn commas(x: i64) -> String {
    let d = x.abs().to_string();
    let mut out = String::new();
    for (i, ch) in d.chars().enumerate() {
        if i > 0 && (d.len() - i) % 3 == 0 {
            out.push(',');
        }
        out.push(ch);
    }
    if x < 0 {
        format!("-{out}")
    } else {
        out
    }
}

fn actions(s_: &crate::AppState) -> Vec<crate::ActionItem> {
    if super::is_admin(s_) {
        vec![super::button("so-new", "New Monitor", true)]
    } else {
        vec![]
    }
}

/// The page as the web's: the verdict, the monitor figures, then Needs
/// Attention beside Maintenance.
pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{one, row, sec, t, two, Cx};
    let v = p.items.first().cloned().unwrap_or(Value::Null);
    let now = super::now();
    let meta = if v["scheduler"].as_bool() == Some(true) {
        format!("{} checks since Core started", commas(n(&v, "checks")))
    } else {
        "The check scheduler is starting".into()
    };
    let Some((word, tone)) = verdict(&v) else {
        let mut e = sec("so-empty", 14, "Nothing is monitored yet");
        e.note = format!("Status checks websites, APIs, ports, databases and the containers, stacks and servers {} already runs, records every result and keeps uptime history. Status pages and notifications build on these monitors.", crate::nav::product()).into();
        if super::is_admin(st) {
            e.buttons = super::model(vec![crate::kube::act("so-new", "New Monitor", true)]);
        }
        crate::panels::show(st, "status-overview", &meta, actions(st), vec![one(e)]);
        return;
    };
    let mut line = sec("so-verdict", 15, "");
    line.note = word.into();
    line.note_tone = tone;
    let stat = |label: &str, value: String, detail: &str| crate::Stat { label: label.into(), value: value.into(), detail: detail.into(), tone: 0 };
    let mut strip = sec("so-strip", 6, "");
    strip.stats = super::model(vec![
        stat("Up", n(&v, "up").to_string(), &format!("of {} monitors", n(&v, "total"))),
        stat("Down", n(&v, "down").to_string(), ""),
        stat("Pending", n(&v, "pending").to_string(), "failing, retrying"),
        stat("Maintenance", n(&v, "maintenance").to_string(), ""),
        stat("Paused", n(&v, "paused").to_string(), ""),
        stat("Uptime 24 h", v["uptime24h"].as_f64().map(|f| format!("{:.2}%", f * 100.0)).unwrap_or_else(|| "—".into()), "across active monitors"),
    ]);
    let mut bands = vec![one(line), one(strip)];
    if n(&v, "overran") > 0 {
        let mut o = sec("so-overran", 15, "");
        o.note = format!(
            "{} checks were skipped because the previous check of the same monitor was still running. Raise the timeout margin or the concurrency in Status settings.",
            commas(n(&v, "overran"))
        )
        .into();
        o.note_tone = 2;
        bands.push(one(o));
    }
    let attention = list(&v, "attention");
    let mut need = sec("so-attention", 2, "Needs Attention");
    if !attention.is_empty() {
        need.meta = attention.len().to_string().into();
    }
    need.actions = super::model(vec![crate::kube::act("so-monitors", "All Monitors", false)]);
    if attention.is_empty() {
        need.note = "Nothing needs attention.".into();
    }
    need.rows = super::model(
        attention
            .iter()
            .map(|a| {
                let cert = s(a, "kind") == "certificate";
                let msg = s(a, "message");
                let (word, tone) = if cert {
                    ("Certificate expiring", 2)
                } else if s(a, "status") == "down" {
                    ("Down", 3)
                } else {
                    ("Pending", 2)
                };
                let after = if s(a, "since").is_empty() {
                    String::new()
                } else if cert {
                    format!("expires {}", us_date(&s(a, "since")))
                } else {
                    format!("since {}", crate::infra::ago(&s(a, "since"), now))
                };
                let mut r = row(vec![
                    t(s(a, "name").into_owned()).bold().sub(if msg.is_empty() { "No message".to_string() } else { msg.into_owned() }),
                    t(""),
                    t(word).tone(tone).sub(after),
                ]);
                r.options = super::model(vec![slint::SharedString::from("Open")]);
                r
            })
            .collect(),
    );
    let windows = list(&v, "windows");
    let mut maint = sec("so-maintenance", 2, "Maintenance");
    maint.actions = super::model(vec![crate::kube::act("so-windows", "All Windows", false)]);
    if windows.is_empty() {
        maint.note = "No maintenance now or in the next 7 days.".into();
    }
    maint.rows = super::model(
        windows
            .iter()
            .map(|w| {
                let on = w["on"].as_bool() == Some(true);
                let when = if on {
                    if s(w, "to").is_empty() {
                        String::new()
                    } else {
                        format!("· ends {}", crate::infra::ago(&s(w, "to"), now))
                    }
                } else if s(w, "from").is_empty() {
                    String::new()
                } else {
                    format!("starts {}", crate::infra::ago(&s(w, "from"), now))
                };
                row(vec![
                    t(s(w, "title").into_owned()).bold(),
                    t(format!("{} monitors", list(w, "monitorIds").len())),
                    t(if on { "On now" } else { "" }).tone(if on { 4 } else { 0 }).sub(when),
                ])
            })
            .collect(),
    );
    bands.push(two(need, maint, 0.6));
    crate::panels::show(st, "status-overview", &meta, actions(st), bands);
}

/// New Monitor: the monitor editor is the web's.
pub fn header(app: &crate::App, id: &str) -> bool {
    if id == "so-new" {
        app.open_browser("/#Monitors");
        return true;
    }
    false
}

/// All Monitors and a monitor's Open go to the web's Monitors; All Windows
/// to Maintenance.
pub fn panel_act(app: &std::rc::Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    match (sid, id) {
        (_, "so-new") | ("so-attention", "so-monitors") => app.open_browser("/#Monitors"),
        ("so-attention", "button") | ("so-attention", "link") => {
            let v = app.with_ops(|o| if let super::Ops::Catalog(p) = o { p.items.first().cloned() } else { None }).flatten().unwrap_or_default();
            let mid = list(&v, "attention").get(row.max(0) as usize).map(|x| s(x, "monitorId").into_owned());
            if let Some(mid) = mid {
                app.open_browser(&format!("/#monitor/{}", urlencoding_lite(&mid)));
            }
        }
        ("so-maintenance", "so-windows") => app.open_hash("Maintenance"),
        _ => {}
    }
}

/// "11/30/2026", as toLocaleDateString in the web harness.
fn us_date(at: &str) -> String {
    let d: Vec<&str> = at.get(..10).unwrap_or("").split('-').collect();
    match d.as_slice() {
        [y, m, day] => format!("{}/{}/{y}", m.trim_start_matches('0'), day.trim_start_matches('0')),
        _ => at.to_string(),
    }
}

fn urlencoding_lite(x: &str) -> String {
    x.chars().map(|c| if c.is_ascii_alphanumeric() || "-_.~".contains(c) { c.to_string() } else { format!("%{:02X}", c as u32) }).collect()
}

pub static STATUS_OVERVIEW: Spec = Spec {
    slug: "status-overview",
    crumb: "Status › Overview",
    title: "Status Overview",
    description: "Every monitor by state, what needs attention and maintenance under way.",
    tab_names: &["Monitors", "Needs Attention", "Maintenance"],
    tabs: &[
        Tab {
            path: "/api/uptime/overview",
            query: &[],
            items: Items::With(summary),
            admin: false,
            columns: &[
                ("Monitors", 90.0),
                ("Up", 80.0),
                ("Down", 80.0),
                ("Pending", 90.0),
                ("Maintenance", 110.0),
                ("Paused", 80.0),
                ("Uptime, 24 Hours", 150.0),
            ],
            cells: summary_cells,
            side: summary_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No monitors yet.",
            body: None,
            chart: None,
            demo: || Value::Array(summary(demo())),
        },
        Tab {
            path: "/api/uptime/overview",
            query: &[],
            items: Items::At("/attention"),
            admin: false,
            columns: &[("Monitor", 200.0), ("State", 120.0), ("Problem", 280.0), ("When", 140.0)],
            cells: attention_cells,
            side: attention_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "Nothing needs attention.",
            body: None,
            chart: None,
            demo: || demo()["attention"].clone(),
        },
        Tab {
            path: "/api/uptime/overview",
            query: &[],
            items: Items::At("/maintenance"),
            admin: false,
            columns: &[("Window", 220.0), ("State", 110.0), ("From", 140.0), ("To", 140.0), ("Monitors", 90.0)],
            cells: window_cells,
            side: window_side,
            detail: None,
            stats: None,
            toolbar: &[],
            acts: &[],
            empty: "No maintenance windows.",
            body: None,
            chart: None,
            demo: || demo()["maintenance"].clone(),
        },
    ],
    web: "/#Status%20overview",
    live: "api:/uptime/overview",
    hint: "Monitors, status pages and maintenance are managed on the Status page",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_verdict_says_how_many_monitors_are_up() {
        let text = |counts: Value| verdict(&counts).map(|v| v.0);
        assert_eq!(text(json!({"total": 8, "up": 8})).as_deref(), Some("All 8 monitors are up"));
        assert_eq!(text(json!({"total": 1, "up": 1})).as_deref(), Some("1 monitor is up"));
        assert_eq!(text(json!({"total": 8, "up": 6, "paused": 2})).as_deref(), Some("6 of 8 monitors are up; the rest are paused or in maintenance"));
        assert_eq!(text(json!({"total": 0})), None);
    }
}
