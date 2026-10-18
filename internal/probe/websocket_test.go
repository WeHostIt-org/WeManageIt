package probe

import (
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

func TestWebSocketUpgrade(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Token") != "t" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"chat"}})
		if err != nil {
			return
		}
		c.CloseNow()
	})
	mux.HandleFunc("/plain", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "hi") })
	mux.HandleFunc("/badaccept", func(w http.ResponseWriter, r *http.Request) {
		c, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: wrong\r\n\r\n")
		rw.Flush()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	tlsSrv := httptest.NewTLSServer(mux)
	defer tlsSrv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(tlsSrv.Certificate())
	ws := "ws" + strings.TrimPrefix(srv.URL, "http")
	wss := "wss" + strings.TrimPrefix(tlsSrv.URL, "https")
	tok := map[string]string{"X-Token": "t"}
	tests := []struct {
		name string
		s    Spec
		up   bool
		msg  string
		cert bool
	}{
		{"upgrade", Spec{URL: ws + "/ws", Headers: tok}, true, "101 Switching Protocols", false},
		{"tls upgrade", Spec{URL: wss + "/ws", Headers: tok}, true, "101 Switching Protocols", true},
		{"subprotocol", Spec{URL: ws + "/ws", Headers: tok, WSSubprotocol: "chat"}, true, "101 Switching Protocols", false},
		{"subprotocol refused", Spec{URL: ws + "/ws", Headers: tok, WSSubprotocol: "mqtt"}, false, `server did not accept subprotocol "mqtt"`, false},
		{"header missing", Spec{URL: ws + "/ws"}, false, "HTTP 403 Forbidden, expected 101 Switching Protocols", false},
		{"no upgrade", Spec{URL: ws + "/plain"}, false, "HTTP 200 OK, expected 101 Switching Protocols", false},
		{"bad accept", Spec{URL: ws + "/badaccept"}, false, "", false},
		{"bad accept ignored", Spec{URL: ws + "/badaccept", WSIgnoreAcceptHeader: true}, true, "101 Switching Protocols", false},
		{"ignore accept still needs 101", Spec{URL: ws + "/plain", WSIgnoreAcceptHeader: true}, false, "HTTP 200 OK", false},
		{"ignore accept with tls", Spec{URL: wss + "/ws", Headers: tok, WSIgnoreAcceptHeader: true}, true, "101 Switching Protocols", true},
	}
	for _, tt := range tests {
		s := tt.s
		s.Type = "websocket-upgrade"
		r := httpRun(&s, &Env{Roots: roots})
		if r.Up != tt.up || !strings.HasPrefix(r.Message, tt.msg) {
			t.Fatalf("%s: got up=%v %q, want up=%v %q", tt.name, r.Up, r.Message, tt.up, tt.msg)
		}
		if (r.Cert != nil) != tt.cert {
			t.Fatalf("%s: cert %+v, want cert=%v", tt.name, r.Cert, tt.cert)
		}
	}
}
