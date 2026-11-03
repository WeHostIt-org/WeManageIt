package costs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

var publish = live.Publish

// Limits on what a plugin sends.
const (
	maxPageLines  = 1000
	maxPageBytes  = 4 << 20
	maxPages      = 200
	maxLabels     = 32
	maxLabelValue = 256
	// failingFor is how long a source fails before it raises an alert.
	failingFor = 24 * time.Hour
)

// contributed is one page a plugin's contributes.costs handler returns.
type contributed struct {
	Lines  []contributedLine `json:"lines"`
	Cursor *string           `json:"cursor"`
	Months []struct {
		Month  string `json:"month"`
		Closed bool   `json:"closed"`
		Source string `json:"source"`
	} `json:"months"`
}

type contributedRef struct {
	Provider   string `json:"provider"`
	Connection string `json:"connection"`
	Scope      string `json:"scope"`
	Kind       string `json:"kind"`
	ID         string `json:"id"`
}

type contributedMoney struct {
	Amount   json.RawMessage `json:"amount"`
	Currency string          `json:"currency"`
}

type contributedLine struct {
	ID     string          `json:"id"`
	Ref    *contributedRef `json:"ref"`
	Scope  string          `json:"scope"`
	Month  string          `json:"month"`
	Period *struct {
		Start string `json:"start"`
		End   string `json:"end"`
	} `json:"period"`
	Amount      contributedMoney  `json:"amount"`
	Tax         *contributedMoney `json:"tax"`
	Kind        string            `json:"kind"`
	Source      string            `json:"source"`
	Service     string            `json:"service"`
	Description string            `json:"description"`
	Labels      map[string]string `json:"labels"`
	Invoice     string            `json:"invoice"`
}

// line is a validated cost line, ready to store.
type line struct {
	Key                      string
	Month                    time.Time
	PeriodStart, PeriodEnd   *time.Time
	Kind, Origin             string
	Provider, RefKind, RefID string
	Scope, Service, Desc     string
	Amount                   int64
	Currency                 string
	Tax                      *int64
	Labels                   map[string]string
	Invoice                  string
}

func amountOf(raw json.RawMessage) (int64, error) {
	s := strings.Trim(string(raw), `"`)
	return parseMicros(s)
}

func clipText(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// validLine checks one contributed line for the month asked for and the
// connection that answered: the amount parses, the currency is ISO 4217,
// the ref names the calling connection and the plugin's provider.
func validLine(c contributedLine, month, conn string) (line, error) {
	l := line{Kind: c.Kind, Origin: c.Source, Scope: clipText(c.Scope, 200), Service: clipText(c.Service, 64),
		Desc: clipText(c.Description, 300), Invoice: clipText(c.Invoice, 100), Labels: map[string]string{}}
	if c.Month != month {
		return l, fmt.Errorf("month %q is not %s", c.Month, month)
	}
	l.Month, _ = time.Parse("2006-01", month)
	switch l.Kind {
	case "actual", "estimate", "forecast":
	default:
		return l, fmt.Errorf("kind %q", l.Kind)
	}
	switch l.Origin {
	case "invoice", "usage", "pricing", "manual":
	default:
		return l, fmt.Errorf("source %q", l.Origin)
	}
	var err error
	if l.Amount, err = amountOf(c.Amount.Amount); err != nil {
		return l, errors.New("amount " + err.Error())
	}
	if l.Currency = strings.ToUpper(c.Amount.Currency); !currencyCode.MatchString(l.Currency) {
		return l, fmt.Errorf("currency %q", c.Amount.Currency)
	}
	if c.Tax != nil {
		t, err := amountOf(c.Tax.Amount)
		if err != nil || !strings.EqualFold(c.Tax.Currency, l.Currency) {
			return l, errors.New("tax is not an amount in the line's currency")
		}
		l.Tax = &t
	}
	if c.Period != nil {
		s, err1 := time.Parse(time.RFC3339, c.Period.Start)
		e, err2 := time.Parse(time.RFC3339, c.Period.End)
		if err1 != nil || err2 != nil || e.Before(s) {
			return l, errors.New("period is not two RFC 3339 times in order")
		}
		l.PeriodStart, l.PeriodEnd = &s, &e
	}
	if c.Ref != nil {
		if c.Ref.Connection != conn && !(conn == "" && c.Ref.Connection == "default") {
			return l, errors.New("ref names another connection")
		}
		prov, kind := c.Ref.Provider, c.Ref.Kind
		if prov == "" || !strings.HasPrefix(kind, prov+":") || len(kind) > 100 || c.Ref.ID == "" || len(c.Ref.ID) > 300 {
			return l, errors.New("ref kind is not <provider>:<kind> with an id")
		}
		l.Provider, l.RefKind, l.RefID = prov, kind, c.Ref.ID
	}
	n := 0
	for k, v := range c.Labels {
		if n == maxLabels {
			break
		}
		l.Labels[clipText(k, 64)] = clipText(v, maxLabelValue)
		n++
	}
	if c.ID != "" {
		l.Key = "id:" + clipText(c.ID, 200)
	} else {
		h := sha256.New()
		period := ""
		if l.PeriodStart != nil {
			period = l.PeriodStart.Format(time.RFC3339) + "/" + l.PeriodEnd.Format(time.RFC3339)
		}
		for _, s := range []string{month, l.Kind, l.Origin, l.RefKind, l.RefID, l.Scope, l.Service, l.Invoice, l.Desc, period} {
			h.Write([]byte(s))
			h.Write([]byte{0})
		}
		l.Key = "h:" + hex.EncodeToString(h.Sum(nil))[:32]
	}
	return l, nil
}

// pollSources reads every plugin source that is due; it reports whether
// anything changed.
func (m *Module) pollSources(ctx context.Context) bool {
	if m.Sources == nil || m.Lines == nil {
		return false
	}
	list, err := m.Sources(ctx)
	if err != nil {
		return false
	}
	seen := map[string]bool{"manual": true}
	changed := false
	for _, s := range list {
		id := "plugin:" + s.Plugin + ":" + s.Connection
		seen[id] = true
		if _, err := m.DB.Exec(ctx, `INSERT INTO cost_sources(id,kind,plugin,connection,label,every_seconds,history) VALUES($1,'plugin',$2,$3,$4,$5,$6)
ON CONFLICT(id) DO UPDATE SET label=$4,every_seconds=$5,history=$6,state='active'`, id, s.Plugin, s.Connection, s.Label, int(s.Every.Seconds()), s.Months); err != nil {
			continue
		}
		var last *time.Time
		_ = m.DB.QueryRow(ctx, `SELECT last_run FROM cost_sources WHERE id=$1`, id).Scan(&last)
		if last != nil && m.now().Sub(*last) < s.Every {
			continue
		}
		if err := m.ReadSource(ctx, id); err == nil {
			changed = true
		}
	}
	// A plugin connection that is gone keeps its lines, marked removed.
	if tag, err := m.DB.Exec(ctx, `UPDATE cost_sources SET state='removed' WHERE kind='plugin' AND state='active' AND NOT (id = ANY($1))`, keys(seen)); err == nil && tag.RowsAffected() > 0 {
		changed = true
	}
	return changed
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// ReadSource reads a plugin source now: the current and previous month,
// any month the plugin lists as open, and on the first read its history.
func (m *Module) ReadSource(ctx context.Context, id string) error {
	m.mu.Lock()
	if m.running[id] {
		m.mu.Unlock()
		return errors.New("This source is being read")
	}
	m.running[id] = true
	m.mu.Unlock()
	defer func() { m.mu.Lock(); delete(m.running, id); m.mu.Unlock() }()

	var plugin, conn, label string
	var history int
	var lastOK *time.Time
	var months []byte
	err := m.DB.QueryRow(ctx, `SELECT plugin,connection,label,history,last_ok,months FROM cost_sources WHERE id=$1 AND kind='plugin'`, id).
		Scan(&plugin, &conn, &label, &history, &lastOK, &months)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("No such cost source")
	}
	if err != nil {
		return err
	}
	now := m.now()
	this := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	want := map[string]bool{this.Format("2006-01"): true, this.AddDate(0, -1, 0).Format("2006-01"): true}
	if lastOK == nil {
		for i := 0; i < history; i++ {
			want[this.AddDate(0, -i, 0).Format("2006-01")] = true
		}
	}
	var listed []struct {
		Month  string `json:"month"`
		Closed bool   `json:"closed"`
		Source string `json:"source"`
	}
	_ = json.Unmarshal(months, &listed)
	for _, x := range listed {
		if !x.Closed {
			want[x.Month] = true
		}
	}
	var failures []string
	invalid := 0
	var latest []byte
	for month := range want {
		n, ms, err := m.readMonth(ctx, id, plugin, conn, month)
		invalid += n
		if err != nil {
			failures = append(failures, month+": "+err.Error())
			continue
		}
		if month == this.Format("2006-01") && len(ms) > 0 {
			latest = ms
		}
	}
	if err := m.attribute(ctx, id); err != nil {
		failures = append(failures, "attribution: "+err.Error())
	}
	if len(failures) > 0 {
		msg := clipText(strings.Join(failures, "; "), 500)
		_, _ = m.DB.Exec(ctx, `UPDATE cost_sources SET last_run=now(),error=$2,invalid=$3,failing_since=COALESCE(failing_since,now()) WHERE id=$1`, id, msg, invalid)
		var since time.Time
		if m.DB.QueryRow(ctx, `SELECT failing_since FROM cost_sources WHERE id=$1`, id).Scan(&since) == nil && now.Sub(since) >= failingFor && m.Raise != nil {
			_ = m.Raise(ctx, alerts.Event{Key: "cost_source:" + id, Type: alerts.CostBudget, Level: "warning",
				Title: "Cost data from " + label + " is out of date", Message: "Reading cost data from " + label + " has failed for a day: " + msg,
				Details: map[string]string{"source": label}})
		}
		return errors.New(msg)
	}
	if latest == nil {
		latest = months
	}
	_, err = m.DB.Exec(ctx, `UPDATE cost_sources SET last_run=now(),last_ok=now(),error='',invalid=$2,failing_since=NULL,months=$3 WHERE id=$1`, id, invalid, latest)
	if m.Resolve != nil {
		_ = m.Resolve(ctx, "cost_source:"+id, "Cost data from "+label+" is read again")
	}
	return err
}

// readMonth reads every page of one month and replaces the month's lines
// in one transaction, so a failed read changes nothing. It returns how
// many lines were dropped as invalid and the months the plugin listed.
func (m *Module) readMonth(ctx context.Context, id, plugin, conn, month string) (int, []byte, error) {
	var lines []line
	invalid := 0
	cursor := ""
	var months []byte
	for page := 0; ; page++ {
		if page == maxPages {
			return invalid, nil, fmt.Errorf("more than %d pages", maxPages)
		}
		raw, err := m.Lines(ctx, plugin, conn, month, cursor)
		if err != nil {
			return invalid, nil, err
		}
		if len(raw) > maxPageBytes {
			return invalid, nil, errors.New("a page is larger than 4 MB")
		}
		var c contributed
		if err := json.Unmarshal(raw, &c); err != nil {
			return invalid, nil, errors.New("the answer is not a cost page")
		}
		if len(c.Lines) > maxPageLines {
			return invalid, nil, fmt.Errorf("a page has more than %d lines", maxPageLines)
		}
		for _, cl := range c.Lines {
			l, err := validLine(cl, month, conn)
			if err != nil {
				invalid++
				continue
			}
			lines = append(lines, l)
		}
		if page == 0 && c.Months != nil {
			months, _ = json.Marshal(c.Months)
		}
		if c.Cursor == nil || *c.Cursor == "" {
			break
		}
		cursor = *c.Cursor
	}
	return invalid, months, m.storeMonth(ctx, id, month, lines)
}

// storeMonth replaces a source's lines of a month: lines read again keep
// their ID (and so their attribution), lines no longer sent go, since the
// provider no longer reports them. An invoice for a scope supersedes that
// scope's estimates.
func (m *Module) storeMonth(ctx context.Context, id, month string, lines []line) error {
	start, err := time.Parse("2006-01", month)
	if err != nil {
		return err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	keep := make([]string, 0, len(lines))
	seen := map[string]bool{}
	for _, l := range lines {
		if seen[l.Key] {
			continue
		}
		seen[l.Key] = true
		keep = append(keep, l.Key)
		labels, _ := json.Marshal(l.Labels)
		var tax any
		if l.Tax != nil {
			tax = decimal(*l.Tax)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO cost_lines(id,source_id,line_key,month,period_start,period_end,kind,origin,provider,ref_kind,ref_id,scope,service,description,amount,currency,tax,labels,invoice)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
ON CONFLICT(source_id,line_key) DO UPDATE SET month=$4,period_start=$5,period_end=$6,kind=$7,origin=$8,provider=$9,ref_kind=$10,ref_id=$11,scope=$12,service=$13,description=$14,
 amount=$15,currency=$16,tax=$17,labels=$18,invoice=$19,fetched_at=now()`,
			platform.ID(), id, l.Key, start, l.PeriodStart, l.PeriodEnd, l.Kind, l.Origin, l.Provider, l.RefKind, l.RefID, l.Scope, l.Service, l.Desc,
			decimal(l.Amount), l.Currency, tax, labels, l.Invoice); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM cost_lines WHERE source_id=$1 AND month=$2 AND NOT (line_key = ANY($3))`, id, start, keep); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE cost_lines l SET superseded = (l.kind='estimate' AND EXISTS(
 SELECT 1 FROM cost_lines a WHERE a.source_id=l.source_id AND a.month=l.month AND a.scope=l.scope AND a.kind='actual'))
WHERE l.source_id=$1 AND l.month=$2`, id, start); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// attribute ties a source's lines to Servers through the inventory: the
// asset the line's ref names (the inventory keys plugin assets
// <plugin>:<type>:<connection>/<id>), followed to the Server asset it is
// merged with, else one runs-on, stores-on or routes-to edge to one. An
// assignment made by hand wins. Lines without a ref are account lines.
func (m *Module) attribute(ctx context.Context, id string) error {
	var plugin, conn string
	if err := m.DB.QueryRow(ctx, `SELECT plugin,connection FROM cost_sources WHERE id=$1`, id).Scan(&plugin, &conn); err != nil {
		return err
	}
	if _, err := m.DB.Exec(ctx, `UPDATE cost_lines SET server_id=NULL,asset_key='',attributed='account' WHERE source_id=$1 AND ref_kind=''`, id); err != nil {
		return err
	}
	_, err := m.DB.Exec(ctx, `
WITH l AS (
 SELECT id, ref_kind, ref_id, $2 || ':' || split_part(ref_kind, ':', 2) || ':' || $3 || '/' || ref_id AS key FROM cost_lines WHERE source_id=$1 AND ref_kind<>''
), a AS (
 SELECT l.id, l.key, x.id AS asset, COALESCE(x.merged_into, x.id) AS root FROM l LEFT JOIN inventory_assets x ON x.key=l.key AND x.state<>'removed'
), direct AS (
 SELECT a.id, (SELECT s.perm_id FROM inventory_assets s WHERE s.kind='server' AND s.perm_kind='server' AND s.state<>'removed'
   AND (s.id=a.root OR s.merged_into=a.root OR s.id=(SELECT merged_into FROM inventory_assets WHERE id=a.root)) LIMIT 1) AS server
 FROM a
), edge AS (
 SELECT a.id, (SELECT s.perm_id FROM inventory_edges e JOIN inventory_assets t ON t.id=e.to_id
   JOIN inventory_assets s ON s.kind='server' AND s.perm_kind='server' AND s.state<>'removed' AND (s.id=COALESCE(t.merged_into,t.id) OR s.merged_into=COALESCE(t.merged_into,t.id))
   WHERE e.from_id IN (a.asset, a.root) AND e.state='active' AND e.type IN ('runs-on','stores-on','routes-to') LIMIT 1) AS server
 FROM a
)
UPDATE cost_lines c SET
 asset_key = CASE WHEN a.asset IS NULL THEN '' ELSE a.key END,
 server_id = COALESCE(m.server_id, d.server::uuid, e.server::uuid),
 attributed = CASE WHEN m.server_id IS NOT NULL THEN 'assigned' WHEN d.server IS NOT NULL THEN 'asset' WHEN e.server IS NOT NULL THEN 'edge' ELSE 'unattached' END
FROM a JOIN direct d ON d.id=a.id JOIN edge e ON e.id=a.id JOIN cost_lines c2 ON c2.id=a.id
LEFT JOIN cost_assignments m ON m.ref_kind=c2.ref_kind AND m.ref_id=c2.ref_id
WHERE c.id=a.id`, id, plugin, conn)
	return err
}

// Reattribute ties every plugin source's lines to Servers again, after
// the inventory changed or an assignment was made.
func (m *Module) Reattribute(ctx context.Context) error {
	rows, err := m.DB.Query(ctx, `SELECT id FROM cost_sources WHERE kind='plugin'`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if err := m.attribute(ctx, id); err != nil {
			return err
		}
	}
	return nil
}
