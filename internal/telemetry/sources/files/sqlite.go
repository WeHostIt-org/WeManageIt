package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"modernc.org/sqlite"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
	"wemanageit/internal/telemetry/sources/sqlsource"
)

func init() {
	sources.Register(sources.Kind{
		ID:            "sqlite",
		Name:          "SQLite Database",
		Description:   "Query a SQLite database file from an address or a File Sharing share with SQL, read-only, as a table or time series.",
		Caps:          sources.Capabilities{Metrics: true, Tables: true, Annotations: true, Alerting: true},
		QueryLanguage: "sql",
		SecretFields:  sourceutil.AuthSecrets(),
		SettingFields: append(append(locationFields("SQLite database"),
			sources.SettingField{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "For reading the file from an address. At most 30."},
		), sourceutil.AuthSettings()...),
		URLRequired: false,
		New: func(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
			f, err := newFile(cfg, deps)
			if err != nil {
				return nil, err
			}
			return &SQLite{f: f}, nil
		},
	})
}

// SQLite is a SQLite database file data source. The file is copied to a
// private temporary file and opened read-only and immutable; an
// authorizer allows only reading (no ATTACH, no writes, no PRAGMA but
// table_info), so a query cannot reach any other file.
type SQLite struct {
	f *file

	mu   sync.Mutex
	sum  string
	path string
	db   *sql.DB
}

var header = []byte("SQLite format 3\x00")

// authorize allows reading statements only.
func authorize(action sqlite.AuthorizerActionCode, arg1, _, db, _ string) sqlite.AuthorizerReturnCode {
	switch action {
	case sqlite.AuthSelect, sqlite.AuthRead, sqlite.AuthFunction, sqlite.AuthRecursive:
		return sqlite.AuthorizerOK
	case sqlite.AuthPragma:
		if arg1 == "table_info" || arg1 == "table_xinfo" {
			return sqlite.AuthorizerOK
		}
	}
	return sqlite.AuthorizerDeny
}

// conn returns a connection to the current file with the authorizer set.
func (s *SQLite) conn(ctx context.Context) (*sql.Conn, error) {
	b, err := s.f.read(ctx)
	if err != nil {
		return nil, sources.Error(err)
	}
	if !bytes.HasPrefix(b, header) {
		return nil, errors.New("the file is not a SQLite database")
	}
	h := sha256.Sum256(b)
	sum := hex.EncodeToString(h[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil || s.sum != sum {
		s.closeLocked()
		tmp, err := os.CreateTemp("", "wmi-observe-*.db")
		if err != nil {
			return nil, errors.New("the database could not be copied to a temporary file")
		}
		_, werr := tmp.Write(b)
		cerr := tmp.Close()
		if werr != nil || cerr != nil {
			_ = os.Remove(tmp.Name())
			return nil, errors.New("the database could not be copied to a temporary file")
		}
		u := url.URL{Scheme: "file", Path: filepath.ToSlash(tmp.Name()), RawQuery: "mode=ro&immutable=1"}
		if !strings.HasPrefix(u.Path, "/") {
			u.Path = "/" + u.Path
		}
		db, err := sql.Open("sqlite", u.String())
		if err != nil {
			_ = os.Remove(tmp.Name())
			return nil, err
		}
		db.SetMaxOpenConns(2)
		s.db, s.path, s.sum = db, tmp.Name(), sum
	}
	c, err := s.db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("the database could not be opened: %w", err)
	}
	err = c.Raw(func(dc any) error {
		r, ok := dc.(sqlite.AuthorizerRegisterer)
		if !ok {
			return errors.New("the SQLite driver has no authorizer")
		}
		return r.RegisterAuthorizer(authorize)
	})
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func (s *SQLite) closeLocked() {
	if s.db != nil {
		_ = s.db.Close()
		s.db = nil
	}
	if s.path != "" {
		_ = os.Remove(s.path)
		s.path = ""
	}
}

// Close closes the database and removes the temporary copy.
func (s *SQLite) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeLocked()
	return nil
}

// FieldType maps a declared SQLite column type (by affinity).
func FieldType(t string) model.FieldType {
	t = strings.ToUpper(t)
	switch {
	case strings.Contains(t, "INT"), strings.Contains(t, "REAL"), strings.Contains(t, "FLOA"), strings.Contains(t, "DOUB"),
		strings.Contains(t, "NUM"), strings.Contains(t, "DEC"):
		return model.FieldNumber
	case strings.Contains(t, "BOOL"):
		return model.FieldBoolean
	case strings.Contains(t, "DATE"), strings.Contains(t, "TIME"):
		return model.FieldTime
	case strings.Contains(t, "CHAR"), strings.Contains(t, "CLOB"), strings.Contains(t, "TEXT"):
		return model.FieldString
	}
	return model.FieldOther
}

func (s *SQLite) fetch(ctx context.Context, query string, args ...any) (*sqlsource.Result, error) {
	c, err := s.conn(ctx)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(ctx, sqlsource.QueryTimeout)
	defer cancel()
	res, err := sqlsource.Fetch(ctx, c, query, FieldType, nil, args...)
	if err != nil {
		return nil, cleanError(err)
	}
	// Columns without a declared type (expressions) take the type of
	// their values.
	for i, col := range res.Columns {
		if col.Type != model.FieldOther {
			continue
		}
		for _, r := range res.Rows {
			switch r[i].(type) {
			case int64, float64:
				res.Columns[i].Type = model.FieldNumber
			case string:
				res.Columns[i].Type = model.FieldString
			case nil:
				continue
			}
			break
		}
	}
	return res, nil
}

// cleanError keeps SQLite's message and drops the temporary file's path.
func cleanError(err error) error {
	msg := err.Error()
	if strings.Contains(msg, "not authorized") {
		return errors.New("only reading statements are allowed (SELECT and WITH); ATTACH, PRAGMA and changes are refused")
	}
	if i := strings.Index(msg, os.TempDir()); i >= 0 {
		msg = msg[:i] + "(the database)"
	}
	return errors.New(msg)
}

// normalize accepts imported plugin targets: rawQueryText (or queryText)
// as the SQL and queryType "time series" as the time series format.
func normalize(q sources.Query) (sources.Query, error) {
	var m map[string]any
	if err := sourceutil.Decode(q, &m); err != nil || m == nil {
		return q, err
	}
	if _, ok := m["rawSql"]; ok {
		return q, nil
	}
	sql, ok := m["rawQueryText"].(string)
	if !ok {
		sql, ok = m["queryText"].(string)
	}
	if !ok {
		return q, nil
	}
	m["rawSql"] = sql
	if _, ok := m["format"]; !ok {
		m["format"] = sqlsource.FormatTable
		if qt, _ := m["queryType"].(string); qt == "time series" {
			m["format"] = sqlsource.FormatTimeSeries
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return q, err
	}
	q.Raw = b
	return q, nil
}

// Query runs every visible target's SQL.
func (s *SQLite) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	qs := make([]sources.Query, len(req.Queries))
	for i, q := range req.Queries {
		nq, err := normalize(q)
		if err != nil {
			return nil, err
		}
		qs[i] = nq
	}
	req.Queries = qs
	return sqlsource.Run(ctx, sqlsource.SQLite, req, func(ctx context.Context, query string) (*sqlsource.Result, error) {
		return s.fetch(ctx, query)
	})
}

// Metadata lists tables and views (tables) and a table's columns
// (columns, Params["table"]).
func (s *SQLite) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	var res *sqlsource.Result
	var err error
	switch req.What {
	case "tables":
		res, err = s.fetch(ctx, `SELECT name FROM sqlite_master WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	case "columns":
		res, err = s.fetch(ctx, `SELECT name FROM pragma_table_info(?) ORDER BY cid`, req.Params["table"])
	default:
		return nil, fmt.Errorf("a SQLite database has no %q metadata; ask for tables or columns", req.What)
	}
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(res.Rows))
	for _, r := range res.Rows {
		names = append(names, sqlsource.Text(r[0]))
	}
	return sqlsource.Filter(names, req.Search), nil
}

// Health reads the file again and runs SELECT 1.
func (s *SQLite) Health(ctx context.Context) error {
	s.f.mu.Lock()
	s.f.data = nil
	s.f.mu.Unlock()
	_, err := s.fetch(ctx, "SELECT 1")
	return err
}
