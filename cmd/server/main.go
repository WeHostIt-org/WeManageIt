package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"wemanageit/internal/demo"
	"wemanageit/internal/edition"
	"wemanageit/internal/keyring"
	"wemanageit/internal/modules/certificates"
	"wemanageit/internal/modules/flows"
	"wemanageit/internal/modules/kubernetes"
	"wemanageit/internal/modules/replicas"
	"wemanageit/internal/pgmaint"
	"wemanageit/internal/platform"
	"wemanageit/internal/sandbox"
	"wemanageit/internal/selfupgrade"
	"wemanageit/internal/server"
	"wemanageit/internal/tracing"
	"wemanageit/internal/version"
)

// protectFromSandboxes keeps Core's own files out of every script
// sandbox's extra paths (audit 2026-11 C-1).
func protectFromSandboxes() {
	list := []string{get("DATA_DIR", "data"), os.Getenv("MASTER_KEY_FILE"), os.Getenv("WEB_DIR"), os.Getenv("AGENT_DIR"),
		os.Getenv("WMI_ENV_FILE"), platform.EnvFileArg(os.Args[1:])}
	if h := os.Getenv("DATABASE_HOST"); strings.HasPrefix(h, "/") {
		list = append(list, h)
	}
	for _, k := range []string{"DATABASE_PASSWORD_FILE", "VALKEY_PASSWORD_FILE", "VALKEY_TLS_CA_FILE", "VALKEY_CACHE_PASSWORD_FILE", "VALKEY_CACHE_TLS_CA_FILE", "TLS_CERT_FILE", "TLS_KEY_FILE"} {
		if f := os.Getenv(k); f != "" {
			list = append(list, f)
		}
	}
	if exe, err := os.Executable(); err == nil {
		list = append(list, exe)
	}
	sandbox.Protect(list...)
}

// fatal logs an error and stops Core, as log.Fatal did.
func fatal(msg string, args ...any) {
	slog.Error(msg, args...)
	os.Exit(1)
}

func get(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func main() {
	// A Flow's Git node runs this binary as git's ssh program.
	if flows.GitSSHProgram() {
		return
	}
	// Helm runs this binary as its post-renderer, to install exactly the
	// manifest Core checked.
	if len(os.Args) > 1 && os.Args[1] == kubernetes.PostRenderCommand {
		os.Exit(kubernetes.PostRender(os.Args[2:], os.Stdin, os.Stdout))
	}
	// The in-app upgrade's helper container runs this binary from the new image.
	if len(os.Args) > 1 && os.Args[1] == selfupgrade.Command {
		os.Exit(selfupgrade.MainCore(os.Args[2:]))
	}
	// Native installations keep their settings in a KEY=VALUE file
	// (--env-file or WMI_ENV_FILE); see docs/NATIVE.md.
	if file := platform.EnvFileArg(os.Args[1:]); file != "" {
		if _, err := platform.LoadEnvFile(file); err != nil {
			fatal("Reading the settings file failed", "error", err)
		}
	}
	if len(os.Args) > 1 && os.Args[1] == checkUpgradeCommand {
		if err := checkUpgrade(); err != nil {
			fmt.Fprintln(os.Stderr, "check-upgrade:", err)
			os.Exit(1)
		}
		return
	}
	// Signals stop Core, and so does the Windows service manager when it
	// runs Core as a service.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	defer asService(quit)()
	// Core's log: WMI_LOG_LEVEL and WMI_LOG_FORMAT (docs/LOGS.md).
	logOptions, err := platform.LogOptionsFromEnv()
	if err != nil {
		fatal("Invalid log settings", "error", err)
	}
	platform.SetupLogging(logOptions, os.Stderr)
	// A native installation keeps the web app beside the binary.
	if os.Getenv("WEB_DIR") == "" {
		if exe, err := os.Executable(); err == nil {
			if dir := filepath.Join(filepath.Dir(exe), "web"); fileExists(filepath.Join(dir, "index.html")) {
				os.Setenv("WEB_DIR", dir)
			}
		}
	}
	// The read-only demo is a Core of its own kind (docs/DEMO.md).
	if on, err := demo.Enabled(); err != nil {
		fatal("Invalid demo settings", "error", err)
	} else if on {
		os.Exit(runDemo(quit))
	}
	// Outbound HTTP through Go's default transport is traced while
	// OpenTelemetry export is on (Settings â†’ OpenTelemetry).
	tracing.Install()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	databaseURL, err := platform.DatabaseURL()
	if err != nil {
		fatal("Invalid database settings", "error", err)
	}
	db, err := platform.OpenDatabase(ctx, databaseURL)
	cancel()
	if err != nil {
		fatal("Database startup failed", "error", err)
	}
	defer db.Close()
	if err = refuseDemoData(context.Background(), db); err != nil {
		fatal("This database cannot be used", "error", err)
	}
	// Valkey keeps each Server's last known state and Core's shared state
	// (docs/CACHE.md). Core requires it: it does not start without it.
	valkeyOpts, err := valkeyOptions()
	if err != nil {
		fatal("Valkey is not configured", "error", err)
	}
	if err = connectValkey(valkeyOpts, 30*time.Second); err != nil {
		fatal("Valkey is unreachable", "error", err)
	}
	// An optional separate Valkey for the performance layer's cache
	// (docs/PERFORMANCE.md). One that does not answer at start only logs:
	// the cache falls back to reading live.
	valkeyCache, err := valkeyCacheOptions()
	if err != nil {
		fatal("The cache Valkey is not configured correctly", "error", err)
	}
	if valkeyCache != nil {
		if err = connectValkey(*valkeyCache, 10*time.Second); err != nil {
			slog.Warn("The cache Valkey does not answer; pages read live until it does", "error", err)
		}
	}
	// No sandboxed script may see Core's data directory (the master key
	// and database snapshots), its secrets, database socket or programs.
	protectFromSandboxes()
	key, err := platform.MasterKey(get("DATA_DIR", "data"))
	if err != nil {
		fatal("Reading the master key failed", "error", err)
	}
	vault, err := platform.NewVault(key)
	if err != nil {
		fatal("Opening the vault failed", "error", err)
	}
	// The database says which key its secrets need now, if the master key
	// was replaced (docs/MASTER-KEY.md).
	keyCtx, cancelKey := context.WithTimeout(context.Background(), time.Minute)
	keys, err := keyring.New(keyCtx, db, vault, keyring.Files{Dir: get("DATA_DIR", "data"), External: os.Getenv("MASTER_KEY_FILE")})
	cancelKey()
	if err != nil {
		fatal("Opening the master key failed", "error", err)
	}
	b := make([]byte, 24)
	if _, err = rand.Read(b); err != nil {
		fatal("Generating the setup token failed", "error", err)
	}
	token := hex.EncodeToString(b)
	if strings.ToLower(get("WMI_HA", "off")) == "on" {
		// Every Core sharing the database prints the same token, whichever
		// one ends up answering the setup request.
		token = hex.EncodeToString(vault.Derive("setup-token"))[:48]
	}
	var count int
	if err = db.QueryRow(context.Background(), "SELECT count(*) FROM users").Scan(&count); err != nil {
		fatal("Counting users failed", "error", err)
	}
	if count == 0 {
		// The first administrator needs it whatever the log level. It stays in
		// the message (an attribute named like a token would be redacted).
		msg := "First-run setup token (required only once): " + token
		if slog.Default().Enabled(context.Background(), slog.LevelWarn) {
			slog.Warn(msg)
		} else {
			fmt.Fprintln(os.Stderr, msg)
		}
	}
	// Core serves HTTPS unless TLS=off, which is meant for running behind
	// an HTTPS reverse proxy; see docs/TLS.md.
	tlsMode := strings.ToLower(get("TLS", "on"))
	if tlsMode != "on" && tlsMode != "off" && tlsMode != "auto" {
		fatal("TLS must be on or off", "tls", tlsMode)
	}
	tlsOn := tlsMode != "off" || os.Getenv("TLS_CERT_FILE") != ""
	// WMI_HA=on lets several Cores share the database; see docs/HIGH-AVAILABILITY.md.
	ha := strings.ToLower(get("WMI_HA", "off")) == "on"
	listen := get("LISTEN_ADDR", "127.0.0.1:8080")
	local := ""
	var certOptions certificates.Options
	if tlsOn {
		var names []string
		if raw := os.Getenv("TLS_HOSTNAMES"); raw != "" {
			if names, err = certificates.Hostnames(strings.Split(raw, ",")); err != nil {
				fatal("Invalid TLS_HOSTNAMES", "error", err)
			}
		}
		var acmeDomains []string
		if raw := os.Getenv("TLS_ACME_DOMAINS"); raw != "" {
			for _, d := range strings.Split(raw, ",") {
				if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
					if !certificates.PublicName(d) {
						fatal("TLS_ACME_DOMAINS has a name that is not a public DNS name", "domain", d)
					}
					acmeDomains = append(acmeDomains, d)
				}
			}
		}
		certOptions = certificates.Options{Enabled: true, CertFile: os.Getenv("TLS_CERT_FILE"), KeyFile: os.Getenv("TLS_KEY_FILE"), Hostnames: names,
			ACMEDomains: acmeDomains, ACMEEmail: os.Getenv("TLS_ACME_EMAIL"), ACMEDirectory: os.Getenv("TLS_ACME_DIRECTORY")}
		// Health checks and Actions on this machine use a plain HTTP
		// listener that only accepts loopback connections.
		local = get("LOCAL_ADDR", "127.0.0.1:8081")
		if h, _, err := net.SplitHostPort(local); err != nil || !net.ParseIP(h).IsLoopback() {
			fatal("LOCAL_ADDR must be a loopback address and port, such as 127.0.0.1:8081", "local_addr", local)
		}
	}
	// Core moves its bundled database to the pgvector image and rebuilds
	// text indexes when text is ordered differently, before anything
	// writes; meanwhile it serves only a progress page (internal/pgmaint).
	if err := maintainDatabase(db, vault, tlsOn, certOptions, listen, local, ha); err != nil {
		fatal("Database maintenance failed", "error", err)
	}
	// Behind an HTTPS reverse proxy, cookies need SECURE_COOKIES=true;
	// without it they lack Secure and the __Host- prefix (audit 2026-11
	// L-22). Core cannot tell a proxy from plain HTTP, so it says so.
	if !tlsOn && os.Getenv("SECURE_COOKIES") == "" {
		slog.Warn("TLS=off and SECURE_COOKIES is not set, so session cookies are sent without Secure. " +
			"Behind an HTTPS reverse proxy set SECURE_COOKIES=true; set SECURE_COOKIES=false to silence this on plain HTTP.")
	}
	// WMI_EDITION chooses which modules serve routes and run work (full
	// unless the image says otherwise); WMI_MODULES adds modules to a
	// standalone edition. See docs/EDITIONS.md.
	ed, err := edition.FromEnv()
	if err != nil {
		fatal("Invalid WMI_EDITION", "error", err)
	}
	if !ed.IsFull() {
		slog.Info("Edition", "edition", ed.ID, "product", ed.Product)
	}
	app, err := server.NewWithOptions(db, vault, token, get("WEB_DIR", "web/dist"), get("SECURE_COOKIES", map[bool]string{true: "true", false: "false"}[tlsOn]) == "true", server.Options{HighAvailability: ha, Edition: ed, Valkey: &valkeyOpts, ValkeyCache: valkeyCache, StartLeaderLater: true, Keyring: keys})
	if err != nil {
		fatal("Core startup failed", "error", err)
	}
	// The official plugin catalog; overridden to test a catalog or until
	// this build carries the official key.
	app.Plugins.OfficialURL = get("WMI_OFFICIAL_CATALOG_URL", app.Plugins.OfficialURL)
	app.Plugins.OfficialKey = get("WMI_OFFICIAL_CATALOG_KEY", app.Plugins.OfficialKey)
	if tlsOn {
		app.Certificates.Options = certOptions
		app.Certificates.HSTS = strings.ToLower(os.Getenv("TLS_HSTS"))
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err = app.Certificates.Start(ctx)
		cancel()
		if err != nil {
			fatal("TLS startup failed", "error", err)
		}
		app.Certificates.Serving = true
	}
	// Actions call back into this server on its own listening address.
	host, port, _ := net.SplitHostPort(listen)
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	base := "http://" + net.JoinHostPort(host, port)
	if local != "" {
		base = "http://" + local
	}
	app.Actions.APIBase = get("ACTIONS_API_URL", base)
	if err := server.CheckCallback(app.Actions.APIBase, listen, local, tlsOn); err != nil {
		fatal("Invalid ACTIONS_API_URL", "error", err)
	}
	app.Actions.Deno = get("DENO_BIN", "deno")
	if dir, err := filepath.Abs(filepath.Join(get("DATA_DIR", "data"), "deno")); err == nil {
		app.Actions.DenoDir = dir
	}
	if ha {
		if app.Replicas.URL, err = replicas.AdvertiseURL(os.Getenv("WMI_ADVERTISE_URL"), listen, tlsOn); err != nil {
			fatal("Invalid WMI_ADVERTISE_URL", "error", err)
		}
	}
	workerCtx, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	// Core's log lines also go to the service logs, for the UI.
	platform.SetupLogging(logOptions, os.Stderr, app.ServiceLogs.Handler("core"))
	logsDone := make(chan struct{})
	go func() { defer close(logsDone); app.ServiceLogs.Run(workerCtx) }()
	if app.Has("observability") {
		go app.Observability.Run(workerCtx)
		// Appliances' log lines become security events on the Core that
		// received them.
		if app.Has("firewall") {
			go app.Firewall.RunLogInputs(workerCtx)
		}
	}
	// Traces and logs go out in batches; settings changed on another Core
	// apply within 30 seconds.
	exportDone, otelDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(exportDone); app.OpenTelemetry.Tracer.Run(workerCtx) }()
	go func() { defer close(otelDone); app.OpenTelemetry.Run(workerCtx) }()
	replicasDone := make(chan struct{})
	go func() { defer close(replicasDone); app.Replicas.Run(workerCtx) }()
	go app.Keyring.Run(workerCtx)
	if app.Has("secrets") {
		go app.Secrets.KeepKnown(workerCtx)
	}
	// Every Core, active or standby, connects to the Valkey in its
	// configuration. Jobs, live updates and sign-in limits share state
	// through it, so it runs in every edition, with or without the add-on
	// catalog.
	valkeyDone := make(chan struct{})
	go func() { defer close(valkeyDone); app.Addons.RunValkey(workerCtx) }()
	// Every Core refreshes the Servers' state its pages look at.
	go app.State.Run(workerCtx)
	// Every Core writes what the performance layer batched, and once more
	// as it stops (docs/PERFORMANCE.md).
	perfDone := make(chan struct{})
	go func() { defer close(perfDone); app.Performance.Run(workerCtx) }()
	// Agent trust anchors added on another Core load within a minute.
	if app.Has("agents") {
		go app.Agents.RunAnchors(workerCtx)
	}
	// File Sharing's protocol listeners (SFTP and SCP) run on every Core:
	// a standby forwards connections to the active Core.
	if app.Has("fileshare") {
		go app.FileShare.RunListeners(workerCtx)
	}
	// A starved connection pool is logged before Core stops answering.
	go platform.WatchPool(workerCtx, db)
	// Event triggers; WMI_SMTP_ADDR (such as :2525) receives their email.
	app.Triggers.SMTPAddr, app.Triggers.SMTPDomain = os.Getenv("WMI_SMTP_ADDR"), os.Getenv("WMI_SMTP_DOMAIN")
	newServer := func(addr string, h http.Handler) *http.Server {
		return &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 4 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
	}
	srv := newServer(listen, app)
	// extra are the loopback and redirect listeners that run beside HTTPS.
	var extra []*http.Server
	if tlsOn {
		// One port serves HTTPS and answers plain HTTP with a redirect, so
		// http:// links keep working; see server.Sniff.
		observe := func(p server.Plain) { app.Certificates.Observe(string(p)) }
		srv.Handler = server.Transport(server.PlainHTTP(app, app.Certificates.ACMEHTTP, observe), app.Certificates.HSTSFor)
		srv.TLSConfig = app.Certificates.TLSConfig()
		extra = append(extra, newServer(local, server.LoopbackOnly(app)))
		if addr := os.Getenv("HTTP_REDIRECT_ADDR"); addr != "" {
			extra = append(extra, newServer(addr, app.Certificates.ACMEHTTP(server.RedirectHTTPS(port))))
		}
	} else {
		srv.Handler = server.ObservePlain(app, func(p server.Plain) { app.Certificates.Observe(string(p)) })
		// HTTP/2 without TLS as well, for OTLP over gRPC from senders and
		// reverse proxies that speak it to Core.
		srv.Protocols = new(http.Protocols)
		srv.Protocols.SetHTTP1(true)
		srv.Protocols.SetUnencryptedHTTP2(true)
	}
	for _, s := range extra {
		go func() {
			slog.Info("Also listening (plain HTTP)", "addr", s.Addr)
			if err := s.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				slog.Error("HTTP listener stopped", "addr", s.Addr, "error", err)
			}
		}()
	}
	stop := func() {
		select {
		case quit <- syscall.SIGTERM:
		default:
		}
	}
	// exit is Core's exit status: 1 after the active Core lost its lock,
	// so the service manager starts it again, as a standby.
	exit := 0
	// A PostgreSQL that starts ordering text differently under a running
	// Core (another image put under it) restarts Core, which rebuilds the
	// text indexes before it writes more.
	go pgmaint.Watch(workerCtx, db, 10*time.Second, func() { exit = 1; stop() })
	var leaderDone chan struct{}
	if ha {
		// Cores sharing the database elect one active Core; the others
		// wait as standbys, forwarding requests to it (docs/HIGH-AVAILABILITY.md).
		slog.Info("High availability: waiting to become the active Core or serving as a standby", "url", app.Replicas.URL)
		leaderDone = make(chan struct{})
		standbyCtx, stopStandby := context.WithCancel(workerCtx)
		if tlsOn {
			go app.Certificates.RunStandby(standbyCtx, 15*time.Second)
		}
		go func() {
			defer close(leaderDone)
			platform.Lead(workerCtx, db, 3*time.Second, app.Replicas.SetRole, func(ctx context.Context) {
				stopStandby()
				app.Audit.TakeOver(time.Now())
				app.Replicas.Beat(ctx)
				if err := app.StartLeader(ctx); err != nil {
					slog.ErrorContext(ctx, "The active Core could not start", "error", err)
				} else {
					leaderWork(ctx, app, tlsOn, stop)
				}
				if workerCtx.Err() == nil {
					// Lost the lock: a fresh process starts as a standby,
					// with nothing left over from this one.
					exit = 1
					stop()
				}
			})
		}()
	} else {
		// The single Core is the active one; its background work starts now,
		// once everything above has configured the App.
		if err := app.StartLeader(workerCtx); err != nil {
			fatal("Core startup failed", "error", err)
		}
		leaderDone = make(chan struct{})
		go func() { defer close(leaderDone); leaderWork(workerCtx, app, tlsOn, stop) }()
	}
	go func() {
		<-quit
		stopWorker()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for _, s := range extra {
			_ = s.Shutdown(ctx)
		}
		_ = srv.Shutdown(ctx)
		app.SampleData.Shut(ctx)
	}()
	if tlsOn {
		var l net.Listener
		if l, err = net.Listen("tcp", srv.Addr); err == nil {
			slog.Info("WeManageIt listening (HTTPS; plain HTTP is redirected)", "version", version.Version, "addr", srv.Addr)
			err = srv.Serve(server.Sniff(l, srv.TLSConfig))
		}
	} else {
		slog.Info("WeManageIt listening (plain HTTP: TLS=off)", "version", version.Version, "addr", srv.Addr)
		err = srv.ListenAndServe()
	}
	if err != nil && err != http.ErrServerClosed {
		slog.Error("HTTP server stopped", "error", err)
	}
	stopWorker()
	<-leaderDone
	<-replicasDone
	<-valkeyDone
	<-perfDone
	<-logsDone
	<-otelDone
	<-exportDone
	if exit != 0 {
		db.Close()
		os.Exit(exit)
	}
}

// leaderWork runs the background work only the active Core runs, until
// ctx ends and all of it has stopped. stop shuts Core down.
func leaderWork(ctx context.Context, app *server.App, tlsOn bool, stop func()) {
	var wg sync.WaitGroup
	run := func(f func(ctx context.Context)) {
		wg.Add(1)
		go func() { defer wg.Done(); f(ctx) }()
	}
	// The loops (and their order) are listed in server.LeaderLoops, which
	// leaves out those of modules the edition does not serve.
	for _, l := range app.LeaderLoops(tlsOn, stop) {
		switch l.Mode {
		case server.Inline:
			l.Run(ctx)
		case server.Detached:
			go l.Run(ctx)
		default:
			run(l.Run)
		}
	}
	<-ctx.Done()
	if app.Has("terminals") {
		app.Terminals.Shutdown()
	}
	wg.Wait()
	if app.Has("fleets") {
		app.Fleets.Wait()
	}
	if app.Has("kubernetes") {
		app.Kubernetes.Wait()
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
