//! Fail2ban (Security & Access) as the web's page: the fleet's figures,
//! each Server's Fail2ban beside the last 7 days of bans, the addresses
//! banned across the fleet (searched by address or range) with Unban and
//! Unban Everywhere, and the Ban and Unban requests. Ban Everywhere and
//! Fail2ban Settings are dialogs in the app; a Server opens its page.

use std::cell::RefCell;

use serde_json::{json, Value};

use super::catalog::{list, n, s, Items, Side, Spec, Tab};
use crate::forms::{Field as F, Form, Kind};
use crate::TableCell;

#[derive(Clone, Default)]
struct State {
    /// The address search as typed, and as searched.
    query: String,
    search: String,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
}

fn state() -> State {
    STATE.with(|x| x.borrow().clone())
}

pub fn reset() {
    STATE.with(|x| *x.borrow_mut() = State::default());
}

/// The web's stateText: (words, Status tone).
fn state_text(state: &str, message: &str) -> (String, i32) {
    match state {
        "ok" => ("Running".into(), 1),
        "not_running" => ("Not running".into(), 3),
        "not_installed" => ("Not installed".into(), 4),
        "unavailable" => (if message.is_empty() { "Not readable" } else { message }.into(), 4),
        "error" => (if message.is_empty() { "Could not be read" } else { message }.into(), 3),
        _ => ("Not read yet".into(), 4),
    }
}

/// The web's requestText.
fn request_text(r: &Value) -> String {
    let steps = list(r, "steps");
    let failed = steps.iter().filter(|x| s(x, "state") == "failed").count();
    let or = |d: &str| if s(r, "message").is_empty() { d.to_string() } else { s(r, "message").into_owned() };
    match s(r, "state").as_ref() {
        "approval" => "Waiting for approval".into(),
        "queued" => "Queued".into(),
        "running" => "Running".into(),
        "done" => "Done".into(),
        "partial" => format!("{failed} of {} failed", steps.len()),
        "failed" => or("Failed"),
        "rejected" => or("Not approved"),
        x => x.to_string(),
    }
}

fn request_tone(state: &str) -> i32 {
    match state {
        "done" => 1,
        "failed" | "partial" => 3,
        "rejected" => 4,
        _ => 2,
    }
}

/// What a request just made did, as the web's notice.
fn requested(r: &Value) -> String {
    let verb = if s(r, "op") == "ban" { "Ban" } else { "Unban" };
    if s(r, "state") == "approval" {
        format!("{verb} of {} is waiting for approval in Approvals.", s(r, "address"))
    } else {
        format!("{verb} of {} is running; the result appears below.", s(r, "address"))
    }
}

/// The web's isAddress: one IPv4 or IPv6 address, not a range.
fn is_address(text: &str) -> bool {
    let t = text.trim();
    if let Ok(ip) = t.parse::<std::net::IpAddr>() {
        // "01.2.3.4" is refused, as the web's check.
        return !matches!(ip, std::net::IpAddr::V4(_)) || t.split('.').all(|p| p == "0" || !p.starts_with('0'));
    }
    false
}

/// Bans per hour, or per day past 48 hours: (label, bans).
fn bars(points: &[Value]) -> Vec<(String, i64)> {
    let off = wmi_desktop_platform::utc_offset_minutes() as i64 * 60;
    let local = |p: &Value| super::secs(&s(p, "at")).map(|x| super::oncall::stamp(x + off)).unwrap_or_default();
    if points.len() <= 48 {
        return points
            .iter()
            .map(|p| {
                let st = local(p);
                let h = st.get(11..13).and_then(|x| x.parse::<u32>().ok()).unwrap_or(0);
                (format!("{:02}:{} {}", if h % 12 == 0 { 12 } else { h % 12 }, st.get(14..16).unwrap_or("00"), if h < 12 { "AM" } else { "PM" }), n(p, "bans"))
            })
            .collect();
    }
    let mut days: Vec<(String, i64)> = vec![];
    for p in points {
        let day = local(p).get(..10).unwrap_or("").to_string();
        match days.last_mut() {
            Some(d) if d.0 == day => d.1 += n(p, "bans"),
            _ => days.push((day, n(p, "bans"))),
        }
    }
    days
}

fn fleet(p: &super::catalog::Page) -> Value {
    p.items.first().cloned().unwrap_or(Value::Null)
}

/// The addresses (with the search) and the requests; the settings for
/// administrators.
pub async fn extra(client: &wemanageit::Client, admin: bool) -> Value {
    let q = state().search;
    let query: Vec<(&str, &str)> = if q.is_empty() { vec![] } else { vec![("q", q.as_str())] };
    let mut out = json!({
        "addresses": client.call("GET", "/api/fail2ban/addresses", &query, None).await.unwrap_or(Value::Null),
        "requests": client.call("GET", "/api/fail2ban/requests", &[], None).await.unwrap_or(json!([])),
    });
    if admin {
        out["settings"] = client.call("GET", "/api/fail2ban/settings", &[], None).await.unwrap_or(Value::Null);
    }
    out
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::tabs::input;
    use crate::kube::{act, one, row, sec, t, table, two, Cx};
    let now = super::now();
    let v = fleet(p);
    let extra = p.chart.clone().unwrap_or(Value::Null);
    let f = state();
    let can_act = super::is_operator(st);
    let admin = super::is_admin(st);
    st.set_list_crumbs(slint::ModelRc::default());
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(FAIL2BAN.title.into());
    let servers = list(&v, "servers");
    let running = servers.iter().filter(|x| s(x, "state") == "ok").count();
    let mut actions = vec![];
    if can_act && running > 0 {
        actions.push(crate::ActionItem { id: "f2b-ban".into(), label: "Ban Everywhere".into(), primary: false, needs_row: false, danger: true });
    }
    if admin {
        actions.push(crate::ActionItem { id: "f2b-settings".into(), label: "Fail2ban Settings".into(), primary: false, needs_row: false, danger: false });
    }
    let mut bands = vec![];
    if v.is_object() && servers.is_empty() {
        let mut k = sec("f2b-empty", 14, "No Fail2ban Yet");
        k.note = "WeManageIt reads Fail2ban on agent-managed Servers with host management turned on (Server → Host). The agent needs -host-root, or Fail2ban running in a container.".into();
        bands.push(one(k));
    } else if v.is_object() {
        let stat = |label: &str, value: String, detail: String| crate::Stat { label: label.into(), value: value.into(), detail: detail.into(), tone: 0 };
        let mut strip = sec("f2b-strip", 6, "");
        strip.stats = super::model(vec![
            stat("Servers Running Fail2ban", n(&v, "running").to_string(), format!("of {} read", servers.len())),
            stat("Currently Banned", n(&v, "banned").to_string(), String::new()),
            stat("Bans in 24 Hours", n(&v, "bans24h").to_string(), String::new()),
            stat("Servers With a Ban Spike", n(&v, "spiking").to_string(), String::new()),
        ]);
        bands.push(one(strip));
        let rows = servers
            .iter()
            .map(|x| {
                let state = if x["spiking"].as_bool() == Some(true) {
                    t(format!("Ban spike: {} in 15 min", n(x, "recent"))).tone(2)
                } else {
                    let (words, tone) = state_text(&s(x, "state"), &s(x, "message"));
                    t(words).tone(tone)
                };
                let read = s(x, "checkedAt");
                row(vec![
                    t(s(x, "name").into_owned()).link(),
                    state,
                    t(n(x, "jails").to_string()),
                    t(n(x, "banned").to_string()),
                    t(n(x, "bans24h").to_string()),
                    t(if read.is_empty() { "Never".to_string() } else { crate::infra::ago(&read, now) }),
                ])
            })
            .collect();
        let servers_k = crate::kube::scroll(table(
            sec("f2b-servers", 0, "Servers"),
            &["Server", "Fail2ban", "Jails", "Banned", "Bans in 24 h", "Last Read"],
            &[0.17, 0.27, 0.1, 0.12, 0.16, 0.18],
            rows,
        ));
        let b = bars(list(&v, "hourly"));
        let top = b.iter().map(|x| x.1).max().unwrap_or(0);
        let mut chart = sec("f2b-chart", 17, "Bans");
        chart.meta = "Last 7 days".into();
        if top == 0 {
            chart.kind = 5;
            chart.note = "No bans in the last 7 days.".into();
        } else {
            chart.rows = super::model(b.iter().map(|(_, x)| row(vec![t(format!("{}", *x as f64 / top as f64)), t("0"), t("0")])).collect());
            chart.columns =
                super::model(vec![b.first().map(|x| x.0.clone()).unwrap_or_default().into(), b.last().map(|x| x.0.clone()).unwrap_or_default().into()]);
            chart.footer = format!("Up to {top} bans an hour.").into();
            chart.stats = super::model(vec![crate::Stat { label: "Bans".into(), value: "".into(), detail: "".into(), tone: 16 }]);
        }
        bands.push(two(servers_k, chart, 0.66));
    }
    // Banned Addresses: the search, then the addresses.
    let mut acts = vec![act("f2b-find", "Search", false)];
    if !f.search.is_empty() {
        acts.push(act("f2b-clear", "Clear", false));
    }
    let addresses = &extra["addresses"];
    let mut k = if !addresses.is_array() {
        let mut k = sec("f2b-addresses", 2, "Banned Addresses");
        let mut r = row(vec![t("Loading…")]);
        r.kind = 36;
        k.rows = super::model(vec![r]);
        k
    } else if list(&extra, "addresses").is_empty() {
        let mut k = sec("f2b-addresses", 2, "Banned Addresses");
        let mut r = row(vec![t(if f.search.is_empty() { "Nothing is banned." } else { "No banned address matches." })]);
        r.kind = 36;
        k.rows = super::model(vec![r]);
        k
    } else {
        let rows = list(&extra, "addresses")
            .iter()
            .map(|a| {
                let places = list(a, "places");
                let mut where_ = places.iter().take(4).map(|p| format!("{} ({})", s(p, "server"), s(p, "jail"))).collect::<Vec<_>>().join(", ");
                if places.len() > 4 {
                    where_ += &format!(" and {} more", places.len() - 4);
                }
                let mut cells =
                    vec![t(s(a, "address").into_owned()).mono(), t(n(a, "servers").to_string()), t(where_), t(crate::infra::ago(&s(a, "lastSeen"), now))];
                if can_act {
                    let mut b = t("");
                    b.button = if n(a, "servers") > 1 { "Unban Everywhere" } else { "Unban" }.into();
                    cells.push(b);
                }
                row(cells)
            })
            .collect();
        crate::kube::scroll(if can_act {
            table(sec("f2b-addresses", 0, "Banned Addresses"), &["Address", "Servers", "Where", "Last Banned", ""], &[0.18, 0.12, 0.3, 0.18, 0.22], rows)
        } else {
            table(sec("f2b-addresses", 0, "Banned Addresses"), &["Address", "Servers", "Where", "Last Banned"], &[0.22, 0.14, 0.4, 0.24], rows)
        })
    };
    k.meta = "Most widely banned first".into();
    k.bar = super::model(vec![input("", &f.query, "Address or range, such as 203.0.113.0/24", "")]);
    k.bar_acts = super::model(acts);
    bands.push(one(k));
    // Ban and Unban Requests.
    let reqs: Vec<&Value> = list(&extra, "requests").iter().take(20).collect();
    let req = if reqs.is_empty() {
        let mut k = sec("f2b-requests", 2, "Ban and Unban Requests");
        let mut r = row(vec![t("No Ban or Unban requests yet.")]);
        r.kind = 36;
        k.rows = super::model(vec![r]);
        k
    } else {
        let rows = reqs
            .iter()
            .map(|r| {
                let steps = list(r, "steps");
                let mut servers: Vec<String> = vec![];
                let mut jails: Vec<String> = vec![];
                for x in steps {
                    if !servers.contains(&s(x, "server").into_owned()) {
                        servers.push(s(x, "server").into_owned());
                    }
                    if !jails.contains(&s(x, "jail").into_owned()) {
                        jails.push(s(x, "jail").into_owned());
                    }
                }
                let where_ = if servers.len() == 1 { format!("{} · {}", servers[0], jails.join(", ")) } else { format!("{} Servers", servers.len()) };
                let what = t(format!("{} {}", if s(r, "op") == "ban" { "Ban" } else { "Unban" }, s(r, "address")));
                row(vec![
                    what,
                    t(where_),
                    t(s(r, "requestedBy").into_owned()),
                    t(crate::infra::ago(&s(r, "createdAt"), now)),
                    t(request_text(r)).tone(request_tone(&s(r, "state"))),
                ])
            })
            .collect();
        crate::kube::scroll(table(
            sec("f2b-requests", 0, "Ban and Unban Requests"),
            &["Request", "Where", "By", "When", "State"],
            &[0.22, 0.24, 0.14, 0.18, 0.22],
            rows,
        ))
    };
    bands.push(one(req));
    let mut foot = sec("f2b-foot", 32, "");
    foot.rows = super::model(vec![row(vec![t(
        "Ban spikes, protected addresses banned and Fail2ban stopping raise Fail2ban alerts, delivered by your Alerters' rules.",
    )])]);
    bands.push(one(foot));
    crate::panels::show(st, "fail2ban", FAIL2BAN.description, actions, bands);
}

fn data(app: &crate::App) -> Option<(Value, Value)> {
    app.with_ops(|o| if let super::Ops::Catalog(p) = o { Some((fleet(p), p.chart.clone().unwrap_or(Value::Null))) } else { None }).flatten()
}

/// Ban Everywhere: the address, the jail and the running Servers.
fn ban_form(v: &Value) -> Form {
    let running: Vec<(String, String)> =
        list(v, "servers").iter().filter(|x| s(x, "state") == "ok").map(|x| (s(x, "environmentId").into_owned(), s(x, "name").into_owned())).collect();
    let address = F::text("address", "Address")
        .placeholder("203.0.113.5")
        .hint("One IPv4 or IPv6 address, not a range.")
        .required()
        .valid(is_address, "Enter one IPv4 or IPv6 address, not a range.");
    let jail = F::text("jail", "Jail").value("sshd").required();
    let mut servers = F::new("servers", "Servers", Kind::Checks(running.clone()));
    servers.picked = vec![true; running.len()];
    servers.required = true;
    servers.hint = "Servers without this jail are skipped. Banning on several Servers asks you to confirm it's you.".into();
    let mut f = Form::new("f2b-ban", "Ban Everywhere", "POST", "/api/fail2ban/ban", vec![address, jail, servers]);
    f.intro =
        "Fail2ban blocks the address in the jail at once, for the jail's ban time. WeManageIt's own address, yours and the Never Ban list are refused.".into();
    f.submit = "Ban Everywhere".into();
    f.danger = true;
    f.editing = false;
    f.shape = |_, b| {
        if let Some(a) = b["address"].as_str() {
            b["address"] = json!(a.trim());
        }
        if let Some(j) = b["jail"].as_str() {
            b["jail"] = json!(j.trim());
        }
    };
    f.answer = Some(|r| Ok(requested(r)));
    f
}

/// Unban (on one Server) or Unban Everywhere (on all that ban it).
fn unban_form(a: &Value) -> Form {
    let places = list(a, "places");
    let mut ids: Vec<String> = vec![];
    for p in places {
        if !ids.contains(&s(p, "environmentId").into_owned()) {
            ids.push(s(p, "environmentId").into_owned());
        }
    }
    let where_ =
        if n(a, "servers") == 1 { places.first().map(|p| s(p, "server").into_owned()).unwrap_or_default() } else { format!("{} Servers", n(a, "servers")) };
    let mut f = Form::new("f2b-unban", "Unban Address?", "POST", "/api/fail2ban/unban", vec![]);
    f.intro = format!("{} can reach {where_} again until Fail2ban bans it anew. The request may wait for an approval.", s(a, "address"));
    f.submit = "Unban".into();
    f.editing = false;
    f.base = json!({"address": s(a, "address"), "servers": ids});
    f.answer = Some(|r| Ok(requested(r)));
    f
}

const APPROVALS: [(&str, &str); 3] = [("none", "No request"), ("unban", "Unban requests"), ("all", "Ban and Unban requests")];

/// Fail2ban Settings: the Never Ban list, spike thresholds, retention and
/// the approval policy.
fn settings_form(v: &Value) -> Form {
    let num = |key: &'static str, label: &str, value: String| {
        let mut x = F::new(key, label, Kind::Number);
        x.value = value;
        x.required = true;
        x.half = true;
        x
    };
    let mut never = F::new("protected", "Never Ban", Kind::Lines);
    never.value = list(v, "protected").iter().filter_map(Value::as_str).collect::<Vec<_>>().join("\n");
    never.placeholder = "203.0.113.10\n10.0.0.0/8".into();
    never.hint = "Addresses and ranges, one per line: your servers and admin networks. WeManageIt's own address and yours are always protected.".into();
    never.rows = 5;
    let mut spike = num("spikeFactor", "Ban Spike: And This Many Times the Usual", v["spikeFactor"].as_f64().map(|x| x.to_string()).unwrap_or_default());
    spike.hint = "The usual is the jail's median over 7 days.".into();
    let mut events = num("eventDays", "Keep History (Days)", n(v, "eventDays").to_string());
    events.hint = "Ban history holds addresses, which are personal data.".into();
    let mut mode = F::new("approval.mode", "Approval Needed For", Kind::Select(APPROVALS.iter().map(|(a, b)| (a.to_string(), b.to_string())).collect()));
    mode.choose(&s(&v["approval"], "mode"));
    mode.half = true;
    let mut wait = num("approval.expiresHours", "Approvals Wait (Hours)", n(&v["approval"], "expiresHours").to_string());
    wait.setting = "approval".into();
    let mut own = F::new("approval.noSelfApproval", "Whoever asks may not approve their own request", Kind::Check);
    own.on = v["approval"]["noSelfApproval"].as_bool() == Some(true);
    own.setting = "approval".into();
    let mut step = F::new("stepUpFleet", "Confirm who you are before banning or unbanning on several Servers at once", Kind::Check);
    step.on = v["stepUpFleet"].as_bool() == Some(true);
    let fields = vec![
        never,
        num("spikeMinimum", "Ban Spike: At Least This Many Bans in 15 Minutes", n(v, "spikeMinimum").to_string()),
        spike,
        events,
        num("countDays", "Keep Ban Counts (Days)", n(v, "countDays").to_string()),
        mode,
        wait,
        own,
        step,
    ];
    let mut f = Form::new("f2b-settings", "Fail2ban Settings", "PUT", "/api/fail2ban/settings", fields);
    f.wide = true;
    f.submit = "Save Settings".into();
    f.done = "Fail2ban settings saved.".into();
    f.base = v.clone();
    // Approvals Wait and the self-approval rule are off without approvals.
    f.adjust = |f| {
        let off = f.get("approval.mode").is_some_and(|m| m.choice() == "none");
        for x in f.fields.iter_mut().filter(|x| x.setting == "approval") {
            x.disabled = off;
        }
    };
    f.shape = |f, b| {
        for k in ["spikeMinimum", "eventDays", "countDays"] {
            if let Some(x) = b[k].as_f64() {
                b[k] = json!(x as i64);
            }
        }
        if let Some(x) = b["approval"]["expiresHours"].as_f64() {
            b["approval"]["expiresHours"] = json!(x as i64);
        }
        // A turned-off field keeps the value read.
        if b["approval"]["expiresHours"].is_null() {
            b["approval"]["expiresHours"] = f.base["approval"]["expiresHours"].clone();
        }
    };
    (f.adjust)(&mut f);
    f
}

pub fn header(app: &crate::App, id: &str) -> bool {
    let Some((v, extra)) = data(app) else { return false };
    match id {
        "f2b-ban" => app.open_form(ban_form(&v)),
        "f2b-settings" if extra["settings"].is_object() => app.open_form(settings_form(&extra["settings"])),
        _ => return false,
    }
    true
}

pub fn panel_act(app: &crate::App, sid: &str, id: &str, row: i32, _item: i32) {
    let Some((v, extra)) = data(app) else { return };
    let i = row.max(0) as usize;
    match (sid, id) {
        ("f2b-servers", "link") => {
            if let Some(x) = list(&v, "servers").get(i) {
                app.open_server_by_id(s(x, "environmentId").into_owned(), String::new());
            }
        }
        ("f2b-addresses", "cell-button") => {
            if let Some(a) = list(&extra, "addresses").get(i) {
                app.open_form(unban_form(a));
            }
        }
        (_, "f2b-find") => {
            STATE.with(|x| {
                let mut x = x.borrow_mut();
                x.search = x.query.trim().to_string();
            });
            app.ops_tab(0);
        }
        (_, "f2b-clear") => {
            reset();
            app.ops_tab(0);
        }
        _ => {}
    }
}

pub fn panel_edit(app: &crate::App, sid: &str, row: i32, text: &str) {
    if sid == "f2b-addresses" && row == 0 {
        STATE.with(|x| x.borrow_mut().query = text.to_string());
        app.render();
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static FAIL2BAN: Spec = Spec {
    slug: "fail2ban",
    crumb: "Security & Access › Fail2ban",
    title: "Fail2ban",
    description: "Jails and banned addresses on your Servers, read through their agents every 5 minutes.",
    tab_names: &[],
    tabs: &[Tab {
        path: "/api/fail2ban",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Server", 200.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No Fail2ban yet.",
        body: None,
        chart: None,
        demo,
    }],
    web: "/#Fail2ban",
    live: "api:/fail2ban",
    hint: "A Server opens its page · Unban may wait for an approval",
};

fn ago(x: i64) -> String {
    super::oncall::stamp(super::now() - x)
}

/// The web harness's fleet.
fn demo() -> Value {
    let bans = [0, 1, 0, 2, 0, 0, 1, 3, 2, 0, 1, 0, 4, 2, 1, 0, 0, 1, 2, 5, 3, 1, 0, 2];
    let hourly: Vec<Value> = (0..24).map(|i| json!({"at": ago((23 - i) * 3600), "bans": bans[i as usize]})).collect();
    json!([{
        "servers": [
            {"environmentId": "e1", "name": "nas-01", "state": "ok", "version": "1.0.2", "mode": "agent", "message": "", "checkedAt": ago(120), "jails": 3, "banned": 2, "bans24h": 9, "recent": 1, "spiking": false},
            {"environmentId": "e2", "name": "media-02", "state": "ok", "version": "1.0.2", "mode": "agent", "message": "", "checkedAt": ago(180), "jails": 2, "banned": 1, "bans24h": 22, "recent": 6, "spiking": true}
        ],
        "banned": 3, "bans24h": 31, "spiking": 1, "running": 2, "hourly": hourly
    }])
}

pub fn demo_extra() -> Value {
    let place = |env: &str, server: &str, jail: &str, x: i64| json!({"environmentId": env, "server": server, "jail": jail, "bannedAt": ago(x), "endsAt": ago(x - 3600)});
    json!({
        "addresses": [
            {"address": "203.0.113.47", "servers": 2, "places": [place("e1", "nas-01", "sshd", 1800), place("e2", "media-02", "sshd", 2400)], "firstSeen": ago(86400 * 3), "lastSeen": ago(1800)},
            {"address": "198.51.100.152", "servers": 1, "places": [place("e2", "media-02", "nginx-http-auth", 600)], "firstSeen": ago(7200), "lastSeen": ago(600)}
        ],
        "requests": [
            {"id": "fr1", "op": "ban", "address": "192.0.2.77", "jail": "sshd", "steps": [{"environmentId": "e1", "server": "nas-01", "jail": "sshd", "state": "done"}, {"environmentId": "e2", "server": "media-02", "jail": "sshd", "state": "done"}], "state": "done", "requestedBy": "kim", "createdAt": ago(86400)}
        ],
        "settings": {"protected": ["10.0.0.0/8"], "spikeMinimum": 5, "spikeFactor": 3.0, "eventDays": 30, "countDays": 365, "approval": {"mode": "unban", "expiresHours": 24, "noSelfApproval": true}, "stepUpFleet": true, "version": 2}
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn says_fail2ban_as_the_web() {
        assert!(is_address("203.0.113.5"));
        assert!(is_address("2001:db8::1"));
        assert!(!is_address("203.0.113.0/24"));
        assert!(!is_address("01.2.3.4"));
        let r = json!({"op": "unban", "address": "198.51.100.9", "state": "partial", "steps": [{"state": "failed"}, {"state": "done"}]});
        assert_eq!(request_text(&r), "1 of 2 failed");
        assert_eq!(requested(&json!({"op": "ban", "address": "a", "state": "approval"})), "Ban of a is waiting for approval in Approvals.");
        let a = &demo_extra()["addresses"][0];
        assert_eq!(unban_form(a).base["servers"], json!(["e1", "e2"]));
        let b = bars(list(&demo()[0], "hourly"));
        assert_eq!(b.len(), 24);
        assert_eq!(b.iter().map(|x| x.1).sum::<i64>(), 31);
    }

    #[test]
    fn settings_keep_numbers_whole() {
        let f = settings_form(&demo_extra()["settings"]);
        let mut b = f.body();
        (f.shape)(&f, &mut b);
        assert_eq!(b["spikeMinimum"], json!(5));
        assert_eq!(b["approval"]["mode"], "unban");
        assert_eq!(b["protected"], json!(["10.0.0.0/8"]));
    }
}
