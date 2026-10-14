package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/coder/websocket"
)

// Kubernetes exec over WebSocket. Each message starts with a channel byte:
// 0 stdin, 1 stdout, 2 stderr, 3 the final status, 4 resize, and in v5 255
// closes a channel. With a TTY, stderr is merged into stdout.

const (
	kubeV5 = "v5.channel.k8s.io"
	kubeV4 = "v4.channel.k8s.io"
)

type kubeSession struct {
	conn   *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	buf    []byte
	code   int
	err    error
	done   bool
}

// KubeExec opens an exec session in a pod's container. url is the exec
// endpoint (wss://…/api/v1/namespaces/<ns>/pods/<pod>/exec?…) and header
// carries the credentials and any impersonation.
func KubeExec(ctx context.Context, client *http.Client, url string, header http.Header) (Session, error) {
	conn, res, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: client, HTTPHeader: header, Subprotocols: []string{kubeV5, kubeV4}})
	if err != nil {
		if res != nil {
			body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
			var status struct{ Message string }
			if json.Unmarshal(body, &status) == nil && status.Message != "" {
				return nil, errors.New("Kubernetes: " + status.Message)
			}
			return nil, errors.New("Kubernetes refused the session: " + res.Status)
		}
		return nil, err
	}
	conn.SetReadLimit(4 << 20)
	sctx, cancel := context.WithCancel(context.Background())
	return &kubeSession{conn: conn, ctx: sctx, cancel: cancel, code: -1}, nil
}

// Read returns output, then io.EOF once the process ended.
func (k *kubeSession) Read(p []byte) (int, error) {
	for {
		k.mu.Lock()
		if len(k.buf) > 0 {
			n := copy(p, k.buf)
			k.buf = k.buf[n:]
			k.mu.Unlock()
			return n, nil
		}
		if k.done {
			err := k.err
			k.mu.Unlock()
			if err == nil {
				err = io.EOF
			}
			return 0, err
		}
		k.mu.Unlock()
		_, data, err := k.conn.Read(k.ctx)
		if err != nil {
			k.finish(-1, nil)
			continue
		}
		if len(data) == 0 {
			continue
		}
		switch data[0] {
		case 1, 2:
			k.mu.Lock()
			k.buf = append(k.buf, data[1:]...)
			k.mu.Unlock()
		case 3:
			k.finish(exitCode(data[1:]), nil)
		}
	}
}

func (k *kubeSession) finish(code int, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.done {
		return
	}
	k.done, k.err = true, err
	if code >= 0 {
		k.code = code
	}
}

// exitCode reads the final status: Success is 0; a failure names its exit
// code among its causes.
func exitCode(raw []byte) int {
	var s struct {
		Status  string `json:"status"`
		Details struct {
			Causes []struct{ Reason, Message string } `json:"causes"`
		} `json:"details"`
	}
	if json.Unmarshal(raw, &s) != nil {
		return -1
	}
	if s.Status == "Success" {
		return 0
	}
	for _, c := range s.Details.Causes {
		if c.Reason == "ExitCode" {
			if n, err := strconv.Atoi(strings.TrimSpace(c.Message)); err == nil {
				return n
			}
		}
	}
	return 1
}

func (k *kubeSession) Write(p []byte) (int, error) {
	msg := append([]byte{0}, p...)
	if err := k.conn.Write(k.ctx, websocket.MessageBinary, msg); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (k *kubeSession) Resize(cols, rows int) error {
	b, _ := json.Marshal(map[string]int{"Width": cols, "Height": rows})
	return k.conn.Write(k.ctx, websocket.MessageBinary, append([]byte{4}, b...))
}

func (k *kubeSession) Close() error {
	k.cancel()
	return k.conn.Close(websocket.StatusNormalClosure, "")
}

func (k *kubeSession) ExitCode() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.code
}
