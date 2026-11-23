//! Identity & Access › Lifecycle, as the web's: accounts that need a
//! decision (dormant, expiring, waiting, suspended, nobody accountable),
//! each opening the account's page.

use std::cell::Cell;

use serde_json::{json, Value};

use super::catalog::{list, n, s};
use crate::kube::{one, row, sec, t, two};

const DAYS: [i64; 5] = [30, 60, 90, 180, 365];

thread_local! {
    static AT: Cell<usize> = const { Cell::new(2) };
}

/// The order of the sections, as the web's.
const SECTIONS: [&str; 5] = ["dormant", "expiring", "pending", "suspended", "unowned"];

pub async fn extra(client: &wemanageit::Client, out: &mut Value) {
    let days = DAYS[AT.with(Cell::get)].to_string();
    out["lifecycle"] = client.call("GET", "/api/authentication/lifecycle", &[("dormantDays", days.as_str())], None).await.unwrap_or(Value::Null);
}

fn ago(x: &str) -> String {
    crate::infra::ago(x, super::now())
}

fn detail(key: &str, l: &Value) -> String {
    let seen = || if s(l, "lastSeen").is_empty() { None } else { Some(format!("last seen {}", ago(&s(l, "lastSeen")))) };
    match key {
        "dormant" => seen().unwrap_or_else(|| format!("never seen, created {}", ago(&s(l, "createdAt")))),
        "expiring" => format!("expires {}", ago(&s(l, "expiresAt"))),
        "pending" => format!("asked {}", ago(&s(l, "createdAt"))),
        "suspended" => {
            if s(l, "reason").is_empty() {
                "no reason given".into()
            } else {
                s(l, "reason").into_owned()
            }
        }
        _ => seen().unwrap_or_else(|| "never seen".into()),
    }
}

fn section(r: &Value, key: &str) -> crate::KSec {
    let (title, empty) = match key {
        "dormant" => (format!("Dormant for {}+ days", n(r, "dormantDays")), "Everyone active has been seen recently."),
        "expiring" => ("Expiring within 14 days".to_string(), "No account expires soon."),
        "pending" => ("Awaiting approval".to_string(), "Nobody is waiting."),
        "suspended" => ("Suspended".to_string(), "No account is on hold."),
        _ => ("Nobody accountable".to_string(), "Every non-administrator account has an owner."),
    };
    let items = list(r, key);
    let mut k = sec(&format!("idlife-{key}"), 2, &title);
    k.meta = items.len().to_string().into();
    let rows: Vec<crate::KRow> = if items.is_empty() {
        vec![crate::kube::tabs::muted(empty)]
    } else {
        items
            .iter()
            .map(|l| {
                let mut name = t(s(l, "username").into_owned());
                name.link = true;
                name.sub = format!("{} · {}", s(l, "role"), detail(key, l)).into();
                row(vec![name])
            })
            .collect()
    };
    k.rows = super::model(rows);
    k
}

pub fn bands(extra: &Value) -> Vec<crate::KBand> {
    let r = &extra["lifecycle"];
    let mut pick = sec("idlife-days", 7, "");
    pick.rows =
        super::model(vec![crate::kube::tabs::choose("Dormant after (days)", &DAYS.iter().map(|d| d.to_string()).collect::<Vec<_>>(), AT.with(Cell::get), "")]);
    pick.widths = super::model(super::draft::flow(&[false]));
    pick.cols = 3;
    let mut bands = vec![one(pick)];
    if !r.is_object() {
        return bands;
    }
    // Two to a line, as the web's columns.
    let secs: Vec<crate::KSec> = SECTIONS.iter().map(|k| section(r, k)).collect();
    let mut it = secs.into_iter();
    while let Some(a) = it.next() {
        match it.next() {
            Some(b) => bands.push(two(a, b, 0.5)),
            None => bands.push(one(a)),
        }
    }
    bands
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32) -> bool {
    let Some(key) = sid.strip_prefix("idlife-") else { return false };
    if id == "link" {
        let r = app.with_ops(|o| if let super::Ops::Catalog(p) = o { p.chart.clone() } else { None }).flatten().unwrap_or(Value::Null);
        if let Some(l) = list(&r["lifecycle"], key).get(row.max(0) as usize) {
            super::identity::open(app, &s(l, "id"));
        }
    }
    true
}

pub fn panel_pick(app: &crate::App, sid: &str, i: i32) -> bool {
    if sid != "idlife-days" {
        return false;
    }
    AT.with(|x| x.set((i.max(0) as usize).min(DAYS.len() - 1)));
    app.ops_tab(8);
    true
}

pub fn demo_extra(out: &mut Value) {
    out["lifecycle"] = json!({
        "dormantDays": 90,
        "dormant": [{"id": "u3", "username": "sam", "role": "viewer", "status": "active", "lastSeen": "2026-06-01T10:00:00Z", "createdAt": "2025-01-01T10:00:00Z"},
                    {"id": "u5", "username": "lee", "role": "operator", "status": "active", "lastSeen": null, "createdAt": "2026-05-01T10:00:00Z"}],
        "expiring": [{"id": "u6", "username": "dana", "role": "operator", "status": "active", "expiresAt": "2026-11-30T10:00:00Z", "createdAt": "2026-08-01T10:00:00Z"}],
        "pending": [],
        "suspended": [{"id": "u7", "username": "ola", "role": "viewer", "status": "suspended", "reason": "Access review", "createdAt": "2026-02-01T10:00:00Z"}],
        "unowned": [{"id": "u3", "username": "sam", "role": "viewer", "status": "active", "lastSeen": "2026-06-01T10:00:00Z", "createdAt": "2025-01-01T10:00:00Z"}]
    });
}
