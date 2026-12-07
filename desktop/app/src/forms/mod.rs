//! The shared form layer: a form is a list of [`Field`]s, drawn by
//! ui/components/form.slint in the page's side panel (as the web's editors)
//! or as a dialog. The engine checks required fields and numbers, shows
//! Core's error in the form, keeps the form open until it is saved, and
//! shows a secret Core returns once (a new token or key) in the one-time
//! secret dialog, which clears it when it closes.
//!
//! An edit form reads the record from Core when it opens (record.rs): its
//! fields show what Core holds, and the body sent back starts from the
//! record cut to Core's input, so settings the form does not show are kept.
//! Secret fields are never filled in; left empty they keep the stored value.
//!
//! The forms themselves are in the area modules (integrations.rs, …).

mod errors;
pub mod fleets;
pub mod infra;
pub mod integrations;
pub mod notify;
pub mod ops;
pub mod security;

/// How a page looks around its forms, as the web draws it.
pub struct Look {
    pub slug: &'static str,
    pub tab: i32,
    /// The header's primary button: (form id, label).
    pub add: Option<(&'static str, &'static str)>,
    /// The empty page's panel: (title, text); its button is `add`.
    pub empty: Option<(&'static str, &'static str)>,
    /// The side panel before a row is chosen: (title, text).
    pub side: Option<(&'static str, &'static str)>,
    /// Choosing a row opens this form for it (the web's list and editor).
    pub edit: Option<&'static str>,
    /// The list is drawn as cards, as the web's.
    pub cards: bool,
    /// Cards to a row (0: two beside a panel, else three).
    pub per_row: i32,
    /// The widest a card grows (0: no limit), for the web's card column.
    pub card_width: f32,
    /// The web's plain stacked list: rows split by a rule, buttons right.
    pub flat: bool,
    /// Each card carries its own buttons (the row's side buttons).
    pub buttons: bool,
    /// No detail panel beside the list: the web page has none.
    pub side_off: bool,
    /// Tabs as the web's navigation down the left.
    pub tabs_side: bool,
    /// The page has a filter box, as the web's; otherwise none shows.
    pub filter: Option<&'static str>,
    /// Where inline forms sit: 0 beside the list, 1 under it, 2 above it,
    /// 3 in place of it (the page is the form).
    pub place: i32,
    /// A form the page always shows (the web's inline New… form).
    pub start: Option<&'static str>,
    /// What a card shows, as the web's card: (label, cell) lines after the
    /// title. None draws the table's cells, unlabelled when `bare`.
    pub card: Option<CardFn>,
    pub bare: bool,
}

/// A card's lines: an empty label draws the cell alone.
pub type CardFn = fn(&Value, i64) -> Vec<(&'static str, crate::TableCell)>;

/// A Look with nothing set: a table, as before.
pub const BASE: Look = Look {
    slug: "",
    tab: 0,
    add: None,
    empty: None,
    side: None,
    edit: None,
    cards: false,
    per_row: 0,
    card_width: 0.0,
    flat: false,
    buttons: false,
    side_off: false,
    tabs_side: false,
    filter: None,
    place: 0,
    start: None,
    card: None,
    bare: false,
};

/// The look of a catalog page's tab.
pub fn look(slug: &str, tab: i32) -> Option<&'static Look> {
    integrations::LOOKS.iter().chain(notify::LOOKS.iter()).chain(security::LOOKS.iter()).find(|l| l.slug == slug && l.tab == tab)
}

/// Opens the form a button names, for the chosen item; false when the id
/// is not a form.
pub fn open(app: &App, id: &str, item: Option<&Value>) -> bool {
    notify::open(app, id) || security::open(app, id) || integrations::open(app, id, item)
}

/// Runs a row's button that shows a secret once (after any confirm); false
/// when the id is an ordinary request.
pub fn act(app: &App, id: &str, path: &str) -> bool {
    integrations::act(app, id, path)
}

/// `--demo`: a form drawn with sample choices, without a server.
pub fn demo(s: &AppState, id: &str, item: Option<&Value>) {
    if let Some(mut f) = integrations::demo(id, item).or_else(|| notify::demo(id)).or_else(|| security::demo(id)) {
        (f.adjust)(&mut f);
        paint(s, &f, true);
        s.set_form_open(true);
    }
}

use std::rc::Rc;

use serde_json::{json, Map, Value};
use slint::{ComponentHandle, ModelRc, SharedString, VecModel};

use crate::stepup::Retry;
use crate::{on_ui, ActionItem, App, AppState, FormCell, FormCheck, FormField, FormIndex};

/// A rule a text field must follow, and what to say when it does not.
pub type Rule = (fn(&str) -> bool, &'static str);
/// Reads Core's answer as an outcome (Ok) or an error (Err).
pub type Answer = fn(&Value) -> Result<String, String>;

/// What a field is.
// Lines, Check and Number serve the forms of the later areas.
#[allow(dead_code)]
#[derive(Clone, Debug, PartialEq)]
pub enum Kind {
    Text,
    /// A password, token or key: never filled in; empty keeps the stored one
    /// when editing.
    Secret,
    /// Several lines of text, sent as text.
    Multi,
    /// Several lines, sent as a list of the non-empty lines.
    Lines,
    /// A choice from a list: (value sent, label shown).
    Select(Vec<(String, String)>),
    /// A choice shown as buttons side by side.
    Choice(Vec<(String, String)>),
    /// A choice shown as radio buttons, one a line (the web's radio group).
    Radio(Vec<(String, String)>),
    Check,
    /// Several check boxes, sent as the list of the chosen values.
    Checks(Vec<(String, String)>),
    Number,
    /// Text only, not sent.
    Note,
}

/// Whether a form only asks to confirm: a dialog with a submit button and
/// nothing to fill in (only words). Its Cancel takes the focus first, as
/// the web's confirm dialog.
pub fn is_confirm(f: &Form) -> bool {
    !f.inline && !f.loading && !f.submit.is_empty() && f.fields.iter().all(|x| matches!(x.kind, Kind::Note))
}

/// Whether a button's words name an action that destroys or takes away
/// (Delete Rule, Remove Group, Revoke Key, Purge, Force Delete).
pub fn destructive(label: &str) -> bool {
    label.split_whitespace().any(|w| matches!(w, "Delete" | "Remove" | "Revoke" | "Purge" | "Destroy" | "Wipe" | "Erase"))
}

/// The line each choice of a boxed radio group sits on, wrapping as the
/// web's flex row does in its 540px dialog: about 7.3px a character at
/// 15px, the 16px circle and 6px gap, 18px between choices, 470px a line.
pub fn wrap_lines(options: &[&str]) -> Vec<i32> {
    let (mut line, mut used) = (0, 0.0f32);
    options
        .iter()
        .map(|o| {
            let w = o.chars().count() as f32 * 7.3 + 22.0;
            if used > 0.0 && used + 18.0 + w > 470.0 {
                line += 1;
                used = w;
            } else {
                used += if used > 0.0 { 18.0 + w } else { w };
            }
            line
        })
        .collect()
}

/// The line each pill of a segmented choice sits on (item 17): about
/// 7px a character at 14px, the radio, gap and padding 48px, 6px between
/// pills, 860px a line (a wide dialog).
pub fn segment_lines(options: &[&str]) -> Vec<i32> {
    let (mut line, mut used) = (0, 0.0f32);
    options
        .iter()
        .map(|o| {
            let w = o.chars().count() as f32 * 7.0 + 48.0;
            if used > 0.0 && used + 6.0 + w > 860.0 {
                line += 1;
                used = w;
            } else {
                used += if used > 0.0 { 6.0 + w } else { w };
            }
            line
        })
        .collect()
}

#[derive(Clone, Debug)]
pub struct Field {
    /// Where the value goes in the body (`a.b` for nested); empty for a
    /// field the form uses itself (not sent).
    pub key: &'static str,
    pub label: String,
    pub hint: String,
    pub placeholder: String,
    pub kind: Kind,
    pub required: bool,
    /// Shows the "Required" marker without checking the value here (the
    /// server checks it; a stored secret left empty is kept).
    pub marked: bool,
    pub disabled: bool,
    pub hidden: bool,
    pub value: String,
    pub chosen: usize,
    pub on: bool,
    pub picked: Vec<bool>,
    pub error: String,
    /// The person changed it, so leaving it checks it (the web's blur check).
    pub edited: bool,
    /// A rule the text must follow, and what to say when it does not.
    pub valid: Option<Rule>,
    /// Half the width: two half fields in a row sit side by side, as the
    /// web's form grid.
    pub half: bool,
    /// Lines a several-line box shows; 0 for the dialog's default.
    pub rows: u32,
    /// Check boxes side by side, as the web's row of days.
    pub across: bool,
    /// Buttons after the field (Remove, Add Window; Earlier and Later);
    /// the form's `press` handles them. On a note, its label sits before
    /// them on the same line.
    pub button: String,
    pub button2: String,
    pub button3: String,
    /// A fourth (the web's Save Workflow after three others).
    pub button4: String,
    /// Which rows a form shows together (its adjust reads it); not drawn.
    pub group: &'static str,
    /// Buttons shown but not usable: 1 the first, 2 the second, 4 the third.
    pub button_off: u8,
    /// The web's fieldset frame round several rows: 1 opens it, 2 is
    /// inside, 3 closes it; 4 frames one row alone.
    pub frame: u8,
    /// The web's gray group round several rows (Procedures' stages), its
    /// framed rows white cards inside it: 1 opens it, 2 is inside, 3
    /// closes it.
    pub shade: u8,
    /// A half field that ends its row: nothing goes beside it (the web's
    /// odd field at the end of a form-grid).
    pub ends_row: bool,
    /// A third of a row: up to three such fields go side by side (the
    /// web's three-column form-grid).
    pub third: bool,
    /// A quarter of a row: up to four such fields side by side, their
    /// boxes at the bottom (the web's four-column ox-grid).
    pub quarter: bool,
    /// A settings form's row starts here: its title and what it is for,
    /// drawn on the left (the web's Stack settings).
    pub setting: String,
    pub about: String,
    /// A settings form's card starts here, under this heading.
    pub card: String,
    /// A code box: monospace, with its label and this tag in a bar over it.
    pub mono: bool,
    pub tag: String,
    /// A table under the field: heads, rows, and each row's badge tone.
    pub table_head: Vec<String>,
    pub table: Vec<Vec<String>>,
    pub table_tones: Vec<i32>,
    /// Small words under a row's badge.
    pub table_notes: Vec<String>,
    /// Small muted words under each cell (the web's row-detail).
    pub table_details: Vec<Vec<String>>,
    /// The column drawn as the badge when tones are given (-1: the last).
    pub badge_col: i32,
    /// A button in each row's last cell; it presses the field's button
    /// with 100 + the row.
    pub table_button: String,
    /// The button as an icon (an SVG path; table_button is its label).
    pub table_icon: String,
    /// Per row: 1 the first cell is a link (pressing 200 + the row), 2 no
    /// button in that row, 4 a folder icon, 8 a file icon.
    pub table_marks: Vec<i32>,
    /// Badges at the end of a row and their tones (0 neutral, 1 good, 2
    /// warning, 3 bad): the web's agent option tags.
    pub chips: Vec<(String, i32)>,
    /// Which of a note's buttons shows pressed (-1: none), the web's
    /// aria-pressed toggles; -2 draws the first as the primary button.
    pub pressed: i32,
    /// 1: a row of a list (bold label, hint and mono tag under it, buttons
    /// at the end, a rule under it); 2: a heading inside the form; 15: a
    /// notice in a gray box (its hint); 17: a radio choice as the web's
    /// segmented pills under a small bold label; 16: a stage heading (its tag a big
    /// number, then its label and box, then its buttons beside it, the
    /// first two arrows).
    pub item: i32,
    /// A line under each radio or check box option (the web's choice
    /// descriptions), and the options that cannot be chosen.
    pub notes: Vec<String>,
    pub offs: Vec<bool>,
    /// A box of a line of boxes without labels (the web's port and route
    /// rows): the line starts at a field with a button (drawn as a trash
    /// icon at its end) and takes the inline fields after it; weight is
    /// its share of the line.
    pub inline: bool,
    pub weight: f32,
    /// In a line of boxes: the box at this width rather than a share of
    /// the line, words before it (wrapped at efore_w px when set) or its
    /// label above it (the web's ox-query head and ox-options).
    pub px: f32,
    pub before: String,
    pub before_w: f32,
    pub above: bool,
    /// A framed row on the raised panel colour (the web's ox-expr).
    pub tint: bool,
    /// An icon path before the field's first button.
    pub lead: &'static str,
    /// An icon path before its second button.
    pub lead2: &'static str,
}

impl Field {
    pub fn new(key: &'static str, label: &str, kind: Kind) -> Field {
        let picked = match &kind {
            Kind::Checks(o) => vec![false; o.len()],
            _ => vec![],
        };
        Field {
            key,
            label: label.into(),
            hint: String::new(),
            placeholder: String::new(),
            kind,
            required: false,
            marked: false,
            disabled: false,
            hidden: false,
            value: String::new(),
            chosen: 0,
            on: false,
            picked,
            error: String::new(),
            edited: false,
            valid: None,
            half: false,
            rows: 0,
            across: false,
            button: String::new(),
            button2: String::new(),
            button3: String::new(),
            button4: String::new(),
            group: "",
            button_off: 0,
            frame: 0,
            shade: 0,
            ends_row: false,
            third: false,
            quarter: false,
            setting: String::new(),
            about: String::new(),
            card: String::new(),
            mono: false,
            tag: String::new(),
            table_head: vec![],
            table: vec![],
            table_tones: vec![],
            table_notes: vec![],
            table_details: vec![],
            badge_col: -1,
            table_button: String::new(),
            table_icon: String::new(),
            table_marks: vec![],
            chips: vec![],
            pressed: -1,
            item: 0,
            notes: vec![],
            offs: vec![],
            inline: false,
            weight: 1.0,
            px: 0.0,
            before: String::new(),
            before_w: 0.0,
            above: false,
            tint: false,
            lead: "",
            lead2: "",
        }
    }
    /// Starts a settings row with its title and what it is for.
    pub fn setting(mut self, title: &str, about: &str) -> Field {
        self.setting = title.into();
        self.about = about.into();
        self
    }
    /// A line of styled pieces (the web's lists of bold names, mono
    /// images, muted words and badges): each piece with its style, 0 plain,
    /// 1 bold, 2 mono, 3 mono muted, 4 small muted, 5 a heading, 10-13 a
    /// badge (neutral, good, warn, bad), 20 a link, 21 a folder link, 22 a
    /// secret link, 24 a closed disclosure, 25 an open one; a link or
    /// disclosure presses the
    /// field's button with its piece's place.
    pub fn line(key: &'static str, pieces: &[(&str, i32)]) -> Field {
        let mut f = Field::new(key, "", Kind::Note);
        f.item = 3;
        f.table = vec![pieces.iter().map(|p| p.0.to_string()).collect()];
        f.table_tones = pieces.iter().map(|p| p.1).collect();
        f
    }
    pub fn half(mut self) -> Field {
        self.half = true;
        self
    }
    pub fn third(mut self) -> Field {
        self.third = true;
        self
    }
    pub fn quarter(mut self) -> Field {
        self.third = true;
        self.quarter = true;
        self
    }
    pub fn text(key: &'static str, label: &str) -> Field {
        Field::new(key, label, Kind::Text)
    }
    pub fn required(mut self) -> Field {
        self.required = true;
        self
    }
    pub fn hint(mut self, h: &str) -> Field {
        self.hint = h.into();
        self
    }
    pub fn placeholder(mut self, p: &str) -> Field {
        self.placeholder = p.into();
        self
    }
    pub fn valid(mut self, rule: fn(&str) -> bool, say: &'static str) -> Field {
        self.valid = Some((rule, say));
        self
    }
    pub fn value(mut self, v: &str) -> Field {
        self.value = v.into();
        self
    }

    /// The chosen value of a Select or Choice.
    pub fn choice(&self) -> &str {
        match &self.kind {
            Kind::Select(o) | Kind::Choice(o) | Kind::Radio(o) => o.get(self.chosen).map(|x| x.0.as_str()).unwrap_or_default(),
            _ => "",
        }
    }

    /// Chooses the option with this value, if there is one.
    pub fn choose(&mut self, value: &str) {
        if let Kind::Select(o) | Kind::Choice(o) | Kind::Radio(o) = &self.kind {
            if let Some(i) = o.iter().position(|x| x.0 == value) {
                self.chosen = i;
            }
        }
    }

    /// Shows what Core holds (never a secret).
    fn fill(&mut self, v: &Value) {
        match &self.kind {
            Kind::Secret | Kind::Note => {}
            Kind::Text | Kind::Multi => self.value = v.as_str().map(str::to_string).unwrap_or_else(|| if v.is_null() { String::new() } else { v.to_string() }),
            Kind::Number => self.value = if v.is_null() { String::new() } else { v.to_string().trim_matches('"').to_string() },
            Kind::Lines => self.value = v.as_array().map(|a| a.iter().filter_map(Value::as_str).collect::<Vec<_>>().join("\n")).unwrap_or_default(),
            Kind::Select(_) | Kind::Choice(_) | Kind::Radio(_) => {
                let s = v.as_str().map(str::to_string).unwrap_or_else(|| v.to_string());
                self.choose(&s);
            }
            Kind::Check => self.on = v.as_bool() == Some(true),
            Kind::Checks(o) => {
                let ids: Vec<&str> = v.as_array().map(|a| a.iter().filter_map(Value::as_str).collect()).unwrap_or_default();
                self.picked = o.iter().map(|x| ids.contains(&x.0.as_str())).collect();
            }
        }
    }

    /// The value sent, or None to leave it out.
    fn sent(&self, editing: bool) -> Option<Value> {
        match &self.kind {
            Kind::Note => None,
            Kind::Secret => (!self.value.is_empty() || (!editing && self.required)).then(|| json!(self.value)),
            Kind::Text | Kind::Multi => Some(json!(self.value.trim_end_matches('\n'))),
            Kind::Number => {
                let t = self.value.trim();
                if t.is_empty() {
                    Some(Value::Null)
                } else {
                    t.parse::<i64>().map(Value::from).or_else(|_| t.parse::<f64>().map(Value::from)).ok()
                }
            }
            Kind::Lines => Some(Value::Array(self.value.lines().map(str::trim).filter(|l| !l.is_empty()).map(|l| json!(l)).collect())),
            Kind::Select(_) | Kind::Choice(_) | Kind::Radio(_) => Some(json!(self.choice())),
            Kind::Check => Some(json!(self.on)),
            Kind::Checks(o) => Some(Value::Array(o.iter().zip(&self.picked).filter(|(_, p)| **p).map(|(x, _)| json!(x.0)).collect())),
        }
    }

    /// Whether an error from Core can be shown under it: a control with a
    /// label, not words.
    fn takes_errors(&self) -> bool {
        !matches!(self.kind, Kind::Note) && !self.disabled && !self.label.trim().is_empty()
    }

    /// Why the value cannot be sent, if it cannot.
    fn problem(&self) -> Option<String> {
        if self.hidden || self.disabled {
            return None;
        }
        let empty = self.value.trim().is_empty();
        if let Some((rule, say)) = self.valid {
            if !empty && !rule(self.value.trim()) {
                return Some(say.into());
            }
        }
        match &self.kind {
            Kind::Secret if self.required && empty => Some(format!("{} is required.", self.label)),
            Kind::Text | Kind::Multi | Kind::Lines if self.required && empty => Some(format!("{} is required.", self.label)),
            Kind::Number if self.required && empty => Some(format!("{} is required.", self.label)),
            Kind::Checks(_) if self.required && !self.picked.contains(&true) => Some(format!("Choose at least one of {}.", self.label)),
            Kind::Number if !empty && self.value.trim().parse::<f64>().is_err() => Some(format!("{} must be a number.", self.label)),
            Kind::Select(_) if self.required && self.choice().is_empty() => Some(format!("Choose {}.", self.label.to_lowercase())),
            Kind::Check if self.required && !self.on => Some(format!("Tick “{}” first.", self.label)),
            _ => None,
        }
    }

    fn row(&self) -> FormField {
        let (options, checks): (Vec<SharedString>, Vec<FormCheck>) = match &self.kind {
            Kind::Select(o) | Kind::Choice(o) | Kind::Radio(o) => (o.iter().map(|x| x.1.as_str().into()).collect(), vec![]),
            Kind::Checks(o) => (vec![], o.iter().zip(&self.picked).map(|(x, p)| FormCheck { label: x.1.as_str().into(), on: *p }).collect()),
            _ => (vec![], vec![]),
        };
        FormField {
            kind: match self.kind {
                Kind::Text => 0,
                Kind::Secret => 1,
                Kind::Multi | Kind::Lines => 2,
                Kind::Select(_) => 3,
                Kind::Check => 4,
                Kind::Checks(_) => 5,
                Kind::Number => 6,
                Kind::Choice(_) => 7,
                Kind::Note => 8,
                Kind::Radio(_) => 9,
            },
            label: self.label.as_str().into(),
            hint: self.hint.as_str().into(),
            placeholder: self.placeholder.as_str().into(),
            // A note keeps its value only as the words after a bold part (placeholder).
            value: if self.kind == Kind::Note && self.placeholder.is_empty() { SharedString::new() } else { self.value.as_str().into() },
            options: ModelRc::new(VecModel::from(options)),
            chosen: self.chosen as i32,
            on: self.on,
            error: self.error.as_str().into(),
            required: self.required || self.marked,
            disabled: self.disabled,
            checks: ModelRc::new(VecModel::from(checks)),
            rows: self.rows as i32,
            across: self.across,
            button: self.button.as_str().into(),
            button2: self.button2.as_str().into(),
            button3: self.button3.as_str().into(),
            button4: self.button4.as_str().into(),
            button_off: self.button_off as i32,
            frame: self.frame as i32,
            shade: self.shade as i32,
            step: 0,
            beside: -1,
            beside2: -1,
            thirds: false,
            beside3: -1,
            quarters: false,
            tint: self.tint,
            sect: 0,
            setting: self.setting.as_str().into(),
            about: self.about.as_str().into(),
            card: self.card.as_str().into(),
            mono: self.mono,
            tag: self.tag.as_str().into(),
            follow: 0,
            table_head: ModelRc::new(VecModel::from(self.table_head.iter().map(|h| SharedString::from(h.as_str())).collect::<Vec<_>>())),
            table: ModelRc::new(VecModel::from(
                self.table
                    .iter()
                    .map(|r| ModelRc::new(VecModel::from(r.iter().map(|c| SharedString::from(c.as_str())).collect::<Vec<_>>())))
                    .collect::<Vec<ModelRc<SharedString>>>(),
            )),
            table_tones: ModelRc::new(VecModel::from(self.table_tones.clone())),
            table_notes: ModelRc::new(VecModel::from(self.table_notes.iter().map(|n| SharedString::from(n.as_str())).collect::<Vec<_>>())),
            table_details: ModelRc::new(VecModel::from(
                self.table_details
                    .iter()
                    .map(|r| ModelRc::new(VecModel::from(r.iter().map(|c| SharedString::from(c.as_str())).collect::<Vec<_>>())))
                    .collect::<Vec<ModelRc<SharedString>>>(),
            )),
            badge_col: self.badge_col,
            table_button: self.table_button.as_str().into(),
            table_icon: self.table_icon.as_str().into(),
            table_marks: ModelRc::new(VecModel::from(self.table_marks.clone())),
            chips: ModelRc::new(VecModel::from(self.chips.iter().map(|c| SharedString::from(c.0.as_str())).collect::<Vec<_>>())),
            chip_tones: ModelRc::new(VecModel::from(self.chips.iter().map(|c| c.1).collect::<Vec<_>>())),
            wrap: ModelRc::new(VecModel::from(if self.item == 14 || self.item == 17 {
                let o = match &self.kind {
                    Kind::Radio(o) => o.iter().map(|x| x.1.as_str()).collect::<Vec<_>>(),
                    _ => vec![],
                };
                if self.item == 14 {
                    wrap_lines(&o)
                } else {
                    segment_lines(&o)
                }
            } else {
                vec![]
            })),
            pressed: self.pressed,
            item: self.item,
            notes: ModelRc::new(VecModel::from(self.notes.iter().map(|n| SharedString::from(n.as_str())).collect::<Vec<_>>())),
            offs: ModelRc::new(VecModel::from(self.offs.clone())),
            cells: ModelRc::default(),
            lead: self.lead.into(),
            lead2: self.lead2.into(),
        }
    }
}

/// A secret in Core's answer to show once: where it is and what to say.
#[derive(Clone)]
pub struct Reveal {
    pub pointer: &'static str,
    pub title: &'static str,
    pub note: &'static str,
}

pub struct Form {
    pub title: String,
    /// A kind tag beside the title (an inspector's type, as the web's badge).
    pub tag: String,
    /// A field's button drawn in the inspector card's header (by index; it
    /// is hidden in the body).
    pub head: Option<usize>,
    /// Where an inline form goes, when it says (5: a card beside the page's
    /// section that stands for it, as the web's inspectors; 6: a dialog
    /// drawn as a popover under the header button pressed, its first field
    /// a radio shown as a list at the left, as the web's Time Range); -1
    /// leaves the page's own place.
    pub place: i32,
    /// The buttons at the left, Save first and no rule over them (the
    /// web's Observe dialogs).
    pub left: bool,
    pub intro: String,
    pub submit: String,
    /// An icon before the submit button's words (a Lucide path), or empty.
    pub lead: &'static str,
    /// The dismiss button's label: Cancel, or Close where the web says so.
    pub cancel: String,
    /// A wide dialog with a tall text box, as the web's wide Modal.
    pub wide: bool,
    /// The web's medium modal: 760px wide.
    pub medium: bool,
    /// The server (id, name) the dialog is about, so a refusal in it
    /// opens Change Agent Options for that server; empty asks which.
    pub server: (String, String),
    /// The submit button drawn red, as the web's danger buttons.
    pub danger: bool,
    pub method: &'static str,
    pub path: String,
    pub fields: Vec<Field>,
    /// Read the record from here when the form opens (`{id}` is the record's
    /// id), with Core's input fields (record.rs).
    pub load: Option<(String, Vec<&'static str>)>,
    /// The body before the fields go in: the record cut to Core's input.
    pub base: Value,
    /// The record as read (with what Core shows but does not take, such as
    /// whether a secret is stored).
    pub record: Value,
    /// What the form chooses from beyond its own options (such as the
    /// targets of each action), for `adjust`.
    pub data: Value,
    pub done: String,
    pub reveal: Option<Reveal>,
    /// More one-time values to look for when reveal finds none (the first
    /// Core answered with shows).
    pub reveals: Vec<Reveal>,
    /// In the page's side panel rather than a dialog.
    pub inline: bool,
    /// Buttons beside Save: (id, label).
    pub buttons: Vec<(&'static str, String)>,
    /// The buttons after Cancel, and their icons (Lucide paths).
    pub buttons_right: bool,
    /// The extra button drawn as the primary one (by id), when Save is not.
    pub button_main: &'static str,
    pub button_leads: Vec<&'static str>,
    /// Buttons on the right before Cancel (the web's New Secret): id,
    /// label and icon (a Lucide path, or "").
    pub buttons_mid: Vec<(&'static str, String, &'static str)>,
    /// A dialog that a dialog opened over it comes back to (Shared Values
    /// under Choose an OpenBao Secret).
    pub keep: bool,
    /// Keeps the fields consistent after a change (presets, what shows).
    pub adjust: fn(&mut Form),
    /// The last changes before sending, on the body.
    pub shape: fn(&Form, &mut Value),
    /// Reads Core's answer as the outcome to show (Ok) or an error (Err),
    /// in place of `done`.
    pub answer: Option<Answer>,
    /// Stays open after saving (an editor), showing `done`.
    pub stay: bool,
    /// A field's own button was pressed: its index in `fields`, then 0
    /// for its first button or 1 for its second.
    pub press: fn(&mut Form, usize, usize),
    /// Save drawn as a plain button, as the web's Save Windows.
    pub plain: bool,
    /// Muted words before the buttons, and a code word after them (the
    /// web's "Recorded as fileshare.grant.create").
    pub aside: String,
    pub aside_code: String,
    /// Whether Save can be used yet (the web's disabled Connect until a
    /// manager is chosen).
    pub ready: fn(&Form) -> bool,
    /// Runs here instead of sending a request (a filter form).
    pub local: Option<fn(&App, Value)>,
    /// Runs after any change, with the app (to read what a choice needs).
    pub watch: Option<fn(&App)>,
    /// Runs after a save that succeeded (to read a list again).
    pub saved: Option<fn(&App)>,
    /// A field's button runs this with the app instead of `press` (to send
    /// a request or open another dialog): the field's index, then 0 or 1.
    pub act: Option<fn(&App, usize, usize)>,
    /// A settings form: rows titled on the left, in cards, under an index
    /// of (group, rows) whose links jump to a row.
    pub settings: bool,
    pub index: Vec<(String, Vec<String>)>,
    pub editing: bool,
    pub error: String,
    pub notice: String,
    pub busy: bool,
    pub loading: bool,
    /// A 403 shows Core's own reason (who may change a Stack's commands)
    /// rather than the general sentence about roles.
    pub refusal: bool,
}

fn no_adjust(_: &mut Form) {}
fn no_press(_: &mut Form, _: usize, _: usize) {}
fn always(_: &Form) -> bool {
    true
}
fn no_shape(_: &Form, _: &mut Value) {}

impl Form {
    pub fn new(_id: &str, title: &str, method: &'static str, path: impl Into<String>, fields: Vec<Field>) -> Form {
        Form {
            title: title.into(),
            tag: String::new(),
            head: None,
            place: -1,
            left: false,
            intro: String::new(),
            cancel: "Cancel".into(),
            wide: false,
            medium: false,
            server: Default::default(),
            danger: false,
            submit: "Save".into(),
            lead: "",
            method,
            path: path.into(),
            fields,
            load: None,
            base: Value::Object(Map::new()),
            record: Value::Null,
            data: Value::Null,
            done: "Saved.".into(),
            reveal: None,
            reveals: vec![],
            inline: false,
            buttons: vec![],
            buttons_right: false,
            button_leads: vec![],
            buttons_mid: vec![],
            button_main: "",
            keep: false,
            adjust: no_adjust,
            shape: no_shape,
            answer: None,
            stay: false,
            press: no_press,
            plain: false,
            aside: String::new(),
            aside_code: String::new(),
            ready: always,
            local: None,
            watch: None,
            saved: None,
            act: None,
            settings: false,
            index: vec![],
            editing: method != "POST",
            error: String::new(),
            notice: String::new(),
            busy: false,
            loading: false,
            refusal: false,
        }
    }

    pub fn field(&mut self, key: &str) -> Option<&mut Field> {
        self.fields.iter_mut().find(|f| f.key == key || f.label == key)
    }

    pub fn get(&self, key: &str) -> Option<&Field> {
        self.fields.iter().find(|f| f.key == key || f.label == key)
    }

    /// Fills the fields from the record and keeps it, cut to `input`, as the
    /// body's start.
    pub fn fill(&mut self, record: &Value, input: &[&str]) {
        for f in &mut self.fields {
            if !f.key.is_empty() {
                f.fill(pointer(record, f.key).unwrap_or(&Value::Null));
            }
        }
        self.base = crate::record::project(record.clone(), input);
        self.record = record.clone();
        (self.adjust)(self);
    }

    /// Checks every field; false (with the reasons on the fields) when
    /// something must change first.
    pub fn check(&mut self) -> bool {
        let mut ok = true;
        for f in &mut self.fields {
            f.error = f.problem().unwrap_or_default();
            ok &= f.error.is_empty();
        }
        ok
    }

    /// The body: the record as read, with each shown field put in.
    pub fn body(&self) -> Value {
        let mut b = self.base.clone();
        for f in self.fields.iter().filter(|f| !f.key.is_empty() && !f.hidden) {
            if let Some(v) = f.sent(self.editing) {
                put(&mut b, f.key, v);
            }
        }
        (self.shape)(self, &mut b);
        b
    }

    /// The fields shown, as their index in `fields`.
    fn shown(&self) -> Vec<usize> {
        self.fields.iter().enumerate().filter(|(_, f)| !f.hidden).map(|(i, _)| i).collect()
    }

    /// Places Core's error as the web's splitError does: under the one
    /// field its sentence names (by the field's label), or on the form. A
    /// refusal because an agent option is off stays on the form, with its
    /// Change Agent Options.
    pub fn place_error(&mut self, text: String) {
        let (said, _) = crate::pages::split_request_id(&text);
        if !self.refusal && crate::agentopts::parse_block(said).is_none() {
            let shown: Vec<usize> = self.shown().into_iter().filter(|&i| self.fields[i].takes_errors()).collect();
            let terms: Vec<String> = shown.iter().map(|&i| errors::label_term(&self.fields[i].label)).collect();
            if let Some(k) = errors::field_for(said, &terms) {
                self.fields[shown[k]].error = said.trim().to_string();
                self.error.clear();
                return;
            }
        }
        self.error = text;
    }

    /// The first field with an error, as its place among the shown fields.
    pub fn first_invalid(&self) -> Option<usize> {
        self.shown().iter().position(|&i| !self.fields[i].error.is_empty())
    }
}

/// A value at a dotted key.
pub fn pointer<'a>(v: &'a Value, key: &str) -> Option<&'a Value> {
    key.split('.').try_fold(v, |v, k| v.get(k))
}

/// Puts a value at a dotted key, making objects on the way.
pub fn put(v: &mut Value, key: &str, x: Value) {
    let mut at = v;
    let parts: Vec<&str> = key.split('.').collect();
    for (i, k) in parts.iter().enumerate() {
        if !at.is_object() {
            *at = Value::Object(Map::new());
        }
        let o = at.as_object_mut().expect("an object");
        if i == parts.len() - 1 {
            o.insert(k.to_string(), x);
            return;
        }
        at = o.entry(k.to_string()).or_insert(Value::Object(Map::new()));
    }
}

pub fn wire(app: &Rc<App>, ui: &crate::AppWindow) {
    let s = ui.global::<AppState>();
    let a = app.clone();
    s.on_agent_block(move |key| {
        crate::agentopts::open_key(&a, &key);
    });
    let a = app.clone();
    s.on_form_edited(move |row, text| a.form_change(row, |f| f.value = text.to_string(), false));
    let a = app.clone();
    s.on_form_field_left(move |row| a.form_left(row));
    let a = app.clone();
    s.on_form_chosen(move |row, i| a.form_change(row, |f| f.chosen = i.max(0) as usize, true));
    let a = app.clone();
    s.on_form_toggled(move |row, on| a.form_change(row, |f| f.on = on, true));
    let a = app.clone();
    s.on_form_checked(move |row, c, on| {
        a.form_change(
            row,
            |f| {
                if let Some(p) = f.picked.get_mut(c.max(0) as usize) {
                    *p = on;
                }
            },
            true,
        )
    });
    let a = app.clone();
    s.on_form_submit(move || a.form_send(None));
    let a = app.clone();
    s.on_form_cancel(move || a.close_form());
    let a = app.clone();
    s.on_form_button(move |id| a.form_button(&id));
    let a = app.clone();
    s.on_form_field_button(move |row, which| {
        let act = {
            let mut slot = a.form.borrow_mut();
            let Some(f) = slot.as_mut() else { return };
            // -2 - i: the hidden field i whose button is in the inspector's
            // header (form-head-at); else the row among the shown fields.
            let i = if row <= -2 {
                (-2 - row) as usize
            } else {
                let Some(i) = f.shown().get(row.max(0) as usize).copied() else { return };
                i
            };
            f.notice.clear();
            match f.act {
                Some(run) => Some((run, i)),
                None => {
                    (f.press)(f, i, which.max(0) as usize);
                    (f.adjust)(f);
                    None
                }
            }
        };
        match act {
            Some((run, i)) => run(&a, i, which.max(0) as usize),
            None => a.form_paint(true),
        }
    });
    let a = app.clone();
    s.on_secret_copy(move || a.secret_copy());
    let a = app.clone();
    s.on_secret_close(move || a.secret_close());
}

impl App {
    /// Opens a form; an edit form reads its record first.
    pub fn open_form(&self, mut form: Form) {
        let Some(ui) = self.ui.upgrade() else { return };
        // A dialog over a page's own form keeps that form for afterwards.
        if !form.inline {
            let mut slot = self.form.borrow_mut();
            if slot.as_ref().is_some_and(|f| (f.inline && f.stay) || f.keep) {
                let under = slot.take().expect("a form");
                *self.form_under.borrow_mut() = Some((ui.global::<AppState>().get_section(), under));
            }
        }
        (form.adjust)(&mut form);
        let load = form.load.clone();
        form.loading = load.is_some();
        *self.form.borrow_mut() = Some(form);
        self.form_paint(true);
        ui.global::<AppState>().set_form_open(true);
        let (Some((read, input)), Some(client)) = (load, self.client()) else { return };
        let put = self.form.borrow().as_ref().map(|f| f.path.clone()).unwrap_or_default();
        let id = form_id(&put);
        self.rt.spawn(async move {
            let answer = client.call("GET", &read.replace("{id}", &id), &[], None).await;
            on_ui(move |app, _| {
                let mut slot = app.form.borrow_mut();
                let Some(f) = slot.as_mut() else { return };
                f.loading = false;
                match answer.map(|a| crate::record::find(a, &crate::record::id_of(&put))) {
                    Ok(Some(record)) => f.fill(&record, &input),
                    Ok(None) => f.error = "That record is no longer there; reload the page.".into(),
                    Err(e) => f.error = crate::pages::explain(&e),
                }
                drop(slot);
                app.form_paint(true);
            });
        });
    }

    pub fn close_form(&self) {
        *self.form.borrow_mut() = None;
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        // The page's own form comes back when its dialog closes.
        let under = self.form_under.borrow_mut().take();
        if let Some((section, f)) = under {
            if section == s.get_section() {
                *self.form.borrow_mut() = Some(f);
                self.form_paint(true);
                return;
            }
        }
        s.set_form_open(false);
        s.set_form_fields(ModelRc::default());
        // An inspector's card place (5) and a popover's (6) are the form's
        // own, not the page's.
        if matches!(s.get_form_place(), 5 | 6) {
            s.set_form_place(0);
        }
        // A form that was the page (7): the page comes back.
        if s.get_form_place() == 7 {
            s.set_form_place(0);
            self.render();
        }
    }

    /// Closes a page's own form and any dialog over it.
    pub fn drop_forms(&self) {
        *self.form_under.borrow_mut() = None;
        // Leaving the page: nothing to draw again.
        if let Some(ui) = self.ui.upgrade() {
            let s = ui.global::<AppState>();
            if s.get_form_place() == 7 {
                s.set_form_place(0);
            }
        }
        self.close_form();
    }

    /// Draws the form; `all` redraws every field (after a choice, which can
    /// change other fields), else only the state around them, so typing is
    /// not interrupted.
    pub(crate) fn form_paint(&self, all: bool) {
        let Some(ui) = self.ui.upgrade() else { return };
        let slot = self.form.borrow();
        if let Some(f) = slot.as_ref() {
            paint(&ui.global::<AppState>(), f, all);
        }
    }
    /// Puts the keyboard on the first field with an error, as the web's
    /// focusFirstInvalid, once the redrawn fields are in the window.
    pub(crate) fn form_focus_first(&self) {
        let Some(step) = self.form.borrow().as_ref().and_then(Form::first_invalid) else { return };
        let ui = self.ui.clone();
        slint::Timer::single_shot(std::time::Duration::from_millis(60), move || {
            if let Some(ui) = ui.upgrade() {
                let s = ui.global::<AppState>();
                s.set_form_focus_step(step as i32);
                s.set_form_focus_tick(s.get_form_focus_tick() + 1);
            }
        });
    }

    /// Leaving a field the person changed checks it, as the web's.
    fn form_left(&self, row: i32) {
        {
            let mut slot = self.form.borrow_mut();
            let Some(f) = slot.as_mut() else { return };
            let Some(i) = f.shown().get(row.max(0) as usize).copied() else { return };
            let x = &mut f.fields[i];
            if !x.edited {
                return;
            }
            x.error = x.problem().unwrap_or_default();
        }
        self.form_paint(false);
    }

    /// A field changed: keep it, let the form adjust, and redraw what moved.
    fn form_change(&self, row: i32, change: impl FnOnce(&mut Field), redraw: bool) {
        let (all, watch) = {
            let mut slot = self.form.borrow_mut();
            let Some(f) = slot.as_mut() else { return };
            // -2 - i: the hidden field i whose button is in the inspector's
            // header (form-head-at); else the row among the shown fields.
            let i = if row <= -2 {
                (-2 - row) as usize
            } else {
                let Some(i) = f.shown().get(row.max(0) as usize).copied() else { return };
                i
            };
            let before: Vec<(bool, bool, String, String)> = f.fields.iter().map(|x| (x.hidden, x.disabled, x.label.clone(), x.hint.clone())).collect();
            let values: Vec<String> = f.fields.iter().map(|x| x.value.clone()).collect();
            change(&mut f.fields[i]);
            f.fields[i].error.clear();
            f.fields[i].edited = true;
            f.notice.clear();
            (f.adjust)(f);
            let after: Vec<(bool, bool, String, String)> = f.fields.iter().map(|x| (x.hidden, x.disabled, x.label.clone(), x.hint.clone())).collect();
            let moved = f.fields.iter().enumerate().any(|(j, x)| j != i && x.value != values[j]);
            (redraw || before != after || moved, f.watch)
        };
        self.form_paint(all);
        if let Some(run) = watch {
            run(self);
        }
    }

    /// Checks and sends the form (with a step-up proof after Confirm It's You).
    pub fn form_send(&self, proof: Option<String>) {
        let Some(client) = self.client() else { return };
        let request = {
            let mut slot = self.form.borrow_mut();
            let Some(f) = slot.as_mut() else { return };
            if f.busy || f.loading || !(f.ready)(f) {
                return;
            }
            f.notice.clear();
            if !f.check() {
                f.error = "Check the fields marked above.".into();
                drop(slot);
                self.form_paint(true);
                self.form_focus_first();
                return;
            }
            f.error.clear();
            if let Some(run) = f.local {
                let body = f.body();
                drop(slot);
                self.form_paint(true);
                run(self, body);
                return;
            }
            f.busy = true;
            (f.method, f.path.clone(), f.body())
        };
        self.form_paint(true);
        let (method, path, body) = request;
        self.rt.spawn(async move {
            let headers: Vec<(&str, &str)> = proof.as_deref().map(|p| vec![("X-WMI-Step-Up", p)]).unwrap_or_default();
            let asked = proof.is_some();
            let result = client.call_with_headers(method, &path, &[], Some(body), &headers).await;
            on_ui(move |app, _| app.form_answer(result, asked));
        });
    }

    fn form_answer(&self, result: wemanageit::Result<Value>, asked: bool) {
        let mut reveal = None;
        let saved = if result.is_ok() { self.form.borrow().as_ref().and_then(|f| f.saved) } else { None };
        let close = {
            let mut slot = self.form.borrow_mut();
            let Some(f) = slot.as_mut() else { return };
            f.busy = false;
            match result {
                Ok(answer) => {
                    for r in f.reveal.iter().chain(f.reveals.iter()) {
                        if let Some(secret) = answer.pointer(r.pointer).and_then(Value::as_str).filter(|x| !x.is_empty()) {
                            reveal = Some((r.clone(), secret.to_string()));
                            break;
                        }
                    }
                    f.notice = f.done.clone();
                    if let Some(read) = f.answer {
                        match read(&answer) {
                            Ok(m) => f.notice = m,
                            Err(m) => f.error = m,
                        }
                    }
                    if f.stay {
                        // Keep editing what was saved: the answer is the record.
                        if answer.is_object() && answer.get("id").is_some() {
                            let id = answer["id"].as_str().unwrap_or_default().to_string();
                            if f.method == "POST" {
                                f.path = format!("{}/{}", f.path.trim_end_matches('/'), crate::operations::catalog::urlencode(&id));
                                f.method = "PUT";
                                f.editing = true;
                            }
                            let input = f.load.as_ref().map(|l| l.1.clone()).unwrap_or_default();
                            for x in &mut f.fields {
                                if x.kind == Kind::Secret {
                                    x.value.clear();
                                }
                            }
                            f.fill(&answer, &input);
                        }
                    }
                    !f.stay
                }
                Err(e) if e.needs_step_up() && !asked => {
                    drop(slot);
                    self.summary("Waiting for you to confirm it's you…");
                    self.ask_step_up(&e, Retry::Form);
                    self.form_paint(true);
                    return;
                }
                Err(e) => {
                    let said = if f.refusal { crate::pages::explain_refusal(&e) } else { crate::pages::explain(&e) };
                    f.place_error(said);
                    false
                }
            }
        };
        let done = self.form.borrow().as_ref().map(|f| f.notice.clone()).unwrap_or_default();
        if close {
            self.close_form();
            self.summary(done);
            // A page that always shows a form gets a fresh one.
            if let Some(ui) = self.ui.upgrade() {
                let s = ui.global::<AppState>();
                self.start_form(s.get_section(), s.get_list_tab());
            }
        } else {
            self.form_paint(true);
            self.form_focus_first();
        }
        if let Some((r, secret)) = reveal {
            self.reveal_secret(r.title, r.note, secret);
        }
        if let Some(run) = saved {
            run(self);
        }
        self.load();
    }

    /// A button beside Save: the area module runs it.
    fn form_button(&self, id: &str) {
        if security::button(self, id) {
            return;
        }
        if crate::operations::subscriberspage::form_extra(self, id) {
            return;
        }
        if crate::operations::cmpwork::form_button(self, id) {
            return;
        }
        if crate::operations::wshome::form_button(self, id) {
            return;
        }
        if crate::operations::promotions::form_button(self, id) {
            return;
        }
        if crate::operations::slos::form_button(self, id) {
            return;
        }
        if crate::operations::triggers::form_button(self, id) {
            return;
        }
        if crate::operations::gitops::form_button(self, id) {
            return;
        }
        if crate::operations::fileconnections::form_button(self, id) {
            return;
        }
        // Identity & Access: Remove Group and revoking a key are in the browser.
        if id == "ida-group-delete" || id == "ids-key-delete" {
            self.close_form();
            self.open_browser(if id == "ida-group-delete" { "/#Identity%20%26%20access?tab=access" } else { "/#Identity%20%26%20access?tab=services" });
            return;
        }
        // Environments: Read Contexts; Disconnect (Omni) is in the browser.
        if id == "env-contexts" {
            return self.env_contexts();
        }
        if crate::stacks::button(self, id) {
            return;
        }
        if self.kube_form_button(id) {
            return;
        }
        if id == "inv-import-file" {
            return self.inv_import_file();
        }
        if id == "inv-import-check" {
            return self.inv_import_check();
        }
        if id == "env-add-link" {
            if let Some(f) = self.form.borrow_mut().as_mut() {
                crate::environments::add_link(f);
            }
            return self.form_paint(true);
        }
        // Deleting a catalog is permanent: the browser does it.
        if id == "tpl-catalog-delete" {
            self.close_form();
            return self.open_browser("/#App%20templates");
        }
        if id == "omni-disconnect" {
            self.close_form();
            return self.open_browser("/#Environments");
        }
        // SSH Logins: edit the chosen rule, or remove it in the browser.
        if id == "ssh-edit" || id == "ssh-remove" {
            let rule = self.form.borrow().as_ref().and_then(crate::terminals::chosen_rule);
            if id == "ssh-remove" {
                self.close_form();
                return self.open_browser("/#Terminals");
            }
            if let Some(r) = rule {
                self.open_form(crate::terminals::rule_form(Some(&r)));
            }
            return;
        }
        integrations::button(self, id);
    }

    /// Runs a request from a form button and shows its outcome in the form.
    pub fn form_call(&self, method: &'static str, path: String, body: Option<Value>, say: fn(&Value) -> String) {
        let Some(client) = self.client() else { return };
        if let Some(f) = self.form.borrow_mut().as_mut() {
            f.busy = true;
            f.error.clear();
            f.notice.clear();
        }
        self.form_paint(false);
        self.rt.spawn(async move {
            let result = client.call(method, &path, &[], body).await;
            on_ui(move |app, _| {
                if let Some(f) = app.form.borrow_mut().as_mut() {
                    f.busy = false;
                    match result {
                        Ok(v) => f.notice = say(&v),
                        Err(e) => f.error = crate::pages::explain(&e),
                    }
                }
                app.form_paint(true);
            });
        });
    }

    /// Sends a request whose answer holds a secret shown once: `pick` finds
    /// it, with the dialog's note, given Core's address.
    pub fn reveal_call(&self, method: &'static str, path: String, title: &'static str, pick: fn(&Value, &str) -> Option<(String, String)>) {
        let Some(client) = self.client() else { return };
        let origin = client.base_url().trim_end_matches('/').to_string();
        self.summary("Working…");
        self.rt.spawn(async move {
            let result = client.call(method, &path, &[], None).await;
            on_ui(move |app, _| match result {
                Ok(v) => match pick(&v, &origin) {
                    Some((secret, note)) => {
                        app.summary("Done. Copy the secret now; it is not shown again.");
                        app.reveal_secret(title, &note, secret);
                    }
                    None => app.summary("Core sent no secret."),
                },
                Err(e) => app.summary(format!("Not done: {}", crate::pages::explain(&e))),
            });
        });
    }

    /// Shows a secret Core returns once. It is never logged; closing the
    /// dialog clears it.
    pub fn reveal_secret(&self, title: &str, note: &str, secret: String) {
        let Some(ui) = self.ui.upgrade() else { return };
        let s = ui.global::<AppState>();
        s.set_secret_title(title.into());
        s.set_secret_note(note.into());
        s.set_secret_value(secret.as_str().into());
        s.set_secret_copied(false);
        s.set_secret_open(true);
        *self.secret.borrow_mut() = Some(secret);
    }

    fn secret_copy(&self) {
        let ok = self.secret.borrow().as_ref().is_some_and(|text| arboard::Clipboard::new().and_then(|mut c| c.set_text(text.clone())).is_ok());
        if let Some(ui) = self.ui.upgrade() {
            ui.global::<AppState>().set_secret_copied(ok);
        }
    }

    fn secret_close(&self) {
        if let Some(mut text) = self.secret.borrow_mut().take() {
            // Overwrite before letting it go.
            // SAFETY: zero bytes keep the string valid UTF-8.
            unsafe { text.as_bytes_mut().fill(0) };
        }
        if let Some(ui) = self.ui.upgrade() {
            let s = ui.global::<AppState>();
            s.set_secret_open(false);
            s.set_secret_value(SharedString::new());
            s.set_secret_copied(false);
        }
    }
}

/// Draws a form; `all` redraws every field (after a choice, which can
/// change other fields), else only the messages under them, so typing is
/// not interrupted.
pub fn paint(s: &AppState, f: &Form, all: bool) {
    s.set_form_title(f.title.as_str().into());
    s.set_form_tag(f.tag.as_str().into());
    s.set_form_left(f.left);
    let head = f.head.and_then(|i| f.fields.get(i).map(|x| (i, x)));
    s.set_form_head(head.map(|(_, x)| x.button.as_str()).unwrap_or("").into());
    s.set_form_head_lead(head.map(|(_, x)| x.lead).unwrap_or("").into());
    s.set_form_head_at(head.map_or(-1, |(i, _)| i as i32));
    s.set_form_intro(f.intro.as_str().into());
    s.set_form_submit_label(f.submit.as_str().into());
    s.set_form_submit_lead(f.lead.into());
    s.set_form_submit_plain(f.plain);
    // A confirmation of a destructive action takes the danger style even
    // where its form did not ask for it, as the web's confirm dialog.
    s.set_form_submit_danger(f.danger || (is_confirm(f) && destructive(&f.submit)));
    s.set_form_confirm(is_confirm(f));
    s.set_form_submit_off(!(f.ready)(f));
    s.set_form_inline(f.inline);
    if f.place >= 0 {
        s.set_form_place(f.place);
    }
    s.set_form_wide(f.wide);
    s.set_form_medium(f.medium);
    s.set_form_settings(f.settings);
    let index: Vec<FormIndex> = f
        .index
        .iter()
        .map(|(t, items)| FormIndex {
            title: t.as_str().into(),
            items: ModelRc::new(VecModel::from(items.iter().map(|x| SharedString::from(x.as_str())).collect::<Vec<_>>())),
        })
        .collect();
    s.set_form_index(ModelRc::new(VecModel::from(index)));
    s.set_form_loading(f.loading);
    s.set_form_busy(f.busy);
    // A refusal because an agent option is off reads as the web's
    // explanation, with Change Agent Options.
    let (said, request_id) = crate::pages::split_request_id(&f.error);
    let (error, key) = crate::agentopts::shown(said, &f.server.0, &f.server.1);
    s.set_form_error(error.as_str().into());
    s.set_form_error_request_id(request_id.into());
    s.set_form_error_key(key.as_str().into());
    s.set_form_notice(f.notice.as_str().into());
    // The web's editors beside a list have no Cancel: another row or Add
    // replaces them.
    s.set_form_cancel_label(if f.inline && f.stay { SharedString::new() } else { f.cancel.as_str().into() });
    s.set_form_aside(f.aside.as_str().into());
    s.set_form_aside_code(f.aside_code.as_str().into());
    let buttons: Vec<ActionItem> =
        // needs_row marks a danger button (Disconnect), drawn red as the web's.
        f.buttons
            .iter()
            .map(|(id, label)| ActionItem {
                id: (*id).into(),
                label: label.as_str().into(),
                primary: !f.button_main.is_empty() && *id == f.button_main,
                needs_row: id.ends_with("disconnect") || id.ends_with("-delete"),
                danger: false,
            })
            .collect();
    s.set_form_buttons(ModelRc::new(VecModel::from(buttons)));
    s.set_form_buttons_right(f.buttons_right);
    s.set_form_buttons_mid(ModelRc::new(VecModel::from(
        f.buttons_mid
            .iter()
            .map(|(id, label, _)| ActionItem { id: (*id).into(), label: label.as_str().into(), primary: false, needs_row: false, danger: false })
            .collect::<Vec<_>>(),
    )));
    s.set_form_button_mid_leads(ModelRc::new(VecModel::from(f.buttons_mid.iter().map(|(_, _, l)| SharedString::from(*l)).collect::<Vec<_>>())));
    s.set_form_button_leads(ModelRc::new(VecModel::from(
        f.buttons.iter().enumerate().map(|(i, _)| SharedString::from(f.button_leads.get(i).copied().unwrap_or(""))).collect::<Vec<_>>(),
    )));
    if all {
        // Two half fields in a row: the second goes beside the first.
        let shown = f.shown();
        let (mut rows, mut side) = (Vec::<FormField>::new(), Vec::<FormField>::new());
        let mut r = 0;
        while r < shown.len() {
            let mut row = f.fields[shown[r]].row();
            row.step = r as i32;
            // A line of boxes: this field and the inline ones after it.
            if f.fields[shown[r]].inline {
                let mut cells = vec![];
                let mut k = r;
                // A line ends at a field with its own button or a note (the
                // next line's name), or after one that ends its row.
                while k < shown.len()
                    && f.fields[shown[k]].inline
                    && (k == r || (f.fields[shown[k]].button.is_empty() && !f.fields[shown[k - 1]].ends_row && f.fields[shown[k]].kind != Kind::Note))
                {
                    let x = &f.fields[shown[k]];
                    // A note opening the line is its bold name (the web's
                    // query letter), not a box.
                    if x.kind == Kind::Note {
                        k += 1;
                        continue;
                    }
                    let (kind, options) = match &x.kind {
                        Kind::Select(o) => (1, o.iter().map(|y| SharedString::from(y.1.as_str())).collect::<Vec<_>>()),
                        Kind::Secret => (2, vec![]),
                        _ => (0, vec![]),
                    };
                    cells.push(FormCell {
                        kind,
                        label: x.label.as_str().into(),
                        value: x.value.as_str().into(),
                        placeholder: x.placeholder.as_str().into(),
                        options: ModelRc::new(VecModel::from(options)),
                        chosen: x.chosen as i32,
                        step: k as i32,
                        weight: x.weight,
                        px: x.px,
                        lead: x.before.as_str().into(),
                        lead_w: x.before_w,
                        above: x.above,
                    });
                    k += 1;
                }
                // A framed block's line opens or closes the frame when any
                // of its fields does.
                let frames: Vec<u8> = (r..k).map(|i| f.fields[shown[i]].frame).collect();
                let opens = frames.iter().any(|x| *x == 1 || *x == 4);
                let closes = frames.iter().any(|x| *x == 3 || *x == 4);
                if frames.iter().any(|x| *x > 0) {
                    row.frame = match (opens, closes) {
                        (true, true) => 4,
                        (true, false) => 1,
                        (false, true) => 3,
                        _ => 2,
                    };
                }
                row.kind = 20;
                if f.fields[shown[r]].kind != Kind::Note {
                    row.label = SharedString::new();
                }
                row.cells = ModelRc::new(VecModel::from(cells));
                rows.push(row);
                r = k;
                continue;
            }
            // Thirds: this field and up to two more beside it.
            if f.fields[shown[r]].third {
                let mut k = r + 1;
                row.thirds = true;
                row.quarters = f.fields[shown[r]].quarter;
                let n = if row.quarters { 4 } else { 3 };
                while k < shown.len() && k < r + n && f.fields[shown[k]].third {
                    let mut next = f.fields[shown[k]].row();
                    next.step = k as i32;
                    next.quarters = row.quarters;
                    if k == r + 1 {
                        row.beside = side.len() as i32;
                    } else if k == r + 2 {
                        row.beside2 = side.len() as i32;
                    } else {
                        row.beside3 = side.len() as i32;
                    }
                    side.push(next);
                    k += 1;
                }
                rows.push(row);
                r = k;
                continue;
            }
            if f.fields[shown[r]].half && !f.fields[shown[r]].ends_row && r + 1 < shown.len() && f.fields[shown[r + 1]].half {
                let mut next = f.fields[shown[r + 1]].row();
                next.step = r as i32 + 1;
                row.beside = side.len() as i32;
                // The pair closes a frame when either field does.
                if next.frame == 3 {
                    row.frame = 3;
                }
                side.push(next);
                r += 1;
            } else if f.fields[shown[r]].half && f.fields[shown[r]].kind != Kind::Note {
                row.beside = -2;
            }
            rows.push(row);
            r += 1;
        }
        // A settings form's cards: each frames its rows, from its heading
        // to the next card's.
        if f.settings {
            let n = rows.len();
            for k in 0..n {
                let opens = !rows[k].card.is_empty();
                let closes = k + 1 == n || !rows[k + 1].card.is_empty();
                rows[k].frame = match (opens, closes) {
                    (true, true) => 4,
                    (true, false) => 1,
                    (false, true) => 3,
                    _ => 2,
                };
            }
            for k in 0..n {
                if !rows[k].setting.is_empty() {
                    rows[k].follow = rows[k + 1..].iter().take_while(|r| r.setting.is_empty() && r.card.is_empty()).count() as i32;
                }
            }
        }
        // A page of section cards (place 7, the web's ox-page panels): each
        // heading opens a card that runs to the next heading.
        if f.place == 7 {
            let head = |r: &FormField| r.item == 2;
            let n = rows.len();
            for k in 0..n {
                let closes = k + 1 == n || head(&rows[k + 1]);
                rows[k].sect = if head(&rows[k]) {
                    1
                } else if closes {
                    3
                } else {
                    2
                };
            }
        }
        s.set_form_fields(ModelRc::new(VecModel::from(rows)));
        s.set_form_side(ModelRc::new(VecModel::from(side)));
    } else {
        // Only the messages under the fields.
        let shown = f.shown();
        for model in [s.get_form_fields(), s.get_form_side()] {
            for r in 0..slint::Model::row_count(&model) {
                if let Some(mut row) = slint::Model::row_data(&model, r) {
                    let Some(i) = shown.get(row.step.max(0) as usize) else { continue };
                    // Check boxes a filter box narrows (the web's monitor
                    // pickers) follow the typing without redrawing the box.
                    if matches!(f.fields[*i].kind, Kind::Checks(_)) {
                        let new = f.fields[*i].row();
                        row.checks = new.checks;
                        row.hint = new.hint;
                        row.error = f.fields[*i].error.as_str().into();
                        slint::Model::set_row_data(&model, r, row);
                        continue;
                    }
                    if row.error.as_str() != f.fields[*i].error {
                        row.error = f.fields[*i].error.as_str().into();
                        slint::Model::set_row_data(&model, r, row);
                    }
                }
            }
        }
    }
}

/// The raw last part of a path (the record's id, still encoded).
fn form_id(path: &str) -> String {
    path.trim_end_matches('/').rsplit('/').next().unwrap_or_default().to_string()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn sample() -> Form {
        Form::new(
            "t",
            "T",
            "PUT",
            "/api/things/t1",
            vec![
                Field::text("name", "Name").required(),
                Field::new("secret", "Token", Kind::Secret),
                Field::new("limits.max", "Max", Kind::Number),
                Field::new("tags", "Tags", Kind::Lines),
                Field::new("ids", "Use For", Kind::Checks(vec![("a".into(), "A".into()), ("b".into(), "B".into())])),
                Field::new("on", "On", Kind::Check),
            ],
        )
    }

    #[test]
    fn core_errors_go_under_the_field_they_name() {
        let mut f = sample();
        f.place_error(
            "Name is already in use.
Request ID: r-1"
                .into(),
        );
        assert_eq!(f.get("name").unwrap().error, "Name is already in use.");
        assert!(f.error.is_empty());
        assert_eq!(f.first_invalid(), Some(0));
        // Naming no field, or two, keeps it on the form.
        let mut f = sample();
        f.place_error("Could not reach the server.".into());
        assert_eq!(f.error, "Could not reach the server.");
        assert_eq!(f.first_invalid(), None);
        let mut f = sample();
        f.place_error("Name and tags clash.".into());
        assert!(f.get("name").unwrap().error.is_empty() && !f.error.is_empty());
    }

    #[test]
    fn a_form_with_only_words_is_a_confirmation() {
        let ask = || {
            let mut f = Form::new("x-delete", "Delete Rule “cpu-high”?", "DELETE", "/api/x", vec![Field::new("", "It stops alerting.", Kind::Note)]);
            f.submit = "Delete Rule".into();
            f
        };
        assert!(is_confirm(&ask()));
        // Something to fill in, an inline form or one still loading is not.
        assert!(!is_confirm(&sample()));
        let mut inline = ask();
        inline.inline = true;
        assert!(!is_confirm(&inline));
        let mut loading = ask();
        loading.loading = true;
        assert!(!is_confirm(&loading));
    }

    #[test]
    fn destructive_words_take_the_danger_style() {
        assert!(destructive("Delete Rule"));
        assert!(destructive("Remove Group"));
        assert!(destructive("Revoke Key"));
        assert!(!destructive("Run Procedure"));
        assert!(!destructive("Restore Previous"));
        // A whole word only.
        assert!(!destructive("Deleted Items"));
    }

    #[test]
    fn edits_keep_what_the_form_does_not_show() {
        let mut f = sample();
        let record = json!({"id": "t1", "name": "Old", "hasSecret": true, "limits": {"max": 5, "min": 1}, "tags": ["x"], "ids": ["b"], "on": true, "version": 3, "extra": {"k": 1}, "createdAt": "x"});
        f.fill(&record, &["name", "secret", "limits", "tags", "ids", "on", "version", "extra"]);
        assert_eq!(f.get("name").unwrap().value, "Old");
        assert_eq!(f.get("secret").unwrap().value, "", "a secret is never filled in");
        assert_eq!(f.get("ids").unwrap().picked, vec![false, true]);
        f.field("name").unwrap().value = "New".into();
        f.field("limits.max").unwrap().value = "7".into();
        let b = f.body();
        assert_eq!(b, json!({"name": "New", "limits": {"max": 7, "min": 1}, "tags": ["x"], "ids": ["b"], "on": true, "version": 3, "extra": {"k": 1}}));
        assert!(b.get("secret").is_none(), "an empty secret keeps the stored one");
        assert!(b.get("createdAt").is_none(), "only Core's input goes back");
    }

    #[test]
    fn checks_required_and_numbers() {
        let mut f = sample();
        f.field("limits.max").unwrap().value = "lots".into();
        assert!(!f.check());
        assert_eq!(f.get("name").unwrap().error, "Name is required.");
        assert_eq!(f.get("limits.max").unwrap().error, "Max must be a number.");
        f.field("name").unwrap().value = "n".into();
        f.field("limits.max").unwrap().value = "2".into();
        assert!(f.check());
    }

    #[test]
    fn new_records_send_a_required_secret() {
        let mut f = Form::new("t", "T", "POST", "/api/things", vec![Field::new("token", "Token", Kind::Secret).required()]);
        assert!(!f.check());
        f.fields[0].value = "s".into();
        assert!(f.check());
        assert_eq!(f.body(), json!({"token": "s"}));
    }
}
