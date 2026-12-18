package work

// Email in (WK5). An Email trigger (IMAP or SMTP) starts a Flow whose
// Work Issue node, with operation email, hands each message to a
// project. A message from an allowed sender creates an issue, or comments
// on the issue its subject names ([OPS-12]) or whose thread it answers.
// The sender is never an identity: the issue or comment is made as the
// person the Flow runs as, and the sender is recorded as text. Quoted
// replies are cut, automatic mail and mail marked as spam are refused,
// and each sender has a limit a minute.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// EmailIn is a project's rules for mail.
type EmailIn struct {
	Enabled bool `json:"enabled"`
	// Senders are addresses (ann@example.com) or domains (@example.com).
	Senders []string `json:"senders"`
	// RequireDKIM takes only mail whose Authentication-Results say DKIM
	// passed for the sender's domain (set by your own mail server).
	RequireDKIM bool   `json:"requireDkim"`
	TypeID      string `json:"typeId"`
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
	maxEmailText     = 20000
	emailsPerMinute  = 10
	maxEmailSenders  = 100
	emailIssueHeader = "X-Wmi-Work"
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
		return platform.AuditTx(ctx, tx, r, "work.project.email", p.Key, "success", nil, map[string]any{"enabled": in.Enabled, "senders": len(in.Senders), "requireDkim": in.RequireDKIM})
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

var dkimPass = regexp.MustCompile(`(?i)\bdkim=pass\b[^;]*\bheader\.(?:d|i)=@?([a-z0-9.-]+)`)

// dkimPassed says whether Authentication-Results report DKIM passing for
// the sender's domain.
func dkimPassed(h map[string]string, addr string) bool {
	domain := strings.ToLower(addr[strings.LastIndex(addr, "@")+1:])
	for _, m := range dkimPass.FindAllStringSubmatch(header(h, "Authentication-Results"), -1) {
		if strings.ToLower(m[1]) == domain {
			return true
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
	if !can["create"] {
		platform.Error(w, 403, "You may not create issues in this project")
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
	if in.RequireDKIM && !dkimPassed(msg.Headers, addr) {
		return skip("DKIM did not pass for the sender's domain")
	}
	if err := m.allow(ctx, "email:"+addr, "email", emailsPerMinute); err != nil {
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
	if issue != "" {
		if text == "" {
			return skip("the reply has no new text")
		}
		code, b, err := m.callJSON(ctx, r, "POST", "/api/work/issues/"+url.PathEscape(issue)+"/comments", map[string]any{"body": text + note, "visibility": "internal"})
		if err != nil || code >= 300 {
			return EmailResult{}, refuse(409, "The comment was not added: "+apiMessage(b))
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
		_, _ = m.DB.Exec(ctx, `INSERT INTO work_email_threads(tenant_id,project_id,message_id,issue_id) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, tenantOf(ctx), p.ID, messageID, out.ID)
	}
	return EmailResult{Result: "created", Issue: out.Key}, nil
}
