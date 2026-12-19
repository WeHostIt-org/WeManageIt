package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// remote groups the Remote Access commands (docs/REMOTE-ACCESS.md, "CLI"):
// sessions, ending them, shared typing, SFTP files, port forwards and
// Teleport sessions. Core applies the same gate, policies, limits and
// audit to each as to the web interface.
func (c *CLI) remote(ctx context.Context, args []string) error {
	usage := usageError(`usage: wmi remote <command>
  sessions [--live] [--json]               list sessions
  end <session> [--reason TEXT]            end a live session (administrators)
  share <session> <user-id>                let a person type in your session
  unshare <session> <user-id>              take typing back
  files <connection> ls [PATH]             list a folder over SFTP
  files <connection> get <PATH> [-o FILE]  download a file
  files <connection> put <FILE> <PATH> [--overwrite]
  files <connection> mkdir <PATH>
  forward <connection> [--listen ADDR]     forward a local port (needs an approved request)
  wake <connection>                        wake the connection's host with Wake-on-LAN
  teleport [--live] [--json]               list Teleport sessions (platform administrators)`)
	if len(args) == 0 {
		return usage
	}
	switch args[0] {
	case "sessions":
		return c.remoteSessions(ctx, args[1:])
	case "end":
		return c.remoteEnd(ctx, args[1:])
	case "share", "unshare":
		return c.remoteShare(ctx, args[0] == "share", args[1:])
	case "files":
		return c.remoteFiles(ctx, args[1:])
	case "forward":
		return c.remoteForward(ctx, args[1:])
	case "teleport":
		return c.teleportSessions(ctx, args[1:])
	case "wake":
		return c.remoteWake(ctx, args[1:])
	}
	return usage
}

// remoteWake sends a Wake-on-LAN packet for a connection's host through
// its server's agent.
func (c *CLI) remoteWake(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return usageError("usage: wmi remote wake <connection>")
	}
	list, err := c.remoteConnections(ctx)
	if err != nil {
		return err
	}
	conn, err := resolve(list, args[0], "connection", func(r remoteConnection) (string, string) { return r.ID, r.Name })
	if err != nil {
		return err
	}
	var out struct {
		Sent []string `json:"sent"`
	}
	if err := c.api(ctx, "POST", "/api/remote/connections/"+url.PathEscape(conn.ID)+"/wake", nil, &out); err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "Wake-on-LAN packet sent on %s\n", strings.Join(out.Sent, ", "))
	return nil
}

func (c *CLI) remoteEnd(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("remote end", flag.ContinueOnError)
	reason := fs.String("reason", "", "reason, kept with the session and its audit entry")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi remote end <session> [--reason TEXT]")
	}
	if err := c.api(ctx, "POST", "/api/remote/sessions/"+url.PathEscape(rest[0])+"/terminate", map[string]string{"reason": *reason}, nil); err != nil {
		return err
	}
	fmt.Fprintln(c.Stdout, "Session ended")
	return nil
}

func (c *CLI) remoteShare(ctx context.Context, share bool, args []string) error {
	if len(args) != 2 {
		return usageError("usage: wmi remote share|unshare <session> <user-id>")
	}
	p := "/api/remote/sessions/" + url.PathEscape(args[0]) + "/typists"
	if share {
		if err := c.api(ctx, "POST", p, map[string]string{"userId": args[1]}, nil); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, "They may type in the session now")
		return nil
	}
	if err := c.api(ctx, "DELETE", p+"/"+url.PathEscape(args[1]), nil, nil); err != nil {
		return err
	}
	fmt.Fprintln(c.Stdout, "They may no longer type in the session")
	return nil
}

// openService opens a files or forward session of a connection and waits
// until it runs; done closes it.
func (c *CLI) openService(ctx context.Context, name, protocol string) (terminalInfo, func(), error) {
	list, err := c.remoteConnections(ctx)
	if err != nil {
		return terminalInfo{}, nil, err
	}
	conn, err := resolve(list, name, "connection", func(r remoteConnection) (string, string) { return r.ID, r.Name })
	if err != nil {
		return terminalInfo{}, nil, err
	}
	if conn.Protocol != protocol {
		return terminalInfo{}, nil, usageError(fmt.Sprintf("%s is an %s connection, not %s", conn.Name, strings.ToUpper(conn.Protocol), map[string]string{"sftp": "SFTP", "tcp": "a port forward"}[protocol]))
	}
	if !conn.Launchable {
		return terminalInfo{}, nil, usageError(conn.Reason)
	}
	t, err := c.openTerminal(ctx, map[string]any{"connectionId": conn.ID, "environmentId": conn.EnvironmentID, "target": "server"})
	if err != nil {
		return terminalInfo{}, nil, err
	}
	done := func() {
		closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		_ = c.api(closing, "DELETE", "/api/terminals/"+url.PathEscape(t.ID), nil, nil)
	}
	deadline := time.Now().Add(60 * time.Second)
	for t.State == "starting" && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			done()
			return t, nil, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
		if err := c.api(ctx, "GET", "/api/terminals/"+url.PathEscape(t.ID), nil, &t); err != nil {
			done()
			return t, nil, err
		}
	}
	if t.State != "running" {
		done()
		return t, nil, errors.New("the session did not start")
	}
	return t, done, nil
}

type fileEntry struct {
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	Dir      bool      `json:"dir"`
	Size     int64     `json:"size"`
	Mode     string    `json:"mode"`
	Modified time.Time `json:"modified"`
}

func (c *CLI) remoteFiles(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("remote files", flag.ContinueOnError)
	out := fs.String("o", "", "output file for get")
	overwrite := fs.Bool("overwrite", false, "replace an existing file for put")
	asJSON := fs.Bool("json", false, "print JSON for ls")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) < 2 {
		return usageError("usage: wmi remote files <connection> ls|get|put|mkdir ...")
	}
	op, operands := rest[1], rest[2:]
	want := map[string]int{"ls": -1, "get": 1, "put": 2, "mkdir": 1}
	n, known := want[op]
	if !known || n >= 0 && len(operands) != n || n < 0 && len(operands) > 1 {
		return usageError("usage: wmi remote files <connection> ls [PATH] | get <PATH> [-o FILE] | put <FILE> <PATH> [--overwrite] | mkdir <PATH>")
	}
	t, done, err := c.openService(ctx, rest[0], "sftp")
	if err != nil {
		return err
	}
	defer done()
	base := "/api/remote/files/" + url.PathEscape(t.ID)
	switch op {
	case "ls":
		q := ""
		if len(operands) == 1 {
			q = "?path=" + url.QueryEscape(operands[0])
		}
		var list struct {
			Path    string      `json:"path"`
			Entries []fileEntry `json:"entries"`
		}
		if err := c.api(ctx, "GET", base+q, nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, e := range list.Entries {
			size := fmt.Sprint(e.Size)
			if e.Dir {
				size = "folder"
			}
			rows = append(rows, []string{e.Mode, size, e.Modified.Local().Format("2006-01-02 15:04"), e.Name})
		}
		fmt.Fprintln(c.Stdout, list.Path)
		c.table("MODE\tSIZE\tMODIFIED\tNAME", rows)
		return nil
	case "mkdir":
		if err := c.api(ctx, "POST", base+"/folders", map[string]string{"path": operands[0]}, nil); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, "Folder made")
		return nil
	case "get":
		name := *out
		if name == "" {
			name = path.Base(operands[0])
		}
		res, err := c.raw(ctx, "GET", base+"/download?path="+url.QueryEscape(operands[0]), nil, 0)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		tmp := name + ".part"
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		n, err := io.Copy(f, res.Body)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(tmp)
			return err
		}
		if err := os.Rename(tmp, name); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Saved %s (%d bytes)\n", name, n)
		return nil
	default: // put
		f, err := os.Open(operands[0])
		if err != nil {
			return err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return err
		}
		q := "?path=" + url.QueryEscape(operands[1])
		if *overwrite {
			q += "&overwrite=true"
		}
		res, err := c.raw(ctx, "PUT", base+"/upload"+q, f, st.Size())
		if err != nil {
			return err
		}
		defer res.Body.Close()
		var r struct {
			Bytes  int64  `json:"bytes"`
			SHA256 string `json:"sha256"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&r)
		fmt.Fprintf(c.Stdout, "Uploaded %d bytes, SHA-256 %s\n", r.Bytes, r.SHA256)
		return nil
	}
}

// raw sends a request whose body or response is a file, without a time
// limit on the transfer.
func (c *CLI) raw(ctx context.Context, method, p string, body io.Reader, size int64) (*http.Response, error) {
	cfg, err := c.target()
	if err != nil {
		return nil, err
	}
	client, err := c.client()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, cfg.URL+p, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.ContentLength = size
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Key)
	req.Header.Set("User-Agent", "wmi-cli")
	if method != http.MethodGet {
		req.Header.Set("X-WMI-Request", "1")
	}
	long := *client
	long.Timeout = 0
	res, err := long.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 {
		defer res.Body.Close()
		var e struct{ Error string }
		b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
		if json.Unmarshal(b, &e) != nil || e.Error == "" {
			e.Error = strings.TrimSpace(string(b))
		}
		return nil, &APIError{Status: res.StatusCode, Message: e.Error}
	}
	return res, nil
}

// remoteForward listens on a local address (loopback by default) and
// carries each connection to the forward's host through Core.
func (c *CLI) remoteForward(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("remote forward", flag.ContinueOnError)
	listen := fs.String("listen", "127.0.0.1:0", "local address to listen on")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi remote forward <connection> [--listen 127.0.0.1:PORT]")
	}
	host, _, err := net.SplitHostPort(*listen)
	if err != nil {
		return usageError("give --listen as an address and port, for example 127.0.0.1:15432")
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		// The forward is for the person who asked: never shared on a
		// network. Only an IP literal: a name could resolve elsewhere.
		return usageError("listen on a loopback IP address only, such as 127.0.0.1 or [::1]")
	}
	cfg, err := c.target()
	if err != nil {
		return err
	}
	client, err := c.client()
	if err != nil {
		return err
	}
	t, done, err := c.openService(ctx, rest[0], "tcp")
	if err != nil {
		return err
	}
	defer done()
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	defer ln.Close()
	fmt.Fprintf(c.Stdout, "Forwarding %s; press Ctrl+C to stop\n", ln.Addr())
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	wsURL := cfg.URL + "/api/remote/forwards/" + url.PathEscape(t.ID) + "/connect"
	for {
		local, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go func() {
			defer local.Close()
			conn, res, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
				HTTPClient:   &http.Client{Transport: client.Transport},
				HTTPHeader:   http.Header{"Authorization": {"Bearer " + cfg.Key}, "User-Agent": {"wmi-cli"}},
				Subprotocols: []string{"wmi.forward.v1"},
			})
			if err != nil {
				msg := err.Error()
				if res != nil {
					msg = res.Status
				}
				fmt.Fprintf(c.Stderr, "connection refused: %s\n", msg)
				return
			}
			defer conn.CloseNow()
			nc := websocket.NetConn(ctx, conn, websocket.MessageBinary)
			go func() {
				_, _ = io.Copy(nc, local)
				nc.Close()
			}()
			_, _ = io.Copy(local, nc)
		}()
	}
}

func (c *CLI) teleportSessions(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("remote teleport", flag.ContinueOnError)
	live := fs.Bool("live", false, "only live sessions")
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	p := "/api/remote/teleport-sessions"
	if *live {
		p += "?state=live"
	}
	var list []struct {
		ID         string     `json:"id"`
		User       string     `json:"user"`
		Login      string     `json:"login"`
		Node       string     `json:"node"`
		Cluster    string     `json:"cluster"`
		Connection string     `json:"connectionName"`
		StartedAt  time.Time  `json:"startedAt"`
		EndedAt    *time.Time `json:"endedAt"`
	}
	if err := c.api(ctx, "GET", p, nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, s := range list {
		state := "live"
		if s.EndedAt != nil {
			state = "ended"
		}
		rows = append(rows, []string{s.Connection, s.User, s.Login + "@" + s.Node, state, s.StartedAt.Local().Format("2006-01-02 15:04"), s.ID})
	}
	c.table("CLUSTER\tUSER\tTARGET\tSTATE\tSTARTED\tID", rows)
	return nil
}
