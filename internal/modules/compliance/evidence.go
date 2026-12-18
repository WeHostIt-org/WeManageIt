package compliance

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Evidence other modules record (docs/COMPLIANCE.md#evidence-from-other-modules):
// Recovery records its quarterly report as the evidence of a control, with
// Compliance's own rules, as if the person had typed it on the control.

// ErrEvidence is evidence that is not valid for a control; its message
// says why.
var ErrEvidence = errors.New("Give a period (2026, 2026-Q3, 2026-H2 or 2026-10), evidence of up to 4000 characters and an optional https link")

// ErrNoControl is a framework or control that does not exist.
var ErrNoControl = errors.New("Control not found")

// ErrEvidenceRole is a person who may not record evidence.
var ErrEvidenceRole = errors.New("Recording compliance evidence needs an operator or an administrator")

// RecordEvidence saves evidence for one control and period as the person
// of the request, after the checks the control's own form makes, and
// audits it. source names the module that recorded it (recovery), so it
// finds its own evidence by that mark; evidence typed on the control later
// replaces it and clears the mark.
func (m *Module) RecordEvidence(r *http.Request, source, framework, control, period, evidence, link string) error {
	// The person's own role: a right that raised the request to another
	// route's role does not make them a Compliance operator.
	u := platform.CurrentUser(r)
	if d, ok := platform.DelegationFrom(r.Context()); ok {
		u.Role = d.Role
	}
	if u.Role != "operator" && u.Role != "admin" {
		return ErrEvidenceRole
	}
	evidence = strings.TrimSpace(evidence)
	if source == "" || len(source) > 40 || !periodPattern(period) || evidence == "" || len(evidence) > 4000 || len(link) > 1000 || (link != "" && !strings.HasPrefix(link, "https://")) {
		return ErrEvidence
	}
	ctx := r.Context()
	var exists bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM compliance_controls WHERE framework_id=$1 AND control=$2)`, framework, control).Scan(&exists)
	if !exists {
		return ErrNoControl
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO compliance_manual(framework_id,control,period,evidence,link,actor,source) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(framework_id,control,period) DO UPDATE SET evidence=excluded.evidence,link=excluded.link,actor=excluded.actor,source=excluded.source,at=now()`,
		framework, control, period, evidence, link, u.Username, source); err != nil {
		return err
	}
	_ = platform.AuditTx(ctx, m.DB, r, "compliance.evidence.save", framework+" "+control, "success", nil, map[string]any{"period": period, "source": source})
	return nil
}

func periodPattern(s string) bool { return period.MatchString(s) }

// EvidenceRef is one control's evidence for a period.
type EvidenceRef struct {
	Framework     string    `json:"framework"`
	FrameworkName string    `json:"frameworkName"`
	Control       string    `json:"control"`
	Actor         string    `json:"actor"`
	At            time.Time `json:"at"`
}

// EvidenceFrom lists the controls whose evidence for a period one module
// recorded, by its source mark.
func (m *Module) EvidenceFrom(ctx context.Context, period, source string) ([]EvidenceRef, error) {
	rows, err := m.DB.Query(ctx, `SELECT e.framework_id,COALESCE(f.name,e.framework_id),e.control,e.actor,e.at FROM compliance_manual e
 LEFT JOIN compliance_frameworks f ON f.id=e.framework_id WHERE e.period=$1 AND e.source=$2 ORDER BY e.framework_id,e.control LIMIT 100`, period, source)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EvidenceRef{}
	for rows.Next() {
		var e EvidenceRef
		if err := rows.Scan(&e.Framework, &e.FrameworkName, &e.Control, &e.Actor, &e.At); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
