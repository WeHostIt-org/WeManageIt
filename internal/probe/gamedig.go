package probe

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// gamedigBundle is GameDig 5 (MIT) with its dependencies bundled by
// esbuild into one ES module, gzipped. gamedig/entry.js is its entry
// point; gamedig/THIRD_PARTY.txt holds the licenses. To rebuild: npm
// install gamedig@5 in a scratch directory, bundle entry.js with
// esbuild's Go API (platform node, format esm, bundle, minify, node
// built-ins external as node:*, process.env.READABLE_STREAM defined as
// undefined, a createRequire banner) and gzip -9 -n the output.
//
//go:embed gamedig/gamedig.mjs.gz
var gamedigBundle []byte

// gamedigLimit bounds one GameDig run.
const gamedigLimit = 15 * time.Second

var gamedigGame = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func init() {
	Register("gamedig", checkGameDig)
	RegisterValidator("gamedig", func(s *Spec) error {
		if err := need("game", s.Game, "hostname", s.Hostname); err != nil {
			return err
		}
		if !gamedigGame.MatchString(s.Game) {
			return fmt.Errorf("game %q is not a GameDig game ID", s.Game)
		}
		if strings.ContainsAny(s.Hostname, ", \t/") || strings.HasPrefix(s.Hostname, "-") {
			return fmt.Errorf("hostname %q is not a host name or address", s.Hostname)
		}
		return validPort(s.Port)
	})
}

var (
	gamedigMu   sync.Mutex
	gamedigDir  string
	gamedigPath string
)

// gamedigModule is the GameDig module's path: Env.GameDig's gamedig.mjs,
// or the embedded bundle written to a temporary directory of this
// process. The file is checked before each use and written again when it
// is gone (a temp cleaner may remove it); a failure is not remembered.
func gamedigModule(env *Env) (string, error) {
	if env.GameDig != "" {
		return filepath.Join(env.GameDig, "gamedig.mjs"), nil
	}
	gamedigMu.Lock()
	defer gamedigMu.Unlock()
	if gamedigPath != "" {
		if _, err := os.Stat(gamedigPath); err == nil {
			return gamedigPath, nil
		}
		gamedigPath = ""
	}
	zr, err := gzip.NewReader(bytes.NewReader(gamedigBundle))
	if err != nil {
		return "", err
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		return "", err
	}
	if gamedigDir != "" {
		if fi, err := os.Stat(gamedigDir); err != nil || !fi.IsDir() {
			gamedigDir = ""
		}
	}
	if gamedigDir == "" {
		dir, err := os.MkdirTemp("", "wemanageit-gamedig-")
		if err != nil {
			return "", err
		}
		gamedigDir = dir
	}
	p := filepath.Join(gamedigDir, "gamedig.mjs")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		return "", err
	}
	gamedigPath = p
	return p, nil
}

// gamedigSlots bounds the Deno processes running at once.
var gamedigSlots = make(chan struct{}, max(runtime.NumCPU()*2, 4))

// gamedigEnv is the environment Deno runs with: only what it needs to
// start, never the server's secrets.
func gamedigEnv() []string {
	keys := []string{"PATH", "HOME", "DENO_DIR", "TMPDIR", "TMP", "TEMP"}
	if runtime.GOOS == "windows" {
		keys = append(keys, "SystemRoot", "USERPROFILE")
	}
	var env []string
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return append(env, "NO_COLOR=1", "DENO_NO_UPDATE_CHECK=1")
}

// gamedigReply is the entry module's one line of output.
type gamedigReply struct {
	Name       string  `json:"name"`
	Map        string  `json:"map"`
	Players    int     `json:"players"`
	MaxPlayers int     `json:"maxplayers"`
	Ping       float64 `json:"ping"`
	Error      string  `json:"error"`
}

// checkGameDig queries a game server with GameDig run by Deno. Deno may
// only reach the game server (and bind its UDP socket); it cannot read or
// write files, read the environment, run programs or load other code.
func checkGameDig(ctx context.Context, s *Spec, env *Env) Result {
	if env.Deno == "" {
		return fail("GameDig needs Deno on this server")
	}
	module, err := gamedigModule(env)
	if err != nil {
		return fail("GameDig: %v", err)
	}
	host := strings.Trim(s.Hostname, "[]")
	var ips []string
	if net.ParseIP(host) != nil {
		ips = []string{host}
	} else {
		ips, err = env.resolver().LookupHost(ctx, host)
		if err != nil {
			return fail("%s", netErrText(err))
		}
	}

	ctx, cancel := context.WithTimeout(ctx, gamedigLimit)
	defer cancel()
	select {
	case gamedigSlots <- struct{}{}:
		defer func() { <-gamedigSlots }()
	case <-ctx.Done():
		return fail("timed out waiting for a free GameDig slot")
	}
	attempt := 10 * time.Second
	if d, ok := ctx.Deadline(); ok {
		attempt = max(time.Until(d)-time.Second, time.Second)
	}
	in, _ := json.Marshal(map[string]any{"type": s.Game, "host": host, "port": s.Port,
		"givenPortOnly": s.GamedigGivenPortOnly, "timeoutMs": attempt.Milliseconds()})

	args := []string{"run", "--no-prompt", "--no-config", "--no-remote", "--no-npm",
		"--allow-net=" + gamedigAllowNet(host, ips, s.Port, s.GamedigGivenPortOnly),
		"--deny-read", "--deny-write", "--deny-env", "--deny-run", "--deny-ffi", module}
	cmd := exec.CommandContext(ctx, env.Deno, args...)
	cmd.Stdin = bytes.NewReader(in)
	cmd.Env = gamedigEnv()
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &cappedWriter{w: &stdout, n: 1 << 20}
	cmd.Stderr = &cappedWriter{w: &stderr, n: 64 << 10}
	start := time.Now()
	runErr := cmd.Run()
	took := time.Since(start)

	var rep gamedigReply
	if !gamedigParse(stdout.Bytes(), &rep) {
		if ctx.Err() != nil {
			return fail("GameDig timed out")
		}
		msg := gamedigLastLine(stderr.String())
		if msg == "" && runErr != nil {
			msg = runErr.Error()
		}
		return fail("GameDig failed: %s", msg)
	}
	if rep.Error != "" {
		return fail("%s", rep.Error)
	}
	r := ok("%s", gamedigSummary(rep))
	r.Latency = took
	if rep.Ping > 0 {
		r.Latency = time.Duration(rep.Ping * float64(time.Millisecond))
	}
	return r
}

// gamedigAllowNet is Deno's --allow-net list: the UDP socket's ephemeral
// bind, the host name for its lookup, and the server's addresses — only
// the given port when GameDig must not try others, else every port since
// many games answer queries on a port derived from the game port.
func gamedigAllowNet(host string, ips []string, port int, givenPortOnly bool) string {
	allow := []string{"0.0.0.0:0"}
	if net.ParseIP(host) == nil {
		allow = append(allow, host)
	}
	for _, ip := range ips {
		if strings.Contains(ip, ":") {
			ip = "[" + ip + "]"
		}
		if givenPortOnly && port > 0 {
			ip += ":" + strconv.Itoa(port)
		}
		allow = append(allow, ip)
	}
	return strings.Join(allow, ",")
}

func gamedigParse(out []byte, rep *gamedigReply) bool {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if strings.HasPrefix(l, "{") && json.Unmarshal([]byte(l), rep) == nil {
			return true
		}
	}
	return false
}

func gamedigLastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for _, l := range lines {
		// Deno prints the error first, then the stack.
		if l = strings.TrimSpace(l); l != "" {
			return browserTrim(strings.TrimPrefix(l, "error: "), 200)
		}
	}
	return ""
}

func gamedigSummary(r gamedigReply) string {
	var parts []string
	if r.Name != "" {
		parts = append(parts, r.Name)
	}
	if r.Map != "" {
		parts = append(parts, "map "+r.Map)
	}
	parts = append(parts, fmt.Sprintf("%d/%d players", r.Players, r.MaxPlayers))
	return strings.Join(parts, ", ")
}

// cappedWriter keeps the first n bytes and discards the rest.
type cappedWriter struct {
	w io.Writer
	n int
}

func (c *cappedWriter) Write(p []byte) (int, error) {
	if k := min(len(p), c.n); k > 0 {
		c.w.Write(p[:k])
		c.n -= k
	}
	return len(p), nil
}
