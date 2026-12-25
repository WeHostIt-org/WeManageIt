package server

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/statecache"
	"wemanageit/internal/platform/valkey"
)

// newStateCache is the cache of each Server's last known state
// (docs/CACHE.md): in Valkey when opts.Valkey says where it is, otherwise
// in this process (tests, and tools that build a Core without serving it).
func newStateCache(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, opts Options) (*statecache.Cache, error) {
	var schema string
	if err := db.QueryRow(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		return nil, err
	}
	c := &statecache.Cache{Prefix: "wmi:" + schema + ":", Seal: vault.Seal, Open: vault.Open}
	if opts.Valkey != nil {
		o := *opts.Valkey
		// A cache read that Valkey does not answer quickly goes live
		// instead.
		o.Timeout = time.Second
		o.Name = c.Prefix + "cache"
		c.Backend = statecache.Valkey{Client: valkey.NewPool(o, 8)}
	} else {
		c.Backend = &statecache.Memory{}
	}
	return c, nil
}

// environmentWrite is an API path under one Server.
var environmentWrite = regexp.MustCompile(`^/api/environments/([0-9a-fA-F-]{36})/`)

// stateWrites forgets a Server's cached state after every successful API
// write under /api/environments/<id>/ (container, image, volume and
// network operations and the like), so the next read shows the change;
// after other writes that may change Servers (stacks, apps, templates,
// Swarm) it refreshes the state someone is looking at.
func stateWrites(c *statecache.Cache, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		sw := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if sw.status >= 400 {
			return
		}
		if m := environmentWrite.FindStringSubmatch(r.URL.Path); m != nil {
			c.Invalidate(context.WithoutCancel(r.Context()), m[1])
			return
		}
		for _, p := range []string{"/api/stacks", "/api/apps", "/api/templates", "/api/swarm", "/api/addons", "/api/app-catalog", "/api/updates"} {
			if strings.HasPrefix(r.URL.Path, p) {
				c.RefreshLooked()
				return
			}
		}
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = 200
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// changingKinds are the executions that may change a Server's containers,
// images, volumes or networks.
var changingKinds = []string{"container", "image", "compose", "stack", "app", "template", "swarm", "volume", "network", "git", "import", "move",
	"backup", "vulnerability.remediate", "procedure", "addon", "plugin.install", "update", "action", "host"}

// stateAfterJobs forgets the cached state of the Servers an execution
// worked on once it ends; when its Servers are not known from what it
// worked on, the state someone is looking at is refreshed.
func stateAfterJobs(c *statecache.Cache, db *pgxpool.Pool, queue *jobs.Module) {
	before := queue.Ended
	queue.Ended = func(id, kind, state string) {
		if before != nil {
			before(id, kind, state)
		}
		changing := false
		for _, k := range changingKinds {
			changing = changing || strings.HasPrefix(kind, k)
		}
		if !changing {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		rows, err := db.Query(ctx, `SELECT e.id::text FROM jobs j JOIN environments e ON strpos(j.resource,e.id::text)>0 OR (e.endpoint<>'' AND strpos(j.resource,rtrim(e.endpoint,'/'))>0)
 WHERE j.id::text=$1 LIMIT 20`, id)
		if err != nil {
			return
		}
		var servers []string
		for rows.Next() {
			var s string
			if rows.Scan(&s) == nil {
				servers = append(servers, s)
			}
		}
		rows.Close()
		if len(servers) == 0 {
			c.RefreshLooked()
			return
		}
		for _, s := range servers {
			c.Invalidate(ctx, s)
		}
	}
}

// stateFromCheckin keeps what an asynchronous agent sent with its check-in.
func stateFromCheckin(c *statecache.Cache, id string, at time.Time, snapshot map[string]json.RawMessage) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if b, ok := snapshot["docker:/containers/json?all=true"]; ok {
		c.Put(ctx, id, containers.StateContainers, b, at)
	}
	if b, ok := snapshot["docker:/images/json"]; ok {
		c.Put(ctx, id, containers.StateImages, b, at)
	}
}

// statePath is the API path (without /api) a kind of a Server's state
// feeds, for its change signal.
func statePath(server, kind string) string {
	return strings.ReplaceAll(strings.TrimPrefix(containers.StatePaths[kind], "/api"), "{id}", server)
}
