package work

// Email in (WK5). An Email trigger (IMAP or SMTP) starts a Flow whose
// Work Issue node, with operation email, hands each message to a
// project. A message from an allowed sender creates an issue, or comments
// on the issue its subject names ([OPS-12]) or whose thread it answers.
// The sender is never an identity: the issue or comment is made as the
// person the Flow runs as, and the sender is recorded as text. Quoted
// replies are cut, automatic mail and mail marked as spam are refused,
// and each sender and each project has a limit a minute.
//
// By default mail is taken only when DKIM or DMARC passed for the sender's
// domain, as reported in an Authentication-Results header whose authserv-id
// is one the administrator named (the receiving server's own); other such
// headers are ignored, since anyone may write one. Turning that off takes
// an instance administrator. A reply joins an existing issue only when its
// sender first wrote it, reported it or watches it; otherwise it opens a
// new issue.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// EmailIn is a project's rules for mail.
type EmailIn struct {
	Enabled bool `json:"enabled"`
	// Senders are addresses (ann@example.com) or domains (@example.com).
	Senders []string `json:"senders"`
	// AuthServIDs are the authserv-ids of the receiving mail servers whose
	// Authentication-Results are trusted.
	AuthServIDs []string `json:"authservIds"`
	// AllowUnauthenticated takes mail without DKIM or DMARC passing
	// (instance administrators only).
	AllowUnauthenticated bool   `json:"allowUnauthenticated"`
	TypeID               string `json:"typeId"`
}

// EmailMessage is a received message, as the Email trigger reads it.
type EmailMessage struct {
	From      string            `json:"from"`
	Subject   string            `json:"subject"`
	Text      string            `json:"text"`
	MessageID string            `json:"messageId"`
	Headers   map[string]string `json:"headers"`
}

// EmailResult says what a message did.
type EmailResult struct {
	// Result is created, commented or skipped.
	Result string `json:"result"`
	Issue  string `json:"issue"`
	Reason string `json:"reason,omitempty"`
}

const (
	maxEmailText    = 20000
	emailsPerMinute = 10
	// projectEmailsPerMinute caps one project's mail, whoever sends it.
	projectEmailsPerMinute = 30
	maxEmailSenders        = 100
	emailIssueHeader       = "X-Wmi-Work"
)

func (m *Module) emailOf(ctx context.Context, projectID string) EmailIn {
	var raw []byte
	var in EmailIn
	if m.DB.QueryRow(ctx, `SELECT email_in FROM work_projects WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), projectID).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &in)
	}
	if in.Senders == nil {
		in.Senders = []string{}
	}
	if in.AuthServIDs == nil {
		in.AuthServIDs = []string{}
	}
	return in
}

func (m *Module) getEmailIn(w http.ResponseWriter, r *http.Request) {
	p, ok := m.hookAdmin(w, r)
	if !ok {
		return
	}
	platform.JSON(w, 200, m.emailOf(r.Context(), p.ID))
}

func (m *Module) putEmailIn(w http.ResponseWriter, r *http.Request) {
	p, ok := m.hookAdmin(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var in EmailIn
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Senders) > maxEmailSenders {
		platform.Error(w, 400, "At most 100 senders")
		return
	}
	clean := []string{}
	for _, s := range in.Senders {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			continue
		}
		if !strings.Contains(s, "@") || strings.ContainsAny(s, " <>,;") || len(s) > 254 {
			platform.Error(w, 400, "A sender is an address such as ann@example.com, or a domain such as @example.com")
			return
		}
		clean = append(clean, s)
	}
	in.Senders = clean
	ids := []string{}
	for _, s := range in.AuthServIDs {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			continue
		}
		if len(s) > 253 || strings.ContainsAny(s, " ;\t") || len(ids) >= 10 {
			platform.Error(w, 400, "An authserv-id is a host name such as mx.example.com, at most 10")
			return
		}
		ids = append(ids, s)
	}
	in.AuthServIDs = ids
	if in.AllowUnauthenticated && !m.emailOf(ctx, p.ID).AllowUnauthenticated && !m.viewer(r).Admin {
		platform.Error(w, 403, "Only instance administrators take mail that did not pass DKIM or DMARC")
		return
	}
	if in.Enabled && !in.AllowUnauthenticated && len(in.AuthServIDs) == 0 {
		platform.Error(w, 400, "Name the authserv-id of your receiving mail server, whose Authentication-Results are trusted")
		return
	}
	if in.Enabled {
		if len(in.Senders) == 0 {
			platform.Error(w, 400, "List the senders mail is taken from")
			return
		}
		if _, err := m.checkType(ctx, p, in.TypeID); err != nil {
			fail(w, err, "Email")
			return
		}
	}
	raw, _ := json.Marshal(in)
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_projects SET email_in=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), p.ID, raw); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.project.email", p.Key, "success", nil, map[string]any{"enabled": in.Enabled, "senders": len(in.Senders), "authservIds": in.AuthServIDs, "allowUnauthenticated": in.AllowUnauthenticated})
	})
	if err != nil {
		fail(w, err, "Email")
		return
	}
	platform.JSON(w, 200, in)
}

// senderAllowed matches an address against the allowed senders.
func senderAllowed(addr string, senders []string) bool {
	addr = strings.ToLower(addr)
	at := strings.LastIndex(addr, "@")
	if at < 0 {
		return false
	}
	for _, s := range senders {
		if s == addr || (strings.HasPrefix(s, "@") && s == addr[at:]) {
			return true
		}
	}
	return false
}

func header(h map[string]string, name string) string {
	for k, v := range h {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

var (
	dkimPass  = regexp.MustCompile(`(?i)\bdkim=pass\b[^;]*\bheader\.(?:d|i)=@?([a-z0-9.-]+)`)
	dmarcPass = regexp.MustCompile(`(?i)\bdmarc=pass\b[^;]*\bheader\.from=([a-z0-9.-]+)`)
)

// authPassed says whether an Authentication-Results header from one of
// the trusted authserv-ids reports DKIM or DMARC passing for the sender's
// domain (DKIM aligned: the signing domain is the sender's or a parent of
// it). Several headers may come joined by new lines.
func authPassed(h map[string]string, addr string, trusted []string) bool {
	domain := strings.ToLower(addr[strings.LastIndex(addr, "@")+1:])
	aligned := func(d string) bool {
		d = strings.ToLower(strings.TrimSuffix(d, "."))
		return d != "" && (d == domain || strings.HasSuffix(domain, "."+d))
	}
	for _, line := range strings.Split(header(h, "Authentication-Results"), "\n") {
		id, rest, ok := strings.Cut(line, ";")
		if !ok {
			continue
		}
		fields := strings.Fields(strings.ToLower(id))
		if len(fields) == 0 || !slices.Contains(trusted, fields[0]) {
			continue
		}
		for _, m := range dkimPass.FindAllStringSubmatch(rest, -1) {
			if aligned(m[1]) {
				return true
			}
		}
		for _, m := range dmarcPass.FindAllStringSubmatch(rest, -1) {
			if strings.EqualFold(m[1], domain) {
				return true
			}
		}
	}
	return false
}

// automatic says why a message is automatic mail, which is never taken:
// it would answer itself in a loop.
func automatic(h map[string]string) string {
	if a := strings.ToLower(strings.TrimSpace(header(h, "Auto-Submitted"))); a != "" && a != "no" {
		return "automatic mail (Auto-Submitted)"
	}
	switch strings.ToLower(strings.TrimSpace(header(h, "Precedence"))) {
	case "bulk", "list", "junk", "auto_reply":
		return "bulk or list mail"
	}
	if header(h, emailIssueHeader) != "" || header(h, "X-Autoreply") != "" || header(h, "X-Autorespond") != "" {
		return "automatic mail"
	}
	if header(h, "List-Id") != "" {
		return "list mail"
	}
	return ""
}

func spam(h map[string]string) bool {
	return strings.EqualFold(strings.TrimSpace(header(h, "X-Spam-Flag")), "yes") ||
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(header(h, "X-Spam-Status"))), "yes")
}

var replyMarkers = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^on .{1,200} wrote:\s*$`),
	regexp.MustCompile(`(?i)^-{2,}\s*original message\s*-{2,}`),
	regexp.MustCompile(`(?i)^from:\s.+`),
	regexp.MustCompile(`^-- ?$`),
	regexp.MustCompile(`^_{10,}$`),
}

// stripQuoted keeps a reply's new text: it stops at the quoted message,
// a reply header or a signature.
func stripQuoted(text string) string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, ">") {
			break
		}
		stop := false
		for _, re := range replyMarkers {
			if re.MatchString(t) && len(out) > 0 {
				stop = true
				break
			}
		}
		if stop {
			break
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// receiveEmail takes one message for a project, from a Flow's Work Issue
// node, and acts as the caller.
func (m *Module) receiveEmail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, can, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators hand email to a project")
		return
	}
	var msg EmailMessage
	if !platform.Decode(w, r, &msg) {
		return
	}
	res, err := m.takeEmail(ctx, r, p, msg)
	if err != nil {
		fail(w, err, "Email")
		return
	}
	platform.JSON(w, 200, res)
}

func (m *Module) takeEmail(ctx context.Context, r *http.Request, p projectRow, msg EmailMessage) (EmailResult, error) {
	in := m.emailOf(ctx, p.ID)
	if !in.Enabled {
		return EmailResult{}, refuse(409, "This project does not take email; turn it on under the project's Email In")
	}
	skip := func(why string) (EmailResult, error) { return EmailResult{Result: "skipped", Reason: why}, nil }
	if why := automatic(msg.Headers); why != "" {
		return skip(why)
	}
	if spam(msg.Headers) {
		return skip("marked as spam")
	}
	from, err := mail.ParseAddress(Cut(msg.From, 500))
	if err != nil {
		return skip("no sender address")
	}
	addr := strings.ToLower(from.Address)
	if !senderAllowed(addr, in.Senders) {
		return skip("the sender is not allowed")
	}
	if !in.AllowUnauthenticated && !authPassed(msg.Headers, addr, in.AuthServIDs) {
		return skip("DKIM or DMARC did not pass for the sender's domain")
	}
	if err := m.allow(ctx, "email:"+addr, "email", emailsPerMinute); err != nil {
		return EmailResult{}, err
	}
	if err := m.allow(ctx, "email-project:"+p.ID, "email", projectEmailsPerMinute); err != nil {
		return EmailResult{}, err
	}
	subject := strings.TrimSpace(Cut(msg.Subject, 250))
	text := stripQuoted(Cut(msg.Text, maxEmailText))
	note := "\n\nSent by email from " + addr + " (not verified as a person)."
	messageID := strings.Trim(strings.TrimSpace(Cut(msg.MessageID, 500)), "<>")
	// Threading: a key in the subject, then the thread it answers.
	issue := ""
	if k := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(p.Key) + `-[0-9]{1,9}\b`).FindString(subject); k != "" {
		issue = strings.ToUpper(k)
	}
	if issue == "" {
		refs := header(msg.Headers, "In-Reply-To") + " " + header(msg.Headers, "References")
		ids := []string{}
		for _, f := range strings.Fields(Cut(refs, 5000)) {
			ids = append(ids, strings.Trim(f, "<>,"))
		}
		if len(ids) > 0 {
			_ = m.DB.QueryRow(ctx, `SELECT i.key FROM work_email_threads t JOIN work_issues i ON i.id=t.issue_id AND i.tenant_id=t.tenant_id
 WHERE t.tenant_id=$1 AND t.project_id::text=$2 AND t.message_id=ANY($3) AND i.deleted_at IS NULL ORDER BY t.id DESC LIMIT 1`, tenantOf(ctx), p.ID, ids).Scan(&issue)
		}
	}
	if issue != "" && !m.mayReply(ctx, p, issue, addr) {
		// Someone else's thread: their mail opens its own issue.
		issue = ""
	}
	if issue != "" {
		if text == "" {
			return skip("the reply has no new text")
		}
		// A request's customer answering by email: a public reply as them,
		// with no address shown.
		if done, err := m.customerEmailReply(ctx, r, p, issue, addr, text); err != nil || done {
			if err != nil {
				return EmailResult{}, err
			}
			if messageID != "" {
				_, _ = m.DB.Exec(ctx, `INSERT INTO work_email_threads(tenant_id,project_id,message_id,issue_id,sender) SELECT $1,$2,$3,i.id,$5 FROM work_issues i WHERE i.tenant_id=$1 AND i.key=$4 ON CONFLICT DO NOTHING`,
					tenantOf(ctx), p.ID, messageID, issue, addr)
			}
			return EmailResult{Result: "commented", Issue: issue}, nil
		}
		code, b, err := m.callJSON(ctx, r, "POST", "/api/work/issues/"+url.PathEscape(issue)+"/comments", map[string]any{"body": text + note, "visibility": "internal"})
		if err != nil || code >= 300 {
			return EmailResult{}, refuse(409, "The comment was not added: "+apiMessage(b))
		}
		if messageID != "" {
			_, _ = m.DB.Exec(ctx, `INSERT INTO work_email_threads(tenant_id,project_id,message_id,issue_id,sender) SELECT $1,$2,$3,i.id,$5 FROM work_issues i WHERE i.tenant_id=$1 AND i.key=$4 ON CONFLICT DO NOTHING`,
				tenantOf(ctx), p.ID, messageID, issue, addr)
		}
		return EmailResult{Result: "commented", Issue: issue}, nil
	}
	if subject == "" {
		subject = "Email from " + addr
	}
	code, b, err := m.callJSON(ctx, r, "POST", "/api/work/issues", map[string]any{"projectId": p.ID, "typeId": in.TypeID, "summary": subject,
		"description": text + note, "labels": []string{"email"}})
	if err != nil || code >= 300 {
		return EmailResult{}, refuse(409, "The issue was not created: "+apiMessage(b))
	}
	var out struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	_ = json.Unmarshal(b, &out)
	if messageID != "" {
		_, _ = m.DB.Exec(ctx, `INSERT INTO work_email_threads(tenant_id,project_id,message_id,issue_id,sender) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, tenantOf(ctx), p.ID, messageID, out.ID, addr)
	}
	return EmailResult{Result: "created", Issue: out.Key}, nil
}

// mayReply says whether mail from addr may join an issue: its sender first
// wrote it by email, or it is the address of the issue's reporter, of
// someone watching it, or of someone who takes part in the request or is in
// the organisation it is shared with. Mail to an issue with a security level
// joins it only while the account with that address sees the issue.
func (m *Module) mayReply(ctx context.Context, p projectRow, key, addr string) bool {
	var id string
	var restricted bool
	if m.DB.QueryRow(ctx, `SELECT i.id::text,i.security_id IS NOT NULL FROM work_issues i WHERE i.tenant_id=$1 AND i.project_id::text=$2 AND i.key=$3 AND (
 EXISTS(SELECT 1 FROM work_email_threads t WHERE t.tenant_id=i.tenant_id AND t.issue_id=i.id AND t.sender=$4)
 OR EXISTS(SELECT 1 FROM users u WHERE u.id::text=i.reporter_id AND lower(COALESCE(to_jsonb(u)->>'email',''))=$4)
 OR EXISTS(SELECT 1 FROM work_watchers x JOIN users u ON u.id::text=x.user_id WHERE x.tenant_id=i.tenant_id AND x.issue_id=i.id AND lower(COALESCE(to_jsonb(u)->>'email',''))=$4)
 OR i.request_type_id IS NOT NULL AND EXISTS(SELECT 1 FROM users u WHERE lower(COALESCE(to_jsonb(u)->>'email',''))=$4 AND (`+takesPart("u.id::text")+`
  OR EXISTS(SELECT 1 FROM work_org_members x WHERE x.tenant_id=i.tenant_id AND x.org_id=i.org_id AND x.user_id=u.id::text))))`,
		tenantOf(ctx), p.ID, key, addr).Scan(&id, &restricted) != nil {
		return false
	}
	if !restricted {
		return true
	}
	rows, err := m.DB.Query(ctx, `SELECT u.id::text FROM users u WHERE lower(COALESCE(to_jsonb(u)->>'email',''))=$1 LIMIT 20`, addr)
	if err != nil {
		return false
	}
	accounts, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return false
	}
	for _, one := range accounts {
		u, ok := m.principal(ctx, one)
		if !ok {
			continue
		}
		v := m.viewerOf(ctx, u)
		if _, _, _, err := m.issue(ctx, v, id); err == nil {
			return true
		}
		if _, err := m.portalRequest(ctx, v, key); err == nil {
			return true
		}
	}
	// Somebody without an account who wrote the issue by email.
	return len(accounts) == 0
}

// customerEmailReply adds mail from a request's customer as their public
// reply: the sender's address (which passed the desk's sender and DKIM or
// DMARC checks) belongs to one active customer account, and that customer
// raised the request, takes part in it or is in the organisation it is
// shared with, and still sees it on the portal. The comment is authored as the customer and shows no address. It answers
// false, and adds nothing, when the mail is not from such a customer.
func (m *Module) customerEmailReply(ctx context.Context, r *http.Request, p projectRow, key, addr, text string) (bool, error) {
	t := tenantOf(ctx)
	var issueID, reporterID, userID, name string
	err := m.DB.QueryRow(ctx, `SELECT i.id::text,i.reporter_id,u.id::text,COALESCE(NULLIF(to_jsonb(u)->>'display_name',''),u.username) FROM work_issues i
 JOIN users u ON lower(to_jsonb(u)->>'email')=$4 AND to_jsonb(u)->>'kind'='customer' AND u.status='active'
 WHERE i.tenant_id=$1 AND i.project_id::text=$2 AND i.key=$3 AND i.request_type_id IS NOT NULL AND i.deleted_at IS NULL
  AND (u.id::text=i.reporter_id OR `+takesPart("u.id::text")+` OR EXISTS(SELECT 1 FROM work_org_members x WHERE x.tenant_id=i.tenant_id AND x.org_id=i.org_id AND x.user_id=u.id::text))
  AND (SELECT count(*) FROM users c WHERE lower(to_jsonb(c)->>'email')=$4) = 1`, t, p.ID, key, addr).Scan(&issueID, &reporterID, &userID, &name)
	if err != nil {
		return false, nil
	}
	u, ok := m.principal(ctx, userID)
	if !ok {
		return false, nil
	}
	if _, err := m.portalRequest(ctx, m.viewerOf(ctx, u), key); err != nil {
		return false, nil
	}
	body, err := clean(text, 65536, "Comment")
	if err != nil || strings.TrimSpace(body) == "" {
		return false, nil
	}
	if err := m.allow(ctx, userID, "portal-comment", portalCommentsPerMinute); err != nil {
		return true, err
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO work_comments(tenant_id,id,issue_id,body,visibility,author_id,author_name) VALUES($1,$2,$3,$4,'public',$5,$6)`, t, id, issueID, body, userID, name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, t, issueID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.comment.create", key, "success", nil, map[string]string{"comment": id, "visibility": "public", "via": "email", "author": userID})
	})
	if err != nil {
		return true, err
	}
	m.activity(ctx, p, issueID, "commented", userID, name)
	return true, nil
}
