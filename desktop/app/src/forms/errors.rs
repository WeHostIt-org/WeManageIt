//! Field-level errors, as the web's (web/src/lib/formErrors.ts). Core
//! answers a refused request with one sentence, not a field name, so
//! [`field_for`] reads the sentence for the field it is about: when exactly
//! one of the form's fields is named in it, the error shows under that
//! field; otherwise it stays at the form level.

/// The phrase a field's label gives for matching errors: the label without
/// a trailing "(PEM)", "(optional)" or similar note, and without a
/// "Required" marker.
pub fn label_term(label: &str) -> String {
    let mut s = label.trim();
    if s.ends_with(')') {
        if let Some(i) = s.rfind('(') {
            s = s[..i].trim_end();
        }
    }
    s.split_whitespace().collect::<Vec<_>>().join(" ")
}

/// A word of the text: where it starts and ends (char indexes) and its
/// lower-case letters.
struct Word {
    start: usize,
    end: usize,
    text: String,
}

fn words(text: &str) -> (Vec<Word>, Vec<char>) {
    let chars: Vec<char> = text.chars().collect();
    let mut out = Vec::new();
    let mut i = 0;
    while i < chars.len() {
        if chars[i].is_alphanumeric() {
            let start = i;
            while i < chars.len() && chars[i].is_alphanumeric() {
                i += 1;
            }
            out.push(Word { start, end: i, text: chars[start..i].iter().collect::<String>().to_lowercase() });
        } else {
            i += 1;
        }
    }
    (out, chars)
}

/// Where a term appears in the text, as whole words: its words in order,
/// with only spaces or hyphens between them.
fn spans(text: &str, term: &str) -> Vec<(usize, usize)> {
    let (tw, _) = words(term);
    if tw.is_empty() {
        return vec![];
    }
    let (w, chars) = words(text);
    let mut found = Vec::new();
    for s in 0..w.len() {
        if s + tw.len() > w.len() {
            break;
        }
        let ok = (0..tw.len())
            .all(|k| w[s + k].text == tw[k].text && (k == 0 || chars[w[s + k - 1].end..w[s + k].start].iter().all(|c| c.is_whitespace() || *c == '-')));
        if ok {
            found.push((w[s].start, w[s + tw.len() - 1].end));
        }
    }
    found
}

/// The one field (by its place in `terms`) an error names, or None when it
/// names none or more than one (such as "Invalid username or password",
/// which must not say which was wrong). A term inside a longer term of
/// another field does not count: "Current password is wrong" names Current
/// password, not New password's "password".
pub fn field_for(text: &str, terms: &[String]) -> Option<usize> {
    let found: Vec<Vec<(usize, usize)>> = terms.iter().map(|t| spans(text, t)).collect();
    let inside = |(s, e): (usize, usize), k: usize| {
        found.iter().enumerate().any(|(other, list)| other != k && list.iter().any(|&(os, oe)| os <= s && e <= oe && oe - os > e - s))
    };
    let hits: Vec<usize> = found.iter().enumerate().filter(|(k, list)| list.iter().any(|&span| !inside(span, *k))).map(|(k, _)| k).collect();
    match hits.as_slice() {
        [one] => Some(*one),
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn terms(list: &[&str]) -> Vec<String> {
        list.iter().map(|s| label_term(s)).collect()
    }

    #[test]
    fn names_the_one_field() {
        let t = terms(&["Name", "Address", "API Key (PEM)"]);
        assert_eq!(field_for("Name is already in use.", &t), Some(0));
        assert_eq!(field_for("The api key is not valid.", &t), Some(2));
        assert_eq!(field_for("Something went wrong.", &t), None);
        // Two fields named: the form keeps it.
        assert_eq!(field_for("Name and address are both required.", &t), None);
    }

    #[test]
    fn whole_words_and_longer_terms() {
        let t = terms(&["Current password", "New password"]);
        assert_eq!(field_for("Current password is wrong.", &t), Some(0));
        assert_eq!(field_for("Invalid username or password.", &t), None);
        let t = terms(&["Port"]);
        assert_eq!(field_for("Ports must be numbers.", &t), None);
        let t = terms(&["Time zone"]);
        assert_eq!(field_for("Unknown time-zone.", &t), Some(0));
    }

    #[test]
    fn label_terms_drop_notes() {
        assert_eq!(label_term("Certificate (PEM)"), "Certificate");
        assert_eq!(label_term("  Display   name "), "Display name");
    }
}
