package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/term"
)

type terminalInfo struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	Target        string `json:"target"`
	Container     string `json:"container"`
	State         string `json:"state"`
	Attached      int    `json:"attached"`
	Owner         string `json:"owner"`
}

// detachKey is Ctrl+], as in telnet.
const detachKey = 0x1d

func (c *CLI) terminals(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("terminals", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError("usage: wmi terminals list | wmi terminals attach|rm <terminal>")
	}
	var list []terminalInfo
	if err = c.api(ctx, "GET", "/api/terminals", nil, &list); err != nil {
		return err
	}
	switch rest[0] {
	case "list", "ls":
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, t := range list {
			target := "server"
			if t.Target == "container" {
				target = "container " + t.Container
			}
			rows = append(rows, []string{t.Name, target, t.Environment, t.State, fmt.Sprint(t.Attached), t.Owner, t.ID})
		}
		c.table("NAME\tTARGET\tENVIRONMENT\tSTATE\tATTACHED\tOWNER\tID", rows)
		return nil
	case "attach", "rm", "close":
		if len(rest) != 2 {
			return usageError("usage: wmi terminals " + rest[0] + " <terminal>")
		}
		t, err := resolve(list, rest[1], "terminal", func(t terminalInfo) (string, string) { return t.ID, t.Name })
		if err != nil {
			return err
		}
		if rest[0] == "attach" {
			return c.attachTerminal(ctx, t)
		}
		if err = c.api(ctx, "DELETE", "/api/terminals/"+t.ID, nil, nil); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Closed %s.\n", t.Name)
		return nil
	}
	return usageError("unknown terminals command " + rest[0])
}

func (c *CLI) environment(ctx context.Context, ref string) (struct{ ID, Name string }, error) {
	var envs []struct{ ID, Name string }
	if err := c.api(ctx, "GET", "/api/environments", nil, &envs); err != nil {
		return struct{ ID, Name string }{}, err
	}
	return resolve(envs, ref, "environment", func(e struct{ ID, Name string }) (string, string) { return e.ID, e.Name })
}

func (c *CLI) terminalSize() (int, int) {
	if f, ok := c.Stdout.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		if cols, rows, err := term.GetSize(int(f.Fd())); err == nil {
			return cols, rows
		}
	}
	return 0, 0
}

func (c *CLI) openTerminal(ctx context.Context, body map[string]any) (terminalInfo, error) {
	body["cols"], body["rows"] = c.terminalSize()
	var t terminalInfo
	err := c.api(ctx, "POST", "/api/terminals", body, &t)
	return t, err
}

// ssh opens or reattaches a persistent host shell on an agent-managed server.
func (c *CLI) ssh(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("ssh", flag.ContinueOnError)
	name := fs.String("name", "", "terminal name")
	shell := fs.String("shell", "", "shell path")
	fresh := fs.Bool("new", false, "always open a new terminal")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi ssh <server> [--name NAME] [--shell PATH] [--new]")
	}
	env, err := c.environment(ctx, rest[0])
	if err != nil {
		return err
	}
	if *name == "" {
		*name = env.Name
	}
	if !*fresh {
		var list []terminalInfo
		if err = c.api(ctx, "GET", "/api/terminals", nil, &list); err != nil {
			return err
		}
		for _, t := range list {
			if t.Target == "server" && t.EnvironmentID == env.ID && t.State == "running" && strings.EqualFold(t.Name, *name) {
				return c.attachTerminal(ctx, t)
			}
		}
	}
	t, err := c.openTerminal(ctx, map[string]any{"environmentId": env.ID, "target": "server", "name": *name, "shell": *shell})
	if err != nil {
		return err
	}
	return c.attachTerminal(ctx, t)
}

var safeWord = regexp.MustCompile(`^[A-Za-z0-9_./:=@%+,-]+$`)

// quote joins arguments into one POSIX shell command line.
func quote(args []string) string {
	parts := make([]string, len(args))
	for i, a := range args {
		if safeWord.MatchString(a) {
			parts[i] = a
		} else {
			parts[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(parts, " ")
}

// exec runs a command in a container, or opens an interactive shell there.
// The terminal is closed afterwards unless the user detaches.
func (c *CLI) exec(ctx context.Context, args []string) error {
	var command []string
	for i, a := range args {
		if a == "--" {
			args, command = args[:i], args[i+1:]
			break
		}
	}
	fs := flag.NewFlagSet("exec", flag.ContinueOnError)
	shell := fs.String("shell", "", "shell path")
	timeout := fs.Int("timeout", 60, "seconds to wait for a command")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 2 {
		return usageError("usage: wmi exec <environment> <container> [--shell PATH] [--timeout SECONDS] [-- command...]")
	}
	env, err := c.environment(ctx, rest[0])
	if err != nil {
		return err
	}
	t, err := c.openTerminal(ctx, map[string]any{"environmentId": env.ID, "target": "container", "container": rest[1], "name": strings.TrimPrefix(rest[1], "/") + " exec", "shell": *shell})
	if err != nil {
		return err
	}
	closeTerminal := func() {
		closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		_ = c.api(closing, "DELETE", "/api/terminals/"+t.ID, nil, nil)
	}
	if len(command) == 0 {
		err = c.attachTerminal(ctx, t)
		var detached detachedError
		if !errors.As(err, &detached) {
			closeTerminal()
		}
		return err
	}
	defer closeTerminal()
	var result struct {
		Output   string `json:"output"`
		ExitCode *int   `json:"exitCode"`
		TimedOut bool   `json:"timedOut"`
	}
	if err = c.api(ctx, "POST", "/api/terminals/"+t.ID+"/execute", map[string]any{"command": quote(command), "timeoutSeconds": *timeout}, &result); err != nil {
		return err
	}
	fmt.Fprint(c.Stdout, result.Output)
	switch {
	case result.TimedOut:
		return fmt.Errorf("the command did not finish within %d seconds", *timeout)
	case result.ExitCode != nil && *result.ExitCode != 0:
		return jobExit(*result.ExitCode)
	}
	return nil
}

// detachedError ends an attachment the user left with Ctrl+].
type detachedError struct{ name string }

func (e detachedError) Error() string { return "detached from " + e.name }

// attachTerminal connects the local terminal to a session until the shell
// exits (returning its status) or the user detaches with Ctrl+].
func (c *CLI) attachTerminal(ctx context.Context, t terminalInfo) error {
	cfg, err := c.target()
	if err != nil {
		return err
	}
	client, err := c.client()
	if err != nil {
		return err
	}
	conn, res, err := websocket.Dial(ctx, cfg.URL+"/api/terminals/"+url.PathEscape(t.ID)+"/attach", &websocket.DialOptions{
		HTTPClient:   &http.Client{Transport: client.Transport},
		HTTPHeader:   http.Header{"Authorization": {"Bearer " + cfg.Key}, "User-Agent": {"wmi-cli"}},
		Subprotocols: []string{"wmi.terminal.v1"},
	})
	if err != nil {
		if res != nil && res.StatusCode >= 300 {
			var e struct{ Error string }
			if res.Body != nil {
				_ = json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&e)
			}
			if e.Error == "" {
				e.Error = http.StatusText(res.StatusCode)
			}
			return &APIError{Status: res.StatusCode, Message: e.Error}
		}
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	newline := "\n"
	if f, ok := c.Stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		if old, err := term.MakeRaw(int(f.Fd())); err == nil {
			defer term.Restore(int(f.Fd()), old)
			newline = "\r\n"
		}
	}
	fmt.Fprintf(c.Stderr, "Attached to %s. Press Ctrl+] to detach.%s", t.Name, newline)
	resize := func(cols, rows int) {
		b, _ := json.Marshal(map[string]any{"type": "resize", "cols": cols, "rows": rows})
		_ = conn.Write(ctx, websocket.MessageText, b)
	}
	if cols, rows := c.terminalSize(); cols > 0 {
		resize(cols, rows)
		// Polling works on every platform, unlike SIGWINCH.
		go func() {
			ticker := time.NewTicker(500 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if nc, nr := c.terminalSize(); nc > 0 && (nc != cols || nr != rows) {
						cols, rows = nc, nr
						resize(cols, rows)
					}
				}
			}
		}()
	}
	detached := make(chan struct{})
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := c.Stdin.Read(buf)
			data := buf[:n]
			if i := strings.IndexByte(string(data), detachKey); i >= 0 {
				if i > 0 {
					_ = conn.Write(ctx, websocket.MessageBinary, data[:i])
				}
				close(detached)
				cancel()
				return
			}
			if n > 0 && conn.Write(ctx, websocket.MessageBinary, data) != nil {
				return
			}
			if err != nil {
				// End of input stops sending but keeps showing output.
				return
			}
		}
	}()
	for {
		kind, data, err := conn.Read(ctx)
		if err != nil {
			select {
			case <-detached:
				conn.Close(websocket.StatusNormalClosure, "")
				fmt.Fprintf(c.Stderr, "%sDetached; %s keeps running. Reattach with: wmi terminals attach %q%s", newline, t.Name, t.Name, newline)
				return detachedError{t.Name}
			default:
			}
			if ctx.Err() != nil {
				return jobExit(130)
			}
			var closeErr websocket.CloseError
			if errors.As(err, &closeErr) && closeErr.Reason != "" {
				return errors.New(closeErr.Reason)
			}
			return fmt.Errorf("terminal connection lost: %w", err)
		}
		if kind == websocket.MessageBinary {
			c.Stdout.Write(data)
			continue
		}
		var control struct {
			Type string
			Code *int
		}
		if json.Unmarshal(data, &control) == nil && control.Type == "exit" {
			code := -1
			if control.Code != nil {
				code = *control.Code
			}
			fmt.Fprintf(c.Stderr, "%s[%s ended with exit code %d]%s", newline, t.Name, code, newline)
			if code != 0 {
				if code < 0 {
					code = 1
				}
				return jobExit(code)
			}
			return nil
		}
	}
}
