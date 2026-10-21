package kubernetes

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// hookToken is the token a webhook delivery presents. Headers are preferred
// and win over the query string: "Authorization: Bearer <token>", then
// X-WMI-Token, then (Helm and GitOps hooks) X-Gitlab-Token. ?token= is
// accepted only when no token header is sent, for callers set up before
// headers were supported; query strings end up in proxy and access logs.
func hookToken(h http.Header, query string, gitlab bool) string {
	if a := h.Get("Authorization"); len(a) > 7 && strings.EqualFold(a[:7], "bearer ") {
		if t := strings.TrimSpace(a[7:]); t != "" {
			return t
		}
	}
	if t := h.Get("X-WMI-Token"); t != "" {
		return t
	}
	if gitlab {
		if t := h.Get("X-Gitlab-Token"); t != "" {
			return t
		}
	}
	return query
}

// hookWindow is the shortest time between two runs of one webhook.
const hookWindow = 5 * time.Second

// claimQueries record a webhook run only when the previous one is at least
// hookWindow old, in one statement, so concurrent deliveries cannot both
// pass a read-then-write check. Table names are never interpolated.
var claimQueries = map[string]string{
	"kube_webhooks":     `UPDATE kube_webhooks SET last_used_at=now() WHERE id::text=$1 AND (last_used_at IS NULL OR last_used_at <= $2::timestamptz - make_interval(secs => $3))`,
	"kube_helm_sources": `UPDATE kube_helm_sources SET last_check=now() WHERE id::text=$1 AND (last_check IS NULL OR last_check <= $2::timestamptz - make_interval(secs => $3))`,
	"kube_git_syncs":    `UPDATE kube_git_syncs SET last_check=now() WHERE id::text=$1 AND (last_check IS NULL OR last_check <= $2::timestamptz - make_interval(secs => $3))`,
}

// claimHook takes the run of a webhook: false when it ran within
// hookWindow.
func (m *Module) claimHook(ctx context.Context, table, id string) (bool, error) {
	q, ok := claimQueries[table]
	if !ok {
		return false, errors.New("unknown webhook table")
	}
	tag, err := m.DB.Exec(ctx, q, id, m.now(), hookWindow.Seconds())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}
