package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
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
	for _, k := range []string{"DATABASE_PASSWORD_FILE", "TLS_CERT_FILE", "TLS_KEY_FILE"} {
		if f := os.Getenv(k); f != "" {
			list = append(list, f)
		}
	}
	if exe, err := os.Executable(); err == nil {
		list = append(list, exe)
	}
	sandbox.Protect(list...)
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
		os.Exit(selfupgrade.Main(os.Args[2:]))
	}
	// Native installations keep their settings in a KEY=VALUE file
	// (--env-file or WMI_ENV_FILE); see docs/NATIVE.md.
	if file := platform.EnvFileArg(os.Args[1:]); file != "" {
		if _, err := platform.LoadEnvFile(file); err != nil {
			log.Fatal(err)
		}
	}
	// Signals stop Core, and so does the Windows service manager when it
	// runs Core as a service.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	defer asService(quit)()
	// Core's log: WMI_LOG_LEVEL and WMI_LOG_FORMAT (docs/LOGS.md).
	logOptions, err := platform.LogOptionsFromEnv()
	if err != nil {
		log.Fatal(err)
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
	// Outbound HTTP through Go's default transport is traced while
	// OpenTelemetry export is on (Settings → OpenTelemetry).
	tracing.Install()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	databaseURL, err := platform.DatabaseURL()
	if err != nil {
		log.Fatal(err)
	}
	db, err := platform.OpenDatabase(ctx, databaseURL)
	cancel()
	if err != nil {
		log.Fatal("Database startup failed: ", err)
	}
	defer db.Close()
	// No sandboxed script may see Core's data directory (the master key
	// and database snapshots), its secrets, database socket or programs.
	protectFromSandboxes()
	key, err := platform.MasterKey(get("DATA_DIR", "data"))
	if err != nil {
		log.Fatal(err)
	}
	vault, err := platform.NewVault(key)
	if err != nil {
		log.Fatal(err)
	}
	b := make([]byte, 24)
	if _, err = rand.Read(b); err != nil {
		log.Fatal(err)
	}
	token := hex.EncodeToString(b)
	if strings.ToLower(get("WMI_HA", "off")) == "on" {
		// Every Core sharing the database prints the same token, whichever
		// one ends up answering the setup request.
		token = hex.EncodeToString(vault.Derive("setup-token"))[:48]
	}
	var count int
	if err = db.QueryRow(context.Background(), "SELECT count(*) FROM users").Scan(&count); err != nil {
		log.Fatal(err)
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
		log.Fatal("TLS must be on or off")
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
				log.Fatal("TLS_HOSTNAMES: ", err)
			}
		}
		var acmeDomains []string
		if raw := os.Getenv("TLS_ACME_DOMAINS"); raw != "" {
			for _, d := range strings.Split(raw, ",") {
				if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
					if !certificates.PublicName(d) {
						log.Fatal("TLS_ACME_DOMAINS: ", d, " is not a public DNS name")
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
			log.Fatal("LOCAL_ADDR must be a loopback address and port, such as 127.0.0.1:8081")
		}
	}
	// Core moves its bundled database to the pgvector image and rebuilds
	// text indexes when text is ordered differently, before anything
	// writes; meanwhile it serves only a progress page (internal/pgmaint).
	if err := maintainDatabase(db, vault, tlsOn, certOptions, listen, local, ha); err != nil {
		log.Fatal("Database maintenance failed: ", err)
	}
	// Behind an HTTPS reverse proxy, cookies need SECURE_COOKIES=true;
	// without it they lack Secure and the __Host- prefix (audit 2026-11
	// L-22). Core cannot tell a proxy from plain HTTP, so it says so.
	if !tlsOn && os.Getenv("SECURE_COOKIES") == "" {
		slog.Warn("TLS=off and SECURE_COOKIES is not set, so session cookies are sent without Secure. " +
			"Behind an HTTPS reverse proxy set SECURE_COOKIES=true; set SECURE_COOKIES=false to silence this on plain HTTP.")
	}
	app, err := server.NewWithOptions(db, vault, token, get("WEB_DIR", "web/dist"), get("SECURE_COOKIES", map[bool]string{true: "true", false: "false"}[tlsOn]) == "true", server.Options{HighAvailability: ha})
	if err != nil {
		log.Fatal(err)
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
			log.Fatal("TLS: ", err)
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
		log.Fatal("ACTIONS_API_URL: ", err)
	}
	app.Actions.Deno = get("DENO_BIN", "deno")
	if dir, err := filepath.Abs(filepath.Join(get("DATA_DIR", "data"), "deno")); err == nil {
		app.Actions.DenoDir = dir
	}
	if ha {
		if app.Replicas.URL, err = replicas.AdvertiseURL(os.Getenv("WMI_ADVERTISE_URL"), listen, tlsOn); err != nil {
			log.Fatal(err)
		}
	}
	workerCtx, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	// Core's log lines also go to the service logs, for the UI.
	platform.SetupLogging(logOptions, os.Stderr, app.ServiceLogs.Handler("core"))
	logsDone := make(chan struct{})
	go func() { defer close(logsDone); app.ServiceLogs.Run(workerCtx) }()
	go app.Observability.Run(workerCtx)
	// Traces and logs go out in batches; settings changed on another Core
	// apply within 30 seconds.
	exportDone, otelDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(exportDone); app.OpenTelemetry.Tracer.Run(workerCtx) }()
	go func() { defer close(otelDone); app.OpenTelemetry.Run(workerCtx) }()
	replicasDone := make(chan struct{})
	go func() { defer close(replicasDone); app.Replicas.Run(workerCtx) }()
	// Every Core, active or standby, connects to the Valkey add-on when an
	// administrator turned it on.
	valkeyDone := make(chan struct{})
	go func() { defer close(valkeyDone); app.Addons.RunValkey(workerCtx) }()
	// Agent trust anchors added on another Core load within a minute.
	go app.Agents.RunAnchors(workerCtx)
	// File Sharing's protocol listeners (SFTP and SCP) run on every Core:
	// a standby forwards connections to the active Core.
	go app.FileShare.RunListeners(workerCtx)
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
		log.Printf("High availability: this Core is %s, waiting to become the active Core or serving as a standby", app.Replicas.URL)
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
					log.Printf("The active Core could not start: %v", err)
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
	run(app.Workers.Run)
	// Critical failures of Core and its workers raise Instance health alerts.
	run(app.Health.Run)
	// Queue and concurrency samples, each minute, for Workers → Queue.
	run(app.Workers.RunSamples)
	run(app.Jobs.RunRetention)
	// The bundled runner (compose.yaml's wmi-runner service) enrolls with the
	// token it shares with Core and trusts the authority Core writes for it.
	if f := os.Getenv("RUNNER_TOKEN_FILE"); f != "" {
		trust := os.Getenv("RUNNER_TRUST_DIR")
		run(func(ctx context.Context) { app.Workers.RunRunner(ctx, f, trust, app.Agents.CoreCA) })
	}
	run(app.Triggers.Run)
	// Workspaces that pull their definitions from Git.
	run(app.Delivery.Run)
	if tlsOn {
		run(app.Certificates.Run)
	}
	run(app.Auth.RunDirectorySync)
	run(app.Schedules.Run)
	// Durable workflows resume when their tasks finish or sleeps end.
	run(app.Actions.RunWorkflows)
	// Flows waiting for approvals resume on new executions.
	run(app.Flows.RunResumes)
	// Plugin poll triggers, and webhook triggers' subscriptions.
	run(app.Flows.RunPolls)
	// Listener triggers: Redis, Postgres, Kafka, RabbitMQ and MQTT.
	run(app.Flows.RunListeners)
	// Listener triggers: Redis, Postgres, Kafka, RabbitMQ and MQTT.
	run(app.Flows.RunListeners)
	// Ended Flow runs count into the Flow insights rollup.
	run(app.Flows.RunInsights)
	run(app.Monitoring.Run)
	run(app.Uptime.Run)
	run(func(ctx context.Context) { app.Automation.Run(ctx, 30*time.Second) })
	run(app.Terminals.Run)
	run(func(ctx context.Context) { app.Alerts.Run(ctx, time.Minute) })
	// Incidents: signals become incidents, escalations page people.
	run(app.Incidents.Run)
	run(app.Backups.Run)
	run(app.Policies.Run)
	run(func(ctx context.Context) { app.Updates.Run(ctx, time.Minute) })
	run(app.Versions.Run)
	go app.Versions.RunUpgrades(ctx)
	run(func(ctx context.Context) { app.Hosts.Run(ctx, time.Minute) })
	run(app.Vulns.Run)
	run(app.Software.Run)
	run(func(ctx context.Context) { app.Swarm.Run(ctx, time.Minute) })
	run(app.Plugins.RunBackground)
	// Builders terminate temporary instances left by ended executions.
	run(app.Builders.Run)
	app.Workspaces.Start(ctx)
	// Workspace error handlers run for failed Actions and Flows.
	run(func(ctx context.Context) { app.Workspaces.RunErrorHandlers(ctx, 5*time.Second) })
	// The audit trail is sealed, forwarded and pruned in the background.
	run(app.Audit.Run)
	run(func(ctx context.Context) {
		if err := app.Jobs.Run(ctx); err != nil {
			log.Printf("Background worker stopped: %v", err)
			stop()
		}
	})
	<-ctx.Done()
	app.Terminals.Shutdown()
	wg.Wait()
	app.Fleets.Wait()
	app.Kubernetes.Wait()
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
