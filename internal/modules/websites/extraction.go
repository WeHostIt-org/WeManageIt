package websites

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

// AISettings configures content extraction through the Claude API. The
// API key is write-only: send apiKey to set it, clearKey to remove it.
type AISettings struct {
	Enabled  bool   `json:"enabled"`
	Model    string `json:"model"`
	BaseURL  string `json:"baseUrl"`
	HasKey   bool   `json:"hasKey"`
	APIKey   string `json:"apiKey,omitempty"`
	ClearKey bool   `json:"clearKey,omitempty"`
}

// Extraction is an AI proposal that moves a site's hardcoded text,
// prices, links and image references into content files. It is advice:
// nothing changes until an administrator adds it to the draft, where it
// is reviewed and published like any other change.
type Extraction struct {
	ID string `json:"id"`
	// Commit is the branch head the proposal was made from.
	Commit string `json:"commit"`
	// State is running, ready, failed or applied.
	State   string         `json:"state"`
	Summary string         `json:"summary"`
	Files   []ProposedFile `json:"files"`
	// Sent lists the files Claude read; Omitted those left out to stay
	// within the request's size; Rejected the proposed files not kept.
	Sent      []string   `json:"sent"`
	Omitted   []string   `json:"omitted"`
	Rejected  []Rejected `json:"rejected"`
	Model     string     `json:"model"`
	Error     string     `json:"error"`
	CreatedBy string     `json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	AppliedBy string     `json:"appliedBy"`
	AppliedAt *time.Time `json:"appliedAt"`
}

// ProposedFile is a file's complete new text and why it changes.
type ProposedFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Reason  string `json:"reason"`
	// New is true when the file does not exist yet.
	New bool `json:"new"`
}

// Rejected is a proposed file that was not kept, and why.
type Rejected struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

const extractionSchema = `CREATE TABLE website_settings(id int PRIMARY KEY CHECK(id=1),ai_enabled boolean NOT NULL DEFAULT false,
 ai_model text NOT NULL DEFAULT 'claude-opus-5-5',ai_base_url text NOT NULL DEFAULT 'https://api.anthropic.com',ai_key text NOT NULL DEFAULT '');
INSERT INTO website_settings(id) VALUES(1);
CREATE TABLE website_extractions(id uuid PRIMARY KEY,site_id uuid NOT NULL REFERENCES website_sites(id) ON DELETE CASCADE,commit text NOT NULL DEFAULT '',
 state text NOT NULL CHECK(state IN ('running','ready','failed','applied')),summary text NOT NULL DEFAULT '',files jsonb NOT NULL DEFAULT '[]',
 sent jsonb NOT NULL DEFAULT '[]',omitted jsonb NOT NULL DEFAULT '[]',rejected jsonb NOT NULL DEFAULT '[]',model text NOT NULL DEFAULT '',error text NOT NULL DEFAULT '',
 created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),applied_by text NOT NULL DEFAULT '',applied_at timestamptz);
CREATE INDEX website_extractions_site ON website_extractions(site_id,created_at DESC);`

const extractionColumns = `id::text,commit,state,summary,files,sent,omitted,rejected,model,error,created_by,created_at,applied_by,applied_at`

func scanExtraction(row interface{ Scan(...any) error }) (Extraction, error) {
	var e Extraction
	var files, sent, omitted, rejected []byte
	err := row.Scan(&e.ID, &e.Commit, &e.State, &e.Summary, &files, &sent, &omitted, &rejected, &e.Model, &e.Error, &e.CreatedBy, &e.CreatedAt, &e.AppliedBy, &e.AppliedAt)
	_ = json.Unmarshal(files, &e.Files)
	_ = json.Unmarshal(sent, &e.Sent)
	_ = json.Unmarshal(omitted, &e.Omitted)
	_ = json.Unmarshal(rejected, &e.Rejected)
	if e.Files == nil {
		e.Files = []ProposedFile{}
	}
	if e.Sent == nil {
		e.Sent = []string{}
	}
	if e.Omitted == nil {
		e.Omitted = []string{}
	}
	if e.Rejected == nil {
		e.Rejected = []Rejected{}
	}
	return e, err
}

var modelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.\-]{0,80}$`)

func (m *Module) aiSettings(ctx context.Context) (AISettings, string, error) {
	var a AISettings
	var sealed string
	err := m.DB.QueryRow(ctx, `SELECT ai_enabled,ai_model,ai_base_url,ai_key FROM website_settings WHERE id=1`).Scan(&a.Enabled, &a.Model, &a.BaseURL, &sealed)
	a.HasKey = sealed != ""
	return a, sealed, err
}

func (m *Module) settings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	a, _, err := m.aiSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	platform.JSON(w, 200, a)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in AISettings
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Model, in.BaseURL = strings.TrimSpace(in.Model), strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	if in.Model == "" {
		in.Model = "claude-opus-5-5"
	}
	if in.BaseURL == "" {
		in.BaseURL = "https://api.anthropic.com"
	}
	if !modelPattern.MatchString(in.Model) || len(in.BaseURL) > 2048 || strings.ContainsAny(in.BaseURL, " \r\n") ||
		!(strings.HasPrefix(in.BaseURL, "https://") || strings.HasPrefix(in.BaseURL, "http://")) {
		platform.Error(w, 400, "Content extraction needs an http(s) API address and a model name such as claude-opus-5-5")
		return
	}
	sealed := ""
	if in.APIKey = strings.TrimSpace(in.APIKey); in.APIKey != "" {
		if m.Vault == nil {
			platform.Error(w, 500, "Secrets are not available")
			return
		}
		sealed = m.Vault.Seal(in.APIKey)
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE website_settings SET ai_enabled=$1,ai_model=$2,ai_base_url=$3,
 ai_key=CASE WHEN $4<>'' THEN $4 WHEN $5 THEN '' ELSE ai_key END WHERE id=1`, in.Enabled, in.Model, in.BaseURL, sealed, in.ClearKey); err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	platform.Audit(m.DB, r, "website.settings.save", "ai", "ok")
	a, _, err := m.aiSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	platform.JSON(w, 200, a)
}

// Limits on what one extraction sends and keeps.
const (
	maxSentFiles   = 120
	maxSentBytes   = 700 << 10
	maxSentFile    = 100 << 10
	extractTimeout = 20 * time.Minute
	extractOutput  = 64000
)

var sourceExtensions = map[string]bool{".tsx": true, ".jsx": true, ".ts": true, ".js": true, ".mjs": true, ".vue": true, ".svelte": true,
	".astro": true, ".html": true, ".md": true, ".mdx": true, ".json": true}

// readOnlySources are sent for context but never changed by a proposal.
var readOnlySources = map[string]bool{"package.json": true}

var skippedDirs = []string{"node_modules/", "dist/", "build/", "out/", "coverage/", ".next/", ".nuxt/", ".svelte-kit/", ".astro/", "vendor/"}

// sources picks the files an extraction reads, most useful first: the
// content directory, then the site's pages and components, then generic
// UI building blocks. Files past the limits are listed as omitted.
func sources(s Site, sizes map[string]int64) (sent, omitted []string) {
	type candidate struct {
		path string
		rank int
	}
	list := []candidate{}
	for p, size := range sizes {
		base := path.Base(p)
		ext := strings.ToLower(path.Ext(p))
		if !sourceExtensions[ext] || strings.HasSuffix(p, ".d.ts") || inAssets(s, p) || !codePath(p) || strings.HasPrefix(base, ".") ||
			strings.Contains(base, "lock") || strings.HasPrefix(p, ".") {
			continue
		}
		skip := false
		for _, d := range skippedDirs {
			if strings.HasPrefix(p, d) || strings.Contains(p, "/"+d) {
				skip = true
			}
		}
		if skip {
			continue
		}
		if size > maxSentFile {
			omitted = append(omitted, p)
			continue
		}
		rank := 2
		switch {
		case inContent(s, p) || readOnlySources[p]:
			rank = 0
		case strings.Contains(p, "/ui/") || strings.HasSuffix(p, ".test.ts") || strings.HasSuffix(p, ".test.tsx") || ext == ".json" && !strings.Contains(p, "/"):
			rank = 3
		case strings.Contains(p, "/pages/") || strings.Contains(p, "/routes/") || strings.Contains(p, "/app/") || !strings.Contains(p, "/"):
			rank = 1
		}
		list = append(list, candidate{p, rank})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].rank != list[j].rank {
			return list[i].rank < list[j].rank
		}
		return list[i].path < list[j].path
	})
	total := int64(0)
	for _, c := range list {
		if len(sent) >= maxSentFiles || total+sizes[c.path] > maxSentBytes {
			omitted = append(omitted, c.path)
			continue
		}
		sent = append(sent, c.path)
		total += sizes[c.path]
	}
	sort.Strings(sent)
	sort.Strings(omitted)
	return sent, omitted
}

const extractionSystem = `You restructure an existing website's source so that people who do not write code can edit its content in forms.
The site's text, prices, links, lists (plans, features, team members, FAQs) and image references are hardcoded in its components.
Move that content into JSON files and change the components to read it, so the rendered site stays exactly the same.

Rules:
- The visible result must not change: same text, same order, same prices, same links, same images. Do not fix typos, wording, or values.
- When the site shows different values for what looks like the same thing (for example a card's "from" price that disagrees with the plans it summarises), keep what each place shows today. Store the displayed value in a field whose name ends in "Override" next to the record it belongs to, and name the discrepancy in the summary so a person can decide.
- Put content files in the content directory given below, grouped by page or topic, formatted with 2-space indentation. Give records in lists a stable, readable "id".
- Import the JSON with the framework's existing JSON support. Do not add dependencies or change package.json, build configuration, CI or Dockerfiles.
- Keep existing content files and their structure; add to them rather than replacing them.
- Leave code that has no content in it alone. Do not reformat, rename, or restructure anything beyond what moving the content needs.
- Only change files you were given, and only create new files inside the content directory.
- Do not invent content and do not leave placeholders.
- Return the complete new text of every file you change or create, and nothing for files that stay the same.`

var extractionFormat = map[string]any{
	"type": "json_schema",
	"schema": map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"summary", "files"},
		"properties": map[string]any{
			"summary": map[string]any{"type": "string", "description": "What moved where, and every discrepancy kept as an override, in a few short paragraphs."},
			"files": map[string]any{"type": "array", "items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"path", "content", "reason"},
				"properties": map[string]any{
					"path":    map[string]any{"type": "string", "description": "Repository path"},
					"content": map[string]any{"type": "string", "description": "The file's complete new text"},
					"reason":  map[string]any{"type": "string", "description": "One sentence on what changed in this file"},
				},
			}},
		},
	},
}

// fallbackModels accept server-side refusal fallbacks.
var fallbackModels = map[string]bool{"claude-opus-5-5": true, "claude-opus-5": true, "claude-fable-5-1": true, "claude-sonnet-5-5": true}

func (m *Module) startExtraction(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleAdmin)
	if !ok {
		return
	}
	a, sealed, err := m.aiSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	if !a.Enabled || sealed == "" {
		platform.Error(w, 400, "Content extraction is off. An administrator turns it on and adds a Claude API key under Sites")
		return
	}
	var running bool
	_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM website_extractions WHERE site_id=$1 AND state='running')`, s.ID).Scan(&running)
	if running {
		platform.Error(w, 409, "A proposal is already being written for this site")
		return
	}
	id, u := platform.ID(), platform.CurrentUser(r)
	if _, err = m.DB.Exec(r.Context(), `INSERT INTO website_extractions(id,site_id,state,model,created_by) VALUES($1,$2,'running',$3,$4)`, id, s.ID, a.Model, u.Username); err != nil {
		platform.Error(w, 500, "Could not start the proposal")
		return
	}
	m.running.Add(1)
	go func() {
		defer m.running.Done()
		ctx, cancel := context.WithTimeout(context.Background(), extractTimeout)
		defer cancel()
		if err := m.runExtraction(ctx, s, id, a, sealed); err != nil {
			_, _ = m.DB.Exec(context.Background(), `UPDATE website_extractions SET state='failed',error=$2 WHERE id=$1`, id, err.Error())
		}
	}()
	platform.Audit(m.DB, r, "website.extraction.start", s.Name, "started")
	platform.JSON(w, 202, map[string]string{"extraction": id})
}

// runExtraction sends the site's source to Claude and keeps the files it
// proposes that stay within what a proposal may change.
func (m *Module) runExtraction(ctx context.Context, s Site, id string, a AISettings, sealed string) error {
	if m.Vault == nil {
		return errors.New("Secrets are not available")
	}
	key, err := m.Vault.Open(sealed)
	if err != nil {
		return errors.New("Could not decrypt the API key")
	}
	t, release, err := m.tree(ctx, s, "")
	if err != nil {
		return fmt.Errorf("Could not read the site's repository: %w", err)
	}
	defer release()
	sizes, err := t.Sizes("")
	if err != nil {
		return fmt.Errorf("Could not list the repository: %w", err)
	}
	sent, omitted := sources(s, sizes)
	if len(sent) == 0 {
		return errors.New("The repository has no source files to read")
	}
	texts := map[string]string{}
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "Site: %s\nContent directory: %s/\nImage directories: %s\n\nAll files in the repository:\n", s.Name, s.ContentDir, strings.Join(s.AssetDirs, ", "))
	all := make([]string, 0, len(sizes))
	for p := range sizes {
		all = append(all, p)
	}
	sort.Strings(all)
	for _, p := range all {
		prompt.WriteString(p + "\n")
	}
	if len(omitted) > 0 {
		prompt.WriteString("\nThese files were left out to keep the request small; do not change them:\n" + strings.Join(omitted, "\n") + "\n")
	}
	prompt.WriteString("\nThe files you may read and change:\n")
	kept := sent[:0]
	for _, p := range sent {
		b, err := t.ReadBytes(p, maxSentFile)
		if err != nil || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			continue
		}
		texts[p] = string(b)
		kept = append(kept, p)
		note := ""
		if readOnlySources[p] {
			note = ` read-only="true"`
		}
		fmt.Fprintf(&prompt, "\n<file path=%q%s>\n%s\n</file>\n", p, note, b)
	}
	sent = kept
	raw, _ := json.Marshal(sent)
	rawOmitted, _ := json.Marshal(omitted)
	_, _ = m.DB.Exec(ctx, `UPDATE website_extractions SET commit=$2,sent=$3,omitted=$4 WHERE id=$1`, id, t.Commit(), raw, rawOmitted)

	text, err := m.claude(ctx, a, key, prompt.String())
	if err != nil {
		return err
	}
	var out struct {
		Summary string `json:"summary"`
		Files   []struct{ Path, Content, Reason string }
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return errors.New("The Claude API's answer was not the expected JSON")
	}
	files, rejected := []ProposedFile{}, []Rejected{}
	seen := map[string]bool{}
	for _, f := range out.Files {
		p := strings.TrimPrefix(path.Clean(strings.TrimPrefix(f.Path, "/")), "./")
		old, known := texts[p]
		_, exists := sizes[p]
		reason := ""
		switch {
		case !codePath(p) || seen[p]:
			reason = "Not a usable repository path, or proposed twice"
		case readOnlySources[p]:
			reason = "Proposals do not change package.json"
		case inAssets(s, p):
			reason = "Images are managed in Assets"
		case !known && !inContent(s, p):
			reason = "New files are only created in the content directory, and existing files only changed when they were sent"
		case !known && exists:
			reason = "This file was not sent, so it is not changed"
		case len(f.Content) > maxCodeFile || strings.ContainsRune(f.Content, 0):
			reason = "Larger than 1 MiB"
		case strings.EqualFold(path.Ext(p), ".json") && !json.Valid([]byte(f.Content)):
			reason = "Not valid JSON"
		case known && old == f.Content:
			continue
		}
		seen[p] = true
		if reason != "" {
			rejected = append(rejected, Rejected{Path: p, Reason: reason})
			continue
		}
		files = append(files, ProposedFile{Path: p, Content: f.Content, Reason: f.Reason, New: !known})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	rawFiles, _ := json.Marshal(files)
	rawRejected, _ := json.Marshal(rejected)
	_, err = m.DB.Exec(ctx, `UPDATE website_extractions SET state='ready',summary=$2,files=$3,rejected=$4,error='' WHERE id=$1`, id, out.Summary, rawFiles, rawRejected)
	return err
}

// claude streams one message from the Claude API and returns its text,
// which structured output constrains to the proposal's JSON.
func (m *Module) claude(ctx context.Context, a AISettings, key, prompt string) (string, error) {
	req := map[string]any{
		"model": a.Model, "max_tokens": extractOutput, "stream": true, "system": extractionSystem,
		"messages":      []map[string]string{{"role": "user", "content": prompt}},
		"output_config": map[string]any{"format": extractionFormat, "effort": "high"},
	}
	beta := ""
	if fallbackModels[a.Model] {
		req["fallbacks"], beta = "default", "server-side-fallback-2026-07-01"
	}
	body, _ := json.Marshal(req)
	hr, err := http.NewRequestWithContext(ctx, "POST", a.BaseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("x-api-key", key)
	hr.Header.Set("anthropic-version", "2023-06-01")
	if beta != "" {
		hr.Header.Set("anthropic-beta", beta)
	}
	client := m.AIClient
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(hr)
	if err != nil {
		return "", fmt.Errorf("Could not reach the Claude API: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		var reply struct{ Error *struct{ Message string } }
		_ = json.Unmarshal(raw, &reply)
		message := fmt.Sprintf("HTTP %d", res.StatusCode)
		if reply.Error != nil && reply.Error.Message != "" {
			message = reply.Error.Message
		}
		return "", errors.New("The Claude API refused the request: " + message)
	}
	return readStream(res.Body)
}

// readStream collects the text of a streamed message from its events.
func readStream(r io.Reader) (string, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	var text strings.Builder
	stop := ""
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var ev struct {
			Type  string
			Index int
			Delta struct {
				Type       string
				Text       string
				StopReason string `json:"stop_reason"`
			}
			ContentBlock struct{ Type string } `json:"content_block"`
			Error        *struct{ Message string }
		}
		if json.Unmarshal([]byte(strings.TrimSpace(line[5:])), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "content_block_delta":
			if ev.Delta.Type == "text_delta" {
				text.WriteString(ev.Delta.Text)
			}
		case "message_delta":
			if ev.Delta.StopReason != "" {
				stop = ev.Delta.StopReason
			}
		case "error":
			message := "the stream failed"
			if ev.Error != nil && ev.Error.Message != "" {
				message = ev.Error.Message
			}
			return "", errors.New("The Claude API stopped: " + message)
		}
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("The Claude API's answer was cut off: %w", err)
	}
	switch stop {
	case "end_turn":
	case "max_tokens":
		return "", errors.New("The proposal was longer than one answer allows. Move part of the site's content into content files by hand first, then propose again")
	case "refusal":
		return "", errors.New("The Claude API declined to write this proposal")
	case "":
		return "", errors.New("The Claude API's answer was cut off")
	default:
		return "", errors.New("The Claude API stopped early (" + stop + ")")
	}
	return text.String(), nil
}

func (m *Module) extractions(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleAdmin)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+extractionColumns+` FROM website_extractions WHERE site_id=$1 ORDER BY created_at DESC LIMIT 20`, s.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load proposals")
		return
	}
	defer rows.Close()
	out := []Extraction{}
	for rows.Next() {
		e, err := scanExtraction(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load proposals")
			return
		}
		out = append(out, e)
	}
	platform.JSON(w, 200, out)
}

// applyExtraction adds a proposal's files to the draft as code changes.
// The draft must start at the commit the proposal read, so the proposal
// replaces exactly the text Claude saw.
func (m *Module) applyExtraction(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleAdmin)
	if !ok {
		return
	}
	e, err := scanExtraction(m.DB.QueryRow(r.Context(), `SELECT `+extractionColumns+` FROM website_extractions WHERE id::text=$1 AND site_id=$2`, r.PathValue("extraction"), s.ID))
	if err != nil {
		platform.Error(w, 404, "Proposal not found")
		return
	}
	if e.State != "ready" {
		platform.Error(w, 409, "Only finished proposals that have not been added can be added to the draft")
		return
	}
	if len(e.Files) == 0 {
		platform.Error(w, 400, "This proposal changes no files")
		return
	}
	u := platform.CurrentUser(r)
	if err := m.ensureDraft(r.Context(), s, u.ID); err != nil {
		platform.Error(w, 502, "Could not read the site's content: "+err.Error())
		return
	}
	d, err := m.loadDraft(r.Context(), s)
	if err != nil {
		platform.Error(w, 500, "Could not load the draft")
		return
	}
	if d.ReviewState == "publishing" {
		platform.Error(w, 409, "These changes are being published; add the proposal once publishing finishes")
		return
	}
	if d.BaseCommit != e.Commit {
		platform.Error(w, 409, "The draft starts from a different commit than the proposal read. Publish or discard the draft, or propose again")
		return
	}
	for _, f := range e.Files {
		if inContent(s, f.Path) {
			rel := strings.TrimPrefix(f.Path, s.ContentDir+"/")
			for _, op := range d.Operations {
				if op.Path == rel {
					platform.Error(w, 409, "The draft changes "+f.Path+" in Content; discard those changes before adding the proposal")
					return
				}
			}
		}
	}
	t, release, err := m.tree(r.Context(), s, d.BaseCommit)
	if err != nil {
		platform.Error(w, 502, "Could not read the site's repository")
		return
	}
	bases := map[string]string{}
	for _, f := range e.Files {
		if old, err := t.ReadBytes(f.Path, maxCodeFile); err == nil {
			sum := sha256.Sum256(old)
			bases[f.Path] = hex.EncodeToString(sum[:])
		}
	}
	release()
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not add the proposal")
		return
	}
	defer tx.Rollback(r.Context())
	tag, err := tx.Exec(r.Context(), `UPDATE website_extractions SET state='applied',applied_by=$2,applied_at=now() WHERE id=$1 AND state='ready'`, e.ID, u.Username)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "This proposal was already added")
		return
	}
	for _, f := range e.Files {
		sum := sha256.Sum256([]byte(f.Content))
		if _, err = tx.Exec(r.Context(), `INSERT INTO website_draft_assets(site_id,path,data,sha256,base_sha256,size,kind) VALUES($1,$2,$3,$4,$5,$6,'code')
 ON CONFLICT(site_id,path) DO UPDATE SET data=EXCLUDED.data,sha256=EXCLUDED.sha256,size=EXCLUDED.size,kind='code'`, s.ID, f.Path, []byte(f.Content), hex.EncodeToString(sum[:]), bases[f.Path], len(f.Content)); err != nil {
			platform.Error(w, 500, "Could not add the proposal")
			return
		}
	}
	tag, err = tx.Exec(r.Context(), `UPDATE website_drafts SET version=version+1,updated_by=$2,updated_at=now(),review_state='editing',requested_by=NULL,approved_by=NULL,review_note=''
 WHERE site_id=$1 AND version=$3 AND review_state<>'publishing'`, s.ID, u.ID, d.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone else changed the draft; try again")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not add the proposal")
		return
	}
	platform.Audit(m.DB, r, "website.extraction.apply", s.Name, "ok")
	m.respondDraft(w, r, s)
}
