//! Notifications pages laid out as the web's, and their native forms.

use super::{Form, Look, BASE};
use crate::App;

pub static LOOKS: &[Look] = &[
    Look { slug: "channels", tab: 0, add: Some(("nt-web", "Add Channel")), ..BASE },
    Look { slug: "subscribers", tab: 0, add: Some(("nt-web", "Add External Subscriber")), filter: Some("Search by name or reference"), ..BASE },
];

/// Opens a Notifications form or button; false when the id is not one.
pub fn open(app: &App, id: &str) -> bool {
    match id {
        "nt-web" => app.open_browser(crate::operations::catalog::current().web),
        _ => return false,
    }
    true
}

/// A form with sample values for `--demo`: none left here.
pub fn demo(_id: &str) -> Option<Form> {
    None
}
