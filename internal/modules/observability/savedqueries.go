package observability

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// The query library: saved queries a person keeps and shares with people
// and groups, to view or to edit. Every read and change applies the
// caller's rights in its SQL: the owner and administrators see and change
// a query; a share gives a person or the members of a group view or edit
// rights; only the owner and administrators delete a query or change its
// shares.

// SavedQueryInput is what a saved query holds.
type SavedQueryInput struct {
	Title          string            `json:"title"`
	Description    string            `json:"description"`
	DatasourceUID  string            `json:"datasourceUid"`
	DatasourceType string            `json:"datasourceType"`
	Queries        []json.RawMessage `json:"queries"`
	Tags           []string          `json:"tags"`
	Version        int               `json:"version,omitempty"`
}

// SavedQuery is a saved query as the caller sees it.
type SavedQuery struct {
	ID string `json:"id"`
	SavedQueryInput
	Owner     string    `json:"owner"`
	Mine      bool      `json:"mine"`
	CanEdit   bool      `json:"canEdit"`
	Shared    bool      `json:"shared"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// SavedQueryShare gives a person (user:<id>) or a group's members
// (group:<id>) a saved query, to view or to edit.
type SavedQueryShare struct {
	Principal string `json:"principal"`
	CanEdit   bool   `json:"canEdit"`
}

// SavedQueryShares replaces a saved query's shares.
type SavedQueryShares struct {
	Shares []SavedQueryShare `json:"shares"`
}

const (
	maxSavedQueries     = 1000 // per owner
	maxSavedQueryShares = 100
	maxSavedQueryBody   = 256 << 10
)

func (m *Module) registerSavedQueries(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/observe/queries", m.listSavedQueries)
	mux.HandleFunc("POST /api/observe/queries", m.createSavedQuery)
	mux.HandleFunc("GET /api/observe/queries/{id}", m.getSavedQuery)
	mux.HandleFunc("PUT /api/observe/queries/{id}", m.updateSavedQuery)
	mux.HandleFunc("DELETE /api/observe/queries/{id}", m.deleteSavedQuery)
	mux.HandleFunc("GET /api/observe/queries/{id}/shares", m.listSavedQueryShares)
	mux.HandleFunc("PUT /api/observe/queries/{id}/shares", m.putSavedQueryShares)
}

// sqShared is true when a share reaches user $1 directly or through a group.
const sqShared = `EXISTS(SELECT 1 FROM obs_saved_query_shares s WHERE s.query_id=q.id AND (s.principal='user:'||$1
	OR s.principal IN (SELECT 'group:'||g.group_id::text FROM iam_group_members g WHERE g.user_id::text=$1)) %s)`

// sqVisible and sqEditable are the rights clauses; $1 is the caller's ID
// and $2 whether the caller is an administrator.
var (
	sqVisible  = `(q.owner_id=$1 OR $2 OR ` + strings.Replace(sqShared, "%s", "", 1) + `)`
	sqEditable = `(q.owner_id=$1 OR $2 OR ` + strings.Replace(sqShared, "%s", "AND s.can_edit", 1) + `)`
	sqOwned    = `(q.owner_id=$1 OR $2)`
)

const sqColumns = `q.id::text, q.title, q.description, q.datasource_uid, q.datasource_type, q.queries, q.tags, q.version, q.owner_id, q.created_at, q.updated_at,
	q.owner_id=$1, `

func scanSavedQuery(row pgx.Row) (SavedQuery, error) {
	var s SavedQuery
	var queries []byte
	err := row.Scan(&s.ID, &s.Title, &s.Description, &s.DatasourceUID, &s.DatasourceType, &queries, &s.Tags, &s.Version, &s.Owner, &s.CreatedAt, &s.UpdatedAt,
		&s.Mine, &s.CanEdit, &s.Shared)
	if err == nil {
		_ = json.Unmarshal(queries, &s.Queries)
		if s.Tags == nil {
			s.Tags = []string{}
		}
	}
	return s, err
}

func (m *Module) selectSavedQueries(r *http.Request, where string, args ...any) ([]SavedQuery, error) {
	u := user(r)
	all := append([]any{u.ID, isAdmin(r)}, args...)
	rows, err := m.DB.Query(r.Context(), `SELECT `+sqColumns+sqEditable+`, EXISTS(SELECT 1 FROM obs_saved_query_shares x WHERE x.query_id=q.id)
		FROM obs_saved_queries q WHERE `+sqVisible+` AND `+where+` ORDER BY lower(q.title), q.id LIMIT 1000`, all...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SavedQuery{}
	for rows.Next() {
		s, err := scanSavedQuery(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) listSavedQueries(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	qp := r.URL.Query()
	where := []string{"true"}
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "$N", "$"+strconv.Itoa(len(args)+2)))
	}
	if s := strings.TrimSpace(qp.Get("q")); s != "" {
		add(`(q.title ILIKE '%'||$N||'%' OR q.description ILIKE '%'||$N||'%' OR q.queries::text ILIKE '%'||$N||'%')`, likeEscape(s))
	}
	if s := qp.Get("datasource"); s != "" {
		add(`q.datasource_uid=$N`, s)
	}
	if s := qp.Get("tag"); s != "" {
		add(`$N=ANY(q.tags)`, s)
	}
	switch qp.Get("owner") {
	case "me":
		where = append(where, "q.owner_id=$1")
	case "shared":
		where = append(where, "q.owner_id<>$1")
	}
	out, err := m.selectSavedQueries(r, strings.Join(where, " AND "), args...)
	if err != nil {
		platform.Error(w, 500, "The query library could not be read")
		return
	}
	platform.JSON(w, 200, out)
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (m *Module) getSavedQuery(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	out, err := m.selectSavedQueries(r, `q.id::text=$3`, r.PathValue("id"))
	if err != nil || len(out) == 0 {
		platform.Error(w, 404, "Saved query not found")
		return
	}
	platform.JSON(w, 200, out[0])
}

var tagRe = regexp.MustCompile(`^[\p{L}\p{N} ._:/-]{1,50}$`)

func checkSavedQuery(in *SavedQueryInput) error {
	in.Title = strings.TrimSpace(in.Title)
	switch {
	case in.Title == "":
		return errors.New("Give the query a title")
	case len(in.Title) > 200:
		return errors.New("The title is longer than 200 characters")
	case len(in.Description) > 2000:
		return errors.New("The description is longer than 2,000 characters")
	case strings.TrimSpace(in.DatasourceUID) == "":
		return errors.New("Choose the data source")
	case len(in.Queries) == 0:
		return errors.New("Save at least one query")
	case len(in.Queries) > 26:
		return errors.New("A saved query holds at most 26 queries")
	case len(in.Tags) > 20:
		return errors.New("At most 20 tags")
	}
	for _, q := range in.Queries {
		var obj map[string]any
		if json.Unmarshal(q, &obj) != nil {
			return errors.New("Each query must be a JSON object")
		}
	}
	seen := map[string]bool{}
	tags := []string{}
	for _, t := range in.Tags {
		t = strings.TrimSpace(t)
		if !tagRe.MatchString(t) {
			return errors.New("Tags are up to 50 letters, digits, spaces and . _ : / -")
		}
		if !seen[strings.ToLower(t)] {
			seen[strings.ToLower(t)] = true
			tags = append(tags, t)
		}
	}
	in.Tags = tags
	return nil
}

func (m *Module) createSavedQuery(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSavedQueryBody)
	var in SavedQueryInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := checkSavedQuery(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	u := user(r)
	id := uuid.NewString()
	queries, _ := json.Marshal(in.Queries)
	// The count and the insert are one statement, so the cap holds under
	// concurrent saves.
	ct, err := m.DB.Exec(r.Context(), `INSERT INTO obs_saved_queries(id, owner_id, title, description, datasource_uid, datasource_type, queries, tags)
		SELECT $1,$2,$3,$4,$5,$6,$7,$8 WHERE (SELECT count(*) FROM obs_saved_queries WHERE owner_id=$2) < $9`,
		id, u.ID, in.Title, in.Description, in.DatasourceUID, in.DatasourceType, queries, in.Tags, maxSavedQueries)
	if err != nil {
		platform.Error(w, 500, "The query could not be saved")
		return
	}
	if ct.RowsAffected() == 0 {
		platform.Error(w, 409, "You have 1,000 saved queries; delete some first")
		return
	}
	m.audit(r, "observability.saved_query.create", "saved_query:"+id, "success", map[string]any{"title": in.Title, "datasource": in.DatasourceUID})
	out, err := m.selectSavedQueries(r, `q.id::text=$3`, id)
	if err != nil || len(out) == 0 {
		platform.Error(w, 500, "The query could not be read back")
		return
	}
	platform.JSON(w, 201, out[0])
}

func (m *Module) updateSavedQuery(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSavedQueryBody)
	var in SavedQueryInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := checkSavedQuery(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	u := user(r)
	id := r.PathValue("id")
	queries, _ := json.Marshal(in.Queries)
	var version int
	err := m.DB.QueryRow(r.Context(), `UPDATE obs_saved_queries q SET title=$4, description=$5, datasource_uid=$6, datasource_type=$7, queries=$8, tags=$9,
		version=version+1, updated_at=now() WHERE q.id::text=$3 AND ($10=0 OR q.version=$10) AND `+sqEditable+` RETURNING q.version`,
		u.ID, isAdmin(r), id, in.Title, in.Description, in.DatasourceUID, in.DatasourceType, queries, in.Tags, in.Version).Scan(&version)
	if err != nil {
		// Say "changed" only to someone who may edit it; others learn nothing.
		var editable bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM obs_saved_queries q WHERE q.id::text=$3 AND `+sqEditable+`)`, u.ID, isAdmin(r), id).Scan(&editable)
		if editable {
			platform.Error(w, 409, "The query was changed by someone else; reload it")
			return
		}
		var visible bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM obs_saved_queries q WHERE q.id::text=$3 AND `+sqVisible+`)`, u.ID, isAdmin(r), id).Scan(&visible)
		if visible {
			platform.Error(w, 403, "You may view this query, not change it")
			return
		}
		platform.Error(w, 404, "Saved query not found")
		return
	}
	m.audit(r, "observability.saved_query.update", "saved_query:"+id, "success", map[string]any{"title": in.Title, "version": version})
	out, _ := m.selectSavedQueries(r, `q.id::text=$3`, id)
	if len(out) == 0 {
		platform.Error(w, 404, "Saved query not found")
		return
	}
	platform.JSON(w, 200, out[0])
}

func (m *Module) deleteSavedQuery(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	u := user(r)
	id := r.PathValue("id")
	var title string
	err := m.DB.QueryRow(r.Context(), `DELETE FROM obs_saved_queries q WHERE q.id::text=$3 AND `+sqOwned+` RETURNING q.title`, u.ID, isAdmin(r), id).Scan(&title)
	if err != nil {
		var visible bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM obs_saved_queries q WHERE q.id::text=$3 AND `+sqVisible+`)`, u.ID, isAdmin(r), id).Scan(&visible)
		if visible {
			platform.Error(w, 403, "Only its owner or an administrator can delete this query")
			return
		}
		platform.Error(w, 404, "Saved query not found")
		return
	}
	m.audit(r, "observability.saved_query.delete", "saved_query:"+id, "success", map[string]any{"title": title})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) listSavedQueryShares(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	u := user(r)
	rows, err := m.DB.Query(r.Context(), `SELECT s.principal, s.can_edit FROM obs_saved_query_shares s JOIN obs_saved_queries q ON q.id=s.query_id
		WHERE q.id::text=$3 AND `+sqOwned+` ORDER BY s.principal`, u.ID, isAdmin(r), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "The shares could not be read")
		return
	}
	defer rows.Close()
	out := []SavedQueryShare{}
	for rows.Next() {
		var s SavedQueryShare
		if err := rows.Scan(&s.Principal, &s.CanEdit); err != nil {
			platform.Error(w, 500, "The shares could not be read")
			return
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		var owned bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM obs_saved_queries q WHERE q.id::text=$3 AND `+sqOwned+`)`, u.ID, isAdmin(r), r.PathValue("id")).Scan(&owned)
		if !owned {
			platform.Error(w, 404, "Saved query not found")
			return
		}
	}
	platform.JSON(w, 200, out)
}

var principalRe = regexp.MustCompile(`^(user|group):[0-9a-fA-F-]{36}$`)

func (m *Module) putSavedQueryShares(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var body SavedQueryShares
	if !platform.Decode(w, r, &body) {
		return
	}
	in := body.Shares
	if len(in) > maxSavedQueryShares {
		platform.Error(w, 400, "At most 100 shares")
		return
	}
	u := user(r)
	seen := map[string]bool{}
	for _, s := range in {
		if !principalRe.MatchString(s.Principal) {
			platform.Error(w, 400, "Share with user:<id> or group:<id>")
			return
		}
		if s.Principal == "user:"+u.ID || seen[strings.ToLower(s.Principal)] {
			platform.Error(w, 400, "Each person or group once, and not yourself")
			return
		}
		seen[strings.ToLower(s.Principal)] = true
	}
	id := r.PathValue("id")
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "The shares could not be saved")
		return
	}
	defer tx.Rollback(r.Context())
	var qid string
	if err := tx.QueryRow(r.Context(), `SELECT q.id::text FROM obs_saved_queries q WHERE q.id::text=$3 AND `+sqOwned+` FOR UPDATE`, u.ID, isAdmin(r), id).Scan(&qid); err != nil {
		var visible bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM obs_saved_queries q WHERE q.id::text=$3 AND `+sqVisible+`)`, u.ID, isAdmin(r), id).Scan(&visible)
		if visible {
			platform.Error(w, 403, "Only its owner or an administrator can share this query")
			return
		}
		platform.Error(w, 404, "Saved query not found")
		return
	}
	if _, err := tx.Exec(r.Context(), `DELETE FROM obs_saved_query_shares WHERE query_id::text=$1`, qid); err != nil {
		platform.Error(w, 500, "The shares could not be saved")
		return
	}
	for _, s := range in {
		if _, err := tx.Exec(r.Context(), `INSERT INTO obs_saved_query_shares(query_id, principal, can_edit) VALUES($1,$2,$3)`, qid, strings.ToLower(s.Principal), s.CanEdit); err != nil {
			platform.Error(w, 500, "The shares could not be saved")
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "The shares could not be saved")
		return
	}
	m.audit(r, "observability.saved_query.share", "saved_query:"+qid, "success", map[string]any{"shares": in})
	if in == nil {
		in = []SavedQueryShare{}
	}
	platform.JSON(w, 200, in)
}
