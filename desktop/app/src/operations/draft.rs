//! Forms drawn in the page, as the web's in-page forms (Sign-In Settings,
//! a provider's Sign-In Policy): fields read from and written to a draft
//! of the record at JSON pointers, drawn as settings rows. A choice among
//! several (radio) or several ticks take a row each; `rows` says which
//! field and option each row is, so a click or a keystroke finds its field.

use serde_json::{json, Value};

use crate::kube::tabs::{area, check, choose, input, legend, muted};
use crate::KRow;

#[derive(Clone)]
pub enum Kind {
    Text,
    /// A password or key: masked as typed, never filled in from Core.
    Secret,
    /// A whole number.
    Number,
    /// A date box (YYYY-MM-DD).
    Date,
    /// Lines, kept as a list of strings.
    Lines,
    Check,
    /// A drop-down: (value, words).
    Select(Vec<(String, String)>),
    /// One of several, a row each: (value, words, words under).
    #[allow(dead_code)]
    Radio(Vec<(String, String, String)>),
    /// Several ticks into a list: (value, words).
    Checks(Vec<(String, String)>),
    /// Words in the form (muted).
    Note,
}

#[derive(Clone)]
pub struct Field {
    pub ptr: String,
    pub label: String,
    pub hint: String,
    pub placeholder: String,
    pub kind: Kind,
    /// In a cell of the web's form grid (three to a line); else across.
    pub half: bool,
    /// Shown but not editable (fixed once saved).
    pub off: bool,
    /// Its box in monospace (the web's input.mono: a domain, a path).
    pub mono: bool,
}

pub fn field(ptr: impl Into<String>, label: impl Into<String>, kind: Kind) -> Field {
    // Everything takes a cell of the grid but words.
    let half = !matches!(kind, Kind::Note);
    Field { ptr: ptr.into(), label: label.into(), hint: String::new(), placeholder: String::new(), kind, half, off: false, mono: false }
}

pub fn note(words: impl Into<String>) -> Field {
    field("", words, Kind::Note)
}

impl Field {
    pub fn hint(mut self, h: impl Into<String>) -> Field {
        self.hint = h.into();
        self
    }
    pub fn placeholder(mut self, p: impl Into<String>) -> Field {
        self.placeholder = p.into();
        self
    }
    pub fn off(mut self, off: bool) -> Field {
        self.off = off;
        self
    }
    pub fn mono(mut self) -> Field {
        self.mono = true;
        self
    }
}

fn get<'a>(v: &'a Value, ptr: &str) -> &'a Value {
    v.pointer(ptr).unwrap_or(&Value::Null)
}

fn set(v: &mut Value, ptr: &str, x: Value) {
    let mut at = v;
    let parts: Vec<&str> = ptr.trim_start_matches('/').split('/').collect();
    for (i, p) in parts.iter().enumerate() {
        // A number steps into a list (/permissions/0/kind).
        if at.is_array() {
            let Some(item) = p.parse::<usize>().ok().and_then(|ix| at.get_mut(ix)) else { return };
            if i + 1 == parts.len() {
                *item = x;
                return;
            }
            at = item;
            continue;
        }
        if !at.is_object() {
            *at = json!({});
        }
        if i + 1 == parts.len() {
            at[*p] = x;
            return;
        }
        at = &mut at[*p];
    }
}

fn text_of(x: &Value) -> String {
    match x {
        Value::Null => String::new(),
        Value::String(s) => s.clone(),
        other => other.to_string(),
    }
}

/// Where each row came from: (field, option).
pub type Map = Vec<(usize, usize)>;

/// The settings rows for the fields on the draft, the widths that put the
/// half fields on the left, and which field each row is.
pub fn rows(fields: &[Field], v: &Value) -> (Vec<KRow>, Vec<f32>, Map) {
    rows_per(fields, v, 3)
}

/// As rows, with `per` cells to a line: 3 for the three-column grid
/// (cols 3), 2 for the two-column one (widths in pairs).
pub fn rows_per(fields: &[Field], v: &Value, per: usize) -> (Vec<KRow>, Vec<f32>, Map) {
    let mut out = vec![];
    let mut map = vec![];
    let mut half = vec![];
    for (fi, f) in fields.iter().enumerate() {
        let x = get(v, &f.ptr);
        let off = f.off;
        let mut add = |mut r: KRow, oi: usize, h: bool| {
            r.off = r.off || off;
            out.push(r);
            map.push((fi, oi));
            half.push(h);
        };
        match &f.kind {
            Kind::Text | Kind::Number | Kind::Date => {
                // A date's box shows the calendar mark by its placeholder.
                let ph = if matches!(f.kind, Kind::Date) { "yyyy-mm-dd" } else { f.placeholder.as_str() };
                let mut r = input(&f.label, &text_of(x), ph, &f.hint);
                if f.mono {
                    r.cells = crate::operations::model({
                        use slint::Model;
                        let mut c: Vec<crate::KCell> = r.cells.iter().collect();
                        c[0].mono = true;
                        c
                    });
                }
                add(r, 0, f.half);
            }
            Kind::Secret => {
                let mut r = input(&f.label, &text_of(x), &f.placeholder, &f.hint);
                r.cells = crate::operations::model({
                    use slint::Model;
                    let mut c: Vec<crate::KCell> = r.cells.iter().collect();
                    // The box masks what is typed.
                    c[0].tone = 7;
                    c
                });
                add(r, 0, f.half);
            }
            Kind::Lines => {
                let lines: Vec<String> = x.as_array().map(|a| a.iter().map(text_of).collect()).unwrap_or_default();
                let mut r = area(&f.label, &lines.join("\n"), &f.hint);
                if !f.placeholder.is_empty() {
                    r.cells = crate::operations::model({
                        use slint::Model;
                        let mut c: Vec<crate::KCell> = r.cells.iter().collect();
                        c[0].sub = f.placeholder.clone().into();
                        c
                    });
                }
                add(r, 0, f.half);
            }
            Kind::Check => add(check(&f.label, &f.hint, x.as_bool() == Some(true)), 0, f.half),
            Kind::Select(o) => {
                let at = o.iter().position(|(val, _)| *val == text_of(x)).unwrap_or(0);
                add(choose(&f.label, &o.iter().map(|x| x.1.clone()).collect::<Vec<_>>(), at, &f.hint), 0, f.half);
            }
            Kind::Radio(o) => {
                if !f.label.is_empty() {
                    add(muted(&f.label), usize::MAX, false);
                }
                for (oi, (val, words, under)) in o.iter().enumerate() {
                    let mut r = check(words, under, text_of(x) == *val);
                    r.pick = 1;
                    add(r, oi, f.half);
                }
            }
            Kind::Checks(o) => {
                if !f.label.is_empty() {
                    add(legend(&f.label, ""), usize::MAX, false);
                }
                let on: Vec<String> = x.as_array().map(|a| a.iter().map(text_of).collect()).unwrap_or_default();
                for (oi, (val, words)) in o.iter().enumerate() {
                    add(check(words, "", on.contains(val)), oi, f.half);
                }
            }
            Kind::Note => add(muted(&f.label), usize::MAX, false),
        }
    }
    (out, flow_per(&half, per), map)
}

/// The rows flowed three to a line, as the web's auto-fill grid: a row
/// in a cell takes the next cell, one across takes a line of its own.
pub fn flow(cell: &[bool]) -> Vec<f32> {
    flow_per(cell, 3)
}

fn flow_per(cell: &[bool], per: usize) -> Vec<f32> {
    let mut widths = vec![];
    let mut line: Vec<f32> = vec![];
    let close = |line: &mut Vec<f32>, widths: &mut Vec<f32>| {
        if !line.is_empty() {
            line.resize(per, -1.0);
            widths.append(line);
        }
    };
    for (i, c) in cell.iter().enumerate() {
        if *c {
            line.push(i as f32);
            if line.len() == per {
                close(&mut line, &mut widths);
            }
        } else {
            close(&mut line, &mut widths);
            widths.extend([i as f32, -2.0, -1.0].into_iter().take(per));
        }
    }
    close(&mut line, &mut widths);
    widths
}

/// A row across the section after its form rows.
pub fn push_across(k: &mut crate::KSec, r: KRow) {
    use slint::Model;
    let mut rows: Vec<KRow> = k.rows.iter().collect();
    let mut widths: Vec<f32> = k.widths.iter().collect();
    widths.extend([rows.len() as f32, -2.0, -1.0]);
    rows.push(r);
    k.rows = crate::operations::model(rows);
    k.widths = crate::operations::model(widths);
}

/// Typing in row `row`: the field's new text.
pub fn typed(fields: &[Field], v: &mut Value, row: usize, text: &str) -> bool {
    let (_, _, map) = rows(fields, v);
    let Some(&(fi, _)) = map.get(row) else { return false };
    let f = &fields[fi];
    match f.kind {
        Kind::Text | Kind::Secret | Kind::Date => set(v, &f.ptr, json!(text)),
        Kind::Number => set(v, &f.ptr, text.trim().parse::<i64>().map(Value::from).unwrap_or_else(|_| json!(text))),
        Kind::Lines => set(v, &f.ptr, json!(text.split('\n').collect::<Vec<_>>())),
        _ => return false,
    }
    true
}

/// A tick or a radio in row `row`.
pub fn ticked(fields: &[Field], v: &mut Value, row: usize) -> bool {
    let (_, _, map) = rows(fields, v);
    let Some(&(fi, oi)) = map.get(row) else { return false };
    let f = &fields[fi];
    match &f.kind {
        Kind::Check => {
            let on = get(v, &f.ptr).as_bool() == Some(true);
            set(v, &f.ptr, json!(!on));
        }
        Kind::Radio(o) => match o.get(oi) {
            Some((val, _, _)) => set(v, &f.ptr, json!(val)),
            None => return false,
        },
        Kind::Checks(o) => {
            let Some((val, _)) = o.get(oi) else { return false };
            let mut on: Vec<Value> = get(v, &f.ptr).as_array().cloned().unwrap_or_default();
            if let Some(at) = on.iter().position(|x| text_of(x) == *val) {
                on.remove(at);
            } else {
                on.push(json!(val));
            }
            set(v, &f.ptr, Value::Array(on));
        }
        _ => return false,
    }
    true
}

/// A choice picked in row `row`'s drop-down.
pub fn picked(fields: &[Field], v: &mut Value, row: usize, at: usize) -> bool {
    let (_, _, map) = rows(fields, v);
    let Some(&(fi, _)) = map.get(row) else { return false };
    let f = &fields[fi];
    let Kind::Select(o) = &f.kind else { return false };
    let Some((val, _)) = o.get(at) else { return false };
    set(v, &f.ptr, json!(val));
    true
}

/// The draft as Core takes it: lines trimmed without empty ones, numbers
/// as numbers (Err names a field that is not a whole number).
pub fn body(fields: &[Field], v: &Value) -> Result<Value, String> {
    let mut out = v.clone();
    for f in fields {
        match f.kind {
            Kind::Lines => {
                let lines: Vec<String> = get(v, &f.ptr)
                    .as_array()
                    .map(|a| {
                        a.iter().map(text_of).flat_map(|x| x.split(',').map(|y| y.trim().to_string()).collect::<Vec<_>>()).filter(|x| !x.is_empty()).collect()
                    })
                    .unwrap_or_default();
                set(&mut out, &f.ptr, json!(lines));
            }
            Kind::Number => {
                let x = get(v, &f.ptr);
                if x.is_string() {
                    let n = text_of(x).trim().parse::<i64>().map_err(|_| format!("{} must be a whole number.", f.label))?;
                    set(&mut out, &f.ptr, json!(n));
                }
            }
            _ => {}
        }
    }
    Ok(out)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn edits_a_draft() {
        let fields = vec![
            field("/a/order", "Order", Kind::Number),
            field("/mode", "Mode", Kind::Radio(vec![("x".into(), "X".into(), "".into()), ("y".into(), "Y".into(), "".into())])),
            field("/roles", "Roles", Kind::Checks(vec![("viewer".into(), "viewer".into()), ("admin".into(), "admin".into())])),
            field("/domains", "Domains", Kind::Lines),
            field("/on", "On", Kind::Check),
        ];
        let mut v = json!({"a": {"order": 1}, "mode": "x", "roles": ["viewer"], "domains": ["a.com"], "on": false});
        let (rows, widths, map) = rows(&fields, &v);
        assert_eq!(rows.len(), 9);
        // Order; the radio's label across; its options; the legend; the ticks and domains; on.
        assert_eq!(widths, vec![0.0, -1.0, -1.0, 1.0, -2.0, -1.0, 2.0, 3.0, -1.0, 4.0, -2.0, -1.0, 5.0, 6.0, 7.0, 8.0, -1.0, -1.0]);
        assert_eq!(map[3], (1, 1));
        assert!(typed(&fields, &mut v, 0, "12"));
        assert!(ticked(&fields, &mut v, 3));
        assert!(ticked(&fields, &mut v, 6));
        assert!(typed(&fields, &mut v, 7, "a.com\n b.com, c.com\n"));
        assert!(ticked(&fields, &mut v, 8));
        let b = body(&fields, &v).unwrap();
        assert_eq!(b["a"]["order"], 12);
        assert_eq!(b["mode"], "y");
        assert_eq!(b["roles"], json!(["viewer", "admin"]));
        assert_eq!(b["domains"], json!(["a.com", "b.com", "c.com"]));
        assert_eq!(b["on"], true);
        assert!(typed(&fields, &mut v, 0, "x1"));
        assert!(body(&fields, &v).is_err());
    }
}
