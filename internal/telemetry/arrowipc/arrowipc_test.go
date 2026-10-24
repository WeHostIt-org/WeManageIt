package arrowipc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"wemanageit/internal/telemetry/model"
)

// sampleFrames covers every field type, nulls, unicode, special floats,
// empty frames, a frame without fields and many rows.
func sampleFrames() []model.Frame {
	ts := model.Frame{
		Name:  "http_requests_total",
		RefID: "A",
		Meta: model.FrameMeta{
			Type:          "timeseries-multi",
			ExecutedQuery: `rate(http_requests_total{job="api"}[5m])`,
			Notices:       []model.Notice{{Severity: "warning", Text: "résultat partiel ⚠"}},
			Stats:         []model.Stat{{DisplayName: "rows", Value: 5}},
			Custom:        map[string]any{"step": 15.0},
		},
		Fields: []model.Field{
			{Name: "Time", Type: model.FieldTime, Values: []any{int64(1700000000000), int64(1700000015000), int64(-1), int64(0), int64(8640000000000000)}}, // max JS Date: apache-arrow rejects unsafe integers
			{Name: "Value", Type: model.FieldNumber,
				Labels: map[string]string{"job": "api", "instance": "10.0.0.1:9090", "ünï": "çødé"},
				Config: map[string]any{"displayNameFromDS": "{{job}}", "unit": "reqps", "decimals": 2.0},
				Values: []any{1.5, nil, math.Inf(1), math.Inf(-1), -0.000123}},
		},
	}
	logs := model.LogsFrame("B", []model.LogLine{
		{T: 1700000000123456789, Body: "hello 世界 🌍", Severity: "info",
			Labels: model.Labels{{Name: "app", Value: "web"}}, Attrs: map[string]string{"user": "ana"}, TraceID: "abc123"},
		{T: 1700000001000000000, Body: "", Severity: "error", Labels: model.Labels{}, Matches: []model.Match{{Start: 0, End: 3}}},
	})
	table := model.Frame{RefID: "C", Meta: model.FrameMeta{Type: "table"}, Fields: []model.Field{
		{Name: "host", Type: model.FieldString, Values: []any{"a", nil, "", "δ\x00z", strings.Repeat("x", 300), "🙂", nil, "end", "nine"}},
		{Name: "up", Type: model.FieldBoolean, Values: []any{true, false, nil, true, true, false, true, nil, false}},
		{Name: "load", Type: model.FieldNumber, Values: []any{1, int64(2), float32(0.5), nil, 4.0, 5.0, 6.0, 7.0, 8.0}},
		{Name: "since", Type: model.FieldTime, Values: []any{nil, int64(1), int64(2), int64(3), int64(4), int64(5), int64(6), int64(7), nil}},
		{Name: "extra", Type: model.FieldOther, Values: []any{map[string]any{"k": []any{1.0, "two", nil}}, nil, "str", 3.0, true, []any{}, map[string]any{}, false, "∑"}},
	}}
	empty := model.Frame{Name: "empty", RefID: "D", Fields: []model.Field{
		{Name: "Time", Type: model.FieldTime, Values: []any{}},
		{Name: "Value", Type: model.FieldNumber, Values: []any{}},
		{Name: "s", Type: model.FieldString, Values: []any{}},
		{Name: "b", Type: model.FieldBoolean, Values: []any{}},
		{Name: "o", Type: model.FieldOther, Values: []any{}},
	}}
	noFields := model.Frame{Name: "nothing", RefID: "E"}
	const n = 10003
	big := model.Frame{RefID: "F", Fields: []model.Field{
		{Name: "t", Type: model.FieldTime, Values: make([]any, n)},
		{Name: "v", Type: model.FieldNumber, Values: make([]any, n)},
		{Name: "s", Type: model.FieldString, Values: make([]any, n)},
		{Name: "b", Type: model.FieldBoolean, Values: make([]any, n)},
	}}
	for i := 0; i < n; i++ {
		big.Fields[0].Values[i] = int64(1600000000000 + i*1000)
		if i%7 != 3 {
			big.Fields[1].Values[i] = float64(i) * 0.25
		}
		if i%11 != 0 {
			big.Fields[2].Values[i] = fmt.Sprintf("row-%d-é", i)
		}
		if i%13 != 5 {
			big.Fields[3].Values[i] = i%3 == 0
		}
	}
	return []model.Frame{ts, logs, table, empty, noFields, big}
}

// normalize returns the frame ReadFrames should produce for f.
func normalize(t *testing.T, f model.Frame) model.Frame {
	t.Helper()
	out := model.Frame{Name: f.Name, RefID: f.RefID, Fields: make([]model.Field, len(f.Fields))}
	jsonTrip(t, f.Meta, &out.Meta)
	for i, fd := range f.Fields {
		nf := model.Field{Name: fd.Name, Type: fd.Type, Values: make([]any, len(fd.Values))}
		if len(fd.Labels) > 0 {
			nf.Labels = fd.Labels
		}
		if len(fd.Config) > 0 {
			jsonTrip(t, fd.Config, &nf.Config)
		}
		for j, v := range fd.Values {
			if v == nil {
				continue
			}
			switch fd.Type {
			case model.FieldNumber:
				x, _, err := toFloat(v)
				if err != nil {
					t.Fatal(err)
				}
				nf.Values[j] = x
			case model.FieldTime:
				x, _, err := toMillis(v)
				if err != nil {
					t.Fatal(err)
				}
				nf.Values[j] = x
			case model.FieldOther:
				var x any
				jsonTrip(t, v, &x)
				nf.Values[j] = x
			default:
				nf.Values[j] = v
			}
		}
		out.Fields[i] = nf
	}
	return out
}

func jsonTrip(t *testing.T, in, out any) {
	t.Helper()
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		t.Fatal(err)
	}
}

func equalFrames(t *testing.T, got, want model.Frame) {
	t.Helper()
	if got.Name != want.Name || got.RefID != want.RefID || !reflect.DeepEqual(got.Meta, want.Meta) {
		t.Fatalf("frame header: got %q %q %+v, want %q %q %+v", got.Name, got.RefID, got.Meta, want.Name, want.RefID, want.Meta)
	}
	if len(got.Fields) != len(want.Fields) {
		t.Fatalf("frame %q: %d fields, want %d", want.RefID, len(got.Fields), len(want.Fields))
	}
	for i := range want.Fields {
		g, w := got.Fields[i], want.Fields[i]
		if g.Name != w.Name || g.Type != w.Type || !reflect.DeepEqual(g.Labels, w.Labels) || !reflect.DeepEqual(g.Config, w.Config) {
			t.Fatalf("field %d: got %q %q %v %v, want %q %q %v %v", i, g.Name, g.Type, g.Labels, g.Config, w.Name, w.Type, w.Labels, w.Config)
		}
		if len(g.Values) != len(w.Values) {
			t.Fatalf("field %q: %d values, want %d", w.Name, len(g.Values), len(w.Values))
		}
		for j := range w.Values {
			gv, wv := g.Values[j], w.Values[j]
			if gf, ok := gv.(float64); ok && math.IsNaN(gf) {
				if wf, ok := wv.(float64); ok && math.IsNaN(wf) {
					continue
				}
			}
			if !reflect.DeepEqual(gv, wv) {
				t.Fatalf("field %q row %d: got %#v, want %#v", w.Name, j, gv, wv)
			}
		}
	}
}

func TestRoundTrip(t *testing.T) {
	frames := sampleFrames()
	frames[0].Fields[1].Values[1] = math.NaN() // NaN survives as a value
	var buf bytes.Buffer
	if err := WriteFrames(&buf, frames); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(buf.Bytes(), []byte("WMIF\x01\x00\x00\x00")) {
		t.Fatalf("bad header % x", buf.Bytes()[:8])
	}
	got, err := ReadFrames(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(frames) {
		t.Fatalf("got %d frames, want %d", len(got), len(frames))
	}
	for i := range frames {
		equalFrames(t, got[i], normalize(t, frames[i]))
	}
}

func TestStreamAlignment(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteFrames(&buf, sampleFrames()); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	for p := 8; p < len(b); {
		n := int(b[p]) | int(b[p+1])<<8 | int(b[p+2])<<16 | int(b[p+3])<<24
		if n%8 != 0 || (p+8)%8 != 0 {
			t.Fatalf("stream at %d of %d bytes is not 8-byte aligned", p+8, n)
		}
		s := b[p+8 : p+8+n]
		if !bytes.HasSuffix(s, eos) {
			t.Fatal("stream does not end with the end-of-stream marker")
		}
		p += 8 + n
	}
}

func TestEmptyContainer(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteFrames(&buf, nil); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFrames(&buf)
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestPlainStream(t *testing.T) {
	f := sampleFrames()[2]
	var buf bytes.Buffer
	if err := WriteStream(&buf, f); err != nil {
		t.Fatal(err)
	}
	got, err := ReadStream(&buf)
	if err != nil {
		t.Fatal(err)
	}
	equalFrames(t, got, normalize(t, f))
}

func TestWriteErrors(t *testing.T) {
	cases := []model.Frame{
		{Fields: []model.Field{{Name: "a", Type: model.FieldTime, Values: []any{1}}, {Name: "b", Type: model.FieldNumber, Values: []any{}}}},
		{Fields: []model.Field{{Name: "a", Type: model.FieldNumber, Values: []any{"x"}}}},
		{Fields: []model.Field{{Name: "a", Type: model.FieldBoolean, Values: []any{1}}}},
		{Fields: []model.Field{{Name: "a", Type: model.FieldTime, Values: []any{"x"}}}},
		{Fields: []model.Field{{Name: "a", Type: "weird", Values: []any{}}}},
	}
	for i, f := range cases {
		if err := WriteFrames(&bytes.Buffer{}, []model.Frame{f}); err == nil {
			t.Errorf("case %d: want an error", i)
		}
	}
}

func TestReadCorrupt(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteFrames(&buf, sampleFrames()[:3]); err != nil {
		t.Fatal(err)
	}
	good := buf.Bytes()
	if _, err := ReadFrames(bytes.NewReader([]byte("NOPE\x01\x00\x00\x00"))); err == nil {
		t.Error("bad magic accepted")
	}
	for _, cut := range []int{9, 20, 100, len(good) - 3} {
		if _, err := ReadFrames(bytes.NewReader(good[:cut])); err == nil {
			t.Errorf("truncated at %d accepted", cut)
		}
	}
	// Flipping bytes must give errors, never panics.
	for i := 16; i < len(good); i += 7 {
		bad := append([]byte(nil), good...)
		bad[i] ^= 0xA5
		_, _ = ReadFrames(bytes.NewReader(bad))
	}
}
