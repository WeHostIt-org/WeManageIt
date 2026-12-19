package recovery

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"wemanageit/internal/platform/tenant"
)

// KnowledgeDoc is a recovery plan as the AI Knowledge store indexes it:
// what the plan does and how its runs and drills went in the last four
// quarters (the quarterly reports' figures for that plan). Each person's
// search opens the plan again as them, so a passage only reaches people
// who may read the plan (docs/RECOVERY.md, "Recovery in the Knowledge
// store").
type KnowledgeDoc struct {
	Ref, Title, Body string
}

// maxKnowledgePlans bounds the plans one indexing reads.
const maxKnowledgePlans = 2000

// KnowledgeDocs are the tenant's published, unarchived plans.
func (m *Module) KnowledgeDocs(ctx context.Context) ([]KnowledgeDoc, error) {
	rows, err := m.DB.Query(ctx, `SELECT p.id::text FROM recovery_plans p WHERE p.tenant_id=$1 AND p.archived_at IS NULL AND p.published_version>0
 ORDER BY p.id LIMIT $2`, int64(tenant.Of(ctx)), maxKnowledgePlans)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]KnowledgeDoc, 0, len(ids))
	for _, id := range ids {
		if d, ok := m.KnowledgeDoc(ctx, id); ok {
			out = append(out, d)
		}
	}
	return out, nil
}

// KnowledgeDoc reads one plan as the store indexes it; false when it is
// gone, archived or not published.
func (m *Module) KnowledgeDoc(ctx context.Context, id string) (KnowledgeDoc, bool) {
	t := int64(tenant.Of(ctx))
	var name, description string
	var raw []byte
	err := m.DB.QueryRow(ctx, `SELECT p.name,p.description,v.definition FROM recovery_plans p
 JOIN recovery_plan_versions v ON v.tenant_id=p.tenant_id AND v.plan_id=p.id AND v.version=p.published_version
 WHERE p.tenant_id=$1 AND p.id::text=$2 AND p.archived_at IS NULL`, t, id).Scan(&name, &description, &raw)
	if err != nil {
		return KnowledgeDoc{}, false
	}
	var def Definition
	if json.Unmarshal(raw, &def) != nil {
		return KnowledgeDoc{}, false
	}
	// Where production traffic is switched to never reaches AI.
	def = withoutCutoverValues(def)
	var b strings.Builder
	fmt.Fprintf(&b, "Recovery plan %s.\n", name)
	if description != "" {
		b.WriteString(description + "\n")
	}
	for _, s := range def.Stages {
		kind := "Stage"
		if s.Rollback {
			kind = "Rollback stage"
		}
		fmt.Fprintf(&b, "\n%s %s:\n", kind, s.Name)
		for _, st := range s.Steps {
			fmt.Fprintf(&b, "- %s (%s)\n", st.Title, st.Type)
		}
	}
	for _, d := range def.Docs {
		fmt.Fprintf(&b, "Documentation: %s\n", d.Title)
	}
	b.WriteString(m.knowledgeQuarters(ctx, t, id))
	return KnowledgeDoc{Ref: id, Title: name, Body: b.String()}, true
}

// knowledgeQuarters sums the plan's runs and drills that ended in each of
// the last four quarters, newest first, as the quarterly report counts
// them.
func (m *Module) knowledgeQuarters(ctx context.Context, t int64, id string) string {
	now := m.now().UTC()
	q := (int(now.Month())-1)/3 + 1
	from := time.Date(now.Year(), time.Month((q-1)*3+1), 1, 0, 0, 0, 0, time.UTC)
	var b strings.Builder
	for i := 0; i < 4; i++ {
		to := from.AddDate(0, 3, 0)
		var drills, drillsOK, runs, runsOK int
		var last string
		var lastAt *time.Time
		_ = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE kind='drill'), count(*) FILTER (WHERE kind='drill' AND state='succeeded'),
 count(*) FILTER (WHERE kind<>'drill'), count(*) FILTER (WHERE kind<>'drill' AND state='succeeded'),
 COALESCE((array_agg(state ORDER BY finished_at DESC))[1],''), max(finished_at)
 FROM recovery_runs WHERE tenant_id=$1 AND plan_id::text=$2 AND finished_at>=$3 AND finished_at<$4`, t, id, from, to).
			Scan(&drills, &drillsOK, &runs, &runsOK, &last, &lastAt)
		label := fmt.Sprintf("%d-Q%d", from.Year(), (int(from.Month())-1)/3+1)
		if drills+runs == 0 {
			fmt.Fprintf(&b, "\n%s: no runs or drills.", label)
		} else {
			fmt.Fprintf(&b, "\n%s: %d drills (%d succeeded), %d live runs (%d succeeded); the last ended %s",
				label, drills, drillsOK, runs, runsOK, runStateWords(last))
			if lastAt != nil {
				fmt.Fprintf(&b, " on %s", lastAt.UTC().Format("2006-01-02"))
			}
			b.WriteString(".")
		}
		from = from.AddDate(0, -3, 0)
	}
	return b.String()
}
