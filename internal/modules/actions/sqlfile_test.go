package actions

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type memoryFiles map[string]string

func (f memoryFiles) Get(_ context.Context, key string) (io.ReadCloser, int64, error) {
	return io.NopCloser(strings.NewReader(f[key])), int64(len(f[key])), nil
}
func (f memoryFiles) Put(_ context.Context, key string, body io.Reader, _ int64, _ string) error {
	raw, err := io.ReadAll(body)
	f[key] = string(raw)
	return err
}

func TestResultFile(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	for script, want := range map[string]string{
		"SELECT 1":                             "",
		"-- s3 buckets hold these\nSELECT 1":   "",
		"-- s3\nSELECT 1":                      "results/job.json",
		"-- s3 prefix=a/b/ format=csv\r\nx":    "a/b/job.csv",
		"-- s3 name=o-{date}-{time} prefix=\n": "o-2026-03-04-050607.json",
		"-- s3 name=x.jsonl format=jsonl":      "results/x.jsonl",
		"-- s3 format=parquet":                 "DuckDB",
		"-- s3 format=xls":                     "json, jsonl or csv",
		"-- s3 folder=x":                       "not folder=",
	} {
		key, _, _, err := resultFile(script, "job", now)
		if err != nil {
			key = err.Error()
			if !strings.Contains(key, want) {
				t.Errorf("%q: %s", script, key)
			}
			continue
		}
		if key != want {
			t.Errorf("%q: %q, not %q", script, key, want)
		}
	}
}

func written(t *testing.T, format string, fill func(*rowFile) error) string {
	t.Helper()
	f, err := newRowFile(format)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = fill(f); err == nil {
		err = f.finish()
	}
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(f.file)
	if int64(len(raw)) != f.bytes {
		t.Fatalf("%d bytes, counted %d", len(raw), f.bytes)
	}
	return string(raw)
}

func TestRowFile(t *testing.T) {
	fill := func(f *rowFile) error {
		// An earlier result is dropped.
		_ = f.start([]string{"old"}, []columnKind{textColumn})
		_ = f.row([]string{"old"}, []bool{false})
		_ = f.start([]string{"n", "ok", "doc", `na"me`}, []columnKind{numberColumn, boolColumn, jsonColumn, textColumn})
		_ = f.row([]string{"1.50", "t", `{"a": [1]}`, "x,\"y\"\n"}, []bool{false, false, false, false})
		return f.row([]string{"NaN", "NULL", "not json", ""}, []bool{false, true, false, false})
	}
	want := map[string]string{
		"json":  "[\n" + `{"n":1.50,"ok":true,"doc":{"a":[1]},"na\"me":"x,\"y\"\n"},` + "\n" + `{"n":"NaN","ok":null,"doc":"not json","na\"me":""}` + "\n]\n",
		"jsonl": `{"n":1.50,"ok":true,"doc":{"a":[1]},"na\"me":"x,\"y\"\n"}` + "\n" + `{"n":"NaN","ok":null,"doc":"not json","na\"me":""}` + "\n",
		"csv":   "n,ok,doc,\"na\"\"me\"\n1.50,t,\"{\"\"a\"\": [1]}\",\"x,\"\"y\"\"\n\"\nNaN,,not json,\n",
	}
	for format, text := range want {
		if got := written(t, format, fill); got != text {
			t.Errorf("%s:\n%s\nnot\n%s", format, got, text)
		}
	}
	if got := written(t, "json", func(f *rowFile) error { return f.start([]string{"a"}, []columnKind{textColumn}) }); got != "[]\n" {
		t.Errorf("no rows: %q", got)
	}

	defer func(n int64) { sqlFileOutput = n }(sqlFileOutput)
	sqlFileOutput = 100 << 10
	f, _ := newRowFile("csv")
	defer f.Close()
	err := f.start([]string{"a"}, []columnKind{textColumn})
	for i := 0; i < 10000 && err == nil; i++ {
		err = f.row([]string{strings.Repeat("x", 100)}, []bool{false})
	}
	if err == nil || !strings.Contains(err.Error(), "the most a file holds") {
		t.Errorf("a result that is too large: %v", err)
	}
}

func TestFileText(t *testing.T) {
	files := memoryFiles{
		"a.csv": "\xef\xbb\xbfid, name\n1,\"a \"\"b\"\"\"\n2,\n", "b.tsv": "id\tx\n1\ta,b\n", "c.jsonl": "{\"a\":1}\n\n[2]\n", "d.json": `{"a":1}`, "e.txt": "hello",
		"empty.csv": "", "bad.jsonl": "{}\n{", "bad.json": "{", "f.parquet": "PAR1", "g.txt": "\xff", "bad.csv": "a,b\n1\n",
	}
	for key, want := range map[string]string{
		"a.csv": `[{"id":"1","name":"a \"b\""},{"id":"2","name":null}]`, "b.tsv": `[{"id":"1","x":"a,b"}]`, "c.jsonl": `[{"a":1},[2]]`, "d.json": `{"a":1}`, "e.txt": "hello",
		"empty.csv": "[]", "bad.jsonl": "line 2", "bad.json": "not valid JSON", "f.parquet": "DuckDB", "g.txt": "UTF-8", "bad.csv": "wrong number of fields",
	} {
		got, err := fileText(context.Background(), files, key)
		if err != nil {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v", key, err)
			}
		} else if got != want {
			t.Errorf("%s: %s, not %s", key, got, want)
		}
	}
}

// Warehouses hand out a large result in parts, all of which a file takes.
func TestWarehouseResultFiles(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	private := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/token":
			io.WriteString(w, `{"access_token":"t","token_type":"Bearer","expires_in":3600}`)
		case strings.HasSuffix(r.URL.Path, "/queries"):
			io.WriteString(w, `{"jobComplete":true,"jobReference":{"jobId":"j","location":"EU"},"pageToken":"p 2","totalRows":"3","schema":{"fields":[{"name":"n","type":"INTEGER"},{"name":"tags","type":"STRING","mode":"REPEATED"}]},"rows":[{"f":[{"v":"1"},{"v":[{"v":"a"}]}]},{"f":[{"v":null},{"v":[]}]}]}`)
		case strings.HasSuffix(r.URL.Path, "/queries/j") && q.Get("pageToken") == "p 2" && q.Get("location") == "EU":
			io.WriteString(w, `{"jobComplete":true,"rows":[{"f":[{"v":"3"},{"v":[]}]}]}`)
		case r.URL.Path == "/api/v2/statements":
			io.WriteString(w, `{"statementHandle":"h","resultSetMetaData":{"numRows":3,"rowType":[{"name":"N","type":"fixed"},{"name":"T","type":"text"}],"partitionInfo":[{},{}]},"data":[["1","a"],["2",null]]}`)
		case r.URL.Path == "/api/v2/statements/h" && q.Get("partition") == "1":
			io.WriteString(w, `{"data":[["3","c"]]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	secret := func(v map[string]string) string { raw, _ := json.Marshal(v); return string(raw) }
	for name, c := range map[string]struct {
		run    func(context.Context, string, string, []any, *rowFile) ([]resultSet, error)
		secret string
		want   string
	}{
		"bigquery": {bigquery, secret(map[string]string{"type": "service_account", "project_id": "p", "client_email": "a@p", "private_key": private, "token_uri": srv.URL + "/token", "endpoint": srv.URL}),
			`{"n":1,"tags":[{"v":"a"}]}` + "\n" + `{"n":null,"tags":[]}` + "\n" + `{"n":3,"tags":[]}` + "\n"},
		"snowflake": {snowflake, secret(map[string]string{"account": "a", "user": "u", "privateKey": private, "endpoint": srv.URL}),
			`{"N":1,"T":"a"}` + "\n" + `{"N":2,"T":null}` + "\n" + `{"N":3,"T":"c"}` + "\n"},
	} {
		var results []resultSet
		got := written(t, "jsonl", func(f *rowFile) (err error) {
			results, err = c.run(context.Background(), c.secret, "SELECT", nil, f)
			return err
		})
		if got != c.want {
			t.Errorf("%s: %s", name, got)
		}
		var log bytes.Buffer
		results[0].print(&log)
		if !strings.Contains(log.String(), "(3 rows)") {
			t.Errorf("%s: %s", name, log.String())
		}
	}
}
