//! Server-Sent Events: a parser, a stream over a response, and the live
//! update stream of `/api/events`.

use std::time::Duration;

use serde::Deserialize;

use crate::Result;

/// One Server-Sent Event.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ServerEvent {
    /// The event name; `message` when the server named none.
    pub event: String,
    /// The data lines, joined with newlines.
    pub data: String,
    /// The last event id the server sent, if any.
    pub id: Option<String>,
}

/// An incremental Server-Sent Events parser (the WHATWG event-stream
/// format). Feed it bytes as they arrive; it returns the events completed so
/// far and keeps any partial line.
#[derive(Debug, Default)]
pub struct EventParser {
    buf: Vec<u8>,
    event: String,
    data: String,
    has_data: bool,
    id: Option<String>,
    retry: Option<Duration>,
}

impl EventParser {
    pub fn new() -> Self {
        Self::default()
    }

    /// The reconnection delay the server asked for with `retry:`.
    pub fn retry(&self) -> Option<Duration> {
        self.retry
    }

    pub fn feed(&mut self, bytes: &[u8]) -> Vec<ServerEvent> {
        self.buf.extend_from_slice(bytes);
        let mut out = Vec::new();
        while let Some(end) = self.buf.iter().position(|b| *b == b'\n' || *b == b'\r') {
            // A CR LF pair is one line ending; wait for the LF if the CR is
            // the last byte so far.
            let crlf = self.buf[end] == b'\r';
            if crlf && end + 1 == self.buf.len() {
                break;
            }
            let skip = if crlf && self.buf[end + 1] == b'\n' { 2 } else { 1 };
            let line: Vec<u8> = self.buf.drain(..end + skip).take(end).collect();
            let line = String::from_utf8_lossy(&line);
            if let Some(event) = self.line(&line) {
                out.push(event);
            }
        }
        out
    }

    fn line(&mut self, line: &str) -> Option<ServerEvent> {
        if line.is_empty() {
            let name = std::mem::take(&mut self.event);
            if !self.has_data {
                return None;
            }
            self.has_data = false;
            let data = std::mem::take(&mut self.data);
            return Some(ServerEvent { event: if name.is_empty() { "message".into() } else { name }, data, id: self.id.clone() });
        }
        if line.starts_with(':') {
            return None;
        }
        let (field, value) = match line.split_once(':') {
            Some((f, v)) => (f, v.strip_prefix(' ').unwrap_or(v)),
            None => (line, ""),
        };
        match field {
            "event" => self.event = value.to_string(),
            "data" => {
                if self.has_data {
                    self.data.push('\n');
                }
                self.data.push_str(value);
                self.has_data = true;
            }
            "id" if !value.contains('\0') => self.id = Some(value.to_string()),
            "retry" => {
                if let Ok(ms) = value.parse::<u64>() {
                    self.retry = Some(Duration::from_millis(ms));
                }
            }
            _ => {}
        }
        None
    }
}

/// Server-Sent Events read from a response.
pub struct EventStream {
    response: reqwest::Response,
    parser: EventParser,
    ready: std::collections::VecDeque<ServerEvent>,
    done: bool,
}

impl EventStream {
    pub(crate) fn new(response: reqwest::Response) -> Self {
        EventStream { response, parser: EventParser::new(), ready: Default::default(), done: false }
    }

    /// The next event, or `None` when the server closed the stream.
    pub async fn next(&mut self) -> Option<Result<ServerEvent>> {
        loop {
            if let Some(event) = self.ready.pop_front() {
                return Some(Ok(event));
            }
            if self.done {
                return None;
            }
            match self.response.chunk().await {
                Ok(Some(bytes)) => self.ready.extend(self.parser.feed(&bytes)),
                Ok(None) => self.done = true,
                Err(e) => {
                    self.done = true;
                    return Some(Err(e.into()));
                }
            }
        }
    }

    /// The reconnection delay the server asked for.
    pub fn retry(&self) -> Option<Duration> {
        self.parser.retry()
    }
}

/// Something that changed, from `/api/events`.
#[derive(Debug, Clone, Default, PartialEq, Eq, Deserialize)]
#[serde(default)]
pub struct LiveChange {
    /// `api` (an API path changed) or `job` (an execution changed).
    pub kind: String,
    /// For `api`, the path after `/api`, such as `/stacks/ID`; for `job`,
    /// the execution's id.
    pub id: String,
    /// The resource the change belongs to, when known.
    pub resource: String,
}

/// An update from `/api/events`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum LiveUpdate {
    /// The stream is open.
    Open,
    /// These things changed; views showing them should refetch.
    Change(Vec<LiveChange>),
    /// Changes were missed; every view should refetch.
    Resync,
}

/// The live update stream of `/api/events`.
pub struct LiveStream {
    events: EventStream,
}

impl LiveStream {
    pub(crate) fn new(events: EventStream) -> Self {
        LiveStream { events }
    }

    /// The next update, or `None` when the server closed the stream. Events
    /// this client does not know are skipped.
    pub async fn next(&mut self) -> Option<Result<LiveUpdate>> {
        loop {
            let event = match self.events.next().await? {
                Ok(e) => e,
                Err(e) => return Some(Err(e)),
            };
            if let Some(update) = live_update(&event) {
                return Some(update);
            }
        }
    }

    /// How long to wait before reconnecting; the server asks for 3 seconds.
    pub fn retry(&self) -> Duration {
        self.events.retry().unwrap_or(Duration::from_secs(3))
    }
}

fn live_update(event: &ServerEvent) -> Option<Result<LiveUpdate>> {
    match event.event.as_str() {
        "open" => Some(Ok(LiveUpdate::Open)),
        "resync" => Some(Ok(LiveUpdate::Resync)),
        "change" => Some(serde_json::from_str(&event.data).map(LiveUpdate::Change).map_err(Into::into)),
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_events_across_chunks() {
        let mut p = EventParser::new();
        assert!(p.feed(b"retry: 3000\nevent: open\nda").is_empty());
        let got = p.feed(b"ta: {}\n\n: keepalive\n\nevent: change\r\ndata: [{\"kind\":\"api\",\"id\":\"/stacks/s1\"}]\r\n\r");
        assert_eq!(got, vec![ServerEvent { event: "open".into(), data: "{}".into(), id: None }]);
        assert_eq!(p.retry(), Some(Duration::from_secs(3)));
        let got = p.feed(b"\nid: 7\ndata: a\ndata:b\n\n");
        assert_eq!(got.len(), 2);
        assert_eq!(got[0].event, "change");
        assert_eq!(live_update(&got[0]).unwrap().unwrap(), LiveUpdate::Change(vec![LiveChange { kind: "api".into(), id: "/stacks/s1".into(), resource: String::new() }]));
        assert_eq!(got[1], ServerEvent { event: "message".into(), data: "a\nb".into(), id: Some("7".into()) });
    }

    #[test]
    fn skips_events_without_data() {
        let mut p = EventParser::new();
        assert!(p.feed(b"event: nothing\n\n").is_empty());
        assert_eq!(p.feed(b"data\n\n")[0], ServerEvent { event: "message".into(), data: String::new(), id: None });
    }

    #[test]
    fn maps_live_updates() {
        let resync = ServerEvent { event: "resync".into(), data: "{}".into(), id: None };
        assert_eq!(live_update(&resync).unwrap().unwrap(), LiveUpdate::Resync);
        assert!(live_update(&ServerEvent { event: "other".into(), data: String::new(), id: None }).is_none());
    }
}
