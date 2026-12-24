package work

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// This file reads a Jira site's project through its API, with its
// attachments, as the GitLab import does for GitLab. Items go through the
// same reader as a JSON export, so both map the same way.

// ImportJiraInput reads a Jira project through its API.
type ImportJiraInput struct {
	ProjectID string `json:"projectId"`
	BaseURL   string `json:"baseUrl"`
	// Key is the project's key in Jira.
	Key string `json:"key"`
	// Email goes with an API token on Jira Cloud; empty sends the token
	// alone, as a personal access token on your own server.
	Email string `json:"email"`
	Token string `json:"token"`
	// AllowPrivate lets the import reach a private address, as for GitLab.
	AllowPrivate bool `json:"allowPrivate"`
}

// importSource reads the items and files of a source through its API.
type importSource interface {
	read(ctx context.Context, beat func(int)) (*ImportData, error)
	open(ctx context.Context, a ImportAttachment) (string, io.ReadCloser, error)
}

type jiraSource struct {
	base, key, auth string
	client          *http.Client
	bytes           int64
	// cloud is whether the site is Jira Cloud, whose search pages by token.
	cloud bool
	// wait pauses when the site asks for it (replaced in tests).
	wait func(ctx context.Context, d time.Duration) error
}

var jiraKeyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,99}$`)

func newJiraSource(base, key, email, token string, allowPrivate bool) (*jiraSource, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, refuse(400, "baseUrl must be a Jira address such as https://jira.example.com")
	}
	if u.Scheme == "http" && !allowPrivate {
		return nil, refuse(400, "baseUrl must be https, unless the address is a private one you allow")
	}
	key = strings.ToUpper(strings.TrimSpace(key))
	if !jiraKeyPattern.MatchString(key) {
		return nil, refuse(400, "key must be the project's key in Jira, such as OPS")
	}
	email, token = strings.TrimSpace(email), strings.TrimSpace(token)
	if len(email) > 254 || strings.ContainsAny(email, ": \r\n\t") {
		return nil, refuse(400, "email must be the address the token belongs to")
	}
	if token == "" || len(token) > 1000 || strings.ContainsAny(token, " \r\n\t") {
		return nil, refuse(400, "token must be an API token or a personal access token")
	}
	auth := "Bearer " + token
	if email != "" {
		auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(email+":"+token))
	}
	return &jiraSource{base: strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"), key: key, auth: auth, client: &http.Client{
		Timeout:       60 * time.Second,
		Transport:     &http.Transport{DialContext: importDialer(allowPrivate).DialContext, Proxy: nil, TLSHandshakeTimeout: 10 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, wait: func(ctx context.Context, d time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
			return nil
		}
	}}, nil
}

// jiraStatus says only whether Jira refused or failed, never its code.
func jiraStatus(code int) error {
	switch {
	case code == 200:
		return nil
	case code >= 300 && code < 500:
		return badSource("Jira refused the request: check the address, the project key, the email and the token, and that the account may browse the project")
	default:
		return badSource("Jira could not answer; try again later")
	}
}

// do asks once, and again at most three times when Jira says to slow down.
func (j *jiraSource) do(ctx context.Context, path string) (*http.Response, error) {
	for try := 0; ; try++ {
		req, err := http.NewRequestWithContext(ctx, "GET", j.base+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", j.auth)
		req.Header.Set("X-Atlassian-Token", "no-check")
		resp, err := j.client.Do(req)
		if err != nil {
			return nil, badSource("Jira could not be reached at %s (a private address needs Allow A Private Address)", j.base)
		}
		if resp.StatusCode != http.StatusTooManyRequests || try >= 3 {
			return resp, nil
		}
		resp.Body.Close()
		n, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		if err := j.wait(ctx, time.Duration(min(max(n, 1), 60))*time.Second); err != nil {
			return nil, err
		}
	}
}

func (j *jiraSource) get(ctx context.Context, path string, v any) error {
	resp, err := j.do(ctx, path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := jiraStatus(resp.StatusCode); err != nil {
		return err
	}
	left := importMaxData - j.bytes
	if left <= 0 {
		return badSource("The Jira project has too much to import at once")
	}
	body := &countReader{r: io.LimitReader(resp.Body, min(64<<20, left+1))}
	err = json.NewDecoder(body).Decode(v)
	j.bytes += body.n
	if j.bytes > importMaxData {
		return badSource("The Jira project has too much to import at once")
	}
	if err != nil {
		return badSource("Jira's answer could not be read")
	}
	return nil
}

func (j *jiraSource) read(ctx context.Context, beat func(int)) (*ImportData, error) {
	d := &ImportData{Issues: []ImportIssue{}, Milestones: []ImportMilestone{}, Problems: []string{}}
	var info struct {
		DeploymentType string `json:"deploymentType"`
	}
	if err := j.get(ctx, "/rest/api/2/serverInfo", &info); err != nil {
		return nil, err
	}
	j.cloud = strings.EqualFold(info.DeploymentType, "Cloud")
	var versions []struct {
		Name        string `json:"name"`
		StartDate   string `json:"startDate"`
		ReleaseDate string `json:"releaseDate"`
		Released    bool   `json:"released"`
	}
	if err := j.get(ctx, "/rest/api/2/project/"+j.key+"/versions", &versions); err != nil {
		return nil, err
	}
	for _, x := range versions {
		d.addMilestone(ImportMilestone{Name: x.Name, Start: importDay(x.StartDate), Due: importDay(x.ReleaseDate), Closed: x.Released})
	}
	// Custom fields go by the names people know.
	var fields []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := j.get(ctx, "/rest/api/2/field", &fields); err != nil {
		return nil, err
	}
	names, taken := map[string]string{}, map[string]bool{}
	for _, f := range fields {
		if !strings.HasPrefix(f.ID, "customfield_") {
			continue
		}
		name := bounded(strings.TrimSpace(f.Name), 80)
		if name == "" || taken[strings.ToLower(name)] {
			name = strings.TrimSpace(name + " (" + f.ID + ")")
		}
		taken[strings.ToLower(name)] = true
		names[f.ID] = name
	}
	jql := url.QueryEscape(`project = "` + j.key + `" ORDER BY key ASC`)
	next, at := "", 0
	for page := 0; page <= importMaxIssues/10; page++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		path := "/rest/api/2/search?maxResults=50&fields=*all&startAt=" + strconv.Itoa(at) + "&jql=" + jql
		if j.cloud {
			path = "/rest/api/3/search/jql?maxResults=50&fields=*all&jql=" + jql
			if next != "" {
				path += "&nextPageToken=" + url.QueryEscape(next)
			}
		}
		var list struct {
			Issues        []jiraItem `json:"issues"`
			Total         int        `json:"total"`
			NextPageToken string     `json:"nextPageToken"`
		}
		if err := j.get(ctx, path, &list); err != nil {
			return nil, err
		}
		if len(list.Issues) == 0 {
			break
		}
		for i := range list.Issues {
			if err := j.complete(ctx, &list.Issues[i]); err != nil {
				return nil, err
			}
		}
		body, err := json.Marshal(map[string]any{"issues": list.Issues})
		if err != nil {
			return nil, err
		}
		before := len(d.Issues)
		if err := readJiraJSON(d, body); err != nil {
			return nil, err
		}
		for i := before; i < len(d.Issues); i++ {
			x := &d.Issues[i]
			x.URL = importURL(j.base + "/browse/" + x.Ref)
			named := map[string]string{}
			for k, v := range x.Fields {
				named[nonEmpty(names[k], k)] = v
			}
			x.Fields = named
		}
		beat(len(d.Issues))
		at += len(list.Issues)
		if len(d.Issues)-before < len(list.Issues) || (j.cloud && list.NextPageToken == "") || (!j.cloud && at >= list.Total) {
			break
		}
		next = list.NextPageToken
	}
	return d, nil
}

// jiraItem is an item as the search answers it.
type jiraItem struct {
	Key    string                     `json:"key"`
	Self   string                     `json:"self"`
	Fields map[string]json.RawMessage `json:"fields"`
}

// complete reads the comments and worklogs the search left out: it answers
// only the first ones of an item.
func (j *jiraSource) complete(ctx context.Context, x *jiraItem) error {
	for field, kind := range map[string]struct {
		path, list string
		max        int
	}{"comment": {"comment", "comments", importMaxComments}, "worklog": {"worklog", "worklogs", importMaxWorklogs}} {
		have := map[string]json.RawMessage{}
		_ = json.Unmarshal(x.Fields[field], &have)
		var list []json.RawMessage
		var total int
		_ = json.Unmarshal(have[kind.list], &list)
		_ = json.Unmarshal(have["total"], &total)
		if total <= len(list) || len(list) > kind.max {
			continue
		}
		version := "2"
		if j.cloud {
			version = "3"
		}
		var all []json.RawMessage
		for len(all) < min(total, kind.max+1) {
			page := map[string]json.RawMessage{}
			if err := j.get(ctx, "/rest/api/"+version+"/issue/"+url.PathEscape(x.Key)+"/"+kind.path+"?maxResults=100&startAt="+strconv.Itoa(len(all)), &page); err != nil {
				return err
			}
			var more []json.RawMessage
			_ = json.Unmarshal(page[kind.list], &more)
			if len(more) == 0 {
				break
			}
			all = append(all, more...)
		}
		if len(all) > len(list) {
			raw, err := json.Marshal(map[string]any{kind.list: all})
			if err != nil {
				return err
			}
			x.Fields[field] = raw
		}
	}
	return nil
}

var (
	jiraCloudFile  = regexp.MustCompile(`^/rest/api/[23]/attachment/content/([0-9]{1,20})$`)
	jiraServerFile = regexp.MustCompile(`^/secure/attachment/([0-9]{1,20})/[^/?#]{1,300}$`)
)

// open starts reading one attachment: only an address of the same site, of
// the shape Jira gives, so an item cannot send the token elsewhere.
func (j *jiraSource) open(ctx context.Context, a ImportAttachment) (string, io.ReadCloser, error) {
	path, ok := strings.CutPrefix(a.URL, j.base)
	if !ok {
		return "", nil, badSource("not a file of this Jira")
	}
	if m := jiraCloudFile.FindStringSubmatch(path); m != nil {
		path = "/rest/api/3/attachment/content/" + m[1] + "?redirect=false"
	} else if !jiraServerFile.MatchString(path) {
		return "", nil, badSource("not a file of this Jira")
	}
	resp, err := j.do(ctx, path)
	if err != nil {
		return "", nil, err
	}
	if err := jiraStatus(resp.StatusCode); err != nil {
		resp.Body.Close()
		return "", nil, err
	}
	return cleanName(a.Name), resp.Body, nil
}

// jiraSecret keeps the email and the token of a job together.
type jiraSecret struct {
	Email string `json:"email"`
	Token string `json:"token"`
}

// sourceOf opens a job's source again with its kept secret.
func sourceOf(source, base, name, secret string, private bool) (importSource, error) {
	switch source {
	case "gitlab":
		return newGitLabSource(base, name, secret, private)
	case "jira":
		var s jiraSecret
		if err := json.Unmarshal([]byte(secret), &s); err != nil {
			return nil, err
		}
		return newJiraSource(base, name, s.Email, s.Token, private)
	}
	return nil, errors.New("the source has no API")
}

// jiraImport starts reading a Jira project; the job is ready when the read
// finishes.
func (m *Module) jiraImport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	var in ImportJiraInput
	if !platform.Decode(w, r, &in) {
		return
	}
	src, err := newJiraSource(in.BaseURL, in.Key, in.Email, in.Token, in.AllowPrivate)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	p, err := m.importTarget(ctx, v, in.ProjectID, "jira")
	if err != nil {
		fail(w, err, "Import")
		return
	}
	secret, _ := json.Marshal(jiraSecret{Email: strings.TrimSpace(in.Email), Token: strings.TrimSpace(in.Token)})
	id, err := m.newImportJob(ctx, r, v, p, "jira", src.key, src.base, string(secret), in.AllowPrivate)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	go m.fetchSource(context.WithoutCancel(ctx), id, src)
	job, err := m.importJob(ctx, m.DB, id)
	if err != nil {
		fail(w, err, "Import")
		return
	}
	platform.JSON(w, 202, job)
}
