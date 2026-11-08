package flows

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
)

// The Postgres Trigger starts a run for each NOTIFY on its channels,
// through LISTEN on a postgresql Connection Resource, the Database node's
// resource type.

func init() { registerNode(postgresTrigger{}) }

// pgChannel is a channel name the trigger accepts: a PostgreSQL
// identifier, which LISTEN takes quoted.
var pgChannel = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$.\-]{0,62}$`)

const (
	// pgIdle is how long the trigger waits for a notification before it
	// checks that the connection is alive.
	pgIdle = 45 * time.Second
	// pgMaxChannels bounds the channels of one trigger.
	pgMaxChannels = 50
)

type postgresTrigger struct{}

func (postgresTrigger) Spec() NodeSpec {
	return NodeSpec{Type: "trigger.postgres", Version: 1, Title: "Postgres Trigger", Group: "trigger", Trigger: true, Mode: "once", Icon: "database", Docs: "flow-nodes/postgres-trigger.md",
		Description: "Starts a run for each NOTIFY on PostgreSQL channels, through LISTEN on a PostgreSQL Connection Resource.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "Database", Types: []string{"postgresql"}, Required: true}},
		Parameters: []ParamSpec{
			{Name: "channels", Label: "Channels", Type: "fieldList", Required: true, Description: "The channels to LISTEN on, as NOTIFY names them."},
			{Name: "parseJSON", Label: "Parse JSON", Type: "boolean", Default: true, Description: "Read payloads that hold JSON, such as row_to_json(NEW), as JSON."},
		}}
}

func (postgresTrigger) Ports(*Node) ([]string, []string) { return nil, mainHandle }

func (postgresTrigger) Check(n *Node, problem func(string, ...any)) {
	if credentialRef(n, "credential") == "" {
		problem("choose the database")
	}
	channels := splitList(n.Parameters["channels"])
	if len(channels) == 0 {
		problem("name a channel")
	}
	if len(channels) > pgMaxChannels {
		problem("listen on at most %d channels", pgMaxChannels)
	}
	for _, ch := range channels {
		if !strings.Contains(ch, "{{") && !pgChannel.MatchString(ch) {
			problem("channel %q: use letters, digits, _, $, . and -, starting with a letter or _, up to 63 characters", ch)
		}
	}
}

func (postgresTrigger) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	return listenerTrigger(c), nil
}

func (postgresTrigger) listen(ctx context.Context, l *listenCall) error {
	p, err := l.Params()
	if err != nil {
		return err
	}
	channels := splitList(p["channels"])
	if len(channels) == 0 {
		return errors.New("name a channel")
	}
	if len(channels) > pgMaxChannels {
		return fmt.Errorf("listen on at most %d channels", pgMaxChannels)
	}
	for _, ch := range channels {
		if !pgChannel.MatchString(ch) {
			return fmt.Errorf("channel %q is not a name the trigger accepts", ch)
		}
	}
	res, use, err := l.Resource(ctx, "credential", "postgresql")
	if err != nil {
		return err
	}
	dsn, token, err := l.r.m.Resources.Connect(ctx, use, res)
	if err != nil {
		return err
	}
	l.r.addSecret(dsn, token)
	secrets := append(resourceSecrets(res.Values), dsn, token)
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return scrubSecrets(fmt.Errorf("resource %s: %w", res.Name, err), secrets...)
	}
	host, _ := res.Values["host"].(string)
	dialer := l.r.egressDialer(ctx, strings.TrimSpace(host), res.AdminSaved, 30*time.Second)
	cfg.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, addr)
	}
	cfg.ConnectTimeout = 30 * time.Second
	// A wait that times out leaves the connection as it is, rather than
	// sending the server a cancel request.
	cfg.BuildContextWatcherHandler = func(c *pgconn.PgConn) ctxwatch.Handler {
		return &pgconn.DeadlineContextWatcherHandler{Conn: c.Conn()}
	}
	cfg.RuntimeParams["application_name"] = "WeManageIt Flows"
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return scrubSecrets(fmt.Errorf("could not connect to %s: %w", res.Name, err), secrets...)
	}
	defer conn.Close(context.WithoutCancel(ctx))
	for _, ch := range channels {
		if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{ch}.Sanitize()); err != nil {
			return scrubSecrets(fmt.Errorf("LISTEN %s: %w", ch, err), secrets...)
		}
	}
	l.connected()
	parse := p["parseJSON"] != false
	for {
		wctx, cancel := context.WithTimeout(ctx, pgIdle)
		n, err := conn.WaitForNotification(wctx)
		cancel()
		switch {
		case ctx.Err() != nil:
			return nil
		case err != nil && errors.Is(err, context.DeadlineExceeded) || pgconn.Timeout(err):
			// Idle: check that the server is still there.
			pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			err = conn.Ping(pctx)
			cancel()
			if err != nil && ctx.Err() == nil {
				return scrubSecrets(fmt.Errorf("the connection to %s was lost: %w", res.Name, err), secrets...)
			}
			continue
		case err != nil:
			return scrubSecrets(fmt.Errorf("the connection to %s was lost: %w", res.Name, err), secrets...)
		}
		item := map[string]any{"channel": n.Channel, "payload": decodePayload([]byte(n.Payload), parse), "pid": n.PID}
		if err := l.emit(ctx, item); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
}
