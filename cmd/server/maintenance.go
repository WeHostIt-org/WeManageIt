package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/certificates"
	"wemanageit/internal/pgmaint"
	"wemanageit/internal/platform"
	"wemanageit/internal/server"
	"wemanageit/internal/version"
)

// failedFor is how long the progress page says why Core cannot start
// before Core exits, so its restart policy tries again.
const failedFor = time.Minute

// maintainDatabase runs pgmaint before Core starts: when there is work, it
// serves the progress page on Core's own listeners until it is done.
func maintainDatabase(db *pgxpool.Pool, vault *platform.Vault, tlsOn bool, certOptions certificates.Options, listen, local string, ha bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	run, err := pgmaint.Plan(ctx, db, pgmaint.Options{
		Version:   version.Version,
		BackupDir: filepath.Join(get("DATA_DIR", "data"), "backups"),
		Socket:    get("DOCKER_SOCKET", "/var/run/docker.sock"),
		HA:        ha,
	})
	cancel()
	if err != nil || run == nil {
		return err
	}
	handler := server.Maintenance(run.State(), get("WEB_DIR", "web/dist"))
	stop, err := serveMaintenance(db, vault, handler, tlsOn, certOptions, listen, local)
	if err != nil {
		return err
	}
	defer stop()
	if err = run.Do(context.Background()); err != nil {
		time.Sleep(failedFor)
		return err
	}
	return nil
}

// serveMaintenance serves h on Core's listeners: HTTPS with Core's
// certificate (plain HTTP redirected) and the loopback listener, or plain
// HTTP with TLS=off. stop closes them.
func serveMaintenance(db *pgxpool.Pool, vault *platform.Vault, h http.Handler, tlsOn bool, certOptions certificates.Options, listen, local string) (stop func(), err error) {
	newServer := func(addr string, h http.Handler) *http.Server {
		return &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: time.Minute, IdleTimeout: 60 * time.Second}
	}
	var servers []*http.Server
	var listeners []net.Listener
	srv := newServer(listen, h)
	l, err := net.Listen("tcp", listen)
	if err != nil {
		return nil, err
	}
	if tlsOn {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		certs, err := certificates.New(ctx, db, vault, certOptions)
		if err == nil {
			certs.HSTS = strings.ToLower(os.Getenv("TLS_HSTS"))
			err = certs.Start(ctx)
		}
		if err != nil {
			l.Close()
			return nil, err
		}
		srv.Handler = server.Transport(server.PlainHTTP(h, certs.ACMEHTTP, func(server.Plain) {}), certs.HSTSFor)
		srv.TLSConfig = certs.TLSConfig()
		l = server.Sniff(l, srv.TLSConfig)
		if lo, err := net.Listen("tcp", local); err == nil {
			servers, listeners = append(servers, newServer(local, server.LoopbackOnly(h))), append(listeners, lo)
		} else {
			slog.Error("Database maintenance: the loopback listener could not start", "addr", local, "error", err)
		}
	}
	servers, listeners = append(servers, srv), append(listeners, l)
	for i, s := range servers {
		go func() {
			if err := s.Serve(listeners[i]); err != nil && err != http.ErrServerClosed {
				slog.Error("Database maintenance: listener stopped", "addr", s.Addr, "error", err)
			}
		}()
	}
	slog.Info("WeManageIt is updating its database; the progress page is on its listening address", "version", version.Version, "addr", listen)
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, s := range servers {
			_ = s.Shutdown(ctx)
		}
	}, nil
}
