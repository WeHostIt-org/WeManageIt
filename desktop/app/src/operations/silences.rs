//! Silences (Observe), as the web's page: Show expired silences, then the
//! silences with their matchers, state, window, comment and author, and
//! Edit and Expire. New Silence and Edit open the web's dialog: matchers
//! (every one must match), how many current alert instances they match,
//! when it starts and ends (with 1, 2, 8 and 24 hour shortcuts), its
//! folder and why. All native: expiring a silence ends it now; Core keeps
//! it, marked expired.

use std::cell::Cell;
use std::rc::Rc;

use serde_json::{json, Value};

use super::catalog::{s, Items, Side, Spec, Tab};
use super::checkouts::{again, arr, data, demo_data, page_data};
use crate::forms::{Field as F, Form, Kind as FK};
use crate::kube::tabs::check;
use crate::kube::{row, sec, t, Cx};
use crate::TableCell;

/// Lucide's plus.
const PLUS: &str = "M5 12h14 M12 5v14";
const OPS: [(&str, &str); 4] = [("=", "equals"), ("!=", "does not equal"), ("=~", "matches the pattern"), ("!~", "does not match the pattern")];
const HOURS: [i64; 4] = [1, 2, 8, 24];
/// The matched instances the dialog lists, as the web's.
const SHOWN: usize = 10;
const LOCAL: &str = "%Y-%m-%dT%H:%M";

thread_local! {
    static SHOW: Cell<bool> = const { Cell::new(false) };
}

// ---- Data ------------------------------------------------------------------------------

/// The silences (read whole: the catalog drops matchers' values), the
/// folders, and the current instances of every rule with any, which the
/// dialog matches against.
pub async fn extra(client: &wemanageit::Client) -> Value {
    let get = |p: String| async move { client.call("GET", &p, &[], None).await };
    let (silences, error) = match get("/api/observe/silences".into()).await {
        Ok(v) => (v, String::new()),
        Err(e) => (Value::Null, crate::pages::explain(&e)),
    };
    let folders = get("/api/dashboard-folders".into()).await.unwrap_or_else(|_| json!([]));
    let rules = get("/api/observe/rules".into()).await.unwrap_or_else(|_| json!([]));
    let mut instances = vec![];
    for r in busy(&rules) {
        if let Ok(list) = get(format!("/api/observe/rules/{}/state", crate::search::encode(&s(&r, "uid")))).await {
            instances.extend(with_rule(&list, &r));
        }
    }
    json!({ "silences": silences, "error": error, "folders": folders, "instances": instances })
}

/// The rules with instances, at most 60, as the web's.
fn busy(rules: &Value) -> Vec<Value> {
    arr(rules).into_iter().filter(|r| r["state"].as_object().is_some_and(|o| o.values().any(|n| n.as_i64().unwrap_or(0) > 0))).take(60).collect()
}

fn with_rule(list: &Value, r: &Value) -> Vec<Value> {
    arr(list)
        .into_iter()
        .map(|mut i| {
            i["rule"] = json!(s(r, "title"));
            i
        })
        .collect()
}

pub fn demo_extra() -> Value {
    let d = demo_data();
    let instances: Vec<Value> =
        busy(&d["/observe/rules"]).iter().flat_map(|r| with_rule(&d[format!("/observe/rules/{}/state", s(r, "uid")).as_str()], r)).collect();
    json!({ "silences": d["/observe/silences"], "error": "", "folders": d["/dashboard-folders"], "instances": instances })
}

/// `silences+expired` shows expired silences too.
pub fn demo_view(which: &str) {
    SHOW.with(|c| c.set(which == "expired"));
}

fn page(app: &crate::App) -> Option<Value> {
    page_data(app).map(|(_, x)| x)
}

fn text_of(v: &Value) -> String {
    match v {
        Value::String(x) => x.clone(),
        Value::Null => String::new(),
        other => other.to_string(),
    }
}

fn matchers_text(v: &Value) -> String {
    arr(&v["matchers"]).iter().map(|m| format!("{}{}\"{}\"", s(m, "name"), s(m, "op"), s(m, "value"))).collect::<Vec<_>>().join(", ")
}

/// The silences shown: expired ones only on request.
fn shown(x: &Value) -> Vec<Value> {
    let all = SHOW.with(Cell::get);
    arr(&x["silences"]).into_iter().filter(|v| all || s(v, "state") != "expired").collect()
}

fn can_write(app: &crate::App) -> bool {
    use slint::ComponentHandle;
    app.ui.upgrade().is_some_and(|ui| super::is_operator(&ui.global::<crate::AppState>()))
}

// ---- The page --------------------------------------------------------------------------

fn silence_row(v: &Value, write: bool) -> crate::KRow {
    let state = s(v, "state").into_owned();
    let (tone, word) = match state.as_str() {
        "active" => (1, "Active".to_string()),
        "pending" => (4, "Starts later".to_string()),
        "expired" => (9, "Expired".to_string()),
        other => (4, other.to_string()),
    };
    let mut st = t("");
    st.lines = super::model(vec![crate::KLine { kind: 2, tone, text: word.into(), ..Default::default() }]);
    let now = super::now();
    let soon = match state.as_str() {
        "active" => format!("Ends {}", crate::infra::ago(&s(v, "endsAt"), now)),
        "pending" => format!("Starts {}", crate::infra::ago(&s(v, "startsAt"), now)),
        _ => String::new(),
    };
    let window = t(format!("{} to {}", super::wscommon::when(&s(v, "startsAt")), super::wscommon::when(&s(v, "endsAt")))).sub(soon);
    let mut cells = vec![t(matchers_text(v)).mono(), st, window, t(s(v, "comment").into_owned()), t(s(v, "createdBy").into_owned())];
    if write {
        let mut b = t("");
        if state != "expired" {
            b.button = "Edit".into();
            b.button2 = "Expire".into();
            b.plain2 = true;
        }
        cells.push(b);
    }
    row(cells)
}

pub fn draw(st: &crate::AppState, p: &super::catalog::Page) {
    use crate::kube::{notice, one};
    let (_, x) = data(p);
    let write = super::is_operator(st);
    st.set_list_crumbs(crate::kube::strings(&["Observe".into(), "Silences".into()]));
    st.set_list_tabs(slint::ModelRc::default());
    st.set_list_title(SILENCES.title.into());
    let mut bands = vec![];
    let error = s(&x, "error");
    if !error.is_empty() {
        bands.push(one(notice(&error, 3)));
    }
    bands.push(one(crate::panels::filters("si-filters", vec![check("Show expired silences", "", SHOW.with(Cell::get))], &[260.0])));
    let list = shown(&x);
    if x["silences"].is_array() && list.is_empty() {
        let mut e = sec("si-empty", 14, "No Silences");
        e.note = "Create one to quiet alerts during planned work. Maintenance windows on rules do this on a schedule.".into();
        bands.push(one(e));
    } else if !list.is_empty() {
        let (cols, widths): (Vec<&str>, Vec<f32>) = if write {
            (vec!["Matchers", "State", "Window", "Comment", "Created By", ""], vec![0.24, 0.11, 0.25, 0.16, 0.09, 0.15])
        } else {
            (vec!["Matchers", "State", "Window", "Comment", "Created By"], vec![0.28, 0.12, 0.28, 0.2, 0.12])
        };
        let mut k = crate::kube::table(sec("si-list", 0, "Silences"), &cols, &widths, list.iter().map(|v| silence_row(v, write)).collect());
        k.meta = list.len().to_string().into();
        bands.push(one(k));
    }
    let head = if write {
        vec![crate::ActionItem { id: "si-new".into(), label: "New Silence".into(), primary: true, needs_row: false, danger: false }]
    } else {
        vec![]
    };
    crate::panels::show(st, "silences", SILENCES.description, head, bands);
}

pub fn header(app: &crate::App, id: &str) -> bool {
    if id != "si-new" {
        return false;
    }
    if let Some(x) = page(app) {
        app.open_form(silence_form(None, &x));
    }
    true
}

pub fn panel_act(app: &Rc<crate::App>, sid: &str, id: &str, row: i32, _item: i32) {
    if (sid, id) == ("si-filters", "toggle") {
        SHOW.with(|c| c.set(!c.get()));
        return app.render();
    }
    if sid != "si-list" || !can_write(app) {
        return;
    }
    let Some(x) = page(app) else { return };
    let Some(v) = shown(&x).into_iter().nth(row.max(0) as usize) else { return };
    match id {
        "cell-button" => app.open_form(silence_form(Some(&v), &x)),
        // Expire ends it now, as the web's (without asking); Core keeps it.
        "cell-button2" => {
            super::vulnerabilities::call(app, "DELETE", format!("/api/observe/silences/{}", crate::search::encode(&s(&v, "id"))), None, |app, _| again(app))
        }
        _ => {}
    }
}

// ---- The dialog ------------------------------------------------------------------------

fn local(iso: &str) -> String {
    super::schedules::local(iso, LOCAL)
}

fn local_now(plus_hours: i64) -> String {
    let ts = jiff::Timestamp::from_second(super::now() + plus_hours * 3600).unwrap_or(jiff::Timestamp::UNIX_EPOCH);
    ts.to_zoned(jiff::tz::TimeZone::system()).strftime(LOCAL).to_string()
}

fn zoned(text: &str) -> Option<jiff::Zoned> {
    text.trim().parse::<jiff::civil::DateTime>().ok().and_then(|d| d.to_zoned(jiff::tz::TimeZone::system()).ok())
}

/// new Date(local).toISOString().
fn iso(text: &str) -> String {
    zoned(text).map(|z| z.timestamp().to_string()).unwrap_or_else(|| text.to_string())
}

fn matcher_fields(n: usize, m: &Value) -> Vec<F> {
    let mut name = F::text("", &format!("Label of matcher {n}")).value(&s(m, "name")).placeholder("label");
    name.button = "Remove".into();
    name.weight = 1.5;
    let mut op = F::new("", &format!("Operator of matcher {n}"), FK::Select(OPS.iter().map(|(v, l)| (v.to_string(), l.to_string())).collect()));
    op.choose(&s(m, "op"));
    op.weight = 1.5;
    let mut value = F::text("", &format!("Value of matcher {n}")).value(&s(m, "value"));
    value.weight = 2.0;
    let mut out = vec![name, op, value];
    for f in &mut out {
        f.inline = true;
        f.group = "m";
        f.frame = 2;
    }
    out
}

/// The matchers as typed, each [name, op, value].
fn matchers_of(f: &Form) -> Vec<Value> {
    let m: Vec<&F> = f.fields.iter().filter(|x| x.group == "m").collect();
    m.chunks(3).filter(|c| c.len() == 3).map(|c| json!({ "name": c[0].value, "op": c[1].choice(), "value": c[2].value })).collect()
}

fn named(f: &Form) -> Vec<Value> {
    matchers_of(f).into_iter().filter(|m| !s(m, "name").is_empty()).collect()
}

fn at(f: &Form, label: &str) -> Option<usize> {
    f.fields.iter().position(|x| x.label == label)
}

fn value(f: &Form, label: &str) -> String {
    at(f, label).map(|i| f.fields[i].value.clone()).unwrap_or_default()
}

/// The web's matches(): every matcher holds for the labels (a missing
/// label is empty; a pattern must match the whole value).
fn matches(ms: &[Value], labels: &Value) -> bool {
    ms.iter().all(|m| {
        let v = labels.get(&*s(m, "name")).map(text_of).unwrap_or_default();
        let want = s(m, "value");
        match &*s(m, "op") {
            "=" => v == want,
            "!=" => v != want,
            "=~" => Pattern::parse(&want).is_some_and(|p| p.full(&v)),
            "!~" => Pattern::parse(&want).is_some_and(|p| !p.full(&v)),
            _ => false,
        }
    })
}

/// The current instances the named matchers match.
fn matched(f: &Form) -> Vec<Value> {
    let ms = named(f);
    if ms.is_empty() {
        return vec![];
    }
    arr(&f.data["instances"])
        .into_iter()
        .filter(|i| {
            let mut labels = if i["labels"].is_object() { i["labels"].clone() } else { json!({}) };
            if labels["alertname"].is_null() {
                labels["alertname"] = i["rule"].clone();
            }
            matches(&ms, &labels)
        })
        .collect()
}

/// How many instances match, and the first ten.
fn adjust(f: &mut Form) {
    let found = matched(f);
    let (said, tone) = if !f.data["instances"].is_array() {
        ("Checking current alert instances…".to_string(), 4)
    } else if found.is_empty() {
        ("Matches no current instance".to_string(), 10)
    } else {
        (format!("Matches {} current {}", found.len(), if found.len() == 1 { "instance" } else { "instances" }), 12)
    };
    let mut k = 0;
    for x in f.fields.iter_mut() {
        match x.about.as_str() {
            "status" => {
                x.table = vec![vec![said.clone()]];
                x.table_tones = vec![tone];
                x.hint = said.clone();
            }
            "match" => {
                let line = found.get(k).map(|i| {
                    let labels = i["labels"]
                        .as_object()
                        .map(|o| o.iter().map(|(a, b)| format!("{a}={}", text_of(b))).collect::<Vec<_>>().join(", "))
                        .unwrap_or_default();
                    let st = s(i, "state").into_owned();
                    let word = if st.is_empty() { st } else { super::rules::state_tone(&st).1 };
                    format!("{}: {labels} ({word})", s(i, "rule"))
                });
                x.hidden = line.is_none();
                let line = line.unwrap_or_default();
                x.table = vec![vec![line.clone()]];
                x.hint = line;
                k += 1;
            }
            _ => {}
        }
    }
}

/// Remove, Add a Matcher, and the hour shortcuts.
fn act(app: &crate::App, i: usize, which: usize) {
    {
        let mut slot = app.form.borrow_mut();
        let Some(f) = slot.as_mut() else { return };
        let Some(button) = f.fields.get(i).map(|x| x.button.clone()) else { return };
        match button.as_str() {
            "Remove" => {
                let end = (i + 3).min(f.fields.len());
                f.fields.drain(i..end);
            }
            "Add a Matcher" => {
                let n = f.fields.iter().filter(|x| x.group == "m").count() / 3 + 1;
                for (k, x) in matcher_fields(n, &json!({ "name": "", "op": "=", "value": "" })).into_iter().enumerate() {
                    f.fields.insert(i + k, x);
                }
            }
            "1 Hour" => {
                let Some(h) = HOURS.get(which) else { return };
                let starts = value(f, "Starts");
                let Some(z) = zoned(&starts) else {
                    if let Some(s) = at(f, "Starts") {
                        f.fields[s].error = "Enter a date and time such as 2026-12-24T21:30.".into();
                    }
                    drop(slot);
                    return app.form_paint(true);
                };
                let ends = (z.timestamp() + jiff::SignedDuration::from_hours(*h)).to_zoned(jiff::tz::TimeZone::system()).strftime(LOCAL).to_string();
                if let Some(e) = at(f, "Ends") {
                    f.fields[e].value = ends;
                    f.fields[e].error.clear();
                }
            }
            _ => return,
        }
        // The matchers keep their numbers in order.
        for (n, x) in f.fields.iter_mut().filter(|x| x.group == "m").enumerate() {
            let which = ["Label", "Operator", "Value"][n % 3];
            x.label = format!("{which} of matcher {}", n / 3 + 1);
        }
        adjust(f);
    }
    app.form_paint(true);
}

/// New Silence, or Edit: the web's SilenceForm.
fn silence_form(v: Option<&Value>, x: &Value) -> Form {
    let list = v.map(|v| arr(&v["matchers"])).unwrap_or_else(|| vec![json!({ "name": "alertname", "op": "=", "value": "" })]);
    let mut legend = F::new("", "Matchers: every one must match", FK::Note);
    legend.item = 6;
    legend.frame = 1;
    let mut fields = vec![legend];
    for (n, m) in list.iter().enumerate() {
        fields.extend(matcher_fields(n + 1, m));
    }
    let mut more = F::new("", "", FK::Note);
    more.button = "Add a Matcher".into();
    more.lead = PLUS;
    more.frame = 3;
    fields.push(more);
    let mut status = F::line("", &[("", 10)]);
    status.about = "status".into();
    fields.push(status);
    for _ in 0..SHOWN {
        let mut l = F::line("", &[("", 4)]);
        l.about = "match".into();
        l.hidden = true;
        fields.push(l);
    }
    let when = |label: &str, at: String| {
        F::text("", label)
            .value(&at)
            .required()
            .half()
            .placeholder("2026-12-24T21:30")
            .valid(|t| zoned(t).is_some(), "Enter a date and time such as 2026-12-24T21:30.")
    };
    fields.push(when("Starts", v.map(|v| local(&s(v, "startsAt"))).unwrap_or_else(|| local_now(0))));
    fields.push(when("Ends", v.map(|v| local(&s(v, "endsAt"))).unwrap_or_else(|| local_now(2))));
    let mut folders = vec![(String::new(), "General".to_string())];
    folders.extend(arr(&x["folders"]).iter().map(|f| (s(f, "id").into_owned(), s(f, "title").into_owned())));
    let mut folder =
        F::new("", "Folder", FK::Select(folders)).half().hint("The silence applies to rules in this folder; General applies everywhere you may silence.");
    folder.choose(&v.map(|v| s(v, "folderId").into_owned()).unwrap_or_default());
    folder.ends_row = true;
    fields.push(folder);
    let mut hours = F::new("", "", FK::Note);
    hours.button = "1 Hour".into();
    hours.button2 = "2 Hours".into();
    hours.button3 = "8 Hours".into();
    hours.button4 = "24 Hours".into();
    fields.push(hours);
    let mut comment = F::new("", "Comment", FK::Multi).value(&v.map(|v| s(v, "comment").into_owned()).unwrap_or_default()).required();
    comment.rows = 2;
    fields.push(comment);
    let (method, path) = match v {
        Some(v) => ("PUT", format!("/api/observe/silences/{}", crate::search::encode(&s(v, "id")))),
        None => ("POST", "/api/observe/silences".to_string()),
    };
    let mut f = Form::new("si-silence", if v.is_some() { "Edit Silence" } else { "New Silence" }, method, path, fields);
    // The web's Observe dialog: its buttons at the left.
    f.left = true;
    f.wide = true;
    f.submit = if v.is_some() { "Save the Silence" } else { "Create the Silence" }.into();
    f.data = json!({ "instances": x["instances"] });
    f.ready = |f| !named(f).is_empty();
    f.adjust = adjust;
    f.act = Some(act);
    f.shape = |f, body| {
        *body = json!({
            "matchers": named(f),
            "startsAt": iso(&value(f, "Starts")),
            "endsAt": iso(&value(f, "Ends")),
            "comment": value(f, "Comment"),
            "folderId": at(f, "Folder").map(|i| f.fields[i].choice().to_string()).unwrap_or_default(),
        })
    };
    f.saved = Some(again);
    adjust(&mut f);
    f
}

// ---- Patterns --------------------------------------------------------------------------

/// A JavaScript regular expression, enough of one for label values:
/// literals, ., classes, \d \w \s, groups, |, and * + ? {m,n}.
enum Atom {
    Lit(char),
    Any,
    Class(Vec<(char, char)>, bool),
    Group(Vec<Vec<Piece>>),
    Start,
    End,
}

struct Piece {
    atom: Atom,
    min: usize,
    max: usize,
}

struct Pattern(Vec<Vec<Piece>>);

fn escape_class(c: char) -> Option<(Vec<(char, char)>, bool)> {
    let digits = vec![('0', '9')];
    let word = vec![('a', 'z'), ('A', 'Z'), ('0', '9'), ('_', '_')];
    let space = vec![(' ', ' '), ('\t', '\r'), ('\u{a0}', '\u{a0}')];
    Some(match c {
        'd' => (digits, false),
        'D' => (digits, true),
        'w' => (word, false),
        'W' => (word, true),
        's' => (space, false),
        'S' => (space, true),
        _ => return None,
    })
}

fn escaped(c: char) -> char {
    match c {
        'n' => '\n',
        't' => '\t',
        'r' => '\r',
        other => other,
    }
}

impl Pattern {
    fn parse(p: &str) -> Option<Pattern> {
        let c: Vec<char> = p.chars().collect();
        let mut i = 0;
        let alt = Self::alt(&c, &mut i)?;
        (i == c.len()).then_some(Pattern(alt))
    }

    fn alt(c: &[char], i: &mut usize) -> Option<Vec<Vec<Piece>>> {
        let mut out = vec![Self::seq(c, i)?];
        while *i < c.len() && c[*i] == '|' {
            *i += 1;
            out.push(Self::seq(c, i)?);
        }
        Some(out)
    }

    fn seq(c: &[char], i: &mut usize) -> Option<Vec<Piece>> {
        let mut out = vec![];
        while *i < c.len() && c[*i] != '|' && c[*i] != ')' {
            let atom = match c[*i] {
                '(' => {
                    *i += 1;
                    if c.get(*i) == Some(&'?') {
                        if c.get(*i + 1) != Some(&':') {
                            return None;
                        }
                        *i += 2;
                    }
                    let g = Self::alt(c, i)?;
                    if c.get(*i) != Some(&')') {
                        return None;
                    }
                    *i += 1;
                    Atom::Group(g)
                }
                '[' => {
                    *i += 1;
                    let not = c.get(*i) == Some(&'^');
                    if not {
                        *i += 1;
                    }
                    let mut ranges = vec![];
                    loop {
                        let x = *c.get(*i)?;
                        *i += 1;
                        if x == ']' {
                            break;
                        }
                        let lo = if x == '\\' {
                            let e = *c.get(*i)?;
                            *i += 1;
                            if let Some((r, false)) = escape_class(e) {
                                ranges.extend(r);
                                continue;
                            }
                            escaped(e)
                        } else {
                            x
                        };
                        if c.get(*i) == Some(&'-') && c.get(*i + 1).is_some_and(|n| *n != ']') {
                            let mut hi = c[*i + 1];
                            *i += 2;
                            if hi == '\\' {
                                hi = escaped(*c.get(*i)?);
                                *i += 1;
                            }
                            if hi < lo {
                                return None;
                            }
                            ranges.push((lo, hi));
                        } else {
                            ranges.push((lo, lo));
                        }
                    }
                    Atom::Class(ranges, not)
                }
                '.' => {
                    *i += 1;
                    Atom::Any
                }
                '^' => {
                    *i += 1;
                    Atom::Start
                }
                '$' => {
                    *i += 1;
                    Atom::End
                }
                '\\' => {
                    let e = *c.get(*i + 1)?;
                    *i += 2;
                    match escape_class(e) {
                        Some((r, not)) => Atom::Class(r, not),
                        None => Atom::Lit(escaped(e)),
                    }
                }
                '*' | '+' | '?' => return None,
                x => {
                    *i += 1;
                    Atom::Lit(x)
                }
            };
            let (min, max) = Self::times(c, i)?;
            if *i < c.len() && c[*i] == '?' && (min, max) != (1, 1) {
                *i += 1;
            }
            out.push(Piece { atom, min, max });
        }
        Some(out)
    }

    /// A quantifier after an atom; `{` that is not one is a literal brace
    /// next time round, as in JavaScript.
    fn times(c: &[char], i: &mut usize) -> Option<(usize, usize)> {
        match c.get(*i) {
            Some('*') => {
                *i += 1;
                Some((0, usize::MAX))
            }
            Some('+') => {
                *i += 1;
                Some((1, usize::MAX))
            }
            Some('?') => {
                *i += 1;
                Some((0, 1))
            }
            Some('{') => {
                let end = c[*i..].iter().position(|x| *x == '}').map(|e| *i + e);
                let inner: String = end.map(|e| c[*i + 1..e].iter().collect()).unwrap_or_default();
                let (a, b) = match inner.split_once(',') {
                    Some((a, b)) => (a.to_string(), Some(b.to_string())),
                    None => (inner.clone(), None),
                };
                let Ok(min) = a.parse::<usize>() else { return Some((1, 1)) };
                let max = match b.as_deref() {
                    None => min,
                    Some("") => usize::MAX,
                    Some(b) => match b.parse::<usize>() {
                        Ok(m) => m,
                        Err(_) => return Some((1, 1)),
                    },
                };
                if max < min {
                    return None;
                }
                *i = end? + 1;
                Some((min, max))
            }
            _ => Some((1, 1)),
        }
    }

    fn full(&self, v: &str) -> bool {
        let s: Vec<char> = v.chars().collect();
        Self::alt_ends(&self.0, &s, 0).contains(&s.len())
    }

    fn alt_ends(alt: &[Vec<Piece>], s: &[char], at: usize) -> Vec<usize> {
        let mut out = vec![];
        for seq in alt {
            let mut now = vec![at];
            for p in seq {
                now = Self::piece_ends(p, s, &now);
                if now.is_empty() {
                    break;
                }
            }
            out.extend(now);
        }
        out.sort_unstable();
        out.dedup();
        out
    }

    fn piece_ends(p: &Piece, s: &[char], from: &[usize]) -> Vec<usize> {
        let mut out: Vec<usize> = if p.min == 0 { from.to_vec() } else { vec![] };
        let mut cur = from.to_vec();
        let mut count = 0;
        while count < p.max && count <= s.len() + 1 {
            count += 1;
            let mut next: Vec<usize> = cur.iter().flat_map(|at| Self::atom_ends(&p.atom, s, *at)).collect();
            next.sort_unstable();
            next.dedup();
            if next.is_empty() {
                break;
            }
            if count >= p.min {
                out.extend(&next);
            }
            if next == cur {
                break;
            }
            cur = next;
        }
        out.sort_unstable();
        out.dedup();
        out
    }

    fn atom_ends(a: &Atom, s: &[char], at: usize) -> Vec<usize> {
        let ch = s.get(at).copied();
        match a {
            Atom::Lit(c) => (ch == Some(*c)).then_some(at + 1).into_iter().collect(),
            Atom::Any => ch.filter(|c| *c != '\n').map(|_| at + 1).into_iter().collect(),
            Atom::Class(r, not) => ch.filter(|c| r.iter().any(|(lo, hi)| lo <= c && c <= hi) != *not).map(|_| at + 1).into_iter().collect(),
            Atom::Group(g) => Self::alt_ends(g, s, at),
            Atom::Start => (at == 0).then_some(at).into_iter().collect(),
            Atom::End => (at == s.len()).then_some(at).into_iter().collect(),
        }
    }
}

// ---- The demo --------------------------------------------------------------------------

pub fn demo_form(id: &str) -> Option<Form> {
    let x = demo_extra();
    match id {
        "new" => Some(silence_form(None, &x)),
        "edit" => arr(&x["silences"]).into_iter().find(|v| s(v, "id") == "si1").map(|v| silence_form(Some(&v), &x)),
        _ => None,
    }
}

fn cells(_v: &Value, _: i64) -> Vec<TableCell> {
    vec![]
}

fn side(_v: &Value, _: i64) -> Side {
    Side::default()
}

pub static SILENCES: Spec = Spec {
    slug: "silences",
    crumb: "Observe › Silences",
    title: "Silences",
    description: "Alerts whose labels match a silence keep their state but do not notify",
    tab_names: &[],
    // The tab's list goes unused: the page reads the silences again whole
    // (extra), since the catalog drops matchers' values.
    tabs: &[Tab {
        path: "/api/observe/silences",
        query: &[],
        items: Items::With(super::notifyboard::whole),
        admin: false,
        columns: &[("Matchers", 320.0)],
        cells,
        side,
        detail: None,
        stats: None,
        toolbar: &[],
        acts: &[],
        empty: "No silences.",
        body: None,
        chart: None,
        demo: || json!([demo_data()["/observe/silences"]]),
    }],
    web: "/#observe/silences",
    live: "api:/observe/silences",
    hint: "",
};

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn saving_a_silence_sends_what_the_web_sends() {
        let f = demo_form("edit").expect("edit");
        assert_eq!(f.method, "PUT");
        assert_eq!(f.path, "/api/observe/silences/si1");
        assert_eq!(f.submit, "Save the Silence");
        let b = f.body();
        let si1 = arr(&demo_data()["/observe/silences"]).into_iter().find(|v| s(v, "id") == "si1").expect("si1");
        assert_eq!(b["matchers"], json!([{ "name": "alertname", "op": "=", "value": "High CPU" }, { "name": "instance", "op": "=", "value": "web-02" }]));
        assert_eq!(b["comment"], "Kernel update on web-02");
        assert_eq!(b["folderId"], "df1");
        assert_eq!(b.as_object().map(|o| o.len()), Some(5));
        // The window round-trips through the minute boxes, as the web's.
        let secs = |v: &Value| v.as_str().and_then(|t| t.parse::<jiff::Timestamp>().ok()).map(|t| t.as_second()).expect("a time");
        assert!((secs(&b["startsAt"]) - secs(&si1["startsAt"])).abs() < 60);
        assert!((secs(&b["endsAt"]) - secs(&si1["endsAt"])).abs() < 60);
        // It matches web-02's High CPU instance.
        assert_eq!(matched(&f).len(), 1);
    }

    #[test]
    fn a_new_silence_starts_as_the_webs() {
        let f = demo_form("new").expect("new");
        assert_eq!(f.method, "POST");
        assert_eq!(f.path, "/api/observe/silences");
        assert_eq!(matchers_of(&f), vec![json!({ "name": "alertname", "op": "=", "value": "" })]);
        // alertname="" matches nothing: every instance has a rule.
        assert!(matched(&f).is_empty());
        assert_eq!(f.body()["folderId"], "");
    }

    #[test]
    fn patterns_match_whole_values() {
        let m = |p: &str, v: &str| Pattern::parse(p).is_some_and(|x| x.full(v));
        assert!(m("payments|billing", "billing"));
        assert!(!m("pay", "payments"));
        assert!(m("web-0[1-3]", "web-02"));
        assert!(m("web-\\d+", "web-12"));
        assert!(m("(?:db|cache)-0.", "cache-01"));
        assert!(m("a{2,3}b?", "aaa"));
        assert!(!m("a{2,3}", "aaaa"));
        assert!(m(".*", ""));
        assert!(Pattern::parse("(").is_none());
        let labels = json!({ "team": "payments", "alertname": "Payments 5xx" });
        assert!(matches(&[json!({ "name": "team", "op": "=~", "value": "payments|billing" })], &labels));
        assert!(matches(&[json!({ "name": "env", "op": "!=", "value": "prod" })], &labels));
        assert!(!matches(&[json!({ "name": "team", "op": "!~", "value": "pay.*" })], &labels));
    }
}
