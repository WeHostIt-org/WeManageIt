// Exercises the client against a small recording HTTP server.
use std::io::{BufRead, BufReader, Read, Write};
use std::net::TcpListener;
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::Duration;

use serde_json::json;
use wemanageit::{Auth, Client, Error, LiveChange, LiveUpdate};

#[derive(Debug, Clone)]
struct Seen {
    request_line: String,
    headers: Vec<(String, String)>,
    body: String,
}

impl Seen {
    fn header(&self, name: &str) -> Option<&str> {
        self.headers.iter().find(|(k, _)| k.eq_ignore_ascii_case(name)).map(|(_, v)| v.as_str())
    }
}

fn serve() -> (String, Arc<Mutex<Vec<Seen>>>) {
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let url = format!("http://{}", listener.local_addr().unwrap());
    let seen = Arc::new(Mutex::new(Vec::new()));
    let log = seen.clone();
    thread::spawn(move || {
        let mut polls = 0;
        for stream in listener.incoming() {
            let mut stream = stream.unwrap();
            let mut reader = BufReader::new(stream.try_clone().unwrap());
            let mut request_line = String::new();
            reader.read_line(&mut request_line).unwrap();
            let mut headers = Vec::new();
            let mut length = 0;
            loop {
                let mut line = String::new();
                reader.read_line(&mut line).unwrap();
                let line = line.trim_end().to_string();
                if line.is_empty() {
                    break;
                }
                let (k, v) = line.split_once(':').unwrap();
                if k.eq_ignore_ascii_case("content-length") {
                    length = v.trim().parse().unwrap();
                }
                headers.push((k.to_string(), v.trim().to_string()));
            }
            let mut body = vec![0; length];
            reader.read_exact(&mut body).unwrap();
            let seen = Seen { request_line: request_line.trim().to_string(), headers, body: String::from_utf8(body).unwrap() };
            let session = seen.header("cookie").map(str::to_string);
            if session.is_some() && seen.request_line.starts_with("GET /api/events") {
                let body = "retry: 2000\nevent: open\ndata: {}\n\n: keepalive\n\nevent: change\ndata: [{\"kind\":\"job\",\"id\":\"j1\"}]\n\nevent: resync\ndata: {}\n\n";
                log.lock().unwrap().push(seen);
                write!(stream, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}", body.len()).unwrap();
                continue;
            }
            if let Some(cookie) = session {
                let (status, extra) = match cookie.as_str() {
                    "wmi_session=s1" => ("200 OK", "Set-Cookie: wmi_session=s2; Path=/; HttpOnly\r\n"),
                    "wmi_session=s2" => ("200 OK", ""),
                    _ => ("401 Unauthorized", ""),
                };
                let origin = seen.header("origin").unwrap_or("").to_string();
                log.lock().unwrap().push(seen);
                let text = json!({"origin": origin}).to_string();
                write!(stream, "HTTP/1.1 {status}\r\n{extra}Content-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{text}", text.len()).unwrap();
                continue;
            }
            let (status, payload) = if seen.header("authorization") != Some("Bearer wmi_test") {
                ("401 Unauthorized", json!({"error": "Authentication required"}))
            } else if seen.request_line.starts_with("GET /api/jobs/j1") {
                polls += 1;
                ("200 OK", json!({"id": "j1", "state": if polls < 2 { "running" } else { "succeeded" }}))
            } else if seen.request_line.starts_with("POST /api/stacks/missing") {
                ("404 Not Found", json!({"error": "Stack not found"}))
            } else if seen.request_line.starts_with("POST") {
                ("202 Accepted", json!({"id": "j1", "state": "pending"}))
            } else {
                ("200 OK", json!([{"id": "e1", "name": "local"}]))
            };
            log.lock().unwrap().push(seen);
            let text = payload.to_string();
            write!(stream, "HTTP/1.1 {status}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{text}", text.len()).unwrap();
        }
    });
    (url, seen)
}

#[tokio::test]
async fn reads_mutates_waits_and_reports_errors() {
    let (url, seen) = serve();
    let wmi = Client::new(&url, "wmi_test").unwrap();

    let environments = wmi.list_environments(&[]).await.unwrap();
    assert_eq!(environments[0]["name"], "local");
    wmi.list_resources(&[("kind", "stack"), ("limit", "5")]).await.unwrap();
    {
        let log = seen.lock().unwrap();
        let last = log.last().unwrap();
        assert_eq!(last.request_line, "GET /api/resources?kind=stack&limit=5 HTTP/1.1");
        assert_eq!(last.header("x-wmi-request"), None);
    }

    let job = wmi.queue_compose_action("a b/c", "deploy", Some(&json!({"services": ["web"]}))).await.unwrap();
    assert_eq!(job["id"], "j1");
    {
        let log = seen.lock().unwrap();
        let last = log.last().unwrap();
        assert_eq!(last.request_line, "POST /api/stacks/a%20b%2Fc/deploy HTTP/1.1");
        assert_eq!(last.header("x-wmi-request"), Some("1"));
        assert_eq!(serde_json::from_str::<serde_json::Value>(&last.body).unwrap(), json!({"services": ["web"]}));
    }

    let done = wmi.wait_for_job("j1", Duration::from_secs(10)).await.unwrap();
    assert_eq!(done.state, "succeeded");

    match wmi.queue_compose_action::<serde_json::Value>("missing", "deploy", None).await {
        Err(Error::Api { status, message, .. }) => {
            assert_eq!(status, 404);
            assert_eq!(message, "Stack not found");
        }
        other => panic!("expected an API error, got {other:?}"),
    }
    let anonymous = Client::new(&url, "wrong").unwrap();
    assert!(matches!(anonymous.list_environments(&[]).await, Err(Error::Api { status: 401, .. })));
    assert!(matches!(Client::new("ftp://x", "k"), Err(Error::Config(_))));
}

#[tokio::test]
async fn signs_in_with_a_session_and_follows_changes() {
    let (url, seen) = serve();
    let rotated = Arc::new(Mutex::new(Vec::new()));
    let log = rotated.clone();
    let auth = Auth::Session { cookie: "wmi_session".into(), token: "s1".into() };
    let wmi = Client::with_auth(&url, auth, wemanageit::default_http_client().unwrap())
        .unwrap()
        .on_session_rotated(move |a| log.lock().unwrap().push(a.clone()));

    // The first call sends the cookie and Origin; the response rotates the token.
    let me = wmi.call("GET", "/api/me", &[], None).await.unwrap();
    assert_eq!(me["origin"], url.as_str());
    let want = Auth::Session { cookie: "wmi_session".into(), token: "s2".into() };
    assert_eq!(wmi.auth(), want);
    assert_eq!(rotated.lock().unwrap().as_slice(), &[want]);
    // Later calls, and clones, use the new token.
    wmi.clone().call("POST", "/api/me/step-up", &[], Some(json!({}))).await.unwrap();
    assert_eq!(seen.lock().unwrap().last().unwrap().header("cookie"), Some("wmi_session=s2"));

    let mut live = wmi.follow_changes().await.unwrap();
    assert_eq!(live.next().await.unwrap().unwrap(), LiveUpdate::Open);
    assert_eq!(live.next().await.unwrap().unwrap(), LiveUpdate::Change(vec![LiveChange { kind: "job".into(), id: "j1".into(), resource: String::new() }]));
    assert_eq!(live.next().await.unwrap().unwrap(), LiveUpdate::Resync);
    assert!(live.next().await.is_none());
    assert_eq!(live.retry(), Duration::from_secs(2));
    assert_eq!(seen.lock().unwrap().last().unwrap().header("accept"), Some("text/event-stream"));
}

#[cfg(feature = "models")]
#[test]
fn models_tolerate_missing_and_new_fields() {
    // Every model is #[serde(default)]: an older server's missing field and
    // a newer server's extra one both decode.
    let status: wemanageit::models::AuthStatus = serde_json::from_value(json!({"apiLevel": 1, "somethingNew": true})).unwrap();
    assert_eq!(status.api_level, 1);
    let session: wemanageit::models::DesktopSession = serde_json::from_value(json!({"token": "t", "cookie": "__Host-wmi_session"})).unwrap();
    assert_eq!(session.cookie, "__Host-wmi_session");
}
