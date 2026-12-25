package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/api"
	"wemanageit/internal/platform"
	"wemanageit/internal/server"
)

// visitorAccount is who every visitor acts as. It is an administrator so
// each page shows, which is safe because Gate refuses every change and the
// database is read-only. Its password hash matches no password.
var visitorAccount = platform.User{ID: demoID("user", "visitor"), Username: "demo", Role: "admin"}

// Demo is a running demo.
type Demo struct {
	Config  Config
	Started time.Time
	app     *server.App
	db      *pgxpool.Pool
	Handler http.Handler
}

// Start fills app's database with the sample data, makes it read-only and
// returns the demo, whose Handler is the only thing to serve. app must be
// built on a database Prepare emptied, with StartLeaderLater, and its
// leader work must never be started.
func Start(ctx context.Context, app *server.App, db *pgxpool.Pool, vault *platform.Vault, webDir string, c Config) (*Demo, error) {
	d := &Demo{Config: c, Started: time.Now(), app: app, db: db}
	if ok, err := Holds(ctx, db); err != nil || !ok {
		if err == nil {
			err = ErrNotDemo
		}
		return nil, err
	}
	app.Agents.Simulate = Simulate
	app.Auth.Demo = c.StatusAt(d.Started)
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'!',$3)`, visitorAccount.ID, visitorAccount.Username, visitorAccount.Role); err != nil {
		return nil, fmt.Errorf("the demo's account: %w", err)
	}
	app.Auth.Visitor = func(*http.Request) (platform.User, bool) { return visitorAccount, true }
	s := &seeder{ctx: ctx, app: app, db: db, vault: vault, now: d.Started.UTC().Truncate(time.Second)}
	if err := s.run(); err != nil {
		return nil, fmt.Errorf("the sample data: %w", err)
	}
	pages, err := Pages(webDir)
	if err != nil {
		return nil, fmt.Errorf("the web app's files: %w", err)
	}
	platform.SetDatabaseReadOnly(true)
	d.Handler = &Gate{Next: app.Handler, Operations: api.AuthOperations(), Pages: pages, Rate: c.Rate}
	return d, nil
}

// Run keeps the sample data current until ctx ends: the servers stay
// online and their usage history grows. When the reset time comes it calls
// reset and returns; the service manager starts the demo again, which makes
// the data afresh. Nothing a visitor sends reaches it.
func (d *Demo) Run(ctx context.Context, reset func()) {
	ctx = platform.AllowWrites(ctx)
	beat := time.NewTicker(20 * time.Second)
	defer beat.Stop()
	var end <-chan time.Time
	if d.Config.Reset > 0 {
		t := time.NewTimer(time.Until(d.Started.Add(d.Config.Reset)))
		defer t.Stop()
		end = t.C
	}
	for {
		d.keep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-end:
			slog.Info("The demo starts again with fresh sample data")
			reset()
			return
		case <-beat.C:
		}
	}
}

// keep refreshes what goes stale within a minute.
func (d *Demo) keep(ctx context.Context) {
	if _, err := d.db.Exec(ctx, `UPDATE agents SET last_seen=now()`); err != nil {
		slog.WarnContext(ctx, "The demo could not refresh its servers", "error", err)
	}
	if err := d.app.Monitoring.Collect(ctx); err != nil {
		slog.WarnContext(ctx, "The demo could not take a usage sample", "error", err)
	}
	s := &seeder{ctx: ctx, db: d.db, now: time.Now().UTC().Truncate(time.Second)}
	if err := s.beatsNow(); err != nil {
		slog.WarnContext(ctx, "The demo could not add monitor results", "error", err)
	}
}

// recorder keeps the answer to a request made in this process.
type recorder struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header { return r.header }
func (r *recorder) WriteHeader(code int) {
	if r.code == 0 {
		r.code = code
	}
}
func (r *recorder) Write(b []byte) (int, error) { r.WriteHeader(200); return r.body.Write(b) }

// call makes one API request as the demo's account.
func call(ctx context.Context, h http.Handler, method, path string, in any) (json.RawMessage, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://demo.invalid"+path, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.RemoteAddr = "127.0.0.1:1"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WMI-Request", "1")
	rec := &recorder{header: http.Header{}}
	h.ServeHTTP(rec, req)
	if rec.code == 0 {
		rec.code = 200
	}
	if rec.code >= 300 {
		return nil, fmt.Errorf("%s %s: %d %.300s", method, path, rec.code, rec.body.String())
	}
	return rec.body.Bytes(), nil
}
