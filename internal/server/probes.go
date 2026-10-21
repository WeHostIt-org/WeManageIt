package server

import (
	"context"
	"fmt"
	"mime"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/replicas"
	"wemanageit/internal/modules/schedules"
	"wemanageit/internal/platform"
	"wemanageit/internal/version"
)

// Check is one readiness check: ok, how long it took or how stale it is,
// and what to do when it fails.
type Check struct {
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Action string `json:"action,omitempty"`
}

// Readiness is whether Core can serve and run work: the database answers,
// the jobs dispatcher is running, and schedules are polled.
type Readiness struct {
	Status  string           `json:"status"`
	Version string           `json:"version"`
	Checks  map[string]Check `json:"checks"`
}

// probes registers /livez (the process serves HTTP) and /readyz (it can
// do its work), for container and Kubernetes probes.
func probes(mux *http.ServeMux, db *pgxpool.Pool, queue *jobs.Module, schedule *schedules.Module, replica *replicas.Module) {
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, r *http.Request) {
		platform.JSON(w, 200, map[string]string{"status": "alive", "version": version.Version})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		out := Readiness{Status: "ready", Version: version.Version, Checks: map[string]Check{}}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		start := time.Now()
		err := db.Ping(ctx)
		cancel()
		busy, _, size := platform.PoolBusy(db)
		switch {
		case err != nil && busy:
			// PostgreSQL may be fine: Core's own work holds every connection.
			out.Checks["database"] = Check{Detail: fmt.Sprintf("all %d of Core's database connections are in use, and none came free within 2 seconds", size),
				Action: "Core's work is waiting on the database or on itself. Restart Core to recover, and keep its log and pg_stat_activity for support; if the database is only busy, raise pool_max_conns in DATABASE_URL"}
		case err != nil:
			out.Checks["database"] = Check{Detail: "PostgreSQL did not answer within 2 seconds", Action: "Check DATABASE_URL, that PostgreSQL runs and accepts connections, and the pool's connection limit"}
		default:
			detail := "answered in " + time.Since(start).Round(time.Millisecond).String()
			if busy {
				detail += fmt.Sprintf("; all %d connections were in use", size)
			}
			out.Checks["database"] = Check{OK: true, Detail: detail}
		}
		// A standby is ready while an active Core takes its forwarded
		// requests; ?active asks whether this Core is the active one, for
		// load balancers that send traffic only there.
		if replica.Role() == platform.RoleStandby {
			out.Status = "standby"
			if active := replica.Active(r.Context()); active == "" {
				out.Checks["active"] = Check{Detail: "no active Core was seen in the last 20 seconds", Action: "A standby takes over within seconds. If none does, check the Cores' logs and that they reach the database"}
			} else if r.URL.Query().Has("active") {
				out.Checks["active"] = Check{Detail: "this Core is a standby; the active Core is " + active, Action: "Send traffic to any ready Core: standbys forward it to the active Core"}
			} else {
				out.Checks["active"] = Check{OK: true, Detail: "standby; requests are forwarded to " + active}
			}
			code := 200
			for _, c := range out.Checks {
				if !c.OK {
					out.Status, code = "not ready", 503
				}
			}
			w.Header().Set("Cache-Control", "no-store")
			platform.JSON(w, code, out)
			return
		}
		// The dispatcher looks for work every poll interval.
		limit := max(3*queue.PollInterval, 15*time.Second)
		if beat := queue.Heartbeat(); beat.IsZero() {
			out.Checks["jobs"] = Check{Detail: "the jobs dispatcher is not running", Action: "It starts with Core; if Core just started, wait. Otherwise check Core's log for the dispatcher stopping, such as another Core using the same database"}
		} else if age := time.Since(beat); age > limit {
			out.Checks["jobs"] = Check{Detail: "the jobs dispatcher last looked for work " + age.Round(time.Second).String() + " ago", Action: "Check Core's log and the database: the dispatcher may be blocked"}
		} else {
			out.Checks["jobs"] = Check{OK: true, Detail: "looked for work " + age.Round(time.Millisecond).String() + " ago"}
		}
		// Schedules are polled every 5 seconds.
		if polled := schedule.Polled(); polled.IsZero() {
			out.Checks["schedules"] = Check{Detail: "schedules have not been polled yet", Action: "Wait a few seconds after Core starts; if it persists, check Core's log for schedule polling errors"}
		} else if age := time.Since(polled); age > time.Minute {
			out.Checks["schedules"] = Check{Detail: "schedules were last polled " + age.Round(time.Second).String() + " ago", Action: "Check Core's log for schedule polling errors and the database"}
		} else {
			out.Checks["schedules"] = Check{OK: true, Detail: "polled " + age.Round(time.Millisecond).String() + " ago"}
		}
		code := 200
		for _, c := range out.Checks {
			if !c.OK {
				out.Status, code = "not ready", 503
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		platform.JSON(w, code, out)
	})
}

func init() {
	// The web app manifest's own type, for installing the app.
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}
