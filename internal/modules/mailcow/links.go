package mailcow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// A Link shares every folder of a mailbox (Linked) with a master mailbox,
// so the master's IMAP clients and SOGo show it under Shared/<linked>/, and
// with SendAs lets the master send as the linked address. mailcow has no
// such concept: the links are kept here and applied through Dovecot ACLs
// (doveadm in the Dovecot container) and the master's sender ACL (API).
//
// Status is pending (to apply), linked, failed (retried by the next
// reconcile) or unlinking (to remove).
type Link struct {
	ID           string     `json:"id"`
	Master       string     `json:"master"`
	Linked       string     `json:"linked"`
	Rights       string     `json:"rights"`
	SendAs       bool       `json:"sendAs"`
	Status       string     `json:"status"`
	CreatedBy    string     `json:"createdBy"`
	CreatedAt    time.Time  `json:"createdAt"`
	ReconciledAt *time.Time `json:"reconciledAt"`
	Folders      int        `json:"folders"`
	Error        string     `json:"error"`
}

// LinkInput links a mailbox to a master mailbox. Rights is full (read,
// change, delete and file mail) or read.
type LinkInput struct {
	Master string `json:"master"`
	Linked string `json:"linked"`
	Rights string `json:"rights"`
	SendAs bool   `json:"sendAs"`
}

// LinkResult is a saved link and the execution applying it. Queued is
// false when an execution for the server's links was already pending or
// running; that execution, or the next reconcile, applies it.
type LinkResult struct {
	Link   Link     `json:"link"`
	Job    jobs.Job `json:"job"`
	Queued bool     `json:"queued"`
}

var emailPattern = regexp.MustCompile(`^[A-Za-z0-9._%+=-]{1,64}@[A-Za-z0-9.-]{1,253}\.[A-Za-z]{2,63}$`)

// rights are the Dovecot ACL rights each level grants.
var rights = map[string][]string{
	"full": {"lookup", "read", "write", "write-seen", "write-deleted", "insert", "post", "expunge", "create", "delete"},
	"read": {"lookup", "read"},
}

const linkColumns = `id::text,master,linked,rights,send_as,status,created_by,created_at,reconciled_at,folders,last_error`

func scanLink(row pgx.Row) (Link, error) {
	var l Link
	err := row.Scan(&l.ID, &l.Master, &l.Linked, &l.Rights, &l.SendAs, &l.Status, &l.CreatedBy, &l.CreatedAt, &l.ReconciledAt, &l.Folders, &l.Error)
	return l, err
}

func (m *Module) links(ctx context.Context, server, where string, args ...any) ([]Link, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+linkColumns+` FROM mailcow_links WHERE server_id::text=$1 `+where+` ORDER BY master,linked`, append([]any{server}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Link{}
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (m *Module) listLinks(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if _, _, err := m.server(r.Context(), r.PathValue("id")); err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	list, err := m.links(r.Context(), r.PathValue("id"), "")
	if err != nil {
		platform.Error(w, 500, "Could not load links")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) link(w http.ResponseWriter, r *http.Request) {
	c, s, ok := m.connected(w, r)
	if !ok {
		return
	}
	var in LinkInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Master, in.Linked = strings.ToLower(strings.TrimSpace(in.Master)), strings.ToLower(strings.TrimSpace(in.Linked))
	if in.Rights == "" {
		in.Rights = "full"
	}
	switch {
	case !emailPattern.MatchString(in.Master) || !emailPattern.MatchString(in.Linked):
		platform.Error(w, 400, "Enter the master and linked mailboxes as addresses")
		return
	case in.Master == in.Linked:
		platform.Error(w, 400, "A mailbox cannot be linked to itself")
		return
	case rights[in.Rights] == nil:
		platform.Error(w, 400, "Rights are full or read")
		return
	case s.EnvironmentID == "":
		platform.Error(w, 409, "Choose the server that runs mailcow in this connection's settings: links are applied with doveadm in its Dovecot container")
		return
	}
	var reverse bool
	_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM mailcow_links WHERE server_id::text=$1 AND master=$2 AND linked=$3)`, s.ID, in.Linked, in.Master).Scan(&reverse)
	if reverse {
		platform.Error(w, 409, in.Master+" is already linked to "+in.Linked+"; links go one way")
		return
	}
	for _, box := range []string{in.Master, in.Linked} {
		_, found, err := mailbox(r.Context(), c, box)
		if err != nil {
			apiError(w, err, nil)
			return
		}
		if !found {
			platform.Error(w, 400, box+" is not a mailbox on "+s.Name+"; create it first (an alias cannot be linked)")
			return
		}
	}
	u := platform.CurrentUser(r)
	l, err := scanLink(m.DB.QueryRow(r.Context(), `INSERT INTO mailcow_links(id,server_id,master,linked,rights,send_as,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT (server_id,master,linked) DO UPDATE SET rights=EXCLUDED.rights,send_as=EXCLUDED.send_as,status='pending',last_error=''
 RETURNING `+linkColumns, platform.ID(), s.ID, in.Master, in.Linked, in.Rights, in.SendAs, u.Username))
	if err != nil {
		platform.Error(w, 500, "Could not save the link")
		return
	}
	platform.Audit(m.DB, r, "mailcow.link", s.ID+":"+in.Linked+"→"+in.Master, "pending")
	m.queued(w, r, s, l, false)
}

// queued answers a link change, queueing an execution for the server's
// links unless one is already pending or running.
func (m *Module) queued(w http.ResponseWriter, r *http.Request, s Server, l Link, full bool) {
	j, err := m.queue(r.Context(), platform.CurrentUser(r), s, full)
	if errors.Is(err, jobs.ErrBusy) {
		platform.JSON(w, 200, LinkResult{Link: l})
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not queue execution")
		return
	}
	platform.JSON(w, 202, LinkResult{Link: l, Job: j, Queued: true})
}

// linkJob is a mailcow.links execution's payload: apply pending links and
// remove unlinking ones, and with Full re-apply every link.
type linkJob struct {
	Server string `json:"server"`
	Full   bool   `json:"full"`
}

func (m *Module) queue(ctx context.Context, u platform.User, s Server, full bool) (jobs.Job, error) {
	if m.Jobs == nil {
		return jobs.Job{}, errors.New("Executions are unavailable")
	}
	label := "Apply mailbox links · " + s.Name
	if full {
		label = "Reconcile mailbox links · " + s.Name
	}
	return m.Jobs.Enqueue(ctx, u, "mailcow.links", "mailcow-links:"+s.ID, label, linkJob{Server: s.ID, Full: full})
}

func (m *Module) unlink(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, _, err := m.server(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	l, err := scanLink(m.DB.QueryRow(r.Context(), `UPDATE mailcow_links SET status='unlinking',last_error='' WHERE server_id::text=$1 AND id::text=$2 RETURNING `+linkColumns, s.ID, r.PathValue("link")))
	if err != nil {
		platform.Error(w, 404, "Link not found")
		return
	}
	if s.EnvironmentID == "" {
		// Nothing was ever applied without Dovecot access.
		_, _ = m.DB.Exec(r.Context(), `DELETE FROM mailcow_links WHERE id::text=$1`, l.ID)
		platform.Audit(m.DB, r, "mailcow.unlink", s.ID+":"+l.Linked+"→"+l.Master, "success")
		platform.JSON(w, 200, LinkResult{Link: l})
		return
	}
	platform.Audit(m.DB, r, "mailcow.unlink", s.ID+":"+l.Linked+"→"+l.Master, "pending")
	m.queued(w, r, s, l, false)
}

func (m *Module) reconcile(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, _, err := m.server(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if s.EnvironmentID == "" {
		platform.Error(w, 409, "Choose the server that runs mailcow in this connection's settings first")
		return
	}
	j, err := m.queue(r.Context(), platform.CurrentUser(r), s, true)
	jobs.Accepted(w, j, err)
}

// Folder is a linked mailbox's folder and the rights its master has there.
type Folder struct {
	Name       string   `json:"name"`
	Rights     []string `json:"rights"`
	Subscribed bool     `json:"subscribed"`
}

// linkFolders reads, from Dovecot, what a link has actually granted.
func (m *Module) linkFolders(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, _, err := m.server(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	l, err := scanLink(m.DB.QueryRow(r.Context(), `SELECT `+linkColumns+` FROM mailcow_links WHERE server_id::text=$1 AND id::text=$2`, s.ID, r.PathValue("link")))
	if err != nil {
		platform.Error(w, 404, "Link not found")
		return
	}
	folders, err := m.folders(r.Context(), s, l.Linked)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	subscribed := map[string]bool{}
	if out, err := m.doveadm(r.Context(), s, "mailbox", "list", "-s", "-u", l.Master); err == nil {
		for _, f := range lines(out) {
			subscribed[f] = true
		}
	}
	out := make([]Folder, 0, len(folders))
	for i, f := range folders {
		if i == 200 {
			break
		}
		acl, err := m.doveadm(r.Context(), s, "acl", "get", "-u", l.Linked, f)
		if err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
		out = append(out, Folder{Name: f, Rights: aclRights(acl, l.Master), Subscribed: subscribed[sharedName(l.Linked, f)]})
	}
	platform.JSON(w, 200, out)
}

// aclRights reads the rights doveadm acl get lists for user=<grantee>.
func aclRights(out, grantee string) []string {
	for _, line := range lines(out) {
		fields := strings.Fields(line)
		if len(fields) > 0 && strings.EqualFold(fields[0], "user="+grantee) {
			return fields[1:]
		}
	}
	return []string{}
}

func sharedName(owner, folder string) string { return "Shared/" + owner + "/" + folder }

func lines(out string) []string {
	var list []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimRight(l, "\r"); strings.TrimSpace(l) != "" {
			list = append(list, l)
		}
	}
	return list
}

// doveadm runs doveadm with fixed arguments in the server's Dovecot
// container.
func (m *Module) doveadm(ctx context.Context, s Server, args ...string) (string, error) {
	if s.EnvironmentID == "" {
		return "", errors.New("No server is chosen for Dovecot")
	}
	if m.Exec == nil {
		return "", errors.New("Container commands are unavailable")
	}
	out, err := m.Exec(ctx, s.EnvironmentID, s.DovecotService, append([]string{"doveadm"}, args...))
	if err != nil {
		return out, fmt.Errorf("doveadm %s: %v", args[0]+" "+args[1], err)
	}
	return out, nil
}

// batchSep separates commands in doveadm batch; folders containing it are
// refused.
const batchSep = ":wmi:"

// batch runs several mail commands for one user in a single doveadm call.
func (m *Module) batch(ctx context.Context, s Server, user string, commands [][]string) (string, error) {
	if len(commands) == 0 {
		return "", nil
	}
	args := []string{"batch", "-u", user, batchSep}
	for i, c := range commands {
		if i > 0 {
			args = append(args, batchSep)
		}
		args = append(args, c...)
	}
	return m.doveadm(ctx, s, args...)
}

// folders lists a mailbox's own folders, without other users' shared ones.
func (m *Module) folders(ctx context.Context, s Server, user string) ([]string, error) {
	out, err := m.doveadm(ctx, s, "mailbox", "list", "-u", user)
	if err != nil {
		return nil, err
	}
	list := []string{}
	for _, f := range lines(out) {
		if strings.HasPrefix(f, "Shared/") || f == "Shared" || strings.Contains(f, batchSep) {
			continue
		}
		list = append(list, f)
	}
	sort.Strings(list)
	return list, nil
}

// apply shares every folder of the linked mailbox with the master,
// subscribes the master to them and, for send-as links, adds the address to
// the master's sender ACL. Repeating it is harmless, and picks up folders
// created since.
func (m *Module) apply(ctx context.Context, c *Client, s Server, l Link, out io.Writer) (int, error) {
	for _, box := range []string{l.Master, l.Linked} {
		if _, found, err := mailbox(ctx, c, box); err != nil {
			return 0, err
		} else if !found {
			return 0, fmt.Errorf("%s is no longer a mailbox", box)
		}
	}
	folders, err := m.folders(ctx, s, l.Linked)
	if err != nil {
		return 0, err
	}
	set := make([][]string, 0, len(folders))
	subscribe := make([][]string, 0, len(folders))
	for _, f := range folders {
		set = append(set, append([]string{"acl", "set", f, "user=" + l.Master}, rights[l.Rights]...))
		subscribe = append(subscribe, []string{"mailbox", "subscribe", sharedName(l.Linked, f)})
	}
	if _, err = m.batch(ctx, s, l.Linked, set); err != nil {
		return 0, err
	}
	if _, err = m.doveadm(ctx, s, "acl", "recalc", "-u", l.Linked); err != nil {
		return 0, err
	}
	if _, err = m.batch(ctx, s, l.Master, subscribe); err != nil {
		return 0, err
	}
	fmt.Fprintf(out, "Shared %d folders of %s with %s (%s).\n", len(folders), l.Linked, l.Master, l.Rights)
	if l.SendAs {
		changed, err := m.senders(ctx, c, l.Master, []string{l.Linked}, nil)
		if err != nil {
			return len(folders), err
		}
		if changed {
			fmt.Fprintf(out, "%s may now send as %s.\n", l.Master, l.Linked)
		}
	}
	return len(folders), nil
}

// unshare takes a link's ACLs, subscriptions and send-as away again.
func (m *Module) unshare(ctx context.Context, c *Client, s Server, l Link, out io.Writer) error {
	_, found, err := mailbox(ctx, c, l.Linked)
	if err != nil {
		return err
	}
	if found {
		folders, err := m.folders(ctx, s, l.Linked)
		if err != nil {
			return err
		}
		del := make([][]string, 0, len(folders))
		unsubscribe := make([][]string, 0, len(folders))
		for _, f := range folders {
			del = append(del, []string{"acl", "delete", f, "user=" + l.Master})
			unsubscribe = append(unsubscribe, []string{"mailbox", "unsubscribe", sharedName(l.Linked, f)})
		}
		if _, err = m.batch(ctx, s, l.Linked, del); err != nil {
			return err
		}
		if _, err = m.doveadm(ctx, s, "acl", "recalc", "-u", l.Linked); err != nil {
			return err
		}
		if _, master, _ := mailbox(ctx, c, l.Master); master {
			// Subscriptions to folders that are gone do no harm.
			_, _ = m.batch(ctx, s, l.Master, unsubscribe)
		}
		fmt.Fprintf(out, "Stopped sharing %d folders of %s with %s.\n", len(folders), l.Linked, l.Master)
	}
	if l.SendAs {
		if _, master, err := mailbox(ctx, c, l.Master); err != nil {
			return err
		} else if master {
			if _, err := m.senders(ctx, c, l.Master, nil, []string{l.Linked}); err != nil {
				return err
			}
			fmt.Fprintf(out, "%s may no longer send as %s.\n", l.Master, l.Linked)
		}
	}
	return nil
}

// senders reads a mailbox's sender ACL, adds and removes addresses, and
// writes it back when it changed: mailcow's edit replaces the whole list.
func (m *Module) senders(ctx context.Context, c *Client, master string, add, drop []string) (bool, error) {
	box, found, err := mailbox(ctx, c, master)
	if err != nil {
		return false, err
	}
	if !found {
		return false, fmt.Errorf("%s is no longer a mailbox", master)
	}
	raw, ok := box["sender_acl"]
	if !ok {
		return false, errors.New("This mailcow version does not report sender ACLs through its API; update mailcow, or allow the master to send as the address in mailcow's mailbox settings")
	}
	current := stringList(raw)
	next := []string{}
	seen := map[string]bool{}
	for _, a := range current {
		if contains(drop, a) || seen[strings.ToLower(a)] {
			continue
		}
		seen[strings.ToLower(a)] = true
		next = append(next, a)
	}
	for _, a := range add {
		if !seen[strings.ToLower(a)] {
			seen[strings.ToLower(a)] = true
			next = append(next, a)
		}
	}
	if len(next) == len(current) && !changedList(current, next) {
		return false, nil
	}
	_, err = c.Post(ctx, "edit/mailbox", map[string]any{"items": []string{master}, "attr": map[string]any{"sender_acl": next}})
	return err == nil, err
}

func changedList(a, b []string) bool {
	if len(a) != len(b) {
		return true
	}
	for i := range a {
		if !strings.EqualFold(a[i], b[i]) {
			return true
		}
	}
	return false
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

func stringList(v any) []string {
	out := []string{}
	switch l := v.(type) {
	case []any:
		for _, x := range l {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	case []string:
		out = append(out, l...)
	case string:
		for _, s := range strings.FieldsFunc(l, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
			out = append(out, s)
		}
	}
	return out
}

// keepLinkedSenders adds a master's send-as links to a sender ACL list
// being saved for it.
func (m *Module) keepLinkedSenders(ctx context.Context, server, master string, value any) any {
	list := stringList(value)
	rows, err := m.DB.Query(ctx, `SELECT linked FROM mailcow_links WHERE server_id::text=$1 AND master=$2 AND send_as AND status<>'unlinking'`, server, strings.ToLower(master))
	if err != nil {
		return value
	}
	defer rows.Close()
	for rows.Next() {
		var linked string
		if rows.Scan(&linked) == nil && !contains(list, linked) {
			list = append(list, linked)
		}
	}
	return list
}

// runLinks applies pending links and removes unlinking ones until none are
// left, so changes made while it runs are included; with Full it first
// re-applies every link, catching new folders and changes made in SOGo.
// Each link is tried once per execution.
func (m *Module) runLinks(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in linkJob
	if json.Unmarshal(raw, &in) != nil || !idPattern.MatchString(in.Server) {
		return errors.New("Invalid saved link execution")
	}
	c, s, err := m.Connect(ctx, in.Server)
	if err != nil {
		return err
	}
	tried := map[string]bool{}
	failures := 0
	where := `AND status IN ('pending','unlinking')`
	if in.Full {
		where = ``
	}
	for round := 0; round < 100; round++ {
		list, err := m.links(ctx, s.ID, where)
		if err != nil {
			return err
		}
		where = `AND status IN ('pending','unlinking')`
		var todo []Link
		for _, l := range list {
			if !tried[l.ID] {
				todo = append(todo, l)
			}
		}
		if len(todo) == 0 {
			break
		}
		for _, l := range todo {
			if err := ctx.Err(); err != nil {
				return err
			}
			tried[l.ID] = true
			if l.Status == "unlinking" {
				if err := m.unshare(ctx, c, s, l, out); err != nil {
					failures++
					fmt.Fprintf(out, "Could not unlink %s from %s: %v\n", l.Linked, l.Master, err)
					_, _ = m.DB.Exec(ctx, `UPDATE mailcow_links SET last_error=$2 WHERE id::text=$1`, l.ID, err.Error())
					continue
				}
				_, _ = m.DB.Exec(ctx, `DELETE FROM mailcow_links WHERE id::text=$1 AND status='unlinking'`, l.ID)
				continue
			}
			n, err := m.apply(ctx, c, s, l, out)
			if err != nil {
				failures++
				fmt.Fprintf(out, "Could not link %s to %s: %v\n", l.Linked, l.Master, err)
				_, _ = m.DB.Exec(ctx, `UPDATE mailcow_links SET status=CASE WHEN status='unlinking' THEN status ELSE 'failed' END,last_error=$2 WHERE id::text=$1`, l.ID, err.Error())
				continue
			}
			// A link changed while it was applied stays pending for the next round.
			_, _ = m.DB.Exec(ctx, `UPDATE mailcow_links SET status='linked',last_error='',reconciled_at=now(),folders=$2
 WHERE id::text=$1 AND status IN ('pending','linked','failed') AND rights=$3 AND send_as=$4`, l.ID, n, l.Rights, l.SendAs)
		}
	}
	if in.Full {
		_, _ = m.DB.Exec(ctx, `UPDATE mailcow_servers SET reconciled_at=now() WHERE id::text=$1`, s.ID)
	}
	if len(tried) == 0 {
		fmt.Fprintln(out, "No links to apply.")
	}
	if failures > 0 {
		return fmt.Errorf("%d of %d links could not be applied; see each link's error", failures, len(tried))
	}
	return nil
}

// Run queues link executions in the background: pending links left behind
// a running execution, and each server's periodic reconcile, as the
// administrator who last saved the server.
func (m *Module) Run(ctx context.Context) {
	poll := m.Poll
	if poll <= 0 {
		poll = 5 * time.Minute
	}
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.tick(ctx)
		}
	}
}

func (m *Module) tick(ctx context.Context) {
	if m.Jobs == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT s.id::text,s.name,u.id::text,u.username,u.role,
 EXISTS(SELECT 1 FROM mailcow_links l WHERE l.server_id=s.id AND l.status IN ('pending','unlinking')),
 s.reconcile_hours>0 AND EXISTS(SELECT 1 FROM mailcow_links l WHERE l.server_id=s.id) AND (s.reconciled_at IS NULL OR s.reconciled_at<now()-make_interval(hours=>s.reconcile_hours))
 FROM mailcow_servers s JOIN users u ON u.id=s.owner_id WHERE s.environment_id<>'' AND u.role='admin' AND u.status='active'`)
	if err != nil {
		return
	}
	type due struct {
		s             Server
		owner         platform.User
		pending, full bool
	}
	var list []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.s.ID, &d.s.Name, &d.owner.ID, &d.owner.Username, &d.owner.Role, &d.pending, &d.full) == nil && (d.pending || d.full) {
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		_, _ = m.queue(ctx, d.owner, d.s, d.full)
	}
}
