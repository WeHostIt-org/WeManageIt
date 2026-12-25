package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"sync"

	"wemanageit/internal/sharedvalues"
)

// Secret masking: values a run resolves (secret inputs, Shared
// configuration bindings, connection resources and external secrets) are
// registered against its execution, and the execution's output is masked
// whenever it is stored, live and at the end, local or remote. Values are
// kept sealed in job_masks while the execution runs and deleted when it
// finishes, so a restarted Core or another replica still masks them.

// schemaMasks (version 6) stores the values to mask per execution.
const schemaMasks = `CREATE TABLE job_masks(job_id uuid NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,digest text NOT NULL,value text NOT NULL,PRIMARY KEY(job_id,digest));
INSERT INTO module_migrations VALUES('jobs',6);`

// MinMask is the shortest value masked; shorter ones would hide ordinary
// output without protecting much.
const MinMask = 4

// Masked replaces the masked text.
const Masked = "[REDACTED]"

type masks struct {
	mu     sync.Mutex
	values map[string][]string
}

// Mask registers values to hide in an execution's output. It is safe to
// call from any goroutine, and from requests made with the run's token.
func (m *Module) Mask(ctx context.Context, jobID string, values ...string) {
	if jobID == "" {
		return
	}
	var add []string
	m.masks.mu.Lock()
	if m.masks.values == nil {
		m.masks.values = map[string][]string{}
	}
	have := m.masks.values[jobID]
	for _, v := range values {
		v = strings.TrimSpace(v)
		if len(v) < MinMask || contains(have, v) {
			continue
		}
		have = append(have, v)
		add = append(add, v)
	}
	m.masks.values[jobID] = have
	m.masks.mu.Unlock()
	for _, v := range add {
		sum := sha256.Sum256([]byte(v))
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO job_masks(job_id,digest,value) SELECT id,$2,$3 FROM jobs WHERE id::text=$1 ON CONFLICT DO NOTHING`,
			jobID, hex.EncodeToString(sum[:]), m.Vault.Seal(v))
	}
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// maskValues are an execution's registered values with the forms they take
// in output (escaped and encoded), longest first. Values
// registered through another process are read from the database.
func (m *Module) maskValues(ctx context.Context, jobID string) []string {
	m.masks.mu.Lock()
	out := append([]string{}, m.masks.values[jobID]...)
	m.masks.mu.Unlock()
	if rows, err := m.DB.Query(ctx, `SELECT value FROM job_masks WHERE job_id::text=$1`, jobID); err == nil {
		for rows.Next() {
			var sealed string
			if rows.Scan(&sealed) != nil {
				continue
			}
			if v, err := m.Vault.Open(sealed); err == nil && !contains(out, v) {
				out = append(out, v)
			}
		}
		rows.Close()
	}
	out = sharedvalues.Forms(out)
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

// MaskText hides an execution's registered values in text.
func (m *Module) MaskText(ctx context.Context, jobID, text string) string {
	return maskWith(m.maskValues(ctx, jobID), text)
}

func maskWith(values []string, text string) string {
	for _, v := range values {
		text = strings.ReplaceAll(text, v, Masked)
	}
	return text
}

// forget drops an execution's values once its output is final.
func (m *Module) forget(ctx context.Context, jobID string) {
	m.masks.mu.Lock()
	delete(m.masks.values, jobID)
	m.masks.mu.Unlock()
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM job_masks WHERE job_id::text=$1`, jobID)
}
