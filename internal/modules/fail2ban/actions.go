package fail2ban

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/intrusion"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// requestTimeout bounds a request's run; one still unfinished this long
// after it started was interrupted (its Core stopped).
const requestTimeout = 10 * time.Minute

// ApprovalKind is the kind of approvals Fail2ban requests wait for.
const ApprovalKind = "fail2ban"

// ActionInput asks to ban or unban Address. On one Server, Jail names the
// jail (unbanning without one lifts the ban in every jail). Across the
// fleet, Servers lists where (every Server banning it when unbanning
// without any).
type ActionInput struct {
	Address string   `json:"address"`
	Jail    string   `json:"jail"`
	Servers []string `json:"servers"`
}

// Step is one ban or unban a request makes.
type Step struct {
	EnvironmentID string `json:"environmentId"`
	Server        string `json:"server"`
	Jail          string `json:"jail"`
	// State is pending, done or failed.
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

// Request is a ban or unban someone asked for.
type Request struct {
	ID          string     `json:"id"`
	Op          string     `json:"op"`
	Address     string     `json:"address"`
	Jail        string     `json:"jail"`
	Steps       []Step     `json:"steps"`
	State       string     `json:"state"`
	ApprovalID  string     `json:"approvalId,omitempty"`
	Message     string     `json:"message,omitempty"`
	RequestedBy string     `json:"requestedBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
}

// protected are the ranges never banned: the settings' list, WeManageIt's
// own address and the requester's address.
func (m *Module) protected(ctx context.Context, s Settings, client string) []netip.Prefix {
	public := ""
	if m.PublicURL != nil {
		public = m.PublicURL(ctx)
	}
	return intrusion.Protected(ctx, s.Protected, client, public)
}

func covers(ranges []netip.Prefix, a netip.Addr) bool { return intrusion.Covers(ranges, a) }

// needsApproval reports whether the policy holds a request.
func needsApproval(s Settings, op string) bool { return s.Approval.Needs(op) }

func (m *Module) serverAction(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !platform.RequireRole(w, r, "admin", "operator") {
			return
		}
		var in ActionInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
			platform.Error(w, 400, "Invalid request")
			return
		}
		// The route's own authorization already checked this Server.
		in.Servers = []string{r.PathValue("id")}
		m.request(w, r, op, in, false)
	}
}

func (m *Module) fleetAction(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !platform.RequireRole(w, r, "admin", "operator") {
			return
		}
		var in ActionInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&in); err != nil || len(in.Servers) > 1000 {
			platform.Error(w, 400, "Invalid request")
			return
		}
		m.request(w, r, op, in, true)
	}
}

// BanService is Fail2ban bans for other parts of WeManageIt (Firewall
// active response). It goes through the same checks as the HTTP API: an
// administrator or operator, protected addresses refused, the Servers the
// person may run things on only, Approvals when the policy asks, audited
// and kept as a request. It does not ask for a recent sign-in; callers
// acting on several Servers at once ask for one first.
type BanService interface {
	// AddBan bans in.Address in in.Jail on in.Servers; client is the
	// requester's address, which is never banned.
	AddBan(ctx context.Context, u platform.User, client string, in ActionInput) (Request, error)
	// RemoveBan lifts the ban on in.Address on in.Servers (every Server
	// banning it when empty), in in.Jail or every jail.
	RemoveBan(ctx context.Context, u platform.User, client string, in ActionInput) (Request, error)
}

var _ BanService = (*Module)(nil)

// AddBan implements BanService.
func (m *Module) AddBan(ctx context.Context, u platform.User, client string, in ActionInput) (Request, error) {
	return m.submit(ctx, nil, nil, u, client, "ban", in, true)
}

// RemoveBan implements BanService.
func (m *Module) RemoveBan(ctx context.Context, u platform.User, client string, in ActionInput) (Request, error) {
	return m.submit(ctx, nil, nil, u, client, "unban", in, true)
}

// refusal is a request refused, with its HTTP status.
type refusal struct {
	code int
	msg  string
}

func (e *refusal) Error() string { return e.msg }

// request checks a ban or unban, records it and runs it, or opens an
// approval when the policy asks for one.
func (m *Module) request(w http.ResponseWriter, r *http.Request, op string, in ActionInput, fleet bool) {
	req, err := m.submit(r.Context(), w, r, platform.CurrentUser(r), platform.ClientAddress(r), op, in, fleet)
	if err != nil {
		var rf *refusal
		switch {
		case errors.As(err, &rf):
			platform.Error(w, rf.code, rf.msg)
		case errors.Is(err, errAnswered):
		default:
			platform.Error(w, 500, "Could not record the request")
		}
		return
	}
	platform.JSON(w, 202, req)
}

// errAnswered is a request StepUp already answered.
var errAnswered = errors.New("answered")

// submit checks, records and launches a ban or unban. w and r are the HTTP
// request when there is one (for the recent sign-in a fleet request may
// need, and the audit entry's details).
func (m *Module) submit(ctx context.Context, w http.ResponseWriter, r *http.Request, u platform.User, client, op string, in ActionInput, fleet bool) (Request, error) {
	if u.Role != "admin" && u.Role != "operator" {
		return Request{}, &refusal{403, "Banning and unbanning in Fail2ban needs an administrator or operator"}
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(in.Address))
	if err != nil || addr.Zone() != "" {
		return Request{}, &refusal{400, "Give one IPv4 or IPv6 address"}
	}
	addr = addr.Unmap()
	in.Jail = strings.TrimSpace(in.Jail)
	if op == "ban" && in.Jail == "" {
		return Request{}, &refusal{400, "Choose the jail to ban the address in"}
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return Request{}, err
	}
	if op == "ban" && covers(m.protected(ctx, s, client), addr) {
		entry := platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "fail2ban.ban", Resource: addr.String(), Outcome: "denied", Details: map[string]any{"reason": "protected"}}
		if r != nil {
			entry = platform.Entry(r, "fail2ban.ban", addr.String(), "denied", map[string]any{"reason": "protected"})
		}
		_ = platform.WriteAudit(ctx, m.DB, entry)
		return Request{}, &refusal{400, "This address is protected: it is WeManageIt's own, yours or on the Fail2ban Never Ban list"}
	}
	steps, err := m.plan(ctx, u, op, addr, in, fleet)
	if err != nil {
		return Request{}, &refusal{400, err.Error()}
	}
	servers := map[string]bool{}
	for _, st := range steps {
		servers[st.EnvironmentID] = true
	}
	if r != nil && fleet && len(servers) > 1 && s.StepUpFleet && m.StepUp != nil && !m.StepUp(w, r) {
		return Request{}, errAnswered
	}
	req := Request{ID: platform.ID(), Op: op, Address: addr.String(), Jail: in.Jail, Steps: steps, State: "queued", RequestedBy: u.Username, CreatedAt: m.now()}
	raw, _ := json.Marshal(steps)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return req, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO fail2ban_requests(id,op,jail,address,targets,state,requested_by,requested_by_name,requested_by_role,created_at)
 VALUES($1,$2,$3,$4,$5,'queued',$6,$7,$8,$9)`, req.ID, op, in.Jail, req.Address, raw, u.ID, u.Username, u.Role, req.CreatedAt); err != nil {
		return req, err
	}
	details := map[string]any{"address": req.Address, "jail": in.Jail, "servers": len(servers), "request": req.ID}
	if needsApproval(s, op) && m.OpenApproval != nil {
		verb := map[string]string{"ban": "Ban", "unban": "Unban"}[op]
		where := fmt.Sprintf("%d Servers", len(servers))
		if len(servers) == 1 {
			where = steps[0].Server
		}
		a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: firstNonEmpty(s.Approval.Workspace, workspaces.DefaultID), Kind: ApprovalKind, RunID: req.ID, Key: "request",
			SourceID: req.ID, SourceName: "Fail2ban", Title: fmt.Sprintf("Fail2ban: %s %s on %s", verb, req.Address, where),
			Description:  fmt.Sprintf("%s asks to %s %s (%d jails on %d Servers).", u.Username, op, req.Address, len(steps), len(servers)),
			DisallowSelf: s.Approval.NoSelfApproval, Groups: s.Approval.Groups, Roles: []string{"admin", "operator"},
			Timeout: time.Duration(s.Approval.ExpiresHours) * time.Hour, StartedBy: u})
		if err != nil {
			return req, &refusal{400, err.Error()}
		}
		req.State, req.ApprovalID = "approval", a.ID
		if _, err = tx.Exec(ctx, `UPDATE fail2ban_requests SET state='approval',approval_id=$2 WHERE id=$1`, req.ID, a.ID); err != nil {
			return req, err
		}
		details["approval"] = a.ID
	}
	if err = publishRequest(ctx, tx, steps); err != nil {
		return req, err
	}
	entry := platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "fail2ban." + op, Resource: req.Address, Outcome: "success", Details: details}
	if r != nil {
		entry = platform.Entry(r, "fail2ban."+op, req.Address, "success", details)
	}
	if err = platform.WriteAudit(ctx, tx, entry); err != nil {
		return req, err
	}
	if err = tx.Commit(ctx); err != nil {
		return req, err
	}
	if req.State == "queued" {
		m.launch(req.ID)
	}
	return req, nil
}

// launch runs a queued request in the background on this Core. Requests
// are not Executions, which only administrators may start: operators ban
// and unban too. The request records its progress and each step's result.
func (m *Module) launch(id string) {
	if m.Launch != nil {
		m.Launch(id)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		_ = m.execute(ctx, id)
	}()
}

// publishRequest tells open views about a new request.
func publishRequest(ctx context.Context, tx pgx.Tx, steps []Step) error {
	seen := map[string]bool{}
	for _, s := range steps {
		if !seen[s.EnvironmentID] {
			seen[s.EnvironmentID] = true
			if err := live.Publish(ctx, tx, "/environments/"+s.EnvironmentID+"/fail2ban"); err != nil {
				return err
			}
		}
	}
	return live.Publish(ctx, tx, "/fail2ban/requests")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// plan works out the steps of a request: the jails to ban in or to lift
// the ban from, on the Servers asked for that the person may run things
// on and where Fail2ban was read.
func (m *Module) plan(ctx context.Context, u platform.User, op string, addr netip.Addr, in ActionInput, fleet bool) ([]Step, error) {
	var steps []Step
	if op == "ban" {
		rows, err := m.DB.Query(ctx, `SELECT j.environment_id::text,e.name,j.jail FROM fail2ban_jails j JOIN environments e ON e.id=j.environment_id
 JOIN fail2ban_servers s ON s.environment_id=j.environment_id AND s.state='ok'
 WHERE j.jail=$1 AND j.environment_id::text = ANY($2) ORDER BY e.name`, in.Jail, in.Servers)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var s Step
			if rows.Scan(&s.EnvironmentID, &s.Server, &s.Jail) == nil {
				s.State = "pending"
				steps = append(steps, s)
			}
		}
		rows.Close()
	} else {
		q := `SELECT b.environment_id::text,e.name,b.jail FROM fail2ban_bans b JOIN environments e ON e.id=b.environment_id
 WHERE b.address=$1 AND ($2::text[] IS NULL OR b.environment_id::text = ANY($2)) AND ($3='' OR b.jail=$3) ORDER BY e.name,b.jail`
		var servers []string
		if len(in.Servers) > 0 {
			servers = in.Servers
		}
		rows, err := m.DB.Query(ctx, q, addr.String(), servers, in.Jail)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var s Step
			if rows.Scan(&s.EnvironmentID, &s.Server, &s.Jail) == nil {
				s.State = "pending"
				steps = append(steps, s)
			}
		}
		rows.Close()
		// A ban Fail2ban made since the last read is still lifted from the
		// jail named.
		if len(steps) == 0 && in.Jail != "" && len(in.Servers) == 1 {
			var s Step
			if m.DB.QueryRow(ctx, `SELECT j.environment_id::text,e.name,j.jail FROM fail2ban_jails j JOIN environments e ON e.id=j.environment_id
 WHERE j.environment_id::text=$1 AND j.jail=$2`, in.Servers[0], in.Jail).Scan(&s.EnvironmentID, &s.Server, &s.Jail) == nil {
				s.State = "pending"
				steps = append(steps, s)
			}
		}
	}
	if fleet && m.CanExecute != nil {
		kept := steps[:0]
		for _, s := range steps {
			if m.CanExecute(ctx, u.ID, "server", s.EnvironmentID) {
				kept = append(kept, s)
			}
		}
		steps = kept
	}
	if len(steps) == 0 {
		if op == "ban" {
			return nil, errors.New("No chosen Server where Fail2ban runs has a jail " + fmt.Sprintf("%q", in.Jail))
		}
		return nil, errors.New("This address is not banned on any chosen Server")
	}
	if len(steps) > 2000 {
		return nil, errors.New("A request reaches at most 2,000 jails")
	}
	return steps, nil
}

// ApprovalResolved runs an approved request, or closes a rejected,
// expired or cancelled one.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	if a.State != "approved" {
		tag, err := m.DB.Exec(ctx, `UPDATE fail2ban_requests SET state='rejected',message=$2,finished_at=$3 WHERE id::text=$1 AND state='approval'`, a.RunID, a.Failure(), m.now())
		if err == nil && tag.RowsAffected() > 0 {
			_ = live.Publish(ctx, m.DB, "/fail2ban/requests")
		}
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE fail2ban_requests SET state='queued' WHERE id::text=$1 AND state='approval'`, a.RunID)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	_ = live.Publish(ctx, m.DB, "/fail2ban/requests")
	m.launch(a.RunID)
}

// execute makes a request's bans or unbans, one jail at a time, recording
// each as an event and in the audit log, then reads the Servers again.
func (m *Module) execute(ctx context.Context, id string) error {
	var op, address, actor, name string
	var raw []byte
	tag, err := m.DB.Exec(ctx, `UPDATE fail2ban_requests SET state='running',started_at=$2 WHERE id::text=$1 AND state='queued'`, id, m.now())
	if err != nil || tag.RowsAffected() == 0 {
		return errors.New("The Fail2ban request is not waiting to run")
	}
	if err := m.DB.QueryRow(ctx, `SELECT op,host(address),targets,requested_by,requested_by_name FROM fail2ban_requests WHERE id::text=$1`, id).
		Scan(&op, &address, &raw, &actor, &name); err != nil {
		return errors.New("The Fail2ban request is gone")
	}
	var steps []Step
	if err := json.Unmarshal(raw, &steps); err != nil {
		return err
	}
	_ = live.Publish(ctx, m.DB, "/fail2ban/requests")
	failed, refresh := 0, map[string]target{}
	for i := range steps {
		s := &steps[i]
		if ctx.Err() != nil {
			s.State, s.Message = "failed", "Cancelled"
			failed++
			continue
		}
		agent, err := m.agentOf(ctx, s.EnvironmentID)
		var res agentprotocol.Fail2banActionResult
		if err == nil {
			res, err = m.Act(ctx, agent, agentprotocol.Fail2banAction{Op: op, Jail: s.Jail, Address: address})
		}
		switch {
		case err != nil:
			s.State, s.Message = "failed", err.Error()
		case !res.OK:
			s.State, s.Message = "failed", res.Message
		default:
			s.State = "done"
		}
		outcome := "success"
		if s.State == "failed" {
			failed++
			outcome = "failed"
		} else {
			m.recordAction(ctx, s.EnvironmentID, s.Jail, address, op, name)
		}
		refresh[s.EnvironmentID] = target{ID: s.EnvironmentID, Name: s.Server, Agent: agent}
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: name, ActorID: actor, Action: "fail2ban." + op + ".run", Resource: address, Outcome: outcome, Category: "execution",
			Details: map[string]any{"request": id, "server": s.Server, "environmentId": s.EnvironmentID, "jail": s.Jail, "message": s.Message}})
	}
	state := "done"
	switch {
	case failed == len(steps):
		state = "failed"
	case failed > 0:
		state = "partial"
	}
	raw, _ = json.Marshal(steps)
	_, _ = m.DB.Exec(ctx, `UPDATE fail2ban_requests SET state=$2,results=$3,targets=$3,finished_at=$4 WHERE id::text=$1`, id, state, raw, m.now())
	_ = live.Publish(ctx, m.DB, "/fail2ban/requests")
	// Read the Servers again, so their tabs show the result.
	for _, t := range refresh {
		if t.Agent != "" && m.Status != nil {
			_ = m.poll(ctx, t)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d failed", failed, len(steps))
	}
	return nil
}

// recordAction records a ban or unban WeManageIt made, and shows it at
// once without waiting for the next read.
func (m *Module) recordAction(ctx context.Context, env, jail, address, op, actor string) {
	now := m.now()
	kind := op
	_, _ = m.DB.Exec(ctx, `INSERT INTO fail2ban_events(environment_id,jail,address,kind,source,actor,at) VALUES($1,$2,$3,$4,'wemanageit',$5,$6)`, env, jail, address, kind, actor, now)
	if op == "ban" {
		_, _ = m.DB.Exec(ctx, `INSERT INTO fail2ban_bans(environment_id,jail,address,banned_at,first_seen) VALUES($1,$2,$3,$4,$4) ON CONFLICT DO NOTHING`, env, jail, address, now)
	} else {
		_, _ = m.DB.Exec(ctx, `DELETE FROM fail2ban_bans WHERE environment_id=$1 AND jail=$2 AND address=$3`, env, jail, address)
	}
	_ = live.Publish(ctx, m.DB, "/environments/"+env+"/fail2ban")
	_ = live.Publish(ctx, m.DB, "/fail2ban")
}

// agentOf is a Server's agent.
func (m *Module) agentOf(ctx context.Context, env string) (string, error) {
	var endpoint string
	if err := m.DB.QueryRow(ctx, `SELECT endpoint FROM environments WHERE id::text=$1`, env).Scan(&endpoint); err != nil {
		return "", errors.New("The Server is gone")
	}
	agent, ok := strings.CutPrefix(endpoint, "agent://")
	if !ok {
		return "", errNoAgent
	}
	return agent, nil
}
