package remote

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Graphical sessions (RDP and VNC) run through the guacd add-on, the
// gateway: Core does the Guacamole handshake with it and gives it, instead
// of the desktop's address, a one-time relay on Core that goes on through
// the connection's server's agent. So a desktop is reached like an SSH
// host, through the same agent, jump rules and host checks, and guacd
// itself needs to reach only Core (docs/REMOTE-ACCESS.md, "Graphical
// sessions").

// Gateway is an installed guacd add-on, from the add-ons module.
type Gateway struct {
	Installation string `json:"installation"`
	Name         string `json:"name"`
	Environment  string `json:"environment"`
	// Address is where Core reaches it (host:port), "" when it cannot.
	Address string `json:"address"`
	// Local says the add-on runs on Core's own host (its server's Docker
	// is Core's local socket): only then may Core reach guacd without TLS.
	Local bool `json:"local"`
	// Source is the one address guacd's connections come from, and Relay
	// the address on Core it reaches, on the network only the two share;
	// both from the add-on's deployment, "" when unknown.
	Source string `json:"source,omitempty"`
	Relay  string `json:"relay,omitempty"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

// GatewaySettings choose the gateway and how it reaches Core.
type GatewaySettings struct {
	// Installation is the guacd add-on graphical sessions use; "" turns
	// them off.
	Installation string `json:"installation"`
	// RelayAddress is the address on Core that guacd reaches it on for
	// each session's relay: loopback or private. Empty uses the gateway's
	// own network (Gateway.Relay), else 127.0.0.1.
	RelayAddress string `json:"relayAddress"`
	// SourceAddress is the one address guacd's connections come from; the
	// relay takes none from any other. Empty uses the gateway's address on
	// its network (Gateway.Source), else 127.0.0.1.
	SourceAddress string `json:"sourceAddress"`
	// Fingerprint is the SHA-256 fingerprint of guacd's TLS certificate,
	// in hex. Set, Core reaches guacd only over TLS with that certificate;
	// a gateway on another server needs it.
	Fingerprint string     `json:"fingerprint"`
	UpdatedBy   string     `json:"updatedBy,omitempty"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"`
}

// GatewayView is the settings page: the settings, the installed gateways
// and whether graphical sessions can open.
type GatewayView struct {
	Settings GatewaySettings `json:"settings"`
	Gateways []Gateway       `json:"gateways"`
	Ready    bool            `json:"ready"`
	Problem  string          `json:"problem,omitempty"`
	// RelayInUse and SourceInUse are the relay address and guacd's address
	// sessions use now, with empty settings filled in from the gateway.
	RelayInUse  string `json:"relayInUse,omitempty"`
	SourceInUse string `json:"sourceInUse,omitempty"`
}

// relayWindow is the longest a session's relay waits for guacd;
// afterHandshake is how long it still waits once guacd said ready.
const (
	relayWindow    = 30 * time.Second
	afterHandshake = 10 * time.Second
)

const gatewaySchema = `
CREATE TABLE IF NOT EXISTS remote_gateway_settings(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),installation text NOT NULL DEFAULT '',
 relay_address text NOT NULL DEFAULT '',source_address text NOT NULL DEFAULT '',fingerprint text NOT NULL DEFAULT '',
 updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
`

func (m *Module) gatewaySettings(ctx context.Context) (GatewaySettings, error) {
	var s GatewaySettings
	var at time.Time
	err := m.DB.QueryRow(ctx, `SELECT installation,relay_address,source_address,fingerprint,updated_by,updated_at FROM remote_gateway_settings WHERE tenant_id=$1`,
		int64(tenant.Of(ctx))).Scan(&s.Installation, &s.RelayAddress, &s.SourceAddress, &s.Fingerprint, &s.UpdatedBy, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err == nil {
		s.UpdatedAt = &at
	}
	return s, err
}

// relayFor is where the relay listens and whom it lets in for a gateway:
// the settings, else the gateway's own network, else loopback.
func relayFor(set GatewaySettings, g Gateway) (string, string) {
	relay, source := set.RelayAddress, set.SourceAddress
	if relay == "" {
		relay = g.Relay
	}
	if source == "" {
		source = g.Source
	}
	if relay == "" {
		relay = "127.0.0.1"
	}
	if source == "" {
		source = "127.0.0.1"
	}
	return relay, source
}

// gateway is the gateway graphical sessions use now, or why there is none.
func (m *Module) gateway(ctx context.Context) (GatewaySettings, Gateway, error) {
	set, err := m.gatewaySettings(ctx)
	if err != nil {
		return set, Gateway{}, errors.New("Could not load the graphical gateway settings")
	}
	if set.Installation == "" {
		return set, Gateway{}, errors.New("Graphical sessions are off: an administrator chooses a gateway (the guacd add-on) in Remote Connections, Graphical Gateway")
	}
	if m.Gateways == nil {
		return set, Gateway{}, errors.New("Graphical sessions are not available here")
	}
	list, err := m.Gateways(ctx)
	if err != nil {
		return set, Gateway{}, errors.New("Could not list the gateways")
	}
	for _, g := range list {
		if g.Installation == set.Installation {
			if g.Address == "" {
				return set, g, errors.New("The graphical gateway cannot be used: " + strings.TrimSpace(g.Detail+" Core reaches it only on a private address."))
			}
			// guacd hears the desktop's Credential: in the clear only on
			// Core's own host, elsewhere only over TLS to a pinned
			// certificate.
			if !g.Local && set.Fingerprint == "" {
				return set, g, errors.New("The graphical gateway runs on another server: enter the fingerprint of guacd's TLS certificate in Graphical Gateway, or install the gateway on Core's own server")
			}
			return set, g, nil
		}
	}
	return set, Gateway{}, errors.New("The graphical gateway was removed; choose another in Graphical Gateway")
}

// dialGateway reaches guacd: over TLS to the pinned certificate when the
// settings name one, else in the clear (Core's own host only, as gateway
// checked).
func dialGateway(ctx context.Context, set GatewaySettings, g Gateway) (net.Conn, error) {
	d := netguard.Guard(&net.Dialer{Timeout: 10 * time.Second})
	if set.Fingerprint == "" {
		if !g.Local {
			return nil, errors.New("guacd on another server needs TLS")
		}
		return d.DialContext(ctx, "tcp", g.Address)
	}
	want, err := hex.DecodeString(set.Fingerprint)
	if err != nil || len(want) != sha256.Size {
		return nil, errors.New("the gateway's fingerprint is not valid")
	}
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		// The certificate is pinned instead of checked against a CA:
		// guacd's is mostly self-signed.
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("no certificate")
			}
			got := sha256.Sum256(cs.PeerCertificates[0].Raw)
			if subtle.ConstantTimeCompare(got[:], want) != 1 {
				return errors.New("guacd's certificate does not match the pinned fingerprint")
			}
			return nil
		},
	}
	td := tls.Dialer{NetDialer: d, Config: cfg}
	return td.DialContext(ctx, "tcp", g.Address)
}
func (m *Module) readGateway(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	set, err := m.gatewaySettings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the graphical gateway settings")
		return
	}
	v := GatewayView{Settings: set, Gateways: []Gateway{}}
	if m.Gateways != nil {
		if list, err := m.Gateways(ctx); err == nil {
			v.Gateways = list
		}
	}
	if set, g, err := m.gateway(ctx); err != nil {
		v.Problem = err.Error()
	} else {
		v.Ready = true
		// What the relay uses now, filled in from the gateway's network.
		v.RelayInUse, v.SourceInUse = relayFor(set, g)
	}
	platform.JSON(w, 200, v)
}

func (m *Module) saveGateway(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in GatewaySettings
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	in.Installation = strings.TrimSpace(in.Installation)
	if err := checkRelay(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Installation != "" {
		found := false
		if m.Gateways != nil {
			if list, err := m.Gateways(ctx); err == nil {
				for _, g := range list {
					found = found || g.Installation == in.Installation
				}
			}
		}
		if !found {
			platform.Error(w, 400, "Choose an installed guacd add-on")
			return
		}
	}
	before, _ := m.gatewaySettings(ctx)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the graphical gateway settings")
		return
	}
	defer tx.Rollback(ctx)
	who := platform.CurrentUser(r).Username
	if _, err = tx.Exec(ctx, `INSERT INTO remote_gateway_settings(installation,relay_address,source_address,fingerprint,updated_by,tenant_id) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(tenant_id) DO UPDATE SET installation=$1,relay_address=$2,source_address=$3,fingerprint=$4,updated_by=$5,updated_at=now()`,
		in.Installation, in.RelayAddress, in.SourceAddress, in.Fingerprint, who, int64(tenant.Of(ctx))); err != nil {
		platform.Error(w, 500, "Could not save the graphical gateway settings")
		return
	}
	before.UpdatedBy, before.UpdatedAt = "", nil
	if err = platform.AuditTx(ctx, tx, r, "remote.gateway.settings", "remote-gateway", "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the graphical gateway settings")
		return
	}
	m.readGateway(w, r)
}

// checkRelay checks the settings: the relay on a loopback or private
// address Core can listen on, guacd's connections from one loopback or
// private address, and a fingerprint of 64 hex digits. Empty addresses
// follow the gateway's own network.
func checkRelay(in *GatewaySettings) error {
	in.RelayAddress = strings.TrimSpace(in.RelayAddress)
	in.SourceAddress = strings.TrimSpace(in.SourceAddress)
	fp := strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(strings.TrimSpace(in.Fingerprint)))
	fp = strings.TrimPrefix(fp, "sha256")
	if fp != "" {
		if b, err := hex.DecodeString(fp); err != nil || len(b) != sha256.Size {
			return errors.New("Enter the SHA-256 fingerprint of guacd's certificate: 64 hex digits, with or without colons")
		}
	}
	in.Fingerprint = fp
	if in.RelayAddress != "" {
		ip, err := netip.ParseAddr(in.RelayAddress)
		if err != nil || ip.Zone() != "" {
			return errors.New("Enter the relay address as an IP address")
		}
		ip = ip.Unmap()
		if !ip.IsLoopback() && !ip.IsPrivate() {
			return errors.New("The relay address must be a loopback or private address: guacd connects to it without a password")
		}
		l, err := net.Listen("tcp", net.JoinHostPort(ip.String(), "0"))
		if err != nil {
			return errors.New("Core cannot listen on the relay address " + ip.String())
		}
		l.Close()
		in.RelayAddress = ip.String()
	}
	if in.SourceAddress != "" {
		a, err := netip.ParseAddr(in.SourceAddress)
		if err != nil || a.Zone() != "" {
			return errors.New("Enter guacd's address as one IP address, not a network")
		}
		a = a.Unmap()
		if !a.IsLoopback() && !a.IsPrivate() {
			return errors.New("guacd's address must be loopback or private")
		}
		in.SourceAddress = a.String()
	}
	return nil
}

// relay is one session's way from guacd to the desktop: a listener on the
// relay address that takes one connection, from guacd's one address,
// while the handshake runs, and joins it to dial (the agent's jump to the
// desktop). A connection from any other address is closed without using
// up the one; nothing is accepted after it.
type relay struct {
	l      net.Listener
	source netip.Addr
	dial   func(ctx context.Context) (net.Conn, error)
	mu     sync.Mutex
	conns  []net.Conn
	joined bool
	closed bool
	once   sync.Once
	// refused counts connections from other addresses.
	refused int
}

func newRelay(address, source string, dial func(ctx context.Context) (net.Conn, error)) (*relay, error) {
	src, err := netip.ParseAddr(source)
	if err != nil {
		return nil, errors.New("guacd's address is not valid")
	}
	l, err := net.Listen("tcp", net.JoinHostPort(address, "0"))
	if err != nil {
		return nil, fmt.Errorf("could not open the relay on %s", address)
	}
	rl := &relay{l: l, source: src.Unmap(), dial: dial}
	_ = l.(*net.TCPListener).SetDeadline(time.Now().Add(relayWindow))
	go rl.serve()
	return rl, nil
}

// addr is the address guacd connects to.
func (rl *relay) addr() (string, int) {
	a := rl.l.Addr().(*net.TCPAddr)
	return a.IP.String(), a.Port
}

// handshakeDone shortens the wait: guacd said ready, and connects to the
// desktop soon after or not at all.
func (rl *relay) handshakeDone() {
	_ = rl.l.(*net.TCPListener).SetDeadline(time.Now().Add(afterHandshake))
}

func (rl *relay) serve() {
	for {
		c, err := rl.l.Accept()
		if err != nil {
			rl.l.Close()
			return
		}
		from, ok := netip.AddrFromSlice(c.RemoteAddr().(*net.TCPAddr).IP)
		if !ok || from.Unmap() != rl.source {
			rl.mu.Lock()
			rl.refused++
			rl.mu.Unlock()
			slog.Warn("Remote Access: the relay refused a connection that did not come from the gateway", "from", from.String())
			c.Close()
			continue
		}
		// One connection only: the listener closes now.
		rl.l.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		up, err := rl.dial(ctx)
		cancel()
		if err != nil {
			c.Close()
			return
		}
		rl.mu.Lock()
		if rl.closed {
			// The session ended while the jump was being made.
			rl.mu.Unlock()
			up.Close()
			c.Close()
			return
		}
		rl.joined = true
		rl.conns = append(rl.conns, c, up)
		rl.mu.Unlock()
		go func() { _, _ = io.Copy(up, c); _ = up.Close() }()
		_, _ = io.Copy(c, up)
		_ = c.Close()
		return
	}
}

// Close ends the relay and anything it joined.
func (rl *relay) Close() {
	rl.once.Do(func() {
		rl.l.Close()
		rl.mu.Lock()
		rl.closed = true
		for _, c := range rl.conns {
			c.Close()
		}
		rl.mu.Unlock()
	})
}
