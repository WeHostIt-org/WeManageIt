package kubernetes

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/platform"
)

// The kubectl shell runs one kubectl command at a time on Core, for the
// person, through the API proxy: each command gets a private kubeconfig
// pointing at a loopback TLS listener that only it knows the token for, so
// kubectl holds no cluster credentials and the cluster sees the person.
// Commands are a fixed set of subcommands; flags that would read or write
// Core's files, pick other credentials or wait for a terminal are refused.

// KubectlInput is one command, without the leading kubectl; input is what
// "-f -" reads.
type KubectlInput struct {
	Command string `json:"command"`
	Input   string `json:"input"`
}

// KubectlResult is the command's output (stdout and stderr together).
type KubectlResult struct {
	Output    string `json:"output"`
	ExitCode  int    `json:"exitCode"`
	Truncated bool   `json:"truncated"`
	Seconds   int    `json:"seconds"`
}

const kubectlOutput = 1 << 20

var kubectlCommands = map[string]bool{
	"get": true, "describe": true, "logs": true, "top": true, "explain": true, "api-resources": true, "api-versions": true,
	"version": true, "cluster-info": true, "auth": true, "events": true, "create": true, "apply": true, "delete": true,
	"replace": true, "patch": true, "label": true, "annotate": true, "scale": true, "rollout": true, "set": true,
	"expose": true, "run": true, "autoscale": true, "cordon": true, "uncordon": true, "drain": true, "taint": true,
	"exec": true, "wait": true, "diff": true, "certificate": true,
}

// Flags refused anywhere: other credentials and servers, local files,
// interactive sessions and following output.
var kubectlRefused = map[string]string{
	"--kubeconfig": "credentials", "--context": "credentials", "--cluster": "credentials", "--user": "credentials",
	"--server": "credentials", "-s": "credentials", "--token": "credentials", "--as": "credentials", "--as-group": "credentials",
	"--as-uid": "credentials", "--username": "credentials", "--password": "credentials", "--certificate-authority": "credentials",
	"--client-certificate": "credentials", "--client-key": "credentials", "--insecure-skip-tls-verify": "credentials",
	"--tls-server-name": "credentials", "--kuberc": "files", "--cache-dir": "files", "--log-file": "files", "--log-dir": "files",
	"--profile": "files", "--profile-output": "files", "--from-file": "files", "--from-env-file": "files",
	"--output-directory": "files", "--template": "files", "--patch-file": "files", "--env-file": "files", "--kustomize": "files", "-k": "files",
	"--stdin": "terminal", "--attach": "terminal", "-i": "terminal", "--tty": "terminal", "-t": "terminal", "--watch": "watch", "-w": "watch",
	"--watch-only": "watch", "--follow": "watch",
}

var refusedWhy = map[string]string{
	"credentials": "the shell always runs as you",
	"files":       "the shell has no files; pass manifests as input with -f -",
	"terminal":    "commands cannot be interactive; open a console from the pod page",
	"watch":       "commands must finish; read the current state instead",
}

// valueFlags take a value as the rest of a short flag (-nshop) or the next
// argument.
const valueFlags = "nlocfkLsp"

// splitCommand splits a command line like a shell: spaces separate words,
// quotes group them, a backslash escapes the next character.
func splitCommand(s string) ([]string, error) {
	out, cur, quote, have := []string{}, strings.Builder{}, rune(0), false
	esc := false
	for _, r := range s {
		switch {
		case esc:
			cur.WriteRune(r)
			esc = false
		case r == '\\' && quote != '\'':
			esc, have = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, have = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if have {
				out = append(out, cur.String())
				cur.Reset()
				have = false
			}
		default:
			cur.WriteRune(r)
			have = true
		}
	}
	if quote != 0 || esc {
		return nil, errors.New("Close the quote at the end of the command")
	}
	if have {
		out = append(out, cur.String())
	}
	return out, nil
}

// kubectlArgs checks a command and returns kubectl's arguments.
func kubectlArgs(command string) ([]string, error) {
	args, err := splitCommand(strings.TrimSpace(command))
	if err != nil {
		return nil, err
	}
	if len(args) > 0 && args[0] == "kubectl" {
		args = args[1:]
	}
	if len(args) == 0 {
		return nil, errors.New("Type a kubectl command, such as get pods -n default")
	}
	if len(args) > 100 || len(command) > 4000 {
		return nil, errors.New("The command is too long")
	}
	if !kubectlCommands[args[0]] {
		return nil, errors.New("kubectl " + args[0] + " is not available in the browser shell")
	}
	if args[0] == "cluster-info" && len(args) > 1 && args[1] == "dump" {
		return nil, errors.New("kubectl cluster-info dump is not available in the browser shell")
	}
	for i := 1; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			continue
		}
		name, value, hasValue := strings.Cut(a, "=")
		if !strings.HasPrefix(a, "--") && len(a) > 2 {
			// Short flags, as kubectl reads them: -nshop is -n shop, -n=shop
			// too; -it is -i -t; the first flag that takes a value takes the
			// rest (-ojson, -Ao=json).
			short := false
			for j, c := range a[1:] {
				if c == '=' {
					break
				}
				if why := kubectlRefused["-"+string(c)]; why != "" {
					return nil, errors.New("-" + string(c) + " is refused: " + refusedWhy[why])
				}
				if strings.ContainsRune(valueFlags, c) {
					rest := strings.TrimPrefix(a[j+2:], "=")
					name, value, hasValue, short = "-"+string(c), rest, rest != "", true
					break
				}
			}
			if !short {
				continue
			}
		}
		if why := kubectlRefused[name]; why != "" {
			return nil, errors.New(name + " is refused: " + refusedWhy[why])
		}
		if args[0] == "logs" && (name == "-f" || name == "--follow") {
			return nil, errors.New(name + " is refused: " + refusedWhy["watch"])
		}
		if (name == "-f" || name == "--filename") && args[0] != "logs" {
			if !hasValue && i+1 < len(args) {
				value = args[i+1]
			}
			if value != "-" {
				return nil, errors.New("The shell has no files: use -f - and paste the manifest as input")
			}
		}
		if name == "-o" || name == "--output" {
			if !hasValue && i+1 < len(args) {
				value = args[i+1]
			}
			if !outputAllowed(value) {
				return nil, errors.New("-o takes json, yaml, wide, name, or an inline jsonpath=, jsonpath-as-json=, go-template= or custom-columns=; the shell has no files")
			}
		}
	}
	return args, nil
}

// outputFormats are the -o values the shell takes; outputTemplates take an
// inline template after them. Anything else (the *-file formats,
// templatefile) would read a file on Core.
var (
	outputFormats   = map[string]bool{"json": true, "yaml": true, "wide": true, "name": true}
	outputTemplates = []string{"jsonpath=", "jsonpath-as-json=", "go-template=", "custom-columns="}
)

func outputAllowed(value string) bool {
	if outputFormats[value] {
		return true
	}
	for _, t := range outputTemplates {
		if strings.HasPrefix(value, t) {
			return true
		}
	}
	return false
}

// limited keeps the first n bytes written to it.
type limited struct {
	mu        sync.Mutex
	buf       []byte
	n         int
	truncated bool
}

func (l *limited) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if room := l.n - len(l.buf); room < len(p) {
		l.buf = append(l.buf, p[:max(room, 0)]...)
		l.truncated = true
	} else {
		l.buf = append(l.buf, p...)
	}
	return len(p), nil
}

// loopbackCert is a throwaway certificate for one command's listener;
// kubectl only sends its token over TLS.
func loopbackCert() (tls.Certificate, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	tpl := &x509.Certificate{SerialNumber: serial, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(10 * time.Minute),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}

// kubectl runs one command for the person.
func (m *Module) kubectl(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	var in KubectlInput
	if !platform.Decode(w, r, &in) {
		return
	}
	args, err := kubectlArgs(in.Command)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if len(in.Input) > proxyLimit {
		platform.Error(w, 413, "Input is limited to 10 MiB")
		return
	}
	a, ok := m.proxyChecks(w, r, e)
	if !ok {
		return
	}
	if m.mustRecord(w, r, e.ID) {
		return
	}
	// The loopback listener serves the proxy for this command only.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		platform.Error(w, 500, "Could not start the kubectl shell")
		return
	}
	token := randomHex(32)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(pw http.ResponseWriter, pr *http.Request) {
		if pr.Header.Get("Authorization") != "Bearer "+token {
			platform.Error(pw, 401, "Unauthorized")
			return
		}
		m.serveProxy(pw, pr.WithContext(r.Context()), e, c, a, pr.URL.Path, "kubectl")
	})}
	cert, caPEM, err := loopbackCert()
	if err != nil {
		ln.Close()
		platform.Error(w, 500, "Could not start the kubectl shell")
		return
	}
	srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	defer srv.Close()
	wd, err := newWorkdir()
	if err != nil {
		platform.Error(w, 500, "Could not start the kubectl shell")
		return
	}
	defer wd.close()
	cfg, _ := yaml.Marshal(map[string]any{"apiVersion": "v1", "kind": "Config", "current-context": "wmi",
		"clusters": []any{map[string]any{"name": "wmi", "cluster": map[string]any{"server": "https://" + ln.Addr().String(), "certificate-authority-data": base64.StdEncoding.EncodeToString(caPEM)}}},
		"users":    []any{map[string]any{"name": "wmi", "user": map[string]any{"token": token}}},
		"contexts": []any{map[string]any{"name": "wmi", "context": map[string]any{"cluster": "wmi", "user": "wmi", "namespace": "default"}}}})
	kc, err := wd.write("config", cfg)
	if err != nil {
		platform.Error(w, 500, "Could not start the kubectl shell")
		return
	}
	bin := m.KubectlBin
	if bin == "" {
		bin = "kubectl"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = wd.dir
	// Nothing of Core's environment but PATH: kubectl finds its own
	// configuration (and no kuberc) in the command's private directory.
	cmd.Env = []string{"HOME=" + wd.dir, "KUBECONFIG=" + kc, "KUBECACHEDIR=" + wd.path("cache"), "PATH=" + os.Getenv("PATH"), "KUBECTL_EXTERNAL_DIFF="}
	if v := os.Getenv("WMI_FAKE_KUBECTL"); v != "" {
		cmd.Env = append(cmd.Env, "WMI_FAKE_KUBECTL="+v)
	}
	cmd.Stdin = strings.NewReader(in.Input)
	out := &limited{n: kubectlOutput}
	cmd.Stdout, cmd.Stderr = out, out
	started := time.Now()
	err = cmd.Run()
	res := KubectlResult{ExitCode: 0, Seconds: int(time.Since(started).Seconds())}
	var exitErr *exec.ExitError
	switch {
	case errors.Is(err, exec.ErrNotFound):
		platform.Error(w, 501, "The kubectl program is not installed on Core")
		return
	case ctx.Err() == context.DeadlineExceeded:
		res.ExitCode = -1
		_, _ = out.Write([]byte("\nStopped after 2 minutes.\n"))
	case errors.As(err, &exitErr):
		res.ExitCode = exitErr.ExitCode()
	case err != nil:
		platform.Error(w, 500, err.Error())
		return
	}
	out.mu.Lock()
	res.Output, res.Truncated = string(out.buf), out.truncated
	out.mu.Unlock()
	outcome := "success"
	if res.ExitCode != 0 {
		outcome = "failure"
	}
	m.auditOutcome(r, "kubernetes.kubectl", e.ID, outcome, map[string]any{"command": strings.Join(args, " "), "exitCode": res.ExitCode, "input": len(in.Input) > 0})
	platform.JSON(w, 200, res)
}

func (m *Module) auditOutcome(r *http.Request, action, env, outcome string, details map[string]any) {
	entry := platform.Entry(r, action, env, outcome, details)
	entry.Category = "execution"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = platform.WriteAudit(ctx, m.DB, entry)
}
