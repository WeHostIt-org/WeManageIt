package incidents

import (
	"net/http"
	"strings"
	"time"
	"unicode"
)

// SearchHit is one incident or note that matched a text search.
type SearchHit struct {
	ID       string    `json:"id"`
	Number   int64     `json:"number"`
	Title    string    `json:"title"`
	Snippet  string    `json:"snippet"`
	Severity int       `json:"severity"`
	State    string    `json:"state"`
	At       time.Time `json:"at"`
	URL      string    `json:"url"`
	// EventID is set when a note matched.
	EventID int64 `json:"eventId,omitempty"`
}

// SearchText finds incidents whose title or summary, or whose notes,
// contain all the words, newest first, before the cursor (at, id), as the
// person making r may see them. It fails closed without a request.
func (m *Module) SearchText(r *http.Request, words []string, from, to *time.Time, beforeAt *time.Time, beforeID string, limit int) ([]SearchHit, error) {
	// Only letters and digits reach to_tsquery, so its syntax cannot be
	// injected through a word.
	clean := []string{}
	for _, w := range words {
		w = strings.Map(func(c rune) rune {
			if unicode.IsLetter(c) || unicode.IsDigit(c) {
				return unicode.ToLower(c)
			}
			return -1
		}, w)
		if w != "" && len(clean) < 10 {
			clean = append(clean, w)
		}
	}
	words = clean
	if r == nil || len(words) == 0 {
		return []SearchHit{}, nil
	}
	if limit < 1 || limit > 200 {
		limit = 50
	}
	query := strings.Join(words, " & ")
	r = r.WithContext(own(r.Context()))
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT * FROM (
 SELECT i.id::text,i.number,i.title,left(i.summary,300),i.severity,i.state,i.triggered_at AS at,0::bigint AS event
  FROM incidents i WHERE to_tsvector('simple', i.title || ' ' || i.summary) @@ to_tsquery('simple',$1)
 UNION ALL
 SELECT i.id::text,i.number,i.title,left(e.body,300),i.severity,i.state,e.at,e.id
  FROM incident_events e JOIN incidents i ON i.id=e.incident_id WHERE e.kind='note' AND NOT e.deleted AND to_tsvector('simple', e.body) @@ to_tsquery('simple',$1)) x
 WHERE ($2::timestamptz IS NULL OR at>=$2) AND ($3::timestamptz IS NULL OR at<=$3) AND ($4::timestamptz IS NULL OR (at,id)<($4,$5))
 ORDER BY at DESC,id DESC LIMIT $6`, query, from, to, beforeAt, beforeID, limit*3)
	if err != nil {
		return nil, err
	}
	hits := []SearchHit{}
	ids := []string{}
	for rows.Next() {
		var h SearchHit
		if err = rows.Scan(&h.ID, &h.Number, &h.Title, &h.Snippet, &h.Severity, &h.State, &h.At, &h.EventID); err != nil {
			rows.Close()
			return nil, err
		}
		hits = append(hits, h)
		ids = append(ids, h.ID)
	}
	rows.Close()
	visible := m.Visible(r, uniq(ids))
	out := []SearchHit{}
	for _, h := range hits {
		if visible[h.ID] && len(out) < limit {
			h.URL = m.URL(ctx, h.Number)
			out = append(out, h)
		}
	}
	return out, nil
}
