// Command release plans and publishes WeManageIt releases in CI.
//
//	release plan [-out DIR] [-images LIST]
//	    Reads the Git history, decides the next version and writes
//	    release.env, RELEASE_NOTES.md and CHANGELOG.md to DIR.
//	release publish [-dir DIR]
//	    Creates the GitLab release and its v<version> tag from DIR, and
//	    commits DIR/CHANGELOG.md to the default branch as CHANGELOG.md.
//
// A commit that adds a file to changelog/ is listed by that file's lines
// instead of its subject. A file named after a commit, such as 0e2082d9.md,
// does the same for a commit that is already merged.
//
// RELEASE_BUMP (patch, minor or major) overrides the decided bump. See
// internal/release for how the bump is decided.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/release"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: release plan|publish [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "plan":
		err = plan(os.Args[2:])
	case "publish":
		err = publish(os.Args[2:], http.DefaultClient)
	default:
		err = errors.New("unknown command " + os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func git(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

// notesDir holds the changelog files, next to CHANGELOG.md.
const notesDir = "changelog"

var commitName = regexp.MustCompile(`^[0-9a-f]{8,40}$`)

// changelogNotes reads notesDir and returns each file's lines by the commit
// they describe: the one the file is named after, or else the one that added
// it. A file that cannot be read is reported and left out, because a mistake
// in it must not stop a release; TestChangelogFiles finds it earlier.
func changelogNotes() (map[string][]release.Note, error) {
	files, err := filepath.Glob(filepath.Join(notesDir, "*.md"))
	if err != nil || len(files) == 0 {
		return nil, err
	}
	out, err := git("log", "--no-merges", "--no-renames", "--diff-filter=A", "--format=%x1e%H", "--name-only", "--", notesDir)
	if err != nil {
		return nil, err
	}
	// Newest first, so the first commit that added a file is the one kept.
	added := map[string]string{}
	for _, record := range strings.Split(out, "\x1e") {
		lines := strings.Fields(record)
		for i := 1; i < len(lines); i++ {
			added[lines[i]] = lines[0]
		}
	}
	notes := map[string][]release.Note{}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".md")
		sha := added[filepath.ToSlash(file)]
		if commitName.MatchString(name) {
			full, err := git("rev-parse", "--verify", "--quiet", name+"^{commit}")
			if err != nil {
				fmt.Printf("%s was left out: there is no commit %s here.\n", file, name)
				continue
			}
			sha = strings.TrimSpace(full)
		}
		if sha == "" {
			fmt.Printf("%s was left out: it is not committed.\n", file)
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		lines, err := release.ParseNotes(string(raw))
		if err != nil {
			fmt.Printf("%s was left out: %v.\n", file, err)
			continue
		}
		notes[sha] = append(notes[sha], lines...)
	}
	return notes, nil
}

// commits lists the non-merge commits in a range, newest first.
func commits(rangeSpec string, notes map[string][]release.Note) ([]release.Commit, error) {
	out, err := git("log", "--no-merges", "--format=%x1e%H%x1f%s%x1f%b%x1f", "--name-only", rangeSpec)
	if err != nil {
		return nil, err
	}
	list := []release.Commit{}
	for _, record := range strings.Split(out, "\x1e") {
		parts := strings.SplitN(record, "\x1f", 4)
		if len(parts) < 4 {
			continue
		}
		c := release.Commit{SHA: strings.TrimSpace(parts[0]), Subject: parts[1], Body: parts[2]}
		c.Notes = notes[c.SHA]
		for _, f := range strings.Split(parts[3], "\n") {
			if f = strings.TrimSpace(f); f != "" {
				c.Files = append(c.Files, f)
			}
		}
		list = append(list, c)
	}
	return list, nil
}

func tagDate(tag string) string {
	out, err := git("log", "-1", "--format=%cs", tag)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func plan(args []string) error {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	dir := fs.String("out", "release", "Output directory")
	images := fs.String("images", os.Getenv("RELEASE_IMAGES"), "Comma-separated image names, for the notes")
	if err := fs.Parse(args); err != nil {
		return err
	}
	force := release.None
	if v := os.Getenv("RELEASE_BUMP"); v != "" {
		b, ok := release.ParseBump(v)
		if !ok {
			return errors.New("RELEASE_BUMP must be patch, minor or major")
		}
		force = b
	}
	merged, err := git("tag", "--merged", "HEAD", "--list", "v*")
	if err != nil {
		return err
	}
	tags := strings.Fields(merged)
	previous := release.Latest(tags)
	rangeSpec := "HEAD"
	if previous != nil {
		rangeSpec = "v" + previous.String() + "..HEAD"
	}
	notes, err := changelogNotes()
	if err != nil {
		return err
	}
	list, err := commits(rangeSpec, notes)
	if err != nil {
		return err
	}
	r := release.Plan(previous, list, force)
	if !r.Skip {
		// A pipeline for an older commit can run after a newer release.
		all, err := git("tag", "--list", "v"+r.Version.String())
		if err != nil {
			return err
		}
		if strings.TrimSpace(all) != "" {
			r.Skip, r.Reason = true, "v"+r.Version.String()+" already exists; a newer pipeline released it"
		}
	}
	commitURL := ""
	if p := os.Getenv("CI_PROJECT_URL"); p != "" {
		commitURL = p + "/-/commit/"
	}
	date := time.Now().UTC().Format("2006-01-02")
	names := []string{}
	for _, n := range strings.Split(*images, ",") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	if err = os.MkdirAll(*dir, 0o750); err != nil {
		return err
	}
	// The full changelog: this release, then every earlier one from its tags.
	var changelog strings.Builder
	changelog.WriteString("# Changelog\n\nVersions follow semantic versioning: major for breaking changes, minor for new features, patch for fixes. See internal/release for the rules.\n\n")
	if !r.Skip {
		changelog.WriteString(r.Section(date, commitURL))
	}
	versions := release.Sorted(tags)
	for i := len(versions) - 1; i >= 0; i-- {
		spec := "v" + versions[i].String()
		var prev *release.Version
		if i > 0 {
			prev = &versions[i-1]
			spec = "v" + prev.String() + ".." + spec
		}
		past, err := commits(spec, notes)
		if err != nil {
			return err
		}
		old := release.Plan(prev, past, release.None)
		old.Version = versions[i]
		changelog.WriteString(old.Section(tagDate("v"+versions[i].String()), commitURL))
	}
	env := map[string]string{
		"RELEASE": fmt.Sprint(!r.Skip), "RELEASE_REASON": r.Reason, "VERSION": r.Version.String(), "BUMP": r.Bump.String(),
		"VERSION_MAJOR": fmt.Sprint(r.Version.Major), "VERSION_MINOR": fmt.Sprintf("%d.%d", r.Version.Major, r.Version.Minor), "PREVIOUS_VERSION": "",
	}
	if previous != nil {
		env["PREVIOUS_VERSION"] = previous.String()
	}
	var lines []string
	for _, k := range []string{"RELEASE", "RELEASE_REASON", "VERSION", "PREVIOUS_VERSION", "BUMP", "VERSION_MAJOR", "VERSION_MINOR"} {
		// dotenv values cannot span lines.
		lines = append(lines, k+"="+strings.ReplaceAll(env[k], "\n", " "))
	}
	files := map[string]string{
		"release.env":      strings.Join(lines, "\n") + "\n",
		"CHANGELOG.md":     strings.TrimRight(changelog.String(), "\n") + "\n",
		"RELEASE_NOTES.md": r.Notes(date, commitURL, names),
	}
	for name, content := range files {
		if err = os.WriteFile(filepath.Join(*dir, name), []byte(content), 0o640); err != nil {
			return err
		}
	}
	if r.Skip {
		fmt.Printf("No release: %s.\n", r.Reason)
	} else {
		fmt.Printf("Next release: %s (%s).\n\n%s", r.Version, r.Bump, files["RELEASE_NOTES.md"])
	}
	return nil
}

// desktopLinks reads the desktop section scripts/release-desktop.sh wrote
// and returns WeManageIt Desktop's installers as release asset links, so
// they are listed under the release's Assets. The files stay in the
// project's package registry: a link downloads for whoever may read the
// project. Without the file (no installers were built) there are none.
func desktopLinks(file string) ([]map[string]string, error) {
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var section struct {
		Files map[string]struct{ Name, URL string }
	}
	if err = json.Unmarshal(raw, &section); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	keys := make([]string, 0, len(section.Files))
	for key := range section.Files {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var links []map[string]string
	for _, key := range keys {
		f := section.Files[key]
		u, err := url.Parse(f.URL)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || f.Name == "" || strings.ContainsAny(f.Name, "/\\") {
			return nil, fmt.Errorf("%s: the %s installer has no usable name and address", file, key)
		}
		links = append(links, map[string]string{"name": f.Name, "url": f.URL, "link_type": "package", "direct_asset_path": "/desktop/" + f.Name})
	}
	return links, nil
}

// publish creates the GitLab release and its tag at the pipeline's commit.
// It authenticates with RELEASE_TOKEN (a project access token with the api
// scope) when set, otherwise with the job token.
func publish(args []string, client *http.Client) error {
	fs := flag.NewFlagSet("publish", flag.ContinueOnError)
	dir := fs.String("dir", "release", "Directory written by plan")
	if err := fs.Parse(args); err != nil {
		return err
	}
	env, err := os.ReadFile(filepath.Join(*dir, "release.env"))
	if err != nil {
		return err
	}
	values := map[string]string{}
	for _, line := range strings.Split(string(env), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			values[k] = v
		}
	}
	if values["RELEASE"] != "true" {
		fmt.Println("Nothing to publish:", values["RELEASE_REASON"])
		return nil
	}
	notes, err := os.ReadFile(filepath.Join(*dir, "RELEASE_NOTES.md"))
	if err != nil {
		return err
	}
	api, project, ref := os.Getenv("CI_API_V4_URL"), os.Getenv("CI_PROJECT_ID"), os.Getenv("CI_COMMIT_SHA")
	if api == "" || project == "" || ref == "" {
		return errors.New("CI_API_V4_URL, CI_PROJECT_ID and CI_COMMIT_SHA are required")
	}
	version := values["VERSION"]
	release := map[string]any{"name": "WeManageIt " + version, "tag_name": "v" + version, "ref": ref, "description": string(notes),
		"tag_message": "WeManageIt " + version}
	links, err := desktopLinks(filepath.Join(*dir, "desktop.json"))
	if err != nil {
		return err
	}
	if len(links) > 0 {
		release["assets"] = map[string]any{"links": links}
	}
	body, _ := json.Marshal(release)
	req, err := http.NewRequest("POST", strings.TrimRight(api, "/")+"/projects/"+url.PathEscape(project)+"/releases", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token := os.Getenv("RELEASE_TOKEN"); token != "" {
		req.Header.Set("PRIVATE-TOKEN", token)
	} else {
		req.Header.Set("JOB-TOKEN", os.Getenv("CI_JOB_TOKEN"))
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	switch {
	case res.StatusCode == http.StatusCreated:
		fmt.Printf("Released WeManageIt %s (tag v%s).\n", version, version)
		updateChangelog(client, api, project, version, filepath.Join(*dir, "CHANGELOG.md"))
		return nil
	case res.StatusCode == http.StatusConflict:
		// A run that released but could not commit the changelog is retried.
		fmt.Printf("Release v%s already exists.\n", version)
		updateChangelog(client, api, project, version, filepath.Join(*dir, "CHANGELOG.md"))
		return nil
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return fmt.Errorf("GitLab refused to create the release (%d): %s. Set RELEASE_TOKEN to a project access token with the api scope and the Maintainer role", res.StatusCode, answer)
	}
	return fmt.Errorf("creating the release failed (%d): %s", res.StatusCode, answer)
}

// updateChangelog commits the full changelog plan wrote as CHANGELOG.md on
// the default branch, so the repository carries it and GitLab links it
// from the project page. The release already exists by now, so a failure
// here is reported and does not fail the job: publishing again retries it.
// The commit needs RELEASE_TOKEN, allowed to push to the default branch;
// the job token cannot commit. [skip ci] keeps it from starting a
// pipeline, and [skip release] keeps it out of the next changelog.
func updateChangelog(client *http.Client, api, project, version, file string) {
	branch := os.Getenv("CI_DEFAULT_BRANCH")
	token := os.Getenv("RELEASE_TOKEN")
	if branch == "" || token == "" {
		fmt.Println("CHANGELOG.md was not committed: that needs RELEASE_TOKEN and CI_DEFAULT_BRANCH. The file is among this job's artifacts.")
		return
	}
	if err := commitChangelog(client, api, project, token, branch, version, file); err != nil {
		fmt.Printf("CHANGELOG.md was not committed to %s: %v. The file is among this job's artifacts; allow RELEASE_TOKEN to push to %s.\n", branch, err, branch)
	}
}

func commitChangelog(client *http.Client, api, project, token, branch, version, file string) error {
	content, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	base := strings.TrimRight(api, "/") + "/projects/" + url.PathEscape(project) + "/repository/"
	call := func(method, address string, body []byte) (int, []byte, error) {
		req, err := http.NewRequest(method, address, bytes.NewReader(body))
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("PRIVATE-TOKEN", token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := client.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer res.Body.Close()
		answer, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
		return res.StatusCode, answer, err
	}
	// What the branch has now decides between creating and updating.
	status, current, err := call("GET", base+"files/CHANGELOG.md/raw?ref="+url.QueryEscape(branch), nil)
	if err != nil {
		return err
	}
	action := "update"
	switch {
	case status == http.StatusNotFound:
		action = "create"
	case status != http.StatusOK:
		return fmt.Errorf("reading the current file failed (%d)", status)
	case bytes.Equal(current, content):
		fmt.Printf("CHANGELOG.md on %s is already up to date.\n", branch)
		return nil
	}
	body, _ := json.Marshal(map[string]any{
		"branch":         branch,
		"commit_message": "Update the changelog for WeManageIt " + version + " [skip ci] [skip release]",
		"actions":        []map[string]string{{"action": action, "file_path": "CHANGELOG.md", "content": string(content)}},
	})
	status, answer, err := call("POST", base+"commits", body)
	if err != nil {
		return err
	}
	if status != http.StatusCreated {
		if len(answer) > 512 {
			answer = answer[:512]
		}
		return fmt.Errorf("GitLab answered %d: %s", status, answer)
	}
	fmt.Printf("Committed CHANGELOG.md for %s to %s.\n", version, branch)
	return nil
}
