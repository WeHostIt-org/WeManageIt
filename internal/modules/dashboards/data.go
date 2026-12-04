package dashboards

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
)

// Data is what a dashboard's widgets show: each API read once, however
// many widgets use it, and which reads each widget uses.
type Data struct {
	Keys    map[string]Result   `json:"keys"`
	Widgets map[string][]string `json:"widgets"`
	At      time.Time           `json:"at"`
}

// Result is one API read, made as the viewer: its status, and its data or
// the error it answered with.
type Result struct {
	Status int             `json:"status"`
	Data   json.RawMessage `json:"data,omitempty"`
	Error  string          `json:"error,omitempty"`
}

const (
	maxResult   = 4 << 20
	readTimeout = 15 * time.Second
	parallel    = 6
)

// collect gathers the reads the widgets need, without duplicates.
func collect(widgets []Widget) ([]string, map[string][]string) {
	byWidget := map[string][]string{}
	seen := map[string]bool{}
	keys := []string{}
	for _, w := range widgets {
		k := keysOf(w)
		byWidget[w.ID] = k
		for _, key := range k {
			if !seen[key] {
				seen[key] = true
				keys = append(keys, key)
			}
		}
	}
	sort.Strings(keys)
	return keys, byWidget
}

// capture keeps a handler's answer.
type capture struct {
	header http.Header
	code   int
	body   bytes.Buffer
	over   bool
}

func (c *capture) Header() http.Header { return c.header }
func (c *capture) WriteHeader(code int) {
	if c.code == 0 {
		c.code = code
	}
}
func (c *capture) Write(b []byte) (int, error) {
	if c.code == 0 {
		c.code = 200
	}
	if c.body.Len()+len(b) > maxResult {
		c.over = true
		return len(b), nil
	}
	return c.body.Write(b)
}

// read makes one API read through the full middleware chain with the
// original request's credentials, so it is authenticated, authorized and
// filtered exactly as if the browser had asked for it.
func (m *Module) read1(ctx context.Context, original *http.Request, path string) Result {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return Result{Status: 400, Error: "Invalid read"}
	}
	for _, key := range []string{"Authorization", "Cookie", "User-Agent", "Accept-Language"} {
		if v := original.Header.Get(key); v != "" {
			req.Header.Set(key, v)
		}
	}
	req.Header.Set("X-WMI-Request", "1")
	req.RemoteAddr = original.RemoteAddr
	req.Host = original.Host
	req.TLS = original.TLS
	c := &capture{header: http.Header{}}
	m.API.ServeHTTP(c, req)
	if c.code == 0 {
		c.code = 200
	}
	if c.over {
		return Result{Status: 502, Error: "The answer was larger than 4 MiB"}
	}
	if c.code >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(c.body.Bytes(), &e)
		if e.Error == "" {
			e.Error = http.StatusText(c.code)
		}
		return Result{Status: c.code, Error: e.Error}
	}
	if !json.Valid(c.body.Bytes()) {
		return Result{Status: 502, Error: "The answer was not JSON"}
	}
	return Result{Status: c.code, Data: json.RawMessage(bytes.Clone(c.body.Bytes()))}
}

// resolve reads every key, a few at a time.
func (m *Module) resolve(r *http.Request, widgets []Widget) Data {
	keys, byWidget := collect(widgets)
	out := Data{Keys: map[string]Result{}, Widgets: byWidget, At: time.Now().UTC()}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, parallel)
	for _, key := range keys {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			res := m.read1(r.Context(), r, key)
			mu.Lock()
			out.Keys[key] = res
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// data answers GET /api/dashboards/{id}/data for a saved dashboard, or
// GET /api/dashboards/data?type=&config= for one widget being set up.
func (m *Module) data(w http.ResponseWriter, r *http.Request) {
	if m.API == nil {
		platform.Error(w, 503, "Widget data is not available")
		return
	}
	var widgets []Widget
	if id := r.PathValue("id"); id != "" {
		d, _, err := m.find(r.Context(), platform.CurrentUser(r), id)
		if err != nil {
			platform.Error(w, 404, "Dashboard not found")
			return
		}
		widgets = d.Widgets
		if only := r.URL.Query().Get("widgets"); only != "" {
			keep := map[string]bool{}
			for _, id := range strings.Split(only, ",") {
				keep[id] = true
			}
			kept := []Widget{}
			for _, w := range widgets {
				if keep[w.ID] {
					kept = append(kept, w)
				}
			}
			widgets = kept
		}
	} else {
		q := r.URL.Query()
		wd := Widget{ID: "preview", Type: q.Get("type")}
		if c := q.Get("config"); c != "" {
			if len(c) > 16<<10 {
				platform.Error(w, 400, "Widget settings hold up to 16 KiB here")
				return
			}
			wd.Config = json.RawMessage(c)
		}
		if err := checkWidget(&wd, false); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if err := m.servedFor([]Widget{wd}, nil); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		widgets = []Widget{wd}
	}
	platform.JSON(w, 200, m.resolve(r, widgets))
}
