package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// WebSockets to pinned hosts (API 6, item 26; storage S1). TrueNAS's API
// is JSON-RPC over a WebSocket, usually behind a self-signed certificate.
// A handler's new WebSocket("wss://<pinned host>/…") goes to Core instead
// (runtime.go's wrapper), carrying the call's token as its sub-protocol;
// Core dials the host through the probe guard, trusting only the pinned
// certificate, adds any credential it holds to the upgrade request, and
// relays messages until either side closes or the token expires.

const socketPath = "/hooks/plugin-runtime/socket"

// Limits of a relayed WebSocket.
const (
	maxSocketMessage = 8 << 20
	maxSocketTotal   = 64 << 20
)

// socket relays a handler's WebSocket to a pinned or credentialed host.
func (m *Module) socket(w http.ResponseWriter, r *http.Request) {
	token := ""
	for _, p := range strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",") {
		if p = strings.TrimSpace(p); strings.HasPrefix(p, "wmip_") {
			token = p
		}
	}
	if token == "" {
		platform.Error(w, 403, "Only running plugins use the socket relay")
		return
	}
	var raw []byte
	var plugin, conn string
	var login bool
	var forTenant tenant.ID
	var expires time.Time
	if err := m.DB.QueryRow(r.Context(), `SELECT relay,plugin_id,connection,login,expires_at,for_tenant FROM plugin_tokens WHERE digest=$1 AND expires_at>now() AND NOT tool`, tokenDigest(token)).
		Scan(&raw, &plugin, &conn, &login, &expires, &forTenant); err != nil {
		platform.Error(w, 401, "Plugin credentials expired with their call")
		return
	}
	relay := map[string]string{}
	_ = json.Unmarshal(raw, &relay)
	target, err := url.Parse(r.URL.Query().Get("url"))
	if err != nil || (target.Scheme != "wss" && target.Scheme != "ws") || target.Host == "" || target.User != nil {
		platform.Error(w, 400, "Relay a ws or wss address")
		return
	}
	route, ok := relay[target.Host]
	if !ok {
		route, ok = relay[target.Hostname()]
	}
	pin, pinned := strings.CutPrefix(route, pinPrefix)
	if !pinned {
		pin = ""
	}
	switch {
	case !ok:
		platform.Error(w, 403, "This plugin does not relay requests to "+target.Host)
		return
	case !pinned && route != corePrefix:
		platform.Error(w, 501, "WebSockets through a server's agent are not supported yet")
		return
	case pinned && target.Scheme != "wss":
		platform.Error(w, 400, "A pinned host is reached over wss")
		return
	}
	e, err := m.egressContext(r.Context(), plugin, conn, login, forTenant)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	client, err := e.client(pin, target.Host)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// The credential Core holds goes on the upgrade request.
	httpURL := *target
	httpURL.Scheme = map[string]string{"ws": "http", "wss": "https"}[target.Scheme]
	req, _ := http.NewRequestWithContext(r.Context(), "GET", httpURL.String(), nil)
	if _, err := m.authorizeRequest(r.Context(), e, req, false); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	dialURL := *req.URL
	dialURL.Scheme = target.Scheme
	ctx, cancel := context.WithDeadline(context.WithoutCancel(r.Context()), expires)
	defer cancel()
	var protocols []string
	if p := r.URL.Query().Get("protocols"); p != "" {
		protocols = strings.Split(p, ",")
	}
	upstream, res, err := websocket.Dial(ctx, dialURL.String(), &websocket.DialOptions{HTTPClient: client, HTTPHeader: req.Header, Subprotocols: protocols})
	if err != nil {
		status := 0
		if res != nil {
			status = res.StatusCode
		}
		msg := "Could not open the WebSocket: " + scrub(err).Error()
		if status != 0 {
			msg += " (HTTP " + http.StatusText(status) + ")"
		}
		platform.Error(w, 502, msg)
		return
	}
	defer upstream.CloseNow()
	upstream.SetReadLimit(maxSocketMessage)
	down, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{token}, InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer down.CloseNow()
	down.SetReadLimit(maxSocketMessage)
	var total atomic.Int64
	pipe := func(from, to *websocket.Conn) error {
		for {
			kind, data, err := from.Read(ctx)
			if err != nil {
				return err
			}
			if total.Add(int64(len(data))) > maxSocketTotal {
				return errors.New("the WebSocket carried more than 64 MiB")
			}
			if err := to.Write(ctx, kind, data); err != nil {
				return err
			}
		}
	}
	done := make(chan error, 2)
	go func() { done <- pipe(down, upstream) }()
	go func() { done <- pipe(upstream, down) }()
	err = <-done
	reason := "closed"
	if err != nil && websocket.CloseStatus(err) == -1 && ctx.Err() == nil {
		reason = truncate(scrub(err).Error(), 120)
	}
	_ = upstream.Close(websocket.StatusNormalClosure, reason)
	_ = down.Close(websocket.StatusNormalClosure, reason)
}
