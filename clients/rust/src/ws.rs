//! WebSockets: the WebSocket API (`/api/ws`, subprotocol `wmi.v1`) and
//! terminals (`wmi.terminal.v1`).

pub use tokio_tungstenite;
use tokio_tungstenite::tungstenite::client::IntoClientRequest;
use tokio_tungstenite::tungstenite::http::HeaderValue;
use tokio_tungstenite::{MaybeTlsStream, WebSocketStream};

use crate::{Client, Error, Result};

/// The WebSocket API's subprotocol.
pub const PROTOCOL: &str = "wmi.v1";
/// The subprotocol of terminals and consoles.
pub const TERMINAL_PROTOCOL: &str = "wmi.terminal.v1";

/// An open WebSocket.
pub type WebSocket = WebSocketStream<MaybeTlsStream<tokio::net::TcpStream>>;

impl From<tokio_tungstenite::tungstenite::Error> for Error {
    fn from(e: tokio_tungstenite::tungstenite::Error) -> Self {
        Error::WebSocket(Box::new(e))
    }
}

impl Client {
    /// Opens a WebSocket at `path` (such as `/api/ws` or
    /// `/api/terminals/{id}/attach`) with `protocol`, sending this client's
    /// credentials and, for a session, a matching Origin. Query strings are
    /// refused by terminal endpoints, so `path` should have none.
    pub async fn websocket(&self, path: &str, protocol: &str) -> Result<WebSocket> {
        let url = websocket_url(self.base_url(), path)?;
        let mut request = url.as_str().into_client_request()?;
        let headers = request.headers_mut();
        for (name, value) in self.auth_headers().iter() {
            if let Ok(v) = HeaderValue::from_bytes(value.as_bytes()) {
                if let Ok(n) = tokio_tungstenite::tungstenite::http::HeaderName::from_bytes(name.as_str().as_bytes()) {
                    headers.insert(n, v);
                }
            }
        }
        headers.insert(
            "Sec-WebSocket-Protocol",
            HeaderValue::from_str(protocol).map_err(|_| Error::Config(format!("invalid subprotocol {protocol}")))?,
        );
        let (socket, response) = tokio_tungstenite::connect_async(request).await?;
        let chosen = response.headers().get("Sec-WebSocket-Protocol").and_then(|v| v.to_str().ok());
        if chosen != Some(protocol) {
            return Err(Error::Config(format!("the server did not accept the {protocol} subprotocol")));
        }
        Ok(socket)
    }
}

/// Turns the server address and a path into a ws:// or wss:// URL.
fn websocket_url(base: &str, path: &str) -> Result<String> {
    let rest = if let Some(rest) = base.strip_prefix("https://") {
        format!("wss://{rest}")
    } else if let Some(rest) = base.strip_prefix("http://") {
        format!("ws://{rest}")
    } else {
        return Err(Error::Config("url must be an http or https address".into()));
    };
    Ok(format!("{rest}{path}"))
}

#[cfg(test)]
mod tests {
    #[test]
    fn builds_websocket_urls() {
        assert_eq!(super::websocket_url("https://m.example/wmi", "/api/ws").unwrap(), "wss://m.example/wmi/api/ws");
        assert_eq!(super::websocket_url("http://127.0.0.1:8080", "/api/ws").unwrap(), "ws://127.0.0.1:8080/api/ws");
    }
}
