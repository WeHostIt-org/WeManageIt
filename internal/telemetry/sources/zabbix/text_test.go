package zabbix

import (
	"context"
	"testing"

	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

func TestTextMode(t *testing.T) {
	reply := inventory()
	reply["history.get"] = func(p map[string]any) any {
		if p["history"] != 1.0 {
			t.Errorf("text mode read history type %v", p["history"])
		}
		if p["sortorder"] != "DESC" || p["limit"] != float64(textLimit+1) {
			t.Errorf("history params %v", p)
		}
		return []any{
			map[string]any{"itemid": "1004", "clock": "1759316400", "value": "Linux web-01 6.8.0", "ns": "0"},
			map[string]any{"itemid": "1004", "clock": "1759316460", "value": "FreeBSD web-01 14", "ns": "0"},
		}
	}
	f := &fake{t: t, reply: reply}
	srv := f.server("/api_jsonrpc.php")
	defer srv.Close()
	s := open(t, srv.URL)
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{
		"group": "", "host": "web-01", "item": "/System/", "queryType": "2", "textFilter": `^(\w+) `, "useCaptureGroups": true,
	})))
	if err != nil {
		t.Fatal(err)
	}
	fr := frames[0]
	if fr.Meta.Type != "table" || fr.Len() != 2 {
		t.Fatalf("frame %+v", fr)
	}
	// Newest first; the capture group replaces the value.
	if fr.Fields[0].Values[0] != int64(1759316460000) || fr.Fields[3].Values[0] != "FreeBSD" || fr.Fields[3].Values[1] != "Linux" || fr.Fields[1].Values[0] != "Web 01" {
		t.Fatalf("rows %+v", fr.Fields)
	}
	if _, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"mode": 2, "textFilter": "("}))); err == nil {
		t.Fatal("a bad filter was accepted")
	}
}
