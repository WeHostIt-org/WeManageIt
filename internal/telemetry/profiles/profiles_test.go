package profiles

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"

	"wemanageit/internal/telemetry/promql"
)

// pushBytes builds a PushRequest as Alloy's pyroscope.write sends it: one
// series with labels, one sample and an annotation.
func pushBytes(labels [][2]string, profile []byte) []byte {
	var series []byte
	for _, l := range labels {
		var lb []byte
		lb = protowire.AppendTag(lb, 1, protowire.BytesType)
		lb = protowire.AppendString(lb, l[0])
		lb = protowire.AppendTag(lb, 2, protowire.BytesType)
		lb = protowire.AppendString(lb, l[1])
		series = protowire.AppendTag(series, 1, protowire.BytesType)
		series = protowire.AppendBytes(series, lb)
	}
	var sample []byte
	sample = protowire.AppendTag(sample, 1, protowire.BytesType)
	sample = protowire.AppendBytes(sample, profile)
	sample = protowire.AppendTag(sample, 2, protowire.BytesType)
	sample = protowire.AppendString(sample, "734FD599")
	series = protowire.AppendTag(series, 2, protowire.BytesType)
	series = protowire.AppendBytes(series, sample)
	var ann []byte
	ann = protowire.AppendTag(ann, 1, protowire.BytesType)
	ann = protowire.AppendString(ann, "k")
	series = protowire.AppendTag(series, 3, protowire.BytesType)
	series = protowire.AppendBytes(series, ann)
	var out []byte
	out = protowire.AppendTag(out, 1, protowire.BytesType)
	return protowire.AppendBytes(out, series)
}

func TestPushProtobufStamp(t *testing.T) {
	profile := []byte("\x1f\x8bpprof-bytes")
	in := pushBytes([][2]string{{"__name__", "process_cpu"}, {"service_name", "api"}, {"wmi_environment", "forged"}, {"wmi_tenant", "x"}, {"wmi_anything", "y"}}, profile)
	p, err := DecodePush(in, false)
	if err != nil || len(p.Series) != 1 || len(p.Series[0].Labels) != 5 {
		t.Fatalf("decode %v %+v", err, p)
	}
	if err := p.StampAll(Stamp{Environment: "srv-1", Fixed: map[string]string{"collector": "gw"}}); err != nil {
		t.Fatal(err)
	}
	out, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	back, err := DecodePush(out, false)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, l := range back.Series[0].Labels {
		got[l.Name] = l.Value
	}
	want := map[string]string{"__name__": "process_cpu", "service_name": "api", "wmi_environment": "srv-1", "collector": "gw"}
	if len(got) != len(want) {
		t.Fatalf("labels %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("labels %v", got)
		}
	}
	// The sample and annotation pass through untouched.
	if !bytes.Contains(out, profile) || !bytes.Contains(out, []byte("734FD599")) || !bytes.Contains(out, []byte{0x1a, 0x03, 0x0a, 0x01, 'k'}) {
		t.Fatal("sample or annotation lost")
	}
	if p.ContentType() != "application/proto" {
		t.Fatal(p.ContentType())
	}
}

func TestPushJSON(t *testing.T) {
	body := `{"series":[{"labels":[{"name":"service_name","value":"api"},{"name":"wmi_environment","value":"forged"}],"samples":[{"rawProfile":"AAEC","ID":"x"}]}]}`
	if !IsJSON("application/json; charset=utf-8") || IsJSON("application/proto") {
		t.Fatal("content type")
	}
	p, err := DecodePush([]byte(body), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.StampAll(Stamp{Environment: "srv-2", Tenant: "ws"}); err != nil {
		t.Fatal(err)
	}
	out, _ := p.Encode()
	var v struct {
		Series []struct {
			Labels  []Label          `json:"labels"`
			Samples []map[string]any `json:"samples"`
		} `json:"series"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatal(err)
	}
	s := v.Series[0]
	if len(s.Samples) != 1 || s.Samples[0]["rawProfile"] != "AAEC" {
		t.Fatalf("samples %s", out)
	}
	if len(s.Labels) != 3 || s.Labels[0] != (Label{"service_name", "api"}) || s.Labels[1] != (Label{"wmi_environment", "srv-2"}) || s.Labels[2] != (Label{"wmi_tenant", "ws"}) {
		t.Fatalf("labels %v", s.Labels)
	}
}

func TestPushLimits(t *testing.T) {
	if _, err := DecodePush([]byte{0xff, 0xff}, false); err == nil {
		t.Fatal("garbage accepted")
	}
	big := pushBytes([][2]string{{"service_name", "a"}}, make([]byte, MaxProfile+64))
	if _, err := DecodePush(big, false); err == nil || !strings.Contains(err.Error(), "MiB") {
		t.Fatalf("large profile: %v", err)
	}
	var many [][2]string
	for i := 0; i < MaxLabels+1; i++ {
		many = append(many, [2]string{"l" + strings.Repeat("x", i), "v"})
	}
	p, _ := DecodePush(pushBytes(many, []byte("x")), false)
	if err := p.StampAll(Stamp{}); err == nil {
		t.Fatal("too many labels accepted")
	}
}

func TestStampTarget(t *testing.T) {
	s := Stamp{Fixed: map[string]string{"collector": "gw"}, Target: func(id string) (string, string, bool) {
		if id == "t1" {
			return "srv-9", "billing", true
		}
		return "", "", false
	}}
	out, _ := s.Apply([]Label{{"service_name", "x"}, {TargetLabel, "t1"}})
	if len(out) != 3 || out[0] != (Label{"collector", "gw"}) || out[1] != (Label{"service_name", "billing"}) || out[2] != (Label{"wmi_environment", "srv-9"}) {
		t.Fatalf("%v", out)
	}
	// An unknown target names no Server.
	out, _ = s.Apply([]Label{{TargetLabel, "nope"}, {"service_name", "x"}})
	for _, l := range out {
		if strings.HasPrefix(l.Name, "wmi_") {
			t.Fatalf("%v", out)
		}
	}
	// A Server-bound token can't be redirected by a target label.
	s.Environment = "srv-own"
	out, _ = s.Apply([]Label{{TargetLabel, "t1"}})
	if out[len(out)-1] != (Label{"wmi_environment", "srv-own"}) {
		t.Fatalf("%v", out)
	}
}

func TestSelector(t *testing.T) {
	s, err := ParseSelector(` {service_name="api", env=~"prod|stage" , x!='a"b', y!~` + "`a\\d`" + `}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.String(); got != `{service_name="api", env=~"prod|stage", x!="a\"b", y!~"a\\d"}` {
		t.Fatal(got)
	}
	for _, bad := range []string{`service_name="api"`, `{a}`, `{a="b"`, `{a=b}`, `{a="b" c="d"}`, `{1a="b"}`, `{a=~"("}`, `{a="b}`} {
		if _, err := ParseSelector(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if s, err := ParseSelector(""); err != nil || s.String() != "{}" {
		t.Fatal(s, err)
	}
}

func TestScopeRestrict(t *testing.T) {
	base := Selector{{"service_name", "=", "api"}}
	admin := Scope{Scope: promql.Scope{All: true, Instance: true}, Admin: true}
	if got := admin.Restrict(base).String(); got != `{service_name="api"}` {
		t.Fatal(got)
	}
	// Everything reach, not an administrator: no profiles without a Server.
	all := Scope{Scope: promql.Scope{All: true, Instance: true, Tenants: []string{""}}}
	if got := all.Restrict(base).String(); got != `{service_name="api", wmi_environment!="", wmi_tenant=~""}` {
		t.Fatal(got)
	}
	some := Scope{Scope: promql.Scope{Environments: []string{"b", "a.1"}, Instance: true}}
	if got := some.Restrict(base).String(); got != `{service_name="api", wmi_environment=~"a\\.1|b"}` {
		t.Fatal(got)
	}
	none := Scope{Scope: promql.Scope{}}
	if got := none.Restrict(base).String(); !strings.Contains(got, `wmi_environment="\x01none"`) {
		t.Fatal(got)
	}
	// The scope is added, so a person's own matcher can't widen it.
	wide, _ := ParseSelector(`{wmi_environment=~".*"}`)
	if got := some.Restrict(wide).String(); !strings.HasSuffix(got, `wmi_environment=~"a\\.1|b"}`) {
		t.Fatal(got)
	}
}

func TestLegacyName(t *testing.T) {
	n, err := ParseLegacyName("api.cpu{env=prod, wmi_environment=forged}")
	if err != nil || n.App != "api.cpu" || len(n.Labels) != 2 {
		t.Fatal(n, err)
	}
	n.Labels, _ = Stamp{Environment: "srv"}.Apply(n.Labels)
	if s, _ := n.String(); s != "api.cpu{env=prod,wmi_environment=srv}" {
		t.Fatal(s)
	}
	for _, bad := range []string{"", "{a=b}", "app{a}", "app{a=b", "app{=b}"} {
		if _, err := ParseLegacyName(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := (LegacyName{App: "a", Labels: []Label{{"k", "x,y=z"}}}).String(); err == nil {
		t.Fatal("unsafe value written")
	}
}

func FuzzSelector(f *testing.F) {
	for _, s := range []string{`{a="b"}`, `{a=~"x.*", b!="c"}`, `{}`, `{a='b'}`, "{a=`b`}"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		s, err := ParseSelector(in)
		if err != nil {
			return
		}
		// What Core sends on must parse back to the same selector.
		again, err := ParseSelector(s.String())
		if err != nil || again.String() != s.String() {
			t.Fatalf("%q → %q → %v", in, s.String(), err)
		}
	})
}
