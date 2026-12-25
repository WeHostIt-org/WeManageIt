package supplychain

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/imageref"
	"wemanageit/internal/modules/software"
	"wemanageit/internal/platform"
)

// handedIn counts the component lists each person handed in lately.
type handedIn struct {
	mu   sync.Mutex
	when map[string][]time.Time
}

// over counts one more and reports whether it is past the limit for an hour.
func (h *handedIn) over(who string, limit int, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.when == nil {
		h.when = map[string][]time.Time{}
	}
	for k, list := range h.when {
		if list = slices.DeleteFunc(list, func(t time.Time) bool { return now.Sub(t) >= time.Hour }); len(list) == 0 {
			delete(h.when, k)
		} else {
			h.when[k] = list
		}
	}
	if len(h.when[who]) >= limit {
		return true
	}
	h.when[who] = append(h.when[who], now)
	return false
}

// mayHandIn reports whether the person may say what an image is made of:
// everyone who may operate everything, and otherwise only for an image that a
// Server or Stack they may operate uses. It answers the request when not.
func (m *Module) mayHandIn(w http.ResponseWriter, r *http.Request, repository, stackID string) bool {
	all, envs, ok := m.everywhere(w, r)
	if !ok {
		return false
	}
	ctx, reach := r.Context(), platform.Reaching(r, "execute")
	named := false
	if stackID != "" {
		var found bool
		if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM stacks WHERE id::text=$1 AND ($2 OR environment_id::text=ANY($3)))`, stackID, all, envs).Scan(&found); err != nil || !found || !reach("stack", stackID) {
			platform.Error(w, 400, "The Stack was not found")
			return false
		}
		if m.StackNames != nil {
			var err error
			if named, err = m.StackNames(ctx, stackID, repository); err != nil {
				fail(w, "read the Stack")
				return false
			}
		}
	}
	if named || all && platform.Everything(reach) {
		return true
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT environment_id::text,reference FROM supply_images WHERE $1 OR environment_id::text=ANY($2)`, all, envs)
	if err != nil {
		fail(w, "read what you may operate")
		return false
	}
	type use struct{ Server, Reference string }
	uses, err := pgx.CollectRows(rows, pgx.RowToStructByPos[use])
	if err != nil {
		fail(w, "read what you may operate")
		return false
	}
	if !slices.ContainsFunc(uses, func(u use) bool { return repositoryOf(u.Reference) == repository && reach("server", u.Server) }) {
		platform.Error(w, 403, "You may hand in component lists only for images that a Server or Stack you may operate uses")
		return false
	}
	return true
}

func (m *Module) addDocument(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	settings, err := m.settings(ctx)
	if err != nil {
		fail(w, "read the settings")
		return
	}
	if m.hand.over(u.ID, settings.SBOMPerHour, m.now()) {
		w.Header().Set("Retry-After", "600")
		platform.Error(w, 429, "Too many component lists in the last hour. Try again later")
		return
	}
	limit := settings.SBOMLimitMiB << 20
	var in SBOMInput
	// Inside the request the document is a JSON string, whose quotes and
	// line breaks take twice the space.
	if !platform.DecodeLimit(w, r, &in, int64(limit)*3/2+64<<10) {
		return
	}
	in.Image = strings.TrimSpace(in.Image)
	name, _, digest := imageref.Split(in.Image)
	if !imageref.Valid(in.Image) || !imageref.ValidDigest(digest) {
		platform.Error(w, 400, "Name the image with its digest, such as registry.example.com/team/web@sha256:…")
		return
	}
	if len(in.Content) > limit {
		platform.Error(w, 400, "The component list is larger than the settings allow")
		return
	}
	repository := imageref.Full(name)
	if !m.mayHandIn(w, r, repository, in.StackID) {
		return
	}
	content := []byte(in.Content)
	parsed, err := software.Parse(content)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	artifact, err := m.SaveSBOM(software.WithParsed(ctx, content, parsed), u, repository, []string{repository + "@" + digest}, content, parsed.Format, len(parsed.Components))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	d := Document{ID: platform.ID(), SBOMID: artifact, Repository: repository, Digest: digest, StackID: in.StackID, Format: parsed.Format, Components: len(parsed.Components), CreatedAt: m.now(), CreatedBy: u.Username}
	if !m.change(w, r, "supply-chain.sbom.add", repository+"@"+digest, nil, map[string]any{"format": d.Format, "sbom": artifact}, func(tx pgx.Tx) (int64, error) {
		var stack any
		if in.StackID != "" {
			stack = in.StackID
		}
		err := tx.QueryRow(ctx, `INSERT INTO supply_documents(id,artifact_id,repository,digest,stack_id,format,created_at,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT(repository,digest,format) DO UPDATE SET artifact_id=EXCLUDED.artifact_id,stack_id=EXCLUDED.stack_id,created_at=EXCLUDED.created_at,created_by=EXCLUDED.created_by RETURNING id::text`,
			d.ID, artifact, repository, digest, stack, d.Format, d.CreatedAt, d.CreatedBy).Scan(&d.ID)
		return 1, err
	}) {
		return
	}
	platform.JSON(w, 201, d)
}
