package ingest

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
	"time"
)

// allocated is how many bytes fn allocates.
func allocated(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// A body of empty lines (a few KiB gzipped, 64 MiB unpacked) must not make
// the line decoders allocate a slice entry per line: splitting 8 MiB of
// newlines up front costs well over 100 MiB.
func TestPushDecodersDoNotSplitBodies(t *testing.T) {
	body := bytes.Repeat([]byte("\n"), 8<<20)
	const limit = 24 << 20
	now := time.Unix(1, 0)
	cases := map[string]func(){
		"line protocol": func() { ParseLineProtocol(body, 1, now, InfluxRules{}) },
		"bulk":          func() { DecodeBulk(body, "", now) },
		"ndjson mapping": func() {
			_, _, _ = Mapping{Format: "ndjson", Signal: "logs", Body: "msg"}.Apply(body, "", now)
		},
	}
	for name, fn := range cases {
		if n := allocated(fn); n > limit {
			t.Errorf("%s allocated %d MiB for a body of empty lines", name, n>>20)
		}
	}
}

// Records past MaxRecords are not read: the request is refused without
// decoding the rest of the body.
func TestMappingStopsAtMaxRecords(t *testing.T) {
	line := `{"msg":"x"}` + "\n"
	body := []byte(strings.Repeat(line, MaxRecords*4))
	m := Mapping{Format: "ndjson", Signal: "logs", Body: "msg"}
	recs, err := m.records(body, "")
	if err != nil || len(recs) != MaxRecords+1 {
		t.Fatalf("ndjson records read: %d (%v), want MaxRecords+1", len(recs), err)
	}
	if _, _, err := m.Apply(body, "", time.Unix(1, 0)); err == nil {
		t.Fatal("too many records accepted")
	}
	csvBody := []byte("msg\n" + strings.Repeat("x\n", MaxRecords*4))
	c := Mapping{Format: "csv", Signal: "logs", Body: "msg"}
	if recs, err := c.records(csvBody, ""); err != nil || len(recs) != MaxRecords+1 {
		t.Fatalf("csv records read: %d (%v), want MaxRecords+1", len(recs), err)
	}
}

// The line decoders still number lines as before.
func TestBulkAndInfluxLineNumbers(t *testing.T) {
	_, rep := ParseLineProtocol([]byte("ok value=1\n\n bad value=\n"), 1, time.Unix(1, 0), InfluxRules{})
	if rep.Rejected != 1 || rep.Rejections[0].Line != 3 {
		t.Fatalf("influx %+v", rep)
	}
	_, rep, res := DecodeBulk([]byte("{\"index\":{}}\n{\"message\":\"a\"}\n{\"index\":{}}"), "", time.Unix(1, 0))
	if rep.Accepted != 1 || rep.Rejected != 1 || rep.Rejections[0].Line != 3 || len(res) != 2 || res[1].Reason != "missing document" {
		t.Fatalf("bulk %+v %+v", rep, res)
	}
}
