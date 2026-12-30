package registries

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
)

// Some registries scan the images they hold themselves (WMI-3558). zot, the
// Registry add-on, tells through its search endpoint; a registry without one
// has no scans to show. Only what the registry found is read: Core scans
// nothing here.

const searchPath = "/v2/_zot/ext/search"

// Scan is what a registry's own scanner found in one tag. State is scanned
// or waiting (not scanned yet).
type Scan struct {
	Tag      string    `json:"tag"`
	Digest   string    `json:"digest"`
	State    string    `json:"state"`
	Severity string    `json:"severity"` // critical, high, medium, low, unknown or none
	Critical int       `json:"critical"`
	High     int       `json:"high"`
	Medium   int       `json:"medium"`
	Low      int       `json:"low"`
	Unknown  int       `json:"unknown"`
	Total    int       `json:"total"`
	Pushed   time.Time `json:"pushed"`
	// Pulled is null when nobody pulled it.
	Pulled *time.Time `json:"pulled"`
}

// Scans are a repository's scans. Supported is false for a registry that
// tells of none.
type Scans struct {
	Supported bool   `json:"supported"`
	Scans     []Scan `json:"scans"`
}

// Finding is a vulnerability a registry's scanner found in an image.
type Finding struct {
	ID       string           `json:"id"`
	Title    string           `json:"title"`
	Severity string           `json:"severity"`
	URL      string           `json:"url"`
	Packages []FindingPackage `json:"packages"`
}

// FindingPackage is an affected package; Fixed is "" when no version fixes
// it yet.
type FindingPackage struct {
	Name      string `json:"name"`
	Installed string `json:"installed"`
	Fixed     string `json:"fixed"`
	Path      string `json:"path"`
}

// Findings are the first findings in an image, worst first.
type Findings struct {
	Image    string    `json:"image"`
	Total    int       `json:"total"`
	Findings []Finding `json:"findings"`
}

// maxFindings bounds the findings asked for of one image.
const maxFindings = 200

var tagName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

var errNoScans = errors.New("This registry does not scan its images")

// search asks a registry's search endpoint. Names in the query are checked
// by the caller, so they need no escaping.
func (m *Module) search(ctx context.Context, c *credential, query string, out any) error {
	res, err := m.session(c).get(ctx, searchPath+"?query="+url.QueryEscape(query), "")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusMethodNotAllowed || res.StatusCode == http.StatusBadRequest {
		return errNoScans
	}
	if res.StatusCode != http.StatusOK {
		return statusError(c, res)
	}
	var body struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&body) != nil || (len(body.Data) == 0 && len(body.Errors) == 0) {
		return errNoScans
	}
	if len(body.Errors) > 0 {
		text := []rune(body.Errors[0].Message)
		return fmt.Errorf("%s: %s", c.Address, string(text[:min(len(text), 200)]))
	}
	return json.Unmarshal(body.Data, out)
}

func severity(s string) string {
	switch s = strings.ToLower(s); s {
	case "critical", "high", "medium", "low", "none":
		return s
	}
	return "unknown"
}

func (m *Module) readScans(ctx context.Context, c *credential, repo string) (Scans, error) {
	var data struct {
		ImageList struct {
			Results []struct {
				Tag, Digest                      string
				PushTimestamp, LastPullTimestamp time.Time
				Vulnerabilities                  *struct {
					MaxSeverity                                                          string
					Count, CriticalCount, HighCount, MediumCount, LowCount, UnknownCount int
				}
			}
		}
	}
	out := Scans{Scans: []Scan{}}
	err := m.search(ctx, c, `{ImageList(repo:"`+repo+`"){Results{Tag Digest PushTimestamp LastPullTimestamp Vulnerabilities{MaxSeverity Count CriticalCount HighCount MediumCount LowCount UnknownCount}}}}`, &data)
	if errors.Is(err, errNoScans) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Supported = true
	for _, r := range data.ImageList.Results {
		if !tagName.MatchString(r.Tag) || len(out.Scans) >= maxNames {
			continue
		}
		s := Scan{Tag: r.Tag, Digest: r.Digest, State: "waiting", Severity: "unknown", Pushed: r.PushTimestamp}
		if r.LastPullTimestamp.Unix() > 0 {
			at := r.LastPullTimestamp
			s.Pulled = &at
		}
		// zot leaves the severity empty until it scanned the image, and says
		// NONE for one without findings.
		if v := r.Vulnerabilities; v != nil && v.MaxSeverity != "" {
			s.State, s.Severity = "scanned", severity(v.MaxSeverity)
			s.Critical, s.High, s.Medium, s.Low, s.Unknown, s.Total = v.CriticalCount, v.HighCount, v.MediumCount, v.LowCount, v.UnknownCount, v.Count
		}
		out.Scans = append(out.Scans, s)
	}
	return out, nil
}

func (m *Module) readFindings(ctx context.Context, c *credential, repo, tag string) (Findings, error) {
	var data struct {
		CVEListForImage struct {
			Page    struct{ TotalCount int }
			CVEList []struct {
				Id, Title, Severity, Reference string
				PackageList                    []struct{ Name, PackagePath, InstalledVersion, FixedVersion string }
			}
		}
	}
	out := Findings{Image: c.Address + "/" + repo + ":" + tag, Findings: []Finding{}}
	err := m.search(ctx, c, `{CVEListForImage(image:"`+repo+`:`+tag+`",requestedPage:{limit:`+strconv.Itoa(maxFindings)+`,offset:0,sortBy:SEVERITY}){Page{TotalCount} CVEList{Id Title Severity Reference PackageList{Name PackagePath InstalledVersion FixedVersion}}}}`, &data)
	if err != nil {
		return out, err
	}
	out.Total = data.CVEListForImage.Page.TotalCount
	unknown := func(s string) string {
		if s == "Not Specified" {
			return ""
		}
		return s
	}
	for _, v := range data.CVEListForImage.CVEList {
		f := Finding{ID: v.Id, Title: v.Title, Severity: severity(v.Severity), Packages: []FindingPackage{}}
		if u, err := url.Parse(v.Reference); err == nil && u.Scheme == "https" {
			f.URL = v.Reference
		}
		for _, p := range v.PackageList {
			f.Packages = append(f.Packages, FindingPackage{p.Name, p.InstalledVersion, unknown(p.FixedVersion), unknown(p.PackagePath)})
		}
		out.Findings = append(out.Findings, f)
	}
	return out, nil
}

// repository reads the repository a request names, answering an error itself.
func repository(w http.ResponseWriter, r *http.Request) (string, bool) {
	repo := strings.Trim(strings.ToLower(r.URL.Query().Get("repository")), "/")
	if len(repo) > 255 || !repositoryName.MatchString(repo) {
		platform.Error(w, 400, "Enter a repository name such as team/app")
		return "", false
	}
	return repo, true
}

func (m *Module) scans(w http.ResponseWriter, r *http.Request) {
	c := m.load(w, r)
	if c == nil {
		return
	}
	repo, ok := repository(w, r)
	if !ok {
		return
	}
	out := Scans{Scans: []Scan{}}
	// The hosted registries have no such endpoint, so they are not asked.
	if c.Provider == "custom" {
		err := m.remember(r.Context(), perfcache.Registry, c, []string{"scans", repo}, &out, func(ctx context.Context) (any, error) { return m.readScans(ctx, c, repo) })
		if err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) findings(w http.ResponseWriter, r *http.Request) {
	c := m.load(w, r)
	if c == nil {
		return
	}
	repo, ok := repository(w, r)
	if !ok {
		return
	}
	tag := r.URL.Query().Get("tag")
	if !tagName.MatchString(tag) {
		platform.Error(w, 400, "Name a tag of the repository")
		return
	}
	if c.Provider != "custom" {
		platform.Error(w, 404, errNoScans.Error())
		return
	}
	out, err := m.readFindings(r.Context(), c, repo, tag)
	if errors.Is(err, errNoScans) {
		platform.Error(w, 404, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

// SaveAddon saves a Registry add-on's installation, or its changed address
// and password, for every environment. A registry someone saved themselves
// for the same address stays as it is, and nothing is added beside it.
func (m *Module) SaveAddon(ctx context.Context, deployment, name, address, username, password string) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.registries'))`); err != nil {
		return err
	}
	secret := m.Vault.Seal(password)
	tag, err := tx.Exec(ctx, `UPDATE registries SET address=$2,username=$3,secret=$4,secret_file='',version=version+1,updated_at=now() WHERE addon=$1`, deployment, address, username, secret)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if _, err = tx.Exec(ctx, `INSERT INTO registries(id,name,provider,address,username,secret,updated_by,addon)
 SELECT $1::uuid,CASE WHEN EXISTS(SELECT 1 FROM registries WHERE name=$2) THEN $2::text || ' (' || left($6::text,8) || ')' ELSE $2::text END,'custom',$3::text,$4,$5,'WeManageIt',$6::text
 WHERE NOT EXISTS(SELECT 1 FROM registries WHERE address=$3)`, platform.ID(), name, address, username, secret, deployment); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// RemoveAddon forgets the registry saved for an installation that is gone.
func (m *Module) RemoveAddon(ctx context.Context, deployment string) {
	if deployment == "" {
		return
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM registries WHERE addon=$1`, deployment); err != nil {
		slog.ErrorContext(ctx, "Could not remove the registry of an uninstalled add-on", "error", err)
	}
}
