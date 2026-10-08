package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// dockerExec is an exec instance with a TTY, attached through Docker's
// upgraded (hijacked) start connection.
type dockerExec struct {
	stream io.ReadWriteCloser
	client *http.Client
	base   string
	id     string
	once   sync.Once
	code   int
	coded  sync.Once
}

func dockerCall(ctx context.Context, client *http.Client, method, u string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("Cannot connect to Docker: %w", err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var msg struct{ Message string }
		_ = json.Unmarshal(data, &msg)
		if msg.Message == "" {
			msg.Message = http.StatusText(res.StatusCode)
		}
		return errors.New("Docker: " + msg.Message)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// DockerExec starts spec.Command in a running container. client must not set a
// Timeout because the attached stream lives as long as the terminal; base is
// the engine URL including any API version prefix.
func DockerExec(ctx context.Context, client *http.Client, base string, spec Spec) (Session, error) {
	if spec.Container == "" || len(spec.Command) == 0 {
		return nil, errors.New("Choose a container and command")
	}
	cols, rows := Size(spec.Cols, spec.Rows)
	var created struct{ Id string }
	err := dockerCall(ctx, client, "POST", base+"/containers/"+url.PathEscape(spec.Container)+"/exec", map[string]any{
		"AttachStdin": true, "AttachStdout": true, "AttachStderr": true, "Tty": true,
		"Cmd": spec.Command, "Env": []string{"TERM=xterm-256color"}, "ConsoleSize": []int{rows, cols},
	}, &created)
	if err != nil {
		return nil, err
	}
	if created.Id == "" {
		return nil, errors.New("Docker did not create the exec session")
	}
	// The start request must outlive ctx: the upgraded connection is the terminal.
	req, err := http.NewRequestWithContext(context.WithoutCancel(ctx), "POST", base+"/exec/"+url.PathEscape(created.Id)+"/start", bytes.NewReader([]byte(`{"Detach":false,"Tty":true}`)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "tcp")
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Cannot connect to Docker: %w", err)
	}
	stream, ok := res.Body.(io.ReadWriteCloser)
	if res.StatusCode != http.StatusSwitchingProtocols || !ok {
		defer res.Body.Close()
		var msg struct{ Message string }
		data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		_ = json.Unmarshal(data, &msg)
		if msg.Message == "" {
			msg.Message = fmt.Sprintf("the engine did not attach the terminal (HTTP %d)", res.StatusCode)
		}
		return nil, errors.New("Docker: " + msg.Message)
	}
	e := &dockerExec{stream: stream, client: client, base: base, id: created.Id, code: -1}
	_ = e.Resize(cols, rows)
	return e, nil
}

func (e *dockerExec) Read(p []byte) (int, error)  { return e.stream.Read(p) }
func (e *dockerExec) Write(p []byte) (int, error) { return e.stream.Write(p) }

func (e *dockerExec) Resize(cols, rows int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return dockerCall(ctx, e.client, "POST", fmt.Sprintf("%s/exec/%s/resize?h=%d&w=%d", e.base, url.PathEscape(e.id), rows, cols), nil, nil)
}

// Close ends the attachment. Docker has no API to kill an exec process; the
// shell receives a hangup when its terminal closes, as with a dropped SSH session.
func (e *dockerExec) Close() error {
	e.once.Do(func() { e.stream.Close() })
	return nil
}

func (e *dockerExec) ExitCode() int {
	e.coded.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for ctx.Err() == nil {
			var state struct {
				Running  bool
				ExitCode int
			}
			if dockerCall(ctx, e.client, "GET", e.base+"/exec/"+url.PathEscape(e.id)+"/json", nil, &state) != nil {
				return
			}
			if !state.Running {
				e.code = state.ExitCode
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	return e.code
}
