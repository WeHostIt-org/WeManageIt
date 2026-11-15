//! The `wmi.terminal.v1` WebSocket: Core sends the scrollback and then live
//! output as binary frames; the app sends keystrokes as binary frames and
//! `{"type":"resize","cols":n,"rows":n}` as text. `{"type":"exit","code":n}`
//! reports the end. Closing the socket detaches; the session keeps running
//! in Core until it is closed (`DELETE /api/terminals/{id}`).

use futures_util::{SinkExt, StreamExt};
use serde_json::{json, Value};
use tokio::sync::mpsc;
use wemanageit::tokio_tungstenite::tungstenite::Message;
use wemanageit::{path, Client, TERMINAL_PROTOCOL};

/// Something from the session.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Output {
    Bytes(Vec<u8>),
    /// The session ended with this exit code.
    Exit(i64),
    /// The connection closed without an exit; the session may still run.
    Detached,
}

/// Something to send to the session.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Input {
    Bytes(Vec<u8>),
    Resize { cols: u16, rows: u16 },
    Detach,
}

/// The text frame that resizes the session.
pub fn resize_message(cols: u16, rows: u16) -> String {
    json!({"type": "resize", "cols": cols, "rows": rows}).to_string()
}

/// Reads a text frame from Core.
pub fn parse_control(text: &str) -> Option<Output> {
    let v: Value = serde_json::from_str(text).ok()?;
    match v.get("type")?.as_str()? {
        "exit" => Some(Output::Exit(v.get("code").and_then(Value::as_i64).unwrap_or(0))),
        _ => None,
    }
}

/// An attached terminal: send [`Input`], receive [`Output`].
pub struct Attached {
    pub input: mpsc::UnboundedSender<Input>,
    pub output: mpsc::UnboundedReceiver<Output>,
}

/// Attaches to terminal `id` and pumps frames on the current Tokio runtime.
pub async fn attach(client: &Client, id: &str) -> wemanageit::Result<Attached> {
    let socket = client.websocket(&path("/api/terminals/{id}/attach", &[("id", id)]), TERMINAL_PROTOCOL).await?;
    let (mut sink, mut stream) = socket.split();
    let (in_tx, mut in_rx) = mpsc::unbounded_channel::<Input>();
    let (out_tx, out_rx) = mpsc::unbounded_channel::<Output>();

    tokio::spawn(async move {
        while let Some(input) = in_rx.recv().await {
            let sent = match input {
                Input::Bytes(b) => sink.send(Message::Binary(b.into())).await,
                Input::Resize { cols, rows } => sink.send(Message::Text(resize_message(cols, rows).into())).await,
                Input::Detach => {
                    let _ = sink.close().await;
                    break;
                }
            };
            if sent.is_err() {
                break;
            }
        }
    });

    tokio::spawn(async move {
        while let Some(frame) = stream.next().await {
            let out = match frame {
                Ok(Message::Binary(b)) => Some(Output::Bytes(b.to_vec())),
                Ok(Message::Text(t)) => parse_control(t.as_str()),
                Ok(Message::Close(_)) | Err(_) => break,
                Ok(_) => None,
            };
            if let Some(out) = out {
                let exit = matches!(out, Output::Exit(_));
                if out_tx.send(out).is_err() || exit {
                    return;
                }
            }
        }
        let _ = out_tx.send(Output::Detached);
    });

    Ok(Attached { input: in_tx, output: out_rx })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn speaks_the_control_messages() {
        let v: Value = serde_json::from_str(&resize_message(120, 40)).unwrap();
        assert_eq!(v, json!({"type": "resize", "cols": 120, "rows": 40}));
        assert_eq!(parse_control(r#"{"type":"exit","code":3}"#), Some(Output::Exit(3)));
        assert_eq!(parse_control(r#"{"type":"other"}"#), None);
        assert_eq!(parse_control("not json"), None);
    }
}
