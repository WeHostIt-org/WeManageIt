package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// dockerError is an answer from Docker other than 2xx, with its message.
type dockerError struct {
	Status  int
	Message string
}

func (e *dockerError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("Docker answered HTTP %d", e.Status)
	}
	return e.Message
}

// notFound reports whether Docker answered 404.
func notFound(err error) bool {
	var d *dockerError
	return errors.As(err, &d) && d.Status == 404
}

// dockerJSON sends a request to Docker with body as JSON (when not nil)
// and decodes a 2xx answer into out (when not nil).
func (c *Client) dockerJSON(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.docker.Do(req)
	if err != nil {
		return errors.New("Could not reach Docker: " + err.Error())
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		var msg struct{ Message string }
		_ = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&msg)
		return &dockerError{Status: res.StatusCode, Message: msg.Message}
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<20))
		return nil
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(out); err != nil {
		return fmt.Errorf("Invalid answer from Docker to %s %s", method, strings.SplitN(path, "?", 2)[0])
	}
	return nil
}

// dockerStream sends a request to Docker and returns the answer's body
// for the caller to read and close; for image exports.
func (c *Client) dockerStream(ctx context.Context, method, path string, body io.Reader, contentType string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.docker.Do(req)
	if err != nil {
		return nil, errors.New("Could not reach Docker: " + err.Error())
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		defer res.Body.Close()
		var msg struct{ Message string }
		_ = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&msg)
		return nil, &dockerError{Status: res.StatusCode, Message: msg.Message}
	}
	return res.Body, nil
}

// containerInspect is the part of docker inspect a capture reads; Raw is
// the whole document, kept in the manifest.
type containerInspect struct {
	ID    string `json:"Id"`
	Name  string
	Image string
	State struct {
		Running, Paused bool
		Status          string
		ExitCode        int
		Health          *struct{ Status string }
	}
	Config struct {
		Image  string
		Labels map[string]string
	}
	Mounts []struct {
		Type, Name, Source, Destination, Driver string
		RW                                      bool
	}
	NetworkSettings struct {
		Networks map[string]json.RawMessage
	}
	HostConfig struct {
		NetworkMode  string
		PortBindings map[string][]struct{ HostIP, HostPort string }
	}
	Raw json.RawMessage `json:"-"`
}

func (c *Client) inspectContainer(ctx context.Context, name string) (*containerInspect, error) {
	var raw json.RawMessage
	if err := c.dockerJSON(ctx, "GET", "/containers/"+url.PathEscape(name)+"/json", nil, &raw); err != nil {
		if notFound(err) {
			return nil, errors.New("No container named " + name + " on this server")
		}
		return nil, err
	}
	ct := &containerInspect{}
	if json.Unmarshal(raw, ct) != nil {
		return nil, errors.New("Invalid container from Docker")
	}
	ct.Raw = raw
	ct.Name = strings.TrimPrefix(ct.Name, "/")
	return ct, nil
}

// dockerExec runs cmd inside a running container, writing its output to
// out, and returns its exit code.
func (c *Client) dockerExec(ctx context.Context, id string, cmd, env []string, out io.Writer) (int, error) {
	var created struct {
		ID string `json:"Id"`
	}
	if err := c.dockerJSON(ctx, "POST", "/containers/"+url.PathEscape(id)+"/exec", map[string]any{"Cmd": cmd, "Env": env, "AttachStdout": true, "AttachStderr": true}, &created); err != nil {
		return -1, err
	}
	stream, err := c.dockerStream(ctx, "POST", "/exec/"+created.ID+"/start", strings.NewReader(`{"Detach":false,"Tty":false}`), "application/json")
	if err != nil {
		return -1, err
	}
	err = demux(stream, out)
	stream.Close()
	if ctx.Err() != nil {
		return -1, ctx.Err()
	}
	if err != nil {
		return -1, err
	}
	var state struct {
		ExitCode int
		Running  bool
	}
	if err = c.dockerJSON(ctx, "GET", "/exec/"+created.ID+"/json", nil, &state); err != nil {
		return -1, err
	}
	return state.ExitCode, nil
}

// demux copies Docker's multiplexed stdout and stderr stream to out.
func demux(r io.Reader, out io.Writer) error {
	header := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, header); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		n := binary.BigEndian.Uint32(header[4:])
		if _, err := io.CopyN(out, r, int64(n)); err != nil {
			return err
		}
	}
}

// randomID is a short random hexadecimal identifier.
func randomID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
