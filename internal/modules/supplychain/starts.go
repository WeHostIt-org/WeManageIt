package supplychain

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
	"wemanageit/internal/signing"
)

// Containers that start without a deployment through Core: after a reboot,
// by a restart policy, by a command typed on the server, or while Core is
// away. Agents watch for them (agentprotocol.ImageRulesTask). Each gets the
// rules for its server and the images there that meet them, and asks about
// the rest.

// Version 3: what agents do about starts, what each one runs, and images an
// administrator or a rollback allowed on one server.
const schemaV3 = `ALTER TABLE supply_settings ADD COLUMN starts text NOT NULL DEFAULT 'allow' CHECK(starts IN ('allow','warn','stop'));
CREATE TABLE supply_agents(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,revision text NOT NULL DEFAULT '',sent_at timestamptz,error text NOT NULL DEFAULT '');
CREATE TABLE supply_allowed(environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,image_id text NOT NULL,reference text NOT NULL,reason text NOT NULL,created_at timestamptz NOT NULL,created_by text NOT NULL,
 PRIMARY KEY(environment_id,image_id));`

const (
	// startsEvery is how often rules that did not change are sent again: an
	// agent may have lost them.
	startsEvery = time.Hour
	// startsPerHour bounds what one agent may have recorded.
	startsPerHour = 200
	outsideOf     = " (started outside a deployment)"
)

// AllowedImage is an image that may start on one server whatever the rules
// say.
type AllowedImage struct {
	EnvironmentID string    `json:"environmentId"`
	ImageID       string    `json:"imageId"`
	Reference     string    `json:"reference"`
	Reason        string    `json:"reason"`
	CreatedAt     time.Time `json:"createdAt"`
	CreatedBy     string    `json:"createdBy"`
}

// RefusedImage is one on a server that would not be let start again.
type RefusedImage struct {
	ImageID    string   `json:"imageId"`
	References []string `json:"references"`
	// Outcome is warned or blocked.
	Outcome string   `json:"outcome"`
	Reasons []string `json:"reasons"`
}

// StartServer is a server with what its agent holds starts to.
type StartServer struct {
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	// Watching reports that its agent has the rules as they are now; Error
	// is why it does not.
	Watching bool       `json:"watching"`
	SentAt   *time.Time `json:"sentAt"`
	Error    string     `json:"error"`
	// Images are those that do not meet the rules, by the checks that were
	// kept, and Allowed those that may start all the same.
	Images  []RefusedImage `json:"images"`
	Allowed []AllowedImage `json:"allowed"`
}

// Starts is what happens to containers that start outside a deployment.
type Starts struct {
	// Mode is the setting: allow, warn or stop.
	Mode    string        `json:"mode"`
	Servers []StartServer `json:"servers"`
}

// standing is what the rules say about images by the checks that were kept.
type standing struct {
	rules  []Rule
	other  string
	starts string
	checks map[string]Check
}

func (m *Module) standing(ctx context.Context) (standing, error) {
	s := standing{checks: map[string]Check{}}
	var err error
	if s.rules, s.other, err = m.enforced(ctx); err != nil {
		return s, err
	}
	settings, err := m.settings(ctx)
	if err != nil {
		return s, err
	}
	s.starts = settings.Starts
	_, trust, err := m.trust(ctx)
	if err != nil {
		return s, err
	}
	// However old: a registry that is down must not stop what ran before.
	rows, err := m.DB.Query(ctx, `SELECT result FROM supply_checks WHERE trust=$1`, trust)
	if err != nil {
		return s, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[Check])
	for _, c := range list {
		s.checks[c.Repository+"@"+c.Digest] = c
	}
	return s, err
}

// of judges an image on a server like judge does, without asking anybody.
func (s standing) of(environment string, sources []source, ref string) (outcome string, reasons []string) {
	outcome, reasons = "passed", []string{}
	refuse := func(mode, text string) {
		reasons = append(reasons, text)
		if mode == "block" {
			outcome = "blocked"
		} else if outcome == "passed" {
			outcome = "warned"
		}
	}
	covered := false
	for _, r := range s.rules {
		at := slices.DeleteFunc(slices.Clone(sources), func(x source) bool { return !r.covers(environment, x.repository) })
		if len(at) == 0 {
			continue
		}
		covered = true
		if r.NeedsSigners {
			refuse("warn", ref+": the rule "+r.Name+" is not enforced until it names its signers")
			continue
		}
		why := ""
		for _, x := range at {
			if c, ok := s.checks[x.repository+"@"+x.digest]; x.digest == "" {
				why = "it was not pulled from a registry, so nothing shows who made it"
			} else if !ok {
				why = "its signatures were not checked yet"
			} else {
				why = r.refuses(c)
			}
			if why == "" {
				break
			}
		}
		if why != "" {
			refuse(r.Mode, ref+": "+why+" (rule "+r.Name+")")
		}
	}
	if !covered && s.other != "allow" {
		refuse(s.other, ref+": no rule covers it")
	}
	return outcome, reasons
}

// serverImage is an image a server's containers use.
type serverImage struct {
	ID, Reference string
	Digests       []string
}

func (m *Module) serverImages(ctx context.Context, environment string) ([]serverImage, error) {
	rows, err := m.DB.Query(ctx, `SELECT image_id,reference,digests FROM supply_images WHERE environment_id::text=$1 ORDER BY image_id,reference`, environment)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[serverImage])
}

func (m *Module) allowed(ctx context.Context, environment string) ([]AllowedImage, error) {
	rows, err := m.DB.Query(ctx, `SELECT environment_id::text,image_id,reference,reason,created_at,created_by FROM supply_allowed WHERE environment_id::text=$1 ORDER BY reference,image_id`, environment)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AllowedImage])
}

// split sorts a server's images into those the rules accept and the others.
// One that goes by several names has to be fine under each.
func (s standing) split(environment string, images []serverImage) (accepted []string, refused []RefusedImage) {
	accepted, refused = []string{}, []RefusedImage{}
	for i := 0; i < len(images); {
		x := RefusedImage{ImageID: images[i].ID, References: []string{}, Outcome: "passed", Reasons: []string{}}
		for ; i < len(images) && images[i].ID == x.ImageID; i++ {
			outcome, reasons := s.of(environment, sourcesOf(images[i].Reference, images[i].ID, images[i].Digests), images[i].Reference)
			if x.References = append(x.References, images[i].Reference); outcome == "blocked" || x.Outcome == "passed" {
				x.Outcome = outcome
			}
			x.Reasons = append(x.Reasons, reasons...)
		}
		if x.Outcome == "passed" {
			accepted = append(accepted, x.ImageID)
		} else {
			refused = append(refused, x)
		}
	}
	return accepted, refused
}

// plan is what a server's agent has to know.
func (s standing) plan(environment string, images []serverImage, allowed []AllowedImage) agentprotocol.ImageRules {
	p := agentprotocol.ImageRules{Mode: s.starts, Other: s.other, Rules: []agentprotocol.ImageRule{}, Accepted: []string{}}
	for _, r := range s.rules {
		if len(r.EnvironmentIDs) > 0 && !slices.Contains(r.EnvironmentIDs, environment) {
			continue
		}
		mode := r.Mode
		if r.NeedsSigners {
			mode = "warn"
		}
		p.Rules = append(p.Rules, agentprotocol.ImageRule{Name: r.Name, Images: r.Images, Mode: mode})
	}
	if len(p.Rules) == 0 && p.Other == "allow" {
		p.Mode = agentprotocol.ImageStartsAllow
	}
	if p.Mode == agentprotocol.ImageStartsAllow {
		p.Rules, p.Other = []agentprotocol.ImageRule{}, "allow"
	} else {
		p.Accepted, _ = s.split(environment, images)
		for _, a := range allowed {
			p.Accepted = append(p.Accepted, a.ImageID)
		}
		slices.Sort(p.Accepted)
		p.Accepted = slices.Compact(p.Accepted)
	}
	p.Revision = strings.TrimPrefix(signing.Digest(jsonOf(p)), "sha256:")[:16]
	return p
}

// sendStarts gives agents the rules for what starts on their servers: those
// whose rules changed, and once in a while all of them. An empty list means
// every server that runs images.
func (m *Module) sendStarts(ctx context.Context, only []string) error {
	if m.Tell == nil {
		return nil
	}
	s, err := m.standing(ctx)
	if err != nil {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,COALESCE(a.revision,''),a.sent_at,COALESCE(a.error,'') FROM environments e LEFT JOIN supply_agents a ON a.environment_id=e.id
 WHERE EXISTS(SELECT 1 FROM agents g WHERE g.id::text=e.id::text AND g.approved AND NOT g.revoked) AND e.kind='docker' AND (cardinality($1::text[])=0 OR e.id::text=ANY($1)) ORDER BY e.id`, append([]string{}, only...))
	if err != nil {
		return err
	}
	type agent struct {
		ID, Revision string
		SentAt       *time.Time
		Error        string
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[agent])
	if err != nil {
		return err
	}
	for _, a := range list {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Nobody is told that nothing is to be done, unless something was.
		if s.starts == agentprotocol.ImageStartsAllow && a.Revision == "" {
			continue
		}
		images, err := m.serverImages(ctx, a.ID)
		if err != nil {
			return err
		}
		allowed, err := m.allowed(ctx, a.ID)
		if err != nil {
			return err
		}
		p := s.plan(a.ID, images, allowed)
		if p.Revision == a.Revision && a.Error == "" && a.SentAt != nil && m.now().Sub(*a.SentAt) < startsEvery {
			continue
		}
		problem := ""
		if err = m.Tell(ctx, a.ID, p); err != nil {
			problem = sentence(err)
		}
		if _, err = m.DB.Exec(ctx, `INSERT INTO supply_agents(environment_id,revision,sent_at,error) VALUES($1,CASE WHEN $4='' THEN $2 ELSE '' END,$3,$4)
 ON CONFLICT(environment_id) DO UPDATE SET revision=CASE WHEN $4='' THEN $2 ELSE supply_agents.revision END,sent_at=$3,error=$4`, a.ID, p.Revision, m.now(), problem); err != nil {
			return err
		}
	}
	return nil
}

// tellSoon sends the rules after a change, without holding up the answer.
func (m *Module) tellSoon(ctx context.Context, only ...string) {
	if m.Tell == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		// What fails here is sent with the next round.
		_ = m.sendStarts(ctx, only)
	}()
}

// allowRestored keeps the images of a rollback, so that they may start again
// later: putting back what ran before is always possible.
func (m *Module) allowRestored(ctx context.Context, env environments.Environment, refs func() ([]Candidate, error), g gate) {
	if g.quiet {
		return
	}
	images, err := refs()
	if err != nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	for _, i := range images {
		if _, id, _ := g.resolve(ctx, env, i); id != "" {
			_ = m.allow(ctx, m.DB, AllowedImage{EnvironmentID: env.ID, ImageID: id, Reference: i.Reference, Reason: "A rollback put it back", CreatedBy: "system"})
		}
	}
	m.tellSoon(ctx, env.ID)
}

func (m *Module) allow(ctx context.Context, db platform.Execer, a AllowedImage) error {
	_, err := db.Exec(ctx, `INSERT INTO supply_allowed(environment_id,image_id,reference,reason,created_at,created_by) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(environment_id,image_id) DO UPDATE SET reference=EXCLUDED.reference,reason=EXCLUDED.reason,created_at=EXCLUDED.created_at,created_by=EXCLUDED.created_by`, a.EnvironmentID, a.ImageID, a.Reference, a.Reason, m.now(), a.CreatedBy)
	return err
}

// ---- what agents ask ------------------------------------------------------

// AgentPost answers an agent's post about containers that started.
func (m *Module) AgentPost(ctx context.Context, agent, action string, body []byte) (any, int) {
	if action != "started" {
		return "Unknown agent operation", 404
	}
	var in agentprotocol.ImageStarts
	if json.Unmarshal(body, &in) != nil || len(in.Starts) > 50 {
		return "Invalid request", 400
	}
	// A registry may have to be read, which takes longer than the agent
	// waits: it asks again, and finds the result.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	out := agentprotocol.ImageVerdicts{Verdicts: []agentprotocol.ImageVerdict{}}
	env, err := m.Environment(ctx, agent)
	if err != nil {
		return "Could not read the server", 500
	}
	for _, x := range in.Starts {
		x.Name, x.Reference = short(x.Name, 200), short(x.Reference, 500)
		if !imageID.MatchString(x.ImageID) || x.Reference == "" || x.At.IsZero() {
			return "Invalid start", 400
		}
		v, err := m.asked(ctx, env, x)
		if err != nil {
			return "Could not check the image", 500
		}
		out.Verdicts = append(out.Verdicts, v)
	}
	return out, 200
}

// asked answers for one start. The same container asked about twice at once
// is judged once.
func (m *Module) asked(ctx context.Context, env environments.Environment, x agentprotocol.ImageStart) (agentprotocol.ImageVerdict, error) {
	lock, _ := m.asking.LoadOrStore(env.ID, make(chan struct{}, 1))
	turn := lock.(chan struct{})
	select {
	case turn <- struct{}{}:
	case <-ctx.Done():
		return agentprotocol.ImageVerdict{}, ctx.Err()
	}
	defer func() { <-turn }()
	fine := agentprotocol.ImageVerdict{Accepted: true, Reasons: []string{}}
	s, err := m.standing(ctx)
	if err != nil {
		return fine, err
	}
	if s.starts == agentprotocol.ImageStartsAllow {
		return fine, nil
	}
	subject := "container " + x.Name + outsideOf
	if x.Stopped && !x.Decided {
		// Core refused it a moment ago, which was recorded then.
		return agentprotocol.ImageVerdict{Reasons: []string{}}, m.audit(ctx, platform.AuditEntry{Actor: "system", Action: "supply-chain.stopped", Resource: env.Name + " " + subject, Outcome: "success", Category: "change", Details: map[string]any{"image": x.Reference, "imageId": x.ImageID}})
	}
	allowed, err := m.allowed(ctx, env.ID)
	if err != nil {
		return fine, err
	}
	permitted := slices.ContainsFunc(allowed, func(a AllowedImage) bool { return a.ImageID == x.ImageID })
	if permitted && !x.Decided {
		return fine, nil
	}
	image, err := m.Inspect(ctx, env, x.ImageID)
	if err != nil {
		image.ID, image.Digests = x.ImageID, nil
	}
	outcome, reasons := s.of(env.ID, sourcesOf(x.Reference, image.ID, image.Digests), x.Reference)
	if !x.Decided && outcome == "passed" {
		return fine, nil
	}
	var recorded int
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FROM supply_decisions WHERE environment_id::text=$1 AND at>$2 AND right(subject,length($3))=$3`, env.ID, m.now().Add(-time.Hour), outsideOf).Scan(&recorded); err != nil {
		return fine, err
	}
	if recorded >= startsPerHour {
		return agentprotocol.ImageVerdict{Accepted: outcome != "blocked" || s.starts != agentprotocol.ImageStartsStop, Reasons: reasons}, nil
	}
	if x.Decided {
		outcome = "warned"
		first := "The agent decided by itself, because Core could not be reached: the container kept running"
		if x.Stopped {
			outcome, first = "blocked", "The agent decided by itself, because Core could not be reached: it stopped the container"
		}
		if permitted || len(reasons) == 0 {
			reasons = []string{x.Reference + ": it may start here now"}
		}
		at := x.At
		if at.After(m.now()) {
			at = m.now()
		}
		// A repeated post is the same start.
		return fine, m.decided(ctx, env, subject, outcome, append([]string{first}, reasons...), at)
	}
	_, err = m.judge(ctx, env, subject, func() ([]Candidate, error) { return []Candidate{{Reference: x.Reference, ID: x.ImageID}}, nil },
		gate{resolve: m.onServer, ids: []string{env.ID}, quiet: true, again: true, soft: s.starts == agentprotocol.ImageStartsWarn}, io.Discard)
	if errors.Is(err, ErrBlocked) {
		return agentprotocol.ImageVerdict{Reasons: []string{strings.TrimPrefix(err.Error(), ErrBlocked.Error()+": ")}}, nil
	}
	return fine, err
}

// short keeps what an agent named within bounds.
func short(s string, most int) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
	if r := []rune(s); len(r) > most {
		s = string(r[:most])
	}
	return s
}

func (m *Module) audit(ctx context.Context, e platform.AuditEntry) error {
	if m.Audit == nil {
		return nil
	}
	return m.Audit(ctx, e)
}

// decided records what an agent did while Core was away, once.
func (m *Module) decided(ctx context.Context, env environments.Environment, subject, outcome string, reasons []string, at time.Time) error {
	tag, err := m.DB.Exec(ctx, `INSERT INTO supply_decisions(id,at,environment_id,environment,subject,outcome,reasons) SELECT $1,$2,$3::uuid,$4,$5,$6,$7
 WHERE NOT EXISTS(SELECT 1 FROM supply_decisions WHERE environment_id=$3::uuid AND subject=$5 AND at=$2::timestamptz)`, platform.ID(), at.UTC().Truncate(time.Microsecond), env.ID, env.Name, subject, outcome, reasons)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return m.audit(ctx, platform.AuditEntry{Actor: "system", Action: "supply-chain.gate", Resource: env.Name + " " + subject, Outcome: outcome, Category: "change", Details: map[string]any{"reasons": reasons}})
}

// ---- routes ---------------------------------------------------------------

func (m *Module) startsPage(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	all, envs, ok := m.everywhere(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	s, err := m.standing(ctx)
	out := Starts{Mode: s.starts, Servers: []StartServer{}}
	if err == nil {
		var rows pgx.Rows
		if rows, err = m.DB.Query(ctx, `SELECT e.id::text,e.name,COALESCE(a.revision,''),a.sent_at,COALESCE(a.error,''),EXISTS(SELECT 1 FROM agents g WHERE g.id::text=e.id::text AND NOT g.revoked) FROM environments e LEFT JOIN supply_agents a ON a.environment_id=e.id
 WHERE EXISTS(SELECT 1 FROM supply_images i WHERE i.environment_id=e.id) AND ($1 OR e.id::text=ANY($2)) ORDER BY lower(e.name)`, all, envs); err == nil {
			var x StartServer
			var revision string
			var agent bool
			revisions := map[string]string{}
			_, err = pgx.ForEachRow(rows, []any{&x.EnvironmentID, &x.Name, &revision, &x.SentAt, &x.Error, &agent}, func() error {
				if !agent {
					x.Error = "It has no agent, so nothing watches what starts there."
				}
				revisions[x.EnvironmentID] = revision
				out.Servers = append(out.Servers, x)
				return nil
			})
			for i := range out.Servers {
				if err != nil {
					break
				}
				v := &out.Servers[i]
				var images []serverImage
				if images, err = m.serverImages(ctx, v.EnvironmentID); err != nil {
					break
				}
				if v.Allowed, err = m.allowed(ctx, v.EnvironmentID); err != nil {
					break
				}
				_, v.Images = s.split(v.EnvironmentID, images)
				v.Images = slices.DeleteFunc(v.Images, func(x RefusedImage) bool {
					return slices.ContainsFunc(v.Allowed, func(a AllowedImage) bool { return a.ImageID == x.ImageID })
				})
				p := s.plan(v.EnvironmentID, images, v.Allowed)
				v.Watching = p.Mode != agentprotocol.ImageStartsAllow && v.Error == "" && p.Revision == revisions[v.EnvironmentID]
			}
		}
	}
	if err != nil {
		fail(w, "load what may start")
		return
	}
	platform.JSON(w, 200, out)
}

// AllowInput names an image on a server that may start whatever the rules
// say.
type AllowInput struct {
	EnvironmentID string `json:"environmentId"`
	ImageID       string `json:"imageId"`
	Reason        string `json:"reason"`
}

func (m *Module) allowImage(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	var in AllowInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || len(in.Reason) > 500 {
		platform.Error(w, 400, "Say why it may start, in at most 500 characters")
		return
	}
	ctx := r.Context()
	images, err := m.serverImages(ctx, in.EnvironmentID)
	if err != nil {
		fail(w, "allow the image")
		return
	}
	at := slices.IndexFunc(images, func(i serverImage) bool { return i.ID == in.ImageID })
	if at < 0 {
		platform.Error(w, 404, "No container on that server uses the image")
		return
	}
	a := AllowedImage{EnvironmentID: in.EnvironmentID, ImageID: in.ImageID, Reference: images[at].Reference, Reason: in.Reason, CreatedAt: m.now(), CreatedBy: platform.CurrentUser(r).Username}
	if !m.change(w, r, "supply-chain.allow-start", a.Reference, nil, a, func(tx pgx.Tx) (int64, error) { return 1, m.allow(ctx, tx, a) }) {
		return
	}
	m.tellSoon(ctx, a.EnvironmentID)
	platform.JSON(w, 200, a)
}

func (m *Module) disallowImage(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	ctx, environment, id := r.Context(), r.PathValue("environment"), r.PathValue("image")
	if !m.change(w, r, "supply-chain.end-allow-start", id, map[string]string{"environmentId": environment, "imageId": id}, nil, func(tx pgx.Tx) (int64, error) {
		tag, err := tx.Exec(ctx, `DELETE FROM supply_allowed WHERE environment_id::text=$1 AND image_id=$2`, environment, id)
		return tag.RowsAffected(), err
	}) {
		return
	}
	m.tellSoon(ctx, environment)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
