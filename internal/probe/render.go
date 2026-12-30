package probe

// Render drives a remote headless browser (the Renderer add-on) to draw one
// of Core's own pages as a PNG or PDF. The browser may fetch nothing but
// Core: every request it makes is held (Fetch.requestPaused) and goes on
// only when it is for Core's origin, or inline data; anything else fails
// as blocked. The credential Core gives for the job is added to Core's
// requests here, so the page itself never holds it.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

// RenderOptions describe one render.
type RenderOptions struct {
	// Browser is the remote browser's DevTools address (ws://, or http://
	// for its /json/version).
	Browser string
	// PageURL is the page to draw; it must be on CoreOrigin.
	PageURL string
	// CoreOrigin is the only origin the browser may fetch from
	// (scheme://host[:port]).
	CoreOrigin string
	// Header is added to requests for CoreOrigin only (the job's credential).
	Header, HeaderValue string
	// Format is png or pdf; Width and Height are CSS pixels.
	Format        string
	Width, Height int
	// MaxBytes bounds the file.
	MaxBytes int
	// ReadyExpression is evaluated until true before the picture is taken.
	ReadyExpression string
	// HeightExpression, when set, is evaluated once the page is ready: the
	// page is then drawn that high, when that is more than Height.
	HeightExpression string
}

// ErrRenderRefused is a render whose page is not on Core's origin.
var ErrRenderRefused = errors.New("the renderer may load only this Core's pages")

// RenderAllowed says whether the renderer's browser may fetch raw when it
// may reach only coreOrigin: Core's own scheme, host and port, or inline
// data (data:, blob:). Every other address, scheme or host is refused.
func RenderAllowed(raw, coreOrigin string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "data", "blob":
		return true
	case "http", "https", "ws", "wss":
	default:
		return false
	}
	c, err := url.Parse(coreOrigin)
	if err != nil || c.Host == "" {
		return false
	}
	if u.User != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "ws":
		scheme = "http"
	case "wss":
		scheme = "https"
	}
	return scheme == strings.ToLower(c.Scheme) && strings.EqualFold(hostPortOf(u), hostPortOf(c))
}

func hostPortOf(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "https", "wss":
			port = "443"
		default:
			port = "80"
		}
	}
	return strings.ToLower(strings.Trim(u.Hostname(), "[]")) + ":" + port
}

// Render draws o.PageURL and returns the file.
func Render(ctx context.Context, env *Env, o RenderOptions) ([]byte, error) {
	if !RenderAllowed(o.PageURL, o.CoreOrigin) || strings.HasPrefix(o.PageURL, "data:") || strings.HasPrefix(o.PageURL, "blob:") {
		return nil, ErrRenderRefused
	}
	c, err := browserConnect(ctx, &Spec{RemoteBrowser: o.Browser}, env)
	if err != nil {
		return nil, err
	}
	defer c.close(ctx)
	// A browser context of its own: no cookies or storage shared with
	// another render.
	var bc struct {
		BrowserContextID string `json:"browserContextId"`
	}
	if err := c.call(ctx, "", "Target.createBrowserContext", map[string]any{"disposeOnDetach": true}, &bc); err != nil {
		return nil, fmt.Errorf("renderer: %w", err)
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = c.call(cctx, "", "Target.disposeBrowserContext", map[string]any{"browserContextId": bc.BrowserContextID}, nil)
	}()
	var target struct {
		TargetID string `json:"targetId"`
	}
	if err := c.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": bc.BrowserContextID}, &target); err != nil {
		return nil, fmt.Errorf("renderer: open page: %w", err)
	}
	var att struct {
		SessionID string `json:"sessionId"`
	}
	if err := c.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &att); err != nil {
		return nil, fmt.Errorf("renderer: attach: %w", err)
	}
	sess := att.SessionID
	g := &renderGuard{c: c, sess: sess, o: o}
	c.watch(sess, func(method string, params json.RawMessage) {
		if method == "Fetch.requestPaused" {
			go g.paused(ctx, params)
		}
	})
	if err := c.call(ctx, sess, "Fetch.enable", map[string]any{"patterns": []map[string]any{{"urlPattern": "*"}}}, nil); err != nil {
		return nil, fmt.Errorf("renderer: %w", err)
	}
	if err := c.call(ctx, sess, "Emulation.setDeviceMetricsOverride", map[string]any{"width": o.Width, "height": o.Height, "deviceScaleFactor": 1, "mobile": false}, nil); err != nil {
		return nil, fmt.Errorf("renderer: %w", err)
	}
	_ = c.call(ctx, sess, "Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{{"name": "prefers-reduced-motion", "value": "reduce"}}}, nil)
	var nav struct {
		ErrorText string `json:"errorText"`
	}
	if err := c.call(ctx, sess, "Page.navigate", map[string]any{"url": o.PageURL}, &nav); err != nil {
		return nil, fmt.Errorf("renderer: navigate: %w", err)
	}
	if nav.ErrorText != "" {
		return nil, fmt.Errorf("renderer: %s", nav.ErrorText)
	}
	ready := o.ReadyExpression
	if ready == "" {
		ready = "document.readyState === 'complete'"
	}
	for {
		var ev struct {
			Result struct {
				Value any `json:"value"`
			} `json:"result"`
		}
		if err := c.call(ctx, sess, "Runtime.evaluate", map[string]any{"expression": ready, "returnByValue": true}, &ev); err != nil {
			return nil, fmt.Errorf("renderer: %w", err)
		}
		if v, _ := ev.Result.Value.(bool); v {
			break
		}
		select {
		case <-ctx.Done():
			return nil, errors.New("renderer: the page did not finish in time")
		case <-time.After(200 * time.Millisecond):
		}
	}
	if o.HeightExpression != "" {
		var ev struct {
			Result struct {
				Value any `json:"value"`
			} `json:"result"`
		}
		if err := c.call(ctx, sess, "Runtime.evaluate", map[string]any{"expression": o.HeightExpression, "returnByValue": true}, &ev); err != nil {
			return nil, fmt.Errorf("renderer: %w", err)
		}
		if v, _ := ev.Result.Value.(float64); int(v) > o.Height {
			o.Height = min(int(v), 8000)
			if err := c.call(ctx, sess, "Emulation.setDeviceMetricsOverride", map[string]any{"width": o.Width, "height": o.Height, "deviceScaleFactor": 1, "mobile": false}, nil); err != nil {
				return nil, fmt.Errorf("renderer: %w", err)
			}
		}
	}
	// Let charts finish drawing.
	select {
	case <-ctx.Done():
		return nil, errors.New("renderer: the page did not finish in time")
	case <-time.After(400 * time.Millisecond):
	}
	var out struct {
		Data string `json:"data"`
	}
	if o.Format == "pdf" {
		err = c.call(ctx, sess, "Page.printToPDF", map[string]any{"printBackground": true, "preferCSSPageSize": false,
			"paperWidth": float64(o.Width) / 96, "paperHeight": float64(o.Height) / 96, "marginTop": 0, "marginBottom": 0, "marginLeft": 0, "marginRight": 0}, &out)
	} else {
		err = c.call(ctx, sess, "Page.captureScreenshot", map[string]any{"format": "png", "captureBeyondViewport": false}, &out)
	}
	if err != nil {
		return nil, fmt.Errorf("renderer: %w", err)
	}
	b, err := base64.StdEncoding.DecodeString(out.Data)
	if err != nil {
		return nil, errors.New("renderer: unreadable file")
	}
	if o.MaxBytes > 0 && len(b) > o.MaxBytes {
		return nil, fmt.Errorf("renderer: the file is larger than %d bytes", o.MaxBytes)
	}
	return b, nil
}

// renderGuard lets the page reach only Core, adding the job's credential.
type renderGuard struct {
	c    *cdpConn
	sess string
	o    RenderOptions

	mu      sync.Mutex
	blocked int
}

func (g *renderGuard) blockedCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.blocked
}

func (g *renderGuard) paused(ctx context.Context, params json.RawMessage) {
	var ev struct {
		RequestID string `json:"requestId"`
		Request   struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"request"`
	}
	if json.Unmarshal(params, &ev) != nil || ev.RequestID == "" {
		return
	}
	if !RenderAllowed(ev.Request.URL, g.o.CoreOrigin) {
		g.mu.Lock()
		g.blocked++
		g.mu.Unlock()
		_ = g.c.call(ctx, g.sess, "Fetch.failRequest", map[string]any{"requestId": ev.RequestID, "errorReason": "BlockedByClient"}, nil)
		return
	}
	headers := []map[string]string{}
	for k, v := range ev.Request.Headers {
		if strings.EqualFold(k, g.o.Header) || strings.EqualFold(k, "Cookie") || strings.EqualFold(k, "Authorization") {
			continue
		}
		headers = append(headers, map[string]string{"name": k, "value": v})
	}
	if g.o.Header != "" && !strings.HasPrefix(ev.Request.URL, "data:") && !strings.HasPrefix(ev.Request.URL, "blob:") {
		headers = append(headers, map[string]string{"name": g.o.Header, "value": g.o.HeaderValue})
	}
	_ = g.c.call(ctx, g.sess, "Fetch.continueRequest", map[string]any{"requestId": ev.RequestID, "headers": headers}, nil)
}
