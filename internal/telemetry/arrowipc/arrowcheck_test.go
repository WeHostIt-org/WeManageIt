package arrowipc

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"wemanageit/internal/telemetry/model"
)

// The tests below cross-check this package with the apache-arrow npm
// package. They run only when ARROWCHECK_DIR names a directory:
//
//	TestArrowCheckFixtures writes frames.wmif and expect.json there for
//	verify.mjs (tableFromIPC must read every stream with the expected
//	schema, metadata and values);
//	TestArrowCheckFromNode reads fromnode.arrow, a plain stream written by
//	tableToIPC in write.mjs, and compares it with fromnode.json.

func arrowcheckDir(t *testing.T) string {
	dir := os.Getenv("ARROWCHECK_DIR")
	if dir == "" {
		t.Skip("ARROWCHECK_DIR not set")
	}
	return dir
}

type expectField struct {
	Name     string            `json:"name"`
	Type     map[string]any    `json:"type"`
	Metadata map[string]string `json:"metadata"`
	Values   []any             `json:"values"`
}

type expectFrame struct {
	Metadata map[string]string `json:"metadata"`
	Rows     int               `json:"rows"`
	Fields   []expectField     `json:"fields"`
}

func TestArrowCheckFixtures(t *testing.T) {
	dir := arrowcheckDir(t)
	frames := sampleFrames()
	frames[0].Fields[1].Values[1] = math.NaN()
	var buf bytes.Buffer
	if err := WriteFrames(&buf, frames); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "frames.wmif"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	var exp []expectFrame
	for _, f := range frames {
		meta, _ := json.Marshal(f.Meta)
		ef := expectFrame{Rows: f.Len(), Fields: []expectField{},
			Metadata: map[string]string{"name": f.Name, "refId": f.RefID, "meta": string(meta)}}
		for _, fd := range f.Fields {
			md := map[string]string{"name": fd.Name, "type": string(fd.Type)}
			if len(fd.Labels) > 0 {
				b, _ := json.Marshal(fd.Labels)
				md["labels"] = string(b)
			}
			if len(fd.Config) > 0 {
				b, _ := json.Marshal(fd.Config)
				md["config"] = string(b)
			}
			var typ map[string]any
			switch fd.Type {
			case model.FieldTime:
				typ = map[string]any{"typeId": 10, "unit": 1, "timezone": "UTC"}
			case model.FieldNumber:
				typ = map[string]any{"typeId": 3, "precision": 2}
			case model.FieldBoolean:
				typ = map[string]any{"typeId": 6}
			default:
				typ = map[string]any{"typeId": 5}
			}
			vals := make([]any, len(fd.Values))
			for i, v := range fd.Values {
				if v == nil {
					continue
				}
				switch fd.Type {
				case model.FieldTime:
					ms, _, _ := toMillis(v)
					vals[i] = map[string]any{"int64": strconv.FormatInt(ms, 10)} // exact
				case model.FieldNumber:
					x, _, _ := toFloat(v)
					switch {
					case math.IsNaN(x):
						vals[i] = "NaN"
					case math.IsInf(x, 1):
						vals[i] = "Infinity"
					case math.IsInf(x, -1):
						vals[i] = "-Infinity"
					default:
						vals[i] = x
					}
				case model.FieldOther:
					b, _ := json.Marshal(v)
					vals[i] = string(b)
				default:
					vals[i] = v
				}
			}
			ef.Fields = append(ef.Fields, expectField{Name: fd.Name, Type: typ, Metadata: md, Values: vals})
		}
		exp = append(exp, ef)
	}
	b, err := json.MarshalIndent(exp, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "expect.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestArrowCheckFromNode(t *testing.T) {
	dir := arrowcheckDir(t)
	data, err := os.ReadFile(filepath.Join(dir, "fromnode.arrow"))
	if os.IsNotExist(err) {
		t.Skip("fromnode.arrow not written yet (run write.mjs)")
	}
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadStream(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "fromnode.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want model.Frame
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&want); err != nil {
		t.Fatal(err)
	}
	for i := range want.Fields {
		fd := &want.Fields[i]
		for j, v := range fd.Values {
			n, ok := v.(json.Number)
			if !ok {
				continue
			}
			if fd.Type == model.FieldTime {
				fd.Values[j], _ = n.Int64()
			} else {
				fd.Values[j], _ = n.Float64()
			}
		}
	}
	equalFrames(t, got, want)
}
