package backuppolicies

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

const schemaHealthchecks = `CREATE TABLE backup_healthchecks(policy_id uuid PRIMARY KEY REFERENCES backup_policies(id) ON DELETE CASCADE,
 url text NOT NULL,last_event text NOT NULL DEFAULT '',last_ping_at timestamptz,last_error text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO module_migrations VALUES('backuppolicies',20);`

// Healthcheck is a policy's Healthchecks.io-compatible ping URL (hosted or
// self-hosted), which is write-only, and its last ping.
type Healthcheck struct {
	Configured bool       `json:"configured"`
	Host       string     `json:"host"`
	LastEvent  string     `json:"lastEvent"`
	LastPingAt *time.Time `json:"lastPingAt"`
	LastError  string     `json:"lastError"`
}

// HealthcheckInput sets a policy's ping URL; empty removes it.
type HealthcheckInput struct {
	URL string `json:"url"`
}

func (m *Module) healthcheck(ctx context.Context, policy string) *Healthcheck {
	var sealed string
	h := Healthcheck{}
	if m.DB.QueryRow(ctx, `SELECT url,last_event,last_ping_at,last_error FROM backup_healthchecks WHERE policy_id::text=$1`, policy).Scan(&sealed, &h.LastEvent, &h.LastPingAt, &h.LastError) != nil {
		return &h
	}
	h.Configured = true
	if raw, err := m.Vault.Open(sealed); err == nil {
		if u, err := url.Parse(raw); err == nil {
			h.Host = u.Host
		}
	}
	return &h
}

func validPingURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(raw) > 2048 {
		return fmt.Errorf("Use the check's ping URL, such as https://hc-ping.com/<uuid> or https://hc-ping.com/<ping key>/<slug>")
	}
	for _, suffix := range []string{"/start", "/fail", "/log"} {
		if strings.HasSuffix(strings.TrimRight(u.Path, "/"), suffix) {
			return fmt.Errorf("Use the check's base ping URL, without %s", suffix)
		}
	}
	return nil
}

func (m *Module) saveHealthcheck(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in HealthcheckInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	var exists bool
	if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM backup_policies WHERE id::text=$1)`, id).Scan(&exists) != nil || !exists {
		platform.Error(w, 404, "Policy not found")
		return
	}
	in.URL = strings.TrimSpace(in.URL)
	var err error
	if in.URL == "" {
		_, err = m.DB.Exec(ctx, `DELETE FROM backup_healthchecks WHERE policy_id::text=$1`, id)
	} else {
		if verr := validPingURL(in.URL); verr != nil {
			platform.Error(w, 400, verr.Error())
			return
		}
		_, err = m.DB.Exec(ctx, `INSERT INTO backup_healthchecks(policy_id,url) VALUES($1,$2)
 ON CONFLICT(policy_id) DO UPDATE SET url=EXCLUDED.url,last_event='',last_ping_at=NULL,last_error='',updated_at=now()`, id, m.Vault.Seal(strings.TrimRight(in.URL, "/")))
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the ping URL")
		return
	}
	platform.Audit(m.DB, r, "backup.healthcheck.save", id, "success")
	platform.JSON(w, 200, m.healthcheck(ctx, id))
}

// testHealthcheck sends a log ping, which records a message without
// changing the check's state.
func (m *Module) testHealthcheck(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if err := m.ping(r.Context(), r.PathValue("id"), "log", "", "Test ping from WeManageIt by "+platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, m.healthcheck(r.Context(), r.PathValue("id")))
}

// ping sends one event of a policy's check: start, log, fail, or success
// (""), with the run ID and a summary as the body. A policy without a ping
// URL sends nothing. Pings are tried three times and never fail a backup.
func (m *Module) ping(ctx context.Context, policy, event, runID, summary string) error {
	var sealed string
	if m.DB.QueryRow(ctx, `SELECT url FROM backup_healthchecks WHERE policy_id::text=$1`, policy).Scan(&sealed) != nil {
		return nil
	}
	base, err := m.Vault.Open(sealed)
	if err != nil {
		return err
	}
	target := base
	if event != "" {
		target += "/" + event
	}
	if runID != "" {
		target += "?rid=" + url.QueryEscape(runID)
	}
	if len(summary) > 100_000 {
		summary = summary[len(summary)-100_000:]
	}
	client := m.PingClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	ctx = context.WithoutCancel(ctx)
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * time.Second)
		}
		var req *http.Request
		req, err = http.NewRequestWithContext(ctx, "POST", target, strings.NewReader(summary))
		if err != nil {
			break
		}
		req.Header.Set("Content-Type", "text/plain; charset=utf-8")
		req.Header.Set("User-Agent", "WeManageIt")
		var res *http.Response
		if res, err = client.Do(req); err == nil {
			io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
			res.Body.Close()
			if res.StatusCode < 300 {
				break
			}
			err = fmt.Errorf("the ping answered HTTP %d", res.StatusCode)
		}
	}
	label := event
	if label == "" {
		label = "success"
	}
	message := ""
	if err != nil {
		// The address can hold the check's key; errors name only the host.
		host := ""
		if u, perr := url.Parse(base); perr == nil {
			host = u.Host
		}
		message = strings.ReplaceAll(err.Error(), base, host)
		err = fmt.Errorf("Ping to %s failed: %s", host, message)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE backup_healthchecks SET last_event=$2,last_ping_at=now(),last_error=$3 WHERE policy_id::text=$1`, policy, label, message)
	return err
}

// pingOutcome reports a run's final outcome: success only when it
// succeeded; failures, partial saves and cancellations fail the check.
func (m *Module) pingOutcome(ctx context.Context, p Policy, runID, status, message string, started time.Time, out io.Writer) {
	lines := []string{fmt.Sprintf("Policy %s on %s: %s after %s.", p.Name, p.Server, status, time.Since(started).Round(time.Second))}
	if message != "" {
		lines = append(lines, message)
	}
	event := "fail"
	if status == "succeeded" {
		event = ""
	}
	if err := m.ping(ctx, p.ID, event, runID, strings.Join(lines, "\n")); err != nil {
		fmt.Fprintln(out, err)
	}
}
