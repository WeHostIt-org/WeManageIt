//! Monitoring as the web's page: the time range, the firing threshold alerts,
//! CPU, memory and disk charts across the Servers, a card for each Server
//! and, for administrators, Collection and Retention.

use std::sync::Mutex;

use serde_json::{json, Value};
use slint::{ModelRc, SharedString, VecModel};

use crate::{AppState, MeterRow, MonAlert, MonChart, MonLine, MonRow, MonText, ServerCardRow};

pub const RANGES: [&str; 5] = ["1h", "6h", "24h", "7d", "30d"];
/// The web charts at most this many Servers, one colour each.
const SLOTS: usize = 8;
/// The plot as the web draws it at this width: 220 high, with room for the
/// axes and, for up to four lines, their names at the right.
const W: f64 = 862.0;
const H: f64 = 220.0;
const TOP: f64 = 12.0;
const BOTTOM: f64 = 32.0;
const LEFT: f64 = 56.0;

#[derive(Clone, Default)]
pub struct View {
    pub servers: Vec<Value>,
    pub history: Value,
    pub settings: Value,
    pub range: usize,
    pub error: String,
    pub loaded: bool,
    pub saved: String,
}

static VIEW: Mutex<Option<View>> = Mutex::new(None);

pub fn view() -> View {
    VIEW.lock().ok().and_then(|v| v.clone()).unwrap_or(View { range: 2, ..Default::default() })
}

/// Keeps what was read for this range; an older answer is dropped.
pub fn keep(v: View) {
    if let Ok(mut slot) = VIEW.lock() {
        if slot.as_ref().is_some_and(|old| old.range != v.range) {
            return;
        }
        *slot = Some(v);
    }
}

/// Starts the page afresh (range 24h), or with another range.
pub fn set_range(range: usize) {
    if let Ok(mut slot) = VIEW.lock() {
        let mut v = slot.take().unwrap_or_default();
        v.range = range.min(RANGES.len() - 1);
        v.loaded = false;
        v.saved.clear();
        *slot = Some(v);
    }
}

fn set_saved(text: &str) {
    if let Ok(mut slot) = VIEW.lock() {
        if let Some(v) = slot.as_mut() {
            v.saved = text.to_string();
        }
    }
}

pub async fn fetch(client: &wemanageit::Client, range: usize) -> View {
    let mut v = View { range, loaded: true, ..Default::default() };
    let r = [("range", RANGES[range.min(RANGES.len() - 1)])];
    let (servers, hist, settings) = futures_util::future::join3(
        client.call("GET", "/api/monitoring", &[], None),
        client.call("GET", "/api/monitoring/history", &r, None),
        client.call("GET", "/api/monitoring/settings", &[], None),
    )
    .await;
    match (servers, hist) {
        (Ok(s), Ok(h)) => {
            v.servers = s.as_array().cloned().unwrap_or_default();
            v.history = h;
        }
        (Err(e), _) | (_, Err(e)) => v.error = crate::pages::explain(&e),
    }
    v.settings = settings.unwrap_or(Value::Null);
    v
}

fn s(v: &Value, k: &str) -> String {
    v[k].as_str().unwrap_or_default().to_string()
}

fn f(v: &Value, k: &str) -> f64 {
    v[k].as_f64().unwrap_or(0.0)
}

/// `83%`, or `8.5%` under ten, as the web's pct.
pub fn pct(n: f64) -> String {
    if n < 10.0 {
        format!("{n:.1}%")
    } else {
        format!("{n:.0}%")
    }
}

fn ratio(used: f64, total: f64) -> f64 {
    if total > 0.0 {
        used / total * 100.0
    } else {
        0.0
    }
}

fn span(range: usize) -> i64 {
    [3600, 21_600, 86_400, 604_800, 2_592_000][range.min(4)]
}

/// A chart's time label as the browser writes it: `04:51 AM`, or with the
/// day (`Nov 20, 04:51 AM`) for a week or a month.
pub fn tick(at: i64, range: usize, offset: i64) -> String {
    let t = at + offset * 60;
    let d = t.rem_euclid(86_400);
    let h = d / 3600;
    let clock = format!("{:02}:{:02} {}", if h % 12 == 0 { 12 } else { h % 12 }, d / 60 % 60, if h < 12 { "AM" } else { "PM" });
    if range >= 3 {
        let day = crate::rows::date(t.div_euclid(86_400));
        let (_, rest) = day.split_once('-').unwrap_or(("", ""));
        let (m, dd) = rest.split_once('-').unwrap_or(("", ""));
        let month = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"][m.parse::<usize>().unwrap_or(1).clamp(1, 12) - 1];
        format!("{month} {}, {clock}", dd.trim_start_matches('0'))
    } else {
        clock
    }
}

/// The Servers that report host metrics, in Core's order.
fn supported(v: &View) -> Vec<&Value> {
    v.servers.iter().filter(|x| x["supported"] == true).collect()
}

/// A metric's points for a Server: (seconds, percent).
fn points(v: &View, id: &str, metric: &str) -> Vec<(i64, f64)> {
    let series = v.history["series"].as_array().into_iter().flatten().find(|x| x["environmentId"] == id);
    series
        .and_then(|x| x["points"].as_array())
        .into_iter()
        .flatten()
        .filter(|p| !p[metric].is_null())
        .filter_map(|p| Some((crate::operations::secs(p["at"].as_str()?)?, p[metric].as_f64()?)))
        .collect()
}

/// A dashed polyline as path commands: the web's patterns by line number
/// (solid, 8 4, 2 4, 8 3 2 3), with a break where buckets are missing.
pub fn dashed(pts: &[(f64, f64)], breaks: &[bool], pattern: &[f64]) -> String {
    let mut out = String::new();
    let mut put = |c: char, x: f64, y: f64| out.push_str(&format!("{c}{x:.1} {y:.1} "));
    if pattern.is_empty() {
        for (i, p) in pts.iter().enumerate() {
            put(if i == 0 || breaks[i] { 'M' } else { 'L' }, p.0, p.1);
        }
        return out.trim_end().to_string();
    }
    let (mut k, mut left, mut on) = (0usize, pattern[0], true);
    for i in 1..pts.len() {
        if breaks[i] {
            continue;
        }
        let (a, b) = (pts[i - 1], pts[i]);
        let len = ((b.0 - a.0).powi(2) + (b.1 - a.1).powi(2)).sqrt();
        let mut at = 0.0;
        while at < len {
            let step = left.min(len - at);
            let p = |t: f64| (a.0 + (b.0 - a.0) * t / len.max(1e-9), a.1 + (b.1 - a.1) * t / len.max(1e-9));
            if on {
                let (x0, y0) = p(at);
                let (x1, y1) = p(at + step);
                put('M', x0, y0);
                put('L', x1, y1);
            }
            at += step;
            left -= step;
            if left <= 1e-9 {
                k = (k + 1) % pattern.len();
                left = pattern[k];
                on = !on;
            }
        }
    }
    out.trim_end().to_string()
}

const PATTERNS: [&[f64]; 4] = [&[], &[8.0, 4.0], &[2.0, 4.0], &[8.0, 3.0, 2.0, 3.0]];

/// One chart, drawn in the web's 862 × 220 frame.
pub fn chart(v: &View, metric: &str, title: &str, now: i64, offset: i64) -> MonChart {
    let charted: Vec<&Value> = supported(v).into_iter().take(SLOTS).collect();
    let labels = charted.len() <= 4;
    let right = if labels { 120.0 } else { 16.0 };
    let span = span(v.range);
    let start = now - span;
    let bucket = v.history["bucketSeconds"].as_i64().unwrap_or(60).max(1);
    let x = |at: i64| LEFT + (at - start) as f64 / span as f64 * (W - LEFT - right);
    let y = |p: f64| TOP + (1.0 - p.clamp(0.0, 100.0) / 100.0) * (H - TOP - BOTTOM);
    let mut lines = vec![];
    let mut names = vec![];
    let mut legend = vec![];
    let mut all: Vec<Vec<(i64, f64)>> = vec![];
    for (slot, srv) in charted.iter().enumerate() {
        let name = s(srv, "name");
        legend.push(MonText { x: 0.0, y: 0.0, text: name.as_str().into(), slot: slot as i32 });
        let pts = points(v, &s(srv, "environmentId"), metric);
        let breaks: Vec<bool> = pts.iter().enumerate().map(|(i, p)| i > 0 && p.0 - pts[i - 1].0 > bucket * 5 / 2).collect();
        let xy: Vec<(f64, f64)> = pts.iter().map(|p| (x(p.0), y(p.1))).collect();
        if !xy.is_empty() {
            lines.push(MonLine { commands: dashed(&xy, &breaks, PATTERNS[slot % 4]).into(), slot: slot as i32 });
        }
        if labels {
            if let Some(last) = pts.last() {
                let short = if name.chars().count() > 11 { format!("{}…", name.chars().take(10).collect::<String>()) } else { name.clone() };
                names.push(MonText { x: ((x(last.0) + 8.0) / W) as f32, y: (y(last.1) + 4.0) as f32, text: short.into(), slot: slot as i32 });
            }
        }
        all.push(pts);
    }
    let ticks: Vec<MonText> = (0..4)
        .map(|i| {
            let at = start + (span as f64 * (i as f64 + 0.5) / 4.0) as i64;
            MonText { x: (x(at) / W) as f32, y: (H - 6.0) as f32, text: tick(at, v.range, offset).into(), slot: 0 }
        })
        .collect();
    // The table view: each time, newest first, with each Server's value.
    let mut times: Vec<i64> = all.iter().flatten().map(|p| p.0).collect();
    times.sort_unstable();
    times.dedup();
    let rows: Vec<MonRow> = times
        .iter()
        .rev()
        .map(|t| {
            let mut cells = vec![SharedString::from(tick(*t, v.range, offset))];
            cells.extend(all.iter().map(|pts| pts.iter().find(|p| p.0 == *t).map(|p| pct(p.1)).unwrap_or_else(|| "—".into()).into()));
            MonRow { cells: ModelRc::new(VecModel::from(cells)) }
        })
        .collect();
    let mut heads = vec![SharedString::from("TIME")];
    heads.extend(charted.iter().map(|c| SharedString::from(s(c, "name").to_uppercase())));
    MonChart {
        title: title.into(),
        legend: model(legend),
        lines: model(lines),
        labels: model(names),
        ticks: model(ticks),
        right: (right / W) as f32,
        empty: all.iter().all(Vec::is_empty),
        heads: model(heads),
        rows: model(rows),
    }
}

fn model<T: Clone + 'static>(v: Vec<T>) -> ModelRc<T> {
    ModelRc::new(VecModel::from(v))
}

/// A Server's badge as the web's: (tone, label), tones 0 neutral, 1 good,
/// 2 warning, 3 bad.
pub fn status(x: &Value) -> (i32, &'static str) {
    let alerts = x["alerts"].as_array().cloned().unwrap_or_default();
    if x["supported"] != true {
        (0, "Agent required")
    } else if alerts.iter().any(|a| a["level"] == "critical") {
        (3, "Critical")
    } else if !alerts.is_empty() {
        (2, "Warning")
    } else if x["latest"].is_null() {
        (0, "No data")
    } else {
        (1, "Healthy")
    }
}

pub fn card(x: &Value, admin: bool, offset: i64) -> ServerCardRow {
    let (tone, badge) = status(x);
    let l = &x["latest"];
    let sub = if !l.is_null() {
        format!("Updated {}", crate::imageupdates::local(&s(l, "at"), offset).1)
    } else if x["supported"] == true {
        "Waiting for the first sample".into()
    } else {
        "Direct connection".into()
    };
    let mut out = ServerCardRow {
        name: s(x, "name").into(),
        sub: sub.into(),
        badge: badge.into(),
        tone,
        edit: admin && x["supported"] == true,
        error: s(x, "lastError").into(),
        ..Default::default()
    };
    if x["supported"] != true {
        out.note = "Host metrics require an agent-managed Server.".into();
        return out;
    }
    if l.is_null() {
        return out;
    }
    let th = &x["thresholds"];
    let meter = |label: &str, value: f64, detail: String, w: &str, c: &str| MeterRow {
        label: label.into(),
        shown: pct(value).into(),
        value: value as f32,
        warning: f(th, w) as f32,
        critical: f(th, c) as f32,
        detail: detail.into(),
    };
    let size = |n: f64| crate::infra::bytes(n as i64);
    let mut meters = vec![
        meter("CPU", f(l, "cpu"), "Average across all cores".into(), "cpuWarning", "cpuCritical"),
        meter(
            "Memory",
            ratio(f(l, "memoryUsed"), f(l, "memoryTotal")),
            format!("{} of {}", size(f(l, "memoryUsed")), size(f(l, "memoryTotal"))),
            "memoryWarning",
            "memoryCritical",
        ),
    ];
    if f(l, "diskTotal") > 0.0 {
        let mounts: Vec<String> = l["disks"].as_array().into_iter().flatten().map(|d| s(d, "mount")).collect();
        meters.push(meter(
            "Disk",
            ratio(f(l, "diskUsed"), f(l, "diskTotal")),
            format!("{} of {} · {}", size(f(l, "diskUsed")), size(f(l, "diskTotal")), mounts.join(", ")),
            "diskWarning",
            "diskCritical",
        ));
    }
    out.meters = model(meters);
    out
}

/// The firing alerts, as the web's lines above the charts.
pub fn alerts(v: &View, offset: i64) -> Vec<MonAlert> {
    v.servers
        .iter()
        .flat_map(|x| x["alerts"].as_array().cloned().unwrap_or_default())
        .map(|a| MonAlert {
            critical: a["level"] == "critical",
            name: s(&a, "environment").into(),
            text: format!(
                "{} at {} (threshold {}) since {}",
                s(&a, "resource"),
                pct(f(&a, "value")),
                pct(f(&a, "threshold")),
                crate::rows::local_time(&s(&a, "startedAt"), offset)
            )
            .into(),
        })
        .collect()
}

pub fn draw(st: &AppState, v: &View, admin: bool, now: i64, offset: i64) {
    st.set_mon_on(true);
    st.set_mon_range(v.range as i32);
    st.set_mon_error(v.error.as_str().into());
    let shown = supported(v).len();
    st.set_mon_empty(v.loaded && v.error.is_empty() && shown == 0);
    st.set_mon_alerts(model(alerts(v, offset)));
    st.set_mon_notice(
        if shown > SLOTS { format!("Charts show the first {SLOTS} of {shown} Servers by name; every Server is listed below.") } else { String::new() }.into(),
    );
    st.set_mon_charts(model(if v.loaded && shown > 0 {
        vec![chart(v, "cpu", "CPU", now, offset), chart(v, "memory", "Memory", now, offset), chart(v, "disk", "Disk", now, offset)]
    } else {
        vec![]
    }));
    st.set_mon_cards(model(if shown > 0 { v.servers.iter().map(|x| card(x, admin, offset)).collect() } else { vec![] }));
    let settings = admin && v.settings.is_object();
    st.set_mon_settings_on(settings);
    if settings {
        st.set_mon_interval(v.settings["intervalSeconds"].as_i64().map(|n| n.to_string()).unwrap_or_default().into());
        st.set_mon_retention(v.settings["retentionDays"].as_i64().map(|n| n.to_string()).unwrap_or_default().into());
    }
    st.set_mon_saved(v.saved.as_str().into());
    st.set_mon_settings_error(SharedString::new());
}

pub fn clear(st: &AppState) {
    st.set_mon_on(false);
}

/// Checks Collection and Retention as the web's inputs do: (interval, days).
pub fn settings_body(interval: &str, retention: &str) -> Result<Value, String> {
    let i = interval.trim().parse::<i64>().ok().filter(|n| (15..=3600).contains(n)).ok_or("Collection interval must be 15 to 3600 seconds.")?;
    let r = retention.trim().parse::<i64>().ok().filter(|n| (1..=365).contains(n)).ok_or("Keep history must be 1 to 365 days.")?;
    Ok(json!({"intervalSeconds": i, "retentionDays": r}))
}

/// The demo: the web harness's Servers (infra-demo.json) and its history,
/// an hour of minute samples drawn the same way.
pub fn demo(now: i64) -> View {
    let mut d: Value = serde_json::from_str(include_str!("infra-demo.json")).unwrap_or_default();
    crate::infra::times(&mut d, now);
    let series: Vec<Value> = ["e1", "e2", "e3"]
        .iter()
        .enumerate()
        .map(|(k, id)| {
            let points: Vec<Value> = (0..60)
                .map(|i| {
                    let i = i as f64;
                    json!({
                        "at": crate::infra::iso(now - (59 - i as i64) * 60),
                        "cpu": 40.0 + 30.0 * (i / 6.0 + k as f64).sin() + (i as i64 % 7) as f64,
                        "memory": 60.0 + 5.0 * (i / 11.0).sin(),
                        "disk": 57,
                    })
                })
                .collect();
            json!({"environmentId": id, "points": points})
        })
        .collect();
    View {
        servers: d["servers"].as_array().cloned().unwrap_or_default(),
        history: json!({"range": "24h", "bucketSeconds": 60, "series": series}),
        settings: json!({"intervalSeconds": 60, "retentionDays": 30}),
        range: 2,
        error: String::new(),
        loaded: true,
        saved: String::new(),
    }
}

impl crate::App {
    pub(crate) fn redraw_monitoring(&self) {
        let Some(ui) = self.ui.upgrade() else { return };
        let st = slint::ComponentHandle::global::<AppState>(&ui);
        let admin = crate::operations::is_admin(&st);
        draw(&st, &view(), admin, crate::operations::now(), wmi_desktop_platform::utc_offset_minutes() as i64);
    }

    pub(crate) fn mon_range(&self, i: i32) {
        set_range(i.max(0) as usize);
        self.load();
    }

    pub(crate) fn mon_thresholds(&self, i: i32) {
        let v = view();
        let Some(x) = v.servers.get(i.max(0) as usize) else { return };
        let Ok(sv) = serde_json::from_value::<wmi_desktop_core::models::InfraServer>(x.clone()) else { return };
        self.open_form(crate::infra::thresholds_form(&sv));
    }

    pub(crate) fn mon_save(&self, interval: SharedString, retention: SharedString) {
        let body = match settings_body(&interval, &retention) {
            Ok(b) => b,
            Err(e) => {
                if let Some(ui) = self.ui.upgrade() {
                    slint::ComponentHandle::global::<AppState>(&ui).set_mon_settings_error(e.into());
                }
                return;
            }
        };
        let Some(client) = self.client() else { return };
        self.rt.spawn(async move {
            let out = client.call("PUT", "/api/monitoring/settings", &[], Some(body)).await;
            crate::on_ui(move |app, _| match out {
                Ok(_) => {
                    set_saved("Monitoring settings saved.");
                    app.load();
                }
                Err(e) => {
                    if let Some(ui) = app.ui.upgrade() {
                        slint::ComponentHandle::global::<AppState>(&ui).set_mon_settings_error(crate::pages::explain(&e).into());
                    }
                }
            });
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use slint::Model;

    #[test]
    fn reads_as_the_web() {
        let now = 1_800_000_000;
        let v = demo(now);
        let st = |name: &str| status(v.servers.iter().find(|x| x["name"] == name).unwrap());
        assert_eq!(st("backup-03"), (3, "Critical"));
        assert_eq!(st("nas-01"), (2, "Warning"));
        assert_eq!(st("media-02"), (1, "Healthy"));
        let a = alerts(&v, 0);
        assert_eq!(a.len(), 2);
        assert!(a.iter().any(|x| x.critical && x.text.contains("disk at 94% (threshold 90%) since")));
        let c = chart(&v, "cpu", "CPU", now, 0);
        assert!(!c.empty);
        assert_eq!(c.ticks.row_count(), 4);
        assert!((c.right - 120.0 / 862.0).abs() < 1e-4);
    }

    #[test]
    fn times_and_settings_as_the_web() {
        // 2027-01-15 08:00 UTC.
        let t = 1_800_000_000 - 1_800_000_000 % 86_400 + 8 * 3600;
        assert_eq!(tick(t, 2, 0), "08:00 AM");
        assert_eq!(tick(t, 2, -600), "10:00 PM");
        assert!(tick(t, 4, 0).ends_with(", 08:00 AM"));
        assert_eq!(pct(8.46), "8.5%");
        assert_eq!(pct(83.2), "83%");
        assert_eq!(settings_body("60", "30").unwrap(), json!({"intervalSeconds": 60, "retentionDays": 30}));
        assert!(settings_body("5", "30").is_err());
        assert!(settings_body("60", "400").is_err());
    }

    #[test]
    fn dashes_follow_the_pattern() {
        let d = dashed(&[(0.0, 0.0), (24.0, 0.0)], &[false, false], &[8.0, 4.0]);
        assert_eq!(d, "M0.0 0.0 L8.0 0.0 M12.0 0.0 L20.0 0.0");
        let solid = dashed(&[(0.0, 0.0), (5.0, 5.0), (9.0, 1.0)], &[false, false, true], &[]);
        assert_eq!(solid, "M0.0 0.0 L5.0 5.0 M9.0 1.0");
    }
}
