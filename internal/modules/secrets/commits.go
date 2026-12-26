package secrets

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/secretscan"
)

// The commit scan reads what each new commit of a Git repository adds and
// looks for values that look like secrets, by pattern and by entropy. The
// search for exposed values (exposure.go) knows only the inventory's; this
// one finds those nobody has told Core about. It keeps the place, the kind
// and a keyed fingerprint, never the value or the line.

// commitsSchema is migration 20.
const commitsSchema = `
CREATE TABLE secret_commit_scans(
 repository_id text PRIMARY KEY, name text NOT NULL DEFAULT '', branch text NOT NULL DEFAULT '', excluded boolean NOT NULL DEFAULT false,
 wanted boolean NOT NULL DEFAULT false, head text NOT NULL DEFAULT '', commits integer NOT NULL DEFAULT 0, partial boolean NOT NULL DEFAULT false,
 error text NOT NULL DEFAULT '', checked_at timestamptz, scanned_at timestamptz);
CREATE TABLE secret_commit_findings(
 id uuid PRIMARY KEY, repository_id text NOT NULL REFERENCES secret_commit_scans(repository_id) ON DELETE CASCADE,
 path text NOT NULL, line integer NOT NULL, kind text NOT NULL, fingerprint text NOT NULL, commit_id text NOT NULL, commit_at timestamptz,
 whole boolean NOT NULL DEFAULT false, url text NOT NULL DEFAULT '',
 status text NOT NULL DEFAULT 'open' CHECK(status IN ('open','rotated','false_positive','accepted')), note text NOT NULL DEFAULT '',
 status_by text NOT NULL DEFAULT '', status_at timestamptz, found_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(repository_id,path,kind,fingerprint));
INSERT INTO module_migrations VALUES('secrets',20);`

// CommitText is the lines a commit added to one file.
type CommitText struct {
	Commit, URL, Path string
	At                time.Time
	// Whole: these are all lines of the file, as of the oldest commit read.
	Whole bool
	Body  string
	Lines []int
}

// CommitRead is how far a repository's commits were read.
type CommitRead struct {
	Head    string
	Commits int
	// Partial: more had changed than is read at a time.
	Partial bool
}

// CommitRepo is a repository whose commits may be read.
type CommitRepo struct{ ID, Name, Branch string }

// CommitSource reads Git repositories for the commit scan.
type CommitSource struct {
	Repositories func(ctx context.Context) ([]CommitRepo, error)
	// Read visits what the commits after since add, at most limit commits.
	Read func(ctx context.Context, id, since string, limit int, visit func(CommitText)) (CommitRead, error)
}

// CommitFinding is something in a commit that looks like a secret: what and
// where, never the value.
type CommitFinding struct {
	ID           string     `json:"id"`
	RepositoryID string     `json:"repositoryId"`
	Repository   string     `json:"repository"`
	Path         string     `json:"path"`
	Line         int        `json:"line"`
	Kind         string     `json:"kind"`
	KindLabel    string     `json:"kindLabel"`
	Commit       string     `json:"commit"`
	CommitAt     *time.Time `json:"commitAt"`
	// Whole: this commit is the oldest one that was read; an earlier one
	// may have added it.
	Whole    bool       `json:"whole"`
	URL      string     `json:"url"`
	Status   string     `json:"status"` // open, rotated, false_positive or accepted
	Note     string     `json:"note"`
	StatusBy string     `json:"statusBy"`
	StatusAt *time.Time `json:"statusAt"`
	FoundAt  time.Time  `json:"foundAt"`
}

// CommitRepository is a repository as the commit scan sees it.
type CommitRepository struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Branch string `json:"branch"`
	// Excluded: an administrator left it out.
	Excluded bool   `json:"excluded"`
	Head     string `json:"head"`
	Commits  int    `json:"commits"`
	// Partial: more had changed than one scan reads.
	Partial   bool       `json:"partial"`
	Error     string     `json:"error"`
	CheckedAt *time.Time `json:"checkedAt"`
	ScannedAt *time.Time `json:"scannedAt"`
	Open      int        `json:"open"`
}

// CommitScan is what the page shows.
type CommitScan struct {
	Enabled      bool               `json:"enabled"`
	Scanning     bool               `json:"scanning"`
	Items        []CommitFinding    `json:"items"`
	Repositories []CommitRepository `json:"repositories"`
	// More: there are more findings than are listed.
	More bool `json:"more"`
}

const (
	commitKeyPurpose = "secrets.commits"
	commitKeyRow     = "secrets.commit_key"
	// commitFindings is the most one scan of a repository records.
	commitFindings = 500
	commitListed   = 1000
	commitPath     = 1000
)

// commitCritical kinds open systems on their own.
var commitCritical = []string{secretscan.PrivateKey, secretscan.CloudKey, secretscan.GitToken, secretscan.PaymentKey, secretscan.PlatformToken, secretscan.APIKey}

// commitKey is the key of the findings' fingerprints, sealed with the master
// key. One of its own keeps them comparable when the master key is replaced.
func (m *Module) commitKey(ctx context.Context) ([]byte, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(map[string]string{"sealed": m.Vault.SealFor(commitKeyPurpose, commitKeyRow, hex.EncodeToString(b))})
	if _, err := m.DB.Exec(ctx, `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO NOTHING`, commitKeyRow, raw); err != nil {
		return nil, err
	}
	var sealed string
	if err := m.DB.QueryRow(ctx, `SELECT value->>'sealed' FROM settings WHERE key=$1`, commitKeyRow).Scan(&sealed); err != nil {
		return nil, err
	}
	plain, err := m.Vault.OpenBound(commitKeyPurpose, commitKeyRow, sealed)
	if err != nil || len(plain) != 64 {
		return nil, errors.New("the fingerprint key does not open with this master key")
	}
	return hex.DecodeString(plain)
}

// ---- what counts ---------------------------------------------------------

// madeFile: generated files hold digests that look random and are not secret.
var madeFile = regexp.MustCompile(`(?i)(^|/)(package-lock\.json|npm-shrinkwrap\.json|yarn\.lock|pnpm-lock\.ya?ml|bun\.lock|deno\.lock|go\.sum|cargo\.lock|composer\.lock|poetry\.lock|uv\.lock|pipfile\.lock|gemfile\.lock|flake\.lock|packages\.lock\.json|\.terraform\.lock\.hcl|[^/]*\.min\.(js|css)|[^/]*\.(map|svg|ipynb|csv))$`)

// settingsFile: in these an unquoted word after a name is a value. In code
// it is an expression.
var settingsFile = regexp.MustCompile(`(?i)(^|/)([^/.]*|\.?env[^/]*|[^/]*\.(env|ya?ml|json5?|toml|ini|cfg|conf|config|cnf|properties|tfvars|service|xml|txt|md|sh|bash|ps1|bat|cmd|npmrc|pypirc|netrc|pgpass))$`)

var (
	digestForm = regexp.MustCompile(`^(?i)(sha\d{1,3}|md5)[-:=]`)
	plainWord  = regexp.MustCompile(`^[A-Za-z_][A-Za-z_.\-/ ]*$`)
	// elsewhere is a value that only says where the value is.
	elsewhere = regexp.MustCompile(`^(\$|<|\{\{|%|!|bao:|vault:|azure:|aws:|ENC\[|/|\./|~/|https?://|arn:|process\.env|os\.|env\.|System\.|var\.|local\.|data\.|secrets?\.|config\.|settings\.|self\.|this\.)`)
	// publicForm is what comes before a public key, a certificate or a digest.
	publicForm = regexp.MustCompile(`(?i)(ssh-(rsa|ed25519|dss)|ecdsa-sha2-[a-z0-9-]+|sk-ssh-ed25519@openssh\.com|public[_-]?key["']?\s*[:=]|integrity["']?\s*[:=]|(sha\d{1,3}|digest|checksum)["']?\s*[-:=])\s*["']?$`)
	armour     = regexp.MustCompile(`-----(BEGIN|END) ([A-Z0-9 ]+)-----`)
)

// commitWorth says whether a match in a repository's file is worth telling:
// code is full of names and expressions that a log line does not have.
func commitWorth(file, body string, x secretscan.Match, entropy bool) bool {
	value := body[x.Start:x.End]
	line := body[strings.LastIndexByte(body[:x.Start], '\n')+1 : x.Start]
	switch x.Kind {
	case secretscan.HighEntropy:
		if !entropy || madeFile.MatchString(file) || digestForm.MatchString(value) || publicForm.MatchString(line) {
			return false
		}
		// Encrypted for a cluster on purpose.
		if strings.Contains(body, "kind: SealedSecret") {
			return false
		}
		// A certificate or a public key, not a private one: that has its own
		// kind.
		before := armour.FindAllStringSubmatch(body[max(0, x.Start-16<<10):x.Start], -1)
		return len(before) == 0 || before[len(before)-1][1] != "BEGIN"
	case secretscan.Password, secretscan.Bearer, secretscan.URLPassword, secretscan.BasicAuth:
		if madeFile.MatchString(file) || elsewhere.MatchString(value) || strings.ContainsAny(value, "(){}") && len(value) < 80 || digestForm.MatchString(value) {
			return false
		}
		if x.Kind != secretscan.Password {
			return true
		}
		quoted := x.Start > 0 && strings.ContainsRune(`"'`+"`", rune(body[x.Start-1]))
		if !quoted && !settingsFile.MatchString(file) {
			return false
		}
		// A plain word is a name, a type or a setting. One with a digit or
		// a sign in it, or a long one, may be a password.
		if plainWord.MatchString(value) && secretscan.Entropy(value) < 3.6 {
			return false
		}
		return len(value) >= 6 && secretscan.Entropy(value) >= 2
	}
	return true
}

// commitGlobs reads the settings' paths to leave out, one a line. * stands
// for a part of a name, ** for any folders, and a folder for all in it.
func commitGlobs(text string) ([]*regexp.Regexp, error) {
	out := []*regexp.Regexp{}
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimPrefix(strings.TrimSpace(l), "/")
		if l == "" {
			continue
		}
		if len(out) == 100 || len(l) > 200 {
			return nil, errors.New("Leave out at most 100 paths of 200 characters each")
		}
		if strings.HasSuffix(l, "/") {
			l += "**"
		}
		var b strings.Builder
		b.WriteString("^")
		if !strings.Contains(l, "/") {
			b.WriteString("(.*/)?")
		}
		for i := 0; i < len(l); i++ {
			switch {
			case strings.HasPrefix(l[i:], "**/"):
				b.WriteString("(.*/)?")
				i += 2
			case strings.HasPrefix(l[i:], "**"):
				b.WriteString(".*")
				i++
			case l[i] == '*':
				b.WriteString("[^/]*")
			case l[i] == '?':
				b.WriteString("[^/]")
			default:
				_, n := utf8.DecodeRuneInString(l[i:])
				b.WriteString(regexp.QuoteMeta(l[i : i+n]))
				i += n - 1
			}
		}
		re, err := regexp.Compile(b.String() + "$")
		if err != nil {
			return nil, errors.New("A path to leave out cannot be read: " + l)
		}
		out = append(out, re)
	}
	return out, nil
}

// ---- the scan ------------------------------------------------------------

// CommitPushed notes that a repository got new commits, so the next round
// reads them whenever it was read last.
func (m *Module) CommitPushed(ctx context.Context, repository string) {
	s, err := m.settings(ctx, m.DB)
	if err != nil || !s.CommitScan {
		return
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO secret_commit_scans(repository_id,wanted) VALUES($1,true) ON CONFLICT(repository_id) DO UPDATE SET wanted=true`, repository); err != nil {
		slog.WarnContext(ctx, "Secrets: a push was not noted for the commit scan", "error", err)
	}
	m.wakeCommits()
}

func (m *Module) wakeCommits() {
	select {
	case m.commitWake <- struct{}{}:
	default:
	}
}

// commitDue is what a scan reads, for the time in $1.
const commitDue = `NOT excluded AND (wanted OR checked_at IS NULL OR checked_at<=$1)`

// ScanCommits reads the new commits of every repository that is due.
func (m *Module) ScanCommits(ctx context.Context) error {
	if m.Commits.Read == nil || m.Commits.Repositories == nil || !m.committing.TryLock() {
		return nil
	}
	defer m.committing.Unlock()
	ctx = tenant.AsPlatform(ctx)
	s, err := m.settings(ctx, m.DB)
	if err != nil || !s.CommitScan {
		return err
	}
	list, err := m.Commits.Repositories(ctx)
	if err != nil {
		return err
	}
	ids := []string{}
	for _, r := range list {
		ids = append(ids, r.ID)
		if _, err = m.DB.Exec(ctx, `INSERT INTO secret_commit_scans(repository_id,name,branch) VALUES($1,$2,$3) ON CONFLICT(repository_id) DO UPDATE SET name=EXCLUDED.name,branch=EXCLUDED.branch,
 head=CASE WHEN secret_commit_scans.branch IN ('',EXCLUDED.branch) THEN secret_commit_scans.head ELSE '' END`, r.ID, r.Name, r.Branch); err != nil {
			return err
		}
	}
	rows, err := m.DB.Query(ctx, `DELETE FROM secret_commit_scans WHERE repository_id<>ALL($1) RETURNING repository_id`, ids)
	if err != nil {
		return err
	}
	gone, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range gone {
		if m.Resolve != nil {
			_ = m.Resolve(ctx, alerts.SecretCommitted+":"+id, "The repository was removed")
		}
	}
	rows, err = m.DB.Query(ctx, `SELECT repository_id,name FROM secret_commit_scans WHERE `+commitDue+` ORDER BY wanted DESC,checked_at NULLS FIRST`, m.now().Add(-time.Duration(s.CommitMinutes)*time.Minute))
	if err != nil {
		return err
	}
	due, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ ID, Name string }])
	if err != nil || len(due) == 0 {
		return err
	}
	key, err := m.commitKey(ctx)
	if err != nil {
		return err
	}
	out, err := commitGlobs(s.CommitExclude)
	if err != nil {
		return err
	}
	for _, r := range due {
		if err := m.scanLocked(ctx, s, key, out, r.ID, r.Name); err != nil {
			return err
		}
	}
	return nil
}

// CommitLock is the database lock that holds the scan of a repository to
// one Core: the leading one scans on time, and any when somebody asks.
func CommitLock(repository string) string { return ":wmi.secrets.commits:" + repository }

// scanLocked scans one repository, unless another Core does so now or has
// just done it.
func (m *Module) scanLocked(ctx context.Context, s Settings, key []byte, without []*regexp.Regexp, id, name string) error {
	take := m.LockRepository
	if take == nil {
		take = func(ctx context.Context, key string) (*pgx.Conn, error) {
			return platform.LockConn(ctx, m.DB, key, false)
		}
	}
	lock, err := take(ctx, CommitLock(id))
	if err != nil {
		// It stays due. The others do not wait for it.
		slog.Warn("Secrets: could not take the lock for scanning a repository's commits", "repository", name, "error", err)
		return ctx.Err()
	}
	if lock == nil {
		return nil
	}
	defer lock.Close(context.WithoutCancel(ctx))
	var since string
	err = m.DB.QueryRow(ctx, `SELECT head FROM secret_commit_scans WHERE repository_id=$2 AND `+commitDue, m.now().Add(-time.Duration(s.CommitMinutes)*time.Minute), id).Scan(&since)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return m.scanCommits(ctx, s, key, without, id, name, since)
}

func (m *Module) scanCommits(ctx context.Context, s Settings, key []byte, without []*regexp.Regexp, id, name, since string) error {
	began := m.now()
	if _, err := m.DB.Exec(ctx, `UPDATE secret_commit_scans SET wanted=false WHERE repository_id=$1`, id); err != nil {
		return err
	}
	fresh, found, failed := 0, 0, error(nil)
	read, err := m.Commits.Read(ctx, id, since, s.CommitLimit, func(t CommitText) {
		if failed != nil || slices.ContainsFunc(without, func(re *regexp.Regexp) bool { return re.MatchString(t.Path) }) {
			return
		}
		for _, x := range secretscan.FindAll(t.Body) {
			if !commitWorth(t.Path, t.Body, x, s.CommitEntropy) {
				continue
			}
			if found++; found > commitFindings {
				return
			}
			line := 0
			if n := strings.Count(t.Body[:x.Start], "\n"); n < len(t.Lines) {
				line = t.Lines[n]
			}
			var at *time.Time
			if !t.At.IsZero() {
				at = &t.At
			}
			tag, err := m.DB.Exec(ctx, `INSERT INTO secret_commit_findings(id,repository_id,path,line,kind,fingerprint,commit_id,commit_at,whole,url,found_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT DO NOTHING`,
				platform.ID(), id, commitPlace(t.Path), line, x.Kind, secretscan.Fingerprint(key, x.Kind, t.Body[x.Start:x.End]), t.Commit, at, t.Whole, t.URL, began)
			if err != nil {
				failed = err
				return
			}
			fresh += int(tag.RowsAffected())
		}
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if failed != nil {
		return failed
	}
	if err != nil {
		// What the Git module says names no credential. The next round starts
		// where this one did.
		_, err = m.DB.Exec(ctx, `UPDATE secret_commit_scans SET error=$2,checked_at=$3 WHERE repository_id=$1`, id, clipped(err.Error(), 300), began)
		return err
	}
	partial := read.Partial || found > commitFindings
	if _, err = m.DB.Exec(ctx, `UPDATE secret_commit_scans SET head=$2,error='',checked_at=$3,
 commits=CASE WHEN head=$2 THEN commits ELSE $4 END,partial=CASE WHEN head=$2 THEN partial ELSE $5 END,scanned_at=CASE WHEN head=$2 THEN scanned_at ELSE $3 END WHERE repository_id=$1`, id, read.Head, began, read.Commits, partial); err != nil {
		return err
	}
	return m.alertCommits(ctx, s, id, name, fresh)
}

// commitPlace keeps a path short enough to index, and free of anything that
// looks like a secret itself.
func commitPlace(p string) string {
	if len(p) > commitPath {
		p = "…" + strings.ToValidUTF8(p[len(p)-commitPath:], "")
	}
	return secretscan.Mask(p, false)
}

// alertCommits opens, repeats or closes a repository's alert. fresh is how
// many findings are new.
func (m *Module) alertCommits(ctx context.Context, s Settings, id, name string, fresh int) error {
	if m.Raise == nil || m.Resolve == nil {
		return nil
	}
	var open, critical int
	if err := m.DB.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE kind=ANY($2)) FROM secret_commit_findings f JOIN secret_commit_scans r USING(repository_id) WHERE f.repository_id=$1 AND f.status='open' AND NOT r.excluded`, id, commitCritical).Scan(&open, &critical); err != nil {
		return err
	}
	key := alerts.SecretCommitted + ":" + id
	if open == 0 || !s.Alerts {
		return m.Resolve(ctx, key, "Nothing in the repository's commits needs attention")
	}
	what, level := "1 value that looks", "warning"
	if open > 1 {
		what = fmt.Sprintf("%d values that look", open)
	}
	if critical > 0 {
		level = "critical"
	}
	e := alerts.Event{Key: key, Type: alerts.SecretCommitted, Level: level, ResourceKind: "git_repository", ResourceID: id, ResourceName: name,
		Title: what + " like a secret in " + name, Message: "Commits of the Git repository " + name + " hold them. Rotate each one, because it stays in the history, then mark it under Secrets, Commits."}
	if err := m.Raise(ctx, e); err != nil {
		return err
	}
	if fresh > 0 && fresh < open && m.Remind != nil {
		return m.Remind(ctx, e)
	}
	return nil
}

// ---- the page ------------------------------------------------------------

var _ = platform.AuditSecrets("POST /api/secret-commits/{id}/status", "note")

func (m *Module) registerCommits(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/secret-commits", m.listCommits)
	mux.HandleFunc("POST /api/secret-commits/scan", m.scanCommitsNow)
	mux.HandleFunc("PUT /api/secret-commits/repositories/{id}", m.excludeRepository)
	mux.HandleFunc("POST /api/secret-commits/{id}/status", m.markCommit)
}

func (m *Module) listCommits(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	out, err := m.commitScan(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load what the commit scan found")
		return
	}
	platform.JSON(w, 200, out)
}

const commitColumns = `f.id::text,f.repository_id,r.name,f.path,f.line,f.kind,f.commit_id,f.commit_at,f.whole,f.url,f.status,f.note,f.status_by,f.status_at,f.found_at`

func scanCommitFinding(row pgx.CollectableRow) (x CommitFinding, err error) {
	err = row.Scan(&x.ID, &x.RepositoryID, &x.Repository, &x.Path, &x.Line, &x.Kind, &x.Commit, &x.CommitAt, &x.Whole, &x.URL, &x.Status, &x.Note, &x.StatusBy, &x.StatusAt, &x.FoundAt)
	x.KindLabel = secretscan.Label(x.Kind)
	return x, err
}

func (m *Module) commitScan(ctx context.Context) (CommitScan, error) {
	out := CommitScan{Items: []CommitFinding{}, Repositories: []CommitRepository{}}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return out, err
	}
	out.Enabled = s.CommitScan
	if m.committing.TryLock() {
		m.committing.Unlock()
	} else {
		out.Scanning = true
	}
	rows, err := m.DB.Query(ctx, `SELECT `+commitColumns+` FROM secret_commit_findings f JOIN secret_commit_scans r USING(repository_id) ORDER BY f.status<>'open',f.kind<>ALL($1),f.found_at DESC,r.name,f.path,f.line LIMIT $2`, commitCritical, commitListed+1)
	if err != nil {
		return out, err
	}
	list, err := pgx.CollectRows(rows, scanCommitFinding)
	if err != nil {
		return out, err
	}
	if len(list) > commitListed {
		list, out.More = list[:commitListed], true
	}
	out.Items = append(out.Items, list...)
	rows, err = m.DB.Query(ctx, `SELECT repository_id,name,branch,excluded,head,commits,partial,error,checked_at,scanned_at,(SELECT count(*) FROM secret_commit_findings f WHERE f.repository_id=r.repository_id AND f.status='open') FROM secret_commit_scans r WHERE name<>'' ORDER BY name`)
	if err != nil {
		return out, err
	}
	repos, err := pgx.CollectRows(rows, pgx.RowToStructByPos[CommitRepository])
	out.Repositories = append(out.Repositories, repos...)
	return out, err
}

// CommitScanInput names one repository, or all when empty. Again reads it as
// if it had never been read.
type CommitScanInput struct {
	RepositoryID string `json:"repositoryId"`
	Again        bool   `json:"again"`
}

func (m *Module) scanCommitsNow(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in CommitScanInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read the secrets settings")
		return
	}
	if !s.CommitScan {
		platform.Error(w, 409, "Turn on the scan of commits under Settings first")
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE secret_commit_scans SET wanted=true,head=CASE WHEN $2 THEN '' ELSE head END WHERE ($1='' OR repository_id=$1) AND NOT excluded`, in.RepositoryID, in.Again)
	if err != nil {
		platform.Error(w, 500, "Could not start the scan")
		return
	}
	if in.RepositoryID != "" && tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Repository not found, or left out of the scan")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "secret.commit.scan", or(in.RepositoryID, "all"), "success", map[string]any{"again": in.Again}))
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Hour)
		defer cancel()
		if err := m.ScanCommits(ctx); err != nil {
			slog.WarnContext(ctx, "Secrets: the commit scan did not finish", "error", err)
		}
	}()
	platform.JSON(w, 202, map[string]bool{"started": true})
}

// CommitRepositoryInput leaves a repository out of the scan, or takes it in.
type CommitRepositoryInput struct {
	Excluded bool `json:"excluded"`
}

func (m *Module) excludeRepository(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in CommitRepositoryInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, id, name := r.Context(), r.PathValue("id"), ""
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `UPDATE secret_commit_scans SET excluded=$2 WHERE repository_id=$1 RETURNING name`, id, in.Excluded).Scan(&name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "secret.commit.repository", name, "success", nil, map[string]any{"repositoryId": id, "excluded": in.Excluded})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Repository not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the repository")
		return
	}
	m.afterCommitChange(ctx, id, name)
	m.listCommits(w, r)
}

func (m *Module) afterCommitChange(ctx context.Context, id, name string) {
	s, err := m.settings(ctx, m.DB)
	if err == nil {
		err = m.alertCommits(ctx, s, id, name, 0)
	}
	if err != nil {
		slog.WarnContext(ctx, "Secrets: a repository's alert was not updated", "error", err)
	}
}

// CommitStatusInput marks a finding.
type CommitStatusInput struct {
	Status string `json:"status"`
	Note   string `json:"note"`
}

func (m *Module) markCommit(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in CommitStatusInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !slices.Contains([]string{"open", "rotated", "false_positive", "accepted"}, in.Status) {
		platform.Error(w, 400, "A finding is open, rotated, false_positive or accepted")
		return
	}
	// A note with a secret in it would be one more place to leak from.
	note := secretscan.Mask(strings.TrimSpace(in.Note), false)
	switch {
	case utf8.RuneCountInString(note) > 500:
		platform.Error(w, 400, "Keep the note to 500 characters")
		return
	case in.Status == "accepted" && utf8.RuneCountInString(note) < 5:
		platform.Error(w, 400, "Say in the note why this may stay")
		return
	}
	ctx := r.Context()
	var x CommitFinding
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE secret_commit_findings SET status=$2,note=$3,status_by=$4,status_at=$5 WHERE id::text=$1`, r.PathValue("id"), in.Status, note, platform.CurrentUser(r).Username, m.now())
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		rows, err := tx.Query(ctx, `SELECT `+commitColumns+` FROM secret_commit_findings f JOIN secret_commit_scans r USING(repository_id) WHERE f.id::text=$1`, r.PathValue("id"))
		if err != nil {
			return err
		}
		if x, err = pgx.CollectExactlyOneRow(rows, scanCommitFinding); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "secret.commit.status", x.Repository, "success", nil, map[string]any{"repositoryId": x.RepositoryID, "path": x.Path, "kind": x.Kind, "commit": x.Commit, "line": x.Line, "status": in.Status, "note": note})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Finding not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not mark the finding")
		return
	}
	m.afterCommitChange(ctx, x.RepositoryID, x.Repository)
	platform.JSON(w, 200, x)
}
