package remote

import (
	"context"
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
	Status  string `json:"status"`
	Detail  string `json:"detail"`
}

// GatewaySettings choose the gateway and how it reaches Core.
type GatewaySettings struct {
	// Installation is the guacd add-on graphical sessions use; "" turns
	// them off.
	Installation string `json:"installation"`
	// RelayAddress is the address on Core that guacd reaches it on for
	// each session's relay: loopback or private.
	RelayAddress string `json:"relayAddress"`
	// SourceNetwork is where guacd's connections come from (CIDR); the
	// relay takes none from elsewhere.
	SourceNetwork string     `json:"sourceNetwork"`
	UpdatedBy     string     `json:"updatedBy,omitempty"`
	UpdatedAt     *time.Time `json:"updatedAt,omitempty"`
}

// GatewayView is the settings page: the settings, the installed gateways
// and whether graphical sessions can open.
type GatewayView struct {
	Settings GatewaySettings `json:"settings"`
	Gateways []Gateway       `json:"gateways"`
	Ready    bool            `json:"ready"`
	Problem  string          `json:"problem,omitempty"`
}

var defaultGateway = GatewaySettings{RelayAddress: "127.0.0.1", SourceNetwork: "127.0.0.1/32"}

// relayWindow is how long a session's relay waits for guacd.
const relayWindow = 30 * time.Second

const gatewaySchema = `
CREATE TABLE IF NOT EXISTS remote_gateway_settings(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),installation text NOT NULL DEFAULT '',
 relay_address text NOT NULL DEFAULT '127.0.0.1',source_network text NOT NULL DEFAULT '127.0.0.1/32',
 updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
`

func (m *Module) gatewaySettings(ctx context.Context) (GatewaySettings, error) {
	s := defaultGateway
	var at time.Time
	err := m.DB.QueryRow(ctx, `SELECT installation,relay_address,source_network,updated_by,updated_at FROM remote_gateway_settings WHERE tenant_id=$1`,
		int64(tenant.Of(ctx))).Scan(&s.Installation, &s.RelayAddress, &s.SourceNetwork, &s.UpdatedBy, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err == nil {
		s.UpdatedAt = &at
	}
	return s, err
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
			return set, g, nil
		}
	}
	return set, Gateway{}, errors.New("The graphical gateway was removed; choose another in Graphical Gateway")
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
	if _, _, err := m.gateway(ctx); err != nil {
		v.Problem = err.Error()
	} else {
		v.Ready = true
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
	if _, err = tx.Exec(ctx, `INSERT INTO remote_gateway_settings(installation,relay_address,source_network,updated_by,tenant_id) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(tenant_id) DO UPDATE SET installation=$1,relay_address=$2,source_network=$3,updated_by=$4,updated_at=now()`,
		in.Installation, in.RelayAddress, in.SourceNetwork, who, int64(tenant.Of(ctx))); err != nil {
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

// checkRelay checks where the relay listens and whom it lets in: a
// loopback or private address Core can listen on, and a loopback or
// private network no wider than a /8 (IPv4) or /32 (IPv6).
func checkRelay(in *GatewaySettings) error {
	in.RelayAddress = strings.TrimSpace(in.RelayAddress)
	in.SourceNetwork = strings.TrimSpace(in.SourceNetwork)
	if in.RelayAddress == "" {
		in.RelayAddress = defaultGateway.RelayAddress
	}
	if in.SourceNetwork == "" {
		in.SourceNetwork = defaultGateway.SourceNetwork
	}
	ip, err := netip.ParseAddr(in.RelayAddress)
	if err != nil || ip.Zone() != "" {
		return errors.New("Enter the relay address as an IP address")
	}
	if !ip.IsLoopback() && !ip.IsPrivate() {
		return errors.New("The relay address must be a loopback or private address: guacd connects to it without a password")
	}
	l, err := net.Listen("tcp", net.JoinHostPort(ip.String(), "0"))
	if err != nil {
		return errors.New("Core cannot listen on the relay address " + ip.String())
	}
	l.Close()
	p, err := netip.ParsePrefix(in.SourceNetwork)
	if err != nil {
		if a, e := netip.ParseAddr(in.SourceNetwork); e == nil {
			p = netip.PrefixFrom(a, a.BitLen())
		} else {
			return errors.New("Enter the gateway's network as an address or a network in CIDR form, such as 172.17.0.0/16")
		}
	}
	p = p.Masked()
	if !p.Addr().IsLoopback() && !p.Addr().IsPrivate() {
		return errors.New("The gateway's network must be loopback or private")
	}
	if p.Addr().Is4() && p.Bits() < 8 || p.Addr().Is6() && p.Bits() < 32 {
		return errors.New("The gateway's network is too wide: use at most a /8 (IPv4) or /32 (IPv6)")
	}
	in.SourceNetwork = p.String()
	in.RelayAddress = ip.String()
	return nil
}

// relay is one session's way from guacd to the desktop: a listener on the
// relay address that takes one connection, from the gateway's network,
// within relayWindow, and joins it to dial (the agent's jump to the
// desktop). Nothing else is ever accepted on it.
type relay struct {
	l       net.Listener
	network netip.Prefix
	dial    func(ctx context.Context) (net.Conn, error)
	mu      sync.Mutex
	conns   []net.Conn
	done    chan struct{}
	once    sync.Once
	// Refused counts connections from outside the network.
	refused int
}

func newRelay(set GatewaySettings, dial func(ctx context.Context) (net.Conn, error)) (*relay, error) {
	p, err := netip.ParsePrefix(set.SourceNetwork)
	if err != nil {
		return nil, errors.New("the gateway's network is not valid")
	}
	l, err := net.Listen("tcp", net.JoinHostPort(set.RelayAddress, "0"))
	if err != nil {
		return nil, fmt.Errorf("could not open the relay on %s", set.RelayAddress)
	}
	rl := &relay{l: l, network: p, dial: dial, done: make(chan struct{})}
	go rl.serve()
	return rl, nil
}

// addr is the address guacd connects to.
func (rl *relay) addr() (string, int) {
	a := rl.l.Addr().(*net.TCPAddr)
	return a.IP.String(), a.Port
}

func (rl *relay) serve() {
	_ = rl.l.(*net.TCPListener).SetDeadline(time.Now().Add(relayWindow))
	for {
		c, err := rl.l.Accept()
		if err != nil {
			rl.l.Close()
			return
		}
		from, ok := netip.AddrFromSlice(c.RemoteAddr().(*net.TCPAddr).IP)
		if !ok || !rl.network.Contains(from.Unmap()) {
			rl.mu.Lock()
			rl.refused++
			rl.mu.Unlock()
			slog.Warn("Remote Access: the relay refused a connection from outside the gateway's network", "from", from.String())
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
		for _, c := range rl.conns {
			c.Close()
		}
		rl.mu.Unlock()
	})
}
