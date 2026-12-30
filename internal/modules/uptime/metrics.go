package uptime

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// metrics answers Prometheus with Uptime Kuma's metric names, so existing
// dashboards and alert rules keep working.
func (m *Module) metrics(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT m.id::text,m.name,m.type,m.active,COALESCE(m.spec->>'url',''),COALESCE(m.spec->>'hostname',''),COALESCE(m.spec->>'port',''),
 COALESCE(s.status,'unknown'),s.latency_ms,(s.cert->>'chainNotAfter')::timestamptz,(s.cert->>'valid')::boolean
 FROM uptime_monitors m LEFT JOIN uptime_state s ON s.monitor_id=m.id WHERE m.tenant_id=1 ORDER BY m.name`)
	if err != nil {
		platform.Error(w, 500, "Could not read monitors")
		return
	}
	defer rows.Close()
	reach := platform.Reaching(r, "read")
	var status, latency, certDays, certValid strings.Builder
	for rows.Next() {
		var id, name, typ, url, host, port, st string
		var active bool
		var ms *int
		var notAfter *time.Time
		var valid *bool
		if err := rows.Scan(&id, &name, &typ, &active, &url, &host, &port, &st, &ms, &notAfter, &valid); err != nil {
			platform.Error(w, 500, "Could not read monitors")
			return
		}
		if !active || !reach("uptime-monitor", id) {
			continue
		}
		labels := fmt.Sprintf(`monitor_id="%s",monitor_name="%s",monitor_type="%s",monitor_url="%s",monitor_hostname="%s",monitor_port="%s"`,
			label(id), label(name), label(typ), label(redactURL(url)), label(host), label(port))
		// Kuma's values: 0 down, 1 up, 2 pending, 3 maintenance.
		if n := statusNumber(st); n >= 0 {
			fmt.Fprintf(&status, "monitor_status{%s} %d\n", labels, n)
		}
		if ms != nil {
			fmt.Fprintf(&latency, "monitor_response_time{%s} %d\n", labels, *ms)
		}
		if notAfter != nil {
			fmt.Fprintf(&certDays, "monitor_cert_days_remaining{%s} %d\n", labels, int(math.Floor(time.Until(*notAfter).Hours()/24)))
		}
		if valid != nil {
			v := 0
			if *valid {
				v = 1
			}
			fmt.Fprintf(&certValid, "monitor_cert_is_valid{%s} %d\n", labels, v)
		}
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	io.WriteString(w, "# HELP monitor_status Monitor status (0 down, 1 up, 2 pending, 3 maintenance)\n# TYPE monitor_status gauge\n"+status.String())
	io.WriteString(w, "# HELP monitor_response_time Last response time in milliseconds\n# TYPE monitor_response_time gauge\n"+latency.String())
	io.WriteString(w, "# HELP monitor_cert_days_remaining Days until the certificate chain expires\n# TYPE monitor_cert_days_remaining gauge\n"+certDays.String())
	io.WriteString(w, "# HELP monitor_cert_is_valid Whether the certificate is trusted (1) or not (0)\n# TYPE monitor_cert_is_valid gauge\n"+certValid.String())
}

// label escapes a Prometheus label value.
func label(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}

// deadman requests the dead-man's-switch URL at its interval while this
// Core schedules checks, so an outside service notices when Core stops.
func (s *scheduler) deadman(ctx context.Context) {
	now := s.m.now()
	s.mu.Lock()
	due := now.After(s.deadmanNext)
	s.mu.Unlock()
	if !due || s.deadmanBusy.Load() {
		return
	}
	var sealed string
	var seconds int
	if err := s.m.DB.QueryRow(ctx, `SELECT deadman_url,deadman_seconds FROM uptime_settings WHERE id=1`).Scan(&sealed, &seconds); err != nil {
		return
	}
	s.mu.Lock()
	s.deadmanNext = now.Add(time.Duration(max(seconds, 30)) * time.Second)
	s.mu.Unlock()
	if sealed == "" {
		return
	}
	target, err := s.m.Vault.Open(sealed)
	if err != nil {
		return
	}
	s.deadmanBusy.Store(true)
	go func() {
		defer s.deadmanBusy.Store(false)
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		msg := ""
		req, err := http.NewRequestWithContext(cctx, "GET", target, nil)
		if err == nil {
			req.Header.Set("User-Agent", "WeManageIt-Uptime/1")
			var res *http.Response
			if res, err = s.m.client().Do(req); err == nil {
				io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
				res.Body.Close()
				if res.StatusCode >= 300 {
					msg = "The service answered " + res.Status
				}
			}
		}
		if err != nil {
			// Errors name the failure, never the address (it holds a token).
			msg = "The request failed"
			if cctx.Err() != nil {
				msg = "The request timed out"
			}
		}
		if _, err := s.m.DB.Exec(context.Background(), `UPDATE uptime_settings SET deadman_at=now(),deadman_error=$1 WHERE id=1`, msg); err != nil {
			slog.ErrorContext(ctx, "Uptime: saving the dead man's switch result failed", "error", err)
		}
	}()
}
