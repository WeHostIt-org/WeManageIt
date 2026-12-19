package work

// Readers of the import sources (imports.go): each turns an export, or
// GitLab's API, into ImportData. Everything read is bounded.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// sourceError is a problem with the source that a person may read.
type sourceError struct{ msg string }

func (e sourceError) Error() string { return e.msg }

func badSource(format string, a ...any) error { return sourceError{fmt.Sprintf(format, a...)} }

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

var labelSpace = regexp.MustCompile(`\s+`)

// labelText is a source label as a Work label: no spaces, at most 64.
func labelText(s string) string {
	s = labelSpace.ReplaceAllString(strings.TrimSpace(s), "-")
	return Cut(s, 64)
}

// importDay reads a date in the usual export forms as YYYY-MM-DD, within
// 1970 to 2200; anything else is empty.
func importDay(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) >= 10 {
		if d, err := time.Parse("2006-01-02", s[:10]); err == nil && d.Year() >= 1970 && d.Year() <= 2200 {
			return d.Format("2006-01-02")
		}
	}
	if t, ok := parseImportTime(s); ok {
		return t.Format("2006-01-02")
	}
	return ""
}

var importLayouts = []string{time.RFC3339Nano, "2006-01-02T15:04:05.000-0700", "2006-01-02 15:04:05", "2006-01-02 15:04", time.RFC1123Z, time.RFC1123,
	"Mon, 2 Jan 2006 15:04:05 -0700", "02/Jan/06 3:04 PM", "02/Jan/06 15:04", "2/Jan/06 3:04 PM", "1/2/2006 15:04", "2006-01-02"}

func parseImportTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, l := range importLayouts {
		if t, err := time.Parse(l, s); err == nil && t.Year() >= 1970 && t.Year() <= 2200 {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// importTime is t when it is a real time between 1970 and now, else def.
func importTime(t, def time.Time) time.Time {
	if t.IsZero() || t.Year() < 1970 || t.After(time.Now().Add(24*time.Hour)) {
		return def
	}
	return t
}

func importPriority(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "highest", "blocker", "urgent", "critical", "1":
		return "highest"
	case "high", "major", "2":
		return "high"
	case "low", "minor", "4":
		return "low"
	case "lowest", "trivial", "5":
		return "lowest"
	}
	return "medium"
}

// importURL keeps http and https addresses only.
func importURL(s string) string {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

var tagPattern = regexp.MustCompile(`(?s)<[^>]*>`)
var breakPattern = regexp.MustCompile(`(?i)<\s*(br|/p|/div|/li|/h[1-6]|/tr)\s*/?>`)

// htmlText turns exported HTML into plain text; it is shown as text.
func htmlText(s string) string {
	s = breakPattern.ReplaceAllString(s, "\n")
	s = tagPattern.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\r")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func bounded(s string, n int) string { return Cut(strings.ToValidUTF8(s, ""), n) }

// addIssue appends an item within the bounds.
func (d *ImportData) addIssue(x ImportIssue) bool {
	if d.ctx != nil && d.ctx.Err() != nil {
		return false
	}
	if x.Number < 0 || x.Number > 1<<40 {
		x.Number = 0
	}
	if len(d.Issues) >= importMaxIssues {
		if len(d.Problems) < importProblemsMax {
			d.Problems = append(d.Problems, fmt.Sprintf("Only the first %d items are imported; split the export for the rest.", importMaxIssues))
		}
		return false
	}
	x.Ref = bounded(strings.TrimSpace(x.Ref), 300)
	if x.Ref == "" {
		x.Ref = "item-" + strconv.Itoa(len(d.Issues)+1)
	}
	x.Summary = bounded(x.Summary, 1000)
	x.Description = bounded(x.Description, 60000)
	x.Type = bounded(nonEmpty(x.Type, "Issue"), 80)
	x.Status = bounded(nonEmpty(x.Status, map[bool]string{true: "Closed", false: "Open"}[x.Closed]), 80)
	x.Milestone = bounded(x.Milestone, 80)
	x.Parent = bounded(x.Parent, 300)
	x.URL = importURL(x.URL)
	x.Due = importDay(x.Due)
	if len(x.Labels) > 40 {
		x.Labels = x.Labels[:40]
	}
	if len(x.Comments) > importMaxComments {
		x.Comments = x.Comments[:importMaxComments]
		if len(d.Problems) < importProblemsMax {
			d.Problems = append(d.Problems, fmt.Sprintf("%s: only the first %d comments are imported.", Cut(x.Ref, 80), importMaxComments))
		}
	}
	for i := range x.Comments {
		x.Comments[i].Body = bounded(x.Comments[i].Body, 65000)
	}
	if len(x.Attachments) > importMaxAttachments {
		x.Attachments = x.Attachments[:importMaxAttachments]
	}
	if len(x.Fields) > 100 {
		x.Fields = nil
	}
	if len(x.Worklogs) > importMaxWorklogs {
		x.Worklogs = x.Worklogs[:importMaxWorklogs]
	}
	for i := range x.Worklogs {
		x.Worklogs[i].Comment = bounded(x.Worklogs[i].Comment, 2000)
	}
	if len(x.Watchers) > 100 {
		x.Watchers = x.Watchers[:100]
	}
	if len(x.Relations) > 100 {
		x.Relations = x.Relations[:100]
	}
	for i := range x.Relations {
		x.Relations[i].Kind = bounded(strings.TrimSpace(x.Relations[i].Kind), 60)
		x.Relations[i].Target = bounded(strings.TrimSpace(x.Relations[i].Target), 300)
	}
	for k, v := range x.Fields {
		x.Fields[k] = bounded(v, 4000)
	}
	d.Issues = append(d.Issues, x)
	return true
}

func (d *ImportData) addMilestone(ms ImportMilestone) {
	ms.Name = bounded(strings.TrimSpace(ms.Name), 80)
	if ms.Name == "" || len(d.Milestones) >= 2000 {
		return
	}
	for _, x := range d.Milestones {
		if strings.EqualFold(x.Name, ms.Name) {
			return
		}
	}
	d.Milestones = append(d.Milestones, ms)
}

// readExport reads an uploaded export.
func readExport(ctx context.Context, source string, body []byte) (*ImportData, error) {
	d := &ImportData{Issues: []ImportIssue{}, Milestones: []ImportMilestone{}, Problems: []string{}, ctx: ctx}
	var err error
	switch source {
	case "jira_csv":
		err = readJiraCSV(d, body)
	case "jira_json":
		err = readJiraJSON(d, body)
	case "jira_xml":
		err = readJiraXML(d, body)
	case "trello":
		err = readTrello(d, body)
	case "linear_csv":
		err = readLinearCSV(d, body)
	case "github_json":
		err = readGitHub(d, body)
	default:
		err = badSource("Unknown source")
	}
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, badSource("Reading the file took too long or was cancelled")
	}
	if len(d.Issues) == 0 {
		return nil, badSource("The file holds no items to import")
	}
	return d, nil
}

// csvRows reads a CSV with a header row, keeping repeated columns.
func csvRows(body []byte) ([]string, [][]string, error) {
	body = bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))
	r := csv.NewReader(bytes.NewReader(body))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	head, err := r.Read()
	if err != nil {
		return nil, nil, badSource("The file is not a CSV file with a header row")
	}
	if len(head) > importColumns {
		return nil, nil, badSource("The file has more than %d columns; export fewer fields", importColumns)
	}
	var rows [][]string
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, badSource("The CSV file cannot be read near line %d", len(rows)+2)
		}
		if len(row) > len(head) {
			row = row[:len(head)]
		}
		rows = append(rows, row)
		if len(rows) > importMaxIssues+1 {
			break
		}
	}
	return head, rows, nil
}

// jiraColumns are the Jira CSV columns with a place of their own.
var jiraColumns = map[string]string{
	"summary": "summary", "issue key": "key", "issue id": "id", "issue type": "type", "status": "status", "status category": "category",
	"priority": "priority", "assignee": "assignee", "reporter": "reporter", "created": "created", "updated": "updated", "resolved": "resolved",
	"due date": "due", "description": "description", "labels": "labels", "comment": "comment", "fix version/s": "milestone", "sprint": "sprint",
	"parent": "parent", "parent id": "parentid", "parent key": "parent", "attachment": "attachment", "assignee id": "assigneeid", "reporter id": "reporterid",
	"project key": "", "project name": "", "project type": "", "project lead": "", "project description": "", "project url": "", "resolution": "", "watchers": "watcher", "log work": "worklog",
	"last viewed": "", "votes": "", "creator": "", "creator id": "", "environment": "environment", "component/s": "component", "affects version/s": "",
}

func readJiraCSV(d *ImportData, body []byte) error {
	head, rows, err := csvRows(body)
	if err != nil {
		return err
	}
	roles := make([]string, len(head))
	for i, h := range head {
		h = strings.TrimSpace(h)
		role, known := jiraColumns[strings.ToLower(h)]
		// Issue links: "Outward issue link (Blocks)" and "Inward issue
		// link (Blocks)".
		if l := strings.ToLower(h); !known && strings.HasSuffix(l, ")") {
			if rest, ok := strings.CutPrefix(l, "outward issue link ("); ok {
				role, known = "out:"+strings.TrimSuffix(h[len(h)-len(rest):], ")"), true
			} else if rest, ok := strings.CutPrefix(l, "inward issue link ("); ok {
				role, known = "in:"+strings.TrimSuffix(h[len(h)-len(rest):], ")"), true
			}
		}
		if !known {
			role = "field:" + strings.TrimSuffix(strings.TrimPrefix(h, "Custom field ("), ")")
		}
		roles[i] = role
	}
	// Issue IDs to keys, for parents named by ID: one pass, one column each.
	ids := map[string]string{}
	idCol, keyCol := slices.Index(roles, "id"), slices.Index(roles, "key")
	if idCol >= 0 && keyCol >= 0 {
		for _, row := range rows {
			if idCol < len(row) && keyCol < len(row) {
				ids[row[idCol]] = row[keyCol]
			}
		}
	}
	for n, row := range rows {
		x := ImportIssue{Fields: map[string]string{}}
		// Repeated columns of a field are joined once, at the end of the row.
		multi := map[string][]string{}
		for i, role := range roles {
			if i >= len(row) || strings.TrimSpace(row[i]) == "" {
				continue
			}
			v := row[i]
			switch role {
			case "summary":
				x.Summary = v
			case "key":
				x.Ref = v
				x.Number = keyNumber(v)
			case "type":
				x.Type = v
			case "status":
				x.Status = v
			case "category":
				x.Closed = strings.EqualFold(v, "done")
			case "priority":
				x.Priority = v
			case "assignee":
				x.Assignee = ImportUser{Ref: nonEmpty(x.Assignee.Ref, v), Name: v}
			case "assigneeid":
				x.Assignee.Ref = v
			case "reporter":
				x.Reporter = ImportUser{Ref: nonEmpty(x.Reporter.Ref, v), Name: v}
			case "reporterid":
				x.Reporter.Ref = v
			case "created", "updated", "resolved":
				if t, ok := parseImportTime(v); ok {
					switch role {
					case "created":
						x.Created = t
					case "updated":
						x.Updated = t
					default:
						x.Resolved = &t
						x.Closed = true
					}
				}
			case "due":
				x.Due = v
			case "description":
				x.Description = v
			case "labels", "component":
				x.Labels = append(x.Labels, v)
			case "comment":
				// Jira writes "date;author;body".
				parts := strings.SplitN(v, ";", 3)
				c := ImportComment{Body: v}
				if len(parts) == 3 {
					if t, ok := parseImportTime(parts[0]); ok {
						c = ImportComment{Created: t, Author: ImportUser{Ref: parts[1], Name: parts[1]}, Body: parts[2]}
					}
				}
				x.Comments = append(x.Comments, c)
			case "milestone", "sprint":
				x.Milestone = v
				d.addMilestone(ImportMilestone{Name: v})
			case "parent":
				x.Parent = v
			case "parentid":
				if x.Parent == "" {
					x.Parent = nonEmpty(ids[v], v)
				}
			case "attachment":
				// "date;author;name;url"
				parts := strings.Split(v, ";")
				a := ImportAttachment{URL: parts[len(parts)-1]}
				if len(parts) >= 2 {
					a.Name = parts[len(parts)-2]
				}
				x.Attachments = append(x.Attachments, a)
			case "environment":
				x.Fields["Environment"] = v
			case "watcher":
				x.Watchers = append(x.Watchers, ImportUser{Ref: v, Name: v})
			case "worklog":
				// Jira writes "comment;started;author;seconds".
				if w, ok := jiraWorklog(v); ok {
					x.Worklogs = append(x.Worklogs, w)
				}
			case "":
			default:
				if kind, ok := strings.CutPrefix(role, "out:"); ok {
					x.Relations = append(x.Relations, ImportRelation{Kind: kind, Target: v})
					continue
				}
				if kind, ok := strings.CutPrefix(role, "in:"); ok {
					// The other item links to this one: recorded from its side.
					x.Relations = append(x.Relations, ImportRelation{Kind: "<" + kind, Target: v})
					continue
				}
				name := strings.TrimPrefix(role, "field:")
				multi[name] = append(multi[name], v)
			}
		}
		for name, vs := range multi {
			x.Fields[name] = strings.Join(vs, ", ")
		}
		if x.Ref == "" {
			x.Ref = "row-" + strconv.Itoa(n+2)
		}
		if !d.addIssue(x) {
			break
		}
	}
	return nil
}

// jiraWorklog reads a Jira CSV "Log Work" cell: comment;started;author;
// seconds (the comment may hold semicolons).
func jiraWorklog(v string) (ImportWorklog, bool) {
	parts := strings.Split(v, ";")
	if len(parts) < 4 {
		return ImportWorklog{}, false
	}
	n := len(parts)
	secs, err := strconv.Atoi(strings.TrimSpace(parts[n-1]))
	started, ok := parseImportTime(strings.TrimSpace(parts[n-3]))
	if err != nil || secs < 60 || !ok {
		return ImportWorklog{}, false
	}
	author := strings.TrimSpace(parts[n-2])
	return ImportWorklog{Author: ImportUser{Ref: author, Name: author}, Minutes: secs / 60, Started: started, Comment: strings.Join(parts[:n-3], ";")}, true
}

var keyNumberPattern = regexp.MustCompile(`(\d+)$`)

func keyNumber(key string) int64 {
	m := keyNumberPattern.FindStringSubmatch(strings.TrimSpace(key))
	if m == nil {
		return 0
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	if n > 1<<40 {
		return 0
	}
	return n
}

type jiraUser struct {
	AccountID    string `json:"accountId"`
	Name         string `json:"name"`
	Key          string `json:"key"`
	DisplayName  string `json:"displayName"`
	EmailAddress string `json:"emailAddress"`
}

func (u *jiraUser) user() ImportUser {
	if u == nil {
		return ImportUser{}
	}
	return ImportUser{Ref: nonEmpty(u.AccountID, nonEmpty(u.Name, u.Key)), Name: u.DisplayName, Email: u.EmailAddress}
}

type named struct {
	Name string `json:"name"`
}

// adfText flattens Atlassian Document Format, or returns a string as is.
func adfText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	// Decoded once, then walked with a depth and size limit.
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	var b strings.Builder
	adfWalk(v, 0, &b)
	return b.String()
}

// adfDepth and adfBytes bound a document's walk.
const (
	adfDepth = 40
	adfBytes = 256 << 10
)

func adfWalk(v any, depth int, b *strings.Builder) {
	if depth > adfDepth || b.Len() > adfBytes {
		return
	}
	switch x := v.(type) {
	case string:
		b.WriteString(x)
	case map[string]any:
		if t, ok := x["text"].(string); ok {
			b.WriteString(t)
		}
		if list, ok := x["content"].([]any); ok {
			for _, c := range list {
				adfWalk(c, depth+1, b)
			}
		}
		switch x["type"] {
		case "paragraph", "heading", "listItem", "codeBlock", "blockquote", "rule", "hardBreak":
			b.WriteString("\n")
		}
	}
}

func readJiraJSON(d *ImportData, body []byte) error {
	type jiraIssue struct {
		Key    string                     `json:"key"`
		Self   string                     `json:"self"`
		Fields map[string]json.RawMessage `json:"fields"`
	}
	var list []jiraIssue
	var wrapped struct {
		Issues []jiraIssue `json:"issues"`
	}
	if json.Unmarshal(body, &wrapped) == nil && len(wrapped.Issues) > 0 {
		list = wrapped.Issues
	} else if err := json.Unmarshal(body, &list); err != nil {
		return badSource("The file is not a Jira JSON export (an issues list)")
	}
	for _, ji := range list {
		f := ji.Fields
		get := func(k string, v any) { _ = json.Unmarshal(f[k], v) }
		x := ImportIssue{Ref: ji.Key, Number: keyNumber(ji.Key), Fields: map[string]string{}}
		get("summary", &x.Summary)
		x.Description = adfText(f["description"])
		var it, prio named
		get("issuetype", &it)
		get("priority", &prio)
		x.Type, x.Priority = it.Name, prio.Name
		var st struct {
			Name           string `json:"name"`
			StatusCategory struct {
				Key string `json:"key"`
			} `json:"statusCategory"`
		}
		get("status", &st)
		x.Status, x.Closed = st.Name, st.StatusCategory.Key == "done"
		get("labels", &x.Labels)
		var as, rp *jiraUser
		get("assignee", &as)
		get("reporter", &rp)
		x.Assignee, x.Reporter = as.user(), rp.user()
		var created, updated, resolved, due string
		get("created", &created)
		get("updated", &updated)
		get("resolutiondate", &resolved)
		get("duedate", &due)
		x.Created, _ = parseImportTime(created)
		x.Updated, _ = parseImportTime(updated)
		if t, ok := parseImportTime(resolved); ok {
			x.Resolved = &t
		}
		x.Due = due
		var fix []named
		get("fixVersions", &fix)
		if len(fix) > 0 {
			x.Milestone = fix[0].Name
			for _, v := range fix {
				d.addMilestone(ImportMilestone{Name: v.Name})
			}
		}
		var parent struct {
			Key string `json:"key"`
		}
		get("parent", &parent)
		x.Parent = parent.Key
		var comments struct {
			Comments []struct {
				Author  *jiraUser       `json:"author"`
				Body    json.RawMessage `json:"body"`
				Created string          `json:"created"`
			} `json:"comments"`
		}
		get("comment", &comments)
		for _, c := range comments.Comments {
			t, _ := parseImportTime(c.Created)
			x.Comments = append(x.Comments, ImportComment{Author: c.Author.user(), Body: adfText(c.Body), Created: t})
		}
		var files []struct {
			Filename string `json:"filename"`
			Content  string `json:"content"`
			Size     int64  `json:"size"`
		}
		get("attachment", &files)
		for _, a := range files {
			x.Attachments = append(x.Attachments, ImportAttachment{Name: a.Filename, URL: a.Content, Size: a.Size})
		}
		var worklog struct {
			Worklogs []struct {
				Author           *jiraUser       `json:"author"`
				Comment          json.RawMessage `json:"comment"`
				Started          string          `json:"started"`
				TimeSpentSeconds int             `json:"timeSpentSeconds"`
			} `json:"worklogs"`
		}
		get("worklog", &worklog)
		for _, w := range worklog.Worklogs {
			if t, ok := parseImportTime(w.Started); ok && w.TimeSpentSeconds >= 60 {
				x.Worklogs = append(x.Worklogs, ImportWorklog{Author: w.Author.user(), Minutes: w.TimeSpentSeconds / 60, Started: t, Comment: adfText(w.Comment)})
			}
		}
		var watches struct {
			Watchers []*jiraUser `json:"watchers"`
		}
		get("watches", &watches)
		for _, u := range watches.Watchers {
			if w := u.user(); w.Ref != "" {
				x.Watchers = append(x.Watchers, w)
			}
		}
		var issueLinks []struct {
			Type struct {
				Name string `json:"name"`
			} `json:"type"`
			Outward *struct {
				Key string `json:"key"`
			} `json:"outwardIssue"`
		}
		get("issuelinks", &issueLinks)
		for _, l := range issueLinks {
			// Each link is read from the side it goes out from; the other
			// item lists it inward.
			if l.Outward != nil && l.Outward.Key != "" {
				x.Relations = append(x.Relations, ImportRelation{Kind: l.Type.Name, Target: l.Outward.Key})
			}
		}
		for k, raw := range f {
			if !strings.HasPrefix(k, "customfield_") || len(raw) == 0 || string(raw) == "null" {
				continue
			}
			if v := scalarText(raw); v != "" {
				x.Fields[k] = v
			}
		}
		if !d.addIssue(x) {
			break
		}
	}
	return nil
}

// scalarText is a JSON value as text: strings, numbers, a named or valued
// object, or a list of those.
func scalarText(raw json.RawMessage) string {
	// Decoded once; a list is read one level deep.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return ""
	}
	return scalarOf(v, 0)
}

func scalarOf(v any, depth int) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case map[string]any:
		s, _ := x["value"].(string)
		n, _ := x["name"].(string)
		return nonEmpty(s, n)
	case []any:
		if depth > 0 {
			return ""
		}
		var out []string
		size := 0
		for _, e := range x {
			if s := scalarOf(e, depth+1); s != "" {
				out = append(out, s)
				if size += len(s); size > 4000 || len(out) >= 100 {
					break
				}
			}
		}
		return strings.Join(out, ", ")
	}
	return ""
}

func readJiraXML(d *ImportData, body []byte) error {
	type xUser struct {
		Username  string `xml:"username,attr"`
		AccountID string `xml:"accountid,attr"`
		Name      string `xml:",chardata"`
	}
	var rss struct {
		Items []struct {
			Title    string `xml:"title"`
			Link     string `xml:"link"`
			Key      string `xml:"key"`
			Summary  string `xml:"summary"`
			Type     string `xml:"type"`
			Priority string `xml:"priority"`
			Status   string `xml:"status"`
			Category struct {
				Key string `xml:"key,attr"`
			} `xml:"statusCategory"`
			Assignee    xUser    `xml:"assignee"`
			Reporter    xUser    `xml:"reporter"`
			Labels      []string `xml:"labels>label"`
			Created     string   `xml:"created"`
			Updated     string   `xml:"updated"`
			Resolved    string   `xml:"resolved"`
			Due         string   `xml:"due"`
			FixVersion  []string `xml:"fixVersion"`
			Parent      string   `xml:"parent"`
			Description string   `xml:"description"`
			Comments    []struct {
				Author  string `xml:"author,attr"`
				Created string `xml:"created,attr"`
				Body    string `xml:",chardata"`
			} `xml:"comments>comment"`
			Attachments []struct {
				ID   string `xml:"id,attr"`
				Name string `xml:"name,attr"`
				Size int64  `xml:"size,attr"`
			} `xml:"attachments>attachment"`
			Custom []struct {
				Name   string   `xml:"customfieldname"`
				Values []string `xml:"customfieldvalues>customfieldvalue"`
			} `xml:"customfields>customfield"`
			Links []struct {
				Name string   `xml:"name"`
				Out  []string `xml:"outwardlinks>issuelink>issuekey"`
			} `xml:"issuelinks>issuelinktype"`
		} `xml:"channel>item"`
	}
	dec := xml.NewDecoder(bytes.NewReader(body))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	if err := dec.Decode(&rss); err != nil {
		return badSource("The file is not a Jira XML export")
	}
	for _, it := range rss.Items {
		user := func(u xUser) ImportUser {
			ref := nonEmpty(u.AccountID, u.Username)
			if ref == "-1" || strings.EqualFold(strings.TrimSpace(u.Name), "Unassigned") {
				return ImportUser{}
			}
			return ImportUser{Ref: ref, Name: strings.TrimSpace(u.Name)}
		}
		x := ImportIssue{Ref: it.Key, Number: keyNumber(it.Key), URL: it.Link, Type: it.Type, Priority: it.Priority, Status: it.Status,
			Closed: it.Category.Key == "done", Summary: nonEmpty(it.Summary, it.Title), Description: htmlText(it.Description),
			Assignee: user(it.Assignee), Reporter: user(it.Reporter), Labels: it.Labels, Due: it.Due, Parent: it.Parent, Fields: map[string]string{}}
		x.Created, _ = parseImportTime(it.Created)
		x.Updated, _ = parseImportTime(it.Updated)
		if t, ok := parseImportTime(it.Resolved); ok {
			x.Resolved = &t
			x.Closed = true
		}
		if len(it.FixVersion) > 0 {
			x.Milestone = it.FixVersion[0]
			for _, v := range it.FixVersion {
				d.addMilestone(ImportMilestone{Name: v})
			}
		}
		for _, c := range it.Comments {
			t, _ := parseImportTime(c.Created)
			x.Comments = append(x.Comments, ImportComment{Author: ImportUser{Ref: c.Author, Name: c.Author}, Created: t, Body: htmlText(c.Body)})
		}
		for _, a := range it.Attachments {
			x.Attachments = append(x.Attachments, ImportAttachment{Name: a.Name, Size: a.Size})
		}
		for _, c := range it.Custom {
			if c.Name != "" && len(c.Values) > 0 {
				x.Fields[c.Name] = htmlText(strings.Join(c.Values, ", "))
			}
		}
		for _, l := range it.Links {
			for _, k := range l.Out {
				x.Relations = append(x.Relations, ImportRelation{Kind: l.Name, Target: strings.TrimSpace(k)})
			}
		}
		if !d.addIssue(x) {
			break
		}
	}
	return nil
}

func readTrello(d *ImportData, body []byte) error {
	var b struct {
		Name  string `json:"name"`
		Lists []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"lists"`
		Labels []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"labels"`
		Members []struct {
			ID       string `json:"id"`
			Username string `json:"username"`
			FullName string `json:"fullName"`
		} `json:"members"`
		Cards []struct {
			ID               string   `json:"id"`
			IDShort          int64    `json:"idShort"`
			Name             string   `json:"name"`
			Desc             string   `json:"desc"`
			Closed           bool     `json:"closed"`
			IDList           string   `json:"idList"`
			IDLabels         []string `json:"idLabels"`
			IDMembers        []string `json:"idMembers"`
			Due              string   `json:"due"`
			DueComplete      bool     `json:"dueComplete"`
			DateLastActivity string   `json:"dateLastActivity"`
			ShortURL         string   `json:"shortUrl"`
			Attachments      []struct {
				Name string `json:"name"`
				URL  string `json:"url"`
			} `json:"attachments"`
		} `json:"cards"`
		Actions []struct {
			Type string `json:"type"`
			Date string `json:"date"`
			Data struct {
				Text string `json:"text"`
				Card struct {
					ID string `json:"id"`
				} `json:"card"`
			} `json:"data"`
			MemberCreator struct {
				Username string `json:"username"`
				FullName string `json:"fullName"`
			} `json:"memberCreator"`
		} `json:"actions"`
		Checklists []struct {
			IDCard     string `json:"idCard"`
			Name       string `json:"name"`
			CheckItems []struct {
				Name  string `json:"name"`
				State string `json:"state"`
			} `json:"checkItems"`
		} `json:"checklists"`
	}
	if err := json.Unmarshal(body, &b); err != nil || b.Cards == nil {
		return badSource("The file is not a Trello board export (JSON)")
	}
	lists, labels, members := map[string]string{}, map[string]string{}, map[string]ImportUser{}
	for _, l := range b.Lists {
		lists[l.ID] = l.Name
	}
	for _, l := range b.Labels {
		labels[l.ID] = l.Name
	}
	for _, mb := range b.Members {
		members[mb.ID] = ImportUser{Ref: mb.Username, Name: mb.FullName}
	}
	comments, created := map[string][]ImportComment{}, map[string]time.Time{}
	for _, a := range b.Actions {
		t, _ := parseImportTime(a.Date)
		switch a.Type {
		case "commentCard":
			comments[a.Data.Card.ID] = append(comments[a.Data.Card.ID], ImportComment{Author: ImportUser{Ref: a.MemberCreator.Username, Name: a.MemberCreator.FullName}, Body: a.Data.Text, Created: t})
		case "createCard":
			created[a.Data.Card.ID] = t
		}
	}
	checklists := map[string][]string{}
	for _, c := range b.Checklists {
		lines := []string{"", c.Name + ":"}
		for _, it := range c.CheckItems {
			mark := "[ ]"
			if it.State == "complete" {
				mark = "[x]"
			}
			lines = append(lines, "- "+mark+" "+it.Name)
		}
		checklists[c.IDCard] = append(checklists[c.IDCard], lines...)
	}
	for _, c := range b.Cards {
		x := ImportIssue{Ref: nonEmpty(c.ShortURL, c.ID), Number: c.IDShort, URL: c.ShortURL, Type: "Card", Status: lists[c.IDList], Closed: c.Closed || c.DueComplete,
			Summary: c.Name, Description: c.Desc + strings.Join(checklists[c.ID], "\n"), Due: c.Due}
		for _, l := range c.IDLabels {
			if labels[l] != "" {
				x.Labels = append(x.Labels, labels[l])
			}
		}
		if len(c.IDMembers) > 0 {
			x.Assignee = members[c.IDMembers[0]]
		}
		x.Created = created[c.ID]
		if x.Created.IsZero() && len(c.ID) >= 8 {
			if sec, err := strconv.ParseInt(c.ID[:8], 16, 64); err == nil {
				x.Created = time.Unix(sec, 0).UTC()
			}
		}
		x.Updated, _ = parseImportTime(c.DateLastActivity)
		x.Comments = comments[c.ID]
		for _, a := range c.Attachments {
			x.Attachments = append(x.Attachments, ImportAttachment{Name: a.Name, URL: a.URL})
		}
		if !d.addIssue(x) {
			break
		}
	}
	return nil
}

func readLinearCSV(d *ImportData, body []byte) error {
	head, rows, err := csvRows(body)
	if err != nil {
		return err
	}
	col := map[string]int{}
	for i, h := range head {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	if _, ok := col["title"]; !ok {
		return badSource("The file is not a Linear CSV export (no Title column)")
	}
	get := func(row []string, name string) string {
		if i, ok := col[name]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	known := map[string]bool{"id": true, "title": true, "description": true, "status": true, "priority": true, "creator": true, "assignee": true, "labels": true,
		"created": true, "updated": true, "completed": true, "canceled": true, "due date": true, "parent issue": true, "cycle name": true, "cycle start": true, "cycle end": true, "team": true}
	for _, row := range rows {
		x := ImportIssue{Ref: get(row, "id"), Number: keyNumber(get(row, "id")), Type: "Issue", Status: get(row, "status"), Summary: get(row, "title"),
			Description: get(row, "description"), Priority: get(row, "priority"), Due: get(row, "due date"), Parent: get(row, "parent issue"), Fields: map[string]string{}}
		if v := get(row, "creator"); v != "" {
			x.Reporter = ImportUser{Ref: v, Name: v, Email: emailOf(v)}
		}
		if v := get(row, "assignee"); v != "" {
			x.Assignee = ImportUser{Ref: v, Name: v, Email: emailOf(v)}
		}
		for _, l := range strings.Split(get(row, "labels"), ",") {
			if l = strings.TrimSpace(l); l != "" {
				x.Labels = append(x.Labels, l)
			}
		}
		x.Created, _ = parseImportTime(get(row, "created"))
		x.Updated, _ = parseImportTime(get(row, "updated"))
		for _, k := range []string{"completed", "canceled"} {
			if t, ok := parseImportTime(get(row, k)); ok {
				x.Resolved, x.Closed = &t, true
			}
		}
		if c := get(row, "cycle name"); c != "" {
			x.Milestone = c
			d.addMilestone(ImportMilestone{Name: c, Start: importDay(get(row, "cycle start")), Due: importDay(get(row, "cycle end"))})
		}
		for name, i := range col {
			if !known[name] && i < len(row) && strings.TrimSpace(row[i]) != "" {
				x.Fields[head[i]] = row[i]
			}
		}
		if !d.addIssue(x) {
			break
		}
	}
	return nil
}

func emailOf(s string) string {
	if strings.Contains(s, "@") && !strings.ContainsAny(s, " <>") {
		return s
	}
	return ""
}

func readGitHub(d *ImportData, body []byte) error {
	type ghUser struct {
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	type ghIssue struct {
		Number      int64           `json:"number"`
		Title       string          `json:"title"`
		Body        string          `json:"body"`
		State       string          `json:"state"`
		HTMLURL     string          `json:"html_url"`
		URL         string          `json:"url"`
		PullRequest json.RawMessage `json:"pull_request"`
		Labels      []named         `json:"labels"`
		Assignee    *ghUser         `json:"assignee"`
		Assignees   []ghUser        `json:"assignees"`
		User        *ghUser         `json:"user"`
		Author      *ghUser         `json:"author"`
		CreatedAt   string          `json:"created_at"`
		CreatedAt2  string          `json:"createdAt"`
		UpdatedAt   string          `json:"updated_at"`
		UpdatedAt2  string          `json:"updatedAt"`
		ClosedAt    string          `json:"closed_at"`
		ClosedAt2   string          `json:"closedAt"`
		Milestone   *struct {
			Title string `json:"title"`
			DueOn string `json:"due_on"`
			State string `json:"state"`
		} `json:"milestone"`
		Comments json.RawMessage `json:"comments"`
	}
	var list []ghIssue
	if err := json.Unmarshal(body, &list); err != nil {
		return badSource("The file is not a GitHub issues export (a JSON list)")
	}
	for _, g := range list {
		if len(g.PullRequest) > 0 && string(g.PullRequest) != "null" {
			continue
		}
		u := func(x *ghUser) ImportUser {
			if x == nil || x.Login == "" {
				return ImportUser{}
			}
			return ImportUser{Ref: x.Login, Name: nonEmpty(x.Name, x.Login)}
		}
		x := ImportIssue{Ref: nonEmpty(g.HTMLURL, g.URL), Number: g.Number, URL: nonEmpty(g.HTMLURL, g.URL), Type: "Issue", Summary: g.Title, Description: g.Body,
			Status: strings.ToLower(g.State), Closed: strings.EqualFold(g.State, "closed"), Reporter: u(nonNil(g.User, g.Author))}
		if x.Ref == "" {
			x.Ref = "#" + strconv.FormatInt(g.Number, 10)
		}
		if g.Assignee != nil {
			x.Assignee = u(g.Assignee)
		} else if len(g.Assignees) > 0 {
			x.Assignee = u(&g.Assignees[0])
		}
		for _, l := range g.Labels {
			x.Labels = append(x.Labels, l.Name)
		}
		x.Created, _ = parseImportTime(nonEmpty(g.CreatedAt, g.CreatedAt2))
		x.Updated, _ = parseImportTime(nonEmpty(g.UpdatedAt, g.UpdatedAt2))
		if t, ok := parseImportTime(nonEmpty(g.ClosedAt, g.ClosedAt2)); ok {
			x.Resolved = &t
		}
		if g.Milestone != nil {
			x.Milestone = g.Milestone.Title
			d.addMilestone(ImportMilestone{Name: g.Milestone.Title, Due: importDay(g.Milestone.DueOn), Closed: g.Milestone.State == "closed"})
		}
		var cs []struct {
			Author    *ghUser `json:"author"`
			User      *ghUser `json:"user"`
			Body      string  `json:"body"`
			CreatedAt string  `json:"createdAt"`
			Created2  string  `json:"created_at"`
		}
		if json.Unmarshal(g.Comments, &cs) == nil {
			for _, c := range cs {
				t, _ := parseImportTime(nonEmpty(c.CreatedAt, c.Created2))
				x.Comments = append(x.Comments, ImportComment{Author: u(nonNil(c.Author, c.User)), Body: c.Body, Created: t})
			}
		}
		if !d.addIssue(x) {
			break
		}
	}
	return nil
}

func nonNil[T any](a, b *T) *T {
	if a != nil {
		return a
	}
	return b
}

// gitlabSource reads a GitLab project's issues through its API with a
// token. Connections may reach private addresses (an administrator typed
// the address) but never cloud metadata; redirects are not followed.
type gitlabSource struct {
	base, path, token string
	client            *http.Client
	// bytes counts what was read from GitLab, stopped at importMaxData.
	bytes int64
}

var gitlabPath = regexp.MustCompile(`^[A-Za-z0-9_.\-]+(/[A-Za-z0-9_.\-]+){1,20}$`)

func newGitLabSource(base, path, token string, allowPrivate bool) (*gitlabSource, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, refuse(400, "baseUrl must be a GitLab address such as https://gitlab.example.com")
	}
	path = strings.Trim(strings.TrimSpace(path), "/")
	if !gitlabPath.MatchString(path) || slices.ContainsFunc(strings.Split(path, "/"), func(s string) bool { return strings.Trim(s, ".") == "" }) {
		return nil, refuse(400, "path must be the project's path, such as group/project")
	}
	token = strings.TrimSpace(token)
	if token == "" || len(token) > 500 || strings.ContainsAny(token, " \r\n\t") {
		return nil, refuse(400, "token must be a GitLab access token with read_api")
	}
	return &gitlabSource{base: strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"), path: path, token: token, client: &http.Client{
		Timeout:       60 * time.Second,
		Transport:     &http.Transport{DialContext: importDialer(allowPrivate).DialContext, Proxy: nil, TLSHandshakeTimeout: 10 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (g *gitlabSource) project() string { return url.PathEscape(g.path) }

// get reads one API page into v and says whether there is a next one.
func (g *gitlabSource) get(ctx context.Context, path string, v any) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", g.base+"/api/v4/"+path, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)
	req.Header.Set("Accept", "application/json")
	resp, err := g.client.Do(req)
	if err != nil {
		return false, badSource("GitLab could not be reached at %s (a private address needs Allow A Private Address)", g.base)
	}
	defer resp.Body.Close()
	if err := gitlabStatus(resp.StatusCode); err != nil {
		return false, err
	}
	left := importMaxData - g.bytes
	if left <= 0 {
		return false, badSource("The GitLab project has too much to import at once")
	}
	body := &countReader{r: io.LimitReader(resp.Body, min(32<<20, left+1))}
	err = json.NewDecoder(body).Decode(v)
	g.bytes += body.n
	if g.bytes > importMaxData {
		return false, badSource("The GitLab project has too much to import at once")
	}
	if err != nil {
		return false, badSource("GitLab's answer could not be read")
	}
	return resp.Header.Get("X-Next-Page") != "", nil
}

// gitlabStatus says only whether GitLab refused or failed, never its code.
func gitlabStatus(code int) error {
	switch {
	case code == 200:
		return nil
	case code >= 400 && code < 500:
		return badSource("GitLab refused the request: check the address, the project path and that the token has read_api on the project")
	default:
		return badSource("GitLab could not answer; try again later")
	}
}

// countReader counts what is read through it.
type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

var gitlabUpload = regexp.MustCompile(`\]\((/uploads/([0-9a-f]{32})/([^)\s]{1,200}))\)`)

func (g *gitlabSource) read(ctx context.Context, beat func(int)) (*ImportData, error) {
	d := &ImportData{Issues: []ImportIssue{}, Milestones: []ImportMilestone{}, Problems: []string{}}
	type glUser struct {
		Username string `json:"username"`
		Name     string `json:"name"`
		Email    string `json:"public_email"`
	}
	user := func(u *glUser) ImportUser {
		if u == nil {
			return ImportUser{}
		}
		return ImportUser{Ref: u.Username, Name: u.Name, Email: u.Email}
	}
	for page := 1; page <= 200; page++ {
		var ms []struct {
			Title     string `json:"title"`
			StartDate string `json:"start_date"`
			DueDate   string `json:"due_date"`
			State     string `json:"state"`
		}
		more, err := g.get(ctx, "projects/"+g.project()+"/milestones?per_page=100&page="+strconv.Itoa(page), &ms)
		if err != nil {
			return nil, err
		}
		for _, x := range ms {
			d.addMilestone(ImportMilestone{Name: x.Title, Start: importDay(x.StartDate), Due: importDay(x.DueDate), Closed: x.State == "closed"})
		}
		if !more {
			break
		}
	}
	for page := 1; page <= importMaxIssues/100+1; page++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var list []struct {
			IID         int64    `json:"iid"`
			Title       string   `json:"title"`
			Description string   `json:"description"`
			State       string   `json:"state"`
			IssueType   string   `json:"issue_type"`
			Labels      []string `json:"labels"`
			Author      *glUser  `json:"author"`
			Assignee    *glUser  `json:"assignee"`
			CreatedAt   string   `json:"created_at"`
			UpdatedAt   string   `json:"updated_at"`
			ClosedAt    string   `json:"closed_at"`
			DueDate     string   `json:"due_date"`
			WebURL      string   `json:"web_url"`
			Milestone   *struct {
				Title string `json:"title"`
			} `json:"milestone"`
			Epic *struct {
				IID int64 `json:"iid"`
			} `json:"epic"`
		}
		more, err := g.get(ctx, "projects/"+g.project()+"/issues?scope=all&order_by=created_at&sort=asc&per_page=100&page="+strconv.Itoa(page), &list)
		if err != nil {
			return nil, err
		}
		for _, it := range list {
			x := ImportIssue{Ref: g.path + "#" + strconv.FormatInt(it.IID, 10), Number: it.IID, URL: it.WebURL, Type: nonEmpty(it.IssueType, "issue"),
				Status: it.State, Closed: it.State == "closed", Summary: it.Title, Description: it.Description, Labels: it.Labels,
				Reporter: user(it.Author), Assignee: user(it.Assignee), Due: it.DueDate}
			x.Created, _ = parseImportTime(it.CreatedAt)
			x.Updated, _ = parseImportTime(it.UpdatedAt)
			if t, ok := parseImportTime(it.ClosedAt); ok {
				x.Resolved = &t
			}
			if it.Milestone != nil {
				x.Milestone = it.Milestone.Title
			}
			for np := 1; np <= 10; np++ {
				var notes []struct {
					Body      string  `json:"body"`
					Author    *glUser `json:"author"`
					CreatedAt string  `json:"created_at"`
					System    bool    `json:"system"`
				}
				more, err := g.get(ctx, "projects/"+g.project()+"/issues/"+strconv.FormatInt(it.IID, 10)+"/notes?sort=asc&order_by=created_at&per_page=100&page="+strconv.Itoa(np), &notes)
				if err != nil {
					return nil, err
				}
				for _, n := range notes {
					if n.System || len(x.Comments) >= importMaxComments {
						continue
					}
					t, _ := parseImportTime(n.CreatedAt)
					x.Comments = append(x.Comments, ImportComment{Author: user(n.Author), Body: n.Body, Created: t})
				}
				if !more || len(x.Comments) >= importMaxComments {
					break
				}
			}
			var mrs []struct {
				IID    int64  `json:"iid"`
				Title  string `json:"title"`
				WebURL string `json:"web_url"`
			}
			if _, err := g.get(ctx, "projects/"+g.project()+"/issues/"+strconv.FormatInt(it.IID, 10)+"/related_merge_requests?per_page=100", &mrs); err == nil {
				for _, mr := range mrs {
					x.Links = append(x.Links, ImportLink{Kind: "merge_request", Ref: strconv.FormatInt(mr.IID, 10), Title: "!" + strconv.FormatInt(mr.IID, 10) + " " + mr.Title, URL: mr.WebURL})
				}
			}
			texts := []string{x.Description}
			for _, c := range x.Comments {
				texts = append(texts, c.Body)
			}
			seen := map[string]bool{}
			for _, t := range texts {
				for _, m := range gitlabUpload.FindAllStringSubmatch(t, -1) {
					if !seen[m[1]] {
						seen[m[1]] = true
						x.Attachments = append(x.Attachments, ImportAttachment{Name: m[3], URL: g.base + "/" + g.path + m[1]})
					}
				}
			}
			if !d.addIssue(x) {
				return d, nil
			}
		}
		beat(len(d.Issues))
		if !more || len(list) == 0 {
			break
		}
	}
	return d, nil
}

// open starts reading one upload through the API; the caller streams it,
// bounded, and closes it.
func (g *gitlabSource) open(ctx context.Context, a ImportAttachment) (string, io.ReadCloser, error) {
	m := gitlabUploadURL.FindStringSubmatch(a.URL)
	if m == nil || !strings.HasPrefix(a.URL, g.base+"/") {
		return "", nil, badSource("not a GitLab upload")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", g.base+"/api/v4/projects/"+g.project()+"/uploads/"+m[1]+"/"+m[2], nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("PRIVATE-TOKEN", g.token)
	resp, err := g.client.Do(req)
	if err != nil {
		return "", nil, badSource("GitLab could not be reached")
	}
	if err := gitlabStatus(resp.StatusCode); err != nil {
		resp.Body.Close()
		return "", nil, err
	}
	name, _ := url.PathUnescape(m[2])
	return cleanName(name), resp.Body, nil
}

var gitlabUploadURL = regexp.MustCompile(`/uploads/([0-9a-f]{32})/([^/?#]{1,200})$`)
