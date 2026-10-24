package chunk

import (
	"math"
	"math/rand"
	"testing"

	"wemanageit/internal/telemetry/model"
)

func roundTrip(t *testing.T, in []model.Sample) {
	t.Helper()
	b, err := Encode(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != len(in) {
		t.Fatalf("decoded %d samples, want %d", len(out), len(in))
	}
	for i := range in {
		if out[i].T != in[i].T || math.Float64bits(out[i].V) != math.Float64bits(in[i].V) {
			t.Fatalf("sample %d: got %v, want %v", i, out[i], in[i])
		}
	}
}

func TestRoundTripRegular(t *testing.T) {
	var in []model.Sample
	for i := 0; i < 480; i++ {
		in = append(in, model.Sample{T: 1700000000000 + int64(i)*15000, V: float64(i%7) * 1.5})
	}
	roundTrip(t, in)
	b, _ := Encode(in)
	if per := float64(len(b)) / float64(len(in)); per > 2.5 {
		t.Fatalf("%.2f bytes per sample, want <= 2.5", per)
	}
}

func TestRoundTripSpecialValues(t *testing.T) {
	roundTrip(t, []model.Sample{
		{T: -5, V: math.NaN()}, {T: 0, V: math.Inf(1)}, {T: 1, V: math.Inf(-1)},
		{T: 2, V: model.StaleNaN}, {T: 3, V: 0}, {T: 4, V: math.Copysign(0, -1)},
		{T: 10_000_000, V: math.MaxFloat64}, {T: 10_000_001, V: math.SmallestNonzeroFloat64},
	})
	roundTrip(t, nil)
	roundTrip(t, []model.Sample{{T: 42, V: 1}})
}

func TestRoundTripJitterAndGaps(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for trial := 0; trial < 200; trial++ {
		var in []model.Sample
		ts := r.Int63n(1 << 40)
		for i := 0; i < 1+r.Intn(400); i++ {
			switch r.Intn(5) {
			case 0:
				ts += 1 + r.Int63n(10) // tiny steps
			case 1:
				ts += 1 + r.Int63n(100000) // up to the 17-bit range
			case 2:
				ts += 1 + r.Int63n(1<<35) // huge gaps
			default:
				ts += 15000 + r.Int63n(40) - 20
			}
			v := r.NormFloat64() * math.Pow(10, float64(r.Intn(12)-6))
			if r.Intn(4) == 0 {
				v = math.Round(v)
			}
			in = append(in, model.Sample{T: ts, V: v})
		}
		roundTrip(t, in)
	}
}

func TestDeltaBoundaries(t *testing.T) {
	for _, d := range []int64{8191, 8192, 8193, 65535, 65536, 65537, 524287, 524288, 524289} {
		base := int64(1000)
		in := []model.Sample{{T: 0, V: 1}, {T: base, V: 2}, {T: 2*base + d, V: 3}, {T: 3*base + d, V: 4}}
		// A negative delta-of-delta of the same size.
		in = append(in, model.Sample{T: in[3].T + base + d, V: 5}, model.Sample{T: in[3].T + 2*base + d + 1, V: 6})
		roundTrip(t, in)
	}
}

func TestOutOfOrder(t *testing.T) {
	if _, err := Encode([]model.Sample{{T: 2, V: 1}, {T: 2, V: 1}}); err != ErrOrder {
		t.Fatalf("got %v, want ErrOrder", err)
	}
}

func TestDecodeRange(t *testing.T) {
	var in []model.Sample
	for i := 0; i < 100; i++ {
		in = append(in, model.Sample{T: int64(i) * 10, V: float64(i)})
	}
	b, _ := Encode(in)
	out, err := DecodeRange(b, 250, 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 26 || out[0].T != 250 || out[len(out)-1].T != 500 {
		t.Fatalf("range: %d samples from %v", len(out), out)
	}
}

func FuzzDecode(f *testing.F) {
	b, _ := Encode([]model.Sample{{T: 1, V: 1}, {T: 2, V: 3}, {T: 50, V: -1}})
	f.Add(b)
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = Decode(data) // must not panic
	})
}
