package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// client is a minimal WeManageIt API client.
type client struct {
	base string
	key  string
	http *http.Client
}

// apiError is an error response from WeManageIt.
type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("WeManageIt returned %d: %s", e.Status, e.Message)
}

func notFound(err error) bool {
	e, ok := err.(*apiError)
	return ok && e.Status == 404
}

func (c *client) do(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "application/json")
	if method != "GET" {
		req.Header.Set("X-WMI-Request", "1")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		var e struct{ Error string }
		_ = json.Unmarshal(data, &e)
		if e.Error == "" {
			e.Error = strings.TrimSpace(string(data))
		}
		return &apiError{res.StatusCode, e.Error}
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

type job struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Output string `json:"output"`
}

// wait follows a queued execution until it finishes.
func (c *client) wait(ctx context.Context, id string, timeout time.Duration) (job, error) {
	deadline := time.Now().Add(timeout)
	for {
		var j job
		if err := c.do(ctx, "GET", "/api/jobs/"+url.PathEscape(id), nil, &j); err != nil {
			return j, err
		}
		if j.State != "pending" && j.State != "running" {
			return j, nil
		}
		if time.Now().After(deadline) {
			return j, fmt.Errorf("execution %s did not finish within %s", id, timeout)
		}
		select {
		case <-ctx.Done():
			return j, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
