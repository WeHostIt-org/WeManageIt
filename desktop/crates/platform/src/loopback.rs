//! The one-shot loopback listener for browser sign-in (RFC 8252 §7.3).
//!
//! It listens on `127.0.0.1` at a port the system picks, answers exactly one
//! `GET /callback?…` with a page telling the person to go back to the app,
//! and hands over the query string. Anything else gets a 404 and the
//! listener keeps waiting, until the deadline.

use std::io::{self, BufRead, BufReader, Write};
use std::net::{SocketAddr, TcpListener, TcpStream};
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

pub struct Loopback {
    listener: TcpListener,
    addr: SocketAddr,
}

const DONE_PAGE: &str = "<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\"><title>WeManageIt Desktop</title>\
<style>body{font:16px system-ui,sans-serif;background:#0f1215;color:#f3f5f7;display:grid;place-items:center;height:100vh;margin:0}\
p{color:#aab4bf}</style></head><body><main><h1>You Can Close This Tab</h1><p>Go back to WeManageIt Desktop to continue.</p></main></body></html>";

impl Loopback {
    /// Binds a listener on 127.0.0.1 at a free port.
    pub fn bind() -> io::Result<Self> {
        let listener = TcpListener::bind(("127.0.0.1", 0))?;
        let addr = listener.local_addr()?;
        Ok(Loopback { listener, addr })
    }

    /// The redirect address to give the server: `http://127.0.0.1:<port>/callback`.
    pub fn redirect_uri(&self) -> String {
        format!("http://127.0.0.1:{}/callback", self.addr.port())
    }

    /// Waits up to `timeout` for the browser and returns the callback's query
    /// string (without `?`).
    pub fn wait(self, timeout: Duration) -> io::Result<String> {
        self.wait_unless(timeout, &AtomicBool::new(false))
    }

    /// Like [`Loopback::wait`], giving up with `Interrupted` as soon as
    /// `cancelled` is set (the person chose Cancel).
    pub fn wait_unless(self, timeout: Duration, cancelled: &AtomicBool) -> io::Result<String> {
        let deadline = Instant::now() + timeout;
        self.listener.set_nonblocking(true)?;
        loop {
            if cancelled.load(Ordering::Relaxed) {
                return Err(io::Error::new(io::ErrorKind::Interrupted, "cancelled"));
            }
            match self.listener.accept() {
                Ok((stream, peer)) => {
                    if !peer.ip().is_loopback() {
                        continue;
                    }
                    if let Some(query) = answer(stream)? {
                        return Ok(query);
                    }
                }
                Err(e) if e.kind() == io::ErrorKind::WouldBlock => {
                    if Instant::now() >= deadline {
                        return Err(io::Error::new(io::ErrorKind::TimedOut, "the browser did not come back in time"));
                    }
                    std::thread::sleep(Duration::from_millis(50));
                }
                Err(e) => return Err(e),
            }
        }
    }
}

/// Reads one request; returns its query when it is the callback.
fn answer(stream: TcpStream) -> io::Result<Option<String>> {
    stream.set_nonblocking(false)?;
    stream.set_read_timeout(Some(Duration::from_secs(5)))?;
    let mut reader = BufReader::new(stream.try_clone()?);
    let mut line = String::new();
    if reader.read_line(&mut line).is_err() {
        return Ok(None);
    }
    // Drain the headers so the browser sees a clean response.
    let mut header = String::new();
    while reader.read_line(&mut header).map(|n| n > 2).unwrap_or(false) {
        header.clear();
    }
    let mut stream = stream;
    let target = line.split_whitespace().nth(1).unwrap_or("");
    let query = match (line.starts_with("GET "), target.split_once('?')) {
        (true, Some(("/callback", q))) => Some(q.to_string()),
        (true, None) if target == "/callback" => Some(String::new()),
        _ => None,
    };
    let (status, body) = if query.is_some() { ("200 OK", DONE_PAGE) } else { ("404 Not Found", "Not found") };
    let _ = write!(
        stream,
        "HTTP/1.1 {status}\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: {}\r\nCache-Control: no-store\r\nReferrer-Policy: no-referrer\r\nConnection: close\r\n\r\n{body}",
        body.len()
    );
    let _ = stream.flush();
    Ok(query)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Read;

    fn get(uri: &str, path: &str) -> String {
        let addr = uri.trim_start_matches("http://").trim_end_matches("/callback").to_string();
        let mut s = TcpStream::connect(addr).unwrap();
        write!(s, "GET {path} HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n").unwrap();
        let mut out = String::new();
        s.read_to_string(&mut out).unwrap();
        out
    }

    #[test]
    fn returns_the_callback_query() {
        let lb = Loopback::bind().unwrap();
        let uri = lb.redirect_uri();
        assert!(uri.starts_with("http://127.0.0.1:") && uri.ends_with("/callback"));
        let client = std::thread::spawn({
            let uri = uri.clone();
            move || {
                let miss = get(&uri, "/favicon.ico");
                let hit = get(&uri, "/callback?code=abc&state=xyz");
                (miss, hit)
            }
        });
        let query = lb.wait(Duration::from_secs(10)).unwrap();
        assert_eq!(query, "code=abc&state=xyz");
        let (miss, hit) = client.join().unwrap();
        assert!(miss.starts_with("HTTP/1.1 404"));
        assert!(hit.starts_with("HTTP/1.1 200") && hit.contains("You Can Close This Tab"));
    }

    #[test]
    fn stops_when_cancelled() {
        let lb = Loopback::bind().unwrap();
        let err = lb.wait_unless(Duration::from_secs(10), &AtomicBool::new(true)).unwrap_err();
        assert_eq!(err.kind(), io::ErrorKind::Interrupted);
    }

    #[test]
    fn gives_up_at_the_deadline() {
        let lb = Loopback::bind().unwrap();
        let err = lb.wait(Duration::from_millis(100)).unwrap_err();
        assert_eq!(err.kind(), io::ErrorKind::TimedOut);
    }
}
