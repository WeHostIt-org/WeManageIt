package secanalytics

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/firewall"
	"wemanageit/internal/platform"
)

// Linked is what Cases, Detections and File Integrity hold about an
// address or a Server, for the Firewall's investigation pages: only the
// Cases the reader may open and the Servers they may read.
func (m *Module) Linked(ctx context.Context, u platform.User, q firewall.LinkedQuery) (firewall.Linked, error) {
	var out firewall.Linked
	v, err := m.caseViewer(ctx, u)
	if err != nil {
		return out, err
	}
	// An address stands in copied records and hits as a whole JSON string;
	// an indicator may also lie in the range asked for.
	needle, cidr := "", ""
	if q.Address.IsValid() {
		cidr = q.Address.String()
		if q.Address.IsSingleIP() {
			raw, _ := json.Marshal(q.Address.Addr().String())
			needle = "%" + likeEscape(string(raw)) + "%"
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT c.number,c.title,c.severity,c.status,c.created_at,c.updated_at FROM sec_cases c WHERE `+caseVisible+`
 AND ($4='' OR $4=ANY(c.environments::text[])) AND ($5='' OR EXISTS(SELECT 1 FROM sec_case_items i WHERE i.case_id=c.id AND (
  (i.kind='indicator' AND i.source='ip' AND CASE WHEN i.data->>'value' ~ '^[0-9A-Fa-f:.]+(/[0-9]{1,3})?$' THEN (i.data->>'value')::inet <<= $5::cidr ELSE false END)
  OR ($6<>'' AND (i.data::text LIKE $6 OR i.samples::text LIKE $6)))))
 ORDER BY c.status='closed',c.updated_at DESC LIMIT $7`, v.admin, v.id, v.envs, q.EnvironmentID, cidr, needle, q.Limit)
	if err != nil {
		return out, err
	}
	if out.Cases, err = pgx.CollectRows(rows, pgx.RowToStructByPos[firewall.LinkedCase]); err != nil {
		return out, err
	}
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		return out, err
	}
	if q.EnvironmentID == "" && needle == "" {
		return out, nil // hits hold single addresses, not ranges
	}
	rows, err = m.DB.Query(ctx, `SELECT d.id,r.name,d.severity,COALESCE(d.environment_id::text,''),COALESCE(e.name,''),d.count,d.open,d.false_positive,d.last_at
 FROM sec_detections d JOIN sec_rules r ON r.id=d.rule_id LEFT JOIN environments e ON e.id=d.environment_id
 WHERE (d.environment_id::text=ANY($1) OR ($2 AND d.environment_id IS NULL)) AND d.last_at>=$3 AND d.last_at<$7 AND ($4='' OR d.environment_id::text=$4)
 AND ($5='' OR d.group_values::text LIKE $5 OR d.samples::text LIKE $5) ORDER BY d.last_at DESC LIMIT $6`, sc.Envs, sc.All, q.Since, q.EnvironmentID, needle, q.Limit, q.Until)
	if err != nil {
		return out, err
	}
	if out.Detections, err = pgx.CollectRows(rows, pgx.RowToStructByPos[firewall.LinkedDetection]); err != nil || q.EnvironmentID == "" {
		return out, err
	}
	rows, err = m.DB.Query(ctx, `SELECT c.id,c.environment_id::text,e.name,c.path,c.change,c.category,c.during_update,c.detected_at
 FROM fim_changes c JOIN environments e ON e.id=c.environment_id
 WHERE c.environment_id::text=ANY($1) AND c.environment_id::text=$2 AND c.detected_at>=$3 AND c.detected_at<$5 ORDER BY c.detected_at DESC,c.id DESC LIMIT $4`, sc.Envs, q.EnvironmentID, q.Since, q.Limit, q.Until)
	if err != nil {
		return out, err
	}
	out.FileChanges, err = pgx.CollectRows(rows, pgx.RowToStructByPos[firewall.LinkedFileChange])
	return out, err
}
