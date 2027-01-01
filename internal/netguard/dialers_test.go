package netguard

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// reviewed are the functions whose library opens connections without
// asking Refused, as "file: function", with why that is right. Anything
// else that dials by itself fails TestEveryDialerIsGuarded: use Guard,
// Transport or GuardedDialer, or call Refused first.
var reviewed = map[string]string{
	"internal/modules/flows/oraclenode.go: Run":              "Dialer with egressDialer",
	"internal/probe/database.go: checkSQL":                   "connectors made with the probe's dial",
	"internal/telemetry/sources/mssql/mssql.go: getDB":       "Dialer with the telemetry guard",
	"internal/telemetry/sources/mysql/mysql.go: getDB":       "DialFunc with the telemetry guard",
	"internal/demo/prepare.go: Prepare":                      "a demo's own database, before the seal",
	"internal/kuma/live.go: dial":                            "the import's client, on Go's guarded default transport",
	"internal/modules/databases/engines.go: pgPool":          "dials with the caller's guarded dial function",
	"internal/modules/flows/mongonode.go: mongoClient":       "SetDialer with egressDialer",
	"internal/modules/flows/mqttnode.go: mqttClient":         "SetCustomOpenConnectionFn with egressDialer",
	"internal/modules/flows/pgtrigger.go: listen":            "DialFunc with egressDialer",
	"internal/modules/flows/rabbitmqnode.go: openAMQP":       "Dial with egressDialer",
	"internal/modules/fileshare/remote.go: fetchCertificate": "DialWithDialer with remoteDialer", "internal/modules/fileshare/remote.go: get": "DialWithDialer with remoteDialer",
	"internal/modules/chatops/dial.go: socket":            "the Connection's guarded client",
	"internal/modules/plugins/consoles.go: consoleSocket": "the plugin's guarded client",
	"internal/modules/plugins/sockets.go: socket":         "the plugin's guarded client",
	"internal/modules/proxmox/console.go: termProxy":      "the cluster's guarded client",
	"internal/netmesh/echo.go: Listen":                    "asks Refused first; the agent's echo responder",
	"internal/modules/search/search.go: New":              "Core's own database",
	"internal/platform/database.go: OpenDatabase":         "Core's own database", "internal/platform/database.go: LockConn": "Core's own database",
	"internal/telemetry/sources/files/sqlite.go: conn":         "a file, not a network address",
	"internal/telemetry/sources/postgres/postgres.go: getPool": "DialFunc with the telemetry guard",
	"internal/terminal/kube.go: KubeExec":                      "the caller's guarded client",
	"internal/probe/cdp.go: cdpDial":                           "the probe's guarded client",
	"internal/probe/database.go: checkPostgres":                "DialFunc with the probe's dial",
	"internal/probe/mongodb.go: checkMongoDB":                  "SetDialer with the probe's dial",
	"internal/probe/mqtt.go: checkMQTT":                        "SetCustomOpenConnectionFn with the probe's dial",
	"internal/probe/websocket.go: checkWebSocket":              "the probe's guarded client",
}

// outside are separate programs that are never a demo, and test helpers.
var outside = []string{"internal/agent/", "internal/cli/", "internal/modules/kubernetes/kubefake/", "internal/s3/s3test/", "internal/teleport/teleporttest/", "internal/secretref/baotest/", "internal/secretref/cloudtest/", "internal/snmp/snmptest/", "internal/netguard/"}

// libraries dial by themselves: package name and function.
var libraries = map[string][]string{
	"pgx": {"Connect", "ConnectConfig"}, "pgxpool": {"New", "NewWithConfig"}, "sql": {"Open", "OpenDB"}, "stdlib": {"OpenDB", "OpenDBFromPool"}, "websocket": {"Dial"}, "mongo": {"Connect"},
	"amqp": {"Dial", "DialTLS", "DialConfig"}, "nats": {"Connect"}, "mqtt": {"NewClient"}, "icmp": {"ListenPacket"}, "ftp": {"Dial"},
	"ssh": {"Dial"}, "smtp": {"Dial", "SendMail"}, "ldap": {"DialURL", "Dial", "DialTLS"}, "grpc": {"NewClient", "Dial"}, "redis": {"NewClient"}, "kafka": {"Dial", "DialContext"},
}

func TestEveryDialerIsGuarded(t *testing.T) {
	used, files := map[string]bool{}, 0
	for _, dir := range []string{"internal", "cmd/server"} {
		root := filepath.Join("..", "..", filepath.FromSlash(dir))
		err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, _ := filepath.Rel(filepath.Join("..", ".."), path)
			rel = filepath.ToSlash(rel)
			for _, o := range outside {
				if strings.HasPrefix(rel, o) {
					return nil
				}
			}
			files++
			for _, p := range rawDialers(t, path, nil) {
				key := rel + ": " + p.fn
				if reviewed[key] != "" {
					used[key] = true
					continue
				}
				t.Errorf("%s: %s in %s dials without the guard: use netguard.Guard or netguard.Transport, or call netguard.Refused first", rel, p.what, p.fn)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 500 {
		t.Fatalf("only %d files scanned", files)
	}
	for key := range reviewed {
		if !used[key] {
			t.Errorf("%s no longer dials by itself: take it off the reviewed list", key)
		}
	}
}

// The scan finds each way of dialling around the guard.
func TestRawDialersAreFound(t *testing.T) {
	const head = "package x\nfunc f() {\n"
	for src, want := range map[string]int{
		`d := net.Dialer{}; d.Dial("tcp", a)`:                                     1,
		`var d net.Dialer; d.Dial("tcp", a)`:                                      1,
		`d := new(net.Dialer); d.Dial("tcp", a)`:                                  1,
		`net.Dial("tcp", a)`:                                                      1,
		`net.DialTimeout("tcp", a, 1)`:                                            1,
		`tls.Dial("tcp", a, nil)`:                                                 1,
		`_ = tls.Dialer{}`:                                                        1,
		`_ = &http.Transport{}`:                                                   1,
		`pgx.Connect(ctx, dsn)`:                                                   1,
		`_ = netguard.Guard(&net.Dialer{})`:                                       0,
		`_ = tls.Dialer{NetDialer: netguard.Guard(&net.Dialer{})}`:                0,
		`_ = netguard.Transport(&http.Transport{})`:                               0,
		`_ = &http.Transport{DialContext: d}`:                                     0,
		`if netguard.Refused() != nil { return }; pgx.Connect(ctx, dsn)`:          0,
		`if netguard.Refused() != nil { return }; net.Dial("tcp", a)`:             1,
		`_ = netguard.Guard(&net.Dialer{}); x := net.Dialer{}; x.Dial("tcp", "")`: 1,
	} {
		if got := rawDialers(t, "x.go", head+src+"\n}\n"); len(got) != want {
			t.Errorf("%s: %d found, want %d", src, len(got), want)
		}
	}
}

type finding struct{ fn, what string }

func rawDialers(t *testing.T, path string, src any) []finding {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []finding
	for _, decl := range f.Decls {
		name := "package variable"
		if fn, ok := decl.(*ast.FuncDecl); ok {
			name = fn.Name.Name
		}
		asks := false
		ast.Inspect(decl, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok && selector(c.Fun) == "netguard.Refused" {
				asks = true
			}
			return true
		})
		wrapped := map[ast.Node]bool{}
		add := func(what string) { out = append(out, finding{name, what}) }
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				fn := selector(n.Fun)
				if (fn == "netguard.Guard" || fn == "netguard.Transport") && len(n.Args) == 1 {
					if u, ok := n.Args[0].(*ast.UnaryExpr); ok {
						wrapped[u.X] = true
					}
				}
				if fn == "new" && len(n.Args) == 1 && (selector(n.Args[0]) == "net.Dialer" || selector(n.Args[0]) == "http.Transport") {
					add("new(" + selector(n.Args[0]) + ")")
				}
				pkg, call, _ := strings.Cut(fn, ".")
				if (pkg == "net" && strings.HasPrefix(call, "Dial")) || fn == "tls.Dial" || fn == "net.ListenPacket" || fn == "net.ListenUDP" {
					add(fn)
				}
				for _, l := range libraries[pkg] {
					if l == call && !asks && !guardedOption(n) {
						add(fn)
					}
				}
			case *ast.ValueSpec:
				if n.Type != nil && selector(n.Type) == "net.Dialer" {
					add("net.Dialer")
				}
			case *ast.CompositeLit:
				kind := selector(n.Type)
				switch {
				case wrapped[n]:
				case kind == "net.Dialer",
					kind == "tls.Dialer" && !hasKey(n, "NetDialer"),
					kind == "http.Transport" && !hasKey(n, "DialContext"):
					add(kind)
				}
			}
			return true
		})
	}
	return out
}

// guardedOption says whether a library's call gets a guarded dialer in its
// arguments, as ldap.DialWithDialer(netguard.Guard(...)).
func guardedOption(c *ast.CallExpr) bool {
	found := false
	for _, a := range c.Args {
		ast.Inspect(a, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok && selector(c.Fun) == "netguard.Guard" {
				found = true
			}
			return true
		})
	}
	return found
}

func hasKey(c *ast.CompositeLit, key string) bool {
	for _, e := range c.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			if id, ok := kv.Key.(*ast.Ident); ok && id.Name == key {
				return true
			}
		}
	}
	return false
}

func selector(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		if x, ok := e.X.(*ast.Ident); ok {
			return x.Name + "." + e.Sel.Name
		}
	}
	return ""
}

func TestSealRefusesGuardedConnections(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	defer s.Close()
	address := s.Listener.Addr().String()
	ownRan := false
	dialers := map[string]func() error{
		"guard": func() error {
			c, err := Guard(&net.Dialer{Timeout: 5 * time.Second, Control: func(string, string, syscall.RawConn) error { ownRan = true; return nil }}).Dial("tcp", address)
			if err == nil {
				c.Close()
			}
			return err
		},
		"guarded dialer": func() error {
			c, err := GuardedDialer(true, 5*time.Second).DialContext(context.Background(), "tcp", address)
			if err == nil {
				c.Close()
			}
			return err
		},
		"private only": func() error {
			c, err := PrivateOnlyDialer(5*time.Second).Dial("tcp", address)
			if err == nil {
				c.Close()
			}
			return err
		},
		"transport": func() error {
			tr := Transport(&http.Transport{DisableKeepAlives: true})
			res, err := (&http.Client{Transport: tr}).Get(s.URL)
			if err == nil {
				res.Body.Close()
			}
			return err
		},
		// A copy of the default transport taken before the seal.
		"default transport": func() error {
			tr := http.DefaultTransport.(*http.Transport).Clone()
			tr.DisableKeepAlives = true
			res, err := (&http.Client{Transport: tr}).Get(s.URL)
			if err == nil {
				res.Body.Close()
			}
			return err
		},
	}
	for name, dial := range dialers {
		if err := dial(); err != nil {
			t.Errorf("%s before the seal: %v", name, err)
		}
	}
	if !ownRan {
		t.Error("Guard dropped the dialer's own check")
	}
	refusal, hits := errors.New("sealed for the test"), 0
	Seal(refusal, func() { hits++ })
	defer sealed.Store(nil)
	for name, dial := range dialers {
		if err := dial(); !errors.Is(err, refusal) {
			t.Errorf("%s after the seal: %v", name, err)
		}
	}
	if hits < len(dialers) {
		t.Errorf("%d refusals counted for %d dialers", hits, len(dialers))
	}
}
