package vulnerabilities

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// Windows computers (docs/WINDOWS.md#vulnerabilities). Trivy knows neither
// Windows nor its programs, so Core matches them itself: Windows and Edge
// against the Microsoft Security Response Center's monthly documents, by
// build number, and a list of common programs against the National
// Vulnerability Database, by version.

const windowsSchema = `CREATE TABLE vuln_msrc_months(month text PRIMARY KEY,released text NOT NULL,fetched_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE vuln_msrc(month text NOT NULL REFERENCES vuln_msrc_months(month) ON DELETE CASCADE,cve text NOT NULL,product text NOT NULL,fixed text NOT NULL,kb text NOT NULL,
 title text NOT NULL,severity text NOT NULL,score double precision NOT NULL,published timestamptz,PRIMARY KEY(month,cve,product));
CREATE INDEX vuln_msrc_product ON vuln_msrc(product);
CREATE TABLE vuln_nvd(product text NOT NULL,version text NOT NULL,findings jsonb NOT NULL,fetched_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(product,version));
ALTER TABLE vuln_settings ADD COLUMN skip_programs boolean NOT NULL DEFAULT false,ADD COLUMN msrc_checked timestamptz,ADD COLUMN msrc_error text NOT NULL DEFAULT '',ADD COLUMN nvd_error text NOT NULL DEFAULT '';
`

const (
	windowsProperty = "wemanageit:windows"
	windowsScanner  = "windows"
	// msrcMonths is how far back Microsoft's documents are kept. Updates are
	// cumulative, so a computer that is further behind misses only older ones.
	msrcMonths = 24
	// programsFresh is how long NVD's answer about a version is kept.
	programsFresh = 20 * time.Hour
)

// onWindows reports whether a server's agent is the Windows one.
func (m *Module) onWindows(ctx context.Context, endpoint string) bool {
	id, ok := strings.CutPrefix(endpoint, "agent://")
	var is bool
	return ok && m.DB.QueryRow(ctx, `SELECT install=$2 FROM agents WHERE id::text=$1`, id, agentprotocol.InstallWindows).Scan(&is) == nil && is
}

// windowsName is a build's name as people know it.
func windowsName(w *agentprotocol.WindowsPackages) string {
	name := map[int]string{17763: "Windows Server 2019", 20348: "Windows Server 2022", 25398: "Windows Server, version 23H2", 26100: "Windows Server 2025"}[w.Build]
	switch {
	case w.Server && name != "":
		return name
	case w.Server:
		return "Windows Server"
	case w.Build >= 22000:
		name = "Windows 11"
	default:
		name = "Windows 10"
	}
	return strings.TrimSpace(name + " " + w.Release)
}

// windowsVersion is the version Microsoft names a fix by.
func windowsVersion(w *agentprotocol.WindowsPackages) string {
	return fmt.Sprintf("10.0.%d.%d", w.Build, w.Revision)
}

// windowsSBOM is what the agent said as a CycloneDX SBOM.
func windowsSBOM(w *agentprotocol.WindowsPackages) []byte {
	components := []map[string]any{{"type": "operating-system", "name": windowsName(w), "version": windowsVersion(w), "supplier": map[string]any{"name": "Microsoft"}}}
	for _, p := range w.Programs {
		c := map[string]any{"type": "application", "name": p.Name, "version": p.Version}
		if p.Publisher != "" {
			c["supplier"] = map[string]any{"name": p.Publisher}
		}
		components = append(components, c)
	}
	raw, _ := json.Marshal(w)
	out, _ := json.Marshal(map[string]any{"bomFormat": "CycloneDX", "specVersion": "1.5", "version": 1, "components": components,
		"metadata": map[string]any{"component": map[string]any{"type": "device", "name": windowsName(w)}, "properties": []map[string]any{{"name": windowsProperty, "value": string(raw)}}}})
	return out
}

// readWindowsSBOM is what windowsSBOM was made from, or nil.
func readWindowsSBOM(sbom []byte) *agentprotocol.WindowsPackages {
	var doc struct {
		Metadata struct {
			Properties []struct{ Name, Value string }
		}
	}
	if json.Unmarshal(sbom, &doc) != nil {
		return nil
	}
	for _, p := range doc.Metadata.Properties {
		var w agentprotocol.WindowsPackages
		if p.Name == windowsProperty && json.Unmarshal([]byte(p.Value), &w) == nil && w.Build > 0 {
			return &w
		}
	}
	return nil
}

// windowsPackages reads the agent's answer where extractPackages put it.
func windowsPackages(root string) *agentprotocol.WindowsPackages {
	raw, err := os.ReadFile(filepath.Join(root, agentprotocol.WindowsPackagesFile))
	var w agentprotocol.WindowsPackages
	if err != nil || json.Unmarshal(raw, &w) != nil || w.Build == 0 {
		return nil
	}
	return &w
}

// matchSBOM matches an SBOM against the advisories that know it: Core's
// own for Windows, Trivy's for everything else.
func (m *Module) matchSBOM(ctx context.Context, sbom []byte, file string) (vulnscan.Report, error) {
	if w := readWindowsSBOM(sbom); w != nil {
		return m.matchWindows(ctx, w)
	}
	return m.Scanner.Scan(ctx, file)
}

func (m *Module) matchWindows(ctx context.Context, w *agentprotocol.WindowsPackages) (vulnscan.Report, error) {
	report := vulnscan.Report{Scanner: windowsScanner, Version: "1", Adapter: windowsScanner, OS: windowsName(w), Coverage: "supported", Notes: []string{},
		Packages: 1 + len(w.Programs), Ecosystems: []string{"windows"}, Findings: []vulnscan.Finding{}}
	var months int
	var problem, programProblem string
	var skip bool
	if err := m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM vuln_msrc_months),msrc_checked,msrc_error,nvd_error,skip_programs FROM vuln_settings`).
		Scan(&months, &report.DB.UpdatedAt, &problem, &programProblem, &skip); err != nil {
		return report, err
	}
	report.DB.Source = "Microsoft Security Response Center"
	if months == 0 {
		report.Coverage = "unsupported"
		report.Notes = append(report.Notes, "Microsoft's security advisories are not downloaded yet"+because(problem))
	}
	list, err := m.msrcFindings(ctx, windowsProduct(w), windowsName(w), windowsVersion(w))
	if err != nil {
		return report, err
	}
	report.Findings = append(report.Findings, list...)
	if w.Withheld {
		report.Notes = append(report.Notes, "This computer does not share its programs, so only Windows is checked")
	}
	known, waiting := map[string]bool{}, []string{}
	for _, p := range w.Programs {
		if edge(p) && !known["edge"] {
			known["edge"] = true
			list, err := m.msrcFindings(ctx, "edge", p.Name, p.Version)
			if err != nil {
				return report, err
			}
			report.Findings = append(report.Findings, list...)
			continue
		}
		cpe, version, ok := programOf(p)
		if !ok || skip || known[cpe+version] {
			continue
		}
		known[cpe+version] = true
		var raw []byte
		if m.DB.QueryRow(ctx, `SELECT findings FROM vuln_nvd WHERE product=$1 AND version=$2`, cpe, version).Scan(&raw) != nil {
			waiting = append(waiting, p.Name)
			continue
		}
		var found []vulnscan.Finding
		if err := json.Unmarshal(raw, &found); err != nil {
			return report, err
		}
		for _, f := range found {
			f.Package, f.Installed, f.PURL = p.Name, version, "pkg:generic/"+url.PathEscape(p.Name)+"@"+url.PathEscape(version)
			report.Findings = append(report.Findings, f)
		}
	}
	if len(waiting) > 0 {
		report.Notes = append(report.Notes, "Not checked yet: "+strings.Join(waiting, ", ")+because(programProblem))
	}
	return report, nil
}

func because(problem string) string {
	if problem == "" {
		return ""
	}
	return " (" + problem + ")"
}

// windowsProduct is the product of Microsoft's documents a computer is:
// clients differ by processor, servers by whether they have a desktop.
func windowsProduct(w *agentprotocol.WindowsPackages) string {
	kind := "client-" + map[string]string{"amd64": "x64", "arm64": "arm64", "386": "x86"}[w.Arch]
	if w.Server {
		kind = "server"
		if w.Core {
			kind = "server-core"
		}
	}
	return fmt.Sprintf("%s-%d", kind, w.Build)
}

func edge(p agentprotocol.DevicePackage) bool { return p.Name == "Microsoft Edge" }

// msrcFindings are the advisories of a product whose fix is above version.
func (m *Module) msrcFindings(ctx context.Context, product, name, version string) ([]vulnscan.Finding, error) {
	// The newest month wins when Microsoft lists an advisory again.
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (r.cve) r.cve,r.fixed,r.kb,r.title,r.severity,r.score,r.published FROM vuln_msrc r JOIN vuln_msrc_months m USING(month) WHERE r.product=$1 ORDER BY r.cve,r.published DESC NULLS LAST,r.month DESC`, product)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []vulnscan.Finding{}
	for rows.Next() {
		f := vulnscan.Finding{Aliases: []string{}, Package: name, Ecosystem: "windows", Installed: version, Status: "fixed", Source: "Microsoft Security Response Center"}
		var kb string
		if err := rows.Scan(&f.Advisory, &f.Fixed, &kb, &f.Title, &f.Severity, &f.Score, &f.Published); err != nil {
			return nil, err
		}
		if compareNumbers(version, f.Fixed) >= 0 {
			continue
		}
		if kb != "" {
			f.Title += " (fixed by KB" + kb + ")"
		}
		f.URL = "https://msrc.microsoft.com/update-guide/vulnerability/" + f.Advisory
		f.SourceURL, f.PURL = f.URL, "pkg:generic/"+url.PathEscape(name)+"@"+url.PathEscape(version)
		out = append(out, f)
	}
	return out, rows.Err()
}

// compareNumbers compares dotted versions; what is missing is 0.
func compareNumbers(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(x), len(y)) {
		var n, o int
		var s, t string
		if i < len(x) {
			s = x[i]
		}
		if i < len(y) {
			t = y[i]
		}
		n, _ = strconv.Atoi(s)
		o, _ = strconv.Atoi(t)
		if n != o {
			if n < o {
				return -1
			}
			return 1
		}
	}
	return 0
}

// Microsoft's documents (CVRF as JSON), as far as Core reads them.
type msrcDocument struct {
	DocumentTracking struct {
		Identification struct {
			ID struct{ Value string }
		}
		CurrentReleaseDate string
	}
	ProductTree struct {
		FullProductName []struct{ ProductID, Value string }
	}
	Vulnerability []struct {
		CVE     string
		Title   struct{ Value string }
		Threats []struct {
			Type        int
			ProductID   []string
			Description struct{ Value string }
		}
		CVSSScoreSets []struct {
			BaseScore float64
			ProductID []string
		}
		Remediations []struct {
			Type        int
			Description struct{ Value string }
			FixedBuild  string
			ProductID   []string
		}
		RevisionHistory []struct{ Date string }
	}
}

var (
	msrcClient = regexp.MustCompile(`^Windows 1[01]\b.* for (x64|ARM64|32-bit)[- ]`)
	msrcServer = regexp.MustCompile(`^Windows Server (2019|2022|2025|,|version)`)
	windowsFix = regexp.MustCompile(`^10\.0\.(\d{5})\.(\d{1,6})$`)
	edgeFix    = regexp.MustCompile(`^\d{2,4}(\.\d{1,6}){3}$`)
	kbNumber   = regexp.MustCompile(`^\d{6,8}$`)
	msrcMonth  = regexp.MustCompile(`^\d{4}-[A-Z][a-z]{2}$`)
)

// msrcProduct is a product's kind in windowsProduct, or "".
func msrcProduct(name string) string {
	if strings.HasPrefix(name, "Microsoft Edge (Chromium-based)") {
		return "edge"
	}
	if p := msrcClient.FindStringSubmatch(name); p != nil {
		return "client-" + map[string]string{"x64": "x64", "ARM64": "arm64", "32-bit": "x86"}[p[1]]
	}
	if msrcServer.MatchString(name) {
		if strings.Contains(name, "Server Core") {
			return "server-core"
		}
		return "server"
	}
	return ""
}

type msrcRow struct {
	cve, product, fixed, kb, title, severity string
	score                                    float64
	published                                *time.Time
}

// readMSRC is what a month's document says about Windows and Edge.
func readMSRC(d *msrcDocument) []msrcRow {
	products := map[string]string{}
	for _, p := range d.ProductTree.FullProductName {
		if kind := msrcProduct(p.Value); kind != "" {
			products[p.ProductID] = kind
		}
	}
	severities := map[string]string{"Critical": "CRITICAL", "Important": "HIGH", "Moderate": "MEDIUM", "Low": "LOW"}
	out := []msrcRow{}
	for _, v := range d.Vulnerability {
		if !cveID.MatchString(v.CVE) {
			continue
		}
		rows := map[string]*msrcRow{}
		for _, r := range v.Remediations {
			if r.Type != 2 { // 2 is a fix by the vendor
				continue
			}
			for _, id := range r.ProductID {
				kind := products[id]
				if kind == "" {
					continue
				}
				key := kind
				if kind == "edge" {
					if !edgeFix.MatchString(r.FixedBuild) {
						continue
					}
				} else if fix := windowsFix.FindStringSubmatch(r.FixedBuild); fix != nil {
					key += "-" + fix[1]
				} else {
					continue
				}
				// A hotpatch and the cumulative update fix the same thing in
				// builds of their own: the lower one already has the fix.
				if old := rows[key]; old != nil && compareNumbers(old.fixed, r.FixedBuild) <= 0 {
					continue
				}
				row := &msrcRow{cve: v.CVE, product: key, fixed: r.FixedBuild, title: v.Title.Value, severity: "UNKNOWN"}
				if kbNumber.MatchString(r.Description.Value) {
					row.kb = r.Description.Value
				}
				for _, s := range v.CVSSScoreSets {
					if len(s.ProductID) == 0 || slices.Contains(s.ProductID, id) {
						row.score = s.BaseScore
						break
					}
				}
				for _, t := range v.Threats {
					// 3 is how bad Microsoft says it is.
					if t.Type == 3 && severities[t.Description.Value] != "" && (len(t.ProductID) == 0 || slices.Contains(t.ProductID, id)) {
						row.severity = severities[t.Description.Value]
						break
					}
				}
				if row.severity == "UNKNOWN" {
					row.severity = severityOf(row.score)
				}
				for _, h := range v.RevisionHistory {
					if at := msrcTime(h.Date); at != nil && (row.published == nil || at.Before(*row.published)) {
						row.published = at
					}
				}
				rows[key] = row
			}
		}
		for _, r := range rows {
			out = append(out, *r)
		}
	}
	return out
}

func msrcTime(s string) *time.Time {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return &t
		}
	}
	return nil
}

func severityOf(score float64) string {
	switch {
	case score >= 9:
		return "CRITICAL"
	case score >= 7:
		return "HIGH"
	case score >= 4:
		return "MEDIUM"
	case score > 0:
		return "LOW"
	}
	return "UNKNOWN"
}

// loadMSRC keeps one document, in place of the month's previous one.
func (m *Module) loadMSRC(ctx context.Context, r io.Reader) (string, error) {
	var d msrcDocument
	if json.NewDecoder(r).Decode(&d) != nil || !msrcMonth.MatchString(d.DocumentTracking.Identification.ID.Value) || len(d.ProductTree.FullProductName) == 0 {
		return "", errors.New("This is not a security update document of Microsoft (CVRF as JSON)")
	}
	month, list := d.DocumentTracking.Identification.ID.Value, readMSRC(&d)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM vuln_msrc_months WHERE month=$1`, month); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO vuln_msrc_months(month,released) VALUES($1,$2)`, month, d.DocumentTracking.CurrentReleaseDate); err != nil {
		return "", err
	}
	for chunk := range slices.Chunk(list, 500) {
		cols := [7][]string{}
		scores, dates := []float64{}, []*time.Time{}
		for _, r := range chunk {
			for i, v := range []string{r.cve, r.product, r.fixed, r.kb, r.title, r.severity} {
				cols[i] = append(cols[i], v)
			}
			scores, dates = append(scores, r.score), append(dates, r.published)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO vuln_msrc(month,cve,product,fixed,kb,title,severity,score,published) SELECT $1,* FROM unnest($2::text[],$3::text[],$4::text[],$5::text[],$6::text[],$7::text[],$8::float8[],$9::timestamptz[])`,
			month, cols[0], cols[1], cols[2], cols[3], cols[4], cols[5], scores, dates); err != nil {
			return "", err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE vuln_settings SET msrc_checked=now(),msrc_error=''`); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s, %d fixes", month, len(list)), tx.Commit(ctx)
}

// get asks for JSON; the body is the caller's to close.
func getJSON(ctx context.Context, address string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, fmt.Errorf("%s answered HTTP %d", req.URL.Host, res.StatusCode)
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(res.Body, 256<<20), res.Body}, nil
}

// refreshMSRC downloads the documents of the last months that are new or
// that Microsoft changed.
func (m *Module) refreshMSRC(ctx context.Context, out io.Writer) error {
	body, err := getJSON(ctx, m.MSRCURL+"updates")
	if err != nil {
		return err
	}
	var list struct {
		Value []struct{ ID, InitialReleaseDate, CurrentReleaseDate string }
	}
	err = json.NewDecoder(body).Decode(&list)
	body.Close()
	if err != nil {
		return errors.New("Microsoft's list of updates could not be read")
	}
	have := map[string]string{}
	rows, err := m.DB.Query(ctx, `SELECT month,released FROM vuln_msrc_months`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var month, released string
		if err = rows.Scan(&month, &released); err != nil {
			rows.Close()
			return err
		}
		have[month] = released
	}
	rows.Close()
	oldest := m.now().AddDate(0, -msrcMonths, 0)
	failures := []string{}
	for _, d := range list.Value {
		at, err := time.Parse("2006-Jan", d.ID)
		if err != nil || at.Before(oldest) || have[d.ID] == d.CurrentReleaseDate && d.CurrentReleaseDate != "" {
			continue
		}
		one, cancel := context.WithTimeout(ctx, 5*time.Minute)
		body, err := getJSON(one, m.MSRCURL+"cvrf/"+d.ID)
		var summary string
		if err == nil {
			summary, err = m.loadMSRC(one, body)
			body.Close()
		}
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failures = append(failures, d.ID+": "+err.Error())
			continue
		}
		// The list's own date decides whether to read it again.
		if _, err = m.DB.Exec(ctx, `UPDATE vuln_msrc_months SET released=$2 WHERE month=$1`, d.ID, d.CurrentReleaseDate); err != nil {
			return err
		}
		fmt.Fprintf(out, "  Loaded %s.\n", summary)
	}
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return nil
}

// refreshWindows brings the advisories for the Windows computers up to
// date: of all of them, or of one. Nothing is asked without any.
func (m *Module) refreshWindows(ctx context.Context, artifact string, out io.Writer) error {
	rows, err := m.DB.Query(ctx, `SELECT sbom FROM vuln_artifacts WHERE kind='host' AND generator=$1 AND ($2='' OR id::text=$2)`, windowsGenerator, artifact)
	if err != nil {
		return err
	}
	computers := []*agentprotocol.WindowsPackages{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			rows.Close()
			return err
		}
		if raw, err = decompress(raw); err == nil {
			if w := readWindowsSBOM(raw); w != nil {
				computers = append(computers, w)
			}
		}
	}
	rows.Close()
	if len(computers) == 0 {
		return nil
	}
	var checked *time.Time
	var skip bool
	if err = m.DB.QueryRow(ctx, `SELECT msrc_checked,skip_programs FROM vuln_settings`).Scan(&checked, &skip); err != nil {
		return err
	}
	failures := []string{}
	note := func(column string, err error) {
		text := ""
		if err != nil {
			text = err.Error()
			failures = append(failures, text)
			fmt.Fprintf(out, "  %s\n", text)
		}
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE vuln_settings SET `+column+`=$1`, text)
	}
	if checked == nil || artifact == "" || m.now().Sub(*checked) > programsFresh {
		fmt.Fprintln(out, "Downloading Microsoft's security advisories.")
		err = m.refreshMSRC(ctx, out)
		if err == nil {
			_, err = m.DB.Exec(ctx, `UPDATE vuln_settings SET msrc_checked=now()`)
		}
		note("msrc_error", err)
	}
	if !skip {
		note("nvd_error", m.refreshPrograms(ctx, computers, out))
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return nil
}

const windowsGenerator = "wemanageit windows"

// program is a program on Windows whose vulnerabilities NVD lists by the
// version Windows shows for it. Others would only be guessed at.
type program struct {
	name *regexp.Regexp
	// product is NVD's vendor and product.
	product string
}

var programs = []program{
	{regexp.MustCompile(`^Google Chrome$`), "google:chrome"},
	{regexp.MustCompile(`^Mozilla Firefox( ESR)? \(`), "mozilla:firefox"},
	{regexp.MustCompile(`^Mozilla Thunderbird( ESR)? \(`), "mozilla:thunderbird"},
	{regexp.MustCompile(`^7-Zip [\d.]+`), "7-zip:7-zip"},
	{regexp.MustCompile(`^Notepad\+\+`), `notepad-plus-plus:notepad\+\+`},
	{regexp.MustCompile(`^VLC media player$`), "videolan:vlc_media_player"},
	{regexp.MustCompile(`^PuTTY release`), "putty:putty"},
	{regexp.MustCompile(`^WinSCP [\d.]+`), "winscp:winscp"},
	{regexp.MustCompile(`^FileZilla (Client )?[\d.]+$`), "filezilla-project:filezilla_client"},
	{regexp.MustCompile(`^Git( version [\d.]+)?$`), "git-scm:git"},
	{regexp.MustCompile(`^Node\.js$`), "nodejs:node.js"},
	{regexp.MustCompile(`^WinRAR [\d.]+`), "rarlab:winrar"},
	{regexp.MustCompile(`^Wireshark [\d.]+`), "wireshark:wireshark"},
	{regexp.MustCompile(`^KeePass Password Safe`), "keepass:keepass"},
	{regexp.MustCompile(`^LibreOffice [\d.]+`), "libreoffice:libreoffice"},
	{regexp.MustCompile(`^OpenVPN [\d.]+`), "openvpn:openvpn"},
	{regexp.MustCompile(`^TeamViewer$`), "teamviewer:teamviewer"},
	{regexp.MustCompile(`^VMware Tools$`), "vmware:tools"},
	{regexp.MustCompile(`^Docker Desktop$`), "docker:docker_desktop"},
	{regexp.MustCompile(`^Microsoft Visual Studio Code( \(User\))?$`), "microsoft:visual_studio_code"},
	{regexp.MustCompile(`^PowerShell 7`), "microsoft:powershell"},
	{regexp.MustCompile(`^PostgreSQL \d+ *$`), "postgresql:postgresql"},
	{regexp.MustCompile(`^MySQL Server [\d.]+$`), "oracle:mysql_server"},
}

var leadingVersion = regexp.MustCompile(`^v?(\d+(?:\.\d+){1,3})`)

// programOf is the NVD product of a program and its version as NVD writes
// it. An extended support release keeps that in its product.
func programOf(p agentprotocol.DevicePackage) (product, version string, ok bool) {
	v := leadingVersion.FindStringSubmatch(strings.TrimSpace(p.Version))
	if v == nil {
		return "", "", false
	}
	for _, k := range programs {
		if k.name.MatchString(p.Name) {
			product, version = k.product, v[1]
			if strings.Contains(p.Name, " ESR") {
				product += ":esr"
			}
			// NVD leaves out the last, always zero, numbers of PowerShell.
			if k.product == "microsoft:powershell" {
				version = strings.Join(strings.Split(version, ".")[:min(3, strings.Count(version, ".")+1)], ".")
			}
			return product, version, true
		}
	}
	return "", "", false
}

// refreshPrograms asks NVD about the programs' versions it was not asked
// about today.
func (m *Module) refreshPrograms(ctx context.Context, computers []*agentprotocol.WindowsPackages, out io.Writer) error {
	asked := map[[2]string]bool{}
	first := true
	for _, w := range computers {
		for _, p := range w.Programs {
			product, version, ok := programOf(p)
			key := [2]string{product, version}
			if !ok || asked[key] {
				continue
			}
			asked[key] = true
			var fresh bool
			if m.DB.QueryRow(ctx, `SELECT fetched_at>$3 FROM vuln_nvd WHERE product=$1 AND version=$2`, product, version, m.now().Add(-programsFresh)).Scan(&fresh) == nil && fresh {
				continue
			}
			if first {
				fmt.Fprintln(out, "Checking programs with the National Vulnerability Database.")
			} else if err := pause(ctx, m.NVDWait); err != nil {
				return err
			}
			first = false
			found, err := m.askNVD(ctx, product, version)
			if err != nil {
				return fmt.Errorf("NVD about %s: %w", p.Name, err)
			}
			raw, _ := json.Marshal(found)
			if _, err = m.DB.Exec(ctx, `INSERT INTO vuln_nvd(product,version,findings) VALUES($1,$2,$3) ON CONFLICT(product,version) DO UPDATE SET findings=EXCLUDED.findings,fetched_at=now()`, product, version, raw); err != nil {
				return err
			}
		}
	}
	_, err := m.DB.Exec(ctx, `DELETE FROM vuln_nvd WHERE fetched_at<$1`, m.now().AddDate(0, 0, -60))
	return err
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

type nvdMatch struct {
	Vulnerable                               bool
	Criteria                                 string
	VersionStartIncluding                    string
	VersionStartExcluding                    string
	VersionEndIncluding, VersionEndExcluding string
}

type nvdPage struct {
	TotalResults, ResultsPerPage int
	Vulnerabilities              []struct {
		CVE struct {
			ID, Published, VulnStatus string
			Descriptions              []struct{ Lang, Value string }
			Metrics                   map[string][]struct {
				Type     string
				CVSSData struct {
					BaseScore    float64
					BaseSeverity string
				}
			}
			Configurations []struct {
				Operator string
				Nodes    []struct {
					Operator string
					Negate   bool
					CPEMatch []nvdMatch
				}
			}
		}
	}
}

// askNVD is what NVD knows about one version of a product.
func (m *Module) askNVD(ctx context.Context, product, version string) ([]vulnscan.Finding, error) {
	name, esr := strings.CutSuffix(product, ":esr")
	out := []vulnscan.Finding{}
	for start := 0; ; {
		q := url.Values{"virtualMatchString": {"cpe:2.3:a:" + name}, "versionStart": {version}, "versionStartType": {"including"}, "versionEnd": {version}, "versionEndType": {"including"}, "startIndex": {strconv.Itoa(start)}}
		one, cancel := context.WithTimeout(ctx, 2*time.Minute)
		body, err := getJSON(one, m.NVDURL+"?"+q.Encode())
		var page nvdPage
		if err == nil {
			err = json.NewDecoder(body).Decode(&page)
			body.Close()
		}
		cancel()
		if err != nil {
			return nil, err
		}
		for _, v := range page.Vulnerabilities {
			c := v.CVE
			if c.VulnStatus == "Rejected" || !cveID.MatchString(c.ID) {
				continue
			}
			for _, cfg := range c.Configurations {
				affected, elsewhere := false, false
				fixed := ""
				for _, n := range cfg.Nodes {
					systems, windows := 0, false
					for _, x := range n.CPEMatch {
						if !x.Vulnerable {
							// What it runs on, where the configuration needs that.
							if strings.HasPrefix(x.Criteria, "cpe:2.3:o:") {
								systems++
								windows = windows || strings.HasPrefix(x.Criteria, "cpe:2.3:o:microsoft:windows")
							}
							continue
						}
						if !affected && nvdAffects(x, name, version, esr) {
							affected, fixed = true, x.VersionEndExcluding
						}
					}
					elsewhere = elsewhere || cfg.Operator == "AND" && systems > 0 && !windows
				}
				if !affected || elsewhere {
					continue
				}
				f := vulnscan.Finding{Advisory: c.ID, Aliases: []string{}, Ecosystem: "windows", Fixed: fixed, Status: "fixed", Severity: "UNKNOWN", Source: "National Vulnerability Database",
					URL: "https://nvd.nist.gov/vuln/detail/" + c.ID, SourceURL: "https://nvd.nist.gov/vuln/detail/" + c.ID, Published: nvdTime(c.Published)}
				if fixed == "" {
					f.Status = "affected"
				}
				for _, d := range c.Descriptions {
					if d.Lang == "en" {
						f.Title = clip(d.Value, 300)
					}
				}
				for _, k := range []string{"cvssMetricV40", "cvssMetricV31", "cvssMetricV30"} {
					if list := c.Metrics[k]; len(list) > 0 && f.Score == 0 {
						f.Score = list[0].CVSSData.BaseScore
						f.Severity = severityOf(f.Score)
					}
				}
				out = append(out, f)
				break
			}
		}
		if start += len(page.Vulnerabilities); len(page.Vulnerabilities) == 0 || start >= page.TotalResults {
			return out, nil
		}
		if err := pause(ctx, m.NVDWait); err != nil {
			return nil, err
		}
	}
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func nvdTime(s string) *time.Time {
	t, err := time.Parse("2006-01-02T15:04:05.999", s)
	if err != nil {
		return nil
	}
	return &t
}

// nvdAffects checks one of NVD's statements against a version on Windows.
func nvdAffects(x nvdMatch, product, version string, esr bool) bool {
	// cpe:2.3:a:vendor:product:version:update:edition:language:sw_edition:target_sw:…
	parts := strings.Split(strings.ReplaceAll(x.Criteria, `\:`, "\x00"), ":")
	if len(parts) < 11 || parts[3]+":"+parts[4] != product {
		return false
	}
	any := func(s string) bool { return s == "*" || s == "-" }
	if target := parts[10]; !any(target) && target != "windows" {
		return false
	}
	// An extended support release has fixes of its own.
	if (parts[9] == "esr") != esr {
		return false
	}
	if !any(parts[5]) {
		return compareNumbers(parts[5], version) == 0 && any(parts[6])
	}
	bounded := false
	for _, b := range []struct {
		at   string
		want func(int) bool
	}{
		{x.VersionStartIncluding, func(c int) bool { return c >= 0 }}, {x.VersionStartExcluding, func(c int) bool { return c > 0 }},
		{x.VersionEndIncluding, func(c int) bool { return c <= 0 }}, {x.VersionEndExcluding, func(c int) bool { return c < 0 }},
	} {
		if b.at == "" {
			continue
		}
		bounded = true
		if !b.want(compareNumbers(version, b.at)) {
			return false
		}
	}
	// Without a version it says every version, which NVD also writes when it
	// does not know: that is not evidence.
	return bounded
}

// checkWindowsHost is checkHost for Windows: its own updates hold the fix.
func (m *Module) checkWindowsHost(ctx context.Context, env, name, artifact string, findings []PlanFinding, p PatchingPolicy) error {
	verdicts := []Verdict{}
	for _, f := range findings {
		if f.Fixed == "" {
			continue
		}
		how := "Update " + f.Package + " to " + f.Fixed + " or later on the computer"
		if windowsFix.MatchString(f.Fixed) {
			how = "Windows Update has the fix, in build " + f.Fixed + " or later: install it from Updates on the computer's page in Devices"
		}
		verdicts = append(verdicts, Verdict{FindingID: f.ID, Verdict: "likely", Evidence: how})
	}
	raw, _ := json.Marshal(HostCandidate{Manager: "windows", Packages: []PackageChange{}, Notes: []string{}})
	var id string
	if err := m.DB.QueryRow(ctx, `INSERT INTO vuln_candidates(id,subject_kind,subject_key,environment_id,artifact_id,source,current,candidate,detail,state,error,risk,checked_at)
 VALUES($1,'host',$2,$3,$4,'os-package',$5,'packages',$6,'checked','','medium',now())
 ON CONFLICT(subject_kind,subject_key,artifact_id,source,candidate) DO UPDATE SET detail=EXCLUDED.detail,state=EXCLUDED.state,error=EXCLUDED.error,risk=EXCLUDED.risk,checked_at=now() RETURNING id::text`,
		platform.ID(), env, env, artifact, name, raw).Scan(&id); err != nil {
		return err
	}
	if err := m.saveVerdicts(ctx, id, verdicts); err != nil {
		return err
	}
	return m.updateFixStates(ctx, []string{artifact}, true, p.RecheckDays)
}
