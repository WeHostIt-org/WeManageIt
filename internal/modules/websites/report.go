package websites

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Report describes a site's repository at one commit: how it is built
// and released, its content, and what needs attention.
type Report struct {
	Commit      string    `json:"commit"`
	GeneratedAt time.Time `json:"generatedAt"`
	Framework   string    `json:"framework"`
	// Build is the build command, such as "vite build".
	Build          string    `json:"build"`
	PackageManager string    `json:"packageManager"`
	Dockerfile     bool      `json:"dockerfile"`
	BaseImages     []string  `json:"baseImages"`
	CI             string    `json:"ci"`
	CommitTags     bool      `json:"commitTags"`
	ContentFiles   int       `json:"contentFiles"`
	Schema         bool      `json:"schema"`
	Images         int       `json:"images"`
	Deployment     string    `json:"deployment"`
	Findings       []Finding `json:"findings"`
}

// Finding is something about the site worth acting on.
type Finding struct {
	// Severity is warn or info.
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	// File and Pointer locate a content value; Path a repository file.
	File    string `json:"file,omitempty"`
	Pointer string `json:"pointer,omitempty"`
	Path    string `json:"path,omitempty"`
}

const reportSchema = `CREATE TABLE website_reports(site_id uuid NOT NULL REFERENCES website_sites(id) ON DELETE CASCADE,commit text NOT NULL,
 report jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(site_id,commit));`

var (
	placeholder = regexp.MustCompile(`(?i)\b(placeholder|lorem ipsum|todo|tbd|coming soon)\b`)
	fromLine    = regexp.MustCompile(`(?im)^\s*FROM\s+(?:--\S+\s+)*(\S+)`)
	commitTag   = regexp.MustCompile(`CI_COMMIT_SHORT_SHA|CI_COMMIT_SHA|github\.sha|GITHUB_SHA|\$\{?COMMIT|git rev-parse`)
)

// frameworks are checked in order; the first dependency found names it.
var frameworks = [][2]string{{"next", "Next.js"}, {"nuxt", "Nuxt"}, {"astro", "Astro"}, {"gatsby", "Gatsby"}, {"@sveltejs/kit", "SvelteKit"}, {"@angular/core", "Angular"},
	{"@remix-run/react", "Remix"}, {"vite", "Vite"}, {"react-scripts", "Create React App"}, {"vue", "Vue"}, {"svelte", "Svelte"}, {"react", "React"}}

func (m *Module) buildReport(ctx context.Context, s Site) (Report, error) {
	t, release, err := m.tree(ctx, s, "")
	if err != nil {
		return Report{}, err
	}
	defer release()
	rep := Report{Commit: t.Commit(), GeneratedAt: time.Now().UTC(), BaseImages: []string{}, Findings: []Finding{}}
	sizes, err := t.Sizes("")
	if err != nil {
		return Report{}, err
	}
	has := func(p string) bool { _, ok := sizes[p]; return ok }
	read := func(p string) string {
		b, err := t.ReadBytes(p, 256<<10)
		if err != nil {
			return ""
		}
		return string(b)
	}
	warn := func(title, detail string, f Finding) {
		f.Severity, f.Title, f.Detail = "warn", title, detail
		rep.Findings = append(rep.Findings, f)
	}
	info := func(title, detail string, f Finding) {
		f.Severity, f.Title, f.Detail = "info", title, detail
		rep.Findings = append(rep.Findings, f)
	}

	// Framework and build.
	if raw := read("package.json"); raw != "" {
		var pkg struct {
			Scripts         map[string]string `json:"scripts"`
			Dependencies    map[string]string `json:"dependencies"`
			DevDependencies map[string]string `json:"devDependencies"`
			PeerDeps        map[string]string `json:"peerDependencies"`
		}
		if json.Unmarshal([]byte(raw), &pkg) == nil {
			deps := map[string]bool{}
			for _, list := range []map[string]string{pkg.Dependencies, pkg.DevDependencies, pkg.PeerDeps} {
				for k := range list {
					deps[k] = true
				}
			}
			for _, f := range frameworks {
				if deps[f[0]] {
					rep.Framework = f[1]
					break
				}
			}
			rep.Build = pkg.Scripts["build"]
		}
		switch {
		case has("pnpm-lock.yaml"):
			rep.PackageManager = "pnpm"
		case has("yarn.lock"):
			rep.PackageManager = "Yarn"
		case has("bun.lockb") || has("bun.lock"):
			rep.PackageManager = "Bun"
		default:
			rep.PackageManager = "npm"
		}
	} else if has("hugo.toml") || has("config.toml") && has("content") {
		rep.Framework = "Hugo"
	} else if has("_config.yml") {
		rep.Framework = "Jekyll"
	} else if has("index.html") {
		rep.Framework = "Static HTML"
	}
	if rep.Framework == "" {
		rep.Framework = "Not recognized"
	}

	// Image build and CI.
	if docker := read("Dockerfile"); docker != "" {
		rep.Dockerfile = true
		for _, match := range fromLine.FindAllStringSubmatch(docker, -1) {
			rep.BaseImages = append(rep.BaseImages, match[1])
		}
	} else {
		info("No Dockerfile", "WeManageIt deploys the image CI builds. Without a Dockerfile in the repository, check how the site's image is built.", Finding{})
	}
	ci := ""
	switch {
	case has(".gitlab-ci.yml"):
		rep.CI, ci = "GitLab CI", read(".gitlab-ci.yml")
	default:
		for p := range sizes {
			if strings.HasPrefix(p, ".github/workflows/") && (strings.HasSuffix(p, ".yml") || strings.HasSuffix(p, ".yaml")) {
				rep.CI = "GitHub Actions"
				ci += read(p) + "\n"
			}
		}
	}
	rep.CommitTags = commitTag.MatchString(ci)
	switch {
	case rep.CI == "":
		warn("No CI pipeline found", "Releases wait for an image tagged with each published commit. Add a pipeline that builds the image and tags it with the commit.", Finding{})
	case !rep.CommitTags:
		warn("Images are not tagged by commit", "The pipeline does not appear to tag images with the commit (such as $CI_COMMIT_SHORT_SHA). Releases need that tag to deploy exactly what was published; :latest cannot be redeployed reliably.", Finding{})
	}

	// Deployment target.
	switch {
	case s.EnvironmentID == "" || s.Container == "" || s.Image == "":
		rep.Deployment = "Not set"
		warn("Releases are not deployed", "Set the server, container and image in the site's connection so published changes go live.", Finding{})
	default:
		rep.Deployment = s.Container + " on " + s.Environment + " from " + s.Image + ":<commit>"
	}

	// Content and its consistency.
	files := map[string][]byte{}
	for p := range sizes {
		if strings.HasPrefix(p, s.ContentDir+"/") && strings.EqualFold(path.Ext(p), ".json") {
			if b, err := t.ReadBytes(p, maxContentBytes); err == nil {
				files[strings.TrimPrefix(p, s.ContentDir+"/")] = b
			}
		}
	}
	if _, ok := files[SchemaFile]; ok {
		rep.Schema = true
		delete(files, SchemaFile)
	}
	rep.ContentFiles = len(files)
	if rep.ContentFiles == 0 {
		warn("No content files", fmt.Sprintf("There are no JSON files in %s. Move the site's text, prices and image references into content files so editors can change them in forms.", s.ContentDir), Finding{Path: s.ContentDir})
	}
	images := map[string]bool{}
	for p := range sizes {
		if inAssets(s, p) {
			images[assetURL(s, p)] = true
			rep.Images++
		}
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		var v any
		if err := json.Unmarshal(files[name], &v); err != nil {
			warn("Content file is not valid JSON", err.Error(), Finding{File: name})
			continue
		}
		consistency(v, "", name, images, &rep)
	}
	return rep, nil
}

// consistency walks a content value for placeholders, overrides in use,
// duplicate record IDs and images that do not exist.
func consistency(v any, pointer, file string, images map[string]bool, rep *Report) {
	add := func(severity, title, detail, at string) {
		rep.Findings = append(rep.Findings, Finding{Severity: severity, Title: title, Detail: detail, File: file, Pointer: at})
	}
	switch x := v.(type) {
	case string:
		if placeholder.MatchString(x) {
			add("warn", "Placeholder text", fmt.Sprintf("%q looks like placeholder text visitors can see.", truncate(x, 80)), pointer)
		}
		key := strings.ToLower(pointer[strings.LastIndex(pointer, "/")+1:])
		if strings.HasPrefix(x, "/") && imageExtension.MatchString(x) && len(images) > 0 && !images[x] {
			add("warn", "Image not found", x+" is not in the site's asset directories.", pointer)
		}
		if x == "" && longKeys[key] {
			add("info", "Empty text", "This text is empty on the site.", pointer)
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			at := pointer + "/" + escapeToken(k)
			if strings.HasSuffix(strings.ToLower(k), "override") && x[k] != nil {
				add("info", "Override in use", fmt.Sprintf("%s is set to %v, replacing the value the site would otherwise show. Check that it still matches.", labelFor(k), x[k]), at)
			}
			consistency(x[k], at, file, images, rep)
		}
	case []any:
		ids := map[string]int{}
		for i, item := range x {
			if m, ok := item.(map[string]any); ok {
				if id, ok := m["id"].(string); ok {
					if first, dup := ids[id]; dup {
						add("warn", "Duplicate record", fmt.Sprintf("Records %d and %d both have the id %q.", first+1, i+1, id), pointer+"/"+itoa(i))
					} else {
						ids[id] = i
					}
				}
			}
			consistency(item, pointer+"/"+itoa(i), file, images, rep)
		}
	}
}

func truncate(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// report returns the report for the branch head, building and storing it
// when the head has none or refresh=1 is asked for.
func (m *Module) report(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	rp, c, err := m.source(r.Context(), s)
	if err != nil {
		platform.Error(w, 502, "Could not read the site's repository: "+err.Error())
		return
	}
	head, err := remoteHead(r.Context(), rp, c)
	if err != nil {
		platform.Error(w, 502, "Could not read the site's repository: "+err.Error())
		return
	}
	if r.URL.Query().Get("refresh") != "1" {
		var raw []byte
		if m.DB.QueryRow(r.Context(), `SELECT report FROM website_reports WHERE site_id=$1 AND commit=$2`, s.ID, head).Scan(&raw) == nil {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(raw)
			return
		}
	}
	rep, err := m.buildReport(r.Context(), s)
	if err != nil {
		platform.Error(w, 502, "Could not read the site's repository: "+err.Error())
		return
	}
	raw, _ := json.Marshal(rep)
	_, _ = m.DB.Exec(r.Context(), `INSERT INTO website_reports(site_id,commit,report) VALUES($1,$2,$3) ON CONFLICT(site_id,commit) DO UPDATE SET report=EXCLUDED.report,created_at=now()`, s.ID, rep.Commit, raw)
	platform.JSON(w, 200, rep)
}
