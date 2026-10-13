package mailcow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"wemanageit/internal/platform"
)

// Change is mailcow's answer to a change.
type Change struct {
	Messages []Message `json:"messages"`
}

// EditInput changes items of a kind; Attr holds mailcow's attributes.
type EditInput struct {
	Items []string       `json:"items"`
	Attr  map[string]any `json:"attr"`
}

// DeleteInput removes items of a kind. Confirm repeats the item (or, for
// several, their count) for kinds that need it, such as domains.
type DeleteInput struct {
	Items   []string `json:"items"`
	Confirm string   `json:"confirm"`
}

func resourceKind(w http.ResponseWriter, r *http.Request) (Kind, bool) {
	k, ok := kind(r.PathValue("kind"))
	if !ok {
		platform.Error(w, 404, "Unknown mailcow object kind")
	}
	return k, ok
}

// apiError writes a mailcow failure: 502 when mailcow could not be reached
// or read, 422 when it refused the request.
func apiError(w http.ResponseWriter, err error, msgs []Message) {
	var e *APIError
	if errors.As(err, &e) && e.Status < 500 && e.Status != 0 && e.Status != 401 {
		platform.JSON(w, 422, map[string]any{"error": e.Error(), "messages": e.Messages})
		return
	}
	if msgs != nil {
		platform.JSON(w, 422, map[string]any{"error": err.Error(), "messages": msgs})
		return
	}
	platform.Error(w, 502, err.Error())
}

func (m *Module) listResource(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.connected(w, r)
	if !ok {
		return
	}
	k, ok := resourceKind(w, r)
	if !ok {
		return
	}
	p, ok := k.path(r.URL.Query().Get("for"))
	if !ok {
		platform.Error(w, 400, "Name the "+k.For+" to read")
		return
	}
	raw, err := c.GetRaw(r.Context(), p)
	if err != nil {
		apiError(w, err, nil)
		return
	}
	if k.Object {
		platform.JSON(w, 200, json.RawMessage(raw))
		return
	}
	platform.JSON(w, 200, records(raw))
}

func (m *Module) addResource(w http.ResponseWriter, r *http.Request) {
	c, s, ok := m.connected(w, r)
	if !ok {
		return
	}
	k, ok := resourceKind(w, r)
	if !ok {
		return
	}
	if k.Add == "" {
		platform.Error(w, 405, k.Title+" cannot be added through mailcow's API")
		return
	}
	var attr map[string]any
	if !platform.Decode(w, r, &attr) {
		return
	}
	msgs, err := c.Post(r.Context(), k.Add, attr)
	if err != nil {
		platform.Audit(m.DB, r, "mailcow."+k.ID+".add", s.ID+":"+describe(k, attr), "failure")
		apiError(w, err, msgs)
		return
	}
	platform.Audit(m.DB, r, "mailcow."+k.ID+".add", s.ID+":"+describe(k, attr), "success")
	platform.JSON(w, 200, Change{Messages: msgs})
}

// describe names what an add creates, for the audit log; secrets are
// never included.
func describe(k Kind, attr map[string]any) string {
	for _, f := range []string{k.Key, "username", "address", "domain", "local_part", "name", "hostname"} {
		if v, ok := attr[f].(string); ok && v != "" && f != "" {
			if f == "local_part" {
				if d, ok := attr["domain"].(string); ok {
					return v + "@" + d
				}
			}
			return v
		}
	}
	return k.ID
}

func validItems(items []string) bool {
	if len(items) == 0 || len(items) > 1000 {
		return false
	}
	for _, i := range items {
		if i == "" || len(i) > 512 || strings.ContainsAny(i, "\x00\r\n") {
			return false
		}
	}
	return true
}

func (m *Module) editResource(w http.ResponseWriter, r *http.Request) {
	c, s, ok := m.connected(w, r)
	if !ok {
		return
	}
	k, ok := resourceKind(w, r)
	if !ok {
		return
	}
	if k.Edit == "" {
		platform.Error(w, 405, k.Title+" cannot be changed through mailcow's API")
		return
	}
	var in EditInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !k.Object && !validItems(in.Items) {
		platform.Error(w, 400, "Name 1 to 1000 items to change")
		return
	}
	if in.Items == nil {
		in.Items = []string{}
	}
	if in.Attr == nil {
		in.Attr = map[string]any{}
	}
	if k.ID == "mailbox" {
		if _, ok := in.Attr["sender_acl"]; ok && len(in.Items) == 1 {
			// Keep linked mailboxes in the list, so a full replace from the
			// mailbox editor does not silently break a link's send-as.
			in.Attr["sender_acl"] = m.keepLinkedSenders(r.Context(), s.ID, in.Items[0], in.Attr["sender_acl"])
		}
	}
	msgs, err := c.Post(r.Context(), k.Edit, map[string]any{"items": in.Items, "attr": in.Attr})
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	platform.Audit(m.DB, r, "mailcow."+k.ID+".edit", s.ID+":"+strings.Join(first(in.Items, 20), ","), outcome)
	if err != nil {
		apiError(w, err, msgs)
		return
	}
	platform.JSON(w, 200, Change{Messages: msgs})
}

func first(items []string, n int) []string {
	if len(items) > n {
		return append(append([]string{}, items[:n]...), fmt.Sprintf("+%d more", len(items)-n))
	}
	return items
}

func (m *Module) deleteResource(w http.ResponseWriter, r *http.Request) {
	c, s, ok := m.connected(w, r)
	if !ok {
		return
	}
	k, ok := resourceKind(w, r)
	if !ok {
		return
	}
	if k.Delete == "" {
		platform.Error(w, 405, k.Title+" cannot be deleted through mailcow's API")
		return
	}
	var in DeleteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !validItems(in.Items) {
		platform.Error(w, 400, "Name 1 to 1000 items to delete")
		return
	}
	if k.Confirm {
		want := in.Items[0]
		if len(in.Items) > 1 {
			want = strconv.Itoa(len(in.Items))
		}
		if strings.TrimSpace(in.Confirm) != want {
			platform.Error(w, 400, "Type "+strconv.Quote(want)+" to confirm; deleting removes the mail it holds")
			return
		}
	}
	// mailcow reads a delete's body as the list of items itself.
	msgs, err := c.Post(r.Context(), k.Delete, in.Items)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	platform.Audit(m.DB, r, "mailcow."+k.ID+".delete", s.ID+":"+strings.Join(first(in.Items, 20), ","), outcome)
	if err != nil {
		apiError(w, err, msgs)
		return
	}
	if k.ID == "mailbox" {
		// A deleted mailbox takes its folders and ACLs with it.
		_, _ = m.DB.Exec(r.Context(), `DELETE FROM mailcow_links WHERE server_id::text=$1 AND (lower(master)=ANY($2) OR lower(linked)=ANY($2))`, s.ID, lower(in.Items))
	}
	platform.JSON(w, 200, Change{Messages: msgs})
}

func lower(items []string) []string {
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = strings.ToLower(s)
	}
	return out
}

func (m *Module) logs(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.connected(w, r)
	if !ok {
		return
	}
	log := r.PathValue("log")
	known := false
	for _, l := range Logs {
		known = known || l == log
	}
	if !known {
		platform.Error(w, 404, "Unknown mailcow log")
		return
	}
	count := 100
	if v := r.URL.Query().Get("count"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 10000 {
			platform.Error(w, 400, "Read 1 to 10000 lines")
			return
		}
		count = n
	}
	raw, err := c.GetRaw(r.Context(), "get/logs/"+log+"/"+strconv.Itoa(count))
	if err != nil {
		apiError(w, err, nil)
		return
	}
	if log == "rspamd-stats" {
		platform.JSON(w, 200, json.RawMessage(raw))
		return
	}
	platform.JSON(w, 200, records(raw))
}

// CallInput is one raw API call for the console: GET for get/ and search/
// paths, POST with body for add/, edit/ and delete/.
type CallInput struct {
	Path string          `json:"path"`
	Body json.RawMessage `json:"body,omitempty"`
}

// call runs one API call as given, for everything the page has no form
// for. Changes are audited by path.
func (m *Module) call(w http.ResponseWriter, r *http.Request) {
	c, s, ok := m.connected(w, r)
	if !ok {
		return
	}
	var in CallInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Path = strings.Trim(strings.TrimSpace(in.Path), "/")
	in.Path = strings.TrimPrefix(strings.TrimPrefix(in.Path, "api/v1/"), "/")
	if !ValidPath(in.Path) {
		platform.Error(w, 400, "Enter a path below /api/v1/, such as get/domain/all")
		return
	}
	if strings.HasPrefix(in.Path, "get/") {
		if len(in.Body) > 0 && string(in.Body) != "null" {
			platform.Error(w, 400, "Reads take no body")
			return
		}
		raw, err := c.GetRaw(r.Context(), in.Path)
		if err != nil {
			apiError(w, err, nil)
			return
		}
		platform.JSON(w, 200, map[string]any{"result": json.RawMessage(raw)})
		return
	}
	if len(in.Body) == 0 || !json.Valid(in.Body) {
		platform.Error(w, 400, "Changes need a JSON body")
		return
	}
	msgs, err := c.Post(r.Context(), in.Path, in.Body)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	platform.Audit(m.DB, r, "mailcow.call", s.ID+":"+in.Path, outcome)
	if err != nil {
		apiError(w, err, msgs)
		return
	}
	platform.JSON(w, 200, map[string]any{"result": msgs})
}

// Overview summarizes a server. Errors names what could not be read.
type Overview struct {
	Version    string           `json:"version"`
	Containers []map[string]any `json:"containers"`
	Vmail      json.RawMessage  `json:"vmail"`
	Domains    int              `json:"domains"`
	Mailboxes  int              `json:"mailboxes"`
	Aliases    int              `json:"aliases"`
	Queue      int              `json:"queue"`
	Quarantine int              `json:"quarantine"`
	Links      int              `json:"links"`
	LinkErrors int              `json:"linkErrors"`
	// NearQuota lists mailboxes at 90% of their quota or more.
	NearQuota []map[string]any `json:"nearQuota"`
	Errors    []string         `json:"errors"`
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	c, s, ok := m.connected(w, r)
	if !ok {
		return
	}
	o := Overview{Containers: []map[string]any{}, NearQuota: []map[string]any{}, Errors: []string{}, Vmail: json.RawMessage("null")}
	var mu sync.Mutex
	var wg sync.WaitGroup
	fail := func(what string, err error) {
		mu.Lock()
		o.Errors = append(o.Errors, what+": "+err.Error())
		mu.Unlock()
	}
	read := func(what, p string, use func(json.RawMessage)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, err := c.GetRaw(r.Context(), p)
			if err != nil {
				fail(what, err)
				return
			}
			mu.Lock()
			use(raw)
			mu.Unlock()
		}()
	}
	read("version", "get/status/version", func(raw json.RawMessage) {
		var v struct {
			Version string `json:"version"`
		}
		_ = json.Unmarshal(raw, &v)
		o.Version = v.Version
	})
	read("containers", "get/status/containers", func(raw json.RawMessage) { o.Containers = records(raw) })
	read("mail storage", "get/status/vmail", func(raw json.RawMessage) { o.Vmail = raw })
	read("domains", "get/domain/all", func(raw json.RawMessage) { o.Domains = len(records(raw)) })
	read("mailboxes", "get/mailbox/all", func(raw json.RawMessage) {
		boxes := records(raw)
		o.Mailboxes = len(boxes)
		for _, b := range boxes {
			if p, ok := number(b["percent_in_use"]); ok && p >= 90 {
				o.NearQuota = append(o.NearQuota, map[string]any{"username": b["username"], "percent": p, "quota": b["quota"], "used": b["quota_used"]})
			}
		}
	})
	read("aliases", "get/alias/all", func(raw json.RawMessage) { o.Aliases = len(records(raw)) })
	read("mail queue", "get/mailq/all", func(raw json.RawMessage) { o.Queue = len(records(raw)) })
	read("quarantine", "get/quarantine/all", func(raw json.RawMessage) { o.Quarantine = len(records(raw)) })
	wg.Wait()
	_ = m.DB.QueryRow(r.Context(), `SELECT count(*),count(*) FILTER (WHERE status='failed') FROM mailcow_links WHERE server_id::text=$1`, s.ID).Scan(&o.Links, &o.LinkErrors)
	platform.JSON(w, 200, o)
}

// number reads mailcow's numbers, which are sometimes strings.
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	}
	return 0, false
}

// mailbox reads one mailbox; ok is false when mailcow has none by that name.
func mailbox(ctx context.Context, c *Client, username string) (map[string]any, bool, error) {
	if !forPattern.MatchString(username) {
		return nil, false, nil
	}
	list, err := c.List(ctx, "get/mailbox/"+username)
	if err != nil {
		return nil, false, err
	}
	for _, b := range list {
		if u, _ := b["username"].(string); strings.EqualFold(u, username) {
			return b, true, nil
		}
	}
	return nil, false, nil
}
