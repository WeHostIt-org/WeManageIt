package actions

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// SQL results and inputs as files of the workspace's storage. A script
// that has a comment such as
//
//	-- s3 prefix=exports format=csv name=orders-{date}
//
// writes every row its last query returns to a file, and returns a
// reference to it. An input declared as a file ("-- $1 orders (file)") is
// read from the storage and bound as text: JSON for a CSV, JSON or JSON
// Lines file.

// ObjectFiles are the files of a workspace's storage that a run uses.
type ObjectFiles interface {
	Get(ctx context.Context, key string) (io.ReadCloser, int64, error)
	Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error
}

const (
	// sqlFileInput and sqlFileText limit a file given to a statement, as
	// it is stored and as the text it becomes.
	sqlFileInput = 64 << 20
	sqlFileText  = 256 << 20
	// sqlFileShown is how many rows the log shows of a result that goes to
	// a file.
	sqlFileShown = 20
)

// sqlFileOutput limits a result's file. It is the storage's own limit.
var sqlFileOutput int64 = 512 << 20

var (
	fileComment = regexp.MustCompile(`(?m)^[ \t]*--[ \t]*s3((?:[ \t]+[a-z]+=\S*)*)[ \t]*\r?$`)
	fileFormats = map[string]string{"json": "application/json", "jsonl": "application/x-ndjson", "csv": "text/csv; charset=utf-8"}
)

// resultFile is where a script's comment asks for its result. ok is false
// when it asks for none.
func resultFile(script, job string, now time.Time) (key, format string, ok bool, err error) {
	c := fileComment.FindStringSubmatch(script)
	if c == nil {
		return "", "", false, nil
	}
	prefix, name := "results", "{run}"
	format = "json"
	for _, option := range strings.Fields(c[1]) {
		k, v, _ := strings.Cut(option, "=")
		switch k {
		case "prefix":
			prefix = v
		case "format":
			format = strings.ToLower(v)
		case "name":
			name = v
		default:
			return "", "", true, fmt.Errorf("-- s3 takes prefix=, name= and format=, not %s=", k)
		}
	}
	if format == "parquet" {
		return "", "", true, errors.New("SQL results are written as json, jsonl or csv; a DuckDB script writes Parquet with COPY … TO")
	}
	if fileFormats[format] == "" {
		return "", "", true, errors.New("-- s3 format= is json, jsonl or csv")
	}
	now = now.UTC()
	name = strings.NewReplacer("{run}", job, "{date}", now.Format("2006-01-02"), "{time}", now.Format("150405")).Replace(name)
	if name = strings.TrimSuffix(name, "."+format); name == "" {
		return "", "", true, errors.New("-- s3 name= is empty")
	}
	return strings.Trim(strings.Trim(prefix, "/")+"/"+strings.Trim(name, "/")+"."+format, "/"), format, true, nil
}

// How a column's values are written as JSON.
type columnKind int

const (
	textColumn columnKind = iota
	numberColumn
	boolColumn
	jsonColumn
)

// kindOf reads a column's kind from its type's name in any database.
func kindOf(name string) columnKind {
	name = strings.TrimPrefix(strings.ToUpper(name), "UNSIGNED ")
	name, _, _ = strings.Cut(name, "(")
	switch name {
	case "INT", "INTEGER", "TINYINT", "SMALLINT", "MEDIUMINT", "BIGINT", "INT2", "INT4", "INT8", "INT64", "OID", "YEAR", "FIXED",
		"FLOAT", "FLOAT4", "FLOAT8", "FLOAT64", "DOUBLE", "REAL", "DECIMAL", "NUMERIC", "BIGNUMERIC", "NUMBER", "MONEY", "SMALLMONEY", "IBFLOAT", "IBDOUBLE":
		return numberColumn
	case "BOOL", "BOOLEAN", "BIT":
		return boolColumn
	case "JSON", "JSONB", "VARIANT", "OBJECT", "ARRAY", "RECORD", "STRUCT":
		return jsonColumn
	}
	return textColumn
}

// rowFile writes a result's rows to a file on disk while they arrive. A
// nil one writes nothing.
type rowFile struct {
	format string
	file   *os.File
	out    *bufio.Writer
	csv    *csv.Writer
	names  [][]byte
	kinds  []columnKind
	rows   int64
	bytes  int64
}

func newRowFile(format string) (*rowFile, error) {
	f, err := os.CreateTemp("", "wmi-sql-*")
	if err != nil {
		return nil, err
	}
	return &rowFile{format: format, file: f}, nil
}

func (f *rowFile) Close() {
	if f != nil {
		f.file.Close()
		os.Remove(f.file.Name())
	}
}

// Write counts what goes to the file and stops at its limit.
func (f *rowFile) Write(p []byte) (int, error) {
	if f.bytes += int64(len(p)); f.bytes > sqlFileOutput {
		return 0, fmt.Errorf("the result is larger than %d MiB, the most a file holds; select less, or in parts", sqlFileOutput>>20)
	}
	return f.file.Write(p)
}

// keep is how many of a result's rows stay in memory.
func (f *rowFile) keep() int {
	if f == nil {
		return maxRows
	}
	return sqlFileShown
}

// start begins a result. The file holds the script's last one, so what an
// earlier one wrote is dropped.
func (f *rowFile) start(columns []string, kinds []columnKind) error {
	if f == nil || len(columns) == 0 {
		return nil
	}
	if err := f.file.Truncate(0); err != nil {
		return err
	}
	if _, err := f.file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	f.rows, f.bytes, f.kinds, f.names = 0, 0, kinds, nil
	f.out = bufio.NewWriterSize(f, 64<<10)
	switch f.format {
	case "csv":
		f.csv = csv.NewWriter(f.out)
		return f.csv.Write(columns)
	case "json":
		_, _ = f.out.WriteString("[")
	}
	for _, c := range columns {
		name, _ := json.Marshal(c)
		f.names = append(f.names, name)
	}
	return nil
}

// row writes one row. null says which of its cells have no value.
func (f *rowFile) row(cells []string, null []bool) error {
	if f == nil {
		return nil
	}
	f.rows++
	if f.format == "csv" {
		row := make([]string, len(cells))
		for i, c := range cells {
			if !null[i] {
				row[i] = c
			}
		}
		return f.csv.Write(row)
	}
	if f.format == "json" {
		if f.rows > 1 {
			_ = f.out.WriteByte(',')
		}
		_ = f.out.WriteByte('\n')
	}
	_ = f.out.WriteByte('{')
	for i, c := range cells {
		if i > 0 {
			_ = f.out.WriteByte(',')
		}
		_, _ = f.out.Write(f.names[i])
		_ = f.out.WriteByte(':')
		if null[i] {
			_, _ = f.out.WriteString("null")
			continue
		}
		_, _ = f.out.Write(jsonCell(c, f.kinds[i]))
	}
	err := f.out.WriteByte('}')
	if f.format == "jsonl" {
		err = f.out.WriteByte('\n')
	}
	return err
}

func jsonCell(c string, kind columnKind) []byte {
	raw := []byte(c)
	switch kind {
	case numberColumn:
		if c != "" && (c[0] == '-' || c[0] >= '0' && c[0] <= '9') && json.Valid(raw) {
			return raw
		}
	case boolColumn:
		switch strings.ToLower(c) {
		case "t", "true", "1":
			return []byte("true")
		case "f", "false", "0":
			return []byte("false")
		}
	case jsonColumn:
		if json.Valid(raw) {
			var b bytes.Buffer
			_ = json.Compact(&b, raw)
			return b.Bytes()
		}
	}
	out, _ := json.Marshal(c)
	return out
}

// finish completes the file and goes back to its start.
func (f *rowFile) finish() error {
	if f.out == nil {
		return errors.New("The script returned no rows to write to a file: end it with a SELECT")
	}
	if f.csv != nil {
		f.csv.Flush()
		if err := f.csv.Error(); err != nil {
			return err
		}
	}
	if f.format == "json" {
		if f.rows > 0 {
			_ = f.out.WriteByte('\n')
		}
		_, _ = f.out.WriteString("]\n")
	}
	if err := f.out.Flush(); err != nil {
		return err
	}
	_, err := f.file.Seek(0, io.SeekStart)
	return err
}

// files opens the storage of a run's workspace.
func (m *Module) files(ctx context.Context, p payload, write bool) (ObjectFiles, error) {
	if m.Files == nil {
		return nil, errors.New("Workspace storage is not available")
	}
	return m.Files(ctx, m.runWorkspace(ctx, p), p.UserID, p.Job, write)
}

// fileArguments replaces file references among a statement's parameters
// with what the files hold.
func (m *Module) fileArguments(ctx context.Context, p payload, args []any, out io.Writer) error {
	var files ObjectFiles
	for i, a := range args {
		ref, _ := a.(map[string]any)
		key, _ := ref["s3"].(string)
		if key == "" {
			continue
		}
		if files == nil {
			var err error
			if files, err = m.files(ctx, p, false); err != nil {
				return err
			}
		}
		text, err := fileText(ctx, files, key)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		fmt.Fprintf(out, "Read %s for $%d\n", key, i+1)
		args[i] = text
	}
	return nil
}

func fileText(ctx context.Context, files ObjectFiles, key string) (string, error) {
	kind := strings.ToLower(path.Ext(key))
	if kind == ".parquet" {
		return "", errors.New("databases cannot take a Parquet file as a parameter; read it with a DuckDB script")
	}
	body, size, err := files.Get(ctx, key)
	if err != nil {
		return "", err
	}
	defer body.Close()
	tooLarge := fmt.Errorf("files given to SQL are at most %d MiB; read larger ones with a DuckDB script", sqlFileInput>>20)
	if size > sqlFileInput {
		return "", tooLarge
	}
	raw, err := io.ReadAll(io.LimitReader(body, sqlFileInput+1))
	if err != nil {
		return "", err
	}
	if len(raw) > sqlFileInput {
		return "", tooLarge
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(raw) {
		return "", errors.New("the file is not UTF-8 text")
	}
	switch kind {
	case ".json":
		if !json.Valid(raw) {
			return "", errors.New("the file is not valid JSON")
		}
	case ".jsonl", ".ndjson":
		return linesJSON(raw)
	case ".csv":
		return csvJSON(raw, ',')
	case ".tsv":
		return csvJSON(raw, '\t')
	}
	return string(raw), nil
}

// linesJSON makes one array of a file with a JSON value on each line.
func linesJSON(raw []byte) (string, error) {
	var b strings.Builder
	b.Grow(len(raw) + 2)
	b.WriteByte('[')
	first := true
	for n := 1; len(raw) > 0; n++ {
		var line []byte
		line, raw, _ = bytes.Cut(raw, []byte("\n"))
		if line = bytes.TrimSpace(line); len(line) == 0 {
			continue
		}
		if !json.Valid(line) {
			return "", fmt.Errorf("line %d is not valid JSON", n)
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		b.Write(line)
	}
	b.WriteByte(']')
	return b.String(), nil
}

// csvJSON makes an array of objects of a CSV file, named by its first
// line. Values stay texts, which the database casts; empty ones are null.
func csvJSON(raw []byte, comma rune) (string, error) {
	r := csv.NewReader(bytes.NewReader(raw))
	r.Comma, r.ReuseRecord = comma, true
	header, err := r.Read()
	if err == io.EOF {
		return "[]", nil
	}
	if err != nil {
		return "", err
	}
	names := make([][]byte, len(header))
	for i, h := range header {
		names[i], _ = json.Marshal(strings.TrimSpace(h))
	}
	var b strings.Builder
	b.WriteByte('[')
	for n := 0; ; n++ {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if n > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('{')
		for i, v := range row {
			if i > 0 {
				b.WriteByte(',')
			}
			b.Write(names[i])
			b.WriteByte(':')
			if v == "" {
				b.WriteString("null")
				continue
			}
			text, _ := json.Marshal(v)
			b.Write(text)
		}
		b.WriteByte('}')
		if b.Len() > sqlFileText {
			return "", errors.New("the file has too many rows for one parameter; read it with a DuckDB script")
		}
	}
	b.WriteByte(']')
	return b.String(), nil
}
