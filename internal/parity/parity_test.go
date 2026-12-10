package parity

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/telemetry/ingest"
)

// TestReportCurrent keeps docs/GRAFANA-PARITY.md generated from the matrix.
func TestReportCurrent(t *testing.T) {
	m, cases, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Areas) < 8 || len(cases) == 0 {
		t.Fatalf("areas %d cases %d", len(m.Areas), len(cases))
	}
	b, err := os.ReadFile("../../docs/GRAFANA-PARITY.md")
	if err != nil || strings.ReplaceAll(string(b), "\r\n", "\n") != Report(m, cases) {
		t.Fatal("docs/GRAFANA-PARITY.md is not current: run go run ./cmd/parity -write docs/GRAFANA-PARITY.md")
	}
}

func TestGenerate(t *testing.T) {
	end := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	b := Generate(end)
	if len(b.Series) != 10 || len(b.Series[0].Samples) != int(Span/(15*time.Second))+1 {
		t.Fatalf("series %d samples %d", len(b.Series), len(b.Series[0].Samples))
	}
	body, err := ingest.EncodeRemoteWrite(b)
	if err != nil {
		t.Fatal(err)
	}
	back, err := ingest.DecodeRemoteWrite(body)
	if err != nil || len(back.Series) != 10 {
		t.Fatalf("round trip %v %d", err, len(back.Series))
	}
	if fmt.Sprint(Generate(end).Series[3].Samples) != fmt.Sprint(b.Series[3].Samples) {
		t.Fatal("not deterministic")
	}
}

// TestCompare covers agreement, a wrong value, a missing series and an error.
func TestCompare(t *testing.T) {
	answer := func(v func(q string) (string, int)) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			if r.URL.Path != "/api/v1/query_range" {
				http.NotFound(w, r)
				return
			}
			val, n := v(r.Form.Get("query"))
			if n < 0 {
				w.WriteHeader(400)
				_ = json.NewEncoder(w).Encode(map[string]string{"status": "error", "error": "parse error"})
				return
			}
			res := []map[string]any{}
			for i := range n {
				res = append(res, map[string]any{"metric": map[string]string{"room": strconv.Itoa(i)}, "values": [][2]any{{1700000000, val}, {1700000030.0, "NaN"}}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": res}})
		}))
	}
	prom := answer(func(string) (string, int) { return "1.5", 2 })
	defer prom.Close()
	core := answer(func(q string) (string, int) {
		switch q {
		case "wrong":
			return "1.6", 2
		case "missing":
			return "1.5", 1
		case "broken":
			return "", -1
		}
		return "1.5000000001", 2
	})
	defer core.Close()
	cases := []Case{{ID: "same", Query: "same"}, {ID: "wrong", Query: "wrong"}, {ID: "missing", Query: "missing"}, {ID: "broken", Query: "broken"}}
	rs := Compare(context.Background(), Target{Base: prom.URL}, Target{Base: core.URL}, cases, time.Unix(1700000000, 0), time.Unix(1700000030, 0), 30*time.Second)
	if !rs[0].OK || rs[0].Series != 2 || rs[0].Points != 4 {
		t.Fatalf("same %+v", rs[0])
	}
	if rs[1].OK || !strings.Contains(rs[1].Detail, "off by") {
		t.Fatalf("wrong %+v", rs[1])
	}
	if rs[2].OK || !strings.Contains(rs[2].Detail, "missing series") {
		t.Fatalf("missing %+v", rs[2])
	}
	if rs[3].OK || !strings.Contains(rs[3].Detail, "WeManageIt: answered 400: parse error") {
		t.Fatalf("broken %+v", rs[3])
	}
	if md := ResultsMarkdown(rs); !strings.Contains(md, "1 of 4 checks agree") {
		t.Fatal(md)
	}
}
