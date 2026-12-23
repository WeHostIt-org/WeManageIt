package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
)

// Limits on a proxy log read.
const (
	proxyLogRead   = 4 << 20
	proxyMaxEvents = 500
)

// proxyLogFiles are where a Traefik access log is looked for when Core
// names none, in order.
var proxyLogFiles = []string{"var/log/traefik/access.log", "var/log/traefik/access.json", "var/log/traefik.log", "opt/traefik/logs/access.log"}

// proxyContainer is a running container that may hold the proxy's log.
type proxyContainer struct {
	ID, Name, Image string
}

// proxySources is how a proxy log read reaches the host; tests replace it.
type proxySources struct {
	// root is the host root, "" when the agent cannot read the host.
	root string
	// containers lists running containers (nil without Docker).
	containers func(ctx context.Context) ([]proxyContainer, error)
	// logs reads a container's output since a time, at most max bytes, as
	// lines prefixed with Docker's RFC 3339 timestamp.
	logs func(ctx context.Context, id string, since time.Time, max int) ([]string, error)
	now  func() time.Time
	// pages collects page views instead of counts, when set.
	pages *proxyPages
}

// proxyLog answers a ProxyLogTask.
func (c *Client) proxyLog(ctx context.Context, task agentprotocol.Task) agentprotocol.ProxyLog {
	var in agentprotocol.ProxyLogRequest
	if len(task.Body) > 0 && (len(task.Body) > 64<<10 || json.Unmarshal(task.Body, &in) != nil) {
		return emptyProxyLog(agentprotocol.ProxyError, "Invalid request")
	}
	h := proxySources{root: c.config.HostRoot, now: time.Now}
	if c.docker != nil {
		h.containers = func(ctx context.Context) ([]proxyContainer, error) {
			var list []struct {
				ID    string `json:"Id"`
				Names []string
				Image string
			}
			if err := c.dockerJSON(ctx, "GET", "/containers/json", nil, &list); err != nil {
				return nil, err
			}
			out := make([]proxyContainer, 0, len(list))
			for _, ct := range list {
				name := ""
				if len(ct.Names) > 0 {
					name = strings.TrimPrefix(ct.Names[0], "/")
				}
				out = append(out, proxyContainer{ID: ct.ID, Name: name, Image: ct.Image})
			}
			return out, nil
		}
		h.logs = c.containerLogLines
	}
	return readProxyLog(ctx, h, in)
}

// containerLogLines reads a container's stdout and stderr since a time,
// without following, at most max bytes.
func (c *Client) containerLogLines(ctx context.Context, id string, since time.Time, max int) ([]string, error) {
	tty := false
	if ct, err := c.inspectContainer(ctx, id); err == nil {
		var raw struct{ Config struct{ Tty bool } }
		_ = json.Unmarshal(ct.Raw, &raw)
		tty = raw.Config.Tty
	}
	ns := since.UnixNano()
	q := fmt.Sprintf("stdout=1&stderr=1&timestamps=1&since=%d.%09d", ns/1e9, ns%1e9)
	body, err := c.dockerStream(ctx, "GET", "/containers/"+url.PathEscape(id)+"/logs?"+q, nil, "")
	if err != nil {
		return nil, err
	}
	defer body.Close()
	r := io.LimitReader(body, int64(max))
	var lines []string
	if tty {
		scanLines(r, func(l string) { lines = append(lines, l) })
	} else {
		readMultiplexed(r, func(_, l string) { lines = append(lines, l) })
	}
	return lines, nil
}

func emptyProxyLog(state, msg string) agentprotocol.ProxyLog {
	return agentprotocol.ProxyLog{State: state, Message: msg, Minutes: []agentprotocol.ProxyMinute{}, Top: []agentprotocol.ProxyTop{}, Events: []agentprotocol.ProxyRequest{}, CheckedAt: time.Now().UTC()}
}

// imageIs reports whether a container image's repository ends in name
// ("traefik", "fosrl/pangolin"), whatever its registry and tag.
func imageIs(image, name string) bool {
	image = strings.ToLower(image)
	if i := strings.LastIndexByte(image, '@'); i >= 0 {
		image = image[:i]
	}
	if i := strings.LastIndexByte(image, ':'); i > strings.LastIndexByte(image, '/') {
		image = image[:i]
	}
	return image == name || strings.HasSuffix(image, "/"+name)
}

// readProxyLog reads the access log from where the cursor says, aggregates
// it and returns the counts.
func readProxyLog(ctx context.Context, h proxySources, in agentprotocol.ProxyLogRequest) agentprotocol.ProxyLog {
	start := h.now()
	if len(in.Hosts) > 500 || len(in.Query) > 500 {
		return emptyProxyLog(agentprotocol.ProxyError, "Invalid request")
	}
	h.pages = newProxyPages(in)
	max := in.MaxEvents
	if max <= 0 || max > proxyMaxEvents {
		max = proxyMaxEvents
	}
	var containers []proxyContainer
	if h.containers != nil {
		containers, _ = h.containers(ctx)
	}
	pangolin := false
	var traefik *proxyContainer
	for i, ct := range containers {
		if imageIs(ct.Image, "fosrl/pangolin") {
			pangolin = true
		}
		if traefik == nil && imageIs(ct.Image, "traefik") {
			traefik = &containers[i]
		}
	}
	var res agentprotocol.ProxyLog
	switch {
	case in.Path != "":
		if !agentprotocol.ValidProxyLogPath(in.Path) {
			res = emptyProxyLog(agentprotocol.ProxyError, "The access log path is not one the agent reads")
			break
		}
		if h.root == "" {
			res = emptyProxyLog(agentprotocol.ProxyUnavailable, "Start the agent with -host-root to read an access log file")
			break
		}
		res = readProxyFile(h, strings.TrimPrefix(in.Path, "/"), in.Cursor, max)
	default:
		file := ""
		if h.root != "" {
			for _, f := range proxyLogFiles {
				if st, err := os.Lstat(filepath.Join(h.root, filepath.FromSlash(f))); err == nil && st.Mode().IsRegular() {
					file = f
					break
				}
			}
		}
		switch {
		case file != "":
			res = readProxyFile(h, file, in.Cursor, max)
		case traefik != nil && h.logs != nil:
			res = readProxyContainer(ctx, h, *traefik, in.Cursor, max)
		default:
			res = emptyProxyLog(agentprotocol.ProxyNotFound, "No Traefik access log found: no running Traefik container and none of the usual files")
		}
	}
	res.Pangolin = pangolin
	res.CheckedAt = h.now().UTC()
	res.TookMillis = h.now().Sub(start).Milliseconds()
	return res
}

var errLinked = errors.New("not a regular file, or reached by a link")

// openUnlinked opens a regular file below root without following a link on
// the way: whoever may write below a log directory must not choose which
// file of the host is read. Each step is checked against what was opened,
// so a directory swapped for a link in between is noticed.
func openUnlinked(root, rel string) (*os.File, error) {
	at, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { at.Close() }()
	parts := strings.Split(rel, "/")
	for i, name := range parts {
		want, err := at.Lstat(name)
		if err != nil {
			return nil, err
		}
		if i == len(parts)-1 {
			if !want.Mode().IsRegular() {
				return nil, errLinked
			}
			f, err := at.Open(name)
			if err != nil {
				return nil, err
			}
			if got, err := f.Stat(); err != nil || !os.SameFile(want, got) {
				f.Close()
				return nil, errLinked
			}
			return f, nil
		}
		if !want.IsDir() {
			return nil, errLinked
		}
		next, err := at.OpenRoot(name)
		if err != nil {
			return nil, err
		}
		at.Close()
		at = next
		if got, err := at.Stat("."); err != nil || !os.SameFile(want, got) {
			return nil, errLinked
		}
	}
	return nil, errLinked
}

// readProxyFile reads new lines of a file below the host root from the
// cursor "file|<path>|<inode>|<offset>". The file must be a regular file,
// and neither it nor a directory on the way to it a link.
func readProxyFile(h proxySources, rel, cursor string, max int) agentprotocol.ProxyLog {
	res := emptyProxyLog(agentprotocol.ProxyOK, "")
	res.Source = "file:/" + rel
	f, err := openUnlinked(h.root, rel)
	if errors.Is(err, errLinked) || errors.Is(err, os.ErrNotExist) {
		return emptyProxyLog(agentprotocol.ProxyNotFound, "The access log /"+rel+" is not a regular file on the host, or a link leads to it")
	}
	if err != nil {
		return emptyProxyLog(agentprotocol.ProxyError, "The access log /"+rel+" could not be opened")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return emptyProxyLog(agentprotocol.ProxyError, "The access log /"+rel+" could not be read")
	}
	ino, _ := fileInode(st)
	inode := strconv.FormatUint(ino, 10)
	size := st.Size()
	offset := size
	parts := strings.Split(cursor, "|")
	if len(parts) == 4 && parts[0] == "file" && parts[1] == rel {
		if parts[2] == inode {
			if n, err := strconv.ParseInt(parts[3], 10, 64); err == nil && n <= size {
				offset = n
			}
		} else {
			// Rotated: the new file from its start.
			offset = 0
		}
	}
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		return emptyProxyLog(agentprotocol.ProxyError, "The access log /"+rel+" could not be read")
	}
	buf, _ := io.ReadAll(io.LimitReader(f, proxyLogRead))
	if i := bytes.LastIndexByte(buf, '\n'); i >= 0 {
		buf = buf[:i+1]
	} else if len(buf) < proxyLogRead {
		buf = nil // the line is still being written
	}
	res.Cursor = "file|" + rel + "|" + inode + "|" + strconv.FormatInt(offset+int64(len(buf)), 10)
	g := newProxyAgg()
	g.pages = h.pages
	now := h.now()
	for _, line := range strings.Split(string(buf), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if a, format, ok := parseAccessLine(line); ok {
			res.Format = format
			g.add(a, now)
		} else {
			res.Unparsed++
		}
	}
	g.result(&res, max)
	return res
}

// readProxyContainer reads a container's output since the cursor
// "container|<id>|<unix nanoseconds of the last line>"; the first read
// starts now.
func readProxyContainer(ctx context.Context, h proxySources, ct proxyContainer, cursor string, max int) agentprotocol.ProxyLog {
	res := emptyProxyLog(agentprotocol.ProxyOK, "")
	res.Source = "container:" + ct.Name
	now := h.now()
	last := now.UnixNano()
	parts := strings.Split(cursor, "|")
	if len(parts) == 3 && parts[0] == "container" && parts[1] == ct.ID {
		if n, err := strconv.ParseInt(parts[2], 10, 64); err == nil && n > 0 {
			last = n
		}
	}
	lines, err := h.logs(ctx, ct.ID, time.Unix(0, last), proxyLogRead)
	if err != nil {
		return emptyProxyLog(agentprotocol.ProxyError, "Reading the output of container "+ct.Name+" failed")
	}
	g := newProxyAgg()
	g.pages = h.pages
	next := last
	for _, line := range lines {
		ts, text, ok := strings.Cut(line, " ")
		t, err := time.Parse(time.RFC3339Nano, ts)
		if !ok || err != nil {
			continue
		}
		if t.UnixNano() <= last {
			// since is inclusive: already read.
			continue
		}
		if t.UnixNano() > next {
			next = t.UnixNano()
		}
		if a, format, ok := parseAccessLine(text); ok {
			res.Format = format
			g.add(a, t)
		} else {
			// Traefik's own log lines share its output; they are not counted.
			res.Unparsed++
		}
	}
	res.Cursor = "container|" + ct.ID + "|" + strconv.FormatInt(next, 10)
	g.result(&res, max)
	return res
}
