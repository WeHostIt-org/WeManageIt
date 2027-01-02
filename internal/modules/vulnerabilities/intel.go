package vulnerabilities

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Intel describes the threat intelligence feeds priorities use.
type Intel struct {
	KEVVersion  string     `json:"kevVersion"`
	KEVReleased *time.Time `json:"kevReleased"`
	KEVFetched  *time.Time `json:"kevFetched"`
	KEVCount    int        `json:"kevCount"`
	EPSSModel   string     `json:"epssModel"`
	EPSSDate    *time.Time `json:"epssDate"`
	EPSSFetched *time.Time `json:"epssFetched"`
	EPSSCount   int        `json:"epssCount"`
	Origin      string     `json:"origin"`
	Error       string     `json:"error,omitempty"`
}

func (m *Module) intel(ctx context.Context) (Intel, error) {
	var i Intel
	err := m.DB.QueryRow(ctx, `SELECT kev_version,kev_released,kev_fetched,epss_model,epss_date,epss_fetched,intel_origin,intel_error,
 (SELECT count(*) FROM vuln_intel WHERE kev),(SELECT count(*) FROM vuln_intel WHERE epss IS NOT NULL) FROM vuln_settings`).
		Scan(&i.KEVVersion, &i.KEVReleased, &i.KEVFetched, &i.EPSSModel, &i.EPSSDate, &i.EPSSFetched, &i.Origin, &i.Error, &i.KEVCount, &i.EPSSCount)
	return i, err
}

type kevEntry struct {
	CVE        string `json:"cveID"`
	Name       string `json:"vulnerabilityName"`
	Added      string `json:"dateAdded"`
	Due        string `json:"dueDate"`
	Ransomware string `json:"knownRansomwareCampaignUse"`
}

var cveID = regexp.MustCompile(`^CVE-\d{4}-\d{4,}$`)

func day(s string) *time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return nil
	}
	return &t
}

// loadKEV replaces the known exploited vulnerabilities with a CISA catalog.
func (m *Module) loadKEV(ctx context.Context, b []byte) (string, error) {
	var catalog struct {
		Version         string     `json:"catalogVersion"`
		Released        *time.Time `json:"dateReleased"`
		Vulnerabilities []kevEntry `json:"vulnerabilities"`
	}
	if json.Unmarshal(b, &catalog) != nil || catalog.Version == "" {
		return "", errors.New("This is not CISA's Known Exploited Vulnerabilities catalog (JSON)")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `CREATE TEMP TABLE kev_load(cve text,added date,due date,ransomware text,name text) ON COMMIT DROP`); err != nil {
		return "", err
	}
	rows := [][]any{}
	for _, v := range catalog.Vulnerabilities {
		if cveID.MatchString(v.CVE) {
			rows = append(rows, []any{v.CVE, day(v.Added), day(v.Due), v.Ransomware, strings.TrimSpace(v.Name)})
		}
	}
	if _, err = tx.CopyFrom(ctx, pgx.Identifier{"kev_load"}, []string{"cve", "added", "due", "ransomware", "name"}, pgx.CopyFromRows(rows)); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `UPDATE vuln_intel SET kev=false,kev_added=NULL,kev_due=NULL,kev_ransomware='',kev_name='' WHERE kev`); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO vuln_intel(cve,kev,kev_added,kev_due,kev_ransomware,kev_name) SELECT DISTINCT ON (cve) cve,true,added,due,COALESCE(ransomware,''),COALESCE(name,'') FROM kev_load
 ON CONFLICT(cve) DO UPDATE SET kev=true,kev_added=EXCLUDED.kev_added,kev_due=EXCLUDED.kev_due,kev_ransomware=EXCLUDED.kev_ransomware,kev_name=EXCLUDED.kev_name`); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `UPDATE vuln_settings SET kev_version=$1,kev_released=$2,kev_fetched=now()`, catalog.Version, catalog.Released); err != nil {
		return "", err
	}
	return fmt.Sprintf("KEV catalog %s (%d vulnerabilities)", catalog.Version, len(rows)), tx.Commit(ctx)
}

var epssMeta = regexp.MustCompile(`model_version:([^,]+),score_date:(\S+)`)

// loadEPSS replaces exploit prediction scores with an EPSS CSV, gzip
// compressed or not.
func (m *Module) loadEPSS(ctx context.Context, b []byte) (string, error) {
	var r io.Reader = bytes.NewReader(b)
	if len(b) > 2 && b[0] == 0x1f && b[1] == 0x8b {
		gz, err := gzip.NewReader(r)
		if err != nil {
			return "", errors.New("The EPSS file is not valid gzip")
		}
		defer gz.Close()
		r = io.LimitReader(gz, 256<<20)
	}
	buffered := bufio.NewReader(r)
	first, err := buffered.ReadString('\n')
	if err != nil {
		return "", errors.New("This is not an EPSS scores file")
	}
	meta := epssMeta.FindStringSubmatch(first)
	if meta == nil {
		return "", errors.New("This is not an EPSS scores file: its first line names no model version and score date")
	}
	model := meta[1]
	date, err := time.Parse(time.RFC3339, strings.Replace(meta[2], "+0000", "Z", 1))
	if err != nil {
		return "", errors.New("The EPSS score date is unreadable")
	}
	reader := csv.NewReader(buffered)
	header, err := reader.Read()
	if err != nil || len(header) < 3 || header[0] != "cve" || header[1] != "epss" || header[2] != "percentile" {
		return "", errors.New("The EPSS file needs cve, epss and percentile columns")
	}
	rows := [][]any{}
	for {
		rec, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", errors.New("The EPSS file has an unreadable line")
		}
		score, err1 := strconv.ParseFloat(rec[1], 32)
		pct, err2 := strconv.ParseFloat(rec[2], 32)
		if err1 != nil || err2 != nil || !cveID.MatchString(rec[0]) {
			continue
		}
		rows = append(rows, []any{rec[0], float32(score), float32(pct)})
	}
	if len(rows) == 0 {
		return "", errors.New("The EPSS file has no scores")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `CREATE TEMP TABLE epss_load(cve text,epss real,percentile real) ON COMMIT DROP`); err != nil {
		return "", err
	}
	if _, err = tx.CopyFrom(ctx, pgx.Identifier{"epss_load"}, []string{"cve", "epss", "percentile"}, pgx.CopyFromRows(rows)); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `UPDATE vuln_intel SET epss=NULL,percentile=NULL WHERE epss IS NOT NULL`); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO vuln_intel(cve,epss,percentile) SELECT DISTINCT ON (cve) cve,epss,percentile FROM epss_load
 ON CONFLICT(cve) DO UPDATE SET epss=EXCLUDED.epss,percentile=EXCLUDED.percentile`); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `UPDATE vuln_settings SET epss_model=$1,epss_date=$2,epss_fetched=now()`, model, date); err != nil {
		return "", err
	}
	return fmt.Sprintf("EPSS %s scored %s (%d CVEs)", model, date.Format("2006-01-02"), len(rows)), tx.Commit(ctx)
}

func fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("%s answered HTTP %d", url, res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New(url + " is larger than expected")
	}
	return b, err
}

// executeIntel downloads both feeds, then updates priorities and exceptions.
func (m *Module) executeIntel(ctx context.Context, _ json.RawMessage, out io.Writer) error {
	g, err := m.governance(ctx)
	if err != nil {
		return err
	}
	_, _ = m.DB.Exec(ctx, `UPDATE vuln_settings SET intel_attempt=now()`)
	failures := []string{}
	for _, feed := range []struct {
		name, url string
		limit     int64
		load      func(context.Context, []byte) (string, error)
	}{{"KEV", g.KEVURL, 64 << 20, m.loadKEV}, {"EPSS", g.EPSSURL, 64 << 20, m.loadEPSS}} {
		fmt.Fprintf(out, "Downloading %s from %s.\n", feed.name, feed.url)
		b, err := fetch(ctx, feed.url, feed.limit)
		var summary string
		if err == nil {
			summary, err = feed.load(ctx, b)
		}
		if err != nil {
			fmt.Fprintf(out, "  %s: %v\n", feed.name, err)
			failures = append(failures, feed.name+": "+err.Error())
			continue
		}
		fmt.Fprintf(out, "  Loaded %s.\n", summary)
	}
	message := strings.Join(failures, "; ")
	origin := "Downloaded"
	if _, err = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE vuln_settings SET intel_error=$1,intel_origin=CASE WHEN $2 THEN $3 ELSE intel_origin END`, message, len(failures) < 2, origin); err != nil {
		return err
	}
	if err = m.reprioritize(ctx, nil); err != nil {
		return err
	}
	if err = m.applyExceptions(ctx, out); err != nil {
		return err
	}
	fmt.Fprintln(out, "Priorities updated.")
	if message != "" {
		return errors.New(message)
	}
	return nil
}

func (m *Module) refreshIntel(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "vulnerability.intel", "vulnerability-intel", "Refresh exploitation data", struct{}{})
	jobs.Accepted(w, j, err)
}

// uploadIntel loads a feed file for offline installations: feed=kev (the
// CISA JSON catalog) or feed=epss (the EPSS CSV, gzip compressed or not), and
// feed=msrc (a month's security update document of Microsoft, as JSON).
func (m *Module) uploadIntel(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(10 * time.Minute))
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128<<20))
	if err != nil {
		platform.Error(w, 400, "Feed files are limited to 128 MiB")
		return
	}
	var summary string
	switch r.URL.Query().Get("feed") {
	case "kev":
		summary, err = m.loadKEV(r.Context(), b)
	case "epss":
		summary, err = m.loadEPSS(r.Context(), b)
	case "msrc":
		summary, err = m.loadMSRC(r.Context(), bytes.NewReader(b))
	default:
		platform.Error(w, 400, "feed is kev, epss or msrc")
		return
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if _, err = m.DB.Exec(r.Context(), `UPDATE vuln_settings SET intel_origin=CASE WHEN $2='msrc' THEN intel_origin ELSE $1 END`, "Uploaded by "+platform.CurrentUser(r).Username, r.URL.Query().Get("feed")); err != nil {
		platform.Error(w, 500, "Could not record the upload")
		return
	}
	if err = m.reprioritize(r.Context(), nil); err == nil {
		err = m.applyExceptions(r.Context(), io.Discard)
	}
	if err != nil {
		platform.Error(w, 500, "Loaded, but priorities could not be updated: "+err.Error())
		return
	}
	platform.Audit(m.DB, r, "vulnerability.intel.upload", r.URL.Query().Get("feed"), "success")
	platform.JSON(w, 200, map[string]string{"loaded": summary})
}
