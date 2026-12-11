package firewall

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/crowdsec"
	"wemanageit/internal/modules/fail2ban"
	"wemanageit/internal/platform"
)

// A Banner reaches another module's guarded ban path for active response
// (FW6): CrowdSec decisions and Fail2ban bans go only through those
// modules' own checks (their right, the protected addresses, the Servers
// the person may run things on, their approval policy, their audit and
// request history). Firewall Management never writes a ban itself.
type Banner interface {
	// Name is the engine: crowdsec or fail2ban.
	Name() string
	Ban(ctx context.Context, u platform.User, o BanOrder) (BanReceipt, error)
	Unban(ctx context.Context, u platform.User, o BanOrder) (BanReceipt, error)
	// State is a request's state in its module: queued, approval, running,
	// done, partial, failed or rejected; empty when it is gone.
	State(ctx context.Context, request string) string
}

// BanOrder is one address to ban or unban, and where.
type BanOrder struct {
	Address     string
	Servers     []string
	Connections []string
	Jail        string
	Duration    time.Duration
	Reason      string
}

// BanReceipt is the request a module recorded.
type BanReceipt struct {
	Request string
	State   string
	Places  int
}

// AddBanner registers an engine active response may ban through; Core
// registers only the modules its edition runs.
func (m *Module) AddBanner(b Banner) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.banners == nil {
		m.banners = map[string]Banner{}
	}
	m.banners[b.Name()] = b
}

func (m *Module) banner(name string) Banner {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.banners[name]
}

// CrowdSecBanner bans through crowdsec.DecisionService.
func CrowdSecBanner(svc crowdsec.DecisionService, db *pgxpool.Pool) Banner {
	return crowdsecBanner{svc, db}
}

type crowdsecBanner struct {
	svc crowdsec.DecisionService
	db  *pgxpool.Pool
}

func (crowdsecBanner) Name() string { return "crowdsec" }

func (c crowdsecBanner) input(o BanOrder) crowdsec.ActionInput {
	in := crowdsec.ActionInput{Scope: "ip", Value: o.Address, Confirm: o.Address, Servers: nonNil(o.Servers), Connections: nonNil(o.Connections), Reason: o.Reason}
	if o.Duration > 0 {
		in.Duration, in.Type = strconv.Itoa(int(o.Duration.Minutes()))+"m", "ban"
	}
	return in
}

func (c crowdsecBanner) Ban(ctx context.Context, u platform.User, o BanOrder) (BanReceipt, error) {
	r, err := c.svc.AddDecision(ctx, u, "", c.input(o))
	return BanReceipt{Request: r.ID, State: r.State, Places: len(r.Steps)}, err
}

func (c crowdsecBanner) Unban(ctx context.Context, u platform.User, o BanOrder) (BanReceipt, error) {
	r, err := c.svc.RemoveDecision(ctx, u, "", c.input(o))
	return BanReceipt{Request: r.ID, State: r.State, Places: len(r.Steps)}, err
}

func (c crowdsecBanner) State(ctx context.Context, id string) string {
	var s string
	_ = c.db.QueryRow(ctx, `SELECT state FROM crowdsec_requests WHERE id::text=$1`, id).Scan(&s)
	return s
}

// Fail2banBanner bans through fail2ban.BanService. Fail2ban takes no
// duration: a ban lasts the jail's ban time, and active response lifts it
// when its own duration ends.
func Fail2banBanner(svc fail2ban.BanService, db *pgxpool.Pool) Banner {
	return fail2banBanner{svc, db}
}

type fail2banBanner struct {
	svc fail2ban.BanService
	db  *pgxpool.Pool
}

func (fail2banBanner) Name() string { return "fail2ban" }

func (f fail2banBanner) Ban(ctx context.Context, u platform.User, o BanOrder) (BanReceipt, error) {
	if o.Jail == "" {
		return BanReceipt{}, errors.New("Choose the Fail2ban jail")
	}
	r, err := f.svc.AddBan(ctx, u, "", fail2ban.ActionInput{Address: o.Address, Jail: o.Jail, Servers: nonNil(o.Servers)})
	return BanReceipt{Request: r.ID, State: r.State, Places: len(r.Steps)}, err
}

func (f fail2banBanner) Unban(ctx context.Context, u platform.User, o BanOrder) (BanReceipt, error) {
	r, err := f.svc.RemoveBan(ctx, u, "", fail2ban.ActionInput{Address: o.Address, Jail: o.Jail, Servers: nonNil(o.Servers)})
	return BanReceipt{Request: r.ID, State: r.State, Places: len(r.Steps)}, err
}

func (f fail2banBanner) State(ctx context.Context, id string) string {
	var s string
	_ = f.db.QueryRow(ctx, `SELECT state FROM fail2ban_requests WHERE id::text=$1`, id).Scan(&s)
	return s
}
