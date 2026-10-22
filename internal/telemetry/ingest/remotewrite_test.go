package ingest

import (
	"math"
	"reflect"
	"testing"

	"github.com/klauspost/compress/snappy"

	"wemanageit/internal/telemetry/model"
)

func TestRemoteWriteRoundTrip(t *testing.T) {
	in := Batch{
		Series: []model.Series{
			{
				Labels:  model.FromMap(map[string]string{"__name__": "http_requests_total", "job": "api", "code": "200"}),
				Samples: []model.Sample{{T: 1000, V: 1}, {T: 2000, V: 2.5}, {T: -5, V: math.Inf(1)}},
			},
			{
				Labels:  model.FromMap(map[string]string{"__name__": "temp_celsius", "room": "lab"}),
				Samples: []model.Sample{{T: 1700000000000, V: -3.25}},
			},
		},
		Exemplars: map[int][]model.Exemplar{
			1: {{Labels: model.FromMap(map[string]string{"trace_id": "abc"}), T: 1700000000000, V: -3}},
		},
		Metadata: []Metadata{
			{Metric: "http_requests_total", Type: "counter", Help: "Requests.", Unit: ""},
			{Metric: "temp_celsius", Type: "gauge", Unit: "celsius"},
		},
	}
	body, err := EncodeRemoteWrite(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := DecodeRemoteWrite(body)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("round trip:\n in  %+v\n out %+v", in, out)
	}
}

func TestDecodeRemoteWriteHandBuilt(t *testing.T) {
	var req pb
	req.msg(1, func(e *pb) {
		// Labels out of order and one empty value, as some senders do.
		e.msg(1, func(e *pb) { e.stringField(1, "job"); e.stringField(2, "node") })
		e.msg(1, func(e *pb) { e.stringField(1, "__name__"); e.stringField(2, "up") })
		e.msg(1, func(e *pb) { e.stringField(1, "empty"); e.stringField(2, "") })
		e.msg(2, func(e *pb) { e.doubleField(1, 1); e.varintField(2, 1234) })
		e.msg(4, func(e *pb) { e.varintField(1, 9) }) // native histogram: skipped
	})
	req.msg(3, func(e *pb) {
		e.varintField(1, 5)
		e.stringField(2, "rpc_seconds")
		e.stringField(4, "RPC latency")
		e.stringField(5, "seconds")
	})
	req.varintField(15, 1) // unknown
	b, err := DecodeRemoteWrite(snappy.Encode(nil, req.b))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Series) != 1 || b.Series[0].Labels.String() != `up{job="node"}` || b.Series[0].Samples[0] != (model.Sample{T: 1234, V: 1}) {
		t.Fatalf("%+v", b.Series)
	}
	if len(b.Metadata) != 1 || b.Metadata[0] != (Metadata{Metric: "rpc_seconds", Type: "summary", Unit: "seconds", Help: "RPC latency"}) {
		t.Fatalf("%+v", b.Metadata)
	}

	bad := []struct {
		name string
		body []byte
	}{
		{"not snappy", []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}},
		{"truncated", snappy.Encode(nil, req.b[:len(req.b)-3])},
	}
	var dup pb
	dup.msg(1, func(e *pb) {
		e.msg(1, func(e *pb) { e.stringField(1, "__name__"); e.stringField(2, "x") })
		e.msg(1, func(e *pb) { e.stringField(1, "a"); e.stringField(2, "1") })
		e.msg(1, func(e *pb) { e.stringField(1, "a"); e.stringField(2, "2") })
		e.msg(2, func(e *pb) { e.doubleField(1, 1) })
	})
	bad = append(bad, struct {
		name string
		body []byte
	}{"duplicate label", snappy.Encode(nil, dup.b)})
	var noName pb
	noName.msg(1, func(e *pb) {
		e.msg(1, func(e *pb) { e.stringField(1, "a"); e.stringField(2, "1") })
		e.msg(2, func(e *pb) { e.doubleField(1, 1) })
	})
	bad = append(bad, struct {
		name string
		body []byte
	}{"no metric name", snappy.Encode(nil, noName.b)})
	for _, c := range bad {
		if _, err := DecodeRemoteWrite(c.body); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
}

func FuzzDecodeRemoteWrite(f *testing.F) {
	body, _ := EncodeRemoteWrite(Batch{Series: []model.Series{{
		Labels: model.FromMap(map[string]string{"__name__": "x"}), Samples: []model.Sample{{T: 1, V: 2}},
	}}})
	f.Add(body)
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = DecodeRemoteWrite(b)
		_, _ = DecodeRemoteWrite(snappy.Encode(nil, b))
	})
}
