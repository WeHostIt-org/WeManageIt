//! Writing a record without losing what the app does not show.
//!
//! Pages read lists with secret-named fields dropped ([`scrub`]) and draw
//! only some fields, so a record the app holds is never the whole record.
//! An action that changes a record (Turn On, Pause, …) therefore never sends
//! back what it holds: with the method `MERGE <read path> <fields>` the app
//! reads the full record from Core when the button is pressed, keeps the
//! fields Core's input takes (Core refuses any other field), changes only
//! the fields the action names (a JSON merge patch, RFC 7396), and PUTs the
//! result. Nested settings, options and fields the app never draws go back
//! as Core sent them. A field written `shares[id]` sends a list of objects
//! as their ids. `{id}` in the read path reads that one record. The full record lives only for that request: it is never
//! drawn, logged or kept.
//!
//! [`scrub`]: crate::operations::catalog::scrub

use serde_json::Value;
use wemanageit::Client;

/// The read path and input fields of a `MERGE <read path> <fields>`
/// method, if it is one.
pub fn merge_read(method: &str) -> Option<(&str, Vec<&str>)> {
    let mut parts = method.strip_prefix("MERGE ")?.split_whitespace();
    let read = parts.next()?;
    Some((read, parts.next().map(|f| f.split(',').collect()).unwrap_or_default()))
}

/// The record cut down to the fields Core's input takes (all of it when
/// none are named).
pub fn project(full: Value, fields: &[&str]) -> Value {
    if fields.is_empty() {
        return full;
    }
    let Value::Object(mut o) = full else { return full };
    let mut out = serde_json::Map::new();
    for f in fields {
        let (name, inner) = match f.split_once('[') {
            Some((n, rest)) => (n, Some(rest.trim_end_matches(']'))),
            None => (*f, None),
        };
        let Some(v) = o.remove(name) else { continue };
        let v = match (inner, v) {
            (Some(k), Value::Array(a)) => Value::Array(a.into_iter().map(|x| if x.is_object() { x[k].clone() } else { x }).collect()),
            (_, v) => v,
        };
        out.insert(name.to_string(), v);
    }
    Value::Object(out)
}

/// The record `id` in Core's answer: the answer itself when it is one
/// record, else the item of a list (bare or `{items: […]}`) with that id.
pub fn find(answer: Value, id: &str) -> Option<Value> {
    let list = match answer {
        Value::Array(a) => a,
        Value::Object(mut o) => match o.remove("items") {
            Some(Value::Array(a)) => a,
            Some(other) => {
                o.insert("items".into(), other);
                return Some(Value::Object(o));
            }
            None => return Some(Value::Object(o)),
        },
        _ => return None,
    };
    list.into_iter().find(|v| ["id", "uid", "name", "protocol"].iter().any(|k| v.get(*k).and_then(Value::as_str) == Some(id)))
}

/// Applies a JSON merge patch: objects merge key by key, `null` removes a
/// key, anything else replaces.
pub fn merge(target: &mut Value, patch: &Value) {
    let Value::Object(p) = patch else {
        *target = patch.clone();
        return;
    };
    if !target.is_object() {
        *target = Value::Object(Default::default());
    }
    let t = target.as_object_mut().expect("an object");
    for (k, v) in p {
        if v.is_null() {
            t.remove(k);
        } else {
            merge(t.entry(k.clone()).or_insert(Value::Null), v);
        }
    }
}

/// The record's id: the last part of the PUT path.
pub fn id_of(path: &str) -> String {
    let last = path.trim_end_matches('/').rsplit('/').next().unwrap_or_default();
    percent_decode(last)
}

fn percent_decode(s: &str) -> String {
    let b = s.as_bytes();
    let mut out = Vec::with_capacity(b.len());
    let mut i = 0;
    while i < b.len() {
        if b[i] == b'%' && i + 2 < b.len() {
            if let Ok(n) = u8::from_str_radix(&s[i + 1..i + 3], 16) {
                out.push(n);
                i += 3;
                continue;
            }
        }
        out.push(b[i]);
        i += 1;
    }
    String::from_utf8_lossy(&out).into_owned()
}

/// Reads the full record from `read`, applies `patch` and PUTs it to `put`.
pub async fn write(client: &Client, read: &str, fields: &[&str], put: &str, patch: &Value, headers: &[(&str, &str)]) -> wemanageit::Result<Value> {
    // {id} in the read path is the record's own path part, as in the PUT path.
    let raw_id = put.trim_end_matches('/').rsplit('/').next().unwrap_or_default();
    let answer = client.call("GET", &read.replace("{id}", raw_id), &[], None).await?;
    let found = find(answer, &id_of(put)).ok_or_else(|| wemanageit::Error::Api {
        status: 404,
        message: "That record is no longer there; reload the page.".into(),
        body: Value::Null,
        request_id: None,
    })?;
    let mut full = project(found, fields);
    merge(&mut full, patch);
    client.call_with_headers("PUT", put, &[], Some(full), headers).await
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    /// A write keeps every field the app does not show: unknown ones,
    /// nested settings and secret-named fields, and changes only the patch.
    #[test]
    fn round_trip_keeps_what_the_app_does_not_show() {
        let core = json!({"items": [
            {"id": "other", "enabled": true},
            {"id": "r1", "name": "Disk", "enabled": true, "version": 7,
             "conditions": {"labelMatchers": [{"name": "team", "op": "=", "value": "ops"}], "detailEquals": {"kind": "disk"}},
             "futureField": {"deep": [1, 2, {"x": "y"}]}, "webhookSecret": "kept-by-core", "token": "t"}
        ]});
        let before = find(core, "r1").unwrap();
        let mut after = before.clone();
        merge(&mut after, &json!({"enabled": false}));
        assert_eq!(after["enabled"], json!(false));
        let mut back = after.clone();
        back["enabled"] = json!(true);
        assert_eq!(back, before, "only the patched field changed");
        assert_eq!(after["conditions"]["labelMatchers"][0]["value"], "ops");
        assert_eq!(after["futureField"]["deep"][2]["x"], "y");
        assert_eq!(after["webhookSecret"], "kept-by-core");
        assert_eq!(after["version"], 7);
    }

    /// Core refuses fields its input does not take: only those go back, and
    /// a list of objects can go back as ids.
    #[test]
    fn projects_onto_the_input() {
        let full = json!({"id": "c1", "enabled": true, "state": "listening", "shares": [{"id": "s1", "name": "Media"}, {"id": "s2"}], "options": {"guest": false, "signing": "required"}});
        let p = project(full, &["enabled", "shares[id]", "options", "version"]);
        assert_eq!(p, json!({"enabled": true, "shares": ["s1", "s2"], "options": {"guest": false, "signing": "required"}}));
    }

    #[test]
    fn merge_patch_rules() {
        let mut v = json!({"a": {"b": 1, "c": 2}, "d": 3});
        merge(&mut v, &json!({"a": {"b": null, "e": 4}, "d": [1]}));
        assert_eq!(v, json!({"a": {"c": 2, "e": 4}, "d": [1]}));
    }

    #[test]
    fn finds_records() {
        assert_eq!(find(json!({"id": "x", "a": 1}), "x").unwrap()["a"], 1);
        assert_eq!(find(json!([{"name": "n1"}, {"name": "n2", "k": 2}]), "n2").unwrap()["k"], 2);
        assert!(find(json!([{"id": "a"}]), "b").is_none());
        assert_eq!(id_of("/api/git/webhooks/a%20b"), "a b");
        assert_eq!(id_of("/api/incident-rules/r1"), "r1");
        assert_eq!(merge_read("MERGE /api/x a,b[id]"), Some(("/api/x", vec!["a", "b[id]"])));
        assert_eq!(merge_read("MERGE /api/x"), Some(("/api/x", vec![])));
        assert_eq!(merge_read("PUT"), None);
    }
}
